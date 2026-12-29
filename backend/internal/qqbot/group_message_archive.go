package qqbot

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"
	"time"
)

type archiveTask struct {
	App, Group, Message string
	At                  time.Time
	Recall              bool
	Data                json.RawMessage
	Mention             bool
}

type archiveAttachment struct {
	Ref      string `json:"stored_ref,omitempty"`
	Size     int64  `json:"-"`
	Type     string `json:"content_type"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
}

func (s *Service) queueArchive(c Config, p Payload, e Event) {
	if !c.ArchiveEnabled || !c.allows(e.GroupID) || c.AppID == "" || e.ID == "" {
		return
	}
	at := eventTimestamp(e.Timestamp)
	if at.IsZero() {
		at = time.Now()
	}
	s.offerArchive(archiveTask{App: c.AppID, Group: e.GroupID, Message: e.ID, Data: append(json.RawMessage(nil), p.Data...), At: at, Mention: p.Type == groupAtMessageCreate})
}

// One FIFO keeps successful moderation recalls behind their original inserts.
func (s *Service) offerArchive(task archiveTask) {
	select {
	case s.archive <- task:
	default:
		log.Print("qqbot archive dropped count=1")
	}
}
func (s *Service) runArchive(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-s.archive:
			write, cancel := context.WithTimeout(ctx, 12*time.Second)
			err := s.writeArchive(write, t)
			cancel()
			if err != nil {
				log.Print("qqbot archive failed count=1")
			}
		}
	}
}
func (s *Service) writeArchive(ctx context.Context, t archiveTask) error {
	if t.Recall {
		_, err := s.db.ExecContext(ctx, `UPDATE qq_bot_group_message_archive SET recalled_at=$4 WHERE app_id=$1 AND group_openid=$2 AND message_id=$3 AND recalled_at IS NULL`, t.App, t.Group, t.Message, t.At)
		return err
	}
	var e Event
	if err := json.Unmarshal(t.Data, &e); err != nil {
		return err
	}
	if e.Author.MemberID != "" {
		e.MemberID = e.Author.MemberID
	}
	attachments := e.Attachments
	e.Attachments = nil
	attachments = append(attachments, ownImageAttachments(e)...)
	archived := make([]archiveAttachment, 0, len(attachments))
	for _, a := range attachments {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.URL)), "data:") {
			a.URL = ""
		}
		archived = append(archived, archiveAttachment{Type: a.ContentType, URL: a.URL, Size: a.Size, Filename: a.Filename})
	}
	files, err := json.Marshal(archived)
	if err != nil {
		return err
	}
	text := []rune(e.Content)
	if len(text) > 4000 {
		text = text[:4000]
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `INSERT INTO qq_bot_group_message_archive(app_id,group_openid,message_id,member_openid,member_nickname,content_text,attachments,mentions_bot,event_time)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(app_id,group_openid,message_id) DO NOTHING RETURNING id`, t.App, t.Group, t.Message, e.MemberID, e.Author.Username, string(text), string(files), t.Mention, t.At).Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if err == nil {
		s.copyArchiveImages(ctx, t, id, archived)
	}
	return err
}

func (s *Service) runArchiveCleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			batch, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := s.cleanupArchive(batch); err != nil {
				log.Print("qqbot archive cleanup failed count=1")
			}
			cancel()
		}
	}
}
func (s *Service) cleanupArchive(ctx context.Context) error {
	c, err := s.Config(ctx)
	if err != nil || c.ArchiveRetentionDays <= 0 || c.AppID == "" {
		return err
	}
	return s.deleteExpiredArchives(ctx, c)
}

type ArchiveFilter struct {
	Group, Member, Keyword string
	Since, Until           *time.Time
	Page, Size             int
}
type ArchivedMessage struct {
	App         string          `json:"app_id"`
	Group       string          `json:"group_openid"`
	Message     string          `json:"message_id"`
	Member      string          `json:"member_openid"`
	Nickname    string          `json:"member_nickname"`
	Text        string          `json:"content_text"`
	Attachments json.RawMessage `json:"attachments"`
	Mention     bool            `json:"mentions_bot"`
	EventTime   time.Time       `json:"event_time"`
	Created     time.Time       `json:"created_at"`
	Recalled    *time.Time      `json:"recalled_at"`
}
type ArchivePage struct {
	Items []ArchivedMessage `json:"items"`
	Total int64             `json:"total"`
	Page  int               `json:"page"`
	Size  int               `json:"page_size"`
}

func (s *Service) ListGroupMessages(ctx context.Context, f ArchiveFilter) (ArchivePage, error) {
	out := ArchivePage{Items: []ArchivedMessage{}, Page: f.Page, Size: f.Size}
	c, err := s.Config(ctx)
	if err != nil {
		return out, err
	}
	const where = ` FROM qq_bot_group_message_archive WHERE app_id=$1 AND ($2='' OR group_openid=$2) AND ($3='' OR member_openid=$3)
AND ($4='' OR strpos(lower(content_text),lower($4))>0) AND ($5::timestamptz IS NULL OR event_time>=$5) AND ($6::timestamptz IS NULL OR event_time<$6)`
	args := []any{c.AppID, f.Group, f.Member, f.Keyword, f.Since, f.Until}
	if err = s.db.QueryRowContext(ctx, `SELECT count(*)`+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT app_id,group_openid,message_id,member_openid,member_nickname,content_text,attachments,mentions_bot,event_time,created_at,recalled_at`+where+` ORDER BY event_time DESC,id DESC LIMIT $7 OFFSET $8`, append(args, f.Size, (f.Page-1)*f.Size)...)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m ArchivedMessage
		if err = rows.Scan(&m.App, &m.Group, &m.Message, &m.Member, &m.Nickname, &m.Text, &m.Attachments, &m.Mention, &m.EventTime, &m.Created, &m.Recalled); err != nil {
			return out, err
		}
		out.Items = append(out.Items, m)
	}
	return out, rows.Err()
}

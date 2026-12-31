package qqbot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type TicketConfig struct {
	Enabled       bool `json:"enabled"`
	Create        bool `json:"create"`
	Reply         bool `json:"reply"`
	List          bool `json:"list"`
	RecallCreated bool `json:"recall_created"`
	Sensitive     bool `json:"sensitive"`
	Recall        bool `json:"recall"`
	Guide         bool `json:"guide"`
}

func defaultTicketConfig() TicketConfig {
	return TicketConfig{Create: true, Reply: true, List: true, Sensitive: true, Guide: true}
}

type TicketResult struct {
	ID   int64
	Text string
	// Most recent message IDs, newest first. Only a suffix of three is needed.
	Recent []int64
}

type TicketProvider interface {
	Ticket(ctx context.Context, user, id int64, action, body string, images []Attachment) TicketResult
}

func (s *Service) SetTickets(p TicketProvider) { s.tickets = p }

func DownloadTicketImage(ctx context.Context, raw string) ([]byte, error) {
	return downloadImage(ctx, raw)
}

func ticketCommand(cmd string) bool {
	switch cmd {
	case "工单回复", "工单", "我的工单", "工单查询":
		return true
	}
	return false
}

var strongTicketPattern = regexp.MustCompile(`(?i)sk-[a-z0-9_-]{16,}|(?:ghp_|gho_|github_pat_|xox[baprs]-)[a-z0-9_-]+|AKIA[A-Z0-9]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:密码|密钥|password)["']?(?:\s*[:：=是为]\s*|\s+)\S+|[0-9]{15,19}|[0-9]{17}X`)
var ticketPhone = regexp.MustCompile(`(1[3-9][0-9])[ -]?[0-9]{4}[ -]?([0-9]{4})`)

func filterTicket(text string) (string, string) {
	if strongTicketPattern.MatchString(text) {
		return "[已拦截]", "blocked"
	}
	clean := ticketPhone.ReplaceAllString(text, "${1}****${2}")
	if clean != text {
		return clean, "masked"
	}
	return text, ""
}

// Classify before archiving, shared history and the durable job queue. Pending
// messages still have to win the atomic consume in the worker.
func (s *Service) prepareTicket(ctx context.Context, c Config, p *Payload, e *Event) (bool, error) {
	if !isGroupMessageEvent(p.Type) || e.Author.Bot || !c.Enabled || !c.allows(e.GroupID) {
		return false, nil
	}
	cmd, arg := command(e.Content, c.CustomCommands...)
	active := ticketCommand(cmd)
	e.TicketFiltered = ""
	if cmd == "" && c.Tickets.Enabled {
		ref, err := s.referencedMessage(ctx, c, e.GroupID, e.referenceID())
		if err != nil {
			return false, err
		}
		active = ref != nil && ref.TicketID > 0
		if !active && c.Tickets.Create {
			err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM qq_bot_pending_tickets WHERE app_id=$1 AND group_id=$2 AND member_id=$3 AND expires_at>NOW())`, c.AppID, e.GroupID, e.Author.MemberID).Scan(&active)
			if err != nil {
				return false, err
			}
		}
		arg = strings.TrimSpace(mentionPrefix.ReplaceAllString(strings.TrimSpace(e.Content), ""))
	}
	if !active {
		return false, nil
	}
	// Combined messages may carry images in elements. Never import quoted media.
	if e.referenceID() == "" && e.MessageType != 103 && len(e.MsgElements) > 0 {
		_, e.Attachments = eventParts(*e)
	}
	if c.Tickets.Sensitive {
		arg, e.TicketFiltered = filterTicket(arg)
	}
	if e.TicketFiltered == "" {
		e.TicketFiltered = "checked"
	}
	e.Content = strings.TrimSpace(cmd + " " + arg)
	if e.TicketFiltered == "blocked" {
		e.Attachments = nil
	}
	e.MsgElements = nil
	raw, err := json.Marshal(e)
	p.Data = raw
	return true, err
}

func (s *Service) handleTicket(ctx context.Context, c Config, j *Job, e Event, ref *botMessageReference) (bool, error) {
	if !isGroupMessageEvent(j.EventType) {
		return false, nil
	}
	cmd, arg := command(e.Content, c.CustomCommands...)
	var owner, id int64
	if c.Tickets.Enabled && (cmd != "" || e.TicketFiltered != "") {
		err := s.db.QueryRowContext(ctx, `DELETE FROM qq_bot_pending_tickets WHERE app_id=$1 AND group_id=$2 AND member_id=$3 AND expires_at>NOW() RETURNING user_id`, c.AppID, j.GroupID, j.MemberID).Scan(&owner)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	if cmd == "" {
		arg = strings.TrimSpace(e.Content)
		if ref != nil && ref.TicketID > 0 {
			cmd = "工单回复"
			id = ref.TicketID
			owner = 0
		} else if owner > 0 {
			cmd = "工单"
		}
	} else {
		owner = 0
	}
	if !ticketCommand(cmd) {
		return e.TicketFiltered != "", nil
	}
	if j.EventType == groupMessageCreate && len(groupMentionIDs(e)) != 0 {
		addressed, err := s.groupMessageMentionsBot(ctx, c, e)
		if err != nil || !addressed {
			return true, err
		}
	}
	j.ReplyReference = e.MessageScene.value("msg_idx")
	text, err := s.ticketText(ctx, c, j, e, cmd, arg, id, owner)
	if err != nil {
		return true, err
	}
	err = s.send(ctx, c, *j, text, nil, 1)
	// Send the passive response before deleting its target. Recall is best effort
	// and must never cause a successful ticket write to be retried.
	if (j.TicketID > 0 && c.Tickets.RecallCreated) || (e.TicketFiltered == "blocked" && c.Tickets.Recall && c.Tickets.Enabled) {
		if token, tokenErr := s.token(ctx, c); tokenErr == nil {
			_, _ = s.qqRequestMethodWithToken(ctx, c, token, http.MethodDelete, "/v2/groups/"+url.PathEscape(j.GroupID)+"/messages/"+url.PathEscape(j.MessageID), nil)
		}
	}
	return true, err
}

func (s *Service) ticketText(ctx context.Context, c Config, j *Job, e Event, cmd, arg string, id, owner int64) (string, error) {
	t := c.Tickets
	if !t.Enabled || s.tickets == nil {
		return "群工单功能未开放", nil
	}
	user, err := boundUser(ctx, s.db, c.AppID, j.MemberID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && owner > 0 && owner != user {
		return bindFirst(c), nil
	}
	if err != nil {
		return "", err
	}
	link := ""
	if c.SitePublicURL != "" {
		link = " " + c.SitePublicURL + "/support-tickets"
	}
	filtered := e.TicketFiltered
	if t.Sensitive {
		clean, reason := filterTicket(arg)
		arg = clean
		if reason != "" {
			filtered = reason
		}
	}
	if filtered == "blocked" {
		return "未记入工单，请尽快撤回原消息，请使用网页工单" + link, nil
	}
	switch cmd {
	case "工单回复":
		if !t.Reply {
			return "群内工单回复未开放", nil
		}
		if id == 0 {
			pos := strings.IndexFunc(arg, unicode.IsSpace)
			if pos > 0 {
				id, err = strconv.ParseInt(strings.TrimPrefix(arg[:pos], "#"), 10, 64)
				if err != nil {
					id = 0
				}
				arg = strings.TrimSpace(arg[pos:])
			}
		}
		if id <= 0 || arg == "" {
			return "用法：工单回复 编号 内容", nil
		}
	case "工单":
		if !t.Create {
			return "群内建单未开放", nil
		}
		if arg == "" {
			if r := s.tickets.Ticket(ctx, user, 0, "check", "", nil); r.Text != "" {
				return r.Text, nil
			}
			_, err = s.db.ExecContext(ctx, `INSERT INTO qq_bot_pending_tickets VALUES($1,$2,$3,$4,NOW()+INTERVAL '10 minutes') ON CONFLICT(app_id,group_id,member_id) DO UPDATE SET expires_at=EXCLUDED.expires_at,user_id=EXCLUDED.user_id`, c.AppID, j.GroupID, j.MemberID, user)
			return "请把问题一句话发我，可带图", err
		}
	default:
		if !t.List {
			return "群内查单未开放", nil
		}
		return s.tickets.Ticket(ctx, user, 0, "list", "", nil).Text, nil
	}
	images := imageAttachments(e.Attachments)
	r := s.tickets.Ticket(ctx, user, id, "write", arg, images)
	if r.ID == 0 {
		return r.Text, nil
	}
	text := fmt.Sprintf("工单 #%d 已回复", r.ID)
	complex := utf8.RuneCountInString(arg) > 500 || len(images) >= 3
	if id == 0 {
		j.TicketID = r.ID
		text = fmt.Sprintf("工单 #%d 已提交", r.ID)
	} else if s.repeatedTicketReply(ctx, c, j, r) {
		complex = true
	}
	if filtered == "masked" {
		text += "\n已脱敏，完整信息请去网页补充"
	}
	if t.Guide && complex {
		text += "\n问题较复杂，请到网页继续沟通"
	} else if id == 0 && filtered != "masked" {
		text += "\n可在网页跟进"
	} else if filtered != "masked" {
		return text, nil
	}
	return text + link, nil
}

func (s *Service) repeatedTicketReply(ctx context.Context, c Config, j *Job, r TicketResult) bool {
	if len(r.Recent) == 0 {
		return false
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO qq_bot_ticket_replies VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, c.AppID, j.GroupID, r.ID, r.Recent[0])
	if err != nil || len(r.Recent) < 3 {
		return false
	}
	var count int
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM qq_bot_ticket_replies WHERE app_id=$1 AND group_id=$2 AND ticket_id=$3 AND message_id IN ($4,$5,$6)`, c.AppID, j.GroupID, r.ID, r.Recent[0], r.Recent[1], r.Recent[2]).Scan(&count)
	return err == nil && count == 3
}

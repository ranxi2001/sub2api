package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Follow the service DATA_DIR convention without importing the setup server.
func archiveRoot(create bool) (*os.Root, error) {
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "."
		if info, err := os.Stat("/app/data"); err == nil && info.IsDir() {
			dir = "/app/data"
		}
	}
	dir = filepath.Join(dir, "qqbot-images")
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil { //nolint:gosec // G703: dir derives from the operator-configured DATA_DIR (same convention as internal/setup); all file access below is confined by os.Root.
			return nil, err
		}
	}
	return os.OpenRoot(dir)
}

// Include the row generation so cleanup cannot remove a redelivery's files.
func archiveDir(t archiveTask, id int64) string {
	return codeHash(t.App) + "/" + codeHash(t.Group) + "/" + codeHash(t.Message) + "-" + strconv.FormatInt(id, 10)
}

func imageURL(u string) string {
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}

// The row is already committed. Only publish references after successful writes.
func (s *Service) copyArchiveImages(ctx context.Context, t archiveTask, id int64, files []archiveAttachment) {
	download, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dir := archiveDir(t, id)
	var root *os.Root
	count, total := 0, 0
	for i, f := range files {
		if !strings.HasPrefix(strings.ToLower(f.Type), "image/") || f.URL == "" {
			continue
		}
		count++
		if count > maxInputImages || total >= 20<<20 {
			break
		}
		if f.Size > 10<<20 {
			continue
		}
		data, err := s.imageDownload(download, imageURL(f.URL))
		total += len(data)
		if err == nil {
			err = validateInputImage(data)
		}
		if err != nil || total > 20<<20 {
			log.Print("qqbot archive image unavailable")
			continue
		}
		if root == nil {
			root, err = archiveRoot(true)
			if err != nil {
				log.Print("qqbot archive storage unavailable")
				return
			}
			defer func() { _ = root.Close() }()
			if root.MkdirAll(dir, 0700) != nil {
				log.Print("qqbot archive directory unavailable")
				return
			}
		}
		ref := dir + "/" + strconv.Itoa(i)
		if root.WriteFile(ref, data, 0600) != nil {
			log.Print("qqbot archive image write failed")
			_ = root.Remove(ref)
			continue
		}
		files[i].Ref = ref
	}
	if root == nil {
		return
	}
	raw, _ := json.Marshal(files)
	res, err := s.db.ExecContext(ctx, `UPDATE qq_bot_group_message_archive SET attachments=$2 WHERE id=$1`, id, string(raw))
	if err == nil {
		if n, _ := res.RowsAffected(); n == 1 {
			return
		}
	}
	log.Print("qqbot archive image publication failed")
	_ = root.RemoveAll(dir)
}

func readArchiveImage(ref string) ([]byte, error) {
	root, err := archiveRoot(false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(ref)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, (10<<20)+1))
	if err != nil {
		return nil, err
	}
	return data, validateInputImage(data)
}

func (s *Service) archiveFiles(ctx context.Context, app, group, message string) []archiveAttachment {
	if s.db == nil || message == "" {
		return nil
	}
	var raw []byte
	if s.db.QueryRowContext(ctx, `SELECT attachments FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid=$2 AND message_id=$3`, app, group, message).Scan(&raw) != nil {
		return nil
	}
	var files []archiveAttachment
	if json.Unmarshal(raw, &files) != nil {
		return nil
	}
	return files
}

// QQ may quote a ref_idx instead of the original ID. Coalesced ambient jobs
// retain only the newest ID, but their other sources still belong to the same
// member and job. The caller also matches the attachment URL before reading.
func (s *Service) inputArchiveFiles(ctx context.Context, c Config, e Event) []archiveAttachment {
	if s.db == nil || e.ID == "" {
		return nil
	}
	files := s.archiveFiles(ctx, c.AppID, e.GroupID, e.ID)
	if ref := e.referenceID(); ref != "" {
		var id string
		if s.db.QueryRowContext(ctx, `SELECT message_id FROM qq_bot_incoming_images WHERE app_id=$1 AND group_id=$2 AND (message_id=$3 OR ref_idx=$3) AND created_at>NOW()-INTERVAL '24 hours' ORDER BY created_at DESC LIMIT 1`, c.AppID, e.GroupID, ref).Scan(&id) == nil {
			ref = id
		}
		files = append(files, s.archiveFiles(ctx, c.AppID, e.GroupID, ref)...)
	}
	if !c.autonomousGroup(e.GroupID) {
		return files
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.attachments FROM qq_bot_autonomous_seen last
 JOIN qq_bot_autonomous_seen prior ON prior.app_id=last.app_id AND prior.group_id=last.group_id AND prior.member_id=last.member_id AND prior.job_id=last.job_id
 JOIN qq_bot_group_message_archive a ON a.app_id=prior.app_id AND a.group_openid=prior.group_id AND a.message_id=prior.message_id
 WHERE last.app_id=$1 AND last.group_id=$2 AND last.member_id=$3 AND last.message_id=$4 AND last.job_id<>'' AND prior.message_id<>$4 AND a.recalled_at IS NULL LIMIT $5`, c.AppID, e.GroupID, e.Author.MemberID, e.ID, maxAutonomousBatch)
	if err != nil {
		return files
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw []byte
		var more []archiveAttachment
		if rows.Scan(&raw) == nil && json.Unmarshal(raw, &more) == nil {
			files = append(files, more...)
		}
	}
	return files
}

// A reference is never accepted as a filesystem path supplied by the caller.
func (s *Service) ArchiveImage(ctx context.Context, group, message, ref string) ([]byte, error) {
	c, err := s.Config(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range s.archiveFiles(ctx, c.AppID, group, message) {
		if ref != "" && f.Ref == ref {
			return readArchiveImage(ref)
		}
	}
	return nil, os.ErrNotExist
}

func (s *Service) deleteExpiredArchives(ctx context.Context, c Config) error {
	// Keep the rows eligible for retry if the filesystem is temporarily unavailable.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `DELETE FROM qq_bot_group_message_archive WHERE id IN (
SELECT id FROM qq_bot_group_message_archive WHERE app_id=$1 AND event_time<NOW()-$2::integer*INTERVAL '24 hours'
ORDER BY event_time,id LIMIT 500 FOR UPDATE SKIP LOCKED) RETURNING id,group_openid,message_id`, c.AppID, c.ArchiveRetentionDays)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var dirs []string
	t := archiveTask{App: c.AppID}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id, &t.Group, &t.Message); err != nil {
			return err
		}
		dirs = append(dirs, archiveDir(t, id))
	}
	if err = rows.Err(); err != nil || len(dirs) == 0 {
		return err
	}
	root, err := archiveRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, dir := range dirs {
		if err = root.RemoveAll(dir); err != nil {
			return err
		}
	}
	return tx.Commit()
}

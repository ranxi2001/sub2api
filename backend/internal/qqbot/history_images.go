package qqbot

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/lib/pq"
)

const missingImage = "（本条附带图片，未能提供原图；需要复查细节时请重新发送。）"

func (s *Service) imageSource(ctx context.Context, files []archiveAttachment, url string) ([]byte, error) {
	for _, file := range files {
		if file.Ref != "" && imageURL(file.URL) == url {
			if data, err := readArchiveImage(file.Ref); err == nil {
				return data, nil
			}
			break
		}
	}
	return s.imageDownload(ctx, url)
}

// Resolve only keys that survived member isolation, idle expiry and token trimming.
// No signed URL or local path enters the stored/model history envelope.
func (s *Service) replayImages(ctx context.Context, c Config, group string, keys []string, recent []Message) {
	var ids []string
	for i, key := range keys {
		if recent[i].Role == "user" && strings.HasPrefix(key, "user:") && strings.Contains(recent[i].Content, "本条附带图片") {
			ids = append(ids, key[5:])
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	files := s.historyImageFiles(ctx, c, group, ids)
	remaining, total := maxInputImages, 0
	for i, key := range keys {
		if remaining == 0 {
			return
		}
		list := files[strings.TrimPrefix(key, "user:")]
		var images []archiveAttachment
		for _, f := range list {
			if f.URL != "" && strings.HasPrefix(strings.ToLower(f.Type), "image/") {
				images = append(images, f)
			}
		}
		if len(images) == 0 {
			continue
		}
		m := &recent[i]
		for _, f := range images[max(0, len(images)-remaining):] {
			remaining--
			data, err := s.imageSource(ctx, []archiveAttachment{f}, imageURL(f.URL))
			if err != nil || total+len(data) > 20<<20 {
				continue
			}
			inline, err := inputImageDataURL(data)
			if err != nil {
				continue
			}
			total += len(data)
			m.Images = append(m.Images, inline)
		}
		if len(m.Images) == len(images) {
			m.Content = strings.Replace(m.Content, missingImage, "（本条附带图片。）", 1)
		}
	}
}

// Current attachments (including an explicit quote) take priority. Keep tool
// indices local to that turn, and preserve the text of every displaced turn.
func appendCurrentMessage(history []Message, current Message) []Message {
	left := maxInputImages - len(current.Images)
	for i := len(history) - 1; i >= 0; i-- {
		m := &history[i]
		if len(m.Images) > left {
			m.Images = m.Images[len(m.Images)-left:]
			m.Content = strings.Replace(m.Content, "（本条附带图片。）", missingImage, 1)
		}
		left -= len(m.Images)
	}
	return append(history, current)
}

// The short-lived incoming locator cache covers the FIFO publication window
// and deployments with long-term archiving off. Recalled rows mask that cache.
func (s *Service) historyImageFiles(ctx context.Context, c Config, group string, ids []string) map[string][]archiveAttachment {
	files := map[string][]archiveAttachment{}
	load := func(query string, ids []string) {
		rows, err := s.db.QueryContext(ctx, query, c.AppID, group, pq.Array(ids))
		if err != nil {
			return
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			var raw []byte
			var list []archiveAttachment
			if rows.Scan(&id, &raw) == nil && json.Unmarshal(raw, &list) == nil {
				files[id] = list
			}
		}
	}
	if c.ArchiveEnabled {
		load(`SELECT message_id,CASE WHEN recalled_at IS NULL THEN attachments ELSE '[]'::jsonb END FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid=$2 AND message_id=ANY($3)`, ids)
	}
	var pending []string
	for _, id := range ids {
		if _, found := files[id]; !found {
			pending = append(pending, id)
		}
	}
	if len(pending) > 0 {
		load(`SELECT message_id,attachments FROM qq_bot_incoming_images WHERE app_id=$1 AND group_id=$2 AND message_id=ANY($3) AND created_at>NOW()-INTERVAL '24 hours'`, pending)
	}
	return files
}

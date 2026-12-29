//go:build integration

package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestVisionArchiveReplayAndRetention(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	h := newAutoHarness(t)
	s, c := h.s, h.c
	raw, err := migrations.FS.ReadFile("469_qq_bot_group_messages.sql")
	require.NoError(t, err)
	_, err = h.db.Exec(string(raw))
	require.NoError(t, err)
	c.ArchiveEnabled = true
	_, err = s.SaveConfig(ctx, c)
	require.NoError(t, err)
	png := testInputPNG(t)
	var downloads int
	s.imageDownload = func(_ context.Context, url string) ([]byte, error) {
		downloads++
		if strings.HasSuffix(url, "missing") {
			return nil, errors.New("expired")
		}
		return png, nil
	}
	var e Event
	for i := 0; i < 5; i++ {
		e = moderationEvent(fmt.Sprintf("fixture-%d", i), fmt.Sprintf("截图%d", i))
		e.Attachments = []Attachment{{ContentType: "image/png", URL: "https://example.invalid/" + e.ID}}
		data, err := json.Marshal(e)
		require.NoError(t, err)
		task := archiveTask{App: c.AppID, Group: e.GroupID, Message: e.ID, Data: data, At: time.Now().AddDate(0, 0, -31)}
		require.NoError(t, s.writeArchive(ctx, task))
		require.NoError(t, s.writeArchive(ctx, task))
		require.NoError(t, s.recordGroupEvent(ctx, c, e))
	}
	page, err := s.ListGroupMessages(ctx, ArchiveFilter{Page: 1, Size: 10})
	require.NoError(t, err)
	require.Len(t, page.Items, 5)
	var files []archiveAttachment
	require.NoError(t, json.Unmarshal(page.Items[0].Attachments, &files))
	require.Len(t, files, 1)
	ref := files[0].Ref
	require.NotEmpty(t, ref)
	require.Equal(t, e.Attachments[0].URL, files[0].URL)
	path := filepath.Join(dir, "qqbot-images", ref)
	require.FileExists(t, path)
	data, err := s.ArchiveImage(ctx, e.GroupID, e.ID, ref)
	require.NoError(t, err)
	require.Equal(t, png, data)
	_, err = s.ArchiveImage(ctx, "other-group", e.ID, ref)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = s.ArchiveImage(ctx, e.GroupID, e.ID, "../../other")
	require.ErrorIs(t, err, os.ErrNotExist)
	input, err := s.chatMessage(ctx, c, e, "解释截图", nil)
	require.NoError(t, err)
	require.Len(t, input.Images, 1)
	j := Job{GroupID: e.GroupID, MemberID: e.Author.MemberID}
	for _, history := range [][]Message{s.history(ctx, c, j), s.autonomousHistory(ctx, c, j, "继续")} {
		turns := history[len(history)-5:]
		require.Empty(t, turns[0].Images)
		require.Contains(t, turns[0].Content, missingImage)
		for i, m := range turns[1:] {
			require.Contains(t, m.Content, fmt.Sprintf("截图%d", i+1))
			require.Equal(t, input.Images, m.Images)
			require.NotContains(t, m.Content, "请重新发送")
		}
		combined := appendCurrentMessage(turns, input)
		require.Empty(t, combined[1].Images)
		require.Contains(t, combined[1].Content, missingImage)
		for _, m := range combined[2:] {
			require.Len(t, m.Images, 1)
		}
	}
	require.Equal(t, 5, downloads)
	e.ID = "failed"
	e.Attachments[0].URL = "https://example.invalid/missing"
	payload, err := json.Marshal(e)
	require.NoError(t, err)
	require.NoError(t, s.writeArchive(ctx, archiveTask{App: c.AppID, Group: e.GroupID, Message: e.ID, Data: payload, At: time.Now()}))
	failed := s.archiveFiles(ctx, c.AppID, e.GroupID, e.ID)
	require.Len(t, failed, 1)
	require.Empty(t, failed[0].Ref)
	require.Equal(t, e.Attachments[0].URL, failed[0].URL)
	missing, err := s.chatMessage(ctx, c, e, "截图", nil)
	require.NoError(t, err)
	require.Contains(t, missing.Content, missingImage)
	require.Equal(t, 7, downloads)
	require.NoError(t, s.cleanupArchive(ctx))
	require.NoFileExists(t, path)
	page, err = s.ListGroupMessages(ctx, ArchiveFilter{Page: 1, Size: 10})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "failed", page.Items[0].Message)
}

func TestVisionModerationAndLearnedPoster(t *testing.T) {
	h := newModerationHarness(t)
	ctx := t.Context()
	var calls atomic.Int32
	var decision atomic.Value
	png := testInputPNG(t)
	inline, err := inputImageDataURL(png)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), inline) {
			t.Error("missing image")
		}
		text := decision.Load().(string)
		if text == "offline" {
			w.WriteHeader(503)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, text)
	}))
	defer server.Close()
	h.c.BaseURL = server.URL + "/v1"
	h.c.Moderation.Ad.Enabled = true
	h.c.Moderation.Ad.Notify = false
	h.c.Moderation.Ad.NewMemberEnabled = false
	h.save(t)
	h.s.imageDownload = func(context.Context, string) ([]byte, error) { return png, nil }
	check := func(id string, want bool) {
		t.Helper()
		e := moderationEvent(id, "截图")
		e.Attachments = []Attachment{{ContentType: "image/png", URL: "https://example.invalid/sample"}}
		blocked, err := h.s.moderateIncoming(ctx, h.c, e)
		require.NoError(t, err)
		require.Equal(t, want, blocked)
	}
	const ad = `{"verdict":"ad","confidence":0.98,"contact":true,"price_or_rate":true,"recruitment":false}`
	for i, answer := range []string{strings.Replace(ad, "ad", "normal", 1), strings.Replace(ad, "ad", "uncertain", 1), strings.Replace(ad, "0.98", "0.8", 1), "bad json", "offline"} {
		decision.Store(answer)
		check(fmt.Sprintf("safe-%d", i), false)
	}
	require.Empty(t, h.records(t))
	require.EqualValues(t, 5, calls.Load())
	decision.Store(ad)
	h.c.Moderation.Ad.VisionEnabled = false
	h.save(t)
	check("disabled", false)
	require.EqualValues(t, 5, calls.Load())
	h.c.Moderation.Ad.VisionEnabled = true
	h.save(t)
	check("poster", true)
	h.drain(t)
	records := h.records(t)
	require.Len(t, records, 1)
	require.Equal(t, "ad_vision", records[0].Reason)
	require.Len(t, h.mutes, 1)
	require.Equal(t, []string{"poster"}, h.recalls)
	h.c, err = h.s.Config(ctx)
	require.NoError(t, err)
	require.Len(t, h.c.Moderation.Ad.Fingerprints, 1)
	hash, err := posterHash(png)
	require.NoError(t, err)
	require.Equal(t, hash, h.c.Moderation.Ad.Fingerprints[0].Hash)
	check("poster", true)
	require.Len(t, h.records(t), 1)
	check("repeat-poster", true)
	h.drain(t)
	require.EqualValues(t, 6, calls.Load())
	require.Equal(t, "ad_fingerprint", h.records(t)[0].Reason)
	var count int
	require.NoError(t, h.db.QueryRow(`SELECT count FROM qq_bot_daily_usage WHERE scope='all' AND kind='chat'`).Scan(&count))
	require.Equal(t, 6, count)
}

func TestVisionDirectQuestionAndFollowup(t *testing.T) {
	ctx := t.Context()
	s := savedBot(t, testDB(t))
	c, err := s.Config(ctx)
	require.NoError(t, err)
	png := testInputPNG(t)
	inline, err := inputImageDataURL(png)
	require.NoError(t, err)
	s.imageDownload = func(context.Context, string) ([]byte, error) { return png, nil }
	var replies atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"fixture","expires_in":7200}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), inline) || !strings.Contains(string(body), `"type":"image_url"`) {
				t.Error("image part absent")
				w.WriteHeader(400)
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"截图显示模型不可用"}}]}`)
		case "/v2/users/peer/messages":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), "截图显示模型不可用") {
				replies.Add(1)
			}
			fmt.Fprint(w, `{"id":"fixture-answer"}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	s.qqURL, s.tokenURL = server.URL, server.URL+"/token"
	c.BaseURL = server.URL + "/v1"
	c.AllowedGroups = append(c.AllowedGroups, "c2c:peer")
	_, err = s.SaveConfig(ctx, c)
	require.NoError(t, err)
	for _, payload := range []string{`{"id":"question","author":{"user_openid":"peer"},"content":"为什么用不了","attachments":[{"content_type":"image/png","url":"https://example.invalid/pic"}]}`, `{"id":"followup","author":{"user_openid":"peer"},"content":"再看一下"}`} {
		require.NoError(t, s.Enqueue(ctx, c, Payload{Type: directMessageCreate, Data: json.RawMessage(payload)}))
		s.runOne(ctx)
	}
	require.EqualValues(t, 2, replies.Load())
}

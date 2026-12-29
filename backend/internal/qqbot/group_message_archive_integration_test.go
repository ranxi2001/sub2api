//go:build integration

package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestGroupMessageArchive(t *testing.T) {
	db := testDB(t)
	s := New(db, nil, false, nil)
	s.imageDownload = func(context.Context, string) ([]byte, error) { return nil, errors.New("offline") }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sql, err := migrations.FS.ReadFile("469_qq_bot_group_messages.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = db.Exec(string(sql))
		require.NoError(t, err)
	}
	c := DefaultConfig()
	c.AppID = "app"
	c.AllowedGroups = []string{"group"}
	c.HistoryMessages = 0
	save := func() {
		raw, err := json.Marshal(c)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO settings(key,value) VALUES('qq_bot_config',$1) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(raw))
		require.NoError(t, err)
	}
	save()
	go s.runArchive(ctx)
	now := time.Now().UTC().Truncate(time.Second)
	old := now.AddDate(0, 0, -31)
	send := func(group, id, member, text string, at time.Time) {
		raw, err := json.Marshal(map[string]any{"group_openid": group, "id": id, "author": map[string]string{"member_openid": member, "username": "昵称"}, "content": text, "timestamp": at, "attachments": []any{map[string]string{"filename": "a", "content_type": "image/png", "url": "https://example.org/a", "extra": "ignored"}}})
		require.NoError(t, err)
		require.NoError(t, s.Enqueue(ctx, c, Payload{Type: groupMessageCreate, Data: raw}))
	}
	send("group", "off", "a", "普通", now)
	c.ArchiveEnabled = true
	save()
	send("other", "excluded", "a", "普通", now)
	send("group", "old", "a", "过期", old)
	send("group", "old", "a", "重复", old)
	send("group", "new", "b", "工单%_"+strings.Repeat("字", 4000), now)
	list := func(f ArchiveFilter) ArchivePage {
		f.Page = 1
		f.Size = 20
		p, err := s.ListGroupMessages(ctx, f)
		require.NoError(t, err)
		return p
	}
	require.Eventually(t, func() bool { return list(ArchiveFilter{Member: "b"}).Total == 1 }, 3*time.Second, 10*time.Millisecond)
	p := list(ArchiveFilter{})
	require.Len(t, p.Items, 2)
	require.Equal(t, "过期", p.Items[1].Text)
	m := p.Items[0]
	require.Equal(t, 4000, len([]rune(m.Text)))
	require.Equal(t, "昵称", m.Nickname)
	require.JSONEq(t, `[{"filename":"a","content_type":"image/png","url":"https://example.org/a"}]`, string(m.Attachments))
	for _, f := range []ArchiveFilter{{Keyword: "%_"}, {Since: &now}, {Member: "b"}, {Group: "group", Keyword: "工单"}} {
		p = list(f)
		require.Len(t, p.Items, 1)
		require.Equal(t, "new", p.Items[0].Message)
	}
	require.Zero(t, list(ArchiveFilter{Group: "other"}).Total)
	require.Equal(t, "old", list(ArchiveFilter{Until: &now}).Items[0].Message)
	c.ArchiveRetentionDays = 0
	save()
	require.NoError(t, s.cleanupArchive(ctx))
	require.EqualValues(t, 2, list(ArchiveFilter{}).Total)
	c.ArchiveRetentionDays = 30
	save()
	require.NoError(t, s.cleanupArchive(ctx))
	p = list(ArchiveFilter{})
	require.Len(t, p.Items, 1)
	require.Equal(t, "new", p.Items[0].Message)
}

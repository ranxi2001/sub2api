//go:build integration

package qqbot

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type pgTicketFixture struct{ db *sql.DB }

func (f pgTicketFixture) Ticket(ctx context.Context, user, id int64, action, body string, images []Attachment) TicketResult {
	switch action {
	case "check":
		return TicketResult{}
	case "list":
		return TicketResult{Text: "#1 待处理"}
	}
	var message int64
	err := f.db.QueryRowContext(ctx, `INSERT INTO writes(owner_id,ticket,body,images) SELECT $1,$2,$3,$4 WHERE $2::bigint=0 OR EXISTS (SELECT 1 FROM writes WHERE id=$2 AND owner_id=$1) RETURNING id`, user, id, body, len(images)).Scan(&message)
	if err == sql.ErrNoRows {
		return TicketResult{Text: "未找到你的工单"}
	}
	if err != nil {
		return TicketResult{Text: err.Error()}
	}
	if id == 0 {
		return TicketResult{ID: message}
	}
	return TicketResult{ID: id, Recent: []int64{message, message - 1, message - 2}}
}

func TestQQTicketsDelivery(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	_, err := db.Exec(`CREATE TABLE writes(id BIGSERIAL PRIMARY KEY, owner_id BIGINT,ticket BIGINT,body TEXT,images INT)`)
	require.NoError(t, err)
	s := savedBot(t, db)
	s.SetTickets(pgTicketFixture{db})
	c, err := s.Config(ctx)
	require.NoError(t, err)
	require.Equal(t, defaultTicketConfig(), c.Tickets)
	require.False(t, c.Tickets.Enabled || c.Tickets.Recall || c.Tickets.RecallCreated)
	c.Tickets.Enabled = true
	c.Tickets.Recall = true
	c.Tickets.RecallCreated = true
	var recalls atomic.Int32
	replies := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			fmt.Fprint(w, `{"access_token":"test","expires_in":7200}`)
		case r.Method == http.MethodDelete:
			require.True(t, strings.HasPrefix(r.URL.Path, "/v2/groups/group/messages/"))
			recalls.Add(1)
			fmt.Fprint(w, `{}`)
		default:
			reply := readQQTestReply(t, r)
			replies <- reply.text()
			fmt.Fprintf(w, `{"id":"sent-%s","ext_info":{"ref_idx":"ref-%s"}}`, reply.MsgID, reply.MsgID)
		}
	}))
	defer server.Close()
	s.qqURL, s.tokenURL = server.URL, server.URL+"/token"
	c.SitePublicURL = server.URL
	_, err = s.SaveConfig(ctx, c)
	require.NoError(t, err)
	bind(t, db, user(t, db), "member")
	bind(t, db, user(t, db), "other")
	send := func(id, member, body, ref string) string {
		t.Helper()
		e := sharedTestEvent(id, "group", member, body)
		if ref != "" {
			e.MessageScene.Ext = []string{"ref_msg_idx=" + ref}
		}
		if id == "create" {
			e.Attachments = []Attachment{{ContentType: "image/png"}}
		}
		enqueueSharedTestEvent(t, s, c, e, groupMessageCreate)
		s.runOne(ctx)
		select {
		case text := <-replies:
			return text
		default:
			t.Fatalf("no reply for %s", id)
			return ""
		}
	}
	require.Contains(t, send("unknown", "unknown", "工单 测试", ""), "/profile")
	require.Contains(t, send("blocked", "member", "工单 password=secretvalue", ""), "未记入工单")
	require.EqualValues(t, 1, recalls.Load())
	require.Contains(t, send("ask", "member", "工单", ""), "一句话")
	reply := send("create", "member", "电话13812345678", "")
	require.Contains(t, reply, "工单 #1 已提交")
	require.Contains(t, reply, "已脱敏")
	require.Contains(t, reply, "/support-tickets")
	require.NotContains(t, reply, "138")
	require.EqualValues(t, 2, recalls.Load())
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM qq_bot_jobs WHERE payload::text LIKE '%secretvalue%' OR payload::text LIKE '%13812345678%'`).Scan(&count))
	require.Zero(t, count)
	var body string
	require.NoError(t, db.QueryRow(`SELECT body FROM writes WHERE id=1 AND images=1`).Scan(&body))
	require.Equal(t, "电话138****5678", body)
	require.Contains(t, send("other", "other", "补充", "ref-create"), "未找到")
	require.Contains(t, send("own", "member", "补充", "ref-create"), "#1 已回复")
	require.Contains(t, send("second", "member", "工单回复 #1 继续", ""), "#1 已回复")
	require.Contains(t, send("third", "member", "工单回复 1 继续", ""), "网页继续")
	require.EqualValues(t, 2, recalls.Load())
	send("ask2", "member", "工单", "")
	require.Contains(t, send("list", "member", "我的工单", ""), "待处理")
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM qq_bot_pending_tickets`).Scan(&count))
	require.Zero(t, count)
	send("ask3", "member", "工单", "")
	_, err = db.Exec(`UPDATE qq_bot_pending_tickets SET expires_at=NOW()-interval '1 second'`)
	require.NoError(t, err)
	e := sharedTestEvent("expired", "group", "member", "正常群聊")
	active, err := s.prepareTicket(ctx, c, &Payload{Type: groupMessageCreate}, &e)
	require.NoError(t, err)
	require.False(t, active)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM writes`).Scan(&count))
	require.Equal(t, 4, count)
}

func TestQQTicketsPatterns(t *testing.T) {
	for _, name := range []string{"工单回复", "工单", "我的工单", "工单查询"} {
		cmd, arg := command(name + " 12 内容")
		require.Equal(t, name, cmd)
		require.Equal(t, "12 内容", arg)
	}
	for _, secret := range []string{"sk-1234567890abcdef", "sk-proj-1234567890abcdef", "ghp_test", "gho_test", "github_pat_test", "AKIA1234567890123456", "xoxr-test", "-----BEGIN RSA PRIVATE KEY-----", "密码：abc", "密钥 = abc", "password test", "123456789012345", "12345678901234567X"} {
		_, reason := filterTicket(secret)
		require.Equal(t, "blocked", reason, secret)
	}
}

func TestQQTicketsSection(t *testing.T) {
	ctx := context.Background()
	s := savedBot(t, testDB(t))
	c, err := s.Config(ctx)
	require.NoError(t, err)
	version := sectionVersion(c, "tickets")
	draft := DefaultConfig()
	draft.Tickets.Enabled = true
	draft.Tickets.RecallCreated = true
	draft.Tickets.Sensitive = false
	draft.Tickets.Recall = true
	_, err = s.SaveConfigSection(ctx, "tickets", version, draft)
	require.ErrorContains(t, err, "敏感拦截")
	draft.Tickets.Recall = false
	saved, err := s.SaveConfigSection(ctx, "tickets", version, draft)
	require.NoError(t, err)
	require.Equal(t, c.AppID, saved.AppID)
	require.Equal(t, draft.Tickets, saved.Tickets)
	require.NotEqual(t, version, sectionVersion(saved, "tickets"))
}

func TestQQTicketGuidanceAndControls(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	s := savedBot(t, db)
	_, err := db.Exec(`CREATE TABLE writes(id BIGSERIAL PRIMARY KEY,owner_id BIGINT,ticket BIGINT,body TEXT,images INT)`)
	require.NoError(t, err)
	s.SetTickets(pgTicketFixture{db})
	bind(t, db, user(t, db), "member")
	c, err := s.Config(ctx)
	require.NoError(t, err)
	ask := func(cmd, body string, n int) string {
		t.Helper()
		e := Event{}
		for range n {
			e.Attachments = append(e.Attachments, Attachment{ContentType: "image/png"})
		}
		text, err := s.ticketText(ctx, c, &Job{MemberID: "member", GroupID: "group"}, e, cmd, body, 0, 0)
		require.NoError(t, err)
		require.NotContains(t, text, "正文")
		return text
	}
	require.Contains(t, ask("工单", "正文", 0), "未开放")
	c.Tickets.Enabled = true
	require.NotContains(t, ask("工单", strings.Repeat("字", 500), 2), "复杂")
	require.Contains(t, ask("工单", strings.Repeat("字", 501), 0), "复杂")
	require.Contains(t, ask("工单", "正文", 3), "复杂")
	c.Tickets.Guide = false
	require.NotContains(t, ask("工单", "正文", 3), "复杂")
	c.Tickets.Create, c.Tickets.Reply, c.Tickets.List = false, false, false
	for _, cmd := range []string{"工单", "工单回复", "工单查询", "我的工单"} {
		require.Contains(t, ask(cmd, "正文", 0), "未开放")
	}
}

//go:build integration

package qqbot

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func archiveManualMessage(t *testing.T, h *moderationHarness, group, message, member string) {
	t.Helper()
	_, err := h.db.Exec(`INSERT INTO qq_bot_group_message_archive(app_id,group_openid,message_id,member_openid,member_nickname,content_text,mentions_bot,event_time) VALUES($1,$2,$3,$4,'member','fixture',false,NOW())`, h.c.AppID, group, message, member)
	require.NoError(t, err)
}

func manualHarness(t *testing.T) *moderationHarness {
	t.Helper()
	h := newModerationHarness(t)
	for _, name := range []string{"469_qq_bot_group_messages.sql", "476_qq_bot_unmute.sql"} {
		raw, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		_, err = h.db.Exec(string(raw))
		require.NoError(t, err)
	}
	return h
}

func TestManualModerationActionsAndOwnership(t *testing.T) {
	h := manualHarness(t)
	archiveManualMessage(t, h, "group", "msg-1", "member-openid-1")
	base := ManualModerationRequest{AppID: h.c.AppID, GroupID: "group", MuteSeconds: 600, Reason: "人工巡检确认广告"}

	req := base
	req.Action, req.MessageID = "recall", "msg-1"
	recall, err := h.s.ManualModeration(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "succeeded", recall.RecallStatus)
	var recalled bool
	require.NoError(t, h.db.QueryRow(`SELECT recalled_at IS NOT NULL FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid='group' AND message_id='msg-1'`, h.c.AppID).Scan(&recalled))
	require.True(t, recalled)
	again, err := h.s.ManualModeration(context.Background(), req)
	require.NoError(t, err)
	require.True(t, again.AlreadyActioned)

	archiveManualMessage(t, h, "group", "msg-2", "member-openid-1")
	req.Action, req.MessageID = "mute", ""
	req.MemberID = "member-openid-1"
	before := time.Now()
	mute, err := h.s.ManualModeration(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "succeeded", mute.MuteStatus)
	h.mu.Lock()
	require.GreaterOrEqual(t, h.mutes[len(h.mutes)-1], before.Add(590*time.Second))
	require.LessOrEqual(t, h.mutes[len(h.mutes)-1], before.Add(610*time.Second))
	require.Len(t, h.recalls, 1)
	h.mu.Unlock()

	archiveManualMessage(t, h, "group", "msg-3", "member-openid-2")
	req.Action, req.MessageID, req.MemberID = "recall_and_mute", "msg-3", "member-openid-2"
	both, err := h.s.ManualModeration(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "succeeded", both.RecallStatus)
	require.Equal(t, "succeeded", both.MuteStatus)

	for _, invalid := range []ManualModerationRequest{
		{AppID: h.c.AppID, GroupID: "group", Action: "recall", MessageID: "msg-outside", Reason: "fixture"},
		{AppID: h.c.AppID, GroupID: "group", Action: "mute", MemberID: "member-outside", MuteSeconds: 60, Reason: "fixture"},
		{AppID: h.c.AppID, GroupID: "outside", Action: "recall", MessageID: "msg-1", Reason: "fixture"},
	} {
		invalid.AppID = h.c.AppID
		_, err := h.s.ManualModeration(context.Background(), invalid)
		require.Error(t, err)
	}
	var count int
	require.NoError(t, h.db.QueryRow(`SELECT count(*) FROM qq_bot_moderation_incidents WHERE reason LIKE 'manual:%'`).Scan(&count))
	require.Equal(t, 3, count)
	var reason string
	require.NoError(t, h.db.QueryRow(`SELECT reason FROM qq_bot_moderation_incidents WHERE id=$1`, both.IncidentID).Scan(&reason))
	require.Equal(t, manualModerationReasonPrefix+base.Reason, reason)
}

func TestManualUnmute(t *testing.T) {
	h := manualHarness(t)
	archiveManualMessage(t, h, "group", "msg", "target")
	ctx := context.Background()
	req := ManualModerationRequest{AppID: h.c.AppID, GroupID: "group", Action: "unmute", MemberID: "target", Reason: "误判", ActorID: 42}
	for _, tc := range []struct {
		member  string
		actor   int64
		seconds int
		want    error
	}{
		{"", 42, 0, ErrManualModerationInvalid},
		{"target", 0, 0, ErrManualModerationInvalid},
		{"target", 42, 60, ErrManualModerationInvalid},
		{"outside", 42, 0, ErrManualModerationScope},
	} {
		bad := req
		bad.MemberID, bad.ActorID, bad.MuteSeconds = tc.member, tc.actor, tc.seconds
		_, err := h.s.ManualModeration(ctx, bad)
		require.ErrorIs(t, err, tc.want)
	}
	require.Empty(t, h.records(t))
	for _, status := range []string{"succeeded", "failed"} {
		t.Run(status, func(t *testing.T) {
			_, err := h.db.Exec(`INSERT INTO qq_bot_moderation_members(app_id,sandbox,group_id,member_id,cooldown_until) VALUES($1,$2,'group','target',NOW()+INTERVAL '5 minutes') ON CONFLICT(app_id,sandbox,group_id,member_id) DO UPDATE SET cooldown_until=EXCLUDED.cooldown_until`, h.c.AppID, h.c.Sandbox)
			require.NoError(t, err)
			requests := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v2/groups/group/restrict_chat_setting" {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				body, _ := io.ReadAll(r.Body)
				requests <- string(body)
				if status == "failed" {
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			defer server.Close()
			h.s.qqURL = server.URL
			out, err := h.s.ManualModeration(ctx, req)
			if status == "failed" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Len(t, requests, 1)
			require.JSONEq(t, `{"members":[{"op":"del","member_openid":"target","mute_expire_at":""}]}`, <-requests)
			require.Equal(t, status, out.MuteStatus)
			require.Len(t, out.OperationIDs, 1)
			var audited bool
			require.NoError(t, h.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM qq_bot_moderation_incidents i JOIN qq_bot_moderation_operations o ON o.incident_id=i.id WHERE i.id=$1 AND o.id=$2 AND i.actor_id=42 AND i.member_id='target' AND i.mute_seconds=0 AND i.created_at IS NOT NULL AND o.kind='unmute' AND o.status=$3 AND o.finished_at IS NOT NULL)`, out.IncidentID, out.OperationIDs[0], status).Scan(&audited))
			require.True(t, audited)
			e := moderationEvent(status, "正常发言")
			e.Author.MemberID = req.MemberID
			blocked, err := h.s.moderateIncoming(ctx, h.c, e)
			require.NoError(t, err)
			require.Equal(t, status == "failed", blocked)
		})
	}
}

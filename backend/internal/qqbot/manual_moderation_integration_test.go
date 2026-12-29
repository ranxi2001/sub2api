//go:build integration

package qqbot

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func archiveManualMessage(t *testing.T, h *moderationHarness, group, message, member string) {
	t.Helper()
	_, err := h.db.Exec(`INSERT INTO qq_bot_group_message_archive(app_id,group_openid,message_id,member_openid,member_nickname,content_text,mentions_bot,event_time) VALUES($1,$2,$3,$4,'member','fixture',false,NOW())`, h.c.AppID, group, message, member)
	require.NoError(t, err)
}

func TestManualModerationActionsAndOwnership(t *testing.T) {
	h := newModerationHarness(t)
	_, err := h.db.Exec(`CREATE TABLE qq_bot_group_message_archive (id BIGSERIAL PRIMARY KEY, app_id TEXT NOT NULL, group_openid TEXT NOT NULL, message_id TEXT NOT NULL, member_openid TEXT NOT NULL, member_nickname TEXT NOT NULL, content_text TEXT NOT NULL, attachments JSONB NOT NULL DEFAULT '[]', mentions_bot BOOLEAN NOT NULL, event_time TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), recalled_at TIMESTAMPTZ, UNIQUE(app_id,group_openid,message_id))`)
	require.NoError(t, err)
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

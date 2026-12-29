//go:build integration

package qqbot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdvertisementTextUsesModerationQueueAndLocalizedNotice(t *testing.T) {
	h := newModerationHarness(t)
	h.c.Moderation.Ad.Enabled = true
	h.c.Moderation.Ad.TextEnabled = true
	h.c.Moderation.Ad.FingerprintEnabled = false
	h.c.Moderation.Ad.NewMemberEnabled = false
	h.c.Moderation.Ad.Notify = true
	h.c.Moderation.Ad.NotificationLocale = "en"
	h.save(t)

	e := moderationEvent("ad-message", "0.03 不降智")
	blocked, err := h.s.moderateIncoming(context.Background(), h.c, e)
	require.NoError(t, err)
	require.True(t, blocked)
	h.drain(t)

	records := h.records(t)
	require.Len(t, records, 1)
	require.Equal(t, "ad_text", records[0].Reason)
	h.mu.Lock()
	defer h.mu.Unlock()
	require.Len(t, h.mutes, 1)
	require.Equal(t, []string{"ad-message"}, h.recalls)
	require.Equal(t, []string{"An advertising message was blocked."}, h.notices)
}

func TestStrictNewMemberImageOnlyRecalls(t *testing.T) {
	h := newModerationHarness(t)
	h.c.Moderation.Ad.Enabled = true
	h.c.Moderation.Ad.TextEnabled = true
	h.c.Moderation.Ad.FingerprintEnabled = false
	h.c.Moderation.Ad.NewMemberEnabled = true
	h.c.Moderation.Ad.StrictNewMemberImages = true
	h.c.Moderation.Ad.Notify = false
	h.save(t)

	e := moderationEvent("new-image", "0.03 不降智")
	e.Attachments = []Attachment{{URL: "https://fixture.invalid/poster.png", ContentType: "image/png"}}
	blocked, err := h.s.moderateIncoming(context.Background(), h.c, e)
	require.NoError(t, err)
	require.True(t, blocked)
	h.drain(t)
	records := h.records(t)
	require.Len(t, records, 1)
	require.Equal(t, "new_member_image", records[0].Reason)
	require.Zero(t, records[0].MuteSeconds)
	h.mu.Lock()
	defer h.mu.Unlock()
	require.Empty(t, h.mutes)
	require.Equal(t, []string{"new-image"}, h.recalls)
}

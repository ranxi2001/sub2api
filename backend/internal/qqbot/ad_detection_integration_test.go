//go:build integration

package qqbot

import (
	"context"
	"encoding/json"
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

	e := moderationEvent("ad-message", "0.03 不降智 官转")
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

func TestAdvertisementOwnElements(t *testing.T) {
	poster := MessageElement{Content: "0.03 原生 官转 批发", Attachments: []Attachment{{URL: "https://fixture.invalid/poster.png", ContentType: "image/png"}}}
	for _, tc := range []struct {
		name    string
		strict  bool
		element MessageElement
		reason  string
		mute    bool
	}{
		{"quoted ad", false, MessageElement{MessageType: 103, MsgElements: []MessageElement{poster}}, "", false},
		{"quoted directly", true, MessageElement{MessageType: 103, Content: poster.Content, Attachments: poster.Attachments}, "", false},
		{"nested image", true, MessageElement{Content: "原生", MsgElements: []MessageElement{{Attachments: poster.Attachments}}}, "", false},
		{"own ad", false, poster, "ad_text", true},
		{"strict own image", true, MessageElement{Content: "原生", Attachments: poster.Attachments}, "new_member_image", false},
		{"non-strict own image", false, MessageElement{Content: "原生", Attachments: poster.Attachments}, "new_member_image", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newModerationHarness(t)
			ad := &h.c.Moderation.Ad
			ad.Enabled, ad.StrictNewMemberImages = true, tc.strict
			ad.Notify = false
			if tc.reason != "" {
				ad.VisionEnabled, ad.FingerprintEnabled = false, false
			}
			h.s.imageDownload = func(context.Context, string) ([]byte, error) { t.Error("unexpected image download"); return nil, nil }
			h.save(t)
			e := moderationEvent("question", "这个是哪个分组的")
			e.MsgElements = []MessageElement{tc.element}
			blocked, err := h.s.moderateIncoming(context.Background(), h.c, e)
			require.NoError(t, err)
			require.Equal(t, tc.reason != "", blocked)
			h.drain(t)
			records := h.records(t)
			chatText, images := eventParts(e)
			if tc.name == "quoted ad" {
				require.Contains(t, chatText, poster.Content)
			}
			require.Len(t, images, 1)
			if tc.reason == "" {
				require.Empty(t, records)
				require.Empty(t, h.recalls)
			} else {
				require.Len(t, records, 1)
				require.Equal(t, tc.reason, records[0].Reason)
				require.Equal(t, []string{e.ID}, h.recalls)
			}
			require.Equal(t, tc.mute, len(h.mutes) > 0)
		})
	}
}

func TestAdvertisementMuteGrades(t *testing.T) {
	h := newModerationHarness(t)
	ad := &h.c.Moderation.Ad
	ad.Enabled, ad.Notify, ad.Threshold = true, false, 3
	h.save(t)
	normal := h.c.Moderation.MuteMinutes * 60
	for _, tc := range []struct {
		id, member, text string
		seconds          int
	}{
		{"threshold", "first", "0.03 原生", 0},
		{"plus-one", "second", "0.03 原生 官转", 0},
		{"plus-two", "repeat", "0.03 原生 官转 批发", normal},
		{"repeat", "repeat", "0.03 原生", h.c.Moderation.EscalatedMuteMinutes * 60},
		{"link", "link", "0.03 https://example.test", normal},
		{"contact", "contact", "0.03 微信 seller", normal},
	} {
		t.Run(tc.id, func(t *testing.T) {
			e := moderationEvent(tc.id, tc.text)
			e.Author.MemberID = tc.member
			before := len(h.mutes)
			blocked, err := h.s.moderateIncoming(context.Background(), h.c, e)
			require.NoError(t, err)
			require.True(t, blocked)
			h.drain(t)
			require.Contains(t, h.recalls, e.ID)
			require.Equal(t, tc.seconds, h.records(t)[0].MuteSeconds)
			require.Equal(t, tc.seconds > 0, len(h.mutes) > before)
		})
	}
}

func TestStrictNewMemberFace(t *testing.T) {
	h := newModerationHarness(t)
	ad := &h.c.Moderation.Ad
	ad.Enabled, ad.NewMemberEnabled, ad.StrictNewMemberImages = true, true, true
	ad.Notify = false
	h.save(t)
	e := moderationEvent("face-only", "")
	require.NoError(t, json.Unmarshal([]byte(`{"msg_elements":[{"type":"face","faceType":6,"attachments":[{"content_type":"image/png","url":"https://fixture.invalid/face.png"}]}]}`), &e))
	blocked, err := h.s.moderateIncoming(context.Background(), h.c, e)
	require.NoError(t, err)
	require.False(t, blocked)
	h.drain(t)
	require.Empty(t, h.records(t))
	require.Empty(t, h.recalls)
	require.Empty(t, h.mutes)

	e.ID = "face-and-image"
	e.Attachments = []Attachment{{URL: "https://fixture.invalid/photo.png", ContentType: "image/png"}}
	blocked, err = h.s.moderateIncoming(context.Background(), h.c, e)
	require.NoError(t, err)
	require.True(t, blocked)
	h.drain(t)
	records := h.records(t)
	require.Len(t, records, 1)
	require.Equal(t, "new_member_image", records[0].Reason)
	require.Equal(t, []string{e.ID}, h.recalls)
	require.Empty(t, h.mutes)
}

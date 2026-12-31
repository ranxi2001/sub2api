package qqbot

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAdTextScoring(t *testing.T) {
	cfg := DefaultModerationConfig().Ad
	cases := []struct {
		name, text string
		score      int
		reason     string
	}{
		{"keyword plus price", "0.03 不降智", 3, "ad_text"},
		{"multiple keywords", "原生官转，渠道价", 3, "ad_text"},
		{"numeric offer code", "007 原生", 3, "ad_text"},
		{"pricing pattern", "每个号 9.9 元/天", 2, "ad_text"},
		{"link and contact", "加 vx: seller123 https://example.test", 2, "ad_text"},
		{"single keyword", "这个模型不降智吗", 1, ""},
		{"ordinary price question", "这个模型多少钱", 0, ""},
		{"official documentation", "参考 https://platform.openai.com/docs/guides/text", 1, ""},
		{"ordinary discussion", "原生支持的功能是什么？", 1, ""},
		{"contact only", "QQ: 12345678", 1, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := scoreAdText(cfg, tc.text)
			require.Equal(t, tc.score, result.Score)
			require.Equal(t, tc.reason, adTextReason(result, cfg.Threshold))
		})
	}
}

func TestPosterHashDistanceAndNearCopies(t *testing.T) {
	base := image.NewGray(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 96; x++ {
			if x > 45 {
				base.SetGray(x, y, color.Gray{Y: 220})
			} else {
				base.SetGray(x, y, color.Gray{Y: 20})
			}
		}
	}
	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, base))
	hash, err := posterHash(encoded.Bytes())
	require.NoError(t, err)
	require.Len(t, hash, 16)
	resized := image.NewGray(image.Rect(0, 0, 192, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 192; x++ {
			resized.SetGray(x, y, base.GrayAt(x/2, y/2))
		}
	}
	encoded.Reset()
	require.NoError(t, png.Encode(&encoded, resized))
	near, err := posterHash(encoded.Bytes())
	require.NoError(t, err)
	require.LessOrEqual(t, hashDistance(hash, near), 6)
	encoded.Reset()
	require.NoError(t, jpeg.Encode(&encoded, base, &jpeg.Options{Quality: 55}))
	compressed, err := posterHash(encoded.Bytes())
	require.NoError(t, err)
	require.LessOrEqual(t, hashDistance(hash, compressed), 6)
	require.True(t, posterMatches(hash, []PosterFingerprint{{Hash: near}}, 6))
	require.False(t, validPosterFingerprint(PosterFingerprint{Hash: "not-a-hash"}))
	require.Equal(t, 64, hashDistance("0000000000000000", "ffffffffffffffff"))
	require.Equal(t, 0, hashDistance(hash, hash))
}

func TestNewMemberWindow(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cfg := DefaultModerationConfig().Ad
	cfg.NewMemberMinutes, cfg.NewMemberMessages = 30, 3
	for _, tc := range []struct {
		joined time.Time
		count  int
		want   bool
	}{{now.Add(-29 * time.Minute), 20, true}, {now.Add(-30 * time.Minute), 20, false}, {now.Add(-2 * time.Hour), 3, true}, {now.Add(-2 * time.Hour), 4, false}} {
		require.Equal(t, tc.want, newModerationMember(cfg, tc.joined, tc.count, now))
	}
}

func TestAdSignalCategoriesCanBeDisabledIndependently(t *testing.T) {
	cfg := defaultAdModerationConfig()
	require.Equal(t, 2, scoreAdText(cfg, "0.03").Score)
	cfg.PriceEnabled = false
	require.Zero(t, scoreAdText(cfg, "0.03").Score)
	cfg = defaultAdModerationConfig()
	cfg.LinkEnabled = false
	require.Zero(t, scoreAdText(cfg, "https://example.test/docs").Score)
	cfg = defaultAdModerationConfig()
	cfg.ContactEnabled = false
	require.Zero(t, scoreAdText(cfg, "vx: seller123").Score)
}

func TestAdvertisementExemptionsAndLegacyGate(t *testing.T) {
	c := DefaultConfig()
	c.Enabled = true
	c.AppID = "app"
	c.AllowedGroups = []string{"group"}
	c.Moderation.Enabled = true
	c.Moderation.Groups = []string{"group"}
	c.Moderation.Ad.Enabled = true
	e := Event{ID: "message", GroupID: "group"}
	e.Author.MemberID = "member"
	e.Author.MemberRole = "member"
	require.True(t, adMessageEligible(c, e))
	c.Moderation.Exemptions = []ModerationExemption{{GroupID: "group", MemberID: "member"}}
	require.False(t, adMessageEligible(c, e))
	c.Moderation.Exemptions = nil
	c.GroupAdmins = []GroupAdmin{{AppID: "app", GroupID: "group", MemberID: "member"}}
	require.False(t, adMessageEligible(c, e))
	c.GroupAdmins = nil
	c.Moderation.Ad.Enabled = false
	require.False(t, adMessageEligible(c, e))
}

func TestVisionDecisionRequiresCompleteEvidence(t *testing.T) {
	const valid = `{"verdict":"ad","confidence":0.95,"contact":true,"price_or_rate":false,"recruitment":false}`
	require.True(t, confirmedPoster(valid, 0.95))
	for _, bad := range []string{
		valid + " trailing", valid + valid, `{"verdict":"ad","confidence":1}`,
		strings.Replace(valid, "true", "false", 1), strings.Replace(valid, "true", "null", 1),
		strings.Replace(valid, "0.95", "1.01", 1), strings.Replace(valid, "0.95", `"1"`, 1),
		strings.Replace(valid, "{", `{"verdict":"normal",`, 1), strings.Replace(valid, "{", `{"uncertain":true,`, 1),
	} {
		require.False(t, confirmedPoster(bad, 0.95), bad)
	}
}

func TestVisionConfigDefaultsAndBounds(t *testing.T) {
	var c Config
	require.NoError(t, json.Unmarshal([]byte(`{"moderation":{"ad":{"enabled":true}}}`), &c))
	require.True(t, c.Moderation.Ad.VisionEnabled)
	require.Equal(t, 0.95, c.Moderation.Ad.VisionMinConfidence)
	require.NoError(t, json.Unmarshal([]byte(`{"moderation":{"ad":{"vision_enabled":false,"vision_min_confidence":1}}}`), &c))
	require.False(t, c.Moderation.Ad.VisionEnabled)
	require.NoError(t, validateAdModeration(c.Moderation.Ad))
	for _, value := range []float64{-1, 0, 1.1} {
		c.Moderation.Ad.VisionMinConfidence = value
		require.Error(t, validateAdModeration(c.Moderation.Ad))
	}
}

func TestAdvertisementImagesExcludeFaces(t *testing.T) {
	var e Event
	require.NoError(t, json.Unmarshal([]byte(`{"msg_elements":[
		{"type":"face","attachments":[{"content_type":"image/png","url":"face"}]},
		{"faceType":6,"attachments":[{"content_type":"image/png","url":"large-face"}]},
		{"type":"image","attachments":[{"content_type":"image/png","url":"photo"}]}
	]}`), &e))
	_, parts := eventParts(advertisementEvent(e))
	want := []Attachment{{ContentType: "image/png", URL: "photo"}}
	require.Equal(t, want, imageAttachments(parts))
	require.Equal(t, want, ownImageAttachments(e))
	e.MessageType = 103
	require.Equal(t, want, quotedImageAttachments(e))
}

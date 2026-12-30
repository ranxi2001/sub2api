package qqbot

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// AdModerationConfig holds the independently switchable advertising policies.
type AdModerationConfig struct {
	Enabled               bool                `json:"enabled"`
	TextEnabled           bool                `json:"text_enabled"`
	PriceEnabled          bool                `json:"price_enabled"`
	LinkEnabled           bool                `json:"link_enabled"`
	ContactEnabled        bool                `json:"contact_enabled"`
	VisionEnabled         bool                `json:"vision_enabled"`
	VisionMinConfidence   float64             `json:"vision_min_confidence"`
	FingerprintEnabled    bool                `json:"fingerprint_enabled"`
	NewMemberEnabled      bool                `json:"new_member_enabled"`
	StrictNewMemberImages bool                `json:"strict_new_member_images"`
	Notify                bool                `json:"notify"`
	NotificationLocale    string              `json:"notification_locale"`
	Threshold             int                 `json:"threshold"`
	Keywords              []string            `json:"keywords"`
	Fingerprints          []PosterFingerprint `json:"fingerprints"`
	FingerprintDistance   int                 `json:"fingerprint_distance"`
	NewMemberMinutes      int                 `json:"new_member_minutes"`
	NewMemberMessages     int                 `json:"new_member_messages"`
}

type PosterFingerprint struct {
	Hash      string    `json:"hash"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

func defaultAdModerationConfig() AdModerationConfig {
	return AdModerationConfig{VisionEnabled: true, VisionMinConfidence: 0.95, TextEnabled: true, PriceEnabled: true, LinkEnabled: true, ContactEnabled: true, FingerprintEnabled: true, NewMemberEnabled: true, Notify: true, Keywords: []string{"不降智", "原生", "官转", "批发", "渠道价", "速刷", "招代理", "开号", "货源"}, Threshold: 2, NotificationLocale: "zh", FingerprintDistance: 6, NewMemberMinutes: 30, NewMemberMessages: 3, Fingerprints: []PosterFingerprint{}}
}

var (
	adPricePattern   = regexp.MustCompile(`(?i)(?:\b0\d{2}\b|0\.\d{1,3}(?:\s*(?:x|倍率|折))?|\d+(?:\.\d+)?\s*(?:元|块|刀)\s*/\s*(?:天|月|次|个|号))`)
	adLinkPattern    = regexp.MustCompile(`(?i)(?:https?://[^\s<>]+|(?:[a-z0-9-]+\.)+[a-z]{2,}(?:/[^\s<>]*)?)`)
	adContactPattern = regexp.MustCompile(`(?i)(?:\bqq\s*[:：]?\s*\d{5,12}\b|(?:微信|vx|v信|电报|telegram|tg)\s*[:：]?\s*[a-z0-9_\-]{3,})`)
)

type adTextScore struct {
	Score        int
	StrongSignal bool
}

func scoreAdText(cfg AdModerationConfig, text string) adTextScore {
	text = strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, text))
	score := 0
	for _, keyword := range cfg.Keywords {
		keyword = strings.TrimSpace(strings.ToLower(keyword))
		if keyword != "" && strings.Contains(text, keyword) {
			score++
		}
	}
	if cfg.PriceEnabled && adPricePattern.MatchString(text) {
		score += 2
	}
	link := cfg.LinkEnabled && adLinkPattern.MatchString(text)
	contact := cfg.ContactEnabled && adContactPattern.MatchString(text)
	if link {
		score++
	}
	if contact {
		score++
	}
	return adTextScore{Score: score, StrongSignal: link || contact}
}
func adTextReason(score adTextScore, threshold int) string {
	if threshold < 1 {
		threshold = 2
	}
	if score.Score >= threshold {
		return "ad_text"
	}
	return ""
}
func newModerationMember(cfg AdModerationConfig, joined time.Time, count int, now time.Time) bool {
	return (cfg.NewMemberMinutes > 0 && now.Sub(joined) < time.Duration(cfg.NewMemberMinutes)*time.Minute) || (cfg.NewMemberMessages > 0 && count <= cfg.NewMemberMessages)
}

func validateAdModeration(m AdModerationConfig) error {
	if m.VisionMinConfidence <= 0 || m.VisionMinConfidence > 1 || len(m.Keywords) > 200 || len(m.Fingerprints) > 500 || m.Threshold < 1 || m.Threshold > 20 || m.FingerprintDistance < 0 || m.FingerprintDistance > 16 || m.NewMemberMinutes < 0 || m.NewMemberMinutes > 1440 || m.NewMemberMessages < 0 || m.NewMemberMessages > 100 || (m.NotificationLocale != "zh" && m.NotificationLocale != "en") {
		return errors.New("广告规则阈值、关键词、指纹或新成员窗口超出范围")
	}
	seen := map[string]bool{}
	for _, keyword := range m.Keywords {
		normalized := strings.ToLower(strings.TrimSpace(keyword))
		if len([]rune(normalized)) < 1 || len([]rune(normalized)) > 64 || strings.ContainsFunc(normalized, unicode.IsControl) || seen[normalized] {
			return errors.New("广告关键词须为 1～64 字且不能重复或包含控制字符")
		}
		seen[normalized] = true
	}
	for _, fp := range m.Fingerprints {
		if !validPosterFingerprint(fp) || len([]rune(fp.Note)) > 100 || strings.ContainsFunc(fp.Note, unicode.IsControl) {
			return errors.New("海报指纹格式或备注无效")
		}
	}
	return nil
}

func adOperationAuthorization(c Config, group, reason string, allowed bool, expected, policy string) (bool, string) {
	if reason == "new_member_image" {
		return c.moderates(group) && c.Moderation.Ad.Enabled && c.Moderation.Ad.NewMemberEnabled, policy
	}
	return allowed, expected
}

func (s *Service) executeAdvertisementNotice(ctx context.Context, c Config, group, member, message string) error {
	text := "已拦截一条广告消息"
	if c.Moderation.Ad.NotificationLocale == "en" {
		text = "An advertising message was blocked."
	}
	return s.sendFormatted(ctx, c, Job{EventType: groupMessageCreate, GroupID: group, MemberID: member, MessageID: message, CreatedAt: time.Now(), SuppressMention: true, TransientReply: true, ModerationNotice: true}, text, nil, 1)
}

func adMessageEligible(c Config, e Event) bool {
	return c.moderates(e.GroupID) && c.Moderation.Ad.Enabled && !e.Author.Bot && e.Author.MemberRole == "member" && !c.moderationExempt(e.GroupID, e.Author.MemberID) && e.ID != ""
}

func (s *Service) PreviewPoster(data []byte) (string, error) { return posterHash(data) }

// Quotes may occupy a type-103 element or a nested message. Keep the
// original event intact for chat, which needs the entire conversation.
func advertisementEvent(e Event) Event {
	elements := e.MsgElements
	e.MsgElements = nil
	if e.MessageType != 103 {
		for _, part := range elements[:min(len(elements), 32)] {
			if part.MessageType == 103 {
				continue
			}
			part.MsgElements = nil
			e.MsgElements = append(e.MsgElements, part)
		}
	}
	return e
}

func (s *Service) moderateAdvertisement(ctx context.Context, snapshot Config, e Event) (bool, bool, error) {
	cfg := snapshot.Moderation.Ad
	if !adMessageEligible(snapshot, e) {
		return false, false, nil
	}
	e = advertisementEvent(e)
	text, attachments := eventParts(e)
	var score adTextScore
	textHit := ""
	if cfg.TextEnabled {
		score = scoreAdText(cfg, e.Content+"\n"+text)
		textHit = adTextReason(score, cfg.Threshold)
	}
	images := imageAttachments(attachments)
	if textHit == "" && len(images) == 0 {
		return false, false, nil
	}
	if len(images) > maxInputImages {
		images = images[:maxInputImages]
	}
	isNew := false
	if cfg.NewMemberEnabled && len(images) > 0 {
		var joined time.Time
		var count int
		err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(first_seen_at),NOW()),COALESCE(MAX(message_count),0) FROM qq_bot_moderation_members WHERE app_id=$1 AND sandbox=$2 AND group_id=$3 AND member_id=$4`, snapshot.AppID, snapshot.Sandbox, e.GroupID, e.Author.MemberID).Scan(&joined, &count)
		if err != nil {
			return false, true, err
		}
		isNew = count == 0 || newModerationMember(cfg, joined, count+1, time.Now())
		if isNew && cfg.StrictNewMemberImages {
			return s.recordAdIncident(ctx, snapshot, e, "new_member_image", true, "")
		}
	}

	var imageReason, hash string
	if len(images) > 0 {
		imageReason, hash = s.reviewPosters(ctx, snapshot, e, images, isNew, textHit == "")
	}
	if imageReason != "" {
		return s.recordAdIncident(ctx, snapshot, e, imageReason, false, hash)
	}
	if textHit != "" {
		recallOnly := !score.StrongSignal && score.Score < cfg.Threshold+2
		return s.recordAdIncident(ctx, snapshot, e, textHit, recallOnly, "")
	}
	if isNew && score.Score >= 1 {
		return s.recordAdIncident(ctx, snapshot, e, "new_member_image", false, "")
	}
	return false, false, nil
}

func (s *Service) recordAdIncident(ctx context.Context, snapshot Config, e Event, reason string, recallOnly bool, learned string) (bool, bool, error) {
	var sent time.Time
	var stamp string
	if json.Unmarshal(e.Timestamp, &stamp) != nil {
		return false, true, nil
	}
	parsed, parseErr := time.Parse(time.RFC3339Nano, stamp)
	if parseErr != nil {
		return false, true, nil
	}
	sent = parsed
	if sent.Before(time.Now().Add(-115*time.Second)) || sent.After(time.Now().Add(5*time.Second)) {
		return false, true, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, true, err
	}
	defer func() { _ = tx.Rollback() }()
	if reason == "ad_vision" {
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(71427101)`); err != nil {
			return false, true, err
		}
	}
	c, err := s.lockConfig(ctx, tx)
	if err != nil {
		return false, true, err
	}
	if c.AppID != snapshot.AppID || !c.moderates(e.GroupID) || c.moderationExempt(e.GroupID, e.Author.MemberID) || !c.Moderation.Ad.Enabled {
		return false, true, nil
	}
	if reason == "ad_vision" {
		if !c.Moderation.Ad.VisionEnabled || moderationPolicy(c) != moderationPolicy(snapshot) || learned == "" {
			return false, false, nil
		}
		if err = learnPoster(ctx, tx, &c, learned); err != nil {
			return false, true, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_events(app_id,sandbox,group_id,member_id,message_id,policy_hash,content_hash,sent_at,blocked) VALUES($1,$2,$3,$4,$5,$6,'',$7,TRUE) ON CONFLICT DO NOTHING`, c.AppID, c.Sandbox, e.GroupID, e.Author.MemberID, e.ID, moderationPolicy(c), sent)
	if err != nil {
		return false, true, err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return false, true, err
	}
	if inserted == 0 {
		if reason == "ad_vision" || reason == "ad_fingerprint" {
			var blocked bool
			err = tx.QueryRowContext(ctx, `SELECT blocked FROM qq_bot_moderation_events WHERE app_id=$1 AND sandbox=$2 AND group_id=$3 AND message_id=$4`, c.AppID, c.Sandbox, e.GroupID, e.ID).Scan(&blocked)
			return blocked, true, err
		}
		return false, true, nil
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_members(app_id,sandbox,group_id,member_id,updated_at,first_seen_at,message_count) VALUES($1,$2,$3,$4,NOW(),NOW(),1) ON CONFLICT(app_id,sandbox,group_id,member_id) DO UPDATE SET updated_at=NOW(),message_count=qq_bot_moderation_members.message_count+1`, c.AppID, c.Sandbox, e.GroupID, e.Author.MemberID); err != nil {
		return false, true, err
	}
	now := time.Now()
	if sent.After(now) {
		sent = now
	}
	policy := moderationPolicy(c)
	id := randomID()
	minutes := c.Moderation.MuteMinutes
	if !recallOnly || reason == "ad_text" {
		var lastMuted time.Time
		if err = tx.QueryRowContext(ctx, `SELECT last_muted_at FROM qq_bot_moderation_members WHERE app_id=$1 AND sandbox=$2 AND group_id=$3 AND member_id=$4 FOR UPDATE`, c.AppID, c.Sandbox, e.GroupID, e.Author.MemberID).Scan(&lastMuted); err != nil {
			return false, true, err
		}
		if lastMuted.After(now.Add(-time.Duration(c.Moderation.RepeatOffenseMinutes) * time.Minute)) {
			recallOnly = false
			minutes = c.Moderation.EscalatedMuteMinutes
		}
	}
	if recallOnly {
		minutes = 0
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_incidents(id,app_id,sandbox,group_id,member_id,policy_hash,reason,mute_seconds) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, c.AppID, c.Sandbox, e.GroupID, e.Author.MemberID, policy, reason, minutes*60); err != nil {
		return false, true, err
	}
	if !recallOnly {
		if _, err = tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_operations(incident_id,kind,expires_at) VALUES($1,'mute',$2)`, id, now.Add(90*time.Second)); err != nil {
			return false, true, err
		}
	}
	if c.Moderation.Ad.Notify {
		if _, err = tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_operations(incident_id,kind,message_id,expires_at) VALUES($1,'notice',$2,$3)`, id, e.ID, sent.Add(115*time.Second)); err != nil {
			return false, true, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_operations(incident_id,kind,message_id,expires_at) VALUES($1,'recall',$2,$3)`, id, e.ID, sent.Add(115*time.Second))
	if err != nil {
		return false, true, err
	}
	return true, true, tx.Commit()
}

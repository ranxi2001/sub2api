package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const SettingKeySupportTicketConfig = "support_ticket_config"

const (
	SupportTicketMaxCategories     = 20
	SupportTicketCategoryMaxRunes  = 32
	SupportTicketDefaultMaxOpen    = 5
	SupportTicketMaxOpenLimit      = 50
	SupportTicketNoticeMaxRunes    = 500
	supportTicketDefaultCategories = "账户与充值,API 使用问题,模型与渠道,建议与反馈,其他"

	// Creation thresholds ("工单门槛"): defaults apply when a stored config
	// predates the fields; an explicit 0 disables a threshold.
	SupportTicketDefaultMinAccountAgeDays = 7
	SupportTicketMaxMinAccountAgeDays     = 3650
	SupportTicketDefaultMinTotalRecharge  = 500.0
	SupportTicketMaxMinTotalRecharge      = 100_000_000.0

	// Write limits and the progressive punishment ladder for blocked writes.
	// A stored config predating a field takes its default; an explicit 0 for
	// MaxPendingUserMessages or ViolationLimit disables that mechanism.
	SupportTicketDefaultMaxMessageChars        = 10000
	SupportTicketMaxMessageCharsCeiling        = 100_000
	SupportTicketDefaultMaxPendingUserMessages = 5
	SupportTicketMaxPendingUserMessagesCeiling = 1000
	SupportTicketDefaultViolationLimit         = 3
	SupportTicketMaxViolationLimit             = 100
	SupportTicketDefaultViolationWindowHours   = 24
	SupportTicketMaxViolationWindowHours       = 24 * 30
	SupportTicketDefaultTempBanHours           = 24
	SupportTicketMaxTempBanHours               = 24 * 365

	// Image attachment limits (#1418): one image at most this many megabytes,
	// at most this many images on one message.
	SupportTicketDefaultAttachmentMaxSizeMB     = 5
	SupportTicketAttachmentMaxSizeMBLimit       = 20
	SupportTicketDefaultAttachmentMaxPerMessage = 4
	SupportTicketAttachmentMaxPerMessageLimit   = 10
)

// SupportTicketAIReviewConfig selects the in-system group + model used for the
// admin-only AI pre-review of new tickets. The call goes through the site's own
// group routing (the same selection path as the quality judge); there is no
// external API key. Disabled by default.
type SupportTicketAIReviewConfig struct {
	Enabled bool   `json:"enabled"`
	GroupID int64  `json:"group_id"`
	Model   string `json:"model"`
}

// Configured reports whether the pre-review can actually run.
func (c SupportTicketAIReviewConfig) Configured() bool {
	return c.Enabled && c.GroupID > 0 && strings.TrimSpace(c.Model) != ""
}

// SupportTicketConfig holds the admin choices for the ticket form: the categories
// users pick from (none means the form has no category), how many unclosed
// tickets one user may hold, a note shown above the form, the creation
// thresholds a user must meet before opening a new ticket, the write limits
// and punishment ladder, and the image attachment limits.
type SupportTicketConfig struct {
	Categories     []string `json:"categories"`
	MaxOpenPerUser int      `json:"max_open_per_user"`
	Notice         string   `json:"notice"`
	// MinAccountAgeDays is the minimum account age (days since registration)
	// for creating a ticket; 0 disables the threshold.
	MinAccountAgeDays int `json:"min_account_age_days"`
	// MinTotalRecharge is the minimum lifetime recharge total (users.total_recharged,
	// site balance units) for creating a ticket; 0 disables the threshold.
	MinTotalRecharge float64 `json:"min_total_recharge"`
	// MaxMessageChars caps one title or message body in runes, on ticket
	// creation and on replies; 0 restores the default.
	MaxMessageChars int `json:"max_message_chars"`
	// MaxPendingUserMessages caps how many messages a user may add to one
	// ticket since the last admin reply; 0 disables the cap.
	MaxPendingUserMessages int `json:"max_pending_user_messages"`
	// ViolationLimit is how many blocked writes (overlong / over the pending
	// cap) inside ViolationWindowHours trigger one punishment event;
	// 0 disables the punishment ladder.
	ViolationLimit int `json:"violation_limit"`
	// ViolationWindowHours is the rolling window violations are counted in;
	// 0 restores the default.
	ViolationWindowHours int `json:"violation_window_hours"`
	// TempBanHours is the stage-1 punishment length; 0 restores the default.
	TempBanHours            int                         `json:"temp_ban_hours"`
	AttachmentMaxSizeMB     int                         `json:"attachment_max_size_mb"`
	AttachmentMaxPerMessage int                         `json:"attachment_max_per_message"`
	AIReview                SupportTicketAIReviewConfig `json:"ai_review"`
}

func DefaultSupportTicketConfig() SupportTicketConfig {
	return SupportTicketConfig{
		Categories:              strings.Split(supportTicketDefaultCategories, ","),
		MaxOpenPerUser:          SupportTicketDefaultMaxOpen,
		MinAccountAgeDays:       SupportTicketDefaultMinAccountAgeDays,
		MinTotalRecharge:        SupportTicketDefaultMinTotalRecharge,
		MaxMessageChars:         SupportTicketDefaultMaxMessageChars,
		MaxPendingUserMessages:  SupportTicketDefaultMaxPendingUserMessages,
		ViolationLimit:          SupportTicketDefaultViolationLimit,
		ViolationWindowHours:    SupportTicketDefaultViolationWindowHours,
		TempBanHours:            SupportTicketDefaultTempBanHours,
		AttachmentMaxSizeMB:     SupportTicketDefaultAttachmentMaxSizeMB,
		AttachmentMaxPerMessage: SupportTicketDefaultAttachmentMaxPerMessage,
	}
}

// NormalizeSupportTicketConfig trims names, drops empty and repeated categories,
// fills a zero limit with the default and rejects out-of-range values.
func NormalizeSupportTicketConfig(cfg SupportTicketConfig) (SupportTicketConfig, error) {
	categories := make([]string, 0, len(cfg.Categories))
	seen := make(map[string]struct{}, len(cfg.Categories))
	for _, raw := range cfg.Categories {
		name := cleanSupportTicketLine(raw)
		if name == "" {
			continue
		}
		if utf8.RuneCountInString(name) > SupportTicketCategoryMaxRunes {
			return cfg, fmt.Errorf("ticket category names must be at most %d characters", SupportTicketCategoryMaxRunes)
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		categories = append(categories, name)
	}
	if len(categories) > SupportTicketMaxCategories {
		return cfg, fmt.Errorf("at most %d ticket categories", SupportTicketMaxCategories)
	}
	cfg.Categories = categories
	if cfg.MaxOpenPerUser == 0 {
		cfg.MaxOpenPerUser = SupportTicketDefaultMaxOpen
	}
	if cfg.MaxOpenPerUser < 1 || cfg.MaxOpenPerUser > SupportTicketMaxOpenLimit {
		return cfg, fmt.Errorf("open tickets per user must be 1–%d", SupportTicketMaxOpenLimit)
	}
	cfg.Notice = cleanSupportTicketText(cfg.Notice)
	if utf8.RuneCountInString(cfg.Notice) > SupportTicketNoticeMaxRunes {
		return cfg, fmt.Errorf("the ticket notice must be at most %d characters", SupportTicketNoticeMaxRunes)
	}
	// Unlike MaxOpenPerUser, a zero threshold is meaningful (disabled), so it
	// is validated as-is and never replaced by the default here.
	if cfg.MinAccountAgeDays < 0 || cfg.MinAccountAgeDays > SupportTicketMaxMinAccountAgeDays {
		return cfg, fmt.Errorf("minimum account age must be 0–%d days", SupportTicketMaxMinAccountAgeDays)
	}
	if cfg.MinTotalRecharge < 0 || cfg.MinTotalRecharge > SupportTicketMaxMinTotalRecharge {
		return cfg, fmt.Errorf("minimum total recharge must be 0–%v", SupportTicketMaxMinTotalRecharge)
	}
	if cfg.MaxMessageChars == 0 {
		cfg.MaxMessageChars = SupportTicketDefaultMaxMessageChars
	}
	if cfg.MaxMessageChars < 1 || cfg.MaxMessageChars > SupportTicketMaxMessageCharsCeiling {
		return cfg, fmt.Errorf("max message length must be 1–%d characters", SupportTicketMaxMessageCharsCeiling)
	}
	if cfg.MaxPendingUserMessages < 0 || cfg.MaxPendingUserMessages > SupportTicketMaxPendingUserMessagesCeiling {
		return cfg, fmt.Errorf("max pending user messages must be 0–%d", SupportTicketMaxPendingUserMessagesCeiling)
	}
	if cfg.ViolationLimit < 0 || cfg.ViolationLimit > SupportTicketMaxViolationLimit {
		return cfg, fmt.Errorf("violation limit must be 0–%d", SupportTicketMaxViolationLimit)
	}
	if cfg.ViolationWindowHours == 0 {
		cfg.ViolationWindowHours = SupportTicketDefaultViolationWindowHours
	}
	if cfg.ViolationWindowHours < 1 || cfg.ViolationWindowHours > SupportTicketMaxViolationWindowHours {
		return cfg, fmt.Errorf("violation window must be 1–%d hours", SupportTicketMaxViolationWindowHours)
	}
	if cfg.TempBanHours == 0 {
		cfg.TempBanHours = SupportTicketDefaultTempBanHours
	}
	if cfg.TempBanHours < 1 || cfg.TempBanHours > SupportTicketMaxTempBanHours {
		return cfg, fmt.Errorf("temporary ban length must be 1–%d hours", SupportTicketMaxTempBanHours)
	}
	if cfg.AttachmentMaxSizeMB == 0 {
		cfg.AttachmentMaxSizeMB = SupportTicketDefaultAttachmentMaxSizeMB
	}
	if cfg.AttachmentMaxSizeMB < 1 || cfg.AttachmentMaxSizeMB > SupportTicketAttachmentMaxSizeMBLimit {
		return cfg, fmt.Errorf("ticket attachment size must be 1–%d MB", SupportTicketAttachmentMaxSizeMBLimit)
	}
	if cfg.AttachmentMaxPerMessage == 0 {
		cfg.AttachmentMaxPerMessage = SupportTicketDefaultAttachmentMaxPerMessage
	}
	if cfg.AttachmentMaxPerMessage < 1 || cfg.AttachmentMaxPerMessage > SupportTicketAttachmentMaxPerMessageLimit {
		return cfg, fmt.Errorf("ticket attachments per message must be 1–%d", SupportTicketAttachmentMaxPerMessageLimit)
	}
	cfg.AIReview.Model = cleanSupportTicketLine(cfg.AIReview.Model)
	if cfg.AIReview.GroupID < 0 {
		return cfg, fmt.Errorf("AI review group id must not be negative")
	}
	if cfg.AIReview.Model != "" && !aiOpsModelName.MatchString(cfg.AIReview.Model) {
		return cfg, fmt.Errorf("AI review model name is invalid")
	}
	if cfg.AIReview.Enabled && !cfg.AIReview.Configured() {
		return cfg, fmt.Errorf("AI review requires a group and a model")
	}
	return cfg, nil
}

// A missing setting means "never configured" and yields the defaults.
func parseSupportTicketConfig(raw string) (SupportTicketConfig, error) {
	if strings.TrimSpace(raw) == "" {
		return DefaultSupportTicketConfig(), nil
	}
	// Fields where an explicit 0 is meaningful (disabled) use pointers so a
	// config stored before they existed (fields absent) takes the defaults,
	// while an explicit 0 stays disabled.
	var stored struct {
		SupportTicketConfig
		MinAccountAgeDays      *int     `json:"min_account_age_days"`
		MinTotalRecharge       *float64 `json:"min_total_recharge"`
		MaxPendingUserMessages *int     `json:"max_pending_user_messages"`
		ViolationLimit         *int     `json:"violation_limit"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return SupportTicketConfig{}, errors.New("invalid support ticket config JSON")
	}
	cfg := stored.SupportTicketConfig
	cfg.MinAccountAgeDays = SupportTicketDefaultMinAccountAgeDays
	if stored.MinAccountAgeDays != nil {
		cfg.MinAccountAgeDays = *stored.MinAccountAgeDays
	}
	cfg.MinTotalRecharge = SupportTicketDefaultMinTotalRecharge
	if stored.MinTotalRecharge != nil {
		cfg.MinTotalRecharge = *stored.MinTotalRecharge
	}
	cfg.MaxPendingUserMessages = SupportTicketDefaultMaxPendingUserMessages
	if stored.MaxPendingUserMessages != nil {
		cfg.MaxPendingUserMessages = *stored.MaxPendingUserMessages
	}
	cfg.ViolationLimit = SupportTicketDefaultViolationLimit
	if stored.ViolationLimit != nil {
		cfg.ViolationLimit = *stored.ViolationLimit
	}
	return NormalizeSupportTicketConfig(cfg)
}

// SupportTicketRuntime is the feature switch plus its config, read on every use.
type SupportTicketRuntime struct {
	Enabled bool
	Config  SupportTicketConfig
}

var errSupportTicketSettingsUnavailable = errors.New("support ticket settings unavailable")

// GetSupportTicketRuntime reads the switch and config straight from the settings
// store. Errors are returned so callers can fail closed.
func (s *SettingService) GetSupportTicketRuntime(ctx context.Context) (SupportTicketRuntime, error) {
	if s == nil || s.settingRepo == nil {
		return SupportTicketRuntime{}, errSupportTicketSettingsUnavailable
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeySupportTicketEnabled, SettingKeySupportTicketConfig})
	if err != nil {
		return SupportTicketRuntime{}, err
	}
	cfg, err := parseSupportTicketConfig(vals[SettingKeySupportTicketConfig])
	if err != nil {
		return SupportTicketRuntime{}, err
	}
	return SupportTicketRuntime{Enabled: vals[SettingKeySupportTicketEnabled] == "true", Config: cfg}, nil
}

// cleanSupportTicketText normalizes user text for storage: invalid UTF-8 is
// replaced, line endings become \n, and control characters other than line
// breaks and tabs are dropped (PostgreSQL rejects NUL in TEXT).
func cleanSupportTicketText(raw string) string {
	raw = strings.ReplaceAll(strings.ToValidUTF8(raw, "\uFFFD"), "\r\n", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, raw))
}

// cleanSupportTicketLine is cleanSupportTicketText for one-line fields: line
// breaks and tabs become single spaces.
func cleanSupportTicketLine(raw string) string {
	return strings.Join(strings.Fields(cleanSupportTicketText(raw)), " ")
}

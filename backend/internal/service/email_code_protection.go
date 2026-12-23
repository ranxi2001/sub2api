package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/authguard"
	"github.com/Wei-Shaw/sub2api/internal/pkg/emailguard"
)

// EmailCodeProtection is stored as a single, optional admin setting.
type EmailCodeProtection = emailguard.Policy

func parseEmailCodeProtection(value string) EmailCodeProtection {
	p := emailguard.DefaultPolicy()
	if strings.TrimSpace(value) == "" {
		return p
	}
	if json.Unmarshal([]byte(value), &p) != nil || p.Validate() != nil || strings.TrimSpace(value) == "null" {
		// A corrupt setting must not unset an existing protection silently.
		slog.Warn("invalid email code protection settings, using safe defaults")
		p = emailguard.DefaultPolicy()
		p.Enabled = true
	}
	return p
}

const (
	emailRegistration = emailguard.Registration
	emailOAuth        = emailguard.OAuth
	emailRecovery     = "recovery"
	emailBinding      = "binding"
	emailNotify       = "notification"
	emailTOTP         = "totp"
)

type emailCodeSourceKey struct{}
type emailCodeSource struct {
	ip    string
	audit func(purpose, result, reason string, degraded bool)
}

// WithEmailCodeSource carries only the trusted origin and a synchronous audit
// callback. The worker never retains the HTTP request or the callback.
func WithEmailCodeSource(ctx context.Context, address string, audit func(string, string, string, bool)) context.Context {
	return context.WithValue(ctx, emailCodeSourceKey{}, emailCodeSource{authguard.IPKey(address), audit})
}

// reserveEmailCode is the only admission point. Call after business validation
// but before enqueue, token generation, template selection or either transport.
func (s *EmailService) reserveEmailCode(ctx context.Context, purpose string, userID int64, email string) (int, error) {
	const defaultCountdown = int(verifyCodeCooldown / time.Second)
	if s == nil || s.settingRepo == nil {
		return 0, ErrServiceUnavailable
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyEmailCodeProtection)
	if errors.Is(err, ErrSettingNotFound) {
		return defaultCountdown, nil
	}
	if err != nil {
		slog.Warn("email code protection settings unavailable")
		return 0, ErrServiceUnavailable
	}
	p := parseEmailCodeProtection(raw)
	if !p.Enabled {
		return defaultCountdown, nil
	}

	source, _ := ctx.Value(emailCodeSourceKey{}).(emailCodeSource)
	origin := emailguard.Origin{IP: source.ip, Mailbox: notificationEmailHash(NormalizeEmailForAliasDedup(email)), Purpose: purpose}
	if userID > 0 {
		origin.User = strconv.FormatInt(userID, 10)
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if s.cache == nil {
		return 0, ErrServiceUnavailable
	}
	reason, degraded := s.cache.ReserveEmailCode(ctx, p, origin)
	result := "blocked"
	if reason == "allowed" || reason == "reserved" {
		result = "admitted"
	}
	if source.audit != nil {
		source.audit(purpose, result, reason, degraded)
	}
	if result == "blocked" || degraded || reason == "reserved" {
		slog.Warn("email_code_protection", "purpose", purpose, "result", result, "reason_code", reason, "degraded", degraded)
	}
	if result == "blocked" {
		return 0, ErrVerifyCodeTooFrequent
	}
	return p.CooldownSeconds, nil
}

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/authguard"
)

// EmailCodeProtection is one version-independent settings value. Missing fields
// inherit defaults on read, or the previous values on a partial admin update.
type EmailCodeProtection struct {
	Enabled          bool `json:"enabled"`
	WindowMinutes    int  `json:"window_minutes"`
	IPMax            int  `json:"ip_max"`
	UserMax          int  `json:"user_max"`
	EmailMax         int  `json:"email_max"`
	IPDistinctMax    int  `json:"ip_distinct_max"`
	UserDistinctMax  int  `json:"user_distinct_max"`
	CooldownSeconds  int  `json:"cooldown_seconds"`
	UserBlockMinutes int  `json:"user_block_minutes"`
	SharedPerMinute  int  `json:"shared_per_minute"`
	ReservePerMinute int  `json:"reserve_per_minute"`
}

func defaultEmailCodeProtection() EmailCodeProtection {
	return EmailCodeProtection{
		WindowMinutes: 10, IPMax: 20, UserMax: 8, EmailMax: 4,
		IPDistinctMax: 8, UserDistinctMax: 4, CooldownSeconds: 60, UserBlockMinutes: 15,
		SharedPerMinute: 60, ReservePerMinute: 5,
	}
}

func (p EmailCodeProtection) Validate() error {
	for _, x := range []struct {
		name            string
		value, min, max int
	}{
		{"window_minutes", p.WindowMinutes, 1, 60},
		{"ip_max", p.IPMax, 1, 10000}, {"user_max", p.UserMax, 1, 1000}, {"email_max", p.EmailMax, 1, 1000},
		{"ip_distinct_max", p.IPDistinctMax, 1, 10000}, {"user_distinct_max", p.UserDistinctMax, 2, 1000},
		{"cooldown_seconds", p.CooldownSeconds, 60, 3600}, {"user_block_minutes", p.UserBlockMinutes, 1, 1440},
		{"shared_per_minute", p.SharedPerMinute, 1, 10000}, {"reserve_per_minute", p.ReservePerMinute, 1, 1000},
	} {
		if x.value < x.min || x.value > x.max {
			return fmt.Errorf("email_code_protection.%s must be %d-%d", x.name, x.min, x.max)
		}
	}
	return nil
}

func parseEmailCodeProtection(value string) EmailCodeProtection {
	p := defaultEmailCodeProtection()
	if strings.TrimSpace(value) == "" {
		return p
	}
	if json.Unmarshal([]byte(value), &p) != nil || p.Validate() != nil || strings.TrimSpace(value) == "null" {
		// A corrupt setting must not unset an existing protection silently.
		slog.Warn("invalid email code protection settings, using safe defaults")
		p = defaultEmailCodeProtection()
		p.Enabled = true
	}
	return p
}

const (
	emailRegistration = "registration"
	emailOAuth        = "oauth"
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
	origin := emailCodeOrigin{ip: source.ip, mailbox: notificationEmailHash(NormalizeEmailForAliasDedup(email)), purpose: purpose}
	if userID > 0 {
		origin.user = strconv.FormatInt(userID, 10)
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	reason, degraded := s.codeLimiter.reserve(ctx, p, origin)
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

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/authguard"
	"github.com/Wei-Shaw/sub2api/internal/pkg/emailguard"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// EmailCodeProtection is stored as a single, optional admin setting.
type EmailCodeProtection = emailguard.Policy

var ErrEmailCodeProtectionChanged = infraerrors.Conflict("EMAIL_CODE_PROTECTION_CHANGED", "Email verification limits were changed. Reload settings and try again.")

// Hash only the stored policy, not the complete settings document.
func (s *SystemSettings) EmailCodeProtectionRevision() string {
	if s.emailCodeProtectionRaw == "" {
		return "0"
	}
	sum := sha256.Sum256([]byte(s.emailCodeProtectionRaw))
	return hex.EncodeToString(sum[:])
}

func parseEmailCodeProtection(value string) EmailCodeProtection {
	p := emailguard.DefaultPolicy()
	if strings.TrimSpace(value) == "" {
		return p
	}
	err := json.Unmarshal([]byte(value), &p)
	// Older policies allowed delays longer than the verification code lifetime.
	p.CooldownSeconds = min(p.CooldownSeconds, int(verifyCodeTTL/time.Second))
	if err != nil || p.Validate() != nil || strings.TrimSpace(value) == "null" {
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
	emailRecovery     = emailguard.Recovery
	emailBinding      = "binding"
	emailNotify       = "notification"
	emailTOTP         = emailguard.TOTP
)

type emailCodeSourceKey struct{}
type emailCodeSource struct {
	ip, session string
	audit       func(purpose, result, reason string, degraded bool)
}

// WithEmailCodeSource carries only the trusted origin and a synchronous audit
// callback. The worker never retains the HTTP request or the callback.
func WithEmailCodeSource(ctx context.Context, address string, audit func(string, string, string, bool)) context.Context {
	return context.WithValue(ctx, emailCodeSourceKey{}, emailCodeSource{ip: authguard.IPKey(address), audit: audit})
}

// WithPendingEmailSession uses the server's verified database identity, never
// a submitted session token or a browser identifier chosen by the caller.
func WithPendingEmailSession(ctx context.Context, sessionID int64) context.Context {
	source, _ := ctx.Value(emailCodeSourceKey{}).(emailCodeSource)
	if sessionID > 0 {
		source.session = notificationEmailHash("oauth:" + strconv.FormatInt(sessionID, 10))
	}
	return context.WithValue(ctx, emailCodeSourceKey{}, source)
}

func (s *EmailService) emailCodePolicy(ctx context.Context) (emailguard.Policy, error) {
	var off emailguard.Policy
	if s == nil || s.settingRepo == nil {
		return off, ErrServiceUnavailable
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyEmailCodeProtection)
	if errors.Is(err, ErrSettingNotFound) {
		return off, nil
	}
	if err != nil {
		slog.Warn("email code protection settings unavailable")
		return off, ErrServiceUnavailable
	}
	return parseEmailCodeProtection(raw), nil
}

func emailCooldownError(wait time.Duration) error {
	seconds := max(1, int((wait+time.Second-1)/time.Second))
	return ErrVerifyCodeTooFrequent.WithMetadata(map[string]string{"retry_after": strconv.Itoa(seconds)})
}

func emailRecipientHash(email string) (string, error) {
	recipient, err := parseSMTPAddress(email, "recipient")
	if err != nil {
		return "", ErrEmailVerifyRequired
	}
	return notificationEmailHash(NormalizeEmailForAliasDedup(recipient.Address)), nil
}

func totpVerificationKey(userID int64, email string) string {
	// A credential namespace that cannot overlap with a deliverable address.
	return "totp:" + strconv.FormatInt(userID, 10) + ":" + notificationEmailHash(email)
}

// reserveEmailCode is the only admission point. Call after business validation
// but before enqueue, token generation, template selection or either transport.
func (s *EmailService) reserveEmailCode(ctx context.Context, purpose string, userID int64, email string, queued bool) (emailguard.Decision, error) {
	legacy := emailguard.Decision{Countdown: int(verifyCodeCooldown / time.Second)}
	p, err := s.emailCodePolicy(ctx)
	if err != nil {
		return legacy, err
	}
	if !p.Enabled {
		return legacy, nil
	}

	source, _ := ctx.Value(emailCodeSourceKey{}).(emailCodeSource)
	mailbox, err := emailRecipientHash(email)
	if err != nil {
		return legacy, err
	}
	origin := emailguard.Origin{IP: source.ip, Session: source.session, Mailbox: mailbox, Purpose: purpose, Queued: queued}
	if userID > 0 {
		origin.User = strconv.FormatInt(userID, 10)
	}
	if ctx.Err() != nil {
		return legacy, ctx.Err()
	}
	if s.cache == nil {
		return legacy, ErrServiceUnavailable
	}
	decision := s.cache.ReserveEmailCode(ctx, p, origin)
	reason, degraded := decision.Reason, decision.Degraded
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
	switch reason {
	case "unavailable", "invalid_origin":
		return decision, ErrServiceUnavailable
	case "cooldown":
		return decision, emailCooldownError(time.Duration(decision.Countdown) * time.Second)
	}
	if result == "blocked" {
		return decision, ErrVerifyCodeTooFrequent
	}
	return decision, nil
}

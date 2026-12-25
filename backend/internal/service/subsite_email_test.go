//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type mailSiteRepo struct {
	SubsiteRepository
	site *Subsite
}

func (r *mailSiteRepo) EmailSite(_ context.Context, userID int64, requested *Subsite) (*Subsite, error) {
	if userID == 1 {
		return nil, nil
	}
	if r.site == nil || (requested != nil && requested.MatchedDomain != r.site.MatchedDomain) {
		return nil, ErrSubsiteUnavailable
	}
	return r.site, nil
}

func (s *resetTokenCacheStub) SetPasswordResetToken(_ context.Context, _ string, record *PasswordResetTokenData, _ time.Duration) error {
	s.stored = record
	return nil
}

func TestSubsiteQueuedEmailBrandAndPasswordReset(t *testing.T) {
	site := &Subsite{ID: 7, Status: "active", MatchedDomain: "local.example.org", SiteName: "Local API"}
	repo := &mailSiteRepo{site: site}
	user := &User{ID: 2, Email: "member@example.org", Status: StatusActive, SubsiteID: &site.ID}
	cache := &resetTokenCacheStub{}
	settings := map[string]string{
		SettingKeyRegistrationEnabled: "true", SettingKeyEmailVerifyEnabled: "true", SettingKeyPasswordResetEnabled: "true",
		SettingKeyEmailProvider: EmailProviderResend, SettingKeySMTPFrom: "sender@example.org", SettingKeySMTPFromName: "Main",
		SettingKeyResendAPIKey: "encrypted:mock", SettingKeySiteName: "Main", SettingKeyFrontendURL: "https://main.example.org",
	}
	auth := newAuthService(&userRepoStub{user: user}, settings, cache, nil)
	store := newNotificationEmailMemorySettingRepo()
	require.NoError(t, store.SetMultiple(t.Context(), settings))
	mailer := ProvideEmailService(store, cache, resendTestEncryptor{}, repo)
	notifications := NewNotificationEmailService(store, mailer)
	var sent []resendSendEmailRequest
	mailer.SetResendHTTPTransport(resendRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		var msg resendSendEmailRequest
		require.NoError(t, json.NewDecoder(req.Body).Decode(&msg))
		sent = append(sent, msg)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"mock"}`))}, nil
	}))
	q := &EmailQueueService{emailService: mailer, taskChan: make(chan EmailTask, 4)}
	auth.emailService, auth.emailQueueService = mailer, q
	ctx := WithSubsiteTenant(t.Context(), site)
	_, err := auth.SendVerifyCodeAsync(ctx, "signup@example.org", "zh-CN")
	require.NoError(t, err)
	q.processTask(0, <-q.taskChan)
	require.Len(t, sent, 1)
	require.Contains(t, sent[0].Subject, "[Local API]")
	require.Contains(t, sent[0].From, "Local API")
	require.Contains(t, sent[0].From, "sender@example.org")
	require.Contains(t, sent[0].HTML, "Local API")

	reset := func(parent context.Context) {
		t.Helper()
		require.NoError(t, auth.RequestPasswordResetAsync(parent, user.Email, settings[SettingKeyFrontendURL], "zh-CN"))
		require.Len(t, q.taskChan, 1)
		q.processTask(0, <-q.taskChan)
	}
	other := WithSubsiteTenant(t.Context(), &Subsite{ID: 8, Status: "active"})
	reset(other)
	require.Len(t, sent, 1)
	repo.site = nil
	reset(ctx)
	require.Len(t, sent, 1)
	require.Nil(t, cache.stored)
	repo.site = site
	reset(t.Context())
	require.Len(t, sent, 2)
	require.Contains(t, sent[1].Subject, "[Local API]")
	require.Contains(t, sent[1].HTML, "https://local.example.org/reset-password?")
	require.NotContains(t, sent[1].HTML, "main.example.org")
	reset(ctx)
	require.Len(t, sent, 3)
	require.Contains(t, sent[2].HTML, "https://local.example.org/reset-password?")
	require.NotNil(t, cache.stored)
	require.Equal(t, site.ID, *cache.stored.SubsiteID)
	matches := regexp.MustCompile("token=([0-9a-f]+)").FindStringSubmatch(sent[2].HTML)
	require.Len(t, matches, 2)
	token := matches[1]
	for _, wrong := range []context.Context{other, t.Context()} {
		require.ErrorIs(t, auth.ResetPassword(wrong, user.Email, token, "password-abc123"), ErrInvalidResetToken)
	}
	user.ID = 3
	require.ErrorIs(t, auth.ResetPassword(ctx, user.Email, token, "password-abc123"), ErrInvalidResetToken)
	require.Empty(t, cache.consumedHash)
	user.ID = 2
	require.NoError(t, auth.ResetPassword(ctx, user.Email, token, "password-abc123"))
	require.ErrorIs(t, auth.ResetPassword(ctx, user.Email, token, "password-abc123"), ErrInvalidResetToken)

	for _, event := range []string{NotificationEmailEventBalanceRechargeSuccess, NotificationEmailEventSubscriptionPurchaseSuccess, NotificationEmailEventSubscriptionExpiryReminder, NotificationEmailEventBalanceLow} {
		err := notifications.Send(t.Context(), NotificationEmailSendInput{UserID: 2, Event: event, RecipientEmail: user.Email, Locale: "en", Variables: map[string]string{"recharge_url": "https://main.example.org/old", "site_name": "Main"}})
		require.NoError(t, err)
		msg := sent[len(sent)-1]
		require.Contains(t, msg.Subject, "[Local API]")
		require.Contains(t, msg.From, "Local API")
		require.NotContains(t, msg.HTML, "main.example.org")
		if event == NotificationEmailEventBalanceLow {
			require.Contains(t, msg.HTML, "https://local.example.org/purchase")
			require.Contains(t, msg.HTML, "https://local.example.org/api/v1/settings/email-unsubscribe")
		}
	}
	require.NoError(t, notifications.Send(t.Context(), NotificationEmailSendInput{Event: NotificationEmailEventBalanceRechargeSuccess, UserID: 1, RecipientEmail: "main@example.org"}))
	require.Contains(t, sent[len(sent)-1].Subject, "[Main]")
	require.Contains(t, sent[len(sent)-1].From, "Main")
}

func TestSubsiteLegacyVerificationSMTP(t *testing.T) {
	smtp := startNotificationEmailTestSMTPServer(t)
	mailer := NewEmailService(&settingRepoStub{values: smtp.settings()}, &registrationCodeCache{})
	site := &Subsite{ID: 7, Status: "active", SiteName: "Local", MatchedDomain: "local.example.org"}
	mailer.sites = &mailSiteRepo{site: site}
	err := mailer.SendVerifyCode(WithSubsiteTenant(t.Context(), site), "signup@example.org", "Main")
	require.NoError(t, err)
	require.Contains(t, smtp.lastMessage(), "Local")
	require.Contains(t, smtp.lastMessageBody(t), "Local")
}

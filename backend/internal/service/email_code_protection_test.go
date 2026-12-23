//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func emailCodeClient(t *testing.T, server *miniredis.Miniredis) *redis.Client {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func emailCodeContext(ip string) context.Context {
	return WithEmailCodeSource(context.Background(), ip, nil)
}

type registrationCodeCache struct{ emailCacheStub }

func (s *registrationCodeCache) SetVerificationCode(_ context.Context, _ string, data *VerificationCodeData, _ time.Duration) error {
	s.data = data
	return nil
}

func TestEmailCodeProtectionSignup(t *testing.T) {
	r := miniredis.RunT(t)
	smtp := startNotificationEmailTestSMTPServer(t)
	settings := smtp.settings()
	settings[SettingKeyRegistrationEnabled] = "true"
	settings[SettingKeyEmailVerifyEnabled] = "true"
	settings[SettingKeyEmailCodeProtection] = `{"enabled":true,"cooldown_seconds":90}`
	cache := &registrationCodeCache{}
	svc := newAuthService(&userRepoStub{}, settings, cache, nil)
	svc.emailService.codeLimiter.client = emailCodeClient(t, r)
	q := &EmailQueueService{emailService: svc.emailService, taskChan: make(chan EmailTask, 4)}
	svc.emailQueueService = q
	ctx := emailCodeContext("192.0.2.1")
	email := "new@example.org"
	sent, err := svc.SendVerifyCodeAsync(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 90, sent.Countdown)
	_, err = svc.SendVerifyCodeAsync(ctx, email)
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
	require.Len(t, q.taskChan, 1)
	q.processTask(0, <-q.taskChan)
	require.EqualValues(t, 1, smtp.messageCount())
	require.NotNil(t, cache.data)
	_, user, err := svc.RegisterWithVerification(ctx, email, "example-password", cache.data.Code, "", "", "")
	require.NoError(t, err)
	require.Equal(t, email, user.Email)
	// Even when the legacy code has been consumed, the shared budget survives.
	cache.data = nil
	require.ErrorIs(t, svc.SendVerifyCode(ctx, email), ErrVerifyCodeTooFrequent)
	require.EqualValues(t, 1, smtp.messageCount())
	require.NoError(t, svc.emailService.SendEmail(ctx, email, "Balance notice", "Example"))
	require.EqualValues(t, 2, smtp.messageCount(), "regular notifications are outside the guard")
	for _, key := range r.Keys() {
		require.NotContains(t, key, "@")
		require.NotContains(t, key, "192.0.2.")
		require.Positive(t, r.TTL(key))
		if strings.Contains(key, ":stats:") {
			require.Equal(t, "1", r.HGet(key, "registration:allowed"))
			require.Equal(t, "2", r.HGet(key, "registration:cooldown"))
		}
	}
}

func protectionTestMailer(t *testing.T, client *redis.Client, policy string, calls *atomic.Int32) *EmailService {
	t.Helper()
	repo := &settingRepoStub{values: map[string]string{
		SettingKeyEmailCodeProtection: policy, SettingKeyEmailProvider: EmailProviderResend,
		SettingKeySMTPFrom: "no-reply@example.org", SettingKeyResendAPIKey: "encrypted:mock",
	}}
	svc := ProvideEmailService(repo, &emailCacheStub{}, resendTestEncryptor{}, client)
	svc.SetResendHTTPTransport(resendRoundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"mock"}`))}, nil
	}))
	return svc
}

func TestEmailCodeProtectionCrossFlow(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mail := protectionTestMailer(t, emailCodeClient(t, r), `{"enabled":true,"ip_max":2,"user_max":2}`, &calls)
	user := &User{ID: 17, Email: "primary@example.org", Status: StatusActive}
	auth := newAuthService(&userRepoStub{user: user}, map[string]string{
		SettingKeyRegistrationEnabled: "true", SettingKeyEmailVerifyEnabled: "true", SettingKeyPasswordResetEnabled: "true",
	}, mail.cache, nil)
	auth.emailService = mail
	queue := &EmailQueueService{emailService: mail, taskChan: make(chan EmailTask, 8)}
	auth.emailQueueService = queue
	totp := &TotpService{settingService: auth.settingService, userRepo: auth.userRepo, emailQueueService: queue}
	ctx := emailCodeContext("192.0.2.3")
	other := emailCodeContext("198.51.100.4")
	first := "first@example.org"
	// Invalid input and precondition failures must not spend quota.
	require.Error(t, auth.SendEmailIdentityBindCode(ctx, user.ID, "invalid"))
	require.Empty(t, r.Keys())
	_, err := auth.SendPendingOAuthVerifyCode(ctx, first)
	require.NoError(t, err)
	require.NoError(t, auth.SendEmailIdentityBindCode(ctx, user.ID, "second@example.org"))
	_, err = auth.SendVerifyCodeAsync(ctx, "third@example.org")
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent, "registration, OAuth and binding share an IP budget")
	notify := &UserService{}
	require.ErrorIs(t, notify.SendNotifyEmailCode(other, user.ID, "FIRST+tag@example.org", mail, mail.cache), ErrVerifyCodeTooFrequent)
	require.NoError(t, notify.SendNotifyEmailCode(other, user.ID, "another@example.org", mail, mail.cache))
	require.ErrorIs(t, totp.SendVerifyCode(emailCodeContext("203.0.113.1"), user.ID), ErrVerifyCodeTooFrequent)
	require.ErrorIs(t, auth.SendEmailIdentityBindCode(other, user.ID, "third@example.org"), ErrVerifyCodeTooFrequent)
	require.EqualValues(t, 3, calls.Load())
	require.Empty(t, queue.taskChan)
	// Non-existent, throttled and eligible password resets have the same outward response.
	require.NoError(t, auth.RequestPasswordResetAsync(ctx, "missing@example.org", "https://example.org"))
	require.NoError(t, auth.RequestPasswordResetAsync(ctx, user.Email, "https://example.org"))
	require.Empty(t, queue.taskChan)
	require.NoError(t, auth.RequestPasswordResetAsync(other, user.Email, "https://example.org"))
	require.Len(t, queue.taskChan, 1)
	queue.processTask(0, <-queue.taskChan)
	require.NoError(t, auth.RequestPasswordReset(other, user.Email, "https://example.org"))
	require.NoError(t, auth.RequestPasswordResetAsync(other, user.Email, "https://example.org"))
	require.Empty(t, queue.taskChan)
	require.EqualValues(t, 4, calls.Load())
}

func TestEmailCodeProtectionConcurrentInstances(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	services := []*EmailService{
		protectionTestMailer(t, emailCodeClient(t, r), `{"enabled":true}`, &calls),
		protectionTestMailer(t, emailCodeClient(t, r), `{"enabled":true}`, &calls),
	}
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range cap(errs) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			target := fmt.Sprintf("person+%d@example.org", i)
			errs <- services[i%2].SendVerifyCode(emailCodeContext(fmt.Sprintf("192.0.2.%d", i+1)), target, "Example")
		}()
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
		}
	}
	require.Equal(t, 1, successes)
	require.EqualValues(t, 1, calls.Load())
	require.Len(t, r.Keys(), 6, "denials do not allocate new attacker-controlled keys")
	for _, key := range r.Keys() {
		if strings.Contains(key, ":stats:") {
			r.Del(key)
			require.NoError(t, r.Set(key, "bad metrics"))
			require.ErrorIs(t, services[0].SendVerifyCode(emailCodeContext("192.0.2.56"), "person@example.org", "Example"), ErrVerifyCodeTooFrequent)
			require.EqualValues(t, 1, calls.Load())
		}
	}
}

func TestEmailCodeProtectionWindows(t *testing.T) {
	r := miniredis.RunT(t)
	now := time.Now()
	r.SetTime(now)
	advance := func(d time.Duration) { now = now.Add(d); r.SetTime(now); r.FastForward(d) }
	l := emailCodeLimiter{client: emailCodeClient(t, r)}
	p := defaultEmailCodeProtection()
	p.EmailMax = 2
	p.IPDistinctMax = 2
	p.UserDistinctMax = 2
	check := func(expected, ip, user, target, purpose string) {
		t.Helper()
		reason, degraded := l.reserve(context.Background(), p, emailCodeOrigin{ip: ip, mailbox: target, user: user, purpose: purpose})
		require.False(t, degraded)
		require.Equal(t, expected, reason)
	}
	check("allowed", "a", "", "one", emailRegistration)
	check("cooldown", "b", "", "one", emailBinding)
	check("allowed", "a", "", "two", emailOAuth)
	check("ip_distinct", "a", "", "three", emailRegistration)
	advance(time.Minute)
	check("allowed", "a", "", "one", emailRegistration)
	advance(time.Minute)
	check("email_rate", "c", "", "one", emailRegistration)
	check("allowed", "c", "7", "four", emailBinding)
	check("allowed", "d", "7", "five", emailNotify)
	check("user_distinct", "e", "7", "six", emailBinding)
	advance(10 * time.Minute)
	check("user_block", "f", "7", "seven", emailTOTP)
	check("allowed", "a", "", "one", emailRegistration)
	advance(5 * time.Minute)
	check("allowed", "f", "7", "seven", emailTOTP)
}

func TestEmailCodeProtectionBurstAndRedisFailure(t *testing.T) {
	for _, down := range []bool{false, true} {
		t.Run(fmt.Sprintf("redis_down_%v", down), func(t *testing.T) {
			r := miniredis.RunT(t)
			var calls atomic.Int32
			mail := protectionTestMailer(t, emailCodeClient(t, r), `{"enabled":true,"shared_per_minute":1,"reserve_per_minute":1}`, &calls)
			if down {
				r.Close()
			}
			send := func(n int, purpose string) error {
				t.Helper()
				audited := false
				ctx := WithEmailCodeSource(context.Background(), fmt.Sprintf("192.0.2.%d", n), func(_, _, _ string, degraded bool) {
					audited = true
					require.Equal(t, down, degraded)
				})
				_, err := mail.sendVerifyCodeFor(ctx, purpose, 0, fmt.Sprintf("t%d@example.org", n), "Example", "")
				require.True(t, audited)
				return err
			}
			require.NoError(t, send(1, emailRegistration))
			require.ErrorIs(t, send(1, emailRegistration), ErrVerifyCodeTooFrequent)
			require.NoError(t, send(2, emailOAuth))
			require.ErrorIs(t, send(3, emailRegistration), ErrVerifyCodeTooFrequent)
			for i, purpose := range []string{emailRecovery, emailNotify, emailBinding, emailTOTP} {
				require.NoError(t, send(i+4, purpose))
				require.ErrorIs(t, send(i+10, purpose), ErrVerifyCodeTooFrequent)
			}
			require.EqualValues(t, 6, calls.Load())
		})
	}
}

func TestEmailCodeProtectionDisabled(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mail := protectionTestMailer(t, emailCodeClient(t, r), `{"enabled":false}`, &calls)
	for range 2 {
		require.NoError(t, mail.SendVerifyCode(context.Background(), "target@example.org", "Example"))
	}
	require.EqualValues(t, 2, calls.Load())
	require.Empty(t, r.Keys())
	require.False(t, parseEmailCodeProtection("").Enabled)
	require.True(t, parseEmailCodeProtection("{").Enabled)
}

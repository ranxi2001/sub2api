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

	"github.com/Wei-Shaw/sub2api/internal/pkg/emailguard"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	emailguardtest "github.com/Wei-Shaw/sub2api/internal/testutil/emailguard"
	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
)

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
	cache.EmailCodeLimiter = emailguardtest.New(t, r)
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

func protectionTestMailer(t *testing.T, limiter EmailCodeLimiter, policy string, calls *atomic.Int32) *EmailService {
	t.Helper()
	repo := &settingRepoStub{values: map[string]string{
		SettingKeyEmailCodeProtection: policy, SettingKeyEmailProvider: EmailProviderResend,
		SettingKeySMTPFrom: "no-reply@example.org", SettingKeyResendAPIKey: "encrypted:mock",
	}}
	svc := ProvideEmailService(repo, &emailCacheStub{EmailCodeLimiter: limiter}, resendTestEncryptor{}, nil)
	svc.SetResendHTTPTransport(resendRoundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"mock"}`))}, nil
	}))
	return svc
}

func TestEmailCodeProtectionCrossFlow(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mail := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"ip_max":2,"user_max":2}`, &calls)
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
	_, err := auth.SendEmailIdentityBindCode(ctx, user.ID, "invalid")
	require.Error(t, err)
	require.Empty(t, r.Keys())
	_, err = auth.SendPendingOAuthVerifyCode(WithPendingEmailSession(ctx, 11), first)
	require.NoError(t, err)
	_, err = auth.SendEmailIdentityBindCode(ctx, user.ID, "second@example.org")
	require.NoError(t, err)
	_, err = auth.SendVerifyCodeAsync(ctx, "third@example.org")
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent, "registration, OAuth and binding share an IP budget")
	notify := &UserService{}
	_, err = notify.SendNotifyEmailCode(other, user.ID, "FIRST+tag@example.org", mail, mail.cache)
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
	_, err = notify.SendNotifyEmailCode(other, user.ID, "another@example.org", mail, mail.cache)
	require.NoError(t, err)
	_, err = totp.SendVerifyCode(emailCodeContext("203.0.113.1"), user.ID)
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
	_, err = auth.SendEmailIdentityBindCode(other, user.ID, "third@example.org")
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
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
		protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true}`, &calls),
		protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true}`, &calls),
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
	l := emailguardtest.New(t, r)
	p := emailguard.DefaultPolicy()
	p.EmailMax = 2
	p.IPDistinctMax = 2
	p.UserDistinctMax = 2
	check := func(expected, ip, user, target, purpose string) {
		t.Helper()
		decision := l.ReserveEmailCode(context.Background(), p, emailguard.Origin{IP: ip, Mailbox: target, User: user, Session: "pending", Purpose: purpose})
		require.False(t, decision.Degraded)
		require.Equal(t, expected, decision.Reason)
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
			mail := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"shared_per_minute":1,"reserve_per_minute":1}`, &calls)
			if down {
				r.SetError("ERR unavailable")
			}
			send := func(n int, purpose string) error {
				t.Helper()
				audited := false
				ctx := WithEmailCodeSource(context.Background(), fmt.Sprintf("192.0.2.%d", n), func(_, _, _ string, degraded bool) {
					audited = true
					require.Equal(t, down, degraded)
				})
				_, err := mail.sendVerifyCodeFor(WithPendingEmailSession(ctx, 12), purpose, 0, fmt.Sprintf("t%d@example.org", n), "Example", "")
				require.True(t, audited)
				return err
			}
			if down {
				require.ErrorIs(t, send(1, emailRegistration), ErrServiceUnavailable)
				require.Zero(t, calls.Load())
				return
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
	mail := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":false}`, &calls)
	for range 2 {
		require.NoError(t, mail.SendVerifyCode(context.Background(), "target@example.org", "Example"))
	}
	require.EqualValues(t, 2, calls.Load())
	require.Empty(t, r.Keys())
	require.False(t, parseEmailCodeProtection("").Enabled)
	require.True(t, parseEmailCodeProtection("{").Enabled)
}

func TestEmailCodeProtectionEnvelopeIdentity(t *testing.T) {
	const plain = "recipient@example.org"
	const quoted = `"recipient"@example.org`
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mailer := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true}`, &calls)
	ctx := emailCodeContext("192.0.2.5")
	parsed, err := parseSMTPAddress(quoted, "recipient")
	require.NoError(t, err)
	require.Equal(t, plain, parsed.Address)
	require.NoError(t, mailer.SendVerifyCode(ctx, quoted, "Example"))
	require.ErrorIs(t, mailer.SendVerifyCode(emailCodeContext("192.0.2.6"), plain, "Example"), ErrVerifyCodeTooFrequent)
	require.EqualValues(t, 1, calls.Load())
	smtp := startNotificationEmailTestSMTPServer(t)
	settings := smtp.settings()
	settings[SettingKeyEmailCodeProtection] = `{"enabled":true}`
	smtpMailer := NewEmailService(&settingRepoStub{values: settings}, &emailCacheStub{EmailCodeLimiter: emailguardtest.New(t, r)})
	require.ErrorIs(t, smtpMailer.SendVerifyCode(ctx, plain, "Example"), ErrVerifyCodeTooFrequent)
	require.Zero(t, smtp.messageCount())
	require.NoError(t, smtpMailer.SendVerifyCode(ctx, "another@example.org", "Example"))
	require.ErrorIs(t, mailer.SendVerifyCode(ctx, `"another"@example.org`, "Example"), ErrVerifyCodeTooFrequent)
	require.EqualValues(t, 1, smtp.messageCount())
	require.EqualValues(t, 1, calls.Load())
}

func TestEmailCodeProtectionRecoveryPrivacyAndReserves(t *testing.T) {
	for _, state := range []string{"active", "disabled", "missing"} {
		t.Run(state, func(t *testing.T) {
			r := miniredis.RunT(t)
			var calls atomic.Int32
			mailer := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"email_max":1,"ip_max":2}`, &calls)
			const email = "account@example.org"
			repo := &userRepoStub{}
			if state != "missing" {
				repo.user = &User{ID: 31, Email: email, Status: state}
			}
			auth := newAuthService(repo, map[string]string{SettingKeyEmailVerifyEnabled: "true", SettingKeyPasswordResetEnabled: "true"}, mailer.cache, nil)
			auth.emailService = mailer
			q := &EmailQueueService{emailService: mailer, taskChan: make(chan EmailTask, 3)}
			auth.emailQueueService = q
			ctx := emailCodeContext("192.0.2.56")
			require.NoError(t, auth.RequestPasswordResetAsync(ctx, email, "https://example.org"))
			require.Len(t, q.taskChan, 1)
			q.processTask(0, <-q.taskChan)
			if state == "active" {
				require.EqualValues(t, 1, calls.Load())
			} else {
				require.Zero(t, calls.Load())
			}
			notify := &UserService{}
			_, err := notify.SendNotifyEmailCode(ctx, 80, email, mailer, mailer.cache)
			require.NoError(t, err, "reset history must not change a notification request")
			require.ErrorIs(t, mailer.SendVerifyCode(ctx, "extra@example.org", "Example"), ErrVerifyCodeTooFrequent, "even the IP budget has the same observable state")
			_, err = q.enqueueVerifyCode(emailCodeContext("192.0.2.57"), emailTOTP, 31, email, "Example", "")
			require.NoError(t, err)
			q.processTask(0, <-q.taskChan)
			require.NoError(t, auth.RequestPasswordResetAsync(ctx, email, "https://example.org"))
			require.Empty(t, q.taskChan)
		})
	}
}

func TestEmailCodeProtectionPriorityAfterNotification(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mailer := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"email_max":1}`, &calls)
	const email = "owner@example.org"
	ctx := emailCodeContext("192.0.2.17")
	_, err := (&UserService{}).SendNotifyEmailCode(ctx, 88, email, mailer, mailer.cache)
	require.NoError(t, err)
	require.NoError(t, mailer.SendPasswordResetEmail(ctx, email, "Example", "https://example.org"))
	_, err = mailer.sendVerifyCodeFor(ctx, emailTOTP, 31, email, "Example", "")
	require.NoError(t, err)
	require.ErrorIs(t, mailer.SendPasswordResetEmail(ctx, email, "Example", "https://example.org"), ErrVerifyCodeTooFrequent)
	require.EqualValues(t, 3, calls.Load())
}

func TestEmailCodeProtectionPendingOAuthOrigin(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mailer := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"user_distinct_max":2}`, &calls)
	auth := newAuthService(&userRepoStub{}, map[string]string{}, mailer.cache, nil)
	auth.emailService = mailer
	for i := 1; i <= 3; i++ {
		ctx := WithPendingEmailSession(emailCodeContext(fmt.Sprintf("192.0.2.%d", i)), 13)
		_, err := auth.SendPendingOAuthVerifyCode(ctx, fmt.Sprintf("dest%d@example.org", i))
		if i < 3 {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
		}
	}
	_, err := auth.SendPendingOAuthVerifyCode(WithPendingEmailSession(emailCodeContext("192.0.2.4"), 14), "dest3@example.org")
	require.NoError(t, err)
	_, err = auth.SendPendingOAuthVerifyCode(emailCodeContext("192.0.2.4"), "dest4@example.org")
	require.ErrorIs(t, err, ErrServiceUnavailable)
	require.EqualValues(t, 3, calls.Load())
}

func TestEmailCodeProtectionQueueFullAndStaleTask(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mailer := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true}`, &calls)
	q := &EmailQueueService{emailService: mailer, taskChan: make(chan EmailTask, 1)}
	ctx := emailCodeContext("192.0.2.12")
	send := func() error {
		_, err := q.enqueueVerifyCode(ctx, emailRegistration, 0, "a@example.org", "Example", "")
		return err
	}
	q.taskChan <- EmailTask{}
	require.Error(t, send())
	require.Empty(t, r.Keys())
	<-q.taskChan
	require.NoError(t, send())
	old := <-q.taskChan
	r.FastForward(80 * time.Second)
	require.ErrorIs(t, send(), ErrVerifyCodeTooFrequent)
	r.FastForward(5 * time.Minute)
	require.NoError(t, send())
	current := <-q.taskChan
	q.processTask(0, old)
	require.Zero(t, calls.Load())
	q.processTask(1, current)
	q.processTask(2, current)
	require.EqualValues(t, 1, calls.Load())
	require.ErrorIs(t, send(), ErrVerifyCodeTooFrequent)
}

type notifyCodeWriteFailure struct{ *emailCacheStub }

func (*notifyCodeWriteFailure) PrepareNotifyCode(context.Context, NotifyCodeWrite) (func(context.Context) error, error) {
	return nil, ErrServiceUnavailable
}

func TestEmailCodeProtectionNotifyCannotPersist(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mailer := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true}`, &calls)
	cache := &notifyCodeWriteFailure{&emailCacheStub{}}
	_, err := (&UserService{}).SendNotifyEmailCode(emailCodeContext("192.0.2.1"), 3, "a@example.org", mailer, cache)
	require.ErrorIs(t, err, ErrServiceUnavailable)
	require.Zero(t, calls.Load())
}

type scopedEmailCache struct {
	*emailCacheStub
	codes map[string]*VerificationCodeData
}

func (c *scopedEmailCache) SetVerificationCode(_ context.Context, key string, data *VerificationCodeData, _ time.Duration) error {
	c.codes[key] = data
	return nil
}
func (c *scopedEmailCache) GetVerificationCode(_ context.Context, key string) (*VerificationCodeData, error) {
	return c.codes[key], nil
}
func (c *scopedEmailCache) IncrVerificationCodeAttempts(_ context.Context, key string) (int, error) {
	data := c.codes[key]
	data.Attempts++
	return data.Attempts, nil
}
func (c *scopedEmailCache) DeleteVerificationCode(_ context.Context, key string) error {
	delete(c.codes, key)
	return nil
}

func TestEmailCodeProtectionTOTPAndCurrentBindingAreIndependent(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mail := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"cooldown_seconds":120}`, &calls)
	stub, ok := mail.cache.(*emailCacheStub)
	require.True(t, ok)
	cache := &scopedEmailCache{emailCacheStub: stub, codes: make(map[string]*VerificationCodeData)}
	mail.cache = cache
	user := &User{ID: 19, Email: "owner@example.org", Status: StatusActive}
	auth := newAuthService(&userRepoStub{user: user}, map[string]string{SettingKeyEmailVerifyEnabled: "true"}, cache, nil)
	auth.emailService = mail
	q := &EmailQueueService{emailService: mail, taskChan: make(chan EmailTask, 2)}
	totp := &TotpService{emailService: mail, settingService: auth.settingService, userRepo: auth.userRepo, emailQueueService: q}
	ctx := emailCodeContext("192.0.2.4")
	seconds, err := auth.SendEmailIdentityBindCode(ctx, user.ID, user.Email)
	require.NoError(t, err)
	require.Equal(t, 120, seconds)
	binding := cache.codes[user.Email]
	require.NotNil(t, binding)
	seconds, err = totp.SendVerifyCode(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, 120, seconds)
	q.processTask(0, <-q.taskChan)
	require.EqualValues(t, 2, calls.Load())
	require.Same(t, binding, cache.codes[user.Email])
	totpCode := cache.codes[totpVerificationKey(user.ID, user.Email)]
	require.NotNil(t, totpCode)
	require.NoError(t, totp.verifyIdentity(ctx, user, totpCode.Code, ""))
	require.Len(t, cache.codes, 1)
	require.NoError(t, mail.VerifyCode(ctx, user.Email, binding.Code))
}

type recentNotifyCache struct{ *emailCacheStub }

func (*recentNotifyCache) GetNotifyVerifyCode(context.Context, string) (*VerificationCodeData, error) {
	return &VerificationCodeData{CreatedAt: time.Now().Add(-5 * time.Second)}, nil
}

func TestEmailCodeProtectionNotifyCooldownMetadata(t *testing.T) {
	r := miniredis.RunT(t)
	var calls atomic.Int32
	mail := protectionTestMailer(t, emailguardtest.New(t, r), `{"enabled":true,"cooldown_seconds":120}`, &calls)
	ctx := emailCodeContext("192.0.2.78")
	const target = "notify@example.org"
	u := &UserService{}
	wait, err := u.SendNotifyEmailCode(ctx, 3, target, mail, mail.cache)
	require.NoError(t, err)
	require.Equal(t, 120, wait)
	r.FastForward(5 * time.Second)
	stub, ok := mail.cache.(*emailCacheStub)
	require.True(t, ok)
	old := &recentNotifyCache{stub}
	_, err = u.SendNotifyEmailCode(ctx, 3, target, mail, old)
	require.ErrorIs(t, err, ErrVerifyCodeTooFrequent)
	require.Equal(t, "115", infraerrors.FromError(err).Metadata["retry_after"])
	require.EqualValues(t, 1, calls.Load())
}

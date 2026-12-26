//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// 关闭（或未配置）邮箱验证时，注册发码必须在查重、入队和投递之前被拒绝。
func TestRegistrationCodeRequiresEmailVerifyEnabled(t *testing.T) {
	for _, tc := range []struct {
		name         string
		registration string
		emailVerify  string // 空表示设置不存在
		want         error
	}{
		{"email verify off", "true", "false", ErrEmailVerifyNotEnabled},
		{"email verify missing", "true", "", ErrEmailVerifyNotEnabled},
		{"registration off wins", "false", "false", ErrRegDisabled},
		{"registration off, verify on", "false", "true", ErrRegDisabled},
		{"both on", "true", "true", nil},
	} {
		for _, registered := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/registered=%t", tc.name, registered), func(t *testing.T) {
				const email = "person@example.org"
				var delivered atomic.Int32
				repo := &userRepoStub{exists: registered}
				auth, queue := registrationCodeGateService(t, repo, tc.registration, tc.emailVerify, &delivered)
				want := tc.want
				if want == nil && registered {
					want = ErrEmailExists
				}

				_, asyncErr := auth.SendVerifyCodeAsync(context.Background(), email)
				if want != nil {
					// 已注册与未注册的邮箱得到同一个错误，关闭时不泄露注册状态。
					require.ErrorIs(t, asyncErr, want)
					require.Empty(t, queue.taskChan)
					require.ErrorIs(t, auth.SendVerifyCode(context.Background(), email), want)
					require.Zero(t, delivered.Load())
					return
				}
				require.NoError(t, asyncErr)
				require.Len(t, queue.taskChan, 1)
				require.NoError(t, auth.SendVerifyCode(context.Background(), email))
				require.EqualValues(t, 1, delivered.Load())
			})
		}
	}
}

// 开关只约束注册发码：OAuth 补邮箱、换绑主邮箱和通知邮箱仍要能证明邮箱归属。
func TestEmailVerifyDisabledKeepsOtherCodeFlows(t *testing.T) {
	ctx := context.Background()
	var delivered atomic.Int32
	repo := &userRepoStub{user: &User{ID: 17, Email: "member@example.org", Status: StatusActive}}
	auth, _ := registrationCodeGateService(t, repo, "true", "false", &delivered)

	_, err := auth.SendPendingOAuthVerifyCode(ctx, "oauth@example.org")
	require.NoError(t, err)
	_, err = auth.SendEmailIdentityBindCode(ctx, 17, "rebind@example.org")
	require.NoError(t, err)
	_, err = (&UserService{}).SendNotifyEmailCode(ctx, 17, "notify@example.org", auth.emailService, auth.emailService.cache)
	require.NoError(t, err)
	require.EqualValues(t, 3, delivered.Load())
}

func registrationCodeGateService(t *testing.T, repo *userRepoStub, registration, emailVerify string, delivered *atomic.Int32) (*AuthService, *EmailQueueService) {
	t.Helper()
	settings := map[string]string{
		SettingKeyRegistrationEnabled: registration,
		SettingKeyEmailProvider:       EmailProviderResend,
		SettingKeySMTPFrom:            "no-reply@example.org",
		SettingKeyResendAPIKey:        "encrypted:mock",
	}
	if emailVerify != "" {
		settings[SettingKeyEmailVerifyEnabled] = emailVerify
	}
	mailer := ProvideEmailService(&settingRepoStub{values: settings}, &emailCacheStub{}, resendTestEncryptor{}, nil)
	mailer.SetResendHTTPTransport(resendRoundTripperFunc(func(*http.Request) (*http.Response, error) {
		delivered.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"mock"}`))}, nil
	}))
	// Unstarted queue: tasks stay in the channel, so nothing is delivered behind the test's back.
	queue := &EmailQueueService{emailService: mailer, taskChan: make(chan EmailTask, 4)}
	auth := newAuthService(repo, settings, nil, nil)
	auth.emailService, auth.emailQueueService = mailer, queue
	return auth, queue
}

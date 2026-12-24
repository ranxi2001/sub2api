//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// newAuthServiceForLoginExemptionTest 构造带指定用户与 Turnstile 配置的 AuthService，
// 返回服务与 Turnstile 验证探针（用于断言豁免时没有真的发起校验）。
func newAuthServiceForLoginExemptionTest(settings map[string]string, users map[string]*User) (*AuthService, *turnstileVerifierSpy) {
	cfg := &config.Config{
		Server:    config.ServerConfig{Mode: "release"},
		Turnstile: config.TurnstileConfig{Required: false},
	}
	settingService := NewSettingService(&settingRepoStub{values: settings}, cfg)
	spy := &turnstileVerifierSpy{result: &TurnstileVerifyResponse{Success: true}}
	turnstileService := NewTurnstileService(settingService, spy)
	svc := NewAuthService(nil, &userRepoStub{usersByEmail: users}, nil, nil, cfg, settingService, nil, turnstileService, nil, nil, nil, nil, nil)
	return svc, spy
}

func turnstileLoginSettings(extra map[string]string) map[string]string {
	settings := map[string]string{
		SettingKeyTurnstileEnabled:   "true",
		SettingKeyTurnstileSiteKey:   "site-key",
		SettingKeyTurnstileSecretKey: "turnstile-secret",
	}
	for k, v := range extra {
		settings[k] = v
	}
	return settings
}

func TestVerifyCaptchaForLoginExemptsHighRechargeAccount(t *testing.T) {
	users := map[string]*User{
		"vip@example.com": {ID: 1, Email: "vip@example.com", TotalRecharged: 150.5},
	}
	svc, spy := newAuthServiceForLoginExemptionTest(turnstileLoginSettings(nil), users)

	// 未配置阈值 → 默认 100；累计充值 150.5 > 100，无 token 也应通过校验层且不触发真实校验
	err := svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "vip@example.com")

	require.NoError(t, err)
	require.Zero(t, spy.called)
}

func TestVerifyCaptchaForLoginRejectsBelowThresholdAccount(t *testing.T) {
	users := map[string]*User{
		"low@example.com": {ID: 2, Email: "low@example.com", TotalRecharged: 50},
	}
	svc, spy := newAuthServiceForLoginExemptionTest(turnstileLoginSettings(nil), users)

	err := svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "low@example.com")

	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
	require.Zero(t, spy.called) // 空 token 在校验层直接失败，不会调用验证端点
}

func TestVerifyCaptchaForLoginRejectsUnknownEmail(t *testing.T) {
	svc, _ := newAuthServiceForLoginExemptionTest(turnstileLoginSettings(nil), map[string]*User{})

	err := svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "ghost@example.com")

	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
}

func TestVerifyCaptchaForLoginThresholdZeroDisablesExemption(t *testing.T) {
	users := map[string]*User{
		"vip@example.com": {ID: 1, Email: "vip@example.com", TotalRecharged: 100000},
	}
	settings := turnstileLoginSettings(map[string]string{
		SettingKeyTurnstileLoginExemptThreshold: "0",
	})
	svc, _ := newAuthServiceForLoginExemptionTest(settings, users)

	err := svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "vip@example.com")

	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
}

func TestVerifyCaptchaForLoginThresholdBoundaryIsStrictlyGreater(t *testing.T) {
	users := map[string]*User{
		"edge@example.com": {ID: 3, Email: "edge@example.com", TotalRecharged: 100},
		"over@example.com": {ID: 4, Email: "over@example.com", TotalRecharged: 100.01},
	}
	svc, spy := newAuthServiceForLoginExemptionTest(turnstileLoginSettings(nil), users)

	// == 阈值（默认 100）不豁免
	err := svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "edge@example.com")
	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)

	// > 阈值才豁免
	err = svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "over@example.com")
	require.NoError(t, err)
	require.Zero(t, spy.called)
}

func TestVerifyCaptchaForLoginCustomThreshold(t *testing.T) {
	users := map[string]*User{
		"mid@example.com": {ID: 5, Email: "mid@example.com", TotalRecharged: 150},
	}
	settings := turnstileLoginSettings(map[string]string{
		SettingKeyTurnstileLoginExemptThreshold: "200",
	})
	svc, _ := newAuthServiceForLoginExemptionTest(settings, users)

	err := svc.VerifyCaptchaForLogin(context.Background(), CaptchaProof{}, "203.0.113.10", "mid@example.com")

	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
}

func TestVerifyCaptchaGenericPathHasNoRechargeExemption(t *testing.T) {
	// 豁免只挂在登录入口（VerifyCaptchaForLogin）；注册/发码共用的 VerifyCaptcha 不受影响
	users := map[string]*User{
		"vip@example.com": {ID: 1, Email: "vip@example.com", TotalRecharged: 100000},
	}
	svc, _ := newAuthServiceForLoginExemptionTest(turnstileLoginSettings(nil), users)

	err := svc.VerifyCaptcha(context.Background(), CaptchaProof{}, "203.0.113.10")

	require.ErrorIs(t, err, ErrTurnstileVerificationFailed)
}

func TestParseTurnstileLoginExemptThreshold(t *testing.T) {
	require.Equal(t, TurnstileLoginExemptThresholdDefault, parseTurnstileLoginExemptThreshold(""))
	require.Equal(t, TurnstileLoginExemptThresholdDefault, parseTurnstileLoginExemptThreshold("not-a-number"))
	require.Equal(t, 0.0, parseTurnstileLoginExemptThreshold("0"))
	require.Equal(t, 0.0, parseTurnstileLoginExemptThreshold("-5"))
	require.Equal(t, 42.5, parseTurnstileLoginExemptThreshold("42.5"))
	require.Equal(t, TurnstileLoginExemptThresholdMax, parseTurnstileLoginExemptThreshold("999999999999"))
}

//go:build unit

package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	emailguardtest "github.com/Wei-Shaw/sub2api/internal/testutil/emailguard"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type codeTestUsers struct{ service.UserRepository }

func (codeTestUsers) ExistsByEmail(context.Context, string) (bool, error)      { return false, nil }
func (codeTestUsers) ExistsByEmailAlias(context.Context, string) (bool, error) { return false, nil }

type codeTestCaptcha struct{}

func (codeTestCaptcha) VerifyToken(_ context.Context, _, token, _ string) (*service.TurnstileVerifyResponse, error) {
	return &service.TurnstileVerifyResponse{Success: token == "valid"}, nil
}

// Keep the asynchronous worker away from all delivery transports.
type codeTestCache struct{ userHandlerEmailCacheStub }

func (codeTestCache) GetVerificationCode(context.Context, string) (*service.VerificationCodeData, error) {
	return &service.VerificationCodeData{CreatedAt: time.Now()}, nil
}

func TestEmailCodeTrustedOriginAndTurnstile(t *testing.T) {
	server := miniredis.RunT(t)
	cache := &codeTestCache{}
	cache.EmailCodeLimiter = emailguardtest.New(t, server)
	repo := &oauthCaptchaSettingRepo{values: map[string]string{
		service.SettingKeyEmailCodeProtection: `{"enabled":true,"ip_max":1}`,
		service.SettingKeyRegistrationEnabled: "true",
		service.SettingKeyEmailVerifyEnabled:  "true",
		service.SettingKeyTurnstileEnabled:    "true", service.SettingKeyTurnstileSecretKey: "mock",
	}}
	cfg := &config.Config{}
	settings := service.NewSettingService(repo, cfg)
	mail := service.NewEmailService(repo, cache)
	q := service.NewEmailQueueService(mail, 1)
	defer q.Stop()
	captcha := service.NewTurnstileService(settings, codeTestCaptcha{})
	auth := service.NewAuthService(nil, codeTestUsers{}, nil, nil, cfg, settings, mail, captcha, q, nil, nil, nil, nil)
	h := &AuthHandler{authService: auth, settingSvc: settings, cfg: cfg}
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies([]string{"192.0.2.10"}))
	const path = "/api/v1/auth/send-verify-code"
	router.POST(path, func(c *gin.Context) {
		ip.SetLegacyForwardedIPTrust(c, true)
		h.SendVerifyCode(c)
	})
	send := func(peer, forwarded, target, proof string, want int) {
		t.Helper()
		body := fmt.Sprintf(`{"email":"%s@example.org","turnstile_token":"%s"}`, target, proof)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.RemoteAddr = peer + ":443"
		req.Header.Set("X-Forwarded-For", forwarded)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, w.Body.String())
	}
	send("192.0.2.1", "203.0.113.1", "one", "invalid", 400)
	require.Empty(t, server.Keys())
	send("192.0.2.1", "203.0.113.1", "one", "valid", 200)
	send("192.0.2.1", "203.0.113.2", "two", "valid", 429)
	send("192.0.2.10", "203.0.113.1", "two", "valid", 200)
	send("192.0.2.10", "203.0.113.2", "three", "valid", 200)
}

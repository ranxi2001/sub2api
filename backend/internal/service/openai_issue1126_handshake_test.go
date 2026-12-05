//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIssue1126SharedHandshakeCredentialState(t *testing.T) {
	for _, tc := range []struct {
		name, body                            string
		headers                               http.Header
		wantError, wantTemp, wantInvalidation int
	}{
		{name: "invalidated", body: `{"error":{"type":"authentication_error","code":"token_invalidated"}}`, wantError: 1},
		{name: "revoked", body: `{"error":{"code":"token_revoked"}}`, wantError: 1},
		{name: "normalized_revocation", body: `{"error":{"code":" TOKEN_REVOKED "}}`, wantError: 1},
		{name: "refreshable", body: `{"error":{"code":"invalid_token"}}`, wantError: 1, wantInvalidation: 1},
		{name: "access_token_invalid", body: `{"error":{"code":"access_token_invalid"}}`, wantError: 1, wantInvalidation: 1},
		{name: "invalid_credentials", body: `{"error":{"code":"invalid_credentials"}}`, wantError: 1, wantInvalidation: 1},
		{name: "credential_invalid", body: `{"error":{"code":"credential_invalid"}}`, wantError: 1, wantInvalidation: 1},
		{name: "invalid_api_key", body: `{"error":{"code":"invalid_api_key"}}`, wantError: 1, wantInvalidation: 1},
		{name: "api_key_disabled", body: `{"error":{"code":"api_key_disabled"}}`, wantError: 1, wantInvalidation: 1},
		{name: "credential_proxy_header", body: `{"error":{"code":"invalid_credentials"}}`, headers: http.Header{"Proxy-Authenticate": {"fixture"}}},
		{name: "proxy_header", body: `{"error":{"code":"token_revoked"}}`, headers: http.Header{"Proxy-Authenticate": {"fixture"}}},
		{name: "proxy_code", body: `{"error":{"code":"proxy_authentication_required"}}`},
		{name: "generic_authentication", body: `{"error":{"type":"authentication_error"}}`},
		{name: "ip_policy", body: `{"error":{"message":"Your IP is not authorized to make this request."}}`},
		{name: "wrapped_capacity", body: `{"error":{"message":"authentication failed (status=503): Too many concurrent requests"}}`},
		{name: "html", body: `<html>Unauthorized</html>`},
		{name: "empty"},
		{name: "duplicate_code", body: `{"error":{"code":"invalid_token","code":"token_revoked"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &issue1126AuthRepo{}
			invalidator := &tokenCacheInvalidatorRecorder{}
			s := &OpenAIGatewayService{rateLimitService: NewRateLimitService(repo, nil, &config.Config{}, nil, nil)}
			s.rateLimitService.SetTokenCacheInvalidator(invalidator)
			a := wsSSETestAccount()
			a.Credentials["refresh_token"] = "synthetic-refresh"
			// A trustworthy refusal must survive a disconnect; no response means
			// there is no evidence to penalize the account.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			s.handleOpenAIWSDialTransientFailure(ctx, a, "gpt-5.1", &openAIWSDialError{
				StatusCode: http.StatusUnauthorized, ResponseHeaders: tc.headers, ResponseBody: []byte(tc.body),
			})
			require.Equal(t, tc.wantError, repo.setErrorCalls)
			require.Equal(t, tc.wantTemp, repo.tempCalls)
			require.Len(t, invalidator.accounts, tc.wantInvalidation)
			if tc.wantError+tc.wantTemp > 0 {
				require.True(t, s.isOpenAIAccountRuntimeBlocked(a))
			}
		})
	}
}

func TestIssue1126AcceleratedHandshakeStateExactlyOnce(t *testing.T) {
	for _, body := range []string{
		wsSSETestRequest,
		`{"model":"gpt-5.1","stream":true,"instructions":"test","input":[{"role":"assistant","content":"previous answer"},{"role":"user","content":"continue"}]}`,
	} {
		t.Run(body, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			d := &wsSSETestDialer{status: 401, err: &openAIWSHandshakeError{
				Body: []byte(`{"error":{"code":"token_invalidated"}}`), Err: errors.New("synthetic refusal"),
			}}
			s := wsSSETestService(t, d, wsSSEGuardHTTPUpstream())
			repo := &rateLimitAccountRepoStub{}
			s.rateLimitService = NewRateLimitService(repo, nil, s.cfg, nil, nil)
			_, err := s.Forward(context.Background(), c, wsSSETestAccount(), []byte(body))
			require.Error(t, err)
			require.Equal(t, 1, repo.setErrorCalls, "state must not depend on history or run twice on the retry path")
			require.Zero(t, repo.tempCalls)
			require.EqualValues(t, 1, d.calls.Load())
		})
	}
}

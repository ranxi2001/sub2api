//go:build unit

package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccountTestService_OpenAIWrappedConcurrency401(t *testing.T) {
	for _, mode := range []string{AccountTestModeDefault, AccountTestModeCompact} {
		for _, tc := range []struct {
			name     string
			body     string
			capacity bool
			revoked  bool
		}{
			{
				name:     "json_reason",
				body:     `{"error":{"code":null,"message":"authentication failed (status=503): {\"error\":\"Too many concurrent requests\"}","param":null,"type":"authentication_error"}}`,
				capacity: true,
			},
			{
				name:     "plain_reason",
				body:     `{"error":{"message":"authentication failed (status=503): Too many concurrent requests"}}`,
				capacity: true,
			},
			{name: "bad_token", body: `{"error":"bad token"}`},
			{
				name:    "revocation_code_takes_precedence",
				body:    `{"error":{"code":"token_revoked","message":"authentication failed (status=503): Too many concurrent requests"}}`,
				revoked: true,
			},
			{
				name:    "request_echo_is_not_provider_error",
				body:    `{"error":{"code":"token_revoked","message":"Token has been revoked"},"input":{"error":{"message":"authentication failed (status=503): Too many concurrent requests"}}}`,
				revoked: true,
			},
			{
				name: "other_nested_503_is_not_capacity",
				body: `{"error":{"message":"authentication failed (status=503): unknown authentication service error"}}`,
			},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				ctx, recorder := newTestContext()
				direct, revoked, native := false, false, false
				ctx.Request = ctx.Request.WithContext(withPelicanTestOptions(ctx.Request.Context(), pelicanTestOptions{
					directOAuth401: &direct, directOAuthRevoked401: &revoked, nativeOAuthTransport: &native,
				}))
				repo := &openAIAccountTestRepo{}
				upstream := &queuedHTTPUpstream{responses: []*http.Response{newJSONResponse(http.StatusUnauthorized, tc.body)}}
				svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream}
				account := &Account{
					ID: 80, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
					Status: StatusActive, Schedulable: true, Concurrency: 1,
					Credentials: map[string]any{"access_token": "test-token"},
				}

				err := svc.testOpenAIAccountConnection(ctx, account, "gpt-5.4", "", mode)
				require.Error(t, err)
				require.Len(t, upstream.requests, 1, "classification must not replay a probe")
				require.Contains(t, recorder.Body.String(), `"type":"error"`)
				require.NotContains(t, recorder.Body.String(), `"type":"test_complete"`)
				if tc.capacity {
					require.Zero(t, repo.setErrorID, "temporary capacity must not mark credentials invalid")
					require.False(t, direct, "capacity must not count toward OAuth 401 rule cleanup")
					require.False(t, revoked)
					require.Equal(t, http.StatusServiceUnavailable, ctx.GetInt("quality_terminal_http_status"))
					require.Contains(t, err.Error(), "API returned 503: Too many concurrent requests")
					require.Contains(t, recorder.Body.String(), "retry later (upstream HTTP 401)")
				} else {
					require.Equal(t, account.ID, repo.setErrorID)
					require.Contains(t, repo.setErrorMsg, "Authentication failed (401)")
					require.Equal(t, http.StatusUnauthorized, ctx.GetInt("quality_terminal_http_status"))
					if mode == AccountTestModeDefault {
						require.True(t, native)
						require.True(t, direct)
						require.Equal(t, tc.revoked, revoked)
					}
				}
				require.Zero(t, repo.clearedErrorID)
				require.Zero(t, repo.rateLimitedID)
				require.Empty(t, repo.bulkUpdatedIDs)
				require.True(t, account.Schedulable)
				if mode == AccountTestModeCompact {
					require.Equal(t, http.StatusUnauthorized, repo.updatedExtra["openai_compact_last_status"], "retain actual upstream status")
					require.NotContains(t, repo.updatedExtra, "openai_compact_supported", "capacity/auth failure does not establish compact support")
				}
			})
		}
	}
}

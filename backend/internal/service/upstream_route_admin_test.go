//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAdminSavesUpstreamRoutes(t *testing.T) {
	routes := func(to string) map[string]any {
		return map[string]any{AccountExtraUpstreamRoutes: []any{map[string]any{"to": to, "models": []any{" gpt-5 ", "gpt-5"}}}}
	}
	want := []any{map[string]any{"to": APIProtocolChatCompletions, "models": []any{"gpt-5"}}}
	key := func(id int64, platform string) *Account {
		return &Account{ID: id, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive,
			Credentials: map[string]any{"api_key": "sk-1", "base_url": "https://relay.example/v1"}}
	}

	t.Run("create", func(t *testing.T) {
		input := &CreateAccountInput{Name: "relay", Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: key(0, PlatformAnthropic).Credentials}
		account, err := buildAccountForCreate(input, routes(APIProtocolChatCompletions))
		require.NoError(t, err)
		require.Equal(t, want, account.Extra[AccountExtraUpstreamRoutes])

		_, err = buildAccountForCreate(input, routes("soap"))
		requireApplicationErrorReason(t, err, "INVALID_UPSTREAM_ROUTES")
	})

	t.Run("patch and update", func(t *testing.T) {
		repo := &accountRepoStubForBulkUpdate{getByIDAccounts: map[int64]*Account{1: key(1, PlatformGemini), 2: key(2, PlatformGrok)}}
		svc := &adminServiceImpl{accountRepo: repo}
		requireApplicationErrorReason(t, svc.UpdateAccountExtra(context.Background(), 1, routes("soap")), "INVALID_UPSTREAM_ROUTES")
		requireApplicationErrorReason(t, svc.UpdateAccountExtra(context.Background(), 2, routes(APIProtocolResponses)), "INVALID_UPSTREAM_ROUTES")

		_, err := svc.UpdateAccount(context.Background(), 1, &UpdateAccountInput{Extra: routes("soap")})
		requireApplicationErrorReason(t, err, "INVALID_UPSTREAM_ROUTES")
		require.Empty(t, repo.updatedAccounts)
	})

	t.Run("bulk", func(t *testing.T) {
		repo := &accountRepoStubForBulkUpdate{getByIDsAccounts: []*Account{key(1, PlatformOpenAI), key(2, PlatformGemini)}}
		svc := &adminServiceImpl{accountRepo: repo}
		_, err := svc.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{AccountIDs: []int64{1, 2}, Extra: routes(APIProtocolChatCompletions)})
		require.NoError(t, err)
		require.Equal(t, want, repo.lastBulkUpdate.Extra[AccountExtraUpstreamRoutes])

		// One account that cannot use routes stops the whole batch.
		repo = &accountRepoStubForBulkUpdate{getByIDsAccounts: []*Account{key(1, PlatformOpenAI), key(2, PlatformGrok)}}
		svc = &adminServiceImpl{accountRepo: repo}
		_, err = svc.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{AccountIDs: []int64{1, 2}, Extra: routes(APIProtocolChatCompletions)})
		requireApplicationErrorReason(t, err, "INVALID_UPSTREAM_ROUTES")
		require.Zero(t, repo.bulkUpdateCalls)
	})
}

// A converted or custom upstream has no count_tokens endpoint, so the gateway
// estimates instead of sending the prompt to an address that answers 404.
func TestCountTokensStaysLocalOnRoutes(t *testing.T) {
	body := `{"model":"public","messages":[{"role":"user","content":"hello there"}]}`
	for _, platform := range []string{PlatformAnthropic, PlatformOpenAI} {
		for _, to := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolGemini} {
			t.Run(platform+"/"+to, func(t *testing.T) {
				upstream := &routeUpstream{}
				openAI := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader(body))
				account := routedAccount(platform, UpstreamRoute{To: to})
				if platform == PlatformOpenAI {
					require.NoError(t, openAI.ForwardCountTokensAsAnthropic(c.Request.Context(), c, account, []byte(body), ""))
				} else {
					svc := &GatewayService{cfg: openAI.cfg, httpUpstream: upstream, rateLimitService: &RateLimitService{}, upstreamBridge: openAI}
					parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(body)), PlatformAnthropic)
					require.NoError(t, err)
					require.NoError(t, svc.ForwardCountTokens(c.Request.Context(), c, account, parsed))
				}
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Positive(t, gjson.Get(rec.Body.String(), "input_tokens").Int())
				require.Nil(t, upstream.lastReq)
			})
		}
	}
}

// A custom address hides the protocol from the path. Session renewal and the
// first-output timeout must keep working on it.
func TestUpstreamRouteKeepsFailoverRules(t *testing.T) {
	for name, tc := range map[string]struct {
		route     UpstreamRoute
		path      string
		body      string
		wantPath  string
		wantProto string
	}{
		"custom chat path": {
			UpstreamRoute{To: APIProtocolChatCompletions, URL: "/relay/chat"}, "/v1/chat/completions",
			`{"model":"gpt-5.4","stream":true,"messages":[]}`, "/relay/chat", failoverProtocolChat,
		},
		"Gemini behind an OpenAI account": {
			UpstreamRoute{To: APIProtocolGemini, URL: "/g/{model}"}, "/v1/messages",
			`{"model":"gemini-3-flash","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`, "/g/upstream-model", failoverProtocolGemini,
		},
	} {
		t.Run(name, func(t *testing.T) {
			account := routedAccount(PlatformOpenAI, tc.route).withUpstreamRoute(t.Context(), APIProtocolChatCompletions, "public", false)
			req := generationRequest(t, t.Context(), tc.path, tc.body, nil)
			_, err := sendUpstreamRoute(account, req, nil, func(base string) (string, error) { return base, nil }, func(sent *http.Request) (*http.Response, error) {
				require.Equal(t, tc.wantPath, sent.URL.Path)
				require.Equal(t, tc.wantProto, failoverProtocol(sent))
				return nil, io.ErrUnexpectedEOF
			})
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		})
	}

	t.Run("silent converted stream", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			account := routedAccount(PlatformAnthropic).bindUpstreamRoute(UpstreamRoute{To: APIProtocolGemini})
			pool := &failoverPool{accounts: []Account{*account}}
			state := enabledTestFailover()
			_, _, err := state.choose(t.Context(), pool.choice(nil))
			require.NoError(t, err)
			ctx, stop := context.WithTimeout(WithRequestFailover(t.Context(), state), time.Hour)
			defer stop()
			begin := time.Now()
			req := generationRequest(t, ctx, "/v1/messages", `{"model":"gemini-3-flash","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`, nil)
			_, err = sendWithFailover(req, account, func(attempt *http.Request) (*http.Response, error) {
				return sendUpstreamRoute(account, attempt, nil, func(base string) (string, error) { return base, nil }, func(sent *http.Request) (*http.Response, error) {
					require.Contains(t, sent.URL.Path, ":streamGenerateContent")
					return scriptedStream(sent, nil, scriptedChunk{time.Second, ": ping\r\n\r\n"}), nil
				})
			})
			var timeout *firstOutputTimeoutError
			require.ErrorAs(t, err, &timeout)
			require.Equal(t, 30*time.Second, time.Since(begin))
			synctest.Wait()
		})
	})
}

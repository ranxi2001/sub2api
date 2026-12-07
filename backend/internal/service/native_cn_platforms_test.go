package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestNativeCNCompatibleForwarding(t *testing.T) {
	for _, tc := range []struct{ platform, model, base, target string }{
		{PlatformMiMo, "mimo-v2.6-pro", "https://relay.example.com", "https://relay.example.com/v1/chat/completions"},
		{PlatformDoubao, "doubao-seed-2.1-turbo", "https://ark.cn-beijing.volces.com/api/v3", "https://ark.cn-beijing.volces.com/api/v3/chat/completions"},
		{PlatformHunyuan, "Hy4", "https://relay.example.com/v1", "https://relay.example.com/v1/chat/completions"},
	} {
		for _, endpoint := range []string{"/v1/chat/completions", "/v1/responses"} {
			for _, stream := range []bool{false, true} {
				for _, status := range []int{http.StatusOK, http.StatusBadRequest} {
					t.Run(fmt.Sprint(status)+tc.platform+endpoint+map[bool]string{false: "/buffered", true: "/stream"}[stream], func(t *testing.T) {
						account := &Account{ID: 91, Platform: tc.platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
							Credentials: map[string]any{"api_key": "fixture-key", "base_url": tc.base, "model_mapping": map[string]any{"public-alias": tc.model}}}
						response := `{"id":"chatcmpl-fixture","object":"chat.completion","model":"qwen3.8-max","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
						contentType := "application/json"
						if stream {
							contentType = "text/event-stream"
							response = "data: " + `{"id":"chatcmpl-fixture","object":"chat.completion.chunk","model":"qwen3.8-max","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}` + "\n\ndata: " + `{"id":"chatcmpl-fixture","object":"chat.completion.chunk","model":"qwen3.8-max","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\ndata: [DONE]\n\n"
						}
						response = strings.ReplaceAll(response, "qwen3.8-max", tc.model)
						if status != http.StatusOK {
							response = `{"error":{"type":"invalid_request_error","message":"fixture rejection"}}`
							contentType = "application/json"
						}
						upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(response))}}
						svc := &OpenAIGatewayService{cfg: deepSeekChatFallbackTestConfig(), httpUpstream: upstream}
						body := `{"model":"public-alias","messages":[{"role":"user","content":"hi"}],"stream":` + map[bool]string{false: "false", true: "true"}[stream] + `}`
						if endpoint == "/v1/responses" {
							body = `{"model":"public-alias","input":"hi","stream":` + map[bool]string{false: "false", true: "true"}[stream] + `}`
						}
						recorder := httptest.NewRecorder()
						c, _ := gin.CreateTestContext(recorder)
						c.Request = httptest.NewRequest(http.MethodPost, endpoint, bytes.NewBufferString(body))
						c.Request.Header.Set("Content-Type", "application/json")
						var result *OpenAIForwardResult
						var err error
						if endpoint == "/v1/responses" {
							result, err = svc.Forward(context.Background(), c, account, []byte(body))
						} else {
							result, err = svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(body), "", "")
						}
						if status != http.StatusOK {
							require.Error(t, err)
							require.NotContains(t, recorder.Body.String(), "fixture-key")
							require.Equal(t, tc.target, upstream.lastReq.URL.String())
							return
						}
						require.NoError(t, err)
						require.NotNil(t, result)
						require.Equal(t, tc.target, upstream.lastReq.URL.String())
						require.Equal(t, "Bearer fixture-key", upstream.lastReq.Header.Get("Authorization"))
						require.Equal(t, tc.model, gjson.GetBytes(upstream.lastBody, "model").String())
						require.Equal(t, tc.platform, account.Platform)
						require.Contains(t, recorder.Body.String(), "ok")
					})
				}
			}
		}
	}
}

func TestNativeCNPlatformsAPIKeyContract(t *testing.T) {
	for _, platform := range []string{PlatformMiMo, PlatformDoubao, PlatformHunyuan} {
		require.True(t, domain.UsesOpenAIGateway(platform))
		require.Equal(t, platform, NormalizeOpenAICompatiblePlatform(platform))
		require.False(t, IsCNProvider(platform), "no provider balance probe")
		profile := LookupProviderProfile(platform)
		require.False(t, profile.SupportsProtocol(AccountModePayG, APIProtocolResponses))
		require.False(t, profile.SupportsProtocol(AccountModePayG, APIProtocolAnthropic))
		for _, kind := range []string{AccountTypeAPIKey, AccountTypeOAuth, AccountTypeSetupToken, AccountTypeServiceAccount} {
			a, err := buildAccountForCreate(&CreateAccountInput{Platform: platform, Type: kind, Credentials: map[string]any{"api_key": "fixture-key"}}, map[string]any{})
			if kind != AccountTypeAPIKey {
				require.Error(t, err)
				continue
			}
			require.NoError(t, err)
			require.Equal(t, platform, a.Platform)
			require.Equal(t, profile.DefaultBaseURL(AccountModePayG, APIProtocolChatCompletions), a.GetOpenAIBaseURL())
			for _, inbound := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
				require.Equal(t, APIProtocolChatCompletions, resolveUpstreamProtocol(a, inbound, "fixture-model", nil))
			}
		}
	}
}

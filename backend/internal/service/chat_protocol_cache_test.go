//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGPT62ChatCachePrefixAndUsage(t *testing.T) {
	for _, model := range []string{"gpt-6.2-sol", "gpt-6.2-astra"} {
		for _, accountType := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
			for _, role := range []string{"system", "developer"} {
				for _, stream := range []bool{false, true} {
					for _, jsonObject := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/%s/%s/stream=%t/json=%t", model, accountType, role, stream, jsonObject), func(t *testing.T) {
							const prefix = "Fixed prefix: return JSON with the answer."
							body := map[string]any{
								"model": model, "stream": stream,
								"prompt_cache_options": map[string]any{"mode": "explicit", "ttl": "12h"},
								"prompt_cache_key":     "fixture-stable-key",
								"messages": []any{
									map[string]any{"role": role, "content": []any{map[string]any{"type": "text", "text": prefix, "prompt_cache_breakpoint": map[string]any{"mode": "explicit"}}}},
									map[string]any{"role": "user", "content": "fixture question"},
								},
							}
							if jsonObject {
								body["response_format"] = map[string]any{"type": "json_object"}
							}
							wire, err := json.Marshal(body)
							require.NoError(t, err)
							sse := `data: {"type":"response.completed","response":{"id":"resp_cache","model":"` + model + `","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1000,"output_tokens":10,"input_tokens_details":{"cached_tokens":200,"cache_write_tokens":300,"cache_write_tokens_details":{"ttl_30m_tokens":0,"ttl_12h_tokens":300}}}}}` + "\n\n"
							upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sse))}}
							svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
							account := &Account{ID: 1, Platform: PlatformOpenAI, Type: accountType, Concurrency: 1, Credentials: map[string]any{"api_key": "fixture-key", "access_token": "fixture-token", "chatgpt_account_id": "fixture-account", "base_url": "https://api.openai.com"}}
							rec := httptest.NewRecorder()
							c, _ := gin.CreateTestContext(rec)
							c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(wire)))
							result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, wire, "fixture-stable-key", "")
							require.NoError(t, err)
							require.Equal(t, "", gjson.GetBytes(upstream.lastBody, "instructions").String())
							wantRole := role
							if accountType == AccountTypeOAuth {
								wantRole = "developer"
							}
							require.Equal(t, wantRole, gjson.GetBytes(upstream.lastBody, "input.0.role").String())
							require.Equal(t, prefix, gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").String())
							breakpoint := gjson.GetBytes(upstream.lastBody, "input.0.content.0.prompt_cache_breakpoint")
							if accountType == AccountTypeOAuth {
								require.False(t, breakpoint.Exists())
							} else {
								require.Equal(t, "explicit", breakpoint.Get("mode").String())
							}
							require.Equal(t, "explicit", gjson.GetBytes(upstream.lastBody, "prompt_cache_options.mode").String())
							require.Equal(t, "12h", gjson.GetBytes(upstream.lastBody, "prompt_cache_options.ttl").String())
							require.Equal(t, 1, strings.Count(string(upstream.lastBody), prefix))
							require.True(t, gjson.GetBytes(upstream.lastBody, "stream").Bool())
							require.Equal(t, 200, result.Usage.CacheReadInputTokens)
							require.Equal(t, 300, result.Usage.CacheCreationInputTokens)
							require.Equal(t, 300, result.Usage.CacheCreation12hInputTokens)
							require.Zero(t, result.Usage.CacheCreation30mInputTokens)
							require.Contains(t, rec.Body.String(), `"cached_tokens":200`)
							require.Contains(t, rec.Body.String(), `"cache_write_tokens":300`)
							if stream {
								require.Contains(t, rec.Body.String(), "[DONE]")
							} else {
								require.True(t, json.Valid(rec.Body.Bytes()))
							}
						})
					}
				}
			}
		}
	}
}

func TestGPT62ChatImplicitStringSystemStaysInInput(t *testing.T) {
	for _, stream := range []bool{false, true} {
		body := []byte(fmt.Sprintf(`{"model":"gpt-6.2-sol","messages":[{"role":"system","content":"stable instructions"},{"role":"user","content":"hello"}],"stream":%t}`, stream))
		wire := forwardOAuthChatCompletionsForUpstreamBodyWithModel(t, body, "gpt-6.2-sol")
		require.Equal(t, "developer", gjson.GetBytes(wire, "input.0.role").String())
		require.Equal(t, "stable instructions", gjson.GetBytes(wire, "input.0.content").String())
		require.Empty(t, gjson.GetBytes(wire, "instructions").String())
		require.NotEmpty(t, gjson.GetBytes(wire, "prompt_cache_key").String())
	}
}

func TestCodexSystemCacheBreakpointIsNotLosslessText(t *testing.T) {
	body := map[string]any{"input": []any{map[string]any{"role": "system", "content": []any{map[string]any{"type": "input_text", "text": "prefix", "prompt_cache_breakpoint": map[string]any{"mode": "explicit"}}}}}}
	require.True(t, extractSystemMessagesFromInput(body, true))
	wire, err := json.Marshal(body)
	require.NoError(t, err)
	require.Equal(t, "developer", gjson.GetBytes(wire, "input.0.role").String())
	require.True(t, gjson.GetBytes(wire, "input.0.content.0.prompt_cache_breakpoint").Exists())
}

func TestAnthropicChatCacheControlsReachBothUpstreamAdapters(t *testing.T) {
	for _, adapter := range []string{"anthropic", "native"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", adapter, stream), func(t *testing.T) {
				body := []byte(fmt.Sprintf(`{"model":"claude-opus-4-6","stream":%t,"cache_control":{"type":"ephemeral"},"messages":[{"role":"system","content":[{"type":"text","text":"fixed prefix","cache_control":{"type":"ephemeral","ttl":"1h"}}]},{"role":"user","content":[{"type":"text","text":"question","cache_control":{"type":"ephemeral","ttl":"5m"}}]}]}`, stream))
				sse := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_cache\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-opus-4-6\",\"content\":[],\"usage\":{\"input_tokens\":11,\"cache_read_input_tokens\":8004,\"cache_creation_input_tokens\":128}}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"ok\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
				upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sse))}}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
				if adapter == "native" {
					svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
					result, err := svc.forwardChatCompletionsViaNativeAnthropic(context.Background(), c, nativeAnthropicTestAccount(), body, "")
					require.NoError(t, err)
					require.Equal(t, 8004, result.Usage.CacheReadInputTokens)
					require.Equal(t, 128, result.Usage.CacheCreationInputTokens)
				} else {
					svc := &GatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
					account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-key"}}
					result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
					require.NoError(t, err)
					require.Equal(t, 8004, result.Usage.CacheReadInputTokens)
					require.Equal(t, 128, result.Usage.CacheCreationInputTokens)
				}
				wantPath := "/v1/messages"
				if adapter == "native" {
					wantPath = "/anthropic/v1/messages"
				}
				require.Equal(t, wantPath, upstream.lastReq.URL.Path)
				require.Equal(t, "ephemeral", gjson.GetBytes(upstream.lastBody, "cache_control.type").String())
				require.Equal(t, "fixed prefix", gjson.GetBytes(upstream.lastBody, "system.0.text").String())
				require.Equal(t, "1h", gjson.GetBytes(upstream.lastBody, "system.0.cache_control.ttl").String())
				require.Equal(t, "5m", gjson.GetBytes(upstream.lastBody, "messages.0.content.0.cache_control.ttl").String())
				require.Contains(t, rec.Body.String(), `"cached_tokens":8004`)
				require.Contains(t, rec.Body.String(), `"cache_creation_tokens":128`)
			})
		}
	}
}

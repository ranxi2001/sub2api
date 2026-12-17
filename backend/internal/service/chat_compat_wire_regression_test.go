//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChatAnthropicBufferedWire(t *testing.T) {
	for _, tt := range []struct {
		name    string
		forward func(*gin.Context, *httpUpstreamRecorder, []byte) error
	}{
		{"Anthropic gateway", func(c *gin.Context, upstream *httpUpstreamRecorder, body []byte) error {
			cfg := rawChatCompletionsTestConfig()
			cfg.Gateway.MinOutputTokens = 128
			svc := &GatewayService{cfg: cfg, httpUpstream: upstream}
			account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
			return err
		}},
		{"OpenAI gateway native Messages", func(c *gin.Context, upstream *httpUpstreamRecorder, body []byte) error {
			cfg := rawChatCompletionsTestConfig()
			cfg.Gateway.MinOutputTokens = 128
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, nativeAnthropicTestAccount(), body, "", "")
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const sse = `event: message_start
data: {"type":"message_start","message":{"id":"msg_limit","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":3,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thinking"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`
			upstream := chatMetaStreamUpstream()
			upstream.resp.Body = io.NopCloser(strings.NewReader(sse))
			body := []byte(`{"model":"claude-sonnet-4-5","max_tokens":1,"stream":false,"messages":[{"role":"user","content":"hi"}]}`)
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)

			require.NoError(t, tt.forward(c, upstream, body))
			require.Len(t, upstream.requests, 1)
			assert.Equal(t, "1", gjson.GetBytes(upstream.lastBody, "max_tokens").Raw, string(upstream.lastBody))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			choice := gjson.GetBytes(rec.Body.Bytes(), "choices.0")
			require.Equal(t, "thinking", choice.Get("message.reasoning_content").String(), rec.Body.String())
			require.Equal(t, "length", choice.Get("finish_reason").String(), rec.Body.String())
			assert.Equal(t, "null", choice.Get("message.content").Raw, rec.Body.String())
		})
	}
}

func TestLegacyResponsesAnthropicTokenLimit(t *testing.T) {
	for _, tt := range []struct {
		name    string
		forward func(*gin.Context, *httpUpstreamRecorder, []byte) error
	}{
		{"Anthropic gateway", func(c *gin.Context, upstream *httpUpstreamRecorder, body []byte) error {
			cfg := rawChatCompletionsTestConfig()
			cfg.Gateway.MinOutputTokens = 128
			svc := &GatewayService{cfg: cfg, httpUpstream: upstream}
			account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}
			_, err := svc.ForwardAsResponses(context.Background(), c, account, body, nil)
			return err
		}},
		{"OpenAI gateway native Messages", func(c *gin.Context, upstream *httpUpstreamRecorder, body []byte) error {
			cfg := rawChatCompletionsTestConfig()
			cfg.Gateway.MinOutputTokens = 128
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			_, err := svc.Forward(context.Background(), c, nativeAnthropicTestAccount(), body)
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, fields := range []string{
				`"max_tokens":1,"messages":[{"role":"user","content":"hi"}]`,
				`"max_output_tokens":1,"input":"hi"`,
			} {
				body := []byte(`{"model":"claude-sonnet-4-5","stream":false,` + fields + `}`)
				c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/responses", body)
				upstream := chatMetaStreamUpstream()
				require.NoError(t, tt.forward(c, upstream, body))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				assert.Equal(t, "1", gjson.GetBytes(upstream.lastBody, "max_tokens").Raw, string(upstream.lastBody))
			}
		})
	}
}

func TestGeminiCompatTokenLimitOnWire(t *testing.T) {
	for _, route := range []string{"/v1/chat/completions", "/v1/responses"} {
		t.Run(route, func(t *testing.T) {
			body := []byte(`{"model":"gemini-4-argon","stream":false,"max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`)
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1}}`)),
			}}
			cfg := rawChatCompletionsTestConfig()
			cfg.Gateway.MinOutputTokens = 128
			svc := &GeminiMessagesCompatService{cfg: cfg, httpUpstream: upstream}
			c, rec := newAntigravityCompatContext(http.MethodPost, route, body)
			account := geminiCompatThinkingTestAccount()
			if route == "/v1/responses" {
				_, err := svc.ForwardAsResponses(context.Background(), c, account, body)
				require.NoError(t, err)
			} else {
				_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body)
				require.NoError(t, err)
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, "1", gjson.GetBytes(upstream.lastBody, "generationConfig.maxOutputTokens").Raw, string(upstream.lastBody))
		})
	}
}

func TestLegacyResponsesFileIngressAnthropicTokenLimit(t *testing.T) {
	ctx := context.Background()
	body := []byte(`{"model":"deepseek-chat","max_tokens":1,"messages":[{"role":"user","content":[{"type":"file","file_id":"file-owned"},{"type":"text","text":"hi"}]}]}`)
	cfg := rawChatCompletionsTestConfig()
	cfg.Gateway.MinOutputTokens = 128
	upstream := chatMetaStreamUpstream()
	account := nativeAnthropicTestAccount()
	account.Platform = PlatformDeepseek
	account.Credentials["base_url"] = "http://anthropic.example"
	store := &testDeepseekFileCache{}
	require.NoError(t, store.SaveDeepseekFile(ctx, 7, DeepseekFile{ID: "file-owned", AccountID: account.ID, Origin: "http://anthropic.example"}))
	svc := &OpenAIGatewayService{cfg: cfg, cache: store, httpUpstream: upstream}
	ctx, body, err := svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, APIProtocolResponses, 7, body)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(body, "messages").Exists())
	c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/responses", body)
	c.Request = c.Request.WithContext(ctx)
	_, err = svc.Forward(ctx, c, account, body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "1", gjson.GetBytes(upstream.lastBody, "max_tokens").Raw, string(upstream.lastBody))
}

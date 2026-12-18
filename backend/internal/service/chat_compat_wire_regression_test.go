//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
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

// chatAnthropicWireForwards are the two entrypoints that send a Chat
// Completions request to an Anthropic Messages endpoint.
func chatAnthropicWireForwards() map[string]func(*gin.Context, *httpUpstreamRecorder, []byte) error {
	return map[string]func(*gin.Context, *httpUpstreamRecorder, []byte) error{
		"Anthropic gateway": func(c *gin.Context, upstream *httpUpstreamRecorder, body []byte) error {
			svc := &GatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk-test"}}
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, nil)
			return err
		},
		"OpenAI gateway native Messages": func(c *gin.Context, upstream *httpUpstreamRecorder, body []byte) error {
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			_, err := svc.ForwardAsChatCompletions(context.Background(), c, nativeAnthropicTestAccount(), body, "", "")
			return err
		},
	}
}

func TestChatAnthropicOutputControlsOnWire(t *testing.T) {
	const schema = `{"type":"object","properties":{"name":{"type":"string"},"age":{"type":"integer"}},"required":["name","age"],"additionalProperties":false}`
	body := []byte(`{"model":"claude-opus-4-8","max_tokens":2000,"stream":false,"reasoning_effort":"high","stop":["5"],` +
		`"response_format":{"type":"json_schema","json_schema":{"name":"person","strict":true,"schema":` + schema + `}},` +
		`"messages":[{"role":"user","content":"Extract: Alice is 31 years old."}]}`)
	for name, forward := range chatAnthropicWireForwards() {
		t.Run(name, func(t *testing.T) {
			upstream := chatMetaStreamUpstream()
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
			require.NoError(t, forward(c, upstream, body))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			sent := upstream.lastBody
			assert.Equal(t, `["5"]`, gjson.GetBytes(sent, "stop_sequences").Raw, string(sent))
			assert.JSONEq(t, `{"type":"json_schema","schema":`+schema+`}`, gjson.GetBytes(sent, "output_config.format").Raw, string(sent))
			// Opus 4.8 returns a 400 for thinking.type=enabled.
			assert.JSONEq(t, `{"type":"adaptive"}`, gjson.GetBytes(sent, "thinking").Raw, string(sent))
			assert.Equal(t, "high", gjson.GetBytes(sent, "output_config.effort").String(), string(sent))
			assert.Equal(t, "2000", gjson.GetBytes(sent, "max_tokens").Raw, string(sent))
		})
	}
}

func TestChatAnthropicUpstreamErrorType(t *testing.T) {
	body := []byte(`{"model":"claude-opus-4-8","max_tokens":16,"stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	const upstreamError = `{"type":"error","error":{"type":"invalid_request_error","message":"\"thinking.type.enabled\" is not supported for this model."}}`
	for name, forward := range chatAnthropicWireForwards() {
		t.Run(name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(upstreamError)),
			}}
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
			require.Error(t, forward(c, upstream, body))
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "invalid_request_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String(), rec.Body.String())
			assert.Contains(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String(), "thinking.type.enabled")
		})
	}

	t.Run("parameter error after queue heartbeat", func(t *testing.T) {
		request := []byte(`{"model":"claude-opus-4-8","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(upstreamError)),
		}}
		c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", request)
		c.Header("Content-Type", "text/event-stream")
		_, err := c.Writer.WriteString(": ping\n\n")
		require.NoError(t, err)
		c.Writer.Flush()
		require.Error(t, chatAnthropicWireForwards()["Anthropic gateway"](c, upstream, request))
		require.Equal(t, http.StatusOK, rec.Code)
		data, ok := strings.CutPrefix(rec.Body.String(), ": ping\n\ndata: ")
		require.True(t, ok, rec.Body.String())
		require.True(t, gjson.Valid(data), data)
		require.Equal(t, "invalid_request_error", gjson.Get(data, "error.type").String())
		require.Contains(t, gjson.Get(data, "error.message").String(), "thinking.type.enabled")
	})

	t.Run("upstream-side status stays server_error", func(t *testing.T) {
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusGone,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"gone","message":"endpoint moved"}}`)),
		}}
		c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
		require.Error(t, chatAnthropicWireForwards()["Anthropic gateway"](c, upstream, body))
		require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
		assert.Equal(t, "server_error", gjson.GetBytes(rec.Body.Bytes(), "error.type").String(), rec.Body.String())
	})
}

func TestChatAnthropicStopSequenceFinish(t *testing.T) {
	fixture, err := os.ReadFile("testdata/anthropic_empty_max_tokens/sonnet55_hi.sse")
	require.NoError(t, err)
	sse := strings.Replace(string(fixture), `"stop_reason":"max_tokens","stop_sequence":null`, `"stop_reason":"stop_sequence","stop_sequence":"5"`, 1)
	for name, forward := range chatAnthropicWireForwards() {
		for _, stream := range []bool{false, true} {
			for _, first := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stream=%t/first=%t", name, stream, first), func(t *testing.T) {
					events := sse
					if first {
						events = strings.Replace(events, `"output_tokens":1,"output_tokens_details"`, `"output_tokens":0,"output_tokens_details"`, 1)
					} else {
						events = strings.Replace(events, "event: content_block_stop", "event: content_block_delta\ndata: "+`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"1 2 3 4 "}}`+"\n\nevent: content_block_stop", 1)
					}
					upstream := chatMetaStreamUpstream()
					upstream.resp.Body = io.NopCloser(strings.NewReader(events))
					body := []byte(fmt.Sprintf(`{"model":"claude-sonnet-5-5","max_tokens":200,"stop":["5"],"stream":%t,"messages":[{"role":"user","content":"Count from 1 to 10 separated by spaces, nothing else."}]}`, stream))
					c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
					err := forward(c, upstream, body)
					out := rec.Body.String()
					require.Equal(t, `["5"]`, gjson.GetBytes(upstream.lastBody, "stop_sequences").Raw)
					require.NoError(t, err, "status=%d, done=%v", rec.Code, strings.Contains(out, "[DONE]"))
					require.Equal(t, http.StatusOK, rec.Code)
					if first {
						require.Contains(t, out, `"completion_tokens":0`, "final zero overrides the initial estimate")
					}
					if stream {
						require.Contains(t, out, `"finish_reason":"stop"`)
						require.True(t, strings.HasSuffix(out, "data: [DONE]\n\n"))
						if !first {
							require.Contains(t, out, `"content":"1 2 3 4 "`)
						}
					} else {
						require.Equal(t, "stop", gjson.Get(out, "choices.0.finish_reason").String())
						if first {
							require.Equal(t, "null", gjson.Get(out, "choices.0.message.content").Raw)
						} else {
							require.Equal(t, "1 2 3 4 ", gjson.Get(out, "choices.0.message.content").String())
						}
					}
				})
			}
		}
	}
}

func TestChatAnthropicInvalidEmptyStop(t *testing.T) {
	fixture, err := os.ReadFile("testdata/anthropic_empty_max_tokens/sonnet55_hi.sse")
	require.NoError(t, err)
	sse := strings.Replace(string(fixture), `"stop_reason":"max_tokens","stop_sequence":null`, `"stop_reason":"stop_sequence","stop_sequence":"5"`, 1)
	for _, tc := range []struct{ name, stop, events string }{
		{"no stop requested", "null", sse},
		{"different stop", `["55"]`, sse},
		{"missing match", `"5"`, strings.Replace(sse, `"stop_sequence":"5"`, `"stop_sequence":null`, 1)},
		{"empty end turn", `["5"]`, strings.Replace(string(fixture), `"stop_reason":"max_tokens"`, `"stop_reason":"end_turn"`, 1)},
		{"truncated stream", `["5"]`, strings.Split(sse, "event: message_stop")[0]},
		{"missing final usage", `["5"]`, strings.Replace(sse, `,"output_tokens":1,"output_tokens_details"`, `,"output_tokens_details"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`{"model":"claude-sonnet-5-5","stop":%s,"messages":[{"role":"user","content":"hi"}]}`, tc.stop))
			upstream := chatMetaStreamUpstream()
			upstream.resp.Body = io.NopCloser(strings.NewReader(tc.events))
			c, rec := newAntigravityCompatContext(http.MethodPost, "/v1/chat/completions", body)
			err := chatAnthropicWireForwards()["Anthropic gateway"](c, upstream, body)
			require.Error(t, err)
			require.Equal(t, http.StatusBadGateway, rec.Code)
		})
	}
}

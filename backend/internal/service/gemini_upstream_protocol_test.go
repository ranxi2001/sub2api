//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func geminiBridgeAccount(protocol string) *Account {
	return &Account{ID: 417, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 7,
		Credentials: map[string]any{"api_key": "fixture-key", "base_url": "https://supplier.example/tenant", "api_protocol": protocol, "model_mapping": map[string]any{"gemini-public": "gemini-upstream"}},
		// A stale probe must never override the explicit protocol.
		Extra: map[string]any{"openai_responses_supported": false}}
}

type geminiBridgeUpstream struct {
	httpUpstreamRecorder
	accountID   int64
	concurrency int
}

func (u *geminiBridgeUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	u.accountID, u.concurrency = id, concurrency
	body, _ := io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewReader(body))
	stream := gjson.GetBytes(body, "stream").Bool()
	response, contentType := "", "application/json"
	switch {
	case strings.HasSuffix(req.URL.Path, "/chat/completions"):
		response = `{"id":"fixture","model":"gemini-upstream","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":2,"total_tokens":22,"prompt_tokens_details":{"cached_tokens":4}}}`
		if stream {
			contentType = "text/event-stream"
			response = "data: " + `{"id":"fixture","model":"gemini-upstream","choices":[{"index":0,"delta":{"content":"OK"},"finish_reason":null}]}` + "\n\ndata: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":2,"total_tokens":22,"prompt_tokens_details":{"cached_tokens":4}}}` + "\n\ndata: [DONE]\n\n"
		}
	case strings.HasSuffix(req.URL.Path, "/responses"):
		complete := `{"id":"resp_fixture","object":"response","status":"completed","model":"gemini-upstream","output":[{"type":"message","id":"msg_fixture","role":"assistant","content":[{"type":"output_text","text":"OK"}]}],"usage":{"input_tokens":20,"output_tokens":2,"total_tokens":22,"input_tokens_details":{"cached_tokens":4}}}`
		response = complete
		if stream {
			contentType = "text/event-stream"
			response = "data: " + `{"type":"response.created","response":{"id":"resp_fixture","object":"response","status":"in_progress","model":"gemini-upstream","output":[]}}` + "\n\ndata: " + `{"type":"response.output_text.delta","item_id":"msg_fixture","output_index":0,"content_index":0,"delta":"OK"}` + "\n\ndata: {\"type\":\"response.completed\",\"response\":" + complete + "}\n\n"
		}
	case strings.HasSuffix(req.URL.Path, "/messages"):
		response = `{"id":"msg_fixture","type":"message","role":"assistant","model":"gemini-upstream","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":16,"cache_read_input_tokens":4,"output_tokens":2}}`
		if stream {
			contentType = "text/event-stream"
			response = "event: message_start\ndata: " + `{"type":"message_start","message":{"id":"msg_fixture","type":"message","role":"assistant","model":"gemini-upstream","content":[],"usage":{"input_tokens":16,"cache_read_input_tokens":4,"output_tokens":0}}}` + "\n\nevent: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\nevent: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"OK"}}` + "\n\nevent: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}` + "\n\nevent: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}` + "\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
		}
	default:
		response = `{"candidates":[{"content":{"role":"model","parts":[{"text":"OK"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":2,"totalTokenCount":22,"cachedContentTokenCount":4}}`
	}
	u.resp = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(response))}
	return u.httpUpstreamRecorder.Do(req, proxy, id, concurrency)
}
func (u *geminiBridgeUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func TestGeminiUpstreamProtocolForwardMatrix(t *testing.T) {
	for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		for _, inbound := range []string{APIProtocolGemini, APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stream=%t", protocol, inbound, stream), func(t *testing.T) {
					upstream := &geminiBridgeUpstream{}
					cfg := rawChatCompletionsTestConfig()
					svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, cfg)
					svc.upstreamBridge = &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
					account := geminiBridgeAccount(protocol)
					path, body := "/v1/chat/completions", fmt.Sprintf(`{"model":"gemini-public","messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
					switch inbound {
					case APIProtocolGemini:
						path = "/v1beta/models/gemini-public:generateContent"
						body = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
					case APIProtocolResponses:
						path = "/v1/responses"
						body = fmt.Sprintf(`{"model":"gemini-public","input":"hello","stream":%t}`, stream)
					case APIProtocolAnthropic:
						path = "/v1/messages"
						body = fmt.Sprintf(`{"model":"gemini-public","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
					}
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
					originalWriter := c.Writer
					var result *ForwardResult
					var err error
					switch inbound {
					case APIProtocolGemini:
						action := "generateContent"
						if stream {
							action = "streamGenerateContent"
						}
						result, err = svc.ForwardNative(context.Background(), c, account, "gemini-public", action, stream, []byte(body))
					case APIProtocolChatCompletions:
						result, err = svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(body))
					case APIProtocolResponses:
						result, err = svc.ForwardAsResponses(context.Background(), c, account, []byte(body))
					case APIProtocolAnthropic:
						result, err = svc.Forward(context.Background(), c, account, []byte(body))
					}
					require.NoError(t, err, rec.Body.String())
					require.NotNil(t, result)
					require.Len(t, upstream.requests, 1)
					expected := map[string]string{APIProtocolChatCompletions: "/tenant/v1/chat/completions", APIProtocolResponses: "/tenant/v1/responses", APIProtocolAnthropic: "/tenant/v1/messages"}[protocol]
					require.Equal(t, expected, upstream.lastReq.URL.Path)
					require.Equal(t, "gemini-upstream", gjson.GetBytes(upstream.lastBody, "model").String())
					require.Equal(t, int64(417), upstream.accountID)
					require.Equal(t, 7, upstream.concurrency)
					require.Equal(t, PlatformGemini, account.Platform)
					require.Same(t, originalWriter, c.Writer)
					require.Equal(t, 16, result.Usage.InputTokens)
					require.Equal(t, 2, result.Usage.OutputTokens)
					require.Equal(t, 4, result.Usage.CacheReadInputTokens)
					require.Contains(t, rec.Body.String(), "OK")
					if protocol == APIProtocolAnthropic {
						require.Equal(t, "fixture-key", upstream.lastReq.Header.Get("x-api-key"))
					} else {
						require.Equal(t, "Bearer fixture-key", upstream.lastReq.Header.Get("Authorization"))
					}
					if inbound == APIProtocolGemini {
						require.Contains(t, rec.Body.String(), "candidates")
						require.NotContains(t, rec.Body.String(), "chat.completion")
					}
				})
			}
		}
	}
}

func TestGeminiUpstreamAdaptiveAddressesAndLegacy(t *testing.T) {
	legacy := geminiBridgeAccount("")
	require.False(t, legacy.UsesGeminiUpstreamBridge())
	require.Equal(t, APIProtocolGemini, legacy.GetAPIProtocol())
	account := geminiBridgeAccount(APIProtocolAdaptive)
	account.Credentials["api_base_urls"] = map[string]any{APIProtocolResponses: "https://responses.example/tenant", APIProtocolAnthropic: "https://messages.example/tenant"}
	require.NoError(t, ValidateGeminiUpstreamProtocol(account.Platform, account.Type, account.Credentials))
	require.Equal(t, APIProtocolResponses, resolveUpstreamProtocol(account, APIProtocolChatCompletions, "", nil))
	require.Equal(t, APIProtocolAnthropic, resolveUpstreamProtocol(account, APIProtocolAnthropic, "", nil))
	require.False(t, account.providerSupportsProtocol(APIProtocolChatCompletions))
	require.Equal(t, "https://responses.example/tenant", account.GetCNProtocolBaseURL(APIProtocolResponses))
	for _, protocol := range []string{APIProtocolGemini, APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		account.Credentials["api_base_urls"] = map[string]any{protocol: "https://only.example"}
		require.Equal(t, protocol, account.resolveGeminiUpstreamProtocol(APIProtocolGemini))
		require.Equal(t, protocol, account.resolveGeminiUpstreamProtocol(APIProtocolResponses))
	}
	for _, kind := range []string{AccountTypeOAuth, AccountTypeServiceAccount} {
		account.Type = kind
		require.False(t, account.UsesGeminiUpstreamBridge())
		require.Error(t, ValidateGeminiUpstreamProtocol(account.Platform, account.Type, account.Credentials))
	}
}

func TestGeminiUpstreamRejectsUnsupportedBeforeSending(t *testing.T) {
	for _, extra := range []string{`,"cachedContent":"cachedContents/x"`, `,"tools":[{"googleSearch":{}}]`, `,"generationConfig":{"responseModalities":["IMAGE"]}`} {
		upstream := &httpUpstreamRecorder{err: errors.New("must not send")}
		svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, rawChatCompletionsTestConfig())
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1beta/models/gemini-public:generateContent", nil)
		_, err := svc.ForwardNative(context.Background(), c, geminiBridgeAccount(APIProtocolChatCompletions), "gemini-public", "generateContent", false, []byte(`{"contents":[{"parts":[{"text":"hello"}]}]`+extra+`}`))
		require.Error(t, err)
		require.Empty(t, upstream.requests)
		require.Equal(t, 400, c.Writer.Status())
	}
	for _, raw := range []any{"wrong", 17, map[string]any{}} {
		a := geminiBridgeAccount(APIProtocolGemini)
		a.Credentials["api_protocol"] = raw
		require.Error(t, ValidateGeminiUpstreamProtocol(a.Platform, a.Type, a.Credentials))
	}
	a := geminiBridgeAccount(APIProtocolChatCompletions)
	delete(a.Credentials, "base_url")
	require.Error(t, ValidateGeminiUpstreamProtocol(a.Platform, a.Type, a.Credentials))
	a = geminiBridgeAccount(APIProtocolChatCompletions)
	a.Credentials[GeminiExplicitCacheUpstreamCredentialKey] = true
	require.False(t, IsGeminiExplicitCacheAccount(a))
}

func TestGeminiUpstreamCompatibleDropsSafetySettings(t *testing.T) {
	for _, key := range []string{"safetySettings", "safety_settings"} {
		t.Run(key, func(t *testing.T) {
			upstream := &geminiBridgeUpstream{}
			cfg := rawChatCompletionsTestConfig()
			svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, cfg)
			svc.upstreamBridge = &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-public:generateContent", nil)
			body := []byte(`{"contents":[{"parts":[{"text":"hello"}]}],"` + key + `":[{"category":"x"}]}`)

			_, err := svc.ForwardNative(context.Background(), c, geminiBridgeAccount(APIProtocolChatCompletions), "gemini-public", "generateContent", false, body)

			require.NoError(t, err)
			require.Len(t, upstream.requests, 1)
			require.False(t, gjson.GetBytes(upstream.lastBody, key).Exists())
		})
	}
	t.Run("native Gemini preserves safety settings", func(t *testing.T) {
		upstream := &geminiBridgeUpstream{}
		cfg := rawChatCompletionsTestConfig()
		svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, cfg)
		svc.upstreamBridge = &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-public:generateContent", nil)
		body := []byte(`{"contents":[{"parts":[{"text":"hello"}]}],"safetySettings":[{"category":"x"}]}`)

		_, err := svc.ForwardNative(context.Background(), c, geminiBridgeAccount(APIProtocolGemini), "gemini-public", "generateContent", false, body)

		require.NoError(t, err)
		require.Len(t, upstream.requests, 1)
		require.True(t, gjson.GetBytes(upstream.lastBody, "safetySettings").Exists())
	})
}

func TestGeminiUpstreamModelsUseConfiguredProtocol(t *testing.T) {
	s := &AccountTestService{cfg: rawChatCompletionsTestConfig()}
	for _, protocol := range []string{APIProtocolGemini, APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		a := geminiBridgeAccount(APIProtocolAdaptive)
		a.Credentials["api_base_urls"] = map[string]any{protocol: "https://catalog.example/tenant"}
		req, err := s.buildUpstreamModelsRequest(context.Background(), a)
		require.NoError(t, err)
		require.Equal(t, "catalog.example", req.URL.Host)
		if protocol == APIProtocolGemini {
			require.Contains(t, req.URL.Path, "/v1beta/models")
		} else {
			require.Equal(t, "/tenant/v1/models", req.URL.Path)
		}
		require.Equal(t, APIProtocolAdaptive, a.GeminiUpstreamProtocol())
	}
}

func TestGeminiUpstreamAdaptiveOnlyEndpoint(t *testing.T) {
	for _, protocol := range []string{APIProtocolGemini, APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		t.Run(protocol, func(t *testing.T) {
			upstream := &geminiBridgeUpstream{}
			cfg := rawChatCompletionsTestConfig()
			svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, cfg)
			svc.upstreamBridge = &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			account := geminiBridgeAccount(APIProtocolAdaptive)
			account.Credentials["api_base_urls"] = map[string]any{protocol: "https://selected.example/prefix"}
			// A stale legacy base must not win over the only enabled protocol URL.
			account.Credentials["base_url"] = "https://stale.example"
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1beta/models/gemini-public:generateContent", nil)
			result, err := svc.ForwardNative(context.Background(), c, account, "gemini-public", "generateContent", false, []byte(`{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`))
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, upstream.requests, 1)
			require.Equal(t, "selected.example", upstream.lastReq.URL.Host)
			require.Equal(t, APIProtocolAdaptive, account.GeminiUpstreamProtocol())
			require.Equal(t, PlatformGemini, account.Platform)
			require.Equal(t, 16, result.Usage.InputTokens)
			require.Equal(t, 4, result.Usage.CacheReadInputTokens)
		})
	}
}

func TestGeminiUpstreamResponseWriterInvalidSuccess(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	writer := NewGeminiChatResponseWriter(c.Writer, "gemini-fixture")
	writer.Header().Set("Content-Type", "application/json")
	_, err := writer.Write([]byte(`{"unexpected":"not a completion"}`))
	require.NoError(t, err)
	writer.Finish()
	require.Error(t, writer.Err())
	require.Equal(t, 502, rec.Code)
	require.Equal(t, "INTERNAL", gjson.Get(rec.Body.String(), "error.status").String())
}

func TestGeminiUpstreamResponsesContinuationCannotChangeOwner(t *testing.T) {
	upstream := &httpUpstreamRecorder{err: errors.New("must not send")}
	svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, rawChatCompletionsTestConfig())
	for _, owner := range []int64{416, 417} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
		_, err := svc.ForwardAsResponses(WithGeminiResponsesContinuation(context.Background(), owner), c, geminiBridgeAccount(APIProtocolResponses), []byte(`{"model":"gemini-public","previous_response_id":"resp_fixture","input":"continue"}`))
		require.Error(t, err)
		require.Empty(t, upstream.requests)
		require.Equal(t, 400, rec.Code)
		if owner == 416 {
			require.Equal(t, "previous_response_not_found", gjson.Get(rec.Body.String(), "error.code").String())
		} else {
			require.Equal(t, "unsupported_parameter", gjson.Get(rec.Body.String(), "error.code").String())
		}
	}
}

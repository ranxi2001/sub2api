//go:build unit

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
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIFollowInboundRouting(t *testing.T) {
	a := rawChatCompletionsTestAccount()
	a.Extra = map[string]any{"openai_responses_supported": false, "openai_responses_mode": "follow_inbound"}
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses))
	require.Equal(t, APIProtocolChatCompletions, resolveUpstreamProtocol(a, APIProtocolChatCompletions, "", nil))
	require.Equal(t, APIProtocolResponses, resolveUpstreamProtocol(a, APIProtocolResponses, "", nil))
	require.Equal(t, APIProtocolResponses, resolveUpstreamProtocol(a, APIProtocolAnthropic, "", nil))
	for _, protocol := range []string{APIProtocolResponses, APIProtocolChatCompletions} {
		scoped := modelProtocolFixture(1, protocol)
		scoped.Extra[openai_compat.ExtraKeyResponsesMode] = "follow_inbound"
		view := openAIAccountForModelProtocol(scoped, "public")
		for _, inbound := range []string{APIProtocolResponses, APIProtocolChatCompletions} {
			require.Equal(t, protocol, resolveUpstreamProtocol(view, inbound, "", nil))
		}
	}
	a.Extra["openai_responses_supported"] = true
	delete(a.Extra, "openai_responses_mode")
	require.Equal(t, APIProtocolResponses, resolveUpstreamProtocol(a, APIProtocolChatCompletions, "", nil))
	a.Extra["openai_responses_mode"] = "follow_inbound"
	a.Type = AccountTypeOAuth
	require.Equal(t, APIProtocolResponses, resolveUpstreamProtocol(a, APIProtocolChatCompletions, "", nil))
}

func TestOpenAIFollowInboundHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		for _, stream := range []bool{false, true} {
			for _, pass := range []bool{false, true} {
				for _, headers := range []bool{false, true} {
					name := fmt.Sprintf("%s/stream=%t/pass=%t/headers=%t", strings.TrimPrefix(path, "/v1/"), stream, pass, headers)
					t.Run(name, func(t *testing.T) { checkOpenAINativeHTTP(t, path, stream, pass, headers) })
				}
			}
		}
	}
}

func nativeHTTPFixture(chat, stream bool) (body, response, ct string) {
	body = fmt.Sprintf(`{"model":"gpt-6.2-sol","input":"hi","stream":%t}`, stream)
	response = `{"id":"resp_mock","object":"response","model":"gpt-6.2-sol","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"content_filters":[{"source_type":"prompt"}],"usage":{"input_tokens":9,"output_tokens":4,"total_tokens":13}}`
	if chat {
		body = fmt.Sprintf(`{"model":"gpt-6.2-sol","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object"}}}],"stream":%t}`, stream)
		response = `{"id":"chatcmpl_mock","object":"chat.completion","model":"gpt-6.2-sol","prompt_filter_results":[{"prompt_index":0}],"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop","content_filter_results":{}}],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}}`
	}
	ct = "application/json"
	if stream {
		ct = "text/event-stream"
		if chat {
			response = strings.Join([]string{
				"data: " + `{"prompt_filter_results":[{"prompt_index":0}],"choices":[]}`,
				"data: " + `{"id":"chatcmpl_mock","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"ok"},"content_filter_results":{}}]}`,
				"data: " + `{"id":"chatcmpl_mock","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}}`,
				"data: [DONE]", ""}, "\n\n")
		} else {
			response = "event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","delta":"ok"}` + "\n\nevent: response.completed\ndata: " + `{"type":"response.completed","response":` + response + "}\n\n"
		}
	}
	return body, response, ct
}

func checkOpenAINativeHTTP(t *testing.T, path string, stream, pass, headers bool) {
	t.Helper()
	chat := path == "/v1/chat/completions"
	body, response, ct := nativeHTTPFixture(chat, stream)
	cfg := rawChatCompletionsTestConfig()
	cfg.Security.ResponseHeaders = config.ResponseHeaderConfig{Enabled: true, AdditionalAllowed: []string{"X-Public"}, ForceRemove: []string{"X-MS-RAI-Invoked"}}
	h := http.Header{"Content-Type": {ct}, "X-Public": {"global"}, "X-Ms-Region": {"west"}, "Apim-Request-Id": {"mock"}, "X-Ms-Rai-Invoked": {"blocked"}, "X-Ms-Internal": {"private"}, "Set-Cookie": {"private"}}
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(response))}}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg), azureResponseHeaderFilter: compileOpenAIAzureResponseHeaderFilter(cfg)}
	a := rawChatCompletionsTestAccount()
	a.Extra = map[string]any{"openai_responses_mode": "follow_inbound", "openai_responses_supported": false, "openai_passthrough": pass}
	if headers {
		a.Extra["openai_azure_response_headers"] = true
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	var result *OpenAIForwardResult
	var err error
	if chat {
		result, err = svc.ForwardAsChatCompletions(context.Background(), c, a, []byte(body), "", "")
	} else {
		result, err = svc.Forward(context.Background(), c, a, []byte(body))
	}
	require.NoError(t, err)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, path, upstream.lastReq.URL.Path)
	require.Equal(t, path, GetActualOpenAIUpstreamEndpoint(c))
	require.Equal(t, stream, gjson.GetBytes(upstream.lastBody, "stream").Bool())
	require.Equal(t, 200, rec.Code)
	require.Equal(t, 9, result.Usage.InputTokens)
	require.Equal(t, 4, result.Usage.OutputTokens)
	if chat {
		require.Equal(t, "weather", gjson.GetBytes(upstream.lastBody, "tools.0.function.name").String())
		require.Contains(t, rec.Body.String(), `"prompt_filter_results"`)
		require.Contains(t, rec.Body.String(), `"content_filter_results"`)
		if stream {
			require.Contains(t, rec.Body.String(), "[DONE]")
		}
	} else {
		require.Contains(t, rec.Body.String(), `"content_filters"`)
	}
	got := rec.Header()
	require.Equal(t, "global", got.Get("X-Public"))
	if headers {
		require.Equal(t, "west", got.Get("X-Ms-Region"))
		require.Equal(t, "mock", got.Get("Apim-Request-Id"))
	} else {
		require.Empty(t, got.Get("X-Ms-Region"))
		require.Empty(t, got.Get("Apim-Request-Id"))
	}

	for _, key := range []string{"X-Ms-Rai-Invoked", "X-Ms-Internal", "Set-Cookie", "X-Ms-Served-Model"} {
		require.Empty(t, got.Get(key))
	}
}

func TestOpenAIFollowInboundPolicy(t *testing.T) {
	a := rawChatCompletionsTestAccount()
	a.Extra = map[string]any{openAIAzureResponseHeadersKey: true}
	cfg := rawChatCompletionsTestConfig()
	require.Nil(t, compileOpenAIAzureResponseHeaderFilter(cfg))
	cfg.Security.ResponseHeaders.Enabled = true
	svc := &OpenAIGatewayService{responseHeaderFilter: compileResponseHeaderFilter(cfg), azureResponseHeaderFilter: compileOpenAIAzureResponseHeaderFilter(cfg)}
	require.Same(t, svc.azureResponseHeaderFilter, svc.openAITextHeaderFilter(a))
	require.Equal(t, APIProtocolResponses, resolveUpstreamProtocol(a, APIProtocolChatCompletions, "", nil))
	require.Same(t, svc.responseHeaderFilter, svc.openAITextHeaderFilter(rawChatCompletionsTestAccount()))
	require.Empty(t, cfg.Security.ResponseHeaders.AdditionalAllowed)
	a.Extra["openai_responses_mode"] = "follow_inbound"
	require.NoError(t, validateOpenAINativeHTTPOptions(a.Platform, a.Type, a.Extra))
	in := &BulkUpdateAccountsInput{AccountIDs: []int64{a.ID}, Extra: a.Extra}
	settings, err := normalizeBulkOpenAISettings(in)
	require.NoError(t, err)
	require.True(t, settings.azureHeaders && settings.forcedResponsesMode)
	require.Equal(t, "follow_inbound", in.Extra["openai_responses_mode"])
	a.Type = AccountTypeOAuth
	require.Error(t, validateOpenAINativeHTTPOptions(a.Platform, a.Type, a.Extra))
	_, err = validateBulkOpenAISettingsTargets(in, settings, map[int64]*Account{a.ID: a})
	require.Error(t, err)
	require.Same(t, svc.responseHeaderFilter, svc.openAITextHeaderFilter(a))
	a.Type = AccountTypeAPIKey
	a.Extra[openAIAzureResponseHeadersKey] = "true"
	require.Error(t, validateOpenAINativeHTTPOptions(a.Platform, a.Type, a.Extra))
	require.Same(t, svc.responseHeaderFilter, svc.openAITextHeaderFilter(a))
}

func TestOpenAIFollowInboundNoStaleHeadersOnFailover(t *testing.T) {
	cfg := rawChatCompletionsTestConfig()
	cfg.Security.ResponseHeaders.Enabled = true
	svc := &OpenAIGatewayService{cfg: cfg, responseHeaderFilter: compileResponseHeaderFilter(cfg), azureResponseHeaderFilter: compileOpenAIAzureResponseHeaderFilter(cfg)}
	account := rawChatCompletionsTestAccount()
	account.Extra = map[string]any{openAIAzureResponseHeadersKey: true}
	c := adaptiveProtocolTestContext("/v1/responses", []byte(`{"model":"gpt-5-mini","stream":true,"input":"hi"}`))
	failed := "event: response.failed\n" + `data: {"type":"response.failed","error":{"code":"server_error","message":"upstream processing failed"}}` + "\n\n"
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}, "Apim-Request-Id": {"first"}, "X-Ms-Region": {"west"}}, Body: io.NopCloser(strings.NewReader(failed))}
	_, err := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "gpt-5-mini", "gpt-5-mini")
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.False(t, c.Writer.Written())
	require.Empty(t, c.Writer.Header().Get("Apim-Request-Id"))
	require.Empty(t, c.Writer.Header().Get("X-Ms-Region"))
}

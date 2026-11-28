//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Record the final HTTP body. A fixed terminal response stops each request at
// the transport boundary, independently of its streaming response protocol.
func captureExtensionRequest(t *testing.T, account *Account, ingress string, body []byte) []byte {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+ingress, bytes.NewReader(body))
	up := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusTeapot, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"error":{"message":"fixture complete"}}`)),
	}}
	cfg := structuredInputRetryTestConfig()
	ctx := context.Background()
	var err error
	switch account.Platform {
	case PlatformAnthropic:
		s := &GatewayService{cfg: cfg, httpUpstream: up}
		switch ingress {
		case "chat/completions":
			_, err = s.ForwardAsChatCompletions(ctx, c, account, body, nil)
		case "responses":
			_, err = s.ForwardAsResponses(ctx, c, account, body, nil)
		case "messages":
			parsed, parseErr := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
			require.NoError(t, parseErr)
			_, err = s.Forward(ctx, c, account, parsed)
		}
	case PlatformGemini:
		s := &GeminiMessagesCompatService{cfg: cfg, httpUpstream: up}
		switch ingress {
		case "messages":
			_, err = s.Forward(ctx, c, account, body)
		case "chat/completions":
			_, err = s.ForwardAsChatCompletions(ctx, c, account, body)
		case "responses":
			_, err = s.ForwardAsResponses(ctx, c, account, body)
		}
	case PlatformAntigravity:
		s := newAntigravityCompatService(cfg.Gateway, up)
		switch ingress {
		case "chat/completions":
			_, err = s.ForwardAsChatCompletions(ctx, c, account, body, nil)
		case "responses":
			_, err = s.ForwardAsResponses(ctx, c, account, body, nil)
		case "messages":
			_, err = s.Forward(ctx, c, account, body, false)
		}
	default:
		s := &OpenAIGatewayService{cfg: cfg, httpUpstream: up}
		if account.IsGrokOAuth() {
			s.grokTokenProvider = NewGrokTokenProvider(nil, nil)
		}
		switch ingress {
		case "chat/completions":
			_, err = s.ForwardAsChatCompletions(ctx, c, account, body, "", "")
		case "responses":
			_, err = s.Forward(ctx, c, account, body)
		case "messages":
			_, err = s.ForwardAsAnthropic(ctx, c, account, body, "", "")
		}
	}
	require.Len(t, up.bodies, 1, "upstream capture: %v", err)
	return up.lastBody
}

func TestDeepSeekRequestAtSelectedUpstream(t *testing.T) {
	const dsTools = `[{"type":"deepseek_read_url","name":"deepseek_read_url","option":{"future":7}},{"type":"deepseek_web_search","name":"deepseek_web_search"}]`
	const title = `{"enabled":true,"future":17}`
	const safety = `{"level":"high","policy":{"version":2}}`
	routes := []struct{ platform, auth, protocol string }{
		{PlatformDeepseek, AccountTypeAPIKey, APIProtocolResponses},
		{PlatformDeepseek, AccountTypeAPIKey, APIProtocolChatCompletions},
		{PlatformDeepseek, AccountTypeAPIKey, APIProtocolAnthropic},
		{PlatformDeepseek, AccountTypeAPIKey, APIProtocolAdaptive},
		{PlatformOpenAI, AccountTypeAPIKey, APIProtocolResponses},
		{PlatformOpenAI, AccountTypeAPIKey, APIProtocolChatCompletions},
		{PlatformOpenAI, AccountTypeOAuth, APIProtocolResponses},
		{PlatformGrok, AccountTypeAPIKey, APIProtocolResponses},
		{PlatformGrok, AccountTypeOAuth, APIProtocolResponses},
		{PlatformKimi, AccountTypeAPIKey, APIProtocolResponses},
		{PlatformKimi, AccountTypeAPIKey, APIProtocolChatCompletions},
		{PlatformZhipu, AccountTypeAPIKey, APIProtocolChatCompletions},
		{PlatformZhipu, AccountTypeAPIKey, APIProtocolAnthropic},
		{PlatformMiniMax, AccountTypeAPIKey, APIProtocolResponses},
		{PlatformOpenCodeGo, AccountTypeAPIKey, APIProtocolChatCompletions},
		{PlatformOpenCodeGo, AccountTypeAPIKey, APIProtocolResponses},
		{PlatformAnthropic, AccountTypeAPIKey, ""},
		{PlatformGemini, AccountTypeAPIKey, ""},
		{PlatformAntigravity, AccountTypeOAuth, ""},
	}
	for _, route := range routes {
		for _, ingress := range []string{"chat/completions", "responses", "messages"} {
			t.Run(strings.Join([]string{route.platform, route.auth, route.protocol, ingress}, "/"), func(t *testing.T) {
				account := structuredInputRetryTestAccount()
				account.Platform, account.Type = route.platform, route.auth
				account.Credentials["api_protocol"] = route.protocol
				account.Credentials["access_token"] = "fixture"
				account.Credentials["base_url"] = "https://relay.example"
				account.Extra["openai_responses_supported"] = route.protocol == APIProtocolResponses
				model := "test-model"
				if account.IsGrokOAuth() {
					account = healthyGrokOAuthGatewayTestAccount(101, "fixture")
					model = "grok"
				}
				if route.platform == PlatformAntigravity {
					account = newAntigravityCompatAccount(AccountTypeOAuth)
					model = "gemini-3.1-pro-high"
				}
				if route.platform == PlatformAnthropic {
					account.Extra["anthropic_passthrough"] = true
				}
				function := `{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string","title":"keep"}}}}}`
				base := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`
				switch ingress {
				case "responses":
					base = `{"model":"` + model + `","input":"hi"}`
					function = `{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string","title":"keep"}}}}`
				case "messages":
					function = `{"name":"lookup","input_schema":{"type":"object","properties":{"q":{"type":"string","title":"keep"}}}}`
				}
				clean, err := sjson.SetRaw(base, "tools", "["+function+"]")
				require.NoError(t, err)
				extended, err := sjson.SetRaw(clean, "tools", dsTools[:len(dsTools)-1]+","+function+"]")
				require.NoError(t, err)
				extended, err = sjson.SetRaw(extended, "title", title)
				require.NoError(t, err)
				extended, err = sjson.SetRaw(extended, "safety_check", safety)
				require.NoError(t, err)
				body := []byte(extended)
				out := captureExtensionRequest(t, account, ingress, body)
				require.Equal(t, extended, string(body), "another account may receive the same input")
				if route.platform == PlatformDeepseek {
					require.JSONEq(t, title, gjson.GetBytes(out, "title").Raw)
					require.JSONEq(t, safety, gjson.GetBytes(out, "safety_check").Raw)
					tools := gjson.GetBytes(out, "tools").Array()
					require.Len(t, tools, 3)
					require.JSONEq(t, gjson.Get(dsTools, "0").Raw, tools[0].Raw)
					require.JSONEq(t, gjson.Get(dsTools, "1").Raw, tools[1].Raw)
					return
				}
				require.False(t, gjson.GetBytes(out, "title").Exists())
				require.False(t, gjson.GetBytes(out, "safety_check").Exists())
				require.NotContains(t, string(out), "deepseek_")
				require.Contains(t, string(out), "lookup")
				baseline := captureExtensionRequest(t, account, ingress, []byte(clean))
				if route.platform == PlatformAntigravity {
					// The Antigravity envelope generates an independent request ID.
					out, _ = sjson.DeleteBytes(out, "requestId")
					baseline, _ = sjson.DeleteBytes(baseline, "requestId")
				}
				require.JSONEq(t, string(baseline), string(out))
			})
		}
	}
}

func TestDeepSeekHistoryForActualMessagesEndpoint(t *testing.T) {
	history := `"messages":[{"role":"assistant","content":[{"type":"server_tool_use","id":"r","name":"deepseek_read_url"},{"type":"web_search_tool_result","tool_use_id":"s"},{"type":"web_fetch_tool_result","tool_use_id":"r","kind":"read_link","signature":"opaque"},{"type":"text","text":"done"}]}]`
	for _, platform := range []string{PlatformDeepseek, PlatformKimi, PlatformMiniMax, PlatformZhipu, PlatformOpenAI, PlatformAnthropic} {
		for _, base := range []string{"https://api.deepseek.com/anthropic", "https://relay.example"} {
			account := &Account{Platform: platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_protocol": APIProtocolAnthropic, "base_url": base}}
			for _, decl := range []string{"", `"tools":[{"type":"deepseek_web_search"}],`} {
				body := []byte("{" + decl + history + "}")
				// OpenAI has no native Messages protocol. Anthropic API keys
				// can target a third-party model through their ordinary base URL.
				mappedModel := "model-alias"
				if platform == PlatformAnthropic {
					mappedModel = "glm-4.7"
				}
				out := FilterWebSearchHistoryBlocks(body, mappedModel, account)
				if ResolveThinkingProtocol(mappedModel) != ThinkingProtocolPassbackRequired || (platform != PlatformOpenAI && strings.Contains(base, "api.deepseek.com")) {
					require.Equal(t, body, out)
				} else {
					require.Equal(t, []string{"text"}, collectContentTypes(t, out))
				}
			}
		}
	}
}

func TestDeepSeekChatEndpointReceivesSignedHistory(t *testing.T) {
	body := []byte(`{"model":"deepseek-flash","input":[{"role":"user","content":"read"},{"type":"web_search_call","id":"r","status":"completed","kind":"read_link","action":{"type":"open_page","url":"https://example.com"},"signature":"opaque+/="},{"role":"assistant","content":"done"},{"role":"user","content":"quote it"}]}`)
	for _, platform := range []string{PlatformKimi, PlatformDeepseek} {
		account := structuredInputRetryTestAccount()
		account.Platform = platform
		account.Credentials["api_protocol"] = APIProtocolChatCompletions
		out := captureExtensionRequest(t, account, "responses", body)
		calls := gjson.GetBytes(out, "messages.1.server_tool_calls")
		if platform == PlatformDeepseek {
			require.Equal(t, "opaque+/=", calls.Get("0.calls.0.signature").String())
			require.Equal(t, "read_link", calls.Get("0.calls.0.action.type").String())
		} else {
			require.False(t, calls.Exists())
		}
	}
}

func TestDeepSeekRequestExtensionScopes(t *testing.T) {
	const input = `{
		"title":true,"safety_check":"high",
		"tools":[{"type":"function","name":"deepseek_read_url","parameters":{"title":"schema title"}},{"type":"deepseek_read_url"},{"Type":"deepseek_web_search"}],
		"input":[{"type":"additional_tools","tools":[{"type":"deepseek_web_search"},{"type":"namespace","tools":[{"type":"deepseek_read_url"},{"type":"function","name":"local"}]}]}]
	}`
	body := []byte(input)
	out := filterDeepSeekRequest(body, &Account{Platform: PlatformOpenAI})
	require.False(t, gjson.GetBytes(out, "title").Exists())
	require.False(t, gjson.GetBytes(out, "safety_check").Exists())
	require.JSONEq(t, `[{"type":"function","name":"deepseek_read_url","parameters":{"title":"schema title"}}]`, gjson.GetBytes(out, "tools").Raw)
	require.JSONEq(t, `[{"type":"namespace","tools":[{"type":"function","name":"local"}]}]`, gjson.GetBytes(out, "input.0.tools").Raw)
	otherAttempt := filterDeepSeekRequest(body, &Account{Platform: PlatformDeepseek})
	require.JSONEq(t, gjson.Get(input, "input").Raw, gjson.GetBytes(otherAttempt, "input").Raw)
	require.JSONEq(t, gjson.Get(input, "tools").Raw, gjson.GetBytes(otherAttempt, "tools").Raw)
	require.False(t, gjson.GetBytes(otherAttempt, "title").Exists())
	require.False(t, gjson.GetBytes(otherAttempt, "safety_check").Exists())
	require.Equal(t, input, string(body))

	onlyDeepSeek := []byte(`{"input":[{"type":"additional_tools","tools":[{"type":"deepseek_read_url"}]}]}`)
	out = filterDeepSeekRequest(onlyDeepSeek, &Account{Platform: PlatformOpenAI})
	require.Equal(t, "[]", gjson.GetBytes(out, "input.0.tools").Raw)
	_, _, err := adaptResponsesClientToolsForAnthropic(out)
	require.NoError(t, err)
}

func TestDeepSeekKimiSystemTools(t *testing.T) {
	const function = `{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}`
	const clean = `{"model":"test-model","messages":[
		{"role":"system","tools":[` + function + `]},
		{"role":"system","content":"instructions"},
		{"role":"user","content":"describe deepseek_web_search"}]}`
	const mixed = `{"model":"test-model","messages":[
		{"role":"system","tools":[{"type":"deepseek_web_search"}]},
		{"role":"system","tools":[{"type":"deepseek_read_url"},` + function + `]},
		{"role":"system","tools":[{"type":"deepseek_read_url"}],"content":"instructions"},
		{"role":"system","tools":[{"type":"deepseek_read_url"}],"content":null},
		{"role":"user","content":"describe deepseek_web_search"}]}`
	account := structuredInputRetryTestAccount()
	account.Platform = PlatformKimi
	require.JSONEq(t, clean, string(filterDeepSeekRequest([]byte(mixed), account)))
	require.Equal(t, clean, string(filterDeepSeekRequest([]byte(clean), account)))
	require.Equal(t, mixed, string(filterDeepSeekRequest([]byte(mixed), &Account{Platform: PlatformDeepseek})))
	for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		t.Run(protocol, func(t *testing.T) {
			account.Credentials["api_protocol"] = protocol
			out := captureExtensionRequest(t, account, "chat/completions", []byte(mixed))
			baseline := captureExtensionRequest(t, account, "chat/completions", []byte(clean))
			require.JSONEq(t, string(baseline), string(out))
			require.Contains(t, string(out), "lookup")
		})
	}
}

func TestDeepSeekWebSocketSessionTools(t *testing.T) {
	const mixed = `{"type":"session.update","session":{"model":"test","tools":[{"type":"deepseek_web_search"},{"type":"function","name":"lookup"}]}}`
	const only = `{"type":"session.update","session":{"tools":[{"type":"deepseek_read_url"}]}}`
	const ordinary = `{ "type":"session.update", "session":{"tools":[{ "type":"function", "name":"deepseek_read_url" }]} }`
	for _, tc := range []struct {
		frame, platform, tools string
		changed                bool
	}{
		{mixed, PlatformOpenAI, `[{"type":"function","name":"lookup"}]`, true},
		{only, PlatformOpenAI, "[]", true},
		{mixed, PlatformDeepseek, "", false},
		{ordinary, PlatformOpenAI, "", false},
	} {
		out, changed, err := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(nil, []byte(tc.frame), &Account{Platform: tc.platform}, false)
		require.NoError(t, err)
		require.Equal(t, tc.changed, changed)
		if changed {
			want, err := sjson.SetRaw(tc.frame, "session.tools", tc.tools)
			require.NoError(t, err)
			require.JSONEq(t, want, string(out))
		} else {
			require.Equal(t, tc.frame, string(out))
		}
	}
}

func TestClientDecodeErrorSkipsAccountSchedule(t *testing.T) {
	s := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig()}
	account := structuredInputRetryTestAccount()
	s.rateLimitService = newOpenAIAdvancedSchedulerRateLimitService("true")
	t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	require.NotNil(t, s.getOpenAIAccountScheduler(context.Background(), false))
	for _, ingress := range []string{"chat/completions", "responses", "messages"} {
		body := []byte(`{"model":"test-model","messages":true,"max_output_tokens":true,"title":"x"}`)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+ingress, bytes.NewReader(body))
		var err error
		switch ingress {
		case "chat/completions":
			_, err = s.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
		case "responses":
			account.Extra["openai_responses_supported"] = false
			_, err = s.Forward(context.Background(), c, account, body)
		case "messages":
			_, err = s.ForwardAsAnthropic(context.Background(), c, account, body, "", "")
		}
		require.ErrorIs(t, err, errInvalidGatewayRequest)
		var typeError *json.UnmarshalTypeError
		require.ErrorAs(t, err, &typeError)
		require.Equal(t, http.StatusBadRequest, c.Writer.Status())
		s.ReportOpenAIAccountScheduleResult(account, "", false, nil, err)
		require.Zero(t, s.openaiAccountStats.size())
	}
	upstreamErr := json.Unmarshal([]byte("true"), new(string))
	require.Error(t, upstreamErr)
	s.ReportOpenAIAccountScheduleResult(account, "", false, nil, upstreamErr)
	require.Equal(t, 1, s.openaiAccountStats.size())
}

func TestDeepSeekStrippedToolsDoNotTriggerSolChatFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{
		"model":"gpt-6.1-sol",
		"input":[
			{"Type":"additional_tools","Tools":[{"type":"deepseek_web_search","name":"deepseek_web_search"}]},
			{"role":"user","content":"hello"}
		],
		"tools":[{"type":"namespace","name":"ds_only","Tools":[{"type":"deepseek_read_url","name":"deepseek_read_url"}]}]
	}`)
	account := forceChatResponsesFallbackAccount()
	filtered := filterDeepSeekRequest(body, account)
	require.False(t, gjson.GetBytes(filtered, "tools").Exists(), "emptied namespace and tools array should be removed: %s", filtered)
	require.Equal(t, "[]", gjson.GetBytes(filtered, "input.0.Tools").Raw)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(filtered))
	up := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-6.1-sol","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)),
	}}
	svc := &OpenAIGatewayService{
		cfg:          rawChatCompletionsTestConfig(),
		accountRepo:  &accountRepoStub{},
		httpUpstream: up,
	}
	res, err := svc.forwardResponsesViaRawChatCompletions(context.Background(), c, account, filtered, time.Now())
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestPreservesDeepSeekWebToolHistoryForOfficialOpenAIHost(t *testing.T) {
	openAIDeepSeek := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "https://api.deepseek.com/v1"},
	}
	openAIRelay := &Account{
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "https://api.openai.com/v1"},
	}
	require.True(t, preservesDeepSeekWebToolHistory(openAIDeepSeek))
	require.True(t, preservesDeepSeekWebToolHistory(&Account{Platform: PlatformDeepseek}))
	require.False(t, preservesDeepSeekWebToolHistory(openAIRelay))
}

func TestWriteResponsesStreamErrorIncludesPublicModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx := context.WithValue(req.Context(), ctxkey.Model, "upstream-model")
	ctx = WithCompositeRouteDecision(ctx, CompositeRouteDecision{
		Matched:       true,
		PublicModel:   "public-alias",
		UpstreamModel: "upstream-model",
	})
	c.Request = req.WithContext(ctx)
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	_, _ = c.Writer.WriteString(": keepalive\n\n")
	c.Writer.Flush()

	writeResponsesError(c, http.StatusBadRequest, "invalid_request_error", "bad input")

	events := parseCompactBridgeSSE(t, strings.TrimPrefix(rec.Body.String(), ": keepalive\n\n"))
	require.Len(t, events, 1)
	require.Equal(t, "response.failed", events[0][0])
	require.Equal(t, "public-alias", gjson.Get(events[0][1], "response.model").String())
	require.Equal(t, "bad input", gjson.Get(events[0][1], "response.error.message").String())
}

func TestDeepSeekWebSocketEnvelopesAfterPayloadParse(t *testing.T) {
	up := newStagedPassthroughConn()
	svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), up)
	seen := make(chan string, 1)
	settled := make(chan struct{}, 2)
	server, _ := startPassthroughLifecycleServerWithHooks(t, t.Context(), svc, passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{BeforePayloadParse: func(_ int, raw []byte, _ string) error { seen <- string(raw); return nil },
			AfterTurn: func(int, *OpenAIForwardResult, error) { settled <- struct{}{} }}
	})
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer client.CloseNow()
	requirePassthroughUpstreamWrite(t, up, time.Second)
	up.Send(`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":1,"output_tokens":1}}}`)
	_, err := readPassthroughLifecycleFrame(t, client, time.Second)
	require.NoError(t, err)
	select {
	case <-settled:
	case <-time.After(time.Second):
		t.Fatal("first turn did not settle")
	}
	const session = `{"type":"session.update","session":{"title":{},"safety_check":{},"tools":[]}}`
	require.NoError(t, client.Write(t.Context(), coderws.MessageText, []byte(session)))
	frame := requirePassthroughUpstreamWrite(t, up, time.Second)
	require.Equal(t, "[]", gjson.GetBytes(frame, "session.tools").Raw)
	require.False(t, gjson.GetBytes(frame, "session.title").Exists())
	require.False(t, gjson.GetBytes(frame, "session.safety_check").Exists())
	const create = `{"type":"response.create","model":"gpt-5.1","response":{"title":{},"safety_check":{},"tools":[{"type":"deepseek_read_url"},{"type":"function","name":"keep"}],"input":[{"type":"additional_tools","tools":[{"type":"deepseek_web_search"}]}]}}`
	require.NoError(t, client.Write(t.Context(), coderws.MessageText, []byte(create)))
	frame = requirePassthroughUpstreamWrite(t, up, time.Second)
	require.Equal(t, create, <-seen)
	require.False(t, gjson.GetBytes(frame, "response.title").Exists())
	require.False(t, gjson.GetBytes(frame, "response.safety_check").Exists())
	require.JSONEq(t, `[{"type":"function","name":"keep"}]`, gjson.GetBytes(frame, "response.tools").Raw)
	require.Equal(t, "[]", gjson.GetBytes(frame, "response.input.0.tools").Raw)
	up.Send(`{"type":"response.completed","response":{"id":"resp_2"}}`)
}

func TestDeepseekFileIDOnFixedProtocolWire(t *testing.T) {
	bodies := map[string]string{
		APIProtocolAnthropic:       `{"model":"deepseek-chat","messages":[{"role":"user","content":[{"type":"text","text":"inspect"},{"type":"document","source":{"type":"file","file_id":"doc"}},{"type":"image","source":{"type":"file","file_id":"img"}}]}]}`,
		APIProtocolResponses:       `{"model":"deepseek-chat","input":[{"role":"user","content":[{"type":"input_text","text":"inspect"},{"type":"input_file","file_id":"doc"},{"type":"input_image","file_id":"img"}]}]}`,
		APIProtocolChatCompletions: `{"model":"deepseek-chat","messages":[{"role":"user","content":[{"type":"text","text":"inspect"},{"type":"file","file_id":"doc"},{"type":"file","file_id":"img"}]}]}`,
	}
	for target := range bodies {
		for ingress, in := range bodies {
			t.Run(ingress+"-to-"+target, func(t *testing.T) {
				acc := structuredInputRetryTestAccount()
				acc.Platform = PlatformDeepseek
				acc.Credentials["base_url"] = DefaultDeepseekBaseURL
				acc.Credentials["api_protocol"] = target
				acc.Extra["openai_responses_supported"] = target == APIProtocolResponses
				cache := &testDeepseekFileCache{}
				for _, id := range []string{"doc", "img"} {
					require.NoError(t, cache.SaveDeepseekFile(t.Context(), 7, DeepseekFile{ID: id, AccountID: acc.ID, Origin: DefaultDeepseekBaseURL}))
				}
				var calls int
				var sent []byte
				up := &deepseekToolsHTTPUpstream{handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					calls++
					var readErr error
					sent, readErr = io.ReadAll(req.Body)
					require.NoError(t, readErr)
					if target != APIProtocolAnthropic {
						w.WriteHeader(http.StatusTeapot)
						return
					}
					betas := strings.Split(getHeaderRaw(req.Header, "anthropic-beta"), ",")
					if !slices.Contains(betas, deepseekFilesBetaHeader) {
						http.Error(w, "missing files beta", http.StatusBadRequest)
						return
					}
					if ingress == APIProtocolAnthropic {
						require.ElementsMatch(t, []string{deepseekFilesBetaHeader, "beta-one", "beta-two"}, betas)
					} else {
						require.Equal(t, []string{deepseekFilesBetaHeader}, betas)
					}
					if gjson.GetBytes(sent, "stream").Bool() {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, miniAnthropicSSEStream())
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"type":"message","id":"msg_file","role":"assistant","model":"deepseek-chat","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
				})}
				svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up, cache: cache}
				ctx, body, err := svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, ingress, 7, []byte(in))
				require.NoError(t, err)
				c, rec := newDeepseekToolsTestContext("POST", "/v1/"+map[string]string{APIProtocolAnthropic: "messages", APIProtocolChatCompletions: "chat/completions", APIProtocolResponses: "responses"}[ingress], body)
				c.Request = c.Request.WithContext(ctx)
				if ingress == APIProtocolAnthropic {
					c.Request.Header.Add("anthropic-beta", "beta-one,"+deepseekFilesBetaHeader)
					c.Request.Header.Add("anthropic-beta", deepseekFilesBetaHeader+",beta-two")
				}
				switch ingress {
				case APIProtocolAnthropic:
					_, err = svc.ForwardAsAnthropic(ctx, c, acc, body, "", "")
				case APIProtocolResponses:
					_, err = svc.Forward(ctx, c, acc, body)
				case APIProtocolChatCompletions:
					_, err = svc.ForwardAsChatCompletions(ctx, c, acc, body, "", "")
				}
				require.Equal(t, 1, calls, "%v", err)
				if target == APIProtocolAnthropic {
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				}
				field := "messages.0.content"
				if target == APIProtocolResponses {
					field = "input.0.content"
				}
				parts := gjson.GetBytes(sent, field).Array()
				require.Len(t, parts, 3, "%s", sent)
				for i, id := range []string{"doc", "img"} {
					part := parts[i+1]
					switch target {
					case APIProtocolChatCompletions:
						require.JSONEq(t, `{"type":"file","file_id":"`+id+`"}`, part.Raw)
					case APIProtocolAnthropic:
						require.JSONEq(t, `{"type":"file","file_id":"`+id+`"}`, part.Get("source").Raw)
						typ := "document"
						if id == "img" && ingress != APIProtocolChatCompletions {
							typ = "image"
						}
						require.Equal(t, typ, part.Get("type").String())
					case APIProtocolResponses:
						require.Equal(t, id, part.Get("file_id").String())
						typ := "input_file"
						if id == "img" && ingress != APIProtocolChatCompletions {
							typ = "input_image"
						}
						require.Equal(t, typ, part.Get("type").String())
					}
				}
			})
		}
	}
}

func TestDeepseekLegacyResponsesToolOutputFileOwnership(t *testing.T) {
	const input = `{"model":"deepseek-chat","messages":[{"role":"assistant","tool_calls":[{"id":"call1","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call1","content":[{"type":"file","file":{"file_id":"owned"}}]}]}`
	cache := &testDeepseekFileCache{}
	require.NoError(t, cache.SaveDeepseekFile(t.Context(), 7, DeepseekFile{ID: "owned", AccountID: 12, Origin: DefaultDeepseekBaseURL}))
	svc := &OpenAIGatewayService{cache: cache}
	ctx, body, err := svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, APIProtocolResponses, 7, []byte(input))
	require.NoError(t, err)
	out := gjson.GetBytes(body, `input.#(type=="function_call_output").output`)
	require.JSONEq(t, `[{"type":"input_file","file_id":"owned"}]`, out.Raw)
	require.Equal(t, int64(12), ctx.Value(deepseekReferencesKey{}).(deepseekReferences).binding.accountID)
	_, _, err = svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, APIProtocolResponses, 99, []byte(input))
	require.ErrorContains(t, err, "Referenced file not found")
}

// Exercise both HTTP writes, including the independent frozen-source check on turn two.
func runDeepseekWSBridgeRecovery(t *testing.T, account *Account, turnTwo []byte) ([]byte, []byte) {
	t.Helper()
	up := &httpUpstreamRecorder{}
	for i := 0; i < 2; i++ {
		up.responses = append(up.responses, &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + `{"type":"response.completed","response":{"id":"resp_ok","model":"gpt-5","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n"))})
	}
	svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up,
		settingService: NewSettingService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}, nil)}
	c, _ := newDeepseekToolsTestContext("GET", "/v1/responses", nil)
	account.GroupIDs = []int64{9}
	c.Set("api_key", &APIKey{ID: 7, UserID: 8, GroupID: int64Ptr(9)})
	SetOpenAIWSRecoveryPrincipal(c, 8, 7)
	frame := []byte(`{"type":"response.create","model":"gpt-5","input":"one","tools":[{"type":"custom","name":"previous"}]}`)
	send := func(raw []byte, turn int) []byte {
		ctx := t.Context()
		if turn == 2 {
			var changed bool
			var err error
			ctx, raw, changed, err = svc.RebuildOpenAIWSUnsentTurn(ctx, c, raw, "fixture", "gpt-5")
			require.NoError(t, err)
			require.True(t, changed)
			manager := newOpenAIWSAgentRecovery(svc, ctx, c)
			defer manager.abort()
			ctx = context.WithValue(ctx, openAIWSAgentRecoveryKey{}, manager)
			ctx = context.WithValue(ctx, openAIWSAgentSourceKey{}, raw)
			// Historical Issue715 overlays compile this fixture with an older manager.
			preparer, ok := any(manager).(interface {
				prepareReadable(*Account, []byte) ([]byte, error)
			})
			require.True(t, ok)
			raw, err = preparer.prepareReadable(account, raw)
			require.NoError(t, err)
		}
		frame, _, err := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(svc.cfg, raw, account, isOpenAIResponsesLiteWebSocketPayload(raw))
		require.NoError(t, err)
		result, err := svc.proxyOpenAIWSHTTPBridgeTurn(ctx, c, account, "fixture", frame, len(frame), "gpt-5", "", "", "", "", turn, func([]byte) error { return nil })
		require.NoError(t, err)
		require.Equal(t, "resp_ok", result.RequestID)
		return frame
	}
	send(frame, 1)
	require.Contains(t, string(up.lastBody), "previous")
	normalized := send(turnTwo, 2)
	require.Len(t, up.requests, 2)
	require.NotContains(t, string(up.lastBody), "previous")
	return normalized, up.lastBody
}

func TestDeepseekWSHTTPBridgeReplacesPreviousTools(t *testing.T) {
	for _, tc := range []struct{ tools, parallel string }{
		{"tools", ""},
		{"response.tools", ""},
		{"tools", "parallel_tool_calls"},
		{"tools", "response.parallel_tool_calls"},
		{"response.tools", "parallel_tool_calls"},
		{"response.tools", "response.parallel_tool_calls"},
	} {
		t.Run(strings.TrimSuffix(tc.tools+"/"+tc.parallel, "/"), func(t *testing.T) {
			raw, err := sjson.SetRawBytes([]byte(`{"type":"response.create","model":"gpt-5","input":"two"}`), tc.tools, []byte(`[{"type":"deepseek_web_search"}]`))
			require.NoError(t, err)
			if tc.parallel != "" {
				raw, err = sjson.SetBytes(raw, tc.parallel, true)
				require.NoError(t, err)
			}
			frame, wire := runDeepseekWSBridgeRecovery(t, structuredInputRetryTestAccount(), raw)
			require.Equal(t, "[]", gjson.GetBytes(frame, tc.tools).Raw)
			require.Equal(t, "[]", gjson.GetBytes(wire, "tools").Raw)
			require.False(t, gjson.GetBytes(wire, "parallel_tool_calls").Exists())
			require.False(t, gjson.GetBytes(wire, "response.parallel_tool_calls").Exists())
		})
	}
}

func TestDeepseekWSHTTPBridgeParallelToolPolicy(t *testing.T) {
	for _, tc := range []struct{ name, fields, want string }{
		{"additional tools", `"input":[{"type":"additional_tools","tools":[{"type":"function","name":"other"}]}]`, "true"},
		{"responses Lite", `"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := []byte(`{"tools":[{"type":"deepseek_web_search"}],"parallel_tool_calls":true,` + tc.fields + `}`)
			projected, _, err := adaptResponsesClientToolsForFunctionUpstream(frame, "OpenAI WS HTTP bridge")
			require.NoError(t, err)
			require.Equal(t, "[]", gjson.GetBytes(projected, "tools").Raw)
			require.Equal(t, tc.want, gjson.GetBytes(projected, "parallel_tool_calls").Raw)
		})
	}
}

func TestDeepseekWSRecoveryToolDeclarations(t *testing.T) {
	const deepseek = `[{"type":"deepseek_web_search"}]`
	const custom = `[{"type":"custom","name":"current"}]`
	const additional = `, "input":[{"role":"user","content":"two"},{"type":"additional_tools","tools":` + deepseek + `}]`
	const lite = `, "client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`
	for _, tc := range []struct {
		name, fields, wantParallel  string
		oauth, wantCustom, implicit bool
	}{
		{name: "API key additional tools", fields: `"tools":` + deepseek + `,"parallel_tool_calls":true` + additional},
		{name: "OAuth root", oauth: true, fields: `"tools":` + deepseek},
		{name: "OAuth wrapped", oauth: true, fields: `"response":{"tools":` + deepseek + `}`},
		{name: "OAuth additional tools", oauth: true, fields: `"response":{"tools":` + deepseek + `}` + additional},
		{name: "implicit OAuth create", oauth: true, implicit: true, fields: `"tools":` + deepseek + additional},
		{name: "OAuth Lite wrapped parallel", oauth: true, fields: `"response":{"tools":` + deepseek + `,"parallel_tool_calls":true}` + lite, wantParallel: "false"},
		{name: "wrapped custom serial", fields: `"response":{"tools":` + custom + `},"parallel_tool_calls":false`, wantParallel: "false", wantCustom: true},
		{name: "wrapped parallel", fields: `"response":{"tools":` + custom + `,"parallel_tool_calls":true}`, wantParallel: "true", wantCustom: true},
		{name: "root parallel wins", fields: `"parallel_tool_calls":false,"response":{"tools":` + custom + `,"parallel_tool_calls":true}`, wantParallel: "false", wantCustom: true},
		{name: "root empty tools win", fields: `"tools":[],"parallel_tool_calls":false,"response":{"tools":` + custom + `,"parallel_tool_calls":true}`},
		{name: "Lite wrapped parallel", fields: `"response":{"tools":` + custom + `,"parallel_tool_calls":true}` + lite, wantParallel: "false", wantCustom: true},
		{name: "Lite root serial", fields: `"parallel_tool_calls":false,"response":{"tools":` + custom + `,"parallel_tool_calls":true}` + lite, wantParallel: "false", wantCustom: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := structuredInputRetryTestAccount()
			if tc.oauth {
				account = newOpenAIOAuthNamespaceTestAccount()
			}
			raw := []byte(`{"type":"response.create","model":"gpt-5","title":{},"safety_check":{},` + tc.fields + `}`)
			if tc.implicit {
				var err error
				raw, err = sjson.DeleteBytes(raw, "type")
				require.NoError(t, err)
			}
			if !gjson.GetBytes(raw, "input").Exists() {
				var err error
				raw, err = sjson.SetBytes(raw, "input", "two")
				require.NoError(t, err)
			}
			_, wire := runDeepseekWSBridgeRecovery(t, account, raw)
			for _, field := range []string{"title", "safety_check", "response.tools", "response.parallel_tool_calls"} {
				require.False(t, gjson.GetBytes(wire, field).Exists(), "%s: %s", field, wire)
			}
			require.Equal(t, tc.wantParallel, gjson.GetBytes(wire, "parallel_tool_calls").Raw)
			if tc.wantCustom {
				require.Equal(t, "current", gjson.GetBytes(wire, "tools.0.name").String())
				require.Equal(t, "function", gjson.GetBytes(wire, "tools.0.type").String())
			} else {
				require.Equal(t, "[]", gjson.GetBytes(wire, "tools").Raw)
			}
			if gjson.GetBytes(raw, "input").IsArray() {
				require.Equal(t, "[]", gjson.GetBytes(wire, `input.#(type=="additional_tools").tools`).Raw)
			}
		})
	}
}

func TestDeepseekOAuthHTTPRecoveryToolDeclarations(t *testing.T) {
	for _, tampered := range []bool{false, true} {
		t.Run(fmt.Sprintf("tampered=%t", tampered), func(t *testing.T) {
			const source = `{"model":"gpt-5","previous_response_id":"resp_old","input":[{"role":"user","content":"continue"},{"type":"additional_tools","tools":[{"type":"deepseek_web_search"}]}],"tools":[{"type":"deepseek_web_search"}]}`
			c, _ := newTurnStateTestContext(t, 7, "fixture")
			const terminal = `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`
			up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader("data: " + terminal + "\n\n"))}}
			svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up,
				settingService: NewSettingService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}, nil)}
			ctx := svc.WithOpenAIAgentMessageRecovery(t.Context(), c, []byte(source), "fixture", "gpt-5")
			ctx, raw, changed, err := svc.TryRebuildOpenAI409History(ctx, c, []byte(source), "fixture", "gpt-5", openAIAgentRecoveryError("owner_unavailable"))
			require.NoError(t, err)
			require.True(t, changed)
			if tampered {
				raw, err = sjson.SetBytes(raw, "tools.0.type", "deepseek_read_url")
				require.NoError(t, err)
			}
			_, err = svc.Forward(ctx, c, newOpenAIOAuthNamespaceTestAccount(), raw)
			if tampered {
				require.Error(t, err)
				require.Empty(t, up.requests)
				return
			}
			require.NoError(t, err)
			require.Len(t, up.requests, 1)
			require.False(t, gjson.GetBytes(up.lastBody, "tools").Exists(), "%s", up.lastBody)
			require.Equal(t, "[]", gjson.GetBytes(up.lastBody, `input.#(type=="additional_tools").tools`).Raw)
		})
	}
}

func TestDeepseekWSRecoveryDiscoveryProjection(t *testing.T) {
	const function = `{"type":"function","name":"deepseek_web_search","parameters":{"type":"object","enum":[9007199254740993]}}`
	const catalog = `[{"type":"tool_search_call","call_id":"c","arguments":{"query":"fixture"}},{"type":"tool_search_output","call_id":"c","tools":[{"type":"deepseek_read_url"},` + function + `]}]`
	source := []byte(`{"type":"response.create","model":"gpt-5","input":` + catalog + `,"title":{},"safety_check":{},"response":{"title":{},"safety_check":{},"metadata":{"keep":true}}}`)
	c, _ := newDeepseekToolsTestContext(http.MethodGet, "/v1/responses", nil)
	for _, account := range []*Account{structuredInputRetryTestAccount(), newOpenAIOAuthNamespaceTestAccount()} {
		t.Run(account.Type, func(t *testing.T) {
			// Exercise the account projection after the verified catalog is frozen.
			// No root tools field is needed to declare tools in a discovery result.
			snapshot := &openAIAgentRecoveryRequest{omittedHistory: true,
				inputDigest: openAIAgentRecoveryInputDigest(source), replayControlsDigest: openAI409ControlsDigest(source)}
			ctx := context.WithValue(t.Context(), openAIAgentRecoveryContextKey{}, snapshot)
			prepared := source
			var err error
			if account.UsesOpenAICodexProtocol() {
				var body map[string]any
				require.NoError(t, decodeOpenAIJSONUseNumber(source, &body))
				require.NoError(t, prepareOpenAI409OAuthReplay(ctx, c, body))
				prepared, err = json.Marshal(body)
			} else {
				prepared, err = prepareOpenAI409APIKeyReplay(ctx, source, false)
			}
			require.NoError(t, err)
			second, _, err := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(nil, prepared, account, false)
			require.NoError(t, err)
			require.Equal(t, openAIAgentRecoveryInputDigest(second), openAIAgentRecoveryInputDigest(prepared))
			require.JSONEq(t, "["+function+"]", gjson.GetBytes(prepared, "input.1.tools").Raw)
			require.Equal(t, "9007199254740993", gjson.GetBytes(prepared, "input.1.tools.0.parameters.enum.0").Raw)
			require.JSONEq(t, `{"metadata":{"keep":true}}`, gjson.GetBytes(prepared, "response").Raw)
			require.False(t, gjson.GetBytes(prepared, "title").Exists())
			require.False(t, gjson.GetBytes(prepared, "safety_check").Exists())
		})
	}
}

func TestDeepseekResponsesChatSignedWebReplay(t *testing.T) {
	const calls = `[{"index":0,"reasoning_content":"lookup","calls":[{"index":0,"id":"web1","type":"deepseek_read_url","kind":"read_link","action":{"type":"read_link","url":"https://example.test/a","provider_options":{"revision":9007199254740993}},"status":"completed","page":{"url":"https://example.test/a","title":"A"},"signature":"signed+/="},{"index":1,"id":"web2","type":"deepseek_web_search","kind":"search","action":{"type":"search","queries":["author"]},"status":"completed","sources":[{"type":"url","url":"https://example.test/b"}]}]}]`
	for _, mode := range []string{"buffered", "stream", "terminal-only stream", "answer with terminal calls"} {
		t.Run(mode, func(t *testing.T) {
			stream := mode != "buffered"
			account := structuredInputRetryTestAccount()
			account.Platform = PlatformDeepseek
			account.Credentials["base_url"] = DefaultDeepseekBaseURL
			account.Credentials["api_protocol"] = APIProtocolChatCompletions
			account.Extra["openai_responses_supported"] = false
			answer := `{"id":"chat1","choices":[{"message":{"role":"assistant","reasoning_content":"ready","content":"answer","server_tool_calls":` + calls + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`
			headers := http.Header{"Content-Type": {"application/json"}}
			if stream {
				headers.Set("Content-Type", "text/event-stream")
				var frames []string
				choices := []string{`{"delta":{"reasoning_content":"lookup"}}`}
				if mode == "stream" {
					choices = append(choices, `{"delta":{},"server_tool_event":{"type":"step_reasoning_done","step":0}}`)
				}
				choices = append(choices, `{"delta":{"reasoning_content":"ready"}}`)
				if mode == "answer with terminal calls" {
					choices = append(choices, `{"delta":{"content":"answer","server_tool_calls":`+calls+`},"finish_reason":"stop"}`)
				} else {
					choices = append(choices, `{"delta":{"content":"answer"}}`, `{"delta":{"server_tool_calls":`+calls+`},"finish_reason":"stop"}`)
				}
				for _, choice := range choices {
					frames = append(frames, "data: "+`{"id":"chat1","choices":[`+choice+`]}`)
				}
				answer = strings.Join(append(frames, "data: [DONE]", ""), "\n\n")
			}
			up := &httpUpstreamRecorder{responses: []*http.Response{
				{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(answer))},
				{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"chat2","choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`))},
			}}
			reasoning := make(map[string]string)
			svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up, cache: &reasoningRecordingCache{sets: reasoning, getResp: reasoning}}
			send := func(body []byte) string {
				c, rec := newDeepseekToolsTestContext("POST", "/v1/responses", body)
				_, err := svc.Forward(t.Context(), c, account, body)
				require.NoError(t, err)
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Equal(t, "/v1/chat/completions", up.lastReq.URL.Path)
				return rec.Body.String()
			}
			out := send([]byte(fmt.Sprintf(`{"model":"deepseek-chat","tools":[{"type":"deepseek_read_url"},{"type":"deepseek_web_search"}],"input":"read","stream":%t}`, stream)))
			output := gjson.Get(out, "output")
			if stream {
				var added, done gjson.Result
				var webEvents []string
				addedIndex, doneIndex := -1, -1
				for _, line := range strings.Split(out, "\n") {
					data, ok := strings.CutPrefix(line, "data: ")
					if !ok {
						continue
					}
					event := gjson.Parse(data)
					switch event.Get("type").String() {
					case "response.completed":
						output = event.Get("response.output")
					case "response.output_item.added", "response.output_item.done":
						if event.Get("item.type").String() == "web_search_call" {
							webEvents = append(webEvents, event.Get("type").String()+"/"+event.Get("item.id").String())
						}
						if event.Get("item.id").String() == "web1" {
							if event.Get("type").String() == "response.output_item.added" {
								added = event.Get("item")
								addedIndex = int(event.Get("output_index").Int())
							} else {
								done = event.Get("item")
								doneIndex = int(event.Get("output_index").Int())
							}
						}
					}
				}
				require.Equal(t, []string{"response.output_item.added/web1", "response.output_item.added/web2", "response.output_item.done/web1", "response.output_item.done/web2"}, webEvents)
				require.Equal(t, "9007199254740993", added.Get("action.provider_options.revision").Raw)
				require.Equal(t, "open_page", added.Get("action.type").String())
				require.Equal(t, addedIndex, doneIndex)
				require.GreaterOrEqual(t, doneIndex, 0)
				require.JSONEq(t, output.Array()[doneIndex].Raw, done.Raw)
			}
			require.True(t, output.IsArray(), out)
			if mode == "answer with terminal calls" {
				require.Equal(t, "lookup", reasoning[output.Get("0.id").String()])
				require.Equal(t, "ready", reasoning[output.Get("3.id").String()])
			}
			item := output.Get(`#(id=="web1")`)
			require.Equal(t, "web_search_call", item.Get("type").String())
			require.Equal(t, "signed+/=", item.Get("signature").String())
			require.Equal(t, "read_link", item.Get("kind").String())
			require.Equal(t, "open_page", item.Get("action.type").String())
			require.Equal(t, "https://example.test/a", item.Get("action.url").String())
			require.Equal(t, "A", item.Get("page.title").String())
			require.Equal(t, "9007199254740993", item.Get("action.provider_options.revision").Raw)
			require.Equal(t, "author", output.Get(`#(id=="web2").action.queries.0`).String())
			turn2 := `{"model":"deepseek-chat","input":[{"role":"user","content":"read"},` + strings.TrimSuffix(strings.TrimPrefix(output.Raw, "["), "]") + `,{"role":"user","content":"quote it"}]}`
			send([]byte(turn2))
			assistant := gjson.GetBytes(up.lastBody, `messages.#(role=="assistant")`)
			require.Equal(t, "answer", assistant.Get("content").String())
			require.Equal(t, "ready", assistant.Get("reasoning_content").String())
			require.JSONEq(t, calls, assistant.Get("server_tool_calls").Raw)
		})
	}
}

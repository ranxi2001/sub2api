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

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// routeUpstream answers in the format of the requested path.
type routeUpstream struct{ geminiBridgeUpstream }

func (u *routeUpstream) Do(req *http.Request, proxy string, id int64, concurrency int) (*http.Response, error) {
	if !strings.Contains(req.URL.Path, ":streamGenerateContent") {
		return u.geminiBridgeUpstream.Do(req, proxy, id, concurrency)
	}
	event := `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"%s"}]}%s}],"usageMetadata":{"promptTokenCount":20,"candidatesTokenCount":2,"totalTokenCount":22,"cachedContentTokenCount":4}}` + "\r\n\r\n"
	u.resp = &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(
		fmt.Sprintf(event, "O", "") + fmt.Sprintf(event, "K", `,"finishReason":"STOP"`)))}
	return u.httpUpstreamRecorder.Do(req, proxy, id, concurrency)
}

func (u *routeUpstream) DoWithTLS(req *http.Request, proxy string, id int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, concurrency)
}

func routedAccount(platform string, routes ...UpstreamRoute) *Account {
	return &Account{ID: 9, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 3,
		Credentials: map[string]any{"api_key": "route-key", "base_url": "https://relay.example/v1", "model_mapping": map[string]any{"public": "upstream-model"}},
		Extra:       map[string]any{AccountExtraUpstreamRoutes: routes}}
}

func routeClientBody(format string, stream bool) (path, body string) {
	switch format {
	case APIProtocolGemini:
		return "/v1beta/models/public:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	case APIProtocolResponses:
		return "/v1/responses", fmt.Sprintf(`{"model":"public","input":"hello","stream":%t}`, stream)
	case APIProtocolAnthropic:
		return "/v1/messages", fmt.Sprintf(`{"model":"public","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
	}
	return "/v1/chat/completions", fmt.Sprintf(`{"model":"public","messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
}

// forwardRouted sends a client request through the gateway of the account's platform.
func forwardRouted(t *testing.T, upstream HTTPUpstream, account *Account, inbound string, stream bool, body string) (*httptest.ResponseRecorder, ClaudeUsage, error) {
	t.Helper()
	path, sample := routeClientBody(inbound, stream)
	if body == "" {
		body = sample
	}
	cfg := rawChatCompletionsTestConfig()
	openAI := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	ctx := WithClientAPIFormat(c.Request.Context(), inbound)
	c.Request = c.Request.WithContext(ctx)
	raw := []byte(body)

	switch account.Platform {
	case PlatformOpenAI:
		var result *OpenAIForwardResult
		var err error
		switch inbound {
		case APIProtocolChatCompletions:
			result, err = openAI.ForwardAsChatCompletions(ctx, c, account, raw, "", "")
		case APIProtocolResponses:
			result, err = openAI.Forward(ctx, c, account, raw)
		case APIProtocolAnthropic:
			result, err = openAI.ForwardAsAnthropic(ctx, c, account, raw, "", "")
		}
		if err != nil {
			return rec, ClaudeUsage{}, err
		}
		adapted := AdaptOpenAIForwardResult(result)
		adapted.Usage.InputTokens -= adapted.Usage.CacheReadInputTokens
		return rec, adapted.Usage, nil
	case PlatformAnthropic:
		svc := &GatewayService{cfg: cfg, httpUpstream: upstream, rateLimitService: &RateLimitService{}, upstreamBridge: openAI}
		var result *ForwardResult
		var err error
		switch inbound {
		case APIProtocolChatCompletions:
			result, err = svc.ForwardAsChatCompletions(ctx, c, account, raw, nil)
		case APIProtocolResponses:
			result, err = svc.ForwardAsResponses(ctx, c, account, raw, nil)
		case APIProtocolAnthropic:
			parsed, parseErr := ParseGatewayRequest(NewRequestBodyRef(raw), PlatformAnthropic)
			require.NoError(t, parseErr)
			result, err = svc.Forward(ctx, c, account, parsed)
		}
		if err != nil {
			return rec, ClaudeUsage{}, err
		}
		return rec, result.Usage, nil
	default:
		svc := NewGeminiMessagesCompatService(nil, nil, nil, nil, nil, nil, upstream, nil, cfg)
		svc.upstreamBridge = openAI
		var result *ForwardResult
		var err error
		switch inbound {
		case APIProtocolGemini:
			action := "generateContent"
			if stream {
				action = "streamGenerateContent"
			}
			result, err = svc.ForwardNative(ctx, c, account, "public", action, stream, raw)
		case APIProtocolChatCompletions:
			result, err = svc.ForwardAsChatCompletions(ctx, c, account, raw)
		case APIProtocolResponses:
			result, err = svc.ForwardAsResponses(ctx, c, account, raw)
		case APIProtocolAnthropic:
			result, err = svc.Forward(ctx, c, account, raw)
		}
		if err != nil {
			return rec, ClaudeUsage{}, err
		}
		return rec, result.Usage, nil
	}
}

func TestUpstreamRouteForwardMatrix(t *testing.T) {
	paths := map[string]string{
		APIProtocolChatCompletions: "/v1/chat/completions", APIProtocolResponses: "/v1/responses",
		APIProtocolAnthropic: "/v1/messages", APIProtocolGemini: "/v1beta/models/upstream-model:generateContent",
	}
	markers := map[string]string{
		APIProtocolChatCompletions: `"choices"`, APIProtocolResponses: `"output"`, APIProtocolAnthropic: `"type":"message`, APIProtocolGemini: `"candidates"`,
	}
	text := []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic, APIProtocolGemini}
	for _, platform := range []string{PlatformOpenAI, PlatformAnthropic, PlatformGemini} {
		for _, from := range text {
			if from == APIProtocolGemini && platform != PlatformGemini {
				continue // The handler converts these to Chat Completions first.
			}
			for _, to := range text {
				for _, stream := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s_to_%s/stream=%t", platform, from, to, stream), func(t *testing.T) {
						upstream := &routeUpstream{}
						account := routedAccount(platform, UpstreamRoute{From: []string{from}, To: to})
						rec, usage, err := forwardRouted(t, upstream, account, from, stream, "")
						require.NoError(t, err, rec.Body.String())
						require.Len(t, upstream.requests, 1)
						want := paths[to]
						if to == APIProtocolGemini && strings.Contains(upstream.lastReq.URL.Path, ":streamGenerateContent") {
							want = strings.Replace(want, ":generateContent", ":streamGenerateContent", 1)
						}
						require.Equal(t, "relay.example", upstream.lastReq.URL.Host)
						require.Equal(t, want, upstream.lastReq.URL.Path)
						switch to {
						case APIProtocolGemini:
							require.Equal(t, "route-key", upstream.lastReq.Header.Get("x-goog-api-key"))
							require.Empty(t, upstream.lastReq.Header.Get("Authorization"))
							require.Empty(t, upstream.lastReq.Header.Get("anthropic-version"))
							require.Equal(t, "hello", gjson.GetBytes(upstream.lastBody, "contents.0.parts.0.text").String(), string(upstream.lastBody))
						default:
							require.Equal(t, "upstream-model", gjson.GetBytes(upstream.lastBody, "model").String(), string(upstream.lastBody))
							require.Contains(t, string(upstream.lastBody), "hello")
						}
						require.Contains(t, rec.Body.String(), markers[from])
						require.Equal(t, 16, usage.InputTokens, rec.Body.String())
						require.Equal(t, 2, usage.OutputTokens)
						require.Equal(t, 4, usage.CacheReadInputTokens)
						if stream {
							require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
						} else {
							require.True(t, gjson.Valid(rec.Body.String()), rec.Body.String())
							require.Contains(t, rec.Body.String(), "OK")
						}
						require.Nil(t, account.upstreamRoute, "the shared account must stay unchanged")
						require.Equal(t, "https://relay.example/v1", account.Credentials["base_url"])
					})
				}
			}
		}
	}
}

func TestUpstreamRouteOrderAndFallback(t *testing.T) {
	account := routedAccount(PlatformOpenAI,
		UpstreamRoute{From: []string{APIProtocolAnthropic}, Models: []string{"claude-*"}, To: APIProtocolAnthropic},
		UpstreamRoute{From: []string{APIProtocolAnthropic, APIProtocolChatCompletions}, To: APIProtocolChatCompletions},
		UpstreamRoute{Models: []string{"*-image*"}, To: APIFormatSame},
	)
	target := func(from, model string, image bool) string {
		view := account.withUpstreamRoute(context.Background(), from, model, image)
		if view.upstreamRoute == nil {
			return ""
		}
		return view.upstreamRoute.To
	}
	require.Equal(t, APIProtocolAnthropic, target(APIProtocolAnthropic, "Claude-Sonnet-5", false))
	require.Equal(t, APIProtocolChatCompletions, target(APIProtocolAnthropic, "gpt-6", false))
	require.Equal(t, APIProtocolChatCompletions, target(APIProtocolChatCompletions, "claude-x", false))
	require.Empty(t, target(APIProtocolResponses, "gpt-6", false), "no rule: the account keeps its own behavior")
	require.Equal(t, APIFormatOpenAIImages, target(APIFormatOpenAIImages, "gpt-image-2", true))
	require.Equal(t, APIProtocolGemini, target(APIProtocolGemini, "gemini-3-pro-image", true))

	// Pictures skip rules that cannot carry them.
	account = routedAccount(PlatformGemini, UpstreamRoute{To: APIProtocolChatCompletions}, UpstreamRoute{To: APIFormatOpenAIImages})
	require.Equal(t, APIProtocolChatCompletions, target(APIProtocolGemini, "gemini-3-pro", false))
	require.Equal(t, APIFormatOpenAIImages, target(APIProtocolGemini, "gemini-3-pro-image", true))

	// The client's format wins over the protocol of the inner entry point.
	ctx := WithClientAPIFormat(context.Background(), APIProtocolGemini)
	view := routedAccount(PlatformOpenAI, UpstreamRoute{From: []string{APIProtocolGemini}, To: APIProtocolGemini}).withUpstreamRoute(ctx, APIProtocolChatCompletions, "public", false)
	require.Equal(t, APIProtocolGemini, view.upstreamRoute.To)

	oauth := routedAccount(PlatformOpenAI, UpstreamRoute{To: APIProtocolChatCompletions})
	oauth.Type = AccountTypeOAuth
	require.Same(t, oauth, oauth.withUpstreamRoute(context.Background(), APIProtocolResponses, "public", false))
}

func TestMatchModelWildcard(t *testing.T) {
	for _, tc := range []struct {
		pattern, model string
		want           bool
	}{
		{"gpt-5", "GPT-5", true}, {"gpt-5", "gpt-5.1", false}, {"*", "anything", true}, {"gpt-*", "gpt-", true},
		{"*image*", "gemini-3-pro-image-preview", true}, {"gemini-*-image", "gemini-3-pro-image", true},
		{"gemini-*-image", "gemini-image", false}, {"a*b*c", "abc", true}, {"a*bc", "ab", false},
	} {
		require.Equal(t, tc.want, matchModelWildcard(tc.pattern, tc.model), "%s / %s", tc.pattern, tc.model)
	}
}

func TestUpstreamRouteCustomURLAndAuth(t *testing.T) {
	for _, tc := range []struct {
		name, platform, from string
		stream               bool
		route                UpstreamRoute
		url, header, value   string
	}{
		{"path and query key", PlatformOpenAI, APIProtocolChatCompletions, false, UpstreamRoute{To: APIProtocolChatCompletions, URL: "/openai/deployments/{model}/chat/completions?api-version=1", Auth: upstreamAuthAPIKey},
			"https://relay.example/openai/deployments/upstream-model/chat/completions?api-version=1", "api-key", "route-key"},
		{"full url", PlatformAnthropic, APIProtocolAnthropic, false, UpstreamRoute{To: APIProtocolAnthropic, URL: "https://other.example/claude/messages", Auth: upstreamAuthBearer},
			"https://other.example/claude/messages", "Authorization", "Bearer route-key"},
		{"gemini stream", PlatformOpenAI, APIProtocolChatCompletions, true, UpstreamRoute{To: APIProtocolGemini, URL: "/g/models/{model}:generateContent", Auth: upstreamAuthQuery},
			"https://relay.example/g/models/upstream-model:streamGenerateContent?alt=sse&key=route-key", "", ""},
		{"gemini account", PlatformGemini, APIProtocolGemini, false, UpstreamRoute{To: APIProtocolGemini, Auth: upstreamAuthBearer},
			"https://relay.example/v1beta/models/upstream-model:generateContent", "Authorization", "Bearer route-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &routeUpstream{}
			rec, _, err := forwardRouted(t, upstream, routedAccount(tc.platform, tc.route), tc.from, tc.stream, "")
			require.NoError(t, err, rec.Body.String())
			require.Equal(t, tc.url, upstream.lastReq.URL.String())
			sent := 0
			for _, name := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Api-Key"} {
				if value := upstream.lastReq.Header.Get(name); value != "" {
					sent++
					require.Equal(t, tc.value, value)
					require.True(t, strings.EqualFold(tc.header, name), name)
				}
			}
			require.LessOrEqual(t, sent, 1)
		})
	}
}

func TestUpstreamRouteGeminiKeepsToolsAndErrors(t *testing.T) {
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(`data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"city":"Paris"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1}}` + "\r\n\r\n"))}}
	account := routedAccount(PlatformOpenAI, UpstreamRoute{To: APIProtocolGemini})
	body := `{"model":"public","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"weather?"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}]}`
	rec, _, err := forwardRouted(t, upstream, account, APIProtocolChatCompletions, false, body)
	require.NoError(t, err, rec.Body.String())
	require.Equal(t, "lookup", gjson.GetBytes(upstream.lastBody, "tools.0.functionDeclarations.0.name").String(), string(upstream.lastBody))
	require.Contains(t, gjson.GetBytes(upstream.lastBody, "systemInstruction").Raw, "be brief")
	require.Equal(t, "lookup", gjson.Get(rec.Body.String(), "choices.0.message.tool_calls.0.function.name").String(), rec.Body.String())
	require.JSONEq(t, `{"city":"Paris"}`, gjson.Get(rec.Body.String(), "choices.0.message.tool_calls.0.function.arguments").String())

	failing := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"error":{"code":400,"message":"unsupported schema","status":"INVALID_ARGUMENT"}}`))}}
	rec, _, err = forwardRouted(t, failing, account, APIProtocolChatCompletions, false, "")
	require.Error(t, err)
	require.Contains(t, rec.Body.String()+err.Error(), "unsupported schema")
}

func TestClaudeStreamFromGeminiCloseStopsConverter(t *testing.T) {
	reader, writer := io.Pipe()
	resp := claudeStreamFromGemini(context.Background(), &http.Response{StatusCode: 200, Header: http.Header{}, Body: reader}, "m")
	go func() {
		_, _ = writer.Write([]byte(`data: {"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}` + "\r\n\r\n"))
	}()
	buffer := make([]byte, 16)
	_, err := resp.Body.Read(buffer)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	_, err = writer.Write([]byte("data: late\n\n"))
	require.ErrorIs(t, err, io.ErrClosedPipe, "the upstream body must be closed")
}

func TestNormalizeUpstreamRoutes(t *testing.T) {
	credentials := map[string]any{"base_url": "https://relay.example"}
	normalize := func(platform string, credentials map[string]any, routes any) (any, error) {
		extra := map[string]any{AccountExtraUpstreamRoutes: routes}
		err := NormalizeUpstreamRoutes(platform, AccountTypeAPIKey, credentials, extra)
		return extra[AccountExtraUpstreamRoutes], err
	}
	stored, err := normalize(PlatformOpenAI, credentials, []any{map[string]any{"from": []any{"anthropic"}, "models": []any{" a ", "a", ""}, "to": "chat_completions", "note": "dropped"}})
	require.NoError(t, err)
	require.Equal(t, []any{map[string]any{"from": []any{"anthropic"}, "models": []any{"a"}, "to": "chat_completions"}}, stored)
	stored, err = normalize(PlatformGrok, credentials, []any{})
	require.NoError(t, err)
	require.Empty(t, stored)
	require.NoError(t, NormalizeUpstreamRoutes(PlatformGrok, AccountTypeOAuth, nil, map[string]any{}))

	for name, tc := range map[string]struct {
		platform    string
		credentials map[string]any
		routes      any
	}{
		"not a list":            {PlatformOpenAI, credentials, "chat"},
		"other platform":        {PlatformGrok, credentials, []any{map[string]any{"to": "same"}}},
		"unknown format":        {PlatformOpenAI, credentials, []any{map[string]any{"from": []any{"soap"}, "to": "same"}}},
		"missing target":        {PlatformOpenAI, credentials, []any{map[string]any{}}},
		"images to chat":        {PlatformOpenAI, credentials, []any{map[string]any{"from": []any{"openai_images"}, "to": "chat_completions"}}},
		"chat to images":        {PlatformOpenAI, credentials, []any{map[string]any{"from": []any{"chat_completions"}, "to": "openai_images"}}},
		"relative url":          {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "url": "v1/chat"}}},
		"parent path":           {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "url": "/v1/../admin"}}},
		"other scheme":          {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "url": "file:///etc/passwd"}}},
		"credentials in url":    {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "url": "https://u:p@relay.example/x"}}},
		"parent in url":         {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "url": "https://relay.example/a/../b"}}},
		"templated host":        {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "url": "https://{model}.example/x"}}},
		"unknown auth":          {PlatformOpenAI, credentials, []any{map[string]any{"to": "same", "auth": "cookie"}}},
		"official lacks format": {PlatformAnthropic, nil, []any{map[string]any{"to": "chat_completions"}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := normalize(tc.platform, tc.credentials, tc.routes)
			require.Error(t, err)
		})
	}
	many := make([]any, maxUpstreamRoutes+1)
	for i := range many {
		many[i] = map[string]any{"to": "same"}
	}
	_, err = normalize(PlatformOpenAI, credentials, many)
	require.Error(t, err)
}

func TestNormalizeAPIFormats(t *testing.T) {
	formats, err := NormalizeAPIFormats([]string{"openai_images", "chat_completions", "chat_completions"})
	require.NoError(t, err)
	require.Equal(t, []string{"chat_completions", "openai_images"}, formats)
	formats, err = NormalizeAPIFormats(APIFormats)
	require.NoError(t, err)
	require.Empty(t, formats)
	_, err = NormalizeAPIFormats([]string{"same"})
	require.Error(t, err)
	require.True(t, (&Group{}).AcceptsAPIFormat(APIProtocolGemini))
	require.False(t, (&Group{APIFormats: []string{"gemini"}}).AcceptsAPIFormat(APIProtocolAnthropic))
}

func TestUpstreamRouteBlockedAddress(t *testing.T) {
	route := &UpstreamRoute{URL: "https://blocked.example/x"}
	req, err := http.NewRequest(http.MethodPost, "https://relay.example/v1/messages", bytes.NewReader(nil))
	require.NoError(t, err)
	svc := &GatewayService{cfg: &config.Config{}}
	svc.cfg.Security.URLAllowlist.Enabled = true
	svc.cfg.Security.URLAllowlist.UpstreamHosts = []string{"relay.example"}
	require.Error(t, route.rewrite(req, "k", svc.validateUpstreamBaseURL))
	require.Equal(t, "relay.example", req.URL.Host)
}

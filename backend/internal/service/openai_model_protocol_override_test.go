package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func rawChatCompletionsTestConfig() *config.Config {
	return &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{
				Enabled:           false,
				AllowInsecureHTTP: true,
			},
		},
	}
}

func modelProtocolFixture(id int64, modelMode string) *Account {
	return &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"public": "mapped"}}, Extra: map[string]any{
		"upstream_pool_id":                  1,
		"upstream_model_routes":             map[string]any{"mapped": map[string]any{"protocol": modelMode}, "other": map[string]any{"protocol": "responses"}},
		openai_compat.ExtraKeyResponsesMode: string(openai_compat.ResponsesSupportModeForceResponses),
	}}
}

func TestUpstreamModelProtocolRequestView(t *testing.T) {
	a := modelProtocolFixture(1, "chat_completions")
	b := modelProtocolFixture(2, "responses")
	chat := openAIAccountForModelProtocol(a, "public")
	if chat == a || chat.Extra[openai_compat.ExtraKeyResponsesMode] != string(openai_compat.ResponsesSupportModeForceChatCompletions) {
		t.Fatal("chat override was not installed")
	}
	if a.Extra[openai_compat.ExtraKeyResponsesMode] != string(openai_compat.ResponsesSupportModeForceResponses) {
		t.Fatal("shared account was mutated")
	}
	if openAITurnRouteFingerprint(a) != openAITurnRouteFingerprint(chat) {
		t.Fatal("request view changed the stable account binding")
	}
	for _, inbound := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
		if got := resolveUpstreamProtocol(chat, inbound, "mapped", nil); got != APIProtocolChatCompletions {
			t.Fatalf("inbound %s: %s", inbound, got)
		}
		if got := resolveUpstreamProtocol(openAIAccountForModelProtocol(b, "public"), inbound, "mapped", nil); got != APIProtocolResponses {
			t.Fatalf("inbound %s: %s", inbound, got)
		}
	}
	if got := openAIAccountForModelProtocol(a, "unknown"); got != a {
		t.Fatal("unconfigured model did not inherit")
	}
	if got := openAIAccountForModelProtocol(a, "other"); !openai_compat.ShouldUseResponsesAPI(got.Extra) {
		t.Fatal("different model did not select responses")
	}
	delete(a.Extra, "upstream_pool_id")
	if got := openAIAccountForModelProtocol(a, "public"); got != a {
		t.Fatal("unbound account must inherit")
	}
}

func TestUpstreamModelProtocolSchedulerAndWS(t *testing.T) {
	a := modelProtocolFixture(1, "chat_completions")
	b := modelProtocolFixture(2, "responses")
	if accountSupportsOpenAICapabilitiesForRequest(context.Background(), a, "public", OpenAIEndpointCapabilityResponses, "") {
		t.Fatal("chat-only route admitted for native Responses capability")
	}
	if !accountSupportsOpenAICapabilitiesForRequest(context.Background(), b, "public", OpenAIEndpointCapabilityResponses, "") {
		t.Fatal("responses route rejected")
	}
	svc := &OpenAIGatewayService{}
	if svc.isOpenAIAccountTransportCompatible(a, OpenAIUpstreamTransportResponsesWebsocketV2Ingress, "public") {
		t.Fatal("chat-only model admitted to websocket")
	}
	if !svc.isOpenAIAccountTransportCompatible(a, OpenAIUpstreamTransportHTTPSSE, "public") {
		t.Fatal("HTTP bridge should remain eligible")
	}
	if err := svc.checkOpenAIWSBinding(a, "public", nil); err == nil {
		t.Fatal("chat-only websocket turn was not rejected")
	}
}

func TestUpstreamModelProtocolHTTPForwarding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct{ name, route, body, protocol, want string }{
		{"responses_to_chat", "responses", `{"model":"public","input":"hi","stream":false}`, "chat_completions", "/v1/chat/completions"},
		{"chat_to_chat", "chat", `{"model":"public","messages":[{"role":"user","content":"hi"}],"stream":false}`, "chat_completions", "/v1/chat/completions"},
		{"messages_to_chat", "messages", `{"model":"public","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"stream":false}`, "chat_completions", "/v1/chat/completions"},
		{"chat_to_responses", "chat", `{"model":"public","messages":[{"role":"user","content":"hi"}],"stream":false}`, "responses", "/v1/responses"},
		{"messages_to_responses", "messages", `{"model":"public","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"stream":false}`, "responses", "/v1/responses"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := []byte(tc.body)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+tc.route, bytes.NewReader(payload))
			response := `{"id":"chatcmpl_1","object":"chat.completion","model":"mapped","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
			contentType := "application/json"
			if tc.protocol == "responses" {
				contentType = "text/event-stream"
				response = "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"model\":\"mapped\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n"
			}
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(response))}}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := modelProtocolFixture(1, tc.protocol)
			account.Concurrency = 1
			account.Credentials["api_key"] = "sk-test"
			account.Credentials["base_url"] = "http://upstream.example"
			var err error
			switch tc.route {
			case "responses":
				_, err = svc.Forward(context.Background(), c, account, payload)
			case "chat":
				_, err = svc.ForwardAsChatCompletions(context.Background(), c, account, payload, "", "")
			case "messages":
				_, err = svc.ForwardAsAnthropic(context.Background(), c, account, payload, "", "")
			}
			if err != nil {
				t.Fatalf("forward: %v", err)
			}
			if upstream.lastReq == nil {
				t.Fatal("no upstream request")
			}
			if upstream.lastReq.URL.Path != tc.want {
				t.Fatalf("got %s want %s", upstream.lastReq.URL.Path, tc.want)
			}
			if got := gjson.GetBytes(upstream.lastBody, "model").String(); got != "mapped" {
				t.Fatalf("mapped model = %q", got)
			}
			if account.Extra[openai_compat.ExtraKeyResponsesMode] != string(openai_compat.ResponsesSupportModeForceResponses) {
				t.Fatal("shared account mutated")
			}
		})
	}
}

func TestUpstreamModelProtocolPrivateMarkerCannotBeInjected(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{openAIModelProtocolOverrideKey: "chat_completions", openai_compat.ExtraKeyResponsesMode: string(openai_compat.ResponsesSupportModeForceResponses)}}
	if got := openAIModelProtocolOverride(account); got != "" {
		t.Fatalf("stored marker accepted: %q", got)
	}
	if got := resolveUpstreamProtocol(account, APIProtocolResponses, "model", nil); got != APIProtocolResponses {
		t.Fatalf("stored marker changed routing: %s", got)
	}
}

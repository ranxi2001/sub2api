package service

import (
	"encoding/json"
	"testing"
)

func TestClientFacingUpstreamError_HidesBalanceAndPoolState(t *testing.T) {
	cases := []string{
		"Insufficient account balance",
		"insufficient balance",
		"Insufficient user quota",
		// 主体不固定的额度文案同样要拦
		"Insufficient organization quota",
		"insufficient team credit",
		"用户额度不足, 剩余额度: ＄-0.076930 (request id: 202612042150443653333068268d9d6b)",
		"预扣费额度失败, 用户剩余额度: ＄0.006800, 需要预扣费额度: ＄0.120000",
		"No available accounts for this request. Please retry later.",
		"No available provider for model claude-opus-5.5",
		"本周额度已用尽",
		"weekly limit exceeded",
	}
	for _, message := range cases {
		kind, got := clientFacingUpstreamError(PlatformAnthropic, "insufficient_quota", message)
		if got != clientFacingUpstreamUnavailableMessage {
			t.Fatalf("message %q leaked to client as %q", message, got)
		}
		if kind != "upstream_error" {
			t.Fatalf("message %q kept kind %q", message, kind)
		}
	}
}

func TestClientFacingUpstreamError_KeepsOrdinaryErrors(t *testing.T) {
	cases := []struct {
		kind, message string
	}{
		{"invalid_request_error", "The request could not be processed. Please check the request parameters."},
		{"rate_limit_error", "This request would exceed the rate limit. Please try again later."},
		{"overloaded_error", "Our servers are currently overloaded. Please try again later."},
		{"invalid_request_error", "max_tokens: must be greater than 0"},
		// 合法文档地址只遮敏感参数后仍然要透传，不能见到 "://" 就整段替换
		{"invalid_request_error", "invalid endpoint https://example.test/?key=***&access_token=***"},
		{"invalid_request_error", "see https://docs.example.com/api/errors"},
	}
	for _, tc := range cases {
		kind, got := clientFacingUpstreamError(PlatformAnthropic, tc.kind, tc.message)
		if kind != tc.kind || got != tc.message {
			t.Fatalf("ordinary error rewritten: kind=%q message=%q", kind, got)
		}
	}
}

func TestClientFacingUpstreamError_EmptyMessageUnchanged(t *testing.T) {
	kind, message := clientFacingUpstreamError(PlatformOpenAI, "upstream_error", "   ")
	if kind != "upstream_error" || message != "   " {
		t.Fatalf("empty message rewritten: kind=%q message=%q", kind, message)
	}
}

func TestRedactClientVisibleErrorBody_ReplacesLeakedMessage(t *testing.T) {
	body := []byte(`{"type":"error","error":{"type":"insufficient_quota","code":"insufficient_quota","message":"Insufficient account balance","param":null}}`)
	redacted, ok := redactClientVisibleErrorBody(body)
	if !ok {
		t.Fatal("expected the body to be recognised as leaking")
	}
	var parsed struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(redacted, &parsed); err != nil {
		t.Fatalf("redacted body is not valid JSON: %v", err)
	}
	if parsed.Error.Message != clientFacingUpstreamUnavailableMessage {
		t.Fatalf("message not replaced: %q", parsed.Error.Message)
	}
	if parsed.Error.Type != "upstream_error" || parsed.Error.Code != "upstream_error" {
		t.Fatalf("error type/code not normalised: type=%q code=%q", parsed.Error.Type, parsed.Error.Code)
	}
	if parsed.Type != "error" {
		t.Fatalf("top-level type lost: %q", parsed.Type)
	}
}

func TestRedactClientVisibleErrorBody_LeavesOrdinaryBodyAlone(t *testing.T) {
	body := []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"messages: at least one message is required"}}`)
	redacted, ok := redactClientVisibleErrorBody(body)
	if ok {
		t.Fatalf("ordinary body treated as leaking: %s", redacted)
	}
	if string(redacted) != string(body) {
		t.Fatalf("ordinary body modified: %s", redacted)
	}
}

func TestRedactClientVisibleErrorBody_HandlesPlainText(t *testing.T) {
	body := []byte("insufficient balance")
	redacted, ok := redactClientVisibleErrorBody(body)
	if !ok {
		t.Fatal("plain-text leak not recognised")
	}
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(redacted, &parsed); err != nil {
		t.Fatalf("plain-text redaction is not valid JSON: %v", err)
	}
	if parsed.Error.Message != clientFacingUpstreamUnavailableMessage {
		t.Fatalf("unexpected message: %q", parsed.Error.Message)
	}
}

func TestRedactClientVisibleErrorBody_StripsUpstreamURLs(t *testing.T) {
	body := []byte(`{"error":{"message":"Post \"http://51.222.42.218:17777/v1/messages\": dial tcp: i/o timeout"}}`)
	redacted, ok := redactClientVisibleErrorBody(body)
	if !ok {
		t.Fatal("expected URL-bearing body to be redacted")
	}
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(redacted, &parsed); err != nil {
		t.Fatalf("redacted body is not valid JSON: %v", err)
	}
	if parsed.Error.Message != clientFacingUpstreamUnavailableMessage {
		t.Fatalf("upstream address still present: %q", parsed.Error.Message)
	}
}

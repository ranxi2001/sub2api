//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sseCaptureHandler 模拟只支持流式的上游：收到 stream=false 一律 400，
// stream=true 时按 OpenAI SSE 回包。
type sseCaptureHandler struct {
	lastBody   map[string]any
	lastPath   string
	rejectBody string
	response   string
}

func (h *sseCaptureHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.lastPath = r.URL.Path
	defer func() { _ = r.Body.Close() }()
	var parsed map[string]any
	_ = json.NewDecoder(r.Body).Decode(&parsed)
	h.lastBody = parsed

	if stream, _ := parsed["stream"].(bool); !stream {
		if h.rejectBody == "" {
			h.rejectBody = `{"error":{"message":"请求被拒绝"}}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(h.rejectBody))
		return
	}

	answer := answerFromOpenAIRequest(parsed)
	if h.response != "" {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(strings.ReplaceAll(h.response, "{{ANSWER}}", answer)))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if h.lastPath == providerOpenAIResponsesPath {
		writeProbeSSE(w, `{"type":"response.output_text.delta","delta":"`+answer+`"}`)
		writeProbeSSE(w, `{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"`+answer+`"}]}]}}`)
		return
	}
	writeProbeSSE(w, `{"choices":[{"delta":{"content":"`+answer+`"}}]}`)
	writeProbeSSE(w, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
	writeProbeSSE(w, `[DONE]`)
}

func writeProbeSSE(w http.ResponseWriter, payload string) {
	_, _ = w.Write([]byte("data: " + payload + "\n\n"))
}

func setupFakeSSEUpstream(t *testing.T, handler *sseCaptureHandler) string {
	t.Helper()
	swapMonitorHTTPClient(t)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRunCheckForModel_StreamProbe_ChatCompletions(t *testing.T) {
	h := &sseCaptureHandler{}
	endpoint := setupFakeSSEUpstream(t, h)

	// 不开流式：上游只接受流式，非流式请求被拒绝，监控判 error。
	res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", nil)
	if res.Status != MonitorStatusError {
		t.Fatalf("non-stream probe should fail against stream-only upstream, got status=%s msg=%q", res.Status, res.Message)
	}

	// 开流式：body 带 stream=true，SSE 回包聚合出 challenge 答案。
	res = runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test",
		&CheckOptions{Stream: true})
	if res.Status != MonitorStatusOperational {
		t.Fatalf("stream probe should pass, got status=%s msg=%q", res.Status, res.Message)
	}
	if h.lastBody["stream"] != true {
		t.Errorf("probe body should set stream=true, got %v", h.lastBody["stream"])
	}
	if _, ok := h.lastBody["messages"]; !ok {
		t.Error("probe body should keep messages")
	}
}

func TestRunCheckForModel_StreamProbe_Responses(t *testing.T) {
	h := &sseCaptureHandler{}
	endpoint := setupFakeSSEUpstream(t, h)

	res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test",
		&CheckOptions{APIMode: MonitorAPIModeResponses, Stream: true})
	if res.Status != MonitorStatusOperational {
		t.Fatalf("responses stream probe should pass, got status=%s msg=%q", res.Status, res.Message)
	}
	if h.lastPath != providerOpenAIResponsesPath {
		t.Fatalf("expected responses path, got %q", h.lastPath)
	}
	if h.lastBody["stream"] != true {
		t.Errorf("probe body should set stream=true, got %v", h.lastBody["stream"])
	}
}

func TestRunCheckForModel_StreamProbe_RejectsUnsuccessfulStreams(t *testing.T) {
	cases := []struct {
		name    string
		apiMode string
		stream  string
	}{
		{
			name: "chat error after correct text",
			stream: "data: {\"choices\":[{\"delta\":{\"content\":\"{{ANSWER}}\"}}]}\n\n" +
				"event: error\ndata: {\"error\":{\"message\":\"private upstream detail\"}}\n\n",
		},
		{
			name: "chat EOF after finish without done",
			stream: "data: {\"choices\":[{\"delta\":{\"content\":\"{{ANSWER}}\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n",
		},
		{
			name: "malformed event after correct text",
			stream: "data: {\"choices\":[{\"delta\":{\"content\":\"{{ANSWER}}\"}}]}\n\n" +
				"data: {malformed}\n\n",
		},
		{
			name: "responses failed after correct text",
			apiMode: MonitorAPIModeResponses,
			stream: "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"{{ANSWER}}\"}\n\n" +
				"event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"},\"error\":{\"message\":\"private upstream detail\"}}\n\n",
		},
		{
			name: "responses incomplete after correct text",
			apiMode: MonitorAPIModeResponses,
			stream: "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"{{ANSWER}}\"}\n\n" +
				"event: response.incomplete\ndata: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}\n\n",
		},
		{
			name: "oversized stream",
			stream: "data: {\"choices\":[{\"delta\":{\"content\":\"{{ANSWER}}\"}}]}\n\n" + strings.Repeat(": padding\n", monitorResponseMaxBytes/8),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &sseCaptureHandler{response: tc.stream}
			endpoint := setupFakeSSEUpstream(t, h)
			res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test",
				&CheckOptions{APIMode: tc.apiMode, Stream: true})
			if res.Status == MonitorStatusOperational || res.Status == MonitorStatusDegraded {
				t.Fatalf("unsuccessful stream must not be healthy, got status=%s", res.Status)
			}
			if strings.Contains(res.Message, "private upstream detail") {
				t.Fatalf("upstream error body leaked into message: %q", res.Message)
			}
		})
	}
}

func TestRunCheckForModel_StreamProbe_JSONFallback(t *testing.T) {
	h := &sseCaptureHandler{response: `{"choices":[{"message":{"content":"{{ANSWER}}"}}]}`}
	endpoint := setupFakeSSEUpstream(t, h)
	res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test",
		&CheckOptions{Stream: true})
	if res.Status != MonitorStatusOperational {
		t.Fatalf("valid JSON fallback should pass, got status=%s msg=%q", res.Status, res.Message)
	}
}

func TestRunCheckForModel_StreamProbe_ReplaceRequiresSuccessfulTerminal(t *testing.T) {
	good := &sseCaptureHandler{response: "data: {\"choices\":[{\"delta\":{\"content\":\"fixed\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" + "data: [DONE]\n\n"}
	endpoint := setupFakeSSEUpstream(t, good)
	body := map[string]any{"messages": []map[string]any{{"role": "user", "content": "fixed"}}, "stream": true}
	res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", &CheckOptions{
		Stream: true, BodyOverrideMode: MonitorBodyOverrideModeReplace, BodyOverride: body,
	})
	if res.Status != MonitorStatusOperational {
		t.Fatalf("replace stream with successful terminal should pass, got status=%s msg=%q", res.Status, res.Message)
	}
	if good.lastBody["stream"] != true || good.lastBody["messages"] == nil {
		t.Fatalf("replace body was changed: %#v", good.lastBody)
	}

	bad := &sseCaptureHandler{response: "data: {\"choices\":[{\"delta\":{\"content\":\"fixed\"}}]}\n\n"}
	endpoint = setupFakeSSEUpstream(t, bad)
	res = runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", &CheckOptions{
		Stream: true, BodyOverrideMode: MonitorBodyOverrideModeReplace, BodyOverride: body,
	})
	if res.Status == MonitorStatusOperational || res.Status == MonitorStatusDegraded {
		t.Fatalf("replace stream without terminal must fail, got status=%s", res.Status)
	}
}

func TestRunCheckForModel_StreamProbe_MergeModeKeepsDenyList(t *testing.T) {
	h := &sseCaptureHandler{}
	endpoint := setupFakeSSEUpstream(t, h)

	res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test",
		&CheckOptions{
			Stream:           true,
			BodyOverrideMode: MonitorBodyOverrideModeMerge,
			// 用户想在 merge 模式下取消流式，必须被 deny list 拦住。
			BodyOverride: map[string]any{"stream": false, "temperature": 0},
		})
	if res.Status != MonitorStatusOperational {
		t.Fatalf("merge+stream probe should pass, got status=%s msg=%q", res.Status, res.Message)
	}
	if h.lastBody["stream"] != true {
		t.Errorf("merge mode must not override stream probe flag, got %v", h.lastBody["stream"])
	}
	if h.lastBody["temperature"] != float64(0) {
		t.Errorf("non-denied merge field should be applied, got %v", h.lastBody["temperature"])
	}
}

func TestApplyStreamProbeFlag_UnsupportedProviderUntouched(t *testing.T) {
	body := []byte(`{"model":"claude-x","stream":false}`)
	out, err := applyStreamProbeFlag(MonitorProviderAnthropic, body, &CheckOptions{Stream: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(out) != string(body) {
		t.Errorf("unsupported provider body must stay unchanged, got %s", out)
	}

	out, err = applyStreamProbeFlag(MonitorProviderOpenAI, body, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(out) != string(body) {
		t.Errorf("stream=false option must leave body unchanged, got %s", out)
	}
}

func TestExtractMonitorSSEText(t *testing.T) {
	chat := "data: {\"choices\":[{\"delta\":{\"content\":\"1\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"2\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeChatCompletions, []byte(chat)); err != nil || got != "12" {
		t.Errorf("chat completions SSE = %q, want %q", got, "12")
	}

	completed := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"56\"}]}]}}\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte(completed)); err != nil || got != "56" {
		t.Errorf("responses completed SSE = %q, want %q", got, "56")
	}

	// Deltas without a successful terminal state must never be treated as text.
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"34\"}\n\n")); err == nil || got != "" {
		t.Errorf("unfinished Responses stream should fail, got text=%q err=%v", got, err)
	}
}

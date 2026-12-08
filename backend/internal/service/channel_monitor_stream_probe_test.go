//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// sseCaptureHandler 模拟只支持流式的上游：收到 stream=false 一律 400，
// stream=true 时按 OpenAI SSE 回包。
type sseCaptureHandler struct {
	lastBody   map[string]any
	lastPath   string
	rejectBody string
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
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if h.lastPath == providerOpenAIResponsesPath {
		writeProbeSSE(w, `{"type":"response.output_text.delta","delta":"`+answer+`"}`)
		writeProbeSSE(w, `{"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"`+answer+`"}]}]}}`)
		return
	}
	writeProbeSSE(w, `{"choices":[{"delta":{"content":"`+answer+`"}}]}`)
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
		"data: [DONE]\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeChatCompletions, []byte(chat)); err != nil || got != "12" {
		t.Errorf("chat completions SSE = %q, want %q", got, "12")
	}

	deltas := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"3\"}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"4\"}\n\n" +
		"data: {\"type\":\"response.completed\"}\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte(deltas)); err != nil || got != "34" {
		t.Errorf("responses delta SSE = %q, want %q", got, "34")
	}

	completed := "data: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"56\"}]}]}}\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte(completed)); err != nil || got != "56" {
		t.Errorf("responses completed SSE = %q, want %q", got, "56")
	}

	// 上游忽略 stream=true 直接回 JSON：返回空串，调用方回退 JSON 抽取。
	if got, err := extractMonitorSSEText(MonitorAPIModeChatCompletions, []byte(`{"choices":[{"message":{"content":"78"}}]}`)); err != nil || got != "" {
		t.Errorf("plain JSON must not be parsed as SSE, got %q", got)
	}
}

func TestExtractMonitorSSETextRejectsFailedAndUnterminatedStreams(t *testing.T) {
	for name, body := range map[string]string{
		"chat EOF":                "data: {\"choices\":[{\"delta\":{\"content\":\"42\"}}]}\n\n",
		"chat error after answer": "data: {\"choices\":[{\"delta\":{\"content\":\"42\"}}]}\n\ndata: {\"error\":{\"message\":\"failed\"}}\n\ndata: [DONE]\n\n",
		"responses incomplete":    "data: {\"type\":\"response.output_text.delta\",\"delta\":\"42\"}\n\ndata: {\"type\":\"response.incomplete\"}\n\n",
		"invalid event":           "data: {\n\ndata: [DONE]\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := extractMonitorSSEText(MonitorAPIModeChatCompletions, []byte(body)); err == nil {
				t.Fatal("failed or incomplete streams must not yield a successful probe")
			}
		})
	}
}

func TestExtractMonitorSSETextMultilineData(t *testing.T) {
	body := "data: {\r\ndata: \"choices\":[{\"delta\":{\"content\":\"42\"}}]}\r\n\r\ndata: [DONE]\r\n\r\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeChatCompletions, []byte(body)); err != nil || got != "42" {
		t.Fatalf("multiline SSE = %q, %v", got, err)
	}
}

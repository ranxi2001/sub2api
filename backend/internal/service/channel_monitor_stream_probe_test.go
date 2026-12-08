//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// sseCaptureHandler 模拟只支持流式的上游：收到 stream=false 一律 400，
// stream=true 时按 OpenAI SSE 回包。
type sseCaptureHandler struct {
	lastBody       map[string]any
	lastPath       string
	rejectBody     string
	response       string
	lastHeaders    http.Header
	allowNonStream bool
	responseBody   func(string) string
}

func (h *sseCaptureHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.lastPath = r.URL.Path
	h.lastHeaders = r.Header.Clone()
	defer func() { _ = r.Body.Close() }()
	var parsed map[string]any
	_ = json.NewDecoder(r.Body).Decode(&parsed)
	h.lastBody = parsed

	if stream, _ := parsed["stream"].(bool); !stream && !h.allowNonStream {
		if h.rejectBody == "" {
			h.rejectBody = `{"error":{"message":"请求被拒绝"}}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(h.rejectBody))
		return
	}

	answer := answerFromOpenAIRequest(parsed)
	if h.responseBody != nil {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(h.responseBody(answer)))
		return
	}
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
	if h.lastHeaders.Get("Accept") != "text/event-stream" {
		t.Errorf("stream probe Accept = %q", h.lastHeaders.Get("Accept"))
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

func monitorProbeSSE(payloads ...string) string {
	var body strings.Builder
	for _, payload := range payloads {
		body.WriteString("data: " + payload + "\n\n")
	}
	return body.String()
}

func TestRunCheckForModel_StreamProbe_TerminalOutcomes(t *testing.T) {
	chatDelta := `{"choices":[{"index":0,"delta":{"content":"{{ANSWER}}"}}]}`
	chatFinish := `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	responsesDelta := `{"type":"response.output_text.delta","delta":"{{ANSWER}}"}`
	completed := `{"type":"response.completed","response":{"status":"completed","error":null,"output_text":"{{ANSWER}}"}}`
	cases := []struct {
		name    string
		apiMode string
		body    string
		want    string
	}{
		{"chat stop and done", MonitorAPIModeChatCompletions, monitorProbeSSE(chatDelta, chatFinish, "[DONE]"), MonitorStatusOperational},
		{"chat null error", MonitorAPIModeChatCompletions, monitorProbeSSE(`{"error":null,"choices":[{"delta":{"content":"{{ANSWER}}"},"finish_reason":"stop"}]}`, "[DONE]"), MonitorStatusOperational},
		{"responses null error", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, completed), MonitorStatusOperational},
		{"responses done alias", MonitorAPIModeResponses, monitorProbeSSE(strings.Replace(completed, "response.completed", "response.done", 1)), MonitorStatusOperational},
		{"responses real error", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, `{"type":"response.completed","response":{"status":"completed","error":{"message":"private upstream detail"},"output_text":"{{ANSWER}}"}}`), MonitorStatusError},
		{"responses failed", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, `{"type":"response.failed","response":{"status":"failed","error":null}}`), MonitorStatusError},
		{"responses incomplete", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, `{"type":"response.incomplete","response":{"status":"incomplete","error":null}}`), MonitorStatusError},
		{"responses misleading completed status", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, `{"type":"response.completed","response":{"status":"incomplete","output_text":"{{ANSWER}}"}}`), MonitorStatusError},
		{"responses chat done cannot finish", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, "[DONE]"), MonitorStatusError},
		{"responses chat finish cannot finish", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, chatFinish, "[DONE]"), MonitorStatusError},
		{"responses EOF", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta), MonitorStatusError},
		{"responses completed empty after text", MonitorAPIModeResponses, monitorProbeSSE(responsesDelta, `{"type":"response.completed","response":{"status":"completed","error":null,"output":[]}}`), MonitorStatusFailed},
		{"chat empty finished", MonitorAPIModeChatCompletions, monitorProbeSSE(chatFinish, "[DONE]"), MonitorStatusFailed},
		{"chat done without finish", MonitorAPIModeChatCompletions, monitorProbeSSE(chatDelta, "[DONE]"), MonitorStatusError},
		{"chat length", MonitorAPIModeChatCompletions, monitorProbeSSE(chatDelta, strings.Replace(chatFinish, "stop", "length", 1), "[DONE]"), MonitorStatusError},
		{"chat content filter", MonitorAPIModeChatCompletions, monitorProbeSSE(chatDelta, strings.Replace(chatFinish, "stop", "content_filter", 1), "[DONE]"), MonitorStatusError},
		{"chat error after terminal", MonitorAPIModeChatCompletions, monitorProbeSSE(chatDelta, chatFinish, "[DONE]", `{"error":{"message":"private upstream detail"}}`), MonitorStatusError},
		{"responses error after terminal", MonitorAPIModeResponses, monitorProbeSSE(completed, `{"type":"error","message":"private upstream detail"}`), MonitorStatusError},
		{"chat terminal missing blank line", MonitorAPIModeChatCompletions, strings.TrimSuffix(monitorProbeSSE(chatDelta, chatFinish, "[DONE]"), "\n"), MonitorStatusError},
		{"responses terminal missing blank line", MonitorAPIModeResponses, strings.TrimSuffix(monitorProbeSSE(completed), "\n\n"), MonitorStatusError},
	}
	for _, tc := range cases {
		for _, mode := range []string{MonitorBodyOverrideModeOff, MonitorBodyOverrideModeReplace} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				h := &sseCaptureHandler{response: tc.body}
				endpoint := setupFakeSSEUpstream(t, h)
				opts := &CheckOptions{Stream: true, APIMode: tc.apiMode, BodyOverrideMode: mode}
				if mode == MonitorBodyOverrideModeReplace {
					opts.BodyOverride = map[string]any{"stream": true, "messages": []map[string]string{{"role": "user", "content": "fixed"}}, "instructions": "fixed", "input": "fixed"}
				}
				res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", opts)
				if res.Status != tc.want {
					t.Fatalf("status=%s message=%q, want %s", res.Status, res.Message, tc.want)
				}
				if strings.Contains(res.Message, "private upstream detail") {
					t.Fatalf("upstream error body leaked: %q", res.Message)
				}
			})
		}
	}
}

func TestRunCheckForModel_StreamProbe_JSONFallbackTerminalOutcomes(t *testing.T) {
	cases := []struct {
		name    string
		apiMode string
		body    string
		failed  bool
	}{
		{"chat compatible no finish", MonitorAPIModeChatCompletions, `{"choices":[{"message":{"content":"{{ANSWER}}"}}]}`, false},
		{"chat stop null error", MonitorAPIModeChatCompletions, `{"error":null,"choices":[{"finish_reason":"stop","message":{"content":"{{ANSWER}}"}}]}`, false},
		{"chat length", MonitorAPIModeChatCompletions, `{"choices":[{"finish_reason":"length","message":{"content":"{{ANSWER}}"}}]}`, true},
		{"chat content filter", MonitorAPIModeChatCompletions, `{"choices":[{"finish_reason":"content_filter","message":{"content":"{{ANSWER}}"}}]}`, true},
		{"chat real error", MonitorAPIModeChatCompletions, `{"error":{"message":"private upstream detail"},"choices":[{"message":{"content":"{{ANSWER}}"}}]}`, true},
		{"responses compatible no status", MonitorAPIModeResponses, `{"output_text":"{{ANSWER}}"}`, false},
		{"responses completed null error", MonitorAPIModeResponses, `{"status":"completed","error":null,"output_text":"{{ANSWER}}"}`, false},
		{"responses failed", MonitorAPIModeResponses, `{"status":"failed","error":null,"output_text":"{{ANSWER}}"}`, true},
		{"responses incomplete", MonitorAPIModeResponses, `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output_text":"{{ANSWER}}"}`, true},
		{"responses error", MonitorAPIModeResponses, `{"error":{"message":"private upstream detail"},"output_text":"{{ANSWER}}"}`, true},
	}
	for _, tc := range cases {
		for _, stream := range []bool{true, false} {
			t.Run(tc.name+"/stream="+strconv.FormatBool(stream), func(t *testing.T) {
				h := &sseCaptureHandler{response: tc.body, allowNonStream: true}
				endpoint := setupFakeSSEUpstream(t, h)
				res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", &CheckOptions{Stream: stream, APIMode: tc.apiMode})
				want := MonitorStatusOperational
				if stream && tc.failed {
					want = MonitorStatusError
				}
				if res.Status != want {
					t.Fatalf("JSON fallback status=%s message=%q, want %s", res.Status, res.Message, want)
				}
				if stream && strings.Contains(res.Message, "private upstream detail") {
					t.Fatalf("JSON upstream error body leaked: %q", res.Message)
				}
			})
		}
	}
}

func TestRunCheckForModel_StreamProbe_ResponseSizeBoundaries(t *testing.T) {
	cases := []struct {
		name string
		size int
		tail string
		want string
	}{
		{"N minus 1 complete", monitorResponseMaxBytes - 1, "data: [DONE]\n\n", MonitorStatusOperational},
		{"N complete", monitorResponseMaxBytes, "data: [DONE]\n\n", MonitorStatusOperational},
		{"N plus 1 complete", monitorResponseMaxBytes + 1, "data: [DONE]\n\n", MonitorStatusError},
		{"N minus 1 no separator", monitorResponseMaxBytes - 1, "data: [DONE]", MonitorStatusError},
		{"N no separator", monitorResponseMaxBytes, "data: [DONE]", MonitorStatusError},
		{"N plus 1 no separator", monitorResponseMaxBytes + 1, "data: [DONE]", MonitorStatusError},
		{"N truncated terminal", monitorResponseMaxBytes, "data: [DON", MonitorStatusError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &sseCaptureHandler{responseBody: func(answer string) string {
				prefix := monitorProbeSSE(`{"choices":[{"delta":{"content":"`+answer+`"}}]}`, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
				padding := tc.size - len(prefix) - len(tc.tail) - len(":\n\n")
				return prefix + ":" + strings.Repeat(" ", padding) + "\n\n" + tc.tail
			}}
			endpoint := setupFakeSSEUpstream(t, h)
			res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", &CheckOptions{Stream: true})
			if res.Status != tc.want {
				t.Fatalf("size boundary status=%s message=%q, want %s", res.Status, res.Message, tc.want)
			}
		})
	}
	t.Run("error beyond N after valid terminal", func(t *testing.T) {
		h := &sseCaptureHandler{responseBody: func(answer string) string {
			prefix := monitorProbeSSE(`{"choices":[{"delta":{"content":"`+answer+`"}}]}`, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`, "[DONE]")
			return prefix + ":" + strings.Repeat(" ", monitorResponseMaxBytes-len(prefix)-3) + "\n\n" + monitorProbeSSE(`{"error":{"message":"private upstream detail"}}`)
		}}
		endpoint := setupFakeSSEUpstream(t, h)
		res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", &CheckOptions{Stream: true})
		if res.Status != MonitorStatusError || res.Message != "stream probe: response_too_large" {
			t.Fatalf("must detect bytes beyond N before accepting healthy prefix: status=%s message=%q", res.Status, res.Message)
		}
	})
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

func TestRunCheckForModel_StreamProbe_ReplaceJSONPreservesBody(t *testing.T) {
	for _, apiMode := range []string{MonitorAPIModeChatCompletions, MonitorAPIModeResponses} {
		for _, failed := range []bool{false, true} {
			t.Run(apiMode+"/failed="+strconv.FormatBool(failed), func(t *testing.T) {
				response := `{"choices":[{"finish_reason":"stop","message":{"content":"fixed"}}]}`
				if apiMode == MonitorAPIModeResponses {
					response = `{"status":"completed","error":null,"output_text":"fixed"}`
				}
				if failed {
					response = strings.Replace(response, `"stop"`, `"length"`, 1)
					response = strings.Replace(response, `"completed"`, `"incomplete"`, 1)
				}
				h := &sseCaptureHandler{response: response, allowNonStream: true}
				endpoint := setupFakeSSEUpstream(t, h)
				body := map[string]any{"stream": false, "messages": []map[string]string{{"role": "user", "content": "fixed"}}, "instructions": "fixed", "input": "fixed"}
				expectedBody, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "sk-x", "gpt-test", &CheckOptions{
					Stream: true, APIMode: apiMode, BodyOverrideMode: MonitorBodyOverrideModeReplace, BodyOverride: body,
				})
				actualBody, err := json.Marshal(h.lastBody)
				if err != nil || string(actualBody) != string(expectedBody) {
					t.Fatalf("replace request changed: got %s, want %s, err=%v", actualBody, expectedBody, err)
				}
				want := MonitorStatusOperational
				if failed {
					want = MonitorStatusError
				}
				if res.Status != want {
					t.Fatalf("replace JSON status=%s message=%q, want %s", res.Status, res.Message, want)
				}
			})
		}
	}
}

func TestRunCheckForModel_StreamProbe_UnsupportedProviderKeepsJSONPath(t *testing.T) {
	h := &captureHandler{respondText: "fixed"}
	endpoint := setupFakeAnthropic(t, h)
	res := runCheckForModel(context.Background(), MonitorProviderAnthropic, endpoint, "fixture-key", "claude-test", &CheckOptions{
		Stream: true, BodyOverrideMode: MonitorBodyOverrideModeReplace,
		BodyOverride: map[string]any{"messages": []map[string]string{{"role": "user", "content": "fixed"}}},
	})
	if res.Status != MonitorStatusOperational || h.lastHeaders.Get("Accept") != "application/json" {
		t.Fatalf("unsupported provider must keep JSON behavior: status=%s Accept=%q", res.Status, h.lastHeaders.Get("Accept"))
	}
	if _, exists := h.lastBody["stream"]; exists {
		t.Fatal("unsupported provider must not receive a stream flag")
	}
}

func TestRunCheckForModel_StreamProbe_Non2xxKeepsHTTPError(t *testing.T) {
	h := &openAICaptureHandler{status: http.StatusBadRequest, rawResponse: `{"error":{"message":"fixture rejection"}}`}
	endpoint := setupFakeOpenAI(t, h)
	res := runCheckForModel(context.Background(), MonitorProviderOpenAI, endpoint, "fixture-key", "gpt-test", &CheckOptions{Stream: true})
	if res.Status != MonitorStatusError || !strings.Contains(res.Message, "upstream HTTP 400") {
		t.Fatalf("HTTP error must precede SSE parsing: status=%s message=%q", res.Status, res.Message)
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

	deltas := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"3\"}\n\n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"4\"}\n\n" +
		"data: {\"type\":\"response.completed\"}\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte(deltas)); err == nil || got != "" {
		t.Errorf("completed event missing final response should fail, got text=%q err=%v", got, err)
	}

	completed := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"56\"}]}]}}\n\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte(completed)); err != nil || got != "56" {
		t.Errorf("responses completed SSE = %q, want %q", got, "56")
	}

	// Deltas without a successful terminal state must never be treated as text.
	if got, err := extractMonitorSSEText(MonitorAPIModeResponses, []byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"34\"}\n\n")); err == nil || got != "" {
		t.Errorf("unfinished Responses stream should fail, got text=%q err=%v", got, err)
	}

	// 实际 JSON 的 fallback 由调用链测试断言最终健康状态。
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
	body := "data: {\r\ndata: \"choices\":[{\"delta\":{\"content\":\"42\"}}]}\r\n\r\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\r\n\r\ndata: [DONE]\r\n\r\n"
	if got, err := extractMonitorSSEText(MonitorAPIModeChatCompletions, []byte(body)); err != nil || got != "42" {
		t.Fatalf("multiline SSE = %q, %v", got, err)
	}
}

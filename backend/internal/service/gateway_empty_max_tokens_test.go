//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAnthropicCompatStream_EmptyMaxTokensValidation(t *testing.T) {
	fixture, err := os.ReadFile("testdata/anthropic_empty_max_tokens/sonnet55_hi.sse")
	require.NoError(t, err)
	sse := string(fixture)
	frames := strings.SplitAfter(sse, "\n\n")
	require.True(t, strings.HasPrefix(frames[0], "event: message_start\n"))
	require.True(t, strings.HasPrefix(frames[4], "event: message_delta\n"))
	require.True(t, strings.HasPrefix(frames[5], "event: message_stop\n"))
	const usageDelta = "event: message_delta\ndata: " + `{"type":"message_delta","delta":{},"usage":{"output_tokens":1}}` + "\n\n"
	const errorEvent = "event: error\ndata: " + `{"type":"error","error":{"type":"overloaded_error","message":"overloaded"}}` + "\n\n"
	for _, tc := range []struct {
		name, sse, errType string
		messagesPolicy     bool
	}{
		{name: "complete", sse: sse},
		{name: "trailing_json_space", sse: strings.ReplaceAll(sse, "}\n\n", "}   \n\n")},
		{name: "explicit_zero", sse: strings.ReplaceAll(sse, `"output_tokens":1`, `"output_tokens":0`)},
		{name: "output_seen_only_at_start", sse: strings.Replace(sse, frames[4], strings.Replace(frames[4], `,"output_tokens":1`, "", 1), 1), errType: "usage_incomplete"},
		{name: "split_usage_delta", sse: strings.Replace(sse, frames[4], strings.Replace(frames[4], `,"output_tokens":1`, "", 1)+usageDelta, 1)},
		{name: "input_seen_only_at_start", sse: strings.Replace(sse, frames[4], strings.Replace(frames[4], `"input_tokens":10,`, "", 1), 1)},
		{name: "missing_input_usage", sse: strings.ReplaceAll(sse, `"input_tokens":10,`, ""), errType: "usage_incomplete"},
		{name: "decreasing_output_usage", sse: strings.Replace(sse, frames[4], frames[4]+strings.Replace(usageDelta, `"output_tokens":1`, `"output_tokens":0`, 1), 1), errType: "stream_protocol_error"},
		{name: "no_content_blocks", sse: frames[0] + frames[4] + frames[5]},
		{name: "empty_unsigned_thinking", sse: strings.Replace(sse, `"type":"text","text":""`, `"type":"thinking","thinking":""`, 1)},
		{name: "malformed_tool_block", sse: strings.Replace(sse, `"type":"text","text":""`, `"type":"tool_use","id":"tool_fixture","input":{}`, 1), errType: "stream_protocol_error"},
		{name: "unterminated_block", sse: strings.Replace(sse, frames[3], "", 1), errType: "stream_protocol_error"},
		{name: "mismatched_block_index", sse: strings.Replace(sse, frames[3], strings.Replace(frames[3], `"index":0`, `"index":1`, 1), 1), errType: "stream_protocol_error"},
		{name: "missing_message", sse: "event: message_start\ndata: {\"type\":\"message_start\"}\n\n" + frames[4] + frames[5], errType: "stream_protocol_error"},
		{name: "duplicate_start", sse: frames[0] + sse, errType: "stream_protocol_error"},
		{name: "duplicate_stop", sse: sse + frames[5], errType: "stream_protocol_error"},
		{name: "usage_after_stop", sse: sse + usageDelta, errType: "stream_protocol_error"},
		{name: "same_stop_reason_repeated", sse: strings.Replace(sse, frames[4], frames[4]+frames[4], 1)},
		{name: "conflicting_stop_reasons", sse: strings.Replace(sse, frames[4], strings.Replace(frames[4], "max_tokens", "end_turn", 1)+frames[4], 1), errType: "stream_protocol_error"},
		{name: "delta_after_error", sse: frames[0] + errorEvent + frames[4] + frames[5], errType: "overloaded_error"},
		{name: "error_after_stop", sse: sse + errorEvent, errType: "overloaded_error"},
		{name: "missing_output_usage", sse: strings.ReplaceAll(sse, `,"output_tokens":1`, ""), errType: "usage_incomplete"},
		{name: "invalid_output_usage", sse: strings.Replace(sse, `"output_tokens":1`, `"output_tokens":-1`, 1), errType: "stream_protocol_error"},
		{name: "no_start", sse: strings.Replace(sse, frames[0], "", 1), errType: "stream_protocol_error"},
		{name: "no_stop_reason", sse: strings.Replace(sse, `"stop_reason":"max_tokens"`, `"stop_reason":null`, 1), errType: "stream_protocol_error"},
		{name: "no_terminal", sse: strings.Replace(sse, frames[5], "data: [DONE]\n\n", 1), errType: "stream_incomplete"},
		{name: "stop_reason_after_terminal", sse: strings.Replace(sse, frames[4]+frames[5], frames[5]+frames[4], 1), errType: "stream_protocol_error"},
		{name: "messages_policy_unchanged", sse: sse, messagesPolicy: true, errType: "stream_protocol_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			resp := &http.Response{Body: io.NopCloser(strings.NewReader(tc.sse))}
			st := newAnthropicCompatStream(nil, c, resp, "test", "")
			defer st.stop()
			if tc.messagesPolicy {
				st.allowValidatedEmpty = false // Native Messages leaves this constructor option unset.
			}
			for {
				event, payload, ok := st.nextEvent()
				if !ok {
					break
				}
				st.observe(&event, payload)
			}
			require.False(t, st.semanticContent, "the stop reason does not count as visible content")
			if failure := st.failure(); tc.errType == "" {
				require.Nil(t, failure)
			} else {
				require.NotNil(t, failure)
				require.Equal(t, tc.errType, failure.errType, failure.message)
			}
		})
	}
}

func TestOpenAIGatewayNativeAnthropic_EmptyMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fixture, err := os.ReadFile("testdata/anthropic_empty_max_tokens/sonnet55_hi.sse")
	require.NoError(t, err)
	const model = "claude-sonnet-5-5"
	svc := newNativeAnthropicHangTestService(5)
	for _, mode := range []string{"chat_buffered", "chat_streaming", "responses_buffered", "responses_streaming"} {
		t.Run(mode, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(fixture)))}
			var result *OpenAIForwardResult
			var err error
			switch mode {
			case "chat_buffered":
				result, err = svc.handleCCBufferedFromNativeAnthropic(resp, c, model, model, model, nil, time.Now())
			case "chat_streaming":
				result, err = svc.handleCCStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now())
			case "responses_buffered":
				result, err = svc.handleResponsesBufferedFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
			case "responses_streaming":
				result, err = svc.handleResponsesStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
			}
			out := rec.Body.String()
			require.NoError(t, err, out)
			require.Equal(t, http.StatusOK, rec.Code)
			require.NotNil(t, result)
			require.False(t, result.UsageUnavailable)
			require.Equal(t, 10, result.Usage.InputTokens)
			require.Equal(t, 1, result.Usage.OutputTokens)
			require.NotContains(t, out, "stream_protocol_error")
			switch mode {
			case "chat_buffered":
				require.Equal(t, "null", gjson.Get(out, "choices.0.message.content").Raw)
				require.Equal(t, "length", gjson.Get(out, "choices.0.finish_reason").String())
				require.Equal(t, int64(1), gjson.Get(out, "usage.completion_tokens").Int())
			case "chat_streaming":
				require.Contains(t, out, `"finish_reason":"length"`)
				require.Contains(t, out, `"completion_tokens":1`)
				require.True(t, strings.HasSuffix(out, "data: [DONE]\n\n"), out)
			case "responses_buffered":
				require.Equal(t, "incomplete", gjson.Get(out, "status").String())
				require.Equal(t, "max_output_tokens", gjson.Get(out, "incomplete_details.reason").String())
				require.Equal(t, `""`, gjson.Get(out, "output.0.content.0.text").Raw)
			case "responses_streaming":
				require.Equal(t, 1, strings.Count(out, "event: response.incomplete\n"))
				require.NotContains(t, out, "event: response.failed")
				require.Contains(t, out, `"reason":"max_output_tokens"`)
			}
		})
	}
}

func TestAntigravityCompat_EmptyMaxTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
	const model = "gemini-3.1-pro-high"
	const sse = `data: {"response":{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":8,"thoughtsTokenCount":1}}}` + "\n\n"
	const inBandError = `data: {"error":{"code":503,"message":"unavailable"}}` + "\n\n"
	const usageLess = `data: {"response":{"candidates":[{"finishReason":"MAX_TOKENS"}]}}` + "\n\n"
	const trailingUsage = `data: {"response":{"usageMetadata":{"promptTokenCount":8,"thoughtsTokenCount":1}}}` + "\n\n"
	for _, tc := range []struct {
		name, sse string
		chat      bool
		buffered  bool
		failover  bool
	}{
		{name: "chat_streaming", sse: sse, chat: true},
		{name: "responses_streaming", sse: sse},
		{name: "chat_trailing_usage", sse: usageLess + trailingUsage, chat: true},
		{name: "responses_trailing_usage", sse: usageLess + trailingUsage},
		{name: "error_before_max_tokens", sse: inBandError + sse, failover: true},
		{name: "error_after_max_tokens", sse: sse + inBandError, chat: true, failover: true},
		{name: "missing_usage", sse: usageLess, failover: true},
		{name: "chat_buffered", sse: sse, chat: true, buffered: true},
		{name: "responses_buffered", sse: sse, buffered: true},
		{name: "chat_empty_stop_still_fails_over", sse: strings.Replace(sse, "MAX_TOKENS", "STOP", 1), chat: true, failover: true},
		{name: "responses_empty_stop_still_fails_over", sse: strings.Replace(sse, "MAX_TOKENS", "STOP", 1), failover: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newAntigravityCompatContext(http.MethodPost, "/", nil)
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(tc.sse)),
			}
			var result *antigravityStreamResult
			var err error
			switch {
			case tc.chat && tc.buffered:
				result, err = svc.handleChatCompletionsNonStreamingFromAntigravity(c, resp, time.Now(), model)
			case tc.chat:
				result, err = svc.handleChatCompletionsStreamingFromAntigravity(c, resp, time.Now(), model, true)
			case tc.buffered:
				result, err = svc.handleResponsesNonStreamingFromAntigravity(c, resp, time.Now(), model)
			default:
				result, err = svc.handleResponsesStreamingFromAntigravity(c, resp, time.Now(), model)
			}
			out := rec.Body.String()
			if tc.failover {
				var failover *UpstreamFailoverError
				require.ErrorAs(t, err, &failover)
				require.True(t, failover.RetryableOnSameAccount)
				require.Empty(t, out)
				return
			}
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.NotNil(t, result)
			require.Equal(t, 8, result.usage.InputTokens)
			require.Equal(t, 1, result.usage.OutputTokens)
			if !tc.buffered {
				require.Nil(t, result.firstTokenMs)
			}
			if tc.chat {
				require.Contains(t, out, `"finish_reason":"length"`)
				require.Contains(t, out, `"completion_tokens":1`)
				if !tc.buffered {
					require.True(t, strings.HasSuffix(out, "data: [DONE]\n\n"), out)
				}
			} else {
				require.Contains(t, out, `"reason":"max_output_tokens"`)
				if !tc.buffered {
					require.Equal(t, 1, strings.Count(out, "event: response.incomplete\n"))
				}
				require.Contains(t, out, `"output_tokens":1`)
			}
		})
	}
}

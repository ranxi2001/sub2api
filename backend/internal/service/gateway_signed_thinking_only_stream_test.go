//go:build unit

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 5.x 型号思考显示默认为 omitted；max_tokens 被思考耗尽时，官方流只有一个文字为空的
// thinking 块、一个 signature_delta，stop_reason=max_tokens。这是合法的完整回答。
func signedThinkingOnlyFrames(t *testing.T, signature string) []string {
	t.Helper()
	frame := func(event map[string]any) string {
		payload, err := json.Marshal(event)
		require.NoError(t, err)
		return "event: " + event["type"].(string) + "\ndata: " + string(payload) + "\n\n"
	}
	frames := []string{
		frame(map[string]any{"type": "message_start", "message": map[string]any{
			"id": "msg_signed_thinking_only", "type": "message", "role": "assistant", "model": "claude-haiku-5-5",
			"content": []any{}, "usage": map[string]any{"input_tokens": 69, "output_tokens": 1},
		}}),
		frame(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}}),
		frame(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": ""}}),
	}
	if signature != "" {
		frames = append(frames, frame(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "signature_delta", "signature": signature}}))
	}
	return append(frames,
		frame(map[string]any{"type": "content_block_stop", "index": 0}),
		frame(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "max_tokens", "stop_sequence": nil},
			"usage": map[string]any{"input_tokens": 69, "output_tokens": 1024, "output_tokens_details": map[string]any{"thinking_tokens": 1024}}}),
		frame(map[string]any{"type": "message_stop"}),
	)
}

func observeAnthropicFrames(t *testing.T, frames []string) *anthropicCompatStream {
	t.Helper()
	st := &anthropicCompatStream{}
	for _, f := range frames {
		var payload string
		for _, line := range strings.Split(f, "\n") {
			if strings.HasPrefix(line, "data: ") {
				payload = strings.TrimPrefix(line, "data: ")
			}
		}
		var event apicompat.AnthropicStreamEvent
		require.NoError(t, json.Unmarshal([]byte(payload), &event))
		st.observe(&event, payload)
	}
	st.readErr = io.EOF
	return st
}

func TestAnthropicCompatStreamSignedThinkingOnlyIsComplete(t *testing.T) {
	st := observeAnthropicFrames(t, signedThinkingOnlyFrames(t, "EqQBCkYIBxgCKkDsignature"))
	require.Nil(t, st.failure())
	require.False(t, st.semanticContent, "a signature is not visible content and must not start first-token timing")
}

func TestAnthropicCompatStreamUnsignedEmptyThinkingStillFails(t *testing.T) {
	st := observeAnthropicFrames(t, signedThinkingOnlyFrames(t, ""))
	failure := st.failure()
	require.NotNil(t, failure)
	require.Equal(t, "upstream stream ended without semantic content", failure.message)
}

func TestAnthropicCompatStreamSignedThinkingBlockInMessageIsComplete(t *testing.T) {
	st := &anthropicCompatStream{sawMessageStart: true, sawTerminal: true, inputUsageSeen: true, outputUsageSeen: true, readErr: io.EOF}
	st.observeContent(apicompat.AnthropicContentBlock{Type: "thinking", Signature: "EqQBCkYIBxgCKkDsignature"})
	require.Nil(t, st.failure())
	st = &anthropicCompatStream{sawMessageStart: true, sawTerminal: true, inputUsageSeen: true, outputUsageSeen: true, readErr: io.EOF}
	st.observeContent(apicompat.AnthropicContentBlock{Type: "thinking"})
	require.NotNil(t, st.failure())
}

func TestGatewayStreamsSignedThinkingOnlyResponse(t *testing.T) {
	for _, mode := range []string{"native", "apikey_passthrough"} {
		t.Run(mode, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
			svc := newMinimalGatewayService()
			body := io.NopCloser(strings.NewReader(strings.Join(signedThinkingOnlyFrames(t, "EqQBCkYIBxgCKkDsignature"), "")))
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body}

			var (
				result *streamingResult
				err    error
			)
			if mode == "native" {
				result, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "claude-haiku-5-5", "claude-haiku-5-5", false)
			} else {
				result, err = svc.handleStreamingResponseAnthropicAPIKeyPassthrough(c.Request.Context(), resp, c, account, time.Now(), "claude-haiku-5-5")
			}
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, 69, result.usage.InputTokens)
			require.Equal(t, 1024, result.usage.OutputTokens)
			out := rec.Body.String()
			require.Contains(t, out, `"signature_delta"`)
			require.Contains(t, out, `"stop_reason":"max_tokens"`)
			require.Contains(t, out, "event: message_stop")
			require.NotContains(t, out, "without semantic content")
		})
	}
}

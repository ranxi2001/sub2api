//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type toolMarkupReaderHarness struct {
	svc     *GatewayService
	c       *gin.Context
	account *Account
	mode    string
}

func newToolMarkupReaderHarness(mode string, writer http.ResponseWriter) *toolMarkupReaderHarness {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(writer)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	// Exercise the normal reader's block-indexed noop keepalive alternative.
	c.Request.Header.Set("User-Agent", "claude-cli/2.1.332 (external, cli)")
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	setAnthropicToolMarkupScope(c, account, "claude-opus-5-5", []byte(toolMarkupRequest))
	return &toolMarkupReaderHarness{svc: newMinimalGatewayService(), c: c, account: account, mode: mode}
}

func (h *toolMarkupReaderHarness) run(body io.ReadCloser) (*streamingResult, error) {
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body}
	ctx := h.c.Request.Context()
	if h.mode == "native" {
		return h.svc.handleStreamingResponse(ctx, resp, h.c, h.account, time.Now(), "claude-opus-5-5", "claude-opus-5-5", false)
	}
	return h.svc.handleStreamingResponseAnthropicAPIKeyPassthrough(ctx, resp, h.c, h.account, time.Now(), "claude-opus-5-5")
}

func toolMarkupReaderFrame(t *testing.T, event map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(event)
	require.NoError(t, err)
	return "event: " + event["type"].(string) + "\ndata: " + string(payload) + "\n\n"
}

func toolMarkupReaderPrefix(t *testing.T, phase string) string {
	t.Helper()
	text := "<tool_"
	if phase == "rejected" {
		text = toolMarkupFixture
	}
	return toolMarkupReaderFrame(t, map[string]any{"type": "message_start", "message": map[string]any{
		"id": "msg_delivery", "model": "claude-opus-5-5", "content": []any{}, "usage": map[string]any{"input_tokens": 2, "output_tokens": 0},
	}}) + toolMarkupReaderFrame(t, toolMarkupEvent("content_block_start", 0, map[string]any{"type": "text", "text": ""})) +
		toolMarkupReaderFrame(t, toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "text_delta", "text": text}))
}

func toolMarkupReaderEnding(t *testing.T) string {
	t.Helper()
	return toolMarkupReaderFrame(t, toolMarkupEvent("content_block_stop", 0, nil)) +
		toolMarkupReaderFrame(t, map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": 2935}}) +
		toolMarkupReaderFrame(t, map[string]any{"type": "message_stop"})
}

type toolMarkupObservedBody struct {
	io.ReadCloser
	once   sync.Once
	closed chan struct{}
}

func (b *toolMarkupObservedBody) Close() error {
	b.once.Do(func() {
		_ = b.ReadCloser.Close()
		close(b.closed)
	})
	return nil
}

func requireToolMarkupBodyClosed(t *testing.T, body *toolMarkupObservedBody) {
	t.Helper()
	select {
	case <-body.closed:
	default:
		t.Fatal("reader must close the upstream body")
	}
}

func requireToolMarkupNoReplay(t *testing.T, err error) {
	t.Helper()
	var replay *UpstreamFailoverError
	require.False(t, errors.As(err, &replay), "held content and delivery failures must not request failover")
}

// Only the selected error frame fails. Earlier Writes and Flushes succeed.
type toolMarkupErrorDeliveryWriter struct {
	*httptest.ResponseRecorder
	fault                           string
	errorType                       string
	failed                          bool
	errorWrites, writesAfterFailure int
	flushesAfterFailure             int
	pings                           chan struct{}
}

func (w *toolMarkupErrorDeliveryWriter) errorMarker() string {
	if w.errorType != "" {
		return w.errorType
	}
	return anthropicToolMarkupErrorType
}

func (w *toolMarkupErrorDeliveryWriter) Write(p []byte) (int, error) {
	if w.failed {
		w.writesAfterFailure++
	}
	if strings.Contains(string(p), w.errorMarker()) {
		w.errorWrites++
		if w.fault == "write" {
			w.failed = true
			return 0, io.ErrClosedPipe
		}
	}
	n, err := w.ResponseRecorder.Write(p)
	if strings.HasPrefix(string(p), "event: ping\n") {
		select {
		case w.pings <- struct{}{}:
		default:
		}
	}
	return n, err
}

func (w *toolMarkupErrorDeliveryWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *toolMarkupErrorDeliveryWriter) FlushError() error {
	if w.failed {
		w.flushesAfterFailure++
		return io.ErrClosedPipe
	}
	if w.fault == "flush" && strings.Contains(w.Body.String(), w.errorMarker()) {
		w.failed = true
		return io.ErrClosedPipe
	}
	w.ResponseRecorder.Flush()
	return nil
}

func (w *toolMarkupErrorDeliveryWriter) Flush() { _ = w.FlushError() }

// FlushError is a middleware lifecycle boundary, even though Flush is promoted.
type toolMarkupFlushBoundary struct {
	gin.ResponseWriter
	writer          *toolMarkupErrorDeliveryWriter
	errorFlushCalls int
}

func (w *toolMarkupFlushBoundary) FlushError() error {
	if strings.Contains(w.writer.Body.String(), anthropicToolMarkupErrorType) {
		w.errorFlushCalls++
	}
	return FlushGatewayResponse(w.ResponseWriter)
}

func TestAnthropicToolMarkupGuardTerminalDeliveryFailure(t *testing.T) {
	for _, mode := range []string{"native", "passthrough"} {
		for _, fault := range []string{"write", "flush"} {
			t.Run(mode+"/"+fault, func(t *testing.T) {
				writer := &toolMarkupErrorDeliveryWriter{ResponseRecorder: httptest.NewRecorder(), fault: fault}
				h := newToolMarkupReaderHarness(mode, writer)
				boundary := &toolMarkupFlushBoundary{ResponseWriter: h.c.Writer, writer: writer}
				h.c.Writer = boundary
				body := &toolMarkupObservedBody{ReadCloser: io.NopCloser(strings.NewReader(toolMarkupReaderPrefix(t, "rejected") + toolMarkupReaderEnding(t))), closed: make(chan struct{})}
				result, err := h.run(body)
				require.ErrorIs(t, err, io.ErrClosedPipe)
				require.ErrorIs(t, err, errAnthropicToolCallMarkupAsText)
				requireToolMarkupNoReplay(t, err)
				require.NotNil(t, result)
				require.True(t, result.clientDisconnect)
				require.Equal(t, 2, result.usage.InputTokens)
				require.Equal(t, 2935, result.usage.OutputTokens)
				require.True(t, writer.failed)
				require.Equal(t, 1, writer.errorWrites, "one error delivery attempt")
				require.Zero(t, writer.writesAfterFailure)
				require.Zero(t, writer.flushesAfterFailure)
				require.NotContains(t, writer.Body.String(), "event: message_delta\n")
				require.NotContains(t, writer.Body.String(), "event: message_stop\n")
				if fault == "flush" {
					require.Equal(t, 1, boundary.errorFlushCalls)
					require.Equal(t, 1, strings.Count(writer.Body.String(), "event: error\n"))
				} else {
					require.Zero(t, boundary.errorFlushCalls, "do not flush after Write fails")
				}
				value, ok := h.c.Get(OpsStreamErrorKey)
				require.True(t, ok)
				failure, ok := value.(OpsStreamError)
				require.True(t, ok)
				require.True(t, failure.CountTowardsSLA)
				require.Equal(t, 502, failure.IntendedStatus)
				requireToolMarkupBodyClosed(t, body)
			})
		}
	}
}

func TestAnthropicToolMarkupGuardSafetyErrorSurvivesDeliveryFailure(t *testing.T) {
	for _, fault := range []string{"write", "flush"} {
		t.Run(fault, func(t *testing.T) {
			writer := &toolMarkupErrorDeliveryWriter{ResponseRecorder: httptest.NewRecorder(), fault: fault, errorType: "safety_error"}
			h := newToolMarkupReaderHarness("native", writer)
			wire := toolMarkupReaderPrefix(t, "rejected") + toolMarkupReaderFrame(t, map[string]any{
				"type": "error", "error": map[string]any{"type": "safety_error", "message": "synthetic rejection"},
			})
			body := &toolMarkupObservedBody{ReadCloser: io.NopCloser(strings.NewReader(wire)), closed: make(chan struct{})}
			result, err := h.run(body)
			require.ErrorIs(t, err, io.ErrClosedPipe)
			var semantic *sseStreamErrorEventError
			require.ErrorAs(t, err, &semantic, "Forward must still classify the upstream rejection")
			require.True(t, isAnthropicCompatSafetyRejection([]byte(semantic.RawData)))
			require.False(t, errors.Is(err, errAnthropicToolCallMarkupAsText))
			requireToolMarkupNoReplay(t, err)
			require.NotNil(t, result)
			require.True(t, result.clientDisconnect)
			require.Equal(t, 2, result.usage.InputTokens)
			require.Equal(t, 1, writer.errorWrites)
			require.Zero(t, writer.writesAfterFailure)
			require.Zero(t, writer.flushesAfterFailure)
			requireToolMarkupBodyClosed(t, body)
		})
	}
}

func TestAnthropicToolMarkupGuardKeepaliveAndCancellationWhileHeld(t *testing.T) {
	for _, mode := range []string{"native", "passthrough"} {
		for _, phase := range []string{"pending", "rejected"} {
			for _, cancelAfterPing := range []bool{false, true} {
				action := "finish"
				if cancelAfterPing {
					action = "cancel"
				}
				t.Run(mode+"/"+phase+"/"+action, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					writer := &toolMarkupErrorDeliveryWriter{ResponseRecorder: httptest.NewRecorder(), pings: make(chan struct{}, 1)}
					h := newToolMarkupReaderHarness(mode, writer)
					h.c.Request = h.c.Request.WithContext(ctx)
					h.svc.cfg.Gateway.StreamKeepaliveInterval = 1
					pr, pw := io.Pipe()
					defer func() { _ = pw.Close() }()
					body := &toolMarkupObservedBody{ReadCloser: pr, closed: make(chan struct{})}
					prefix, ending := toolMarkupReaderPrefix(t, phase), toolMarkupReaderEnding(t)
					if phase == "pending" {
						ending = toolMarkupReaderFrame(t, toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "text_delta", "text": "calls> is documentation"})) + ending
					}
					producer := make(chan error, 1)
					go func() {
						defer func() { _ = pw.Close() }()
						if _, err := io.WriteString(pw, prefix); err != nil {
							producer <- err
							return
						}
						select {
						case <-writer.pings:
							if cancelAfterPing {
								cancel()
								producer <- nil
								return
							}
							_, err := io.WriteString(pw, ending)
							producer <- err
						case <-ctx.Done():
							producer <- ctx.Err()
						}
					}()
					result, err := h.run(body)
					require.NoError(t, <-producer, "held content must not disable neutral keepalive")
					require.NotNil(t, result)
					require.Equal(t, 2, result.usage.InputTokens)
					requireToolMarkupNoReplay(t, err)
					beforePing, _, sawPing := strings.Cut(writer.Body.String(), "event: ping\n")
					require.True(t, sawPing)
					require.NotContains(t, beforePing, "event: content_block_start\n")
					require.NotContains(t, beforePing, "event: content_block_delta\n", "no noop delta for a held block")
					if cancelAfterPing {
						require.ErrorIs(t, err, context.Canceled)
						require.True(t, result.clientDisconnect)
						require.Zero(t, result.usage.OutputTokens)
						require.NotContains(t, writer.Body.String(), "event: error\n")
						require.NotContains(t, writer.Body.String(), "event: message_stop\n")
					} else {
						require.False(t, result.clientDisconnect)
						require.Equal(t, 2935, result.usage.OutputTokens)
						text, kinds, _ := toolMarkupOutput(t, writer.Body.String())
						if phase == "rejected" {
							require.ErrorIs(t, err, errAnthropicToolCallMarkupAsText)
							require.Empty(t, text)
							require.NotContains(t, kinds, "message_stop")
							require.Equal(t, 1, writer.errorWrites)
						} else {
							require.NoError(t, err)
							require.Equal(t, "<tool_calls> is documentation", text)
							require.Contains(t, kinds, "message_stop")
							require.Zero(t, writer.errorWrites)
						}
					}
					requireToolMarkupBodyClosed(t, body)
				})
			}
		}
	}
}

func TestAnthropicToolMarkupGuardPriorFailureWhileHeld(t *testing.T) {
	for _, mode := range []string{"native", "passthrough"} {
		for _, phase := range []string{"pending", "rejected"} {
			for _, cause := range []string{"upstream_error", "timeout"} {
				t.Run(mode+"/"+phase+"/"+cause, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					writer := httptest.NewRecorder()
					h := newToolMarkupReaderHarness(mode, writer)
					h.c.Request = h.c.Request.WithContext(ctx)
					prefix := toolMarkupReaderPrefix(t, phase)
					body := &toolMarkupObservedBody{closed: make(chan struct{})}
					producer := make(chan error, 1)
					wantType := "api_error"
					if cause == "timeout" {
						wantType = "stream_timeout"
						h.svc.cfg.Gateway.StreamDataIntervalTimeout = 1
						pr, pw := io.Pipe()
						defer func() { _ = pw.Close() }()
						body.ReadCloser = pr
						go func() {
							_, err := io.WriteString(pw, prefix)
							producer <- err
							<-body.closed
							_ = pw.Close()
						}()
					} else {
						body.ReadCloser = io.NopCloser(strings.NewReader(prefix + toolMarkupReaderFrame(t, map[string]any{"type": "error", "error": map[string]any{"type": wantType, "message": "synthetic upstream failure"}})))
						producer <- nil
					}
					result, err := h.run(body)
					require.NoError(t, <-producer)
					require.Error(t, err)
					require.False(t, errors.Is(err, errAnthropicToolCallMarkupAsText))
					requireToolMarkupNoReplay(t, err)
					require.NotNil(t, result)
					require.False(t, result.clientDisconnect)
					require.Equal(t, 2, result.usage.InputTokens)
					require.Contains(t, writer.Body.String(), wantType)
					require.NotContains(t, writer.Body.String(), anthropicToolMarkupErrorType)
					require.Equal(t, 1, strings.Count(writer.Body.String(), "event: error\n"))
					require.NotContains(t, writer.Body.String(), "event: message_stop\n")
					requireToolMarkupBodyClosed(t, body)
				})
			}
		}
	}
}

func TestAnthropicToolMarkupGuardEventNames(t *testing.T) {
	for _, mode := range []string{"native", "passthrough"} {
		for _, style := range []string{"canonical", "data_only", "message"} {
			for _, scenario := range []string{"markup", "ordinary", "no_tools"} {
				t.Run(mode+"/"+style+"/"+scenario, func(t *testing.T) {
					body, text := toolMarkupRequest, toolMarkupFixture
					if scenario == "ordinary" {
						text = "Explanation: " + text
					}
					if scenario == "no_tools" {
						body = `{"model":"claude-opus-5-5","max_tokens":1024}`
					}
					rec, _, result, err := runToolMarkupStream(t, mode, "", body, "end_turn", toolMarkupText(0, text[:6], text[6:]), true, style)
					requireToolMarkupNoReplay(t, err)
					gotText, kinds, _ := toolMarkupOutput(t, rec.Body.String())
					if scenario == "markup" {
						require.ErrorIs(t, err, errAnthropicToolCallMarkupAsText)
						require.NotNil(t, result)
						require.Equal(t, 2935, result.usage.OutputTokens)
						require.Empty(t, gotText)
						require.NotContains(t, kinds, "message_stop")
						require.Equal(t, 1, strings.Count(rec.Body.String(), "event: error\n"))
					} else {
						require.NoError(t, err)
						require.Equal(t, text, gotText)
						require.Contains(t, kinds, "message_stop")
						require.NotContains(t, kinds, "error")
					}
				})
			}
		}
		t.Run(mode+"/name_type_mismatch", func(t *testing.T) {
			rec, _, _, err := runToolMarkupStream(t, mode, "", toolMarkupRequest, "end_turn", toolMarkupText(0, toolMarkupFixture), true, "mismatch")
			require.Error(t, err)
			require.False(t, errors.Is(err, errAnthropicToolCallMarkupAsText))
			require.Contains(t, rec.Body.String(), "stream_protocol_error")
			require.NotContains(t, rec.Body.String(), "event: message_stop\n")
		})
	}
}

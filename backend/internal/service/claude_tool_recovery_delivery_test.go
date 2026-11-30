//go:build unit

package service

import (
	"bytes"
	"context"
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

type recoverySignalWriter struct {
	*httptest.ResponseRecorder
	ping  chan struct{}
	once  sync.Once
	fault string
}

func (w *recoverySignalWriter) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte(": claude-tool-recovery")) {
		if w.fault == "write" {
			return 0, io.ErrClosedPipe
		}
		w.once.Do(func() { close(w.ping) })
	}
	return w.ResponseRecorder.Write(p)
}
func (w *recoverySignalWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *recoverySignalWriter) FlushError() error {
	if w.fault == "flush" {
		return io.ErrClosedPipe
	}
	w.ResponseRecorder.Flush()
	return nil
}
func (w *recoverySignalWriter) Flush() { _ = w.FlushError() }

func TestClaudeToolRecoveryHoldKeepaliveCancel(t *testing.T) {
	for _, fault := range []string{"", "write", "flush"} {
		t.Run(fault, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			writer := &recoverySignalWriter{ResponseRecorder: httptest.NewRecorder(), ping: make(chan struct{}), fault: fault}
			c, _ := gin.CreateTestContext(writer)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil).WithContext(ctx)
			r, w := io.Pipe()
			defer func() { _ = w.Close() }()
			closed := make(chan struct{})
			source := &toolMarkupObservedBody{ReadCloser: r, closed: closed}
			resp := &http.Response{StatusCode: 200, Body: source}
			go func() {
				if _, err := io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_hold\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":11,\"output_tokens\":0}}}\n\n"); err != nil {
					return
				}
				if fault == "" {
					select {
					case <-writer.ping:
						cancel()
					case <-closed:
					}
				}
			}()
			attempts := 0
			_, result, err := prepareClaudeToolRecoveryWithLimits(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), resp, func(context.Context) (*http.Response, error) { attempts++; return nil, errors.New("must not retry") }, time.Second, 10*time.Millisecond)
			require.Error(t, err)
			require.NotNil(t, result)
			require.True(t, result.clientDisconnect)
			require.Equal(t, 11, result.usage.InputTokens)
			require.Zero(t, attempts)
			if fault != "" {
				require.ErrorIs(t, err, io.ErrClosedPipe)
			} else {
				require.ErrorIs(t, err, context.Canceled)
				require.Contains(t, writer.Body.String(), ": claude-tool-recovery")
			}
			require.NotContains(t, writer.Body.String(), "event: message_start")
			require.NotContains(t, writer.Body.String(), "event: message_stop")
			select {
			case <-closed:
			default:
				t.Fatal("body not closed")
			}
		})
	}
}

func TestClaudeToolRecoveryTerminalDeliveryFailure(t *testing.T) {
	for _, fault := range []string{"write", "flush"} {
		t.Run(fault, func(t *testing.T) {
			writer := &toolMarkupErrorDeliveryWriter{ResponseRecorder: httptest.NewRecorder(), fault: fault}
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			bad := recoveryTestSSE(t, "text", "msg_bad", toolMarkupFixture, "end_turn", 2935)
			response := func() *http.Response {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(bad))}
			}
			attempts := 0
			_, result, err := prepareClaudeToolRecovery(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), response(), func(context.Context) (*http.Response, error) { attempts++; return response(), nil })
			require.ErrorIs(t, err, errClaudeRecoveryProtocol)
			require.ErrorIs(t, err, io.ErrClosedPipe)
			require.Equal(t, 1, attempts)
			require.True(t, result.clientDisconnect)
			require.Equal(t, 2935, result.usage.OutputTokens)
			require.Equal(t, 1, writer.errorWrites)
			require.Zero(t, writer.writesAfterFailure)
			require.Zero(t, writer.flushesAfterFailure)
		})
	}
}

func TestClaudeToolRecoveryLimitsReleaseExactBytes(t *testing.T) {
	for _, which := range []string{"size", "time", "native", "error", "alias"} {
		t.Run(which, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			wire := recoveryTestSSE(t, "text", "msg_release", "ordinary text", "end_turn", 3)
			var source io.ReadCloser = io.NopCloser(strings.NewReader(wire))
			hold := time.Second
			if which == "size" {
				wire = ": " + strings.Repeat("x", claudeRecoveryLimit+1) + "\n\n" + wire
				source = io.NopCloser(strings.NewReader(wire))
			}
			if which == "native" {
				wire = recoveryTestSSE(t, "native", "msg_native", "", "tool_use", 3)
				source = io.NopCloser(strings.NewReader(wire))
			}
			if which == "error" {
				wire = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"safety_error\",\"message\":\"synthetic rejection\"}}\n\n"
				source = io.NopCloser(strings.NewReader(wire))
			}
			if which == "alias" {
				wire = strings.ReplaceAll(recoveryTestSSE(t, "text", "msg_alias", recoveryTestGood, "end_turn", 3), "event: content_block_delta", "event: message")
				source = io.NopCloser(strings.NewReader(wire))
			}
			if which == "time" {
				hold = 10 * time.Millisecond
				r, w := io.Pipe()
				source = r
				go func() {
					defer func() { _ = w.Close() }()
					time.Sleep(30 * time.Millisecond)
					_, _ = io.WriteString(w, wire)
				}()
			}
			calls := 0
			resp := &http.Response{StatusCode: 200, Body: source}
			out, _, err := prepareClaudeToolRecoveryWithLimits(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), resp, func(context.Context) (*http.Response, error) { calls++; return nil, nil }, hold, time.Second)
			require.NoError(t, err)
			data, err := io.ReadAll(out.Body)
			require.NoError(t, err)
			require.NoError(t, out.Body.Close())
			require.Zero(t, calls)
			if which == "alias" {
				_, _, n := toolMarkupOutput(t, string(data))
				require.Equal(t, 1, n)
			} else {
				require.Equal(t, wire, string(data))
			}
		})
	}
}

func TestClaudeToolRecoveryDoesNotRetryAfterDelivery(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	_, err := io.WriteString(c.Writer, "event: message_start\n\n")
	require.NoError(t, err)
	wire := recoveryTestSSE(t, "text", "msg_bad", toolMarkupFixture, "end_turn", 20)
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire))}
	calls := 0
	out, _, err := prepareClaudeToolRecovery(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), resp, func(context.Context) (*http.Response, error) { calls++; return nil, nil })
	require.NoError(t, err)
	require.Same(t, resp, out)
	require.Zero(t, calls)
	require.NoError(t, out.Body.Close())
}

func TestClaudeToolRecoveryIdleAndTruncation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	resp := &http.Response{StatusCode: 200, Body: r}
	attempts := 0
	_, result, err := prepareClaudeToolRecoveryWithLimits(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), resp, func(context.Context) (*http.Response, error) { attempts++; return nil, nil }, time.Second, time.Second, 10*time.Millisecond)
	require.ErrorIs(t, err, errAnthropicNativeStreamIdle)
	require.NotNil(t, result)
	require.False(t, result.clientDisconnect)
	require.Zero(t, attempts)

	// No usable usage/terminal proof: passthrough the same bytes, never recover.
	wire := recoveryTestSSE(t, "text", "msg_no_usage", recoveryTestGood, "end_turn", 20)
	wire = strings.ReplaceAll(wire, `"output_tokens":20`, `"other_tokens":20`)
	rec := httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	resp = &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire))}
	resp, _, err = prepareClaudeToolRecovery(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), resp, nil)
	require.NoError(t, err)
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, wire, string(data))
}

func TestClaudeToolRecoveryRefusesSemanticErrorAndMixedCalls(t *testing.T) {
	for _, kind := range []string{"error", "mixed"} {
		t.Run(kind, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			wire := recoveryTestSSE(t, "text", "msg_bad", toolMarkupFixture, "end_turn", 20)
			terminal := strings.Index(wire, "event: message_delta")
			if kind == "error" {
				wire = wire[:terminal] + "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"safety_error\",\"message\":\"synthetic\"}}\n\n"
			} else {
				var out strings.Builder
				for _, e := range toolMarkupNative() {
					e["index"] = 3
					require.NoError(t, writeClaudeRecoveryEvent(&out, e))
				}
				wire = wire[:terminal] + out.String() + wire[terminal:]
			}
			attempts := 0
			resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire))}
			resp, _, err := prepareClaudeToolRecovery(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), resp, func(context.Context) (*http.Response, error) { attempts++; return nil, nil })
			require.NoError(t, err)
			data, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Zero(t, attempts)
			require.Equal(t, wire, string(data))
		})
	}
}

func TestClaudeToolRecoveryResendHeaderWaitKeepalive(t *testing.T) {
	for _, fault := range []string{"", "write", "flush"} {
		t.Run(fault, func(t *testing.T) {
			writer := &recoverySignalWriter{ResponseRecorder: httptest.NewRecorder(), ping: make(chan struct{}), fault: fault}
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			bad := recoveryTestSSE(t, "text", "msg_bad", toolMarkupFixture, "end_turn", 20)
			good := recoveryTestSSE(t, "native", "msg_good", "", "tool_use", 4)
			attempts := 0
			resend := func(ctx context.Context) (*http.Response, error) {
				attempts++
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-writer.ping:
				}
				if fault == "flush" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(good))}, nil
			}
			resp, result, err := prepareClaudeToolRecoveryWithLimits(context.Background(), c, claudeTextRecoveryTestAccount(), []byte(recoveryTestWire), &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(bad))}, resend, time.Second, 10*time.Millisecond)
			require.Equal(t, 1, attempts)
			if fault == "" {
				require.NoError(t, err)
				require.Contains(t, writer.Body.String(), ": claude-tool-recovery")
				data, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				require.NoError(t, resp.Body.Close())
				require.Equal(t, good, string(data))
			} else {
				require.ErrorIs(t, err, io.ErrClosedPipe)
				require.True(t, result.clientDisconnect)
			}
		})
	}
}

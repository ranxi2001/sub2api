//go:build unit && recoverydisplay

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func recoveryDisplayErrorPayload(t *testing.T, event string, sequence int, output bool) []byte {
	t.Helper()
	response := map[string]any{
		"id": "resp-display-error", "status": strings.TrimPrefix(event, "response."),
		"error":              map[string]any{"type": "invalid_request_error", "code": "content_policy", "message": "fixture error " + openAIRecoveryDisplayNotices[0]},
		"incomplete_details": map[string]any{"reason": "max_output_tokens"},
		"usage":              map[string]any{"input_tokens": 11, "output_tokens": 7, "total_tokens": 18},
		"output":             []any{},
	}
	if output {
		response["output"] = []any{
			map[string]any{"type": "message", "id": "msg-display", "role": "assistant", "content": []any{
				map[string]any{"type": "output_text", "text": "retained answer " + openAIRecoveryDisplayNotices[0] + "tail"},
			}},
			map[string]any{"type": "reasoning", "id": "reason-display", "encrypted_content": openAIRecoveryDisplayNotices[0],
				"summary": []any{map[string]any{"type": "summary_text", "text": openAIRecoveryDisplayNotices[1] + "retained summary"}},
				"content": []any{map[string]any{"type": "reasoning_text", "text": openAIRecoveryDisplayNotices[3] + "retained reasoning"}},
			},
			map[string]any{"type": "function_call", "call_id": "call-display", "name": "fixture", "arguments": openAIRecoveryDisplayNotices[0]},
			map[string]any{"type": "function_call_output", "call_id": "call-display", "output": openAIRecoveryDisplayNotices[0]},
		}
	}
	raw, err := json.Marshal(map[string]any{"type": event, "sequence_number": sequence, "response": response})
	require.NoError(t, err)
	return raw
}

func forwardRecoveryDisplayError(t *testing.T, wire string) (*OpenAIForwardResult, *httptest.ResponseRecorder, error) {
	t.Helper()
	resp := newStreamLineageSSEResponse(wire)
	resp.Header.Set("x-request-id", "req-display-error")
	upstream := &httpUpstreamSequenceRecorder{responses: []*http.Response{resp}}
	svc := newStreamLineageHTTPService(upstream)
	c, rec := newStreamLineageTestContext("display-error")
	account := newStreamLineageHTTPAccount()
	account.Extra = map[string]any{"openai_passthrough": true, "openai_apikey_responses_websockets_v2_mode": "off"}
	body := []byte(`{"model":"gpt-5.1","input":"fixture task","stream":true}`)
	result, err := svc.Forward(context.Background(), c, account, body)
	require.Equal(t, 1, upstream.callCount, "display changes cannot replay a sent generation")
	require.JSONEq(t, string(body), string(upstream.bodies[0]), "display filtering cannot rewrite the upstream request")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "req-display-error", rec.Header().Get("x-request-id"))
	// Forward preserves its existing nil-result contract on a failed stream;
	// the reader-level failure tests below check its drained usage separately.
	if result != nil {
		require.Equal(t, 11, result.Usage.InputTokens)
		require.Equal(t, 7, result.Usage.OutputTokens)
		require.Equal(t, "resp-display-error", result.ResponseID)
	} else {
		require.Error(t, err)
	}
	var failover *UpstreamFailoverError
	require.False(t, errors.As(err, &failover), "already visible output cannot authorize account failover")
	return result, rec, err
}

func TestOpenAIRecoveryDisplayActualHTTPErrorSequence(t *testing.T) {
	for _, event := range []string{"response.incomplete", "response.failed"} {
		for _, mode := range []string{"established_offset", "pending_prefix", "offset_and_pending"} {
			t.Run(event+"/"+mode, func(t *testing.T) {
				var wire strings.Builder
				sequence, extra := 0, 0
				wantText := map[string]string{}
				addDelta := func(id string) {
					text := "retained " + id + " Historical rea"
					wantText[id] = text
					fmt.Fprintf(&wire, "event: response.output_text.delta\ndata: %s\n\n", recoveryDisplayDelta("response.output_text.delta", id, text, sequence))
					sequence++
					extra++
				}
				if mode != "pending_prefix" {
					for _, id := range []string{"a", "b"} {
						addDelta(id)
						done, err := json.Marshal(map[string]any{"type": "response.output_text.done", "item_id": id, "output_index": 0, "content_index": 0, "text": wantText[id], "sequence_number": sequence})
						require.NoError(t, err)
						fmt.Fprintf(&wire, "event: response.output_text.done\ndata: %s\n\n", done)
						sequence++
					}
				}
				if mode != "established_offset" {
					addDelta("c")
					addDelta("d")
				}
				terminal := recoveryDisplayErrorPayload(t, event, sequence, false)
				fmt.Fprintf(&wire, "event: %s\ndata: %s\n\n", event, terminal)
				_, rec, err := forwardRecoveryDisplayError(t, wire.String())
				if event == "response.failed" {
					require.ErrorContains(t, err, "upstream response failed")
				} else {
					require.NoError(t, err)
				}
				var sequences []int64
				gotText := map[string]string{}
				var terminals [][]byte
				forEachOpenAISSEFrame(rec.Body.String(), func(kind string, payload []byte) {
					require.True(t, gjson.GetBytes(payload, "sequence_number").Exists(), "RECOVERY_DISPLAY_SEQUENCE: every generated delta needs a sequence")
					sequences = append(sequences, gjson.GetBytes(payload, "sequence_number").Int())
					if kind == "response.output_text.delta" {
						gotText[gjson.GetBytes(payload, "item_id").String()] += gjson.GetBytes(payload, "delta").String()
					}
					if kind == event {
						terminals = append(terminals, append([]byte(nil), payload...))
					}
				})
				wantSequences := make([]int64, sequence+extra+1)
				for i := range wantSequences {
					wantSequences[i] = int64(i)
				}
				require.Equal(t, wantSequences, sequences, "RECOVERY_DISPLAY_SEQUENCE: preserve the complete monotonic event sequence")
				require.Equal(t, wantText, gotText)
				require.Len(t, terminals, 1)
				for _, path := range []string{"response.id", "response.status", "response.error"} {
					require.Equal(t, gjson.GetBytes(terminal, path).Raw, gjson.GetBytes(terminals[0], path).Raw, path)
				}
				if event == "response.incomplete" {
					require.Equal(t, gjson.GetBytes(terminal, "response").Raw, gjson.GetBytes(terminals[0], "response").Raw)
				} else {
					require.False(t, gjson.GetBytes(terminals[0], "response.usage").Exists(), "retain the existing failed-event safety sanitizer")
				}
			})
		}
	}
}

func TestOpenAIRecoveryDisplayActualHTTPErrorTerminalOutput(t *testing.T) {
	for _, event := range []string{"response.incomplete", "response.failed"} {
		t.Run(event, func(t *testing.T) {
			terminal := recoveryDisplayErrorPayload(t, event, 1, true)
			wire := fmt.Sprintf("event: response.output_text.delta\ndata: %s\n\nevent: %s\ndata: %s\n\n",
				recoveryDisplayDelta("response.output_text.delta", "msg-display", "retained answer "+openAIRecoveryDisplayNotices[0]+"tail", 0), event, terminal)
			_, rec, err := forwardRecoveryDisplayError(t, wire)
			if event == "response.failed" {
				require.ErrorContains(t, err, "upstream response failed")
			} else {
				require.NoError(t, err)
			}
			var frames [][]byte
			forEachOpenAISSEFrame(rec.Body.String(), func(_ string, payload []byte) { frames = append(frames, append([]byte(nil), payload...)) })
			require.Len(t, frames, 2)
			require.Equal(t, "retained answer tail", gjson.GetBytes(frames[0], "delta").String())
			last := frames[1]
			for _, path := range []string{"type", "sequence_number", "response.id", "response.status", "response.error"} {
				require.Equal(t, gjson.GetBytes(terminal, path).Raw, gjson.GetBytes(last, path).Raw, path)
			}
			if event == "response.failed" {
				// The upstream reader intentionally strips these fields before
				// presentation. Keep that security contract; do not restore them.
				for _, path := range []string{"response.output", "response.usage", "response.incomplete_details"} {
					require.False(t, gjson.GetBytes(last, path).Exists(), path)
				}
				return
			}
			require.Equal(t, "retained answer tail", gjson.GetBytes(last, "response.output.0.content.0.text").String(), "RECOVERY_DISPLAY_TERMINAL_TEXT: terminal assistant text must be cleaned")
			require.Equal(t, "retained summary", gjson.GetBytes(last, "response.output.1.summary.0.text").String())
			require.Equal(t, "retained reasoning", gjson.GetBytes(last, "response.output.1.content.0.text").String())
			for _, path := range []string{"response.usage", "response.incomplete_details", "response.output.0.id", "response.output.1.id", "response.output.1.encrypted_content", "response.output.2", "response.output.3"} {
				require.Equal(t, gjson.GetBytes(terminal, path).Raw, gjson.GetBytes(last, path).Raw, path)
			}
		})
	}
}

// The Codex passthrough reader deliberately suppresses bare error events in
// favor of an authoritative response.failed. Exercise the writer's error header
// directly as well, including a fragmented data line after a complete header.
func TestOpenAIRecoveryDisplayErrorLineFragments(t *testing.T) {
	for _, event := range []string{"response.incomplete", "response.failed", "error"} {
		t.Run(event, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			writer := &openAIRecoveryDisplayWriter{ResponseWriter: c.Writer, preserveLineWrites: true}
			_, err := fmt.Fprintf(writer, "data: %s\n\n", recoveryDisplayDelta("response.output_text.delta", "item", "summary Historical rea", 0))
			require.NoError(t, err)
			_, err = fmt.Fprintf(writer, "event: %s\r\n", event)
			require.NoError(t, err)
			terminal := recoveryDisplayErrorPayload(t, event, 1, true)
			for _, b := range []byte("data: " + string(terminal) + "\r\n\r\n") {
				_, err = writer.Write([]byte{b})
				require.NoError(t, err)
			}
			writer.finish()
			var frames [][]byte
			forEachOpenAISSEFrame(rec.Body.String(), func(_ string, payload []byte) { frames = append(frames, append([]byte(nil), payload...)) })
			require.Len(t, frames, 3)
			for i, frame := range frames {
				require.True(t, gjson.GetBytes(frame, "sequence_number").Exists())
				require.EqualValues(t, i, gjson.GetBytes(frame, "sequence_number").Int())
			}
			require.Equal(t, "Historical rea", gjson.GetBytes(frames[1], "delta").String())
			require.Equal(t, event, gjson.GetBytes(frames[2], "type").String())
			require.Equal(t, "retained answer tail", gjson.GetBytes(frames[2], "response.output.0.content.0.text").String())
			require.Equal(t, gjson.GetBytes(terminal, "response.error").Raw, gjson.GetBytes(frames[2], "response.error").Raw)
		})
	}
}

type recoveryDisplayBoundaryWriter struct {
	gin.ResponseWriter
	event           string
	failure         string
	terminal        bool
	writes          []string
	failedWrites    int
	terminalFlushes int
}

func (w *recoveryDisplayBoundaryWriter) Write(p []byte) (int, error) {
	line := string(p)
	w.writes = append(w.writes, line)
	stage := ""
	if line == "event: "+w.event+"\n" {
		w.terminal = true
		stage = "header"
	} else if w.terminal && strings.HasPrefix(line, "data:") {
		stage = "data"
	} else if w.terminal && line == "\n" {
		stage = "blank"
	}
	if stage != "" && (w.failure == stage || w.failure == stage+"_short") {
		w.failedWrites++
		if strings.HasSuffix(w.failure, "_short") {
			return 0, nil
		}
		return 0, io.ErrClosedPipe
	}
	return w.ResponseWriter.Write(p)
}

func (w *recoveryDisplayBoundaryWriter) FlushError() error {
	if w.terminal {
		w.terminalFlushes++
		if w.failure == "flush" {
			return io.ErrClosedPipe
		}
	}
	return FlushGatewayResponse(w.ResponseWriter)
}

func TestOpenAIRecoveryDisplayActualHTTPErrorWriteBoundaries(t *testing.T) {
	for _, event := range []string{"response.failed", "response.incomplete"} {
		for _, failure := range []string{"success", "header", "data", "blank", "data_short", "blank_short", "flush"} {
			t.Run(event+"/"+failure, func(t *testing.T) {
				c, rec := newStreamLineageTestContext("display-error-boundary")
				writer := &recoveryDisplayBoundaryWriter{ResponseWriter: c.Writer, event: event, failure: failure}
				c.Writer = writer
				terminal := recoveryDisplayErrorPayload(t, event, 1, true)
				wire := fmt.Sprintf("event: response.output_text.delta\ndata: %s\n\nevent: %s\ndata: %s\n\n",
					recoveryDisplayDelta("response.output_text.delta", "item", "summary Historical rea", 0), event, terminal)
				svc := newStreamLineageHTTPService(nil)
				result, err := svc.handleStreamingResponsePassthrough(context.Background(), newStreamLineageSSEResponse(wire), c, newStreamLineageHTTPAccount(), time.Now(), "", "")
				if event == "response.failed" {
					require.ErrorContains(t, err, "upstream response failed")
				} else {
					require.NoError(t, err)
				}
				var replay *UpstreamFailoverError
				require.False(t, errors.As(err, &replay))
				require.NotNil(t, result)
				require.Equal(t, failure != "success", result.clientDisconnect)
				require.Equal(t, 11, result.usage.InputTokens, "a downstream failure must still drain upstream usage")
				require.Equal(t, 7, result.usage.OutputTokens)
				require.Equal(t, "resp-display-error", result.responseID)
				require.Equal(t, event == "response.failed" && failure == "success", HasOpsUpstreamSSETerminal(c))
				var terminalWrites []string
				for _, line := range writer.writes {
					if len(terminalWrites) > 0 || line == "event: "+event+"\n" {
						terminalWrites = append(terminalWrites, line)
					}
				}
				wantWrites := 3
				if failure == "header" {
					wantWrites = 1
				} else if failure == "data" || failure == "data_short" {
					wantWrites = 2
				}
				require.Len(t, terminalWrites, wantWrites, "header, data and blank remain independent physical writes; cleanup cannot retry")
				require.Equal(t, "event: "+event+"\n", terminalWrites[0])
				if failure == "header" {
					require.NotContains(t, rec.Body.String(), `"type":"response.failed"`)
					require.NotContains(t, rec.Body.String(), `"type":"response.incomplete"`)
				}
				if wantWrites == 3 {
					require.Equal(t, "\n", terminalWrites[2])
				}
				if failure == "success" || failure == "flush" {
					require.Equal(t, 1, writer.terminalFlushes)
					require.Zero(t, writer.failedWrites)
				} else {
					require.Zero(t, writer.terminalFlushes, "a failed write cannot be flushed as a delivered event")
					require.Equal(t, 1, writer.failedWrites)
				}
			})
		}
	}
}

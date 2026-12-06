//go:build unit && recoverydisplay

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func recoveryDisplayDelta(kind, id, text string, sequence int) []byte {
	data, _ := json.Marshal(map[string]any{"type": kind, "item_id": id, "output_index": 0, "content_index": 0, "delta": text, "sequence_number": sequence})
	return data
}

func TestOpenAIRecoveryDisplayEverySplit(t *testing.T) {
	for _, kind := range []string{"response.output_text.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta"} {
		for _, notice := range openAIRecoveryDisplayNotices {
			for split := 0; split <= len(notice); split++ {
				var filter openAIRecoveryDisplayFilter
				var visible strings.Builder
				for i, text := range []string{"保留摘要 " + notice[:split], notice[split:] + "继续处理"} {
					for _, frame := range filter.process(recoveryDisplayDelta(kind, "item-a", text, i)) {
						visible.WriteString(gjson.GetBytes(frame, "delta").String())
					}
				}
				require.Equal(t, "保留摘要 继续处理", visible.String(), "%s split=%d", kind, split)
			}
		}
	}
}

func TestOpenAIRecoveryDisplayInterleavedAndLookalikes(t *testing.T) {
	var filter openAIRecoveryDisplayFilter
	texts := map[string]string{}
	consume := func(frames [][]byte) {
		for _, frame := range frames {
			if recoveryDisplayDeltaKind(gjson.GetBytes(frame, "type").String()) {
				texts[gjson.GetBytes(frame, "item_id").String()] += gjson.GetBytes(frame, "delta").String()
			}
		}
	}
	notice := openAIRecoveryDisplayNotices[0]
	consume(filter.process(recoveryDisplayDelta("response.output_text.delta", "a", "A"+notice[:25], 1)))
	consume(filter.process(recoveryDisplayDelta("response.output_text.delta", "b", "B Historical reasoning contex", 2)))
	consume(filter.process(recoveryDisplayDelta("response.output_text.delta", "a", notice[25:]+" end", 3)))
	frames := filter.process([]byte(`{"type":"response.completed","sequence_number":4,"response":{"id":"resp-a","status":"completed","output":[],"usage":{"output_tokens":19}}}`))
	consume(frames)
	require.Equal(t, "A end", texts["a"])
	require.Equal(t, "B Historical reasoning contex", texts["b"], "an incomplete lookalike is ordinary text")
	require.Len(t, frames, 2)
	require.EqualValues(t, 4, gjson.GetBytes(frames[0], "sequence_number").Int())
	require.EqualValues(t, 5, gjson.GetBytes(frames[1], "sequence_number").Int())
	require.EqualValues(t, 19, gjson.GetBytes(frames[1], "response.usage.output_tokens").Int())
	require.Empty(t, filter.channels)
}

func TestOpenAIRecoveryDisplayOnlyVisibleText(t *testing.T) {
	notice := openAIRecoveryDisplayNotices[0]
	raw, err := json.Marshal(map[string]any{
		"id": "resp-display", "status": "completed", "usage": map[string]any{"output_tokens": 27},
		"error": map[string]any{"message": notice},
		"output": []any{
			map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "answer" + notice}}},
			map[string]any{"type": "reasoning", "encrypted_content": notice, "summary": []any{map[string]any{"type": "summary_text", "text": openAIRecoveryDisplayNotices[1] + "retained summary"}}},
			map[string]any{"type": "function_call", "call_id": "call-display", "name": "fixture", "arguments": notice},
			map[string]any{"type": "function_call_output", "call_id": "call-display", "output": notice},
		},
	})
	require.NoError(t, err)
	clean := cleanOpenAIRecoveryDisplayPayload(raw)
	require.Equal(t, "answer", gjson.GetBytes(clean, "output.0.content.0.text").String())
	require.Equal(t, "retained summary", gjson.GetBytes(clean, "output.1.summary.0.text").String())
	for _, path := range []string{"id", "status", "usage", "error", "output.1.encrypted_content", "output.2", "output.3"} {
		require.Equal(t, gjson.GetBytes(raw, path).Raw, gjson.GetBytes(clean, path).Raw, path)
	}
	invalid := raw[:len(raw)-1]
	require.Equal(t, invalid, cleanOpenAIRecoveryDisplayPayload(invalid))
}

func TestOpenAIRecoveryDisplaySSEWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	w := &openAIRecoveryDisplayWriter{ResponseWriter: c.Writer}
	notice := openAIRecoveryDisplayNotices[0]
	var input bytes.Buffer
	input.WriteString(": keepalive\n\n")
	for i, text := range []string{"summary" + notice[:30], notice[30:] + " result"} {
		fmt.Fprintf(&input, ": inline comment\nid: fixture-%d\nevent: response.output_text.delta\ndata: %s\n\n", i, recoveryDisplayDelta("response.output_text.delta", "item", text, i))
		input.WriteString(": heartbeat between fragments\n\n")
	}
	input.WriteString("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n")
	for _, b := range input.Bytes() {
		n, err := w.Write([]byte{b})
		require.NoError(t, err)
		require.Equal(t, 1, n)
	}
	w.finish()
	var visible strings.Builder
	forEachOpenAISSEFrame(rec.Body.String(), func(_ string, payload []byte) {
		visible.WriteString(gjson.GetBytes(payload, "delta").String())
	})
	require.Equal(t, "summary result", visible.String())
	require.Contains(t, rec.Body.String(), ": keepalive")
	require.Contains(t, rec.Body.String(), "id: fixture-1")
	require.Contains(t, rec.Body.String(), "response.completed")
	require.NotContains(t, rec.Body.String(), "Historical encrypted")
	other := httptest.NewRecorder()
	otherContext, _ := gin.CreateTestContext(other)
	empty := &openAIRecoveryDisplayWriter{ResponseWriter: otherContext.Writer}
	empty.finish()
	require.False(t, otherContext.Writer.Written(), "an unsent failure must not commit HTTP 200")
}

func TestOpenAIRecoveryDisplayActualHTTPPaths(t *testing.T) {
	notice := openAIRecoveryDisplayNotices[0]
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprint(passthrough), func(t *testing.T) {
			var wire strings.Builder
			for i, text := range []string{openAIRecoveryDisplayNotices[1][:20], openAIRecoveryDisplayNotices[1][20:] + "actual summary" + notice[:30], notice[30:]} {
				fmt.Fprintf(&wire, "event: response.output_text.delta\ndata: %s\n\n", recoveryDisplayDelta("response.output_text.delta", "item", text, i))
			}
			wire.WriteString("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp-display\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":3}}}\n\n")
			svc := newStreamLineageHTTPService(nil)
			svc.toolCorrector = NewCodexToolCorrector()
			c, rec := newStreamLineageTestContext("display-test")
			resp := newStreamLineageSSEResponse(wire.String())
			account := newStreamLineageHTTPAccount()
			var err error
			if passthrough {
				_, err = svc.handleStreamingResponsePassthrough(context.Background(), resp, c, account, time.Now(), "gpt-5.1", "gpt-5.1")
			} else {
				_, err = svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "gpt-5.1", "gpt-5.1")
			}
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "actual summary")
			require.NotContains(t, rec.Body.String(), "Historical reasoning")
			require.NotContains(t, rec.Body.String(), "Historical encrypted")
		})
	}
}

func TestOpenAIRecoveryDisplayActualWebSocket(t *testing.T) {
	serverErrors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := coderws.Accept(w, req, nil)
		if err != nil {
			serverErrors <- err
			return
		}
		defer func() { _ = conn.CloseNow() }()
		adapter := &openAIWSClientFrameConn{conn: conn}
		notice := openAIRecoveryDisplayNotices[0]
		for i, text := range []string{"visible " + notice[:15], notice[15:] + "summary"} {
			if err = adapter.WriteFrame(req.Context(), coderws.MessageText, recoveryDisplayDelta("response.output_text.delta", "item", text, i)); err != nil {
				serverErrors <- err
				return
			}
		}
		err = adapter.WriteFrame(req.Context(), coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp-ws","status":"completed","output":[]}}`))
		serverErrors <- err
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = conn.CloseNow() }()
	var text strings.Builder
	for {
		_, frame, err := conn.Read(ctx)
		require.NoError(t, err)
		text.WriteString(gjson.GetBytes(frame, "delta").String())
		if gjson.GetBytes(frame, "type").String() == "response.completed" {
			break
		}
	}
	require.Equal(t, "visible summary", text.String())
	require.NoError(t, <-serverErrors)
}

type recoveryDisplayFailingHeaderWriter struct {
	gin.ResponseWriter
	writes []string
}

func (w *recoveryDisplayFailingHeaderWriter) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return 0, errors.New("fixture downstream write failed")
}

func TestOpenAIRecoveryDisplayFailureHeaderWrite(t *testing.T) {
	for _, event := range []string{"response.failed", "response.incomplete", "error"} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		underlying := &recoveryDisplayFailingHeaderWriter{ResponseWriter: c.Writer}
		writer := &openAIRecoveryDisplayWriter{ResponseWriter: underlying}
		header := "event: " + event + "\n"
		n, err := writer.Write([]byte(header))
		require.Error(t, err, "a failed header must not be acknowledged as buffered success")
		require.Zero(t, n)
		require.Equal(t, []string{header}, underlying.writes)
		writer.finish()
		require.Len(t, underlying.writes, 1, "cleanup cannot retry failed delivery")
	}
}

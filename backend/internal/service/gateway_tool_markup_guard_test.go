//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const toolMarkupRequest = `{"model":"claude-opus-5-5","tools":[{"name":"Bash","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"synthetic diagnostic"}],"max_tokens":1024}`
const toolMarkupFixture = `<tool_calls>[{"name":"Bash","arguments":{"command":"printf synthetic"},{"name":"Bash","arguments":{}}]</tool_calls>`

func toolMarkupEvent(kind string, index int, value any) map[string]any {
	e := map[string]any{"type": kind, "index": index}
	if kind == "content_block_start" {
		e["content_block"] = value
	}
	if kind == "content_block_delta" {
		e["delta"] = value
	}
	return e
}
func toolMarkupText(index int, pieces ...string) []map[string]any {
	events := []map[string]any{toolMarkupEvent("content_block_start", index, map[string]any{"type": "text", "text": ""})}
	for _, text := range pieces {
		events = append(events, toolMarkupEvent("content_block_delta", index, map[string]any{"type": "text_delta", "text": text}))
	}
	return append(events, toolMarkupEvent("content_block_stop", index, nil))
}
func toolMarkupNative() []map[string]any {
	return []map[string]any{
		toolMarkupEvent("content_block_start", 0, map[string]any{"type": "tool_use", "id": "toolu_fixture", "name": "Bash", "input": map[string]any{}}),
		toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "input_json_delta", "partial_json": `{"command":"printf '<tool_calls>'"}`}),
		toolMarkupEvent("content_block_stop", 0, nil),
	}
}

func runToolMarkupStream(t *testing.T, mode, ua, body, reason string, content []map[string]any, terminal bool, eventStyles ...string) (*httptest.ResponseRecorder, *gin.Context, *streamingResult, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	svc := newMinimalGatewayService()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Request.Header.Set("User-Agent", ua)
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	// Exercise the actual outbound request builder, including the tool scope.
	var request *http.Request
	var err error
	if mode == "native" {
		request, _, err = svc.buildUpstreamRequest(context.Background(), c, account, []byte(body), "synthetic-key", "apikey", "claude-opus-5-5", true, false)
	} else {
		request, _, err = svc.buildUpstreamRequestAnthropicAPIKeyPassthrough(context.Background(), c, account, []byte(body), "synthetic-key")
	}
	require.NoError(t, err)
	require.NoError(t, request.Body.Close())
	events := []map[string]any{{"type": "message_start", "message": map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{}, "stop_reason": nil, "usage": map[string]any{"input_tokens": 2, "output_tokens": 0}}}}
	events = append(events, content...)
	if terminal {
		events = append(events, map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": reason}, "usage": map[string]any{"output_tokens": 2935}}, map[string]any{"type": "message_stop"})
	}
	var stream strings.Builder
	for _, e := range events {
		encoded, eerr := json.Marshal(e)
		require.NoError(t, eerr)
		name := e["type"].(string)
		if len(eventStyles) > 0 {
			switch eventStyles[0] {
			case "data_only":
				name = ""
			case "message", "mismatch":
				name = eventStyles[0]
			}
		}
		if name != "" {
			stream.WriteString("event: " + name + "\n")
		}
		stream.WriteString("data: " + string(encoded) + "\n\n")
	}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream.String()))}
	var result *streamingResult
	if mode == "native" {
		result, err = svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "claude-opus-5-5", "claude-opus-5-5", false)
	} else {
		result, err = svc.handleStreamingResponseAnthropicAPIKeyPassthrough(context.Background(), resp, c, account, time.Now(), "claude-opus-5-5")
	}
	return rec, c, result, err
}
func toolMarkupOutput(t *testing.T, body string) (text string, kinds []string, native int) {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var e map[string]any
		require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &e))
		kind, _ := e["type"].(string)
		kinds = append(kinds, kind)
		if kind == "content_block_start" {
			b, _ := e["content_block"].(map[string]any)
			s, _ := b["text"].(string)
			text += s
			if b["type"] == "tool_use" {
				native++
			}
		}
		if kind == "content_block_delta" {
			d, _ := e["delta"].(map[string]any)
			s, _ := d["text"].(string)
			text += s
		}
	}
	return
}

func TestAnthropicToolMarkupGuardStreams(t *testing.T) {
	valid := `<tool_calls>[{"name":"Bash","arguments":{"command":"printf synthetic"}}]</tool_calls>`
	for _, mode := range []string{"native", "passthrough"} {
		for _, ua := range []string{"", "claude-cli/2.1.332 (external, cli)"} {
			for _, reason := range []string{"end_turn", "tool_use", "max_tokens"} {
				for _, payload := range []string{valid, toolMarkupFixture} {
					t.Run(mode+"/"+ua+"/"+reason+"/"+payload, func(t *testing.T) {
						// Matches the supplied case: a separate prose block, then a split
						// tool wrapper. Arguments are synthetic and intentionally malformed.
						events := toolMarkupText(0, "continuing diagnostics")
						events = append(events, toolMarkupText(1, " \n<tool_", payload[len("<tool_"):])...)
						rec, c, result, err := runToolMarkupStream(t, mode, ua, toolMarkupRequest, reason, events, true)
						require.ErrorIs(t, err, errAnthropicToolCallMarkupAsText)
						require.NotNil(t, result)
						require.Equal(t, 2935, result.usage.OutputTokens)
						text, kinds, native := toolMarkupOutput(t, rec.Body.String())
						require.Equal(t, "continuing diagnostics", text)
						require.Zero(t, native)
						require.Equal(t, 1, strings.Count(rec.Body.String(), "event: error\n"))
						require.NotContains(t, kinds, "message_stop")
						require.NotContains(t, kinds, "message_delta")
						require.Contains(t, rec.Body.String(), anthropicToolMarkupErrorType)
						value, ok := c.Get(OpsStreamErrorKey)
						require.True(t, ok)
						failure, ok := value.(OpsStreamError)
						require.True(t, ok)
						require.True(t, failure.CountTowardsSLA)
						require.Equal(t, 502, failure.IntendedStatus)
					})
				}
			}
		}
	}
}

func TestAnthropicToolMarkupGuardPreservesText(t *testing.T) {
	tests := []struct {
		name    string
		pieces  []string
		request string
	}{
		{"prose split before tag", []string{"Explanation: ", toolMarkupFixture}, toolMarkupRequest},
		{"fenced example", []string{"```json\n", toolMarkupFixture, "\n```"}, toolMarkupRequest},
		{"quoted example", []string{"> " + toolMarkupFixture}, toolMarkupRequest},
		{"tag mentioned alone", []string{"<tool_", "calls>"}, toolMarkupRequest},
		{"different array", []string{`<tool_calls>[{"message":"documentation"}]`}, toolMarkupRequest},
		{"unknown tool", []string{`<tool_calls>[{"name":"Undeclared","arguments":{}}]`}, toolMarkupRequest},
		{"no tools", []string{toolMarkupFixture}, `{"model":"claude-opus-5-5","max_tokens":1024}`},
	}
	for _, mode := range []string{"native", "passthrough"} {
		for _, tt := range tests {
			t.Run(mode+"/"+tt.name, func(t *testing.T) {
				rec, _, _, err := runToolMarkupStream(t, mode, "", tt.request, "end_turn", toolMarkupText(0, tt.pieces...), true)
				require.NoError(t, err)
				text, kinds, _ := toolMarkupOutput(t, rec.Body.String())
				require.Equal(t, strings.Join(tt.pieces, ""), text)
				require.Contains(t, kinds, "message_stop")
				require.NotContains(t, kinds, "error")
			})
		}
	}
}

func TestAnthropicToolMarkupGuardNativeAndIncomplete(t *testing.T) {
	for _, mode := range []string{"native", "passthrough"} {
		t.Run(mode+"/native tool", func(t *testing.T) {
			rec, _, _, err := runToolMarkupStream(t, mode, "", toolMarkupRequest, "tool_use", toolMarkupNative(), true)
			require.NoError(t, err)
			_, kinds, native := toolMarkupOutput(t, rec.Body.String())
			require.Equal(t, 1, native)
			require.Contains(t, kinds, "message_stop")
		})
		t.Run(mode+"/missing terminal", func(t *testing.T) {
			rec, _, _, err := runToolMarkupStream(t, mode, "", toolMarkupRequest, "end_turn", toolMarkupText(0, toolMarkupFixture), false)
			require.Error(t, err)
			text, kinds, _ := toolMarkupOutput(t, rec.Body.String())
			require.Empty(t, text)
			require.Contains(t, kinds, "error")
			require.NotContains(t, kinds, "message_stop")
		})
		t.Run(mode+"/mixed response", func(t *testing.T) {
			content := append(toolMarkupNative(), toolMarkupText(1, toolMarkupFixture)...)
			rec, _, _, err := runToolMarkupStream(t, mode, "", toolMarkupRequest, "tool_use", content, true)
			require.ErrorIs(t, err, errAnthropicToolCallMarkupAsText)
			text, kinds, native := toolMarkupOutput(t, rec.Body.String())
			require.Empty(t, text)
			require.Equal(t, 1, native)
			require.NotContains(t, kinds, "message_stop")
		})
	}
}

func TestAnthropicToolMarkupGuardBoundsAndScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	setAnthropicToolMarkupScope(c, account, "claude-opus-5-5", []byte(toolMarkupRequest))
	require.NotNil(t, newAnthropicTextToolMarkupGuard(c))
	setAnthropicToolMarkupScope(c, account, "deepseek-chat", []byte(toolMarkupRequest))
	require.Nil(t, newAnthropicTextToolMarkupGuard(c), "a changed model must not inherit scope")
	setAnthropicToolMarkupScope(c, account, "claude-opus-5-5", []byte(toolMarkupRequest))
	g := newAnthropicTextToolMarkupGuard(c)
	start := toolMarkupEvent("content_block_start", 0, map[string]any{"type": "text", "text": ""})
	out, err := g.filter(start, []string{"start"})
	require.NoError(t, err)
	require.Empty(t, out)
	for i := 0; i < toolMarkupFrameCountLimit; i++ {
		out, err = g.filter(toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "text_delta", "text": ""}), []string{"empty"})
		require.NoError(t, err)
	}
	require.False(t, g.active)
	require.Len(t, out, toolMarkupFrameCountLimit+1)
	for _, size := range []int{toolMarkupPrefixLimit, toolMarkupFrameLimit + 1} {
		g = newAnthropicTextToolMarkupGuard(c)
		out, err = g.filter(toolMarkupEvent("content_block_start", 0, map[string]any{"type": "text", "text": strings.Repeat(" ", size)}), []string{strings.Repeat("x", size)})
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.False(t, g.active)
	}
}

func TestAnthropicToolMarkupGuardEveryPrefixBoundary(t *testing.T) {
	prefix := `<tool_calls>[{"name":"Bash","arguments":{`
	for split := 1; split < len(prefix); split++ {
		guard := &anthropicTextToolMarkupGuard{names: map[string]bool{"Bash": true}}
		first := toolMarkupEvent("content_block_start", 0, map[string]any{"type": "text", "text": prefix[:split]})
		output, err := guard.filter(first, []string{"first"})
		require.NoError(t, err)
		require.Empty(t, output)
		output, err = guard.filter(toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "text_delta", "text": prefix[split:]}), []string{"second"})
		require.NoError(t, err)
		require.Empty(t, output)
		require.True(t, guard.rejected)
	}
}

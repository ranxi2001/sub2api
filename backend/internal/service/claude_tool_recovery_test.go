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
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const recoveryTestWire = `{"model":"claude-opus-5-5","stream":true,"max_tokens":8192,"tools":[{"name":"Bash","input_schema":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"],"additionalProperties":false}}],"messages":[{"role":"user","content":"continue synthetic task"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_prior","name":"Bash","input":{"command":"printf prior"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_prior","content":"prior complete; do not execute again"}]}]}`
const recoveryTestGood = `<tool_calls>[{"arguments":{"command":"printf synthetic"},"name":"Bash"}]</tool_calls>`

func claudeTextRecoveryTestAccount() *Account {
	a := newAnthropicAPIKeyAccountForTest()
	a.Credentials["base_url"] = ""
	a.Extra = map[string]any{claudeToolRecoveryExtra: true}
	return a
}

func TestClaudeToolRecoveryValidation(t *testing.T) {
	p := newClaudeRecoveryPolicy(claudeTextRecoveryTestAccount(), []byte(recoveryTestWire))
	require.NotNil(t, p)
	cases := []struct {
		name, text       string
		candidate, valid bool
	}{
		{"valid reversed fields", recoveryTestGood, true, true},
		{"three calls", `<tool_calls>[{"name":"Bash","arguments":{"command":"a"}},{"name":"Bash","arguments":{"command":"b"}},{"name":"Bash","arguments":{"command":"c"}}]</tool_calls>`, true, true},
		{"missing brace", toolMarkupFixture, true, false},
		{"missing end", `<tool_calls>[{"name":"Bash","arguments":{"command":"a"}}]`, true, false},
		{"duplicate field", `<tool_calls>[{"name":"Bash","name":"Bash","arguments":{"command":"a"}}]</tool_calls>`, true, false},
		{"unknown name", strings.ReplaceAll(recoveryTestGood, "Bash", "Other"), true, false},
		{"bad schema", strings.ReplaceAll(recoveryTestGood, `"printf synthetic"`, `42`), true, false},
		{"extra property", strings.ReplaceAll(recoveryTestGood, `"command":`, `"extra":1,"command":`), true, false},
		{"prose", "Explanation " + recoveryTestGood, false, true},
		{"fenced", "```\n" + recoveryTestGood + "\n```", false, true},
		{"trailing prose", recoveryTestGood + "\nThis is an example", false, true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			calls, candidate, err := p.parse(tt.text)
			require.Equal(t, tt.candidate, candidate)
			if tt.valid {
				require.NoError(t, err)
				if candidate {
					require.NotEmpty(t, calls)
				}
			} else {
				require.Error(t, err)
				require.Empty(t, calls)
			}
		})
	}
	p.parallel = false
	_, _, err := p.parse(`<tool_calls>[{"name":"Bash","arguments":{"command":"a"}},{"name":"Bash","arguments":{"command":"b"}}]</tool_calls>`)
	require.Error(t, err)
	p.schemas["Bash"] = json.RawMessage(`{"$ref":"https://example.invalid/schema"}`)
	_, _, err = p.parse(recoveryTestGood)
	require.Error(t, err, "remote schemas must not be fetched")
	for _, raw := range []string{`{"n":1e999999}`, strings.Repeat("[", 70) + "0" + strings.Repeat("]", 70), `{"a":1,"a":2}`} {
		_, err := decodeClaudeRecoveryJSON([]byte(raw))
		require.Error(t, err)
	}
}

func TestClaudeToolRecoveryPolicy(t *testing.T) {
	for _, tt := range []struct {
		name, path string
		value      any
	}{
		{"disabled", "", false}, {"hosted tool", "tools.1", map[string]any{"type": "web_search_20250305", "name": "web_search"}},
		{"no tools", "tools", []any{}}, {"none", "tool_choice.type", "none"}, {"other model", "model", "deepseek-chat"}, {"nonstream", "stream", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := claudeTextRecoveryTestAccount()
			wire := recoveryTestWire
			if tt.path == "" {
				a.Extra[claudeToolRecoveryExtra] = tt.value
			} else {
				var err error
				wire, err = sjson.Set(wire, tt.path, tt.value)
				require.NoError(t, err)
			}
			require.Nil(t, newClaudeRecoveryPolicy(a, []byte(wire)))
		})
	}
}

func recoveryTestSSE(t *testing.T, mode, id, text, reason string, output int) string {
	t.Helper()
	events := []map[string]any{{"type": "message_start", "message": map[string]any{"id": id, "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{}, "stop_reason": nil, "usage": map[string]any{"input_tokens": 11, "cache_read_input_tokens": 7, "output_tokens": 0}}}}
	events = append(events, toolMarkupEvent("content_block_start", 0, map[string]any{"type": "thinking", "thinking": ""}), toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "thinking_delta", "thinking": "synthetic reasoning"}), toolMarkupEvent("content_block_delta", 0, map[string]any{"type": "signature_delta", "signature": "synthetic-signature"}), toolMarkupEvent("content_block_stop", 0, nil))
	events = append(events, toolMarkupText(1, "continuing synthetic checks")...)
	if mode == "native" {
		for _, e := range toolMarkupNative() {
			e["index"] = 2
			events = append(events, e)
		}
	} else {
		events = append(events, toolMarkupText(2, text[:len(text)/2], text[len(text)/2:])...)
	}
	events = append(events, map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": reason}, "usage": map[string]any{"output_tokens": output}}, map[string]any{"type": "message_stop"})
	var out strings.Builder
	for _, e := range events {
		require.NoError(t, writeClaudeRecoveryEvent(&out, e))
	}
	return out.String()
}

type recoveryTestUpstream struct {
	anthropicHTTPUpstreamRecorder
	responses []string
	bodies    [][]byte
	requests  []*http.Request
	closed    int
}
type recoveryTestBody struct {
	io.Reader
	onClose func()
}

func (b *recoveryTestBody) Close() error {
	if b.onClose != nil {
		b.onClose()
		b.onClose = nil
	}
	return nil
}
func (u *recoveryTestUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()
	u.bodies = append(u.bodies, data)
	u.requests = append(u.requests, req)
	if len(u.responses) == 0 {
		return nil, errors.New("unexpected attempt")
	}
	payload := u.responses[0]
	u.responses = u.responses[1:]
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: &recoveryTestBody{Reader: strings.NewReader(payload), onClose: func() { u.closed++ }}}, nil
}

func TestClaudeToolRecoveryForward(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, test := range []string{"convert", "retry native", "retry convert", "exhausted", "disabled", "native", "refusal", "incomplete", "example", "trailing example", "tag explanation"} {
			t.Run(test+map[bool]string{false: "/normal", true: "/passthrough"}[passthrough], func(t *testing.T) {
				gin.SetMode(gin.TestMode)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
				a := claudeTextRecoveryTestAccount()
				a.Extra["anthropic_passthrough"] = passthrough
				bad := recoveryTestSSE(t, "text", "msg_bad", toolMarkupFixture, "end_turn", 2935)
				good := recoveryTestSSE(t, "text", "msg_good", recoveryTestGood, "end_turn", 17)
				native := recoveryTestSSE(t, "native", "msg_native", "", "tool_use", 23)
				upstream := &recoveryTestUpstream{}
				wantCalls, requests, wantError, wantOutput := 1, 1, false, 17
				switch test {
				case "convert":
					upstream.responses = []string{good}
				case "retry native":
					upstream.responses = []string{bad, native}
					requests = 2
					wantOutput = 23
				case "retry convert":
					upstream.responses = []string{bad, good}
					requests = 2
				case "exhausted":
					upstream.responses = []string{bad, bad}
					requests = 2
					wantCalls = 0
					wantError = true
					wantOutput = 2935
				case "disabled":
					a.Extra[claudeToolRecoveryExtra] = false
					upstream.responses = []string{bad}
					wantError = true
					wantCalls = 0
					wantOutput = 2935
				case "native":
					upstream.responses = []string{native}
					wantOutput = 23
				case "refusal":
					upstream.responses = []string{strings.ReplaceAll(bad, `"end_turn"`, `"refusal"`)}
					wantError = true
					wantCalls = 0
					wantOutput = 2935
				case "incomplete":
					upstream.responses = []string{strings.ReplaceAll(bad, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", "")}
					wantError = true
					wantCalls = 0
					wantOutput = 2935
				case "trailing example":
					upstream.responses = []string{recoveryTestSSE(t, "text", "msg_example", recoveryTestGood+"\nThis is an example.", "end_turn", 17)}
					wantCalls = 0
				case "tag explanation":
					upstream.responses = []string{recoveryTestSSE(t, "text", "msg_example", "<tool_calls> is a tag.", "end_turn", 17)}
					wantCalls = 0
				case "example":
					upstream.responses = []string{recoveryTestSSE(t, "text", "msg_example", "```json\n"+recoveryTestGood+"\n```", "end_turn", 17)}
					wantCalls = 0
				}
				svc := newForwardPartialUsageServiceForTest(nil)
				svc.httpUpstream = upstream
				parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(recoveryTestWire)), PlatformAnthropic)
				require.NoError(t, err)
				firstPayload := upstream.responses[0]
				result, err := svc.Forward(context.Background(), c, a, parsed)
				if passthrough {
					require.NoError(t, err)
					require.Equal(t, firstPayload, rec.Body.String(), "no recovery conversion or terminal gate")
					require.Len(t, upstream.bodies, 1)
					require.Equal(t, []byte(recoveryTestWire), upstream.bodies[0])
					require.Equal(t, 1, upstream.closed)
					require.NotNil(t, result)
					require.Equal(t, 11, result.Usage.InputTokens)
					require.Equal(t, 7, result.Usage.CacheReadInputTokens)
					_, recovery := c.Get(OpsUpstreamErrorsKey)
					require.False(t, recovery)
					return
				}
				if wantError {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.Len(t, upstream.bodies, requests)
				require.Equal(t, requests, upstream.closed)
				if requests == 2 {
					require.Equal(t, string(upstream.bodies[0]), string(upstream.bodies[1]))
					require.Contains(t, string(upstream.bodies[1]), "toolu_prior")
					require.NotContains(t, string(upstream.bodies[1]), "msg_bad")
				}
				text, kinds, calls := toolMarkupOutput(t, rec.Body.String())
				require.Equal(t, wantCalls, calls)
				require.NotNil(t, result)
				require.Equal(t, wantOutput, result.Usage.OutputTokens)
				if wantError {
					require.Contains(t, kinds, "error")
					require.NotContains(t, kinds, "message_stop")
				} else {
					require.Equal(t, 1, strings.Count(rec.Body.String(), "event: message_start\n"))
					require.Equal(t, 1, strings.Count(rec.Body.String(), "event: message_stop\n"))
					require.NotContains(t, kinds, "error")
				}
				if wantCalls > 0 {
					require.NotContains(t, text, "<tool_calls>")
					require.Contains(t, rec.Body.String(), `"stop_reason":"tool_use"`)
				}
				if test == "retry native" {
					require.Contains(t, rec.Body.String(), "msg_native")
					require.NotContains(t, rec.Body.String(), "msg_bad")
				}
				if requests == 2 {
					events, _ := c.Get(OpsUpstreamErrorsKey)
					raw, _ := json.Marshal(events)
					require.Contains(t, string(raw), "invalid_text_call")
					require.Contains(t, string(raw), "2935")
					require.NotContains(t, string(raw), "printf")
				}
			})
		}
	}
}

func TestClaudeToolRecoveryRoundTrip(t *testing.T) {
	// Recover a complete parallel batch and replay the resulting call/result
	// pairs through Forward. Verify IDs and large argument values survive.
	a := claudeTextRecoveryTestAccount()
	p := newClaudeRecoveryPolicy(a, []byte(recoveryTestWire))
	require.NotNil(t, p)
	text := `<tool_calls>[{"name":"Bash","arguments":{"command":"printf a"}},{"name":"Bash","arguments":{"command":"printf b"}}]</tool_calls>`
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(recoveryTestSSE(t, "text", "msg_batch", text, "end_turn", 20)))}
	resp, _, err := prepareClaudeToolRecovery(context.Background(), c, a, []byte(recoveryTestWire), resp, nil)
	require.NoError(t, err)
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	ids := []string{}
	assistant := []any{}
	results := []any{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		e := gjson.Parse(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		if e.Get("content_block.type").String() == "tool_use" {
			id := e.Get("content_block.id").String()
			ids = append(ids, id)
			assistant = append(assistant, map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "printf synthetic"}})
			results = append(results, map[string]any{"type": "tool_result", "tool_use_id": id, "content": "synthetic result"})
		}
	}
	require.Len(t, ids, 2)
	require.NotEqual(t, ids[0], ids[1])
	wire, err := sjson.Set(recoveryTestWire, "messages", []any{map[string]any{"role": "user", "content": "synthetic"}, map[string]any{"role": "assistant", "content": assistant}, map[string]any{"role": "user", "content": results}})
	require.NoError(t, err)
	upstream := &recoveryTestUpstream{responses: []string{recoveryTestSSE(t, "text", "msg_done", "DONE", "end_turn", 3)}}
	svc := newForwardPartialUsageServiceForTest(nil)
	svc.httpUpstream = upstream
	parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(wire)), PlatformAnthropic)
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	_, err = svc.Forward(context.Background(), c, a, parsed)
	require.NoError(t, err)
	text, _, _ = toolMarkupOutput(t, rec.Body.String())
	require.Contains(t, text, "DONE")
	require.Len(t, upstream.bodies, 1)
	for _, id := range ids {
		require.Equal(t, 2, strings.Count(string(upstream.bodies[0]), id))
	}
}

func TestClaudeToolRecoveryMalformedThenContinuation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &recoveryTestUpstream{responses: []string{
		recoveryTestSSE(t, "text", "msg_bad", toolMarkupFixture, "end_turn", 2935),
		recoveryTestSSE(t, "native", "msg_recovered", "", "tool_use", 23),
		recoveryTestSSE(t, "text", "msg_done", "DONE", "end_turn", 3),
	}}
	svc := newForwardPartialUsageServiceForTest(nil)
	svc.httpUpstream = upstream
	account := claudeTextRecoveryTestAccount()
	call := func(wire string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
		parsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(wire)), PlatformAnthropic)
		require.NoError(t, err)
		_, err = svc.Forward(context.Background(), c, account, parsed)
		require.NoError(t, err)
		return rec
	}
	first := call(recoveryTestWire)
	_, _, calls := toolMarkupOutput(t, first.Body.String())
	require.Equal(t, 1, calls)
	require.Len(t, upstream.bodies, 2)
	require.Equal(t, string(upstream.bodies[0]), string(upstream.bodies[1]))
	require.NotContains(t, first.Body.String(), "msg_bad")
	history := gjson.Get(recoveryTestWire, "messages").Value().([]any)
	history = append(history, map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "toolu_fixture", "name": "Bash", "input": map[string]any{"command": "printf '<tool_calls>'"}}}}, map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_fixture", "content": "synthetic executed exactly once"}}})
	next, err := sjson.Set(recoveryTestWire, "messages", history)
	require.NoError(t, err)
	final := call(next)
	require.Len(t, upstream.bodies, 3)
	require.Equal(t, 3, upstream.closed)
	text, _, calls := toolMarkupOutput(t, final.Body.String())
	require.Contains(t, text, "DONE")
	require.Zero(t, calls)
	require.Equal(t, 2, strings.Count(string(upstream.bodies[2]), "toolu_prior"))
	require.Equal(t, 2, strings.Count(string(upstream.bodies[2]), "toolu_fixture"))
}

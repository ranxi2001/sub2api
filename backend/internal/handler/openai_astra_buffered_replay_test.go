//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A generic terminal failure can arrive without a preliminary audio error.
// Only a fresh request without prior output or usage may change accounts.
func TestResponsesAstraBufferedGenericNoReplay(t *testing.T) {
	const generic = "data: " + `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"Upstream request failed"}}}` + "\n\n"
	const bare = "data: " + `{"type":"error","error":{"message":"Audio input is not supported by this model.","type":"invalid_request_error","param":"input","code":"invalid_value"}}` + "\n\n"
	const charged = "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":12}}}` + "\n\n"
	const delta = "data: " + `{"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	const tool = "data: " + `{"type":"response.output_item.added","item":{"type":"function_call","name":"send"}}` + "\n\n"
	const success = "data: " + `{"type":"response.completed","response":` + astraMediaSuccess + `}` + "\n\n"
	for _, kind := range []string{service.AccountTypeOAuth, service.AccountTypeAPIKey} {
		for _, pass := range []bool{false, true} {
			for _, tc := range []struct {
				name, input, event string
				wantCalls          int
			}{
				{"control_fresh_generic", astraMediaUser, generic, 2},
				{"function_receipt", astraMediaTool, generic, 1},
				{"codex_lite_receipt", astraCodexToolInput, generic, 1},
				{"prior_usage", astraMediaUser, charged + generic, 1},
				{"prior_delta", astraMediaUser, delta + generic, 1},
				{"prior_tool", astraMediaUser, tool + generic, 1},
				{"terminal_usage", astraMediaUser, strings.Replace(generic, `"status"`, `"usage":{"input_tokens":5},"status"`, 1), 1},
				{"terminal_output", astraMediaUser, strings.Replace(generic, `"status"`, `"output":[{"type":"message"}],"status"`, 1), 1},
				{"control_bare_lite_receipt", astraCodexToolInput, bare + generic, 1},
				{"control_bare_usage", astraMediaUser, charged + bare + generic, 1},
				{"control_bare_delta", astraMediaUser, delta + bare + generic, 1},
			} {
				t.Run(fmt.Sprintf("%s/pass=%t/%s", kind, pass, tc.name), func(t *testing.T) {
					accounts, endpoint := astraMediaAccounts(kind, pass)
					upstream := newAstraProCapturedUpstream(
						preContentSSEResponse(io.NopCloser(strings.NewReader(tc.event))),
						preContentSSEResponse(io.NopCloser(strings.NewReader(success))),
					)
					h, _ := newSolToolsFailoverHandler(t, accounts, upstream)
					body := astraMediaRequest(tc.input, false)
					if tc.input == astraCodexToolInput {
						body = `{"model":"gpt-6.3-astra","stream":false,"store":false,"tool_choice":"auto","parallel_tool_calls":false,"input":` + astraCodexToolInput + `}`
					}
					c, rec := newAstraProFailoverContext(t, body)
					allowMediaInput(t, c)
					if tc.input == astraCodexToolInput {
						c.Request.Header.Set(astraCodexLiteHeader, "true")
					}
					h.Responses(c)
					urls, ids, bodies := upstream.snapshot()
					require.Len(t, ids, tc.wantCalls)
					require.Equal(t, []int64{1, 2}[:tc.wantCalls], ids)
					for i, data := range bodies {
						require.Equal(t, endpoint, urls[i])
						actual := gjson.GetBytes(data, "input")
						expected := tc.input
						if tc.input == astraCodexToolInput {
							// The OAuth transformer normalizes both custom call IDs to ctc_*.
							// Verify that they stay paired and that the rest of the input is unchanged.
							callID := actual.Get("2.call_id").Str
							require.Contains(t, []string{"call_clip", "ctc_clip"}, callID)
							require.Equal(t, callID, actual.Get("3.call_id").Str)
							expected = strings.ReplaceAll(expected, "call_clip", callID)
						}
						require.JSONEq(t, expected, actual.Raw)
					}
					if tc.wantCalls == 2 {
						require.Equal(t, http.StatusOK, rec.Code)
						require.Equal(t, "clip answer", gjson.GetBytes(rec.Body.Bytes(), "output.0.content.0.text").Str)
					} else {
						require.NotEqual(t, http.StatusOK, rec.Code)
					}
				})
			}
		}
	}
}

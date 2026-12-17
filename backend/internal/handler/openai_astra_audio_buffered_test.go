//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResponsesAstraAudioBufferedSSEFailover(t *testing.T) {
	const rejection = `{"message":"Audio input is not supported by this model.","type":"invalid_request_error","param":"input","code":"invalid_value"}`
	const bare = "data: " + `{"type":"error","error":` + rejection + `}` + "\n\n"
	const failed = "data: " + `{"type":"response.failed","response":{"status":"failed","error":` + rejection + `}}` + "\n\n"
	const wrapped = "data: " + `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"Upstream request failed"}}}` + "\n\n"
	const created = "data: " + `{"type":"response.created","response":{"output":[],"usage":null}}` + "\n\n"
	const charged = "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":12}}}` + "\n\n"
	const delta = "data: " + `{"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	const tool = "data: " + `{"type":"response.output_item.added","item":{"type":"function_call","name":"send"}}` + "\n\n"
	const success = "data: " + `{"type":"response.completed","response":` + astraMediaSuccess + `}` + "\n\n"
	const textOnly = `[{"type":"message","role":"user","content":"hello"}]`
	for _, kind := range []string{service.AccountTypeOAuth, service.AccountTypeAPIKey} {
		for _, passthrough := range []bool{false, true} {
			for _, tc := range []struct {
				name, event, input string
				retry, success     bool
			}{
				{"bare", bare, astraMediaUser, true, true},
				{"terminal", created + failed, astraMediaUser, true, true},
				{"wrapped", bare + wrapped, astraMediaUser, true, true},
				{"completion_wins", bare + success, astraMediaUser, false, true},
				{"tool_result", bare + wrapped, astraMediaTool, false, false},
				{"partial_text", delta + bare + wrapped, astraMediaUser, false, false},
				{"tool_started", tool + bare + wrapped, astraMediaUser, false, false},
				{"earlier_usage", charged + bare + wrapped, astraMediaUser, false, false},
				{"terminal_usage", bare + strings.Replace(wrapped, `"status"`, `"usage":{"input_tokens":5},"status"`, 1), astraMediaUser, false, false},
				{"terminal_output", bare + strings.Replace(wrapped, `"status"`, `"output":[{"type":"message"}],"status"`, 1), astraMediaUser, false, false},
				{"malformed_audio", strings.Replace(failed, "Audio input is not supported by this model.", "Invalid audio format.", 1), astraMediaUser, false, false},
				{"no_audio", failed, textOnly, false, false},
			} {
				t.Run(fmt.Sprintf("%s/passthrough=%t/%s", kind, passthrough, tc.name), func(t *testing.T) {
					accounts, endpoint := astraMediaAccounts(kind, passthrough)
					upstream := newAstraProCapturedUpstream(
						preContentSSEResponse(io.NopCloser(strings.NewReader(tc.event))),
						preContentSSEResponse(io.NopCloser(strings.NewReader(success))),
					)
					h, _ := newSolToolsFailoverHandler(t, accounts, upstream)
					c, rec := newAstraProFailoverContext(t, astraMediaRequest(tc.input, false))
					allowMediaInput(t, c)
					h.Responses(c)
					urls, ids, bodies := upstream.snapshot()
					want := []int64{1}
					if tc.retry {
						want = append(want, 2)
					}
					require.Equal(t, want, ids, rec.Body.String())
					for i, body := range bodies {
						require.Equal(t, endpoint, urls[i])
						input := gjson.GetBytes(body, "input")
						if kind == service.AccountTypeOAuth && !passthrough && tc.input == textOnly {
							// Text-only Codex requests prepend the model default; audio payloads must not change.
							items := input.Array()
							require.Len(t, items, 2)
							require.Equal(t, "message", items[0].Get("type").Str)
							require.Equal(t, "developer", items[0].Get("role").Str)
							require.Len(t, items[0].Get("content").Array(), 1)
							require.Equal(t, "input_text", items[0].Get("content.0.type").Str)
							require.Equal(t, strings.TrimSpace(openai.CodexBaseInstructionsForModel("gpt-6.3-astra")), items[0].Get("content.0.text").Str)
							require.JSONEq(t, tc.input, "["+items[1].Raw+"]")
						} else {
							require.JSONEq(t, tc.input, input.Raw)
						}
					}
					if tc.success {
						require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
						require.Equal(t, "clip answer", gjson.GetBytes(rec.Body.Bytes(), "output.0.content.0.text").Str)
					} else {
						require.NotEqual(t, http.StatusOK, rec.Code, rec.Body.String())
					}
				})
			}
		}
	}
}

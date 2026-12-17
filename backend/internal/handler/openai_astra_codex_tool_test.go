//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const astraCodexLiteHeader = "X-OpenAI-Internal-Codex-Responses-Lite"

type astraCodexToolUpstream struct {
	*astraProCapturedUpstream
	lite string
}

func (u *astraCodexToolUpstream) Do(req *http.Request, proxy string, accountID int64, concurrency int) (*http.Response, error) {
	u.lite = req.Header.Get(astraCodexLiteHeader)
	return u.astraProCapturedUpstream.Do(req, proxy, accountID, concurrency)
}

// Codex Responses Lite declares exec inside input. Its result contains
// ordered media parts, with an inline WAV URL and no separate format.
const astraCodexToolParts = `[{"type":"input_text","text":"Frame and soundtrack at 0 s"},
		{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="},
		{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRiYAAABXQVZFZm10IBAAAAABAAEAwF0AAIC7AAACABAAZGF0YQIAAAAAAA=="}]`
const astraCodexToolInput = `[{"type":"additional_tools","role":"developer","id":"at_clip","tools":[
			{"type":"namespace","name":"functions","tools":[{"type":"custom","name":"exec","description":"Read a local video"}]}]},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"Describe the clip"}]},
			{"type":"custom_tool_call","name":"exec","call_id":"call_clip","input":"read_clip()","status":"completed"},
			{"type":"custom_tool_call_output","call_id":"call_clip","output":` + astraCodexToolParts + `}]`

func TestResponsesAstraCodexToolOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const body = `{"model":"gpt-6.3-astra","stream":true,"store":false,"tool_choice":"auto","parallel_tool_calls":false,"input":` + astraCodexToolInput + "}"
	const success = "event: response.completed\ndata: " + `{"type":"response.completed","response":` + astraMediaSuccess + `}` + "\n\n"
	const rejection = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"status":"failed","error":{"message":"Audio input is not supported by this model.","type":"invalid_request_error","param":"input","code":"invalid_value"}}}` + "\n\n"
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct{ name, event string }{
			{"success", success},
			{"rejection_does_not_replay", rejection},
		} {
			t.Run(fmt.Sprintf("passthrough=%t/%s", passthrough, tc.name), func(t *testing.T) {
				accounts, endpoint := astraMediaAccounts(service.AccountTypeOAuth, passthrough)
				// A second account could succeed, but a delivered tool result must
				// stay with the original account even on a pre-output refusal.
				upstream := &astraCodexToolUpstream{astraProCapturedUpstream: newAstraProCapturedUpstream(
					preContentSSEResponse(io.NopCloser(strings.NewReader(tc.event))),
					preContentSSEResponse(io.NopCloser(strings.NewReader(success))),
				)}
				h, _ := newSolToolsFailoverHandler(t, accounts, upstream)
				c, rec := newAstraProFailoverContext(t, body)
				allowMediaInput(t, c)
				c.Request.Header.Set(astraCodexLiteHeader, "true")
				h.Responses(c)

				urls, ids, bodies := upstream.snapshot()
				require.Equal(t, []int64{accounts[0].ID}, ids, rec.Body.String())
				require.Equal(t, []string{endpoint}, urls)
				require.Equal(t, "true", upstream.lite)
				require.Equal(t, "gpt-6.3-astra", gjson.GetBytes(bodies[0], "model").Str)
				input := gjson.GetBytes(bodies[0], "input")
				namespace := input.Get(`#(type=="additional_tools").tools.#(name=="functions")`)
				require.Equal(t, "namespace", namespace.Get("type").Str)
				require.Equal(t, "exec", namespace.Get(`tools.#(type=="custom").name`).Str)
				call := input.Get(`#(type=="custom_tool_call")`)
				result := input.Get(`#(type=="custom_tool_call_output")`)
				require.Equal(t, "exec", call.Get("name").Str)
				require.NotEmpty(t, call.Get("call_id").Str)
				require.Equal(t, call.Get("call_id").Str, result.Get("call_id").Str)
				require.JSONEq(t, astraCodexToolParts, result.Get("output").Raw)
				if tc.event == rejection {
					require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
					require.Equal(t, string(service.OpenAIMediaUnsupportedReason), gjson.GetBytes(rec.Body.Bytes(), "error.code").Str)
					return
				}
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "response.completed")
				require.Contains(t, rec.Body.String(), "clip answer")
			})
		}
	}
}

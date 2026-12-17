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

const (
	astraMediaParts = `[{"type":"input_text","text":"Frame and soundtrack at 0 s"},
		{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="},
		{"type":"input_audio","audio_url":"data:audio/pcm;base64,AAABAA==","format":{"type":"audio/pcm","sample_rate":16000}}]`
	astraMediaUser = `[{"type":"message","role":"user","content":` + astraMediaParts + `}]`
	astraMediaTool = `[{"type":"message","role":"user","content":"Describe the clip"},
		{"type":"function_call","name":"read_local_video","call_id":"fc_clip","arguments":"{}"},
		{"type":"function_call_output","call_id":"fc_clip","output":` + astraMediaParts + `}]`
	astraMediaSuccess = `{"id":"resp_clip","object":"response","model":"gpt-6.3-astra","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"clip answer"}]}],"usage":{"input_tokens":10,"output_tokens":3}}`
)

func astraMediaRequest(input string, stream bool) string {
	return fmt.Sprintf(`{"model":"gpt-6.3-astra","store":false,"stream":%t,
		"tools":[{"type":"function","name":"read_local_video","parameters":{"type":"object","properties":{}}}],
		"input":%s}`, stream, input)
}

func astraMediaAccounts(kind string, passthrough bool) ([]service.Account, string) {
	accounts := solToolsTestAccounts(true, true)
	endpoint := "https://upstream.example/v1/responses"
	for i := range accounts {
		delete(accounts[i].Credentials, "model_mapping")
		accounts[i].Extra["openai_passthrough"] = passthrough
		if kind == service.AccountTypeOAuth {
			accounts[i].Type = kind
			accounts[i].Credentials = map[string]any{"access_token": fmt.Sprintf("test-token-%d", i)}
			endpoint = astraProCodexURL
		}
	}
	return accounts, endpoint
}

func TestResponsesAstraMediaBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, kind := range []string{service.AccountTypeOAuth, service.AccountTypeAPIKey} {
		for _, passthrough := range []bool{false, true} {
			for _, tc := range []struct{ name, input string }{
				{"user", astraMediaUser},
				{"function_call_output", astraMediaTool},
			} {
				t.Run(fmt.Sprintf("%s/passthrough=%t/%s", kind, passthrough, tc.name), func(t *testing.T) {
					accounts, endpoint := astraMediaAccounts(kind, passthrough)
					upstream := newAstraProCapturedUpstream(&http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(astraMediaSuccess)),
					})
					h, _ := newSolToolsFailoverHandler(t, accounts[:1], upstream)
					c, rec := newAstraProFailoverContext(t, astraMediaRequest(tc.input, false))
					allowMediaInput(t, c)
					h.Responses(c)

					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					urls, _, bodies := upstream.snapshot()
					require.Equal(t, []string{endpoint}, urls)
					require.Equal(t, "gpt-6.3-astra", gjson.GetBytes(bodies[0], "model").Str)
					require.JSONEq(t, tc.input, gjson.GetBytes(bodies[0], "input").Raw)
					require.Equal(t, "clip answer", gjson.GetBytes(rec.Body.Bytes(), "output.0.content.0.text").Str)
				})
			}
		}
	}
}

func TestResponsesAstraAudioSSEFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, kind := range []string{service.AccountTypeOAuth, service.AccountTypeAPIKey} {
		for _, passthrough := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", kind, passthrough), func(t *testing.T) {
				testAstraAudioSSEFailover(t, kind, passthrough)
			})
		}
	}
}

func testAstraAudioSSEFailover(t *testing.T, kind string, passthrough bool) {
	const rejection = `{"message":"Audio input is not supported by this model.","type":"invalid_request_error","param":"input","code":"invalid_value"}`
	const bare = "event: error\ndata: " + `{"type":"error","error":` + rejection + `}` + "\n\n"
	const generic = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"Upstream request failed"}}}` + "\n\n"
	const failed = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"status":"failed","error":` + rejection + `}}` + "\n\n"
	const charged = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_charged","status":"failed","usage":{"input_tokens":9,"output_tokens":0},"error":` + rejection + `}}` + "\n\n"
	const chargedGeneric = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_charged","status":"failed","usage":{"input_tokens":9},"error":{"code":"upstream_error","message":"Upstream request failed"}}}` + "\n\n"
	const cacheOnly = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_charged","status":"failed","usage":{"cache_read_input_tokens":9},"error":` + rejection + `}}` + "\n\n"
	const success = "event: response.completed\ndata: " + `{"type":"response.completed","response":` + astraMediaSuccess + `}` + "\n\n"
	type streamCase struct {
		name, event, input string
		accounts           []int64
		terminal           string
	}
	cases := []streamCase{
		{"error", bare, astraMediaUser, []int64{1, 2}, "response.completed"},
		{"response.failed", failed, astraMediaUser, []int64{1, 2}, "response.completed"},
		{"tool_error", bare, astraMediaTool, []int64{1}, ""},
		{"tool_failed", failed, astraMediaTool, []int64{1}, ""},
		{"tool_error_then_generic", bare + generic, astraMediaTool, []int64{1}, ""},
		{"failed_with_usage", charged, astraMediaUser, []int64{1}, "response.failed"},
		{"failed_with_cache_only", cacheOnly, astraMediaUser, []int64{1}, "response.failed"},
		// All routes must wait for a definitive terminal after this specific audio refusal.
		{"error_then_failed", bare + failed, astraMediaUser, []int64{1, 2}, "response.completed"},
		{"error_then_generic_wrapper", bare + generic, astraMediaUser, []int64{1, 2}, "response.completed"},
		{"error_then_completed", bare + success, astraMediaUser, []int64{1}, "response.completed"},
		{"error_then_usage", bare + charged, astraMediaUser, []int64{1}, "response.failed"},
		{"error_then_generic_usage", bare + chargedGeneric, astraMediaUser, []int64{1}, "response.failed"},
		{"error_then_cache_only", bare + cacheOnly, astraMediaUser, []int64{1}, "response.failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			accounts, endpoint := astraMediaAccounts(kind, passthrough)
			upstream := newAstraProCapturedUpstream(
				preContentSSEResponse(io.NopCloser(strings.NewReader(tc.event))),
				preContentSSEResponse(io.NopCloser(strings.NewReader(success))),
			)
			h, _ := newSolToolsFailoverHandler(t, accounts, upstream)
			c, rec := newAstraProFailoverContext(t, astraMediaRequest(tc.input, true))
			allowMediaInput(t, c)
			h.Responses(c)

			urls, ids, bodies := upstream.snapshot()
			require.Equal(t, tc.accounts, ids, rec.Body.String())
			for i, body := range bodies {
				require.Equal(t, endpoint, urls[i])
				require.JSONEq(t, tc.input, gjson.GetBytes(body, "input").Raw)
			}
			if tc.terminal == "" {
				require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				require.Equal(t, string(service.OpenAIMediaUnsupportedReason), gjson.GetBytes(rec.Body.Bytes(), "error.code").Str)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "event: error")
			require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"`+tc.terminal+`"`), rec.Body.String())
			if tc.terminal == "response.failed" {
				require.Contains(t, rec.Body.String(), "resp_charged")
				require.NotContains(t, rec.Body.String(), "response.completed")
				return
			}
			require.Contains(t, rec.Body.String(), "clip answer")
			require.NotContains(t, rec.Body.String(), "Audio input is not supported")
			require.NotContains(t, rec.Body.String(), "response.failed")
		})
	}
	const delta = "event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","delta":"partial clip"}` + "\n\n"
	for _, tc := range []struct {
		name string
		body io.Reader
	}{
		{"error_then_read_failure", io.MultiReader(strings.NewReader(bare), unexpectedEOFReader{})},
		{"output_before_rejection", strings.NewReader(delta + bare + failed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts, _ := astraMediaAccounts(kind, passthrough)
			upstream := newAstraProCapturedUpstream(
				preContentSSEResponse(io.NopCloser(tc.body)),
				preContentSSEResponse(io.NopCloser(strings.NewReader(success))),
			)
			h, _ := newSolToolsFailoverHandler(t, accounts, upstream)
			c, rec := newAstraProFailoverContext(t, astraMediaRequest(astraMediaUser, true))
			allowMediaInput(t, c)
			h.Responses(c)

			_, ids, _ := upstream.snapshot()
			require.Equal(t, []int64{1}, ids, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "clip answer")
			if tc.name == "output_before_rejection" {
				require.Contains(t, rec.Body.String(), "partial clip")
				require.Contains(t, rec.Body.String(), "response.failed")
			}
		})
	}
}

//go:build unit

package service

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBufferedAudioFailureObservedUsage(t *testing.T) {
	const audio = `{"model":"gpt-6.3-astra","instructions":"test","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,AA=="}]}]}`
	const text = `{"model":"gpt-6.3-astra","instructions":"test","stream":false,"input":"hello"}`
	const prior = "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":12}}}` + "\n\n"
	const generic = "data: " + `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_error","message":"Upstream request failed"}}}` + "\n\n"
	const failed = "data: " + `{"type":"response.failed","response":{"status":"failed","usage":{"input_tokens":18,"output_tokens":3},"error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"Audio input is not supported by this model."}}}` + "\n\n"
	for _, kind := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		for _, pass := range []bool{false, true} {
			for _, tc := range []struct {
				name, body, events string
				input, output      int
			}{
				{"progressive", audio, prior + generic, 12, 0},
				{"terminal", audio, failed, 18, 3},
				{"terminal_replaces_progress", audio, prior + failed, 18, 3},
				{"zero_does_not_create_charge", audio, strings.ReplaceAll(strings.ReplaceAll(failed, ":18", ":0"), ":3", ":0"), 0, 0},
				{"non_audio_unchanged", text, failed, 0, 0},
			} {
				t.Run(fmt.Sprintf("%s/pass=%t/%s", kind, pass, tc.name), func(t *testing.T) {
					resp := newOpenAIRejectedFieldTestResponse(http.StatusOK, tc.events)
					resp.Header.Set("Content-Type", "text/event-stream")
					resp.Header.Set("X-Request-Id", "req_failed_audio")
					upstream := &httpUpstreamRecorder{responses: []*http.Response{resp}}
					gateway := newOpenAIRejectedFieldTestService(upstream)
					body := []byte(tc.body)
					c := newOpenAIRejectedFieldTestContext(body)
					ctx := gateway.WithOpenAIMediaRequest(c.Request.Context(), body)
					c.Request = c.Request.WithContext(ctx)
					account := newOpenAIRejectedFieldTestAccount()
					if kind == AccountTypeOAuth {
						account = newOpenAIOAuthNamespaceTestAccount()
						account.Extra = map[string]any{}
					}
					account.Extra["openai_passthrough"] = pass
					result, err := gateway.Forward(ctx, c, account, body)
					require.Error(t, err)
					require.Len(t, upstream.bodies, 1)
					if tc.events == prior+generic {
						require.Equal(t, http.StatusBadGateway, c.Writer.Status())
					} else {
						require.Equal(t, http.StatusBadRequest, c.Writer.Status())
						require.True(t, IsOpsRequestScopedError(c))
					}
					var retry *UpstreamFailoverError
					require.NotErrorAs(t, err, &retry)
					if tc.input == 0 {
						require.Nil(t, result)
						return
					}
					require.NotNil(t, result)
					require.True(t, result.ObservedUsageOnError)
					require.True(t, result.SLAExcluded)
					require.Equal(t, "req_failed_audio", result.RequestID)
					require.Equal(t, tc.input, result.Usage.InputTokens)
					require.Equal(t, tc.output, result.Usage.OutputTokens)
					require.Empty(t, result.TurnUsages)
				})
			}
		}
	}
}

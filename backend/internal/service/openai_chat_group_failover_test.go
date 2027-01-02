//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func chatGroupFixture(t *testing.T, stream bool) (*APIKeyGroupFailover, *gin.Context, *Account) {
	t.Helper()
	const path = "/v1/chat/completions"
	state := NewAPIKeyGroupFailover()
	id := int64(1)
	key := &APIKey{ID: 7, UserID: 8, User: &User{ID: 8}, GroupID: &id, GroupIDs: []int64{1, 2}, Group: &Group{ID: 1, Platform: PlatformOpenAI}}
	body := fmt.Sprintf(`{"model":"gpt-5.1","messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
	require.True(t, state.ActivateForPath(context.Background(), key, []byte(body), true, path))
	state.Select(key)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(WithAPIKeyGroupFailover(context.Background(), state))
	state.beginUpstreamAttempt()
	state.observeUpstreamResult(c.Request.Context(), &http.Response{StatusCode: http.StatusOK}, nil)
	return state, c, &Account{ID: 11, Type: AccountTypeAPIKey, Platform: PlatformOpenAI}
}

func TestChatGroupFailoverStreamBoundaries(t *testing.T) {
	for _, raw := range []bool{true, false} {
		for _, mode := range []string{"error", "truncated", "timeout"} {
			for _, metered := range []bool{false, true} {
				for _, output := range []bool{false, true} {
					t.Run(fmt.Sprintf("raw=%t/%s/metered=%t/output=%t", raw, mode, metered, output), func(t *testing.T) {
						state, c, account := chatGroupFixture(t, true)
						var data, usage string
						if output {
							if raw {
								data = `data: {"choices":[{"index":0,"delta":{"content":"hello"}}]}` + "\n\n"
							} else {
								data = `data: {"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
							}
						}
						if metered {
							usage = `,"usage":{"input_tokens":7,"output_tokens":3}`
						}
						var cause error = io.EOF
						switch mode {
						case "error":
							data += `data: {"type":"error","error":{"type":"server_error","message":"temporary failure, try again"}` + usage + `,"model":"echo","service_tier":"priority"` + "}\n\n"
						case "truncated", "timeout":
							// The site's own configured idle timeout, never a group timer.
							if mode == "timeout" {
								cause = errOpenAISSEIdle
							}
							if metered {
								// A full, metered JSON object followed by a reset before
								// the SSE frame delimiter must not be replayed.
								data += `data: {"type":"error","error":{"message":"temporary failure"}` + usage + `,"model":"echo","service_tier":"priority"` + "}\n"
							}
						}
						resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(io.MultiReader(strings.NewReader(data), iotest.ErrReader(cause)))}
						svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
						var result *OpenAIForwardResult
						var err error
						if raw {
							result, err = svc.streamRawChatCompletions(c, resp, account, "gpt-5.1", "gpt-5.1", "gpt-5.1", nil, nil, time.Now(), 100)
						} else {
							result, err = svc.handleChatStreamingResponse(resp, c, account, "gpt-5.1", "gpt-5.1", "gpt-5.1", time.Now(), 100)
						}
						require.Error(t, err)
						if output {
							require.True(t, c.Writer.Written())
						}
						if metered || output {
							require.NotNil(t, result, "the handler must receive staged results")
							require.True(t, result.ObservedUsageOnError && result.SLAExcluded, "a staged partial is a metered failure")
							if metered {
								require.Equal(t, 7, result.Usage.InputTokens)
								require.Equal(t, 3, result.Usage.OutputTokens)
								if mode == "error" {
									require.Equal(t, "echo", result.UpstreamResponseModel, "complete error frame model evidence")
									if raw {
										require.Equal(t, "priority", result.UpstreamResponseServiceTier, "untyped raw frame tier evidence")
									}
								} else if raw {
									// A raw frame cut before its delimiter settles its usage but is no
									// response evidence (the bridge flushes it as an error event instead).
									require.Empty(t, result.UpstreamResponseModel, "an incomplete frame is not model evidence")
									require.Empty(t, result.UpstreamResponseServiceTier, "an incomplete frame is not tier evidence")
								}
							}
							return
						}
						var failure *UpstreamFailoverError
						require.ErrorAs(t, err, &failure)
						require.Nil(t, result)
						require.False(t, c.Writer.Written())
						require.True(t, state.ForwardFailure(c.Request.Context()))
						if mode == "timeout" {
							require.True(t, failure.HeaderTimeoutSubmitted)
						}
					})
				}
			}
		}
	}
}

func TestChatGroupFailoverBufferedPreservesProgress(t *testing.T) {
	for _, event := range []string{
		`{"type":"response.in_progress","response":{"usage":{"input_tokens":5,"output_tokens":2}}}`,
		`{"type":"response.output_text.delta","delta":"staged"}`,
		`{"type":"response.reasoning_text.delta","delta":"staged"}`,
	} {
		t.Run(event, func(t *testing.T) {
			state, c, account := chatGroupFixture(t, false)
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
			body := "data: " + event + "\n\n" + `data: {"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"temporary failure, please retry"},"usage":{"input_tokens":0,"output_tokens":0}}}` + "\n\n"
			resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
			result, err := svc.handleChatBufferedStreamingResponse(resp, c, account, "gpt-5.1", "gpt-5.1", "gpt-5.1", time.Now())
			require.Error(t, err)
			require.NotNil(t, result)
			if strings.Contains(event, "usage") {
				require.Equal(t, 5, result.Usage.InputTokens)
				require.Equal(t, 2, result.Usage.OutputTokens)
			}
			require.False(t, state.ForwardFailure(c.Request.Context()))
		})
	}
}

func TestChatGroupFailoverClearsPriorTransportEvidence(t *testing.T) {
	state, c, account := chatGroupFixture(t, false)
	// Admission can fail locally before reaching the next network send.
	account.Credentials = map[string]any{}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	result, err := svc.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(`{"model":"gpt-5.1","messages":[{"role":"user","content":"hello"}]}`), "", "")
	require.Error(t, err)
	require.Nil(t, result)
	require.False(t, state.ForwardFailure(c.Request.Context()))
}

func TestChatGroupFailoverAliasPathGuard(t *testing.T) {
	// The route coordinator admits both the versioned and the bare alias.
	for _, path := range []string{"/v1/chat/completions", "/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			state, c, account := chatGroupFixture(t, true)
			c.Request.URL.Path = path
			body := `data: {"type":"error","error":{"type":"server_error","message":"temporary failure, try again"}}` + "\n\n"
			resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
			result, err := svc.streamRawChatCompletions(c, resp, account, "model", "model", "model", nil, nil, time.Now(), 30)
			var failure *UpstreamFailoverError
			require.ErrorAs(t, err, &failure)
			require.Nil(t, result)
			require.False(t, c.Writer.Written())
			require.True(t, state.ForwardFailure(c.Request.Context()))
		})
	}
}

func TestChatGroupFailoverDisabledOrOtherPlatform(t *testing.T) {
	for _, platform := range []string{PlatformOpenAI, PlatformGrok} {
		t.Run(platform, func(t *testing.T) {
			state, c, account := chatGroupFixture(t, true)
			account.Platform = platform
			if platform == PlatformOpenAI {
				state.Close()
			}
			body := `data: {"type":"error","error":{"message":"temporary failure, please retry"}}` + "\n\n"
			resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
			result, err := svc.streamRawChatCompletions(c, resp, account, "model", "model", "model", nil, nil, time.Now(), 30)
			require.Error(t, err)
			var failure *UpstreamFailoverError
			require.False(t, errors.As(err, &failure))
			require.NotNil(t, result)
			require.False(t, result.ObservedUsageOnError || result.SLAExcluded, "switch off keeps the original accounting")
			require.True(t, c.Writer.Written())
		})
	}
}

// A metered upstream error settles with the attempt's final outbound tier and
// effort plus the response evidence from the error body; it never replays and
// never counts as a successful SLA sample.
func TestChatGroupFailoverMeteredErrorKeepsBillingMeta(t *testing.T) {
	state, c, account := chatGroupFixture(t, true)
	body := []byte(`{"error":{"message":"temporary failure"},"usage":{"input_tokens":7,"output_tokens":3},"model":"gpt-5.1-echo","service_tier":"priority"}`)
	resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}
	tier, effort := "flex", "high"
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	partial, err := svc.chatGroupMeteredError(c, account, resp, body, true, chatGroupErrorMeta{"gpt-5.1", "gpt-5.1", "gpt-5.1", &tier, &effort, "/v1/chat/completions", true, time.Now()})
	require.Error(t, err)
	require.NotNil(t, partial)
	require.Equal(t, 7, partial.Usage.InputTokens)
	require.Equal(t, 3, partial.Usage.OutputTokens)
	require.Equal(t, "flex", *partial.ServiceTier, "final outbound tier")
	require.Equal(t, "high", *partial.ReasoningEffort, "final outbound effort")
	require.Equal(t, "gpt-5.1-echo", partial.UpstreamResponseModel, "response model evidence")
	require.Equal(t, "priority", partial.UpstreamResponseServiceTier, "response tier evidence")
	require.Equal(t, "/v1/chat/completions", partial.UpstreamEndpoint)
	require.Equal(t, "/v1/chat/completions", GetActualOpenAIUpstreamEndpoint(c))
	require.True(t, partial.Stream)
	require.True(t, partial.ObservedUsageOnError)
	require.True(t, partial.SLAExcluded)
	require.True(t, c.Writer.Written(), "the Chat Completions error envelope is the final response")
	require.False(t, state.ForwardFailure(c.Request.Context()), "a metered error never replays")
}

// Even after SSE headers, progressive usage stops both the request's
// first-output timer and replay without canceling the ongoing stream.
func TestChatGroupFailoverSiteTimeoutRespectsProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, c, account := chatGroupFixture(t, true)
		pool := &failoverPool{accounts: []Account{*relayTestAccount(account.ID, "https://a.example")}}
		flow := enabledTestFailover()
		selection, _, err := flow.choose(c.Request.Context(), pool.choice(nil))
		require.NoError(t, err)
		ctx := WithRequestFailover(c.Request.Context(), flow)
		req := generationRequest(t, ctx, "/v1/chat/completions", `{"model":"gpt-5.4","stream":true}`, nil)
		const usageFrame = "data: {\"usage\":{\"prompt_tokens\":7}}\n\n"
		const done = "data: [DONE]\n\n"
		resp, err := sendWithFailover(req, selection.Account, func(req *http.Request) (*http.Response, error) {
			return scriptedStream(req, io.EOF, scriptedChunk{time.Second, usageFrame}, scriptedChunk{time.Minute, done}), nil
		})
		require.NoError(t, err)
		defer resp.Body.Close()
		buf := make([]byte, len(usageFrame))
		_, err = io.ReadFull(resp.Body, buf)
		require.NoError(t, err)
		observed, ok := extractOpenAIUsageFromJSONBytes(bytes.TrimSpace(bytes.TrimPrefix(buf, []byte("data:"))))
		require.True(t, ok)
		require.Equal(t, 7, observed.InputTokens)
		state.observeProgress(&observed, false)
		tail, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, done, string(tail))
		require.False(t, state.ForwardFailure(ctx))
	})
}

// The site's own RequestFailover first-output limit is the only silence timer:
// the group logic never cuts a slow attempt on its own. With group failover
// active, the normal 30 s (high effort 120 s) limit still fires as a
// firstOutputTimeoutError, both while waiting for headers and after an SSE
// stream opened without output; it is never a 15 s group cutover, and the
// extra group attempts add no header-timeout surcharge. Usage observed on the
// stream still forbids replay (see the lifecycle tests).
func TestChatGroupFailoverSiteFirstOutputTimeoutUnchanged(t *testing.T) {
	const (
		opening = "event: response.created\ndata: {\"type\":\"response.created\"}\n\n"
		silent  = `{"model":"gpt-5.4","stream":true}`
		high    = `{"model":"gpt-5.4","stream":true,"reasoning":{"effort":"high"}}`
	)
	for _, tc := range []struct {
		name   string
		body   string
		answer func(*http.Request) (*http.Response, error)
		want   time.Duration
	}{
		{"no response headers", silent, func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}, 30 * time.Second},
		{"stream open, no output", silent, func(req *http.Request) (*http.Response, error) {
			return scriptedStream(req, nil, scriptedChunk{time.Second, opening}, scriptedChunk{time.Second, ": ping\n\n"}), nil
		}, 30 * time.Second},
		{"high effort waits longer", high, func(req *http.Request) (*http.Response, error) {
			return scriptedStream(req, nil, scriptedChunk{time.Second, opening}, scriptedChunk{time.Second, ": ping\n\n"}), nil
		}, 120 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				state, c, account := chatGroupFixture(t, true)
				pool := &failoverPool{accounts: []Account{*relayTestAccount(account.ID, "https://a.example")}}
				flow := enabledTestFailover()
				selection, _, err := flow.choose(c.Request.Context(), pool.choice(nil))
				require.NoError(t, err)
				ctx := WithRequestFailover(c.Request.Context(), flow)
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://a.example/v1/chat/completions", strings.NewReader(tc.body))
				require.NoError(t, err)
				req, guard := guardGroupFailoverAttempt(req)
				require.NotNil(t, guard)
				defer guard.close()
				begin := time.Now()
				resp, err := sendWithFailover(req, selection.Account, tc.answer)
				if tc.name == "no response headers" {
					require.Nil(t, resp)
				} else {
					require.NoError(t, err)
					require.NotNil(t, resp)
					defer resp.Body.Close()
					require.Zero(t, time.Since(begin), "do not hide the body in transport read-ahead")
					var data []byte
					data, err = io.ReadAll(resp.Body)
					require.Equal(t, opening+": ping\n\n", string(data))
				}
				elapsed := time.Since(begin)
				var timeout *firstOutputTimeoutError
				require.ErrorAs(t, err, &timeout)
				require.Equal(t, tc.want, timeout.limit)
				require.Equal(t, tc.want, elapsed, "the site's configured limit fires, not a group timer")
				require.NotErrorIs(t, err, context.Canceled)
				require.Zero(t, state.HeaderTimeoutRetries(), "no group cutover surcharge")
			})
		})
	}
}

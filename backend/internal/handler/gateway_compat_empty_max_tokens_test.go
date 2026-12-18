//go:build unit

package handler

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayCompatibilityHandlers_MaxTokensResponseAndBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	opus, err := os.ReadFile("../service/testdata/anthropic_empty_max_tokens/opus5_hi.sse")
	require.NoError(t, err)
	haiku, err := os.ReadFile("../service/testdata/anthropic_empty_max_tokens/haiku45_zh.sse")
	require.NoError(t, err)
	const textDelta = "event: content_block_delta\ndata: " +
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}` + "\n\n"

	const lateDelta = "event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}` + "\n\n"
	for _, tc := range []struct {
		name, sse, text string
		input, output   int
		wantError       string
	}{
		{name: "empty_opus", sse: string(opus), input: 8, output: 1},
		{name: "empty_haiku", sse: string(haiku), input: 21, output: 1},
		{name: "empty_zero_output", sse: strings.Replace(string(opus), `"output_tokens":1,"output_tokens_details"`, `"output_tokens":0,"output_tokens_details"`, 1), input: 8},
		{name: "empty_end_turn", sse: strings.Replace(string(opus), `"max_tokens"`, `"end_turn"`, 1), input: 8, output: 1, wantError: "upstream stream ended without semantic content"},
		{name: "late_stop_reason", sse: string(opus) + lateDelta, input: 8, output: 1, wantError: "upstream stream ended without semantic content"},
		{name: "missing_final_output", sse: strings.Replace(string(opus), `,"output_tokens":1,"output_tokens_details"`, `,"output_tokens_details"`, 1), input: 8, output: 1, wantError: "upstream stream ended without complete usage"},
		{name: "truncated_text", sse: strings.Replace(string(opus), "event: content_block_stop", textDelta+"event: content_block_stop", 1), text: "Hi", input: 8, output: 1},
	} {
		for _, endpoint := range []string{"chat/completions", "responses"} {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/stream=%t", tc.name, endpoint, stream), func(t *testing.T) {
					request := fmt.Sprintf(`{"model":"claude-sonnet-4.5","stream":%t,"input":"hello"}`, stream)
					if endpoint == "chat/completions" {
						options := ""
						if stream {
							options = `,"stream_options":{"include_usage":true}`
						}
						request = fmt.Sprintf(`{"model":"claude-sonnet-4.5","stream":%t,"max_tokens":1,"messages":[{"role":"user","content":"hello"}]%s}`, stream, options)
					}
					run := runCompatStreamUsageRequest(t, endpoint, request, tc.sse, true, nil, "")
					out := run.rec.Body.String()
					if tc.wantError != "" {
						if stream {
							require.Equal(t, http.StatusOK, run.rec.Code)
							_, failure := compatStreamUsageMarkers(endpoint)
							require.Equal(t, 1, strings.Count(out, failure))
							require.NotContains(t, out, "data: [DONE]")
							require.NotContains(t, out, "event: response.incomplete")
						} else {
							require.Equal(t, http.StatusBadGateway, run.rec.Code)
						}
						require.Contains(t, out, tc.wantError)
					} else {
						require.Equal(t, http.StatusOK, run.rec.Code, out)
						require.NotContains(t, out, "stream_protocol_error")
						assertCompatMaxTokensResponse(t, out, endpoint, stream, tc.text, tc.input, tc.output)
					}

					require.Equal(t, 1, run.upstream.calls, "no replay")
					run.billingRepo.mu.Lock()
					defer run.billingRepo.mu.Unlock()
					require.Len(t, run.billingRepo.commands, 1, "one billing submission")
					cmd := run.billingRepo.commands[0]
					require.Equal(t, tc.input, cmd.InputTokens)
					require.Equal(t, tc.output, cmd.OutputTokens)
					require.Positive(t, cmd.BalanceCost, "the measured tokens are charged")
					require.Len(t, run.usageRepo.created, 1, "one usage log")
					log := <-run.usageRepo.created
					require.Equal(t, tc.input, log.InputTokens)
					require.Equal(t, tc.output, log.OutputTokens)
					require.Equal(t, stream, log.Stream)
				})
			}
		}
	}
}

func TestGatewayCompatibilityHandlers_FirstStopSequenceBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fixture, err := os.ReadFile("../service/testdata/anthropic_empty_max_tokens/sonnet55_hi.sse")
	require.NoError(t, err)
	sse := strings.Replace(string(fixture), `"stop_reason":"max_tokens","stop_sequence":null`, `"stop_reason":"stop_sequence","stop_sequence":"5"`, 1)
	// The initial estimate is 1. Only message_delta carries the final count.
	sse = strings.Replace(sse, `"output_tokens":1,"output_tokens_details"`, `"output_tokens":0,"output_tokens_details"`, 1)
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", endpoint, stream), func(t *testing.T) {
				request := fmt.Sprintf(`{"model":"claude-sonnet-5-5","stream":%t,"stop":"5","input":"hello"}`, stream)
				if endpoint == "chat/completions" {
					request = fmt.Sprintf(`{"model":"claude-sonnet-5-5","stream":%t,"stop":["5"],"messages":[{"role":"user","content":"hello"}]}`, stream)
				}
				run := runCompatStreamUsageRequest(t, endpoint, request, sse, true, nil, "")
				out := run.rec.Body.String()
				require.Equal(t, http.StatusOK, run.rec.Code, out)
				require.NotContains(t, out, "stream_protocol_error")
				if endpoint == "chat/completions" {
					require.Contains(t, out, `"finish_reason":"stop"`)
					require.Contains(t, out, `"completion_tokens":0`)
					if stream {
						require.Equal(t, 1, strings.Count(out, "data: [DONE]"))
					}
				} else {
					require.Contains(t, out, `"status":"completed"`)
					require.Contains(t, out, `"output_tokens":0`)
					if stream {
						require.Equal(t, 1, strings.Count(out, "event: response.completed\n"))
					}
				}
				require.Equal(t, 1, run.upstream.calls)
				run.billingRepo.mu.Lock()
				defer run.billingRepo.mu.Unlock()
				require.Len(t, run.billingRepo.commands, 1)
				require.Equal(t, 10, run.billingRepo.commands[0].InputTokens)
				require.Zero(t, run.billingRepo.commands[0].OutputTokens)
				require.Len(t, run.usageRepo.created, 1)
				log := <-run.usageRepo.created
				require.Equal(t, 10, log.InputTokens)
				require.Zero(t, log.OutputTokens)
			})
		}
	}
}

func assertCompatMaxTokensResponse(t *testing.T, out, endpoint string, stream bool, text string, input, output int) {
	t.Helper()
	if endpoint == "chat/completions" {
		if !stream {
			require.Equal(t, "length", gjson.Get(out, "choices.0.finish_reason").String())
			message := gjson.Get(out, "choices.0.message")
			require.Equal(t, "assistant", message.Get("role").String())
			if text == "" {
				require.Equal(t, "null", message.Get("content").Raw)
			} else {
				require.Equal(t, text, message.Get("content").String())
			}
			assertCompatMaxTokensUsage(t, gjson.Get(out, "usage"), "prompt_tokens", "completion_tokens", input, output)
			return
		}
		require.Equal(t, 1, strings.Count(out, "data: [DONE]"))
		require.True(t, strings.HasSuffix(out, "data: [DONE]\n\n"), out)
		var chunks []gjson.Result
		for _, line := range strings.Split(out, "\n") {
			if data, ok := strings.CutPrefix(line, "data: "); ok && data != "[DONE]" {
				require.True(t, gjson.Valid(data), line)
				chunk := gjson.Parse(data)
				require.False(t, chunk.Get("error").Exists(), line)
				chunks = append(chunks, chunk)
			}
		}
		require.GreaterOrEqual(t, len(chunks), 3, "role, finish, and usage chunks")
		require.Equal(t, "assistant", chunks[0].Get("choices.0.delta.role").String())
		var content strings.Builder
		for _, chunk := range chunks[:len(chunks)-2] {
			require.Empty(t, chunk.Get("choices.0.finish_reason").String())
			content.WriteString(chunk.Get("choices.0.delta.content").String())
		}
		require.Equal(t, text, content.String())
		require.Equal(t, "length", chunks[len(chunks)-2].Get("choices.0.finish_reason").String())
		last := chunks[len(chunks)-1]
		require.Equal(t, "[]", last.Get("choices").Raw)
		assertCompatMaxTokensUsage(t, last.Get("usage"), "prompt_tokens", "completion_tokens", input, output)
		return
	}

	if stream {
		require.NotContains(t, out, "event: response.failed")
		require.Equal(t, 1, strings.Count(out, "event: response.incomplete\n"))
		last := strings.Split(strings.TrimSpace(out), "\n\n")
		for _, frame := range last {
			event, data, ok := strings.Cut(frame, "\ndata: ")
			if !ok {
				continue
			}
			switch event {
			case "event: response.content_part.added", "event: response.content_part.done":
				require.Equal(t, gjson.String, gjson.Get(data, "part.text").Type, frame)
			case "event: response.output_text.done":
				require.Equal(t, gjson.String, gjson.Get(data, "text").Type, frame)
			}
		}
		event, data, ok := strings.Cut(last[len(last)-1], "\ndata: ")
		require.True(t, ok, out)
		require.Equal(t, "event: response.incomplete", event)
		require.Equal(t, "response.incomplete", gjson.Get(data, "type").String())
		out = gjson.Get(data, "response").Raw
	}
	require.Equal(t, "incomplete", gjson.Get(out, "status").String())
	require.Equal(t, "max_output_tokens", gjson.Get(out, "incomplete_details.reason").String())
	require.Equal(t, "assistant", gjson.Get(out, "output.0.role").String())
	require.Equal(t, "output_text", gjson.Get(out, "output.0.content.0.type").String())
	part := gjson.Get(out, "output.0.content.0")
	require.Equal(t, gjson.String, part.Get("text").Type, "output_text.text must be present even when empty: %s", part.Raw)
	require.Equal(t, text, part.Get("text").String())
	require.Equal(t, "[]", part.Get("annotations").Raw)
	assertCompatMaxTokensUsage(t, gjson.Get(out, "usage"), "input_tokens", "output_tokens", input, output)
}

func assertCompatMaxTokensUsage(t *testing.T, usage gjson.Result, inputKey, outputKey string, input, output int) {
	t.Helper()
	require.Equal(t, fmt.Sprint(input), usage.Get(inputKey).Raw)
	require.Equal(t, fmt.Sprint(output), usage.Get(outputKey).Raw)
	require.Equal(t, fmt.Sprint(input+output), usage.Get("total_tokens").Raw)
}

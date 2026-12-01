package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAI400HistoricalAgentSummarySurvives(t *testing.T) {
	for _, summary := range []string{`"fixture retained task decision"`, `[{"type":"summary_text","text":"fixture retained task decision"}]`} {
		input := `[{"type":"agent_message","encrypted_content":"fixture-old-state","content":"visible context","summary":` + summary + `},{"role":"user","content":"continue the recorded decision"}]`
		body := history400Body(input, false)
		clean, changed, reason := inspectOpenAI400HistoryOmission(body, true)
		require.True(t, changed)
		require.Empty(t, reason)
		require.Contains(t, string(clean), "fixture retained task decision", "a supplied summary must not disappear during recovery")
		require.Contains(t, string(clean), "visible context")
		require.NotContains(t, string(clean), "fixture-old-state")
		require.JSONEq(t, gjson.GetBytes(body, "input.1").Raw, gjson.GetBytes(clean, "input.1").Raw)
	}
	for _, summary := range []string{`{"unrecognized":"do not discard"}`, `[{"type":"image","url":"fixture-attachment"}]`} {
		body := history400Body(`[{"type":"agent_message","encrypted_content":"fixture-old-state","summary":`+summary+`},{"role":"user","content":"continue"}]`, false)
		clean, changed, reason := inspectOpenAI400HistoryOmission(body, true)
		require.False(t, changed)
		require.Equal(t, "agent_content_unsupported", reason)
		require.Equal(t, body, clean)
	}
}

func TestOpenAI400ReadableCheckpointForward(t *testing.T) {
	for _, kind := range []string{"compaction", "compaction_summary"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", kind, stream), func(t *testing.T) {
				input := `[{"type":"` + kind + `","status":"completed","encrypted_content":"fixture-old-checkpoint","summary":[{"type":"summary_text","text":"The recorded job IDs must remain unchanged."}],"content":"The previous patch was already applied."},{"type":"function_call","call_id":"fixture-call","name":"apply_patch","arguments":"{\"sequence\":9007199254740993}"},{"type":"function_call_output","call_id":"fixture-call","output":"already completed"},{"role":"user","content":"Continue from these decisions without repeating the patch."}]`
				body := history400Body(input, stream)
				success := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"resp_checkpoint","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`))}
				if stream {
					success = newStreamLineageSSEResponse(streamLineageDoneEvent)
				}
				upstream := &httpUpstreamSequenceRecorder{responses: []*http.Response{
					{StatusCode: 400, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(history400Failure))}, success,
				}}
				svc := newStreamLineageHTTPService(upstream)
				enableHistory400(svc, true)
				c, _ := newStreamLineageTestContext("readable-checkpoint")
				c.Set("api_key", &APIKey{ID: 7, AllowLongContext: true})
				ctx := svc.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "readable-checkpoint", "gpt-5.1")
				c.Request = c.Request.WithContext(ctx)
				_, err := svc.Forward(ctx, c, newStreamLineageHTTPAccount(), body)
				require.NoError(t, err)
				require.Equal(t, 2, upstream.callCount, "exactly one same-account replacement after explicit rejection")
				last := upstream.bodies[1]
				require.NotContains(t, string(last), "fixture-old-checkpoint")
				require.Contains(t, string(last), "The recorded job IDs must remain unchanged.")
				require.Contains(t, string(last), "The previous patch was already applied.")
				require.Contains(t, string(last), openAIHistoricalCiphertextOmitted)
				for _, path := range []string{"input.1", "input.2", "input.3", "model", "stream"} {
					require.JSONEq(t, gjson.GetBytes(upstream.bodies[0], path).Raw, gjson.GetBytes(last, path).Raw, path)
				}
				require.Equal(t, upstream.reqs[0].URL.String(), upstream.reqs[1].URL.String())
				require.Equal(t, upstream.reqs[0].Header.Get("Authorization"), upstream.reqs[1].Header.Get("Authorization"))
				require.Contains(t, string(body), "fixture-old-checkpoint", "caller input stays intact")
				_, again, _ := inspectOpenAI400HistoryOmission(last, true)
				require.False(t, again)
			})
		}
	}
}

func TestOpenAI400ReadableCheckpointBoundaries(t *testing.T) {
	const readable = `{"type":"compaction","encrypted_content":"fixture-checkpoint","summary":"keep this decision"}`
	const task = `{"role":"user","content":"continue this task"}`
	for _, input := range []string{
		`[` + task + `,` + readable + `]`,
		`[{"type":"compaction","encrypted_content":"opaque-only"},` + task + `]`,
		`[{"type":"compaction","encrypted_content":"opaque","summary":"  "},` + task + `]`,
		`[{"type":"compaction","encrypted_content":"opaque","status":"in_progress","summary":"partial"},` + task + `]`,
		`[{"type":"compaction","encrypted_content":"opaque","summary":"partial","tools":[]},` + task + `]`,
		`[{"type":"compaction","encrypted_content":"opaque","summary":[{"type":"image","url":"fixture"}]},` + task + `]`,
		`[{"type":"compaction","encrypted_content":{},"summary":"visible"},` + task + `]`,
		`[{"type":"compaction","summary":"visible but no rejected ciphertext"},` + task + `]`,
		`[` + readable + `,` + task + `,{"type":"reasoning","encrypted_content":"current"}]`,
	} {
		body := history400Body(input, false)
		clean, changed, _ := inspectOpenAI400HistoryOmission(body, true)
		require.False(t, changed, input)
		require.Equal(t, body, clean, "no partial transformation on refusal")
	}
	body := history400Body(`[`+readable+`,`+task+`]`, false)
	clean, changed, reason := inspectOpenAI400HistoryOmission(body, false)
	require.False(t, changed, "precise recovery policy must not gain lossy compaction")
	require.Equal(t, "provider_compaction", reason)
	require.Equal(t, body, clean)
}

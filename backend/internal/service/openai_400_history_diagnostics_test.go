package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAI400HistoryRefusalSubreasons(t *testing.T) {
	const old = `{"type":"reasoning","encrypted_content":"fixture-old-private","summary":[]}`
	const task = `{"role":"user","content":"fixture current task"}`
	for _, tc := range []struct {
		name, body, reason string
	}{
		{"invalid JSON", `{"input":[`, "invalid_json"},
		{"duplicate key", `{"input":[],"input":[]}`, "invalid_json"},
		{"pointer", `{"previous_response_id":"fixture-private-pointer","input":[` + old + `,` + task + `]}`, "provider_pointer"},
		{"conversation", `{"conversation":"fixture-private-conversation","input":[` + old + `,` + task + `]}`, "provider_pointer"},
		{"string input", `{"input":"fixture private task"}`, "input_not_array"},
		{"reference", `{"input":[{"type":"item_reference","id":"fixture-private-item"},` + task + `]}`, "provider_reference"},
		{"compaction", `{"input":[{"type":"compaction","encrypted_content":"fixture-private-compaction"},` + task + `]}`, "provider_compaction"},
		{"compaction summary", `{"input":[{"type":"compaction_summary","encrypted_content":"fixture-private-compaction"},` + task + `]}`, "provider_compaction"},
		{"no task", `{"input":[` + old + `]}`, "current_task_missing"},
		{"unreadable task", `{"input":[` + old + `,{"role":"user","content":[]}]}`, "current_task_unreadable"},
		{"invalid ciphertext", `{"input":[{"type":"reasoning","encrypted_content":{}},` + task + `]}`, "ciphertext_not_string"},
		{"current reasoning", `{"input":[` + task + `,` + old + `]}`, "current_reasoning_ciphertext"},
		{"current agent", `{"input":[{"type":"agent_message","encrypted_content":"fixture-private-agent","content":"fixture current task"}]}`, "current_agent_ciphertext"},
		{"current unknown", `{"input":[` + task + `,{"type":"fixture-private-kind","encrypted_content":"fixture-private"}]}`, "current_other_ciphertext"},
		{"historical unknown", `{"input":[{"type":"fixture-private-kind","encrypted_content":"fixture-private"},` + task + `]}`, "ciphertext_item_unsupported"},
		{"reasoning field", `{"input":[{"type":"reasoning","encrypted_content":"fixture-private","fixture-private-field":"must survive"},` + task + `]}`, "reasoning_field_unsupported"},
		{"reasoning shape", `{"input":[{"type":"reasoning","encrypted_content":"fixture-private","summary":{}},` + task + `]}`, "reasoning_content_unsupported"},
		{"reasoning attachment", `{"input":[{"type":"reasoning","encrypted_content":"fixture-private","content":[{"type":"image","url":"fixture-private"}]},` + task + `]}`, "reasoning_part_unsupported"},
		{"agent shape", `{"input":[{"type":"agent_message","encrypted_content":"fixture-private","content":{}},` + task + `]}`, "agent_content_unsupported"},
		{"current tool part", `{"input":[` + old + `,` + task + `,{"type":"function_call_output","call_id":"fixture-private-call","output":[{"type":"encrypted_content","encrypted_content":"fixture-private-result"}]}]}`, "current_part_ciphertext"},
		{"no ciphertext", `{"input":[` + task + `]}`, "no_ciphertext_converted"},
		{"partial conversion then refusal", `{"input":[` + old + `,` + task + `,` + old + `]}`, "current_reasoning_ciphertext"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := []byte(tc.body)
			clean, changed, reason := inspectOpenAI400HistoryOmission(source, true)
			require.False(t, changed)
			require.Equal(t, tc.body, string(source))
			require.Equal(t, tc.body, string(clean), "diagnosis cannot drop a task, attachment or completed result")
			require.Equal(t, tc.reason, reason)
			d := sanitizeOpenAI400HistoryDiagnostic(&OpenAI400HistoryDiagnostic{Decision: "no_eligible_history", Subreason: reason})
			require.NotNil(t, d)
			require.Equal(t, reason, d.Subreason, "every emitted reason survives the Ops allowlist")
		})
	}
	clean, changed, reason := inspectOpenAI400HistoryOmission(history400Body(history400Input, false), true)
	legacy, legacyChanged := omitOpenAIHistoricalCiphertextForRecovery(history400Body(history400Input, false), true)
	// Historical readable context, numbers, controls and completed tool results
	// retain their existing transformation and single-retry behavior.
	require.True(t, changed)
	require.True(t, legacyChanged)
	require.Empty(t, reason)
	require.Equal(t, legacy, clean)
	require.Contains(t, string(clean), "already completed")
	require.Contains(t, string(clean), "9007199254740993")
}

func TestOpenAI400HistorySubreasonForwardAndSanitize(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			body := history400Body(`[{"role":"user","content":"fixture task"},{"type":"reasoning","encrypted_content":"fixture-private-ciphertext","summary":[]},{"type":"reasoning","encrypted_content":"fixture-private-second","summary":[]}]`, stream)
			upstream := &httpUpstreamSequenceRecorder{responses: []*http.Response{{StatusCode: 400,
				Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(history400Failure))}}}
			svc := newStreamLineageHTTPService(upstream)
			enableHistory400(svc, true)
			c, _ := newStreamLineageTestContext("history400-diagnostic-forward")
			c.Set("api_key", &APIKey{ID: 7, AllowLongContext: true})
			ctx := svc.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "history400-diagnostic-forward", "gpt-5.1")
			c.Request = c.Request.WithContext(ctx)
			_, err := svc.Forward(ctx, c, newStreamLineageHTTPAccount(), body)
			require.Error(t, err)
			require.Equal(t, 1, upstream.callCount, "diagnostics do not create a new attempt")
			d := openAI400HistoryDiagnostic(c)
			require.NotNil(t, d)
			require.Equal(t, "no_eligible_history", d.Decision)
			require.Equal(t, "current_reasoning_ciphertext", d.Subreason)
			require.False(t, d.Applied)
			events, ok := c.Get(OpsUpstreamErrorsKey)
			require.True(t, ok)
			stored, ok := events.([]*OpsUpstreamErrorEvent)
			require.True(t, ok)
			require.Len(t, stored, 1)
			require.Equal(t, d.Subreason, stored[0].EncryptedHistory400.Subreason)
			entry := &OpsInsertErrorLogInput{UpstreamErrors: stored}
			require.NoError(t, sanitizeOpsUpstreamErrors(entry))
			require.Contains(t, *entry.UpstreamErrorsJSON, `"subreason":"current_reasoning_ciphertext"`)
			require.NotContains(t, *entry.UpstreamErrorsJSON, "fixture-private-ciphertext")
			d.Subreason = "fixture-private-field"
			require.Equal(t, "current_reasoning_ciphertext", stored[0].EncryptedHistory400.Subreason, "snapshot must be independent")
		})
	}
	for _, decision := range []string{"no_eligible_history", "same_account_retry_scheduled"} {
		d := &OpenAI400HistoryDiagnostic{Decision: decision, Subreason: "fixture-private-field"}
		require.Empty(t, sanitizeOpenAI400HistoryDiagnostic(d).Subreason)
		require.Equal(t, "fixture-private-field", d.Subreason, "do not mutate the caller's object")
	}
	require.Empty(t, sanitizeOpenAI400HistoryDiagnostic(&OpenAI400HistoryDiagnostic{Decision: "disabled", Subreason: "provider_compaction"}).Subreason)
	require.NotNil(t, sanitizeOpenAI400HistoryDiagnostic(&OpenAI400HistoryDiagnostic{Decision: "no_eligible_history"}), "old records remain readable")
}

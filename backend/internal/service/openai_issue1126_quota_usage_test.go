//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIssue1126QuotaUsageEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, usage string
		want        bool
	}{
		{"known", `{"input_tokens":3,"output_tokens":1}`, true},
		{"explicit_zero", `{"input_tokens":0,"output_tokens":0}`, true},
		{"legacy_pair", `{"prompt_tokens":3,"completion_tokens":1}`, true},
		{"empty", `{}`, false},
		{"nulls", `{"input_tokens":null,"output_tokens":null}`, false},
		{"unrelated", `{"requests":1}`, false},
		{"string", `{"input_tokens":"3","output_tokens":"1"}`, false},
		{"negative", `{"input_tokens":-1,"output_tokens":1}`, false},
		{"fractional", `{"input_tokens":3.5,"output_tokens":1}`, false},
		{"overflow", `{"input_tokens":18446744073709551616,"output_tokens":1}`, false},
		{"partial", `{"input_tokens":3}`, false},
		{"bad_nested", `{"input_tokens":3,"output_tokens":1,"input_tokens_details":{"cached_tokens":"bad"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"type":"response.failed","response":{"error":{"code":"usage_limit_reached"},"usage":` + tc.usage + `}}`)
			result := openAIWSQuotaRejectionUsageResult(raw, "gpt-5.1", "gpt-5.1", nil, time.Time{})
			if !tc.want {
				require.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			require.True(t, result.ObservedUsageOnError)
			require.False(t, result.SucceededForScheduling(), "observed quota usage is still a failed attempt")
			if tc.name == "explicit_zero" {
				require.Zero(t, result.Usage.InputTokens)
				require.Zero(t, result.Usage.OutputTokens)
			}
		})
	}
	require.Nil(t, openAIWSQuotaRejectionUsageResult([]byte(`{"usage":{},"response":{"usage":{"input_tokens":3,"output_tokens":1}}}`), "gpt-5.1", "gpt-5.1", nil, time.Time{}), "the selected usage object must be the one validated")
}

func TestIssue1126QuotaResetErrorEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int64
		relative   bool
	}{
		{"top_level", `{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}`, 300, true},
		{"nested_seconds", `{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 300, true},
		{"nested_string_seconds", `{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","resets_in_seconds":"300"}}}`, 300, true},
		{"nested_absolute", `{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","resets_at":4102444800,"resets_in_seconds":300}}}`, 4102444800, false},
		{"top_level_priority", `{"type":"response.failed","error":{"type":"usage_limit_reached","resets_in_seconds":600},"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 600, true},
		{"unknown_top_level", `{"type":"response.failed","error":{"type":"rate_limit_error"},"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 0, false},
		{"null_top_level", `{"type":"response.failed","error":null,"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 0, false},
		{"invalid_top_level", `{"type":"response.failed","error":"unknown","response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 0, false},
		{"top_level_without_reset", `{"type":"response.failed","error":{"type":"usage_limit_reached"},"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 0, false},
		{"unknown_nested", `{"type":"response.failed","response":{"error":{"type":"rate_limit_error","resets_in_seconds":300}}}`, 0, false},
		{"not_failed", `{"type":"response.completed","response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 0, false},
		{"no_event_type", `{"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}`, 0, false},
		{"no_recursive_search", `{"type":"response.failed","response":{"response":{"error":{"type":"usage_limit_reached","resets_in_seconds":300}}}}`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := time.Now().Unix()
			resetAt := parseOpenAIRateLimitResetTime([]byte(tc.body))
			after := time.Now().Unix()
			if tc.want == 0 {
				require.Nil(t, resetAt)
				return
			}
			require.NotNil(t, resetAt)
			if tc.relative {
				require.GreaterOrEqual(t, *resetAt, before+tc.want)
				require.LessOrEqual(t, *resetAt, after+tc.want)
				return
			}
			require.Equal(t, tc.want, *resetAt)
		})
	}
}

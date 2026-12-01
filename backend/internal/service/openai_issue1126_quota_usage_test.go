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

//go:build unit

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/stretchr/testify/require"
)

func TestCopyOpenAIUsageFromResponsesUsageTrustsCanonicalCacheCreationValue(t *testing.T) {
	usage := &apicompat.ResponsesUsage{
		InputTokens:              20,
		OutputTokens:             2,
		CacheCreationInputTokens: 0,
		InputTokensDetails: &apicompat.ResponsesInputTokensDetails{
			CachedTokens:     3,
			CacheWriteTokens: 19,
		},
	}

	got := copyOpenAIUsageFromResponsesUsage(usage)

	require.Equal(t, 20, got.InputTokens)
	require.Equal(t, 3, got.CacheReadInputTokens)
	require.Zero(t, got.CacheCreationInputTokens)
}

func TestCopyOpenAIUsageKeepsOnlyConsistentWriteLifetimes(t *testing.T) {
	for _, test := range []struct {
		name                        string
		total, observedTotal, short int
		long, wantShort, wantLong   int
	}{
		{"mixed", 300, 300, 100, 200, 100, 200},
		{"12h", 300, 300, 0, 300, 0, 300},
		{"canonical zero", 0, 300, 0, 300, 0, 0},
		{"different total", 300, 500, 100, 400, 0, 0},
		{"partial", 300, 300, 100, 0, 0, 0},
		{"negative", 300, 300, -100, 400, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := copyOpenAIUsageFromResponsesUsage(&apicompat.ResponsesUsage{CacheCreationInputTokens: test.total}, OpenAIUsage{
				CacheCreationInputTokens: test.observedTotal, CacheCreation30mInputTokens: test.short, CacheCreation12hInputTokens: test.long,
			})
			require.Equal(t, test.total, got.CacheCreationInputTokens)
			require.Equal(t, test.wantShort, got.CacheCreation30mInputTokens)
			require.Equal(t, test.wantLong, got.CacheCreation12hInputTokens)
		})
	}
}

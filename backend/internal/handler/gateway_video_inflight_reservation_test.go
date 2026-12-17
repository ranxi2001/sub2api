//go:build unit

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoReadInflightEstimate(t *testing.T) {
	body := []byte(`{"model":"gpt-6.3-astra","service_tier":"priority","reasoning":{"effort":"high"},"max_output_tokens":1}`)
	got := videoReadInflightEstimate("gpt-6.3-astra", body)
	require.Equal(t, service.InflightEstimateToken, got.Kind)
	require.Equal(t, "gpt-6.3-astra", got.Model)
	require.Equal(t, len(body), got.BodyBytes)
	require.Zero(t, got.MaxTokens, "the OAuth bridge strips client output caps")
	require.Equal(t, openaivideo.MaxInferenceTurns, got.Turns)
	require.Equal(t, openaivideo.DefaultMaxTurnFrameBytes, got.ExtraTurnBodyBytes)
	require.Equal(t, "priority", got.ServiceTier)
	require.Equal(t, "high", got.ReasoningEffort)
	single := tokenInflightEstimate(got.Model, body)
	require.Equal(t, 1, single.MaxTokens)
	require.Zero(t, single.Turns)
	require.Zero(t, single.ExtraTurnBodyBytes)
}

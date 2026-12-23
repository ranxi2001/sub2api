package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func reasoningFromSSE(t *testing.T, protocol, body string) (int, bool) {
	t.Helper()
	collector := &pelicanTestUsageCollector{model: "m"}
	ctx := context.WithValue(context.Background(), pelicanTestUsageKey{}, collector)
	recordPelicanTestSSE(ctx, protocol, "m", []byte(body))
	return collector.reasoningTokens()
}

func TestPelicanTestUsageReasoningTokens(t *testing.T) {
	t.Run("openai responses", func(t *testing.T) {
		value, ok := reasoningFromSSE(t, "openai",
			"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":100,\"output_tokens\":50,\"output_tokens_details\":{\"reasoning_tokens\":42}}}}\n\n")
		require.True(t, ok)
		require.Equal(t, 42, value)
	})
	t.Run("chat completions", func(t *testing.T) {
		value, ok := reasoningFromSSE(t, "chat",
			"data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":20,\"completion_tokens_details\":{\"reasoning_tokens\":7}}}\n\n")
		require.True(t, ok)
		require.Equal(t, 7, value)
	})
	t.Run("anthropic thinking tokens", func(t *testing.T) {
		value, ok := reasoningFromSSE(t, "anthropic",
			"data: {\"type\":\"message_stop\",\"message\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":30,\"output_tokens_details\":{\"thinking_tokens\":12}}}}\n\n")
		require.True(t, ok)
		require.Equal(t, 12, value)
	})
	t.Run("gemini thoughts tokens", func(t *testing.T) {
		value, ok := reasoningFromSSE(t, "gemini",
			"data: {\"candidates\":[{\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":10,\"candidatesTokenCount\":5,\"thoughtsTokenCount\":9}}\n\n")
		require.True(t, ok)
		require.Equal(t, 9, value)
	})
	t.Run("a reported zero is evidence", func(t *testing.T) {
		value, ok := reasoningFromSSE(t, "openai",
			"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":100,\"output_tokens\":3,\"output_tokens_details\":{\"reasoning_tokens\":0}}}}\n\n")
		require.True(t, ok)
		require.Equal(t, 0, value)
	})
	t.Run("unreported stays unknown", func(t *testing.T) {
		_, ok := reasoningFromSSE(t, "openai",
			"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":100,\"output_tokens\":50}}}\n\n")
		require.False(t, ok)
	})
	t.Run("empty collector", func(t *testing.T) {
		collector := &pelicanTestUsageCollector{}
		_, ok := collector.reasoningTokens()
		require.False(t, ok)
	})
}

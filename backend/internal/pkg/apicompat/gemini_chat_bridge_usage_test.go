package apicompat

import (
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"testing"
)

func TestGeminiChatBridgeReasoningAndCacheUsage(t *testing.T) {
	body := []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"OK","reasoning_content":"analysis"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":7,"total_tokens":27,"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":{"reasoning_tokens":5}}}`)
	got, err := ChatCompletionsJSONToGemini(body, "gemini-fixture")
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(got, "candidates.0.content.parts.0.thought").Bool())
	require.Equal(t, int64(4), gjson.GetBytes(got, "usageMetadata.cachedContentTokenCount").Int())
	require.Equal(t, int64(5), gjson.GetBytes(got, "usageMetadata.thoughtsTokenCount").Int())
	require.Equal(t, int64(2), gjson.GetBytes(got, "usageMetadata.candidatesTokenCount").Int())
	translator := NewGeminiSSETranslator("gemini-fixture")
	wire := []byte("data: " + `{"choices":[{"index":0,"delta":{"reasoning_content":"analysis"}}]}` + "\n\ndata: " + `{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":7,"total_tokens":27,"completion_tokens_details":{"reasoning_tokens":5}}}` + "\n\n")
	var output []byte
	for _, b := range wire {
		output = append(output, translator.Push([]byte{b})...)
	}
	output = append(output, translator.Flush()...)
	require.Contains(t, string(output), `"thought":true`)
	require.Contains(t, string(output), `"thoughtsTokenCount":5`)
	require.NotContains(t, string(output), `"finishReason":"STOP"`)
}

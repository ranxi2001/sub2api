package apicompat

import (
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"strings"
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

func TestGeminiChatBridgeToolIdentityAndSignature(t *testing.T) {
	request := []byte(`{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call-a","name":"lookup","args":{"id":1}},"thoughtSignature":"fixture-signature-a"},{"functionCall":{"id":"call-b","name":"lookup","args":{"id":2}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call-b","name":"lookup","response":{"result":2}}},{"functionResponse":{"id":"call-a","name":"lookup","response":{"result":1}}}]}]}`)
	chat, err := GeminiGenerateContentToChatCompletions("gemini-fixture", request, false)
	require.NoError(t, err)
	require.Equal(t, "call-a", gjson.GetBytes(chat, "messages.0.tool_calls.0.id").String())
	require.Equal(t, "fixture-signature-a", gjson.GetBytes(chat, "messages.0.tool_calls.0.extra_content.google.thought_signature").String())
	require.Equal(t, "call-b", gjson.GetBytes(chat, "messages.1.tool_call_id").String())
	require.Equal(t, "call-a", gjson.GetBytes(chat, "messages.2.tool_call_id").String())
	response := []byte(`{"choices":[{"index":0,"message":{"tool_calls":[{"id":"call-a","type":"function","function":{"name":"lookup","arguments":"{}"},"extra_content":{"google":{"thought_signature":"fixture-signature-a"}}}]},"finish_reason":"tool_calls"}]}`)
	gemini, err := ChatCompletionsJSONToGemini(response, "gemini-fixture")
	require.NoError(t, err)
	require.Equal(t, "call-a", gjson.GetBytes(gemini, "candidates.0.content.parts.0.functionCall.id").String())
	require.Equal(t, "fixture-signature-a", gjson.GetBytes(gemini, "candidates.0.content.parts.0.thoughtSignature").String())
}

func TestGeminiChatBridgeStreamToolSignaturesStayWithCandidates(t *testing.T) {
	translator := NewGeminiSSETranslator("gemini-fixture")
	wire := "data: " + `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-a","function":{"name":"lookup","arguments":"{"},"extra_content":{"google":{"thought_signature":"sig-a"}}}]}},{"index":1,"delta":{"tool_calls":[{"index":0,"id":"call-b","function":{"name":"lookup","arguments":"{}"}}]}}]}` + "\n\ndata: " + `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"},{"index":1,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"
	var out []byte
	for _, b := range []byte(wire) {
		out = append(out, translator.Push([]byte{b})...)
	}
	require.Contains(t, string(out), `"id":"call-a"`)
	require.Contains(t, string(out), `"id":"call-b"`)
	require.Equal(t, 1, strings.Count(string(out), `"thoughtSignature":"sig-a"`))
	require.NotContains(t, string(out), "skip_thought_signature_validator")
}

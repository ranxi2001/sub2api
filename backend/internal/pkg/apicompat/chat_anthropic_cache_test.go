package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChatAnthropicCacheControlsSurviveConversion(t *testing.T) {
	var chat ChatCompletionsRequest
	require.NoError(t, json.Unmarshal([]byte(`{
 "model":"claude-opus-4-6",
 "messages":[
  {"role":"system","content":[{"type":"text","text":"stable A"},{"type":"text","text":"stable B","cache_control":{"type":"ephemeral","ttl":"1h"}}]},
  {"role":"developer","content":[{"type":"text","text":"policy","cache_control":{"type":"ephemeral","ttl":"5m"}}]},
  {"role":"user","content":[{"type":"text","text":"question","cache_control":{"type":"ephemeral"}}]},
  {"role":"assistant","content":[{"type":"text","text":"first","cache_control":{"type":"ephemeral"}},{"type":"text","text":"second"}],"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]},
  {"role":"tool","tool_call_id":"call_1","cache_control":{"type":"ephemeral"},"content":[{"type":"text","text":"tool prefix","cache_control":{"type":"ephemeral","ttl":"5m"}},{"type":"text","text":"tool suffix"}]}
 ],
 "tools":[{"type":"function","cache_control":{"type":"ephemeral","ttl":"1h"},"function":{"name":"lookup","parameters":{"type":"object"}}}]
}`), &chat))
	bridge, err := ChatCompletionsToResponsesForAnthropic(&chat, 16)
	require.NoError(t, err)
	require.NoError(t, PreserveChatCompletionsAnthropicToolMedia(&chat, bridge))
	out, err := ResponsesToAnthropicRequestWithOptions(bridge, ResponsesToAnthropicOptions{StrictMedia: true})
	require.NoError(t, err)
	system := parseContentBlocks(out.System)
	require.Len(t, system, 3)
	require.Equal(t, "stable A", system[0].Text)
	require.Equal(t, "stable B", system[1].Text)
	require.Equal(t, &AnthropicCacheControl{Type: "ephemeral", TTL: "1h"}, system[1].CacheControl)
	require.Equal(t, "5m", system[2].CacheControl.TTL)
	require.Equal(t, "1h", out.Tools[0].CacheControl.TTL)
	require.Len(t, out.Messages, 3)
	user := parseContentBlocks(out.Messages[0].Content)
	require.Equal(t, "ephemeral", user[0].CacheControl.Type)
	assistant := parseContentBlocks(out.Messages[1].Content)
	require.Equal(t, "first", assistant[0].Text)
	require.NotNil(t, assistant[0].CacheControl)
	require.Equal(t, "second", assistant[1].Text)
	result := parseContentBlocks(out.Messages[2].Content)
	require.Equal(t, "tool_result", result[0].Type)
	require.NotNil(t, result[0].CacheControl)
	toolContent := parseContentBlocks(result[0].Content)
	require.Len(t, toolContent, 2)
	require.Equal(t, "5m", toolContent[0].CacheControl.TTL)
	require.Nil(t, toolContent[1].CacheControl)

	// The normal OpenAI target must not receive Anthropic extensions.
	openAI, err := ChatCompletionsToResponses(&chat)
	require.NoError(t, err)
	wire, err := json.Marshal(openAI)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "cache_control")
}

func TestChatAnthropicCachePreservesMediaAndAssistantReasoning(t *testing.T) {
	var chat ChatCompletionsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"model":"claude-opus-4-6","messages":[
 {"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,eA=="},"cache_control":{"type":"ephemeral"}}]},
 {"role":"assistant","reasoning_content":"reason","content":[{"type":"text","text":"answer","cache_control":{"type":"ephemeral"}}]},
 {"role":"user","content":"next"}
]}`), &chat))
	bridge, err := ChatCompletionsToResponsesForAnthropic(&chat, 16)
	require.NoError(t, err)
	out, err := ResponsesToAnthropicRequestWithOptions(bridge, ResponsesToAnthropicOptions{StrictMedia: true})
	require.NoError(t, err)
	image := parseContentBlocks(out.Messages[0].Content)
	require.Equal(t, "image", image[0].Type)
	require.NotNil(t, image[0].CacheControl)
	assistant := parseContentBlocks(out.Messages[1].Content)
	require.Contains(t, assistant[0].Text, "<thinking>reason</thinking>")
	require.Equal(t, "answer", assistant[1].Text)
	require.NotNil(t, assistant[1].CacheControl)
}

func TestChatOpenAICacheHintsSurviveWithoutAnthropicFields(t *testing.T) {
	var chat ChatCompletionsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"model":"gpt-6.2-sol","prompt_cache_options":{"mode":"explicit","ttl":"12h"},"cache_control":{"type":"ephemeral"},"messages":[{"role":"system","content":[{"type":"text","text":"prefix","prompt_cache_breakpoint":{"mode":"explicit"},"cache_control":{"type":"ephemeral"}}]}]}`), &chat))
	out, err := ChatCompletionsToResponses(&chat)
	require.NoError(t, err)
	wire, err := json.Marshal(out)
	require.NoError(t, err)
	require.Equal(t, "explicit", gjson.GetBytes(wire, "prompt_cache_options.mode").String())
	require.Equal(t, "12h", gjson.GetBytes(wire, "prompt_cache_options.ttl").String())
	require.Equal(t, "explicit", gjson.GetBytes(wire, "input.0.content.0.prompt_cache_breakpoint.mode").String())
	require.NotContains(t, string(wire), "cache_control")
}

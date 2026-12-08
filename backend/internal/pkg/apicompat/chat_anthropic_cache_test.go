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

func TestChatAnthropicServerToolCacheControlsSurviveOutboundConversion(t *testing.T) {
	tests := []struct {
		name         string
		tool         string
		wantBridge   string
		wantOutbound string
	}{
		{
			name:         "named web search",
			tool:         `{"type":"web_search","name":"docs_search","cache_control":{"type":"ephemeral","ttl":"5m"}}`,
			wantBridge:   `[{"type":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
			wantOutbound: `[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
		},
		{
			name:         "unnamed web search",
			tool:         `{"type":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}}`,
			wantBridge:   `[{"type":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}}]`,
			wantOutbound: `[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}}]`,
		},
		{
			name:         "named normalized web search variant",
			tool:         `{"type":" Web_Search_Preview ","name":"docs_search","cache_control":{"type":"ephemeral"}}`,
			wantBridge:   `[{"type":"web_search","cache_control":{"type":"ephemeral"}}]`,
			wantOutbound: `[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral"}}]`,
		},
		{
			name:         "unnamed versioned web search",
			tool:         `{"type":"web_search_20250305","cache_control":{"type":"ephemeral","ttl":"5m"}}`,
			wantBridge:   `[{"type":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
			wantOutbound: `[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
		},
		{
			name:         "named google search",
			tool:         `{"type":"google_search","name":"docs_search","cache_control":{"type":"ephemeral","ttl":"1h"}}`,
			wantBridge:   `[{"type":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}}]`,
			wantOutbound: `[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}}]`,
		},
		{
			name:         "unnamed google search",
			tool:         `{"type":"google_search","cache_control":{"type":"ephemeral","ttl":"5m"}}`,
			wantBridge:   `[{"type":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
			wantOutbound: `[{"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
		},
		// code_execution keeps the existing generic carrier. These assertions
		// do not imply native Anthropic execution support or upstream acceptance.
		{
			name:         "named code execution carrier",
			tool:         `{"type":"code_execution","name":"run_code","cache_control":{"type":"ephemeral","ttl":"5m"}}`,
			wantBridge:   `[{"type":"code_execution","cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
			wantOutbound: `[{"type":"code_execution","name":"","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"5m"}}]`,
		},
		{
			name:         "unnamed code execution carrier",
			tool:         `{"type":"code_execution","cache_control":{"type":"ephemeral","ttl":"1h"}}`,
			wantBridge:   `[{"type":"code_execution","cache_control":{"type":"ephemeral","ttl":"1h"}}]`,
			wantOutbound: `[{"type":"code_execution","name":"","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"1h"}}]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireChatToolCacheOutbound(t, `"tools":[`+tt.tool+`]`, tt.wantBridge, tt.wantOutbound)
		})
	}
}

func TestChatAnthropicToolCacheControlsKeepDeclarationIdentity(t *testing.T) {
	tests := []struct {
		name         string
		fields       string
		wantBridge   string
		wantOutbound string
	}{
		{
			name: "duplicate names and normalized types retain independent TTLs and omissions",
			fields: `"tools":[
 {"type":"web_search","name":"shared","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"web_search","name":"shared","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"google_search","name":"shared"},
 {"type":"web_search_preview","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"web_search"},
 {"type":"google_search","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"code_execution","name":"shared","cache_control":{"type":"ephemeral"}}
]`,
			wantBridge: `[
 {"type":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"web_search"},
 {"type":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"web_search"},
 {"type":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"code_execution","cache_control":{"type":"ephemeral"}}
]`,
			wantOutbound: `[
 {"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"web_search_20250305","name":"web_search"},
 {"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"web_search_20250305","name":"web_search"},
 {"type":"web_search_20250305","name":"web_search","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"code_execution","name":"","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral"}}
]`,
		},
		{
			name: "function and legacy collisions with filtered declarations",
			fields: `"tools":[
 {"type":"custom","name":"shared","cache_control":{"type":"ephemeral","ttl":"5m"},"function":{"name":"shared","cache_control":{"type":"ephemeral"}}},
 {"type":"function","name":"shared","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"function","cache_control":{"type":"ephemeral","ttl":"1h"},"function":{"name":"shared","description":"outer wins","parameters":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"5m"}}},
 {"type":"function","function":{"name":"shared","description":"nested fallback","parameters":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"5m"}}},
 {"type":"function","function":{"name":"shared","description":"uncached","parameters":{"type":"object"}}},
 {"type":"unsupported","name":"shared","cache_control":{"type":"ephemeral"}}
],"functions":[
 {"name":"shared","description":"legacy long","parameters":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"name":"shared","description":"legacy uncached","parameters":{"type":"object"}},
 {"name":"shared","description":"legacy short","parameters":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"5m"}}
]`,
			wantBridge: `[
 {"type":"function","name":"shared","description":"outer wins","parameters":{"type":"object"},"strict":false,"cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"function","name":"shared","description":"nested fallback","parameters":{"type":"object"},"strict":false,"cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"function","name":"shared","description":"uncached","parameters":{"type":"object"},"strict":false},
 {"type":"function","name":"shared","description":"legacy long","parameters":{"type":"object"},"strict":false,"cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"function","name":"shared","description":"legacy uncached","parameters":{"type":"object"},"strict":false},
 {"type":"function","name":"shared","description":"legacy short","parameters":{"type":"object"},"strict":false,"cache_control":{"type":"ephemeral","ttl":"5m"}}
]`,
			wantOutbound: `[
 {"name":"shared","description":"outer wins","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"name":"shared","description":"nested fallback","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"name":"shared","description":"uncached","input_schema":{"type":"object","properties":{}}},
 {"name":"shared","description":"legacy long","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"name":"shared","description":"legacy uncached","input_schema":{"type":"object","properties":{}}},
 {"name":"shared","description":"legacy short","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"5m"}}
]`,
		},
		{
			name: "filtered tools cannot shift or mark an implicit web search",
			fields: `"tools":[
 {"type":"unsupported","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"code_execution","name":"run_code","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"function","cache_control":{"type":"ephemeral","ttl":"1h"}},
 {"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}},
 {"type":"custom","cache_control":{"type":"ephemeral","ttl":"1h"}}
],"web_search_options":{}`,
			wantBridge: `[
 {"type":"code_execution","cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"type":"function","name":"lookup","parameters":{"type":"object"},"strict":false},
 {"type":"web_search"}
]`,
			wantOutbound: `[
 {"type":"code_execution","name":"","input_schema":{"type":"object","properties":{}},"cache_control":{"type":"ephemeral","ttl":"5m"}},
 {"name":"lookup","input_schema":{"type":"object","properties":{}}},
 {"type":"web_search_20250305","name":"web_search"}
]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireChatToolCacheOutbound(t, tt.fields, tt.wantBridge, tt.wantOutbound)
		})
	}
}

func requireChatToolCacheOutbound(t *testing.T, fields, wantBridge, wantOutbound string) {
	t.Helper()
	var chat ChatCompletionsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"model":"claude-opus-4-6","messages":[{"role":"user","content":"question"}],`+fields+`}`), &chat))
	original, err := json.Marshal(chat)
	require.NoError(t, err)

	bridge, err := ChatCompletionsToResponsesForAnthropic(&chat, 16)
	require.NoError(t, err)
	bridgeWire, err := json.Marshal(bridge)
	require.NoError(t, err)
	require.JSONEq(t, wantBridge, gjson.GetBytes(bridgeWire, "tools").Raw)
	out, err := ResponsesToAnthropicRequestWithOptions(bridge, ResponsesToAnthropicOptions{StrictMedia: true})
	require.NoError(t, err)
	wire, err := json.Marshal(out)
	require.NoError(t, err)
	require.JSONEq(t, wantOutbound, gjson.GetBytes(wire, "tools").Raw)

	// The same declarations retain their ordinary conversion shape on OpenAI
	// targets, with no Anthropic cache markers at either tool nesting level.
	openAI, err := ChatCompletionsToResponses(&chat)
	require.NoError(t, err)
	openAIWire, err := json.Marshal(openAI)
	require.NoError(t, err)
	require.NotContains(t, string(openAIWire), "cache_control")
	var wantOpenAITools []ResponsesTool
	require.NoError(t, json.Unmarshal([]byte(wantBridge), &wantOpenAITools))
	for i := range wantOpenAITools {
		wantOpenAITools[i].CacheControl = nil
	}
	wantOpenAI, err := json.Marshal(wantOpenAITools)
	require.NoError(t, err)
	require.JSONEq(t, string(wantOpenAI), gjson.GetBytes(openAIWire, "tools").Raw)
	after, err := json.Marshal(chat)
	require.NoError(t, err)
	require.JSONEq(t, string(original), string(after), "conversion must not mutate caller declarations")
}

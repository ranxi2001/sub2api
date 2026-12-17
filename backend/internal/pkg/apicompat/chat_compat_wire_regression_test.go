//go:build unit

package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChatAnthropicTokenLimit(t *testing.T) {
	for _, tt := range []struct {
		name, fields string
		want         int
	}{
		{"one", `,"max_tokens":1`, 1},
		{"below floor", `,"max_tokens":127`, 127},
		{"completion limit wins", `,"max_tokens":127,"max_completion_tokens":1`, 1},
		{"explicit zero", `,"max_tokens":0`, 0},
		{"completion zero wins", `,"max_tokens":5,"max_completion_tokens":0`, 0},
		{"omitted", "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var req ChatCompletionsRequest
			require.NoError(t, json.Unmarshal([]byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]`+tt.fields+`}`), &req))
			bridge, err := ChatCompletionsToResponsesForAnthropic(&req)
			require.NoError(t, err)
			out, err := ResponsesToAnthropicRequest(bridge)
			require.NoError(t, err)
			if tt.want == 0 {
				require.Nil(t, bridge.MaxOutputTokens)
				require.Equal(t, 8192, out.MaxTokens)
				return
			}
			require.NotNil(t, bridge.MaxOutputTokens)
			require.Equal(t, tt.want, *bridge.MaxOutputTokens)
			require.Equal(t, tt.want, out.MaxTokens)
		})
	}
}

func TestChatOpenAIResponsesTokenFloor(t *testing.T) {
	limit := 1
	req := &ChatCompletionsRequest{Model: "gpt-4o", MaxTokens: &limit}
	out, err := ChatCompletionsToResponses(req)
	require.NoError(t, err)
	require.NotNil(t, out.MaxOutputTokens)
	require.Equal(t, 128, *out.MaxOutputTokens)
	out, err = ChatCompletionsToResponsesWithMinOutputTokens(req, 16)
	require.NoError(t, err)
	require.NotNil(t, out.MaxOutputTokens)
	require.Equal(t, 16, *out.MaxOutputTokens)
}

func TestChatBufferedMessageContentOnWire(t *testing.T) {
	for _, tt := range []struct {
		name, response, content, finish, extraPath, extraValue string
	}{
		{"reasoning only", `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"thinking"}]}]}`, `null`, "length", "reasoning_content", "thinking"},
		{"tool only", `{"status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}]}`, `null`, "tool_calls", "tool_calls.0.function.name", "lookup"},
		{"refusal only", `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"declined"}]}]}`, `null`, "stop", "refusal", "declined"},
		{"text", `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}]}`, `"hello"`, "stop", "role", "assistant"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var resp ResponsesResponse
			require.NoError(t, json.Unmarshal([]byte(tt.response), &resp))
			wire, err := json.Marshal(ResponsesToChatCompletions(&resp, "gpt-4o"))
			require.NoError(t, err)
			choice := gjson.GetBytes(wire, "choices.0")
			require.Equal(t, tt.finish, choice.Get("finish_reason").String())
			require.Equal(t, tt.extraValue, choice.Get("message."+tt.extraPath).String())
			require.Equal(t, tt.content, choice.Get("message.content").Raw, string(wire))
		})
	}
}

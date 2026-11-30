//go:build unit

package apicompat

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDeepSeekRequestFieldDecoding(t *testing.T) {
	for _, field := range []string{"title", "safety_check"} {
		for _, value := range []string{`"x"`, `"high"`, "true", "false", "17", "[]", "null", `{"unknown":9007199254740993}`} {
			t.Run(field+"/"+value, func(t *testing.T) {
				wire := []byte(fmt.Sprintf(`{"model":"test","messages":[{"role":"user","content":"hi"}],"input":"hi","%s":%s}`, field, value))
				var chat ChatCompletionsRequest
				var responses ResponsesRequest
				var messages AnthropicRequest
				for _, req := range []any{&chat, &responses, &messages} {
					require.NoError(t, json.Unmarshal(wire, req))
				}
				asResponses, err := ChatCompletionsToResponses(&chat)
				require.NoError(t, err)
				asChat, err := ResponsesToChatCompletionsRequest(&responses)
				require.NoError(t, err)
				asMessages, err := ResponsesToAnthropicRequest(&responses)
				require.NoError(t, err)
				fromMessages, err := AnthropicToChatCompletionsRequest(&messages)
				require.NoError(t, err)
				for _, converted := range []any{asResponses, asChat, asMessages, fromMessages} {
					out, err := json.Marshal(converted)
					require.NoError(t, err)
					v := gjson.GetBytes(out, field)
					if value[0] == '{' {
						require.Equal(t, value, v.Raw)
					} else {
						require.False(t, v.Exists())
					}
				}
			})
		}
	}
}

func TestDeepSeekToolDeclarationDecoding(t *testing.T) {
	for _, typ := range []string{"deepseek_web_search", "deepseek_read_url"} {
		decl := fmt.Sprintf(`{"type":%q,"name":"alias","execution":{"mode":"remote"},"defer_loading":"later","function":false}`, typ)
		wire := []byte(`{"model":"test","messages":[{"role":"user","content":"hi"}],"input":"hi","tools":[` + decl + `]}`)
		var responses ResponsesRequest
		var messages AnthropicRequest
		var chat ChatCompletionsRequest
		require.NoError(t, json.Unmarshal(wire, &responses))
		require.NoError(t, json.Unmarshal(wire, &messages))
		require.NoError(t, json.Unmarshal(wire, &chat))
		asMessages, err := ResponsesToAnthropicRequest(&responses)
		require.NoError(t, err)
		fromChat, err := ChatCompletionsToResponses(&chat)
		require.NoError(t, err)
		for _, tools := range []any{messages.Tools, asMessages.Tools, fromChat.Tools} {
			raw, err := json.Marshal(tools)
			require.NoError(t, err)
			require.JSONEq(t, "["+decl+"]", string(raw))
		}
	}
	for _, tc := range []struct {
		tool any
		decl string
	}{
		{new(ResponsesTool), `{"type":"function","execution":{}}`},
		{new(AnthropicTool), `{"name":"lookup","defer_loading":"later"}`},
		{new(ChatTool), `{"type":"function","function":false}`},
	} {
		var typeErr *json.UnmarshalTypeError
		require.ErrorAs(t, json.Unmarshal([]byte(tc.decl), tc.tool), &typeErr)
	}
}

func TestDeepSeekFileToolResultRoundTrip(t *testing.T) {
	const wire = `{"model":"deepseek","messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":[{"type":"text","text":"document"},{"type":"file","file_id":"owned"}]}]}`
	var chat ChatCompletionsRequest
	require.NoError(t, json.Unmarshal([]byte(wire), &chat))
	responses, err := ChatCompletionsToResponses(&chat)
	require.NoError(t, err)
	require.NoError(t, PreserveChatToolFileIDs(&chat, responses, false))
	out := gjson.GetBytes(responses.Input, `#(type=="function_call_output").output`)
	require.Equal(t, "owned", out.Get("1.file_id").String())
	anthropic, err := ResponsesToAnthropicRequestWithOptions(responses, ResponsesToAnthropicOptions{StrictMedia: true, PreserveFileIDs: true})
	require.NoError(t, err)
	blocks := gjson.ParseBytes(anthropic.Messages[len(anthropic.Messages)-1].Content)
	require.Equal(t, "owned", blocks.Get("0.content.1.source.file_id").String())
	chatBack, err := ResponsesToChatCompletionsRequestWithOptions(responses, &ResponsesToChatOptions{PreserveFileIDs: true})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"file","file_id":"owned"}`, gjson.GetBytes(chatBack.Messages[len(chatBack.Messages)-1].Content, "1").Raw)

	// Tool text that happens to contain JSON is ordinary conversation text.
	chat.Messages[1].Content = rawJSONString(`[{"type":"file","file_id":"quoted"}]`)
	responses, err = ChatCompletionsToResponses(&chat)
	require.NoError(t, err)
	require.NoError(t, PreserveChatToolFileIDs(&chat, responses, true))
	require.Equal(t, gjson.String, gjson.GetBytes(responses.Input, `#(type=="function_call_output").output`).Type)
}

func TestDeepseekLiftToolOutputKeepsFileMediaType(t *testing.T) {
	var input []any
	require.NoError(t, json.Unmarshal([]byte(`[{"type":"function_call_output","call_id":"call1","output":[{"type":"input_image","file_id":"image"},{"type":"input_file","file_id":"document"}]}]`), &input))
	out, changed := LiftResponsesToolOutputMediaForTarget(input, true)
	require.True(t, changed)
	wire, err := json.Marshal(out)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"input_image","file_id":"image"}`, gjson.GetBytes(wire, "1.content.1").Raw)
	require.JSONEq(t, `{"type":"input_file","file_id":"document"}`, gjson.GetBytes(wire, "1.content.2").Raw)
}

func TestLegacyChatToolOutputFileFallback(t *testing.T) {
	const idPart = `{"type":"file","file":{"file_id":"owned"}}`
	const inlinePart = `{"type":"file","file":{"file_data":"data:application/pdf;base64,cGRm"}}`
	const marker = `{"type":"input_text","text":"[File attachment]"}`
	for _, tc := range []struct{ name, parts, text, withID string }{
		{"text and files", `{"type":"text","text":"4"},` + idPart + `,` + inlinePart + `,{"type":"text","text":"2"}`, "42",
			`[{"type":"input_text","text":"4"},` + marker + `,{"type":"input_text","text":"2"}]`},
		{"files only", idPart + `,` + inlinePart, "(empty)", `[` + marker + `]`},
		{"inline PDF only", inlinePart, "(empty)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var chat ChatCompletionsRequest
			require.NoError(t, json.Unmarshal([]byte(`{"messages":[{"role":"assistant","tool_calls":[{"id":"c","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c","content":[`+tc.parts+`]}]}`), &chat))
			responses, err := ChatCompletionsToResponses(&chat)
			require.NoError(t, err)
			// Strict media conversion also restores an inline-only output array.
			require.NoError(t, PreserveChatToolFileIDs(&chat, responses, tc.withID == ""))
			require.True(t, gjson.GetBytes(responses.Input, `#(type=="function_call_output").output`).IsArray())
			plain, err := ResponsesToChatCompletionsRequestWithOptions(responses, &ResponsesToChatOptions{PreserveFileIDs: false})
			require.NoError(t, err)
			require.Len(t, plain.Messages, 2)
			require.Equal(t, tc.text, chatToolContentString(t, plain.Messages[1]))
			withFiles, err := ResponsesToChatCompletionsRequestWithOptions(responses, &ResponsesToChatOptions{PreserveFileIDs: true})
			require.NoError(t, err)
			toolText := chatToolContentString(t, withFiles.Messages[1])
			require.NotContains(t, toolText, "file_data")
			require.NotContains(t, toolText, "cGRm")
			if tc.withID == "" {
				require.Len(t, withFiles.Messages, 2)
				require.Equal(t, "(empty)", toolText)
				return
			}
			require.Len(t, withFiles.Messages, 3)
			require.JSONEq(t, tc.withID, toolText)
			require.Equal(t, "user", withFiles.Messages[2].Role)
			require.JSONEq(t, `{"type":"file","file_id":"owned"}`, gjson.GetBytes(withFiles.Messages[2].Content, "1").Raw)
		})
	}
}

func TestChatToolOutputLiftsURLImageAlongsideUnsupportedFiles(t *testing.T) {
	req := &ResponsesRequest{Input: json.RawMessage(`[
		{"type":"function_call","call_id":"c","name":"read","arguments":"{}"},
		{"type":"function_call_output","call_id":"c","output":[
			{"type":"input_file","file_id":"owned"},
			{"type":"input_file","file_data":"data:application/pdf;base64,cGRm"},
			{"type":"input_image","file_id":"image-id"},
			{"type":"input_image","image_url":"https://example.com/tool-output.png"}
		]}
	]`)}
	chat, err := ResponsesToChatCompletionsRequestWithOptions(req, &ResponsesToChatOptions{PreserveFileIDs: false})
	require.NoError(t, err)
	require.Equal(t, []string{"assistant", "tool", "user"}, chatMessageRoles(chat.Messages))
	require.JSONEq(t, `[{"type":"input_text","text":"[Tool output media moved to the following user message]"}]`, chatToolContentString(t, chat.Messages[1]))
	require.JSONEq(t, `[{"type":"text","text":"[Tool output media for call c]"},{"type":"image_url","image_url":{"url":"https://example.com/tool-output.png"}}]`, string(chat.Messages[2].Content))
}

func TestChatToolOutputNestedInlineFiles(t *testing.T) {
	const parts = `[{"type":"input_image","image_url":"https://example.com/tool.png"},{"type":"input_file","file_data":"data:application/pdf;base64,cGRm"},{"type":"file","file_id":"nested-id","file_data":"cGRm"},{"type":"input_image","file_id":"unvalidated-image"},{"type":"image_url","file_id":"unvalidated-alias","image_url":{"url":" "}}]`
	const marker = `{"type":"input_text","text":"[Tool output media moved to the following user message]"}`
	const wrapped = `{"sequence":9007199254740993,"content":` + parts + `}`
	for _, tc := range []struct{ name, output, want string }{
		{"object", wrapped, `{"sequence":9007199254740993,"content":[` + marker + `]}`},
		{"stringified object", string(rawJSONString(wrapped)), `{"sequence":9007199254740993,"content":[` + marker + `]}`},
		{"stringified array", string(rawJSONString(parts)), `[` + marker + `]`},
	} {
		for _, preserve := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/preserve=%t", tc.name, preserve), func(t *testing.T) {
				req := &ResponsesRequest{Input: json.RawMessage(`[{"type":"function_call","call_id":"c","name":"read","arguments":"{}"},{"type":"function_call_output","call_id":"c","output":` + tc.output + `}]`)}
				chat, err := ResponsesToChatCompletionsRequestWithOptions(req, &ResponsesToChatOptions{PreserveFileIDs: preserve})
				require.NoError(t, err)
				require.Equal(t, []string{"assistant", "tool", "user"}, chatMessageRoles(chat.Messages))
				require.JSONEq(t, tc.want, chatToolContentString(t, chat.Messages[1]))
				require.JSONEq(t, `[{"type":"text","text":"[Tool output media for call c]"},{"type":"image_url","image_url":{"url":"https://example.com/tool.png"}}]`, string(chat.Messages[2].Content))
			})
		}
	}
}

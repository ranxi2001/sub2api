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
		fromResponses, err := ResponsesToChatCompletionsRequest(&responses)
		require.NoError(t, err)
		fromMessages, err := AnthropicToChatCompletionsRequest(&messages)
		require.NoError(t, err)
		fromChat, err := ChatCompletionsToResponses(&chat)
		require.NoError(t, err)
		for _, tools := range []any{fromResponses.Tools, fromMessages.Tools, fromChat.Tools} {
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

func TestDeepSeekChatWebHistory(t *testing.T) {
	const input = `[
		{"role":"user","content":"read these"},
		{"type":"reasoning","content":[{"type":"reasoning_text","text":"look up"}]},
		{"type":"web_search_call","id":"s","kind":"search","action":{"type":"search","queries":["q"],"sources":[{"url":"u"}]},"status":"completed"},
		{"type":"reasoning","content":[{"type":"reasoning_text","text":"read both"}]},
		{"type":"web_search_call","id":"a","kind":"read_link","action":{"type":"open_page","url":"a"},"page":{"title":"A"},"signature":"opaque+/=","status":"completed"},
		{"type":"web_search_call","id":"b","kind":"read_link","action":{"type":"open_page","url":"b"},"error":{"code":"fetch_failed"},"status":"failed"},
		{"type":"reasoning","content":[{"type":"reasoning_text","text":"answer"}]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]},
		{"role":"user","content":"next"},
		{"type":"web_search_call","id":"c","kind":"read_link","action":{"type":"open_page","url":"c"},"signature":"signed","status":"completed"},
		{"role":"user","content":"after refusal"}
	]`
	req := &ResponsesRequest{Input: json.RawMessage(input)}
	out, err := ResponsesToChatCompletionsRequestWithOptions(req, &ResponsesToChatOptions{PreserveWebToolHistory: true})
	require.NoError(t, err)
	raw, err := json.Marshal(out.Messages)
	require.NoError(t, err)
	require.Len(t, out.Messages, 5)
	require.Equal(t, "answer", out.Messages[1].ReasoningContent)
	require.JSONEq(t, `[
		{"index":0,"reasoning_content":"look up","calls":[{"index":0,"id":"s","type":"deepseek_web_search","kind":"search","action":{"type":"search","queries":["q"]},"sources":[{"url":"u"}],"status":"completed"}]},
		{"index":1,"reasoning_content":"read both","calls":[
			{"index":0,"id":"a","type":"deepseek_read_url","kind":"read_link","action":{"type":"read_link","url":"a"},"page":{"title":"A"},"signature":"opaque+/=","status":"completed"},
			{"index":1,"id":"b","type":"deepseek_read_url","kind":"read_link","action":{"type":"read_link","url":"b"},"error":{"code":"fetch_failed"},"status":"failed"}]}
	]`, gjson.GetBytes(raw, "1.server_tool_calls").Raw)
	require.Equal(t, "assistant", out.Messages[3].Role)
	require.Equal(t, "signed", gjson.GetBytes(raw, "3.server_tool_calls.0.calls.0.signature").String())
	other, err := ResponsesToChatCompletionsRequest(req)
	require.NoError(t, err)
	raw, err = json.Marshal(other)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "server_tool_calls")
	require.Len(t, other.Messages, 4)
}

func TestDeepSeekChatCommentaryPreservesSignedWebHistory(t *testing.T) {
	const input = `[
		{"role":"user","content":"look these up"},
		{"type":"function_call","call_id":"f","name":"lookup","arguments":"{}"},
		{"type":"web_search_call","id":"a","kind":"read_link","action":{"type":"open_page","url":"a"},"signature":"first+/=","status":"completed"},
		{"role":"assistant","content":"first answer"},
		{"type":"function_call_output","call_id":"f","output":"result"},
		{"role":"assistant","content":"checking again"},
		{"type":"web_search_call","id":"b","kind":"read_link","action":{"type":"open_page","url":"b"},"signature":"second+/=","status":"completed"},
		{"role":"assistant","content":"second answer"},
		{"type":"web_search_call","id":"c","kind":"read_link","action":{"type":"open_page","url":"c"},"signature":"third+/=","status":"completed"},
		{"role":"assistant","content":"third answer"}
	]`
	out, err := ResponsesToChatCompletionsRequestWithOptions(&ResponsesRequest{Input: json.RawMessage(input)}, &ResponsesToChatOptions{PreserveWebToolHistory: true})
	require.NoError(t, err)
	require.Len(t, out.Messages, 5)
	first := out.Messages[1]
	require.Equal(t, "first answer", chatMessageContentText(first.Content))
	require.Len(t, first.ToolCalls, 1)
	require.Equal(t, "f", first.ToolCalls[0].ID)
	require.Equal(t, "f", out.Messages[2].ToolCallID)
	require.Equal(t, "checking again\n\nsecond answer", chatMessageContentText(out.Messages[3].Content))
	require.Equal(t, "third answer", chatMessageContentText(out.Messages[4].Content))
	for i, want := range map[int]string{1: "first+/=", 3: "second+/=", 4: "third+/="} {
		call := gjson.GetBytes(out.Messages[i].ServerToolCalls, "0.calls.0.signature")
		require.Equal(t, want, call.String())
	}
}

func TestDeepSeekMessagesChatTwoTurnReadURL(t *testing.T) {
	const calls = `[{"index":0,"reasoning_content":"read first","calls":[{"index":0,"id":"web1","type":"deepseek_read_url","kind":"read_link","action":{"type":"read_link","url":"https://example.test/a"},"status":"completed","page":{"url":"https://example.test/a","title":"A","published_at":null},"signature":"signed+/="},{"index":1,"id":"web2","type":"deepseek_web_search","kind":"search","action":{"type":"search","queries":["a"]},"status":"completed","sources":[{"type":"url","url":"https://example.test/b","published_at":null}]}]}]`
	msg := ChatMessage{Role: "assistant", Content: json.RawMessage(`"answer"`), ReasoningContent: "finished", ServerToolCalls: json.RawMessage(calls)}
	resp := ChatCompletionsResponseToAnthropicForTarget(&ChatCompletionsResponse{Choices: []ChatChoice{{Message: msg}}}, "deepseek", true)
	content, err := json.Marshal(resp.Content)
	require.NoError(t, err)
	require.Equal(t, "read_link", gjson.GetBytes(content, "1.input.action").String())
	require.Equal(t, "web1", gjson.GetBytes(content, "3.tool_use_id").String())
	require.Equal(t, "signed+/=", gjson.GetBytes(content, "3.signature").String())
	req := &AnthropicRequest{Model: "deepseek", Messages: []AnthropicMessage{{Role: "user", Content: json.RawMessage(`"read"`)}, {Role: "assistant", Content: content}, {Role: "user", Content: json.RawMessage(`"quote it"`)}}}
	replay, err := AnthropicToChatCompletionsRequestForTarget(req, 1, true)
	require.NoError(t, err)
	require.JSONEq(t, calls, string(replay.Messages[1].ServerToolCalls))
	require.Equal(t, "finished", replay.Messages[1].ReasoningContent)
	ordinary, err := AnthropicToChatCompletionsRequest(req)
	require.NoError(t, err)
	require.Empty(t, ordinary.Messages[1].ServerToolCalls)
	secondStep := `{"index":1,"reasoning_content":"check more","calls":[{"index":0,"id":"web3","type":"deepseek_read_url","kind":"read_link","action":{"type":"read_link","url":"https://example.test/c"},"status":"failed","error":{"code":"unavailable"}}]}`
	allSteps := calls[:len(calls)-1] + "," + secondStep + "]"
	stream := NewChatCompletionsToAnthropicStreamState("deepseek")
	stream.PreserveWebToolHistory = true
	var blocks []AnthropicContentBlock
	for _, frame := range []string{
		`{"delta":{"reasoning_content":"read first"}}`,
		`{"server_tool_event":{"type":"step_reasoning_done","step":0},"delta":{}}`,
		`{"delta":{"reasoning_content":"check more"}}`,
		`{"server_tool_event":{"type":"step_reasoning_done","step":1},"delta":{}}`,
		`{"delta":{"reasoning_content":"finished"}}`, `{"delta":{"content":"answer"}}`,
		`{"finish_reason":"stop","delta":{"server_tool_calls":` + allSteps + `}}`,
	} {
		var chunk ChatCompletionsChunk
		require.NoError(t, json.Unmarshal([]byte(`{"choices":[`+frame+`]}`), &chunk))
		for _, event := range ChatCompletionsChunkToAnthropicEvents(&chunk, stream) {
			switch event.Type {
			case "content_block_start":
				require.Equal(t, len(blocks), *event.Index)
				blocks = append(blocks, *event.ContentBlock)
			case "content_block_delta":
				block := &blocks[*event.Index]
				block.Text += event.Delta.Text
				block.Thinking += event.Delta.Thinking
			}
		}
	}
	msg.ServerToolCalls = json.RawMessage(allSteps)
	want := ChatCompletionsResponseToAnthropicForTarget(&ChatCompletionsResponse{Choices: []ChatChoice{{Message: msg}}}, "deepseek", true)
	require.Equal(t, want.Content, blocks)
	req.Messages[1].Content, err = json.Marshal(blocks)
	require.NoError(t, err)
	replay, err = AnthropicToChatCompletionsRequestForTarget(req, 1, true)
	require.NoError(t, err)
	require.JSONEq(t, allSteps, string(replay.Messages[1].ServerToolCalls))
	require.Equal(t, "finished", replay.Messages[1].ReasoningContent)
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

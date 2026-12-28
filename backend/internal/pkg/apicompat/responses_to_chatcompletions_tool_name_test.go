package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResponsesEventToChatChunks_InterleavedArguments(t *testing.T) {
	state := NewResponsesEventToChatState()
	for _, index := range []int{3, 7} {
		ResponsesEventToChatChunks(&ResponsesStreamEvent{Type: "response.output_item.added", OutputIndex: index, Item: &ResponsesOutput{Type: "function_call", Name: "exec"}}, state)
	}
	for _, part := range []struct {
		index int
		delta string
	}{{3, `{"a":`}, {7, `{"b":`}, {3, `1`}, {7, `2`}} {
		chunks := ResponsesEventToChatChunks(&ResponsesStreamEvent{Type: "response.function_call_arguments.delta", OutputIndex: part.index, Delta: part.delta}, state)
		require.Len(t, chunks, 1)
		require.Equal(t, part.delta, chunks[0].Choices[0].Delta.ToolCalls[0].Function.Arguments)
	}
	require.Equal(t, map[int]string{3: `{"a":1`, 7: `{"b":2`}, state.OutputIndexToArguments)
	done := &ResponsesStreamEvent{Type: "response.function_call_arguments.done", OutputIndex: 3, Arguments: `{"a":1}`}
	chunks := ResponsesEventToChatChunks(done, state)
	require.Len(t, chunks, 1)
	require.Equal(t, `}`, chunks[0].Choices[0].Delta.ToolCalls[0].Function.Arguments)
	require.Empty(t, ResponsesEventToChatChunks(done, state))
	require.Equal(t, `{"b":2`, state.OutputIndexToArguments[7])
}

// TestResponsesEventToChatChunks_ArgumentsDeltaOmitsEmptyName pins that
// streamed arguments-only deltas never re-emit the tool name as an empty
// string. OpenAI-compatible clients accumulate the name from the first
// tool-call delta; a trailing "name":"" would overwrite the accumulated name
// and break tool dispatch ("unknown tool").
func TestResponsesEventToChatChunks_ArgumentsDeltaOmitsEmptyName(t *testing.T) {
	state := NewResponsesEventToChatState()

	added := ResponsesEventToChatChunks(&ResponsesStreamEvent{
		Type:        "response.output_item.added",
		OutputIndex: 0,
		Item: &ResponsesOutput{
			Type:   "function_call",
			CallID: "call_a",
			Name:   "exec",
		},
	}, state)
	require.Len(t, added, 1)
	first, err := json.Marshal(added[0])
	require.NoError(t, err)
	require.Contains(t, string(first), `"name":"exec"`)

	for _, fragment := range []string{`{"cmd":"ls"}`, `{"cmd":"ls","flags":"-la"}`} {
		deltas := ResponsesEventToChatChunks(&ResponsesStreamEvent{
			Type:        "response.function_call_arguments.delta",
			OutputIndex: 0,
			Delta:       fragment,
		}, state)
		require.Len(t, deltas, 1)
		raw, err := json.Marshal(deltas[0])
		require.NoError(t, err)
		require.NotContains(t, string(raw), `"name"`, "arguments delta must not carry a name field")
		require.Contains(t, string(raw), `"arguments"`)
	}
}

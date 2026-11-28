package apicompat

import (
	"encoding/json"
	"maps"
	"strings"
)

// DeepSeek streams each step's reasoning before its tool event, but only sends
// the signed results at the end. Hold subsequent deltas so Messages clients
// receive the results before the final answer and can replay the same steps.
type deepseekChatStreamHistory struct {
	firstThinkingSent bool
	finalStepStart    int
	pending           []ChatDelta
}

func deepseekChatChoiceEvents(state *ChatCompletionsToAnthropicStreamState, choice ChatChunkChoice) []AnthropicStreamEvent {
	var events []AnthropicStreamEvent
	stepDone := choice.ServerToolEvent != nil && choice.ServerToolEvent.Type == "step_reasoning_done"
	if state.pendingWebHistory == nil {
		if !stepDone && len(choice.Delta.ServerToolCalls) > 0 {
			events = finishDeepseekChatHistory(state, choice.Delta.ServerToolCalls)
			return append(events, ccAnthropicContentEvents(state, choice.Delta)...)
		}
		events = ccAnthropicContentEvents(state, choice.Delta)
		if stepDone {
			state.pendingWebHistory = &deepseekChatStreamHistory{firstThinkingSent: state.ContentBlockOpen && state.CurrentBlockType == "thinking"}
		}
	} else {
		history := state.pendingWebHistory
		delta := choice.Delta
		if delta.reasoningText() != nil || delta.Content != nil || len(delta.ToolCalls) > 0 {
			history.pending = append(history.pending, delta)
		}
		if stepDone {
			history.finalStepStart = len(history.pending)
		}
	}
	if len(choice.Delta.ServerToolCalls) > 0 || state.pendingWebHistory != nil && choice.FinishReason != nil {
		events = append(events, finishDeepseekChatHistory(state, choice.Delta.ServerToolCalls)...)
	}
	return events
}

func finishDeepseekChatHistory(state *ChatCompletionsToAnthropicStreamState, wire json.RawMessage) []AnthropicStreamEvent {
	var events []AnthropicStreamEvent
	pending := state.pendingWebHistory
	state.pendingWebHistory = nil
	blocks := deepseekChatHistoryBlocks(wire)
	for i, block := range blocks {
		if i == 0 && block.Type == "thinking" && pending != nil && pending.firstThinkingSent {
			continue
		}
		events = append(events, closeCCAnthropicBlock(state)...)
		idx := state.ContentBlockIndex
		events = append(events, AnthropicStreamEvent{Type: "content_block_start", Index: &idx, ContentBlock: &block},
			AnthropicStreamEvent{Type: "content_block_stop", Index: &idx})
		state.ContentBlockIndex++
	}
	if pending != nil {
		for i, delta := range pending.pending {
			if len(blocks) > 0 && i < pending.finalStepStart {
				// The terminal history already supplied this step's reasoning.
				delta.ReasoningContent, delta.Reasoning = nil, nil
			}
			events = append(events, ccAnthropicContentEvents(state, delta)...)
		}
	}
	return events
}

// Parallel calls and their possibly non-adjacent results are paired by ID.
func anthropicServerToolHistory(blocks []AnthropicContentBlock) (json.RawMessage, []AnthropicContentBlock) {
	results := make(map[string]AnthropicContentBlock)
	for _, b := range blocks {
		if b.Type == "web_search_tool_result" || b.Type == "web_fetch_tool_result" {
			results[b.ToolUseID] = b
		}
	}
	var steps []chatServerToolStep
	var thinking []string
	newStep := true
	for _, b := range blocks {
		switch b.Type {
		case "thinking":
			thinking = append(thinking, b.Thinking)
			newStep = true
		case "server_tool_use":
			if !IsDeepSeekWebTool(b.Name) || b.ID == "" {
				continue
			}
			action, ok := rawJSONObject(b.Input)
			if !ok || action == nil || rawString(action["action"]) == "" {
				continue
			}
			action["type"] = action["action"]
			delete(action, "action")
			if newStep {
				steps = append(steps, chatServerToolStep{Index: len(steps), ReasoningContent: strings.Join(thinking, "\n")})
				thinking = nil
				newStep = false
			}
			step := &steps[len(steps)-1]
			call := chatServerToolCall{Index: len(step.Calls), ID: b.ID, Type: b.Name, Kind: b.Kind, Action: action}
			call.setAnthropicResult(results[b.ID])
			step.Calls = append(step.Calls, call)
		case "web_search_tool_result", "web_fetch_tool_result":
			newStep = true
		}
	}
	if len(steps) == 0 {
		return nil, blocks
	}
	wire, _ := json.Marshal(steps)
	return wire, []AnthropicContentBlock{{Type: "thinking", Thinking: strings.Join(thinking, "\n")}}
}

type deepseekWebPage struct {
	URL         json.RawMessage `json:"url"`
	Title       json.RawMessage `json:"title"`
	PublishedAt json.RawMessage `json:"published_at"`
}

func (call *chatServerToolCall) setAnthropicResult(b AnthropicContentBlock) {
	call.Status = rawJSONString("completed")
	if b.Signature != "" {
		call.Signature = rawJSONString(b.Signature)
	}
	if b.Kind != "" {
		call.Kind = b.Kind
	}
	value, _ := rawJSONObject(b.Content)
	if b.Type == "web_search_tool_result" {
		var sources []map[string]json.RawMessage
		if json.Unmarshal(b.Content, &sources) == nil {
			for _, source := range sources {
				if source == nil {
					continue
				}
				if rawString(source["type"]) == "web_search_tool_result_error" {
					value = source
					break
				}
				source["type"] = rawJSONString("url")
				if date, ok := source["page_age"]; ok {
					source["published_at"] = date
					delete(source, "page_age")
				}
			}
			if value == nil {
				call.Sources, _ = json.Marshal(sources)
				return
			}
		}
	}
	if b.Type == "" || value == nil || value["error_code"] != nil {
		code := "unavailable"
		if v := rawString(value["error_code"]); v != "" {
			code = v
		}
		call.Status = rawJSONString("failed")
		call.Error, _ = json.Marshal(map[string]string{"code": code})
		return
	}
	doc, _ := rawJSONObject(value["content"])
	call.Page, _ = json.Marshal(deepseekWebPage{URL: value["url"], Title: doc["title"], PublishedAt: value["published_at"]})
}

func deepseekChatHistoryBlocks(wire json.RawMessage) []AnthropicContentBlock {
	var steps []chatServerToolStep
	if len(wire) == 0 || json.Unmarshal(wire, &steps) != nil {
		return nil
	}
	var blocks []AnthropicContentBlock
	for _, step := range steps {
		var calls, results []AnthropicContentBlock
		for _, call := range step.Calls {
			if !IsDeepSeekWebTool(call.Type) || call.ID == "" || call.Action == nil {
				continue
			}
			call.Action["action"] = call.Action["type"]
			delete(call.Action, "type")
			input, _ := json.Marshal(call.Action)
			calls = append(calls, AnthropicContentBlock{Type: "server_tool_use", ID: call.ID, Name: call.Type, Kind: call.Kind, Input: input})
			results = append(results, call.anthropicResult())
		}
		if len(calls) > 0 && step.ReasoningContent != "" {
			blocks = append(blocks, AnthropicContentBlock{Type: "thinking", Thinking: step.ReasoningContent})
		}
		blocks = append(blocks, calls...)
		blocks = append(blocks, results...)
	}
	return blocks
}

func (call chatServerToolCall) anthropicResult() AnthropicContentBlock {
	block := AnthropicContentBlock{Type: "web_fetch_tool_result", ToolUseID: call.ID, Kind: call.Kind, Signature: rawString(call.Signature)}
	search := rawString(call.Action["action"]) == "search"
	if search {
		block.Type = "web_search_tool_result"
	}
	switch {
	case rawString(call.Status) == "failed" || len(call.Error) > 0 && string(call.Error) != "null":
		failure, _ := rawJSONObject(call.Error)
		code := rawString(failure["code"])
		if code == "" {
			code = "unavailable"
		}
		detail := map[string]string{"type": block.Type + "_error", "error_code": code}
		if search {
			block.Content, _ = json.Marshal([]map[string]string{detail})
		} else {
			block.Content, _ = json.Marshal(detail)
		}
	case search:
		sources := []map[string]json.RawMessage{}
		_ = json.Unmarshal(call.Sources, &sources)
		for _, source := range sources {
			if source == nil {
				continue
			}
			source["type"] = rawJSONString("web_search_result")
			if date, ok := source["published_at"]; ok {
				source["page_age"] = date
				delete(source, "published_at")
			}
		}
		block.Content, _ = json.Marshal(sources)
	default:
		var page deepseekWebPage
		_ = json.Unmarshal(call.Page, &page)
		block.Content, _ = json.Marshal(map[string]any{"type": "web_fetch_result", "url": page.URL, "published_at": page.PublishedAt,
			"content": map[string]any{"type": "document", "title": page.Title, "source": AnthropicImageSource{Type: "text", MediaType: "text/plain"}}})
	}
	return block
}

// DeepSeekChatResponseToResponses includes the signed server-side history in the Responses turn.
func DeepSeekChatResponseToResponses(resp *ChatCompletionsResponse, model string, customTools, functionTools map[string]bool, toolSearch bool, namespaceTools map[string]NamespacedToolName) *ResponsesResponse {
	return chatCompletionsResponseToResponses(resp, model, customTools, functionTools, toolSearch, namespaceTools, true)
}

// Preserve provider action parameters, including fields added after this gateway
// release. Only the protocol action type and the placement of sources differ.
func (a WebSearchAction) MarshalJSON() ([]byte, error) {
	if a.providerFields == nil {
		type wire WebSearchAction
		return json.Marshal(wire(a))
	}
	fields := maps.Clone(a.providerFields)
	fields["type"] = rawJSONString(a.Type)
	delete(fields, "sources")
	if len(a.Sources) > 0 {
		fields["sources"] = a.Sources
	}
	return json.Marshal(fields)
}

func deepseekResponsesWebItems(raw json.RawMessage) []ResponsesOutput {
	var steps []chatServerToolStep
	if len(raw) == 0 || json.Unmarshal(raw, &steps) != nil {
		return nil
	}
	var items []ResponsesOutput
	for _, step := range steps {
		var calls []ResponsesOutput
		for _, call := range step.Calls {
			if !IsDeepSeekWebTool(call.Type) || call.ID == "" || rawString(call.Action["type"]) == "" {
				continue
			}
			action := &WebSearchAction{providerFields: call.Action, Type: rawString(call.Action["type"]), Query: rawString(call.Action["query"]),
				Queries: call.Action["queries"], URL: call.Action["url"], Pattern: call.Action["pattern"], Sources: call.Sources}
			if call.Kind == "read_link" {
				action.Type = "open_page"
			}
			calls = append(calls, ResponsesOutput{Type: "web_search_call", ID: call.ID, Kind: call.Kind, Action: action,
				Status: rawString(call.Status), Signature: call.Signature, Page: call.Page, Error: call.Error})
		}
		if len(calls) == 0 {
			continue
		}
		// Even an empty reasoning item separates consecutive steps for turn-two replay.
		if step.ReasoningContent != "" || len(items) > 0 {
			reason := ResponsesOutput{Type: "reasoning", ID: generateItemID()}
			if step.ReasoningContent != "" {
				reason.Summary = []ResponsesSummary{{Type: "summary_text", Text: step.ReasoningContent}}
			}
			items = append(items, reason)
		}
		items = append(items, calls...)
	}
	return items
}

type deepseekResponsesStream struct {
	holding     bool
	sawProgress bool
	pending     []ChatChunkChoice
	lastStepEnd int
	index       int
	items       []ResponsesOutput
}

func (state *ChatCompletionsToResponsesStreamState) EnableDeepSeekWebHistory(tools []ChatTool) {
	state.webHistory = &deepseekResponsesStream{}
	for _, tool := range tools {
		if IsDeepSeekWebTool(tool.Type) {
			state.webHistory.holding = true
			break
		}
	}
}

// Chat sends the complete signed calls on the terminal delta. Keep the answer
// behind these items so streaming clients can replay output in output_index order.
func (w *deepseekResponsesStream) convert(state *ChatCompletionsToResponsesStreamState, choice ChatChunkChoice) []ResponsesStreamEvent {
	event := choice.ServerToolEvent
	if event != nil {
		w.holding = true
		w.sawProgress = true
	}
	wire := choice.Delta.ServerToolCalls
	if !w.holding && len(wire) == 0 {
		return chatChoiceToResponsesEvents(choice, state)
	}
	choice.Delta.ServerToolCalls = nil
	if choice.Delta.reasoningText() != nil || choice.Delta.Content != nil || len(choice.Delta.ToolCalls) != 0 || choice.FinishReason != nil {
		w.pending = append(w.pending, choice)
	}
	if event != nil && event.Type == "step_reasoning_done" {
		w.lastStepEnd = len(w.pending)
	}
	if len(wire) == 0 && choice.FinishReason == nil {
		if !w.sawProgress && choice.Delta.Content != nil && *choice.Delta.Content != "" {
			// No web step preceded the answer. Stream ordinary content now.
			return w.finish(state, nil)
		}
		return nil
	}
	return w.finish(state, wire)
}

func (w *deepseekResponsesStream) finish(state *ChatCompletionsToResponsesStreamState, wire json.RawMessage) []ResponsesStreamEvent {
	w.holding = false
	var events []ResponsesStreamEvent
	items := deepseekResponsesWebItems(wire)
	if len(items) != 0 && len(w.items) == 0 {
		w.index = state.nextOutputIndex
		w.items = items
		events = append(events, deepseekWebStepEvents(state, items)...)
		if w.lastStepEnd == 0 {
			w.consumeSignedReasoningPrefix(items)
		}
	}
	for i, choice := range w.pending {
		if len(items) > 0 && i < w.lastStepEnd {
			choice.Delta.Reasoning, choice.Delta.ReasoningContent = nil, nil
		}
		events = append(events, chatChoiceToResponsesEvents(choice, state)...)
	}
	w.pending = nil
	w.lastStepEnd = 0
	return events
}

// A terminal-only relay can omit step_reasoning_done. Consume the signed
// steps only when their complete text matches the leading pending deltas.
func (w *deepseekResponsesStream) consumeSignedReasoningPrefix(items []ResponsesOutput) {
	var prefix strings.Builder
	for _, item := range items {
		if item.Type == "reasoning" {
			_, _ = prefix.WriteString(responsesReasoningText(item))
		}
	}
	remaining := prefix.String()
	if remaining == "" {
		return
	}
	for i, choice := range w.pending {
		text := choice.Delta.reasoningText()
		if text == nil {
			continue
		}
		if final, matched := strings.CutPrefix(*text, remaining); matched {
			w.lastStepEnd = i
			w.pending[i].Delta.ReasoningContent = &final
			w.pending[i].Delta.Reasoning = nil
			return
		}
		var matched bool
		if remaining, matched = strings.CutPrefix(remaining, *text); !matched {
			return
		}
	}
}

// All parallel calls in a step are announced before any of their results.
func deepseekWebStepEvents(state *ChatCompletionsToResponsesStreamState, items []ResponsesOutput) []ResponsesStreamEvent {
	var events []ResponsesStreamEvent
	for len(items) > 0 {
		if item := items[0]; item.Type == "reasoning" {
			index := state.allocOutputIndex()
			for _, typ := range []string{"response.output_item.added", "response.output_item.done"} {
				events = append(events, chatToResponsesEvent(state, typ, &ResponsesStreamEvent{OutputIndex: index, Item: &item}))
			}
			items = items[1:]
			continue
		}
		n := 1
		for n < len(items) && items[n].Type == "web_search_call" {
			n++
		}
		firstIndex := state.nextOutputIndex
		for _, item := range items[:n] {
			index := state.allocOutputIndex()
			start := item
			start.Status, start.Page, start.Signature, start.Error = "in_progress", nil, nil, nil
			action := *item.Action
			action.Sources = nil
			start.Action = &action
			events = append(events, chatToResponsesEvent(state, "response.output_item.added", &ResponsesStreamEvent{OutputIndex: index, Item: &start}))
			events = append(events, chatToResponsesEvent(state, "response.web_search_call.in_progress", &ResponsesStreamEvent{OutputIndex: index, ItemID: item.ID}))
		}
		for i, item := range items[:n] {
			index := firstIndex + i
			for _, phase := range []string{"searching", "completed"} {
				events = append(events, chatToResponsesEvent(state, "response.web_search_call."+phase, &ResponsesStreamEvent{OutputIndex: index, ItemID: item.ID}))
			}
			events = append(events, chatToResponsesEvent(state, "response.output_item.done", &ResponsesStreamEvent{OutputIndex: index, Item: &item}))
		}
		items = items[n:]
	}
	return events
}

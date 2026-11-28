package apicompat

import (
	"encoding/json"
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

package service

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
)

// Legacy compatibility explicitly restores the ordinary account pool policy.
// Owner-binding opt-out alone retains the existing strict recovery policy.
func (s *OpenAIGatewayService) openAIWSAccountReplayPayloadPortable(raw []byte) bool {
	if s.openAILegacyCompatibility() {
		return openAIWSFullHistoryPayloadPortable(raw)
	}
	return openAIWSHandshakePayloadPortable(raw)
}

// This is a lossless admission check; it never decrypts, strips or rewrites
// history. Only a certified refusal before delivery may use it for failover.
func openAIWSFullHistoryPayloadPortable(raw []byte) bool {
	if !openAIEncryptedJSONUnambiguous(raw) {
		return false
	}
	return openAIWSFullHistoryRootPortable(gjson.ParseBytes(raw))
}

// The caller must validate the exact, unchanged body before sharing its root.
func openAIWSFullHistoryRootPortable(root gjson.Result) bool {
	if !root.IsObject() || openAIWSFullHistoryHasOwnedResource(root, 0) || !openAIWSReplayToolsPortable(root.Get("tools")) {
		return false
	}
	allowed := map[string]bool{"type": true, "model": true, "input": true, "instructions": true,
		"stream": true, "store": true, "tools": true, "tool_choice": true, "parallel_tool_calls": true,
		"max_output_tokens": true, "temperature": true, "top_p": true, "reasoning": true,
		"text": true, "include": true, "truncation": true, "metadata": true,
		"prompt_cache_key": true, "prompt_cache_retention": true, "service_tier": true,
		"client_metadata": true, "safety_identifier": true, "previous_response_id": true, "conversation": true, "conversation_id": true}
	known := true
	root.ForEach(func(key, _ gjson.Result) bool { known = allowed[key.String()]; return known })
	if !known {
		return false
	}
	choice := root.Get("tool_choice")
	if choice.Exists() && choice.Type != gjson.Null && choice.Type != gjson.String &&
		(!choice.IsObject() || choice.Get("type").String() != "function" || choice.Get("name").Type != gjson.String) {
		return false
	}
	for _, key := range []string{"previous_response_id", "conversation", "conversation_id"} {
		if v := root.Get(key); v.Exists() && v.Type != gjson.Null && v.String() != "" {
			return false
		}
	}
	input := root.Get("input")
	if input.Type == gjson.String {
		return true
	}
	if !input.IsArray() {
		return false
	}
	calls, outputs := map[string]bool{}, map[string]bool{}
	for _, item := range input.Array() {
		if !item.IsObject() {
			return false
		}
		switch item.Get("type").String() {
		case "", "message":
			switch item.Get("role").String() {
			case "user", "system", "developer", "assistant":
			default:
				return false
			}
			content := item.Get("content")
			if content.Type != gjson.String && !content.IsArray() {
				return false
			}
			if content.Type == gjson.String {
				continue
			}
			for _, part := range content.Array() {
				if !part.IsObject() {
					return false
				}
				switch part.Get("type").String() {
				case "text", "input_text", "output_text":
					if part.Get("text").Type != gjson.String {
						return false
					}
				case "refusal":
					if part.Get("refusal").Type != gjson.String {
						return false
					}
				default:
					return false
				}
			}
		case "function_call":
			id := strings.TrimSpace(item.Get("call_id").String())
			if id == "" || calls[id] || item.Get("name").Type != gjson.String || item.Get("arguments").Type != gjson.String {
				return false
			}
			calls[id] = true
		case "function_call_output":
			id := strings.TrimSpace(item.Get("call_id").String())
			if id == "" || !calls[id] || outputs[id] || !item.Get("output").Exists() {
				return false
			}
			outputs[id] = true
		case "reasoning", "compaction":
			// These opaque bytes are forwarded as supplied. B may reject them.
			if item.Get("encrypted_content").Type != gjson.String || item.Get("encrypted_content").String() == "" {
				return false
			}
		default:
			return false
		}
	}
	for id := range calls {
		if !outputs[id] {
			return false
		}
	}
	return true
}

func openAIWSFullHistoryHasOwnedResource(value gjson.Result, depth int) bool {
	if depth > 64 {
		return true
	}
	if !value.IsObject() && !value.IsArray() {
		return false
	}
	bound := false
	value.ForEach(func(key, child gjson.Result) bool {
		switch key.String() {
		case "file_id", "vector_store_ids", "container", "computer", "environment":
			bound = true
		default:
			bound = openAIWSFullHistoryHasOwnedResource(child, depth+1)
		}
		return !bound
	})
	return bound
}

// Terminal output proves only what this socket observed. A server-side
// conversation or owned resource can contribute older, unread context which
// must remain a dependency when later turns contain only a response pointer.
func openAIWSReplaySourceSelfContained(raw []byte) bool {
	if !openAIEncryptedJSONUnambiguous(raw) {
		return false
	}
	root := gjson.ParseBytes(raw)
	if !root.IsObject() || openAIWSFullHistoryHasOwnedResource(root, 0) || !openAIWSReplayToolsPortable(root.Get("tools")) {
		return false
	}
	for _, key := range []string{"conversation", "conversation_id"} {
		if value := root.Get(key); value.Exists() && value.Type != gjson.Null && value.String() != "" {
			return false
		}
	}
	input := root.Get("input")
	return input.Type == gjson.String || input.IsArray()
}

func (s *OpenAIGatewayService) buildOpenAIWSAccountRetryPayload(payload []byte, fullInput []json.RawMessage, complete bool, originalModel string) ([]byte, bool, error) {
	if !s.openAILegacyCompatibility() {
		return buildOpenAIWSCurrentTurnRetryPayload(payload, fullInput, complete, originalModel)
	}
	if !complete {
		return nil, false, nil
	}
	rebuilt, err := setOpenAIWSPayloadInputSequence(payload, fullInput, true)
	if err != nil {
		return nil, false, err
	}
	rebuilt = RemovePreviousResponseIDFromBody(rebuilt)
	if !openAIWSFullHistoryPayloadPortable(rebuilt) {
		return nil, false, nil
	}
	if originalModel != "" {
		rebuilt = s.ReplaceModelInBody(rebuilt, originalModel)
	}
	return rebuilt, true, nil
}

func (s *OpenAIGatewayService) buildOpenAIWSAccountReplayInputSequence(previous []json.RawMessage, previousExists bool, current []byte, hasPrevious bool) ([]json.RawMessage, bool, error) {
	if !s.openAILegacyCompatibility() {
		return buildOpenAIWSReplayInputSequence(previous, previousExists, current, hasPrevious)
	}
	items, exists, err := openAIWSExtractNormalizedInputSequence(current)
	if err == nil && gjson.GetBytes(current, "input").Type == gjson.String {
		message, marshalErr := json.Marshal(map[string]any{"role": "user", "content": gjson.GetBytes(current, "input").String()})
		if marshalErr != nil {
			return nil, false, marshalErr
		}
		items = []json.RawMessage{message}
	}
	if err != nil || !hasPrevious || !previousExists {
		return items, exists, err
	}
	if openAIWSRawItemsHasPrefix(items, previous) {
		return items, exists, nil
	}
	merged := make([]json.RawMessage, 0, len(previous)+len(items))
	merged = append(merged, previous...)
	merged = append(merged, items...)
	return merged, previousExists || exists, nil
}

// The passthrough relay has two goroutines; retain only the current accepted
// turn and complete prior outputs, under one lock. This state never executes a
// tool and never re-sends an already completed response.create.
type openAIWSAccountReplayHistory struct {
	mu                    sync.Mutex
	service               *OpenAIGatewayService
	payload               []byte
	input                 []json.RawMessage
	inputExists, complete bool
	lastResponseID        string
	outputComplete        bool
	invalidated           bool
}

const openAIWSAccountReplayHistoryMaxBytes = 8 * 1024 * 1024

func (h *openAIWSAccountReplayHistory) withinLimit() bool {
	bytes := len(h.payload)
	for _, item := range h.input {
		bytes += len(item)
		if bytes > openAIWSAccountReplayHistoryMaxBytes {
			break
		}
	}
	if bytes > openAIWSAccountReplayHistoryMaxBytes {
		h.invalidated = true
		h.input, h.payload = nil, nil
		h.inputExists, h.complete = false, false
		return false
	}
	return true
}

func (h *openAIWSAccountReplayHistory) begin(payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.invalidated {
		return
	}
	previous := gjson.GetBytes(payload, "previous_response_id").String()
	items, exists, err := h.service.buildOpenAIWSAccountReplayInputSequence(h.input, h.inputExists, payload, previous != "")
	h.complete = err == nil && !h.invalidated && openAIWSReplaySourceSelfContained(payload) && (previous == "" ||
		(h.complete && h.outputComplete && previous == h.lastResponseID))
	h.input, h.inputExists = items, exists
	h.payload = append([]byte(nil), payload...)
	h.outputComplete = false
	h.withinLimit()
}

func (h *openAIWSAccountReplayHistory) observe(eventType string, payload []byte) {
	if eventType != "response.completed" && eventType != "response.done" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.invalidated {
		return
	}
	output := gjson.GetBytes(payload, "response.output")
	h.outputComplete = output.IsArray()
	if !h.outputComplete {
		return
	}
	for _, item := range output.Array() {
		h.input = append(h.input, json.RawMessage(item.Raw))
	}
	h.inputExists = true
	h.lastResponseID = gjson.GetBytes(payload, "response.id").String()
	h.withinLimit()
}

func (h *openAIWSAccountReplayHistory) invalidate() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.invalidated = true
}

func (h *openAIWSAccountReplayHistory) retryPayload() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	payload, safe, err := h.service.buildOpenAIWSAccountRetryPayload(h.payload, h.input, h.inputExists && h.complete && !h.invalidated, "")
	if err != nil || !safe {
		return nil
	}
	return payload
}

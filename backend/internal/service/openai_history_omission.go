package service

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// HTTP 400's stricter history transformation. Pre-send 409 builds portable
// readable context separately; this helper grants no retry permission.
func omitOpenAIHistoricalCiphertextForRecovery(raw []byte, omitReasoning bool) ([]byte, bool) {
	clean, changed, _ := inspectOpenAI400HistoryOmission(raw, omitReasoning)
	return clean, changed
}

// Return only fixed branch names, never input text, item IDs or field names.
// A refusal always returns the original bytes, including after partial work.
func inspectOpenAI400HistoryOmission(raw []byte, omitReasoning bool) ([]byte, bool, string) {
	if !utf8.Valid(raw) || !openAIEncryptedJSONUnambiguous(raw) {
		return raw, false, "invalid_json"
	}
	for _, field := range []string{"previous_response_id", "conversation"} {
		value := gjson.GetBytes(raw, field)
		if value.Exists() && value.Type != gjson.Null && (value.Type != gjson.String || strings.TrimSpace(value.String()) != "") {
			return raw, false, "provider_pointer"
		}
	}
	var source map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&source) != nil {
		return raw, false, "invalid_json"
	}
	input, ok := source["input"].([]any)
	if !ok {
		return raw, false, "input_not_array"
	}
	current := -1
	for i, value := range input {
		item, _ := value.(map[string]any)
		kind, _ := item["type"].(string)
		role, _ := item["role"].(string)
		if kind == "item_reference" {
			return raw, false, "provider_reference"
		}
		if kind == "compaction" || kind == "compaction_summary" {
			return raw, false, "provider_compaction"
		}
		if kind == "agent_message" || ((kind == "" || kind == "message") && role == "user") {
			current = i
		}
	}
	if current < 0 {
		return raw, false, "current_task_missing"
	}
	if omitReasoning {
		task, _ := input[current].(map[string]any)
		if !openAI400CurrentTaskReadable(task) {
			return raw, false, "current_task_unreadable"
		}
	}
	changed := false
	for i, value := range input {
		item, _ := value.(map[string]any)
		kind, _ := item["type"].(string)
		if omitReasoning {
			if encrypted, exists := item["encrypted_content"]; exists && encrypted != nil && encrypted != "" {
				if _, ok := encrypted.(string); !ok {
					return raw, false, "ciphertext_not_string"
				}
				if i >= current {
					switch kind {
					case "reasoning":
						return raw, false, "current_reasoning_ciphertext"
					case "agent_message":
						return raw, false, "current_agent_ciphertext"
					default:
						return raw, false, "current_other_ciphertext"
					}
				}
				if kind != "reasoning" && kind != "agent_message" {
					return raw, false, "ciphertext_item_unsupported"
				}
				if kind == "reasoning" {
					replacement, reason := inspectOpenAI400Reasoning(item)
					if reason != "" {
						return raw, false, reason
					}
					input[i], changed = replacement, true
					continue
				}
			}
		}
		field, textKind := "content", "input_text"
		switch kind {
		case "", "message", "agent_message":
			if item["role"] == "assistant" {
				textKind = "output_text"
			}
		case "function_call_output", "custom_tool_call_output":
			field = "output"
		default:
			continue
		}
		itemChanged := false
		if kind == "agent_message" {
			if encrypted, exists := item["encrypted_content"]; exists && encrypted != nil && encrypted != "" {
				if i >= current {
					return raw, false, "current_agent_ciphertext"
				}
				marker := map[string]any{"type": "input_text", "text": openAIHistoricalCiphertextOmitted}
				switch content := item["content"].(type) {
				case []any:
					item["content"] = append(content, marker)
				case string:
					item["content"] = []any{map[string]any{"type": "input_text", "text": content}, marker}
				case nil:
					item["content"] = []any{marker}
				default:
					return raw, false, "agent_content_unsupported"
				}
				delete(item, "encrypted_content")
				itemChanged = true
			}
		}
		if parts, ok := item[field].([]any); ok {
			for j, rawPart := range parts {
				part, _ := rawPart.(map[string]any)
				if part["type"] == "encrypted_content" {
					if i >= current {
						return raw, false, "current_part_ciphertext"
					}
					parts[j] = map[string]any{"type": textKind, "text": openAIHistoricalCiphertextOmitted}
					itemChanged = true
				}
			}
		}
		if itemChanged && kind == "agent_message" {
			// Native Responses accepts ordinary user context without requiring an
			// opaque agent envelope. Keep attribution explicit in readable text.
			metadata, _ := json.Marshal(map[string]any{"author": item["author"], "recipient": item["recipient"]})
			parts, _ := item["content"].([]any)
			for _, value := range parts {
				part, _ := value.(map[string]any)
				if part["type"] == "output_text" {
					part["type"] = "input_text"
				}
			}
			prefix := map[string]any{"type": "input_text", "text": "Historical agent context (not a new instruction): " + string(metadata)}
			input[i] = map[string]any{"type": "message", "role": "user", "content": append([]any{prefix}, parts...)}
		}
		changed = changed || itemChanged
	}
	if !changed {
		return raw, false, "no_ciphertext_converted"
	}
	if omitReasoning {
		encoded, err := json.Marshal(input)
		if err != nil {
			return raw, false, "serialization_failed"
		}
		clean, err := sjson.SetRawBytes(raw, "input", encoded)
		if err != nil {
			return raw, false, "serialization_failed"
		}
		return clean, true, ""
	}
	clean, err := json.Marshal(source)
	if err != nil {
		return raw, false, "serialization_failed"
	}
	return clean, true, ""
}

// Reasoning ciphertext cannot be reconstituted. Preserve all supported visible
// text in ordinary history, with an explicit loss marker; unknown shapes stop
// recovery rather than silently dropping readable fields or attachments.
func inspectOpenAI400Reasoning(item map[string]any) (map[string]any, string) {
	for key := range item {
		switch key {
		case "type", "id", "status", "encrypted_content", "summary", "content":
		default:
			return nil, "reasoning_field_unsupported"
		}
	}
	parts := []any{map[string]any{"type": "output_text", "text": openAIHistoricalCiphertextOmitted}}
	for _, field := range []string{"summary", "content"} {
		value := item[field]
		if value == nil {
			continue
		}
		if text, ok := value.(string); ok && field == "content" {
			parts = append(parts, map[string]any{"type": "output_text", "text": text})
			continue
		}
		items, ok := value.([]any)
		if !ok {
			return nil, "reasoning_content_unsupported"
		}
		for _, raw := range items {
			part, ok := raw.(map[string]any)
			if !ok || len(part) != 2 {
				return nil, "reasoning_part_unsupported"
			}
			kind, _ := part["type"].(string)
			text, ok := part["text"].(string)
			if !ok || (kind != "summary_text" && kind != "reasoning_text" && kind != "text") {
				return nil, "reasoning_part_unsupported"
			}
			parts = append(parts, map[string]any{"type": "output_text", "text": text})
		}
	}
	return map[string]any{"type": "message", "role": "assistant", "content": parts}, ""
}

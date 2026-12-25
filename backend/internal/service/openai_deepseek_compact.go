package service

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// buildDeepSeekCompactChatBody rewrites a native remote compaction v2 request
// into a normal chat turn DeepSeek can answer. DeepSeek's /responses ignores
// the compaction_trigger item and just continues the conversation, so the
// trigger is dropped and a summary instruction is appended as a trailing user
// message. stream is forced false so the bridge buffers the reply for
// compaction synthesis (a compact response is a single short item).
func buildDeepSeekCompactChatBody(body []byte) ([]byte, error) {
	var payload map[string]any
	if err := decodeOpenAIJSONUseNumber(body, &payload); err != nil {
		return nil, fmt.Errorf("decode deepseek compact body: %w", err)
	}

	input, _ := payload["input"].([]any)
	filtered := make([]any, 0, len(input)+1)
	for _, raw := range input {
		if item, ok := raw.(map[string]any); ok && strings.TrimSpace(stringValue(item["type"])) == "compaction_trigger" {
			continue
		}
		filtered = append(filtered, raw)
	}
	filtered = append(filtered, map[string]any{
		"type": "message",
		"role": "user",
		"content": []any{map[string]any{
			"type": "input_text",
			"text": grokCompactSummaryPrompt,
		}},
	})
	payload["input"] = filtered
	payload["stream"] = false

	encoded, err := marshalOpenAIUpstreamJSON(payload)
	if err != nil {
		return nil, fmt.Errorf("encode deepseek compact body: %w", err)
	}
	return encoded, nil
}

// compactSummaryTextFromResponses joins the visible text of every message item
// in a converted Responses output. The Chat bridge turns a DeepSeek chat reply
// into a single message item whose output_text parts hold the summary.
func compactSummaryTextFromResponses(output []apicompat.ResponsesOutput) string {
	var parts []string
	for _, item := range output {
		if item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			if text := strings.TrimSpace(part.Text); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

// buildDeepSeekCompactResponse replaces a normal Responses output with a single
// remote-compaction item. Codex may retain only encrypted_content on replay.
func buildDeepSeekCompactResponse(resp *apicompat.ResponsesResponse, summary string) *apicompat.ResponsesResponse {
	out := *resp
	summary = strings.TrimSpace(summary)
	out.Status = "completed"
	out.Output = []apicompat.ResponsesOutput{{
		Type:   "compaction",
		ID:     "cmp_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		Status: "completed",
		// Codex only emits ResponseEvent::OutputItemDone for a compaction item
		// when the wire object carries encrypted_content. DeepSeek has no
		// encrypted reasoning channel, so retain the visible summary as the
		// opaque compaction payload accepted by the client.
		EncryptedContent: summary,
		Summary: []apicompat.ResponsesSummary{{
			Type: "summary_text",
			Text: summary,
		}},
	}}
	return &out
}

// Only the tagged plaintext emitted by this bridge is usable as a fallback.
// Never interpret an opaque provider state as conversation text.
func deepSeekTaggedSummary(payload string) (string, bool) {
	text, ok := strings.CutPrefix(strings.TrimSpace(payload), "<summary>")
	if !ok {
		return "", false
	}
	text, ok = strings.CutSuffix(text, "</summary>")
	if !ok {
		return "", false
	}
	return strings.TrimSpace(text), true
}

func replayDeepSeekCompaction(body []byte) ([]byte, error) {
	if !bytes.Contains(body, []byte("compaction")) && !JSONMayEscapePlainASCII(body) {
		return body, nil
	}
	input := parseRawJSONView(body).Get("input")
	if !input.IsArray() {
		return body, nil
	}
	var edits []jsonSpanEdit
	var replayErr error
	input.ForEach(func(index, item gjson.Result) bool {
		if !isOpenAICompactionType(item.Get("type").Str) {
			return true
		}
		summary := compactSummaryText(item.Get("summary").Value())
		if text, tagged := deepSeekTaggedSummary(summary); tagged {
			summary = text
		} else if summary == "" {
			summary, _ = deepSeekTaggedSummary(item.Get("encrypted_content").Str)
		}
		if summary == "" {
			replayErr = fmt.Errorf("input[%d]: DeepSeek cannot replay compaction without a readable summary", index.Int())
			return false
		}
		message, err := marshalOpenAIUpstreamJSON(map[string]string{
			"type": "message", "role": "assistant",
			"content": "<conversation_summary>\n" + summary + "\n</conversation_summary>",
		})
		if err != nil {
			replayErr = err
			return false
		}
		edit, ok := newJSONSpanEdit(item, string(message))
		if !ok {
			replayErr = fmt.Errorf("invalid compaction item at input[%d]", index.Int())
			return false
		}
		edits = append(edits, edit)
		return true
	})
	if replayErr != nil {
		return nil, replayErr
	}
	out, ok := applyJSONSpanEdits(body, edits)
	if !ok {
		return nil, fmt.Errorf("invalid compaction history")
	}
	return out, nil
}

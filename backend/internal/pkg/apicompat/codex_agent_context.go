package apicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var codexContextTagName = regexp.MustCompile("^[A-Za-z0-9_]{1,128}$")

type codexLegacyContextSourceKey struct{}
type codexLegacyContextSource map[string]int

// WithCodexLegacyContextSource is called only by the original OpenAI Responses
// HTTP ingress, before any JSON rewrite. Retain only the old, fully validated
// source items; decoded DTOs and other protocol entries cannot grant this scope.
func WithCodexLegacyContextSource(ctx context.Context, body []byte) context.Context {
	var candidates []gjson.Result
	input := gjson.GetBytes(body, "input")
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool {
			if isCodexContext(item) {
				candidates = append(candidates, item)
			}
			return true
		})
	}
	if len(candidates) == 0 || !HasUniqueJSONMembers(body) {
		return ctx
	}
	sources := make(codexLegacyContextSource, len(candidates))
	for _, item := range candidates {
		sources[codexContextItemIdentity(item.Raw)]++
	}
	return context.WithValue(ctx, codexLegacyContextSourceKey{}, sources)
}

// ApplyCodexLegacyContext converts admitted source items only at a nonnative
// outbound boundary or compact. Match every original field and occurrence so
// later rewrites cannot manufacture eligibility. The ingress snapshot remains
// immutable when an account attempt is retried.
func ApplyCodexLegacyContext(ctx context.Context, body []byte) ([]byte, bool) {
	sources, _ := ctx.Value(codexLegacyContextSourceKey{}).(codexLegacyContextSource)
	if len(sources) == 0 {
		return body, false
	}
	used := make(map[string]int)
	var items []json.RawMessage
	changed := false
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body, false
	}
	input.ForEach(func(_, item gjson.Result) bool {
		raw := json.RawMessage(item.Raw)
		if isCodexContext(item) {
			identity := codexContextItemIdentity(item.Raw)
			if identity != "" && used[identity] < sources[identity] {
				raw = codexContextMessage(item)
				used[identity]++
				changed = true
			}
		}
		items = append(items, raw)
		return true
	})
	if !changed || !HasUniqueJSONMembers(body) {
		return body, false
	}
	normalized, err := sjson.SetBytes(body, "input", items)
	if err != nil {
		return body, false
	}
	return normalized, true
}

func codexContextItemIdentity(raw string) string {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return ""
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func codexContextMessage(item gjson.Result) json.RawMessage {
	name, output := item.Get("name").String(), item.Get("output").String()
	text := "<external_" + name + ">\n" + output + "\n</external_" + name + ">"
	if !knownCodexContextName(name) {
		tag := "agent_context"
		if codexContextTagName.MatchString(name) {
			tag = name
		}
		text = "<external_" + tag + ">" + output + "</external_" + tag + ">"
	} else if codexStandaloneContextName(name) {
		text = "<external_" + name + ">" + output + "</external_" + name + ">"
	}
	message, _ := json.Marshal(map[string]any{
		"type": "message",
		"role": "user",
		"content": []any{map[string]any{
			"type": "input_text",
			"text": text,
		}},
	})
	return message
}

func isCodexContext(item gjson.Result) bool {
	if item.Get("type").String() != "function_call_output" || item.Get("namespace").String() != "agent" {
		return false
	}
	for _, field := range []string{"call_id", "tool_call_id"} {
		id := item.Get(field)
		if id.Exists() && (id.Type != gjson.String || strings.TrimSpace(id.String()) != "") {
			return false
		}
	}
	output := item.Get("output")
	if output.Type != gjson.String {
		return false
	}
	name := item.Get("name").String()
	if !knownCodexContextName(name) {
		return true
	}
	if codexStandaloneContextName(name) {
		if name == "untrusted_content" {
			return true
		}
		if name == "proposed_plan" {
			return output.String() != ""
		}
		return strings.TrimSpace(output.String()) != ""
	}
	if name == "codex_apps_open_page" {
		return validCodexPageSnapshot(output.String())
	}
	const prefix = "codex_apps_selected_page_part_"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	part, total, ok := strings.Cut(strings.TrimPrefix(name, prefix), "_of_")
	if !ok {
		return false
	}
	partNumber, partErr := strconv.Atoi(part)
	totalNumber, totalErr := strconv.Atoi(total)
	if partErr != nil || totalErr != nil || partNumber < 1 || partNumber > totalNumber ||
		strconv.Itoa(partNumber) != part || strconv.Itoa(totalNumber) != total {
		return false
	}
	// Snapshot parts may split a JSON document, so validate the matching envelope
	// rather than requiring each part to be independently valid JSON.
	header, snapshot, hasNewline := strings.Cut(output.String(), "\n")
	wantHeader := "Companion Page snapshot part " + part + " of " + total + ":"
	return hasNewline && strings.TrimSuffix(header, "\r") == wantHeader && strings.TrimSpace(snapshot) != "" &&
		(totalNumber > 1 || validCodexPageSnapshot(snapshot))
}

func validCodexPageSnapshot(text string) bool {
	if !HasUniqueJSONMembers([]byte(text)) {
		return false
	}
	var snapshot map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &snapshot) != nil {
		return false
	}
	id, exists := snapshot["page_id"]
	if !exists {
		return false
	}
	if bytes.Equal(bytes.TrimSpace(id), []byte("null")) {
		return true
	}
	var value string
	return json.Unmarshal(id, &value) == nil && strings.TrimSpace(value) != ""
}

func knownCodexContextName(name string) bool {
	return name == "codex_apps_open_page" || codexStandaloneContextName(name) || strings.HasPrefix(name, "codex_apps_selected_page_part_")
}

func codexStandaloneContextName(name string) bool {
	switch name {
	case "browser_info", "browser_tabs", "terminal_info", "goal_objective", "untrusted_context", "ide_context", "untrusted_content", "proposed_plan":
		return true
	}
	return false
}

// HasUniqueJSONMembers rejects duplicate members before a compatibility rewrite.
// This is the original handler check, also used by the bootstrap normalizers.
func HasUniqueJSONMembers(body []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(body))
	return UniqueJSONDocument(decoder, -1)
}

// UniqueJSONDocument accepts a single JSON value, retaining the caller's number
// semantics. A negative maxDepth leaves the limit to the standard decoder.
func UniqueJSONDocument(decoder *json.Decoder, maxDepth int) bool {
	if !consumeUniqueJSONValue(decoder, 0, maxDepth) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func consumeUniqueJSONValue(decoder *json.Decoder, depth, maxDepth int) bool {
	if maxDepth >= 0 && depth > maxDepth {
		return false
	}
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return true
	}

	switch delim {
	case '{':
		members := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return false
			}
			key, ok := keyToken.(string)
			if !ok {
				return false
			}
			if _, duplicate := members[key]; duplicate {
				return false
			}
			members[key] = struct{}{}
			if !consumeUniqueJSONValue(decoder, depth+1, maxDepth) {
				return false
			}
		}
		end, err := decoder.Token()
		return err == nil && end == json.Delim('}')
	case '[':
		for decoder.More() {
			if !consumeUniqueJSONValue(decoder, depth+1, maxDepth) {
				return false
			}
		}
		end, err := decoder.Token()
		return err == nil && end == json.Delim(']')
	default:
		return false
	}
}

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/tidwall/gjson"
)

const claudeToolRecoveryExtra = "claude_tool_text_recovery"
const claudeRecoveryLimit = 1 << 20
const claudeRecoveryFrames = 16384
const claudeRecoverySchemaLimit = 64 << 10

var errClaudeRecoveryProtocol = errors.New("claude text tool recovery rejected an incomplete or ambiguous call")

type claudeRecoveryPolicy struct {
	schemas  map[string]json.RawMessage
	choice   string
	parallel bool
}

// The opt-in is account-scoped and supports only native Anthropic API-key
// Messages requests with client-side tools. Hosted tools cannot be replayed.
func newClaudeRecoveryPolicy(account *Account, body []byte) *claudeRecoveryPolicy {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey {
		return nil
	}
	enabled, _ := account.Extra[claudeToolRecoveryExtra].(bool)
	if !enabled || !strings.Contains(strings.ToLower(gjson.GetBytes(body, "model").String()), "claude") || !gjson.GetBytes(body, "stream").Bool() {
		return nil
	}
	tools := gjson.GetBytes(body, "tools").Array()
	if len(tools) == 0 || len(tools) > 64 {
		return nil
	}
	p := &claudeRecoveryPolicy{schemas: make(map[string]json.RawMessage), parallel: true}
	for _, tool := range tools {
		name := tool.Get("name").String()
		typ := tool.Get("type").String()
		schema := tool.Get("input_schema")
		if name == "" || len(name) > 256 || (typ != "" && typ != "custom") || !schema.IsObject() || len(schema.Raw) > claudeRecoverySchemaLimit || tool.Get("defer_loading").Bool() {
			return nil
		}
		if _, exists := p.schemas[name]; exists {
			return nil
		}
		p.schemas[name] = json.RawMessage(schema.Raw)
	}
	choice := gjson.GetBytes(body, "tool_choice")
	switch choice.Get("type").String() {
	case "", "auto", "any":
	case "tool":
		p.choice = choice.Get("name").String()
		if p.schemas[p.choice] == nil {
			return nil
		}
	default:
		return nil
	}
	p.parallel = !choice.Get("disable_parallel_tool_use").Bool()
	return p
}

type claudeRecoveredCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type claudeRecoverySchemaLoader struct{}

func (claudeRecoverySchemaLoader) Load(string) (any, error) {
	return nil, errors.New("external tool schemas are disabled")
}

// Decode with duplicate-key, depth, token-count and number-expansion limits.
// UseNumber preserves large integer IDs when validating schema/arguments.
func decodeClaudeRecoveryJSON(raw []byte) (any, error) {
	if !utf8.Valid(raw) {
		return nil, errClaudeRecoveryProtocol
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	budget := 32768
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		budget--
		if depth > 64 || budget < 0 {
			return nil, errClaudeRecoveryProtocol
		}
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch v := t.(type) {
		case json.Delim:
			switch v {
			case '{':
				obj := make(map[string]any)
				for d.More() {
					k, err := d.Token()
					if err != nil {
						return nil, err
					}
					key, ok := k.(string)
					if !ok {
						return nil, errClaudeRecoveryProtocol
					}
					if _, exists := obj[key]; exists {
						return nil, errClaudeRecoveryProtocol
					}
					value, err := read(depth + 1)
					if err != nil {
						return nil, err
					}
					obj[key] = value
				}
				end, err := d.Token()
				if err != nil || end != json.Delim('}') {
					return nil, errClaudeRecoveryProtocol
				}
				return obj, nil
			case '[':
				var arr []any
				for d.More() {
					value, err := read(depth + 1)
					if err != nil {
						return nil, err
					}
					arr = append(arr, value)
				}
				end, err := d.Token()
				if err != nil || end != json.Delim(']') {
					return nil, errClaudeRecoveryProtocol
				}
				return arr, nil
			default:
				return nil, errClaudeRecoveryProtocol
			}
		case json.Number:
			s := v.String()
			if len(s) > 256 {
				return nil, errClaudeRecoveryProtocol
			}
			if at := strings.IndexAny(s, "eE"); at >= 0 {
				n, err := strconv.Atoi(s[at+1:])
				if err != nil || n > 256 || n < -256 {
					return nil, errClaudeRecoveryProtocol
				}
			}
		}
		return t, nil
	}
	value, err := read(0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); !errors.Is(err, io.EOF) {
		return nil, errClaudeRecoveryProtocol
	}
	return value, nil
}

func (p *claudeRecoveryPolicy) parse(text string) ([]claudeRecoveredCall, bool, error) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "<tool_calls>") {
		return nil, false, nil
	}
	afterTag := strings.TrimSpace(strings.TrimPrefix(text, "<tool_calls>"))
	// A tag mentioned in an explanation is not a tool call candidate.
	if !strings.HasPrefix(afterTag, "[") {
		return nil, false, nil
	}
	if end := strings.LastIndex(text, "</tool_calls>"); end >= 0 && strings.TrimSpace(text[end+len("</tool_calls>"):]) != "" {
		return nil, false, nil
	}
	if !strings.HasSuffix(text, "</tool_calls>") {
		return nil, true, errClaudeRecoveryProtocol
	}
	raw := []byte(strings.TrimSuffix(strings.TrimPrefix(text, "<tool_calls>"), "</tool_calls>"))
	value, err := decodeClaudeRecoveryJSON(raw)
	if err != nil {
		return nil, true, errClaudeRecoveryProtocol
	}
	arr, ok := value.([]any)
	if !ok || len(arr) == 0 || len(arr) > 32 || (!p.parallel && len(arr) > 1) {
		return nil, true, errClaudeRecoveryProtocol
	}
	var originals []claudeRecoveredCall
	if err := json.Unmarshal(raw, &originals); err != nil {
		return nil, true, errClaudeRecoveryProtocol
	}
	calls := make([]claudeRecoveredCall, 0, len(arr))
	for i, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok || len(obj) != 2 {
			return nil, true, errClaudeRecoveryProtocol
		}
		name, ok := obj["name"].(string)
		if !ok || p.schemas[name] == nil || (p.choice != "" && p.choice != name) {
			return nil, true, errClaudeRecoveryProtocol
		}
		args, ok := obj["arguments"].(map[string]any)
		if !ok {
			return nil, true, errClaudeRecoveryProtocol
		}
		schemaObject, err := decodeClaudeRecoveryJSON(p.schemas[name])
		if err != nil {
			return nil, true, errClaudeRecoveryProtocol
		}
		compiler := jsonschema.NewCompiler()
		compiler.DefaultDraft(jsonschema.Draft2020)
		compiler.UseLoader(claudeRecoverySchemaLoader{})
		compiler.AssertFormat()
		const location = "https://claude-recovery.invalid/schema.json"
		if err = compiler.AddResource(location, schemaObject); err != nil {
			return nil, true, errClaudeRecoveryProtocol
		}
		schema, err := compiler.Compile(location)
		if err != nil {
			return nil, true, errClaudeRecoveryProtocol
		}
		if err = schema.Validate(args); err != nil {
			return nil, true, errClaudeRecoveryProtocol
		}
		// Preserve the original number spellings and string values. Only validated
		// parameters become an Anthropic input object; no shell/JSON repair occurs.
		calls = append(calls, claudeRecoveredCall{Name: name, Arguments: originals[i].Arguments})
	}
	return calls, true, nil
}

type claudeRecoveryFrame struct{ object map[string]any }
type claudeRecoveryBlock struct {
	kind   string
	text   strings.Builder
	closed bool
}
type claudeRecoveryEnvelope struct {
	frames     []claudeRecoveryFrame
	blocks     []*claudeRecoveryBlock
	start      bool
	stop       bool
	reason     string
	active     int
	usage      ClaudeUsage
	inputSeen  bool
	outputSeen bool
}

// Only a complete, sequential Anthropic message can be reconstructed. Any
// native/hosted tool, refusal, unknown event or noncanonical lifecycle exits
// recovery immediately and retains the original reader's semantics.
func (e *claudeRecoveryEnvelope) observe(name, payload string) bool {
	if len(e.frames) >= claudeRecoveryFrames {
		return false
	}
	var obj map[string]any
	if json.Unmarshal([]byte(payload), &obj) != nil {
		return false
	}
	kind, _ := obj["type"].(string)
	if kind == "" || (name != "" && name != "message" && name != kind) {
		return false
	}
	if kind == "ping" {
		return true
	}
	if e.stop {
		return false
	}
	usagePath := ""
	switch kind {
	case "message_start":
		usagePath = "message.usage"
	case "message_delta":
		usagePath = "usage"
	}
	if usagePath != "" {
		u := gjson.Get(payload, usagePath)
		for _, key := range []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"} {
			v := u.Get(key)
			if !v.Exists() {
				continue
			}
			if v.Type != gjson.Number || v.Float() < 0 || v.Float() != float64(v.Int()) || v.Float() > 1e12 {
				return false
			}
			if key == "input_tokens" {
				e.inputSeen = true
			}
			if key == "output_tokens" && kind == "message_delta" {
				e.outputSeen = true
			}
		}
	}
	parseSSEUsagePassthrough(payload, &e.usage)
	switch kind {
	case "message_start":
		if e.start {
			return false
		}
		msg, _ := obj["message"].(map[string]any)
		if msg == nil || msg["type"] != "message" || msg["role"] != "assistant" {
			return false
		}
		content, ok := msg["content"].([]any)
		if !ok || len(content) != 0 {
			return false
		}
		e.start = true
		e.active = -1
	case "content_block_start":
		idx, ok := sseEventIndex(obj)
		if !e.start || !ok || idx != len(e.blocks) || e.active != -1 || e.reason != "" {
			return false
		}
		b, _ := obj["content_block"].(map[string]any)
		typ, _ := b["type"].(string)
		if typ != "text" && typ != "thinking" && typ != "redacted_thinking" {
			return false
		}
		block := &claudeRecoveryBlock{kind: typ}
		if s, ok := b["text"].(string); ok {
			_, _ = block.text.WriteString(s)
		}
		e.blocks = append(e.blocks, block)
		e.active = idx
	case "content_block_delta":
		idx, ok := sseEventIndex(obj)
		if !ok || e.active < 0 || idx != e.active {
			return false
		}
		d, _ := obj["delta"].(map[string]any)
		typ, _ := d["type"].(string)
		if e.blocks[idx].kind == "text" {
			if typ != "text_delta" {
				return false
			}
			s, ok := d["text"].(string)
			if !ok {
				return false
			}
			_, _ = e.blocks[idx].text.WriteString(s)
		} else if typ != "thinking_delta" && typ != "signature_delta" {
			return false
		}
	case "content_block_stop":
		idx, ok := sseEventIndex(obj)
		if !ok || idx != e.active || idx < 0 {
			return false
		}
		e.blocks[idx].closed = true
		e.active = -1
	case "message_delta":
		if !e.start || e.active != -1 || e.reason != "" {
			return false
		}
		d, _ := obj["delta"].(map[string]any)
		reason, _ := d["stop_reason"].(string)
		if reason != "end_turn" && reason != "tool_use" {
			return false
		}
		e.reason = reason
	case "message_stop":
		if e.reason == "" || e.active != -1 {
			return false
		}
		e.stop = true
	default:
		return false
	}
	e.frames = append(e.frames, claudeRecoveryFrame{object: obj})
	return true
}

func writeClaudeRecoveryEvent(w io.Writer, event map[string]any) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	return err
}

func (e *claudeRecoveryEnvelope) recover(p *claudeRecoveryPolicy) ([]byte, bool, error) {
	if !e.start || !e.stop || e.reason == "" || !e.inputSeen || !e.outputSeen {
		return nil, false, nil
	}
	replacements := make(map[int][]claudeRecoveredCall)
	count := 0
	for index, b := range e.blocks {
		if !b.closed {
			return nil, false, nil
		}
		if b.kind != "text" {
			continue
		}
		calls, candidate, err := p.parse(b.text.String())
		if !candidate {
			continue
		}
		if err != nil {
			return nil, true, err
		}
		replacements[index] = calls
		count += len(calls)
	}
	if count == 0 {
		return nil, false, nil
	}
	if count > 32 || (!p.parallel && count > 1) {
		return nil, true, errClaudeRecoveryProtocol
	}
	mapping := make(map[int]int)
	next := 0
	for i := range e.blocks {
		mapping[i] = next
		if calls, ok := replacements[i]; ok {
			next += len(calls)
		} else {
			next++
		}
	}
	var out bytes.Buffer
	for _, frame := range e.frames {
		event := frame.object
		kind, _ := event["type"].(string)
		if index, ok := sseEventIndex(event); ok {
			if calls, replace := replacements[index]; replace {
				if kind != "content_block_start" {
					continue
				}
				for j, call := range calls {
					idx := mapping[index] + j
					start := map[string]any{"type": "content_block_start", "index": idx, "content_block": map[string]any{"type": "tool_use", "id": "toolu_" + strings.ReplaceAll(uuid.NewString(), "-", ""), "name": call.Name, "input": map[string]any{}}}
					delta := map[string]any{"type": "content_block_delta", "index": idx, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(call.Arguments)}}
					stop := map[string]any{"type": "content_block_stop", "index": idx}
					for _, item := range []map[string]any{start, delta, stop} {
						if err := writeClaudeRecoveryEvent(&out, item); err != nil {
							return nil, true, err
						}
					}
				}
				continue
			}
			event["index"] = mapping[index]
		}
		if kind == "message_delta" {
			delta, ok := event["delta"].(map[string]any)
			if !ok {
				return nil, true, errClaudeRecoveryProtocol
			}
			delta["stop_reason"] = "tool_use"
		}
		if err := writeClaudeRecoveryEvent(&out, event); err != nil {
			return nil, true, err
		}
	}
	if out.Len() > 2*claudeRecoveryLimit {
		return nil, true, errClaudeRecoveryProtocol
	}
	return out.Bytes(), true, nil
}

package service

import (
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	anthropicToolMarkupContextKey   = "anthropic_tool_markup_names"
	anthropicToolMarkupErrorType    = "tool_call_markup_as_text"
	anthropicToolMarkupErrorMessage = "Upstream returned tool calls as text. No tool calls were recovered from that text; retry the interrupted turn."
	toolMarkupPrefixLimit           = 1024
	toolMarkupFrameLimit            = 64 << 10
	toolMarkupFrameCountLimit       = 128
)

var errAnthropicToolCallMarkupAsText = errors.New("anthropic tool-call markup was returned as plain text")

// Capture only tool names from the actual outbound Claude request. Reset on
// every attempt so a different account/model cannot inherit this policy.
func setAnthropicToolMarkupScope(c *gin.Context, account *Account, model string, body []byte) {
	if c == nil {
		return
	}
	var names map[string]bool
	if account != nil && account.Platform == PlatformAnthropic && strings.Contains(strings.ToLower(model), "claude") {
		for _, tool := range gjson.GetBytes(body, "tools").Array() {
			if name := tool.Get("name").String(); name != "" && tool.Get("input_schema").IsObject() {
				if names == nil {
					names = make(map[string]bool)
				}
				names[name] = true
			}
		}
	}
	c.Set(anthropicToolMarkupContextKey, names)
}

type anthropicTextToolMarkupGuard struct {
	names     map[string]bool
	active    bool
	index     int
	prefix    string
	held      []string
	heldBytes int
	rejected  bool
}

func newAnthropicTextToolMarkupGuard(c *gin.Context) *anthropicTextToolMarkupGuard {
	if c == nil {
		return nil
	}
	value, _ := c.Get(anthropicToolMarkupContextKey)
	names, _ := value.(map[string]bool)
	if len(names) == 0 {
		return nil
	}
	return &anthropicTextToolMarkupGuard{names: names}
}

func (g *anthropicTextToolMarkupGuard) needsInspection(eventName string, _ []byte) bool {
	if g == nil {
		return false
	}
	if g.active || g.rejected {
		return true
	}
	return eventName == "content_block_start"
}

func (g *anthropicTextToolMarkupGuard) holding() bool {
	return g != nil && (g.active || g.rejected)
}

// Inspect only the first non-whitespace bytes of a text block. Prose, fenced
// examples, thinking and native tool arguments are never reinterpreted. The
// prefix must name a declared client tool and start its arguments object.
// Malformed/truncated arguments are not repaired or executed.
func toolMarkupPrefix(prefix string, names map[string]bool) (pending, matched bool) {
	text := strings.TrimLeft(prefix, " \t\r\n")
	const tag = "<tool_calls>"
	if len(text) < len(tag) {
		return strings.HasPrefix(tag, text), false
	}
	if !strings.HasPrefix(text, tag) {
		return false, false
	}
	decoder := json.NewDecoder(strings.NewReader(text[len(tag):]))
	for i, expected := range []any{json.Delim('['), json.Delim('{'), "name", nil, "arguments", json.Delim('{')} {
		value, err := decoder.Token()
		if err != nil {
			return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF), false
		}
		if i == 3 {
			name, ok := value.(string)
			if !ok || !names[name] {
				return false, false
			}
		} else if value != expected {
			return false, false
		}
	}
	return false, true
}

// Withhold only an undecided prefix. After recognizing a leaked tool call,
// suppress further content and reject the terminal event. This keeps the
// observed final usage without emitting success or launching another attempt.
func (g *anthropicTextToolMarkupGuard) filter(event map[string]any, frames []string) ([]string, error) {
	if g == nil {
		return frames, nil
	}
	kind, _ := event["type"].(string)
	if g.rejected {
		delta, _ := event["delta"].(map[string]any)
		reason, _ := delta["stop_reason"].(string)
		if kind == "message_stop" || (kind == "message_delta" && reason != "") {
			return nil, errAnthropicToolCallMarkupAsText
		}
		return nil, nil
	}
	index, hasIndex := sseEventIndex(event)
	var text string
	switch kind {
	case "content_block_start":
		// A new block cannot extend a previous block's prefix.
		previous := g.release()
		block, _ := event["content_block"].(map[string]any)
		if !hasIndex || block["type"] != "text" {
			return append(previous, frames...), nil
		}
		g.active, g.index = true, index
		text, _ = block["text"].(string)
		output := g.observe(text, frames)
		return append(previous, output...), nil
	case "content_block_delta":
		if !g.active || !hasIndex || index != g.index {
			return frames, nil
		}
		delta, _ := event["delta"].(map[string]any)
		if delta["type"] != "text_delta" {
			return append(g.release(), frames...), nil
		}
		text, _ = delta["text"].(string)
		return g.observe(text, frames), nil
	case "content_block_stop", "message_delta", "message_stop", "error":
		return append(g.release(), frames...), nil
	default:
		return frames, nil
	}
}

func (g *anthropicTextToolMarkupGuard) observe(text string, frames []string) []string {
	remaining := toolMarkupPrefixLimit - len(g.prefix)
	g.prefix += text[:min(len(text), remaining)]
	pending, matched := toolMarkupPrefix(g.prefix, g.names)
	if matched {
		g.release()
		g.rejected = true
		return nil
	}
	frameBytes := 0
	for _, frame := range frames {
		frameBytes += len(frame)
	}
	if !pending || len(g.prefix) >= toolMarkupPrefixLimit || len(g.held)+len(frames) > toolMarkupFrameCountLimit || frameBytes > toolMarkupFrameLimit-g.heldBytes {
		return append(g.release(), frames...)
	}
	g.held = append(g.held, frames...)
	g.heldBytes += frameBytes
	return nil
}

func (g *anthropicTextToolMarkupGuard) release() []string {
	frames := g.held
	g.active, g.prefix, g.held, g.heldBytes = false, "", nil, 0
	return frames
}

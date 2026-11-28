package service

import (
	"bytes"
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Filter before conversion: for example, a Messages server tool could otherwise
// become an ordinary function with the same name. Keep the input for failover.
func filterDeepSeekRequest(body []byte, account *Account) []byte {
	original := parseRawJSONView(body)
	body = filterDeepSeekRequestObject(body, account, true)
	if response := original.Get("response"); response.IsObject() {
		// HTTP omits empty declarations. A removed root catalog must still
		// override any shadowed catalog in the envelope.
		if original.Get("tools").Exists() && !gjson.GetBytes(body, "tools").Exists() {
			body, _ = sjson.DeleteBytes(body, "response.tools")
		}
		body = filterDeepSeekEnvelope(body, account, "response", true)
	}
	return body
}

func filterDeepSeekRequestObject(body []byte, account *Account, omitEmptyTools bool) []byte {
	deepseek := account != nil && account.Platform == PlatformDeepseek
	root := parseRawJSONView(body)
	root.ForEach(func(key, value gjson.Result) bool {
		field := key.String()
		switch strings.ToLower(field) {
		case "title", "safety_check":
			if !deepseek || !value.IsObject() {
				body, _ = sjson.DeleteBytes(body, field)
			}
		case "tools":
			if !deepseek {
				body = stripDeepSeekTools(body, field, value, omitEmptyTools)
			}
		case "messages":
			if !deepseek && value.IsArray() && mayContainDeepSeekTool(value.Raw) {
				body = stripDeepSeekSystemTools(body, field, value)
			}
		case "input":
			// Codex can declare tools inside input as well as at the top level.
			if !deepseek && value.IsArray() && mayContainDeepSeekTool(value.Raw) {
				value.ForEach(func(i, item gjson.Result) bool {
					if !item.IsObject() || !mayContainDeepSeekTool(item.Raw) {
						return true
					}
					var typ, tools gjson.Result
					var toolsKey string
					item.ForEach(func(k, v gjson.Result) bool {
						switch strings.ToLower(k.String()) {
						case "type":
							typ = v
						case "tools":
							toolsKey, tools = k.String(), v
						}
						return true
					})
					switch typ.String() {
					case "additional_tools", "tool_search_output":
						if toolsKey != "" {
							body = stripDeepSeekTools(body, field+"."+strconv.FormatInt(i.Int(), 10)+"."+toolsKey, tools, false)
						}
					}
					return true
				})
			}
		}
		return true
	})
	return body
}

func preservesDeepSeekWebToolHistory(account *Account) bool {
	if account == nil {
		return false
	}
	return account.Platform == PlatformDeepseek || isDeepseekOfficialHost(account.GetOpenAIBaseURL())
}

func stripDeepSeekSystemTools(body []byte, path string, messages gjson.Result) []byte {
	// Collect edits from the original array so removing a tools-only message
	// cannot shift the index of another system message.
	items := messages.Array()
	changed := false
	for i, msg := range items {
		if !mayContainDeepSeekTool(msg.Raw) {
			continue
		}
		var role, content, tools gjson.Result
		var toolsKey string
		msg.ForEach(func(k, v gjson.Result) bool {
			switch strings.ToLower(k.String()) {
			case "role":
				role = v
			case "content":
				content = v
			case "tools":
				toolsKey, tools = k.String(), v
			}
			return true
		})
		if role.String() != "system" || !tools.IsArray() || !mayContainDeepSeekTool(tools.Raw) {
			continue
		}
		raw := []byte(msg.Raw)
		filtered := stripDeepSeekTools(raw, toolsKey, tools, true)
		if bytes.Equal(raw, filtered) {
			continue
		}
		changed = true
		emptyContent := content.Type == gjson.Null || content.Raw == `""` || (content.IsArray() && !content.Get("0").Exists())
		if emptyContent && !gjson.GetBytes(filtered, toolsKey).Exists() {
			items[i].Raw = ""
		} else {
			items[i].Raw = string(filtered)
		}
	}
	if !changed {
		return body
	}
	kept := make([]json.RawMessage, 0, len(items))
	for _, msg := range items {
		if msg.Raw != "" {
			kept = append(kept, json.RawMessage(msg.Raw))
		}
	}
	body, _ = sjson.SetBytes(body, path, kept)
	return body
}

func mayContainDeepSeekTool(raw string) bool {
	return strings.Contains(raw, "deepseek_") || strings.Contains(raw, `\u`)
}

func stripDeepSeekTools(body []byte, path string, tools gjson.Result, omitEmpty bool) []byte {
	if !tools.IsArray() || !mayContainDeepSeekTool(tools.Raw) {
		return body
	}
	var kept []json.RawMessage
	changed := false
	tools.ForEach(func(_, tool gjson.Result) bool {
		typ := tool.Get("type").String()
		if typ == "" && tool.IsObject() && mayContainDeepSeekTool(tool.Raw) {
			// encoding/json also matches case-insensitive DTO field names.
			tool.ForEach(func(key, value gjson.Result) bool {
				if strings.EqualFold(key.String(), "type") {
					typ = value.String()
				}
				return true
			})
		}
		if apicompat.IsDeepSeekWebTool(typ) {
			changed = true
			return true
		}
		raw := json.RawMessage(tool.Raw)
		if typ == "namespace" && tool.IsObject() {
			filtered := []byte(raw)
			tool.ForEach(func(key, value gjson.Result) bool {
				switch strings.ToLower(key.String()) {
				case "tools", "children":
					filtered = stripDeepSeekTools(filtered, key.String(), value, false)
				}
				return true
			})
			if !bytes.Equal(filtered, raw) {
				changed = true
				hasChild := false
				parseRawJSONView(filtered).ForEach(func(key, value gjson.Result) bool {
					switch strings.ToLower(key.String()) {
					case "tools", "children":
						if value.IsArray() && value.Get("0").Exists() {
							hasChild = true
							return false
						}
					}
					return true
				})
				if !hasChild {
					return true
				}
				raw = filtered
			}
		}
		kept = append(kept, raw)
		return true
	})
	if !changed {
		return body
	}
	if len(kept) == 0 && omitEmpty {
		body, _ = sjson.DeleteBytes(body, path)
	} else if len(kept) == 0 {
		body, _ = sjson.SetRawBytes(body, path, []byte("[]"))
	} else {
		body, _ = sjson.SetBytes(body, path, kept)
	}
	return body
}

func filterDeepSeekFrameEnvelope(body []byte, account *Account, field string) []byte {
	return filterDeepSeekEnvelope(body, account, field, false)
}

func filterDeepSeekEnvelope(body []byte, account *Account, field string, omitEmptyTools bool) []byte {
	inner := gjson.GetBytes(body, field)
	if !inner.IsObject() {
		return body
	}
	raw := []byte(inner.Raw)
	filtered := filterDeepSeekRequestObject(raw, account, omitEmptyTools)
	if bytes.Equal(raw, filtered) {
		return body
	}
	body, _ = sjson.SetRawBytes(body, field, filtered)
	return body
}

// Visit the root first so a declaration, including null, takes precedence
// over the corresponding response.create default regardless of key order.
// The visitor tracks which fields it has seen and may stop either scan early.
func visitOpenAIResponseFields(root gjson.Result, visit func(gjson.Result, gjson.Result) bool) {
	var response gjson.Result
	more := true
	root.ForEach(func(key, value gjson.Result) bool {
		if key.Str == "response" && !response.Exists() {
			response = value
		}
		more = visit(key, value)
		return more
	})
	if more && response.IsObject() {
		response.ForEach(visit)
	}
}

// Wrapped response.create fields are defaults. An explicit root value, even
// null or an empty tools array, replaces the value in the envelope.
func promoteOpenAIWSResponseFields(frame []byte, fields ...string) []byte {
	root := parseRawJSONView(frame)
	response := root.Get("response")
	if !response.IsObject() {
		return frame
	}
	changed := false
	for _, field := range fields {
		value := response.Get(field)
		if !value.Exists() {
			continue
		}
		if !root.Get(field).Exists() {
			frame, _ = sjson.SetRawBytes(frame, field, []byte(value.Raw))
		}
		frame, _ = sjson.DeleteBytes(frame, "response."+field)
		changed = true
	}
	if changed && len(gjson.GetBytes(frame, "response").Map()) == 0 {
		frame, _ = sjson.DeleteBytes(frame, "response")
	}
	return frame
}

func filterOpenAIWSCreateExtensions(frame []byte) []byte {
	frame = filterDeepSeekFrameEnvelope(frame, nil, "response")
	return filterDeepSeekRequestObject(frame, nil, false)
}

// A create frame may omit type. Ordinary HTTP OAuth traffic is already
// filtered. Inspect declaration fields before encoding a historical input.
func mayNeedImplicitOAuthWSProjection(body map[string]any) bool {
	for key, value := range body {
		switch strings.ToLower(key) {
		case "response", "title", "safety_check", "messages":
			return true
		case "client_metadata":
			metadata, _ := value.(map[string]any)
			flag, _ := metadata[responsesLiteWSMetadataKey].(string)
			if isOpenAIResponsesLiteHeader(flag) {
				return true
			}
		case "tools", "input":
			items, _ := value.([]any)
			for _, raw := range items {
				item, _ := raw.(map[string]any)
				kind, _ := item["type"].(string)
				if strings.EqualFold(key, "tools") {
					if kind == "" || kind == "namespace" || apicompat.IsDeepSeekWebTool(kind) {
						return true
					}
				} else if kind == "additional_tools" || kind == "tool_search_output" || kind == "" && item["role"] == nil {
					return true
				}
			}
		}
	}
	return false
}

// Project the verified source independently of the HTTP bridge's final body.
func projectOpenAIWSHTTPBridgeTools(frame []byte) ([]byte, error) {
	frame = filterOpenAIWSCreateExtensions(frame)
	frame = promoteOpenAIWSResponseFields(frame, "tools", "parallel_tool_calls")
	if isOpenAIResponsesLiteWebSocketPayload(frame) {
		normalized, _, err := normalizeOpenAIResponsesLiteParallelToolCallsPayload(frame)
		return normalized, err
	}
	return removeOpenAIParallelToolCallsIfToolless(frame)
}

func removeOpenAIParallelToolCallsIfToolless(body []byte) ([]byte, error) {
	if !gjson.GetBytes(body, "parallel_tool_calls").Exists() || openAIRequestBodyHasTools(body) {
		return body, nil
	}
	return sjson.DeleteBytes(body, "parallel_tool_calls")
}

// OAuth recovery has already decoded the verified source. Reuse the wire
// filters, including namespace handling, before the OAuth digests are frozen.
func projectOpenAIOAuthWSResponseTools(body map[string]any) bool {
	raw, err := json.Marshal(body)
	if err != nil {
		return false
	}
	projected := filterOpenAIWSCreateExtensions(raw)
	projected = promoteOpenAIWSResponseFields(projected, "tools", "parallel_tool_calls")
	if isOpenAIResponsesLiteWebSocketPayload(projected) {
		// Invalid Lite controls are reported by the regular WS admission path.
		if lite, _, err := normalizeOpenAIResponsesLiteToolsPayload(projected); err == nil {
			projected = lite
		}
	}
	if bytes.Equal(projected, raw) {
		return false
	}
	var normalized map[string]any
	if err := decodeOpenAIJSONUseNumber(projected, &normalized); err != nil {
		return false
	}
	clear(body)
	maps.Copy(body, normalized)
	return true
}

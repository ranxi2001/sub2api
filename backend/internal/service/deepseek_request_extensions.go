package service

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// HTTP negotiates Responses Lite in a header. WS negotiates it per frame.
type openAIHTTPReplayLiteKey struct{}

// Filter before conversion: for example, a Messages server tool could otherwise
// become an ordinary function with the same name. Keep the input for failover.
func filterDeepSeekRequest(body []byte, account *Account) []byte {
	body = filterDeepSeekRequestObject(body, account, true)
	return filterDeepSeekEnvelope(body, account, "response", true)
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
	frame = filterDeepSeekRequestObject(frame, nil, false)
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

// Only a string prompt aliases input. A supplied native input wins.
func openAIResponsesInputWithLegacyPrompt(request map[string]any) (input any, hasLegacyPrompt bool) {
	input = request["input"]
	prompt, hasLegacyPrompt := request["prompt"].(string)
	if hasLegacyPrompt && input == nil {
		input = prompt
	}
	return input, hasLegacyPrompt
}

// The recovery snapshot uses the upstream spelling; the ordinary HTTP/WS
// builder needs the client spelling to record its per-turn reverse map.
// Only a projection which actually changed a name publishes a body. One
// ingress reader prepares each frame and consumes it before the next turn.
type openAIReplayBuilderBodyKey struct{}
type openAIReplayBuilderBody struct{ body []byte }

func (slot *openAIReplayBuilderBody) withContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, openAIReplayBuilderBodyKey{}, slot)
}

func (slot *openAIReplayBuilderBody) take(prepared []byte) []byte {
	if slot == nil || slot.body == nil {
		return prepared
	}
	body := slot.body
	slot.body = nil
	return body
}

// Visit only tool catalogs carried by additional_tools input items.
func openAIAdditionalToolsMatch(input gjson.Result, hasTool func(gjson.Result) bool) bool {
	if !input.IsArray() {
		return false
	}
	found := false
	input.ForEach(func(_, item gjson.Result) bool {
		if openAIJSONString(item.Get("type")) != "additional_tools" {
			return true
		}
		found = hasTool(item.Get("tools"))
		return !found
	})
	return found
}

// Native WS can pass both objects through. Inspect declarations independently,
// keeping the first occurrence of a field within each object.
func scanImageGenerationDeclarations(root gjson.Result, hasTool, selectsTool func(gjson.Result) bool) bool {
	var response gjson.Result
	scan := func(object gjson.Result) bool {
		var modelSeen, toolsSeen, inputSeen, choiceSeen, found bool
		object.ForEach(func(key, value gjson.Result) bool {
			switch key.Str {
			case "model":
				if !modelSeen {
					modelSeen = true
					found = isOpenAIImageGenerationModel(strings.TrimSpace(value.String()))
				}
			case "tools":
				if !toolsSeen {
					toolsSeen = true
					found = hasTool(value)
				}
			case "input":
				if !inputSeen {
					inputSeen = true
					found = openAIAdditionalToolsMatch(value, hasTool)
				}
			case "tool_choice":
				if !choiceSeen {
					choiceSeen = true
					found = selectsTool(value)
				}
			case "response":
				if !response.Exists() {
					response = value
				}
			}
			return !found
		})
		return found
	}
	return scan(root) || response.IsObject() && scan(response)
}

// Prefer root declarations, then the response envelope. Within each scope
// the first native declaration in tools precedes any additional_tools item.
func openAIResponsesImageTool(root, response gjson.Result) gjson.Result {
	var tool gjson.Result
	find := func(tools gjson.Result) bool {
		if tools.IsArray() {
			tools.ForEach(func(_, item gjson.Result) bool {
				if isOpenAIImageGenerationType(openAIJSONString(item.Get("type"))) {
					tool = item
					return false
				}
				return true
			})
		}
		return tool.Exists()
	}
	for _, object := range []gjson.Result{root, response} {
		if find(object.Get("tools")) || openAIAdditionalToolsMatch(object.Get("input"), find) {
			break
		}
	}
	return tool
}

func openAIResponsesToolCatalogsMatch(root, response map[string]any, match func(any) bool) bool {
	for _, object := range []map[string]any{root, response} {
		if match(object["tools"]) {
			return true
		}
		input, _ := object["input"].([]any)
		for _, value := range input {
			item, _ := value.(map[string]any)
			if strings.TrimSpace(firstNonEmptyString(item["type"])) == "additional_tools" && match(item["tools"]) {
				return true
			}
		}
	}
	return false
}

func openAIResponsesImageToolMap(root, response map[string]any) map[string]any {
	var imageTool map[string]any
	openAIResponsesToolCatalogsMatch(root, response, func(value any) bool {
		tools, _ := value.([]any)
		for _, raw := range tools {
			tool, _ := raw.(map[string]any)
			if isOpenAIImageGenerationType(firstNonEmptyString(tool["type"])) {
				imageTool = tool
				return true
			}
		}
		return false
	})
	return imageTool
}

func resolveOpenAIResponsesImageBillingModel(toolModel string, hasTool bool, rootModel, responseModel, fallbackModel string) string {
	if toolModel != "" {
		return toolModel
	}
	for _, model := range []string{rootModel, responseModel} {
		if isOpenAIImageBillingModelAlias(model) {
			return model
		}
	}
	if hasTool {
		return "gpt-image-2"
	}
	return firstNonEmpty(rootModel, responseModel, fallbackModel)
}

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Filter before conversion: for example, a Messages server tool could otherwise
// become an ordinary function with the same name. Keep the input for failover.
func filterDeepSeekRequest(body []byte, account *Account) []byte {
	body = filterDeepSeekRequestObject(body, account, true)
	return filterDeepSeekEnvelope(body, account, "response", true)
}

func filterDeepSeekRequestObject(body []byte, account *Account, omitEmptyTools bool) []byte {
	deepseek := account != nil && account.Platform == PlatformDeepseek
	body = filterDeepSeekCatalogs(body, deepseek, omitEmptyTools)
	parseRawJSONView(body).ForEach(func(key, value gjson.Result) bool {
		switch strings.ToLower(key.String()) {
		case "title", "safety_check":
			if !deepseek || !value.IsObject() {
				body, _ = sjson.DeleteBytes(body, key.String())
			}
		}
		return true
	})
	return body
}

func filterDeepSeekCatalogs(body []byte, deepseek, omitEmptyTools bool) []byte {
	if deepseek || !mayContainDeepSeekTool(openAIWSPayloadStringView(body)) {
		return body
	}
	root := parseRawJSONView(body)
	root.ForEach(func(key, value gjson.Result) bool {
		field := key.String()
		switch strings.ToLower(field) {
		case "tools":
			body, _ = stripDeepSeekTools(body, field, value, omitEmptyTools)
		case "messages":
			if value.IsArray() && mayContainDeepSeekTool(value.Raw) {
				body = stripDeepSeekSystemTools(body, field, value)
			}
		case "input":
			// Codex can declare tools inside input as well as at the top level.
			if value.IsArray() && mayContainDeepSeekTool(value.Raw) {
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
							body, _ = stripDeepSeekTools(body, field+"."+strconv.FormatInt(i.Int(), 10)+"."+toolsKey, tools, false)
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

func supportsDeepSeekFileIDs(account *Account) bool {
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
		filtered, _ := stripDeepSeekTools(raw, toolsKey, tools, true)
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

func stripDeepSeekTools(body []byte, path string, tools gjson.Result, omitEmpty bool) ([]byte, int) {
	if !tools.IsArray() || !mayContainDeepSeekTool(tools.Raw) {
		return body, int(tools.Get("#").Int())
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
			children := 0
			tool.ForEach(func(key, value gjson.Result) bool {
				switch strings.ToLower(key.String()) {
				case "tools", "children":
					var remaining int
					filtered, remaining = stripDeepSeekTools(filtered, key.String(), value, false)
					children += remaining
				}
				return true
			})
			if !bytes.Equal(filtered, raw) {
				changed = true
				if children == 0 {
					return true
				}
				raw = filtered
			}
		}
		kept = append(kept, raw)
		return true
	})
	if !changed {
		return body, len(kept)
	}
	if len(kept) == 0 && omitEmpty {
		body, _ = sjson.DeleteBytes(body, path)
	} else if len(kept) == 0 {
		body, _ = sjson.SetRawBytes(body, path, []byte("[]"))
	} else {
		body, _ = sjson.SetBytes(body, path, kept)
	}
	return body, len(kept)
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

type deepSeekFrozenCatalogKey struct{}

var (
	errDeepSeekChatWebTools  = errors.New("DeepSeek web tools and signed web history require native Chat Completions for this upstream")
	errDeepSeekLiteCatalog   = errors.New("legacy messages with a mixed DeepSeek tool catalog are unsupported in Responses Lite; use native Responses input")
	errDeepSeekFrozenCatalog = errors.New("protected recovery does not support rewriting a DeepSeek tool catalog; use the native protocol")
)

func hasDeepSeekCatalog(body []byte) bool {
	if !mayContainDeepSeekTool(openAIWSPayloadStringView(body)) {
		return false
	}
	if !bytes.Equal(body, filterDeepSeekCatalogs(body, false, false)) {
		return true
	}
	if inner := gjson.GetBytes(body, "response"); inner.IsObject() {
		raw := []byte(inner.Raw)
		return !bytes.Equal(raw, filterDeepSeekCatalogs(raw, false, false))
	}
	return false
}

// OpenAI web_search_call and Anthropic thinking signatures are ordinary history.
// Match DeepSeek's provider fields only on the corresponding server-tool items.
func deepSeekChatWebHistory(body []byte) bool {
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if item.Get("type").Str == "web_search_call" && (item.Get("kind").Exists() || item.Get("signature").Exists() || item.Get("page").Exists()) {
			return true
		}
	}
	for _, msg := range gjson.GetBytes(body, "messages").Array() {
		for _, block := range msg.Get("content").Array() {
			switch block.Get("type").Str {
			case "server_tool_use":
				if apicompat.IsDeepSeekWebTool(block.Get("name").Str) {
					return true
				}
			case "web_search_tool_result", "web_fetch_tool_result":
				if block.Get("kind").Exists() || block.Get("signature").Exists() {
					return true
				}
			}
		}
	}
	return false
}

func (s *OpenAIGatewayService) checkDeepSeekChatBridge(ctx context.Context, c *gin.Context, account *Account, body []byte, inbound, defaultModel string) error {
	if !supportsDeepSeekFileIDs(account) || !hasDeepSeekCatalog(body) && !deepSeekChatWebHistory(body) {
		return nil
	}
	if s.resolveUpstreamProtocolFor(ctx, account, inbound, upstreamRoutingModel(account, body, defaultModel)) == APIProtocolChatCompletions ||
		inbound == APIProtocolResponses && (shouldForwardDeepSeekResponsesLiteViaChatCompletions(account, body) || isOpenAINativeCompactionV2(c) && shouldForwardDeepSeekResponsesCompactViaChatCompletions(account, body)) {
		return errDeepSeekChatWebTools
	}
	return nil
}

type deepSeekCatalogKinds struct{ provider, other bool }

func deepSeekToolKinds(tools gjson.Result) deepSeekCatalogKinds {
	if !tools.IsArray() {
		return deepSeekCatalogKinds{}
	}
	total := int(tools.Get("#").Int())
	if !mayContainDeepSeekTool(tools.Raw) {
		return deepSeekCatalogKinds{other: total > 0}
	}
	filtered, remaining := stripDeepSeekTools(nil, "tools", tools, false)
	return deepSeekCatalogKinds{provider: filtered != nil, other: remaining > 0}
}

func checkDeepSeekCatalog(body []byte, inherited deepSeekCatalogKinds, lite, protected, frozen bool) error {
	if !lite && !protected {
		return nil
	}
	root := parseRawJSONView(body)
	tools := root.Get("tools")
	if !tools.Exists() {
		tools = root.Get("response.tools")
	}
	if tools.Exists() {
		inherited = deepSeekToolKinds(tools)
	}
	provider := inherited.provider || hasDeepSeekCatalog(body)
	if protected && (provider || frozen) {
		return errDeepSeekFrozenCatalog
	}
	if lite && provider && (inherited.other || root.Get("functions.0").Exists()) && root.Get("messages.0").Exists() && root.Get("input").Type == gjson.Null {
		return errDeepSeekLiteCatalog
	}
	return nil
}

func deepSeekWSCatalogError(body []byte, inherited deepSeekCatalogKinds, protected, frozen bool) error {
	if err := checkDeepSeekCatalog(body, inherited, isOpenAIResponsesLiteWebSocketPayload(body), protected, frozen); err != nil {
		return NewOpenAIWSClientCloseError(coderws.StatusPolicyViolation, err.Error(), err)
	}
	return nil
}

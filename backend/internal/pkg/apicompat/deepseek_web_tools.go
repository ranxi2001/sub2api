package apicompat

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func IsDeepSeekWebTool(typ string) bool {
	return typ == "deepseek_web_search" || typ == "deepseek_read_url"
}

// Keep the provider's complete declaration across protocols, including fields
// unknown to the gateway. Ordinary tools continue to use their protocol DTO.
func deepSeekToolDeclaration(raw []byte) (typ, name string, declaration json.RawMessage) {
	var header struct {
		Type string          `json:"type"`
		Name json.RawMessage `json:"name"`
	}
	if json.Unmarshal(raw, &header) == nil && IsDeepSeekWebTool(header.Type) {
		return header.Type, rawString(header.Name), bytes.Clone(raw)
	}
	return "", "", nil
}

func (t *ChatTool) UnmarshalJSON(raw []byte) error {
	if typ, name, decl := deepSeekToolDeclaration(raw); decl != nil {
		*t = ChatTool{Type: typ, Name: name, deepSeekDeclaration: decl}
		return nil
	}
	type wire ChatTool
	t.deepSeekDeclaration = nil
	return json.Unmarshal(raw, (*wire)(t))
}

func (t ChatTool) MarshalJSON() ([]byte, error) {
	if t.deepSeekDeclaration != nil {
		return t.deepSeekDeclaration, nil
	}
	type wire ChatTool
	return json.Marshal(wire(t))
}

func (t ResponsesTool) MarshalJSON() ([]byte, error) {
	if t.deepSeekDeclaration != nil {
		return t.deepSeekDeclaration, nil
	}
	type wire ResponsesTool
	return json.Marshal(wire(t))
}

func (t *AnthropicTool) UnmarshalJSON(raw []byte) error {
	if typ, name, decl := deepSeekToolDeclaration(raw); decl != nil {
		*t = AnthropicTool{Type: typ, Name: name, deepSeekDeclaration: decl}
		return nil
	}
	type wire AnthropicTool
	t.deepSeekDeclaration = nil
	return json.Unmarshal(raw, (*wire)(t))
}

func (t AnthropicTool) MarshalJSON() ([]byte, error) {
	if raw := t.deepSeekDeclaration; raw != nil {
		if t.Name != "" && gjson.GetBytes(raw, "name").String() == "" {
			return sjson.SetBytes(raw, "name", t.Name)
		}
		return raw, nil
	}
	type wire AnthropicTool
	return json.Marshal(wire(t))
}

//go:build unit

package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type issue1160PortabilityCase struct {
	name string
	body string
	want *[2]bool
}

// Keep this fixture independent of policy test files removed by historical
// RED preparation. Match their JSON policy setup, including older Configs.
func issue1160ClientSourceLegacyPolicy(t *testing.T, cfg *config.Config, enabled bool) {
	t.Helper()
	raw, err := json.Marshal(map[string]bool{"OpenAILegacyCompatibilityMode": enabled})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &cfg.Gateway))
}

func issue1160PortabilityCases() []issue1160PortabilityCase {
	both := &[2]bool{true, true}
	neither := &[2]bool{false, false}
	legacy := &[2]bool{false, true}
	strict := &[2]bool{true, false}
	return []issue1160PortabilityCase{
		{"string", `{"model":"fixture","input":"fixture task"}`, both},
		{"messages", `{"input":[{"role":"user","content":[{"type":"input_text","text":"fixture"}]}]}`, both},
		{"empty_array", `{"input":[]}`, both},
		{"assistant", `{"input":[{"role":"assistant","content":"fixture"}]}`, legacy},
		{"completed_tools", `{"input":[{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"fixture"}]}`, legacy},
		{"opaque_history", `{"input":[{"type":"reasoning","encrypted_content":"fixture-opaque"}]}`, legacy},
		{"compaction", `{"input":[{"type":"compaction","encrypted_content":"fixture-opaque"}]}`, legacy},
		{"strict_only_resource", `{"input":"fixture","metadata":{"environment":"fixture"}}`, strict},
		{"missing_input", `{}`, neither},
		{"null_input", `{"input":null}`, neither},
		{"object_input", `{"input":{"role":"user","content":"fixture"}}`, neither},
		{"previous_response", `{"input":"fixture","previous_response_id":"resp_fixture"}`, neither},
		{"conversation", `{"input":"fixture","conversation":{"id":"fixture"}}`, neither},
		{"conversation_id", `{"input":"fixture","conversation_id":"fixture"}`, neither},
		{"empty_pointers", `{"input":"fixture","previous_response_id":null,"conversation":"","conversation_id":null}`, both},
		{"owned_resource", `{"input":"fixture","metadata":{"file_id":"file_fixture"}}`, neither},
		{"function_tools", `{"input":"fixture","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}],"tool_choice":{"type":"function","name":"lookup"}}`, both},
		{"provider_tools", `{"input":"fixture","tools":[{"type":"file_search"}]}`, neither},
		{"bad_choice", `{"input":"fixture","tool_choice":42}`, neither},
		{"unpaired_tool", `{"input":[{"type":"function_call_output","call_id":"c1","output":"fixture"}]}`, neither},
		{"unknown_field", `{"input":"fixture","unknown":true}`, neither},
		{"unknown_item", `{"input":[{"type":"agent_message","encrypted_content":"fixture"}]}`, neither},
		{"escaped_key", `{"in\u0070ut":"fixture"}`, nil},
		{"escaped_resource", `{"input":"fixture","metadata":{"file\u005fid":"fixture"}}`, neither},
		{"duplicate", `{"input":"fixture","input":[]}`, neither},
		{"escaped_duplicate", `{"input":"fixture","in\u0070ut":[]}`, neither},
		{"nested_duplicate", `{"input":"fixture","metadata":{"a":1,"\u0061":2}}`, neither},
		{"truncated", `{"input":[{"role":"user","content":"fixture"}`, neither},
		{"trailing_json", `{"input":"fixture"} {}`, neither},
		{"scalar_root", `"fixture"`, neither},
		{"invalid_utf8", "{\"input\":\"fixture\xff\"}", nil},
		{"depth_limit", `{"input":"fixture","metadata":` + strings.Repeat(`{"a":`, 130) + `0` + strings.Repeat(`}`, 130) + `}`, neither},
	}
}

func issue1160CheckPortability(t *testing.T, body []byte) {
	t.Helper()
	original := append([]byte(nil), body...)
	handshake, full := openAIWSClientSourcePortability(body)
	require.Equal(t, issue1160HandshakeBaseline(body), handshake, "strict admission matches frozen baseline")
	require.Equal(t, issue1160FullHistoryBaseline(body), full, "legacy admission matches frozen baseline")
	require.Equal(t, handshake, openAIWSHandshakePayloadPortable(body))
	require.Equal(t, full, openAIWSFullHistoryPayloadPortable(body))
	require.True(t, bytes.Equal(original, body), "analysis must not rewrite client history")
}

func TestIssue1160ClientSourcePortabilityParity(t *testing.T) {
	for _, tc := range issue1160PortabilityCases() {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			issue1160CheckPortability(t, body)
			if tc.want != nil {
				handshake, full := openAIWSClientSourcePortability(body)
				require.Equal(t, tc.want[0], handshake)
				require.Equal(t, tc.want[1], full)
			}
		})
	}
}

func TestIssue1160ClientSourceTruncationParity(t *testing.T) {
	body := []byte(`{"model":"fixture","input":[{"role":"user","content":"escaped \\"},{"type":"function_call","call_id":"c1","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"fixture"}]}`)
	for end := 0; end <= len(body); end++ {
		issue1160CheckPortability(t, body[:end])
	}
}

func TestIssue1160ClientSourceRechecksRewrittenBody(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	body := []byte(`{"input":[{"role":"user","content":"fixture"}]}`)
	PreserveOpenAIWSHandshakeClientSource(c, body)
	original := c.Request.Context()
	require.Equal(t, true, original.Value(openAIWSHandshakeClientSourceKey{}))
	require.Equal(t, true, original.Value(openAIWSFullHistoryClientSourceKey{}))

	// Same allocation and length: pointer/size based reuse would be stale.
	copy(body[bytes.Index(body, []byte("user")):], "xxxx")
	issue1160CheckPortability(t, body)
	PreserveOpenAIWSHandshakeClientSource(c, body)
	require.Equal(t, false, c.Request.Context().Value(openAIWSHandshakeClientSourceKey{}))
	require.Equal(t, false, c.Request.Context().Value(openAIWSFullHistoryClientSourceKey{}))
	require.Equal(t, true, original.Value(openAIWSHandshakeClientSourceKey{}), "original decision is immutable")
	require.Equal(t, true, original.Value(openAIWSFullHistoryClientSourceKey{}))

	// Replacement history retains the independently evaluated policy results.
	body = []byte(`{"input":[{"role":"assistant","content":"fixture"}]}`)
	PreserveOpenAIWSHandshakeClientSource(c, body)
	require.Equal(t, false, c.Request.Context().Value(openAIWSHandshakeClientSourceKey{}))
	require.Equal(t, true, c.Request.Context().Value(openAIWSFullHistoryClientSourceKey{}))
	for _, legacy := range []bool{false, true} {
		for _, optOut := range []bool{false, true} {
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			issue1160ClientSourceLegacyPolicy(t, svc.cfg, legacy)
			svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = optOut
			require.Equal(t, legacy, svc.openAIWSAccountReplayPayloadPortable(body))
			// Outgoing rewrites always go through the byte predicate again.
			require.False(t, svc.openAIWSAccountReplayPayloadPortable([]byte(`{"input":"fixture","previous_response_id":"resp_fixture"}`)))
		}
	}
	PreserveOpenAIWSHandshakeClientSource(nil, body)
	PreserveOpenAIWSHandshakeClientSource(&gin.Context{}, body)
}

func FuzzIssue1160ClientSourcePortability(f *testing.F) {
	for _, tc := range issue1160PortabilityCases() {
		f.Add([]byte(tc.body))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		issue1160CheckPortability(t, body)
	})
}

var issue1160PortabilitySink [2]bool

func BenchmarkIssue1160ClientSourcePortability(b *testing.B) {
	// Same-process synthetic admission checks only, not handler/WS/production CPU.
	for _, mib := range []int{10, 30, 70} {
		for _, scenario := range []string{"long_text", "many_messages", "opaque_history"} {
			var input string
			switch scenario {
			case "long_text":
				input = `"` + strings.Repeat("x", mib<<20) + `"`
			case "many_messages":
				item := `{"role":"user","content":"` + strings.Repeat("x", 1024) + `"}`
				input = `[` + strings.Repeat(item+",", (mib<<20)/(len(item)+1)) + item + `]`
			case "opaque_history":
				input = `[{"type":"reasoning","encrypted_content":"` + strings.Repeat("x", mib<<20) + `"}]`
			}
			body := []byte(`{"model":"fixture","input":` + input + `}`)
			for _, arm := range []string{"baseline", "current"} {
				b.Run(fmt.Sprintf("%s/%dMiB/%s", scenario, mib, arm), func(b *testing.B) {
					b.ReportAllocs()
					b.SetBytes(int64(len(body)))
					for b.Loop() {
						if arm == "baseline" {
							issue1160PortabilitySink = [2]bool{issue1160HandshakeBaseline(body), issue1160FullHistoryBaseline(body)}
						} else {
							handshake, full := openAIWSClientSourcePortability(body)
							issue1160PortabilitySink = [2]bool{handshake, full}
						}
					}
				})
			}
		}
	}
}

// Frozen 239c40186d43cd78f35a33345327a9f71bc345ad predicate; renamed only. No candidate overlay.
func issue1160HandshakeBaseline(raw []byte) bool {
	if !openAIEncryptedJSONUnambiguous(raw) {
		return false
	}
	root := gjson.ParseBytes(raw)
	if !root.IsObject() || openAIWSHandshakeHasOpaqueResource(root, 0) {
		return false
	}
	for _, key := range []string{"previous_response_id", "conversation", "conversation_id"} {
		if v := root.Get(key); v.Exists() && v.Type != gjson.Null && v.String() != "" {
			return false
		}
	}
	input := root.Get("input")
	if input.Type != gjson.String && !input.IsArray() {
		return false
	}
	if !openAIWSReplayToolsPortable(root.Get("tools")) {
		return false
	}
	choice := root.Get("tool_choice")
	if choice.Exists() && choice.Type != gjson.Null && choice.Type != gjson.String &&
		(!choice.IsObject() || choice.Get("type").String() != "function" || choice.Get("name").Type != gjson.String) {
		return false
	}
	var items []gjson.Result
	if input.IsArray() {
		items = input.Array()
	}
	for _, item := range items {
		if !item.IsObject() || (item.Get("type").String() != "" && item.Get("type").String() != "message") {
			return false
		}
		switch item.Get("role").String() {
		case "user", "system", "developer":
		default:
			return false
		}
		content := item.Get("content")
		if content.Type != gjson.String && !content.IsArray() {
			return false
		}
		known := true
		item.ForEach(func(key, _ gjson.Result) bool {
			known = key.String() == "type" || key.String() == "role" || key.String() == "content"
			return known
		})
		if !known {
			return false
		}
		if content.Type == gjson.String {
			continue
		}
		for _, part := range content.Array() {
			if !part.IsObject() || part.Get("text").Type != gjson.String || (part.Get("type").String() != "text" && part.Get("type").String() != "input_text") {
				return false
			}
			part.ForEach(func(key, _ gjson.Result) bool {
				known = key.String() == "type" || key.String() == "text"
				return known
			})
			if !known {
				return false
			}
		}
	}
	allowed := map[string]bool{"type": true, "model": true, "input": true, "instructions": true,
		"stream": true, "store": true, "tools": true, "tool_choice": true, "parallel_tool_calls": true,
		"max_output_tokens": true, "temperature": true, "top_p": true, "reasoning": true,
		"text": true, "include": true, "truncation": true, "metadata": true,
		"prompt_cache_key": true, "prompt_cache_retention": true, "service_tier": true,
		"client_metadata": true, "safety_identifier": true}
	portable := true
	root.ForEach(func(key, value gjson.Result) bool {
		portable = allowed[key.String()] || ((key.String() == "previous_response_id" || key.String() == "conversation" || key.String() == "conversation_id") && (value.Type == gjson.Null || value.String() == ""))
		return portable
	})
	return portable
}

// Frozen 239c40186d43cd78f35a33345327a9f71bc345ad predicate; renamed only. No candidate overlay.
func issue1160FullHistoryBaseline(raw []byte) bool {
	if !openAIEncryptedJSONUnambiguous(raw) {
		return false
	}
	root := gjson.ParseBytes(raw)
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

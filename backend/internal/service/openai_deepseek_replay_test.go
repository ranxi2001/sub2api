package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDeepSeekCompactionReplay(t *testing.T) {
	const native = `{"id":"resp_1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":2,"output_tokens":1}}`
	const chat = `{"id":"chatcmpl_1","choices":[{"index":0,"message":{"role":"assistant","content":"next checkpoint"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`
	const saved = `{"type":"compaction","id":"cmp_123","encrypted_content":"<summary>checkpoint-17</summary>"}`
	const opaque = `{"type":"compaction","encrypted_content":"opaque_secret"}`
	generated, err := json.Marshal(buildDeepSeekCompactResponse(&apicompat.ResponsesResponse{}, "checkpoint-17").Output[0])
	require.NoError(t, err)
	for _, tc := range []struct {
		name, item                                   string
		viaChat, compact, invalid, other, directChat bool
	}{
		{name: "codex_saved", item: saved},
		{name: "explicit_summary", item: string(generated)},
		{name: "prefer_summary", item: `{"type":"compaction_summary","summary":[{"type":"summary_text","text":"checkpoint-17"}],"encrypted_content":"opaque_secret"}`},
		{name: "mapped_chat", item: saved, viaChat: true},
		{name: "deepseek_chat", item: saved, viaChat: true, directChat: true},
		{name: "second_compaction", item: saved, compact: true},
		{name: "opaque", item: opaque, invalid: true},
		{name: "empty_summary", item: `{"type":"compaction","encrypted_content":"<summary> </summary>"}`, invalid: true},
		{name: "unrelated_model", item: opaque, other: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{
				ID: 123, Type: AccountTypeAPIKey, Platform: PlatformDeepseek,
				Credentials: map[string]any{"api_protocol": APIProtocolResponses, "api_key": "test", "base_url": "https://relay.example"},
			}
			model := "deepseek-flash"
			if tc.directChat {
				account.Credentials["api_protocol"] = APIProtocolChatCompletions
			} else if tc.viaChat || tc.other {
				account = aggregatorMappedAccount()
				model = "gpt-5.6-sol"
				if tc.other {
					model = "gpt-5.4"
					account.Extra = map[string]any{"openai_responses_mode": "force_responses"}
				}
			}
			tail := `{"type":"message","role":"user","content":"continue"}`
			if tc.compact {
				tail += `,{"type":"compaction_trigger"}`
			}
			body := []byte(`{"model":"` + model + `","input":[{"type":"message","role":"user","content":"start"},` + tc.item + `,` + tail + `],"stream":` + strconv.FormatBool(tc.compact) + `}`)
			original := bytes.Clone(body)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
			if tc.compact {
				MarkOpenAINativeCompactionV2(c)
			}
			response := native
			if tc.viaChat || tc.compact {
				response = chat
			}
			up := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(response)),
			}}
			_, err := openAIClientToolsTestService(up).Forward(context.Background(), c, account, body)
			require.Equal(t, original, body)
			if tc.invalid {
				require.ErrorIs(t, err, errInvalidGatewayRequest)
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Contains(t, rec.Body.String(), "input[1]")
				require.Contains(t, rec.Body.String(), "compaction")
				require.NotContains(t, rec.Body.String(), "opaque_secret")
				require.Nil(t, up.lastReq)
				return
			}
			require.NoError(t, err)
			if tc.other {
				require.JSONEq(t, opaque, gjson.GetBytes(up.lastBody, "input.1").Raw)
				return
			}
			path := "input"
			if tc.viaChat || tc.compact {
				path = "messages"
				require.True(t, strings.HasSuffix(up.lastReq.URL.Path, "/chat/completions"))
			}
			items := gjson.GetBytes(up.lastBody, path)
			require.Equal(t, 1, strings.Count(items.Raw, "checkpoint-17"))
			require.NotContains(t, items.Raw, "opaque_secret")
			require.NotContains(t, items.Raw, `"type":"compaction"`)
			require.Contains(t, items.Get("1.content").String(), "checkpoint-17")
			require.Equal(t, "assistant", items.Get("1.role").Str)
			require.Contains(t, items.Get("2.content").String(), "continue")
			if tc.compact {
				require.Contains(t, items.Get("3.content").String(), "summary of the conversation")
				require.Contains(t, rec.Body.String(), `"type":"compaction"`)
				var stored string
				for line := range strings.SplitSeq(rec.Body.String(), "\n") {
					event := gjson.Parse(strings.TrimPrefix(line, "data: "))
					if event.Get("type").Str == "response.output_item.done" {
						stored = event.Get("item.encrypted_content").Str
					}
				}
				require.Equal(t, "<summary>next checkpoint</summary>", stored)
			}
		})
	}
}

func TestDeepSeekCompactionReplayPreservesToolPairs(t *testing.T) {
	// Codex can drop the explicit summary. Use only the saved payload from the bridge.
	item := buildDeepSeekCompactResponse(&apicompat.ResponsesResponse{}, "<summary>first checkpoint</summary>").Output[0]
	saved, err := json.Marshal(map[string]string{"type": item.Type, "encrypted_content": item.EncryptedContent})
	require.NoError(t, err)
	const tools = `{"type":"function_call","call_id":"a","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"a","output":"result"}`
	body := []byte(`{"input":[` + string(saved) + `,` + tools + `,{"type":"compaction","encrypted_content":"<summary>second checkpoint</summary>"},{"type":"compaction_trigger"}],"n":9007199254740993}`)
	out, err := replayDeepSeekCompaction(body)
	require.NoError(t, err)
	require.Contains(t, string(out), tools)
	require.Contains(t, string(out), "9007199254740993")
	require.Contains(t, gjson.GetBytes(out, "input.0.content").Str, "first checkpoint")
	require.Contains(t, gjson.GetBytes(out, "input.3.content").Str, "second checkpoint")
	require.Equal(t, "compaction_trigger", gjson.GetBytes(out, "input.4.type").Str)
	again, err := replayDeepSeekCompaction(out)
	require.NoError(t, err)
	require.Equal(t, out, again)
}

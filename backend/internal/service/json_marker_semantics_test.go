package service

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Escape one ASCII character in each selected JSON string, including keys.
// Keep fixtures independent of production fast-path helpers for historical RED.
func r3EscapedJSON(t *testing.T, raw string, tokens ...string) string {
	t.Helper()
	for _, token := range tokens {
		quoted := `"` + token + `"`
		require.Contains(t, raw, quoted)
		raw = strings.ReplaceAll(raw, quoted, fmt.Sprintf(`"\u%04x%s"`, token[0], token[1:]))
	}
	return raw
}

func r3JSONEncodings(t *testing.T, raw string, tokens ...string) map[string]string {
	t.Helper()
	escaped := r3EscapedJSON(t, raw, tokens...)
	require.JSONEq(t, raw, escaped, "fixtures must differ only in JSON encoding")
	return map[string]string{"ordinary": raw, "escaped": escaped}
}

func TestR3AnthropicUsageJSONEncoding(t *testing.T) {
	start := `{"type":"message_start","message":{"usage":{"input_tokens":11,"output_tokens":1,"cache_read_input_tokens":3}}}`
	delta := `{"type":"message_delta","usage":{"output_tokens":7}}`
	for name, input := range r3JSONEncodings(t, start, "usage", "message_start") {
		t.Run(name, func(t *testing.T) {
			usage := &ClaudeUsage{}
			parseSSEUsagePassthrough(input, usage)
			payload := delta
			if name == "escaped" {
				payload = r3EscapedJSON(t, delta, "usage", "message_delta")
			}
			parseSSEUsagePassthrough(payload, usage)
			require.Equal(t, 11, usage.InputTokens)
			require.Equal(t, 7, usage.OutputTokens)
			require.Equal(t, 3, usage.CacheReadInputTokens)
		})
	}
}

func TestR3ImageOutputJSONEncoding(t *testing.T) {
	for _, field := range []string{"result", "b64_json", "url"} {
		raw := fmt.Sprintf(`{"type":"response.output_item.done","item":{"id":"img_1","type":"image_generation_call","status":"completed","%s":"图像\\payload","size":"1024x1024"}}`, field)
		for name, payload := range r3JSONEncodings(t, raw, field, "image_generation_call", "response.output_item.done") {
			t.Run(field+"/"+name, func(t *testing.T) {
				counter := newOpenAIImageOutputCounter()
				counter.AddSSEData([]byte(payload))
				counter.AddSSEData([]byte(payload))
				require.Equal(t, 1, counter.Count(), "duplicate done items must count once")
				require.Equal(t, []string{"1024x1024"}, counter.Sizes())
				require.True(t, IsCompletedOpenAIImageEvent([]byte(payload)))
			})
		}
	}
}

func TestR3GeminiImageJSONEncoding(t *testing.T) {
	for _, field := range []string{"inlineData", "inline_data", "fileData", "file_data"} {
		dataField := "data"
		if strings.HasPrefix(field, "file") {
			dataField = "fileUri"
		}
		part := fmt.Sprintf(`{"%s":{"mimeType":"image/png","%s":"图片\\payload"}}`, field, dataField)
		raw := `{"candidates":[{"content":{"parts":[` + part + `,{"text":"文本"}]}}]}`
		for name, payload := range r3JSONEncodings(t, raw, field) {
			t.Run(field+"/"+name, func(t *testing.T) {
				require.Equal(t, 1, countGeminiImageOutputs([]byte(payload)))
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				beginGeminiImageOutputObservation(c)
				observeGeminiImageOutputs(c, []byte(payload))
				observeGeminiImageOutputs(c, []byte(payload))
				require.Equal(t, 1, observedGeminiImageOutputs(c), "cumulative chunks must not add duplicates")
				larger := `{"candidates":[{"content":{"parts":[` + part + `,` + part + `]}}]}`
				if name == "escaped" {
					larger = r3EscapedJSON(t, larger, field)
				}
				observeGeminiImageOutputs(c, []byte(larger))
				observeGeminiImageOutputs(c, []byte(payload))
				require.Equal(t, 2, observedGeminiImageOutputs(c), "keep the maximum payload count")
			})
		}
	}
}

func TestR3GrokSearchJSONEncodingAndCase(t *testing.T) {
	for _, typ := range []string{"web_search_call", "web_search_cAlL", "X_sEaRcH_cAlL", "tool_SeArCh_cAlL", "FuNcTiOn_cAlL", "CuStOm_ToOl_cAlL"} {
		item := fmt.Sprintf(`{"id":"search_1","call_id":"xs_1","type":%q,"name":"WeB_sEaRcH"}`, typ)
		raw := `{"type":"response.output_item.done","item":` + item + `}`
		for name, payload := range r3JSONEncodings(t, raw, typ, "response.output_item.done") {
			t.Run(typ+"/"+name, func(t *testing.T) {
				require.Equal(t, 1, countGrokNativeSearchCallsInSSEData([]byte(payload)))
				seen := make(map[string]struct{})
				require.Equal(t, 1, countGrokNativeSearchCallsInSSEDataDedup([]byte(payload), seen))
				terminal := `{"type":"response.completed","response":{"output":[` + item + `]}}`
				if name == "escaped" {
					terminal = r3EscapedJSON(t, terminal, typ, "response.completed")
				}
				require.Zero(t, countGrokNativeSearchCallsInSSEDataDedup([]byte(terminal), seen), "done and terminal share call identity")
			})
		}
	}
	for _, typ := range []string{"response.completed", "response.done", "response.incomplete"} {
		for _, count := range []int{0, 4} {
			raw := fmt.Sprintf(`{"type":%q,"response":{"usage":{"server_side_tool_usage_details":{"x_search_calls":%d}}}}`, typ, count)
			for name, payload := range r3JSONEncodings(t, raw, "server_side_tool_usage_details", "usage", typ) {
				t.Run(fmt.Sprintf("usage/%s/%d/%s", typ, count, name), func(t *testing.T) {
					require.Equal(t, count, grokSearchCountWithTerminalUsage(9, []byte(payload)), "terminal usage overrides accumulated calls, including zero")
				})
			}
		}
	}
}

func TestR3OpenAIModelAndUsageJSONEncoding(t *testing.T) {
	raw := `{"type":"response.completed","response":{"model":"模型-5","status":"completed","service_tier":"priority","usage":{"input_tokens":11,"output_tokens":7,"input_tokens_details":{"cached_tokens":3}}}}`
	for name, payload := range r3JSONEncodings(t, raw, "model", "usage", "response.completed") {
		t.Run(name, func(t *testing.T) {
			observer := &upstreamResponseModelObserver{}
			observer.ObserveOpenAI([]byte(payload), "response.completed")
			require.Equal(t, "模型-5", observer.Model())
			require.Equal(t, "priority", observer.ServiceTier())
			require.False(t, observer.Conflict())
			usage := &OpenAIUsage{}
			(&OpenAIGatewayService{}).parseSSEUsageBytes([]byte(payload), usage)
			require.Equal(t, 11, usage.InputTokens)
			require.Equal(t, 7, usage.OutputTokens)
			require.Equal(t, 3, usage.CacheReadInputTokens)
		})
	}
}

func TestR3AnthropicInspectionRecognizesEscapedFields(t *testing.T) {
	for _, tc := range []struct {
		payload string
		replace bool
		token   string
	}{
		{`{"type":"content_block_delta","usage":{"output_tokens":7}}`, false, "usage"},
		{`{"type":"content_block_delta","message":{"model":"fixture"}}`, true, "message"},
	} {
		for name, payload := range r3JSONEncodings(t, tc.payload, tc.token) {
			t.Run(tc.token+"/"+name, func(t *testing.T) {
				require.True(t, sseEventNeedsJSONParse("content_block_delta", []byte(payload), false, tc.replace))
			})
		}
	}
	require.False(t, sseEventNeedsJSONParse("content_block_delta", []byte(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"你好"}}`), false, false))
}

func TestR3LiteralBackslashAndNonASCIIControls(t *testing.T) {
	for _, payload := range []string{
		`{"type":"response.output_text.delta","delta":"你好"}`,
		`{"type":"response.output_text.delta","delta":"\\u0075sage \\u006dodel \\u0072esult"}`,
		`{"type":"response.output_item.done","item":{"type":"web_search\\u005fcall","name":"web\\u005fsearch"}}`,
	} {
		counter := newOpenAIImageOutputCounter()
		counter.AddSSEData([]byte(payload))
		require.Zero(t, counter.Count())
		require.Zero(t, countGeminiImageOutputs([]byte(payload)))
		require.Zero(t, countGrokNativeSearchCallsInSSEData([]byte(payload)))
		require.Equal(t, 9, grokSearchCountWithTerminalUsage(9, []byte(payload)))
		observer := &upstreamResponseModelObserver{}
		observer.ObserveOpenAI([]byte(payload), "")
		require.Empty(t, observer.Model())
		usage := &ClaudeUsage{InputTokens: 11, OutputTokens: 7}
		parseSSEUsagePassthrough(payload, usage)
		require.Equal(t, 11, usage.InputTokens)
		require.Equal(t, 7, usage.OutputTokens)
	}
}

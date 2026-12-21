//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestR3OpaqueDoneItemRebuildsEmptyTerminalThroughStream(t *testing.T) {
	item := `{"id":"opaque_1","type":"compaction","encrypted_content":"opaque\\payload","vendor":{"text":"保留","sequence":9007199254740993}}`
	done := `{"type":"response.output_item.done","output_index":0,"item":` + item + `}`
	terminal := `{"type":"response.completed","response":{"id":"resp_r3","status":"completed","model":"gpt-5","output":[],"usage":{"input_tokens":11,"output_tokens":7}}}`
	for _, mode := range []string{"ordinary", "escaped done", "escaped terminal", "escaped both"} {
		t.Run(mode, func(t *testing.T) {
			d, end := done, terminal
			if mode == "escaped done" || mode == "escaped both" {
				d = r3EscapedJSON(t, d, "response.output_item.done", "compaction")
			}
			if mode == "escaped terminal" || mode == "escaped both" {
				end = r3EscapedJSON(t, end, "response.completed", "model", "usage")
			}
			require.JSONEq(t, done, d)
			require.JSONEq(t, terminal, end)
			wire := "event: response.output_item.done\ndata: " + d + "\n\nevent: response.completed\ndata: " + end + "\n\ndata: [DONE]\n\n"
			recorder := newOpenAIResponseFlushRecorder()
			result, err := runOpenAIResponseFlushTest(recorder, io.NopCloser(strings.NewReader(wire)), config.GatewayConfig{})
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, 11, result.usage.InputTokens)
			require.Equal(t, 7, result.usage.OutputTokens)
			body, _ := recorder.snapshot()
			var completed []byte
			forEachOpenAISSEFrame(body, func(eventType string, payload []byte) {
				if eventType == "response.completed" {
					completed = append([]byte(nil), payload...)
				}
			})
			require.NotEmpty(t, completed, "the actual stream must deliver a terminal event")
			output := gjson.GetBytes(completed, "response.output")
			require.Len(t, output.Array(), 1, "opaque done item must survive the empty terminal output")
			require.JSONEq(t, item, output.Array()[0].Raw)
			require.Equal(t, "9007199254740993", output.Array()[0].Get("vendor.sequence").Raw)
			require.Equal(t, `opaque\payload`, output.Array()[0].Get("encrypted_content").String())
		})
	}
}

func TestR3TerminalAndImageNormalizationJSONEncoding(t *testing.T) {
	done := `{"type":"response.output_item.done","output_index":0,"item":{"id":"opaque_1","type":"compaction","encrypted_content":"保留"}}`
	for _, typ := range []string{"response.completed", "response.done", "response.incomplete", "response.cancelled", "response.canceled"} {
		raw := `{"type":"` + typ + `","response":{"output":[]}}`
		for name, payload := range r3JSONEncodings(t, raw, typ) {
			t.Run(typ+"/"+name, func(t *testing.T) {
				items := newResponsesStreamOutputItems()
				items.Observe([]byte(done))
				updated, changed := normalizeResponsesStreamingTerminalOutput([]byte(payload), nil, items, nil)
				require.True(t, changed)
				require.Equal(t, "opaque_1", gjson.GetBytes(updated, "response.output.0.id").String())
			})
		}
	}
	image := `{"type":"response.output_item.done","item":{"id":"img_1","type":"image_generation_call","status":"generating","result":"图像\\payload"}}`
	for name, payload := range r3JSONEncodings(t, image, "image_generation_call", "response.output_item.done", "result") {
		t.Run("image/"+name, func(t *testing.T) {
			updated, changed := normalizeCompletedImageGenerationStatus([]byte(payload))
			require.True(t, changed)
			require.Equal(t, "completed", gjson.GetBytes(updated, "item.status").String())
			seen := make(map[string]struct{})
			output, ok := extractImageGenerationOutputFromSSEData(updated, seen)
			require.True(t, ok)
			require.Equal(t, `图像\payload`, gjson.GetBytes(output, "result").String())
			_, ok = extractImageGenerationOutputFromSSEData(updated, seen)
			require.False(t, ok, "normalization must retain image dedup identity")
		})
	}
}

func TestR3AnthropicRelaysObserveEscapedModelsAndUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	frames := []struct {
		event   string
		payload string
	}{
		{"message_start", `{"type":"message_start","message":{"id":"msg_r3","type":"message","role":"assistant","model":"模型-r3","content":[],"usage":{"input_tokens":11,"output_tokens":1}}}`},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"model":"模型-r3-delta","delta":{"type":"text_delta","text":"你好"}}`},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`},
		{"message_stop", `{"type":"message_stop"}`},
	}
	for _, route := range []string{"gateway", "native relay"} {
		for _, encoding := range []string{"ordinary", "escaped"} {
			for _, dataOnly := range []bool{false, true} {
				name := route + "/" + encoding + "/named"
				if dataOnly {
					name = route + "/" + encoding + "/data only"
				}
				t.Run(name, func(t *testing.T) {
					var wire strings.Builder
					for _, frame := range frames {
						payload := frame.payload
						if encoding == "escaped" {
							payload = r3EscapedJSON(t, payload, frame.event)
							for _, key := range []string{"model", "usage"} {
								if strings.Contains(payload, `"`+key+`"`) {
									payload = r3EscapedJSON(t, payload, key)
								}
							}
							require.JSONEq(t, frame.payload, payload)
						}
						if !dataOnly {
							_, _ = wire.WriteString("event: " + frame.event + "\n")
						}
						_, _ = wire.WriteString("data: " + payload + "\n\n")
					}
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
					resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(wire.String()))}
					account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
					var result *streamingResult
					var err error
					if route == "gateway" {
						svc := &GatewayService{rateLimitService: &RateLimitService{}}
						result, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "client-model", "client-model", false)
					} else {
						result, err = (&OpenAIGatewayService{}).relayAnthropicStream(c.Request.Context(), resp, c, account, "client-model", "client-model", "client-model", time.Now(), false, nil)
					}
					require.NoError(t, err)
					require.NotNil(t, result)
					require.Equal(t, 11, result.usage.InputTokens)
					require.Equal(t, 7, result.usage.OutputTokens)
					require.Equal(t, "模型-r3", observedUpstreamResponseModel(c))
					require.True(t, observedUpstreamResponseModelConflict(c), "a delta-only model declaration must also be observed")
					require.Contains(t, rec.Body.String(), "你好")
					var terminal bool
					forEachOpenAISSEDataPayload(rec.Body.String(), func(payload []byte) {
						terminal = terminal || gjson.GetBytes(payload, "type").String() == "message_stop"
					})
					require.True(t, terminal)
				})
			}
		}
	}
}

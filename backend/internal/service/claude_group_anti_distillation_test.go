//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestClaudeGroupProtectionExplicitCacheEvidence(t *testing.T) {
	for _, tc := range []struct {
		raw            string
		known, invalid bool
		tokens         int
	}{
		{`{}`, false, false, 0},
		{`{"cache_read_input_tokens":0}`, true, false, 0},
		{`{"cache_read_input_tokens":100}`, true, false, 100},
		{`{"cached_tokens":0}`, true, false, 0},
		{`{"cache_read_input_tokens":null}`, false, true, 0},
		{`{"cache_read_input_tokens":"0"}`, false, true, 0},
		{`{"cache_read_input_tokens":-1}`, false, true, 0},
		{`{"cache_read_input_tokens":0.5}`, false, true, 0},
		{`{"cache_read_input_tokens":0,"cached_tokens":5}`, true, true, 5},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			var usage ClaudeUsage
			usage.observeAntiDistillationUsage(gjson.Parse(tc.raw))
			require.Equal(t, tc.known, usage.antiDistillationCacheKnown)
			require.Equal(t, tc.invalid, usage.antiDistillationInvalid)
			require.Equal(t, tc.tokens, usage.antiDistillationCacheRead)
		})
	}
}

func TestClaudeGroupProtectionBufferedProtocolsAndExemptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, protocol := range []string{"chat", "responses"} {
		for _, scenario := range []string{"success", "missing-cache", "partial-error", "stream", "media", "disabled"} {
			t.Run(protocol+"/"+scenario, func(t *testing.T) {
				protection, cache := antiDistillationTestService(t)
				ctx := WithGroupAntiDistillationModel(context.Background(), "requested-model")
				require.NoError(t, protection.SaveConfig(ctx, 3, GroupAntiDistillationConfig{Enabled: scenario != "disabled", PauseMinutes: 5}))
				api := &APIKeyService{groupAntiDistillation: protection}
				key := &APIKey{ID: 1, UserID: 7, Group: &Group{ID: 3, Platform: PlatformAnthropic}}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
				body := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"upstream-model\",\"usage\":{\"input_tokens\":3,\"cache_read_input_tokens\":0}}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
				body = withAnthropicFixtureContent(body)
				if scenario == "missing-cache" {
					body = strings.ReplaceAll(body, `,"cache_read_input_tokens":0`, "")
				}
				if scenario == "partial-error" {
					body = body[:strings.Index(body, "event: message_delta")]
				}
				response := &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
				gateway := &GatewayService{}
				var result *ForwardResult
				var err error
				if protocol == "chat" {
					result, err = gateway.handleCCBufferedFromAnthropic(response, c, "mapped-client-model", "upstream-model", nil, time.Now())
				} else {
					result, err = gateway.handleResponsesBufferedStreamingResponse(response, c, "mapped-client-model", "upstream-model", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
				}
				if scenario == "partial-error" {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.NotNil(t, result)
				request := []byte(`{"model":"requested-model","messages":[{"role":"user","content":"hello"}]}`)
				if scenario == "media" {
					request = []byte(`{"model":"requested-model","messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","data":"fixture"}}]}]}`)
				}
				result.Stream = scenario == "stream"
				for i := 0; i < 2; i++ {
					api.ObserveClaudeGroupAntiDistillationUsage(ctx, key, &Account{Platform: PlatformAnthropic}, result, err, request)
				}
				samples := cache.Observations()
				if scenario == "success" {
					require.Len(t, samples, 2)
					require.Equal(t, samples[0].requestID, samples[1].requestID, "retrying observation deduplicates in Redis")
					require.Equal(t, GroupAntiDistillationScope{UserID: 7, GroupID: 3, Model: "requested-model"}, samples[0].scope)
					require.True(t, samples[0].zero)
				} else {
					require.Empty(t, samples)
				}
			})
		}
	}
}

func TestClaudeGroupProtectionRejectsFailedNativeResults(t *testing.T) {
	protection, cache := antiDistillationTestService(t)
	ctx := context.Background()
	require.NoError(t, protection.SaveConfig(ctx, 3, GroupAntiDistillationConfig{Enabled: true, PauseMinutes: 5}))
	api := &APIKeyService{groupAntiDistillation: protection}
	key := &APIKey{UserID: 7, Group: &Group{ID: 3, Platform: PlatformAnthropic}}
	usage := ClaudeUsage{InputTokens: 100, antiDistillationCacheKnown: true, antiDistillationCompleted: true}
	for i, tc := range []struct {
		stream, disconnect bool
		err                error
	}{{true, false, nil}, {false, true, nil}, {false, false, errors.New("failed")}} {
		result := &ForwardResult{Model: fmt.Sprint(i), Usage: usage, Stream: tc.stream, ClientDisconnect: tc.disconnect}
		api.ObserveClaudeGroupAntiDistillationUsage(ctx, key, &Account{Platform: PlatformAnthropic}, result, tc.err, []byte(`{"messages":[]}`))
	}
	require.Empty(t, cache.Observations())
}

func TestClaudeGroupProtectionNativeMessagesEvidence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			protection, cache := antiDistillationTestService(t)
			ctx := WithGroupAntiDistillationModel(context.Background(), "claude-public")
			require.NoError(t, protection.SaveConfig(ctx, 3, GroupAntiDistillationConfig{Enabled: true, PauseMinutes: 5}))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			raw := `{"type":"message","stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":100,"output_tokens":2}}`
			if explicit {
				raw = strings.Replace(raw, `"output_tokens":2`, `"output_tokens":2,"cache_read_input_tokens":0`, 1)
			}
			resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw))}
			gateway := &GatewayService{cfg: &config.Config{}, rateLimitService: &RateLimitService{}}
			account := &Account{ID: 1, Platform: PlatformAnthropic}
			usage, err := gateway.handleNonStreamingResponse(ctx, resp, c, account, "claude-public", "claude-public")
			require.NoError(t, err)
			require.Equal(t, explicit, usage.antiDistillationCacheKnown)
			result := &ForwardResult{Model: "claude-public", Usage: *usage}
			api := &APIKeyService{groupAntiDistillation: protection}
			api.ObserveClaudeGroupAntiDistillationUsage(ctx, &APIKey{UserID: 7, Group: &Group{ID: 3, Platform: PlatformAnthropic}}, account, result, nil, []byte(`{"model":"claude-public","messages":[{"role":"user","content":"hello"}]}`))
			if explicit {
				require.Len(t, cache.Observations(), 1)
			} else {
				require.Empty(t, cache.Observations())
			}
		})
	}
}

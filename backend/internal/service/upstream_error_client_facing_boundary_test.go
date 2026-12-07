//go:build unit

package service

import (
	"context"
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

func TestClientFacingErrorStructuredFields(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"Request failed","code":"insufficient_quota"}}`,
		`{"error":{"type":"no_available_accounts","message":"Request failed"}}`,
		`{"error":{"message":"Request failed","param":{"endpoint":"http://192.0.2.1:8080"}}}`,
		`{"message":"Request failed","details":[{"reason":"Insufficient team credit"}]}`,
	} {
		got, changed := redactClientVisibleErrorBody([]byte(body))
		require.True(t, changed)
		require.Equal(t, clientFacingUpstreamUnavailableMessage, gjson.GetBytes(got, "error.message").String())
	}
	ordinary := ` {"error":{"code":"invalid_request_error","message":"See https://docs.example.com/errors","param":"max_tokens"}} `
	got, changed := redactClientVisibleErrorBody([]byte(ordinary))
	require.False(t, changed)
	require.Equal(t, ordinary, string(got))
}

func TestClientFacingErrorHTTP400AfterKeepalive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, started := range []bool{false, true} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		if started {
			c.Header("Content-Type", "text/event-stream")
			c.SSEvent("ping", gin.H{"type": "ping"})
			c.Writer.Flush()
		}
		raw := `{"error":{"message":"Request failed","code":"insufficient_quota"}}`
		svc := &GatewayService{cfg: &config.Config{}}
		_, err := svc.handleErrorResponse(context.Background(), &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}, c, &Account{ID: 1, Platform: PlatformAnthropic})
		require.Error(t, err)
		require.Contains(t, rec.Body.String(), clientFacingUpstreamUnavailableMessage)
		require.NotContains(t, rec.Body.String(), "insufficient_quota")
		if started {
			require.Equal(t, 200, rec.Code)
			require.Contains(t, rec.Body.String(), "event:error")
		} else {
			require.Equal(t, 400, rec.Code)
		}
	}
}

func TestClientFacingErrorStreamAndBufferedBoundaries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, route := range []string{"messages", "apikey-compat", "chat", "responses", "buffered-chat", "buffered-responses"} {
		t.Run(route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			raw := `{"type":"error","error":{"type":"permission_error","message":"Request failed","code":"insufficient_quota"}}`
			payload := compatMessageStartEvent + compatTextBlockEvents + "event: error\ndata: " + raw + "\n\n"
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(payload))}
			svc := &GatewayService{cfg: &config.Config{}, rateLimitService: &RateLimitService{}}
			var usage *ClaudeUsage
			var err error
			switch route {
			case "messages", "apikey-compat":
				var result *streamingResult
				account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
				if route == "messages" {
					result, err = svc.handleStreamingResponse(context.Background(), resp, c, account, time.Now(), "m", "m", false)
				} else {
					result, err = svc.handleStreamingResponseAnthropicAPIKeyCompatibility(context.Background(), resp, c, account, time.Now(), "m")
				}
				require.NotNil(t, result)
				usage = result.usage
			default:
				var result *ForwardResult
				switch route {
				case "chat":
					result, err = svc.handleCCStreamingFromAnthropic(resp, c, "m", "m", nil, time.Now())
				case "responses":
					result, err = svc.handleResponsesStreamingResponse(resp, c, "m", "m", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
				case "buffered-chat":
					result, err = svc.handleCCBufferedFromAnthropic(resp, c, "m", "m", nil, time.Now())
				case "buffered-responses":
					result, err = svc.handleResponsesBufferedStreamingResponse(resp, c, "m", "m", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
				}
				require.NotNil(t, result)
				usage = &result.Usage
			}
			require.Error(t, err)
			require.Equal(t, 12, usage.InputTokens)
			require.Contains(t, rec.Body.String(), clientFacingUpstreamUnavailableMessage)
			require.NotContains(t, rec.Body.String(), "insufficient_quota")
			if route != "apikey-compat" {
				var semantic *sseStreamErrorEventError
				require.ErrorAs(t, err, &semantic)
				require.Equal(t, raw, semantic.RawData)
			}
			if route == "messages" || route == "chat" || route == "responses" {
				recorded, ok := GetOpsStreamError(c)
				require.True(t, ok)
				require.Equal(t, "Request failed", recorded.Message)
			}
		})
	}
}

func TestRequestCacheTTLOverrideForwardAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, passthrough := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			body := `{"model":"claude-opus-4-6","max_tokens":32,"system":[{"type":"text","text":"fixture","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":"hello"}]}`
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
			response := `{"id":"msg_test","type":"message","role":"assistant","model":"claude-opus-4-6","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1,"cache_creation_input_tokens":10,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":0}}}`
			upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(response))}}
			cfg := &config.Config{}
			svc := &GatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg), rateLimitService: &RateLimitService{}, deferredService: &DeferredService{}}
			account := newAnthropicAPIKeyAccountForTest()
			account.Extra = map[string]any{"anthropic_passthrough": passthrough, "cache_ttl_override_enabled": enabled, "cache_ttl_override_target": "5m"}
			result, err := svc.Forward(context.Background(), c, account, &ParsedRequest{Body: NewRequestBodyRef([]byte(body)), Model: "claude-opus-4-6"})
			require.NoError(t, err)
			require.NotNil(t, result)
			want := "1h"
			if enabled && !passthrough {
				want = "5m"
			}
			require.Equal(t, want, gjson.GetBytes(upstream.lastBody, "system.0.cache_control.ttl").String())
			require.Equal(t, 10, result.Usage.CacheCreation5mTokens)
			require.Equal(t, 0, result.Usage.CacheCreation1hTokens)
		}
	}
}

//go:build unit

package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type passthroughCancelWriter struct {
	gin.ResponseWriter
	cancel context.CancelFunc
}

func (w *passthroughCancelWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.cancel()
	return n, err
}

type passthroughWaitingCache struct {
	fakeConcurrencyCache
	once  sync.Once
	ready time.Time
}

func (c *passthroughWaitingCache) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	c.once.Do(func() { c.ready = time.Now().Add(25 * time.Millisecond) })
	return time.Now().After(c.ready), nil
}

// This tracer traverses the real Messages handler, scheduler and HTTP transport.
// Keep it independent of new production symbols so CI can overlay it on the base.
func TestAnthropicTruePassthroughHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stop := "event: message_stop\r\ndata: {\"type\":\"message_stop\"}\r\n\r\n"
	for _, tc := range []struct {
		name   string
		body   string
		status int
		stream bool
		broken bool
	}{
		{"missing_message_start", stop, 200, true, false},
		{"non_passthrough_guard", stop, 200, true, false},
		{"client_cancel", "dat", 200, true, false},
		{"gzip_payload", stop, 200, true, false},
		{"bom_payload", stop, 200, true, false},
		{"empty", "", 200, true, false},
		{"empty_text", "data: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" + stop, 200, true, false},
		{"tool_only", "data: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"tool_use\",\"id\":\"fixture\",\"name\":\"Lookup\",\"input\":{}}}\n\n" + stop, 200, true, false},
		{"thinking_only", "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"fixture\"}}\n\n" + stop, 200, true, false},
		{"future_multiline_malformed", ": comment\r\nid: fixture\r\nevent: future\r\ndata: {\"future\":\r\ndata: true}\r\n\r\ndata: invalid-json\r\n\r\n" + stop, 200, true, false},
		{"missing_terminal_and_usage", "data: {\"type\":\"ping\"}\n\n", 200, true, false},
		{"upstream_sse_error", "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"future_error\"}}\n\n", 200, true, false},
		{"nonstream_format", "{ \"content\" : [], \"model\":\"provider-model\", \"usage\":null }\n", 200, false, false},
		{"nonstream_not_json", "opaque upstream payload\x00\r\n", 200, false, false},
		{"upstream_413", "<html>provider size error</html>\r\n", 413, true, false},
		{"upstream_429", "{ \"error\" : \"provider throttled\" }\n", 429, false, false},
		{"queued_503", "provider unavailable\n", 503, true, false},
		{"upstream_503", "provider unavailable\n", 503, true, false},
		{"transport_disconnect", "data: partial\r\n", 200, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := fmt.Sprintf("{\n  \"model\": \"claude-sonnet-4-5\", \"stream\": %t, \"max_tokens\":16,\n  \"messages\":[{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"\"},{\"type\":\"text\",\"text\":\"synthetic\"}]}], \"context_management\":{\"edits\":[]}, \"future\":1e+03\n}\n", tc.stream)
			if tc.name == "bom_payload" {
				request = "\xef\xbb\xbf" + request
			}
			wireRequest := request
			if tc.name == "gzip_payload" {
				var compressed bytes.Buffer
				zw := gzip.NewWriter(&compressed)
				_, err := zw.Write([]byte(request))
				require.NoError(t, err)
				require.NoError(t, zw.Close())
				wireRequest = compressed.String()
			}
			captured := make(chan string, 8)
			providerStopped := make(chan struct{})
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				captured <- string(b)
				if r.URL.Path != "/v1/messages" {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				if r.Header.Get("X-Api-Key") != "fixture-key" {
					t.Error("missing upstream authentication")
				}
				if tc.name == "gzip_payload" && r.Header.Get("Content-Encoding") != "gzip" {
					t.Error("compressed request lost its encoding")
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("Authorization", "fixture-must-not-leak")
				w.Header().Set("Set-Cookie", "fixture-must-not-leak")
				if tc.broken {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+99))
				}
				w.WriteHeader(tc.status)
				// Split inside JSON, UTF-8-independent ASCII fields, CRLF and delimiters.
				for i := 0; i < len(tc.body); i += 3 {
					_, _ = io.WriteString(w, tc.body[i:min(i+3, len(tc.body))])
					w.(http.Flusher).Flush()
				}
				if tc.name == "client_cancel" {
					<-r.Context().Done()
					close(providerStopped)
				}
			}))
			t.Cleanup(provider.Close)
			target, err := url.Parse(provider.URL)
			require.NoError(t, err)
			upstream := &anthropic413HTTPUpstream{client: provider.Client(), target: target}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			groupID := int64(8240)
			group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive}
			account := &service.Account{
				ID: 8241, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
				Status: service.StatusActive, Schedulable: true, Concurrency: 1,
				Credentials:   map[string]any{"api_key": "fixture-key", "model_mapping": map[string]any{"claude-sonnet-4-5": "rewritten-model"}},
				Extra:         map[string]any{"anthropic_passthrough": tc.name != "non_passthrough_guard", "claude_tool_text_recovery": true},
				AccountGroups: []service.AccountGroup{{AccountID: 8241, GroupID: groupID}},
			}
			snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: []*service.Account{account}}, nil, nil, nil, nil)
			gw := service.NewGatewayService(nil, &fakeGroupRepo{group: group}, nil, nil, nil, nil, nil, nil, cfg,
				snapshot, nil, nil, &service.RateLimitService{}, nil, nil, upstream,
				nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			h := &GatewayHandler{gatewayService: gw, billingCacheService: billing, cfg: cfg, maxAccountSwitches: 1,
				concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0)}
			if tc.name == "queued_503" {
				h.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(&passthroughWaitingCache{}), SSEPingFormatClaude, time.Millisecond)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(wireRequest))
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
			if tc.name == "client_cancel" {
				ctx, cancel := context.WithCancel(c.Request.Context())
				defer cancel()
				c.Request = c.Request.WithContext(ctx)
				c.Writer = &passthroughCancelWriter{ResponseWriter: c.Writer, cancel: cancel}
			}
			c.Request.Header.Set("Content-Type", "application/json")
			if tc.name == "gzip_payload" {
				c.Request.Header.Set("Content-Encoding", "gzip")
			}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 8242, UserID: 8243, GroupID: &groupID, Group: group, User: &service.User{ID: 8243, Balance: 100}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8243, Concurrency: 1})
			middleware.RejectConflictingRequestFields()(c)
			require.False(t, c.IsAborted())
			h.Messages(c)
			if tc.name == "non_passthrough_guard" {
				require.Contains(t, rec.Body.String(), "stream_protocol_error", "compatibility guard remains active")
				require.NotEqual(t, tc.body, rec.Body.String())
				return
			}
			if tc.name == "client_cancel" {
				select {
				case <-providerStopped:
				case <-time.After(3 * time.Second):
					t.Fatal("upstream was not cancelled")
				}
			}
			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, tc.body, rec.Body.String(), "response payload must be byte exact")
			require.Empty(t, rec.Header().Get("Authorization"))
			require.Empty(t, rec.Header().Get("Set-Cookie"))
			require.Len(t, captured, 1, "POST must not be replayed")
			require.Equal(t, wireRequest, <-captured, "request payload must be byte exact, including model")
		})
	}
}

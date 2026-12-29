//go:build unit

package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type initialSafetyWriter struct {
	*httptest.ResponseRecorder
	fault       string
	errorWrites int
	errorFrame  string
	failed      bool
	afterWrite  int
}

func (w *initialSafetyWriter) Write(p []byte) (int, error) {
	if w.failed {
		w.afterWrite++
	}
	if strings.Contains(string(p), `"error"`) {
		w.errorWrites++
		w.errorFrame = string(p)
		if w.fault == "write" {
			w.failed = true
			return 0, io.ErrClosedPipe
		}
	}
	return w.ResponseRecorder.Write(p)
}

func (w *initialSafetyWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *initialSafetyWriter) FlushError() error {
	if w.fault == "flush" && w.errorWrites > 0 {
		w.failed = true
		return io.ErrClosedPipe
	}
	w.ResponseRecorder.Flush()
	return nil
}

func (w *initialSafetyWriter) Flush() { _ = w.FlushError() }

type initialSafetyFlushBoundary struct {
	gin.ResponseWriter
	writer *initialSafetyWriter
}

func (w *initialSafetyFlushBoundary) FlushError() error { return w.writer.FlushError() }

func TestGatewayMessagesClaudeInitialSafetyRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	good := terminalRecoveryStream(t, "synthetic control complete", "end_turn", 5, 17, false)
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name, kind, fault, control string
			keepalive, disabled        bool
		}{
			{name: "safety_error", kind: "safety_error"},
			{name: "cyber_policy", kind: "cyber_policy"},
			{name: "content_policy_violation", kind: "content_policy_violation"},
			{name: "content_policy_error", kind: "content_policy_error"},
			{name: "safety_violation", kind: "safety_violation"},
			{name: "normalized_type", kind: " SAFETY_ERROR "},
			{name: "after_keepalive", kind: "safety_error", keepalive: true},
			{name: "write_failure", kind: "safety_error", fault: "write"},
			{name: "flush_failure", kind: "safety_error", fault: "flush", keepalive: true},
			{name: "write_failure_after_keepalive", kind: "safety_error", fault: "write", keepalive: true},
			{name: "recovery_disabled", kind: "safety_error", disabled: true},
			{name: "empty_stream_control", control: "empty"},
			{name: "retryable_http_control", control: "http"},
			{name: "text_only_error_control", control: "text", kind: "api_error"},
		} {
			t.Run(fmt.Sprintf("passthrough=%t/%s", passthrough, tc.name), func(t *testing.T) {
				cfg := &config.Config{}
				groupID := int64(9560)
				group := &service.Group{ID: groupID, Hydrated: true, Platform: service.PlatformAnthropic, Status: service.StatusActive, RateMultiplier: 1}
				accounts := make([]*service.Account, 0, 2)
				for i, id := range []int64{9561, 9562} {
					accounts = append(accounts, &service.Account{
						ID: id, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
						Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: i,
						Credentials:   map[string]any{"api_key": "synthetic-key"},
						Extra:         map[string]any{"anthropic_passthrough": passthrough, "claude_tool_text_recovery": !tc.disabled},
						AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: groupID}},
					})
				}
				payload, err := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": tc.kind, "message": "Synthetic request declined"}})
				require.NoError(t, err)
				first := terminalRecoveryStep{payload: "event: error\ndata: " + string(payload) + "\n\n"}
				wantAccounts := []int64{9561}
				wantSuccess := !passthrough && tc.control != ""
				switch tc.control {
				case "empty":
					first.payload = ""
				case "http":
					first.status = http.StatusInternalServerError
					first.payload = `{"type":"error","error":{"type":"api_error","message":"synthetic unavailable"}}`
				case "text":
					first.payload = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"This request was blocked by safeguard policy\"}}\n\n"
				}
				steps := []terminalRecoveryStep{first}
				if wantSuccess {
					steps = append(steps, terminalRecoveryStep{payload: good})
					wantAccounts = append(wantAccounts, 9562)
				}
				upstream := &terminalRecoveryUpstream{t: t, steps: steps}
				usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 2)}
				billing := &compatStreamUsageBillingRepo{}
				snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{accounts: accounts}, nil, nil, nil, nil)
				gw := service.NewGatewayService(
					nil, &fakeGroupRepo{group: group}, usage, billing, nil, nil, nil, nil, cfg,
					snapshot, nil, service.NewBillingService(cfg, nil), &service.RateLimitService{}, nil, nil, upstream,
					&service.DeferredService{}, nil, nil, nil, nil, service.NewSettingService(failoverSettingRepo{}, cfg), nil, nil, nil, nil, nil, nil,
				)
				billingCache := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
				t.Cleanup(billingCache.Stop)
				h := &GatewayHandler{
					gatewayService: gw, billingCacheService: billingCache, cfg: cfg, maxAccountSwitches: 2,
					concurrencyHelper: NewConcurrencyHelper(service.NewConcurrencyService(&fakeConcurrencyCache{}), SSEPingFormatClaude, 0),
				}
				writer := &initialSafetyWriter{ResponseRecorder: httptest.NewRecorder(), fault: tc.fault}
				c, _ := gin.CreateTestContext(writer)
				c.Writer = &initialSafetyFlushBoundary{ResponseWriter: c.Writer, writer: writer}
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(terminalRecoveryRequest))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{
					ID: 9563, UserID: 9564, GroupID: &groupID, Group: group, User: &service.User{ID: 9564, Balance: 100},
				})
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9564})
				if tc.keepalive {
					// Model an already flushed queue/middleware transport comment;
					// the real handler/readers then run without a 10-second wait.
					c.Header("Content-Type", "text/event-stream")
					_, err := c.Writer.WriteString(": synthetic-initial-keepalive\n\n")
					require.NoError(t, err)
					require.NoError(t, service.FlushGatewayResponse(c.Writer))
				}
				h.Messages(c)
				upstream.mu.Lock()
				defer upstream.mu.Unlock()
				if passthrough {
					billing.mu.Lock()
					defer billing.mu.Unlock()
					require.Empty(t, billing.commands)
					require.Empty(t, usage.created)
					require.Zero(t, writer.afterWrite)
					if tc.keepalive {
						require.Empty(t, upstream.accounts, "do not POST after a committed compatibility prelude")
					} else {
						require.Equal(t, []int64{9561}, upstream.accounts)
						require.Equal(t, int32(1), upstream.closed.Load())
						if tc.fault != "write" {
							require.Equal(t, first.payload, writer.Body.String())
						}
						if tc.fault != "" {
							require.True(t, writer.failed)
						}
						if first.status != 0 {
							require.Equal(t, first.status, writer.Code)
						}
					}
					return
				}
				require.Equal(t, wantAccounts, upstream.accounts, "initial safety rejection cannot retry or switch accounts")
				require.Equal(t, int32(len(steps)), upstream.closed.Load())
				out := writer.Body.String()
				billing.mu.Lock()
				defer billing.mu.Unlock()
				if wantSuccess {
					require.Equal(t, 1, strings.Count(out, "event: message_stop\n"))
					require.Zero(t, writer.errorWrites)
					require.Len(t, billing.commands, 1)
					require.Equal(t, 17, billing.commands[0].OutputTokens)
					return
				}
				require.Equal(t, 1, writer.errorWrites, "exactly one terminal notification, including failed delivery")
				require.Zero(t, writer.afterWrite, "no fallback notification after delivery failure")
				require.NotContains(t, out, "event: message_stop")
				require.NotContains(t, out, `"type":"tool_use"`)
				require.Empty(t, billing.commands, "unobserved usage must not be billed")
				require.Empty(t, usage.created)
				if tc.control == "" {
					wantKind := strings.TrimSpace(tc.kind)
					require.Contains(t, writer.errorFrame, `"type":"`+wantKind+`"`, "retain the structured refusal type")
					require.True(t, service.IsResponseCommitted(c))
					if tc.fault != "" {
						require.True(t, writer.failed, "the notification fault must be exercised")
					}
				}
			})
		}
	}
}

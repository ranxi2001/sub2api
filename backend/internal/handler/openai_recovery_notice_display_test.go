//go:build unit && recoverydisplay && issue1085

package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type recoveryDisplayDeliveryWriter struct {
	gin.ResponseWriter
	failure  string
	terminal bool
	failures int
}

func (w *recoveryDisplayDeliveryWriter) Write(p []byte) (int, error) {
	line := string(p)
	stage := ""
	if line == "event: response.failed\n" {
		w.terminal = true
		stage = "header"
	} else if w.terminal && strings.HasPrefix(line, "data:") {
		stage = "data"
	} else if w.terminal && line == "\n" {
		stage = "blank"
	}
	if stage != "" && stage == w.failure {
		w.failures++
		return 0, io.ErrClosedPipe
	}
	return w.ResponseWriter.Write(p)
}

func (w *recoveryDisplayDeliveryWriter) WriteString(value string) (int, error) {
	return w.Write([]byte(value))
}

func (w *recoveryDisplayDeliveryWriter) FlushError() error {
	if w.terminal && w.failure == "flush" {
		w.failures++
		return io.ErrClosedPipe
	}
	return service.FlushGatewayResponse(w.ResponseWriter)
}

func TestOpenAIRecoveryDisplayPendingErrorAttribution(t *testing.T) {
	for _, failure := range []string{"success", "header", "data", "blank", "flush"} {
		t.Run(failure, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 8)
			var sends atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"item-display\",\"output_index\":0,\"content_index\":0,\"sequence_number\":0,\"delta\":\"fixture delta Historical rea\"}\n\n"+
					strings.Replace(issue1085Failed, `"type":"response.failed"`, `"type":"response.failed","sequence_number":1`, 1))
			}))
			defer provider.Close()
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			accounts := issue715AccountsOfType(service.AccountTypeAPIKey)
			for i := range accounts {
				accounts[i].Credentials = map[string]any{"api_key": "fixture-upstream", "base_url": provider.URL}
				accounts[i].Extra = map[string]any{"openai_passthrough": true, "openai_apikey_responses_websockets_v2_mode": "off"}
			}
			h := newOpenAIResponsesFailoverTestHandlerWithUsage(t, testutil.NewRealHTTPUpstream(cfg), nil, nil, &readable409UsageRepo{}, accounts...)
			h.cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			h.maxAccountSwitches = 1
			repo := &ingressRejectOpsRepo{}
			ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			var writer *recoveryDisplayDeliveryWriter
			router.Use(func(c *gin.Context) {
				writer = &recoveryDisplayDeliveryWriter{ResponseWriter: c.Writer, failure: failure}
				c.Writer = writer
				c.Next()
			})
			router.Use(OpsErrorLoggerMiddleware(ops))
			var confirmed bool
			router.POST("/v1/responses", func(c *gin.Context) {
				groupID := int64(3131)
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 99, Key: "fixture-client", GroupID: &groupID,
					Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI}, User: &service.User{ID: 100}})
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 100})
				h.Responses(c)
				confirmed = service.HasOpsUpstreamSSETerminal(c)
			})
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.1","input":"fixture task","stream":true}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, int32(1), sends.Load(), "pending display text cannot authorize replay or account switching")
			require.Contains(t, rec.Body.String(), "Historical rea", "release the pending ordinary text before the error header")
			require.Equal(t, failure == "success", confirmed)
			wantFailures := 1
			if failure == "success" {
				wantFailures = 0
			}
			require.Equal(t, wantFailures, writer.failures, "do not retry a failed delivery during cleanup")
			issue1085FlushRecords()
			require.Len(t, repo.entries, 1)
			entry := repo.entries[0]
			require.Equal(t, "provider", entry.ErrorOwner)
			require.Equal(t, "upstream_http", entry.ErrorSource)
			require.Equal(t, "upstream", entry.ErrorPhase)
			if failure == "header" {
				require.Equal(t, 502, entry.StatusCode, "an unobserved body cannot supply the header failure's status")
				require.NotContains(t, entry.ErrorBody, issue1085Code)
			} else {
				require.Equal(t, 400, entry.StatusCode)
				require.Contains(t, entry.ErrorBody, issue1085Code)
			}
		})
	}
}

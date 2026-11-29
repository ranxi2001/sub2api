//go:build unit && issue1077

package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIssue1099StreamQuotaContextGuards(t *testing.T) {
	for _, mode := range []string{"portable", "no_replay", "owner", "anchor", "turn_state", "cached_turn_state", "preferred_connection", "committed", "cancel", "regional_sent"} {
		t.Run(mode, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Request.Header.Set("Session-Id", "fixture1099-guards")
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			conn := &openAIWSCaptureConn{events: [][]byte{[]byte(`{"type":"error","status_code":429,"error":{"type":"usage_limit_reached"}}`)}}
			dialer := &wsSSETestDialer{conn: conn}
			s := wsSSETestService(t, dialer, wsSSEGuardHTTPUpstream())
			ctx := context.Background()
			switch mode {
			case "owner":
				ctx = context.WithValue(ctx, openAIAgentRecoveryContextKey{}, &openAIAgentRecoveryRequest{owner: &openAIAgentRecoveryBinding{accountID: 1}})
			case "no_replay":
				ctx = context.WithValue(ctx, openAIAgentRecoveryContextKey{}, &openAIAgentRecoveryRequest{omittedHistory: true})
			case "anchor":
				ctx = context.WithValue(ctx, codexWSAnchorContextKey{}, &codexWSAnchorTurn{expires: time.Now().Add(time.Minute)})
			case "turn_state":
				c.Request.Header.Set(openAIWSTurnStateHeader, "state-A")
			case "cached_turn_state", "preferred_connection":
				scope, _ := resolveOpenAIWSExecutionScope(c, []byte(wsSSETestRequest), getAPIKeyIDFromContext(c))
				require.NotEmpty(t, scope)
				if mode == "cached_turn_state" {
					s.getOpenAIWSStateStore().BindSessionTurnState(0, scope, "state-A", time.Minute)
				} else {
					s.getOpenAIWSStateStore().BindSessionConn(0, scope, "conn-A", time.Minute)
				}
			case "committed":
				c.Writer.WriteHeaderNow()
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "regional_sent":
				meter := &regionalMeterAttempt{}
				meter.sent.Store(true)
				ctx = context.WithValue(ctx, regionalMeterKey{}, meter)
			}
			c.Request = c.Request.WithContext(ctx)
			_, err := s.Forward(ctx, c, wsSSETestAccount(), []byte(wsSSETestRequest))
			var replay *UpstreamFailoverError
			require.Equal(t, mode == "portable", errors.As(err, &replay), "ISSUE1099_CONTEXT_GUARD: %s: %v", mode, err)
		})
	}
}

func TestIssue1099StreamQuotaStatusEvidence(t *testing.T) {
	for _, raw := range []string{
		`{"type":"error","status_code":500,"error":{"type":"usage_limit_reached"}}`,
		`{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","status":401}}}`,
		`{"type":"error","status_code":"429","error":{"type":"usage_limit_reached"}}`,
	} {
		require.False(t, openAIWSStreamQuotaReplayStatus([]byte(raw)))
	}
	require.True(t, openAIWSStreamQuotaReplayStatus([]byte(`{"type":"response.failed","response":{"status":"failed","error":{"type":"usage_limit_reached"}}}`)))
}

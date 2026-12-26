//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpenAIGroupFailoverWriterBoundaries(t *testing.T) {
	for _, mode := range []string{"held", "success_header", "write", "empty_write", "flush", "unwrap", "pusher", "overflow", "closed_then_commit"} {
		t.Run(mode, func(t *testing.T) {
			state := service.NewAPIKeyGroupFailover()
			c, rec := groupFailoverContext(t, state, 3132, `{"model":"gpt-5.1","input":"hi"}`, true)
			w := newOpenAIGroupFailoverWriter(c.Writer, state)
			w.Header().Set("X-Fixture", "preserved")
			switch mode {
			case "success_header":
				w.WriteHeader(200)
			case "write":
				_, _ = w.Write([]byte("ok"))
			case "empty_write":
				_, _ = w.Write(nil)
			default:
				w.WriteHeader(503)
				_, _ = w.WriteString("upstream failure")
				require.True(t, w.Written())
				require.Equal(t, 503, w.Status())
				require.Equal(t, len("upstream failure"), w.Size())
				require.Empty(t, rec.Body.String(), "no client output before classification")
				switch mode {
				case "held":
					require.True(t, state.Active())
					w.commit()
				case "flush":
					w.Flush()
				case "unwrap":
					_ = w.Unwrap()
				case "pusher":
					_ = w.Pusher()
				case "overflow":
					_, _ = w.WriteString(strings.Repeat("x", 16<<10))
				case "closed_then_commit":
					state.Close()
					w.commit()
				}
				require.Equal(t, 503, rec.Code)
				require.True(t, strings.HasPrefix(rec.Body.String(), "upstream failure"))
			}
			if mode != "held" {
				require.False(t, state.Active())
			}
			require.Equal(t, "preserved", rec.Header().Get("X-Fixture"))
		})
	}
}

func TestOpenAIGroupFailoverTerminalPolicyAndUsage(t *testing.T) {
	for _, mode := range []string{"usage", "cancel", "policy", "safety", "admission", "recovery", "same_account", "ticket_rejection", "rpm_exhausted", "rpm_unavailable", "normal"} {
		t.Run(mode, func(t *testing.T) {
			state := service.NewAPIKeyGroupFailover()
			c, _ := groupFailoverContext(t, state, 3132, `{"model":"gpt-5.1","input":"hi"}`, true)
			w := newOpenAIGroupFailoverWriter(c.Writer, state)
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.WriteString("failure")
			var result *service.OpenAIForwardResult
			var err error = errors.New("upstream failure")
			switch mode {
			case "usage":
				result = &service.OpenAIForwardResult{}
			case "cancel":
				ctx, cancel := context.WithCancel(c.Request.Context())
				cancel()
				c.Request = c.Request.WithContext(ctx)
			case "policy":
				service.MarkOpsClientBusinessLimited(c, "fixture")
			case "safety":
				err = &service.OpenAIFastBlockedError{}
			case "admission":
				err = &service.OpenAITurnAdmissionError{Reason: "account_binding_changed"}
			case "recovery":
				err = &service.OpenAIAgentRecoveryError{}
			case "same_account":
				err = &service.UpstreamFailoverError{RequestScopedTransient: true, Scope: service.GatewayFailureScopeRequest}
			case "ticket_rejection":
				err = service.ErrCodexTicketResponseRejected
			case "rpm_exhausted":
				err = service.ErrOpenAIRPMExhausted
			case "rpm_unavailable":
				err = service.ErrOpenAIRPMUnavailable
			}
			require.Equal(t, mode == "normal", canOpenAIGroupForwardFailover(c, result, err, w))
		})
	}
}

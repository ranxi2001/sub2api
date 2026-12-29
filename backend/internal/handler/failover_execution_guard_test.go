//go:build unit

package handler

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type retryModeGateway struct {
	mockTempUnscheduler
	mode string
}

func (g *retryModeGateway) GatewayRetryMode(context.Context) string { return g.mode }

func TestGatewayRetryMode(t *testing.T) {
	for _, mode := range []string{"", "safe", "full", "off"} {
		t.Run("mode="+mode, func(t *testing.T) {
			g := &retryModeGateway{mode: mode}
			var source TempUnscheduler = g
			if mode == "" {
				source = nil
			}
			for _, tc := range []struct {
				status int
				safe   bool
			}{{400, true}, {401, true}, {403, true}, {429, true}, {529, true}, {500, false}, {502, false}, {503, false}, {504, false}} {
				fs := NewFailoverState(3, false)
				e := &service.UpstreamFailoverError{StatusCode: tc.status}
				if mode != "full" && (!tc.safe || mode == "off") {
					e.RetryableOnSameAccount = true
					e.SameAccountRetryDelay = time.Nanosecond
				}
				action := fs.HandleFailoverError(context.Background(), source, 1, "openai", 3, e)
				if mode == "full" || mode != "off" && tc.safe {
					require.Equal(t, FailoverContinue, action, tc.status)
					require.Equal(t, 1, fs.SwitchCount)
				} else {
					require.Equal(t, FailoverExhausted, action, tc.status)
					require.Zero(t, fs.SwitchCount)
					require.Empty(t, fs.FailedAccountIDs)
				}
				require.Empty(t, fs.SameAccountRetryCount)
			}
			fs := NewFailoverState(3, false)
			apply := func(e *service.UpstreamFailoverError) FailoverAction {
				return fs.HandleFailoverError(context.Background(), source, 1, "openai", 3, e)
			}
			require.Equal(t, FailoverExhausted, apply(&service.UpstreamFailoverError{StatusCode: 401, NextAccountAction: service.NextAccountStop}))
			require.Equal(t, FailoverContinue, fs.RecordProfitVeto(2))
			if mode != "full" {
				require.Equal(t, FailoverExhausted, apply(&service.UpstreamFailoverError{StatusCode: 429, HeaderTimeoutSubmitted: true, RetryableOnSameAccount: true}))
				require.Empty(t, fs.SameAccountRetryCount)
				reset := &service.UpstreamFailoverError{StatusCode: 502, ConnectionResetBeforeOutput: true, RetryableOnSameAccount: true, SameAccountRetryDelay: time.Nanosecond}
				if mode != "off" {
					require.Equal(t, FailoverContinue, apply(reset))
					require.Equal(t, 1, fs.SameAccountRetryCount[1])
				}
				require.Equal(t, FailoverExhausted, apply(reset))
				require.Zero(t, fs.SwitchCount)
			}
			require.Empty(t, g.calls)
		})
	}
}

// Legacy failover integration scenarios deliberately replay synthetic 5xx responses.
func newFullRetryHarness(t *testing.T, accounts []*service.Account) *compositePoolMessagesHarness {
	t.Helper()
	return newCompositePoolMessagesHarnessWithSettings(t, accounts, service.NewSettingService(failoverSettingRepo{}, &config.Config{}))
}

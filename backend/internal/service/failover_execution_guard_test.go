//go:build unit

package service

import (
	"context"
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGatewayRetryModeServiceReplay(t *testing.T) {
	for _, mode := range []string{"", "invalid", "safe", "off", "full"} {
		t.Run("stored="+mode, func(t *testing.T) {
			repo := &failoverPolicyRepo{value: mode}
			settings := &SettingService{settingRepo: repo}
			gateway := &GatewayService{settingService: settings}
			ctx := context.Background()
			require.Equal(t, mode == "off" || mode == "safe" || mode == "full", ValidRetryMode(mode))
			require.Equal(t, mode != "off", gateway.allowUpstreamReplay(ctx, 401))
			require.Equal(t, mode == "full", gateway.allowUpstreamReplay(ctx, 503))
			require.Equal(t, []string{"retry_mode", "retry_mode"}, repo.keys)
		})
	}
}

func TestGatewayRetryModeExecutionEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure UpstreamFailoverError
		allowed bool
	}{
		{"dns", UpstreamFailoverError{StatusCode: 502, Reason: transportExecutionReason(&net.DNSError{})}, true},
		{"dial", UpstreamFailoverError{StatusCode: 503, Reason: transportExecutionReason(&url.Error{Err: &net.OpError{Op: "dial"}})}, true},
		{"read", UpstreamFailoverError{StatusCode: 502, Reason: transportExecutionReason(&net.OpError{Op: "read"})}, false},
		{"stream", UpstreamFailoverError{StatusCode: 429, StreamFailedFrame: &OpenAIStreamFailedFrame{}}, false},
		{"precharge", UpstreamFailoverError{StatusCode: 502, Reason: AnthropicPrechargeRejectedReason}, true},
		{"unknown", UpstreamFailoverError{NextAccountAction: NextAccountRetry}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.allowed, tc.failure.AllowsAutomaticRetry(RetryModeSafe, false, 0))
		})
	}
}

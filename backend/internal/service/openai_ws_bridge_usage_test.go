package service

import "testing"

func TestIssue1493UsageIngress(t *testing.T) {
	for _, tc := range []struct {
		ws             bool
		protocol, want string
	}{{false, "http", "http"}, {true, "http", "ws-bridged"}, {true, "ws", "ws-native"}} {
		result := OpenAIForwardResult{OpenAIWSMode: tc.ws, UpstreamProtocol: tc.protocol}
		if got := result.usageIngress(); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

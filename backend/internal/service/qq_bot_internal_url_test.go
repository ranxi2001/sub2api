package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQQBotInternalBaseURLUsesReachableListenerHost(t *testing.T) {
	for _, tc := range []struct{ host, want string }{
		{"10.0.0.8", "http://10.0.0.8:18082/v1"},
		{"::1", "http://[::1]:18082/v1"},
		{"[::1]", "http://[::1]:18082/v1"},
		{"0.0.0.0", "http://127.0.0.1:18082/v1"},
		{"::", "http://127.0.0.1:18082/v1"},
		{"", "http://127.0.0.1:18082/v1"},
	} {
		require.Equal(t, tc.want, qqBotInternalBaseURL(tc.host, 18082), tc.host)
	}
}

//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Match deploy/traffic/test_fullapp_models.py. The relay has consumed the
// entire POST before closing the connection without writing any headers.
func TestRequestFailoverAcceptedEOF(t *testing.T) {
	route := failoverE2ERoutes()[0]
	for _, tc := range []struct {
		name     string
		settings string
		peer     bool
	}{
		{"default", "", false},
		{"enabled", `{"enabled":true}`, false},
		{"distinct account remains eligible", `{"enabled":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &failoverE2E{}
			a := e.relay(t, "a", func(w http.ResponseWriter, _ *http.Request, _ int) {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Errorf("hijack: %v", err)
					return
				}
				_ = conn.Close()
			})
			primary := failoverE2EAccount(1, route.platform, "a1", a)
			primary.Extra["openai_passthrough"] = true
			accounts := []*service.Account{primary}
			if tc.peer {
				b := e.relay(t, "b", answerStream(route.success, false))
				peer := failoverE2EAccount(2, route.platform, "b1", b)
				peer.Extra["openai_passthrough"] = true
				accounts = append(accounts, peer)
			}
			status, body := route.post(t, e.gateway(t, route.platform, tc.settings, accounts...))
			if tc.peer {
				require.Equal(t, []string{"a1", "b1"}, e.keys())
				require.Equal(t, http.StatusOK, status, body)
				require.Contains(t, body, "response.completed")
				return
			}
			require.Equal(t, []string{"a1"}, e.keys())
			require.Contains(t, []int{http.StatusBadGateway, http.StatusServiceUnavailable}, status, body)
			require.NotContains(t, body, "response.completed")
			require.NotContains(t, body, "data: [DONE]")
		})
	}
}

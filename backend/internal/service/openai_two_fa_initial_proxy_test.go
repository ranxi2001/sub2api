package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type initialProxyLoginSettings struct {
	SettingRepository
	initial     OAuthAutoConfig
	fail        error
	relogin     string
	policyReads atomic.Int32
}

func (s *initialProxyLoginSettings) GetValue(_ context.Context, key string) (string, error) {
	if key == SettingKeyOAuthAutoConfig {
		s.policyReads.Add(1)
		if s.fail != nil {
			return "", s.fail
		}
		raw, err := json.Marshal(s.initial)
		return string(raw), err
	}
	return s.relogin, nil
}
func TestTwoFARemoteLoginPrecedesProxyBinding(t *testing.T) {
	for _, broken := range []bool{false, true} {
		t.Run(map[bool]string{false: "forced_proxy", true: "unavailable_proxy_policy"}[broken], func(t *testing.T) {
			calls := atomic.Int32{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var payload map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
				require.NotContains(t, payload, "proxy_url")
				require.NotContains(t, payload, "proxy_id")
				_, _ = io.WriteString(w, `{"credential":{"access_token":"access","refresh_token":"refresh","id_token":"id"}}`)
			}))
			defer server.Close()
			cfg := DefaultOAuthAutoConfig()
			cfg.Enabled = true
			cfg.AutoProxyEnabled = true
			cfg.GroupIDs = []int64{17}
			cfg.StaticProxyIDs = []int64{29}
			remote := defaultOpenAIReloginConfig()
			remote.ReloginEndpoint = server.URL
			raw, err := json.Marshal(remote)
			require.NoError(t, err)
			settings := &initialProxyLoginSettings{initial: cfg, relogin: string(raw)}
			if broken {
				settings.fail = errors.New("offline")
			}
			svc := NewOpenAIReloginService(settings)
			svc.httpClient = server.Client()
			defer svc.clearTwoFALogins()
			job, err := svc.StartTwoFALogin(t.Context(), OpenAIReloginCredentials{Email: "fixture@example.test", Password: "fixture", MFASecret: "fixture"})
			require.NoError(t, err)
			require.NotNil(t, job)
			result := waitTwoFALogin(t, svc, job.ID)
			require.Equal(t, "succeeded", result.Status)
			require.EqualValues(t, 1, calls.Load())
			require.Zero(t, settings.policyReads.Load(), "remote login does not allocate or query the local proxy pool")
		})
	}
}

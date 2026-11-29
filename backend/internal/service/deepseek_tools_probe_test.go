package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type deepseekProbeTestRepo struct{ snapshotUpdateAccountRepo }

func (r *deepseekProbeTestRepo) UpdateDeepseekToolsSupport(ctx context.Context, account *Account, supported *bool) error {
	var marker any
	if supported != nil {
		marker = *supported
	}
	return r.UpdateExtra(ctx, account.ID, map[string]any{deepseekToolsSupportedExtraKey: marker})
}

func newDeepseekToolsProbeTestService(account Account, resp *http.Response) (*AccountTestService, *deepseekProbeTestRepo, *httpUpstreamRecorder) {
	updateCalls := make(chan map[string]any, 1)
	repo := &deepseekProbeTestRepo{snapshotUpdateAccountRepo{
		stubOpenAIAccountRepo: stubOpenAIAccountRepo{accounts: []Account{account}},
		updateExtraCalls:      updateCalls,
	}}
	upstream := &httpUpstreamRecorder{resp: resp}
	svc := &AccountTestService{
		accountRepo:  repo,
		httpUpstream: upstream,
		cfg:          &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}}},
	}
	return svc, repo, upstream
}

func TestProbeDeepseekToolsSupport(t *testing.T) {
	for _, tc := range []struct {
		name, host, mode string
		status           int
		marker           any
	}{
		{"official", "https://api.deepseek.com", "", 0, nil},
		{"forced support", "https://relay.example.com/v1", deepseekToolsModeForceSupported, 0, nil},
		{"forced off", "https://relay.example.com/v1", deepseekToolsModeForceUnsupported, 0, nil},
		{"supported", "https://relay.example.com/v1", "", 200, true},
		{"unavailable", "https://relay.example.com/v1", "", 404, false},
		{"unknown", "https://relay.example.com/v1", "", 503, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 903, Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"base_url": tc.host, "api_key": "sk-dstest"}}
			account.Extra = map[string]any{deepseekToolsModeExtraKey: tc.mode}
			svc, repo, up := newDeepseekToolsProbeTestService(*account, &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"results":[]}`))})
			svc.ProbeDeepseekToolsSupport(t.Context(), account.ID)
			if tc.status == 0 {
				require.Nil(t, up.lastReq)
				require.Empty(t, repo.updateExtraCalls)
				return
			}
			require.NotNil(t, up.lastReq)
			require.Equal(t, tc.host+"/tools/search", up.lastReq.URL.String())
			require.Equal(t, "Bearer sk-dstest", up.lastReq.Header.Get("Authorization"))
			require.Len(t, repo.updateExtraCalls, 1)
			require.Equal(t, tc.marker, (<-repo.updateExtraCalls)[deepseekToolsSupportedExtraKey])
		})
	}
}

//go:build unit

package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type issue1126AuthRepo struct {
	rateLimitAccountRepoStub
	row         *Account
	beforeClear func()
}

func (r *issue1126AuthRepo) GetByID(context.Context, int64) (*Account, error) {
	return snapshotOAuthRefreshAccount(r.row), nil
}

func (r *issue1126AuthRepo) MarkOpenAIRecoverableAuthFailure(_ context.Context, a *Account, f OpenAIRecoverableAuthFailure, message string) (bool, error) {
	if r.row == nil {
		r.row = snapshotOAuthRefreshAccount(a)
	}
	if !reflect.DeepEqual(r.row.Credentials, a.Credentials) {
		return false, nil
	}
	r.row.Status, r.row.ErrorMessage = StatusError, message
	r.row.Extra = shallowCopyMap(r.row.Extra)
	r.row.Extra[openAIRecoverableAuthKey] = f
	r.setErrorCalls++
	return true, nil
}

func (r *issue1126AuthRepo) ClearOpenAIRecoverableAuthFailure(_ context.Context, a *Account, f OpenAIRecoverableAuthFailure) (bool, error) {
	if r.beforeClear != nil {
		r.beforeClear()
	}
	if r.row.Status != StatusError || r.row.ErrorMessage != a.ErrorMessage ||
		!reflect.DeepEqual(openAIRecoverableAuthFailure(r.row), &f) ||
		!reflect.DeepEqual(r.row.Credentials, a.Credentials) || !reflect.DeepEqual(r.row.ProxyID, a.ProxyID) {
		return false, nil
	}
	r.row.Status, r.row.ErrorMessage = StatusActive, ""
	r.row.Extra = shallowCopyMap(r.row.Extra)
	delete(r.row.Extra, openAIRecoverableAuthKey)
	return true, nil
}

func (r *issue1126AuthRepo) UpdateOpenAIOAuthCredentialsIfUnchanged(_ context.Context, _ int64, expected map[string]any, proxy *int64, replacement map[string]any) (bool, error) {
	if !reflect.DeepEqual(r.row.Credentials, expected) || !reflect.DeepEqual(r.row.ProxyID, proxy) {
		return false, nil
	}
	r.row.Credentials = shallowCopyMap(replacement)
	return true, nil
}

func TestIssue1126RecoverableAuthRefreshRequiresFreshValidationAndEventFence(t *testing.T) {
	for _, tc := range []struct {
		name          string
		refreshErr    error
		probeStatus   int
		concurrent    string
		wantRecovered bool
	}{
		{name: "verified", probeStatus: 200, wantRecovered: true},
		{name: "refresh_failed", refreshErr: errors.New("synthetic failure"), probeStatus: 200},
		{name: "verification_failed", probeStatus: 401},
		{name: "new_revocation", probeStatus: 200, concurrent: "revoked"},
		{name: "new_recoverable_event", probeStatus: 200, concurrent: "event"},
		{name: "new_credentials", probeStatus: 200, concurrent: "credentials"},
		{name: "new_runtime_block", probeStatus: 200, concurrent: "runtime", wantRecovered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newCredentialProbeHTTPFixture(t)
			upstream.status.Store(int32(tc.probeStatus))
			a := wsSSETestAccount()
			a.Credentials["refresh_token"] = "synthetic-refresh"
			repo := &issue1126AuthRepo{row: snapshotOAuthRefreshAccount(a)}
			gateway := &OpenAIGatewayService{}
			rates := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			rates.SetAccountRuntimeBlocker(gateway)
			gateway.rateLimitService = rates
			gateway.handleOpenAIWSDialTransientFailure(context.Background(), a, "gpt-5.1", &openAIWSDialError{
				StatusCode: 401, ResponseBody: []byte(`{"error":{"code":"invalid_token"}}`),
			})
			require.Equal(t, StatusError, repo.row.Status)
			require.True(t, repo.row.Schedulable, "retain the administrator's switch")
			require.False(t, repo.row.IsSchedulable())
			require.NotNil(t, openAIRecoverableAuthFailure(repo.row))
			require.True(t, gateway.isOpenAIAccountRuntimeBlocked(repo.row))
			candidate := snapshotOAuthRefreshAccount(repo.row)
			executor := &refreshAPIExecutorStub{needsRefresh: true, err: tc.refreshErr,
				credentials: map[string]any{"access_token": "synthetic-new-access", "refresh_token": "synthetic-new-refresh"}}
			repo.beforeClear = func() {
				switch tc.concurrent {
				case "revoked":
					repo.row.ErrorMessage = "Token revoked (401)"
					delete(repo.row.Extra, openAIRecoverableAuthKey)
				case "event":
					f := *openAIRecoverableAuthFailure(repo.row)
					f.EventID = "new-error-event"
					repo.row.Extra[openAIRecoverableAuthKey] = f
				case "credentials":
					repo.row.Credentials["_token_version"] = "new-version"
				case "runtime":
					gateway.BlockAccountScheduling(repo.row, time.Now().Add(time.Hour), "new runtime error")
				}
			}
			worker := &TokenRefreshService{accountRepo: repo, cfg: &config.TokenRefreshConfig{},
				refreshAPI: NewOAuthRefreshAPI(repo, &refreshAPICacheStub{lockResult: true}), runtimeBlocker: gateway}
			err := worker.refreshWithRetry(context.Background(), candidate, executor, executor, time.Hour)
			if tc.wantRecovered {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, tc.wantRecovered, repo.row.Status == StatusActive)
			if tc.refreshErr == nil {
				require.EqualValues(t, 1, upstream.calls.Load(), "verification uses the real fresh HTTP probe")
				h := <-upstream.headers
				require.Equal(t, "Bearer synthetic-new-access", h.Get("Authorization"))
				require.Equal(t, "no-cache", h.Get("Cache-Control"))
			} else {
				require.Zero(t, upstream.calls.Load())
			}
			if tc.wantRecovered && tc.concurrent != "runtime" {
				require.False(t, gateway.isOpenAIAccountRuntimeBlocked(repo.row))
			}
			if tc.concurrent == "runtime" {
				require.True(t, gateway.isOpenAIAccountRuntimeBlocked(repo.row))
			}
		})
	}
}

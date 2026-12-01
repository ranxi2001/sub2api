//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type issue1126ProbeRaceRepo struct {
	issue1126AuthRepo
	mu                                             sync.Mutex
	unconditional, revokeAttempts, revoked, clears int
}

func issue1126ProbeSnapshot(a *Account) *Account {
	copy := snapshotOAuthRefreshAccount(a)
	if copy != nil {
		copy.Extra = shallowCopyMap(a.Extra)
	}
	return copy
}

func (r *issue1126ProbeRaceRepo) GetByID(context.Context, int64) (*Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return issue1126ProbeSnapshot(r.row), nil
}

func (r *issue1126ProbeRaceRepo) MarkOpenAIRecoverableAuthFailure(ctx context.Context, a *Account, f OpenAIRecoverableAuthFailure, message string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.issue1126AuthRepo.MarkOpenAIRecoverableAuthFailure(ctx, a, f, message)
}

func (r *issue1126ProbeRaceRepo) UpdateOpenAIOAuthCredentialsIfUnchanged(ctx context.Context, id int64, expected map[string]any, proxy *int64, replacement map[string]any) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.issue1126AuthRepo.UpdateOpenAIOAuthCredentialsIfUnchanged(ctx, id, expected, proxy, replacement)
}

func (r *issue1126ProbeRaceRepo) ClearOpenAIRecoverableAuthFailure(ctx context.Context, a *Account, f OpenAIRecoverableAuthFailure) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clears++
	return r.issue1126AuthRepo.ClearOpenAIRecoverableAuthFailure(ctx, a, f)
}

// Reproduce the real generic handler's destructive write, not a counter-only
// fake: without the scoped guard this overwrites C2/E2 before final Clear CAS.
func (r *issue1126ProbeRaceRepo) SetError(_ context.Context, _ int64, message string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.unconditional++
	r.row = issue1126ProbeSnapshot(r.row)
	r.row.Status, r.row.ErrorMessage = StatusError, message
	delete(r.row.Extra, openAIRecoverableAuthKey)
	return nil
}

func (r *issue1126ProbeRaceRepo) RevokeOpenAIRecoverableAuthFailure(_ context.Context, a *Account, f OpenAIRecoverableAuthFailure, message string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.revokeAttempts++
	if r.row.Status != StatusError || r.row.ErrorMessage != a.ErrorMessage ||
		!reflect.DeepEqual(openAIRecoverableAuthFailure(r.row), &f) ||
		!reflect.DeepEqual(r.row.Credentials, a.Credentials) || !reflect.DeepEqual(r.row.ProxyID, a.ProxyID) {
		return false, nil
	}
	r.row = issue1126ProbeSnapshot(r.row)
	r.row.ErrorMessage = message
	delete(r.row.Extra, openAIRecoverableAuthKey)
	r.revoked++
	return true, nil
}

func TestIssue1126RecoveryProbeRevocationSnapshotBarrier(t *testing.T) {
	for _, change := range []string{"current", "new_credentials", "new_event", "new_proxy", "manual_pause"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			entered := make(chan http.Header, 1)
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				entered <- request.Header.Clone()
				select {
				case <-release:
				case <-request.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"token_revoked","type":"authentication_error"}}`))
			}))
			t.Cleanup(server.Close)
			t.Cleanup(unblock)
			previousURL := chatgptCodexModelsURL
			chatgptCodexModelsURL = server.URL
			t.Cleanup(func() { chatgptCodexModelsURL = previousURL })
			a := wsSSETestAccount()
			a.Credentials["refresh_token"] = "fixture-C0-refresh"
			repo := &issue1126ProbeRaceRepo{issue1126AuthRepo: issue1126AuthRepo{row: issue1126ProbeSnapshot(a)}}
			gateway := &OpenAIGatewayService{}
			rates := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			rates.SetAccountRuntimeBlocker(gateway)
			gateway.rateLimitService = rates
			gateway.handleOpenAIWSDialTransientFailure(ctx, a, "gpt-5.1", &openAIWSDialError{
				StatusCode: 401, ResponseBody: []byte(`{"error":{"code":"invalid_token"}}`),
			})
			candidate, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			require.NotNil(t, openAIRecoverableAuthFailure(candidate))
			executor := &refreshAPIExecutorStub{needsRefresh: true, credentials: map[string]any{
				"access_token": "fixture-C1-access", "refresh_token": "fixture-C1-refresh"}}
			worker := &TokenRefreshService{accountRepo: repo, cfg: &config.TokenRefreshConfig{}, runtimeBlocker: gateway,
				refreshAPI: NewOAuthRefreshAPI(repo, &refreshAPICacheStub{lockResult: true})}
			done := make(chan error, 1)
			go func() { done <- worker.refreshWithRetry(ctx, candidate, executor, executor, time.Hour) }()
			select {
			case headers := <-entered:
				require.Equal(t, "Bearer fixture-C1-access", headers.Get("Authorization"))
				require.Equal(t, "no-cache", headers.Get("Cache-Control"))
			case <-ctx.Done():
				t.Fatal("fresh probe never entered the real HTTP server")
			}
			// The HTTP response is still blocked, not a beforeClear callback.
			repo.mu.Lock()
			repo.row = issue1126ProbeSnapshot(repo.row)
			switch change {
			case "new_credentials":
				repo.row.Credentials = map[string]any{"access_token": "fixture-C2-access", "refresh_token": "fixture-C2-refresh", "_token_version": "C2"}
				repo.row.Status, repo.row.ErrorMessage = StatusActive, ""
				delete(repo.row.Extra, openAIRecoverableAuthKey)
			case "new_event":
				next := *openAIRecoverableAuthFailure(repo.row)
				next.EventID = "fixture-E2"
				repo.row.Extra[openAIRecoverableAuthKey] = next
			case "new_proxy":
				nextProxy := int64(1126)
				repo.row.ProxyID = &nextProxy
			case "manual_pause":
				repo.row.Schedulable = false
			}
			expected := issue1126ProbeSnapshot(repo.row)
			repo.mu.Unlock()
			if change == "new_credentials" {
				gateway.ClearAccountSchedulingBlock(a.ID)
			}
			if change == "new_event" {
				gateway.BlockAccountScheduling(expected, time.Now().Add(time.Hour), "fixture-E2")
			}
			blockBefore := gateway.peekOpenAIAccountRuntimeBlock(expected)
			unblock()
			select {
			case err = <-done:
				require.Error(t, err)
			case <-ctx.Done():
				t.Fatal("recovery did not finish after releasing revoked response")
			}
			current, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, 0, repo.unconditional, "recovery validation must not call generic SetError")
			require.Equal(t, 0, repo.clears, "a failed probe never reaches Clear")
			require.Equal(t, 1, repo.revokeAttempts)
			require.Equal(t, blockBefore, gateway.peekOpenAIAccountRuntimeBlock(current), "late failure cannot alter newer runtime scheduling")
			if change == "current" || change == "manual_pause" {
				require.Equal(t, 1, repo.revoked, "current trusted revocation remains permanent")
				require.Equal(t, StatusError, current.Status)
				require.Contains(t, current.ErrorMessage, "Token revoked")
				require.NotContains(t, current.Extra, openAIRecoverableAuthKey)
				require.Equal(t, expected.Schedulable, current.Schedulable)
			} else {
				require.Zero(t, repo.revoked)
				require.Equal(t, expected, current, "C2/E2/proxy state must survive the stale revoked response")
			}
		})
	}
}

func TestIssue1126OrdinaryFreshProbeKeepsRevocationHandling(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"token_revoked"}}`))
	}))
	t.Cleanup(server.Close)
	previousURL := chatgptCodexModelsURL
	chatgptCodexModelsURL = server.URL
	t.Cleanup(func() { chatgptCodexModelsURL = previousURL })
	a := wsSSETestAccount()
	repo := &issue1126ProbeRaceRepo{issue1126AuthRepo: issue1126AuthRepo{row: issue1126ProbeSnapshot(a)}}
	gateway := &OpenAIGatewayService{}
	rates := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	rates.SetAccountRuntimeBlocker(gateway)
	gateway.rateLimitService = rates
	_, err := gateway.FetchOpenAIModelsListFresh(t.Context(), a)
	require.Error(t, err)
	require.Equal(t, 1, repo.unconditional, "ordinary fresh catalog inspection retains existing auth policy")
	require.Equal(t, StatusError, repo.row.Status)
	require.True(t, gateway.isOpenAIAccountRuntimeBlocked(a))
}

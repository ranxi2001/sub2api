//go:build integration

package repository

import (
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

func TestOAuthPoolDurableExecutionAndOwnership(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := newAccountRepositoryWithSQL(client, integrationDB, nil)
	a := mustCreateAccount(t, client, &service.Account{Name: "pool-synthetic", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Concurrency: 1})
	_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET schedulable=false WHERE id=$1", a.ID)
	require.NoError(t, err)
	a, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	originals := map[string]*string{}
	for _, key := range []string{service.SettingKeyOAuthAutoConfig, oauthPoolStateKey} {
		var value string
		err := integrationDB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=$1", key).Scan(&value)
		if err == nil {
			originals[key] = &value
		} else {
			originals[key] = nil
		}
	}
	t.Cleanup(func() {
		for key, value := range originals {
			if value == nil {
				_, _ = integrationDB.Exec("DELETE FROM settings WHERE key=$1", key)
			} else {
				_, _ = integrationDB.Exec("INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, *value)
			}
		}
		_, _ = integrationDB.Exec("DELETE FROM account_schedulable_timers WHERE account_id=$1", a.ID)
		_, _ = integrationDB.Exec("DELETE FROM account_schedulable_timer_audit WHERE account_id=$1", a.ID)
		_, _ = integrationDB.Exec("DELETE FROM accounts WHERE id=$1", a.ID)
	})
	cfg := service.DefaultOAuthAutoConfig()
	cfg.Revision = "pool-durable-test"
	cfg.OpenAIAPIKeyFallback.Enabled = true
	cfg.OpenAIAPIKeyFallback.AccountIDs = []int64{a.ID}
	cfg.OpenAIAPIKeyFallback.PoolPolicy = &service.OAuthPoolPolicy{Scope: "all", CapacityEnabled: true, CapacityMode: "available", Combination: "any", MinimumSamples: 1, RecoveryAction: "pause", RecoveryAvailable: 1, PauseMinutes: 5, Timezone: "UTC"}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value", service.SettingKeyOAuthAutoConfig, string(raw))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM settings WHERE key=$1", oauthPoolStateKey)
	require.NoError(t, err)
	plan := func(state *service.OAuthPoolState) []service.OAuthPoolAction {
		if state.Handled == nil {
			state.Handled = map[int64]bool{}
			state.Owned = map[int64]time.Time{}
		}
		if state.Handled[a.ID] {
			return nil
		}
		return []service.OAuthPoolAction{{AccountID: a.ID, Action: "open", Expected: a.UpdatedAt}}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := repo.RunOAuthPoolCycle(ctx, cfg, plan); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	state, err := repo.LoadOAuthPoolState(ctx)
	require.NoError(t, err)
	require.Len(t, state.History, 1)
	require.Equal(t, "changed", state.History[0].Result)
	opened, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, opened.Schedulable)
	stamp := state.Owned[a.ID]
	require.True(t, opened.UpdatedAt.Equal(stamp))
	// Reconstruct repository to prove ownership does not rely on process memory.
	repo = newAccountRepositoryWithSQL(client, integrationDB, nil)
	recovery := func(*service.OAuthPoolState) []service.OAuthPoolAction {
		return []service.OAuthPoolAction{{AccountID: a.ID, Action: "pause", Expected: stamp}}
	}
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET updated_at=updated_at+interval '1 second' WHERE id=$1", a.ID)
	require.NoError(t, err)
	state, err = repo.RunOAuthPoolCycle(ctx, cfg, recovery)
	require.NoError(t, err)
	require.Equal(t, "manual_override", state.History[len(state.History)-1].Result)
	var timers int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM account_schedulable_timers WHERE account_id=$1", a.ID).Scan(&timers))
	require.Zero(t, timers)
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET updated_at=$2 WHERE id=$1", a.ID, stamp)
	require.NoError(t, err)
	state, err = repo.RunOAuthPoolCycle(ctx, cfg, func(s *service.OAuthPoolState) []service.OAuthPoolAction { s.Owned[a.ID] = stamp; return recovery(s) })
	require.NoError(t, err)
	require.Equal(t, "scheduled", state.History[len(state.History)-1].Result)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM account_schedulable_timers WHERE account_id=$1 AND status='pending' AND reason LIKE 'oauth_pool:%'", a.ID).Scan(&timers))
	require.Equal(t, 2, timers)
	cfg.Revision = "stale"
	_, err = repo.RunOAuthPoolCycle(ctx, cfg, plan)
	require.Error(t, err)
}

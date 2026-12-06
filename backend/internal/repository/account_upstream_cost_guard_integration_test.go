//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpstreamCostGuardOwnershipAndStaleWriters(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{Name: "cost-guard-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-only"}, Extra: map[string]any{"other_policy": "retain"}})
	read := func() *service.Account { a, err := repo.GetByID(ctx, account.ID); require.NoError(t, err); return a }
	c := service.DefaultUpstreamCostGuardConfig()
	c.Enabled = true
	c.MaxRateMultiplier = 2
	before := read()
	changed, err := repo.SaveUpstreamCostGuard(ctx, account.ID, c, before.UpdatedAt)
	require.NoError(t, err)
	require.True(t, changed)
	old := read()
	observed := time.Now().UTC().Truncate(time.Microsecond)
	rate := 2.4
	v := service.UpstreamCostGuardVerdict{Held: true, Status: "blocked", Reason: "exceeded_threshold", Source: "sub2api.effective_rate_multiplier", Rate: &rate, ObservedAt: &observed, CheckedAt: observed}
	changed, err = repo.ApplyUpstreamCostGuard(ctx, account.ID, v, old.UpdatedAt)
	require.NoError(t, err)
	require.True(t, changed)
	got := read()
	require.Equal(t, before.Schedulable, got.Schedulable)
	require.True(t, service.HasUpstreamCostGuardHold(got.Extra))
	require.Equal(t, "retain", got.Extra["other_policy"])
	persisted := service.UpstreamCostGuardState(got.Extra)
	require.NotNil(t, persisted)
	require.Equal(t, v.Source, persisted.Source)
	require.Equal(t, rate, *persisted.Rate)
	require.True(t, observed.Equal(*persisted.ObservedAt))
	candidates, err := repo.ListUpstreamCostGuardAccounts(ctx, account.ID-1, 1000)
	require.NoError(t, err)
	require.NotEmpty(t, candidates)
	require.Equal(t, account.ID, candidates[0].ID)
	require.Nil(t, candidates[0].Credentials, "sweep must not load credentials")
	// A real manual off remains off through releasing this guard.
	_, err = tx.Client().ExecContext(ctx, "UPDATE accounts SET schedulable=false,updated_at=clock_timestamp() WHERE id=$1", account.ID)
	require.NoError(t, err)
	old.Schedulable = false
	// Stale form and generic extra writes cannot erase the new hold/config.
	old.Name = "unrelated-edit"
	old.Extra[service.UpstreamCostGuardStateExtraKey] = map[string]any{"held": false}
	require.NoError(t, repo.Update(ctx, old))
	require.NoError(t, repo.UpdateExtra(ctx, account.ID, map[string]any{service.UpstreamCostGuardExtraKey: map[string]any{"enabled": false}, service.UpstreamCostGuardStateExtraKey: nil}))
	got = read()
	require.True(t, service.HasUpstreamCostGuardHold(got.Extra))
	require.Equal(t, true, got.Extra[service.UpstreamCostGuardExtraKey].(map[string]any)["enabled"])
	// Explicit disable releases only this guard. A previous worker cannot reapply.
	worker := got
	c.Enabled = false
	changed, err = repo.SaveUpstreamCostGuard(ctx, account.ID, c, got.UpdatedAt)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = repo.ApplyUpstreamCostGuard(ctx, account.ID, v, worker.UpdatedAt)
	require.NoError(t, err)
	require.False(t, changed)
	got = read()
	require.False(t, service.HasUpstreamCostGuardHold(got.Extra))
	require.False(t, got.Schedulable)
	require.Equal(t, "retain", got.Extra["other_policy"])
	// Old form cannot re-enable after revoke.
	c.Enabled = true
	changed, err = repo.SaveUpstreamCostGuard(ctx, account.ID, c, worker.UpdatedAt)
	require.NoError(t, err)
	require.False(t, changed)
}

func TestUpstreamCostGuardScanIndexMigration(t *testing.T) {
	var definition string
	require.NoError(t, integrationDB.QueryRowContext(context.Background(), `SELECT indexdef FROM pg_indexes WHERE schemaname='public' AND indexname='idx_accounts_upstream_cost_guard_scan'`).Scan(&definition))
	require.Contains(t, definition, "WHERE")
	require.Contains(t, definition, "upstream_cost_guard")
	require.Contains(t, definition, "upstream_cost_guard_state")
}

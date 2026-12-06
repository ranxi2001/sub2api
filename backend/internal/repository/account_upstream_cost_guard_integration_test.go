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
	v := service.UpstreamCostGuardVerdict{Held: true, Status: "blocked", Reason: "exceeded_threshold", CheckedAt: time.Now().UTC()}
	changed, err = repo.ApplyUpstreamCostGuard(ctx, account.ID, v, old.UpdatedAt)
	require.NoError(t, err)
	require.True(t, changed)
	got := read()
	require.Equal(t, before.Schedulable, got.Schedulable)
	require.True(t, service.HasUpstreamCostGuardHold(got.Extra))
	require.Equal(t, "retain", got.Extra["other_policy"])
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
	require.Equal(t, before.Schedulable, got.Schedulable)
	require.Equal(t, "retain", got.Extra["other_policy"])
	// Old form cannot re-enable after revoke.
	c.Enabled = true
	changed, err = repo.SaveUpstreamCostGuard(ctx, account.ID, c, worker.UpdatedAt)
	require.NoError(t, err)
	require.False(t, changed)
}

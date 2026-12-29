//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestProfitReconciliationDayReplacement(t *testing.T) {
	f := newChannelOperationsFixture(t)
	ctx := context.Background()
	s := service.NewChannelService(f.repo, nil, nil, nil, nil)
	start := time.Date(2023, 4, 3, 0, 0, 0, 0, service.ProfitConsumptionLocation())
	end := start.AddDate(0, 0, 1)
	var pid, cid int64
	require.NoError(t, integrationDB.QueryRow(`INSERT INTO mature_providers(name,site_type,base_url,notes,last_error,metrics,status,observed_at) VALUES('Fixture','sub2api','https://reconcile.invalid','','','{}','connected',clock_timestamp()) RETURNING id`).Scan(&pid))
	require.NoError(t, integrationDB.QueryRow(`SELECT channel_id FROM provider_profit_links WHERE provider_id=$1`, pid).Scan(&cid))
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`DELETE FROM profit_reconciliation_runs WHERE day=$1`, start.Format(time.DateOnly))
		_, _ = integrationDB.Exec(`DELETE FROM mature_providers WHERE id=$1`, pid)
	})
	ids := []int64{f.account, f.outsider}
	bindings, err := f.repo.ReadUpstreamChannelBindings(ctx, ids)
	require.NoError(t, err)
	_, err = f.repo.BindUpstreamChannelAccounts(ctx, service.UpstreamChannelBindingsMutation{ChannelID: cid, Bindings: bindings, Confirm: true})
	require.NoError(t, err)
	for i, id := range ids {
		_, err = integrationDB.Exec(`UPDATE accounts SET extra='{"cost_multiplier":2}' WHERE id=$1`, id)
		require.NoError(t, err)
		_, err = integrationDB.Exec(`INSERT INTO usage_logs(user_id,api_key_id,group_id,account_id,model,total_cost,actual_cost,account_rate_multiplier,account_stats_cost,created_at) VALUES ($1,$2,$3,$4,'fixture',5,4,2,$5,$6)`, f.user, f.key, f.group, id, 2+i, start)
		require.NoError(t, err)
	}
	require.NoError(t, s.SetReconciliationEnabled(ctx, true))
	t.Cleanup(func() { _ = s.SetReconciliationEnabled(ctx, false) })
	run := func(auto bool) []service.ReconciliationRow {
		require.NoError(t, s.RunReconciliation(ctx, start, auto, nil))
		out, err := s.Reconciliation(ctx, start)
		require.NoError(t, err)
		require.NotNil(t, out.ComputedAt)
		require.Len(t, out.Rows, 4)
		return out.Rows
	}
	rows := run(false)
	require.Equal(t, "negative", rows[0].Status)
	require.Equal(t, 10., rows[0].Cost)
	require.Equal(t, "unavailable", rows[3].Status)
	amount := 10.3
	require.NoError(t, f.repo.SaveProviderSpend(ctx, service.ProviderSpendSnapshot{ProviderID: pid, From: start, Until: end, Amount: &amount, Currency: "USD", Source: "fixture"}))
	for i := 1; i <= 3; i++ {
		prior := start.AddDate(0, 0, -i)
		value := 2.
		require.NoError(t, f.repo.SaveProviderSpend(ctx, service.ProviderSpendSnapshot{ProviderID: pid, From: prior, Until: prior.AddDate(0, 0, 1), Amount: &value, Currency: "USD", Source: "fixture"}))
	}
	require.Equal(t, "unavailable", run(true)[3].Status)
	w := run(false)[3]
	require.Equal(t, "mismatch", w.Status)
	require.Equal(t, 2., *w.Declared)
	require.True(t, *w.Burn)
}

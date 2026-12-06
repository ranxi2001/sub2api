//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountListStatsRollupAndBoundaries(t *testing.T) {
	f := newChannelOperationsFixture(t)
	ctx := context.Background()
	from := time.Date(2001, 1, 2, 0, 0, 0, 0, time.UTC)
	until := from.Add(6 * time.Minute)
	for _, v := range []struct {
		id string
		at time.Time
	}{{"list-closed", from.Add(time.Minute)}, {"list-tail", from.Add(5 * time.Minute)}, {"list-excluded", until}} {
		_, err := integrationDB.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,request_id,model,input_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier,created_at) VALUES($1,$2,$3,$4,'fixture',100,50,10,4,0.5,$5)`, f.user, f.key, f.account, v.id, v.at)
		require.NoError(t, err)
	}
	repo := newUsageLogRepositoryWithSQL(nil, integrationDB)
	_, err := repo.GetAccountListStatsBatch(ctx, []int64{f.account}, from, until)
	require.ErrorIs(t, err, service.ErrAccountUsageBuilding)
	// Only the complete old bucket is summarized; the last minute stays raw.
	_, err = integrationDB.Exec(`INSERT INTO account_usage_financial_rollups(bucket,account_id,model,public_model,requests,tokens,standard_charge,user_charge,account_charge,duration_sum,duration_count) VALUES($1,$2,'fixture','fixture',1,100,50,10,2,0,0)`, from, f.account)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`DELETE FROM account_usage_financial_pending WHERE bucket=$1`, from)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`DELETE FROM account_usage_financial_rollups WHERE account_id=$1`, f.account)
	})
	got, err := repo.GetAccountListStatsBatch(ctx, []int64{f.account, f.outsider}, from, until)
	require.NoError(t, err)
	require.Equal(t, int64(2), got[f.account].Requests)
	require.Equal(t, int64(200), got[f.account].Tokens)
	require.InDelta(t, 4, got[f.account].Cost, 1e-9)
	require.InDelta(t, 20, got[f.account].UserCost, 1e-9)
	require.Zero(t, got[f.outsider].Requests)
	// Late edits dirty the old bucket. Never return the old aggregate or scan
	// all raw history while the aggregation worker catches up.
	_, err = integrationDB.Exec(`UPDATE usage_logs SET actual_cost=12 WHERE account_id=$1 AND request_id='list-closed'`, f.account)
	require.NoError(t, err)
	_, err = repo.GetAccountListStatsBatch(ctx, []int64{f.account}, from, until)
	require.ErrorIs(t, err, service.ErrAccountUsageBuilding)
}

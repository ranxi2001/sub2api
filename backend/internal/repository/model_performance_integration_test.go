//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/upstreamstats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestModelPerformanceReadsOneModelAndCapsHeavyUsers(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	repo := newUsageLogRepositoryWithSQL(client, tx)
	suffix := uuid.NewString()
	account := mustCreateAccount(t, client, &service.Account{Name: "scope-" + suffix, Platform: service.PlatformOpenAI})
	other := mustCreateAccount(t, client, &service.Account{Name: "scope-other-" + suffix, Platform: service.PlatformOpenAI})
	now := time.Now().UTC().Truncate(time.Second)
	requests := 0
	use := func(user, key int64, count int, model, requested string, ttft, cached int, at time.Time) {
		t.Helper()
		for range count {
			requests++
			duration := 10000
			_, err := repo.Create(ctx, &service.UsageLog{UserID: user, APIKeyID: key, AccountID: account.ID, RequestID: fmt.Sprintf("%s-%d", suffix, requests),
				Model: model, RequestedModel: requested, InputTokens: 100 - cached, CacheReadTokens: cached, OutputTokens: 100,
				Stream: true, FirstTokenMs: &ttft, DurationMs: &duration, CreatedAt: at})
			require.NoError(t, err)
		}
	}
	member := func(name string) (int64, int64) {
		user := mustCreateUser(t, client, &service.User{Email: name + "-" + suffix + "@test.invalid"})
		return user.ID, mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: name + "-" + suffix, Name: name}).ID
	}
	heavy, heavyKey := member("heavy")
	light, lightKey := member("light")
	recent := now.Add(-time.Minute)
	use(heavy, heavyKey, 100, "luna-upstream", "luna", 100, 100, recent)
	use(heavy, heavyKey, 60, "astra-upstream", "astra", 1000, 0, recent)
	use(light, lightKey, 20, "astra-upstream", "astra", 5000, 50, recent)
	use(light, lightKey, 1, "legacy", "", 700, 0, recent) // stored before requested_model existed
	use(light, lightKey, 5, "astra-upstream", "astra", 90000, 0, now.Add(-2*time.Hour))

	read := func(model string) service.AccountPerformance {
		t.Helper()
		got, err := readModelPerformance(ctx, tx, []int64{account.ID, other.ID}, model, 10, now)
		require.NoError(t, err)
		require.Len(t, got, 2)
		require.Nil(t, got[other.ID].AvgTTFTMs)
		return got[account.ID]
	}
	astra := read("astra")
	require.Equal(t, 80, astra.TTFTSamples, "every request in the window counts as a sample")
	require.Equal(t, 80, astra.TPSSamples)
	require.InDelta(t, 3000, *astra.AvgTTFTMs, 1e-6, "but 60 requests of one user weigh as much as 20 of another")
	require.InDelta(t, 10, *astra.AvgTPS, 1e-6)
	require.InDelta(t, 25, *astra.AvgCachePercent, 1e-6)
	// Two user means (0,50) and (1000,5000), independent of the 20-request cap.
	require.InDelta(t, 47.5, *astra.CacheP95Percent, 1e-6)
	require.InDelta(t, 2000, *astra.P25TTFTMs, 1e-6)
	require.Nil(t, read("sol").CacheP95Percent)
	require.Nil(t, read("sol").P25TTFTMs)
	luna := read("luna")
	require.Equal(t, 100, luna.TTFTSamples)
	require.InDelta(t, 100, *luna.AvgTTFTMs, 1e-6)
	require.InDelta(t, 700, *read("legacy").AvgTTFTMs, 1e-6)
	require.Nil(t, read("sol").AvgTTFTMs)
	require.Zero(t, read("sol").TTFTSamples)

	whole, err := readAccountPerformance(ctx, tx, []int64{account.ID}, now)
	require.NoError(t, err)
	require.InDelta(t, (10000.0+1000)/181, *whole[account.ID].AvgCachePercent, 1e-6)
	require.InDelta(t, (1000.0/21)*0.05+62.5*0.95, *whole[account.ID].CacheP95Percent, 1e-6)
	require.InDelta(t, 437.5*0.75+0.25*100700.0/21, *whole[account.ID].P25TTFTMs, 1e-6)
	require.Equal(t, 181, whole[account.ID].TTFTSamples, "account management still counts all models")
	require.InDelta(t, (100*100+60*1000+20*5000+700)/181.0, *whole[account.ID].AvgTTFTMs, 1e-6)

	// The scheduler picks the scope with the query; without it nothing changes.
	query := service.PrioritySchedulingQuery{AccountIDs: []int64{account.ID}, Model: "astra", UsageSince: now.Add(-time.Hour), UsageUntil: now}
	signals, err := repo.ReadPrioritySchedulingSignals(ctx, query)
	require.NoError(t, err)
	require.Equal(t, 181, signals[account.ID].Performance.TTFTSamples)
	query.PerModel, query.ErrorWindowMinutes = true, 10
	signals, err = repo.ReadPrioritySchedulingSignals(ctx, query)
	require.NoError(t, err)
	require.Equal(t, 80, signals[account.ID].Performance.TTFTSamples)
	require.Equal(t, 80, signals[account.ID].ProfitSamples)
}

func TestModelPerformanceUsesItsOwnErrorWindow(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	account := mustCreateAccount(t, tx.Client(), &service.Account{Name: "scope-errors-" + uuid.NewString(), Platform: service.PlatformOpenAI})
	now := time.Now()
	original := upstreamstats.Default
	upstreamstats.Default = upstreamstats.NewStore(100, now.Add(-2*time.Hour))
	t.Cleanup(func() { upstreamstats.Default = original })
	upstreamstats.Default.RecordModel(account.ID, "astra", 502, now.Add(-30*time.Minute))
	upstreamstats.Default.RecordModel(account.ID, "astra", 200, now.Add(-time.Minute))
	upstreamstats.Default.RecordModel(account.ID, "luna", 502, now.Add(-time.Minute))

	for minutes, want := range map[int][2]int64{10: {0, 1}, 45: {1, 2}, 0: {1, 2}} {
		got, err := readModelPerformance(ctx, tx, []int64{account.ID}, "astra", minutes, now)
		require.NoError(t, err)
		evidence := got[account.ID].UpstreamError
		require.Equal(t, want, [2]int64{evidence.Failures, evidence.Total}, "window %d", minutes)
	}
	whole, err := readAccountPerformance(ctx, tx, []int64{account.ID}, now)
	require.NoError(t, err)
	require.Equal(t, int64(3), whole[account.ID].UpstreamError.Total)
}

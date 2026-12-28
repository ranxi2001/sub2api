package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

func TestScopedAdminStatsRejectUnauthorizedAccountBeforeQuery(t *testing.T) {
	ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.stats.read"}, GroupIDs: []int64{1}, AccountTypes: []string{AccountTypeOAuth}}}}})
	svc := &AccountUsageService{accountRepo: &stubOpenAIAccountRepo{accounts: []Account{
		{ID: 1, Type: AccountTypeOAuth, GroupIDs: []int64{1}},
		{ID: 2, Type: AccountTypeOAuth, GroupIDs: []int64{2}},
	}}}
	_, err := svc.GetTodayStatsBatch(ctx, []int64{1, 2})
	require.ErrorContains(t, err, "SCOPED_ACCOUNT_NOT_FOUND")
	_, err = svc.GetTodayStats(ctx, 2)
	require.ErrorContains(t, err, "SCOPED_ACCOUNT_NOT_FOUND")
	_, err = svc.GetAccountUsageStats(ctx, 2, time.Time{}, time.Now())
	require.ErrorContains(t, err, "SCOPED_ACCOUNT_NOT_FOUND")
}

type todayStatsWindowRepoStub struct {
	usageBatchLogRepoStub
	today    map[int64]*usagestats.AccountStats
	lifetime map[int64]*usagestats.AccountStats
}

func (r *todayStatsWindowRepoStub) GetAccountTodayStats(_ context.Context, accountID int64) (*usagestats.AccountStats, error) {
	if stats, ok := r.today[accountID]; ok {
		return stats, nil
	}
	return &usagestats.AccountStats{}, nil
}

func (r *todayStatsWindowRepoStub) GetAccountWindowStats(_ context.Context, accountID int64, startTime time.Time) (*usagestats.AccountStats, error) {
	source := r.today
	if startTime.IsZero() {
		source = r.lifetime
	}
	if stats, ok := source[accountID]; ok {
		return stats, nil
	}
	return &usagestats.AccountStats{}, nil
}

func (r *todayStatsWindowRepoStub) GetAccountWindowStatsBatch(_ context.Context, accountIDs []int64, startTime time.Time) (map[int64]*usagestats.AccountStats, error) {
	out := make(map[int64]*usagestats.AccountStats, len(accountIDs))
	for _, id := range accountIDs {
		stats, err := r.GetAccountWindowStats(context.Background(), id, startTime)
		if err != nil {
			return nil, err
		}
		out[id] = stats
	}
	return out, nil
}

func TestGetTodayStatsLegacyReaderDoesNotScanLifetime(t *testing.T) {
	t.Parallel()
	repo := &todayStatsWindowRepoStub{
		today: map[int64]*usagestats.AccountStats{
			3: {Requests: 10, Tokens: 1000, Cost: 1.25, StandardCost: 1.25, UserCost: 1.25},
		},
		lifetime: map[int64]*usagestats.AccountStats{
			3: {Requests: 50, Tokens: 800000000, Cost: 1904.56, StandardCost: 1904.56, UserCost: 1904.56},
		},
	}
	svc := &AccountUsageService{usageLogRepo: repo}

	got, err := svc.GetTodayStats(context.Background(), 3)
	if err != nil {
		t.Fatalf("GetTodayStats: %v", err)
	}
	if got.Tokens != 1000 || got.Cost != 1.25 {
		t.Fatalf("today stats = tokens %d cost %v, want 1000 / 1.25", got.Tokens, got.Cost)
	}
	if got.LifetimeStatus != "unavailable" || got.LifetimeTokens != 0 {
		t.Fatalf("lifetime stats = tokens %d cost %v, want 800000000 / 1904.56", got.LifetimeTokens, got.LifetimeCost)
	}
}

func TestGetTodayStatsBatchLegacyReaderDoesNotScanLifetime(t *testing.T) {
	t.Parallel()
	repo := &todayStatsWindowRepoStub{
		today: map[int64]*usagestats.AccountStats{
			3: {Tokens: 200, Cost: 2},
			8: {Tokens: 0, Cost: 0},
		},
		lifetime: map[int64]*usagestats.AccountStats{
			3: {Tokens: 900, Cost: 9.5},
			8: {Tokens: 12, Cost: 0.4},
		},
	}
	svc := &AccountUsageService{usageLogRepo: repo}

	got, err := svc.GetTodayStatsBatch(context.Background(), []int64{3, 8, 3})
	if err != nil {
		t.Fatalf("GetTodayStatsBatch: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d accounts, want 2", len(got))
	}
	if got[3].Tokens != 200 || got[3].LifetimeStatus != "unavailable" {
		t.Fatalf("account 3 = %+v", got[3])
	}
	if got[8].LifetimeStatus != "unavailable" {
		t.Fatalf("account 8 = %+v", got[8])
	}
}

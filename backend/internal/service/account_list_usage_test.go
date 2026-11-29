package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type listUsageRepo struct {
	usageBatchLogRepoStub
	todayErr        error
	todayStarted    chan struct{}
	todayRelease    chan struct{}
	lifetimeRelease chan struct{}
	todayCalls      atomic.Int32
	lifetimeCalls   atomic.Int32
}

func (r *listUsageRepo) GetAccountListStatsBatch(ctx context.Context, ids []int64, from, until time.Time) (map[int64]*usagestats.AccountStats, error) {
	lifetime := from.Year() == 1970
	if lifetime {
		r.lifetimeCalls.Add(1)
	} else {
		r.todayCalls.Add(1)
		if r.todayStarted != nil {
			select {
			case r.todayStarted <- struct{}{}:
			default:
			}
		}
	}
	block := r.todayRelease
	if lifetime {
		block = r.lifetimeRelease
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if !lifetime && r.todayErr != nil {
		return nil, r.todayErr
	}
	out := map[int64]*usagestats.AccountStats{}
	for _, id := range ids {
		n := int64(5)
		if lifetime {
			n = 50
		}
		out[id] = &usagestats.AccountStats{Requests: n, Tokens: n * 100, Cost: float64(n)}
	}
	return out, nil
}
func TestAccountListStatsLifetimeDoesNotBlockToday(t *testing.T) {
	r := &listUsageRepo{lifetimeRelease: make(chan struct{})}
	s := &AccountUsageService{usageLogRepo: r}
	got, err := s.GetTodayStatsBatch(context.Background(), []int64{1, 2, 1})
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, int64(5), got[1].Requests)
	require.Equal(t, "loading", got[1].LifetimeStatus)
	for i := 0; i < 5; i++ {
		_, err = s.GetTodayStatsBatch(context.Background(), []int64{1, 2})
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool { return r.lifetimeCalls.Load() == 1 }, time.Second, time.Millisecond)
	close(r.lifetimeRelease)
	require.Eventually(t, func() bool { s.listStats.mu.Lock(); defer s.listStats.mu.Unlock(); return !s.listStats.busy }, time.Second, time.Millisecond)
	got, err = s.GetTodayStatsBatch(context.Background(), []int64{1})
	require.NoError(t, err)
	require.Equal(t, "ready", got[1].LifetimeStatus)
	require.Equal(t, int64(5000), got[1].LifetimeTokens)
	require.NotNil(t, got[1].LifetimeUpdatedAt)
}
func TestAccountListStatsFailureNeverBecomesZero(t *testing.T) {
	r := &listUsageRepo{todayErr: errors.New("query timed out")}
	s := &AccountUsageService{usageLogRepo: r}
	got, err := s.GetTodayStatsBatch(context.Background(), []int64{1})
	require.Error(t, err)
	require.Nil(t, got)
	require.Zero(t, r.lifetimeCalls.Load())
}
func TestAccountListStatsWaiterCancellationDoesNotCancelSharedRead(t *testing.T) {
	r := &listUsageRepo{todayStarted: make(chan struct{}, 1), todayRelease: make(chan struct{})}
	s := &AccountUsageService{usageLogRepo: r}
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() { _, err := s.GetTodayStatsBatch(ctx, []int64{2, 1}); first <- err }()
	<-r.todayStarted
	cancel()
	require.ErrorIs(t, <-first, context.Canceled)
	secondCtx, secondCancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer secondCancel()
	_, err := s.GetTodayStatsBatch(secondCtx, []int64{1, 2})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, int32(1), r.todayCalls.Load())
	close(r.todayRelease)
	got, err := s.GetTodayStatsBatch(context.Background(), []int64{1, 2})
	require.NoError(t, err)
	require.Equal(t, int64(5), got[1].Requests)
}
func TestAccountListStatsFailedLifetimeKeepsPreviousValues(t *testing.T) {
	r := &listUsageRepo{}
	s := &AccountUsageService{usageLogRepo: r}
	old := time.Now().Add(-2 * time.Minute)
	s.listStats.lifetime = map[int64]accountLifetimeEntry{1: {stats: &usagestats.AccountStats{Tokens: 12, Cost: 2}, asOf: old, failed: true, retryAt: time.Now().Add(time.Minute)}}
	got, err := s.GetTodayStatsBatch(context.Background(), []int64{1})
	require.NoError(t, err)
	require.Equal(t, "stale", got[1].LifetimeStatus)
	require.Equal(t, int64(12), got[1].LifetimeTokens)
	require.Zero(t, r.lifetimeCalls.Load())
}

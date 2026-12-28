package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type settlementPollStore struct {
	UsageBillingRepository
	balanceSettlementStore
	calls chan time.Time
	n     int
}

func (*settlementPollStore) EnableBalanceMerge(BalanceMergeScope) {}
func (*settlementPollStore) PendingBalanceUsers(context.Context) ([]int64, error) {
	return []int64{1}, nil
}
func (s *settlementPollStore) FlushBalanceSettlements(context.Context) (BalanceSettlementBatch, error) {
	s.n++
	s.calls <- time.Now()
	switch s.n {
	case 1:
		return BalanceSettlementBatch{Selected: BalanceSettlementBatchSize}, nil
	case 2:
		return BalanceSettlementBatch{Selected: BalanceSettlementBatchSize, Deferred: BalanceSettlementBatchSize}, nil
	case 3:
		return BalanceSettlementBatch{}, errors.New("retry write failed")
	default:
		return BalanceSettlementBatch{}, nil
	}
}

func TestBalanceSettlementWorkerBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		store := &settlementPollStore{calls: make(chan time.Time, 8)}
		pool := &UsageRecordWorkerPool{}
		pool.startBalanceSettlements(ctx, &config.Config{}, store, &BillingCacheService{}, nil)
		first, second, third, fourth, fifth := <-store.calls, <-store.calls, <-store.calls, <-store.calls, <-store.calls
		cancel()
		pool.lifecycleWg.Wait()
		require.Equal(t, first, second, "drain successful full batches immediately")
		require.GreaterOrEqual(t, third.Sub(second), balanceSettlementPoll)
		require.Less(t, third.Sub(second), 2*balanceSettlementPoll)
		require.GreaterOrEqual(t, fourth.Sub(third), 2*balanceSettlementPoll)
		require.Less(t, fourth.Sub(third), 4*balanceSettlementPoll)
		require.LessOrEqual(t, fifth.Sub(fourth), balanceSettlementPoll, "resume normal polling after success")
	})
}

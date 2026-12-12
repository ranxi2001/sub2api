package service

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/singleflight"
)

const BalanceSettlementBatchSize = 256
const balanceSettlementPoll = 250 * time.Millisecond

type BalanceSettlementBatch struct {
	Results            []BalanceSettlementResult
	Selected, Deferred int
	OldestAgeSeconds   float64
}

type BalanceSettlementResult struct {
	UserID             int64
	Amount, NewBalance float64
	Notify             bool
	LastKey            UsageBillingEventKey
}

type balanceSettlementStore interface {
	EnableBalanceMerge(map[int64]bool)
	PendingBalanceUsers(context.Context) ([]int64, error)
	FlushBalanceForCredit(context.Context, int64) (BalanceSettlementBatch, error)
	EffectiveBillingBalance(context.Context, int64) (float64, error)
	FlushBalanceSettlements(context.Context) (BalanceSettlementBatch, error)
}

type balanceSettlements struct {
	users  atomic.Pointer[map[int64]bool]
	store  balanceSettlementStore
	credit singleflight.Group
}

func (b *balanceSettlements) hasUser(userID int64) bool {
	users := b.users.Load()
	return users != nil && (*users)[userID]
}

func (b *balanceSettlements) setUsers(users map[int64]bool) {
	if users == nil {
		users = map[int64]bool{}
	}
	b.users.Store(&users)
}

// Only the pool that owns a consumer enables the write path. A configured list
// with the switch off is drain-only, including on a restart. The switch and
// allowlist hot-reload from admin settings (DB overrides config.yaml), so the
// consumer always starts when the store is available.
func (p *UsageRecordWorkerPool) startBalanceSettlements(ctx context.Context, cfg *config.Config, billing UsageBillingRepository, cache *BillingCacheService, settings *SettingService) {
	if cfg == nil {
		return
	}
	if lanes, ok := billing.(*upstreamUsageBillingLanes); ok {
		billing = lanes.repo
	}
	store, ok := billing.(balanceSettlementStore)
	if !ok || cache == nil {
		if cfg.Billing.BalanceMergeSettlementEnabled {
			slog.Error("billing balance merge unavailable, keeping synchronous settlement")
		}
		return
	}
	settlements := &balanceSettlements{store: store}
	cache.settlements = settlements

	refresh := func() {
		enabledFlag := cfg.Billing.BalanceMergeSettlementEnabled
		ids := cfg.Billing.BalanceMergeSettlementUserIDs
		if settings != nil {
			readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			enabledFlag, ids = settings.GetBalanceMergeSettlement(readCtx)
			cancel()
		}
		users := make(map[int64]bool)
		for _, id := range ids {
			users[id] = true
		}
		enabled := make(map[int64]bool)
		if enabledFlag {
			for id := range users {
				enabled[id] = true
			}
		}
		scan, cancel := context.WithTimeout(ctx, 3*time.Second)
		pending, err := store.PendingBalanceUsers(scan)
		cancel()
		if err != nil {
			slog.Warn("billing pending wallet scan failed", "error_type", fmt.Sprintf("%T", err))
		}
		for _, id := range pending {
			if !users[id] {
				// Drain-only: pending users stay in admission/drain scope but
				// never opt back into new queue writes.
				users[id] = true
			}
		}
		settlements.setUsers(users)
		store.EnableBalanceMerge(enabled)
	}
	refresh()
	p.lifecycleWg.Add(1)
	go func() {
		defer p.lifecycleWg.Done()
		timer := time.NewTimer(0)
		defer timer.Stop()
		var lastWarning time.Time
		var lastRefresh time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if time.Since(lastRefresh) >= 5*time.Second {
					lastRefresh = time.Now()
					refresh()
				}
				if users := settlements.users.Load(); users == nil || len(*users) == 0 {
					timer.Reset(time.Second)
					continue
				}
				cycle, cancel := context.WithTimeout(ctx, 4*time.Second)
				started := time.Now()
				batch, err := store.FlushBalanceSettlements(cycle)
				duration := time.Since(started)
				// Align polling across gateways. The transaction lock elects one
				// writer per overlapping poll, without a long-lived SQL connection.
				next := time.Now().Truncate(balanceSettlementPoll).Add(balanceSettlementPoll)
				if err == nil && batch.Selected == BalanceSettlementBatchSize {
					// Drain immediately. Never switch every hot request to a synchronous debit.
					next = time.Now()
				}
				if ctx.Err() == nil && time.Since(lastWarning) >= 10*time.Second {
					if err != nil {
						// Driver messages can contain row values. Keep payloads out of logs.
						slog.Error("billing balance settlement transaction failed", "error_type", fmt.Sprintf("%T", err))
						lastWarning = time.Now()
					} else if batch.Deferred > 0 || batch.OldestAgeSeconds >= 5 || duration >= balanceSettlementPoll {
						slog.Warn("billing balance settlement lag", "deferred", batch.Deferred, "age_seconds", batch.OldestAgeSeconds, "selected", batch.Selected, "duration_ms", duration.Milliseconds())
						lastWarning = time.Now()
					}
				}
				for _, result := range batch.Results {
					cache.afterBalanceSettlement(cycle, result)
				}
				cancel()
				timer.Reset(time.Until(next))
			}
		}
	}()
}

// These post-commit actions are best effort. A cache or notification failure
// cannot re-enqueue a monetary event.
func (s *BillingCacheService) afterBalanceSettlement(ctx context.Context, result BalanceSettlementResult) {
	_ = s.InvalidateUserBalance(ctx, result.UserID)
	notifier, ok := s.balanceRejectionNotifier.(*BalanceNotifyService)
	if !result.Notify || !ok || notifier == nil || s.userRepo == nil {
		return
	}
	user, err := s.userRepo.GetByID(ctx, result.UserID)
	if err != nil {
		return
	}
	key := balanceNotifyDeductionKey(result.LastKey.APIKeyID, result.LastKey.RequestID)
	notifier.CheckBalanceAfterDeductionWithKey(ctx, user, result.NewBalance+result.Amount, result.Amount, key)
}

// On low effective balance only, give an enabled wallet a chance to settle
// and issue real credit before the ordinary key/epoch/cap admission check.
// Coalesce concurrent checks and leave a busy worker or poison row alone.
func (s *BillingCacheService) settleBeforeCredit(ctx context.Context, userID int64) {
	_, _, _ = s.settlements.credit.Do(fmt.Sprint(userID), func() (any, error) {
		cycle, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		batch, err := s.settlements.store.FlushBalanceForCredit(cycle, userID)
		if err != nil {
			slog.Warn("billing credit settlement deferred to worker", "error_type", fmt.Sprintf("%T", err))
			return nil, nil
		}
		for _, result := range batch.Results {
			s.afterBalanceSettlement(cycle, result)
		}
		return nil, nil
	})
}

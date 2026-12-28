package service

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/singleflight"
)

const BalanceSettlementBatchSize = 64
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

// BalanceMergeScope is immutable once published. Its zero value matches no wallets.
type BalanceMergeScope struct {
	All   bool
	Users map[int64]bool
}

func (s BalanceMergeScope) Includes(id int64) bool {
	return id > 0 && (s.All || s.Users[id])
}

type balanceSettlementStore interface {
	EnableBalanceMerge(BalanceMergeScope)
	PendingBalanceUsers(context.Context) ([]int64, error)
	FlushBalanceForCredit(context.Context, int64) (BalanceSettlementBatch, error)
	EffectiveBillingBalance(context.Context, int64) (float64, error)
	FlushBalanceSettlements(context.Context) (BalanceSettlementBatch, error)
}

type balanceSettlements struct {
	users   atomic.Pointer[BalanceMergeScope]
	unknown atomic.Bool
	store   balanceSettlementStore
	credit  singleflight.Group
}

// Until discovery succeeds, every personal wallet reads the authoritative
// balance less pending debits. A failed scan is never an empty queue.
func (b *balanceSettlements) tracks(id int64) bool {
	if b == nil || id <= 0 {
		return false
	}
	users := b.users.Load()
	return b.unknown.Load() || users == nil || users.Includes(id)
}

// Refresh is called by a single worker. Keep previously observed wallets on
// authoritative reads for the process lifetime: a request that sampled an old
// write allowlist may still commit after a successful empty pending scan.
func (b *balanceSettlements) refresh(ctx context.Context, cfg *config.Config, settings *SettingService) (active bool, retry bool) {
	read, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	enabled, ids := cfg.Billing.BalanceMergeSettlementEnabled, cfg.Billing.BalanceMergeSettlementUserIDs
	var err error
	if settings != nil {
		enabled, ids, err = settings.GetBalanceMergeSettlement(read)
		if err != nil {
			slog.Warn("billing balance settings read failed; retaining current write policy", "error_type", fmt.Sprintf("%T", err))
			// A consumer must keep draining even if settings are unreadable.
			return true, true
		}
	}
	pending, scanErr := b.store.PendingBalanceUsers(read)
	if scanErr != nil {
		b.unknown.Store(true)
		slog.Warn("billing pending wallet scan failed, retrying", "error_type", fmt.Sprintf("%T", scanErr))
	}
	writes := BalanceMergeScope{All: enabled && len(ids) == 0}
	if enabled && len(ids) > 0 {
		writes.Users = make(map[int64]bool, len(ids))
		for _, id := range ids {
			writes.Users[id] = true
		}
	}
	old := b.users.Load()
	tracked := BalanceMergeScope{All: writes.All || (old != nil && old.All)}
	if !tracked.All {
		tracked.Users = make(map[int64]bool)
		if old != nil {
			maps.Copy(tracked.Users, old.Users)
		}
		for _, id := range pending {
			tracked.Users[id] = true
		}
		for _, id := range ids {
			tracked.Users[id] = true
		}
	}
	b.users.Store(&tracked)
	b.unknown.Store(scanErr != nil)
	b.store.EnableBalanceMerge(writes)
	return scanErr != nil || len(pending) > 0 || enabled, scanErr != nil
}

// Only the pool that owns a consumer enables the write path. A configured list
// with the switch off is drain-only, including on a restart.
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
	b := &balanceSettlements{store: store}
	cache.settlements = b
	active, retry := b.refresh(ctx, cfg, settings)
	p.lifecycleWg.Add(1)
	go func() {
		defer p.lifecycleWg.Done()
		delay := 5 * time.Second
		if retry {
			delay = time.Second
		}
		nextRefresh := time.Now().Add(delay)
		timer := time.NewTimer(0)
		defer timer.Stop()
		var lastWarning time.Time
		var backoff time.Duration
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if !time.Now().Before(nextRefresh) {
					active, retry = b.refresh(ctx, cfg, settings)
					if retry {
						delay = min(5*time.Second, delay*2)
					} else {
						delay = 5 * time.Second
					}
					nextRefresh = time.Now().Add(delay)
				}
				if !active {
					timer.Reset(time.Until(nextRefresh))
					continue
				}
				cycle, cancel := context.WithTimeout(ctx, 4*time.Second)
				started := time.Now()
				batch, err := store.FlushBalanceSettlements(cycle)
				duration := time.Since(started)
				// Align polling across gateways. The transaction lock elects one
				// writer per overlapping poll, without a long-lived SQL connection.
				next := time.Now().Truncate(balanceSettlementPoll).Add(balanceSettlementPoll)
				if err != nil || batch.Deferred > 0 {
					// Sleep outside the transaction. Skip at least one poll and
					// desynchronize gateways even if the retry write rolled back.
					if backoff == 0 {
						backoff = balanceSettlementPoll
					} else {
						backoff = min(2*time.Second, 2*backoff)
					}
					next = time.Now().Add(backoff + rand.N(backoff))
				} else {
					backoff = 0
					if batch.Selected == BalanceSettlementBatchSize {
						// Drain immediately. Never switch every hot request to a synchronous debit.
						next = time.Now()
					}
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

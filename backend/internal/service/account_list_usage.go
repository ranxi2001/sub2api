package service

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"golang.org/x/sync/singleflight"
)

type accountListStatsReader interface {
	GetAccountListStatsBatch(context.Context, []int64, time.Time, time.Time) (map[int64]*usagestats.AccountStats, error)
}
type accountLifetimeEntry struct {
	stats   *usagestats.AccountStats
	asOf    time.Time
	retryAt time.Time
	failed  bool
}
type accountListStatsCache struct {
	flight   singleflight.Group
	mu       sync.Mutex
	lifetime map[int64]accountLifetimeEntry
	busy     bool
}

func (s *AccountUsageService) GetTodayStatsBatch(ctx context.Context, ids []int64) (map[int64]*WindowStats, error) {
	if adminaccess.RestrictedFromContext(ctx) != nil {
		if len(ids) > 100 {
			return nil, fmt.Errorf("账户数量超过限制")
		}
		for _, id := range ids {
			if err := scopedAccountIDAccess(ctx, s.accountRepo, id, "accounts.stats.read", false); err != nil {
				return nil, err
			}
		}
	}
	if len(ids) > 1000 {
		return nil, fmt.Errorf("too many account statistics IDs (maximum 1000)")
	}
	unique := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			unique = append(unique, id)
			seen[id] = true
		}
	}
	if len(unique) == 0 {
		return map[int64]*WindowStats{}, nil
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i] < unique[j] })
	from := timezone.Today()
	key := fmt.Sprintf("%s:%v", from.Format(time.RFC3339), unique)
	// Each waiter may cancel independently; shared work is bounded to six seconds.
	done := s.listStats.flight.DoChan(key, func() (any, error) {
		queryCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		now := timezone.Now()
		var values map[int64]*usagestats.AccountStats
		var err error
		if reader, ok := s.usageLogRepo.(accountListStatsReader); ok {
			values, err = reader.GetAccountListStatsBatch(queryCtx, unique, from, now)
		} else if reader, ok := s.usageLogRepo.(accountWindowStatsBatchReader); ok {
			values, err = reader.GetAccountWindowStatsBatch(queryCtx, unique, from)
		} else {
			// Alternate repositories get only bounded today's reads; never lifetime scans.
			values = map[int64]*usagestats.AccountStats{}
			for _, id := range unique {
				values[id], err = s.usageLogRepo.GetAccountTodayStats(queryCtx, id)
				if err != nil {
					break
				}
			}
		}
		if err != nil {
			return nil, err
		}
		result := make(map[int64]*WindowStats, len(unique))
		for _, id := range unique {
			if values[id] == nil {
				return nil, fmt.Errorf("account statistics incomplete")
			}
			result[id] = windowStatsFromAccountStats(values[id])
			result[id].UpdatedAt = &now
		}
		s.attachTodayUpstreamErrors(queryCtx, result, unique)
		s.attachCachedLifetime(result, unique, now)
		return result, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-done:
		if res.Err != nil {
			return nil, res.Err
		}
		stats, ok := res.Val.(map[int64]*WindowStats)
		if !ok {
			return nil, fmt.Errorf("invalid account statistics result")
		}
		return stats, nil
	}
}

// One background batch per service, at most 2000 cached accounts. Failed reads
// retain previous totals and back off; a cache miss never blocks today's data.
func (s *AccountUsageService) attachCachedLifetime(result map[int64]*WindowStats, ids []int64, now time.Time) {
	reader, ok := s.usageLogRepo.(accountListStatsReader)
	c := &s.listStats
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lifetime == nil {
		c.lifetime = map[int64]accountLifetimeEntry{}
	}
	pending := []int64{}
	for _, id := range ids {
		entry := c.lifetime[id]
		ws := result[id]
		ws.LifetimeStatus = "loading"
		if !ok {
			ws.LifetimeStatus = "unavailable"
			continue
		}
		if entry.stats != nil {
			attachLifetimeStats(ws, entry.stats)
			asOf := entry.asOf
			ws.LifetimeUpdatedAt = &asOf
			ws.LifetimeStatus = "ready"
			if now.Sub(entry.asOf) >= time.Minute || entry.failed {
				ws.LifetimeStatus = "stale"
			}
		} else if entry.failed {
			ws.LifetimeStatus = "unavailable"
		}
		if !now.Before(entry.retryAt) && (entry.stats == nil || now.Sub(entry.asOf) >= time.Minute) {
			pending = append(pending, id)
		}
	}
	if !ok || c.busy || len(pending) == 0 {
		return
	}
	c.busy = true
	go func() {
		queryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		asOf := timezone.Now()
		totals, err := reader.GetAccountListStatsBatch(queryCtx, pending, time.Unix(0, 0).UTC(), asOf)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.busy = false
		for _, id := range pending {
			entry := c.lifetime[id]
			entry.failed = err != nil || totals[id] == nil
			if !entry.failed {
				v := *totals[id]
				entry.stats = &v
				entry.asOf = asOf
			}
			entry.retryAt = time.Now().Add(30 * time.Second)
			if len(c.lifetime) >= 2000 {
				for key := range c.lifetime {
					if !seenAccount(pending, key) {
						delete(c.lifetime, key)
						break
					}
				}
			}
			c.lifetime[id] = entry
		}
	}()
}
func seenAccount(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

package service

import (
	"context"
	"sort"
	"sync"
	"time"
)

const (
	userDisplayFresh     = 15 * time.Second
	userDisplayMaxAge    = time.Minute
	userDisplayRetry     = 5 * time.Second
	userDisplayCapacity  = 4096
	userDisplayBatchSize = 250
)

// UserDisplayMetric is an observation, never an admission/limiter authority.
// Nil means unknown. A retained failed sample keeps its original timestamp.
type UserDisplayMetric struct {
	Value     *int       `json:"value"`
	SampledAt *time.Time `json:"sampled_at"`
	Stale     bool       `json:"stale"`
}
type UserDisplaySnapshot struct {
	Concurrency UserDisplayMetric `json:"concurrency"`
	RPM         UserDisplayMetric `json:"rpm"`
	Refreshing  bool              `json:"refreshing"`
}
type userDisplayEntry struct {
	snapshot  UserDisplaySnapshot
	attempted time.Time
	touched   time.Time
}
type UserDisplayReader func(context.Context, []int64) (map[int64]int, error)

// UserDisplayCache is per process and bounded. Requests only read memory and
// schedule work; cold/expired samples never make a list wait on Redis or SQL.
// At most two batches run, with no unbounded queue or per-user goroutine.
type UserDisplayCache struct {
	mu      sync.Mutex
	entries map[int64]*userDisplayEntry
	readers [2]UserDisplayReader
	active  int
	now     func() time.Time
	timeout time.Duration
}

func NewUserDisplayCache(concurrency, rpm UserDisplayReader) *UserDisplayCache {
	return &UserDisplayCache{entries: make(map[int64]*userDisplayEntry), readers: [2]UserDisplayReader{concurrency, rpm}, now: time.Now, timeout: 2 * time.Second}
}
func displayMetricAt(metric UserDisplayMetric, now time.Time, rpm bool) UserDisplayMetric {
	if metric.SampledAt == nil || now.Sub(*metric.SampledAt) >= userDisplayMaxAge {
		return UserDisplayMetric{}
	}
	metric.Stale = now.Sub(*metric.SampledAt) >= userDisplayFresh || (rpm && metric.SampledAt.Unix()/60 != now.Unix()/60)
	// Return owned values, so callers cannot mutate the shared cache.
	if metric.Value != nil {
		n := *metric.Value
		metric.Value = &n
	}
	at := *metric.SampledAt
	metric.SampledAt = &at
	return metric
}

// Read refreshes only when requested by the visible metrics endpoint. List
// requests use refresh=false, including when the metrics column is hidden.
func (s *UserDisplayCache) Read(ids []int64, refresh bool) map[int64]UserDisplaySnapshot {
	out := make(map[int64]UserDisplaySnapshot, len(ids))
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if refresh && len(s.entries) >= userDisplayCapacity {
		for id, entry := range s.entries {
			if !entry.snapshot.Refreshing && now.Sub(entry.touched) >= userDisplayMaxAge {
				delete(s.entries, id)
			}
		}
	}
	var pending []int64
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, seen := out[id]; seen {
			continue
		}
		entry := s.entries[id]
		if entry == nil && refresh && len(s.entries) < userDisplayCapacity {
			entry = &userDisplayEntry{}
			s.entries[id] = entry
		}
		if entry == nil {
			out[id] = UserDisplaySnapshot{}
			continue
		}
		entry.touched = now
		snapshot := entry.snapshot
		snapshot.Concurrency = displayMetricAt(snapshot.Concurrency, now, false)
		snapshot.RPM = displayMetricAt(snapshot.RPM, now, true)
		if refresh && !snapshot.Refreshing && now.Sub(entry.attempted) >= userDisplayRetry &&
			(snapshot.Concurrency.Value == nil || snapshot.Concurrency.Stale || snapshot.RPM.Value == nil || snapshot.RPM.Stale) {
			pending = append(pending, id)
		}
		out[id] = snapshot
	}
	sort.SliceStable(pending, func(i, j int) bool { return s.entries[pending[i]].attempted.Before(s.entries[pending[j]].attempted) })
	for len(pending) > 0 && s.active < 2 {
		count := min(len(pending), userDisplayBatchSize)
		batch := append([]int64(nil), pending[:count]...)
		pending = pending[count:]
		for _, id := range batch {
			s.entries[id].snapshot.Refreshing = true
			s.entries[id].attempted = now
			snapshot := out[id]
			snapshot.Refreshing = true
			out[id] = snapshot
		}
		s.active++
		go s.refresh(batch)
	}
	return out
}
func (s *UserDisplayCache) refresh(ids []int64) {
	// Sampling has its own bounded lifetime; a browser cancellation does not
	// cancel a shared refresh needed by another administrator.
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	defer func() {
		s.mu.Lock()
		s.active--
		for _, id := range ids {
			s.entries[id].snapshot.Refreshing = false
		}
		s.mu.Unlock()
	}()
	// Independent deadlines let RPM succeed even if concurrency is unavailable.
	var wg sync.WaitGroup
	for index, reader := range s.readers {
		if reader == nil {
			continue
		}
		wg.Add(1)
		go func(index int, reader UserDisplayReader) {
			defer wg.Done()
			started := s.now()
			values, err := reader(ctx, ids)
			if err != nil || ctx.Err() != nil {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, id := range ids {
				value, ok := values[id]
				if !ok || value < 0 {
					continue
				}
				metric := UserDisplayMetric{Value: &value, SampledAt: &started}
				if index == 0 {
					s.entries[id].snapshot.Concurrency = metric
				} else {
					s.entries[id].snapshot.RPM = metric
				}
			}
		}(index, reader)
	}
	wg.Wait()
}

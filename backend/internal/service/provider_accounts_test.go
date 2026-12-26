//go:build unit

package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type providerLimitReaderStub struct {
	mu    sync.Mutex
	rows  []ProviderAccountLimit
	err   error
	calls atomic.Int32
}

func (r *providerLimitReaderStub) ListProviderAccountLimits(context.Context) ([]ProviderAccountLimit, error) {
	r.calls.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rows, r.err
}

func (r *providerLimitReaderStub) set(rows []ProviderAccountLimit, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows, r.err = rows, err
}

type providerSlotCacheStub struct {
	ConcurrencyCache
	mu          sync.Mutex
	held        map[int64]map[string]bool
	accountFull bool
	accountErr  error
}

func (c *providerSlotCacheStub) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	return !c.accountFull && c.accountErr == nil, c.accountErr
}

func (c *providerSlotCacheStub) ReleaseAccountSlot(context.Context, int64, string) error { return nil }

func (c *providerSlotCacheStub) GetAccountsLoadBatch(_ context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error) {
	out := map[int64]*AccountLoadInfo{}
	for _, a := range accounts {
		out[a.ID] = &AccountLoadInfo{AccountID: a.ID, LoadRate: 10}
	}
	return out, nil
}

func (c *providerSlotCacheStub) AcquireProviderSlot(_ context.Context, id int64, limit int, request string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held[id] == nil {
		c.held[id] = map[string]bool{}
	}
	if !c.held[id][request] && len(c.held[id]) >= limit {
		return false, nil
	}
	c.held[id][request] = true
	return true, nil
}

func (c *providerSlotCacheStub) ReleaseProviderSlot(_ context.Context, id int64, request string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held[id], request)
	return nil
}

func (c *providerSlotCacheStub) GetProviderLoads(_ context.Context, ids []int64) (map[int64]int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[int64]int{}
	for _, id := range ids {
		out[id] = len(c.held[id])
	}
	return out, nil
}

func newProviderLimitService(rows ...ProviderAccountLimit) (*ConcurrencyService, *providerSlotCacheStub, *providerLimitReaderStub) {
	cache := &providerSlotCacheStub{held: map[int64]map[string]bool{}}
	reader := &providerLimitReaderStub{rows: rows}
	svc := NewConcurrencyService(cache)
	svc.SetProviderLimitReader(reader)
	return svc, cache, reader
}

func providerInUse(t *testing.T, s *ConcurrencyService, id int64) int {
	t.Helper()
	loads, err := s.ProviderLoads(context.Background(), []int64{id})
	require.NoError(t, err)
	return loads[id]
}

func TestProviderLimitIsSharedAcrossAccounts(t *testing.T) {
	s, _, reader := newProviderLimitService(ProviderAccountLimit{1, 9, 3}, ProviderAccountLimit{2, 9, 3})
	ctx := context.Background()
	var releases []func()
	for _, account := range []int64{1, 1, 2} {
		got, err := s.AcquireAccountSlot(ctx, account, 300)
		require.NoError(t, err)
		require.True(t, got.Acquired)
		releases = append(releases, got.ReleaseFunc)
	}
	full, err := s.AcquireAccountSlot(ctx, 2, 300)
	require.NoError(t, err)
	require.False(t, full.Acquired, "account 2 has room, its provider does not")
	outside, err := s.AcquireAccountSlot(ctx, 3, 300)
	require.NoError(t, err)
	require.True(t, outside.Acquired, "accounts without a provider limit are unaffected")
	require.Equal(t, 3, providerInUse(t, s, 9))

	releases[0]()
	releases[0]() // a repeated release must not free another request's slot
	require.Equal(t, 2, providerInUse(t, s, 9))
	again, err := s.AcquireAccountSlot(ctx, 2, 300)
	require.NoError(t, err)
	require.True(t, again.Acquired)
	require.EqualValues(t, 1, reader.calls.Load(), "requests must not query the database")
}

func TestProviderLimitCoversUnlimitedAccounts(t *testing.T) {
	s, _, _ := newProviderLimitService(ProviderAccountLimit{1, 9, 1})
	first, err := s.AcquireAccountSlot(context.Background(), 1, 0)
	require.NoError(t, err)
	require.True(t, first.Acquired)
	second, err := s.AcquireAccountSlot(context.Background(), 1, 0)
	require.NoError(t, err)
	require.False(t, second.Acquired)
	first.ReleaseFunc()
	require.Zero(t, providerInUse(t, s, 9))
}

func TestProviderSlotIsReturnedWhenAccountRefuses(t *testing.T) {
	s, cache, _ := newProviderLimitService(ProviderAccountLimit{1, 9, 5})
	cache.accountFull = true
	got, err := s.AcquireAccountSlot(context.Background(), 1, 1)
	require.NoError(t, err)
	require.False(t, got.Acquired)
	require.Zero(t, providerInUse(t, s, 9))
	cache.accountErr = errors.New("redis down")
	_, err = s.AcquireAccountSlot(context.Background(), 1, 1)
	require.Error(t, err)
	require.Zero(t, providerInUse(t, s, 9))
}

func TestProviderLimitChanges(t *testing.T) {
	s, _, reader := newProviderLimitService(ProviderAccountLimit{1, 9, 1})
	ctx := context.Background()
	held, err := s.AcquireAccountSlot(ctx, 1, 10)
	require.NoError(t, err)
	require.True(t, held.Acquired)

	reader.set([]ProviderAccountLimit{{1, 9, 2}}, nil)
	s.ReloadProviderLimits(ctx)
	raised, err := s.AcquireAccountSlot(ctx, 1, 10)
	require.NoError(t, err)
	require.True(t, raised.Acquired, "a local edit applies to the next request")

	// A database outage keeps the last limits instead of lifting them.
	reader.set(nil, errors.New("database down"))
	s.ReloadProviderLimits(ctx)
	full, err := s.AcquireAccountSlot(ctx, 1, 10)
	require.NoError(t, err)
	require.False(t, full.Acquired)

	// An edit from another node arrives through the periodic refresh.
	reader.set([]ProviderAccountLimit{{1, 9, 3}}, nil)
	old := s.providerLimits.current.Load()
	s.providerLimits.current.Store(&providerLimitSnapshot{loadedAt: time.Now().Add(-time.Minute), accounts: old.accounts})
	require.Eventually(t, func() bool {
		limit, ok, err := s.providerLimits.lookup(ctx, 1)
		return err == nil && ok && limit.Limit == 3
	}, time.Second, 5*time.Millisecond)
}

func TestProviderLoadSteersSchedulers(t *testing.T) {
	s, _, _ := newProviderLimitService(ProviderAccountLimit{1, 9, 2}, ProviderAccountLimit{2, 9, 2})
	ctx := context.Background()
	rates := func() [3]int {
		loads, err := s.GetAccountsLoadBatchFresh(ctx, []AccountWithConcurrency{{ID: 1}, {ID: 2}, {ID: 3}})
		require.NoError(t, err)
		return [3]int{loads[1].LoadRate, loads[2].LoadRate, loads[3].LoadRate}
	}
	require.Equal(t, [3]int{10, 10, 10}, rates(), "an account busier than its provider keeps its own rate")
	first, err := s.AcquireAccountSlot(ctx, 1, 300)
	require.NoError(t, err)
	_, err = s.AcquireAccountSlot(ctx, 1, 300)
	require.NoError(t, err)
	require.Equal(t, [3]int{100, 100, 10}, rates(), "account 2 is idle but cannot take a request")
	first.ReleaseFunc()
	require.Equal(t, [3]int{50, 50, 10}, rates())
}

func TestProviderLimitFailsClosedBeforeFirstLoad(t *testing.T) {
	s, _, reader := newProviderLimitService()
	reader.set(nil, errors.New("database down"))
	_, err := s.AcquireAccountSlot(context.Background(), 1, 10)
	require.ErrorContains(t, err, "provider concurrency limits")
}

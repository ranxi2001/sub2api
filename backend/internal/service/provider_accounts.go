package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// ErrProviderAccountElsewhere stops an import from silently moving an account
// between two upstream logins.
var ErrProviderAccountElsewhere = infraerrors.Conflict("PROVIDER_ACCOUNT_ELSEWHERE", "This key already belongs to an account under another provider")

// ProviderMember is an account that shares its provider's concurrency.
type ProviderMember struct {
	ProviderID   int64                   `json:"-"`
	AccountID    int64                   `json:"id"`
	Name         string                  `json:"name"`
	Platform     string                  `json:"platform"`
	Status       string                  `json:"status"`
	Schedulable  bool                    `json:"schedulable"`
	Concurrency  int                     `json:"concurrency"`
	InUse        int                     `json:"in_use"`
	Priority     int                     `json:"priority"`
	GroupIDs     []int64                 `json:"group_ids"`
	ProviderHeld bool                    `json:"provider_held"`
	Observation  *ProviderKeyObservation `json:"observation,omitempty"`
	KeyID        string                  `json:"key_id,omitempty"`
	RemoteGroup  string                  `json:"remote_group,omitempty"`
}

// ProviderKeyMatch is an account that already uses a submitted key.
type ProviderKeyMatch struct {
	AccountID  int64
	ProviderID int64
	Platform   string
}

type ProviderAccountLimit struct {
	AccountID  int64
	ProviderID int64
	Limit      int
}

// ProviderKeyDigest identifies a key without exposing it to SQL statement logs.
func ProviderKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:])
}

type ProviderAccountRepository interface {
	ListProviderMembers(context.Context, []int64) ([]ProviderMember, error)
	// ProviderAccountTransaction serializes imports for one provider address.
	ProviderAccountTransaction(ctx context.Context, providerID int64, baseURL string, fn func(context.Context) error) error
	FindProviderKeyAccount(ctx context.Context, baseURL, apiKey, platform string) (*ProviderKeyMatch, error)
	FindProviderKeyPlatforms(ctx context.Context, baseURL, apiKey string) ([]string, error)
	ListProviderAccountCandidates(ctx context.Context) ([]ProviderAccountCandidate, error)
	ListProviderRefreshTargets(ctx context.Context, providerID int64) ([]ProviderRefreshTarget, error)
	SetProviderAccountChoice(ctx context.Context, accountID int64, group string, rate *float64, keyDigest string) error
	LockProviderLimitFollowers(ctx context.Context, providerID int64, oldLimit int) ([]int64, error)
	AttachProviderAccount(ctx context.Context, providerID, accountID int64) error
	DetachProviderAccount(ctx context.Context, providerID, accountID int64) error
}

// ProviderAccountCandidate contains only the data needed for address grouping.
type ProviderAccountCandidate struct {
	AccountID int64
	Name      string
	Platform  string
	Type      string
	BaseURL   string
	ChatURL   string
	Protocol  string
}

type ProviderRefreshTarget struct {
	AccountID       int64
	ChosenGroup     string
	ChosenRate      *float64
	ChoiceKeyDigest string
}

type ProviderKeyRefreshRepository interface {
	SaveProviderKeyRefresh(ctx context.Context, provider *MatureProvider, siteType string, observations map[int64]ProviderKeyObservation, failureReason string) (*MatureProvider, error)
}

type ProviderLimitReader interface {
	ListProviderAccountLimits(context.Context) ([]ProviderAccountLimit, error)
}

type providerSlotCache interface {
	AcquireProviderSlot(ctx context.Context, providerID int64, limit int, requestID string) (bool, error)
	ReleaseProviderSlot(ctx context.Context, providerID int64, requestID string) error
	GetProviderLoads(ctx context.Context, providerIDs []int64) (map[int64]int, error)
}

const providerLimitTTL = 5 * time.Second

// providerLimits keeps the small account-to-provider table in memory, so a
// request never waits for PostgreSQL. A change made on another node is visible
// here after providerLimitTTL.
type providerLimits struct {
	reader     ProviderLimitReader
	loadMu     sync.Mutex
	refreshing atomic.Bool
	stale      atomic.Bool
	current    atomic.Pointer[providerLimitSnapshot]
}

type providerLimitSnapshot struct {
	loadedAt time.Time
	accounts map[int64]ProviderAccountLimit
}

func (l *providerLimits) load(ctx context.Context) (*providerLimitSnapshot, error) {
	l.loadMu.Lock()
	defer l.loadMu.Unlock()
	if s := l.current.Load(); s != nil && !l.stale.Load() && time.Since(s.loadedAt) < providerLimitTTL {
		return s, nil
	}
	// Clear the flag before reading: a change during the query marks it again.
	l.stale.Store(false)
	rows, err := l.reader.ListProviderAccountLimits(ctx)
	if err != nil {
		l.stale.Store(true)
		return nil, err
	}
	next := &providerLimitSnapshot{loadedAt: time.Now(), accounts: make(map[int64]ProviderAccountLimit, len(rows))}
	for _, row := range rows {
		if row.ProviderID > 0 && row.Limit > 0 {
			next.accounts[row.AccountID] = row
		}
	}
	l.current.Store(next)
	return next, nil
}

func (l *providerLimits) lookup(ctx context.Context, accountID int64) (ProviderAccountLimit, bool, error) {
	s := l.current.Load()
	switch {
	case s == nil:
		var err error
		if s, err = l.load(ctx); err != nil {
			return ProviderAccountLimit{}, false, fmt.Errorf("load provider concurrency limits: %w", err)
		}
	case (l.stale.Load() || time.Since(s.loadedAt) >= providerLimitTTL) && l.refreshing.CompareAndSwap(false, true):
		// Keep serving the last known limits; one goroutine refreshes them.
		go func() {
			defer l.refreshing.Store(false)
			refresh, cancel := context.WithTimeout(context.Background(), providerLimitTTL)
			defer cancel()
			if _, err := l.load(refresh); err != nil {
				slog.Warn("provider_concurrency_refresh_failed", "error", err)
				// Back off for one TTL instead of retrying on every request.
				l.stale.Store(false)
				l.current.CompareAndSwap(s, &providerLimitSnapshot{loadedAt: time.Now(), accounts: s.accounts})
			}
		}()
	}
	limit, ok := s.accounts[accountID]
	return limit, ok, nil
}

// SetProviderLimitReader must be called during service construction.
func (s *ConcurrencyService) SetProviderLimitReader(reader ProviderLimitReader) {
	if reader != nil {
		s.providerLimits = &providerLimits{reader: reader}
	}
}

// ReloadProviderLimits applies a change made on this node to the next request.
func (s *ConcurrencyService) ReloadProviderLimits(ctx context.Context) {
	if s == nil || s.providerLimits == nil {
		return
	}
	s.providerLimits.stale.Store(true)
	if _, err := s.providerLimits.load(ctx); err != nil {
		slog.Warn("provider_concurrency_reload_failed", "error", err)
	}
}

// acquireWithinProvider takes a provider slot around the account's own slot.
// Accounts without a provider limit go straight to the account slot.
func (s *ConcurrencyService) acquireWithinProvider(ctx context.Context, accountID int64, maxConcurrency int) (*AcquireResult, error) {
	if s.providerLimits == nil {
		return s.acquireAfterRuntimeChecks(ctx, accountID, maxConcurrency)
	}
	provider, limited, err := s.providerLimits.lookup(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if !limited {
		return s.acquireAfterRuntimeChecks(ctx, accountID, maxConcurrency)
	}
	cache, ok := s.cache.(providerSlotCache)
	if !ok {
		return nil, fmt.Errorf("provider concurrency cache unavailable")
	}
	requestID := generateRequestID()
	releaseProvider := func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cache.ReleaseProviderSlot(c, provider.ProviderID, requestID); err != nil {
			slog.Warn("provider_slot_release_failed", "provider_id", provider.ProviderID, "error", err)
		}
	}
	acquired, err := cache.AcquireProviderSlot(ctx, provider.ProviderID, provider.Limit, requestID)
	if err != nil {
		// Redis may have committed before the reply was lost.
		releaseProvider()
		return nil, err
	}
	if !acquired {
		return &AcquireResult{Acquired: false}, nil
	}
	result, err := s.acquireAfterRuntimeChecks(ctx, accountID, maxConcurrency)
	if err != nil || result == nil || !result.Acquired {
		releaseProvider()
		return result, err
	}
	releaseAccount := result.ReleaseFunc
	releaseProvider = keepDrainingSlot(ctx, func(c context.Context) (bool, error) {
		return cache.AcquireProviderSlot(c, provider.ProviderID, provider.Limit, requestID)
	}, releaseProvider)
	var once sync.Once
	result.ReleaseFunc = func() {
		once.Do(func() {
			if releaseAccount != nil {
				releaseAccount()
			}
			releaseProvider()
		})
	}
	return result, nil
}

// raiseLoadsToProvider makes an idle account under a busy provider look as busy
// as that provider, so schedulers try accounts elsewhere first. Admission does
// not depend on it: acquireWithinProvider still enforces the limit.
func (s *ConcurrencyService) raiseLoadsToProvider(ctx context.Context, loads map[int64]*AccountLoadInfo) {
	cache, ok := s.cache.(providerSlotCache)
	if !ok || s.providerLimits == nil {
		return
	}
	limits := make(map[int64]ProviderAccountLimit)
	seen := make(map[int64]bool)
	var providerIDs []int64
	for accountID := range loads {
		limit, limited, err := s.providerLimits.lookup(ctx, accountID)
		if err != nil {
			slog.Warn("provider_load_unavailable", "error", err)
			return
		}
		if !limited {
			continue
		}
		limits[accountID] = limit
		if !seen[limit.ProviderID] {
			seen[limit.ProviderID] = true
			providerIDs = append(providerIDs, limit.ProviderID)
		}
	}
	if len(providerIDs) == 0 {
		return
	}
	inUse, err := cache.GetProviderLoads(ctx, providerIDs)
	if err != nil {
		slog.Warn("provider_load_unavailable", "error", err)
		return
	}
	for accountID, limit := range limits {
		if info := loads[accountID]; info != nil {
			info.LoadRate = max(info.LoadRate, inUse[limit.ProviderID]*100/limit.Limit)
		}
	}
}

// ProviderLoads reports requests holding a provider slot. Providers without a
// limit take no provider slot and are reported as zero.
func (s *ConcurrencyService) ProviderLoads(ctx context.Context, providerIDs []int64) (map[int64]int, error) {
	cache, ok := s.cache.(providerSlotCache)
	if !ok {
		return nil, fmt.Errorf("provider concurrency cache unavailable")
	}
	return cache.GetProviderLoads(ctx, providerIDs)
}

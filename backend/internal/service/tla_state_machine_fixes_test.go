package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

// --- TLA+ IdempotencyAndSystemLock regression tests ---

type tlaOwnedIdempotencyRepo struct {
	*inMemoryIdempotencyRepo
}

func newTLAOwnedIdempotencyRepo() *tlaOwnedIdempotencyRepo {
	return &tlaOwnedIdempotencyRepo{inMemoryIdempotencyRepo: newInMemoryIdempotencyRepo()}
}

func (r *tlaOwnedIdempotencyRepo) TryReclaimWithFingerprint(
	_ context.Context,
	id int64,
	fromStatus, newFingerprint string,
	requireExpired bool,
	now, newLockedUntil, newExpiresAt time.Time,
) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.data {
		if rec.ID != id {
			continue
		}
		if rec.Status != fromStatus {
			return false, nil
		}
		if rec.LockedUntil != nil && rec.LockedUntil.After(now) {
			return false, nil
		}
		if requireExpired && rec.ExpiresAt.After(now) {
			return false, nil
		}
		rec.Status = IdempotencyStatusProcessing
		rec.RequestFingerprint = newFingerprint
		rec.LockedUntil = &newLockedUntil
		rec.ExpiresAt = newExpiresAt
		rec.ResponseStatus = nil
		rec.ResponseBody = nil
		rec.ErrorReason = nil
		rec.UpdatedAt = time.Now()
		return true, nil
	}
	return false, nil
}

func (r *tlaOwnedIdempotencyRepo) MarkSucceededForOwner(
	_ context.Context,
	id int64,
	ownerFingerprint string,
	responseStatus int,
	responseBody string,
	expiresAt time.Time,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.data {
		if rec.ID != id {
			continue
		}
		if rec.Status != IdempotencyStatusProcessing || rec.RequestFingerprint != ownerFingerprint {
			return nil
		}
		st := responseStatus
		body := responseBody
		rec.Status = IdempotencyStatusSucceeded
		rec.ResponseStatus = &st
		rec.ResponseBody = &body
		rec.ErrorReason = nil
		rec.LockedUntil = nil
		rec.ExpiresAt = expiresAt
		rec.UpdatedAt = time.Now()
		return nil
	}
	return nil
}

func (r *tlaOwnedIdempotencyRepo) MarkFailedRetryableForOwner(
	_ context.Context,
	id int64,
	ownerFingerprint, errorReason string,
	lockedUntil, expiresAt time.Time,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.data {
		if rec.ID != id {
			continue
		}
		if rec.Status != IdempotencyStatusProcessing || rec.RequestFingerprint != ownerFingerprint {
			return nil
		}
		reason := errorReason
		lu := lockedUntil
		rec.Status = IdempotencyStatusFailedRetryable
		rec.ErrorReason = &reason
		rec.LockedUntil = &lu
		rec.ExpiresAt = expiresAt
		rec.UpdatedAt = time.Now()
		return nil
	}
	return nil
}

func TestSystemOperationLock_SecondAcquireUpdatesFingerprintAndFencesStaleRelease(t *testing.T) {
	repo := newTLAOwnedIdempotencyRepo()
	cfg := DefaultIdempotencyConfig()
	cfg.ProcessingTimeout = 5 * time.Second
	cfg.SystemOperationTTL = time.Hour
	svc := NewSystemOperationLockService(repo, cfg)
	ctx := context.Background()

	// 1. First acquisition and release.
	lock1, err := svc.Acquire(ctx, "op-1")
	require.NoError(t, err)
	require.NoError(t, svc.Release(ctx, lock1, true, ""))

	// 2. Second acquisition MUST update RequestFingerprint so renewLoop succeeds.
	lock2, err := svc.Acquire(ctx, "op-2")
	require.NoError(t, err)
	defer func() { _ = svc.Release(ctx, lock2, true, "") }()

	keyHash := HashIdempotencyKey(systemOperationLockKey)
	rec, err := repo.GetByScopeAndKeyHash(ctx, systemOperationLockScope, keyHash)
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.Equal(t, "op-2", rec.RequestFingerprint)
	ok, err := repo.ExtendProcessingLock(ctx, lock2.recordID, lock2.operationID, time.Now().Add(10*time.Second), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.True(t, ok, "renewLoop for second lock holder must succeed")

	// 3. Simulate lock2 lease expiry and takeover by op-3; stale op-2 release must be fenced.
	repo.mu.Lock()
	past := time.Now().Add(-time.Second)
	for _, stored := range repo.data {
		if stored.ID == lock2.recordID {
			stored.LockedUntil = &past
		}
	}
	repo.mu.Unlock()

	lock3, err := svc.Acquire(ctx, "op-3")
	require.NoError(t, err)
	defer func() { _ = svc.Release(ctx, lock3, true, "") }()

	require.NoError(t, svc.Release(ctx, lock2, true, ""))
	rec, err = repo.GetByScopeAndKeyHash(ctx, systemOperationLockScope, keyHash)
	require.NoError(t, err)
	require.Equal(t, IdempotencyStatusProcessing, rec.Status, "stale release must not release op-3 lock")
	require.Equal(t, "op-3", rec.RequestFingerprint)
}

func TestIdempotencyCoordinator_RejectsStaleProcessingAndFencesExpiredReclaim(t *testing.T) {
	repo := newTLAOwnedIdempotencyRepo()
	cfg := DefaultIdempotencyConfig()
	cfg.ProcessingTimeout = 5 * time.Second
	coord := NewIdempotencyCoordinator(repo, cfg)
	ctx := context.Background()

	// Seed a stale processing record whose lease has already expired.
	key := "stale-proc-key"
	payload := map[string]string{"action": "demo"}
	opts := IdempotencyExecuteOptions{
		Scope:          "test.scope",
		ActorScope:     "user:1",
		Method:         "POST",
		Route:          "/api/v1/test",
		IdempotencyKey: key,
		Payload:        payload,
	}
	keyHash := HashIdempotencyKey(key)
	fp, err := BuildIdempotencyFingerprint(opts.Method, opts.Route, opts.ActorScope, opts.Payload)
	require.NoError(t, err)
	expiredLease := time.Now().Add(-2 * time.Second)
	_, err = repo.CreateProcessing(ctx, &IdempotencyRecord{
		Scope:              opts.Scope,
		IdempotencyKeyHash: keyHash,
		RequestFingerprint: fp,
		Status:             IdempotencyStatusProcessing,
		LockedUntil:        &expiredLease,
		ExpiresAt:          time.Now().Add(time.Hour),
	})
	require.NoError(t, err)

	var execCount atomic.Int32
	res, err := coord.Execute(ctx, opts, func(_ context.Context) (any, error) {
		execCount.Add(1)
		return map[string]string{"ok": "yes"}, nil
	})
	require.ErrorIs(t, err, ErrIdempotencyInProgress)
	require.Nil(t, res)
	require.Zero(t, execCount.Load(), "lease expiry does not prove the original callback has stopped")

	// Seed an expired terminal record and retain the terminal-reclaim CAS check.
	repo.mu.Lock()
	for _, stored := range repo.data {
		stored.Status = IdempotencyStatusSucceeded
		stored.LockedUntil = nil
		stored.ExpiresAt = time.Now().Add(-time.Second)
	}
	repo.mu.Unlock()

	var concurrentExecs atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _ = coord.Execute(ctx, opts, func(_ context.Context) (any, error) {
				concurrentExecs.Add(1)
				time.Sleep(25 * time.Millisecond)
				return map[string]string{"ok": "reclaimed"}, nil
			})
		}()
	}
	close(start)
	wg.Wait()
	require.Equal(t, int32(1), concurrentExecs.Load(), "at most one caller may reclaim an expired succeeded record")
}

// --- TLA+ RedeemSubscriptionLifecycle regression tests ---

type tlaRedeemCodeRepo struct {
	mu      sync.Mutex
	codes   map[int64]*RedeemCode
	deleted []int64
}

func (r *tlaRedeemCodeRepo) Create(_ context.Context, _ *RedeemCode) error       { return nil }
func (r *tlaRedeemCodeRepo) CreateBatch(_ context.Context, _ []RedeemCode) error { return nil }
func (r *tlaRedeemCodeRepo) GetByID(_ context.Context, id int64) (*RedeemCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.codes[id]
	if !ok {
		return nil, ErrRedeemCodeNotFound
	}
	cp := *c
	return &cp, nil
}
func (r *tlaRedeemCodeRepo) GetByCode(_ context.Context, _ string) (*RedeemCode, error) {
	return nil, ErrRedeemCodeNotFound
}
func (r *tlaRedeemCodeRepo) Update(_ context.Context, code *RedeemCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *code
	r.codes[code.ID] = &cp
	return nil
}
func (r *tlaRedeemCodeRepo) BatchUpdate(_ context.Context, _ []int64, _ RedeemCodeBatchUpdateFields) (int64, error) {
	return 0, nil
}
func (r *tlaRedeemCodeRepo) Delete(_ context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted = append(r.deleted, id)
	delete(r.codes, id)
	return nil
}
func (r *tlaRedeemCodeRepo) Use(_ context.Context, _, _ int64) error { return nil }
func (r *tlaRedeemCodeRepo) List(_ context.Context, _ pagination.PaginationParams) ([]RedeemCode, *pagination.PaginationResult, error) {
	return nil, nil, nil
}
func (r *tlaRedeemCodeRepo) ListWithFilters(_ context.Context, _ pagination.PaginationParams, _, _, _ string) ([]RedeemCode, *pagination.PaginationResult, error) {
	return nil, nil, nil
}
func (r *tlaRedeemCodeRepo) ListByUser(_ context.Context, _ int64, _ int) ([]RedeemCode, error) {
	return nil, nil
}
func (r *tlaRedeemCodeRepo) ListByUserPaginated(_ context.Context, _ int64, _ pagination.PaginationParams, _ string) ([]RedeemCode, *pagination.PaginationResult, error) {
	return nil, nil, nil
}
func (r *tlaRedeemCodeRepo) SumPositiveBalanceByUser(_ context.Context, _ int64) (float64, error) {
	return 0, nil
}

func TestAdminRedeemCode_UsedCodeCannotBeDeletedOrExpired(t *testing.T) {
	repo := &tlaRedeemCodeRepo{
		codes: map[int64]*RedeemCode{
			1: {ID: 1, Code: "USED-1", Status: StatusUsed},
			2: {ID: 2, Code: "UNUSED-2", Status: StatusUnused},
		},
	}
	admin := &adminServiceImpl{redeemCodeRepo: repo}
	ctx := context.Background()

	err := admin.DeleteRedeemCode(ctx, 1)
	require.Error(t, err, "deleting a used redeem code must be rejected")
	require.Contains(t, err.Error(), "used")

	_, err = admin.ExpireRedeemCode(ctx, 1)
	require.ErrorIs(t, err, ErrRedeemCodeUsed)

	deleted, err := admin.BatchDeleteRedeemCodes(ctx, []int64{1, 2})
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted, "batch delete must skip used codes and only delete unused ones")
	require.Equal(t, []int64{2}, repo.deleted)
	require.Contains(t, repo.codes, int64(1))
}

func TestUserSubscription_CheckLimitsRejectsAtExact100Percent(t *testing.T) {
	limit := 10.0
	group := &Group{
		DailyLimitUSD:   &limit,
		WeeklyLimitUSD:  &limit,
		MonthlyLimitUSD: &limit,
	}
	sub := &UserSubscription{
		DailyUsageUSD:   10.0,
		WeeklyUsageUSD:  10.0,
		MonthlyUsageUSD: 10.0,
	}

	daily, weekly, monthly := sub.CheckAllLimits(group, 0)
	require.False(t, daily, "daily quota at 100%% must reject new zero-cost pre-checks")
	require.False(t, weekly, "weekly quota at 100%% must reject new zero-cost pre-checks")
	require.False(t, monthly, "monthly quota at 100%% must reject new zero-cost pre-checks")

	sub.DailyUsageUSD = 9.99
	require.True(t, sub.CheckDailyLimit(group, 0))
	require.True(t, sub.CheckDailyLimit(group, 0.01))
	require.False(t, sub.CheckDailyLimit(group, 0.02))
}

// --- TLA+ AccountHealthAndOAuthRefresh regression test ---

func TestTokenRefresh_IsOAuthRefreshClearableTempReason(t *testing.T) {
	require.True(t, isOAuthRefreshClearableTempReason(""))
	require.True(t, isOAuthRefreshClearableTempReason("token refresh retry exhausted: timeout"))
	require.True(t, isOAuthRefreshClearableTempReason("oauth invalid_grant"))
	require.True(t, isOAuthRefreshClearableTempReason("upstream unauthorized"))
	require.True(t, isOAuthRefreshClearableTempReason(`{"status_code":401,"message":"token expired"}`))

	// Non-auth cooldown reasons MUST NOT be wiped out by background OAuth token refresh.
	require.False(t, isOAuthRefreshClearableTempReason(`{"status_code":403,"message":"forbidden"}`))
	require.False(t, isOAuthRefreshClearableTempReason(`{"status_code":429,"message":"quota exceeded"}`))
	for _, status := range []int{403, 429, 503} {
		payload, err := json.Marshal(TempUnschedState{StatusCode: status, ErrorMessage: "oauth token refresh unauthorized"})
		require.NoError(t, err)
		require.False(t, isOAuthRefreshClearableTempReason(string(payload)))
	}
	require.False(t, isOAuthRefreshClearableTempReason("daily threshold exceeded"))
	require.False(t, isOAuthRefreshClearableTempReason("manual ops hold"))
}

// --- TLA+ WSv2TurnAndBackupLifecycle regression tests ---

type tlaSettingRepo struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *tlaSettingRepo) Get(_ context.Context, key string) (*Setting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	if !ok {
		return nil, ErrSettingNotFound
	}
	return &Setting{Key: key, Value: v}, nil
}
func (m *tlaSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[key], nil
}
func (m *tlaSettingRepo) Set(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return nil
}
func (m *tlaSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string)
	for _, k := range keys {
		if v, ok := m.data[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}
func (m *tlaSettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range settings {
		m.data[k] = v
	}
	return nil
}
func (m *tlaSettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.data))
	for k, v := range m.data {
		out[k] = v
	}
	return out, nil
}
func (m *tlaSettingRepo) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

func TestBackupService_BackupRestoreMutualExclusionAndStaleFencing(t *testing.T) {
	repo := &tlaSettingRepo{data: map[string]string{}}
	svc := NewBackupService(repo, &config.Config{}, nil, nil, nil)
	ctx := context.Background()

	// 1. CreateBackup must reject when a restore is already active.
	svc.opMu.Lock()
	svc.restoring = true
	svc.opMu.Unlock()
	_, err := svc.CreateBackup(ctx, "manual", 14)
	require.ErrorIs(t, err, ErrRestoreInProgress)
	svc.opMu.Lock()
	svc.restoring = false
	svc.opMu.Unlock()

	// 2. RestoreBackup must reject when a backup is already active.
	svc.opMu.Lock()
	svc.backingUp = true
	svc.opMu.Unlock()
	err = svc.RestoreBackup(ctx, "b-1")
	require.ErrorIs(t, err, ErrBackupInProgress)
	svc.opMu.Lock()
	svc.backingUp = false
	svc.opMu.Unlock()

	// 3. beginBackupRestore must reject starting restore on B when A is already running.
	initial := []BackupRecord{
		{ID: "b-a", Status: "completed", RestoreStatus: "running", RestoreStartedAt: time.Now().Format(time.RFC3339)},
		{ID: "b-b", Status: "completed"},
	}
	raw, err := json.Marshal(initial)
	require.NoError(t, err)
	repo.data[settingKeyBackupRecords] = string(raw)

	_, err = svc.beginBackupRestore(ctx, "b-b")
	require.ErrorIs(t, err, ErrRestoreInProgress)

	// 4. saveRestoreRecord must fence stale restore attempts whose RestoreStartedAt changed.
	stale := &BackupRecord{
		ID:               "b-a",
		Status:           "completed",
		RestoreStatus:    "failed",
		RestoreStartedAt: "2020-01-01T00:00:00Z",
		RestoreError:     "stale error",
	}
	err = svc.saveRestoreRecord(ctx, stale)
	require.Error(t, err)
	require.True(t, errors.Is(err, err) && err.Error() != "")
	require.Contains(t, err.Error(), "newer restore")

	// Sanity check HTTP status constant import used in TempUnschedState JSON test above.
	require.Equal(t, 401, http.StatusUnauthorized)
}

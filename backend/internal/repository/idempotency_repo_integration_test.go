//go:build integration

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// hashedTestValue returns a unique SHA-256 hex string (64 chars) that fits VARCHAR(64) columns.
func hashedTestValue(t *testing.T, prefix string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(uniqueTestValue(t, prefix)))
	return hex.EncodeToString(sum[:])
}

func TestIdempotencyRepo_CreateProcessing_CompeteSameKey(t *testing.T) {
	tx := testTx(t)
	repo := &idempotencyRepository{sql: tx}
	ctx := context.Background()

	now := time.Now().UTC()
	record := &service.IdempotencyRecord{
		Scope:              uniqueTestValue(t, "idem-scope-create"),
		IdempotencyKeyHash: hashedTestValue(t, "idem-hash"),
		RequestFingerprint: hashedTestValue(t, "idem-fp"),
		Status:             service.IdempotencyStatusProcessing,
		LockedUntil:        ptrTime(now.Add(30 * time.Second)),
		ExpiresAt:          now.Add(24 * time.Hour),
	}
	owner, err := repo.CreateProcessing(ctx, record)
	require.NoError(t, err)
	require.True(t, owner)
	require.NotZero(t, record.ID)

	duplicate := &service.IdempotencyRecord{
		Scope:              record.Scope,
		IdempotencyKeyHash: record.IdempotencyKeyHash,
		RequestFingerprint: hashedTestValue(t, "idem-fp-other"),
		Status:             service.IdempotencyStatusProcessing,
		LockedUntil:        ptrTime(now.Add(30 * time.Second)),
		ExpiresAt:          now.Add(24 * time.Hour),
	}
	owner, err = repo.CreateProcessing(ctx, duplicate)
	require.NoError(t, err)
	require.False(t, owner, "same scope+key hash should be de-duplicated")
}

func TestIdempotencyRepo_TryReclaim_StatusAndLockWindow(t *testing.T) {
	tx := testTx(t)
	repo := &idempotencyRepository{sql: tx}
	ctx := context.Background()

	now := time.Now().UTC()
	record := &service.IdempotencyRecord{
		Scope:              uniqueTestValue(t, "idem-scope-reclaim"),
		IdempotencyKeyHash: hashedTestValue(t, "idem-hash-reclaim"),
		RequestFingerprint: hashedTestValue(t, "idem-fp-reclaim"),
		Status:             service.IdempotencyStatusProcessing,
		LockedUntil:        ptrTime(now.Add(10 * time.Second)),
		ExpiresAt:          now.Add(24 * time.Hour),
	}
	owner, err := repo.CreateProcessing(ctx, record)
	require.NoError(t, err)
	require.True(t, owner)

	require.NoError(t, repo.MarkFailedRetryable(
		ctx,
		record.ID,
		"RETRYABLE_FAILURE",
		now.Add(-2*time.Second),
		now.Add(24*time.Hour),
	))

	newLockedUntil := now.Add(20 * time.Second)
	reclaimed, err := repo.TryReclaim(
		ctx,
		record.ID,
		service.IdempotencyStatusFailedRetryable,
		now,
		newLockedUntil,
		now.Add(24*time.Hour),
	)
	require.NoError(t, err)
	require.True(t, reclaimed, "failed_retryable + expired lock should allow reclaim")

	got, err := repo.GetByScopeAndKeyHash(ctx, record.Scope, record.IdempotencyKeyHash)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, service.IdempotencyStatusProcessing, got.Status)
	require.NotNil(t, got.LockedUntil)
	require.True(t, got.LockedUntil.After(now))

	require.NoError(t, repo.MarkFailedRetryable(
		ctx,
		record.ID,
		"RETRYABLE_FAILURE",
		now.Add(20*time.Second),
		now.Add(24*time.Hour),
	))

	reclaimed, err = repo.TryReclaim(
		ctx,
		record.ID,
		service.IdempotencyStatusFailedRetryable,
		now,
		now.Add(40*time.Second),
		now.Add(24*time.Hour),
	)
	require.NoError(t, err)
	require.False(t, reclaimed, "within lock window should not reclaim")
}

func TestIdempotencyRepo_StatusTransition_ToSucceeded(t *testing.T) {
	tx := testTx(t)
	repo := &idempotencyRepository{sql: tx}
	ctx := context.Background()

	now := time.Now().UTC()
	record := &service.IdempotencyRecord{
		Scope:              uniqueTestValue(t, "idem-scope-success"),
		IdempotencyKeyHash: hashedTestValue(t, "idem-hash-success"),
		RequestFingerprint: hashedTestValue(t, "idem-fp-success"),
		Status:             service.IdempotencyStatusProcessing,
		LockedUntil:        ptrTime(now.Add(10 * time.Second)),
		ExpiresAt:          now.Add(24 * time.Hour),
	}
	owner, err := repo.CreateProcessing(ctx, record)
	require.NoError(t, err)
	require.True(t, owner)

	require.NoError(t, repo.MarkSucceeded(ctx, record.ID, 200, `{"ok":true}`, now.Add(24*time.Hour)))

	got, err := repo.GetByScopeAndKeyHash(ctx, record.Scope, record.IdempotencyKeyHash)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, service.IdempotencyStatusSucceeded, got.Status)
	require.NotNil(t, got.ResponseStatus)
	require.Equal(t, 200, *got.ResponseStatus)
	require.NotNil(t, got.ResponseBody)
	require.Equal(t, `{"ok":true}`, *got.ResponseBody)
	require.Nil(t, got.LockedUntil)
}

// Two coordinators share the production repository but no process-local lock.
// Expiry is advanced in SQL while the first callback is demonstrably alive.
func TestIdempotencyCoordinator_LiveCallbackSurvivesExpiryAndCleanup(t *testing.T) {
	for _, expireTTL := range []bool{false, true} {
		for _, failCallback := range []bool{false, true} {
			name := "lease"
			if expireTTL {
				name += "_and_ttl"
			}
			if failCallback {
				name += "_delayed_failure"
			} else {
				name += "_delayed_success"
			}
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				scope := uniqueTestValue(t, "live-callback")
				user, err := testEntClient(t).User.Create().SetEmail(scope + "@example.test").SetPasswordHash("test").SetBalance(0).Save(ctx)
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := integrationDB.ExecContext(context.Background(), `DELETE FROM idempotency_records WHERE scope=$1`, scope)
					require.NoError(t, err)
					_, err = integrationDB.ExecContext(context.Background(), `DELETE FROM users WHERE id=$1`, user.ID)
					require.NoError(t, err)
				})
				repoA := NewIdempotencyRepository(nil, integrationDB)
				repoB := NewIdempotencyRepository(nil, integrationDB)
				cfg := service.DefaultIdempotencyConfig()
				a := service.NewIdempotencyCoordinator(repoA, cfg)
				b := service.NewIdempotencyCoordinator(repoB, cfg)
				opts := service.IdempotencyExecuteOptions{
					Scope: scope, Method: "POST", Route: "/admin/extend", ActorScope: "admin:1",
					IdempotencyKey: "same-key", Payload: map[string]int{"days": 7},
				}
				entered := make(chan struct{})
				release := make(chan struct{})
				done := make(chan struct{})
				finished := make(chan error, 1)
				defer func() {
					select {
					case <-release:
					default:
						close(release)
					}
					select {
					case <-done:
					case <-ctx.Done():
					}
				}()
				var callbacks atomic.Int32
				delayedFailure := errors.New("callback failed after its committed mutation")
				go func() {
					defer close(done)
					_, err := a.Execute(ctx, opts, func(ctx context.Context) (any, error) {
						callbacks.Add(1)
						// Use a real committed mutation, independent of the lease row.
						_, err := integrationDB.ExecContext(ctx, `UPDATE users SET balance=balance+7 WHERE id=$1`, user.ID)
						if err != nil {
							return nil, err
						}
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
						if failCallback {
							return nil, delayedFailure
						}
						return map[string]int{"days": 7}, nil
					})
					finished <- err
				}()
				select {
				case <-entered:
				case err := <-finished:
					t.Fatalf("first callback did not enter: %v", err)
				case <-ctx.Done():
					t.Fatal("first callback did not reach the barrier")
				}
				keyHash := service.HashIdempotencyKey(opts.IdempotencyKey)
				past := time.Now().Add(-time.Minute)
				expiresAt := time.Now().Add(time.Hour)
				if expireTTL {
					expiresAt = past
				}
				_, err = integrationDB.ExecContext(ctx, `UPDATE idempotency_records SET locked_until=$1, expires_at=$2 WHERE scope=$3 AND idempotency_key_hash=$4`, past, expiresAt, scope, keyHash)
				require.NoError(t, err)
				_, err = repoB.DeleteExpired(ctx, time.Now(), 1000)
				require.NoError(t, err)
				held, err := repoB.GetByScopeAndKeyHash(ctx, scope, keyHash)
				require.NoError(t, err)
				require.NotNil(t, held, "cleanup must retain uncertain processing records")
				_, retryErr := b.Execute(ctx, opts, func(context.Context) (any, error) {
					callbacks.Add(1)
					_, err := integrationDB.ExecContext(ctx, `UPDATE users SET balance=balance+7 WHERE id=$1`, user.ID)
					return nil, err
				})
				// Release before assertions so even a regression cannot strand A.
				close(release)
				var firstErr error
				select {
				case firstErr = <-finished:
				case <-ctx.Done():
					t.Fatal("first callback did not finish")
				}
				require.ErrorIs(t, retryErr, service.ErrIdempotencyInProgress)
				if failCallback {
					require.ErrorIs(t, firstErr, delayedFailure)
				} else {
					require.NoError(t, firstErr)
				}
				require.EqualValues(t, 1, callbacks.Load(), "expiry must not admit a second live callback")
				var balance float64
				require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1`, user.ID).Scan(&balance))
				require.Equal(t, 7.0, balance, "exactly one mutation must commit while A is alive")
				got, err := repoB.GetByScopeAndKeyHash(ctx, scope, keyHash)
				require.NoError(t, err)
				require.NotNil(t, got)
				require.Equal(t, held.ID, got.ID)
				if failCallback {
					require.Equal(t, service.IdempotencyStatusFailedRetryable, got.Status)
				} else {
					require.Equal(t, service.IdempotencyStatusSucceeded, got.Status)
				}
				// Cleanup still removes expired terminal records, keeping normal
				// TTL reuse available after the callback has actually finished.
				_, err = integrationDB.ExecContext(ctx, `UPDATE idempotency_records SET expires_at=$1 WHERE id=$2`, past, got.ID)
				require.NoError(t, err)
				_, err = repoB.DeleteExpired(ctx, time.Now(), 1000)
				require.NoError(t, err)
				gone, err := repoB.GetByScopeAndKeyHash(ctx, scope, keyHash)
				require.NoError(t, err)
				require.Nil(t, gone)
				// Error callbacks retain the existing retry contract; this test
				// proves exclusion while live, not exactly-once recovery on error.
			})
		}
	}
}

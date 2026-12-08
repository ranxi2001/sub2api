//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestLegacyBatchImageFinalizersCannotSpendNeighborHold(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, client := newBillingAuditDatabase(t)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.test", PasswordHash: "fixture", Balance: 100})
	repo := NewUsageBillingRepository(nil, db)
	batch, neighbor := uuid.NewString(), uuid.NewString()
	for _, id := range []string{batch, neighbor} {
		_, err := repo.ReserveBatchImageBalance(ctx, &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(id), BatchID: id, UserID: user.ID, APIKeyID: 17, HoldAmount: 5})
		require.NoError(t, err)
	}
	blocker, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	_, err = blocker.ExecContext(ctx, "SELECT id FROM users WHERE id=$1 FOR UPDATE", user.ID)
	require.NoError(t, err)
	results := make(chan error, 2)
	go func() {
		_, e := repo.CaptureBatchImageBalance(ctx, &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageCaptureRequestID(batch), BatchID: batch, UserID: user.ID, APIKeyID: 17, HoldAmount: 5, ActualAmount: 3})
		results <- e
	}()
	go func() {
		_, e := repo.ReleaseBatchImageBalance(ctx, &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageReleaseRequestID(batch), BatchID: batch, UserID: user.ID, APIKeyID: 17, HoldAmount: 5})
		results <- e
	}()
	require.Eventually(t, func() bool {
		var waiting int
		e := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND wait_event_type='Lock' AND query LIKE '%users%'`).Scan(&waiting)
		return e == nil && waiting >= 2
	}, 5*time.Second, 10*time.Millisecond, "both finalizers must reach the held user row")
	require.NoError(t, blocker.Commit())
	success, conflict := 0, 0
	for i := 0; i < 2; i++ {
		select {
		case e := <-results:
			if e == nil {
				success++
			} else {
				require.ErrorIs(t, e, service.ErrUsageBillingRequestConflict)
				conflict++
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	require.Equal(t, 1, success)
	require.Equal(t, 1, conflict)
	var frozen float64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT frozen_balance FROM users WHERE id=$1", user.ID).Scan(&frozen))
	require.Equal(t, 5.0, frozen)
}

func TestRefreshCooldownCompareAndClearPreservesNewReason(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	a, err := client.Account.Create().SetName("refresh-race").SetPlatform(service.PlatformGemini).SetType(service.AccountTypeOAuth).SetCredentials(map[string]any{}).Save(ctx)
	require.NoError(t, err)
	repo := NewAccountRepository(client, db, nil)
	conditional, ok := repo.(interface {
		ClearTempUnschedulableIfMatch(context.Context, int64, time.Time, string) (bool, error)
	})
	require.True(t, ok, "candidate repository must expose atomic cooldown cleanup")
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.SetTempUnschedulable(ctx, a.ID, until, "oauth unauthorized"))
	// A concurrent writer may replace the reason without extending the same deadline.
	_, err = db.ExecContext(ctx, "UPDATE accounts SET temp_unschedulable_reason=$2 WHERE id=$1", a.ID, `{"status_code":429,"error_message":"oauth quota"}`)
	require.NoError(t, err)
	cleared, err := conditional.ClearTempUnschedulableIfMatch(ctx, a.ID, until, "oauth unauthorized")
	require.NoError(t, err)
	require.False(t, cleared)
	current, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, current.TempUnschedulableUntil)
	require.Contains(t, current.TempUnschedulableReason, "429")
	cleared, err = conditional.ClearTempUnschedulableIfMatch(ctx, a.ID, *current.TempUnschedulableUntil, current.TempUnschedulableReason)
	require.NoError(t, err)
	require.True(t, cleared)
	current, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Nil(t, current.TempUnschedulableUntil)
}

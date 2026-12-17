//go:build integration

package repository

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func teamBillingFixture(t *testing.T) (*sql.DB, int64, int64, int64) {
	t.Helper()
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 100})
	var team int64
	require.NoError(t, db.QueryRowContext(ctx, "INSERT INTO teams(name,owner_user_id,balance,daily_limit_usd) VALUES('Synthetic company',$1,20,10) RETURNING id", user.ID).Scan(&team))
	_, err := db.ExecContext(ctx, "INSERT INTO team_members(team_id,user_id,role,quota_limit) VALUES($1,$2,'owner',10)", team, user.ID)
	require.NoError(t, err)
	key, err := client.APIKey.Create().SetUserID(user.ID).SetTeamID(team).SetKey("tkh_" + uuid.NewString()).SetName("synthetic team").Save(ctx)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE settings SET value='true' WHERE key='teams_enabled'")
	require.NoError(t, err)
	return db, team, user.ID, key.ID
}

func TestCompanyTeamBillingFundsAndQuoteRemainIdempotent(t *testing.T) {
	db, team, user, key := teamBillingFixture(t)
	ctx := context.Background()
	repo := NewUsageBillingRepository(nil, db)
	runtime := &teamRepository{db: db}
	require.NoError(t, runtime.BeginRequest(ctx, team, user, key, "settlement-handoff"))
	require.NoError(t, runtime.ReserveRequest(ctx, "settlement-handoff", 2))
	amount := 2.0
	cmd := &service.UsageBillingCommand{RequestID: uuid.NewString(), APIKeyID: key, UserID: user, TeamID: &team, BalanceCost: amount, QuotedActualCost: &amount, FundingLeaseID: "settlement-handoff"}
	for n := 0; n < 2; n++ {
		got, err := repo.Apply(ctx, cmd)
		require.NoError(t, err)
		require.Equal(t, n == 0, got.Applied)
	}
	var personal, balance, used float64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT u.balance,t.balance,m.quota_used FROM users u,teams t,team_members m WHERE u.id=$1 AND t.id=$2 AND m.team_id=t.id AND m.user_id=u.id", user, team).Scan(&personal, &balance, &used))
	require.Equal(t, 100.0, personal)
	require.Equal(t, 18.0, balance)
	require.Equal(t, 2.0, used)
	var payer sql.NullInt64
	var payerTeam int64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT debited_user_id,debited_team_id FROM usage_billing_quotes WHERE request_id=$1 AND api_key_id=$2", cmd.RequestID, key).Scan(&payer, &payerTeam))
	require.False(t, payer.Valid)
	require.Equal(t, team, payerTeam)
	var remaining int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM team_request_leases WHERE id='settlement-handoff'").Scan(&remaining))
	require.Zero(t, remaining, "settlement and funding fence release must commit together")
}

func TestCompanyTeamBatchFundsConservedAndCannotRefundCapturedJob(t *testing.T) {
	db, team, user, key := teamBillingFixture(t)
	ctx := context.Background()
	repo := NewUsageBillingRepository(nil, db)
	batch := uuid.NewString()
	hold := &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(batch), BatchID: batch, APIKeyID: key, UserID: user, TeamID: &team, HoldAmount: 4, MonetaryVersion: 2}
	_, err := repo.ReserveBatchImageBalance(ctx, hold)
	require.NoError(t, err)
	capture := *hold
	capture.RequestID = service.BatchImageCaptureRequestID(batch)
	capture.RequestFingerprint = ""
	capture.ActualAmount = 2
	for n := 0; n < 2; n++ {
		got, err := repo.CaptureBatchImageBalance(ctx, &capture)
		require.NoError(t, err)
		require.Equal(t, n == 0, got.Applied)
	}
	release := *hold
	release.RequestID = service.BatchImageReleaseRequestID(batch)
	release.RequestFingerprint = ""
	_, err = repo.ReleaseBatchImageBalance(ctx, &release)
	require.ErrorIs(t, err, service.ErrUsageBillingRequestConflict)
	var balance, frozen, used, personal float64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT t.balance,t.frozen_balance,m.quota_used,u.balance FROM teams t JOIN team_members m ON m.team_id=t.id JOIN users u ON u.id=m.user_id WHERE t.id=$1 AND u.id=$2", team, user).Scan(&balance, &frozen, &used, &personal))
	require.Equal(t, 18.0, balance)
	require.Zero(t, frozen)
	require.Equal(t, 2.0, used)
	require.Equal(t, 100.0, personal)
}

func TestCompanyTeamConcurrentReservationsAndBatchShareBudget(t *testing.T) {
	db, team, user, key := teamBillingFixture(t)
	ctx := context.Background()
	runtime := &teamRepository{db: db}
	for _, id := range []string{"a", "b"} {
		require.NoError(t, runtime.BeginRequest(ctx, team, user, key, id))
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) { defer wg.Done(); <-start; errs <- runtime.ReserveRequest(ctx, id, 6) }(id)
	}
	close(start)
	wg.Wait()
	close(errs)
	succeeded, denied := 0, 0
	for err := range errs {
		if err == nil {
			succeeded++
		} else {
			require.ErrorIs(t, err, service.ErrAPIKeyQuotaExhausted)
			denied++
		}
	}
	require.Equal(t, 1, succeeded)
	require.Equal(t, 1, denied)
	batch := uuid.NewString()
	billing := NewUsageBillingRepository(nil, db)
	hold := &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageHoldRequestID(batch), BatchID: batch, APIKeyID: key, UserID: user, TeamID: &team, HoldAmount: 5, MonetaryVersion: 2}
	_, err := billing.ReserveBatchImageBalance(ctx, hold)
	require.ErrorIs(t, err, service.ErrTeamInsufficientBalance)
	require.NoError(t, runtime.EndRequest(ctx, "a"))
	require.NoError(t, runtime.EndRequest(ctx, "b"))
	_, err = billing.ReserveBatchImageBalance(ctx, hold)
	require.NoError(t, err)
	require.NoError(t, runtime.BeginRequest(ctx, team, user, key, "c"))
	require.ErrorIs(t, runtime.ReserveRequest(ctx, "c", 6), service.ErrAPIKeyQuotaExhausted)
	require.NoError(t, runtime.EndRequest(ctx, "c"))
	acquired, err := runtime.BeginPersonalTransferLease(ctx, user, "personal", service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, acquired)
	_, err = runtime.DepositToTeamAtomic(ctx, team, user, decimal.NewFromInt(1), uuid.NewString(), "synthetic")
	require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	require.NoError(t, runtime.EndPersonalTransferLease(ctx, "personal"))
}

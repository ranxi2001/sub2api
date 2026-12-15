//go:build integration

package repository

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func videoPrechargeFixture(t *testing.T) (context.Context, *usageBillingRepository, *service.VideoPrecharge, *service.User) {
	t.Helper()
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Balance: 10})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-video-" + uuid.NewString(), Name: "video", Quota: 100})
	account := mustCreateAccount(t, client, &service.Account{Name: "video-" + uuid.NewString(), Type: service.AccountTypeAPIKey})
	taskID := "video_proxy_" + uuid.NewString()
	taskUUID := uuid.NewString()
	price := 2.0
	created := time.Now().UTC()
	seconds := 8
	resolution := "720p"
	mode := string(service.BillingModeVideo)
	requestID := service.StableGrokVideoBillingRequestID(taskID)
	cmd := service.UsageBillingCommand{RequestID: requestID, UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, Model: "fixture-video", BalanceCost: price, APIKeyQuotaCost: price, QuotedActualCost: &price, RequestPayloadHash: service.HashUsageRequestPayload([]byte("request"))}
	cmd.Normalize()
	usage := service.UsageLog{RequestID: requestID, UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, Model: "fixture-video", RequestedModel: "fixture-video", ActualCost: price, TotalCost: price, BillingMode: &mode, VideoCount: 1, VideoDurationSeconds: &seconds, VideoResolution: &resolution, CreatedAt: created}
	v := &service.VideoPrecharge{Task: service.VideoTask{ID: taskUUID, TaskID: taskID, UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID, Model: "fixture-video", Protocol: string(service.OpenAIVideoEndpointCreate), Endpoint: "/v1/videos", CreatedAt: created, RequestedDurationSeconds: &seconds, RequestedResolution: &resolution}, Event: service.UsageBillingEvent{Version: 1, Command: cmd, Usage: usage}, Amount: price, State: "reserved"}
	return ctx, &usageBillingRepository{db: db}, v, user
}

func TestVideoPrechargeCapturesOnceAndKeepsWalletConserved(t *testing.T) {
	ctx, repo, v, user := videoPrechargeFixture(t)
	money := &videoTaskRepository{db: repo.db}
	require.NoError(t, money.ReserveVideo(ctx, v, "client-request"))
	require.ErrorIs(t, money.ReserveVideo(ctx, v, "client-request"), service.ErrVideoDuplicate)
	var balance, frozen string
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT balance::text,frozen_balance::text FROM users WHERE id=$1", user.ID).Scan(&balance, &frozen))
	require.Equal(t, "8.00000000", balance)
	require.Equal(t, "2.00000000", frozen)
	require.NoError(t, money.BeginVideoDispatch(ctx, v.Task.ID))
	require.NoError(t, money.AcceptVideo(ctx, v.Task.ID, "fixture-upstream"))
	require.NoError(t, money.ObserveVideo(ctx, v.Task.ID, "completed"))
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- money.FinalizeVideo(ctx, v.Task.ID) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT balance::text,frozen_balance::text FROM users WHERE id=$1", user.ID).Scan(&balance, &frozen))
	require.Equal(t, "8.00000000", balance)
	require.Equal(t, "0.00000000", frozen)
	var usage, debits int
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT count(*) FROM usage_logs WHERE request_id=$1", v.Event.Command.RequestID).Scan(&usage))
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT count(*) FROM usage_billing_quotes WHERE request_id=$1 AND debited_user_id=$2 AND wallet_debit=2", v.Event.Command.RequestID, user.ID).Scan(&debits))
	require.Equal(t, 1, usage)
	require.Equal(t, 1, debits)
	var keyCost float64
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT quota_used FROM api_keys WHERE id=$1", v.Task.APIKeyID).Scan(&keyCost))
	require.Equal(t, v.Amount, keyCost)
}

func TestVideoPrechargeExplicitFailureRefundsOnceAndUnknownDoesNotRefund(t *testing.T) {
	for _, tc := range []struct{ name, outcome string }{{"explicit_failure", "failed"}, {"ambiguous", "unknown"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, repo, v, user := videoPrechargeFixture(t)
			money := &videoTaskRepository{db: repo.db}
			require.NoError(t, money.ReserveVideo(ctx, v, "client-request"))
			require.NoError(t, money.BeginVideoDispatch(ctx, v.Task.ID))
			if tc.outcome == "failed" {
				require.NoError(t, money.AcceptVideo(ctx, v.Task.ID, "fixture-upstream"))
			}
			require.NoError(t, money.ObserveVideo(ctx, v.Task.ID, tc.outcome))
			if tc.outcome == "unknown" {
				got, err := money.FindVideo(ctx, user.ID, v.Task.APIKeyID, v.Task.TaskID)
				require.NoError(t, err)
				require.Equal(t, "review", got.State)
			} else {
				require.NoError(t, money.FinalizeVideo(ctx, v.Task.ID))
				require.NoError(t, money.FinalizeVideo(ctx, v.Task.ID))
			}
			var balance, frozen, state string
			require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT u.balance::text,u.frozen_balance::text,p.state FROM users u JOIN video_precharges p ON p.user_id=u.id WHERE p.task_uuid=$1", v.Task.ID).Scan(&balance, &frozen, &state))
			if tc.outcome == "unknown" {
				require.Equal(t, "8.00000000", balance)
				require.Equal(t, "2.00000000", frozen)
				require.Equal(t, "review", state)
			} else {
				require.Equal(t, "10.00000000", balance)
				require.Equal(t, "0.00000000", frozen)
				require.Equal(t, "refunded", state)
			}
		})
	}
}

func TestVideoAbandonedReservationRefundsWithoutSending(t *testing.T) {
	ctx, repo, v, _ := videoPrechargeFixture(t)
	money := &videoTaskRepository{db: repo.db}
	require.NoError(t, money.ReserveVideo(ctx, v, "abandoned"))
	_, err := repo.db.ExecContext(ctx, "UPDATE video_precharges SET due_at=now() WHERE task_uuid=$1", v.Task.ID)
	require.NoError(t, err)
	due, err := money.ClaimDueVideo(ctx)
	require.NoError(t, err)
	require.NotNil(t, due)
	require.Equal(t, "refund", due.State)
	require.Error(t, money.BeginVideoDispatch(ctx, v.Task.ID))
	require.NoError(t, money.FinalizeVideo(ctx, v.Task.ID))
	var keyCost float64
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT quota_used FROM api_keys WHERE id=$1", v.Task.APIKeyID).Scan(&keyCost))
	require.Zero(t, keyCost)
}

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

func TestVideoTaskHistoryOwnerFiltersAndIdempotence(t *testing.T) {
	ctx := context.Background()
	db, client := newBillingAuditDatabase(t)
	owner := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash"})
	other := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: owner.ID, Key: "sk-fixture-" + uuid.NewString(), Name: "video studio"})
	repo := NewVideoTaskRepository(db)
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	first := service.VideoTask{ID: uuid.NewString(), TaskID: "video-first", UserID: owner.ID, APIKeyID: key.ID,
		AccountID: 123, Model: "fixture-model", Protocol: "openai_video_create", Endpoint: "/v1/videos", Status: "submitted", CreatedAt: created}
	require.NoError(t, repo.Create(ctx, &first))
	duplicate := first
	duplicate.ID, duplicate.Model = uuid.NewString(), "must-not-overwrite"
	require.NoError(t, repo.Create(ctx, &duplicate))
	second := first
	second.ID, second.TaskID, second.CreatedAt = uuid.NewString(), "video-second", created.Add(time.Hour)
	require.NoError(t, repo.Create(ctx, &second))
	foreign := first
	foreign.ID, foreign.UserID, foreign.APIKeyID = uuid.NewString(), other.ID, key.ID+1000
	require.NoError(t, repo.Create(ctx, &foreign))

	filter := service.VideoTaskFilter{UserID: owner.ID, Page: 1, PageSize: 1}
	rows, total, err := repo.List(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	require.Len(t, rows, 1)
	require.Equal(t, second.ID, rows[0].ID)
	require.Equal(t, "video studio", rows[0].APIKeyName)
	require.Nil(t, rows[0].ActualCost)
	require.Equal(t, "unknown", rows[0].SettlementStatus)
	filter.Page = 2
	rows, _, err = repo.List(ctx, filter)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, first.ID, rows[0].ID)
	require.Equal(t, "fixture-model", rows[0].Model)
	filter.Page, filter.PageSize = 1, 20
	filter.TaskID, filter.Model, filter.Status, filter.APIKeyID = "video_"+first.ID, first.Model, "submitted", key.ID
	filter.CreatedAfter, filter.CreatedBefore = &created, &second.CreatedAt
	rows, total, err = repo.List(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, rows, 1)
	filter.TaskID, filter.CreatedAfter = "", &second.CreatedAt
	filter.CreatedBefore = nil
	rows, total, err = repo.List(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Equal(t, second.ID, rows[0].ID)
	filter.APIKeyID = foreign.APIKeyID
	rows, total, err = repo.List(ctx, filter)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, rows)
	got, err := repo.Get(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.Equal(t, first.ID, got.ID)
	for _, id := range []string{foreign.ID, uuid.NewString()} {
		got, err := repo.Get(ctx, owner.ID, id)
		require.NoError(t, err)
		require.Nil(t, got)
	}
	// Key deletion must not erase accepted task history or invent a key name.
	_, err = db.ExecContext(ctx, "UPDATE api_keys SET deleted_at=NOW() WHERE id=$1", key.ID)
	require.NoError(t, err)
	got, err = repo.Get(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.Equal(t, key.ID, got.APIKeyID)
	require.Equal(t, "video studio", got.APIKeyName)
	var debits int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM usage_billing_quotes").Scan(&debits))
	require.Zero(t, debits, "task metadata operations must not settle billing")
	claimed, err := repo.BeginRefresh(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = repo.BeginRefresh(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.False(t, claimed, "repeated refreshes must not amplify upstream reads")
	receipt := &service.VideoTaskReceipt{Status: "completed", Outputs: []service.VideoTaskOutput{{ID: "opaque-output", Availability: "unverified", SourceURL: "https://media.example/private?signature=secret"}}}
	require.NoError(t, repo.SaveReceipt(ctx, owner.ID, first.ID, receipt, ""))
	require.NoError(t, repo.SaveReceipt(ctx, owner.ID, first.ID, &service.VideoTaskReceipt{Status: "queued", Outputs: []service.VideoTaskOutput{}}, ""))
	got, err = repo.Get(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", got.Status, "late running response must not undo terminal observation")
	require.Equal(t, "video_"+first.ID, got.DisplayTaskID)
	require.Empty(t, got.Outputs[0].SourceURL, "signed locations must not persist")
	// A historical quote alone is not a debit; only the executed owner-bound
	// wallet evidence is displayed, without recalculating prices.
	_, err = db.ExecContext(ctx, `INSERT INTO usage_billing_quotes(request_id,api_key_id,request_fingerprint,quoted_actual_cost,canonical_actual_cost)
	 VALUES($1,$2,'fixture',1.234,1.234)`, service.StableGrokVideoBillingRequestID(first.TaskID), key.ID)
	require.NoError(t, err)
	got, err = repo.Get(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.Nil(t, got.ActualCost)
	_, err = db.ExecContext(ctx, `UPDATE usage_billing_quotes SET debited_user_id=$1,wallet_debit=1.23456789 WHERE api_key_id=$2`, owner.ID, key.ID)
	require.NoError(t, err)
	got, err = repo.Get(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.Equal(t, "1.23456789", *got.ActualCost)
	require.Equal(t, "settled", got.SettlementStatus)
	_, err = db.ExecContext(ctx, `UPDATE usage_billing_quotes SET debited_user_id=$1 WHERE api_key_id=$2`, other.ID, key.ID)
	require.NoError(t, err)
	got, err = repo.Get(ctx, owner.ID, first.ID)
	require.NoError(t, err)
	require.Nil(t, got.ActualCost, "foreign ledger facts must not be attributed to this task")
}

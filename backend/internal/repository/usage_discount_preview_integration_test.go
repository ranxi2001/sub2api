//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type previewRank struct {
	Rank   int
	UserID int64    `json:"user_id"`
	Rate   *float64 `json:"estimated_rate"`
	Target float64  `json:"target_percent"`
}

func TestUsageDiscountPreviewConfirmedDebitsAndCurve(t *testing.T) {
	db, client := newBillingAuditDatabase(t)
	ctx := context.Background()
	now := time.Now()
	group := mustCreateGroup(t, client, &service.Group{Name: "discount-" + uuid.NewString(), RateMultiplier: .12})
	account := mustCreateAccount(t, client, &service.Account{Name: "discount-" + uuid.NewString(), Type: service.AccountTypeAPIKey})
	_, err := db.Exec(`INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, account.ID, group.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.08) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	for i := 0; i < 41; i++ {
		user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com"})
		key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: uuid.NewString(), Name: "fixture"})
		request := uuid.NewString()
		_, err = db.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,actual_cost) VALUES($1,$2,$3,$4,$5,'fixture',9)`, user.ID, key.ID, account.ID, group.ID, request)
		require.NoError(t, err)
		if i == 40 {
			continue
		} // A positive quote alone must not displace a proven payer.
		_, err = db.Exec(`INSERT INTO usage_billing_quotes(request_id,api_key_id,request_fingerprint,quoted_actual_cost,canonical_actual_cost,debited_user_id,wallet_debit) VALUES($1,$2,'fixture',9,9,$3,1)`, request, key.ID, user.ID)
		require.NoError(t, err)
	}
	in := service.UsageDiscountPreviewInput{GroupID: group.ID, MinSpend: "1", TopN: 40, MaxBPS: 1000, MarginBPS: 10000, Algorithm: service.DiscountCurveReciprocal}
	read := func() []previewRank {
		data, e := (&usageLogRepository{db: db}).ReadDiscountPreview(ctx, now.Add(-time.Hour), now.Add(time.Hour), in)
		require.NoError(t, e)
		var result struct {
			Publish  bool `json:"can_publish"`
			Unproven int
			Rows     []previewRank
		}
		require.NoError(t, json.Unmarshal(data, &result))
		require.False(t, result.Publish)
		require.Equal(t, 1, result.Unproven)
		return result.Rows
	}
	rows := read()
	require.Len(t, rows, 40)
	require.Equal(t, 10., rows[0].Target)
	require.Equal(t, 5., rows[4].Target)
	require.Equal(t, 1., rows[39].Target)
	require.Equal(t, 0.114, *rows[4].Rate)
	require.Less(t, rows[3].UserID, rows[4].UserID)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.115) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	require.Equal(t, .1175, *read()[4].Rate)
	in.MarginBPS = 5000
	require.Equal(t, .1188, *read()[4].Rate)
	in.MarginBPS = 10000
	in.Algorithm = service.DiscountCurveLinear
	require.Equal(t, 8.75, read()[1].Target)
	require.Equal(t, 5., read()[4].Target)
	require.Equal(t, 1., read()[39].Target)
	in.Algorithm = service.DiscountCurveReciprocal
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.1079) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	require.Equal(t, .114, *read()[4].Rate, "admitted costs must not change the price")
	_, err = db.Exec(`INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES($1,$2,.1)`, rows[4].UserID, group.ID)
	require.NoError(t, err)
	require.Nil(t, read()[4].Rate)
	repo := &usageLogRepository{db: db}
	draft, err := repo.LoadDiscountDraft(ctx, group.ID)
	require.NoError(t, err)
	require.Equal(t, service.DiscountCurveReciprocal, draft.Algorithm)
	require.Zero(t, draft.Revision)
	draft.MinSpend = "1"
	draft.Algorithm = service.DiscountCurveLinear
	saved, err := repo.SaveDiscountDraft(ctx, draft)
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.Revision)
	_, err = repo.SaveDiscountDraft(ctx, draft)
	require.ErrorIs(t, err, service.ErrDiscountRevision)
	loaded, err := repo.LoadDiscountDraft(ctx, group.ID)
	require.NoError(t, err)
	require.Equal(t, saved, loaded)
	in.Algorithm = service.DiscountCurveLinear
	in.TopN = 1
	require.Len(t, read(), 1)
	in.MinSpend = "1.00000001"
	require.Empty(t, read())
}

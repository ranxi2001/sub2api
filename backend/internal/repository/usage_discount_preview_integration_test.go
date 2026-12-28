//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type previewGroup struct {
	GroupID   int64    `json:"group_id"`
	Reduction float64  `json:"margin_reduction_percent"`
	Minimum   *float64 `json:"min_rate"`
	Maximum   *float64 `json:"max_rate"`
	Floor     *float64 `json:"floor"`
	Rate      *float64 `json:"estimated_rate"`
}

type previewRank struct {
	Rank   int
	UserID int64   `json:"user_id"`
	Spent  float64 `json:"spent"`
	Groups []previewGroup
	Target float64 `json:"margin_reduction_percent"`
}

func (r previewRank) rate() *float64 {
	if len(r.Groups) == 0 {
		return nil
	}
	return r.Groups[0].Rate
}

func TestUsageDiscountPreviewUsageCostAndCurve(t *testing.T) {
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
		_, err = db.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,actual_cost) VALUES($1,$2,$3,$4,$5,'fixture',1)`, user.ID, key.ID, account.ID, group.ID, request)
		require.NoError(t, err)
		if i == 0 {
			continue
		} // Usage counts even before any settlement.
		_, err = db.Exec(`INSERT INTO usage_billing_quotes(request_id,api_key_id,request_fingerprint,quoted_actual_cost,canonical_actual_cost,debited_user_id,wallet_debit) VALUES($1,$2,'fixture',9,9,$3,1)`, request, key.ID, user.ID)
		require.NoError(t, err)
	}
	in := service.UsageDiscountPreviewInput{MinSpend: "1", TopN: 40, MarginReductionBPS: 1000, Algorithm: service.DiscountCurveReciprocal}
	read := func() []previewRank {
		data, e := (&usageLogRepository{db: db}).ReadDiscountPreview(ctx, now.Add(-time.Hour), now.Add(time.Hour), in)
		require.NoError(t, e)
		var result struct {
			Publish bool `json:"can_publish"`
			Basis   string
			Rows    []previewRank
		}
		require.NoError(t, json.Unmarshal(data, &result))
		require.False(t, result.Publish)
		require.Equal(t, "usage_actual_cost", result.Basis)
		return result.Rows
	}
	in.MinSpend = "1.00000001"
	require.Empty(t, read(), "quoted and settled amounts do not count a second time")
	in.MinSpend = "1"
	rows := read()
	require.Len(t, rows, 40)
	require.Equal(t, 10., rows[0].Target)
	require.Equal(t, 5., rows[4].Target)
	require.Equal(t, 1., rows[39].Target)
	require.Equal(t, .1143, *rows[0].rate())
	require.Equal(t, .1171, *rows[4].rate())
	require.Less(t, rows[3].UserID, rows[4].UserID)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.115) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	require.Equal(t, .1198, *read()[4].rate())
	in.MarginReductionBPS = 500
	require.Equal(t, .1199, *read()[4].rate())
	in.MarginReductionBPS = 1000
	in.Algorithm = service.DiscountCurveLinear
	require.Equal(t, 8.75, read()[1].Target)
	require.Equal(t, 5., read()[4].Target)
	require.Equal(t, 1., read()[39].Target)
	in.Algorithm = service.DiscountCurveReciprocal
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.1079) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	require.Equal(t, .1194, *read()[4].rate())
	_, err = db.Exec(`INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES($1,$2,.1)`, rows[4].UserID, group.ID)
	require.NoError(t, err)
	require.Nil(t, read()[4].rate())
	repo := &usageLogRepository{db: db}
	draft, err := repo.LoadDiscountDraft(ctx)
	require.NoError(t, err)
	require.Equal(t, service.DiscountCurveReciprocal, draft.Algorithm)
	require.Zero(t, draft.Revision)
	require.Equal(t, 1000, draft.MarginReductionBPS)
	draft.MinSpend = "1"
	draft.GroupMarginBPS = map[int64]int{group.ID: 500}
	draft.MarginReductionBPS = 2000
	draft.Algorithm = service.DiscountCurveLinear
	saved, err := repo.SaveDiscountDraft(ctx, draft)
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.Revision)
	_, err = repo.SaveDiscountDraft(ctx, draft)
	require.ErrorIs(t, err, service.ErrDiscountRevision)
	loaded, err := repo.LoadDiscountDraft(ctx)
	require.NoError(t, err)
	require.Equal(t, saved, loaded)
	saved.GroupMarginBPS = nil
	updated, err := repo.SaveDiscountDraft(ctx, saved)
	require.NoError(t, err)
	require.EqualValues(t, 2, updated.Revision)
	_, err = repo.SaveDiscountDraft(ctx, saved)
	require.ErrorIs(t, err, service.ErrDiscountRevision)
	in.Algorithm = service.DiscountCurveLinear
	_, err = db.Exec(`UPDATE groups SET rate_multiplier=.90 WHERE id=$1`, group.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',.80) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	for _, curve := range []string{service.DiscountCurveLinear, service.DiscountCurveReciprocal} {
		in.Algorithm = curve
		require.Equal(t, .8889, *read()[0].rate())
	}
	in.MarginReductionBPS = loaded.MarginReductionBPS
	require.Equal(t, .8781, *read()[0].rate(), "saved 20% concession lowers the margin, not the selling price")
	in.MarginReductionBPS = 10000
	require.Equal(t, .80, *read()[0].rate(), "full margin concession cannot price below cost")
	// A price-card (luna) account costing more than the group rate must not set the floor.
	luna := mustCreateAccount(t, client, &service.Account{Name: "luna-" + uuid.NewString(), Type: service.AccountTypeAPIKey})
	_, err = db.Exec(`INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, luna.ID, group.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',1.5) WHERE id=$1`, luna.ID)
	require.NoError(t, err)
	require.Equal(t, .80, *read()[0].rate(), "luna account above group rate is excluded from the floor")
	require.Equal(t, .80, *read()[0].Groups[0].Floor)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',.90) WHERE id=$1`, luna.ID)
	require.NoError(t, err)
	equal := read()[0].Groups[0]
	require.Equal(t, .90, *equal.Floor, "equal cost remains in a mixed pool")
	require.Nil(t, equal.Rate)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',1.5) WHERE id=$1`, luna.ID)
	require.NoError(t, err)
	for _, cost := range []float64{0, .9, 1.2} {
		_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',$1::numeric) WHERE id=$2`, cost, account.ID)
		require.NoError(t, err)
		require.Nil(t, read()[0].rate())
	}
	in.TopN = 1
	require.Len(t, read(), 1)
	in.MinSpend = "1.00000001"
	require.Empty(t, read())
	// Rank by total recorded cost, independently of settlement.
	in.TopN = 40
	in.MinSpend = "1"
	in.MarginReductionBPS = 1000
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.08) WHERE id=$1`, account.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE groups SET rate_multiplier=.12 WHERE id=$1`, group.ID)
	require.NoError(t, err)
	group2 := mustCreateGroup(t, client, &service.Group{Name: "discount2-" + uuid.NewString(), RateMultiplier: .17})
	account2 := mustCreateAccount(t, client, &service.Account{Name: "discount2-" + uuid.NewString(), Type: service.AccountTypeAPIKey})
	_, err = db.Exec(`INSERT INTO account_groups(account_id,group_id) VALUES($1,$2)`, account2.ID, group2.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE accounts SET extra=jsonb_build_object('cost_multiplier',0.12) WHERE id=$1`, account2.ID)
	require.NoError(t, err)
	whale := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com"})
	whaleKey := mustCreateApiKey(t, client, &service.APIKey{UserID: whale.ID, Key: uuid.NewString(), Name: "fixture"})
	for _, spend := range []struct {
		groupID, accountID int64
		amount             float64
	}{{group.ID, account.ID, 3}, {group2.ID, account2.ID, 2}} {
		request := uuid.NewString()
		_, err = db.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,actual_cost) VALUES($1,$2,$3,$4,$5,'fixture',$6)`, whale.ID, whaleKey.ID, spend.accountID, spend.groupID, request, spend.amount)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO usage_billing_quotes(request_id,api_key_id,request_fingerprint,quoted_actual_cost,canonical_actual_cost,debited_user_id,wallet_debit) VALUES($1,$2,'fixture',$3,$3,$4,$3)`, request, whaleKey.ID, spend.amount, whale.ID)
		require.NoError(t, err)
	}
	top := read()[0]
	require.Equal(t, whale.ID, top.UserID)
	require.Equal(t, 5., top.Spent)
	// Fresh installs also include an accessible default group with no usage or costs.
	var defaultGroupID int64
	require.NoError(t, db.QueryRow(`SELECT id FROM groups WHERE name='default' AND deleted_at IS NULL`).Scan(&defaultGroupID))
	require.Len(t, top.Groups, 3)
	unused := top.Groups[2]
	require.Equal(t, defaultGroupID, unused.GroupID)
	require.Nil(t, unused.Minimum)
	require.Nil(t, unused.Maximum)
	require.Nil(t, unused.Floor)
	require.Nil(t, unused.Rate)
	require.Equal(t, group.ID, top.Groups[0].GroupID)
	require.Equal(t, .1143, *top.Groups[0].Rate)
	require.Equal(t, group2.ID, top.Groups[1].GroupID)
	require.Equal(t, .12, *top.Groups[1].Floor)
	require.NotNil(t, top.Groups[1].Rate)
	require.Equal(t, .1632, *top.Groups[1].Rate)
	in.GroupMarginBPS = map[int64]int{group.ID: 0, group2.ID: 10000}
	custom := read()[0]
	require.Equal(t, top.UserID, custom.UserID)
	require.Nil(t, custom.Groups[0].Rate)
	require.Equal(t, 100., custom.Groups[1].Reduction)
	require.Equal(t, .12, *custom.Groups[1].Rate)
	require.Equal(t, 1., *custom.Groups[1].Minimum)
	require.Equal(t, 1., *custom.Groups[1].Maximum)
	delete(in.GroupMarginBPS, group2.ID)
	require.Equal(t, .1632, *read()[0].Groups[1].Rate)

	// Only a published revision changes billing. The scheduled refresh must be idempotent.
	today := timezone.StartOfDayInUserLocation(time.Now(), "Asia/Shanghai")
	yesterday := today.AddDate(0, 0, -1)
	_, err = db.Exec(`UPDATE usage_logs SET created_at=$1 WHERE user_id=$2`, yesterday, whale.ID)
	require.NoError(t, err)
	for _, fixture := range []*service.User{
		{Email: uuid.NewString() + "@example.com", Role: service.RoleAdmin},
		{Email: uuid.NewString() + "@example.com", Status: service.StatusDisabled},
	} {
		user := mustCreateUser(t, client, fixture)
		key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: uuid.NewString(), Name: "fixture"})
		_, err = db.Exec(`INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,actual_cost,created_at) VALUES($1,$2,$3,$4,$5,'fixture',10,$6)`, user.ID, key.ID, account2.ID, group2.ID, uuid.NewString(), yesterday)
		require.NoError(t, err)
	}
	in.TopN = 1
	data, err := repo.ReadDiscountPreview(ctx, yesterday, today, in)
	require.NoError(t, err)
	var preview struct{ Rows []previewRank }
	require.NoError(t, json.Unmarshal(data, &preview))
	require.Len(t, preview.Rows, 1)
	winner := preview.Rows[0]
	require.Equal(t, whale.ID, winner.UserID)
	require.Equal(t, 1, winner.Rank)
	require.Len(t, winner.Groups, 3)
	require.Equal(t, group2.ID, winner.Groups[1].GroupID)
	require.NotNil(t, winner.Groups[1].Rate)
	require.Equal(t, .1632, *winner.Groups[1].Rate)

	updated.UsageDiscountPreviewInput = in
	approved, err := repo.SaveDiscountDraft(ctx, updated)
	require.NoError(t, err)
	enabled := true
	action := &service.DiscountAction{Enabled: &enabled, DraftRevision: approved.Revision}
	live, err := repo.PublishDiscount(ctx, action)
	require.NoError(t, err)
	require.True(t, live.Enabled)
	require.Equal(t, 1, live.Count, "only the second group qualifies for a grant")
	require.NotNil(t, live.StartsAt)
	require.NotNil(t, live.EndsAt)
	_, err = repo.PublishDiscount(ctx, action)
	require.ErrorIs(t, err, service.ErrDiscountRevision)
	lookup := func(at time.Time) float64 {
		rate, e := repo.UsageDiscountRate(ctx, whale.ID, group2.ID, at, .17)
		require.NoError(t, e)
		return rate
	}
	require.Zero(t, lookup(live.StartsAt.Add(-time.Second)))
	require.Equal(t, .1632, lookup(*live.StartsAt))
	require.Zero(t, lookup(*live.EndsAt))
	approved.MinSpend = "1000"
	_, err = repo.SaveDiscountDraft(ctx, approved)
	require.NoError(t, err)
	stillLive, err := repo.PublishDiscount(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, live, stillLive)
	require.Equal(t, .1632, lookup(*live.StartsAt))
	enabled = false
	action.Revision = live.Revision
	stopped, err := repo.PublishDiscount(ctx, action)
	require.NoError(t, err)
	require.False(t, stopped.Enabled)
	require.Zero(t, lookup(time.Now().Add(time.Second)))
	require.Equal(t, .1632, lookup(*live.StartsAt))
}

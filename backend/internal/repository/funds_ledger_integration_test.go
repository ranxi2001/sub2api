//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestFundsLedgerCNYWholeWindowTotalsAndIndependentPages(t *testing.T) {
	ctx := context.Background()
	db, _ := newImageUpgradeDatabase(t, ctx)
	repo := NewChannelRepository(db).(*channelRepository)
	var user int64
	require.NoError(t, db.QueryRow(`INSERT INTO users(email,password_hash) VALUES('funds@example.invalid','fixture') RETURNING id`).Scan(&user))
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	until := at.Add(time.Hour)
	_, err := db.Exec(`INSERT INTO redeem_codes(code,type,value,status,used_by,used_at) VALUES
 ('funds-admin','admin_balance',34,'used',$1,$2),
 ('funds-payment','balance',66,'used',$1,$2),
 ('funds-before','balance',1000,'used',$1,$2-interval '1 microsecond')`, user, at)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO payment_orders(user_id,amount,pay_amount,recharge_code,payment_type,provider_key,provider_snapshot,order_type,status,expires_at,paid_at)
 VALUES($1,66,66,'funds-payment','binance_pay','binance_pay','{"currency":"CNY","crypto_amount":"10.00"}','balance','COMPLETED',$2,$2),
 ($1,999,999,'','alipay','alipay','{"currency":"CNY"}','balance','COMPLETED',$3,$3)`, user, at, until)
	require.NoError(t, err)
	// Old display currency labels do not change the owner-confirmed CNY book value.
	_, err = db.Exec(`INSERT INTO channel_cost_records(request_id,channel_id,channel_name,amount,currency,payment_method,recharged_at,created_by) VALUES
 ('c3e1619f-0673-4b9b-a4ca-67cb6ac8cdb1','manual-fixture1','Fixture',50,'CNY','wechat',$1,0),
 ('c3e1619f-0673-4b9b-a4ca-67cb6ac8cdb2','manual-fixture1','Fixture',20,'USD','binance',$1,0),
 ('c3e1619f-0673-4b9b-a4ca-67cb6ac8cdb3','manual-fixture1','Fixture',999,'CNY','wechat',$2,0),
 ('c3e1619f-0673-4b9b-a4ca-67cb6ac8cdb4','manual-fixture1','Fixture',5,'CNY','wechat',$2+interval '1 minute',0)`, at, until)
	require.NoError(t, err)
	filter := service.FundsLedgerFilter{From: at, Until: until, IncomePage: 1, CostPage: 1, PageSize: 1}
	out, err := repo.ReadFundsLedger(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, "CNY", out.Currency)
	require.Equal(t, "100.00000000", out.Summary.Income)
	require.Equal(t, "70.00000000", out.Summary.Cost)
	require.Equal(t, "30.00000000", out.Summary.Profit)
	require.Equal(t, "30.00000000", *out.Summary.Margin)
	require.True(t, out.Summary.Complete)
	require.EqualValues(t, 2, out.Income.Total)
	require.EqualValues(t, 2, out.Costs.Total)
	require.Len(t, out.Income.Items, 1)
	drill := filter
	drill.Breakdown, drill.CostChannelID = true, "manual-missing1"
	report, err := repo.ReadFundsLedger(ctx, drill)
	require.NoError(t, err)
	require.Equal(t, out.Summary, report.Summary)
	require.Empty(t, report.Costs.Items)
	require.NotNil(t, report.Rows)
	require.Len(t, *report.Rows, 2)
	require.Nil(t, (*report.Rows)[0].Income)
	require.Equal(t, "-70.00000000", (*report.Rows)[0].Profit)
	require.Equal(t, "100.00000000", *(*report.Rows)[1].Income)
	filter.IncomePage, filter.CostPage = 2, 2
	next, err := repo.ReadFundsLedger(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, out.Summary, next.Summary)
	require.NotEqual(t, out.Income.Items[0].ID, next.Income.Items[0].ID)
	require.Equal(t, "CNY", next.Costs.Items[0].Currency)
	// The recharge and funds views share the CNY book value, not crypto quantities.
	receipts, err := repo.ListUserRecharges(ctx, service.UserRechargeFilter{From: at, Until: until, Page: 1, PageSize: 20, Source: "payment"})
	require.NoError(t, err)
	require.Equal(t, "66.00", *receipts.Items[0].Amount)
	require.Equal(t, "CNY", *receipts.Items[0].Currency)
	_, err = db.Exec("INSERT INTO redeem_codes(code,type,value,status,used_by,used_at) VALUES('funds-unpriced','subscription',0,'used',$1,$2)", user, at)
	require.NoError(t, err)
	partial, err := repo.ReadFundsLedger(ctx, filter)
	require.NoError(t, err)
	require.False(t, partial.Summary.Complete)
	require.EqualValues(t, 1, partial.Summary.UnknownIncome)
	require.Equal(t, "30.00000000", partial.Summary.Profit)
	filter.From, filter.Until = until.Add(time.Minute), until.Add(2*time.Minute)
	zero, err := repo.ReadFundsLedger(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, "0.00000000", zero.Summary.Income)
	require.Equal(t, "-5.00000000", zero.Summary.Profit)
	require.Nil(t, zero.Summary.Margin)
}

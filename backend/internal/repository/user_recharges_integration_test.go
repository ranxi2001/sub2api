//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestUserRechargesMergeExactSourcesWithoutDoubleCounting(t *testing.T) {
	ctx := context.Background()
	db, _ := newImageUpgradeDatabase(t, ctx)
	repo := NewChannelRepository(db).(*channelRepository)
	var user int64
	require.NoError(t, db.QueryRow(`INSERT INTO users(email,password_hash,username) VALUES('fixture@example.invalid','fixture','Example') RETURNING id`).Scan(&user))
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	credit := func(code, kind string, value int) int64 {
		t.Helper()
		var id int64
		require.NoError(t, db.QueryRow(`INSERT INTO redeem_codes(code,type,value,status,used_by,used_at) VALUES($1,$2,$3,'used',$4,$5) RETURNING id`, code, kind, value, user, at).Scan(&id))
		return id
	}
	credit("fixture-admin", "admin_balance", 10)
	credit("fixture-negative", "admin_balance", -5)
	credit("fixture-manual", "balance", 20)
	credit("fixture-manual-sub", "subscription", 0)
	paymentCredit := credit("fixture-payment-secret", "balance", 30)
	cardOne, cardTwo := credit("fixture-card-one", "balance", 5), credit("fixture-card-two", "balance", 10)
	credit("fixture-legacy-card", "balance", 4)
	var order int64
	require.NoError(t, db.QueryRow(`INSERT INTO payment_orders(user_id,amount,pay_amount,recharge_code,payment_type,provider_key,provider_snapshot,order_type,status,expires_at,paid_at,completed_at)
	VALUES($1,30,198,'fixture-payment-secret','alipay','easypay','{"currency":"CNY","provider_key":"easypay"}','balance','COMPLETED',$2,$2,$2) RETURNING id`, user, at).Scan(&order))
	_, err := db.Exec(`INSERT INTO payment_orders(user_id,amount,pay_amount,payment_type,provider_key,provider_snapshot,order_type,status,expires_at,paid_at)
	VALUES($1,10,66,'binance_pay','binance_pay','{"currency":"CNY","provider_key":"binance_pay","crypto_amount":"10.00"}','subscription','COMPLETED',$2,$2)`, user, at)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO catfk_orders(trade_no,user_id,shop_url,goods_key,quantity,visitor_id,status,amount,redeemed_at,receipt_redeem_ids,receipt_paid_amount)
	VALUES('fixture-card-trade',$1,'https://catfk.com/shop/fixture','goods',2,'private-visitor','redeemed',15,$2,$3,19.8),
	('fixture-legacy-trade',$1,'https://catfk.com/shop/fixture','goods',1,'private-visitor','redeemed',4,$2,'{}',NULL)`, user, at, pq.Array([]int64{cardOne, cardTwo}))
	require.NoError(t, err)
	filter := service.UserRechargeFilter{From: at.Add(-time.Minute), Until: at.Add(time.Minute), Page: 1, PageSize: 100}
	out, err := repo.ListUserRecharges(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 7, out.Total)
	require.Len(t, out.Items, 7)
	require.EqualValues(t, 1, out.UnlinkedLegacyCardOrders)
	for _, item := range out.Items {
		require.NotNil(t, item.Currency)
		require.Equal(t, "CNY", *item.Currency)
		require.NotEqual(t, fmt.Sprintf("redeem:%d", paymentCredit), item.ID)
		require.NotEqual(t, fmt.Sprintf("redeem:%d", cardOne), item.ID)
		require.NotEqual(t, fmt.Sprintf("redeem:%d", cardTwo), item.ID)
		if item.Source == "card_auto" {
			require.Equal(t, "19.80000000", *item.Amount)
			require.Equal(t, "CNY", *item.Currency)
		}
		if item.Method == "binance_pay" {
			require.Equal(t, "66.00", *item.Amount)
			require.Equal(t, "order_amount", item.AmountBasis)
			require.Equal(t, "subscription", item.Kind)
		}
		if item.Source == "redeem" && item.Kind == "subscription" {
			require.Nil(t, item.Amount)
		}
		if item.Source == "admin" {
			require.Equal(t, "credited", item.AmountBasis)
			require.Equal(t, "unknown", item.Method)
		}
	}
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-payment-secret")
	require.NotContains(t, string(raw), "private-visitor")
	filter.Method = "easypay"
	out, err = repo.ListUserRecharges(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, out.Total)
	require.Equal(t, "alipay", out.Items[0].MethodDetail)
	_, err = db.Exec(`UPDATE payment_orders SET status='PARTIALLY_REFUNDED',refund_amount=10 WHERE id=$1`, order)
	require.NoError(t, err)
	out, err = repo.ListUserRecharges(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, "PARTIALLY_REFUNDED", out.Items[0].Status)
	require.Equal(t, "10.00", *out.Items[0].RefundAmount)
	require.Equal(t, "CNY", *out.Items[0].RefundCurrency)
	filter.Method = ""
	filter.Source = "admin"
	filter.Search = "missing@example.invalid"
	out, err = repo.ListUserRecharges(ctx, filter)
	require.NoError(t, err)
	require.Zero(t, out.Total)
	require.Empty(t, out.Items)
	filter.Search = "fixture@example.invalid"
	out, err = repo.ListUserRecharges(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, out.Total)

	// An old automatic card receipt without a quoted price still uses CNY credits.
	_, err = db.Exec(`UPDATE catfk_orders SET receipt_paid_amount=NULL WHERE trade_no='fixture-card-trade'`)
	require.NoError(t, err)
	filter.Search, filter.Source = "", "card_auto"
	out, err = repo.ListUserRecharges(ctx, filter)
	require.NoError(t, err)
	require.Len(t, out.Items, 1)
	require.Equal(t, "15.00000000", *out.Items[0].Amount)
	require.Equal(t, "CNY", *out.Items[0].Currency)
	require.Equal(t, "credited", out.Items[0].AmountBasis)

	// Legacy provider labels, missing snapshots and crypto quantities must not
	// replace the site's CNY order/refund amounts for any payment provider.
	for _, method := range []string{"binance_pay", "okx_pay", "bepusdt", "easypay", "alipay", "wxpay", "stripe", "airwallex"} {
		for _, snapshot := range []string{`{"currency":"USD","crypto_amount":"10.00"}`, `{}`} {
			_, err = db.Exec(`UPDATE payment_orders SET payment_type=$1,provider_key=$1,provider_snapshot=$2::jsonb WHERE id=$3`, method, snapshot, order)
			require.NoError(t, err)
			filter.Source, filter.Method = "payment", method
			out, err = repo.ListUserRecharges(ctx, filter)
			require.NoError(t, err)
			var found bool
			for _, item := range out.Items {
				if item.ID != fmt.Sprintf("payment:%d", order) {
					continue
				}
				found = true
				require.Equal(t, "198.00", *item.Amount)
				require.Equal(t, "CNY", *item.Currency)
				require.Equal(t, "order_amount", item.AmountBasis)
				require.Equal(t, "10.00", *item.RefundAmount)
				require.Equal(t, "CNY", *item.RefundCurrency)
			}
			require.True(t, found, "provider %s, snapshot %s", method, snapshot)
		}
	}
}

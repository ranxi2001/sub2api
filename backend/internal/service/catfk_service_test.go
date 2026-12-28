//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type catfkTransport func(*http.Request) (*http.Response, error)

func (transport catfkTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestCatfkShopBoundary(t *testing.T) {
	const shop = "https://catfk.com/shop/Store/Category"
	require.True(t, ValidCatfkShopURL(shop))
	require.True(t, ValidCatfkShopURL("https://catfk.com/shop/Store"))
	for _, raw := range []string{"", "http://catfk.com/shop/Store", "https://catfk.com@localhost/shop/Store", "https://catfk.com.evil.test/shop/Store", "https://catfk.com:443/shop/Store", shop + "?next=bad", shop + "%2f..", shop + "/..", shop + "#fragment"} {
		require.False(t, ValidCatfkShopURL(raw), raw)
	}
	client := newCatfkClient()
	client.Transport = catfkTransport(func(request *http.Request) (*http.Response, error) {
		require.Equal(t, "catfk.com", request.URL.Host)
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": []string{"http://localhost/"}}, Body: http.NoBody}, nil
	})
	_, err := (&catfkShop{client: client, url: shop}).products(context.Background())
	require.ErrorIs(t, err, errCatfkUpstream)
	require.Error(t, (&CatfkPayment{TradeNo: "one", PayURL: "javascript:alert(1)"}).validate())
	require.Error(t, (&CatfkPayment{TradeNo: "one", PayURL: "https://pay.example.org", Total: "-1"}).validate())
	require.Error(t, (&CatfkPayment{TradeNo: "one", Total: "1"}).validate())
	require.NoError(t, (&CatfkPayment{TradeNo: "one", QRCode: "qr", Total: "0.50"}).validate())
}

func TestCatfkAvailability(t *testing.T) {
	const shopURL = "https://catfk.com/shop/store/category"
	const menu = `[{"url":"https://catfk.com/shop/store/category"},{"url":"md:help"}]`
	ctx := context.Background()
	for _, test := range []struct {
		name, enabled, url string
		available          bool
	}{
		{"legacy URL only", "", shopURL, false},
		{"disabled", "false", shopURL, false},
		{"missing URL", "true", "", false},
		{"invalid URL", "true", "https://example.org/shop/store", false},
		{"enabled", "true", shopURL, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			values := map[string]string{SettingKeyCatfkShopURL: test.url, SettingKeyCustomMenuItems: menu}
			if test.enabled != "" {
				values[SettingKeyCatfkEnabled] = test.enabled
			}
			settings := &SettingService{settingRepo: &paymentConfigSettingRepoStub{values: values}}
			public, err := settings.GetPublicSettings(ctx)
			require.NoError(t, err)
			require.Equal(t, test.available, public.CatfkEnabled)
			service := NewCatfkService(settings, nil)
			if test.available {
				require.JSONEq(t, menu, public.CustomMenuItems)
				shop, err := service.shop(ctx)
				require.NoError(t, err)
				require.Equal(t, shopURL, shop.url)
				return
			}
			require.JSONEq(t, menu, public.CustomMenuItems)
			service.client.Transport = catfkTransport(func(*http.Request) (*http.Response, error) {
				t.Fatal("disabled shop contacted Catfk")
				return nil, nil
			})
			_, err = service.Products(ctx)
			require.Equal(t, "CATFK_DISABLED", infraerrors.Reason(err))
			_, err = service.Create(ctx, 1, CatfkPurchase{Key: "key", Quantity: 1})
			require.Equal(t, "CATFK_DISABLED", infraerrors.Reason(err))
			for _, redeem := range []bool{false, true} {
				_, err = service.Check(ctx, 1, "trade", redeem)
				require.Equal(t, "CATFK_DISABLED", infraerrors.Reason(err))
			}
			require.NoError(t, service.reconcile(ctx))
		})
	}
}

func TestCatfkCatalogVisibility(t *testing.T) {
	shop := &catfkShop{client: newCatfkClient()}
	shop.client.Transport = catfkTransport(func(*http.Request) (*http.Response, error) {
		return catfkFixtureResponse(200, `{"code":1,"data":{"list":[
			{"goods_key":"hidden","price":10,"stock":123,"coupon_status":1,"extend":{"stock_count":123,"show_stock_type":0}},
			{"goods_key":"visible","price":"20","extend":{"stock_count":"17","show_stock_type":"1"}},
			{"goods_key":"low","price":1,"extend":{"stock_count":1,"limit_count":2}},
			{"goods_key":"empty","price":1,"extend":{"stock_count":0,"show_stock_type":0}},
			{"goods_key":"five","price":1,"extend":{"stock_count":5,"show_stock_type":"0"}},
			{"goods_key":"six","price":1,"extend":{"stock_count":6}},
			{"goods_key":"twenty","price":1,"extend":{"stock_count":20}}
		]}}`), nil
	})
	items, err := shop.products(t.Context())
	require.NoError(t, err)
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	var wire []map[string]any
	require.NoError(t, json.Unmarshal(raw, &wire))
	require.Len(t, wire, 7)
	require.NotContains(t, string(raw), "123")
	require.NotContains(t, wire[0], "stock")
	require.Equal(t, "high", wire[0]["stock_status"])
	require.Equal(t, true, wire[0]["coupon_enabled"])
	require.Equal(t, float64(17), wire[1]["stock"])
	require.Equal(t, false, wire[1]["coupon_enabled"])
	for i, status := range []string{"unavailable", "unavailable", "low", "normal", "high"} {
		require.NotContains(t, wire[i+2], "stock")
		require.Equal(t, status, wire[i+2]["stock_status"])
	}
}

func TestCatfkCouponQuote(t *testing.T) {
	shop := &catfkShop{client: newCatfkClient()}
	for _, test := range []struct {
		data string
		want error
	}{
		{`{"coupon_available":0,"original_amount":50,"coupon_price":0,"total_amount":50}`, errCatfkCoupon},
		{`{"coupon_available":1,"original_amount":50,"coupon_price":0,"total_amount":50}`, errCatfkCoupon},
		{`{"coupon_available":1,"original_amount":50,"coupon_price":5}`, errCatfkUpstream},
		{`{"coupon_available":1,"original_amount":50,"coupon_price":5,"total_amount":-1}`, errCatfkUpstream},
		{`{"coupon_available":"1","original_amount":50,"coupon_price":50,"total_amount":0}`, nil},
	} {
		shop.client.Transport = catfkTransport(func(*http.Request) (*http.Response, error) {
			return catfkFixtureResponse(200, `{"code":1,"data":`+test.data+`}`), nil
		})
		_, err := shop.quote(t.Context(), nil)
		require.ErrorIs(t, err, test.want, test.data)
	}
}

func TestCatfkOrderLifecycle(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	migration, err := os.ReadFile("../../migrations/431_catfk_orders.sql")
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	// This service fixture is SQLite; the actual PostgreSQL migration is covered
	// by repository integration tests. Store pq.Array's wire value as text here.
	_, err = client.ExecContext(ctx, "ALTER TABLE catfk_orders ADD COLUMN receipt_redeem_ids TEXT NOT NULL DEFAULT '{}'")
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, "ALTER TABLE catfk_orders ADD COLUMN receipt_paid_amount NUMERIC")
	require.NoError(t, err)
	user, err := client.User.Create().SetEmail("user@example.org").SetPasswordHash("hash").SetBalance(0).Save(ctx)
	require.NoError(t, err)
	users := &mockUserRepo{getByIDUser: &User{ID: user.ID, Email: user.Email}}
	users.updateBalanceFn = func(ctx context.Context, id int64, amount float64) error {
		_, err := dbent.TxFromContext(ctx).Client().User.UpdateOneID(id).AddBalance(amount).Save(ctx)
		return err
	}
	codes := &paymentOrderLifecycleRedeemRepo{codesByCode: map[string]*RedeemCode{
		"first":  {ID: 1, Status: StatusUnused, Type: RedeemTypeBalance, Value: 10},
		"second": {ID: 2, Status: StatusUnused, Type: RedeemTypeBalance, Value: 5},
	}}
	settings := &paymentConfigSettingRepoStub{values: map[string]string{
		SettingKeyCatfkEnabled: "true",
		SettingKeyCatfkShopURL: "https://catfk.com/shop/store/category",
	}}
	service := NewCatfkService(&SettingService{settingRepo: settings}, NewRedeemService(codes, users, nil, nil, nil, client, nil, nil))
	paid, ready := false, false
	couponEnabled, accepted := 1, 1
	discounted := false
	ordered := 0
	deliveryTrade, deliveryKey := "trade", "key"
	var visitor string
	requests := 0
	service.client.Transport = catfkTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		require.Equal(t, "https://catfk.com", request.URL.Scheme+"://"+request.URL.Host)
		var params map[string]any
		require.NoError(t, json.NewDecoder(request.Body).Decode(&params))
		var result string
		switch request.URL.Path {
		case "/shopApi/Shop/categoryList":
			require.Equal(t, "store", params["token"])
			require.Equal(t, "category", params["category_key"])
			result = `{"code":1,"data":[{"id":13}]}`
		case "/shopApi/Shop/goodsList":
			require.Equal(t, float64(13), params["category_id"])
			result = fmt.Sprintf(`{"code":1,"data":{"list":[{"name":"USD","goods_key":"key","price":"9.90","coupon_status":%d,"extend":{"stock_count":2,"limit_count":"1","show_stock_type":0}}]}}`, couponEnabled)
		case "/shopApi/Shop/getUserChannel":
			result = `{"code":1,"data":[{"id":3,"show_name":"other"},{"id":4,"show_name":"支付宝"}]}`
		case "/shopApi/Shop/getGoodsPrice":
			require.Equal(t, map[string]any{"goods_key": "key", "quantity": float64(2), "coupon_code": "fixture", "channel_id": float64(4)}, params)
			result = fmt.Sprintf(`{"code":1,"data":{"coupon_available":%d,"original_amount":19.8,"coupon_price":"5.00","total_amount":"14.80"}}`, accepted)
		case "/shopApi/Pay/order":
			ordered++
			require.Equal(t, user.Email, params["contact"])
			require.Equal(t, float64(4), params["channel_id"])
			if visitor == "" {
				visitor = request.Header.Get("Visitorid")
			}
			require.NotEmpty(t, visitor)
			result = `{"code":1,"data":{"trade_no":"trade","total_amount":19.8,"payurl":"https://pay.example.org/checkout"}}`
			if discounted && params["coupon_code"] == "fixture" {
				result = `{"code":1,"data":{"trade_no":"trade","total_amount":14.8,"payurl":"https://pay.example.org/checkout"}}`
			}
		case "/shopApi/Pay/query":
			require.Equal(t, visitor, request.Header.Get("Visitorid"))
			result = `{"code":0}`
			if paid {
				result = `{"code":1}`
			}
		case "/shopApi/Order/info":
			require.True(t, paid)
			require.Equal(t, visitor, request.Header.Get("Visitorid"))
			require.Equal(t, "trade", params["trade_no"])
			result = `{"code":1,"data":{"status":1,"response":{"cards":["secret"]}}}`
			if ready {
				raw, err := json.Marshal(map[string]any{"code": 1, "data": map[string]any{"status": 1, "trade_no": deliveryTrade, "goods": map[string]string{"goods_key": deliveryKey}, "response": map[string]any{"cards": []string{"first", "second"}}}})
				require.NoError(t, err)
				result = string(raw)
			}
		default:
			t.Fatalf("unexpected endpoint %s", request.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})
	for _, invalid := range []struct {
		key   string
		count int
	}{{"foreign", 1}, {"key", 3}, {"key", 0}} {
		_, err := service.Create(ctx, user.ID, CatfkPurchase{Key: invalid.key, Quantity: invalid.count})
		require.Error(t, err)
	}
	input := CatfkPurchase{Key: "key", Quantity: 2, Coupon: "fixture"}
	couponEnabled = 0
	_, err = service.Quote(ctx, input)
	require.ErrorIs(t, err, errCatfkCoupon)
	_, err = service.Create(ctx, user.ID, input)
	require.ErrorIs(t, err, errCatfkCoupon)
	couponEnabled = 1
	quote, err := service.Quote(ctx, input)
	require.NoError(t, err)
	require.Equal(t, &CatfkQuote{Original: "19.8", Discount: "5.00", Total: "14.80"}, quote)
	_, err = service.Create(ctx, user.ID, input)
	require.ErrorIs(t, err, errCatfkPriceChanged)
	input.ExpectedTotal = "12"
	_, err = service.Create(ctx, user.ID, input)
	require.ErrorIs(t, err, errCatfkPriceChanged)
	input.ExpectedTotal = "14.8"
	accepted = 0
	_, err = service.Create(ctx, user.ID, input)
	require.ErrorIs(t, err, errCatfkCoupon)
	require.Zero(t, ordered)
	accepted = 1
	changed, err := service.Create(ctx, user.ID, input)
	require.ErrorIs(t, err, errCatfkPriceChanged)
	require.Nil(t, changed)
	discounted = true
	payment, err := service.Create(ctx, user.ID, input)
	require.NoError(t, err)
	require.Equal(t, json.Number("14.8"), payment.Total)
	require.Equal(t, "trade", payment.TradeNo)
	repeat, err := service.Create(ctx, user.ID, input)
	require.NoError(t, err)
	require.Equal(t, payment, repeat)
	_, err = service.Create(ctx, user.ID, CatfkPurchase{Key: "key", Quantity: 1})
	require.ErrorIs(t, err, errCatfkUpstream)
	_, err = service.Create(ctx, user.ID+1, CatfkPurchase{Key: "key", Quantity: 2})
	require.ErrorIs(t, err, errCatfkUpstream)
	before := requests
	_, err = service.Checkout(ctx, user.ID+1, "trade")
	require.Equal(t, "CATFK_ORDER_NOT_FOUND", infraerrors.Reason(err))
	_, err = service.Check(ctx, user.ID+1, "trade", true)
	require.Error(t, err)
	settings.values[SettingKeyCatfkShopURL] = "https://catfk.com/shop/other"
	_, err = service.Checkout(ctx, user.ID, "trade")
	require.Equal(t, "CATFK_ORDER_NOT_FOUND", infraerrors.Reason(err))
	_, err = service.Check(ctx, user.ID, "trade", true)
	require.Error(t, err)
	require.Equal(t, before, requests)
	settings.values[SettingKeyCatfkShopURL] = "https://catfk.com/shop/store/category"
	order, err := service.Check(ctx, user.ID, "trade", true)
	require.NoError(t, err)
	require.Equal(t, "pending", order.Status)
	paid = true
	order, err = service.Check(ctx, user.ID, "trade", false)
	require.NoError(t, err)
	require.Equal(t, "paid", order.Status)
	before = requests
	_, err = service.Checkout(ctx, user.ID, "trade")
	require.Equal(t, "CATFK_NOT_PENDING", infraerrors.Reason(err))
	require.Equal(t, before, requests)
	_, err = service.Check(ctx, user.ID, "trade", true)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "secret")
	require.Error(t, service.credit(ctx, user.ID, settings.values[SettingKeyCatfkShopURL], "trade", []string{"first", "missing"}))
	require.Zero(t, client.User.GetX(ctx, user.ID).Balance)
	order, err = service.load(ctx, user.ID, settings.values[SettingKeyCatfkShopURL], "trade")
	require.NoError(t, err)
	require.Equal(t, "paid", order.Status)
	codes.codesByCode["first"] = &RedeemCode{ID: 1, Status: StatusUnused, Type: RedeemTypeBalance, Value: 10}
	codes.useCalls = nil
	ready = true
	for _, ids := range [][2]string{{"", "key"}, {"trade", ""}, {"another", "key"}, {"trade", "other"}} {
		deliveryTrade, deliveryKey = ids[0], ids[1]
		_, err = service.Check(ctx, user.ID, "trade", true)
		require.ErrorIs(t, err, errCatfkUpstream)
		require.Zero(t, client.User.GetX(ctx, user.ID).Balance)
		require.Empty(t, codes.useCalls)
	}
	deliveryTrade, deliveryKey = "trade", "key"
	require.NoError(t, service.reconcile(ctx))
	order, err = service.load(ctx, user.ID, settings.values[SettingKeyCatfkShopURL], "trade")
	require.NoError(t, err)
	require.Equal(t, "redeemed", order.Status)
	require.Equal(t, 15.0, order.Amount)
	before = requests
	again, err := service.Check(ctx, user.ID, "trade", true)
	require.NoError(t, err)
	require.Equal(t, order, again)
	require.Equal(t, before, requests)
	require.NoError(t, service.credit(ctx, user.ID, settings.values[SettingKeyCatfkShopURL], "trade", []string{"first", "second"}))
	require.Len(t, codes.useCalls, 2)
	require.Equal(t, 15.0, client.User.GetX(ctx, user.ID).Balance)
	receiptRows, err := client.QueryContext(ctx, `SELECT CAST(receipt_redeem_ids AS TEXT),CAST(receipt_paid_amount AS TEXT) FROM catfk_orders WHERE trade_no='trade'`)
	require.NoError(t, err)
	defer func() { _ = receiptRows.Close() }()
	require.True(t, receiptRows.Next())
	var receiptIDs, paidAmount string
	require.NoError(t, receiptRows.Scan(&receiptIDs, &paidAmount))
	require.Equal(t, "{1,2}", receiptIDs)
	recordedPaid, err := json.Number(paidAmount).Float64()
	require.NoError(t, err)
	require.Equal(t, 14.8, recordedPaid)
}

func TestCatfkCreditLinksCardsRedeemedByHand(t *testing.T) {
	const shopURL = "https://catfk.com/shop/store"
	ordered := time.Now().UTC().Add(-time.Hour)
	after, before := ordered.Add(time.Minute), ordered.Add(-time.Minute)
	for _, test := range []struct {
		name          string
		cards         []string
		foreign       bool
		usedAt        time.Time
		linked        string
		status        string
		amount, added float64
		receipt       string
	}{
		{name: "card already redeemed by the buyer", cards: []string{"used"}, usedAt: after, linked: "{11}", status: "redeemed", amount: 10, receipt: "{1}"},
		{name: "remaining card is still credited", cards: []string{"used", "fresh"}, usedAt: after, status: "redeemed", amount: 15, added: 5, receipt: "{1,2}"},
		{name: "redeemed by someone else", cards: []string{"fresh", "used"}, foreign: true, usedAt: after, status: "paid", receipt: "{}"},
		{name: "redeemed before the order", cards: []string{"used"}, usedAt: before, status: "paid", receipt: "{}"},
		{name: "linked to another order", cards: []string{"used"}, usedAt: after, linked: "{7,1}", status: "paid", receipt: "{}"},
		{name: "same card delivered twice", cards: []string{"used", "used"}, usedAt: after, status: "paid", receipt: "{}"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			client := newPaymentConfigServiceTestClient(t)
			migration, err := os.ReadFile("../../migrations/431_catfk_orders.sql")
			require.NoError(t, err)
			for _, statement := range []string{string(migration), "ALTER TABLE catfk_orders ADD COLUMN receipt_redeem_ids TEXT NOT NULL DEFAULT '{}'"} {
				_, err = client.ExecContext(ctx, statement)
				require.NoError(t, err)
			}
			user, err := client.User.Create().SetEmail("user@example.org").SetPasswordHash("hash").SetBalance(10).Save(ctx)
			require.NoError(t, err)
			usedBy := user.ID
			if test.foreign {
				usedBy++
			}
			insert := `INSERT INTO catfk_orders (trade_no,user_id,shop_url,goods_key,quantity,visitor_id,status,created_at,receipt_redeem_ids) VALUES ($1,$2,$3,'key',1,'visitor',$4,$5,$6)`
			_, err = client.ExecContext(ctx, insert, "trade", user.ID, shopURL, "paid", ordered, "{}")
			require.NoError(t, err)
			if test.linked != "" {
				_, err = client.ExecContext(ctx, insert, "other", user.ID, shopURL, "redeemed", ordered, test.linked)
				require.NoError(t, err)
			}
			users := &mockUserRepo{getByIDUser: &User{ID: user.ID, Email: user.Email}}
			users.updateBalanceFn = func(ctx context.Context, id int64, amount float64) error {
				_, err := dbent.TxFromContext(ctx).Client().User.UpdateOneID(id).AddBalance(amount).Save(ctx)
				return err
			}
			codes := &paymentOrderLifecycleRedeemRepo{codesByCode: map[string]*RedeemCode{
				"used":  {ID: 1, Status: StatusUsed, Type: RedeemTypeBalance, Value: 10, UsedBy: &usedBy, UsedAt: &test.usedAt},
				"fresh": {ID: 2, Status: StatusUnused, Type: RedeemTypeBalance, Value: 5},
			}}
			service := NewCatfkService(nil, NewRedeemService(codes, users, nil, nil, nil, client, nil, nil))

			err = service.credit(ctx, user.ID, shopURL, "trade", test.cards)
			if test.status == "paid" {
				require.ErrorIs(t, err, errCatfkUpstream)
			} else {
				require.NoError(t, err)
				// Reconciliation may run again after the order is closed.
				require.NoError(t, service.credit(ctx, user.ID, shopURL, "trade", test.cards))
			}
			order, err := service.load(ctx, user.ID, shopURL, "trade")
			require.NoError(t, err)
			require.Equal(t, test.status, order.Status)
			require.Equal(t, test.amount, order.Amount)
			require.Equal(t, 10+test.added, client.User.GetX(ctx, user.ID).Balance)
			rows, err := client.QueryContext(ctx, `SELECT CAST(receipt_redeem_ids AS TEXT) FROM catfk_orders WHERE trade_no='trade'`)
			require.NoError(t, err)
			defer func() { _ = rows.Close() }()
			require.True(t, rows.Next())
			var receipt string
			require.NoError(t, rows.Scan(&receipt))
			require.Equal(t, test.receipt, receipt)
		})
	}
}

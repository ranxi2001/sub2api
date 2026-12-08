//go:build unit

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/bepusdt"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"github.com/v03413/bepusdt/app/model"
)

func TestBinancePricingAndSnapshot(t *testing.T) {
	cleanup, err := bepusdt.InitializeForTest(t.TempDir())
	require.NoError(t, err)
	defer cleanup()
	ctx := context.Background()
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6.6"}))
	cfg := &PaymentConfig{BalanceRechargeMultiplier: 7}
	quote := quoteRechargeBonus(cfg, 66, "CNY")
	require.Equal(t, 462.0, quote.Credited, "retain the existing CNY recharge multiplier")
	fx, err := quoteBinancePayment(ctx, "CNY", "66.00")
	require.NoError(t, err)
	require.Equal(t, "10.00000000", fx.BaseAmount)
	sel := &payment.InstanceSelection{ProviderKey: payment.TypeBinancePay, InstanceID: "1", Config: map[string]string{"receiverId": "123", "currency": "CNY", "apiKey": "private-api", "secretKey": "private-secret"}}
	snapshot := buildPaymentOrderProviderSnapshot(sel, CreateOrderRequest{binanceQuote: fx})
	snapshot["crypto_amount"] = "10.00012345"
	require.NotContains(t, fmt.Sprint(snapshot), "private-")
	order := &dbent.PaymentOrder{ProviderSnapshot: snapshot, PayAmount: 66}
	details := PaymentOrderBinanceDetails(order)
	require.Equal(t, "CNY", details.Currency)
	require.Equal(t, "66.00", details.FiatAmount)
	require.Equal(t, "6.6", details.Rate)
	require.Equal(t, "10.00012345", details.ExactAmount)
	// Changing the shared chain policy only affects a new order.
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6"}))
	newer, err := quoteBinancePayment(ctx, "CNY", "66.00")
	require.NoError(t, err)
	require.Equal(t, "11.00000000", newer.BaseAmount)
	require.Equal(t, "6.6", PaymentOrderBinanceDetails(order).Rate)
	require.Equal(t, "10.00012345", PaymentOrderBinanceDetails(order).ExactAmount)
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "binance_c2c", TradeType: "SELL", Adjustment: "-0.05"}))
	_, err = quoteBinancePayment(ctx, "CNY", "66.00")
	require.Error(t, err, "missing selected API quote must not reuse the manual lock")
	require.Error(t, validateProviderSnapshotMetadata(order, payment.TypeBinancePay, nil))
	require.Error(t, validateProviderSnapshotMetadata(order, payment.TypeBinancePay, map[string]string{"currency": "USDT", "receiver_id": "456"}))
	result := &payment.QueryOrderResponse{Amount: 10.00012345, Metadata: map[string]string{"currency": "USDT", "receiver_id": "123", "crypto_amount": "10.00012345"}}
	require.NoError(t, normalizeBinanceSettlement(order, result))
	require.Equal(t, 66.0, result.Amount)
	result.Amount = 10.00012344
	require.Error(t, normalizeBinanceSettlement(order, result))
}

func TestBinanceAmountPrefixKeepsQuoteAndSiteIsolation(t *testing.T) {
	for _, raw := range []string{"0.00000001", "1", "10.00012345", "10.00999999", "999999.99999999"} {
		amount := decimal.RequireFromString(raw)
		for prefix := 1; prefix <= 99; prefix++ {
			lo, hi, err := binanceAmountSlotBounds(amount, prefix)
			require.NoError(t, err)
			require.LessOrEqual(t, lo, hi)
			require.Equal(t, int64(prefix), (lo%1000000)/10000)
			require.Equal(t, int64(prefix), (hi%1000000)/10000)
			min := decimal.NewFromInt(lo).Div(decimal.NewFromInt(100000000))
			max := decimal.NewFromInt(hi).Div(decimal.NewFromInt(100000000))
			require.True(t, min.GreaterThanOrEqual(amount))
			require.True(t, max.Sub(amount).LessThan(decimal.RequireFromString("0.01")))
		}
	}
}

func binancePostgresTestService(t *testing.T) (*PaymentService, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("BINANCE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BINANCE_TEST_POSTGRES_DSN required")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("binance_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = admin.Close() })
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(context.Background()))
	raw, err := migrations.FS.ReadFile("410_binance_uid_payment.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = db.Exec(string(raw))
		require.NoError(t, err)
	}
	ensurePaymentAuditOrderActionUniqueIndex(t, context.Background(), client)
	return &PaymentService{entClient: client}, db
}

func TestBinancePostgresAccounting(t *testing.T) {
	s, db := binancePostgresTestService(t)
	ctx := context.Background()
	user, err := s.entClient.User.Create().SetEmail("uid-fixture@example.invalid").SetPasswordHash("fixture-only").Save(ctx)
	require.NoError(t, err)
	create := func(prefix string) (*dbent.PaymentOrder, error) {
		order, err := s.createOrderInTx(ctx, CreateOrderRequest{binanceQuote: &BinancePaymentQuote{BaseAmount: "10.00000000", Rate: "6.6", QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}, UserID: user.ID, PaymentType: payment.TypeBinancePay, OrderType: payment.OrderTypeBalance}, &User{ID: user.ID, Email: user.Email}, nil, &PaymentConfig{OrderTimeoutMin: 120, MaxPendingOrders: 64}, 10, 66, 0, 66, 0, &payment.InstanceSelection{ProviderKey: payment.TypeBinancePay, InstanceID: "1", Config: map[string]string{"currency": "CNY", "receiverId": "123", "amountPrefix": prefix}})
		return order, err
	}
	type result struct {
		o   *dbent.PaymentOrder
		err error
	}
	results := make(chan result, 16)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(prefix string) { defer wg.Done(); o, err := create(prefix); results <- result{o, err} }(strconv.Itoa(i%2 + 1))
	}
	wg.Wait()
	close(results)
	var orders []*dbent.PaymentOrder
	seen := map[string]bool{}
	for r := range results {
		require.NoError(t, r.err)
		amount := PaymentOrderBinanceDetails(r.o).ExactAmount
		require.False(t, seen[amount])
		seen[amount] = true
		units, err := payment.AmountToMinorUnit(amount, "USDT")
		require.NoError(t, err)
		require.Contains(t, []int64{1, 2}, (units%1000000)/10000)
		require.LessOrEqual(t, r.o.ExpiresAt.Sub(r.o.CreatedAt), time.Hour)
		var stored string
		require.NoError(t, db.QueryRow("SELECT pay_amount::text FROM payment_orders WHERE id=$1", r.o.ID).Scan(&stored))
		require.Equal(t, "66.00", stored, "merchant ledger retains fiat amount")
		orders = append(orders, r.o)
	}
	// One upstream transaction can be claimed by exactly one competing order.
	claims := make(chan result, len(orders))
	for _, o := range orders {
		wg.Add(1)
		go func(o *dbent.PaymentOrder) {
			defer wg.Done()
			claims <- result{o, s.claimBinanceReceipt(ctx, o, "shared-receipt")}
		}(o)
	}
	wg.Wait()
	close(claims)
	var winner *dbent.PaymentOrder
	successes := 0
	for r := range claims {
		if r.err == nil {
			successes++
			winner = r.o
		}
	}
	require.Equal(t, 1, successes)
	require.NoError(t, s.claimBinanceReceipt(ctx, winner, "shared-receipt"))
	require.Error(t, s.claimBinanceReceipt(ctx, winner, "different-receipt"))
	// Deleting an order does not release its receipt or its amount.
	require.NoError(t, s.entClient.PaymentOrder.DeleteOneID(winner.ID).Exec(ctx))
	next, err := create("1")
	require.NoError(t, err)
	require.Error(t, s.claimBinanceReceipt(ctx, next, "shared-receipt"))
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM binance_payment_allocations WHERE order_id=$1", winner.ID).Scan(&count))
	require.Equal(t, 1, count)
	// Actual balance fulfillment is idempotent, including delayed receipts for expired/cancelled orders.
	credited := 0.0
	users := &mockUserRepo{getByIDUser: &User{ID: user.ID}}
	users.updateBalanceFn = func(_ context.Context, _ int64, amount float64) error { credited += amount; return nil }
	repo := &paymentFulfillmentRedeemRepo{}
	s.userRepo = users
	s.redeemService = NewRedeemService(repo, users, nil, &paymentFulfillmentRedeemCacheStub{}, nil, s.entClient, nil, nil)
	for i, status := range []string{OrderStatusPending, OrderStatusExpired, OrderStatusCancelled} {
		o, err := create("1")
		require.NoError(t, err)
		o, err = s.entClient.PaymentOrder.UpdateOneID(o.ID).SetStatus(status).SetUpdatedAt(time.Now().Add(-2 * time.Hour)).Save(ctx)
		require.NoError(t, err)
		metadata := map[string]string{"currency": "USDT", "receiver_id": "123", "crypto_amount": PaymentOrderBinanceDetails(o).ExactAmount}
		trade := fmt.Sprintf("receipt-%d", i)
		short := decimal.NewFromFloat(o.PayAmount).Sub(decimal.NewFromFloat(0.01)).InexactFloat64()
		require.Error(t, s.confirmPayment(ctx, o.ID, trade, short, payment.TypeBinancePay, metadata))
		for range 2 {
			require.NoError(t, s.confirmPayment(ctx, o.ID, trade, o.PayAmount, payment.TypeBinancePay, metadata))
		}
		require.Equal(t, float64((i+1)*10), credited)
		reloaded, err := s.entClient.PaymentOrder.Get(ctx, o.ID)
		require.NoError(t, err)
		require.Equal(t, OrderStatusCompleted, reloaded.Status)
	}
}

func TestBinanceProviderValidation(t *testing.T) {
	require.NoError(t, validateProviderRequest(payment.TypeBinancePay, "UID", payment.TypeBinancePay))
	require.Error(t, validateProviderRequest(payment.TypeBinancePay, "UID", "stripe"))
	require.Equal(t, "CNY", paymentProviderConfigCurrency(payment.TypeBinancePay, nil))
	require.True(t, hasPendingOrderProtectedConfigChange(payment.TypeBinancePay,
		map[string]string{"receiverId": "123", "amountPrefix": "1"},
		map[string]string{"receiverId": "123", "amountPrefix": "2"}))
	amount, err := payment.AmountToMinorUnit("10.00012345", "USDT")
	require.NoError(t, err)
	require.Equal(t, int64(1000012345), amount)
	price, _, err := calculateCreateOrderPayAmountForOrderType(10, 0, "USDT", payment.OrderTypeSubscription, 7.2)
	require.NoError(t, err)
	require.Equal(t, "10.00", price, "USD subscriptions must not receive CNY conversion")
}

func TestBinancePostgresRecoveryProtectsProvider(t *testing.T) {
	svc, db := binancePostgresTestService(t)
	ctx := context.Background()
	user, err := svc.entClient.User.Create().SetEmail("recovery@example.invalid").SetPasswordHash("fixture-only").Save(ctx)
	require.NoError(t, err)
	cfg := &PaymentConfigService{entClient: svc.entClient}
	for _, status := range []string{OrderStatusExpired, OrderStatusCancelled} {
		order, err := svc.createOrderInTx(ctx, CreateOrderRequest{binanceQuote: &BinancePaymentQuote{BaseAmount: "10.00000000", Rate: "6.6", QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}, UserID: user.ID, PaymentType: payment.TypeBinancePay, OrderType: payment.OrderTypeBalance},
			&User{ID: user.ID, Email: user.Email}, nil, &PaymentConfig{MaxPendingOrders: 64}, 10, 10, 0, 10, 0,
			&payment.InstanceSelection{ProviderKey: payment.TypeBinancePay, InstanceID: "1", Config: map[string]string{"currency": "CNY", "receiverId": "123", "amountPrefix": "1"}})
		require.NoError(t, err)
		_, err = svc.entClient.PaymentOrder.UpdateOneID(order.ID).SetStatus(status).Save(ctx)
		require.NoError(t, err)
		count, err := cfg.countPendingOrders(ctx, 1)
		require.NoError(t, err)
		require.Equal(t, 1, count, "an interrupted receipt scan must retain its original provider")
		_, err = db.ExecContext(ctx, "UPDATE payment_orders SET created_at=$1 WHERE id=$2", time.Now().Add(-24*time.Hour), order.ID)
		require.NoError(t, err)
		count, err = cfg.countPendingOrders(ctx, 1)
		require.NoError(t, err)
		require.Zero(t, count)
	}
}

func TestBinanceCustomerDetailsHideRateAndCredentials(t *testing.T) {
	qr := "https://app.binance.com/uni-qr/fixture"
	order := &dbent.PaymentOrder{PayAmount: 66, QrCode: &qr, ProviderSnapshot: map[string]any{
		"provider_key": payment.TypeBinancePay, "merchant_id": "123", "currency": "CNY", "crypto_amount": "10.00012345", "crypto_rate": "6.6", "rate_quoted_at": "fixture-time",
	}}
	customer := PaymentOrderBinanceCustomerDetails(order)
	raw, err := json.Marshal(customer)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "rate")
	require.NotContains(t, string(raw), "quoted_at")
	require.Equal(t, qr, customer.ReceiveLink)
	require.Equal(t, "6.6", PaymentOrderBinanceDetails(order).Rate, "admin retains exchange evidence")
	require.True(t, isSensitiveProviderConfigField(payment.TypeBinancePay, "payApiKey"))
	require.True(t, isSensitiveProviderConfigField(payment.TypeBinancePay, "paySecretKey"))
}

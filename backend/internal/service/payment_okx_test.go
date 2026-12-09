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
	"sync/atomic"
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

func TestOKXPricingAndSnapshot(t *testing.T) {
	cleanup, err := bepusdt.InitializeForTest(t.TempDir())
	require.NoError(t, err)
	defer cleanup()
	ctx := context.Background()
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6.6"}))
	cfg := &PaymentConfig{BalanceRechargeMultiplier: 7}
	quote := quoteRechargeBonus(cfg, 66, "CNY")
	require.Equal(t, 462.0, quote.Credited, "retain the existing CNY recharge multiplier")
	fx, err := quoteOKXPayment(ctx, "CNY", "66.00")
	require.NoError(t, err)
	require.Equal(t, "10.00", fx.BaseAmount)
	sel := &payment.InstanceSelection{ProviderKey: payment.TypeOKXPay, InstanceID: "1", Config: map[string]string{"receiverId": "123", "currency": "CNY", "apiKey": "private-api", "secretKey": "private-secret"}}
	snapshot := buildPaymentOrderProviderSnapshot(sel, CreateOrderRequest{okxQuote: fx})
	snapshot["crypto_amount"] = "10.00"
	snapshot["payment_reference"] = "S2fixture"
	require.NotContains(t, fmt.Sprint(snapshot), "private-")
	order := &dbent.PaymentOrder{ProviderSnapshot: snapshot, PayAmount: 66, CreatedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Minute)}
	details := PaymentOrderOKXDetails(order)
	require.Equal(t, "CNY", details.Currency)
	require.Equal(t, "66.00", details.FiatAmount)
	require.Equal(t, "6.6", details.Rate)
	require.Equal(t, "10.00", details.ExactAmount)
	// Changing the shared chain policy only affects a new order.
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6"}))
	newer, err := quoteOKXPayment(ctx, "CNY", "66.00")
	require.NoError(t, err)
	require.Equal(t, "11.00", newer.BaseAmount)
	require.Equal(t, "6.6", PaymentOrderOKXDetails(order).Rate)
	require.Equal(t, "10.00", PaymentOrderOKXDetails(order).ExactAmount)
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "binance_c2c", TradeType: "SELL", Adjustment: "-0.05"}))
	_, err = quoteOKXPayment(ctx, "CNY", "66.00")
	require.Error(t, err, "missing selected API quote must not reuse the manual lock")
	require.Error(t, validateProviderSnapshotMetadata(order, payment.TypeOKXPay, nil))
	require.Error(t, validateProviderSnapshotMetadata(order, payment.TypeOKXPay, map[string]string{"currency": "USDT", "receiver_id": "456"}))
	result := &payment.QueryOrderResponse{Amount: 10.00, Metadata: map[string]string{"currency": "USDT", "receiver_id": "123", "crypto_amount": "10.00", "payment_reference": "", "transaction_time_ms": strconv.FormatInt(time.Now().UnixMilli(), 10)}}
	require.NoError(t, normalizeOKXSettlement(order, result))
	require.Equal(t, 66.0, result.Amount)
	result.Amount = 9.99
	require.Error(t, normalizeOKXSettlement(order, result))
}

func TestOKXQuoteRoundsToTwoDecimals(t *testing.T) {
	cleanup, err := bepusdt.InitializeForTest(t.TempDir())
	require.NoError(t, err)
	defer cleanup()
	ctx := context.Background()
	require.NoError(t, model.SaveRatePolicy(ctx, model.RatePolicy{Crypto: "USDT", Fiat: "CNY", Source: "manual", FixedRate: "6.6"}))
	for _, test := range []struct{ fiat, expected string }{{"66.00", "10.00"}, {"66.01", "10.01"}, {"0.01", "0.01"}} {
		quote, err := quoteOKXPayment(ctx, "CNY", test.fiat)
		require.NoError(t, err)
		require.Equal(t, test.expected, quote.BaseAmount)
	}
}

func okxPostgresTestService(t *testing.T) (*PaymentService, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("OKX_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("OKX_TEST_POSTGRES_DSN required")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("okx_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = admin.Close() })
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("application_name", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(context.Background()))
	raw, err := migrations.FS.ReadFile("411_okx_uid_payment.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = db.Exec(string(raw))
		require.NoError(t, err)
	}
	ensurePaymentAuditOrderActionUniqueIndex(t, context.Background(), client)
	_, err = client.PaymentProviderInstance.Create().SetProviderKey(payment.TypeOKXPay).SetName("fixture").SetConfig(`{"currency":"CNY","receiverId":"123"}`).SetSupportedTypes(payment.TypeOKXPay).SetEnabled(true).Save(context.Background())
	require.NoError(t, err)
	return &PaymentService{entClient: client}, db
}

func TestOKXPostgresAccounting(t *testing.T) {
	s, db := okxPostgresTestService(t)
	ctx := context.Background()
	user, err := s.entClient.User.Create().SetEmail("uid-fixture@example.invalid").SetPasswordHash("fixture-only").Save(ctx)
	require.NoError(t, err)
	var sequence atomic.Int64
	create := func() (*dbent.PaymentOrder, error) {
		user, err := s.entClient.User.Create().SetEmail(fmt.Sprintf("payer-%d@example.invalid", sequence.Add(1))).SetPasswordHash("fixture-only").Save(ctx)
		if err != nil {
			return nil, err
		}
		order, err := s.createOrderInTx(ctx, CreateOrderRequest{okxQuote: &OKXPaymentQuote{BaseAmount: "10.00", Rate: "6.6", QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}, UserID: user.ID, PaymentType: payment.TypeOKXPay, OrderType: payment.OrderTypeBalance}, &User{ID: user.ID, Email: user.Email}, nil, &PaymentConfig{OrderTimeoutMin: 120, MaxPendingOrders: 64}, 10, 66, 0, 66, 0, &payment.InstanceSelection{ProviderKey: payment.TypeOKXPay, InstanceID: "1", Config: map[string]string{"currency": "CNY", "receiverId": "123"}})
		return order, err
	}
	type result struct {
		o   *dbent.PaymentOrder
		err error
	}
	results := make(chan result, 16)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() { defer wg.Done(); o, err := create(); results <- result{o, err} }()
	}
	wg.Wait()
	close(results)
	var orders []*dbent.PaymentOrder
	seen := map[string]bool{}
	amountSeen := map[string]bool{}
	for r := range results {
		require.NoError(t, r.err)
		details := PaymentOrderOKXDetails(r.o)
		require.Regexp(t, `^10\.[0-9]{2}$`, details.ExactAmount)
		require.False(t, amountSeen[details.ExactAmount])
		amountSeen[details.ExactAmount] = true
		require.False(t, seen[details.Reference])
		seen[details.Reference] = true
		require.Regexp(t, `^S2[0-9a-f]{32}$`, details.Reference)
		require.InDelta(t, 5*time.Minute, r.o.ExpiresAt.Sub(r.o.CreatedAt), float64(time.Second))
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
			claims <- result{o, s.claimOKXReceipt(ctx, o, "shared-receipt")}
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
	require.NoError(t, s.claimOKXReceipt(ctx, winner, "shared-receipt"))
	require.Error(t, s.claimOKXReceipt(ctx, winner, "different-receipt"))
	// Deleting an order does not release its receipt or its reference.
	require.NoError(t, s.entClient.PaymentOrder.DeleteOneID(winner.ID).Exec(ctx))
	next, err := create()
	require.NoError(t, err)
	require.Error(t, s.claimOKXReceipt(ctx, next, "shared-receipt"))
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM okx_payment_allocations WHERE order_id=$1", winner.ID).Scan(&count))
	require.Equal(t, 1, count)
	// Actual balance fulfillment is idempotent, including delayed receipts for expired/cancelled orders.
	credited := 0.0
	users := &mockUserRepo{getByIDUser: &User{ID: user.ID}}
	users.updateBalanceFn = func(_ context.Context, _ int64, amount float64) error { credited += amount; return nil }
	repo := &paymentFulfillmentRedeemRepo{}
	s.userRepo = users
	s.redeemService = NewRedeemService(repo, users, nil, &paymentFulfillmentRedeemCacheStub{}, nil, s.entClient, nil, nil)
	for i, status := range []string{OrderStatusPending, OrderStatusExpired, OrderStatusCancelled} {
		o, err := create()
		require.NoError(t, err)
		o, err = s.entClient.PaymentOrder.UpdateOneID(o.ID).SetStatus(status).SetUpdatedAt(time.Now().Add(-2 * time.Hour)).Save(ctx)
		require.NoError(t, err)
		metadata := map[string]string{"currency": "USDT", "receiver_id": "123", "crypto_amount": PaymentOrderOKXDetails(o).ExactAmount, "payment_reference": "", "transaction_time_ms": strconv.FormatInt(time.Now().UnixMilli(), 10)}
		trade := fmt.Sprintf("receipt-%d", i)
		short := decimal.NewFromFloat(o.PayAmount).Sub(decimal.NewFromFloat(0.01)).InexactFloat64()
		require.Error(t, s.confirmPayment(ctx, o.ID, trade, short, payment.TypeOKXPay, metadata))
		for range 2 {
			require.NoError(t, s.confirmPayment(ctx, o.ID, trade, o.PayAmount, payment.TypeOKXPay, metadata))
		}
		require.Equal(t, float64((i+1)*10), credited)
		reloaded, err := s.entClient.PaymentOrder.Get(ctx, o.ID)
		require.NoError(t, err)
		require.Equal(t, OrderStatusCompleted, reloaded.Status)
	}
}

func TestOKXProviderValidation(t *testing.T) {
	require.NoError(t, validateProviderRequest(payment.TypeOKXPay, "UID", payment.TypeOKXPay))
	require.Error(t, validateProviderRequest(payment.TypeOKXPay, "UID", "stripe"))
	require.Equal(t, "CNY", paymentProviderConfigCurrency(payment.TypeOKXPay, nil))
	require.True(t, hasPendingOrderProtectedConfigChange(payment.TypeOKXPay,
		map[string]string{"receiverId": "123"},
		map[string]string{"receiverId": "456"}))
	amount, err := payment.AmountToMinorUnit("10.00", "USDT")
	require.NoError(t, err)
	require.Equal(t, int64(1000), amount)
	price, _, err := calculateCreateOrderPayAmountForOrderType(10, 0, "USDT", payment.OrderTypeSubscription, 7.2)
	require.NoError(t, err)
	require.Equal(t, "10.00", price, "USD subscriptions must not receive CNY conversion")
}

func TestOKXPostgresRecoveryProtectsProvider(t *testing.T) {
	svc, db := okxPostgresTestService(t)
	ctx := context.Background()
	user, err := svc.entClient.User.Create().SetEmail("recovery@example.invalid").SetPasswordHash("fixture-only").Save(ctx)
	require.NoError(t, err)
	cfg := &PaymentConfigService{entClient: svc.entClient}
	for _, status := range []string{OrderStatusExpired, OrderStatusCancelled} {
		order, err := svc.createOrderInTx(ctx, CreateOrderRequest{okxQuote: &OKXPaymentQuote{BaseAmount: "10.00", Rate: "6.6", QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}, UserID: user.ID, PaymentType: payment.TypeOKXPay, OrderType: payment.OrderTypeBalance},
			&User{ID: user.ID, Email: user.Email}, nil, &PaymentConfig{MaxPendingOrders: 64}, 10, 10, 0, 10, 0,
			&payment.InstanceSelection{ProviderKey: payment.TypeOKXPay, InstanceID: "1", Config: map[string]string{"currency": "CNY", "receiverId": "123"}})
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

func TestOKXCustomerDetailsHideRateAndCredentials(t *testing.T) {
	qr := "https://example.invalid/untrusted-qr"
	readyURL := "/payment/okx?order_id=42"
	order := &dbent.PaymentOrder{PayAmount: 66, PayURL: &readyURL, QrCode: &qr, ProviderSnapshot: map[string]any{
		"provider_key": payment.TypeOKXPay, "merchant_id": "123", "currency": "CNY", "crypto_amount": "10.00", "crypto_rate": "6.6", "rate_quoted_at": "fixture-time",
	}}
	require.Nil(t, PaymentOrderOKXCustomerDetails(nil))
	hidden := *order
	hidden.PayURL = nil
	require.Nil(t, PaymentOrderOKXCustomerDetails(&hidden))
	customer := PaymentOrderOKXCustomerDetails(order)
	raw, err := json.Marshal(customer)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "rate")
	require.NotContains(t, string(raw), "quoted_at")
	require.NotContains(t, string(raw), "receive_link")
	require.NotContains(t, string(raw), qr)
	require.Equal(t, "6.6", PaymentOrderOKXDetails(order).Rate, "admin retains exchange evidence")
}

func okxFixtureOrder(t *testing.T, s *PaymentService, userID int64, amount, ip string) *dbent.PaymentOrder {
	t.Helper()
	ctx := context.Background()
	fiat := decimal.RequireFromString(amount).Mul(decimal.RequireFromString("6.6")).InexactFloat64()
	req := CreateOrderRequest{UserID: userID, Amount: fiat, ClientIP: ip, PaymentType: payment.TypeOKXPay, OrderType: payment.OrderTypeBalance, okxQuote: &OKXPaymentQuote{BaseAmount: amount, Rate: "6.6", QuotedAt: time.Now().UTC().Format(time.RFC3339Nano)}}
	order, err := s.createOrderInTx(ctx, req, &User{ID: userID, Email: "fixture@example.invalid"}, nil, &PaymentConfig{MaxPendingOrders: 64}, 10, fiat, 0, fiat, 0, &payment.InstanceSelection{ProviderKey: payment.TypeOKXPay, InstanceID: "1", Config: map[string]string{"currency": "CNY", "receiverId": "123"}})
	require.NoError(t, err)
	return order
}
func TestOKXPostgresNoNoteUniquenessAndClaim(t *testing.T) {
	svc, db := okxPostgresTestService(t)
	ctx := context.Background()
	user := func(name string) int64 {
		u, err := svc.entClient.User.Create().SetEmail(name + "@example.invalid").SetPasswordHash("fixture-only").Save(ctx)
		require.NoError(t, err)
		return u.ID
	}
	single := okxFixtureOrder(t, svc, user("single"), "10.00", "192.0.2.1")
	metadata := func(o *dbent.PaymentOrder) map[string]string {
		return map[string]string{"currency": "USDT", "receiver_id": "123", "crypto_amount": PaymentOrderOKXDetails(o).ExactAmount, "payment_reference": "", "transaction_time_ms": strconv.FormatInt(time.Now().UnixMilli(), 10)}
	}
	proof := metadata(single)
	require.NoError(t, svc.claimOKXReceiptWithMetadata(ctx, single, "one-no-note", proof))
	require.NoError(t, svc.claimOKXReceiptWithMetadata(ctx, single, "one-no-note", proof))
	a := okxFixtureOrder(t, svc, user("overlap-a"), "20.00", "192.0.2.2")
	b := okxFixtureOrder(t, svc, user("overlap-b"), "20.00", "192.0.2.3")
	require.Equal(t, "20.00", PaymentOrderOKXDetails(a).ExactAmount)
	require.Equal(t, "20.01", PaymentOrderOKXDetails(b).ExactAmount)
	// Simulate an imported historical collision. Ambiguous receipts cannot claim
	// either order, including after the competing order is deleted.
	_, err := db.ExecContext(ctx, "UPDATE okx_payment_allocations SET amount_cents=2000 WHERE order_id=$1", b.ID)
	require.NoError(t, err)
	proof = metadata(a)
	require.Error(t, svc.claimOKXReceiptWithMetadata(ctx, a, "ambiguous", proof))
	require.NoError(t, svc.entClient.PaymentOrder.DeleteOneID(b.ID).Exec(ctx))
	require.Error(t, svc.claimOKXReceiptWithMetadata(ctx, a, "ambiguous", proof))
	proof["verified_okx_order_id"] = "123456789012345678"
	require.Error(t, svc.claimOKXReceiptWithMetadata(ctx, a, "ambiguous", proof), "unrecognized metadata cannot bypass unique amount allocation")
	// Cancelled amounts stay reserved; a new order cannot inherit a late receipt.
	_, err = svc.entClient.PaymentOrder.UpdateOneID(a.ID).SetStatus(OrderStatusCancelled).Save(ctx)
	require.NoError(t, err)
	next := okxFixtureOrder(t, svc, user("next"), "20.00", "192.0.2.4")
	require.Equal(t, "20.01", PaymentOrderOKXDetails(next).ExactAmount)
	bad := metadata(next)
	bad["verified_okx_order_id"] = "123456789012345678"
	require.Error(t, svc.claimOKXReceiptWithMetadata(ctx, next, "one-no-note", bad), "one receipt can never credit another order")
}
func TestOKXPostgresAdmissionReuseAndRateLimits(t *testing.T) {
	svc, db := okxPostgresTestService(t)
	ctx := context.Background()
	u, err := svc.entClient.User.Create().SetEmail("admission@example.invalid").SetPasswordHash("fixture-only").Save(ctx)
	require.NoError(t, err)
	first := okxFixtureOrder(t, svc, u.ID, "10.00", "192.0.2.10")
	first, err = svc.entClient.PaymentOrder.UpdateOneID(first.ID).SetPayURL("/payment/okx?order_id=" + strconv.FormatInt(first.ID, 10)).Save(ctx)
	require.NoError(t, err)
	req := CreateOrderRequest{UserID: u.ID, Amount: 66, PaymentType: payment.TypeOKXPay, OrderType: payment.OrderTypeBalance}
	reused, err := findOKXPendingOrder(ctx, svc.entClient, req)
	require.NoError(t, err)
	require.Equal(t, first.ID, reused.ID)
	require.Equal(t, first.ExpiresAt, reused.ExpiresAt)
	req.Amount = 67
	_, err = findOKXPendingOrder(ctx, svc.entClient, req)
	require.Error(t, err)
	// Cancellation does not reset per-user creation allowance.
	for i := 0; i < 4; i++ {
		_, err = svc.entClient.PaymentOrder.UpdateOneID(first.ID).SetStatus(OrderStatusCancelled).Save(ctx)
		require.NoError(t, err)
		first = okxFixtureOrder(t, svc, u.ID, "10.00", "192.0.2.10")
	}
	tx, err := svc.entClient.Tx(ctx)
	require.NoError(t, err)
	require.Error(t, checkOKXCreationRate(ctx, tx, u.ID, "192.0.2.10"))
	require.NoError(t, tx.Rollback())
	// Other users are limited by a shared source IP even across deleted orders.
	_, err = db.ExecContext(ctx, `INSERT INTO okx_payment_allocations(receiver_id,reference,order_id,amount_cents,starts_at,expires_at,user_id,client_ip) SELECT '123','flood-'||n,100000+n,3000+n,NOW(),NOW()+interval '30 minutes',200000+n,'192.0.2.99' FROM generate_series(1,30) n`)
	require.NoError(t, err)
	tx, err = svc.entClient.Tx(ctx)
	require.NoError(t, err)
	require.Error(t, checkOKXCreationRate(ctx, tx, 999999, "192.0.2.99"))
	require.NoError(t, tx.Rollback())
}

func (s *PaymentService) claimOKXReceipt(ctx context.Context, order *dbent.PaymentOrder, tradeNo string) error {
	d := PaymentOrderOKXDetails(order)
	if d == nil {
		return fmt.Errorf("okx receipt identity is missing")
	}
	return s.claimOKXReceiptWithMetadata(ctx, order, tradeNo, map[string]string{"crypto_amount": d.ExactAmount, "payment_reference": "", "transaction_time_ms": strconv.FormatInt(time.Now().UnixMilli(), 10)})
}

func TestOKXPostgresConfigSecretsAndProxyUpdates(t *testing.T) {
	svc, _ := okxPostgresTestService(t)
	ctx := context.Background()
	cfg := &PaymentConfigService{entClient: svc.entClient}
	original := map[string]string{"apiKey": "fixture-api", "secretKey": "fixture-secret", "passphrase": "fixture-passphrase", "receiverId": "123", "proxyUrl": "http://fixture-user:fixture-password@127.0.0.1:7890", "currency": "CNY"}
	stored, err := cfg.encryptConfig(original)
	require.NoError(t, err)
	inst, err := svc.entClient.PaymentProviderInstance.Create().SetProviderKey(payment.TypeOKXPay).SetName("OKX fixture").SetConfig(stored).SetSupportedTypes(payment.TypeOKXPay).Save(ctx)
	require.NoError(t, err)
	masked, err := cfg.decryptAndMaskConfig(payment.TypeOKXPay, stored)
	require.NoError(t, err)
	for _, key := range []string{"apiKey", "secretKey", "passphrase", "proxyUrl"} {
		require.NotContains(t, masked, key)
	}
	require.Equal(t, "123", masked["receiverId"])
	merged, err := cfg.mergeConfig(ctx, inst.ID, map[string]string{"apiKey": "", "secretKey": "", "passphrase": ""})
	require.NoError(t, err)
	require.Equal(t, original, merged)
	merged, err = cfg.mergeConfig(ctx, inst.ID, map[string]string{"proxyUrl": ""})
	require.NoError(t, err)
	require.Empty(t, merged["proxyUrl"])
	require.Equal(t, original["passphrase"], merged["passphrase"])
	require.False(t, hasPendingOrderProtectedConfigChange(payment.TypeOKXPay, original, merged))
	merged["passphrase"] = "replacement"
	require.True(t, hasPendingOrderProtectedConfigChange(payment.TypeOKXPay, original, merged))
	redacted := RedactAuditBody([]byte(`{"config":{"apiKey":"fixture-api","secretKey":"fixture-secret","passphrase":"fixture-passphrase","proxyUrl":"http://fixture-user:fixture-password@localhost:7890"}}`), "application/json")
	for _, secret := range []string{"fixture-api", "fixture-secret", "fixture-passphrase", "fixture-password"} {
		require.NotContains(t, redacted, secret)
	}
}

package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyutil"
	"github.com/shopspring/decimal"
)

const binanceAPIBase = "https://api.binance.com"

// BinancePay reconciles personal C2C receipts. It never sends money or trades,
// and does not accept merchant webhooks or payer-supplied transaction claims.
type BinancePay struct {
	receiveLink                   string
	apiKey, secretKey, receiverID string
	proxyURL                      string
	currency                      string
	httpClient                    *http.Client
	apiBase                       string // Fixed in production; injectable only by package tests.
}

func NewBinancePay(_ string, cfg map[string]string) (*BinancePay, error) {
	for _, k := range []string{"apiKey", "secretKey", "receiverId"} {
		if strings.TrimSpace(cfg[k]) == "" {
			return nil, fmt.Errorf("binance pay config missing %s", k)
		}
	}
	receiveLink := strings.TrimSpace(cfg["receiveLink"])
	if receiveLink != "" && !ValidBinanceReceiveLink(receiveLink) {
		return nil, fmt.Errorf("invalid binance receive link")
	}
	if raw := strings.TrimSpace(cfg["orderTimeoutMinutes"]); raw != "" {
		minutes, err := strconv.Atoi(raw)
		if err != nil || minutes < 1 || minutes > 60 {
			return nil, fmt.Errorf("binance order timeout must be 1–60 minutes")
		}
	}
	currency, err := payment.NormalizePaymentCurrency(cfg["currency"])
	if err != nil {
		return nil, err
	}
	switch currency {
	case "CNY", "USD", "EUR", "GBP", "JPY":
	default:
		return nil, fmt.Errorf("unsupported Binance UID pricing currency")
	}
	receiverID := strings.TrimSpace(cfg["receiverId"])
	if uid, err := strconv.ParseUint(receiverID, 10, 64); err != nil || uid == 0 || strconv.FormatUint(uid, 10) != receiverID {
		return nil, fmt.Errorf("binance pay receiverId must be a Binance UID")
	}
	proxyURL, parsedProxyURL, err := proxyurl.Parse(cfg["proxyUrl"])
	if err != nil {
		return nil, fmt.Errorf("invalid Binance Pay proxy URL")
	}
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if parsedProxyURL != nil {
		baseTransport, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil, fmt.Errorf("binance pay default transport is unavailable")
		}
		transport := baseTransport.Clone()
		// An explicitly configured proxy replaces any process-level proxy.
		transport.Proxy = nil
		// Providers can be constructed per order; do not leave an idle pool per lookup.
		transport.DisableKeepAlives = true
		if err := proxyutil.ConfigureTransportProxy(transport, parsedProxyURL); err != nil {
			return nil, fmt.Errorf("invalid Binance Pay proxy configuration")
		}
		client.Transport = transport
	}
	return &BinancePay{receiveLink: receiveLink, apiKey: strings.TrimSpace(cfg["apiKey"]), secretKey: strings.TrimSpace(cfg["secretKey"]), receiverID: receiverID, proxyURL: proxyURL, currency: currency, apiBase: binanceAPIBase, httpClient: client}, nil
}

func (*BinancePay) Name() string        { return "Binance Pay (USDT)" }
func (*BinancePay) ProviderKey() string { return payment.TypeBinancePay }
func (*BinancePay) SupportedTypes() []payment.PaymentType {
	return []payment.PaymentType{payment.TypeBinancePay}
}
func (b *BinancePay) MerchantIdentityMetadata() map[string]string {
	return map[string]string{"receiver_id": b.receiverID, "currency": "USDT"}
}
func (b *BinancePay) CreatePayment(ctx context.Context, req payment.CreatePaymentRequest) (*payment.CreatePaymentResponse, error) {
	if req.LocalOrderID <= 0 {
		return nil, fmt.Errorf("binance pay local order is required")
	}
	if err := b.validateAccount(ctx); err != nil {
		return nil, err
	}
	return &payment.CreatePaymentResponse{Currency: b.currency, QRCode: b.receiveLink, PayURL: "/payment/binance?order_id=" + strconv.FormatInt(req.LocalOrderID, 10)}, nil
}
func (*BinancePay) QueryOrder(context.Context, string) (*payment.QueryOrderResponse, error) {
	return nil, fmt.Errorf("binance pay requires the original order amount and time window")
}
func (*BinancePay) VerifyNotification(context.Context, string, map[string]string) (*payment.PaymentNotification, error) {
	return nil, fmt.Errorf("personal Binance Pay does not support payment webhooks")
}
func (*BinancePay) Refund(context.Context, payment.RefundRequest) (*payment.RefundResponse, error) {
	return nil, fmt.Errorf("binance pay refunds require manual handling")
}

type binanceReceipt struct {
	OrderID         string `json:"orderId"`
	Note            string `json:"note"`
	OrderType       string `json:"orderType"`
	TransactionID   string `json:"transactionId"`
	TransactionTime int64  `json:"transactionTime"`
	Amount          string `json:"amount"`
	Currency        string `json:"currency"`
	ReceiverInfo    struct {
		// Binance returns numeric UIDs; retain quoted-number compatibility and
		// exact digits without a float64 conversion before recipient matching.
		BinanceID json.Number `json:"binanceId"`
	} `json:"receiverInfo"`
}

func (b *BinancePay) request(ctx context.Context, path string, params url.Values, signed bool, target any) error {
	if params == nil {
		params = url.Values{}
	}
	query := params.Encode()
	if signed {
		mac := hmac.New(sha256.New, []byte(b.secretKey))
		_, _ = mac.Write([]byte(query))
		query += "&signature=" + hex.EncodeToString(mac.Sum(nil))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.apiBase+path+"?"+query, nil)
	if err != nil {
		return fmt.Errorf("binance pay request could not be created")
	}
	if signed {
		req.Header.Set("X-MBX-APIKEY", b.apiKey)
	}
	resp, err := b.httpClient.Do(req)
	// net/http errors include the signed URL; never propagate them to logs.
	if err != nil {
		return fmt.Errorf("binance pay connection failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("binance pay HTTP status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil || len(raw) > 2<<20 {
		return fmt.Errorf("binance pay response is invalid")
	}
	if err = json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("binance pay response is invalid")
	}
	return nil
}

// A bounded, per-credential cache combines polling from the worker and open
// checkouts. Failed requests are cached briefly as well to respect rate limits.
type binanceReceiptCache struct {
	// refs includes callers waiting for mu and is protected by the store mutex.
	refs  int
	mu    sync.Mutex
	until time.Time
	rows  []binanceReceipt
	err   error
}

type binanceReceiptCacheStore struct {
	sync.Mutex
	entries map[[32]byte]*binanceReceiptCache
	now     func() time.Time
}

var binanceReceiptCaches = binanceReceiptCacheStore{
	entries: make(map[[32]byte]*binanceReceiptCache),
	now:     time.Now,
}

func (c *binanceReceiptCacheStore) acquire(b *BinancePay) (*binanceReceiptCache, error) {
	key := sha256.Sum256([]byte(b.apiBase + "\x00" + b.proxyURL + "\x00" + b.apiKey + "\x00" + b.secretKey))
	c.Lock()
	defer c.Unlock()
	cache := c.entries[key]
	if cache == nil {
		if len(c.entries) >= 128 {
			now := c.now()
			for key, entry := range c.entries {
				// With no references, no caller can read or update until.
				// Release publishes the last update under this same mutex.
				if entry.refs == 0 && !now.Before(entry.until) {
					delete(c.entries, key)
				}
			}
			if len(c.entries) >= 128 {
				return nil, fmt.Errorf("binance pay receipt cache is full; retry after cached requests expire")
			}
		}
		cache = &binanceReceiptCache{}
		c.entries[key] = cache
	}
	// Pin before dropping the store lock, including the gap before cache.mu.Lock.
	cache.refs++
	return cache, nil
}

func (c *binanceReceiptCacheStore) release(cache *binanceReceiptCache) {
	c.Lock()
	cache.refs--
	c.Unlock()
}

func (b *BinancePay) recentReceipts(ctx context.Context) ([]binanceReceipt, error) {
	return binanceReceiptCaches.recentReceipts(ctx, b)
}

func (c *binanceReceiptCacheStore) recentReceipts(ctx context.Context, b *BinancePay) ([]binanceReceipt, error) {
	cache, err := c.acquire(b)
	if err != nil {
		return nil, err
	}
	defer c.release(cache)
	return cache.recentReceipts(ctx, b, c.now)
}

// The caller must retain a store reference until this method returns.
func (cache *binanceReceiptCache) recentReceipts(ctx context.Context, b *BinancePay, now func() time.Time) ([]binanceReceipt, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if now().Before(cache.until) {
		return cache.rows, cache.err
	}
	var clock struct {
		ServerTime int64 `json:"serverTime"`
	}
	err := b.request(ctx, "/api/v3/time", nil, false, &clock)
	var rows []binanceReceipt
	if err == nil && clock.ServerTime <= 0 {
		err = fmt.Errorf("binance pay clock is invalid")
	}
	if err == nil {
		budget := 16
		rows, err = b.readReceiptWindow(ctx, clock.ServerTime-24*60*60*1000, clock.ServerTime, &budget)
	}
	cache.rows, cache.err, cache.until = rows, err, now().Add(10*time.Second)
	return rows, err
}

func (b *BinancePay) readReceiptWindow(ctx context.Context, start, end int64, budget *int) ([]binanceReceipt, error) {
	if *budget <= 0 {
		return nil, fmt.Errorf("binance pay history exceeds safe query limit; manual reconciliation required")
	}
	*budget--
	var clock struct {
		ServerTime int64 `json:"serverTime"`
	}
	if err := b.request(ctx, "/api/v3/time", nil, false, &clock); err != nil {
		return nil, err
	}
	params := url.Values{"startTime": {strconv.FormatInt(start, 10)}, "endTime": {strconv.FormatInt(end, 10)}, "limit": {"100"}, "timestamp": {strconv.FormatInt(clock.ServerTime, 10)}, "recvWindow": {"10000"}}
	var result struct {
		Code    string           `json:"code"`
		Success bool             `json:"success"`
		Data    []binanceReceipt `json:"data"`
	}
	if err := b.request(ctx, "/sapi/v1/pay/transactions", params, true, &result); err != nil {
		return nil, err
	}
	if result.Code != "000000" || !result.Success || result.Data == nil {
		return nil, fmt.Errorf("binance pay history request was not successful")
	}
	if len(result.Data) < 100 {
		return result.Data, nil
	}
	// Never advance a timestamp cursor past records sharing the same millisecond.
	if start >= end {
		return nil, fmt.Errorf("binance pay history is ambiguous; manual reconciliation required")
	}
	mid := start + (end-start)/2
	left, err := b.readReceiptWindow(ctx, start, mid, budget)
	if err != nil {
		return nil, err
	}
	right, err := b.readReceiptWindow(ctx, mid+1, end, budget)
	if err != nil {
		return nil, err
	}
	return append(left, right...), nil
}

func (b *BinancePay) QueryPaymentOrder(ctx context.Context, order payment.OrderQueryRequest) (*payment.QueryOrderResponse, error) {
	if order.CreatedAt.IsZero() || !order.ExpiresAt.After(order.CreatedAt) {
		return nil, fmt.Errorf("binance pay order time window is invalid")
	}
	if time.Since(order.CreatedAt) > 23*time.Hour {
		if !order.ExpiresAt.After(time.Now()) {
			return nil, fmt.Errorf("binance pay order requires manual reconciliation")
		}
		// A configured checkout may outlive the shared recent-history cache.
		budget := 16
		rows, err := b.readReceiptWindow(ctx, order.CreatedAt.UnixMilli(), time.Now().UnixMilli(), &budget)
		if err != nil {
			return nil, err
		}
		return matchBinanceReceipt(rows, b.receiverID, order)
	}
	rows, err := b.recentReceipts(ctx)
	if err != nil {
		return nil, err
	}
	return matchBinanceReceipt(rows, b.receiverID, order)
}

func matchBinanceReceipt(rows []binanceReceipt, receiverID string, order payment.OrderQueryRequest) (*payment.QueryOrderResponse, error) {
	expected, err := decimal.NewFromString(order.Amount)
	if err != nil || !expected.IsPositive() || !expected.Equal(expected.Truncate(2)) || order.Reference == "" {
		return nil, fmt.Errorf("invalid Binance Pay order amount")
	}
	var found *binanceReceipt
	for i := range rows {
		r := &rows[i]
		if (order.BinanceOrderID != "" && r.OrderID != order.BinanceOrderID) || (r.Note != "" && r.Note != order.Reference) || r.OrderType != "C2C" || r.Currency != "USDT" || r.TransactionID == "" || r.ReceiverInfo.BinanceID.String() != receiverID || r.TransactionTime < order.CreatedAt.UnixMilli() || r.TransactionTime > order.ExpiresAt.UnixMilli() {
			continue
		}
		amount, err := decimal.NewFromString(r.Amount)
		if err != nil || !amount.IsPositive() || !amount.Equal(expected) {
			continue
		}
		if found != nil && found.TransactionID != r.TransactionID {
			return nil, fmt.Errorf("multiple Binance Pay receipts match; manual reconciliation required")
		}
		found = r
	}
	if found == nil {
		return &payment.QueryOrderResponse{Status: payment.ProviderStatusPending}, nil
	}
	metadata := map[string]string{"currency": "USDT", "receiver_id": receiverID, "crypto_amount": expected.StringFixed(2), "payment_reference": found.Note, "transaction_time_ms": strconv.FormatInt(found.TransactionTime, 10)}
	if order.BinanceOrderID != "" {
		metadata["verified_binance_order_id"] = found.OrderID
	}
	return &payment.QueryOrderResponse{Status: payment.ProviderStatusPaid, TradeNo: found.TransactionID, Amount: expected.InexactFloat64(), PaidAt: time.UnixMilli(found.TransactionTime).UTC().Format(time.RFC3339), Metadata: metadata}, nil
}

// Check identity before displaying payment instructions, not after money is sent.
func (b *BinancePay) validateAccount(ctx context.Context) error {
	var clock struct {
		ServerTime int64 `json:"serverTime"`
	}
	if err := b.request(ctx, "/api/v3/time", nil, false, &clock); err != nil {
		return err
	}
	params := url.Values{"timestamp": {strconv.FormatInt(clock.ServerTime, 10)}, "recvWindow": {"10000"}}
	var permissions map[string]json.RawMessage
	if err := b.request(ctx, "/sapi/v1/account/apiRestrictions", params, true, &permissions); err != nil {
		return err
	}
	reading := false
	for k, v := range permissions {
		enabled := false
		_ = json.Unmarshal(v, &enabled)
		if k == "enableReading" {
			reading = enabled
			continue
		}
		if enabled && (strings.HasPrefix(k, "enable") && k != "enableFixReadOnly" || k == "permitsUniversalTransfer") {
			return fmt.Errorf("binance pay requires a read-only API key")
		}
	}
	if !reading {
		return fmt.Errorf("binance pay reading permission is required")
	}
	if err := b.request(ctx, "/api/v3/time", nil, false, &clock); err != nil {
		return err
	}
	params.Set("timestamp", strconv.FormatInt(clock.ServerTime, 10))
	params.Set("omitZeroBalances", "true")
	var account struct {
		UID json.Number `json:"uid"`
	}
	if err := b.request(ctx, "/api/v3/account", params, true, &account); err != nil {
		return err
	}
	if account.UID.String() != b.receiverID {
		return fmt.Errorf("binance pay recipient UID does not match the API account")
	}
	return nil
}

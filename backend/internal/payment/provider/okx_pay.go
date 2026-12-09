package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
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

const okxAPIBase = "https://www.okx.com"

// OKXPay reconciles internal-transfer deposits. It never sends money or trades,
// and does not accept merchant webhooks or payer-supplied transaction claims.
type OKXPay struct {
	passphrase, proxyURL          string
	apiKey, secretKey, receiverID string
	currency                      string
	httpClient                    *http.Client
	apiBase                       string // Fixed in production; injectable only by package tests.
}

func NewOKXPay(_ string, cfg map[string]string) (*OKXPay, error) {
	for _, k := range []string{"apiKey", "secretKey", "passphrase", "receiverId"} {
		if strings.TrimSpace(cfg[k]) == "" {
			return nil, fmt.Errorf("okx pay config missing %s", k)
		}
	}
	if raw := strings.TrimSpace(cfg["orderTimeoutMinutes"]); raw != "" {
		minutes, err := strconv.Atoi(raw)
		if err != nil || minutes < 1 || minutes > 60 {
			return nil, fmt.Errorf("okx order timeout must be 1–60 minutes")
		}
	}
	currency, err := payment.NormalizePaymentCurrency(cfg["currency"])
	if err != nil {
		return nil, err
	}
	switch currency {
	case "CNY", "USD", "EUR", "GBP", "JPY":
	default:
		return nil, fmt.Errorf("unsupported OKX UID pricing currency")
	}
	receiverID := strings.TrimSpace(cfg["receiverId"])
	if uid, err := strconv.ParseUint(receiverID, 10, 64); err != nil || uid == 0 || strconv.FormatUint(uid, 10) != receiverID {
		return nil, fmt.Errorf("okx pay receiverId must be a OKX UID")
	}
	proxyURL, parsedProxyURL, err := proxyurl.Parse(cfg["proxyUrl"])
	if err != nil {
		return nil, fmt.Errorf("invalid OKX proxy URL")
	}
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if parsedProxyURL != nil {
		baseTransport, ok := http.DefaultTransport.(*http.Transport)
		if !ok || baseTransport == nil {
			return nil, fmt.Errorf("OKX default transport is unavailable")
		}
		transport := baseTransport.Clone()
		transport.Proxy = nil
		transport.DisableKeepAlives = true
		if err := proxyutil.ConfigureTransportProxy(transport, parsedProxyURL); err != nil {
			return nil, fmt.Errorf("invalid OKX proxy configuration")
		}
		client.Transport = transport
	}
	return &OKXPay{apiKey: strings.TrimSpace(cfg["apiKey"]), secretKey: strings.TrimSpace(cfg["secretKey"]), passphrase: strings.TrimSpace(cfg["passphrase"]), receiverID: receiverID, proxyURL: proxyURL, currency: currency, apiBase: okxAPIBase, httpClient: client}, nil
}

func (*OKXPay) Name() string        { return "OKX Pay (USDT)" }
func (*OKXPay) ProviderKey() string { return payment.TypeOKXPay }
func (*OKXPay) SupportedTypes() []payment.PaymentType {
	return []payment.PaymentType{payment.TypeOKXPay}
}
func (b *OKXPay) MerchantIdentityMetadata() map[string]string {
	return map[string]string{"receiver_id": b.receiverID, "currency": "USDT"}
}
func (b *OKXPay) CreatePayment(ctx context.Context, req payment.CreatePaymentRequest) (*payment.CreatePaymentResponse, error) {
	if req.LocalOrderID <= 0 {
		return nil, fmt.Errorf("okx pay local order is required")
	}
	if err := b.validateAccount(ctx); err != nil {
		return nil, err
	}
	return &payment.CreatePaymentResponse{Currency: b.currency, PayURL: "/payment/okx?order_id=" + strconv.FormatInt(req.LocalOrderID, 10)}, nil
}
func (*OKXPay) QueryOrder(context.Context, string) (*payment.QueryOrderResponse, error) {
	return nil, fmt.Errorf("okx pay requires the original order amount and time window")
}
func (*OKXPay) VerifyNotification(context.Context, string, map[string]string) (*payment.PaymentNotification, error) {
	return nil, fmt.Errorf("personal OKX Pay does not support payment webhooks")
}
func (*OKXPay) Refund(context.Context, payment.RefundRequest) (*payment.RefundResponse, error) {
	return nil, fmt.Errorf("okx pay refunds require manual handling")
}

type okxReceipt struct {
	DepositID        string `json:"depId"`
	FromWithdrawalID string `json:"fromWdId"`
	Timestamp        string `json:"ts"`
	Amount           string `json:"amt"`
	Currency         string `json:"ccy"`
	State            string `json:"state"`
}

// Every production request is a GET to the fixed OKX host. Upstream text and
// transport errors may contain credentials, so only local errors are returned.
func (b *OKXPay) request(ctx context.Context, path string, params url.Values, signed bool, target any) error {
	if q := params.Encode(); q != "" {
		path += "?" + q
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.apiBase+path, nil)
	if err != nil {
		return fmt.Errorf("OKX request could not be created")
	}
	if signed {
		now, err := b.serverTime(ctx)
		if err != nil {
			return err
		}
		timestamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
		mac := hmac.New(sha256.New, []byte(b.secretKey))
		_, _ = mac.Write([]byte(timestamp + http.MethodGet + path))
		req.Header.Set("OK-ACCESS-KEY", b.apiKey)
		req.Header.Set("OK-ACCESS-PASSPHRASE", b.passphrase)
		req.Header.Set("OK-ACCESS-TIMESTAMP", timestamp)
		req.Header.Set("OK-ACCESS-SIGN", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}
	resp, err := b.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("OKX connection failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("OKX HTTP status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return fmt.Errorf("invalid OKX response")
	}
	var envelope struct {
		Code string          `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code != "0" || len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return fmt.Errorf("OKX request was not successful")
	}
	if json.Unmarshal(envelope.Data, target) != nil {
		return fmt.Errorf("invalid OKX response data")
	}
	return nil
}

func (b *OKXPay) serverTime(ctx context.Context) (time.Time, error) {
	var rows []struct {
		TS string `json:"ts"`
	}
	if err := b.request(ctx, "/api/v5/public/time", nil, false, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) != 1 {
		return time.Time{}, fmt.Errorf("invalid OKX clock")
	}
	ms, err := strconv.ParseInt(rows[0].TS, 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}, fmt.Errorf("invalid OKX clock")
	}
	return time.UnixMilli(ms), nil
}

// A bounded, per-credential cache combines polling from the worker and open
// checkouts. Failed requests are cached briefly as well to respect rate limits.
type okxReceiptCache struct {
	mu    sync.Mutex
	until time.Time
	rows  []okxReceipt
	err   error
}

var okxReceiptCaches = struct {
	sync.Mutex
	entries map[[32]byte]*okxReceiptCache
}{entries: make(map[[32]byte]*okxReceiptCache)}

func (b *OKXPay) recentReceipts(ctx context.Context) ([]okxReceipt, error) {
	key := sha256.Sum256([]byte(b.apiBase + "\x00" + b.proxyURL + "\x00" + b.apiKey + "\x00" + b.secretKey + "\x00" + b.passphrase + "\x00" + b.receiverID))
	okxReceiptCaches.Lock()
	cache := okxReceiptCaches.entries[key]
	if cache == nil {
		if len(okxReceiptCaches.entries) >= 128 {
			okxReceiptCaches.Unlock()
			return nil, fmt.Errorf("too many OKX Pay credentials loaded; restart after credential cleanup")
		}
		cache = &okxReceiptCache{}
		okxReceiptCaches.entries[key] = cache
	}
	okxReceiptCaches.Unlock()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if time.Now().Before(cache.until) {
		return cache.rows, cache.err
	}
	// Validate the credential UID on each refresh, including after key rotation.
	err := b.validateAccount(ctx)
	var rows []okxReceipt
	if err == nil {
		var now time.Time
		now, err = b.serverTime(ctx)
		if err == nil {
			budget := 16
			rows, err = b.readReceiptWindow(ctx, now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli(), &budget)
		}
	}

	cache.rows, cache.err, cache.until = rows, err, time.Now().Add(10*time.Second)
	return rows, err
}

func (b *OKXPay) readReceiptWindow(ctx context.Context, start, end int64, budget *int) ([]okxReceipt, error) {
	if *budget <= 0 {
		return nil, fmt.Errorf("OKX history exceeds safe query limit; manual reconciliation required")
	}
	*budget--
	// before/after are exclusive timestamp bounds. Split full windows instead of
	// advancing over a timestamp shared by multiple receipts.
	params := url.Values{"ccy": {"USDT"}, "type": {"3"}, "state": {"2"}, "before": {strconv.FormatInt(start-1, 10)}, "after": {strconv.FormatInt(end+1, 10)}, "limit": {"100"}}
	var rows []okxReceipt
	if err := b.request(ctx, "/api/v5/asset/deposit-history", params, true, &rows); err != nil {
		return nil, err
	}
	if len(rows) < 100 {
		return rows, nil
	}
	if start >= end {
		return nil, fmt.Errorf("OKX history is ambiguous; manual reconciliation required")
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

func (b *OKXPay) QueryPaymentOrder(ctx context.Context, order payment.OrderQueryRequest) (*payment.QueryOrderResponse, error) {
	if order.CreatedAt.IsZero() || !order.ExpiresAt.After(order.CreatedAt) {
		return nil, fmt.Errorf("okx pay order time window is invalid")
	}
	if time.Since(order.CreatedAt) > 23*time.Hour {
		return nil, fmt.Errorf("OKX order requires manual reconciliation")
	}

	rows, err := b.recentReceipts(ctx)
	if err != nil {
		return nil, err
	}
	return matchOKXReceipt(rows, b.receiverID, order)
}

func matchOKXReceipt(rows []okxReceipt, receiverID string, order payment.OrderQueryRequest) (*payment.QueryOrderResponse, error) {
	expected, err := decimal.NewFromString(order.Amount)
	if err != nil || !expected.IsPositive() || !expected.Equal(expected.Truncate(2)) || order.Reference == "" {
		return nil, fmt.Errorf("invalid OKX order amount")
	}
	var found *okxReceipt
	var paidAt int64
	for i := range rows {
		r := &rows[i]
		ts, err := strconv.ParseInt(r.Timestamp, 10, 64)
		if err != nil || ts < order.CreatedAt.UnixMilli() || ts > order.ExpiresAt.UnixMilli() || ts > time.Now().Add(time.Minute).UnixMilli() || r.State != "2" || r.Currency != "USDT" || r.DepositID == "" || r.FromWithdrawalID == "" {
			continue
		}
		amount, err := decimal.NewFromString(r.Amount)
		if err != nil || !amount.Equal(expected) {
			continue
		}
		if found != nil && found.DepositID != r.DepositID {
			return nil, fmt.Errorf("multiple OKX deposits match; manual reconciliation required")
		}
		found = r
		paidAt = ts
	}
	if found == nil {
		return &payment.QueryOrderResponse{Status: payment.ProviderStatusPending}, nil
	}
	return &payment.QueryOrderResponse{Status: payment.ProviderStatusPaid, TradeNo: found.DepositID, Amount: expected.InexactFloat64(), PaidAt: time.UnixMilli(paidAt).UTC().Format(time.RFC3339), Metadata: map[string]string{"currency": "USDT", "receiver_id": receiverID, "crypto_amount": expected.StringFixed(2), "transaction_time_ms": strconv.FormatInt(paidAt, 10)}}, nil
}

func (b *OKXPay) validateAccount(ctx context.Context) error {
	var accounts []struct {
		UID        string `json:"uid"`
		MainUID    string `json:"mainUid"`
		Permission string `json:"perm"`
	}
	if err := b.request(ctx, "/api/v5/account/config", nil, true, &accounts); err != nil {
		return err
	}
	if len(accounts) != 1 || accounts[0].UID != b.receiverID || accounts[0].MainUID != b.receiverID {
		return fmt.Errorf("OKX recipient UID must match the API main account")
	}
	if strings.TrimSpace(accounts[0].Permission) != "read_only" {
		return fmt.Errorf("OKX requires a read-only API key")
	}
	return nil
}

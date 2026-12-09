package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func okxFixtureConfig() map[string]string {
	return map[string]string{"apiKey": "fixture-key", "secretKey": "fixture-secret", "passphrase": "fixture-passphrase", "receiverId": "123456789012345678", "currency": "CNY"}
}
func okxFixtureReceipt() (okxReceipt, payment.OrderQueryRequest) {
	now := time.Now().Truncate(time.Millisecond)
	return okxReceipt{DepositID: "deposit-1", FromWithdrawalID: "withdraw-1", Timestamp: strconv.FormatInt(now.UnixMilli(), 10), Amount: "10.00000000", Currency: "USDT", State: "2"}, payment.OrderQueryRequest{OrderID: "local-1", Reference: "S2fixture", Amount: "10.00", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
}
func TestOKXReceiptMatching(t *testing.T) {
	receipt, order := okxFixtureReceipt()
	got, err := matchOKXReceipt([]okxReceipt{receipt}, "123", order)
	require.NoError(t, err)
	require.Equal(t, payment.ProviderStatusPaid, got.Status)
	require.Equal(t, "deposit-1", got.TradeNo)
	require.Equal(t, "", got.Metadata["payment_reference"])
	for name, mutate := range map[string]func(*okxReceipt){
		"credited but not successful": func(r *okxReceipt) { r.State = "1" },
		"frozen":                      func(r *okxReceipt) { r.State = "12" },
		"on chain":                    func(r *okxReceipt) { r.FromWithdrawalID = "" },
		"missing ID":                  func(r *okxReceipt) { r.DepositID = "" },
		"different coin":              func(r *okxReceipt) { r.Currency = "USDC" },
		"short":                       func(r *okxReceipt) { r.Amount = "9.99" },
		"overpaid":                    func(r *okxReceipt) { r.Amount = "10.01" },
		"extra fraction":              func(r *okxReceipt) { r.Amount = "10.0001" },
		"negative":                    func(r *okxReceipt) { r.Amount = "-10" },
		"bad timestamp":               func(r *okxReceipt) { r.Timestamp = "bad" },
		"early": func(r *okxReceipt) {
			r.Timestamp = strconv.FormatInt(order.CreatedAt.Add(-time.Millisecond).UnixMilli(), 10)
		},
		"late": func(r *okxReceipt) {
			r.Timestamp = strconv.FormatInt(order.ExpiresAt.Add(time.Millisecond).UnixMilli(), 10)
		},
	} {
		t.Run(name, func(t *testing.T) {
			row := receipt
			mutate(&row)
			got, err := matchOKXReceipt([]okxReceipt{row}, "123", order)
			require.NoError(t, err)
			require.Equal(t, payment.ProviderStatusPending, got.Status)
		})
	}
	other := receipt
	other.DepositID = "deposit-2"
	_, err = matchOKXReceipt([]okxReceipt{receipt, other}, "123", order)
	require.Error(t, err)
	_, err = matchOKXReceipt([]okxReceipt{receipt, receipt}, "123", order)
	require.NoError(t, err)
}

func TestOKXAuthenticatedCheckoutAndPolling(t *testing.T) {
	cfg := okxFixtureConfig()
	receipt, order := okxFixtureReceipt()
	historyCalls := 0
	uid, permission := cfg["receiverId"], "read_only"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		if r.URL.Path == "/api/v5/public/time" {
			require.Empty(t, r.Header.Get("OK-ACCESS-KEY"))
			_, _ = fmt.Fprintf(w, `{"code":"0","data":[{"ts":"%d"}]}`, time.Now().UnixMilli())
			return
		}
		require.Equal(t, cfg["apiKey"], r.Header.Get("OK-ACCESS-KEY"))
		require.Equal(t, cfg["passphrase"], r.Header.Get("OK-ACCESS-PASSPHRASE"))
		timestamp := r.Header.Get("OK-ACCESS-TIMESTAMP")
		_, err := time.Parse("2006-01-02T15:04:05.000Z", timestamp)
		require.NoError(t, err)
		mac := hmac.New(sha256.New, []byte(cfg["secretKey"]))
		_, _ = mac.Write([]byte(timestamp + "GET" + r.URL.RequestURI()))
		require.Equal(t, base64.StdEncoding.EncodeToString(mac.Sum(nil)), r.Header.Get("OK-ACCESS-SIGN"))
		switch r.URL.Path {
		case "/api/v5/account/config":
			_, _ = fmt.Fprintf(w, `{"code":"0","data":[{"uid":%q,"mainUid":%q,"perm":%q}]}`, uid, uid, permission)
		case "/api/v5/asset/deposit-history":
			historyCalls++
			require.Equal(t, "3", r.URL.Query().Get("type"))
			require.Equal(t, "2", r.URL.Query().Get("state"))
			require.Equal(t, "USDT", r.URL.Query().Get("ccy"))
			require.NotEmpty(t, r.URL.Query().Get("after"))
			require.NotEmpty(t, r.URL.Query().Get("before"))
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "data": []okxReceipt{receipt}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	p, err := NewOKXPay("1", cfg)
	require.NoError(t, err)
	p.apiBase = server.URL
	checkout, err := p.CreatePayment(context.Background(), payment.CreatePaymentRequest{LocalOrderID: 42})
	require.NoError(t, err)
	require.Equal(t, "/payment/okx?order_id=42", checkout.PayURL)
	require.Empty(t, checkout.QRCode)
	for range 2 {
		result, err := p.QueryPaymentOrder(context.Background(), order)
		require.NoError(t, err)
		require.Equal(t, payment.ProviderStatusPaid, result.Status)
	}
	require.Equal(t, 1, historyCalls)
	uid = "different"
	require.Error(t, p.validateAccount(context.Background()))
	uid = cfg["receiverId"]
	for _, permission = range []string{"", "trade", "read_only,withdraw", "read_only,trade"} {
		require.Error(t, p.validateAccount(context.Background()))
	}
	_, err = p.Refund(context.Background(), payment.RefundRequest{})
	require.Error(t, err)
	_, err = p.VerifyNotification(context.Background(), "", nil)
	require.Error(t, err)
}

func TestOKXConfigAndProxyFailuresAreRedacted(t *testing.T) {
	for _, key := range []string{"apiKey", "secretKey", "passphrase", "receiverId"} {
		cfg := okxFixtureConfig()
		delete(cfg, key)
		_, err := NewOKXPay("1", cfg)
		require.Error(t, err)
	}
	for _, raw := range []string{"0", "01", "1e3", "-12", "abc"} {
		cfg := okxFixtureConfig()
		cfg["receiverId"] = raw
		_, err := NewOKXPay("1", cfg)
		require.Error(t, err)
	}
	cfg := okxFixtureConfig()
	cfg["proxyUrl"] = "https://fixture-user:private-password@proxy.invalid:bad"
	_, err := NewOKXPay("1", cfg)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-password")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "CONNECT", r.Method)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	cfg["proxyUrl"] = strings.Replace(proxy.URL, "http://", "http://fixture-user:private-password@", 1)
	p, err := NewOKXPay("1", cfg)
	require.NoError(t, err)
	p.apiBase = "https://okx-fixture.invalid"
	err = p.validateAccount(context.Background())
	require.Error(t, err)
	require.Equal(t, "OKX connection failed", err.Error())
	for _, scheme := range []string{"http", "https", "socks5", "socks5h"} {
		cfg["proxyUrl"] = scheme + "://127.0.0.1:7890"
		_, err := NewOKXPay("1", cfg)
		require.NoError(t, err)
	}
}

func TestOKXHistorySaturationAndMalformedResponseFailClosed(t *testing.T) {
	response := `{"code":"50000","msg":"fixture-secret","data":[]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v5/public/time" {
			_, _ = fmt.Fprintf(w, `{"code":"0","data":[{"ts":"%d"}]}`, time.Now().UnixMilli())
			return
		}
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	p, err := NewOKXPay("1", okxFixtureConfig())
	require.NoError(t, err)
	p.apiBase = server.URL
	for _, raw := range []string{response, `{"code":"0","data":null}`, `{broken`, `{"code":"0","data":{}}`} {
		response = raw
		var rows []okxReceipt
		err = p.request(context.Background(), "/api/v5/asset/deposit-history", url.Values{}, true, &rows)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "fixture-secret")
	}
	saturated := make([]okxReceipt, 100)
	raw, _ := json.Marshal(map[string]any{"code": "0", "data": saturated})
	response = string(raw)
	budget := 3
	_, err = p.readReceiptWindow(context.Background(), 1, 2, &budget)
	require.Error(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Error(t, p.validateAccount(ctx))
}

func TestOKXHistoryUsesDocumentedTimeBounds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v5/public/time" {
			_, _ = fmt.Fprintf(w, `{"code":"0","data":[{"ts":"%d"}]}`, time.Now().UnixMilli())
			return
		}
		// OKX after means older than; before means newer than the supplied timestamp.
		require.Equal(t, "999", r.URL.Query().Get("before"))
		require.Equal(t, "2001", r.URL.Query().Get("after"))
		_, _ = w.Write([]byte(`{"code":"0","data":[]}`))
	}))
	defer server.Close()
	p, err := NewOKXPay("1", okxFixtureConfig())
	require.NoError(t, err)
	p.apiBase = server.URL
	budget := 16
	_, err = p.readReceiptWindow(context.Background(), 1000, 2000, &budget)
	require.NoError(t, err)
}

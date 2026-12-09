//go:build unit

package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func binanceTestProvider(t *testing.T) *BinancePay {
	t.Helper()
	b, err := NewBinancePay("1", map[string]string{"apiKey": "test-key", "secretKey": "test-secret", "receiverId": "123"})
	require.NoError(t, err)
	return b
}

func TestBinanceReceiptMatching(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	order := payment.OrderQueryRequest{Reference: "S2fixture", Amount: "10.00", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
	valid := binanceReceipt{OrderID: "123456789012345678", Note: "S2fixture", OrderType: "C2C", TransactionID: "receipt-1", TransactionTime: now.UnixMilli(), Amount: "10.00", Currency: "USDT"}
	valid.ReceiverInfo.BinanceID = "123"
	for _, test := range []struct {
		name   string
		mutate func(*binanceReceipt)
	}{
		{"other same-amount order", func(r *binanceReceipt) { r.Note = "S2another" }},
		{"sent", func(r *binanceReceipt) { r.Amount = "-10.00" }},
		{"wrong token", func(r *binanceReceipt) { r.Currency = "USDC" }},
		{"holding", func(r *binanceReceipt) { r.OrderType = "C2C_HOLDING" }},
		{"refund", func(r *binanceReceipt) { r.OrderType = "PAY_REFUND" }},
		{"wrong recipient", func(r *binanceReceipt) { r.ReceiverInfo.BinanceID = "456" }},
		{"missing recipient", func(r *binanceReceipt) { r.ReceiverInfo.BinanceID = "" }},
		{"missing id", func(r *binanceReceipt) { r.TransactionID = "" }},
		{"old", func(r *binanceReceipt) { r.TransactionTime = order.CreatedAt.Add(-time.Millisecond).UnixMilli() }},
		{"late", func(r *binanceReceipt) { r.TransactionTime = order.ExpiresAt.Add(time.Millisecond).UnixMilli() }},
		{"one unit short", func(r *binanceReceipt) { r.Amount = "9.99" }},
		{"one unit extra", func(r *binanceReceipt) { r.Amount = "10.01" }},
		{"invalid amount", func(r *binanceReceipt) { r.Amount = "NaN" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := valid
			test.mutate(&r)
			got, err := matchBinanceReceipt([]binanceReceipt{r}, "123", order)
			require.NoError(t, err)
			require.Equal(t, payment.ProviderStatusPending, got.Status)
		})
	}
	got, err := matchBinanceReceipt([]binanceReceipt{valid, valid}, "123", order)
	require.NoError(t, err)
	require.Equal(t, payment.ProviderStatusPaid, got.Status)
	require.Equal(t, "receipt-1", got.TradeNo)
	noNote := valid
	noNote.Note = ""
	unreferenced, err := matchBinanceReceipt([]binanceReceipt{noNote}, "123", order)
	require.NoError(t, err)
	require.Equal(t, payment.ProviderStatusPaid, unreferenced.Status)
	require.Empty(t, unreferenced.Metadata["payment_reference"])
	require.NotEmpty(t, unreferenced.Metadata["transaction_time_ms"])
	claimQuery := order
	claimQuery.BinanceOrderID = "123456789012345678"
	claimed, err := matchBinanceReceipt([]binanceReceipt{noNote}, "123", claimQuery)
	require.NoError(t, err)
	require.Equal(t, claimQuery.BinanceOrderID, claimed.Metadata["verified_binance_order_id"])
	claimQuery.BinanceOrderID = "999999999999999999"
	rejected, err := matchBinanceReceipt([]binanceReceipt{noNote}, "123", claimQuery)
	require.NoError(t, err)
	require.Equal(t, payment.ProviderStatusPending, rejected.Status)
	second := valid
	second.TransactionID = "receipt-2"
	_, err = matchBinanceReceipt([]binanceReceipt{valid, second}, "123", order)
	require.ErrorContains(t, err, "multiple")
}

func TestBinanceSignedReadOnlyRequestsAndCache(t *testing.T) {
	b := binanceTestProvider(t)
	now := time.Now().UnixMilli()
	var historyCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		if r.URL.Path != "/api/v3/time" {
			require.Equal(t, "test-key", r.Header.Get("X-MBX-APIKEY"))
			query := r.URL.Query()
			signature := query.Get("signature")
			query.Del("signature")
			mac := hmac.New(sha256.New, []byte("test-secret"))
			_, _ = mac.Write([]byte(query.Encode()))
			require.Equal(t, hex.EncodeToString(mac.Sum(nil)), signature)
		}
		switch r.URL.Path {
		case "/api/v3/time":
			fmt.Fprintf(w, `{"serverTime":%d}`, now)
		case "/sapi/v1/account/apiRestrictions":
			fmt.Fprint(w, `{"enableReading":true,"enableWithdrawals":false}`)
		case "/api/v3/account":
			fmt.Fprint(w, `{"uid":123}`)
		case "/sapi/v1/pay/transactions":
			historyCalls.Add(1)
			fmt.Fprintf(w, `{"code":"000000","success":true,"data":[{"orderType":"C2C","note":"S2fixture","transactionId":"tx","transactionTime":%d,"amount":"10.00","currency":"USDT","receiverInfo":{"binanceId":"123"}}]}`, now)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b.apiBase = srv.URL
	checkout, err := b.CreatePayment(context.Background(), payment.CreatePaymentRequest{LocalOrderID: 42})
	require.NoError(t, err)
	require.Equal(t, "/payment/binance?order_id=42", checkout.PayURL)
	order := payment.OrderQueryRequest{Reference: "S2fixture", Amount: "10.00", CreatedAt: time.UnixMilli(now - 10000), ExpiresAt: time.UnixMilli(now + 10000)}
	for range 2 {
		got, err := b.QueryPaymentOrder(context.Background(), order)
		require.NoError(t, err)
		require.Equal(t, payment.ProviderStatusPaid, got.Status)
	}
	require.Equal(t, int32(1), historyCalls.Load())
	for _, age := range []time.Duration{time.Minute, 25 * time.Hour} {
		order.CreatedAt = time.Now().Add(-age)
		order.ExpiresAt = time.Now().Add(2 * time.Hour)
		got, err := b.QueryPaymentOrder(context.Background(), order)
		require.NoError(t, err)
		require.Equal(t, payment.ProviderStatusPaid, got.Status)
	}
	_, err = b.VerifyNotification(context.Background(), `{"paid":true}`, nil)
	require.Error(t, err)
	_, err = b.Refund(context.Background(), payment.RefundRequest{})
	require.Error(t, err)
}

func TestBinanceRequestsUseConfiguredHTTPProxy(t *testing.T) {
	var signedRequests atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Empty(t, r.Header.Get("Proxy-Authorization"))
		if r.URL.Path == "/api/v3/time" {
			fmt.Fprintf(w, `{"serverTime":%d}`, time.Now().UnixMilli())
			return
		}
		signedRequests.Add(1)
		require.Equal(t, "test-key", r.Header.Get("X-MBX-APIKEY"))
		query := r.URL.Query()
		signature := query.Get("signature")
		query.Del("signature")
		mac := hmac.New(sha256.New, []byte("test-secret"))
		_, _ = mac.Write([]byte(query.Encode()))
		require.Equal(t, hex.EncodeToString(mac.Sum(nil)), signature)
		switch r.URL.Path {
		case "/sapi/v1/account/apiRestrictions":
			fmt.Fprint(w, `{"enableReading":true}`)
		case "/api/v3/account":
			fmt.Fprint(w, `{"uid":123}`)
		case "/sapi/v1/pay/transactions":
			fmt.Fprint(w, `{"code":"000000","success":true,"data":[]}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer upstream.Close()
	var connections atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connections.Add(1)
		require.Equal(t, http.MethodConnect, r.Method)
		require.Equal(t, strings.TrimPrefix(upstream.URL, "https://"), r.Host)
		require.Equal(t, "Basic dXNlcjpwYXNzd29yZA==", r.Header.Get("Proxy-Authorization"))
		destination, err := net.Dial("tcp", r.Host)
		require.NoError(t, err)
		defer destination.Close()
		client, _, err := w.(http.Hijacker).Hijack()
		require.NoError(t, err)
		defer client.Close()
		_, err = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		require.NoError(t, err)
		go func() { _, _ = io.Copy(destination, client) }()
		_, _ = io.Copy(client, destination)
	}))
	defer proxy.Close()

	b, err := NewBinancePay("1", map[string]string{
		"apiKey": "test-key", "secretKey": "test-secret", "receiverId": "123", "proxyUrl": strings.Replace(proxy.URL, "://", "://user:password@", 1),
	})
	require.NoError(t, err)
	b.apiBase = upstream.URL
	transport := b.httpClient.Transport.(*http.Transport)
	transport.TLSClientConfig = upstream.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	t.Cleanup(transport.CloseIdleConnections)
	_, err = b.CreatePayment(context.Background(), payment.CreatePaymentRequest{LocalOrderID: 42})
	require.NoError(t, err)
	_, err = b.recentReceipts(context.Background())
	require.NoError(t, err)
	require.Positive(t, connections.Load())
	require.Equal(t, int32(3), signedRequests.Load())
}

func TestBinanceProxyFailureDoesNotFallBackToDirect(t *testing.T) {
	var directCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directCalls.Add(1)
		fmt.Fprint(w, `{"serverTime":123}`)
	}))
	defer upstream.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	b, err := NewBinancePay("1", map[string]string{
		"apiKey": "test-key", "secretKey": "test-secret", "receiverId": "123", "proxyUrl": proxy.URL,
	})
	require.NoError(t, err)
	b.apiBase = upstream.URL
	var clock any
	err = b.request(context.Background(), "/api/v3/time", nil, false, &clock)
	require.ErrorContains(t, err, "407")
	require.Zero(t, directCalls.Load())
}

func TestBinanceReceiptCacheChangesWithProxy(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer upstream.Close()
	b := binanceTestProvider(t)
	b.apiBase = upstream.URL
	_, err := b.recentReceipts(context.Background())
	require.Error(t, err)
	_, err = b.recentReceipts(context.Background())
	require.Error(t, err)
	require.Equal(t, int32(1), calls.Load())
	b.proxyURL = "http://different-proxy.example:8080"
	_, err = b.recentReceipts(context.Background())
	require.Error(t, err)
	require.Equal(t, int32(2), calls.Load(), "a changed route must not reuse the previous error")
}

func TestBinanceProxyValidationDoesNotExposeCredentials(t *testing.T) {
	for _, proxyURL := range []string{"http://user:password@%zz", "file:///tmp/proxy"} {
		_, err := NewBinancePay("1", map[string]string{
			"apiKey": "test-key", "secretKey": "test-secret", "receiverId": "123", "proxyUrl": proxyURL,
		})
		require.ErrorContains(t, err, "proxy URL")
		require.NotContains(t, err.Error(), "user")
		require.NotContains(t, err.Error(), "password")
	}
}

func TestBinanceFailsClosedAndRedactsSecrets(t *testing.T) {
	for _, mode := range []string{"wrong_uid", "trading", "false_success", "http_error", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			b := binanceTestProvider(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v3/time":
					fmt.Fprintf(w, `{"serverTime":%d}`, time.Now().UnixMilli())
				case "/sapi/v1/account/apiRestrictions":
					fmt.Fprintf(w, `{"enableReading":true,"enableSpotAndMarginTrading":%t}`, mode == "trading")
				case "/api/v3/account":
					fmt.Fprint(w, `{"uid":456}`)
				default:
					if mode == "http_error" {
						w.WriteHeader(403)
						fmt.Fprint(w, "test-secret")
						return
					}
					if mode == "malformed" {
						fmt.Fprint(w, "test-secret")
						return
					}
					fmt.Fprint(w, `{"code":"000000","success":false,"data":[]}`)
				}
			}))
			defer srv.Close()
			b.apiBase = srv.URL
			var err error
			if mode == "wrong_uid" || mode == "trading" {
				_, err = b.CreatePayment(context.Background(), payment.CreatePaymentRequest{LocalOrderID: 1})
			} else {
				_, err = b.recentReceipts(context.Background())
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), b.secretKey)
			require.NotContains(t, err.Error(), b.apiKey)
		})
	}
	b := binanceTestProvider(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	b.apiBase = srv.URL
	srv.Close()
	var target any
	err := b.request(context.Background(), "/sapi/v1/pay/transactions", nil, true, &target)
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), "signature"))
}

func TestBinancePaginationDoesNotSkipSameTimestamp(t *testing.T) {
	b := binanceTestProvider(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/time" {
			fmt.Fprintf(w, `{"serverTime":%d}`, time.Now().UnixMilli())
			return
		}
		rows := []binanceReceipt{}
		if r.URL.Query().Get("startTime") == "100" && r.URL.Query().Get("endTime") == "102" {
			rows = make([]binanceReceipt, 100)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "000000", "success": true, "data": rows})
	}))
	defer srv.Close()
	b.apiBase = srv.URL
	budget := 4
	rows, err := b.readReceiptWindow(context.Background(), 100, 102, &budget)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Equal(t, 1, budget)
	budget = 1
	_, err = b.readReceiptWindow(context.Background(), 100, 102, &budget)
	require.ErrorContains(t, err, "safe query limit")
}

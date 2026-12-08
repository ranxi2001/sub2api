//go:build unit

package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBinanceReceiveSignsExactAmount(t *testing.T) {
	b := binanceTestProvider(t)
	b.payKey, b.paySecret = "fixture-pay-key", "fixture-pay-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var payload map[string]string
		require.NoError(t, json.Unmarshal(body, &payload))
		require.Equal(t, map[string]string{"currency": "USDT", "amount": "10.00012345", "description": "fixture-order"}, payload)
		require.Equal(t, b.payKey, r.Header.Get("BinancePay-Certificate-SN"))
		require.Empty(t, r.Header.Get("X-MBX-APIKEY"))
		mac := hmac.New(sha512.New, []byte(b.paySecret))
		_, _ = mac.Write([]byte(r.Header.Get("BinancePay-Timestamp") + "\n" + r.Header.Get("BinancePay-Nonce") + "\n" + string(body) + "\n"))
		require.Equal(t, strings.ToUpper(hex.EncodeToString(mac.Sum(nil))), r.Header.Get("BinancePay-Signature"))
		_, _ = w.Write([]byte(`{"status":"SUCCESS","code":"000000","data":{"shareLink":"https://app.binance.com/uni-qr/fixture","currency":"USDT","amount":"10.00012345"}}`))
	}))
	defer srv.Close()
	b.receiveAPI = srv.URL
	link, err := b.createReceive(context.Background(), "10.00012345", "fixture-order")
	require.NoError(t, err)
	require.Equal(t, "https://app.binance.com/uni-qr/fixture", link)
}
func TestBinanceReceiveRejectsUnverifiedResponse(t *testing.T) {
	for _, body := range []string{
		`{"status":"FAIL","code":"000000","errorMessage":"fixture-secret"}`,
		`{"status":"SUCCESS","code":"000000","data":{"shareLink":"https://app.binance.com/uni-qr/fixture","currency":"USDT","amount":"10.00"}}`,
		`{"status":"SUCCESS","code":"000000","data":{"shareLink":"https://app.binance.com/uni-qr/fixture","currency":"USDC","amount":"10.00012345"}}`,
		`{"status":"SUCCESS","code":"000000","data":{"shareLink":"https://evil.example/uni-qr/fixture","currency":"USDT","amount":"10.00012345"}}`,
		`{"status":"SUCCESS","code":"000000","data":{"shareLink":"https://app.binance.com/uni-qr/fixture"}}`,
	} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer srv.Close()
			b := binanceTestProvider(t)
			b.payKey, b.paySecret, b.receiveAPI = "fixture-pay-key", "fixture-secret", srv.URL
			_, err := b.createReceive(context.Background(), "10.00012345", "fixture-order")
			require.Error(t, err)
			require.NotContains(t, err.Error(), "fixture-secret")
		})
	}
	for _, url := range []string{"https://app.binance.com.evil.example/uni-qr/x", "javascript:alert(1)", "https://user@app.binance.com/uni-qr/x", "https://app.binance.com:444/uni-qr/x", "https://app.binance.com/"} {
		require.False(t, ValidBinanceReceiveLink(url))
	}
}

//go:build unit

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestBinanceReceiptUIDWireFormats(t *testing.T) {
	for _, tc := range []struct {
		name       string
		receiverID string
		rawUID     string
		paid       bool
		wantError  bool
	}{
		{name: "number", receiverID: "123", rawUID: `123`, paid: true},
		{name: "quoted number", receiverID: "123", rawUID: `"123"`, paid: true},
		{name: "number above float precision", receiverID: "9007199254740993", rawUID: `9007199254740993`, paid: true},
		{name: "quoted number above float precision", receiverID: "9007199254740993", rawUID: `"9007199254740993"`, paid: true},
		{name: "adjacent large recipient", receiverID: "9007199254740993", rawUID: `9007199254740992`},
		{name: "wrong recipient", receiverID: "123", rawUID: `456`},
		{name: "null recipient", receiverID: "123", rawUID: `null`},
		{name: "decimal is not an ID", receiverID: "123", rawUID: `123.0`},
		{name: "exponent is not an ID", receiverID: "123", rawUID: `1.23e2`},
		{name: "negative is not an ID", receiverID: "123", rawUID: `-123`},
		{name: "boolean is invalid", receiverID: "123", rawUID: `true`, wantError: true},
		{name: "object is invalid", receiverID: "123", rawUID: `{}`, wantError: true},
		{name: "array is invalid", receiverID: "123", rawUID: `[]`, wantError: true},
		{name: "nonnumeric string is invalid", receiverID: "123", rawUID: `"test-secret"`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := binanceTestProvider(t)
			b.receiverID = tc.receiverID
			now := time.Now().UnixMilli()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v3/time":
					fmt.Fprintf(w, `{"serverTime":%d}`, now)
				case "/sapi/v1/pay/transactions":
					// Real histories may mix receipts with and without recipient info.
					// Use different transaction IDs so accidentally matching those
					// rows would produce an ambiguous-payment error.
					fmt.Fprint(w, `{"code":"000000","success":true,"data":[`)
					for i, receiver := range []string{`{}`, `{"binanceId":null}`, `null`, `{"binanceId":` + tc.rawUID + `}`} {
						if i > 0 {
							fmt.Fprint(w, ",")
						}
						fmt.Fprintf(w, `{"orderId":"123456789012345678","note":"","orderType":"C2C","transactionId":"tx-%d","transactionTime":%d,"amount":"10.00","currency":"USDT","receiverInfo":%s}`, i, now, receiver)
					}
					fmt.Fprint(w, `]}`)
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			b.apiBase = srv.URL
			order := payment.OrderQueryRequest{
				Reference: "S2fixture", Amount: "10.00",
				CreatedAt: time.UnixMilli(now - 10000), ExpiresAt: time.UnixMilli(now + 10000),
			}
			// Polling and customer-supplied order-ID verification share the
			// decoded receipt cache and must enforce the same recipient match.
			for _, receiptID := range []string{"", "123456789012345678"} {
				order.BinanceOrderID = receiptID
				got, err := b.QueryPaymentOrder(context.Background(), order)
				if tc.wantError {
					require.EqualError(t, err, "binance pay response is invalid")
					require.Nil(t, got)
					continue
				}
				require.NoError(t, err)
				if !tc.paid {
					require.Equal(t, payment.ProviderStatusPending, got.Status)
					continue
				}
				require.Equal(t, payment.ProviderStatusPaid, got.Status)
				require.Equal(t, "tx-3", got.TradeNo)
				require.Equal(t, tc.receiverID, got.Metadata["receiver_id"])
				require.Equal(t, receiptID, got.Metadata["verified_binance_order_id"])
			}
		})
	}
}

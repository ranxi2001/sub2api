//go:build unit

package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestExtractOutTradeNoStripeMetadataOrderID(t *testing.T) {
	rawBody := `{
		"id": "evt_123",
		"type": "payment_intent.succeeded",
		"data": {
			"object": {
				"id": "pi_123",
				"metadata": {
					"orderId": "  sub2_stripe_order_42  "
				}
			}
		}
	}`
	require.Equal(t, "sub2_stripe_order_42", extractOutTradeNo(rawBody, payment.TypeStripe))

	emptyBody := `{"id":"evt_456","data":{"object":{"metadata":{}}}}`
	require.Equal(t, "", extractOutTradeNo(emptyBody, payment.TypeStripe))
}

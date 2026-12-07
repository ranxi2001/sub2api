//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestFailedPaymentReviewRejectsUnpaidAndUnapprovedFulfillment(t *testing.T) {
	for _, orderType := range []string{payment.OrderTypeBalance, payment.OrderTypeSubscription} {
		t.Run(orderType, func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusFailed, time.Now())
			order, err := client.PaymentOrder.UpdateOneID(order.ID).SetOrderType(orderType).ClearPaidAt().Save(ctx)
			require.NoError(t, err)
			svc := &PaymentService{entClient: client}
			fulfill := svc.ExecuteBalanceFulfillment
			if orderType == payment.OrderTypeSubscription {
				fulfill = svc.ExecuteSubscriptionFulfillment
			}
			require.Equal(t, "INVALID_STATUS", infraerrors.Reason(fulfill(ctx, order.ID)))
			current, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Nil(t, current.PaidAt)
			require.Equal(t, OrderStatusFailed, current.Status)
			require.Equal(t, "PAYMENT_EVIDENCE_REQUIRED", infraerrors.Reason(svc.alreadyProcessed(ctx, order)))
			_, err = client.PaymentOrder.UpdateOneID(order.ID).SetPaidAt(time.Now()).
				SetProviderSnapshot(map[string]any{"payment_review_required": true}).Save(ctx)
			require.NoError(t, err)
			require.Equal(t, "PAYMENT_REVIEW_REQUIRED", infraerrors.Reason(fulfill(ctx, order.ID)))
			// Duplicate handling is allowed to ACK only the already durable hold.
			require.NoError(t, svc.alreadyProcessed(ctx, order))
			current, err = client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, OrderStatusFailed, current.Status)
			require.Nil(t, current.CompletedAt)
		})
	}
}

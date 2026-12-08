package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// A user can hold one active UID checkout. Repeating its request reopens the
// original amount/reference/deadline rather than consuming another amount slot.
func findBinancePendingOrder(ctx context.Context, client *dbent.Client, req CreateOrderRequest) (*dbent.PaymentOrder, error) {
	orders, err := client.PaymentOrder.Query().Where(paymentorder.UserIDEQ(req.UserID), paymentorder.PaymentTypeEQ(payment.TypeBinancePay), paymentorder.StatusEQ(OrderStatusPending), paymentorder.ExpiresAtGT(time.Now())).Limit(2).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		return nil, nil
	}
	old := orders[0]
	samePlan := (req.PlanID == 0 && old.PlanID == nil) || (old.PlanID != nil && *old.PlanID == req.PlanID)
	if len(orders) != 1 || old.OrderType != req.OrderType || (req.OrderType == payment.OrderTypeSubscription && old.SubscriptionRenewalMode != req.RenewalMode) || !samePlan || psSnapshotStringValue(old.ProviderSnapshot["requested_amount"]) != strconv.FormatFloat(req.Amount, 'f', -1, 64) {
		return nil, infraerrors.Conflict("BINANCE_PENDING_ORDER", "finish or cancel your current Binance order before creating a different one")
	}
	if old.PayURL == nil || *old.PayURL == "" {
		return nil, infraerrors.Conflict("BINANCE_ORDER_PREPARING", "your order is being prepared; retry shortly")
	}
	return old, nil
}
func resumedBinanceOrder(order *dbent.PaymentOrder) *CreateOrderResponse {
	return &CreateOrderResponse{OrderID: order.ID, Amount: order.Amount, PayAmount: order.PayAmount, FeeRate: order.FeeRate, BonusAmount: order.BonusAmount, Status: order.Status, ResultType: payment.CreatePaymentResultOrderCreated, PaymentType: payment.TypeBinancePay, OutTradeNo: order.OutTradeNo, PayURL: psStringValue(order.PayURL), Currency: PaymentOrderCurrency(order), ExpiresAt: order.ExpiresAt}
}
func lockBinanceOrderUser(ctx context.Context, tx *dbent.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('binance-user:' || $1::text,0))`, userID)
	return err
}

// Durable reservations count even after order deletion/cancellation, so neither
// operation resets the rolling creation allowance. Locks serialize each scope.
func checkBinanceCreationRate(ctx context.Context, tx *dbent.Tx, userID int64, clientIP string) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('binance-ip:' || $1,0))`, clientIP); err != nil {
		return err
	}
	scopes := []struct {
		query string
		value any
		limit int
	}{{`SELECT count(*) FROM binance_payment_allocations WHERE user_id=$1 AND created_at>=$2`, userID, 5}}
	if strings.TrimSpace(clientIP) != "" {
		scopes = append(scopes, struct {
			query string
			value any
			limit int
		}{`SELECT count(*) FROM binance_payment_allocations WHERE client_ip=$1 AND created_at>=$2`, clientIP, 30})
	}
	for _, scope := range scopes {
		rows, err := tx.QueryContext(ctx, scope.query, scope.value, time.Now().Add(-10*time.Minute))
		if err != nil {
			return err
		}
		var count int
		if !rows.Next() {
			_ = rows.Close()
			return fmt.Errorf("binance admission query returned no result")
		}
		scanErr := rows.Scan(&count)
		closeErr := rows.Close()
		if scanErr != nil {
			return scanErr
		}
		if closeErr != nil {
			return closeErr
		}
		if count >= scope.limit {
			return infraerrors.TooManyRequests("BINANCE_CREATE_RATE_LIMITED", "too many Binance orders; wait before creating another")
		}
	}
	for _, scope := range scopes {
		dailyLimit := 20
		if scope.limit == 30 {
			dailyLimit = 100
		}
		rows, err := tx.QueryContext(ctx, scope.query, scope.value, time.Now().Add(-24*time.Hour))
		if err != nil {
			return err
		}
		var count int
		if !rows.Next() {
			_ = rows.Close()
			return fmt.Errorf("binance daily admission query returned no result")
		}
		scanErr := rows.Scan(&count)
		closeErr := rows.Close()
		if scanErr != nil {
			return scanErr
		}
		if closeErr != nil {
			return closeErr
		}
		if count >= dailyLimit {
			return infraerrors.TooManyRequests("BINANCE_CREATE_RATE_LIMITED", "daily Binance order creation allowance reached")
		}
	}
	return nil
}

//go:build vipcreditpaymentintegration

package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type failedPaymentSettings struct{ service.SettingRepository }

func (failedPaymentSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{service.SettingPaymentEnabled: "true", service.SettingBalanceRechargeMult: "1"}, nil
}

// The real CreateOrder, provider HTTP client, signed webhook handler, Ent
// transactions and repositories share the dedicated payment PostgreSQL fixture.
// The peer is synthetic and never contacts a payment network.
func TestVipCreditPaymentFailedCreateRetainsVerifiedPaymentForReview(t *testing.T) {
	db, rdb := creditPaymentDB(t)
	for _, failure := range []string{"response_lost", "details_save_failed"} {
		t.Run(failure, func(t *testing.T) {
			f := newCreditPaymentFixture(t, db, rdb, true)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			accepted := make(chan string, 1)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/order/create-transaction" {
					http.Error(w, "unexpected peer call", http.StatusBadRequest)
					return
				}
				var request map[string]any
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				accepted <- fmt.Sprint(request["order_id"])
				if failure == "response_lost" {
					// The peer accepted the order, but its response body was lost.
					_, _ = w.Write([]byte(`{"status_code":200,"data":`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 200, "data": map[string]any{
					"trade_id": "failed-create-trade", "order_id": request["order_id"], "amount": request["amount"],
					"fiat": "CNY", "trade_type": "usdc.base", "payment_url": "https://synthetic.example/pay"}})
			}))
			defer peer.Close()
			configSvc := service.NewPaymentConfigService(f.client, failedPaymentSettings{}, nil)
			instance, err := configSvc.CreateProviderInstance(ctx, service.CreateProviderInstanceRequest{
				ProviderKey: payment.TypeBEpusdt, Name: "failed-create-synthetic", Enabled: true, SupportedTypes: []string{"usdc.base"},
				Config: map[string]string{"apiBase": peer.URL, "apiToken": f.token, "currency": "CNY",
					"notifyUrl": "https://synthetic.example/notify", "returnUrl": "https://synthetic.example/payment/result"},
			})
			require.NoError(t, err)
			// The dedicated DB is shared by sequential scenarios; do not leave
			// a closed peer eligible for the next scenario's load balancing.
			defer func() {
				_, err := f.client.PaymentProviderInstance.UpdateOneID(instance.ID).SetEnabled(false).Save(context.Background())
				require.NoError(t, err)
			}()
			var rejectDetails atomic.Bool
			rejectDetails.Store(failure == "details_save_failed")
			f.client.PaymentOrder.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, m dbent.Mutation) (dbent.Value, error) {
					if _, ok := m.Field("pay_url"); ok && rejectDetails.CompareAndSwap(true, false) {
						return nil, errors.New("synthetic payment details save failure")
					}
					return next.Mutate(ctx, m)
				})
			})
			users := repository.NewUserRepository(f.client, db)
			redeems := service.NewRedeemService(repository.NewRedeemCodeRepository(f.client), users, nil, repository.NewRedeemCache(rdb), f.billing, f.client, nil, nil)
			registry := payment.NewRegistry()
			payments := service.NewPaymentService(f.client, registry, payment.NewDefaultLoadBalancer(f.client, nil), redeems, nil, configSvc, users, nil, nil)
			response, err := payments.CreateOrder(ctx, service.CreateOrderRequest{
				UserID: f.userID, Amount: 28.88, PaymentType: "usdc.base", OrderType: payment.OrderTypeBalance,
				ReturnURL: "https://synthetic.example/payment/result", SrcHost: "synthetic.example", ClientIP: "127.0.0.1",
			})
			require.Error(t, err)
			require.Nil(t, response)
			var outTradeNo string
			select {
			case outTradeNo = <-accepted:
			default:
				t.Fatalf("provider never accepted the created order; CreateOrder error: %v", err)
			}
			if failure == "response_lost" {
				require.ErrorContains(t, err, "bepusdt invalid response JSON")
			} else {
				require.ErrorContains(t, err, "update order with payment details: synthetic payment details save failure")
			}
			order, err := f.client.PaymentOrder.Query().Where(paymentorder.OutTradeNoEQ(outTradeNo)).Only(ctx)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusFailed, order.Status)
			if failure == "details_save_failed" {
				require.False(t, rejectDetails.Load(), "must reach the actual details-save injection")
			}
			require.Nil(t, order.PaidAt)
			require.Empty(t, order.PaymentTradeNo)
			require.Error(t, payments.ExecuteBalanceFulfillment(ctx, order.ID), "unpaid failed orders must remain rejected")
			// Canonical amount validation remains required before evidence is retained.
			badAmount := &payment.PaymentNotification{OrderID: order.OutTradeNo, TradeNo: "failed-create-trade",
				Amount: order.PayAmount + 1, Status: payment.NotificationStatusSuccess}
			require.Error(t, payments.HandlePaymentNotification(ctx, badAmount, payment.TypeBEpusdt))
			f.order, f.webhook = order, handler.NewPaymentWebhookHandler(payments, registry)
			raw := f.notification(t, func(fields map[string]any) {
				fields["trade_id"], fields["trade_type"] = "failed-create-trade", "usdc.base"
			})
			invalid := f.notify(ctx, strings.Replace(raw, `"actual_amount":"4.25"`, `"actual_amount":"9.99"`, 1))
			require.Equal(t, http.StatusBadRequest, invalid.Code)
			wrongAmount := f.notification(t, func(fields map[string]any) {
				fields["trade_id"], fields["trade_type"], fields["amount"] = "failed-create-trade", "usdc.base", "29.88"
			})
			require.Equal(t, http.StatusInternalServerError, f.notify(ctx, wrongAmount).Code)
			wrongNetwork := f.notification(t, func(fields map[string]any) {
				fields["trade_id"], fields["trade_type"] = "failed-create-trade", "usdt.trc20"
			})
			require.Equal(t, http.StatusInternalServerError, f.notify(ctx, wrongNetwork).Code)
			// Failure to persist the audit must roll back the evidence and deny ACK.
			var rejectAudit atomic.Bool
			rejectAudit.Store(true)
			f.client.PaymentAuditLog.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(ctx context.Context, m dbent.Mutation) (dbent.Value, error) {
					if action, _ := m.Field("action"); action == "PAYMENT_RECOVERY_REVIEW_REQUIRED" && rejectAudit.CompareAndSwap(true, false) {
						return nil, errors.New("synthetic review audit failure")
					}
					return next.Mutate(ctx, m)
				})
			})
			rejected := f.notify(ctx, raw)
			require.Equal(t, http.StatusInternalServerError, rejected.Code, rejected.Body.String())
			unrecorded, err := f.client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Nil(t, unrecorded.PaidAt, "evidence and review audit must commit together")
			require.Empty(t, unrecorded.PaymentTradeNo)
			ack := f.notify(ctx, raw)
			require.Equal(t, http.StatusOK, ack.Code, ack.Body.String())
			require.Equal(t, "success", ack.Body.String())
			held, err := payments.GetOrderByID(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusFailed, held.Status)
			require.NotNil(t, held.PaidAt)
			require.Equal(t, "failed-create-trade", held.PaymentTradeNo)
			require.Equal(t, true, held.ProviderSnapshot["payment_review_required"])
			require.Equal(t, order.PayAmount, held.PayAmount)
			require.NotNil(t, held.FailedReason)
			require.Contains(t, *held.FailedReason, "管理员")
			require.Equal(t, order.ProviderInstanceID, held.ProviderInstanceID)
			require.Nil(t, held.CompletedAt)
			duplicate := f.notify(ctx, raw)
			require.Equal(t, http.StatusOK, duplicate.Code, duplicate.Body.String())
			retained, err := payments.GetOrderByID(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, held.PaidAt, retained.PaidAt)
			require.Equal(t, held.UpdatedAt, retained.UpdatedAt)
			require.Error(t, payments.ExecuteBalanceFulfillment(ctx, order.ID))
			require.Error(t, payments.RetryFulfillmentWithApproval(ctx, order.ID, false))
			f.assertMoney(t, "0.00000000")
			var reviews, approvals, codes int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE action='PAYMENT_RECOVERY_REVIEW_REQUIRED'),count(*) FILTER(WHERE action='PAYMENT_RECOVERY_APPROVED') FROM payment_audit_logs WHERE order_id=$1`, strconv.FormatInt(order.ID, 10)).Scan(&reviews, &approvals))
			require.Equal(t, 1, reviews)
			require.Zero(t, approvals)
			logs, err := payments.GetOrderAuditLogs(ctx, order.ID)
			require.NoError(t, err)
			var visibleReview bool
			for _, entry := range logs {
				if entry.Action == "PAYMENT_RECOVERY_REVIEW_REQUIRED" {
					visibleReview = true
					require.Contains(t, entry.Detail, "failed-create-trade")
				}
			}
			require.True(t, visibleReview, "manual review must be visible through the existing administrator audit API")
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM redeem_codes WHERE code=$1`, order.RechargeCode).Scan(&codes))
			require.Zero(t, codes)
			// Only the existing explicit approval action may proceed to credit.
			require.NoError(t, payments.RetryFulfillmentWithApproval(ctx, order.ID, true))
			require.Equal(t, http.StatusOK, f.notify(ctx, raw).Code)
			require.Error(t, payments.RetryFulfillmentWithApproval(ctx, order.ID, true))
			f.assertMoney(t, "28.88000000")
			completed, err := payments.GetOrderByID(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusCompleted, completed.Status)
			require.Equal(t, held.PaidAt, completed.PaidAt)
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM redeem_codes WHERE code=$1 AND status='used' AND used_by=$2`, order.RechargeCode, order.UserID).Scan(&codes))
			require.Equal(t, 1, codes, "explicit approval and duplicate webhook must share one redemption")
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM payment_audit_logs WHERE order_id=$1 AND action='PAYMENT_RECOVERY_APPROVED'`, strconv.FormatInt(order.ID, 10)).Scan(&approvals))
			require.Equal(t, 1, approvals)
		})
	}
}

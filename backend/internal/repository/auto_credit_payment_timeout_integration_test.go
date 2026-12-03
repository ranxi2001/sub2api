//go:build vipcreditpaymentintegration

package repository_test

import (
	"context"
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
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// A real PostgreSQL statement timeout inside verified payment fulfillment must
// roll back both the balance UPDATE and the preceding redeem Use. The original
// signed callback then retries the same order/code; no replacement credit or
// manual order-state repair is performed. This does not expire the separate
// production financial execution deadline.
func TestVipCreditPaymentBEpusdtStatementTimeoutRetry(t *testing.T) {
	db, rdb := creditPaymentDB(t)
	for _, disabled := range []bool{false, true} {
		name := "missing"
		if disabled {
			name = "disabled"
		}
		t.Run(name, func(t *testing.T) {
			f := newCreditPaymentFixture(t, db, rdb, disabled)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			blocker, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer blocker.Rollback()
			var blockerPID int
			require.NoError(t, blocker.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&blockerPID))
			var lockedID int64
			// Unlike FOR UPDATE, this permits the redeem's user FK KEY SHARE
			// check, so the target of the timeout is the actual balance UPDATE.
			require.NoError(t, blocker.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, f.userID).Scan(&lockedID))
			require.Equal(t, f.userID, lockedID)

			type statementOutcome struct {
				err        error
				contextErr error
				remaining  time.Duration
			}
			started := make(chan int, 1)
			outcome := make(chan statementOutcome, 1)
			var attempts atomic.Int32
			f.client.User.Use(func(next dbent.Mutator) dbent.Mutator {
				return dbent.MutateFunc(func(execCtx context.Context, mutation dbent.Mutation) (dbent.Value, error) {
					if attempts.Add(1) != 1 {
						return next.Mutate(execCtx, mutation)
					}
					tx := dbent.TxFromContext(execCtx)
					if tx == nil {
						return nil, fmt.Errorf("payment balance UPDATE must share the real redeem transaction")
					}
					deadline, bounded := execCtx.Deadline()
					if !bounded || execCtx.Err() != nil {
						return nil, fmt.Errorf("validated financial execution must have a live deadline: %v", execCtx.Err())
					}
					// SET LOCAL belongs only to this attempt's real transaction;
					// it cannot affect pool sessions, failure cleanup or the retry.
					if _, err := tx.Client().ExecContext(execCtx, `SET LOCAL statement_timeout='3s'`); err != nil {
						return nil, err
					}
					rows, err := tx.Client().QueryContext(execCtx, `SELECT pg_backend_pid()`)
					if err != nil {
						return nil, err
					}
					var pid int
					if !rows.Next() {
						_ = rows.Close()
						return nil, fmt.Errorf("payment transaction backend PID unavailable")
					}
					err = rows.Scan(&pid)
					_ = rows.Close()
					if err != nil {
						return nil, err
					}
					started <- pid
					value, err := next.Mutate(execCtx, mutation)
					outcome <- statementOutcome{err: err, contextErr: execCtx.Err(), remaining: time.Until(deadline)}
					return value, err
				})
			})
			raw := f.notification(t, nil)
			// An invalid signature must not reach the financial hook even
			// though the target user is already locked by the fixture.
			tampered := strings.Replace(raw, `"actual_amount":"4.25"`, `"actual_amount":"9.99"`, 1)
			invalid := f.notify(ctx, tampered)
			require.Equal(t, http.StatusBadRequest, invalid.Code, invalid.Body.String())
			require.EqualValues(t, 0, attempts.Load(), "provider validation must precede financial execution")
			finished := make(chan struct{})
			response := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				defer close(finished)
				response <- f.notify(ctx, raw)
			}()
			t.Cleanup(func() {
				_ = blocker.Rollback()
				select {
				case <-finished:
				case <-time.After(10 * time.Second):
					t.Error("timed-out payment worker did not finish before fixture cleanup")
				}
			})
			var paymentPID int
			select {
			case paymentPID = <-started:
			case got := <-response:
				t.Fatalf("verified callback never reached balance SQL: %d %s", got.Code, got.Body.String())
			case <-ctx.Done():
				t.Fatal("payment did not reach statement timeout injection")
			}
			require.Eventually(t, func() bool {
				var blocked bool
				err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND wait_event_type='Lock' AND $2=ANY(pg_blocking_pids(pid)) AND query ILIKE '%UPDATE%users%')`, paymentPID, blockerPID).Scan(&blocked)
				return err == nil && blocked
			}, 2*time.Second, 10*time.Millisecond, "real balance UPDATE must wait on the fixture's exact user-lock owner")
			locked, err := rdb.Exists(ctx, "redeem:lock:"+f.order.RechargeCode).Result()
			require.NoError(t, err)
			require.EqualValues(t, 1, locked, "waiting payment must own the real Redis redeem lock")
			// Keep the blocker held until PostgreSQL, rather than a fixture
			// error or request cancellation, aborts the actual UPDATE.
			var timedOut statementOutcome
			select {
			case timedOut = <-outcome:
			case <-ctx.Done():
				t.Fatal("real payment UPDATE did not finish within the statement-timeout bound")
			}
			var pgErr *pq.Error
			require.True(t, errors.As(timedOut.err, &pgErr), "must receive a real PostgreSQL error: %v", timedOut.err)
			require.Equal(t, pq.ErrorCode("57014"), pgErr.Code)
			require.Contains(t, pgErr.Message, "statement timeout")
			require.NoError(t, timedOut.contextErr, "SQL timeout must occur while the financial context remains live")
			require.Greater(t, timedOut.remaining, time.Minute, "this test must not claim financial execution deadline coverage")
			var failedResponse *httptest.ResponseRecorder
			select {
			case failedResponse = <-response:
			case <-ctx.Done():
				t.Fatal("payment did not finalize failure after SQL timeout")
			}
			require.Equal(t, http.StatusInternalServerError, failedResponse.Code, failedResponse.Body.String())
			require.Equal(t, "handle failed", failedResponse.Body.String())
			require.NoError(t, ctx.Err())
			f.assertMoney(t, "0.00000000")
			failed, err := f.client.PaymentOrder.Get(ctx, f.order.ID)
			require.NoError(t, err)
			require.Equal(t, service.OrderStatusFailed, failed.Status)
			require.NotNil(t, failed.PaidAt)
			require.NotNil(t, failed.FailedAt)
			require.NotNil(t, failed.FailedReason)
			require.Contains(t, *failed.FailedReason, "statement timeout")
			require.Nil(t, failed.CompletedAt)
			codes := repository.NewRedeemCodeRepository(f.client)
			unused, err := codes.GetByCode(ctx, f.order.RechargeCode)
			require.NoError(t, err)
			require.Equal(t, service.StatusUnused, unused.Status, "Use must roll back with the failed balance UPDATE")
			require.Nil(t, unused.UsedBy)
			require.Nil(t, unused.UsedAt)
			require.Equal(t, 10.0, unused.Value)
			locked, err = rdb.Exists(ctx, "redeem:lock:"+f.order.RechargeCode).Result()
			require.NoError(t, err)
			require.Zero(t, locked, "failed fulfillment must release its Redis lock")
			var transactionReleased bool
			require.NoError(t, db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM pg_locks WHERE pid=$1 AND locktype='transactionid' AND mode='ExclusiveLock')`, paymentPID).Scan(&transactionReleased))
			require.True(t, transactionReleased, "failed redeem must roll back and release its PostgreSQL transaction lock")
			cached, err := f.cache.GetUserBalance(ctx, f.userID)
			require.NoError(t, err)
			require.Zero(t, cached, "rolled-back money must not invalidate the balance cache")
			assertAudits := func(paid, failures, completed int) {
				t.Helper()
				var gotPaid, gotFailures, gotCompleted int
				require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE action='ORDER_PAID'),count(*) FILTER(WHERE action='FULFILLMENT_FAILED'),count(*) FILTER(WHERE action='RECHARGE_SUCCESS') FROM payment_audit_logs WHERE order_id=$1`, strconv.FormatInt(f.order.ID, 10)).Scan(&gotPaid, &gotFailures, &gotCompleted))
				require.Equal(t, paid, gotPaid)
				require.Equal(t, failures, gotFailures)
				require.Equal(t, completed, gotCompleted)
			}
			assertAudits(1, 1, 0)
			require.NoError(t, blocker.Rollback())
			// Retry through the same signed provider/HTTP path. FAILED is a
			// recoverable state in alreadyProcessed; no state or identity edit.
			retry := f.notify(ctx, raw)
			require.Equal(t, http.StatusOK, retry.Code, retry.Body.String())
			require.Equal(t, "success", retry.Body.String())
			duplicate := f.notify(ctx, raw)
			require.Equal(t, http.StatusOK, duplicate.Code, duplicate.Body.String())
			require.Equal(t, "success", duplicate.Body.String())
			require.EqualValues(t, 2, attempts.Load(), "one aborted UPDATE plus one successful UPDATE; completed replay cannot recredit")
			f.assertMoney(t, "10.00000000")
			used, err := codes.GetByCode(ctx, f.order.RechargeCode)
			require.NoError(t, err)
			require.Equal(t, unused.ID, used.ID, "retry must use the original redeem record")
			require.Equal(t, service.RedeemTypeBalance, used.Type)
			require.Equal(t, service.StatusUsed, used.Status)
			require.NotNil(t, used.UsedBy)
			require.Equal(t, f.userID, *used.UsedBy)
			require.NotNil(t, used.UsedAt)
			require.Equal(t, 10.0, used.Value)
			completed, err := f.client.PaymentOrder.Get(ctx, f.order.ID)
			require.NoError(t, err)
			require.Equal(t, failed.ID, completed.ID)
			require.Equal(t, f.order.OutTradeNo, completed.OutTradeNo)
			require.Equal(t, f.order.RechargeCode, completed.RechargeCode)
			require.Equal(t, f.order.PaymentTradeNo, completed.PaymentTradeNo)
			require.Equal(t, failed.PaidAt, completed.PaidAt, "retry must retain the original payment confirmation")
			require.Equal(t, service.OrderStatusCompleted, completed.Status)
			require.NotNil(t, completed.CompletedAt)
			require.Nil(t, completed.FailedAt)
			require.Nil(t, completed.FailedReason)
			assertAudits(1, 1, 1)
			var count int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM payment_orders WHERE out_trade_no=$1`, f.order.OutTradeNo).Scan(&count))
			require.Equal(t, 1, count, "retry must retain one original order")
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM redeem_codes WHERE code=$1`, f.order.RechargeCode).Scan(&count))
			require.Equal(t, 1, count)
			locked, err = rdb.Exists(ctx, "redeem:lock:"+f.order.RechargeCode).Result()
			require.NoError(t, err)
			require.Zero(t, locked)
			require.Eventually(t, func() bool {
				_, err := f.cache.GetUserBalance(ctx, f.userID)
				return err == redis.Nil
			}, 2*time.Second, 10*time.Millisecond, "only the successful retry should invalidate cached money")
			require.Equal(t, http.StatusOK, f.authenticate(ctx).Code)
			balance, err := f.billing.GetUserBalance(ctx, f.userID)
			require.NoError(t, err)
			require.Equal(t, 10.0, balance)
			t.Logf("SQL timeout/retry: blocker_pid=%d payment_pid=%d sqlstate=%s financial_budget_remaining=%s original_order=%d original_redeem=%d", blockerPID, paymentPID, pgErr.Code, timedOut.remaining, f.order.ID, unused.ID)
		})
	}
}

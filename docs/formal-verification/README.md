# Sub2API Implicit State Machine Audit & TLA+ Formal Verification Suite

This directory contains an executable **TLA+** (Temporal Logic of Actions, invented by Turing Award laureate Leslie Lamport) mathematical verification suite covering the hidden and implicit state machines across `sub2api`.

Every model supports two configurations:
- `*_Buggy.cfg` (`Mode = "buggy"`): Faithful model of the pre-fix implementation — **TLC automatically produces a concrete counterexample trace** violating `Safety`.
- `*_Fixed.cfg` (`Mode = "fixed"`): Model of the post-fix implementation — **TLC exhaustively explores the entire reachable state space with 0 errors and 0 invariant violations**.

## Running the TLC Model Checker

Requires Java 17+ and [`tla2tools.jar`](https://github.com/tlaplus/tlaplus/releases/latest/download/tla2tools.jar):

```bash
TLA2TOOLS_JAR=/path/to/tla2tools.jar ./docs/formal-verification/verify_all.sh
```

## Exhaustive TLC 2.19 Verification Summary

| # | TLA+ Specification | Implicit State Machines Covered | Pre-Fix (`Buggy`) | Post-Fix (`Fixed`) Exhaustive Proof |
|---|---|---|---|---|
| 1 | [`PaymentOrderRefundCoupon.tla`](./PaymentOrderRefundCoupon.tla) | `PaymentOrder` (13 statuses × `paid_at` × `updated_at` × `provider_snapshot`), `user_recharge_coupons`, `recharge_coupon_orders`, Subscription Refund Revocation | Invariant `Safety` violated | **38** states generated, **24** distinct, **0 errors** |
| 2 | [`BatchImageHoldLifecycle.tla`](./BatchImageHoldLifecycle.tla) | `batch_image_jobs`, `batch_image_money_holds`, `usage_billing_dedup`, `users.frozen_balance` | Invariant `Safety` violated | **16** states generated, **15** distinct, **0 errors** |
| 3 | [`IdempotencyAndSystemLock.tla`](./IdempotencyAndSystemLock.tla) | `IdempotencyCoordinator`, `SystemOperationLockService`, shared `idempotency_records` lease & owner fencing | Invariant `Safety` violated | **3,663** states generated, **1,307** distinct, **0 errors** |
| 4 | [`RedeemSubscriptionLifecycle.tla`](./RedeemSubscriptionLifecycle.tla) | `redeem_codes` lifecycle, negative balance adjustment, `user_subscriptions` quota boundaries | Invariant `Safety` violated | **317** states generated, **80** distinct, **0 errors** |
| 5 | [`AccountHealthAndOAuthRefresh.tla`](./AccountHealthAndOAuthRefresh.tla) | `Account` (`status`, `rate_limit_reset_at`, `overload_until`, `temp_unschedulable_*`), Redis OAuth refresh distributed lock | Invariant `Safety` violated | **430,564** states generated, **74,277** distinct, **0 errors** |
| 6 | [`AuthPendingSessionAndCleanup.tla`](./AuthPendingSessionAndCleanup.tla) | `PendingAuthSession`, `UsageCleanupTask`, `AuthCacheInvalidationOutbox` 2-stage delivery | Invariant `Safety` violated | **1,617** states generated, **552** distinct, **0 errors** |
| 7 | [`RegionalSlotsAndBroker.tla`](./RegionalSlotsAndBroker.tla) | Regional `Primary`/`Local` slot grants (`open`/`draining`/`closed`, revision), `regional_broker_operations` | Invariant `Safety` violated | **69** states generated, **44** distinct, **0 errors** |
| 8 | [`WSv2TurnAndBackupLifecycle.tla`](./WSv2TurnAndBackupLifecycle.tla) | OpenAI WS v2 passthrough turn slots, `BackupService` backup/restore exclusion & fencing, embedded BEpusdt runtime & order state | Invariant `Safety` violated | **993** states generated, **192** distinct, **0 errors** |
| **Total** | **8 Modules (16 Configs)** | **All Core Financial, Auth, Scheduling, Concurrency, Regional & Runtime State Machines** | **8/8 Bugs Reproduced** | **437,277 states generated / 76,491 distinct / 0 errors** |

## Catalog of Logic Vulnerabilities Verified & Fixed

### 1. Payment Order, Fulfillment, Coupon & Refund (`PaymentOrderRefundCoupon.tla`)
- **Unpaid `CreateOrder`-FAILED fulfillment & concurrent webhook overwrite** (`payment_order.go`, `payment_fulfillment.go`): Guarded non-coupon provider-failure `FAILED` transition with `context.WithoutCancel`, `status = PENDING`, and `paid_at IS NULL`; blocked `alreadyProcessed`, `ExecuteBalanceFulfillment`, and `ExecuteSubscriptionFulfillment` from fulfilling `FAILED` orders when `paid_at == nil`; added explicit `OrderTypeSubscription` guard to `ExecuteSubscriptionFulfillment`.
- **`cancelCore` false `"cancelled"` on CAS race & `checkPaidWithOptions` expiry-grace bypass** (`payment_order_lifecycle.go`): Reloaded order when CAS affects 0 rows so already-paid orders return `already_paid` instead of `cancelled`; removed premature `SetPaymentTradeNo` write before `HandlePaymentNotification` that refreshed `updated_at` and bypassed the 5-minute expiry grace window.
- **Revoked subscription rollback failure & `restoreStatus` clobbering `REFUND_FAILED` to `COMPLETED`** (`payment_refund.go`, `payment_service.go`): Tracked `subscriptionRevoked` on `RefundPlan` and `refundPendingAuditDetail` so `RollbackRefund` and `returnHeldRefundDeduction` call `RestoreSubscription` instead of failing `ExtendSubscription` on soft-deleted rows; preserved `REFUND_FAILED` in `restoreStatus` with `StatusEQ(OrderStatusRefunding)` CAS; fixed nil `s.lottery` dereference in `markRefundOkTx`; fixed `QueryAndFinalizeRefund` to send `calculateGatewayRefundAmount(...)` instead of USD `o.RefundAmount`; detached context cancellation in `handleGwFail`.
- **Coupon expiration & rollback context loss** (`payment_coupons.go`): Required `c.ExpiresAt.After(time.Now())` in `consumeOrderCoupon` for `available` coupons; used bounded `context.WithoutCancel` in `releaseFailedOrderCoupon`.
- **Multi-instance Stripe webhook silent drop** (`payment_webhook_handler.go`): Extracted `data.object.metadata.orderId` in `extractOutTradeNo` for `payment.TypeStripe`.

### 2. Batch Image Job & Owned Money Hold (`BatchImageHoldLifecycle.tla`)
- **Permanent `frozen_balance` leak on `Submit` vs `Cancel` race** (`batch_image_owned_money.go`): Inserted a zero-money terminal `'released'` tombstone into `batch_image_money_holds` when `release` executes before `hold`, so a racing `ReserveBatchImageBalance` is rejected instead of freezing funds whose release dedup key was already committed.
- **Legacy hold (`MonetaryVersion < 2`) capture/release mutual exclusion** (`usage_billing_repo.go`): Verified hold claim exists and release claim does not exist during capture, and capture claim does not exist during release.
- **Unchecked terminal overwrite in `RecordBatchImageJobSubmitFailure`** (`batch_image_repo.go`): Guarded `markFailed` updates with `AND status NOT IN ('completed', 'failed', 'cancelled', 'output_deleted')`.

### 3. Idempotency Coordinator & System Operation Lock (`IdempotencyAndSystemLock.tla`)
- **SystemOperationLock renewal failure on 2nd+ acquisition & stale-owner unlock** (`idempotency.go`, `system_operation_lock_service.go`, `idempotency_repo.go`): Added `IdempotencyOwnedLockRepository` (`TryReclaimWithFingerprint`, `MarkSucceededForOwner`, `MarkFailedRetryableForOwner`) to atomically update `request_fingerprint` on reclaim, require `expires_at <= now` on expired-record reclaim (preventing concurrent double-execution of freshly succeeded records), fence `MarkSucceeded`/`MarkFailedRetryable` to `status = 'processing'` and current owner fingerprint, and JSON-marshal the release body.
- **24-hour key wedge on crashed `processing` records** (`idempotency.go`): Reclaim stale `processing` records in `IdempotencyCoordinator.Execute` once `locked_until <= now`.

### 4. Redeem Code, Promo Code & Subscription (`RedeemSubscriptionLifecycle.tla`)
- **`used -> expired -> unused` double-redeem cycle & admin hard-delete of used codes** (`admin_user.go`): Blocked `ExpireRedeemCode`, `DeleteRedeemCode`, and `BatchDeleteRedeemCodes` from mutating or deleting `used` codes.
- **`BatchUpdate` TOCTOU & `Use` expiry TOCTOU** (`redeem_code_repo.go`): Guarded sensitive `batchUpdate` writes with `StatusNEQ(StatusUsed)` and `Use` with `ExpiresAtIsNil() OR ExpiresAtGT(now)`.
- **Negative-balance debt forgiveness** (`user_repo.go`): Updated `ApplyRedeemBalanceAdjustment` SQL so negative adjustments on already-overdrawn balances (`balance <= 0`) decrement rather than flooring up to `0`.
- **Promo usage query transaction bypass** (`promo_code_repo.go`): Used `clientFromContext` in `GetUsageByPromoCodeAndUser`.
- **Subscription 100% quota off-by-one** (`user_subscription.go`): Rejected pre-request admission (`additionalCost <= 0`) when usage has reached `>= limit`.

### 5. Account Health, Cooldowns, OAuth Refresh Lock & API Key Slots (`AccountHealthAndOAuthRefresh.tla`)
- **`ClearError` resurrecting `disabled` accounts** (`account_repo.go`): Guarded `ClearError` with `StatusEQ(StatusError)`.
- **Non-monotonic `SetRateLimited` & `SetOverloaded`** (`account_repo.go`): Guarded updates so shorter cooldowns never overwrite longer active windows.
- **Background OAuth refresh wiping non-OAuth `temp_unschedulable`** (`token_refresh_service.go`): Restricted non-Grok OAuth post-refresh clearing to OAuth/401/token-refresh reasons so utilization thresholds and 403 cooldowns are preserved.
- **Unowned Redis OAuth refresh lock** (`gemini_token_cache.go`): Replaced constant `SetNX(..., 1)` + unconditional `DEL` with random owner-token `SetNX` + Lua compare-and-delete under a bounded `context.WithoutCancel`.
- **Expired API key slot resurrection** (`concurrency_cache.go`): Added `ZREMRANGEBYSCORE` before `ZSCORE` in `refreshAPIKeySlotScript`.

### 6. Auth Pending Session, Outbox & Usage Cleanup (`AuthPendingSessionAndCleanup.tla`)
- **Non-atomic pending OAuth consumption & `IssueCompletionCode` resurrection** (`auth_pending_identity_service.go`, `auth_oauth_pending_flow.go`): Guarded `IssueCompletionCode` against consumed/expired sessions; converted `consumePendingOAuthBrowserSessionTx` to atomic conditional `ConsumedAtIsNil() AND ExpiresAtGTE(now)`; added missing `.SetUserID(userID)` on WeChat legacy OpenID identity upgrade; enforced active target-user check on `bind_current_user` completion.
- **`createEmailOAuthUser` `ErrEmailExists` race** (`auth_email_oauth_auto.go`): Returned explicit `(user, created, err)` so existing users matched during a concurrent race do not receive signup promo codes.
- **`UsageCleanupTask` terminal overwrite** (`usage_cleanup_repo.go`): Guarded SQL & Ent `UpdateTaskProgress`, `MarkTaskSucceeded`, and `MarkTaskFailed` with `status = 'running'`.
- **`AuthCacheInvalidationOutbox.DeleteClaimed` stage guard** (`auth_cache_invalidation_outbox_repo.go`): Added `AND delivery_stage = 1`.

### 7. Regional Slots, Control Broker, WS v2, Backup/Restore & BEpusdt (`RegionalSlotsAndBroker.tla`, `WSv2TurnAndBackupLifecycle.tla`)
- **Regional slot Renew+Drain revision deadlock & broker poisoning** (`regional/slots/slots.go`, `regional/control/broker.go`): Accepted authenticated `DrainReceipt` with `1 <= receipt.Revision <= g.Revision` during `Primary.Close`; marked permanently rejected `slots/renew` broker ops (`ErrConflict`/`ErrUnavailable`) as `'rejected'`.
- **WS v2 passthrough unsettled-turn slot leak** (`openai_ws_v2_passthrough_adapter.go`): Settled any lingering `activeTurn` via `hooks.AfterTurn` before storing the next turn.
- **Backup/Restore mutual exclusion & stale restore fencing** (`backup_service.go`, `backup_restore_state.go`): Enforced mutual exclusion between `backingUp` and `restoring`, checked `RestoreStatus == "running"` across all records in `beginBackupRestore`, used `context.Background()` for failure persistence in `createBackup`, and tightened `saveRestoreRecord` fencing against stale completions.
- **BEpusdt post-`Stop()` order creation, non-atomic `SetFailed()`, and sticky error cache** (`bepusdt/engine.go`, `bepusdt/health.go`, `third_party/bepusdt/app/model/order.go`): Added `stopped` state to reject `Ensure`/`Resume` after `Stop()`; guarded `Order.SetFailed()` with `WHERE id = ? AND status = Confirming`; enforced `now.Before(entry.expires)` on cached error status in `PaymentNetworkStatus`.

# Sub2API Implicit State Machine Audit & TLA+ Formal Verification Suite

This directory contains finite TLA+ abstractions of selected state transitions in `sub2api`. The models do not prove Go callbacks, SQL transactions, Redis ownership, or their interleavings safe. Production acceptance requires regression evidence at the exact candidate commit.

Every model supports two configurations:
- `*_Buggy.cfg` (`Mode = "buggy"`): An abstract transition system intended to expose a modeled counterexample.
- `*_Fixed.cfg` (`Mode = "fixed"`): An alternative abstract transition system; passing its finite invariants does not establish correspondence to production atomic boundaries.

The B1 checkpoint keeps generic `IdempotencyCoordinator` callbacks fail-closed while their record is `processing`, even after lease or TTL expiry. Cleanup retains those records, and any renewal is joined before publishing a terminal state. The deterministic request fingerprint establishes payload equality; it is not an execution owner. Automatic takeover of an uncertain generic callback is unsupported: lease expiry cannot prove that its financial side effects have stopped. An abandoned record needs outcome reconciliation before any operator permits another execution. Existing terminal `failed_retryable` retries remain supported; callback errors must retain their existing business idempotency guarantees. No exactly-once recovery after partial failure is claimed.

`SystemOperationLockService` continues to use distinct operation IDs and its existing acquisition/renewal/release contract. The lease model below represents that owner assumption, not generic payload fingerprints or callback side-effect fencing. B2 has a candidate manual-review repair and B3 a candidate atomic redemption-history repair described below; B4 serializes legacy hold operations under the same user row lock as owned holds. A1 gives structured status codes priority over diagnostic keywords; A2 uses conditional database and cache deletion; A3 retains local acquisition ownership through release, including Redis TTL expiry. Execution acceptance remains pending at the final head. No local tests or TLC were run for these checkpoints.

## Running the TLC Model Checker

Requires Java 17+ and [`tla2tools.jar`](https://github.com/tlaplus/tlaplus/releases/latest/download/tla2tools.jar):

```bash
TLA2TOOLS_JAR=/path/to/tla2tools.jar ./docs/formal-verification/verify_all.sh
```

## Historical TLC 2.19 Model Results

The counts below are inherited from the original PR report. They have not been rerun for this checkpoint and are not current production acceptance evidence.

| # | TLA+ Specification | Intended Model Scope | Reported `Buggy` Result | Reported `Fixed` Model Result |
|---|---|---|---|---|
| 1 | [`PaymentOrderRefundCoupon.tla`](./PaymentOrderRefundCoupon.tla) | `PaymentOrder` (13 statuses × `paid_at` × `updated_at` × `provider_snapshot`), `user_recharge_coupons`, `recharge_coupon_orders`, Subscription Refund Revocation | Invariant `Safety` violated | **38** states generated, **24** distinct, **0 errors** |
| 2 | [`BatchImageHoldLifecycle.tla`](./BatchImageHoldLifecycle.tla) | `batch_image_jobs`, `batch_image_money_holds`, `usage_billing_dedup`, `users.frozen_balance` | Invariant `Safety` violated | **16** states generated, **15** distinct, **0 errors** |
| 3 | [`IdempotencyAndSystemLock.tla`](./IdempotencyAndSystemLock.tla) | Distinct-owner lease abstraction; excludes generic callback recovery | Invariant `Safety` violated | **3,663** states generated, **1,307** distinct, **0 errors** |
| 4 | [`RedeemSubscriptionLifecycle.tla`](./RedeemSubscriptionLifecycle.tla) | `redeem_codes` lifecycle, negative balance adjustment, `user_subscriptions` quota boundaries | Invariant `Safety` violated | **317** states generated, **80** distinct, **0 errors** |
| 5 | [`AccountHealthAndOAuthRefresh.tla`](./AccountHealthAndOAuthRefresh.tla) | `Account` (`status`, `rate_limit_reset_at`, `overload_until`, `temp_unschedulable_*`), Redis OAuth refresh distributed lock | Invariant `Safety` violated | **430,564** states generated, **74,277** distinct, **0 errors** |
| 6 | [`AuthPendingSessionAndCleanup.tla`](./AuthPendingSessionAndCleanup.tla) | `PendingAuthSession`, `UsageCleanupTask`, `AuthCacheInvalidationOutbox` 2-stage delivery | Invariant `Safety` violated | **1,617** states generated, **552** distinct, **0 errors** |
| 7 | [`RegionalSlotsAndBroker.tla`](./RegionalSlotsAndBroker.tla) | Regional `Primary`/`Local` slot grants (`open`/`draining`/`closed`, revision), `regional_broker_operations` | Invariant `Safety` violated | **69** states generated, **44** distinct, **0 errors** |
| 8 | [`WSv2TurnAndBackupLifecycle.tla`](./WSv2TurnAndBackupLifecycle.tla) | OpenAI WS v2 passthrough turn slots, `BackupService` backup/restore exclusion & fencing, embedded BEpusdt runtime & order state | Invariant `Safety` violated | **993** states generated, **192** distinct, **0 errors** |
| **Total** | **8 Modules (16 Configs)** | Selected finite abstractions | Reported counterexamples in 8 models | **437,277 states generated / 76,491 distinct / 0 errors** |

## Candidate Changes Under Source and Regression Review

### 1. Payment Order, Fulfillment, Coupon & Refund (`PaymentOrderRefundCoupon.tla`)
- **Unpaid `CreateOrder`-FAILED fulfillment & concurrent webhook overwrite** (`payment_order.go`, `payment_fulfillment.go`): Guarded non-coupon provider-failure `FAILED` transition with `context.WithoutCancel`, `status = PENDING`, and `paid_at IS NULL`; blocked `alreadyProcessed`, `ExecuteBalanceFulfillment`, and `ExecuteSubscriptionFulfillment` from fulfilling `FAILED` orders when `paid_at == nil`; added explicit `OrderTypeSubscription` guard to `ExecuteSubscriptionFulfillment`.
- **B2: verified payment after failed creation** (`payment_fulfillment.go`): A validated callback for a failed unpaid order records `paid_at`, provider trade number, paid amount, `payment_review_required`, a visible failure reason, and `PAYMENT_RECOVERY_REVIEW_REQUIRED` audit in one transaction before success ACK. PostgreSQL locks the current order; status, unpaid state and timestamp checks reject stale transitions. Duplicate notifications retain the hold. Direct balance/subscription fulfillment and unconfirmed administrator retry cannot release it. The existing explicit administrator retry removes the hold with a version-checked update and durable approval audit before normal fulfillment. `TestVipCreditPaymentFailedCreateRetainsVerifiedPaymentForReview` covers response loss/details-save failure, signed webhook validation, audit rollback/non-success ACK, duplicate delivery and one explicitly approved fulfillment against real PostgreSQL/Redis; it is pending remote execution. No automatic financial recovery or retroactive credit is introduced, and the finite payment model does not prove this transaction or callback path.
  The administrator order response exposes only the review flag; the existing order detail and retry action show a reconciliation message and require explicit confirmation. The UI regression `AdminOrdersView.recoveryReview.spec.ts` covers declining and approving a noncoupon hold; it has not been run locally.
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
- **B1: live callback takeover after expiry** (`idempotency.go`, `idempotency_repo.go`): Reject another generic execution while the row is `processing`, including expired leases/TTLs, and retain processing rows during cleanup. The PostgreSQL barrier regression `TestIdempotencyCoordinator_LiveCallbackSurvivesExpiryAndCleanup` covers two coordinators, a committed mutation, delayed success/failure, and cleanup. It is pending remote execution. This replaces the original unsafe stale-processing reclaim claim.

### 4. Redeem Code, Promo Code & Subscription (`RedeemSubscriptionLifecycle.tla`)
- **B3: `used -> expired -> unused` cycle and deletion after redemption** (`admin_user.go`, `redeem_code_repo.go`): Service prechecks remain, but full repository `Update` and `Delete` now also require the current row to be non-used at the atomic write boundary and respect the caller's transaction. A stale admin read cannot clear committed `used_by`/`used_at` or remove its history. Batch deletion counts only eligible rows. Intentional OAuth invitation rollback uses a separate exact type/status/user/timestamp claim restore, preserving its metadata and ordinary signup rollback. `TestRedeemAdminMutationAfterCommittedRedemptionPreservesHistory` pauses actual admin expire/delete/batch-delete and `RedeemService.Delete` after their read, commits a real redemption on another connection, resumes the mutation and checks history, balance, partial batch count, neighbor retention and reset/reuse rejection. It is pending remote PostgreSQL execution; the finite model's atomic admin actions are not evidence for this SQL interleaving.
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

The refresh cache intentionally refuses reacquisition on the same instance until its previous caller releases. Another instance may acquire an expired Redis lease; compare-and-delete cannot remove that successor. Implementations without conditional cooldown deletion retain the cooldown until expiry. These limits favor retaining state over erasing a concurrent safety block.

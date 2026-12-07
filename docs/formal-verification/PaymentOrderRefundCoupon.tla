------------------------ MODULE PaymentOrderRefundCoupon ------------------------
(***************************************************************************
 * Formal TLA+ Verification Model for sub2api Payment Order, Fulfillment,
 * Coupon, and Refund State Machines.
 *
 * Covers:
 *   - backend/internal/service/payment_order.go
 *   - backend/internal/service/payment_order_lifecycle.go
 *   - backend/internal/service/payment_fulfillment.go
 *   - backend/internal/service/payment_refund.go
 *   - backend/internal/service/payment_coupons.go
 *
 * Models both pre-fix ("buggy") and post-fix ("fixed") semantics via the
 * Mode constant so TLC can:
 *   1. Produce concrete counterexample traces for the pre-fix logic bugs.
 *   2. Exhaustively prove all safety invariants after applying the fixes.
 ***************************************************************************)
EXTENDS Naturals, Sequences

CONSTANT Mode \* "buggy" or "fixed"

VARIABLES
    orderStatus,           \* "PENDING","PAID","RECHARGING","COMPLETED","EXPIRED",
                           \* "CANCELLED","FAILED","REFUND_REQUESTED","REFUNDING",
                           \* "REFUND_PENDING","REFUNDED","REFUND_FAILED"
    paidAtSet,             \* BOOLEAN: whether payment_orders.paid_at IS NOT NULL
    providerSucceeded,     \* BOOLEAN: upstream gateway actually received payment
    couponStatus,          \* "none","available","reserved","used"
    couponExpired,         \* BOOLEAN: whether coupon expires_at <= now
    subStatus,             \* "none","active","revoked"
    refundSubRevoked,      \* BOOLEAN: whether current refund revoked the subscription
    refundRollbackFailed,  \* BOOLEAN: REFUND_ROLLBACK_FAILED audit exists
    refundOriginStatus,    \* status loaded by PrepareRefund ("COMPLETED","REFUND_REQUESTED","REFUND_FAILED")
    deductedHeld,          \* BOOLEAN: user balance/sub deduction is currently held
    userBalance,           \* 0..2 (initial 1, +1 on fulfill, -1 on refund deduct)
    falseCancelReported,   \* BOOLEAN: CancelOrder reported "cancelled" when DB was ALREADY paid!
    gwRefundOutcome        \* "none","ok","pending","fail"

vars == <<
    orderStatus, paidAtSet, providerSucceeded, couponStatus, couponExpired,
    subStatus, refundSubRevoked, refundRollbackFailed, refundOriginStatus,
    deductedHeld, userBalance, falseCancelReported, gwRefundOutcome
>>

Statuses == {
    "PENDING", "PAID", "RECHARGING", "COMPLETED", "EXPIRED", "CANCELLED",
    "FAILED", "REFUND_REQUESTED", "REFUNDING", "REFUND_PENDING",
    "REFUNDED", "REFUND_FAILED"
}

TypeOK ==
    /\ orderStatus \in Statuses
    /\ paidAtSet \in BOOLEAN
    /\ providerSucceeded \in BOOLEAN
    /\ couponStatus \in {"none", "available", "reserved", "used"}
    /\ couponExpired \in BOOLEAN
    /\ subStatus \in {"none", "active", "revoked"}
    /\ refundSubRevoked \in BOOLEAN
    /\ refundRollbackFailed \in BOOLEAN
    /\ refundOriginStatus \in {"none", "COMPLETED", "REFUND_REQUESTED", "REFUND_FAILED"}
    /\ deductedHeld \in BOOLEAN
    /\ userBalance \in 0..2
    /\ falseCancelReported \in BOOLEAN
    /\ gwRefundOutcome \in {"none", "ok", "pending", "fail"}

Init ==
    /\ orderStatus = "PENDING"
    /\ paidAtSet = FALSE
    /\ providerSucceeded = FALSE
    /\ couponStatus = "reserved"
    /\ couponExpired = FALSE
    /\ subStatus = "none"
    /\ refundSubRevoked = FALSE
    /\ refundRollbackFailed = FALSE
    /\ refundOriginStatus = "none"
    /\ deductedHeld = FALSE
    /\ userBalance = 1
    /\ falseCancelReported = FALSE
    /\ gwRefundOutcome = "none"

\* --- Pre-payment transitions ---

\* CreateOrder invokeProvider fails (timeout/network error).
\* Buggy: non-coupon branch overwrites status=FAILED with no WHERE status='PENDING'
\*        and no paid_at IS NULL guard.
CreateProviderFail ==
    /\ IF Mode = "buggy" THEN
           /\ orderStatus \in {"PENDING", "PAID", "COMPLETED"}
           /\ orderStatus' = "FAILED"
           /\ couponStatus' = IF couponStatus = "reserved" THEN "available" ELSE couponStatus
       ELSE
           /\ orderStatus = "PENDING"
           /\ ~paidAtSet
           /\ orderStatus' = "FAILED"
           /\ couponStatus' = IF couponStatus = "reserved" THEN "available" ELSE couponStatus
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponExpired, subStatus,
                   refundSubRevoked, refundRollbackFailed, refundOriginStatus,
                   deductedHeld, userBalance, falseCancelReported, gwRefundOutcome>>

\* User or Admin cancels order (cancelCore).
\* Buggy: if CAS affects 0 rows because webhook raced PENDING->PAID/COMPLETED,
\*        cancelCore still returns "cancelled".
CancelOrder ==
    /\ IF orderStatus = "PENDING" THEN
           /\ orderStatus' = "CANCELLED"
           /\ couponStatus' = IF couponStatus = "reserved" THEN "available" ELSE couponStatus
           /\ falseCancelReported' = falseCancelReported
       ELSE
           \* Concurrent race: caller initially observed PENDING, now DB is PAID/COMPLETED
           /\ orderStatus \in {"PAID", "RECHARGING", "COMPLETED"}
           /\ orderStatus' = orderStatus
           /\ couponStatus' = couponStatus
           /\ falseCancelReported' = (falseCancelReported \/ (Mode = "buggy"))
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponExpired, subStatus,
                   refundSubRevoked, refundRollbackFailed, refundOriginStatus,
                   deductedHeld, userBalance, gwRefundOutcome>>

\* Time passes and coupon expires while available (after cancel/fail).
CouponExpires ==
    /\ couponStatus = "available"
    /\ ~couponExpired
    /\ couponExpired' = TRUE
    /\ UNCHANGED <<orderStatus, paidAtSet, providerSucceeded, couponStatus, subStatus,
                   refundSubRevoked, refundRollbackFailed, refundOriginStatus,
                   deductedHeld, userBalance, falseCancelReported, gwRefundOutcome>>

\* Upstream payment succeeds and webhook arrives.
\* Buggy #1: FAILED order with paidAtSet=FALSE falls into alreadyProcessed -> executeFulfillment
\*           without setting paidAtSet=TRUE!
\* Buggy #2: CANCELLED order with expired available coupon auto-consumes expired coupon!
WebhookPaid ==
    /\ ~paidAtSet
    /\ providerSucceeded' = TRUE
    /\ \/ /\ orderStatus = "PENDING"
          /\ orderStatus' = "PAID"
          /\ paidAtSet' = TRUE
          /\ couponStatus' = IF couponStatus \in {"reserved", "available"} THEN "used" ELSE couponStatus
       \/ /\ orderStatus = "CANCELLED"
          /\ IF Mode = "buggy" THEN
                 \* Buggy: consumeOrderCoupon ignores couponExpired!
                 /\ orderStatus' = "PAID"
                 /\ paidAtSet' = TRUE
                 /\ couponStatus' = IF couponStatus = "available" THEN "used" ELSE couponStatus
             ELSE
                 \* Fixed: expired coupon triggers conflict/manual review instead of auto-consuming
                 /\ IF couponExpired /\ couponStatus = "available" THEN
                        /\ orderStatus' = "FAILED"
                        /\ paidAtSet' = TRUE
                        /\ couponStatus' = "available"
                    ELSE
                        /\ orderStatus' = "PAID"
                        /\ paidAtSet' = TRUE
                        /\ couponStatus' = IF couponStatus = "available" THEN "used" ELSE couponStatus
       \/ /\ orderStatus = "FAILED"
          /\ IF Mode = "buggy" THEN
                 \* Buggy: toPaid CAS misses FAILED -> alreadyProcessed -> executeFulfillment
                 \* with paidAtSet STILL FALSE!
                 /\ orderStatus' = "RECHARGING"
                 /\ paidAtSet' = FALSE
                 /\ couponStatus' = couponStatus
             ELSE
                 \* Fixed: unpaid FAILED order cannot fulfill without marking paid_at first
                 /\ orderStatus' = "PAID"
                 /\ paidAtSet' = TRUE
                 /\ couponStatus' = IF couponStatus \in {"reserved", "available"} /\ ~couponExpired
                                    THEN "used" ELSE couponStatus
    /\ UNCHANGED <<couponExpired, subStatus, refundSubRevoked, refundRollbackFailed,
                   refundOriginStatus, deductedHeld, userBalance, falseCancelReported,
                   gwRefundOutcome>>

\* Fulfillment completes (credits balance + activates subscription).
FulfillComplete ==
    /\ orderStatus \in {"PAID", "RECHARGING"}
    /\ IF Mode = "fixed" THEN paidAtSet ELSE TRUE
    /\ orderStatus' = "COMPLETED"
    /\ userBalance' = IF userBalance < 2 THEN userBalance + 1 ELSE userBalance
    /\ subStatus' = "active"
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponStatus, couponExpired,
                   refundSubRevoked, refundRollbackFailed, refundOriginStatus,
                   deductedHeld, falseCancelReported, gwRefundOutcome>>

\* --- Refund transitions ---

\* Admin initiates refund (PrepareRefund + ExecuteRefund lock & deduct).
\* Models subscription revocation path (when remaining days <= SubDaysToDeduct)
\* and balance deduction skip on retry after REFUND_ROLLBACK_FAILED.
StartRefund ==
    /\ orderStatus \in {"COMPLETED", "REFUND_REQUESTED", "REFUND_FAILED"}
    /\ refundOriginStatus' = orderStatus
    /\ orderStatus' = "REFUNDING"
    /\ gwRefundOutcome' = "none"
    /\ IF ~refundRollbackFailed THEN
           /\ userBalance' = IF userBalance > 0 THEN userBalance - 1 ELSE 0
           /\ deductedHeld' = TRUE
           /\ IF subStatus = "active" THEN
                  /\ subStatus' = "revoked"
                  /\ refundSubRevoked' = TRUE
              ELSE
                  /\ subStatus' = subStatus
                  /\ refundSubRevoked' = FALSE
       ELSE
           \* Retry after prior rollback failure: deduction skipped, still held!
           /\ userBalance' = userBalance
           /\ deductedHeld' = TRUE
           /\ subStatus' = subStatus
           /\ refundSubRevoked' = refundSubRevoked
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponStatus, couponExpired,
                   refundRollbackFailed, falseCancelReported>>

\* Gateway returns success -> markRefundOk.
RefundGatewaySuccess ==
    /\ orderStatus = "REFUNDING"
    /\ orderStatus' = "REFUNDED"
    /\ deductedHeld' = FALSE
    /\ refundRollbackFailed' = FALSE
    /\ gwRefundOutcome' = "ok"
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponStatus, couponExpired,
                   subStatus, refundSubRevoked, refundOriginStatus, userBalance,
                   falseCancelReported>>

\* Gateway fails -> RollbackRefund + restoreStatus or REFUND_FAILED.
\* Buggy #1: If subStatus="revoked" (refundSubRevoked=TRUE), ExtendSubscription fails
\*           on soft-deleted row -> rollback fails!
\* Buggy #2: On retry from REFUND_FAILED (where refundRollbackFailed=TRUE and current
\*           deduction was 0), RollbackRefund returns TRUE and restoreStatus sets
\*           orderStatus = "COMPLETED" even though balance/sub is still deducted!
RefundGatewayFailRollbackOK ==
    /\ orderStatus = "REFUNDING"
    /\ gwRefundOutcome' = "fail"
    /\ IF Mode = "buggy" THEN
           \* Case A: Prior rollback failed -> retry had BalanceToDeduct=0 -> RollbackRefund
           \* returns TRUE -> restoreStatus clobbers REFUND_FAILED back to COMPLETED!
           IF refundRollbackFailed THEN
               /\ orderStatus' = IF refundOriginStatus = "REFUND_REQUESTED"
                                 THEN "REFUND_REQUESTED" ELSE "COMPLETED"
               /\ userBalance' = userBalance
               /\ subStatus' = subStatus
               /\ deductedHeld' = TRUE \* STILL MISSING!
               /\ refundSubRevoked' = refundSubRevoked
               /\ refundRollbackFailed' = TRUE
           ELSE
               \* Case B: First attempt, balance rollback ok, BUT if sub was revoked,
               \* ExtendSubscription fails -> falls into RollbackFail below.
               /\ ~refundSubRevoked
               /\ orderStatus' = IF refundOriginStatus = "REFUND_REQUESTED"
                                 THEN "REFUND_REQUESTED" ELSE "COMPLETED"
               /\ userBalance' = IF userBalance < 2 THEN userBalance + 1 ELSE userBalance
               /\ subStatus' = subStatus
               /\ deductedHeld' = FALSE
               /\ refundSubRevoked' = FALSE
               /\ refundRollbackFailed' = FALSE
       ELSE
           \* Fixed:
           \* 1. If prior rollback failed, never restore to COMPLETED; stay REFUND_FAILED!
           \* 2. If refundSubRevoked, call RestoreSubscription instead of ExtendSubscription!
           IF refundRollbackFailed THEN
               /\ orderStatus' = "REFUND_FAILED"
               /\ userBalance' = userBalance
               /\ subStatus' = subStatus
               /\ deductedHeld' = TRUE
               /\ refundSubRevoked' = refundSubRevoked
               /\ refundRollbackFailed' = TRUE
           ELSE
               /\ orderStatus' = refundOriginStatus
               /\ userBalance' = IF userBalance < 2 THEN userBalance + 1 ELSE userBalance
               /\ subStatus' = IF refundSubRevoked THEN "active" ELSE subStatus
               /\ deductedHeld' = FALSE
               /\ refundSubRevoked' = FALSE
               /\ refundRollbackFailed' = FALSE
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponStatus, couponExpired,
                   refundOriginStatus, falseCancelReported>>

\* Gateway fails AND rollback fails (e.g., DB error or buggy ExtendSubscription on revoked sub).
RefundGatewayFailRollbackErr ==
    /\ orderStatus = "REFUNDING"
    /\ orderStatus' = "REFUND_FAILED"
    /\ refundRollbackFailed' = TRUE
    /\ deductedHeld' = TRUE
    /\ gwRefundOutcome' = "fail"
    /\ UNCHANGED <<paidAtSet, providerSucceeded, couponStatus, couponExpired,
                   subStatus, refundSubRevoked, refundOriginStatus, userBalance,
                   falseCancelReported>>

Next ==
    \/ CreateProviderFail
    \/ CancelOrder
    \/ CouponExpires
    \/ WebhookPaid
    \/ FulfillComplete
    \/ StartRefund
    \/ RefundGatewaySuccess
    \/ RefundGatewayFailRollbackOK
    \/ RefundGatewayFailRollbackErr

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* INV1: A COMPLETED order must ALWAYS have paid_at recorded (never fulfilled unpaid/missing paid_at).
CompletedMustBePaid ==
    orderStatus = "COMPLETED" => paidAtSet

\* INV2: CreateOrder provider failure must never overwrite an already PAID/COMPLETED order.
PaidNeverOverwrittenByCreateFail ==
    paidAtSet => (orderStatus /= "FAILED" \/ (couponExpired /\ couponStatus = "available"))

\* INV3: cancelCore must never report "cancelled" if the order is already PAID/RECHARGING/COMPLETED.
NoFalseCancelledOnPaid ==
    ~falseCancelReported

\* INV4: An expired coupon must NEVER be auto-consumed into "used".
ExpiredCouponNeverConsumed ==
    couponExpired => couponStatus /= "used"

\* INV5: An order with unrecovered deduction (deductedHeld=TRUE / REFUND_ROLLBACK_FAILED)
\*       must NEVER be restored to COMPLETED!
NoCompletedWithMissingDeduction ==
    (orderStatus = "COMPLETED") => (~deductedHeld /\ ~refundRollbackFailed)

\* INV6: If a refund succeeded in rolling back a revoked subscription without DB error,
\*       the subscription must be active again when order is COMPLETED.
CompletedSubscriptionActive ==
    (orderStatus = "COMPLETED") => (subStatus = "active")

Safety ==
    /\ TypeOK
    /\ CompletedMustBePaid
    /\ PaidNeverOverwrittenByCreateFail
    /\ NoFalseCancelledOnPaid
    /\ ExpiredCouponNeverConsumed
    /\ NoCompletedWithMissingDeduction
    /\ CompletedSubscriptionActive

=============================================================================

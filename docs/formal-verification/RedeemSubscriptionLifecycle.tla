--------------------- MODULE RedeemSubscriptionLifecycle ---------------------
(***************************************************************************
 * Formal TLA+ Verification Model for sub2api Redeem Code & User Subscription
 * State Machines.
 *
 * Covers:
 *   - backend/internal/service/redeem_service.go
 *   - backend/internal/service/admin_user.go (ExpireRedeemCode, DeleteRedeemCode)
 *   - backend/internal/repository/redeem_code_repo.go (BatchUpdate, Use)
 *   - backend/internal/repository/user_repo.go (ApplyRedeemBalanceAdjustment)
 *   - backend/internal/service/subscription_service.go (updateExistingSubscriptionTerm,
 *       restartExistingSubscriptionTerm, ValidateAndCheckLimits)
 *   - backend/internal/service/user_subscription.go (CheckDailyLimit)
 *
 * Models 5 verified bugs:
 *   1. Double-redeem cycle: used -> ExpireRedeemCode -> expired -> BatchUpdate(unused) -> Redeem!
 *   2. BatchUpdate TOCTOU: concurrent Redeem commits 'used' between SELECT and UPDATE.
 *   3. Admin hard-delete of 'used' redeem code destroys idempotency anchor.
 *   4. Negative balance redeem code floors overdrawn balance to 0 (GREATEST(balance+delta, 0)),
 *      wiping user debt!
 *   5. Subscription self-unsuspension bypass: suspended -> active via user Redeem/Renewal,
 *      plus off-by-one quota check at usage == limit.
 ***************************************************************************)
EXTENDS Integers

CONSTANT Mode \* "buggy" or "fixed"

VARIABLES
    codeStatus,        \* "unused","used","expired","disabled","deleted"
    batchUpdateSnap,   \* "none","unused","expired" (unlocked read snapshot for BatchUpdate TOCTOU)
    redeemCount,       \* 0..3
    userBalance,       \* -2..4 (negative represents legitimate usage overdraft)
    negCodeUsed,       \* BOOLEAN: whether a -1 adjustment code was applied
    balanceBeforeNeg,  \* balance right before applying -1 code
    subStatus,         \* "active","suspended","expired"
    adminSuspended,    \* BOOLEAN: whether admin explicitly suspended the subscription
    subUsage,          \* 0..2
    subLimit,          \* 1 (constant quota limit)
    admittedOverLimit  \* BOOLEAN

vars == <<
    codeStatus, batchUpdateSnap, redeemCount, userBalance, negCodeUsed,
    balanceBeforeNeg, subStatus, adminSuspended, subUsage, subLimit, admittedOverLimit
>>

TypeOK ==
    /\ codeStatus \in {"unused", "used", "expired", "disabled", "deleted"}
    /\ batchUpdateSnap \in {"none", "unused", "expired"}
    /\ redeemCount \in 0..3
    /\ userBalance \in -3..4
    /\ negCodeUsed \in BOOLEAN
    /\ balanceBeforeNeg \in -3..4
    /\ subStatus \in {"active", "suspended", "expired"}
    /\ adminSuspended \in BOOLEAN
    /\ subUsage \in 0..2
    /\ subLimit = 1
    /\ admittedOverLimit \in BOOLEAN

Init ==
    /\ codeStatus = "unused"
    /\ batchUpdateSnap = "none"
    /\ redeemCount = 0
    /\ userBalance = -2          \* User has existing usage overdraft (-2)
    /\ negCodeUsed = FALSE
    /\ balanceBeforeNeg = -2
    /\ subStatus = "active"
    /\ adminSuspended = FALSE
    /\ subUsage = 0
    /\ subLimit = 1
    /\ admittedOverLimit = FALSE

\* User redeems the code (WHERE status='unused' SET status='used')
RedeemCode ==
    /\ codeStatus = "unused"
    /\ redeemCount < 3
    /\ codeStatus' = "used"
    /\ redeemCount' = redeemCount + 1
    /\ UNCHANGED <<batchUpdateSnap, userBalance, negCodeUsed, balanceBeforeNeg,
                   subStatus, adminSuspended, subUsage, subLimit, admittedOverLimit>>

\* Abstract repository expiry write. Fixed assumes status != used is checked
\* atomically by the UPDATE, not by an earlier service read. The real SQL
\* read/commit/write interleaving is covered by a PostgreSQL regression, not TLC.
AdminExpireCode ==
    /\ IF Mode = "buggy" THEN
           /\ codeStatus \in {"unused", "used", "disabled"}
           /\ codeStatus' = "expired"
       ELSE
           /\ codeStatus \in {"unused", "disabled"}
           /\ codeStatus' = "expired"
    /\ UNCHANGED <<batchUpdateSnap, redeemCount, userBalance, negCodeUsed,
                   balanceBeforeNeg, subStatus, adminSuspended, subUsage,
                   subLimit, admittedOverLimit>>

\* Admin calls BatchUpdate(status='unused') — step 1: read current status
BatchUpdateRead ==
    /\ batchUpdateSnap = "none"
    /\ codeStatus \in {"unused", "expired"}
    /\ batchUpdateSnap' = codeStatus
    /\ UNCHANGED <<codeStatus, redeemCount, userBalance, negCodeUsed, balanceBeforeNeg,
                   subStatus, adminSuspended, subUsage, subLimit, admittedOverLimit>>

\* Admin calls BatchUpdate(status='unused') — step 2: write status='unused'
\* Buggy: no WHERE status != 'used' (TOCTOU!) and allows expired -> unused
BatchUpdateWrite ==
    /\ batchUpdateSnap \in {"unused", "expired"}
    /\ batchUpdateSnap' = "none"
    /\ IF Mode = "buggy" THEN
           /\ codeStatus /= "deleted"
           /\ codeStatus' = "unused"
       ELSE
           \* Fixed: SQL WHERE status != 'used' AND never transitions 'used'
           /\ IF codeStatus \in {"unused", "disabled", "expired"} /\ redeemCount = 0 THEN
                  codeStatus' = "unused"
              ELSE
                  codeStatus' = codeStatus
    /\ UNCHANGED <<redeemCount, userBalance, negCodeUsed, balanceBeforeNeg,
                   subStatus, adminSuspended, subUsage, subLimit, admittedOverLimit>>

\* Abstract repository DELETE: fixed checks the current row under its write lock.
\* A separate service pre-read does not establish this atomic guard.
AdminDeleteCode ==
    /\ codeStatus /= "deleted"
    /\ IF Mode = "buggy" THEN
           codeStatus' = "deleted"
       ELSE
           /\ codeStatus /= "used"
           /\ codeStatus' = "deleted"
    /\ UNCHANGED <<batchUpdateSnap, redeemCount, userBalance, negCodeUsed,
                   balanceBeforeNeg, subStatus, adminSuspended, subUsage,
                   subLimit, admittedOverLimit>>

\* Apply a negative balance redeem code (delta = -1) to an overdrawn user (balance = -2).
\* Buggy: GREATEST(balance + (-1), 0) = 0 -> WIPES $2 debt!
\* Fixed: CASE WHEN balance <= 0 THEN balance + delta ELSE GREATEST(balance + delta, 0) END
\*        (never increases balance when delta < 0!)
ApplyNegativeRedeem ==
    /\ ~negCodeUsed
    /\ negCodeUsed' = TRUE
    /\ balanceBeforeNeg' = userBalance
    /\ IF Mode = "buggy" THEN
           userBalance' = IF userBalance - 1 > 0 THEN userBalance - 1 ELSE 0
       ELSE
           userBalance' = IF userBalance <= 0 THEN userBalance - 1
                          ELSE IF userBalance - 1 > 0 THEN userBalance - 1 ELSE 0
    /\ UNCHANGED <<codeStatus, batchUpdateSnap, redeemCount, subStatus,
                   adminSuspended, subUsage, subLimit, admittedOverLimit>>

\* Admin suspends user subscription
AdminSuspendSub ==
    /\ subStatus = "active"
    /\ subStatus' = "suspended"
    /\ adminSuspended' = TRUE
    /\ UNCHANGED <<codeStatus, batchUpdateSnap, redeemCount, userBalance, negCodeUsed,
                   balanceBeforeNeg, subUsage, subLimit, admittedOverLimit>>

\* User redeems a subscription code or wins a lottery subscription prize
\* Buggy: updateExistingSubscriptionTerm / restartExistingSubscriptionTerm unconditionally
\*        flips Status = "active", bypassing admin suspension!
UserRenewOrRedeemSub ==
    /\ subStatus \in {"active", "suspended", "expired"}
    /\ IF Mode = "buggy" THEN
           subStatus' = "active"
       ELSE
           \* Fixed: preserve suspended status unless explicitly unsuspended by admin
           subStatus' = IF subStatus = "suspended" THEN "suspended" ELSE "active"
    /\ UNCHANGED <<codeStatus, batchUpdateSnap, redeemCount, userBalance, negCodeUsed,
                   balanceBeforeNeg, adminSuspended, subUsage, subLimit, admittedOverLimit>>

\* Subscription usage request admission (ValidateAndCheckLimits calls CheckDailyLimit(0))
\* Buggy: usage + 0 <= limit allows extra request when usage == limit!
\* Fixed: usage + 0 < limit (rejects when usage >= limit)!
AdmitSubRequest ==
    /\ subStatus = "active"
    /\ subUsage < 2
    /\ IF Mode = "buggy" THEN
           /\ subUsage <= subLimit
           /\ subUsage' = subUsage + 1
           /\ admittedOverLimit' = (subUsage >= subLimit)
       ELSE
           /\ subUsage < subLimit
           /\ subUsage' = subUsage + 1
           /\ admittedOverLimit' = FALSE
    /\ UNCHANGED <<codeStatus, batchUpdateSnap, redeemCount, userBalance, negCodeUsed,
                   balanceBeforeNeg, subStatus, adminSuspended, subLimit>>

Next ==
    \/ RedeemCode
    \/ AdminExpireCode
    \/ BatchUpdateRead
    \/ BatchUpdateWrite
    \/ AdminDeleteCode
    \/ ApplyNegativeRedeem
    \/ AdminSuspendSub
    \/ UserRenewOrRedeemSub
    \/ AdmitSubRequest

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* INV1: A redeem code can NEVER be redeemed more than once.
AtMostOnceRedemption ==
    redeemCount <= 1

\* INV2: Once redeemed, a code's status must remain 'used' (never deleted/expired/unused).
UsedCodeImmutable ==
    redeemCount >= 1 => codeStatus = "used"

\* INV3: A negative balance adjustment code must NEVER increase the user's balance.
NoDebtWipeOnNegativeRedeem ==
    negCodeUsed => (userBalance <= balanceBeforeNeg)

\* INV4: User-triggered renewal/redemption must NEVER unsuspend an admin-suspended subscription.
NoSelfUnsuspend ==
    adminSuspended => (subStatus = "suspended")

\* INV5: Requests must NEVER be admitted once subscription usage has reached 100% of limit.
StrictQuotaBoundary ==
    ~admittedOverLimit /\ subUsage <= subLimit

Safety ==
    /\ TypeOK
    /\ AtMostOnceRedemption
    /\ UsedCodeImmutable
    /\ NoDebtWipeOnNegativeRedeem
    /\ NoSelfUnsuspend
    /\ StrictQuotaBoundary

=============================================================================

-------------------- MODULE AuthPendingSessionAndCleanup --------------------
(***************************************************************************
 * Formal TLA+ Verification Model for sub2api PendingAuthSession,
 * UsageCleanupTask, and AuthCacheInvalidationOutbox State Machines.
 *
 * Covers:
 *   - backend/internal/service/auth_pending_identity_service.go (IssueCompletionCode)
 *   - backend/internal/handler/auth_oauth_pending_flow.go (consumePendingOAuthBrowserSessionTx,
 *       ExchangePendingOAuthCompletion)
 *   - backend/internal/repository/usage_cleanup_repo.go (MarkTaskSucceeded, MarkTaskFailed)
 *   - backend/internal/repository/auth_cache_invalidation_outbox_repo.go (DeleteClaimed)
 *
 * Models 5 verified bugs:
 *   1. consumePendingOAuthBrowserSessionTx reads ConsumedAt==nil without FOR UPDATE
 *      and writes unconditional UpdateOneID without WHERE consumed_at IS NULL ->
 *      concurrent double-consumption!
 *   2. IssueCompletionCode lacks WHERE consumed_at IS NULL AND expires_at > now ->
 *      re-arms completion code / rebinds browser_session_key on consumed/expired sessions!
 *   3. ExchangePendingOAuthCompletion skips user active check when intent=bind_current_user!
 *   4. UsageCleanupTask MarkTaskSucceeded/MarkTaskFailed omit WHERE status='running' ->
 *      overwrites terminal 'canceled' task back to 'succeeded'/'failed'!
 *   5. AuthCacheInvalidationOutbox DeleteClaimed omits AND delivery_stage=1 ->
 *      can delete a Stage 0 entry before second-pass invalidation!
 ***************************************************************************)
EXTENDS Naturals

CONSTANT Mode \* "buggy" or "fixed"

Callers == {"c1", "c2"}

VARIABLES
    \* PendingAuthSession state
    sessConsumed,       \* BOOLEAN
    sessExpired,        \* BOOLEAN
    sessCodeVersion,    \* 0..2 (incremented by IssueCompletionCode)
    reissuedAfterEnd,   \* BOOLEAN: latch if IssueCompletionCode succeeded on consumed/expired
    callerRead,         \* [Callers -> {"none","saw_unconsumed","done"}]
    consumeCount,       \* 0..2
    targetUserActive,   \* BOOLEAN
    boundInactiveUser,  \* BOOLEAN
    \* UsageCleanupTask state
    cleanupStatus,      \* "pending","running","succeeded","failed","canceled"
    cleanupWasCanceled, \* BOOLEAN
    \* AuthCacheInvalidationOutbox state
    outboxStage,        \* 0..1
    outboxDeleted,      \* BOOLEAN
    deletedAtStage0     \* BOOLEAN

vars == <<
    sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
    callerRead, consumeCount, targetUserActive, boundInactiveUser,
    cleanupStatus, cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0
>>

TypeOK ==
    /\ sessConsumed \in BOOLEAN
    /\ sessExpired \in BOOLEAN
    /\ sessCodeVersion \in 0..2
    /\ reissuedAfterEnd \in BOOLEAN
    /\ callerRead \in [Callers -> {"none", "saw_unconsumed", "done"}]
    /\ consumeCount \in 0..2
    /\ targetUserActive \in BOOLEAN
    /\ boundInactiveUser \in BOOLEAN
    /\ cleanupStatus \in {"pending", "running", "succeeded", "failed", "canceled"}
    /\ cleanupWasCanceled \in BOOLEAN
    /\ outboxStage \in 0..1
    /\ outboxDeleted \in BOOLEAN
    /\ deletedAtStage0 \in BOOLEAN

Init ==
    /\ sessConsumed = FALSE
    /\ sessExpired = FALSE
    /\ sessCodeVersion = 1
    /\ reissuedAfterEnd = FALSE
    /\ callerRead = [c \in Callers |-> "none"]
    /\ consumeCount = 0
    /\ targetUserActive = FALSE
    /\ boundInactiveUser = FALSE
    /\ cleanupStatus = "pending"
    /\ cleanupWasCanceled = FALSE
    /\ outboxStage = 0
    /\ outboxDeleted = FALSE
    /\ deletedAtStage0 = FALSE

\* --- PendingAuthSession transitions ---

\* Caller reads PendingAuthSession before consuming (no FOR UPDATE in buggy code).
CallerReadSession(c) ==
    /\ callerRead[c] = "none"
    /\ ~sessConsumed
    /\ ~sessExpired
    /\ callerRead' = [callerRead EXCEPT ![c] = "saw_unconsumed"]
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   consumeCount, targetUserActive, boundInactiveUser,
                   cleanupStatus, cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

\* Caller runs consumePendingOAuthBrowserSessionTx.
\* Buggy: unconditional UpdateOneID.SetConsumedAt(now) -> both callers succeed!
\* Fixed: conditional Update().Where(IDEQ, ConsumedAtIsNil(), ExpiresAtGTE(now)) -> only 1 wins!
CallerConsumeSession(c) ==
    /\ callerRead[c] = "saw_unconsumed"
    /\ callerRead' = [callerRead EXCEPT ![c] = "done"]
    /\ IF Mode = "buggy" THEN
           /\ sessConsumed' = TRUE
           /\ consumeCount' = consumeCount + 1
       ELSE
           IF ~sessConsumed /\ ~sessExpired THEN
               /\ sessConsumed' = TRUE
               /\ consumeCount' = consumeCount + 1
           ELSE
               UNCHANGED <<sessConsumed, consumeCount>>
    /\ UNCHANGED <<sessExpired, sessCodeVersion, reissuedAfterEnd,
                   targetUserActive, boundInactiveUser,
                   cleanupStatus, cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

\* Session TTL expires.
SessionExpire ==
    /\ ~sessExpired
    /\ sessExpired' = TRUE
    /\ UNCHANGED <<sessConsumed, sessCodeVersion, reissuedAfterEnd, callerRead,
                   consumeCount, targetUserActive, boundInactiveUser,
                   cleanupStatus, cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

\* IssueCompletionCode called on session.
\* Buggy: no guard on ConsumedAtIsNil() or ExpiresAtGT(now).
IssueCode ==
    /\ sessCodeVersion < 2
    /\ IF Mode = "buggy" THEN
           /\ sessCodeVersion' = sessCodeVersion + 1
           /\ reissuedAfterEnd' = (reissuedAfterEnd \/ sessConsumed \/ sessExpired)
       ELSE
           /\ ~sessConsumed
           /\ ~sessExpired
           /\ sessCodeVersion' = sessCodeVersion + 1
           /\ reissuedAfterEnd' = reissuedAfterEnd
    /\ UNCHANGED <<sessConsumed, sessExpired, callerRead, consumeCount,
                   targetUserActive, boundInactiveUser,
                   cleanupStatus, cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

\* ExchangePendingOAuthCompletion with intent=bind_current_user.
\* Buggy: only checks ensureLoginUserActive when canIssueTokenPair (intent=login), not bind_current_user!
ExchangeBindCurrentUser ==
    /\ ~sessConsumed
    /\ ~sessExpired
    /\ ~boundInactiveUser
    /\ IF Mode = "buggy" THEN
           boundInactiveUser' = ~targetUserActive
       ELSE
           /\ targetUserActive
           /\ boundInactiveUser' = FALSE
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   callerRead, consumeCount, targetUserActive,
                   cleanupStatus, cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

\* --- UsageCleanupTask transitions ---

CleanupClaim ==
    /\ cleanupStatus = "pending"
    /\ cleanupStatus' = "running"
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   callerRead, consumeCount, targetUserActive, boundInactiveUser,
                   cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

CleanupCancel ==
    /\ cleanupStatus \in {"pending", "running"}
    /\ cleanupStatus' = "canceled"
    /\ cleanupWasCanceled' = TRUE
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   callerRead, consumeCount, targetUserActive, boundInactiveUser,
                   outboxStage, outboxDeleted, deletedAtStage0>>

\* Worker finishes last batch and calls MarkTaskSucceeded / MarkTaskFailed.
\* Buggy: WHERE id=$1 without AND status='running' -> overwrites 'canceled'!
CleanupFinish ==
    /\ cleanupStatus \in {"running", "canceled"}
    /\ IF Mode = "buggy" THEN
           /\ cleanupStatus' = "succeeded"
       ELSE
           /\ cleanupStatus = "running"
           /\ cleanupStatus' = "succeeded"
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   callerRead, consumeCount, targetUserActive, boundInactiveUser,
                   cleanupWasCanceled, outboxStage, outboxDeleted, deletedAtStage0>>

\* --- AuthCacheInvalidationOutbox transitions ---

OutboxAdvanceStage1 ==
    /\ ~outboxDeleted
    /\ outboxStage = 0
    /\ outboxStage' = 1
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   callerRead, consumeCount, targetUserActive, boundInactiveUser,
                   cleanupStatus, cleanupWasCanceled, outboxDeleted, deletedAtStage0>>

\* DeleteClaimed called on outbox row.
\* Buggy: lacks AND delivery_stage = 1.
OutboxDeleteClaimed ==
    /\ ~outboxDeleted
    /\ IF Mode = "buggy" THEN
           /\ outboxDeleted' = TRUE
           /\ deletedAtStage0' = (outboxStage = 0)
       ELSE
           /\ outboxStage = 1
           /\ outboxDeleted' = TRUE
           /\ deletedAtStage0' = FALSE
    /\ UNCHANGED <<sessConsumed, sessExpired, sessCodeVersion, reissuedAfterEnd,
                   callerRead, consumeCount, targetUserActive, boundInactiveUser,
                   cleanupStatus, cleanupWasCanceled, outboxStage>>

Next ==
    \/ \E c \in Callers : CallerReadSession(c)
    \/ \E c \in Callers : CallerConsumeSession(c)
    \/ SessionExpire
    \/ IssueCode
    \/ ExchangeBindCurrentUser
    \/ CleanupClaim
    \/ CleanupCancel
    \/ CleanupFinish
    \/ OutboxAdvanceStage1
    \/ OutboxDeleteClaimed

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

PendingSessionConsumedAtMostOnce ==
    consumeCount <= 1

ConsumedOrExpiredNeverReissued ==
    ~reissuedAfterEnd

InactiveUserNeverBound ==
    ~boundInactiveUser

CanceledCleanupNeverOverwritten ==
    cleanupWasCanceled => (cleanupStatus = "canceled")

Stage0OutboxNeverDeleted ==
    ~deletedAtStage0

Safety ==
    /\ TypeOK
    /\ PendingSessionConsumedAtMostOnce
    /\ ConsumedOrExpiredNeverReissued
    /\ InactiveUserNeverBound
    /\ CanceledCleanupNeverOverwritten
    /\ Stage0OutboxNeverDeleted

=============================================================================

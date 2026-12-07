----------------------- MODULE IdempotencyAndSystemLock -----------------------
(***************************************************************************
 * Finite distinct-owner lease abstraction for SystemOperationLockService.
 * Generic IdempotencyCoordinator callbacks are NOT modeled by worker identity:
 * their request_fingerprint is payload equality, not an execution owner.
 * Production generic processing records now remain fail-closed after lease/TTL
 * expiry and survive cleanup. This model omits callback side effects, cleanup,
 * SQL statement interleavings, and partial-failure recovery; it proves none of
 * those production properties. See the real PostgreSQL barrier regression.
 *
 * Covers:
 *   - backend/internal/service/idempotency.go
 *   - backend/internal/service/system_operation_lock_service.go
 *   - backend/internal/repository/idempotency_repo.go
 *
 * Models 3 critical bugs:
 *   1. TryReclaim does NOT update request_fingerprint -> SystemOperationLock
 *      2nd+ acquisition fails ExtendProcessingLock on first tick and loses
 *      the lock after ProcessingTimeout!
 *   2. TryReclaim does NOT check expires_at <= now -> a delayed worker trying
 *      to reclaim an expired 'succeeded' row matches a freshly succeeded row
 *      (where locked_until IS NULL) and double-executes!
 *   3. MarkSucceeded / MarkFailedRetryable / Release lack ownership & status
 *      fencing -> stale worker overwrites/releases active worker's lock!
 * Stale-processing takeover below is a system-lock operation only, not a
 * supported generic callback recovery policy.
 ***************************************************************************)
EXTENDS Naturals

CONSTANT Mode \* "buggy" or "fixed"

Workers == {"w1", "w2"}
MaxClock == 6

VARIABLES
    clock,              \* 0..MaxClock
    recStatus,          \* "none","processing","succeeded","failed_retryable"
    recOwner,           \* Distinct operation ID, NOT a generic payload fingerprint
    recLockedUntil,     \* 0..MaxClock+4 (0 represents NULL)
    recExpiresAt,       \* 0..MaxClock+4
    wState,             \* [Workers -> {"idle","saw_expired_succ","holding","crashed","done"}]
    execCount,          \* Number of times mutating payload executed per TTL epoch
    lastAcquirer        \* "none" \cup Workers: worker that most recently acquired/reclaimed the lock

vars == <<clock, recStatus, recOwner, recLockedUntil, recExpiresAt, wState, execCount, lastAcquirer>>

TypeOK ==
    /\ clock \in 0..MaxClock
    /\ recStatus \in {"none", "processing", "succeeded", "failed_retryable"}
    /\ recOwner \in {"none"} \cup Workers
    /\ recLockedUntil \in 0..(MaxClock + 5)
    /\ recExpiresAt \in 0..(MaxClock + 5)
    /\ wState \in [Workers -> {"idle", "saw_expired_succ", "holding", "crashed", "done"}]
    /\ execCount \in 0..4
    /\ lastAcquirer \in {"none"} \cup Workers

Init ==
    /\ clock = 0
    /\ recStatus = "none"
    /\ recOwner = "none"
    /\ recLockedUntil = 0
    /\ recExpiresAt = 0
    /\ wState = [w \in Workers |-> "idle"]
    /\ execCount = 0
    /\ lastAcquirer = "none"

\* Worker creates new record when none exists.
AcquireNew(w) ==
    /\ wState[w] = "idle"
    /\ recStatus = "none"
    /\ recStatus' = "processing"
    /\ recOwner' = w
    /\ lastAcquirer' = w
    /\ recLockedUntil' = clock + 2
    /\ recExpiresAt' = clock + 3
    /\ wState' = [wState EXCEPT ![w] = "holding"]
    /\ execCount' = 1
    /\ UNCHANGED clock

\* Worker observes an expired 'succeeded' record (step 1 before TryReclaim).
ObserveExpiredSucceeded(w) ==
    /\ wState[w] = "idle"
    /\ recStatus = "succeeded"
    /\ recExpiresAt <= clock
    /\ wState' = [wState EXCEPT ![w] = "saw_expired_succ"]
    /\ UNCHANGED <<clock, recStatus, recOwner, recLockedUntil, recExpiresAt, execCount, lastAcquirer>>

\* Worker executes TryReclaim after observing expired 'succeeded' record.
\* Buggy: SQL only checks status='succeeded' AND (locked_until IS NULL OR locked_until <= now),
\*        forgetting AND expires_at <= now, AND not updating request_fingerprint!
ReclaimExpiredSucceeded(w) ==
    /\ wState[w] = "saw_expired_succ"
    /\ recStatus = "succeeded"
    /\ (recLockedUntil = 0 \/ recLockedUntil <= clock)
    /\ IF Mode = "fixed" THEN recExpiresAt <= clock ELSE TRUE
    /\ recStatus' = "processing"
    /\ recOwner' = IF Mode = "fixed" THEN w ELSE recOwner
    /\ lastAcquirer' = w
    /\ recLockedUntil' = clock + 2
    /\ recExpiresAt' = clock + 3
    /\ wState' = [wState EXCEPT ![w] = "holding"]
    /\ execCount' = IF recExpiresAt <= clock THEN 1 ELSE execCount + 1
    /\ UNCHANGED clock

\* Worker reclaims a crashed/expired processing lock (locked_until <= clock)
\* or a released lock (failed_retryable for SystemOperationLock).
ReclaimStaleOrReleased(w) ==
    /\ wState[w] = "idle"
    /\ ( \/ (recStatus = "processing" /\ recLockedUntil <= clock)
         \/ (recStatus = "failed_retryable" /\ recLockedUntil <= clock) )
    /\ recStatus' = "processing"
    \* Buggy: TryReclaim NEVER updates request_fingerprint (recOwner stays old owner!)
    /\ recOwner' = IF Mode = "fixed" THEN w ELSE recOwner
    /\ lastAcquirer' = w
    /\ recLockedUntil' = clock + 2
    /\ recExpiresAt' = clock + 3
    /\ wState' = [wState EXCEPT ![w] = "holding"]
    /\ execCount' = execCount
    /\ UNCHANGED clock

\* Worker holding lock attempts to renew lease (ExtendProcessingLock).
\* SQL requires status='processing' AND request_fingerprint = w.
RenewLease(w) ==
    /\ wState[w] = "holding"
    /\ recStatus = "processing"
    /\ recOwner = w
    /\ recLockedUntil < clock + 2
    /\ recLockedUntil' = clock + 2
    /\ UNCHANGED <<clock, recStatus, recOwner, recExpiresAt, wState, execCount, lastAcquirer>>

\* Worker completes and calls MarkSucceeded / Release.
\* Buggy: WHERE id=$1 only (NO status='processing', NO owner check)!
\* Fixed: WHERE id=$1 AND status='processing' AND request_fingerprint=w!
ReleaseSuccess(w) ==
    /\ wState[w] = "holding"
    /\ IF Mode = "buggy" THEN
           /\ recStatus' = "succeeded"
           /\ recLockedUntil' = 0
           /\ recExpiresAt' = clock + 3
       ELSE
           IF recStatus = "processing" /\ recOwner = w THEN
               /\ recStatus' = "succeeded"
               /\ recLockedUntil' = 0
               /\ recExpiresAt' = clock + 3
           ELSE
               UNCHANGED <<recStatus, recLockedUntil, recExpiresAt>>
    /\ wState' = [wState EXCEPT ![w] = "done"]
    /\ UNCHANGED <<clock, recOwner, execCount, lastAcquirer>>

\* Worker fails retryably (MarkFailedRetryable).
ReleaseFailedRetryable(w) ==
    /\ wState[w] = "holding"
    /\ IF Mode = "buggy" THEN
           /\ recStatus' = "failed_retryable"
           /\ recLockedUntil' = clock
       ELSE
           IF recStatus = "processing" /\ recOwner = w THEN
               /\ recStatus' = "failed_retryable"
               /\ recLockedUntil' = clock
           ELSE
               UNCHANGED <<recStatus, recLockedUntil>>
    /\ wState' = [wState EXCEPT ![w] = "idle"]
    /\ UNCHANGED <<clock, recOwner, recExpiresAt, execCount, lastAcquirer>>

\* Worker crashes while holding lock (stopped renewing, never releases).
CrashWorker(w) ==
    /\ wState[w] = "holding"
    /\ wState' = [wState EXCEPT ![w] = "crashed"]
    /\ UNCHANGED <<clock, recStatus, recOwner, recLockedUntil, recExpiresAt, execCount, lastAcquirer>>

\* Time advances by 1 tick.
Tick ==
    /\ clock < MaxClock
    /\ clock' = clock + 1
    /\ UNCHANGED <<recStatus, recOwner, recLockedUntil, recExpiresAt, wState, execCount, lastAcquirer>>

Next ==
    \/ \E w \in Workers : AcquireNew(w)
    \/ \E w \in Workers : ObserveExpiredSucceeded(w)
    \/ \E w \in Workers : ReclaimExpiredSucceeded(w)
    \/ \E w \in Workers : ReclaimStaleOrReleased(w)
    \/ \E w \in Workers : RenewLease(w)
    \/ \E w \in Workers : ReleaseSuccess(w)
    \/ \E w \in Workers : ReleaseFailedRetryable(w)
    \/ \E w \in Workers : CrashWorker(w)
    \/ Tick

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* INV1: No double execution within the same non-expired TTL window.
NoDoubleExecutionInEpoch ==
    execCount <= 1

\* INV2: Whenever DB says 'processing', request_fingerprint MUST equal the worker that
\*       acquired/reclaimed the lock (otherwise ExtendProcessingLock fails on 1st tick!).
ActiveHolderMatchesFingerprint ==
    (recStatus = "processing") => (recOwner = lastAcquirer)

\* INV3: A stale worker must never release/clobber another worker's active lock.
NoStaleReleaseOfActiveLock ==
    \A w \in Workers :
        (wState[w] = "holding" /\ recOwner = w /\ recLockedUntil > clock)
        => (recStatus = "processing")

Safety ==
    /\ TypeOK
    /\ NoDoubleExecutionInEpoch
    /\ ActiveHolderMatchesFingerprint
    /\ NoStaleReleaseOfActiveLock

=============================================================================

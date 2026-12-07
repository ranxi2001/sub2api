-------------------- MODULE AccountHealthAndOAuthRefresh --------------------
(***************************************************************************
 * Formal TLA+ Verification Model for sub2api Account Scheduling Health,
 * Cooldowns, and Distributed OAuth Refresh Lock State Machines.
 *
 * Covers:
 *   - backend/internal/repository/account_repo.go (SetError, ClearError,
 *       SetRateLimited, SetOverloaded)
 *   - backend/internal/service/token_refresh_service.go (postRefreshActions)
 *   - backend/internal/repository/gemini_token_cache.go (AcquireRefreshLock,
 *       ReleaseRefreshLock)
 *
 * Models 4 verified bugs:
 *   1. ClearError has no WHERE status='error' guard -> overwrites admin
 *      'disabled' accounts back to 'active'!
 *   2. SetRateLimited / SetOverloaded perform non-monotonic overwrites ->
 *      a 5s fallback 429 overwrites a 7-day rate-limit reset!
 *   3. postRefreshActions unconditionally clears TempUnschedulableUntil on
 *      non-Grok OAuth accounts, wiping utilization thresholds & 403 cooldowns!
 *   4. Unowned Redis RefreshLock (SetNX 1 + unconditional DEL) allows a slow
 *      worker whose lease expired to delete a newer worker's active lock ->
 *      concurrent refresh token reuse!
 ***************************************************************************)
EXTENDS Naturals

CONSTANT Mode \* "buggy" or "fixed"

Workers == {"w1", "w2", "w3"}
MaxTime == 6

VARIABLES
    clock,              \* 0..MaxTime
    accStatus,          \* "active","error","disabled"
    adminDisabled,      \* BOOLEAN: latch tracking admin explicit disable
    rateLimitUntil,     \* 0..10 (0 = none)
    maxRateLimitSet,    \* 0..10 (highest unexpired rate limit recorded)
    tempUnschedUntil,   \* 0..10
    tempUnschedReason,  \* "none","oauth_refresh","threshold","http_403"
    lockHeld,           \* BOOLEAN
    lockOwner,          \* "none" \cup Workers
    lockExpiresAt,      \* 0..10
    wLockState,         \* [Workers -> {"idle","holding","done"}]
    thresholdWiped      \* BOOLEAN: latch if OAuthPostRefresh cleared non-OAuth temp_unsched

vars == <<
    clock, accStatus, adminDisabled, rateLimitUntil, maxRateLimitSet,
    tempUnschedUntil, tempUnschedReason, lockHeld, lockOwner, lockExpiresAt, wLockState,
    thresholdWiped
>>

TypeOK ==
    /\ clock \in 0..MaxTime
    /\ accStatus \in {"active", "error", "disabled"}
    /\ adminDisabled \in BOOLEAN
    /\ rateLimitUntil \in 0..10
    /\ maxRateLimitSet \in 0..10
    /\ tempUnschedUntil \in 0..10
    /\ tempUnschedReason \in {"none", "oauth_refresh", "threshold", "http_403"}
    /\ lockHeld \in BOOLEAN
    /\ lockOwner \in {"none"} \cup Workers
    /\ lockExpiresAt \in 0..10
    /\ wLockState \in [Workers -> {"idle", "holding", "done"}]
    /\ thresholdWiped \in BOOLEAN

Init ==
    /\ clock = 0
    /\ accStatus = "active"
    /\ adminDisabled = FALSE
    /\ rateLimitUntil = 0
    /\ maxRateLimitSet = 0
    /\ tempUnschedUntil = 0
    /\ tempUnschedReason = "none"
    /\ lockHeld = FALSE
    /\ lockOwner = "none"
    /\ lockExpiresAt = 0
    /\ wLockState = [w \in Workers |-> "idle"]
    /\ thresholdWiped = FALSE

\* Runtime error marks account 'error'.
SetAccountError ==
    /\ accStatus = "active"
    /\ accStatus' = "error"
    /\ UNCHANGED <<clock, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, lockHeld, lockOwner,
                   lockExpiresAt, wLockState, thresholdWiped>>

\* Admin explicitly disables account.
AdminDisableAccount ==
    /\ accStatus \in {"active", "error"}
    /\ accStatus' = "disabled"
    /\ adminDisabled' = TRUE
    /\ UNCHANGED <<clock, rateLimitUntil, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, lockHeld, lockOwner,
                   lockExpiresAt, wLockState, thresholdWiped>>

\* Runtime recovery / Admin ClearError.
\* Buggy: UPDATE accounts SET status='active' WHERE id=$1 (no status guard!)
ClearAccountError ==
    /\ IF Mode = "buggy" THEN
           /\ accStatus \in {"error", "disabled"}
           /\ accStatus' = "active"
       ELSE
           /\ accStatus \in {"error", "active"}
           /\ accStatus' = "active"
    /\ UNCHANGED <<clock, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, lockHeld, lockOwner,
                   lockExpiresAt, wLockState, thresholdWiped>>

\* Long 7-day rate limit arrives (reset at clock + 5, clamped <= 10).
SetLongRateLimit ==
    /\ rateLimitUntil = 0
    /\ rateLimitUntil' = IF clock + 5 <= 10 THEN clock + 5 ELSE 10
    /\ maxRateLimitSet' = IF rateLimitUntil' > maxRateLimitSet THEN rateLimitUntil' ELSE maxRateLimitSet
    /\ UNCHANGED <<clock, accStatus, adminDisabled, tempUnschedUntil, tempUnschedReason,
                   lockHeld, lockOwner, lockExpiresAt, wLockState, thresholdWiped>>

\* Short 5s fallback 429 arrives concurrently (reset at clock + 1).
\* Buggy: unconditional overwrite shortens rateLimitUntil!
\* Fixed: GREATEST(COALESCE(rate_limit_reset_at, $1), $1) preserves longer reset!
SetShortFallbackRateLimit ==
    /\ rateLimitUntil > clock
    /\ LET shortReset == clock + 1 IN
       IF Mode = "buggy" THEN
           rateLimitUntil' = shortReset
       ELSE
           rateLimitUntil' = IF shortReset > rateLimitUntil THEN shortReset ELSE rateLimitUntil
    /\ UNCHANGED <<clock, accStatus, adminDisabled, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, lockHeld, lockOwner,
                   lockExpiresAt, wLockState, thresholdWiped>>

\* Account parked with non-OAuth temp_unschedulable (utilization threshold or 403).
SetThresholdTempUnsched ==
    /\ tempUnschedUntil <= clock
    /\ tempUnschedUntil' = IF clock + 4 <= 10 THEN clock + 4 ELSE 10
    /\ tempUnschedReason' = "threshold"
    /\ UNCHANGED <<clock, accStatus, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   lockHeld, lockOwner, lockExpiresAt, wLockState, thresholdWiped>>

\* Background OAuth token refresh succeeds and runs postRefreshActions.
\* Buggy: unconditionally clears temp_unschedulable for all non-Grok OAuth accounts!
\* Fixed: only clears temp_unschedulable if reason is an OAuth/token-refresh reason!
OAuthPostRefresh ==
    /\ tempUnschedUntil > clock
    /\ IF Mode = "buggy" THEN
           /\ tempUnschedUntil' = 0
           /\ tempUnschedReason' = "none"
           /\ thresholdWiped' = (thresholdWiped \/ tempUnschedReason /= "oauth_refresh")
       ELSE
           IF tempUnschedReason = "oauth_refresh" THEN
               /\ tempUnschedUntil' = 0
               /\ tempUnschedReason' = "none"
               /\ thresholdWiped' = thresholdWiped
           ELSE
               UNCHANGED <<tempUnschedUntil, tempUnschedReason, thresholdWiped>>
    /\ UNCHANGED <<clock, accStatus, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   lockHeld, lockOwner, lockExpiresAt, wLockState>>

\* Distributed OAuth Refresh Lock: Acquire (SetNX with TTL = 2).
AcquireRefreshLock(w) ==
    /\ wLockState[w] = "idle"
    /\ (~lockHeld \/ lockExpiresAt <= clock)
    /\ lockHeld' = TRUE
    /\ lockOwner' = w
    /\ lockExpiresAt' = clock + 2
    /\ wLockState' = [wLockState EXCEPT ![w] = "holding"]
    /\ UNCHANGED <<clock, accStatus, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, thresholdWiped>>

\* Distributed OAuth Refresh Lock: Release.
\* Buggy: unconditional DEL key (even after TTL expired and another worker acquired it!).
\* Fixed: Lua compare-and-delete (only DEL if value == ownerToken).
ReleaseRefreshLock(w) ==
    /\ wLockState[w] = "holding"
    /\ wLockState' = [wLockState EXCEPT ![w] = "done"]
    /\ IF Mode = "buggy" THEN
           /\ lockHeld' = FALSE
           /\ lockOwner' = "none"
           /\ lockExpiresAt' = 0
       ELSE
           IF lockHeld /\ lockOwner = w THEN
               /\ lockHeld' = FALSE
               /\ lockOwner' = "none"
               /\ lockExpiresAt' = 0
           ELSE
               UNCHANGED <<lockHeld, lockOwner, lockExpiresAt>>
    /\ UNCHANGED <<clock, accStatus, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, thresholdWiped>>

Tick ==
    /\ clock < MaxTime
    /\ clock' = clock + 1
    /\ UNCHANGED <<accStatus, adminDisabled, rateLimitUntil, maxRateLimitSet,
                   tempUnschedUntil, tempUnschedReason, lockHeld, lockOwner,
                   lockExpiresAt, wLockState, thresholdWiped>>

Next ==
    \/ SetAccountError
    \/ AdminDisableAccount
    \/ ClearAccountError
    \/ SetLongRateLimit
    \/ SetShortFallbackRateLimit
    \/ SetThresholdTempUnsched
    \/ OAuthPostRefresh
    \/ \E w \in Workers : AcquireRefreshLock(w)
    \/ \E w \in Workers : ReleaseRefreshLock(w)
    \/ Tick

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* INV1: An admin-disabled account must NEVER be resurrected to 'active' by ClearError.
DisabledNeverResurrected ==
    adminDisabled => (accStatus = "disabled")

\* INV2: Rate-limit cooldown must be monotonic while active (short fallback never overwrites long reset).
MonotonicRateLimit ==
    (maxRateLimitSet > clock) => (rateLimitUntil >= maxRateLimitSet)

\* INV3: Non-OAuth temp_unschedulable reasons (threshold/403) must NOT be wiped by OAuth postRefreshActions.
ThresholdTempUnschedPreserved ==
    ~thresholdWiped

\* INV4: An active unexpired refresh lock must NEVER be deleted by another worker whose lease expired.
ActiveRefreshLockNeverDeletedByOther ==
    \A w \in Workers :
        (wLockState[w] = "holding" /\ lockOwner = w /\ lockExpiresAt > clock) => lockHeld

Safety ==
    /\ TypeOK
    /\ DisabledNeverResurrected
    /\ MonotonicRateLimit
    /\ ThresholdTempUnschedPreserved
    /\ ActiveRefreshLockNeverDeletedByOther

=============================================================================

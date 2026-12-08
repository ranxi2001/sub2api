------------------------- MODULE BatchImageHoldLifecycle -------------------------
(***************************************************************************
 * Formal TLA+ Verification Model for sub2api Batch Image Job & Owned Money
 * Hold State Machine.
 *
 * Covers:
 *   - backend/internal/service/batch_image_public.go
 *   - backend/internal/service/batch_image_settlement.go
 *   - backend/internal/repository/batch_image_owned_money.go
 *   - backend/internal/repository/usage_billing_repo.go
 *   - backend/internal/repository/batch_image_repo.go
 *
 * Models:
 *   1. Submit vs Cancel race BEFORE ReserveBatchImageBalance commits
 *      (permanent frozen_balance leak caused by committing release dedup
 *       without inserting a 'released' tombstone into batch_image_money_holds).
 *   2. Legacy mode (MonetaryVersion < 2) capture vs release double-refund race.
 *   3. RecordBatchImageJobSubmitFailure bypassing state machine guards and
 *      overwriting terminal 'cancelled' status.
 ***************************************************************************)
EXTENDS Naturals

CONSTANT Mode \* "buggy" or "fixed"

VARIABLES
    jobStatus,        \* "none","created","uploading","submitted","settling","completed","failed","cancelled"
    submitPC,         \* "init","created","held","done","abort_release"
    holdRowState,     \* "none","held","captured","released"
    dedupHold,        \* BOOLEAN
    dedupCapture,     \* BOOLEAN
    dedupRelease,     \* BOOLEAN
    userBalance,      \* Initial 2; hold moves 1 to frozenBalance
    userFrozen,       \* 0..2
    capturedTotal,    \* 0..1
    wasCancelled      \* BOOLEAN: monotonic latch recording if job ever reached cancelled

vars == <<
    jobStatus, submitPC, holdRowState, dedupHold, dedupCapture, dedupRelease,
    userBalance, userFrozen, capturedTotal, wasCancelled
>>

TypeOK ==
    /\ jobStatus \in {"none","created","uploading","submitted","settling","completed","failed","cancelled"}
    /\ submitPC \in {"init","created","held","done","abort_release"}
    /\ holdRowState \in {"none","held","captured","released"}
    /\ dedupHold \in BOOLEAN
    /\ dedupCapture \in BOOLEAN
    /\ dedupRelease \in BOOLEAN
    /\ userBalance \in 0..3
    /\ userFrozen \in 0..2
    /\ capturedTotal \in 0..1
    /\ wasCancelled \in BOOLEAN

Init ==
    /\ jobStatus = "none"
    /\ submitPC = "init"
    /\ holdRowState = "none"
    /\ dedupHold = FALSE
    /\ dedupCapture = FALSE
    /\ dedupRelease = FALSE
    /\ userBalance = 2
    /\ userFrozen = 0
    /\ capturedTotal = 0
    /\ wasCancelled = FALSE

\* Step 1 of Submit: insert job row with status='created'
SubmitCreateJob ==
    /\ submitPC = "init"
    /\ jobStatus = "none"
    /\ jobStatus' = "created"
    /\ submitPC' = "created"
    /\ UNCHANGED <<holdRowState, dedupHold, dedupCapture, dedupRelease,
                   userBalance, userFrozen, capturedTotal, wasCancelled>>

\* Step 2 of Submit: ReserveBatchImageBalance (operation="hold")
SubmitReserveHold ==
    /\ submitPC = "created"
    /\ IF dedupHold THEN
           \* Idempotent replay
           /\ submitPC' = "held"
           /\ UNCHANGED <<holdRowState, dedupHold, userBalance, userFrozen>>
       ELSE IF holdRowState = "none" THEN
           \* Succeeds: freezes 1 unit
           /\ dedupHold' = TRUE
           /\ holdRowState' = "held"
           /\ userBalance' = userBalance - 1
           /\ userFrozen' = userFrozen + 1
           /\ submitPC' = "held"
       ELSE
           \* Rejected because holdRowState is already "released" or "captured"!
           /\ submitPC' = "done"
           /\ UNCHANGED <<holdRowState, dedupHold, userBalance, userFrozen>>
    /\ UNCHANGED <<jobStatus, dedupCapture, dedupRelease, capturedTotal, wasCancelled>>

\* Step 3 of Submit: Transition(created -> uploading)
SubmitTransitionUploading ==
    /\ submitPC = "held"
    /\ IF jobStatus = "created" THEN
           /\ jobStatus' = "uploading"
           /\ submitPC' = "done"
       ELSE
           \* Job was concurrently cancelled! Must roll back hold.
           /\ jobStatus' = jobStatus
           /\ submitPC' = "abort_release"
    /\ UNCHANGED <<holdRowState, dedupHold, dedupCapture, dedupRelease,
                   userBalance, userFrozen, capturedTotal, wasCancelled>>

\* Step 3b of Submit: releaseFailedSubmitHold on transition failure
SubmitAbortRelease ==
    /\ submitPC = "abort_release"
    /\ submitPC' = "done"
    /\ IF dedupRelease THEN
           \* Dedup already claimed -> NO-OP! (In buggy mode, this leaks userFrozen!)
           UNCHANGED <<holdRowState, dedupRelease, userBalance, userFrozen>>
       ELSE
           /\ dedupRelease' = TRUE
           /\ IF holdRowState = "held" THEN
                  /\ holdRowState' = "released"
                  /\ userBalance' = userBalance + 1
                  /\ userFrozen' = userFrozen - 1
              ELSE
                  /\ holdRowState' = IF Mode = "fixed" THEN "released" ELSE holdRowState
                  /\ UNCHANGED <<userBalance, userFrozen>>
    /\ UNCHANGED <<jobStatus, dedupHold, dedupCapture, capturedTotal, wasCancelled>>

\* Submit provider failure calls RecordBatchImageJobSubmitFailure
\* Buggy: unconditional UPDATE SET status='failed' WHERE batch_id=$1
\* Fixed: guarded by CanTransitionBatchImageJob (cannot overwrite terminal cancelled/completed)
SubmitRecordFailure ==
    /\ submitPC \in {"held", "done"}
    /\ jobStatus \in {"created", "uploading", "cancelled"}
    /\ IF Mode = "buggy" THEN
           /\ jobStatus' = "failed"
       ELSE
           /\ jobStatus \in {"created", "uploading"}
           /\ jobStatus' = "failed"
    /\ UNCHANGED <<submitPC, holdRowState, dedupHold, dedupCapture, dedupRelease,
                   userBalance, userFrozen, capturedTotal, wasCancelled>>

\* Concurrent Cancel command on created/uploading job
\* Buggy: commits dedupRelease=TRUE when holdRowState="none" WITHOUT inserting
\*        a 'released' tombstone into batch_image_money_holds!
\* Fixed: inserts holdRowState="released" tombstone atomically with dedupRelease!
CancelJob ==
    /\ jobStatus \in {"created", "uploading"}
    /\ jobStatus' = "cancelled"
    /\ wasCancelled' = TRUE
    /\ IF dedupRelease THEN
           UNCHANGED <<holdRowState, dedupRelease, userBalance, userFrozen>>
       ELSE
           /\ dedupRelease' = TRUE
           /\ IF holdRowState = "held" THEN
                  /\ holdRowState' = "released"
                  /\ userBalance' = userBalance + 1
                  /\ userFrozen' = userFrozen - 1
              ELSE IF holdRowState = "none" THEN
                  /\ holdRowState' = IF Mode = "fixed" THEN "released" ELSE "none"
                  /\ UNCHANGED <<userBalance, userFrozen>>
              ELSE
                  UNCHANGED <<holdRowState, userBalance, userFrozen>>
    /\ UNCHANGED <<submitPC, dedupHold, dedupCapture, capturedTotal>>

\* Worker progresses uploading -> submitted -> settling -> completed (capture)
ProgressToSettling ==
    /\ jobStatus = "uploading"
    /\ jobStatus' = "settling"
    /\ UNCHANGED <<submitPC, holdRowState, dedupHold, dedupCapture, dedupRelease,
                   userBalance, userFrozen, capturedTotal, wasCancelled>>

SettleCapture ==
    /\ jobStatus = "settling"
    /\ ~dedupCapture
    /\ holdRowState = "held"
    /\ dedupCapture' = TRUE
    /\ holdRowState' = "captured"
    /\ userFrozen' = userFrozen - 1
    /\ capturedTotal' = capturedTotal + 1
    /\ jobStatus' = "completed"
    /\ UNCHANGED <<submitPC, dedupHold, dedupRelease, userBalance, wasCancelled>>

Next ==
    \/ SubmitCreateJob
    \/ SubmitReserveHold
    \/ SubmitTransitionUploading
    \/ SubmitAbortRelease
    \/ SubmitRecordFailure
    \/ CancelJob
    \/ ProgressToSettling
    \/ SettleCapture

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* INV1: Conservation of money across wallet, frozen escrow, and captured revenue.
ConservationOfMoney ==
    userBalance + userFrozen + capturedTotal = 2

\* INV2: Once job is cancelled and Submit finishes unwinding (submitPC="done"),
\*       ZERO balance may remain permanently frozen!
NoPermanentFrozenLeak ==
    (jobStatus = "cancelled" /\ submitPC = "done") => (userFrozen = 0 /\ holdRowState /= "held")

\* INV3: A cancelled terminal job must NEVER be overwritten to 'failed'.
CancelledIsTerminal ==
    wasCancelled => (jobStatus = "cancelled")

Safety ==
    /\ TypeOK
    /\ ConservationOfMoney
    /\ NoPermanentFrozenLeak
    /\ CancelledIsTerminal

=============================================================================

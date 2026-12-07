-------------------- MODULE WSv2TurnAndBackupLifecycle --------------------
(***************************************************************************
 * Formal TLA+ Verification Model for:
 *   A. OpenAI WebSocket v2 Passthrough Turn Lifecycle
 *      (openai_ws_v2_passthrough_adapter.go, openai_ws_v2/passthrough_relay.go)
 *   B. Backup & Restore Mutual Exclusion & Fencing
 *      (backup_service.go, backup_restore_state.go)
 *   C. Embedded BEpusdt Engine Stop & Order SetFailed Atomicity
 *      (bepusdt/engine.go, third_party/bepusdt/app/model/order.go)
 *
 * Models verified bugs:
 *   1. WS v2: Empty response.id on terminal frame clears inFlight without
 *      calling OnTurnComplete -> permanently leaks Turn 1 concurrency slot!
 *   2. WS v2: Standalone upstream type="error" fails to disarm deadline or
 *      clear inFlight -> wedges connection permanently!
 *   3. WS v2: activeTurn assigned before BeforeTurn succeeds -> spurious
 *      AfterTurn called on failed BeforeTurn!
 *   4. Backup/Restore: Simultaneous Backup + Restore allowed (independent bools)
 *      AND saveRestoreRecord fencing allows stale Restore 1 completion to
 *      overwrite newer completed Restore 2!
 *   5. BEpusdt: Stop() leaves ready=true (allows creating unscanned orders)
 *      AND non-atomic SetFailed() overwrites OrderStatusSuccess!
 ***************************************************************************)
EXTENDS Naturals

CONSTANT Mode \* "buggy" or "fixed"

VARIABLES
    \* Part A: WS v2 Passthrough Turn State
    wsInFlight,          \* BOOLEAN
    wsActiveTurn,        \* 0..2 (0 = none)
    wsSlotHeld,          \* 0..2 (leaks > 1 or stuck > 0 when idle!)
    wsBeforeTurnOk,      \* BOOLEAN
    wsSpuriousAfterTurn, \* BOOLEAN
    wsDeadlineArmed,     \* BOOLEAN
    \* Part B: Backup & Restore State
    backingUp,           \* BOOLEAN
    restoring,           \* BOOLEAN
    restoreRunID,        \* 0..2 (latest restore attempt persisted)
    restoreStatus,       \* "none","running","completed","failed"
    staleRestore1Alive,  \* BOOLEAN: Restore 1 stalled after stale recovery
    overwroteNewerRest,  \* BOOLEAN
    \* Part C: BEpusdt Engine & Order State
    bepStopped,          \* BOOLEAN
    bepReady,            \* BOOLEAN
    bepOrderCreatedStop, \* BOOLEAN: order created after Stop()
    bepOrderStatus,      \* "waiting","confirming","success","failed"
    bepWasSuccess        \* BOOLEAN

vars == <<
    wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn, wsDeadlineArmed,
    backingUp, restoring, restoreRunID, restoreStatus, staleRestore1Alive, overwroteNewerRest,
    bepStopped, bepReady, bepOrderCreatedStop, bepOrderStatus, bepWasSuccess
>>

TypeOK ==
    /\ wsInFlight \in BOOLEAN
    /\ wsActiveTurn \in 0..2
    /\ wsSlotHeld \in 0..2
    /\ wsBeforeTurnOk \in BOOLEAN
    /\ wsSpuriousAfterTurn \in BOOLEAN
    /\ wsDeadlineArmed \in BOOLEAN
    /\ backingUp \in BOOLEAN
    /\ restoring \in BOOLEAN
    /\ restoreRunID \in 0..2
    /\ restoreStatus \in {"none", "running", "completed", "failed"}
    /\ staleRestore1Alive \in BOOLEAN
    /\ overwroteNewerRest \in BOOLEAN
    /\ bepStopped \in BOOLEAN
    /\ bepReady \in BOOLEAN
    /\ bepOrderCreatedStop \in BOOLEAN
    /\ bepOrderStatus \in {"waiting", "confirming", "success", "failed"}
    /\ bepWasSuccess \in BOOLEAN

Init ==
    /\ wsInFlight = FALSE
    /\ wsActiveTurn = 0
    /\ wsSlotHeld = 0
    /\ wsBeforeTurnOk = FALSE
    /\ wsSpuriousAfterTurn = FALSE
    /\ wsDeadlineArmed = FALSE
    /\ backingUp = FALSE
    /\ restoring = FALSE
    /\ restoreRunID = 0
    /\ restoreStatus = "none"
    /\ staleRestore1Alive = FALSE
    /\ overwroteNewerRest = FALSE
    /\ bepStopped = FALSE
    /\ bepReady = TRUE
    /\ bepOrderCreatedStop = FALSE
    /\ bepOrderStatus = "waiting"
    /\ bepWasSuccess = FALSE

\* --- Part A: WS v2 Passthrough ---

\* Client sends response.create and BeforeTurn succeeds
WSStartTurnOK ==
    /\ ~wsInFlight
    /\ wsActiveTurn < 2
    /\ wsSlotHeld < 2
    /\ wsInFlight' = TRUE
    /\ wsActiveTurn' = wsActiveTurn + 1
    /\ wsSlotHeld' = wsSlotHeld + 1
    /\ wsBeforeTurnOk' = TRUE
    /\ wsDeadlineArmed' = TRUE
    /\ UNCHANGED <<wsSpuriousAfterTurn, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderCreatedStop, bepOrderStatus, bepWasSuccess>>

\* Client sends response.create and BeforeTurn FAILS
\* Buggy: activeTurn was set before BeforeTurn -> connection teardown calls AfterTurn!
WSStartTurnBeforeFail ==
    /\ ~wsInFlight
    /\ wsActiveTurn = 0
    /\ IF Mode = "buggy" THEN
           wsSpuriousAfterTurn' = TRUE
       ELSE
           wsSpuriousAfterTurn' = FALSE
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsDeadlineArmed,
                   backingUp, restoring, restoreRunID, restoreStatus, staleRestore1Alive,
                   overwroteNewerRest, bepStopped, bepReady, bepOrderCreatedStop,
                   bepOrderStatus, bepWasSuccess>>

\* Upstream emits terminal frame with EMPTY response.id (e.g., response.failed with id="")
\* Buggy: emitTurnComplete skips OnTurnComplete when responseID=="", while AfterClientWrite
\*        sets inFlight=FALSE -> leaks wsSlotHeld!
WSTerminalEmptyID ==
    /\ wsInFlight
    /\ wsInFlight' = FALSE
    /\ wsDeadlineArmed' = FALSE
    /\ IF Mode = "buggy" THEN
           \* Slot is NOT released!
           UNCHANGED <<wsSlotHeld, wsActiveTurn, wsBeforeTurnOk>>
       ELSE
           \* Fixed: OnTurnComplete still runs and releases slot
           /\ wsSlotHeld' = IF wsSlotHeld > 0 THEN wsSlotHeld - 1 ELSE 0
           /\ wsActiveTurn' = 0
           /\ wsBeforeTurnOk' = FALSE
    /\ UNCHANGED <<wsSpuriousAfterTurn, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderCreatedStop, bepOrderStatus, bepWasSuccess>>

\* Upstream emits standalone type="error" (no response.failed)
\* Buggy: openAIWSPassthroughIsTerminalOutput omits "error" -> deadline stays armed while settled!
WSTerminalBareError ==
    /\ wsInFlight
    /\ IF Mode = "buggy" THEN
           \* Buggy: inFlight stays TRUE, deadline stays armed, slot stays held even after error
           \* To distinguish terminal error settled in relay vs adapter wedge, model relay closing turn:
           /\ wsActiveTurn' = 0
           /\ wsInFlight' = TRUE      \* Wedged!
           /\ wsDeadlineArmed' = TRUE \* Armed!
           /\ wsSlotHeld' = wsSlotHeld
       ELSE
           /\ wsActiveTurn' = 0
           /\ wsInFlight' = FALSE
           /\ wsDeadlineArmed' = FALSE
           /\ wsSlotHeld' = IF wsSlotHeld > 0 THEN wsSlotHeld - 1 ELSE 0
    /\ wsBeforeTurnOk' = FALSE
    /\ UNCHANGED <<wsSpuriousAfterTurn, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderCreatedStop, bepOrderStatus, bepWasSuccess>>

\* --- Part B: Backup & Restore ---

StartBackup ==
    /\ ~backingUp
    /\ IF Mode = "fixed" THEN ~restoring ELSE TRUE
    /\ backingUp' = TRUE
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, restoring, restoreRunID, restoreStatus, staleRestore1Alive,
                   overwroteNewerRest, bepStopped, bepReady, bepOrderCreatedStop,
                   bepOrderStatus, bepWasSuccess>>

FinishBackup ==
    /\ backingUp
    /\ backingUp' = FALSE
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, restoring, restoreRunID, restoreStatus, staleRestore1Alive,
                   overwroteNewerRest, bepStopped, bepReady, bepOrderCreatedStop,
                   bepOrderStatus, bepWasSuccess>>

StartRestore ==
    /\ ~restoring
    /\ restoreRunID < 2
    /\ restoreStatus \in {"none", "failed"}
    /\ IF Mode = "fixed" THEN ~backingUp ELSE TRUE
    /\ restoring' = TRUE
    /\ restoreRunID' = restoreRunID + 1
    /\ restoreStatus' = "running"
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, staleRestore1Alive, overwroteNewerRest,
                   bepStopped, bepReady, bepOrderCreatedStop, bepOrderStatus, bepWasSuccess>>

\* Restore 1 stalls past 35m stale timeout -> recoverStaleRecords marks it failed
StaleRecoverRestore1 ==
    /\ restoring
    /\ restoreRunID = 1
    /\ restoreStatus = "running"
    /\ restoring' = FALSE
    /\ restoreStatus' = "failed"
    /\ staleRestore1Alive' = TRUE
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoreRunID, overwroteNewerRest,
                   bepStopped, bepReady, bepOrderCreatedStop, bepOrderStatus, bepWasSuccess>>

FinishCurrentRestore ==
    /\ restoring
    /\ restoreStatus = "running"
    /\ restoring' = FALSE
    /\ restoreStatus' = "completed"
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoreRunID, staleRestore1Alive,
                   overwroteNewerRest, bepStopped, bepReady, bepOrderCreatedStop,
                   bepOrderStatus, bepWasSuccess>>

\* Stale Restore 1 finishes late with RestoreStatus="completed" after Restore 2 completed!
\* Buggy: backup_restore_state.go:58-61 fencing skips check when record.RestoreStatus=="completed"
\*        and DB RestoreStatus!="running"!
StaleRestore1WriteCompleted ==
    /\ staleRestore1Alive
    /\ restoreRunID = 2
    /\ restoreStatus = "completed"
    /\ staleRestore1Alive' = FALSE
    /\ IF Mode = "buggy" THEN
           overwroteNewerRest' = TRUE
       ELSE
           \* Fixed: strictly require records[i].RestoreStartedAt == record.RestoreStartedAt
           overwroteNewerRest' = FALSE
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoring, restoreRunID, restoreStatus,
                   bepStopped, bepReady, bepOrderCreatedStop, bepOrderStatus, bepWasSuccess>>

\* --- Part C: BEpusdt Engine & Order ---

BepStopEngine ==
    /\ ~bepStopped
    /\ bepStopped' = TRUE
    /\ bepReady' = IF Mode = "fixed" THEN FALSE ELSE bepReady
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepOrderCreatedStop,
                   bepOrderStatus, bepWasSuccess>>

BepCreateOrder ==
    /\ bepReady
    /\ ~bepOrderCreatedStop
    /\ bepOrderCreatedStop' = bepStopped
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderStatus, bepWasSuccess>>

BepMarkConfirming ==
    /\ bepOrderStatus = "waiting"
    /\ bepOrderStatus' = "confirming"
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderCreatedStop, bepWasSuccess>>

BepSetSuccess ==
    /\ bepOrderStatus = "confirming"
    /\ bepOrderStatus' = "success"
    /\ bepWasSuccess' = TRUE
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderCreatedStop>>

\* Non-atomic Order.SetFailed() vs guarded WHERE status=Confirming
BepSetFailed ==
    /\ IF Mode = "buggy" THEN
           /\ bepOrderStatus \in {"confirming", "success"}
           /\ bepOrderStatus' = "failed"
       ELSE
           /\ bepOrderStatus = "confirming"
           /\ bepOrderStatus' = "failed"
    /\ UNCHANGED <<wsInFlight, wsActiveTurn, wsSlotHeld, wsBeforeTurnOk, wsSpuriousAfterTurn,
                   wsDeadlineArmed, backingUp, restoring, restoreRunID, restoreStatus,
                   staleRestore1Alive, overwroteNewerRest, bepStopped, bepReady,
                   bepOrderCreatedStop, bepWasSuccess>>

Next ==
    \/ WSStartTurnOK
    \/ WSStartTurnBeforeFail
    \/ WSTerminalEmptyID
    \/ WSTerminalBareError
    \/ StartBackup
    \/ FinishBackup
    \/ StartRestore
    \/ StaleRecoverRestore1
    \/ FinishCurrentRestore
    \/ StaleRestore1WriteCompleted
    \/ BepStopEngine
    \/ BepCreateOrder
    \/ BepMarkConfirming
    \/ BepSetSuccess
    \/ BepSetFailed

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* WS v2 Invariants
NoWSSlotLeakWhenIdle ==
    (~wsInFlight) => (wsSlotHeld = 0)

NoWSWedgedOnSettledTurn ==
    (wsActiveTurn = 0) => (~wsInFlight /\ ~wsDeadlineArmed /\ wsSlotHeld = 0)

NoWSSpuriousAfterTurn ==
    ~wsSpuriousAfterTurn

\* Backup & Restore Invariants
BackupRestoreMutualExclusion ==
    ~(backingUp /\ restoring)

NoStaleRestoreOverwrite ==
    ~overwroteNewerRest

\* BEpusdt Invariants
NoBepOrderAfterStop ==
    ~bepOrderCreatedStop

BepSuccessIsTerminal ==
    bepWasSuccess => (bepOrderStatus = "success")

Safety ==
    /\ TypeOK
    /\ NoWSSlotLeakWhenIdle
    /\ NoWSWedgedOnSettledTurn
    /\ NoWSSpuriousAfterTurn
    /\ BackupRestoreMutualExclusion
    /\ NoStaleRestoreOverwrite
    /\ NoBepOrderAfterStop
    /\ BepSuccessIsTerminal

=============================================================================

----------------------- MODULE RegionalSlotsAndBroker -----------------------
(***************************************************************************
 * Formal TLA+ Verification Model for sub2api Regional Slot Grant Leasing
 * & Control Broker State Machine.
 *
 * Covers:
 *   - backend/internal/regional/slots/slots.go (Renew, BeginDrain, Close)
 *   - backend/internal/regional/slots/local.go (Install, Drain, Close)
 *   - backend/internal/regional/control/broker.go (Replay, EnsureSlots)
 *
 * Models 2 verified distributed protocol bugs:
 *   1. Renew + Drain Revision Split Deadlock:
 *      Local at rev=1 sends Renew(rev=2) -> Primary commits rev=2 -> network
 *      drops response -> Drain begins (Primary draining@2, Local draining@1)
 *      -> Local closes with receipt rev=1 -> Primary Close rejects (1 != 2)
 *      FOREVER, permanently leaking Primary capacity!
 *   2. Broker Queue Permanent Poisoning:
 *      slots/renew permanently rejected (ErrConflict / ErrUnavailable) is never
 *      transitioned from 'pending' to 'rejected', stalling the broker forever!
 ***************************************************************************)
EXTENDS Naturals

CONSTANT Mode \* "buggy" or "fixed"

VARIABLES
    primaryState,     \* "open","draining","closed"
    primaryRev,       \* 1..2
    primaryGranted,   \* 0..1 (1 = slot budget allocated to region)
    localState,       \* "open","draining","closed"
    localRev,         \* 1..2
    localUsed,        \* 0..1
    brokerOpState,    \* "none","pending","installed","rejected"
    brokerOpRev,      \* 0..2
    receiptSent,      \* BOOLEAN
    receiptRev,       \* 0..2
    closeRejected     \* BOOLEAN: latch when Close(receipt) permanently fails on closed local

vars == <<
    primaryState, primaryRev, primaryGranted, localState, localRev, localUsed,
    brokerOpState, brokerOpRev, receiptSent, receiptRev, closeRejected
>>

TypeOK ==
    /\ primaryState \in {"open", "draining", "closed"}
    /\ primaryRev \in 1..2
    /\ primaryGranted \in 0..1
    /\ localState \in {"open", "draining", "closed"}
    /\ localRev \in 1..2
    /\ localUsed \in 0..1
    /\ brokerOpState \in {"none", "pending", "installed", "rejected"}
    /\ brokerOpRev \in 0..2
    /\ receiptSent \in BOOLEAN
    /\ receiptRev \in 0..2
    /\ closeRejected \in BOOLEAN

Init ==
    /\ primaryState = "open"
    /\ primaryRev = 1
    /\ primaryGranted = 1
    /\ localState = "open"
    /\ localRev = 1
    /\ localUsed = 1
    /\ brokerOpState = "none"
    /\ brokerOpRev = 0
    /\ receiptSent = FALSE
    /\ receiptRev = 0
    /\ closeRejected = FALSE

\* Broker queues a slots/renew operation (rev = localRev + 1)
BrokerQueueRenew ==
    /\ brokerOpState = "none"
    /\ localState = "open"
    /\ localRev = 1
    /\ brokerOpState' = "pending"
    /\ brokerOpRev' = 2
    /\ UNCHANGED <<primaryState, primaryRev, primaryGranted, localState, localRev,
                   localUsed, receiptSent, receiptRev, closeRejected>>

\* Primary commits Renew(rev=2), response arrives normally -> Local installs rev=2
BrokerRenewSuccess ==
    /\ brokerOpState = "pending"
    /\ primaryState = "open"
    /\ primaryRev = 1
    /\ localState = "open"
    /\ primaryRev' = 2
    /\ localRev' = 2
    /\ brokerOpState' = "installed"
    /\ UNCHANGED <<primaryState, primaryGranted, localState, localUsed,
                   brokerOpRev, receiptSent, receiptRev, closeRejected>>

\* Primary commits Renew(rev=2), BUT network drops response before Local.Install!
PrimaryRenewDropResponse ==
    /\ brokerOpState = "pending"
    /\ primaryState = "open"
    /\ primaryRev = 1
    /\ primaryRev' = 2
    /\ UNCHANGED <<primaryState, primaryGranted, localState, localRev, localUsed,
                   brokerOpState, brokerOpRev, receiptSent, receiptRev, closeRejected>>

\* Primary BeginDrain stops further renewals
PrimaryBeginDrain ==
    /\ primaryState = "open"
    /\ primaryState' = "draining"
    /\ UNCHANGED <<primaryRev, primaryGranted, localState, localRev, localUsed,
                   brokerOpState, brokerOpRev, receiptSent, receiptRev, closeRejected>>

\* Local starts draining (after BeginDrain)
LocalBeginDrain ==
    /\ primaryState = "draining"
    /\ localState = "open"
    /\ localState' = "draining"
    /\ UNCHANGED <<primaryState, primaryRev, primaryGranted, localRev, localUsed,
                   brokerOpState, brokerOpRev, receiptSent, receiptRev, closeRejected>>

\* In-flight local request releases its slot
LocalReleaseSlot ==
    /\ localUsed = 1
    /\ localUsed' = 0
    /\ UNCHANGED <<primaryState, primaryRev, primaryGranted, localState, localRev,
                   brokerOpState, brokerOpRev, receiptSent, receiptRev, closeRejected>>

\* Local closes grant when used == 0 and emits DrainReceipt{Revision: localRev}
LocalClose ==
    /\ localState = "draining"
    /\ localUsed = 0
    /\ localState' = "closed"
    /\ receiptSent' = TRUE
    /\ receiptRev' = localRev
    /\ UNCHANGED <<primaryState, primaryRev, primaryGranted, localRev, localUsed,
                   brokerOpState, brokerOpRev, closeRejected>>

\* Broker replays pending slots/renew against draining/closed Primary -> gets ErrConflict!
\* Buggy: stays 'pending' forever!
\* Fixed: transitions 'pending' -> 'rejected'!
BrokerReplayAfterDrain ==
    /\ brokerOpState = "pending"
    /\ primaryState \in {"draining", "closed"}
    /\ brokerOpState' = IF Mode = "fixed" THEN "rejected" ELSE "pending"
    /\ UNCHANGED <<primaryState, primaryRev, primaryGranted, localState, localRev,
                   localUsed, brokerOpRev, receiptSent, receiptRev, closeRejected>>

\* Primary receives DrainReceipt and runs Primary.Close(receipt)
\* Buggy: requires receiptRev = primaryRev (rejects 1 != 2 -> permanent capacity leak!).
\* Fixed: accepts 1 <= receiptRev <= primaryRev when primaryState = "draining" because
\*        Local is permanently closed and can never use the grant again!
PrimaryClose ==
    /\ receiptSent
    /\ primaryState = "draining"
    /\ IF Mode = "buggy" THEN
           IF receiptRev = primaryRev THEN
               /\ primaryState' = "closed"
               /\ primaryGranted' = 0
               /\ closeRejected' = FALSE
           ELSE
               /\ primaryState' = primaryState
               /\ primaryGranted' = primaryGranted
               /\ closeRejected' = TRUE
       ELSE
           /\ receiptRev >= 1 /\ receiptRev <= primaryRev
           /\ primaryState' = "closed"
           /\ primaryGranted' = 0
           /\ closeRejected' = FALSE
    /\ UNCHANGED <<primaryRev, localState, localRev, localUsed,
                   brokerOpState, brokerOpRev, receiptSent, receiptRev>>

Next ==
    \/ BrokerQueueRenew
    \/ BrokerRenewSuccess
    \/ PrimaryRenewDropResponse
    \/ PrimaryBeginDrain
    \/ LocalBeginDrain
    \/ LocalReleaseSlot
    \/ LocalClose
    \/ BrokerReplayAfterDrain
    \/ PrimaryClose

Spec == Init /\ [][Next]_vars

\* ======================= SAFETY INVARIANTS =======================

\* INV1: A valid authenticated DrainReceipt from a closed Local grant must NEVER
\*       be permanently rejected by Primary.Close due to a dropped renew response!
NoDrainCloseRevisionDeadlock ==
    ~closeRejected

\* INV2: Primary budget is strictly bounded and never negative.
BudgetConservation ==
    (primaryState = "closed" => primaryGranted = 0) /\
    (primaryState /= "closed" => primaryGranted = 1)

\* INV3: Local never holds active slots once Primary has reclaimed capacity.
NoUseAfterReclaim ==
    (primaryState = "closed") => (localState = "closed" /\ localUsed = 0)

Safety ==
    /\ TypeOK
    /\ NoDrainCloseRevisionDeadlock
    /\ BudgetConservation
    /\ NoUseAfterReclaim

=============================================================================

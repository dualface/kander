import KanderFormal.Proofs.StartOrder
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.WorkerGuards

/-!
Joint transition model and safety invariant for `StartOrder` × `ServerClaim` ×
`WorkerGuards` × detached child `LaunchReceipt` × server sweeps × worker
restarts (`internal/server/start_orders.go`, `internal/server/execution.go`,
`internal/worker/host.go`, `internal/launch/remote_start.go`,
`internal/launch/remote_launch_receipt.go`).

Key production boundaries faithfully separated:
- `childConfirmOnServer` commits `StartOrder.confirm` (`started`) on the server
  while the local launch receipt is still `.launching`; `childSaveCompleteReceipt`
  writes `.complete` as a separate step, exposing the real crash cut
  (`ord.st = 3 ∧ receipt = .launching`).
- `sweepExpire` requires `orderExpired = true` (server clock past deadline);
  `sweepHostLost` requires `hostOnline = false` (missed heartbeat window).
- `workerSettleTransientFail` -> `workerBackoffElapsed` -> `workerRequeueReport`
  (via `WorkerGuards.hostQueueOrder = queueReport`) -> `workerSettleReportFail`
  models the exact `host.go` backoff and heartbeat requeue loop.
-/
namespace KanderFormal.Proofs.StartOrderWorkerProgress

open KanderFormal KanderFormal.Proofs.Scalar

abbrev SO := KanderFormal.Machines.StartOrder.startOrderMachine
abbrev SC := KanderFormal.Machines.ServerClaim.serverClaimMachine
abbrev WG := KanderFormal.Machines.WorkerGuards.workerGuardsMachine

/-- Finite path of a transition relation. -/
inductive Path {α : Type} (R : α → α → Prop) : α → α → Prop where
  | nil (a : α) : Path R a a
  | cons {a b c : α} : R a b → Path R b c → Path R a c

theorem Path.trans {α : Type} {R : α → α → Prop} {a b c : α}
    (p1 : Path R a b) (p2 : Path R b c) : Path R a c := by
  induction p1 with
  | nil _ => exact p2
  | cons h _ ih => exact .cons h (ih p2)

/-- Explicit external TCB assumptions required for convergence liveness. -/
structure ExternalTCB (pm : Params) (claimGen : Nat) where
  leanKernelAndStdAxioms : Prop
  exclusiveReceiptFileLock : Prop
  atomicReceiptAndBoardTransactions : Prop
  monotonicServerClockAndSweepLiveness : Prop
  workerAndChildSchedulingLiveness : Prop
  genHeadroom : claimGen + 1 ≤ pm "maxGen"

/-- Disk-backed launch receipt phase (`launch-actions/<sha256>.json`). -/
inductive ReceiptPhase where
  | absent
  | prepared
  | claimPending
  | launching
  | complete
  | failed
  | unresolved
  deriving DecidableEq, Repr

/-- Joint state coupling one `StartOrder`, the task's `ServerClaim`, disk-backed
`LaunchReceipt`, host online/expiry facts, in-memory `hostAgent` tracking
(including `outcomes` backoff/requeue state), detached child process state, and
physical start/confirmation counters. -/
structure JointState where
  ord : StartOrder.Ord
  claim : ServerClaim.Cl
  receipt : ReceiptPhase
  receiptGen : Nat
  hostOnline : Bool
  orderExpired : Bool
  workerKnown : Bool
  workerQueued : Bool
  workerPendingOutcome : Bool
  workerOutcomeQueued : Bool
  workerOutcomeDue : Bool
  childRunning : Bool
  agentStartedCount : Nat
  confirmedCount : Nat

def initJoint : JointState where
  ord := ⟨0, 0⟩
  claim := ⟨false, 0, 0, false⟩
  receipt := .absent
  receiptGen := 0
  hostOnline := true
  orderExpired := false
  workerKnown := false
  workerQueued := false
  workerPendingOutcome := false
  workerOutcomeQueued := false
  workerOutcomeDue := false
  childRunning := false
  agentStartedCount := 0
  confirmedCount := 0

def wgZero : WorkerGuards.Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

/-- Atomic cross-component transition relation stepping `StartOrder`,
`ServerClaim`, and `WorkerGuards` directly via `KanderFormal.step`. -/
inductive JointStep (pm : Params) : JointState → JointState → Prop where
  | createOrder {s : JointState} {ord' : StartOrder.Ord}
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"create", []⟩ = some (StartOrder.enc ord'))
      (hClean : s.receipt = .absent ∧ s.receiptGen = 0 ∧ s.agentStartedCount = 0 ∧
        s.confirmedCount = 0 ∧ s.orderExpired = false ∧ s.workerKnown = false ∧
        s.workerQueued = false ∧ s.workerPendingOutcome = false ∧
        s.workerOutcomeQueued = false ∧ s.workerOutcomeDue = false ∧ s.childRunning = false) :
      JointStep pm s { s with ord := ord' }
  | clockAdvanceExpire {s : JointState}
      (hPend : s.ord.st = 1) :
      JointStep pm s { s with orderExpired := true }
  | hostHeartbeatLost {s : JointState} :
      JointStep pm s { s with hostOnline := false }
  | hostHeartbeatResume {s : JointState} :
      JointStep pm s { s with hostOnline := true }
  | workerAcceptAndQueue {s : JointState} {ord' : StartOrder.Ord} {wg1 wg2 : WorkerGuards.Wg}
      (hTake : step WG pm (WorkerGuards.enc wgZero) ⟨"hostTakeOrder", [boolV true, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hTakeAct : wg1.takeAction = 1)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"accept", [boolV true]⟩ = some (StartOrder.enc ord'))
      (hQueue : step WG pm (WorkerGuards.enc wg1) ⟨"hostQueueOrder",
        [boolV true, boolV false, boolV s.workerPendingOutcome, boolV s.workerOutcomeQueued, boolV s.workerOutcomeDue]⟩ =
        some (WorkerGuards.enc wg2))
      (hQueueAct : wg2.queueAction = 1)
      (hNotKnown : s.workerKnown = false) :
      JointStep pm s { s with ord := ord', hostOnline := true, workerKnown := true, workerQueued := true }
  | workerQueueAccepted {s : JointState} {wg1 wg2 : WorkerGuards.Wg}
      (hAcc : s.ord.st = 2)
      (hTake : step WG pm (WorkerGuards.enc wgZero) ⟨"hostTakeOrder", [boolV true, enumV 1]⟩ = some (WorkerGuards.enc wg1))
      (hTakeAct : wg1.takeAction = 2)
      (hQueue : step WG pm (WorkerGuards.enc wg1) ⟨"hostQueueOrder",
        [boolV true, boolV false, boolV s.workerPendingOutcome, boolV s.workerOutcomeQueued, boolV s.workerOutcomeDue]⟩ =
        some (WorkerGuards.enc wg2))
      (hQueueAct : wg2.queueAction = 1)
      (hNotKnown : s.workerKnown = false) :
      JointStep pm s { s with hostOnline := true, workerKnown := true, workerQueued := true }
  | workerRunPrecheckAbort {s : JointState} {wg1 : WorkerGuards.Wg}
      (hQueued : s.workerQueued = true)
      (hNotAcc : s.ord.st ≠ 2)
      (hPre : step WG pm (WorkerGuards.enc wgZero) ⟨"hostRunPrecheck", [boolV true, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hAbort : wg1.runAction = 1) :
      JointStep pm s { s with workerQueued := false }
  | workerSpawnChild {s : JointState} {wg1 : WorkerGuards.Wg} (readOk : Bool)
      (hQueued : s.workerQueued = true)
      (hNoChild : s.childRunning = false)
      (hPre : step WG pm (WorkerGuards.enc wgZero) ⟨"hostRunPrecheck", [boolV readOk, boolV (decide (s.ord.st = 2))]⟩ = some (WorkerGuards.enc wg1))
      (hProc : wg1.runAction = 0) :
      JointStep pm s { s with
        workerQueued := false,
        childRunning := true,
        receipt := match s.receipt with
          | .absent => .prepared
          | .failed => if s.ord.bgen = 0 then .prepared else .failed
          | r => r }
  | childPreClaimFail {s : JointState}
      (hRun : s.childRunning = true)
      (hKnown : s.workerKnown = true)
      (hRec : s.receipt = .prepared ∨ s.receipt = .failed) :
      JointStep pm s { s with
        childRunning := false,
        workerPendingOutcome := true,
        workerOutcomeQueued := true,
        workerOutcomeDue := false }
  | childFreezeAndClaimBind {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .prepared)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"claim", [boolV true, boolV true, natV cl'.gen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with
        claim := cl', ord := ord', receipt := .claimPending, receiptGen := cl'.gen }
  | childLaunchAgent {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .claimPending)
      (hOrdAcc : s.ord.st = 2)
      (hBound : s.ord.bgen = s.receiptGen ∧ s.receiptGen ≠ 0) :
      JointStep pm s { s with receipt := .launching, agentStartedCount := s.agentStartedCount + 1 }
  | childConfirmOnServer {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .launching)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"write", [natV s.receiptGen, natV s.receiptGen, boolV false]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"confirm", [natV s.receiptGen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with
        claim := cl', ord := ord', confirmedCount := s.confirmedCount + 1 }
  | childSaveCompleteReceipt {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .launching)
      (hStarted : s.ord.st = 3) :
      JointStep pm s { s with receipt := .complete, childRunning := false }
  | childCompleteSaveFail {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .launching)
      (hStarted : s.ord.st = 3) :
      JointStep pm s { s with
        childRunning := false,
        workerPendingOutcome := s.workerKnown,
        workerOutcomeQueued := s.workerKnown,
        workerOutcomeDue := false }
  | childRollbackBound {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .claimPending)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"rollback", [natV s.receiptGen, natV s.receiptGen]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"rollback", [natV s.receiptGen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with claim := cl', ord := ord', receipt := .failed, childRunning := false }
  | childRecoverCompleteReplay {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .complete) :
      JointStep pm s { s with
        childRunning := false,
        workerPendingOutcome := s.workerKnown,
        workerOutcomeQueued := s.workerKnown,
        workerOutcomeDue := false }
  | childRecoverUnresolved {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .launching ∨ s.receipt = .unresolved) :
      JointStep pm s { s with
        receipt := .unresolved,
        childRunning := false,
        workerPendingOutcome := s.workerKnown,
        workerOutcomeQueued := s.workerKnown,
        workerOutcomeDue := false }
  | childCrash {s : JointState} (observedExit : Bool)
      (hRun : s.childRunning = true)
      (hObs : observedExit = true → s.workerKnown = true) :
      JointStep pm s { s with
        childRunning := false,
        workerPendingOutcome := s.workerPendingOutcome || observedExit,
        workerOutcomeQueued := s.workerOutcomeQueued || observedExit,
        workerOutcomeDue := if observedExit then false else s.workerOutcomeDue }
  | workerSettleTransientFail {s : JointState} {wg1 : WorkerGuards.Wg}
      (hOut : s.workerPendingOutcome = true)
      (hOutQ : s.workerOutcomeQueued = true)
      (hRetry :
        (step WG pm (WorkerGuards.enc wgZero)
            ⟨"hostSettleInspect", [boolV false, boolV false, boolV false, boolV false]⟩ =
            some (WorkerGuards.enc wg1) ∧ wg1.settleRead = 2) ∨
        (∃ wg2 : WorkerGuards.Wg,
          step WG pm (WorkerGuards.enc wgZero)
            ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
            some (WorkerGuards.enc wg1) ∧ wg1.settleRead = 1 ∧
          step WG pm (WorkerGuards.enc wg1)
            ⟨"hostSettleFailResult", [boolV false, boolV false]⟩ =
            some (WorkerGuards.enc wg2) ∧ wg2.settlePost = 2)) :
      JointStep pm s { s with workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerBackoffElapsed {s : JointState}
      (hOut : s.workerPendingOutcome = true)
      (hNotQ : s.workerOutcomeQueued = false) :
      JointStep pm s { s with workerOutcomeDue := true }
  | workerRequeueReport {s : JointState} {wg1 : WorkerGuards.Wg}
      (hAcc : s.ord.st = 2)
      (hKnown : s.workerKnown = true)
      (hOut : s.workerPendingOutcome = true)
      (hNotQ : s.workerOutcomeQueued = false)
      (hDue : s.workerOutcomeDue = true)
      (hQueue : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostQueueOrder", [boolV true, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (WorkerGuards.enc wg1))
      (hAct : wg1.queueAction = 2) :
      JointStep pm s { s with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  | workerSettleReportFail {s : JointState} {ord' : StartOrder.Ord} {wg1 wg2 : WorkerGuards.Wg}
      (hOut : s.workerPendingOutcome = true)
      (hOutQ : s.workerOutcomeQueued = true)
      (hInsp : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc wg1))
      (hReport : wg1.settleRead = 1)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"fail", [boolV true]⟩ = some (StartOrder.enc ord'))
      (hPost : step WG pm (WorkerGuards.enc wg1) ⟨"hostSettleFailResult", [boolV true, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hDrop : wg2.settlePost = 0) :
      JointStep pm s { s with
        ord := ord', workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerSettleDrop {s : JointState} {wg1 : WorkerGuards.Wg}
      (hOut : s.workerPendingOutcome = true)
      (hOutQ : s.workerOutcomeQueued = true)
      (hInsp : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc wg1))
      (hDrop : wg1.settleRead = 0) :
      JointStep pm s { s with
        workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerForgetFinished {s : JointState}
      (hTerm : s.ord.st = 3 ∨ s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
      JointStep pm s { s with
        workerKnown := false, workerPendingOutcome := false,
        workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerRestart {s : JointState} :
      JointStep pm s { s with
        workerKnown := false, workerQueued := false,
        workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  | sweepExpire {s : JointState} {ord' : StartOrder.Ord}
      (hExp : s.orderExpired = true)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"expire", [boolV true]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with ord := ord' }
  | sweepHostLost {s : JointState} {ord' : StartOrder.Ord}
      (hOff : s.hostOnline = false)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"hostLost", [boolV true]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with ord := ord' }
  | cancelOrder {s : JointState} {ord' : StartOrder.Ord}
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"cancel", []⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with ord := ord' }
  | preemptByOtherClaim {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"preempt", []⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with claim := cl', ord := ord' }
  | leaseExpire {s : JointState} {cl' : ServerClaim.Cl}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"expire", []⟩ = some (ServerClaim.enc cl')) :
      JointStep pm s { s with claim := cl' }
  | supersedeByRelease {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"release", [natV s.claim.gen, natV s.claim.gen]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm s { s with claim := cl', ord := ord' }
  | supersedeByLeave {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"leave", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm s { s with claim := cl', ord := ord' }
  | supersedeByTakeover {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"takeover", [natV s.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm s { s with claim := cl', ord := ord' }
  | supersedeByAudit {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"audit", [natV s.claim.gen, boolV true]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm s { s with claim := cl', ord := ord' }

/-- Joint safety invariant linking `StartOrder`, `ServerClaim`, `LaunchReceipt`,
worker outcome tracking, and physical launch/confirmation counters. -/
structure JointInv (pm : Params) (s : JointState) : Prop where
  ordReach : Reachable SO pm (StartOrder.enc s.ord)
  claimReach : Reachable SC pm (ServerClaim.enc s.claim)
  bgenLeClaimGen : s.ord.bgen ≤ s.claim.gen
  receiptGenMatch : s.receiptGen = s.ord.bgen
  pendingOutcomeKnown : s.workerPendingOutcome = true → s.workerKnown = true
  unboundReceipt : s.ord.bgen = 0 →
    (s.receipt = .absent ∨ s.receipt = .prepared ∨ s.receipt = .failed) ∧
    s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  boundReceiptNotPrep : s.ord.bgen ≠ 0 →
    s.receipt ≠ .absent ∧ s.receipt ≠ .prepared
  claimPendingFacts : s.receipt = .claimPending →
    s.ord.bgen ≠ 0 ∧ s.ord.st ≠ 3 ∧ s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  launchingFacts : s.receipt = .launching →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧
    ((s.ord.st = 3 ∧ s.confirmedCount = 1) ∨ (s.ord.st ≠ 3 ∧ s.confirmedCount = 0))
  unresolvedFacts : s.receipt = .unresolved →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧
    ((s.ord.st = 3 ∧ s.confirmedCount = 1) ∨ (s.ord.st ≠ 3 ∧ s.confirmedCount = 0))
  completeFacts : s.receipt = .complete →
    s.ord.st = 3 ∧ s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 1
  failedReceiptFacts : s.receipt = .failed →
    s.ord.st ≠ 3 ∧ s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  startedIffConfirmed : s.ord.st = 3 ↔ s.confirmedCount = 1
  acceptedBoundActive : s.ord.st = 2 → s.ord.bgen ≠ 0 →
    s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen ∧ s.claim.held = true
  nonStartedNoDangling : (s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) →
    ¬(s.ord.bgen ≠ 0 ∧ s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen)

theorem init_joint_inv (pm : Params) : JointInv pm initJoint where
  ordReach := .init
  claimReach := .init
  bgenLeClaimGen := Nat.zero_le 0
  receiptGenMatch := rfl
  pendingOutcomeKnown := by simp [initJoint]
  unboundReceipt := fun _ => ⟨.inl rfl, rfl, rfl⟩
  boundReceiptNotPrep := by simp [initJoint]
  claimPendingFacts := by simp [initJoint]
  launchingFacts := by simp [initJoint]
  unresolvedFacts := by simp [initJoint]
  completeFacts := by simp [initJoint]
  failedReceiptFacts := by simp [initJoint]
  startedIffConfirmed := by simp [initJoint]
  acceptedBoundActive := by simp [initJoint]
  nonStartedNoDangling := by simp [initJoint]

private theorem ite_some {c : Prop} [Decidable c] {α : Type} {a b : α}
    (h : (if c then some a else none) = some b) : c ∧ a = b := by
  split at h
  · exact ⟨‹_›, Option.some.inj h⟩
  · cases h

private theorem ord_conforms_props {pm : Params} {ord : StartOrder.Ord}
    (hr : Reachable SO pm (StartOrder.enc ord)) :
    ord.st < 7 ∧ ord.bgen ≤ pm "maxGen" ∧ StartOrder.Props ord := by
  obtain ⟨hc, hp⟩ := StartOrder.reachable_inv hr
  obtain ⟨y, hy, hst, hbg⟩ := StartOrder.shape hc
  have := StartOrder.enc_inj hy; subst this
  exact ⟨hst, hbg, hp ord rfl⟩

private theorem inv_meta_only {pm : Params} {s : JointState}
    (hi : JointInv pm s) (ho oe wk wq wpo woq wod cr : Bool)
    (hPK : wpo = true → wk = true) :
    JointInv pm { s with
      hostOnline := ho, orderExpired := oe,
      workerKnown := wk, workerQueued := wq,
      workerPendingOutcome := wpo, workerOutcomeQueued := woq,
      workerOutcomeDue := wod, childRunning := cr } where
  ordReach := hi.ordReach
  claimReach := hi.claimReach
  bgenLeClaimGen := hi.bgenLeClaimGen
  receiptGenMatch := hi.receiptGenMatch
  pendingOutcomeKnown := hPK
  unboundReceipt := hi.unboundReceipt
  boundReceiptNotPrep := hi.boundReceiptNotPrep
  claimPendingFacts := hi.claimPendingFacts
  launchingFacts := hi.launchingFacts
  unresolvedFacts := hi.unresolvedFacts
  completeFacts := hi.completeFacts
  failedReceiptFacts := hi.failedReceiptFacts
  startedIffConfirmed := hi.startedIffConfirmed
  acceptedBoundActive := hi.acceptedBoundActive
  nonStartedNoDangling := hi.nonStartedNoDangling

/-- Shared preservation helper for all 4 unbound terminal transitions
(`fail`, `expire`, `hostLost`, `cancel`, `preempt`). -/
private theorem inv_on_unbound_terminal {pm : Params} {s : JointState}
    (hi : JointInv pm s) {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
    {wpo woq wod : Bool}
    (hClR : Reachable SC pm (ServerClaim.enc cl'))
    (hOrdR : Reachable SO pm (StartOrder.enc ord'))
    (hb0 : s.ord.bgen = 0)
    (hOrdB : ord'.bgen = 0)
    (hOrdNot2 : ord'.st ≠ 2)
    (hOrdNot3 : ord'.st ≠ 3)
    (hPK : wpo = true → s.workerKnown = true) :
    JointInv pm { s with
      claim := cl', ord := ord',
      workerPendingOutcome := wpo, workerOutcomeQueued := woq, workerOutcomeDue := wod } := by
  obtain ⟨-, -, hc0⟩ := hi.unboundReceipt hb0
  exact {
    ordReach := hOrdR
    claimReach := hClR
    bgenLeClaimGen := by rw [hOrdB]; exact Nat.zero_le _
    receiptGenMatch := by rw [hOrdB, ← hb0, hi.receiptGenMatch]
    pendingOutcomeKnown := hPK
    unboundReceipt := fun _ => hi.unboundReceipt hb0
    boundReceiptNotPrep := fun hne => by simp [hOrdB] at hne
    claimPendingFacts := fun h => absurd hb0 (hi.claimPendingFacts h).1
    launchingFacts := fun h => absurd hb0 (hi.launchingFacts h).1
    unresolvedFacts := fun h => absurd hb0 (hi.unresolvedFacts h).1
    completeFacts := fun h => absurd hb0 (hi.completeFacts h).2.1
    failedReceiptFacts := fun h => ⟨hOrdNot3, (hi.failedReceiptFacts h).2⟩
    startedIffConfirmed := by simp [hOrdNot3, hc0]
    acceptedBoundActive := fun h2 => absurd h2 hOrdNot2
    nonStartedNoDangling := fun _ ⟨hne, _, _⟩ => hne hOrdB
  }

/-- Shared preservation helper for all 4 claim-ending transitions that supersede
a matching bound order (`release`, `leave`, `takeover`, `audit`). -/
private theorem inv_on_supersede {pm : Params} {s : JointState}
    (hi : JointInv pm s) {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
    (hClR : Reachable SC pm (ServerClaim.enc cl'))
    (hGenGe : s.claim.gen ≤ cl'.gen)
    (hNoMatchDangling : ¬(s.ord.bgen ≠ 0 ∧ cl'.st = 2 ∧ cl'.gen = s.ord.bgen))
    (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
        step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
      else ord' = s.ord) :
    JointInv pm { s with claim := cl', ord := ord' } := by
  split at hOrd
  · rename_i hMatch
    have hOrd' := hOrd
    rw [StartOrder.step_supersede] at hOrd
    obtain ⟨_, hEq⟩ := ite_some hOrd
    obtain rfl := StartOrder.enc_inj hEq.symm
    have hNot3 : s.ord.st ≠ 3 := by omega
    have hc0' : s.confirmedCount ≠ 1 := fun hc1 => hNot3 (hi.startedIffConfirmed.mpr hc1)
    exact {
      ordReach := .step _ hi.ordReach hOrd'
      claimReach := hClR
      bgenLeClaimGen := by have := hi.bgenLeClaimGen; dsimp only; omega
      receiptGenMatch := hi.receiptGenMatch
      pendingOutcomeKnown := hi.pendingOutcomeKnown
      unboundReceipt := fun h0 => absurd h0 hMatch.2.2
      boundReceiptNotPrep := hi.boundReceiptNotPrep
      claimPendingFacts := fun h => by
        obtain ⟨h1, -, h3, h4⟩ := hi.claimPendingFacts h; exact ⟨h1, by simp, h3, h4⟩
      launchingFacts := fun h => by
        obtain ⟨h1, h2, h3⟩ := hi.launchingFacts h
        rcases h3 with ⟨hSt, _⟩ | ⟨-, h0⟩
        · exact absurd hSt hNot3
        · exact ⟨h1, h2, .inr ⟨by simp, h0⟩⟩
      unresolvedFacts := fun h => by
        obtain ⟨h1, h2, h3⟩ := hi.unresolvedFacts h
        rcases h3 with ⟨hSt, _⟩ | ⟨-, h0⟩
        · exact absurd hSt hNot3
        · exact ⟨h1, h2, .inr ⟨by simp, h0⟩⟩
      completeFacts := fun h => absurd (hi.completeFacts h).1 hNot3
      failedReceiptFacts := fun h => ⟨by simp, (hi.failedReceiptFacts h).2⟩
      startedIffConfirmed := by simp [hc0']
      acceptedBoundActive := by simp
      nonStartedNoDangling := fun _ hD => hNoMatchDangling hD
    }
  · rename_i hMatch
    subst hOrd
    exact {
      ordReach := hi.ordReach
      claimReach := hClR
      bgenLeClaimGen := by have := hi.bgenLeClaimGen; dsimp only; omega
      receiptGenMatch := hi.receiptGenMatch
      pendingOutcomeKnown := hi.pendingOutcomeKnown
      unboundReceipt := hi.unboundReceipt
      boundReceiptNotPrep := hi.boundReceiptNotPrep
      claimPendingFacts := hi.claimPendingFacts
      launchingFacts := hi.launchingFacts
      unresolvedFacts := hi.unresolvedFacts
      completeFacts := hi.completeFacts
      failedReceiptFacts := hi.failedReceiptFacts
      startedIffConfirmed := hi.startedIffConfirmed
      acceptedBoundActive := fun h2 hne => by
        obtain ⟨-, hg, -⟩ := hi.acceptedBoundActive h2 hne
        exact absurd ⟨h2, hg.symm, hne⟩ hMatch
      nonStartedNoDangling := fun _ hD => hNoMatchDangling hD
    }

theorem step_joint_inv {pm : Params} {s s' : JointState}
    (hi : JointInv pm s) (hs : JointStep pm s s') : JointInv pm s' := by
  obtain ⟨-, -, hOrdProps⟩ := ord_conforms_props hi.ordReach
  cases hs with
  | createOrder hOrd hClean =>
    obtain ⟨hR, hRG, hA, hCf, -, -, -, hWPO, -, -, -⟩ := hClean
    have hOrd' := hOrd
    rw [StartOrder.step_create] at hOrd
    obtain ⟨hSt0, hEq⟩ := ite_some hOrd
    obtain rfl := StartOrder.enc_inj hEq.symm
    have hb0 : s.ord.bgen = 0 := hOrdProps.noneUnbound hSt0
    exact {
      ordReach := .step _ hi.ordReach hOrd'
      claimReach := hi.claimReach
      bgenLeClaimGen := by simp [hb0]
      receiptGenMatch := by simp [hb0, hRG]
      pendingOutcomeKnown := by simp [hWPO]
      unboundReceipt := fun _ => ⟨.inl hR, hA, hCf⟩
      boundReceiptNotPrep := by simp [hb0]
      claimPendingFacts := by simp [hR]
      launchingFacts := by simp [hR]
      unresolvedFacts := by simp [hR]
      completeFacts := by simp [hR]
      failedReceiptFacts := by simp [hR]
      startedIffConfirmed := by simp [hCf]
      acceptedBoundActive := by simp
      nonStartedNoDangling := by simp
    }
  | clockAdvanceExpire _ | hostHeartbeatLost | hostHeartbeatResume
  | workerRunPrecheckAbort _ _ _ _ | workerSettleTransientFail _ _ _
  | workerBackoffElapsed _ _ =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ hi.pendingOutcomeKnown
  | workerQueueAccepted _ _ _ _ _ _ =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun _ => rfl)
  | workerAcceptAndQueue _ _ hOrd _ _ _ =>
    have hOrd' := hOrd
    rw [StartOrder.step_accept] at hOrd
    obtain ⟨hCond, hEq⟩ := ite_some hOrd
    obtain rfl := StartOrder.enc_inj hEq.symm
    have hb0 : s.ord.bgen = 0 := hOrdProps.pendingUnbound hCond.1
    obtain ⟨-, -, hcf⟩ := hi.unboundReceipt hb0
    exact {
      ordReach := .step _ hi.ordReach hOrd'
      claimReach := hi.claimReach
      bgenLeClaimGen := hi.bgenLeClaimGen
      receiptGenMatch := hi.receiptGenMatch
      pendingOutcomeKnown := fun _ => rfl
      unboundReceipt := hi.unboundReceipt
      boundReceiptNotPrep := hi.boundReceiptNotPrep
      claimPendingFacts := fun h => absurd hb0 (hi.claimPendingFacts h).1
      launchingFacts := fun h => absurd hb0 (hi.launchingFacts h).1
      unresolvedFacts := fun h => absurd hb0 (hi.unresolvedFacts h).1
      completeFacts := fun h => absurd hb0 (hi.completeFacts h).2.1
      failedReceiptFacts := fun h => ⟨by simp, (hi.failedReceiptFacts h).2⟩
      startedIffConfirmed := by simp [hcf]
      acceptedBoundActive := fun _ hne => absurd hb0 hne
      nonStartedNoDangling := by simp
    }
  | workerSpawnChild _ _ _ _ _ =>
    refine {
      ordReach := hi.ordReach, claimReach := hi.claimReach,
      bgenLeClaimGen := hi.bgenLeClaimGen, receiptGenMatch := hi.receiptGenMatch,
      pendingOutcomeKnown := hi.pendingOutcomeKnown,
      unboundReceipt := fun h0 => ?_, boundReceiptNotPrep := fun hne => ?_,
      claimPendingFacts := ?_, launchingFacts := ?_, unresolvedFacts := ?_,
      completeFacts := ?_, failedReceiptFacts := ?_,
      startedIffConfirmed := hi.startedIffConfirmed,
      acceptedBoundActive := hi.acceptedBoundActive,
      nonStartedNoDangling := hi.nonStartedNoDangling
    }
    · obtain ⟨hr, ha, hc⟩ := hi.unboundReceipt h0
      rcases hr with h1 | h2 | h3
      · simp [h1]; exact ⟨ha, hc⟩
      · simp [h2]; exact ⟨ha, hc⟩
      · simp [h3]; exact ⟨.inr (.inl h0), ha, hc⟩
    · obtain ⟨hn1, hn2⟩ := hi.boundReceiptNotPrep hne
      cases hsr : s.receipt <;> simp [hne, hsr] at hn1 hn2 ⊢
    · cases hsr : s.receipt <;> simp
      · exact hi.claimPendingFacts hsr
      · by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]
    · cases hsr : s.receipt <;> simp
      · exact hi.launchingFacts hsr
      · by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]
    · cases hsr : s.receipt <;> simp
      · by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]
      · exact hi.unresolvedFacts hsr
    · cases hsr : s.receipt <;> simp
      · exact hi.completeFacts hsr
      · by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]
    · cases hsr : s.receipt <;> simp
      by_cases hb0 : s.ord.bgen = 0
      · simp [hb0]
      · simp [hb0]; exact hi.failedReceiptFacts hsr
  | childPreClaimFail _ hKnown _ =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun _ => hKnown)
  | childFreezeAndClaimBind _ _ hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    rw [ServerClaim.step_claim pm s.claim true] at hCl
    obtain ⟨_, hClEq⟩ := ite_some hCl
    obtain rfl := ServerClaim.enc_inj hClEq.symm
    rw [StartOrder.step_claim pm s.ord true true (s.claim.gen + 1)] at hOrd
    obtain ⟨hOrdC, hOrdEq⟩ := ite_some hOrd
    obtain rfl := StartOrder.enc_inj hOrdEq.symm
    obtain ⟨-, ha0, hc0⟩ := hi.unboundReceipt hOrdC.2.2.1
    exact {
      ordReach := .step _ hi.ordReach hOrd'
      claimReach := .step _ hi.claimReach hCl'
      bgenLeClaimGen := Nat.le_refl _
      receiptGenMatch := rfl
      pendingOutcomeKnown := hi.pendingOutcomeKnown
      unboundReceipt := by simp
      boundReceiptNotPrep := by simp
      claimPendingFacts := fun _ => ⟨by simp, by simp, ha0, hc0⟩
      launchingFacts := by simp
      unresolvedFacts := by simp
      completeFacts := by simp
      failedReceiptFacts := by simp
      startedIffConfirmed := by simp [hc0]
      acceptedBoundActive := fun _ _ => ⟨rfl, rfl, rfl⟩
      nonStartedNoDangling := by simp
    }
  | childLaunchAgent _ hRec _ _ =>
    obtain ⟨hbgNe, hNotSt, ha0, hc0⟩ := hi.claimPendingFacts hRec
    exact {
      ordReach := hi.ordReach, claimReach := hi.claimReach,
      bgenLeClaimGen := hi.bgenLeClaimGen, receiptGenMatch := hi.receiptGenMatch,
      pendingOutcomeKnown := hi.pendingOutcomeKnown,
      unboundReceipt := fun h0 => absurd h0 hbgNe,
      boundReceiptNotPrep := by simp,
      claimPendingFacts := by simp,
      launchingFacts := fun _ => ⟨hbgNe, by simp [ha0], .inr ⟨hNotSt, hc0⟩⟩,
      unresolvedFacts := by simp, completeFacts := by simp, failedReceiptFacts := by simp,
      startedIffConfirmed := hi.startedIffConfirmed,
      acceptedBoundActive := hi.acceptedBoundActive,
      nonStartedNoDangling := hi.nonStartedNoDangling
    }
  | childConfirmOnServer _ hRec hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    obtain ⟨hbgNe, ha1, hConf⟩ := hi.launchingFacts hRec
    rw [StartOrder.step_confirm pm s.ord s.receiptGen] at hOrd
    obtain ⟨hOrdC, hOrdEq⟩ := ite_some hOrd
    obtain rfl := StartOrder.enc_inj hOrdEq.symm
    have hNotSt : s.ord.st ≠ 3 := by have := hOrdC.2.1; omega
    have hc0 : s.confirmedCount = 0 := by
      rcases hConf with ⟨h3, _⟩ | ⟨_, h0⟩
      · exact absurd h3 hNotSt
      · exact h0
    rw [ServerClaim.step_write pm s.claim s.receiptGen s.receiptGen false] at hCl
    obtain ⟨_, hClEq⟩ := ite_some hCl
    obtain rfl := ServerClaim.enc_inj hClEq.symm
    exact {
      ordReach := .step _ hi.ordReach hOrd'
      claimReach := .step _ hi.claimReach hCl'
      bgenLeClaimGen := hi.bgenLeClaimGen
      receiptGenMatch := hi.receiptGenMatch
      pendingOutcomeKnown := hi.pendingOutcomeKnown
      unboundReceipt := fun h0 => absurd h0 hbgNe
      boundReceiptNotPrep := by simp [hRec]
      claimPendingFacts := by simp [hRec]
      launchingFacts := fun _ => ⟨hbgNe, ha1, .inl ⟨rfl, by simp [hc0]⟩⟩
      unresolvedFacts := by simp [hRec]
      completeFacts := by simp [hRec]
      failedReceiptFacts := by simp [hRec]
      startedIffConfirmed := by simp [hc0]
      acceptedBoundActive := by simp
      nonStartedNoDangling := by simp
    }
  | childSaveCompleteReceipt _ hRec hStarted =>
    obtain ⟨hbgNe, ha1, -⟩ := hi.launchingFacts hRec
    have hc1 : s.confirmedCount = 1 := hi.startedIffConfirmed.mp hStarted
    exact {
      ordReach := hi.ordReach, claimReach := hi.claimReach,
      bgenLeClaimGen := hi.bgenLeClaimGen, receiptGenMatch := hi.receiptGenMatch,
      pendingOutcomeKnown := hi.pendingOutcomeKnown,
      unboundReceipt := fun h0 => absurd h0 hbgNe,
      boundReceiptNotPrep := by simp,
      claimPendingFacts := by simp, launchingFacts := by simp, unresolvedFacts := by simp,
      completeFacts := fun _ => ⟨hStarted, hbgNe, ha1, hc1⟩,
      failedReceiptFacts := by simp,
      startedIffConfirmed := hi.startedIffConfirmed,
      acceptedBoundActive := hi.acceptedBoundActive,
      nonStartedNoDangling := hi.nonStartedNoDangling
    }
  | childCompleteSaveFail _ _ _ | childRecoverCompleteReplay _ _ =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun h => h)
  | childRollbackBound _ hRec hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    obtain ⟨hbgNe, -, ha0, hc0⟩ := hi.claimPendingFacts hRec
    rw [ServerClaim.step_rollback pm s.claim s.receiptGen s.receiptGen] at hCl
    obtain ⟨_, hClEq⟩ := ite_some hCl
    obtain rfl := ServerClaim.enc_inj hClEq.symm
    rw [StartOrder.step_rollback pm s.ord s.receiptGen] at hOrd
    obtain ⟨_, hOrdEq⟩ := ite_some hOrd
    obtain rfl := StartOrder.enc_inj hOrdEq.symm
    exact {
      ordReach := .step _ hi.ordReach hOrd'
      claimReach := .step _ hi.claimReach hCl'
      bgenLeClaimGen := hi.bgenLeClaimGen
      receiptGenMatch := hi.receiptGenMatch
      pendingOutcomeKnown := hi.pendingOutcomeKnown
      unboundReceipt := fun h0 => absurd h0 hbgNe
      boundReceiptNotPrep := by simp
      claimPendingFacts := by simp, launchingFacts := by simp,
      unresolvedFacts := by simp, completeFacts := by simp,
      failedReceiptFacts := fun _ => ⟨by simp, ha0, hc0⟩,
      startedIffConfirmed := by simp [hc0],
      acceptedBoundActive := by simp,
      nonStartedNoDangling := by simp
    }
  | childRecoverUnresolved _ hRec =>
    have hUnres : s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧
        ((s.ord.st = 3 ∧ s.confirmedCount = 1) ∨ (s.ord.st ≠ 3 ∧ s.confirmedCount = 0)) := by
      rcases hRec with hL | hU
      · exact hi.launchingFacts hL
      · exact hi.unresolvedFacts hU
    exact {
      ordReach := hi.ordReach, claimReach := hi.claimReach,
      bgenLeClaimGen := hi.bgenLeClaimGen, receiptGenMatch := hi.receiptGenMatch,
      pendingOutcomeKnown := fun h => h,
      unboundReceipt := fun h0 => absurd h0 hUnres.1,
      boundReceiptNotPrep := by simp,
      claimPendingFacts := by simp, launchingFacts := by simp,
      unresolvedFacts := fun _ => hUnres,
      completeFacts := by simp, failedReceiptFacts := by simp,
      startedIffConfirmed := hi.startedIffConfirmed,
      acceptedBoundActive := hi.acceptedBoundActive,
      nonStartedNoDangling := hi.nonStartedNoDangling
    }
  | childCrash obs _ hObs =>
    refine inv_meta_only hi _ _ _ _ _ _ _ _ ?_
    intro h
    cases obs
    · exact hi.pendingOutcomeKnown (by simpa using h)
    · exact hObs rfl
  | workerRequeueReport _ hKnown _ _ _ _ _ =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun _ => hKnown)
  | workerSettleReportFail _ _ _ _ hOrd _ _ =>
    have hOrd' := hOrd; rw [StartOrder.step_fail] at hOrd
    obtain ⟨hC, hEq⟩ := ite_some hOrd; obtain rfl := StartOrder.enc_inj hEq.symm
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hC.2.1 hC.2.1 (by simp) (by simp) (by simp)
  | workerSettleDrop _ _ _ _ | workerForgetFinished _ | workerRestart =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ (by simp)
  | sweepExpire _ hOrd =>
    have hOrd' := hOrd; rw [StartOrder.step_expire] at hOrd
    obtain ⟨hC, hEq⟩ := ite_some hOrd; obtain rfl := StartOrder.enc_inj hEq.symm
    have hb0 := hOrdProps.pendingUnbound hC.1
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hb0 hb0 (by simp) (by simp) hi.pendingOutcomeKnown
  | sweepHostLost _ hOrd =>
    have hOrd' := hOrd; rw [StartOrder.step_hostLost] at hOrd
    obtain ⟨hC, hEq⟩ := ite_some hOrd; obtain rfl := StartOrder.enc_inj hEq.symm
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hC.2.1 hC.2.1 (by simp) (by simp) hi.pendingOutcomeKnown
  | cancelOrder hOrd =>
    have hOrd' := hOrd; rw [StartOrder.step_cancel] at hOrd
    obtain ⟨hC, hEq⟩ := ite_some hOrd; obtain rfl := StartOrder.enc_inj hEq.symm
    have hb0 : s.ord.bgen = 0 := by
      rcases hC with h1 | ⟨_, hb⟩
      · exact hOrdProps.pendingUnbound h1
      · exact hb
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hb0 hb0 (by simp) (by simp) hi.pendingOutcomeKnown
  | preemptByOtherClaim hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    rw [ServerClaim.step_claim pm s.claim true] at hCl
    obtain ⟨_, hClEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hClEq.symm
    rw [StartOrder.step_preempt] at hOrd
    obtain ⟨hC, hOrdEq⟩ := ite_some hOrd; obtain rfl := StartOrder.enc_inj hOrdEq.symm
    exact inv_on_unbound_terminal hi (.step _ hi.claimReach hCl') (.step _ hi.ordReach hOrd') hC.2 hC.2 (by simp) (by simp) hi.pendingOutcomeKnown
  | leaseExpire hCl =>
    have hCl' := hCl; rw [ServerClaim.step_expire] at hCl
    obtain ⟨_, hEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hEq.symm
    exact {
      ordReach := hi.ordReach, claimReach := .step _ hi.claimReach hCl',
      bgenLeClaimGen := hi.bgenLeClaimGen, receiptGenMatch := hi.receiptGenMatch,
      pendingOutcomeKnown := hi.pendingOutcomeKnown,
      unboundReceipt := hi.unboundReceipt, boundReceiptNotPrep := hi.boundReceiptNotPrep,
      claimPendingFacts := hi.claimPendingFacts, launchingFacts := hi.launchingFacts,
      unresolvedFacts := hi.unresolvedFacts, completeFacts := hi.completeFacts,
      failedReceiptFacts := hi.failedReceiptFacts, startedIffConfirmed := hi.startedIffConfirmed,
      acceptedBoundActive := hi.acceptedBoundActive, nonStartedNoDangling := hi.nonStartedNoDangling
    }
  | supersedeByRelease hCl hOrd =>
    have hCl' := hCl; rw [ServerClaim.step_release pm s.claim s.claim.gen s.claim.gen] at hCl
    obtain ⟨_, hEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hEq.symm
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (Nat.le_refl _) (by rintro ⟨_, h2, _⟩; simp at h2) hOrd
  | supersedeByLeave hCl hOrd =>
    have hCl' := hCl; rw [ServerClaim.step_leave pm s.claim s.claim.gen s.claim.gen false] at hCl
    obtain ⟨_, hEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hEq.symm
    have hNe2 : (if s.claim.st = 0 then 0 else 4) ≠ 2 := by split <;> decide
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (Nat.le_refl _) (by rintro ⟨_, h2, _⟩; exact hNe2 h2) hOrd
  | supersedeByTakeover hCl hOrd =>
    have hCl' := hCl; rw [ServerClaim.step_takeover pm s.claim s.claim.gen 0 0 true false] at hCl
    obtain ⟨_, hEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hEq.symm
    have hGenNe : s.claim.gen + 1 ≠ s.ord.bgen := by have := hi.bgenLeClaimGen; omega
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (by dsimp only; omega) (by rintro ⟨_, _, hg⟩; exact hGenNe hg) hOrd
  | supersedeByAudit hCl hOrd =>
    have hCl' := hCl; rw [ServerClaim.step_audit pm s.claim s.claim.gen true] at hCl
    obtain ⟨_, hEq⟩ := ite_some hCl; obtain rfl := ServerClaim.enc_inj hEq.symm
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (by dsimp only; omega) (by rintro ⟨_, h2, _⟩; simp at h2) hOrd

theorem path_joint_inv {pm : Params} {s s' : JointState}
    (hi : JointInv pm s) (hp : Path (JointStep pm) s s') : JointInv pm s' := by
  induction hp with
  | nil _ => exact hi
  | cons hs _ ih => exact ih (step_joint_inv hi hs)

theorem reachable_joint_inv {pm : Params} {s : JointState}
    (hp : Path (JointStep pm) initJoint s) : JointInv pm s :=
  path_joint_inv (init_joint_inv pm) hp

end KanderFormal.Proofs.StartOrderWorkerProgress

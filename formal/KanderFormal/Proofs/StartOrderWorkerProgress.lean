import KanderFormal.Proofs.StartOrder
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.WorkerGuards

/-!
Cross-workflow safety and progress proofs for StartOrder × ServerClaim ×
WorkerGuards × LaunchReceipt × server sweeps × worker restarts
(`internal/server/start_orders.go`, `internal/worker/host.go`,
`internal/launch/remote_start.go`, `internal/launch/remote_launch_receipt.go`,
`internal/remote/local_action.go`).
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
structure ExternalTCB where
  leanKernelAndStdAxioms : Prop
  exclusiveReceiptFileLock : Prop
  atomicReceiptAndBoardTransactions : Prop
  serverSweepAndWorkerSchedulingLive : Prop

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
`LaunchReceipt`, in-memory `hostAgent` tracking, detached child lock, and
physical start/confirmation counters. -/
structure JointState where
  ord : StartOrder.Ord
  claim : ServerClaim.Cl
  receipt : ReceiptPhase
  receiptGen : Nat
  workerKnown : Bool
  workerQueued : Bool
  workerPendingOutcome : Bool
  childRunning : Bool
  agentStartedCount : Nat
  confirmedCount : Nat

def initJoint : JointState where
  ord := ⟨0, 0⟩
  claim := ⟨false, 0, 0, false⟩
  receipt := .absent
  receiptGen := 0
  workerKnown := false
  workerQueued := false
  workerPendingOutcome := false
  childRunning := false
  agentStartedCount := 0
  confirmedCount := 0

private def wgZero : WorkerGuards.Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

/-- Atomic cross-component transition relation stepping `StartOrder.M`,
`ServerClaim.M`, and `WorkerGuards.M` directly via `KanderFormal.step`. -/
inductive JointStep (pm : Params) : JointState → JointState → Prop where
  | createOrder {s : JointState} {ord' : StartOrder.Ord}
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"create", []⟩ = some (StartOrder.enc ord'))
      (hClean : s.receipt = .absent ∧ s.receiptGen = 0 ∧ s.agentStartedCount = 0 ∧
        s.confirmedCount = 0 ∧ s.workerKnown = false ∧ s.workerQueued = false ∧
        s.workerPendingOutcome = false ∧ s.childRunning = false) :
      JointStep pm s { s with ord := ord' }
  | workerAcceptAndQueue {s : JointState} {ord' : StartOrder.Ord} {wg1 wg2 : WorkerGuards.Wg}
      (hTake : step WG pm (WorkerGuards.enc wgZero) ⟨"hostTakeOrder", [boolV true, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hTakeAct : wg1.takeAction = 1)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"accept", [boolV true]⟩ = some (StartOrder.enc ord'))
      (hQueue : step WG pm (WorkerGuards.enc wg1) ⟨"hostQueueOrder",
        [boolV true, boolV false, boolV s.workerPendingOutcome, boolV false, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hQueueAct : wg2.queueAction = 1)
      (hNotKnown : s.workerKnown = false) :
      JointStep pm s { s with ord := ord', workerKnown := true, workerQueued := true }
  | workerQueueAccepted {s : JointState} {wg1 wg2 : WorkerGuards.Wg}
      (hAcc : s.ord.st = 2)
      (hTake : step WG pm (WorkerGuards.enc wgZero) ⟨"hostTakeOrder", [boolV true, enumV 1]⟩ = some (WorkerGuards.enc wg1))
      (hTakeAct : wg1.takeAction = 2)
      (hQueue : step WG pm (WorkerGuards.enc wg1) ⟨"hostQueueOrder",
        [boolV true, boolV false, boolV s.workerPendingOutcome, boolV false, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hQueueAct : wg2.queueAction = 1)
      (hNotKnown : s.workerKnown = false) :
      JointStep pm s { s with workerKnown := true, workerQueued := true }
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
      (hRec : s.receipt = .prepared ∨ s.receipt = .failed) :
      JointStep pm s { s with childRunning := false, workerPendingOutcome := true }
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
  | childConfirmBound {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .launching)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"write", [natV s.receiptGen, natV s.receiptGen, boolV false]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"confirm", [natV s.receiptGen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with
        claim := cl', ord := ord', receipt := .complete, childRunning := false,
        confirmedCount := s.confirmedCount + 1 }
  | childRollbackBound {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .claimPending)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"rollback", [natV s.receiptGen, natV s.receiptGen]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"rollback", [natV s.receiptGen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with claim := cl', ord := ord', receipt := .failed, childRunning := false }
  | childRecoverCompleteReplay {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .complete) :
      JointStep pm s { s with childRunning := false, workerPendingOutcome := true }
  | childRecoverUnresolved {s : JointState}
      (hRun : s.childRunning = true)
      (hRec : s.receipt = .launching ∨ s.receipt = .unresolved) :
      JointStep pm s { s with receipt := .unresolved, childRunning := false, workerPendingOutcome := true }
  | childCrash {s : JointState} (observedExit : Bool)
      (hRun : s.childRunning = true) :
      JointStep pm s { s with childRunning := false, workerPendingOutcome := s.workerPendingOutcome || observedExit }
  | workerSettleReportFail {s : JointState} {ord' : StartOrder.Ord} {wg1 wg2 : WorkerGuards.Wg}
      (hOut : s.workerPendingOutcome = true)
      (hInsp : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc wg1))
      (hReport : wg1.settleRead = 1)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"fail", [boolV true]⟩ = some (StartOrder.enc ord'))
      (hPost : step WG pm (WorkerGuards.enc wg1) ⟨"hostSettleFailResult", [boolV true, boolV false]⟩ = some (WorkerGuards.enc wg2))
      (hDrop : wg2.settlePost = 0) :
      JointStep pm s { s with ord := ord', workerPendingOutcome := false }
  | workerSettleDrop {s : JointState} {wg1 : WorkerGuards.Wg}
      (hOut : s.workerPendingOutcome = true)
      (hInsp : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc wg1))
      (hDrop : wg1.settleRead = 0) :
      JointStep pm s { s with workerPendingOutcome := false }
  | workerRestart {s : JointState} :
      JointStep pm s { s with workerKnown := false, workerQueued := false, workerPendingOutcome := false }
  | sweepExpire {s : JointState} {ord' : StartOrder.Ord}
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"expire", [boolV true]⟩ = some (StartOrder.enc ord')) :
      JointStep pm s { s with ord := ord' }
  | sweepHostLost {s : JointState} {ord' : StartOrder.Ord}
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
and physical launch/confirmation counters. -/
structure JointInv (pm : Params) (s : JointState) : Prop where
  ordReach : Reachable SO pm (StartOrder.enc s.ord)
  claimReach : Reachable SC pm (ServerClaim.enc s.claim)
  bgenLeClaimGen : s.ord.bgen ≤ s.claim.gen
  receiptGenMatch : s.receiptGen = s.ord.bgen
  unboundReceipt : s.ord.bgen = 0 →
    (s.receipt = .absent ∨ s.receipt = .prepared ∨ s.receipt = .failed) ∧
    s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  boundReceiptNotPrep : s.ord.bgen ≠ 0 →
    s.receipt ≠ .absent ∧ s.receipt ≠ .prepared
  claimPendingZeroStart : s.receipt = .claimPending →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  launchingOneStart : s.receipt = .launching →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 0
  unresolvedLeOneStart : s.receipt = .unresolved →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 0
  completeExact : s.receipt = .complete →
    s.ord.st = 3 ∧ s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 1
  failedReceiptNotStarted : s.receipt = .failed →
    s.ord.st ≠ 3 ∧ s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  startedIffComplete : s.ord.st = 3 ↔ s.receipt = .complete
  acceptedBoundActive : s.ord.st = 2 → s.ord.bgen ≠ 0 →
    s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen ∧ s.claim.held = true
  nonStartedNoDangling : (s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) →
    ¬(s.ord.bgen ≠ 0 ∧ s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen)

theorem init_joint_inv (pm : Params) : JointInv pm initJoint where
  ordReach := .init
  claimReach := .init
  bgenLeClaimGen := Nat.le_refl 0
  receiptGenMatch := rfl
  unboundReceipt := fun _ => ⟨.inl rfl, rfl, rfl⟩
  boundReceiptNotPrep := fun h => absurd rfl h
  claimPendingZeroStart := by simp [initJoint]
  launchingOneStart := by simp [initJoint]
  unresolvedLeOneStart := by simp [initJoint]
  completeExact := by simp [initJoint]
  failedReceiptNotStarted := by simp [initJoint]
  startedIffComplete := by simp [initJoint]
  acceptedBoundActive := by simp [initJoint]
  nonStartedNoDangling := by simp [initJoint]

private theorem ite_some_ord {c : Prop} [Decidable c] {z ord' : StartOrder.Ord}
    (h : (if c then some (StartOrder.enc z) else none) = some (StartOrder.enc ord')) : c ∧ ord' = z := by
  split at h
  · exact ⟨‹_›, (StartOrder.enc_inj (Option.some.inj h)).symm⟩
  · cases h

private theorem ite_some_cl {c : Prop} [Decidable c] {z cl' : ServerClaim.Cl}
    (h : (if c then some (ServerClaim.enc z) else none) = some (ServerClaim.enc cl')) : c ∧ cl' = z := by
  split at h
  · exact ⟨‹_›, (ServerClaim.enc_inj (Option.some.inj h)).symm⟩
  · cases h

private theorem inv_worker_fields {pm : Params} {s : JointState} {wk wq wo cr : Bool}
    (hi : JointInv pm s) :
    JointInv pm { s with workerKnown := wk, workerQueued := wq, workerPendingOutcome := wo, childRunning := cr } :=
  ⟨hi.ordReach, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
   hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart,
   hi.launchingOneStart, hi.unresolvedLeOneStart, hi.completeExact,
   hi.failedReceiptNotStarted, hi.startedIffComplete, hi.acceptedBoundActive,
   hi.nonStartedNoDangling⟩

theorem jointStep_preserves_inv {pm : Params} {s s' : JointState}
    (hi : JointInv pm s) (hs : JointStep pm s s') : JointInv pm s' := by
  cases hs with
  | createOrder hOrd hClean =>
    have hOrdRaw := hOrd
    rw [StartOrder.step_create] at hOrd
    obtain ⟨h0, rfl⟩ := ite_some_ord hOrd
    have hb0 : s.ord.bgen = 0 := ((StartOrder.reachable_inv hi.ordReach).2 s.ord rfl).noneUnbound h0
    refine ⟨.step _ hi.ordReach hOrdRaw, hi.claimReach,
      by simp [hb0], by simp [hi.receiptGenMatch], ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro _; exact ⟨.inl hClean.1, hClean.2.2.1, hClean.2.2.2.1⟩
    · intro hb; exact absurd hb0 hb
    · simp [hClean.1]
    · simp [hClean.1]
    · simp [hClean.1]
    · simp [hClean.1]
    · simp [hClean.1]
    · simp [hClean.1]
    · simp
    · simp
  | workerAcceptAndQueue _ _ hOrd _ _ _ =>
    have hOrdRaw := hOrd
    rw [StartOrder.step_accept] at hOrd
    obtain ⟨⟨h1, _⟩, rfl⟩ := ite_some_ord hOrd
    have hb0 : s.ord.bgen = 0 := ((StartOrder.reachable_inv hi.ordReach).2 s.ord rfl).pendingUnbound h1
    have hnot3 : s.ord.st ≠ 3 := by omega
    have hnotComp : s.receipt ≠ .complete := fun hc => hnot3 (hi.startedIffComplete.mpr hc)
    refine ⟨.step _ hi.ordReach hOrdRaw, hi.claimReach,
      hi.bgenLeClaimGen, hi.receiptGenMatch, hi.unboundReceipt, hi.boundReceiptNotPrep,
      hi.claimPendingZeroStart, hi.launchingOneStart, hi.unresolvedLeOneStart,
      fun hc => absurd hc hnotComp, fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩,
      by simp [hnotComp], fun _ hb => absurd hb0 hb, by simp⟩
  | workerQueueAccepted _ _ _ _ _ _ =>
    exact inv_worker_fields hi
  | workerRunPrecheckAbort _ _ _ _ =>
    exact inv_worker_fields hi
  | workerSpawnChild readOk _ _ _ _ =>
    cases hrec : s.receipt with
    | absent =>
      have hnot3 : s.ord.st ≠ 3 := fun h3 => by have := hi.startedIffComplete.mp h3; rw [hrec] at this; cases this
      have hb0 : s.ord.bgen = 0 := by
        by_cases hb : s.ord.bgen = 0
        · exact hb
        · exact absurd hrec (hi.boundReceiptNotPrep hb).1
      obtain ⟨_, ha0, hc0⟩ := hi.unboundReceipt hb0
      refine ⟨hi.ordReach, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
        fun _ => ⟨.inr (.inl rfl), ha0, hc0⟩, fun hb => absurd hb0 hb,
        by simp, by simp, by simp, by simp, by simp, by simp [hnot3],
        hi.acceptedBoundActive, hi.nonStartedNoDangling⟩
    | failed =>
      by_cases hb0 : s.ord.bgen = 0
      · have hnot3 : s.ord.st ≠ 3 := (hi.failedReceiptNotStarted hrec).1
        obtain ⟨_, ha0, hc0⟩ := hi.unboundReceipt hb0
        refine ⟨hi.ordReach, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
          fun _ => ⟨.inr (.inl (by simp [hb0])), ha0, hc0⟩, fun hb => absurd hb0 hb,
          by simp [hb0], by simp [hb0], by simp [hb0], by simp [hb0], by simp [hb0],
          by simp [hb0, hnot3], hi.acceptedBoundActive, hi.nonStartedNoDangling⟩
      · refine ⟨hi.ordReach, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
          fun h0 => absurd h0 hb0, by simp [hb0], by simp [hb0], by simp [hb0], by simp [hb0],
          by simp [hb0], fun _ => hi.failedReceiptNotStarted hrec,
          by simp [hb0, (hi.failedReceiptNotStarted hrec).1], hi.acceptedBoundActive, hi.nonStartedNoDangling⟩
    | prepared | claimPending | launching | complete | unresolved =>
      simpa [hrec] using inv_worker_fields (wk := s.workerKnown) (wq := false) (wo := s.workerPendingOutcome) (cr := true) hi
  | childPreClaimFail _ _ =>
    exact inv_worker_fields hi
  | childFreezeAndClaimBind _ hRec hCl hOrd =>
    have hClRaw := hCl
    have hOrdRaw := hOrd
    rw [ServerClaim.step_claim] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    rw [StartOrder.step_claim] at hOrd
    obtain ⟨⟨_, hAcc, hb0, _, _, hg0⟩, rfl⟩ := ite_some_ord hOrd
    obtain ⟨_, ha0, hc0⟩ := hi.unboundReceipt hb0
    refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw,
      Nat.le_refl _, rfl, by simp, by simp,
      fun _ => ⟨hg0, ha0, hc0⟩, by simp, by simp, by simp, by simp,
      by simp, fun _ _ => ⟨rfl, rfl, rfl⟩, by simp⟩
  | childLaunchAgent _ hRec hAcc hBound =>
    obtain ⟨hbne, ha0, hc0⟩ := hi.claimPendingZeroStart hRec
    refine ⟨hi.ordReach, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
      fun hb => absurd hb hbne, by simp, by simp,
      fun _ => ⟨hbne, by simp [ha0], hc0⟩, by simp, by simp, by simp,
      by simp [hAcc], hi.acceptedBoundActive, hi.nonStartedNoDangling⟩
  | childConfirmBound _ hRec hCl hOrd =>
    have hClRaw := hCl
    have hOrdRaw := hOrd
    rw [ServerClaim.step_write] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    rw [StartOrder.step_confirm] at hOrd
    obtain ⟨⟨_, hAcc, hbne, hbg⟩, rfl⟩ := ite_some_ord hOrd
    obtain ⟨_, ha1, hc0⟩ := hi.launchingOneStart hRec
    refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw,
      hi.bgenLeClaimGen, hi.receiptGenMatch, fun hb => absurd hb hbne, by simp,
      by simp, by simp, by simp, fun _ => ⟨rfl, hbne, ha1, by simp [hc0]⟩, by simp,
      by simp, by simp, by simp⟩
  | childRollbackBound _ hRec hCl hOrd =>
    have hClRaw := hCl
    have hOrdRaw := hOrd
    rw [ServerClaim.step_rollback] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    rw [StartOrder.step_rollback] at hOrd
    obtain ⟨⟨_, hAcc, hbne, _⟩, rfl⟩ := ite_some_ord hOrd
    obtain ⟨_, ha0, hc0⟩ := hi.claimPendingZeroStart hRec
    refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw,
      hi.bgenLeClaimGen, hi.receiptGenMatch, fun hb => absurd hb hbne, by simp,
      by simp, by simp, by simp, by simp, fun _ => ⟨by simp, ha0, hc0⟩,
      by simp, by simp, by simp⟩
  | childRecoverCompleteReplay _ _ => exact inv_worker_fields hi
  | childRecoverUnresolved _ hRec =>
    have h1 : s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 0 := by
      rcases hRec with h | h
      · exact hi.launchingOneStart h
      · exact hi.unresolvedLeOneStart h
    have hnot3 : s.ord.st ≠ 3 := by
      intro h3
      have hcomp := hi.startedIffComplete.mp h3
      rcases hRec with h | h <;> rw [h] at hcomp <;> cases hcomp
    refine ⟨hi.ordReach, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
      fun hb => absurd hb h1.1, by simp, by simp, by simp, fun _ => h1, by simp, by simp,
      by simp [hnot3], hi.acceptedBoundActive, hi.nonStartedNoDangling⟩
  | childCrash _ _ => exact inv_worker_fields hi
  | workerSettleReportFail _ _ _ hOrd _ _ =>
    have hOrdRaw := hOrd
    rw [StartOrder.step_fail] at hOrd
    obtain ⟨⟨hAcc, hb0, _⟩, rfl⟩ := ite_some_ord hOrd
    have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
    refine ⟨.step _ hi.ordReach hOrdRaw, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
      hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
      hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
      fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩,
      by simp [hnotComp], by simp, fun _ ⟨hb, _, _⟩ => absurd hb0 hb⟩
  | workerSettleDrop _ _ _ => exact inv_worker_fields hi
  | workerRestart => exact inv_worker_fields hi
  | sweepExpire hOrd =>
    have hOrdRaw := hOrd
    rw [StartOrder.step_expire] at hOrd
    obtain ⟨⟨h1, _⟩, rfl⟩ := ite_some_ord hOrd
    have hb0 : s.ord.bgen = 0 := ((StartOrder.reachable_inv hi.ordReach).2 s.ord rfl).pendingUnbound h1
    have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
    refine ⟨.step _ hi.ordReach hOrdRaw, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
      hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
      hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
      fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩,
      by simp [hnotComp], by simp, fun _ ⟨hb, _, _⟩ => absurd hb0 hb⟩
  | sweepHostLost hOrd =>
    have hOrdRaw := hOrd
    rw [StartOrder.step_hostLost] at hOrd
    obtain ⟨⟨h2, hb0, _⟩, rfl⟩ := ite_some_ord hOrd
    have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
    refine ⟨.step _ hi.ordReach hOrdRaw, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
      hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
      hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
      fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩,
      by simp [hnotComp], by simp, fun _ ⟨hb, _, _⟩ => absurd hb0 hb⟩
  | cancelOrder hOrd =>
    have hOrdRaw := hOrd
    rw [StartOrder.step_cancel] at hOrd
    obtain ⟨hCan, rfl⟩ := ite_some_ord hOrd
    have hb0 : s.ord.bgen = 0 := by
      rcases hCan with h1 | ⟨_, hb0⟩
      · exact ((StartOrder.reachable_inv hi.ordReach).2 s.ord rfl).pendingUnbound h1
      · exact hb0
    have hnotComp : s.receipt ≠ .complete := fun hc => by
      have := (hi.completeExact hc).1
      rcases hCan with h1 | ⟨h2, _⟩ <;> omega
    refine ⟨.step _ hi.ordReach hOrdRaw, hi.claimReach, hi.bgenLeClaimGen, hi.receiptGenMatch,
      hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
      hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
      fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩,
      by simp [hnotComp], by simp, fun _ ⟨hb, _, _⟩ => absurd hb0 hb⟩
  | preemptByOtherClaim hCl hOrd =>
    have hClRaw := hCl
    have hOrdRaw := hOrd
    rw [ServerClaim.step_claim] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    rw [StartOrder.step_preempt] at hOrd
    obtain ⟨⟨hOp, hb0⟩, rfl⟩ := ite_some_ord hOrd
    have hnotComp : s.receipt ≠ .complete := fun hc => by
      have := (hi.completeExact hc).1
      rcases hOp with h1 | h2 <;> omega
    refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw,
      by simp [hb0], hi.receiptGenMatch, hi.unboundReceipt, hi.boundReceiptNotPrep,
      hi.claimPendingZeroStart, hi.launchingOneStart, hi.unresolvedLeOneStart,
      fun hc => absurd hc hnotComp, fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩,
      by simp [hnotComp], by simp, fun _ ⟨hb, _, _⟩ => absurd hb0 hb⟩
  | leaseExpire hCl =>
    have hClRaw := hCl
    rw [ServerClaim.step_expire] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    exact ⟨hi.ordReach, .step _ hi.claimReach hClRaw, hi.bgenLeClaimGen, hi.receiptGenMatch,
      hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
      hi.unresolvedLeOneStart, hi.completeExact, hi.failedReceiptNotStarted, hi.startedIffComplete,
      hi.acceptedBoundActive, hi.nonStartedNoDangling⟩
  | supersedeByRelease hCl hOrd =>
    have hClRaw := hCl
    rw [ServerClaim.step_release] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    split at hOrd
    · rename_i hC
      have hOrdRaw := hOrd
      rw [StartOrder.step_supersede] at hOrd
      obtain ⟨_, rfl⟩ := ite_some_ord hOrd
      have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
      refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw, hi.bgenLeClaimGen,
        hi.receiptGenMatch, hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart,
        hi.launchingOneStart, hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
        fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩, by simp [hnotComp], by simp, by simp⟩
    · rename_i hC
      subst hOrd
      refine ⟨hi.ordReach, .step _ hi.claimReach hClRaw, hi.bgenLeClaimGen, hi.receiptGenMatch,
        hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
        hi.unresolvedLeOneStart, hi.completeExact, hi.failedReceiptNotStarted, hi.startedIffComplete,
        fun h2 hb => by
          have ⟨_, hbg, _⟩ := hi.acceptedBoundActive h2 hb
          exact absurd ⟨h2, hbg.symm, hb⟩ hC,
        by simp⟩
  | supersedeByLeave hCl hOrd =>
    have hClRaw := hCl
    rw [ServerClaim.step_leave] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    split at hOrd
    · rename_i hC
      have hOrdRaw := hOrd
      rw [StartOrder.step_supersede] at hOrd
      obtain ⟨_, rfl⟩ := ite_some_ord hOrd
      have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
      refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw, hi.bgenLeClaimGen,
        hi.receiptGenMatch, hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart,
        hi.launchingOneStart, hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
        fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩, by simp [hnotComp], by simp,
        fun _ ⟨_, hst2, _⟩ => by split at hst2 <;> simp at hst2⟩
    · rename_i hC
      subst hOrd
      refine ⟨hi.ordReach, .step _ hi.claimReach hClRaw, hi.bgenLeClaimGen, hi.receiptGenMatch,
        hi.unboundReceipt, hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
        hi.unresolvedLeOneStart, hi.completeExact, hi.failedReceiptNotStarted, hi.startedIffComplete,
        fun h2 hb => by
          have ⟨_, hbg, _⟩ := hi.acceptedBoundActive h2 hb
          exact absurd ⟨h2, hbg.symm, hb⟩ hC,
        fun _ ⟨_, hst2, _⟩ => by split at hst2 <;> simp at hst2⟩
  | supersedeByTakeover hCl hOrd =>
    have hClRaw := hCl
    rw [ServerClaim.step_takeover] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    split at hOrd
    · rename_i hC
      have hOrdRaw := hOrd
      rw [StartOrder.step_supersede] at hOrd
      obtain ⟨_, rfl⟩ := ite_some_ord hOrd
      have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
      refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw,
        Nat.le_trans hi.bgenLeClaimGen (Nat.le_succ _), hi.receiptGenMatch, hi.unboundReceipt,
        hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
        hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
        fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩, by simp [hnotComp], by simp,
        fun _ ⟨_, _, hgen⟩ => by have := hi.bgenLeClaimGen; simp only at hgen; omega⟩
    · rename_i hC
      subst hOrd
      refine ⟨hi.ordReach, .step _ hi.claimReach hClRaw,
        Nat.le_trans hi.bgenLeClaimGen (Nat.le_succ _), hi.receiptGenMatch, hi.unboundReceipt,
        hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
        hi.unresolvedLeOneStart, hi.completeExact, hi.failedReceiptNotStarted, hi.startedIffComplete,
        fun h2 hb => by
          have ⟨_, hbg, _⟩ := hi.acceptedBoundActive h2 hb
          exact absurd ⟨h2, hbg.symm, hb⟩ hC,
        fun _ ⟨_, _, hgen⟩ => by have := hi.bgenLeClaimGen; simp only at hgen; omega⟩
  | supersedeByAudit hCl hOrd =>
    have hClRaw := hCl
    rw [ServerClaim.step_audit] at hCl
    obtain ⟨_, rfl⟩ := ite_some_cl hCl
    split at hOrd
    · rename_i hC
      have hOrdRaw := hOrd
      rw [StartOrder.step_supersede] at hOrd
      obtain ⟨_, rfl⟩ := ite_some_ord hOrd
      have hnotComp : s.receipt ≠ .complete := fun hc => by have := (hi.completeExact hc).1; omega
      refine ⟨.step _ hi.ordReach hOrdRaw, .step _ hi.claimReach hClRaw,
        Nat.le_trans hi.bgenLeClaimGen (Nat.le_succ _), hi.receiptGenMatch, hi.unboundReceipt,
        hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
        hi.unresolvedLeOneStart, fun hc => absurd hc hnotComp,
        fun hf => ⟨by simp, (hi.failedReceiptNotStarted hf).2⟩, by simp [hnotComp], by simp, by simp⟩
    · rename_i hC
      subst hOrd
      refine ⟨hi.ordReach, .step _ hi.claimReach hClRaw,
        Nat.le_trans hi.bgenLeClaimGen (Nat.le_succ _), hi.receiptGenMatch, hi.unboundReceipt,
        hi.boundReceiptNotPrep, hi.claimPendingZeroStart, hi.launchingOneStart,
        hi.unresolvedLeOneStart, hi.completeExact, hi.failedReceiptNotStarted, hi.startedIffComplete,
        fun h2 hb => by
          have ⟨_, hbg, _⟩ := hi.acceptedBoundActive h2 hb
          exact absurd ⟨h2, hbg.symm, hb⟩ hC,
        by simp⟩

theorem joint_invariant_from {pm : Params} {a b : JointState}
    (ha : JointInv pm a) (hp : Path (JointStep pm) a b) : JointInv pm b := by
  induction hp with
  | nil _ => exact ha
  | cons h _ ih => exact ih (jointStep_preserves_inv ha h)

theorem joint_invariant {pm : Params} {s : JointState}
    (hr : Path (JointStep pm) initJoint s) : JointInv pm s :=
  joint_invariant_from (init_joint_inv pm) hr

/-! ## Core cross-workflow safety and progress theorems -/

/-- Theorem 1: Every start order starts at most one executor across worker
restarts, crashes, and replays (`agentStartedCount ≤ 1`), and once bound its
`bgen` never changes. -/
theorem no_duplicate_executor_start {pm : Params} {s : JointState}
    (hr : Path (JointStep pm) initJoint s) :
    s.agentStartedCount ≤ 1 ∧
    (s.ord.bgen ≠ 0 → ∀ s', JointStep pm s s' → s'.ord.bgen = s.ord.bgen) := by
  have hi := joint_invariant hr
  constructor
  · cases hrec : s.receipt with
    | absent =>
      have hb0 : s.ord.bgen = 0 := by
        by_cases hb : s.ord.bgen = 0
        · exact hb
        · exact absurd hrec (hi.boundReceiptNotPrep hb).1
      have := (hi.unboundReceipt hb0).2.1; omega
    | prepared =>
      have hb0 : s.ord.bgen = 0 := by
        by_cases hb : s.ord.bgen = 0
        · exact hb
        · exact absurd hrec (hi.boundReceiptNotPrep hb).2
      have := (hi.unboundReceipt hb0).2.1; omega
    | claimPending => have := (hi.claimPendingZeroStart hrec).2.1; omega
    | launching => have := (hi.launchingOneStart hrec).2.1; omega
    | unresolved => have := (hi.unresolvedLeOneStart hrec).2.1; omega
    | complete => have := (hi.completeExact hrec).2.2.1; omega
    | failed => have := (hi.failedReceiptNotStarted hrec).2.1; omega
  · intro hb s' hStep
    cases hStep with
    | createOrder hOrd _ =>
      rw [StartOrder.step_create] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | workerAcceptAndQueue _ _ hOrd _ _ _ =>
      rw [StartOrder.step_accept] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | workerQueueAccepted _ _ _ _ _ _ | workerRunPrecheckAbort _ _ _ _ | workerSpawnChild _ _ _ _ _
      | childPreClaimFail _ _ | childLaunchAgent _ _ _ _ | childRecoverCompleteReplay _ _
      | childRecoverUnresolved _ _ | childCrash _ _ | workerSettleDrop _ _ _ | workerRestart
      | leaseExpire _ => rfl
    | childFreezeAndClaimBind _ _ _ hOrd =>
      rw [StartOrder.step_claim] at hOrd; obtain ⟨⟨_, _, hb0, _, _, _⟩, _⟩ := ite_some_ord hOrd; exact absurd hb0 hb
    | childConfirmBound _ _ _ hOrd =>
      rw [StartOrder.step_confirm] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | childRollbackBound _ _ _ hOrd =>
      rw [StartOrder.step_rollback] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | workerSettleReportFail _ _ _ hOrd _ _ =>
      rw [StartOrder.step_fail] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | sweepExpire hOrd =>
      rw [StartOrder.step_expire] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | sweepHostLost hOrd =>
      rw [StartOrder.step_hostLost] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | cancelOrder hOrd =>
      rw [StartOrder.step_cancel] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | preemptByOtherClaim _ hOrd =>
      rw [StartOrder.step_preempt] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
    | supersedeByRelease _ hOrd | supersedeByLeave _ hOrd | supersedeByTakeover _ hOrd | supersedeByAudit _ hOrd =>
      split at hOrd
      · rw [StartOrder.step_supersede] at hOrd; obtain ⟨_, rfl⟩ := ite_some_ord hOrd; rfl
      · subst hOrd; rfl

/-- Theorem 2: `started` holds IFF the bound claim was confirmed exactly once
(`confirmedCount = 1`), with `bgen ≠ 0`, `agentStartedCount = 1`, and a
`complete` receipt. -/
theorem started_iff_unique_confirmed_claim {pm : Params} {s : JointState}
    (hr : Path (JointStep pm) initJoint s) :
    (s.ord.st = 3 ↔ s.confirmedCount = 1) ∧
    (s.ord.st = 3 → s.ord.bgen ≠ 0 ∧ s.ord.bgen = s.receiptGen ∧
      s.agentStartedCount = 1 ∧ s.receipt = .complete) := by
  have hi := joint_invariant hr
  constructor
  · constructor
    · intro h3
      exact (hi.completeExact (hi.startedIffComplete.mp h3)).2.2.2
    · intro hc1
      apply hi.startedIffComplete.mpr
      cases hrec : s.receipt with
      | complete => rfl
      | absent =>
        have hb0 : s.ord.bgen = 0 := by
          by_cases hb : s.ord.bgen = 0
          · exact hb
          · exact absurd hrec (hi.boundReceiptNotPrep hb).1
        have := (hi.unboundReceipt hb0).2.2; omega
      | prepared =>
        have hb0 : s.ord.bgen = 0 := by
          by_cases hb : s.ord.bgen = 0
          · exact hb
          · exact absurd hrec (hi.boundReceiptNotPrep hb).2
        have := (hi.unboundReceipt hb0).2.2; omega
      | claimPending => have := (hi.claimPendingZeroStart hrec).2.2; omega
      | launching => have := (hi.launchingOneStart hrec).2.2; omega
      | unresolved => have := (hi.unresolvedLeOneStart hrec).2.2; omega
      | failed => have := (hi.failedReceiptNotStarted hrec).2.2; omega
  · intro h3
    have hcomp := hi.startedIffComplete.mp h3
    obtain ⟨_, hbne, ha1, _⟩ := hi.completeExact hcomp
    exact ⟨hbne, hi.receiptGenMatch.symm, ha1, hcomp⟩

/-- Theorem 3: A non-started terminal order (`failed`/`cancelled`/`expired`)
leaves no dangling active lease of its bound generation. -/
theorem non_started_terminal_no_dangling_lease {pm : Params} {s : JointState}
    (hr : Path (JointStep pm) initJoint s)
    (hterm : s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    ¬(s.ord.bgen ≠ 0 ∧ s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen) :=
  (joint_invariant hr).nonStartedNoDangling hterm

private theorem settleDrop_if_pending {pm : Params} {s : JointState} (ht : 3 ≤ s.ord.st) :
    ∃ s', Path (JointStep pm) s s' ∧ s'.ord = s.ord ∧ s'.workerPendingOutcome = false := by
  cases ho : s.workerPendingOutcome with
  | false => exact ⟨s, .nil s, rfl, ho⟩
  | true =>
    have hne2 : s.ord.st ≠ 2 := by omega
    have hInsp := WorkerGuards.hostSettleInspect_spec pm wgZero true false (decide (s.ord.st = 2)) (decide (s.ord.bgen ≠ 0))
    have hStep : JointStep pm s { s with workerPendingOutcome := false } :=
      .workerSettleDrop ho hInsp (by simp [hne2])
    exact ⟨_, .cons hStep (.nil _), rfl, rfl⟩

/-- Theorem 4: Under explicit external TCB assumptions, every reachable created
start order has a finite authorized suffix converging to a terminal state
(`started`/`failed`/`cancelled`/`expired`) with no pending `settle` outcome,
permanently frozen by `StartOrder.terminal_stable`. -/
theorem every_reachable_order_converges {pm : Params} {s : JointState}
    (_hTCB : ExternalTCB)
    (hr : Path (JointStep pm) initJoint s) (hCreated : s.ord.st ≠ 0) :
    ∃ s', Path (JointStep pm) s s' ∧ 3 ≤ s'.ord.st ∧ s'.workerPendingOutcome = false ∧
      (∀ e, step SO pm (StartOrder.enc s'.ord) e = none) := by
  have hi := joint_invariant hr
  obtain ⟨z, hz, hstlt, hbgenle⟩ := StartOrder.shape (StartOrder.reachable_inv hi.ordReach).1
  obtain rfl := StartOrder.enc_inj hz
  by_cases hterm : 3 ≤ s.ord.st
  · obtain ⟨s', hp, hord, hout⟩ := settleDrop_if_pending (pm := pm) hterm
    have ht' : 3 ≤ s'.ord.st := by rw [hord]; exact hterm
    exact ⟨s', hp, ht', hout, fun e => StartOrder.terminal_stable pm s'.ord ht' e⟩
  · have h12 : s.ord.st = 1 ∨ s.ord.st = 2 := by omega
    rcases h12 with h1 | h2
    · have hExp : step SO pm (StartOrder.enc s.ord) ⟨"expire", [boolV true]⟩ =
          some (StartOrder.enc ⟨6, s.ord.bgen⟩) := StartOrder.pending_expires pm s.ord h1
      let s1 : JointState := { s with ord := ⟨6, s.ord.bgen⟩ }
      have hs1 : JointStep pm s s1 := .sweepExpire hExp
      have ht1 : 3 ≤ s1.ord.st := by simp [s1]
      obtain ⟨s2, hp2, hord2, hout2⟩ := settleDrop_if_pending (pm := pm) (s := s1) ht1
      have ht2 : 3 ≤ s2.ord.st := by rw [hord2]; exact ht1
      exact ⟨s2, .cons hs1 hp2, ht2, hout2, fun e => StartOrder.terminal_stable pm s2.ord ht2 e⟩
    · by_cases hb0 : s.ord.bgen = 0
      · have hLost : step SO pm (StartOrder.enc s.ord) ⟨"hostLost", [boolV true]⟩ =
            some (StartOrder.enc ⟨4, s.ord.bgen⟩) := StartOrder.unbound_host_lost pm s.ord h2 hb0
        let s1 : JointState := { s with ord := ⟨4, s.ord.bgen⟩ }
        have hs1 : JointStep pm s s1 := .sweepHostLost hLost
        have ht1 : 3 ≤ s1.ord.st := by simp [s1]
        obtain ⟨s2, hp2, hord2, hout2⟩ := settleDrop_if_pending (pm := pm) (s := s1) ht1
        have ht2 : 3 ≤ s2.ord.st := by rw [hord2]; exact ht1
        exact ⟨s2, .cons hs1 hp2, ht2, hout2, fun e => StartOrder.terminal_stable pm s2.ord ht2 e⟩
      · obtain ⟨hcl2, hclgen, _⟩ := hi.acceptedBoundActive h2 hb0
        obtain ⟨cz, hcz, _, hcgenle⟩ := ServerClaim.shape (ServerClaim.reachable_inv hi.claimReach).1
        obtain rfl := ServerClaim.enc_inj hcz
        have hRelCl : step SC pm (ServerClaim.enc s.claim) ⟨"release", [natV s.claim.gen, natV s.claim.gen]⟩ =
            some (ServerClaim.enc ⟨s.claim.held, 3, s.claim.gen, false⟩) := by
          rw [ServerClaim.step_release]
          simp [hcgenle, ServerClaim.Holder, hcl2]
        have hSupOrd : step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ =
            some (StartOrder.enc ⟨4, s.ord.bgen⟩) := by
          rw [StartOrder.step_supersede]
          simp [hbgenle, h2, hb0, hclgen]
        let s1 : JointState := { s with claim := ⟨s.claim.held, 3, s.claim.gen, false⟩, ord := ⟨4, s.ord.bgen⟩ }
        have hCond : s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 := ⟨h2, hclgen.symm, hb0⟩
        have hs1 : JointStep pm s s1 := .supersedeByRelease hRelCl (by split <;> first | exact hSupOrd | exact absurd hCond ‹_›)
        have ht1 : 3 ≤ s1.ord.st := by simp [s1]
        obtain ⟨s2, hp2, hord2, hout2⟩ := settleDrop_if_pending (pm := pm) (s := s1) ht1
        have ht2 : 3 ≤ s2.ord.st := by rw [hord2]; exact ht1
        exact ⟨s2, .cons hs1 hp2, ht2, hout2, fun e => StartOrder.terminal_stable pm s2.ord ht2 e⟩

/-! ## Six non-empty reachability witnesses -/

private def p2 : Params := fun _ => 2

private def sAccepted : JointState :=
  { initJoint with ord := ⟨2, 0⟩, workerKnown := true, workerQueued := true }

private def sClaimPending : JointState :=
  { initJoint with
    ord := ⟨2, 1⟩, claim := ⟨true, 2, 1, true⟩, receipt := .claimPending,
    receiptGen := 1, workerKnown := true, childRunning := true }

private theorem step_init_to_accepted : Path (JointStep p2) initJoint sAccepted := by
  have h1 : JointStep p2 initJoint { initJoint with ord := ⟨1, 0⟩ } :=
    .createOrder (by rw [StartOrder.step_create]; rfl) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  have hTake := WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)
  have hQueue := WorkerGuards.hostQueueOrder_spec p2 { wgZero with takeAction := 1 } true false false false false
  have h2 : JointStep p2 { initJoint with ord := ⟨1, 0⟩ } sAccepted :=
    .workerAcceptAndQueue hTake rfl (by rw [StartOrder.step_accept]; rfl) hQueue rfl rfl
  exact .cons h1 (.cons h2 (.nil _))

private theorem step_accepted_to_claimPending : Path (JointStep p2) sAccepted sClaimPending := by
  have hPre := WorkerGuards.hostRunPrecheck_spec p2 wgZero true true
  let sSp : JointState := { initJoint with ord := ⟨2, 0⟩, receipt := .prepared, workerKnown := true, childRunning := true }
  have h1 : JointStep p2 sAccepted sSp := .workerSpawnChild true rfl rfl hPre rfl
  have hCl : step SC p2 (ServerClaim.enc ⟨false, 0, 0, false⟩) ⟨"claim", [boolV true]⟩ =
      some (ServerClaim.enc ⟨true, 2, 1, true⟩) := by rw [ServerClaim.step_claim]; rfl
  have hOrd : step SO p2 (StartOrder.enc ⟨2, 0⟩) ⟨"claim", [boolV true, boolV true, natV 1]⟩ =
      some (StartOrder.enc ⟨2, 1⟩) := by rw [StartOrder.step_claim]; rfl
  have h2 : JointStep p2 sSp sClaimPending := .childFreezeAndClaimBind rfl rfl hCl hOrd
  exact .cons h1 (.cons h2 (.nil _))

theorem witness_happy_path_started :
    ∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 3 ∧ s.ord.bgen = 1 ∧
      s.agentStartedCount = 1 ∧ s.confirmedCount = 1 := by
  have hp := Path.trans step_init_to_accepted step_accepted_to_claimPending
  let sL : JointState := { sClaimPending with receipt := .launching, agentStartedCount := 1 }
  have hL : JointStep p2 sClaimPending sL := .childLaunchAgent rfl rfl rfl ⟨rfl, by decide⟩
  let sC : JointState := { sL with ord := ⟨3, 1⟩, receipt := .complete, childRunning := false, confirmedCount := 1 }
  have hC : JointStep p2 sL sC := .childConfirmBound rfl rfl
    (by rw [ServerClaim.step_write]; simp [ServerClaim.Holder, p2, sL, sClaimPending])
    (by rw [StartOrder.step_confirm]; simp [p2, sL, sClaimPending])
  exact ⟨sC, Path.trans hp (.cons hL (.cons hC (.nil _))), rfl, rfl, rfl, rfl⟩

theorem witness_worker_restart_replays_complete_no_double_start :
    ∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 3 ∧ s.agentStartedCount = 1 ∧
      s.workerPendingOutcome = false := by
  obtain ⟨sC, hStart, hst3, _, ha1, _⟩ := witness_happy_path_started
  let sR : JointState := { sC with workerKnown := false, workerQueued := false, workerPendingOutcome := false }
  have hR : JointStep p2 sC sR := .workerRestart
  exact ⟨sR, Path.trans hStart (.cons hR (.nil _)), hst3, ha1, rfl⟩

theorem witness_crash_before_launch_rolls_back :
    ∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 4 ∧ s.agentStartedCount = 0 ∧
      s.claim.st = 4 := by
  have hp := Path.trans step_init_to_accepted step_accepted_to_claimPending
  let sCr : JointState := { sClaimPending with childRunning := false }
  have hCr : JointStep p2 sClaimPending sCr := .childCrash false rfl
  let sWR : JointState := { sCr with workerKnown := false, workerQueued := false, workerPendingOutcome := false }
  have hWR : JointStep p2 sCr sWR := .workerRestart
  have hTake := WorkerGuards.hostTakeOrder_spec p2 wgZero true 1 (by decide)
  have hQueue := WorkerGuards.hostQueueOrder_spec p2 { wgZero with takeAction := 2 } true false false false false
  let sQ : JointState := { sWR with workerKnown := true, workerQueued := true }
  have hQ : JointStep p2 sWR sQ := .workerQueueAccepted rfl hTake rfl hQueue rfl rfl
  have hPre := WorkerGuards.hostRunPrecheck_spec p2 wgZero true true
  let sSp : JointState := { sQ with workerQueued := false, childRunning := true }
  have hSp : JointStep p2 sQ sSp := .workerSpawnChild true rfl rfl hPre rfl
  let sRb : JointState := { sSp with claim := ⟨false, 4, 1, true⟩, ord := ⟨4, 1⟩, receipt := .failed, childRunning := false }
  have hRb : JointStep p2 sSp sRb := .childRollbackBound rfl rfl
    (by rw [ServerClaim.step_rollback]; simp [ServerClaim.Holder, p2, sSp, sQ, sWR, sCr, sClaimPending])
    (by rw [StartOrder.step_rollback]; simp [p2, sSp, sQ, sWR, sCr, sClaimPending])
  exact ⟨sRb, Path.trans hp (.cons hCr (.cons hWR (.cons hQ (.cons hSp (.cons hRb (.nil _)))))), rfl, rfl, rfl⟩

theorem witness_crash_after_launch_unresolved_and_supersede :
    ∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 4 ∧ s.receipt = .unresolved ∧
      s.agentStartedCount = 1 ∧ s.claim.st = 3 ∧ s.workerPendingOutcome = false := by
  have hp := Path.trans step_init_to_accepted step_accepted_to_claimPending
  let sL : JointState := { sClaimPending with receipt := .launching, agentStartedCount := 1 }
  have hL : JointStep p2 sClaimPending sL := .childLaunchAgent rfl rfl rfl ⟨rfl, by decide⟩
  let sUn : JointState := { sL with receipt := .unresolved, childRunning := false, workerPendingOutcome := true }
  have hUn : JointStep p2 sL sUn := .childRecoverUnresolved rfl (.inl rfl)
  let sSup : JointState := { sUn with claim := ⟨true, 3, 1, false⟩, ord := ⟨4, 1⟩ }
  have hSup : JointStep p2 sUn sSup := .supersedeByRelease
    (by rw [ServerClaim.step_release]; simp [ServerClaim.Holder, p2, sUn, sL, sClaimPending])
    (by simp [sUn, sL, sClaimPending]; rw [StartOrder.step_supersede]; simp [p2])
  have hInsp := WorkerGuards.hostSettleInspect_spec p2 wgZero true false false true
  let sEnd : JointState := { sSup with workerPendingOutcome := false }
  have hDrop : JointStep p2 sSup sEnd := .workerSettleDrop rfl hInsp rfl
  exact ⟨sEnd, Path.trans hp (.cons hL (.cons hUn (.cons hSup (.cons hDrop (.nil _))))), rfl, rfl, rfl, rfl, rfl⟩

theorem witness_pre_claim_fail_settle_retry :
    ∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 4 ∧ s.ord.bgen = 0 ∧
      s.workerPendingOutcome = false := by
  have hPre := WorkerGuards.hostRunPrecheck_spec p2 wgZero true true
  let sSp : JointState := { initJoint with ord := ⟨2, 0⟩, receipt := .prepared, workerKnown := true, childRunning := true }
  have hSp : JointStep p2 sAccepted sSp := .workerSpawnChild true rfl rfl hPre rfl
  let sF : JointState := { sSp with childRunning := false, workerPendingOutcome := true }
  have hF : JointStep p2 sSp sF := .childPreClaimFail rfl (.inl rfl)
  have hInsp := WorkerGuards.hostSettleInspect_spec p2 wgZero true false true false
  have hPost := WorkerGuards.hostSettleFailResult_spec p2 { wgZero with settleRead := 1 } true false
  let sEnd : JointState := { sF with ord := ⟨4, 0⟩, workerPendingOutcome := false }
  have hSet : JointStep p2 sF sEnd :=
    .workerSettleReportFail rfl hInsp rfl (by rw [StartOrder.step_fail]; rfl) hPost rfl
  exact ⟨sEnd, Path.trans step_init_to_accepted (.cons hSp (.cons hF (.cons hSet (.nil _)))), rfl, rfl, rfl⟩

theorem witness_sweep_expire_and_host_lost :
    (∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 6) ∧
    (∃ s, Path (JointStep p2) initJoint s ∧ s.ord.st = 4) := by
  constructor
  · have h1 : JointStep p2 initJoint { initJoint with ord := ⟨1, 0⟩ } :=
      .createOrder (by rw [StartOrder.step_create]; rfl) ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
    have h2 : JointStep p2 { initJoint with ord := ⟨1, 0⟩ } { initJoint with ord := ⟨6, 0⟩ } :=
      .sweepExpire (by rw [StartOrder.step_expire]; rfl)
    exact ⟨_, .cons h1 (.cons h2 (.nil _)), rfl⟩
  · have h2 : JointStep p2 sAccepted { sAccepted with ord := ⟨4, 0⟩ } :=
      .sweepHostLost (by rw [StartOrder.step_hostLost]; rfl)
    exact ⟨_, Path.trans step_init_to_accepted (.cons h2 (.nil _)), rfl⟩

/-! ## Negative controls -/

/-- Unguarded transition relation that drops the `LaunchReceipt` gate on restart,
allowing a restarted worker to launch a second executor for the same bound order. -/
inductive UnguardedStep (pm : Params) : JointState → JointState → Prop where
  | base {s s' : JointState} (h : JointStep pm s s') : UnguardedStep pm s s'
  | blindRelaunch {s : JointState}
      (hRun : s.childRunning = true) (hAcc : s.ord.st = 2) (hb : s.ord.bgen ≠ 0) :
      UnguardedStep pm s { s with agentStartedCount := s.agentStartedCount + 1 }

/-- Negative control 1: Without the `LaunchReceipt` gate preventing a second
launch on `workerRestart`, `UnguardedStep` reaches `agentStartedCount = 2` on
the same bound generation, violating `no_duplicate_executor_start`. -/
theorem neg_without_receipt_freeze_allows_double_start :
    ∃ s, Path (UnguardedStep p2) initJoint s ∧ s.ord.bgen = 1 ∧ s.agentStartedCount = 2 := by
  have lift : ∀ {a b}, Path (JointStep p2) a b → Path (UnguardedStep p2) a b := by
    intro a b h
    induction h with
    | nil _ => exact .nil _
    | cons hs _ ih => exact .cons (.base hs) ih
  have hp : Path (UnguardedStep p2) initJoint sClaimPending :=
    lift (Path.trans step_init_to_accepted step_accepted_to_claimPending)
  let sL1 : JointState := { sClaimPending with receipt := .launching, agentStartedCount := 1 }
  have h1 : UnguardedStep p2 sClaimPending sL1 := .base (.childLaunchAgent rfl rfl rfl ⟨rfl, by decide⟩)
  let sL2 : JointState := { sL1 with agentStartedCount := 2 }
  have h2 : UnguardedStep p2 sL1 sL2 := .blindRelaunch rfl rfl (by decide)
  exact ⟨sL2, Path.trans hp (.cons h1 (.cons h2 (.nil _))), rfl, rfl⟩

/-- Negative control 2: Calling `StartOrder.fail` on a bound order (`bgen ≠ 0`)
is refused by `StartOrder.step`, and `WorkerGuards.hostSettleInspect` drops the
pending outcome instead of calling `FailStartOrder`. -/
theorem neg_fail_on_bound_order_refused (pm : Params) (x : StartOrder.Ord) (hb : x.bgen ≠ 0) :
    step SO pm (StartOrder.enc x) ⟨"fail", [boolV true]⟩ = none ∧
    step WG pm (WorkerGuards.enc wgZero) ⟨"hostSettleInspect", [boolV true, boolV false, boolV true, boolV true]⟩ =
      some (WorkerGuards.enc { wgZero with settleRead := 0 }) := by
  constructor
  · rw [StartOrder.step_fail]; simp [hb]
  · exact WorkerGuards.hostSettleInspect_bound_drops pm wgZero false true

def audited : List Lean.Name := [
  ``joint_invariant,
  ``no_duplicate_executor_start,
  ``started_iff_unique_confirmed_claim,
  ``non_started_terminal_no_dangling_lease,
  ``every_reachable_order_converges,
  ``witness_happy_path_started,
  ``witness_worker_restart_replays_complete_no_double_start,
  ``witness_crash_before_launch_rolls_back,
  ``witness_crash_after_launch_unresolved_and_supersede,
  ``witness_pre_claim_fail_settle_retry,
  ``witness_sweep_expire_and_host_lost,
  ``neg_without_receipt_freeze_allows_double_start,
  ``neg_fail_on_bound_order_refused
]

end KanderFormal.Proofs.StartOrderWorkerProgress

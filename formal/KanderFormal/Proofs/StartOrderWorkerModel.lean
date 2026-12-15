import KanderFormal.Proofs.StartOrder
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.WorkerGuards
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.StartOrderWorkerProgress

open KanderFormal KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev SO := KanderFormal.Machines.StartOrder.startOrderMachine
abbrev SC := KanderFormal.Machines.ServerClaim.serverClaimMachine
abbrev WG := KanderFormal.Machines.WorkerGuards.workerGuardsMachine

inductive Path {α : Type} (R : α → α → Prop) : α → α → Prop where
  | nil (a : α) : Path R a a
  | cons {a b c : α} : R a b → Path R b c → Path R a c

theorem Path.trans {α : Type} {R : α → α → Prop} {a b c : α}
    (p1 : Path R a b) (p2 : Path R b c) : Path R a c := by
  induction p1 with | nil _ => exact p2 | cons h _ ih => exact .cons h (ih p2)

structure UserAuthorization where
  standaloneTakeoverApproved : Prop
  groupAuditApproved : Prop

structure ExternalTCB (pm : Params) (auth : UserAuthorization) (claimGen : Nat) where
  genHeadroom : claimGen + 1 ≤ pm "maxGen"
  standaloneTakeoverGranted : auth.standaloneTakeoverApproved

inductive ReceiptPhase where
  | absent | prepared | allocatingSession | sessionReady | claimPending
  | launching | promptAttempted | complete | failed | unresolved
  deriving DecidableEq, Repr

inductive Allocation where
  | none | allocating | ready
  deriving DecidableEq, Repr

inductive ReceiptCut where
  | absent | prepared | claimPending | launching | complete | failed | unresolved
  deriving DecidableEq, Repr

inductive ChildMode where
  | none | fresh | recovery
  deriving DecidableEq, Repr

inductive ExecRecordStatus where
  | absent | pending | confirmed | ended
  deriving DecidableEq, Repr

structure JointState where
  ord : StartOrder.Ord
  claim : ServerClaim.Cl
  execRecord : ExecRecordStatus
  inTaskGroup : Bool
  receipt : ReceiptCut
  allocation : Allocation := .none
  commandSent : Bool := false
  windowRecorded : Bool := false
  promptAttempted : Bool := false
  claimKeyFrozen : Bool
  receiptGen : Nat
  hostOnline : Bool
  orderExpired : Bool
  workerKnown : Bool
  workerQueued : Bool
  workerPendingOutcome : Bool
  workerOutcomeQueued : Bool
  workerOutcomeDue : Bool
  child : ChildMode
  agentStartedCount : Nat
  confirmedCount : Nat

def JointState.diskPhase (s : JointState) : ReceiptPhase :=
  match s.receipt with
  | .absent => .absent
  | .prepared => match s.allocation with
    | .none => .prepared
    | .allocating => .allocatingSession
    | .ready => .sessionReady
  | .claimPending => .claimPending
  | .launching => if s.promptAttempted then .promptAttempted else .launching
  | .complete => .complete
  | .failed => .failed
  | .unresolved => .unresolved

def initJoint : JointState where
  ord := ⟨0, 0⟩
  claim := ⟨false, 0, 0, false⟩
  execRecord := .absent
  inTaskGroup := false
  receipt := .absent
  claimKeyFrozen := false
  receiptGen := 0
  hostOnline := true
  orderExpired := false
  workerKnown := false
  workerQueued := false
  workerPendingOutcome := false
  workerOutcomeQueued := false
  workerOutcomeDue := false
  child := .none
  agentStartedCount := 0
  confirmedCount := 0

def wgZero : WorkerGuards.Wg := ⟨0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0⟩

inductive JointStep (pm : Params) (auth : UserAuthorization) : JointState → JointState → Prop where
  | createOrder {s : JointState} {ord' : StartOrder.Ord} (inGroup : Bool)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"create", []⟩ = some (StartOrder.enc ord'))
      (hClean : s.receipt = .absent ∧ s.claimKeyFrozen = false ∧ s.receiptGen = 0 ∧
        s.execRecord = .absent ∧ s.agentStartedCount = 0 ∧ s.confirmedCount = 0 ∧
        s.orderExpired = false ∧ s.workerKnown = false ∧ s.workerQueued = false ∧
        s.workerPendingOutcome = false ∧ s.workerOutcomeQueued = false ∧
        s.workerOutcomeDue = false ∧ s.child = .none) :
      JointStep pm auth s { s with ord := ord', inTaskGroup := inGroup }
  | clockAdvanceExpire {s : JointState}
      (hPend : s.ord.st = 1) :
      JointStep pm auth s { s with orderExpired := true }
  | hostHeartbeatLost {s : JointState} :
      JointStep pm auth s { s with hostOnline := false }
  | hostHeartbeatResume {s : JointState} :
      JointStep pm auth s { s with hostOnline := true }
  | workerAcceptAndQueue {s : JointState} {ord' : StartOrder.Ord} {wg1 wg2 : WorkerGuards.Wg}
      (hTake : step WG pm (WorkerGuards.enc wgZero) ⟨"hostTakeOrder", [boolV true, enumV 0]⟩ = some (WorkerGuards.enc wg1))
      (hTakeAct : wg1.takeAction = 1)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"accept", [boolV true]⟩ = some (StartOrder.enc ord'))
      (hQueue : step WG pm (WorkerGuards.enc wg1) ⟨"hostQueueOrder",
        [boolV true, boolV false, boolV s.workerPendingOutcome, boolV s.workerOutcomeQueued, boolV s.workerOutcomeDue]⟩ =
        some (WorkerGuards.enc wg2))
      (hQueueAct : wg2.queueAction = 1)
      (hNotKnown : s.workerKnown = false) :
      JointStep pm auth s { s with ord := ord', hostOnline := true, workerKnown := true, workerQueued := true }
  | workerQueueAccepted {s : JointState} {wg1 wg2 : WorkerGuards.Wg}
      (hAcc : s.ord.st = 2)
      (hTake : step WG pm (WorkerGuards.enc wgZero) ⟨"hostTakeOrder", [boolV true, enumV 1]⟩ = some (WorkerGuards.enc wg1))
      (hTakeAct : wg1.takeAction = 2)
      (hQueue : step WG pm (WorkerGuards.enc wg1) ⟨"hostQueueOrder",
        [boolV true, boolV false, boolV s.workerPendingOutcome, boolV s.workerOutcomeQueued, boolV s.workerOutcomeDue]⟩ =
        some (WorkerGuards.enc wg2))
      (hQueueAct : wg2.queueAction = 1)
      (hNotKnown : s.workerKnown = false) :
      JointStep pm auth s { s with hostOnline := true, workerKnown := true, workerQueued := true }
  | workerRunPrecheckAbort {s : JointState} {wg1 : WorkerGuards.Wg}
      (hQueued : s.workerQueued = true)
      (hNotAcc : s.ord.st ≠ 2)
      (hPre : step WG pm (WorkerGuards.enc wgZero) ⟨"hostRunPrecheck", [boolV true, boolV false]⟩ = some (WorkerGuards.enc wg1))
      (hAbort : wg1.runAction = 1) :
      JointStep pm auth s { s with workerQueued := false }
  | workerSpawnChild {s : JointState} {wg1 : WorkerGuards.Wg} (readOk : Bool)
      (hQueued : s.workerQueued = true)
      (hNoChild : s.child = .none)
      (hPre : step WG pm (WorkerGuards.enc wgZero) ⟨"hostRunPrecheck", [boolV readOk, boolV (decide (s.ord.st = 2))]⟩ = some (WorkerGuards.enc wg1))
      (hProc : wg1.runAction = 0) :
      JointStep pm auth s { s with
        workerQueued := false,
        allocation := if s.receipt = .failed ∧ s.ord.bgen = 0 then .none else s.allocation,
        child := match s.receipt with
          | .absent => .fresh
          | .failed => if s.ord.bgen = 0 then .fresh else .recovery
          | _ => .recovery,
        receipt := match s.receipt with
          | .absent => .prepared
          | .failed => if s.ord.bgen = 0 then .prepared else .failed
          | r => r }
  | childPreClaimFail {s : JointState}
      (hFresh : s.child = .fresh)
      (hKnown : s.workerKnown = true)
      (hUnbound : s.ord.bgen = 0)
      (hRec : s.receipt = .prepared ∨ s.receipt = .claimPending ∨ s.receipt = .failed) :
      JointStep pm auth s { s with
        receipt := .failed,
        child := .none,
        workerPendingOutcome := true,
        workerOutcomeQueued := true,
        workerOutcomeDue := false }
  | childBeginAllocate {s : JointState} (hFresh : s.child = .fresh)
      (hRec : s.receipt = .prepared) (hIdle : s.allocation = .none) :
      JointStep pm auth s { s with allocation := .allocating }
  | childSessionReady {s : JointState} (hFresh : s.child = .fresh)
      (hRec : s.receipt = .prepared) (hAlloc : s.allocation = .allocating) :
      JointStep pm auth s { s with allocation := .ready }
  | childFreezeClaimRequest {s : JointState}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .prepared)
      (hReady : s.allocation ≠ .allocating)
      (hUnbound : s.ord.bgen = 0) :
      JointStep pm auth s { s with receipt := .claimPending, claimKeyFrozen := true }
  | childClaimBindOnServer {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .claimPending)
      (hFrozen : s.claimKeyFrozen = true)
      (hUnbound : s.ord.bgen = 0)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"claim", [boolV true, boolV true, natV cl'.gen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with
        claim := cl', ord := ord', execRecord := .pending, receiptGen := cl'.gen }
  | childSaveLaunchingReceipt {s : JointState}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .claimPending)
      (hOrdAcc : s.ord.st = 2)
      (hBound : s.ord.bgen = s.receiptGen ∧ s.receiptGen ≠ 0) :
      JointStep pm auth s { s with receipt := .launching }
  | childRecordWindow {s : JointState} (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching) (hNew : s.windowRecorded = false) :
      JointStep pm auth s { s with windowRecorded := true }
  | childSaveSent {s : JointState} (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching) (hNotStarted : s.agentStartedCount = 0) (hPending : s.commandSent = false) :
      JointStep pm auth s { s with commandSent := true }
  | childPromptAttempted {s : JointState} (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching) (hSent : s.commandSent = true)
      (hRunning : s.agentStartedCount = 1) (hFirst : s.promptAttempted = false) :
      JointStep pm auth s { s with promptAttempted := true }
  | childStartAgentProcess {s : JointState}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching)
      (hOrdAcc : s.ord.st = 2)
      (hBound : s.ord.bgen = s.receiptGen ∧ s.receiptGen ≠ 0)
      (hSent : s.commandSent = true) (hNotYet : s.agentStartedCount = 0) :
      JointStep pm auth s { s with agentStartedCount := s.agentStartedCount + 1 }
  | childConfirmOnServer {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching)
      (hStarted : s.agentStartedCount = 1)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"write", [natV s.receiptGen, natV s.receiptGen, boolV false]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"confirm", [natV s.receiptGen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with
        claim := cl', ord := ord', execRecord := .confirmed, confirmedCount := s.confirmedCount + 1 }
  | childSaveCompleteReceipt {s : JointState}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching)
      (hStarted : s.ord.st = 3) :
      JointStep pm auth s { s with receipt := .complete, child := .none }
  | childCompleteSaveFail {s : JointState}
      (hFresh : s.child = .fresh)
      (hRec : s.receipt = .launching)
      (hStarted : s.ord.st = 3) :
      JointStep pm auth s { s with
        child := .none,
        workerPendingOutcome := s.workerKnown,
        workerOutcomeQueued := s.workerKnown,
        workerOutcomeDue := false }
  | childRollbackUnlaunched {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hChild : s.child = .fresh ∨ s.child = .recovery)
      (hRec : s.receipt = .claimPending ∨ (s.receipt = .launching ∧ s.commandSent = false ∧ s.windowRecorded = false))
      (hBound : s.ord.bgen ≠ 0)
      (hNoExec : s.agentStartedCount = 0)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"rollback", [natV s.receiptGen, natV s.receiptGen]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"rollback", [natV s.receiptGen]⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with
        claim := cl', ord := ord', execRecord := .ended, receipt := .failed, child := .none }
  | childRecoverCompleteReplay {s : JointState}
      (hRecov : s.child = .recovery)
      (hRec : s.receipt = .complete) :
      JointStep pm auth s { s with
        child := .none,
        workerPendingOutcome := s.workerKnown,
        workerOutcomeQueued := s.workerKnown,
        workerOutcomeDue := false }
  | childRecoverUnresolved {s : JointState}
      (hRecov : s.child = .recovery)
      (hRec : (s.receipt = .launching ∧ (s.commandSent = true ∨ s.windowRecorded = true)) ∨ s.receipt = .unresolved) :
      JointStep pm auth s { s with
        receipt := .unresolved,
        child := .none,
        workerPendingOutcome := s.workerKnown,
        workerOutcomeQueued := s.workerKnown,
        workerOutcomeDue := false }
  | childCrash {s : JointState} (observedExit : Bool)
      (hRun : s.child ≠ .none)
      (hObs : observedExit = true → s.workerKnown = true) :
      JointStep pm auth s { s with
        child := .none,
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
      JointStep pm auth s { s with workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerBackoffElapsed {s : JointState}
      (hOut : s.workerPendingOutcome = true)
      (hNotQ : s.workerOutcomeQueued = false) :
      JointStep pm auth s { s with workerOutcomeDue := true }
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
      JointStep pm auth s { s with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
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
      JointStep pm auth s { s with
        ord := ord', workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerSettleDrop {s : JointState} {wg1 : WorkerGuards.Wg}
      (hOut : s.workerPendingOutcome = true)
      (hOutQ : s.workerOutcomeQueued = true)
      (hInsp : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc wg1))
      (hDrop : wg1.settleRead = 0) :
      JointStep pm auth s { s with
        workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerForgetFinished {s : JointState}
      (hTerm : s.ord.st = 3 ∨ s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
      JointStep pm auth s { s with
        workerKnown := false, workerPendingOutcome := false,
        workerOutcomeQueued := false, workerOutcomeDue := false }
  | workerRestart {s : JointState} :
      JointStep pm auth s { s with
        workerKnown := false, workerQueued := false,
        workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  | sweepExpire {s : JointState} {ord' : StartOrder.Ord}
      (hExp : s.orderExpired = true)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"expire", [boolV true]⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with ord := ord' }
  | sweepHostLost {s : JointState} {ord' : StartOrder.Ord}
      (hOff : s.hostOnline = false)
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"hostLost", [boolV true]⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with ord := ord' }
  | cancelOrder {s : JointState} {ord' : StartOrder.Ord}
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"cancel", []⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with ord := ord' }
  | preemptByOtherClaim {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl'))
      (hOrd : step SO pm (StartOrder.enc s.ord) ⟨"preempt", []⟩ = some (StartOrder.enc ord')) :
      JointStep pm auth s { s with claim := cl', ord := ord', execRecord := .pending }
  | leaseExpire {s : JointState} {cl' : ServerClaim.Cl}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"expire", []⟩ = some (ServerClaim.enc cl')) :
      JointStep pm auth s { s with claim := cl' }
  | supersedeByRelease {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (stoppedObserved : Bool) (hStopped : stoppedObserved = true)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"release", [natV s.claim.gen, natV s.claim.gen]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm auth s { s with claim := cl', ord := ord', execRecord := .ended }
  | supersedeByLeave {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"leave", [natV s.claim.gen, natV s.claim.gen, boolV false]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm auth s { s with claim := cl', ord := ord', execRecord := .ended }
  | supersedeByTakeover {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hAuth : auth.standaloneTakeoverApproved)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"takeover", [natV s.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm auth s { s with claim := cl', ord := ord', execRecord := .ended }
  | supersedeByAudit {s : JointState} {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
      (hAuth : auth.groupAuditApproved)
      (hGroup : s.inTaskGroup = true)
      (hNotPending : s.execRecord ≠ .pending)
      (hCl : step SC pm (ServerClaim.enc s.claim) ⟨"audit", [natV s.claim.gen, boolV true]⟩ = some (ServerClaim.enc cl'))
      (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
          step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
        else ord' = s.ord) :
      JointStep pm auth s { s with claim := cl', ord := ord', execRecord := .ended }

structure JointInv (pm : Params) (s : JointState) : Prop where
  ordReach : Reachable SO pm (StartOrder.enc s.ord)
  claimReach : Reachable SC pm (ServerClaim.enc s.claim)
  bgenLeClaimGen : s.ord.bgen ≤ s.claim.gen
  receiptGenMatch : s.receiptGen = s.ord.bgen
  pendingOutcomeKnown : s.workerPendingOutcome = true → s.workerKnown = true
  unboundReceipt : s.ord.bgen = 0 →
    (s.receipt = .absent ∨ s.receipt = .prepared ∨ s.receipt = .claimPending ∨ s.receipt = .failed) ∧
    s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  boundReceiptNotPrep : s.ord.bgen ≠ 0 →
    s.receipt ≠ .absent ∧ s.receipt ≠ .prepared
  claimPendingFacts : s.receipt = .claimPending →
    s.ord.st ≠ 3 ∧ s.agentStartedCount = 0 ∧ s.confirmedCount = 0
  launchingFacts : s.receipt = .launching →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount ≤ 1 ∧
    ((s.ord.st = 3 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 1) ∨
     (s.ord.st ≠ 3 ∧ s.confirmedCount = 0))
  unresolvedFacts : s.receipt = .unresolved →
    s.ord.bgen ≠ 0 ∧ s.agentStartedCount ≤ 1 ∧
    ((s.ord.st = 3 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 1) ∨
     (s.ord.st ≠ 3 ∧ s.confirmedCount = 0))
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

private theorem ord_conforms_props {pm : Params} {ord : StartOrder.Ord}
    (hr : Reachable SO pm (StartOrder.enc ord)) :
    ord.st < 7 ∧ ord.bgen ≤ pm "maxGen" ∧ StartOrder.Props ord := by
  obtain ⟨hc, hp⟩ := StartOrder.reachable_inv hr
  obtain ⟨y, hy, hst, hbg⟩ := StartOrder.shape hc
  obtain rfl := StartOrder.enc_inj hy
  exact ⟨hst, hbg, hp ord rfl⟩

private theorem inv_meta_only {pm : Params} {s : JointState}
    (hi : JointInv pm s) (ho oe wk wq wpo woq wod : Bool) (cm : ChildMode)
    (hPK : wpo = true → wk = true) :
    JointInv pm { s with
      hostOnline := ho, orderExpired := oe, workerKnown := wk, workerQueued := wq,
      workerPendingOutcome := wpo, workerOutcomeQueued := woq, workerOutcomeDue := wod, child := cm } := by
  preserve_inv { hi with pendingOutcomeKnown := hPK }

private theorem inv_on_unbound_terminal {pm : Params} {s : JointState}
    (hi : JointInv pm s) {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
    {er : ExecRecordStatus} {wpo woq wod : Bool}
    (hClR : Reachable SC pm (ServerClaim.enc cl'))
    (hOrdR : Reachable SO pm (StartOrder.enc ord'))
    (hb0 : s.ord.bgen = 0) (hOrdB : ord'.bgen = 0)
    (hOrdNot2 : ord'.st ≠ 2) (hOrdNot3 : ord'.st ≠ 3)
    (hPK : wpo = true → s.workerKnown = true) :
    JointInv pm { s with
      claim := cl', ord := ord', execRecord := er,
      workerPendingOutcome := wpo, workerOutcomeQueued := woq, workerOutcomeDue := wod } := by
  obtain ⟨-, ha0, hc0⟩ := hi.unboundReceipt hb0
  preserve_inv { hi with
    ordReach := hOrdR, claimReach := hClR,
    bgenLeClaimGen := (by rw [hOrdB]; exact Nat.zero_le _),
    receiptGenMatch := (by rw [hOrdB, ← hb0, hi.receiptGenMatch]),
    pendingOutcomeKnown := hPK, unboundReceipt := (fun _ => hi.unboundReceipt hb0),
    boundReceiptNotPrep := (fun hne => by simp [hOrdB] at hne),
    claimPendingFacts := (fun _ => ⟨hOrdNot3, ha0, hc0⟩),
    launchingFacts := (fun h => absurd hb0 (hi.launchingFacts h).1),
    unresolvedFacts := (fun h => absurd hb0 (hi.unresolvedFacts h).1),
    completeFacts := (fun h => absurd hb0 (hi.completeFacts h).2.1),
    failedReceiptFacts := (fun h => ⟨hOrdNot3, (hi.failedReceiptFacts h).2⟩),
    startedIffConfirmed := (by simp [hOrdNot3, hc0]),
    acceptedBoundActive := (fun h2 => absurd h2 hOrdNot2),
    nonStartedNoDangling := (fun _ ⟨hne, _, _⟩ => hne hOrdB) }

private theorem inv_on_supersede {pm : Params} {s : JointState}
    (hi : JointInv pm s) {cl' : ServerClaim.Cl} {ord' : StartOrder.Ord}
    (hClR : Reachable SC pm (ServerClaim.enc cl'))
    (hGenGe : s.claim.gen ≤ cl'.gen)
    (hNoMatchDangling : ¬(s.ord.bgen ≠ 0 ∧ cl'.st = 2 ∧ cl'.gen = s.ord.bgen))
    (hOrd : if s.ord.st = 2 ∧ s.ord.bgen = s.claim.gen ∧ s.ord.bgen ≠ 0 then
        step SO pm (StartOrder.enc s.ord) ⟨"supersede", [natV s.claim.gen]⟩ = some (StartOrder.enc ord')
      else ord' = s.ord) :
    JointInv pm { s with claim := cl', ord := ord', execRecord := .ended } := by
  split at hOrd
  · rename_i hMatch; have hOrd' := hOrd
    unpack_step StartOrder.step_supersede using StartOrder.enc_inj at hOrd
    have hNot3 : s.ord.st ≠ 3 := by omega
    have hc0' : s.confirmedCount ≠ 1 := fun hc1 => hNot3 (hi.startedIffConfirmed.mpr hc1)
    preserve_inv { hi with
      ordReach := .step _ hi.ordReach hOrd', claimReach := hClR,
      bgenLeClaimGen := (by have := hi.bgenLeClaimGen; dsimp only; omega),
      unboundReceipt := (fun h0 => absurd h0 hMatch.2.2),
      claimPendingFacts := (fun h => by obtain ⟨-, h2, h3⟩ := hi.claimPendingFacts h; exact ⟨by simp, h2, h3⟩),
      launchingFacts := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.launchingFacts h; rcases h3 with ⟨hSt, _⟩ | ⟨-, h0⟩; exact absurd hSt hNot3; exact ⟨h1, h2, .inr ⟨by simp, h0⟩⟩),
      unresolvedFacts := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.unresolvedFacts h; rcases h3 with ⟨hSt, _⟩ | ⟨-, h0⟩; exact absurd hSt hNot3; exact ⟨h1, h2, .inr ⟨by simp, h0⟩⟩),
      completeFacts := (fun h => absurd (hi.completeFacts h).1 hNot3),
      failedReceiptFacts := (fun h => ⟨by simp, (hi.failedReceiptFacts h).2⟩),
      startedIffConfirmed := (by simp [hc0']), acceptedBoundActive := (by simp),
      nonStartedNoDangling := (fun _ hD => hNoMatchDangling hD) }
  · rename_i hMatch; subst hOrd
    preserve_inv { hi with
      claimReach := hClR, bgenLeClaimGen := (by have := hi.bgenLeClaimGen; dsimp only; omega),
      acceptedBoundActive := (fun h2 hne => by obtain ⟨-, hg, -⟩ := hi.acceptedBoundActive h2 hne; exact absurd ⟨h2, hg.symm, hne⟩ hMatch),
      nonStartedNoDangling := (fun _ hD => hNoMatchDangling hD) }

theorem step_joint_inv {pm : Params} {auth : UserAuthorization} {s s' : JointState}
    (hi : JointInv pm s) (hs : JointStep pm auth s s') : JointInv pm s' := by
  obtain ⟨-, -, hOrdProps⟩ := ord_conforms_props hi.ordReach
  cases hs with
  | createOrder _ hOrd hClean =>
    obtain ⟨hR, -, hRG, -, hA, hCf, -, -, -, hWPO, -, -, -⟩ := hClean
    have hOrd' := hOrd; unpack_step StartOrder.step_create using StartOrder.enc_inj at hOrd with hSt0
    have hb0 : s.ord.bgen = 0 := hOrdProps.noneUnbound hSt0
    preserve_inv { hi with
      ordReach := .step _ hi.ordReach hOrd', bgenLeClaimGen := (by simp [hb0]),
      receiptGenMatch := (by simp [hb0, hRG]), pendingOutcomeKnown := (by simp [hWPO]),
      unboundReceipt := (fun _ => ⟨.inl hR, hA, hCf⟩), boundReceiptNotPrep := (by simp [hb0]),
      claimPendingFacts := (by simp [hR]), launchingFacts := (by simp [hR]),
      unresolvedFacts := (by simp [hR]), completeFacts := (by simp [hR]), failedReceiptFacts := (by simp [hR]),
      startedIffConfirmed := (by simp [hCf]), acceptedBoundActive := (by simp), nonStartedNoDangling := (by simp) }
  | clockAdvanceExpire _ | hostHeartbeatLost | hostHeartbeatResume
  | workerRunPrecheckAbort _ _ _ _ | workerSettleTransientFail _ _ _
  | workerBackoffElapsed _ _ => exact inv_meta_only hi _ _ _ _ _ _ _ _ hi.pendingOutcomeKnown
  | workerQueueAccepted _ _ _ _ _ _ => exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun _ => rfl)
  | workerAcceptAndQueue _ _ hOrd _ _ _ =>
    have hOrd' := hOrd; unpack_step StartOrder.step_accept using StartOrder.enc_inj at hOrd with hCond
    have hb0 : s.ord.bgen = 0 := hOrdProps.pendingUnbound hCond.1
    obtain ⟨-, ha0, hcf⟩ := hi.unboundReceipt hb0
    preserve_inv { hi with
      ordReach := .step _ hi.ordReach hOrd', pendingOutcomeKnown := (fun _ => rfl),
      claimPendingFacts := (fun _ => ⟨by simp, ha0, hcf⟩),
      launchingFacts := (fun h => absurd hb0 (hi.launchingFacts h).1),
      unresolvedFacts := (fun h => absurd hb0 (hi.unresolvedFacts h).1),
      completeFacts := (fun h => absurd hb0 (hi.completeFacts h).2.1),
      failedReceiptFacts := (fun h => ⟨by simp, (hi.failedReceiptFacts h).2⟩),
      startedIffConfirmed := (by simp [hcf]), acceptedBoundActive := (fun _ hne => absurd hb0 hne),
      nonStartedNoDangling := (by simp) }
  | workerSpawnChild _ _ _ _ _ =>
    preserve_inv { hi with
      unboundReceipt := (fun h0 => by
        dsimp only at h0
        obtain ⟨hr, ha, hc⟩ := hi.unboundReceipt h0
        refine ⟨?_, ha, hc⟩
        rcases hr with h | h | h | h <;> simp [h, h0]),
      boundReceiptNotPrep := (fun hne => by obtain ⟨hn1, hn2⟩ := hi.boundReceiptNotPrep hne; cases hsr : s.receipt <;> simp [hne, hsr] at hn1 hn2 ⊢),
      claimPendingFacts := (by cases hsr : s.receipt <;> simp; exact hi.claimPendingFacts hsr; by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]),
      launchingFacts := (by cases hsr : s.receipt <;> simp; exact hi.launchingFacts hsr; by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]),
      unresolvedFacts := (by cases hsr : s.receipt <;> simp; by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]; exact hi.unresolvedFacts hsr),
      completeFacts := (by cases hsr : s.receipt <;> simp; exact hi.completeFacts hsr; by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]),
      failedReceiptFacts := (by cases hsr : s.receipt <;> simp; by_cases hb0 : s.ord.bgen = 0 <;> simp [hb0]; exact hi.failedReceiptFacts hsr) }
  | childBeginAllocate | childSessionReady | childRecordWindow | childSaveSent | childPromptAttempted => preserve_inv hi
  | childPreClaimFail _ hKnown hUnbound _ =>
    obtain ⟨-, ha0, hc0⟩ := hi.unboundReceipt hUnbound
    have hNot3 : s.ord.st ≠ 3 := fun h3 => by have := hi.startedIffConfirmed.mp h3; omega
    preserve_inv { hi with
      pendingOutcomeKnown := (fun _ => hKnown), unboundReceipt := (fun _ => ⟨.inr (.inr (.inr rfl)), ha0, hc0⟩),
      boundReceiptNotPrep := (fun hne => absurd hUnbound hne), claimPendingFacts := (by simp),
      launchingFacts := (by simp), unresolvedFacts := (by simp), completeFacts := (by simp),
      failedReceiptFacts := (fun _ => ⟨hNot3, ha0, hc0⟩) }
  | childFreezeClaimRequest _ _ _ hUnbound =>
    obtain ⟨-, ha0, hc0⟩ := hi.unboundReceipt hUnbound
    have hNot3 : s.ord.st ≠ 3 := fun h3 => by have := hi.startedIffConfirmed.mp h3; omega
    preserve_inv { hi with
      unboundReceipt := (fun _ => ⟨.inr (.inr (.inl rfl)), ha0, hc0⟩), boundReceiptNotPrep := (fun hne => absurd hUnbound hne),
      claimPendingFacts := (fun _ => ⟨hNot3, ha0, hc0⟩), launchingFacts := (by simp),
      unresolvedFacts := (by simp), completeFacts := (by simp), failedReceiptFacts := (by simp) }
  | childClaimBindOnServer _ hRec _ hUnbound hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    unpack_step (ServerClaim.step_claim pm s.claim true) using ServerClaim.enc_inj at hCl
    unpack_step (StartOrder.step_claim pm s.ord true true (s.claim.gen + 1)) using StartOrder.enc_inj at hOrd
    obtain ⟨-, ha0, hc0⟩ := hi.unboundReceipt hUnbound
    preserve_inv { hi with
      ordReach := .step _ hi.ordReach hOrd', claimReach := .step _ hi.claimReach hCl',
      bgenLeClaimGen := Nat.le_refl _, receiptGenMatch := rfl, unboundReceipt := (by simp),
      boundReceiptNotPrep := (by simp [hRec]), claimPendingFacts := (fun _ => ⟨by simp, ha0, hc0⟩),
      launchingFacts := (by simp [hRec]), unresolvedFacts := (by simp [hRec]),
      completeFacts := (by simp [hRec]), failedReceiptFacts := (by simp [hRec]),
      startedIffConfirmed := (by simp [hc0]), acceptedBoundActive := (fun _ _ => ⟨rfl, rfl, rfl⟩),
      nonStartedNoDangling := (by simp) }
  | childSaveLaunchingReceipt _ hRec _ hBound =>
    obtain ⟨hNotSt, ha0, hc0⟩ := hi.claimPendingFacts hRec
    have hbgNe : s.ord.bgen ≠ 0 := by omega
    preserve_inv { hi with
      unboundReceipt := (fun h0 => absurd h0 hbgNe), boundReceiptNotPrep := (by simp),
      claimPendingFacts := (by simp), launchingFacts := (fun _ => ⟨hbgNe, by simp [ha0], .inr ⟨hNotSt, hc0⟩⟩),
      unresolvedFacts := (by simp), completeFacts := (by simp), failedReceiptFacts := (by simp) }
  | childStartAgentProcess _ hRec hOrdAcc _ _ hNotYet =>
    obtain ⟨hbgNe, _, hConf⟩ := hi.launchingFacts hRec
    have hNotSt : s.ord.st ≠ 3 := by omega
    have hc0 : s.confirmedCount = 0 := by rcases hConf with ⟨h3, _⟩ | ⟨_, h0⟩; exact absurd h3 hNotSt; exact h0
    preserve_inv { hi with
      unboundReceipt := (fun h0 => absurd h0 hbgNe), boundReceiptNotPrep := (by simp [hRec]),
      claimPendingFacts := (by simp [hRec]), launchingFacts := (fun _ => ⟨hbgNe, by simp [hNotYet], .inr ⟨hNotSt, hc0⟩⟩),
      unresolvedFacts := (by simp [hRec]), completeFacts := (by simp [hRec]), failedReceiptFacts := (by simp [hRec]) }
  | childConfirmOnServer _ hRec hStarted hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    obtain ⟨hbgNe, _, hConf⟩ := hi.launchingFacts hRec
    unpack_step (StartOrder.step_confirm pm s.ord s.receiptGen) using StartOrder.enc_inj at hOrd with hOrdC
    have hNotSt : s.ord.st ≠ 3 := by have := hOrdC.2.1; omega
    have hc0 : s.confirmedCount = 0 := by rcases hConf with ⟨h3, _⟩ | ⟨_, h0⟩; exact absurd h3 hNotSt; exact h0
    unpack_step (ServerClaim.step_write pm s.claim s.receiptGen s.receiptGen false) using ServerClaim.enc_inj at hCl
    preserve_inv { hi with
      ordReach := .step _ hi.ordReach hOrd', claimReach := .step _ hi.claimReach hCl',
      unboundReceipt := (fun h0 => absurd h0 hbgNe), boundReceiptNotPrep := (by simp [hRec]),
      claimPendingFacts := (by simp [hRec]), launchingFacts := (fun _ => ⟨hbgNe, by omega, .inl ⟨rfl, hStarted, by simp [hc0]⟩⟩),
      unresolvedFacts := (by simp [hRec]), completeFacts := (by simp [hRec]), failedReceiptFacts := (by simp [hRec]),
      startedIffConfirmed := (by simp [hc0]), acceptedBoundActive := (by simp), nonStartedNoDangling := (by simp) }
  | childSaveCompleteReceipt _ hRec hStarted =>
    obtain ⟨hbgNe, _, hConf⟩ := hi.launchingFacts hRec
    obtain ⟨-, ha1, hc1⟩ := hConf.resolve_right (fun ⟨hn, _⟩ => hn hStarted)
    preserve_inv { hi with
      unboundReceipt := (fun h0 => absurd h0 hbgNe), boundReceiptNotPrep := (by simp),
      claimPendingFacts := (by simp), launchingFacts := (by simp), unresolvedFacts := (by simp),
      completeFacts := (fun _ => ⟨hStarted, hbgNe, ha1, hc1⟩), failedReceiptFacts := (by simp) }
  | childCompleteSaveFail _ _ _ | childRecoverCompleteReplay _ _ => exact inv_meta_only hi _ _ _ _ _ _ _ _ id
  | childRollbackUnlaunched _ hChild hBound hNoExec hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    unpack_step (ServerClaim.step_rollback pm s.claim s.receiptGen s.receiptGen) using ServerClaim.enc_inj at hCl
    unpack_step (StartOrder.step_rollback pm s.ord s.receiptGen) using StartOrder.enc_inj at hOrd with hOrdC
    have hNot3 : s.ord.st ≠ 3 := by have := hOrdC.2.1; omega
    have hc0 : s.confirmedCount = 0 := by
      rcases hChild with hCP | ⟨hL, _⟩
      · exact (hi.claimPendingFacts hCP).2.2
      · rcases (hi.launchingFacts hL).2.2 with ⟨h3, _⟩ | ⟨_, h0⟩; exact absurd h3 hNot3; exact h0
    preserve_inv { hi with
      ordReach := .step _ hi.ordReach hOrd', claimReach := .step _ hi.claimReach hCl',
      unboundReceipt := (fun h0 => absurd h0 hBound), boundReceiptNotPrep := (by simp),
      claimPendingFacts := (by simp), launchingFacts := (by simp), unresolvedFacts := (by simp),
      completeFacts := (by simp), failedReceiptFacts := (fun _ => ⟨by simp, hNoExec, hc0⟩),
      startedIffConfirmed := (by simp [hc0]), acceptedBoundActive := (by simp), nonStartedNoDangling := (by simp) }
  | childRecoverUnresolved _ hRec =>
    have hUnres : s.ord.bgen ≠ 0 ∧ s.agentStartedCount ≤ 1 ∧
        ((s.ord.st = 3 ∧ s.agentStartedCount = 1 ∧ s.confirmedCount = 1) ∨ (s.ord.st ≠ 3 ∧ s.confirmedCount = 0)) := by
      rcases hRec with ⟨hL, _⟩ | hU; exact hi.launchingFacts hL; exact hi.unresolvedFacts hU
    preserve_inv { hi with
      pendingOutcomeKnown := id, unboundReceipt := (fun h0 => absurd h0 hUnres.1),
      boundReceiptNotPrep := (by simp), claimPendingFacts := (by simp), launchingFacts := (by simp),
      unresolvedFacts := (fun _ => hUnres), completeFacts := (by simp), failedReceiptFacts := (by simp) }
  | childCrash obs _ hObs =>
    exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun h => by cases obs; exact hi.pendingOutcomeKnown (by simpa using h); exact hObs rfl)
  | workerRequeueReport _ hKnown _ _ _ _ _ => exact inv_meta_only hi _ _ _ _ _ _ _ _ (fun _ => hKnown)
  | workerSettleReportFail _ _ _ _ hOrd _ _ =>
    have hOrd' := hOrd; unpack_step StartOrder.step_fail using StartOrder.enc_inj at hOrd with hC
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hC.2.1 hC.2.1 (by simp) (by simp) (by simp)
  | workerSettleDrop _ _ _ _ | workerForgetFinished _ | workerRestart => exact inv_meta_only hi _ _ _ _ _ _ _ _ (by simp)
  | sweepExpire _ hOrd =>
    have hOrd' := hOrd; unpack_step StartOrder.step_expire using StartOrder.enc_inj at hOrd with hC
    have hb0 := hOrdProps.pendingUnbound hC.1
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hb0 hb0 (by simp) (by simp) hi.pendingOutcomeKnown
  | sweepHostLost _ hOrd =>
    have hOrd' := hOrd; unpack_step StartOrder.step_hostLost using StartOrder.enc_inj at hOrd with hC
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hC.2.1 hC.2.1 (by simp) (by simp) hi.pendingOutcomeKnown
  | cancelOrder hOrd =>
    have hOrd' := hOrd; unpack_step StartOrder.step_cancel using StartOrder.enc_inj at hOrd with hC
    have hb0 : s.ord.bgen = 0 := hC.elim hOrdProps.pendingUnbound And.right
    exact inv_on_unbound_terminal hi hi.claimReach (.step _ hi.ordReach hOrd') hb0 hb0 (by simp) (by simp) hi.pendingOutcomeKnown
  | preemptByOtherClaim hCl hOrd =>
    have hCl' := hCl; have hOrd' := hOrd
    unpack_step (ServerClaim.step_claim pm s.claim true) using ServerClaim.enc_inj at hCl
    unpack_step StartOrder.step_preempt using StartOrder.enc_inj at hOrd with hC
    exact inv_on_unbound_terminal hi (.step _ hi.claimReach hCl') (.step _ hi.ordReach hOrd') hC.2 hC.2 (by simp) (by simp) hi.pendingOutcomeKnown
  | leaseExpire hCl =>
    have hCl' := hCl; unpack_step ServerClaim.step_expire using ServerClaim.enc_inj at hCl
    preserve_inv { hi with claimReach := .step _ hi.claimReach hCl' }
  | supersedeByRelease _ _ hCl hOrd =>
    have hCl' := hCl; unpack_step (ServerClaim.step_release pm s.claim s.claim.gen s.claim.gen) using ServerClaim.enc_inj at hCl
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (Nat.le_refl _) (by rintro ⟨_, h2, _⟩; simp at h2) hOrd
  | supersedeByLeave hCl hOrd =>
    have hCl' := hCl; unpack_step (ServerClaim.step_leave pm s.claim s.claim.gen s.claim.gen false) using ServerClaim.enc_inj at hCl
    have hNe2 : (if s.claim.st = 0 then 0 else 4) ≠ 2 := by split <;> decide
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (Nat.le_refl _) (by rintro ⟨_, h2, _⟩; exact hNe2 h2) hOrd
  | supersedeByTakeover _ hCl hOrd =>
    have hCl' := hCl; unpack_step (ServerClaim.step_takeover pm s.claim s.claim.gen 0 0 true false) using ServerClaim.enc_inj at hCl
    have hGenNe : s.claim.gen + 1 ≠ s.ord.bgen := by have := hi.bgenLeClaimGen; omega
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (by dsimp only; omega) (by rintro ⟨_, _, hg⟩; exact hGenNe hg) hOrd
  | supersedeByAudit _ _ _ hCl hOrd =>
    have hCl' := hCl; unpack_step (ServerClaim.step_audit pm s.claim s.claim.gen true) using ServerClaim.enc_inj at hCl
    exact inv_on_supersede hi (.step _ hi.claimReach hCl') (by dsimp only; omega) (by rintro ⟨_, h2, _⟩; simp at h2) hOrd

theorem path_joint_inv {pm : Params} {auth : UserAuthorization} {s s' : JointState}
    (hi : JointInv pm s) (hp : Path (JointStep pm auth) s s') : JointInv pm s' := by
  induction hp with | nil _ => exact hi | cons hs _ ih => exact ih (step_joint_inv hi hs)

theorem reachable_joint_inv {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) : JointInv pm s :=
  path_joint_inv (init_joint_inv pm) hp

end KanderFormal.Proofs.StartOrderWorkerProgress

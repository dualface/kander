import KanderFormal.Proofs.UnifiedWorkflowRequestHandoff

import KanderFormal.Proofs.UnifiedWorkflowProgress

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow

structure TaskIndexRow where
  taskID : Nat
  col : Nat
  claimHeld : Bool
  claimGen : Nat
  claimSt : Nat
  claimExpiresAt : Nat
  cardRev : Nat
  deriving DecidableEq, Repr

def authoritativeRowOfSlot (expMap : Nat → Nat) (m : TaskBoard.MemberSlot) : TaskIndexRow where
  taskID := m.taskID
  col := m.card.col
  claimHeld := m.claim.held
  claimGen := m.claim.gen
  claimSt := m.claim.st
  claimExpiresAt := if m.claim.held then expMap m.taskID else 0
  cardRev := m.cardRev

def authoritativeTaskRows (expMap : Nat → Nat) (mt : TaskBoard.BoardState) : List TaskIndexRow :=
  mt.members.map (authoritativeRowOfSlot expMap)

def updateClaimExpiry (now : Nat) (renewTask : Option Nat) (oldExp : Nat → Nat)
    (oldMembers newMembers : List TaskBoard.MemberSlot) (id : Nat)
    (ttl : Nat := 90) (refresh : Bool := false) : Nat :=
  match newMembers.find? (fun m => m.taskID == id) with
  | none => oldExp id
  | some m' =>
    if !m'.claim.held then 0
    else
      match oldMembers.find? (fun m => m.taskID == id) with
      | some m =>
        if !m.claim.held || m'.claim.gen != m.claim.gen ||
           (renewTask == some id && m'.claim.live) then
          now + ttl
        else if refresh && m'.claim.st == 2 then max (oldExp id) (now + ttl) else oldExp id
      | none => now + ttl

structure BoardFileSurface where
  reviewPub : ReviewPublicationProgress.MultiPubState

  reviewPlan : Option PlanSnapshot
  reviewFlow : WorkflowProgress.Board
  reviews : List (Nat × ReviewWrite)
  ledger : ResidualLedgerModel.ProjectLedger
  anchor : IssueProviderJoint.MemberEvidence
  issueSys : Option IssueProviderModel.Sys
  attachments : Nat → String → Option String := fun _ _ => none

structure ControlFileSurface where
  board : TaskBoard.BoardState
  claimExpiresAt : Nat → Nat

  target : TargetRewriteProgress.World Nat
  control : ControlPlaneState
  targetExpiresAt : Nat
  projectName : String
  projectOpen : Bool
  orderDirectory : List StoredOrder := []
  retiredRequests : RetiredRequests := initialRetired

structure TaskIndexSurface where
  rows : List TaskIndexRow
  indexVersion : Nat
  deriving DecidableEq, Repr

structure LocalJournalSurface where
  startOrder : StartOrderWorkerProgress.JointState
  workerReq : WorkerRequestProgress.JointState
  eventLogCursor : Nat
  eventRetentionFloor : Nat
  eventEpoch : Nat
  eventAt : Nat → ProdWriteEntry

structure ExternalEnvSurface where
  now : Nat
  issueProviderReachable : Bool
  leaseTTL : Nat

structure ProdState where
  boardFiles : BoardFileSurface
  controlFiles : ControlFileSurface
  taskIndex : TaskIndexSurface
  localJournals : LocalJournalSurface
  env : ExternalEnvSurface

def project (p : ProdState) : UnifiedState where

  board := p.controlFiles.board
  reviewPub := p.boardFiles.reviewPub
  reviewPlan := p.boardFiles.reviewPlan
  reviewFlow := p.boardFiles.reviewFlow
  reviews := p.boardFiles.reviews
  ledger := p.boardFiles.ledger
  startOrder := p.localJournals.startOrder
  workerReq := p.localJournals.workerReq
  control := p.controlFiles.control
  target := p.controlFiles.target
  anchor := p.boardFiles.anchor
  issueSys := p.boardFiles.issueSys

structure ProdWellFormed (cfg : UnifiedConfig) (p : ProdState) : Prop where
  unifiedInv : UnifiedInv cfg (project p)
  aligned : Aligned (project p)
  indexSynced : p.taskIndex.rows = authoritativeTaskRows p.controlFiles.claimExpiresAt p.controlFiles.board
  eventBounds : p.localJournals.eventRetentionFloor ≤ p.localJournals.eventLogCursor

def recoveryCut (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) : Bool :=
  let a := p.controlFiles.control
  let b := u.control
  let id := p.controlFiles.projectName
  match entry with
  | .postServerImport | .postProjectImport | .loopOfflineImport =>
    a.importCount != b.importCount
  | .loopStartupOpenReopen =>
    (!a.startupLease.opened && b.startupLease.opened) ||
    ((a.startupLease.br id).phase != 2 && (b.startupLease.br id).phase == 2)
  | _ => false

def leaseRefresh (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) : Bool :=
  let id := p.controlFiles.projectName
  match entry with
  | .loopStartupOpenReopen => recoveryCut p u entry ||
      p.controlFiles.control.startupLease.leaseExp id < u.control.startupLease.leaseExp id
  | _ => false

def leaseDeadline (now ttl old oldGen gen oldStatus status : Nat) (renew refresh : Bool) : Nat :=
  if status != 1 then (if oldStatus == 1 then now else old)
  else if renew || oldGen != gen || oldStatus != 1 then now + ttl
  else if refresh then max old (now + ttl)
  else old

def observedTarget (now deadline : Nat) (t : ServerIntegration.It) : ServerIntegration.It :=
  { t with live := t.st == 1 && now < deadline }

def retryPrepare (entry : ProdWriteEntry) (before after : ControlPlaneState) : Bool :=
  entry == .postReviewsRuntimePrepare && before.prepareCount == after.prepareCount

def applyUnifiedToProd (p : ProdState) (renewTask : Option Nat) (u' : UnifiedState)
    (entry : ProdWriteEntry := .postTaskRenew) : ProdState :=
  let a := p.controlFiles.board
  let b := u'.board
  let rotate := recoveryCut p u' entry
  let refresh := leaseRefresh p u' entry
  let retry := retryPrepare entry p.controlFiles.control u'.control || entry == .loopWorkerServe
  let quiet := retry || entry == .postTaskRenew ||
    entry == .postIntegrationRenew || entry == .postServerImport || entry == .postProjectImport ||
    entry == .loopOfflineImport
  let prev := p.localJournals.eventLogCursor
  let deadline := leaseDeadline p.env.now p.env.leaseTTL

  let tasks := b
  let nextExp := if entry == .loopWorkerServe then p.controlFiles.claimExpiresAt else fun id =>
    updateClaimExpiry p.env.now renewTask p.controlFiles.claimExpiresAt a.members b.members id p.env.leaseTTL refresh
  { boardFiles :=
      { p.boardFiles with
        reviewPub := u'.reviewPub
        reviewPlan := u'.reviewPlan
        reviews := u'.reviews
        reviewFlow := u'.reviewFlow
        ledger := u'.ledger
        anchor := u'.anchor
        issueSys := u'.issueSys }
    controlFiles :=
      { p.controlFiles with
        retiredRequests := stageSupersedeRequests p.controlFiles.retiredRequests (project p) u'
        orderDirectory := if entry == .loopWorkerServe then p.controlFiles.orderDirectory
          else syncOrders p.controlFiles.orderDirectory b u'.control u'.startOrder
        board := b
        claimExpiresAt := nextExp
        targetExpiresAt := if entry == .loopWorkerServe then p.controlFiles.targetExpiresAt
          else deadline p.controlFiles.targetExpiresAt p.controlFiles.target.srv.gen u'.target.srv.gen
            p.controlFiles.target.srv.st u'.target.srv.st (entry == .postIntegrationRenew) refresh
        projectOpen := if entry == .postProjects then true
          else if entry == .loopStartupOpenReopen &&
              (p.controlFiles.control.startupLease.br p.controlFiles.projectName).phase !=
               (u'.control.startupLease.br p.controlFiles.projectName).phase then
            (u'.control.startupLease.br p.controlFiles.projectName).phase == 2
          else p.controlFiles.projectOpen
        target := u'.target
        control := u'.control }
    taskIndex :=
      ⟨authoritativeTaskRows nextExp tasks,
        if retry then p.taskIndex.indexVersion else p.taskIndex.indexVersion + 1⟩
    localJournals :=
      { p.localJournals with
        startOrder := u'.startOrder
        workerReq := u'.workerReq
        eventLogCursor := if rotate then 0 else if quiet then prev else prev + 1
        eventRetentionFloor := if rotate then 0 else if quiet then p.localJournals.eventRetentionFloor
          else max p.localJournals.eventRetentionFloor (prev + 1 - 4096)
        eventEpoch := if rotate then p.localJournals.eventEpoch + 1 else p.localJournals.eventEpoch
        eventAt := if rotate then fun _ => entry else if quiet then p.localJournals.eventAt
          else fun i =>
            if i == prev + 1 then entry else p.localJournals.eventAt i }
    env := p.env }

theorem project_applyUnifiedToProd (p : ProdState) (renewTask : Option Nat) (u' : UnifiedState) (entry : ProdWriteEntry) :
    project (applyUnifiedToProd p renewTask u' entry) = u' := by
  rfl

structure RenewRequest where
  idx : Nat
  taskID : Nat
  generation : Nat
  tokenGeneration : Nat

def RenewTargetSlot (u u' : UnifiedState) (tid : Nat) (request : Option RenewRequest) : Prop :=
  ∃ (r : RenewRequest) (m : TaskBoard.MemberSlot),
    request = some r ∧ r.taskID = tid ∧
    u.board.members[r.idx]? = some m ∧ m.taskID = r.taskID ∧
    step ServerClaim.M u.board.bounds.claimParams (ServerClaim.enc m.claim)
      ⟨"renew", [natV r.generation, natV r.tokenGeneration]⟩ =
        some (ServerClaim.enc { m.claim with live := true }) ∧
    u' = { u with board := { u.board with
      members := TaskBoard.setSlot u.board.members r.idx
        { m with claim := { m.claim with live := true } } } }

def RenewBinding (entry : ProdWriteEntry) (renewTask : Option Nat) (u u' : UnifiedState)
    (request : Option RenewRequest := none) : Prop :=
  (entry = .postTaskRenew → ∃ tid, renewTask = some tid ∧ RenewTargetSlot u u' tid request) ∧
  (∀ tid, renewTask = some tid → entry = .postTaskRenew ∧ RenewTargetSlot u u' tid request)

def observedClaim (p : ProdState) (m : TaskBoard.MemberSlot) : ServerClaim.Cl :=
  { m.claim with live := m.claim.st == 2 && m.claim.live && p.env.now < p.controlFiles.claimExpiresAt m.taskID }

def LeaseWriteReady (p : ProdState) (u : UnifiedState) :=
  (∀ m ∈ (project p).board.members, m.claim.held = true → m.claim.live = true →
    (∃ n ∈ u.board.members, n.taskID = m.taskID ∧ n ≠ m) →
    p.env.now < p.controlFiles.claimExpiresAt m.taskID) ∧
  ((project p).target.srv.st = 1 → (project p).target.srv.live = true →
    (project p).target.srv ≠ u.target.srv → p.env.now < p.controlFiles.targetExpiresAt)

def AnswerAt (u v : UnifiedState) (key : RequestKey) : Prop :=
  ∃ t, RequestAnswer (requestAt u.control u.workerReq key) t ∧ v = writeRequest u key t

def AnswerGate (p : ProdState) (e : ProdWriteEntry) (v : UnifiedState) : Prop :=
  match e with
  | .postTaskRequestAnswer => ∃ key, AnswerAt (project p) v key ∧
      p.controlFiles.retiredRequests key.1 (.journal key.2) = none
  | .loopWorkerServe => ∀ key, AnswerAt (project p) v key →
      p.controlFiles.retiredRequests key.1 (.journal key.2) ≠ none
  | _ => True

theorem AnswerGate.other {p e v} (ne : e ≠ .postTaskRequestAnswer ∧ e ≠ .loopWorkerServe) :
    AnswerGate p e v := by
  cases e <;> first | trivial | exact (ne.1 rfl).elim | exact (ne.2 rfl).elim

theorem answer_key_unique {u v a b} (first : AnswerAt u v a) (other : AnswerAt u v b) : a = b := by
  obtain ⟨t,⟨_,_,_,_,h⟩,rfl⟩ := first
  obtain ⟨z,_,same⟩ := other
  apply Classical.byContradiction; intro ne
  have read := read_written_request u a a t
  dsimp only at read
  rw [ite_eq_left rfl, same, read_written_request, ite_eq_right ne] at read
  rw [← read,ServerRequest.step_answer] at h
  split at h
  · have eq := congrArg ServerRequest.Rq.rev (ServerRequest.enc_inj (Option.some.inj h))
    dsimp at eq
    omega
  cases h

inductive ProdStep (cfg : UnifiedConfig) : ProdState → ProdState → Prop where
  | execUnified (entry : ProdWriteEntry) (renewTask : Option Nat) {p : ProdState} {u' : UnifiedState}
      (hStep : UnifiedStep cfg (project p) u')
      (hAllows : entryAllows entry (project p) u')
      {request : Option RenewRequest}
      (hRenew : RenewBinding entry renewTask (project p) u' request)
      (due : LeaseWriteReady p u') (answers : AnswerGate p entry u' := by trivial) :
      ProdStep cfg p (applyUnifiedToProd p renewTask u' entry)
  | trimEventLog {p : ProdState} (newFloor : Nat)
      (hLe : p.localJournals.eventRetentionFloor ≤ newFloor)
      (hCur : newFloor ≤ p.localJournals.eventLogCursor) :
      ProdStep cfg p { p with localJournals := { p.localJournals with eventRetentionFloor := newFloor } }

  | expire {p : ProdState} (x : TaskWrite cfg (project p)) (kind : x.kind = .expire)
      (due : p.controlFiles.claimExpiresAt x.m.taskID ≤ p.env.now)
      (ready : WritesReady (project p).control)
      (settled : ¬OpenBinding (taskOrder (project p).control (project p).startOrder x.m.taskID))
      (clear : (project p).issueSys = none) :
      ProdStep cfg p (applyUnifiedToProd p none x.apply .loopStartupOpenReopen)
  | tickClock {p : ProdState} (delta : Nat) :
      ProdStep cfg p { p with env := { p.env with now := p.env.now + delta } }
  | refuse {p : ProdState} (entry : ProdWriteEntry)
      (blocked : ∀ v, entryAllows entry (project p) v → ¬UnifiedStep cfg (project p) v) :
      ProdStep cfg p p

end KanderFormal.Proofs.UnifiedWorkflowRefinement

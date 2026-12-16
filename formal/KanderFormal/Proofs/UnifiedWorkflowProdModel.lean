import KanderFormal.Proofs.UnifiedWorkflowRequestHandoff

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

def authoritativeRowOfSlot (expMap : Nat → Nat) (m : MultiTakeoverModel.MemberSlot) : TaskIndexRow where
  taskID := m.taskID
  col := m.card.col
  claimHeld := m.claim.held
  claimGen := m.claim.gen
  claimSt := m.claim.st
  claimExpiresAt := if m.claim.held then expMap m.taskID else 0
  cardRev := m.cardRev

def projectTasks (mt : MultiTakeoverModel.MultiState) (roster : Option PlanRoster) :=
  let solo := match roster with
    | none => []
    | some r => r.detached
  { mt with members := mt.members ++ solo }

def authoritativeTaskRows (expMap : Nat → Nat) (mt : MultiTakeoverModel.MultiState) : List TaskIndexRow :=
  mt.members.map (authoritativeRowOfSlot expMap)

def updateClaimExpiry (now : Nat) (renewTask : Option Nat) (oldExp : Nat → Nat)
    (oldMembers newMembers : List MultiTakeoverModel.MemberSlot) (id : Nat)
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
  preDispatch : Option PreExistingDispatchProgress.PreExistingJointState
  dynStray : Option DynamicRosterStrayClosure.GroupStrayState
  roster : Option PlanRoster := none
  dynReopen : Option DynamicRosterReopen.ReopenedBoard
  residual : ResidualProgress.UnifiedState
  reviewGateCleared : Bool
  anchorEvidence : IssueProviderJoint.MemberEvidence
  siblingEvidences : List IssueProviderJoint.MemberEvidence
  issueSys : Option IssueProviderModel.Sys
  compactionWarning : Option String
  standaloneDocs : List IssueProviderJoint.MemberEvidence := []
  attachments : Nat → String → Option String := fun _ _ => none

structure ControlFileSurface where
  multiTakeover : MultiTakeoverModel.MultiState
  claimExpiresAt : Nat → Nat
  targetRewrite : Option (TargetRewriteProgress.World Nat)
  control : ControlPlaneState
  groupBranchSnapshot : Option String
  coordExpiresAt : Nat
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
  multiTakeover := p.controlFiles.multiTakeover
  reviewPub := p.boardFiles.reviewPub
  preDispatch := p.boardFiles.preDispatch
  dynStray := p.boardFiles.dynStray
  roster := p.boardFiles.roster
  dynReopen := p.boardFiles.dynReopen
  targetRewrite := p.controlFiles.targetRewrite
  residual := p.boardFiles.residual
  startOrder := p.localJournals.startOrder
  workerReq := p.localJournals.workerReq
  control := p.controlFiles.control
  reviewGateCleared := p.boardFiles.reviewGateCleared
  anchorEvidence := p.boardFiles.anchorEvidence
  siblingEvidences := p.boardFiles.siblingEvidences
  issueSys := p.boardFiles.issueSys

structure ProdWellFormed (cfg : UnifiedConfig) (p : ProdState) : Prop where
  unifiedInv : UnifiedInv cfg (project p)
  indexSynced : p.taskIndex.rows = authoritativeTaskRows p.controlFiles.claimExpiresAt
    (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)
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

def observedCoordinator (now deadline : Nat) (g : ServerGroupLease.Gl) : ServerGroupLease.Gl :=
  { g with live := g.st == 1 && now < deadline }

def observedTarget (now deadline : Nat) (t : ServerIntegration.It) : ServerIntegration.It :=
  { t with live := t.st == 1 && now < deadline }

def retryPrepare (entry : ProdWriteEntry) (before after : ControlPlaneState) : Bool :=
  entry == .postReviewsRuntimePrepare && before.prepareCount == after.prepareCount

def applyUnifiedToProd (p : ProdState) (renewTask : Option Nat) (u' : UnifiedState)
    (entry : ProdWriteEntry := .postTaskRenew) : ProdState :=
  let a := p.controlFiles.multiTakeover
  let b := u'.multiTakeover
  let rotate := recoveryCut p u' entry
  let refresh := leaseRefresh p u' entry
  let retry := retryPrepare entry p.controlFiles.control u'.control || entry == .loopWorkerServe
  let quiet := retry || entry == .postTaskRenew || entry == .postGroupRenew ||
    entry == .postIntegrationRenew || entry == .postServerImport || entry == .postProjectImport ||
    entry == .loopOfflineImport
  let prev := p.localJournals.eventLogCursor
  let deadline := leaseDeadline p.env.now p.env.leaseTTL
  let tasks := projectTasks b u'.roster
  let nextExp := if entry == .loopWorkerServe then p.controlFiles.claimExpiresAt else fun id => updateClaimExpiry p.env.now renewTask p.controlFiles.claimExpiresAt
    (projectTasks a p.boardFiles.roster).members tasks.members id p.env.leaseTTL refresh
  { boardFiles :=
      { p.boardFiles with
        reviewPub := u'.reviewPub
        preDispatch := u'.preDispatch
        dynStray := u'.dynStray
        roster := u'.roster
        dynReopen := u'.dynReopen
        residual := u'.residual
        reviewGateCleared := u'.reviewGateCleared
        anchorEvidence := u'.anchorEvidence
        siblingEvidences := u'.siblingEvidences
        standaloneDocs := if entry == .postGroupRemoveMember then
          (p.boardFiles.siblingEvidences.filter fun e =>
            !u'.siblingEvidences.any (·.taskID == e.taskID)) ++ p.boardFiles.standaloneDocs
          else p.boardFiles.standaloneDocs
        issueSys := u'.issueSys }
    controlFiles :=
      { p.controlFiles with
        retiredRequests := stageSupersedeRequests p.controlFiles.retiredRequests (project p) u'
        orderDirectory := if entry == .loopWorkerServe then p.controlFiles.orderDirectory else syncOrders p.controlFiles.orderDirectory u'.multiTakeover u'.control u'.startOrder
        multiTakeover := u'.multiTakeover
        claimExpiresAt := nextExp
        coordExpiresAt := if entry == .loopWorkerServe then p.controlFiles.coordExpiresAt else deadline p.controlFiles.coordExpiresAt a.coord.gen b.coord.gen
          a.coord.st b.coord.st (entry == .postGroupRenew) refresh
        targetExpiresAt := if entry == .loopWorkerServe then p.controlFiles.targetExpiresAt else deadline p.controlFiles.targetExpiresAt a.target.gen b.target.gen
          a.target.st b.target.st (entry == .postIntegrationRenew) refresh
        projectOpen := if entry == .postProjects then true
          else if entry == .loopStartupOpenReopen &&
              (p.controlFiles.control.startupLease.br p.controlFiles.projectName).phase !=
               (u'.control.startupLease.br p.controlFiles.projectName).phase then
            (u'.control.startupLease.br p.controlFiles.projectName).phase == 2
          else p.controlFiles.projectOpen
        targetRewrite := u'.targetRewrite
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
  ∃ (r : RenewRequest) (m : MultiTakeoverModel.MemberSlot),
    request = some r ∧ r.taskID = tid ∧
    u.multiTakeover.members[r.idx]? = some m ∧ m.taskID = r.taskID ∧
    step ServerClaim.M u.multiTakeover.bounds.claimParams (ServerClaim.enc m.claim)
      ⟨"renew", [natV r.generation, natV r.tokenGeneration]⟩ =
        some (ServerClaim.enc { m.claim with live := true }) ∧
    u' = { u with multiTakeover := { u.multiTakeover with
      members := MultiTakeoverModel.setSlot u.multiTakeover.members r.idx
        { m with claim := { m.claim with live := true } } } }

def RenewBinding (entry : ProdWriteEntry) (renewTask : Option Nat) (u u' : UnifiedState)
    (request : Option RenewRequest := none) : Prop :=
  (entry = .postTaskRenew → ∃ tid, renewTask = some tid ∧ RenewTargetSlot u u' tid request) ∧
  (∀ tid, renewTask = some tid → entry = .postTaskRenew ∧ RenewTargetSlot u u' tid request)

inductive PassiveExpiry (p : ProdState) : UnifiedState → Nat → Prop where
  | member {i : Nat} {m : MultiTakeoverModel.MemberSlot} {c : ServerClaim.Cl}
      (slot : (project p).multiTakeover.members[i]? = some m)
      (expires : step ServerClaim.M (project p).multiTakeover.bounds.claimParams
        (ServerClaim.enc m.claim) ⟨"expire", []⟩ = some (ServerClaim.enc c)) :
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with
        members := MultiTakeoverModel.setSlot (project p).multiTakeover.members i { m with claim := c } } }
        (p.controlFiles.claimExpiresAt m.taskID)
  | coordinator {g : ServerGroupLease.Gl} (expires : step ServerGroupLease.M
      (project p).multiTakeover.bounds.coordParams (ServerGroupLease.enc (project p).multiTakeover.coord)
      ⟨"expire", []⟩ = some (ServerGroupLease.enc g)) :
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with coord := g } } p.controlFiles.coordExpiresAt
  | upload {u : MultiTakeoverModel.UploadSession}
      (found : (project p).multiTakeover.upload = some u) (fresh : u.fresh = true) :
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with
        upload := some { u with fresh := false } } } (p.env.now + 1)
  | target {t : ServerIntegration.It} (expires : step ServerIntegration.M
      (project p).multiTakeover.bounds.targetParams (ServerIntegration.enc (project p).multiTakeover.target)
      ⟨"expire", []⟩ = some (ServerIntegration.enc t)) :
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with target := t } } p.controlFiles.targetExpiresAt

def clockCut (p : ProdState) (u : UnifiedState) (delta : Nat) : ProdState :=
  { p with env := { p.env with now := p.env.now + delta }
           controlFiles := { p.controlFiles with multiTakeover := u.multiTakeover } }

def observedClaim (p : ProdState) (m : MultiTakeoverModel.MemberSlot) : ServerClaim.Cl :=
  { m.claim with live := m.claim.held && m.claim.st == 2 && decide (p.env.now < p.controlFiles.claimExpiresAt m.taskID) }

def generationKeys (mt : MultiTakeoverModel.MultiState) :=
  mt.members.map fun m => (m.taskID, m.claim.gen)

def memberFloor (p : ProdState) (u : UnifiedState) : Nat :=
  let old := p.controlFiles.multiTakeover
  if generationKeys old = generationKeys u.multiTakeover then 0 else
  old.members.foldl (fun floor m =>
    if m.claim.held && m.claim.st == 2 && u.multiTakeover.members.any
        (fun n => n.taskID == m.taskID && n.claim.gen != m.claim.gen && n.claim.st == 2) then
      max floor (p.controlFiles.claimExpiresAt m.taskID)
    else floor) 0

def takeoverFloor (p : ProdState) (u : UnifiedState) : Nat :=
  let m := p.controlFiles.multiTakeover
  max (memberFloor p u) (max (if m.coord.gen != u.multiTakeover.coord.gen && m.coord.st == 1 then
        p.controlFiles.coordExpiresAt else 0)
      (if m.target.gen != u.multiTakeover.target.gen && m.target.st == 1 then
        p.controlFiles.targetExpiresAt else 0))

def LeaseWriteReady (p : ProdState) (u : UnifiedState) :=
  takeoverFloor p u ≤ p.env.now

instance (p : ProdState) (u : UnifiedState) : Decidable (LeaseWriteReady p u) := by
  unfold LeaseWriteReady
  infer_instance

theorem LeaseWriteReady.unchanged {p : ProdState} {u : UnifiedState}
    (cg : p.controlFiles.multiTakeover.coord.gen = u.multiTakeover.coord.gen)
    (tg : p.controlFiles.multiTakeover.target.gen = u.multiTakeover.target.gen)
    (keys : generationKeys p.controlFiles.multiTakeover = generationKeys u.multiTakeover := by rfl) :
    LeaseWriteReady p u := by
  simp [LeaseWriteReady, takeoverFloor, cg, tg, memberFloor, keys]

inductive ClockObservation (cfg : UnifiedConfig) (p : ProdState) (delta : Nat) : UnifiedState → Prop where
  | before (safe : ∀ m ∈ p.controlFiles.multiTakeover.members, m.claim.live = true →
      p.env.now + delta < p.controlFiles.claimExpiresAt m.taskID)
      (coord : p.controlFiles.multiTakeover.coord.live = true → p.env.now + delta < p.controlFiles.coordExpiresAt)
      (target : p.controlFiles.multiTakeover.target.live = true → p.env.now + delta < p.controlFiles.targetExpiresAt) :
      ClockObservation cfg p delta (project p)
  | waitForProtection (next : UnifiedState) (request : UnifiedStep cfg (project p) next)
      (blocked : ¬ LeaseWriteReady p next) (elapsed : delta = takeoverFloor p next - p.env.now) :
      ClockObservation cfg p delta (project p)
  | sealed (closed : (project p).issueSys ≠ none) : ClockObservation cfg p delta (project p)
  | expire {u : UnifiedState} {deadline : Nat} (event : PassiveExpiry p u deadline)
      (due : deadline ≤ p.env.now + delta)
      (transition : UnifiedStep cfg (project p) u) : ClockObservation cfg p delta u

def publishIndex (p : ProdState) : ProdState :=
  { p with
    taskIndex := ⟨authoritativeTaskRows p.controlFiles.claimExpiresAt
      (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster), p.taskIndex.indexVersion + 1⟩ }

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
  | tickClock {p : ProdState} {u : UnifiedState} (delta : Nat)
      (cut : ClockObservation cfg p delta u) : ProdStep cfg p (clockCut p u delta)

def flushState (u : UnifiedState) (key : RequestKey) (gen : Nat) :=
  {u with control := forgetReplays u.control key.1 gen}

def flushLost (p : ProdState) (key : RequestKey) (gen : Nat) :=
  applyUnifiedToProd p none (flushState (project p) key gen) .loopWorkerServe

theorem flush_not_answer (u : UnifiedState) (key k : RequestKey) (gen : Nat) :
    ¬AnswerAt u (flushState u key gen) k := by
  rintro ⟨t,⟨_,_,_,_,h⟩,eq⟩
  have read := read_written_request u k k t
  dsimp only at read
  rw [ite_eq_left rfl, ← eq] at read
  have same : (requestAt (flushState u key gen).control (flushState u key gen).workerReq k).req =
      (requestAt u.control u.workerReq k).req := by
    unfold requestAt
    rw [show (flushState u key gen).control.requestTask = u.control.requestTask from rfl]
    by_cases e : k = u.control.requestTask
    · rw [ite_eq_left e,ite_eq_left e]; rfl
    rw [ite_eq_right e,ite_eq_right e]
    exact (forget_row _ _ _ _).1
  rw [← read,same,ServerRequest.step_answer] at h
  split at h
  · have bad := congrArg ServerRequest.Rq.rev (ServerRequest.enc_inj (Option.some.inj h))
    dsimp at bad; omega
  cases h

theorem flush_step {cfg : UnifiedConfig} {p : ProdState} {key : RequestKey} {gen : Nat}
    (ok : lostScope (project p).multiTakeover (project p).control key gen = true) :
    ProdStep cfg p (flushLost p key gen) :=
  .execUnified (request := none) .loopWorkerServe none (.forgetLost key gen ok)
    (.inr (.inr (.inr ⟨key,gen,ok,rfl⟩)))
    ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
    (fun k a => (flush_not_answer _ key k gen a).elim)

theorem lift_checked_commit {cfg : UnifiedConfig} {p : ProdState} {v : UnifiedState}
    {e : ProdWriteEntry} {tid : Option Nat} {r : Option RenewRequest}
    (h : UnifiedStep cfg (project p) v) (allow : entryAllows e (project p) v)
    (rb : RenewBinding e tid (project p) v r) (due : LeaseWriteReady p v) :
    ∃ entry task, entryAllows entry (project p) v ∧
      ProdStep cfg p (applyUnifiedToProd p task v entry) := by
  by_cases target : e = .postTaskRequestAnswer ∨ e = .loopWorkerServe
  · by_cases openReq : ∃ key, AnswerAt (project p) v key ∧
        p.controlFiles.retiredRequests key.1 (.journal key.2) = none
    · have post : entryAllows .postTaskRequestAnswer (project p) v := by
        obtain ⟨key,edge,_⟩ := openReq
        exact ⟨key,edge⟩
      exact ⟨_,none,post,.execUnified (request := none) .postTaskRequestAnswer none h post
        ⟨(by intro x; cases x),(by intro _ x; cases x)⟩ due openReq⟩
    have localOnly : entryAllows .loopWorkerServe (project p) v := by
      rcases target with rfl | rfl
      · exact .inr (.inr (.inl allow))
      exact allow
    exact ⟨_,none,localOnly,.execUnified (request := none) .loopWorkerServe none h localOnly
      ⟨(by intro x; cases x),(by intro _ x; cases x)⟩ due (fun k a eq => openReq ⟨k,a,eq⟩)⟩
  exact ⟨e,tid,allow,.execUnified e tid h allow rb due
    (.other ⟨fun h => target (.inl h),fun h => target (.inr h)⟩)⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement

import KanderFormal.Proofs.ImportPublication
import KanderFormal.Proofs.UnifiedWorkflowRequestHandoff
import KanderFormal.Proofs.UnifiedWorkflowRecoveryPlan

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow

/-! ## Concrete 5-Surface Production State (`ProdState`) with Persisted `claimExpiresAt` -/

/-- One indexed row projected into rebuildable SQLite `index.sqlite`.
`claimExpiresAt` is the PERSISTED lease expiration timestamp from
`controlFiles.claimExpiresAt` (NEVER recomputed as `now + 30` on reads or clock
ticks!), so advancing `env.now` genuinely flips `visibleClaim.lapsed` across
the expiry boundary. -/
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

/-- The project task store includes standalone cards after removal. Group
operations deliberately continue to use the active member list only. -/
def projectTasks (mt : MultiTakeoverModel.MultiState) (roster : Option PlanRoster) :=
  let solo := match roster with
    | none => []
    | some r => r.detached
  { mt with members := mt.members ++ solo }

def authoritativeTaskRows (expMap : Nat → Nat) (mt : MultiTakeoverModel.MultiState) : List TaskIndexRow :=
  mt.members.map (authoritativeRowOfSlot expMap)

/-- Persisted claim-expiry update on authoritative claim acquisition, takeover,
reclaim, release, OR live heartbeat renewal (`renewTask = some id` from
`postTaskRenew`). A held same-generation lease only refreshes with the bound task ID.
A live-bit transition alone carries no proof of the request identity. -/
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

/-- Surface 1: Authoritative board/review/dispatch/residual/issue-result files.
Notice there is ONE single authoritative `residual` (carrying `residual.core`),
matching `UnifiedState` with zero decoupled second review copy! -/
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

/-- Surface 2: Authoritative server control files (claims + persisted
`claimExpiresAt`, group leases, integrations + historical executions, policy,
binding, hosts, receipts, GC). -/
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
  recovery : RecoveryPlan := {}
  orderDirectory : List StoredOrder := []
  retiredRequests : RetiredRequests := initialRetired
  importBroken : Bool := false

def ControlFileSurface.recoveryLeasePending (c : ControlFileSurface) := c.recovery.pending

/-- Surface 3: Rebuildable SQLite `index.sqlite` projection (`taskindex`). -/
structure TaskIndexSurface where
  rows : List TaskIndexRow
  rebuilding : Bool
  indexVersion : Nat
  deriving DecidableEq, Repr

/-- Surface 4: Local client/worker journals, launch/request receipts, and
shared in-memory `eventLog` backing `GET .../events` & `server.Subscribe`. -/
structure LocalJournalSurface where
  startOrder : StartOrderWorkerProgress.JointState
  workerReq : WorkerRequestProgress.JointState
  eventLogCursor : Nat
  eventRetentionFloor : Nat
  eventEpoch : Nat
  eventAt : Nat → ProdWriteEntry

/-- Surface 5: External environment (monotonic clock, Git CAS, issue provider). -/
structure ExternalEnvSurface where
  now : Nat
  issueProviderReachable : Bool
  leaseTTL : Nat

/-- Concrete production system state across all 5 storage surfaces. -/
structure ProdState where
  boardFiles : BoardFileSurface
  controlFiles : ControlFileSurface
  taskIndex : TaskIndexSurface
  localJournals : LocalJournalSurface
  env : ExternalEnvSurface

/-- Authoritative projection `project : ProdState → UnifiedState`.
Reads ONLY the authoritative surfaces (`boardFiles`, `controlFiles`,
`localJournals`); NEVER reads the rebuildable `taskIndex` cache! -/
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

/-! ## Production Well-Formedness, Constrained `ProdStep`, and Operational `evalProdWrite` -/

/-- Well-formedness invariant on concrete `ProdState`:
1. Projected `UnifiedState` satisfies `UnifiedInv cfg`;
2. Whenever `taskIndex.rebuilding = false`, `taskIndex.rows` EXACTLY matches
   `authoritativeTaskRows p.controlFiles.claimExpiresAt (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)`
   (persisted lease expiration timestamps, independent of `env.now`!);
3. Event retention floor never exceeds cursor (`eventRetentionFloor ≤ eventLogCursor`). -/
structure ProdWellFormed (cfg : UnifiedConfig) (p : ProdState) : Prop where
  unifiedInv : UnifiedInv cfg (project p)
  indexSynced : p.taskIndex.rebuilding = false →
    p.taskIndex.rows = authoritativeTaskRows p.controlFiles.claimExpiresAt (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)
  eventBounds : p.localJournals.eventRetentionFloor ≤ p.localJournals.eventLogCursor

/-- Recovery publishes a new stream only on an actual project open, replay
or partition advance. Pure retries and unchanged maintenance states do not
rotate the epoch or extend a lease. -/
def recoveryCut (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) : Bool :=
  let a := p.controlFiles.control
  let b := u.control
  let id := p.controlFiles.projectName
  match entry with
  | .postServerImport | .postProjectImport | .loopOfflineImport =>
    a.importPub.intentPresent && !b.importPub.intentPresent
  | .loopStartupOpenReopen =>
    (!a.startupLease.opened && b.startupLease.opened) ||
    ((a.startupLease.br id).phase != 2 && (b.startupLease.br id).phase == 2)
  | .loopRebuildWorkerRecovery | .loopBoardRecovery =>
    let src := a.maint.state.activeRec.slot
    let dst := b.maint.state.activeRec.slot
    (src == 3 && dst == 4) || (src == 1 && dst == 3) ||
      ((src == 2 || src == 4) && dst == 5)
  | _ => false

def leaseRefresh (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) : Bool :=
  let id := p.controlFiles.projectName
  match entry with
  | .loopStartupOpenReopen => !p.controlFiles.recoveryLeasePending && (recoveryCut p u entry ||
      p.controlFiles.control.startupLease.leaseExp id < u.control.startupLease.leaseExp id)
  | _ => false

def markReplay (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) : Bool :=
  match entry with
  | .loopRebuildWorkerRecovery | .loopBoardRecovery =>
    p.controlFiles.control.maint.state.activeRec.slot == 3 && u.control.maint.state.activeRec.slot == 4
  | _ => false

def journalAfterWrite (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) :=
  let r := p.controlFiles.recovery
  let id := p.controlFiles.control.maint.journal.operation
  if markReplay p u entry then r.marked id
  else if (entry == .loopRebuildWorkerRecovery || entry == .loopBoardRecovery) &&
      p.controlFiles.control.maint.state.activeRec.slot == 4 &&
      u.control.maint.state.activeRec.slot == 5 then
    r.partition (r.unpartitioned.erase id)
  else r.retry

/-- A successful heartbeat extends even an already-live lease. Other writes
preserve the deadline, except for acquisition, release and startup recovery. -/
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

/-- Apply an authoritative `UnifiedStep` result `u'` back into concrete
`ProdState`, updating authoritative files, updating persisted `claimExpiresAt`
for newly granted/renewed/taken-over/reclaimed/released claims, advancing the
shared `eventLog` cursor, and synchronously refreshing `taskIndex` (unless
`rebuilding = true`). -/
def applyUnifiedToProd (p : ProdState) (renewTask : Option Nat) (u' : UnifiedState)
    (entry : ProdWriteEntry := .postTaskRenew) : ProdState :=
  let a := p.controlFiles.multiTakeover
  let b := u'.multiTakeover
  let rotate := recoveryCut p u' entry
  let refresh := leaseRefresh p u' entry
  let retry := retryPrepare entry p.controlFiles.control u'.control || entry == .loopWorkerServe
  -- Lease heartbeats persist control data without emitting a board notification.
  let quiet := retry || entry == .postTaskRenew || entry == .postGroupRenew ||
    entry == .postIntegrationRenew || entry == .postServerImport || entry == .postProjectImport ||
    entry == .loopOfflineImport || entry == .loopBoardRecovery || entry == .loopRebuildWorkerRecovery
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
        recovery := if entry == .loopWorkerServe then p.controlFiles.recovery else journalAfterWrite p u' entry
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
      if markReplay p u' entry then {p.taskIndex with rebuilding := true}
      else if p.taskIndex.rebuilding then p.taskIndex
      else ⟨authoritativeTaskRows nextExp tasks, false,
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

/-- Request identity is independent of the expiry-map write. The operational
request resolves the slot once and carries the presented credentials. -/
structure RenewRequest where
  idx : Nat
  taskID : Nat
  generation : Nat
  tokenGeneration : Nat

/-- Replay the exact kernel call on the addressed slot. Equality of pre- and
post-states alone cannot identify which live claim was renewed. -/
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

/-- Generic dispatch has no renewal request and therefore cannot perform a
renewal, even when it proposes a valid, unchanged unified state. -/
def RenewBinding (entry : ProdWriteEntry) (renewTask : Option Nat) (u u' : UnifiedState)
    (request : Option RenewRequest := none) : Prop :=
  (entry = .postTaskRenew → ∃ tid, renewTask = some tid ∧ RenewTargetSlot u u' tid request) ∧
  (∀ tid, renewTask = some tid → entry = .postTaskRenew ∧ RenewTargetSlot u u' tid request)

/-- Expiry is an observation of the service clock. Task, group and target
leases read their persisted deadlines. Upload freshness is a separate protocol. -/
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

/-- Only the observed live bit changes on a passive cut. Persisted deadlines,
event cursor and SQLite rows are independent of the clock. -/
def clockCut (p : ProdState) (u : UnifiedState) (delta : Nat) : ProdState :=
  { p with env := { p.env with now := p.env.now + delta }
           controlFiles := { p.controlFiles with multiTakeover := u.multiTakeover } }

/-- Service reads sample liveness at the observation time, even between
two separate per-slot kernel expiry transitions. -/
def observedClaim (p : ProdState) (m : MultiTakeoverModel.MemberSlot) : ServerClaim.Cl :=
  { m.claim with live := m.claim.held && m.claim.st == 2 && decide (p.env.now < p.controlFiles.claimExpiresAt m.taskID) }

/-- A recovered lease can still have a sampled false live bit until its
holder renews. The durable protection floor must also block a new generation.
A same-generation write does not need to wait for its own lease to expire. -/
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

def MainClear (u : UnifiedState) : Prop :=
  u.control.maint.state.activeRec.slot = 5 ∨ u.control.maint.state.activeRec.slot = 6

/-- A scan reads the active journal directly, in addition to the durable
companion operation queue. The primary may be prepared even when the queue
is empty. A pending directory rename can already be in both sources. -/
def pendingScan (p : ProdState) : PendingScan :=
  let c := p.controlFiles
  let r := c.recovery
  let id := c.control.maint.journal.operation
  let slot := c.control.maint.state.activeRec.slot
  let ops := r.queue.ops.map JournalMaintenanceRecovery.PendingOp.id
  ⟨r.revision, id, slot, if slot == 1 || slot == 3 then id :: ops else ops,
    if slot == 4 then id :: r.unpartitioned.erase id else r.unpartitioned⟩

def CurrentScan (p : ProdState) := p.controlFiles.recovery.checked = some (pendingScan p)

def ReplayGate (p : ProdState) (u : UnifiedState) :=
  (project p).control.maint.state.activeRec.slot = u.control.maint.state.activeRec.slot ∨
    p.taskIndex.rebuilding = false ∨ MainClear (project p) ∨ CurrentScan p

def LeaseWriteReady (p : ProdState) (u : UnifiedState) :=
  takeoverFloor p u ≤ p.env.now ∧
  (p.controlFiles.recoveryLeasePending = false ∨
    (p.controlFiles.multiTakeover.coord.gen = u.multiTakeover.coord.gen ∧
     p.controlFiles.multiTakeover.target.gen = u.multiTakeover.target.gen ∧
     generationKeys p.controlFiles.multiTakeover = generationKeys u.multiTakeover)) ∧ ReplayGate p u

instance (p : ProdState) (u : UnifiedState) : Decidable (LeaseWriteReady p u) := by
  unfold LeaseWriteReady ReplayGate MainClear CurrentScan
  infer_instance

theorem LeaseWriteReady.unchanged {p : ProdState} {u : UnifiedState}
    (cg : p.controlFiles.multiTakeover.coord.gen = u.multiTakeover.coord.gen)
    (tg : p.controlFiles.multiTakeover.target.gen = u.multiTakeover.target.gen)
    (keys : generationKeys p.controlFiles.multiTakeover = generationKeys u.multiTakeover := by rfl)
    (gate : ReplayGate p u := by exact .inl rfl) :
    LeaseWriteReady p u := by
  simp [LeaseWriteReady, takeoverFloor, cg, tg, memberFloor, keys, gate]

/-- Between live deadlines, or after issue admission has sealed the board,
a clock sample changes only the service time. Active expiry always uses the
kernel and the recorded deadline. -/
inductive ClockObservation (cfg : UnifiedConfig) (p : ProdState) (delta : Nat) : UnifiedState → Prop where
  | recovering (pending : p.controlFiles.recoveryLeasePending = true) :
      ClockObservation cfg p delta (project p)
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
      (transition : UnifiedStep cfg (project p) u)
      (published : p.controlFiles.recoveryLeasePending = false := by rfl) : ClockObservation cfg p delta u

/-- Recovery is internal to a single rebuild worker. Its new task rows
stay unavailable until the worker has completed the entire protocol. -/
def staging (p : ProdState) (r : RecoveryPlan) (rotate : Bool := false) :=
  {p with
    controlFiles := {p.controlFiles with recovery := r}
    taskIndex := {p.taskIndex with rebuilding := true}
    localJournals := {p.localJournals with
      eventEpoch := if rotate then p.localJournals.eventEpoch + 1 else p.localJournals.eventEpoch
      eventLogCursor := if rotate then 0 else p.localJournals.eventLogCursor
      eventRetentionFloor := if rotate then 0 else p.localJournals.eventRetentionFloor} }

def invalidate (p : ProdState) := staging p p.controlFiles.recovery.retry

def rescan (p : ProdState) :=
  staging p {p.controlFiles.recovery with
    checked := some (pendingScan p)
    indexed := false, reserve := none}

def IndexClear (p : ProdState) := CurrentScan p ∧ MainClear (project p) ∧ p.controlFiles.recovery.canIndex

def PublishReady (p : ProdState) := CurrentScan p ∧ MainClear (project p) ∧
  p.controlFiles.recovery.canPublish p.env.now p.env.leaseTTL

def reconcileIndex (p : ProdState) :=
  let q := staging p p.controlFiles.recovery.reconciled
  let rows := authoritativeTaskRows p.controlFiles.claimExpiresAt
    (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)
  {q with taskIndex := {q.taskIndex with rows := rows}}

/-- The configured service TTL is positive. A conservative one-tick
minimum also gives total clock semantics on unconstrained model inputs. -/
def rebuildFloor (p : ProdState) := p.env.now + max 1 p.env.leaseTTL

/-- Updating the stored deadlines is distinct from confirming the reserve.
If the clock advances too far, these extensions remain durable while the
worker retries reconciliation with the original obligation still latched. -/
def refreshBoundary (p : ProdState) : ProdState :=
  let c := p.controlFiles
  let mt := projectTasks c.multiTakeover p.boardFiles.roster
  let extend := fun exp => max exp (rebuildFloor p)
  let expires := fun id =>
    if mt.members.any (fun m => m.taskID == id && m.claim.held && m.claim.st == 2)
    then extend (c.claimExpiresAt id) else c.claimExpiresAt id
  { p with
    controlFiles := {c with
      recovery := {c.recovery with reserve := some (rebuildFloor p)}
      claimExpiresAt := expires
      coordExpiresAt := if mt.coord.st == 1 then extend c.coordExpiresAt else c.coordExpiresAt
      targetExpiresAt := if mt.target.st == 1 then extend c.targetExpiresAt else c.targetExpiresAt }
    taskIndex := ⟨authoritativeTaskRows expires mt, true, p.taskIndex.indexVersion⟩ }

def publishIndex (p : ProdState) : ProdState :=
  { p with
    controlFiles := {p.controlFiles with recovery := { revision := p.controlFiles.recovery.revision + 1 }}
    taskIndex := ⟨authoritativeTaskRows p.controlFiles.claimExpiresAt
      (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster), false, p.taskIndex.indexVersion + 1⟩ }

inductive RecoveryFault where
  | scan | replay | claims | index | refresh | confirm | finish

def RecoveryFault.atStage (r : RecoveryPlan) : RecoveryFault → Prop
  | .scan => True
  | .replay => r.queue.ops ≠ [] ∨ r.unpartitioned ≠ []
  | .claims => r.canSettle
  | .index => r.canIndex
  | .refresh => r.indexed = true ∧ r.renewal = true
  | .confirm => r.reserve ≠ none ∧ r.renewal = true
  | .finish => r.indexed = true

/-- A failed scan cannot erase an earlier observation. Replay removes
exactly one prepared operation or partitions one committed record. Only
the last constructor can make the index visible. -/
inductive RecoveryStep (p : ProdState) : ProdState → Prop where
  | scan (result : PendingScan) (complete : result = pendingScan p) : RecoveryStep p (rescan p)
  | enqueue (q : ReplayQueue) (partitions : List String)
      (empty : p.controlFiles.recovery.queue.ops = [])
      (unique : (q.ops.map JournalMaintenanceRecovery.PendingOp.id ++
        partitions ++ p.controlFiles.recovery.unpartitioned).Nodup) :
      RecoveryStep p (staging p {p.controlFiles.recovery.retry with
        queue := q, unpartitioned := partitions ++ p.controlFiles.recovery.unpartitioned})
  | replay (checked : CurrentScan p) (op : JournalMaintenanceRecovery.PendingOp Nat) (tail : ReplayQueue)
      (run : p.controlFiles.recovery.queue.Departed tail op)
      (gate : p.controlFiles.recovery.replayAccepted (p.controlFiles.recovery.replay tail) true false) :
      RecoveryStep p (staging p (p.controlFiles.recovery.replay tail) true)
  | partition (checked : CurrentScan p) (id : String) (tail : List String)
      (found : p.controlFiles.recovery.unpartitioned = id :: tail)
      (rename : step Machines.JournalPartition.journalPartitionMachine RecoveryPlan.params
        (JournalPartition.enc ⟨4,false,true⟩) ⟨"finishCommitRename",[]⟩ =
          some (JournalPartition.enc ⟨5,false,true⟩))
      (gate : p.controlFiles.recovery.replayAccepted (p.controlFiles.recovery.partition tail) false true) :
      RecoveryStep p (staging p (p.controlFiles.recovery.partition tail) true)
  | settle (checked : CurrentScan p) (clear : (pendingScan p).prepared = [])
      (ok : p.controlFiles.recovery.canSettle) :
      RecoveryStep p (staging p p.controlFiles.recovery.settled true)
  | reconcile (ok : IndexClear p) :
      RecoveryStep p (reconcileIndex p)
  | refresh (ok : IndexClear p)
      (index : p.controlFiles.recovery.indexed = true) (due : p.controlFiles.recovery.renewal = true)
      (fresh : p.controlFiles.recovery.reserve = none) :
      RecoveryStep p (refreshBoundary p)
  | retry (failure : RecoveryFault) (fault : failure.atStage p.controlFiles.recovery) :
      RecoveryStep p (invalidate p)
  | publish (guarded : PublishReady p) :
      RecoveryStep p (publishIndex p)

/-- Local replay can finish after the lease is gone. A stale worker
transition then drains a local journal without committing an HTTP answer.
The POST endpoint must instead consult the persisted supersession. -/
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
  /-- settleFailedImport holds the project mutex. Even when the intent
  itself is unreadable, markBroken prevents subsequent board access. -/
  | markImportBroken {p : ProdState} (unreadable recoverErr : Bool)
      (projectReady : p.controlFiles.projectOpen = true)
      (server : p.controlFiles.control.startupLease.serving = true)
      (running : p.controlFiles.control.startupLease.closing = false)
      (failure : ImportPublication.runSettleFailure false unreadable
        p.controlFiles.control.importPub.intentPresent recoverErr = 2) :
      ProdStep cfg p {p with controlFiles := {p.controlFiles with importBroken := true}}
  | invalidateIndex {p : ProdState} : ProdStep cfg p (invalidate p)
  | recovery {p q : ProdState} (worker : p.taskIndex.rebuilding = true)
      (action : RecoveryStep p q) : ProdStep cfg p q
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

/-- Resolve an attempted answer against the durable server file at commit
time. A lost-generation worker can only finish local cleanup. -/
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

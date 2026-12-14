import KanderFormal.Proofs.UnifiedWorkflowProdModel

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## Production Read Views (`ReadViews`) — computed independently from concrete files -/

/-- Rendered `visibleClaim` on `GET .../tasks` and `server.TaskAccess`:
clock-driven `lapsed` when `now ≥ claimExpiresAt` (persisted in SQLite),
omitting `claimPending` and NOT inheriting group `BranchSnapshot`. -/
structure VisibleTaskListItem where
  taskID : Nat
  col : Nat
  claimGen : Nat
  lapsed : Bool
  cardRev : Nat
  deriving DecidableEq, Repr

/-- Rendered `claimView` on `GET .../tasks/{task}`: DOES resolve group
`BranchSnapshot` alongside authoritative claim generation & revision. -/
structure TaskDetailView where
  taskID : Nat
  col : Nat
  claimHeld : Bool
  claimGen : Nat
  claimSt : Nat
  cardRev : Nat
  branchSnapshot : Option String
  claimExpiresAt : Nat
  deriving DecidableEq, Repr

/-- Rendered `GET .../tasks/{task}/execution` view: monotonic standing
evidence + 30-second service-clock `ObservationTicket` + integration applicability. -/
structure ExecutionView where
  taskID : Nat
  standingGen : Nat
  observationTicketExpiry : Nat
  integrationApplicable : Bool
  deriving DecidableEq, Repr

/-- The numeric epoch stands for the service's fresh nonce. Missing and
malformed wire cursors both decode to none. -/
structure EventCursor where
  epoch : Nat
  seq : Nat
  deriving DecidableEq, Repr

structure ReadSelection where
  orderID : Nat := 0
  name : String := ""
  cursor : Option EventCursor := none
  taskID : Nat := 0
  path : String := ""

structure EventsView where
  cursor : EventCursor
  retentionFloor : Nat
  eventAt : Nat → ProdWriteEntry
  policyState : State

structure EventHint where
  cursor : EventCursor
  cause : ProdWriteEntry
  deriving DecidableEq, Repr

structure EventPage where
  cursor : EventCursor
  reset : Bool
  events : List EventHint
  deriving DecidableEq, Repr

/-- History queries return persisted events with their epoch, retention floor,
and head sequence, without a stream reset flag. -/
structure EventHistoryPage where
  epoch : Nat
  prunedThrough : Nat
  headSeq : Nat
  events : List EventHint
  deriving DecidableEq, Repr

/-- HTTP returns the entire retained suffix, in sequence order. A cursor
outside the current window returns only a reset at the current head. -/
def EventsView.page (v : EventsView) (request : Option EventCursor) : EventPage :=
  match request with
  | none => ⟨v.cursor, true, []⟩
  | some c =>
    if c.epoch != v.cursor.epoch || c.seq > v.cursor.seq || c.seq < v.retentionFloor then
      ⟨v.cursor, true, []⟩
    else
      ⟨v.cursor, false, (List.range' (c.seq + 1) (v.cursor.seq - c.seq)).map
        fun i => ⟨⟨v.cursor.epoch, i⟩, v.eventAt i⟩⟩

/-- History queries return the retained persisted events directly without
resetting on an omitted cursor. -/
def EventsView.history (v : EventsView) : EventHistoryPage :=
  ⟨v.cursor.epoch, v.retentionFloor, v.cursor.seq,
    (List.range' (v.retentionFloor + 1) (v.cursor.seq - v.retentionFloor)).map
      fun i => ⟨⟨v.cursor.epoch, i⟩, v.eventAt i⟩⟩

inductive Notification where
  | reset (cursor : EventCursor)
  | change (hint : EventHint)
  deriving DecidableEq, Repr

/-- Subscribe starts from the HTTP page under the event lock. Its initial
64-entry channel cannot take an oversized backlog and is reset instead. -/
def EventPage.subscribe (page : EventPage) : List Notification :=
  if page.reset || page.events.length > 64 then [.reset page.cursor]
  else page.events.map Notification.change

/-- A concrete board is scoped to a single registration. Registry name,
availability and control-file clock metadata are not part of UnifiedState. -/
structure ReadMetadata where
  name : String
  opened : Bool
  epoch : Nat
  hint : Nat → ProdWriteEntry
  coordDeadline : Nat
  targetDeadline : Nat
  standaloneDocs : List IssueProviderJoint.MemberEvidence
  orderDirectory : List StoredOrder
  retiredRequests : RetiredRequests
  attachments : Nat → String → Option String

def readMetadata (p : ProdState) : ReadMetadata :=
  ⟨p.controlFiles.projectName, p.controlFiles.projectOpen, p.localJournals.eventEpoch,
    p.localJournals.eventAt, p.controlFiles.coordExpiresAt, p.controlFiles.targetExpiresAt, p.boardFiles.standaloneDocs,
    p.controlFiles.orderDirectory, p.controlFiles.retiredRequests, p.boardFiles.attachments⟩

inductive ProjectResponse where
  | found (name : String) (binding policy : State)
  | notFound
  | notReady

/-- Rendered `GET .../residuals` view distinguishing default hiding of
`review-deferred` vs `include_deferred=true` or explicit `category=review-deferred`. -/
structure ResidualListView where
  defaultItems : List String
  withDeferredItems : List String
  categoryDeferredItems : List String
  deriving DecidableEq, Repr

/-- The joint core retains open-run originals and copies while rework is in
progress. Once closed, the schedule retains its immutable batch receipts. -/
structure ReviewRead where
  plan : Option ReviewBatchDispositions.Plan := none
  slots : List ReviewBatchSchedule.Slot := []
  active : Option ReviewAdvanceRounds.Batch := none
  originals : Nat → Option (String × String) := fun _ => none
  copies : Option ReviewCopyProgress.Copies := none
  chain : List ReviewConclusion.Node := []
  fixes : Option JointReviewProgress.ReworkExecState := none
  window : Option ReviewBatchClosure.SealWindow := none
  cycle : Nat → String := fun _ => ""
  pending : List ReviewBatchSchedule.Action := []
  sealedPlan : Bool := false

def renderReview (core : ResidualProgress.FlowCore) (roster : Option PlanRoster) : ReviewRead :=
  match core with
  | .jointReview (.rework plan slots later batch orig copies chain window cycle fixes _ _) =>
    ⟨some plan, slots, some batch, orig, some copies, chain, some fixes, some window, cycle, later, false⟩
  | .jointReview (.schedule plan slots pending window cycle ..) =>
    {plan := some plan, slots, window := some window, cycle, pending}
  | .jointReview (.sealed plan slots _ window cycle ..)
  | .jointReview (.deliveryReady plan slots _ window cycle ..)
  | .jointReview (.pagedUpload plan slots _ window cycle ..) =>
    {plan := some {plan with sealed := true}, slots, window := some window, cycle, sealedPlan := true}
  | _ => {plan := roster.map (·.plan), window := roster.map (·.window),
          sealedPlan := roster.any (·.plan.sealed)}

/-- A fix binding must still identify a current run on the active head.
Closing the batch or replacing the assignment invalidates old evidence. -/
def ReviewRead.validFix (r : ReviewRead) (task round epoch : Nat) : Bool :=
  match r.active, r.fixes with
  | some batch, some ex =>
    let d := ex.dispatch task
    let facts := ex.dispatchFacts task
    d.bound && d.round == round && d.epoch == epoch && facts.recordMatches &&
    facts.dispatchCycle == r.cycle task && batch.runs.any fun run =>
      run.assigned.any (·.task == task) && r.chain.any fun node =>
        r.originals run.id == some (node.id, node.commit) &&
        JointReviewProgress.fixDispatchEligible batch.head r.chain node.commit node
  | _, _ => false

def ReviewRead.dispatchRange (r : ReviewRead) : Option (String × String) := do
  guard (r.sealedPlan && r.slots.all (·.stored))
  let first ← r.slots.head?
  let last ← r.slots.getLast?
  -- Completed slots are stored newest first.
  pure (last.batch.base, first.batch.target)

structure CleanupRead where
  ready : Bool
  tasks : List Nat
  terminated : List Nat
  sources : Nat → Option MultiTakeoverModel.CommittedExec

def renderCleanup (mt : MultiTakeoverModel.MultiState) : CleanupRead :=
  let members := mt.members.filter (·.inGroup)
  let done := members.filter (·.card.col == 4)
  let terminated := members.filter fun m => m.card.col == 5 || m.card.col == 6
  let ready := !members.isEmpty && members.all fun m =>
    m.card.col == 5 || m.card.col == 6 ||
    (m.card.col == 4 && (MultiTakeoverModel.slotOutcome mt m).isSome)
  ⟨ready, if ready then done.map (·.taskID) else [],
    if ready then terminated.map (·.taskID) else [],
    if ready then mt.committedExecs else fun _ => none⟩

/-- Member receipts are visible only if the matching committed execution
records the current generation. Withdrawn members have no receipt. -/
def memberIntegration (mt : MultiTakeoverModel.MultiState) (m : MultiTakeoverModel.MemberSlot) :
    Option MultiTakeoverModel.CommittedExec := do
  guard (m.goal == .deliver && m.receiptMemberGen == some m.claim.gen)
  let gen ← m.receiptGen
  let ce ← mt.committedExecs gen
  guard (ce.record.gen == gen && ce.memberGens m.taskID == some m.claim.gen)
  pure ce

/-- Project task rows are keyed by the task ID from the request path. -/
structure TaskReads where
  edits : List (Nat × Nat × String × String)
  decisions : List (Nat × Nat)
  standing : List (Nat × ServerClaim.Cl × Nat)
  deliveries : List (Nat × ServerDelivery.Dl)
  dispatches : List (Nat × Dispatch.Dp)
  validation : List (Nat × Nat × Bool × Dispatch.Dp)
  integrations : List (Nat × Option Nat × Option Nat)
  receipts : List (Nat × Option MultiTakeoverModel.CommittedExec)
  cleanup : List (Nat × CleanupRead)
  access : List (Nat × Nat × Nat × Nat)

def renderTaskReads (now : Nat) (mt : MultiTakeoverModel.MultiState) (exp : Nat → Nat) : TaskReads where
  edits := mt.members.filterMap fun m => m.specDigest.map fun digest =>
    (m.taskID, digest, m.git.branch, m.git.target)
  decisions := mt.members.map fun m => (m.taskID, m.card.dec)
  standing := mt.members.map fun m =>
    let deadline := if m.claim.held then exp m.taskID else 0
    (m.taskID, {m.claim with live := m.claim.st == 2 && now < deadline}, deadline)
  deliveries := mt.members.map fun m => (m.taskID, m.delivery)
  dispatches := mt.members.map fun m => (m.taskID, m.dispatch)
  validation := mt.members.map fun m => (m.taskID, m.claim.gen, m.cycleBound, m.dispatch)
  integrations := mt.members.map fun m => (m.taskID, m.receiptGen, m.receiptMemberGen)
  receipts := mt.members.map fun m => (m.taskID, memberIntegration mt m)
  cleanup :=
    let group := renderCleanup mt
    mt.members.map fun m =>
      if m.inGroup then (m.taskID, group) else
      let done := m.card.col == 4
      let terminated := m.card.col == 5 || m.card.col == 6
      (m.taskID, ⟨done || terminated, if done then [m.taskID] else [],
        if terminated then [m.taskID] else [], fun gen => do
          guard (done || terminated)
          let ce ← mt.committedExecs gen
          guard (ce.memberGens m.taskID).isSome
          pure ce⟩)
  access := mt.members.map fun m => (m.taskID, m.card.col, m.cardRev, m.card.dec)

structure ResidualItemRead where
  item : ResidualLedgerModel.LedgerItem
  history : List ResidualLedgerModel.LedgerTriage
  pending : Option ResidualLedgerModel.LedgerTriage
  effectiveState : Nat

def renderResidualItem (ledger : ResidualLedgerModel.ProjectLedger)
    (task id : String) : Option ResidualItemRead := do
  let card ← ledger.cards task
  let item ← ResidualLedgerModel.findItemOnCard card id
  pure ⟨item, card.triage.filter (·.itemID == id), ResidualLedgerModel.pendingProposalRec card id,
    ResidualLedgerModel.itemEffectiveState card id⟩

/-- Full production read-view bundle covering all 39 state-sensitive GET
routes, 5 read-only POST queries, and embedded `server.TaskAccess`,
`server.Subscribe`, and `server.SubscribeAll`. -/
structure ReadViews where
  metadata : ReadMetadata
  tasks : TaskReads
  documents : List IssueProviderJoint.MemberEvidence
  executionRecord : Nat → Option ExecutionRecord
  runtimeBatches : Nat → Option RuntimeBatch
  frozenRuns : Nat → Option FrozenRun
  launchStatus : StartOrderWorkerProgress.ExecRecordStatus
  orders : Nat → StartOrder.Ord × StartOrderWorkerProgress.ExecRecordStatus
  requests : Nat → List RequestView
  order : StartOrder.Ord
  preDispatch : Nat → List ServerRequest.Rq
  target : ServerIntegration.It
  observationExpiry : Nat
  reserved : Nat → Option Nat
  groupMembers : List Nat
  groupCleanup : CleanupRead
  review : ReviewRead
  publication : ReviewPublicationProgress.MultiPubState
  reviewFindings : State
  reviewMechanical : State
  cardManagement : State
  mirrors : List (Nat × State)
  checkpoint : State
  groupBranch : Option String
  issueImport : State
  residualItem : String → String → Option ResidualItemRead
  reviewGoals : List WorkflowProgress.Goal
  groupLease : ServerGroupLease.Gl
  memberOutcomes : Option (List WorkflowProgress.Goal)
  taskList : Option (List VisibleTaskListItem)
  taskDetails : List TaskDetailView
  executions : List ExecutionView
  coordGen : Nat
  coordSt : Nat
  targetGen : Nat
  targetPh : Nat
  historicalExec : Nat → Option MultiTakeoverModel.CommittedExec
  reviewGateCleared : Bool
  compactionWarning : Option String
  residuals : ResidualListView
  policyState : State
  bindingState : State
  hosts : HostRegistry.HostTable
  startOrderSt : Nat
  events : EventsView
  outcomes : Option (List WorkflowProgress.Goal)
  issueSys : Option IssueProviderModel.Sys

def renderVisibleList (now : Nat) (rows : List TaskIndexRow) : List VisibleTaskListItem :=
  rows.map fun r =>
    ⟨r.taskID, r.col, r.claimGen, r.claimHeld && r.claimSt == 2 && decide (r.claimExpiresAt ≤ now), r.cardRev⟩

def renderTaskDetails (now : Nat) (exp : Nat → Nat) (snap : Option String) (mt : MultiTakeoverModel.MultiState) : List TaskDetailView :=
  mt.members.map fun m =>
    let deadline := if m.claim.held then exp m.taskID else 0
    let shown := if m.claim.st == 2 && deadline ≤ now then 5 else m.claim.st
    ⟨m.taskID, m.card.col, m.claim.held, m.claim.gen, shown, m.cardRev,
      if m.inGroup && m.claim.held then snap else none, deadline⟩

def renderExecutions (now : Nat) (mt : MultiTakeoverModel.MultiState) : List ExecutionView :=
  mt.members.map fun m =>
    ⟨m.taskID, m.claim.gen, now + 30, m.inGroup && decide (m.goal = .deliver)⟩

/-- The index enumerates tasks, while the response enumerates active item IDs.
Category 6 is review-deferred (see ResidualLedgerModel.reviewCategoryOf). -/
def residualItems (res : ResidualProgress.UnifiedState) : List ResidualLedgerModel.LedgerItem :=
  res.ledger.taskIndex.flatMap fun tid =>
    match res.ledger.cards tid with
    | some c => c.items.filter (fun it => !it.superseded)
    | none => []

def renderResidualItems (items : List ResidualLedgerModel.LedgerItem) : ResidualListView :=
  let ids := (items.map (·.itemID)).eraseDups
  let deferred := ((items.filter (·.category == 6)).map (·.itemID)).eraseDups
  ⟨ids.filter (fun id => !deferred.contains id), ids, deferred⟩

def renderResidualList (res : ResidualProgress.UnifiedState) : ResidualListView :=
  renderResidualItems (residualItems res)

def collectMemberGoals (s : MultiTakeoverModel.MultiState) :
    List MultiTakeoverModel.MemberSlot → Option (List WorkflowProgress.Goal)
  | [] => some []
  | m :: ms =>
    match MultiTakeoverModel.slotOutcome s m, collectMemberGoals s ms with
    | some g, some gs => some (g :: gs)
    | _, _ => none

def collectResidualTerminals :
    List ResidualProgress.MemberSlot → Option (List ResidualProgress.CardTerminal)
  | [] => some []
  | sl :: rest =>
    match sl.goal with
    | .deliver =>
      if sl.doneCommitted then
        (collectResidualTerminals rest).map (ResidualProgress.CardTerminal.done :: ·)
      else none
    | .cancel =>
      match sl.cancelArchived, sl.withdrawalAuth with
      | some ac, some auth =>
        if ReviewAdvanceEvidence.nonblank auth.decisionRef &&
           ac.decisionRef == auth.decisionRef &&
           WorkflowRecords.readsCancelled ac.record.val then
          (collectResidualTerminals rest).map
            (ResidualProgress.CardTerminal.archivedCancelled ac.record ac.decisionRef :: ·)
        else none
      | _, _ => none

/-- Concrete board+control terminal outcome calculation directly scanning
concrete `BoardFileSurface` slots and `ControlFileSurface` member slots WITHOUT
invoking `project` or `unifiedOutcomes`. -/
def concreteOutcomes (bf : BoardFileSurface) (cf : ControlFileSurface) :
    Option (List WorkflowProgress.Goal) :=
  if bf.reviewGateCleared then
    match collectMemberGoals cf.multiTakeover cf.multiTakeover.members,
          bf.residual.core.outcomes,
          collectResidualTerminals bf.residual.slots with
    | some gs, some coreGs, some termCols =>
      if (bf.residual.slots.map ResidualProgress.MemberSlot.goal == coreGs) &&
         (bf.residual.slots.map ResidualProgress.MemberSlot.goal == gs) &&
         (termCols == bf.residual.slots.map ResidualProgress.expectedTerminalOfSlot) then
        some gs
      else none
    | _, _, _ => none
  else none

def currentDocuments (mt : MultiTakeoverModel.MultiState) (docs : List IssueProviderJoint.MemberEvidence) :=
  docs.map fun d =>
    match (mt.members.find? (·.taskID == d.taskID)).bind (·.specDigest) with
    | some digest => {d with specDigest := digest}
    | none => d

/-- Concrete production read-view function `readView : ProdState → ReadViews`.
Reads `taskList` from `p.taskIndex` (failing closed with `none` when
`rebuilding = true`) and computes every other view directly from concrete files
(`boardFiles`, `controlFiles`, `localJournals`, `env`) WITHOUT calling `project`! -/
def readView (p : ProdState) : ReadViews where
  metadata := readMetadata p
  tasks := renderTaskReads p.env.now (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster) p.controlFiles.claimExpiresAt
  documents := currentDocuments (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)
    (p.boardFiles.anchorEvidence :: p.boardFiles.siblingEvidences)
  executionRecord := p.controlFiles.control.execution
  runtimeBatches := p.controlFiles.control.batches
  frozenRuns := frozenAt p.controlFiles.control
  launchStatus := p.localJournals.startOrder.execRecord
  orders := fun id => let s := taskOrder p.controlFiles.control p.localJournals.startOrder id; (s.ord, s.execRecord)
  requests := serverRequests p.controlFiles.retiredRequests p.controlFiles.control p.localJournals.workerReq p.boardFiles.preDispatch
  order := p.localJournals.startOrder.ord
  preDispatch := serverProposals p.controlFiles.retiredRequests p.boardFiles.preDispatch
  target := observedTarget p.env.now p.controlFiles.targetExpiresAt p.controlFiles.multiTakeover.target
  observationExpiry := p.env.now + 30
  reserved := p.controlFiles.multiTakeover.reservedMembers
  groupMembers := activeIDs p.controlFiles.multiTakeover p.boardFiles.roster
  groupCleanup := renderCleanup p.controlFiles.multiTakeover
  review := renderReview p.boardFiles.residual.core p.boardFiles.roster
  publication := p.boardFiles.reviewPub
  reviewFindings := p.controlFiles.control.shell .reviewFindings
  reviewMechanical := p.controlFiles.control.shell .reviewMechanical
  cardManagement := p.controlFiles.control.cardMgmt
  mirrors := (p.controlFiles.multiTakeover.members.filter (·.inGroup)).map fun m =>
    (m.taskID, CoordinatorMember.enc (p.controlFiles.multiTakeover.mirror.entries m.taskID))
  checkpoint := Coordinator.enc (checkpointOf p.controlFiles.multiTakeover p.boardFiles.roster)
  groupBranch := p.controlFiles.groupBranchSnapshot
  issueImport := p.controlFiles.control.issueImport
  residualItem := renderResidualItem p.boardFiles.residual.ledger
  reviewGoals := p.boardFiles.residual.core.goals
  groupLease := observedCoordinator p.env.now p.controlFiles.coordExpiresAt p.controlFiles.multiTakeover.coord
  memberOutcomes := MultiTakeoverModel.multiOutcomes p.controlFiles.multiTakeover
  taskList :=
    if p.taskIndex.rebuilding then none
    else some (renderVisibleList p.env.now p.taskIndex.rows)
  taskDetails := renderTaskDetails p.env.now p.controlFiles.claimExpiresAt p.controlFiles.groupBranchSnapshot (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)
  executions := renderExecutions p.env.now (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster)
  coordGen := p.controlFiles.multiTakeover.coord.gen
  coordSt := p.controlFiles.multiTakeover.coord.st
  targetGen := p.controlFiles.multiTakeover.target.gen
  targetPh := p.controlFiles.multiTakeover.target.ph
  historicalExec := p.controlFiles.multiTakeover.committedExecs
  reviewGateCleared := p.boardFiles.reviewGateCleared
  compactionWarning := p.boardFiles.compactionWarning
  residuals := renderResidualList p.boardFiles.residual
  policyState := p.controlFiles.control.policy
  bindingState := p.controlFiles.control.binding
  hosts := p.controlFiles.control.hostReg
  startOrderSt := p.localJournals.startOrder.ord.st
  events := ⟨⟨p.localJournals.eventEpoch, p.localJournals.eventLogCursor⟩,
    p.localJournals.eventRetentionFloor, p.localJournals.eventAt,
    p.controlFiles.control.policy⟩
  outcomes := concreteOutcomes p.boardFiles p.controlFiles
  issueSys := p.boardFiles.issueSys

/-- Abstract specification of the exact expected `ReadViews` derived from
`u : UnifiedState`, persisted `expMap`, and environment/presentation metadata. -/
def abstractReadViews (u : UnifiedState) (expMap : Nat → Nat) (rebuilding : Bool) (now : Nat)
    (snap : Option String) (cursor floor : Nat)
    (compWarn : Option String) (info : ReadMetadata) : ReadViews where
  metadata := info
  tasks := renderTaskReads now (projectTasks u.multiTakeover u.roster) expMap
  documents := currentDocuments (projectTasks u.multiTakeover u.roster)
    (u.anchorEvidence :: u.siblingEvidences)
  executionRecord := u.control.execution
  runtimeBatches := u.control.batches
  frozenRuns := frozenAt u.control
  launchStatus := u.startOrder.execRecord
  orders := fun id => let s := taskOrder u.control u.startOrder id; (s.ord, s.execRecord)
  requests := serverRequests info.retiredRequests u.control u.workerReq u.preDispatch
  order := u.startOrder.ord
  preDispatch := serverProposals info.retiredRequests u.preDispatch
  target := observedTarget now info.targetDeadline u.multiTakeover.target
  observationExpiry := now + 30
  reserved := u.multiTakeover.reservedMembers
  groupMembers := activeIDs u.multiTakeover u.roster
  groupCleanup := renderCleanup u.multiTakeover
  review := renderReview u.residual.core u.roster
  publication := u.reviewPub
  reviewFindings := u.control.shell .reviewFindings
  reviewMechanical := u.control.shell .reviewMechanical
  cardManagement := u.control.cardMgmt
  mirrors := (u.multiTakeover.members.filter (·.inGroup)).map fun m =>
    (m.taskID, CoordinatorMember.enc (u.multiTakeover.mirror.entries m.taskID))
  checkpoint := Coordinator.enc (checkpointOf u.multiTakeover u.roster)
  groupBranch := snap
  issueImport := u.control.issueImport
  residualItem := renderResidualItem u.residual.ledger
  reviewGoals := u.residual.core.goals
  groupLease := observedCoordinator now info.coordDeadline u.multiTakeover.coord
  memberOutcomes := MultiTakeoverModel.multiOutcomes u.multiTakeover
  taskList :=
    if rebuilding then none
    else some (renderVisibleList now (authoritativeTaskRows expMap (projectTasks u.multiTakeover u.roster)))
  taskDetails := renderTaskDetails now expMap snap (projectTasks u.multiTakeover u.roster)
  executions := renderExecutions now (projectTasks u.multiTakeover u.roster)
  coordGen := u.multiTakeover.coord.gen
  coordSt := u.multiTakeover.coord.st
  targetGen := u.multiTakeover.target.gen
  targetPh := u.multiTakeover.target.ph
  historicalExec := u.multiTakeover.committedExecs
  reviewGateCleared := u.reviewGateCleared
  compactionWarning := compWarn
  residuals := renderResidualList u.residual
  policyState := u.control.policy
  bindingState := u.control.binding
  hosts := u.control.hostReg
  startOrderSt := u.startOrder.ord.st
  events := ⟨⟨info.epoch, cursor⟩, floor, info.hint, u.control.policy⟩
  outcomes := unifiedOutcomes u
  issueSys := u.issueSys

/-! ## Explicit Read-Only Query Semantics (`execRead`, `readOnlyQuery`) -/

inductive TaskResponse (α : Type) where
  | found (value : α)
  | notFound
  | invalidPath

inductive DocumentBody where
  | spec (digest : Option Nat)
  | editedSpec (digest : Nat) (branch target : String)
  | text (content : String)
  deriving DecidableEq, Repr

structure DocumentView where
  taskID : Nat
  path : String
  revision : Nat
  body : DocumentBody
  deriving DecidableEq, Repr

def validDocumentPath (path : String) : Bool :=
  !path.toList.contains '\\' && !path.toList.contains ':' && !path.toList.contains (Char.ofNat 0) &&
  (path.toList.map Char.toLower != "spec.md".toList || path == "spec.md") &&
  (path.toList.splitOn '/').all (fun s =>
    !s.isEmpty && s.head? != some '.' && s.getLast? != some '.' && s.getLast? != some ' ')

def ReadViews.withTask (rv : ReadViews) (req : ReadSelection)
    (f : TaskDetailView → TaskResponse α) : TaskResponse α :=
  match rv.taskDetails.find? (·.taskID == req.taskID) with
  | none => .notFound
  | some t => f t

def ReadViews.document (rv : ReadViews) (req : ReadSelection) : TaskResponse DocumentView :=
  rv.withTask req fun t =>
    let ev := (rv.documents ++ rv.metadata.standaloneDocs).find? (·.taskID == t.taskID)
    let found := fun body => TaskResponse.found (DocumentView.mk t.taskID req.path t.cardRev body)
    if req.path == "spec.md" then
      match rv.tasks.edits.lookup t.taskID with
      | some (digest, branch, target) => found (.editedSpec digest branch target)
      | none => found (.spec (ev.map (·.specDigest)))
    else if ev.any (!·.isLarge) then .notFound
    else if !validDocumentPath req.path then .invalidPath
    else
      let data := if req.path == "report.md" then ev.bind (·.report)
        else rv.metadata.attachments t.taskID req.path
      match data with
      | none => .notFound
      | some text => found (.text text)

/-- Typed output returned by executing any of the 47 read-only entries
(`39 GET + 5 read-only POST + 3 embedded Go APIs`). -/
inductive ProdReadOutput where
  | getProjects (value : ProjectResponse)
  | getProject (value : State × State)
  | getProjectPolicy (value : State)
  | getTasks (value : Option (List VisibleTaskListItem))
  | getTask (value : TaskResponse TaskDetailView)
  | getTaskDocument (value : TaskResponse DocumentView)
  | getTaskDecisions (value : TaskResponse (State × Nat))
  | getTaskExecutionRecord (value : TaskResponse (ExecutionRecord × StartOrderWorkerProgress.ExecRecordStatus))
  | getTaskExecution (value : TaskResponse (ExecutionView × ServerClaim.Cl × Nat × Option ExecutionRecord))
  | getTaskRequests (value : TaskResponse (List RequestView))
  | getTaskDelivery (value : TaskResponse ServerDelivery.Dl)
  | getTaskDispatch (value : TaskResponse (Dispatch.Dp × Option Dispatch.Dp × List ServerRequest.Rq))
  | getTaskDispatchReviewRange (value : TaskResponse (String × String))
  | getTaskDispatchValidate (value : TaskResponse
      ((Nat → Nat → Bool) × (Nat × Bool × Dispatch.Dp) × Option MultiTakeoverModel.CommittedExec))
  | getTaskIntegration (value : TaskResponse MultiTakeoverModel.CommittedExec)
  | getTaskEvidenceCleanup (value : TaskResponse CleanupRead)
  | getGroup (value : ServerGroupLease.Gl × List Nat × State × List (Nat × State) × Option String)
  | getGroupEvidenceCleanup (value : CleanupRead)
  | getIntegration (value : ServerIntegration.It × (Nat → Option Nat))
  | getIntegrationExecution (value : Nat → Option MultiTakeoverModel.CommittedExec)
  | getIntegrationObservation (value : ServerIntegration.It × Nat)
  | getResiduals (value : ResidualListView)
  | getResidualItem (value : String → String → Option ResidualItemRead)
  | getReviewPlan (value : Option ReviewBatchDispositions.Plan × Option Nat × List ReviewBatchClosure.Batch)
  | getReviewBatch (value : (Nat → Option RuntimeBatch) × Option ReviewAdvanceRounds.Batch × List ReviewBatchClosure.Batch)
  | getReviewBatchView (value :
      Option ReviewAdvanceRounds.Batch × List ReviewBatchSchedule.Slot ×
      List ReviewBatchSchedule.Action × Option ReviewBatchClosure.SealWindow × Option String)
  | getReviewRun (value : (Nat → Option FrozenRun) × List ReviewReworkProgress.Run × Option ReviewCopyProgress.Copies × Option String)
  | getReviewEvidence (value : (Nat → Option (String × String)) × Option ReviewCopyProgress.Copies)
  | getReviewEvidenceIncremental (value : List ReviewConclusion.Node × List ReviewAdvanceEvidence.Change)
  | getReviewEvidenceStatus (value : Nat × Option Val × State)
  | getReviewProgress (value : List Nat × Option ReviewBatchClosure.SealWindow × List WorkflowProgress.Goal × Bool)
  | getPublication (value : ReviewPublicationProgress.MultiPubState)
  | getIssuesIndex (value : State × List IssueProviderJoint.MemberEvidence)
  | getEvents (value : EventPage)
  | getAllEvents (value : EventPage)
  | getProjectEventsHistory (value : EventHistoryPage)
  | getAllEventsHistory (value : EventHistoryPage)
  | getHosts (value : HostRegistry.HostTable)
  | getStartOrder (value : TaskResponse StoredOrder)
  | queryReviewsMembers (value : List Nat × (Nat → ReviewPublicationProgress.CardState))
  | queryCheck (value : State × List TaskDetailView × Option (List WorkflowProgress.Goal) × Option String)
  | querySnapshot (value : List TaskDetailView × List IssueProviderJoint.MemberEvidence × List Nat)
  | queryGroupFacts (value : List Nat × Option (List WorkflowProgress.Goal) × List (Nat × Option Nat × Option Nat))
  | queryIssuesResultsView (value :
      Option (List WorkflowProgress.Goal) × Option IssueProviderModel.Sys × List IssueProviderJoint.MemberEvidence)
  | embeddedTaskAccess (value : Option (List (Nat × Nat × Nat × Nat)))
  | embeddedSubscribe (value : List Notification)
  | embeddedSubscribeAll (value : List Notification)

def ReadViews.projectByName (rv : ReadViews) (name : String) : ProjectResponse :=
  if name != rv.metadata.name || lookup "registered" rv.bindingState != some (boolV true) then
    .notFound
  else if !rv.metadata.opened then .notReady
  else .found name rv.bindingState rv.policyState

def ReadViews.lookupTask (rv : ReadViews) (req : ReadSelection)
    (f : Nat → Option α) : TaskResponse α :=
  rv.withTask req fun t =>
    match f t.taskID with
    | none => .notFound
    | some x => .found x

/-- The old host's order may be terminal while its replacement is
pending. Read the current launcher status from the task ledger. -/
def executionStatus (x : ExecutionRecord) : StartOrderWorkerProgress.ExecRecordStatus :=
  if x.released.isSome then .ended else
  match lookup "status" x.ledger with
  | some (.scalar (.enum 1)) | some (.scalar (.enum 3)) => .pending
  | some (.scalar (.enum 2)) => .confirmed
  | _ => .ended

/-- Pure read-only dispatch across all 47 endpoints. -/
def selectRead (rv : ReadViews) (req : ReadSelection) : ProdReadEntry → ProdReadOutput
  | .getProjects => .getProjects (rv.projectByName req.name)
  | .getProject => .getProject (rv.bindingState, rv.policyState)
  | .getProjectPolicy => .getProjectPolicy rv.policyState
  | .getTasks => .getTasks rv.taskList
  | .getTask => .getTask (rv.withTask req .found)
  | .getTaskDocument => .getTaskDocument (rv.document req)
  | .getTaskDecisions => .getTaskDecisions (rv.lookupTask req fun id => do
      pure (rv.cardManagement, ← rv.tasks.decisions.lookup id))
  | .getTaskExecutionRecord => .getTaskExecutionRecord (rv.lookupTask req fun id =>
      (rv.executionRecord id).map fun x => (x, executionStatus x))
  | .getTaskExecution => .getTaskExecution (rv.lookupTask req fun id => do
      let e ← rv.executions.find? (·.taskID == id)
      let (claim, deadline) ← rv.tasks.standing.lookup id
      pure (e, claim, deadline, rv.executionRecord id))
  | .getTaskRequests => .getTaskRequests (rv.withTask req fun t => .found (rv.requests t.taskID))
  | .getTaskDelivery => .getTaskDelivery (rv.lookupTask req fun id => rv.tasks.deliveries.lookup id)
  | .getTaskDispatch => .getTaskDispatch (rv.lookupTask req fun id => do
      let d ← rv.tasks.dispatches.lookup id
      pure (d, rv.review.fixes.map (·.dispatch id), rv.preDispatch id))
  | .getTaskDispatchReviewRange => .getTaskDispatchReviewRange (rv.lookupTask req fun id => do
      guard (rv.groupMembers.contains id)
      rv.review.dispatchRange)
  | .getTaskDispatchValidate => .getTaskDispatchValidate (rv.lookupTask req fun id => do
      pure (rv.review.validFix id, ← rv.tasks.validation.lookup id, ← rv.tasks.receipts.lookup id))
  | .getTaskIntegration => .getTaskIntegration (rv.lookupTask req fun id => (rv.tasks.receipts.lookup id).join)
  | .getTaskEvidenceCleanup => .getTaskEvidenceCleanup (rv.lookupTask req fun id => rv.tasks.cleanup.lookup id)
  | .getGroup => .getGroup (rv.groupLease, rv.groupMembers, rv.checkpoint, rv.mirrors, rv.groupBranch)
  | .getGroupEvidenceCleanup => .getGroupEvidenceCleanup rv.groupCleanup
  | .getIntegration => .getIntegration (rv.target, rv.reserved)
  | .getIntegrationExecution => .getIntegrationExecution rv.historicalExec
  | .getIntegrationObservation => .getIntegrationObservation (rv.target, rv.observationExpiry)
  | .getResiduals => .getResiduals rv.residuals
  | .getResidualItem => .getResidualItem rv.residualItem
  | .getReviewPlan => .getReviewPlan (rv.review.plan, rv.review.window.map (·.revision), rv.review.slots.map (·.batch))
  | .getReviewBatch => .getReviewBatch (rv.runtimeBatches, rv.review.active, rv.review.slots.map (·.batch))
  | .getReviewBatchView =>
    .getReviewBatchView (rv.review.active, rv.review.slots, rv.review.pending, rv.review.window, rv.compactionWarning)
  | .getReviewRun => .getReviewRun (rv.frozenRuns, (rv.review.active.map (·.runs)).getD [], rv.review.copies, rv.compactionWarning)
  | .getReviewEvidence => .getReviewEvidence (rv.review.originals, rv.review.copies)
  | .getReviewEvidenceIncremental => .getReviewEvidenceIncremental (rv.review.chain, (rv.review.active.map (·.changes)).getD [])
  | .getReviewEvidenceStatus => .getReviewEvidenceStatus (rv.publication.status,
      eval ⟨Machines.ReviewFindings.reviewFindingsMachine, fun _ => 0, rv.reviewFindings, [], []⟩
        Machines.ReviewFindings.pendingE, rv.reviewMechanical)
  | .getReviewProgress => .getReviewProgress (rv.groupMembers, rv.review.window, rv.reviewGoals, rv.reviewGateCleared)
  | .getPublication => .getPublication rv.publication
  | .getIssuesIndex => .getIssuesIndex (rv.issueImport, rv.documents.filter (·.boundToIssue))
  | .getEvents => .getEvents (rv.events.page req.cursor)
  | .getAllEvents => .getAllEvents (rv.events.page req.cursor)
  | .getProjectEventsHistory => .getProjectEventsHistory rv.events.history
  | .getAllEventsHistory => .getAllEventsHistory rv.events.history
  | .getHosts => .getHosts rv.hosts
  | .getStartOrder => .getStartOrder (match rv.metadata.orderDirectory.find? (·.orderID == req.orderID) with
      | some row => .found row
      | none => .notFound)
  | .queryReviewsMembers => .queryReviewsMembers (rv.groupMembers, rv.publication.world)
  | .queryCheck => .queryCheck (rv.cardManagement, rv.taskDetails, rv.outcomes, rv.compactionWarning)
  | .querySnapshot => .querySnapshot (rv.taskDetails, rv.documents ++ rv.metadata.standaloneDocs, rv.groupMembers)
  | .queryGroupFacts => .queryGroupFacts (rv.groupMembers, rv.memberOutcomes, rv.tasks.integrations.filter (fun e => rv.groupMembers.contains e.1))
  | .queryIssuesResultsView =>
    .queryIssuesResultsView (rv.outcomes, rv.issueSys, rv.documents)
  | .embeddedTaskAccess => .embeddedTaskAccess (rv.taskList.map (fun _ => rv.tasks.access))
  | .embeddedSubscribe => .embeddedSubscribe (rv.events.page req.cursor).subscribe
  | .embeddedSubscribeAll => .embeddedSubscribeAll (rv.events.page req.cursor).subscribe

def execRead (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection := {}) : ProdReadOutput :=
  selectRead (readView p) req entry

/-- Read-only execution step for all 47 read entries: strictly returns `(p, out)`
with ZERO mutation to any storage surface. -/
def readOnlyQuery (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection := {}) : ProdState × ProdReadOutput :=
  (p, execRead entry p req)

end KanderFormal.Proofs.UnifiedWorkflowRefinement

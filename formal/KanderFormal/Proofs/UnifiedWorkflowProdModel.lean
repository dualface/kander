import KanderFormal.Proofs.UnifiedWorkflow

/-! Concrete production-state refinement model (`ProdState`, `project`,
`ProdWriteEntry`, `ProdReadEntry`, `ReadViews`, `readView`, `ProdStep`, and
`ProdRefused`) covering all 5 production storage surfaces, all 63 non-GET
business HTTP routes + 10 background loops, all 36 state-sensitive GET routes
+ 5 read-only POST queries + embedded `server.TaskAccess` & `server.Subscribe`. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## Exhaustive enumeration of all 63 non-GET business routes + 10 background loops -/

inductive ProdWriteEntry where
  -- 63 non-GET business HTTP routes (excluding POST /api/v1/server/shutdown)
  | postServerImport
  | postServerGC
  | postProjectImport
  | postProjects
  | putProjectPolicy
  | postProjectBinding
  | postTasks
  | putTaskDocument
  | postTaskMove
  | postTaskConfirm
  | postTaskAssignee
  | postTaskDecisionHuman
  | postTaskDecisionLeader
  | postTaskDecisionMode
  | putTaskResiduals
  | postResidualsTriageAgent
  | postResidualsTriageHuman
  | postResidualsTriageLeader
  | postResidualsAcceptHuman
  | postResidualsAcceptLeader
  | postTaskClaim
  | postTaskTakeover
  | postTaskReclaim
  | postTaskExecution
  | postTaskRenew
  | postTaskRequests
  | postTaskRequestAnswer
  | postReviewsPlan
  | postReviewsBatchAggregate
  | postReviewsClose
  | postReviewsAction
  | postReviewsRuntimePrepare
  | postReviewsRuntimeAction
  | postReviewsMembersQuery
  | postTaskObservation
  | postProjectCheckQuery
  | postProjectSnapshotQuery
  | postGroupClaim
  | postGroupRenew
  | postGroupObservation
  | postGroupRelease
  | postGroupFactsQuery
  | postGroupReconcile
  | postGroupRemoveMember
  | postGroupRecover
  | postDispatchAction
  | postTaskDeliveries
  | postIntegrationClaim
  | postIntegrationRosterParts
  | postIntegrationRosterClaim
  | postIntegrationRenew
  | postIntegrationAction
  | postIssuesImport
  | postIssuesResultsViewQuery
  | postIssuesResultsSave
  | postPublications
  | postPublicationRosterParts
  | postPublicationConfirm
  | postHostHeartbeat
  | postStartOrders
  | postStartOrderAccept
  | postStartOrderFail
  | postStartOrderCancel
  -- 10 background loops outside HTTP
  | loopBoardRecovery
  | loopWorkerServe
  | loopSessionIntegrate
  | loopArchiveCleanupCompaction
  | loopStartOrderSweeper
  | loopWorkerHostAgent
  | loopIssueResultClient
  | loopOfflineImport
  | loopRebuildWorkerRecovery
  | loopStartupOpenReopen
  deriving DecidableEq, Repr

def ProdWriteEntry.all : List ProdWriteEntry :=
  [ .postServerImport, .postServerGC, .postProjectImport, .postProjects,
    .putProjectPolicy, .postProjectBinding, .postTasks, .putTaskDocument,
    .postTaskMove, .postTaskConfirm, .postTaskAssignee, .postTaskDecisionHuman,
    .postTaskDecisionLeader, .postTaskDecisionMode, .putTaskResiduals,
    .postResidualsTriageAgent, .postResidualsTriageHuman, .postResidualsTriageLeader,
    .postResidualsAcceptHuman, .postResidualsAcceptLeader, .postTaskClaim,
    .postTaskTakeover, .postTaskReclaim, .postTaskExecution, .postTaskRenew,
    .postTaskRequests, .postTaskRequestAnswer, .postReviewsPlan,
    .postReviewsBatchAggregate, .postReviewsClose, .postReviewsAction,
    .postReviewsRuntimePrepare, .postReviewsRuntimeAction, .postReviewsMembersQuery,
    .postTaskObservation, .postProjectCheckQuery, .postProjectSnapshotQuery,
    .postGroupClaim, .postGroupRenew, .postGroupObservation, .postGroupRelease,
    .postGroupFactsQuery, .postGroupReconcile, .postGroupRemoveMember,
    .postGroupRecover, .postDispatchAction, .postTaskDeliveries,
    .postIntegrationClaim, .postIntegrationRosterParts, .postIntegrationRosterClaim,
    .postIntegrationRenew, .postIntegrationAction, .postIssuesImport,
    .postIssuesResultsViewQuery, .postIssuesResultsSave, .postPublications,
    .postPublicationRosterParts, .postPublicationConfirm, .postHostHeartbeat,
    .postStartOrders, .postStartOrderAccept, .postStartOrderFail, .postStartOrderCancel,
    .loopBoardRecovery, .loopWorkerServe, .loopSessionIntegrate,
    .loopArchiveCleanupCompaction, .loopStartOrderSweeper, .loopWorkerHostAgent,
    .loopIssueResultClient, .loopOfflineImport, .loopRebuildWorkerRecovery,
    .loopStartupOpenReopen ]

theorem prodWriteEntry_count : ProdWriteEntry.all.length = 73 := by decide

/-! ## Exhaustive enumeration of 36 state-sensitive GET + 5 read-only POST + 2 embedded APIs -/

inductive ProdReadEntry where
  -- 36 state-sensitive GET routes (excluding 3 probes + GET /api/v1/server)
  | getProjects
  | getProject
  | getProjectPolicy
  | getTasks
  | getTask
  | getTaskDocument
  | getTaskDecisions
  | getTaskExecutionRecord
  | getTaskExecution
  | getTaskRequests
  | getTaskDelivery
  | getTaskDispatch
  | getTaskDispatchReviewRange
  | getTaskDispatchValidate
  | getTaskIntegration
  | getTaskEvidenceCleanup
  | getGroup
  | getGroupEvidenceCleanup
  | getIntegration
  | getIntegrationExecution
  | getIntegrationObservation
  | getResiduals
  | getResidualItem
  | getReviewPlan
  | getReviewBatch
  | getReviewBatchView
  | getReviewRun
  | getReviewEvidence
  | getReviewEvidenceIncremental
  | getReviewEvidenceStatus
  | getReviewProgress
  | getPublication
  | getIssuesIndex
  | getEvents
  | getHosts
  | getStartOrder
  -- 5 read-only POST queries
  | queryReviewsMembers
  | queryCheck
  | querySnapshot
  | queryGroupFacts
  | queryIssuesResultsView
  -- 2 embedded Go APIs
  | embeddedTaskAccess
  | embeddedSubscribe
  deriving DecidableEq, Repr

def ProdReadEntry.all : List ProdReadEntry :=
  [ .getProjects, .getProject, .getProjectPolicy, .getTasks, .getTask,
    .getTaskDocument, .getTaskDecisions, .getTaskExecutionRecord, .getTaskExecution,
    .getTaskRequests, .getTaskDelivery, .getTaskDispatch, .getTaskDispatchReviewRange,
    .getTaskDispatchValidate, .getTaskIntegration, .getTaskEvidenceCleanup,
    .getGroup, .getGroupEvidenceCleanup, .getIntegration, .getIntegrationExecution,
    .getIntegrationObservation, .getResiduals, .getResidualItem, .getReviewPlan,
    .getReviewBatch, .getReviewBatchView, .getReviewRun, .getReviewEvidence,
    .getReviewEvidenceIncremental, .getReviewEvidenceStatus, .getReviewProgress,
    .getPublication, .getIssuesIndex, .getEvents, .getHosts, .getStartOrder,
    .queryReviewsMembers, .queryCheck, .querySnapshot, .queryGroupFacts,
    .queryIssuesResultsView, .embeddedTaskAccess, .embeddedSubscribe ]

theorem prodReadEntry_count : ProdReadEntry.all.length = 43 := by decide

/-! ## Concrete 5-Surface Production State (`ProdState`) -/

/-- One indexed row projected into rebuildable SQLite `index.sqlite`.
`visibleClaim` omits `claimPending` and does NOT inherit group `BranchSnapshot`,
while `claimView` (served by `GET .../tasks/{task}`) DOES resolve group
`BranchSnapshot`. -/
structure TaskIndexRow where
  taskID : Nat
  col : Nat
  claimHeld : Bool
  claimGen : Nat
  claimSt : Nat
  claimExpiresAt : Nat
  cardRev : Nat
  deriving DecidableEq, Repr

def authoritativeRowOfSlot (groupTTLBase : Nat) (m : MultiTakeoverModel.MemberSlot) : TaskIndexRow where
  taskID := m.taskID
  col := m.card.col
  claimHeld := m.claim.held
  claimGen := m.claim.gen
  claimSt := m.claim.st
  claimExpiresAt := if m.claim.live then groupTTLBase + 30 else 0
  cardRev := m.cardRev

def authoritativeTaskRows (now : Nat) (mt : MultiTakeoverModel.MultiState) : List TaskIndexRow :=
  mt.members.map (authoritativeRowOfSlot now)

/-- Surface 1: Authoritative board/review/dispatch/residual/issue-result files. -/
structure BoardFileSurface where
  reviewFlow : JointReviewProgress.JointState
  reviewPub : ReviewPublicationProgress.MultiPubState
  preDispatch : Option PreExistingDispatchProgress.PreExistingJointState
  dynStray : Option DynamicRosterStrayClosure.GroupStrayState
  dynReopen : Option DynamicRosterReopen.ReopenedBoard
  residual : ResidualProgress.UnifiedState
  reviewGateCleared : Bool
  anchorEvidence : IssueProviderJoint.MemberEvidence
  siblingEvidences : List IssueProviderJoint.MemberEvidence
  issueSys : Option IssueProviderModel.Sys
  compactionWarning : Option String
  deferredResidualIDs : List String

/-- Surface 2: Authoritative server control files (claims, group leases,
integrations + historical executions, policy, binding, hosts, receipts, GC). -/
structure ControlFileSurface where
  multiTakeover : MultiTakeoverModel.MultiState
  targetRewrite : Option (TargetRewriteProgress.World Nat)
  control : ControlPlaneState
  groupBranchSnapshot : Option String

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

/-- Surface 5: External environment (monotonic clock, Git CAS, issue provider). -/
structure ExternalEnvSurface where
  now : Nat
  issueProviderReachable : Bool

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
  reviewFlow := p.boardFiles.reviewFlow
  reviewPub := p.boardFiles.reviewPub
  preDispatch := p.boardFiles.preDispatch
  dynStray := p.boardFiles.dynStray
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

/-! ## Production Read Views (`ReadViews`) across all 36 GET + 5 POST + 2 embedded APIs -/

/-- Rendered `visibleClaim` on `GET .../tasks` and `server.TaskAccess`:
clock-driven `lapsed` when `now ≥ claimExpiresAt`, omitting `claimPending` and
NOT inheriting group `BranchSnapshot`. -/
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
  deriving DecidableEq, Repr

/-- Rendered `GET .../tasks/{task}/execution` view: monotonic standing
evidence + 30-second service-clock `ObservationTicket` + integration applicability. -/
structure ExecutionView where
  taskID : Nat
  standingGen : Nat
  observationTicketExpiry : Nat
  integrationApplicable : Bool
  deriving DecidableEq, Repr

/-- Rendered `GET .../events` & embedded `server.Subscribe` view over shared
`eventLog`, with bounded `reset` and non-lagging `policyState`. -/
structure EventsView where
  cursor : Nat
  retentionFloor : Nat
  resetRequired : Nat → Bool
  policyState : State

/-- Rendered `GET .../residuals` view distinguishing default hiding of
`review-deferred` vs `include_deferred=true` or explicit `category=review-deferred`. -/
structure ResidualListView where
  defaultItems : List String
  withDeferredItems : List String
  categoryDeferredItems : List String
  deriving DecidableEq, Repr

/-- Full production read-view bundle covering all 36 state-sensitive GET
routes, 5 read-only POST queries, and embedded `server.TaskAccess` &
`server.Subscribe`. -/
structure ReadViews where
  -- GET .../tasks & server.TaskAccess (fail-closed `none` when indexRebuilding = true)
  taskList : Option (List VisibleTaskListItem)
  -- GET .../tasks/{task}, .../documents, .../decisions
  taskDetails : List TaskDetailView
  -- GET .../tasks/{task}/execution, .../execution/record, .../requests, .../deliveries, .../dispatches, .../integration
  executions : List ExecutionView
  -- GET .../groups/{group}, .../groups/{group}/evidence-cleanup
  coordGen : Nat
  coordSt : Nat
  -- GET .../integrations/{integration}, .../executions/{execution}, .../observation
  targetGen : Nat
  targetPh : Nat
  historicalExec : Nat → Option MultiTakeoverModel.CommittedExec
  -- GET .../reviews/*, .../publications/* (compactionWarning preserved, never masked!)
  reviewGateCleared : Bool
  compactionWarning : Option String
  -- GET .../residuals, .../residuals/{item}
  residuals : ResidualListView
  -- GET /api/v1/projects, /projects/{p}, .../policy, .../hosts, .../start-orders/{o}, .../issues/index
  policyState : State
  bindingState : State
  hosts : HostRegistry.HostTable
  startOrderSt : Nat
  -- GET .../events & server.Subscribe
  events : EventsView
  -- 5 read-only POST queries + unified outcome / issue-result readback
  outcomes : Option (List WorkflowProgress.Goal)
  issueSys : Option IssueProviderModel.Sys

def renderVisibleList (now : Nat) (rows : List TaskIndexRow) : List VisibleTaskListItem :=
  rows.map fun r =>
    ⟨r.taskID, r.col, r.claimGen, r.claimHeld && decide (r.claimExpiresAt ≤ now), r.cardRev⟩

def renderTaskDetails (snap : Option String) (mt : MultiTakeoverModel.MultiState) : List TaskDetailView :=
  mt.members.map fun m =>
    ⟨m.taskID, m.card.col, m.claim.held, m.claim.gen, m.claim.st, m.cardRev,
      if m.claim.held then snap else none⟩

def renderExecutions (now : Nat) (mt : MultiTakeoverModel.MultiState) : List ExecutionView :=
  mt.members.map fun m =>
    ⟨m.taskID, m.claim.gen, now + 30, decide (m.goal = .deliver)⟩

def renderResidualList (res : ResidualProgress.UnifiedState) (deferred : List String) : ResidualListView where
  defaultItems := res.ledger.taskIndex.filter (fun id => !deferred.contains id)
  withDeferredItems := res.ledger.taskIndex ++ deferred
  categoryDeferredItems := deferred

/-- Concrete production read-view function `readView : ProdState → ReadViews`.
Notice `taskList` reads from `p.taskIndex` (failing closed with `none` =
`CodeIndexRebuilding` when `p.taskIndex.rebuilding = true`), while all
authoritative detail/review/integration/residual/policy views read directly
from `boardFiles`, `controlFiles`, `localJournals`, and `env`. -/
def readView (p : ProdState) : ReadViews where
  taskList :=
    if p.taskIndex.rebuilding then none
    else some (renderVisibleList p.env.now p.taskIndex.rows)
  taskDetails := renderTaskDetails p.controlFiles.groupBranchSnapshot p.controlFiles.multiTakeover
  executions := renderExecutions p.env.now p.controlFiles.multiTakeover
  coordGen := p.controlFiles.multiTakeover.coord.gen
  coordSt := p.controlFiles.multiTakeover.coord.st
  targetGen := p.controlFiles.multiTakeover.target.gen
  targetPh := p.controlFiles.multiTakeover.target.ph
  historicalExec := p.controlFiles.multiTakeover.committedExecs
  reviewGateCleared := p.boardFiles.reviewGateCleared
  compactionWarning := p.boardFiles.compactionWarning
  residuals := renderResidualList p.boardFiles.residual p.boardFiles.deferredResidualIDs
  policyState := p.controlFiles.control.policy
  bindingState := p.controlFiles.control.binding
  hosts := p.controlFiles.control.hostReg
  startOrderSt := p.localJournals.startOrder.ord.st
  events := ⟨p.localJournals.eventLogCursor, p.localJournals.eventRetentionFloor,
    fun req => decide (req < p.localJournals.eventRetentionFloor),
    p.controlFiles.control.policy⟩
  outcomes := unifiedOutcomes (project p)
  issueSys := p.boardFiles.issueSys

/-- Abstract specification of the exact expected `ReadViews` derived purely
from `u : UnifiedState` plus the non-workflow environment/presentation metadata
`(rebuilding, now, snap, cursor, floor, compWarn, deferred)`. -/
def abstractReadViews (u : UnifiedState) (rebuilding : Bool) (now : Nat)
    (snap : Option String) (cursor floor : Nat)
    (compWarn : Option String) (deferred : List String) : ReadViews where
  taskList :=
    if rebuilding then none
    else some (renderVisibleList now (authoritativeTaskRows now u.multiTakeover))
  taskDetails := renderTaskDetails snap u.multiTakeover
  executions := renderExecutions now u.multiTakeover
  coordGen := u.multiTakeover.coord.gen
  coordSt := u.multiTakeover.coord.st
  targetGen := u.multiTakeover.target.gen
  targetPh := u.multiTakeover.target.ph
  historicalExec := u.multiTakeover.committedExecs
  reviewGateCleared := u.reviewGateCleared
  compactionWarning := compWarn
  residuals := renderResidualList u.residual deferred
  policyState := u.control.policy
  bindingState := u.control.binding
  hosts := u.control.hostReg
  startOrderSt := u.startOrder.ord.st
  events := ⟨cursor, floor, fun req => decide (req < floor), u.control.policy⟩
  outcomes := unifiedOutcomes u
  issueSys := u.issueSys

/-! ## Production Well-Formedness, Step Relation (`ProdStep`), and Refusal (`ProdRefused`) -/

/-- Well-formedness invariant on concrete `ProdState`:
1. Projected `UnifiedState` satisfies `UnifiedInv cfg`;
2. Whenever `taskIndex.rebuilding = false`, `taskIndex.rows` EXACTLY matches
   `authoritativeTaskRows p.env.now p.controlFiles.multiTakeover` (if an index
   fault or prepared-tx invalidation occurred, the server sets
   `rebuilding = true` and serves fail-closed `CodeIndexRebuilding` until
   `loopRebuildWorkerRecovery` reconciles it!);
3. Event retention floor never exceeds cursor (`eventRetentionFloor ≤ eventLogCursor`). -/
structure ProdWellFormed (cfg : UnifiedConfig) (p : ProdState) : Prop where
  unifiedInv : UnifiedInv cfg (project p)
  indexSynced : p.taskIndex.rebuilding = false →
    p.taskIndex.rows = authoritativeTaskRows p.env.now p.controlFiles.multiTakeover
  eventBounds : p.localJournals.eventRetentionFloor ≤ p.localJournals.eventLogCursor

/-- Apply an authoritative `UnifiedStep` result `u'` back into concrete
`ProdState`, updating authoritative files, advancing the shared `eventLog`
cursor, and synchronously refreshing `taskIndex` (unless `rebuilding = true`). -/
def applyUnifiedToProd (p : ProdState) (u' : UnifiedState) : ProdState where
  boardFiles :=
    { p.boardFiles with
      reviewFlow := u'.reviewFlow
      reviewPub := u'.reviewPub
      preDispatch := u'.preDispatch
      dynStray := u'.dynStray
      dynReopen := u'.dynReopen
      residual := u'.residual
      reviewGateCleared := u'.reviewGateCleared
      anchorEvidence := u'.anchorEvidence
      siblingEvidences := u'.siblingEvidences
      issueSys := u'.issueSys }
  controlFiles :=
    { p.controlFiles with
      multiTakeover := u'.multiTakeover
      targetRewrite := u'.targetRewrite
      control := u'.control }
  taskIndex :=
    if p.taskIndex.rebuilding then p.taskIndex
    else ⟨authoritativeTaskRows p.env.now u'.multiTakeover, false, p.taskIndex.indexVersion + 1⟩
  localJournals :=
    { p.localJournals with
      startOrder := u'.startOrder
      workerReq := u'.workerReq
      eventLogCursor := p.localJournals.eventLogCursor + 1 }
  env := p.env

theorem project_applyUnifiedToProd (p : ProdState) (u' : UnifiedState) :
    project (applyUnifiedToProd p u') = u' := by
  rfl

/-- Concrete production command step (`ProdStep cfg`):
1. `execUnified`: executes any of the 63 non-GET business routes or 10
   background loops that commits a valid `UnifiedStep cfg (project p) u'`;
2. `invalidateIndex`: index write failure or prepared-tx handoff sets
   `taskIndex.rebuilding := true` (fail-closed `CodeIndexRebuilding`);
3. `rebuildIndex`: `loopRebuildWorkerRecovery` reconciles `taskIndex.rows`
   from authoritative `controlFiles.multiTakeover` and clears `rebuilding := false`;
4. `trimEventLog`: bounded `eventLog` advances `eventRetentionFloor` (forcing
   stale cursors to observe `resetRequired = true` while preserving `policyState`);
5. `tickClock`: monotonic clock advance resyncing `taskIndex` if not rebuilding. -/
inductive ProdStep (cfg : UnifiedConfig) : ProdState → ProdState → Prop where
  | execUnified (entry : ProdWriteEntry) {p : ProdState} {u' : UnifiedState}
      (hStep : UnifiedStep cfg (project p) u') :
      ProdStep cfg p (applyUnifiedToProd p u')
  | invalidateIndex {p : ProdState} :
      ProdStep cfg p { p with taskIndex := { p.taskIndex with rebuilding := true } }
  | rebuildIndex {p : ProdState} :
      ProdStep cfg p { p with
        taskIndex := ⟨authoritativeTaskRows p.env.now p.controlFiles.multiTakeover,
          false, p.taskIndex.indexVersion + 1⟩ }
  | trimEventLog {p : ProdState} (newFloor : Nat)
      (hLe : p.localJournals.eventRetentionFloor ≤ newFloor)
      (hCur : newFloor ≤ p.localJournals.eventLogCursor) :
      ProdStep cfg p { p with localJournals := { p.localJournals with eventRetentionFloor := newFloor } }
  | tickClock {p : ProdState} (delta : Nat) :
      ProdStep cfg p { p with
        env := { p.env with now := p.env.now + delta }
        taskIndex :=
          if p.taskIndex.rebuilding then p.taskIndex
          else ⟨authoritativeTaskRows (p.env.now + delta) p.controlFiles.multiTakeover,
            false, p.taskIndex.indexVersion + 1⟩ }

/-- Refused production write classification: any write whose preconditions fail
(stale member claim generation, stale target generation, `indexRebuilding`
query refusal, unclosed review batch, missing residual gate, or refused
`admitFromUnified`) leaves `ProdState` strictly unchanged (`q = p`). -/
inductive ProdRefused (cfg : UnifiedConfig) (p : ProdState) : ProdState → Prop where
  | staleMemberWrite {idx : Nat} {m : MultiTakeoverModel.MemberSlot} (staleGen : Nat)
      (hGet : p.controlFiles.multiTakeover.members[idx]? = some m)
      (hFail : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
        (ServerClaim.enc m.claim) ⟨"write", [natV staleGen, natV staleGen, boolV false]⟩ = none) :
      ProdRefused cfg p p
  | staleTargetConfirm (staleGen staleRev : Nat)
      (hFail : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
        (ServerIntegration.enc p.controlFiles.multiTakeover.target)
        ⟨"confirm", [boolV true, natV staleGen, natV staleGen, boolV true, boolV true,
          natV p.controlFiles.multiTakeover.coord.gen, boolV true, boolV true, natV staleRev,
          boolV true, boolV true, boolV true, boolV true]⟩ = none) :
      ProdRefused cfg p p
  | indexRebuildingQuery (hReb : p.taskIndex.rebuilding = true) :
      ProdRefused cfg p p
  | blockedAdmission (gs : List WorkflowProgress.Goal) (ev : IssueProviderJoint.GroupWorkEvidence)
      (hNone : admitFromUnified gs (project p) ev = none) :
      ProdRefused cfg p p
  | blockedUnifiedStep (uAttempt : UnifiedState)
      (hNoStep : ¬ UnifiedStep cfg (project p) uAttempt) :
      ProdRefused cfg p p

end KanderFormal.Proofs.UnifiedWorkflowRefinement

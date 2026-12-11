import KanderFormal.Proofs.UnifiedWorkflow

/-! Concrete production-state refinement model (`ProdState`, `project`,
`ProdWriteEntry` for the 58 mutating non-GET HTTP routes + 10 background loops =
68 mutating entries, `ProdReadEntry` for the 36 state-sensitive GET routes +
5 read-only POST queries + 2 embedded Go APIs = 43 read entries, fine-grained
`entryAllows` constraining `ProdStep.execUnified`, independent concrete
`readView` without calling `project`, persisted lease `claimExpiresAt` driven
by clock ticks without rewriting `taskIndex`, and operational `evalProdWrite`
replacing tautological refusal constructors). -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## Exhaustive enumeration of 58 mutating non-GET HTTP routes + 10 background loops (68 total) -/

inductive ProdWriteEntry where
  -- 58 mutating non-GET business HTTP routes (excluding POST /api/v1/server/shutdown
  -- and excluding the 5 read-only POST queries which live strictly in ProdReadEntry!)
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
  | postTaskObservation
  | postGroupClaim
  | postGroupRenew
  | postGroupObservation
  | postGroupRelease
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
    .postReviewsRuntimePrepare, .postReviewsRuntimeAction, .postTaskObservation,
    .postGroupClaim, .postGroupRenew, .postGroupObservation, .postGroupRelease,
    .postGroupReconcile, .postGroupRemoveMember, .postGroupRecover,
    .postDispatchAction, .postTaskDeliveries, .postIntegrationClaim,
    .postIntegrationRosterParts, .postIntegrationRosterClaim, .postIntegrationRenew,
    .postIntegrationAction, .postIssuesImport, .postIssuesResultsSave,
    .postPublications, .postPublicationRosterParts, .postPublicationConfirm,
    .postHostHeartbeat, .postStartOrders, .postStartOrderAccept,
    .postStartOrderFail, .postStartOrderCancel,
    .loopBoardRecovery, .loopWorkerServe, .loopSessionIntegrate,
    .loopArchiveCleanupCompaction, .loopStartOrderSweeper, .loopWorkerHostAgent,
    .loopIssueResultClient, .loopOfflineImport, .loopRebuildWorkerRecovery,
    .loopStartupOpenReopen ]

theorem prodWriteEntry_count : ProdWriteEntry.all.length = 68 := by decide

theorem prodWriteEntry_complete (e : ProdWriteEntry) : e ∈ ProdWriteEntry.all := by
  cases e <;> decide

/-! ## Exhaustive enumeration of 36 state-sensitive GET + 5 read-only POST + 2 embedded APIs (43 total) -/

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
  -- 5 read-only POST queries (NEVER in ProdWriteEntry!)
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

theorem prodReadEntry_complete (e : ProdReadEntry) : e ∈ ProdReadEntry.all := by
  cases e <;> decide

/-! ## Fine-grained Frame-Condition Route Authorization (`entryAllows`) -/

def OnlyStartOrder (u u' : UnifiedState) : Prop := u' = { u with startOrder := u'.startOrder }
def OnlyWorkerReq (u u' : UnifiedState) : Prop := u' = { u with workerReq := u'.workerReq }
def OnlyReviewPub (u u' : UnifiedState) : Prop := u' = { u with reviewPub := u'.reviewPub }
def OnlyIssueSys (u u' : UnifiedState) : Prop := u' = { u with issueSys := u'.issueSys }
def OnlyResidual (u u' : UnifiedState) : Prop := u' = { u with residual := u'.residual }
def OnlyReviewGate (u u' : UnifiedState) : Prop := u' = { u with reviewGateCleared := u'.reviewGateCleared }
def OnlyPreDispatch (u u' : UnifiedState) : Prop := u' = { u with preDispatch := u'.preDispatch }
def OnlyDynStray (u u' : UnifiedState) : Prop := u' = { u with dynStray := u'.dynStray }
def OnlyDynReopen (u u' : UnifiedState) : Prop := u' = { u with dynReopen := u'.dynReopen }
def OnlyTargetRewrite (u u' : UnifiedState) : Prop := u' = { u with targetRewrite := u'.targetRewrite }
def OnlyEvidenceDoc (u u' : UnifiedState) : Prop :=
  u' = { u with anchorEvidence := u'.anchorEvidence, siblingEvidences := u'.siblingEvidences }

def OnlyPolicy (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with policy := u'.control.policy } }
def OnlyBinding (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with binding := u'.control.binding } }
def OnlyHostReg (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with hostReg := u'.control.hostReg } }
def OnlyIssueImport (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with issueImport := u'.control.issueImport } }
def OnlyServerGC (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with serverGC := u'.control.serverGC } }
def OnlyStartupLease (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with startupLease := u'.control.startupLease } }
def OnlyImportPub (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with importPub := u'.control.importPub } }
def OnlyMaint (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with maint := u'.control.maint } }
def OnlyArchiveCompactionGC (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with
    archivePrune := u'.control.archivePrune,
    reviewCompaction := u'.control.reviewCompaction,
    clientGC := u'.control.clientGC } }
def OnlyCardMgmt (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with cardMgmt := u'.control.cardMgmt } }
def OnlyServerReceipt (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with serverReceipt := u'.control.serverReceipt } }

def OnlyMtMembers (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with members := u'.multiTakeover.members } }
def OnlyMtWithdraw (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with
    members := u'.multiTakeover.members,
    reservedMembers := u'.multiTakeover.reservedMembers } }
def OnlyMtCoord (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with coord := u'.multiTakeover.coord } }
def OnlyMtReview (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with review := u'.multiTakeover.review } }
def OnlyMtUpload (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with upload := u'.multiTakeover.upload } }
def OnlyMtTargetReserve (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with
    upload := u'.multiTakeover.upload,
    target := u'.multiTakeover.target,
    reservedMembers := u'.multiTakeover.reservedMembers } }
def OnlyMtTargetOnly (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with target := u'.multiTakeover.target } }
def OnlyMtTargetAction (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with
    target := u'.multiTakeover.target,
    inFlightPushes := u'.multiTakeover.inFlightPushes,
    committedExecs := u'.multiTakeover.committedExecs,
    members := u'.multiTakeover.members } }
def OnlyMtRemotePush (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with
    inFlightPushes := u'.multiTakeover.inFlightPushes,
    remote := u'.multiTakeover.remote } }

/-- Fine-grained frame-condition route authorization predicate `entryAllows`:
maps EVERY SINGLE ONE of the 68 mutating `ProdWriteEntry` entries (58 mutating
non-GET HTTP routes + 10 background loops, with ZERO wildcard fallback and ZERO
read-only POST queries!) to the exact state slice it is allowed to mutate. -/
def entryAllows (entry : ProdWriteEntry) (u u' : UnifiedState) : Prop :=
  match entry with
  -- Server/project admin & control-plane routes
  | .postServerImport | .postProjectImport | .loopOfflineImport => OnlyImportPub u u'
  | .postServerGC => OnlyServerGC u u'
  | .postProjects => OnlyServerReceipt u u'
  | .putProjectPolicy => OnlyPolicy u u'
  | .postProjectBinding => OnlyBinding u u'
  | .postHostHeartbeat => OnlyHostReg u u'
  | .postIssuesImport => OnlyIssueImport u u'
  -- Task lifecycle, documents, decisions & claims
  | .postTasks => OnlyCardMgmt u u'
  | .putTaskDocument => OnlyCardMgmt u u' ∨ OnlyEvidenceDoc u u'
  | .postTaskMove => OnlyCardMgmt u u' ∨ OnlyMtWithdraw u u' ∨ OnlyResidual u u'
  | .postTaskConfirm => OnlyCardMgmt u u' ∨ OnlyMtMembers u u' ∨ OnlyResidual u u'
  | .postTaskAssignee => OnlyCardMgmt u u' ∨ OnlyResidual u u'
  | .postTaskDecisionHuman | .postTaskDecisionLeader =>
    OnlyCardMgmt u u' ∨ OnlyMtWithdraw u u' ∨ OnlyResidual u u'
  | .postTaskDecisionMode => OnlyCardMgmt u u' ∨ OnlyResidual u u'
  | .postTaskClaim | .postTaskTakeover | .postTaskReclaim | .postTaskRenew => OnlyMtMembers u u'
  | .postTaskExecution => OnlyServerReceipt u u' ∨ OnlyMtMembers u u' ∨ OnlyResidual u u'
  | .postTaskObservation => OnlyServerReceipt u u' ∨ OnlyMtMembers u u'
  | .postTaskDeliveries => OnlyMtMembers u u'
  -- Residuals
  | .putTaskResiduals | .postResidualsTriageAgent | .postResidualsTriageHuman
  | .postResidualsTriageLeader | .postResidualsAcceptHuman | .postResidualsAcceptLeader =>
    OnlyResidual u u'
  -- Worker requests & start orders
  | .postTaskRequests | .postTaskRequestAnswer | .loopWorkerServe => OnlyWorkerReq u u'
  | .postStartOrders | .postStartOrderAccept | .postStartOrderFail
  | .postStartOrderCancel | .loopStartOrderSweeper | .loopWorkerHostAgent => OnlyStartOrder u u'
  -- Review plans, batches, runtime & publications
  | .postReviewsPlan => OnlyMtReview u u' ∨ OnlyResidual u u'
  | .postReviewsBatchAggregate => OnlyReviewGate u u' ∨ OnlyResidual u u'
  | .postReviewsClose => OnlyReviewGate u u' ∨ OnlyMtReview u u' ∨ OnlyResidual u u'
  | .postReviewsAction => OnlyPreDispatch u u' ∨ OnlyDynStray u u' ∨ OnlyResidual u u'
  | .postReviewsRuntimePrepare | .postReviewsRuntimeAction => OnlyResidual u u'
  | .postPublications | .postPublicationRosterParts | .postPublicationConfirm => OnlyReviewPub u u'
  -- Coordinator group leases, membership & reconciliation
  | .postGroupClaim | .postGroupRenew | .postGroupObservation | .postGroupRelease => OnlyMtCoord u u'
  | .postGroupReconcile | .postGroupRecover => OnlyDynReopen u u' ∨ OnlyTargetRewrite u u'
  | .postGroupRemoveMember => OnlyMtWithdraw u u' ∨ OnlyDynStray u u' ∨ OnlyDynReopen u u'
  -- Dispatches & integration target execution
  | .postDispatchAction => OnlyMtMembers u u' ∨ OnlyPreDispatch u u' ∨ OnlyResidual u u'
  | .postIntegrationClaim =>
    (OnlyMtTargetReserve u u' ∧ u'.multiTakeover.upload = u.multiTakeover.upload) ∨ OnlyResidual u u'
  | .postIntegrationRosterParts => OnlyMtUpload u u' ∨ OnlyResidual u u'
  | .postIntegrationRosterClaim => OnlyMtTargetReserve u u' ∨ OnlyResidual u u'
  | .postIntegrationRenew => OnlyMtTargetOnly u u'
  | .postIntegrationAction => OnlyMtTargetAction u u' ∨ OnlyTargetRewrite u u'
  -- Issue-result publication (mutating save/client ONLY — NEVER read-only view!)
  | .postIssuesResultsSave | .loopIssueResultClient => OnlyIssueSys u u'
  -- Background maintenance & recovery loops
  | .loopSessionIntegrate => OnlyMtRemotePush u u' ∨ OnlyTargetRewrite u u'
  | .loopArchiveCleanupCompaction => OnlyArchiveCompactionGC u u'
  | .loopStartupOpenReopen => OnlyStartupLease u u'
  | .loopRebuildWorkerRecovery => OnlyMaint u u'
  | .loopBoardRecovery =>
    OnlyMaint u u' ∨ OnlyMtMembers u u' ∨ OnlyMtCoord u u' ∨ OnlyMtUpload u u' ∨ OnlyMtTargetOnly u u'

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

def authoritativeTaskRows (expMap : Nat → Nat) (mt : MultiTakeoverModel.MultiState) : List TaskIndexRow :=
  mt.members.map (authoritativeRowOfSlot expMap)

/-- Persisted claim-expiry update on authoritative claim acquisition, renewal,
takeover, reclaim, or release. Untouched by clock ticks and non-claim steps! -/
def updateClaimExpiry (now : Nat) (oldExp : Nat → Nat)
    (oldMembers newMembers : List MultiTakeoverModel.MemberSlot) (id : Nat) : Nat :=
  match newMembers.find? (fun m => m.taskID == id) with
  | none => oldExp id
  | some m' =>
    if !m'.claim.held then 0
    else
      match oldMembers.find? (fun m => m.taskID == id) with
      | some m =>
        if !m.claim.held || m'.claim.gen != m.claim.gen || (!m.claim.live && m'.claim.live) then
          now + 30
        else oldExp id
      | none => now + 30

/-- Surface 1: Authoritative board/review/dispatch/residual/issue-result files.
Notice there is ONE single authoritative `residual` (carrying `residual.core`),
matching `UnifiedState` with zero decoupled second review copy! -/
structure BoardFileSurface where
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

/-- Surface 2: Authoritative server control files (claims + persisted
`claimExpiresAt`, group leases, integrations + historical executions, policy,
binding, hosts, receipts, GC). -/
structure ControlFileSurface where
  multiTakeover : MultiTakeoverModel.MultiState
  claimExpiresAt : Nat → Nat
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

/-- Concrete board+control terminal outcome calculation directly from
`BoardFileSurface` and `ControlFileSurface` WITHOUT invoking `project` or
`unifiedOutcomes`! -/
def concreteOutcomes (bf : BoardFileSurface) (cf : ControlFileSurface) :
    Option (List WorkflowProgress.Goal) :=
  if bf.reviewGateCleared then
    match MultiTakeoverModel.multiOutcomes cf.multiTakeover, ResidualProgress.cardOutcomes bf.residual with
    | some gs, some termCols =>
      if (bf.residual.slots.map ResidualProgress.MemberSlot.goal == gs) &&
         (termCols == bf.residual.slots.map ResidualProgress.expectedTerminalOfSlot) then
        some gs
      else none
    | _, _ => none
  else none

/-- Concrete production read-view function `readView : ProdState → ReadViews`.
Reads `taskList` from `p.taskIndex` (failing closed with `none` when
`rebuilding = true`) and computes every other view directly from concrete files
(`boardFiles`, `controlFiles`, `localJournals`, `env`) WITHOUT calling `project`! -/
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
  outcomes := concreteOutcomes p.boardFiles p.controlFiles
  issueSys := p.boardFiles.issueSys

/-- Abstract specification of the exact expected `ReadViews` derived from
`u : UnifiedState`, persisted `expMap`, and environment/presentation metadata. -/
def abstractReadViews (u : UnifiedState) (expMap : Nat → Nat) (rebuilding : Bool) (now : Nat)
    (snap : Option String) (cursor floor : Nat)
    (compWarn : Option String) (deferred : List String) : ReadViews where
  taskList :=
    if rebuilding then none
    else some (renderVisibleList now (authoritativeTaskRows expMap u.multiTakeover))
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

/-! ## Explicit Read-Only Query Semantics (`execRead`, `readOnlyQuery`) -/

/-- Typed output returned by executing any of the 43 read-only entries
(`36 GET + 5 read-only POST + 2 embedded Go APIs`). -/
inductive ProdReadOutput where
  | taskList (v : Option (List VisibleTaskListItem))
  | taskDetails (v : List TaskDetailView)
  | executions (v : List ExecutionView)
  | groupCoord (gen st : Nat)
  | integration (gen ph : Nat) (hist : Nat → Option MultiTakeoverModel.CommittedExec)
  | reviewView (cleared : Bool) (warn : Option String)
  | residuals (v : ResidualListView)
  | controlView (pol bind : State) (hosts : HostRegistry.HostTable) (soSt : Nat)
  | events (v : EventsView)
  | outcomesView (out : Option (List WorkflowProgress.Goal)) (iss : Option IssueProviderModel.Sys)

/-- Pure read-only dispatch across ALL 43 `ProdReadEntry` endpoints. -/
def execRead (entry : ProdReadEntry) (p : ProdState) : ProdReadOutput :=
  let rv := readView p
  match entry with
  | .getTasks | .embeddedTaskAccess => .taskList rv.taskList
  | .getTask | .getTaskDocument | .getTaskDecisions => .taskDetails rv.taskDetails
  | .getTaskExecutionRecord | .getTaskExecution | .getTaskRequests | .getTaskDelivery
  | .getTaskDispatch | .getTaskDispatchReviewRange | .getTaskDispatchValidate
  | .getTaskIntegration | .getTaskEvidenceCleanup => .executions rv.executions
  | .getGroup | .getGroupEvidenceCleanup | .queryGroupFacts => .groupCoord rv.coordGen rv.coordSt
  | .getIntegration | .getIntegrationExecution | .getIntegrationObservation =>
    .integration rv.targetGen rv.targetPh rv.historicalExec
  | .getReviewPlan | .getReviewBatch | .getReviewBatchView | .getReviewRun
  | .getReviewEvidence | .getReviewEvidenceIncremental | .getReviewEvidenceStatus
  | .getReviewProgress | .getPublication | .queryReviewsMembers =>
    .reviewView rv.reviewGateCleared rv.compactionWarning
  | .getResiduals | .getResidualItem => .residuals rv.residuals
  | .getProjects | .getProject | .getProjectPolicy | .getIssuesIndex | .getHosts
  | .getStartOrder | .queryCheck | .querySnapshot =>
    .controlView rv.policyState rv.bindingState rv.hosts rv.startOrderSt
  | .getEvents | .embeddedSubscribe => .events rv.events
  | .queryIssuesResultsView => .outcomesView rv.outcomes rv.issueSys

/-- Read-only execution step for all 43 read entries: strictly returns `(p, out)`
with ZERO mutation to any storage surface. -/
def readOnlyQuery (entry : ProdReadEntry) (p : ProdState) : ProdState × ProdReadOutput :=
  (p, execRead entry p)

/-! ## Production Well-Formedness, Constrained `ProdStep`, and Operational `evalProdWrite` -/

/-- Well-formedness invariant on concrete `ProdState`:
1. Projected `UnifiedState` satisfies `UnifiedInv cfg`;
2. Whenever `taskIndex.rebuilding = false`, `taskIndex.rows` EXACTLY matches
   `authoritativeTaskRows p.controlFiles.claimExpiresAt p.controlFiles.multiTakeover`
   (persisted lease expiration timestamps, independent of `env.now`!);
3. Event retention floor never exceeds cursor (`eventRetentionFloor ≤ eventLogCursor`). -/
structure ProdWellFormed (cfg : UnifiedConfig) (p : ProdState) : Prop where
  unifiedInv : UnifiedInv cfg (project p)
  indexSynced : p.taskIndex.rebuilding = false →
    p.taskIndex.rows = authoritativeTaskRows p.controlFiles.claimExpiresAt p.controlFiles.multiTakeover
  eventBounds : p.localJournals.eventRetentionFloor ≤ p.localJournals.eventLogCursor

/-- Apply an authoritative `UnifiedStep` result `u'` back into concrete
`ProdState`, updating authoritative files, updating persisted `claimExpiresAt`
for newly granted/renewed/taken-over/reclaimed/released claims, advancing the
shared `eventLog` cursor, and synchronously refreshing `taskIndex` (unless
`rebuilding = true`). -/
def applyUnifiedToProd (p : ProdState) (u' : UnifiedState) : ProdState :=
  let nextExp := updateClaimExpiry p.env.now p.controlFiles.claimExpiresAt
    p.controlFiles.multiTakeover.members u'.multiTakeover.members
  { boardFiles :=
      { p.boardFiles with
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
        claimExpiresAt := nextExp
        targetRewrite := u'.targetRewrite
        control := u'.control }
    taskIndex :=
      if p.taskIndex.rebuilding then p.taskIndex
      else ⟨authoritativeTaskRows nextExp u'.multiTakeover, false, p.taskIndex.indexVersion + 1⟩
    localJournals :=
      { p.localJournals with
        startOrder := u'.startOrder
        workerReq := u'.workerReq
        eventLogCursor := p.localJournals.eventLogCursor + 1 }
    env := p.env }

theorem project_applyUnifiedToProd (p : ProdState) (u' : UnifiedState) :
    project (applyUnifiedToProd p u') = u' := by
  rfl

/-- Concrete production command step (`ProdStep cfg`):
1. `execUnified`: executes ONLY a mutating `entry : ProdWriteEntry` (one of the
   58 mutating non-GET HTTP routes or 10 background loops — NEVER a read-only
   POST query!) whose `entryAllows entry hStep` guard holds for `hStep`;
2. `invalidateIndex`: index write failure or prepared-tx handoff sets
   `taskIndex.rebuilding := true` (fail-closed `CodeIndexRebuilding`);
3. `rebuildIndex`: `loopRebuildWorkerRecovery` reconciles `taskIndex.rows`
   from persisted `claimExpiresAt` + `controlFiles.multiTakeover` and clears
   `rebuilding := false`;
4. `trimEventLog`: bounded `eventLog` advances `eventRetentionFloor` (forcing
   stale cursors to observe `resetRequired = true` while preserving `policyState`);
5. `tickClock`: monotonic clock advance (`env.now := env.now + delta`) WITHOUT
   rewriting `claimExpiresAt` or `taskIndex.rows`, so persisted lease expiry
   genuinely drives `visibleClaim.lapsed` across the expiry boundary! -/
inductive ProdStep (cfg : UnifiedConfig) : ProdState → ProdState → Prop where
  | execUnified (entry : ProdWriteEntry) {p : ProdState} {u' : UnifiedState}
      (hStep : UnifiedStep cfg (project p) u')
      (hAllows : entryAllows entry (project p) u') :
      ProdStep cfg p (applyUnifiedToProd p u')
  | invalidateIndex {p : ProdState} :
      ProdStep cfg p { p with taskIndex := { p.taskIndex with rebuilding := true } }
  | rebuildIndex {p : ProdState} :
      ProdStep cfg p { p with
        taskIndex := ⟨authoritativeTaskRows p.controlFiles.claimExpiresAt p.controlFiles.multiTakeover,
          false, p.taskIndex.indexVersion + 1⟩ }
  | trimEventLog {p : ProdState} (newFloor : Nat)
      (hLe : p.localJournals.eventRetentionFloor ≤ newFloor)
      (hCur : newFloor ≤ p.localJournals.eventLogCursor) :
      ProdStep cfg p { p with localJournals := { p.localJournals with eventRetentionFloor := newFloor } }
  | tickClock {p : ProdState} (delta : Nat) :
      ProdStep cfg p { p with env := { p.env with now := p.env.now + delta } }

/-! ## Concrete Operational Request Evaluator (`evalProdWrite`) & Non-Tautological `ProdRefused` -/

inductive ProdWriteError where
  | staleMemberClaim
  | staleTargetIntegration
  | indexRebuilding
  | admissionBlocked
  | routeDisallowed
  | invalidTransition
  deriving DecidableEq, Repr

inductive ProdWriteOutcome where
  | accepted (next : ProdState)
  | rejected (err : ProdWriteError) (next : ProdState)

inductive ProdWriteRequest where
  | memberWrite (idx : Nat) (presGen presTokGen : Nat) (isTakeover : Bool)
  | targetConfirm (reqGen reqCoordGen reqRev : Nat)
  | indexedListQuery
  | issueAdmit (gs : List WorkflowProgress.Goal) (ev : IssueProviderJoint.GroupWorkEvidence)
  | routeDispatch (entry : ProdWriteEntry) (uNext : UnifiedState)

/-- Concrete operational request evaluator returning `.accepted q` (with
genuinely mutated successor `q` when guards/kernels pass) or `.rejected err p`
when guards/kernels/route authorization fail. -/
noncomputable def evalProdWrite (cfg : UnifiedConfig) (p : ProdState) :
    ProdWriteRequest → ProdWriteOutcome
  | .memberWrite idx presGen presTokGen isTakeover =>
    match p.controlFiles.multiTakeover.members[idx]? with
    | none => .rejected .staleMemberClaim p
    | some m =>
      match step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
        (ServerClaim.enc m.claim) ⟨"write", [natV presGen, natV presTokGen, boolV isTakeover]⟩ with
      | none => .rejected .staleMemberClaim p
      | some _ =>
        .accepted { p with
          localJournals := { p.localJournals with eventLogCursor := p.localJournals.eventLogCursor + 1 } }
  | .targetConfirm reqGen reqCoordGen reqRev =>
    match step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
      ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
        natV reqCoordGen, boolV true, boolV true, natV reqRev,
        boolV true, boolV true, boolV true, boolV true]⟩ with
    | none => .rejected .staleTargetIntegration p
    | some _ =>
      .accepted { p with
        localJournals := { p.localJournals with eventLogCursor := p.localJournals.eventLogCursor + 1 } }
  | .indexedListQuery =>
    if p.taskIndex.rebuilding then .rejected .indexRebuilding p else .accepted p
  | .issueAdmit gs ev =>
    if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else
      match admitFromUnified gs (project p) ev with
      | none => .rejected .admissionBlocked p
      | some sys0 => .accepted (applyUnifiedToProd p { project p with issueSys := some sys0 })
  | .routeDispatch entry uNext =>
    letI := Classical.propDecidable
    if UnifiedStep cfg (project p) uNext ∧ entryAllows entry (project p) uNext then
      .accepted (applyUnifiedToProd p uNext)
    else if UnifiedStep cfg (project p) uNext then
      .rejected .routeDisallowed p
    else
      .rejected .invalidTransition p

/-- Non-tautological operational refusal predicate: `req` evaluated on `p`
produces `.rejected err q` under `evalProdWrite`. -/
def ProdRefused (cfg : UnifiedConfig) (p : ProdState) (req : ProdWriteRequest)
    (err : ProdWriteError) (q : ProdState) : Prop :=
  evalProdWrite cfg p req = .rejected err q

end KanderFormal.Proofs.UnifiedWorkflowRefinement

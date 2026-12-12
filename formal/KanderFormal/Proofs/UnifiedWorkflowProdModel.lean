import KanderFormal.Proofs.UnifiedWorkflowModel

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
  | postServerImport | postServerGC | postProjectImport | postProjects
  | putProjectPolicy | postProjectBinding | postTasks | putTaskDocument
  | postTaskMove | postTaskConfirm | postTaskAssignee | postTaskDecisionHuman
  | postTaskDecisionLeader | postTaskDecisionMode | putTaskResiduals | postResidualsTriageAgent
  | postResidualsTriageHuman | postResidualsTriageLeader | postResidualsAcceptHuman | postResidualsAcceptLeader
  | postTaskClaim | postTaskTakeover | postTaskReclaim | postTaskExecution
  | postTaskRenew | postTaskRequests | postTaskRequestAnswer | postReviewsPlan
  | postReviewsBatchAggregate | postReviewsClose | postReviewsAction | postReviewsRuntimePrepare
  | postReviewsRuntimeAction | postTaskObservation | postGroupClaim | postGroupRenew
  | postGroupObservation | postGroupRelease | postGroupReconcile | postGroupRemoveMember
  | postGroupRecover | postDispatchAction | postTaskDeliveries | postIntegrationClaim
  | postIntegrationRosterParts | postIntegrationRosterClaim | postIntegrationRenew | postIntegrationAction
  | postIssuesImport | postIssuesResultsSave | postPublications | postPublicationRosterParts
  | postPublicationConfirm | postHostHeartbeat | postStartOrders | postStartOrderAccept
  | postStartOrderFail | postStartOrderCancel
  -- 10 background loops outside HTTP
  | loopBoardRecovery | loopWorkerServe | loopSessionIntegrate | loopArchiveCleanupCompaction
  | loopStartOrderSweeper | loopWorkerHostAgent | loopIssueResultClient | loopOfflineImport
  | loopRebuildWorkerRecovery | loopStartupOpenReopen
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
  | getProjects | getProject | getProjectPolicy | getTasks
  | getTask | getTaskDocument | getTaskDecisions | getTaskExecutionRecord
  | getTaskExecution | getTaskRequests | getTaskDelivery | getTaskDispatch
  | getTaskDispatchReviewRange | getTaskDispatchValidate | getTaskIntegration | getTaskEvidenceCleanup
  | getGroup | getGroupEvidenceCleanup | getIntegration | getIntegrationExecution
  | getIntegrationObservation | getResiduals | getResidualItem | getReviewPlan
  | getReviewBatch | getReviewBatchView | getReviewRun | getReviewEvidence
  | getReviewEvidenceIncremental | getReviewEvidenceStatus | getReviewProgress | getPublication
  | getIssuesIndex | getEvents | getHosts | getStartOrder
  -- 5 read-only POST queries (NEVER in ProdWriteEntry!)
  | queryReviewsMembers | queryCheck | querySnapshot | queryGroupFacts | queryIssuesResultsView
  -- 2 embedded Go APIs
  | embeddedTaskAccess | embeddedSubscribe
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

/-- A registration must execute the registration family of ProjectBinding.
The binding revision lives here, independently of idempotency receipts. -/
def RegistrationEvent (e : Event) : Prop :=
  e.name ∈ ["registerNew", "registerExisting", "commitFirstBind", "rollbackFirstBind"]

def OnlyProjectRegistration (u v : UnifiedState) : Prop :=
  ∃ p e s, RegistrationEvent e ∧ step ProjectBinding.M p u.control.binding e = some s ∧
    v = { u with control := { u.control with binding := s } }

def OnlyCardMgmtRequestConfirm (u v : UnifiedState) : Prop :=
  ∃ p args s, step CardManagement.M p u.control.cardMgmt ⟨"confirmRequest", args⟩ = some s ∧
    v = { u with control := { u.control with cardMgmt := s } }

def OnlyDeliveryAttestation (u v : UnifiedState) : Prop :=
  ∃ a : Attestation, ∃ m, a.Valid u.multiTakeover m ∧
    v = { u with multiTakeover := a.apply m u.multiTakeover }

def OnlyUnstartedRemoveMember (u v : UnifiedState) : Prop :=
  ∃ r r' m card, ActivePlan u r ∧ u.reviewGateCleared = false ∧
    RosterStep u.multiTakeover r u.reviewPub r' u.reviewPub ∧
    m ∈ u.multiTakeover.members ∧ m.claim.gen = 0 ∧ m.card.col < 2 ∧
    r'.detached = (m.taskID, card) :: r.detached ∧
    v = { u with roster := some r', residual := installWindow u.residual r'.window }

/-- ExecutionLedger is shared by lifecycle and execution handlers. Its
generic field event covers window, session and workspace journal writes. -/
def ledgerOwner (e : Event) : ProdWriteEntry :=
  match e.name with
  | "claim" | "start" => .postTaskClaim
  | "takeover" => .postTaskTakeover
  | "reclaim" => .postTaskReclaim
  | "recover" => .postGroupRecover
  | "relocate" => .postTaskMove
  | "write" => .putTaskDocument
  | _ => .postTaskExecution

def OnlyExecutionLedger (entry : ProdWriteEntry) (u v : UnifiedState) : Prop :=
  ∃ p e s, ledgerOwner e = entry ∧
    step Shell.executionLedger.machine p (u.control.shell .executionLedger) e = some s ∧
    v = { u with control := putShell u.control .executionLedger s }

def OnlyStartOrder (u u' : UnifiedState) : Prop := u' = { u with startOrder := u'.startOrder }
def OnlyWorkerReq (u u' : UnifiedState) : Prop := u' = { u with workerReq := u'.workerReq }
def OnlyRoster (u u' : UnifiedState) : Prop :=
  ∃ r, u'.roster = some r ∧ u' = { u with
    roster := some r, reviewPub := u'.reviewPub,
    residual := installWindow u.residual r.window }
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

/-- The shell contribution to an owning route is exactly one protocol cell.
Execution still requires its actual production event via ControlPlaneStep.shell. -/
def shellOwner : Shell → ProdWriteEntry
  | .coordinator | .coordinatorMember | .coordinatorEvidence | .wrapUpWitness => .postGroupReconcile
  | .clientReviewRuntime | .clientReviewPair => .postReviewsRuntimeAction
  | .clientPublicationRoute | .clientPublicationChecks => .postPublications
  | .reviewFindings | .reviewMechanical => .postReviewsBatchAggregate
  | .executionLedger => .postTaskExecution
  | .clientRebind => .postProjectBinding
  | .clientGCAdmission => .loopArchiveCleanupCompaction
  | .clientLaunchReceipt | .clientLaunchControl | .clientWorktree | .clientContinuation
  | .clientAdoption | .clientResume => .loopWorkerHostAgent
  | .workerHandover | .workerSchedule | .clientCredential | .clientRequestReceipt
  | .clientLocalGuards | .clientEvidence | .clientDelivery => .loopWorkerServe

def OnlyShell (entry : ProdWriteEntry) (u u' : UnifiedState) : Prop :=
  ∃ (k : Shell) (s : State), shellOwner k = entry ∧ u' = { u with control := putShell u.control k s }

def OnlyPolicy (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with policy := u'.control.policy, policyLog := u'.control.policyLog } }
def OnlyBinding (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with binding := u'.control.binding, bindingLog := u'.control.bindingLog } }
def OnlyHostReg (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with hostReg := u'.control.hostReg } }
def OnlyIssueImport (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with issueImport := u'.control.issueImport } }
def OnlyServerGC (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with serverGC := u'.control.serverGC } }
def OnlyStartupLease (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with startupLease := u'.control.startupLease } }
def OnlyImportPub (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with importPub := u'.control.importPub, importLeasePause := u'.control.importLeasePause } }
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

/-- Per-slot member-transition frame condition constraining WHICH fields of a
`MemberSlot` a mutating route may alter. -/
def MemberSlotsRel
    (P : MultiTakeoverModel.MemberSlot → MultiTakeoverModel.MemberSlot → Prop)
    (u u' : UnifiedState) : Prop :=
  OnlyMtMembers u u' ∧
  u'.multiTakeover.members.length = u.multiTakeover.members.length ∧
  ∀ (i : Nat) m m', u.multiTakeover.members[i]? = some m →
    u'.multiTakeover.members[i]? = some m' → m = m' ∨ P m m'

def OnlyMtClaimAcquire (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m.card.col = 1 ∧ m'.card.col = 2 ∧ m'.claim.held = true ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtClaimTakeover (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.card = m.card ∧ m'.claim.st = 2 ∧ m'.claim.gen = m.claim.gen + 1 ∧ m'.claim.live = true ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtClaimReclaim (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m.card.col = 3 ∧ m'.card.col = 2 ∧ m'.claim.st = 2 ∧ m'.claim.gen = m.claim.gen + 1 ∧ m'.claim.live = true ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtClaimRenew (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.card = m.card ∧ m'.claim.st = 2 ∧ m'.claim.gen = m.claim.gen ∧ m'.claim.live = true ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtClaimRelease (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.card = m.card ∧ m.claim.st = 2 ∧ m'.claim.st = 3 ∧ m'.claim.gen = m.claim.gen ∧ m'.claim.live = false ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtClaimExpire (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.card = m.card ∧ m'.claim.st = m.claim.st ∧ m'.claim.gen = m.claim.gen ∧ m.claim.live = true ∧ m'.claim.live = false ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtClaimAudit (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.card = m.card ∧ m'.claim.st = 4 ∧ m'.claim.gen = m.claim.gen + 1 ∧ m'.claim.live = false ∧ m'.cycleBound = false ∧
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult) u u'

def OnlyMtDelivery (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.claim = m.claim ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult ∧
    m'.cardRev = m.cardRev + 1 ∧ m'.card.col = 3) u u'

def OnlyMtDispatch (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.claim = m.claim ∧ m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult ∧
    (m'.card.col = m.card.col ∨ (m.card.col = 3 ∧ m'.card.col = 2))) u u'

def OnlyMtDone (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.card.col = 4 ∧ m'.doneResult.isSome) u u'

def OnlyMtIntakeOrCancel (u u' : UnifiedState) : Prop :=
  MemberSlotsRel (fun m m' =>
    m'.delivery = m.delivery ∧ m'.cardRev = m.cardRev ∧
    m'.dispatch = m.dispatch ∧ m'.doneResult = m.doneResult ∧
    (m'.card.col = 1 ∨ (m'.card.col = 5 ∧ m'.archivedRecord.isSome))) u u'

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
    reservedRef := u'.multiTakeover.reservedRef,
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

/-- Disjoint `ResidualProgress.FlowCore` phase classifiers separating joint
review, paged upload, delivery transfer, intake, wrap dispatch, ledger-only
recording/triage, and final `done` completion. -/
def IsReviewBoard : WorkflowProgress.Board → Prop
  | .intake _ | .review .. => True
  | _ => False

def IsUploadBoard : WorkflowProgress.Board → Prop
  | .uploading .. => True
  | _ => False

def IsTransferBoard : WorkflowProgress.Board → Prop
  | .transfer .. | .received | .racing .. | .wrap .. | .replacement .. => True
  | _ => False

def CoreIsReview : ResidualProgress.FlowCore → Prop
  | .singleBatch b => IsReviewBoard b
  | .jointReview (.delivery b) => IsReviewBoard b
  | .jointReview _ => True

def CoreIsUpload : ResidualProgress.FlowCore → Prop
  | .singleBatch b | .jointReview (.delivery b) => IsUploadBoard b
  | .jointReview _ => False

def CoreIsTransfer : ResidualProgress.FlowCore → Prop
  | .singleBatch b | .jointReview (.delivery b) => IsTransferBoard b
  | .jointReview _ => False

def CoreIsPreDeliveryJoint : ResidualProgress.FlowCore → Prop
  | .jointReview j => ∀ b, j ≠ .delivery b
  | .singleBatch _ => False

def OnlyResLedger (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧ u'.residual.core = u.residual.core ∧ u'.residual.slots = u.residual.slots

def OnlyResJointReview (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧ u'.residual.slots = u.residual.slots ∧
  u'.residual.ledger = u.residual.ledger ∧ CoreIsReview u.residual.core ∧
  (CoreIsReview u'.residual.core ∨ CoreIsPreDeliveryJoint u.residual.core)

def OnlyResUpload (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧ u'.residual.slots = u.residual.slots ∧
  u'.residual.ledger = u.residual.ledger ∧
  (CoreIsUpload u.residual.core ∨ CoreIsUpload u'.residual.core)

def OnlyResTransfer (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧ u'.residual.slots = u.residual.slots ∧
  u'.residual.ledger = u.residual.ledger ∧ ¬ CoreIsPreDeliveryJoint u.residual.core ∧
  ¬ CoreIsUpload u.residual.core ∧ ¬ CoreIsUpload u'.residual.core ∧ CoreIsTransfer u'.residual.core

def OnlyResIntakeMove (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧
  ∃ xs xs', u.residual.core = .singleBatch (.intake xs) ∧ u'.residual.core = .singleBatch (.intake xs')

def CoreIsWrap : ResidualProgress.FlowCore → Prop
  | .singleBatch (.wrap ..) | .jointReview (.delivery (.wrap ..)) => True
  | _ => False

def OnlyResWrapDispatch (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧ CoreIsWrap u.residual.core ∧ CoreIsWrap u'.residual.core ∧
  u'.residual.slots.map (·.doneCommitted) = u.residual.slots.map (·.doneCommitted) ∧
  u'.residual.ledger.cards = u.residual.ledger.cards

def OnlyResFinishDone (u u' : UnifiedState) : Prop :=
  OnlyResidual u u' ∧ InDeliveryCore u.residual.core ∧
  u'.residual.slots.map (·.doneCommitted) ≠ u.residual.slots.map (·.doneCommitted)

/-- Constructor-category route authorization predicate `entryAllows`:
maps all 68 mutating `ProdWriteEntry` entries (58 mutating non-GET HTTP routes
+ 10 background loops, ZERO wildcard fallback, ZERO read-only POST queries) to
their exact transition categories — with 7 pairwise-disjoint member-claim
categories (`Acquire`, `Takeover`, `Reclaim`, `Renew`, `Release`, `Expire`,
`Audit`) matching the production Go handlers (`execution.go` for `release`,
`observations.go` for receipt-only observation, `group_recovery.go` for `audit`),
`OnlyResWrapDispatch` locked to `CoreIsWrap` on both pre- and post-states (so
wrap dispatch cannot execute transfer/receipt/transport/upload/seal steps), and
multi-route categories shared only where multiple production routes trigger the
same transition. -/
def entryAllows (entry : ProdWriteEntry) (u u' : UnifiedState) : Prop :=
  match entry with
  -- Server/project admin & control-plane routes
  | .postServerImport | .postProjectImport | .loopOfflineImport => OnlyImportPub u u'
  | .postServerGC => OnlyServerGC u u'
  | .postProjects => OnlyProjectRegistration u u'
  | .putProjectPolicy => OnlyPolicy u u'
  | .postProjectBinding => OnlyBinding u u' ∨ OnlyShell entry u u'
  | .postHostHeartbeat => OnlyHostReg u u'
  | .postIssuesImport => OnlyIssueImport u u'
  -- Task lifecycle, documents, decisions & pairwise-disjoint claim categories
  | .postTasks => OnlyCardMgmt u u'
  | .putTaskDocument => OnlyCardMgmt u u' ∨ OnlyEvidenceDoc u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskMove =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u' ∨ OnlyMtDone u u' ∨
    OnlyResIntakeMove u u' ∨ OnlyResFinishDone u u' ∨ OnlyMtDelivery u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskConfirm => OnlyCardMgmtRequestConfirm u u'
  | .postTaskAssignee => OnlyCardMgmt u u'
  | .postTaskDecisionHuman | .postTaskDecisionLeader =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u'
  | .postTaskDecisionMode => OnlyCardMgmt u u'
  | .postTaskClaim => OnlyMtClaimAcquire u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskTakeover => OnlyMtClaimTakeover u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskReclaim => OnlyMtClaimReclaim u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskRenew => OnlyMtClaimRenew u u'
  | .postTaskExecution => OnlyMtClaimRelease u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskObservation => OnlyServerReceipt u u'
  | .postTaskDeliveries => OnlyDeliveryAttestation u u'
  -- Residual ledger routes (STRICTLY ledger-only: CANNOT touch residual.core or slots!)
  | .putTaskResiduals | .postResidualsTriageAgent | .postResidualsTriageHuman
  | .postResidualsTriageLeader | .postResidualsAcceptHuman | .postResidualsAcceptLeader =>
    OnlyResLedger u u'
  -- Worker requests & start orders
  | .postTaskRequests | .postTaskRequestAnswer => OnlyWorkerReq u u'
  | .loopWorkerServe => OnlyWorkerReq u u' ∨ OnlyShell entry u u'
  | .postStartOrders | .postStartOrderAccept | .postStartOrderFail
  | .postStartOrderCancel | .loopStartOrderSweeper => OnlyStartOrder u u'
  | .loopWorkerHostAgent => OnlyStartOrder u u' ∨ OnlyShell entry u u'
  -- Review plans, batches, runtime & publications
  | .postReviewsPlan => OnlyMtReview u u' ∨ OnlyResJointReview u u'
  | .postReviewsBatchAggregate => (OnlyReviewGate u u' ∨ OnlyResJointReview u u') ∨ OnlyShell entry u u'
  | .postReviewsClose => OnlyReviewGate u u' ∨ OnlyMtReview u u' ∨ OnlyResJointReview u u'
  | .postReviewsAction => OnlyPreDispatch u u' ∨ OnlyDynStray u u' ∨ OnlyResJointReview u u' ∨ OnlyRoster u u'
  | .postReviewsRuntimePrepare => OnlyServerReceipt u u' ∨ OnlyReviewPub u u'
  | .postReviewsRuntimeAction => (OnlyServerReceipt u u' ∨ OnlyReviewPub u u') ∨ OnlyShell entry u u'
  | .postPublications => OnlyReviewPub u u' ∨ OnlyShell entry u u'
  | .postPublicationRosterParts | .postPublicationConfirm => OnlyReviewPub u u'
  -- Coordinator group leases, membership & reconciliation/recovery
  | .postGroupClaim | .postGroupRenew | .postGroupObservation | .postGroupRelease => OnlyMtCoord u u'
  | .postGroupReconcile => (OnlyDynReopen u u' ∨ OnlyTargetRewrite u u') ∨ OnlyShell entry u u'
  | .postGroupRecover => OnlyMtClaimAudit u u' ∨ OnlyDynReopen u u' ∨ OnlyTargetRewrite u u' ∨
    u' = { u with residual := ResidualProgress.recoverHolders u.residual } ∨ OnlyExecutionLedger entry u u'
  | .postGroupRemoveMember => OnlyUnstartedRemoveMember u u'
  -- Dispatches & integration target execution
  | .postDispatchAction => OnlyMtDispatch u u' ∨ OnlyPreDispatch u u' ∨ OnlyResWrapDispatch u u'
  | .postIntegrationClaim =>
    (OnlyMtTargetReserve u u' ∧ u'.multiTakeover.upload = u.multiTakeover.upload) ∨ OnlyResTransfer u u'
  | .postIntegrationRosterParts => OnlyMtUpload u u' ∨ OnlyResUpload u u'
  | .postIntegrationRosterClaim => OnlyMtTargetReserve u u' ∨ OnlyResUpload u u'
  | .postIntegrationRenew => OnlyMtTargetOnly u u'
  | .postIntegrationAction => OnlyMtTargetAction u u' ∨ OnlyTargetRewrite u u' ∨ OnlyResTransfer u u'
  -- Issue-result publication (mutating save/client ONLY — NEVER read-only view!)
  | .postIssuesResultsSave | .loopIssueResultClient => OnlyIssueSys u u'
  -- Background maintenance & recovery loops
  | .loopSessionIntegrate => OnlyMtRemotePush u u' ∨ OnlyTargetRewrite u u' ∨ OnlyResTransfer u u'
  | .loopArchiveCleanupCompaction => (OnlyArchiveCompactionGC u u' ∨ OnlyResLedger u u') ∨ OnlyShell entry u u'
  | .loopStartupOpenReopen => OnlyStartupLease u u'
  | .loopRebuildWorkerRecovery => OnlyMaint u u'
  | .loopBoardRecovery =>
    OnlyMaint u u'

theorem ledgerAllows {u : UnifiedState} {e : Event} {p : Params} {s : State}
    (h : step Shell.executionLedger.machine p (u.control.shell .executionLedger) e = some s) :
    entryAllows (ledgerOwner e) u { u with control := putShell u.control .executionLedger s } := by
  have frame : OnlyExecutionLedger (ledgerOwner e) u
      { u with control := putShell u.control .executionLedger s } := ⟨p, e, s, rfl, h, rfl⟩
  unfold ledgerOwner at *
  split at frame <;> simp_all only [entryAllows, or_true]


theorem ledgerNotRenew (e : Event) : ledgerOwner e ≠ .postTaskRenew := by
  unfold ledgerOwner
  split <;> decide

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

/-- Persisted claim-expiry update on authoritative claim acquisition, takeover,
reclaim, release, OR live heartbeat renewal (`renewTask = some id` from
`postTaskRenew`). Untouched by clock ticks and non-claim steps! -/
def updateClaimExpiry (now : Nat) (renewTask : Option Nat) (oldExp : Nat → Nat)
    (oldMembers newMembers : List MultiTakeoverModel.MemberSlot) (id : Nat) : Nat :=
  match newMembers.find? (fun m => m.taskID == id) with
  | none => oldExp id
  | some m' =>
    if !m'.claim.held then 0
    else
      match oldMembers.find? (fun m => m.taskID == id) with
      | some m =>
        if !m.claim.held || m'.claim.gen != m.claim.gen || (!m.claim.live && m'.claim.live) ||
           (renewTask == some id && m'.claim.live) then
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
  roster : Option PlanRoster := none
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
def applyUnifiedToProd (p : ProdState) (renewTask : Option Nat) (u' : UnifiedState) : ProdState :=
  let nextExp := updateClaimExpiry p.env.now renewTask p.controlFiles.claimExpiresAt
    p.controlFiles.multiTakeover.members u'.multiTakeover.members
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

theorem project_applyUnifiedToProd (p : ProdState) (renewTask : Option Nat) (u' : UnifiedState) :
    project (applyUnifiedToProd p renewTask u') = u' := by
  rfl

/-- True iff slot `i` in `u → u'` is the live renewed claim slot with `taskID = tid`. -/
def RenewTargetSlot (u u' : UnifiedState) (tid : Nat) : Prop :=
  ∃ (i : Nat) (m m' : MultiTakeoverModel.MemberSlot),
    u.multiTakeover.members[i]? = some m ∧ u'.multiTakeover.members[i]? = some m' ∧
    m.taskID = tid ∧ m'.taskID = tid ∧ m'.claim.st = 2 ∧ m'.claim.live = true ∧
    m'.claim.gen = m.claim.gen

/-- Bidirectional binding between `.postTaskRenew` and `renewTask` (`PMQA-001(c)`):
every `.postTaskRenew` step MUST carry `renewTask = some tid` bound to the actual
renewed slot (so `updateClaimExpiry` unconditionally writes `now + 30`, matching
`internal/server/project.go:690-691`), and no other route may set `renewTask`. -/
def RenewBinding (entry : ProdWriteEntry) (renewTask : Option Nat) (u u' : UnifiedState) : Prop :=
  (entry = .postTaskRenew → ∃ tid, renewTask = some tid ∧ RenewTargetSlot u u' tid) ∧
  (∀ tid, renewTask = some tid → entry = .postTaskRenew ∧ RenewTargetSlot u u' tid)

/-- Expiry is an observation of the service clock. Only task claims have
persisted deadlines in the concrete surface. The three other lease kinds
carry environment expiry events in their respective protocols. -/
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
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with coord := g } } (p.env.now + 1)
  | upload {u : MultiTakeoverModel.UploadSession}
      (found : (project p).multiTakeover.upload = some u) (fresh : u.fresh = true) :
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with
        upload := some { u with fresh := false } } } (p.env.now + 1)
  | target {t : ServerIntegration.It} (expires : step ServerIntegration.M
      (project p).multiTakeover.bounds.targetParams (ServerIntegration.enc (project p).multiTakeover.target)
      ⟨"expire", []⟩ = some (ServerIntegration.enc t)) :
      PassiveExpiry p { project p with multiTakeover := { (project p).multiTakeover with target := t } } (p.env.now + 1)

/-- Only the observed live bit changes on a passive cut. Persisted deadlines,
event cursor and SQLite rows are independent of the clock. -/
def clockCut (p : ProdState) (u : UnifiedState) (delta : Nat) : ProdState :=
  { p with env := { p.env with now := p.env.now + delta }
           controlFiles := { p.controlFiles with multiTakeover := u.multiTakeover } }

/-- Service reads sample liveness at the observation time, even between
two separate per-slot kernel expiry transitions. -/
def observedClaim (p : ProdState) (m : MultiTakeoverModel.MemberSlot) : ServerClaim.Cl :=
  { m.claim with live := m.claim.live && decide (p.env.now < p.controlFiles.claimExpiresAt m.taskID) }

/-- Between live deadlines, or after issue admission has sealed the board,
a clock sample changes only the service time. Active expiry always uses the
kernel and the recorded deadline. -/
inductive ClockObservation (cfg : UnifiedConfig) (p : ProdState) (delta : Nat) : UnifiedState → Prop where
  | before (safe : ∀ m ∈ p.controlFiles.multiTakeover.members, m.claim.live = true →
      p.env.now + delta < p.controlFiles.claimExpiresAt m.taskID) :
      ClockObservation cfg p delta (project p)
  | sealed (closed : (project p).issueSys ≠ none) : ClockObservation cfg p delta (project p)
  | expire {u : UnifiedState} {deadline : Nat} (event : PassiveExpiry p u deadline)
      (due : deadline ≤ p.env.now + delta)
      (transition : UnifiedStep cfg (project p) u) : ClockObservation cfg p delta u

inductive ProdStep (cfg : UnifiedConfig) : ProdState → ProdState → Prop where
  | execUnified (entry : ProdWriteEntry) (renewTask : Option Nat) {p : ProdState} {u' : UnifiedState}
      (hStep : UnifiedStep cfg (project p) u')
      (hAllows : entryAllows entry (project p) u')
      (hRenew : RenewBinding entry renewTask (project p) u') :
      ProdStep cfg p (applyUnifiedToProd p renewTask u')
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
  | tickClock {p : ProdState} {u : UnifiedState} (delta : Nat)
      (cut : ClockObservation cfg p delta u) : ProdStep cfg p (clockCut p u delta)

/-! ## Concrete Operational Request Evaluator (`evalProdWrite`) & Non-Tautological `ProdRefused` -/

inductive ProdWriteError where
  | staleMemberClaim | staleTargetIntegration | indexRebuilding
  | admissionBlocked | routeDisallowed | invalidTransition
  deriving DecidableEq, Repr

inductive ProdWriteOutcome where
  | accepted (next : ProdState)
  | rejected (err : ProdWriteError) (next : ProdState)

inductive ProdWriteRequest where
  | memberRenew (idx : Nat) (presGen presTokGen : Nat)
  | targetConfirm (reqGen reqCoordGen reqRev : Nat)
  | indexedListQuery
  | issueAdmit (gs : List WorkflowProgress.Goal) (ev : IssueProviderJoint.GroupWorkEvidence)
  | routeDispatch (entry : ProdWriteEntry) (renewTask : Option Nat) (uNext : UnifiedState)

/-- Request evaluator (`PMQA-001(d)`): the four concrete operational constructors
(`memberRenew`, `targetConfirm`, `indexedListQuery`, `issueAdmit`) execute the
production Lean kernels/evaluators directly, while the generic specification-level
`routeDispatch` constructor decides `UnifiedStep ∧ entryAllows ∧ RenewBinding` via
`Classical.propDecidable`. Every accepted branch refines to `ProdStep`, and every
rejected branch returns `.rejected err p` preserving `p` and `readView p`. -/
noncomputable def evalProdWrite (cfg : UnifiedConfig) (p : ProdState) :
    ProdWriteRequest → ProdWriteOutcome
  | .memberRenew idx presGen presTokGen =>
    let mt := p.controlFiles.multiTakeover
    letI : Decidable (¬ WritesReady (project p).control) := Classical.propDecidable _
    if ¬ WritesReady (project p).control then .rejected .admissionBlocked p
    else if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else if mt.review == .reviewed && !p.boardFiles.reviewGateCleared then .rejected .invalidTransition p
    else
      match mt.members[idx]? with
      | none => .rejected .staleMemberClaim p
      | some m =>
        match step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
          ⟨"renew", [natV presGen, natV presTokGen]⟩ with
        | none => .rejected .staleMemberClaim p
        | some _ =>
          let m' : MultiTakeoverModel.MemberSlot := { m with claim := { m.claim with live := true } }
          let mt' : MultiTakeoverModel.MultiState :=
            { mt with members := MultiTakeoverModel.setSlot mt.members idx m' }
          .accepted (applyUnifiedToProd p (some m.taskID) { project p with multiTakeover := mt' })
  | .targetConfirm reqGen reqCoordGen reqRev =>
    let mt := p.controlFiles.multiTakeover
    let remoteOk : Bool :=
      MultiTakeoverModel.remoteRosterClean mt.remote mt.members &&
      mt.remote.lastRoster.all (fun x => mt.reservedMembers x.1 == some x.2) &&
      (mt.target.ct || mt.remote.landedExecGen == some mt.target.gen)
    letI : Decidable (¬ WritesReady (project p).control) := Classical.propDecidable _
    if ¬ WritesReady (project p).control then .rejected .admissionBlocked p
    else if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else if mt.review == .reviewed && !p.boardFiles.reviewGateCleared then .rejected .invalidTransition p
    else if !remoteOk then .rejected .staleTargetIntegration p
    else
      match step ServerGroupLease.M mt.bounds.coordParams (ServerGroupLease.enc mt.coord)
              ⟨"standing", [natV reqCoordGen]⟩,
            step ServerIntegration.M mt.bounds.targetParams (ServerIntegration.enc mt.target)
              ⟨"guard", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                natV reqCoordGen, boolV true, boolV true, boolV true, boolV true]⟩,
            step ServerIntegration.M mt.bounds.targetParams (ServerIntegration.enc mt.target)
              ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                natV reqCoordGen, boolV true, boolV true, natV reqRev,
                boolV true, boolV true, boolV true, boolV true]⟩ with
      | some _, some _, some _ =>
        let it' : ServerIntegration.It :=
          { mt.target with st := 3, ph := 3, live := false, rev := mt.target.rev + 1, ob := true }
        let cmap := MultiTakeoverModel.confirmMemberMap mt.reservedMembers mt.members
        let mt' : MultiTakeoverModel.MultiState :=
          { mt with
            target := it'
            committedExecs := fun k => if k == it'.gen then some ⟨it', cmap⟩ else mt.committedExecs k
            members := MultiTakeoverModel.attachReceipts it'.gen cmap mt.members }
        .accepted (applyUnifiedToProd p none { project p with multiTakeover := mt' })
      | _, _, _ => .rejected .staleTargetIntegration p
  | .indexedListQuery =>
    if p.taskIndex.rebuilding then .rejected .indexRebuilding p else .accepted p
  | .issueAdmit gs ev =>
    letI : Decidable (¬ WritesReady (project p).control) := Classical.propDecidable _
    if ¬ WritesReady (project p).control then .rejected .admissionBlocked p
    else if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else
      match admitFromUnified gs (project p) ev with
      | none => .rejected .admissionBlocked p
      | some sys0 => .accepted (applyUnifiedToProd p none { project p with issueSys := some sys0 })
  | .routeDispatch entry renewTask uNext =>
    letI := Classical.propDecidable
    if UnifiedStep cfg (project p) uNext ∧ entryAllows entry (project p) uNext ∧
        RenewBinding entry renewTask (project p) uNext then
      .accepted (applyUnifiedToProd p renewTask uNext)
    else if UnifiedStep cfg (project p) uNext ∧ ¬ entryAllows entry (project p) uNext then
      .rejected .routeDisallowed p
    else
      .rejected .invalidTransition p

def ProdRefused (cfg : UnifiedConfig) (p : ProdState) (req : ProdWriteRequest)
    (err : ProdWriteError) (q : ProdState) : Prop :=
  evalProdWrite cfg p req = .rejected err q

end KanderFormal.Proofs.UnifiedWorkflowRefinement

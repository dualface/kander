import KanderFormal.Proofs.UnifiedWorkflowRouteActions

/-! Concrete production-state refinement model (`ProdState`, `project`,
`ProdWriteEntry` for the 58 mutating non-GET HTTP routes + 13 background loops =
71 mutating entries, `ProdReadEntry` for the 36 state-sensitive GET routes +
5 read-only POST queries + 2 embedded Go APIs = 43 read entries, fine-grained
`entryAllows` constraining `ProdStep.execUnified`, independent concrete
`readView` without calling `project`, persisted lease `claimExpiresAt` driven
by clock ticks without rewriting `taskIndex`, and operational `evalProdWrite`
replacing tautological refusal constructors). -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## Exhaustive enumeration of 58 mutating non-GET HTTP routes + 13 background loops (71 total) -/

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
  -- 13 background loops outside HTTP
  | loopBoardRecovery | loopWorkerServe | loopSessionIntegrate | loopArchiveCleanupCompaction
  | loopStartOrderSweeper | loopWorkerHostAgent | loopIssueResultClient | loopOfflineImport
  | loopRebuildWorkerRecovery | loopStartupOpenReopen
  -- LogCapper.Run rotates process logs only and has no board projection.
  | loopClientGC | loopWorkerReclaim | loopOfflineGC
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
    .loopStartupOpenReopen, .loopClientGC, .loopWorkerReclaim, .loopOfflineGC ]

theorem prodWriteEntry_count : ProdWriteEntry.all.length = 71 := by decide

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
    ∃ i, u.multiTakeover.members[i]? = some m ∧ v = withoutPeer u r' i

def OnlyDetached (claim : Bool) (u v : UnifiedState) : Prop :=
  ∃ r r', u.roster = some r ∧ DetachedStep u.multiTakeover r claim r' ∧
    v = { u with roster := some r' }

def ledgerOwner (e : Event) : ProdWriteEntry :=
  if e.name = "start" then .postTaskClaim else .postTaskExecution

def OnlyExecutionLedger (entry : ProdWriteEntry) (u v : UnifiedState) : Prop :=
  ∃ (cfg : UnifiedConfig) (r : ExecutionRequest)
    (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r),
    ledgerOwner r.action.event = entry ∧
    executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.multiTakeover (taskOrder u.control u.startOrder r.taskID) u.control r = some x ∧
    v = x.apply u

def OnlyRuntimePrepare (u v : UnifiedState) : Prop :=
  ∃ q run, prepareRuntime u.multiTakeover (runtimeRoster u) u.roster.isNone u.control q = some run ∧
    v = { u with control := publishRun u.control q run }

theorem OnlyExecutionLedger.claim_frame {u v : UnifiedState}
    (h : OnlyExecutionLedger .postTaskClaim u v) : v.multiTakeover = u.multiTakeover := by
  obtain ⟨_, _, _, owner, _, rfl⟩ := h
  unfold ledgerOwner at owner
  split at owner
  · rename_i e; simp [ExecutionCommit.apply, e]
  · contradiction

theorem OnlyExecutionLedger.fence_frame {entry : ProdWriteEntry} {u v : UnifiedState}
    (h : OnlyExecutionLedger entry u v) :
    v.multiTakeover.members.map (fun m => (m.taskID, m.claim.gen, m.claim.live)) =
      u.multiTakeover.members.map (fun m => (m.taskID, m.claim.gen, m.claim.live)) := by
  obtain ⟨cfg, r, x, _, _, rfl⟩ := h
  unfold ExecutionCommit.apply
  split
  · rfl
  · exact MultiTakeoverProgress.setSlot_map_eq _ _ _ x.updated
      (fun m => (m.taskID, m.claim.gen, m.claim.live)) x.slot
      (by unfold ExecutionCommit.updated changeSlot; split <;> rfl)

open StartOrderWorkerProgress in
def OnlyStartOrder (action : JointState → JointState → Prop) (u v : UnifiedState) : Prop :=
  ∃ id next, action (taskOrder u.control u.startOrder id) next ∧
    v = { u with control := putOrder u.control id next,
                 startOrder := putFocus u.control u.startOrder id next }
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
def OnlyTargetCommit (u v : UnifiedState) : Prop :=
  ∃ w w', RewriteWriteback u v.multiTakeover w w' ∧
    v = { u with multiTakeover := v.multiTakeover, targetRewrite := some w' }
def OnlyTargetRewrite (u u' : UnifiedState) : Prop := u' = { u with targetRewrite := u'.targetRewrite }
def OnlyEvidenceDoc (u u' : UnifiedState) : Prop :=
  u' = { u with anchorEvidence := u'.anchorEvidence, siblingEvidences := u'.siblingEvidences }

/-- The shell contribution to an owning route is exactly one protocol cell.
Execution still requires its actual production event via ControlPlaneStep.shell. -/
def shellOwner : Shell → ProdWriteEntry
  | .wrapUpWitness => .postGroupReconcile
  | .clientReviewRuntime | .clientReviewPair => .postReviewsRuntimeAction
  | .clientPublicationRoute | .clientPublicationChecks => .postPublications
  | .reviewFindings | .reviewMechanical => .postReviewsBatchAggregate
  | .clientRebind => .postProjectBinding
  | .clientGCAdmission => .loopClientGC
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
    reviewCompaction := u'.control.reviewCompaction } }
def OnlyClientGC (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with clientGC := u'.control.clientGC } }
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
  u' = { u with multiTakeover := u'.multiTakeover } ∧
  (TargetRelease u.multiTakeover u'.multiTakeover ∨ TargetPush u.multiTakeover u'.multiTakeover ∨
   TargetConfirm u.multiTakeover u'.multiTakeover)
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
maps all 71 mutating `ProdWriteEntry` entries (58 mutating non-GET HTTP routes
+ 13 background loops, ZERO wildcard fallback, ZERO read-only POST queries) to
their exact transition categories — with six member-claim
categories (`Acquire`, `Takeover`, `Reclaim`, `Renew`, `Release`,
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
  | .putTaskDocument => OnlyCardMgmt u u' ∨ OnlyEvidenceDoc u u'
  | .postTaskMove =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u' ∨ OnlyMtDone u u' ∨
    OnlyResIntakeMove u u' ∨ OnlyResFinishDone u u' ∨ OnlyMtDelivery u u' ∨ OnlyDetached false u u'
  | .postTaskConfirm => OnlyCardMgmtRequestConfirm u u'
  | .postTaskAssignee => OnlyCardMgmt u u'
  | .postTaskDecisionHuman | .postTaskDecisionLeader =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u'
  | .postTaskDecisionMode => OnlyCardMgmt u u'
  | .postTaskClaim => OnlyMtClaimAcquire u u' ∨ OnlyDetached true u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskTakeover => OnlyMtClaimTakeover u u'
  | .postTaskReclaim => OnlyMtClaimReclaim u u'
  | .postTaskRenew => OnlyMtClaimRenew u u'
  | .postTaskExecution => OnlyMtClaimRelease u u' ∨ OnlyExecutionLedger entry u u'
  | .postTaskObservation => OnlyServerReceipt u u'
  | .postTaskDeliveries => OnlyDeliveryAttestation u u'
  -- Residual ledger routes (STRICTLY ledger-only: CANNOT touch residual.core or slots!)
  | .putTaskResiduals => OnlyResLedger u u' ∧
    (ResidualProgress.LabeledStep .recordOrdinary u.residual u'.residual ∨
     ResidualProgress.LabeledStep .recordGrant u.residual u'.residual)
  | .postResidualsTriageAgent => OnlyResLedger u u' ∧
    ResidualProgress.LabeledStep .proposeTriage u.residual u'.residual
  | .postResidualsTriageHuman => OnlyResLedger u u' ∧
    ResidualProgress.LabeledStep .decideHuman u.residual u'.residual
  | .postResidualsTriageLeader => OnlyResLedger u u' ∧
    ResidualProgress.LabeledStep .decideLeader u.residual u'.residual
  | .postResidualsAcceptHuman => OnlyResLedger u u' ∧
    ResidualProgress.LabeledStep .acceptHuman u.residual u'.residual
  | .postResidualsAcceptLeader => OnlyResLedger u u' ∧
    ResidualProgress.LabeledStep .acceptLeader u.residual u'.residual
  -- Worker requests & start orders
  | .postTaskRequests => OnlyWorkerReq u u' ∧ RequestCreate u.workerReq u'.workerReq
  | .postTaskRequestAnswer => OnlyWorkerReq u u' ∧ RequestAnswer u.workerReq u'.workerReq
  | .loopWorkerServe => (OnlyWorkerReq u u' ∧ RequestWorker u.workerReq u'.workerReq) ∨ OnlyShell entry u u'
  | .postStartOrders => OnlyStartOrder OrderCreate u u'
  | .postStartOrderAccept => OnlyStartOrder OrderAccept u u'
  | .postStartOrderFail => OnlyStartOrder OrderFail u u'
  | .postStartOrderCancel => OnlyStartOrder OrderCancel u u'
  | .loopStartOrderSweeper => OnlyStartOrder OrderSweep u u'
  | .loopWorkerHostAgent => (OnlyStartOrder OrderHost u u') ∨ OnlyShell entry u u'
  -- Review plans, batches, runtime & publications
  | .postReviewsPlan => OnlyMtReview u u' ∨ OnlyResJointReview u u'
  | .postReviewsBatchAggregate => (OnlyReviewGate u u' ∨ OnlyResJointReview u u' ∨
    (OnlyReviewPub u u' ∧ PublicationCommit u.reviewPub u'.reviewPub)) ∨ OnlyShell entry u u'
  | .postReviewsClose => OnlyReviewGate u u' ∨ OnlyMtReview u u' ∨ OnlyResJointReview u u'
  | .postReviewsAction => OnlyPreDispatch u u' ∨ OnlyDynStray u u' ∨ OnlyResJointReview u u' ∨
    OnlyRoster u u' ∨ (OnlyReviewPub u u' ∧ PublicationDrift u.reviewPub u'.reviewPub)
  | .postReviewsRuntimePrepare => OnlyRuntimePrepare u u'
  | .postReviewsRuntimeAction => OnlyServerReceipt u u' ∨ OnlyShell entry u u'
  | .postPublications => (OnlyReviewPub u u' ∧ PublicationPrepare u.reviewPub u'.reviewPub) ∨ OnlyShell entry u u'
  | .postPublicationRosterParts => OnlyReviewPub u u' ∧ PublicationRoster u.reviewPub u'.reviewPub
  | .postPublicationConfirm => OnlyReviewPub u u' ∧ PublicationConfirm u.reviewPub u'.reviewPub
  -- Coordinator group leases, membership & reconciliation/recovery
  | .postGroupClaim => OnlyMtCoord u u' ∧ CoordClaim u.multiTakeover u'.multiTakeover ∧ CheckpointClaim u.multiTakeover u'.multiTakeover u.roster
  | .postGroupRenew => OnlyMtCoord u u' ∧ CoordRenew u.multiTakeover u'.multiTakeover
  | .postGroupObservation => OnlyMtCoord u u' ∧ CoordObserve u.multiTakeover u'.multiTakeover
  | .postGroupRelease => OnlyMtCoord u u' ∧ CoordRelease u.multiTakeover u'.multiTakeover
  | .postGroupReconcile => ((OnlyDynReopen u u' ∨ OnlyTargetRewrite u u') ∨
      ∃ p q next, CheckedReconcile p u.multiTakeover u.roster u.control q next ∧
        u' = { u with multiTakeover := reconcileResult u.multiTakeover u.roster q next }) ∨ OnlyShell entry u u'
  | .postGroupRecover => OnlyMtClaimAudit u u' ∨ OnlyDynReopen u u' ∨ OnlyTargetRewrite u u' ∨
    u' = { u with residual := ResidualProgress.recoverHolders u.residual }
  | .postGroupRemoveMember => OnlyUnstartedRemoveMember u u'
  -- Dispatches & integration target execution
  | .postDispatchAction => OnlyMtDispatch u u' ∨ OnlyPreDispatch u u' ∨ OnlyResWrapDispatch u u'
  | .postIntegrationClaim =>
    (OnlyMtTargetReserve u u' ∧ TargetClaim u.multiTakeover u'.multiTakeover ∧
      u'.multiTakeover.upload = u.multiTakeover.upload) ∨ OnlyResTransfer u u'
  | .postIntegrationRosterParts => (OnlyMtUpload u u' ∧ ¬ UploadExpired u.multiTakeover u'.multiTakeover) ∨ OnlyResUpload u u'
  | .postIntegrationRosterClaim => (OnlyMtTargetReserve u u' ∧ TargetClaim u.multiTakeover u'.multiTakeover ∧
    u.multiTakeover.upload.isSome ∧ u'.multiTakeover.upload = none) ∨ OnlyResUpload u u'
  | .postIntegrationRenew => OnlyMtTargetOnly u u' ∧ TargetRenew u.multiTakeover u'.multiTakeover
  | .postIntegrationAction => OnlyMtTargetAction u u' ∨ OnlyTargetRewrite u u' ∨ OnlyResTransfer u u'
  -- Issue-result publication (mutating save/client ONLY — NEVER read-only view!)
  | .postIssuesResultsSave | .loopIssueResultClient => OnlyIssueSys u u'
  -- Background maintenance & recovery loops
  | .loopSessionIntegrate => OnlyMtRemotePush u u' ∨ OnlyTargetRewrite u u' ∨ OnlyResTransfer u u' ∨ OnlyTargetCommit u u'
  | .loopArchiveCleanupCompaction =>
    OnlyArchiveCompactionGC u u' ∨ (OnlyResLedger u u' ∧
      (ResidualProgress.LabeledStep .prune u.residual u'.residual ∨
       ResidualProgress.LabeledStep .deleteExternal u.residual u'.residual))
  -- Worker scheduling precedes delegation to the guarded client removal protocol.
  | .loopClientGC => OnlyClientGC u u' ∨ OnlyShell entry u u'
  | .loopWorkerReclaim => OnlyWorkerReclaim u u'
  | .loopOfflineGC => OnlyServerGC u u'
  | .loopStartupOpenReopen => OnlyStartupLease u u'
  | .loopRebuildWorkerRecovery => OnlyMaint u u'
  | .loopBoardRecovery =>
    OnlyMaint u u'

theorem ledgerAllows {u : UnifiedState} (cfg : UnifiedConfig) (r : ExecutionRequest)
    (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r)
    (h : executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.multiTakeover (taskOrder u.control u.startOrder r.taskID) u.control r = some x) :
    entryAllows (ledgerOwner r.action.event) u (x.apply u) := by
  have frame : OnlyExecutionLedger (ledgerOwner r.action.event) u (x.apply u) :=
    ⟨cfg, r, x, rfl, h, rfl⟩
  unfold ledgerOwner at *
  split at frame <;> rename_i howner <;> simp [howner, entryAllows, frame]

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

/-- The project task store includes standalone cards after removal. Group
operations deliberately continue to use the active member list only. -/
def projectTasks (mt : MultiTakeoverModel.MultiState) (roster : Option PlanRoster) :=
  let solo := match roster with
    | none => []
    | some r => r.detached.map fun (id,card) =>
      let row := MultiTakeoverModel.initSlot id .deliver
      { row with inGroup := false, card := card, claim := (r.soloClaims.lookup id).getD row.claim }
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
  recoveryLeasePending : Bool := false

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
  | .loopStartupOpenReopen => recoveryCut p u entry ||
      p.controlFiles.control.startupLease.leaseExp id < u.control.startupLease.leaseExp id
  | _ => false

def settleReplay (p : ProdState) (u : UnifiedState) (entry : ProdWriteEntry) : Bool :=
  match entry with
  | .loopRebuildWorkerRecovery | .loopBoardRecovery =>
    p.controlFiles.control.maint.state.activeRec.slot == 3 && u.control.maint.state.activeRec.slot == 4
  | _ => false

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
  let retry := retryPrepare entry p.controlFiles.control u'.control
  -- Lease heartbeats persist control data without emitting a board notification.
  let quiet := retry || entry == .postTaskRenew || entry == .postGroupRenew ||
    entry == .postIntegrationRenew || entry == .postServerImport || entry == .postProjectImport ||
    entry == .loopOfflineImport || entry == .loopBoardRecovery || entry == .loopRebuildWorkerRecovery
  let prev := p.localJournals.eventLogCursor
  let deadline := leaseDeadline p.env.now p.env.leaseTTL
  let tasks := projectTasks b u'.roster
  let nextExp := fun id => updateClaimExpiry p.env.now renewTask p.controlFiles.claimExpiresAt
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
        multiTakeover := u'.multiTakeover
        recoveryLeasePending := p.controlFiles.recoveryLeasePending || settleReplay p u' entry
        claimExpiresAt := nextExp
        coordExpiresAt := deadline p.controlFiles.coordExpiresAt a.coord.gen b.coord.gen
          a.coord.st b.coord.st (entry == .postGroupRenew) refresh
        targetExpiresAt := deadline p.controlFiles.targetExpiresAt a.target.gen b.target.gen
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
      if settleReplay p u' entry then {p.taskIndex with rebuilding := true}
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

def LeaseWriteReady (p : ProdState) (u : UnifiedState) :=
  takeoverFloor p u ≤ p.env.now ∧
  (p.controlFiles.recoveryLeasePending = false ∨ takeoverFloor p u = 0)

instance (p : ProdState) (u : UnifiedState) : Decidable (LeaseWriteReady p u) := by
  unfold LeaseWriteReady
  infer_instance

theorem LeaseWriteReady.unchanged {p : ProdState} {u : UnifiedState}
    (cg : p.controlFiles.multiTakeover.coord.gen = u.multiTakeover.coord.gen)
    (tg : p.controlFiles.multiTakeover.target.gen = u.multiTakeover.target.gen)
    (keys : generationKeys p.controlFiles.multiTakeover = generationKeys u.multiTakeover := by rfl) :
    LeaseWriteReady p u := by
  simp [LeaseWriteReady, takeoverFloor, cg, tg, memberFloor, keys]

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

/-- Successful reconciliation publishes the rebuilt index and consumes the
one-shot settlement flag at the current service time. A failed attempt
publishes neither the refreshed deadlines nor a usable task index. -/
def publishIndex (p : ProdState) : ProdState :=
  let c := p.controlFiles
  let mt := projectTasks c.multiTakeover p.boardFiles.roster
  let pending := c.recoveryLeasePending
  let extend := fun exp => max exp (p.env.now + p.env.leaseTTL)
  let expires := fun id =>
    if pending && mt.members.any (fun m => m.taskID == id && m.claim.held && m.claim.st == 2)
    then extend (c.claimExpiresAt id) else c.claimExpiresAt id
  { p with
    controlFiles := {c with
      recoveryLeasePending := false
      claimExpiresAt := expires
      coordExpiresAt := if pending && mt.coord.st == 1 then extend c.coordExpiresAt else c.coordExpiresAt
      targetExpiresAt := if pending && mt.target.st == 1 then extend c.targetExpiresAt else c.targetExpiresAt }
    taskIndex := ⟨authoritativeTaskRows expires mt, false, p.taskIndex.indexVersion + 1⟩ }

inductive ProdStep (cfg : UnifiedConfig) : ProdState → ProdState → Prop where
  | execUnified (entry : ProdWriteEntry) (renewTask : Option Nat) {p : ProdState} {u' : UnifiedState}
      (hStep : UnifiedStep cfg (project p) u')
      (hAllows : entryAllows entry (project p) u')
      {request : Option RenewRequest}
      (hRenew : RenewBinding entry renewTask (project p) u' request)
      (due : LeaseWriteReady p u') :
      ProdStep cfg p (applyUnifiedToProd p renewTask u' entry)
  | invalidateIndex {p : ProdState} :
      ProdStep cfg p { p with taskIndex := { p.taskIndex with rebuilding := true } }
  | rebuildIndex {p : ProdState} : ProdStep cfg p (publishIndex p)
  | trimEventLog {p : ProdState} (newFloor : Nat)
      (hLe : p.localJournals.eventRetentionFloor ≤ newFloor)
      (hCur : newFloor ≤ p.localJournals.eventLogCursor) :
      ProdStep cfg p { p with localJournals := { p.localJournals with eventRetentionFloor := newFloor } }
  | tickClock {p : ProdState} {u : UnifiedState} (delta : Nat)
      (cut : ClockObservation cfg p delta u) : ProdStep cfg p (clockCut p u delta)

end KanderFormal.Proofs.UnifiedWorkflowRefinement

import KanderFormal.Proofs.UnifiedWorkflowRouteActions

/-! Concrete production-state refinement model (`ProdState`, `project`,
`ProdWriteEntry` for the 58 mutating non-GET HTTP routes + 13 background loops =
71 mutating entries, `ProdReadEntry` for the 39 state-sensitive GET routes +
5 read-only POST queries + 3 embedded Go APIs = 47 read entries, fine-grained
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

/-! ## Exhaustive enumeration of 39 state-sensitive GET + 5 read-only POST + 3 embedded APIs (47 total) -/

inductive ProdReadEntry where
  -- 39 state-sensitive GET routes (excluding 3 probes + GET /api/v1/server)
  | getProjects | getProject | getProjectPolicy | getTasks
  | getTask | getTaskDocument | getTaskDecisions | getTaskExecutionRecord
  | getTaskExecution | getTaskRequests | getTaskDelivery | getTaskDispatch
  | getTaskDispatchReviewRange | getTaskDispatchValidate | getTaskIntegration | getTaskEvidenceCleanup
  | getGroup | getGroupEvidenceCleanup | getIntegration | getIntegrationExecution
  | getIntegrationObservation | getResiduals | getResidualItem | getReviewPlan
  | getReviewBatch | getReviewBatchView | getReviewRun | getReviewEvidence
  | getReviewEvidenceIncremental | getReviewEvidenceStatus | getReviewProgress | getPublication
  | getIssuesIndex | getEvents | getAllEvents | getProjectEventsHistory
  | getAllEventsHistory | getHosts | getStartOrder
  -- 5 read-only POST queries (NEVER in ProdWriteEntry!)
  | queryReviewsMembers | queryCheck | querySnapshot | queryGroupFacts | queryIssuesResultsView
  -- 3 embedded Go APIs
  | embeddedTaskAccess | embeddedSubscribe | embeddedSubscribeAll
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
    .getPublication, .getIssuesIndex, .getEvents, .getAllEvents,
    .getProjectEventsHistory, .getAllEventsHistory, .getHosts, .getStartOrder,
    .queryReviewsMembers, .queryCheck, .querySnapshot, .queryGroupFacts,
    .queryIssuesResultsView, .embeddedTaskAccess, .embeddedSubscribe, .embeddedSubscribeAll ]

theorem prodReadEntry_count : ProdReadEntry.all.length = 47 := by decide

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
    r'.detached = detachedWrite m card :: r.detached ∧
    ∃ i, u.multiTakeover.members[i]? = some m ∧ v = withoutPeer u r' i

def OnlyDetached (claim : Bool) (u v : UnifiedState) : Prop :=
  ∃ r r', u.roster = some r ∧ DetachedStep u.multiTakeover r claim r' ∧
    v = { u with roster := some r' }

def ledgerOwner (e : Event) : ProdWriteEntry :=
  if e.name = "start" then .postTaskClaim else .postTaskExecution

def OnlyOrderTxn (k : OrderTxnKind) (u v : UnifiedState) : Prop :=
  ∃ (cfg : UnifiedConfig) (id : Nat)
    (x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.multiTakeover u.control u.startOrder id),
    StopVerified cfg x ∧ x.kind = k ∧ v = applyTxn u id x

theorem OnlyOrderTxn.slot_frame {k u v} (h : OnlyOrderTxn k u v)
    {i : Nat} {m n : MultiTakeoverModel.MemberSlot}
    (before : u.multiTakeover.members[i]? = some m)
    (after : v.multiTakeover.members[i]? = some n) :
    m = n ∨ (n.cardRev = txnRevision k m.cardRev ∧ (k = .bind → n.card.col = 2) ∧
      (k = .release → n.claim.st = 3 ∧ n.claim.gen = m.claim.gen)) := by
  obtain ⟨cfg, id, x, _, rfl, rfl⟩ := h
  by_cases eq : i = x.index
  · subst i
    rw [x.slot] at before
    cases before
    have lt := (List.getElem?_eq_some_iff.mp x.slot).1
    simp only [applyTxn, OrderTxn.board, MultiTakeoverModel.setSlot,
      List.getElem?_set_self lt, Option.some.injEq] at after
    subst n
    refine .inr ⟨x.revision, ?_, fun h => ⟨?_, x.releaseGen h⟩⟩
    · intro kind
      have e := x.effect
      rw [kind] at e
      cases e with
      | bind _ _ _ working => exact working.working
    · have e := x.effect
      rw [h] at e
      cases e with
      | release _ _ _ _ _ state => exact state
  · simp only [applyTxn, OrderTxn.board, MultiTakeoverModel.setSlot,
      List.getElem?_set_ne (Ne.symm eq), before, Option.some.injEq] at after
    exact .inl after

def OnlyExecutionLedger (entry : ProdWriteEntry) (u v : UnifiedState) : Prop :=
  ∃ (cfg : UnifiedConfig) (r : ExecutionRequest)
    (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r),
    ledgerOwner r.action.event = entry ∧
    executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.multiTakeover (taskOrder u.control u.startOrder r.taskID) u.control r = some x ∧
    v = x.apply u

def OnlyRuntimePrepare (u v : UnifiedState) : Prop :=
  ∃ q run, prepareFor u q = some run ∧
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
def writeRequest (u : UnifiedState) (id : RequestKey) (t : WorkerRequestProgress.JointState) :=
  if id = u.control.requestTask then { u with workerReq := t }
  else { u with control := putRequest u.control id t }

theorem read_written_request (u : UnifiedState) (id key : RequestKey) (t : WorkerRequestProgress.JointState) :
    let v := writeRequest u id t
    requestAt v.control v.workerReq key =
      if key = id then t else requestAt u.control u.workerReq key := by
  by_cases e : id = u.control.requestTask
  · by_cases h : key = u.control.requestTask <;> simp [writeRequest, requestAt, e, h]
  by_cases k : key = id
  · subst key; simp [writeRequest, requestAt, putRequest, e]
  simp [writeRequest, requestAt, putRequest, e, k]

def OnlyWorkerReq (action : WorkerRequestProgress.JointState → WorkerRequestProgress.JointState → Prop)
    (u v : UnifiedState) : Prop :=
  ∃ id t, action (requestAt u.control u.workerReq id) t ∧ v = writeRequest u id t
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
def OnlySpecEdit (u v : UnifiedState) : Prop :=
  ∃ (i : Nat) (m : MultiTakeoverModel.MemberSlot) (q : MultiTakeoverModel.SpecEdit),
    u.multiTakeover.members[i]? = some m ∧ m.card.col = 3 ∧ (q.authorized u.multiTakeover.bounds m ∧ MultiTakeoverModel.freeReceipt u.multiTakeover q.scopedKey = true) ∧
    v = {u with multiTakeover := {u.multiTakeover with
      members := MultiTakeoverModel.setSlot u.multiTakeover.members i (q.apply m)
      specReceipts := (q,q.apply m) :: u.multiTakeover.specReceipts}}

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
  u' = { u with control := { u.control with
    serverGC := u'.control.serverGC,
    serverGCRoster := u'.control.serverGCRoster } }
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
    m'.delivery = m.delivery ∧ (m'.cardRev = m.cardRev ∨ m'.cardRev = m.cardRev + 1) ∧ m'.dispatch = m.dispatch ∧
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
    m'.cardRev = m.cardRev + 1 ∧ m'.card.col = 3 ∧ m'.delivery.rrev = m'.cardRev) u u'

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
  | .putTaskDocument => OnlyCardMgmt u u' ∨ OnlyEvidenceDoc u u' ∨ OnlySpecEdit u u'
  | .postTaskMove =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u' ∨ OnlyMtDone u u' ∨
    OnlyResIntakeMove u u' ∨ OnlyResFinishDone u u' ∨ OnlyMtDelivery u u' ∨ OnlyDetached false u u'
  | .postTaskConfirm => OnlyCardMgmtRequestConfirm u u'
  | .postTaskAssignee => OnlyCardMgmt u u'
  | .postTaskDecisionHuman | .postTaskDecisionLeader =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u'
  | .postTaskDecisionMode => OnlyCardMgmt u u'
  | .postTaskClaim => OnlyMtClaimAcquire u u' ∨ OnlyDetached true u u' ∨ OnlyExecutionLedger entry u u' ∨ OnlyOrderTxn .bind u u'
  | .postTaskTakeover => OnlyMtClaimTakeover u u' ∨ ∃ changes, OnlyOrderTxn (.takeover changes) u u'
  | .postTaskReclaim => OnlyMtClaimReclaim u u'
  | .postTaskRenew => OnlyMtClaimRenew u u'
  | .postTaskExecution => OnlyMtClaimRelease u u' ∨ OnlyExecutionLedger entry u u' ∨ OnlyOrderTxn .release u u'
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
  | .postTaskRequests => ∃ cl rq wd wr n t,
      CheckedNote cl rq wd wr u.multiTakeover u.roster u.control n t ∧
      u' = {u with control := postRequest u.control n t}
  | .postTaskRequestAnswer => OnlyWorkerReq RequestAnswer u u'
  | .loopWorkerServe => (OnlyWorkerReq RequestWorker u u') ∨ OnlyShell entry u u' ∨ OnlyWorkerReq RequestAnswer u u' ∨
      ∃ key gen, lostScope u.multiTakeover u.control key gen = true ∧
        u' = {u with control := forgetReplays u.control key.1 gen}
  | .postStartOrders => OnlyStartOrder OrderCreate u u' ∨
      ∃ pm id, CanReorder pm u.multiTakeover id (taskOrder u.control u.startOrder id) ∧ u' = restartOrder u id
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

end KanderFormal.Proofs.UnifiedWorkflowRefinement

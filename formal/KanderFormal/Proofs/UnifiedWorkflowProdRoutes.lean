import KanderFormal.Proofs.UnifiedWorkflowRouteActions

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

inductive ProdWriteEntry where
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
  | postTaskHandoff | postTaskHandoffStopWrite | postStartAuthorizations
  | postHandoffFinish | postScheduleCheckFailure | postStartAuthorizationRevoke | postHandoffIntents
  | loopWorkerServe | loopSessionIntegrate | loopArchiveCleanupCompaction
  | loopStartOrderSweeper | loopWorkerHostAgent | loopIssueResultClient | loopOfflineImport
  | loopStartupOpenReopen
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
    .postTaskHandoff, .postTaskHandoffStopWrite, .postStartAuthorizations,
    .postHandoffFinish, .postScheduleCheckFailure, .postStartAuthorizationRevoke, .postHandoffIntents,
    .loopWorkerServe, .loopSessionIntegrate,
    .loopArchiveCleanupCompaction, .loopStartOrderSweeper, .loopWorkerHostAgent,
    .loopIssueResultClient, .loopOfflineImport,
    .loopStartupOpenReopen, .loopClientGC, .loopWorkerReclaim, .loopOfflineGC ]

theorem prodWriteEntry_count : ProdWriteEntry.all.length = 76 := by decide

theorem prodWriteEntry_complete (e : ProdWriteEntry) : e ∈ ProdWriteEntry.all := by
  cases e <;> decide

inductive ProdReadEntry where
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
  | getTaskHandoff | getStartAuthorizations | getHandoffIntents
  | queryReviewsMembers | queryCheck | querySnapshot | queryGroupFacts | queryIssuesResultsView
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
    .getTaskHandoff, .getStartAuthorizations, .getHandoffIntents,
    .queryReviewsMembers, .queryCheck, .querySnapshot, .queryGroupFacts,
    .queryIssuesResultsView, .embeddedTaskAccess, .embeddedSubscribe, .embeddedSubscribeAll ]

theorem prodReadEntry_count : ProdReadEntry.all.length = 50 := by decide

theorem prodReadEntry_complete (e : ProdReadEntry) : e ∈ ProdReadEntry.all := by
  cases e <;> decide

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
def OnlyStartupLease (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with startupLease := u'.control.startupLease } }
def importRouteEntry : ImportRoute → ProdWriteEntry
  | .project => .postProjectImport
  | .server => .postServerImport
  | .offline => .loopOfflineImport

def OnlyBoardImport (route : ImportRoute) (u u' : UnifiedState) : Prop :=
  ∃ req : BoardImportInput,
    req.route = route ∧
    let plan := boardImportPlan (boardImportTargetSnapshot u) req
    BoardMergeAllowed plan.hasConflicts req.skipConflicts ∧
    u' = { u with control := { u.control with
      importCount := u.control.importCount + 1
      lastImport := some ⟨req.route, req.tasks, req.records, plan.hasConflicts, req.skipConflicts⟩
      importedCards := u.control.importedCards ++ plan.addedCards
      importedRecords := u.control.importedRecords ++ plan.copiedRecords } }
def OnlyReviewCompaction (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with reviewCompaction := u'.control.reviewCompaction } }
def OnlyClientGC (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with clientGC := u'.control.clientGC } }
def OnlyCardMgmt (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with cardMgmt := u'.control.cardMgmt } }
def OnlyServerReceipt (u u' : UnifiedState) : Prop :=
  u' = { u with control := { u.control with serverReceipt := u'.control.serverReceipt } }

def OnlyMtMembers (u u' : UnifiedState) : Prop :=
  u' = { u with multiTakeover := { u.multiTakeover with members := u'.multiTakeover.members } }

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

def HandoffStep (pred : Event → Prop) (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (e : Event) (s : State),
    step HandoffContract.M p u.control.handoff e = some s ∧
    pred e ∧
    u' = { u with control := { u.control with handoff := s } }

def HandoffStopWriteEvent (e : Event) : Prop :=
  e.name = "confirmStopWrite"

def HandoffGrantAuthEvent (e : Event) : Prop :=
  e.name = "grantAuth"

def HandoffRevokeAuthEvent (e : Event) : Prop :=
  e.name = "revokeAuth"

def HandoffClaimEvent (e : Event) : Prop :=
  e.name = "claimHead" ∨ e.name = "claimSuccessor"

def HandoffOrderEvent (e : Event) : Prop :=
  e.name = "orderSuccessor"

def HandoffReleaseOrderEvent (e : Event) : Prop :=
  e.name = "releaseOrder"

def HandoffRollbackEvent (e : Event) : Prop :=
  e.name = "rollbackSuccessor"

def HandoffDocEvent (e : Event) : Prop :=
  e.name = "mutateFrozenEdge" ∨ e.name = "contractDrift" ∨ e.name = "controlledUpdate" ∨ e.name = "predWrite"

def HandoffMoveEvent (e : Event) : Prop :=
  e.name = "breakChain" ∨ e.name = "completeTail" ∨ e.name = "predComplete"

def HandoffExpireStopWriteEvent (e : Event) : Prop :=
  e.name = "expireStopWrite"

def HandoffCommitCardRelease (taskID gen : Nat) (u mid : UnifiedState) : Prop :=
  ∃ r r' i m m',
    u.roster = some r ∧
    mid = { u with roster := some r' } ∧
    r.detached[i]? = some m ∧
    r' = { r with detached := MultiTakeoverModel.setSlot r.detached i m' } ∧
    m.taskID = taskID ∧ m'.taskID = taskID ∧
    m.card.col = 2 ∧ m'.card.col = 7 ∧
    m.claim.st = 2 ∧ m'.claim.st = 3 ∧
    m.claim.gen = gen ∧ m'.claim.gen = gen ∧
    m'.claim.live = false ∧ m'.claim.held = false ∧
    m'.cardRev = m.cardRev + 1 ∧
    m'.delivery = m.delivery ∧ m'.dispatch = m.dispatch ∧
    m'.archivedRecord = m.archivedRecord ∧ m'.doneResult = m.doneResult

def HandoffCommitOrderEffect (taskID : Nat) (mid1 mid2 : UnifiedState) : Prop :=
  (∃ next,
    OrderCancel (taskOrder mid1.control mid1.startOrder taskID) next ∧
    mid2 = { mid1 with
      control := putOrder mid1.control taskID next,
      startOrder := putFocus mid1.control mid1.startOrder taskID next }) ∨
  ((taskOrder mid1.control mid1.startOrder taskID).ord.st ≠ 1 ∧
   (taskOrder mid1.control mid1.startOrder taskID).ord.st ≠ 2 ∧
   mid2 = mid1)

def HandoffFirstCommit (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (g : Nat) (wt tg bs : Bool) (s : State) (mid1 mid2 : UnifiedState) (taskID : Nat),
    step HandoffContract.M p u.control.handoff ⟨"commitHandoff", [natV g, boolV wt, boolV tg, boolV bs]⟩ = some s ∧
    HandoffCommitCardRelease taskID g u mid1 ∧
    HandoffCommitOrderEffect taskID mid1 mid2 ∧
    u' = { mid2 with control := { mid2.control with handoff := s } }

def HandoffReplay (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (g : Nat) (same : Bool) (s : State),
    step HandoffContract.M p u.control.handoff ⟨"replayHandoff", [natV g, boolV same]⟩ = some s ∧
    u' = { u with control := { u.control with handoff := s } }

def HandoffJointClaim (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (e : Event) (s : State) (mid : UnifiedState),
    step HandoffContract.M p u.control.handoff e = some s ∧
    HandoffClaimEvent e ∧
    (OnlyMtClaimAcquire u mid ∨ OnlyDetached true u mid ∨ OnlyOrderTxn .bind u mid) ∧
    u' = { mid with control := { mid.control with handoff := s } }

def HandoffJointOrder (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (e : Event) (s : State) (mid : UnifiedState),
    step HandoffContract.M p u.control.handoff e = some s ∧
    HandoffOrderEvent e ∧
    OnlyStartOrder OrderCreate u mid ∧
    u' = { mid with control := { mid.control with handoff := s } }

def HandoffJointRevoke (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (e : Event) (s : State),
    step HandoffContract.M p u.control.handoff e = some s ∧
    HandoffRevokeAuthEvent e ∧
    ((∃ mid, OnlyStartOrder OrderCancel u mid ∧ u' = { mid with control := { mid.control with handoff := s } }) ∨
     (u.startOrder.ord.st ≠ 1 ∧ u.startOrder.ord.st ≠ 2 ∧ u' = { u with control := { u.control with handoff := s } }))

def HandoffJointOrderEnd (act : StartOrderWorkerProgress.JointState → StartOrderWorkerProgress.JointState → Prop) (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (e : Event) (s : State) (mid : UnifiedState),
    step HandoffContract.M p u.control.handoff e = some s ∧
    HandoffReleaseOrderEvent e ∧
    OnlyStartOrder act u mid ∧
    u' = { mid with control := { mid.control with handoff := s } }

def HandoffJointRollback (u u' : UnifiedState) : Prop :=
  ∃ (p : Params) (e : Event) (s : State) (mid : UnifiedState),
    step HandoffContract.M p u.control.handoff e = some s ∧
    HandoffRollbackEvent e ∧
    (OnlyMtClaimRelease u mid ∨ OnlyOrderTxn .release u mid) ∧
    u' = { mid with control := { mid.control with handoff := s } }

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

def entryAllows (entry : ProdWriteEntry) (u u' : UnifiedState) : Prop :=
  match entry with
  | .postServerImport => OnlyBoardImport .server u u'
  | .postProjectImport => OnlyBoardImport .project u u'
  | .loopOfflineImport => OnlyBoardImport .offline u u'
  | .postServerGC => OnlyReviewCompaction u u'
  | .postProjects => OnlyProjectRegistration u u'
  | .putProjectPolicy => OnlyPolicy u u'
  | .postProjectBinding => OnlyBinding u u' ∨ OnlyShell entry u u'
  | .postHostHeartbeat => OnlyHostReg u u'
  | .postIssuesImport => OnlyIssueImport u u'
  | .postTasks => OnlyCardMgmt u u'
  | .putTaskDocument => OnlyCardMgmt u u' ∨ OnlyEvidenceDoc u u' ∨ OnlySpecEdit u u' ∨ HandoffStep HandoffDocEvent u u'
  | .postTaskMove =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u' ∨ OnlyMtDone u u' ∨
    OnlyResIntakeMove u u' ∨ OnlyResFinishDone u u' ∨ OnlyMtDelivery u u' ∨ OnlyDetached false u u' ∨
    HandoffStep HandoffMoveEvent u u'
  | .postTaskConfirm => OnlyCardMgmtRequestConfirm u u'
  | .postTaskAssignee => OnlyCardMgmt u u'
  | .postTaskDecisionHuman | .postTaskDecisionLeader =>
    OnlyCardMgmt u u' ∨ OnlyMtIntakeOrCancel u u'
  | .postTaskDecisionMode => OnlyCardMgmt u u'
  | .postTaskClaim => OnlyMtClaimAcquire u u' ∨ OnlyDetached true u u' ∨ OnlyExecutionLedger entry u u' ∨ OnlyOrderTxn .bind u u' ∨ HandoffJointClaim u u'
  | .postTaskTakeover => OnlyMtClaimTakeover u u' ∨ ∃ changes, OnlyOrderTxn (.takeover changes) u u'
  | .postTaskReclaim => OnlyMtClaimReclaim u u'
  | .postTaskRenew => OnlyMtClaimRenew u u'
  | .postTaskExecution => OnlyMtClaimRelease u u' ∨ OnlyExecutionLedger entry u u' ∨ OnlyOrderTxn .release u u' ∨ HandoffJointRollback u u'
  | .postTaskObservation => OnlyServerReceipt u u'
  | .postTaskDeliveries => OnlyDeliveryAttestation u u'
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
  | .postTaskRequests => ∃ cl rq wd wr n t,
      CheckedNote cl rq wd wr u.multiTakeover u.roster u.control n t ∧
      u' = {u with control := postRequest u.control n t}
  | .postTaskRequestAnswer => OnlyWorkerReq RequestAnswer u u'
  | .loopWorkerServe => (OnlyWorkerReq RequestWorker u u') ∨ OnlyShell entry u u' ∨ OnlyWorkerReq RequestAnswer u u' ∨
      ∃ key gen, lostScope u.multiTakeover u.control key gen = true ∧
        u' = {u with control := forgetReplays u.control key.1 gen}
  | .postStartOrders => OnlyStartOrder OrderCreate u u' ∨
      (∃ pm id, CanReorder pm u.multiTakeover id (taskOrder u.control u.startOrder id) ∧ u' = restartOrder u id) ∨
      HandoffJointOrder u u'
  | .postStartOrderAccept => OnlyStartOrder OrderAccept u u'
  | .postStartOrderFail => OnlyStartOrder OrderFail u u' ∨ HandoffJointOrderEnd OrderFail u u'
  | .postStartOrderCancel => OnlyStartOrder OrderCancel u u' ∨ HandoffJointOrderEnd OrderCancel u u'
  | .postTaskHandoff => HandoffFirstCommit u u' ∨ HandoffReplay u u'
  | .postTaskHandoffStopWrite => HandoffStep HandoffStopWriteEvent u u'
  | .postStartAuthorizations => HandoffStep HandoffGrantAuthEvent u u'
  | .postHandoffFinish => u' = u
  | .postScheduleCheckFailure => u' = u
  | .postStartAuthorizationRevoke => HandoffJointRevoke u u'
  | .postHandoffIntents => u' = u ∨ HandoffStep HandoffGrantAuthEvent u u'
  | .loopStartOrderSweeper => OnlyStartOrder OrderSweep u u' ∨ HandoffJointOrderEnd OrderSweep u u' ∨ HandoffStep HandoffExpireStopWriteEvent u u'
  | .loopWorkerHostAgent => (OnlyStartOrder OrderHost u u') ∨ OnlyShell entry u u'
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
  | .postDispatchAction => OnlyMtDispatch u u' ∨ OnlyPreDispatch u u' ∨ OnlyResWrapDispatch u u'
  | .postIntegrationClaim =>
    (OnlyMtTargetReserve u u' ∧ TargetClaim u.multiTakeover u'.multiTakeover ∧
      u'.multiTakeover.upload = u.multiTakeover.upload) ∨ OnlyResTransfer u u'
  | .postIntegrationRosterParts => (OnlyMtUpload u u' ∧ ¬ UploadExpired u.multiTakeover u'.multiTakeover) ∨ OnlyResUpload u u'
  | .postIntegrationRosterClaim => (OnlyMtTargetReserve u u' ∧ TargetClaim u.multiTakeover u'.multiTakeover ∧
    u.multiTakeover.upload.isSome ∧ u'.multiTakeover.upload = none) ∨ OnlyResUpload u u'
  | .postIntegrationRenew => OnlyMtTargetOnly u u' ∧ TargetRenew u.multiTakeover u'.multiTakeover
  | .postIntegrationAction => OnlyMtTargetAction u u' ∨ OnlyTargetRewrite u u' ∨ OnlyResTransfer u u'
  | .postIssuesResultsSave | .loopIssueResultClient => OnlyIssueSys u u'
  | .loopSessionIntegrate => OnlyMtRemotePush u u' ∨ OnlyTargetRewrite u u' ∨ OnlyResTransfer u u' ∨ OnlyTargetCommit u u'
  | .loopArchiveCleanupCompaction =>
    OnlyReviewCompaction u u' ∨ (OnlyResLedger u u' ∧
      (ResidualProgress.LabeledStep .prune u.residual u'.residual ∨
       ResidualProgress.LabeledStep .deleteExternal u.residual u'.residual))
  | .loopClientGC => OnlyClientGC u u' ∨ OnlyShell entry u u'
  | .loopWorkerReclaim => OnlyWorkerReclaim u u'
  | .loopOfflineGC => OnlyReviewCompaction u u'
  | .loopStartupOpenReopen => OnlyStartupLease u u'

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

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
  | postReviewsRuntimeAction | postTaskObservation | postTaskDeliveries | postIntegrationClaim
  | postIntegrationRenew | postIntegrationAction | postIssuesImport | postIssuesResultsSave
  | postPublications | postPublicationConfirm | postHostHeartbeat | postStartOrders
  | postStartOrderAccept | postStartOrderFail | postStartOrderCancel | postTaskHandoff
  | postTaskHandoffStopWrite | postStartAuthorizations | postHandoffFinish | postScheduleCheckFailure
  | postStartAuthorizationRevoke | postHandoffIntents | loopWorkerServe | loopSessionIntegrate
  | loopArchiveCleanupCompaction | loopStartOrderSweeper | loopWorkerHostAgent | loopIssueResultClient
  | loopOfflineImport | loopStartupOpenReopen | loopClientGC | loopWorkerReclaim
  | loopOfflineGC
  deriving DecidableEq, Repr

def ProdWriteEntry.all : List ProdWriteEntry := [
    .postServerImport, .postServerGC, .postProjectImport, .postProjects,
    .putProjectPolicy, .postProjectBinding, .postTasks, .putTaskDocument,
    .postTaskMove, .postTaskConfirm, .postTaskAssignee, .postTaskDecisionHuman,
    .postTaskDecisionLeader, .postTaskDecisionMode, .putTaskResiduals, .postResidualsTriageAgent,
    .postResidualsTriageHuman, .postResidualsTriageLeader, .postResidualsAcceptHuman, .postResidualsAcceptLeader,
    .postTaskClaim, .postTaskTakeover, .postTaskReclaim, .postTaskExecution,
    .postTaskRenew, .postTaskRequests, .postTaskRequestAnswer, .postReviewsPlan,
    .postReviewsBatchAggregate, .postReviewsClose, .postReviewsAction, .postReviewsRuntimePrepare,
    .postReviewsRuntimeAction, .postTaskObservation, .postTaskDeliveries, .postIntegrationClaim,
    .postIntegrationRenew, .postIntegrationAction, .postIssuesImport, .postIssuesResultsSave,
    .postPublications, .postPublicationConfirm, .postHostHeartbeat, .postStartOrders,
    .postStartOrderAccept, .postStartOrderFail, .postStartOrderCancel, .postTaskHandoff,
    .postTaskHandoffStopWrite, .postStartAuthorizations, .postHandoffFinish, .postScheduleCheckFailure,
    .postStartAuthorizationRevoke, .postHandoffIntents, .loopWorkerServe, .loopSessionIntegrate,
    .loopArchiveCleanupCompaction, .loopStartOrderSweeper, .loopWorkerHostAgent, .loopIssueResultClient,
    .loopOfflineImport, .loopStartupOpenReopen, .loopClientGC, .loopWorkerReclaim,
    .loopOfflineGC ]

theorem prodWriteEntry_count : ProdWriteEntry.all.length = 65 := by decide

theorem prodWriteEntry_complete (e : ProdWriteEntry) : e ∈ ProdWriteEntry.all := by
  cases e <;> decide

inductive ProdReadEntry where
  | getProjects | getProject | getProjectPolicy | getTasks
  | getTask | getTaskDocument | getTaskDecisions | getTaskExecutionRecord
  | getTaskExecution | getTaskRequests | getTaskDelivery | getTaskReviewRange
  | getTaskIntegration | getTaskEvidenceCleanup | getIntegration | getIntegrationExecution
  | getIntegrationObservation | getResiduals | getResidualItem | getReviewPlan
  | getReviewBatch | getReviewBatchView | getReviewRun | getReviewEvidence
  | getReviewEvidenceIncremental | getReviewEvidenceStatus | getReviewProgress | getPublication
  | getIssuesIndex | getEvents | getAllEvents | getProjectEventsHistory
  | getAllEventsHistory | getHosts | getStartOrder | getTaskHandoff
  | getStartAuthorizations | getHandoffIntents | queryReviewsMembers | queryCheck
  | querySnapshot | queryIssuesResultsView | embeddedTaskAccess | embeddedSubscribe
  | embeddedSubscribeAll
  deriving DecidableEq, Repr

def ProdReadEntry.all : List ProdReadEntry := [
    .getProjects, .getProject, .getProjectPolicy, .getTasks,
    .getTask, .getTaskDocument, .getTaskDecisions, .getTaskExecutionRecord,
    .getTaskExecution, .getTaskRequests, .getTaskDelivery, .getTaskReviewRange,
    .getTaskIntegration, .getTaskEvidenceCleanup, .getIntegration, .getIntegrationExecution,
    .getIntegrationObservation, .getResiduals, .getResidualItem, .getReviewPlan,
    .getReviewBatch, .getReviewBatchView, .getReviewRun, .getReviewEvidence,
    .getReviewEvidenceIncremental, .getReviewEvidenceStatus, .getReviewProgress, .getPublication,
    .getIssuesIndex, .getEvents, .getAllEvents, .getProjectEventsHistory,
    .getAllEventsHistory, .getHosts, .getStartOrder, .getTaskHandoff,
    .getStartAuthorizations, .getHandoffIntents, .queryReviewsMembers, .queryCheck,
    .querySnapshot, .queryIssuesResultsView, .embeddedTaskAccess, .embeddedSubscribe,
    .embeddedSubscribeAll ]

theorem prodReadEntry_count : ProdReadEntry.all.length = 45 := by decide

theorem prodReadEntry_complete (e : ProdReadEntry) : e ∈ ProdReadEntry.all := by
  cases e <;> decide

def shellOwner : Shell → ProdWriteEntry
  | .clientReviewRuntime | .clientReviewPair => .postReviewsRuntimeAction
  | .clientPublicationRoute | .clientPublicationChecks => .postPublications
  | .reviewFindings | .reviewMechanical => .postReviewsBatchAggregate
  | .clientRebind => .postProjectBinding
  | .clientGCAdmission => .loopClientGC
  | .clientLaunchReceipt | .clientLaunchControl | .clientWorktree | .clientContinuation
  | .clientAdoption | .clientResume => .loopWorkerHostAgent
  | .workerHandover | .workerSchedule | .clientCredential | .clientRequestReceipt
  | .clientLocalGuards | .clientEvidence | .clientDelivery => .loopWorkerServe

def RegistrationEvent (e : Event) : Prop :=
  e.name ∈ ["registerNew", "registerExisting", "commitFirstBind", "rollbackFirstBind"]

def OnlyProjectRegistration (u v : UnifiedState) : Prop :=
  ∃ p e s, RegistrationEvent e ∧ step ProjectBinding.M p u.control.binding e = some s ∧
    v = { u with control := { u.control with binding := s } }

def OnlyCardMgmtRequestConfirm (u v : UnifiedState) : Prop :=
  ∃ p args s, step CardManagement.M p u.control.cardMgmt ⟨"confirmRequest", args⟩ = some s ∧
    v = { u with control := { u.control with cardMgmt := s } }

def OnlyDeliveryAttestation (u v : UnifiedState) : Prop :=
  ∃ a : Attestation, ∃ m, a.Valid u.board m ∧
    v = { u with board := a.apply m u.board }

def ledgerOwner (e : Event) : ProdWriteEntry :=
  if e.name = "start" then .postTaskClaim else .postTaskExecution

def OnlyOrderTxn (k : OrderTxnKind) (u v : UnifiedState) : Prop :=
  ∃ (cfg : UnifiedConfig) (id : Nat)
    (x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.board u.control u.startOrder id),
    StopVerified cfg x ∧ x.kind = k ∧ v = applyTxn u id x

theorem OnlyOrderTxn.slot_frame {k u v} (h : OnlyOrderTxn k u v)
    {i : Nat} {m n : TaskBoard.MemberSlot}
    (before : u.board.members[i]? = some m)
    (after : v.board.members[i]? = some n) :
    m = n ∨ (n.cardRev = txnRevision k m.cardRev ∧ (k = .bind → n.card.col = 2) ∧
      (k = .release → n.claim.st = 3 ∧ n.claim.gen = m.claim.gen)) := by
  obtain ⟨cfg, id, x, _, rfl, rfl⟩ := h
  by_cases eq : i = x.index
  · subst i
    rw [x.slot] at before
    cases before
    have lt := (List.getElem?_eq_some_iff.mp x.slot).1
    simp only [applyTxn, OrderTxn.board, TaskBoard.setSlot,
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
  · simp only [applyTxn, OrderTxn.board, TaskBoard.setSlot,
      List.getElem?_set_ne (Ne.symm eq), before, Option.some.injEq] at after
    exact .inl after

def OnlyExecutionLedger (entry : ProdWriteEntry) (u v : UnifiedState) : Prop :=
  ∃ (cfg : UnifiedConfig) (r : ExecutionRequest)
    (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.board (taskOrder u.control u.startOrder r.taskID) r),
    ledgerOwner r.action.event = entry ∧
    executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.board (taskOrder u.control u.startOrder r.taskID) u.control r = some x ∧
    v = x.apply u

def OnlyRuntimePrepare (u v : UnifiedState) : Prop :=
  ∃ q run, prepareFor u q = some run ∧
    v = { u with control := publishRun u.control q run }

theorem OnlyExecutionLedger.claim_frame {u v : UnifiedState}
    (h : OnlyExecutionLedger .postTaskClaim u v) : v.board = u.board := by
  obtain ⟨_, _, _, owner, _, rfl⟩ := h
  unfold ledgerOwner at owner
  split at owner
  · rename_i e; simp [ExecutionCommit.apply, e]
  · contradiction

theorem OnlyExecutionLedger.fence_frame {entry : ProdWriteEntry} {u v : UnifiedState}
    (h : OnlyExecutionLedger entry u v) :
    v.board.members.map (fun m => (m.taskID, m.claim.gen, m.claim.live)) =
      u.board.members.map (fun m => (m.taskID, m.claim.gen, m.claim.live)) := by
  obtain ⟨cfg, r, x, _, _, rfl⟩ := h
  unfold ExecutionCommit.apply
  split
  · rfl
  · exact TaskBoard.setSlot_map_eq _ _ _ x.updated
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
def OnlyReviewPub (u u' : UnifiedState) : Prop := u' = { u with reviewPub := u'.reviewPub }
def OnlyIssueSys (u u' : UnifiedState) : Prop := u' = { u with issueSys := u'.issueSys }
def OnlySpecEdit (u v : UnifiedState) : Prop :=
  ∃ (i : Nat) (m : TaskBoard.MemberSlot) (q : TaskBoard.SpecEdit),
    u.board.members[i]? = some m ∧ (q.authorized u.board.bounds m ∧ TaskBoard.freeReceipt u.board q.scopedKey = true) ∧
    v = {u with board := {u.board with
      members := TaskBoard.setSlot u.board.members i (q.apply m)
      specReceipts := u.board.specReceipts ++ [(q,q.apply m)]}}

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
  ∃ (snap : ImportTargetSnapshot) (req : BoardImportInput),
    req.route = route ∧
    let plan := boardImportPlan snap req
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

def HandoffGrantAuthStep (u u' : UnifiedState) : Prop :=
  ∃ (targets : List Nat), targets ≠ [] ∧
    ((∃ p s, u.control.handoffActiveEdge = some (p, s) ∧ s ∈ targets ∧
      ∃ (pm : Params) (e : Event) (st : State),
        step HandoffContract.M pm u.control.handoff e = some st ∧
        HandoffGrantAuthEvent e ∧
        u' = { u with control := { u.control with
          handoff := st, handoffAuthTargets := targets ++ u.control.handoffAuthTargets } }) ∨
     ((∀ p s, u.control.handoffActiveEdge = some (p, s) → s ∉ targets) ∧
      u' = { u with control := { u.control with
        handoffAuthTargets := targets ++ u.control.handoffAuthTargets } }))

def HandoffRevokeAuthStep (u u' : UnifiedState) : Prop :=
  ∃ (pm : Params) (e : Event) (st : State),
    step HandoffContract.M pm u.control.handoff e = some st ∧
    HandoffRevokeAuthEvent e ∧
    u' = { u with control := { u.control with handoff := st, handoffAuthTargets := [] } }

def HandoffReconcileIntentStep (u u' : UnifiedState) : Prop :=
  lookup "authStatus" u.control.handoff = some (enumV 0) ∧
  ∃ p s, u.control.handoffActiveEdge = some (p, s) ∧ s ∈ u.control.handoffAuthTargets ∧
    ∃ (pm : Params) (e : Event) (st : State),
      step HandoffContract.M pm u.control.handoff e = some st ∧
      HandoffGrantAuthEvent e ∧
      u' = { u with control := { u.control with handoff := st } }

def HandoffDocEvent (e : Event) : Prop :=
  e.name = "mutateFrozenEdge" ∨ e.name = "contractDrift" ∨ e.name = "controlledUpdate" ∨ e.name = "predWrite"

def HandoffMoveEvent (e : Event) : Prop :=
  e.name = "breakChain" ∨ e.name = "completeTail" ∨ e.name = "predComplete"

def HandoffExpireStopWriteEvent (e : Event) : Prop :=
  e.name = "expireStopWrite"

def OnlyHandoffLinkEdit (u v : UnifiedState) : Prop :=
  ∃ x : HandoffLinkEdit u, v = x.apply

def OnlyHandoffCommit (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : HandoffCommit cfg u, v = x.apply

def OnlyHandoffReplay (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : HandoffReplayTxn cfg u, v = x.apply

def OnlyStandaloneOrderCreate (u v : UnifiedState) : Prop :=
  ∃ id next, ¬ u.board.isHandoffSucc id ∧
    OrderCreate (taskOrder u.control u.startOrder id) next ∧
    v = { u with control := bumpOrderSeq (putOrder u.control id next) id,
                 startOrder := putFocus u.control u.startOrder id next }

def OnlyStandaloneOrderEnd (action : StartOrderWorkerProgress.JointState → StartOrderWorkerProgress.JointState → Prop)
    (u v : UnifiedState) : Prop :=
  ∃ id next, ¬ HandoffOrdered u.board u.control id ∧
    action (taskOrder u.control u.startOrder id) next ∧
    v = { u with control := putOrder u.control id next,
                 startOrder := putFocus u.control u.startOrder id next }

def OnlyHandoffOrderCreate (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : HandoffOrderCreate cfg u, v = x.apply

def OnlyHandoffOrderRelease (kind : UnboundOrderEnd) (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : HandoffOrderRelease cfg u, x.kind = kind ∧ v = x.apply

def OnlyUnorderedClaim (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : TaskWrite cfg u, x.kind = .claim ∧
    (taskOrder u.control u.startOrder x.m.taskID).ord.st ≠ 1 ∧
    (taskOrder u.control u.startOrder x.m.taskID).ord.st ≠ 2 ∧
    v = x.apply

def OnlyPreemptClaimOrder (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : PreemptClaimOrder cfg u, v = x.apply

def OnlyHandoffClaimOrder (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : HandoffClaimOrder cfg u, v = x.apply

def OnlyMutation (kind : TaskMutation) (u v : UnifiedState) : Prop :=
  ∃ cfg, ∃ x : TaskWrite cfg u, x.kind = kind ∧ v = x.apply

def OnlyReview (u v : UnifiedState) : Prop :=
  v = {u with reviewFlow := v.reviewFlow} ∧ WorkflowProgress.Step false u.reviewFlow v.reviewFlow

def OnlyReviewWrite (u v : UnifiedState) : Prop :=
  ∃ (m : TaskBoard.MemberSlot) (action : ReviewWrite), m ∈ u.board.members ∧ action.bound m ∧
    v = {u with reviews := (m.taskID,action) :: u.reviews}

def OnlyTarget (u v : UnifiedState) : Prop := v = {u with target := v.target}

open ResidualLedgerModel in
def RecordWrite (u v : UnifiedState) : Prop :=
  ∃ m : TaskBoard.MemberSlot, ∃ flag cats items, m ∈ u.board.members ∧
    recordResidualsStep u.ledger (memberKey m) "" false flag cats = some (v.ledger, items) ∧
    v = {u with ledger := v.ledger}

open ResidualLedgerModel in
def TriageWrite (kind : Nat) (u v : UnifiedState) : Prop :=
  ∃ author decision valid entries items,
    triageBatchStep u.ledger kind author decision true valid (ReviewAdvanceEvidence.nonblank decision)
      entries = some (v.ledger,items) ∧ v = {u with ledger := v.ledger}

open ResidualLedgerModel in
def AcceptWrite (kind : Nat) (u v : UnifiedState) : Prop :=
  ∃ author decision cats filter ref label items,
    acceptProposalsStep u.ledger kind author decision true true (ReviewAdvanceEvidence.nonblank decision)
      cats filter ref label = some (v.ledger,items) ∧ v = {u with ledger := v.ledger}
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

  | .putTaskDocument => OnlyCardMgmt u u' ∨ OnlySpecEdit u u' ∨ OnlyHandoffLinkEdit u u' ∨ HandoffStep HandoffDocEvent u u'
  | .postTaskMove => OnlyMutation .toReview u u' ∨ OnlyMutation .rework u u' ∨
      (∃ x : Completion u, u' = {u with board := x.board}) ∨ HandoffStep HandoffMoveEvent u u'
  | .postTaskConfirm => OnlyCardMgmtRequestConfirm u u'
  | .postTaskAssignee | .postTaskDecisionHuman | .postTaskDecisionLeader | .postTaskDecisionMode => OnlyCardMgmt u u'
  | .postTaskClaim => OnlyUnorderedClaim u u' ∨ OnlyPreemptClaimOrder u u' ∨
      OnlyExecutionLedger entry u u' ∨ OnlyOrderTxn .bind u u' ∨ OnlyHandoffClaimOrder u u'
  | .postTaskTakeover => OnlyMutation .takeover u u' ∨ ∃ changes, OnlyOrderTxn (.takeover changes) u u'
  | .postTaskReclaim => OnlyMutation .reclaim u u'
  | .postTaskRenew => OnlyMutation .renew u u'
  | .postTaskExecution => OnlyMutation .release u u' ∨ OnlyExecutionLedger entry u u' ∨ OnlyOrderTxn .release u u'
  | .postTaskObservation => OnlyServerReceipt u u'
  | .postTaskDeliveries => OnlyDeliveryAttestation u u'
  | .putTaskResiduals => RecordWrite u u'
  | .postResidualsTriageAgent => TriageWrite 1 u u'
  | .postResidualsTriageHuman => TriageWrite 2 u u'
  | .postResidualsTriageLeader => TriageWrite 3 u u'
  | .postResidualsAcceptHuman => AcceptWrite 2 u u'
  | .postResidualsAcceptLeader => AcceptWrite 3 u u'
  | .postTaskRequests => ∃ cl rq wd wr n t,
      CheckedNote cl rq wd wr u.board u.control n t ∧
      u' = {u with control := postRequest u.control n t}
  | .postTaskRequestAnswer => OnlyWorkerReq RequestAnswer u u'
  | .loopWorkerServe => (OnlyWorkerReq RequestWorker u u') ∨ OnlyShell entry u u' ∨ OnlyWorkerReq RequestAnswer u u' ∨
      ∃ key gen, lostScope u.board u.control key gen = true ∧
        u' = {u with control := forgetReplays u.control key.1 gen}
  | .postStartOrders => OnlyStandaloneOrderCreate u u' ∨
      (∃ pm id, ¬ u.board.isHandoffSucc id ∧
        CanReorder pm u.board id (taskOrder u.control u.startOrder id) ∧ u' = restartOrder u id) ∨
      OnlyHandoffOrderCreate u u'
  | .postStartOrderAccept => OnlyStartOrder OrderAccept u u'
  | .postStartOrderFail => OnlyStandaloneOrderEnd OrderFail u u' ∨ OnlyHandoffOrderRelease .fail u u'
  | .postStartOrderCancel => OnlyStandaloneOrderEnd OrderCancel u u' ∨ OnlyHandoffOrderRelease .cancel u u'
  | .postTaskHandoff => OnlyHandoffCommit u u' ∨ OnlyHandoffReplay u u'
  | .postTaskHandoffStopWrite => HandoffStep HandoffStopWriteEvent u u'
  | .postStartAuthorizations => HandoffGrantAuthStep u u'
  | .postHandoffFinish | .postScheduleCheckFailure => u' = u
  | .postStartAuthorizationRevoke => HandoffRevokeAuthStep u u'
  | .postHandoffIntents => u' = u ∨ HandoffReconcileIntentStep u u'
  | .loopStartOrderSweeper => OnlyStandaloneOrderEnd OrderSweep u u' ∨ OnlyHandoffOrderRelease .sweep u u' ∨
      HandoffStep HandoffExpireStopWriteEvent u u'
  | .loopWorkerHostAgent => OnlyStartOrder OrderHost u u' ∨ OnlyShell entry u u'
  | .postReviewsPlan | .postReviewsClose => OnlyReview u u' ∨ OnlyReviewWrite u u'
  | .postReviewsBatchAggregate => OnlyReview u u' ∨ OnlyShell entry u u'
  | .postReviewsAction => OnlyReviewWrite u u'
  | .postReviewsRuntimePrepare => OnlyRuntimePrepare u u'
  | .postReviewsRuntimeAction => OnlyServerReceipt u u' ∨ OnlyShell entry u u'
  | .postPublications => (OnlyReviewPub u u' ∧ PublicationPrepare u.reviewPub u'.reviewPub) ∨ OnlyShell entry u u'
  | .postPublicationConfirm => OnlyReviewPub u u' ∧ PublicationConfirm u.reviewPub u'.reviewPub
      ∨ OnlyReviewPub u u' ∧ PublicationCommit u.reviewPub u'.reviewPub
  | .postIntegrationClaim => OnlyTarget u u' ∧ u'.target.srv.gen = u.target.srv.gen + 1 ∧ u'.target.srv.ph = 1
  | .postIntegrationRenew => OnlyTarget u u' ∧ u'.target.srv.gen = u.target.srv.gen ∧ u'.target.srv.live = true
  | .postIntegrationAction => OnlyTarget u u' ∧ u'.target.srv.gen = u.target.srv.gen
  | .postIssuesResultsSave | .loopIssueResultClient => OnlyIssueSys u u'
  | .loopSessionIntegrate => OnlyTarget u u'
  | .loopArchiveCleanupCompaction => OnlyReviewCompaction u u'
  | .loopClientGC => OnlyClientGC u u' ∨ OnlyShell entry u u'
  | .loopWorkerReclaim => OnlyWorkerReclaim u u'
  | .loopOfflineGC => OnlyReviewCompaction u u'
  | .loopStartupOpenReopen => OnlyStartupLease u u'

theorem ledgerAllows {u : UnifiedState} (cfg : UnifiedConfig) (r : ExecutionRequest)
    (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.board (taskOrder u.control u.startOrder r.taskID) r)
    (h : executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.board (taskOrder u.control u.startOrder r.taskID) u.control r = some x) :
    entryAllows (ledgerOwner r.action.event) u (x.apply u) := by
  have frame : OnlyExecutionLedger (ledgerOwner r.action.event) u (x.apply u) :=
    ⟨cfg, r, x, rfl, h, rfl⟩
  unfold ledgerOwner at *
  split at frame <;> rename_i howner <;> simp [howner, entryAllows, frame]

theorem ledgerNotRenew (e : Event) : ledgerOwner e ≠ .postTaskRenew := by
  unfold ledgerOwner
  split <;> decide

end KanderFormal.Proofs.UnifiedWorkflowRefinement

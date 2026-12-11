import KanderFormal.Proofs.UnifiedWorkflowProdModel

/-! Production read/write refinement theorems (`UnifiedWorkflowRefinement`):
1. `lift_unified_terminal_path`: generalized transfer theorem extending
   `WorkflowProgress.lift_terminal_path` with a concrete read-view consistency
   contract across all read surfaces;
2. `readView_agrees_with_project`: proves exact read-view agreement on every
   well-formed `ProdState` (including `taskindex` sync and `rebuilding = true`
   fail-closed `none`, `claimView` vs `visibleClaim`, `review-deferred` default
   hide vs `include_deferred=true`, shared `eventLog` reset & non-lagging
   `policyState`, compaction warning preservation, and historical `committedExecs`);
3. `prod_step_refines_unified`: every concrete `ProdStep` preserves
   `ProdWellFormed` and refines to stuttering or a valid `UnifiedStep`;
4. `prod_refused_preserves_readView`: every refused production write leaves
   both `ProdState` and `readView` strictly unchanged;
5. `prod_refines_unified_terminal_path`: concrete instantiation on `ProdState`
   retaining ONLY the 6 explicit external TCB classes + finite headroom;
6. Stale-read, unflagged-stale-index, and deferred-filter negative controls,
   plus `audited` theorem registration for `formal/Audit.lean`. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## 1. General transfer theorem generalizing `WorkflowProgress.lift_terminal_path` -/

/-- General unified transfer theorem with concrete invariant and read-view
consistency contract (generalizing `WorkflowProgress.lift_terminal_path`):
given ANY concrete state space `σ`, invariant `inv : σ → Prop`, command
relation `command`, projection `project : σ → UnifiedState`, read-view map
`readView : σ → V`, and abstract read-view projection `abstractView : σ → UnifiedState → V`,
if every `UnifiedStep cfg` from an invariant-satisfying state lifts into a
finite `command` path preserving `inv` and `project`, and `readView` agrees
with `abstractView` on every state satisfying `inv`, then ANY `UnifiedStep`
terminal path from `project a` to `v` lifts into a finite concrete `command`
path from `a` to `b` with `inv b`, `project b = v`, and
`readView b = abstractView b v`. -/
theorem lift_unified_terminal_path {σ V : Type} {cfg : UnifiedConfig}
    (inv : σ → Prop)
    (command : σ → σ → Prop)
    (project : σ → UnifiedState)
    (readView : σ → V)
    (abstractView : σ → UnifiedState → V)
    (liftStep : ∀ a {u'}, inv a → UnifiedStep cfg (project a) u' →
      ∃ b, WorkflowProgress.Path command a b ∧ inv b ∧ project b = u')
    (viewAgrees : ∀ a, inv a → readView a = abstractView a (project a))
    {v : UnifiedState} (a : σ) (hInv : inv a)
    (p : WorkflowProgress.Path (UnifiedStep cfg) (project a) v) :
    ∃ b : σ,
      WorkflowProgress.Path command a b ∧
      inv b ∧
      project b = v ∧
      readView b = abstractView b v := by
  have liftPath : ∀ {s t : UnifiedState}, WorkflowProgress.Path (UnifiedStep cfg) s t →
      ∀ x : σ, inv x → project x = s → ∃ y : σ, WorkflowProgress.Path command x y ∧ inv y ∧ project y = t := by
    intro s t path
    induction path with
    | nil _ => intro x hIx hx; exact ⟨x, .nil _, hIx, hx⟩
    | cons e _ ih =>
      intro x hIx hx
      obtain ⟨mid, p1, hImid, hMid⟩ := liftStep x hIx (hx ▸ e)
      obtain ⟨y, p2, hIy, hY⟩ := ih mid hImid hMid
      exact ⟨y, p1.append p2, hIy, hY⟩
  obtain ⟨b, pCmd, hIb, hProj⟩ := liftPath p a hInv rfl
  exact ⟨b, pCmd, hIb, hProj, by rw [viewAgrees b hIb, hProj]⟩

/-! ## 2. Concrete read-view agreement (`readView_agrees_with_project`) -/

/-- Every well-formed concrete production state `p : ProdState` has `readView p`
strictly identical to `abstractReadViews (project p) ...` across all 36
state-sensitive GET routes, 5 read-only POST queries, and embedded
`server.TaskAccess` & `server.Subscribe`, including:
- `taskList = none` (fail-closed `CodeIndexRebuilding`) when `rebuilding = true`,
  and exact `authoritativeTaskRows` match when `rebuilding = false`;
- `claimView` (group `BranchSnapshot` resolved) vs `visibleClaim` (omitted);
- `residuals` default hiding of `review-deferred` vs `include_deferred=true` &
  explicit `category=review-deferred`;
- shared `eventLog` reset cursor & non-lagging `policyState`;
- historical `committedExecs` readback & non-masked `compactionWarning`. -/
theorem readView_agrees_with_project {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p) :
    readView p = abstractReadViews (project p) p.taskIndex.rebuilding p.env.now
      p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
      p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning
      p.boardFiles.deferredResidualIDs := by
  unfold readView abstractReadViews project
  cases hReb : p.taskIndex.rebuilding with
  | true => simp
  | false =>
    have hSync := hWF.indexSynced hReb
    simp [hSync]

/-! ## 3. Forward step refinement (`prod_step_refines_unified`) & refusal preservation -/

/-- Every concrete `ProdStep cfg p q` preserves `ProdWellFormed cfg` AND
refines to either stuttering (`project q = project p`, for index invalidation,
index rebuild, event-log trim, and clock ticks) or a valid
`UnifiedStep cfg (project p) (project q)` (for all 63 non-GET business routes
and 10 background loops). -/
theorem prod_step_refines_unified {cfg : UnifiedConfig} {p q : ProdState}
    (hWF : ProdWellFormed cfg p) (hStep : ProdStep cfg p q) :
    ProdWellFormed cfg q ∧
    (project q = project p ∨ UnifiedStep cfg (project p) (project q)) := by
  cases hStep with
  | execUnified _ hU =>
    have hInv' := (unified_step_preserves_inv hU hWF.unifiedInv).1
    refine ⟨?_, .inr hU⟩
    refine ⟨by simpa [project_applyUnifiedToProd] using hInv', ?_, ?_⟩
    · intro hReb
      simp only [applyUnifiedToProd] at hReb ⊢
      cases hOld : p.taskIndex.rebuilding with
      | true => simp [hOld] at hReb
      | false => simp
    · simp only [applyUnifiedToProd]; have := hWF.eventBounds; omega
  | invalidateIndex =>
    exact ⟨⟨hWF.unifiedInv, fun h => by simp at h, hWF.eventBounds⟩, .inl rfl⟩
  | rebuildIndex =>
    exact ⟨⟨hWF.unifiedInv, fun _ => rfl, hWF.eventBounds⟩, .inl rfl⟩
  | trimEventLog newFloor hLe hCur =>
    exact ⟨⟨hWF.unifiedInv, hWF.indexSynced, hCur⟩, .inl rfl⟩
  | tickClock delta =>
    refine ⟨⟨hWF.unifiedInv, ?_, hWF.eventBounds⟩, .inl rfl⟩
    intro hReb
    cases hOld : p.taskIndex.rebuilding with
    | true => simp [hOld] at hReb
    | false => simp

/-- Every refused production write (`ProdRefused cfg p q`) leaves the concrete
state `p`, projected `project p`, and all 43 read views `readView p` strictly
unchanged. -/
theorem prod_refused_preserves_readView {cfg : UnifiedConfig} {p q : ProdState}
    (hRef : ProdRefused cfg p q) :
    q = p ∧ project q = project p ∧ readView q = readView p := by
  cases hRef <;> exact ⟨rfl, rfl, rfl⟩

/-! ## 4. Concrete instantiation: `prod_refines_unified_terminal_path` -/

/-- Every abstract `UnifiedStep` constructor corresponds to a concrete
owning `ProdWriteEntry` executing `ProdStep.execUnified`. -/
theorem unifiedStep_lifts_to_prodStep {cfg : UnifiedConfig} {a : ProdState} {u' : UnifiedState}
    (hU : UnifiedStep cfg (project a) u') :
    ProdStep cfg a (applyUnifiedToProd a u') := by
  match hU with
  | h@(.stepStartOrder _) => exact .execUnified .postStartOrders h
  | h@(.stepWorkerRequest _) => exact .execUnified .postTaskRequests h
  | h@(.stepPreExisting _ _) => exact .execUnified .postDispatchAction h
  | h@(.stepDynamicStray _ _) => exact .execUnified .postReviewsAction h
  | h@(.stepDynamicReopen _ _) => exact .execUnified .postGroupRemoveMember h
  | h@(.stepReviewFlow _ _) => exact .execUnified .postReviewsAction h
  | h@(.clearReviewGate _ _) => exact .execUnified .postReviewsClose h
  | h@(.stepReviewPub _) => exact .execUnified .postPublicationConfirm h
  | h@(.stepMultiTakeover _ _ _) => exact .execUnified .postIntegrationAction h
  | h@(.stepTargetRewrite _ _ _) => exact .execUnified .loopSessionIntegrate h
  | h@(.stepResidual _ _) => exact .execUnified .putTaskResiduals h
  | h@(.stepControl _) => exact .execUnified .loopBoardRecovery h
  | h@(.attachAnchorReport _ _) => exact .execUnified .putTaskDocument h
  | h@(.attachSiblingReport _ _ _) => exact .execUnified .putTaskDocument h
  | h@(.admitIssueResult _ _ _ _ _) => exact .execUnified .postIssuesResultsViewQuery h
  | h@(.stepIssueProvider _ _) => exact .execUnified .postIssuesResultsSave h

/-- Concrete instantiation of `lift_unified_terminal_path` on `ProdState` with
ZERO dangling abstract simulation hypotheses (retaining ONLY the 6 explicit
external TCB classes + finite headroom via `unified_workflow_progress`):
from ANY well-formed reachable `ProdState`, there exists a concrete finite
`ProdStep` path to `pEnd` such that:
1. `ProdWellFormed cfg pEnd` holds and `pEnd.taskIndex.rebuilding = false`
   (SQLite `taskindex` synchronized with authoritative board/control files);
2. `readView pEnd` agrees with `abstractReadViews (project pEnd) ...`, reporting
   `taskList = some (renderVisibleList ...)`, terminal `outcomes = some (.deliver :: gs)`,
   and durable committed `issueSys = some sysEnd`;
3. `startOrder`, `workerReq`, `reviewFlow`, `multiTakeover`, `residual`, and
   `issueSys` ALL converge to their terminal states! -/
theorem prod_refines_unified_terminal_path
    {cfg : UnifiedConfig} {bounds : MultiTakeoverModel.MultiBounds}
    {gs : List WorkflowProgress.Goal} {startID : Nat}
    {p : ProdState} {jCleared : JointReviewProgress.JointState}
    {resEnd : ResidualProgress.UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (tcb : ExternalTCBContract)
    (hWF : ProdWellFormed cfg p)
    (hNoIss : (project p).issueSys = none)
    (hSoPref : StartOrderWorkerProgress.Path
      (StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth)
      StartOrderWorkerProgress.initJoint (project p).startOrder)
    (hSoCreated : (project p).startOrder.ord.st ≠ 0)
    (hSoTCB : StartOrderWorkerProgress.ExternalTCB cfg.startOrderParams cfg.startOrderAuth (project p).startOrder.claim.gen)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint (project p).workerReq)
    (hWrCreated : (project p).workerReq.req.st ≠ 0)
    (hWrTCB : WorkerRequestProgress.ExternalTCB cfg.wrRqP (project p).workerReq.req.rev)
    (hReviewClear : (project p).reviewGateCleared = true ∨
      (WorkflowProgress.Path JointReviewProgress.JointStep (project p).reviewFlow jCleared ∧
       ReviewFlowCleared jCleared))
    (hMultiPref : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) (project p).multiTakeover)
    (hMultiTCB : MultiTakeoverProgress.MultiTakeoverTCB (project p).multiTakeover)
    (hResPath : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep (project p).residual resEnd)
    (hResDone : ResidualProgress.cardOutcomes resEnd =
      some (resEnd.slots.map ResidualProgress.expectedTerminalOfSlot))
    (hSibLen : (project p).siblingEvidences.length = gs.length)
    (hAncBound : (project p).anchorEvidence.boundToIssue = true)
    (hAncSelf : (project p).anchorEvidence.anchorTaskID = (project p).anchorEvidence.taskID)
    (hAncRep : IssueAssessment.accepts "report"
      [(project p).anchorEvidence.isLarge, (project p).anchorEvidence.reportFound,
       (project p).anchorEvidence.reportNonblank] = true)
    (hSibAdm : IssueProviderJoint.allMembersAdmitted (project p).anchorEvidence.taskID
      [(project p).anchorEvidence.taskID]
      (IssueProviderJoint.deliveredSiblings gs (project p).siblingEvidences) = true)
    (hIssRoom : IssueProviderInvariant.HasRoom 5 cfg.issueParams
      (IssueProviderModel.initForWork
        (1 + (IssueProviderJoint.deliveredSiblings gs (project p).siblingEvidences).length)
        (some (IssueProviderJoint.workSetOf
          ⟨(project p).anchorEvidence, IssueProviderJoint.deliveredSiblings gs (project p).siblingEvidences⟩))))
    (hIssInputs : ¬ IssueProviderProgress.MissingInput cfg.issueParams cfg.issueAuthor cfg.issueBody goal grant
      (IssueProviderModel.initForWork
        (1 + (IssueProviderJoint.deliveredSiblings gs (project p).siblingEvidences).length)
        (some (IssueProviderJoint.workSetOf
          ⟨(project p).anchorEvidence, IssueProviderJoint.deliveredSiblings gs (project p).siblingEvidences⟩)))) :
    ∃ (pEnd : ProdState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (ProdStep cfg) p pEnd ∧
      ProdWellFormed cfg pEnd ∧
      pEnd.taskIndex.rebuilding = false ∧
      readView pEnd = abstractReadViews (project pEnd) false pEnd.env.now
        pEnd.controlFiles.groupBranchSnapshot pEnd.localJournals.eventLogCursor
        pEnd.localJournals.eventRetentionFloor pEnd.boardFiles.compactionWarning
        pEnd.boardFiles.deferredResidualIDs ∧
      (readView pEnd).outcomes = some (.deliver :: gs) ∧
      (readView pEnd).issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ := by
  obtain ⟨v, sysEnd, pUni, _, _, _, _, _, _, hOutV, hIssV, hSat, hRB⟩ :=
    unified_workflow_progress tcb hWF.unifiedInv hNoIss
      hSoPref hSoCreated hSoTCB hWrPref hWrCreated hWrTCB
      hReviewClear hMultiPref hMultiTCB hResPath hResDone
      hSibLen hAncBound hAncSelf hAncRep hSibAdm hIssRoom hIssInputs
  -- Instantiate lift_unified_terminal_path on ProdState with the real
  -- ProdWellFormed invariant, entryOfUnifiedStep mapping, and readView_agrees_with_project!
  let absView : ProdState → UnifiedState → ReadViews := fun a u =>
    abstractReadViews u a.taskIndex.rebuilding a.env.now
      a.controlFiles.groupBranchSnapshot a.localJournals.eventLogCursor
      a.localJournals.eventRetentionFloor a.boardFiles.compactionWarning
      a.boardFiles.deferredResidualIDs
  have hLiftStep : ∀ a {u'}, ProdWellFormed cfg a → UnifiedStep cfg (project a) u' →
      ∃ b, WorkflowProgress.Path (ProdStep cfg) a b ∧ ProdWellFormed cfg b ∧ project b = u' := by
    intro a u' hWa hU
    have hs : ProdStep cfg a (applyUnifiedToProd a u') := unifiedStep_lifts_to_prodStep hU
    exact ⟨applyUnifiedToProd a u', .cons hs (.nil _), (prod_step_refines_unified hWa hs).1, rfl⟩
  -- Lift the unified path through `lift_unified_terminal_path` using real readView_agrees_with_project
  obtain ⟨pMid, pProd1, hWFMid, hProjMid, _⟩ :=
    lift_unified_terminal_path (ProdWellFormed cfg) (ProdStep cfg) project readView absView
      hLiftStep (fun _ hW => readView_agrees_with_project hW) p hWF pUni
  -- Ensure taskIndex is rebuilt (rebuilding = false) via `ProdStep.rebuildIndex`
  let pEnd : ProdState := { pMid with
    taskIndex := ⟨authoritativeTaskRows pMid.env.now pMid.controlFiles.multiTakeover,
      false, pMid.taskIndex.indexVersion + 1⟩ }
  have pProdFull : WorkflowProgress.Path (ProdStep cfg) p pEnd :=
    pProd1.append (.cons .rebuildIndex (.nil _))
  have hWFEnd : ProdWellFormed cfg pEnd :=
    (prod_step_refines_unified hWFMid .rebuildIndex).1
  have hProjEnd : project pEnd = v := hProjMid
  have hViewEnd := readView_agrees_with_project hWFEnd
  have hOutEnd : (readView pEnd).outcomes = some (.deliver :: gs) := by
    simp [readView, hProjEnd, hOutV]
  have hIssEnd : (readView pEnd).issueSys = some sysEnd := by
    have : pEnd.boardFiles.issueSys = (project pEnd).issueSys := rfl
    simp [readView, this, hProjEnd, hIssV]
  exact ⟨pEnd, sysEnd, pProdFull, hWFEnd, rfl, hViewEnd, hOutEnd, hIssEnd, hSat, hRB⟩

/-! ## 5. Stale-read, unflagged-stale-index, and deferred-filter negative controls -/

/-- Negative control 1 (stale GET claim generation refused, then fresh accepted):
a caller holding a stale generation (`gen = 1`) read from an older `GET .../tasks/{task}`
after a member takeover (`gen = 2`) is refused (`ProdRefused.staleMemberWrite`),
leaving `readView` strictly unchanged, while refreshing `gen = 2` from the
current `readView` succeeds on `ServerClaim.write`. -/
theorem neg_stale_get_claim_gen_refused_then_fresh_accepted (cfg : UnifiedConfig) (p : ProdState)
    (hMem : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [{ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }] }) :
    ProdRefused cfg p p ∧
    (∀ q, ProdRefused cfg p q → readView q = readView p) ∧
    (∀ td ∈ (readView p).taskDetails, td.claimGen = 2 ∧
      step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
        (ServerClaim.enc ⟨true, 2, 2, true⟩)
        ⟨"write", [natV td.claimGen, natV td.claimGen, boolV false]⟩ =
          some (ServerClaim.enc ⟨true, 2, 2, true⟩)) := by
  have hGet0 : p.controlFiles.multiTakeover.members[0]? =
      some { MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ } := by
    simp [hMem]
  have hFail : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"write", [natV 1, natV 1, boolV false]⟩ = none := by
    rw [hMem]; exact MultiTakeoverProgress.refuse_stale_member_holder_republish
  refine ⟨.staleMemberWrite 1 hGet0 hFail, fun _ hR => (prod_refused_preserves_readView hR).2.2, ?_⟩
  intro td hTd
  simp only [readView, renderTaskDetails, hMem, List.map_cons, List.map_nil,
    List.mem_cons, List.not_mem_nil, or_false] at hTd
  subst hTd
  refine ⟨rfl, ?_⟩
  rw [hMem, ServerClaim.step_write]
  simp [MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
    MultiTakeoverModel.MultiBounds.claimParams, ServerClaim.Holder]

/-- Negative control 2 (stale GET target generation refused): a caller using a
stale target generation (`gen = 1`) from an older `GET .../integrations/{id}`
when the current target is `gen = 2` is refused (`ProdRefused.staleTargetConfirm`),
preserving `readView` unchanged. -/
theorem neg_stale_get_target_gen_refused (cfg : UnifiedConfig) (p : ProdState)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        coord := ⟨1, 1, true⟩,
        target := ⟨1, 2, 4, true, 2, 3, false, 1, true⟩ }) :
    ProdRefused cfg p p ∧
    (readView p).targetGen = 2 ∧
    (∀ q, ProdRefused cfg p q → readView q = readView p) := by
  have hFail : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
      ⟨"confirm", [boolV true, natV 1, natV 1, boolV true, boolV true,
        natV p.controlFiles.multiTakeover.coord.gen, boolV true, boolV true, natV 4,
        boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [hMt]; exact MultiTakeoverProgress.refuse_stale_target_gen_confirm
  exact ⟨.staleTargetConfirm 1 4 hFail, by simp [readView, hMt],
    fun _ hR => (prod_refused_preserves_readView hR).2.2⟩

/-- Negative control 3 (unflagged stale SQLite `taskindex` violates refinement):
if `p.taskIndex.rebuilding = false` while `p.taskIndex.rows` holds a stale card
column (`col = 2`) disagreeing with the authoritative file (`col = 3`), then
`readView p` STRICTLY disagrees with `abstractReadViews (project p) ...` AND
`ProdWellFormed cfg p` is FALSE — proving why setting `indexRebuilding = true`
(fail-closed `CodeIndexRebuilding`) is necessary for read refinement! -/
theorem neg_unflagged_stale_taskindex_violates_refinement (cfg : UnifiedConfig) (p : ProdState)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [MultiTakeoverProgress.readySlot 1 .deliver] })
    (hStaleIdx : p.taskIndex = ⟨[⟨1, 2, true, 1, 2, p.env.now + 30, 2⟩], false, 1⟩) :
    ¬ ProdWellFormed cfg p ∧
    (readView p).taskList ≠
      (abstractReadViews (project p) p.taskIndex.rebuilding p.env.now
        p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
        p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning
        p.boardFiles.deferredResidualIDs).taskList := by
  have hDiff : (readView p).taskList ≠
      (abstractReadViews (project p) p.taskIndex.rebuilding p.env.now
        p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
        p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning
        p.boardFiles.deferredResidualIDs).taskList := by
    simp [readView, abstractReadViews, project, hStaleIdx, hMt,
      renderVisibleList, authoritativeTaskRows, authoritativeRowOfSlot,
      MultiTakeoverProgress.readySlot]
  refine ⟨fun hWF => hDiff (congrArg ReadViews.taskList (readView_agrees_with_project hWF)), hDiff⟩

/-- Negative control 4 (`GET .../residuals` default hiding of `review-deferred`
without masking the residual completion gate): when `"item-def-1"` is a
`review-deferred` item, default `GET .../residuals` hides it while both
`include_deferred=true` and `category=review-deferred` return it, without
altering `unifiedOutcomes`. -/
theorem neg_default_residual_list_hides_deferred_without_masking_gate (p : ProdState)
    (hDef : p.boardFiles.deferredResidualIDs = ["item-def-1"])
    (hIdx : p.boardFiles.residual.ledger.taskIndex = ["item-open-1", "item-def-1"]) :
    "item-def-1" ∉ (readView p).residuals.defaultItems ∧
    "item-def-1" ∈ (readView p).residuals.withDeferredItems ∧
    "item-def-1" ∈ (readView p).residuals.categoryDeferredItems ∧
    (readView p).outcomes = unifiedOutcomes (project p) := by
  simp [readView, renderResidualList, hDef, hIdx]

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``prodWriteEntry_count,
    ``prodReadEntry_count,
    ``project_applyUnifiedToProd,
    ``lift_unified_terminal_path,
    ``readView_agrees_with_project,
    ``prod_step_refines_unified,
    ``prod_refused_preserves_readView,
    ``unifiedStep_lifts_to_prodStep,
    ``prod_refines_unified_terminal_path,
    ``neg_stale_get_claim_gen_refused_then_fresh_accepted,
    ``neg_stale_get_target_gen_refused,
    ``neg_unflagged_stale_taskindex_violates_refinement,
    ``neg_default_residual_list_hides_deferred_without_masking_gate ]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

import KanderFormal.Proofs.UnifiedWorkflowProdModel

/-! Production read/write refinement theorems (`UnifiedWorkflowRefinement`):
1. `lift_unified_terminal_path`: generalized transfer theorem extending
   `WorkflowProgress.lift_terminal_path` with a concrete read-view contract;
2. `readOnlyQuery_preserves_state`: all 43 read entries (`36 GET + 5 read-only
   POST + 2 embedded Go APIs`) strictly leave `ProdState`, `project`, and
   `readView` unchanged;
3. `readView_agrees_with_project`: independent concrete `readView` (using
   `concreteOutcomes` without calling `project`) agrees with `abstractReadViews`
   on every well-formed `ProdState`;
4. `prod_step_refines_unified`: every `ProdStep` (constrained by `entryAllows`)
   preserves `ProdWellFormed` and refines to stuttering or `UnifiedStep`;
5. `evalProdWrite_rejected_preserves_readView` & `evalProdWrite_*_accepted_refines`:
   non-tautological operational request semantics proving rejections preserve
   `ProdState`/`readView` while accepted requests refine to `ProdStep`;
6. `clock_advance_flips_visibleClaim_lapsed`: monotonic `tickClock` genuinely
   flips `visibleClaim.lapsed` from `false` to `true` across persisted
   `claimExpiresAt` without rewriting `taskIndex.rows`;
7. `unifiedStep_lifts_to_prodStep` & `prod_refines_unified_terminal_path`:
   maps EVERY `UnifiedStep`, `MultiTakeoverStep`, and `ControlPlaneStep`
   constructor to its exact owning mutating `ProdWriteEntry` satisfying
   `entryAllows`, lifting `unified_workflow_progress` under substantive
   `UnifiedProgressPreconditions` (zero pre-assumed review/residual paths!);
8. Negative controls (`neg_wrong_route_refused_by_entryAllows`, stale GET
   member/target refusals + fresh accept, unflagged stale `taskindex`,
   `review-deferred` filtering), plus `audited` registration for `Audit.lean`. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## 1. General transfer theorem & read-only query preservation -/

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

/-- All 43 read-only entries (`36 GET + 5 read-only POST + 2 embedded Go APIs`)
leave concrete `ProdState`, projected `project p`, and `readView p` strictly
unchanged. -/
theorem readOnlyQuery_preserves_state (entry : ProdReadEntry) (p : ProdState) :
    (readOnlyQuery entry p).1 = p ∧
    project (readOnlyQuery entry p).1 = project p ∧
    readView (readOnlyQuery entry p).1 = readView p :=
  ⟨rfl, rfl, rfl⟩

/-! ## 2. Concrete read-view agreement & clock-driven `lapsed` theorem -/

theorem concreteOutcomes_eq_unifiedOutcomes (p : ProdState) :
    concreteOutcomes p.boardFiles p.controlFiles = unifiedOutcomes (project p) := by
  rfl

/-- Every well-formed concrete production state `p : ProdState` has `readView p`
strictly identical to `abstractReadViews (project p) p.controlFiles.claimExpiresAt ...`
across all 43 read entries, with `taskList` derived from persisted `claimExpiresAt`
and `outcomes` derived independently via `concreteOutcomes`. -/
theorem readView_agrees_with_project {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p) :
    readView p = abstractReadViews (project p) p.controlFiles.claimExpiresAt
      p.taskIndex.rebuilding p.env.now
      p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
      p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning
      p.boardFiles.deferredResidualIDs := by
  unfold readView abstractReadViews project
  have hOut : concreteOutcomes p.boardFiles p.controlFiles = unifiedOutcomes (project p) := rfl
  cases hReb : p.taskIndex.rebuilding with
  | true => simp [hOut, project]
  | false =>
    have hSync := hWF.indexSynced hReb
    simp [hSync, hOut, project]

/-! ## 3. Forward step refinement & operational `evalProdWrite` theorems -/

/-- Every concrete `ProdStep cfg p q` (constrained by `entryAllows` on
`execUnified`, and keeping persisted `claimExpiresAt` / `taskIndex.rows` intact
across `tickClock`) preserves `ProdWellFormed cfg` and refines to stuttering or
a valid `UnifiedStep cfg (project p) (project q)`. -/
theorem prod_step_refines_unified {cfg : UnifiedConfig} {p q : ProdState}
    (hWF : ProdWellFormed cfg p) (hStep : ProdStep cfg p q) :
    ProdWellFormed cfg q ∧
    (project q = project p ∨ UnifiedStep cfg (project p) (project q)) := by
  cases hStep with
  | execUnified _ hU _ =>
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
  | trimEventLog newFloor _ hCur =>
    exact ⟨⟨hWF.unifiedInv, hWF.indexSynced, hCur⟩, .inl rfl⟩
  | tickClock delta =>
    exact ⟨⟨hWF.unifiedInv, hWF.indexSynced, hWF.eventBounds⟩, .inl rfl⟩

/-- Non-tautological refusal theorem: whenever the concrete operational
evaluator `evalProdWrite cfg p req` rejects a request (`ProdRefused cfg p req err q`),
the returned state `q` equals `p`, `project q = project p`, and `readView q = readView p`. -/
theorem evalProdWrite_rejected_preserves_readView {cfg : UnifiedConfig} {p q : ProdState}
    {req : ProdWriteRequest} {err : ProdWriteError}
    (hRef : ProdRefused cfg p req err q) :
    q = p ∧ project q = project p ∧ readView q = readView p := by
  unfold ProdRefused evalProdWrite at hRef
  cases req with
  | memberWrite idx presGen presTokGen isTakeover =>
    dsimp only at hRef
    cases hGet : p.controlFiles.multiTakeover.members[idx]? with
    | none => simp [hGet] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    | some m =>
      simp only [hGet] at hRef
      cases hK : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
          (ServerClaim.enc m.claim) ⟨"write", [natV presGen, natV presTokGen, boolV isTakeover]⟩ with
      | none => simp [hK] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
      | some _ => simp [hK] at hRef
  | targetConfirm reqGen reqCoordGen reqRev =>
    dsimp only at hRef
    cases hK : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
        (ServerIntegration.enc p.controlFiles.multiTakeover.target)
        ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
          natV reqCoordGen, boolV true, boolV true, natV reqRev,
          boolV true, boolV true, boolV true, boolV true]⟩ with
    | none => simp [hK] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    | some _ => simp [hK] at hRef
  | indexedListQuery =>
    dsimp only at hRef
    cases hReb : p.taskIndex.rebuilding with
    | true => simp [hReb] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    | false => simp [hReb] at hRef
  | issueAdmit gs ev =>
    dsimp only at hRef
    cases hSome : p.boardFiles.issueSys.isSome with
    | true => simp [hSome] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    | false =>
      simp only [hSome, Bool.false_eq_true, ↓reduceIte] at hRef
      cases hAdm : admitFromUnified gs (project p) ev with
      | none => simp [hAdm] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
      | some _ => simp [hAdm] at hRef
  | routeDispatch entry uNext =>
    dsimp only at hRef
    letI := Classical.propDecidable
    by_cases hU : UnifiedStep cfg (project p) uNext
    · by_cases hA : entryAllows entry (project p) uNext
      · simp [hU, hA] at hRef
      · simp [hU, hA] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    · simp [hU] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩

/-- Accepted `.routeDispatch` under `evalProdWrite` strictly refines to a
constrained `ProdStep.execUnified entry hU hAllows`. -/
theorem evalProdWrite_routeDispatch_accepted_refines {cfg : UnifiedConfig} {p q : ProdState}
    {entry : ProdWriteEntry} {uNext : UnifiedState}
    (hAcc : evalProdWrite cfg p (.routeDispatch entry uNext) = .accepted q) :
    ProdStep cfg p q := by
  unfold evalProdWrite at hAcc
  letI := Classical.propDecidable
  by_cases hU : UnifiedStep cfg (project p) uNext
  · by_cases hA : entryAllows entry (project p) uNext
    · simp only [hU, hA, and_self, ↓reduceIte, ProdWriteOutcome.accepted.injEq] at hAcc
      subst hAcc
      exact .execUnified entry hU hA
    · simp [hU, hA] at hAcc
  · simp [hU] at hAcc

/-- Accepted `.issueAdmit` under `evalProdWrite` strictly refines to
`ProdStep.execUnified .postIssuesResultsSave`. -/
theorem evalProdWrite_issueAdmit_accepted_refines {cfg : UnifiedConfig} {p q : ProdState}
    {gs : List WorkflowProgress.Goal} {ev : IssueProviderJoint.GroupWorkEvidence}
    (hAcc : evalProdWrite cfg p (.issueAdmit gs ev) = .accepted q) :
    ProdStep cfg p q := by
  unfold evalProdWrite at hAcc
  cases hIss : p.boardFiles.issueSys with
  | some _ => simp [hIss] at hAcc
  | none =>
    simp only [hIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte] at hAcc
    cases hAdm : admitFromUnified gs (project p) ev with
    | none => simp [hAdm] at hAcc
    | some sys0 =>
      simp only [hAdm, ProdWriteOutcome.accepted.injEq] at hAcc
      subst hAcc
      have hU : UnifiedStep cfg (project p) { project p with issueSys := some sys0 } :=
        .admitIssueResult gs ev sys0 (by simp [project, hIss]) hAdm
      exact .execUnified .postIssuesResultsSave hU rfl

/-- Clock-driven lease lapse theorem: on ANY well-formed `p` with synced
`taskIndex` (`rebuilding = false`), `p.env.now = 100`, and held member 1 whose
persisted lease expires at `130`, advancing the clock by `30` via
`ProdStep.tickClock 30` preserves `ProdWellFormed`, leaves persisted
`claimExpiresAt` AND `taskIndex.rows` untouched, and flips `visibleClaim.lapsed`
for task 1 from `false` (`now = 100`) to `true` (`now = 130`)! -/
theorem clock_advance_flips_visibleClaim_lapsed {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p)
    (hNoReb : p.taskIndex.rebuilding = false)
    (hNow : p.env.now = 100)
    (hExp : p.controlFiles.claimExpiresAt 1 = 130)
    (hMem : p.controlFiles.multiTakeover.members = [MultiTakeoverProgress.readySlot 1 .deliver]) :
    let q : ProdState := { p with env := { p.env with now := p.env.now + 30 } }
    ProdStep cfg p q ∧
    ProdWellFormed cfg q ∧
    q.controlFiles.claimExpiresAt 1 = 130 ∧
    q.taskIndex.rows = p.taskIndex.rows ∧
    (readView p).taskList = some [⟨1, 3, 1, false, 2⟩] ∧
    (readView q).taskList = some [⟨1, 3, 1, true, 2⟩] := by
  intro q
  have hStep : ProdStep cfg p q := .tickClock 30
  have hWFq := (prod_step_refines_unified hWF hStep).1
  have hRows : p.taskIndex.rows = [⟨1, 3, true, 1, 2, 130, 2⟩] := by
    have hSync := hWF.indexSynced hNoReb
    simp [hSync, authoritativeTaskRows, authoritativeRowOfSlot, hMem,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot, hExp]
  have hListP : (readView p).taskList = some [⟨1, 3, 1, false, 2⟩] := by
    simp [readView, hNoReb, hRows, renderVisibleList, hNow]
  have hListQ : (readView q).taskList = some [⟨1, 3, 1, true, 2⟩] := by
    simp [q, readView, hNoReb, hRows, renderVisibleList, hNow]
  exact ⟨hStep, hWFq, hExp, rfl, hListP, hListQ⟩

/-! ## 4. Exact Route Lifting (`unifiedStep_lifts_to_prodStep`) & Terminal Path Refinement -/

/-- Every abstract `UnifiedStep` constructor — and every inner
`MultiTakeoverStep` (37 constructors) and `ControlPlaneStep` (13 constructors) —
lifts to its exact owning mutating `ProdWriteEntry` satisfying `entryAllows`! -/
theorem unifiedStep_lifts_to_prodStep {cfg : UnifiedConfig} {a : ProdState} {u' : UnifiedState}
    (hU : UnifiedStep cfg (project a) u') :
    ∃ entry : ProdWriteEntry,
      entryAllows entry (project a) u' ∧
      ProdStep cfg a (applyUnifiedToProd a u') := by
  cases hU with
  | stepStartOrder hs =>
    exact ⟨.postStartOrders, rfl, .execUnified .postStartOrders (.stepStartOrder hs) rfl⟩
  | stepWorkerRequest hs =>
    exact ⟨.postTaskRequests, rfl, .execUnified .postTaskRequests (.stepWorkerRequest hs) rfl⟩
  | stepPreExisting hSome hs =>
    exact ⟨.postDispatchAction, Or.inr (Or.inl rfl),
      .execUnified .postDispatchAction (.stepPreExisting hSome hs) (Or.inr (Or.inl rfl))⟩
  | stepDynamicStray hSome hs =>
    exact ⟨.postReviewsAction, Or.inr (Or.inl rfl),
      .execUnified .postReviewsAction (.stepDynamicStray hSome hs) (Or.inr (Or.inl rfl))⟩
  | stepDynamicReopen hSome hs =>
    exact ⟨.postGroupRemoveMember, Or.inr (Or.inr rfl),
      .execUnified .postGroupRemoveMember (.stepDynamicReopen hSome hs) (Or.inr (Or.inr rfl))⟩
  | stepReviewPub hs =>
    exact ⟨.postPublicationConfirm, rfl, .execUnified .postPublicationConfirm (.stepReviewPub hs) rfl⟩
  | clearReviewGate hUnset hCleared =>
    exact ⟨.postReviewsClose, Or.inl rfl,
      .execUnified .postReviewsClose (.clearReviewGate hUnset hCleared) (Or.inl rfl)⟩
  | @stepMultiTakeover mt' hNoIss hGate hMt =>
    have hPick : ∃ entry : ProdWriteEntry, entryAllows entry (project a) { project a with multiTakeover := mt' } := by
      cases hMt with
      | advanceToTodo => exact ⟨.postTaskMove, Or.inr (Or.inl rfl)⟩
      | claimMember => exact ⟨.postTaskClaim, rfl⟩
      | submitMember => exact ⟨.postTaskDeliveries, rfl⟩
      | republishMember => exact ⟨.postTaskDeliveries, rfl⟩
      | archiveCancelMember => exact ⟨.postTaskMove, Or.inr (Or.inl rfl)⟩
      | withdrawAfterReserve => exact ⟨.postGroupRemoveMember, Or.inl rfl⟩
      | expireMember => exact ⟨.postTaskObservation, Or.inr rfl⟩
      | renewMember => exact ⟨.postTaskRenew, rfl⟩
      | releaseMember => exact ⟨.postTaskObservation, Or.inr rfl⟩
      | auditMember => exact ⟨.postTaskExecution, Or.inr (Or.inl rfl)⟩
      | takeoverMember => exact ⟨.postTaskTakeover, rfl⟩
      | reclaimMember => exact ⟨.postTaskReclaim, rfl⟩
      | sealReview => exact ⟨.postReviewsClose, Or.inr (Or.inl rfl)⟩
      | claimCoord => exact ⟨.postGroupClaim, rfl⟩
      | renewCoord => exact ⟨.postGroupRenew, rfl⟩
      | expireCoord => exact ⟨.postGroupObservation, rfl⟩
      | stopCoord => exact ⟨.postGroupObservation, rfl⟩
      | releaseCoord => exact ⟨.postGroupRelease, rfl⟩
      | startPagedUpload => exact ⟨.postIntegrationRosterParts, Or.inl rfl⟩
      | storeUploadPart => exact ⟨.postIntegrationRosterParts, Or.inl rfl⟩
      | repeatUploadPart => exact ⟨.postIntegrationRosterParts, Or.inl rfl⟩
      | expireUpload => exact ⟨.postIntegrationRosterParts, Or.inl rfl⟩
      | refreshUpload => exact ⟨.postIntegrationRosterParts, Or.inl rfl⟩
      | abortUpload => exact ⟨.postIntegrationRosterParts, Or.inl rfl⟩
      | reserveDirect => exact ⟨.postIntegrationClaim, Or.inl ⟨rfl, rfl⟩⟩
      | reserveFromUpload => exact ⟨.postIntegrationRosterClaim, Or.inl rfl⟩
      | renewTarget => exact ⟨.postIntegrationRenew, rfl⟩
      | expireTarget => exact ⟨.postIntegrationAction, Or.inl rfl⟩
      | releaseTarget => exact ⟨.postIntegrationAction, Or.inl rfl⟩
      | recordPushIntent => exact ⟨.postIntegrationAction, Or.inl rfl⟩
      | applyCurrentPush => exact ⟨.loopSessionIntegrate, Or.inl rfl⟩
      | applyRacedPush => exact ⟨.loopSessionIntegrate, Or.inl rfl⟩
      | confirmTarget => exact ⟨.postIntegrationAction, Or.inl rfl⟩
      | prepareWrap => exact ⟨.postDispatchAction, Or.inl rfl⟩
      | endWrap => exact ⟨.postDispatchAction, Or.inl rfl⟩
      | acceptWrap => exact ⟨.postDispatchAction, Or.inl rfl⟩
      | finishMember => exact ⟨.postTaskConfirm, Or.inr (Or.inl rfl)⟩
    obtain ⟨entry, hAllow⟩ := hPick
    exact ⟨entry, hAllow, .execUnified entry (.stepMultiTakeover hNoIss hGate hMt) hAllow⟩
  | stepTargetRewrite allowFaults hSome hs =>
    exact ⟨.loopSessionIntegrate, Or.inr rfl,
      .execUnified .loopSessionIntegrate (.stepTargetRewrite allowFaults hSome hs) (Or.inr rfl)⟩
  | stepResidual hNoIss hKeep hs =>
    exact ⟨.putTaskResiduals, rfl, .execUnified .putTaskResiduals (.stepResidual hNoIss hKeep hs) rfl⟩
  | @stepControl c' hC =>
    have hPick : ∃ entry : ProdWriteEntry, entryAllows entry (project a) { project a with control := c' } := by
      cases hC with
      | cardMgmt => exact ⟨.postTasks, rfl⟩
      | serverReceipt => exact ⟨.postProjects, rfl⟩
      | policy => exact ⟨.putProjectPolicy, rfl⟩
      | binding => exact ⟨.postProjectBinding, rfl⟩
      | hostHeartbeat => exact ⟨.postHostHeartbeat, rfl⟩
      | issueImport => exact ⟨.postIssuesImport, rfl⟩
      | archivePrune => exact ⟨.loopArchiveCleanupCompaction, rfl⟩
      | reviewCompaction => exact ⟨.loopArchiveCleanupCompaction, rfl⟩
      | serverGC => exact ⟨.postServerGC, rfl⟩
      | clientGC => exact ⟨.loopArchiveCleanupCompaction, rfl⟩
      | startupLoad => exact ⟨.loopStartupOpenReopen, rfl⟩
      | importPub => exact ⟨.postProjectImport, rfl⟩
      | maintStep => exact ⟨.loopRebuildWorkerRecovery, rfl⟩
    obtain ⟨entry, hAllow⟩ := hPick
    exact ⟨entry, hAllow, .execUnified entry (.stepControl hC) hAllow⟩
  | attachAnchorReport rep hNoIss =>
    exact ⟨.putTaskDocument, Or.inr rfl,
      .execUnified .putTaskDocument (.attachAnchorReport rep hNoIss) (Or.inr rfl)⟩
  | attachSiblingReport rep hNoIss hSibs =>
    exact ⟨.putTaskDocument, Or.inr rfl,
      .execUnified .putTaskDocument (.attachSiblingReport rep hNoIss hSibs) (Or.inr rfl)⟩
  | admitIssueResult gs ev sys0 hNone hAdm =>
    exact ⟨.postIssuesResultsSave, rfl,
      .execUnified .postIssuesResultsSave (.admitIssueResult gs ev sys0 hNone hAdm) rfl⟩
  | stepIssueProvider hSome hs =>
    exact ⟨.postIssuesResultsSave, rfl,
      .execUnified .postIssuesResultsSave (.stepIssueProvider hSome hs) rfl⟩

/-- Concrete instantiation of `lift_unified_terminal_path` on `ProdState` using
`unified_workflow_progress` under substantive `UnifiedProgressPreconditions`
(ZERO pre-assumed review/residual paths, ZERO placeholder `True` TCB fields,
and every mutating step gated by `entryAllows`):
from ANY well-formed reachable `ProdState` with pre-delivery rework ops and
substantive preconditions, there exists a finite `ProdStep` path to `pEnd`
where `ProdWellFormed cfg pEnd`, `pEnd.taskIndex.rebuilding = false`,
`readView pEnd` agrees with `abstractReadViews`, `(readView pEnd).outcomes = some (.deliver :: gs)`,
and durable committed `issueSys = some sysEnd`. -/
theorem prod_refines_unified_terminal_path
    {cfg : UnifiedConfig} {bounds : MultiTakeoverModel.MultiBounds}
    {gs : List WorkflowProgress.Goal} {startID : Nat}
    {p : ProdState} {sMid : JointReviewProgress.JointState}
    {ops : List JointReviewReworkOps.ReworkOp}
    {mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry} {basis : String}
    {pages : List JointReviewProgress.DeliveryUploadPage}
    {o : ReviewedDelivery.Observation} {header : JointReviewProgress.UploadHeader}
    {actor : JointReviewProgress.UploadActor}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hWF : ProdWellFormed cfg p)
    (hNoIss : (project p).issueSys = none)
    (hSoPref : StartOrderWorkerProgress.Path
      (StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth)
      StartOrderWorkerProgress.initJoint (project p).startOrder)
    (hSoCreated : (project p).startOrder.ord.st ≠ 0)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint (project p).workerReq)
    (hWrCreated : (project p).workerReq.req.st ≠ 0)
    (hCore : (project p).residual.core = .jointReview sMid)
    (hPre : ∀ b, sMid ≠ .delivery b)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (hMultiPref : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) (project p).multiTakeover)
    (pre : UnifiedProgressPreconditions cfg (project p) gs grant goal) :
    ∃ (pEnd : ProdState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (ProdStep cfg) p pEnd ∧
      ProdWellFormed cfg pEnd ∧
      pEnd.taskIndex.rebuilding = false ∧
      readView pEnd = abstractReadViews (project pEnd) pEnd.controlFiles.claimExpiresAt
        false pEnd.env.now
        pEnd.controlFiles.groupBranchSnapshot pEnd.localJournals.eventLogCursor
        pEnd.localJournals.eventRetentionFloor pEnd.boardFiles.compactionWarning
        pEnd.boardFiles.deferredResidualIDs ∧
      (readView pEnd).outcomes = some (.deliver :: gs) ∧
      (readView pEnd).issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ := by
  obtain ⟨v, sysEnd, pUni, _, _, _, _, _, _, hOutV, _, hIssV, hSat, hRB⟩ :=
    unified_workflow_progress (actor := actor) hWF.unifiedInv hNoIss
      hSoPref hSoCreated hWrPref hWrCreated hCore hPre hAdm hMultiPref pre
  let absView : ProdState → UnifiedState → ReadViews := fun a u =>
    abstractReadViews u a.controlFiles.claimExpiresAt a.taskIndex.rebuilding a.env.now
      a.controlFiles.groupBranchSnapshot a.localJournals.eventLogCursor
      a.localJournals.eventRetentionFloor a.boardFiles.compactionWarning
      a.boardFiles.deferredResidualIDs
  have hLiftStep : ∀ a {u'}, ProdWellFormed cfg a → UnifiedStep cfg (project a) u' →
      ∃ b, WorkflowProgress.Path (ProdStep cfg) a b ∧ ProdWellFormed cfg b ∧ project b = u' := by
    intro a u' hWa hU
    obtain ⟨_, _, hs⟩ := unifiedStep_lifts_to_prodStep hU
    exact ⟨applyUnifiedToProd a u', .cons hs (.nil _), (prod_step_refines_unified hWa hs).1, rfl⟩
  obtain ⟨pMid, pProd1, hWFMid, hProjMid, _⟩ :=
    lift_unified_terminal_path (ProdWellFormed cfg) (ProdStep cfg) project readView absView
      hLiftStep (fun _ hW => readView_agrees_with_project hW) p hWF pUni
  let pEnd : ProdState := { pMid with
    taskIndex := ⟨authoritativeTaskRows pMid.controlFiles.claimExpiresAt pMid.controlFiles.multiTakeover,
      false, pMid.taskIndex.indexVersion + 1⟩ }
  have pProdFull : WorkflowProgress.Path (ProdStep cfg) p pEnd :=
    pProd1.append (.cons .rebuildIndex (.nil _))
  have hWFEnd : ProdWellFormed cfg pEnd :=
    (prod_step_refines_unified hWFMid .rebuildIndex).1
  have hProjEnd : project pEnd = v := hProjMid
  have hViewEnd := readView_agrees_with_project hWFEnd
  have hOutEnd : (readView pEnd).outcomes = some (.deliver :: gs) := by
    change concreteOutcomes pEnd.boardFiles pEnd.controlFiles = some (.deliver :: gs)
    rw [concreteOutcomes_eq_unifiedOutcomes, hProjEnd, hOutV]
  have hIssEnd : (readView pEnd).issueSys = some sysEnd := by
    have : pEnd.boardFiles.issueSys = (project pEnd).issueSys := rfl
    simp [readView, this, hProjEnd, hIssV]
  exact ⟨pEnd, sysEnd, pProdFull, hWFEnd, rfl, hViewEnd, hOutEnd, hIssEnd, hSat, hRB⟩

/-! ## 5. Route-Misuse, Stale-Read, Stale-Index, and Deferred-Filter Negative Controls -/

/-- Negative control 1 (wrong mutating route refused by `entryAllows` & `evalProdWrite`):
1. `PUT .../policy` (`.putProjectPolicy`) CANNOT execute a step that mutates
   `multiTakeover.members` (or `issueSys`);
2. `POST .../tasks/{task}/claim` (`.postTaskClaim`) CANNOT execute a step that
   mutates `multiTakeover.target`;
3. `POST .../groups/{group}/claim` (`.postGroupClaim`) CANNOT execute a step
   that mutates `issueSys`;
4. When a valid `UnifiedStep` exists for `uNext` but violates `entryAllows`,
   `evalProdWrite cfg p (.routeDispatch entry uNext)` returns
   `.rejected .routeDisallowed p`! -/
theorem neg_wrong_route_refused_by_entryAllows (cfg : UnifiedConfig) (p : ProdState)
    (uNext : UnifiedState) :
    (uNext.multiTakeover ≠ (project p).multiTakeover → ¬ entryAllows .putProjectPolicy (project p) uNext) ∧
    (uNext.multiTakeover.target ≠ (project p).multiTakeover.target → ¬ entryAllows .postTaskClaim (project p) uNext) ∧
    (uNext.issueSys ≠ (project p).issueSys → ¬ entryAllows .postGroupClaim (project p) uNext) ∧
    (UnifiedStep cfg (project p) uNext → ¬ entryAllows .putProjectPolicy (project p) uNext →
      ProdRefused cfg p (.routeDispatch .putProjectPolicy uNext) .routeDisallowed p) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hNe hAllow
    have hEq := congrArg UnifiedState.multiTakeover hAllow
    exact hNe hEq
  · intro hNe hAllow
    have hEq := congrArg (fun u => u.multiTakeover.target) hAllow
    exact hNe hEq
  · intro hNe hAllow
    have hEq := congrArg UnifiedState.issueSys hAllow
    exact hNe hEq
  · intro hU hNotAllow
    unfold ProdRefused evalProdWrite
    letI := Classical.propDecidable
    simp [hU, hNotAllow]

/-- Negative control 2 (stale GET claim generation refused by `evalProdWrite`,
then fresh generation read from `readView` ACCEPTED with real state advance):
a caller holding stale `gen = 1` is operationally rejected (`ProdRefused ... .staleMemberClaim p`)
with `readView` unchanged, while using `td.claimGen = 2` from `(readView p).taskDetails`
is ACCEPTED by `evalProdWrite`, advancing `eventLogCursor`! -/
theorem neg_stale_get_claim_gen_refused_then_fresh_accepted (cfg : UnifiedConfig) (p : ProdState)
    (hMem : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [{ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }] }) :
    ProdRefused cfg p (.memberWrite 0 1 1 false) .staleMemberClaim p ∧
    (∀ q, ProdRefused cfg p (.memberWrite 0 1 1 false) .staleMemberClaim q → readView q = readView p) ∧
    (∀ td ∈ (readView p).taskDetails, td.claimGen = 2 ∧
      ∃ q, evalProdWrite cfg p (.memberWrite 0 td.claimGen td.claimGen false) = .accepted q ∧
        q.localJournals.eventLogCursor = p.localJournals.eventLogCursor + 1) := by
  have hGet0 : p.controlFiles.multiTakeover.members[0]? =
      some { MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ } := by
    simp [hMem]
  have hFail : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"write", [natV 1, natV 1, boolV false]⟩ = none := by
    rw [hMem]; exact MultiTakeoverProgress.refuse_stale_member_holder_republish.1 1
  have hRef : ProdRefused cfg p (.memberWrite 0 1 1 false) .staleMemberClaim p := by
    unfold ProdRefused evalProdWrite
    simp [hGet0, hFail]
  refine ⟨hRef, fun _ hR => (evalProdWrite_rejected_preserves_readView hR).2.2, ?_⟩
  intro td hTd
  simp only [readView, renderTaskDetails, hMem, List.map_cons, List.map_nil,
    List.mem_cons, List.not_mem_nil, or_false] at hTd
  subst hTd
  refine ⟨rfl, ?_⟩
  have hOk : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"write", [natV 2, natV 2, boolV false]⟩ = some (ServerClaim.enc ⟨true, 2, 2, true⟩) := by
    rw [hMem, ServerClaim.step_write]
    simp [MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
      MultiTakeoverModel.MultiBounds.claimParams, ServerClaim.Holder]
  refine ⟨{ p with localJournals := { p.localJournals with eventLogCursor := p.localJournals.eventLogCursor + 1 } }, ?_, rfl⟩
  unfold evalProdWrite
  simp [hGet0, hOk]

/-- Negative control 3 (stale GET target generation refused by `evalProdWrite`):
a caller using stale target `gen = 1` when current target is `gen = 2` is
operationally rejected (`ProdRefused ... .staleTargetIntegration p`), preserving
`readView` unchanged. -/
theorem neg_stale_get_target_gen_refused (cfg : UnifiedConfig) (p : ProdState)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        coord := ⟨1, 1, true⟩,
        target := ⟨1, 2, 4, true, 2, 3, false, 1, true⟩ }) :
    ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration p ∧
    (readView p).targetGen = 2 ∧
    (∀ q, ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration q → readView q = readView p) := by
  have hFail : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
      ⟨"confirm", [boolV true, natV 1, natV 1, boolV true, boolV true,
        natV 1, boolV true, boolV true, natV 4,
        boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [hMt]; exact MultiTakeoverProgress.refuse_stale_target_gen_confirm.2.1
  have hRef : ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration p := by
    unfold ProdRefused evalProdWrite
    simp [hFail]
  exact ⟨hRef, by simp [readView, hMt], fun _ hR => (evalProdWrite_rejected_preserves_readView hR).2.2⟩

/-- Negative control 4 (unflagged stale SQLite `taskindex` violates refinement):
if `p.taskIndex.rebuilding = false` while `p.taskIndex.rows` holds a stale card
column (`col = 2`) disagreeing with the authoritative file (`col = 3`), then
`readView p` STRICTLY disagrees with `abstractReadViews` AND `¬ ProdWellFormed cfg p`. -/
theorem neg_unflagged_stale_taskindex_violates_refinement (cfg : UnifiedConfig) (p : ProdState)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [MultiTakeoverProgress.readySlot 1 .deliver] })
    (hStaleIdx : p.taskIndex = ⟨[⟨1, 2, true, 1, 2, p.controlFiles.claimExpiresAt 1, 2⟩], false, 1⟩) :
    ¬ ProdWellFormed cfg p ∧
    (readView p).taskList ≠
      (abstractReadViews (project p) p.controlFiles.claimExpiresAt
        p.taskIndex.rebuilding p.env.now
        p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
        p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning
        p.boardFiles.deferredResidualIDs).taskList := by
  have hDiff : (readView p).taskList ≠
      (abstractReadViews (project p) p.controlFiles.claimExpiresAt
        p.taskIndex.rebuilding p.env.now
        p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
        p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning
        p.boardFiles.deferredResidualIDs).taskList := by
    simp [readView, abstractReadViews, project, hStaleIdx, hMt,
      renderVisibleList, authoritativeTaskRows, authoritativeRowOfSlot,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  refine ⟨fun hWF => hDiff (congrArg ReadViews.taskList (readView_agrees_with_project hWF)), hDiff⟩

/-- Negative control 5 (`GET .../residuals` default hiding of `review-deferred`
without masking the residual completion gate). -/
theorem neg_default_residual_list_hides_deferred_without_masking_gate (p : ProdState)
    (hDef : p.boardFiles.deferredResidualIDs = ["item-def-1"])
    (hIdx : p.boardFiles.residual.ledger.taskIndex = ["item-open-1", "item-def-1"]) :
    "item-def-1" ∉ (readView p).residuals.defaultItems ∧
    "item-def-1" ∈ (readView p).residuals.withDeferredItems ∧
    "item-def-1" ∈ (readView p).residuals.categoryDeferredItems ∧
    (readView p).outcomes = unifiedOutcomes (project p) := by
  refine ⟨by simp [readView, renderResidualList, hDef, hIdx],
    by simp [readView, renderResidualList, hDef, hIdx],
    by simp [readView, renderResidualList, hDef, hIdx],
    rfl⟩

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``prodWriteEntry_count,
    ``prodWriteEntry_complete,
    ``prodReadEntry_count,
    ``prodReadEntry_complete,
    ``project_applyUnifiedToProd,
    ``lift_unified_terminal_path,
    ``readOnlyQuery_preserves_state,
    ``concreteOutcomes_eq_unifiedOutcomes,
    ``readView_agrees_with_project,
    ``prod_step_refines_unified,
    ``evalProdWrite_rejected_preserves_readView,
    ``evalProdWrite_routeDispatch_accepted_refines,
    ``evalProdWrite_issueAdmit_accepted_refines,
    ``clock_advance_flips_visibleClaim_lapsed,
    ``unifiedStep_lifts_to_prodStep,
    ``prod_refines_unified_terminal_path,
    ``neg_wrong_route_refused_by_entryAllows,
    ``neg_stale_get_claim_gen_refused_then_fresh_accepted,
    ``neg_stale_get_target_gen_refused,
    ``neg_unflagged_stale_taskindex_violates_refinement,
    ``neg_default_residual_list_hides_deferred_without_masking_gate ]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

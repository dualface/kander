import KanderFormal.Proofs.UnifiedWorkflowOrderRelease
import KanderFormal.Proofs.UnifiedWorkflowProgressRequests
import KanderFormal.Proofs.UnifiedWorkflowProgressOrders
import KanderFormal.Proofs.UnifiedWorkflowProgressReview

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## Substantive external progress preconditions (ZERO `True` placeholder fields!) -/

/-- Substantive mathematical preconditions required by `unified_workflow_progress`
and `prod_refines_unified_terminal_path` (explicitly pairing each subsystem's
finite counter headroom and external authorization/oracle/evidence inputs with
the 6 external TCB classes documented in `docs/formal-verification-unified-refinement.md`).
Every single field is directly consumed by the progress proof. -/
structure UnifiedProgressPreconditions (cfg : UnifiedConfig) (u : UnifiedState)
    (gs : List WorkflowProgress.Goal) (grant : Option IssueProviderModel.UserGrant)
    (goal : IssueProviderModel.Outcome) where
  -- StartOrder & WorkerRequest liveness & finite headroom:
  stops : StopInputs cfg u
  otherTCB : RequestBudget cfg u.control
  wrTCB : u.workerReq.req.st ≠ 0 → WorkerRequestProgress.ExternalTCB cfg.wrRqP u.workerReq.req.rev
  -- Generalized MultiTakeover finite counter headroom (`HasSuffixRoom`) plus
  -- minimal cumulative-Git non-withdrawn-landing precondition (`NoCancelLanded`,
  -- TCB class 5/6: no `.cancel` member commit already landed in Git ancestry):
  multiTCB : MultiTakeoverProgress.ProgressBudget u.multiTakeover
  -- Atomic residual ledger finite headroom & execution-authority oracle:
  writes : WritesReady u.control
  dispatch : DispatchClear u.preDispatch
  doneRecorded : ResidualProgress.DoneRecorded u.residual
  withdrawal : ∀ xs, u.residual.core = .singleBatch (.intake xs) → ∀ sl ∈ u.residual.slots, sl.goal = .cancel →
    ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
      auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true
  resSeqRoom : u.residual.ledger.seq + (u.residual.slots.map fun sl => sl.reviewDisps.length).sum <
    ResidualLedgerModel.uint64Limit
  resNextRoom : ∀ sl ∈ u.residual.slots,
    (ResidualLedgerModel.cardOrInit u.residual.ledger sl.taskID).next + sl.reviewDisps.length <
    ResidualLedgerModel.uint64Limit
  -- Issue-provider group admission evidence, headroom & external user grant/inputs:
  sibLen : u.siblingEvidences.length = gs.length
  ancBound : u.anchorEvidence.boundToIssue = true
  ancSelf : u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID
  ancRep : IssueAssessment.accepts "report"
    [u.anchorEvidence.isLarge, u.anchorEvidence.reportFound, u.anchorEvidence.reportNonblank] = true
  sibAdm : IssueProviderJoint.allMembersAdmitted u.anchorEvidence.taskID [u.anchorEvidence.taskID]
    (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences) = true
  issRoom : IssueProviderInvariant.HasRoom 5 cfg.issueParams
    (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
      (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)))
  issInputs : ¬ IssueProviderProgress.MissingInput cfg.issueParams cfg.issueAuthor cfg.issueBody goal grant
    (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
      (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)))

/-- All pending phases converge through the same ordered join. The sealed
roster is confirmed first. Recording and atomic residual completion then
authorize the multi-takeover finish suffix and issue admission. -/
theorem unified_rework_residual_to_issue_outcome
    {cfg : UnifiedConfig}
    {gs : List WorkflowProgress.Goal}
    {u : UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (hNoIss : u.issueSys = none)
    (phase : PhaseInputs u.residual.core)
    (idle : NoBindings u.control u.startOrder)
    (hMultiPref : UnifiedProgressPrefix cfg u gs)
    (pre : UnifiedProgressPreconditions cfg u gs grant goal) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.reviewGateCleared = true ∧
      v.issueSys = some sysEnd ∧
      v.startOrder = u.startOrder ∧
      v.workerReq = u.workerReq ∧
      v.control = u.control ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      sysEnd.workSet = some (IssueProviderJoint.workSetOf
        ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩) ∧
      (∀ g ce, u.multiTakeover.committedExecs g = some ce → v.multiTakeover.committedExecs g = some ce) ∧
      v.multiTakeover.remote.advances = v.multiTakeover.remote.ref ∧
      (v.multiTakeover.remote.reviewed = true ↔ 0 < v.multiTakeover.remote.ref) := by
  have goals := hMultiPref.goals
  have hg := hInv.residualCons.goalsMatch.symm.trans (hInv.goalsSyncResidual.trans goals)
  have live : 0 < u.residual.core.goals.count .deliver := by rw [hg]; simp
  have room : LedgerRoom u.residual := ⟨pre.resSeqRoom, pre.resNextRoom, pre.doneRecorded⟩
  have bridge : AtDelivery cfg u := by
    cases hc : u.residual.core with
    | jointReview j =>
      rw [hc] at live phase
      exact review_progress pre.writes pre.dispatch hNoIss room hInv hc live phase
    | singleBatch b =>
      rw [hc] at live
      exact single_progress pre.writes pre.dispatch hNoIss room hInv pre.withdrawal hc live
  obtain ⟨r, pA, roomA, inA, legal⟩ := bridge
  let u1 := { u with reviewGateCleared := true, residual := r }
  obtain ⟨initial, empty, hist⟩ := hMultiPref.history
  have updated : UnifiedProgressPrefix cfg u1 gs := ⟨⟨initial, empty, hist.append pA⟩, goals, orders_aligned_follow pA hMultiPref.aligned⟩
  obtain ⟨rEnd, mtEnd, pB, hOut3⟩ := complete_delivery (u := u1) pre.writes rfl hNoIss
    (unified_safety_invariants pA hInv).1 inA legal updated idle pre.multiTCB roomA
  let u3 := { u1 with residual := rEnd, multiTakeover := mtEnd }
  -- Phase D: admit via admitFromUnified and drive IssueProviderProgress to durable committed state
  let delivered := IssueProviderJoint.deliveredSiblings gs u.siblingEvidences
  let ev : IssueProviderJoint.GroupWorkEvidence := ⟨u.anchorEvidence, delivered⟩
  let sys0 := IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev))
  have hReady : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hWorkOk : IssueAssessment.accepts "workAdmission"
      [u.anchorEvidence.boundToIssue, decide (u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID), true] = true := by
    simp only [pre.ancBound, pre.ancSelf, decide_true]; decide
  have hAdmU : admitFromUnified gs u3 ev = some sys0 := by
    unfold admitFromUnified
    rw [hOut3]
    have hEqAnc : u3.anchorEvidence = u.anchorEvidence := rfl
    have hEqSib : u3.siblingEvidences = u.siblingEvidences := rfl
    dsimp only
    rw [hReady]
    simp only [hEqAnc, hEqSib, pre.sibLen, hWorkOk, pre.ancRep, pre.sibAdm, ev, delivered, sys0, and_self, ↓reduceIte]
  let u4 : UnifiedState := { u3 with issueSys := some sys0 }
  have hStepAdm : UnifiedStep cfg u3 u4 := .admitIssueResult gs ev sys0 hNoIss hAdmU pre.writes
  obtain ⟨sysEnd, pIss, hSat, hReadBack⟩ :=
    IssueProviderProgress.authorized_progress_from_clean
      (p := cfg.issueParams) (author := cfg.issueAuthor) (body := cfg.issueBody)
      (grant := grant) (s := sys0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he)
      pre.issRoom goal pre.issInputs
  obtain ⟨_, _, _, hWsEnd⟩ := IssueProviderModel.clientPath_preserves_versions pIss
  let v : UnifiedState := { u4 with issueSys := some sysEnd }
  have pD : WorkflowProgress.Path (UnifiedStep cfg) u4 v := lift_issueClient_path pre.writes rfl pIss
  have full : WorkflowProgress.Path (UnifiedStep cfg) u v :=
    pA.append (pB.append (.cons hStepAdm pD))
  exact ⟨v, sysEnd, full, hOut3, rfl, rfl, rfl, rfl, rfl, hSat, hReadBack, hWsEnd,
    (unified_safety_invariants full hInv).2.2.2.2.2⟩

/-- The issue branch needs only facts about the current provider state. It
does not replay initial admission, require fresh evidence, or assume a clean
provider. Before-send cuts and missing sourced inputs are classified explicitly. -/
structure AdmittedInputs (cfg : UnifiedConfig) (s : IssueProviderModel.Sys)
    (goal : IssueProviderModel.Outcome) (grant : Option IssueProviderModel.UserGrant) : Prop where
  room : IssueProviderInvariant.HasRoom 7 cfg.issueParams s
  post : ¬(s.record.st = 1 ∧ s.postPending = some .beforePost)
  close : ¬(s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧
    IssueProviderModel.hasUncertainCloseOn s.stateVer s.decisions)
  inputs : ¬IssueProviderProgress.MissingInput cfg.issueParams cfg.issueAuthor cfg.issueBody goal grant s

theorem outcomes_match {cfg : UnifiedConfig} {u : UnifiedState}
    {gs : List WorkflowProgress.Goal} (h : unifiedOutcomes u = some gs)
    (inv : UnifiedInv cfg u) :
    u.reviewGateCleared = true ∧ MultiTakeoverModel.multiOutcomes u.multiTakeover = some gs ∧
    gs = MultiTakeoverModel.goals u.multiTakeover := by
  unfold unifiedOutcomes at h
  split at h <;> try contradiction
  rename_i clear
  split at h <;> try contradiction
  rename_i _ _ ho _
  split at h <;> try contradiction
  rename_i cond
  cases h
  simp only [Bool.and_eq_true, beq_iff_eq] at cond
  exact ⟨clear, ho, cond.1.symm.trans inv.goalsSyncResidual⟩

/-- Every legal phase has a constructive continuation. Live client work
drains after the group is terminal, under the shell claim guard. -/
private theorem workflow_progress_clear
    {cfg : UnifiedConfig}
    {gs : List WorkflowProgress.Goal}
    {u : UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (linked : FiniteOrders u.control)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint u.workerReq)
    (hMultiPref : UnifiedProgressPrefix cfg u gs)
    (ready : WritesReady u.control)
    (idle : NoBindings u.control u.startOrder)
    (wrTCB : u.workerReq.req.st ≠ 0 → WorkerRequestProgress.ExternalTCB cfg.wrRqP u.workerReq.req.rev)
    (otherTCB : RequestBudget cfg u.control)
    (pending : u.issueSys = none → PhaseInputs u.residual.core ∧
      Nonempty (UnifiedProgressPreconditions cfg u gs grant goal))
    (admitted : ∀ sys, u.issueSys = some sys → AdmittedInputs cfg sys goal grant) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      OrderDrained u.startOrder v.startOrder ∧
      AllOrdersDrained u v ∧
      RequestDrained u.workerReq v.workerReq ∧ AllRequestsDrained u v ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.reviewGateCleared = true ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      (u.issueSys = none → sysEnd.workSet = some (IssueProviderJoint.workSetOf
        ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)) := by
  obtain ⟨soEnd, pSo, hSo⟩ := drain_unbound (cfg := cfg) hInv.startOrderInv
    (by simpa [taskOrder] using idle u.control.orderTask)
  obtain ⟨wrEnd, pWr, hWr⟩ : ∃ t, WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      u.workerReq t ∧ RequestDrained u.workerReq t := by
    by_cases empty : u.workerReq.req.st = 0
    · exact ⟨_, .nil _, by simp [RequestDrained, empty]⟩
    · simpa only [RequestDrained, ite_eq_right empty] using
        WorkerRequestProgress.every_reachable_request_converges (wrTCB empty) hWrPref empty
  have main : ∃ v sys, WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧ v.issueSys = some sys ∧
      v.startOrder = u.startOrder ∧ v.workerReq = u.workerReq ∧ v.control = u.control ∧
      IssueProviderModel.satisfies goal sys ∧ IssueProviderModel.durableReadBack cfg.issueParams sys =
        some ⟨sys.rev, sys.workSet, sys.priorRecords, sys.record, sys.decisions⟩ ∧
      (u.issueSys = none → sys.workSet = some (IssueProviderJoint.workSetOf
        ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)) := by
    cases h : u.issueSys with
    | none =>
      obtain ⟨stage, ⟨pre⟩⟩ := pending h
      obtain ⟨v, sys, p, out, _, hs, ho, hw, hc, sat, rb, ws, -⟩ :=
        unified_rework_residual_to_issue_outcome hInv h stage idle hMultiPref pre
      exact ⟨v, sys, p, out, hs, ho, hw, hc, sat, rb, fun _ => ws⟩
    | some sys =>
      obtain ⟨⟨_, out⟩, inv⟩ := hInv.issueValid sys h
      have facts := admitted sys h
      have eq := (outcomes_match out hInv).2.2.trans (hMultiPref.goals)
      rw [eq] at out
      rcases IssueProviderProgress.invariant_classified_progress (author := cfg.issueAuthor)
          inv facts.room goal grant with post | close | missing | ⟨t, path, _, _, sat, rb, -⟩
      · exact False.elim (facts.post post)
      · exact False.elim (facts.close close)
      · exact False.elim (facts.inputs missing)
      · exact ⟨_, t, lift_issueClient_path ready h path, out, rfl, rfl, rfl, rfl, sat, rb, fun absent => by cases absent⟩
  obtain ⟨v0, sysEnd, pMain, hOut, hIssSome, hSoEq, hWrEq, hCtrl, hSat, hRB, ws⟩ := main
  obtain ⟨hClrV, hDone, -⟩ := outcomes_match hOut (unified_safety_invariants pMain hInv).1
  have writes : WritesReady v0.control := hCtrl.symm ▸ ready
  let v1 : UnifiedState := { v0 with startOrder := soEnd }
  have p1 : WorkflowProgress.Path (UnifiedStep cfg) v0 v1 :=
    lift_startOrder_path writes ⟨_, hDone⟩ (hSoEq.symm ▸ pSo)
  let v : UnifiedState := { v1 with workerReq := wrEnd }
  have p2 : WorkflowProgress.Path (UnifiedStep cfg) v1 v :=
    lift_workerReq_path (u := v1) writes ⟨_, hDone⟩ (by
      change v0.workerReq.req.st = 0 → wrEnd = v0.workerReq
      rw [hWrEq]
      intro empty; simpa [RequestDrained, empty] using hWr) (hWrEq.symm ▸ pWr)
  obtain ⟨c, p3, keyEq, rowsEq, focus, live, drained⟩ := drain_linked_orders (cfg := cfg) v
    (show FiniteOrders v0.control from hCtrl.symm ▸ linked) writes ⟨_, hDone⟩
    (unified_safety_invariants pMain hInv).1.linkedInv
    (by
      change ∀ id, id ≠ v0.control.orderTask → ¬ OpenBinding (v0.control.otherOrders id)
      rw [hCtrl]; intro id other; simpa [taskOrder, other] using idle id)
  have eq : v.control = u.control := hCtrl
  have allSettled : AllOrdersDrained u {v with control := c} := by
    rw [eq] at focus drained
    refine ⟨focus, ?_⟩
    intro id
    by_cases primary : id = u.control.orderTask
    · simpa only [orderAt, taskOrder, focus, primary, ↓reduceIte] using hSo
    simpa only [orderAt, taskOrder, focus, ite_eq_right primary] using drained id primary
  have rqKeys : c.requestTask = u.control.requestTask := keyEq.trans (congrArg (·.requestTask) eq)
  have rqRows : c.otherRequests = u.control.otherRequests := rowsEq.trans (congrArg (·.otherRequests) eq)
  have budget : RequestBudget cfg c := by unfold RequestBudget; rw [rqKeys, rqRows]; exact otherTCB
  have inv3 := (unified_safety_invariants (pMain.append (p1.append (p2.append p3))) hInv).1
  obtain ⟨d,p4,orderKey,ordersEq,rqFocus,_,rest⟩ :=
    drain_other_requests (cfg := cfg) {v with control := c} inv3.finiteRequests live
      ⟨_,hDone⟩ inv3.requestsValid budget
  have doneOrders : AllOrdersDrained u {v with control := d} := by
    change d.orderTask = _ ∧ ∀ id, OrderDrained _ (taskOrder d soEnd id)
    change d.orderTask = c.orderTask at orderKey
    change d.otherOrders = c.otherOrders at ordersEq
    unfold taskOrder
    rw [orderKey, ordersEq]
    exact allSettled
  have doneRequests : AllRequestsDrained u {v with control := d} := by
    change d.requestTask = c.requestTask at rqFocus
    refine ⟨rqFocus.trans rqKeys, ?_⟩
    intro id
    change RequestDrained _ (requestAt d wrEnd id)
    by_cases primary : id = u.control.requestTask
    · simpa only [requestAt, rqFocus, rqKeys, primary, ↓reduceIte] using hWr
    have settled := rest id (by change id ≠ c.requestTask; rw [rqKeys]; exact primary)
    change RequestDrained (c.otherRequests id) (d.otherRequests id) at settled
    simpa only [requestAt, rqFocus, rqKeys, ite_eq_right primary, rqRows] using settled
  exact ⟨_, sysEnd, pMain.append (p1.append (p2.append (p3.append p4))),
    hSo, doneOrders, hWr, doneRequests, hOut, hClrV, hIssSome, hSat, hRB, ws⟩

theorem release_prefix {cfg : UnifiedConfig} {u : UnifiedState} {id gs grant goal}
    (inv : UnifiedInv cfg u) (pref : UnifiedProgressPrefix cfg u gs)
    (clear : u.issueSys = none) (pre : UnifiedProgressPreconditions cfg u gs grant goal)
    (active : OpenBinding (orderAt u id)) :
    ∃ x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.multiTakeover u.control u.startOrder id,
      UnifiedStep cfg u (applyTxn u id x) ∧ x.kind = .release ∧ x.next.ord.st = 4 ∧
      x.after = stoppedMember x.before ∧ x.next.execRecord = .ended ∧ x.record.released.isSome = true ∧
      UnifiedProgressPrefix cfg (applyTxn u id x) gs ∧
      Nonempty (UnifiedProgressPreconditions cfg (applyTxn u id x) gs grant goal) := by
  obtain ⟨x,kind,verified,closed,working,after,ended,stored⟩ :=
    release_bound inv pref.aligned pre.stops active
  have step : UnifiedStep cfg u (applyTxn u id x) := .orderTxn id x clear pre.writes verified
  obtain ⟨a,empty,p⟩ := pref.history
  exact ⟨x,step,kind,closed,after,ended,stored,
    ⟨⟨a,empty,p.append (.cons step (.nil _))⟩,
      (MultiTakeoverProgress.multi_takeover_step_preserves_intent x.service).1.symm.trans pref.goals,
      orders_aligned_step step pref.aligned⟩,
    ⟨{pre with stops := stops_after_release x closed pre.stops
               multiTCB := release_budget x working after pre.multiTCB}⟩⟩

private theorem no_issue_if_open {cfg : UnifiedConfig} {u : UnifiedState} {id : Nat}
    (inv : UnifiedInv cfg u) (aligned : Aligned u)
    (active : OpenBinding (orderAt u id)) : u.issueSys = none := by
  cases h : u.issueSys with
  | none => rfl
  | some sys =>
    obtain ⟨_,out⟩ := (inv.issueValid sys h).1
    obtain ⟨m,mem,_,own⟩ := (aligned id active).1
    obtain ⟨y,hy⟩ := mapM_some_mem (outcomes_match out inv).2.1 mem
    cases g : m.goal <;> cases r : m.receiptGen <;>
      simp [MultiTakeoverModel.slotOutcome,g,r,own.working] at hy
    split at hy <;> cases hy

/-- Settle each live binding in the service before any group advance.
Absent journals stay absent throughout. -/
theorem unified_workflow_progress
    {cfg : UnifiedConfig}
    {gs : List WorkflowProgress.Goal}
    {u : UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (linked : FiniteOrders u.control)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint u.workerReq)
    (hMultiPref : UnifiedProgressPrefix cfg u gs)
    (ready : WritesReady u.control)
    (wrTCB : u.workerReq.req.st ≠ 0 → WorkerRequestProgress.ExternalTCB cfg.wrRqP u.workerReq.req.rev)
    (otherTCB : RequestBudget cfg u.control)
    (pending : u.issueSys = none → PhaseInputs u.residual.core ∧
      Nonempty (UnifiedProgressPreconditions cfg u gs grant goal))
    (admitted : ∀ sys, u.issueSys = some sys → AdmittedInputs cfg sys goal grant) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      OrderDrained u.startOrder v.startOrder ∧
      AllOrdersDrained u v ∧
      RequestDrained u.workerReq v.workerReq ∧ AllRequestsDrained u v ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.reviewGateCleared = true ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      (u.issueSys = none → sysEnd.workSet = some (IssueProviderJoint.workSetOf
        ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)) := by
  have cover : ∃ keys : List Nat, ∀ id, OpenBinding (orderAt u id) → id ∈ keys := by
    obtain ⟨keys,h⟩ := linked
    refine ⟨u.control.orderTask :: keys, ?_⟩
    intro id active
    by_cases e : id = u.control.orderTask
    · exact List.mem_cons.mpr (.inl e)
    have st : (u.control.otherOrders id).ord.st = 2 := by
      simpa [orderAt,taskOrder,e] using active.1
    exact List.mem_cons.mpr (.inr (h id (by omega)))
  obtain ⟨keys,cover⟩ := cover
  induction keys generalizing u with
  | nil =>
    exact workflow_progress_clear hInv linked hWrPref hMultiPref ready
      (fun id active => (List.not_mem_nil (cover id active)).elim) wrTCB otherTCB pending admitted
  | cons id keys ih =>
    by_cases active : OpenBinding (orderAt u id)
    · have clear := no_issue_if_open hInv hMultiPref.aligned active
      obtain ⟨phase,⟨pre⟩⟩ := pending clear
      obtain ⟨x,step,_,closed,_,_,_,pref,⟨pre'⟩⟩ := release_prefix hInv hMultiPref clear pre active
      let w := applyTxn u id x
      have read : ∀ j, orderAt w j = if j = id then x.next else orderAt u j :=
        fun j => read_written_order u.control u.startOrder id j x.next
      have rest : ∀ j, OpenBinding (orderAt w j) → j ∈ keys := by
        intro j hj
        rw [read] at hj
        split at hj
        · have := hj.1; omega
        rename_i other
        exact (List.mem_cons.mp (cover j hj)).resolve_left other
      obtain ⟨v,sys,path,_,orders,req,tail⟩ := ih (u := w)
        (unified_step_preserves_inv step hInv).1 (linked.write id x.next)
        hWrPref pref ready wrTCB otherTCB (fun _ => ⟨phase,⟨pre'⟩⟩) admitted rest
      have all : AllOrdersDrained u v := by
        refine ⟨orders.1, ?_⟩
        intro j
        have d := orders.2 j
        rw [read] at d
        split at d
        · subst j; simpa [OrderDrained,closed,active.1] using d
        exact d
      have first : OrderDrained u.startOrder v.startOrder := by
        simpa [orderAt,taskOrder,all.1] using all.2 u.control.orderTask
      exact ⟨v,sys,.cons step path,first,all,req,tail⟩
    exact ih hInv linked hWrPref hMultiPref ready wrTCB otherTCB pending admitted
      (fun j hj => (List.mem_cons.mp (cover j hj)).resolve_left (by intro e; subst j; contradiction))

/-- Rework specialization used by the production refinement bridge. -/
theorem unified_workflow_progress_rework
    {cfg : UnifiedConfig}
    {gs : List WorkflowProgress.Goal}
    {u : UnifiedState} {sMid : JointReviewProgress.JointState}
    {ops : List JointReviewReworkOps.ReworkOp}
    {mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry} {basis : String}
    {pages : List JointReviewProgress.DeliveryUploadPage}
    {o : ReviewedDelivery.Observation} {header : JointReviewProgress.UploadHeader}
    {actor : JointReviewProgress.UploadActor}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (hNoIss : u.issueSys = none)
    (linked : FiniteOrders u.control)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint u.workerReq)
    (hCore : u.residual.core = .jointReview sMid)
    (_hPre : ∀ b, sMid ≠ .delivery b)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (hMultiPref : UnifiedProgressPrefix cfg u gs)
    (pre : UnifiedProgressPreconditions cfg u gs grant goal) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      OrderDrained u.startOrder v.startOrder ∧
      AllOrdersDrained u v ∧
      RequestDrained u.workerReq v.workerReq ∧ AllRequestsDrained u v ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.reviewGateCleared = true ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      (u.issueSys = none → sysEnd.workSet = some (IssueProviderJoint.workSetOf
        ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)) := by
  apply unified_workflow_progress (grant := grant) hInv linked hWrPref hMultiPref
    pre.writes pre.wrTCB pre.otherTCB
  · intro _
    rw [hCore]
    exact ⟨ReviewInputs.rework ops mkEntry basis pages o header actor hAdm, ⟨pre⟩⟩
  · intro sys h; rw [hNoIss] at h; cases h

end KanderFormal.Proofs.UnifiedWorkflow

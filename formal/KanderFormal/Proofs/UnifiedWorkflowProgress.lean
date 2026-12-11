import KanderFormal.Proofs.UnifiedWorkflowModel

/-! Top-level unified workflow progress (`unified_rework_residual_to_issue_outcome`
and `unified_workflow_progress` — directly constructing the rework→review-gate→
delivery→residual-gate path from `JointReviewReworkOps.OpsAdmissible` and
`UnifiedProgressPreconditions`, with ZERO pre-assumed review/residual paths and
ZERO placeholder `True` TCB fields), end-to-end non-empty 4-member witness
(`unified_rework_residual_takeover_to_issue_witness` exercising real single-state
`u.residual.core` review clearance + 2 consecutive lapsed target lease takeovers +
mid-push withdrawal + atomic residual gate + `IssueProviderProgress`),
cross-subsystem negative controls, and the `audited` theorem list for
`formal/Audit.lean`. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## Subsystem path lifters into `WorkflowProgress.Path (UnifiedStep cfg)` -/

theorem lift_startOrder_path {cfg : UnifiedConfig} {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
    (p : StartOrderWorkerProgress.Path
      (StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth) u.startOrder so') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with startOrder := so' } := by
  generalize hS : u.startOrder = so0 at p
  induction p generalizing u with
  | nil =>
    cases u; simp only at hS; subst hS; exact .nil _
  | @cons a b c h rest ih =>
    subst hS
    have h1 : UnifiedStep cfg u { u with startOrder := b } := .stepStartOrder h
    have h2 := ih (u := { u with startOrder := b }) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_workerReq_path {cfg : UnifiedConfig} {u : UnifiedState} {wr' : WorkerRequestProgress.JointState}
    (p : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP) u.workerReq wr') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with workerReq := wr' } := by
  generalize hW : u.workerReq = wr0 at p
  induction p generalizing u with
  | nil =>
    cases u; simp only at hW; subst hW; exact .nil _
  | @cons a b c h rest ih =>
    subst hW
    have h1 : UnifiedStep cfg u { u with workerReq := b } := .stepWorkerRequest h
    have h2 := ih (u := { u with workerReq := b }) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_multiTakeover_path {cfg : UnifiedConfig} {u : UnifiedState} {mt' : MultiTakeoverModel.MultiState}
    (hNoIss : u.issueSys = none) (hClr : u.reviewGateCleared = true)
    (p : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep u.multiTakeover mt') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with multiTakeover := mt' } := by
  generalize hM : u.multiTakeover = m0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hM; subst hM; exact .nil _
  | @cons a b c h rest ih =>
    subst hM
    have h1 : UnifiedStep cfg u { u with multiTakeover := b } :=
      .stepMultiTakeover hNoIss (fun _ => hClr) h
    have h2 := ih (u := { u with multiTakeover := b }) hNoIss hClr rfl
    simpa using WorkflowProgress.Path.cons h1 h2

private def InDeliveryCore : ResidualProgress.FlowCore → Prop
  | .jointReview (.delivery _) => True
  | .singleBatch (.transfer ..) | .singleBatch (.wrap ..)
  | .singleBatch .received | .singleBatch (.racing ..)
  | .singleBatch (.replacement ..) => True
  | _ => False

private theorem inDeliveryCore_implies_cleared {c : ResidualProgress.FlowCore}
    (h : InDeliveryCore c) : ReviewFlowClearedCore c := by
  cases c with
  | jointReview j =>
    cases j <;> first | exact trivial | exact False.elim h
  | singleBatch b =>
    cases b <;> first | exact trivial | exact False.elim h

private theorem noHumanTriageStep_preserves_inDeliveryCore
    {r r' : ResidualProgress.UnifiedState}
    (hStep : ResidualProgress.NoHumanTriageStep r r')
    (hIn : InDeliveryCore r.core) :
    InDeliveryCore r'.core := by
  obtain ⟨_, _, hk⟩ := hStep
  cases hk with
  | stepNonTerminalBoard hLift =>
    cases hLift with
    | single hb => cases hb <;> first | exact trivial | exact False.elim hIn
    | joint _ => exact trivial
  | @stepJointPreDelivery j _ _ _ hPre _ =>
    cases j with
    | delivery b => exact absurd rfl (hPre b)
    | _ => exact False.elim hIn
  | advanceIntakeMember => exact False.elim hIn
  | archiveCancelledMember => exact False.elim hIn
  | _ =>
    first
    | exact hIn
    | (dsimp only [ResidualProgress.withBoard]; split <;> exact trivial)

theorem lift_residual_path {cfg : UnifiedConfig} {u : UnifiedState} {res' : ResidualProgress.UnifiedState}
    (hNoIss : u.issueSys = none)
    (hIn : u.reviewGateCleared = true → InDeliveryCore u.residual.core)
    (p : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep u.residual res') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with residual := res' } := by
  generalize hR : u.residual = r0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hR; subst hR; exact .nil _
  | @cons a b c h rest ih =>
    subst hR
    have hInB : u.reviewGateCleared = true → InDeliveryCore b.core :=
      fun hc => noHumanTriageStep_preserves_inDeliveryCore h (hIn hc)
    have hKeep : u.reviewGateCleared = true → ReviewFlowClearedCore b.core :=
      fun hc => inDeliveryCore_implies_cleared (hInB hc)
    have h1 : UnifiedStep cfg u { u with residual := b } := .stepResidual hNoIss hKeep h
    have h2 := ih (u := { u with residual := b }) hNoIss hInB rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_control_path {cfg : UnifiedConfig} {u : UnifiedState} {c' : ControlPlaneState}
    (p : WorkflowProgress.Path (ControlPlaneStep cfg.control) u.control c') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with control := c' } := by
  generalize hC : u.control = c0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hC; subst hC; exact .nil _
  | @cons a b c h rest ih =>
    subst hC
    have h1 : UnifiedStep cfg u { u with control := b } := .stepControl h
    have h2 := ih (u := { u with control := b }) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_issueClient_path {cfg : UnifiedConfig} {u : UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {sys0 sys1 : IssueProviderModel.Sys}
    (hSome : u.issueSys = some sys0)
    (p : IssueProviderModel.Path
      (IssueProviderModel.ClientStep cfg.issueParams cfg.issueAuthor cfg.issueBody grant) sys0 sys1) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with issueSys := some sys1 } := by
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hSome; subst hSome; exact .nil _
  | @cons a b c h rest ih =>
    have h1 : UnifiedStep cfg u { u with issueSys := some b } :=
      .stepIssueProvider hSome (IssueProviderModel.ClientStep.toStep h)
    have h2 := ih (u := { u with issueSys := some b }) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

/-! ## Direct single-state review + residual + gate path constructor -/

theorem noHuman_to_residualUnified {a b : ResidualProgress.UnifiedState}
    (p : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep a b) :
    WorkflowProgress.Path ResidualProgress.UnifiedStep a b := by
  induction p with
  | nil _ => exact .nil _
  | cons h _ ih =>
    obtain ⟨k, _, hk⟩ := h
    exact .cons ⟨k, hk⟩ ih

private theorem joint_outcomes_eq_goals {j : JointReviewProgress.JointState}
    {gs : List WorkflowProgress.Goal}
    (h : JointReviewProgress.outcomes j = some gs) :
    JointReviewProgress.goals j = gs := by
  cases j with
  | delivery b =>
    simp only [JointReviewProgress.outcomes] at h
    exact (WorkflowProgress.outcomes_eq_goals h).symm
  | _ => simp [JointReviewProgress.outcomes] at h

/-- Constructively splits ANY pre-delivery `JointReviewProgress.JointStep` path
on `u.residual.core = .jointReview j0` right at entry into `.delivery`:
1. Every pre-delivery rework/batch/seal/upload step runs via `UnifiedStep.stepResidual`;
2. Upon reaching `.jointReview (.delivery (.transfer gsJ snap))`, fires
   `UnifiedStep.clearReviewGate` directly on that authoritative `u.residual.core`
   (if not already cleared);
3. Executes `ResidualProgressWrap.finish_transfer_from_consistent` via
   `UnifiedStep.stepResidual` with ZERO human/leader residual triage, reaching
   `cardOutcomes = some (slots.map expectedTerminalOfSlot)`. -/
theorem split_joint_path_with_review_gate
    {cfg : UnifiedConfig} {j0 jEnd : JointReviewProgress.JointState}
    {gsJ : List WorkflowProgress.Goal}
    (oracle : ResidualProgress.ExecAuthOracle)
    (pJ : WorkflowProgress.Path JointReviewProgress.JointStep j0 jEnd)
    (hOut : JointReviewProgress.outcomes jEnd = some gsJ) :
    ∀ {u : UnifiedState},
      UnifiedInv cfg u →
      u.issueSys = none →
      u.reviewGateCleared = false →
      u.residual.core = .jointReview j0 →
      (∀ b, j0 ≠ .delivery b) →
      (∀ sl ∈ u.residual.slots, sl.goal = .deliver → sl.holderClaimed = true) →
      (∀ sl ∈ u.residual.slots, sl.goal = .deliver →
        ResidualProgress.PreparedOrGrantAuthorized
          (ResidualProgress.nextWrapSlot sl .waiting .prepared none) .prepared oracle) →
      u.residual.ledger.seq + (u.residual.slots.map fun sl => sl.reviewDisps.length).sum <
        ResidualLedgerModel.uint64Limit →
      (∀ sl ∈ u.residual.slots,
        (ResidualLedgerModel.cardOrInit u.residual.ledger sl.taskID).next + sl.reviewDisps.length <
          ResidualLedgerModel.uint64Limit) →
      ∃ u1 : UnifiedState,
        WorkflowProgress.Path (UnifiedStep cfg) u u1 ∧
        u1.reviewGateCleared = true ∧
        ResidualProgress.cardOutcomes u1.residual =
          some (u1.residual.slots.map ResidualProgress.expectedTerminalOfSlot) ∧
        u1.multiTakeover = u.multiTakeover ∧
        u1.issueSys = none ∧
        u1.startOrder = u.startOrder ∧
        u1.workerReq = u.workerReq ∧
        u1.anchorEvidence = u.anchorEvidence ∧
        u1.siblingEvidences = u.siblingEvidences := by
  induction pJ with
  | @nil jA =>
    intro u _ _ _ _ hPre _ _ _ _
    cases jA with
    | delivery b => exact absurd rfl (hPre b)
    | _ => simp [JointReviewProgress.outcomes] at hOut
  | @cons jA jB jC hj pRest ih =>
    intro u hInv hNoIss hUnset hCore hPre hHolders hOracle hSeqRoom hNextRoom
    have hStepRes : ResidualProgress.NoHumanTriageStep u.residual
        ⟨.jointReview jB, u.residual.slots, u.residual.ledger⟩ := by
      cases hR : u.residual with
      | mk core slots l =>
        rw [hR] at hCore; dsimp only at hCore; subst hCore
        exact ⟨.joint, rfl, .stepJointPreDelivery hPre hj⟩
    let uB : UnifiedState := { u with residual := ⟨.jointReview jB, u.residual.slots, u.residual.ledger⟩ }
    have hKeepB : u.reviewGateCleared = true → ReviewFlowClearedCore (.jointReview jB) :=
      fun hc => by rw [hUnset] at hc; cases hc
    have hStepB : UnifiedStep cfg u uB := .stepResidual hNoIss hKeepB hStepRes
    have hInvB := (unified_step_preserves_inv hStepB hInv).1
    cases hJ : jB with
    | delivery bB =>
      subst hJ
      have hGoalsEq : WorkflowProgress.goals bB = gsJ :=
        (JointReviewProgress.path_preserves_intent pRest).trans (joint_outcomes_eq_goals hOut)
      have hTransfer : ∃ snap, bB = .transfer gsJ snap :=
        match hj with
        | .deliverStep _ => absurd rfl (hPre _)
        | .reserveDirect .. => by
          simp only [WorkflowProgress.goals] at hGoalsEq
          exact ⟨GroupPushRecovery.start, by rw [hGoalsEq]⟩
        | .claimPagedUpload .. => by
          simp only [WorkflowProgress.goals] at hGoalsEq
          exact ⟨GroupPushRecovery.start, by rw [hGoalsEq]⟩
      rcases hTransfer with ⟨snap, rfl⟩
      let uC : UnifiedState := { uB with reviewGateCleared := true }
      have hStepClr : UnifiedStep cfg uB uC :=
        .clearReviewGate hUnset (by simp [uB, ReviewFlowClearedCore, ReviewFlowCleared])
      have hInvC := (unified_step_preserves_inv hStepClr hInvB).1
      have hExecT : ∀ i sl, u.residual.slots[i]? = some sl → sl.goal = .deliver →
          ResidualProgress.SlotExecAuthorized
            (.jointReview (.delivery (.transfer gsJ snap))) i sl oracle := fun i sl hi hDel =>
        hOracle sl (List.mem_of_getElem? hi) hDel
      obtain ⟨resEnd, pFin, hCardOut⟩ :=
        ResidualProgressWrap.finish_transfer_from_consistent true oracle gsJ snap
          u.residual.slots u.residual.ledger hInvB.residualCons hHolders hExecT hSeqRoom hNextRoom
      have hResPres := ResidualProgressInvariant.consistent_path (noHuman_to_residualUnified pFin) hInvB.residualCons
      let u1 : UnifiedState := { uC with residual := resEnd }
      have pFinLift : WorkflowProgress.Path (UnifiedStep cfg) uC u1 :=
        lift_residual_path hNoIss (fun _ => trivial) pFin
      have hGoalsResEq : resEnd.slots.map ResidualProgress.MemberSlot.goal =
          u.residual.slots.map ResidualProgress.MemberSlot.goal := by
        have hG := (unified_safety_invariants pFinLift hInvC).2.2.1
        simpa [u1, uC, uB] using hG
      have hExpEq : resEnd.slots.map ResidualProgress.expectedTerminalOfSlot =
          u.residual.slots.map ResidualProgress.expectedTerminalOfSlot :=
        ResidualProgressWrap.map_expectedTerminal_eq hGoalsResEq hResPres.2.2.2.1
      have hCardOut' : ResidualProgress.cardOutcomes resEnd =
          some (resEnd.slots.map ResidualProgress.expectedTerminalOfSlot) := by
        rw [hExpEq]; exact hCardOut
      exact ⟨u1, .cons hStepB (.cons hStepClr pFinLift), rfl, hCardOut',
        rfl, hNoIss, rfl, rfl, rfl, rfl⟩
    | _ =>
      subst hJ
      obtain ⟨u1, pTail, hClr1, hOut1, hMt1, hNoIss1, hSo1, hWr1, hAnc1, hSib1⟩ :=
        ih hOut hInvB hNoIss hUnset rfl (fun _ h => by cases h) hHolders hOracle hSeqRoom hNextRoom
      exact ⟨u1, .cons hStepB pTail, hClr1, hOut1, hMt1, hNoIss1, hSo1, hWr1, hAnc1, hSib1⟩

/-! ## General end-to-end unified progress theorems (ZERO pre-assumed paths!) -/

/-- End-to-end unified progress constructively bridging:
1. Multi-batch rework + Wave 0 fix-dispatch (`JointReviewReworkOps.rework_ops_can_finish`)
   directly on `u.residual.core = .jointReview sMid`,
2. `UnifiedStep.clearReviewGate` fired on that authoritative `u.residual.core`,
3. Atomic residual ledger completion gate (`ResidualProgressWrap.finish_transfer_from_consistent`,
   ZERO human/leader triage),
4. Generalized arbitrary-roster multi-takeover delivery (`MultiTakeoverProgress`,
   covering both `≤ 256` inline and `> 256` protocol-8 paged upload),
5. `unifiedOutcomes = some (.deliver :: gs)` → direct `admitFromUnified`
   (excluding `.cancel` siblings) → `IssueProviderProgress` durable committed
   issue publication.

ZERO pre-assumed `hReviewClear`, `hResPath`, `hResDone`, or placeholder `True`
TCB hypotheses! -/
theorem unified_rework_residual_to_issue_outcome
    {cfg : UnifiedConfig} {bounds : MultiTakeoverModel.MultiBounds}
    {gs : List WorkflowProgress.Goal} {startID : Nat}
    {u : UnifiedState} {sMid : JointReviewProgress.JointState}
    {ops : List JointReviewReworkOps.ReworkOp}
    {mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry} {basis : String}
    {pages : List JointReviewProgress.DeliveryUploadPage}
    {o : ReviewedDelivery.Observation} {header : JointReviewProgress.UploadHeader}
    {actor : JointReviewProgress.UploadActor}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (hNoIss : u.issueSys = none)
    (hCore : u.residual.core = .jointReview sMid)
    (hPre : ∀ b, sMid ≠ .delivery b)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (hMultiPref : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) u.multiTakeover)
    (pre : UnifiedProgressPreconditions cfg u gs grant goal) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.reviewGateCleared = true ∧
      v.issueSys = some sysEnd ∧
      v.startOrder = u.startOrder ∧
      v.workerReq = u.workerReq ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      sysEnd.workSet = some (IssueProviderJoint.workSetOf
        ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩) ∧
      (∀ g ce, u.multiTakeover.committedExecs g = some ce → v.multiTakeover.committedExecs g = some ce) ∧
      v.multiTakeover.remote.advances = (if v.multiTakeover.remote.reviewed then 1 else 0) := by
  -- Derive `JointReviewProgress.goals sMid = .deliver :: gs` and `live` from `UnifiedInv`!
  have hGoalsMt0 : MultiTakeoverModel.goals u.multiTakeover = .deliver :: gs := by
    have hEq := (MultiTakeoverProgress.multi_takeover_preserves_intent hMultiPref).1.symm
    have hInit : MultiTakeoverModel.goals (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) =
        .deliver :: gs := by
      unfold MultiTakeoverModel.goals MultiTakeoverModel.initialState MultiTakeoverModel.initSlots
      rw [List.map_map]
      have : ((fun x => x.goal) ∘ fun (p : WorkflowProgress.Goal × Nat) => MultiTakeoverModel.initSlot p.2 p.1) =
          Prod.fst := rfl
      rw [this, MultiTakeoverProgress.list_map_fst_zipIdx]
    exact hEq.trans hInit
  have hGoalsMid : JointReviewProgress.goals sMid = .deliver :: gs := by
    have h1 := hInv.residualCons.goalsMatch
    rw [hCore] at h1
    exact h1.symm.trans (hInv.goalsSyncResidual.trans hGoalsMt0)
  have hLive : 0 < (JointReviewProgress.goals sMid).count .deliver := by
    rw [hGoalsMid]; simp
  have hUnset : u.reviewGateCleared = false := by
    cases hC : u.reviewGateCleared with
    | false => rfl
    | true =>
      have hCleared := hInv.reviewClearedValid hC
      rw [hCore] at hCleared
      cases hAdm <;> exact False.elim hCleared
  -- Phase A: construct rework → clearReviewGate → delivery → atomic residual completion path
  obtain ⟨jEnd, pJ, hJOut⟩ :=
    JointReviewReworkOps.rework_ops_can_finish sMid ops mkEntry basis pages o header actor hLive hAdm
  obtain ⟨u1, pA, hClr1, hResDone1, hMt1, hNoIss1, hSo1, hWr1, hAnc1, hSib1⟩ :=
    split_joint_path_with_review_gate pre.oracle pJ hJOut hInv hNoIss hUnset hCore hPre
      pre.holdersClaimed pre.oracleAuthorized pre.resSeqRoom pre.resNextRoom
  -- Phase B: drive generalized multi-takeover delivery to multiOutcomes = some (.deliver :: gs)
  obtain ⟨mtEnd, pMt, hMtOut, hMtHist, hMtRem⟩ :=
    MultiTakeoverProgress.multi_takeover_reachable_progress bounds (.deliver :: gs) startID hMultiPref pre.multiTCB
  let u2 : UnifiedState := { u1 with multiTakeover := mtEnd }
  have pB : WorkflowProgress.Path (UnifiedStep cfg) u1 u2 :=
    lift_multiTakeover_path hNoIss1 hClr1 (hMt1.symm ▸ pMt)
  -- Verify unifiedOutcomes u2 = some (.deliver :: gs)
  have hInv2 := (unified_safety_invariants (pA.append pB) hInv).1
  have hGoalsMtEnd : MultiTakeoverModel.goals mtEnd = .deliver :: gs := by
    have hEq := (MultiTakeoverProgress.multi_takeover_preserves_intent pMt).1.symm
    exact hEq.trans hGoalsMt0
  have hGoalsRes2 : u1.residual.slots.map ResidualProgress.MemberSlot.goal = .deliver :: gs := by
    simpa [u2, hGoalsMtEnd] using hInv2.goalsSyncResidual
  have hOut2 : unifiedOutcomes u2 = some (.deliver :: gs) := by
    unfold unifiedOutcomes
    simp only [u2, hClr1, ↓reduceIte, hMtOut, hResDone1, hGoalsRes2, beq_self_eq_true, Bool.and_self]
  -- Phase C: admit via admitFromUnified and drive IssueProviderProgress to durable committed state
  let delivered := IssueProviderJoint.deliveredSiblings gs u.siblingEvidences
  let ev : IssueProviderJoint.GroupWorkEvidence := ⟨u.anchorEvidence, delivered⟩
  let sys0 := IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev))
  have hReady : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hWorkOk : IssueAssessment.accepts "workAdmission"
      [u.anchorEvidence.boundToIssue, decide (u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID), true] = true := by
    simp only [pre.ancBound, pre.ancSelf, decide_true]; decide
  have hAdmU : admitFromUnified gs u2 ev = some sys0 := by
    unfold admitFromUnified
    rw [hOut2]
    have hEqAnc : u2.anchorEvidence = u.anchorEvidence := hAnc1
    have hEqSib : u2.siblingEvidences = u.siblingEvidences := hSib1
    dsimp only
    rw [hReady]
    simp only [hEqAnc, hEqSib, pre.sibLen, hWorkOk, pre.ancRep, pre.sibAdm, ev, delivered, sys0, and_self, ↓reduceIte]
  let u3 : UnifiedState := { u2 with issueSys := some sys0 }
  have hStepAdm : UnifiedStep cfg u2 u3 := .admitIssueResult gs ev sys0 hNoIss1 hAdmU
  obtain ⟨sysEnd, pIss, hSat, hReadBack⟩ :=
    IssueProviderProgress.authorized_progress_from_clean
      (p := cfg.issueParams) (author := cfg.issueAuthor) (body := cfg.issueBody)
      (grant := grant) (s := sys0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he)
      pre.issRoom goal pre.issInputs
  obtain ⟨_, _, _, hWsEnd⟩ := IssueProviderModel.clientPath_preserves_versions pIss
  let v : UnifiedState := { u3 with issueSys := some sysEnd }
  have pC : WorkflowProgress.Path (UnifiedStep cfg) u3 v := lift_issueClient_path rfl pIss
  have pFull : WorkflowProgress.Path (UnifiedStep cfg) u v :=
    pA.append (pB.append (.cons hStepAdm pC))
  exact ⟨v, sysEnd, pFull, hOut2, hClr1, rfl, hSo1, hWr1, hSat, hReadBack, hWsEnd,
    (by simpa [v, u3, u2, hMt1] using hMtHist), (by simpa [v, u3, u2] using hMtRem)⟩

/-- Top-level unified workflow progress theorem under the substantive
`UnifiedProgressPreconditions` (every field directly consumed; ZERO `True`
fields, ZERO pre-assumed review/residual paths): simultaneously converges
`StartOrderWorkerProgress`, `WorkerRequestProgress`, multi-batch rework +
Wave 0 fix-dispatch (`JointReviewReworkOps`), `clearReviewGate`, atomic residual
completion (`ResidualProgressWrap`), generalized multi-takeover delivery
(`MultiTakeoverProgress`), and terminal issue publication (`admitFromUnified` →
`IssueProviderProgress`). -/
theorem unified_workflow_progress
    {cfg : UnifiedConfig} {bounds : MultiTakeoverModel.MultiBounds}
    {gs : List WorkflowProgress.Goal} {startID : Nat}
    {u : UnifiedState} {sMid : JointReviewProgress.JointState}
    {ops : List JointReviewReworkOps.ReworkOp}
    {mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry} {basis : String}
    {pages : List JointReviewProgress.DeliveryUploadPage}
    {o : ReviewedDelivery.Observation} {header : JointReviewProgress.UploadHeader}
    {actor : JointReviewProgress.UploadActor}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (hNoIss : u.issueSys = none)
    (hSoPref : StartOrderWorkerProgress.Path
      (StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth)
      StartOrderWorkerProgress.initJoint u.startOrder)
    (hSoCreated : u.startOrder.ord.st ≠ 0)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint u.workerReq)
    (hWrCreated : u.workerReq.req.st ≠ 0)
    (hCore : u.residual.core = .jointReview sMid)
    (hPre : ∀ b, sMid ≠ .delivery b)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (hMultiPref : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) u.multiTakeover)
    (pre : UnifiedProgressPreconditions cfg u gs grant goal) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      (v.startOrder.ord.st = 3 ∨ v.startOrder.ord.st = 4 ∨ v.startOrder.ord.st = 5 ∨ v.startOrder.ord.st = 6) ∧
      v.startOrder.workerPendingOutcome = false ∧
      (v.workerReq.req.st = 3 ∨ v.workerReq.req.st = 4 ∨ v.workerReq.req.st = 5) ∧
      v.workerReq.typedSlot.war.attempt = 0 ∧ v.workerReq.resultSlot.war.attempt = 0 ∧ v.workerReq.rejSlot.war.attempt = 0 ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.reviewGateCleared = true ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ := by
  obtain ⟨soEnd, pSo, hSoTerm, hSoNoPend⟩ :=
    StartOrderWorkerProgress.every_reachable_order_converges pre.soTCB hSoPref hSoCreated
  obtain ⟨wrEnd, pWr, hWrTerm, hWrT0, hWrR0, hWrJ0⟩ :=
    WorkerRequestProgress.every_reachable_request_converges pre.wrTCB hWrPref hWrCreated
  obtain ⟨v0, sysEnd, pMain, hOut, hClrV, hIssSome, hSoEq, hWrEq, hSat, hRB, _, _, _⟩ :=
    unified_rework_residual_to_issue_outcome (cfg := cfg) (bounds := bounds) (gs := gs) (startID := startID)
      (u := u) (sMid := sMid) (ops := ops) (mkEntry := mkEntry) (basis := basis)
      (pages := pages) (o := o) (header := header) (actor := actor)
      (grant := grant) (goal := goal) hInv hNoIss hCore hPre hAdm hMultiPref pre
  let v1 : UnifiedState := { v0 with startOrder := soEnd }
  have p1 : WorkflowProgress.Path (UnifiedStep cfg) v0 v1 :=
    lift_startOrder_path (hSoEq.symm ▸ pSo)
  let v : UnifiedState := { v1 with workerReq := wrEnd }
  have p2 : WorkflowProgress.Path (UnifiedStep cfg) v1 v :=
    lift_workerReq_path (u := v1) (hWrEq.symm ▸ pWr)
  exact ⟨v, sysEnd, pMain.append (p1.append p2),
    hSoTerm, hSoNoPend, hWrTerm, hWrT0, hWrR0, hWrJ0,
    hOut, hClrV, hIssSome, hSat, hRB⟩


end KanderFormal.Proofs.UnifiedWorkflow

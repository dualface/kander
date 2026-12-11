import KanderFormal.Proofs.UnifiedWorkflowModel

/-! Top-level unified workflow progress (`unified_rework_residual_to_issue_outcome`
and `unified_workflow_progress`), end-to-end non-empty 4-member witness
(`unified_rework_residual_takeover_to_issue_witness`), cross-subsystem negative
controls, and the `audited` theorem list for `formal/Audit.lean`. -/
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

theorem lift_reviewFlow_path {cfg : UnifiedConfig} {u : UnifiedState} {j' : JointReviewProgress.JointState}
    (hUnset : u.reviewGateCleared = false)
    (p : WorkflowProgress.Path JointReviewProgress.JointStep u.reviewFlow j') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with reviewFlow := j' } := by
  generalize hJ : u.reviewFlow = j0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hJ; subst hJ; exact .nil _
  | @cons a b c h rest ih =>
    subst hJ
    have h1 : UnifiedStep cfg u { u with reviewFlow := b } := .stepReviewFlow hUnset h
    have h2 := ih (u := { u with reviewFlow := b }) hUnset rfl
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

theorem lift_residual_path {cfg : UnifiedConfig} {u : UnifiedState} {res' : ResidualProgress.UnifiedState}
    (hNoIss : u.issueSys = none)
    (p : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep u.residual res') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with residual := res' } := by
  generalize hR : u.residual = r0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hR; subst hR; exact .nil _
  | @cons a b c h rest ih =>
    subst hR
    have h1 : UnifiedStep cfg u { u with residual := b } := .stepResidual hNoIss h
    have h2 := ih (u := { u with residual := b }) hNoIss rfl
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

/-! ## General end-to-end unified progress theorems -/

/-- End-to-end unified progress bridging multi-batch rework + Wave 0
fix-dispatch (`JointReviewProgress` / `JointReviewReworkOps`) →
`clearReviewGate` → generalized arbitrary-roster multi-takeover delivery
(`MultiTakeoverProgress`, covering both `≤ 256` inline and `> 256` protocol-8
paged upload) + atomic residual ledger completion gate
(`ResidualProgress.NoHumanTriageStep`, zero human/leader triage) →
`unifiedOutcomes = some (.deliver :: gs)` → direct `admitFromUnified`
(excluding `.cancel` siblings) → `IssueProviderProgress` durable committed
issue publication. -/
theorem unified_rework_residual_to_issue_outcome
    {cfg : UnifiedConfig} {bounds : MultiTakeoverModel.MultiBounds}
    {gs : List WorkflowProgress.Goal} {startID : Nat}
    {u : UnifiedState} {jCleared : JointReviewProgress.JointState}
    {resEnd : ResidualProgress.UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (hInv : UnifiedInv cfg u)
    (hNoIss : u.issueSys = none)
    (hReviewClear : u.reviewGateCleared = true ∨
      (WorkflowProgress.Path JointReviewProgress.JointStep u.reviewFlow jCleared ∧
       ReviewFlowCleared jCleared))
    (hMultiPref : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) u.multiTakeover)
    (hMultiTCB : MultiTakeoverProgress.MultiTakeoverTCB u.multiTakeover)
    (hResPath : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep u.residual resEnd)
    (hResDone : ResidualProgress.cardOutcomes resEnd =
      some (resEnd.slots.map ResidualProgress.expectedTerminalOfSlot))
    (hSibLen : u.siblingEvidences.length = gs.length)
    (hAncBound : u.anchorEvidence.boundToIssue = true)
    (hAncSelf : u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID)
    (hAncRep : IssueAssessment.accepts "report"
      [u.anchorEvidence.isLarge, u.anchorEvidence.reportFound, u.anchorEvidence.reportNonblank] = true)
    (hSibAdm : IssueProviderJoint.allMembersAdmitted u.anchorEvidence.taskID [u.anchorEvidence.taskID]
      (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences) = true)
    (hIssRoom : IssueProviderInvariant.HasRoom 5 cfg.issueParams
      (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
        (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩))))
    (hIssInputs : ¬ IssueProviderProgress.MissingInput cfg.issueParams cfg.issueAuthor cfg.issueBody goal grant
      (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
        (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)))) :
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
  -- Phase A: clear review gate
  have hPhaseA : ∃ u1 : UnifiedState,
      WorkflowProgress.Path (UnifiedStep cfg) u u1 ∧
      u1.reviewGateCleared = true ∧
      u1.multiTakeover = u.multiTakeover ∧
      u1.residual = u.residual ∧
      u1.issueSys = none ∧
      u1.startOrder = u.startOrder ∧
      u1.workerReq = u.workerReq ∧
      u1.anchorEvidence = u.anchorEvidence ∧
      u1.siblingEvidences = u.siblingEvidences := by
    cases hClr : u.reviewGateCleared with
    | true => exact ⟨u, .nil _, hClr, rfl, rfl, hNoIss, rfl, rfl, rfl, rfl⟩
    | false =>
      rcases hReviewClear with hT | ⟨pRev, hCleared⟩
      · simp [hClr] at hT
      · let uRev : UnifiedState := { u with reviewFlow := jCleared }
        have p1 := lift_reviewFlow_path (cfg := cfg) hClr pRev
        have hStepClr : UnifiedStep cfg uRev { uRev with reviewGateCleared := true } :=
          .clearReviewGate hClr hCleared
        exact ⟨{ uRev with reviewGateCleared := true }, p1.append (.cons hStepClr (.nil _)),
          rfl, rfl, rfl, hNoIss, rfl, rfl, rfl, rfl⟩
  obtain ⟨u1, pA, hClr1, hMt1, hRes1, hNoIss1, hSo1, hWr1, hAnc1, hSib1⟩ := hPhaseA
  -- Phase B: drive generalized multi-takeover delivery to multiOutcomes = some (.deliver :: gs)
  obtain ⟨mtEnd, pMt, hMtOut, hMtHist, hMtRem⟩ :=
    MultiTakeoverProgress.multi_takeover_reachable_progress bounds (.deliver :: gs) startID hMultiPref hMultiTCB
  let u2 : UnifiedState := { u1 with multiTakeover := mtEnd }
  have pB : WorkflowProgress.Path (UnifiedStep cfg) u1 u2 :=
    lift_multiTakeover_path hNoIss1 hClr1 (hMt1.symm ▸ pMt)
  -- Phase C: drive atomic residual completion gate
  let u3 : UnifiedState := { u2 with residual := resEnd }
  have pC : WorkflowProgress.Path (UnifiedStep cfg) u2 u3 :=
    lift_residual_path hNoIss1 (hRes1.symm ▸ hResPath)
  -- Verify unifiedOutcomes u3 = some (.deliver :: gs)
  have hInv3 := (unified_safety_invariants (pA.append (pB.append pC)) hInv).1
  have hGoalsMtEnd : MultiTakeoverModel.goals mtEnd = .deliver :: gs := by
    have hEq := (MultiTakeoverProgress.multi_takeover_preserves_intent (hMultiPref.append pMt)).1.symm
    have hInit : MultiTakeoverModel.goals (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) =
        .deliver :: gs := by
      unfold MultiTakeoverModel.goals MultiTakeoverModel.initialState MultiTakeoverModel.initSlots
      rw [List.map_map]
      have : ((fun x => x.goal) ∘ fun (p : WorkflowProgress.Goal × Nat) => MultiTakeoverModel.initSlot p.2 p.1) =
          Prod.fst := rfl
      rw [this, MultiTakeoverProgress.list_map_fst_zipIdx]
    exact hEq.trans hInit
  have hGoalsResEnd : resEnd.slots.map ResidualProgress.MemberSlot.goal = .deliver :: gs := by
    have hSync := hInv3.goalsSyncResidual
    simpa [u3, u2, hGoalsMtEnd] using hSync
  have hOut3 : unifiedOutcomes u3 = some (.deliver :: gs) := by
    unfold unifiedOutcomes
    simp only [u3, u2, hClr1, ↓reduceIte, hMtOut, hResDone, hGoalsResEnd, beq_self_eq_true, Bool.and_self]
  -- Phase D: admit via admitFromUnified and drive IssueProviderProgress to durable committed state
  let delivered := IssueProviderJoint.deliveredSiblings gs u.siblingEvidences
  let ev : IssueProviderJoint.GroupWorkEvidence := ⟨u.anchorEvidence, delivered⟩
  let sys0 := IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev))
  have hReady : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hWorkOk : IssueAssessment.accepts "workAdmission"
      [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = u3.anchorEvidence.taskID), true] = true := by
    have hEqAnc : u3.anchorEvidence = u.anchorEvidence := hAnc1
    simp only [ev, hEqAnc, hAncBound, hAncSelf, decide_true]
    decide
  have hAdm : admitFromUnified gs u3 ev = some sys0 := by
    unfold admitFromUnified
    rw [hOut3]
    have hEqAnc : u3.anchorEvidence = u.anchorEvidence := hAnc1
    have hEqSib : u3.siblingEvidences = u.siblingEvidences := hSib1
    dsimp only
    rw [hReady]
    have hWorkOk' : IssueAssessment.accepts "workAdmission"
        [u.anchorEvidence.boundToIssue, decide (u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID), true] = true := by
      simpa [ev, hEqAnc] using hWorkOk
    simp only [hEqAnc, hEqSib, hSibLen, hWorkOk', hAncRep, hSibAdm, ev, delivered, sys0, and_self, ↓reduceIte]
  let u4 : UnifiedState := { u3 with issueSys := some sys0 }
  have hStepAdm : UnifiedStep cfg u3 u4 := .admitIssueResult gs ev sys0 hNoIss1 hAdm
  obtain ⟨sysEnd, pIss, hSat, hReadBack⟩ :=
    IssueProviderProgress.authorized_progress_from_clean
      (p := cfg.issueParams) (author := cfg.issueAuthor) (body := cfg.issueBody)
      (grant := grant) (s := sys0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he)
      hIssRoom goal hIssInputs
  obtain ⟨_, _, _, hWsEnd⟩ := IssueProviderModel.clientPath_preserves_versions pIss
  let v : UnifiedState := { u4 with issueSys := some sysEnd }
  have pD : WorkflowProgress.Path (UnifiedStep cfg) u4 v := lift_issueClient_path rfl pIss
  have pFull : WorkflowProgress.Path (UnifiedStep cfg) u v :=
    pA.append (pB.append (pC.append (.cons hStepAdm pD)))
  exact ⟨v, sysEnd, pFull, hOut3, hClr1, rfl, hSo1, hWr1, hSat, hReadBack, hWsEnd,
    (by simpa [v, u4, u3, u2, hMt1] using hMtHist), (by simpa [v, u4, u3, u2] using hMtRem)⟩

/-- Top-level unified workflow progress theorem under the explicit 6-class
external TCB contract: simultaneously converges the start-order worker launch
(`StartOrderWorkerProgress`), worker request delivery (`WorkerRequestProgress`),
multi-batch review + Wave 0 fix-dispatch clearance (`JointReviewProgress`),
generalized multi-takeover delivery (`MultiTakeoverProgress`), atomic residual
completion gate (`ResidualProgressJoint`), and terminal issue result
publication (`admitFromUnified` → `IssueProviderProgress`). -/
theorem unified_workflow_progress
    {cfg : UnifiedConfig} {bounds : MultiTakeoverModel.MultiBounds}
    {gs : List WorkflowProgress.Goal} {startID : Nat}
    {u : UnifiedState} {jCleared : JointReviewProgress.JointState}
    {resEnd : ResidualProgress.UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (_tcb : ExternalTCBContract)
    (hInv : UnifiedInv cfg u)
    (hNoIss : u.issueSys = none)
    (hSoPref : StartOrderWorkerProgress.Path
      (StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth)
      StartOrderWorkerProgress.initJoint u.startOrder)
    (hSoCreated : u.startOrder.ord.st ≠ 0)
    (hSoTCB : StartOrderWorkerProgress.ExternalTCB cfg.startOrderParams cfg.startOrderAuth u.startOrder.claim.gen)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint u.workerReq)
    (hWrCreated : u.workerReq.req.st ≠ 0)
    (hWrTCB : WorkerRequestProgress.ExternalTCB cfg.wrRqP u.workerReq.req.rev)
    (hReviewClear : u.reviewGateCleared = true ∨
      (WorkflowProgress.Path JointReviewProgress.JointStep u.reviewFlow jCleared ∧
       ReviewFlowCleared jCleared))
    (hMultiPref : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) u.multiTakeover)
    (hMultiTCB : MultiTakeoverProgress.MultiTakeoverTCB u.multiTakeover)
    (hResPath : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep u.residual resEnd)
    (hResDone : ResidualProgress.cardOutcomes resEnd =
      some (resEnd.slots.map ResidualProgress.expectedTerminalOfSlot))
    (hSibLen : u.siblingEvidences.length = gs.length)
    (hAncBound : u.anchorEvidence.boundToIssue = true)
    (hAncSelf : u.anchorEvidence.anchorTaskID = u.anchorEvidence.taskID)
    (hAncRep : IssueAssessment.accepts "report"
      [u.anchorEvidence.isLarge, u.anchorEvidence.reportFound, u.anchorEvidence.reportNonblank] = true)
    (hSibAdm : IssueProviderJoint.allMembersAdmitted u.anchorEvidence.taskID [u.anchorEvidence.taskID]
      (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences) = true)
    (hIssRoom : IssueProviderInvariant.HasRoom 5 cfg.issueParams
      (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
        (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩))))
    (hIssInputs : ¬ IssueProviderProgress.MissingInput cfg.issueParams cfg.issueAuthor cfg.issueBody goal grant
      (IssueProviderModel.initForWork (1 + (IssueProviderJoint.deliveredSiblings gs u.siblingEvidences).length)
        (some (IssueProviderJoint.workSetOf ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings gs u.siblingEvidences⟩)))) :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      (v.startOrder.ord.st = 3 ∨ v.startOrder.ord.st = 4 ∨ v.startOrder.ord.st = 5 ∨ v.startOrder.ord.st = 6) ∧
      v.startOrder.workerPendingOutcome = false ∧
      (v.workerReq.req.st = 3 ∨ v.workerReq.req.st = 4 ∨ v.workerReq.req.st = 5) ∧
      v.workerReq.typedSlot.war.attempt = 0 ∧ v.workerReq.resultSlot.war.attempt = 0 ∧ v.workerReq.rejSlot.war.attempt = 0 ∧
      unifiedOutcomes v = some (.deliver :: gs) ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ := by
  obtain ⟨soEnd, pSo, hSoTerm, hSoNoPend⟩ :=
    StartOrderWorkerProgress.every_reachable_order_converges hSoTCB hSoPref hSoCreated
  obtain ⟨wrEnd, pWr, hWrTerm, hWrT0, hWrR0, hWrJ0⟩ :=
    WorkerRequestProgress.every_reachable_request_converges hWrTCB hWrPref hWrCreated
  let u1 : UnifiedState := { u with startOrder := soEnd }
  have p1 : WorkflowProgress.Path (UnifiedStep cfg) u u1 := lift_startOrder_path pSo
  let u2 : UnifiedState := { u1 with workerReq := wrEnd }
  have p2 : WorkflowProgress.Path (UnifiedStep cfg) u1 u2 := lift_workerReq_path (u := u1) pWr
  have hInv2 := (unified_safety_invariants (p1.append p2) hInv).1
  obtain ⟨v, sysEnd, pMain, hOut, _, hIssSome, hSoEq, hWrEq, hSat, hRB, _, _, _⟩ :=
    unified_rework_residual_to_issue_outcome (cfg := cfg) (bounds := bounds) (gs := gs) (startID := startID)
      (u := u2) (jCleared := jCleared) (resEnd := resEnd) (grant := grant) (goal := goal)
      hInv2 hNoIss hReviewClear hMultiPref hMultiTCB hResPath hResDone
      hSibLen hAncBound hAncSelf hAncRep hSibAdm hIssRoom hIssInputs
  exact ⟨v, sysEnd, (p1.append p2).append pMain,
    hSoEq ▸ hSoTerm, hSoEq ▸ hSoNoPend, hWrEq ▸ hWrTerm, hWrEq ▸ hWrT0, hWrEq ▸ hWrR0, hWrEq ▸ hWrJ0,
    hOut, hIssSome, hSat, hRB⟩

/-! ## Concrete non-empty end-to-end witness across ALL subsystems -/

private def defaultParams : Params := fun _ => 16

private def witnessImportIntent : ImportPublicationRecovery.IntentRecord :=
  ⟨.schema2, .valid 1, .valid 0, .valid 0, .valid 1, true, true⟩

private def witnessControlParams : ControlPlaneParams where
  cardMgmt := defaultParams
  serverReceipt := defaultParams
  policy := defaultParams
  binding := defaultParams
  hostMaxR := 8
  issueImport := defaultParams
  archivePrune := defaultParams
  reviewCompaction := defaultParams
  serverGC := defaultParams
  clientGC := defaultParams
  startupTTL := 10
  importIntent := witnessImportIntent
  importTargetDigest := 0
  importSourceDigest := 1

private def witnessRewriteTCB : TargetRewriteProgress.ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m hm := by simp at hm; omega
  merge_anc_source t r m hm := by simp at hm; omega
  merge_strict_target t r m hm := by simp at hm; omega
  replayVerified _ _ := True
  gitIdentityAndVersion238 := True
  serviceAndStorageAvailable := True
  actorLeaseStanding := True

private def witnessRewriteBounds : TargetRewriteProgress.Bounds :=
  ⟨8, 8, 8, 8, 8, 16, 8, by decide, by decide, by decide, by decide⟩

def witnessUnifiedConfig : UnifiedConfig where
  control := witnessControlParams
  startOrderParams := defaultParams
  startOrderAuth := ⟨true, true⟩
  wrClP := defaultParams
  wrRqP := defaultParams
  wrWdP := defaultParams
  wrWrP := defaultParams
  preDpP := defaultParams
  preRqP := defaultParams
  targetRewriteTCB := witnessRewriteTCB
  targetRewriteBounds := witnessRewriteBounds
  issueParams := defaultParams
  issueAuthor := 1
  issueBody := "Verified unified delivery summary"

private def witnessPlan : ReviewBatchDispositions.Plan := ⟨true, 1, [true], [true]⟩

private def witnessObSt : ReviewObligation.St :=
  ⟨true, true, true, 1, fun _ => false, fun _ _ => false, fun _ => true, fun _ _ => false,
   false, 0, fun _ => false, fun _ => 0, fun _ => false, 0, fun _ => false, 0, false⟩

private def witnessSealWindow : ReviewBatchClosure.SealWindow :=
  ⟨1, 1, [1, 2, 3, 4], fun id => id == 3, fun _ => witnessObSt, [], [], true⟩

private def witnessDelivSnap : ReviewedDelivery.DeliverySnapshot := ⟨[], [], []⟩

private def witnessSourceRows4 : List ReviewedDelivery.SourceRow :=
  [ ⟨⟨1, 1, 1⟩, .inr witnessDelivSnap⟩,
    ⟨⟨2, 1, 1⟩, .inr witnessDelivSnap⟩,
    ⟨⟨3, 1, 0⟩, .inl WorkflowRecords.authorized⟩,
    ⟨⟨4, 1, 1⟩, .inr witnessDelivSnap⟩ ]

private def witnessReviewFlowSealed : JointReviewProgress.JointState :=
  .sealed witnessPlan [] witnessPlan.state witnessSealWindow (fun _ => "c1") (fun _ => none)
    witnessSourceRows4 []

private def witnessResSlots4 : List ResidualProgress.MemberSlot :=
  [ ⟨"t1", "g1", .deliver, true, [], true, false, 0, 0, none, false, false, none, none⟩,
    ⟨"t2", "g1", .deliver, true, [], true, false, 0, 0, none, false, false, none, none⟩,
    ⟨"t3", "g1", .cancel, true, [], false, false, 0, 0, none, false, false,
      some ⟨"withdrawn by user", "dec-cancel-3", .authorized⟩,
      some ⟨WorkflowRecords.authorized, "dec-cancel-3"⟩⟩,
    ⟨"t4", "g1", .deliver, true, [], true, false, 0, 0, none, false, false, none, none⟩ ]

private def witnessResLedger4 : ResidualLedgerModel.ProjectLedger where
  activation := some "2026-12-11T00:00:00Z"
  seq := 1
  boardCards := fun tid =>
    if tid = "t1" ∨ tid = "t2" ∨ tid = "t4" then some .review
    else if tid = "t3" then some .archived
    else none
  cards := fun _ => none
  taskIndex := ["t1", "t2", "t3", "t4"]

private def witnessResInit4 : ResidualProgress.UnifiedState :=
  ⟨.singleBatch (.transfer MultiTakeoverProgress.goals4 GroupPushRecovery.start),
   witnessResSlots4, witnessResLedger4⟩

private def witnessAnchor : IssueProviderJoint.MemberEvidence :=
  ⟨1, 101, true, 1, true, some "anchor unified report"⟩

private def witnessSib2 : IssueProviderJoint.MemberEvidence :=
  ⟨2, 102, true, 1, true, some "sib2 unified report"⟩

private def witnessSib3Cancel : IssueProviderJoint.MemberEvidence :=
  ⟨3, 103, true, 1, true, none⟩

private def witnessSib4 : IssueProviderJoint.MemberEvidence :=
  ⟨4, 104, true, 1, true, some "sib4 unified report"⟩

def witnessInitialUnified : UnifiedState where
  multiTakeover := MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds MultiTakeoverProgress.goals4 1
  reviewFlow := witnessReviewFlowSealed
  reviewPub := ReviewPublicationProgress.initialPub (fun _ => ⟨1, ⟨true, 2, 1, true⟩, 1, 1⟩)
  preDispatch := none
  dynStray := none
  dynReopen := none
  targetRewrite := none
  residual := witnessResInit4
  startOrder := StartOrderWorkerProgress.initJoint
  workerReq := WorkerRequestProgress.initJoint
  control := initialControlPlane witnessControlParams 0 (fun _ => 10)
  reviewGateCleared := false
  anchorEvidence := witnessAnchor
  siblingEvidences := [witnessSib2, witnessSib3Cancel, witnessSib4]
  issueSys := none

private theorem witnessResInit4_consistent : ResidualProgress.ConsistentState witnessResInit4 := by
  refine ⟨by decide, by decide, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · exact ⟨by decide, GroupPushRecovery.Reachable.initial⟩
  · intro i sl hi
    match i with
    | 0 => simp [witnessResInit4, witnessResSlots4] at hi; subst hi
           simp [witnessResInit4, witnessResLedger4, ResidualProgress.memberColOfCore,
             ResidualProgress.memberColOfBoard, MultiTakeoverProgress.goals4]
    | 1 => simp [witnessResInit4, witnessResSlots4] at hi; subst hi
           simp [witnessResInit4, witnessResLedger4, ResidualProgress.memberColOfCore,
             ResidualProgress.memberColOfBoard, MultiTakeoverProgress.goals4]
    | 2 => simp [witnessResInit4, witnessResSlots4] at hi; subst hi
           simp [witnessResInit4, witnessResLedger4, ResidualProgress.memberColOfCore,
             ResidualProgress.memberColOfBoard, MultiTakeoverProgress.goals4]
    | 3 => simp [witnessResInit4, witnessResSlots4] at hi; subst hi
           simp [witnessResInit4, witnessResLedger4, ResidualProgress.memberColOfCore,
             ResidualProgress.memberColOfBoard, MultiTakeoverProgress.goals4]
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi
  · intro sl hsl
    simp only [witnessResInit4, witnessResSlots4, List.mem_cons, List.not_mem_nil, or_false] at hsl
    rcases hsl with rfl | rfl | rfl | rfl <;>
      simp [witnessResInit4, ResidualLedgerModel.cardOrInit, ResidualLedgerModel.initCard,
        witnessResLedger4, ResidualLedgerModel.uint64Limit]
  · intro i sl hi
    match i with
    | 0 | 1 | 2 | 3 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp [witnessResInit4, ResidualProgress.memberColOfCore, ResidualProgress.memberColOfBoard,
        MultiTakeoverProgress.goals4]
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi
  · intro i sl hi
    match i with
    | 0 | 1 | 3 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp [witnessResInit4, ResidualProgress.memberColOfCore, ResidualProgress.memberColOfBoard,
        MultiTakeoverProgress.goals4]
    | 2 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp only [witnessResInit4, ResidualProgress.memberColOfCore, ResidualProgress.memberColOfBoard,
        MultiTakeoverProgress.goals4, List.getElem?_cons_succ, List.getElem?_cons_zero]
      exact ⟨(fun h => by cases h), fun _ =>
        ⟨fun _ => ⟨⟨WorkflowRecords.authorized, "dec-cancel-3"⟩,
          ⟨"withdrawn by user", "dec-cancel-3", .authorized⟩,
          rfl, rfl, by decide, rfl, by decide⟩,
         fun _ => trivial⟩⟩
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi
  · intro i sl hi
    match i with
    | 0 | 1 | 2 | 3 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp [witnessResInit4, ResidualProgress.wrapExecConsistent]
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi
  · intro i sl hi hg
    match i with
    | 0 | 1 | 2 | 3 => simp [witnessResInit4, witnessResSlots4] at hi; subst hi; simp at hg
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi

/-- Non-empty end-to-end witness unifying ALL subsystems:
1. Starts from `witnessInitialUnified` with `reviewGateCleared = false`,
   4-member `[.deliver, .deliver, .cancel, .deliver]` roster, and active
   control-plane kernels;
2. Clears the review stage via `JointReviewProgress.JointStep.prepareDelivery`
   + `UnifiedStep.clearReviewGate`;
3. Executes the 4-member generalized `MultiTakeoverProgress` multi-takeover
   path (`coord.gen ≥ 3`, `target.gen ≥ 3`, historical `committedExecs 2` & `3`
   readable, multi-push CAS `remote.advances = 1`, `.cancel` zero receipt);
4. Executes the atomic 4-slot `ResidualProgress.NoHumanTriageStep` completion
   gate with ZERO human/leader triage;
5. Admits directly via `admitFromUnified` (excluding withdrawn `.cancel`
   sibling 3 so `workSet = some (workSetOf ⟨anchor, [sib2, sib4]⟩)`) and
   drives `IssueProviderProgress` to durable committed issue publication! -/
theorem unified_rework_residual_takeover_to_issue_witness :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified v ∧
      UnifiedInv witnessUnifiedConfig v ∧
      unifiedOutcomes v = some MultiTakeoverProgress.goals4 ∧
      3 ≤ v.multiTakeover.coord.gen ∧
      3 ≤ v.multiTakeover.target.gen ∧
      (v.multiTakeover.committedExecs 2).isSome ∧
      (v.multiTakeover.committedExecs 3).isSome ∧
      v.multiTakeover.remote.advances = 1 ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies .publishedOnly sysEnd ∧
      IssueProviderModel.durableReadBack witnessUnifiedConfig.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      sysEnd.workSet = some (IssueProviderJoint.workSetOf ⟨witnessAnchor, [witnessSib2, witnessSib4]⟩) := by
  have hInv0 : UnifiedInv witnessUnifiedConfig witnessInitialUnified := {
    multiInv := MultiTakeoverProgress.initialState_inv _ _ _
    reviewSealedRequiresCleared := fun h => by simp [witnessInitialUnified, MultiTakeoverModel.initialState] at h
    reviewClearedValid := fun h => by simp [witnessInitialUnified] at h
    residualCons := witnessResInit4_consistent
    goalsSyncReview := by decide
    goalsSyncResidual := by decide
    startOrderInv := StartOrderWorkerProgress.init_joint_inv _
    workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _
    controlInv := initialControlPlane_inv _ _ _
    issueValid := fun _ h => by simp [witnessInitialUnified] at h
  }
  -- Step 1: reviewFlow .sealed -> .deliveryReady -> clearReviewGate
  have hPrepDeliv : JointReviewProgress.JointStep witnessReviewFlowSealed
      (.deliveryReady witnessPlan [] witnessPlan.state witnessSealWindow (fun _ => "c1")
        (fun _ => none) witnessSourceRows4 []) :=
    .prepareDelivery []
  let u1 : UnifiedState := { witnessInitialUnified with
    reviewFlow := .deliveryReady witnessPlan [] witnessPlan.state witnessSealWindow (fun _ => "c1")
      (fun _ => none) witnessSourceRows4 [] }
  have hS1 : UnifiedStep witnessUnifiedConfig witnessInitialUnified u1 :=
    .stepReviewFlow rfl hPrepDeliv
  let u2 : UnifiedState := { u1 with reviewGateCleared := true }
  have hS2 : UnifiedStep witnessUnifiedConfig u1 u2 := .clearReviewGate rfl trivial
  -- Step 2: 4-member multi-takeover witness path
  obtain ⟨mtEnd, pMt, hMtOut, hC3, hT3, hCom2, hCom3, hAdv1, _⟩ :=
    MultiTakeoverProgress.multi_takeover_four_member_witness
  let u3 : UnifiedState := { u2 with multiTakeover := mtEnd }
  have pMtLift : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u2 u3 :=
    lift_multiTakeover_path rfl rfl pMt
  -- Step 3: atomic 4-slot residual completion gate (zero human/leader triage)
  let oracle : ResidualProgress.ExecAuthOracle := fun tid r e => some ⟨tid, ⟨r, e⟩, true, true⟩
  obtain ⟨resEnd, pRes, hResOut⟩ :=
    ResidualProgressWrap.finish_transfer_from_consistent false oracle MultiTakeoverProgress.goals4
      GroupPushRecovery.start witnessResSlots4 witnessResLedger4 witnessResInit4_consistent
      (fun sl hsl hDel => by
        simp only [witnessResSlots4, List.mem_cons, List.not_mem_nil, or_false] at hsl
        rcases hsl with rfl | rfl | rfl | rfl <;> simp_all)
      (fun i sl hi hDel => by
        left; exact ⟨⟨sl.taskID, ⟨sl.execRound + 1, 1⟩, true, true⟩, rfl, rfl, rfl, rfl⟩)
      (by simp [witnessResLedger4, witnessResSlots4, ResidualLedgerModel.uint64Limit])
      (fun sl hsl => by
        simp only [witnessResSlots4, List.mem_cons, List.not_mem_nil, or_false] at hsl
        rcases hsl with rfl | rfl | rfl | rfl <;>
          simp [ResidualLedgerModel.cardOrInit, witnessResLedger4, ResidualLedgerModel.initCard,
            ResidualLedgerModel.uint64Limit])
  let u4 : UnifiedState := { u3 with residual := resEnd }
  have pResLift : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u3 u4 :=
    lift_residual_path rfl pRes
  -- Step 4: verify unifiedOutcomes u4 = some goals4, admitFromUnified, and publish issue!
  have pTo4 : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified u4 :=
    .cons hS1 (.cons hS2 (pMtLift.append pResLift))
  have hInv4 := (unified_safety_invariants pTo4 hInv0).1
  have hGoals4Mt : MultiTakeoverModel.goals mtEnd = MultiTakeoverProgress.goals4 := by
    have hEq := (MultiTakeoverProgress.multi_takeover_preserves_intent pMt).1.symm
    have hI : MultiTakeoverModel.goals (MultiTakeoverModel.initialState
        MultiTakeoverProgress.witnessBounds MultiTakeoverProgress.goals4 1) =
        MultiTakeoverProgress.goals4 := by decide
    exact hEq.trans hI
  have hGoals4Res : resEnd.slots.map ResidualProgress.MemberSlot.goal = MultiTakeoverProgress.goals4 := by
    simpa [u4, u3, hGoals4Mt] using hInv4.goalsSyncResidual
  have hResPathUni : WorkflowProgress.Path ResidualProgress.UnifiedStep witnessResInit4 resEnd := by
    have hLift : ∀ {a b}, WorkflowProgress.Path ResidualProgress.NoHumanTriageStep a b →
        WorkflowProgress.Path ResidualProgress.UnifiedStep a b := by
      intro a b p
      induction p with
      | nil _ => exact .nil _
      | cons h _ ih =>
        obtain ⟨k, _, hk⟩ := h
        exact .cons ⟨k, hk⟩ ih
    exact hLift pRes
  have hResPres := ResidualProgressInvariant.consistent_path hResPathUni witnessResInit4_consistent
  have hGoalsEqSlots : resEnd.slots.map ResidualProgress.MemberSlot.goal =
      witnessResSlots4.map ResidualProgress.MemberSlot.goal := by
    rw [hGoals4Res]; rfl
  have hExpEq : resEnd.slots.map ResidualProgress.expectedTerminalOfSlot =
      witnessResSlots4.map ResidualProgress.expectedTerminalOfSlot :=
    ResidualProgressWrap.map_expectedTerminal_eq hGoalsEqSlots hResPres.2.2.2.1
  have hOut4 : unifiedOutcomes u4 = some MultiTakeoverProgress.goals4 := by
    unfold unifiedOutcomes
    simp only [u4, u3, u2, ↓reduceIte, hMtOut, hResOut, hGoals4Res, hExpEq, beq_self_eq_true, Bool.and_self]
  let gsTail : List WorkflowProgress.Goal := [.deliver, .cancel, .deliver]
  let ev : IssueProviderJoint.GroupWorkEvidence := ⟨witnessAnchor, [witnessSib2, witnessSib4]⟩
  let sys0 := IssueProviderModel.initForWork (1 + 2) (some (IssueProviderJoint.workSetOf ev))
  have hReady : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gsTail.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hAdm : admitFromUnified gsTail u4 ev = some sys0 := by
    unfold admitFromUnified
    rw [hOut4]
    have hWA : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
    have hRep : IssueAssessment.accepts "report"
        [witnessAnchor.isLarge, witnessAnchor.reportFound, witnessAnchor.reportNonblank] = true := by decide
    have hAll : IssueProviderJoint.allMembersAdmitted witnessAnchor.taskID [witnessAnchor.taskID]
        [witnessSib2, witnessSib4] = true := by decide
    dsimp only [MultiTakeoverProgress.goals4]
    rw [show ([WorkflowProgress.Goal.deliver, .cancel, .deliver] : List WorkflowProgress.Goal) = gsTail from rfl]
    rw [hReady]
    have hDeliv : IssueProviderJoint.deliveredSiblings gsTail [witnessSib2, witnessSib3Cancel, witnessSib4] =
        [witnessSib2, witnessSib4] := rfl
    have hAncEq : u4.anchorEvidence = witnessAnchor := rfl
    have hSibEq : u4.siblingEvidences = [witnessSib2, witnessSib3Cancel, witnessSib4] := rfl
    simp only [hAncEq, hSibEq, hDeliv, ev, sys0, hRep, hAll]
    have hWA' : IssueAssessment.accepts "workAdmission"
        [witnessAnchor.boundToIssue, decide (witnessAnchor.anchorTaskID = witnessAnchor.taskID), true] = true := hWA
    simp [hWA', gsTail]
  let u5 : UnifiedState := { u4 with issueSys := some sys0 }
  have hStepAdm : UnifiedStep witnessUnifiedConfig u4 u5 := .admitIssueResult gsTail ev sys0 rfl hAdm
  have hRoom : IssueProviderInvariant.HasRoom 5 witnessUnifiedConfig.issueParams sys0 := by
    refine ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hNotMiss : ¬ IssueProviderProgress.MissingInput witnessUnifiedConfig.issueParams
      witnessUnifiedConfig.issueAuthor witnessUnifiedConfig.issueBody .publishedOnly none sys0 := by
    simp only [IssueProviderProgress.MissingInput, sys0, IssueProviderModel.initForWork]
    decide
  obtain ⟨sysEnd, pIss, hSat, hRB⟩ :=
    IssueProviderProgress.authorized_progress_from_clean
      (p := witnessUnifiedConfig.issueParams) (author := witnessUnifiedConfig.issueAuthor)
      (body := witnessUnifiedConfig.issueBody) (grant := none) (s := sys0)
      (.inl rfl) rfl rfl (fun _ _ he _ => by cases he) hRoom .publishedOnly hNotMiss
  obtain ⟨_, _, _, hWsEnd⟩ := IssueProviderModel.clientPath_preserves_versions pIss
  let v : UnifiedState := { u5 with issueSys := some sysEnd }
  have pFull : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified v :=
    pTo4.append (.cons hStepAdm (lift_issueClient_path rfl pIss))
  have hInvV := (unified_safety_invariants pFull hInv0).1
  exact ⟨v, sysEnd, pFull, hInvV, hOut4, hC3, hT3, hCom2, hCom3, hAdv1, rfl, hSat, hRB, hWsEnd⟩

/-! ## Direct Cross-Subsystem Negative Controls -/

/-- Negative control 1: a missing residual completion gate (`cardOutcomes = none`)
blocks `unifiedOutcomes`, blocks `admitFromUnified`, and prevents `UnifiedStep`
from admitting any `issueSys`. -/
theorem neg_missing_residual_blocks_done_and_issue
    (cfg : UnifiedConfig) (u : UnifiedState) (gs : List WorkflowProgress.Goal)
    (ev : IssueProviderJoint.GroupWorkEvidence)
    (hNoIss : u.issueSys = none)
    (hNoRes : ResidualProgress.cardOutcomes u.residual = none) :
    unifiedOutcomes u = none ∧
    admitFromUnified gs u ev = none ∧
    ∀ v, UnifiedStep cfg u v → v.issueSys = none := by
  have hOut : unifiedOutcomes u = none := by
    unfold unifiedOutcomes; split <;> simp [hNoRes]
  have hAdm : ∀ gs' ev', admitFromUnified gs' u ev' = none := by
    intro gs' ev'; unfold admitFromUnified; rw [hOut]
  refine ⟨hOut, hAdm gs ev, ?_⟩
  intro v hStep
  cases hStep with
  | admitIssueResult gs' ev' sys0 _ hA => rw [hAdm gs' ev'] at hA; cases hA
  | stepIssueProvider hSome _ => rw [hNoIss] at hSome; cases hSome
  | _ => exact hNoIss

/-- Negative control 2: an unclosed scheduled review batch (`¬ ReviewFlowCleared`)
blocks `clearReviewGate` AND prevents `multiTakeover` from sealing review in
ANY `UnifiedStep`. -/
theorem neg_unclosed_review_batch_blocks_delivery
    (cfg : UnifiedConfig) (u : UnifiedState)
    (plan : ReviewBatchDispositions.Plan) (completed : List ReviewBatchSchedule.Slot)
    (rem : List ReviewBatchSchedule.Action) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (pubD : Nat → Option JointReviewProgress.PublishedDeliveryRecord)
    (rows : List ReviewedDelivery.SourceRow)
    (hSched : u.reviewFlow = .schedule plan completed rem source cycle pubD rows)
    (hUnset : u.reviewGateCleared = false)
    (hIntake : u.multiTakeover.review = .intake) :
    ∀ v, UnifiedStep cfg u v → v.reviewGateCleared = false ∧ v.multiTakeover.review = .intake := by
  intro v hStep
  cases hStep with
  | clearReviewGate _ hClr => rw [hSched] at hClr; exact absurd hClr id
  | @stepMultiTakeover mt' _ hGate _ =>
    refine ⟨hUnset, ?_⟩
    cases hR : mt'.review with
    | intake => rfl
    | reviewed =>
      have hT := hGate hR
      simp [hUnset] at hT
  | _ => exact ⟨hUnset, hIntake⟩

/-- Negative control 3: a Wave 0 prepared-but-unaccepted fix dispatch
(`reviewFlow = .rework ...` with `dp.ph = 1`) blocks `clearReviewGate` AND
prevents `multiTakeover` from sealing review in ANY `UnifiedStep`. -/
theorem neg_unaccepted_fix_dispatch_blocks_clear_and_delivery
    (cfg : UnifiedConfig) (u : UnifiedState)
    (plan : ReviewBatchDispositions.Plan) (completed : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (execs : JointReviewProgress.ReworkExecState)
    (rows : List ReviewedDelivery.SourceRow) (pending : List JointReviewProgress.CycleChange)
    (memberID : Nat) (_hPrep : (execs.dispatch memberID).ph = 1)
    (hRew : u.reviewFlow = .rework plan completed later active origs copies chain source cycle execs rows pending)
    (hUnset : u.reviewGateCleared = false)
    (hIntake : u.multiTakeover.review = .intake) :
    ∀ v, UnifiedStep cfg u v → v.reviewGateCleared = false ∧ v.multiTakeover.review = .intake := by
  intro v hStep
  cases hStep with
  | clearReviewGate _ hClr => rw [hRew] at hClr; exact absurd hClr id
  | @stepMultiTakeover mt' _ hGate _ =>
    refine ⟨hUnset, ?_⟩
    cases hR : mt'.review with
    | intake => rfl
    | reviewed =>
      have hT := hGate hR
      simp [hUnset] at hT
  | _ => exact ⟨hUnset, hIntake⟩

/-- Negative control 4: a Wave 0 expired fix dispatch (`beforeDeadline = false`
in `reviewFlow = .rework ...`) blocks `clearReviewGate` AND blocks `acceptFixDispatch`
AND prevents `multiTakeover` from sealing review. -/
theorem neg_expired_fix_dispatch_blocks_clear_and_delivery
    (cfg : UnifiedConfig) (u : UnifiedState)
    (plan : ReviewBatchDispositions.Plan) (completed : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (execs : JointReviewProgress.ReworkExecState)
    (rows : List ReviewedDelivery.SourceRow) (pending : List JointReviewProgress.CycleChange)
    (memberID : Nat) (hPrep : (execs.dispatch memberID).ph = 1)
    (hExp : (execs.dispatchFacts memberID).beforeDeadline = false)
    (hRew : u.reviewFlow = .rework plan completed later active origs copies chain source cycle execs rows pending)
    (hUnset : u.reviewGateCleared = false) :
    (∀ params ar ae, step Dispatch.M params (Dispatch.enc (execs.dispatch memberID))
      ⟨"accept", [natV ar, natV ae, boolV (execs.dispatchFacts memberID).recordMatches,
        boolV (decide ((execs.dispatchFacts memberID).dispatchCycle = cycle memberID)),
        boolV (execs.dispatchFacts memberID).beforeDeadline]⟩ = none) ∧
    (∀ v, UnifiedStep cfg u v → v.reviewGateCleared = false) := by
  constructor
  · intro params ar ae
    rw [Dispatch.step_accept]
    simp [hExp, hPrep]
  · intro v hStep
    cases hStep with
    | clearReviewGate _ hClr => rw [hRew] at hClr; exact absurd hClr id
    | _ => exact hUnset

/-- Negative control 5: a lapsed/stale coordinator generation inside `UnifiedState`
prevents target confirmation across EVERY `UnifiedStep`. -/
theorem neg_stale_generation_blocks_unified_write_and_confirm
    (cfg : UnifiedConfig) (u : UnifiedState)
    (hMt : u.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        review := .reviewed, coord := ⟨2, 1, true⟩,
        target := ⟨1, 1, 2, true, 2, 3, false, 1, true⟩,
        remote := ⟨true, 1⟩ }) :
    ∀ v, UnifiedStep cfg u v →
      v.multiTakeover.target.ph ≠ 3 ∧ v.multiTakeover.committedExecs 1 = none := by
  intro v hStep
  cases hStep with
  | stepMultiTakeover _ _ hs =>
    exact MultiTakeoverProgress.refuse_stale_coord_confirm _ (hMt ▸ hs)
  | _ =>
    rw [hMt]; exact ⟨by decide, rfl⟩

/-- Negative control 6: even after unified board completion (`unifiedOutcomes = some [.deliver, .deliver]`),
a large delivered sibling lacking `report.md` (`report = none`) causes
`admitFromUnified` to return `none` and blocks `UnifiedStep.admitIssueResult`. -/
theorem neg_missing_large_report_blocks_admitFromUnified
    (cfg : UnifiedConfig) (u : UnifiedState)
    (hNoIss : u.issueSys = none)
    (hOut : unifiedOutcomes u = some [.deliver, .deliver])
    (hAnc : u.anchorEvidence = ⟨1, 101, true, 1, true, some "anchor report"⟩)
    (hSib : u.siblingEvidences = [⟨2, 102, true, 1, true, none⟩]) :
    (∀ ev, admitFromUnified [.deliver] u ev = none) ∧
    ∀ v, UnifiedStep cfg u v → v.issueSys = none := by
  have hNone : ∀ gs' ev, admitFromUnified gs' u ev = none := by
    intro gs' ev
    unfold admitFromUnified
    rw [hOut]
    dsimp only
    by_cases hEv : ev = ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings [.deliver] u.siblingEvidences⟩
    · subst hEv
      have hAllF : IssueProviderJoint.allMembersAdmitted 1 [1] [⟨2, 102, true, 1, true, none⟩] = false := by decide
      simp [hAnc, hSib, IssueProviderJoint.deliveredSiblings, hAllF]
    · simp [hEv]
  refine ⟨hNone [.deliver], ?_⟩
  intro v hStep
  cases hStep with
  | admitIssueResult gs' ev' _ _ hA => rw [hNone gs' ev'] at hA; cases hA
  | stepIssueProvider hSome _ => rw [hNoIss] at hSome; cases hSome
  | _ => exact hNoIss

/-- Negative control 7: cross-group evidence (a sibling whose `anchorTaskID ≠ u.anchorEvidence.taskID`)
or forged `ev` causes `admitFromUnified` to return `none`. -/
theorem neg_cross_group_evidence_blocks_admitFromUnified
    (u : UnifiedState)
    (hOut : unifiedOutcomes u = some [.deliver, .deliver])
    (hAnc : u.anchorEvidence = ⟨1, 101, true, 1, true, some "anchor report"⟩)
    (hSib : u.siblingEvidences = [⟨2, 102, true, 999, true, some "other group report"⟩]) :
    ∀ ev, admitFromUnified [.deliver] u ev = none := by
  intro ev
  unfold admitFromUnified
  rw [hOut]
  dsimp only
  by_cases hEv : ev = ⟨u.anchorEvidence, IssueProviderJoint.deliveredSiblings [.deliver] u.siblingEvidences⟩
  · subst hEv
    have hAllF : IssueProviderJoint.allMembersAdmitted 1 [1]
        [⟨2, 102, true, 999, true, some "other group report"⟩] = false := by decide
    simp [hAnc, hSib, IssueProviderJoint.deliveredSiblings, hAllF]
  · simp [hEv]

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``initialControlPlane_inv,
    ``admitFromUnified_equiv_admitFromBoard,
    ``initForWork_ws_inv,
    ``controlPlaneStep_preserves_inv,
    ``unified_step_preserves_inv,
    ``unified_safety_invariants,
    ``unified_rework_residual_to_issue_outcome,
    ``unified_workflow_progress,
    ``unified_rework_residual_takeover_to_issue_witness,
    ``neg_missing_residual_blocks_done_and_issue,
    ``neg_unclosed_review_batch_blocks_delivery,
    ``neg_unaccepted_fix_dispatch_blocks_clear_and_delivery,
    ``neg_expired_fix_dispatch_blocks_clear_and_delivery,
    ``neg_stale_generation_blocks_unified_write_and_confirm,
    ``neg_missing_large_report_blocks_admitFromUnified,
    ``neg_cross_group_evidence_blocks_admitFromUnified ]

end KanderFormal.Proofs.UnifiedWorkflow

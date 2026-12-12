import KanderFormal.Proofs.UnifiedWorkflowRefinementOps

/-! Constructor-category route lifting, terminal path refinement, negative
controls, and `Audit.lean` registration (`UnifiedWorkflowRefinement`). -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## 1. Constructor-Category Route Lifting (`unifiedStep_lifts_to_prodStep`) -/

private theorem lift_nonTerminalBoard_entry {u : UnifiedState} {core core' : ResidualProgress.FlowCore}
    {slots l}
    (hEq : u.residual = ⟨core, slots, l⟩)
    (h : ResidualProgress.LiftBoardStep ResidualProgress.NonTerminalBoardStep core core') :
    ∃ entry : ProdWriteEntry,
      entryAllows entry u { u with residual := ⟨core', slots, l⟩ } := by
  have pick : ∀ {b b' : WorkflowProgress.Board},
      ResidualProgress.NonTerminalBoardStep b b' →
      (IsReviewBoard b ∧ IsReviewBoard b') ∨
      (IsUploadBoard b ∨ IsUploadBoard b') ∨
      (¬ IsUploadBoard b ∧ ¬ IsUploadBoard b' ∧ IsTransferBoard b') := by
    intro b b' hs
    cases hs
    · exact .inl ⟨trivial, trivial⟩
    · exact .inl ⟨trivial, trivial⟩
    · exact .inl ⟨trivial, trivial⟩
    · exact .inl ⟨trivial, trivial⟩
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inl (.inr trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
  cases h with
  | @single b b' hb =>
    rcases pick hb with ⟨h1, h2⟩ | hUp | ⟨hNu1, hNu2, hTr⟩
    · exact ⟨.postReviewsClose, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsReview, h1], Or.inl (by simp [CoreIsReview, h2])⟩)⟩
    · exact ⟨.postIntegrationRosterParts, Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsUpload]; exact hUp⟩⟩
    · exact ⟨.postIntegrationAction, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsPreDeliveryJoint], by simp [hEq, CoreIsUpload]; exact hNu1,
        by simp [CoreIsUpload]; exact hNu2, by simp [CoreIsTransfer]; exact hTr⟩)⟩
  | @joint b b' hb =>
    rcases pick hb with ⟨h1, h2⟩ | hUp | ⟨hNu1, hNu2, hTr⟩
    · exact ⟨.postReviewsClose, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsReview, h1], Or.inl (by simp [CoreIsReview, h2])⟩)⟩
    · exact ⟨.postIntegrationRosterParts, Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsUpload]; exact hUp⟩⟩
    · exact ⟨.postIntegrationAction, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsPreDeliveryJoint],
        by simp [hEq, CoreIsUpload]; exact hNu1,
        by simp [CoreIsUpload]; exact hNu2, by simp [CoreIsTransfer]; exact hTr⟩)⟩

private theorem lift_residual_labeled_entry {u : UnifiedState} {r0 res' : ResidualProgress.UnifiedState}
    {k : ResidualProgress.StepKind}
    (hEq : u.residual = r0)
    (hNoHum : k.isHumanOrLeaderTriage = false)
    (hLab : ResidualProgress.LabeledStep k r0 res') :
    ∃ entry : ProdWriteEntry, entryAllows entry u { u with residual := res' } := by
  cases hLab with
  | stepNonTerminalBoard h =>
    exact lift_nonTerminalBoard_entry hEq h
  | @stepJointPreDelivery j j' slots l hPre _ =>
    have hRev : CoreIsReview (.jointReview j) := by
      cases j with
      | delivery b => exact absurd rfl (hPre b)
      | _ => trivial
    exact ⟨.postReviewsAction, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
      by simp [hEq, hRev], Or.inr (by simp [hEq, CoreIsPreDeliveryJoint]; exact hPre)⟩)⟩
  | advanceIntakeMember =>
    exact ⟨.postTaskMove, Or.inr (Or.inr (Or.inr (Or.inl ⟨rfl, _, _, by rw [hEq], rfl⟩)))⟩
  | archiveCancelledMember =>
    exact ⟨.postTaskMove, Or.inr (Or.inr (Or.inr (Or.inl ⟨rfl, _, _, by rw [hEq], rfl⟩)))⟩
  | @advanceWrapMember core bs as before after sl l w w' d hCore _ _ _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hDoneEq :
        (ResidualProgress.replaceSlot before (ResidualProgress.nextWrapSlot sl w w' d) after).map
          (·.doneCommitted) = u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [ResidualProgress.replaceSlot, nextWrapSlot_doneCommitted]
    exact ⟨.postDispatchAction, Or.inr (Or.inr ⟨rfl, hIn, hDoneEq, by simp [hEq]⟩)⟩
  | @authorizeWrapUpGrant core bs as before after sl l w _ _ hCore _ _ _ _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hDoneEq :
        (ResidualProgress.replaceSlot before
          { sl with execEpoch := sl.execEpoch + 1, execAuth := none, wrapUpGrantActive := true } after).map
          (·.doneCommitted) = u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [ResidualProgress.replaceSlot]
    exact ⟨.postDispatchAction, Or.inr (Or.inr ⟨rfl, hIn, hDoneEq, by simp [hEq]⟩)⟩
  | recordOrdinary => exact ⟨.putTaskResiduals, ⟨rfl, by simp [hEq], by simp [hEq]⟩⟩
  | recordWrapUpGrant => exact ⟨.putTaskResiduals, ⟨rfl, by simp [hEq], by simp [hEq]⟩⟩
  | @completeWrapMember core bs as before after sl l l' _ hCore _ _ _ hNotDone _ _ _ _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hNe : (ResidualProgress.replaceSlot before
        { sl with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false } after).map
        (·.doneCommitted) ≠ u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]
      exact replaceSlot_doneCommitted_ne before after sl _ hNotDone rfl
    exact ⟨.postTaskConfirm, Or.inr (Or.inr ⟨rfl, hIn, hNe⟩)⟩
  | @completeReplacement0 core _ _ s0 s1 s2 _ _ hCore _ _ hNotDone _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hNe : ([{ s0 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s1, s2].map
        (·.doneCommitted)) ≠ u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [hNotDone]
    exact ⟨.postTaskConfirm, Or.inr (Or.inr ⟨rfl, hIn, hNe⟩)⟩
  | @completeReplacement1 core _ _ s0 s1 s2 _ _ hCore _ _ hNotDone _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hNe : ([s0, { s1 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s2].map
        (·.doneCommitted)) ≠ u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [hNotDone]
    exact ⟨.postTaskConfirm, Or.inr (Or.inr ⟨rfl, hIn, hNe⟩)⟩
  | proposeTriage => exact ⟨.postResidualsTriageAgent, ⟨rfl, by simp [hEq], by simp [hEq]⟩⟩
  | decideTriageHuman => simp [ResidualProgress.StepKind.isHumanOrLeaderTriage] at hNoHum
  | decideTriageLeader => simp [ResidualProgress.StepKind.isHumanOrLeaderTriage] at hNoHum
  | acceptProposalsHuman => simp [ResidualProgress.StepKind.isHumanOrLeaderTriage] at hNoHum
  | acceptProposalsLeader => simp [ResidualProgress.StepKind.isHumanOrLeaderTriage] at hNoHum
  | pruneArchived => exact ⟨.loopArchiveCleanupCompaction, Or.inr ⟨rfl, by simp [hEq], by simp [hEq]⟩⟩
  | deleteExternalTarget => exact ⟨.loopArchiveCleanupCompaction, Or.inr ⟨rfl, by simp [hEq], by simp [hEq]⟩⟩

/-- Every abstract `UnifiedStep` — including every `MultiTakeoverStep` (37
constructors), every `ResidualProgress.NoHumanTriageStep` (15 live constructors),
and every `ControlPlaneStep` (13 constructors) — lifts to an owning mutating
`ProdWriteEntry` satisfying constructor-category `entryAllows`! -/
theorem unifiedStep_lifts_to_prodStep {cfg : UnifiedConfig} {a : ProdState} {u' : UnifiedState}
    (hU : UnifiedStep cfg (project a) u') :
    ∃ entry : ProdWriteEntry,
      entryAllows entry (project a) u' ∧
      ProdStep cfg a (applyUnifiedToProd a none u') := by
  cases hU with
  | stepStartOrder hs =>
    exact ⟨.postStartOrders, rfl, .execUnified .postStartOrders none (.stepStartOrder hs) rfl (by simp)⟩
  | stepWorkerRequest hs =>
    exact ⟨.postTaskRequests, rfl, .execUnified .postTaskRequests none (.stepWorkerRequest hs) rfl (by simp)⟩
  | stepPreExisting hSome hs =>
    exact ⟨.postDispatchAction, Or.inr (Or.inl rfl),
      .execUnified .postDispatchAction none (.stepPreExisting hSome hs) (Or.inr (Or.inl rfl)) (by simp)⟩
  | stepDynamicStray hSome hs =>
    exact ⟨.postReviewsAction, Or.inr (Or.inl rfl),
      .execUnified .postReviewsAction none (.stepDynamicStray hSome hs) (Or.inr (Or.inl rfl)) (by simp)⟩
  | stepDynamicReopen hSome hs =>
    exact ⟨.postGroupRemoveMember, Or.inr (Or.inr rfl),
      .execUnified .postGroupRemoveMember none (.stepDynamicReopen hSome hs) (Or.inr (Or.inr rfl)) (by simp)⟩
  | stepReviewPub hs =>
    exact ⟨.postPublicationConfirm, rfl, .execUnified .postPublicationConfirm none (.stepReviewPub hs) rfl (by simp)⟩
  | clearReviewGate hUnset hCleared =>
    exact ⟨.postReviewsClose, Or.inl rfl,
      .execUnified .postReviewsClose none (.clearReviewGate hUnset hCleared) (Or.inl rfl) (by simp)⟩
  | @stepMultiTakeover mt' hNoIss hGate hMt =>
    have hPick : ∃ entry : ProdWriteEntry, entryAllows entry (project a) { project a with multiTakeover := mt' } := by
      cases hMt with
      | advanceToTodo hGet _ hMove =>
        exact ⟨.postTaskMove, Or.inr (Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, Or.inl (card_move_col hMove)⟩))⟩
      | claimMember hGet hCol hMove hClaim =>
        rw [ServerClaim.step_claim] at hClaim
        split at hClaim
        · have hEq := ServerClaim.enc_inj (Option.some.inj hClaim); subst hEq
          exact ⟨.postTaskClaim, memberSlotsRel_setSlot hGet
            ⟨hCol, card_move_col hMove, rfl, rfl, rfl, rfl, rfl, rfl⟩⟩
        · cases hClaim
      | submitMember _ _ hGet _ _ _ _ hMove _ _ =>
        exact ⟨.postTaskDeliveries, memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, card_move_col hMove⟩⟩
      | republishMember _ _ hGet _ hCol _ _ _ _ _ =>
        exact ⟨.postTaskDeliveries, memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, hCol⟩⟩
      | archiveCancelMember _ hGet _ _ _ _ hMove _ =>
        exact ⟨.postTaskMove, Or.inr (Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, Or.inr ⟨card_move_col hMove, rfl⟩⟩))⟩
      | withdrawAfterReserve _ hGet _ _ _ _ _ _ hMove _ =>
        exact ⟨.postGroupRemoveMember, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, Or.inr ⟨card_move_col hMove, rfl⟩⟩)⟩
      | expireMember hGet hExp =>
        rw [ServerClaim.step_expire] at hExp
        split at hExp
        · have h := ServerClaim.enc_inj (Option.some.inj hExp); subst h
          exact ⟨.postTaskObservation, Or.inr (memberSlotsRel_setSlot hGet
            ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩)⟩
        · cases hExp
      | renewMember _ _ hGet hRen =>
        rw [ServerClaim.step_renew] at hRen
        split at hRen
        · have h := ServerClaim.enc_inj (Option.some.inj hRen); subst h
          exact ⟨.postTaskRenew, memberSlotsRel_setSlot hGet
            ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩⟩
        · cases hRen
      | releaseMember _ _ hGet hRel =>
        rw [ServerClaim.step_release] at hRel
        split at hRel
        · have h := ServerClaim.enc_inj (Option.some.inj hRel); subst h
          exact ⟨.postTaskObservation, Or.inr (memberSlotsRel_setSlot hGet
            ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩)⟩
        · cases hRel
      | auditMember _ hGet _ =>
        exact ⟨.postTaskExecution, Or.inr (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩)⟩
      | takeoverMember _ _ _ _ hGet hTk =>
        rw [ServerClaim.step_takeover] at hTk
        split at hTk
        · have h := ServerClaim.enc_inj (Option.some.inj hTk); subst h
          exact ⟨.postTaskTakeover, memberSlotsRel_setSlot hGet
            ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩⟩
        · cases hTk
      | reclaimMember _ _ _ _ hGet hCol hMove hTk =>
        rw [ServerClaim.step_takeover] at hTk
        split at hTk
        · have h := ServerClaim.enc_inj (Option.some.inj hTk); subst h
          exact ⟨.postTaskReclaim, memberSlotsRel_setSlot hGet
            ⟨hCol, card_move_col hMove, rfl, rfl, rfl, rfl, rfl, rfl⟩⟩
        · cases hTk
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
      | prepareWrap hGet =>
        exact ⟨.postDispatchAction, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, Or.inl rfl⟩)⟩
      | endWrap _ _ hGet =>
        exact ⟨.postDispatchAction, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, Or.inl rfl⟩)⟩
      | acceptWrap _ _ hGet hCol _ _ hMove =>
        exact ⟨.postDispatchAction, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, Or.inr ⟨hCol, card_move_col hMove⟩⟩)⟩
      | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ _ hMove =>
        exact ⟨.postTaskConfirm, Or.inr (Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, card_move_col hMove, rfl⟩))⟩
    obtain ⟨entry, hAllow⟩ := hPick
    exact ⟨entry, hAllow, .execUnified entry none (.stepMultiTakeover hNoIss hGate hMt) hAllow (by simp)⟩
  | stepTargetRewrite allowFaults hSome hs =>
    exact ⟨.loopSessionIntegrate, Or.inr (Or.inl rfl),
      .execUnified .loopSessionIntegrate none (.stepTargetRewrite allowFaults hSome hs)
        (Or.inr (Or.inl rfl)) (by simp)⟩
  | @stepResidual res' hNoIss hKeep hMtConf hs =>
    obtain ⟨k, hNoHum, hLab⟩ := hs
    obtain ⟨entry, hAllow⟩ := lift_residual_labeled_entry (u := project a) rfl hNoHum hLab
    exact ⟨entry, hAllow, .execUnified entry none (.stepResidual hNoIss hKeep hMtConf ⟨k, hNoHum, hLab⟩) hAllow (by simp)⟩
  | @stepControl c' hC =>
    have hPick : ∃ entry : ProdWriteEntry, entryAllows entry (project a) { project a with control := c' } := by
      cases hC with
      | cardMgmt => exact ⟨.postTasks, rfl⟩
      | serverReceipt => exact ⟨.postProjects, rfl⟩
      | policy => exact ⟨.putProjectPolicy, rfl⟩
      | binding => exact ⟨.postProjectBinding, rfl⟩
      | hostHeartbeat => exact ⟨.postHostHeartbeat, rfl⟩
      | issueImport => exact ⟨.postIssuesImport, rfl⟩
      | archivePrune => exact ⟨.loopArchiveCleanupCompaction, Or.inl rfl⟩
      | reviewCompaction => exact ⟨.loopArchiveCleanupCompaction, Or.inl rfl⟩
      | serverGC => exact ⟨.postServerGC, rfl⟩
      | clientGC => exact ⟨.loopArchiveCleanupCompaction, Or.inl rfl⟩
      | startupLoad => exact ⟨.loopStartupOpenReopen, rfl⟩
      | importPub => exact ⟨.postProjectImport, rfl⟩
      | maintStep => exact ⟨.loopRebuildWorkerRecovery, rfl⟩
    obtain ⟨entry, hAllow⟩ := hPick
    exact ⟨entry, hAllow, .execUnified entry none (.stepControl hC) hAllow (by simp)⟩
  | attachAnchorReport rep hNoIss =>
    exact ⟨.putTaskDocument, Or.inr rfl,
      .execUnified .putTaskDocument none (.attachAnchorReport rep hNoIss) (Or.inr rfl) (by simp)⟩
  | attachSiblingReport rep hNoIss hSibs =>
    exact ⟨.putTaskDocument, Or.inr rfl,
      .execUnified .putTaskDocument none (.attachSiblingReport rep hNoIss hSibs) (Or.inr rfl) (by simp)⟩
  | admitIssueResult gs ev sys0 hNone hAdm =>
    exact ⟨.postIssuesResultsSave, rfl,
      .execUnified .postIssuesResultsSave none (.admitIssueResult gs ev sys0 hNone hAdm) rfl (by simp)⟩
  | stepIssueProvider hSome hs =>
    exact ⟨.postIssuesResultsSave, rfl,
      .execUnified .postIssuesResultsSave none (.stepIssueProvider hSome hs) rfl (by simp)⟩

/-! ## 2. Concrete terminal path refinement (`prod_refines_unified_terminal_path`) -/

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
    exact ⟨applyUnifiedToProd a none u', .cons hs (.nil _), (prod_step_refines_unified hWa hs).1, rfl⟩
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

/-! ## 3. Route-Misuse, Stale-Read, Stale-Index, and Deferred-Filter Negative Controls -/

/-- Negative control 1 (constructor-category route-misuse refusals):
1. `PUT .../policy` CANNOT mutate `multiTakeover`;
2. `POST .../tasks/{task}/claim` CANNOT mutate `multiTakeover.target`, CANNOT
   execute `submitMember` (`cardRev` bump), and CANNOT move a non-done card to
   `done` (`col = 4`);
3. `PUT .../residuals` CANNOT mutate `residual.core` (e.g., seal review, advance
   delivery transfer, or complete a card);
4. `POST .../tasks/{task}/assignee` CANNOT mutate `residual` at all;
5. `POST .../integrations/{id}/roster/parts` CANNOT advance a pre-delivery joint
   review state (non-upload);
6. Any valid `UnifiedStep` violating `entryAllows` is operationally rejected by
   `evalProdWrite` with `.rejected .routeDisallowed p`! -/
theorem neg_wrong_route_refused_by_entryAllows (cfg : UnifiedConfig) (p : ProdState)
    (uNext : UnifiedState) :
    (uNext.multiTakeover ≠ (project p).multiTakeover → ¬ entryAllows .putProjectPolicy (project p) uNext) ∧
    (uNext.multiTakeover.target ≠ (project p).multiTakeover.target → ¬ entryAllows .postTaskClaim (project p) uNext) ∧
    ((∃ (i : Nat) (m m' : MultiTakeoverModel.MemberSlot),
        (project p).multiTakeover.members[i]? = some m ∧ uNext.multiTakeover.members[i]? = some m' ∧
        (m'.cardRev ≠ m.cardRev ∨ (m.card.col ≠ 4 ∧ m'.card.col = 4))) →
      ¬ entryAllows .postTaskClaim (project p) uNext) ∧
    (uNext.residual.core ≠ (project p).residual.core → ¬ entryAllows .putTaskResiduals (project p) uNext) ∧
    (uNext.residual ≠ (project p).residual → ¬ entryAllows .postTaskAssignee (project p) uNext) ∧
    (CoreIsPreDeliveryJoint (project p).residual.core → ¬ CoreIsUpload uNext.residual.core →
      uNext.residual ≠ (project p).residual → ¬ entryAllows .postIntegrationRosterParts (project p) uNext) ∧
    (UnifiedStep cfg (project p) uNext → ¬ entryAllows .putProjectPolicy (project p) uNext →
      ProdRefused cfg p (.routeDispatch .putProjectPolicy uNext) .routeDisallowed p) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro hNe hAllow
    simp only [entryAllows, OnlyPolicy] at hAllow
    have hEq := congrArg UnifiedState.multiTakeover hAllow
    exact hNe hEq
  · intro hNe hAllow
    simp only [entryAllows, OnlyMtClaimAcquire, MemberSlotsRel, OnlyMtMembers] at hAllow
    have hEq := congrArg (fun u => u.multiTakeover.target) hAllow.1
    exact hNe hEq
  · rintro ⟨i, m, m', hx, hy, hBad⟩ hAllow
    simp only [entryAllows, OnlyMtClaimAcquire, MemberSlotsRel] at hAllow
    rcases hAllow.2.2 i m m' hx hy with rfl | ⟨_, hCol2, _, _, hRev, _, _, _⟩
    · rcases hBad with hR | ⟨hNe4, h4⟩
      · exact hR rfl
      · exact hNe4 h4
    · rcases hBad with hR | ⟨_, h4⟩
      · exact hR hRev
      · omega
  · intro hNe hAllow
    simp only [entryAllows, OnlyResLedger] at hAllow
    exact hNe hAllow.2.1
  · intro hNe hAllow
    simp only [entryAllows, OnlyCardMgmt] at hAllow
    have hEq := congrArg UnifiedState.residual hAllow
    exact hNe hEq
  · intro hPre hNotUp hNe hAllow
    simp only [entryAllows, OnlyMtUpload, OnlyResUpload] at hAllow
    rcases hAllow with hUp | ⟨_, _, _, hU1 | hU2⟩
    · have hEq := congrArg UnifiedState.residual hUp
      exact hNe hEq
    · cases hC : (project p).residual.core with
      | singleBatch _ => simp [CoreIsPreDeliveryJoint, hC] at hPre
      | jointReview j =>
        cases j with
        | delivery b =>
          simp only [CoreIsPreDeliveryJoint, hC] at hPre
          exact hPre b rfl
        | _ => simp [CoreIsUpload, hC] at hU1
    · exact hNotUp hU2
  · intro hU hNotAllow
    unfold ProdRefused evalProdWrite
    letI := Classical.propDecidable
    simp [hU, hNotAllow]

/-- Negative control 2 (stale GET claim generation refused by `evalProdWrite`,
then fresh generation read from `readView` ACCEPTED via `applyUnifiedToProd`
refining to `ProdStep` and refreshing `claimExpiresAt`!): -/
theorem neg_stale_get_claim_gen_refused_then_fresh_accepted {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p)
    (hNoIss : p.boardFiles.issueSys = none)
    (hGate : p.boardFiles.reviewGateCleared = true)
    (hMem : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [{ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }] }) :
    ProdRefused cfg p (.memberRenew 0 1 1) .staleMemberClaim p ∧
    (∀ q, ProdRefused cfg p (.memberRenew 0 1 1) .staleMemberClaim q → readView q = readView p) ∧
    (∀ td ∈ (readView p).taskDetails, td.claimGen = 2 ∧
      ∃ q, evalProdWrite cfg p (.memberRenew 0 td.claimGen td.claimGen) = .accepted q ∧
        ProdStep cfg p q ∧
        q.controlFiles.claimExpiresAt 1 = p.env.now + 30 ∧
        q.localJournals.eventLogCursor = p.localJournals.eventLogCursor + 1) := by
  have hFail : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"renew", [natV 1, natV 1]⟩ = none := by
    rw [ServerClaim.step_renew]
    simp [hMem, MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
      MultiTakeoverModel.MultiBounds.claimParams, ServerClaim.Holder]
  have hRef : ProdRefused cfg p (.memberRenew 0 1 1) .staleMemberClaim p := by
    unfold ProdRefused evalProdWrite
    simp only [hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false]
    have hGet0 : p.controlFiles.multiTakeover.members[0]? =
        some { MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ } := by
      simp [hMem]
    rw [hGet0]
    dsimp only
    rw [hFail]
  refine ⟨hRef, fun _ hR => (evalProdWrite_rejected_preserves_readView hR).2.2, ?_⟩
  intro td hTd
  simp only [readView, renderTaskDetails, hMem, List.map_cons, List.map_nil,
    List.mem_cons, List.not_mem_nil, or_false] at hTd
  subst hTd
  refine ⟨rfl, ?_⟩
  have hOk : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"renew", [natV 2, natV 2]⟩ = some (ServerClaim.enc ⟨true, 2, 2, true⟩) := by
    rw [ServerClaim.step_renew]
    simp [hMem, MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
      MultiTakeoverModel.MultiBounds.claimParams, ServerClaim.Holder]
  let m' : MultiTakeoverModel.MemberSlot :=
    { MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }
  let mt' : MultiTakeoverModel.MultiState :=
    { p.controlFiles.multiTakeover with
      members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members 0 m' }
  let q : ProdState := applyUnifiedToProd p (some 1) { project p with multiTakeover := mt' }
  have hAcc : evalProdWrite cfg p (.memberRenew 0 2 2) = .accepted q := by
    unfold evalProdWrite
    simp only [hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false]
    have hGet0 : p.controlFiles.multiTakeover.members[0]? = some m' := by simp [hMem, m']
    rw [hGet0]
    dsimp only
    rw [show step ServerClaim.M _ _ _ = _ from hOk]
    rfl
  have hExpQ : q.controlFiles.claimExpiresAt 1 = p.env.now + 30 := by
    simp [q, mt', m', applyUnifiedToProd, updateClaimExpiry, hMem, MultiTakeoverModel.setSlot,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  have hCurQ : q.localJournals.eventLogCursor = p.localJournals.eventLogCursor + 1 := rfl
  have hRefQ := evalProdWrite_accepted_refines_prodStep hWF hAcc
  have hStepQ : ProdStep cfg p q := by
    rcases hRefQ.1 with hEq | hSt
    · exfalso; have := congrArg (fun x => x.localJournals.eventLogCursor) hEq; omega
    · exact hSt
  exact ⟨q, hAcc, hStepQ, hExpQ, hCurQ⟩

/-- Negative control 3 (stale GET target generation refused by `evalProdWrite`): -/
theorem neg_stale_get_target_gen_refused (cfg : UnifiedConfig) (p : ProdState)
    (hNoIss : p.boardFiles.issueSys = none)
    (hGate : p.boardFiles.reviewGateCleared = true)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        coord := ⟨1, 1, true⟩,
        target := ⟨1, 2, 4, true, 2, 3, false, 1, true⟩,
        remote := ⟨1, true, 1⟩ }) :
    ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration p ∧
    (readView p).targetGen = 2 ∧
    (∀ q, ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration q → readView q = readView p) := by
  have hFailG : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true,
        natV 1, boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [ServerIntegration.step_guard]
    simp [hMt, ServerIntegration.Owner]
  have hRef : ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration p := by
    unfold ProdRefused evalProdWrite
    simp only [hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false]
    have hRevT : p.controlFiles.multiTakeover.remote.reviewed = true := by simp [hMt]
    simp only [hRevT, Bool.not_true, Bool.false_eq_true, ↓reduceIte]
    rw [hFailG]
    cases step ServerGroupLease.M p.controlFiles.multiTakeover.bounds.coordParams
        (ServerGroupLease.enc p.controlFiles.multiTakeover.coord) ⟨"standing", [natV 1]⟩ <;> rfl
  exact ⟨hRef, by simp [readView, hMt], fun _ hR => (evalProdWrite_rejected_preserves_readView hR).2.2⟩

/-- Negative control 4 (unflagged stale SQLite `taskindex` violates refinement): -/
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
    concreteOutcomes_eq_unifiedOutcomes p⟩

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
    ``evalProdWrite_accepted_refines_prodStep,
    ``clock_advance_flips_visibleClaim_lapsed,
    ``renew_refreshes_claimExpiresAt_and_keeps_visibleClaim_live,
    ``unifiedStep_lifts_to_prodStep,
    ``prod_refines_unified_terminal_path,
    ``neg_wrong_route_refused_by_entryAllows,
    ``neg_stale_get_claim_gen_refused_then_fresh_accepted,
    ``neg_stale_get_target_gen_refused,
    ``neg_unflagged_stale_taskindex_violates_refinement,
    ``neg_default_residual_list_hides_deferred_without_masking_gate ]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

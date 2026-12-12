import KanderFormal.Proofs.UnifiedWorkflowProgress

/-! End-to-end non-empty 4-member witness (`unified_rework_residual_takeover_to_issue_witness`
exercising real single-state `u.residual.core` review clearance + 2 consecutive
lapsed target lease takeovers + mid-push withdrawal + atomic residual gate +
`IssueProviderProgress`), cross-subsystem negative controls, and the `audited`
theorem list for `formal/Audit.lean`. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## Concrete non-empty end-to-end witness across ALL subsystems -/

private def defaultParams : Params := fun _ => 16

private def witnessImportIntent : ImportPublicationRecovery.IntentRecord :=
  ⟨.schema2, .valid 1, .valid 0, .valid 0, .valid 1, true, true⟩

private def witnessMaintJournal : JournalPrefix.Journal Nat :=
  ⟨[], [], [], "op-unified"⟩

private def witnessMaintLayout : JournalDisk.Layout witnessMaintJournal where
  file := Fin.elim0
  create := Fin.elim0
  move := Fin.elim0
  doc := Fin.elim0
  key := Fin.elim0
  index := fun _ => none
  lookup := fun i => Fin.elim0 i
  named := fun _ i => Fin.elim0 i

private def witnessMaintD0 : JournalDisk.Storage Nat :=
  ⟨fun _ => none, fun _ => none, false⟩

private def witnessMaintMigSpec : FormMigration.MigrationPathSpec :=
  ⟨true, true, true, true, true, true⟩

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
  maintJournal := witnessMaintJournal
  maintLayout := witnessMaintLayout
  maintD0 := witnessMaintD0
  maintMigSpec := witnessMaintMigSpec
  maintBefore := ['a']
  maintAfter := ['b']
  maintOpID := "op-unified"
  maintModTime := 100
  maintLegacy := false
  maintStaged := false
  maintHistory0 := []
  maintMode := true
  maintActiveCards := false
  maintRetention := 1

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
  dynReopenDoneAnchor := fun _ => none
  targetRewriteTCB := witnessRewriteTCB
  targetRewriteBounds := witnessRewriteBounds
  issueParams := defaultParams
  issueAuthor := 1
  issueBody := "Verified unified delivery summary"

private def witnessPlan : ReviewBatchDispositions.Plan := ⟨true, 1, [true, false], [true, false]⟩

private def witnessBatch : ReviewBatchClosure.Batch :=
  ⟨"b1", "p1", "", "0000000000000000000000000000000000000000", "v2-rev1", 1,
   [1, 2, 3, 4], [(.pmqa, "required")], "en"⟩

private def witnessConclusions : ReviewCycle.Conclusions :=
  ⟨fun _ => "run-0", [⟨"run-0", "b1", .pmqa, true, some (fun _ => some "c1")⟩]⟩

private def witnessCompletedSlots : List ReviewBatchSchedule.Slot :=
  [.closed ⟨witnessBatch, true, witnessConclusions⟩]

private def witnessObSt : ReviewObligation.St :=
  { planned := true, bound := true, done := false, count := 1,
    has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun i => decide (i = 0),
    cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
    dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
    recRoles := fun _ => false, recFloor := 0, recReleased := false }

private def witnessSealWindow : ReviewBatchClosure.SealWindow :=
  ⟨1, 1, [1, 2, 3, 4], fun id => id == 3, fun _ => witnessObSt, [],
   [⟨1, true, false⟩, ⟨2, true, false⟩, ⟨3, false, true⟩, ⟨4, true, false⟩], true⟩

private def witnessDelivSnap : ReviewedDelivery.DeliverySnapshot :=
  JointReviewProgress.snapshotFromRecord ⟨1, "exec-1", 1, 1, "v2-rev1"⟩ []

private def witnessSourceRows4 : List ReviewedDelivery.SourceRow :=
  [ ⟨⟨1, 1, 1⟩, .inr witnessDelivSnap⟩,
    ⟨⟨2, 1, 1⟩, .inr witnessDelivSnap⟩,
    ⟨⟨3, 1, 0⟩, .inl WorkflowRecords.authorized⟩,
    ⟨⟨4, 1, 1⟩, .inr witnessDelivSnap⟩ ]

private def witnessPages4 : List JointReviewProgress.DeliveryUploadPage :=
  [⟨[⟨⟨1, 1, 1⟩, "v2-rev1", .deliver⟩,
     ⟨⟨2, 1, 1⟩, "v2-rev1", .deliver⟩,
     ⟨⟨3, 1, 0⟩, "", .cancel⟩,
     ⟨⟨4, 1, 1⟩, "v2-rev1", .deliver⟩], [], by decide⟩]

private def witnessObs4 : ReviewedDelivery.Observation :=
  ⟨"v2-rev1", fun _ => 1, fun id => if id == 3 then 0 else 1⟩

private def witnessReviewFlowSealed : JointReviewProgress.JointState :=
  .sealed witnessPlan witnessCompletedSlots witnessPlan.state witnessSealWindow
    (fun _ => "c1") (fun _ => none) witnessSourceRows4 []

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
  ⟨.jointReview witnessReviewFlowSealed, witnessResSlots4, witnessResLedger4⟩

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
  refine ⟨by decide, by decide, trivial, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro i sl hi
    match i with
    | 0 | 1 | 2 | 3 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp [witnessResInit4, witnessResLedger4, witnessReviewFlowSealed, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal]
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
      simp [witnessResInit4, witnessReviewFlowSealed, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal]
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi
  · intro i sl hi
    match i with
    | 0 | 1 | 3 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp [witnessResInit4, witnessReviewFlowSealed, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal]
    | 2 =>
      simp [witnessResInit4, witnessResSlots4] at hi; subst hi
      simp only [witnessResInit4, witnessReviewFlowSealed, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal,
        List.map_cons, List.getElem?_cons_succ, List.getElem?_cons_zero]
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
      simp [witnessResInit4, witnessReviewFlowSealed, ResidualProgress.wrapExecConsistent]
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi
  · intro i sl hi hg
    match i with
    | 0 | 1 | 2 | 3 => simp [witnessResInit4, witnessResSlots4] at hi; subst hi; simp at hg
    | _ + 4 => simp [witnessResInit4, witnessResSlots4] at hi

private theorem witness_reserve_ok :
    ReviewedDelivery.reserve witnessPlan witnessPlan.state
      (ReviewedDelivery.recordedWindow witnessSealWindow witnessCompletedSlots.reverse (fun _ => "c1"))
      witnessObs4 witnessCompletedSlots.reverse witnessSourceRows4 =
      GroupPushRecovery.record .reserved := by
  decide

/-- Non-empty end-to-end witness unifying ALL subsystems on the SINGLE
authoritative `u.residual.core` review+residual state:
1. Starts from `witnessInitialUnified` with `reviewGateCleared = false` and
   `residual.core = .jointReview witnessReviewFlowSealed`;
2. Executes `JointStep.prepareDelivery` → `UnifiedStep.clearReviewGate` (on
   that exact `u.residual.core`!) → `JointStep.reserveDirect` → atomic 4-slot
   `ResidualProgressWrap.finish_transfer_from_consistent` with ZERO human triage;
3. Executes the upgraded 4-member `MultiTakeoverProgress.multi_takeover_four_member_witness`
   (2 consecutive lapsed target lease takeovers `1→2→3` + final `gen 4`, mid-push
   `withdrawAfterReserve` on member #3, 3-way concurrent Git CAS race with
   `remote.ref = 1, remote.advances = 1`, immutable `committedExecs 3` & `4`,
   and withdrawn member zero receipt + excluded from every `committedExecs`);
4. Admits directly via `admitFromUnified` (excluding withdrawn `.cancel`
   sibling 3 so `workSet = some (workSetOf ⟨anchor, [sib2, sib4]⟩)`) and
   drives `IssueProviderProgress` to durable committed issue publication! -/
theorem unified_rework_residual_takeover_to_issue_witness :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified v ∧
      UnifiedInv witnessUnifiedConfig v ∧
      unifiedOutcomes v = some MultiTakeoverProgress.goals4 ∧
      3 ≤ v.multiTakeover.coord.gen ∧
      4 ≤ v.multiTakeover.target.gen ∧
      (v.multiTakeover.committedExecs 3).isSome ∧
      (v.multiTakeover.committedExecs 4).isSome ∧
      v.multiTakeover.remote.ref = 1 ∧
      v.multiTakeover.remote.advances = 1 ∧
      v.issueSys = some sysEnd ∧
      IssueProviderModel.satisfies .publishedOnly sysEnd ∧
      IssueProviderModel.durableReadBack witnessUnifiedConfig.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ ∧
      sysEnd.workSet = some (IssueProviderJoint.workSetOf ⟨witnessAnchor, [witnessSib2, witnessSib4]⟩) := by
  have hInv0 : UnifiedInv witnessUnifiedConfig witnessInitialUnified := {
    multiInv := MultiTakeoverProgress.initialState_inv _ _ _
    reviewPubInv := initialPub_inv _
    preDispatchGoals := fun _ h => by simp [witnessInitialUnified] at h
    dynStrayInv := fun _ h => by simp [witnessInitialUnified] at h
    dynReopenInv := fun _ h => by simp [witnessInitialUnified] at h
    targetRewriteInv := fun _ h => by simp [witnessInitialUnified] at h
    reviewSealedRequiresCleared := fun h => by simp [witnessInitialUnified, MultiTakeoverModel.initialState] at h
    reviewClearedValid := fun h => by simp [witnessInitialUnified] at h
    residualCons := witnessResInit4_consistent
    goalsSyncResidual := by decide
    startOrderInv := StartOrderWorkerProgress.init_joint_inv _
    workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _
    controlInv := initialControlPlane_inv _ _ _
    issueValid := fun _ h => by simp [witnessInitialUnified] at h
  }
  -- Step 1: single-state `u.residual.core` `.sealed → .deliveryReady → clearReviewGate → .delivery (.transfer ...)`
  let jReady : JointReviewProgress.JointState :=
    .deliveryReady witnessPlan witnessCompletedSlots witnessPlan.state witnessSealWindow
      (fun _ => "c1") (fun _ => none) witnessSourceRows4 witnessPages4
  have hPrepDeliv : JointReviewProgress.JointStep witnessReviewFlowSealed jReady :=
    .prepareDelivery witnessPages4
  have hResDirect : JointReviewProgress.JointStep jReady
      (.delivery (.transfer (witnessSourceRows4.map ReviewedDelivery.SourceRow.goal) GroupPushRecovery.start)) :=
    .reserveDirect witnessObs4 (by unfold WorkflowProgress.fits; decide) (by decide)
      (by intro _ _ _ _ _ h; cases h) witness_reserve_ok (by decide)
  let u1 : UnifiedState := { witnessInitialUnified with
    residual := ⟨.jointReview jReady, witnessResSlots4, witnessResLedger4⟩ }
  have hS1 : UnifiedStep witnessUnifiedConfig witnessInitialUnified u1 :=
    .stepResidual rfl (fun h => by cases h) (fun hIn => False.elim hIn)
      ⟨.joint, rfl, .stepJointPreDelivery (fun _ h => by cases h) hPrepDeliv⟩
  let u2 : UnifiedState := { u1 with reviewGateCleared := true }
  have hS2 : UnifiedStep witnessUnifiedConfig u1 u2 := .clearReviewGate rfl trivial
  let u3 : UnifiedState := { u2 with
    residual := ⟨.jointReview (.delivery (.transfer MultiTakeoverProgress.goals4 GroupPushRecovery.start)),
      witnessResSlots4, witnessResLedger4⟩ }
  have hS3 : UnifiedStep witnessUnifiedConfig u2 u3 :=
    .stepResidual rfl (fun _ => trivial) (fun hIn => False.elim hIn)
      ⟨.joint, rfl, .stepJointPreDelivery (fun _ h => by dsimp [jReady] at h; cases h) hResDirect⟩
  -- Step 2: upgraded 4-member multi-takeover witness BEFORE residual wrap-up/done (`PMQA-002` causal order!)
  obtain ⟨_, _, _, _, mtEnd, p1, p2a, p2b, p2c, p3, _, _, _, _, _, hMtOut, hC3, hT4, hCom3, hCom4, hRef1, hAdv1, _, _, _⟩ :=
    MultiTakeoverProgress.multi_takeover_four_member_witness
  let pMt := p1.append (p2a.append (p2b.append (p2c.append p3)))
  let u4 : UnifiedState := { u3 with multiTakeover := mtEnd }
  have pMtLift : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u3 u4 :=
    lift_multiTakeover_path rfl rfl pMt
  have hMtConf4 : MultiTakeoverDeliveryConfirmed u4.multiTakeover :=
    multi_takeover_confirmed_of_outcomes pMt hMtOut
  have hInv4 := (unified_safety_invariants (.cons hS1 (.cons hS2 (.cons hS3 pMtLift))) hInv0).1
  -- Step 3: NOW unlocked by `MultiTakeoverDeliveryConfirmed u4.multiTakeover`, run atomic 4-slot residual completion gate!
  let oracle : ResidualProgress.ExecAuthOracle := fun tid r e => some ⟨tid, ⟨r, e⟩, true, true⟩
  obtain ⟨resEnd, pRes, hResOut⟩ :=
    ResidualProgressWrap.finish_transfer_from_consistent true oracle MultiTakeoverProgress.goals4
      GroupPushRecovery.start witnessResSlots4 witnessResLedger4 hInv4.residualCons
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
  let u5 : UnifiedState := { u4 with residual := resEnd }
  have pResLift : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u4 u5 :=
    lift_residual_path rfl (fun _ => trivial) hMtConf4 pRes
  -- Step 4: verify unifiedOutcomes u5 = some goals4, admitFromUnified, and publish issue!
  have pTo5 : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified u5 :=
    .cons hS1 (.cons hS2 (.cons hS3 (pMtLift.append pResLift)))
  have hInv5 := (unified_safety_invariants pTo5 hInv0).1
  have hGoals4Mt : MultiTakeoverModel.goals mtEnd = MultiTakeoverProgress.goals4 := by
    have hEq := (MultiTakeoverProgress.multi_takeover_preserves_intent pMt).1.symm
    have hI : MultiTakeoverModel.goals (MultiTakeoverModel.initialState
        MultiTakeoverProgress.witnessBounds MultiTakeoverProgress.goals4 1) =
        MultiTakeoverProgress.goals4 := by decide
    exact hEq.trans hI
  have hGoals4Res : resEnd.slots.map ResidualProgress.MemberSlot.goal = MultiTakeoverProgress.goals4 := by
    simpa [u5, u4, hGoals4Mt] using hInv5.goalsSyncResidual
  have hResPres := ResidualProgressInvariant.consistent_path (noHuman_to_residualUnified pRes) hInv4.residualCons
  have hExpEq : resEnd.slots.map ResidualProgress.expectedTerminalOfSlot =
      witnessResSlots4.map ResidualProgress.expectedTerminalOfSlot :=
    ResidualProgressWrap.map_expectedTerminal_eq (by rw [hGoals4Res]; rfl) hResPres.2.2.2.1
  have hOut5 : unifiedOutcomes u5 = some MultiTakeoverProgress.goals4 := by
    unfold unifiedOutcomes
    simp only [u5, u4, u3, u2, ↓reduceIte, hMtOut, hResOut, hGoals4Res, hExpEq, beq_self_eq_true, Bool.and_self]
  let gsTail : List WorkflowProgress.Goal := [.deliver, .cancel, .deliver]
  let ev : IssueProviderJoint.GroupWorkEvidence := ⟨witnessAnchor, [witnessSib2, witnessSib4]⟩
  let sys0 := IssueProviderModel.initForWork (1 + 2) (some (IssueProviderJoint.workSetOf ev))
  have hReady : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gsTail.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hAdm : admitFromUnified gsTail u5 ev = some sys0 := by
    unfold admitFromUnified
    rw [hOut5]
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
    have hAncEq : u5.anchorEvidence = witnessAnchor := rfl
    have hSibEq : u5.siblingEvidences = [witnessSib2, witnessSib3Cancel, witnessSib4] := rfl
    simp only [hAncEq, hSibEq, hDeliv, ev, sys0, hRep, hAll]
    have hWA' : IssueAssessment.accepts "workAdmission"
        [witnessAnchor.boundToIssue, decide (witnessAnchor.anchorTaskID = witnessAnchor.taskID), true] = true := hWA
    simp [hWA', gsTail]
  let u6 : UnifiedState := { u5 with issueSys := some sys0 }
  have hStepAdm : UnifiedStep witnessUnifiedConfig u5 u6 := .admitIssueResult gsTail ev sys0 rfl hAdm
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
  let v : UnifiedState := { u6 with issueSys := some sysEnd }
  have pFull : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified v :=
    pTo5.append (.cons hStepAdm (lift_issueClient_path rfl pIss))
  have hInvV := (unified_safety_invariants pFull hInv0).1
  exact ⟨v, sysEnd, pFull, hInvV, hOut5, hC3, hT4, hCom3, hCom4, hRef1, hAdv1, rfl, hSat, hRB, hWsEnd⟩

/-! ## Direct Cross-Subsystem Negative Controls (on single `u.residual.core`!) -/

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

/-- Negative control 2: an unclosed scheduled review batch in `u.residual.core`
blocks `clearReviewGate` AND prevents `multiTakeover` from sealing review in
ANY `UnifiedStep`. -/
theorem neg_unclosed_review_batch_blocks_delivery
    (cfg : UnifiedConfig) (u : UnifiedState)
    (plan : ReviewBatchDispositions.Plan) (completed : List ReviewBatchSchedule.Slot)
    (rem : List ReviewBatchSchedule.Action) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (pubD : Nat → Option JointReviewProgress.PublishedDeliveryRecord)
    (rows : List ReviewedDelivery.SourceRow)
    (hSched : u.residual.core = .jointReview (.schedule plan completed rem source cycle pubD rows))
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

/-- Negative control 3: a Wave 0 prepared-but-unaccepted fix dispatch in
`u.residual.core` (`dp.ph = 1`) blocks `clearReviewGate` AND prevents
`multiTakeover` from sealing review in ANY `UnifiedStep`. -/
theorem neg_unaccepted_fix_dispatch_blocks_clear_and_delivery
    (cfg : UnifiedConfig) (u : UnifiedState)
    (plan : ReviewBatchDispositions.Plan) (completed : List ReviewBatchSchedule.Slot)
    (later : List ReviewBatchSchedule.Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : ReviewCopyProgress.Copies)
    (chain : List ReviewConclusion.Node) (source : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (execs : JointReviewProgress.ReworkExecState)
    (rows : List ReviewedDelivery.SourceRow) (pending : List JointReviewProgress.CycleChange)
    (memberID : Nat) (_hPrep : (execs.dispatch memberID).ph = 1)
    (hRew : u.residual.core = .jointReview (.rework plan completed later active origs copies chain source cycle execs rows pending))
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
in `u.residual.core = .jointReview (.rework ...)`) blocks `clearReviewGate` AND
blocks `acceptFixDispatch` at the `Dispatch` kernel level. -/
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
    (hRew : u.residual.core = .jointReview (.rework plan completed later active origs copies chain source cycle execs rows pending))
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
        remote := ⟨1, true, 1, some 1, [], []⟩ }) :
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

/-- Negative control 8 (`PMQA-002`): once `u.residual.core` enters `.delivery`,
attempting ANY `UnifiedStep.stepResidual` (including wrap-up or `done`) BEFORE
`MultiTakeover` confirms delivery (`committedExecs` empty) is strictly REFUSED! -/
theorem neg_unconfirmed_multi_takeover_blocks_residual_done
    (cfg : UnifiedConfig) (u : UnifiedState)
    (hIn : InDeliveryCore u.residual.core)
    (hDelivMem : ∃ m ∈ u.multiTakeover.members, m.goal = .deliver)
    (hNoComm : ∀ g, u.multiTakeover.committedExecs g = none) :
    ∀ res', u.residual ≠ res' → ¬ UnifiedStep cfg u { u with residual := res' } := by
  intro res' hNe hStep
  generalize hv : ({ u with residual := res' } : UnifiedState) = v at hStep
  cases hStep with
  | stepResidual _ _ hMtConf _ =>
    obtain ⟨m, hm, hDel⟩ := hDelivMem
    obtain ⟨rg, ce, hCe, _⟩ := (hMtConf hIn).1 m hm hDel
    rw [hNoComm rg] at hCe
    cases hCe
  | _ =>
    have hEq : res' = u.residual := congrArg UnifiedState.residual hv
    exact hNe hEq.symm

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``initialControlPlane_inv,
    ``controlPlaneInv_maint_converges,
    ``unifiedStep_startup_publish_protects_leases,
    ``reviewPubStep_preserves_inv,
    ``preExistingStep_preserves_goals,
    ``admitFromUnified_equiv_admitFromBoard,
    ``initForWork_ws_inv,
    ``controlPlaneStep_preserves_inv,
    ``unified_step_preserves_inv,
    ``unified_safety_invariants,
    ``multi_takeover_confirmed_of_outcomes,
    ``split_joint_path_with_review_gate,
    ``unified_rework_residual_to_issue_outcome,
    ``unified_workflow_progress,
    ``unified_rework_residual_takeover_to_issue_witness,
    ``neg_missing_residual_blocks_done_and_issue,
    ``neg_unclosed_review_batch_blocks_delivery,
    ``neg_unaccepted_fix_dispatch_blocks_clear_and_delivery,
    ``neg_expired_fix_dispatch_blocks_clear_and_delivery,
    ``neg_stale_generation_blocks_unified_write_and_confirm,
    ``neg_missing_large_report_blocks_admitFromUnified,
    ``neg_cross_group_evidence_blocks_admitFromUnified,
    ``neg_unconfirmed_multi_takeover_blocks_residual_done ]

end KanderFormal.Proofs.UnifiedWorkflow

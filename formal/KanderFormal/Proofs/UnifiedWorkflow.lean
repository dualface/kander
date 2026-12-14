import KanderFormal.Proofs.UnifiedWorkflowOrderBinding
import KanderFormal.Proofs.UnifiedWorkflowNegatives
import KanderFormal.Proofs.UnifiedWorkflowOrderBinding
import KanderFormal.Proofs.UnifiedWorkflowOrderGuards
import KanderFormal.Proofs.UnifiedWorkflowProgress
import KanderFormal.Proofs.MultiTakeoverRefusals
import KanderFormal.Proofs.UnifiedWorkflowReworkWitness
import KanderFormal.Proofs.UnifiedWorkflowResidualWitness
import KanderFormal.Proofs.UnifiedWorkflowDeliveryWitness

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
  serverGCRoster := defaultParams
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

private def witnessRewriteBounds : TargetRewriteProgress.Bounds :=
  ⟨8, 8, 8, 8, 8, 16, 8, by decide, by decide, by decide, by decide⟩

def witnessUnifiedConfig : UnifiedConfig where
  stopVerified := fun id gen rev ledger ticket =>
    id = 2 ∧ gen = 1 ∧ rev = 2 ∧ ledger = Prefix.pendingRecord.ledger ∧
    ticket = ⟨2,1,2,"Executor stopped",true,true⟩
  control := witnessControlParams
  startOrderParams := defaultParams
  startOrderAuth := ⟨true, true⟩
  takeoverPermit := some ⟨rfl⟩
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

open Rework

set_option maxHeartbeats 3000000
set_option maxRecDepth 4096

private def witnessResInit4 : ResidualProgress.UnifiedState :=
  ⟨.jointReview Rework.initial, Ledger.slots, Ledger.emptyLedger⟩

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
      simp [witnessResInit4, Ledger.slots] at hi; subst hi
      simp [Ledger.active, Ledger.archived, witnessResInit4, Ledger.emptyLedger, Rework.initial, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal]
    | _ + 4 => simp [witnessResInit4, Ledger.slots] at hi
  · intro sl hsl
    simp only [witnessResInit4, Ledger.slots, List.mem_cons, List.not_mem_nil, or_false] at hsl
    rcases hsl with rfl | rfl | rfl | rfl <;>
      simp [witnessResInit4, ResidualLedgerModel.cardOrInit, ResidualLedgerModel.initCard,
        Ledger.emptyLedger, ResidualLedgerModel.uint64Limit]
  · intro i sl hi
    match i with
    | 0 | 1 | 2 | 3 =>
      simp [witnessResInit4, Ledger.slots] at hi; subst hi
      simp [Ledger.active, Ledger.archived, witnessResInit4, Rework.initial, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal]
    | _ + 4 => simp [witnessResInit4, Ledger.slots] at hi
  · intro i sl hi
    match i with
    | 0 | 1 | 3 =>
      simp [witnessResInit4, Ledger.slots] at hi; subst hi
      simp [Ledger.active, witnessResInit4, Rework.initial, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal]
    | 2 =>
      simp [witnessResInit4, Ledger.slots] at hi; subst hi
      simp only [witnessResInit4, Rework.initial, witnessSourceRows4,
        ResidualProgress.memberColOfCore, JointReviewProgress.goals, ReviewedDelivery.SourceRow.goal,
        List.map_cons, List.getElem?_cons_succ, List.getElem?_cons_zero]
      exact ⟨(fun h => by cases h), fun _ =>
        ⟨fun _ => ⟨⟨WorkflowRecords.authorized, "dec-cancel-3"⟩,
          ⟨"withdrawn by user", "dec-cancel-3", .authorized⟩,
          rfl, rfl, by decide, rfl, by decide⟩,
         fun _ => trivial⟩⟩
    | _ + 4 => simp [witnessResInit4, Ledger.slots] at hi
  · intro i sl hi
    match i with
    | 0 | 1 | 2 | 3 =>
      simp [witnessResInit4, Ledger.slots] at hi; subst hi
      simp [Ledger.active, Ledger.archived, witnessResInit4, Rework.initial, ResidualProgress.wrapExecConsistent]
    | _ + 4 => simp [witnessResInit4, Ledger.slots] at hi
  · intro i sl hi hg
    match i with
    | 0 | 1 | 2 | 3 => simp [witnessResInit4, Ledger.slots] at hi; subst hi; simp [Ledger.active, Ledger.archived] at hg
    | _ + 4 => simp [witnessResInit4, Ledger.slots] at hi

theorem witnessInitialUnified_inv : UnifiedInv witnessUnifiedConfig witnessInitialUnified := {
    multiInv := MultiTakeoverProgress.initialState_inv _ _ _
    reviewPubInv := initialPub_inv _
    preDispatchGoals := fun _ h => by simp [witnessInitialUnified] at h
    dynStrayInv := fun _ h => by simp [witnessInitialUnified] at h
    dynReopenInv := fun _ h => by simp [witnessInitialUnified] at h
    targetRewriteInv := fun _ h => by simp [witnessInitialUnified] at h
    reviewSealedRequiresCleared := fun h => by simp [witnessInitialUnified, MultiTakeoverModel.initialState] at h
    reviewClearedValid := fun h => by simp [witnessInitialUnified] at h
    residualCons := witnessResInit4_consistent
    idsSyncResidual := by decide
    goalsSyncResidual := by decide
    linkedInv := fun _ => StartOrderWorkerProgress.init_joint_inv _
    startOrderInv := StartOrderWorkerProgress.init_joint_inv _
    finiteRequests := .empty (fun _ => rfl)
    requestsValid := fun _ => .nil _
    workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _
    controlInv := initialControlPlane_inv _ _ _
    issueValid := fun _ h => by simp [witnessInitialUnified] at h
  }

private theorem witness_reserve_ok :
    ReviewedDelivery.reserve witnessPlan sealedState
      (ReviewedDelivery.recordedWindow witnessSealWindow witnessCompletedSlots.reverse (fun _ => "c1"))
      witnessObs4 witnessCompletedSlots.reverse witnessSourceRows4 =
      GroupPushRecovery.record .reserved := by
  decide

def served : UnifiedState :=
  { witnessInitialUnified with control := servingControlPlane witnessControlParams 0 (fun _ => 10) }

private theorem served_ready : WritesReady served.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

def reviewing (j : JointReviewProgress.JointState) : UnifiedState :=
  { served with residual := ⟨.jointReview j, Ledger.slots, Ledger.emptyLedger⟩ }

private theorem review_step {j k : JointReviewProgress.JointState}
    (p : JointReviewProgress.JointStep j k) (pre : ∀ b, j ≠ .delivery b) :
    UnifiedStep witnessUnifiedConfig (reviewing j) (reviewing k) :=
  .stepResidual rfl (fun h => by cases h)
    (fun h => by
      change InDeliveryCore (.jointReview j) at h
      cases j <;> first | contradiction | exact (pre _ rfl).elim)
    ⟨.joint, .stepJointPreDelivery pre p⟩ served_ready

theorem review_prefix :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) served (reviewing afterSeal) :=
  .cons (review_step Rework.publish (by intro _ h; cases h)) (
  .cons (review_step Rework.prepare (by intro _ h; cases h)) (
  .cons (review_step Rework.accept (by intro _ h; cases h)) (
  .cons (review_step Rework.submit_fix (by intro _ h; cases h)) (
  .cons (review_step Rework.advance_fix (by intro _ h; cases h)) (
  .cons (review_step Rework.followup (by intro _ h; cases h)) (
  .cons (review_step Rework.close_rework (by intro _ h; cases h)) (
  .cons (review_step Rework.close_batch (by intro _ h; cases h)) (
  .cons (review_step Rework.seal_plan (by intro _ h; cases h)) (
  .nil _)))))))))

private theorem no_done_before_records {a b : MultiTakeoverModel.MultiState}
    (path : WorkflowProgress.Path MultiTakeoverProgress.BeforeFinish a b)
    (start : ∀ m ∈ a.members, m.card.col ≠ 4) :
    ∀ m ∈ b.members, m.card.col ≠ 4 := by
  induction path with
  | nil => exact start
  | cons edge _ ih =>
    apply ih
    intro m hm done
    obtain ⟨old, mem, _, was⟩ := edge.2 m hm done
    exact start old mem was

/-- Execution from an open finding through a dispatched fix, follow-up review,
competing takeover pushes, author records, completion, both triage decisions
and durable publication for exactly the three delivered members. -/
theorem unified_rework_residual_takeover_to_issue_witness :
    ∃ (v : UnifiedState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified v ∧
      UnifiedInv witnessUnifiedConfig v ∧
      (∃ cut, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified cut ∧
        MultiTakeoverDeliveryConfirmed cut.multiTakeover ∧
        cut.residual.ledger.cards "t1" = none ∧
        (∀ t m, UnifiedStep witnessUnifiedConfig cut t → t.multiTakeover.members[0]? = some m →
          m.card.col ≠ 4) ∧
        ResidualLedgerModel.triageBatchStep cut.residual.ledger 2 "owner" "" true false false
          [Ledger.decision "t1"] = none) ∧
      (∃ closed, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified closed ∧
        UnifiedInv witnessUnifiedConfig closed ∧ closed.issueSys = none ∧
        closed.residual = Ledger.finished4 ∧ MultiTakeoverDeliveryConfirmed closed.multiTakeover ∧
        WritesReady closed.control) ∧
      (∃ partialCard, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified partialCard ∧
        (∃ c, partialCard.residual.ledger.cards "t1" = some c ∧ c.recorded = true) ∧
        partialCard.residual.ledger.cards "t2" = none ∧
        (∀ t m, UnifiedStep witnessUnifiedConfig partialCard t → t.multiTakeover.members[1]? = some m →
          m.card.col ≠ 4) ∧
        ¬UnifiedInv witnessUnifiedConfig {partialCard with residual := {partialCard.residual with
          slots := [Ledger.active "t2", Ledger.active "t1", Ledger.archived, Ledger.active "t4"]}}) ∧
      v.startOrder = StartOrderWorkerProgress.initJoint ∧
      v.workerReq = WorkerRequestProgress.initJoint ∧
      v.residual = Ledger.triaged ∧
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
  have hInv0 := witnessInitialUnified_inv
  have pServe : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified served :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have rd := served_ready
  let jReady : JointReviewProgress.JointState :=
    .deliveryReady witnessPlan witnessCompletedSlots sealedState witnessSealWindow
      (fun _ => "c1") (fun _ => none) witnessSourceRows4 witnessPages4
  have hPrepDeliv : JointReviewProgress.JointStep afterSeal jReady :=
    .prepareDelivery witnessPages4
  have hResDirect : JointReviewProgress.JointStep jReady
      (.delivery (.transfer (witnessSourceRows4.map ReviewedDelivery.SourceRow.goal) GroupPushRecovery.start)) :=
    .reserveDirect witnessObs4 (by unfold WorkflowProgress.fits; decide) (by decide)
      (by intro _ _ _ _ _ h; cases h) witness_reserve_ok (by decide)
  let u1 := reviewing jReady
  have hS1 : UnifiedStep witnessUnifiedConfig (reviewing afterSeal) u1 :=
    review_step hPrepDeliv (by intro _ h; cases h)
  let u2 : UnifiedState := { u1 with reviewGateCleared := true }
  have hS2 : UnifiedStep witnessUnifiedConfig u1 u2 := .clearReviewGate rfl trivial trivial rd
  let u3 : UnifiedState := { u2 with residual := Ledger.transfer }
  have hS3 : UnifiedStep witnessUnifiedConfig u2 u3 :=
    .stepResidual rfl (fun _ => trivial) (fun hIn => False.elim hIn)
      ⟨.joint, .stepJointPreDelivery (fun _ h => by dsimp [jReady] at h; cases h) hResDirect⟩ rd
  obtain ⟨mid, mtEnd, before, confirmed, finish, pMt, hMtOut, hC3, hT4, hCom3, hCom4, hRef1, hAdv1⟩ :=
    confirmed_then_finish
  let u4 : UnifiedState := { u3 with multiTakeover := mid }
  have pBefore : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u3 u4 :=
    lift_before_finish_path rfl rfl (.init (fun _ => rfl)) before rd
  let recorded := { u4 with residual := Ledger.recorded }
  have pRecords : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u4 recorded :=
    lift_residual_path rd rfl (fun _ => trivial) confirmed
      (Ledger.confirm_transfer.append Ledger.record_path)
  let delivered := { recorded with multiTakeover := mtEnd }
  have pFinish : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) recorded delivered :=
    lift_multiTakeover_path rfl rfl (.init (fun _ => rfl)) finish rd Ledger.all_recorded (by
      exact (show Ledger.recorded.slots.map ResidualProgress.MemberSlot.taskID =
        u3.multiTakeover.members.map memberKey by decide).trans
        (by
          have keys : ∀ {x y}, WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep x y →
              x.members.map memberKey = y.members.map memberKey := by
            intro x y p
            induction p with
            | nil => rfl
            | cons h _ ih => exact (step_keys h).trans ih
          exact keys (MultiTakeoverProgress.before_path before)))
  have hEnd := multi_takeover_confirmed_of_outcomes pMt hMtOut
  let closedCards := { delivered with residual := Ledger.finished4 }
  have pCards : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) delivered closedCards :=
    lift_residual_path rd rfl (fun _ => trivial) hEnd Ledger.finish_path
  let human := { closedCards with residual := Ledger.humanDone }
  have hHuman : UnifiedStep witnessUnifiedConfig closedCards human :=
    .stepResidual rfl (fun _ => trivial) (fun _ => hEnd) ⟨.decideHuman, Ledger.human_step⟩ rd
  let u5 := { human with residual := Ledger.triaged }
  have hLeader : UnifiedStep witnessUnifiedConfig human u5 :=
    .stepResidual rfl (fun _ => trivial) (fun _ => hEnd) ⟨.decideLeader, Ledger.leader_step⟩ rd
  have pTo5 : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified u5 :=
    (pServe.append review_prefix).append (.cons hS1 (.cons hS2 (.cons hS3
      (pBefore.append (pRecords.append (pFinish.append
        (pCards.append (.cons hHuman (.cons hLeader (.nil _))))))))))
  have hOut5 : unifiedOutcomes u5 = some MultiTakeoverProgress.goals4 := by
    unfold unifiedOutcomes
    simp only [u5, human, closedCards, delivered, recorded, u4, u3, u2, ↓reduceIte, hMtOut]
    rfl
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
  have hStepAdm : UnifiedStep witnessUnifiedConfig u5 u6 := .admitIssueResult gsTail ev sys0 rfl hAdm rd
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
    pTo5.append (.cons hStepAdm (lift_issueClient_path rd rfl pIss))
  have hInvV := (unified_safety_invariants pFull hInv0).1
  have pre : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified u4 :=
    (pServe.append review_prefix).append (.cons hS1 (.cons hS2 (.cons hS3 pBefore)))
  have early := no_done_before_records before (by
    intro m mem
    change m ∈ [MultiTakeoverModel.initSlot 1 .deliver, MultiTakeoverModel.initSlot 2 .deliver,
      MultiTakeoverModel.initSlot 3 .cancel, MultiTakeoverModel.initSlot 4 .deliver] at mem
    simp at mem
    rcases mem with rfl | rfl | rfl | rfl <;> decide)
  have refuses : ∀ t m, UnifiedStep witnessUnifiedConfig u4 t →
      t.multiTakeover.members[0]? = some m → m.card.col ≠ 4 := by
    intro t m ht hm
    apply missing_record_refuses_finish ht 0 m (Ledger.active "t1") hm (fun n hn _ => early n hn) rfl rfl
    rintro ⟨_, hc, _⟩
    cases hc
  let one := {u4 with residual := ⟨Ledger.waiting,Ledger.slots,Ledger.l1⟩}
  have pOne : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified one :=
    pre.append (lift_residual_path rd rfl (fun _ => trivial) confirmed
      (Ledger.confirm_transfer.append (.cons Ledger.record_first (.nil _))))
  have second : ∀ t m, UnifiedStep witnessUnifiedConfig one t →
      t.multiTakeover.members[1]? = some m → m.card.col ≠ 4 := by
    intro t m ht hm
    apply missing_record_refuses_finish ht 1 m (Ledger.active "t2") hm (fun n hn _ => early n hn) rfl rfl
    rintro ⟨_, hc, _⟩
    cases hc
  have swapped : ¬ UnifiedInv witnessUnifiedConfig {one with residual := {one.residual with
      slots := [Ledger.active "t2", Ledger.active "t1", Ledger.archived, Ledger.active "t4"]}} := by
    intro bad
    have same := bad.idsSyncResidual.trans
      (unified_safety_invariants pOne hInv0).1.idsSyncResidual.symm
    have wrong : ["t2","t1","t3","t4"] = ["t1","t2","t3","t4"] := same
    contradiction
  have pClosed := pre.append (pRecords.append (pFinish.append pCards))
  exact ⟨v, sysEnd, pFull, hInvV, ⟨u4, pre, confirmed, rfl, refuses, rfl⟩,
    ⟨closedCards, pClosed, (unified_safety_invariants pClosed hInv0).1, rfl, rfl, hEnd, rd⟩,
    ⟨one, pOne, ⟨_,rfl,rfl⟩, rfl, second, swapped⟩, rfl, rfl, rfl, hOut5, hC3, hT4, hCom3, hCom4, hRef1, hAdv1, rfl, hSat, hRB, hWsEnd⟩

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
  | admitIssueResult gs' ev' sys0 _ hA _ => rw [hAdm gs' ev'] at hA; cases hA
  | stepIssueProvider hSome _ _ => rw [hNoIss] at hSome; cases hSome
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
  | clearReviewGate _ hClr _ _ => rw [hSched] at hClr; exact absurd hClr id
  | @stepMultiTakeover mt' _ hGate _ _ _ =>
    refine ⟨hUnset, ?_⟩
    cases hR : mt'.review with
    | intake => rfl
    | reviewed =>
      have hT := hGate hR
      simp [hUnset] at hT
  | stepTargetCommit _ _ write => cases write.sealed.symm.trans hUnset
  | executeTaskWrite => unfold ExecutionCommit.apply; split <;> exact ⟨hUnset, hIntake⟩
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
  | clearReviewGate _ hClr _ _ => rw [hRew] at hClr; exact absurd hClr id
  | @stepMultiTakeover mt' _ hGate _ _ _ =>
    refine ⟨hUnset, ?_⟩
    cases hR : mt'.review with
    | intake => rfl
    | reviewed =>
      have hT := hGate hR
      simp [hUnset] at hT
  | stepTargetCommit _ _ write => cases write.sealed.symm.trans hUnset
  | executeTaskWrite => unfold ExecutionCommit.apply; split <;> exact ⟨hUnset, hIntake⟩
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
    | clearReviewGate _ hClr _ _ => rw [hRew] at hClr; exact absurd hClr id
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
  | stepTargetCommit _ _ write =>
    exact MultiTakeoverProgress.refuse_stale_coord_confirm _ (hMt ▸ write.service)
  | stepMultiTakeover _ _ hs _ _ =>
    exact MultiTakeoverProgress.refuse_stale_coord_confirm _ (hMt ▸ hs)
  | executeTaskWrite =>
    unfold ExecutionCommit.apply
    split <;> change u.multiTakeover.target.ph ≠ 3 ∧ u.multiTakeover.committedExecs 1 = none <;>
      rw [hMt] <;> exact ⟨(by intro h; cases h), rfl⟩
  | _ =>
    try dsimp only [applyTxn, OrderTxn.board, restartOrder, withoutPeer, detachGroup]
    rw [hMt]; exact ⟨(by intro h; cases h), rfl⟩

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
  | admitIssueResult gs' ev' _ _ hA _ => rw [hNone gs' ev'] at hA; cases hA
  | stepIssueProvider hSome _ _ => rw [hNoIss] at hSome; cases hSome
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
  | stepResidual _ _ hMtConf _ _ =>
    obtain ⟨m, hm, hDel⟩ := hDelivMem
    obtain ⟨rg, ce, hCe, _⟩ := (hMtConf hIn).1 m hm hDel
    rw [hNoComm rg] at hCe
    cases hCe
  | recoverHolders _ confirmed _ _ =>
    obtain ⟨m, hm, hDel⟩ := hDelivMem
    obtain ⟨rg, ce, hCe, _⟩ := confirmed.1 m hm hDel
    rw [hNoComm rg] at hCe
    cases hCe
  | stepRoster current _ _ _ _ | stepDetach _ current =>
    have plan := current.2
    split at plan <;> simp_all [InDeliveryCore]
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
    ``Prefix.bind_at,
    ``OrdersStable.expire,
    ``orders_aligned_step,
    ``stops_after_release,
    ``release_budget,
    ``orders_aligned_follow,
    ``bound_change_requires_service,
    ``verified_release_evidence,
    ``release_bound,
    ``release_prefix,
    ``drain_unbound,
    ``unified_workflow_progress,
    ``unified_workflow_progress_rework,
    ``ResidualProgress.recovered_receipt_scoped,
    ``complete_delivery,
    ``single_progress,
    ``review_progress,
    ``Rework.rework_path,
    ``MultiTakeoverProgress.w4_phase3,
    ``confirmed_then_finish,
    ``Ledger.confirm_transfer,
    ``step_keys,
    ``Ledger.record_first,
    ``Ledger.record_path,
    ``Ledger.all_recorded,
    ``Ledger.finish_path,
    ``Ledger.human_step,
    ``Ledger.leader_step,
    ``Ledger.terminal_triage,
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

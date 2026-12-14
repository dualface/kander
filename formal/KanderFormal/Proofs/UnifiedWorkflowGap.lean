import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! A real removal of task two changes both the review and the issue
work set. The remaining delivery keeps task four's original identity. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.Gap

open KanderFormal UnifiedWorkflow MultiTakeoverModel JointReviewProgress Rework

set_option maxRecDepth 10000
set_option maxHeartbeats 3000000

private def removal : CoreWrite :=
  .removeMember 1 ⟨true, 1, 1, false, 0⟩ 1 1 1
    ⟨1, 1, 0, 2, false, true, true, true, true, true⟩

private def window := { witnessSealWindow with
  memberIDs := [1, 3, 4]
  peers := [⟨1, true, false⟩, ⟨2, false, false⟩, ⟨3, false, true⟩, ⟨4, true, false⟩] }

private def reviewedEntry := { entry with batch := { entry.batch with members := [1,3,4] } }
private def doneSlots : List ReviewBatchSchedule.Slot := [.closed reviewedEntry.receipt]
private def schedule : JointState :=
  .schedule witnessPlan doneSlots [] window cycle (fun _ => none) witnessSourceRows4

private def groupSeed := { witnessInitialUnified with
  residual := ⟨.jointReview schedule, Ledger.slots, Ledger.emptyLedger⟩ }
private def groupOpen := { groupSeed with
  control := servingControlPlane witnessUnifiedConfig.control 0 (fun _ => 10) }

private def leased := { groupOpen with multiTakeover := { groupOpen.multiTakeover with coord := ⟨1, 1, true⟩ } }
private def holder := fromUnified leased 100 (fun _ => 130)

private theorem group_inv : UnifiedInv witnessUnifiedConfig groupSeed := by
  have inv := witnessInitialUnified_inv
  exact { inv with
    reviewClearedValid := by intro h; cases h
    residualCons := by
      have h := inv.residualCons
      exact ⟨h.goalsMatch, h.idsUnique, h.coherent, h.slotCol, h.cardValid, h.doneSync,
        h.cancelSync, h.execSync, h.grantSync⟩
    issueValid := by intro sys h; cases h }

private theorem group_path :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed leased := by
  have openPath : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed groupOpen :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have claim : MultiTakeoverStep groupOpen.multiTakeover leased.multiTakeover :=
    .claimCoord (gl' := ⟨1, 1, true⟩) 0 true true (by rw [ServerGroupLease.step_claim]; rfl)
  exact openPath.append (.cons (.stepMultiTakeover rfl (by intro h; cases h) claim
    (.inl fun m hm hd => ⟨m, hm, rfl, hd⟩)
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩ (.same_members rfl)) (.nil _))

private def removed := match executeCore witnessUnifiedConfig leased removal with
  | some m => m.next
  | none => leased

private def after := applyUnifiedToProd holder none removed .postGroupRemoveMember

private theorem success :
    evalProdWrite witnessUnifiedConfig holder (.core removal) = .accepted after := rfl

private theorem ids : groupIDs removed = [1,3,4] := rfl

private def survivors := DynamicRosterProgress.removePeerWindow window 2
private def rows := witnessSourceRows4.eraseIdx 1
private def post : JointState :=
  .schedule witnessPlan doneSlots [] survivors cycle (fun _ => none) rows
private def sealedPlan : JointState :=
  .sealed witnessPlan doneSlots sealedState survivors cycle (fun _ => none) rows []

private theorem seal_ok : JointStep post sealedPlan := .sealPlan sealedState (by decide)

private def pages : List DeliveryUploadPage :=
  [⟨[⟨⟨1, 1, 1⟩, target, .deliver⟩,
     ⟨⟨3, 1, 0⟩, "", .cancel⟩,
     ⟨⟨4, 1, 1⟩, target, .deliver⟩], [], by decide⟩]

private theorem standing :
    ReviewedDelivery.reserve witnessPlan sealedState
      (ReviewedDelivery.recordedWindow survivors doneSlots.reverse cycle)
      witnessObs4 doneSlots.reverse rows = GroupPushRecovery.record .reserved := by decide

private def cut := { removed with
  residual := ⟨.jointReview sealedPlan, Ledger.slots.eraseIdx 1, Ledger.emptyLedger⟩ }

private theorem openReady : WritesReady cut.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

private theorem next : UnifiedStep witnessUnifiedConfig removed cut :=
  .stepResidual rfl (fun h => by cases h) (fun h => by cases h)
    ⟨.joint, .stepJointPreDelivery (fun _ h => by cases h) seal_ok⟩ openReady

private theorem pathToCut : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed cut :=
  group_path.append (.cons (core_write_refines success).2 (.cons next (.nil _)))

private def header : UploadHeader :=
  ⟨false,"","",false,"",none,1,"deliver","refs/heads/v2",base,base,target,"g1","exec","coord",1,""⟩

private theorem phase : PhaseInputs cut.residual.core :=
  ReviewInputs.sealed witnessPlan doneSlots sealedState survivors cycle (fun _ => none)
    rows pages witnessObs4 header ⟨"client",1,"coord","exec"⟩ rfl (fun h => (h rfl).elim)
    standing (fun _ _ _ _ _ h => by cases h) rfl (by decide)

private theorem pre : UnifiedProgressPreconditions witnessUnifiedConfig cut
    [.cancel,.deliver] none .publishedOnly where
  stops := by
    have clear : NoBindings cut.control cut.startOrder := NoBindings.init (fun _ => rfl)
    exact fun id h => (clear id h).elim
  otherTCB := fun _ _ h => (h rfl).elim
  wrTCB := fun h => (h rfl).elim
  multiTCB := by
    refine .inl ⟨⟨by decide, by decide, by decide, ?_⟩, ?_⟩
    · intro m hm
      change m ∈ [initSlot 1 .deliver, initSlot 3 .cancel, initSlot 4 .deliver] at hm
      simp at hm
      rcases hm with rfl | rfl | rfl <;> decide
    · intro p hp; cases hp
  writes := openReady
  dispatch := trivial
  doneRecorded := by
    intro sl hm h
    change sl ∈ [Ledger.active "t1",Ledger.archived,Ledger.active "t4"] at hm
    simp at hm
    rcases hm with rfl | rfl | rfl <;> cases h
  withdrawal := by intro _ h; cases h
  resSeqRoom := by decide
  resNextRoom := by
    intro sl hm
    change sl ∈ [Ledger.active "t1",Ledger.archived,Ledger.active "t4"] at hm
    simp at hm
    rcases hm with rfl | rfl | rfl <;> decide
  sibLen := rfl
  ancBound := rfl
  ancSelf := rfl
  ancRep := by decide
  sibAdm := by decide
  issRoom := by exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  issInputs := by
    simp only [IssueProviderProgress.MissingInput, IssueProviderModel.initForWork]
    decide

/-- The service accepts a removal at index one of four. The primary progress
theorem starts after removal and sealing, with the resulting sparse IDs.
The board retains 1, 3, 4. Only delivered tasks 1 and 4 enter the issue. -/
theorem middle_removal_to_publication :
    UnifiedInv witnessUnifiedConfig groupSeed ∧
    groupIDs groupSeed = [1,2,3,4] ∧
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed (project holder) ∧
    evalProdWrite witnessUnifiedConfig holder (.core removal) = .accepted after ∧
    ProdStep witnessUnifiedConfig holder after ∧
    groupIDs (project after) = [1,3,4] ∧
    UnifiedStep witnessUnifiedConfig (project after) cut ∧
    UnifiedProgressPrefix witnessUnifiedConfig cut [.cancel,.deliver] ∧
    ∃ v sys, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) cut v ∧
      groupIDs v = [1,3,4] ∧ v.residual.slots.map (·.taskID) = ["t1","t3","t4"] ∧
      unifiedOutcomes v = some [.deliver,.cancel,.deliver] ∧
      v.issueSys = some sys ∧ IssueProviderModel.satisfies .publishedOnly sys ∧
      IssueProviderModel.durableReadBack witnessUnifiedConfig.issueParams sys =
        some ⟨sys.rev, sys.workSet, sys.priorRecords, sys.record, sys.decisions⟩ ∧
      ∃ ws, sys.workSet = some ws ∧ ws.anchor.taskID :: ws.siblings.map (·.taskID) = [1,4] := by
  have inv := (unified_safety_invariants pathToCut group_inv).1
  have pref : UnifiedProgressPrefix witnessUnifiedConfig cut [.cancel,.deliver] :=
    ⟨⟨groupSeed, fun _ => rfl, pathToCut⟩, rfl, orders_aligned_follow pathToCut (NoBindings.init (fun _ => rfl)).aligned⟩
  obtain ⟨v, sys, path, _, _, _, _, done, _, issue, sat, rb, ws⟩ :=
    unified_workflow_progress (grant := none) (goal := .publishedOnly) inv
      (FiniteOrders.follow pathToCut (.empty (fun _ => rfl))) (.nil _)
      pref openReady pre.wrTCB pre.otherTCB (fun _ => ⟨phase, ⟨pre⟩⟩)
      (fun _ eq => by cases eq)
  have endInv := (unified_safety_invariants path inv).1
  have equal := pref.goals.trans (outcomes_match done endInv).2.2
  have finalIDs : groupIDs v = [1,3,4] :=
    ((membership_conservation path).1.eq_of_length (by
      simpa [groupIDs, MultiTakeoverModel.goals] using congrArg List.length equal.symm)).trans ids
  have keys := congrArg (List.map (fun n : Nat => "t" ++ toString n)) finalIDs
  simp only [groupIDs, List.map_map, Function.comp_def] at keys
  exact ⟨group_inv, rfl, group_path, success, (core_write_refines success).1, ids, next, pref,
    v, sys, path, finalIDs, endInv.idsSyncResidual.trans keys, done, issue, sat, rb, _, ws rfl, rfl⟩

def audited : List Lean.Name := [
  ``MultiTakeoverProgress.multi_takeover_invariant_split_progress,
  ``reviewed_step, ``reviewed_along_prefix, ``UnifiedProgressPrefix.reviewed,
  ``confirmed_before_finish, ``outcomes_match, ``middle_removal_to_publication
]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.Gap

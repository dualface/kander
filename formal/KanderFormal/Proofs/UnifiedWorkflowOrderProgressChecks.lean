import KanderFormal.Proofs.UnifiedWorkflow
import KanderFormal.Proofs.UnifiedWorkflowPrefixChecks

namespace KanderFormal.Proofs.UnifiedWorkflow.OrderProgressChecks

open KanderFormal MultiTakeoverModel Rework JointReviewProgress

set_option maxRecDepth 10000
set_option maxHeartbeats 3000000

private def reviewedGroup := reviewing afterSeal

private def cut := { reviewedGroup with
  control := putOrder reviewedGroup.control 2 {Prefix.order with inTaskGroup := true} }

private theorem live : WritesReady reviewedGroup.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

private theorem bound : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified cut := by
  have boot : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified served :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have claim : OrderClaim reviewedGroup.multiTakeover 2 StartOrderWorkerProgress.initJoint.claim :=
    .current ⟨initSlot 2 .deliver, List.mem_cons_of_mem _ List.mem_cons_self, rfl, rfl, rfl⟩
  exact (boot.append review_prefix).append
    (Prefix.linked_path_with witnessUnifiedConfig (by decide) true reviewedGroup 2 (by decide) rfl claim live)

private theorem onlySecond (id : Nat) (other : id ≠ 2) :
    orderAt cut id = StartOrderWorkerProgress.initJoint := by
  simp only [orderAt, cut, taskOrder, putOrder, other, false_and, ↓reduceIte]
  split <;> rfl

private def header : UploadHeader :=
  ⟨false,"","",false,"",none,1,"deliver","refs/heads/v2",base,base,target,"g1","exec","coord",1,""⟩

private theorem phase : PhaseInputs cut.residual.core :=
  ReviewInputs.sealed witnessPlan witnessCompletedSlots sealedState witnessSealWindow cycle (fun _ => none)
    witnessSourceRows4 witnessPages4 witnessObs4 header ⟨"client",1,"coord","exec"⟩ rfl (fun h => (h rfl).elim)
    (by decide) (fun _ _ _ _ _ h => by cases h) rfl (by decide)

private theorem pre : UnifiedProgressPreconditions witnessUnifiedConfig cut
    [.deliver,.cancel,.deliver] none .publishedOnly where
  soTCB := by intro h; cases h
  linkedTCB := by
    intro id other created boundGen
    by_cases eq : id = 2
    · subst id; exact ⟨by decide, rfl⟩
    simp only [cut, putOrder, eq, false_and, ↓reduceIte] at created
    cases created
  otherTCB := fun _ _ h => (h rfl).elim
  wrTCB := fun h => (h rfl).elim
  multiTCB := by
    refine .inl ⟨⟨by decide, by decide, by decide, ?_⟩, ?_⟩
    · intro m hm
      change m ∈ [initSlot 1 .deliver, initSlot 2 .deliver, initSlot 3 .cancel, initSlot 4 .deliver] at hm
      simp at hm
      rcases hm with rfl | rfl | rfl | rfl <;> decide
    · intro p hp; cases hp
  writes := live
  dispatch := trivial
  doneRecorded := by
    intro sl hm h
    change sl ∈ [Ledger.active "t1",Ledger.active "t2",Ledger.archived,Ledger.active "t4"] at hm
    simp at hm
    rcases hm with rfl | rfl | rfl | rfl <;> cases h
  withdrawal := by intro _ h; cases h
  resSeqRoom := by decide
  resNextRoom := by
    intro sl hm
    change sl ∈ [Ledger.active "t1",Ledger.active "t2",Ledger.archived,Ledger.active "t4"] at hm
    simp at hm
    rcases hm with rfl | rfl | rfl | rfl <;> decide
  sibLen := rfl
  ancBound := rfl
  ancSelf := rfl
  ancRep := by decide
  sibAdm := by decide
  issRoom := by exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  issInputs := by
    simp only [IssueProviderProgress.MissingInput, IssueProviderModel.initForWork]
    decide

/-- Only task two has an order. It has already accepted and bound a
generation. The full workflow publishes its issue and settles that order
without manufacturing a foreground order or any other journal. -/
theorem second_order_only_converges :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified cut ∧
    cut.startOrder = StartOrderWorkerProgress.initJoint ∧
    (orderAt cut 2).ord = ⟨2,1⟩ ∧ (orderAt cut 2).execRecord = .pending ∧
    (∀ id, id ≠ 2 → orderAt cut id = StartOrderWorkerProgress.initJoint) ∧
    ¬ AllOrdersDrained cut cut ∧
    ∃ v sys, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) cut v ∧
      unifiedOutcomes v = some MultiTakeoverProgress.goals4 ∧
      v.issueSys = some sys ∧ IssueProviderModel.satisfies .publishedOnly sys ∧
      AllOrdersDrained cut v ∧ v.startOrder = StartOrderWorkerProgress.initJoint ∧
      (∀ id, id ≠ 2 → orderAt v id = StartOrderWorkerProgress.initJoint) ∧
      3 ≤ (orderAt v 2).ord.st ∧ (orderAt v 2).workerPendingOutcome = false := by
  have inv := (unified_safety_invariants bound witnessInitialUnified_inv).1
  have finite := FiniteOrders.follow bound (.empty (fun _ => rfl))
  obtain ⟨v, sys, path, first, orders, _, _, done, _, issue, sat, -⟩ :=
    unified_workflow_progress (grant := none) (goal := .publishedOnly) inv finite (.nil _)
      ⟨⟨witnessInitialUnified, fun _ => rfl, bound⟩, rfl⟩ live pre.soTCB pre.linkedTCB pre.wrTCB pre.otherTCB
      (fun _ => ⟨phase, ⟨pre⟩⟩) (fun _ eq => by cases eq)
  have active : (orderAt cut 2).ord.st ≠ 0 := by decide
  have second := orders.2 2
  rw [OrderDrained, ite_eq_right active] at second
  refine ⟨bound, rfl, rfl, rfl, onlySecond, ?_, v, sys, path, done, issue, sat,
    orders, first, ?_, ?_, second.2⟩
  · intro bad
    have h := (bad.2 2)
    rw [OrderDrained, ite_eq_right active] at h
    rcases h.1 with h | h | h | h <;> cases h
  · intro id other
    have h := orders.2 id
    rw [onlySecond id other] at h
    exact h
  · have h := second.1
    omega

def audited : List Lean.Name := [
  ``FiniteOrders.empty, ``FiniteOrders.write, ``FiniteOrders.follow,
  ``lift_linked_order_path, ``drain_linked_orders, ``Prefix.linked_path_with,
  ``review_prefix, ``second_order_only_converges
]

end KanderFormal.Proofs.UnifiedWorkflow.OrderProgressChecks

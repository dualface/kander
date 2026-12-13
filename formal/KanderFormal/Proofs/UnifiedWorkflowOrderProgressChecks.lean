import KanderFormal.Proofs.UnifiedWorkflow
import KanderFormal.Proofs.UnifiedWorkflowPrefixChecks

namespace KanderFormal.Proofs.UnifiedWorkflow.OrderProgressChecks

open KanderFormal MultiTakeoverModel Rework JointReviewProgress

set_option maxRecDepth 10000
set_option maxHeartbeats 3000000

private def reviewedGroup := reviewing afterSeal
private def todo := { reviewedGroup with multiTakeover := { reviewedGroup.multiTakeover with
  members := [initSlot 1 .deliver, Prefix.todoAt 2, initSlot 3 .cancel, initSlot 4 .deliver] } }
private def second := { Prefix.claimed with taskID := 2 }
private def cut := Prefix.boundAt todo 1 2

private theorem live : WritesReady reviewedGroup.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

private theorem bound : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified cut := by
  have boot : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified served :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have move : UnifiedStep witnessUnifiedConfig reviewedGroup todo := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.advanceToTodo (idx := 1) (m := initSlot 2 .deliver) (c' := (Prefix.todoAt 2).card)
        rfl rfl rfl) (.inl ?_) live (.no_orders (.init (fun _ => rfl)))
    intro m mem done
    change m ∈ [initSlot 1 .deliver, Prefix.todoAt 2, initSlot 3 .cancel, initSlot 4 .deliver] at mem
    simp at mem
    rcases mem with rfl | rfl | rfl | rfl <;> cases done
  exact (boot.append review_prefix).append (.cons move
    (Prefix.bind_at witnessUnifiedConfig todo 1 2 (by decide) rfl rfl (by decide) rfl rfl rfl live))

private theorem onlySecond (id : Nat) (other : id ≠ 2) :
    orderAt cut id = StartOrderWorkerProgress.initJoint := by
  simp only [orderAt, cut, Prefix.boundAt, taskOrder, putOrder, other, false_and, ↓reduceIte]
  split <;> rfl

private theorem stops : StopInputs witnessUnifiedConfig cut := by
  intro id openOrder m mem key prior found
  by_cases eq : id = 2
  · cases eq
    change m ∈ [initSlot 1 .deliver, second, initSlot 3 .cancel, initSlot 4 .deliver] at mem
    change some Prefix.pendingRecord = some prior at found
    cases found
    simp at mem
    rcases mem with rfl | rfl | rfl | rfl <;> first | cases key | skip
    exact ⟨⟨2,1,1,"Executor stopped",true,true⟩,
      ⟨rfl,rfl,rfl,rfl,rfl,rfl⟩,rfl,rfl,rfl,rfl,rfl⟩
  · rw [onlySecond _ eq] at openOrder
    cases openOrder.1

private theorem reachedPrefix : UnifiedProgressPrefix witnessUnifiedConfig cut [.deliver,.cancel,.deliver] :=
  ⟨⟨witnessInitialUnified, fun _ => rfl, bound⟩, rfl,
    orders_aligned_follow bound ((NoBindings.init (fun _ => rfl)).aligned)⟩

private def header : UploadHeader :=
  ⟨false,"","",false,"",none,1,"deliver","refs/heads/v2",base,base,target,"g1","exec","coord",1,""⟩

private theorem phase : PhaseInputs cut.residual.core :=
  ReviewInputs.sealed witnessPlan witnessCompletedSlots sealedState witnessSealWindow cycle (fun _ => none)
    witnessSourceRows4 witnessPages4 witnessObs4 header ⟨"client",1,"coord","exec"⟩ rfl (fun h => (h rfl).elim)
    (by decide) (fun _ _ _ _ _ h => by cases h) rfl (by decide)

private theorem pre : UnifiedProgressPreconditions witnessUnifiedConfig cut
    [.deliver,.cancel,.deliver] none .publishedOnly where
  stops := stops
  otherTCB := fun _ _ h => (h rfl).elim
  wrTCB := fun h => (h rfl).elim
  multiTCB := by
    refine .inl ⟨⟨by decide, by decide, by decide, ?_⟩, ?_⟩
    · intro m hm
      change m ∈ [initSlot 1 .deliver, second, initSlot 3 .cancel, initSlot 4 .deliver] at hm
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

/-- Only the second member has an active order. Its release is an actual
task transaction before the suffix that delivers the group and publishes. -/
theorem second_order_only_converges :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified cut ∧
    cut.multiTakeover.members[1]? = some second ∧ cut.control.execution 2 = some Prefix.pendingRecord ∧
    cut.startOrder = StartOrderWorkerProgress.initJoint ∧
    (orderAt cut 2).ord = ⟨2,1⟩ ∧ (orderAt cut 2).execRecord = .pending ∧
    (∀ id, id ≠ 2 → orderAt cut id = StartOrderWorkerProgress.initJoint) ∧
    ¬ AllOrdersDrained cut cut ∧
    ∃ w v sys, UnifiedStep witnessUnifiedConfig cut w ∧
      w.issueSys = none ∧ (orderAt w 2).ord.st = 4 ∧ (orderAt w 2).execRecord = .ended ∧
      ((w.control.execution 2).bind (·.released)).isSome = true ∧
      (∃ (i : Nat) (m : MemberSlot), w.multiTakeover.members[i]? = some m ∧ m.taskID = 2 ∧ m.claim.st = 3 ∧ m.claim.gen = 1) ∧
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) w v ∧
      unifiedOutcomes v = some MultiTakeoverProgress.goals4 ∧
      v.issueSys = some sys ∧ IssueProviderModel.satisfies .publishedOnly sys ∧
      AllOrdersDrained cut v ∧ v.startOrder = StartOrderWorkerProgress.initJoint ∧
      (∀ id, id ≠ 2 → orderAt v id = StartOrderWorkerProgress.initJoint) ∧
      3 ≤ (orderAt v 2).ord.st ∧ (orderAt v 2).workerPendingOutcome = false := by
  have inv := (unified_safety_invariants bound witnessInitialUnified_inv).1
  have finite := FiniteOrders.follow bound (.empty (fun _ => rfl))
  have active : OpenBinding (orderAt cut 2) := ⟨rfl, by decide⟩
  obtain ⟨x,step,_,closed,after,ended,stored,pref,⟨pre'⟩⟩ :=
    release_prefix inv reachedPrefix rfl pre active
  let w := applyTxn cut 2 x
  have read : ∀ j, orderAt w j = if j = 2 then x.next else orderAt cut j :=
    fun j => read_written_order cut.control cut.startOrder 2 j x.next
  have row : w.multiTakeover.members[x.index]? = some x.after :=
    List.getElem?_set_self (List.getElem?_eq_some_iff.mp x.slot).1
  have gen : x.before.claim.gen = 1 := by
    have mem := List.mem_of_getElem? x.slot
    have key := x.identity
    change x.before ∈ [initSlot 1 .deliver, second, initSlot 3 .cancel, initSlot 4 .deliver] at mem
    simp at mem
    rcases mem with eq | eq | eq | eq <;> rw [eq] at key ⊢ <;> first | rfl | cases key
  obtain ⟨v, sys, path, first, orders, _, _, done, _, issue, sat, -⟩ :=
    unified_workflow_progress (u := w) (grant := none) (goal := .publishedOnly)
      (unified_step_preserves_inv step inv).1 (finite.write 2 x.next) (.nil _)
      pref live pre.wrTCB pre.otherTCB (fun _ => ⟨phase, ⟨pre'⟩⟩) (fun _ eq => by cases eq)
  have all : AllOrdersDrained cut v := by
    refine ⟨orders.1, ?_⟩
    intro j
    have d := orders.2 j
    rw [read] at d
    split at d
    · subst j; simpa [OrderDrained,closed,active.1] using d
    exact d
  have last := all.2 2
  simp only [OrderDrained, active.1, Nat.reduceEqDiff, ↓reduceIte] at last
  have here : orderAt w 2 = x.next := by rw [read, ite_eq_left rfl]
  refine ⟨bound, rfl, rfl, rfl, rfl, rfl, onlySecond, ?_, w, v, sys, step, rfl,
    by rw [here,closed], by rw [here,ended], stored, ⟨_,_,row,x.key,?_,?_⟩, path,
    done,issue,sat,all,first,?_,?_,last.2⟩
  · intro bad
    have h := bad.2 2
    simp [OrderDrained, active.1] at h
  · rw [after]; rfl
  · rw [after]; exact gen
  · intro id other
    have h := all.2 id
    rw [onlySecond id other] at h
    exact h
  · have h := last.1
    omega

def audited : List Lean.Name := [
  ``FiniteOrders.empty, ``FiniteOrders.write, ``FiniteOrders.follow,
  ``lift_linked_order_path, ``drain_linked_orders,
  ``review_prefix, ``second_order_only_converges
]

end KanderFormal.Proofs.UnifiedWorkflow.OrderProgressChecks

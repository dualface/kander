import KanderFormal.Proofs.UnifiedWorkflow

/-! A four-member Git CAS trace reaches an actual dispatch preparation,
acceptance, completion and settlement. The coordinator walks the settled
round with no active authorization and no caller-supplied commit. -/
namespace KanderFormal.Proofs.UnifiedWorkflow.DispatchChecks

open KanderFormal MultiTakeoverModel MultiTakeoverProgress WorkflowProgress

set_option maxRecDepth 12000
set_option maxHeartbeats 4000000

private def cp := witnessUnifiedConfig.control
private def plane := servingControlPlane cp 0 (fun _ => 0)
private def generations := confirmMemberMap w4_s8c_clean.reservedMembers w4_s8c_clean.members
private def receipt : CommittedExec := ⟨⟨3,3,7,false,3,3,false,3,true⟩, generations⟩
private def approved : MultiState := {w4_s8c_clean with
  target := receipt.record
  committedExecs := fun k => if k == 3 then some receipt else w4_s8c_clean.committedExecs k
  members := attachReceipts 3 generations w4_s8c_clean.members}

private theorem confirm : MultiTakeoverStep w4_s8c_clean approved := by
  apply target_confirm_step (s := w4_s8c_clean) (by decide) _ (.inr rfl) rfl
    (by decide) rfl rfl (.inr rfl) (by decide) (by decide) (by decide)
  intro p h
  change p ∈ w4RosterPost at h
  simp only [w4RosterPost,List.mem_cons,List.not_mem_nil,or_false] at h
  rcases h with rfl | rfl | rfl <;> rfl

private def member := {w4M0 with receiptGen := some 3, receiptMemberGen := some 2}
private def dp : Dispatch.Dp := ⟨1,1,true,1,2,false,false,false,false,false⟩
private def record := preparedDispatch member 3 dp exampleSource
private def pending := {member with dispatch := dp, dispatchRecord := some record}
private def accepted := {pending with
  dispatch := {dp with ph := 3, racc := true},
  card := ⟨2,true,0,false⟩}
private def completed := {accepted.dispatch with ph := 4, rcmp := true}
private def finished := {accepted with
  dispatch := {completed with bound := false, settled := true},
  claim := ⟨false,4,2,true⟩, card := ⟨4,true,0,false⟩, doneResult := some .completed,
  dispatchRecord := completedDispatch accepted 4}
private def atFirst (m : MemberSlot) := {approved with members := setSlot approved.members 0 m}

private theorem prepareStep : MultiTakeoverStep approved (atFirst pending) :=
  .prepareWrap (idx := 0) (m := member) (rg := 3) (ce := receipt) (dp' := dp)
    rfl rfl (by rw [ServerClaim.step_standing]; rfl) ⟨rfl,rfl,rfl,rfl,rfl⟩
    (by rw [ServerIntegration.step_wrapUp]; rfl) (by rw [Dispatch.step_prepare]; rfl) exampleSource

private theorem acceptStep : MultiTakeoverStep (atFirst pending) (atFirst accepted) :=
  .acceptWrap (idx := 0) (m := pending) (dp' := accepted.dispatch) (c' := accepted.card) 2 2
    rfl rfl (by rw [ServerClaim.step_write]; rfl) (by rw [Dispatch.step_accept]; rfl)
    (by rw [CardLifecycle.step_move]; rfl)

private theorem finishStep : MultiTakeoverStep (atFirst accepted) (atFirst finished) :=
  .finishMember (idx := 0) (m := accepted) (rg := 3) (ce := receipt)
    (dp1 := completed) (dp2 := finished.dispatch) (cl' := finished.claim) (c' := finished.card)
    2 2 .completed rfl rfl ⟨rfl,rfl,rfl,rfl,rfl⟩ rfl rfl
    (by rw [ServerIntegration.step_completion]; rfl) (by rw [ServerIntegration.step_wrapUp]; rfl)
    (by rw [Dispatch.step_complete]; rfl) (by rw [Dispatch.step_settle]; rfl)
    (by rw [ServerClaim.step_leave]; rfl) (by rw [CardLifecycle.step_move]; rfl) rfl

private def report : MemberReport := {dispatch := 1, epoch := 1, base := exampleSource.val}
private def request (r : MemberReport) : GroupObservation :=
  ⟨3,3,3,[(1,3,r),(2,3,{}),(3,2,{}),(4,2,{})],[]⟩
private def mirrors : Mirrors
  | 1 => ⟨3,3,3,1,false,false⟩
  | 2 => ⟨2,3,3,0,false,false⟩
  | 3 => ⟨4,2,2,0,false,false⟩
  | _ => ⟨2,2,2,0,false,false⟩

private theorem verified : CheckedReconcile cp.checkpointParams (atFirst finished) none
    plane (request {}) mirrors := by
  refine ⟨?_,rfl,by decide,by decide,rfl,?_,?_,?_⟩
  · rw [ServerGroupLease.step_require]; rfl
  · intro m mem _
    change m ∈ [finished, {w4M1 with receiptGen := some 3, receiptMemberGen := some 2},
      w4M2w, {reviewSlot 4 .deliver with receiptGen := some 3, receiptMemberGen := some 1}] at mem
    simp only [List.mem_cons,List.not_mem_nil,or_false] at mem
    rcases mem with rfl | rfl | rfl | rfl <;> rfl
  · dsimp only
    rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]
    rfl
  · rw [ServerGroupLease.step_writeAfter]; rfl

theorem settled_round_adopted :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) (atFirst pending) ∧
    deliveryAllowed plane pending (request report) = true ∧
    deliveryAllowed plane pending (request {report with base := ""}) = false ∧
    deliveryAllowed plane pending (request {report with commit := exampleSource.val}) = false ∧
    MultiTakeoverStep (atFirst pending) (atFirst accepted) ∧
    MultiTakeoverStep (atFirst accepted) (atFirst finished) ∧
    finished.dispatch.bound = false ∧ settledDelivery finished = some exampleSource.val ∧
    CheckedReconcile cp.checkpointParams (atFirst finished) none plane (request {}) mirrors ∧
    (reconcileResult (atFirst finished) none (request {}) mirrors).mirror.deliveries 1 =
      some (2,exampleSource.val) ∧
    (reconcileResult (atFirst finished) none (request {}) mirrors).mirror.deliveries 2 = none :=
  ⟨w4_s8c_clean_reachable.append (.cons confirm (.cons prepareStep (.nil _))),
   rfl,rfl,rfl,acceptStep,finishStep,rfl,rfl,verified,rfl,rfl⟩

theorem stale_receipts_rejected :
    settledDelivery {finished with claim := {finished.claim with gen := 3}} = none ∧
    settledDelivery {finished with taskID := 2} = none ∧
    settledDelivery {finished with receiptGen := some 4} = none ∧
    settledDelivery {finished with dispatch := {finished.dispatch with epoch := 2}} = none ∧
    settledDelivery {finished with git := {finished.git with target := "old"}} = none ∧
    settledDelivery {finished with dispatchRecord := some {record with completed := some ("0000000000000000000000000000000000000000",4)}} = none ∧
    completedDispatch {accepted with dispatchRecord := some {record with base := ""}} 4 = none :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

theorem invalid_card_fields :
    (TaskGit.mk "" "v2").valid = false ∧ (TaskGit.mk "task/1" "").valid = true ∧
    validTarget "release/v2.3" = true ∧ validTarget "HEAD" = false ∧
    validTarget "refs/heads/x" = false ∧ validTarget "group/x" = false ∧
    validTarget "bad..name" = false ∧ validTarget "a//b" = false ∧
    validTarget "tmp.lock/z" = false ∧ validTarget "a/." = false ∧
    validOID "" = false := by decide

end KanderFormal.Proofs.UnifiedWorkflow.DispatchChecks

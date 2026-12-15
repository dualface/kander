import KanderFormal.Proofs.ClientTransport

namespace KanderFormal.Proofs.ClientTransportProgress

open KanderFormal KanderFormal.Machines.ClientTransport KanderFormal.Proofs.ClientTransport KanderFormal.Proofs.ProofKit

theorem intent_projection (p : Params) (i : Nat) (cut : i = 1 ∨ i = 2 ∨ i = 3) :
    Reachable worktree p (enc i) := by
  have h0 : Reachable worktree p (enc 0) := .init
  have prepared : Reachable worktree p (enc 1) :=
    .step ⟨"prepare", [boolV true, boolV true]⟩ h0 (by rw [Worktree.prepare_spec p 0 (by decide)]; rfl)
  have creating : Reachable worktree p (enc 2) :=
    .step ⟨"create", [boolV true, boolV true, boolV true]⟩ prepared (by rw [Worktree.create_spec p 1 (by decide)]; rfl)
  have ready : Reachable worktree p (enc 3) :=
    .step ⟨"settle", [boolV true, boolV true]⟩ creating (by rw [Worktree.settle_spec p 2 (by decide)]; rfl)
  rcases cut with rfl | rfl | rfl
  · exact prepared
  · exact creating
  · exact ready

theorem worktree_restart (p : Params) (i : Nat) (cut : i = 1 ∨ i = 2 ∨ i = 3) (vacant : Bool) :
    (do
      let s ← if vacant then step worktree p (enc i) ⟨"create", [boolV true, boolV true, boolV true]⟩
              else some (enc i)
      let s ← step worktree p s ⟨"settle", [boolV true, boolV true]⟩
      step worktree p s ⟨"attach", [boolV true, boolV true]⟩) = some (enc 4) := by
  rcases cut with rfl | rfl | rfl <;> cases vacant <;>
    simp [Worktree.create_spec, Worktree.settle_spec, Worktree.attach_spec]

theorem conflict_refuses_add {p : Params} {s : State} (h : Reachable worktree p s)
    (locked owner : Bool) :
    step worktree p s ⟨"create", [boolV locked, boolV owner, boolV false]⟩ = none := by
  obtain ⟨i, rfl, hi⟩ := Worktree.reachable_inv h
  rw [Worktree.create_spec p i hi]
  simp

theorem continuation_retry (p : Params) (clean isExact : Bool) :
    (do
      let s ← step continuation p (enc 0) ⟨"lock", [boolV true, boolV true, boolV true]⟩
      step continuation p s ⟨"recover", [boolV isExact]⟩ <|>
        step continuation p s ⟨"record", [boolV false, boolV true, boolV clean]⟩) =
        if isExact then some (enc 5) else none := by
  cases clean <;> cases isExact <;>
    simp [Continuation.lock_spec, Continuation.recover_spec, Continuation.record_spec]

theorem unsaved_refuses_apply {p : Params} {s : State} (h : Reachable continuation p s) :
    step continuation p s ⟨"apply", [boolV false]⟩ = none := by
  obtain ⟨i, rfl, hi⟩ := Continuation.reachable_inv h
  rw [Continuation.apply_spec p i hi]
  simp

theorem terminated_delete (p : Params) (gc confirmed relisted present : Bool) :
    (do
      let s ← step evidence p (enc 0) ⟨"task", [boolV false, boolV gc, boolV confirmed]⟩
      let s ← step evidence p s ⟨"taskRef", [boolV true]⟩
      let s ← step evidence p s ⟨"remove", [boolV true, boolV true]⟩
      step evidence p s ⟨"reconcile", [boolV false, boolV relisted, boolV present]⟩) =
      if gc && confirmed then some (enc (if relisted then (if present then 5 else 4) else 6))
      else none := by
  cases gc <;> cases confirmed <;> cases relisted <;> cases present <;>
    simp [Evidence.task_spec, Evidence.taskRef_spec, Evidence.remove_spec, Evidence.reconcile_spec]

theorem unverified_refuses_remove {p : Params} {s : State} (h : Reachable evidence p s)
    (listed : Bool) :
    step evidence p s ⟨"remove", [boolV listed, boolV false]⟩ = none := by
  obtain ⟨i, rfl, hi⟩ := Evidence.reachable_inv h
  rw [Evidence.remove_spec p i hi]
  simp

theorem rebind_register {p : Params} {s : State} (h : Reachable rebind p s) :
    step rebind p s ⟨"register", [boolV true]⟩ ≠ none ↔ s = enc 4 := by
  obtain ⟨i, rfl, hi⟩ := Rebind.reachable_inv h
  rw [Rebind.register_spec p i hi]
  split_fin hi <;> decide

theorem rebind_confirm (p : Params) (confirmed live accepted : Bool) :
    (do
      let s ← step rebind p (enc 0) ⟨"inspect", [boolV true, boolV true, boolV true]⟩
      let s ← step rebind p s ⟨"prompt", [boolV false, boolV true]⟩
      let s ← step rebind p s ⟨"compareSwap", [boolV confirmed, boolV true, boolV live]⟩
      let s ← step rebind p s ⟨"committed", [boolV accepted]⟩
      step rebind p s ⟨"register", [boolV true]⟩) =
      if confirmed && live && accepted then some (enc 5) else none := by
  cases confirmed <;> cases live <;> cases accepted <;>
    simp [Rebind.inspect_spec, Rebind.prompt_spec, Rebind.compareSwap_spec, Rebind.committed_spec, Rebind.register_spec]

theorem republish (p : Params) (known existsRef key : Bool) :
    (do
      let s ← step delivery p (enc 0) ⟨"authorize", [boolV true, boolV true, boolV true]⟩
      let s ← step delivery p s ⟨"observe", [boolV true, boolV false]⟩
      let s ← step delivery p s ⟨"afterPush", [boolV known, boolV existsRef]⟩
      let s ← step delivery p s ⟨"receipt", [boolV true, boolV true]⟩
      step delivery p s ⟨"publish", [boolV key]⟩) =
      if known && existsRef && key then some (enc 6) else none := by
  cases known <;> cases existsRef <;> cases key <;>
    simp [Delivery.authorize_spec, Delivery.observe_spec, Delivery.afterPush_spec, Delivery.receipt_spec, Delivery.publish_spec]

def audited : List Lean.Name := [
  ``intent_projection, ``worktree_restart, ``conflict_refuses_add, ``continuation_retry, ``unsaved_refuses_apply,
  ``terminated_delete, ``unverified_refuses_remove, ``rebind_register, ``rebind_confirm, ``republish
]

end KanderFormal.Proofs.ClientTransportProgress

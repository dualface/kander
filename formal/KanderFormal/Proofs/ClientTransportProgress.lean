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

theorem rename_confirm (p : Params) (yes interactive confirmed live accepted localReady : Bool) :
    (do
      let s ← step rename p (enc 0) ⟨"inspect", [boolV true, boolV true]⟩
      let s ← step rename p s ⟨"prompt", [boolV yes, boolV interactive]⟩
      let s ← step rename p s ⟨"compareSwap", [boolV confirmed, boolV true, boolV live]⟩
      let s ← step rename p s ⟨"committed", [boolV accepted]⟩
      step rename p s ⟨"syncLocal", [boolV localReady]⟩) =
      if (yes || interactive) && confirmed && live && accepted && localReady then some (enc 5) else none := by
  cases yes <;> cases interactive <;> cases confirmed <;> cases live <;> cases accepted <;> cases localReady <;>
    simp [Rename.inspect_spec, Rename.prompt_spec, Rename.compareSwap_spec, Rename.committed_spec, Rename.syncLocal_spec]

theorem rename_sync_requires_renamed {p : Params} {s : State} (h : Reachable rename p s) :
    (step rename p s ⟨"syncLocal", [boolV true]⟩ ≠ none ↔ s = enc 4) ∧
    step rename p s ⟨"syncLocal", [boolV false]⟩ = none ∧
    (∀ e, step rename p s e = some (enc 5) → s = enc 4 ∧ e = ⟨"syncLocal", [boolV true]⟩) := by
  obtain ⟨i, rfl, hi⟩ := Rename.reachable_inv h
  refine ⟨?_, by rw [Rename.syncLocal_spec p i hi]; simp, ?_⟩
  · rw [Rename.syncLocal_spec p i hi]
    split_fin hi <;> decide
  · intro e hs
    rcases Rename.accepted_cases hs with
      ⟨c, x, rfl⟩ | ⟨n, rfl⟩ | ⟨y, a, rfl⟩ | ⟨c, v, n, rfl⟩ | ⟨a, rfl⟩ | ⟨l, rfl⟩
    · rw [Rename.inspect_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
    · rw [Rename.unchanged_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
    · rw [Rename.prompt_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
    · rw [Rename.compareSwap_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
    · rw [Rename.committed_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
    · rw [Rename.syncLocal_spec p i hi] at hs
      split at hs
      · rename_i hc; obtain ⟨rfl, hl⟩ := hc; subst hl; exact ⟨rfl, rfl⟩
      · cases hs

theorem rename_prompt_requires_yes_or_interactive {p : Params} {s : State}
    (h : Reachable rename p s) :
    step rename p s ⟨"prompt", [boolV false, boolV false]⟩ = none ∧
    (∀ e, step rename p s e = some (enc 2) → s = enc 1 ∧
      ∃ yes interactive, e = ⟨"prompt", [boolV yes, boolV interactive]⟩ ∧
        (yes = true ∨ interactive = true)) := by
  obtain ⟨i, rfl, hi⟩ := Rename.reachable_inv h
  refine ⟨by rw [Rename.prompt_spec p i hi]; simp, ?_⟩
  intro e hs
  rcases Rename.accepted_cases hs with
    ⟨c, x, rfl⟩ | ⟨n, rfl⟩ | ⟨y, a, rfl⟩ | ⟨c, v, n, rfl⟩ | ⟨a, rfl⟩ | ⟨l, rfl⟩
  · rw [Rename.inspect_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
  · rw [Rename.unchanged_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
  · rw [Rename.prompt_spec p i hi] at hs
    split at hs
    · rename_i hc; obtain ⟨rfl, hl⟩ := hc; exact ⟨rfl, y, a, rfl, hl⟩
    · cases hs
  · rw [Rename.compareSwap_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
  · rw [Rename.committed_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs
  · rw [Rename.syncLocal_spec p i hi] at hs; split at hs <;> simp [enc, enumV] at hs

inductive RenameRun (p : Params) : List Event → State → Prop where
  | init : RenameRun p [] (initial rename p)
  | step {es : List Event} {s s' : State} (e : Event) (prior : RenameRun p es s)
      (h : KanderFormal.step rename p s e = some s') : RenameRun p (es ++ [e]) s'

theorem RenameRun.reachable {p : Params} {es : List Event} {s : State} (h : RenameRun p es s) :
    Reachable rename p s := by
  induction h with
  | init => exact .init
  | step e _ hs ih => exact .step e ih hs

theorem reachable_renameRun {p : Params} {s : State} (h : Reachable rename p s) :
    ∃ es, RenameRun p es s := by
  induction h with
  | init => exact ⟨[], .init⟩
  | step e _ hs ih => obtain ⟨es, hes⟩ := ih; exact ⟨es ++ [e], .step e hes hs⟩

def RenamePermitted (es : List Event) : Prop :=
  ∃ yes interactive, ⟨"prompt", [boolV yes, boolV interactive]⟩ ∈ es ∧ (yes = true ∨ interactive = true)

def RenameSwapped (es : List Event) : Prop :=
  RenamePermitted es ∧ ⟨"compareSwap", [boolV true, boolV true, boolV true]⟩ ∈ es

def RenameSettled (es : List Event) : Prop :=
  ⟨"unchanged", [boolV true]⟩ ∈ es ∨ (RenameSwapped es ∧ ⟨"committed", [boolV true]⟩ ∈ es)

theorem rename_history {p : Params} {es : List Event} {s : State} (h : RenameRun p es s) :
    (s = enc 2 → RenamePermitted es) ∧ (s = enc 3 → RenameSwapped es) ∧
    (s = enc 4 ∨ s = enc 5 → RenameSettled es) := by
  have inj : ∀ {i j : Nat}, enc i = enc j → i = j := by
    intro i j hij; simpa [enc, enumV] using hij
  induction h with
  | init =>
    refine ⟨fun h => ?_, fun h => ?_, fun h => ?_⟩
    · exact absurd (inj (i := 0) h) (by decide)
    · exact absurd (inj (i := 0) h) (by decide)
    · rcases h with h | h <;> exact absurd (inj (i := 0) h) (by decide)
  | @step es s s' e prior hs ih =>
    obtain ⟨ih2, ih3, ih4⟩ := ih
    obtain ⟨i, rfl, hi⟩ := Rename.reachable_inv prior.reachable
    have hall := hs
    rcases Rename.accepted_cases hs with
      ⟨c, x, rfl⟩ | ⟨n, rfl⟩ | ⟨y, a, rfl⟩ | ⟨c, v, n, rfl⟩ | ⟨a, rfl⟩ | ⟨l, rfl⟩
    · rw [Rename.inspect_spec p i hi] at hs
      split at hs
      · cases hs
        refine ⟨fun h => ?_, fun h => ?_, fun h => ?_⟩
        · exact absurd (inj h) (by decide)
        · exact absurd (inj h) (by decide)
        · rcases h with h | h <;> exact absurd (inj h) (by decide)
      · cases hs
    · rw [Rename.unchanged_spec p i hi] at hs
      split at hs
      · rename_i hc; obtain ⟨_, hn⟩ := hc; cases hs; subst hn
        refine ⟨fun h => absurd (inj h) (by decide), fun h => absurd (inj h) (by decide), fun _ => ?_⟩
        exact .inl (by simp)
      · cases hs
    · rw [Rename.prompt_spec p i hi] at hs
      split at hs
      · rename_i hc; cases hs
        refine ⟨fun _ => ⟨y, a, by simp, hc.2⟩, fun h => absurd (inj h) (by decide), fun h => ?_⟩
        rcases h with h | h <;> exact absurd (inj h) (by decide)
      · cases hs
    · rw [Rename.compareSwap_spec p i hi] at hs
      split at hs
      · rename_i hc; obtain ⟨rfl, hc1, hv, hn⟩ := hc; cases hs; subst hc1 hv hn
        obtain ⟨y, a, hm, hya⟩ := ih2 rfl
        refine ⟨fun h => absurd (inj h) (by decide),
          fun _ => ⟨⟨y, a, List.mem_append_left _ hm, hya⟩, by simp⟩, fun h => ?_⟩
        rcases h with h | h <;> exact absurd (inj h) (by decide)
      · cases hs
    · rw [Rename.committed_spec p i hi] at hs
      split at hs
      · rename_i hc; obtain ⟨rfl, ha⟩ := hc; cases hs; subst ha
        obtain ⟨⟨y, a, hm, hya⟩, hcs⟩ := ih3 rfl
        refine ⟨fun h => absurd (inj h) (by decide), fun h => absurd (inj h) (by decide), fun _ => ?_⟩
        exact .inr ⟨⟨⟨y, a, List.mem_append_left _ hm, hya⟩, List.mem_append_left _ hcs⟩, by simp⟩
      · cases hs
    · rw [Rename.syncLocal_spec p i hi] at hs
      split at hs
      · rename_i hc; obtain ⟨rfl, _⟩ := hc; cases hs
        refine ⟨fun h => absurd (inj h) (by decide), fun h => absurd (inj h) (by decide), fun _ => ?_⟩
        rcases ih4 (.inl rfl) with h | ⟨⟨⟨y, a, hm, hya⟩, hcs⟩, hcm⟩
        · exact .inl (List.mem_append_left _ h)
        · exact .inr ⟨⟨⟨y, a, List.mem_append_left _ hm, hya⟩, List.mem_append_left _ hcs⟩,
            List.mem_append_left _ hcm⟩
      · cases hs

theorem rename_cancel_or_refusal_never_syncs {p : Params} {s : State}
    (h : Reachable rename p s) :
    (∀ confirmed nameValid, step rename p s ⟨"compareSwap", [boolV confirmed, boolV nameValid, boolV false]⟩ = none) ∧
    (∀ nameValid live, step rename p s ⟨"compareSwap", [boolV false, boolV nameValid, boolV live]⟩ = none) ∧
    step rename p s ⟨"committed", [boolV false]⟩ = none ∧
    (∀ localReady, s = enc 0 ∨ s = enc 1 ∨ s = enc 2 ∨ s = enc 3 →
      step rename p s ⟨"syncLocal", [boolV localReady]⟩ = none) := by
  obtain ⟨i, rfl, hi⟩ := Rename.reachable_inv h
  refine ⟨fun c v => by rw [Rename.compareSwap_spec p i hi]; simp,
    fun v l => by rw [Rename.compareSwap_spec p i hi]; simp,
    by rw [Rename.committed_spec p i hi]; simp, ?_⟩
  intro l hs
  rw [Rename.syncLocal_spec p i hi]
  have hne : i ≠ 4 := by
    rintro rfl; rcases hs with h | h | h | h <;> simp [enc, enumV] at h
  simp [hne]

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
  ``terminated_delete, ``unverified_refuses_remove, ``rebind_register, ``rebind_confirm,
  ``rename_confirm, ``rename_sync_requires_renamed, ``rename_prompt_requires_yes_or_interactive,
  ``reachable_renameRun, ``rename_history, ``rename_cancel_or_refusal_never_syncs, ``republish
]

end KanderFormal.Proofs.ClientTransportProgress

import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.WrapUpWitness

namespace KanderFormal.Proofs.WrapUpWitness

open KanderFormal KanderFormal.Machines.WrapUpWitness KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := wrapUpWitnessMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Wt where
  written : Bool

def enc (x : Wt) : State := [("written", boolV x.written)]

theorem enc_inj {x y : Wt} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) : ∃ x, s = enc x := by
  prove_shape

theorem step_complete (p : Params) (x : Wt) (es v : Bool) :
    step M p (enc x) ⟨"complete", [boolV es, boolV v]⟩ =
      if x.written = false ∧ es = true ∧ v = true then some (enc ⟨true⟩) else none := by
  kander_step_simp [enc]

theorem step_reconcile (p : Params) (x : Wt) (c va v : Bool) :
    step M p (enc x) ⟨"reconcile", [boolV c, boolV va, boolV v]⟩ =
      if (x.written = false ∨ va = true) ∧ (v = true ∨ c = true ∧ x.written = true) then
        some (enc ⟨x.written || c⟩) else none := by
  kander_step_simp [enc]

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) : ev = completeEvent ∨ ev = reconcileEvent := by
  simpa [wrapUpWitnessMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ es v, e = ⟨"complete", [boolV es, boolV v]⟩) ∨ (∃ c va v, e = ⟨"reconcile", [boolV c, boolV va, boolV v]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

def cert : SafetyCert M where
  Inv := fun p s => M.StateConforms p s
  init := fun p => initial_conforms wellTyped p
  step := fun _ _ _ _ hi h => step_preserves_conforms hi h

theorem reachable_conforms' {p : Params} {s : State} (h : Reachable M p s) : M.StateConforms p s :=
  cert.reachable h

theorem written_frozen {p : Params} {z y : Wt} {e : Event} {s' : State} (h : step M p (enc z) e = some s')
    (hy : s' = enc y) : z.written = true → y.written = true := by
  subst hy
  rcases accepted_cases h with ⟨es, v, rfl⟩ | ⟨c, va, v, rfl⟩
  · unpack_step step_complete at h with hg; simp
  · unpack_step step_reconcile at h with hg; simp_all

theorem complete_once (p : Params) (z : Wt) (hw : z.written = true) (es v : Bool) :
    step M p (enc z) ⟨"complete", [boolV es, boolV v]⟩ = none := by
  rw [step_complete]; simp [hw]

theorem reconcile_no_rewrite {p : Params} {z : Wt} {s' : State} {c va v : Bool}
    (hw : z.written = true)
    (h : step M p (enc z) ⟨"reconcile", [boolV c, boolV va, boolV v]⟩ = some s') : s' = enc z := by
  rw [step_reconcile] at h
  split at h
  · cases h; obtain ⟨w⟩ := z; simp at hw; subst hw; rfl
  · cases h

theorem complete_spec {p : Params} {z y : Wt} {s' : State} {es v : Bool}
    (h : step M p (enc z) ⟨"complete", [boolV es, boolV v]⟩ = some s') (hy : s' = enc y) :
    z.written = false ∧ es = true ∧ v = true ∧ y.written = true := by
  subst hy
  unpack_step step_complete at h with hg
  exact ⟨hg.1, hg.2.1, hg.2.2, rfl⟩

theorem complete_refused (p : Params) (z : Wt) (es v : Bool) (h : es = false ∨ v = false) :
    step M p (enc z) ⟨"complete", [boolV es, boolV v]⟩ = none := by
  rw [step_complete]; rcases h with rfl | rfl <;> simp

theorem reconcile_recorded_skips_git (p : Params) (z : Wt) (hw : z.written = true) :
    step M p (enc z) ⟨"reconcile", [boolV true, boolV true, boolV false]⟩ = some (enc z) := by
  rw [step_reconcile]; obtain ⟨w⟩ := z; simp at hw; subst hw; simp

theorem reconcile_needs_git (p : Params) (z : Wt) (c va : Bool) (h : z.written = false ∨ c = false) :
    step M p (enc z) ⟨"reconcile", [boolV c, boolV va, boolV false]⟩ = none := by
  rw [step_reconcile]
  rcases h with h | h <;> simp [h]

theorem reconcile_invalid_refused (p : Params) (z : Wt) (hw : z.written = true) (c v : Bool) :
    step M p (enc z) ⟨"reconcile", [boolV c, boolV false, boolV v]⟩ = none := by
  rw [step_reconcile]; simp [hw]

theorem reconcile_writes {p : Params} {z y : Wt} {s' : State} {va : Bool}
    (h : step M p (enc z) ⟨"reconcile", [boolV true, boolV va, boolV true]⟩ = some s') (hy : s' = enc y) :
    y.written = true := by
  subst hy
  unpack_step step_reconcile at h with hg
  simp

end KanderFormal.Proofs.WrapUpWitness

import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientReviewPair

namespace KanderFormal.Proofs.ClientReviewPair

open KanderFormal KanderFormal.Machines.ClientReviewPair KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := clientReviewPairMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

def enc (n : Nat) : State := [("phase", enumV n)]

theorem reachable_phase {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ n, s = enc n ∧ n < 12 := by
  obtain ⟨hn, hc⟩ := cert.reachable h
  match s, hn with
  | [(_, v)], hn =>
    simp [clientReviewPairMachine] at hn
    subst_vars
    obtain ⟨n, rfl, hn⟩ := conforms_field_enum hc (f := "phase") (v := v) (by simp [lookup]) rfl rfl
    exact ⟨n, rfl, hn⟩

theorem start_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"start", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ ((!first) && (!second)) then some (enc 1) else none := by
  kander_step_simp [enc]

theorem both_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"both", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ (first && second) then some (enc 6) else none := by
  kander_step_simp [enc]

theorem loneFirst_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"loneFirst", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ (first && (!second)) then some (enc 7) else none := by
  kander_step_simp [enc]

theorem loneSecond_spec (pm : Params) (n : Nat) (first second : Bool) :
    step M pm (enc n) ⟨"loneSecond", [boolV first, boolV second]⟩ =
      if (n = 0) ∧ ((!first) && second) then some (enc 8) else none := by
  kander_step_simp [enc]

theorem authorizeFirst_spec (pm : Params) (n : Nat) (authorized : Bool) :
    step M pm (enc n) ⟨"authorizeFirst", [boolV authorized]⟩ =
      if (n = 1) ∧ authorized then some (enc 2) else none := by
  kander_step_simp [enc]

theorem authorizeSecond_spec (pm : Params) (n : Nat) (authorized : Bool) :
    step M pm (enc n) ⟨"authorizeSecond", [boolV authorized]⟩ =
      if (n = 2) ∧ authorized then some (enc 3) else none := by
  kander_step_simp [enc]

theorem prepareFirst_spec (pm : Params) (n : Nat) (fresh matching : Bool) :
    step M pm (enc n) ⟨"prepareFirst", [boolV fresh, boolV matching]⟩ =
      if (n = 3) ∧ (fresh && matching) then some (enc 4) else none := by
  kander_step_simp [enc]

theorem prepareSecond_spec (pm : Params) (n : Nat) (fresh matching : Bool) :
    step M pm (enc n) ⟨"prepareSecond", [boolV fresh, boolV matching]⟩ =
      if (n = 4) ∧ (fresh && matching) then some (enc 5) else none := by
  kander_step_simp [enc]

theorem launch_spec (pm : Params) (n : Nat) (bothReady : Bool) :
    step M pm (enc n) ⟨"launch", [boolV bothReady]⟩ =
      if (n = 5) ∧ bothReady then some (enc 10) else none := by
  kander_step_simp [enc]

theorem replay_spec (pm : Params) (n : Nat) (freshFirst freshSecond : Bool) :
    step M pm (enc n) ⟨"replay", [boolV freshFirst, boolV freshSecond]⟩ =
      if (n = 6) ∧ ((!freshFirst) && (!freshSecond)) then some (enc 11) else none := by
  kander_step_simp [enc]

theorem recover_spec (pm : Params) (n : Nat) (matching unfinished unpublished independent : Bool) :
    step M pm (enc n) ⟨"recover", [boolV matching, boolV unfinished, boolV unpublished, boolV independent]⟩ =
      if (n = 4 ∨ n = 7 ∨ n = 8) ∧ (matching && (unfinished || (unpublished || independent))) then some (enc 9) else none := by
  kander_step_simp [enc]

theorem retire_spec (pm : Params) (n : Nat) (fresh matching : Bool) :
    step M pm (enc n) ⟨"retire", [boolV fresh, boolV matching]⟩ =
      if (n = 9) ∧ ((!fresh) && matching) then some (enc 11) else none := by
  kander_step_simp [enc]

theorem launch_requires_both {pm : Params} {s t : State} (h : Reachable M pm s)
    {ready : Bool} (e : step M pm s ⟨"launch", [boolV ready]⟩ = some t) :
    s = enc 5 ∧ t = enc 10 ∧ ready := by
  obtain ⟨n, rfl, _⟩ := reachable_phase h
  rw [launch_spec] at e
  obtain ⟨hg, rfl⟩ := ite_some_enc e
  simp_all

theorem no_prepare_before_authority (pm : Params) (n : Nat) (hn : n < 3) (f m : Bool) :
    step M pm (enc n) ⟨"prepareFirst", [boolV f, boolV m]⟩ = none := by
  rw [prepareFirst_spec]; simp [Nat.ne_of_lt hn]

def retireLone : List Event :=
  [⟨"recover", [boolV true, boolV true, boolV false, boolV false]⟩,
   ⟨"retire", [boolV false, boolV true]⟩]

theorem one_sided_recovery (pm : Params) :
    retireLone.foldlM (step M pm) (enc 4) = some (enc 11) ∧
    retireLone.foldlM (step M pm) (enc 7) = some (enc 11) ∧
    retireLone.foldlM (step M pm) (enc 8) = some (enc 11) :=
  ⟨rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_phase,
  ``launch_requires_both,
  ``no_prepare_before_authority,
  ``one_sided_recovery,
  ``start_spec,
  ``both_spec,
  ``loneFirst_spec,
  ``loneSecond_spec,
  ``authorizeFirst_spec,
  ``authorizeSecond_spec,
  ``prepareFirst_spec,
  ``prepareSecond_spec,
  ``launch_spec,
  ``replay_spec,
  ``recover_spec,
  ``retire_spec]

end KanderFormal.Proofs.ClientReviewPair

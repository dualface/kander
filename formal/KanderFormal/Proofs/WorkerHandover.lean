import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.WorkerHandover

namespace KanderFormal.Proofs.WorkerHandover

open KanderFormal KanderFormal.Machines.WorkerHandover KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := workerHandoverMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

def enc (n : Nat) : State := [("phase", enumV n)]

theorem reachable_phase {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ n, s = enc n ∧ n < 17 := by
  obtain ⟨hn, hc⟩ := cert.reachable h
  match s, hn with
  | [(_, v)], hn =>
    simp [workerHandoverMachine] at hn
    subst_vars
    obtain ⟨n, rfl, hn⟩ := conforms_field_enum hc (f := "phase") (v := v) (by simp [lookup]) rfl rfl
    exact ⟨n, rfl, hn⟩

theorem drainRenewals_spec (pm : Params) (n : Nat) (idle probePassed marksClear : Bool) :
    step M pm (enc n) ⟨"drainRenewals", [boolV idle, boolV probePassed, boolV marksClear]⟩ =
      if idle = true ∧ probePassed = true ∧ marksClear = true ∧ n = 0 then some (enc 1) else none := by
  kander_step_simp [enc]

theorem stopHost_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"stopHost", []⟩ =
      if n = 1 then some (enc 2) else none := by
  kander_step_simp [enc]

theorem stopPolicy_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"stopPolicy", []⟩ =
      if n = 2 then some (enc 3) else none := by
  kander_step_simp [enc]

theorem stopObservers_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"stopObservers", []⟩ =
      if n = 3 then some (enc 4) else none := by
  kander_step_simp [enc]

theorem stopReclaim_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"stopReclaim", []⟩ =
      if n = 4 then some (enc 5) else none := by
  kander_step_simp [enc]

theorem stopEnvironment_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"stopEnvironment", []⟩ =
      if n = 5 then some (enc 6) else none := by
  kander_step_simp [enc]

theorem stopLog_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"stopLog", []⟩ =
      if n = 6 then some (enc 7) else none := by
  kander_step_simp [enc]

theorem releaseLock_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"releaseLock", []⟩ =
      if n = 7 then some (enc 8) else none := by
  kander_step_simp [enc]

theorem retakeLock_spec (pm : Params) (n : Nat) (acquired : Bool) :
    step M pm (enc n) ⟨"retakeLock", [boolV acquired]⟩ =
      if acquired = true ∧ n = 8 then some (enc 9) else none := by
  kander_step_simp [enc]

theorem startLog_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"startLog", []⟩ =
      if n = 9 then some (enc 10) else none := by
  kander_step_simp [enc]

theorem startRenewals_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"startRenewals", []⟩ =
      if n = 10 then some (enc 11) else none := by
  kander_step_simp [enc]

theorem startPolicy_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"startPolicy", []⟩ =
      if n = 11 then some (enc 12) else none := by
  kander_step_simp [enc]

theorem startEnvironment_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"startEnvironment", []⟩ =
      if n = 12 then some (enc 13) else none := by
  kander_step_simp [enc]

theorem startReclaim_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"startReclaim", []⟩ =
      if n = 13 then some (enc 14) else none := by
  kander_step_simp [enc]

theorem startHost_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"startHost", []⟩ =
      if n = 14 then some (enc 15) else none := by
  kander_step_simp [enc]

theorem resumeObservers_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"resumeObservers", []⟩ =
      if n = 15 then some (enc 0) else none := by
  kander_step_simp [enc]

theorem retire_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"retire", []⟩ =
      if n = 8 then some (enc 16) else none := by
  kander_step_simp [enc]

def path (xs : List Event) (n : Nat := 0) : Option State :=
  xs.foldlM (step M (fun _ => 0)) (enc n)

def drain : List Event :=
  [⟨"drainRenewals", [boolV true, boolV true, boolV true]⟩, ⟨"stopHost", []⟩, ⟨"stopPolicy", []⟩, ⟨"stopObservers", []⟩, ⟨"stopReclaim", []⟩, ⟨"stopEnvironment", []⟩, ⟨"stopLog", []⟩, ⟨"releaseLock", []⟩]

def restore : List Event :=
  [⟨"retakeLock", [boolV true]⟩, ⟨"startLog", []⟩, ⟨"startRenewals", []⟩, ⟨"startPolicy", []⟩, ⟨"startEnvironment", []⟩, ⟨"startReclaim", []⟩, ⟨"startHost", []⟩, ⟨"resumeObservers", []⟩]

set_option maxRecDepth 4096 in
theorem recovery : path (drain ++ restore) = some (enc 0) ∧
    path (drain ++ [⟨"retire", []⟩]) = some (enc 16) :=
  ⟨rfl, rfl⟩

theorem release_only_after_drain {pm : Params} {s s' : State} (hr : Reachable M pm s)
    (h : step M pm s ⟨"releaseLock", []⟩ = some s') :
    s = enc 7 ∧ s' = enc 8 := by
  obtain ⟨n, rfl, _⟩ := reachable_phase hr
  rw [releaseLock_spec] at h
  obtain ⟨rfl, rfl⟩ := ite_some_enc h
  exact ⟨rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped, ``reachable_phase, ``release_only_after_drain, ``recovery,
  ``drainRenewals_spec,
  ``stopHost_spec,
  ``stopPolicy_spec,
  ``stopObservers_spec,
  ``stopReclaim_spec,
  ``stopEnvironment_spec,
  ``stopLog_spec,
  ``releaseLock_spec,
  ``retakeLock_spec,
  ``startLog_spec,
  ``startRenewals_spec,
  ``startPolicy_spec,
  ``startEnvironment_spec,
  ``startReclaim_spec,
  ``startHost_spec,
  ``resumeObservers_spec,
  ``retire_spec]

end KanderFormal.Proofs.WorkerHandover

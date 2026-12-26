import KanderFormal.Obligations
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientPublicationRoute

namespace KanderFormal.Proofs.ClientPublicationRoute

open KanderFormal KanderFormal.Machines.ClientPublicationRoute KanderFormal.Proofs.ProofKit

theorem route_typed : publicationRoute.wellTyped = true := by decide
theorem checks_typed : checks.wellTyped = true := by decide

def stage (i : Nat) : State := [("phase", enumV i)]
def verdict (i : Nat) : State := [("result", enumV i)]

theorem route_shape {p : Params} {s : State} (h : Reachable publicationRoute p s) :
    ∃ i, s = stage i ∧ i < 4 := by
  have valid : publicationRoute.StateConforms p s := by
    induction h with
    | init => exact initial_conforms route_typed p
    | step _ _ hs ih => exact step_preserves_conforms ih hs
  obtain ⟨hn, hc⟩ := valid
  match s, hn with
  | [(_, v)], hn =>
    simp [publicationRoute] at hn
    subst_vars
    obtain ⟨i, rfl, hi⟩ := conforms_field_enum hc (f := "phase") (v := v) (by simp [lookup]) rfl rfl
    exact ⟨i, rfl, hi⟩

theorem checks_shape {p : Params} {s : State} (h : Reachable checks p s) :
    ∃ i, s = verdict i ∧ i < 8 := by
  have valid : checks.StateConforms p s := by
    induction h with
    | init => exact initial_conforms checks_typed p
    | step _ _ hs ih => exact step_preserves_conforms ih hs
  obtain ⟨hn, hc⟩ := valid
  match s, hn with
  | [(_, v)], hn =>
    simp [checks] at hn
    subst_vars
    obtain ⟨i, rfl, hi⟩ := conforms_field_enum hc (f := "result") (v := v) (by simp [lookup]) rfl rfl
    exact ⟨i, rfl, hi⟩

theorem step_single (p : Params) (i : Nat) (direct stale : Bool) :
    step publicationRoute p (stage i) ⟨"single", [boolV direct, boolV stale]⟩ =
      if i = 0 then some (stage (if direct || stale then 1 else 2)) else none := by
  kander_step_simp [stage]
  cases direct <;> cases stale <;> simp

theorem step_replay (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"replay", []⟩ =
      if i = 0 then some (stage 3) else none := by
  kander_step_simp [stage]

def historyEvent (n : Nat) (locked valid add present : Bool) : Event :=
  ⟨"history", [natV n, boolV locked, boolV valid, boolV add, boolV present]⟩

theorem history_spec (p : Params) (i n : Nat) (locked valid add present : Bool) :
    step checks p (verdict i) (historyEvent n locked valid add present) =
      if n ≤ p "limit" ∧ locked ∧ valid then
        some (verdict (if add && !present then (if n < p "limit" then 3 else 0) else 2))
      else none := by
  kander_step_simp [historyEvent, verdict]
  by_cases hl : n ≤ p "limit" <;> by_cases ht : n < p "limit" <;>
    cases locked <;> cases valid <;> cases add <;> cases present <;> simp [hl, ht]

theorem material_spec (p : Params) (i : Nat) (locked found same : Bool) :
    step checks p (verdict i) ⟨"material", [boolV locked, boolV found, boolV same]⟩ =
      some (verdict (if locked then (if found then (if same then 2 else 0) else 4) else 0)) := by
  cases locked <;> cases found <;> cases same <;> rfl

theorem legacy_spec (p : Params) (i : Nat) (hit isPrepare recorded : Bool) :
    step checks p (verdict i) ⟨"legacy", [boolV hit, boolV isPrepare, boolV recorded]⟩ =
      some (verdict (if !hit && isPrepare && recorded then 1 else 0)) := by
  cases hit <;> cases isPrepare <;> cases recorded <;> rfl

theorem candidate_spec (p : Params) (i : Nat) (operation same published : Bool) :
    step checks p (verdict i) ⟨"candidate", [boolV operation, boolV same, boolV published]⟩ =
      some (verdict (if operation && same then (if published then 5 else 6) else 0)) := by
  cases operation <;> cases same <;> cases published <;> rfl

theorem approval_spec (p : Params) (i : Nat) (found digest revision generation : Bool) :
    step checks p (verdict i) ⟨"approval", [boolV found, boolV digest, boolV revision, boolV generation]⟩ =
      some (verdict (if found && digest && revision && generation then 1 else 0)) := by
  cases found <;> cases digest <;> cases revision <;> cases generation <;> rfl

theorem live_spec (p : Params) (i : Nat) (active standing : Bool) :
    step checks p (verdict i) ⟨"live", [boolV active, boolV standing]⟩ =
      some (verdict (if active then (if standing then 1 else 0) else 6)) := by
  cases active <;> cases standing <;> rfl

theorem current_spec (p : Params) (i : Nat) (standing revision generation : Bool) :
    step checks p (verdict i) ⟨"current", [boolV standing, boolV revision, boolV generation]⟩ =
      some (verdict (if standing && revision && generation then 1 else 0)) := by
  cases standing <;> cases revision <;> cases generation <;> rfl

theorem recheck_spec (p : Params) (i : Nat) (released one same : Bool) :
    step checks p (verdict i) ⟨"recheck", [boolV released, boolV one, boolV same]⟩ =
      some (verdict (if !released && one && same then 1 else 0)) := by
  cases released <;> cases one <;> cases same <;> rfl

theorem confirmTarget_spec (p : Params) (i : Nat) (available inSet : Bool) :
    step checks p (verdict i) ⟨"confirmTarget", [boolV available, boolV inSet]⟩ =
      some (verdict (if available then (if inSet then 7 else 6) else 0)) := by
  cases available <;> cases inSet <;> rfl

def routeAudited : List Lean.Name := [
  ``route_typed, ``route_shape, ``step_single, ``step_replay]

def checksAudited : List Lean.Name := [
  ``checks_typed, ``checks_shape, ``history_spec, ``material_spec, ``legacy_spec,
  ``candidate_spec, ``approval_spec, ``live_spec, ``current_spec, ``recheck_spec, ``confirmTarget_spec]

end KanderFormal.Proofs.ClientPublicationRoute

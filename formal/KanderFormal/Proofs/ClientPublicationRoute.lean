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
    ∃ i, s = stage i ∧ i < 11 := by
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
    ∃ i, s = verdict i ∧ i < 9 := by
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

theorem step_single (p : Params) (i : Nat) (direct coordinator stale disposition : Bool) :
    step publicationRoute p (stage i) ⟨"single", [boolV direct, boolV coordinator, boolV stale, boolV disposition]⟩ =
      if i = 0 ∨ i = 1 then some (stage (if direct then 2 else if coordinator && !disposition then 1 else if stale then 2 else 3)) else none := by
  kander_step_simp [stage]
  cases direct <;> cases coordinator <;> cases stale <;> cases disposition <;> simp

theorem step_replay (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"replay", []⟩ =
      if i = 0 ∨ i = 1 then some (stage (4)) else none := by
  kander_step_simp [stage]

theorem step_choose (p : Params) (i : Nat) (coordinator : Bool) :
    step publicationRoute p (stage i) ⟨"choose", [boolV coordinator]⟩ =
      if i = 0 ∨ i = 1 then some (stage (if coordinator then 5 else 6)) else none := by
  kander_step_simp [stage]
  cases coordinator <;> simp

theorem step_freeze (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"freeze", []⟩ =
      if i = 6 then some (stage (7)) else none := by
  kander_step_simp [stage]

theorem step_record (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"record", []⟩ =
      if i = 7 then some (stage (8)) else none := by
  kander_step_simp [stage]

theorem step_prepare (p : Params) (i : Nat) (published : Bool) :
    step publicationRoute p (stage i) ⟨"prepare", [boolV published]⟩ =
      if i = 8 then some (stage (if published then 4 else 9)) else none := by
  kander_step_simp [stage]
  cases published <;> simp

theorem step_member (p : Params) (i : Nat) (pending : Bool) :
    step publicationRoute p (stage i) ⟨"member", [boolV pending]⟩ =
      if i = 9 ∨ i = 10 then some (stage (if pending then 10 else i)) else none := by
  kander_step_simp [stage]
  cases pending <;> ite_close

theorem can_submit (p : Params) (i : Nat) :
    evalQuery publicationRoute p (stage i) canSubmit = some (boolV (decide (i = 9))) := by
  kander_step_simp [evalQuery, canSubmit, stage]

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

theorem duplicate_spec (p : Params) (i : Nat) (review generation superseded names : Bool) :
    step checks p (verdict i) ⟨"duplicate", [boolV review, boolV generation, boolV superseded, boolV names]⟩ =
      some (verdict (if review && generation && !superseded && names then 1 else 0)) := by
  cases review <;> cases generation <;> cases superseded <;> cases names <;> rfl

theorem approval_spec (p : Params) (i : Nat) (found digest revision generation : Bool) :
    step checks p (verdict i) ⟨"approval", [boolV found, boolV digest, boolV revision, boolV generation]⟩ =
      some (verdict (if found && digest && revision && generation then 1 else 0)) := by
  cases found <;> cases digest <;> cases revision <;> cases generation <;> rfl

theorem confirmation_spec (p : Params) (i : Nat) (localHolder approved : Bool) :
    step checks p (verdict i) ⟨"confirmation", [boolV localHolder, boolV approved]⟩ =
      some (verdict (if localHolder then 7 else if approved then 6 else 8)) := by
  cases localHolder <;> cases approved <;> rfl

theorem holder_spec (p : Params) (i : Nat) (found lost generation : Bool) :
    step checks p (verdict i) ⟨"holder", [boolV found, boolV lost, boolV generation]⟩ =
      some (verdict (if found && !lost && generation then 1 else 0)) := by
  cases found <;> cases lost <;> cases generation <;> rfl

theorem live_spec (p : Params) (i : Nat) (active standing : Bool) :
    step checks p (verdict i) ⟨"live", [boolV active, boolV standing]⟩ =
      some (verdict (if active then (if standing then 1 else 0) else 6)) := by
  cases active <;> cases standing <;> rfl

theorem current_spec (p : Params) (i : Nat) (standing revision generation : Bool) :
    step checks p (verdict i) ⟨"current", [boolV standing, boolV revision, boolV generation]⟩ =
      some (verdict (if standing && revision && generation then 1 else 0)) := by
  cases standing <;> cases revision <;> cases generation <;> rfl

theorem abandon_spec (p : Params) (i : Nat) (held coordinator : Bool) :
    step checks p (verdict i) ⟨"abandon", [boolV held, boolV coordinator]⟩ =
      some (verdict (if held || coordinator then 1 else 0)) := by
  cases held <;> cases coordinator <;> rfl

theorem recheck_spec (p : Params) (i : Nat) (released one same : Bool) :
    step checks p (verdict i) ⟨"recheck", [boolV released, boolV one, boolV same]⟩ =
      some (verdict (if !released && one && same then 1 else 0)) := by
  cases released <;> cases one <;> cases same <;> rfl

theorem confirmTarget_spec (p : Params) (i : Nat) (available inSet : Bool) :
    step checks p (verdict i) ⟨"confirmTarget", [boolV available, boolV inSet]⟩ =
      some (verdict (if available then (if inSet then 7 else 6) else 0)) := by
  cases available <;> cases inSet <;> rfl

def routeAudited : List Lean.Name := [
  ``route_typed,
  ``route_shape,
  ``can_submit,
  ``step_single,
  ``step_replay,
  ``step_choose,
  ``step_freeze,
  ``step_record,
  ``step_prepare,
  ``step_member]

def checksAudited : List Lean.Name := [
  ``checks_typed,
  ``checks_shape,
  ``history_spec,
  ``material_spec,
  ``legacy_spec,
  ``candidate_spec,
  ``duplicate_spec,
  ``approval_spec,
  ``confirmation_spec,
  ``holder_spec,
  ``live_spec,
  ``current_spec,
  ``abandon_spec,
  ``recheck_spec,
  ``confirmTarget_spec]

end KanderFormal.Proofs.ClientPublicationRoute

import KanderFormal.Obligations
import KanderFormal.Machines.ClientPublicationRoute

/-! Exact state transitions and client observations. The indices below are
the enum order of the two generated kernels. -/
namespace KanderFormal.Proofs.ClientPublicationRoute

open KanderFormal KanderFormal.Machines.ClientPublicationRoute

set_option maxHeartbeats 2000000
set_option maxRecDepth 4096

theorem route_typed : publicationRoute.wellTyped = true := by decide
theorem checks_typed : checks.wellTyped = true := by decide

def stage (i : Nat) : State := [("phase", enumV i)]
def verdict (i : Nat) : State := [("result", enumV i)]

private theorem ty_phase : publicationRoute.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl
private theorem size_phase : publicationRoute.enumSize "phase" = some 11 := rfl
private theorem ctors_phase : publicationRoute.ctorsOf "phase" = some ["initial", "eligible", "direct", "denied", "replayed", "coordinator", "joint", "frozen", "recorded", "prepared", "waiting"] := rfl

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
    obtain ⟨t, ht, c⟩ := hc "phase" v (by simp [lookup])
    cases ty_phase.symm.trans ht
    obtain ⟨i, rfl, hi⟩ := conforms_enum size_phase c
    exact ⟨i, rfl, hi⟩

private theorem ty_result : checks.fieldTy "result" = some (.scalar (.enum "result")) := rfl
private theorem size_result : checks.enumSize "result" = some 9 := rfl
private theorem ctors_result : checks.ctorsOf "result" = some ["deny", "allow", "reuse", "append", "freeze", "replay", "skip", "confirm", "ask"] := rfl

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
    obtain ⟨t, ht, c⟩ := hc "result" v (by simp [lookup])
    cases ty_result.symm.trans ht
    obtain ⟨i, rfl, hi⟩ := conforms_enum size_result c
    exact ⟨i, rfl, hi⟩

macro "pub_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, ty_phase, size_phase, ctors_phase, ty_result, size_result, ctors_result,
      route, flags, openRoute, stage, verdict, atPhase, phase, a, result, lookup,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, natV, evalAssigns, applyUpdates, $ts,*])

private theorem find_single : publicationRoute.findEvent "single" = some single := rfl

theorem step_single (p : Params) (i : Nat) (direct coordinator stale disposition : Bool) :
    step publicationRoute p (stage i) ⟨"single", [boolV direct, boolV coordinator, boolV stale, boolV disposition]⟩ =
      if i = 0 ∨ i = 1 then some (stage (if direct then 2 else if coordinator && !disposition then 1 else if stale then 2 else 3)) else none := by
  cases direct <;> cases coordinator <;> cases stale <;> cases disposition <;> pub_simp [find_single, single]

private theorem find_replay : publicationRoute.findEvent "replay" = some replay := rfl

theorem step_replay (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"replay", []⟩ =
      if i = 0 ∨ i = 1 then some (stage (4)) else none := by
  pub_simp [find_replay, replay]

private theorem find_choose : publicationRoute.findEvent "choose" = some choose := rfl

theorem step_choose (p : Params) (i : Nat) (coordinator : Bool) :
    step publicationRoute p (stage i) ⟨"choose", [boolV coordinator]⟩ =
      if i = 0 ∨ i = 1 then some (stage (if coordinator then 5 else 6)) else none := by
  cases coordinator <;> pub_simp [find_choose, choose]

private theorem find_freeze : publicationRoute.findEvent "freeze" = some freeze := rfl

theorem step_freeze (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"freeze", []⟩ =
      if i = 6 then some (stage (7)) else none := by
  pub_simp [find_freeze, freeze]

private theorem find_record : publicationRoute.findEvent "record" = some record := rfl

theorem step_record (p : Params) (i : Nat) :
    step publicationRoute p (stage i) ⟨"record", []⟩ =
      if i = 7 then some (stage (8)) else none := by
  pub_simp [find_record, record]

private theorem find_prepare : publicationRoute.findEvent "prepare" = some prepare := rfl

theorem step_prepare (p : Params) (i : Nat) (published : Bool) :
    step publicationRoute p (stage i) ⟨"prepare", [boolV published]⟩ =
      if i = 8 then some (stage (if published then 4 else 9)) else none := by
  cases published <;> pub_simp [find_prepare, prepare]

private theorem find_member : publicationRoute.findEvent "member" = some member := rfl

theorem step_member (p : Params) (i : Nat) (pending : Bool) :
    step publicationRoute p (stage i) ⟨"member", [boolV pending]⟩ =
      if i = 9 ∨ i = 10 then some (stage (if pending then 10 else i)) else none := by
  cases pending <;> pub_simp [find_member, member]
  split <;> simp_all <;> omega

theorem can_submit (p : Params) (i : Nat) :
    evalQuery publicationRoute p (stage i) canSubmit = some (boolV (decide (i = 9))) := by
  pub_simp [evalQuery, canSubmit]

private theorem find_history : checks.findEvent "history" = some history := rfl

def historyEvent (n : Nat) (locked valid add present : Bool) : Event :=
  ⟨"history", [natV n, boolV locked, boolV valid, boolV add, boolV present]⟩

/-- Arbitrary ledger lengths and limits, including invalid overfull records,
read-only calls and a repeated append at exactly the limit. -/
theorem history_spec (p : Params) (i n : Nat) (locked valid add present : Bool) :
    step checks p (verdict i) (historyEvent n locked valid add present) =
      if n ≤ p "limit" ∧ locked ∧ valid then
        some (verdict (if add && !present then (if n < p "limit" then 3 else 0) else 2))
      else none := by
  by_cases hl : n ≤ p "limit"
  · cases locked <;> cases valid <;> cases add <;> cases present <;>
      by_cases ht : n < p "limit" <;> pub_simp [historyEvent, find_history, history, hl, ht]
  · pub_simp [historyEvent, find_history, history, hl]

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

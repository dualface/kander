import KanderFormal.Obligations
import KanderFormal.Machines.ReviewMechanical

namespace KanderFormal.Proofs.ReviewMechanical
open KanderFormal KanderFormal.Machines.ReviewMechanical

abbrev M := reviewMechanicalMachine

theorem wellTyped : M.wellTyped = true := by decide

def run (pm : Params) (name : String) (args : List Bool) :=
  step M pm [] ⟨name, args.map boolV⟩

local macro "close_guard" : tactic =>
  `(tactic| first
    | exact Iff.intro (fun _ => by decide) (fun _ => rfl)
    | exact Iff.intro (fun h => by cases h) (fun h => by exfalso; revert h; decide))

theorem unique_key (pm : Params) (unused : Bool) :
    run pm "insertKey" [unused] = some [] ↔ unused := by cases unused <;> close_guard

theorem attribution (pm : Params) (a b c d e : Bool) :
    run pm "attribute" [a,b,c,d,e] = some [] ↔ a ∧ b ∧ c ∧ d ∧ e := by
  cases a <;> cases b <;> cases c <;> cases d <;> cases e <;> close_guard

theorem justification (pm : Params) (a b c d e : Bool) :
    run pm "justify" [a,b,c,d,e] = some [] ↔ a ∧ b ∧ c ∧ d ∧ e := by
  cases a <;> cases b <;> cases c <;> cases d <;> cases e <;> close_guard

theorem valid_scope (pm : Params) (a b c d e : Bool) :
    run pm "scope" [a,b,c,d,e] = some [] ↔ a ∧ b ∧ c ∧ d ∧ e := by
  cases a <;> cases b <;> cases c <;> cases d <;> cases e <;> close_guard

theorem relative_path (pm : Params) (a b c d : Bool) :
    run pm "path" [a,b,c,d] = some [] ↔ a ∧ b ∧ c ∧ d := by
  cases a <;> cases b <;> cases c <;> cases d <;> close_guard

theorem no_unused_key (pm : Params) (exhausted : Bool) :
    run pm "finish" [exhausted] = some [] ↔ exhausted := by
  cases exhausted <;> close_guard

theorem exact_binding (pm : Params) (size equal : Bool) :
    run pm "bindEvidence" [size,equal] = some [] ↔ size ∧ equal := by
  cases size <;> cases equal <;> close_guard

/-- Git evidence must preserve the full ordered sequence, including multiplicity. -/
theorem bound_claims {α : Type} [DecidableEq α] (pm : Params) (xs ys : List α) :
    run pm "bindEvidence" [decide (xs.length = ys.length), decide (xs = ys)] = some [] ↔ xs = ys := by
  rw [exact_binding]
  simp only [decide_eq_true_eq]
  exact ⟨And.right, fun h => ⟨congrArg List.length h, h⟩⟩

def audited : List Lean.Name := [
  ``wellTyped, ``unique_key, ``attribution, ``justification, ``valid_scope,
  ``relative_path, ``no_unused_key, ``exact_binding, ``bound_claims]

end KanderFormal.Proofs.ReviewMechanical

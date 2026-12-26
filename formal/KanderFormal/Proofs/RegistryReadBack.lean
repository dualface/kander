namespace KanderFormal.Proofs.RegistryReadBack

inductive Outcome where
  | replaced
  | kept
  | undecided
  deriving DecidableEq, Repr

def readBack (previous next : Nat) : Option Nat → Outcome
  | none => .undecided
  | some rev => if rev = next then .replaced else if rev = previous then .kept else .undecided

theorem readBack_exact {previous : Nat} {replaced : Bool} {read : Option Nat}
    (faithful : read = none ∨ read = some (if replaced then previous + 1 else previous)) :
    (readBack previous (previous + 1) read = .replaced ↔ replaced = true ∧ read ≠ none) ∧
    (readBack previous (previous + 1) read = .kept ↔ replaced = false ∧ read ≠ none) ∧
    (readBack previous (previous + 1) read = .undecided ↔ read = none) := by
  rcases faithful with rfl | rfl <;> cases replaced <;> simp [readBack]

theorem readBack_other_revision_undecided {previous rev : Nat} (old : rev ≠ previous)
    (new : rev ≠ previous + 1) : readBack previous (previous + 1) (some rev) = .undecided := by
  simp [readBack, old, new]

def audited : List Lean.Name := [
  ``readBack_exact,
  ``readBack_other_revision_undecided
]

end KanderFormal.Proofs.RegistryReadBack

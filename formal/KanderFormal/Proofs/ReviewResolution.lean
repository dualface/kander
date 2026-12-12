import KanderFormal.Proofs.ReviewDisposition

/-! Exact checks for each disposition in a resolution of an off-plan batch.
All six checks are read-only on every assignment and chain state. -/
namespace KanderFormal.Proofs.ReviewDisposition

open KanderFormal KanderFormal.Machines.ReviewDisposition

private theorem find_reference : M.findEvent "resolveReference" = some resolveReference := rfl
private theorem find_decision : M.findEvent "resolveDecision" = some resolveDecision := rfl
private theorem find_status : M.findEvent "resolveStatus" = some resolveStatus := rfl
private theorem find_evidence : M.findEvent "resolveEvidence" = some resolveEvidence := rfl
private theorem find_order : M.findEvent "resolveOrder" = some resolveOrder := rfl
private theorem find_covered : M.findEvent "resolveCovered" = some resolveCovered := rfl

theorem reference_spec (p : Params) (z : Dp) (known seen : Bool) :
    step M p (enc z) ⟨"resolveReference", [boolV known, boolV seen]⟩ =
      if known = true ∧ seen = false then some (enc z) else none := by
  rd_simp [find_reference, resolveReference, resolutionCheck]

theorem covered_spec (p : Params) (z : Dp) (seen : Bool) :
    step M p (enc z) ⟨"resolveCovered", [boolV seen]⟩ =
      if seen then some (enc z) else none := by
  rd_simp [find_covered, resolveCovered, resolutionCheck]

theorem decision_spec (p : Params) (z : Dp) (st : Nat) (gate decision hasFix : Bool) :
    step M p (enc z) ⟨"resolveDecision", [enumV st, boolV gate, boolV decision, boolV hasFix]⟩ =
      if st < 8 ∧ (gate = false ∨ decision = true ∨ st = 1 ∧ hasFix = true) then
        some (enc z) else none := by
  by_cases h : st < 8 <;> rd_simp [h, find_decision, resolveDecision, resolutionCheck] <;> ite_close

theorem resolution_status_spec (p : Params) (z : Dp) (st : Nat) (gate basis : Bool) :
    step M p (enc z) ⟨"resolveStatus", [enumV st, boolV gate, boolV basis]⟩ =
      if st < 8 ∧ basis = true ∧ (st = 1 ∨ st = 2 ∨ st = 5 ∧ gate = false) then
        some (enc z) else none := by
  by_cases h : st < 8 <;> rd_simp [h, find_status, resolveStatus, resolutionCheck] <;> ite_close

theorem resolution_evidence_spec (p : Params) (z : Dp) (st : Nat)
    (valid verified hasFix hasVerification : Bool) :
    step M p (enc z) ⟨"resolveEvidence", [enumV st, boolV valid, boolV verified, boolV hasFix,
        boolV hasVerification]⟩ =
      if st < 8 ∧ (if st = 1 then valid = true ∧ verified = true
        else hasFix = false ∧ hasVerification = false) then some (enc z) else none := by
  by_cases h : st < 8 <;> by_cases hf : st = 1 <;>
    rd_simp [h, hf, find_evidence, resolveEvidence, resolutionCheck] <;> ite_close

theorem resolution_order_spec (p : Params) (z : Dp) (st : Nat) (same : Bool) :
    step M p (enc z) ⟨"resolveOrder", [enumV st, boolV same]⟩ =
      if st < 8 ∧ (st ≠ 1 ∨ same = false) then some (enc z) else none := by
  by_cases h : st < 8 <;> rd_simp [h, find_order, resolveOrder, resolutionCheck] <;> ite_close

/-- One finding must pass all disposition checks before any Git edges
are recorded. The assignment and author chain stay intact. -/
theorem resolution_iff (p : Params) (z : Dp) (st : Nat)
    (gate decision basis valid verified hasFix hasVerification same : Bool) :
    (do
      let a ← step M p (enc z) ⟨"resolveDecision", [enumV st, boolV gate, boolV decision, boolV hasFix]⟩
      let b ← step M p a ⟨"resolveStatus", [enumV st, boolV gate, boolV basis]⟩
      let c ← step M p b ⟨"resolveEvidence", [enumV st, boolV valid, boolV verified, boolV hasFix,
        boolV hasVerification]⟩
      step M p c ⟨"resolveOrder", [enumV st, boolV same]⟩) = some (enc z) ↔
      basis = true ∧
      ((st = 1 ∧ valid = true ∧ verified = true ∧ same = false ∧ (gate = false ∨ hasFix = true ∨ decision = true)) ∨
       ((st = 2 ∧ (gate = false ∨ decision = true) ∨ st = 5 ∧ gate = false) ∧
        hasFix = false ∧ hasVerification = false)) := by
  simp [decision_spec, resolution_status_spec, resolution_evidence_spec, resolution_order_spec,
    Option.bind_eq_some_iff, and_assoc]
  grind

def resolutionTheorems : List Lean.Name := [
  ``reference_spec, ``covered_spec, ``decision_spec, ``resolution_status_spec,
  ``resolution_evidence_spec, ``resolution_order_spec, ``resolution_iff
]

end KanderFormal.Proofs.ReviewDisposition

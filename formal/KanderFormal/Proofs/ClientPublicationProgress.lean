import KanderFormal.Proofs.ClientPublicationRoute

namespace KanderFormal.Proofs.ClientPublicationProgress
open KanderFormal KanderFormal.Machines.ClientPublicationRoute KanderFormal.Proofs.ClientPublicationRoute

theorem exclusive_authority (p : Params) (i : Nat) (terminal : i ≠ 0) (direct stale : Bool) :
    step publicationRoute p (stage i) ⟨"replay", []⟩ = none ∧
    step publicationRoute p (stage i) ⟨"single", [boolV direct, boolV stale]⟩ = none := by
  simp [step_replay,step_single,terminal]

theorem no_credential_refused (p : Params) :
    step publicationRoute p (stage 0) ⟨"single", [boolV false, boolV false]⟩ = some (stage 2) := by
  rw [step_single]; rfl

theorem direct_route_iff (p : Params) (direct stale : Bool) :
    step publicationRoute p (stage 0) ⟨"single", [boolV direct, boolV stale]⟩ = some (stage 1) ↔
      direct = true ∨ stale = true := by
  rw [step_single]
  cases direct <;> cases stale <;> decide

theorem replay_candidate_iff (p : Params) (sameOperation sameMaterial published : Bool) :
    step checks p (verdict 0) ⟨"candidate",[boolV sameOperation,boolV sameMaterial,boolV published]⟩ =
      some (verdict 5) ↔ sameOperation = true ∧ sameMaterial = true ∧ published = true := by
  rw [candidate_spec]
  cases sameOperation <;> cases sameMaterial <;> cases published <;> decide

theorem single_confirmation (p : Params) (available member : Bool) :
    step checks p (verdict 0) ⟨"confirmTarget",[boolV available,boolV member]⟩ =
      some (verdict 7) ↔ available = true ∧ member = true := by
  rw [confirmTarget_spec]
  cases available <;> cases member <;> decide

theorem stale_approval_refused (p : Params) (found digest revision : Bool) :
    step checks p (verdict 0) ⟨"approval",[boolV found,boolV digest,boolV revision,boolV false]⟩ =
      some (verdict 0) := by
  simp [approval_spec]

theorem history_append_iff (p : Params) (n : Nat) (locked valid add present : Bool) :
    step checks p (verdict 0) (historyEvent n locked valid add present) = some (verdict 3) ↔
      n < p "limit" ∧ locked ∧ valid ∧ add ∧ present = false := by
  rw [history_spec]
  by_cases h : n < p "limit"
  · have hn : n ≤ p "limit" := by omega
    cases locked <;> cases valid <;> cases add <;> cases present <;> simp [h, hn, verdict, enumV]
  · split <;> cases add <;> cases present <;> simp [h, verdict, enumV]

theorem bounded_append (p : Params) (bound : p "limit" = 256) (n : Nat)
    (locked valid add present : Bool)
    (h : step checks p (verdict 0) (historyEvent n locked valid add present) = some (verdict 3)) :
    n + 1 ≤ 256 ∧ present = false := by
  rw [history_append_iff] at h
  exact ⟨by omega, h.2.2.2.2⟩

theorem retry_locked_records (p : Params) (n : Nat) (hn : n ≤ p "limit") (same : Bool) :
    step checks p (verdict 0) ⟨"material", [boolV true, boolV true, boolV same]⟩ =
      some (verdict (if same then 2 else 0)) ∧
    step checks p (verdict 0) (historyEvent n true true true true) = some (verdict 2) := by
  rw [history_spec, material_spec]
  simp [hn]

theorem legacy_migration (p : Params) (n : Nat) (room : n < p "limit") :
    step checks p (verdict 0) ⟨"legacy", [boolV false, boolV true, boolV true]⟩ = some (verdict 1) ∧
    step checks p (verdict 0) ⟨"candidate", [boolV true, boolV true, boolV true]⟩ = some (verdict 5) ∧
    step checks p (verdict 0) (historyEvent n true true true false) = some (verdict 3) ∧
    step checks p (verdict 0) ⟨"legacy", [boolV true, boolV true, boolV true]⟩ = some (verdict 0) :=
  ⟨by rw [legacy_spec]; rfl, by rw [candidate_spec]; rfl,
   (history_append_iff ..).mpr ⟨room, rfl, rfl, rfl, rfl⟩, by rw [legacy_spec]; rfl⟩

def audited : List Lean.Name := [
  ``exclusive_authority, ``no_credential_refused, ``direct_route_iff, ``replay_candidate_iff,
  ``single_confirmation, ``stale_approval_refused, ``history_append_iff, ``bounded_append,
  ``retry_locked_records, ``legacy_migration]

end KanderFormal.Proofs.ClientPublicationProgress

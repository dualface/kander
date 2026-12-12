import KanderFormal.Proofs.ClientPublicationRoute

/-! Authority exclusion, sticky pending confirmations and recovery at the
independent material, history and server commit cuts. These theorems assume
the lock-protected snapshots and the immutable server replies supplied by Go. -/
namespace KanderFormal.Proofs.ClientPublicationProgress
open KanderFormal KanderFormal.Machines.ClientPublicationRoute KanderFormal.Proofs.ClientPublicationRoute

set_option maxRecDepth 4096
set_option maxHeartbeats 1000000

/-- A saved result cannot displace a direct holder or rescue a stranger.
Conversely a fresh coordinator write never displaces a replay. -/
theorem exclusive_authority (p : Params) (i : Nat)
    (terminal : i = 2 ∨ i = 3 ∨ i = 4 ∨ i = 5) (coordinator : Bool) :
    step publicationRoute p (stage i) ⟨"replay", []⟩ = none ∧
    step publicationRoute p (stage i) ⟨"choose", [boolV coordinator]⟩ = none ∧
    step publicationRoute p (stage i) ⟨"freeze", []⟩ = none := by
  rw [step_replay, step_choose, step_freeze]
  rcases terminal with rfl | rfl | rfl | rfl <;> simp

theorem holder_only_disposition (p : Params) (coordinator : Bool) :
    step publicationRoute p (stage 0)
      ⟨"single", [boolV false, boolV coordinator, boolV false, boolV true]⟩ =
      some (stage 3) := by
  cases coordinator <;> rfl

def scan (p : Params) (s : State) : List Bool → Option State
  | [] => some s
  | b :: bs => (step publicationRoute p s ⟨"member", [boolV b]⟩).bind fun next => scan p next bs

theorem waiting_sticky (p : Params) (bs : List Bool) :
    scan p (stage 10) bs = some (stage 10) := by
  induction bs with
  | nil => rfl
  | cons b bs ih => cases b <;> exact ih

/-- An arbitrary number of later local confirmations cannot erase the first
missing holder. The pending list is for diagnostics only. -/
theorem all_members (p : Params) (bs : List Bool) :
    (do
      let s ← scan p (stage 9) bs
      evalQuery publicationRoute p s canSubmit) = some (boolV (!(bs.contains true))) := by
  induction bs with
  | nil => rfl
  | cons b bs ih =>
    cases b
    · exact ih
    · change (scan p (stage 10) bs).bind (fun s => evalQuery publicationRoute p s canSubmit) = _
      rw [waiting_sticky]
      rfl

theorem joint_progress (p : Params) (published : Bool) :
    (do
      let s ← step publicationRoute p (initial publicationRoute p) ⟨"choose", [boolV false]⟩
      let s ← step publicationRoute p s ⟨"freeze", []⟩
      let s ← step publicationRoute p s ⟨"record", []⟩
      step publicationRoute p s ⟨"prepare", [boolV published]⟩) =
      some (stage (if published then 4 else 9)) := by
  cases published <;> rfl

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

/-- After the material was saved, a retry must use the original bytes.
A conflict cannot replace them. After the ledger write the same ID is
reusable even if other writers subsequently filled all remaining slots. -/
theorem retry_locked_records (p : Params) (n : Nat) (hn : n ≤ p "limit") (same : Bool) :
    step checks p (verdict 0) ⟨"material", [boolV true, boolV true, boolV same]⟩ =
      some (verdict (if same then 2 else 0)) ∧
    step checks p (verdict 0) (historyEvent n true true true true) = some (verdict 2) := by
  rw [history_spec, material_spec]
  simp [hn]

/-- On a version-keyed prepare hit the immutable publication can migrate
once. The next attempt reads the new key, never looking up legacy again. -/
theorem legacy_migration (p : Params) (n : Nat) (room : n < p "limit") :
    step checks p (verdict 0) ⟨"legacy", [boolV false, boolV true, boolV true]⟩ = some (verdict 1) ∧
    step checks p (verdict 0) ⟨"candidate", [boolV true, boolV true, boolV true]⟩ = some (verdict 5) ∧
    step checks p (verdict 0) (historyEvent n true true true false) = some (verdict 3) ∧
    step checks p (verdict 0) ⟨"legacy", [boolV true, boolV true, boolV true]⟩ = some (verdict 0) := by
  exact ⟨rfl, rfl, (history_append_iff ..).mpr ⟨room, rfl, rfl, rfl, rfl⟩, rfl⟩

/-- Changed wording or a completed answer does not authorize a second
request naming the same publication for the same generation. -/
theorem deduplicate (p : Params) (superseded : Bool) :
    step checks p (verdict 0)
      ⟨"duplicate", [boolV true, boolV true, boolV superseded, boolV true]⟩ =
        some (verdict (if superseded then 0 else 1)) := by
  cases superseded <;> rfl

def audited : List Lean.Name := [
  ``exclusive_authority, ``holder_only_disposition, ``waiting_sticky, ``all_members, ``joint_progress,
  ``history_append_iff, ``bounded_append, ``retry_locked_records, ``legacy_migration, ``deduplicate]

end KanderFormal.Proofs.ClientPublicationProgress

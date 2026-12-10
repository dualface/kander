import KanderFormal.Machines.JournalDecode
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for the journal directory classification and record validation
decision-table kernel (`Machines.JournalDecode`).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay (all 100 input tuples)
   and source SHA-256 verification in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/board/journal_layout.go`: shared/exclusive
   `journal.lock` serialization, accurate directory entry kinds and symlink/reparse
   rejection in `internal/fs`, regex filename matching, and JSON unmarshaling. -/
namespace KanderFormal.Proofs.JournalDecode

open KanderFormal KanderFormal.Machines.JournalDecode KanderFormal.Proofs.Scalar

private abbrev M := journalDecodeMachine
private def p0 : Params := fun _ => 0

theorem wellTyped : M.wellTyped = true := by decide

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s

theorem init (p : Params) : Inv p (initial M p) :=
  initial_conforms wellTyped p

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' :=
  step_preserves_conforms hi hstep

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Total decision-table evaluators and exact specifications -/

def runDecodeRecord (schemaOk nameMatches : Bool) (phase partition : Fin 3) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"decodeRecord", [
    boolV schemaOk,
    boolV nameMatches,
    enumV phase.val,
    enumV partition.val
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 3

def expectedDecodeRecord (schemaOk nameMatches : Bool) (phase partition : Fin 3) : Nat :=
  if schemaOk && nameMatches && (phase.val != 2) && !((partition.val == 2) && (phase.val != 1))
  then 0 else 3

theorem decodeRecord_spec (schemaOk nameMatches : Bool) (phase partition : Fin 3) :
    runDecodeRecord schemaOk nameMatches phase partition =
      expectedDecodeRecord schemaOk nameMatches phase partition := by
  match phase, partition with
  | ⟨0, _⟩, ⟨0, _⟩ | ⟨0, _⟩, ⟨1, _⟩ | ⟨0, _⟩, ⟨2, _⟩
  | ⟨1, _⟩, ⟨0, _⟩ | ⟨1, _⟩, ⟨1, _⟩ | ⟨1, _⟩, ⟨2, _⟩
  | ⟨2, _⟩, ⟨0, _⟩ | ⟨2, _⟩, ⟨1, _⟩ | ⟨2, _⟩, ⟨2, _⟩ =>
    cases schemaOk <;> cases nameMatches <;> rfl

/-- The `committed` partition (`partition = 2`) rejects every record whose phase
is not `"committed"` (`phase ≠ 1`). -/
theorem committed_partition_rejects_non_committed (schemaOk nameMatches : Bool)
    (phase : Fin 3) (hne : phase.val ≠ 1) :
    runDecodeRecord schemaOk nameMatches phase ⟨2, by decide⟩ = 3 := by
  rw [decodeRecord_spec]
  match phase with
  | ⟨0, _⟩ | ⟨2, _⟩ => cases schemaOk <;> cases nameMatches <;> rfl
  | ⟨1, _⟩ => exact absurd rfl hne

def runEntryClassify (inRoot isPartitionDir isTempFile isRegularFile nameValid duplicate : Bool) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"entryClassify", [
    boolV inRoot,
    boolV isPartitionDir,
    boolV isTempFile,
    boolV isRegularFile,
    boolV nameValid,
    boolV duplicate
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 3

def expectedEntryClassify (inRoot isPartitionDir isTempFile isRegularFile nameValid duplicate : Bool) : Nat :=
  if inRoot && isPartitionDir && !isRegularFile then 1
  else if isRegularFile && isTempFile then 2
  else if !isRegularFile || !nameValid || duplicate then 3
  else 0

theorem entryClassify_spec (inRoot isPartitionDir isTempFile isRegularFile nameValid duplicate : Bool) :
    runEntryClassify inRoot isPartitionDir isTempFile isRegularFile nameValid duplicate =
      expectedEntryClassify inRoot isPartitionDir isTempFile isRegularFile nameValid duplicate := by
  cases inRoot <;> cases isPartitionDir <;> cases isTempFile <;>
    cases isRegularFile <;> cases nameValid <;> cases duplicate <;> rfl

/-- Any non-regular entry outside the two root partition subdirectories is
rejected (`action = 3`), and a case-insensitive duplicate regular non-temp
journal file is always rejected. -/
theorem duplicate_or_non_regular_rejected :
    (∀ inRoot isPartitionDir isTempFile nameValid duplicate,
      !(inRoot && isPartitionDir) →
      runEntryClassify inRoot isPartitionDir isTempFile false nameValid duplicate = 3) ∧
    (∀ inRoot isPartitionDir nameValid,
      runEntryClassify inRoot isPartitionDir false true nameValid true = 3) ∧
    (∀ inRoot isPartitionDir isTempFile nameValid duplicate,
      runEntryClassify inRoot isPartitionDir isTempFile false nameValid duplicate ≠ 0 ∧
      runEntryClassify inRoot isPartitionDir isTempFile false nameValid duplicate ≠ 2) := by
  refine ⟨?_, ?_, ?_⟩
  · intro inRoot isPartitionDir isTempFile nameValid duplicate h
    rw [entryClassify_spec]
    cases inRoot <;> cases isPartitionDir <;> cases isTempFile <;> cases nameValid <;> cases duplicate <;>
      simp_all [expectedEntryClassify]
  · intro inRoot isPartitionDir nameValid
    rw [entryClassify_spec]
    cases inRoot <;> cases isPartitionDir <;> cases nameValid <;> rfl
  · intro inRoot isPartitionDir isTempFile nameValid duplicate
    rw [entryClassify_spec]
    cases inRoot <;> cases isPartitionDir <;> cases isTempFile <;> cases nameValid <;> cases duplicate <;>
      decide

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``decodeRecord_spec,
  ``committed_partition_rejects_non_committed,
  ``entryClassify_spec,
  ``duplicate_or_non_regular_rejected
]

end KanderFormal.Proofs.JournalDecode

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.IssueImport

/-
The differential vector alphabet and audited theorems of the issue import
uniqueness machine (`internal/statemachine/issueimport`).
-/
namespace KanderFormal.Registry

open Lean (Name)

/-- Differential vector alphabet for `issueimport`: covers every identity flag,
fast-path index reuse, repeated attempts, every `cardKind` (including known
schema 1, unknown future schema, and corrupt/read errors), and every `decide`
fallback branch. -/
def issueImportEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"validateIdentity", [t, t, t, t, t]⟩,
    ⟨"validateIdentity", [x, t, t, t, t]⟩,
    ⟨"validateIdentity", [t, x, t, t, t]⟩,
    ⟨"validateIdentity", [t, t, x, t, t]⟩,
    ⟨"validateIdentity", [t, t, t, x, t]⟩,
    ⟨"validateIdentity", [t, t, t, t, x]⟩,
    ⟨"fastPathReuse", [t]⟩,
    ⟨"fastPathReuse", [x]⟩,
    ⟨"beginAttempt", []⟩,
    ⟨"inspectCard", [enumV 0]⟩,
    ⟨"inspectCard", [enumV 1]⟩,
    ⟨"inspectCard", [enumV 2]⟩,
    ⟨"inspectCard", [enumV 3]⟩,
    ⟨"inspectCard", [enumV 4]⟩,
    ⟨"decide", [t, t, t]⟩,
    ⟨"decide", [t, t, x]⟩,
    ⟨"decide", [t, x, t]⟩,
    ⟨"decide", [t, x, x]⟩,
    ⟨"decide", [x, t, t]⟩,
    ⟨"decide", [x, x, x]⟩ ]

def issueImportTheorems : List Name := [
  ``KanderFormal.Proofs.IssueImport.wellTyped,
  ``KanderFormal.Proofs.IssueImport.init,
  ``KanderFormal.Proofs.IssueImport.step_inv,
  ``KanderFormal.Proofs.IssueImport.reachable_inv,
  ``KanderFormal.Proofs.IssueImport.unique_anchor_le_one,
  ``KanderFormal.Proofs.IssueImport.no_second_creation_after_anchor,
  ``KanderFormal.Proofs.IssueImport.inspectCard_latched,
  ``KanderFormal.Proofs.IssueImport.existing_known_or_future_schema_always_reuses,
  ``KanderFormal.Proofs.IssueImport.corrupt_attachment_always_refuses,
  ``KanderFormal.Proofs.IssueImport.identity_mismatch_always_refuses,
  ``KanderFormal.Proofs.IssueImport.fast_path_reuse_spec,
  ``KanderFormal.Proofs.IssueImport.id_fallback_deterministic,
  ``KanderFormal.Proofs.IssueImport.board_first_match_reuses,
  ``KanderFormal.Proofs.IssueImport.board_first_error_refuses,
  ``KanderFormal.Proofs.IssueImport.board_existing_any_schema_reuses,
  ``KanderFormal.Proofs.IssueImport.board_corrupt_fails_closed,
  ``KanderFormal.Proofs.IssueImport.board_invalid_identity_refuses,
  ``KanderFormal.Proofs.IssueImport.board_unique_anchor,
  ``KanderFormal.Proofs.IssueImport.neg_control_drop_unknown_schema_match,
  ``KanderFormal.Proofs.IssueImport.neg_control_drop_corrupt_refusal
]

def issueImportEntries : List Entry := [
  { machine := Machines.IssueImport.issueImportMachine
    source := "KanderFormal/Machines/IssueImport.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxAnchors", 1)], [("maxAnchors", 2)]]
      natDomain := []
      events := issueImportEvents
    }
    theorems := issueImportTheorems }
]

end KanderFormal.Registry

import KanderFormal.Semantics

/-! Stateless decision-table kernel for board operation journal directory entry
classification (`journalFilesIn`) and record header validation
(`decodeJournalRecord`) in `internal/board/journal_layout.go`.

Because every transition depends solely on event arguments (`params := []`),
differential vector replay runs exhaustively at `depth := 1` over all 100 input
combinations (36 for `decodeRecord`, 64 for `entryClassify`). -/
namespace KanderFormal.Machines.JournalDecode

open KanderFormal

private def a (n : String) : Expr := .arg n
private def flag (n : String) : ArgDecl := ⟨n, .scalar .bool⟩
private def act (v : String) : Expr := .enumLit "entryAction" v
private def phaseIs (c : String) : Expr := .cmp .eq (a "phase") (.enumLit "recordPhase" c)
private def phaseNe (c : String) : Expr := .cmp .ne (a "phase") (.enumLit "recordPhase" c)
private def partIs (c : String) : Expr := .cmp .eq (a "partition") (.enumLit "partitionKind" c)

/-- Validate a decoded `OperationRecord` against its partition and filename
(`decodeJournalRecord` in `internal/board/journal_layout.go`). -/
def decodeRecordEvent : EventDecl where
  name := "decodeRecord"
  args := [
    flag "schemaOk",
    flag "nameMatches",
    ⟨"phase", .scalar (.enum "recordPhase")⟩,
    ⟨"partition", .scalar (.enum "partitionKind")⟩
  ]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite
      (.and (a "schemaOk")
        (.and (a "nameMatches")
          (.and (phaseNe "other")
            (.not (.and (partIs "committed") (phaseNe "committed"))))))
      (act "allow")
      (act "rejectInvalid")
  )]

/-- Classify one directory entry inside `.kander/operations/`, `pending/`, or
`committed/` (`journalFilesIn` in `internal/board/journal_layout.go`). -/
def entryClassifyEvent : EventDecl where
  name := "entryClassify"
  args := [
    flag "inRoot",
    flag "isPartitionDir",
    flag "isTempFile",
    flag "isRegularFile",
    flag "nameValid",
    flag "duplicate"
  ]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (.and (a "inRoot") (.and (a "isPartitionDir") (.not (a "isRegularFile"))))
      (act "skipPartitionDir")
      (.ite (.and (a "isRegularFile") (a "isTempFile"))
        (act "skipTemp")
        (.ite (.or (.not (a "isRegularFile")) (.or (.not (a "nameValid")) (a "duplicate")))
          (act "rejectInvalid")
          (act "allow")))
  )]

def journalDecodeMachine : Machine where
  name := "journaldecode"
  enums := [
    ⟨"recordPhase", ["prepared", "committed", "other"]⟩,
    ⟨"partitionKind", ["legacy", "pending", "committed"]⟩,
    ⟨"entryAction", ["allow", "skipPartitionDir", "skipTemp", "rejectInvalid"]⟩
  ]
  params := []
  fields := [⟨"action", .scalar (.enum "entryAction"), enumV 0⟩]
  events := [decodeRecordEvent, entryClassifyEvent]
  queries := []

end KanderFormal.Machines.JournalDecode

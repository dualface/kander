import KanderFormal.Semantics

/-! Stateless decision-table kernel for M14 archive pruning entry guards
(`internal/board/prune.go`):
- `settleBackupEntry` (64 combinations): classifies every entry of
  `00000000-prune-group/compaction-backups/` without following links, ensuring
  invalid-name symlinks record a failure that blocks `clearPruneIntents`,
  valid-name non-regular entries are never deleted and mark the run `stuck`
  unless both `run.json` and `runs/<id>` are gone, and regular backups either
  restore a missing primary receipt or remove redundant/orphan backups.
- `stuckReadGate` (4 combinations): aborts before writing any `pruneReceipt`
  or deleting any file whenever a `stuck` run could not be read during planning.
- `groupControlGate` (8 combinations): permanently exempts all reserved
  `00000000-*` control groups (including `ResidualControlGroup`) from archive
  checkpoint deletion.

Because every transition depends solely on event arguments (`params := []`),
differential vectors run exhaustively at `depth := 1` over all 76 tuples. -/
namespace KanderFormal.Machines.ArchivePruneGuards

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def actLit (c : String) : Expr := .enumLit "backupAction" c

/-- Classify one directory entry listed by `settleCompactionBackups`
(`internal/board/prune.go:323-382`). -/
def settleBackupEntryEvent : EventDecl where
  name := "settleBackupEntry"
  args := [
    boolArg "validRunID",
    boolArg "isRegularFile",
    boolArg "isLink",
    boolArg "runFileExists",
    boolArg "runDirExists",
    boolArg "receiptPresent"
  ]
  guard := .boolLit true
  assigns := [
    ("backupDecision",
      .ite (notE (a "validRunID"))
        (.ite (a "isLink") (actLit "failInvalidLink") (actLit "ignoreEntry"))
        (.ite (orE (notE (a "isRegularFile")) (a "isLink"))
          (.ite (orE (a "runFileExists") (a "runDirExists"))
            (actLit "failNonRegularStuck")
            (actLit "failNonRegularGone"))
          (.ite (a "runFileExists")
            (.ite (a "receiptPresent")
              (actLit "removeRedundantBackup")
              (actLit "restoreAndRemoveBackup"))
            (actLit "removeOrphanBackup")))),
    ("marksFailure",
      .ite (notE (a "validRunID"))
        (a "isLink")
        (orE (notE (a "isRegularFile")) (a "isLink"))),
    ("marksStuck",
      andE (a "validRunID")
        (andE (orE (notE (a "isRegularFile")) (a "isLink"))
          (orE (a "runFileExists") (a "runDirExists"))))
  ]

/-- Pre-write gate (`internal/board/prune.go:154-158`): every `stuck` run must
have been read during `planPrune`, otherwise the round aborts with zero writes
and zero deletions. -/
def stuckReadGateEvent : EventDecl where
  name := "stuckReadGate"
  args := [boolArg "isStuck", boolArg "runRead"]
  guard := orE (notE (a "isStuck")) (a "runRead")
  assigns := []

/-- Group checkpoint deletion gate (`internal/board/prune.go:613-630`): a group
directory under `.kander/groups/` may be pruned only when it matches the task
group spelling, does not carry the reserved `00000000-` prefix (exempting
`00000000-residual-group` and all control groups), and passed
`CompletionEvidence.CheckpointEligible`. -/
def groupControlGateEvent : EventDecl where
  name := "groupControlGate"
  args := [
    boolArg "validGroupName",
    boolArg "reservedPrefix",
    boolArg "checkpointEligible"
  ]
  guard := andE (a "validGroupName") (andE (notE (a "reservedPrefix")) (a "checkpointEligible"))
  assigns := []

/-- Whether the classified backup entry records a failure in `failures`, which
blocks `clearPruneIntents`. -/
def blocksClearIntentQuery : QueryDecl where
  name := "blocksClearIntent"
  ty := .base .bool
  body := f "marksFailure"

/-- Whether the classified backup entry keeps its run in `stuck`. -/
def keepsRunStuckQuery : QueryDecl where
  name := "keepsRunStuck"
  ty := .base .bool
  body := f "marksStuck"

def archivePruneGuardsMachine : Machine where
  name := "archivepruneguards"
  enums := [
    ⟨"backupAction", [
      "ignoreEntry",
      "failInvalidLink",
      "failNonRegularGone",
      "failNonRegularStuck",
      "restoreAndRemoveBackup",
      "removeRedundantBackup",
      "removeOrphanBackup"
    ]⟩
  ]
  params := []
  fields := [
    ⟨"backupDecision", .scalar (.enum "backupAction"), enumV 0⟩,
    ⟨"marksFailure", .scalar .bool, boolV false⟩,
    ⟨"marksStuck", .scalar .bool, boolV false⟩
  ]
  events := [
    settleBackupEntryEvent,
    stuckReadGateEvent,
    groupControlGateEvent
  ]
  queries := [
    blocksClearIntentQuery,
    keepsRunStuckQuery
  ]

end KanderFormal.Machines.ArchivePruneGuards

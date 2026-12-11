import KanderFormal.Semantics

/-! Stateless decision-table kernel for review compaction preflight and receipt
validation guards (`internal/board/compaction.go` and
`internal/board/compaction_receipt.go`):
- `readReceiptFallback` (8 combinations): `readCompactionReceipt` falls back to
  `compaction-backups/` if and only if reading the primary receipt returned no
  error and the primary file did not exist (`err == nil && !ok`). A primary
  read error NEVER falls back to the backup.
- `validateReceipt` (32 combinations): validates schema 1, run ID match,
  non-empty sorted `TaskIDs`, exact member-set equality with the run, and
  valid compacted file entries.
- `compactionPreflight` (4 combinations): requires positive `OlderThan` and no
  pending board transactions (`RequireNoPendingOperations[NoWait]`).

Because every transition depends solely on event arguments (`params := []`),
differential vectors run exhaustively at `depth := 1` over all 44 tuples. -/
namespace KanderFormal.Machines.CompactionGuards

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def fbLit (c : String) : Expr := .enumLit "fallbackAction" c

/-- Decide primary vs backup compaction receipt reading
(`internal/board/compaction_receipt.go:109-117`). A primary read error always
returns `errorNoFallback` and never reads the backup copy. -/
def readReceiptFallbackEvent : EventDecl where
  name := "readReceiptFallback"
  args := [
    boolArg "primaryErr",
    boolArg "primaryExists",
    boolArg "backupExists"
  ]
  guard := .boolLit true
  assigns := [(
    "fallback",
    .ite (a "primaryErr")
      (fbLit "errorNoFallback")
      (.ite (a "primaryExists")
        (fbLit "usePrimary")
        (.ite (a "backupExists")
          (fbLit "useBackup")
          (fbLit "notFound")))
  )]

/-- Validate a parsed `compactionReceipt` and its member binding to a run
(`internal/board/compaction_receipt.go:118-143`). -/
def validateReceiptEvent : EventDecl where
  name := "validateReceipt"
  args := [
    boolArg "schemaOk",
    boolArg "runMatch",
    boolArg "tasksSortedNonEmpty",
    boolArg "tasksEqualRun",
    boolArg "filesValid"
  ]
  guard := andE (a "schemaOk")
    (andE (a "runMatch")
      (andE (a "tasksSortedNonEmpty")
        (andE (a "tasksEqualRun") (a "filesValid"))))
  assigns := []

/-- Entry preflight for `CompactReviewRuns` and `compactionRound`
(`internal/board/compaction.go:139-141, 189-196`). -/
def compactionPreflightEvent : EventDecl where
  name := "compactionPreflight"
  args := [
    boolArg "olderThanPositive",
    boolArg "txPending"
  ]
  guard := andE (a "olderThanPositive") (notE (a "txPending"))
  assigns := []

/-- Whether `readReceiptFallback` selected the backup copy. -/
def usedBackupQuery : QueryDecl where
  name := "usedBackup"
  ty := .base .bool
  body := eqE (f "fallback") (fbLit "useBackup")

/-- Whether `readReceiptFallback` failed closed on a primary read error. -/
def fallbackBlockedQuery : QueryDecl where
  name := "fallbackBlocked"
  ty := .base .bool
  body := eqE (f "fallback") (fbLit "errorNoFallback")

def compactionGuardsMachine : Machine where
  name := "compactionguards"
  enums := [
    ⟨"fallbackAction", ["notFound", "usePrimary", "useBackup", "errorNoFallback"]⟩
  ]
  params := []
  fields := [
    ⟨"fallback", .scalar (.enum "fallbackAction"), enumV 0⟩
  ]
  events := [
    readReceiptFallbackEvent,
    validateReceiptEvent,
    compactionPreflightEvent
  ]
  queries := [
    usedBackupQuery,
    fallbackBlockedQuery
  ]

end KanderFormal.Machines.CompactionGuards

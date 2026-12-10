import KanderFormal.Semantics

/-! Stateful decision kernel for board operation journal two-step commits,
partition maintenance, published-operation visibility, pending classification,
and committed-journal retention (`internal/board/journal_layout.go`,
`internal/board/journal_retention.go`, and `internal/board/transaction_log.go`).

One machine instance tracks a single operation record across the seven partition
slots (`absent`, `legacyPrepared`, `legacyCommitted`, `pendingPrepared`,
`pendingCommitted`, `committed`, `pruned`) together with whether migration
staging pins the record (`stagedMigration`) and whether the commit phase has
been marked durable (`published`). -/
namespace KanderFormal.Machines.JournalPartition

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def neE (x y : Expr) : Expr := .cmp .ne x y

def slotLit (c : String) : Expr := .enumLit "slot" c
def slotIs (c : String) : Expr := eqE (f "slot") (slotLit c)
def slotNe (c : String) : Expr := neE (f "slot") (slotLit c)
def pkLit (c : String) : Expr := .enumLit "pendingKind" c
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def legacyExpr : Expr := orE (slotIs "legacyPrepared") (slotIs "legacyCommitted")
def preparedExpr : Expr := orE (slotIs "legacyPrepared") (slotIs "pendingPrepared")
def committedUnpartExpr : Expr := orE (slotIs "legacyCommitted") (slotIs "pendingCommitted")

/-- Stage a new prepared operation record in either the legacy root directory
or the current `pending/` partition. -/
def prepareEvent : EventDecl where
  name := "prepare"
  args := [boolArg "legacy"]
  guard := slotIs "absent"
  assigns := [
    ("slot", .ite (a "legacy") (slotLit "legacyPrepared") (slotLit "pendingPrepared")),
    ("published", .boolLit false)
  ]

/-- Record that `control/migrations/<opID>` currently stages migration evidence
for this operation, pinning it against committed-journal pruning. -/
def stageMigrationEvent : EventDecl where
  name := "stageMigration"
  args := []
  guard := andE (andE (slotNe "absent") (slotNe "pruned")) (notE (f "stagedMigration"))
  assigns := [("stagedMigration", .boolLit true)]

/-- Clear the migration staging pin once its staging directory is gone. -/
def clearMigrationEvent : EventDecl where
  name := "clearMigration"
  args := []
  guard := f "stagedMigration"
  assigns := [("stagedMigration", .boolLit false)]

/-- Two-step commit step 1 (`commitOperation` before `"journal-committed-phase"`):
atomically write `phase="committed"` in place, making the operation visible to
`RequirePublishedOperation` even if the process crashes before renaming into
`committed/`. -/
def markCommittedEvent : EventDecl where
  name := "markCommitted"
  args := []
  guard := preparedExpr
  assigns := [
    ("slot", .ite (slotIs "legacyPrepared") (slotLit "legacyCommitted") (slotLit "pendingCommitted")),
    ("published", .boolLit true)
  ]

/-- Two-step commit step 2 (`commitOperation` after `"journal-committed-phase"`):
rename the committed record into `committed/<opID>.json`. -/
def finishCommitRenameEvent : EventDecl where
  name := "finishCommitRename"
  args := []
  guard := committedUnpartExpr
  assigns := [
    ("slot", slotLit "committed"),
    ("published", .boolLit true)
  ]

/-- Maintenance window gate (`partitionJournalWithCheckpoint`): refuses only
when a record sits in the legacy root partition, active `working`/`review`
cards exist, and the maintenance window was not acknowledged. Records already
in `pending/` (including `pendingCommitted` / `Unpartitioned`) are never blocked. -/
def partitionWindowAllowedEvent : EventDecl where
  name := "partitionWindowAllowed"
  args := [boolArg "maintenance", boolArg "activeCards"]
  guard := notE (andE legacyExpr (andE (notE (a "maintenance")) (a "activeCards")))
  assigns := []

/-- Move one unpartitioned record into its target partition (`legacyPrepared` to
`pendingPrepared`, `legacyCommitted` or `pendingCommitted` to `committed`). -/
def partitionMoveEvent : EventDecl where
  name := "partitionMove"
  args := []
  guard := orE (slotIs "legacyPrepared") committedUnpartExpr
  assigns := [
    ("slot", .ite (slotIs "legacyPrepared") (slotLit "pendingPrepared") (slotLit "committed")),
    ("published", .ite (slotIs "legacyPrepared") (.boolLit false) (.boolLit true))
  ]

/-- Visibility gate (`RequirePublishedOperation`): allows replay of a durable
operation reference only when the operation name and any decoded record are
valid and the operation is not still `prepared`. Both `pendingCommitted`
(`Unpartitioned`), `committed`, `pruned`, and `absent` pass. -/
def requirePublishedEvent : EventDecl where
  name := "requirePublished"
  args := [boolArg "nameValid", boolArg "recordValid"]
  guard := andE (a "nameValid") (andE (a "recordValid") (notE preparedExpr))
  assigns := []

/-- Retention prune (`pruneCommitted`): deletes a record only when staging
enumeration is valid, the record is in `committed/`, lies outside the newest
100 committed records, and is not pinned by `control/migrations/<opID>`. -/
def pruneEvent : EventDecl where
  name := "prune"
  args := [boolArg "stagingValid", boolArg "withinRetention"]
  guard := andE (a "stagingValid") (andE (notE (a "withinRetention"))
    (andE (slotIs "committed") (notE (f "stagedMigration"))))
  assigns := [("slot", slotLit "pruned")]

/-- Classification matching `PendingOperationIDs`: `legacyPrepared` and
`pendingPrepared` are `prepared`; `pendingCommitted` is `unpartitioned`;
`legacyCommitted`, `committed`, `pruned`, and `absent` are `none`. -/
def classifyPendingQuery : QueryDecl where
  name := "classifyPending"
  ty := .base (.enum "pendingKind")
  body := .ite preparedExpr (pkLit "prepared")
    (.ite (slotIs "pendingCommitted") (pkLit "unpartitioned") (pkLit "none"))

/-- Whether the record currently sits in the legacy root operations directory. -/
def isLegacyQuery : QueryDecl where
  name := "isLegacy"
  ty := .base .bool
  body := legacyExpr

/-- Whether the record is still in the `prepared` phase. -/
def isPreparedQuery : QueryDecl where
  name := "isPrepared"
  ty := .base .bool
  body := preparedExpr

/-- Whether the record is protected from retention pruning (outside `committed/`
or pinned by migration staging). -/
def isProtectedFromPruneQuery : QueryDecl where
  name := "isProtectedFromPrune"
  ty := .base .bool
  body := orE (slotNe "committed") (f "stagedMigration")

/-- Whether `RequirePublishedOperation` considers this slot published/visible
(every slot except `legacyPrepared` and `pendingPrepared`). -/
def publishedVisibleQuery : QueryDecl where
  name := "publishedVisible"
  ty := .base .bool
  body := notE preparedExpr

def journalPartitionMachine : Machine where
  name := "journalpartition"
  enums := [
    ⟨"slot", [
      "absent",
      "legacyPrepared",
      "legacyCommitted",
      "pendingPrepared",
      "pendingCommitted",
      "committed",
      "pruned"
    ]⟩,
    ⟨"pendingKind", ["none", "prepared", "unpartitioned"]⟩
  ]
  params := []
  fields := [
    ⟨"slot", .scalar (.enum "slot"), enumV 0⟩,
    ⟨"stagedMigration", .scalar .bool, boolV false⟩,
    ⟨"published", .scalar .bool, boolV false⟩
  ]
  events := [
    prepareEvent,
    stageMigrationEvent,
    clearMigrationEvent,
    markCommittedEvent,
    finishCommitRenameEvent,
    partitionWindowAllowedEvent,
    partitionMoveEvent,
    requirePublishedEvent,
    pruneEvent
  ]
  queries := [
    classifyPendingQuery,
    isLegacyQuery,
    isPreparedQuery,
    isProtectedFromPruneQuery,
    publishedVisibleQuery
  ]

end KanderFormal.Machines.JournalPartition

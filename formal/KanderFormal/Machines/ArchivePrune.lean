import KanderFormal.Semantics

/-! Stateful decision kernel for M14 archive pruning crash recovery
(`internal/board/prune.go`).

Models the real on-disk persistence cuts of one archived review run (both
compacted runs with a compaction receipt `hasReceipt = true` and uncompacted
runs `hasReceipt = false`) and its card-level archive-prune intent:
  compacted:   writePruneReceipt(false, true) -> backupReceipt ->
               removePrimaryReceipt -> removeCopies -> removeRun ->
               removeBackupAfterRun -> clearIntent
  uncompacted: writePruneReceipt(false, false) -> removeCopies ->
               removeRun -> clearIntent

Also models mid-round `stuck` replanning and compaction-receipt rollback
(`markStuckReplan -> restorePrimary -> removeBackupForKept`), orphan-backup
settlement after a crash between `removeRun` and `removeBackupAfterRun`, and
the `requireNoPendingOperations` (`txPending`) preflight gate. -/
namespace KanderFormal.Machines.ArchivePrune

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def neE (x y : Expr) : Expr := .cmp .ne x y
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def recLit (c : String) : Expr := .enumLit "receiptSlot" c
def recIs (c : String) : Expr := eqE (f "receipt") (recLit c)
def recNe (c : String) : Expr := neE (f "receipt") (recLit c)

/-- Persist the merged `pruneReceipt` for affected cards before removing any
evidence, gated by `requireNoPendingOperations` (`txPending = false`).
On the first write (`!pruneReceiptWritten`), records whether the run starts
with a compaction receipt (`hasReceipt = true -> receipt = primary`,
`hasReceipt = false -> receipt = absent`). On restart (`pruneReceiptWritten = true`),
it is idempotent and preserves `hadReceipt` and `receipt`. -/
def writePruneReceiptEvent : EventDecl where
  name := "writePruneReceipt"
  args := [boolArg "txPending", boolArg "hasReceipt"]
  guard := andE (f "intentPresent") (notE (a "txPending"))
  assigns := [
    ("pruneReceiptWritten", .boolLit true),
    ("hadReceipt", .ite (f "pruneReceiptWritten") (f "hadReceipt") (a "hasReceipt")),
    ("receipt",
      .ite (f "pruneReceiptWritten")
        (f "receipt")
        (.ite (a "hasReceipt") (recLit "primary") (recLit "absent")))
  ]

/-- Atomically write `compaction-backups/<run-id>.json` while the primary
compaction receipt still exists (`primary -> both`). On failure, marks the run
`stuck` and records `hadFailure`. -/
def backupReceiptEvent : EventDecl where
  name := "backupReceipt"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent")
    (andE (f "pruneReceiptWritten")
      (andE (notE (f "stuck"))
        (andE (f "runPresent") (andE (f "hadReceipt") (recIs "primary")))))
  assigns := [
    ("receipt", .ite (a "ok") (recLit "both") (recLit "primary")),
    ("stuck", .ite (a "ok") (f "stuck") (.boolLit true)),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Remove the primary `compactions/<run-id>.json` only after its backup is
durably on disk (`both -> backupOnly`). On failure, marks `stuck` and
`hadFailure`. -/
def removePrimaryReceiptEvent : EventDecl where
  name := "removePrimaryReceipt"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent")
    (andE (f "pruneReceiptWritten")
      (andE (notE (f "stuck"))
        (andE (f "runPresent") (andE (f "hadReceipt") (recIs "both")))))
  assigns := [
    ("receipt", .ite (a "ok") (recLit "backupOnly") (recLit "both")),
    ("stuck", .ite (a "ok") (f "stuck") (.boolLit true)),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Replanning keeps this run because it or another run in the same batch/plan
became `stuck` during compaction-receipt or copy removal. Sets `stuck` and
`hadFailure`. -/
def markStuckReplanEvent : EventDecl where
  name := "markStuckReplan"
  args := []
  guard := andE (f "intentPresent")
    (andE (f "pruneReceiptWritten")
      (andE (f "runPresent") (notE (f "stuck"))))
  assigns := [
    ("stuck", .boolLit true),
    ("hadFailure", .boolLit true)
  ]

/-- Restore the primary compaction receipt from its backup (`backupOnly -> both`)
while the run still exists. Used both during mid-round rollback of a kept run
and during startup `settleCompactionBackups` recovery. -/
def restorePrimaryEvent : EventDecl where
  name := "restorePrimary"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent") (andE (f "runPresent") (andE (f "hadReceipt") (recIs "backupOnly")))
  assigns := [
    ("receipt", .ite (a "ok") (recLit "both") (recLit "backupOnly")),
    ("stuck", .ite (a "ok") (f "stuck") (.boolLit true)),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Delete the compaction backup of a surviving run only once primary and backup
both exist (`both -> primary`). Used after restoring primary on rollback or
during `settleCompactionBackups`. -/
def removeBackupForKeptEvent : EventDecl where
  name := "removeBackupForKept"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent") (andE (f "runPresent") (andE (f "hadReceipt") (recIs "both")))
  assigns := [
    ("receipt", .ite (a "ok") (recLit "primary") (recLit "both")),
    ("stuck", .ite (a "ok") (f "stuck") (.boolLit true)),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Remove card-side review copies before removing the control-side run record.
Requires `pruneReceiptWritten`, not `stuck`, and primary compaction receipt
already moved to backup (`hadReceipt = true ∧ receipt = backupOnly`) or absent
for an uncompacted run (`hadReceipt = false ∧ receipt = absent`). -/
def removeCopiesEvent : EventDecl where
  name := "removeCopies"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent")
    (andE (f "pruneReceiptWritten")
      (andE (notE (f "stuck"))
        (andE (f "copiesPresent")
          (andE (f "runPresent")
            (.ite (f "hadReceipt") (recIs "backupOnly") (recIs "absent"))))))
  assigns := [
    ("copiesPresent", .ite (a "ok") (.boolLit false) (.boolLit true)),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Remove the control-side `runs/<run-id>` tree strictly after card copies
are gone. Leaves any compaction backup as an orphan backup until the next
atomic step confirms the run removal succeeded. -/
def removeRunEvent : EventDecl where
  name := "removeRun"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent")
    (andE (f "pruneReceiptWritten")
      (andE (notE (f "stuck"))
        (andE (notE (f "copiesPresent"))
          (andE (f "runPresent")
            (.ite (f "hadReceipt") (recIs "backupOnly") (recIs "absent"))))))
  assigns := [
    ("runPresent", .ite (a "ok") (.boolLit false) (.boolLit true)),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Remove the compaction backup strictly after `runs/<run-id>` is gone
(`backupOnly -> absent`). Covers both normal post-run cleanup and startup
`settleCompactionBackup` orphan-backup cleanup. -/
def removeBackupAfterRunEvent : EventDecl where
  name := "removeBackupAfterRun"
  args := [boolArg "ok"]
  guard := andE (f "intentPresent") (andE (notE (f "runPresent")) (andE (f "hadReceipt") (recIs "backupOnly")))
  assigns := [
    ("receipt", .ite (a "ok") (recLit "absent") (recLit "backupOnly")),
    ("hadFailure", .ite (a "ok") (f "hadFailure") (.boolLit true))
  ]

/-- Clear `00000000-prune-group/pending/<task>.json` only when the round had
zero failures, no run remained stuck, and copies, run, and backup are gone. -/
def clearIntentEvent : EventDecl where
  name := "clearIntent"
  args := []
  guard := andE (f "intentPresent")
    (andE (notE (f "hadFailure"))
      (andE (notE (f "stuck"))
        (andE (notE (f "copiesPresent"))
          (andE (notE (f "runPresent")) (recIs "absent")))))
  assigns := [("intentPresent", .boolLit false)]

/-- Whether a reader of `readCompactionReceipt` finds a compaction receipt via
primary or backup fallback. -/
def receiptReadableQuery : QueryDecl where
  name := "receiptReadable"
  ty := .base .bool
  body := recNe "absent"

/-- Whether an orphan backup remains on disk after the run itself was removed. -/
def isOrphanBackupQuery : QueryDecl where
  name := "isOrphanBackup"
  ty := .base .bool
  body := andE (notE (f "runPresent")) (recIs "backupOnly")

/-- Whether `clearPruneIntents` is currently authorized to clear the pending
prune intent. -/
def canClearIntentQuery : QueryDecl where
  name := "canClearIntent"
  ty := .base .bool
  body := andE (f "intentPresent")
    (andE (notE (f "hadFailure"))
      (andE (notE (f "stuck"))
        (andE (notE (f "copiesPresent"))
          (andE (notE (f "runPresent")) (recIs "absent")))))

/-- Whether archive pruning has fully converged to its clean terminal state. -/
def isConvergedQuery : QueryDecl where
  name := "isConverged"
  ty := .base .bool
  body := andE (notE (f "intentPresent"))
    (andE (notE (f "copiesPresent"))
      (andE (notE (f "runPresent")) (recIs "absent")))

def archivePruneMachine : Machine where
  name := "archiveprune"
  enums := [
    ⟨"receiptSlot", ["primary", "both", "backupOnly", "absent"]⟩
  ]
  params := []
  fields := [
    ⟨"intentPresent", .scalar .bool, boolV true⟩,
    ⟨"pruneReceiptWritten", .scalar .bool, boolV false⟩,
    ⟨"hadReceipt", .scalar .bool, boolV false⟩,
    ⟨"receipt", .scalar (.enum "receiptSlot"), enumV 3⟩,
    ⟨"copiesPresent", .scalar .bool, boolV true⟩,
    ⟨"runPresent", .scalar .bool, boolV true⟩,
    ⟨"stuck", .scalar .bool, boolV false⟩,
    ⟨"hadFailure", .scalar .bool, boolV false⟩
  ]
  events := [
    writePruneReceiptEvent,
    backupReceiptEvent,
    removePrimaryReceiptEvent,
    markStuckReplanEvent,
    restorePrimaryEvent,
    removeBackupForKeptEvent,
    removeCopiesEvent,
    removeRunEvent,
    removeBackupAfterRunEvent,
    clearIntentEvent
  ]
  queries := [
    receiptReadableQuery,
    isOrphanBackupQuery,
    canClearIntentQuery,
    isConvergedQuery
  ]

end KanderFormal.Machines.ArchivePrune

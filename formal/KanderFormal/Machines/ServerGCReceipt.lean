import KanderFormal.Semantics

/-! Stateful decision kernel for server GC idempotency receipt expiration and
sharded intent recovery (`internal/server/gc.go`).

Combines:
1. `checkDue`: the complete `receiptDue`/`groupReleaseDue`/`refusedOnceTerminal`/
   `receiptOperations` eligibility matrix (960 total input combinations).
2. Sharded `control/gc-receipts.json` intent staging, batch removal, external
   replacement/corruption/unreadable transitions, `importPending` & `txPending`
   gates, `DryRun` zero-mutation discipline, `LockBusy` shard-stop suffix
   preservation, `settleReceiptIntent` rewrite-before-`Settled`-count discipline,
   and dual handoff to the subsequent scan for both content-hash-changed/damaged
   files and `!due` members (`inIntent = false, decided = false, settled = true`). -/
namespace KanderFormal.Machines.ServerGCReceipt

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def opLit (c : String) : Expr := .enumLit "receiptOpKind" c
def opIs (c : String) : Expr := eqE (a "opKind") (opLit c)

def tgtLit (c : String) : Expr := .enumLit "targetStatus" c
def tgtIs (c : String) : Expr := eqE (a "targetState") (tgtLit c)

def fileLit (c : String) : Expr := .enumLit "receiptFileState" c
def fileIs (c : String) : Expr := eqE (f "file") (fileLit c)

def dueExpr : Expr :=
  andE (a "statusDone")
    (andE (a "hasCreatedAt")
      (.ite (opIs "liveness")
        (a "ageLivenessDue")
        (andE (a "ageRetentionDue")
          (.ite (opIs "groupRelease")
            (andE (a "httpOK") (tgtIs "groupEnded"))
            (.ite (opIs "taskRefusedTerminal")
              (orE (tgtIs "done") (orE (tgtIs "archived") (tgtIs "trash")))
              (.ite (opIs "taskOther")
                (tgtIs "archived")
                (.boolLit false)))))))

/-- Pure eligibility decision matching `receiptDue`, `groupReleaseDue`,
`refusedOnceTerminal`, and `receiptOperations` (`internal/server/gc.go:575-738`).
Accepts iff the receipt is due for removal; never modifies state. -/
def checkDueEvent : EventDecl where
  name := "checkDue"
  args := [
    boolArg "statusDone",
    boolArg "hasCreatedAt",
    ⟨"opKind", .scalar (.enum "receiptOpKind")⟩,
    boolArg "ageLivenessDue",
    boolArg "ageRetentionDue",
    boolArg "httpOK",
    ⟨"targetState", .scalar (.enum "targetStatus")⟩
  ]
  guard := dueExpr
  assigns := []

/-- Stage a due original receipt into `control/gc-receipts.json` before any
batch deletion (`receiptBatch`, `internal/server/gc.go:497-505`). Refused when
an import or board transaction is pending, in `dryRun`, or when `!due`. -/
def stageIntentEvent : EventDecl where
  name := "stageIntent"
  args := [
    boolArg "importPend",
    boolArg "txPending",
    boolArg "dryRun",
    boolArg "due"
  ]
  guard := andE (notE (f "inIntent"))
    (andE (fileIs "original")
      (andE (notE (a "importPend"))
        (andE (notE (a "txPending"))
          (andE (notE (a "dryRun")) (a "due")))))
  assigns := [
    ("inIntent", .boolLit true),
    ("decided", .boolLit false),
    ("settled", .boolLit false),
    ("settledCounted", .boolLit false),
    ("intentRewritten", .boolLit false),
    ("stoppedBusy", .boolLit false)
  ]

/-- Remove one staged receipt file during `receiptBatch`
(`internal/server/gc.go:507-511`). Keeps `inIntent = true` until `settleBatch`
rewrites or removes `control/gc-receipts.json`. -/
def removeInBatchEvent : EventDecl where
  name := "removeInBatch"
  args := [boolArg "ok"]
  guard := andE (f "inIntent") (andE (fileIs "original") (notE (f "stoppedBusy")))
  assigns := [
    ("file", .ite (a "ok") (fileLit "absent") (fileLit "original"))
  ]

/-- Settle `control/gc-receipts.json` at the end of `receiptBatch`
(`settleReceiptIntent`, `internal/server/gc.go:515-526`): drops the member from
the intent only when the removal succeeded and the intent rewrite succeeded. -/
def settleBatchEvent : EventDecl where
  name := "settleBatch"
  args := [boolArg "rewriteOk"]
  guard := andE (f "inIntent")
    (andE (notE (f "stoppedBusy"))
      (orE (fileIs "absent") (fileIs "original")))
  assigns := [
    ("inIntent", .ite (andE (a "rewriteOk") (fileIs "absent")) (.boolLit false) (.boolLit true)),
    ("intentRewritten", a "rewriteOk")
  ]

/-- Environment event: between crash and restart, a staged receipt file was
replaced with different content (hash mismatch) or corrupted JSON. -/
def externalReplaceEvent : EventDecl where
  name := "externalReplace"
  args := []
  guard := andE (f "inIntent") (fileIs "original")
  assigns := [("file", fileLit "replaced")]

/-- Environment event: between crash and restart, a staged receipt file became
unreadable on disk (e.g., permission error or non-regular entry). -/
def externalUnreadableEvent : EventDecl where
  name := "externalUnreadable"
  args := []
  guard := andE (f "inIntent") (fileIs "original")
  assigns := [("file", fileLit "unreadable")]

/-- Resume one valid intent member inside `finishReceiptIntent` /
`finishIntentShard` (`internal/server/gc.go:335-437`).
- `unreadable`: kept in intent and marked `decided = true`.
- `absent`: `decided = true`, `settled = true`; cleared from intent on
  `!dryRun && rewriteOk`.
- `replaced` (hash changed or damaged JSON) AND `original && !lockBusy && !due`:
  both set `decided = false` and `settled = true` so the subsequent scan
  re-evaluates the file under current options (`handsOffToScan = true` once
  removed from intent).
- `original && lockBusy`: stops the shard immediately, keeping `inIntent = true`
  and `stoppedBusy = true` so this member and the remaining suffix stay intact.
- `original && !lockBusy && due`: marks `decided = true`, removes file on
  `!dryRun && removeOk`, and drops from intent on `!dryRun && removeOk && rewriteOk`.
- Non-`dryRun` `settleReceiptIntent` failure (`rewriteOk = false`) never
  increments `Settled` (`settledCounted = false`) and preserves `inIntent = true`.
- `dryRun = true` performs zero file or intent mutations. -/
def resumeShardMemberEvent : EventDecl where
  name := "resumeShardMember"
  args := [
    boolArg "importPend",
    boolArg "txPending",
    boolArg "dryRun",
    boolArg "due",
    boolArg "lockBusy",
    boolArg "removeOk",
    boolArg "rewriteOk"
  ]
  guard := andE (f "inIntent")
    (andE (notE (a "importPend")) (notE (a "txPending")))
  assigns := [
    ("file",
      .ite (andE (fileIs "original")
        (andE (notE (a "lockBusy"))
          (andE (a "due") (andE (notE (a "dryRun")) (a "removeOk")))))
        (fileLit "absent")
        (f "file")),
    ("inIntent",
      .ite (orE (a "dryRun") (notE (a "rewriteOk")))
        (.boolLit true)
        (.ite (fileIs "unreadable")
          (.boolLit true)
          (.ite (orE (fileIs "absent") (fileIs "replaced"))
            (.boolLit false)
            (.ite (a "lockBusy")
              (.boolLit true)
              (.ite (notE (a "due"))
                (.boolLit false)
                (.ite (a "removeOk") (.boolLit false) (.boolLit true))))))),
    ("decided",
      .ite (orE (fileIs "unreadable") (fileIs "absent"))
        (.boolLit true)
        (.ite (fileIs "replaced")
          (.boolLit false)
          (andE (notE (a "lockBusy")) (a "due")))),
    ("settled",
      .ite (orE (fileIs "absent") (fileIs "replaced"))
        (.boolLit true)
        (andE (fileIs "original") (andE (notE (a "lockBusy")) (notE (a "due"))))),
    ("settledCounted",
      andE
        (.ite (orE (fileIs "absent") (fileIs "replaced"))
          (.boolLit true)
          (andE (fileIs "original") (andE (notE (a "lockBusy")) (notE (a "due")))))
        (orE (a "dryRun") (a "rewriteOk"))),
    ("intentRewritten",
      .ite (orE (a "dryRun") (andE (fileIs "original") (a "lockBusy")))
        (.boolLit false)
        (a "rewriteOk")),
    ("stoppedBusy",
      andE (fileIs "original") (a "lockBusy"))
  ]

/-- Drop an invalid intent member (invalid filename, unparseable retention, or
retention below `MinRetention`, `internal/server/gc.go:395-398`): neither kept
nor counted in `Settled` nor marked `decided`. -/
def dropInvalidIntentMemberEvent : EventDecl where
  name := "dropInvalidIntentMember"
  args := [
    boolArg "importPend",
    boolArg "txPending",
    boolArg "dryRun",
    boolArg "rewriteOk"
  ]
  guard := andE (f "inIntent")
    (andE (notE (a "importPend")) (notE (a "txPending")))
  assigns := [
    ("inIntent", .ite (andE (notE (a "dryRun")) (a "rewriteOk")) (.boolLit false) (.boolLit true)),
    ("decided", .boolLit false),
    ("settled", .boolLit false),
    ("settledCounted", .boolLit false),
    ("intentRewritten", .ite (a "dryRun") (.boolLit false) (a "rewriteOk")),
    ("stoppedBusy", .boolLit false)
  ]

/-- Whether this member was settled out of the intent without being marked
`decided`, handing it off to the subsequent receipt scan (true for both
content-hash-changed/damaged files and `!due` members after intent rewrite). -/
def handsOffToScanQuery : QueryDecl where
  name := "handsOffToScan"
  ty := .base .bool
  body := andE (notE (f "inIntent")) (andE (notE (f "decided")) (f "settled"))

/-- Whether `finishReceiptIntent` may add this member to
`project.Receipts.Settled` (false whenever a non-`dryRun` intent rewrite fails). -/
def canCountSettledQuery : QueryDecl where
  name := "canCountSettled"
  ty := .base .bool
  body := f "settledCounted"

/-- Whether the member remains persisted in `control/gc-receipts.json`. -/
def intentPreservedQuery : QueryDecl where
  name := "intentPreserved"
  ty := .base .bool
  body := f "inIntent"

/-- Whether the member is no longer pending in `control/gc-receipts.json` and
no `LockBusy` interruption remains unresolved. -/
def isConvergedQuery : QueryDecl where
  name := "isConverged"
  ty := .base .bool
  body := andE (notE (f "inIntent")) (notE (f "stoppedBusy"))

def serverGCReceiptMachine : Machine where
  name := "servergcreceipt"
  enums := [
    ⟨"receiptOpKind", [
      "liveness",
      "groupRelease",
      "taskRefusedTerminal",
      "taskOther",
      "unbound"
    ]⟩,
    ⟨"targetStatus", [
      "unknown",
      "active",
      "done",
      "archived",
      "trash",
      "groupEnded"
    ]⟩,
    ⟨"receiptFileState", [
      "original",
      "absent",
      "replaced",
      "unreadable"
    ]⟩
  ]
  params := []
  fields := [
    ⟨"file", .scalar (.enum "receiptFileState"), enumV 0⟩,
    ⟨"inIntent", .scalar .bool, boolV false⟩,
    ⟨"decided", .scalar .bool, boolV false⟩,
    ⟨"settled", .scalar .bool, boolV false⟩,
    ⟨"settledCounted", .scalar .bool, boolV false⟩,
    ⟨"intentRewritten", .scalar .bool, boolV false⟩,
    ⟨"stoppedBusy", .scalar .bool, boolV false⟩
  ]
  events := [
    checkDueEvent,
    stageIntentEvent,
    removeInBatchEvent,
    settleBatchEvent,
    externalReplaceEvent,
    externalUnreadableEvent,
    resumeShardMemberEvent,
    dropInvalidIntentMemberEvent
  ]
  queries := [
    handsOffToScanQuery,
    canCountSettledQuery,
    intentPreservedQuery,
    isConvergedQuery
  ]

end KanderFormal.Machines.ServerGCReceipt

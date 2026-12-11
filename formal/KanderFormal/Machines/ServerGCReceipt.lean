import KanderFormal.Semantics

/-! Stateful decision kernel for server GC idempotency receipt expiration and
sharded intent recovery (`internal/server/gc.go`).

Combines:
1. `checkDue`: the complete `receiptDue`/`groupReleaseDue`/`refusedOnceTerminal`/
   `receiptOperations` eligibility matrix (960 total input combinations),
   storing its 3-way verdict (`unchecked` | `notDue` | `due`) into `dueState`
   (`isDue` query) so `stageIntent`, `removeInBatch`, `canDeleteReceipt`, and
   `resumeShardMember` are directly gated by a fresh `checkDue` evaluation.
2. Crash/recovery re-verification discipline: `beginRecovery`,
   `externalReplace`, `externalUnreadable`, and `recoverReadable` ALWAYS clear
   `dueState` back to `unchecked`, and `resumeShardMember` on an `original`
   non-`lockBusy` file refuses `dueState = unchecked`, preventing any recovery
   path from reusing stale pre-crash `due` authorization without re-checking
   current facts via `checkDue`.
3. Sharded `control/gc-receipts.json` intent staging, batch removal,
   `importPending` & `txPending` gates, `DryRun` zero-mutation discipline,
   `LockBusy` shard-stop suffix preservation, `settleReceiptIntent`
   rewrite-before-`Settled`-count discipline, and dual handoff to the
   subsequent scan for both content-hash-changed/damaged files and `notDue`
   members (`inIntent = false, decided = false, settled = true`). -/
namespace KanderFormal.Machines.ServerGCReceipt

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def neE (x y : Expr) : Expr := .cmp .ne x y
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def opLit (c : String) : Expr := .enumLit "receiptOpKind" c
def opIs (c : String) : Expr := eqE (a "opKind") (opLit c)

def tgtLit (c : String) : Expr := .enumLit "targetStatus" c
def tgtIs (c : String) : Expr := eqE (a "targetState") (tgtLit c)

def fileLit (c : String) : Expr := .enumLit "receiptFileState" c
def fileIs (c : String) : Expr := eqE (f "file") (fileLit c)

def dueLit (c : String) : Expr := .enumLit "dueVerdict" c
def dueIs (c : String) : Expr := eqE (f "dueState") (dueLit c)
def dueNe (c : String) : Expr := neE (f "dueState") (dueLit c)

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
`refusedOnceTerminal`, and `receiptOperations` (`internal/server/gc.go`).
Evaluates `dueExpr` and latches `due` or `notDue` into `dueState` (`isDue`
query), directly governing `stageIntent`, `removeInBatch`, `canDeleteReceipt`,
and `resumeShardMember`. -/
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
  guard := .boolLit true
  assigns := [("dueState", .ite dueExpr (dueLit "due") (dueLit "notDue"))]

/-- Stage a due original receipt into `control/gc-receipts.json` before any
batch deletion (`receiptBatch`, `internal/server/gc.go`). Directly requires
`dueState = due` produced by `checkDue`, and refuses when an import or board
transaction is pending or in `dryRun`. -/
def stageIntentEvent : EventDecl where
  name := "stageIntent"
  args := [
    boolArg "importPend",
    boolArg "txPending",
    boolArg "dryRun"
  ]
  guard := andE (notE (f "inIntent"))
    (andE (fileIs "original")
      (andE (dueIs "due")
        (andE (notE (a "importPend"))
          (andE (notE (a "txPending")) (notE (a "dryRun"))))))
  assigns := [
    ("inIntent", .boolLit true),
    ("decided", .boolLit false),
    ("settled", .boolLit false),
    ("settledCounted", .boolLit false),
    ("intentRewritten", .boolLit false),
    ("stoppedBusy", .boolLit false)
  ]

/-- Remove one staged receipt file during `receiptBatch`. Requires `inIntent`,
`file = original`, `dueState = due`, and `!stoppedBusy`. Keeps `inIntent = true`
until `settleBatch` rewrites or removes `control/gc-receipts.json`. -/
def removeInBatchEvent : EventDecl where
  name := "removeInBatch"
  args := [boolArg "ok"]
  guard := andE (f "inIntent")
    (andE (fileIs "original") (andE (dueIs "due") (notE (f "stoppedBusy"))))
  assigns := [
    ("file", .ite (a "ok") (fileLit "absent") (fileLit "original"))
  ]

/-- Settle `control/gc-receipts.json` at the end of `receiptBatch`
(`settleReceiptIntent`): drops the member from the intent only when the removal
succeeded and the intent rewrite succeeded. -/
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

/-- Crash/restart recovery boundary: entering `finishReceiptIntent` on a
persisted intent member clears any stale pre-crash `dueState` to `unchecked`
and clears `stoppedBusy`, forcing a fresh `checkDue` evaluation before any
`original` file can be deleted or handed off. -/
def beginRecoveryEvent : EventDecl where
  name := "beginRecovery"
  args := []
  guard := f "inIntent"
  assigns := [
    ("dueState", dueLit "unchecked"),
    ("stoppedBusy", .boolLit false)
  ]

/-- Environment event: between crash and restart, a staged receipt file was
replaced with different content (hash mismatch) or corrupted JSON. Clears any
stale `dueState` back to `unchecked`. -/
def externalReplaceEvent : EventDecl where
  name := "externalReplace"
  args := []
  guard := andE (f "inIntent") (fileIs "original")
  assigns := [
    ("file", fileLit "replaced"),
    ("dueState", dueLit "unchecked")
  ]

/-- Environment event: between crash and restart, a staged receipt file became
unreadable on disk (e.g., permission error or transient I/O failure). Clears
any stale `dueState` back to `unchecked`. -/
def externalUnreadableEvent : EventDecl where
  name := "externalUnreadable"
  args := []
  guard := andE (f "inIntent") (fileIs "original")
  assigns := [
    ("file", fileLit "unreadable"),
    ("dueState", dueLit "unchecked")
  ]

/-- Environment event: a temporarily unreadable staged receipt file becomes
readable again once permissions or storage availability are restored. Keeps
`dueState = unchecked` so recovery MUST re-evaluate `checkDue` against current
facts before deleting or handing off the file. -/
def recoverReadableEvent : EventDecl where
  name := "recoverReadable"
  args := []
  guard := andE (f "inIntent") (fileIs "unreadable")
  assigns := [
    ("file", fileLit "original"),
    ("dueState", dueLit "unchecked")
  ]

/-- Resume one valid intent member inside `finishReceiptIntent` /
`finishIntentShard`, consuming the fresh `dueState` produced by `checkDue`:
- `original && !lockBusy` REQUIRES `dueState ≠ unchecked` (must have re-checked
  current facts via `checkDue` first!).
- `unreadable`: kept in intent and marked `decided = true`.
- `absent`: `decided = true`, `settled = true`; cleared from intent on
  `!dryRun && rewriteOk`.
- `replaced` (hash changed or damaged JSON) AND `original && !lockBusy &&
  dueState = notDue`: both set `decided = false` and `settled = true` so the
  subsequent scan re-evaluates the file under current options
  (`handsOffToScan = true` once removed from intent).
- `original && lockBusy`: stops the shard immediately (permitted even when
  `dueState = unchecked` since `LockBusy` occurs during `facts.scan()`),
  keeping `inIntent = true` and `stoppedBusy = true` so this member and the
  remaining suffix stay intact.
- `original && !lockBusy && dueState = due`: marks `decided = true`, removes
  file on `!dryRun && removeOk`, and drops from intent on
  `!dryRun && removeOk && rewriteOk`.
- Non-`dryRun` `settleReceiptIntent` failure (`rewriteOk = false`) never
  increments `Settled` (`settledCounted = false`) and preserves `inIntent = true`.
- `dryRun = true` performs zero file or intent mutations. -/
def resumeShardMemberEvent : EventDecl where
  name := "resumeShardMember"
  args := [
    boolArg "importPend",
    boolArg "txPending",
    boolArg "dryRun",
    boolArg "lockBusy",
    boolArg "removeOk",
    boolArg "rewriteOk"
  ]
  guard := andE (f "inIntent")
    (andE (notE (a "importPend"))
      (andE (notE (a "txPending"))
        (.ite (andE (fileIs "original") (notE (a "lockBusy")))
          (dueNe "unchecked")
          (.boolLit true))))
  assigns := [
    ("file",
      .ite (andE (fileIs "original")
        (andE (notE (a "lockBusy"))
          (andE (dueIs "due") (andE (notE (a "dryRun")) (a "removeOk")))))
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
              (.ite (dueIs "notDue")
                (.boolLit false)
                (.ite (a "removeOk") (.boolLit false) (.boolLit true))))))),
    ("decided",
      .ite (orE (fileIs "unreadable") (fileIs "absent"))
        (.boolLit true)
        (.ite (fileIs "replaced")
          (.boolLit false)
          (andE (notE (a "lockBusy")) (dueIs "due")))),
    ("settled",
      .ite (orE (fileIs "absent") (fileIs "replaced"))
        (.boolLit true)
        (andE (fileIs "original") (andE (notE (a "lockBusy")) (dueIs "notDue")))),
    ("settledCounted",
      andE
        (.ite (orE (fileIs "absent") (fileIs "replaced"))
          (.boolLit true)
          (andE (fileIs "original") (andE (notE (a "lockBusy")) (dueIs "notDue"))))
        (orE (a "dryRun") (a "rewriteOk"))),
    ("intentRewritten",
      .ite (orE (a "dryRun") (andE (fileIs "original") (a "lockBusy")))
        (.boolLit false)
        (a "rewriteOk")),
    ("stoppedBusy",
      andE (fileIs "original") (a "lockBusy"))
  ]

/-- Drop an invalid intent member (invalid filename, unparseable retention, or
retention below `MinRetention`): neither kept nor counted in `Settled` nor
marked `decided`. -/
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

/-- Whether `checkDue` freshly evaluated `dueState = due`. -/
def isDueQuery : QueryDecl where
  name := "isDue"
  ty := .base .bool
  body := dueIs "due"

/-- Whether deleting an original receipt file is authorized (staged in intent,
file still original, fresh `checkDue` confirmed `dueState = due`, and not
stopped on `LockBusy`). -/
def canDeleteReceiptQuery : QueryDecl where
  name := "canDeleteReceipt"
  ty := .base .bool
  body := andE (f "inIntent")
    (andE (fileIs "original") (andE (dueIs "due") (notE (f "stoppedBusy"))))

/-- Whether this member was settled out of the intent without being marked
`decided`, handing it off to the subsequent receipt scan (true for both
content-hash-changed/damaged files and `notDue` members after intent rewrite). -/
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
    ]⟩,
    ⟨"dueVerdict", [
      "unchecked",
      "notDue",
      "due"
    ]⟩
  ]
  params := []
  fields := [
    ⟨"file", .scalar (.enum "receiptFileState"), enumV 0⟩,
    ⟨"dueState", .scalar (.enum "dueVerdict"), enumV 0⟩,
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
    beginRecoveryEvent,
    externalReplaceEvent,
    externalUnreadableEvent,
    recoverReadableEvent,
    resumeShardMemberEvent,
    dropInvalidIntentMemberEvent
  ]
  queries := [
    isDueQuery,
    canDeleteReceiptQuery,
    handsOffToScanQuery,
    canCountSettledQuery,
    intentPreservedQuery,
    isConvergedQuery
  ]

end KanderFormal.Machines.ServerGCReceipt

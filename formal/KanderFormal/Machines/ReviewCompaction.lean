import KanderFormal.Semantics

/-! Stateful decision kernel for review run compaction (`internal/board/compaction.go`)
and its protective-condition classification (`internal/server/gc.go`).

Models the 9 `CompactionCondition` gates and the 3-stage on-disk crash-recovery
protocol:
  evalBase (1..6) -> [markSuccessorUnsettled (8)] -> checkLockAndTargets (7, 9) ->
  writeReceipt (all 9 && !txPending && !dryRun) -> removeCopies -> removeControl

`restartRound` resets ephemeral per-round planning flags while preserving the
persisted disk state (`receiptWritten`, `copiesRemoved`, `controlRemoved`). -/
namespace KanderFormal.Machines.ReviewCompaction

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def baseSixHoldExpr : Expr :=
  andE (f "condRunFinal")
    (andE (f "condPublished")
      (andE (f "condBatchClosed")
        (andE (f "condMembersFinal")
          (andE (f "condGroupSettled") (f "condRetention")))))

def allNineHoldExpr : Expr :=
  andE (f "baseEvaluated")
    (andE (f "lockChecked")
      (andE baseSixHoldExpr
        (andE (f "condRunLock")
          (andE (f "condSuccessor") (f "condRemoval")))))

/-- Evaluate `CompactionCondition` 1–6 (`compactionConditions` in
`internal/board/compaction.go:571-629`) and initialize condition 8
(`condSuccessor`) to true pending transitive successor propagation. -/
def evalBaseEvent : EventDecl where
  name := "evalBase"
  args := [
    boolArg "runFinal",
    boolArg "published",
    boolArg "batchClosed",
    boolArg "membersFinal",
    boolArg "groupSettled",
    boolArg "retention"
  ]
  guard := notE (f "baseEvaluated")
  assigns := [
    ("baseEvaluated", .boolLit true),
    ("lockChecked", .boolLit false),
    ("condRunFinal", a "runFinal"),
    ("condPublished", a "published"),
    ("condBatchClosed", a "batchClosed"),
    ("condMembersFinal", a "membersFinal"),
    ("condGroupSettled", a "groupSettled"),
    ("condRetention", a "retention"),
    ("condRunLock", .boolLit false),
    ("condSuccessor", .boolLit true),
    ("condRemoval", .boolLit false)
  ]

/-- Record condition 8 (`CompactionSuccessor`) failure when transitive
predecessor-graph fixed-point propagation discovers an unsettled successor. -/
def markSuccessorUnsettledEvent : EventDecl where
  name := "markSuccessorUnsettled"
  args := []
  guard := andE (f "baseEvaluated") (andE (f "condSuccessor") (notE (f "lockChecked")))
  assigns := [("condSuccessor", .boolLit false)]

/-- Evaluate conditions 7 (`CompactionRunLock` across the run and its successor
lock chain) and 9 (`CompactionRemoval` receipt & target scan preflight) after
conditions 1–6 and 8 have settled. -/
def checkLockAndTargetsEvent : EventDecl where
  name := "checkLockAndTargets"
  args := [boolArg "lockFree", boolArg "targetsValid"]
  guard := andE (f "baseEvaluated")
    (andE (notE (f "lockChecked"))
      (andE baseSixHoldExpr (f "condSuccessor")))
  assigns := [
    ("lockChecked", .boolLit true),
    ("condRunLock", a "lockFree"),
    ("condRemoval", a "targetsValid")
  ]

/-- Stage 1 (`"receipts"`): persist or idempotently merge the compaction receipt
before removing any file. Enforces all 9 `CompactionCondition`s, zero pending
board transactions (`txPending = false`), and `dryRun = false`. -/
def writeReceiptEvent : EventDecl where
  name := "writeReceipt"
  args := [boolArg "txPending", boolArg "dryRun"]
  guard := andE allNineHoldExpr (andE (notE (a "txPending")) (notE (a "dryRun")))
  assigns := [("receiptWritten", .boolLit true)]

/-- Stage 2 (`"copies"`): remove card-side copies (`card:*`) strictly after
`receiptWritten = true` and all 9 conditions passed. A removal failure sets
`condRemoval = false` (`CompactionRemoval`). -/
def removeCopiesEvent : EventDecl where
  name := "removeCopies"
  args := [boolArg "ok"]
  guard := andE allNineHoldExpr (andE (f "receiptWritten") (notE (f "copiesRemoved")))
  assigns := [
    ("copiesRemoved", .ite (a "ok") (.boolLit true) (.boolLit false)),
    ("condRemoval", .ite (a "ok") (.boolLit true) (.boolLit false))
  ]

/-- Stage 3 (`"control"`): remove control-side evidence (`originals`, `inputs`,
`staging`) strictly after `receiptWritten = true` and `copiesRemoved = true`.
A removal failure sets `condRemoval = false` (`CompactionRemoval`). -/
def removeControlEvent : EventDecl where
  name := "removeControl"
  args := [boolArg "ok"]
  guard := andE allNineHoldExpr
    (andE (f "receiptWritten")
      (andE (f "copiesRemoved") (notE (f "controlRemoved"))))
  assigns := [
    ("controlRemoved", .ite (a "ok") (.boolLit true) (.boolLit false)),
    ("condRemoval", .ite (a "ok") (.boolLit true) (.boolLit false))
  ]

/-- Begin a fresh compaction round after a crash or error, clearing ephemeral
per-round planning state while preserving persisted disk progress
(`receiptWritten`, `copiesRemoved`, `controlRemoved`). -/
def restartRoundEvent : EventDecl where
  name := "restartRound"
  args := []
  guard := f "baseEvaluated"
  assigns := [
    ("baseEvaluated", .boolLit false),
    ("lockChecked", .boolLit false),
    ("condRunFinal", .boolLit false),
    ("condPublished", .boolLit false),
    ("condBatchClosed", .boolLit false),
    ("condMembersFinal", .boolLit false),
    ("condGroupSettled", .boolLit false),
    ("condRetention", .boolLit false),
    ("condRunLock", .boolLit false),
    ("condSuccessor", .boolLit false),
    ("condRemoval", .boolLit false)
  ]

/-- Whether all 9 `CompactionCondition`s currently hold in this round. -/
def allNineHoldQuery : QueryDecl where
  name := "allNineHold"
  ty := .base .bool
  body := allNineHoldExpr

/-- Whether the run failed at least one protective condition (`{1, 2, 3, 7, 9}`,
`gcProtective` in `internal/server/gc.go:172,195`) and failed none of the normal
operation conditions (`{4, 5, 6, 8}`). -/
def isProtectiveOnlyQuery : QueryDecl where
  name := "isProtectiveOnly"
  ty := .base .bool
  body := andE (f "baseEvaluated")
    (andE
      (andE (f "condMembersFinal")
        (andE (f "condGroupSettled")
          (andE (f "condRetention") (f "condSuccessor"))))
      (orE (notE (f "condRunFinal"))
        (orE (notE (f "condPublished"))
          (orE (notE (f "condBatchClosed"))
            (andE (f "lockChecked")
              (orE (notE (f "condRunLock")) (notE (f "condRemoval"))))))))

/-- Whether all three persisted compaction stages (`receipts`, `copies`,
`control`) have completed. -/
def isCompactedDoneQuery : QueryDecl where
  name := "isCompactedDone"
  ty := .base .bool
  body := andE (f "receiptWritten") (andE (f "copiesRemoved") (f "controlRemoved"))

def reviewCompactionMachine : Machine where
  name := "reviewcompaction"
  enums := []
  params := []
  fields := [
    ⟨"baseEvaluated", .scalar .bool, boolV false⟩,
    ⟨"lockChecked", .scalar .bool, boolV false⟩,
    ⟨"condRunFinal", .scalar .bool, boolV false⟩,
    ⟨"condPublished", .scalar .bool, boolV false⟩,
    ⟨"condBatchClosed", .scalar .bool, boolV false⟩,
    ⟨"condMembersFinal", .scalar .bool, boolV false⟩,
    ⟨"condGroupSettled", .scalar .bool, boolV false⟩,
    ⟨"condRetention", .scalar .bool, boolV false⟩,
    ⟨"condRunLock", .scalar .bool, boolV false⟩,
    ⟨"condSuccessor", .scalar .bool, boolV false⟩,
    ⟨"condRemoval", .scalar .bool, boolV false⟩,
    ⟨"receiptWritten", .scalar .bool, boolV false⟩,
    ⟨"copiesRemoved", .scalar .bool, boolV false⟩,
    ⟨"controlRemoved", .scalar .bool, boolV false⟩
  ]
  events := [
    evalBaseEvent,
    markSuccessorUnsettledEvent,
    checkLockAndTargetsEvent,
    writeReceiptEvent,
    removeCopiesEvent,
    removeControlEvent,
    restartRoundEvent
  ]
  queries := [
    allNineHoldQuery,
    isProtectiveOnlyQuery,
    isCompactedDoneQuery
  ]

end KanderFormal.Machines.ReviewCompaction

import KanderFormal.Semantics

/-! The server idempotency receipt and liveness single-slot state machine (E6).

Models the lazy staged evaluation of `idempotentAt`, `finish`, and `replayReceipt`
in `internal/server/receipts.go`, receipt-scope isolation in `receipt_scope.go`,
atomic transaction staging in `receipt_transaction.go`, and the observation input
and liveness slot paths in `observations.go` and `group_observation.go`.

Every query is zero-argument (`Typing.lean:175-176`). Callers advance through the
staged events (`lookup` -> `pendingTxCheck` -> `inspectApplied` ->
`gateCheckPending` -> `finish`, or `lookup` -> `gateCheckNew` ->
`slotPendingTxCheck` -> `finish`) so `RequireNoPendingFor`, `applied()`, `check()`,
`run()`, and `requirePublishedConfirmation` are invoked only when the kernel
reaches the corresponding stage.

`slotMode` is chosen on the first `lookup` from an empty slot so differential
vectors and proofs cover both `scoped` and `liveSlot` modes from `initial`. -/
namespace KanderFormal.Machines.ServerReceipt

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def eqEnum (x : Expr) (e c : String) : Expr := .cmp .eq x (.enumLit e c)
def neEnum (x : Expr) (e c : String) : Expr := .cmp .ne x (.enumLit e c)

def modeIs (x : Expr) (c : String) : Expr := eqEnum x "slotMode" c
def statusIs (x : Expr) (c : String) : Expr := eqEnum x "slotStatus" c
def statusNe (x : Expr) (c : String) : Expr := neEnum x "slotStatus" c
def legacyIs (x : Expr) (c : String) : Expr := eqEnum x "legacyStatus" c
def phaseIs (c : String) : Expr := eqEnum (f "phase") "phase" c
def phaseLit (c : String) : Expr := .enumLit "phase" c
def actIs (c : String) : Expr := eqEnum (f "lastAction") "action" c
def actLit (c : String) : Expr := .enumLit "action" c
def outIs (c : String) : Expr := eqEnum (a "outKind") "outKind" c

def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩

/-! ## Shared helper expressions -/

def slotHitExpr : Expr :=
  andE (statusNe (f "slotStatus") "none")
    (orE (modeIs (a "mode") "scoped") (a "slotKeyMatch"))

def legacyDoneHitExpr : Expr :=
  andE (notE slotHitExpr)
    (andE (notE (f "legacyActive"))
      (andE (legacyIs (a "legacyStatus") "legacyDone") (a "legacyMatch")))

def legacyPendingHitExpr : Expr :=
  andE (notE slotHitExpr)
    (andE (modeIs (a "mode") "scoped")
      (orE (f "legacyActive")
        (andE (legacyIs (a "legacyStatus") "legacyPending") (a "legacyMatch"))))

def slotConfirmBlockedExpr : Expr :=
  andE (orE (f "slotIsConfirm200") (a "isConfirm200"))
    (notE (andE (orE (notE (f "slotIsConfirm200")) (f "confirmPublished")) (a "confirmPublished")))

def legacyConfirmBlockedExpr : Expr :=
  andE (a "isConfirm200") (notE (a "confirmPublished"))

def effPreparedExpr : Expr :=
  orE (f "hasPreparedServiceTx") (a "hasPreparedServiceTx")

def effAppliedExpr : Expr :=
  orE (f "domainCommitted") (a "appliedOk")

def effCommittedDoneExpr : Expr :=
  orE (f "committedDone") (a "committedDone")

def effCommittedMatchExpr : Expr :=
  .ite (f "committedDone") (f "committedMatch") (a "committedMatch")

def effFinishConfirm200Expr : Expr :=
  .ite (f "committedDone") (orE (f "slotIsConfirm200") (a "isConfirm200")) (a "isConfirm200")

def effFinishConfirmPubExpr : Expr :=
  .ite (f "committedDone")
    (andE (orE (notE (f "slotIsConfirm200")) (f "confirmPublished")) (a "confirmPublished"))
    (a "confirmPublished")

def finishConfirmBlockedExpr : Expr :=
  andE effFinishConfirm200Expr (notE effFinishConfirmPubExpr)

def finishWillCommitOkExpr : Expr :=
  orE (andE (notE effCommittedDoneExpr) (outIs "ok"))
    (andE effCommittedDoneExpr effCommittedMatchExpr)

def incNat (field : String) : Expr := .add (f field) (.natLit 1)

/-! ## Events -/

/-- Stage 1 (`receipts.go:108-151`): validate key, inspect the target slot (and
read-only legacy receipt only on a miss), and choose replay, refusal,
`foundPending`, or `needCheckNew` without eagerly calling `applied()` or
`check()`. -/
def lookupEvent : EventDecl where
  name := "lookup"
  args := [
    ⟨"mode", .scalar (.enum "slotMode")⟩,
    flag "keyValid",
    flag "slotKeyMatch",
    ⟨"legacyStatus", .scalar (.enum "legacyStatus")⟩,
    flag "legacyMatch",
    flag "opDigestMatch",
    flag "isNew",
    flag "schemaCurrent",
    flag "isConfirm200",
    flag "confirmPublished"
  ]
  guard := andE (phaseIs "idle")
    (orE (andE (statusIs (f "slotStatus") "none") (notE (f "legacyActive")))
      (.cmp .eq (f "slotMode") (a "mode")))
  assigns := [
    ("slotMode", .ite (a "keyValid") (a "mode") (f "slotMode")),
    ("slotKeyMatch",
      .ite (notE (a "keyValid")) (f "slotKeyMatch")
        (.ite slotHitExpr tt
          (.ite legacyDoneHitExpr (f "slotKeyMatch")
            (.ite legacyPendingHitExpr (f "slotKeyMatch") ff)))),
    ("slotOpDigestMatch",
      .ite (notE (a "keyValid")) (f "slotOpDigestMatch")
        (.ite slotHitExpr (a "opDigestMatch")
          (.ite legacyPendingHitExpr tt (f "slotOpDigestMatch")))),
    ("slotSchemaCurrent",
      .ite (notE (a "keyValid")) (f "slotSchemaCurrent")
        (.ite (andE slotHitExpr (andE (a "opDigestMatch") (statusIs (f "slotStatus") "pending")))
          (orE (f "slotSchemaCurrent") (a "schemaCurrent"))
          (.ite legacyPendingHitExpr (a "schemaCurrent") (f "slotSchemaCurrent")))),
    ("slotIsNew",
      .ite (notE (a "keyValid")) (f "slotIsNew")
        (.ite (andE slotHitExpr (andE (a "opDigestMatch") (statusIs (f "slotStatus") "pending")))
          (a "isNew")
          (.ite legacyPendingHitExpr (a "isNew")
            (.ite (andE (notE slotHitExpr) (notE legacyDoneHitExpr)) (a "isNew") (f "slotIsNew"))))),
    ("legacyActive",
      .ite (andE (a "keyValid") legacyPendingHitExpr) tt (f "legacyActive")),
    ("phase",
      .ite (notE (a "keyValid")) (phaseLit "idle")
        (.ite slotHitExpr
          (.ite (notE (a "opDigestMatch")) (phaseLit "idle")
            (.ite (statusIs (f "slotStatus") "done") (phaseLit "idle")
              (phaseLit "foundPending")))
          (.ite legacyDoneHitExpr (phaseLit "idle")
            (.ite legacyPendingHitExpr (phaseLit "foundPending")
              (phaseLit "needCheckNew"))))),
    ("lastAction",
      .ite (notE (a "keyValid")) (actLit "refuseInvalidKey")
        (.ite slotHitExpr
          (.ite (notE (a "opDigestMatch")) (actLit "refuseMismatch")
            (.ite (statusIs (f "slotStatus") "done")
              (.ite slotConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay"))
              (actLit "checkPendingTx")))
          (.ite legacyDoneHitExpr
            (.ite legacyConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay"))
            (.ite legacyPendingHitExpr (actLit "checkPendingTx")
              (actLit "checkGateNew")))))
  ]

/-- Stage 2a (`receipts.go:155-163`): for a matched pending receipt, first guard
against prepared `serviceGroup` board transactions, then conservatively refuse a
legacy schema-0 `new` intent. -/
def pendingTxCheckEvent : EventDecl where
  name := "pendingTxCheck"
  args := [flag "hasPreparedServiceTx"]
  guard := phaseIs "foundPending"
  assigns := [
    ("phase",
      .ite effPreparedExpr (phaseLit "idle")
        (.ite (andE (f "slotIsNew") (notE (f "slotSchemaCurrent"))) (phaseLit "idle")
          (phaseLit "pendingTxCleared"))),
    ("lastAction",
      .ite effPreparedExpr (actLit "refusePendingTx")
        (.ite (andE (f "slotIsNew") (notE (f "slotSchemaCurrent"))) (actLit "refuseLegacyNew")
          (actLit "checkApplied")))
  ]

/-- Stage 3a (`receipts.go:164-166`): inspect `applied()` for a pending receipt.
An applied hit jumps directly to `running` with `finishApplied`, skipping
`check()` and `run()`. -/
def inspectAppliedEvent : EventDecl where
  name := "inspectApplied"
  args := [flag "appliedOk"]
  guard := phaseIs "pendingTxCleared"
  assigns := [
    ("phase", .ite effAppliedExpr (phaseLit "running") (phaseLit "needCheckPending")),
    ("lastAction", .ite effAppliedExpr (actLit "finishApplied") (actLit "checkGatePending")),
    ("domainCommitted", .ite effAppliedExpr tt (f "domainCommitted")),
    ("commitCount", .ite (andE effAppliedExpr (notE (f "domainCommitted"))) (incNat "commitCount") (f "commitCount"))
  ]

/-- Stage 4a (`receipts.go:167-171`): run `check()` for an unapplied pending
receipt. A refusal keeps `pending` and never runs the domain operation. -/
def gateCheckPendingEvent : EventDecl where
  name := "gateCheckPending"
  args := [flag "checkOk"]
  guard := phaseIs "needCheckPending"
  assigns := [
    ("phase", .ite (a "checkOk") (phaseLit "running") (phaseLit "idle")),
    ("lastAction", .ite (a "checkOk") (actLit "runDomain") (actLit "refuseCheck")),
    ("postCommitRuns",
      .ite (andE (a "checkOk") (f "domainCommitted")) (incNat "postCommitRuns") (f "postCommitRuns"))
  ]

/-- Stage 2b (`receipts.go:173-190`): run `check()` on a miss. A refusal leaves
`slotStatus` untouched (staying `none` on an empty slot and preserving the prior
key's receipt on a `liveSlot` miss). On acceptance, `scoped` writes `pending`
immediately while `liveSlot` proceeds to `needSlotTxCheck`. -/
def gateCheckNewEvent : EventDecl where
  name := "gateCheckNew"
  args := [flag "checkOk"]
  guard := phaseIs "needCheckNew"
  assigns := [
    ("slotStatus",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped"))
        (.enumLit "slotStatus" "pending") (f "slotStatus")),
    ("slotKeyMatch",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) tt (f "slotKeyMatch")),
    ("slotOpDigestMatch",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) tt (f "slotOpDigestMatch")),
    ("slotSchemaCurrent",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) tt (f "slotSchemaCurrent")),
    ("slotIsConfirm200",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "slotIsConfirm200")),
    ("committedDone",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "committedDone")),
    ("committedMatch",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "committedMatch")),
    ("confirmPublished",
      .ite (andE (a "checkOk") (modeIs (f "slotMode") "scoped")) ff (f "confirmPublished")),
    ("phase",
      .ite (notE (a "checkOk")) (phaseLit "idle")
        (.ite (modeIs (f "slotMode") "liveSlot") (phaseLit "needSlotTxCheck") (phaseLit "running"))),
    ("lastAction",
      .ite (notE (a "checkOk")) (actLit "refuseCheck")
        (.ite (modeIs (f "slotMode") "liveSlot") (actLit "checkSlotPendingTx") (actLit "runDomain"))),
    ("postCommitRuns",
      .ite (andE (a "checkOk") (andE (modeIs (f "slotMode") "scoped") (f "domainCommitted")))
        (incNat "postCommitRuns") (f "postCommitRuns"))
  ]

/-- Stage 3b (`receipts.go:178-190`): for a `liveSlot` miss after `check()`,
guard against prepared `serviceGroup` transactions before overwriting the slot
with the new key's `pending` receipt. -/
def slotPendingTxCheckEvent : EventDecl where
  name := "slotPendingTxCheck"
  args := [flag "hasPreparedServiceTx"]
  guard := phaseIs "needSlotTxCheck"
  assigns := [
    ("slotOverwritten",
      .ite (notE effPreparedExpr)
        (orE (f "slotOverwritten") (statusNe (f "slotStatus") "none"))
        (f "slotOverwritten")),
    ("slotStatus",
      .ite (notE effPreparedExpr) (.enumLit "slotStatus" "pending") (f "slotStatus")),
    ("slotKeyMatch",
      .ite (notE effPreparedExpr) tt (f "slotKeyMatch")),
    ("slotOpDigestMatch",
      .ite (notE effPreparedExpr) tt (f "slotOpDigestMatch")),
    ("slotSchemaCurrent",
      .ite (notE effPreparedExpr) tt (f "slotSchemaCurrent")),
    ("slotIsConfirm200",
      .ite (notE effPreparedExpr) ff (f "slotIsConfirm200")),
    ("committedDone",
      .ite (notE effPreparedExpr) ff (f "committedDone")),
    ("committedMatch",
      .ite (notE effPreparedExpr) ff (f "committedMatch")),
    ("confirmPublished",
      .ite (notE effPreparedExpr) ff (f "confirmPublished")),
    ("domainCommitted",
      .ite (andE (notE effPreparedExpr) (statusNe (f "slotStatus") "none")) ff (f "domainCommitted")),
    ("commitCount",
      .ite (andE (notE effPreparedExpr) (statusNe (f "slotStatus") "none")) (.natLit 0) (f "commitCount")),
    ("phase",
      .ite effPreparedExpr (phaseLit "idle") (phaseLit "running")),
    ("lastAction",
      .ite effPreparedExpr (actLit "refusePendingTx") (actLit "runDomain")),
    ("postCommitRuns",
      .ite (andE (notE effPreparedExpr) (statusNe (f "slotStatus") "none")) (.natLit 0)
        (.ite (andE (notE effPreparedExpr) (andE (statusIs (f "slotStatus") "none") (f "domainCommitted")))
          (incNat "postCommitRuns") (f "postCommitRuns")))
  ]

/-- Another `(operation, holder, caller)` scope writes the same key: strictly
isolated from the target scope's receipt slot. -/
def otherScopeWriteEvent : EventDecl where
  name := "otherScopeWrite"
  args := []
  guard := tt
  assigns := [("otherScopeWrites", incNat "otherScopeWrites")]

/-- Domain transaction atomically stages and commits the `done` receipt during
`runDomain` (`receipt_transaction.go:21-27`). -/
def stageTxCommitEvent : EventDecl where
  name := "stageTxCommit"
  args := [flag "committedMatch", flag "isConfirm200", flag "published"]
  guard := andE (phaseIs "running")
    (andE (actIs "runDomain")
      (andE (notE (f "hasPreparedServiceTx")) (notE (f "committedDone"))))
  assigns := [
    ("slotStatus", .enumLit "slotStatus" "done"),
    ("committedDone", tt),
    ("committedMatch", a "committedMatch"),
    ("slotOpDigestMatch", a "committedMatch"),
    ("slotIsConfirm200", a "isConfirm200"),
    ("confirmPublished", a "published"),
    ("domainCommitted", .ite (a "committedMatch") tt (f "domainCommitted")),
    ("commitCount",
      .ite (andE (a "committedMatch") (notE (f "domainCommitted")))
        (incNat "commitCount") (f "commitCount"))
  ]

/-- Process crash while `phase == running`: leaves the persisted slot at one of
the concrete crash cuts (pending before domain apply, pending after non-staged
domain apply, prepared board transaction, or committed done receipt with lost
response). -/
def crashInRunningEvent : EventDecl where
  name := "crashInRunning"
  args := [flag "domainApplied", flag "stagedPrepared", flag "isConfirm200"]
  guard := andE (phaseIs "running") (notE (andE (a "domainApplied") (a "stagedPrepared")))
  assigns := [
    ("phase", phaseLit "idle"),
    ("lastAction", actLit "none"),
    ("hasPreparedServiceTx",
      .ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared")))
        tt (f "hasPreparedServiceTx")),
    ("slotIsConfirm200",
      .ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared")))
        (a "isConfirm200") (f "slotIsConfirm200")),
    ("confirmPublished",
      .ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "stagedPrepared")))
        (notE (a "isConfirm200")) (f "confirmPublished")),
    ("domainCommitted",
      .ite (andE (notE (f "committedDone")) (andE (actIs "runDomain") (a "domainApplied")))
        tt (f "domainCommitted")),
    ("commitCount",
      .ite (andE (notE (f "committedDone"))
        (andE (actIs "runDomain") (andE (a "domainApplied") (notE (f "domainCommitted")))))
        (incNat "commitCount") (f "commitCount"))
  ]

/-- Startup or background board recovery applies a prepared `serviceGroup`
transaction and publishes any pending confirmation operation record. -/
def recoverBoardTxEvent : EventDecl where
  name := "recoverBoardTx"
  args := []
  guard := andE (phaseIs "idle")
    (orE (f "hasPreparedServiceTx")
      (andE (statusIs (f "slotStatus") "done")
        (andE (f "slotIsConfirm200") (notE (f "confirmPublished")))))
  assigns := [
    ("hasPreparedServiceTx", ff),
    ("slotStatus", .enumLit "slotStatus" "done"),
    ("committedDone", tt),
    ("committedMatch", tt),
    ("slotOpDigestMatch", tt),
    ("confirmPublished", tt),
    ("domainCommitted", tt),
    ("commitCount", .ite (f "domainCommitted") (f "commitCount") (incNat "commitCount"))
  ]

/-- Stage 5 (`receipts.go:197-229`): finalize after `applied()` or `run()`.
Committed `done` receipts take precedence over any `outKind` and still honor
the `confirm:` 200 OK publication gate; transient (`Internal`/`NotReady`) errors
preserve `pending` without writing `done`. -/
def finishEvent : EventDecl where
  name := "finish"
  args := [
    flag "committedDone",
    flag "committedMatch",
    ⟨"outKind", .scalar (.enum "outKind")⟩,
    flag "isConfirm200",
    flag "confirmPublished"
  ]
  guard := phaseIs "running"
  assigns := [
    ("phase", phaseLit "idle"),
    ("lastAction",
      .ite effCommittedDoneExpr
        (.ite (notE effCommittedMatchExpr) (actLit "refuseMismatch")
          (.ite finishConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay")))
        (.ite (outIs "transient") (actLit "keepPending") (actLit "commitDone"))),
    ("slotStatus",
      .ite effCommittedDoneExpr (.enumLit "slotStatus" "done")
        (.ite (outIs "transient") (f "slotStatus") (.enumLit "slotStatus" "done"))),
    ("committedDone", effCommittedDoneExpr),
    ("committedMatch", .ite effCommittedDoneExpr effCommittedMatchExpr (f "committedMatch")),
    ("slotOpDigestMatch", .ite effCommittedDoneExpr effCommittedMatchExpr (f "slotOpDigestMatch")),
    ("slotIsConfirm200",
      .ite effCommittedDoneExpr effFinishConfirm200Expr
        (.ite (outIs "ok") (a "isConfirm200")
          (.ite (outIs "apiErr") ff (f "slotIsConfirm200")))),
    ("confirmPublished",
      .ite effCommittedDoneExpr effFinishConfirmPubExpr
        (.ite (outIs "ok") (a "confirmPublished")
          (.ite (outIs "apiErr") tt (f "confirmPublished")))),
    ("domainCommitted", .ite finishWillCommitOkExpr tt (f "domainCommitted")),
    ("commitCount",
      .ite (andE finishWillCommitOkExpr (notE (f "domainCommitted")))
        (incNat "commitCount") (f "commitCount"))
  ]

/-- Explicit `done`-state replay gate (`receipts.go:240-247`): enforces
`requirePublishedConfirmation` for `confirm:` 200 OK receipts. -/
def replayEvent : EventDecl where
  name := "replay"
  args := [flag "isConfirm200", flag "confirmPublished"]
  guard := andE (phaseIs "idle") (statusIs (f "slotStatus") "done")
  assigns := [
    ("lastAction", .ite slotConfirmBlockedExpr (actLit "refuseConfirmUnpublished") (actLit "replay"))
  ]

/-- Pure observation input and task claimed-state guard shared by
`observations.go:18-20, 45-47` and `group_observation.go:49-51`. -/
def checkObservationEvent : EventDecl where
  name := "checkObservation"
  args := [flag "statusValid", flag "reasonOk", flag "runtimeOk", flag "stateClaimed"]
  guard := andE (a "statusValid") (andE (a "reasonOk") (andE (a "runtimeOk") (a "stateClaimed")))
  assigns := []

def serverReceiptMachine : Machine where
  name := "serverreceipt"
  enums := [
    ⟨"slotMode", ["scoped", "liveSlot"]⟩,
    ⟨"slotStatus", ["none", "pending", "done"]⟩,
    ⟨"legacyStatus", ["legacyNone", "legacyPending", "legacyDone"]⟩,
    ⟨"phase", ["idle", "foundPending", "pendingTxCleared", "needCheckPending",
               "needCheckNew", "needSlotTxCheck", "running"]⟩,
    ⟨"outKind", ["ok", "apiErr", "transient"]⟩,
    ⟨"action", [
      "none",
      "refuseInvalidKey",
      "refuseMismatch",
      "refusePendingTx",
      "refuseLegacyNew",
      "refuseCheck",
      "refuseConfirmUnpublished",
      "replay",
      "checkPendingTx",
      "checkApplied",
      "checkGatePending",
      "checkGateNew",
      "checkSlotPendingTx",
      "finishApplied",
      "runDomain",
      "keepPending",
      "commitDone"
    ]⟩
  ]
  params := ["maxOps"]
  fields := [
    ⟨"slotMode", .scalar (.enum "slotMode"), enumV 0⟩,
    ⟨"slotStatus", .scalar (.enum "slotStatus"), enumV 0⟩,
    ⟨"slotKeyMatch", .scalar .bool, boolV false⟩,
    ⟨"slotOpDigestMatch", .scalar .bool, boolV false⟩,
    ⟨"slotSchemaCurrent", .scalar .bool, boolV false⟩,
    ⟨"slotIsNew", .scalar .bool, boolV false⟩,
    ⟨"slotIsConfirm200", .scalar .bool, boolV false⟩,
    ⟨"committedDone", .scalar .bool, boolV false⟩,
    ⟨"committedMatch", .scalar .bool, boolV false⟩,
    ⟨"hasPreparedServiceTx", .scalar .bool, boolV false⟩,
    ⟨"confirmPublished", .scalar .bool, boolV false⟩,
    ⟨"legacyActive", .scalar .bool, boolV false⟩,
    ⟨"slotOverwritten", .scalar .bool, boolV false⟩,
    ⟨"phase", .scalar (.enum "phase"), enumV 0⟩,
    ⟨"lastAction", .scalar (.enum "action"), enumV 0⟩,
    ⟨"otherScopeWrites", .scalar (.nat "maxOps"), natV 0⟩,
    ⟨"domainCommitted", .scalar .bool, boolV false⟩,
    ⟨"commitCount", .scalar (.nat "maxOps"), natV 0⟩,
    ⟨"postCommitRuns", .scalar (.nat "maxOps"), natV 0⟩
  ]
  events := [
    lookupEvent,
    pendingTxCheckEvent,
    inspectAppliedEvent,
    gateCheckPendingEvent,
    gateCheckNewEvent,
    slotPendingTxCheckEvent,
    otherScopeWriteEvent,
    stageTxCommitEvent,
    crashInRunningEvent,
    recoverBoardTxEvent,
    finishEvent,
    replayEvent,
    checkObservationEvent
  ]
  queries := [
    ⟨"isDone", .base .bool, statusIs (f "slotStatus") "done"⟩,
    ⟨"isPending", .base .bool, statusIs (f "slotStatus") "pending"⟩,
    ⟨"inFlight", .base .bool, neEnum (f "phase") "phase" "idle"⟩,
    ⟨"isLiveSlot", .base .bool, modeIs (f "slotMode") "liveSlot"⟩
  ]

end KanderFormal.Machines.ServerReceipt

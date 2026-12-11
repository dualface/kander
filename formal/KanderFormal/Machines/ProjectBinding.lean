import KanderFormal.Semantics

/-
The project registration, repository binding matrix, in-flight work blockers,
explicit rebind write-ahead audit crash recovery, and local-binding start-order
host restriction kernel (`internal/server/server.go`,
`internal/server/repository_binding.go`, `internal/server/binding.go`,
`internal/server/binding_work.go`, `internal/server/start_orders.go`).

Models:
  - Initial project registration (`registerNew`) choosing initial binding kind
    (`unbound`, `origin`, or `local`) with `bindingRev = 0`.
  - Existing-project registration matrix (`registerExisting`, `commitFirstBind`,
    `rollbackFirstBind`) across `unbound`/`origin`/`local`, explicit `mode=local`
    vs automatic deferral, 5 blocker categories, and scan status
    (`clean`, `incompleteInventory`, `fatalError`).
  - Explicit repository rebinding (`rebindCheck`, `rebindNoop`, `rebindBegin`,
    `rebindCommit`, `rebindFinish`, `rebindVoid`, `rebindVoidFailed`) with
    `ExpectedRemote` CAS, 5 blocker categories, fail-closed incomplete scan,
    explicit `uint64` revision ceiling guard (`room`), write-ahead
    `control/binding-audit.jsonl`, and `bindingBroken` latch.
  - Startup `openBindingAudit` recovery (`recoverOpen`) voiding unapplied
    attempts with `attemptRev > bindingRev` and preserving applied attempts
    for pending receipt recovery (`checkApplied`).
  - Local-binding start-order single-host restriction (`allowStartHost`).
-/
namespace KanderFormal.Machines.ProjectBinding

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def le (x y : Expr) : Expr := .cmp .le x y
def gt (x y : Expr) : Expr := .cmp .gt x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def kindLit (c : String) : Expr := .enumLit "bindingKind" c
def kindIs (c : String) : Expr := eq (f "kind") (kindLit c)

def matchLit (c : String) : Expr := .enumLit "reqMatch" c
def scanLit (c : String) : Expr := .enumLit "scanStatus" c

def phaseLit (c : String) : Expr := .enumLit "opPhase" c
def phaseIs (c : String) : Expr := eq (f "phase") (phaseLit c)

def attemptLit (c : String) : Expr := .enumLit "attemptStatus" c
def attemptIs (c : String) : Expr := eq (f "attempt") (attemptLit c)

def actionLit (c : String) : Expr := .enumLit "regAction" c

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }

def blockerArgs : List ArgDecl := [
  boolArg "hasCards",
  boolArg "hasIntegrations",
  boolArg "hasGroupLeases",
  boolArg "hasStartOrders",
  boolArg "hasGroups"
]

/-- Disjunction of the 5 in-flight work blocker categories from `binding_work.go`. -/
def anyBlockerExpr : Expr :=
  orE (a "hasCards")
    (orE (a "hasIntegrations")
      (orE (a "hasGroupLeases")
        (orE (a "hasStartOrders") (a "hasGroups"))))

/-- `Server.register` for a brand-new project: validates inputs and registry
preconditions, then sets initial binding kind (`origin` when `!modeLocal ∧ hasRemote`,
`local` when `(modeLocal ∨ !hasRemote) ∧ hasLocal`, else `unbound`) with `bindingRev = 0`. -/
def registerNewEvent : EventDecl where
  name := "registerNew"
  args := [
    boolArg "nameValid",
    boolArg "remoteValid",
    boolArg "localValid",
    boolArg "modeValid",
    boolArg "modeLocal",
    boolArg "hasRemote",
    boolArg "hasLocal",
    boolArg "closing",
    boolArg "unopened",
    boolArg "idCollision",
    boolArg "dirOccupied"
  ]
  guard :=
    andE (notE (f "registered"))
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "nameValid")
            (andE (a "remoteValid")
              (andE (a "localValid")
                (andE (a "modeValid")
                  (andE (orE (notE (a "modeLocal")) (a "hasLocal"))
                    (andE (notE (a "closing"))
                      (andE (notE (a "unopened"))
                        (andE (notE (a "idCollision"))
                          (notE (a "dirOccupied"))))))))))))
  assigns := [
    ("registered", tt),
    ("kind",
      .ite (orE (a "modeLocal") (notE (a "hasRemote")))
        (.ite (a "hasLocal") (kindLit "local") (kindLit "unbound"))
        (kindLit "origin")),
    ("bindingRev", .natLit 0),
    ("lastAction", actionLit "created")
  ]

/-- `Server.bindRepository` for an already-registered project:
- `local`: refuses `reqLocal == different`, otherwise keeps `local`.
- `origin`: refuses `modeLocal` or `reqRemote == different`, otherwise keeps `origin`.
- `unbound`:
  - `!modeLocal ∧ reqRemote != absent`: stages first `origin` bind (no work scan).
  - `(modeLocal ∨ reqRemote == absent) ∧ reqLocal == absent`: keeps `unbound`.
  - `(modeLocal ∨ reqRemote == absent) ∧ reqLocal != absent`: inspects 5 blockers
    and scan status; `fatalError` always fails closed; `incompleteInventory` or
    non-empty blockers refuse in explicit `modeLocal` and safely defer to
    `unbound` in automatic mode; clean + empty blockers stages first `local` bind. -/
def registerExistingEvent : EventDecl where
  name := "registerExisting"
  args := [
    boolArg "modeLocal",
    { name := "reqRemote", ty := .scalar (.enum "reqMatch") },
    { name := "reqLocal", ty := .scalar (.enum "reqMatch") },
    { name := "scanStatus", ty := .scalar (.enum "scanStatus") }
  ] ++ blockerArgs
  guard :=
    let wantLocalScan := andE (kindIs "unbound")
      (andE (orE (a "modeLocal") (eq (a "reqRemote") (matchLit "absent")))
        (ne (a "reqLocal") (matchLit "absent")))
    let scanClean := eq (a "scanStatus") (scanLit "clean")
    let scanNotFatal := ne (a "scanStatus") (scanLit "fatalError")
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (orE (notE (a "modeLocal")) (ne (a "reqLocal") (matchLit "absent")))
          (andE (orE (notE (kindIs "local")) (ne (a "reqLocal") (matchLit "different")))
            (andE (orE (notE (kindIs "origin"))
                (andE (notE (a "modeLocal")) (ne (a "reqRemote") (matchLit "different"))))
              (orE (notE wantLocalScan)
                (andE scanNotFatal
                  (orE (notE (a "modeLocal"))
                    (andE scanClean (notE anyBlockerExpr)))))))))
  assigns :=
    let wantLocalScan := andE (kindIs "unbound")
      (andE (orE (a "modeLocal") (eq (a "reqRemote") (matchLit "absent")))
        (ne (a "reqLocal") (matchLit "absent")))
    let willBindOrigin := andE (kindIs "unbound")
      (andE (notE (a "modeLocal")) (ne (a "reqRemote") (matchLit "absent")))
    let willBindLocal := andE wantLocalScan
      (andE (eq (a "scanStatus") (scanLit "clean")) (notE anyBlockerExpr))
    [ ("phase", .ite (orE willBindOrigin willBindLocal) (phaseLit "firstBindPending") (phaseLit "idle")),
      ("pendingKind", .ite willBindOrigin (kindLit "origin") (.ite willBindLocal (kindLit "local") (kindLit "unbound"))),
      ("lastAction",
        .ite (notE (kindIs "unbound")) (actionLit "keep")
          (.ite willBindOrigin (actionLit "bindOrigin")
            (.ite (eq (a "reqLocal") (matchLit "absent")) (actionLit "keep")
              (.ite willBindLocal (actionLit "bindLocal") (actionLit "deferUnbound"))))) ]

/-- `Server.publishBinding` commits the first binding in `projects.json` under
`s.mu` while the server is not closing. -/
def commitFirstBindEvent : EventDecl where
  name := "commitFirstBind"
  args := [boolArg "closing"]
  guard :=
    andE (f "registered")
      (andE (phaseIs "firstBindPending")
        (andE (kindIs "unbound")
          (andE (ne (f "pendingKind") (kindLit "unbound"))
            (notE (a "closing")))))
  assigns := [
    ("kind", f "pendingKind"),
    ("pendingKind", kindLit "unbound"),
    ("phase", phaseLit "idle")
  ]

/-- `Server.publishBinding` rolls back to `unbound` when the server started
shutting down during the scan or `writeRegistry` failed. -/
def rollbackFirstBindEvent : EventDecl where
  name := "rollbackFirstBind"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "firstBindPending") (kindIs "unbound"))
  assigns := [
    ("pendingKind", kindLit "unbound"),
    ("phase", phaseLit "idle"),
    ("lastAction", actionLit "none")
  ]

/-- `project.rebind` pre-receipt check: checks `!broken`, input validity, CAS
`expectedMatch`, `kind != unbound`, and for non-noop targets requires a clean
scan (`incompleteInventory` and `fatalError` both fail closed), all 5 blocker
categories empty, and revision room (`room ∧ bindingRev < maxRev`). -/
def rebindCheckEvent : EventDecl where
  name := "rebindCheck"
  args := [
    boolArg "clientValid",
    boolArg "targetValid",
    boolArg "expectedMatch",
    boolArg "sameTarget",
    { name := "scanStatus", ty := .scalar (.enum "scanStatus") }
  ] ++ blockerArgs ++ [boolArg "room"]
  guard :=
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "clientValid")
            (andE (a "targetValid")
              (andE (a "expectedMatch")
                (andE (notE (kindIs "unbound"))
                  (orE (a "sameTarget")
                    (andE (eq (a "scanStatus") (scanLit "clean"))
                      (andE (notE anyBlockerExpr)
                        (andE (a "room") (lt (f "bindingRev") (p "maxRev"))))))))))))
  assigns := []

/-- `project.rebind` same-target no-op: succeeds without scanning blockers,
appending an audit line, or incrementing `bindingRev`. -/
def rebindNoopEvent : EventDecl where
  name := "rebindNoop"
  args := [
    boolArg "clientValid",
    boolArg "targetValid",
    boolArg "expectedMatch"
  ]
  guard :=
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "clientValid")
            (andE (a "targetValid")
              (andE (a "expectedMatch") (notE (kindIs "unbound")))))))
  assigns := [
    ("lastAction", actionLit "rebindNoop")
  ]

/-- `project.writeBinding` begins an explicit rebind write: enforces CAS,
clean scan, empty blockers, and `uint64` ceiling room (`room ∧ bindingRev < maxRev`),
and stages a write-ahead `binding-audit.jsonl` attempt at `bindingRev + 1`. -/
def rebindBeginEvent : EventDecl where
  name := "rebindBegin"
  args := [
    { name := "targetKind", ty := .scalar (.enum "bindingKind") },
    boolArg "clientValid",
    boolArg "targetValid",
    boolArg "expectedMatch",
    { name := "scanStatus", ty := .scalar (.enum "scanStatus") }
  ] ++ blockerArgs ++ [boolArg "room"]
  guard :=
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "clientValid")
            (andE (a "targetValid")
              (andE (a "expectedMatch")
                (andE (notE (kindIs "unbound"))
                  (andE (ne (a "targetKind") (kindLit "unbound"))
                    (andE (eq (a "scanStatus") (scanLit "clean"))
                      (andE (notE anyBlockerExpr)
                        (andE (a "room") (lt (f "bindingRev") (p "maxRev"))))))))))))
  assigns := [
    ("phase", phaseLit "rebindAuditAppended"),
    ("pendingKind", a "targetKind"),
    ("attempt", attemptLit "unapplied"),
    ("attemptRev", .add (f "bindingRev") (.natLit 1))
  ]

/-- `project.writeBinding` atomically replaces `projects.json` with the new
binding and `bindingRevisions[id] = attemptRev` (`bindingRev + 1`). -/
def rebindCommitEvent : EventDecl where
  name := "rebindCommit"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "rebindAuditAppended")
        (andE (notE (f "broken"))
          (andE (notE (kindIs "unbound"))
            (andE (ne (f "pendingKind") (kindLit "unbound"))
              (andE (attemptIs "unapplied")
                (eq (f "attemptRev") (.add (f "bindingRev") (.natLit 1))))))))
  assigns := [
    ("kind", f "pendingKind"),
    ("pendingKind", kindLit "unbound"),
    ("bindingRev", f "attemptRev"),
    ("phase", phaseLit "rebindRegistryReplaced"),
    ("attempt", attemptLit "applied"),
    ("lastAction", actionLit "rebindCommitted")
  ]

/-- `project.rebind` marks the idempotency receipt done after `registry-replaced`. -/
def rebindFinishEvent : EventDecl where
  name := "rebindFinish"
  args := []
  guard := andE (f "registered") (andE (phaseIs "rebindRegistryReplaced") (notE (f "broken")))
  assigns := [
    ("phase", phaseLit "idle")
  ]

/-- `project.voidBinding` succeeds in-process after an audit append failure or
registry write failure: cancels the unapplied attempt and returns to `idle`. -/
def rebindVoidEvent : EventDecl where
  name := "rebindVoid"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "rebindAuditAppended")
        (andE (notE (f "broken")) (attemptIs "unapplied")))
  assigns := [
    ("phase", phaseLit "idle"),
    ("pendingKind", kindLit "unbound"),
    ("attempt", attemptLit "voided")
  ]

/-- `project.voidBinding` fails to append its void line: latches `broken = true`
until restart recovery while leaving the unapplied attempt on disk. -/
def rebindVoidFailedEvent : EventDecl where
  name := "rebindVoidFailed"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "rebindAuditAppended")
        (andE (notE (f "broken")) (attemptIs "unapplied")))
  assigns := [
    ("phase", phaseLit "idle"),
    ("pendingKind", kindLit "unbound"),
    ("broken", tt)
  ]

/-- Startup `openBindingAudit`: clears `broken` and transient write phases,
voids unapplied attempts with `!(0 < attemptRev ∧ attemptRev ≤ bindingRev)`,
and preserves applied and already-voided attempts unchanged. -/
def recoverOpenEvent : EventDecl where
  name := "recoverOpen"
  args := []
  guard := f "registered"
  assigns := [
    ("broken", ff),
    ("phase", phaseLit "idle"),
    ("pendingKind", kindLit "unbound"),
    ("attempt",
      .ite (attemptIs "unapplied")
        (.ite (andE (gt (f "attemptRev") (.natLit 0)) (le (f "attemptRev") (f "bindingRev")))
          (attemptLit "applied")
          (attemptLit "voided"))
        (f "attempt"))
  ]

/-- `rebind`'s `applied()` inspection for pending receipt recovery: accepts
only an unvoided, applied attempt matching the receipt scope with
`0 < attemptRev ≤ bindingRev` while `!broken` and `idle`. -/
def checkAppliedEvent : EventDecl where
  name := "checkApplied"
  args := [boolArg "receiptMatch"]
  guard :=
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "receiptMatch")
            (andE (attemptIs "applied")
              (andE (gt (f "attemptRev") (.natLit 0))
                (le (f "attemptRev") (f "bindingRev")))))))
  assigns := []

/-- `start_orders.go` (`orderTarget`): local-bound projects may start orders
only on their bound host (`sameHost = true`); `unbound` projects refuse all
remote start orders; `origin` projects accept any reported host. -/
def allowStartHostEvent : EventDecl where
  name := "allowStartHost"
  args := [boolArg "sameHost"]
  guard :=
    andE (f "registered")
      (orE (kindIs "origin")
        (andE (kindIs "local") (a "sameHost")))
  assigns := []

def projectBindingMachine : Machine where
  name := "projectbinding"
  enums := [
    { name := "bindingKind", ctors := ["unbound", "origin", "local"] },
    { name := "reqMatch", ctors := ["absent", "same", "different"] },
    { name := "scanStatus", ctors := ["clean", "incompleteInventory", "fatalError"] },
    { name := "opPhase", ctors := ["idle", "firstBindPending", "rebindAuditAppended", "rebindRegistryReplaced"] },
    { name := "attemptStatus", ctors := ["none", "unapplied", "applied", "voided"] },
    { name := "regAction", ctors := ["none", "created", "keep", "deferUnbound", "bindOrigin", "bindLocal", "rebindNoop", "rebindCommitted"] }
  ]
  params := ["maxRev"]
  fields := [
    { name := "registered", ty := .scalar .bool, init := boolV false },
    { name := "kind", ty := .scalar (.enum "bindingKind"), init := enumV 0 },
    { name := "bindingRev", ty := .scalar (.nat "maxRev"), init := natV 0 },
    { name := "broken", ty := .scalar .bool, init := boolV false },
    { name := "phase", ty := .scalar (.enum "opPhase"), init := enumV 0 },
    { name := "pendingKind", ty := .scalar (.enum "bindingKind"), init := enumV 0 },
    { name := "attempt", ty := .scalar (.enum "attemptStatus"), init := enumV 0 },
    { name := "attemptRev", ty := .scalar (.nat "maxRev"), init := natV 0 },
    { name := "lastAction", ty := .scalar (.enum "regAction"), init := enumV 0 }
  ]
  events := [
    registerNewEvent,
    registerExistingEvent,
    commitFirstBindEvent,
    rollbackFirstBindEvent,
    rebindCheckEvent,
    rebindNoopEvent,
    rebindBeginEvent,
    rebindCommitEvent,
    rebindFinishEvent,
    rebindVoidEvent,
    rebindVoidFailedEvent,
    recoverOpenEvent,
    checkAppliedEvent,
    allowStartHostEvent
  ]
  queries := [
    { name := "isRegistered", ty := .base .bool, body := f "registered" },
    { name := "isBound", ty := .base .bool, body := notE (kindIs "unbound") },
    { name := "isLocal", ty := .base .bool, body := kindIs "local" },
    { name := "isOrigin", ty := .base .bool, body := kindIs "origin" },
    { name := "isBroken", ty := .base .bool, body := f "broken" },
    { name := "canRebind", ty := .base .bool,
      body := andE (f "registered") (andE (phaseIs "idle") (andE (notE (f "broken")) (notE (kindIs "unbound")))) }
  ]

end KanderFormal.Machines.ProjectBinding

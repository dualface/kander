import KanderFormal.Semantics

namespace KanderFormal.Machines.ProjectRename

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def le (x y : Expr) : Expr := .cmp .le x y
def gt (x y : Expr) : Expr := .cmp .gt x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def scanLit (c : String) : Expr := .enumLit "scanStatus" c

def phaseLit (c : String) : Expr := .enumLit "opPhase" c
def phaseIs (c : String) : Expr := eq (f "phase") (phaseLit c)

def attemptLit (c : String) : Expr := .enumLit "attemptStatus" c
def attemptIs (c : String) : Expr := eq (f "attempt") (attemptLit c)

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def scanArg : ArgDecl := { name := "scanStatus", ty := .scalar (.enum "scanStatus") }

def blockerArgs : List ArgDecl := [
  boolArg "hasCards",
  boolArg "hasIntegrations",
  boolArg "hasStartOrders",
  boolArg "hasSchedules"
]

def anyBlockerExpr : Expr :=
  orE (a "hasCards")
    (orE (a "hasIntegrations")
      (orE (a "hasStartOrders") (a "hasSchedules")))

def readyExpr (rest : Expr) : Expr :=
  andE (f "registered")
    (andE (phaseIs "idle")
      (andE (notE (f "broken"))
        (andE (a "clientValid")
          (andE (a "nameValid")
            (andE (a "expectedMatch") rest)))))

def realRenameExpr : Expr :=
  andE (notE (a "nameConflict"))
    (andE (eq (a "scanStatus") (scanLit "clean"))
      (andE (notE anyBlockerExpr)
        (andE (a "room") (lt (f "renameRev") (p "maxRev")))))

def registerInitEvent : EventDecl where
  name := "registerInit"
  args := []
  guard := andE (notE (f "registered")) (andE (phaseIs "idle") (notE (f "broken")))
  assigns := [
    ("registered", tt),
    ("renameRev", .natLit 0)
  ]

def renameCheckEvent : EventDecl where
  name := "renameCheck"
  args := [
    boolArg "clientValid",
    boolArg "nameValid",
    boolArg "expectedMatch",
    boolArg "sameName",
    boolArg "nameConflict",
    scanArg
  ] ++ blockerArgs ++ [boolArg "room"]
  guard := readyExpr (orE (a "sameName") realRenameExpr)
  assigns := []

def renameNoopEvent : EventDecl where
  name := "renameNoop"
  args := [
    boolArg "clientValid",
    boolArg "nameValid",
    boolArg "expectedMatch"
  ]
  guard :=
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "clientValid")
            (andE (a "nameValid") (a "expectedMatch")))))
  assigns := []

def renameBeginEvent : EventDecl where
  name := "renameBegin"
  args := [
    boolArg "clientValid",
    boolArg "nameValid",
    boolArg "expectedMatch",
    boolArg "nameConflict",
    scanArg
  ] ++ blockerArgs ++ [boolArg "room"]
  guard := readyExpr realRenameExpr
  assigns := [
    ("phase", phaseLit "auditAppended"),
    ("attempt", attemptLit "unapplied"),
    ("attemptRev", .add (f "renameRev") (.natLit 1))
  ]

def renameCommitEvent : EventDecl where
  name := "renameCommit"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "auditAppended")
        (andE (notE (f "broken"))
          (andE (attemptIs "unapplied")
            (eq (f "attemptRev") (.add (f "renameRev") (.natLit 1))))))
  assigns := [
    ("renameRev", f "attemptRev"),
    ("phase", phaseLit "registryReplaced"),
    ("attempt", attemptLit "applied")
  ]

def renameFinishEvent : EventDecl where
  name := "renameFinish"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "registryReplaced")
        (andE (notE (f "broken")) (attemptIs "applied")))
  assigns := [
    ("phase", phaseLit "idle")
  ]

def renameVoidEvent : EventDecl where
  name := "renameVoid"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "auditAppended")
        (andE (notE (f "broken")) (attemptIs "unapplied")))
  assigns := [
    ("phase", phaseLit "idle"),
    ("attempt", attemptLit "voided")
  ]

def renameVoidFailedEvent : EventDecl where
  name := "renameVoidFailed"
  args := []
  guard :=
    andE (f "registered")
      (andE (phaseIs "auditAppended")
        (andE (notE (f "broken")) (attemptIs "unapplied")))
  assigns := [
    ("phase", phaseLit "idle"),
    ("broken", tt)
  ]

def recoverOpenEvent : EventDecl where
  name := "recoverOpen"
  args := []
  guard := f "registered"
  assigns := [
    ("broken", ff),
    ("phase", phaseLit "idle"),
    ("attempt",
      .ite (attemptIs "unapplied")
        (.ite (andE (gt (f "attemptRev") (.natLit 0)) (le (f "attemptRev") (f "renameRev")))
          (attemptLit "applied")
          (attemptLit "voided"))
        (f "attempt"))
  ]

def checkAppliedEvent : EventDecl where
  name := "checkApplied"
  args := [boolArg "receiptMatch"]
  guard :=
    andE (f "registered")
      (andE (phaseIs "idle")
        (andE (notE (f "broken"))
          (andE (a "receiptMatch")
            (andE (attemptIs "applied")
              (andE (gt (f "renameRev") (.natLit 0))
                (andE (gt (f "attemptRev") (.natLit 0))
                  (le (f "attemptRev") (f "renameRev"))))))))
  assigns := []

def projectRenameMachine : Machine where
  name := "projectrename"
  enums := [
    { name := "scanStatus", ctors := ["clean", "incompleteInventory", "fatalError"] },
    { name := "opPhase", ctors := ["idle", "auditAppended", "registryReplaced"] },
    { name := "attemptStatus", ctors := ["none", "unapplied", "applied", "voided"] }
  ]
  params := ["maxRev"]
  fields := [
    { name := "registered", ty := .scalar .bool, init := boolV false },
    { name := "renameRev", ty := .scalar (.nat "maxRev"), init := natV 0 },
    { name := "broken", ty := .scalar .bool, init := boolV false },
    { name := "phase", ty := .scalar (.enum "opPhase"), init := enumV 0 },
    { name := "attempt", ty := .scalar (.enum "attemptStatus"), init := enumV 0 },
    { name := "attemptRev", ty := .scalar (.nat "maxRev"), init := natV 0 }
  ]
  events := [
    registerInitEvent,
    renameCheckEvent,
    renameNoopEvent,
    renameBeginEvent,
    renameCommitEvent,
    renameFinishEvent,
    renameVoidEvent,
    renameVoidFailedEvent,
    recoverOpenEvent,
    checkAppliedEvent
  ]
  queries := [
    { name := "isRegistered", ty := .base .bool, body := f "registered" },
    { name := "isBroken", ty := .base .bool, body := f "broken" },
    { name := "canRename", ty := .base .bool,
      body := andE (f "registered") (andE (phaseIs "idle") (notE (f "broken"))) }
  ]

end KanderFormal.Machines.ProjectRename

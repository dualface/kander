import KanderFormal.Semantics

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
def statusIs (c : String) : Expr := eqEnum (f "slotStatus") "slotStatus" c
def phaseIs (c : String) : Expr := eqEnum (f "phase") "phase" c
def phaseLit (c : String) : Expr := .enumLit "phase" c
def actLit (c : String) : Expr := .enumLit "action" c
def outIs (c : String) : Expr := eqEnum (a "outKind") "outKind" c
def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩
def incNat (field : String) : Expr := .add (f field) (.natLit 1)

def slotHitExpr : Expr :=
  andE (statusIs "done") (orE (modeIs (a "mode") "scoped") (a "slotKeyMatch"))

def replacingExpr : Expr :=
  andE (modeIs (f "slotMode") "liveSlot") (andE (statusIs "done") (notE (f "slotKeyMatch")))

def finishCommitsExpr : Expr :=
  orE (a "committedDone") (neEnum (a "outKind") "outKind" "transient")

def commitReplaceExpr : Expr :=
  andE replacingExpr finishCommitsExpr

def finishWillOkExpr : Expr :=
  orE (andE (notE (a "committedDone")) (outIs "ok"))
    (andE (a "committedDone") (a "committedMatch"))

def lookupEvent : EventDecl where
  name := "lookup"
  args := [⟨"mode", .scalar (.enum "slotMode")⟩, flag "keyValid", flag "slotKeyMatch", flag "opDigestMatch"]
  guard := andE (phaseIs "idle")
    (orE (andE (statusIs "none") (notE (f "slotOverwritten"))) (.cmp .eq (f "slotMode") (a "mode")))
  assigns := [
    ("slotMode", .ite (a "keyValid") (a "mode") (f "slotMode")),
    ("slotKeyMatch", .ite (notE (a "keyValid")) (f "slotKeyMatch") (.ite slotHitExpr tt ff)),
    ("slotOpDigestMatch", .ite (notE (a "keyValid")) (f "slotOpDigestMatch") (.ite slotHitExpr (a "opDigestMatch") (f "slotOpDigestMatch"))),
    ("phase", .ite (notE (a "keyValid")) (phaseLit "idle") (.ite slotHitExpr (phaseLit "idle") (phaseLit "needCheck"))),
    ("lastAction",
      .ite (notE (a "keyValid")) (actLit "refuseInvalidKey")
        (.ite slotHitExpr (.ite (a "opDigestMatch") (actLit "replay") (actLit "refuseMismatch")) (actLit "checkGate")))
  ]

def gateCheckEvent : EventDecl where
  name := "gateCheck"
  args := [flag "checkOk"]
  guard := phaseIs "needCheck"
  assigns := [
    ("slotKeyMatch", .ite (andE (a "checkOk") (statusIs "none")) tt (f "slotKeyMatch")),
    ("slotOpDigestMatch", .ite (andE (a "checkOk") (statusIs "none")) tt (f "slotOpDigestMatch")),
    ("postCommitRuns",
      .ite (andE (a "checkOk") (andE (statusIs "none") (f "domainCommitted")))
        (incNat "postCommitRuns") (f "postCommitRuns")),
    ("phase", .ite (a "checkOk") (phaseLit "running") (phaseLit "idle")),
    ("lastAction", .ite (a "checkOk") (actLit "runDomain") (actLit "refuseCheck"))
  ]

def otherScopeWriteEvent : EventDecl where
  name := "otherScopeWrite"
  args := []
  guard := tt
  assigns := [("otherScopeWrites", incNat "otherScopeWrites")]

def finishEvent : EventDecl where
  name := "finish"
  args := [flag "committedDone", flag "committedMatch", ⟨"outKind", .scalar (.enum "outKind")⟩]
  guard := phaseIs "running"
  assigns := [
    ("phase", phaseLit "idle"),
    ("lastAction",
      .ite (a "committedDone")
        (.ite (a "committedMatch") (actLit "replay") (actLit "refuseMismatch"))
        (.ite (outIs "transient") (actLit "dropTransient") (actLit "commitDone"))),
    ("slotOverwritten", .ite commitReplaceExpr tt (f "slotOverwritten")),
    ("slotStatus", .ite finishCommitsExpr (.enumLit "slotStatus" "done") (f "slotStatus")),
    ("slotKeyMatch", .ite commitReplaceExpr tt (f "slotKeyMatch")),
    ("slotOpDigestMatch", .ite (a "committedDone") (a "committedMatch") (.ite commitReplaceExpr tt (f "slotOpDigestMatch"))),
    ("domainCommitted", .ite commitReplaceExpr finishWillOkExpr (.ite finishWillOkExpr tt (f "domainCommitted"))),
    ("commitCount",
      .ite commitReplaceExpr (.ite finishWillOkExpr (.natLit 1) (.natLit 0))
        (.ite (andE finishWillOkExpr (notE (f "domainCommitted"))) (incNat "commitCount") (f "commitCount"))),
    ("postCommitRuns", .ite commitReplaceExpr (.natLit 0) (f "postCommitRuns"))
  ]

def checkObservationEvent : EventDecl where
  name := "checkObservation"
  args := [flag "statusValid", flag "reasonOk", flag "runtimeOk", flag "stateClaimed"]
  guard := andE (a "statusValid") (andE (a "reasonOk") (andE (a "runtimeOk") (a "stateClaimed")))
  assigns := []

def serverReceiptMachine : Machine where
  name := "serverreceipt"
  enums := [
    ⟨"slotMode", ["scoped", "liveSlot"]⟩,
    ⟨"slotStatus", ["none", "done"]⟩,
    ⟨"phase", ["idle", "needCheck", "running"]⟩,
    ⟨"outKind", ["ok", "apiErr", "transient"]⟩,
    ⟨"action", ["none", "refuseInvalidKey", "refuseMismatch", "refuseCheck", "replay", "checkGate", "runDomain", "dropTransient", "commitDone"]⟩
  ]
  params := ["maxOps"]
  fields := [
    ⟨"slotMode", .scalar (.enum "slotMode"), enumV 0⟩,
    ⟨"slotStatus", .scalar (.enum "slotStatus"), enumV 0⟩,
    ⟨"slotKeyMatch", .scalar .bool, boolV false⟩,
    ⟨"slotOpDigestMatch", .scalar .bool, boolV false⟩,
    ⟨"slotOverwritten", .scalar .bool, boolV false⟩,
    ⟨"phase", .scalar (.enum "phase"), enumV 0⟩,
    ⟨"lastAction", .scalar (.enum "action"), enumV 0⟩,
    ⟨"otherScopeWrites", .scalar (.nat "maxOps"), natV 0⟩,
    ⟨"domainCommitted", .scalar .bool, boolV false⟩,
    ⟨"commitCount", .scalar (.nat "maxOps"), natV 0⟩,
    ⟨"postCommitRuns", .scalar (.nat "maxOps"), natV 0⟩
  ]
  events := [lookupEvent, gateCheckEvent, otherScopeWriteEvent, finishEvent, checkObservationEvent]
  queries := [
    ⟨"isDone", .base .bool, statusIs "done"⟩,
    ⟨"inFlight", .base .bool, neEnum (f "phase") "phase" "idle"⟩,
    ⟨"isLiveSlot", .base .bool, modeIs (f "slotMode") "liveSlot"⟩
  ]

end KanderFormal.Machines.ServerReceipt

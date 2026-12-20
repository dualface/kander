import KanderFormal.Semantics

namespace KanderFormal.Machines.ReviewPlan

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def nat (n : Nat) : Expr := .natLit n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def lt (x y : Expr) : Expr := .cmp .lt x y
def le (x y : Expr) : Expr := .cmp .le x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def count : Expr := f "count"

def allArgs : List String → Expr
  | [] => tt
  | [x] => a x
  | x :: xs => andE (a x) (allArgs xs)

def boolArgs (names : List String) : List ArgDecl := names.map fun n => { name := n, ty := .scalar .bool }

def atArg : ArgDecl := { name := "at", ty := .scalar (.nat "maxBatch") }

def openAt : Expr := andE (lt (a "at") count) (notE (.aget (f "closed") (a "at")))

def createFacts : List String := ["coversAll", "chain", "noUnplannedRuns", "membersFree", "groupFree"]

def createEvent : EventDecl where
  name := "create"
  args := [{ name := "batches", ty := .scalar (.nat "maxBatch") }, { name := "seal", ty := .scalar .bool }] ++
    boolArgs (createFacts ++ ["groupCovered"])
  guard := andE (notE (f "planned")) (andE (le (nat 1) (a "batches"))
    (andE (orE (notE (a "seal")) (andE (a "coversAll") (a "groupCovered"))) (allArgs (createFacts.drop 1))))
  assigns := [("planned", tt), ("sealed", a "seal"), ("count", a "batches")]

def ops : List String := ["rebind", "sync", "batch", "drop", "release", "resolve", "retarget"]

def atMostOne : List String → Expr
  | [] => tt
  | x :: xs => andE (notE (andE (a x) (xs.foldr (fun y acc => orE (a y) acc) ff))) (atMostOne xs)

def extendEvent : EventDecl where
  name := "extend"
  args := boolArgs (ops ++ ["decision"])
  guard := andE (ops.foldr (fun x acc => orE (a x) acc) ff)
    (andE (atMostOne ops)
      (andE (orE (notE (a "decision")) (orE (a "drop") (a "release")))
        (orE (notE (a "resolve")) (notE (a "decision")))))
  assigns := []

def admitEvent : EventDecl where
  name := "admit"
  args := boolArgs ["cas", "otherOp", "batchOnly", "owed"]
  guard := andE (f "planned") (andE (a "cas")
    (orE (notE (f "sealed")) (orE (a "otherOp") (andE (a "batchOnly") (a "owed")))))
  assigns := []

def appendFacts : List String :=
  ["cas", "binding", "membersActive", "previousClosed", "requirements", "allAssigned", "noDropOwed", "groupCovered"]

def appendEvent : EventDecl where
  name := "append"
  args := boolArgs (["seal", "owed"] ++ appendFacts)
  guard := andE (f "planned") (andE (lt count (.param "maxBatch"))
    (andE (allArgs (appendFacts.take 5))
      (andE (orE (notE (f "sealed")) (andE (notE (a "seal")) (a "owed")))
        (orE (notE (a "seal")) (andE (a "allAssigned") (andE (a "noDropOwed") (a "groupCovered")))))))
  assigns := [
    ("count", .add count (nat 1)),
    ("closed", .aput (f "closed") count ff),
    ("touched", .aput (f "touched") count ff),
    ("sealed", orE (f "sealed") (a "seal"))
  ]

def sealEvent : EventDecl where
  name := "seal"
  args := boolArgs ["cas", "allAssigned", "noDropOwed", "groupCovered"]
  guard := andE (f "planned") (andE (notE (f "sealed")) (allArgs ["cas", "allAssigned", "noDropOwed", "groupCovered"]))
  assigns := [("sealed", tt)]

def rebindEvent : EventDecl where
  name := "rebind"
  args := boolArgs ["cas", "exact", "membersActive"]
  guard := andE (f "planned") (allArgs ["cas", "exact", "membersActive"])
  assigns := []

def syncEvent : EventDecl where
  name := "sync"
  args := boolArgs ["cas", "cyclesCurrent", "targets"]
  guard := andE (f "planned") (allArgs ["cas", "cyclesCurrent", "targets"])
  assigns := []

def recoverUnreviewedTail : Expr :=
  andE (a "withoutRuns") (andE (a "retainRoles")
    (notE (.aget (f "closed") (.sub (.sub count (a "n")) (nat 1)))))

def dropEvent : EventDecl where
  name := "drop"
  args := [{ name := "n", ty := .scalar (.nat "maxBatch") }] ++
    boolArgs ["cas", "trailing", "withoutRuns", "retainRoles", "groupFree", "noUnplannedRuns"]
  guard := andE (f "planned") (andE (allArgs ["cas", "trailing"]) (andE (le (nat 1) (a "n"))
    (andE (lt (a "n") count)
      (andE (orE (notE (f "sealed")) (andE (a "groupFree") (a "noUnplannedRuns")))
        (notE (.any (.sub count (a "n")) count
          (orE (.aget (f "closed") (.bvar 0))
            (andE (.aget (f "touched") (.bvar 0)) (notE recoverUnreviewedTail)))))))))
  assigns := [
    ("count", .sub count (a "n")),
    ("sealed", ff),
    ("closed", .afill (f "closed") (.sub count (a "n")) ff),
    ("touched", .afill (f "touched") (.sub count (a "n")) ff)
  ]

def retargetFacts : List String := ["cas", "binding", "chain", "targetKept"]

def retargetEvent : EventDecl where
  name := "retarget"
  args := atArg :: boolArgs retargetFacts
  guard := andE (f "planned") (andE openAt (andE (notE (.aget (f "touched") (a "at")))
    (andE (allArgs (retargetFacts.take 3))
      (orE (notE (lt (.add (a "at") (nat 1)) count)) (a "targetKept")))))
  assigns := []

def releaseEvent : EventDecl where
  name := "release"
  args := boolArgs ["cas", "decision", "members", "accepted"]
  guard := andE (f "planned") (allArgs ["cas", "decision", "members", "accepted"])
  assigns := []

def resolveFacts : List String := ["cas", "fresh", "covered", "published", "git"]

def resolveEvent : EventDecl where
  name := "resolve"
  args := boolArgs resolveFacts
  guard := andE (f "planned") (allArgs resolveFacts)
  assigns := []

def runEvent : EventDecl where
  name := "run"
  args := [atArg]
  guard := andE (f "planned") openAt
  assigns := [("touched", .aput (f "touched") (a "at") tt)]

def advanceFacts : List String := ["revision", "target", "noSuccessor", "attribution", "settled", "dispositions"]

def advanceEvent : EventDecl where
  name := "advance"
  args := atArg :: boolArgs advanceFacts
  guard := andE (f "planned") (andE openAt (allArgs advanceFacts))
  assigns := [("touched", .aput (f "touched") (a "at") tt)]

def aggregateFacts : List String := ["published", "lineage", "ledger"]

def aggregateEvent : EventDecl where
  name := "aggregate"
  args := atArg :: boolArgs aggregateFacts
  guard := andE (f "planned") (andE (lt (a "at") count) (allArgs aggregateFacts))
  assigns := []

def closeFacts : List String :=
  ["revision", "viewHash", "conclusions", "git", "current", "previousClosed", "bound"]

def closeEvent : EventDecl where
  name := "close"
  args := atArg :: boolArgs closeFacts
  guard := andE (f "planned") (andE openAt (allArgs closeFacts))
  assigns := [("closed", .aput (f "closed") (a "at") tt)]

def reviewPlanMachine : Machine where
  name := "reviewplan"
  enums := []
  params := ["maxBatch"]
  fields := [
    { name := "planned", ty := .scalar .bool, init := boolV false },
    { name := "sealed", ty := .scalar .bool, init := boolV false },
    { name := "count", ty := .scalar (.nat "maxBatch"), init := natV 0 },
    { name := "closed", ty := .arr "maxBatch" (.scalar .bool), init := boolV false },
    { name := "touched", ty := .arr "maxBatch" (.scalar .bool), init := boolV false }
  ]
  events := [createEvent, extendEvent, admitEvent, appendEvent, sealEvent, rebindEvent, syncEvent, retargetEvent,
    dropEvent, releaseEvent, resolveEvent, runEvent, advanceEvent, aggregateEvent, closeEvent]
  queries := [
    { name := "allClosed", ty := .base .bool,
      body := notE (.any (nat 0) count (notE (.aget (f "closed") (.bvar 0)))) },
    { name := "untouched", ty := .base .bool,
      body := .cmp .eq (f "touched") (.afill (f "touched") (nat 0) ff) },
    { name := "anyClosed", ty := .base .bool,
      body := .cmp .ne (f "closed") (.afill (f "closed") (nat 0) ff) }
  ]

end KanderFormal.Machines.ReviewPlan

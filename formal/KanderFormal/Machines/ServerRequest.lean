import KanderFormal.Semantics

namespace KanderFormal.Machines.ServerRequest

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def inc (x : Expr) : Expr := .add x (.natLit 1)
def zero : Expr := .natLit 0

def statusIs (c : String) : Expr := eq (f "status") (.enumLit "status" c)
def ansIs (c : String) : Expr := eq (a "ans") (.enumLit "status" c)

def genArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxGen") }
def revArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxRev") }
def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def statusArg (n : String) : ArgDecl := { name := n, ty := .scalar (.enum "status") }

def actionable : Expr := orE (statusIs "open") (statusIs "accepted")

def settled : Expr := orE (statusIs "done") (statusIs "rejected")

def claimOk : Expr :=
  andE (a "held") (a "standing")

def createEvent : EventDecl where
  name := "create"
  args := [boolArg "held", boolArg "standing", genArg "target", boolArg "prop", revArg "inRev"]
  guard := andE (statusIs "none") (andE claimOk (andE (notE (a "prop")) (eq (a "inRev") zero)))
  assigns := [("status", .enumLit "status" "open"), ("rev", .natLit 1), ("tgen", a "target"), ("prop", a "prop"),
    ("prev", a "inRev")]

def answerChecks : Expr :=
  andE (orE (ansIs "accepted") (orE (ansIs "done") (ansIs "rejected")))
    (andE (a "holder") (andE (ne (f "status") (.enumLit "status" "none")) (andE (eq (f "tgen") (a "cgen"))
      (andE (ne (f "status") (.enumLit "status" "superseded"))
        (andE (orE (eq (a "expected") zero) (eq (a "expected") (f "rev")))
          (orE (notE (andE (f "prop") (andE (statusIs "open") (ansIs "accepted"))))
            (andE (a "window") (eq (f "prev") (a "card")))))))))

def sameAnswer : Expr := andE (eq (a "ans") (f "status")) (a "sameNote")

def answerArgs : List ArgDecl :=
  [boolArg "holder", genArg "cgen", statusArg "ans", revArg "expected", boolArg "sameNote", boolArg "window",
    revArg "card"]

def answerSameEvent : EventDecl where
  name := "answerSame"
  args := answerArgs
  guard := andE answerChecks sameAnswer
  assigns := []

def answerEvent : EventDecl where
  name := "answer"
  args := answerArgs
  guard := andE answerChecks (andE (notE sameAnswer) (notE settled))
  assigns := [("status", a "ans"), ("rev", inc (f "rev"))]

def supersedeEvent : EventDecl where
  name := "supersede"
  args := [genArg "ngen"]
  guard := andE (lt (f "tgen") (a "ngen")) actionable
  assigns := [("status", .enumLit "status" "superseded"), ("rev", inc (f "rev"))]

def actionableQuery : QueryDecl := { name := "actionable", ty := .base .bool, body := actionable }

def settledQuery : QueryDecl := { name := "settled", ty := .base .bool, body := settled }

def serverRequestMachine : Machine where
  name := "serverrequest"
  enums := [{ name := "status", ctors := ["none", "open", "accepted", "done", "rejected", "superseded"] }]
  params := ["maxGen", "maxRev"]
  fields := [
    { name := "status", ty := .scalar (.enum "status"), init := .scalar (.enum 0) },
    { name := "rev", ty := .scalar (.nat "maxRev"), init := .scalar (.nat 0) },
    { name := "tgen", ty := .scalar (.nat "maxGen"), init := .scalar (.nat 0) },
    { name := "prop", ty := .scalar .bool, init := .scalar (.bool false) },
    { name := "prev", ty := .scalar (.nat "maxRev"), init := .scalar (.nat 0) }
  ]
  events := [createEvent, answerSameEvent, answerEvent, supersedeEvent]
  queries := [actionableQuery, settledQuery]

end KanderFormal.Machines.ServerRequest

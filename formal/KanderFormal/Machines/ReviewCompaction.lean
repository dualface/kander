import KanderFormal.Semantics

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

def eligibleExpr : Expr :=
  andE (f "baseEvaluated") (andE baseSixHoldExpr (f "condSuccessor"))

def evalBaseEvent : EventDecl where
  name := "evalBase"
  args := [boolArg "runFinal", boolArg "published", boolArg "batchClosed", boolArg "membersFinal", boolArg "groupSettled", boolArg "retention"]
  guard := notE (f "baseEvaluated")
  assigns := [
    ("baseEvaluated", .boolLit true),
    ("condRunFinal", a "runFinal"),
    ("condPublished", a "published"),
    ("condBatchClosed", a "batchClosed"),
    ("condMembersFinal", a "membersFinal"),
    ("condGroupSettled", a "groupSettled"),
    ("condRetention", a "retention"),
    ("condSuccessor", .boolLit true)
  ]

def markSuccessorUnsettledEvent : EventDecl where
  name := "markSuccessorUnsettled"
  args := []
  guard := andE (f "baseEvaluated") (f "condSuccessor")
  assigns := [("condSuccessor", .boolLit false)]

def compactEvent : EventDecl where
  name := "compact"
  args := [boolArg "dryRun"]
  guard := andE eligibleExpr (andE (notE (a "dryRun")) (notE (f "compacted")))
  assigns := [("compacted", .boolLit true)]

def restartRoundEvent : EventDecl where
  name := "restartRound"
  args := []
  guard := f "baseEvaluated"
  assigns := [
    ("baseEvaluated", .boolLit false),
    ("condRunFinal", .boolLit false),
    ("condPublished", .boolLit false),
    ("condBatchClosed", .boolLit false),
    ("condMembersFinal", .boolLit false),
    ("condGroupSettled", .boolLit false),
    ("condRetention", .boolLit false),
    ("condSuccessor", .boolLit false)
  ]

def isEligibleQuery : QueryDecl where
  name := "isEligible"
  ty := .base .bool
  body := eligibleExpr

def isProtectiveOnlyQuery : QueryDecl where
  name := "isProtectiveOnly"
  ty := .base .bool
  body := andE (f "baseEvaluated")
    (andE (andE (f "condMembersFinal") (andE (f "condGroupSettled") (andE (f "condRetention") (f "condSuccessor"))))
      (orE (notE (f "condRunFinal")) (orE (notE (f "condPublished")) (notE (f "condBatchClosed")))))

def isCompactedDoneQuery : QueryDecl where
  name := "isCompactedDone"
  ty := .base .bool
  body := f "compacted"

def reviewCompactionMachine : Machine where
  name := "reviewcompaction"
  enums := []
  params := []
  fields := [
    ⟨"baseEvaluated", .scalar .bool, boolV false⟩,
    ⟨"condRunFinal", .scalar .bool, boolV false⟩,
    ⟨"condPublished", .scalar .bool, boolV false⟩,
    ⟨"condBatchClosed", .scalar .bool, boolV false⟩,
    ⟨"condMembersFinal", .scalar .bool, boolV false⟩,
    ⟨"condGroupSettled", .scalar .bool, boolV false⟩,
    ⟨"condRetention", .scalar .bool, boolV false⟩,
    ⟨"condSuccessor", .scalar .bool, boolV false⟩,
    ⟨"compacted", .scalar .bool, boolV false⟩
  ]
  events := [evalBaseEvent, markSuccessorUnsettledEvent, compactEvent, restartRoundEvent]
  queries := [isEligibleQuery, isProtectiveOnlyQuery, isCompactedDoneQuery]

end KanderFormal.Machines.ReviewCompaction

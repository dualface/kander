import KanderFormal.Semantics

/-!
The per-item residual triage reduction kernel (`effectiveResidual` in
`internal/board/residual.go`).

Reduces an item's triage slice in scan order over full 64-bit unsigned sequence
numbers split into `(seqHi, seqLo)` 32-bit words (`0 <= word <= maxWord`):

- Cross-item isolation: records with `sameItem = false` leave all decision and
  proposal state unchanged.
- Role separation: `agent` records update only `latestProposal` and never alter
  `decision` or `effectiveState`; `human` and `leader` records update `decision`.
- Strict sequence precedence (`>`): a record replaces the current best only when
  no prior record of that class exists or its 64-bit `seq` is strictly greater
  than the stored best (`>`), so equal-sequence ties preserve the earlier record.
- Pending proposal visibility: `proposalPending` holds iff a proposal exists and
  either no decision exists or `proposalSeq > decisionSeq` strictly.
-/
namespace KanderFormal.Machines.ResidualEffective

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def eq (x y : Expr) : Expr := .cmp .eq x y
def gt (x y : Expr) : Expr := .cmp .gt x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def wordArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxWord") }
def enumArg (n e : String) : ArgDecl := { name := n, ty := .scalar (.enum e) }

/-- Strict 64-bit unsigned greater-than on `(hi, lo)` 32-bit word pairs. -/
def seqGt (aHi aLo bHi bLo : Expr) : Expr :=
  orE (gt aHi bHi) (andE (eq aHi bHi) (gt aLo bLo))

def isAgent : Expr := eq (a "kind") (.enumLit "authorKind" "agent")

def propWins : Expr :=
  andE (a "sameItem")
    (andE isAgent
      (orE (notE (f "hasProposal"))
        (seqGt (a "seqHi") (a "seqLo") (f "proposalSeqHi") (f "proposalSeqLo"))))

def decWins : Expr :=
  andE (a "sameItem")
    (andE (notE isAgent)
      (orE (notE (f "hasDecision"))
        (seqGt (a "seqHi") (a "seqLo") (f "decisionSeqHi") (f "decisionSeqLo"))))

/-- Observes one triage record in scan order while reducing a single item. -/
def observeEvent : EventDecl where
  name := "observe"
  args := [
    boolArg "sameItem",
    enumArg "kind" "authorKind",
    enumArg "state" "triageState",
    wordArg "seqHi",
    wordArg "seqLo"
  ]
  guard := .boolLit true
  assigns := [
    ("hasDecision", .ite decWins (.boolLit true) (f "hasDecision")),
    ("decisionState", .ite decWins (a "state") (f "decisionState")),
    ("decisionSeqHi", .ite decWins (a "seqHi") (f "decisionSeqHi")),
    ("decisionSeqLo", .ite decWins (a "seqLo") (f "decisionSeqLo")),
    ("hasProposal", .ite propWins (.boolLit true) (f "hasProposal")),
    ("proposalState", .ite propWins (a "state") (f "proposalState")),
    ("proposalSeqHi", .ite propWins (a "seqHi") (f "proposalSeqHi")),
    ("proposalSeqLo", .ite propWins (a "seqLo") (f "proposalSeqLo")),
    ("decisionUpdated", decWins),
    ("proposalUpdated", propWins)
  ]

def residualEffectiveMachine : Machine where
  name := "residualeffective"
  enums := [
    { name := "authorKind", ctors := ["agent", "human", "leader"] },
    { name := "triageState", ctors := ["open", "covered", "batched", "noAction", "carded", "duplicate", "other"] }
  ]
  params := ["maxWord"]
  fields := [
    { name := "hasDecision", ty := .scalar .bool, init := boolV false },
    { name := "decisionState", ty := .scalar (.enum "triageState"), init := enumV 0 },
    { name := "decisionSeqHi", ty := .scalar (.nat "maxWord"), init := natV 0 },
    { name := "decisionSeqLo", ty := .scalar (.nat "maxWord"), init := natV 0 },
    { name := "hasProposal", ty := .scalar .bool, init := boolV false },
    { name := "proposalState", ty := .scalar (.enum "triageState"), init := enumV 0 },
    { name := "proposalSeqHi", ty := .scalar (.nat "maxWord"), init := natV 0 },
    { name := "proposalSeqLo", ty := .scalar (.nat "maxWord"), init := natV 0 },
    { name := "decisionUpdated", ty := .scalar .bool, init := boolV false },
    { name := "proposalUpdated", ty := .scalar .bool, init := boolV false }
  ]
  events := [observeEvent]
  queries := [
    { name := "effectiveState"
      ty := .base (.enum "triageState")
      body := .ite (f "hasDecision") (f "decisionState") (.enumLit "triageState" "open") },
    { name := "proposalPending"
      ty := .base .bool
      body := andE (f "hasProposal")
        (orE (notE (f "hasDecision"))
          (seqGt (f "proposalSeqHi") (f "proposalSeqLo") (f "decisionSeqHi") (f "decisionSeqLo"))) }
  ]

end KanderFormal.Machines.ResidualEffective

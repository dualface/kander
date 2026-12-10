import KanderFormal.Semantics

/-! The card management, request confirmation, document protection, assignment,
and decision guard state machine (E1).

Models the persistent card-management invariants across all seven card-management
routes (`POST /projects/{project}/tasks`,
`PUT /projects/{project}/tasks/{task}/documents/{path...}`,
`POST /projects/{project}/tasks/{task}/confirm`,
`POST /projects/{project}/tasks/{task}/assignee`,
`POST /projects/{project}/tasks/{task}/decisions/human`,
`POST /projects/{project}/tasks/{task}/decisions/leader`,
`POST /projects/{project}/tasks/{task}/decision-mode`) plus the `move`
idempotency `applied()` check for request cards (`internal/server/project.go`)
and lifecycle column synchronization (`lifecycleMove`).

Per-call and disk-snapshot observations (`slugValid`, `hasCardReview`,
`hasSubmitterQuestions`, `dupDecisionMode`, `hasAuthorization`, etc.) are event
arguments rather than persistent state fields. Every query is zero-argument
(`Typing.lean:175-176`). -/
namespace KanderFormal.Machines.CardManagement

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def isCol (x : Expr) (c : String) : Expr := .cmp .eq x (.enumLit "column" c)
def neCol (x : Expr) (c : String) : Expr := .cmp .ne x (.enumLit "column" c)
def isMode (x : Expr) (c : String) : Expr := .cmp .eq x (.enumLit "decisionMode" c)
def isKind (x : Expr) (c : String) : Expr := .cmp .eq x (.enumLit "decisionKind" c)
def isPath (x : Expr) (c : String) : Expr := .cmp .eq x (.enumLit "docPathKind" c)
def nePath (x : Expr) (c : String) : Expr := .cmp .ne x (.enumLit "docPathKind" c)

def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩

def inCols (x : Expr) : List String → Expr
  | [] => ff
  | [c] => isCol x c
  | c :: cs => orE (isCol x c) (inCols x cs)

/-- The column transition table matching `Machines.CardLifecycle.table`. -/
def table : List (String × List String) := [
  ("backlog", ["todo", "archived", "trash"]),
  ("todo", ["backlog", "working", "archived", "trash"]),
  ("working", ["review", "done", "archived", "trash"]),
  ("review", ["working", "done", "archived", "trash"]),
  ("done", ["archived", "trash"])
]

def inTable (x y : Expr) : Expr :=
  table.foldr (fun (src, dsts) acc => orE (andE (isCol x src) (inCols y dsts)) acc) ff

def notFinal : Expr :=
  andE (neCol (f "column") "archived") (neCol (f "column") "trash")

def incNat (fieldName : String) : Expr :=
  .add (f fieldName) (.natLit 1)

/-! ## Events -/

/-- `POST /projects/{project}/tasks` (`board.newTask`). -/
def createCardEvent : EventDecl where
  name := "createCard"
  args := [
    flag "slugValid",
    flag "titleValid",
    flag "kindValid",
    flag "submitterValid",
    flag "descValid",
    flag "idFree",
    flag "hasRequestDesc"
  ]
  guard :=
    andE (notE (f "exists"))
      (andE (a "slugValid")
        (andE (a "titleValid")
          (andE (a "kindValid")
            (andE (a "submitterValid")
              (andE (a "descValid") (a "idFree"))))))
  assigns := [
    ("exists", tt),
    ("column", .enumLit "column" "backlog"),
    ("isRequest", a "hasRequestDesc"),
    ("decisionMode", .enumLit "decisionMode" "leader"),
    ("confirmCount", .natLit 0),
    ("decisionCount", .natLit 0)
  ]

/-- Column transitions outside card-management endpoints (ordinary `move`,
`claim`, `terminate`, `archive`, `todo -> backlog`). Refuses ordinary
`backlog -> todo` when `isRequest = true` (`board.snapshot.go:204`). -/
def lifecycleMoveEvent : EventDecl where
  name := "lifecycleMove"
  args := [⟨"to", .scalar (.enum "column")⟩]
  guard :=
    andE (f "exists")
      (andE (inTable (f "column") (a "to"))
        (notE (andE (f "isRequest")
          (andE (isCol (f "column") "backlog") (isCol (a "to") "todo")))))
  assigns := [
    ("column", a "to")
  ]

/-- `PUT /projects/{project}/tasks/{task}/documents/{path...}`
(`server.putDocument` + `board.UpdateDocument` + `board.Transaction.putBytes`).
Protects producer-owned paths, `request.md` on request cards, non-`spec.md`
contract decisions, and archived cards (`trash` remains writable by document
update per `CardLifecycle`). Never modifies managed card-management fields. -/
def putDocumentEvent : EventDecl where
  name := "putDocument"
  args := [
    flag "pathMatch",
    flag "digestMatch",
    flag "utf8Valid",
    flag "revisionMatch",
    flag "claimHolderOk",
    flag "wrapUpOk",
    flag "pathSafe",
    ⟨"pathKind", .scalar (.enum "docPathKind")⟩,
    flag "hasContractDecision",
    flag "specContentOk"
  ]
  guard :=
    andE (f "exists")
      (andE (a "pathMatch")
        (andE (a "digestMatch")
          (andE (a "utf8Valid")
            (andE (a "revisionMatch")
              (andE (a "claimHolderOk")
                (andE (a "wrapUpOk")
                  (andE (a "pathSafe")
                    (andE (nePath (a "pathKind") "producerManaged")
                      (andE (notE (andE (isPath (a "pathKind") "requestMd") (f "isRequest")))
                        (andE (orE (isPath (a "pathKind") "spec") (notE (a "hasContractDecision")))
                          (andE (neCol (f "column") "archived")
                            (orE (nePath (a "pathKind") "spec") (a "specContentOk")))))))))))))
  assigns := []

/-- `POST /projects/{project}/tasks/{task}/confirm`
(`server.confirmRequest` + `board.ConfirmRequest` + `checkConfirmation` +
`appendConfirmation`). Only request cards in `backlog` with no open submitter
questions and a recorded `CARD_REVIEW` can confirm into `todo`. -/
def confirmRequestEvent : EventDecl where
  name := "confirmRequest"
  args := [
    flag "canonicalID",
    flag "expectedRevNonZero",
    flag "revisionMatch",
    flag "actorPresent",
    flag "hasCardReview",
    flag "hasSubmitterQuestions"
  ]
  guard :=
    andE (f "exists")
      (andE (a "canonicalID")
        (andE (a "expectedRevNonZero")
          (andE (a "revisionMatch")
            (andE (a "actorPresent")
              (andE (f "isRequest")
                (andE (isCol (f "column") "backlog")
                  (andE (notE (a "hasSubmitterQuestions")) (a "hasCardReview"))))))))
  assigns := [
    ("column", .enumLit "column" "todo"),
    ("confirmCount", incNat "confirmCount")
  ]

/-- `internal/server/project.go:471` `move`'s idempotency `applied()` check for
`target == "todo"`. An ordinary move into `todo` must never treat a request
card's `todo` state as proof that the ordinary move committed. -/
def checkMoveAppliedToTodoEvent : EventDecl where
  name := "checkMoveAppliedToTodo"
  args := [flag "revAdvanced"]
  guard :=
    andE (f "exists")
      (andE (isCol (f "column") "todo")
        (andE (a "revAdvanced") (notE (f "isRequest"))))
  assigns := []

/-- `POST /projects/{project}/tasks/{task}/assignee`
(`server.assign` + `board.Assign`). Blocked in both `archived` and `trash`. -/
def assignCardEvent : EventDecl where
  name := "assignCard"
  args := [
    flag "canonicalID",
    flag "assigneeValid",
    flag "authAllowed",
    flag "revisionMatch",
    flag "dupAssignee"
  ]
  guard :=
    andE (f "exists")
      (andE (a "canonicalID")
        (andE (a "assigneeValid")
          (andE (a "authAllowed")
            (andE (a "revisionMatch")
              (andE (notE (a "dupAssignee")) notFinal)))))
  assigns := []

/-- `POST /projects/{project}/tasks/{task}/decision-mode`
(`server.writeDecision` + `board.Transaction.SetDecisionMode`). Blocked in
`archived` and `trash` and on duplicate `DECISION_MODE` header lines. -/
def setDecisionModeEvent : EventDecl where
  name := "setDecisionMode"
  args := [
    flag "canonicalID",
    flag "modeValid",
    ⟨"mode", .scalar (.enum "decisionMode")⟩,
    flag "dupDecisionMode"
  ]
  guard :=
    andE (f "exists")
      (andE (a "canonicalID")
        (andE (a "modeValid")
          (andE (notE (a "dupDecisionMode")) notFinal)))
  assigns := [
    ("decisionMode", a "mode")
  ]

/-- `POST /projects/{project}/tasks/{task}/decisions/{human,leader}`
(`server.registerDecisionRoutes` + `board.Transaction.RecordDecision`).
Enforces:
- non-final (`not archived ∧ not trash`),
- `leader` decisions require `decisionMode == leader`, `!dupDecisionMode`,
  and a valid `authorization` block,
- `human` decisions forbid `authorization` and remain allowed even when
  `decisionMode == assignee` or `dupDecisionMode == true`. -/
def recordDecisionEvent : EventDecl where
  name := "recordDecision"
  args := [
    flag "canonicalID",
    ⟨"kind", .scalar (.enum "decisionKind")⟩,
    flag "dupDecisionMode",
    flag "channelValid",
    flag "questionValid",
    flag "answerValid",
    flag "optionsValid",
    flag "recordedByValid",
    flag "hasAuthorization",
    flag "authFieldsValid"
  ]
  guard :=
    andE (f "exists")
      (andE (a "canonicalID")
        (andE notFinal
          (andE (orE (isKind (a "kind") "human")
              (andE (isMode (f "decisionMode") "leader") (notE (a "dupDecisionMode"))))
            (andE (a "channelValid")
              (andE (a "questionValid")
                (andE (a "answerValid")
                  (andE (a "optionsValid")
                    (andE (a "recordedByValid")
                      (orE (andE (isKind (a "kind") "human") (notE (a "hasAuthorization")))
                        (andE (isKind (a "kind") "leader")
                          (andE (a "hasAuthorization") (a "authFieldsValid"))))))))))))
  assigns := [
    ("decisionCount", incNat "decisionCount")
  ]

/-! ## Machine definition -/

def cardManagementMachine : Machine where
  name := "cardmanagement"
  enums := [
    ⟨"column", ["backlog", "todo", "working", "review", "done", "archived", "trash"]⟩,
    ⟨"decisionMode", ["leader", "assignee"]⟩,
    ⟨"decisionKind", ["human", "leader"]⟩,
    ⟨"docPathKind", ["spec", "requestMd", "producerManaged", "ordinary"]⟩
  ]
  params := ["maxConfirm", "maxDecision"]
  fields := [
    ⟨"exists", .scalar .bool, boolV false⟩,
    ⟨"column", .scalar (.enum "column"), enumV 0⟩,
    ⟨"isRequest", .scalar .bool, boolV false⟩,
    ⟨"decisionMode", .scalar (.enum "decisionMode"), enumV 0⟩,
    ⟨"confirmCount", .scalar (.nat "maxConfirm"), natV 0⟩,
    ⟨"decisionCount", .scalar (.nat "maxDecision"), natV 0⟩
  ]
  events := [
    createCardEvent,
    lifecycleMoveEvent,
    putDocumentEvent,
    confirmRequestEvent,
    checkMoveAppliedToTodoEvent,
    assignCardEvent,
    setDecisionModeEvent,
    recordDecisionEvent
  ]
  queries := [
    ⟨"decisionWritable", .base .bool, andE (f "exists") notFinal⟩,
    ⟨"assignable", .base .bool, andE (f "exists") notFinal⟩,
    ⟨"isArchived", .base .bool, andE (f "exists") (isCol (f "column") "archived")⟩,
    ⟨"requiresConfirmForTodo", .base .bool,
      andE (f "exists") (andE (f "isRequest") (isCol (f "column") "backlog"))⟩,
    ⟨"leaderDecisionAllowed", .base .bool,
      andE (f "exists") (andE notFinal (isMode (f "decisionMode") "leader"))⟩
  ]

end KanderFormal.Machines.CardManagement

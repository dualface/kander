import KanderFormal.Semantics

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

def table : List (String × List String) := [
  ("backlog", ["todo", "archived", "trash"]),
  ("todo", ["backlog", "working", "archived", "trash"]),
  ("working", ["handedOff", "review", "done", "archived", "trash"]),
  ("review", ["working", "done", "archived", "trash"]),
  ("done", ["archived", "trash"]),
  ("handedOff", ["archived", "trash"])
]

def inTable (x y : Expr) : Expr :=
  table.foldr (fun (src, dsts) acc => orE (andE (isCol x src) (inCols y dsts)) acc) ff

def notFinal : Expr :=
  andE (neCol (f "column") "archived") (neCol (f "column") "trash")

def incNat (fieldName : String) : Expr :=
  .add (f fieldName) (.natLit 1)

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

def checkMoveAppliedToTodoEvent : EventDecl where
  name := "checkMoveAppliedToTodo"
  args := [flag "revAdvanced"]
  guard :=
    andE (f "exists")
      (andE (isCol (f "column") "todo")
        (andE (a "revAdvanced") (notE (f "isRequest"))))
  assigns := []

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

def cardManagementMachine : Machine where
  name := "cardmanagement"
  enums := [
    ⟨"column", ["backlog", "todo", "working", "review", "done", "archived", "trash", "handedOff"]⟩,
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

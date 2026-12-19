import KanderFormal.Semantics

namespace KanderFormal.Machines.CardLifecycle

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def isCol (x : Expr) (c : String) : Expr := .cmp .eq x (.enumLit "column" c)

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

def column : Expr := f "column"
def held : Expr := inCols column ["working", "review"]

def moveEvent : EventDecl where
  name := "move"
  args := [{ name := "to", ty := .scalar (.enum "column") }, { name := "member", ty := .scalar .bool }]
  guard := inTable column (a "to")
  assigns := [
    ("column", a "to"),
    ("frozen", tt),
    ("excluded", orE (f "excluded") (andE (a "member")
      (andE (inCols (a "to") ["archived", "trash"])
        (notE (andE (isCol (a "to") "archived") (isCol column "done"))))))
  ]

def rollbackEvent : EventDecl where
  name := "rollback"
  args := [{ name := "toTodo", ty := .scalar .bool }, { name := "owns", ty := .scalar .bool }]
  guard := andE (a "owns") (andE held (orE (notE (a "toTodo")) (isCol column "working")))
  assigns := [("column", .ite (a "toTodo") (.enumLit "column" "todo") column)]

def dispatchMoveEvent : EventDecl where
  name := "dispatchMove"
  args := [{ name := "authorized", ty := .scalar .bool }]
  guard := andE (a "authorized") (isCol column "working")
  assigns := [("column", .enumLit "column" "working")]

def recoverEvent : EventDecl where
  name := "recover"
  args := [{ name := "cas", ty := .scalar .bool }, { name := "blocked", ty := .scalar .bool },
    { name := "unbound", ty := .scalar .bool }, { name := "settled", ty := .scalar .bool }]
  guard := andE (andE (a "cas") (andE (a "blocked") (andE (a "unbound") (a "settled")))) held
  assigns := [("column", .enumLit "column" "working")]

def recordsDecision : Expr :=
  andE (f "frozen") (andE (a "decision") (notE (.cmp .eq (a "change") (.enumLit "change" "none"))))

def updateEvent : EventDecl where
  name := "update"
  args := [{ name := "change", ty := .scalar (.enum "change") }, { name := "decision", ty := .scalar .bool }]
  guard := andE (notE (isCol column "archived"))
    (orE (.cmp .eq (a "change") (.enumLit "change" "none"))
      (orE (notE (f "frozen"))
        (orE (a "decision") (andE (.cmp .eq (a "change") (.enumLit "change" "ticks")) held))))
  assigns := [("decisions", .ite recordsDecision (.add (f "decisions") (.natLit 1)) (f "decisions"))]

def cardLifecycleMachine : Machine where
  name := "cardlifecycle"
  enums := [
    { name := "column", ctors := ["backlog", "todo", "working", "review", "done", "archived", "trash", "handedOff"] },
    { name := "change", ctors := ["none", "ticks", "other"] }
  ]
  params := ["maxDecision"]
  fields := [
    { name := "column", ty := .scalar (.enum "column"), init := .scalar (.enum 0) },
    { name := "frozen", ty := .scalar .bool, init := .scalar (.bool false) },
    { name := "decisions", ty := .scalar (.nat "maxDecision"), init := .scalar (.nat 0) },
    { name := "excluded", ty := .scalar .bool, init := .scalar (.bool false) }
  ]
  events := [moveEvent, rollbackEvent, dispatchMoveEvent, recoverEvent, updateEvent]
  queries := [
    { name := "held", ty := .base .bool, body := held },
    { name := "frozenContract", ty := .base .bool, body := f "frozen" }
  ]

end KanderFormal.Machines.CardLifecycle

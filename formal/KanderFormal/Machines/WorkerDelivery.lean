import KanderFormal.Semantics

namespace KanderFormal.Machines.WorkerDelivery

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def add1 (x : Expr) : Expr := .add x (.natLit 1)
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }

def srvLit (c : String) : Expr := .enumLit "srvState" c
def stgLit (c : String) : Expr := .enumLit "delivStage" c
def srvIs (c : String) : Expr := eq (f "srv") (srvLit c)
def stgIs (c : String) : Expr := eq (f "stage") (stgLit c)

def seedLegacyEvent : EventDecl where
  name := "seedLegacy"
  args := []
  guard := andE (srvIs "open") (andE (notE (f "delivered")) (andE (stgIs "idle") (eq (f "typedCount") (.natLit 0))))
  assigns := [("srv", srvLit "legacyReserved")]

def reserveEvent : EventDecl where
  name := "reserve"
  args := []
  guard := andE (srvIs "open") (andE (notE (f "delivered")) (stgIs "idle"))
  assigns := [("srv", srvLit "reserved"), ("stage", stgLit "reserved")]

def resumeEvent : EventDecl where
  name := "resume"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "idle"))
  assigns := [("stage", stgLit "reserved")]

def abortBeforeMarkEvent : EventDecl where
  name := "abortBeforeMark"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "reserved"))
  assigns := [("stage", stgLit "idle")]

def markDeliveredEvent : EventDecl where
  name := "markDelivered"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "reserved"))
  assigns := [("delivered", tt), ("stage", stgLit "marked")]

def typePromptEvent : EventDecl where
  name := "typePrompt"
  args := [boolArg "ok"]
  guard := andE (stgIs "marked") (andE (f "delivered") (lt (f "typedCount") (p "maxTyped")))
  assigns := [
    ("typedCount", add1 (f "typedCount")),
    ("stage", .ite (a "ok") (stgLit "prompted") (stgLit "promptFailed"))
  ]

def recordTypedEvent : EventDecl where
  name := "recordTyped"
  args := []
  guard := andE (stgIs "prompted") (srvIs "reserved")
  assigns := [("srv", srvLit "typed")]

def recordAckEvent : EventDecl where
  name := "recordAck"
  args := []
  guard := andE (stgIs "prompted") (orE (srvIs "reserved") (srvIs "typed"))
  assigns := [("srv", srvLit "acked"), ("stage", stgLit "idle")]

def holderFinishEvent : EventDecl where
  name := "holderFinish"
  args := []
  guard := andE (ne (f "srv") (srvLit "rejected")) (ne (f "srv") (srvLit "finished"))
  assigns := [("srv", srvLit "finished"), ("stage", stgLit "idle")]

def workerRestartEvent : EventDecl where
  name := "workerRestart"
  args := []
  guard := tt
  assigns := [("stage", stgLit "idle")]

def deliverableQuery : QueryDecl where
  name := "deliverable"
  ty := .base .bool
  body := andE (notE (f "delivered")) (andE (stgIs "idle") (orE (srvIs "open") (srvIs "reserved")))

def reservedUntypedQuery : QueryDecl where
  name := "reservedUntyped"
  ty := .base .bool
  body := andE (notE (f "delivered")) (srvIs "reserved")

def canTypeQuery : QueryDecl where
  name := "canType"
  ty := .base .bool
  body := andE (stgIs "marked") (f "delivered")

def terminalQuery : QueryDecl where
  name := "terminal"
  ty := .base .bool
  body := orE (srvIs "rejected") (orE (srvIs "finished") (srvIs "acked"))

def workerDeliveryMachine : Machine where
  name := "workerdelivery"
  enums := [
    { name := "srvState", ctors := ["open", "reserved", "legacyReserved", "typed", "acked", "rejected", "finished"] },
    { name := "delivStage", ctors := ["idle", "reserved", "marked", "prompted", "promptFailed"] }
  ]
  params := ["maxTyped"]
  fields := [
    { name := "srv", ty := .scalar (.enum "srvState"), init := enumV 0 },
    { name := "delivered", ty := .scalar .bool, init := boolV false },
    { name := "stage", ty := .scalar (.enum "delivStage"), init := enumV 0 },
    { name := "typedCount", ty := .scalar (.nat "maxTyped"), init := natV 0 }
  ]
  events := [
    seedLegacyEvent,
    reserveEvent,
    resumeEvent,
    abortBeforeMarkEvent,
    markDeliveredEvent,
    typePromptEvent,
    recordTypedEvent,
    recordAckEvent,
    holderFinishEvent,
    workerRestartEvent
  ]
  queries := [deliverableQuery, reservedUntypedQuery, canTypeQuery, terminalQuery]

end KanderFormal.Machines.WorkerDelivery

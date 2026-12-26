import KanderFormal.Semantics

namespace KanderFormal.Machines.ServerClaim

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eq (x y : Expr) : Expr := .cmp .eq x y
def inc (x : Expr) : Expr := .add x (.natLit 1)

def statusIs (c : String) : Expr := eq (f "status") (.enumLit "status" c)
def gen : Expr := f "gen"

def holder : Expr :=
  andE (statusIs "active") (andE (eq (a "tg") gen) (eq (a "g") gen))

def leaseInvalid : Expr :=
  orE (notE (statusIs "active")) (andE (eq (a "tg") gen) (notE (eq (a "g") gen)))

def genArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxGen") }
def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def holderArgs : List ArgDecl := [genArg "g", genArg "tg"]

def claimEvent : EventDecl where
  name := "claim"
  args := [boolArg "fresh"]
  guard := andE (notE (f "held")) (orE (statusIs "none") (a "fresh"))
  assigns := [("held", tt), ("status", .enumLit "status" "active"), ("gen", inc gen), ("live", tt)]

def renewEvent : EventDecl where
  name := "renew"
  args := holderArgs
  guard := holder
  assigns := [("live", tt)]

def writeEvent : EventDecl where
  name := "write"
  args := holderArgs ++ [boolArg "terminate"]
  guard := orE holder (andE (a "terminate") leaseInvalid)
  assigns := []

def leaveEvent : EventDecl where
  name := "leave"
  args := holderArgs ++ [boolArg "terminate"]
  guard := andE (f "held") (orE holder (andE (a "terminate") leaseInvalid))
  assigns := [("held", ff),
    ("status", .ite (statusIs "none") (.enumLit "status" "none") (.enumLit "status" "released"))]

def releaseEvent : EventDecl where
  name := "release"
  args := holderArgs
  guard := holder
  assigns := [("status", .enumLit "status" "lost"), ("live", ff)]

def rollbackEvent : EventDecl where
  name := "rollback"
  args := holderArgs
  guard := holder
  assigns := [("held", ff), ("status", .enumLit "status" "released")]

def takeoverEvent : EventDecl where
  name := "takeover"
  args := [genArg "expected", boolArg "fresh", boolArg "restart"] ++ holderArgs
  guard := andE (f "held") (andE (eq (a "expected") gen) (andE (a "fresh")
    (orE (notE (andE (statusIs "active") (f "live"))) (andE (a "restart") holder))))
  assigns := [("status", .enumLit "status" "active"), ("gen", inc gen), ("live", tt)]

def startupEvent : EventDecl where
  name := "startup"
  args := []
  guard := statusIs "active"
  assigns := [("live", tt)]

def standingEvent : EventDecl where
  name := "standing"
  args := [genArg "g"]
  guard := andE (statusIs "active") (eq gen (a "g"))
  assigns := []

def expireEvent : EventDecl where
  name := "expire"
  args := []
  guard := f "live"
  assigns := [("live", ff)]

def pendingEvent : EventDecl where
  name := "pending"
  args := [boolArg "moved"]
  guard := notE (f "held")
  assigns := [("held", a "moved"), ("status", .enumLit "status" "pending"), ("gen", inc gen), ("live", ff)]

def reconcileEvent : EventDecl where
  name := "reconcile"
  args := [boolArg "owner"]
  guard := tt
  assigns := [
    ("status", .ite (andE (statusIs "pending") (andE (f "held") (a "owner"))) (.enumLit "status" "active")
      (.ite (orE (statusIs "pending") (andE (statusIs "active") (notE (f "held"))))
        (.enumLit "status" "released") (f "status"))),
    ("live", orE (f "live") (andE (statusIs "pending") (andE (f "held") (a "owner"))))
  ]

def serverClaimMachine : Machine where
  name := "serverclaim"
  enums := [{ name := "status", ctors := ["none", "pending", "active", "lost", "released", "lapsed"] }]
  params := ["maxGen"]
  fields := [
    { name := "held", ty := .scalar .bool, init := .scalar (.bool false) },
    { name := "status", ty := .scalar (.enum "status"), init := .scalar (.enum 0) },
    { name := "gen", ty := .scalar (.nat "maxGen"), init := .scalar (.nat 0) },
    { name := "live", ty := .scalar .bool, init := .scalar (.bool false) }
  ]
  events := [claimEvent, renewEvent, writeEvent, leaveEvent, releaseEvent, rollbackEvent, takeoverEvent,
    expireEvent, pendingEvent, reconcileEvent, startupEvent, standingEvent]
  queries := [
    { name := "valid", ty := .base .bool, body := andE (statusIs "active") (f "live") },
    { name := "hasStanding", ty := .base .bool, body := statusIs "active" },
    { name := "shown", ty := .base (.enum "status"),
      body := .ite (andE (statusIs "active") (notE (f "live"))) (.enumLit "status" "lapsed") (f "status") }
  ]

end KanderFormal.Machines.ServerClaim

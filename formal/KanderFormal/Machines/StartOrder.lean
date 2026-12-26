import KanderFormal.Semantics

namespace KanderFormal.Machines.StartOrder

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def zero : Expr := .natLit 0

def stIs (c : String) : Expr := eq (f "st") (.enumLit "st" c)
def st (c : String) : Expr := .enumLit "st" c
def unbound : Expr := eq (f "bgen") zero
def boundTo (g : Expr) : Expr := andE (ne (f "bgen") zero) (eq (f "bgen") g)

def genArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxGen") }
def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }

def createEvent : EventDecl where
  name := "create"
  args := []
  guard := stIs "none"
  assigns := [("st", st "pending")]

def acceptEvent : EventDecl where
  name := "accept"
  args := [boolArg "target"]
  guard := andE (stIs "pending") (a "target")
  assigns := [("st", st "accepted")]

def claimEvent : EventDecl where
  name := "claim"
  args := [boolArg "target", boolArg "task", genArg "gen"]
  guard := andE (stIs "accepted") (andE unbound (andE (a "target") (andE (a "task") (ne (a "gen") zero))))
  assigns := [("bgen", a "gen")]

def confirmEvent : EventDecl where
  name := "confirm"
  args := [genArg "gen"]
  guard := andE (stIs "accepted") (boundTo (a "gen"))
  assigns := [("st", st "started")]

def rollbackEvent : EventDecl where
  name := "rollback"
  args := [genArg "gen"]
  guard := andE (stIs "accepted") (boundTo (a "gen"))
  assigns := [("st", st "failed")]

def supersedeEvent : EventDecl where
  name := "supersede"
  args := [genArg "gen"]
  guard := andE (stIs "accepted") (boundTo (a "gen"))
  assigns := [("st", st "failed")]

def failEvent : EventDecl where
  name := "fail"
  args := [boolArg "target"]
  guard := andE (stIs "accepted") (andE unbound (a "target"))
  assigns := [("st", st "failed")]

def cancelEvent : EventDecl where
  name := "cancel"
  args := []
  guard := orE (stIs "pending") (andE (stIs "accepted") unbound)
  assigns := [("st", st "cancelled")]

def expireEvent : EventDecl where
  name := "expire"
  args := [boolArg "due"]
  guard := andE (stIs "pending") (a "due")
  assigns := [("st", st "expired")]

def hostLostEvent : EventDecl where
  name := "hostLost"
  args := [boolArg "lost"]
  guard := andE (stIs "accepted") (andE unbound (a "lost"))
  assigns := [("st", st "failed")]

def preemptEvent : EventDecl where
  name := "preempt"
  args := []
  guard := andE (orE (stIs "pending") (stIs "accepted")) unbound
  assigns := [("st", st "failed")]

def openQuery : QueryDecl := { name := "open", ty := .base .bool, body := orE (stIs "pending") (stIs "accepted") }

def cancellableQuery : QueryDecl :=
  { name := "cancellable", ty := .base .bool, body := orE (stIs "pending") (andE (stIs "accepted") unbound) }

def retryAcceptQuery : QueryDecl :=
  { name := "retryAccept", ty := .base .bool, body := andE (stIs "accepted") unbound }
def retryCancelQuery : QueryDecl :=
  { name := "retryCancel", ty := .base .bool, body := andE (stIs "cancelled") unbound }

def retryUnclaimedQuery : QueryDecl :=
  ⟨"retryUnclaimed", .base .bool, andE unbound (orE (stIs "failed") (stIs "expired"))⟩

def startOrderMachine : Machine where
  name := "startorder"
  enums := [{ name := "st", ctors := ["none", "pending", "accepted", "started", "failed", "cancelled", "expired"] }]
  params := ["maxGen"]
  fields := [
    { name := "st", ty := .scalar (.enum "st"), init := .scalar (.enum 0) },
    { name := "bgen", ty := .scalar (.nat "maxGen"), init := .scalar (.nat 0) }
  ]
  events := [createEvent, acceptEvent, claimEvent, confirmEvent, rollbackEvent, supersedeEvent, failEvent,
    cancelEvent, expireEvent, hostLostEvent, preemptEvent]
  queries := [openQuery, cancellableQuery, retryAcceptQuery, retryCancelQuery, retryUnclaimedQuery]

end KanderFormal.Machines.StartOrder

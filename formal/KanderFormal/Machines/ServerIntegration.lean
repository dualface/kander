import KanderFormal.Semantics

namespace KanderFormal.Machines.ServerIntegration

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
def inc (x : Expr) : Expr := .add x (.natLit 1)
def zero : Expr := .natLit 0

def statusIs (c : String) : Expr := eq (f "status") (.enumLit "status" c)
def phaseIs (c : String) : Expr := eq (f "phase") (.enumLit "phase" c)
def purposeIs (c : String) : Expr := eq (f "purpose") (.enumLit "purpose" c)
def gen : Expr := f "gen"
def rev : Expr := f "rev"
def auth : Expr := f "auth"

def valid : Expr := andE (statusIs "active") (f "live")

def owner : Expr :=
  andE (a "hdr") (andE (statusIs "active") (andE (eq (a "g") gen)
    (andE (a "client") (eq (a "tg") gen))))

def actor : Expr :=
  andE (a "actorStanding") (andE (eq (a "actorGen") auth) (andE (a "actorExec") (a "actorClient")))

def lease : Expr := andE owner actor

def revOk : Expr := andE (eq (a "expRev") rev) (andE (ne (a "expRev") zero) (a "room"))

def genArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxGen") }
def revArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxRev") }
def authArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxAuth") }
def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def purposeArg (n : String) : ArgDecl := { name := n, ty := .scalar (.enum "purpose") }

def ownerArgs : List ArgDecl := [boolArg "hdr", genArg "g", genArg "tg", boolArg "client"]
def actorArgs : List ArgDecl :=
  [boolArg "actorStanding", authArg "actorGen", boolArg "actorExec", boolArg "actorClient"]
def leaseArgs : List ArgDecl := ownerArgs ++ actorArgs
def actionArgs : List ArgDecl := leaseArgs ++ [revArg "expRev", boolArg "room"]

def claimEvent : EventDecl where
  name := "claim"
  args := [genArg "expGen", revArg "expRev", boolArg "roomGen", boolArg "roomRev", boolArg "sameExec",
    boolArg "actor", boolArg "actorMatch", authArg "actorGen", purposeArg "purpose", boolArg "contained"]
  guard := andE (notE valid) (andE (eq (a "expGen") gen) (andE (eq (a "expRev") rev)
    (andE (a "roomGen") (andE (a "roomRev") (andE (notE (a "sameExec")) (andE (a "actor")
      (andE (a "actorMatch") (ne (a "purpose") (.enumLit "purpose" "none")))))))))
  assigns := [("status", .enumLit "status" "active"), ("gen", inc gen), ("rev", inc rev), ("live", tt),
    ("phase", .enumLit "phase" "reserved"), ("purpose", a "purpose"), ("contained", a "contained"),
    ("auth", a "actorGen"), ("obs", ff)]

def claimGuardEvent : EventDecl where
  name := "claimGuard"
  args := [boolArg "ticket", boolArg "actor", boolArg "facts"]
  guard := andE (a "ticket") (andE (a "actor") (a "facts"))
  assigns := []

def requireEvent : EventDecl where
  name := "require"
  args := leaseArgs
  guard := lease
  assigns := []

def requireOwnerEvent : EventDecl where
  name := "requireOwner"
  args := ownerArgs
  guard := owner
  assigns := []

def renewEvent : EventDecl where
  name := "renew"
  args := leaseArgs ++ [boolArg "facts"]
  guard := andE lease (a "facts")
  assigns := [("live", tt)]

def checkEvent : EventDecl where
  name := "check"
  args := actionArgs
  guard := andE lease revOk
  assigns := []

def checkOwnerEvent : EventDecl where
  name := "checkOwner"
  args := ownerArgs ++ [revArg "expRev", boolArg "room"]
  guard := andE owner revOk
  assigns := []

def pushingEvent : EventDecl where
  name := "pushing"
  args := actionArgs ++ [boolArg "obsMatch", boolArg "obsSha"]
  guard := andE lease (andE revOk (andE (notE (f "contained")) (andE (phaseIs "reserved") (a "obsMatch"))))
  assigns := [("phase", .enumLit "phase" "pushing"), ("rev", inc rev), ("obs", a "obsSha")]

def confirmEvent : EventDecl where
  name := "confirm"
  args := actionArgs ++ [boolArg "obsSha", boolArg "obsAt", boolArg "edgesOk"]
  guard := andE lease (andE revOk
    (andE (orE (andE (phaseIs "reserved") (f "contained")) (phaseIs "pushing"))
      (andE (a "obsSha") (andE (a "obsAt") (a "edgesOk")))))
  assigns := [("status", .enumLit "status" "released"), ("phase", .enumLit "phase" "integrated"),
    ("live", ff), ("rev", inc rev), ("obs", tt)]

def releaseEvent : EventDecl where
  name := "release"
  args := ownerArgs ++ [revArg "expRev", boolArg "room", boolArg "decision", boolArg "obsEmpty",
    boolArg "obsSha"]
  guard := andE owner (andE revOk (andE (a "decision") (orE (a "obsEmpty") (a "obsSha"))))
  assigns := [("status", .enumLit "status" "released"),
    ("phase", .ite (phaseIs "pushing") (.enumLit "phase" "uncertain") (.enumLit "phase" "released")),
    ("live", ff), ("rev", inc rev), ("obs", a "obsSha")]

def guardEvent : EventDecl where
  name := "guard"
  args := leaseArgs ++ [boolArg "ticket", boolArg "facts"]
  guard := andE lease (andE (a "ticket") (a "facts"))
  assigns := []

def guardReleaseEvent : EventDecl where
  name := "guardRelease"
  args := ownerArgs ++ [boolArg "ticket"]
  guard := andE owner (a "ticket")
  assigns := []

def completionEvent : EventDecl where
  name := "completion"
  args := [boolArg "closed", boolArg "planNA", boolArg "emptyRange", boolArg "noDelivery",
    boolArg "member", boolArg "planIsCommit"]
  guard := orE (andE (a "closed") (andE (orE (a "planNA") (a "emptyRange")) (a "noDelivery")))
    (andE (phaseIs "integrated") (andE (statusIs "released") (andE (purposeIs "deliver") (andE (f "obs")
      (andE (a "member") (andE (a "closed") (a "planIsCommit")))))))
  assigns := []

def startupEvent : EventDecl where
  name := "startup"
  args := []
  guard := statusIs "active"
  assigns := [("live", tt)]

def expireEvent : EventDecl where
  name := "expire"
  args := []
  guard := f "live"
  assigns := [("live", ff)]

def serverIntegrationMachine : Machine where
  name := "serverintegration"
  enums := [
    { name := "status", ctors := ["none", "active", "lost", "released", "lapsed"] },
    { name := "phase", ctors := ["none", "reserved", "pushing", "integrated", "released", "uncertain"] },
    { name := "purpose", ctors := ["none", "initialize", "assemble", "deliver"] }
  ]
  params := ["maxGen", "maxRev", "maxAuth"]
  fields := [
    { name := "status", ty := .scalar (.enum "status"), init := .scalar (.enum 0) },
    { name := "gen", ty := .scalar (.nat "maxGen"), init := .scalar (.nat 0) },
    { name := "rev", ty := .scalar (.nat "maxRev"), init := .scalar (.nat 0) },
    { name := "live", ty := .scalar .bool, init := .scalar (.bool false) },
    { name := "phase", ty := .scalar (.enum "phase"), init := .scalar (.enum 0) },
    { name := "purpose", ty := .scalar (.enum "purpose"), init := .scalar (.enum 0) },
    { name := "contained", ty := .scalar .bool, init := .scalar (.bool false) },
    { name := "auth", ty := .scalar (.nat "maxAuth"), init := .scalar (.nat 0) },
    { name := "obs", ty := .scalar .bool, init := .scalar (.bool false) }
  ]
  events := [claimEvent, claimGuardEvent, requireEvent, requireOwnerEvent, renewEvent, checkEvent,
    checkOwnerEvent, pushingEvent, confirmEvent, releaseEvent, guardEvent, guardReleaseEvent, completionEvent, expireEvent,
    startupEvent]
  queries := [
    { name := "valid", ty := .base .bool, body := valid },
    { name := "shown", ty := .base (.enum "status"),
      body := .ite (andE (statusIs "active") (notE (f "live"))) (.enumLit "status" "lapsed") (f "status") }
  ]

end KanderFormal.Machines.ServerIntegration

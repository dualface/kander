import KanderFormal.Semantics

/-
The host registry decision kernel (`internal/server/hosts.go`).

Models one host entry's heartbeat registration, cross-client hostname
exclusivity refusal, strict online-window pruning (`< HostOnlineWindow`),
replaced-worker conflict detection (`client_id_conflict`), bounded deterministic
eviction (`maxRecentWorkers = 8`, ordered by `(lastHeartbeat, workerID)`),
view rendering (`online` and `conflictVisible`), and exact rollback on
persistence failure (`writeHostsLocked`).
-/
namespace KanderFormal.Machines.HostRegistry

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def eq (x y : Expr) : Expr := .cmp .eq x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def ge (x y : Expr) : Expr := .cmp .ge x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def phaseLit (c : String) : Expr := .enumLit "phase" c
def phaseIs (c : String) : Expr := eq (f "phase") (phaseLit c)
def timeLit (c : String) : Expr := .enumLit "timeOrder" c

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def countArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxRecent") }

/-- `recordHeartbeat` stages a heartbeat write for one client ID. A hostname
used by another client ID is refused without changing state. When accepted, the
machine enters `pendingWrite`, saves rollback fields, computes whether a
replaced worker re-sent within the online window, and computes the bounded
`recentCount` after inserting `hb.WorkerID` and capping at `maxRecent`. -/
def beginHeartbeatEvent : EventDecl where
  name := "beginHeartbeat"
  args := [
    boolArg "nameUsedByOther",
    boolArg "sameWorker",
    boolArg "inPrunedRecent",
    countArg "prunedCount"
  ]
  guard :=
    andE (phaseIs "idle")
      (andE (notE (a "nameUsedByOther"))
        (andE
          (orE (f "found")
            (andE (notE (a "sameWorker"))
              (andE (notE (a "inPrunedRecent")) (eq (a "prunedCount") (.natLit 0)))))
          (orE (notE (a "inPrunedRecent"))
            (orE (ge (a "prunedCount") (.natLit 1)) (eq (p "maxRecent") (.natLit 0))))))
  assigns := [
    ("phase", phaseLit "pendingWrite"),
    ("found", .boolLit true),
    ("conflictTriggered", andE (f "found") (andE (a "inPrunedRecent") (notE (a "sameWorker")))),
    ("conflictActive",
      orE (andE (f "found") (f "conflictActive"))
        (andE (f "found") (andE (a "inPrunedRecent") (notE (a "sameWorker"))))),
    ("recentCount",
      .ite (a "inPrunedRecent")
        (a "prunedCount")
        (.ite (lt (a "prunedCount") (p "maxRecent"))
          (.add (a "prunedCount") (.natLit 1))
          (p "maxRecent"))),
    ("prevFound", f "found"),
    ("prevConflictActive", f "conflictActive"),
    ("prevRecentCount", f "recentCount")
  ]

/-- `writeHostsLocked` succeeded: commit the staged host record and clear the
transient write-rollback fields. -/
def commitWriteEvent : EventDecl where
  name := "commitWrite"
  args := []
  guard := phaseIs "pendingWrite"
  assigns := [
    ("phase", phaseLit "idle"),
    ("conflictTriggered", .boolLit false),
    ("prevFound", .boolLit false),
    ("prevConflictActive", .boolLit false),
    ("prevRecentCount", .natLit 0)
  ]

/-- `writeHostsLocked` failed: restore the exact pre-heartbeat state (including
removing a newly introduced host when `prevFound = false`). -/
def rollbackWriteEvent : EventDecl where
  name := "rollbackWrite"
  args := []
  guard := phaseIs "pendingWrite"
  assigns := [
    ("phase", phaseLit "idle"),
    ("found", f "prevFound"),
    ("conflictActive", f "prevConflictActive"),
    ("recentCount", f "prevRecentCount"),
    ("conflictTriggered", .boolLit false),
    ("prevFound", .boolLit false),
    ("prevConflictActive", .boolLit false),
    ("prevRecentCount", .natLit 0)
  ]

/-- `recentWorkers` retains an entry iff `now.Sub(at) < HostOnlineWindow`. -/
def pruneEntryEvent : EventDecl where
  name := "pruneEntry"
  args := [boolArg "elapsedLtWindow"]
  guard := a "elapsedLtWindow"
  assigns := []

/-- `capRecentWorkers` orders two eviction candidates: candidate A is evicted
before candidate B iff `atA < atB` or (`atA == atB` and `idA < idB`). -/
def evictOrderEvent : EventDecl where
  name := "evictOrder"
  args := [
    { name := "timeCmp", ty := .scalar (.enum "timeOrder") },
    boolArg "idLt"
  ]
  guard := orE (eq (a "timeCmp") (timeLit "lt")) (andE (eq (a "timeCmp") (timeLit "eq")) (a "idLt"))
  assigns := []

/-- `hostView` derives the observable `online` and `conflictVisible` status of
a committed host record using strict `< HostOnlineWindow` checks. -/
def viewStatusEvent : EventDecl where
  name := "viewStatus"
  args := [
    boolArg "lastLtWindow",
    boolArg "conflictPresent",
    boolArg "conflictLtWindow"
  ]
  guard := phaseIs "idle"
  assigns := [
    ("viewOnline", a "lastLtWindow"),
    ("viewConflict", andE (a "conflictPresent") (a "conflictLtWindow"))
  ]

def hostRegistryMachine : Machine where
  name := "hostregistry"
  enums := [
    { name := "phase", ctors := ["idle", "pendingWrite"] },
    { name := "timeOrder", ctors := ["lt", "eq", "gt"] }
  ]
  params := ["maxRecent"]
  fields := [
    { name := "phase", ty := .scalar (.enum "phase"), init := enumV 0 },
    { name := "found", ty := .scalar .bool, init := boolV false },
    { name := "conflictActive", ty := .scalar .bool, init := boolV false },
    { name := "conflictTriggered", ty := .scalar .bool, init := boolV false },
    { name := "recentCount", ty := .scalar (.nat "maxRecent"), init := natV 0 },
    { name := "prevFound", ty := .scalar .bool, init := boolV false },
    { name := "prevConflictActive", ty := .scalar .bool, init := boolV false },
    { name := "prevRecentCount", ty := .scalar (.nat "maxRecent"), init := natV 0 },
    { name := "viewOnline", ty := .scalar .bool, init := boolV false },
    { name := "viewConflict", ty := .scalar .bool, init := boolV false }
  ]
  events := [
    beginHeartbeatEvent,
    commitWriteEvent,
    rollbackWriteEvent,
    pruneEntryEvent,
    evictOrderEvent,
    viewStatusEvent
  ]
  queries := [
    { name := "isPending", ty := .base .bool, body := phaseIs "pendingWrite" },
    { name := "isRegistered", ty := .base .bool, body := f "found" },
    { name := "isConflictTriggered", ty := .base .bool, body := f "conflictTriggered" },
    { name := "isOnline", ty := .base .bool, body := f "viewOnline" },
    { name := "isConflictVisible", ty := .base .bool, body := f "viewConflict" }
  ]

end KanderFormal.Machines.HostRegistry

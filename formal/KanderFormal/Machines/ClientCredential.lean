import KanderFormal.Semantics

/-!
The client local credential store machine (`internal/remote/credential_store.go`,
`internal/remote/remote.go`).

Models one tracked execution's local credential file (`<exec>.json`), its
irreversible release tombstone (`<exec>.released`), monotonic merged facts
(`lost`, `delivered`, `stopAttempted`, `sessionStage`), retained-execution
snapshot, and the task directory's monotonic `latest-generation` head and
`latest` pointer across concurrent saves, worker writes, successor generations,
and idempotent releases (including releasing from `absent` when `<exec>.json`
was never present).
-/
namespace KanderFormal.Machines.ClientCredential

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def zero : Expr := .natLit 0

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def genArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxGen") }
def enumArg (n e : String) : ArgDecl := { name := n, ty := .scalar (.enum e) }

def cfLit (c : String) : Expr := .enumLit "credFile" c
def ssLit (c : String) : Expr := .enumLit "sessStage" c
def cfIs (c : String) : Expr := eq (f "file") (cfLit c)
def ssIs (c : String) : Expr := eq (f "sessionStage") (ssLit c)

/-- `Session.SaveCredential` (`credential_store.go:58-110`):
refuses `gen = 0`, refuses once `.released` exists, refuses stale generations
(`headGen > gen` or `headGen = gen ∧ ¬sameExecAsHead`), and updates `headGen`
and `latestPointsHere` monotonically. -/
def saveNewEvent : EventDecl where
  name := "saveNew"
  args := [genArg "gen", boolArg "sameExecAsHead"]
  guard :=
    andE (ne (a "gen") zero)
      (andE (notE (cfIs "released"))
        (andE (orE (cfIs "absent") (eq (f "execGen") (a "gen")))
          (orE (lt (f "headGen") (a "gen"))
            (andE (eq (f "headGen") (a "gen")) (a "sameExecAsHead")))))
  assigns := [
    ("replaceRetained", ff),
    ("file", cfLit "active"),
    ("execGen", a "gen"),
    ("headGen", a "gen"),
    ("latestPointsHere", tt)
  ]

/-- A successor execution in the same task directory saves a strictly higher
generation, advancing `latest-generation` and moving `latest` away from this
execution (`credential_store.go:93-108`). -/
def saveSuccessorEvent : EventDecl where
  name := "saveSuccessor"
  args := [genArg "gen"]
  guard := andE (ne (a "gen") zero) (lt (f "headGen") (a "gen"))
  assigns := [
    ("replaceRetained", ff),
    ("headGen", a "gen"),
    ("latestPointsHere", ff)
  ]

/-- `WriteCredential` (`credential_store.go:115-187`):
refused if `.released` exists or the file is absent/conflicting; merges
`lost`, `delivered`, `stopAttempted`, and `sessionStage` monotonically. -/
def mergeWriteEvent : EventDecl where
  name := "mergeWrite"
  args := [boolArg "idMatch", boolArg "newLost", boolArg "newDelivered",
    boolArg "newStop", enumArg "sess" "sessStage", boolArg "sessCompatible"]
  guard := andE (cfIs "active") (andE (a "idMatch") (a "sessCompatible"))
  assigns := [
    ("replaceRetained", ff),
    ("lost", orE (f "lost") (a "newLost")),
    ("delivered", orE (f "delivered") (a "newDelivered")),
    ("stopAttempted", orE (f "stopAttempted") (a "newStop")),
    ("sessionStage",
      .ite (eq (a "sess") (ssLit "withRef"))
        (ssLit "withRef")
        (.ite (andE (eq (a "sess") (ssLit "agentOnly")) (ssIs "empty"))
          (ssLit "agentOnly")
          (f "sessionStage")))
  ]

/-- `RemoveCredential` (`credential_store.go:198-246`):
admitted from both `absent` and `active` (and idempotent on `released`) when
locked identity and `opts.Check` pass. Persists `retained-executions` before
writing `.released`, removes `<exec>.json`, clears `latest` only when pointing
to this execution, and never lowers `headGen`. -/
def removeEvent : EventDecl where
  name := "remove"
  args := [boolArg "idMatch", boolArg "checkOk", boolArg "preserveRetained"]
  guard := andE (orE (notE (cfIs "active")) (a "idMatch")) (a "checkOk")
  assigns := [
    ("file", cfLit "released"),
    ("retained", tt),
    ("replaceRetained", notE (a "preserveRetained")),
    ("latestPointsHere", ff)
  ]

def isActiveQuery : QueryDecl where
  name := "isActive"
  ty := .base .bool
  body := cfIs "active"

def isReleasedQuery : QueryDecl where
  name := "isReleased"
  ty := .base .bool
  body := cfIs "released"

def isLatestQuery : QueryDecl where
  name := "isLatest"
  ty := .base .bool
  body := andE (cfIs "active") (f "latestPointsHere")

def hasRetainedQuery : QueryDecl where
  name := "hasRetained"
  ty := .base .bool
  body := f "retained"

/-- Permission to overwrite an existing snapshot on this removal. Missing
snapshots are always created. The caller also needs a live credential. -/
def shouldReplaceRetainedQuery : QueryDecl where
  name := "shouldReplaceRetained"
  ty := .base .bool
  body := f "replaceRetained"

def clientCredentialMachine : Machine where
  name := "clientcredential"
  enums := [
    { name := "credFile", ctors := ["absent", "active", "released"] },
    { name := "sessStage", ctors := ["empty", "agentOnly", "withRef"] }
  ]
  params := ["maxGen"]
  fields := [
    { name := "file", ty := .scalar (.enum "credFile"), init := enumV 0 },
    { name := "execGen", ty := .scalar (.nat "maxGen"), init := natV 0 },
    { name := "headGen", ty := .scalar (.nat "maxGen"), init := natV 0 },
    { name := "latestPointsHere", ty := .scalar .bool, init := boolV false },
    { name := "lost", ty := .scalar .bool, init := boolV false },
    { name := "delivered", ty := .scalar .bool, init := boolV false },
    { name := "stopAttempted", ty := .scalar .bool, init := boolV false },
    { name := "sessionStage", ty := .scalar (.enum "sessStage"), init := enumV 0 },
    { name := "retained", ty := .scalar .bool, init := boolV false },
    { name := "replaceRetained", ty := .scalar .bool, init := boolV false }
  ]
  events := [saveNewEvent, saveSuccessorEvent, mergeWriteEvent, removeEvent]
  queries := [isActiveQuery, isReleasedQuery, isLatestQuery, hasRetainedQuery, shouldReplaceRetainedQuery]

end KanderFormal.Machines.ClientCredential

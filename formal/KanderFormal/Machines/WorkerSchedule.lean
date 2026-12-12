import KanderFormal.Semantics

/-! Per-round decisions of worker reclaim, outage probing and integration
lease fencing. Time inputs are whole seconds for reclaim and 30-second units for backoff. The
Go adapter supplies the monotonic clock comparisons and duration bound. -/
namespace KanderFormal.Machines.WorkerSchedule

open KanderFormal

def flag (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def duration (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "limit") }
def a (n : String) : Expr := .arg n

def gate (name : String) (args : List ArgDecl) (guard : Expr) : EventDecl :=
  { name, args, guard, assigns := [] }

def admitCard := gate "admitCard"
  [flag "cancelled", duration "elapsed", duration "timeout", duration "budget"]
  (.and (.not (a "cancelled")) (.cmp .le (.add (a "elapsed") (a "timeout")) (a "budget")))

def startLoop := gate "startLoop" [flag "enabled", flag "running"]
  (.and (a "enabled") (.not (a "running")))

def reclaim := gate "reclaim" [flag "terminal", flag "cancelled"]
  (.and (a "terminal") (.not (a "cancelled")))

def quietWait := gate "quietWait" [flag "executor", flag "unconfirmed"]
  (.and (a "executor") (.not (a "unconfirmed")))

def endLease := gate "endLease" [flag "integration", flag "stopped"]
  (.and (a "integration") (a "stopped"))

def enterOutage := gate "enterOutage" [flag "observed", flag "allTransport"]
  (.and (a "observed") (a "allTransport"))

def allowRenewal := gate "allowRenewal" [flag "failedHere", flag "due", flag "selected"]
  (.or (.not (a "failedHere")) (.and (a "due") (.not (a "selected"))))

def moveProbe := gate "moveProbe" [flag "entering", flag "probeFailed"]
  (.or (a "entering") (a "probeFailed"))

def clearMarks := gate "clearMarks" [flag "renewing", flag "marked"]
  (.and (.not (a "renewing")) (.not (a "marked")))

/-- Before TTL zero selects the normal interval. After TTL double the last delay,
starting at the first delay, and saturate at the configured cap. -/
def backoff : EventDecl where
  name := "backoff"
  args := [flag "pastTTL", duration "first", duration "cap"]
  guard := .boolLit true
  assigns :=
    let raw := Expr.ite (.cmp .eq (.field "delay") (.natLit 0)) (a "first")
      (.add (.field "delay") (.field "delay"))
    [("delay", .ite (a "pastTTL") (.ite (.cmp .le raw (a "cap")) raw (a "cap")) (.natLit 0))]

def workerScheduleMachine : Machine where
  name := "workerschedule"
  enums := []
  params := ["limit"]
  fields := [{ name := "delay", ty := .scalar (.nat "limit"), init := natV 0 }]
  events := [admitCard, startLoop, reclaim, quietWait, endLease, enterOutage,
    allowRenewal, moveProbe, clearMarks, backoff]
  queries := []

end KanderFormal.Machines.WorkerSchedule

import KanderFormal.Semantics

/-! One worker handover. The first edge consumes the stable observations
made by the order fence, executable probe and final lost-mark pass.
After release, only retirement or a successful lock retake can proceed. -/
namespace KanderFormal.Machines.WorkerHandover

open KanderFormal

def phases : List String :=
  ["serving", "renewalsOff", "hostOff", "policyOff", "observersOff", "reclaimOff", "environmentOff", "drained", "released", "reacquired", "logOn", "renewalsOn", "policyOn", "environmentOn", "reclaimOn", "hostOn", "retired"]

def edge (name before after : String) (checks : List String := []) : EventDecl where
  name := name
  args := checks.map fun n => { name := n, ty := .scalar .bool }
  guard := checks.foldr (fun n g => .and (.arg n) g)
    (.cmp .eq (.field "phase") (.enumLit "handoverPhase" before))
  assigns := [("phase", .enumLit "handoverPhase" after)]

def workerHandoverMachine : Machine where
  name := "workerhandover"
  enums := [{ name := "handoverPhase", ctors := phases }]
  params := []
  fields := [{ name := "phase", ty := .scalar (.enum "handoverPhase"), init := enumV 0 }]
  events := [
    edge "drainRenewals" "serving" "renewalsOff" ["idle", "probePassed", "marksClear"],
    edge "stopHost" "renewalsOff" "hostOff",
    edge "stopPolicy" "hostOff" "policyOff",
    edge "stopObservers" "policyOff" "observersOff",
    edge "stopReclaim" "observersOff" "reclaimOff",
    edge "stopEnvironment" "reclaimOff" "environmentOff",
    edge "stopLog" "environmentOff" "drained",
    edge "releaseLock" "drained" "released",
    edge "retakeLock" "released" "reacquired" ["acquired"],
    edge "startLog" "reacquired" "logOn",
    edge "startRenewals" "logOn" "renewalsOn",
    edge "startPolicy" "renewalsOn" "policyOn",
    edge "startEnvironment" "policyOn" "environmentOn",
    edge "startReclaim" "environmentOn" "reclaimOn",
    edge "startHost" "reclaimOn" "hostOn",
    edge "resumeObservers" "hostOn" "serving",
    edge "retire" "released" "retired"]
  queries := []

end KanderFormal.Machines.WorkerHandover

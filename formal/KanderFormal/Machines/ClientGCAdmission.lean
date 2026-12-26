import KanderFormal.Semantics

/-!
Each judgement starts at fresh. Stable and runtime are distinct lock
observations. Scanned is only issued after both recorded and unrecorded
worktrees have been inspected. Worktree checks are sequenced so that a tip
witness by itself never grants permission to remove a checkout.
-/
namespace KanderFormal.Machines.ClientGCAdmission

open KanderFormal

def arg (name : String) : Expr := .arg name
def neg (name : String) : Expr := .not (.arg name)
def atPhase (name : String) : Expr := .cmp .eq (.field "phase") (.enumLit "gcPhase" name)
def transition (name src dst : String) (args : List String) (test : Expr) : EventDecl where
  name := name
  args := args.map fun n => ⟨n, .scalar .bool⟩
  guard := .and (atPhase src) test
  assigns := [("phase", .enumLit "gcPhase" dst)]

def check (name : String) (args : List String) (test : Expr) : EventDecl where
  name := name
  args := args.map fun n => ⟨n, .scalar .bool⟩
  guard := test
  assigns := []

def stoppedSafely := check "stoppedSafely"
  ["lost", "task", "zeroPid", "window", "session", "stoppedTarget", "unfinished"]
  (.and (arg "lost") (.and (arg "task") (.and (arg "zeroPid") (.and (arg "window")
    (.and (arg "session") (.and (arg "stoppedTarget") (neg "unfinished")))))))

def stoppedExecution := check "stoppedExecution"
  ["safe", "project", "server", "client", "generation", "task", "execution"]
  (.and (arg "safe") (.and (arg "project") (.and (arg "server") (.and (arg "client")
    (.and (arg "generation") (.and (arg "task") (arg "execution")))))))

def validReceipt := check "validReceipt" ["decoded", "matches", "schema", "hasTask"]
  (.and (arg "decoded") (.or (neg "matches") (.and (arg "schema") (arg "hasTask"))))

/-- The starter commits the failed phase only after the service accepted
rollback or release and credential removal succeeded. Pending cleanup
and a different frozen claim cannot witness this execution's settlement. -/
def rollbackClear := check "rollbackClear"
  ["settled", "taskLaunch", "sameTask", "claimKey", "sameExecution", "sameClient", "pending", "held"]
  (.and (arg "settled") (.and (arg "taskLaunch") (.and (arg "sameTask") (.and (arg "claimKey")
    (.and (arg "sameExecution") (.and (arg "sameClient") (.and (neg "pending") (neg "held"))))))))

def undelivered := check "undelivered"
  ["rollback", "unique", "pendingCommand", "unaddressed", "window", "process"]
  (.and (arg "rollback") (.and (arg "unique") (.and (arg "pendingCommand") (.and (arg "unaddressed") (.and (neg "window") (neg "process"))))))

def retainedIdentity := check "retainedIdentity"
  ["server", "project", "client", "task", "execution", "generation"]
  (.and (arg "server") (.and (arg "project") (.and (arg "client") (.and (arg "task") (.and (arg "execution") (arg "generation"))))))

def skipProbe := check "skipProbe"
  ["undelivered", "identity", "session", "window", "workspace"]
  (.and (arg "undelivered") (.and (arg "identity") (.and (arg "session") (.and (neg "window") (arg "workspace")))))

def launchClear := check "launchClear" ["matches", "complete", "rolledBack"]
  (.or (neg "matches") (.or (arg "complete") (arg "rolledBack")))

def beginWorktree := transition "beginWorktree" "fresh" "checking"
  ["terminal", "standing", "sameClient", "sameGeneration"]
  (.and (arg "terminal") (.not (.and (arg "standing") (.and (arg "sameClient") (arg "sameGeneration")))))

def localClear := transition "localClear" "checking" "idle"
  ["hasCredential", "stopped", "unfinished", "allStopped"]
  (.and (.or (neg "hasCredential") (arg "stopped")) (.and (neg "unfinished") (arg "allStopped")))

def judgeTip := transition "judgeTip" "idle" "removable"
  ["clean", "base", "integrated", "delivered", "evidence"]
  (.and (arg "clean") (.or (arg "base") (.or (arg "integrated") (.and (arg "delivered") (arg "evidence")))))

def waitUnconfirmed := check "waitUnconfirmed" ["observed", "unknown"]
  (.or (neg "observed") (arg "unknown"))

def releasedClaim := transition "releasedClaim" "fresh" "released"
  ["released", "own"] (.and (arg "released") (arg "own"))

def forgetCredential := transition "forgetCredential" "released" "forget"
  ["found", "generation", "task"] (.and (arg "found") (.and (arg "generation") (arg "task")))

def stableLock := transition "stableLock" "fresh" "stable" ["held"] (arg "held")
def runtimeLock := transition "runtimeLock" "stable" "locked" ["held"] (arg "held")

/-- Only abandoned runs bypass publication. A missing run with a pending
finalization may still need its local originals. -/
def retireRuntime := transition "retireRuntime" "locked" "retired"
  ["found", "pending", "abandoned", "finalized", "published"]
  (.or (.and (neg "found") (neg "pending"))
    (.and (arg "found") (.or (arg "abandoned") (.and (arg "finalized") (arg "published")))))

def localScan := transition "localScan" "fresh" "scanned" ["known"] (arg "known")
def confirmedTerminated := transition "confirmedTerminated" "scanned" "confirmed"
  ["unsure", "archived", "trash"] (.and (neg "unsure") (.or (arg "archived") (arg "trash")))

def phases := ["fresh", "checking", "idle", "removable", "released", "forget",
  "stable", "locked", "retired", "scanned", "confirmed"]

def clientGCAdmissionMachine : Machine where
  name := "clientgcadmission"
  enums := [⟨"gcPhase", phases⟩]
  params := []
  fields := [⟨"phase", .scalar (.enum "gcPhase"), enumV 0⟩]
  events := [stoppedSafely, stoppedExecution, validReceipt, rollbackClear, launchClear,
    undelivered, retainedIdentity, skipProbe, beginWorktree,
    localClear, judgeTip, waitUnconfirmed, releasedClaim, forgetCredential, stableLock,
    runtimeLock, retireRuntime, localScan, confirmedTerminated]
  queries := []

end KanderFormal.Machines.ClientGCAdmission

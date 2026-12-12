import KanderFormal.Semantics

/-! One machine instance per task-launch execution. A new execution ID starts
a fresh machine, never a reset of an earlier command marker. The adapter holds
the journal lock across each write and flushes the send marker before IO. -/
namespace KanderFormal.Machines.ClientLaunchReceipt

open KanderFormal

def lit (name : String) := Expr.enumLit "phase" name
def atPhase (name : String) := Expr.cmp .eq (.field "phase") (lit name)
def cmd (name : String) := Expr.cmp .eq (.field "command") (.enumLit "command" name)
def alloc (name : String) := Expr.cmp .eq (.field "allocation") (.enumLit "allocation" name)
def startable := Expr.and (.or (atPhase "prepared") (atPhase "sessionReady")) (cmd "unset")
def live := Expr.or (atPhase "launching") (atPhase "promptAttempted")
def beforeSend := Expr.or (atPhase "claimPending") (atPhase "launching")

def transition (name : String) (guard : Expr) (writes : List (String × Expr)) : EventDecl :=
  ⟨name, [], guard, writes⟩

def prepare := transition "prepare" (.and (atPhase "absent") (cmd "unset")) [("phase", lit "prepared")]
def beginAllocate := transition "beginAllocate" (.and (atPhase "prepared") (cmd "unset"))
  [("phase", lit "allocatingSession")]
def readyAllocate := transition "readyAllocate" (atPhase "allocatingSession") [("phase", lit "sessionReady")]
def claimPending := transition "claimPending" startable
  [("phase", lit "claimPending"), ("command", .enumLit "command" "pending")]
def beginDeferred := transition "beginDeferred"
  (.and (atPhase "claimPending") (.and (cmd "pending") (alloc "none")))
  [("allocation", .enumLit "allocation" "allocating")]
def readyDeferred := transition "readyDeferred"
  (.and (atPhase "claimPending") (.and (cmd "pending") (alloc "allocating")))
  [("allocation", .enumLit "allocation" "ready")]
def enterLaunching := transition "enterLaunching"
  (.and (atPhase "claimPending") (.and (cmd "pending") (.not (alloc "allocating"))))
  [("phase", lit "launching")]
def markCommandSent := transition "markCommandSent" (.and (atPhase "launching") (cmd "pending"))
  [("command", .enumLit "command" "sent")]
def recordWindow := transition "recordWindow" (.or (atPhase "claimPending") live) [("windowRecorded", .boolLit true)]
def enterPromptAttempted := transition "enterPromptAttempted" (.and (atPhase "launching") (cmd "sent"))
  [("phase", lit "promptAttempted")]
def complete := transition "complete" (.and live (cmd "sent")) [("phase", lit "complete")]
/-- A live starter may report a proven cleanup even after a command was
sent. A restarted starter has no such evidence and uses autoFail only. -/
def fail := transition "fail" beforeSend [("phase", lit "failed")]
def autoFail := transition "autoFail"
  (.and beforeSend (.and (cmd "pending") (.not (.field "windowRecorded"))))
  [("phase", lit "failed")]
def unresolve := transition "unresolve"
  (.or beforeSend (.or (atPhase "promptAttempted") (.or (atPhase "unknown") (atPhase "unresolved"))))
  [("phase", lit "unresolved")]

def preCommandQuery : QueryDecl := ⟨"preCommand", .base .bool, beforeSend⟩
def startableQuery : QueryDecl := ⟨"startable", .base .bool, startable⟩
def receipt : Machine where
  name := "clientlaunchreceipt"
  enums := [
    ⟨"phase", ["absent", "prepared", "allocatingSession", "sessionReady", "claimPending",
      "launching", "promptAttempted", "complete", "failed", "unresolved", "unknown"]⟩,
    ⟨"command", ["unset", "pending", "sent"]⟩,
    ⟨"allocation", ["none", "allocating", "ready"]⟩]
  params := []
  fields := [
    ⟨"phase", .scalar (.enum "phase"), enumV 0⟩, ⟨"command", .scalar (.enum "command"), enumV 0⟩,
    ⟨"allocation", .scalar (.enum "allocation"), enumV 0⟩, ⟨"windowRecorded", .scalar .bool, boolV false⟩]
  events := [prepare, beginAllocate, readyAllocate, claimPending, beginDeferred, readyDeferred,
    enterLaunching, markCommandSent, recordWindow, enterPromptAttempted, complete, fail, autoFail, unresolve]
  queries := [preCommandQuery, startableQuery,
    ⟨"replay", .base .bool, atPhase "complete"⟩, ⟨"settled", .base .bool, atPhase "failed"⟩,
    ⟨"reuseSession", .base .bool, atPhase "sessionReady"⟩,
    ⟨"reuseDeferred", .base .bool, .and (atPhase "claimPending") (alloc "ready")⟩]

/-- Observations are ephemeral, including the exclusive lock held during a
reread. Keeping them separate prevents a saved receipt from attesting its
own lock. Recovery and the public proof share exactly the same predicate. -/
def result (name : String) := Expr.enumLit "result" name
def decision (name : String) (facts : List String) (value : Expr) : EventDecl :=
  ⟨name, facts.map fun n => ⟨n, .scalar .bool⟩, .boolLit true, [("result", value)]⟩
def stop (name : String) := decision name ["lockHeld", "preCommand", "windowRecorded", "pending", "sent"]
  (.ite (.not (.arg "lockHeld")) (result "running")
    (.ite (.arg "windowRecorded") (result "window")
      (.ite (.arg "sent") (result "sent")
        (.ite (.not (.arg "pending")) (result "unrecorded")
          (.ite (.arg "preCommand") (result "stopped") (result "ambiguous"))))))
def selectReceipt := decision "selectReceipt" ["ambiguous", "found", "otherTask"]
  (.ite (.arg "ambiguous") (result "ambiguous")
    (.ite (.arg "found") (result "inspect")
      (.ite (.arg "otherTask") (result "otherTask") (result "missing"))))
def judgePlan := decision "judgePlan" ["superseded", "known", "evidence", "attempted"]
  (.ite (.arg "superseded") (result "superseded")
    (.ite (.or (.not (.arg "known")) (.or (.arg "evidence") (.arg "attempted")))
      (result "keep") (result "cleanup")))
def settleLive := decision "settleLive" ["cleanup", "knownDelivery", "closed"]
  (.ite (.and (.arg "cleanup") (.and (.arg "knownDelivery") (.arg "closed")))
    (result "cleanup") (result "keep"))

def settleIntent := decision "settleIntent" ["lockHeld", "identity", "settled"]
  (.ite (.and (.arg "lockHeld") (.and (.arg "identity") (.arg "settled")))
    (result "cleanup") (result "keep"))

def sendIntent := decision "sendIntent" ["lockHeld", "flushed"]
  (.ite (.and (.arg "lockHeld") (.arg "flushed")) (result "cleanup") (result "keep"))

def refreshRelease := decision "refreshRelease" ["refused", "holder", "stopped", "pending"]
  (.ite (.and (.arg "refused") (.arg "holder"))
    (.ite (.and (.arg "stopped") (.arg "pending")) (result "cleanup") (result "keep"))
    (result "ambiguous"))

def control : Machine where
  name := "clientlaunchcontrol"
  enums := [⟨"result", ["ambiguous", "running", "window", "sent", "unrecorded",
    "stopped", "superseded", "keep", "cleanup", "inspect", "otherTask", "missing"]⟩]
  params := []
  fields := [⟨"result", .scalar (.enum "result"), enumV 0⟩]
  events := [stop "evalStopProof", stop "recoverOnRestart", judgePlan, settleLive, selectReceipt, settleIntent,
    sendIntent, refreshRelease]
  queries := []

end KanderFormal.Machines.ClientLaunchReceipt

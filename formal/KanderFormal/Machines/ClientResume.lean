import KanderFormal.Semantics

/-! A native command is the outer journal. Its child is looked up by the
frozen task and decision. Only a pre-handoff child can be reconsidered.
The remaining events are side-effect-free admission checks, including the
separate rules for active and expired leases. -/
namespace KanderFormal.Machines.ClientResume
open KanderFormal

def phases : List String := ["prepared", "pending", "complete"]

def check (name : String) (args : List String) (guard : Expr) : EventDecl where
  name := name
  args := args.map fun n => { name := n, ty := .scalar .bool }
  guard := guard
  assigns := []

def edge (before after : String) (ev : EventDecl) : EventDecl :=
  { ev with guard := .and (.cmp .eq (.field "phase") (.enumLit "commandPhase" before)) ev.guard
            assigns := [("phase", .enumLit "commandPhase" after)] }

def freezeEvent : EventDecl :=
  edge "prepared" "pending" <| check "freeze" ["sameTask", "sameDecision", "native", "confirmed"]
    (.and (.arg "sameTask") (.and (.arg "sameDecision") (.and (.arg "native") (.arg "confirmed"))))

def replayEvent : EventDecl :=
  edge "pending" "pending" <| check "replay" ["sameTask", "sameDecision", "handed", "childMatches"]
    (.and (.arg "sameTask") (.and (.arg "sameDecision") (.and (.arg "handed") (.arg "childMatches"))))

def redecideEvent : EventDecl :=
  edge "pending" "prepared" <| check "redecide" ["handed"]
    (.not (.arg "handed"))

def finishEvent : EventDecl :=
  edge "pending" "complete" <| check "finish" ["sameInput", "childMatches", "executionKnown", "roundReady"]
    (.and (.arg "sameInput") (.and (.arg "childMatches") (.and (.arg "executionKnown") (.arg "roundReady"))))

def rotateEvent : EventDecl :=
  edge "complete" "prepared" <| check "rotate" ["sameExecution", "stopped"]
    (.and (.arg "sameExecution") (.arg "stopped"))

def notifyEvent : EventDecl :=
  edge "prepared" "prepared" <| check "notify" ["continuing", "launcher"]
    (.and (.not (.arg "continuing")) (.not (.arg "launcher")))

def beginLaunchEvent : EventDecl :=
  check "beginLaunch" ["absent", "prepared", "ready", "failed", "retry"]
    (.or (.arg "absent") (.or (.arg "prepared") (.or (.arg "ready") (.and (.arg "failed") (.arg "retry")))))

def pendingLaunchEvent : EventDecl :=
  edge "pending" "pending" <| check "pendingLaunch" ["handed", "continuing", "retryChild"]
    (.or (.and (.not (.arg "handed")) (.arg "continuing")) (.and (.arg "handed") (.arg "retryChild")))

def completedLaunchEvent : EventDecl :=
  edge "complete" "complete" <| check "completedLaunch" ["continuing", "sameExecution"]
    (.and (.arg "continuing") (.arg "sameExecution"))

def preparedLaunchEvent : EventDecl :=
  edge "prepared" "prepared" <| check "preparedLaunch" ["continuing"]
    (.arg "continuing")

def implicitEvent : EventDecl :=
  check "implicit" ["agent", "decision"]
    (.and (.not (.arg "agent")) (.not (.arg "decision")))

def decisionEvent : EventDecl :=
  check "decision" ["specified"]
    (.arg "specified")

def resumableStateEvent : EventDecl :=
  check "resumableState" ["working", "review"]
    (.or (.arg "working") (.arg "review"))

def sameHolderEvent : EventDecl :=
  check "sameHolder" ["found", "lost", "standing", "sameClient", "sameExecution"]
    (.and (.arg "found") (.and (.not (.arg "lost")) (.and (.arg "standing") (.and (.arg "sameClient") (.arg "sameExecution")))))

def selfClaimEvent : EventDecl :=
  check "selfClaim" ["terminal", "claimKind", "blankRecord", "ungrouped"]
    (.and (.not (.arg "terminal")) (.and (.arg "claimKind") (.and (.arg "blankRecord") (.arg "ungrouped"))))

def legacyEvent : EventDecl :=
  check "legacy" ["takeover", "pending", "blankRecord", "blankCard", "ungrouped"]
    (.and (.arg "takeover") (.and (.arg "pending") (.and (.arg "blankRecord") (.and (.arg "blankCard") (.arg "ungrouped")))))

def declareEvent : EventDecl :=
  check "declare" ["eligible", "noProcess", "noLocation"]
    (.and (.arg "eligible") (.and (.arg "noProcess") (.arg "noLocation")))

def noLaunchEvent : EventDecl :=
  check "noLaunch" ["readable", "missing", "otherTask"]
    (.and (.arg "readable") (.or (.arg "missing") (.arg "otherTask")))

def releaseEvent : EventDecl :=
  check "release" ["found", "lost", "stopped"]
    (.and (.arg "found") (.and (.not (.arg "lost")) (.arg "stopped")))

def continueNativeEvent : EventDecl :=
  check "continueNative" ["ownedStopped", "readable", "unfinished", "claimed"]
    (.and (.arg "ownedStopped") (.and (.arg "readable") (.and (.not (.arg "unfinished")) (.not (.arg "claimed")))))

def plainResumeEvent : EventDecl :=
  check "plainResume" ["terminal", "claimed", "unfinished"]
    (.or (.arg "terminal") (.and (.not (.arg "claimed")) (.not (.arg "unfinished"))))

def restartLocalEvent : EventDecl :=
  check "restartLocal" ["native", "localHolder"]
    (.or (.not (.arg "native")) (.arg "localHolder"))

def activeHolderEvent : EventDecl :=
  check "activeHolder" ["localHolder", "lost"]
    (.and (.arg "localHolder") (.not (.arg "lost")))

def stopProofEvent : EventDecl :=
  check "stopProof" ["stopped", "native", "receiptOnly"]
    (.and (.arg "stopped") (.or (.not (.arg "native")) (.not (.arg "receiptOnly"))))

def identityEvent : EventDecl :=
  check "identity" ["sameSession", "sameWindow"]
    (.and (.arg "sameSession") (.arg "sameWindow"))

def retryClaimEvent : EventDecl :=
  check "retryClaim" ["found", "failed", "identified"]
    (.and (.arg "found") (.and (.not (.arg "failed")) (.arg "identified")))

def replayRoundEvent : EventDecl :=
  check "replayRound" ["sameExecution", "sameGeneration"]
    (.and (.arg "sameExecution") (.arg "sameGeneration"))

def requestCurrentEvent : EventDecl :=
  check "requestCurrent" ["sameGeneration", "superseded", "rejected"]
    (.and (.arg "sameGeneration") (.and (.not (.arg "superseded")) (.not (.arg "rejected"))))

def proposalEvent : EventDecl :=
  check "proposal" ["sameMessage", "sameKind", "sameBase"]
    (.and (.arg "sameMessage") (.and (.arg "sameKind") (.arg "sameBase")))

def roundAllowedEvent : EventDecl :=
  check "roundAllowed" ["named", "sameDispatch", "replaying", "existsRequest"]
    (.or (.not (.arg "named")) (.or (.arg "sameDispatch") (.or (.arg "replaying") (.not (.arg "existsRequest")))))

def dispatchAllowedEvent : EventDecl :=
  check "dispatchAllowed" ["sameDispatch", "completed"]
    (.or (.arg "sameDispatch") (.arg "completed"))

def reviewRoundEvent : EventDecl :=
  check "reviewRound" ["review", "grouped", "newRound", "bound"]
    (.and (.arg "review") (.and (.arg "grouped") (.and (.not (.arg "newRound")) (.not (.arg "bound")))))

def nativeChildEvent : EventDecl :=
  check "nativeChild" ["matchingTask", "matchingDecision", "native", "takeover"]
    (.and (.arg "matchingTask") (.and (.arg "matchingDecision") (.and (.arg "native") (.arg "takeover"))))

def validReceiptEvent : EventDecl :=
  check "validReceipt" ["matchingTask", "matchingExecution"]
    (.and (.arg "matchingTask") (.arg "matchingExecution"))

def epochEvent : EventDecl :=
  check "epoch" ["parsed", "sameEpoch"]
    (.and (.arg "parsed") (.arg "sameEpoch"))

def baseEvent : EventDecl :=
  check "base" ["specified", "sameHead"]
    (.or (.not (.arg "specified")) (.arg "sameHead"))

def clientResumeMachine : Machine where
  name := "clientresume"
  enums := [{ name := "commandPhase", ctors := phases }]
  params := []
  fields := [{ name := "phase", ty := .scalar (.enum "commandPhase"), init := enumV 0 }]
  events := [
    freezeEvent,
    replayEvent,
    redecideEvent,
    finishEvent,
    rotateEvent,
    notifyEvent,
    beginLaunchEvent,
    pendingLaunchEvent,
    completedLaunchEvent,
    preparedLaunchEvent,
    implicitEvent,
    decisionEvent,
    resumableStateEvent,
    sameHolderEvent,
    selfClaimEvent,
    legacyEvent,
    declareEvent,
    noLaunchEvent,
    releaseEvent,
    continueNativeEvent,
    plainResumeEvent,
    restartLocalEvent,
    activeHolderEvent,
    stopProofEvent,
    identityEvent,
    retryClaimEvent,
    replayRoundEvent,
    requestCurrentEvent,
    proposalEvent,
    roundAllowedEvent,
    dispatchAllowedEvent,
    reviewRoundEvent,
    nativeChildEvent,
    validReceiptEvent,
    epochEvent,
    baseEvent]
  queries := []

end KanderFormal.Machines.ClientResume

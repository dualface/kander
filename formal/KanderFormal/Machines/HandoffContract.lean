import KanderFormal.Semantics

namespace KanderFormal.Machines.HandoffContract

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

def phaseIs (fieldName ctor : String) : Expr := eq (f fieldName) (.enumLit "phase" ctor)
def authIs (ctor : String) : Expr := eq (f "authStatus") (.enumLit "authStatus" ctor)
def intentIs (ctor : String) : Expr := eq (f "intentState") (.enumLit "intentState" ctor)

def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩
def genArg (n : String) : ArgDecl := ⟨n, .scalar (.nat "maxGen")⟩

def claimHeadEvent : EventDecl where
  name := "claimHead"
  args := [boolArg "graphValid", boolArg "prereqsReady", boolArg "bindingReady"]
  guard := andE (phaseIs "predPhase" "todo")
    (andE (notE (f "predHeld"))
      (andE (notE (f "succHeld"))
        (andE (notE (f "chainBroken"))
          (andE (a "graphValid") (andE (a "prereqsReady") (a "bindingReady"))))))
  assigns := [
    ("predPhase", .enumLit "phase" "working"),
    ("frozen", tt),
    ("predGen", inc (f "predGen")),
    ("predHeld", tt)
  ]

def mutateFrozenEdgeEvent : EventDecl where
  name := "mutateFrozenEdge"
  args := []
  guard := notE (f "frozen")
  assigns := []

def commitHandoffEvent : EventDecl where
  name := "commitHandoff"
  args := [genArg "g", boolArg "wtMatch", boolArg "targetMatch", boolArg "baseMatch"]
  guard := andE (phaseIs "predPhase" "working")
    (andE (f "predHeld")
      (andE (f "frozen")
        (andE (notE (f "handoffRecorded"))
          (andE (notE (f "chainBroken"))
            (andE (phaseIs "succPhase" "todo")
              (andE (eq (a "g") (f "predGen"))
                (andE (a "wtMatch") (andE (a "targetMatch") (a "baseMatch")))))))))
  assigns := [
    ("predPhase", .enumLit "phase" "handedOff"),
    ("predHeld", ff),
    ("handoffRecorded", tt),
    ("handoffGen", f "predGen"),
    ("intentState", .ite (andE (authIs "active") (f "authContractMatch"))
      (.enumLit "intentState" "pending") (f "intentState"))
  ]

def replayHandoffEvent : EventDecl where
  name := "replayHandoff"
  args := [genArg "g", boolArg "samePayload"]
  guard := andE (f "handoffRecorded") (andE (a "samePayload") (eq (a "g") (f "handoffGen")))
  assigns := []

def confirmStopWriteEvent : EventDecl where
  name := "confirmStopWrite"
  args := [boolArg "originHost", boolArg "payloadMatch"]
  guard := andE (f "handoffRecorded")
    (andE (phaseIs "predPhase" "handedOff")
      (andE (notE (f "chainBroken")) (andE (a "originHost") (a "payloadMatch"))))
  assigns := [
    ("stopWriteConfirmed", tt),
    ("stopWriteFresh", tt)
  ]

def expireStopWriteEvent : EventDecl where
  name := "expireStopWrite"
  args := []
  guard := f "stopWriteFresh"
  assigns := [("stopWriteFresh", ff)]

def grantAuthEvent : EventDecl where
  name := "grantAuth"
  args := [boolArg "isDraft", boolArg "contractMatch", boolArg "targetMatch", boolArg "policyMatch"]
  guard := andE (notE (a "isDraft"))
    (andE (notE (f "chainBroken"))
      (andE (a "contractMatch") (andE (a "targetMatch") (a "policyMatch"))))
  assigns := [
    ("authStatus", .enumLit "authStatus" "active"),
    ("authContractMatch", tt),
    ("intentState", .ite (andE (f "handoffRecorded") (andE (phaseIs "predPhase" "handedOff")
        (orE (intentIs "none") (orE (intentIs "cancelled") (intentIs "blocked")))))
      (.enumLit "intentState" "pending") (f "intentState"))
  ]

def revokeAuthEvent : EventDecl where
  name := "revokeAuth"
  args := []
  guard := authIs "active"
  assigns := [
    ("authStatus", .enumLit "authStatus" "revoked"),
    ("intentState", .ite (orE (intentIs "pending") (intentIs "ordered"))
      (.enumLit "intentState" "cancelled") (f "intentState"))
  ]

def contractDriftEvent : EventDecl where
  name := "contractDrift"
  args := []
  guard := f "authContractMatch"
  assigns := [("authContractMatch", ff)]

def controlledUpdateEvent : EventDecl where
  name := "controlledUpdate"
  args := []
  guard := tt
  assigns := []

def successorGate (autoAdvance : Expr) (requirePendingOnly : Bool) : Expr :=
  andE (phaseIs "succPhase" "todo")
    (andE (phaseIs "predPhase" "handedOff")
      (andE (notE (f "predHeld"))
        (andE (notE (f "succHeld"))
          (andE (f "handoffRecorded")
            (andE (f "stopWriteConfirmed")
              (andE (f "stopWriteFresh")
                (andE (notE (f "chainBroken"))
                  (andE (a "sameHost")
                    (orE (notE autoAdvance)
                      (andE (authIs "active")
                        (andE (f "authContractMatch")
                          (if requirePendingOnly then intentIs "pending"
                           else orE (intentIs "pending") (intentIs "ordered")))))))))))))

def orderSuccessorEvent : EventDecl where
  name := "orderSuccessor"
  args := [boolArg "sameHost", boolArg "autoAdvance"]
  guard := successorGate (a "autoAdvance") true
  assigns := [
    ("intentState", .ite (a "autoAdvance") (.enumLit "intentState" "ordered") (f "intentState"))
  ]

def claimSuccessorEvent : EventDecl where
  name := "claimSuccessor"
  args := [boolArg "sameHost", boolArg "autoAdvance"]
  guard := successorGate (a "autoAdvance") false
  assigns := [
    ("succPhase", .enumLit "phase" "working"),
    ("succGen", inc (f "succGen")),
    ("succHeld", tt),
    ("intentState", .ite (orE (intentIs "pending") (intentIs "ordered"))
      (.enumLit "intentState" "claimed") (f "intentState"))
  ]

def releaseOrderEvent : EventDecl where
  name := "releaseOrder"
  args := []
  guard := andE (intentIs "ordered") (notE (f "succHeld"))
  assigns := [
    ("intentState", .ite (andE (notE (f "chainBroken")) (andE (authIs "active") (f "authContractMatch")))
      (.enumLit "intentState" "pending")
      (.ite (orE (f "chainBroken") (authIs "revoked"))
        (.enumLit "intentState" "cancelled")
        (.enumLit "intentState" "blocked")))
  ]

def rollbackSuccessorEvent : EventDecl where
  name := "rollbackSuccessor"
  args := []
  guard := andE (f "succHeld") (phaseIs "succPhase" "working")
  assigns := [
    ("succHeld", ff),
    ("succPhase", .enumLit "phase" "todo"),
    ("intentState", .ite (intentIs "claimed")
      (.ite (andE (notE (f "chainBroken")) (andE (authIs "active") (f "authContractMatch")))
        (.enumLit "intentState" "pending")
        (.ite (orE (f "chainBroken") (authIs "revoked"))
          (.enumLit "intentState" "cancelled")
          (.enumLit "intentState" "blocked")))
      (f "intentState"))
  ]

def predWriteEvent : EventDecl where
  name := "predWrite"
  args := [genArg "g"]
  guard := andE (f "predHeld") (andE (phaseIs "predPhase" "working") (eq (a "g") (f "predGen")))
  assigns := []

def predCompleteEvent : EventDecl where
  name := "predComplete"
  args := []
  guard := ff
  assigns := []

def breakChainEvent : EventDecl where
  name := "breakChain"
  args := []
  guard := andE (notE (f "chainBroken")) (notE (phaseIs "succPhase" "done"))
  assigns := [
    ("chainBroken", tt),
    ("succPhase", .enumLit "phase" "terminated"),
    ("succHeld", ff),
    ("intentState", .ite (orE (intentIs "pending") (intentIs "ordered"))
      (.enumLit "intentState" "cancelled") (f "intentState"))
  ]

def completeTailEvent : EventDecl where
  name := "completeTail"
  args := [boolArg "hasOutgoing", boolArg "integrated", boolArg "closed", boolArg "verified",
    boolArg "allEqual", boolArg "unpublished"]
  guard := andE (phaseIs "succPhase" "working")
    (andE (f "succHeld")
      (andE (notE (f "chainBroken"))
        (andE (notE (a "hasOutgoing"))
          (andE (a "closed") (andE (a "verified")
            (orE (a "integrated") (andE (a "allEqual") (a "unpublished"))))))))
  assigns := [
    ("succPhase", .enumLit "phase" "done"),
    ("succHeld", ff),
    ("chainIntegrated", tt)
  ]

def scheduleCheckQuery : QueryDecl :=
  ⟨"scheduleCheck", .base .bool,
    andE (authIs "active") (andE (f "authContractMatch")
      (andE (phaseIs "succPhase" "todo") (andE (notE (f "succHeld"))
        (andE (notE (f "chainBroken")) (orE (intentIs "none")
          (andE (intentIs "pending") (andE (phaseIs "predPhase" "handedOff")
            (andE (f "handoffRecorded") (notE (f "predHeld"))))))))))⟩

def handoffContractMachine : Machine where
  name := "handoffcontract"
  enums := [
    ⟨"phase", ["draft", "todo", "working", "handedOff", "done", "terminated"]⟩,
    ⟨"authStatus", ["none", "active", "revoked"]⟩,
    ⟨"intentState", ["none", "pending", "ordered", "claimed", "cancelled", "blocked"]⟩
  ]
  params := ["maxGen"]
  fields := [
    ⟨"predPhase", .scalar (.enum "phase"), enumV 1⟩,
    ⟨"succPhase", .scalar (.enum "phase"), enumV 1⟩,
    ⟨"frozen", .scalar .bool, boolV false⟩,
    ⟨"predGen", .scalar (.nat "maxGen"), natV 0⟩,
    ⟨"predHeld", .scalar .bool, boolV false⟩,
    ⟨"handoffRecorded", .scalar .bool, boolV false⟩,
    ⟨"handoffGen", .scalar (.nat "maxGen"), natV 0⟩,
    ⟨"stopWriteConfirmed", .scalar .bool, boolV false⟩,
    ⟨"stopWriteFresh", .scalar .bool, boolV false⟩,
    ⟨"authStatus", .scalar (.enum "authStatus"), enumV 0⟩,
    ⟨"authContractMatch", .scalar .bool, boolV false⟩,
    ⟨"intentState", .scalar (.enum "intentState"), enumV 0⟩,
    ⟨"succGen", .scalar (.nat "maxGen"), natV 0⟩,
    ⟨"succHeld", .scalar .bool, boolV false⟩,
    ⟨"chainBroken", .scalar .bool, boolV false⟩,
    ⟨"chainIntegrated", .scalar .bool, boolV false⟩
  ]
  events := [
    claimHeadEvent,
    mutateFrozenEdgeEvent,
    commitHandoffEvent,
    replayHandoffEvent,
    confirmStopWriteEvent,
    expireStopWriteEvent,
    grantAuthEvent,
    revokeAuthEvent,
    contractDriftEvent,
    controlledUpdateEvent,
    orderSuccessorEvent,
    claimSuccessorEvent,
    releaseOrderEvent,
    rollbackSuccessorEvent,
    predWriteEvent,
    predCompleteEvent,
    breakChainEvent,
    completeTailEvent
  ]
  queries := [
    scheduleCheckQuery,
    ⟨"wtExclusive", .base .bool, notE (andE (f "predHeld") (f "succHeld"))⟩,
    ⟨"readyForSuccessor", .base .bool,
      andE (phaseIs "predPhase" "handedOff")
        (andE (f "handoffRecorded")
          (andE (f "stopWriteConfirmed") (andE (f "stopWriteFresh") (notE (f "chainBroken")))))⟩,
    ⟨"autoAdvanceAuthorized", .base .bool, andE (authIs "active") (f "authContractMatch")⟩,
    ⟨"chainComplete", .base .bool, andE (phaseIs "succPhase" "done") (f "chainIntegrated")⟩
  ]

end KanderFormal.Machines.HandoffContract

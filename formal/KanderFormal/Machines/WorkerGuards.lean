import KanderFormal.Semantics

namespace KanderFormal.Machines.WorkerGuards

open KanderFormal

def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def enumArg (n e : String) : ArgDecl := { name := n, ty := .scalar (.enum e) }

def hosLit (c : String) : Expr := .enumLit "hostOrderState" c
def htaLit (c : String) : Expr := .enumLit "hostTakeAction" c
def hqaLit (c : String) : Expr := .enumLit "hostQueueAction" c
def hraLit (c : String) : Expr := .enumLit "hostRunAction" c
def hsrLit (c : String) : Expr := .enumLit "hostSettleRead" c
def hspLit (c : String) : Expr := .enumLit "hostSettlePost" c
def rstLit (c : String) : Expr := .enumLit "reqStatus" c
def candLit (c : String) : Expr := .enumLit "candidateVerdict" c
def routeLit (c : String) : Expr := .enumLit "routeVerdict" c
def rcLit (c : String) : Expr := .enumLit "ansRefusalCode" c
def rclsLit (c : String) : Expr := .enumLit "refusalClass" c
def akLit (c : String) : Expr := .enumLit "ansKind" c
def saLit (c : String) : Expr := .enumLit "sendAction" c
def rrevLit (c : String) : Expr := .enumLit "rebuildRev" c
def rstsLit (c : String) : Expr := .enumLit "rebuildStatus" c
def rntLit (c : String) : Expr := .enumLit "rebuildNote" c
def ractLit (c : String) : Expr := .enumLit "rebuildAction" c
def rekLit (c : String) : Expr := .enumLit "renewErrKind" c
def rfaLit (c : String) : Expr := .enumLit "renewFirstAction" c
def rvaLit (c : String) : Expr := .enumLit "renewViewAction" c
def sgaLit (c : String) : Expr := .enumLit "stopGateAction" c
def spaLit (c : String) : Expr := .enumLit "stopPreAction" c
def spoLit (c : String) : Expr := .enumLit "stopPostAction" c

def hostTakeOrderEvent : EventDecl where
  name := "hostTakeOrder"
  args := [boolArg "sameTarget", enumArg "state" "hostOrderState"]
  guard := tt
  assigns := [(
    "takeAction",
    .ite (notE (a "sameTarget"))
      (htaLit "skip")
      (.ite (eq (a "state") (hosLit "pending"))
        (htaLit "acceptThenQueue")
        (.ite (eq (a "state") (hosLit "accepted"))
          (htaLit "queueAccepted")
          (htaLit "skip")))
  )]

def hostQueueOrderEvent : EventDecl where
  name := "hostQueueOrder"
  args := [boolArg "stateAccepted", boolArg "known", boolArg "hasOutcome",
    boolArg "outcomeQueued", boolArg "outcomeDue"]
  guard := tt
  assigns := [(
    "queueAction",
    .ite (notE (a "stateAccepted"))
      (hqaLit "skip")
      (.ite (notE (a "known"))
        (hqaLit "queueStart")
        (.ite (andE (a "hasOutcome") (andE (notE (a "outcomeQueued")) (a "outcomeDue")))
          (hqaLit "queueReport")
          (hqaLit "skip")))
  )]

def hostRunPrecheckEvent : EventDecl where
  name := "hostRunPrecheck"
  args := [boolArg "readOk", boolArg "stateAccepted"]
  guard := tt
  assigns := [(
    "runAction",
    .ite (andE (a "readOk") (notE (a "stateAccepted")))
      (hraLit "abort")
      (hraLit "proceed")
  )]

def hostSettleInspectEvent : EventDecl where
  name := "hostSettleInspect"
  args := [boolArg "readOk", boolArg "readNotFound", boolArg "stateAccepted", boolArg "bound"]
  guard := tt
  assigns := [(
    "settleRead",
    .ite (a "readOk")
      (.ite (orE (notE (a "stateAccepted")) (a "bound"))
        (hsrLit "drop")
        (hsrLit "reportFail"))
      (.ite (a "readNotFound")
        (hsrLit "drop")
        (hsrLit "retryBackoff"))
  )]

def hostSettleFailResultEvent : EventDecl where
  name := "hostSettleFailResult"
  args := [boolArg "failOk", boolArg "failNotFound"]
  guard := tt
  assigns := [(
    "settlePost",
    .ite (a "failOk")
      (hspLit "dropLogged")
      (.ite (a "failNotFound")
        (hspLit "dropSilent")
        (hspLit "retryBackoff"))
  )]

def candidateFilterEvent : EventDecl where
  name := "candidateFilter"
  args := [enumArg "status" "reqStatus", boolArg "reservationNoteMatch",
    boolArg "sameGen", boolArg "alreadyDelivered"]
  guard := tt
  assigns := [(
    "candidate",
    .ite (orE (notE (a "sameGen")) (a "alreadyDelivered"))
      (candLit "skip")
      (.ite (eq (a "status") (rstLit "open"))
        (candLit "deliverOpen")
        (.ite (andE (eq (a "status") (rstLit "accepted")) (a "reservationNoteMatch"))
          (candLit "resumeReserved")
          (candLit "skip")))
  )]

def routeEligibleEvent : EventDecl where
  name := "routeEligible"
  args := [boolArg "hasWindow", boolArg "hasSession",
    boolArg "credWindowOk", boolArg "credSessionOk"]
  guard := tt
  assigns := [(
    "route",
    .ite (orE (notE (a "hasWindow")) (notE (a "hasSession")))
      (routeLit "missingRoute")
      (.ite (orE (notE (a "credWindowOk")) (notE (a "credSessionOk")))
        (routeLit "routeMismatch")
        (routeLit "routeOk"))
  )]

def canResolveGateEvent : EventDecl where
  name := "canResolveGate"
  args := [boolArg "blocked", boolArg "targetChanged", boolArg "backoffElapsed",
    boolArg "pathAdvanced"]
  guard :=
    orE (notE (a "blocked"))
      (orE (a "targetChanged")
        (orE (a "backoffElapsed")
          (a "pathAdvanced")))
  assigns := []

def answerRefusalClassifyEvent : EventDecl where
  name := "answerRefusalClassify"
  args := [boolArg "isApiErr", boolArg "status5xx", enumArg "code" "ansRefusalCode"]
  guard := tt
  assigns := [(
    "refusal",
    .ite (orE (notE (a "isApiErr")) (orE (a "status5xx") (eq (a "code") (rcLit "other"))))
      (rclsLit "transient")
      (.ite (eq (a "code") (rcLit "revisionConflict"))
        (rclsLit "revisionConflict")
        (.ite (eq (a "code") (rcLit "idempotencyMismatch"))
          (rclsLit "idempotencyMismatch")
          (rclsLit "deterministic")))
  )]

def answerSendClassifyEvent : EventDecl where
  name := "answerSendClassify"
  args := [boolArg "errNil", enumArg "refusal" "refusalClass",
    boolArg "fallbackAllowed", enumArg "kind" "ansKind", boolArg "rebuilt"]
  guard := tt
  assigns := [(
    "send",
    .ite (a "errNil")
      (saLit "settleOk")
      (.ite (andE (eq (a "refusal") (rclsLit "revisionConflict"))
          (andE (a "fallbackAllowed")
            (andE (eq (a "kind") (akLit "result")) (notE (a "rebuilt")))))
        (saLit "fallback")
        (.ite (eq (a "refusal") (rclsLit "idempotencyMismatch"))
          (saLit "dropIdempotency")
          (.ite (ne (a "refusal") (rclsLit "transient"))
            (saLit "dropRefused")
            (saLit "keepTransient"))))
  )]

def fallbackEligibleEvent : EventDecl where
  name := "fallbackEligible"
  args := [boolArg "found", boolArg "sameGen", boolArg "statusAccepted",
    boolArg "noteIsTypedOrReserved"]
  guard :=
    andE (a "found")
      (andE (a "sameGen")
        (andE (a "statusAccepted") (a "noteIsTypedOrReserved")))
  assigns := []

def rebuildClassifyEvent : EventDecl where
  name := "rebuildClassify"
  args := [boolArg "sameGen", boolArg "withinRetention",
    enumArg "rev" "rebuildRev", enumArg "status" "rebuildStatus",
    enumArg "note" "rebuildNote"]
  guard := tt
  assigns := [(
    "rebuild",
    .ite (orE (notE (a "sameGen")) (orE (notE (a "withinRetention")) (eq (a "rev") (rrevLit "lt2"))))
      (ractLit "none")
      (.ite (andE (eq (a "status") (rstsLit "accepted")) (eq (a "note") (rntLit "typed")))
        (ractLit "typedOnly")
        (.ite (andE (eq (a "status") (rstsLit "accepted")) (eq (a "note") (rntLit "ackOrUnconfirmed")))
          (.ite (eq (a "rev") (rrevLit "ge3"))
            (ractLit "typedAndResult")
            (ractLit "resultOnly"))
              (ractLit "none")))
  )]

def renewInitialEvent : EventDecl where
  name := "renewInitial"
  args := [enumArg "errKind" "renewErrKind", boolArg "isIntegration"]
  guard := tt
  assigns := [(
    "renewFirst",
    .ite (eq (a "errKind") (rekLit "none"))
      (rfaLit "confirmed")
      (.ite (eq (a "errKind") (rekLit "takenOver"))
        (rfaLit "markLost")
        (.ite (orE (eq (a "errKind") (rekLit "leaseRefusal"))
            (andE (a "isIntegration") (eq (a "errKind") (rekLit "revisionConflict"))))
          (rfaLit "inspectView")
          (rfaLit "retry")))
  )]

def renewViewCheckEvent : EventDecl where
  name := "renewViewCheck"
  args := [boolArg "lookupErrNonNotFound", boolArg "hasClaim", boolArg "sameGen",
    boolArg "claimReleased", boolArg "claimStands", boolArg "isRevConflict"]
  guard := tt
  assigns := [(
    "renewView",
    .ite (a "lookupErrNonNotFound")
      (rvaLit "retry")
      (.ite (andE (a "hasClaim") (andE (a "sameGen") (a "claimReleased")))
        (rvaLit "removeReleased")
        (.ite (andE (a "hasClaim") (andE (a "sameGen") (andE (a "claimStands") (notE (a "isRevConflict")))))
          (rvaLit "retryStillStanding")
          (rvaLit "markLost")))
  )]

def stopLostGateEvent : EventDecl where
  name := "stopLostGate"
  args := [boolArg "hasPid", boolArg "hasWindowAndSession", boolArg "alreadyAttempted",
    boolArg "hasStopAgent", boolArg "hasStopAgentReady"]
  guard := tt
  assigns := [(
    "stopGate",
    .ite (orE (andE (notE (a "hasPid")) (notE (a "hasWindowAndSession"))) (a "alreadyAttempted"))
      (sgaLit "skip")
      (.ite (andE (notE (a "hasPid")) (andE (a "hasStopAgent") (a "hasStopAgentReady")))
        (sgaLit "checkReadyFirst")
        (sgaLit "proceedStop"))
  )]

def stopReadyPreEvent : EventDecl where
  name := "stopReadyPre"
  args := [boolArg "hasNotRun", boolArg "sameInstance", boolArg "pathAdvanced"]
  guard := tt
  assigns := [(
    "stopPre",
    .ite (andE (a "hasNotRun") (andE (a "sameInstance") (notE (a "pathAdvanced"))))
      (spaLit "deferNoLookup")
      (.ite (a "hasNotRun")
        (spaLit "lookupRetry")
        (spaLit "lookupFirst"))
  )]

def stopReadyPostEvent : EventDecl where
  name := "stopReadyPost"
  args := [boolArg "isRetry", boolArg "readyErrNotFound"]
  guard := tt
  assigns := [(
    "stopPost",
    .ite (notE (a "readyErrNotFound"))
      (spoLit "proceedStop")
      (.ite (a "isRetry")
        (spoLit "sealUnresolved")
        (spoLit "recordNotRun"))
  )]

def workerGuardsMachine : Machine where
  name := "workerguards"
  enums := [
    { name := "hostOrderState", ctors := ["pending", "accepted", "other"] },
    { name := "hostTakeAction", ctors := ["skip", "acceptThenQueue", "queueAccepted"] },
    { name := "hostQueueAction", ctors := ["skip", "queueStart", "queueReport"] },
    { name := "hostRunAction", ctors := ["proceed", "abort"] },
    { name := "hostSettleRead", ctors := ["drop", "reportFail", "retryBackoff"] },
    { name := "hostSettlePost", ctors := ["dropLogged", "dropSilent", "retryBackoff"] },
    { name := "reqStatus", ctors := ["open", "accepted", "other"] },
    { name := "candidateVerdict", ctors := ["skip", "deliverOpen", "resumeReserved"] },
    { name := "routeVerdict", ctors := ["routeOk", "missingRoute", "routeMismatch"] },
    { name := "ansRefusalCode", ctors := ["revisionConflict", "leaseInvalid", "takenOver",
        "claimRequired", "heldByOther", "notFound", "idempotencyMismatch",
        "invalidRequest", "evidenceIncomplete", "other"] },
    { name := "refusalClass", ctors := ["transient", "revisionConflict", "idempotencyMismatch", "deterministic"] },
    { name := "ansKind", ctors := ["typed", "result", "rejection"] },
    { name := "sendAction", ctors := ["settleOk", "fallback", "dropIdempotency", "dropRefused", "keepTransient"] },
    { name := "rebuildRev", ctors := ["lt2", "eq2", "ge3"] },
    { name := "rebuildStatus", ctors := ["accepted", "rejected", "other"] },
    { name := "rebuildNote", ctors := ["typed", "ackOrUnconfirmed", "other"] },
    { name := "rebuildAction", ctors := ["none", "typedOnly", "resultOnly", "typedAndResult"] },
    { name := "renewErrKind", ctors := ["none", "takenOver", "leaseRefusal", "revisionConflict", "other"] },
    { name := "renewFirstAction", ctors := ["confirmed", "markLost", "inspectView", "retry"] },
    { name := "renewViewAction", ctors := ["retry", "removeReleased", "retryStillStanding", "markLost"] },
    { name := "stopGateAction", ctors := ["skip", "checkReadyFirst", "proceedStop"] },
    { name := "stopPreAction", ctors := ["deferNoLookup", "lookupFirst", "lookupRetry"] },
    { name := "stopPostAction", ctors := ["proceedStop", "recordNotRun", "sealUnresolved"] }
  ]
  params := []
  fields := [
    { name := "takeAction", ty := .scalar (.enum "hostTakeAction"), init := enumV 0 },
    { name := "queueAction", ty := .scalar (.enum "hostQueueAction"), init := enumV 0 },
    { name := "runAction", ty := .scalar (.enum "hostRunAction"), init := enumV 0 },
    { name := "settleRead", ty := .scalar (.enum "hostSettleRead"), init := enumV 0 },
    { name := "settlePost", ty := .scalar (.enum "hostSettlePost"), init := enumV 0 },
    { name := "candidate", ty := .scalar (.enum "candidateVerdict"), init := enumV 0 },
    { name := "route", ty := .scalar (.enum "routeVerdict"), init := enumV 0 },
    { name := "refusal", ty := .scalar (.enum "refusalClass"), init := enumV 0 },
    { name := "send", ty := .scalar (.enum "sendAction"), init := enumV 0 },
    { name := "rebuild", ty := .scalar (.enum "rebuildAction"), init := enumV 0 },
    { name := "renewFirst", ty := .scalar (.enum "renewFirstAction"), init := enumV 0 },
    { name := "renewView", ty := .scalar (.enum "renewViewAction"), init := enumV 0 },
    { name := "stopGate", ty := .scalar (.enum "stopGateAction"), init := enumV 0 },
    { name := "stopPre", ty := .scalar (.enum "stopPreAction"), init := enumV 0 },
    { name := "stopPost", ty := .scalar (.enum "stopPostAction"), init := enumV 0 }
  ]
  events := [
    hostTakeOrderEvent,
    hostQueueOrderEvent,
    hostRunPrecheckEvent,
    hostSettleInspectEvent,
    hostSettleFailResultEvent,
    candidateFilterEvent,
    routeEligibleEvent,
    canResolveGateEvent,
    answerRefusalClassifyEvent,
    answerSendClassifyEvent,
    fallbackEligibleEvent,
    rebuildClassifyEvent,
    renewInitialEvent,
    renewViewCheckEvent,
    stopLostGateEvent,
    stopReadyPreEvent,
    stopReadyPostEvent
  ]
  queries := []

end KanderFormal.Machines.WorkerGuards

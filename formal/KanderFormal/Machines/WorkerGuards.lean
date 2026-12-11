import KanderFormal.Semantics

/-!
Stateless exhaustive decision table for the worker shell
(`internal/worker/{host,deliver,delivery_block,answer_replay,renew,lost_agent}.go`).

Evaluates every pure multi-boolean / enum business guard at `depth := 1`
(`events := []`, 100% exhaustive, 600 vectors) while preserving lazy RPC,
terminal-CLI lookup, and view-inspection short-circuiting in the Go shell.
-/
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
def propLit (c : String) : Expr := .enumLit "proposalVerdict" c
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

/-! ## Host start-order agent guards (`internal/worker/host.go`) -/

/-- First stage of `takeOrders`: skips foreign orders and decides whether to
accept a pending order before queueing (`host.go:299-316`). -/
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

/-- Second stage of `takeOrders`: decides whether an accepted order queues a
fresh start, queues a due failure report, or is skipped (`host.go:314-327`). -/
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

/-- Pre-run re-read gate of `hostAgent.run` (`host.go:389-392`): only a
successful read that observed a non-accepted state aborts the start. -/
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

/-- Read inspection inside `hostAgent.settle` (`host.go:491-508`): drops any
non-accepted, already-bound, or `not_found` order; only an accepted unbound
order proceeds to `FailStartOrder`. -/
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

/-- Post-`FailStartOrder` classification inside `hostAgent.settle`
(`host.go:499-515`). -/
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

/-! ## Request delivery and block guards (`deliver.go`, `delivery_block.go`) -/

/-- Candidate filter unifying `readyRequests` and `reservedUntyped`
(`deliver.go:110, 195-198`). Legacy reservations with a different note yield
`skip`. -/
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

/-- Dispatch proposal usability classifier (`deliver.go:158-175`). Short-circuits
`hasDispatch = false` before consulting the replay table and short-circuits
`alreadyRejecting = true` before inspecting expiry or revision. -/
def proposalUsabilityEvent : EventDecl where
  name := "proposalUsability"
  args := [boolArg "hasDispatch", boolArg "alreadyRejecting",
    boolArg "expired", boolArg "revMatches"]
  guard := tt
  assigns := [(
    "proposal",
    .ite (notE (a "hasDispatch"))
      (propLit "usable")
      (.ite (a "alreadyRejecting")
        (propLit "dropAlreadyRejecting")
        (.ite (a "expired")
          (propLit "rejectExpired")
          (.ite (notE (a "revMatches"))
            (propLit "rejectStale")
            (propLit "usable"))))
  )]

/-- Routing check in `readyRequests` (`deliver.go:127-133`). -/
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

/-- Backoff and deadline gate of `canResolve` (`delivery_block.go:91-101`). -/
def canResolveGateEvent : EventDecl where
  name := "canResolveGate"
  args := [boolArg "blocked", boolArg "targetChanged", boolArg "backoffElapsed",
    boolArg "pathAdvanced", boolArg "deadlineReached"]
  guard :=
    orE (notE (a "blocked"))
      (orE (a "targetChanged")
        (orE (a "backoffElapsed")
          (orE (a "pathAdvanced") (a "deadlineReached"))))
  assigns := []

/-! ## Managed answer replay guards (`answer_replay.go`) -/

/-- Classifies an answer error into transient vs deterministic refusal
(`answerRefusal`, `answer_replay.go:107-119`). Any non-`*api.Error`, any HTTP
5xx status, or any code outside the 9 deterministic codes is always transient. -/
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

/-- Classifies the result of one `sendAnswer` call (`answer_replay.go:208-227`). -/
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

/-- Fallback eligibility guard (`fallbackAttempt`, `answer_replay.go:321-330`). -/
def fallbackEligibleEvent : EventDecl where
  name := "fallbackEligible"
  args := [boolArg "found", boolArg "sameGen", boolArg "statusAccepted",
    boolArg "noteIsTypedOrReserved"]
  guard :=
    andE (a "found")
      (andE (a "sameGen")
        (andE (a "statusAccepted") (a "noteIsTypedOrReserved")))
  assigns := []

/-- Startup answer-rebuild classifier (`rebuiltAttempts`,
`answer_replay.go:372-393`). -/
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
          (.ite (andE (eq (a "status") (rstsLit "rejected")) (eq (a "note") (rntLit "stale")))
            (ractLit "staleRejection")
            (.ite (andE (eq (a "status") (rstsLit "rejected")) (eq (a "note") (rntLit "expiredPrefix")))
              (ractLit "expiredRejection")
              (ractLit "none")))))
  )]

/-! ## Renewal refusal split (`renew.go`) -/

/-- Stage 1 of `renewOne` (`renew.go:206-274`): preserves lazy server-view
lookup by returning `inspectView` only on the lease-refusal or integration
revision-conflict branch. -/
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

/-- Stage 2 of `renewOne` (`renew.go:248-268`): classifies the server view
against the credential's generation so a standing same-generation claim is
never falsely killed. -/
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

/-! ## Lost-agent stop guards (`lost_agent.go`) -/

/-- Pre-intent gate of `stopLost` (`lost_agent.go:35-44`). -/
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

/-- Pre-lookup gate of `stopReady` (`lost_agent.go:92-97`): defers without
calling `StopAgentReady` whenever a `not-run:` record belongs to this worker
instance and the PATH generation has not advanced. -/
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

/-- Post-lookup classification of `stopReady` (`lost_agent.go:100-114`): seals
`StopAttempts` as `unresolved:` on a second `exec.ErrNotFound`. -/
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
    { name := "proposalVerdict", ctors := ["usable", "dropAlreadyRejecting", "rejectExpired", "rejectStale"] },
    { name := "routeVerdict", ctors := ["routeOk", "missingRoute", "routeMismatch"] },
    { name := "ansRefusalCode", ctors := ["revisionConflict", "leaseInvalid", "takenOver",
        "claimRequired", "heldByOther", "notFound", "idempotencyMismatch",
        "invalidRequest", "evidenceIncomplete", "other"] },
    { name := "refusalClass", ctors := ["transient", "revisionConflict", "idempotencyMismatch", "deterministic"] },
    { name := "ansKind", ctors := ["typed", "result", "rejection"] },
    { name := "sendAction", ctors := ["settleOk", "fallback", "dropIdempotency", "dropRefused", "keepTransient"] },
    { name := "rebuildRev", ctors := ["lt2", "eq2", "ge3"] },
    { name := "rebuildStatus", ctors := ["accepted", "rejected", "other"] },
    { name := "rebuildNote", ctors := ["typed", "ackOrUnconfirmed", "stale", "expiredPrefix", "other"] },
    { name := "rebuildAction", ctors := ["none", "typedOnly", "resultOnly", "typedAndResult",
        "staleRejection", "expiredRejection"] },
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
    { name := "proposal", ty := .scalar (.enum "proposalVerdict"), init := enumV 0 },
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
    proposalUsabilityEvent,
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

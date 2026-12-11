import KanderFormal.Semantics

/-!
Stateless exhaustive decision table for the integration client shell
(`internal/remote/integrate.go`, `integration_automerge.go`,
`integration_replay.go`, `integration_operation.go`).

Evaluates every multi-boolean / enum pure business guard at `depth := 1`
(360 exhaustive vectors) while preserving lazy Git and RPC I/O short-circuiting
in the Go shell.
-/
namespace KanderFormal.Machines.IntegrationClientGuards

open KanderFormal

def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def eq (x y : Expr) : Expr := .cmp .eq x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def enumArg (n e : String) : ArgDecl := { name := n, ty := .scalar (.enum e) }

def retLit (c : String) : Expr := .enumLit "retireReason" c
def exitLit (c : String) : Expr := .enumLit "exitKind" c
def mergeLit (c : String) : Expr := .enumLit "mergeOutcome" c
def obsLit (c : String) : Expr := .enumLit "observeOutcome" c
def pushPlanLit (c : String) : Expr := .enumLit "pushPlan" c
def pushResLit (c : String) : Expr := .enumLit "pushResult" c
def journalLit (c : String) : Expr := .enumLit "journalRoute" c
def leaseLit (c : String) : Expr := .enumLit "leaseRoute" c

def isCarryReason (r : Expr) : Expr :=
  orE (eq r (retLit "claimEnded"))
    (orE (eq r (retLit "identityChanged"))
      (eq r (retLit "scopeInvalid")))

/-- Pre-Git retirement decision (`integrate.go:287-293`), short-circuiting
before any Git ancestry or auto-merge check. -/
def preGitRetireEvent : EventDecl where
  name := "preGitRetire"
  args := [boolArg "knownClaim", boolArg "credOk", boolArg "scopeOk",
    boolArg "isReserved", boolArg "moved"]
  guard := tt
  assigns := [(
    "retire",
    .ite (andE (a "knownClaim") (notE (a "credOk")))
      (retLit "identityChanged")
      (.ite (notE (a "scopeOk"))
        (retLit "scopeInvalid")
        (.ite (andE (a "isReserved") (a "moved"))
          (retLit "targetMoved")
          (retLit "none")))
  )]

/-- Post-Git retirement check when a pushing attempt observes a moved target
(`integrate.go:294-301`). -/
def pushingMovedRetireEvent : EventDecl where
  name := "pushingMovedRetire"
  args := [boolArg "isPushing", boolArg "moved", boolArg "contained"]
  guard := tt
  assigns := [(
    "retire",
    .ite (andE (a "isPushing") (andE (a "moved") (notE (a "contained"))))
      (retLit "targetMoved")
      (retLit "none")
  )]

/-- Auto-merge ref survival check (`integrate.go:303-311`). -/
def autoMergeRetireEvent : EventDecl where
  name := "autoMergeRetire"
  args := [boolArg "autoMerge", boolArg "kept"]
  guard := tt
  assigns := [(
    "retire",
    .ite (andE (a "autoMerge") (notE (a "kept")))
      (retLit "autoMergeLost")
      (retLit "none")
  )]

/-- Whether the previous attempt's auto-merge request may be carried into the
next attempt (`carriedAutoMerge`, `integration_automerge.go:95-105`). -/
def carryAutoMergeEvent : EventDecl where
  name := "carryAutoMerge"
  args := [boolArg "hasAttempts", boolArg "retired", boolArg "failed",
    enumArg "reason" "retireReason", boolArg "viaAutoMerge"]
  guard :=
    andE (a "hasAttempts")
      (andE (a "viaAutoMerge")
        (orE (andE (a "retired") (isCarryReason (a "reason")))
          (andE (a "failed") (notE (a "retired")))))
  assigns := []

/-- Whether retiring with `reason` retains the attempt's private auto-merge ref
for adoption by the next attempt (`carriesAutoMerge`, `integration_automerge.go:90`). -/
def keepMergeOnRetireEvent : EventDecl where
  name := "keepMergeOnRetire"
  args := [enumArg "reason" "retireReason"]
  guard := isCarryReason (a "reason")
  assigns := []

/-- Input compatibility guard for `adoptAutoMerge` before running
`git rev-parse` (`integration_automerge.go:110-117`). -/
def adoptInputsEvent : EventDecl where
  name := "adoptInputs"
  args := [boolArg "hasCarried", boolArg "sameTarget", boolArg "sameCommit",
    boolArg "sameViaSource"]
  guard :=
    andE (a "hasCarried")
      (andE (a "sameTarget")
        (andE (a "sameCommit") (a "sameViaSource")))
  assigns := []

/-- Ref resolution match guard for `adoptAutoMerge` (`integration_automerge.go:118-121`). -/
def adoptRefMatchEvent : EventDecl where
  name := "adoptRefMatch"
  args := [boolArg "codeZero", boolArg "shaMatches"]
  guard := andE (a "codeZero") (a "shaMatches")
  assigns := []

/-- Classify the outcome of `git merge-tree --write-tree`
(`integration_automerge.go:165-189`). -/
def mergeTreeClassifyEvent : EventDecl where
  name := "mergeTreeClassify"
  args := [boolArg "overflow", enumArg "exit" "exitKind",
    boolArg "validTree", boolArg "hasConflicts"]
  guard := tt
  assigns := [(
    "mergeResult",
    .ite (a "overflow")
      (mergeLit "unverified")
      (.ite (andE (eq (a "exit") (exitLit "zero")) (a "validTree"))
        (mergeLit "clean")
        (.ite (andE (eq (a "exit") (exitLit "one")) (andE (a "validTree") (a "hasConflicts")))
          (mergeLit "conflict")
          (.ite (eq (a "exit") (exitLit "usage"))
            (mergeLit "gitTooOld")
            (mergeLit "unverified"))))
  )]

/-- Classify one iteration of the confirmation re-observation loop
(`integration_operation.go:97-120`). Independent of `execMatch`, `targetSame`,
and `lastTry` whenever `contains = false`, preserving lazy `!contains`
short-circuiting before RPC/target re-observation. -/
def confirmObserveEvent : EventDecl where
  name := "confirmObserve"
  args := [boolArg "contains", boolArg "execMatch", boolArg "targetSame", boolArg "lastTry"]
  guard := tt
  assigns := [(
    "observeResult",
    .ite (notE (a "contains"))
      (obsLit "recoveryRequired")
      (.ite (notE (a "execMatch"))
        (obsLit "recoveryRequired")
        (.ite (a "targetSame")
          (obsLit "confirmed")
          (.ite (a "lastTry")
            (obsLit "recoveryRequired")
            (obsLit "retry"))))
  )]

/-- Range bounds guard for `findReplay` (`integration_replay.go:52-73, 102-127`). -/
def replayRangeOkEvent : EventDecl where
  name := "replayRangeOk"
  args := [boolArg "noMerges", boolArg "revNonempty", boolArg "revWithinMax",
    boolArg "chainWithinMax"]
  guard :=
    andE (a "noMerges")
      (andE (a "revNonempty")
        (andE (a "revWithinMax") (a "chainWithinMax")))
  assigns := []

/-- Verification guard for `verifyReplay` (`integration_replay.go:203-228`). -/
def verifyReplayOkEvent : EventDecl where
  name := "verifyReplayOk"
  args := [boolArg "reviewOk", boolArg "replayListOk", boolArg "revWithinMax",
    boolArg "patchesEqual"]
  guard :=
    andE (a "reviewOk")
      (andE (a "replayListOk")
        (andE (a "revWithinMax") (a "patchesEqual")))
  assigns := []

/-- Pre-push decision after re-observing target containment (`integrate.go:362-369`). -/
def prePushCheckEvent : EventDecl where
  name := "prePushCheck"
  args := [boolArg "contains", boolArg "headAtExpected"]
  guard := tt
  assigns := [(
    "pushAction",
    .ite (a "contains")
      (pushPlanLit "confirmDirectly")
      (.ite (a "headAtExpected")
        (pushPlanLit "proceedPush")
        (pushPlanLit "rotateMoved"))
  )]

/-- Post-push verification decision (`integrate.go:382-394`). -/
def postPushCheckEvent : EventDecl where
  name := "postPushCheck"
  args := [boolArg "verifyOk", boolArg "contains", boolArg "headAtExpected"]
  guard := tt
  assigns := [(
    "postPush",
    .ite (andE (a "verifyOk") (andE (notE (a "contains")) (notE (a "headAtExpected"))))
      (pushResLit "rotateMoved")
      (.ite (andE (a "verifyOk") (a "contains"))
        (pushResLit "confirmedOnRemote")
        (pushResLit "recoveryRequired"))
  )]

/-- Refused `"pushing"` intent target-move classifier (`integrationMoved`,
`integrate.go:412-421`). -/
def intentRefusalMovedEvent : EventDecl where
  name := "intentRefusalMoved"
  args := [boolArg "knownFailure", boolArg "targetMoved"]
  guard := andE (a "knownFailure") (a "targetMoved")
  assigns := []

/-- Operation journal entry routing (`integrate.go:140-148`). -/
def resumeJournalGuardEvent : EventDecl where
  name := "resumeJournalGuard"
  args := [boolArg "fresh", boolArg "decodedOk", boolArg "schemaOne",
    boolArg "sameOptions", boolArg "hasResult"]
  guard := tt
  assigns := [(
    "journal",
    .ite (a "fresh")
      (journalLit "startFresh")
      (.ite (notE (andE (a "decodedOk") (andE (a "schemaOne") (a "sameOptions"))))
        (journalLit "rejectChanged")
        (.ite (a "hasResult")
          (journalLit "returnResult")
          (journalLit "resumePending")))
  )]

/-- Server lease status routing after claiming/replaying an attempt
(`integrate.go:250-272`). Refuses `ClaimReleased` without a non-failed
`"release"` action call as `recoveryRequired`. -/
def serverLeaseRouteEvent : EventDecl where
  name := "serverLeaseRoute"
  args := [boolArg "isIntegrated", boolArg "statusReleased", boolArg "statusLost",
    boolArg "statusStands", boolArg "hasReleaseCall", boolArg "releaseCallFailed"]
  guard := tt
  assigns := [(
    "lease",
    .ite (a "isIntegrated")
      (leaseLit "finishIntegrated")
      (.ite (a "statusReleased")
        (.ite (andE (a "hasReleaseCall") (notE (a "releaseCallFailed")))
          (leaseLit "replayReleaseThenRetire")
          (leaseLit "recoveryRequired"))
        (.ite (a "statusLost")
          (leaseLit "retireClaimEnded")
          (.ite (a "statusStands")
            (leaseLit "continueActive")
            (leaseLit "recoveryRequired"))))
  )]

/-- Retirement trigger when a prior invocation already staged a non-failed
`"release"` action on an active lease: finish releasing and retire with
`claimEnded` instead of proceeding to confirmation. -/
def pendingReleaseRetireEvent : EventDecl where
  name := "pendingReleaseRetire"
  args := [boolArg "releasing"]
  guard := tt
  assigns := [(
    "retire",
    .ite (a "releasing") (retLit "claimEnded") (retLit "none")
  )]

def integrationClientGuardsMachine : Machine where
  name := "integrationclientguards"
  enums := [
    { name := "retireReason", ctors := ["none", "targetMoved", "claimEnded",
        "identityChanged", "scopeInvalid", "autoMergeLost"] },
    { name := "exitKind", ctors := ["zero", "one", "usage", "other"] },
    { name := "mergeOutcome", ctors := ["clean", "conflict", "gitTooOld", "unverified"] },
    { name := "observeOutcome", ctors := ["confirmed", "retry", "recoveryRequired"] },
    { name := "pushPlan", ctors := ["confirmDirectly", "proceedPush", "rotateMoved"] },
    { name := "pushResult", ctors := ["confirmedOnRemote", "rotateMoved", "recoveryRequired"] },
    { name := "journalRoute", ctors := ["startFresh", "returnResult", "resumePending", "rejectChanged"] },
    { name := "leaseRoute", ctors := ["finishIntegrated", "replayReleaseThenRetire",
        "retireClaimEnded", "continueActive", "recoveryRequired"] }
  ]
  params := []
  fields := [
    { name := "retire", ty := .scalar (.enum "retireReason"), init := enumV 0 },
    { name := "mergeResult", ty := .scalar (.enum "mergeOutcome"), init := enumV 0 },
    { name := "observeResult", ty := .scalar (.enum "observeOutcome"), init := enumV 0 },
    { name := "pushAction", ty := .scalar (.enum "pushPlan"), init := enumV 0 },
    { name := "postPush", ty := .scalar (.enum "pushResult"), init := enumV 0 },
    { name := "journal", ty := .scalar (.enum "journalRoute"), init := enumV 0 },
    { name := "lease", ty := .scalar (.enum "leaseRoute"), init := enumV 0 }
  ]
  events := [
    preGitRetireEvent,
    pushingMovedRetireEvent,
    autoMergeRetireEvent,
    carryAutoMergeEvent,
    keepMergeOnRetireEvent,
    adoptInputsEvent,
    adoptRefMatchEvent,
    mergeTreeClassifyEvent,
    confirmObserveEvent,
    replayRangeOkEvent,
    verifyReplayOkEvent,
    prePushCheckEvent,
    postPushCheckEvent,
    intentRefusalMovedEvent,
    resumeJournalGuardEvent,
    serverLeaseRouteEvent,
    pendingReleaseRetireEvent
  ]
  queries := []

end KanderFormal.Machines.IntegrationClientGuards

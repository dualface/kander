import KanderFormal.Semantics

/-!
Stateless exhaustive decision table for client local recovery and refusal
guards (`internal/remote/{credential_store,credential_stop,retained_execution,
local_execution,request_receipt,host_forget,host_forget_probe,host_forget_plan}.go`
and `internal/takeover/{dismiss_remote,dismiss}.go`).

Evaluates every pure multi-boolean / enum guard at `depth := 1` (`events := []`,
100% exhaustive, 920 vectors) while preserving lazy RPC and filesystem I/O
short-circuiting in the Go shells.
-/
namespace KanderFormal.Machines.ClientLocalGuards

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

def hgrLit (c : String) : Expr := .enumLit "headGenRel" c
def smaLit (c : String) : Expr := .enumLit "sessionMergeAction" c
def rfcLit (c : String) : Expr := .enumLit "reqFailCode" c
def ccvLit (c : String) : Expr := .enumLit "claimCheckVerdict" c
def bcvLit (c : String) : Expr := .enumLit "bindingCheckVerdict" c
def ccfLit (c : String) : Expr := .enumLit "coordCredFault" c
def cgvLit (c : String) : Expr := .enumLit "coordGroupVerdict" c
def csvLit (c : String) : Expr := .enumLit "coordStandaloneVerdict" c
def rsvLit (c : String) : Expr := .enumLit "retainedSourceVerdict" c
def dpvLit (c : String) : Expr := .enumLit "dismissPreVerdict" c
def dqvLit (c : String) : Expr := .enumLit "dismissPostVerdict" c
def dtvLit (c : String) : Expr := .enumLit "dismissTargetVerdict" c
def dsvLit (c : String) : Expr := .enumLit "dismissSendVerdict" c
def fgvLit (c : String) : Expr := .enumLit "forgetGateVerdict" c
def pdsLit (c : String) : Expr := .enumLit "probeDnsState" c
def fpvLit (c : String) : Expr := .enumLit "forgetProbeVerdict" c
def flvLit (c : String) : Expr := .enumLit "forgetPolicyVerdict" c
def ftrLit (c : String) : Expr := .enumLit "forgetTree" c
def frvLit (c : String) : Expr := .enumLit "forgetRecordVerdict" c
def fevLit (c : String) : Expr := .enumLit "forgetExecVerdict" c

/-! ## Credential and request-receipt helper guards -/

/-- `SaveCredential` monotonic head guard (`credential_store.go:59, 93`). -/
def credentialHeadCheckEvent : EventDecl where
  name := "credentialHeadCheck"
  args := [boolArg "genZero", boolArg "hasHead", enumArg "headRel" "headGenRel", boolArg "sameExec"]
  guard :=
    andE (notE (a "genZero"))
      (orE (notE (a "hasHead"))
        (orE (eq (a "headRel") (hgrLit "lt"))
          (andE (eq (a "headRel") (hgrLit "eq")) (a "sameExec"))))
  assigns := []

/-- `WriteCredential` session merge guard (`credential_store.go:155-161`). -/
def credentialSessionMergeEvent : EventDecl where
  name := "credentialSessionMerge"
  args := [boolArg "curEmpty", boolArg "oldEmpty", boolArg "equal",
    boolArg "oldAdvancesCur", boolArg "curAdvancesOld"]
  guard := tt
  assigns := [(
    "sessionMerge",
    .ite (orE (a "curEmpty") (a "oldAdvancesCur"))
      (smaLit "useOld")
      (.ite (orE (a "oldEmpty") (orE (a "equal") (a "curAdvancesOld")))
        (smaLit "keepCurrent")
        (smaLit "conflict"))
  )]

/-- `Credential.StopUnfinished` (`credential_stop.go:25-27`). -/
def stopUnfinishedCheckEvent : EventDecl where
  name := "stopUnfinishedCheck"
  args := [boolArg "lost", boolArg "hasPid", boolArg "hasWindowAndSession", boolArg "targetAttempted"]
  guard := andE (a "lost") (andE (orE (a "hasPid") (a "hasWindowAndSession")) (notE (a "targetAttempted")))
  assigns := []

/-- `requestFailureKnown` (`request_receipt.go:185-195`): accepts strictly the
13 known API error codes. -/
def requestFailureCheckEvent : EventDecl where
  name := "requestFailureCheck"
  args := [boolArg "isApiErr", enumArg "code" "reqFailCode"]
  guard := andE (a "isApiErr") (ne (a "code") (rfcLit "other"))
  assigns := []

/-! ## 13-condition LocalExecutionRefused matrix (remote + takeover) -/

/-- Claim identity and client ownership preflight (`retained_execution.go:67-76`):
covers `no_claim`, `invalid_identity` (task ID / claim execution ID), and
`foreign_client`. -/
def retainedClaimCheckEvent : EventDecl where
  name := "retainedClaimCheck"
  args := [boolArg "hasClaim", boolArg "taskIdValid", boolArg "claimExecValid", boolArg "sameClient"]
  guard := tt
  assigns := [(
    "claimCheck",
    .ite (notE (a "hasClaim"))
      (ccvLit "noClaim")
      (.ite (notE (a "taskIdValid"))
        (ccvLit "invalidTaskId")
        (.ite (notE (a "claimExecValid"))
          (ccvLit "invalidClaimExecId")
          (.ite (notE (a "sameClient"))
            (ccvLit "foreignClient")
            (ccvLit "ok"))))
  )]

/-- Process-bound execution vs coordinator check (`retained_execution.go:77-97`,
`local_execution.go:71-75`): covers all 3 `bound_execution` refusal branches
with exact priority (`dismiss && bound != "" && coord != "" && coord != bound`
first). -/
def retainedBindingCheckEvent : EventDecl where
  name := "retainedBindingCheck"
  args := [boolArg "dismiss", boolArg "hasBound", boolArg "boundMatchesClaim",
    boolArg "hasCoord", boolArg "coordMatchesBound"]
  guard := tt
  assigns := [(
    "bindingCheck",
    .ite (andE (a "dismiss") (andE (a "hasBound") (andE (a "hasCoord") (notE (a "coordMatchesBound")))))
      (bcvLit "refuseBoundConflict")
      (.ite (andE (a "hasBound") (notE (a "boundMatchesClaim")))
        (.ite (notE (a "dismiss"))
          (bcvLit "refuseBoundNonDismiss")
          (.ite (orE (notE (a "hasCoord")) (notE (a "coordMatchesBound")))
            (bcvLit "refuseBoundCoordMismatch")
            (bcvLit "checkCoordinator")))
        (bcvLit "lookupOwn"))
  )]

/-- Coordinator group-holder validation (`local_execution.go`): covers all 6
`coordinator_not_holder` sub-reasons (`mismatch`, `damaged`, `unreadable`,
`missing`, `not_group`, `lost`) for cards with a non-empty `TASK_GROUP`. -/
def coordinatorGroupCheckEvent : EventDecl where
  name := "coordinatorGroupCheck"
  args := [enumArg "credFault" "coordCredFault",
    boolArg "found", boolArg "isGroupKind", boolArg "lost"]
  guard := tt
  assigns := [(
    "coordGroup",
    .ite (eq (a "credFault") (ccfLit "identityFault"))
      (cgvLit "mismatch")
      (.ite (eq (a "credFault") (ccfLit "damagedFault"))
        (cgvLit "damaged")
        (.ite (eq (a "credFault") (ccfLit "otherErr"))
          (cgvLit "unreadable")
          (.ite (notE (a "found"))
            (cgvLit "missing")
            (.ite (notE (a "isGroupKind"))
              (cgvLit "notGroup")
              (.ite (a "lost")
                (cgvLit "lost")
                (cgvLit "allow"))))))
  )]

/-- Coordinator standalone-card validation (`local_execution.go`): covers
`coordinator_standalone` and all 6 sub-reasons (`invalidExecId`, `unreadable`,
`missing`, `damaged`, `mismatch`, `notInPlan`) for cards with an empty
`TASK_GROUP`. -/
def coordinatorStandaloneCheckEvent : EventDecl where
  name := "coordinatorStandaloneCheck"
  args := [boolArg "execIdValid", boolArg "readErr", boolArg "found",
    boolArg "decoded", boolArg "identityMatch", boolArg "inPlan"]
  guard := tt
  assigns := [(
    "coordStandalone",
    .ite (notE (a "execIdValid"))
      (csvLit "invalidExecId")
      (.ite (a "readErr")
        (csvLit "unreadable")
        (.ite (notE (a "found"))
          (csvLit "missing")
          (.ite (notE (a "decoded"))
            (csvLit "damaged")
            (.ite (notE (a "identityMatch"))
              (csvLit "mismatch")
              (.ite (notE (a "inPlan"))
                (csvLit "notInPlan")
                (csvLit "allow"))))))
  )]

/-- Retained source selection (`retained_execution.go:101-112`): covers
`retained_mismatch` while short-circuiting on a matching active credential. -/
def retainedSourceCheckEvent : EventDecl where
  name := "retainedSourceCheck"
  args := [boolArg "credFoundMatches", boolArg "retainedFileDecoded", boolArg "retainedFieldsMatch"]
  guard := tt
  assigns := [(
    "retainedSource",
    .ite (a "credFoundMatches")
      (rsvLit "useCredential")
      (.ite (andE (a "retainedFileDecoded") (a "retainedFieldsMatch"))
        (rsvLit "useRetainedFile")
        (rsvLit "refuseRetainedMismatch"))
  )]

/-- Pre-RPC dismiss scene check (`dismiss_remote.go:39-56`): covers
`scene_mismatch` (with `agentOnlySession` exemption) and short-circuits before
the `ExecutionRecord` RPC. -/
def dismissScenePreRPCEvent : EventDecl where
  name := "dismissScenePreRPC"
  args := [boolArg "stateDoneOrArchived", boolArg "windowMatch",
    boolArg "sessionExact", boolArg "agentOnlyValid"]
  guard := tt
  assigns := [(
    "dismissPre",
    .ite (notE (a "stateDoneOrArchived"))
      (dpvLit "wrongState")
      (.ite (andE (a "windowMatch") (a "sessionExact"))
        (dpvLit "okExact")
        (.ite (andE (a "windowMatch") (a "agentOnlyValid"))
          (dpvLit "okAgentOnly")
          (dpvLit "sceneMismatch")))
  )]

/-- Post-RPC dismiss execution-record gate (`dismiss_remote.go:64-72`):
evaluated BEFORE `terminal.ParseWindow`, preserving lazy short-circuiting so
`self_claimed` and `record_mismatch` never load user terminal definitions. -/
def dismissRecordPostRPCEvent : EventDecl where
  name := "dismissRecordPostRPC"
  args := [boolArg "selfClaimed", boolArg "recordMatch"]
  guard := tt
  assigns := [(
    "dismissPost",
    .ite (a "selfClaimed")
      (dqvLit "selfClaimed")
      (.ite (notE (a "recordMatch"))
        (dqvLit "recordMismatch")
        (dqvLit "ok"))
  )]

/-- Post-record dismiss terminal-container and session gate (`dismiss_remote.go:73-82`):
evaluated strictly after `dismissRecordPostRPC` returns `ok` and
`terminal.ParseWindow` resolves the window backend. -/
def dismissTargetPostRPCEvent : EventDecl where
  name := "dismissTargetPostRPC"
  args := [boolArg "containerSupported", boolArg "sessionValid"]
  guard := tt
  assigns := [(
    "dismissTarget",
    .ite (notE (a "containerSupported"))
      (dtvLit "noContainer")
      (.ite (notE (a "sessionValid"))
        (dtvLit "sessionInvalid")
        (dtvLit "ok"))
  )]

/-- Pre-send dismiss check (`dismiss_remote.go:115-117`, `dismiss.go:48-52, 93-97`):
covers `task_changed` and `pane_stale`. -/
def dismissPreSendEvent : EventDecl where
  name := "dismissPreSend"
  args := [boolArg "taskChanged", boolArg "paneStale", boolArg "allowReverse"]
  guard := tt
  assigns := [(
    "dismissSend",
    .ite (a "taskChanged")
      (dsvLit "taskChanged")
      (.ite (andE (a "paneStale") (notE (a "allowReverse")))
        (dsvLit "paneStale")
        (.ite (a "paneStale")
          (dsvLit "reverseLookup")
          (dsvLit "proceed")))
  )]

/-! ## `host forget` probe, planning, and execution guards -/

/-- Run-gate control flow of `runHostForget` (`host_forget.go:55-118`). -/
def forgetRunGateEvent : EventDecl where
  name := "forgetRunGate"
  args := [boolArg "yes", boolArg "dryRun", boolArg "jsonMode",
    boolArg "isTerminal", boolArg "targetIsConfigured", boolArg "planEmpty"]
  guard := tt
  assigns := [(
    "forgetGate",
    .ite (andE (notE (a "yes")) (andE (notE (a "dryRun")) (orE (a "jsonMode") (notE (a "isTerminal")))))
      (fgvLit "refuseInteractive")
      (.ite (a "targetIsConfigured")
        (fgvLit "refuseConfigured")
        (.ite (a "planEmpty")
          (fgvLit "outputEmpty")
          (.ite (a "dryRun")
            (fgvLit "probeThenOutput")
            (.ite (a "yes")
              (fgvLit "probeThenExecute")
              (fgvLit "probeConfirmProbeExecute")))))
  )]

/-- Single dial-error classifier (`forgetDialFailure`, `host_forget_probe.go:65-71`). -/
def forgetDialFailureCheckEvent : EventDecl where
  name := "forgetDialFailureCheck"
  args := [boolArg "isDialRefusal", boolArg "resolved", boolArg "isTimeout"]
  guard := orE (a "isDialRefusal") (andE (a "resolved") (a "isTimeout"))
  assigns := []

/-- Fail-closed server connectivity probe classifier (`probeForgetServer` +
`classifyForgetProbe`, `host_forget_probe.go:34-63, 89-91`). Only an unproxied,
unanswered, unconnected probe with NXDOMAIN or confirmed dial failures returns
`notConnected`. -/
def forgetProbeClassifyEvent : EventDecl where
  name := "forgetProbeClassify"
  args := [boolArg "proxyConfigured", boolArg "answered", boolArg "connected",
    boolArg "errNil", enumArg "dnsState" "probeDnsState",
    boolArg "dialStarted", boolArg "allDialConfirmed"]
  guard := tt
  assigns := [(
    "forgetProbe",
    .ite (a "proxyConfigured")
      (fpvLit "refused")
      (.ite (a "answered")
        (fpvLit "reachable")
        (.ite (a "connected")
          (fpvLit "connected")
          (.ite (a "errNil")
            (fpvLit "refused")
            (.ite (eq (a "dnsState") (pdsLit "notFound"))
              (fpvLit "notConnected")
              (.ite (eq (a "dnsState") (pdsLit "other"))
                (fpvLit "refused")
                (.ite (andE (a "dialStarted") (a "allDialConfirmed"))
                  (fpvLit "notConnected")
                  (fpvLit "refused")))))))
  )]

/-- Policy-cache file classification in `PlanServerForget` (`host_forget_plan.go:177-208`). -/
def forgetPolicyFileEvent : EventDecl where
  name := "forgetPolicyFile"
  args := [boolArg "identified", boolArg "matchesKnownPath",
    boolArg "pathCanonical", boolArg "hasDecodeError"]
  guard := tt
  assigns := [(
    "forgetPolicy",
    .ite (notE (a "identified"))
      (.ite (a "matchesKnownPath") (flvLit "keepDamaged") (flvLit "skip"))
      (.ite (notE (a "pathCanonical"))
        (flvLit "keepDamaged")
        (.ite (a "hasDecodeError")
          (flvLit "keepDecodeError")
          (flvLit "removePolicy")))
  )]

/-- Conservative file classification in `planFile` (`host_forget_plan.go:311-376`).
Preserves `StopUnfinished` credentials, never removes `retained-executions` or
`projects`, and emits the dual action `keepDamagedAndProjectDir` when a
`projects/<ns>/project.json` marker is damaged or has `Schema != 1`. -/
def forgetRecordFileEvent : EventDecl where
  name := "forgetRecordFile"
  args := [enumArg "tree" "forgetTree", boolArg "headerValid", boolArg "knownNamespace",
    boolArg "ownedServer", boolArg "namespaceMatches", boolArg "bodyValid",
    boolArg "stopUnfinished"]
  guard := tt
  assigns := [(
    "forgetRecord",
    .ite (notE (a "headerValid"))
      (.ite (a "knownNamespace") (frvLit "keepDamaged") (frvLit "skip"))
      (.ite (notE (a "ownedServer"))
        (frvLit "skip")
        (.ite (notE (a "namespaceMatches"))
          (frvLit "keepIdentityMismatch")
          (.ite (eq (a "tree") (ftrLit "executions"))
            (.ite (notE (a "bodyValid"))
              (frvLit "keepDamaged")
              (.ite (a "stopUnfinished")
                (frvLit "keepStopUnfinished")
                (frvLit "removeCredential")))
            (.ite (eq (a "tree") (ftrLit "sessions"))
              (.ite (notE (a "bodyValid")) (frvLit "keepDamaged") (frvLit "removeSession"))
              (.ite (eq (a "tree") (ftrLit "cache"))
                (.ite (notE (a "bodyValid")) (frvLit "keepDamaged") (frvLit "removeViewCache"))
                (.ite (eq (a "tree") (ftrLit "retainedExecutions"))
                  (.ite (notE (a "bodyValid")) (frvLit "keepDamaged") (frvLit "countRetained"))
                  (.ite (notE (a "bodyValid"))
                    (frvLit "keepDamagedAndProjectDir")
                    (frvLit "keepProjectDirOnly"))))))))
  )]

/-- Double-locked TOCTOU recheck inside `ServerForgetPlan.Execute`
(`host_forget_plan.go:404-413`). -/
def forgetExecuteCheckEvent : EventDecl where
  name := "forgetExecuteCheck"
  args := [boolArg "ownsServer", boolArg "sameTask", boolArg "sameProject", boolArg "stopUnfinished"]
  guard := tt
  assigns := [(
    "forgetExec",
    .ite (orE (notE (a "ownsServer")) (orE (notE (a "sameTask")) (notE (a "sameProject"))))
      (fevLit "refuseIdentity")
      (.ite (a "stopUnfinished")
        (fevLit "refuseStopUnfinished")
        (fevLit "allowRemove"))
  )]

/-- A missing pane permits direct completion. A live pane requires a durable
exiting intent before the send and can complete only after that send. -/
def dismissWriteEvent : EventDecl where
  name := "dismissWrite"
  args := [boolArg "prepared", boolArg "exiting", boolArg "send", boolArg "gone"]
  guard := andE (ne (a "prepared") (a "exiting"))
    (.ite (a "send") (andE (a "prepared") (notE (a "gone")))
      (orE (a "exiting") (a "gone")))
  assigns := []

def dismissRecheckEvent : EventDecl where
  name := "dismissRecheck"
  args := [boolArg "gone", boolArg "sameContainer"]
  guard := andE (notE (a "gone")) (a "sameContainer")
  assigns := []

def clientLocalGuardsMachine : Machine where
  name := "clientlocalguards"
  enums := [
    { name := "headGenRel", ctors := ["lt", "eq", "gt"] },
    { name := "sessionMergeAction", ctors := ["useOld", "keepCurrent", "conflict"] },
    { name := "reqFailCode", ctors := ["invalidRequest", "notFound", "revisionConflict",
        "heldByOther", "leaseInvalid", "leaseActive", "claimRequired", "evidenceIncomplete",
        "protocolIncompatible", "idempotencyMismatch", "projectMismatch", "projectNotEmpty",
        "boardRejected", "other"] },
    { name := "claimCheckVerdict", ctors := ["ok", "noClaim", "invalidTaskId",
        "invalidClaimExecId", "foreignClient"] },
    { name := "bindingCheckVerdict", ctors := ["lookupOwn", "checkCoordinator",
        "refuseBoundConflict", "refuseBoundNonDismiss", "refuseBoundCoordMismatch"] },
    { name := "coordCredFault", ctors := ["none", "identityFault", "damagedFault", "otherErr"] },
    { name := "coordGroupVerdict", ctors := ["allow", "mismatch", "damaged",
        "unreadable", "missing", "notGroup", "lost"] },
    { name := "coordStandaloneVerdict", ctors := ["allow", "invalidExecId", "unreadable",
        "missing", "damaged", "mismatch", "notInPlan"] },
    { name := "retainedSourceVerdict", ctors := ["useCredential", "useRetainedFile",
        "refuseRetainedMismatch"] },
    { name := "dismissPreVerdict", ctors := ["okExact", "okAgentOnly", "wrongState", "sceneMismatch"] },
    { name := "dismissPostVerdict", ctors := ["ok", "selfClaimed", "recordMismatch"] },
    { name := "dismissTargetVerdict", ctors := ["ok", "noContainer", "sessionInvalid"] },
    { name := "dismissSendVerdict", ctors := ["proceed", "taskChanged", "paneStale", "reverseLookup"] },
    { name := "forgetGateVerdict", ctors := ["refuseInteractive", "refuseConfigured", "outputEmpty",
        "probeThenOutput", "probeThenExecute", "probeConfirmProbeExecute"] },
    { name := "probeDnsState", ctors := ["none", "notFound", "other"] },
    { name := "forgetProbeVerdict", ctors := ["reachable", "connected", "notConnected", "refused"] },
    { name := "forgetPolicyVerdict", ctors := ["skip", "keepDamaged", "keepDecodeError", "removePolicy"] },
    { name := "forgetTree", ctors := ["executions", "sessions", "cache", "retainedExecutions", "projects"] },
    { name := "forgetRecordVerdict", ctors := ["skip", "keepDamaged", "keepIdentityMismatch",
        "keepStopUnfinished", "removeCredential", "removeSession", "removeViewCache",
        "countRetained", "keepDamagedAndProjectDir", "keepProjectDirOnly"] },
    { name := "forgetExecVerdict", ctors := ["allowRemove", "refuseIdentity", "refuseStopUnfinished"] }
  ]
  params := []
  fields := [
    { name := "sessionMerge", ty := .scalar (.enum "sessionMergeAction"), init := enumV 0 },
    { name := "claimCheck", ty := .scalar (.enum "claimCheckVerdict"), init := enumV 0 },
    { name := "bindingCheck", ty := .scalar (.enum "bindingCheckVerdict"), init := enumV 0 },
    { name := "coordGroup", ty := .scalar (.enum "coordGroupVerdict"), init := enumV 0 },
    { name := "coordStandalone", ty := .scalar (.enum "coordStandaloneVerdict"), init := enumV 0 },
    { name := "retainedSource", ty := .scalar (.enum "retainedSourceVerdict"), init := enumV 0 },
    { name := "dismissPre", ty := .scalar (.enum "dismissPreVerdict"), init := enumV 0 },
    { name := "dismissPost", ty := .scalar (.enum "dismissPostVerdict"), init := enumV 0 },
    { name := "dismissTarget", ty := .scalar (.enum "dismissTargetVerdict"), init := enumV 0 },
    { name := "dismissSend", ty := .scalar (.enum "dismissSendVerdict"), init := enumV 0 },
    { name := "forgetGate", ty := .scalar (.enum "forgetGateVerdict"), init := enumV 0 },
    { name := "forgetProbe", ty := .scalar (.enum "forgetProbeVerdict"), init := enumV 0 },
    { name := "forgetPolicy", ty := .scalar (.enum "forgetPolicyVerdict"), init := enumV 0 },
    { name := "forgetRecord", ty := .scalar (.enum "forgetRecordVerdict"), init := enumV 0 },
    { name := "forgetExec", ty := .scalar (.enum "forgetExecVerdict"), init := enumV 0 }
  ]
  events := [
    credentialHeadCheckEvent,
    credentialSessionMergeEvent,
    stopUnfinishedCheckEvent,
    requestFailureCheckEvent,
    retainedClaimCheckEvent,
    retainedBindingCheckEvent,
    coordinatorGroupCheckEvent,
    coordinatorStandaloneCheckEvent,
    retainedSourceCheckEvent,
    dismissScenePreRPCEvent,
    dismissRecordPostRPCEvent,
    dismissTargetPostRPCEvent,
    dismissPreSendEvent,
    forgetRunGateEvent,
    forgetDialFailureCheckEvent,
    forgetProbeClassifyEvent,
    forgetPolicyFileEvent,
    forgetRecordFileEvent,
    forgetExecuteCheckEvent,
    dismissWriteEvent,
    dismissRecheckEvent
  ]
  queries := []

end KanderFormal.Machines.ClientLocalGuards

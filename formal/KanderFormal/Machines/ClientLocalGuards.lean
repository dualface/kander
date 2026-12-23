import KanderFormal.Semantics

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

def credentialHeadCheckEvent : EventDecl where
  name := "credentialHeadCheck"
  args := [boolArg "genZero", boolArg "hasHead", enumArg "headRel" "headGenRel", boolArg "sameExec"]
  guard :=
    andE (notE (a "genZero"))
      (orE (notE (a "hasHead"))
        (orE (eq (a "headRel") (hgrLit "lt"))
          (andE (eq (a "headRel") (hgrLit "eq")) (a "sameExec"))))
  assigns := []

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

def stopUnfinishedCheckEvent : EventDecl where
  name := "stopUnfinishedCheck"
  args := [boolArg "lost", boolArg "hasPid", boolArg "hasWindowAndSession", boolArg "targetAttempted"]
  guard := andE (a "lost") (andE (orE (a "hasPid") (a "hasWindowAndSession")) (notE (a "targetAttempted")))
  assigns := []

def requestFailureCheckEvent : EventDecl where
  name := "requestFailureCheck"
  args := [boolArg "isApiErr", enumArg "code" "reqFailCode"]
  guard := andE (a "isApiErr") (ne (a "code") (rfcLit "other"))
  assigns := []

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

def retainedBindingCheckEvent : EventDecl where
  name := "retainedBindingCheck"
  args := [boolArg "hasBound", boolArg "boundMatchesClaim"]
  guard := tt
  assigns := [("bindingCheck", .ite (andE (a "hasBound") (notE (a "boundMatchesClaim")))
    (bcvLit "refuseBoundConflict") (bcvLit "lookupOwn"))]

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

def forgetDialFailureCheckEvent : EventDecl where
  name := "forgetDialFailureCheck"
  args := [boolArg "isDialRefusal", boolArg "resolved", boolArg "isTimeout"]
  guard := orE (a "isDialRefusal") (andE (a "resolved") (a "isTimeout"))
  assigns := []

def forgetProbeClassifyEvent : EventDecl where
  name := "forgetProbeClassify"
  args := [boolArg "proxyConfigured", boolArg "answered", boolArg "incompleteAnswer", boolArg "kanderAnswer",
    boolArg "connected", boolArg "errNil", enumArg "dnsState" "probeDnsState",
    boolArg "dialStarted", boolArg "allDialConfirmed"]
  guard := tt
  assigns := [(
    "forgetProbe",
    .ite (a "proxyConfigured")
      (fpvLit "refused")
      (.ite (a "answered")
        (.ite (a "incompleteAnswer")
          (fpvLit "refused")
          (.ite (a "kanderAnswer") (fpvLit "reachable") (fpvLit "nonKander")))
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

def forgetProbeAllowEvent : EventDecl where
  name := "forgetProbeAllow"
  args := [enumArg "verdict" "forgetProbeVerdict", boolArg "allowNonKander"]
  guard := orE (eq (a "verdict") (fpvLit "notConnected"))
    (andE (a "allowNonKander") (eq (a "verdict") (fpvLit "nonKander")))
  assigns := []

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
    { name := "bindingCheckVerdict", ctors := ["lookupOwn", "refuseBoundConflict"] },
    { name := "retainedSourceVerdict", ctors := ["useCredential", "useRetainedFile",
        "refuseRetainedMismatch"] },
    { name := "dismissPreVerdict", ctors := ["okExact", "okAgentOnly", "wrongState", "sceneMismatch"] },
    { name := "dismissPostVerdict", ctors := ["ok", "selfClaimed", "recordMismatch"] },
    { name := "dismissTargetVerdict", ctors := ["ok", "noContainer", "sessionInvalid"] },
    { name := "dismissSendVerdict", ctors := ["proceed", "taskChanged", "paneStale", "reverseLookup"] },
    { name := "forgetGateVerdict", ctors := ["refuseInteractive", "refuseConfigured", "outputEmpty",
        "probeThenOutput", "probeThenExecute", "probeConfirmProbeExecute"] },
    { name := "probeDnsState", ctors := ["none", "notFound", "other"] },
    { name := "forgetProbeVerdict", ctors := ["reachable", "connected", "notConnected", "refused", "nonKander"] },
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
    retainedSourceCheckEvent,
    dismissScenePreRPCEvent,
    dismissRecordPostRPCEvent,
    dismissTargetPostRPCEvent,
    dismissPreSendEvent,
    forgetRunGateEvent,
    forgetDialFailureCheckEvent,
    forgetProbeClassifyEvent,
    forgetProbeAllowEvent,
    forgetPolicyFileEvent,
    forgetRecordFileEvent,
    forgetExecuteCheckEvent,
    dismissWriteEvent,
    dismissRecheckEvent
  ]
  queries := []

end KanderFormal.Machines.ClientLocalGuards

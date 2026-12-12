import KanderFormal.Proofs.ClientResume
import KanderFormal.Gen.Vectors
import KanderFormal.Proofs.ClientGCAdmission
import KanderFormal.RegistryTypes
import KanderFormal.Proofs.WorkerGuards
import KanderFormal.Proofs.WorkerSchedule
import KanderFormal.Proofs.WorkerHandover
import KanderFormal.Proofs.WorkerDelivery
import KanderFormal.Proofs.WorkerAnswerReplay
import KanderFormal.Proofs.ClientCredential
import KanderFormal.Proofs.ClientRequestReceipt
import KanderFormal.Proofs.ClientLocalGuards

/-!
Aggregate differential vector alphabets and registry entries for the
worker/start-order/client-recovery machines. The worker machines cover
handover, scheduling, guards, delivery and replay. Client machines cover
credentials, request receipts, local guards, garbage collection admission and native resume.
Lives in its own module so `Registry.lean` takes a single import and concat line.
-/
namespace KanderFormal.Registry

/-- Complete 13-event alphabet for `WorkerDelivery` (`depth := 5`, `maxTyped = 2`).
Reaches `open`, `reserved`, `legacyReserved`, `typed`, `acked`, `rejected`,
`finished`, `promptFailed`, pre-mark crash-and-resume, and post-mark crash
suppression within `reachableWithin 4`. -/
def workerDeliveryEvents : List Event :=
  [ ⟨"seedLegacy", []⟩,
    ⟨"reserve", []⟩,
    ⟨"resume", []⟩,
    ⟨"recheckReject", []⟩,
    ⟨"abortBeforeMark", []⟩,
    ⟨"markDelivered", []⟩,
    ⟨"typePrompt", [boolV true]⟩,
    ⟨"typePrompt", [boolV false]⟩,
    ⟨"recordTyped", []⟩,
    ⟨"recordAck", []⟩,
    ⟨"rejectProposal", []⟩,
    ⟨"holderFinish", []⟩,
    ⟨"workerRestart", []⟩ ]

/-- Complete 10-event alphabet for `WorkerAnswerReplay` (`depth := 6`).
Reaches all three answer kinds (`typed`/`result`/`rejection`), single-round
`fallbackWait` -> `fallbackResolve` (both active-note re-open and holder-done
drop), `closedRej` refusal, and `workerRestart` -> `rebuild` -> zero-mutation
receipt replay within `reachableWithin 5`. -/
def workerAnswerReplayEvents : List Event :=
  [ ⟨"submit", [enumV 0]⟩,
    ⟨"submit", [enumV 1]⟩,
    ⟨"submit", [enumV 2]⟩,
    ⟨"sendOk", []⟩,
    ⟨"sendRevConflict", []⟩,
    ⟨"fallbackResolve", []⟩,
    ⟨"settleDrop", []⟩,
    ⟨"holderDone", []⟩,
    ⟨"workerRestart", []⟩,
    ⟨"rebuild", []⟩ ]

/-- Curated 13-event alphabet for `ClientCredential` (`depth := 5`, `maxGen = 2`).
Covers zero/stale/same-exec `saveNew`, `saveSuccessor` advancing `headGen` and
clearing `latestPointsHere`, `mergeWrite` identity/compatibility refusals and
monotonic fact/session upgrades, and `remove` from both `absent` and `active`
plus `opts.Check` / identity refusals within `reachableWithin 4`. -/
def clientCredentialEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"saveNew", [natV 0, x]⟩,
    ⟨"saveNew", [natV 1, x]⟩,
    ⟨"saveNew", [natV 1, t]⟩,
    ⟨"saveNew", [natV 2, x]⟩,
    ⟨"saveSuccessor", [natV 2]⟩,
    ⟨"mergeWrite", [x, t, x, x, enumV 0, t]⟩,
    ⟨"mergeWrite", [t, x, x, x, enumV 1, x]⟩,
    ⟨"mergeWrite", [t, t, x, x, enumV 1, t]⟩,
    ⟨"mergeWrite", [t, x, t, t, enumV 2, t]⟩,
    ⟨"remove", [x, t, t]⟩,
    ⟨"remove", [t, x, t]⟩,
    ⟨"remove", [t, t, t]⟩,
    ⟨"remove", [t, t, x]⟩ ]

/-- Curated 14-event alphabet for `ClientRequestReceipt` (`depth := 5`, `maxKey = 2`).
Covers zero-key/zero-input refusal, pending key+input freeze under `beginSend(2,2)`
and `beginSend(2,1)`, `beginRecover` refusal outside `pending`,
`inspectHit(true/false)`, `inspectMiss` resend with frozen key+input,
`sendOk(true/false)`, `sendLostAfterCommit` recovery, `sendKnownFail`,
`sendTransient`, and fresh `beginSend` after `complete`/`failed` within
`reachableWithin 4`. -/
def clientRequestReceiptEvents : List Event :=
  [ ⟨"beginSend", [natV 0, natV 1]⟩,
    ⟨"beginSend", [natV 1, natV 0]⟩,
    ⟨"beginSend", [natV 1, natV 1]⟩,
    ⟨"beginSend", [natV 2, natV 2]⟩,
    ⟨"beginSend", [natV 2, natV 1]⟩,
    ⟨"beginRecover", []⟩,
    ⟨"inspectHit", [boolV true]⟩,
    ⟨"inspectHit", [boolV false]⟩,
    ⟨"inspectMiss", []⟩,
    ⟨"sendOk", [boolV true]⟩,
    ⟨"sendOk", [boolV false]⟩,
    ⟨"sendLostAfterCommit", []⟩,
    ⟨"sendKnownFail", []⟩,
    ⟨"sendTransient", []⟩ ]

/-- Depth one covers all Boolean combinations at entry. Replay each later
stage with every argument tuple on a successful prefix too. This avoids
enumerating the fourth power of the 402-event alphabet. -/
def clientGCAdmissionTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  let beginTree : Event := ⟨"beginWorktree", [t, f, t, t]⟩
  let idle : Event := ⟨"localClear", [t, t, f, t]⟩
  let stable : Event := ⟨"stableLock", [t]⟩
  let locked : Event := ⟨"runtimeLock", [t]⟩
  let events := Gen.alphabet Machines.ClientGCAdmission.clientGCAdmissionMachine []
  events.filterMap fun e =>
    match e.name with
    | "localClear" => some [beginTree, e]
    | "judgeTip" => some [beginTree, idle, e]
    | "runtimeLock" => some [stable, e]
    | "retireRuntime" => some [stable, locked, e]
    | "forgetCredential" => some [⟨"releasedClaim", [t, t]⟩, e]
    | "confirmedTerminated" => some [⟨"localScan", [t]⟩, e]
    | _ => none

def workerClientRecoveryEntries : List Entry := [
  { machine := Machines.ClientResume.clientResumeMachine
    source := "KanderFormal/Machines/ClientResume.lean"
    vectors := {
      depth := 3
      paramSets := [[]]
      natDomain := []
      traces := [
        [Proofs.ClientResume.freeze, ⟨"redecide", [boolV false]⟩, Proofs.ClientResume.freeze,
         Proofs.ClientResume.replay, Proofs.ClientResume.finish, ⟨"rotate", [boolV true, boolV true]⟩],
        [Proofs.ClientResume.freeze, ⟨"redecide", [boolV true]⟩, Proofs.ClientResume.replay,
         Proofs.ClientResume.finish, ⟨"rotate", [boolV false, boolV true]⟩]]
    }
    theorems := Proofs.ClientResume.audited },
  { machine := Machines.WorkerHandover.workerHandoverMachine
    source := "KanderFormal/Machines/WorkerHandover.lean"
    vectors := {
      depth := 2
      paramSets := [[]]
      natDomain := []
      traces := let drain := Proofs.WorkerHandover.drain
                let restore := Proofs.WorkerHandover.restore
                [drain ++ restore, drain ++ [⟨"retire", []⟩, ⟨"startLog", []⟩],
         drain ++ [⟨"retakeLock", [boolV false]⟩, ⟨"startLog", []⟩] ++ restore,
         (drain.take 4) ++ [⟨"releaseLock", []⟩] ++ drain.drop 4]
    }
    theorems := Proofs.WorkerHandover.audited },
  { machine := Machines.WorkerSchedule.workerScheduleMachine
    source := "KanderFormal/Machines/WorkerSchedule.lean"
    vectors := {
      depth := 2
      paramSets := [[("limit", 4)]]
      natDomain := [0, 1, 2, 4, 5]
      traces := [List.replicate 4 ⟨"backoff", [boolV true, natV 1, natV 4]⟩]
    }
    theorems := Proofs.WorkerSchedule.audited },
  { machine := Machines.WorkerGuards.workerGuardsMachine
    source := "KanderFormal/Machines/WorkerGuards.lean"
    vectors := {
      depth := 1
      paramSets := [[]]
      natDomain := []
      events := []
    }
    theorems := Proofs.WorkerGuards.audited },
  { machine := Machines.WorkerDelivery.workerDeliveryMachine
    source := "KanderFormal/Machines/WorkerDelivery.lean"
    vectors := {
      depth := 5
      paramSets := [[("maxTyped", 2)]]
      natDomain := []
      events := workerDeliveryEvents
    }
    theorems := Proofs.WorkerDelivery.audited },
  { machine := Machines.WorkerAnswerReplay.workerAnswerReplayMachine
    source := "KanderFormal/Machines/WorkerAnswerReplay.lean"
    vectors := {
      depth := 6
      paramSets := [[]]
      natDomain := []
      events := workerAnswerReplayEvents
    }
    theorems := Proofs.WorkerAnswerReplay.audited },
  { machine := Machines.ClientCredential.clientCredentialMachine
    source := "KanderFormal/Machines/ClientCredential.lean"
    vectors := {
      depth := 5
      paramSets := [[("maxGen", 2)]]
      natDomain := []
      events := clientCredentialEvents
    }
    theorems := Proofs.ClientCredential.audited },
  { machine := Machines.ClientRequestReceipt.clientRequestReceiptMachine
    source := "KanderFormal/Machines/ClientRequestReceipt.lean"
    vectors := {
      depth := 5
      paramSets := [[("maxKey", 2)]]
      natDomain := []
      events := clientRequestReceiptEvents
    }
    theorems := Proofs.ClientRequestReceipt.audited },
  { machine := Machines.ClientLocalGuards.clientLocalGuardsMachine
    source := "KanderFormal/Machines/ClientLocalGuards.lean"
    vectors := {
      depth := 1
      paramSets := [[]]
      natDomain := []
      events := []
    }
    theorems := Proofs.ClientLocalGuards.audited },
  { machine := Machines.ClientGCAdmission.clientGCAdmissionMachine
    source := "KanderFormal/Machines/ClientGCAdmission.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [], events := [],
                 traces := clientGCAdmissionTraces }
    theorems := Proofs.ClientGCAdmission.audited }
]

end KanderFormal.Registry

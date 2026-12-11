import KanderFormal.Proofs.IntegrationClient
import KanderFormal.Proofs.IntegrationAction
import KanderFormal.Proofs.IntegrationClientGuards
import KanderFormal.Proofs.Containment
import KanderFormal.Proofs.ServerIntegrationFlow

/-!
Combined model and inductive safety invariant for client integration under
external target rewrites, object-level auto-merge adoption/cleanup, normalized
patch replay, and arbitrary crash/restart cuts.

Composes the production Lean 4 kernels:
  - `IntegrationClient` (`Machines/IntegrationClient.lean`)
  - `IntegrationAction` (`Machines/IntegrationAction.lean`)
  - `IntegrationClientGuards` (`Machines/IntegrationClientGuards.lean`)
  - `Containment` (`Machines/Containment.lean`)
  - `ServerIntegration` (`Machines/ServerIntegration.lean`)

All external TCB assumptions are stated explicitly in `ExternalTCB`.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

abbrev IC := KanderFormal.Proofs.IntegrationClient.M
abbrev IA := KanderFormal.Proofs.IntegrationAction.M
abbrev IG := KanderFormal.Proofs.IntegrationClientGuards.M
abbrev SI := KanderFormal.Proofs.ServerIntegration.M

/-! ## Explicit External TCB Assumptions and Bounds -/

/-- Explicit external TCB assumptions for integration under external target
rewrites. Each theorem depends only on the hypotheses passed explicitly. -/
structure ExternalTCB (Commit : Type) where
  /-- Faithful Git commit DAG ancestry relation (reflexive and transitive). -/
  Anc : Commit → Commit → Prop
  anc_refl : ∀ c, Anc c c
  anc_trans : ∀ {a b c}, Anc a b → Anc b c → Anc a c
  /-- Faithful `git merge-tree --write-tree` + `commit-tree` oracle: returns a
  clean merge commit descending from both target and source when conflict-free,
  or `none` on content conflict. -/
  mergeCommit : Commit → Commit → Option Commit
  merge_anc_target : ∀ t r m, mergeCommit t r = some m → Anc t m
  merge_anc_source : ∀ t r m, mergeCommit t r = some m → Anc r m
  /-- Faithful normalized patch replay verifier (`findReplay` + `verifyReplay`)
  for linear merge-free review ranges (`1 ≤ len ≤ 256`, target chain `≤ 4096`). -/
  replayVerified : Commit → Commit → Prop
  /-- External environment availability: Git ≥ 2.38 with configured identity,
  service and local journal storage available, standing actor lease. -/
  gitIdentityAndVersion238 : Prop
  serviceAndStorageAvailable : Prop
  actorLeaseStanding : Prop

/-- Counter bounds across client and server kernels. -/
structure Bounds where
  maxAttempts : Nat
  maxPasses : Nat
  maxObs : Nat
  maxGen : Nat
  maxRev : Nat
  maxAuth : Nat
  hPasses : maxPasses ≥ 1
  hObs : maxObs ≥ 1
  hAuth : maxAuth ≥ 1

def icParams (b : Bounds) : Params :=
  fun k => if k == "maxAttempts" then b.maxAttempts else b.maxPasses

def iaParams (b : Bounds) : Params :=
  fun _ => b.maxObs

def siParams (b : Bounds) : Params :=
  fun k => if k == "maxGen" then b.maxGen else if k == "maxRev" then b.maxRev else b.maxAuth

@[simp] theorem icParams_attempts (b : Bounds) : icParams b "maxAttempts" = b.maxAttempts := rfl
@[simp] theorem icParams_passes (b : Bounds) : icParams b "maxPasses" = b.maxPasses := rfl
@[simp] theorem iaParams_obs (b : Bounds) : iaParams b "maxObs" = b.maxObs := rfl
@[simp] theorem siParams_gen (b : Bounds) : siParams b "maxGen" = b.maxGen := rfl
@[simp] theorem siParams_rev (b : Bounds) : siParams b "maxRev" = b.maxRev := rfl
@[simp] theorem siParams_auth (b : Bounds) : siParams b "maxAuth" = b.maxAuth := rfl

/-! ## Containment Modes and Verification Predicates -/

/-- The four verified containment modes an integration attempt may declare. -/
inductive ContainmentMode (Commit : Type) where
  | contained (expectedTarget : Commit)
  | fastForward (expectedTarget : Commit)
  | autoMerge (expectedTarget mergeCommit : Commit)
  | replayed (expectedTarget : Commit)
  deriving DecidableEq, Repr

def ContainmentMode.expectedTarget : ContainmentMode Commit → Commit
  | .contained t | .fastForward t | .autoMerge t _ | .replayed t => t

def ContainmentMode.isContained : ContainmentMode Commit → Bool
  | .contained _ | .replayed _ => true
  | .fastForward _ | .autoMerge _ _ => false

def ContainmentMode.isAutoMerge : ContainmentMode Commit → Bool
  | .autoMerge _ _ => true
  | _ => false

def ContainmentMode.pushCommit (reviewed : Commit) : ContainmentMode Commit → Commit
  | .contained _ | .fastForward _ | .replayed _ => reviewed
  | .autoMerge _ m => m

/-- Preparation-time soundness of a declared containment mode against `tcb`. -/
def ValidPreparedMode (tcb : ExternalTCB Commit) (reviewed : Commit) :
    ContainmentMode Commit → Prop
  | .contained t => tcb.Anc reviewed t
  | .fastForward t => tcb.Anc t reviewed
  | .autoMerge t m => tcb.Anc t m ∧ tcb.Anc reviewed m
  | .replayed t => tcb.replayVerified reviewed t

/-- Confirmation-time soundness of a confirmed integration receipt on observed
target `observed`: the target contains the reviewed commit via one of the four
verified relations, and never fabricates containment. -/
def ValidConfirmedContainment (tcb : ExternalTCB Commit) (reviewed observed : Commit) :
    ContainmentMode Commit → Prop
  | .contained t => tcb.Anc reviewed t ∧ tcb.Anc t observed
  | .fastForward _ => tcb.Anc reviewed observed
  | .autoMerge t m => tcb.Anc t m ∧ tcb.Anc reviewed m ∧ tcb.Anc m observed
  | .replayed t => tcb.replayVerified reviewed t ∧ tcb.Anc t observed

/-- Evaluate `Containment.selectRoute` for a deliver request with explicit
ancestry observations (`direct`, `forward`, `replayed` in `{0=unknown, 1=no, 2=yes}`). -/
def containmentRoute (direct forward replayed : Nat) : Option Val :=
  eval ⟨Machines.Containment.containmentMachine, fun _ => 0,
    [("deliver", boolV true), ("via", boolV false), ("direct", enumV direct),
      ("forward", enumV forward), ("replayed", enumV replayed)], [], []⟩
    Machines.Containment.selectRoute

/-! ## Combined Client + Server + Git World State -/

/-- Joint state spanning the remote Git target ref, external rewrite budget,
local private auto-merge refs (`refs/kander/auto-merge/<exec>`), the three
client kernels (`IntegrationClient`, `IntegrationAction`, `IntegrationClientGuards`),
and the server `ServerIntegration` record. -/
structure World (Commit : Type) where
  reviewed : Commit
  targetHead : Commit
  foreignCommits : List Commit
  rewritesLeft : Nat
  client : Ic
  pushingSlot : Ia
  confirmSlot : Ia
  releaseSlot : Ia
  srv : It
  attemptMode : Option (ContainmentMode Commit)
  srvMode : Option (ContainmentMode Commit)
  attemptGen : Nat
  attemptRev : Nat
  pinnedRef : Option (Commit × Commit)
  carriedRef : Option (Commit × Commit)
  confirmedTarget : Option Commit
  confirmedMode : Option (ContainmentMode Commit)

def initialWorld (reviewed initialTarget : Commit) (rewriteBudget : Nat) : World Commit where
  reviewed := reviewed
  targetHead := initialTarget
  foreignCommits := [initialTarget]
  rewritesLeft := rewriteBudget
  client := ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩
  pushingSlot := ⟨0, 0, 0⟩
  confirmSlot := ⟨0, 0, 0⟩
  releaseSlot := ⟨0, 0, 0⟩
  srv := ⟨0, 0, 0, false, 0, 0, false, 0, false⟩
  attemptMode := none
  srvMode := none
  attemptGen := 0
  attemptRev := 0
  pinnedRef := none
  carriedRef := none
  confirmedTarget := none
  confirmedMode := none

def emptyIg : Ig := ⟨0, 0, 0, 0, 0, 0, 0⟩
def igP : Params := fun _ => 0

/-! ## Joint Transition Relation (Production Kernel Steps + Git CAS) -/

/-- One atomic step of the combined client/server/Git system. Every business
decision executes the corresponding generated Lean kernel (`IntegrationClient`,
`IntegrationAction`, `IntegrationClientGuards`, `Containment`, `ServerIntegration`). -/
inductive JointStep (tcb : ExternalTCB Commit) (b : Bounds) :
    World Commit → World Commit → Prop where
  | externalAdvance {w : World Commit} (t' : Commit)
      (hBudget : w.rewritesLeft > 0)
      (hAnc : tcb.Anc w.targetHead t') :
      JointStep tcb b w
        { w with
          targetHead := t'
          foreignCommits := t' :: w.foreignCommits
          rewritesLeft := w.rewritesLeft - 1 }

  | prepConflictAbort {w : World Commit}
      (hOpen : w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5))
      (hRoute : containmentRoute 1 1 1 = some (enumV 8))
      (hClassify : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }))
      (hNoMerge : tcb.mergeCommit w.targetHead w.reviewed = none) :
      JointStep tcb b w w

  | prepTargetMoved {w : World Commit} {c' : Ic}
      (hStep : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"prepTargetMoved", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w { w with client := c', carriedRef := none }

  | prepareAttempt {w : World Commit} {c' : Ic} (mode : ContainmentMode Commit) (adopt : Bool)
      (hAtHead : mode.expectedTarget = w.targetHead)
      (hValid : ValidPreparedMode tcb w.reviewed mode)
      (hRoute : match mode with
        | .contained _ => containmentRoute 2 0 0 = some (enumV 3) ∧ adopt = false
        | .fastForward _ => containmentRoute 1 2 0 = some (enumV 5) ∧ adopt = false
        | .replayed _ =>
            containmentRoute 1 1 2 = some (enumV 7) ∧ adopt = false ∧
            (step IG igP (IntegrationClientGuards.enc emptyIg)
              ⟨"replayRangeOk", [boolV true, boolV true, boolV true, boolV true]⟩).isSome = true ∧
            (step IG igP (IntegrationClientGuards.enc emptyIg)
              ⟨"verifyReplayOk", [boolV true, boolV true, boolV true, boolV true]⟩).isSome = true
        | .autoMerge t m =>
            containmentRoute 1 1 1 = some (enumV 8) ∧
            if adopt then
              w.carriedRef = some (t, m) ∧
              (step IG igP (IntegrationClientGuards.enc emptyIg)
                ⟨"adoptInputs", [boolV true, boolV true, boolV true, boolV true]⟩).isSome = true ∧
              (step IG igP (IntegrationClientGuards.enc emptyIg)
                ⟨"adoptRefMatch", [boolV true, boolV true]⟩).isSome = true
            else
              tcb.mergeCommit t w.reviewed = some m ∧
              step IG igP (IntegrationClientGuards.enc emptyIg)
                ⟨"mergeTreeClassify", [boolV false, enumV 0, boolV true, boolV false]⟩ =
                some (IntegrationClientGuards.enc { emptyIg with mergeResult := 0 }))
      (hStep : step IC (icParams b) (IntegrationClient.enc w.client)
        ⟨"prepare", [boolV mode.isContained, boolV mode.isAutoMerge, boolV adopt]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with
          client := c'
          attemptMode := some mode
          pushingSlot := ⟨0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0⟩
          pinnedRef := match mode with | .autoMerge t m => some (t, m) | _ => none
          carriedRef := none }

  | claimOk {w : World Commit} {c' : Ic} {srv' : It}
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"claim", [natV w.srv.gen, natV w.srv.rev, boolV true, boolV true, boolV false,
          boolV true, boolV true, natV 1, enumV 3, boolV w.client.contained]⟩ =
        some (ServerIntegration.enc srv'))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claim", [boolV true]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with
          client := c'
          srv := srv'
          srvMode := w.attemptMode
          attemptGen := srv'.gen
          attemptRev := srv'.rev }

  | claimFail {w : World Commit} {c' : Ic}
      (hNotActive : ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claim", [boolV false]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          pushingSlot := ⟨0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0⟩ }

  | claimRefreshOk {w : World Commit} {c' : Ic}
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claimRefresh", [boolV true]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w { w with client := c' }

  | claimRefreshFail {w : World Commit} {c' : Ic}
      (hNotActive : ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claimRefresh", [boolV false]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          pushingSlot := ⟨0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0⟩ }

  | stagePushing {w : World Commit} {ps' : Ia}
      (hActive : w.client.op = 0 ∧ w.client.att = 2 ∧ w.client.contained = false ∧
        w.client.rel = false ∧ w.srv.st = 1 ∧ w.srv.ph = 1 ∧ w.srv.gen = w.attemptGen)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot)
        ⟨"stageCall", [enumV 0, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b w { w with pushingSlot := ps' }

  | sendPushingOk {w : World Commit} {c' : Ic} {ps' : Ia} {srv' : It} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hObsMatch : w.targetHead = mode.expectedTarget)
      (hRel : w.client.rel = false)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"pushing", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          boolV true, natV 1, boolV true, boolV true, natV w.srv.rev, boolV true,
          boolV true, boolV true]⟩ = some (ServerIntegration.enc srv'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot) ⟨"sendSucceeded", []⟩ =
        some (IntegrationAction.enc ps'))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"enterPushing", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with client := c', pushingSlot := ps', srv := srv', attemptRev := srv'.rev }

  | sendPushingUncertain {w : World Commit} {ps' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b w { w with pushingSlot := ps' }

  | sendPushingKnownFail {w : World Commit} {ps' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b w { w with pushingSlot := ps' }

  | casPushSuccess {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
        w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
      (hNotCt : mode.isContained = false)
      (hCas : w.targetHead = mode.expectedTarget)
      (hPre : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"prePushCheck", [boolV false, boolV true]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with pushAction := 1 })) :
      JointStep tcb b w { w with targetHead := mode.pushCommit w.reviewed }

  | casPushRejectedByMove {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3)
      (hMoved : w.targetHead ≠ mode.expectedTarget)
      (hPost : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"postPushCheck", [boolV true, boolV false, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with postPush := 1 })) :
      JointStep tcb b w w

  | observeConfirmMove {w : World Commit} {cs' : Ia} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hGuard : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV true, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 1 }))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot)
        ⟨"observeConfirmMove", [boolV true, boolV true]⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b w { w with confirmSlot := cs' }

  | stageConfirm {w : World Commit} {cs' : Ia} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.rel = false ∧
        ((w.client.att = 2 ∧ w.client.contained = true) ∨ w.client.att = 3) ∧
        w.srv.st = 1 ∧ w.srv.gen = w.attemptGen)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hGuard : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV true, boolV true, boolV true, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 0 }))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot)
        ⟨"stageCall", [enumV 1, boolV true, boolV true, boolV true]⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b w { w with confirmSlot := cs' }

  | sendConfirmOk {w : World Commit} {c' : Ic} {cs' : Ia} {srv' : It} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"confirm", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          boolV true, natV 1, boolV true, boolV true, natV w.srv.rev, boolV true,
          boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc srv'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot) ⟨"sendSucceeded", []⟩ =
        some (IntegrationAction.enc cs'))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"confirmOk", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with
          client := c'
          confirmSlot := cs'
          srv := srv'
          attemptRev := srv'.rev
          confirmedTarget := some w.targetHead
          confirmedMode := some mode }

  | confirmCommittedResponseLost {w : World Commit} {srv' : It} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hPend : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧ w.confirmSlot.status = 1)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"confirm", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          boolV true, natV 1, boolV true, boolV true, natV w.srv.rev, boolV true,
          boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc srv')) :
      JointStep tcb b w
        { w with
          srv := srv'
          attemptRev := srv'.rev
          confirmedTarget := some w.targetHead
          confirmedMode := some mode }

  | sendConfirmUncertain {w : World Commit} {cs' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b w { w with confirmSlot := cs' }

  | sendConfirmKnownFail {w : World Commit} {cs' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b w { w with confirmSlot := cs' }

  | recoverIntegrated {w : World Commit} {c' : Ic}
      (hSrv : w.srv.ph = 3)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"recoverIntegrated", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w { w with client := c' }

  | stageRelease {w : World Commit} {c' : Ic} {rs' : Ia}
      (hSrv : w.srv.st = 1 ∧ w.srv.gen = w.attemptGen)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"startRelease", []⟩ =
        some (IntegrationClient.enc c'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot)
        ⟨"stageCall", [enumV 2, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b w { w with client := c', releaseSlot := rs' }

  | sendReleaseOk {w : World Commit} {rs' : Ia} {srv' : It}
      (hRel : w.client.op = 0 ∧ w.client.rel = true)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"release", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          natV w.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srv'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendSucceeded", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b w { w with srv := srv', releaseSlot := rs', attemptRev := srv'.rev }

  | releaseCommittedResponseLost {w : World Commit} {srv' : It}
      (hRel : w.client.op = 0 ∧ w.client.rel = true ∧ w.releaseSlot.status = 1)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"release", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          natV w.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b w { w with srv := srv', attemptRev := srv'.rev }

  | sendReleaseUncertain {w : World Commit} {rs' : Ia}
      (hRel : w.client.op = 0 ∧ w.client.rel = true)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b w { w with releaseSlot := rs' }

  | sendReleaseKnownFail {w : World Commit} {c' : Ic} {rs' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc rs'))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"releaseFailed", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w { w with client := c', releaseSlot := rs' }

  | serverExpire {w : World Commit} {srv' : It}
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv) ⟨"expire", []⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b w { w with srv := srv' }

  | retireAttempt {w : World Commit} {c' : Ic} (reason : Nat) (hr : reason < 6)
      (hEnded : w.srv.st = 3 ∧ w.srv.ph ≠ 3)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client)
        ⟨"retire", [boolV (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"keepMergeOnRetire", [enumV reason]⟩).isSome,
          boolV (decide (reason = 1))]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          pushingSlot := ⟨0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0⟩ }

  | cleanupDone {w : World Commit} {c' : Ic}
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"cleanupDone", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w
        { w with client := c', pinnedRef := none, carriedRef := none }

  | restartInvocation {w : World Commit} {c' : Ic}
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"newInvocation", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b w { w with client := c' }

  | dropPinnedRefExternally {w : World Commit}
      (hActive : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) :
      JointStep tcb b w { w with pinnedRef := none }

/-- Reflexive-transitive closure of `JointStep`. -/
inductive JointPath (tcb : ExternalTCB Commit) (b : Bounds) :
    World Commit → World Commit → Prop where
  | nil (w) : JointPath tcb b w w
  | cons {w1 w2 w3} : JointStep tcb b w1 w2 → JointPath tcb b w2 w3 → JointPath tcb b w1 w3

theorem JointPath.append {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 w3 : World Commit}
    (p : JointPath tcb b w1 w2) (q : JointPath tcb b w2 w3) : JointPath tcb b w1 w3 := by
  induction p with
  | nil => exact q
  | cons h _ ih => exact .cons h (ih q)

theorem JointPath.single {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 : World Commit}
    (h : JointStep tcb b w1 w2) : JointPath tcb b w1 w2 :=
  .cons h (.nil w2)

theorem jointStep_preserves_reviewed {tcb : ExternalTCB Commit} {b : Bounds}
    {w1 w2 : World Commit} (h : JointStep tcb b w1 w2) : w2.reviewed = w1.reviewed := by
  cases h <;> rfl

theorem jointPath_preserves_reviewed {tcb : ExternalTCB Commit} {b : Bounds}
    {w1 w2 : World Commit} (p : JointPath tcb b w1 w2) : w2.reviewed = w1.reviewed := by
  induction p with
  | nil _ => rfl
  | cons h _ ih => rw [ih, jointStep_preserves_reviewed h]

/-! ## Inductive Joint Safety Invariant -/

/-- Coherence invariant preserved by every `JointStep` from `initialWorld`. -/
structure JointInv (tcb : ExternalTCB Commit) (b : Bounds) (w : World Commit) : Prop where
  icInv : IntegrationClient.Inv (icParams b) (IntegrationClient.enc w.client)
  psInv : IntegrationAction.Inv (iaParams b) (IntegrationAction.enc w.pushingSlot)
  csInv : IntegrationAction.Inv (iaParams b) (IntegrationAction.enc w.confirmSlot)
  rsInv : IntegrationAction.Inv (iaParams b) (IntegrationAction.enc w.releaseSlot)
  siInv : ServerIntegration.Inv (siParams b) (ServerIntegration.enc w.srv)
  foreignPreserved : ∀ c ∈ w.foreignCommits, tcb.Anc c w.targetHead
  attemptSound : ∀ m, w.attemptMode = some m →
    ValidPreparedMode tcb w.reviewed m ∧ tcb.Anc m.expectedTarget w.targetHead
  srvModeSound : ∀ m, w.srvMode = some m →
    ValidPreparedMode tcb w.reviewed m ∧ tcb.Anc m.expectedTarget w.targetHead
  integratedVerified : w.srv.ph = 3 →
    ∃ t m, w.confirmedTarget = some t ∧ w.confirmedMode = some m ∧
      ValidConfirmedContainment tcb w.reviewed t m ∧ tcb.Anc t w.targetHead ∧
      w.client.attempts > 0
  finishedNeedsReceipt : (w.client.op = 1 ∨ w.client.op = 2) → w.srv.ph = 3
  cleanedNoRefs : w.client.op = 2 → w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0
  openNotValid : (w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 1 ∨ w.client.att = 4 ∨ w.client.att = 5)) →
    ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3
  preparedSlotsIdle : (w.client.op = 0 ∧ w.client.att = 1) → w.releaseSlot.status = 0
  activeCoherent : (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) →
    w.srv.ph = 3 ∨
    (w.srv.st = 3 ∧ w.srv.ph ≠ 3) ∨
    (w.srv.st = 1 ∧ w.srv.gen = w.attemptGen ∧ w.srv.rev = w.attemptRev ∧ w.srv.au = 1 ∧
      w.srv.ct = w.client.contained ∧ (w.srv.ph = 1 ∨ w.srv.ph = 2))
  releaseSlotCoherent : (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) →
    (w.client.rel = false → w.releaseSlot.status = 0 ∨ w.releaseSlot.status = 3) ∧
    (w.client.rel = true ∧ w.srv.st = 1 → w.releaseSlot.status = 1)
  pinnedSound : ∀ t m, w.pinnedRef = some (t, m) → tcb.Anc t m ∧ tcb.Anc w.reviewed m
  carriedSound : ∀ t m, w.carriedRef = some (t, m) → tcb.Anc t m ∧ tcb.Anc w.reviewed m

/-- Every single `JointStep` advances `targetHead` monotonically along `tcb.Anc`. -/
theorem step_target_monotone {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (h : JointStep tcb b w1 w2) :
    tcb.Anc w1.targetHead w2.targetHead := by
  cases h with
  | externalAdvance _ _ hAnc => exact hAnc
  | casPushSuccess mode hMode _ hNotCt hCas _ =>
    obtain ⟨hValid, _⟩ := hInv.attemptSound mode hMode.1
    rw [hCas]
    cases mode with
    | contained _ => cases hNotCt
    | replayed _ => cases hNotCt
    | fastForward t => exact hValid
    | autoMerge t m => exact hValid.1
  | _ => exact tcb.anc_refl _

theorem initialWorld_inv (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat) :
    JointInv tcb b (initialWorld reviewed t0 budget) := by
  refine ⟨IntegrationClient.init (icParams b), IntegrationAction.init (iaParams b),
    IntegrationAction.init (iaParams b), IntegrationAction.init (iaParams b),
    ServerIntegration.init (siParams b), ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro c hc; simp [initialWorld] at hc; subst hc; exact tcb.anc_refl _
  · intro m hm; simp [initialWorld] at hm
  · intro m hm; simp [initialWorld] at hm
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro _; exact ⟨by simp [initialWorld, ServerIntegration.Valid], by simp [initialWorld]⟩
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro t m h; simp [initialWorld] at h
  · intro t m h; simp [initialWorld] at h

theorem jointStep_preserves_inv {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (h : JointStep tcb b w1 w2) : JointInv tcb b w2 := by
  have hMono : tcb.Anc w1.targetHead w2.targetHead := step_target_monotone hInv h
  obtain ⟨_, hEncIc, _, _, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have hIcEq := IntegrationClient.enc_inj hEncIc
  subst hIcEq
  have hIcProps := hInv.icInv.2 w1.client rfl
  cases h with
  | externalAdvance t' _ hAnc =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
    · intro c hc; rcases List.mem_cons.mp hc with rfl | hc'
      · exact tcb.anc_refl _
      · exact tcb.anc_trans (hInv.foreignPreserved c hc') hAnc
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.attemptSound m hm; exact ⟨hv, tcb.anc_trans ha hAnc⟩
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.srvModeSound m hm; exact ⟨hv, tcb.anc_trans ha hAnc⟩
    · intro h3; obtain ⟨t, m, ht, hm, hv, ha, hat⟩ := hInv.integratedVerified h3
      exact ⟨t, m, ht, hm, hv, tcb.anc_trans ha hAnc, hat⟩
  | prepConflictAbort => exact hInv
  | prepTargetMoved hStep =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hStep
    rw [step_prepTargetMoved] at hStep
    split at hStep
    · rename_i hg
      have hEq := IntegrationClient.enc_inj (Option.some.inj hStep).symm; subst hEq
      refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hg.1], by simp [hg.1],
        hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
        hInv.pinnedSound, by simp⟩
    · cases hStep
  | prepareAttempt mode adopt hAtHead hValid hRoute hStep =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hStep
    rw [step_prepare] at hStep
    split at hStep
    · rename_i hg
      have hEq := IntegrationClient.enc_inj (Option.some.inj hStep).symm; subst hEq
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, ?_, hInv.srvModeSound, ?_,
        by intro ho; simp [hg.1] at ho, by intro ho; simp [hg.1] at ho,
        ?_, fun _ => rfl, by intro ⟨_, h⟩; simp at h, by intro ⟨_, h⟩; simp at h, ?_, by simp⟩
      · intro m hm; cases hm; rw [hAtHead]; exact ⟨hValid, tcb.anc_refl _⟩
      · intro h3; obtain ⟨t, m, ht, hm, hv, ha, _⟩ := hInv.integratedVerified h3
        exact ⟨t, m, ht, hm, hv, ha, by simp⟩
      · intro _; exact hInv.openNotValid ⟨hg.1, by rcases hg.2.1 with h | h | h <;> simp [h]⟩
      · intro t m hp; cases mode with
        | autoMerge t0 m0 => cases hp; exact hValid
        | contained _ | fastForward _ | replayed _ => cases hp
    · cases hStep
  | claimOk hSrv hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [step_claim (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      rw [ServerIntegration.step_claim] at hSrv
      split at hSrv
      · rename_i hgs
        have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
        have hAtt1 : w1.client.att = 1 := by
          rcases hgc.2 with ⟨_, h1⟩ | ⟨h, _⟩
          · exact h1
          · cases h
        have hRs0 : w1.releaseSlot.status = 0 := hInv.preparedSlotsIdle ⟨hgc.1, hAtt1⟩
        refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
          hInv.attemptSound, hInv.attemptSound, by simp, by simp [hgc.1], by simp [hgc.1],
          by simp, by simp, ?_, ?_, hInv.pinnedSound, hInv.carriedSound⟩
        · intro _; right; right; simp
        · intro _; exact ⟨fun _ => .inl hRs0, by simp⟩
      · cases hSrv
    · cases hCli
  | claimFail hNotActive hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claim (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1], fun _ => hNotActive,
        by simp, by simp, by simp, by simp, ?_⟩
      intro t m hc; simp at hc; exact hInv.pinnedSound t m hc.2
    · cases hCli
  | claimRefreshOk hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claimRefresh (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
        hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
        hInv.pinnedSound, hInv.carriedSound⟩
    · cases hCli
  | claimRefreshFail hNotActive hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claimRefresh (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1], fun _ => hNotActive,
        by simp, by simp, by simp, by simp, ?_⟩
      intro t m hc; simp at hc; exact hInv.pinnedSound t m hc.2
    · cases hCli
  | stagePushing _ hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | sendPushingOk mode hMode hObsMatch hRel hSrv hAct hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [step_enterPushing] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      rw [ServerIntegration.step_pushing] at hSrv
      split at hSrv
      · rename_i hgs
        have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
        have hRsOld := hInv.releaseSlotCoherent ⟨hgc.1, .inl hgc.2.1⟩
        have hSt1 : w1.srv.st = 1 := hgs.2.2.2.2.2.1.2.1
        have hAu1 : w1.srv.au = 1 := hgs.2.2.2.2.2.2.1.2.1.symm
        have hGen : w1.srv.gen = w1.attemptGen := hgs.2.2.2.2.2.1.2.2.1.symm
        refine ⟨hIc', hPs', hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, by simp, by simp [hgc.1], by simp [hgc.1],
          by simp, by simp, ?_, ?_, hInv.pinnedSound, hInv.carriedSound⟩
        · intro _; right; right
          exact ⟨hSt1, hGen, rfl, hAu1, by simp [hgs.2.2.2.2.2.2.2.2.2.2.1, hgc.2.2], .inr rfl⟩
        · intro _; exact ⟨fun hr => hRsOld.1 hr, fun ⟨hr, _⟩ => by simp [hRel] at hr⟩
      · cases hSrv
    · cases hCli
  | sendPushingUncertain hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | sendPushingKnownFail hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | casPushSuccess mode hMode hPhase hNotCt hCas _ =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
    · intro c hc; exact tcb.anc_trans (hInv.foreignPreserved c hc) hMono
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.attemptSound m hm; exact ⟨hv, tcb.anc_trans ha hMono⟩
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.srvModeSound m hm; exact ⟨hv, tcb.anc_trans ha hMono⟩
    · intro h3; obtain ⟨t, m, ht, hm, hv, ha, hat⟩ := hInv.integratedVerified h3
      exact ⟨t, m, ht, hm, hv, tcb.anc_trans ha hMono, hat⟩
  | casPushRejectedByMove => exact hInv
  | observeConfirmMove _ _ _ _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | stageConfirm _ _ _ _ _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | sendConfirmOk mode hMode hHolds hSrv hAct hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [step_confirmOk] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      rw [ServerIntegration.step_confirm] at hSrv
      split at hSrv
      · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
        have hAttPos : w1.client.attempts > 0 :=
          hIcProps.attAttempts (by rcases hgc.2.2 with ⟨h2, _⟩ | h3 <;> omega)
        refine ⟨hIc', hInv.psInv, hCs', hInv.rsInv, hSi', hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, ?_, by simp, by simp, by simp, by simp,
          by simp, by simp, hInv.pinnedSound, hInv.carriedSound⟩
        intro _; exact ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos⟩
      · cases hSrv
    · cases hCli
  | confirmCommittedResponseLost mode hMode hPend hHolds hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_confirm] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      have hAttPos : w1.client.attempts > 0 :=
        hIcProps.attAttempts (by rcases hPend.2.1 with h2 | h3 <;> omega)
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, ?_, by simp [hPend.1], by simp [hPend.1],
        ?_, ?_, ?_, ?_, hInv.pinnedSound, hInv.carriedSound⟩
      · intro _; exact ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos⟩
      · intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hPend.2.1 with h2 | h3 <;> rcases ho with h0 | h1 | h4 | h5 <;> omega
      · intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hPend.2.1 with h2 | h3 <;> omega
      · intro _; left; rfl
      · intro hact; exact ⟨(hInv.releaseSlotCoherent hact).1, by simp⟩
    · cases hSrv
  | sendConfirmUncertain hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | sendConfirmKnownFail hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | recoverIntegrated hSrv hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_recoverIntegrated] at hCli
    split at hCli
    · have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      exact ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, fun _ => hSrv, by simp,
        by simp, by simp, by simp, by simp, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hCli
  | stageRelease hSrv hCli hAct =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    rw [step_startRelease] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      rw [step_stageCall] at hAct
      split at hAct
      · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
        refine ⟨hIc', hInv.psInv, hInv.csInv, hRs', hInv.siInv, hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hgc.2.1 with h2 | h3 <;> rcases ho with h0 | h1 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hgc.2.1 with h2 | h3 <;> omega,
          fun _ => hInv.activeCoherent ⟨hgc.1, hgc.2.1⟩, ?_, hInv.pinnedSound, hInv.carriedSound⟩
        intro _; exact ⟨by simp, by simp⟩
      · cases hAct
    · cases hCli
  | sendReleaseOk hRel hSrv hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_release] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      have hActPair := hIcProps.releasingActive hRel.2
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hRs', hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, ?_, by simp [hRel.1], by simp [hRel.1],
        by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h1 | h4 | h5 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        ?_, ?_, hInv.pinnedSound, hInv.carriedSound⟩
      · intro h3; dsimp only at h3; split at h3 <;> omega
      · intro _; right; left; refine ⟨rfl, ?_⟩; dsimp only; split <;> omega
      · intro _; exact ⟨by simp [hRel.2], by simp⟩
    · cases hSrv
  | releaseCommittedResponseLost hRel hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_release] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      have hActPair := hIcProps.releasingActive hRel.2.1
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, ?_, by simp [hRel.1], by simp [hRel.1],
        by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h1 | h4 | h5 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        ?_, ?_, hInv.pinnedSound, hInv.carriedSound⟩
      · intro h3; dsimp only at h3; split at h3 <;> omega
      · intro _; right; left; refine ⟨rfl, ?_⟩; dsimp only; split <;> omega
      · intro _; exact ⟨by simp [hRel.2.1], by simp⟩
    · cases hSrv
  | sendReleaseUncertain hRel hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    rw [step_sendUncertain] at hAct
    split at hAct
    · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hRs', hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
        hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hAct
  | sendReleaseKnownFail hAct hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    rw [step_releaseFailed] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      rw [step_sendKnownFailure] at hAct
      split at hAct
      · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
        have hActPair := hIcProps.releasingActive hgc.2
        refine ⟨hIc', hInv.psInv, hInv.csInv, hRs', hInv.siInv, hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h1 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          fun _ => hInv.activeCoherent hActPair, ?_, hInv.pinnedSound, hInv.carriedSound⟩
        intro _; exact ⟨fun _ => .inr rfl, by simp⟩
      · cases hAct
    · cases hCli
  | serverExpire hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_expire] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, ?_, hInv.preparedSlotsIdle, hInv.activeCoherent,
        hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
      intro ho; exact ⟨by simp [ServerIntegration.Valid], (hInv.openNotValid ho).2⟩
    · cases hSrv
  | retireAttempt reason hr hEnded hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_retire] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1], ?_, by simp, by simp, by simp,
        by simp, ?_⟩
      · intro _; exact ⟨by simp [ServerIntegration.Valid, hEnded.1], hEnded.2⟩
      · intro t m hc; dsimp only at hc; split at hc
        · exact hInv.pinnedSound t m hc
        · cases hc
    · cases hCli
  | cleanupDone hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_cleanupDone] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      exact ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified,
        fun _ => hInv.finishedNeedsReceipt hgc, fun _ => ⟨rfl, rfl, rfl⟩,
        by simp, by simp, by simp, by simp, by simp, by simp⟩
    · cases hCli
  | restartInvocation hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_newInvocation] at hCli
    have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
    exact ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.openNotValid, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.pinnedSound, hInv.carriedSound⟩
  | dropPinnedRefExternally _ =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      fun h2 => ⟨rfl, (hInv.cleanedNoRefs h2).2⟩, hInv.openNotValid, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.releaseSlotCoherent, by simp, hInv.carriedSound⟩

theorem jointPath_preserves_inv {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (p : JointPath tcb b w1 w2) :
    JointInv tcb b w2 ∧ tcb.Anc w1.targetHead w2.targetHead := by
  induction p with
  | nil w => exact ⟨hInv, tcb.anc_refl _⟩
  | cons h _ ih =>
    have hInv2 := jointStep_preserves_inv hInv h
    have hMono1 := step_target_monotone hInv h
    obtain ⟨hInv3, hMono2⟩ := ih hInv2
    exact ⟨hInv3, tcb.anc_trans hMono1 hMono2⟩

end KanderFormal.Proofs.TargetRewriteProgress

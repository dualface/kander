import KanderFormal.Proofs.IntegrationClient
import KanderFormal.Proofs.IntegrationAction
import KanderFormal.Proofs.IntegrationClientGuards
import KanderFormal.Proofs.Containment
import KanderFormal.Proofs.ServerIntegrationFlow
import KanderFormal.Proofs.InFlightPush

/-!
Combined model for client integration under external target rewrites,
object-level auto-merge adoption/cleanup, normalized patch replay, and
arbitrary crash/restart cuts.

Splits persistence boundaries faithfully:
- `stageAutoMergeRef` persists pre-journal auto-merge ref ownership BEFORE
  `commitPreparedAttempt` persists the attempt record (`PMQA-002`).
- `serverCommitClaim` commits the server claim and idempotency receipt BEFORE
  `clientPersistClaim` persists `Claimed = true` locally (`PMQA-001`).
- `StableRecoveryStep` / `StableRecoveryPath` restricts progress suffixes to
  faithful production client recovery actions on a quiescent target window.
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
  Anc : Commit → Commit → Prop
  anc_refl : ∀ c, Anc c c
  anc_trans : ∀ {a b c}, Anc a b → Anc b c → Anc a c
  mergeCommit : Commit → Commit → Option Commit
  merge_anc_target : ∀ t r m, mergeCommit t r = some m → Anc t m
  merge_anc_source : ∀ t r m, mergeCommit t r = some m → Anc r m
  replayVerified : Commit → Commit → Prop
  gitIdentityAndVersion238 : Prop
  serviceAndStorageAvailable : Prop
  actorLeaseStanding : Prop

/-- Counter bounds across client and server kernels. -/
structure Bounds where
  maxAttempts : Nat
  maxPasses : Nat
  maxObs : Nat
  maxCalls : Nat
  maxGen : Nat
  maxRev : Nat
  maxAuth : Nat
  hPasses : maxPasses ≥ 1
  hObs : maxObs ≥ 1
  hCalls : maxCalls ≥ 1
  hAuth : maxAuth ≥ 1

def icParams (b : Bounds) : Params :=
  fun k => if k == "maxAttempts" then b.maxAttempts else b.maxPasses

def iaParams (b : Bounds) : Params :=
  fun k => if k == "maxObs" then b.maxObs else b.maxCalls

def siParams (b : Bounds) : Params :=
  fun k => if k == "maxGen" then b.maxGen else if k == "maxRev" then b.maxRev else b.maxAuth

@[simp] theorem icParams_attempts (b : Bounds) : icParams b "maxAttempts" = b.maxAttempts := rfl
@[simp] theorem icParams_passes (b : Bounds) : icParams b "maxPasses" = b.maxPasses := rfl
@[simp] theorem iaParams_obs (b : Bounds) : iaParams b "maxObs" = b.maxObs := rfl
@[simp] theorem iaParams_calls (b : Bounds) : iaParams b "maxCalls" = b.maxCalls := rfl
@[simp] theorem siParams_gen (b : Bounds) : siParams b "maxGen" = b.maxGen := rfl
@[simp] theorem siParams_rev (b : Bounds) : siParams b "maxRev" = b.maxRev := rfl
@[simp] theorem siParams_auth (b : Bounds) : siParams b "maxAuth" = b.maxAuth := rfl

/-! ## Containment Modes and Verification Predicates -/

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

def ValidPreparedMode (tcb : ExternalTCB Commit) (reviewed : Commit) :
    ContainmentMode Commit → Prop
  | .contained t => tcb.Anc reviewed t
  | .fastForward t => tcb.Anc t reviewed
  | .autoMerge t m => tcb.Anc t m ∧ tcb.Anc reviewed m
  | .replayed t => tcb.replayVerified reviewed t

def ValidConfirmedContainment (tcb : ExternalTCB Commit) (reviewed observed : Commit) :
    ContainmentMode Commit → Prop
  | .contained t => tcb.Anc reviewed t ∧ tcb.Anc t observed
  | .fastForward _ => tcb.Anc reviewed observed
  | .autoMerge t m => tcb.Anc t m ∧ tcb.Anc reviewed m ∧ tcb.Anc m observed
  | .replayed t => tcb.replayVerified reviewed t ∧ tcb.Anc t observed

theorem validConfirmedContainment_mono {tcb : ExternalTCB Commit} {reviewed obs1 obs2 : Commit}
    {mode : ContainmentMode Commit} (hVal : ValidConfirmedContainment tcb reviewed obs1 mode)
    (hAnc : tcb.Anc obs1 obs2) : ValidConfirmedContainment tcb reviewed obs2 mode := by
  cases mode with
  | contained _ => exact ⟨hVal.1, tcb.anc_trans hVal.2 hAnc⟩
  | fastForward _ => exact tcb.anc_trans hVal hAnc
  | autoMerge _ _ => exact ⟨hVal.1, hVal.2.1, tcb.anc_trans hVal.2.2 hAnc⟩
  | replayed _ => exact ⟨hVal.1, tcb.anc_trans hVal.2 hAnc⟩

/-- Initial `InFlightPush` event trace emitted when preparing a containment mode:
- `.replayed _`: `[]` (no-push normalized patch replay; distinct from `InFlightPush`)
- `.contained _`: `[.applyOld, .observe]` (predecessor/external push already landed)
- `.fastForward _` / `.autoMerge _ _`: `[.observe]` (entering `.pushing`). -/
def initAttemptTrace : ContainmentMode Commit → List InFlightPush.Event
  | .replayed _ => []
  | .contained _ => [.applyOld, .observe]
  | .fastForward _ | .autoMerge _ _ => [.observe]

def confirmAttemptTrace (mode : ContainmentMode Commit) (tr : List InFlightPush.Event) :
    List InFlightPush.Event :=
  match mode with
  | .replayed _ => []
  | _ => tr ++ [.confirm]

/-- Exact `InFlightPush` trace shape of an active attempt before `stageConfirm`. -/
def AttemptTraceBeforeConfirm (mode : ContainmentMode Commit) (tr : List InFlightPush.Event) : Prop :=
  match mode with
  | .replayed _ => tr = []
  | .contained _ => tr = [.applyOld, .observe]
  | .fastForward _ | .autoMerge _ _ =>
      tr = [.observe] ∨ tr = [.observe, .applyNew] ∨ tr = [.observe, .applyOld, .applyNew]

/-- Exact `InFlightPush` trace shape of an attempt once `confirm` is staged. -/
def AttemptTraceStagedConfirm (mode : ContainmentMode Commit) (tr : List InFlightPush.Event) : Prop :=
  match mode with
  | .replayed _ => tr = []
  | .contained _ => tr = [.applyOld, .observe]
  | .fastForward _ | .autoMerge _ _ =>
      tr = [.observe, .applyNew] ∨ tr = [.observe, .applyOld, .applyNew]

/-- Exact `InFlightPush` trace shape of a confirmed integration receipt. -/
def AttemptTraceConfirmed (mode : ContainmentMode Commit) (srvCt : Bool)
    (tr : List InFlightPush.Event) : Prop :=
  match mode with
  | .replayed _ => tr = [] ∧ srvCt = true
  | .contained _ => tr = [.applyOld, .observe, .confirm]
  | .fastForward _ | .autoMerge _ _ =>
      tr = [.observe, .applyNew, .confirm] ∨ tr = [.observe, .applyOld, .applyNew, .confirm]

def containmentRoute (direct forward replayed : Nat) : Option Val :=
  eval ⟨Machines.Containment.containmentMachine, fun _ => 0,
    [("deliver", boolV true), ("via", boolV false), ("direct", enumV direct),
      ("forward", enumV forward), ("replayed", enumV replayed)], [], []⟩
    Machines.Containment.selectRoute

/-! ## Combined Client + Server + Git World State -/

/-- Joint state spanning the remote Git target ref, external rewrite budget,
pre-journal staged auto-merge ref ownership (`stagedPrepRef`), committed private
auto-merge refs (`pinnedRef`/`carriedRef`), per-attempt claim idempotency key
and server claim receipt (`attemptKey`/`srvClaimReceipt`), the three client
kernels, and the server `ServerIntegration` record. -/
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
  attemptKey : Nat
  srvClaimReceipt : Option (Nat × Nat × Nat)
  attemptGen : Nat
  attemptRev : Nat
  stagedPrepRef : Option (Commit × Commit)
  pinnedRef : Option (Commit × Commit)
  carriedRef : Option (Commit × Commit)
  confirmedTarget : Option Commit
  confirmedMode : Option (ContainmentMode Commit)
  attemptTrace : List InFlightPush.Event

def initialWorld (reviewed initialTarget : Commit) (rewriteBudget : Nat) : World Commit where
  reviewed := reviewed
  targetHead := initialTarget
  foreignCommits := [initialTarget]
  rewritesLeft := rewriteBudget
  client := ⟨0, 0, false, 0, 0, false, false, 0, false, false⟩
  pushingSlot := ⟨0, 0, 0, 0⟩
  confirmSlot := ⟨0, 0, 0, 0⟩
  releaseSlot := ⟨0, 0, 0, 0⟩
  srv := ⟨0, 0, 0, false, 0, 0, false, 0, false⟩
  attemptMode := none
  srvMode := none
  attemptKey := 0
  srvClaimReceipt := none
  attemptGen := 0
  attemptRev := 0
  stagedPrepRef := none
  pinnedRef := none
  carriedRef := none
  confirmedTarget := none
  confirmedMode := none
  attemptTrace := []

/-- Exact production retirement trigger (`integrate.go:361-396`: `PreGitRetire`,
`PushingMovedRetire`, `AutoMergeRetire`) authorizing `stageRelease` on an active
attempt (`srv.st = 1 ∧ client.rel = false`). When this predicate does NOT hold,
production continues the current generation directly without releasing. -/
def ActiveNeedsRetire (tcb : ExternalTCB Commit) (w : World Commit)
    (mode : ContainmentMode Commit) : Prop :=
  (w.srv.ph = 1 ∧ w.targetHead ≠ mode.expectedTarget) ∨
  (w.srv.ph = 2 ∧ w.targetHead ≠ mode.expectedTarget ∧
    ¬tcb.Anc (mode.pushCommit w.reviewed) w.targetHead) ∨
  (mode.isAutoMerge = true ∧ w.pinnedRef = none ∧
    ¬tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)

def emptyIg : Ig := ⟨0, 0, 0, 0, 0, 0, 0⟩
def igP : Params := fun _ => 0

/-! ## Joint Transition Relation (Split Persistence Boundaries) -/

/-- Joint transition relation indexed by `stable : Bool`:
- `true`: faithful production client recovery step on a quiescent target window
  (permitted inside `StableRecoveryPath`).
- `false`: external rewrite, network/transport fault, response loss, expiration,
  content conflict abort, or external ref deletion (permitted only in `JointPath`). -/
inductive JointStep (tcb : ExternalTCB Commit) (b : Bounds) :
    Bool → World Commit → World Commit → Prop where
  | externalAdvance {w : World Commit} (t' : Commit)
      (hBudget : w.rewritesLeft > 0)
      (hAnc : tcb.Anc w.targetHead t') :
      JointStep tcb b false w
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
      JointStep tcb b false w w

  | prepTargetMoved {w : World Commit} {c' : Ic}
      (hStep : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"prepTargetMoved", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b false w { w with client := c', stagedPrepRef := none, carriedRef := none }

  /-- Persists `pending_auto_merges` ownership BEFORE creating the physical
  private auto-merge ref (`git update-ref`) and BEFORE appending the attempt to
  the journal. A process killed here leaves `stagedPrepRef = some (t, m)`,
  which restart cleanup (`abortStagedPrepRef`) or `cleanupDone` always removes. -/
  | stageAutoMergeRef {w : World Commit} (t m : Commit) (adopt : Bool)
      (hOpen : w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5))
      (hNoStaged : w.stagedPrepRef = none)
      (hAtHead : t = w.targetHead)
      (hRoute : containmentRoute 1 1 1 = some (enumV 8) ∧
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
      (hValid : tcb.Anc t m ∧ tcb.Anc w.reviewed m) :
      JointStep tcb b true w { w with stagedPrepRef := some (t, m) }

  /-- Cleans up an orphaned or aborted pre-journal `stagedPrepRef` recorded in
  `pending_auto_merges` (either on preparation failure or on restart before
  preparing the next attempt). -/
  | abortStagedPrepRef {w : World Commit} (t m : Commit)
      (hStaged : w.stagedPrepRef = some (t, m)) :
      JointStep tcb b true w { w with stagedPrepRef := none }

  /-- Persists a prepared attempt to the local journal (`state.Attempts`) with
  a fresh idempotency key (`attemptKey + 1`). For `autoMerge t m`, consumes the
  previously persisted `stagedPrepRef = some (t, m)` into `pinnedRef`; for
  non-auto-merge modes, requires `stagedPrepRef = none`. -/
  | commitPreparedAttempt {w : World Commit} {c' : Ic} (mode : ContainmentMode Commit) (adopt : Bool)
      (hAtHead : mode.expectedTarget = w.targetHead)
      (hValid : ValidPreparedMode tcb w.reviewed mode)
      (hStagedMatch : match mode with
        | .autoMerge t m => w.stagedPrepRef = some (t, m)
        | _ => w.stagedPrepRef = none)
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
            if adopt then w.carriedRef = some (t, m) else tcb.mergeCommit t w.reviewed = some m)
      (hStep : step IC (icParams b) (IntegrationClient.enc w.client)
        ⟨"prepare", [boolV mode.isContained, boolV mode.isAutoMerge, boolV adopt]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          attemptMode := some mode
          attemptKey := w.attemptKey + 1
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          stagedPrepRef := none
          pinnedRef := match mode with | .autoMerge t m => some (t, m) | _ => none
          carriedRef := none
          attemptTrace := initAttemptTrace mode }

  /-- Server atomically commits `ClaimIntegration` for `w.attemptKey` and
  persists the idempotency receipt BEFORE the client persists `Claimed = true`
  locally (`PMQA-001` split persistence boundary). -/
  | serverCommitClaim {w : World Commit} {srv' : It}
      (hPrep : w.client.op = 0 ∧ w.client.att = 1)
      (hFreshKey : ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≠ w.attemptKey)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"claim", [natV w.srv.gen, natV w.srv.rev, boolV true, boolV true, boolV false,
          boolV true, boolV true, natV 1, enumV 3, boolV w.client.contained]⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b true w
        { w with
          srv := srv'
          srvMode := w.attemptMode
          srvClaimReceipt := some (w.attemptKey, srv'.gen, srv'.rev) }

  /-- Client receives (or replays via identical `w.attemptKey` after crash) the
  committed server claim grant and persists `Claimed = true` locally. -/
  | clientPersistClaim {w : World Commit} {c' : Ic} (r : Nat)
      (hReceipt : w.srvClaimReceipt = some (w.attemptKey, w.srv.gen, r))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claim", [boolV true]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          attemptGen := w.srv.gen
          attemptRev := w.srv.rev }

  | claimFail {w : World Commit} {c' : Ic}
      (hNotActive : ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3)
      (hNoReceipt : ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≠ w.attemptKey)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claim", [boolV false]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b false w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          attemptTrace := [] }

  | claimRefreshOk {w : World Commit} {c' : Ic}
      (hNotActive : ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3)
      (hNoReceipt : ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≠ w.attemptKey)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claimRefresh", [boolV true]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b false w { w with client := c', attemptKey := w.attemptKey + 1 }

  | claimRefreshFail {w : World Commit} {c' : Ic}
      (hNotActive : ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3)
      (hNoReceipt : ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≠ w.attemptKey)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claimRefresh", [boolV false]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b false w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          attemptTrace := [] }

  | stagePushing {w : World Commit} {ps' : Ia}
      (hActive : w.client.op = 0 ∧ w.client.att = 2 ∧ w.client.contained = false ∧
        w.client.rel = false ∧ w.srv.st = 1 ∧ w.srv.ph = 1 ∧ w.srv.gen = w.attemptGen)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot)
        ⟨"stageCall", [enumV 0, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b true w { w with pushingSlot := ps' }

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
      JointStep tcb b true w
        { w with client := c', pushingSlot := ps', srv := srv', attemptRev := srv'.rev }

  | sendPushingUncertain {w : World Commit} {ps' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b false w { w with pushingSlot := ps' }

  | sendPushingKnownFail {w : World Commit} {ps' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b false w { w with pushingSlot := ps' }

  | casPushSuccess {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
        w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
      (hNotCt : mode.isContained = false)
      (hCas : w.targetHead = mode.expectedTarget)
      (hPre : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"prePushCheck", [boolV false, boolV true]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with pushAction := 1 })) :
      JointStep tcb b true w
        { w with
          targetHead := mode.pushCommit w.reviewed
          attemptTrace := [.observe, .applyNew] }

  | casPushRejectedByMove {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3)
      (hMoved : w.targetHead ≠ mode.expectedTarget)
      (hPost : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"postPushCheck", [boolV true, boolV false, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with postPush := 1 })) :
      JointStep tcb b false w w

  | observeConfirmMove {w : World Commit} {cs' : Ia} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hGuard : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV true, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 1 }))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot)
        ⟨"observeConfirmMove", [boolV true, boolV true]⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b false w { w with confirmSlot := cs' }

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
      JointStep tcb b true w
        { w with
          confirmSlot := cs'
          attemptTrace :=
            if mode.isContained = false && w.attemptTrace == [.observe] then
              [.observe, .applyOld, .applyNew]
            else w.attemptTrace }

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
      JointStep tcb b true w
        { w with
          client := c'
          confirmSlot := cs'
          srv := srv'
          attemptRev := srv'.rev
          confirmedTarget := some w.targetHead
          confirmedMode := some mode
          attemptTrace := confirmAttemptTrace mode w.attemptTrace }

  | confirmCommittedResponseLost {w : World Commit} {srv' : It} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hPend : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧ w.confirmSlot.status = 1)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"confirm", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          boolV true, natV 1, boolV true, boolV true, natV w.srv.rev, boolV true,
          boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc srv')) :
      JointStep tcb b false w
        { w with
          srv := srv'
          attemptRev := srv'.rev
          confirmedTarget := some w.targetHead
          confirmedMode := some mode
          attemptTrace := confirmAttemptTrace mode w.attemptTrace }

  | sendConfirmUncertain {w : World Commit} {cs' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b false w { w with confirmSlot := cs' }

  | sendConfirmKnownFail {w : World Commit} {cs' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b false w { w with confirmSlot := cs' }

  | recoverIntegrated {w : World Commit} {c' : Ic}
      (hSrv : w.srv.ph = 3)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"recoverIntegrated", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w { w with client := c' }

  /-- Production-guarded release staging (`PMQA-001`): permitted ONLY when a real
  production retirement guard (`ActiveNeedsRetire`: `PreGitRetire`,
  `PushingMovedRetire`, or `AutoMergeRetire`) triggers rotation. -/
  | stageRelease {w : World Commit} {c' : Ic} {rs' : Ia} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hWhy : ActiveNeedsRetire tcb w mode)
      (hSrv : w.srv.st = 1 ∧ w.srv.gen = w.attemptGen)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"startRelease", []⟩ =
        some (IntegrationClient.enc c'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot)
        ⟨"stageCall", [enumV 2, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b true w { w with client := c', releaseSlot := rs' }

  | sendReleaseOk {w : World Commit} {rs' : Ia} {srv' : It}
      (hRel : w.client.op = 0 ∧ w.client.rel = true)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"release", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          natV w.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srv'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendSucceeded", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b true w { w with srv := srv', releaseSlot := rs', attemptRev := srv'.rev }

  | releaseCommittedResponseLost {w : World Commit} {srv' : It}
      (hRel : w.client.op = 0 ∧ w.client.rel = true ∧ w.releaseSlot.status = 1)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"release", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          natV w.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b false w { w with srv := srv', attemptRev := srv'.rev }

  | sendReleaseUncertain {w : World Commit} {rs' : Ia}
      (hRel : w.client.op = 0 ∧ w.client.rel = true)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b false w { w with releaseSlot := rs' }

  | sendReleaseKnownFail {w : World Commit} {c' : Ic} {rs' : Ia}
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc rs'))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"releaseFailed", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b false w { w with client := c', releaseSlot := rs' }

  | serverExpire {w : World Commit} {srv' : It}
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv) ⟨"expire", []⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b false w { w with srv := srv' }

  | retireAttempt {w : World Commit} {c' : Ic} (reason : Nat) (hr : reason < 6)
      (hEnded : w.srv.st = 3 ∧ w.srv.ph ≠ 3)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client)
        ⟨"retire", [boolV (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"keepMergeOnRetire", [enumV reason]⟩).isSome,
          boolV (decide (reason = 1))]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          attemptTrace := [] }

  | cleanupDone {w : World Commit} {c' : Ic}
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"cleanupDone", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with client := c', stagedPrepRef := none, pinnedRef := none, carriedRef := none }

  | restartInvocation {w : World Commit} {c' : Ic}
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"newInvocation", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w { w with client := c' }

  | dropPinnedRefExternally {w : World Commit}
      (hActive : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) :
      JointStep tcb b false w { w with pinnedRef := none }

/-- Reflexive-transitive closure of `JointStep` (arbitrary fault + rewrite prefix). -/
inductive JointPath (tcb : ExternalTCB Commit) (b : Bounds) :
    World Commit → World Commit → Prop where
  | nil (w) : JointPath tcb b w w
  | cons {st : Bool} {w1 w2 w3} :
      JointStep tcb b st w1 w2 → JointPath tcb b w2 w3 → JointPath tcb b w1 w3

/-- Reflexive-transitive closure restricted strictly to `stable = true`
production client recovery steps on a quiescent target window (`PMQA-001`). -/
inductive StableRecoveryPath (tcb : ExternalTCB Commit) (b : Bounds) :
    World Commit → World Commit → Prop where
  | nil (w) : StableRecoveryPath tcb b w w
  | cons {w1 w2 w3} :
      JointStep tcb b true w1 w2 → StableRecoveryPath tcb b w2 w3 → StableRecoveryPath tcb b w1 w3

theorem JointPath.append {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 w3 : World Commit}
    (p : JointPath tcb b w1 w2) (q : JointPath tcb b w2 w3) : JointPath tcb b w1 w3 := by
  induction p with
  | nil => exact q
  | cons h _ ih => exact .cons h (ih q)

theorem JointPath.single {tcb : ExternalTCB Commit} {b : Bounds} {st : Bool} {w1 w2 : World Commit}
    (h : JointStep tcb b st w1 w2) : JointPath tcb b w1 w2 :=
  .cons h (.nil w2)

theorem StableRecoveryPath.append {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 w3 : World Commit}
    (p : StableRecoveryPath tcb b w1 w2) (q : StableRecoveryPath tcb b w2 w3) :
    StableRecoveryPath tcb b w1 w3 := by
  induction p with
  | nil => exact q
  | cons h _ ih => exact .cons h (ih q)

theorem StableRecoveryPath.single {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 : World Commit}
    (h : JointStep tcb b true w1 w2) : StableRecoveryPath tcb b w1 w2 :=
  .cons h (.nil w2)

theorem StableRecoveryPath.toJointPath {tcb : ExternalTCB Commit} {b : Bounds}
    {w1 w2 : World Commit} (p : StableRecoveryPath tcb b w1 w2) : JointPath tcb b w1 w2 := by
  induction p with
  | nil w => exact .nil w
  | cons h _ ih => exact .cons h ih

theorem jointStep_preserves_reviewed {tcb : ExternalTCB Commit} {b : Bounds} {st : Bool}
    {w1 w2 : World Commit} (h : JointStep tcb b st w1 w2) : w2.reviewed = w1.reviewed := by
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
      w.client.attempts > 0 ∧ AttemptTraceConfirmed m w.srv.ct w.attemptTrace
  finishedNeedsReceipt : (w.client.op = 1 ∨ w.client.op = 2) → w.srv.ph = 3
  cleanedNoRefs : w.client.op = 2 →
    w.stagedPrepRef = none ∧ w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0
  stagedOnlyWhenOpen : w.stagedPrepRef.isSome = true →
    w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)
  receiptKeyLe : ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≤ w.attemptKey
  openNotValid : (w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)) →
    ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3
  preparedMode : (w.client.op = 0 ∧ w.client.att = 1) →
    ∃ mode, w.attemptMode = some mode ∧ mode.isContained = w.client.contained ∧
      mode.isAutoMerge = w.client.autoMerge ∧ w.attemptTrace = initAttemptTrace mode
  preparedCoherent : (w.client.op = 0 ∧ w.client.att = 1) →
    (¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3 ∧
      ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≠ w.attemptKey) ∨
    (∃ r, w.srvClaimReceipt = some (w.attemptKey, w.srv.gen, r) ∧
      w.srvMode = w.attemptMode ∧
      w.srv.st = 1 ∧ w.srv.au = 1 ∧ w.srv.ct = w.client.contained ∧ w.srv.ph = 1)
  preparedSlotsIdle : (w.client.op = 0 ∧ w.client.att = 1) →
    w.pushingSlot.status = 0 ∧ w.pushingSlot.callId = 0 ∧
    w.confirmSlot.status = 0 ∧ w.confirmSlot.callId = 0 ∧
    w.releaseSlot.status = 0 ∧ w.releaseSlot.callId = 0
  activeCoherent : (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) →
    w.srv.ph = 3 ∨
    (w.srv.st = 3 ∧ w.srv.ph ≠ 3) ∨
    (w.srv.st = 1 ∧ w.srv.gen = w.attemptGen ∧ w.srv.rev = w.attemptRev ∧ w.srv.au = 1 ∧
      w.srv.ct = w.client.contained ∧
      (∃ mode, w.attemptMode = some mode ∧ w.srvMode = some mode ∧
        mode.isContained = w.client.contained ∧ mode.isAutoMerge = w.client.autoMerge ∧
        ((w.client.att = 2 ∧ w.srv.ph = 1) ∨
         (w.client.att = 3 ∧ w.srv.ph = 2 ∧ mode.isContained = false))))
  slotCoherent : (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧ w.srv.st = 1) →
    (w.srv.ph = 1 → w.pushingSlot.status ≠ 2) ∧
    w.confirmSlot.status ≠ 2 ∧
    (∀ mode, w.srvMode = some mode →
      (w.confirmSlot.status = 1 →
        ValidConfirmedContainment tcb w.reviewed w.targetHead mode ∧
        AttemptTraceStagedConfirm mode w.attemptTrace) ∧
      (w.confirmSlot.status ≠ 1 → AttemptTraceBeforeConfirm mode w.attemptTrace))
  releaseSlotCoherent : (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) →
    (w.client.rel = false → w.releaseSlot.status = 0 ∨ w.releaseSlot.status = 3) ∧
    (w.client.rel = true ∧ w.srv.st = 1 → w.releaseSlot.status = 1)
  stagedSound : ∀ t m, w.stagedPrepRef = some (t, m) → tcb.Anc t m ∧ tcb.Anc w.reviewed m
  pinnedSound : ∀ t m, w.pinnedRef = some (t, m) → tcb.Anc t m ∧ tcb.Anc w.reviewed m
  carriedSound : ∀ t m, w.carriedRef = some (t, m) → tcb.Anc t m ∧ tcb.Anc w.reviewed m

end KanderFormal.Proofs.TargetRewriteProgress

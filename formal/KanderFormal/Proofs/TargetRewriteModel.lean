import KanderFormal.Proofs.TargetRewriteTypes

/-!
Joint transition relation (`JointStep`, `JointPath`, `StableRecoveryPath`) and
inductive joint safety invariant (`JointInv`) for client integration under
external target rewrites, auto-merge adoption/cleanup, normalized patch replay,
and arbitrary crash/restart cuts.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-! ## Joint Transition Relation (Split Persistence + Exact Guard/Trace Projection) -/

/-- Joint transition relation indexed by `stable : Bool`:
- `true`: faithful production client recovery step on a quiescent target window
  (permitted inside `StableRecoveryPath`).
- `false`: external target advance, external/predecessor push landing,
  rejected-CAS race, predecessor push settlement, network/transport fault,
  response loss, expiration, scope invalidation, credential loss, content
  conflict abort, or external ref deletion (permitted only in `JointPath`). -/
inductive JointStep (tcb : ExternalTCB Commit) (b : Bounds) :
    Bool → World Commit → World Commit → Prop where
  /-- Ordinary external target advance that does NOT constitute the first
  landing of an active pushing attempt's commit (does not mutate `attemptTrace`). -/
  | externalAdvance {w : World Commit} (t' : Commit)
      (hBudget : w.rewritesLeft > 0)
      (hAnc : tcb.Anc w.targetHead t')
      (hNotFirstLand : ∀ mode,
        w.client.op = 0 ∧ w.client.att = 3 ∧ w.srv.st = 1 ∧ w.srv.ph = 2 ∧
        w.srvMode = some mode ∧ mode.isContained = false ∧
        w.clientCasExecuted = false ∧ w.externalPushLanded = false →
        ¬tcb.Anc (mode.pushCommit w.reviewed) t') :
      JointStep tcb b false w
        { w with
          targetHead := t'
          foreignCommits := t' :: w.foreignCommits
          rewritesLeft := w.rewritesLeft - 1 }

  /-- External/predecessor fast-forward landing an active pushing attempt's
  push commit BEFORE this client's CAS succeeds (`PMQA-003`). Emits `.applyOld`
  and sets `externalPushLanded := true, predecessorSettled := true` without
  assuming whether the client skips CAS (`prePushDirectConfirmObserve`) or
  submits a CAS that Git rejects (`casPushRejectedContained`). -/
  | externalAdvanceLandsPush {w : World Commit} (mode : ContainmentMode Commit) (t' : Commit)
      (hBudget : w.rewritesLeft > 0)
      (hAnc : tcb.Anc w.targetHead t')
      (hPushing : w.client.op = 0 ∧ w.client.att = 3 ∧ w.srv.st = 1 ∧ w.srv.ph = 2 ∧
        w.srvMode = some mode ∧ mode.isContained = false ∧
        w.clientCasExecuted = false ∧ w.externalPushLanded = false)
      (hLands : tcb.Anc (mode.pushCommit w.reviewed) t') :
      JointStep tcb b false w
        { w with
          targetHead := t'
          foreignCommits := t' :: w.foreignCommits
          rewritesLeft := w.rewritesLeft - 1
          externalPushLanded := true
          predecessorSettled := true
          attemptTrace := w.attemptTrace ++ [.applyOld] }

  /-- Pre-push check (`integrate.go:464-480`) observes the target still at
  `mode.expectedTarget` (`contains = false, targetAtExpected = true`), executes
  generated `PrePushCheck → ProceedPush` (`pushAction = 1`), and records
  `prePushApproved := true` on this attempt before invoking Git `UpdateRef`
  (`PMQA-003`). -/
  | prePushProceedApprove {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
        w.credOk = true ∧ w.scopeOk = true ∧
        w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
      (hNotCt : mode.isContained = false)
      (hReady : w.prePushApproved = false ∧ w.clientCasExecuted = false ∧
        w.externalPushLanded = false ∧ w.directConfirmObserved = false)
      (hAtExp : w.targetHead = mode.expectedTarget)
      (hPre : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"prePushCheck", [boolV false, boolV true]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with pushAction := 1 })) :
      JointStep tcb b true w { w with prePushApproved := true }

  /-- Pre-push containment re-observation (`integrate.go:464-476`): external
  fast-forward landed BEFORE `PrePushCheck` (`prePushApproved = false`), so
  `PrePushCheck{Contains: true, HeadAtExpected: false}` chooses
  `ConfirmDirectly` (`pushAction = 0`) and NEVER invokes `UpdateRef`. Emits
  `.reobserveDirect` and sets `directConfirmObserved := true`
  (`clientCasExecuted` remains `false`). -/
  | prePushDirectConfirmObserve {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
        w.credOk = true ∧ w.scopeOk = true ∧
        w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
      (hNotCt : mode.isContained = false)
      (hExtReady : w.prePushApproved = false ∧ w.externalPushLanded = true ∧
        w.directConfirmObserved = false ∧ w.clientCasExecuted = false)
      (hContained : tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
      (hPre : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"prePushCheck", [boolV true, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with pushAction := 0 })) :
      JointStep tcb b true w
        { w with
          directConfirmObserved := true
          attemptTrace := w.attemptTrace ++ [.reobserveDirect] }

  /-- Racing client CAS rejected after external fast-forward (`integrate.go:490-502`):
  THIS attempt ALREADY passed `prePushProceedApprove` (`prePushApproved = true`),
  then external fast-forward landed BEFORE Git applied `UpdateRef`, so Git
  rejects the stale expected-OID CAS as a no-op and post-push re-observation via
  `PostPushCheck{VerifyOk: true, Contains: true, HeadAtExpected: false}` returns
  `ConfirmedOnRemote` (`postPush = 0`). Emits `.applyNew` and sets
  `clientCasExecuted := true` (leaving `targetHead` intact). -/
  | casPushRejectedContained {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
        w.credOk = true ∧ w.scopeOk = true ∧
        w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
      (hNotCt : mode.isContained = false)
      (hExtReady : w.prePushApproved = true ∧ w.externalPushLanded = true ∧
        w.directConfirmObserved = false ∧ w.clientCasExecuted = false)
      (hMoved : w.targetHead ≠ mode.expectedTarget)
      (hContained : tcb.Anc (mode.pushCommit w.reviewed) w.targetHead)
      (hPost : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"postPushCheck", [boolV true, boolV true, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with postPush := 0 })) :
      JointStep tcb b false w
        { w with
          clientCasExecuted := true
          attemptTrace := w.attemptTrace ++ [.applyNew] }

  /-- Predecessor's in-flight CAS push command settles at Git as a rejected
  no-op after this client's CAS push succeeded (`PMQA-003`). Emits `.applyOld`
  and leaves `targetHead` unchanged. -/
  | settlePredecessorPush {w : World Commit}
      (hCas : w.clientCasExecuted = true)
      (hUnsettled : w.predecessorSettled = false) :
      JointStep tcb b false w
        { w with
          predecessorSettled := true
          attemptTrace := w.attemptTrace ++ [.applyOld] }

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

  /-- Persists pre-journal auto-merge ref ownership BEFORE creating the
  physical private ref and BEFORE appending the attempt to `state.Attempts`. -/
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
      (hValid : tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t) :
      JointStep tcb b true w { w with stagedPrepRef := some (t, m) }

  /-- Cleans up an orphaned or aborted pre-journal `stagedPrepRef`. -/
  | abortStagedPrepRef {w : World Commit} (t m : Commit)
      (hStaged : w.stagedPrepRef = some (t, m)) :
      JointStep tcb b true w { w with stagedPrepRef := none }

  /-- Persists a prepared attempt to `state.Attempts` with a fresh idempotency
  key (`attemptKey + 1`), valid scope (`scopeOk := true`), and initial
  transition-projected push trace (`initAttemptTrace mode`). -/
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
          knownClaim := false
          credOk := false
          scopeOk := true
          pendingRetireReason := 0
          prePushApproved := false
          clientCasExecuted := false
          externalPushLanded := false
          directConfirmObserved := false
          predecessorSettled := mode.isContained
          attemptTrace := initAttemptTrace mode }

  /-- Server atomically commits `ClaimIntegration` for `w.attemptKey` BEFORE
  the client persists `Claimed = true` locally (`PMQA-001`). -/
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

  /-- Client receives (or replays via `w.attemptKey`) the committed claim grant
  and persists `Claimed = true` locally (`integrate.go:321-326`), BEFORE
  `saveCredential` (`integrate.go:431`). -/
  | clientPersistClaim {w : World Commit} {c' : Ic} (r : Nat)
      (hReceipt : w.srvClaimReceipt = some (w.attemptKey, w.srv.gen, r))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"claim", [boolV true]⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          attemptGen := w.srv.gen
          attemptRev := w.srv.rev }

  /-- Client passes the full 4-step `ProductionRetireGuard` chain with reason `0`
  (`RetireReasonNone`) and persists the process-bound credential
  (`integrate.go:431` `SaveCredential`). -/
  | saveCredential {w : World Commit} (mode : ContainmentMode Commit)
      (hActive : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧
        w.srv.st = 1 ∧ w.srv.gen = w.attemptGen ∧ w.srvMode = some mode)
      (hNoRetire : ProductionRetireGuard tcb w mode 0) :
      JointStep tcb b true w { w with credOk := true }

  /-- External credential loss (`credential.Lost = true` or deleted file). -/
  | loseCredentialExternally {w : World Commit}
      (hActive : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) :
      JointStep tcb b false w { w with credOk := false }

  /-- External member/revision change invalidating the attempt scope
  (`integrationScopeCurrent = false`, `integrate.go:377`). -/
  | invalidateScope {w : World Commit}
      (hActive : w.client.op = 0 ∧ (w.client.att = 1 ∨ w.client.att = 2 ∨ w.client.att = 3)) :
      JointStep tcb b false w { w with scopeOk := false }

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
          knownClaim := false
          credOk := false
          scopeOk := true
          pendingRetireReason := 0
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          prePushApproved := false
          clientCasExecuted := false
          externalPushLanded := false
          directConfirmObserved := false
          predecessorSettled := true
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
          knownClaim := false
          credOk := false
          scopeOk := true
          pendingRetireReason := 0
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          prePushApproved := false
          clientCasExecuted := false
          externalPushLanded := false
          directConfirmObserved := false
          predecessorSettled := true
          attemptTrace := [] }

  | stagePushing {w : World Commit} {ps' : Ia}
      (hActive : w.client.op = 0 ∧ w.client.att = 2 ∧ w.client.contained = false ∧
        w.client.rel = false ∧ w.credOk = true ∧ w.scopeOk = true ∧
        w.srv.st = 1 ∧ w.srv.ph = 1 ∧ w.srv.gen = w.attemptGen)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.pushingSlot)
        ⟨"stageCall", [enumV 0, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationAction.enc ps')) :
      JointStep tcb b true w { w with pushingSlot := ps' }

  | sendPushingOk {w : World Commit} {c' : Ic} {ps' : Ia} {srv' : It} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hObsMatch : w.targetHead = mode.expectedTarget)
      (hRel : w.client.rel = false)
      (hCred : w.credOk = true)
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

  /-- Client executes Git compare-and-swap `UpdateRef` (`integrate.go:490`)
  after `prePushProceedApprove` (`w.prePushApproved = true`). Emits `.applyNew`
  and sets `clientCasExecuted := true`. -/
  | casPushSuccess {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
        w.credOk = true ∧ w.scopeOk = true ∧
        w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
      (hNotCt : mode.isContained = false)
      (hFreshPush : w.prePushApproved = true ∧ w.clientCasExecuted = false ∧
        w.externalPushLanded = false ∧ w.directConfirmObserved = false)
      (hCas : w.targetHead = mode.expectedTarget) :
      JointStep tcb b true w
        { w with
          targetHead := mode.pushCommit w.reviewed
          clientCasExecuted := true
          attemptTrace := w.attemptTrace ++ [.applyNew] }

  | casPushRejectedByMove {w : World Commit} (mode : ContainmentMode Commit)
      (hMode : w.attemptMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.att = 3)
      (hApproved : w.prePushApproved = true)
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

  /-- Stages the server `confirm` call (`integrate.go:515`). NEVER synthesizes
  push events (`attemptTrace` is untouched): non-contained attempts must have
  already executed `prePushDirectConfirmObserve` (`directConfirmObserved = true`),
  `casPushRejectedContained`, or `casPushSuccess` (`clientCasExecuted = true`). -/
  | stageConfirm {w : World Commit} {cs' : Ia} (mode : ContainmentMode Commit)
      (hMode : w.srvMode = some mode)
      (hPhase : w.client.op = 0 ∧ w.client.rel = false ∧ w.credOk = true ∧
        ((w.client.att = 2 ∧ w.client.contained = true) ∨ w.client.att = 3) ∧
        w.srv.st = 1 ∧ w.srv.gen = w.attemptGen)
      (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
      (hProvenance : mode.isContained = true ∨ w.directConfirmObserved = true ∨
        w.clientCasExecuted = true)
      (hGuard : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV true, boolV true, boolV true, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 0 }))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.confirmSlot)
        ⟨"stageCall", [enumV 1, boolV true, boolV true, boolV true]⟩ =
        some (IntegrationAction.enc cs')) :
      JointStep tcb b true w { w with confirmSlot := cs' }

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

  /-- Production-guarded release staging (`PMQA-001`): permitted ONLY when the
  exact 4-step generated `IG` guard chain (`ProductionRetireGuard`) returns a
  nonzero `reason`, and records `pendingRetireReason := reason` for retirement. -/
  | stageRelease {w : World Commit} {c' : Ic} {rs' : Ia} (mode : ContainmentMode Commit) (reason : Nat)
      (hMode : w.srvMode = some mode)
      (hGuard : ProductionRetireGuard tcb w mode reason)
      (hNe0 : reason ≠ 0)
      (hSrv : w.srv.st = 1 ∧ w.srv.gen = w.attemptGen)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"startRelease", []⟩ =
        some (IntegrationClient.enc c'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot)
        ⟨"stageCall", [enumV 2, boolV true, boolV false, boolV false]⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b true w
        { w with client := c', releaseSlot := rs', pendingRetireReason := reason }

  /-- Executes the staged release call on an ACTIVE server lease (`w.srv.st = 1`,
  `integrate.go:425`), recording the server release idempotency receipt and
  persisting `releaseSlot.status = 2` locally. -/
  | sendReleaseOk {w : World Commit} {rs' : Ia} {srv' : It} (reason : Nat)
      (hRel : w.client.op = 0 ∧ w.client.rel = true)
      (hReason : if w.pendingRetireReason ≠ 0 then reason = w.pendingRetireReason
        else ∃ mode, w.srvMode = some mode ∧ ProductionRetireGuard tcb w mode reason ∧ reason ≠ 0)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"release", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          natV w.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srv'))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendSucceeded", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b true w
        { w with
          srv := srv'
          srvReleaseReceipt := some (w.attemptKey, w.releaseSlot.callId, srv'.gen, srv'.rev)
          releaseSlot := rs'
          attemptRev := srv'.rev
          pendingRetireReason := reason }

  /-- Server commits `release` and persists its idempotency receipt
  (`srvReleaseReceipt`), but the HTTP response is lost before the client
  persists `call.Result` (`releaseSlot.status` remains `1 = pending`). -/
  | releaseCommittedResponseLost {w : World Commit} {srv' : It}
      (hRel : w.client.op = 0 ∧ w.client.rel = true ∧ w.releaseSlot.status = 1)
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
        ⟨"release", [boolV true, natV w.attemptGen, natV w.attemptGen, boolV true,
          natV w.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b false w
        { w with
          srv := srv'
          srvReleaseReceipt := some (w.attemptKey, w.releaseSlot.callId, srv'.gen, srv'.rev)
          attemptRev := srv'.rev }

  /-- Client replays the already-committed server release receipt using the
  persisted `(attemptKey, releaseSlot.callId)` after `ServerLeaseRoute` selects
  `LeaseRouteReplayReleaseThenRetire` (`lease = 1`, `integrate.go:338-352`,
  `integration_operation.go:178-210`), persisting `releaseSlot.status := 2`
  locally WITHOUT executing a new server `release` transition (`PMQA-001`). -/
  | replayReleaseReceipt {w : World Commit} {rs' : Ia} (r : Nat)
      (hRel : w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧ w.client.rel = true)
      (hSrvReleased : w.srv.st = 3 ∧ w.srv.ph ≠ 3)
      (hSlotPending : w.releaseSlot.status = 1)
      (hReceipt : w.srvReleaseReceipt = some (w.attemptKey, w.releaseSlot.callId, w.srv.gen, r))
      (hLeaseRoute : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"serverLeaseRoute", [boolV false, boolV true, boolV false, boolV false,
          boolV true, boolV false]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with lease := 1 }))
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendSucceeded", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b true w
        { w with
          releaseSlot := rs'
          attemptRev := w.srv.rev }

  | sendReleaseUncertain {w : World Commit} {rs' : Ia}
      (hRel : w.client.op = 0 ∧ w.client.rel = true)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendUncertain", []⟩ =
        some (IntegrationAction.enc rs')) :
      JointStep tcb b false w { w with releaseSlot := rs' }

  | sendReleaseKnownFail {w : World Commit} {c' : Ic} {rs' : Ia}
      (hNotCommitted : w.srv.st = 1)
      (hAct : step IA (iaParams b) (IntegrationAction.enc w.releaseSlot) ⟨"sendKnownFailure", []⟩ =
        some (IntegrationAction.enc rs'))
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"releaseFailed", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b false w
        { w with client := c', releaseSlot := rs', pendingRetireReason := 0 }

  | serverExpire {w : World Commit} {srv' : It}
      (hSrv : step SI (siParams b) (ServerIntegration.enc w.srv) ⟨"expire", []⟩ =
        some (ServerIntegration.enc srv')) :
      JointStep tcb b false w { w with srv := srv', pendingRetireReason := 0 }

  /-- Retires the attempt ONLY after the server release receipt has been
  persisted locally (`w.releaseSlot.status = 2`), using the EXACT guard-selected
  reason threaded via `w.pendingRetireReason` (or `claimEnded = 2` via
  `ServerLeaseRoute = LeaseRouteReplayReleaseThenRetire` after a restart,
  matching `integrate.go:349-355`). -/
  | retireAttempt {w : World Commit} {c' : Ic}
      (hEnded : w.srv.st = 3 ∧ w.srv.ph ≠ 3)
      (hReleaseSettled : w.releaseSlot.status = 2)
      (hLeaseOrGuard : w.pendingRetireReason ≠ 0 ∨
        step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"serverLeaseRoute", [boolV false, boolV true, boolV false, boolV false,
            boolV true, boolV false]⟩ =
          some (IntegrationClientGuards.enc { emptyIg with lease := 1 }))
      (hCli :
        let reason := if w.pendingRetireReason ≠ 0 then w.pendingRetireReason else 2
        step IC (icParams b) (IntegrationClient.enc w.client)
          ⟨"retire", [boolV (step IG igP (IntegrationClientGuards.enc emptyIg)
            ⟨"keepMergeOnRetire", [enumV reason]⟩).isSome,
            boolV (decide (reason = 1))]⟩ =
          some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          carriedRef := if c'.mergeRef = 2 then w.pinnedRef else none
          pinnedRef := none
          knownClaim := false
          credOk := false
          scopeOk := true
          pendingRetireReason := 0
          pushingSlot := ⟨0, 0, 0, 0⟩
          confirmSlot := ⟨0, 0, 0, 0⟩
          releaseSlot := ⟨0, 0, 0, 0⟩
          prePushApproved := false
          clientCasExecuted := false
          externalPushLanded := false
          directConfirmObserved := false
          predecessorSettled := true
          attemptTrace := [] }

  | cleanupDone {w : World Commit} {c' : Ic}
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"cleanupDone", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          stagedPrepRef := none
          pinnedRef := none
          carriedRef := none
          knownClaim := false
          credOk := false
          scopeOk := true
          pendingRetireReason := 0 }

  /-- Starts a new invocation (`integrate.go:283`): captures
  `knownClaim := attempt.Claimed` (`op = 0 ∧ att ∈ {2, 3}`), preserves `credOk`
  ONLY if `sameProcess = true` (a new OS process crash/restart clears
  `credOk := false`), and clears transient in-memory `pendingRetireReason` and
  `prePushApproved`. -/
  | restartInvocation {w : World Commit} {c' : Ic} (sameProcess : Bool)
      (hCli : step IC (icParams b) (IntegrationClient.enc w.client) ⟨"newInvocation", []⟩ =
        some (IntegrationClient.enc c')) :
      JointStep tcb b true w
        { w with
          client := c'
          knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3))
          credOk := sameProcess && w.credOk
          pendingRetireReason := 0
          prePushApproved := false }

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
      w.client.attempts > 0 ∧
      AttemptTraceConfirmed m w.srv.ct w.clientCasExecuted w.externalPushLanded
        w.directConfirmObserved w.predecessorSettled w.attemptTrace
  finishedNeedsReceipt : (w.client.op = 1 ∨ w.client.op = 2) → w.srv.ph = 3
  cleanedNoRefs : w.client.op = 2 →
    w.stagedPrepRef = none ∧ w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0
  stagedOnlyWhenOpen : w.stagedPrepRef.isSome = true →
    w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)
  receiptKeyLe : ∀ k g r, w.srvClaimReceipt = some (k, g, r) → k ≤ w.attemptKey
  pendingRetireLt : w.pendingRetireReason < 6
  openNotValid : (w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)) →
    ¬ServerIntegration.Valid w.srv ∧ w.srv.ph ≠ 3
  preparedMode : (w.client.op = 0 ∧ w.client.att = 1) →
    ∃ mode, w.attemptMode = some mode ∧ mode.isContained = w.client.contained ∧
      mode.isAutoMerge = w.client.autoMerge ∧
      w.knownClaim = false ∧ w.clientCasExecuted = false ∧
      w.externalPushLanded = false ∧ w.directConfirmObserved = false ∧
      w.predecessorSettled = mode.isContained ∧ w.attemptTrace = initAttemptTrace mode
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
        AttemptTraceStagedConfirm mode w.clientCasExecuted w.externalPushLanded
          w.directConfirmObserved w.predecessorSettled w.attemptTrace) ∧
      (w.confirmSlot.status ≠ 1 →
        AttemptTraceActive mode w.clientCasExecuted w.externalPushLanded
          w.directConfirmObserved w.predecessorSettled w.attemptTrace))
  pushContainmentProvenance :
    (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧ w.srv.st = 1) →
    (w.srv.ph = 1 → w.clientCasExecuted = false ∧ w.externalPushLanded = false ∧
      w.directConfirmObserved = false) ∧
    (w.srv.ph = 2 → ∀ mode, w.srvMode = some mode → mode.isContained = false →
      (tcb.Anc (mode.pushCommit w.reviewed) w.targetHead ↔
        (w.clientCasExecuted = true ∨ w.externalPushLanded = true)))
  releaseSlotCoherent : (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)) →
    (w.client.rel = false → w.releaseSlot.status = 0 ∨ w.releaseSlot.status = 3) ∧
    (w.client.rel = true ∧ w.srv.st = 1 → w.releaseSlot.status = 1)
  releasedReceiptCoherent :
    (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3) ∧ w.srv.st = 3 ∧ w.srv.ph ≠ 3) →
    w.releaseSlot.status = 2 ∨
    (w.client.rel = true ∧ w.releaseSlot.status = 1 ∧
      ∃ r, w.srvReleaseReceipt = some (w.attemptKey, w.releaseSlot.callId, w.srv.gen, r))
  stagedSound : ∀ t m, w.stagedPrepRef = some (t, m) →
    tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t
  pinnedSound : ∀ t m, w.pinnedRef = some (t, m) →
    w.client.autoMerge = true ∧ w.client.mergeRef = 1 ∧
    tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t
  carriedSound : ∀ t m, w.carriedRef = some (t, m) →
    w.client.mergeRef = 2 ∧
    tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t

end KanderFormal.Proofs.TargetRewriteProgress

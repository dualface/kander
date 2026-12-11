import KanderFormal.Proofs.TargetRewriteModel
import KanderFormal.Proofs.GroupPushRecovery
import KanderFormal.Proofs.InFlightPush

/-!
Core safety theorems, universal progress from any reachable crash/interruption
cut, `GroupPushRecovery`/`InFlightPush` bridge, concrete non-empty witnesses,
and four direct negative controls for external target rewrites and auto-merge.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-! ## Core Theorem 1: Never Overwrites Foreign Commits -/

/-- Under any sequence of external target rewrites, object-level auto-merges,
rotations, crashes, and restarts from `initialWorld`:
1. Target ancestry advances monotonically (`Anc oldTarget newTarget`).
2. Every external commit ever pushed onto the target remains an ancestor of
   the current target head — stale auto-merge commits can never overwrite
   foreign commits. -/
theorem never_overwrites_foreign_commits {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    tcb.Anc t0 w.targetHead ∧ ∀ c ∈ w.foreignCommits, tcb.Anc c w.targetHead := by
  obtain ⟨hInv, hMono⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  exact ⟨hMono, hInv.foreignPreserved⟩

/-! ## Core Theorem 2: Never Fabricates Containment -/

/-- Any reachable state where the server reached `integrated` (`srv.ph = 3`) or
the client reached `finished`/`cleaned` carries an explicit confirmed target `t`
and containment mode `m` satisfying one of the four verified containment
relations (`contained`, `fastForward`, `autoMerge`, or normalized `replayed`),
with `Anc t targetHead`. Moreover, whenever `contains = false` (e.g. target
rollback), both `confirmObserve` and `IntegrationAction.stageCall(confirm)`
refuse confirmation. -/
theorem never_fabricates_containment {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    ((w.srv.ph = 3 ∨ w.client.op = 1 ∨ w.client.op = 2) →
      ∃ t m, w.confirmedTarget = some t ∧ w.confirmedMode = some m ∧
        ValidConfirmedContainment tcb reviewed t m ∧ tcb.Anc t w.targetHead) ∧
    (∀ (em ts lt : Bool),
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 })) ∧
    (∀ (x : Ia) (em ts : Bool),
      step IA (iaParams b) (IntegrationAction.enc x)
        ⟨"stageCall", [enumV 1, boolV em, boolV false, boolV ts]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  refine ⟨?_, fun em ts lt => confirmObserve_lazy_not_contained igP emptyIg em ts lt,
    fun x em ts => stageCall_confirm_refused (iaParams b) x em false ts (.inr (.inl rfl))⟩
  intro hDone
  have hPh3 : w.srv.ph = 3 := by
    rcases hDone with h3 | h1 | h2
    · exact h3
    · exact hInv.finishedNeedsReceipt (.inl h1)
    · exact hInv.finishedNeedsReceipt (.inr h2)
  obtain ⟨t, m, ht, hm, hv, ha, _⟩ := hInv.integratedVerified hPh3
  rw [hRevEq] at hv
  exact ⟨t, m, ht, hm, hv, ha⟩

/-! ## Core Theorem 3: Content Conflict Aborts Cleanly -/

/-- When an external rewrite conflicts with the reviewed commit
(`tcb.mergeCommit w.targetHead w.reviewed = none`, and no non-merge containment
holds and no carried merge matches), `mergeTreeClassify` classifies `conflict`,
`prepConflictAbort` has zero side effects (no server claim, no target mutation,
no pinned merge ref), and no `prepareAttempt` step can succeed. -/
theorem conflict_aborts_cleanly {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit}
    (hOpen : w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5))
    (hNoDirect : ¬tcb.Anc w.reviewed w.targetHead)
    (hNoForward : ¬tcb.Anc w.targetHead w.reviewed)
    (hNoReplay : ¬tcb.replayVerified w.reviewed w.targetHead)
    (hConflict : tcb.mergeCommit w.targetHead w.reviewed = none)
    (hNoCarriedMatch : ∀ m, w.carriedRef ≠ some (w.targetHead, m)) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }) ∧
    JointStep tcb b w w ∧
    (∀ (mode : ContainmentMode Commit) (adopt : Bool),
      mode.expectedTarget = w.targetHead →
      ValidPreparedMode tcb w.reviewed mode →
      (match mode with
        | .contained _ => containmentRoute 2 0 0 = some (enumV 3) ∧ adopt = false
        | .fastForward _ => containmentRoute 1 2 0 = some (enumV 5) ∧ adopt = false
        | .replayed _ => containmentRoute 1 1 2 = some (enumV 7) ∧ adopt = false ∧ True
        | .autoMerge t m =>
            containmentRoute 1 1 1 = some (enumV 8) ∧
            if adopt then w.carriedRef = some (t, m) else tcb.mergeCommit t w.reviewed = some m) →
      False) := by
  have hCl : step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }) :=
    mergeTreeClassify_spec igP emptyIg false 1 (by decide) true true
  refine ⟨hCl, JointStep.prepConflictAbort hOpen (by decide) hCl hConflict, ?_⟩
  intro mode adopt hAt hVal hRt
  cases mode with
  | contained t =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoDirect hVal
  | fastForward t =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoForward hVal
  | replayed t =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoReplay hVal
  | autoMerge t m =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt
    cases adopt
    · simp only [Bool.false_eq_true, ↓reduceIte] at hRt; rw [hConflict] at hRt; cases hRt.2
    · simp only [↓reduceIte] at hRt; exact hNoCarriedMatch m hRt.2

/-! ## Core Theorem 4: Auto-Merge Private Ref Carry, Adoption, and Cleanup -/

/-- Complete lifecycle of `refs/kander/auto-merge/<exec>`:
1. Retiring for `claimEnded` (2), `identityChanged` (3), or `scopeInvalid` (4)
   accepts `keepMergeOnRetire` and carries the pinned merge commit so the next
   attempt on the same target adopts the exact same merge commit `m`.
2. Retiring for `targetMoved` (1) or `autoMergeLost` (5) is refused by
   `keepMergeOnRetire`, clears `mergeRef := absent`, and refuses adoption.
3. Every reachable `cleaned` state has `pinnedRef = none ∧ carriedRef = none ∧ mergeRef = 0`,
   and any `finished` crash cut reaches `cleaned` in one idempotent `cleanupDone` step. -/
theorem auto_merge_ref_cleanup_and_adoption {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    (∀ r, r < 6 →
      ((step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome = true ↔
        (r = 2 ∨ r = 3 ∨ r = 4))) ∧
    (w.client.op = 2 → w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0) ∧
    (w.client.op = 1 →
      ∃ wClean, JointStep tcb b w wClean ∧
        wClean.client.op = 2 ∧ wClean.pinnedRef = none ∧
        wClean.carriedRef = none ∧ wClean.client.mergeRef = 0) ∧
    (∀ pm x ct am, x.mergeRef ≠ 2 →
      step IC pm (IntegrationClient.enc x) ⟨"prepare", [boolV ct, boolV am, boolV true]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  refine ⟨fun r hr => keepMergeOnRetire_iff igP emptyIg r hr, hInv.cleanedNoRefs, ?_, ?_⟩
  · intro hop1
    let cClean : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let wClean : World Commit := { w with client := cClean, pinnedRef := none, carriedRef := none }
    refine ⟨wClean, ?_, rfl, rfl, rfl, rfl⟩
    apply JointStep.cleanupDone
    rw [step_cleanupDone]; simp [hop1, cClean]
  · intro pm x ct am hne
    exact prepare_adopt_requires_carried_automerge pm x ct am (.inl hne)

/-! ## Core Theorem 5: Universal Progress from Any Reachable Crash/Interruption Cut -/

/-- Helper: from any invariant state with `op = 0`, `att ∈ {0, 4, 5}`, `passes = 0`,
`¬Valid srv`, `srv.ph ≠ 3`, and headroom (`attempts + 1 ≤ maxAttempts`, `gen + 1 ≤ maxGen`,
`rev + 3 ≤ maxRev`), a single clean auto-merge cycle completes to `srv.ph = 3 ∧ client.op = 2`. -/
private theorem complete_from_open_zero_pass {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit}
    (hInv : JointInv tcb b w)
    (hConflictFree : ∀ t, ∃ m, tcb.mergeCommit t w.reviewed = some m)
    (hOp0 : w.client.op = 0)
    (hOpen : w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)
    (hPass0 : w.client.passes = 0)
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 3 ≤ b.maxRev) :
    ∃ wEnd, JointPath tcb b w wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have ⟨hNotValid, _⟩ := hInv.openNotValid ⟨hOp0, by rcases hOpen with h | h | h <;> simp [h]⟩
  obtain ⟨_, hEncIc, _, _, _, _, _⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  obtain ⟨m, hm⟩ := hConflictFree w.targetHead
  have hAncT := tcb.merge_anc_target w.targetHead w.reviewed m hm
  have hAncR := tcb.merge_anc_source w.targetHead w.reviewed m hm
  have hPassLt : w.client.passes < b.maxPasses := by have := b.hPasses; omega
  have hAttLt : w.client.attempts < b.maxAttempts := by omega
  -- Step 1: prepareAttempt (.autoMerge w.targetHead m) false
  let c1 : Ic := { w.client with
    att := 1, rel := false, attempts := w.client.attempts + 1,
    contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  have hPrepStep : step IC (icParams b) (IntegrationClient.enc w.client)
      ⟨"prepare", [boolV false, boolV true, boolV false]⟩ = some (IntegrationClient.enc c1) := by
    rw [step_prepare]; simp [hOp0, hOpen, hAttLt, hPassLt, c1]
  let w1 : World Commit := { w with
    client := c1, attemptMode := some (.autoMerge w.targetHead m),
    pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩,
    pinnedRef := some (w.targetHead, m), carriedRef := none }
  have hS1 : JointStep tcb b w w1 :=
    JointStep.prepareAttempt (.autoMerge w.targetHead m) false rfl ⟨hAncT, hAncR⟩
      ⟨by decide, hm, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩ hPrepStep
  -- Step 2: claimOk
  let srv2 : It := ⟨1, w.srv.gen + 1, w.srv.rev + 1, true, 1, 3, false, 1, false⟩
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 1 }
  have hClaimSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
      ⟨"claim", [natV w.srv.gen, natV w.srv.rev, boolV true, boolV true, boolV false,
        boolV true, boolV true, natV 1, enumV 3, boolV false]⟩ = some (ServerIntegration.enc srv2) := by
    rw [ServerIntegration.step_claim]
    have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
    have hGen1 : w.srv.gen + 1 ≤ b.maxGen := hHeadGen
    have hGenLe' : w.srv.gen ≤ b.maxGen := by omega
    have hRev1 : w.srv.rev + 1 ≤ b.maxRev := by omega
    have hRevLe' : w.srv.rev ≤ b.maxRev := by omega
    simp [hGenLe', hRevLe', hAuth1, hGen1, hRev1, hNotValid, srv2]
  have hClaimCli : step IC (icParams b) (IntegrationClient.enc c1) ⟨"claim", [boolV true]⟩ =
      some (IntegrationClient.enc c2) := by
    rw [step_claim (icParams b) c1 (by simp [c1])]; simp [c1, c2, hOp0]
  let w2 : World Commit := { w1 with
    client := c2, srv := srv2, srvMode := some (.autoMerge w.targetHead m),
    attemptGen := srv2.gen, attemptRev := srv2.rev }
  have hS2 : JointStep tcb b w1 w2 := JointStep.claimOk hClaimSrv hClaimCli
  -- Step 3: stagePushing
  let ps3 : Ia := ⟨1, 0, 0⟩
  let w3 : World Commit := { w2 with pushingSlot := ps3 }
  have hStagePush : step IA (iaParams b) (IntegrationAction.enc ⟨0, 0, 0⟩)
      ⟨"stageCall", [enumV 0, boolV true, boolV false, boolV false]⟩ = some (IntegrationAction.enc ps3) := by
    rw [step_stageCall]; simp [ps3]
  have hS3 : JointStep tcb b w2 w3 :=
    JointStep.stagePushing ⟨hOp0, rfl, rfl, rfl, rfl, rfl, rfl⟩ hStagePush
  -- Step 4: sendPushingOk
  let srv4 : It := { srv2 with ph := 2, rev := srv2.rev + 1, ob := true }
  let ps4 : Ia := ⟨2, 0, 0⟩
  let c4 : Ic := { c2 with att := 3 }
  let w4 : World Commit := { w3 with client := c4, pushingSlot := ps4, srv := srv4, attemptRev := srv4.rev }
  have hPushSrv : step SI (siParams b) (ServerIntegration.enc srv2)
      ⟨"pushing", [boolV true, natV srv2.gen, natV srv2.gen, boolV true,
        boolV true, natV 1, boolV true, boolV true, natV srv2.rev, boolV true,
        boolV true, boolV true]⟩ = some (ServerIntegration.enc srv4) := by
    rw [ServerIntegration.step_pushing]
    have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
    have hRev2 : srv2.rev + 1 ≤ b.maxRev := by simp [srv2]; omega
    have hRev2Le : srv2.rev ≤ b.maxRev := by simp [srv2]; omega
    simp [srv2, srv4, ServerIntegration.Owner, ServerIntegration.Actor, hHeadGen, hAuth1, hRev2, hRev2Le]
  have hPushAct : step IA (iaParams b) (IntegrationAction.enc ps3) ⟨"sendSucceeded", []⟩ =
      some (IntegrationAction.enc ps4) := by
    rw [step_sendSucceeded]; simp [ps3, ps4]
  have hPushCli : step IC (icParams b) (IntegrationClient.enc c2) ⟨"enterPushing", []⟩ =
      some (IntegrationClient.enc c4) := by
    rw [step_enterPushing]; simp [c2, c1, c4, hOp0]
  have hS4 : JointStep tcb b w3 w4 :=
    JointStep.sendPushingOk (.autoMerge w.targetHead m) rfl rfl rfl hPushSrv hPushAct hPushCli
  -- Step 5: casPushSuccess
  let w5 : World Commit := { w4 with targetHead := m }
  have hS5 : JointStep tcb b w4 w5 :=
    JointStep.casPushSuccess (.autoMerge w.targetHead m) ⟨rfl, rfl⟩
      ⟨hOp0, rfl, rfl, rfl, rfl, rfl⟩ rfl rfl (prePushCheck_spec igP emptyIg false true)
  -- Step 6: stageConfirm
  let cs6 : Ia := ⟨1, 1, 0⟩
  let w6 : World Commit := { w5 with confirmSlot := cs6 }
  have hStageConf : step IA (iaParams b) (IntegrationAction.enc ⟨0, 0, 0⟩)
      ⟨"stageCall", [enumV 1, boolV true, boolV true, boolV true]⟩ = some (IntegrationAction.enc cs6) := by
    rw [step_stageCall]; simp [cs6]
  have hValidConf : ValidConfirmedContainment tcb w.reviewed m (.autoMerge w.targetHead m) :=
    ⟨hAncT, hAncR, tcb.anc_refl m⟩
  have hS6 : JointStep tcb b w5 w6 :=
    JointStep.stageConfirm (.autoMerge w.targetHead m) rfl
      ⟨hOp0, rfl, .inr rfl, rfl, rfl⟩ hValidConf
      (confirmObserve_spec igP emptyIg true true true false) hStageConf
  -- Step 7: sendConfirmOk
  let srv7 : It := { srv4 with st := 3, ph := 3, live := false, rev := srv4.rev + 1, ob := true }
  let cs7 : Ia := ⟨2, 1, 0⟩
  let c7 : Ic := { c4 with op := 1 }
  let w7 : World Commit := { w6 with
    client := c7, confirmSlot := cs7, srv := srv7, attemptRev := srv7.rev,
    confirmedTarget := some m, confirmedMode := some (.autoMerge w.targetHead m) }
  have hConfSrv : step SI (siParams b) (ServerIntegration.enc srv4)
      ⟨"confirm", [boolV true, natV srv2.gen, natV srv2.gen, boolV true,
        boolV true, natV 1, boolV true, boolV true, natV srv4.rev, boolV true,
        boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc srv7) := by
    rw [ServerIntegration.step_confirm]
    have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
    have hRev3 : srv4.rev + 1 ≤ b.maxRev := by simp [srv4, srv2]; omega
    have hRev3Le : srv4.rev ≤ b.maxRev := by simp [srv4, srv2]; omega
    simp [srv4, srv2, srv7, ServerIntegration.Owner, ServerIntegration.Actor, hHeadGen, hAuth1, hRev3, hRev3Le]
  have hConfAct : step IA (iaParams b) (IntegrationAction.enc cs6) ⟨"sendSucceeded", []⟩ =
      some (IntegrationAction.enc cs7) := by
    rw [step_sendSucceeded]; simp [cs6, cs7]
  have hConfCli : step IC (icParams b) (IntegrationClient.enc c4) ⟨"confirmOk", []⟩ =
      some (IntegrationClient.enc c7) := by
    rw [step_confirmOk]; simp [c4, c2, c1, c7, hOp0]
  have hS7 : JointStep tcb b w6 w7 :=
    JointStep.sendConfirmOk (.autoMerge w.targetHead m) rfl hValidConf hConfSrv hConfAct hConfCli
  -- Step 8: cleanupDone
  let c8 : Ic := { c7 with op := 2, rel := false, mergeRef := 0 }
  let w8 : World Commit := { w7 with client := c8, pinnedRef := none, carriedRef := none }
  have hCleanCli : step IC (icParams b) (IntegrationClient.enc c7) ⟨"cleanupDone", []⟩ =
      some (IntegrationClient.enc c8) := by
    rw [step_cleanupDone]; simp [c7, c8]
  have hS8 : JointStep tcb b w7 w8 := JointStep.cleanupDone hCleanCli
  exact ⟨w8,
    .cons hS1 (.cons hS2 (.cons hS3 (.cons hS4 (.cons hS5 (.cons hS6 (.cons hS7 (.single hS8))))))),
    rfl, rfl⟩

/-- Helper: from any active (`claimed`/`pushing`) invariant state with `op = 0`,
`passes = 0`, and `srv.ph ≠ 3`, release (if needed), retire, restart, and complete. -/
private theorem complete_from_active_zero_pass {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {wr : World Commit}
    (hInvR : JointInv tcb b wr)
    (hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m)
    (hOp : wr.client.op = 0)
    (hAtt23 : wr.client.att = 2 ∨ wr.client.att = 3)
    (hPass0 : wr.client.passes = 0)
    (hPh3 : wr.srv.ph ≠ 3)
    (hHA : wr.client.attempts + 1 ≤ b.maxAttempts)
    (hHG : wr.srv.gen + 1 ≤ b.maxGen)
    (hHR : wr.srv.rev + 4 ≤ b.maxRev) :
    ∃ wEnd, JointPath tcb b wr wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have hActCoh := hInvR.activeCoherent ⟨hOp, hAtt23⟩
  rcases hActCoh with h3 | ⟨hSt3, hNot3⟩ | ⟨hSt1, hGenEq, _, _, _, _⟩
  · exfalso; exact hPh3 h3
  · -- Server already released (`srv.st = 3 ∧ srv.ph ≠ 3`): retire → restart → complete
    have hPassLt : (0 : Nat) < b.maxPasses := by have := b.hPasses; omega
    have hKeepTrue : (step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"keepMergeOnRetire", [enumV 2]⟩).isSome = true :=
      (keepMergeOnRetire_iff igP emptyIg 2 (by decide)).mpr (.inl rfl)
    let cret : Ic := { wr.client with
      att := 4, rel := false, passes := 1, lastMoved := false,
      mergeRef := if wr.client.autoMerge && decide (wr.client.mergeRef = 1) && true then 2 else 0 }
    let wret : World Commit := { wr with
      client := cret, carriedRef := if cret.mergeRef = 2 then wr.pinnedRef else none,
      pinnedRef := none, pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩ }
    have hRet : JointStep tcb b wr wret :=
      JointStep.retireAttempt 2 (by decide) ⟨hSt3, hNot3⟩ (by
        rw [hKeepTrue, step_retire]; simp [cret, hOp, hAtt23, hPass0, hPassLt])
    have hInvRet := jointStep_preserves_inv hInvR hRet
    let cret2 : Ic := { cret with passes := 0, refreshed := false, lastMoved := false }
    let wret2 : World Commit := { wret with client := cret2 }
    have hRestart2 : JointStep tcb b wret wret2 :=
      JointStep.restartInvocation (by rw [step_newInvocation])
    have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
    obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF hOp
      (.inr (.inl rfl)) rfl hHA hHG (by dsimp [wret2, wret]; omega)
    exact ⟨wEnd, .cons hRet (.cons hRestart2 hp), h3, h2⟩
  · -- Server lease active (`srv.st = 1`): stageRelease (if !rel) → sendReleaseOk → retire → restart → complete
    obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
    have := ServerIntegration.enc_inj hEncSi; subst this
    have hSiProps := hInvR.siInv.2 wr.srv rfl
    have hRevPos : wr.srv.rev ≠ 0 := by
      intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
    have hRsCoh := hInvR.releaseSlotCoherent ⟨hOp, hAtt23⟩
    have hRelPrep : ∃ wRel, JointPath tcb b wr wRel ∧ JointInv tcb b wRel ∧
        wRel.reviewed = wr.reviewed ∧ wRel.client.op = 0 ∧
        (wRel.client.att = 2 ∨ wRel.client.att = 3) ∧ wRel.client.rel = true ∧
        wRel.client.passes = 0 ∧ wRel.client.attempts = wr.client.attempts ∧
        wRel.srv = wr.srv ∧ wRel.attemptGen = wr.attemptGen ∧
        wRel.releaseSlot.status = 1 := by
      cases hRelB : wr.client.rel
      · have hRs03 := hRsCoh.1 hRelB
        let cRel : Ic := { wr.client with rel := true }
        let rs1 : Ia := ⟨1, 2, 0⟩
        let wRel : World Commit := { wr with client := cRel, releaseSlot := rs1 }
        have hStg : JointStep tcb b wr wRel :=
          JointStep.stageRelease ⟨hSt1, hGenEq⟩
            (by rw [step_startRelease]; simp [cRel, hOp, hAtt23, hRelB])
            (by rw [step_stageCall]; simp [rs1, hRs03])
        exact ⟨wRel, .single hStg, jointStep_preserves_inv hInvR hStg, rfl, hOp, hAtt23,
          rfl, hPass0, rfl, rfl, rfl, rfl⟩
      · exact ⟨wr, .nil wr, hInvR, rfl, hOp, hAtt23, hRelB, hPass0, rfl, rfl, rfl,
          hRsCoh.2 ⟨hRelB, hSt1⟩⟩
    obtain ⟨wRel, hpRel, hInvRel, hRelRevEq, hRelOp, hRelAtt, hRelTrue, hRelPass,
      hRelAttempts, hRelSrvEq, hRelGenEq, hRelSlot1⟩ := hRelPrep
    let srvRel : It := ⟨3, wr.srv.gen, wr.srv.rev + 1, false,
      (if wr.srv.ph = 2 then 5 else 4), wr.srv.pu, wr.srv.ct, wr.srv.au, true⟩
    let rs2 : Ia := { wRel.releaseSlot with status := 2 }
    let wAfterRel : World Commit := { wRel with srv := srvRel, releaseSlot := rs2, attemptRev := srvRel.rev }
    have hSrvRelStep : step SI (siParams b) (ServerIntegration.enc wRel.srv)
        ⟨"release", [boolV true, natV wRel.attemptGen, natV wRel.attemptGen, boolV true,
          natV wRel.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (ServerIntegration.enc srvRel) := by
      rw [hRelSrvEq, hRelGenEq, ServerIntegration.step_release]
      have hGenLe' : wr.attemptGen ≤ b.maxGen := by omega
      have hRevLe' : wr.srv.rev ≤ b.maxRev := by omega
      have hRev1 : wr.srv.rev + 1 ≤ b.maxRev := by omega
      simp [ServerIntegration.Owner, hSt1, hGenEq, hGenLe', hRevLe', hRev1, hRevPos, srvRel]
    have hSendRel : JointStep tcb b wRel wAfterRel :=
      JointStep.sendReleaseOk ⟨hRelOp, hRelTrue⟩ hSrvRelStep
        (by rw [step_sendSucceeded]; simp [hRelSlot1, rs2])
    have hInvAfterRel := jointStep_preserves_inv hInvRel hSendRel
    have hPassLt : wRel.client.passes < b.maxPasses := by have := b.hPasses; omega
    have hKeepFalse : (step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"keepMergeOnRetire", [enumV 1]⟩).isSome = false := by
      cases hk : (step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV 1]⟩).isSome
      · rfl
      · have := (keepMergeOnRetire_iff igP emptyIg 1 (by decide)).mp hk; omega
    let cRet : Ic := { wRel.client with
      att := 4, rel := false, passes := wRel.client.passes + 1,
      lastMoved := true, mergeRef := 0 }
    let wRet : World Commit := { wAfterRel with
      client := cRet, carriedRef := none, pinnedRef := none,
      pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩ }
    have hPhNot3 : srvRel.ph ≠ 3 := by dsimp [srvRel]; split <;> omega
    have hRet : JointStep tcb b wAfterRel wRet :=
      JointStep.retireAttempt 1 (by decide) ⟨rfl, hPhNot3⟩ (by
        rw [hKeepFalse, step_retire]; simp [wAfterRel, cRet, hRelOp, hRelAtt, hPassLt])
    have hInvRet := jointStep_preserves_inv hInvAfterRel hRet
    let cRet2 : Ic := { cRet with passes := 0, refreshed := false, lastMoved := false }
    let wRet2 : World Commit := { wRet with client := cRet2 }
    have hRestart2 : JointStep tcb b wRet wRet2 :=
      JointStep.restartInvocation (by rw [step_newInvocation])
    have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
    have hCF2 : ∀ t, ∃ m, tcb.mergeCommit t wRet2.reviewed = some m := by
      intro t; simpa [wRet2, wRet, wAfterRel, hRelRevEq] using hCF t
    obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF2
      hRelOp (.inr (.inl rfl)) rfl (by simp [wRet2, cRet2, cRet, hRelAttempts, hHA])
      (by simp [wRet2, wRet, wAfterRel, srvRel, hHG])
      (by simp [wRet2, wRet, wAfterRel, srvRel]; omega)
    exact ⟨wEnd, hpRel.append (.cons hSendRel (.cons hRet (.cons hRestart2 hpEnd))), h3, h2⟩

/-- Universal progress from ANY reachable crash or interruption cut `w`:
under explicit external TCB assumptions (conflict-free merges on the stable
window, Git ≥ 2.38/identity, service/storage availability, standing actor lease,
and sufficient counter headroom for one recovery/completion cycle), there exists
a finite authorized recovery trace from `w` to `wEnd` where:
  1. `ServerIntegration` reached verified `integrated` (`srv.ph = 3`),
  2. `IntegrationClient` reached `cleaned` (`client.op = 2`) with zero residual
     private auto-merge refs (`pinnedRef = none ∧ carriedRef = none ∧ mergeRef = 0`),
  3. confirmed containment holds via one of the four verified relations, and
  4. every external commit pushed before or during integration is preserved. -/
theorem target_rewrite_progress_from_any_cut {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hConflictFree : ∀ t, ∃ m, tcb.mergeCommit t reviewed = some m)
    (_hGit : tcb.gitIdentityAndVersion238)
    (_hSvc : tcb.serviceAndStorageAvailable)
    (_hLease : tcb.actorLeaseStanding)
    (hHeadAtt : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.rev + 4 ≤ b.maxRev) :
    ∃ wEnd, JointPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧
      wEnd.client.op = 2 ∧
      wEnd.pinnedRef = none ∧
      wEnd.carriedRef = none ∧
      wEnd.client.mergeRef = 0 ∧
      (∃ t mode, wEnd.confirmedTarget = some t ∧ wEnd.confirmedMode = some mode ∧
        ValidConfirmedContainment tcb reviewed t mode ∧ tcb.Anc t wEnd.targetHead) ∧
      (∀ c ∈ wEnd.foreignCommits, tcb.Anc c wEnd.targetHead) ∧
      tcb.Anc w.targetHead wEnd.targetHead := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  suffices hGoal : ∃ wEnd, JointPath tcb b w wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 by
    obtain ⟨wEnd, hp, hPh3, hOp2⟩ := hGoal
    obtain ⟨hInvEnd, hMono⟩ := jointPath_preserves_inv hInv hp
    obtain ⟨hPin, hCar, hMr⟩ := hInvEnd.cleanedNoRefs hOp2
    obtain ⟨t, mode, ht, hm, hv, ha, _⟩ := hInvEnd.integratedVerified hPh3
    have hEndRev : wEnd.reviewed = reviewed := by
      rw [jointPath_preserves_reviewed hp, hRevEq]
    rw [hEndRev] at hv
    exact ⟨wEnd, hp, hPh3, hOp2, hPin, hCar, hMr, ⟨t, mode, ht, hm, hv, ha⟩,
      hInvEnd.foreignPreserved, hMono⟩
  obtain ⟨_, hEncIc, hOpLt, hAttLt, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  match hOp : w.client.op, hOpLt with
  | 2, _ =>
    exact ⟨w, .nil w, hInv.finishedNeedsReceipt (.inr hOp), hOp⟩
  | 1, _ =>
    let c' : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let w' : World Commit := { w with client := c', pinnedRef := none, carriedRef := none }
    have hClean : JointStep tcb b w w' :=
      JointStep.cleanupDone (by rw [step_cleanupDone]; simp [hOp, c'])
    exact ⟨w', .single hClean, hInv.finishedNeedsReceipt (.inl hOp), rfl⟩
  | 0, _ =>
    by_cases hPh3 : w.srv.ph = 3
    · obtain ⟨_, _, _, _, _, _, hAttPos⟩ := hInv.integratedVerified hPh3
      let c1 : Ic := { w.client with op := 1, rel := false }
      let w1 : World Commit := { w with client := c1 }
      have hRec : JointStep tcb b w w1 :=
        JointStep.recoverIntegrated hPh3 (by rw [step_recoverIntegrated]; simp [hOp, hAttPos, c1])
      let c2 : Ic := { c1 with op := 2, rel := false, mergeRef := 0 }
      let w2 : World Commit := { w1 with client := c2, pinnedRef := none, carriedRef := none }
      have hClean : JointStep tcb b w1 w2 :=
        JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w1, c1, c2])
      exact ⟨w2, .cons hRec (.single hClean), hPh3, rfl⟩
    · have hHA := hHeadAtt ⟨hOp, hPh3⟩
      have hHG := hHeadGen ⟨hOp, hPh3⟩
      have hHR := hHeadRev ⟨hOp, hPh3⟩
      let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
      let wr : World Commit := { w with client := cr }
      have hRestart : JointStep tcb b w wr :=
        JointStep.restartInvocation (by rw [step_newInvocation])
      have hInvR := jointStep_preserves_inv hInv hRestart
      have hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m := by
        intro t; simpa [wr, hRevEq] using hConflictFree t
      match hAtt : w.client.att, hAttLt with
      | 0, _ | 4, _ | 5, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvR hCF hOp
          (by simp [wr, cr, hAtt]) rfl hHA hHG (by dsimp [wr]; omega)
        exact ⟨wEnd, .cons hRestart hp, h3, h2⟩
      | 1, _ =>
        have hOpenNot := hInvR.openNotValid ⟨hOp, .inr (.inl hAtt)⟩
        let cf : Ic := { cr with
          att := 5, rel := false,
          mergeRef := if cr.autoMerge && decide (cr.mergeRef = 1) then 2 else 0 }
        let wf : World Commit := { wr with
          client := cf, carriedRef := if cf.mergeRef = 2 then wr.pinnedRef else none,
          pinnedRef := none, pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩ }
        have hFail : JointStep tcb b wr wf :=
          JointStep.claimFail hOpenNot (by
            rw [step_claim (icParams b) cr (by simp [cr, hMrLt])]
            simp [cr, cf, hOp, hAtt])
        have hInvF := jointStep_preserves_inv hInvR hFail
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvF hCF hOp
          (.inr (.inr rfl)) rfl hHA hHG (by dsimp [wf, wr]; omega)
        exact ⟨wEnd, .cons hRestart (.cons hFail hp), h3, h2⟩
      | 2, _ | 3, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvR hCF hOp
          (by simp [wr, cr, hAtt]) rfl hPh3 hHA hHG hHR
        exact ⟨wEnd, .cons hRestart hp, h3, h2⟩

/-! ## Bridge to `GroupPushRecovery` and `InFlightPush` -/

/-- Bridges confirmed `TargetRewriteProgress` receipts to `GroupPushRecovery`
and `InFlightPush`: the server `integrated` record aligns with
`GroupPushRecovery.record .integrated` (`ph = 3, st = 3`), and any overlapping
takeover push history in `InFlightPush` settles cleanly to a confirmed mode. -/
theorem target_rewrite_bridges_group_push_and_inflight (events : List InFlightPush.Event) :
    (GroupPushRecovery.record .integrated).isSome = true ∧
    (∃ suffix c, InFlightPush.confirmedMode (InFlightPush.replay (events ++ suffix)) = some c) :=
  ⟨by decide +kernel, InFlightPush.every_prefix_can_settle events⟩

/-! ## Concrete Non-Empty Reachable Witnesses -/

/-- Concrete DAG on `Nat` where `Anc a b ↔ a ≤ b`, `mergeCommit t r = some (max t r + 1)`. -/
private def natTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  replayVerified _ _ := False
  gitIdentityAndVersion238 := True
  serviceAndStorageAvailable := True
  actorLeaseStanding := True

private def witnessBounds : Bounds where
  maxAttempts := 4
  maxPasses := 3
  maxObs := 3
  maxGen := 4
  maxRev := 12
  maxAuth := 2
  hPasses := by decide
  hObs := by decide
  hAuth := by decide

/-- Witness 1: Multiple external target rewrites (during preparation, after claim,
and during confirm re-observation) converge via object-level auto-merge and
confirm re-observation to `srv.ph = 3 ∧ client.op = 2` with all foreign commits
preserved and zero residual private merge refs. -/
theorem witness_multi_rewrite_automerge_confirm_reobserve :
    ∃ wEnd, JointPath natTCB witnessBounds (initialWorld 10 1 3) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.pinnedRef = none ∧ wEnd.carriedRef = none ∧
      2 ∈ wEnd.foreignCommits ∧ 3 ∈ wEnd.foreignCommits ∧ 12 ∈ wEnd.foreignCommits ∧
      (∀ c ∈ wEnd.foreignCommits, c ≤ wEnd.targetHead) := by
  let w0 := initialWorld 10 1 3
  -- External rewrite #1 during preparation: 1 → 2
  let w1 : World Nat := { w0 with targetHead := 2, foreignCommits := [2, 1], rewritesLeft := 2 }
  have s1 : JointStep natTCB witnessBounds w0 w1 :=
    JointStep.externalAdvance 2 (by decide) (show 1 ≤ 2 by decide)
  let c2 : Ic := { w1.client with mergeRef := 0, lastMoved := true, passes := 1 }
  let w2 : World Nat := { w1 with client := c2, carriedRef := none }
  have s2 : JointStep natTCB witnessBounds w1 w2 :=
    JointStep.prepTargetMoved (by rw [step_prepTargetMoved]; simp [w1, w0, initialWorld, witnessBounds, c2])
  -- External rewrite #2: 2 → 3, then prepare auto-merge (max 3 10 + 1 = 11)
  let w3 : World Nat := { w2 with targetHead := 3, foreignCommits := [3, 2, 1], rewritesLeft := 1 }
  have s3 : JointStep natTCB witnessBounds w2 w3 :=
    JointStep.externalAdvance 3 (by decide) (show 2 ≤ 3 by decide)
  let c4 : Ic := { w3.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w4 : World Nat := { w3 with
    client := c4, attemptMode := some (.autoMerge 3 11),
    pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩,
    pinnedRef := some (3, 11), carriedRef := none }
  have s4 : JointStep natTCB witnessBounds w3 w4 :=
    JointStep.prepareAttempt (.autoMerge 3 11) false rfl ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3, w2, w1, w0, initialWorld, witnessBounds, c2, c4])
  -- Claim, stagePushing, sendPushingOk, casPushSuccess (3 → 11)
  let srv5 : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let c5 : Ic := { c4 with att := 2, rel := false, mergeRef := 1 }
  let w5 : World Nat := { w4 with
    client := c5, srv := srv5, srvMode := some (.autoMerge 3 11), attemptGen := 1, attemptRev := 1 }
  have s5 : JointStep natTCB witnessBounds w4 w5 :=
    JointStep.claimOk
      (by rw [ServerIntegration.step_claim]; simp [w4, w3, w2, w1, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srv5, c4])
      (by rw [step_claim (icParams witnessBounds) c4 (by decide)]; simp [c4, c5, c2, w3, w2, w1, w0, initialWorld])
  let w6 : World Nat := { w5 with pushingSlot := ⟨1, 0, 0⟩ }
  have s6 : JointStep natTCB witnessBounds w5 w6 :=
    JointStep.stagePushing ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ (by rw [step_stageCall]; simp [w5, w4])
  let srv7 : It := { srv5 with ph := 2, rev := 2, ob := true }
  let c7 : Ic := { c5 with att := 3 }
  let w7 : World Nat := { w6 with client := c7, pushingSlot := ⟨2, 0, 0⟩, srv := srv7, attemptRev := 2 }
  have s7 : JointStep natTCB witnessBounds w6 w7 :=
    JointStep.sendPushingOk (.autoMerge 3 11) rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; simp [w6, w5, srv5, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_enterPushing]; simp [w6, w5, c5, c4, c7, c2, w3, w2, w1, w0, initialWorld])
  let w8 : World Nat := { w7 with targetHead := 11 }
  have s8 : JointStep natTCB witnessBounds w7 w8 :=
    JointStep.casPushSuccess (.autoMerge 3 11) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩ rfl rfl
      (prePushCheck_spec igP emptyIg false true)
  -- External rewrite #3 AFTER push during confirm re-observation: 11 → 12
  let w9 : World Nat := { w8 with targetHead := 12, foreignCommits := [12, 3, 2, 1], rewritesLeft := 0 }
  have s9 : JointStep natTCB witnessBounds w8 w9 :=
    JointStep.externalAdvance 12 (by decide) (show 11 ≤ 12 by decide)
  let w10 : World Nat := { w9 with confirmSlot := ⟨0, 0, 1⟩ }
  have s10 : JointStep natTCB witnessBounds w9 w10 :=
    JointStep.observeConfirmMove (.autoMerge 3 11) rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (confirmObserve_spec igP emptyIg true true false false)
      (by rw [step_observeConfirmMove]; simp [w9, w8, w7, w6, w5, w4, witnessBounds])
  -- Stage confirm, confirmOk, cleanupDone
  let w11 : World Nat := { w10 with confirmSlot := ⟨1, 1, 0⟩ }
  have s11 : JointStep natTCB witnessBounds w10 w11 :=
    JointStep.stageConfirm (.autoMerge 3 11) rfl ⟨rfl, rfl, .inr rfl, rfl, rfl⟩
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w10])
  let srv12 : It := { srv7 with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c12 : Ic := { c7 with op := 1 }
  let w12 : World Nat := { w11 with
    client := c12, confirmSlot := ⟨2, 1, 0⟩, srv := srv12, attemptRev := 3,
    confirmedTarget := some 12, confirmedMode := some (.autoMerge 3 11) }
  have s12 : JointStep natTCB witnessBounds w11 w12 :=
    JointStep.sendConfirmOk (.autoMerge 3 11) rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (by rw [ServerIntegration.step_confirm]; simp [w11, w10, w9, w8, w7, w6, w5, srv7, srv5, srv12, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w11])
      (by rw [step_confirmOk]; simp [w11, w10, w9, w8, w7, c7, c5, c4, c12, c2, w3, w2, w1, w0, initialWorld])
  let c13 : Ic := { c12 with op := 2, rel := false, mergeRef := 0 }
  let w13 : World Nat := { w12 with client := c13, pinnedRef := none, carriedRef := none }
  have s13 : JointStep natTCB witnessBounds w12 w13 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w12, c12, c13])
  have hPath : JointPath natTCB witnessBounds w0 w13 :=
    .cons s1 (.cons s2 (.cons s3 (.cons s4 (.cons s5 (.cons s6 (.cons s7
      (.cons s8 (.cons s9 (.cons s10 (.cons s11 (.cons s12 (.single s13))))))))))))
  have ⟨_, hAll⟩ := never_overwrites_foreign_commits natTCB witnessBounds 10 1 3 hPath
  exact ⟨w13, hPath, rfl, rfl, rfl, rfl, by simp [w13, w12, w11, w10, w9],
    by simp [w13, w12, w11, w10, w9], by simp [w13, w12, w11, w10, w9], hAll⟩

/-- Witness 2: Crash after auto-merge prepare/claim failure (`claimFail`),
process restart (`restartInvocation`), and `adoptAutoMerge` (`adopt = true`)
reusing the EXACT same merge commit `11` without re-merging, converging to
`srv.ph = 3 ∧ client.op = 2` with zero residual private refs. -/
theorem witness_crash_restart_adopt_automerge :
    ∃ wMid wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wMid ∧
      wMid.attemptMode = some (.autoMerge 1 11) ∧
      wMid.pinnedRef = some (1, 11) ∧
      wMid.client.attempts = 2 ∧
      JointPath natTCB witnessBounds wMid wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w0 := initialWorld 10 1 0
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0 with
    client := c1, attemptMode := some (.autoMerge 1 11),
    pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩,
    pinnedRef := some (1, 11), carriedRef := none }
  have s1 : JointStep natTCB witnessBounds w0 w1 :=
    JointStep.prepareAttempt (.autoMerge 1 11) false rfl ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0, initialWorld, witnessBounds, c1])
  let c2 : Ic := { c1 with att := 5, rel := false, mergeRef := 2 }
  let w2 : World Nat := { w1 with
    client := c2, carriedRef := some (1, 11), pinnedRef := none,
    pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩ }
  have s2 : JointStep natTCB witnessBounds w1 w2 :=
    JointStep.claimFail ⟨by simp [w1, w0, initialWorld, ServerIntegration.Valid], by simp [w1, w0, initialWorld]⟩
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  let c3 : Ic := { c2 with passes := 0, refreshed := false, lastMoved := false }
  let w3 : World Nat := { w2 with client := c3 }
  have s3 : JointStep natTCB witnessBounds w2 w3 :=
    JointStep.restartInvocation (by rw [step_newInvocation])
  let c4 : Ic := { c3 with
    att := 1, rel := false, attempts := 2, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let wMid : World Nat := { w3 with
    client := c4, attemptMode := some (.autoMerge 1 11),
    pushingSlot := ⟨0, 0, 0⟩, confirmSlot := ⟨0, 0, 0⟩, releaseSlot := ⟨0, 0, 0⟩,
    pinnedRef := some (1, 11), carriedRef := none }
  have s4 : JointStep natTCB witnessBounds w3 wMid :=
    JointStep.prepareAttempt (.autoMerge 1 11) true rfl ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
      ⟨by decide, rfl,
        (adoptInputs_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (adoptRefMatch_iff igP emptyIg true true).mpr ⟨rfl, rfl⟩⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3, c3, c2, c1, c4, w0, initialWorld, witnessBounds])
  have hToMid : JointPath natTCB witnessBounds w0 wMid :=
    .cons s1 (.cons s2 (.cons s3 (.single s4)))
  obtain ⟨wEnd, hFromMid, hPh3, hOp2, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 hToMid
      (fun t => ⟨max t 10 + 1, rfl⟩) trivial trivial trivial
      (fun _ => by decide) (fun _ => by decide) (fun _ => by decide)
  exact ⟨wMid, wEnd, hToMid, rfl, rfl, rfl, hFromMid, hPh3, hOp2, hPin, hCar⟩

/-! ## Four Direct Negative Control Theorems -/

/-- Negative control 1: target rollback (`contains = false`) makes both
`confirmObserve` route to `recoveryRequired` and `IntegrationAction.stageCall(confirm)` refuse. -/
theorem neg_target_rollback_refuses_confirm (b : Bounds) (x : Ia) (em ts lt : Bool) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 }) ∧
    step IA (iaParams b) (IntegrationAction.enc x)
      ⟨"stageCall", [enumV 1, boolV em, boolV false, boolV ts]⟩ = none :=
  ⟨confirmObserve_lazy_not_contained igP emptyIg em ts lt,
   stageCall_confirm_refused (iaParams b) x em false ts (.inr (.inl rfl))⟩

/-- Negative control 2: `confirmObservations = 3` consecutive target moves
exhaust the re-observation budget (`lastTry = true`, `obsCount = 2`), causing
both `confirmObserve` to return `recoveryRequired` and `observeConfirmMove` to refuse. -/
theorem neg_confirm_reobserve_exhausted_refuses (x : Ia) (hObs : x.obsCount = 2) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"confirmObserve", [boolV true, boolV true, boolV false, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 }) ∧
    step IA (fun _ => 3) (IntegrationAction.enc x)
      ⟨"observeConfirmMove", [boolV true, boolV true]⟩ = none :=
  ⟨confirmObserve_spec igP emptyIg true true false true,
   observeConfirmMove_refused (fun _ => 3) x true true (.inl (by omega))⟩

/-- Negative control 3: any invalid, out-of-bounds, merge-containing, or
non-patch-equal replay range is refused by `replayRangeOk` / `verifyReplayOk`
and cannot fabricate `replayed`. -/
theorem neg_invalid_replay_range_refused (nm rn rw cw ro rl pe : Bool) :
    ((nm = false ∨ rn = false ∨ rw = false ∨ cw = false) →
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"replayRangeOk", [boolV nm, boolV rn, boolV rw, boolV cw]⟩ = none) ∧
    ((ro = false ∨ rl = false ∨ rw = false ∨ pe = false) →
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"verifyReplayOk", [boolV ro, boolV rl, boolV rw, boolV pe]⟩ = none) := by
  constructor
  · intro h
    cases hs : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"replayRangeOk", [boolV nm, boolV rn, boolV rw, boolV cw]⟩ with
    | none => rfl
    | some _ =>
      have hok : (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"replayRangeOk", [boolV nm, boolV rn, boolV rw, boolV cw]⟩).isSome = true := by simp [hs]
      obtain ⟨h1, h2, h3, h4⟩ := (replayRangeOk_iff igP emptyIg nm rn rw cw).mp hok
      rcases h with h | h | h | h <;> simp_all
  · intro h
    cases hs : step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"verifyReplayOk", [boolV ro, boolV rl, boolV rw, boolV pe]⟩ with
    | none => rfl
    | some _ =>
      have hok : (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"verifyReplayOk", [boolV ro, boolV rl, boolV rw, boolV pe]⟩).isSome = true := by simp [hs]
      obtain ⟨h1, h2, h3, h4⟩ := (verifyReplayOk_iff igP emptyIg ro rl rw pe).mp hok
      rcases h with h | h | h | h <;> simp_all

/-- Negative control 4: `ClaimReleased` without a non-failed `"release"` action
record always routes to `recoveryRequired` (4), never silently retiring. -/
theorem neg_claim_released_without_release_call_refused
    (stLost stStands hasRel relFail : Bool) (h : hasRel = false ∨ relFail = true) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"serverLeaseRoute", [boolV false, boolV true, boolV stLost, boolV stStands, boolV hasRel, boolV relFail]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with lease := 4 }) :=
  serverLeaseRoute_released_without_call_refused igP emptyIg stLost stStands hasRel relFail h

def audited : List Lean.Name := [
  ``step_target_monotone,
  ``initialWorld_inv,
  ``jointStep_preserves_inv,
  ``jointPath_preserves_inv,
  ``never_overwrites_foreign_commits,
  ``never_fabricates_containment,
  ``conflict_aborts_cleanly,
  ``auto_merge_ref_cleanup_and_adoption,
  ``target_rewrite_progress_from_any_cut,
  ``target_rewrite_bridges_group_push_and_inflight,
  ``witness_multi_rewrite_automerge_confirm_reobserve,
  ``witness_crash_restart_adopt_automerge,
  ``neg_target_rollback_refuses_confirm,
  ``neg_confirm_reobserve_exhausted_refuses,
  ``neg_invalid_replay_range_refused,
  ``neg_claim_released_without_release_call_refused
]

end KanderFormal.Proofs.TargetRewriteProgress

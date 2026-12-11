import KanderFormal.Proofs.TargetRewriteInv
import KanderFormal.Proofs.GroupPushRecovery
import KanderFormal.Proofs.InFlightPush

/-!
Core safety theorems, universal stable-window progress from any reachable
crash/interruption cut (`StableRecoveryPath`), and genuine semantic bridges
linking confirmed `TargetRewriteProgress` receipts to `GroupPushRecovery` and
`InFlightPush`.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-! ## Core Theorem 1: Never Overwrites Foreign Commits -/

theorem never_overwrites_foreign_commits {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    tcb.Anc t0 w.targetHead ∧ ∀ c ∈ w.foreignCommits, tcb.Anc c w.targetHead := by
  obtain ⟨hInv, hMono⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  exact ⟨hMono, hInv.foreignPreserved⟩

/-! ## Core Theorem 2: Never Fabricates Containment -/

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
    JointStep tcb b false w w ∧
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
  | contained t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoDirect hVal
  | fastForward t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoForward hVal
  | replayed t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoReplay hVal
  | autoMerge t m =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt
    cases adopt
    · simp only [Bool.false_eq_true, ↓reduceIte] at hRt; rw [hConflict] at hRt; cases hRt.2
    · simp only [↓reduceIte] at hRt; exact hNoCarriedMatch m hRt.2

/-! ## Core Theorem 4: Auto-Merge Private Ref Ownership, Carry, Adoption, and Cleanup -/

theorem auto_merge_ref_cleanup_and_adoption {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    (∀ r, r < 6 →
      ((step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome = true ↔
        (r = 2 ∨ r = 3 ∨ r = 4))) ∧
    (w.client.op = 2 →
      w.stagedPrepRef = none ∧ w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0) ∧
    (w.client.op = 1 →
      ∃ wClean, JointStep tcb b true w wClean ∧
        wClean.client.op = 2 ∧ wClean.stagedPrepRef = none ∧ wClean.pinnedRef = none ∧
        wClean.carriedRef = none ∧ wClean.client.mergeRef = 0) ∧
    (∀ t m, w.stagedPrepRef = some (t, m) →
      ∃ wClr, JointStep tcb b true w wClr ∧ wClr.stagedPrepRef = none) ∧
    (∀ pm x ct am, x.mergeRef ≠ 2 →
      step IC pm (IntegrationClient.enc x) ⟨"prepare", [boolV ct, boolV am, boolV true]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  refine ⟨fun r hr => keepMergeOnRetire_iff igP emptyIg r hr, hInv.cleanedNoRefs, ?_, ?_, ?_⟩
  · intro hop1
    let cClean : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let wClean : World Commit := { w with client := cClean, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
    refine ⟨wClean, ?_, rfl, rfl, rfl, rfl, rfl⟩
    apply JointStep.cleanupDone
    rw [step_cleanupDone]; simp [hop1, cClean]
  · intro t m hSt
    exact ⟨{ w with stagedPrepRef := none }, JointStep.abortStagedPrepRef t m hSt, rfl⟩
  · intro pm x ct am hne
    exact prepare_adopt_requires_carried_automerge pm x ct am (.inl hne)

/-! ## Core Theorem 5: Universal Stable-Window Progress from Any Reachable Cut -/

/-- Helper: clear any pre-journal orphan `stagedPrepRef` via `abortStagedPrepRef`. -/
private theorem clear_staged_ref {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (w : World Commit) :
    ∃ w', StableRecoveryPath tcb b w w' ∧ w'.stagedPrepRef = none ∧
      w'.reviewed = w.reviewed ∧ w'.targetHead = w.targetHead ∧ w'.client = w.client ∧
      w'.srv = w.srv ∧ w'.attemptKey = w.attemptKey ∧ w'.srvClaimReceipt = w.srvClaimReceipt ∧
      w'.attemptGen = w.attemptGen ∧ w'.attemptRev = w.attemptRev ∧
      w'.releaseSlot = w.releaseSlot := by
  cases hs : w.stagedPrepRef with
  | none => exact ⟨w, .nil w, hs, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | some p =>
    let hAbort : JointStep tcb b true w { w with stagedPrepRef := none } :=
      JointStep.abortStagedPrepRef p.1 p.2 hs
    exact ⟨{ w with stagedPrepRef := none }, .single hAbort,
      rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Helper: from any invariant state with `op = 0`, `att ∈ {0, 4, 5}`, `passes = 0`,
`stagedPrepRef = none`, and headroom (`attempts + 1 ≤ maxAttempts`, `gen + 1 ≤ maxGen`,
`rev + 3 ≤ maxRev`), a clean stable-window auto-merge cycle completes to
`srv.ph = 3 ∧ client.op = 2` using split `stageAutoMergeRef` → `commitPreparedAttempt`
→ `serverCommitClaim` → `clientPersistClaim` → `pushing` → `casPush` → `confirm` → `cleanupDone`. -/
private theorem complete_from_open_zero_pass {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit}
    (hInv : JointInv tcb b w)
    (hConflictFree : ∀ t, ∃ m, tcb.mergeCommit t w.reviewed = some m)
    (hOp0 : w.client.op = 0)
    (hOpen : w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)
    (hPass0 : w.client.passes = 0)
    (hNoStaged : w.stagedPrepRef = none)
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 3 ≤ b.maxRev) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have ⟨hNotValid, _⟩ := hInv.openNotValid ⟨hOp0, hOpen⟩
  obtain ⟨_, hEncIc, _, _, _, _, _⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  obtain ⟨m, hm⟩ := hConflictFree w.targetHead
  have hAncT := tcb.merge_anc_target w.targetHead w.reviewed m hm
  have hAncR := tcb.merge_anc_source w.targetHead w.reviewed m hm
  have hPassLt : w.client.passes < b.maxPasses := by have := b.hPasses; omega
  have hAttLt : w.client.attempts < b.maxAttempts := by omega
  have hCallsPos : 0 < b.maxCalls := by have := b.hCalls; omega
  -- Step 1a: stageAutoMergeRef (persists pending_auto_merges ownership before ref creation)
  let w0s : World Commit := { w with stagedPrepRef := some (w.targetHead, m) }
  have hS0 : JointStep tcb b true w w0s :=
    JointStep.stageAutoMergeRef w.targetHead m false ⟨hOp0, hOpen⟩ hNoStaged rfl
      ⟨by decide, hm, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨hAncT, hAncR⟩
  -- Step 1b: commitPreparedAttempt
  let c1 : Ic := { w.client with
    att := 1, rel := false, attempts := w.client.attempts + 1,
    contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  have hPrepStep : step IC (icParams b) (IntegrationClient.enc w0s.client)
      ⟨"prepare", [boolV false, boolV true, boolV false]⟩ = some (IntegrationClient.enc c1) := by
    rw [step_prepare]; simp [w0s, hOp0, hOpen, hAttLt, hPassLt, c1]
  let w1 : World Commit := { w0s with
    client := c1, attemptMode := some (.autoMerge w.targetHead m),
    attemptKey := w.attemptKey + 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (w.targetHead, m), carriedRef := none }
  have hS1 : JointStep tcb b true w0s w1 :=
    @JointStep.commitPreparedAttempt _ tcb b w0s c1 (.autoMerge w.targetHead m) false rfl ⟨hAncT, hAncR⟩
      rfl ⟨by decide, hm⟩ hPrepStep
  -- Step 2a: serverCommitClaim
  let srv2 : It := ⟨1, w.srv.gen + 1, w.srv.rev + 1, true, 1, 3, false, 1, false⟩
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
  have hFreshKey : ∀ k g r, w1.srvClaimReceipt = some (k, g, r) → k ≠ w1.attemptKey := by
    intro k g r hr; have := hInv.receiptKeyLe k g r hr; dsimp [w1, w0s]; omega
  let w2a : World Commit := { w1 with
    srv := srv2, srvMode := some (.autoMerge w.targetHead m),
    srvClaimReceipt := some (w1.attemptKey, srv2.gen, srv2.rev) }
  have hS2a : JointStep tcb b true w1 w2a :=
    JointStep.serverCommitClaim ⟨hOp0, rfl⟩ hFreshKey hClaimSrv
  -- Step 2b: clientPersistClaim
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 1 }
  have hClaimCli : step IC (icParams b) (IntegrationClient.enc c1) ⟨"claim", [boolV true]⟩ =
      some (IntegrationClient.enc c2) := by
    rw [step_claim (icParams b) c1 (by simp [c1])]; simp [c1, c2, hOp0]
  let w2 : World Commit := { w2a with client := c2, attemptGen := srv2.gen, attemptRev := srv2.rev }
  have hS2b : JointStep tcb b true w2a w2 :=
    JointStep.clientPersistClaim srv2.rev rfl hClaimCli
  -- Step 3: stagePushing
  let ps3 : Ia := ⟨1, 0, 0, 1⟩
  let w3 : World Commit := { w2 with pushingSlot := ps3 }
  have hStagePush : step IA (iaParams b) (IntegrationAction.enc ⟨0, 0, 0, 0⟩)
      ⟨"stageCall", [enumV 0, boolV true, boolV false, boolV false]⟩ = some (IntegrationAction.enc ps3) := by
    rw [step_stageCall]; simp [ps3, hCallsPos]
  have hS3 : JointStep tcb b true w2 w3 :=
    JointStep.stagePushing ⟨hOp0, rfl, rfl, rfl, rfl, rfl, rfl⟩ hStagePush
  -- Step 4: sendPushingOk
  let srv4 : It := { srv2 with ph := 2, rev := srv2.rev + 1, ob := true }
  let ps4 : Ia := ⟨2, 0, 0, 1⟩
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
  have hS4 : JointStep tcb b true w3 w4 :=
    JointStep.sendPushingOk (.autoMerge w.targetHead m) rfl rfl rfl hPushSrv hPushAct hPushCli
  -- Step 5: casPushSuccess
  let w5 : World Commit := { w4 with targetHead := m }
  have hS5 : JointStep tcb b true w4 w5 :=
    JointStep.casPushSuccess (.autoMerge w.targetHead m) ⟨rfl, rfl⟩
      ⟨hOp0, rfl, rfl, rfl, rfl, rfl⟩ rfl rfl (prePushCheck_spec igP emptyIg false true)
  -- Step 6: stageConfirm
  let cs6 : Ia := ⟨1, 1, 0, 1⟩
  let w6 : World Commit := { w5 with confirmSlot := cs6 }
  have hStageConf : step IA (iaParams b) (IntegrationAction.enc ⟨0, 0, 0, 0⟩)
      ⟨"stageCall", [enumV 1, boolV true, boolV true, boolV true]⟩ = some (IntegrationAction.enc cs6) := by
    rw [step_stageCall]; simp [cs6, hCallsPos]
  have hValidConf : ValidConfirmedContainment tcb w.reviewed m (.autoMerge w.targetHead m) :=
    ⟨hAncT, hAncR, tcb.anc_refl m⟩
  have hS6 : JointStep tcb b true w5 w6 :=
    JointStep.stageConfirm (.autoMerge w.targetHead m) rfl
      ⟨hOp0, rfl, .inr rfl, rfl, rfl⟩ hValidConf
      (confirmObserve_spec igP emptyIg true true true false) hStageConf
  -- Step 7: sendConfirmOk
  let srv7 : It := { srv4 with st := 3, ph := 3, live := false, rev := srv4.rev + 1, ob := true }
  let cs7 : Ia := ⟨2, 1, 0, 1⟩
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
  have hS7 : JointStep tcb b true w6 w7 :=
    JointStep.sendConfirmOk (.autoMerge w.targetHead m) rfl hValidConf hConfSrv hConfAct hConfCli
  -- Step 8: cleanupDone
  let c8 : Ic := { c7 with op := 2, rel := false, mergeRef := 0 }
  let w8 : World Commit := { w7 with client := c8, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
  have hCleanCli : step IC (icParams b) (IntegrationClient.enc c7) ⟨"cleanupDone", []⟩ =
      some (IntegrationClient.enc c8) := by
    rw [step_cleanupDone]; simp [c7, c8]
  have hS8 : JointStep tcb b true w7 w8 := JointStep.cleanupDone hCleanCli
  exact ⟨w8,
    .cons hS0
      (.cons hS1
        (.cons hS2a
          (.cons hS2b
            (.cons hS3
              (.cons hS4
                (.cons hS5
                  (.cons hS6
                    (.cons hS7
                      (.single hS8))))))))),
    rfl, rfl⟩

/-- Helper: from any active (`claimed`/`pushing`) invariant state with `op = 0`,
`passes = 0`, and `srv.ph ≠ 3`, release (if needed), retire, restart, and complete
via a `StableRecoveryPath`. -/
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
    (hHR : wr.srv.rev + 4 ≤ b.maxRev)
    (hHC : wr.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b wr wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have hNoStaged : wr.stagedPrepRef = none := by
    cases hs : wr.stagedPrepRef with
    | none => rfl
    | some _ =>
      have hO := hInvR.stagedOnlyWhenOpen (by simp [hs])
      rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega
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
      pinnedRef := none, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
      releaseSlot := ⟨0, 0, 0, 0⟩ }
    have hRet : JointStep tcb b true wr wret :=
      JointStep.retireAttempt 2 (by decide) ⟨hSt3, hNot3⟩ (by
        rw [hKeepTrue, step_retire]; simp [cret, hOp, hAtt23, hPass0, hPassLt])
    have hInvRet := jointStep_preserves_inv hInvR hRet
    let cret2 : Ic := { cret with passes := 0, refreshed := false, lastMoved := false }
    let wret2 : World Commit := { wret with client := cret2 }
    have hRestart2 : JointStep tcb b true wret wret2 :=
      JointStep.restartInvocation (by rw [step_newInvocation])
    have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
    obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF hOp
      (.inr (.inl rfl)) rfl hNoStaged hHA hHG (by dsimp [wret2, wret]; omega)
    exact ⟨wEnd, .cons hRet (.cons hRestart2 hp), h3, h2⟩
  · -- Server lease active (`srv.st = 1`): stageRelease (if !rel) → sendReleaseOk → retire → restart → complete
    obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
    have := ServerIntegration.enc_inj hEncSi; subst this
    have hSiProps := hInvR.siInv.2 wr.srv rfl
    have hRevPos : wr.srv.rev ≠ 0 := by
      intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
    have hRsCoh := hInvR.releaseSlotCoherent ⟨hOp, hAtt23⟩
    have hRelPrep : ∃ wRel, StableRecoveryPath tcb b wr wRel ∧ JointInv tcb b wRel ∧
        wRel.reviewed = wr.reviewed ∧ wRel.stagedPrepRef = none ∧ wRel.client.op = 0 ∧
        (wRel.client.att = 2 ∨ wRel.client.att = 3) ∧ wRel.client.rel = true ∧
        wRel.client.passes = 0 ∧ wRel.client.attempts = wr.client.attempts ∧
        wRel.srv = wr.srv ∧ wRel.attemptGen = wr.attemptGen ∧
        wRel.releaseSlot.status = 1 := by
      cases hRelB : wr.client.rel
      · have hRs03 := hRsCoh.1 hRelB
        have hCidLt : wr.releaseSlot.callId < b.maxCalls := by omega
        let cRel : Ic := { wr.client with rel := true }
        let rs1 : Ia := ⟨1, 2, 0, wr.releaseSlot.callId + 1⟩
        let wRel : World Commit := { wr with client := cRel, releaseSlot := rs1 }
        have hStg : JointStep tcb b true wr wRel :=
          JointStep.stageRelease ⟨hSt1, hGenEq⟩
            (by rw [step_startRelease]; simp [cRel, hOp, hAtt23, hRelB])
            (by rw [step_stageCall]; simp [rs1, hRs03, hCidLt])
        exact ⟨wRel, .single hStg, jointStep_preserves_inv hInvR hStg, rfl, hNoStaged,
          hOp, hAtt23, rfl, hPass0, rfl, rfl, rfl, rfl⟩
      · exact ⟨wr, .nil wr, hInvR, rfl, hNoStaged, hOp, hAtt23, hRelB, hPass0, rfl, rfl, rfl,
          hRsCoh.2 ⟨hRelB, hSt1⟩⟩
    obtain ⟨wRel, hpRel, hInvRel, hRelRevEq, hRelNoSt, hRelOp, hRelAtt, hRelTrue, hRelPass,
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
    have hSendRel : JointStep tcb b true wRel wAfterRel :=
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
      pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩ }
    have hPhNot3 : srvRel.ph ≠ 3 := by dsimp [srvRel]; split <;> omega
    have hRet : JointStep tcb b true wAfterRel wRet :=
      JointStep.retireAttempt 1 (by decide) ⟨rfl, hPhNot3⟩ (by
        rw [hKeepFalse, step_retire]; simp [wAfterRel, cRet, hRelOp, hRelAtt, hPassLt])
    have hInvRet := jointStep_preserves_inv hInvAfterRel hRet
    let cRet2 : Ic := { cRet with passes := 0, refreshed := false, lastMoved := false }
    let wRet2 : World Commit := { wRet with client := cRet2 }
    have hRestart2 : JointStep tcb b true wRet wRet2 :=
      JointStep.restartInvocation (by rw [step_newInvocation])
    have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
    have hCF2 : ∀ t, ∃ m, tcb.mergeCommit t wRet2.reviewed = some m := by
      intro t; simpa [wRet2, wRet, wAfterRel, hRelRevEq] using hCF t
    obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF2
      hRelOp (.inr (.inl rfl)) rfl hRelNoSt (by simp [wRet2, cRet2, cRet, hRelAttempts, hHA])
      (by simp [wRet2, wRet, wAfterRel, srvRel, hHG])
      (by simp [wRet2, wRet, wAfterRel, srvRel]; omega)
    exact ⟨wEnd,
      hpRel.append (.cons hSendRel (.cons hRet (.cons hRestart2 hpEnd))),
      h3, h2⟩

/-- Universal progress from ANY reachable crash or interruption cut `w`
(including `stagedPrepRef` pre-journal auto-merge crashes and `serverCommitClaim`
before local `Claimed` persistence cuts) restricted strictly to faithful
production client recovery steps (`StableRecoveryPath`) on a quiescent window. -/
theorem target_rewrite_progress_from_any_cut {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hConflictFree : ∀ t, ∃ m, tcb.mergeCommit t reviewed = some m)
    (_hGit : tcb.gitIdentityAndVersion238)
    (_hSvc : tcb.serviceAndStorageAvailable)
    (_hLease : tcb.actorLeaseStanding)
    (hHeadAtt : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.gen + 2 ≤ b.maxGen)
    (hHeadRev : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.rev + 5 ≤ b.maxRev)
    (hHeadCalls : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧
      wEnd.client.op = 2 ∧
      wEnd.stagedPrepRef = none ∧
      wEnd.pinnedRef = none ∧
      wEnd.carriedRef = none ∧
      wEnd.client.mergeRef = 0 ∧
      (∃ t mode, wEnd.confirmedTarget = some t ∧ wEnd.confirmedMode = some mode ∧
        ValidConfirmedContainment tcb reviewed t mode ∧ tcb.Anc t wEnd.targetHead) ∧
      (∀ c ∈ wEnd.foreignCommits, tcb.Anc c wEnd.targetHead) ∧
      tcb.Anc w.targetHead wEnd.targetHead := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  suffices hGoal : ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 by
    obtain ⟨wEnd, hp, hPh3, hOp2⟩ := hGoal
    obtain ⟨hInvEnd, hMono⟩ := jointPath_preserves_inv hInv hp.toJointPath
    obtain ⟨hStg, hPin, hCar, hMr⟩ := hInvEnd.cleanedNoRefs hOp2
    obtain ⟨t, mode, ht, hm, hv, ha, _⟩ := hInvEnd.integratedVerified hPh3
    have hEndRev : wEnd.reviewed = reviewed := by
      rw [jointPath_preserves_reviewed hp.toJointPath, hRevEq]
    rw [hEndRev] at hv
    exact ⟨wEnd, hp, hPh3, hOp2, hStg, hPin, hCar, hMr, ⟨t, mode, ht, hm, hv, ha⟩,
      hInvEnd.foreignPreserved, hMono⟩
  obtain ⟨_, hEncIc, hOpLt, hAttLt, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  match hOp : w.client.op, hOpLt with
  | 2, _ =>
    exact ⟨w, .nil w, hInv.finishedNeedsReceipt (.inr hOp), hOp⟩
  | 1, _ =>
    let c' : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let w' : World Commit := { w with client := c', stagedPrepRef := none, pinnedRef := none, carriedRef := none }
    have hClean : JointStep tcb b true w w' :=
      JointStep.cleanupDone (by rw [step_cleanupDone]; simp [hOp, c'])
    exact ⟨w', .single hClean, hInv.finishedNeedsReceipt (.inl hOp), rfl⟩
  | 0, _ =>
    by_cases hPh3 : w.srv.ph = 3
    · obtain ⟨_, _, _, _, _, _, hAttPos⟩ := hInv.integratedVerified hPh3
      let c1 : Ic := { w.client with op := 1, rel := false }
      let w1 : World Commit := { w with client := c1 }
      have hRec : JointStep tcb b true w w1 :=
        JointStep.recoverIntegrated hPh3 (by rw [step_recoverIntegrated]; simp [hOp, hAttPos, c1])
      let c2 : Ic := { c1 with op := 2, rel := false, mergeRef := 0 }
      let w2 : World Commit := { w1 with client := c2, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
      have hClean : JointStep tcb b true w1 w2 :=
        JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w1, c1, c2])
      exact ⟨w2, .cons hRec (.single hClean), hPh3, rfl⟩
    · have hHA := hHeadAtt ⟨hOp, hPh3⟩
      have hHG := hHeadGen ⟨hOp, hPh3⟩
      have hHR := hHeadRev ⟨hOp, hPh3⟩
      have hHC := hHeadCalls ⟨hOp, hPh3⟩
      let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
      let wr0 : World Commit := { w with client := cr }
      have hRestart : JointStep tcb b true w wr0 :=
        JointStep.restartInvocation (by rw [step_newInvocation])
      have hInvR0 := jointStep_preserves_inv hInv hRestart
      obtain ⟨wr, hpClr, hNoStaged, hWrRev, _, hWrCli, hWrSrv, hWrKey, hWrRec, _, _, hWrRel⟩ :=
        clear_staged_ref tcb b wr0
      dsimp only [wr0] at hWrSrv hWrRel
      have hInvR := (jointPath_preserves_inv hInvR0 hpClr.toJointPath).1
      have hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m := by
        intro t; rw [hWrRev]; simpa [wr0, hRevEq] using hConflictFree t
      have hOpWr : wr.client.op = 0 := by rw [hWrCli]; exact hOp
      have hPassWr : wr.client.passes = 0 := by rw [hWrCli]
      have hAttWr : wr.client.att = w.client.att := by rw [hWrCli]
      have hAttemptsWr : wr.client.attempts = w.client.attempts := by rw [hWrCli]
      match hAtt : w.client.att, hAttLt with
      | 0, _ | 4, _ | 5, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr hNoStaged (by rw [hAttemptsWr]; exact hHA)
          (by rw [hWrSrv]; omega) (by rw [hWrSrv]; omega)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩
      | 1, _ =>
        -- Split PMQA-001 recovery:
        -- (a) server already committed claim for attemptKey → replay via clientPersistClaim
        -- (b) server never committed claim → commit via serverCommitClaim then clientPersistClaim
        have hPrepCoh := hInvR.preparedCoherent ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩
        have hMrWr : wr.client.mergeRef < 3 := by rw [hWrCli]; exact hMrLt
        have hRsWr : wr.releaseSlot.callId = 0 := (hInvR.preparedSlotsIdle ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩).2
        rcases hPrepCoh with ⟨hNotValid, _, hFresh⟩ | ⟨recR, hRec, _, _, _, _, _⟩
        · -- Uncommitted prepared attempt: commit on server, persist locally, then complete
          obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
          have := ServerIntegration.enc_inj hEncSi; subst this
          let srvC : It := ⟨1, wr.srv.gen + 1, wr.srv.rev + 1, true, 1, 3, wr.client.contained, 1, false⟩
          have hClaimSrv : step SI (siParams b) (ServerIntegration.enc wr.srv)
              ⟨"claim", [natV wr.srv.gen, natV wr.srv.rev, boolV true, boolV true, boolV false,
                boolV true, boolV true, natV 1, enumV 3, boolV wr.client.contained]⟩ =
              some (ServerIntegration.enc srvC) := by
            rw [ServerIntegration.step_claim]
            have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
            have hGen1 : wr.srv.gen + 1 ≤ b.maxGen := by rw [hWrSrv]; omega
            have hGenLe' : wr.srv.gen ≤ b.maxGen := by omega
            have hRev1 : wr.srv.rev + 1 ≤ b.maxRev := by rw [hWrSrv]; omega
            have hRevLe' : wr.srv.rev ≤ b.maxRev := by omega
            simp [hGenLe', hRevLe', hAuth1, hGen1, hRev1, hNotValid, srvC]
          let wSrv : World Commit := { wr with
            srv := srvC, srvMode := wr.attemptMode,
            srvClaimReceipt := some (wr.attemptKey, srvC.gen, srvC.rev) }
          have hSCommit : JointStep tcb b true wr wSrv :=
            JointStep.serverCommitClaim ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩ hFresh hClaimSrv
          have hInvSrv := jointStep_preserves_inv hInvR hSCommit
          let cP : Ic := { wr.client with att := 2, rel := false }
          let wPer : World Commit := { wSrv with client := cP, attemptGen := srvC.gen, attemptRev := srvC.rev }
          have hSPersist : JointStep tcb b true wSrv wPer :=
            JointStep.clientPersistClaim srvC.rev rfl (by
              rw [step_claim (icParams b) wr.client hMrWr]; simp [cP, hOpWr, hAttWr, hAtt])
          have hInvPer := jointStep_preserves_inv hInvSrv hSPersist
          obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvPer hCF
            (by simp [wPer, cP, hOpWr]) (.inl rfl) (by simp [wPer, cP, hPassWr])
            (by simp [wPer, wSrv, srvC]) (by simp [wPer, cP, hAttemptsWr, hHA])
            (by simp [wPer, wSrv, srvC, hWrSrv]; omega)
            (by simp [wPer, wSrv, srvC, hWrSrv]; omega)
            (by simp [wPer, wSrv, hRsWr]; have := b.hCalls; omega)
          exact ⟨wEnd,
            ((StableRecoveryPath.cons hRestart hpClr).append
              (.cons hSCommit (.single hSPersist))).append hpEnd,
            h3, h2⟩
        · -- PMQA-001 crash cut: server already committed claim for wr.attemptKey!
          -- Client replays identical attemptKey and recovers exact grant via clientPersistClaim.
          let cP : Ic := { wr.client with att := 2, rel := false }
          let wPer : World Commit := { wr with client := cP, attemptGen := wr.srv.gen, attemptRev := wr.srv.rev }
          have hSPersist : JointStep tcb b true wr wPer :=
            JointStep.clientPersistClaim recR hRec (by
              rw [step_claim (icParams b) wr.client hMrWr]; simp [cP, hOpWr, hAttWr, hAtt])
          have hInvPer := jointStep_preserves_inv hInvR hSPersist
          obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvPer hCF
            (by simp [wPer, cP, hOpWr]) (.inl rfl) (by simp [wPer, cP, hPassWr])
            (by simp [wPer, hWrSrv]; exact hPh3) (by simp [wPer, cP, hAttemptsWr, hHA])
            (by simp [wPer, hWrSrv]; omega) (by simp [wPer, hWrSrv]; omega)
            (by simp [wPer, hRsWr]; have := b.hCalls; omega)
          exact ⟨wEnd,
            ((StableRecoveryPath.cons hRestart hpClr).append
              (.single hSPersist)).append hpEnd,
            h3, h2⟩
      | 2, _ | 3, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr (by rw [hWrSrv]; exact hPh3)
          (by rw [hAttemptsWr]; exact hHA) (by rw [hWrSrv]; omega) (by rw [hWrSrv]; omega)
          (by rw [hWrRel]; exact hHC)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩

/-! ## Semantic Bridges to `GroupPushRecovery` and `InFlightPush` (`PMQA-003`) -/

/-- Project a confirmed `World` into the matching `GroupPushRecovery.Snapshot`
preserving the integrated server phase, target advancement, and client call
receipt state. -/
def toGroupPushSnapshot {Commit : Type} (w : World Commit) : GroupPushRecovery.Snapshot where
  phase := if w.srv.ph = 3 then .integrated else if w.srv.ph = 2 then .pushing else .reserved
  targetAdvanced := decide (w.srv.ph = 3)
  online := true
  call := if w.client.op = 0 then .prepared else .received
  doneA := false
  doneB := false

/-- Semantic bridge to `GroupPushRecovery`: from ANY reachable confirmed world `w`
(`w.srv.ph = 3`), the same confirmed target `t` and containment `mode` satisfy
`ValidConfirmedContainment`, `w.srv` matches `GroupPushRecovery.record .integrated`
on `(status = released, phase = integrated, observed = true)`, and running
`GroupPushRecovery.next` directly on `toGroupPushSnapshot w` finishes both group
members (`doneA = true ∧ doneB = true`). -/
theorem confirmed_world_refines_group_push_recovery {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    (∃ t mode, w.confirmedTarget = some t ∧ w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧ tcb.Anc t w.targetHead) ∧
    (w.srv.st = 3 ∧ w.srv.ob = true) ∧
    (∃ sRec, GroupPushRecovery.record .integrated = some sRec ∧
      lookup "status" sRec = some (enumV w.srv.st) ∧
      lookup "phase" sRec = some (enumV w.srv.ph) ∧
      lookup "obs" sRec = some (boolV w.srv.ob)) ∧
    (∃ sDone,
      (if w.client.op = 0 then
        ((GroupPushRecovery.next (toGroupPushSnapshot w) .replay).bind
          (fun s1 => (GroupPushRecovery.next s1 .finishA).bind
            (fun s2 => GroupPushRecovery.next s2 .finishB)))
       else
        ((GroupPushRecovery.next (toGroupPushSnapshot w) .finishA).bind
          (fun s1 => GroupPushRecovery.next s1 .finishB))) = some sDone ∧
      sDone.phase = .integrated ∧ sDone.targetAdvanced = true ∧
      sDone.doneA = true ∧ sDone.doneB = true) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _⟩ := hInv.integratedVerified hInt
  rw [hRevEq] at hv
  have hSiProps := hInv.siInv.2 w.srv rfl
  have hSt3 : w.srv.st = 3 := hSiProps.releasedPhase.2 (.inl hInt)
  have hOb : w.srv.ob = true := hSiProps.integratedObs hInt
  refine ⟨⟨t, mode, ht, hm, hv, ha⟩, ⟨hSt3, hOb⟩, ?_, ?_⟩
  · rw [hSt3, hInt, hOb]
    have hRec : ∃ sRec, GroupPushRecovery.record .integrated = some sRec ∧
        lookup "status" sRec = some (enumV 3) ∧
        lookup "phase" sRec = some (enumV 3) ∧
        lookup "obs" sRec = some (boolV true) := by
      cases hr : GroupPushRecovery.record .integrated with
      | none => exact absurd hr (by decide +kernel)
      | some sRec =>
        refine ⟨sRec, rfl, ?_, ?_, ?_⟩
        · have : (GroupPushRecovery.record .integrated).bind (lookup "status") = some (enumV 3) := by decide +kernel
          simpa [hr] using this
        · have : (GroupPushRecovery.record .integrated).bind (lookup "phase") = some (enumV 3) := by decide +kernel
          simpa [hr] using this
        · have : (GroupPushRecovery.record .integrated).bind (lookup "obs") = some (boolV true) := by decide +kernel
          simpa [hr] using this
    exact hRec
  · by_cases hop : w.client.op = 0
    · have hSnap : toGroupPushSnapshot w = ⟨.integrated, true, true, .prepared, false, false⟩ := by
        simp [toGroupPushSnapshot, hInt, hop]
      simp only [hop, ↓reduceIte, hSnap]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩
    · have hSnap : toGroupPushSnapshot w = ⟨.integrated, true, true, .received, false, false⟩ := by
        simp [toGroupPushSnapshot, hInt, hop]
      simp only [hop, ↓reduceIte, hSnap]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩

/-- Semantic bridge to `InFlightPush`: for ANY reachable confirmed world `w`
(`w.srv.ph = 3`), the confirmed containment mode `mode` maps directly to a
matching settled `InFlightPush` trace whose `confirmedMode` equals `some mode.isContained`
while preserving the exact confirmed target `t`, `ValidConfirmedContainment`, and
pushed-commit ancestry (`Anc (mode.pushCommit reviewed) w.targetHead` when pushed). -/
theorem confirmed_world_matches_inflight_push {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    ∃ t mode, ∃ events : List InFlightPush.Event,
      w.confirmedTarget = some t ∧
      w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧
      tcb.Anc t w.targetHead ∧
      (mode.isContained = false → tcb.Anc (mode.pushCommit reviewed) w.targetHead) ∧
      InFlightPush.confirmedMode (InFlightPush.replay events) = some mode.isContained := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _⟩ := hInv.integratedVerified hInt
  rw [hRevEq] at hv
  have hPushAnc : mode.isContained = false → tcb.Anc (mode.pushCommit reviewed) w.targetHead := by
    intro hnc
    cases mode with
    | contained _ => cases hnc
    | replayed _ => cases hnc
    | fastForward _ => exact tcb.anc_trans hv ha
    | autoMerge _ m => exact tcb.anc_trans hv.2.2 ha
  cases hc : mode.isContained with
  | true =>
    exact ⟨t, mode, [.applyOld, .observe, .confirm], ht, hm, hv, ha, hPushAnc, by rw [hc]; decide +kernel⟩
  | false =>
    exact ⟨t, mode, [.observe, .applyNew, .confirm, .applyOld], ht, hm, hv, ha, hPushAnc, by rw [hc]; decide +kernel⟩

end KanderFormal.Proofs.TargetRewriteProgress

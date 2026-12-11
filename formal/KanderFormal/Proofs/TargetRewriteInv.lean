import KanderFormal.Proofs.TargetRewriteModel

/-!
Inductive invariance proofs (`step_target_monotone`, `initialWorld_inv`,
`jointStep_preserves_inv`, `jointPath_preserves_inv`) for `TargetRewriteModel`.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-- Every single `JointStep` advances `targetHead` monotonically along `tcb.Anc`. -/
theorem step_target_monotone {tcb : ExternalTCB Commit} {b : Bounds} {st : Bool} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (h : JointStep tcb b st w1 w2) :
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
    ServerIntegration.init (siParams b), ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro c hc; simp [initialWorld] at hc; subst hc; exact tcb.anc_refl _
  · intro m hm; simp [initialWorld] at hm
  · intro m hm; simp [initialWorld] at hm
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro k g r h; simp [initialWorld] at h
  · intro _; exact ⟨by simp [initialWorld, ServerIntegration.Valid], by simp [initialWorld]⟩
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro t m h; simp [initialWorld] at h
  · intro t m h; simp [initialWorld] at h
  · intro t m h; simp [initialWorld] at h

theorem jointStep_preserves_inv {tcb : ExternalTCB Commit} {b : Bounds} {st : Bool} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (h : JointStep tcb b st w1 w2) : JointInv tcb b w2 := by
  have hMono : tcb.Anc w1.targetHead w2.targetHead := step_target_monotone hInv h
  obtain ⟨_, hEncIc, _, _, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have hIcEq := IntegrationClient.enc_inj hEncIc
  subst hIcEq
  have hIcProps := hInv.icInv.2 w1.client rfl
  cases h with
  | externalAdvance t' _ hAnc =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.openNotValid, hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        by simp, hInv.receiptKeyLe, hInv.openNotValid, hInv.preparedCoherent,
        hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
        by simp, hInv.pinnedSound, by simp⟩
    · cases hStep
  | stageAutoMergeRef t m adopt hOpen _ _ _ hValid =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      by intro h2; simp [hOpen.1] at h2, fun _ => hOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
      ?_, hInv.pinnedSound, hInv.carriedSound⟩
    intro t0 m0 hs; cases hs; exact hValid
  | abortStagedPrepRef t m _ =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      fun h2 => ⟨rfl, (hInv.cleanedNoRefs h2).2⟩, by simp, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
      by simp, hInv.pinnedSound, hInv.carriedSound⟩
  | commitPreparedAttempt mode adopt hAtHead hValid _ _ hStep =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hStep
    rw [step_prepare] at hStep
    split at hStep
    · rename_i hg
      have hEq := IntegrationClient.enc_inj (Option.some.inj hStep).symm; subst hEq
      have hOpenNV := hInv.openNotValid ⟨hg.1, hg.2.1⟩
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, ?_, hInv.srvModeSound, ?_,
        by intro ho; simp [hg.1] at ho, by intro ho; simp [hg.1] at ho,
        by simp, ?_, by simp, ?_, fun _ => ⟨rfl, rfl⟩,
        by intro ⟨_, h⟩; simp at h, by intro ⟨_, h⟩; simp at h, by simp, ?_, by simp⟩
      · intro m hm; cases hm; rw [hAtHead]; exact ⟨hValid, tcb.anc_refl _⟩
      · intro h3; obtain ⟨t, m, ht, hm, hv, ha, _⟩ := hInv.integratedVerified h3
        exact ⟨t, m, ht, hm, hv, ha, by simp⟩
      · intro k g r hr; have := hInv.receiptKeyLe k g r hr; dsimp only; omega
      · intro _; left
        refine ⟨hOpenNV.1, hOpenNV.2, fun k g r hr => ?_⟩
        have := hInv.receiptKeyLe k g r hr; dsimp only; omega
      · intro t m hp; cases mode with
        | autoMerge t0 m0 => cases hp; exact hValid
        | contained _ | fastForward _ | replayed _ => cases hp
    · cases hStep
  | serverCommitClaim hPrep hFreshKey hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_claim] at hSrv
    split at hSrv
    · rename_i hgs
      have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.attemptSound, by simp, by simp [hPrep.1], by simp [hPrep.1],
        hInv.stagedOnlyWhenOpen, ?_, ?_, ?_, hInv.preparedSlotsIdle, ?_, ?_,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro k g r hr; cases hr; exact Nat.le_refl _
      · intro ⟨_, ho⟩; simp only [hPrep.2] at ho; rcases ho with h0 | h4 | h5 <;> omega
      · intro _; right; exact ⟨w1.srv.rev + 1, rfl, rfl, rfl, rfl, rfl, rfl⟩
      · intro ⟨_, ha⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
      · intro ⟨_, ha⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
    · cases hSrv
  | clientPersistClaim r hReceipt hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claim (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      have hAtt1 : w1.client.att = 1 := by
        rcases hgc.2 with ⟨_, h1⟩ | ⟨h, _⟩
        · exact h1
        · cases h
      have hPrepCoh := hInv.preparedCoherent ⟨hgc.1, hAtt1⟩
      rcases hPrepCoh with ⟨_, _, hNe⟩ | ⟨r', hRec', _, hSt1, hAu1, hCt, hPh1⟩
      · exfalso; exact hNe w1.attemptKey w1.srv.gen r hReceipt rfl
      · have ⟨hRs0, _⟩ := hInv.preparedSlotsIdle ⟨hgc.1, hAtt1⟩
        refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
          by intro hst; have := hInv.stagedOnlyWhenOpen hst; rcases this.2 with h0 | h4 | h5 <;> omega,
          hInv.receiptKeyLe, by simp, by simp, by simp, ?_, ?_,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
        · intro _; right; right; exact ⟨hSt1, rfl, rfl, hAu1, hCt, .inl hPh1⟩
        · intro _; exact ⟨fun _ => .inl hRs0, by simp⟩
    · cases hCli
  | claimFail hNotActive _ hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claim (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
        by intro hst; exact ⟨hgc.1, .inr (.inr rfl)⟩, hInv.receiptKeyLe, fun _ => hNotActive,
        by simp, by simp, by simp, by simp, hInv.stagedSound, by simp, ?_⟩
      intro t m hc; simp at hc; exact hInv.pinnedSound t m hc.2
    · cases hCli
  | claimRefreshOk hNotActive hNoReceipt hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claimRefresh (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      have hAtt1 : w1.client.att = 1 := by
        rcases hgc.2.2 with ⟨_, h1⟩ | ⟨h, _⟩
        · exact h1
        · cases h
      refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
        hInv.stagedOnlyWhenOpen, ?_, hInv.openNotValid, ?_, hInv.preparedSlotsIdle,
        hInv.activeCoherent, hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro k g r hr; have := hInv.receiptKeyLe k g r hr; dsimp only; omega
      · intro _; left
        refine ⟨hNotActive.1, hNotActive.2, fun k g r hr => ?_⟩
        have := hInv.receiptKeyLe k g r hr; dsimp only; omega
    · cases hCli
  | claimRefreshFail hNotActive _ hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claimRefresh (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
        by intro hst; exact ⟨hgc.1, .inr (.inr rfl)⟩, hInv.receiptKeyLe, fun _ => hNotActive,
        by simp, by simp, by simp, by simp, hInv.stagedSound, by simp, ?_⟩
      intro t m hc; simp at hc; exact hInv.pinnedSound t m hc.2
    · cases hCli
  | stagePushing _ hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
          by intro hst; have := hInv.stagedOnlyWhenOpen hst; rcases this.2 with h0 | h4 | h5 <;> omega,
          hInv.receiptKeyLe, by simp, by simp, by simp, ?_, ?_,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
        · intro _; right; right
          exact ⟨hSt1, hGen, rfl, hAu1, by simp [hgs.2.2.2.2.2.2.2.2.2.2.1, hgc.2.2], .inr rfl⟩
        · intro _; exact ⟨fun hr => hRsOld.1 hr, fun ⟨hr, _⟩ => by simp [hRel] at hr⟩
      · cases hSrv
    · cases hCli
  | sendPushingUncertain hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | sendPushingKnownFail hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | casPushSuccess mode hMode hPhase hNotCt hCas _ =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.openNotValid, hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | stageConfirm _ _ _ _ _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
          hInv.attemptSound, hInv.srvModeSound, ?_, by simp, by simp,
          by intro hst; have := hInv.stagedOnlyWhenOpen hst; rcases hgc.2.2 with ⟨h2, _⟩ | h3 <;> rcases this.2 with h0 | h4 | h5 <;> omega,
          hInv.receiptKeyLe, by simp, by simp, by simp, by simp, by simp,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, ?_, ?_, ?_, ?_, ?_,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro _; exact ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos⟩
      · intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hPend.2.1 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega
      · intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hPend.2.1 with h2 | h3 <;> omega
      · intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hPend.2.1 with h2 | h3 <;> omega
      · intro _; left; rfl
      · intro hact; exact ⟨(hInv.releaseSlotCoherent hact).1, by simp⟩
    · cases hSrv
  | sendConfirmUncertain hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | sendConfirmKnownFail hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | recoverIntegrated hSrv hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_recoverIntegrated] at hCli
    split at hCli
    · have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      have hNoSt : w1.stagedPrepRef.isSome = true → False := by
        intro hst; have hOp := hInv.stagedOnlyWhenOpen hst
        exact (hInv.openNotValid hOp).2 hSrv
      exact ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, fun _ => hSrv, by simp,
        fun hst => False.elim (hNoSt hst), hInv.receiptKeyLe, by simp, by simp, by simp, by simp,
        by simp, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
          hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hgc.2.1 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hgc.2.1 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hgc.2.1 with h2 | h3 <;> omega,
          fun _ => hInv.activeCoherent ⟨hgc.1, hgc.2.1⟩, ?_,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
        by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        ?_, ?_, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
        by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        ?_, ?_, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
        hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
        hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
          hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          fun _ => hInv.activeCoherent hActPair, ?_,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, ?_, ?_,
        hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro ho; exact ⟨by simp [ServerIntegration.Valid], (hInv.openNotValid ho).2⟩
      · intro hp
        rcases hInv.preparedCoherent hp with ⟨_, hPh, hNe⟩ | hRec
        · left; exact ⟨by simp [ServerIntegration.Valid], hPh, hNe⟩
        · right; exact hRec
    · cases hSrv
  | retireAttempt reason hr hEnded hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_retire] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
        by intro _; exact ⟨hgc.1, .inr (.inl rfl)⟩, hInv.receiptKeyLe, ?_, by simp, by simp,
        by simp, by simp, hInv.stagedSound, by simp, ?_⟩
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
        fun _ => hInv.finishedNeedsReceipt hgc, fun _ => ⟨rfl, rfl, rfl, rfl⟩,
        by simp, hInv.receiptKeyLe, by simp, by simp, by simp, by simp, by simp,
        by simp, by simp, by simp⟩
    · cases hCli
  | restartInvocation hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_newInvocation] at hCli
    have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
    exact ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.releaseSlotCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | dropPinnedRefExternally _ =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      fun h2 => ⟨(hInv.cleanedNoRefs h2).1, rfl, (hInv.cleanedNoRefs h2).2.2⟩,
      hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.openNotValid, hInv.preparedCoherent,
      hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.releaseSlotCoherent,
      hInv.stagedSound, by simp, hInv.carriedSound⟩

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

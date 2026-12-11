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
  | externalAdvance _ _ hAnc _ => exact hAnc
  | externalAdvanceLandsPush _ _ _ hAnc _ _ => exact hAnc
  | casPushSuccess mode hMode _ hNotCt _ hCas =>
    obtain ⟨hValid, _⟩ := hInv.attemptSound mode hMode.1
    rw [hCas]
    cases mode with
    | contained _ | replayed _ => cases hNotCt
    | fastForward _ => exact hValid.1
    | autoMerge _ _ => exact hValid.1
  | _ => exact tcb.anc_refl _

private theorem carried_of_pinned {tcb : ExternalTCB Commit} {w : World Commit}
    (hPin : ∀ t m, w.pinnedRef = some (t, m) →
      w.client.autoMerge = true ∧ w.client.mergeRef = 1 ∧
      tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t)
    {mr : Nat} {t m : Commit}
    (hc : (if mr = 2 then w.pinnedRef else none) = some (t, m)) :
    mr = 2 ∧ tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t := by
  by_cases h2 : mr = 2
  · simp only [h2, ↓reduceIte] at hc; obtain ⟨_, _, ht, hr, hst⟩ := hPin t m hc; exact ⟨h2, ht, hr, hst⟩
  · simp only [h2, ↓reduceIte] at hc; cases hc

theorem initialWorld_inv (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat) :
    JointInv tcb b (initialWorld reviewed t0 budget) := by
  refine ⟨IntegrationClient.init (icParams b), IntegrationAction.init (iaParams b),
    IntegrationAction.init (iaParams b), IntegrationAction.init (iaParams b),
    ServerIntegration.init (siParams b), ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_,
    (by dsimp [initialWorld]; decide), ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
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
  | externalAdvance t' _ hAnc hNotFirstLand =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.pendingRetireLt, hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent,
      hInv.preparedSlotsIdle, hInv.activeCoherent, ?_, ?_, hInv.releaseSlotCoherent,
      hInv.releasedReceiptCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · intro c hc; rcases List.mem_cons.mp hc with rfl | hc'
      · exact tcb.anc_refl _
      · exact tcb.anc_trans (hInv.foreignPreserved c hc') hAnc
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.attemptSound m hm; exact ⟨hv, tcb.anc_trans ha hAnc⟩
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.srvModeSound m hm; exact ⟨hv, tcb.anc_trans ha hAnc⟩
    · intro h3; obtain ⟨t, m, ht, hm, hv, ha, hat, htr⟩ := hInv.integratedVerified h3
      exact ⟨t, m, ht, hm, hv, tcb.anc_trans ha hAnc, hat, htr⟩
    · intro hact
      obtain ⟨hPs, hCs, hTr⟩ := hInv.slotCoherent hact
      refine ⟨hPs, hCs, fun mode hm => ⟨fun h1 => ?_, (hTr mode hm).2⟩⟩
      obtain ⟨hVal, hStg⟩ := (hTr mode hm).1 h1
      exact ⟨validConfirmedContainment_mono hVal hAnc, hStg⟩
    · intro hact
      obtain ⟨hPh1, hPh2⟩ := hInv.pushContainmentProvenance hact
      refine ⟨hPh1, fun h2 mode hm hNotCt => ⟨fun hAncT => ?_, fun hFlag => ?_⟩⟩
      · dsimp only at hact h2
        have hAtt3 : w1.client.att = 3 := by
          rcases hInv.activeCoherent ⟨hact.1, hact.2.1⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, _, _, _, _, _, _, hpp⟩
          · omega
          · omega
          · rcases hpp with ⟨_, h1⟩ | ⟨h3, _, _⟩
            · omega
            · exact h3
        cases hce : w1.clientCasExecuted
        · cases hee : w1.externalPushLanded
          · exact False.elim (hNotFirstLand mode ⟨hact.1, hAtt3, hact.2.2, h2, hm, hNotCt, hce, hee⟩ hAncT)
          · exact .inr rfl
        · exact .inl rfl
      · exact tcb.anc_trans ((hPh2 h2 mode hm hNotCt).mpr hFlag) hAnc
  | externalAdvanceLandsPush mode t' _ hAnc hPush hLands =>
    obtain ⟨hOp0, hAtt3, hSt1, hPh2, hSrvM, hNotCt, hCasF, hExtF⟩ := hPush
    have hSlotOld := hInv.slotCoherent ⟨hOp0, .inr hAtt3, hSt1⟩
    have hCsNot1 : w1.confirmSlot.status ≠ 1 := by
      intro h1
      have hStg := ((hSlotOld.2.2 mode hSrvM).1 h1).2
      rw [hCasF, hExtF] at hStg
      cases mode with
      | contained _ | replayed _ => cases hNotCt
      | fastForward _ | autoMerge _ _ =>
        rcases hStg with ⟨_, he, _, _, _⟩ | ⟨hc, _, _, _, _⟩ | ⟨hc, _, _, _, _⟩ | ⟨hc, _, _, _, _⟩
        · cases he
        · cases hc
        · cases hc
        · cases hc
    have hActOld := (hSlotOld.2.2 mode hSrvM).2 hCsNot1
    rw [hCasF, hExtF] at hActOld
    obtain ⟨hDirF, _, hTrObs⟩ := active_fresh_trace mode hNotCt hActOld
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.pendingRetireLt, hInv.openNotValid, by intro ⟨_, h1⟩; dsimp only at h1; omega,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, ?_, ?_,
      hInv.releaseSlotCoherent, by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · intro c hc; rcases List.mem_cons.mp hc with rfl | hc'
      · exact tcb.anc_refl _
      · exact tcb.anc_trans (hInv.foreignPreserved c hc') hAnc
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.attemptSound m hm; exact ⟨hv, tcb.anc_trans ha hAnc⟩
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.srvModeSound m hm; exact ⟨hv, tcb.anc_trans ha hAnc⟩
    · intro h3; dsimp only at h3; omega
    · intro _
      refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
      dsimp only at hm; rw [hSrvM] at hm; cases hm
      refine ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => ?_⟩
      cases mode with
      | contained _ | replayed _ => cases hNotCt
      | fastForward _ | autoMerge _ _ =>
        exact .inr (.inl ⟨hCasF, rfl, hDirF, rfl, by simp [hTrObs]⟩)
    · intro _
      refine ⟨by intro h1; dsimp only at h1; omega, fun _ m hm _ => ?_⟩
      dsimp only at hm; rw [hSrvM] at hm; cases hm
      exact ⟨fun _ => .inr rfl, fun _ => hLands⟩
  | prePushProceedApprove =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | prePushDirectConfirmObserve mode hMode hPhase hNotCt hExtReady hCont _ =>
    have hSlotOld := hInv.slotCoherent ⟨hPhase.1, .inr hPhase.2.1, hPhase.2.2.2.2.2.1⟩
    have hCsNot1 : w1.confirmSlot.status ≠ 1 := by
      intro h1
      have hStg := ((hSlotOld.2.2 mode hMode.2).1 h1).2
      rw [hExtReady.2.2.2, hExtReady.2.2.1] at hStg
      exact staged_not_unready mode hNotCt hStg
    have hActOld := (hSlotOld.2.2 mode hMode.2).2 hCsNot1
    rw [hExtReady.2.2.2, hExtReady.2.1, hExtReady.2.2.1] at hActOld
    obtain ⟨hPredT, hTrEO⟩ := active_ext_unobserved_trace mode hNotCt hActOld
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound,
      by intro h3; dsimp only at h3; have := hPhase.2.2.2.2.2.2.1; omega,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.pendingRetireLt, hInv.openNotValid,
      by intro ⟨_, h1⟩; dsimp only at h1; have := hPhase.2.1; omega,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, ?_, ?_,
      hInv.releaseSlotCoherent,
      by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hPhase.2.2.2.2.2.1; omega,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · intro _
      refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      refine ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => ?_⟩
      cases mode with
      | contained _ | replayed _ => cases hNotCt
      | fastForward _ | autoMerge _ _ =>
        exact .inr (.inr (.inl ⟨hExtReady.2.2.2, hExtReady.2.1, rfl, hPredT, by simp [hTrEO]⟩))
    · intro _
      refine ⟨by intro h1; dsimp only at h1; have := hPhase.2.2.2.2.2.2.1; omega, fun _ m hm _ => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      exact ⟨fun _ => .inr hExtReady.2.1, fun _ => hCont⟩
  | casPushRejectedContained mode hMode hPhase hNotCt hExtReady _ hCont _ =>
    have hSlotOld := hInv.slotCoherent ⟨hPhase.1, .inr hPhase.2.1, hPhase.2.2.2.2.2.1⟩
    have hCsNot1 : w1.confirmSlot.status ≠ 1 := by
      intro h1
      have hStg := ((hSlotOld.2.2 mode hMode.2).1 h1).2
      rw [hExtReady.2.2.2, hExtReady.2.2.1] at hStg
      exact staged_not_unready mode hNotCt hStg
    have hActOld := (hSlotOld.2.2 mode hMode.2).2 hCsNot1
    rw [hExtReady.2.2.2, hExtReady.2.1, hExtReady.2.2.1] at hActOld
    obtain ⟨hPredT, hTrEO⟩ := active_ext_unobserved_trace mode hNotCt hActOld
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound,
      by intro h3; dsimp only at h3; have := hPhase.2.2.2.2.2.2.1; omega,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.pendingRetireLt, hInv.openNotValid,
      by intro ⟨_, h1⟩; dsimp only at h1; have := hPhase.2.1; omega,
      hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, ?_, ?_,
      hInv.releaseSlotCoherent,
      by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hPhase.2.2.2.2.2.1; omega,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · intro _
      refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      refine ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => ?_⟩
      cases mode with
      | contained _ | replayed _ => cases hNotCt
      | fastForward _ | autoMerge _ _ =>
        exact .inr (.inr (.inr (.inl ⟨rfl, hExtReady.2.1, hExtReady.2.2.1, hPredT, by simp [hTrEO]⟩)))
    · intro _
      refine ⟨by intro h1; dsimp only at h1; have := hPhase.2.2.2.2.2.2.1; omega, fun _ m hm _ => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      exact ⟨fun _ => .inl rfl, fun _ => hCont⟩
  | settlePredecessorPush hCas hUnsettled =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, ?_, hInv.finishedNeedsReceipt, hInv.cleanedNoRefs,
      hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt, hInv.openNotValid,
      ?_, hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, ?_,
      (by intro hact; exact hInv.pushContainmentProvenance hact),
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · intro h3
      obtain ⟨t, m, ht, hm, hv, ha, hat, htr⟩ := hInv.integratedVerified h3
      rw [hCas, hUnsettled] at htr
      exact ⟨t, m, ht, hm, hv, ha, hat, by rw [hCas]; exact confirmed_settle_pred m w1.srv.ct htr⟩
    · intro hp
      obtain ⟨_, _, _, _, _, hCasF, _, _, _, _⟩ := hInv.preparedMode hp
      rw [hCas] at hCasF; cases hCasF
    · intro hact
      obtain ⟨hPs, hCs, hTr⟩ := hInv.slotCoherent hact
      refine ⟨hPs, hCs, fun m hm => ⟨fun h1 => ?_, fun hne => ?_⟩⟩
      · obtain ⟨hv, hStg⟩ := (hTr m hm).1 h1
        rw [hCas, hUnsettled] at hStg
        exact ⟨hv, by rw [hCas]; exact staged_settle_pred m hStg⟩
      · have hAct := (hTr m hm).2 hne
        rw [hCas, hUnsettled] at hAct
        rw [hCas]; exact active_settle_pred m hAct
  | prepConflictAbort => exact hInv
  | prepTargetMoved hStep =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hStep
    rw [step_prepTargetMoved] at hStep
    split at hStep
    · rename_i hg
      have hEq := IntegrationClient.enc_inj (Option.some.inj hStep).symm; subst hEq
      refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hg.1], by simp [hg.1],
        by simp, hInv.receiptKeyLe, hInv.pendingRetireLt, hInv.openNotValid, hInv.preparedMode,
        hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.slotCoherent,
        hInv.pushContainmentProvenance, hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        by simp, ?_, by simp⟩
      intro t m hp
      obtain ⟨_, hmr1, _, _, _⟩ := hInv.pinnedSound t m hp
      have := (hIcProps.pinnedValid hmr1).2
      rcases hg.2.1 with h0 | h4 | h5 <;> rcases this with h1 | h2 | h3 <;> omega
    · cases hStep
  | stageAutoMergeRef t m adopt hOpen _ _ _ hValid =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      by intro h2; simp [hOpen.1] at h2, fun _ => hOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent, ?_, hInv.pinnedSound, hInv.carriedSound⟩
    intro t0 m0 hs; cases hs; exact hValid
  | abortStagedPrepRef t m _ =>
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      fun h2 => ⟨rfl, (hInv.cleanedNoRefs h2).2⟩, by simp, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent, by simp, hInv.pinnedSound, hInv.carriedSound⟩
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
        by simp, ?_, (by dsimp only; decide), by simp, ?_, ?_,
        fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩,
        by intro ⟨_, h⟩; simp at h, by intro ⟨_, h, _⟩; simp at h,
        by intro ⟨_, h, _⟩; simp at h, by intro ⟨_, h⟩; simp at h,
        by intro ⟨_, h, _⟩; simp at h, by simp, ?_, by simp⟩
      · intro m hm; cases hm; rw [hAtHead]; exact ⟨hValid, tcb.anc_refl _⟩
      · intro h3; exfalso; exact hOpenNV.2 h3
      · intro k g r hr; have := hInv.receiptKeyLe k g r hr; dsimp only; omega
      · intro _; exact ⟨mode, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      · intro _; left
        refine ⟨hOpenNV.1, hOpenNV.2, fun k g r hr => ?_⟩
        have := hInv.receiptKeyLe k g r hr; dsimp only; omega
      · intro t m hp; cases mode with
        | autoMerge t0 m0 =>
          cases hp; exact ⟨rfl, rfl, hValid.1, hValid.2.1, hValid.2.2⟩
        | contained _ | fastForward _ | replayed _ => cases hp
    · cases hStep
  | serverCommitClaim hPrep hFreshKey hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_claim] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.attemptSound, by simp, by simp [hPrep.1], by simp [hPrep.1],
        hInv.stagedOnlyWhenOpen, ?_, hInv.pendingRetireLt, ?_, hInv.preparedMode, ?_,
        hInv.preparedSlotsIdle, ?_, ?_, ?_, ?_, ?_,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro k g r hr; cases hr; exact Nat.le_refl _
      · intro ⟨_, ho⟩; simp only [hPrep.2] at ho; rcases ho with h0 | h4 | h5 <;> omega
      · intro _; right; exact ⟨w1.srv.rev + 1, rfl, rfl, rfl, rfl, rfl, rfl⟩
      · intro ⟨_, ha⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
      · intro ⟨_, ha, _⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
      · intro ⟨_, ha, _⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
      · intro ⟨_, ha⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
      · intro ⟨_, ha, _⟩; simp only [hPrep.2] at ha; rcases ha with h2 | h3 <;> omega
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
      obtain ⟨mode, hAttMode, hModeCt, hModeAm, _, hCasF, hExtF, hDirF, hPredEq, hInitTr⟩ :=
        hInv.preparedMode ⟨hgc.1, hAtt1⟩
      have hPrepCoh := hInv.preparedCoherent ⟨hgc.1, hAtt1⟩
      rcases hPrepCoh with ⟨_, _, hNe⟩ | ⟨r', hRec', hSrvEq, hSt1, hAu1, hCt, hPh1⟩
      · exfalso; exact hNe w1.attemptKey w1.srv.gen r hReceipt rfl
      · have ⟨hPs0, _, hCs0, _, hRs0, _⟩ := hInv.preparedSlotsIdle ⟨hgc.1, hAtt1⟩
        refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, by simp [hgc.1], by simp [hgc.1],
          by intro hst; have := hInv.stagedOnlyWhenOpen hst; rcases this.2 with h0 | h4 | h5 <;> omega,
          hInv.receiptKeyLe, hInv.pendingRetireLt, by simp, by simp, by simp, by simp, ?_, ?_,
          ?_, ?_, by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega,
          hInv.stagedSound, ?_, ?_⟩
        · intro _; right; right
          refine ⟨hSt1, rfl, rfl, hAu1, hCt, mode, hAttMode, by rw [hSrvEq, hAttMode],
            hModeCt, hModeAm, .inl ⟨rfl, hPh1⟩⟩
        · intro _
          refine ⟨fun _ => by dsimp only; omega, by dsimp only; omega, fun m hm => ?_⟩
          rw [hSrvEq, hAttMode] at hm; cases hm
          refine ⟨fun h1 => by dsimp only at h1; omega, fun _ => ?_⟩
          rw [hCasF, hExtF, hDirF, hPredEq, hInitTr]; exact initTrace_active mode
        · intro _
          exact ⟨fun _ => ⟨hCasF, hExtF, hDirF⟩, fun h2 => by dsimp only at h2; omega⟩
        · intro _; exact ⟨fun _ => .inl hRs0, by simp⟩
        · intro t m hp; exact hInv.pinnedSound t m hp
        · intro t m hc; exact hInv.carriedSound t m hc
    · cases hCli
  | saveCredential _ _ _ =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | loseCredentialExternally _ =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | invalidateScope _ =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
      hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | claimFail hNotActive _ hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_claim (icParams b) _ hMrLt] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        fun h3 => False.elim (hNotActive.2 h3), by simp [hgc.1], by simp [hgc.1],
        by intro _; exact ⟨hgc.1, .inr (.inr rfl)⟩, hInv.receiptKeyLe, (by dsimp only; decide),
        fun _ => hNotActive, by simp, by simp, by simp, by simp, by simp, by simp, by simp, by simp,
        hInv.stagedSound, by simp, ?_⟩
      intro t m hc; exact carried_of_pinned hInv.pinnedSound hc
    · cases hCli
  | claimRefreshOk hNotActive _ hCli =>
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
        hInv.stagedOnlyWhenOpen, ?_, hInv.pendingRetireLt, hInv.openNotValid, hInv.preparedMode, ?_,
        hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
        hInv.releaseSlotCoherent, (by intro ⟨_, ha, _⟩; simp [hAtt1] at ha),
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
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
        fun h3 => False.elim (hNotActive.2 h3), by simp [hgc.1], by simp [hgc.1],
        by intro _; exact ⟨hgc.1, .inr (.inr rfl)⟩, hInv.receiptKeyLe, (by dsimp only; decide),
        fun _ => hNotActive, by simp, by simp, by simp, by simp, by simp, by simp, by simp, by simp,
        hInv.stagedSound, by simp, ?_⟩
      intro t m hc; exact carried_of_pinned hInv.pinnedSound hc
    · cases hCli
  | stagePushing hActive hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    rw [step_stageCall] at hAct
    split at hAct
    · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      refine ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent,
        by intro ⟨_, h1⟩; simp [hActive.2.1] at h1, hInv.activeCoherent, ?_,
        hInv.pushContainmentProvenance, hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      intro hact; obtain ⟨_, hCs, hTr⟩ := hInv.slotCoherent hact
      exact ⟨fun _ => by dsimp only; decide, hCs, hTr⟩
    · cases hAct
  | sendPushingOk mode hMode hObsMatch hRel _ hSrv hAct hCli =>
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
        have hActOld := hInv.activeCoherent ⟨hgc.1, .inl hgc.2.1⟩
        have hSlotOld := hInv.slotCoherent ⟨hgc.1, .inl hgc.2.1, hSt1⟩
        rcases hActOld with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, _, m0, hAttM, hSrvM, hMCt, hMAm, _⟩
        · have hPh1 := hgs.2.2.2.2.2.2.2.2.2.2.2.1; omega
        · omega
        · refine ⟨hIc', hPs', hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
            hInv.attemptSound, hInv.srvModeSound, by simp, by simp [hgc.1], by simp [hgc.1],
            by intro hst; have := hInv.stagedOnlyWhenOpen hst; rcases this.2 with h0 | h4 | h5 <;> omega,
            hInv.receiptKeyLe, hInv.pendingRetireLt, by simp, by simp, by simp, by simp, ?_, ?_, ?_, ?_,
            by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega,
            hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
          · intro _; right; right
            refine ⟨hSt1, hGen, rfl, hAu1, by simp [hgs.2.2.2.2.2.2.2.2.2.2.1, hgc.2.2],
              m0, hAttM, hSrvM, hMCt, hMAm, .inr ⟨rfl, rfl, by rw [hMCt, hgc.2.2]⟩⟩
          · intro _; exact ⟨by simp, hSlotOld.2.1, hSlotOld.2.2⟩
          · intro _
            have hPh1Old : w1.srv.ph = 1 := hgs.2.2.2.2.2.2.2.2.2.2.2.1
            have ⟨hCF, hEF, _⟩ := (hInv.pushContainmentProvenance ⟨hgc.1, .inl hgc.2.1, hSt1⟩).1 hPh1Old
            refine ⟨by intro h1; dsimp only at h1; omega, fun _ m hm hNotCt => ?_⟩
            dsimp only at hm; rw [hMode] at hm; cases hm
            refine ⟨fun hAnc => ?_, fun hOr => ?_⟩
            · rw [hObsMatch] at hAnc
              exact False.elim (validPreparedMode_not_contained (hInv.srvModeSound mode hMode).1 hNotCt hAnc)
            · rcases hOr with hc | he <;> simp_all
          · intro _; exact ⟨fun hr => hRsOld.1 hr, fun ⟨hr, _⟩ => by simp [hRel] at hr⟩
      · cases hSrv
    · cases hCli
  | sendPushingUncertain hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    rw [step_sendUncertain] at hAct
    split at hAct
    · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      exact ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
        hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
        hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hAct
  | sendPushingKnownFail hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    rw [step_sendKnownFailure] at hAct
    split at hAct
    · rename_i hga
      have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      refine ⟨hInv.icInv, hPs', hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, ?_, hInv.activeCoherent, ?_,
        hInv.pushContainmentProvenance, hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro hp; have := (hInv.preparedSlotsIdle hp).1; omega
      · intro hact; obtain ⟨_, hCs, hTr⟩ := hInv.slotCoherent hact
        exact ⟨fun _ => by dsimp only; decide, hCs, hTr⟩
    · cases hAct
  | casPushSuccess mode hMode hPhase hNotCt hFresh hCas =>
    have hSlotOld := hInv.slotCoherent ⟨hPhase.1, .inr hPhase.2.1, hPhase.2.2.2.2.2.1⟩
    have hCsNot1 : w1.confirmSlot.status ≠ 1 := by
      intro h1
      have hStg := ((hSlotOld.2.2 mode hMode.2).1 h1).2
      rw [hFresh.2.1, hFresh.2.2.2] at hStg
      exact staged_not_unready mode hNotCt hStg
    have hActOld := (hSlotOld.2.2 mode hMode.2).2 hCsNot1
    rw [hFresh.2.1, hFresh.2.2.1] at hActOld
    obtain ⟨hDirF, hPredF, hTrObs⟩ := active_fresh_trace mode hNotCt hActOld
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, ?_, ?_, ?_, ?_,
      hInv.finishedNeedsReceipt, hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe,
      hInv.pendingRetireLt, hInv.openNotValid, ?_, hInv.preparedCoherent, hInv.preparedSlotsIdle,
      hInv.activeCoherent, ?_, ?_, hInv.releaseSlotCoherent,
      by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hPhase.2.2.2.2.2.1; omega,
      hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · intro c hc; exact tcb.anc_trans (hInv.foreignPreserved c hc) hMono
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.attemptSound m hm; exact ⟨hv, tcb.anc_trans ha hMono⟩
    · intro m hm; obtain ⟨hv, ha⟩ := hInv.srvModeSound m hm; exact ⟨hv, tcb.anc_trans ha hMono⟩
    · intro h3; exfalso; dsimp only at h3; have := hPhase.2.2.2.2.2.2.1; omega
    · intro ⟨_, h1⟩; exfalso; dsimp only at h1; have := hPhase.2.1; omega
    · intro _
      refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      refine ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => ?_⟩
      cases mode with
      | contained _ | replayed _ => cases hNotCt
      | fastForward _ | autoMerge _ _ =>
        exact .inr (.inr (.inr (.inr (.inl ⟨rfl, hFresh.2.2.1, hDirF, hPredF, by simp [hTrObs]⟩))))
    · intro _
      refine ⟨by intro h1; dsimp only at h1; have := hPhase.2.2.2.2.2.2.1; omega, fun _ m hm _ => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      exact ⟨fun _ => .inl rfl, fun _ => tcb.anc_refl _⟩
  | casPushRejectedByMove => exact hInv
  | observeConfirmMove _ _ _ _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    rw [step_observeConfirmMove] at hAct
    split at hAct
    · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
        hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
        hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hAct
  | stageConfirm mode hMode hPhase hHolds hProv _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    rw [step_stageCall] at hAct
    split at hAct
    · rename_i hga
      have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      have hAtt23 : w1.client.att = 2 ∨ w1.client.att = 3 := by
        rcases hPhase.2.2.2.1 with ⟨h2, _⟩ | h3
        · exact .inl h2
        · exact .inr h3
      have hSlotOld := hInv.slotCoherent ⟨hPhase.1, hAtt23, hPhase.2.2.2.2.1⟩
      have hNot1 : w1.confirmSlot.status ≠ 1 := by rcases hga.1 with h0 | h3 <;> omega
      have hActTr := (hSlotOld.2.2 mode hMode).2 hNot1
      refine ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent,
        by intro ⟨_, h1⟩; dsimp only at h1; rcases hAtt23 with h2 | h3 <;> omega,
        hInv.activeCoherent, ?_, hInv.pushContainmentProvenance, hInv.releaseSlotCoherent,
        hInv.releasedReceiptCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      intro _
      refine ⟨hSlotOld.1, by dsimp only; decide, fun m hm => ?_⟩
      rw [hMode] at hm; cases hm
      exact ⟨fun _ => ⟨hHolds, staged_of_active_and_prov mode hActTr hProv⟩,
        fun hne => False.elim (hne rfl)⟩
    · cases hAct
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
      · rename_i hgs
        have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
        rw [step_sendSucceeded] at hAct
        split at hAct
        · rename_i hga
          have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
          have hAtt23 : w1.client.att = 2 ∨ w1.client.att = 3 := by
            rcases hgc.2.2 with ⟨h2, _⟩ | h3
            · exact .inl h2
            · exact .inr h3
          have hAttPos : w1.client.attempts > 0 :=
            hIcProps.attAttempts (by rcases hAtt23 with h2 | h3 <;> omega)
          have hSt1 : w1.srv.st = 1 := hgs.2.2.2.2.2.1.2.1
          have hActOld := hInv.activeCoherent ⟨hgc.1, hAtt23⟩
          have hSlotOld := hInv.slotCoherent ⟨hgc.1, hAtt23, hSt1⟩
          have hStg := ((hSlotOld.2.2 mode hMode).1 hga).2
          have hModeCt : mode.isContained = w1.srv.ct := by
            rcases hActOld with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, hCtEq, m0, _, hSrvM, hMCt, _, _⟩
            · exfalso; rcases hgs.2.2.2.2.2.2.2.2.2.2.1 with ⟨h1, _⟩ | h2 <;> omega
            · omega
            · rw [hMode] at hSrvM; cases hSrvM; rw [hCtEq, hMCt]
          refine ⟨hIc', hInv.psInv, hCs', hInv.rsInv, hSi', hInv.foreignPreserved,
            hInv.attemptSound, hInv.srvModeSound, ?_, by simp, by simp,
            by intro hst; have := hInv.stagedOnlyWhenOpen hst; rcases hAtt23 with h2 | h3 <;> rcases this.2 with h0 | h4 | h5 <;> omega,
            hInv.receiptKeyLe, hInv.pendingRetireLt, by simp, by simp, by simp, by simp, by simp,
            by simp, by simp, by simp, by simp, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
          intro _
          exact ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos,
            confirmed_of_staged mode w1.srv.ct hModeCt hStg⟩
        · cases hAct
      · cases hSrv
    · cases hCli
  | confirmCommittedResponseLost mode hMode hPend hHolds hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_confirm] at hSrv
    split at hSrv
    · rename_i hgs
      have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      have hAttPos : w1.client.attempts > 0 :=
        hIcProps.attAttempts (by rcases hPend.2.1 with h2 | h3 <;> omega)
      have hSt1 : w1.srv.st = 1 := hgs.2.2.2.2.2.1.2.1
      have hActOld := hInv.activeCoherent ⟨hPend.1, hPend.2.1⟩
      have hSlotOld := hInv.slotCoherent ⟨hPend.1, hPend.2.1, hSt1⟩
      have hStg := ((hSlotOld.2.2 mode hMode).1 hPend.2.2).2
      have hModeCt : mode.isContained = w1.srv.ct := by
        rcases hActOld with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, hCtEq, m0, _, hSrvM, hMCt, _, _⟩
        · exfalso; rcases hgs.2.2.2.2.2.2.2.2.2.2.1 with ⟨h1, _⟩ | h2 <;> omega
        · omega
        · rw [hMode] at hSrvM; cases hSrvM; rw [hCtEq, hMCt]
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, ?_, by simp [hPend.1], by simp [hPend.1],
        hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt, ?_, ?_, ?_, ?_, ?_,
        by simp, by simp, ?_, by simp, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro _
        exact ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos,
          confirmed_of_staged mode w1.srv.ct hModeCt hStg⟩
      · intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hPend.2.1 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega
      · intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hPend.2.1 with h2 | h3 <;> omega
      · intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hPend.2.1 with h2 | h3 <;> omega
      · intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hPend.2.1 with h2 | h3 <;> omega
      · intro _; left; rfl
      · intro hact; exact ⟨(hInv.releaseSlotCoherent hact).1, by simp⟩
    · cases hSrv
  | sendConfirmUncertain hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    rw [step_sendUncertain] at hAct
    split at hAct
    · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      exact ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
        hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
        hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hAct
  | sendConfirmKnownFail hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    rw [step_sendKnownFailure] at hAct
    split at hAct
    · rename_i hga
      have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      refine ⟨hInv.icInv, hInv.psInv, hCs', hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, ?_, hInv.activeCoherent, ?_,
        hInv.pushContainmentProvenance, hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro hp; have := (hInv.preparedSlotsIdle hp).2.2.1; omega
      · intro hact
        obtain ⟨hPs, _, hTr⟩ := hInv.slotCoherent hact
        refine ⟨hPs, by dsimp only; decide, fun m hm => ⟨by simp, fun _ => ?_⟩⟩
        exact active_of_staged m ((hTr m hm).1 hga).2
    · cases hAct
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
        fun hst => False.elim (hNoSt hst), hInv.receiptKeyLe, hInv.pendingRetireLt,
        by simp, by simp, by simp, by simp, by simp, by simp, by simp, by simp, by simp,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hCli
  | stageRelease mode reason _ hGuard _ hSrv hCli hAct =>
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
          hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, productionRetireGuard_lt6 hGuard,
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hgc.2.1 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hgc.2.1 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hgc.2.1 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hgc.2.1 with h2 | h3 <;> omega,
          fun _ => hInv.activeCoherent ⟨hgc.1, hgc.2.1⟩,
          fun hact => hInv.slotCoherent ⟨hgc.1, hgc.2.1, hact.2.2⟩,
          fun hact => hInv.pushContainmentProvenance ⟨hgc.1, hgc.2.1, hact.2.2⟩, ?_,
          by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hSrv.1; omega,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
        intro _; exact ⟨by simp, by simp⟩
      · cases hAct
    · cases hCli
  | sendReleaseOk reason hRel hReason hSrv hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_release] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      rw [step_sendSucceeded] at hAct
      split at hAct
      · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
        have hActPair := hIcProps.releasingActive hRel.2
        have hReasonLt : reason < 6 := by
          split at hReason
          · rw [hReason]; exact hInv.pendingRetireLt
          · obtain ⟨_, _, hG, _⟩ := hReason; exact productionRetireGuard_lt6 hG
        refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hRs', hSi', hInv.foreignPreserved,
          hInv.attemptSound, hInv.srvModeSound, ?_, by simp [hRel.1], by simp [hRel.1],
          hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hReasonLt,
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          ?_, by simp, by simp, ?_, fun _ => .inl rfl,
          hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
        · intro h3; dsimp only at h3; split at h3 <;> omega
        · intro _; right; left; refine ⟨rfl, ?_⟩; dsimp only; split <;> omega
        · intro _; exact ⟨by simp [hRel.2], by simp⟩
      · cases hAct
    · cases hSrv
  | releaseCommittedResponseLost hRel hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    rw [ServerIntegration.step_release] at hSrv
    split at hSrv
    · have hEqS := ServerIntegration.enc_inj (Option.some.inj hSrv).symm; subst hEqS
      have hActPair := hIcProps.releasingActive hRel.2.1
      refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hSi', hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, ?_, by simp [hRel.1], by simp [hRel.1],
        hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
        ?_, by simp, by simp, ?_, ?_, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro h3; dsimp only at h3; split at h3 <;> omega
      · intro _; right; left; refine ⟨rfl, ?_⟩; dsimp only; split <;> omega
      · intro _; exact ⟨by simp [hRel.2.1], by simp⟩
      · intro _; right; exact ⟨hRel.2.1, hRel.2.2, w1.srv.rev + 1, rfl⟩
    · cases hSrv
  | replayReleaseReceipt _ hRel hSrvRel hSlotPend _ _ hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    rw [step_sendSucceeded] at hAct
    simp only [hSlotPend, ↓reduceIte] at hAct
    have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
    refine ⟨hInv.icInv, hInv.psInv, hInv.csInv, hRs', hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
      hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent,
      by intro ⟨_, h1⟩; dsimp only at h1; rcases hRel.2.1 with h2 | h3 <;> omega,
      (fun _ => .inr (.inl hSrvRel)), by intro ⟨_, _, hSt1⟩; dsimp only at hSt1; have := hSrvRel.1; omega,
      by intro ⟨_, _, hSt1⟩; dsimp only at hSt1; have := hSrvRel.1; omega,
      by intro _; exact ⟨by simp [hRel.2.2], by intro ⟨_, hSt1⟩; dsimp only at hSt1; have := hSrvRel.1; omega⟩,
      fun _ => .inl rfl, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
  | sendReleaseUncertain _ hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    rw [step_sendUncertain] at hAct
    split at hAct
    · have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
      exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hRs', hInv.siInv, hInv.foreignPreserved,
        hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt,
        hInv.openNotValid, hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle,
        hInv.activeCoherent, hInv.slotCoherent, hInv.pushContainmentProvenance,
        hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    · cases hAct
  | sendReleaseKnownFail hNotComm hAct hCli =>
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
          hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, (by dsimp only; decide),
          by intro ⟨_, ho⟩; simp only at ho; exfalso; rcases hActPair.2 with h2 | h3 <;> rcases ho with h0 | h4 | h5 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          by intro ⟨_, h1⟩; simp only at h1; exfalso; rcases hActPair.2 with h2 | h3 <;> omega,
          fun _ => hInv.activeCoherent hActPair,
          fun hact => hInv.slotCoherent ⟨hActPair.1, hActPair.2, hact.2.2⟩,
          fun hact => hInv.pushContainmentProvenance ⟨hActPair.1, hActPair.2, hact.2.2⟩, ?_,
          by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega,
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
        hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, (by dsimp only; decide),
        ?_, hInv.preparedMode, ?_, hInv.preparedSlotsIdle, hInv.activeCoherent, hInv.slotCoherent,
        hInv.pushContainmentProvenance, hInv.releaseSlotCoherent, hInv.releasedReceiptCoherent,
        hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
      · intro ho; exact ⟨by simp [ServerIntegration.Valid], (hInv.openNotValid ho).2⟩
      · intro hp
        rcases hInv.preparedCoherent hp with ⟨_, hPh, hNe⟩ | hRec
        · left; exact ⟨by simp [ServerIntegration.Valid], hPh, hNe⟩
        · right; exact hRec
    · cases hSrv
  | retireAttempt hEnded _ _ hCli =>
    dsimp only at hCli
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_retire] at hCli
    split at hCli
    · rename_i hgc
      have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
      refine ⟨hIc', IntegrationAction.init _, IntegrationAction.init _, IntegrationAction.init _,
        hInv.siInv, hInv.foreignPreserved, hInv.attemptSound, hInv.srvModeSound,
        fun h3 => False.elim (hEnded.2 h3), by simp [hgc.1], by simp [hgc.1],
        by intro _; exact ⟨hgc.1, .inr (.inl rfl)⟩, hInv.receiptKeyLe, (by dsimp only; decide),
        ?_, by simp, by simp, by simp, by simp, by simp, by simp, by simp, by simp,
        hInv.stagedSound, by simp, ?_⟩
      · intro _; exact ⟨by simp [ServerIntegration.Valid, hEnded.1], hEnded.2⟩
      · intro t m hc; exact carried_of_pinned hInv.pinnedSound hc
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
        by simp, hInv.receiptKeyLe, (by dsimp only; decide), by simp, by simp, by simp, by simp,
        by simp, by simp, by simp, by simp, by simp, by simp, by simp, by simp⟩
    · cases hCli
  | restartInvocation sameProcess hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_newInvocation] at hCli
    have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
    refine ⟨hIc', hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      hInv.cleanedNoRefs, hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, (by dsimp only; decide),
      hInv.openNotValid, ?_, hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.slotCoherent, hInv.pushContainmentProvenance, hInv.releaseSlotCoherent,
      hInv.releasedReceiptCoherent, hInv.stagedSound, hInv.pinnedSound, hInv.carriedSound⟩
    intro hp
    obtain ⟨mode, hAM, hMC, hMA, _, hCF, hEF, hDF, hPS, hIT⟩ := hInv.preparedMode hp
    refine ⟨mode, hAM, hMC, hMA, ?_, hCF, hEF, hDF, hPS, hIT⟩
    have h1 : w1.client.att = 1 := hp.2
    simp [h1]
  | dropPinnedRefExternally _ =>
    exact ⟨hInv.icInv, hInv.psInv, hInv.csInv, hInv.rsInv, hInv.siInv, hInv.foreignPreserved,
      hInv.attemptSound, hInv.srvModeSound, hInv.integratedVerified, hInv.finishedNeedsReceipt,
      fun h2 => ⟨(hInv.cleanedNoRefs h2).1, rfl, (hInv.cleanedNoRefs h2).2.2⟩,
      hInv.stagedOnlyWhenOpen, hInv.receiptKeyLe, hInv.pendingRetireLt, hInv.openNotValid,
      hInv.preparedMode, hInv.preparedCoherent, hInv.preparedSlotsIdle, hInv.activeCoherent,
      hInv.slotCoherent, hInv.pushContainmentProvenance, hInv.releaseSlotCoherent,
      hInv.releasedReceiptCoherent, hInv.stagedSound, by simp, hInv.carriedSound⟩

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

import KanderFormal.Proofs.TargetRewriteModel
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration
open KanderFormal.Proofs.ProofKit

theorem step_target_monotone {tcb : ExternalTCB Commit} {b : Bounds} {st : Bool} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (h : JointStep tcb b st w1 w2) :
    tcb.Anc w1.targetHead w2.targetHead := by
  cases h with
  | externalAdvance _ _ hAnc _ | externalAdvanceLandsPush _ _ _ hAnc _ _ => exact hAnc
  | casPushSuccess mode hMode _ hNotCt _ hCas =>
    obtain ⟨hValid, _⟩ := hInv.attemptSound mode hMode.1
    rw [hCas]
    cases mode with
    | contained _ | replayed _ => cases hNotCt
    | fastForward _ | autoMerge _ _ => exact hValid.1
  | _ => exact tcb.anc_refl _

private theorem carried_of_pinned {tcb : ExternalTCB Commit} {w : World Commit}
    (hPin : ∀ t m, w.pinnedRef = some (t, m) →
      w.client.autoMerge = true ∧ w.client.mergeRef = 1 ∧
      tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t)
    {mr : Nat} {t m : Commit}
    (hc : (if mr = 2 then w.pinnedRef else none) = some (t, m)) :
    mr = 2 ∧ tcb.Anc t m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m t := by
  by_cases h2 : mr = 2
  · simp only [h2, ↓reduceIte] at hc
    obtain ⟨_, _, ht, hr, hst⟩ := hPin t m hc
    exact ⟨h2, ht, hr, hst⟩
  · simp [h2] at hc

private theorem active_att23_not_open {att : Nat} (h : att = 2 ∨ att = 3)
    (ho : att = 0 ∨ att = 4 ∨ att = 5) : False := by
  rcases h with rfl | rfl <;> rcases ho with h0 | h4 | h5 <;> omega

private theorem active_att23_not_one {att : Nat} (h : att = 2 ∨ att = 3) (h1 : att = 1) : False := by
  omega

private theorem inv_on_push_trace_update {tcb : ExternalTCB Commit} {b : Bounds} {w1 : World Commit}
    (hInv : JointInv tcb b w1) (mode : ContainmentMode Commit)
    (hMode : w1.attemptMode = some mode ∧ w1.srvMode = some mode)
    (hPhase : w1.client.op = 0 ∧ w1.client.att = 3 ∧ w1.client.rel = false ∧
      w1.credOk = true ∧ w1.scopeOk = true ∧
      w1.srv.st = 1 ∧ w1.srv.ph = 2 ∧ w1.srv.gen = w1.attemptGen)
    (hNotCt : mode.isContained = false)
    (hExtT : w1.externalPushLanded = true)
    (hDirF : w1.directConfirmObserved = false)
    (hCasF : w1.clientCasExecuted = false)
    (hCont : tcb.Anc (mode.pushCommit w1.reviewed) w1.targetHead)
    {cas' dir' : Bool} {ev : InFlightPush.Event}
    (hNewFlag : cas' = true ∨ w1.externalPushLanded = true)
    (hNewTr : ∀ (pred : Bool) (tr : List InFlightPush.Event),
      pred = true → tr = [.observe, .applyOld] →
      AttemptTraceActive mode cas' w1.externalPushLanded dir' pred (tr ++ [ev])) :
    JointInv tcb b { w1 with
      clientCasExecuted := cas'
      directConfirmObserved := dir'
      attemptTrace := w1.attemptTrace ++ [ev] } := by
  have hSlotOld := hInv.slotCoherent ⟨hPhase.1, .inr hPhase.2.1, hPhase.2.2.2.2.2.1⟩
  have hCsNot1 : w1.confirmSlot.status ≠ 1 := by
    intro h1
    have hStg := ((hSlotOld.2.2 mode hMode.2).1 h1).2
    rw [hCasF, hDirF] at hStg
    exact staged_not_unready mode hNotCt hStg
  have hActOld := (hSlotOld.2.2 mode hMode.2).2 hCsNot1
  rw [hCasF, hExtT, hDirF] at hActOld
  obtain ⟨hPredT, hTrEO⟩ := active_ext_unobserved_trace mode hNotCt hActOld
  preserve_inv { hInv with
    integratedVerified := by intro h3; dsimp only at h3; have := hPhase.2.2.2.2.2.2.1; omega,
    preparedMode := by intro ⟨_, h1⟩; dsimp only at h1; have := hPhase.2.1; omega,
    releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hPhase.2.2.2.2.2.1; omega,
    slotCoherent := by
      intro _
      refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      exact ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => hNewTr w1.predecessorSettled w1.attemptTrace hPredT hTrEO⟩,
    pushContainmentProvenance := by
      intro _
      refine ⟨by intro h1; dsimp only at h1; have := hPhase.2.2.2.2.2.2.1; omega, fun _ m hm _ => ?_⟩
      dsimp only at hm; rw [hMode.2] at hm; cases hm
      exact ⟨fun _ => hNewFlag, fun _ => hCont⟩ }

private theorem inv_on_claim_fail {tcb : ExternalTCB Commit} {b : Bounds} {w1 : World Commit} {c' : Ic}
    (hInv : JointInv tcb b w1)
    (hIc' : IntegrationClient.Inv (icParams b) (IntegrationClient.enc c'))
    (hNotActive : ¬ServerIntegration.Valid w1.srv ∧ w1.srv.ph ≠ 3)
    (hOp0 : c'.op = 0) (hAtt5 : c'.att = 5) :
    JointInv tcb b { w1 with
      client := c', carriedRef := if c'.mergeRef = 2 then w1.pinnedRef else none,
      pinnedRef := none, knownClaim := false, credOk := false, scopeOk := true,
      pendingRetireReason := 0, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
      releaseSlot := ⟨0, 0, 0, 0⟩, prePushApproved := false, clientCasExecuted := false,
      externalPushLanded := false, directConfirmObserved := false,
      predecessorSettled := true, attemptTrace := [] } := by
  preserve_inv { hInv with
    icInv := hIc',
    psInv := IntegrationAction.init _, csInv := IntegrationAction.init _, rsInv := IntegrationAction.init _,
    integratedVerified := fun h3 => False.elim (hNotActive.2 h3),
    finishedNeedsReceipt := by simp [hOp0],
    cleanedNoRefs := by simp [hOp0],
    stagedOnlyWhenOpen := by intro _; exact ⟨hOp0, .inr (.inr hAtt5)⟩,
    pendingRetireLt := by dsimp only; decide,
    openNotValid := fun _ => hNotActive,
    preparedMode := by simp [hAtt5], preparedCoherent := by simp [hAtt5], preparedSlotsIdle := by simp [hAtt5],
    activeCoherent := by simp [hAtt5], slotCoherent := by simp [hAtt5],
    pushContainmentProvenance := by simp [hAtt5], releaseSlotCoherent := by simp [hAtt5],
    releasedReceiptCoherent := by simp [hAtt5], pinnedSound := by simp,
    carriedSound := fun t m hc => carried_of_pinned hInv.pinnedSound hc }

theorem initialWorld_inv (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat) :
    JointInv tcb b (initialWorld reviewed t0 budget) := by
  constructor
  · exact IntegrationClient.init (icParams b)
  · exact IntegrationAction.init (iaParams b)
  · exact IntegrationAction.init (iaParams b)
  · exact IntegrationAction.init (iaParams b)
  · exact ServerIntegration.init (siParams b)
  · intro c hc; simp [initialWorld] at hc; subst hc; exact tcb.anc_refl _
  · intro m hm; simp [initialWorld] at hm
  · intro m hm; simp [initialWorld] at hm
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro h; simp [initialWorld] at h
  · intro k g r h; simp [initialWorld] at h
  · dsimp [initialWorld]; decide
  · intro _; exact ⟨by simp [initialWorld, ServerIntegration.Valid], by simp [initialWorld]⟩
  all_goals intros; simp [initialWorld] at *

theorem jointStep_preserves_inv {tcb : ExternalTCB Commit} {b : Bounds} {st : Bool} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (h : JointStep tcb b st w1 w2) : JointInv tcb b w2 := by
  have hMono : tcb.Anc w1.targetHead w2.targetHead := step_target_monotone hInv h
  obtain ⟨_, hEncIc, _, _, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have hIcEq := IntegrationClient.enc_inj hEncIc
  subst hIcEq
  have hIcProps := hInv.icInv.2 w1.client rfl
  cases h with
  | externalAdvance t' _ hAnc hNotFirstLand =>
    preserve_inv { hInv with
      foreignPreserved := by
        intro c hc; rcases List.mem_cons.mp hc with rfl | hc'
        · exact tcb.anc_refl _
        · exact tcb.anc_trans (hInv.foreignPreserved c hc') hAnc,
      attemptSound := fun m hm => let ⟨hv, ha⟩ := hInv.attemptSound m hm; ⟨hv, tcb.anc_trans ha hAnc⟩,
      srvModeSound := fun m hm => let ⟨hv, ha⟩ := hInv.srvModeSound m hm; ⟨hv, tcb.anc_trans ha hAnc⟩,
      integratedVerified := fun h3 =>
        let ⟨t, m, ht, hm, hv, ha, hat, htr⟩ := hInv.integratedVerified h3
        ⟨t, m, ht, hm, hv, tcb.anc_trans ha hAnc, hat, htr⟩,
      slotCoherent := fun hact =>
        let ⟨hPs, hCs, hTr⟩ := hInv.slotCoherent hact
        ⟨hPs, hCs, fun mode hm => ⟨fun h1 =>
          let ⟨hVal, hStg⟩ := (hTr mode hm).1 h1
          ⟨validConfirmedContainment_mono hVal hAnc, hStg⟩, (hTr mode hm).2⟩⟩,
      pushContainmentProvenance := by
        intro hact
        obtain ⟨hPh1, hPh2⟩ := hInv.pushContainmentProvenance hact
        refine ⟨hPh1, fun h2 mode hm hNotCt => ⟨fun hAncT => ?_, fun hFlag => tcb.anc_trans ((hPh2 h2 mode hm hNotCt).mpr hFlag) hAnc⟩⟩
        dsimp only at hact h2
        have hAtt3 : w1.client.att = 3 := by
          rcases hInv.activeCoherent ⟨hact.1, hact.2.1⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, _, _, _, _, _, _, ⟨_, h1⟩ | ⟨h3, _, _⟩⟩ <;> omega
        cases hce : w1.clientCasExecuted
        · cases hee : w1.externalPushLanded
          · exact False.elim (hNotFirstLand mode ⟨hact.1, hAtt3, hact.2.2, h2, hm, hNotCt, hce, hee⟩ hAncT)
          · exact .inr rfl
        · exact .inl rfl }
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
        simp [AttemptTraceStagedConfirm] at hStg
    have hActOld := (hSlotOld.2.2 mode hSrvM).2 hCsNot1
    rw [hCasF, hExtF] at hActOld
    obtain ⟨hDirF, _, hTrObs⟩ := active_fresh_trace mode hNotCt hActOld
    preserve_inv { hInv with
      foreignPreserved := by
        intro c hc; rcases List.mem_cons.mp hc with rfl | hc'
        · exact tcb.anc_refl _
        · exact tcb.anc_trans (hInv.foreignPreserved c hc') hAnc,
      attemptSound := fun m hm => let ⟨hv, ha⟩ := hInv.attemptSound m hm; ⟨hv, tcb.anc_trans ha hAnc⟩,
      srvModeSound := fun m hm => let ⟨hv, ha⟩ := hInv.srvModeSound m hm; ⟨hv, tcb.anc_trans ha hAnc⟩,
      integratedVerified := by intro h3; dsimp only at h3; omega,
      preparedMode := by intro ⟨_, h1⟩; dsimp only at h1; omega,
      releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega,
      slotCoherent := by
        intro _
        refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
        dsimp only at hm; rw [hSrvM] at hm; cases hm
        refine ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => ?_⟩
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ | autoMerge _ _ => exact .inr (.inl ⟨hCasF, rfl, hDirF, rfl, by simp [hTrObs]⟩),
      pushContainmentProvenance := by
        intro _
        refine ⟨by intro h1; dsimp only at h1; omega, fun _ m hm _ => ?_⟩
        dsimp only at hm; rw [hSrvM] at hm; cases hm
        exact ⟨fun _ => .inr rfl, fun _ => hLands⟩ }
  | prePushProceedApprove | prepConflictAbort | casPushRejectedByMove | saveCredential | loseCredentialExternally | invalidateScope =>
    preserve_inv hInv
  | prePushDirectConfirmObserve mode hMode hPhase hNotCt hExtReady hCont _ =>
    exact inv_on_push_trace_update hInv mode hMode hPhase hNotCt hExtReady.2.1 hExtReady.2.2.1 hExtReady.2.2.2 hCont
      (.inr hExtReady.2.1) fun _ _ hPredT hTrEO => by
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ | autoMerge _ _ => exact .inr (.inr (.inl ⟨hExtReady.2.2.2, hExtReady.2.1, rfl, hPredT, by simp [hTrEO]⟩))
  | casPushRejectedContained mode hMode hPhase hNotCt hExtReady _ hCont _ =>
    exact inv_on_push_trace_update hInv mode hMode hPhase hNotCt hExtReady.2.1 hExtReady.2.2.1 hExtReady.2.2.2 hCont
      (.inl rfl) fun _ _ hPredT hTrEO => by
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ | autoMerge _ _ => exact .inr (.inr (.inr (.inl ⟨rfl, hExtReady.2.1, hExtReady.2.2.1, hPredT, by simp [hTrEO]⟩)))
  | settlePredecessorPush hCas hUnsettled =>
    preserve_inv { hInv with
      integratedVerified := fun h3 => by
        obtain ⟨t, m, ht, hm, hv, ha, hat, htr⟩ := hInv.integratedVerified h3
        rw [hCas, hUnsettled] at htr
        exact ⟨t, m, ht, hm, hv, ha, hat, by rw [hCas]; exact confirmed_settle_pred m w1.srv.ct htr⟩,
      preparedMode := fun hp => (by
        obtain ⟨_, _, _, _, _, hCasF, _, _, _, _⟩ := hInv.preparedMode hp
        rw [hCas] at hCasF; cases hCasF),
      slotCoherent := fun hact => (by
        obtain ⟨hPs, hCs, hTr⟩ := hInv.slotCoherent hact
        refine ⟨hPs, hCs, fun m hm => ⟨fun h1 => ?_, fun hne => ?_⟩⟩
        · obtain ⟨hv, hStg⟩ := (hTr m hm).1 h1
          rw [hCas, hUnsettled] at hStg
          exact ⟨hv, by rw [hCas]; exact staged_settle_pred m hStg⟩
        · have hAct := (hTr m hm).2 hne
          rw [hCas, hUnsettled] at hAct
          rw [hCas]; exact active_settle_pred m hAct) }
  | prepTargetMoved hStep =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hStep
    unpack_step step_prepTargetMoved using IntegrationClient.enc_inj at hStep with hg
    preserve_inv { hInv with
      icInv := hIc', finishedNeedsReceipt := by simp [hg.1], cleanedNoRefs := by simp [hg.1],
      stagedOnlyWhenOpen := by simp, stagedSound := by simp, carriedSound := by simp,
      pinnedSound := fun t m hp => by
        obtain ⟨_, hmr1, _, _, _⟩ := hInv.pinnedSound t m hp
        have := (hIcProps.pinnedValid hmr1).2
        rcases hg.2.1 with h0 | h4 | h5 <;> rcases this with h1 | h2 | h3 <;> omega }
  | stageAutoMergeRef t m adopt hOpen _ _ _ hValid =>
    preserve_inv { hInv with
      cleanedNoRefs := by intro h2; simp [hOpen.1] at h2,
      stagedOnlyWhenOpen := fun _ => hOpen,
      stagedSound := fun _ _ hs => by cases hs; exact hValid }
  | abortStagedPrepRef t m _ =>
    preserve_inv { hInv with
      cleanedNoRefs := fun h2 => ⟨rfl, (hInv.cleanedNoRefs h2).2⟩,
      stagedOnlyWhenOpen := by simp, stagedSound := by simp }
  | commitPreparedAttempt mode adopt hAtHead hValid _ _ hStep =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hStep
    unpack_step step_prepare using IntegrationClient.enc_inj at hStep with hg
    have hOpenNV := hInv.openNotValid ⟨hg.1, hg.2.1⟩
    preserve_inv { hInv with
      icInv := hIc',
      psInv := IntegrationAction.init _, csInv := IntegrationAction.init _, rsInv := IntegrationAction.init _,
      attemptSound := fun m hm => by cases hm; rw [hAtHead]; exact ⟨hValid, tcb.anc_refl _⟩,
      integratedVerified := fun h3 => False.elim (hOpenNV.2 h3),
      finishedNeedsReceipt := by intro ho; simp [hg.1] at ho,
      cleanedNoRefs := by intro ho; simp [hg.1] at ho,
      stagedOnlyWhenOpen := by simp,
      receiptKeyLe := fun k g r hr => by have := hInv.receiptKeyLe k g r hr; dsimp only; omega,
      pendingRetireLt := by dsimp only; decide, openNotValid := by simp,
      preparedMode := fun _ => ⟨mode, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩,
      preparedCoherent := fun _ => .inl ⟨hOpenNV.1, hOpenNV.2, fun k g r hr => by have := hInv.receiptKeyLe k g r hr; dsimp only; omega⟩,
      preparedSlotsIdle := fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩,
      activeCoherent := by simp, slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := by simp, releasedReceiptCoherent := by simp,
      stagedSound := by simp, carriedSound := by simp,
      pinnedSound := fun t m hp => by
        cases mode with
        | autoMerge t0 m0 => cases hp; exact ⟨rfl, rfl, hValid.1, hValid.2.1, hValid.2.2⟩
        | contained _ | fastForward _ | replayed _ => cases hp }
  | serverCommitClaim hPrep hFreshKey hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step ServerIntegration.step_claim using ServerIntegration.enc_inj at hSrv
    preserve_inv { hInv with
      siInv := hSi', srvModeSound := hInv.attemptSound,
      integratedVerified := by simp,
      finishedNeedsReceipt := by simp [hPrep.1], cleanedNoRefs := by simp [hPrep.1],
      receiptKeyLe := fun k g r hr => by cases hr; exact Nat.le_refl _,
      openNotValid := fun ⟨_, ho⟩ => by simp only [hPrep.2] at ho; rcases ho with h0 | h4 | h5 <;> omega,
      preparedCoherent := fun _ => .inr ⟨w1.srv.rev + 1, rfl, rfl, rfl, rfl, rfl, rfl⟩,
      activeCoherent := fun ⟨_, ha⟩ => False.elim (active_att23_not_one ha hPrep.2),
      slotCoherent := fun ⟨_, ha, _⟩ => False.elim (active_att23_not_one ha hPrep.2),
      pushContainmentProvenance := fun ⟨_, ha, _⟩ => False.elim (active_att23_not_one ha hPrep.2),
      releaseSlotCoherent := fun ⟨_, ha⟩ => False.elim (active_att23_not_one ha hPrep.2),
      releasedReceiptCoherent := fun ⟨_, ha, _⟩ => False.elim (active_att23_not_one ha hPrep.2) }
  | clientPersistClaim r hReceipt hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_claim (icParams b) _ hMrLt using IntegrationClient.enc_inj at hCli with hgc
    have hAtt1 : w1.client.att = 1 := by rcases hgc.2 with ⟨_, h1⟩ | ⟨h, _⟩; exact h1; cases h
    obtain ⟨mode, hAttMode, hModeCt, hModeAm, _, hCasF, hExtF, hDirF, hPredEq, hInitTr⟩ :=
      hInv.preparedMode ⟨hgc.1, hAtt1⟩
    rcases hInv.preparedCoherent ⟨hgc.1, hAtt1⟩ with ⟨_, _, hNe⟩ | ⟨r', hRec', hSrvEq, hSt1, hAu1, hCt, hPh1⟩
    · exact False.elim (hNe w1.attemptKey w1.srv.gen r hReceipt rfl)
    · have ⟨hPs0, _, hCs0, _, hRs0, _⟩ := hInv.preparedSlotsIdle ⟨hgc.1, hAtt1⟩
      preserve_inv { hInv with
        icInv := hIc', finishedNeedsReceipt := by simp [hgc.1], cleanedNoRefs := by simp [hgc.1],
        stagedOnlyWhenOpen := fun hst => by have := hInv.stagedOnlyWhenOpen hst; rcases this.2 with h0 | h4 | h5 <;> omega,
        openNotValid := by simp, preparedMode := by simp, preparedCoherent := by simp, preparedSlotsIdle := by simp,
        activeCoherent := fun _ => .inr (.inr ⟨hSt1, rfl, rfl, hAu1, hCt, mode, hAttMode,
          by rw [hSrvEq, hAttMode], hModeCt, hModeAm, .inl ⟨rfl, hPh1⟩⟩),
        slotCoherent := by
          intro _
          refine ⟨fun _ => by dsimp only; omega, by dsimp only; omega, fun m hm => ?_⟩
          rw [hSrvEq, hAttMode] at hm; cases hm
          exact ⟨fun h1 => by dsimp only at h1; omega, fun _ => by rw [hCasF, hExtF, hDirF, hPredEq, hInitTr]; exact initTrace_active mode⟩,
        pushContainmentProvenance := fun _ => ⟨fun _ => ⟨hCasF, hExtF, hDirF⟩, fun h2 => by dsimp only at h2; omega⟩,
        releaseSlotCoherent := fun _ => ⟨fun _ => .inl hRs0, by simp⟩,
        releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega }
  | claimFail hNotActive _ hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_claim (icParams b) _ hMrLt using IntegrationClient.enc_inj at hCli with hgc
    exact inv_on_claim_fail hInv hIc' hNotActive hgc.1 rfl
  | claimRefreshOk hNotActive _ hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_claimRefresh (icParams b) _ hMrLt using IntegrationClient.enc_inj at hCli with hgc
    have hAtt1 : w1.client.att = 1 := by rcases hgc.2.2 with ⟨_, h1⟩ | ⟨h, _⟩; exact h1; cases h
    preserve_inv { hInv with
      icInv := hIc', finishedNeedsReceipt := by simp [hgc.1], cleanedNoRefs := by simp [hgc.1],
      receiptKeyLe := fun k g r hr => by have := hInv.receiptKeyLe k g r hr; dsimp only; omega,
      preparedCoherent := fun _ => .inl ⟨hNotActive.1, hNotActive.2, fun k g r hr => by have := hInv.receiptKeyLe k g r hr; dsimp only; omega⟩,
      releasedReceiptCoherent := by intro ⟨_, ha, _⟩; simp [hAtt1] at ha }
  | claimRefreshFail hNotActive _ hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_claimRefresh (icParams b) _ hMrLt using IntegrationClient.enc_inj at hCli with hgc
    exact inv_on_claim_fail hInv hIc' hNotActive hgc.1 rfl
  | stagePushing hActive hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    unpack_step step_stageCall using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with
      psInv := hPs',
      preparedSlotsIdle := by intro ⟨_, h1⟩; simp [hActive.2.1] at h1,
      slotCoherent := fun hact => let ⟨_, hCs, hTr⟩ := hInv.slotCoherent hact; ⟨fun _ => by dsimp only; decide, hCs, hTr⟩ }
  | sendPushingOk mode hMode hObsMatch hRel _ hSrv hAct hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step step_enterPushing using IntegrationClient.enc_inj at hCli with hgc
    unpack_step ServerIntegration.step_pushing using ServerIntegration.enc_inj at hSrv with hgs
    have hRsOld := hInv.releaseSlotCoherent ⟨hgc.1, .inl hgc.2.1⟩
    have hSt1 : w1.srv.st = 1 := hgs.2.2.2.2.2.1.2.1
    have hAu1 : w1.srv.au = 1 := hgs.2.2.2.2.2.2.1.2.1.symm
    have hGen : w1.srv.gen = w1.attemptGen := hgs.2.2.2.2.2.1.2.2.1.symm
    have hPh1Old : w1.srv.ph = 1 := hgs.2.2.2.2.2.2.2.2.2.2.2.1
    have hSlotOld := hInv.slotCoherent ⟨hgc.1, .inl hgc.2.1, hSt1⟩
    rcases hInv.activeCoherent ⟨hgc.1, .inl hgc.2.1⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, _, m0, hAttM, hSrvM, hMCt, hMAm, _⟩
    · omega
    · omega
    · preserve_inv { hInv with
        icInv := hIc', psInv := hPs', siInv := hSi',
        integratedVerified := by simp, finishedNeedsReceipt := by simp [hgc.1], cleanedNoRefs := by simp [hgc.1],
        stagedOnlyWhenOpen := fun hst => by have := hInv.stagedOnlyWhenOpen hst; rcases this.2 with h0 | h4 | h5 <;> omega,
        openNotValid := by simp, preparedMode := by simp, preparedCoherent := by simp, preparedSlotsIdle := by simp,
        activeCoherent := fun _ => .inr (.inr ⟨hSt1, hGen, rfl, hAu1, by simp [hgs.2.2.2.2.2.2.2.2.2.2.1, hgc.2.2],
          m0, hAttM, hSrvM, hMCt, hMAm, .inr ⟨rfl, rfl, by rw [hMCt, hgc.2.2]⟩⟩),
        slotCoherent := fun _ => ⟨by simp, hSlotOld.2.1, hSlotOld.2.2⟩,
        pushContainmentProvenance := by
          intro _
          have ⟨hCF, hEF, _⟩ := (hInv.pushContainmentProvenance ⟨hgc.1, .inl hgc.2.1, hSt1⟩).1 hPh1Old
          refine ⟨by intro h1; dsimp only at h1; omega, fun _ m hm hNotCt => ?_⟩
          dsimp only at hm; rw [hMode] at hm; cases hm
          exact ⟨fun hAnc => False.elim (validPreparedMode_not_contained (hInv.srvModeSound mode hMode).1 hNotCt (by rwa [hObsMatch] at hAnc)),
            fun hOr => by rcases hOr with hc | he <;> simp_all⟩,
        releaseSlotCoherent := fun _ => ⟨fun hr => hRsOld.1 hr, fun ⟨hr, _⟩ => by simp [hRel] at hr⟩,
        releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega }
  | sendPushingUncertain hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    unpack_step step_sendUncertain using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with psInv := hPs' }
  | sendPushingKnownFail hAct =>
    have hPs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.psInv hAct
    unpack_step step_sendKnownFailure using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with
      psInv := hPs',
      preparedSlotsIdle := fun hp => by have := (hInv.preparedSlotsIdle hp).1; omega,
      slotCoherent := fun hact => let ⟨_, hCs, hTr⟩ := hInv.slotCoherent hact; ⟨fun _ => by dsimp only; decide, hCs, hTr⟩ }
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
    preserve_inv { hInv with
      foreignPreserved := fun c hc => tcb.anc_trans (hInv.foreignPreserved c hc) hMono,
      attemptSound := fun m hm => let ⟨hv, ha⟩ := hInv.attemptSound m hm; ⟨hv, tcb.anc_trans ha hMono⟩,
      srvModeSound := fun m hm => let ⟨hv, ha⟩ := hInv.srvModeSound m hm; ⟨hv, tcb.anc_trans ha hMono⟩,
      integratedVerified := by intro h3; dsimp only at h3; have := hPhase.2.2.2.2.2.2.1; omega,
      preparedMode := by intro ⟨_, h1⟩; dsimp only at h1; have := hPhase.2.1; omega,
      releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hPhase.2.2.2.2.2.1; omega,
      slotCoherent := by
        intro _
        refine ⟨hSlotOld.1, hSlotOld.2.1, fun m hm => ?_⟩
        dsimp only at hm; rw [hMode.2] at hm; cases hm
        refine ⟨fun h1 => False.elim (hCsNot1 h1), fun _ => ?_⟩
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ | autoMerge _ _ => exact .inr (.inr (.inr (.inr (.inl ⟨rfl, hFresh.2.2.1, hDirF, hPredF, by simp [hTrObs]⟩)))),
      pushContainmentProvenance := by
        intro _
        refine ⟨by intro h1; dsimp only at h1; have := hPhase.2.2.2.2.2.2.1; omega, fun _ m hm _ => ?_⟩
        dsimp only at hm; rw [hMode.2] at hm; cases hm
        exact ⟨fun _ => .inl rfl, fun _ => tcb.anc_refl _⟩ }
  | observeConfirmMove _ _ _ _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    unpack_step step_observeConfirmMove using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with csInv := hCs' }
  | stageConfirm mode hMode hPhase hHolds hProv _ hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    unpack_step step_stageCall using IntegrationAction.enc_inj at hAct with hga
    have hAtt23 : w1.client.att = 2 ∨ w1.client.att = 3 := by rcases hPhase.2.2.2.1 with ⟨h2, _⟩ | h3; exact .inl h2; exact .inr h3
    have hSlotOld := hInv.slotCoherent ⟨hPhase.1, hAtt23, hPhase.2.2.2.2.1⟩
    have hActTr := (hSlotOld.2.2 mode hMode).2 (by rcases hga.1 with h0 | h3 <;> omega)
    preserve_inv { hInv with
      csInv := hCs',
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hAtt23 h1),
      slotCoherent := by
        intro _
        refine ⟨hSlotOld.1, by dsimp only; decide, fun m hm => ?_⟩
        rw [hMode] at hm; cases hm
        exact ⟨fun _ => ⟨hHolds, staged_of_active_and_prov mode hActTr hProv⟩, fun hne => False.elim (hne rfl)⟩ }
  | sendConfirmOk mode hMode hHolds hSrv hAct hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step step_confirmOk using IntegrationClient.enc_inj at hCli with hgc
    unpack_step ServerIntegration.step_confirm using ServerIntegration.enc_inj at hSrv with hgs
    unpack_step step_sendSucceeded using IntegrationAction.enc_inj at hAct with hga
    have hAtt23 : w1.client.att = 2 ∨ w1.client.att = 3 := by rcases hgc.2.2 with ⟨h2, _⟩ | h3; exact .inl h2; exact .inr h3
    have hAttPos : w1.client.attempts > 0 := hIcProps.attAttempts (by rcases hAtt23 with h2 | h3 <;> omega)
    have hSt1 : w1.srv.st = 1 := hgs.2.2.2.2.2.1.2.1
    have hStg := (((hInv.slotCoherent ⟨hgc.1, hAtt23, hSt1⟩).2.2 mode hMode).1 hga).2
    have hModeCt : mode.isContained = w1.srv.ct := by
      rcases hInv.activeCoherent ⟨hgc.1, hAtt23⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, hCtEq, m0, _, hSrvM, hMCt, _, _⟩
      · exfalso; rcases hgs.2.2.2.2.2.2.2.2.2.2.1 with ⟨h1, _⟩ | h2 <;> omega
      · omega
      · rw [hMode] at hSrvM; cases hSrvM; rw [hCtEq, hMCt]
    preserve_inv { hInv with
      icInv := hIc', csInv := hCs', siInv := hSi',
      integratedVerified := fun _ => ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos,
        confirmed_of_staged mode w1.srv.ct hModeCt hStg⟩,
      finishedNeedsReceipt := by simp, cleanedNoRefs := by simp,
      stagedOnlyWhenOpen := fun hst => False.elim (active_att23_not_open hAtt23 (hInv.stagedOnlyWhenOpen hst).2),
      openNotValid := by simp, preparedMode := by simp, preparedCoherent := by simp, preparedSlotsIdle := by simp,
      activeCoherent := by simp, slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := by simp, releasedReceiptCoherent := by simp }
  | confirmCommittedResponseLost mode hMode hPend hHolds hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step ServerIntegration.step_confirm using ServerIntegration.enc_inj at hSrv with hgs
    have hAttPos : w1.client.attempts > 0 := hIcProps.attAttempts (by rcases hPend.2.1 with h2 | h3 <;> omega)
    have hSt1 : w1.srv.st = 1 := hgs.2.2.2.2.2.1.2.1
    have hStg := (((hInv.slotCoherent ⟨hPend.1, hPend.2.1, hSt1⟩).2.2 mode hMode).1 hPend.2.2).2
    have hModeCt : mode.isContained = w1.srv.ct := by
      rcases hInv.activeCoherent ⟨hPend.1, hPend.2.1⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, _, _, _, hCtEq, m0, _, hSrvM, hMCt, _, _⟩
      · exfalso; rcases hgs.2.2.2.2.2.2.2.2.2.2.1 with ⟨h1, _⟩ | h2 <;> omega
      · omega
      · rw [hMode] at hSrvM; cases hSrvM; rw [hCtEq, hMCt]
    preserve_inv { hInv with
      siInv := hSi',
      integratedVerified := fun _ => ⟨w1.targetHead, mode, rfl, rfl, hHolds, tcb.anc_refl _, hAttPos,
        confirmed_of_staged mode w1.srv.ct hModeCt hStg⟩,
      finishedNeedsReceipt := by simp [hPend.1], cleanedNoRefs := by simp [hPend.1],
      openNotValid := fun ⟨_, ho⟩ => False.elim (active_att23_not_open hPend.2.1 ho),
      preparedMode := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hPend.2.1 h1),
      preparedCoherent := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hPend.2.1 h1),
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hPend.2.1 h1),
      activeCoherent := fun _ => .inl rfl,
      slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := fun hact => ⟨(hInv.releaseSlotCoherent hact).1, by simp⟩,
      releasedReceiptCoherent := by simp }
  | sendConfirmUncertain hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    unpack_step step_sendUncertain using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with csInv := hCs' }
  | sendConfirmKnownFail hAct =>
    have hCs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.csInv hAct
    unpack_step step_sendKnownFailure using IntegrationAction.enc_inj at hAct with hga
    preserve_inv { hInv with
      csInv := hCs',
      preparedSlotsIdle := fun hp => by have := (hInv.preparedSlotsIdle hp).2.2.1; omega,
      slotCoherent := fun hact =>
        let ⟨hPs, _, hTr⟩ := hInv.slotCoherent hact
        ⟨hPs, by dsimp only; decide, fun m hm => ⟨by simp, fun _ => active_of_staged m ((hTr m hm).1 hga).2⟩⟩ }
  | recoverIntegrated hSrv hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_recoverIntegrated using IntegrationClient.enc_inj at hCli
    preserve_inv { hInv with
      icInv := hIc', finishedNeedsReceipt := fun _ => hSrv, cleanedNoRefs := by simp,
      stagedOnlyWhenOpen := fun hst => False.elim ((hInv.openNotValid (hInv.stagedOnlyWhenOpen hst)).2 hSrv),
      openNotValid := by simp, preparedMode := by simp, preparedCoherent := by simp, preparedSlotsIdle := by simp,
      activeCoherent := by simp, slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := by simp, releasedReceiptCoherent := by simp }
  | stageRelease mode reason _ hGuard _ hSrv hCli hAct =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    unpack_step step_startRelease using IntegrationClient.enc_inj at hCli with hgc
    unpack_step step_stageCall using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with
      icInv := hIc', rsInv := hRs',
      finishedNeedsReceipt := by simp [hgc.1], cleanedNoRefs := by simp [hgc.1],
      pendingRetireLt := productionRetireGuard_lt6 hGuard,
      openNotValid := fun ⟨_, ho⟩ => False.elim (active_att23_not_open hgc.2.1 ho),
      preparedMode := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hgc.2.1 h1),
      preparedCoherent := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hgc.2.1 h1),
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hgc.2.1 h1),
      activeCoherent := fun _ => hInv.activeCoherent ⟨hgc.1, hgc.2.1⟩,
      slotCoherent := fun hact => hInv.slotCoherent ⟨hgc.1, hgc.2.1, hact.2.2⟩,
      pushContainmentProvenance := fun hact => hInv.pushContainmentProvenance ⟨hgc.1, hgc.2.1, hact.2.2⟩,
      releaseSlotCoherent := fun _ => ⟨by simp, by simp⟩,
      releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; have := hSrv.1; omega }
  | sendReleaseOk reason hRel hReason hSrv hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step ServerIntegration.step_release using ServerIntegration.enc_inj at hSrv
    unpack_step step_sendSucceeded using IntegrationAction.enc_inj at hAct
    have hActPair := hIcProps.releasingActive hRel.2
    have hReasonLt : reason < 6 := by
      split at hReason
      · rw [hReason]; exact hInv.pendingRetireLt
      · obtain ⟨_, _, hG, _⟩ := hReason; exact productionRetireGuard_lt6 hG
    preserve_inv { hInv with
      rsInv := hRs', siInv := hSi',
      integratedVerified := by intro h3; dsimp only at h3; split at h3 <;> omega,
      finishedNeedsReceipt := by simp [hRel.1], cleanedNoRefs := by simp [hRel.1],
      pendingRetireLt := hReasonLt,
      openNotValid := fun ⟨_, ho⟩ => False.elim (active_att23_not_open hActPair.2 ho),
      preparedMode := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      preparedCoherent := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      activeCoherent := fun _ => .inr (.inl ⟨rfl, by dsimp only; split <;> omega⟩),
      slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := fun _ => ⟨by simp [hRel.2], by simp⟩,
      releasedReceiptCoherent := fun _ => .inl rfl }
  | releaseCommittedResponseLost hRel hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step ServerIntegration.step_release using ServerIntegration.enc_inj at hSrv
    have hActPair := hIcProps.releasingActive hRel.2.1
    preserve_inv { hInv with
      siInv := hSi',
      integratedVerified := by intro h3; dsimp only at h3; split at h3 <;> omega,
      finishedNeedsReceipt := by simp [hRel.1], cleanedNoRefs := by simp [hRel.1],
      openNotValid := fun ⟨_, ho⟩ => False.elim (active_att23_not_open hActPair.2 ho),
      preparedMode := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      preparedCoherent := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      activeCoherent := fun _ => .inr (.inl ⟨rfl, by dsimp only; split <;> omega⟩),
      slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := fun _ => ⟨by simp [hRel.2.1], by simp⟩,
      releasedReceiptCoherent := fun _ => .inr ⟨hRel.2.1, hRel.2.2, w1.srv.rev + 1, rfl⟩ }
  | replayReleaseReceipt _ hRel hSrvRel hSlotPend _ _ hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    rw [step_sendSucceeded] at hAct
    simp only [hSlotPend, ↓reduceIte] at hAct
    have hEqA := IntegrationAction.enc_inj (Option.some.inj hAct).symm; subst hEqA
    preserve_inv { hInv with
      rsInv := hRs',
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hRel.2.1 h1),
      activeCoherent := fun _ => .inr (.inl hSrvRel),
      slotCoherent := by intro ⟨_, _, hSt1⟩; dsimp only at hSt1; have := hSrvRel.1; omega,
      pushContainmentProvenance := by intro ⟨_, _, hSt1⟩; dsimp only at hSt1; have := hSrvRel.1; omega,
      releaseSlotCoherent := fun _ => ⟨by simp [hRel.2.2], by intro ⟨_, hSt1⟩; dsimp only at hSt1; have := hSrvRel.1; omega⟩,
      releasedReceiptCoherent := fun _ => .inl rfl }
  | sendReleaseUncertain _ hAct =>
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    unpack_step step_sendUncertain using IntegrationAction.enc_inj at hAct
    preserve_inv { hInv with rsInv := hRs' }
  | sendReleaseKnownFail hNotComm hAct hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    have hRs' := IntegrationAction.step_inv (iaParams b) _ _ _ hInv.rsInv hAct
    unpack_step step_releaseFailed using IntegrationClient.enc_inj at hCli with hgc
    unpack_step step_sendKnownFailure using IntegrationAction.enc_inj at hAct
    have hActPair := hIcProps.releasingActive hgc.2
    preserve_inv { hInv with
      icInv := hIc', rsInv := hRs',
      finishedNeedsReceipt := by simp [hgc.1], cleanedNoRefs := by simp [hgc.1],
      pendingRetireLt := by dsimp only; decide,
      openNotValid := fun ⟨_, ho⟩ => False.elim (active_att23_not_open hActPair.2 ho),
      preparedMode := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      preparedCoherent := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      preparedSlotsIdle := fun ⟨_, h1⟩ => False.elim (active_att23_not_one hActPair.2 h1),
      activeCoherent := fun _ => hInv.activeCoherent hActPair,
      slotCoherent := fun hact => hInv.slotCoherent ⟨hActPair.1, hActPair.2, hact.2.2⟩,
      pushContainmentProvenance := fun hact => hInv.pushContainmentProvenance ⟨hActPair.1, hActPair.2, hact.2.2⟩,
      releaseSlotCoherent := fun _ => ⟨fun _ => .inr rfl, by simp⟩,
      releasedReceiptCoherent := by intro ⟨_, _, hSt3, _⟩; dsimp only at hSt3; omega }
  | serverExpire hSrv =>
    have hSi' := ServerIntegration.step_inv (siParams b) _ _ _ hInv.siInv hSrv
    unpack_step ServerIntegration.step_expire using ServerIntegration.enc_inj at hSrv
    preserve_inv { hInv with
      siInv := hSi', pendingRetireLt := by dsimp only; decide,
      openNotValid := fun ho => ⟨by simp [ServerIntegration.Valid], (hInv.openNotValid ho).2⟩,
      preparedCoherent := fun hp => by
        rcases hInv.preparedCoherent hp with ⟨_, hPh, hNe⟩ | hRec
        · exact .inl ⟨by simp [ServerIntegration.Valid], hPh, hNe⟩
        · exact .inr hRec }
  | retireAttempt hEnded _ _ hCli =>
    dsimp only at hCli
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_retire using IntegrationClient.enc_inj at hCli with hgc
    preserve_inv { hInv with
      icInv := hIc',
      psInv := IntegrationAction.init _, csInv := IntegrationAction.init _, rsInv := IntegrationAction.init _,
      integratedVerified := fun h3 => False.elim (hEnded.2 h3),
      finishedNeedsReceipt := by simp [hgc.1], cleanedNoRefs := by simp [hgc.1],
      stagedOnlyWhenOpen := fun _ => ⟨hgc.1, .inr (.inl rfl)⟩,
      pendingRetireLt := by dsimp only; decide,
      openNotValid := fun _ => ⟨by simp [ServerIntegration.Valid, hEnded.1], hEnded.2⟩,
      preparedMode := by simp, preparedCoherent := by simp, preparedSlotsIdle := by simp,
      activeCoherent := by simp, slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := by simp, releasedReceiptCoherent := by simp,
      pinnedSound := by simp, carriedSound := fun t m hc => carried_of_pinned hInv.pinnedSound hc }
  | cleanupDone hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    unpack_step step_cleanupDone using IntegrationClient.enc_inj at hCli with hgc
    preserve_inv { hInv with
      icInv := hIc',
      finishedNeedsReceipt := fun _ => hInv.finishedNeedsReceipt hgc,
      cleanedNoRefs := fun _ => ⟨rfl, rfl, rfl, rfl⟩,
      stagedOnlyWhenOpen := by simp, pendingRetireLt := by dsimp only; decide,
      openNotValid := by simp, preparedMode := by simp, preparedCoherent := by simp, preparedSlotsIdle := by simp,
      activeCoherent := by simp, slotCoherent := by simp, pushContainmentProvenance := by simp,
      releaseSlotCoherent := by simp, releasedReceiptCoherent := by simp,
      stagedSound := by simp, pinnedSound := by simp, carriedSound := by simp }
  | restartInvocation sameProcess hCli =>
    have hIc' := IntegrationClient.step_inv (icParams b) _ _ _ hInv.icInv hCli
    rw [step_newInvocation] at hCli
    have hEqC := IntegrationClient.enc_inj (Option.some.inj hCli).symm; subst hEqC
    preserve_inv { hInv with
      icInv := hIc', pendingRetireLt := by dsimp only; decide,
      preparedMode := fun hp =>
        let ⟨mode, hAM, hMC, hMA, _, hCF, hEF, hDF, hPS, hIT⟩ := hInv.preparedMode hp
        ⟨mode, hAM, hMC, hMA, by have h1 : w1.client.att = 1 := hp.2; simp [h1], hCF, hEF, hDF, hPS, hIT⟩ }
  | dropPinnedRefExternally _ =>
    preserve_inv { hInv with
      cleanedNoRefs := fun h2 => ⟨(hInv.cleanedNoRefs h2).1, rfl, (hInv.cleanedNoRefs h2).2.2⟩,
      pinnedSound := by simp }

theorem jointPath_preserves_inv {tcb : ExternalTCB Commit} {b : Bounds} {w1 w2 : World Commit}
    (hInv : JointInv tcb b w1) (p : JointPath tcb b w1 w2) :
    JointInv tcb b w2 ∧ tcb.Anc w1.targetHead w2.targetHead := by
  induction p with
  | nil w => exact ⟨hInv, tcb.anc_refl _⟩
  | cons h _ ih =>
    obtain ⟨hInv3, hMono2⟩ := ih (jointStep_preserves_inv hInv h)
    exact ⟨hInv3, tcb.anc_trans (step_target_monotone hInv h) hMono2⟩

end KanderFormal.Proofs.TargetRewriteProgress

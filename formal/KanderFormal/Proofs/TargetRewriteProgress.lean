import KanderFormal.Proofs.TargetRewriteInv

namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

private def mkRestartWorld {Commit : Type} (w : World Commit) (sameProcess : Bool) : World Commit :=
  { w with
    client := { w.client with passes := 0, refreshed := false, lastMoved := false },
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := sameProcess && w.credOk, pendingRetireReason := 0, prePushApproved := false }

private theorem step_mkRestart {Commit : Type} (tcb : ExternalTCB Commit) (b : Bounds)
    (w : World Commit) (sameProcess : Bool) :
    JointStep tcb b true w (mkRestartWorld w sameProcess) :=
  JointStep.restartInvocation sameProcess (by rw [step_newInvocation])

private def mkCleanupWorld {Commit : Type} (w : World Commit) : World Commit :=
  { w with
    client := { w.client with op := 2, rel := false, mergeRef := 0 },
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }

private theorem step_mkCleanup {Commit : Type} (tcb : ExternalTCB Commit) (b : Bounds)
    {w : World Commit} (hOp1 : w.client.op = 1) :
    JointStep tcb b true w (mkCleanupWorld w) :=
  JointStep.cleanupDone (by rw [step_cleanupDone]; simp [hOp1])

private theorem clear_staged_ref {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (w : World Commit) :
    ∃ w', StableRecoveryPath tcb b w w' ∧ w'.stagedPrepRef = none ∧
      w' = { w with stagedPrepRef := none } := by
  cases hs : w.stagedPrepRef with
  | none => exact ⟨w, .nil w, hs, by cases w; simp_all⟩
  | some p => exact ⟨{ w with stagedPrepRef := none }, .single (JointStep.abortStagedPrepRef p.1 p.2 hs), rfl, rfl⟩

private theorem no_staged_when_active {Commit : Type} {tcb : ExternalTCB Commit} {b : Bounds}
    {w : World Commit} (hInv : JointInv tcb b w) (hAtt23 : w.client.att = 2 ∨ w.client.att = 3) :
    w.stagedPrepRef = none := by
  cases hs : w.stagedPrepRef with
  | none => rfl
  | some _ =>
    have hO := hInv.stagedOnlyWhenOpen (by simp [hs])
    rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega

private theorem finish_confirm_direct {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit} (mode : ContainmentMode Commit)
    (hInv : JointInv tcb b w)
    (hMode : w.srvMode = some mode)
    (hOp0 : w.client.op = 0)
    (hRelF : w.client.rel = false)
    (hCredOk : w.credOk = true)
    (hReady : (w.client.att = 2 ∧ w.srv.ph = 1 ∧ w.client.contained = true) ∨
      (w.client.att = 3 ∧ w.srv.ph = 2))
    (hSt1 : w.srv.st = 1)
    (hGenEq : w.srv.gen = w.attemptGen)
    (hAu1 : w.srv.au = 1)
    (hCtEq : w.srv.ct = w.client.contained)
    (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
    (hProv : mode.isContained = true ∨ w.directConfirmObserved = true ∨ w.clientCasExecuted = true)
    (hRevRoom : w.srv.rev + 1 ≤ b.maxRev)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.confirmedMode = some mode := by
  obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  simp only [siParams_gen] at hGenLe
  have hRevPos : w.srv.rev ≠ 0 := fun hz => by have := (hInv.siInv.2 w.srv rfl).noneRev.mpr hz; omega
  obtain ⟨_, hEncCs, hCsStLt, _, _, _⟩ := IntegrationAction.shape hInv.csInv.1
  have := IntegrationAction.enc_inj hEncCs; subst this
  have hAtt23 : w.client.att = 2 ∨ w.client.att = 3 := by rcases hReady with ⟨h2, _, _⟩ | ⟨h3, _⟩; exact .inl h2; exact .inr h3
  have hCsNot2 : w.confirmSlot.status ≠ 2 := (hInv.slotCoherent ⟨hOp0, hAtt23, hSt1⟩).2.1
  have hCliReady : (w.client.att = 2 ∧ w.client.contained = true) ∨ w.client.att = 3 := by
    rcases hReady with ⟨h2, _, hc⟩ | ⟨h3, _⟩; exact .inl ⟨h2, hc⟩; exact .inr h3
  have hCsPrep : ∃ wc, StableRecoveryPath tcb b w wc ∧
      wc.reviewed = w.reviewed ∧ wc.targetHead = w.targetHead ∧
      wc.client = w.client ∧ wc.srv = w.srv ∧ wc.srvMode = some mode ∧
      wc.attemptGen = w.attemptGen ∧ wc.confirmSlot.status = 1 := by
    match hSt : w.confirmSlot.status, hCsStLt with
    | 1, _ => exact ⟨w, .nil w, rfl, rfl, rfl, rfl, hMode, rfl, hSt⟩
    | 2, _ => exact False.elim (hCsNot2 hSt)
    | 0, _ | 3, _ =>
      let cs1 : Ia := ⟨1, 1, 0, w.confirmSlot.callId + 1⟩
      exact ⟨{ w with confirmSlot := cs1 },
        .single (JointStep.stageConfirm mode hMode ⟨hOp0, hRelF, hCredOk, hCliReady, hSt1, hGenEq⟩
          hHolds hProv (confirmObserve_spec igP emptyIg true true true false)
          (by rw [step_stageCall]; simp [cs1, hSt, show w.confirmSlot.callId < b.maxCalls by omega])),
        rfl, rfl, rfl, rfl, hMode, rfl, rfl⟩
  obtain ⟨wc, hpCs, hWcRev, hWcTgt, hWcCli, hWcSrv, hWcMode, hWcGen, hWcCs1⟩ := hCsPrep
  let srvEnd : It := { w.srv with st := 3, ph := 3, live := false, rev := w.srv.rev + 1, ob := true }
  let cs2 : Ia := { wc.confirmSlot with status := 2 }
  let cEnd1 : Ic := { w.client with op := 1 }
  let wEnd1 : World Commit := { wc with
    client := cEnd1, confirmSlot := cs2, srv := srvEnd, attemptRev := srvEnd.rev,
    confirmedTarget := some wc.targetHead, confirmedMode := some mode,
    attemptTrace := confirmAttemptTrace mode wc.attemptTrace }
  have hSrvPh : (w.srv.ph = 1 ∧ w.srv.ct = true) ∨ w.srv.ph = 2 := by
    rcases hReady with ⟨_, h1, hc⟩ | ⟨_, h2⟩; exact .inl ⟨h1, by rw [hCtEq, hc]⟩; exact .inr h2
  have hSendConf : JointStep tcb b true wc wEnd1 :=
    JointStep.sendConfirmOk mode hWcMode (by rw [hWcRev, hWcTgt]; exact hHolds)
      (by rw [hWcSrv, hWcGen, ServerIntegration.step_confirm]
          simp [ServerIntegration.Owner, ServerIntegration.Actor, hSt1, hGenEq, hAu1,
            show w.attemptGen ≤ b.maxGen by omega, b.hAuth, show w.srv.rev ≤ b.maxRev by omega,
            hRevRoom, hRevPos, hSrvPh, srvEnd])
      (by rw [step_sendSucceeded]; simp [hWcCs1, cs2])
      (by rw [hWcCli, step_confirmOk]; simp [hOp0, hRelF, hCliReady, cEnd1])
  exact ⟨mkCleanupWorld wEnd1, hpCs.append (.cons hSendConf (.single (step_mkCleanup tcb b (w := wEnd1) rfl))),
    rfl, rfl, rfl, rfl, rfl⟩

private theorem cas_push_and_confirm {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit} (mode : ContainmentMode Commit)
    (hInv : JointInv tcb b w) (hModeVal : ValidPreparedMode tcb w.reviewed mode)
    (hMode : w.attemptMode = some mode ∧ w.srvMode = some mode)
    (hPhase : w.client.op = 0 ∧ w.client.att = 3 ∧ w.client.rel = false ∧
      w.credOk = true ∧ w.scopeOk = true ∧ w.srv.st = 1 ∧ w.srv.ph = 2 ∧ w.srv.gen = w.attemptGen)
    (hAu1 : w.srv.au = 1) (hCtEq : w.srv.ct = w.client.contained)
    (hNotCt : mode.isContained = false)
    (hFresh : w.prePushApproved = false ∧ w.clientCasExecuted = false ∧
      w.externalPushLanded = false ∧ w.directConfirmObserved = false)
    (hAtExp : w.targetHead = mode.expectedTarget)
    (hRevRoom : w.srv.rev + 1 ≤ b.maxRev)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.confirmedMode = some mode := by
  let wApp : World Commit := { w with prePushApproved := true }
  have hAppStep : JointStep tcb b true w wApp :=
    JointStep.prePushProceedApprove mode hMode hPhase hNotCt hFresh hAtExp (prePushCheck_spec igP emptyIg false true)
  let wCas : World Commit := { wApp with
    targetHead := mode.pushCommit w.reviewed, clientCasExecuted := true,
    attemptTrace := wApp.attemptTrace ++ [.applyNew] }
  have hCasStep : JointStep tcb b true wApp wCas :=
    JointStep.casPushSuccess mode hMode hPhase hNotCt ⟨rfl, hFresh.2⟩ hAtExp
  have hInvCas := jointStep_preserves_inv (jointStep_preserves_inv hInv hAppStep) hCasStep
  have hValidAfterCas : ValidConfirmedContainment tcb wCas.reviewed wCas.targetHead mode := by
    dsimp [wCas, wApp]
    cases mode with
    | contained _ | replayed _ => cases hNotCt
    | fastForward _ => exact tcb.anc_refl _
    | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2.1, tcb.anc_refl m⟩
  obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvCas
    hMode.2 hPhase.1 hPhase.2.2.1 hPhase.2.2.2.1 (.inr ⟨hPhase.2.1, hPhase.2.2.2.2.2.2.1⟩)
    hPhase.2.2.2.2.2.1 hPhase.2.2.2.2.2.2.2 hAu1 hCtEq hValidAfterCas (.inr (.inr rfl)) hRevRoom hConfCallRoom
  exact ⟨wEnd, .cons hAppStep (.cons hCasStep hpConf), h3, h2, hGenEnd, hAttEnd, hConfM⟩

theorem continue_same_generation {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit} (mode : ContainmentMode Commit)
    (hInv : JointInv tcb b w)
    (hOp0 : w.client.op = 0)
    (hSt1 : w.srv.st = 1)
    (hGenEq : w.srv.gen = w.attemptGen)
    (hAu1 : w.srv.au = 1)
    (hCtEq : w.srv.ct = w.client.contained)
    (hAttMode : w.attemptMode = some mode)
    (hSrvMode : w.srvMode = some mode)
    (hModeCt : mode.isContained = w.client.contained)
    (hPhPair : (w.client.att = 2 ∧ w.srv.ph = 1) ∨
      (w.client.att = 3 ∧ w.srv.ph = 2 ∧ mode.isContained = false))
    (hPreAppF : w.prePushApproved = false)
    (hGuard0 : ProductionRetireGuard tcb w mode 0)
    (hRevRoom : w.srv.rev + 2 ≤ b.maxRev)
    (hPushCallRoom : w.pushingSlot.callId + 1 ≤ b.maxCalls)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.confirmedMode = some mode := by
  obtain ⟨_, hScope, hRelF, hPh1Eq, hPh2Cont, _⟩ := productionRetireGuard_zero_implies hGuard0
  have hAtt23 : w.client.att = 2 ∨ w.client.att = 3 := by rcases hPhPair with ⟨h2, _⟩ | ⟨h3, _, _⟩; exact .inl h2; exact .inr h3
  let wCred : World Commit := { w with credOk := true }
  have hSaveStep : JointStep tcb b true w wCred :=
    JointStep.saveCredential mode ⟨hOp0, hAtt23, hSt1, hGenEq, hSrvMode⟩ hGuard0
  have hInvC := jointStep_preserves_inv hInv hSaveStep
  have ⟨hModeVal, _⟩ := hInvC.srvModeSound mode hSrvMode
  rcases hPhPair with ⟨hAtt2, hPh1⟩ | ⟨hAtt3, hPh2, hNotCt⟩
  · have hAtExp : w.targetHead = mode.expectedTarget := hPh1Eq hPh1
    have ⟨hCasF0, hExtF0, hDirF0⟩ := (hInvC.pushContainmentProvenance ⟨hOp0, .inl hAtt2, hSt1⟩).1 hPh1
    cases hCtB : w.client.contained
    · have hModeNotCt : mode.isContained = false := by rw [hModeCt, hCtB]
      obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInvC.siInv.1
      have := ServerIntegration.enc_inj hEncSi; subst this
      simp only [siParams_gen] at hGenLe
      have hRevPos : w.srv.rev ≠ 0 := fun hz => by have := (hInvC.siInv.2 w.srv rfl).noneRev.mpr hz; omega
      obtain ⟨_, hEncPs, hPsStLt, _, _, _⟩ := IntegrationAction.shape hInvC.psInv.1
      have := IntegrationAction.enc_inj hEncPs; subst this
      have hPsNot2 : w.pushingSlot.status ≠ 2 := (hInvC.slotCoherent ⟨hOp0, .inl hAtt2, hSt1⟩).1 hPh1
      have hPsPrep : ∃ wp, StableRecoveryPath tcb b wCred wp ∧ JointInv tcb b wp ∧
          wp.reviewed = w.reviewed ∧ wp.targetHead = w.targetHead ∧
          wp.client = w.client ∧ wp.srv = w.srv ∧
          wp.attemptMode = some mode ∧ wp.srvMode = some mode ∧
          wp.attemptGen = w.attemptGen ∧ wp.confirmSlot = w.confirmSlot ∧
          wp.credOk = true ∧ wp.scopeOk = true ∧ wp.prePushApproved = false ∧
          wp.clientCasExecuted = false ∧ wp.externalPushLanded = false ∧
          wp.directConfirmObserved = false ∧ wp.pushingSlot.status = 1 := by
        match hSt : w.pushingSlot.status, hPsStLt with
        | 1, _ =>
          exact ⟨wCred, .nil wCred, hInvC, rfl, rfl, rfl, rfl, hAttMode, hSrvMode, rfl, rfl,
            rfl, hScope, hPreAppF, hCasF0, hExtF0, hDirF0, hSt⟩
        | 2, _ => exact False.elim (hPsNot2 hSt)
        | 0, _ | 3, _ =>
          let ps1 : Ia := ⟨1, 0, 0, w.pushingSlot.callId + 1⟩
          have hStg : JointStep tcb b true wCred { wCred with pushingSlot := ps1 } :=
            JointStep.stagePushing ⟨hOp0, hAtt2, hCtB, hRelF, rfl, hScope, hSt1, hPh1, hGenEq⟩
              (by rw [step_stageCall]; simp [wCred, ps1, hSt, show w.pushingSlot.callId < b.maxCalls by omega])
          exact ⟨_, .single hStg, jointStep_preserves_inv hInvC hStg, rfl, rfl, rfl, rfl,
            hAttMode, hSrvMode, rfl, rfl, rfl, hScope, hPreAppF, hCasF0, hExtF0, hDirF0, rfl⟩
      obtain ⟨wp, hpPs, hInvP, hWpRev, hWpTgt, hWpCli, hWpSrv, hWpAttM, hWpSrvM, hWpGen, hWpCs,
        hWpCred, hWpScope, hWpPreF, hWpCasF, hWpExtF, hWpDirF, hWpPs1⟩ := hPsPrep
      let srvP : It := { w.srv with ph := 2, rev := w.srv.rev + 1, ob := true }
      let ps2 : Ia := { wp.pushingSlot with status := 2 }
      let cP : Ic := { w.client with att := 3 }
      let wPushed : World Commit := { wp with client := cP, pushingSlot := ps2, srv := srvP, attemptRev := srvP.rev }
      have hSendPush : JointStep tcb b true wp wPushed :=
        JointStep.sendPushingOk mode hWpSrvM (by rw [hWpTgt]; exact hAtExp) (by rw [hWpCli]; exact hRelF) hWpCred
          (by rw [hWpSrv, hWpGen, ServerIntegration.step_pushing]
              simp [ServerIntegration.Owner, ServerIntegration.Actor, hSt1, hGenEq, hAu1, hCtEq, hCtB, hPh1,
                show w.attemptGen ≤ b.maxGen by dsimp [wCred] at hGenLe; omega, b.hAuth,
                show w.srv.rev ≤ b.maxRev by omega, show w.srv.rev + 1 ≤ b.maxRev by omega, hRevPos, srvP])
          (by rw [step_sendSucceeded]; simp [hWpPs1, ps2])
          (by rw [hWpCli, step_enterPushing]; simp [hOp0, hAtt2, hCtB, cP])
      obtain ⟨wEnd, hpEnd, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := cas_push_and_confirm tcb b mode
        (jointStep_preserves_inv hInvP hSendPush) (by simpa [wPushed, hWpRev] using hModeVal) ⟨hWpAttM, hWpSrvM⟩
        ⟨by simp [wPushed, cP, hOp0], rfl, by simp [wPushed, cP, hRelF], hWpCred, hWpScope,
          by simp [wPushed, srvP, hSt1], rfl, by simp [wPushed, srvP, hWpGen, hGenEq]⟩
        (by simp [wPushed, srvP, hAu1]) (by simp [wPushed, srvP, cP, hCtEq]) hModeNotCt
        ⟨hWpPreF, hWpCasF, hWpExtF, hWpDirF⟩ (by simp [wPushed, hWpTgt, hAtExp])
        (by simp [wPushed, srvP]; omega) (by simp [wPushed, hWpCs]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep (hpPs.append (.cons hSendPush hpEnd)),
        h3, h2, by simpa [wPushed, srvP] using hGenEnd, by simpa [wPushed, cP] using hAttEnd, hConfM⟩
    · have hModeIsCt : mode.isContained = true := by rw [hModeCt, hCtB]
      have hValidCt : ValidConfirmedContainment tcb wCred.reviewed wCred.targetHead mode := by
        dsimp [wCred]; rw [hAtExp]
        cases mode with
        | contained t | replayed t => exact ⟨hModeVal, tcb.anc_refl t⟩
        | fastForward _ | autoMerge _ _ => simp [ContainmentMode.isContained] at hModeIsCt
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvC
        hSrvMode hOp0 hRelF rfl (.inl ⟨hAtt2, hPh1, hCtB⟩) hSt1 hGenEq hAu1 hCtEq
        hValidCt (.inl hModeIsCt) (by dsimp [wCred]; omega) (by dsimp [wCred]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩
  · have hProvIff := (hInvC.pushContainmentProvenance ⟨hOp0, .inr hAtt3, hSt1⟩).2 hPh2 mode hSrvMode hNotCt
    by_cases hAlready : tcb.Anc (mode.pushCommit w.reviewed) w.targetHead
    · have hOr : wCred.clientCasExecuted = true ∨ wCred.externalPushLanded = true := hProvIff.mp hAlready
      have hValidAlready : ValidConfirmedContainment tcb wCred.reviewed wCred.targetHead mode := by
        dsimp [wCred]
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ => exact hAlready
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2.1, hAlready⟩
      by_cases hReadyNow : wCred.directConfirmObserved = true ∨ wCred.clientCasExecuted = true
      · obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvC
          hSrvMode hOp0 hRelF rfl (.inr ⟨hAtt3, hPh2⟩) hSt1 hGenEq hAu1 hCtEq
          hValidAlready (.inr hReadyNow) (by dsimp [wCred]; omega) (by dsimp [wCred]; exact hConfCallRoom)
        exact ⟨wEnd, .cons hSaveStep hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩
      · have hDirF : wCred.directConfirmObserved = false := Bool.eq_false_iff.mpr (fun h => hReadyNow (.inl h))
        have hCasF : wCred.clientCasExecuted = false := Bool.eq_false_iff.mpr (fun h => hReadyNow (.inr h))
        have hExtT : wCred.externalPushLanded = true := by rcases hOr with hc | he; rw [hCasF] at hc; cases hc; exact he
        let wObs : World Commit := { wCred with directConfirmObserved := true, attemptTrace := wCred.attemptTrace ++ [.reobserveDirect] }
        have hObsStep : JointStep tcb b true wCred wObs :=
          JointStep.prePushDirectConfirmObserve mode ⟨hAttMode, hSrvMode⟩
            ⟨hOp0, hAtt3, hRelF, rfl, hScope, hSt1, hPh2, hGenEq⟩ hNotCt
            ⟨hPreAppF, hExtT, hDirF, hCasF⟩ hAlready (prePushCheck_spec igP emptyIg true false)
        obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode
          (jointStep_preserves_inv hInvC hObsStep) hSrvMode hOp0 hRelF rfl (.inr ⟨hAtt3, hPh2⟩) hSt1 hGenEq hAu1 hCtEq
          hValidAlready (.inr (.inl rfl)) (by dsimp [wObs, wCred]; omega) (by dsimp [wObs, wCred]; exact hConfCallRoom)
        exact ⟨wEnd, .cons hSaveStep (.cons hObsStep hpConf), h3, h2, hGenEnd, hAttEnd, hConfM⟩
    · have hAtExp : w.targetHead = mode.expectedTarget :=
        Classical.byContradiction fun hne => hAlready (hPh2Cont hPh2 hne)
      have hCasF : wCred.clientCasExecuted = false := by
        cases hc : wCred.clientCasExecuted; rfl; exact False.elim (hAlready (hProvIff.mpr (.inl hc)))
      have hExtF : wCred.externalPushLanded = false := by
        cases he : wCred.externalPushLanded; rfl; exact False.elim (hAlready (hProvIff.mpr (.inr he)))
      have hDirF : wCred.directConfirmObserved = false := by
        have hSl := (hInvC.slotCoherent ⟨hOp0, .inr hAtt3, hSt1⟩).2.2 mode hSrvMode
        by_cases hcs1 : wCred.confirmSlot.status = 1
        · have hStg := (hSl.1 hcs1).2; rw [hCasF, hExtF] at hStg
          cases mode with | contained _ | replayed _ => cases hNotCt | fastForward _ | autoMerge _ _ => simp [AttemptTraceStagedConfirm] at hStg
        · have hAct := hSl.2 hcs1; rw [hCasF, hExtF] at hAct; exact (active_fresh_trace mode hNotCt hAct).1
      obtain ⟨wEnd, hpEnd, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := cas_push_and_confirm tcb b mode hInvC hModeVal
        ⟨hAttMode, hSrvMode⟩ ⟨hOp0, hAtt3, hRelF, rfl, hScope, hSt1, hPh2, hGenEq⟩ hAu1 hCtEq hNotCt
        ⟨hPreAppF, hCasF, hExtF, hDirF⟩ hAtExp (by dsimp [wCred]; omega) (by dsimp [wCred]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep hpEnd, h3, h2, hGenEnd, hAttEnd, hConfM⟩

theorem complete_from_open_automerge {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit} (m : Commit) (adopt : Bool)
    (hInv : JointInv tcb b w)
    (hOp0 : w.client.op = 0)
    (hOpen : w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5)
    (hPass0 : w.client.passes = 0)
    (hNoStaged : w.stagedPrepRef = none)
    (hSource : if adopt then w.carriedRef = some (w.targetHead, m) ∧ w.client.mergeRef = 2
      else tcb.mergeCommit w.targetHead w.reviewed = some m)
    (hValid : tcb.Anc w.targetHead m ∧ tcb.Anc w.reviewed m ∧ ¬tcb.Anc m w.targetHead)
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 3 ≤ b.maxRev) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen + 1 ∧ wEnd.client.attempts = w.client.attempts + 1 ∧
      wEnd.confirmedMode = some (.autoMerge w.targetHead m) := by
  have ⟨hNotValid, _⟩ := hInv.openNotValid ⟨hOp0, hOpen⟩
  obtain ⟨_, hEncIc, _, _, _, _, _⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  simp only [siParams_gen] at hGenLe
  have hPassLt : w.client.passes < b.maxPasses := by have := b.hPasses; omega
  have hAttLt : w.client.attempts < b.maxAttempts := by omega
  have hCallsPos : 0 < b.maxCalls := by have := b.hCalls; omega
  let w0s : World Commit := { w with stagedPrepRef := some (w.targetHead, m) }
  have hS0 : JointStep tcb b true w w0s :=
    JointStep.stageAutoMergeRef w.targetHead m adopt ⟨hOp0, hOpen⟩ hNoStaged rfl
      ⟨by decide, by
        cases adopt
        · simp only [Bool.false_eq_true, ↓reduceIte] at hSource ⊢
          exact ⟨hSource, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
        · simp only [↓reduceIte] at hSource ⊢
          exact ⟨hSource.1, (adoptInputs_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
            (adoptRefMatch_iff igP emptyIg true true).mpr ⟨rfl, rfl⟩⟩⟩ hValid
  let c1 : Ic := { w.client with
    att := 1, rel := false, attempts := w.client.attempts + 1,
    contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Commit := { w0s with
    client := c1, attemptMode := some (.autoMerge w.targetHead m), attemptKey := w.attemptKey + 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (w.targetHead, m), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge w.targetHead m) }
  have hS1 : JointStep tcb b true w0s w1 :=
    @JointStep.commitPreparedAttempt _ tcb b w0s c1 (.autoMerge w.targetHead m) adopt rfl hValid rfl
      ⟨by decide, by cases adopt; simpa [w0s] using hSource; simp only [↓reduceIte] at hSource ⊢; exact hSource.1⟩
      (by rw [step_prepare]; cases adopt
          · simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, hOp0, hOpen, hAttLt, hPassLt, c1]
          · simp only [↓reduceIte] at hSource
            simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, hOp0, hOpen, hAttLt, hPassLt, hSource.2, c1])
  let srv2 : It := ⟨1, w.srv.gen + 1, w.srv.rev + 1, true, 1, 3, false, 1, false⟩
  let w2a : World Commit := { w1 with
    srv := srv2, srvMode := some (.autoMerge w.targetHead m),
    srvClaimReceipt := some (w1.attemptKey, srv2.gen, srv2.rev) }
  have hS2a : JointStep tcb b true w1 w2a :=
    JointStep.serverCommitClaim ⟨hOp0, rfl⟩
      (fun k g r hr => by have := hInv.receiptKeyLe k g r hr; dsimp [w1, w0s]; omega)
      (by dsimp [w1, w0s, c1]; rw [ServerIntegration.step_claim]
          have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
          simp [show w.srv.gen ≤ b.maxGen by omega, show w.srv.rev ≤ b.maxRev by omega,
            hAuth1, hHeadGen, show w.srv.rev + 1 ≤ b.maxRev by omega, hNotValid, srv2])
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 1 }
  let w2 : World Commit := { w2a with client := c2, attemptGen := srv2.gen, attemptRev := srv2.rev }
  have hS2b : JointStep tcb b true w2a w2 :=
    JointStep.clientPersistClaim srv2.rev rfl
      (by rw [step_claim (icParams b) c1 (by simp [c1])]; simp [c1, c2, hOp0])
  have hInv2 := jointStep_preserves_inv (jointStep_preserves_inv (jointStep_preserves_inv
    (jointStep_preserves_inv hInv hS0) hS1) hS2a) hS2b
  have hGuard0 : ProductionRetireGuard tcb w2 (.autoMerge w.targetHead m) 0 :=
    productionRetireGuard_zero_of (by simp [w2, w2a, w1]) rfl rfl (fun _ => rfl)
      (by intro h2; simp [w2, w2a, srv2] at h2) (fun _ => .inl (by simp [w2, w2a, w1]))
  obtain ⟨wEnd, hpCont, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    continue_same_generation tcb b (.autoMerge w.targetHead m) hInv2
      (by simp [w2, c2, c1, hOp0]) rfl rfl rfl rfl rfl rfl rfl (.inl ⟨rfl, rfl⟩) rfl
      hGuard0 (by simp [w2, w2a, srv2]; omega)
      (by simp [w2, w2a, w1]; omega) (by simp [w2, w2a, w1]; omega)
  exact ⟨wEnd, .cons hS0 (.cons hS1 (.cons hS2a (.cons hS2b hpCont))), h3, h2,
    by simpa [w2, w2a, srv2] using hGenEnd, by simpa [w2, c2, c1] using hAttEnd, hConfM⟩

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
  by_cases hCarry : ∃ m, w.carriedRef = some (w.targetHead, m)
  · obtain ⟨m, hm⟩ := hCarry
    obtain ⟨hmr2, hAncT, hAncR, hStrict⟩ := hInv.carriedSound w.targetHead m hm
    obtain ⟨wEnd, hp, h3, h2, _, _, _⟩ := complete_from_open_automerge tcb b m true hInv
      hOp0 hOpen hPass0 hNoStaged ⟨hm, hmr2⟩ ⟨hAncT, hAncR, hStrict⟩ hHeadAtt hHeadGen hHeadRev
    exact ⟨wEnd, hp, h3, h2⟩
  · obtain ⟨m, hm⟩ := hConflictFree w.targetHead
    obtain ⟨wEnd, hp, h3, h2, _, _, _⟩ := complete_from_open_automerge tcb b m false hInv
      hOp0 hOpen hPass0 hNoStaged hm
      ⟨tcb.merge_anc_target _ _ _ hm, tcb.merge_anc_source _ _ _ hm, tcb.merge_strict_target _ _ _ hm⟩
      hHeadAtt hHeadGen hHeadRev
    exact ⟨wEnd, hp, h3, h2⟩

theorem release_and_retire_guarded {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {wr : World Commit} (mode : ContainmentMode Commit) (r : Nat)
    (hInvR : JointInv tcb b wr)
    (hOp : wr.client.op = 0)
    (hAtt23 : wr.client.att = 2 ∨ wr.client.att = 3)
    (hPass0 : wr.client.passes = 0)
    (hSt1 : wr.srv.st = 1)
    (hGenEq : wr.srv.gen = wr.attemptGen)
    (hSrvM : wr.srvMode = some mode)
    (hPend0 : wr.pendingRetireReason = 0)
    (hGuard : ProductionRetireGuard tcb wr mode r)
    (hNe0 : r ≠ 0)
    (hHR : wr.srv.rev + 1 ≤ b.maxRev)
    (hHC : wr.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wRet, StableRecoveryPath tcb b wr wRet ∧ JointInv tcb b wRet ∧
      wRet.reviewed = wr.reviewed ∧ wRet.targetHead = wr.targetHead ∧
      wRet.stagedPrepRef = wr.stagedPrepRef ∧
      wRet.client.op = 0 ∧ wRet.client.att = 4 ∧
      wRet.client.attempts = wr.client.attempts ∧
      wRet.srv.gen = wr.srv.gen ∧ wRet.srv.rev = wr.srv.rev + 1 ∧
      ((r = 2 ∨ r = 3 ∨ r = 4) → ∀ t m, wr.pinnedRef = some (t, m) →
        wRet.carriedRef = some (t, m) ∧ wRet.client.mergeRef = 2) := by
  obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  simp only [siParams_gen] at hGenLe
  have hRevPos : wr.srv.rev ≠ 0 := fun hz => by have := (hInvR.siInv.2 wr.srv rfl).noneRev.mpr hz; omega
  have hRsCoh := hInvR.releaseSlotCoherent ⟨hOp, hAtt23⟩
  have hrLt : r < 6 := productionRetireGuard_lt6 hGuard
  have hRelPrep : ∃ wRel, StableRecoveryPath tcb b wr wRel ∧ JointInv tcb b wRel ∧
      wRel.reviewed = wr.reviewed ∧ wRel.targetHead = wr.targetHead ∧
      wRel.stagedPrepRef = wr.stagedPrepRef ∧ wRel.pinnedRef = wr.pinnedRef ∧
      wRel.client = { wr.client with rel := true } ∧
      wRel.srv = wr.srv ∧ wRel.srvMode = some mode ∧ wRel.attemptGen = wr.attemptGen ∧
      wRel.releaseSlot.status = 1 ∧
      (wRel.pendingRetireReason = r ∨ (wRel.pendingRetireReason = 0 ∧ ProductionRetireGuard tcb wRel mode r)) := by
    cases hRelB : wr.client.rel
    · let cRel : Ic := { wr.client with rel := true }
      let rs1 : Ia := ⟨1, 2, 0, wr.releaseSlot.callId + 1⟩
      have hStg : JointStep tcb b true wr { wr with client := cRel, releaseSlot := rs1, pendingRetireReason := r } :=
        JointStep.stageRelease mode r hSrvM hGuard hNe0 ⟨hSt1, hGenEq⟩
          (by rw [step_startRelease]; simp [cRel, hOp, hAtt23, hRelB])
          (by rw [step_stageCall]; simp [rs1, hRsCoh.1 hRelB, show wr.releaseSlot.callId < b.maxCalls by omega])
      exact ⟨_, .single hStg, jointStep_preserves_inv hInvR hStg, rfl, rfl, rfl, rfl,
        rfl, rfl, hSrvM, rfl, rfl, .inl rfl⟩
    · exact ⟨wr, .nil wr, hInvR, rfl, rfl, rfl, rfl, by cases hcl : wr.client; simp_all,
        rfl, hSrvM, rfl, hRsCoh.2 ⟨hRelB, hSt1⟩, .inr ⟨hPend0, hGuard⟩⟩
  obtain ⟨wRel, hpRel, hInvRel, hRelRev, hRelTgt, hRelStg, hRelPin, hRelCli,
    hRelSrv, hRelSrvM, hRelGen, hRelSlot1, hRelReason⟩ := hRelPrep
  have hRelOp : wRel.client.op = 0 := by rw [hRelCli]; exact hOp
  have hRelAtt : wRel.client.att = 2 ∨ wRel.client.att = 3 := by rw [hRelCli]; exact hAtt23
  have hRelTrue : wRel.client.rel = true := by rw [hRelCli]
  let srvRel : It := ⟨3, wr.srv.gen, wr.srv.rev + 1, false,
    (if wr.srv.ph = 2 then 5 else 4), wr.srv.pu, wr.srv.ct, wr.srv.au, true⟩
  let rs2 : Ia := { wRel.releaseSlot with status := 2 }
  let wAfterRel : World Commit := { wRel with
    srv := srvRel, srvReleaseReceipt := some (wRel.attemptKey, wRel.releaseSlot.callId, srvRel.gen, srvRel.rev),
    releaseSlot := rs2, attemptRev := srvRel.rev, pendingRetireReason := r }
  have hSendRel : JointStep tcb b true wRel wAfterRel :=
    JointStep.sendReleaseOk r ⟨hRelOp, hRelTrue⟩
      (by rcases hRelReason with hEq | ⟨h0, hG⟩; simp [hEq, hNe0]; simp [h0]; exact ⟨mode, hRelSrvM, hG, hNe0⟩)
      (by rw [hRelSrv, hRelGen, ServerIntegration.step_release]
          simp [ServerIntegration.Owner, hSt1, hGenEq, show wr.attemptGen ≤ b.maxGen by omega,
            show wr.srv.rev ≤ b.maxRev by omega, hHR, hRevPos, srvRel])
      (by rw [step_sendSucceeded]; simp [hRelSlot1, rs2])
  have hPassLt : wRel.client.passes < b.maxPasses := by have := b.hPasses; rw [hRelCli]; dsimp; omega
  let keepB : Bool := (step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome
  let cRet : Ic := { wRel.client with
    att := 4, rel := false, passes := wRel.client.passes + 1, lastMoved := decide (r = 1),
    mergeRef := if wRel.client.autoMerge && decide (wRel.client.mergeRef = 1) && keepB then 2 else 0 }
  let wRet : World Commit := { wAfterRel with
    client := cRet, carriedRef := if cRet.mergeRef = 2 then wAfterRel.pinnedRef else none,
    pinnedRef := none, knownClaim := false, credOk := false, scopeOk := true,
    pendingRetireReason := 0, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
    releaseSlot := ⟨0, 0, 0, 0⟩, prePushApproved := false, clientCasExecuted := false,
    externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := [] }
  have hRet : JointStep tcb b true wAfterRel wRet :=
    JointStep.retireAttempt ⟨rfl, by dsimp [wAfterRel, srvRel]; split <;> omega⟩ rfl (.inl hNe0)
      (by dsimp only; simp [wAfterRel, hNe0, step_retire, cRet, keepB, hRelOp, hRelAtt, hPassLt])
  refine ⟨wRet, hpRel.append (.cons hSendRel (.single hRet)),
    jointStep_preserves_inv (jointStep_preserves_inv hInvRel hSendRel) hRet,
    hRelRev, hRelTgt, hRelStg, hRelOp, rfl, by simp [wRet, cRet, hRelCli], rfl, rfl, ?_⟩
  intro hCarryR t m hPin
  have hKeepT : keepB = true := (keepMergeOnRetire_iff igP emptyIg r hrLt).mpr hCarryR
  obtain ⟨hAm, hMr1, _, _, _⟩ := hInvR.pinnedSound t m hPin
  have hMr2 : cRet.mergeRef = 2 := by simp [cRet, hRelCli, hAm, hMr1, hKeepT]
  exact ⟨by simp [wRet, wAfterRel, hMr2, hRelPin, hPin], hMr2⟩

private theorem restart_and_complete_open {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {wRet : World Commit}
    (hInvRet : JointInv tcb b wRet)
    (hCF : ∀ t, ∃ m, tcb.mergeCommit t wRet.reviewed = some m)
    (hOp : wRet.client.op = 0) (hAtt4 : wRet.client.att = 4) (hNoStg : wRet.stagedPrepRef = none)
    (hHA : wRet.client.attempts + 1 ≤ b.maxAttempts)
    (hHG : wRet.srv.gen + 1 ≤ b.maxGen) (hHR : wRet.srv.rev + 3 ≤ b.maxRev) :
    ∃ wEnd, StableRecoveryPath tcb b wRet wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have hR := step_mkRestart tcb b wRet false
  obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b (jointStep_preserves_inv hInvRet hR)
    hCF hOp (.inr (.inl hAtt4)) rfl hNoStg hHA hHG hHR
  exact ⟨wEnd, .cons hR hp, h3, h2⟩

private theorem complete_from_active_zero_pass {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {wr : World Commit}
    (hInvR : JointInv tcb b wr)
    (hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m)
    (hOp : wr.client.op = 0)
    (hAtt23 : wr.client.att = 2 ∨ wr.client.att = 3)
    (hPass0 : wr.client.passes = 0)
    (hPend0 : wr.pendingRetireReason = 0)
    (hPreAppF : wr.prePushApproved = false)
    (hPh3 : wr.srv.ph ≠ 3)
    (hHA : wr.client.attempts + 1 ≤ b.maxAttempts)
    (hHG : wr.srv.gen + 1 ≤ b.maxGen)
    (hHR : wr.srv.rev + 4 ≤ b.maxRev)
    (hHC : wr.pushingSlot.callId + 1 ≤ b.maxCalls ∧
      wr.confirmSlot.callId + 1 ≤ b.maxCalls ∧ wr.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b wr wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have hNoStaged := no_staged_when_active hInvR hAtt23
  rcases hInvR.activeCoherent ⟨hOp, hAtt23⟩ with
    h3 | ⟨hSt3, hNot3⟩ | ⟨hSt1, hGenEq, _, hAu1, hCtEq, mode, hAttM, hSrvM, hMCt, _, hPhPair⟩
  · exact False.elim (hPh3 h3)
  · have hLeaseRoute := serverLeaseRoute_spec igP emptyIg false true false false true false
    have hSettledPrep : ∃ wRep, StableRecoveryPath tcb b wr wRep ∧ JointInv tcb b wRep ∧
        wRep.reviewed = wr.reviewed ∧ wRep.stagedPrepRef = none ∧
        wRep.client = wr.client ∧ wRep.srv = wr.srv ∧
        wRep.pendingRetireReason = 0 ∧ wRep.releaseSlot.status = 2 := by
      rcases hInvR.releasedReceiptCoherent ⟨hOp, hAtt23, hSt3, hNot3⟩ with hRs2 | ⟨hRelT, hRs1, recR, hRec⟩
      · exact ⟨wr, .nil wr, hInvR, rfl, hNoStaged, rfl, rfl, hPend0, hRs2⟩
      · let rs2 : Ia := { wr.releaseSlot with status := 2 }
        have hReplay : JointStep tcb b true wr { wr with releaseSlot := rs2, attemptRev := wr.srv.rev } :=
          JointStep.replayReleaseReceipt recR ⟨hOp, hAtt23, hRelT⟩ ⟨hSt3, hNot3⟩ hRs1 hRec
            hLeaseRoute (by rw [step_sendSucceeded]; simp [hRs1, rs2])
        exact ⟨_, .single hReplay, jointStep_preserves_inv hInvR hReplay, rfl, hNoStaged, rfl, rfl, hPend0, rfl⟩
    obtain ⟨wRep, hpRep, hInvRep, hRepRev, hRepNoSt, hRepCli, hRepSrv, hRepPend0, hRepRs2⟩ := hSettledPrep
    have hPassLt : (0 : Nat) < b.maxPasses := by have := b.hPasses; omega
    have hKeepTrue := (keepMergeOnRetire_iff igP emptyIg 2 (by decide)).mpr (.inl rfl)
    let cret : Ic := { wRep.client with
      att := 4, rel := false, passes := 1, lastMoved := false,
      mergeRef := if wRep.client.autoMerge && decide (wRep.client.mergeRef = 1) && true then 2 else 0 }
    let wret : World Commit := { wRep with
      client := cret, carriedRef := if cret.mergeRef = 2 then wRep.pinnedRef else none,
      pinnedRef := none, knownClaim := false, credOk := false, scopeOk := true,
      pendingRetireReason := 0, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
      releaseSlot := ⟨0, 0, 0, 0⟩, prePushApproved := false, clientCasExecuted := false,
      externalPushLanded := false, directConfirmObserved := false,
      predecessorSettled := true, attemptTrace := [] }
    have hRet : JointStep tcb b true wRep wret :=
      JointStep.retireAttempt ⟨by rw [hRepSrv]; exact hSt3, by rw [hRepSrv]; exact hNot3⟩ hRepRs2 (.inr hLeaseRoute)
        (by simp only [hRepPend0, ne_eq, not_true_eq_false, ↓reduceIte]
            rw [hKeepTrue, step_retire]; simp [cret, hRepCli, hOp, hAtt23, hPass0, hPassLt])
    obtain ⟨wEnd, hp, h3, h2⟩ := restart_and_complete_open tcb b (jointStep_preserves_inv hInvRep hRet)
      (fun t => by simpa [wret, hRepRev] using hCF t) (by simp [wret, cret, hRepCli, hOp]) rfl hRepNoSt
      (by simp [wret, cret, hRepCli, hHA]) (by simp [wret, hRepSrv, hHG]) (by simp [wret, hRepSrv]; omega)
    exact ⟨wEnd, hpRep.append (.cons hRet hp), h3, h2⟩
  · obtain ⟨r, _, hGuard⟩ := productionRetireGuard_exists tcb wr mode
    by_cases hr0 : r = 0
    · subst hr0
      obtain ⟨wEnd, hpCont, h3, h2, _, _, _⟩ := continue_same_generation tcb b mode hInvR
        hOp hSt1 hGenEq hAu1 hCtEq hAttM hSrvM hMCt hPhPair hPreAppF hGuard (by omega) hHC.1 hHC.2.1
      exact ⟨wEnd, hpCont, h3, h2⟩
    · obtain ⟨wRet, hpRet, hInvRet, hRetRev, _, hRetStg, hRetOp, hRetAtt, hRetAttempts,
        hRetGen, hRetSrvRev, _⟩ := release_and_retire_guarded tcb b mode r hInvR
        hOp hAtt23 hPass0 hSt1 hGenEq hSrvM hPend0 hGuard hr0 (by omega) hHC.2.2
      obtain ⟨wEnd, hpEnd, h3, h2⟩ := restart_and_complete_open tcb b hInvRet
        (fun t => by simpa [hRetRev] using hCF t) hRetOp hRetAtt (by rw [hRetStg, hNoStaged])
        (by rw [hRetAttempts]; exact hHA) (by rw [hRetGen]; exact hHG) (by omega)
      exact ⟨wEnd, hpRet.append hpEnd, h3, h2⟩

theorem target_rewrite_progress_from_any_cut {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    (sameProcess : Bool)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hConflictFree : ∀ t, ∃ m, tcb.mergeCommit t reviewed = some m)
    (hHeadAtt : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.gen + 2 ≤ b.maxGen)
    (hHeadRev : w.client.op = 0 ∧ w.srv.ph ≠ 3 → w.srv.rev + 5 ≤ b.maxRev)
    (hHeadCalls : w.client.op = 0 ∧ w.srv.ph ≠ 3 →
      w.pushingSlot.callId + 1 ≤ b.maxCalls ∧
      w.confirmSlot.callId + 1 ≤ b.maxCalls ∧
      w.releaseSlot.callId + 1 ≤ b.maxCalls) :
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
    obtain ⟨t, mode, ht, hm, hv, ha, _, _⟩ := hInvEnd.integratedVerified hPh3
    have hEndRev : wEnd.reviewed = reviewed := by rw [jointPath_preserves_reviewed hp.toJointPath, hRevEq]
    exact ⟨wEnd, hp, hPh3, hOp2, hStg, hPin, hCar, hMr, ⟨t, mode, ht, hm, hEndRev ▸ hv, ha⟩,
      hInvEnd.foreignPreserved, hMono⟩
  obtain ⟨_, hEncIc, hOpLt, hAttLt, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  match hOp : w.client.op, hOpLt with
  | 2, _ => exact ⟨w, .nil w, hInv.finishedNeedsReceipt (.inr hOp), hOp⟩
  | 1, _ => exact ⟨mkCleanupWorld w, .single (step_mkCleanup tcb b hOp), hInv.finishedNeedsReceipt (.inl hOp), rfl⟩
  | 0, _ =>
    by_cases hPh3 : w.srv.ph = 3
    · obtain ⟨_, _, _, _, _, _, hAttPos, _⟩ := hInv.integratedVerified hPh3
      let w1 : World Commit := { w with client := { w.client with op := 1, rel := false } }
      have hRec : JointStep tcb b true w w1 :=
        JointStep.recoverIntegrated hPh3 (by rw [step_recoverIntegrated]; simp [hOp, hAttPos])
      exact ⟨mkCleanupWorld w1, .cons hRec (.single (step_mkCleanup tcb b (w := w1) rfl)), hPh3, rfl⟩
    · have hHA := hHeadAtt ⟨hOp, hPh3⟩
      have hHG := hHeadGen ⟨hOp, hPh3⟩
      have hHR := hHeadRev ⟨hOp, hPh3⟩
      have hHC := hHeadCalls ⟨hOp, hPh3⟩
      have hRestart := step_mkRestart tcb b w sameProcess
      obtain ⟨wr, hpClr, hNoStaged, hWrEq⟩ := clear_staged_ref tcb b (mkRestartWorld w sameProcess)
      have hInvR := (jointPath_preserves_inv (jointStep_preserves_inv hInv hRestart) hpClr.toJointPath).1
      have hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m := fun t => by
        rw [hWrEq]; simpa [mkRestartWorld, hRevEq] using hConflictFree t
      have hOpWr : wr.client.op = 0 := by rw [hWrEq]; exact hOp
      have hPassWr : wr.client.passes = 0 := by rw [hWrEq]; rfl
      have hAttWr : wr.client.att = w.client.att := by rw [hWrEq]; rfl
      have hAttemptsWr : wr.client.attempts = w.client.attempts := by rw [hWrEq]; rfl
      have hPendWr : wr.pendingRetireReason = 0 := by rw [hWrEq]; rfl
      have hPreAppWr : wr.prePushApproved = false := by rw [hWrEq]; rfl
      match hAtt : w.client.att, hAttLt with
      | 0, _ | 4, _ | 5, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr hNoStaged (by rw [hAttemptsWr]; exact hHA)
          (by rw [hWrEq]; dsimp [mkRestartWorld]; omega) (by rw [hWrEq]; dsimp [mkRestartWorld]; omega)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩
      | 1, _ =>
        have hMrWr : wr.client.mergeRef < 3 := by rw [hWrEq]; exact hMrLt
        have ⟨_, hPsId0, _, hCsId0, _, hRsId0⟩ := hInvR.preparedSlotsIdle ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩
        have hSrvPrep : ∃ ws r, StableRecoveryPath tcb b wr ws ∧ JointInv tcb b ws ∧
            ws.reviewed = wr.reviewed ∧ ws.client = wr.client ∧
            ws.pendingRetireReason = 0 ∧ ws.prePushApproved = false ∧
            ws.srv.ph ≠ 3 ∧ ws.srv.gen + 1 ≤ b.maxGen ∧ ws.srv.rev + 4 ≤ b.maxRev ∧
            ws.pushingSlot.callId = 0 ∧ ws.confirmSlot.callId = 0 ∧ ws.releaseSlot.callId = 0 ∧
            ws.srvClaimReceipt = some (ws.attemptKey, ws.srv.gen, r) := by
          rcases hInvR.preparedCoherent ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩ with ⟨hNotValid, _, hFresh⟩ | ⟨recR, hRec, _⟩
          · obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
            have := ServerIntegration.enc_inj hEncSi; subst this
            let srvC : It := ⟨1, wr.srv.gen + 1, wr.srv.rev + 1, true, 1, 3, wr.client.contained, 1, false⟩
            let wSrv : World Commit := { wr with srv := srvC, srvMode := wr.attemptMode, srvClaimReceipt := some (wr.attemptKey, srvC.gen, srvC.rev) }
            have hGen1 : wr.srv.gen + 1 ≤ b.maxGen := by rw [hWrEq]; dsimp [mkRestartWorld]; omega
            have hRev1 : wr.srv.rev + 1 ≤ b.maxRev := by rw [hWrEq]; dsimp [mkRestartWorld]; omega
            have hSCommit : JointStep tcb b true wr wSrv :=
              JointStep.serverCommitClaim ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩ hFresh
                (by rw [ServerIntegration.step_claim]
                    simp [show wr.srv.gen ≤ b.maxGen by omega, show wr.srv.rev ≤ b.maxRev by omega,
                      b.hAuth, hGen1, hRev1, hNotValid, srvC])
            exact ⟨wSrv, srvC.rev, .single hSCommit, jointStep_preserves_inv hInvR hSCommit,
              rfl, rfl, hPendWr, hPreAppWr, by simp [wSrv, srvC],
              by simp [wSrv, srvC, hWrEq, mkRestartWorld]; omega,
              by simp [wSrv, srvC, hWrEq, mkRestartWorld]; omega, hPsId0, hCsId0, hRsId0, rfl⟩
          · exact ⟨wr, recR, .nil wr, hInvR, rfl, rfl, hPendWr, hPreAppWr,
              by rw [hWrEq]; dsimp [mkRestartWorld]; exact hPh3,
              by rw [hWrEq]; dsimp [mkRestartWorld]; omega,
              by rw [hWrEq]; dsimp [mkRestartWorld]; omega, hPsId0, hCsId0, hRsId0, hRec⟩
        obtain ⟨ws, recR, hpSrv, hInvWs, hWsRev, hWsCli, hWsPend, hWsPre, hWsPh3, hWsGen, hWsRevR,
          hWsPs, hWsCs, hWsRs, hWsRec⟩ := hSrvPrep
        let cP : Ic := { ws.client with att := 2, rel := false }
        let wPer : World Commit := { ws with client := cP, attemptGen := ws.srv.gen, attemptRev := ws.srv.rev }
        have hSPersist : JointStep tcb b true ws wPer :=
          JointStep.clientPersistClaim recR hWsRec
            (by rw [step_claim (icParams b) ws.client (by rw [hWsCli]; exact hMrWr)]
                simp [cP, hWsCli, hOpWr, hAttWr, hAtt])
        obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_active_zero_pass tcb b (jointStep_preserves_inv hInvWs hSPersist)
          (fun t => by simpa [wPer, hWsRev] using hCF t)
          (by simp [wPer, cP, hWsCli, hOpWr]) (.inl rfl) (by simp [wPer, cP, hWsCli, hPassWr])
          hWsPend hWsPre hWsPh3 (by simp [wPer, cP, hWsCli, hAttemptsWr, hHA]) hWsGen hWsRevR
          (by simp [wPer, hWsPs, hWsCs, hWsRs]; have := b.hCalls; omega)
        exact ⟨wEnd, ((StableRecoveryPath.cons hRestart hpClr).append (hpSrv.append (.single hSPersist))).append hpEnd, h3, h2⟩
      | 2, _ | 3, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr hPendWr hPreAppWr (by rw [hWrEq]; dsimp [mkRestartWorld]; exact hPh3)
          (by rw [hAttemptsWr]; exact hHA) (by rw [hWrEq]; dsimp [mkRestartWorld]; omega)
          (by rw [hWrEq]; dsimp [mkRestartWorld]; omega) (by rw [hWrEq]; dsimp [mkRestartWorld]; exact hHC)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩

end KanderFormal.Proofs.TargetRewriteProgress

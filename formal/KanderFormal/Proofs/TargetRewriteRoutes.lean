import KanderFormal.Proofs.TargetRewriteProgress

namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

private def mkRouteRestart {Commit : Type} (w : World Commit) (sameProcess : Bool) : World Commit :=
  { w with
    client := { w.client with passes := 0, refreshed := false, lastMoved := false },
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := sameProcess && w.credOk, pendingRetireReason := 0, prePushApproved := false }

private theorem step_routeRestart {Commit : Type} (tcb : ExternalTCB Commit) (b : Bounds)
    (w : World Commit) (sameProcess : Bool) :
    JointStep tcb b true w (mkRouteRestart w sameProcess) :=
  JointStep.restartInvocation sameProcess (by rw [step_newInvocation])

private theorem route_no_staged {Commit : Type} {tcb : ExternalTCB Commit} {b : Bounds}
    {w : World Commit} (hInv : JointInv tcb b w) (hAtt23 : w.client.att = 2 ∨ w.client.att = 3) :
    w.stagedPrepRef = none := by
  cases hs : w.stagedPrepRef with
  | none => rfl
  | some _ =>
    have hO := hInv.stagedOnlyWhenOpen (by simp [hs])
    rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega

theorem server_claim_cut_continues_same_generation {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {r : Nat} {mode : ContainmentMode Commit}
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hOp0 : w.client.op = 0)
    (hAtt1 : w.client.att = 1)
    (hReceipt : w.srvClaimReceipt = some (w.attemptKey, w.srv.gen, r))
    (hSrvMode : w.srvMode = some mode)
    (hScope : w.scopeOk = true)
    (hUnmoved : w.targetHead = mode.expectedTarget)
    (hPinKept : mode.isAutoMerge = true → w.pinnedRef.isSome = true)
    (hRevRoom : w.srv.rev + 2 ≤ b.maxRev) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  obtain ⟨_, hEncIc, _, _, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  let wr := mkRouteRestart w false
  have hRestart := step_routeRestart tcb b w false
  have hInvR := jointStep_preserves_inv hInv hRestart
  let cP : Ic := { wr.client with att := 2, rel := false }
  let wPer : World Commit := { wr with client := cP, attemptGen := w.srv.gen, attemptRev := w.srv.rev }
  have hSPersist : JointStep tcb b true wr wPer :=
    JointStep.clientPersistClaim r hReceipt (by rw [step_claim (icParams b) wr.client hMrLt]; simp [wr, mkRouteRestart, cP, hOp0, hAtt1])
  have hInvPer := jointStep_preserves_inv hInvR hSPersist
  have ⟨_, hPsId0, _, hCsId0, _, _⟩ := hInv.preparedSlotsIdle ⟨hOp0, hAtt1⟩
  rcases hInvPer.activeCoherent ⟨by simp [wPer, cP, wr, mkRouteRestart, hOp0], .inl rfl⟩ with
    h3 | ⟨hSt3, _⟩ | ⟨hSt1, hGenEq, _, hAu1, hCtEq, m0, hAttM, hSrvM, hMCt, _, hPhPair⟩
  · exfalso
    rcases hInv.preparedCoherent ⟨hOp0, hAtt1⟩ with ⟨_, hNe3, _⟩ | ⟨_, _, _, _, _, _, hPh1⟩
    · exact hNe3 h3
    · dsimp [wPer, wr, mkRouteRestart] at h3; omega
  · exfalso
    rcases hInv.preparedCoherent ⟨hOp0, hAtt1⟩ with ⟨_, _, hNe⟩ | ⟨_, _, _, hSt1, _, _, _⟩
    · exact hNe w.attemptKey w.srv.gen r hReceipt rfl
    · dsimp [wPer, wr, mkRouteRestart] at hSt3; omega
  · cases Option.some.inj (by simpa [wPer, wr, mkRouteRestart, hSrvMode] using hSrvM.symm : some m0 = some mode)
    have hKnF : wPer.knownClaim = false := by simp [wPer, wr, mkRouteRestart, hAtt1]
    have hGuard0 : ProductionRetireGuard tcb wPer mode 0 :=
      productionRetireGuard_zero_of (by simp [hKnF]) hScope rfl
        (fun _ => hUnmoved) (fun _ hne => absurd hUnmoved hne) (fun ham => .inl (hPinKept ham))
    have hCallsPos : 0 < b.maxCalls := by have := b.hCalls; omega
    obtain ⟨wEnd, hpCont, h3, h2, hGenEnd, hAttEnd, _⟩ := continue_same_generation tcb b mode hInvPer
      (by simp [wPer, cP, wr, mkRouteRestart, hOp0]) hSt1 hGenEq hAu1 hCtEq hAttM hSrvM hMCt hPhPair rfl hGuard0
      (by simp [wPer, wr, mkRouteRestart, hRevRoom]) (by simp [wPer, wr, mkRouteRestart, hPsId0]; omega)
      (by simp [wPer, wr, mkRouteRestart, hCsId0]; omega)
    have hpFull : StableRecoveryPath tcb b w wEnd := .cons hRestart (.cons hSPersist hpCont)
    obtain ⟨hStg, hPin, hCar, _⟩ := (jointPath_preserves_inv hInv hpFull.toJointPath).1.cleanedNoRefs h2
    exact ⟨wEnd, hpFull, h3, h2, by simpa [wPer, wr, mkRouteRestart] using hGenEnd,
      by simpa [wPer, cP, wr, mkRouteRestart] using hAttEnd, hStg, hPin, hCar⟩

private theorem rotate_and_adopt_guarded {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {mode : ContainmentMode Commit} {m : Commit}
    (sameProcess : Bool) (r : Nat) (hNe0 : r ≠ 0) (hCarryR : r = 2 ∨ r = 3 ∨ r = 4)
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hOp0 : w.client.op = 0) (hAtt23 : w.client.att = 2 ∨ w.client.att = 3)
    (hSt1 : w.srv.st = 1) (hSrvMode : w.srvMode = some mode)
    (hPinned : w.pinnedRef = some (w.targetHead, m))
    (hGuard : ProductionRetireGuard tcb (mkRouteRestart w sameProcess) mode r)
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 4 ≤ b.maxRev)
    (hHeadRelCall : w.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen + 1 ∧ wEnd.client.attempts = w.client.attempts + 1 ∧
      wEnd.confirmedMode = some (.autoMerge w.targetHead m) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hNoStg := route_no_staged hInv hAtt23
  have hGenEq : w.srv.gen = w.attemptGen := by
    rcases hInv.activeCoherent ⟨hOp0, hAtt23⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, hG, _⟩
    · have := (hInv.siInv.2 w.srv rfl).releasedPhase.2 (.inl h3); omega
    · omega
    · exact hG
  let wr := mkRouteRestart w sameProcess
  have hRestart := step_routeRestart tcb b w sameProcess
  obtain ⟨wRet, hpRet, hInvRet, hRetRev, hRetTgt, hRetStg, hRetOp, hRetAtt, hRetAttempts,
    hRetGen, hRetSrvRev, hCarry⟩ := release_and_retire_guarded tcb b mode r
    (jointStep_preserves_inv hInv hRestart) hOp0 hAtt23 rfl hSt1 hGenEq hSrvMode rfl
    hGuard hNe0 (by dsimp [wr, mkRouteRestart]; omega) hHeadRelCall
  obtain ⟨hCarEq, hMr2⟩ := hCarry hCarryR w.targetHead m hPinned
  let wRet2 := mkRouteRestart wRet false
  have hRestart2 := step_routeRestart tcb b wRet false
  obtain ⟨_, _, hAncT, hAncR, hStrict⟩ := hInv.pinnedSound w.targetHead m hPinned
  obtain ⟨wEnd, hpAdopt, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    complete_from_open_automerge tcb b m true (jointStep_preserves_inv hInvRet hRestart2)
      hRetOp (.inr (.inl hRetAtt)) rfl
      (by simp [mkRouteRestart, hRetStg, hNoStg])
      ⟨by simpa [wRet2, mkRouteRestart, hRetTgt, wr] using hCarEq, hMr2⟩
      ⟨by simpa [wRet2, mkRouteRestart, hRetTgt, wr] using hAncT,
       by simpa [wRet2, mkRouteRestart, hRetRev, wr] using hAncR,
       by simpa [wRet2, mkRouteRestart, hRetTgt, wr] using hStrict⟩
      (by simp [mkRouteRestart, hRetAttempts, hHeadAtt])
      (by simp [mkRouteRestart, hRetGen, hHeadGen])
      (by simp [mkRouteRestart, hRetSrvRev]; omega)
  have hpFull : StableRecoveryPath tcb b w wEnd :=
    (StableRecoveryPath.cons hRestart hpRet).append (.cons hRestart2 hpAdopt)
  obtain ⟨hStg, hPin, hCar, _⟩ := (jointPath_preserves_inv hInv hpFull.toJointPath).1.cleanedNoRefs h2
  exact ⟨wEnd, hpFull, h3, h2, by simpa [wRet2, mkRouteRestart, hRetGen, wr] using hGenEnd,
    by simpa [wRet2, mkRouteRestart, hRetAttempts, wr] using hAttEnd,
    by simpa [wRet2, mkRouteRestart, hRetTgt, wr] using hConfM, hStg, hPin, hCar⟩

theorem claimed_cut_without_credential_rotates_identity_and_adopts {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {mode : ContainmentMode Commit} {m : Commit}
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hOp0 : w.client.op = 0)
    (hAtt23 : w.client.att = 2 ∨ w.client.att = 3)
    (hSt1 : w.srv.st = 1)
    (hSrvMode : w.srvMode = some mode)
    (hPinned : w.pinnedRef = some (w.targetHead, m))
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 4 ≤ b.maxRev)
    (hHeadRelCall : w.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen + 1 ∧ wEnd.client.attempts = w.client.attempts + 1 ∧
      wEnd.confirmedMode = some (.autoMerge w.targetHead m) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none :=
  rotate_and_adopt_guarded tcb b reviewed t0 budget false 3 (by decide) (.inr (.inl rfl))
    hReach hOp0 hAtt23 hSt1 hSrvMode hPinned
    (productionRetireGuard_identity_changed tcb _ mode (by simp [mkRouteRestart, hOp0, hAtt23]) rfl)
    hHeadAtt hHeadGen hHeadRev hHeadRelCall

theorem scope_invalid_cut_rotates_and_adopts {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {mode : ContainmentMode Commit} {m : Commit}
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hOp0 : w.client.op = 0)
    (hAtt23 : w.client.att = 2 ∨ w.client.att = 3)
    (hSt1 : w.srv.st = 1)
    (hCredOk : w.credOk = true)
    (hScopeF : w.scopeOk = false)
    (hSrvMode : w.srvMode = some mode)
    (hPinned : w.pinnedRef = some (w.targetHead, m))
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 4 ≤ b.maxRev)
    (hHeadRelCall : w.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen + 1 ∧ wEnd.client.attempts = w.client.attempts + 1 ∧
      wEnd.confirmedMode = some (.autoMerge w.targetHead m) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none :=
  rotate_and_adopt_guarded tcb b reviewed t0 budget true 4 (by decide) (.inr (.inr rfl))
    hReach hOp0 hAtt23 hSt1 hSrvMode hPinned
    (productionRetireGuard_scope_invalid tcb _ mode (by simp [mkRouteRestart, hCredOk]) hScopeF)
    hHeadAtt hHeadGen hHeadRev hHeadRelCall

theorem release_committed_response_lost_replays_then_retires_and_adopts {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {r : Nat} {m : Commit}
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hOp0 : w.client.op = 0)
    (hAtt23 : w.client.att = 2 ∨ w.client.att = 3)
    (hRelT : w.client.rel = true)
    (hSt3 : w.srv.st = 3)
    (hNot3 : w.srv.ph ≠ 3)
    (hRs1 : w.releaseSlot.status = 1)
    (hReceipt : w.srvReleaseReceipt = some (w.attemptKey, w.releaseSlot.callId, w.srv.gen, r))
    (hPinned : w.pinnedRef = some (w.targetHead, m))
    (hHeadAtt : w.client.attempts + 1 ≤ b.maxAttempts)
    (hHeadGen : w.srv.gen + 1 ≤ b.maxGen)
    (hHeadRev : w.srv.rev + 3 ≤ b.maxRev) :
    ∃ wRep wEnd,
      StableRecoveryPath tcb b w wRep ∧
      wRep.srv = w.srv ∧
      wRep.releaseSlot.status = 2 ∧
      wRep.releaseSlot.callId = w.releaseSlot.callId ∧
      StableRecoveryPath tcb b wRep wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen + 1 ∧ wEnd.client.attempts = w.client.attempts + 1 ∧
      wEnd.confirmedMode = some (.autoMerge w.targetHead m) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hNoStg := route_no_staged hInv hAtt23
  let wr := mkRouteRestart w false
  have hRestart := step_routeRestart tcb b w false
  have hLeaseRoute := serverLeaseRoute_spec igP emptyIg false true false false true false
  let rs2 : Ia := { wr.releaseSlot with status := 2 }
  let wRep : World Commit := { wr with releaseSlot := rs2, attemptRev := wr.srv.rev }
  have hReplay : JointStep tcb b true wr wRep :=
    JointStep.replayReleaseReceipt r ⟨hOp0, hAtt23, hRelT⟩ ⟨hSt3, hNot3⟩ hRs1 hReceipt
      hLeaseRoute (by rw [step_sendSucceeded]; simp [wr, mkRouteRestart, hRs1, rs2])
  have hInvRep := jointStep_preserves_inv (jointStep_preserves_inv hInv hRestart) hReplay
  have hPassLt : (0 : Nat) < b.maxPasses := by have := b.hPasses; omega
  have hKeepTrue := (keepMergeOnRetire_iff igP emptyIg 2 (by decide)).mpr (.inl rfl)
  obtain ⟨hAm, hMr1, hAncT, hAncR, hStrict⟩ := hInv.pinnedSound w.targetHead m hPinned
  let cret : Ic := { wRep.client with att := 4, rel := false, passes := 1, lastMoved := false, mergeRef := 2 }
  let wRet : World Commit := { wRep with
    client := cret, carriedRef := some (w.targetHead, m), pinnedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := [] }
  have hRet : JointStep tcb b true wRep wRet := by
    have hCarryEq : (if cret.mergeRef = 2 then wRep.pinnedRef else none) = some (w.targetHead, m) := by
      simp [cret, wRep, wr, mkRouteRestart, hPinned]
    simpa [wRet, hCarryEq] using
      JointStep.retireAttempt (tcb := tcb) (b := b) (w := wRep) (c' := cret)
        ⟨hSt3, hNot3⟩ rfl (.inr hLeaseRoute) (by
          dsimp only [wRep, wr, mkRouteRestart]
          simp only [ne_eq, not_true_eq_false, ↓reduceIte]
          rw [hKeepTrue, step_retire]
          simp [cret, wRep, wr, mkRouteRestart, hOp0, hAtt23, hPassLt, hAm, hMr1])
  let wRet2 := mkRouteRestart wRet false
  have hRestart2 := step_routeRestart tcb b wRet false
  obtain ⟨wEnd, hpAdopt, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    complete_from_open_automerge tcb b m true (jointStep_preserves_inv (jointStep_preserves_inv hInvRep hRet) hRestart2)
      hOp0 (.inr (.inl rfl)) rfl (by simp [mkRouteRestart, wRet, wRep, wr, hNoStg]) ⟨rfl, rfl⟩
      ⟨hAncT, hAncR, hStrict⟩ (by simp [mkRouteRestart, wRet, cret, wRep, wr, hHeadAtt])
      (by simp [mkRouteRestart, wRet, wRep, wr, hHeadGen])
      (by simp [mkRouteRestart, wRet, wRep, wr]; omega)
  have hpToRep : StableRecoveryPath tcb b w wRep := .cons hRestart (.single hReplay)
  have hpFromRep : StableRecoveryPath tcb b wRep wEnd := .cons hRet (.cons hRestart2 hpAdopt)
  obtain ⟨hStg, hPin, hCar, _⟩ := (jointPath_preserves_inv hInv (hpToRep.append hpFromRep).toJointPath).1.cleanedNoRefs h2
  exact ⟨wRep, wEnd, hpToRep, rfl, rfl, rfl, hpFromRep, h3, h2,
    by simpa [wRet2, mkRouteRestart, wRet, wRep, wr] using hGenEnd,
    by simpa [wRet2, mkRouteRestart, wRet, cret, wRep, wr] using hAttEnd,
    by simpa [wRet2, mkRouteRestart, wRet, wRep, wr] using hConfM, hStg, hPin, hCar⟩

end KanderFormal.Proofs.TargetRewriteProgress

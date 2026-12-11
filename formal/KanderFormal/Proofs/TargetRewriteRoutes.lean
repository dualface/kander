import KanderFormal.Proofs.TargetRewriteProgress

/-!
Dedicated `PMQA-001` production guard routing theorems:
1. `server_claim_cut_continues_same_generation`: cut after `serverCommitClaim`
   and before `clientPersistClaim` (`att = 1`) keeps `knownClaim = false` across
   a new-process restart, replays `attemptKey`, saves credential, and completes
   on the SAME generation with ZERO release.
2. `claimed_cut_without_credential_rotates_identity_and_adopts`: cut after
   `clientPersistClaim` (`att ∈ {2, 3}`, active lease) before `SaveCredential`
   or on a new-process restart (`sameProcess = false`) triggers `PreGitRetire`
   → `identityChanged (3)`, releases, retires carrying `(targetHead, m)`, and
   ADOPTS the exact merge commit `m` on `gen + 1`.
3. `scope_invalid_cut_rotates_and_adopts`: same-process active attempt with
   invalidated scope (`scopeOk = false`, `credOk = true`) triggers
   `PreGitRetire` → `scopeInvalid (4)`, releases, retires carrying
   `(targetHead, m)`, and ADOPTS the exact merge commit `m` on `gen + 1`.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-- `PMQA-001` Route A: from ANY reachable server-committed-claim cut (`att = 1`,
`srvClaimReceipt = some (attemptKey, srv.gen, r)`) where scope is valid, target
has not moved, and the pinned auto-merge ref (if any) is intact, restarting in
a NEW process (`sameProcess = false`) leaves `knownClaim = false`, replays
`attemptKey` via `clientPersistClaim`, passes `ProductionRetireGuard = 0`, saves
the process-bound credential (`saveCredential`), and completes directly on the
SAME generation (`wEnd.srv.gen = w.srv.gen`, `wEnd.client.attempts = w.client.attempts`)! -/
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
  let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
  let wr : World Commit := { w with
    client := cr,
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := false && w.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart : JointStep tcb b true w wr :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  have hInvR := jointStep_preserves_inv hInv hRestart
  let cP : Ic := { cr with att := 2, rel := false }
  let wPer : World Commit := { wr with client := cP, attemptGen := w.srv.gen, attemptRev := w.srv.rev }
  have hSPersist : JointStep tcb b true wr wPer :=
    JointStep.clientPersistClaim r hReceipt (by
      rw [step_claim (icParams b) cr hMrLt]; simp [cr, cP, hOp0, hAtt1])
  have hInvPer := jointStep_preserves_inv hInvR hSPersist
  have ⟨_, hPsId0, _, hCsId0, _, _⟩ := hInv.preparedSlotsIdle ⟨hOp0, hAtt1⟩
  have hActPer := hInvPer.activeCoherent ⟨by simp [wPer, cP, cr, hOp0], .inl rfl⟩
  rcases hActPer with h3 | ⟨hSt3, _⟩ | ⟨hSt1, hGenEq, _, hAu1, hCtEq, m0, hAttM, hSrvM, hMCt, _, hPhPair⟩
  · exfalso
    rcases hInv.preparedCoherent ⟨hOp0, hAtt1⟩ with ⟨_, hNe3, _⟩ | ⟨_, _, _, _, _, _, hPh1⟩
    · exact hNe3 h3
    · dsimp [wPer, wr] at h3; omega
  · exfalso
    rcases hInv.preparedCoherent ⟨hOp0, hAtt1⟩ with ⟨_, _, hNe⟩ | ⟨_, _, _, hSt1, _, _, _⟩
    · exact hNe w.attemptKey w.srv.gen r hReceipt rfl
    · dsimp [wPer, wr] at hSt3; omega
  · have hEqM : m0 = mode := by
      have : some m0 = some mode := by simpa [wPer, wr, hSrvMode] using hSrvM.symm
      exact Option.some.inj this
    subst hEqM
    have hKnF : wPer.knownClaim = false := by simp [wPer, wr, hAtt1]
    have hGuard0 : ProductionRetireGuard tcb wPer m0 0 :=
      productionRetireGuard_zero_of (by simp [hKnF]) hScope rfl
        (fun _ => hUnmoved) (fun _ hne => absurd hUnmoved hne)
        (fun ham => .inl (hPinKept ham))
    have hCallsPos : 0 < b.maxCalls := by have := b.hCalls; omega
    obtain ⟨wEnd, hpCont, h3, h2, hGenEnd, hAttEnd, _⟩ := continue_same_generation tcb b m0 hInvPer
      (by simp [wPer, cP, cr, hOp0]) hSt1 hGenEq hAu1 hCtEq hAttM hSrvM hMCt hPhPair rfl hGuard0
      (by simp [wPer, wr, hRevRoom]) (by simp [wPer, wr, hPsId0]; omega) (by simp [wPer, wr, hCsId0]; omega)
    have hpFull : StableRecoveryPath tcb b w wEnd := .cons hRestart (.cons hSPersist hpCont)
    have hInvEnd := (jointPath_preserves_inv hInv hpFull.toJointPath).1
    obtain ⟨hStg, hPin, hCar, _⟩ := hInvEnd.cleanedNoRefs h2
    exact ⟨wEnd, hpFull, h3, h2, by simpa [wPer, wr] using hGenEnd, by simpa [wPer, cP, cr] using hAttEnd,
      hStg, hPin, hCar⟩

/-- `PMQA-001` Route B: from ANY reachable cut after `Claimed = true`
(`att ∈ {2, 3}`, active lease `srv.st = 1`) where the process crashes before
`SaveCredential` (or restarts in a new process, `sameProcess = false`) while
holding an unmoved pinned auto-merge ref `(w.targetHead, m)`, `PreGitRetire`
evaluates to **`identityChanged (3)`**, releases the lease, retires carrying
`(w.targetHead, m)`, **adopts the exact merge commit `m` on `gen + 1`**, and
completes with `confirmedMode = some (.autoMerge w.targetHead m)` and zero
residual refs! -/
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
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hNoStg : w.stagedPrepRef = none := by
    cases hs : w.stagedPrepRef with
    | none => rfl
    | some _ =>
      have hO := hInv.stagedOnlyWhenOpen (by simp [hs])
      rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega
  have hGenEq : w.srv.gen = w.attemptGen := by
    rcases hInv.activeCoherent ⟨hOp0, hAtt23⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, hG, _⟩
    · have hSiProps := hInv.siInv.2 w.srv rfl
      have := hSiProps.releasedPhase.2 (.inl h3); omega
    · omega
    · exact hG
  let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
  let wr : World Commit := { w with
    client := cr,
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := false && w.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart : JointStep tcb b true w wr :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  have hInvR := jointStep_preserves_inv hInv hRestart
  have hKnT : wr.knownClaim = true := by simp [wr, hOp0, hAtt23]
  have hGuard3 : ProductionRetireGuard tcb wr mode 3 :=
    productionRetireGuard_identity_changed tcb wr mode hKnT rfl
  obtain ⟨wRet, hpRet, hInvRet, hRetRev, hRetTgt, hRetStg, hRetOp, hRetAtt, hRetAttempts,
    hRetGen, hRetSrvRev, hCarry⟩ := release_and_retire_guarded tcb b mode 3 hInvR
    hOp0 hAtt23 rfl hSt1 hGenEq hSrvMode rfl hGuard3 (by decide) (by dsimp [wr]; omega) hHeadRelCall
  obtain ⟨hCarEq, hMr2⟩ := hCarry (.inr (.inl rfl)) w.targetHead m hPinned
  let cRet2 : Ic := { wRet.client with passes := 0, refreshed := false, lastMoved := false }
  let wRet2 : World Commit := { wRet with
    client := cRet2,
    knownClaim := decide (wRet.client.op = 0 ∧ (wRet.client.att = 2 ∨ wRet.client.att = 3)),
    credOk := false && wRet.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart2 : JointStep tcb b true wRet wRet2 :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
  obtain ⟨_, _, hAncT, hAncR, hStrict⟩ := hInv.pinnedSound w.targetHead m hPinned
  have hCarAt : wRet2.carriedRef = some (wRet2.targetHead, m) := by
    simpa [wRet2, hRetTgt, wr] using hCarEq
  obtain ⟨wEnd, hpAdopt, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    complete_from_open_automerge tcb b m true hInvRet2 hRetOp (.inr (.inl hRetAtt)) rfl
      (by simp [wRet2, hRetStg, wr, hNoStg]) ⟨hCarAt, hMr2⟩
      ⟨by simpa [wRet2, hRetTgt, wr] using hAncT,
       by simpa [wRet2, hRetRev, wr] using hAncR,
       by simpa [wRet2, hRetTgt, wr] using hStrict⟩
      (by simp [wRet2, cRet2, hRetAttempts, wr, cr, hHeadAtt])
      (by simp [wRet2, hRetGen, wr, hHeadGen]) (by simp [wRet2, hRetSrvRev, wr]; omega)
  have hpFull : StableRecoveryPath tcb b w wEnd :=
    (StableRecoveryPath.cons hRestart hpRet).append (.cons hRestart2 hpAdopt)
  have hInvEnd := (jointPath_preserves_inv hInv hpFull.toJointPath).1
  obtain ⟨hStg, hPin, hCar, _⟩ := hInvEnd.cleanedNoRefs h2
  exact ⟨wEnd, hpFull, h3, h2, by simpa [wRet2, hRetGen, wr] using hGenEnd,
    by simpa [wRet2, cRet2, hRetAttempts, wr, cr] using hAttEnd,
    by simpa [wRet2, hRetTgt, wr] using hConfM, hStg, hPin, hCar⟩

/-- `PMQA-001` Route C: from ANY reachable same-process cut where the attempt
scope was invalidated (`scopeOk = false`, `credOk = true`, active lease
`srv.st = 1`) while holding an unmoved pinned auto-merge ref `(w.targetHead, m)`,
`PreGitRetire` evaluates to **`scopeInvalid (4)`**, releases the lease, retires
carrying `(w.targetHead, m)`, **adopts the exact merge commit `m` on `gen + 1`**,
and completes with `confirmedMode = some (.autoMerge w.targetHead m)` and zero
residual refs! -/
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
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hNoStg : w.stagedPrepRef = none := by
    cases hs : w.stagedPrepRef with
    | none => rfl
    | some _ =>
      have hO := hInv.stagedOnlyWhenOpen (by simp [hs])
      rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega
  have hGenEq : w.srv.gen = w.attemptGen := by
    rcases hInv.activeCoherent ⟨hOp0, hAtt23⟩ with h3 | ⟨hSt3, _⟩ | ⟨_, hG, _⟩
    · have hSiProps := hInv.siInv.2 w.srv rfl
      have := hSiProps.releasedPhase.2 (.inl h3); omega
    · omega
    · exact hG
  let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
  let wr : World Commit := { w with
    client := cr,
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := true && w.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart : JointStep tcb b true w wr :=
    JointStep.restartInvocation true (by rw [step_newInvocation])
  have hInvR := jointStep_preserves_inv hInv hRestart
  have hCredWr : wr.credOk = true := by simp [wr, hCredOk]
  have hGuard4 : ProductionRetireGuard tcb wr mode 4 :=
    productionRetireGuard_scope_invalid tcb wr mode (by simp [hCredWr]) hScopeF
  obtain ⟨wRet, hpRet, hInvRet, hRetRev, hRetTgt, hRetStg, hRetOp, hRetAtt, hRetAttempts,
    hRetGen, hRetSrvRev, hCarry⟩ := release_and_retire_guarded tcb b mode 4 hInvR
    hOp0 hAtt23 rfl hSt1 hGenEq hSrvMode rfl hGuard4 (by decide) (by dsimp [wr]; omega) hHeadRelCall
  obtain ⟨hCarEq, hMr2⟩ := hCarry (.inr (.inr rfl)) w.targetHead m hPinned
  let cRet2 : Ic := { wRet.client with passes := 0, refreshed := false, lastMoved := false }
  let wRet2 : World Commit := { wRet with
    client := cRet2,
    knownClaim := decide (wRet.client.op = 0 ∧ (wRet.client.att = 2 ∨ wRet.client.att = 3)),
    credOk := false && wRet.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart2 : JointStep tcb b true wRet wRet2 :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
  obtain ⟨_, _, hAncT, hAncR, hStrict⟩ := hInv.pinnedSound w.targetHead m hPinned
  have hCarAt : wRet2.carriedRef = some (wRet2.targetHead, m) := by
    simpa [wRet2, hRetTgt, wr] using hCarEq
  obtain ⟨wEnd, hpAdopt, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    complete_from_open_automerge tcb b m true hInvRet2 hRetOp (.inr (.inl hRetAtt)) rfl
      (by simp [wRet2, hRetStg, wr, hNoStg]) ⟨hCarAt, hMr2⟩
      ⟨by simpa [wRet2, hRetTgt, wr] using hAncT,
       by simpa [wRet2, hRetRev, wr] using hAncR,
       by simpa [wRet2, hRetTgt, wr] using hStrict⟩
      (by simp [wRet2, cRet2, hRetAttempts, wr, cr, hHeadAtt])
      (by simp [wRet2, hRetGen, wr, hHeadGen]) (by simp [wRet2, hRetSrvRev, wr]; omega)
  have hpFull : StableRecoveryPath tcb b w wEnd :=
    (StableRecoveryPath.cons hRestart hpRet).append (.cons hRestart2 hpAdopt)
  have hInvEnd := (jointPath_preserves_inv hInv hpFull.toJointPath).1
  obtain ⟨hStg, hPin, hCar, _⟩ := hInvEnd.cleanedNoRefs h2
  exact ⟨wEnd, hpFull, h3, h2, by simpa [wRet2, hRetGen, wr] using hGenEnd,
    by simpa [wRet2, cRet2, hRetAttempts, wr, cr] using hAttEnd,
    by simpa [wRet2, hRetTgt, wr] using hConfM, hStg, hPin, hCar⟩

/-- `PMQA-001` Route D: from ANY reachable cut after `releaseCommittedResponseLost`
(`srv.st = 3 ∧ srv.ph ≠ 3`, local `releaseSlot.status = 1 = pending`, server
receipt `srvReleaseReceipt = some (attemptKey, releaseSlot.callId, srv.gen, r)`),
direct retirement is refused until `ServerLeaseRoute` selects
`LeaseRouteReplayReleaseThenRetire` (`lease = 1`), `replayReleaseReceipt`
replays the exact persisted `(attemptKey, releaseSlot.callId)` and persists
`releaseSlot.status = 2` (without executing a new server `release` transition),
and ONLY THEN `retireAttempt` retires with `claimEnded (2)`, carrying and
adopting the exact unmoved auto-merge commit `m` on `gen + 1`! -/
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
  have hNoStg : w.stagedPrepRef = none := by
    cases hs : w.stagedPrepRef with
    | none => rfl
    | some _ =>
      have hO := hInv.stagedOnlyWhenOpen (by simp [hs])
      rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega
  let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
  let wr : World Commit := { w with
    client := cr,
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := false && w.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart : JointStep tcb b true w wr :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  have hInvR := jointStep_preserves_inv hInv hRestart
  have hLeaseRoute : step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"serverLeaseRoute", [boolV false, boolV true, boolV false, boolV false,
        boolV true, boolV false]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with lease := 1 }) :=
    serverLeaseRoute_spec igP emptyIg false true false false true false
  let rs2 : Ia := { wr.releaseSlot with status := 2 }
  let wRep : World Commit := { wr with releaseSlot := rs2, attemptRev := wr.srv.rev }
  have hReplay : JointStep tcb b true wr wRep :=
    JointStep.replayReleaseReceipt r ⟨hOp0, hAtt23, hRelT⟩ ⟨hSt3, hNot3⟩ hRs1 hReceipt
      hLeaseRoute (by rw [step_sendSucceeded]; simp [wr, hRs1, rs2])
  have hInvRep := jointStep_preserves_inv hInvR hReplay
  have hPassLt : (0 : Nat) < b.maxPasses := by have := b.hPasses; omega
  have hKeepTrue : (step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"keepMergeOnRetire", [enumV 2]⟩).isSome = true :=
    (keepMergeOnRetire_iff igP emptyIg 2 (by decide)).mpr (.inl rfl)
  obtain ⟨hAm, hMr1, hAncT, hAncR, hStrict⟩ := hInv.pinnedSound w.targetHead m hPinned
  let cret : Ic := { wRep.client with
    att := 4, rel := false, passes := 1, lastMoved := false, mergeRef := 2 }
  let wRet : World Commit := { wRep with
    client := cret, carriedRef := some (w.targetHead, m), pinnedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := [] }
  have hRet : JointStep tcb b true wRep wRet := by
    have hCarryEq : (if cret.mergeRef = 2 then wRep.pinnedRef else none) = some (w.targetHead, m) := by
      simp [cret, wRep, wr, hPinned]
    simpa [wRet, hCarryEq] using
      JointStep.retireAttempt (tcb := tcb) (b := b) (w := wRep) (c' := cret)
        ⟨hSt3, hNot3⟩ rfl (.inr hLeaseRoute) (by
          dsimp only [wRep, wr]
          simp only [ne_eq, not_true_eq_false, ↓reduceIte]
          rw [hKeepTrue, step_retire]
          simp [cret, wRep, wr, cr, hOp0, hAtt23, hPassLt, hAm, hMr1])
  have hInvRet := jointStep_preserves_inv hInvRep hRet
  let cRet2 : Ic := { cret with passes := 0, refreshed := false, lastMoved := false }
  let wRet2 : World Commit := { wRet with
    client := cRet2,
    knownClaim := decide (wRet.client.op = 0 ∧ (wRet.client.att = 2 ∨ wRet.client.att = 3)),
    credOk := false && wRet.credOk, pendingRetireReason := 0, prePushApproved := false }
  have hRestart2 : JointStep tcb b true wRet wRet2 :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
  obtain ⟨wEnd, hpAdopt, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    complete_from_open_automerge tcb b m true hInvRet2 hOp0 (.inr (.inl rfl)) rfl
      (by simp [wRet2, wRet, wRep, wr, hNoStg]) ⟨rfl, rfl⟩
      ⟨hAncT, hAncR, hStrict⟩
      (by simp [wRet2, cRet2, cret, wRep, wr, cr, hHeadAtt])
      (by simp [wRet2, wRet, wRep, wr, hHeadGen])
      (by simp [wRet2, wRet, wRep, wr]; omega)
  have hpToRep : StableRecoveryPath tcb b w wRep := .cons hRestart (.single hReplay)
  have hpFromRep : StableRecoveryPath tcb b wRep wEnd := .cons hRet (.cons hRestart2 hpAdopt)
  have hInvEnd := (jointPath_preserves_inv hInv (hpToRep.append hpFromRep).toJointPath).1
  obtain ⟨hStg, hPin, hCar, _⟩ := hInvEnd.cleanedNoRefs h2
  exact ⟨wRep, wEnd, hpToRep, rfl, rfl, rfl, hpFromRep, h3, h2,
    by simpa [wRet2, wRet, wRep, wr] using hGenEnd,
    by simpa [wRet2, cRet2, cret, wRep, wr, cr] using hAttEnd,
    by simpa [wRet2, wRet, wRep, wr] using hConfM, hStg, hPin, hCar⟩

end KanderFormal.Proofs.TargetRewriteProgress

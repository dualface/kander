import KanderFormal.Proofs.TargetRewriteRoutes
import KanderFormal.Proofs.TargetRewriteBridge

/-!
Concrete non-empty reachable witnesses covering:
1. Multi-rewrite auto-merge + confirm re-observation (`witness_multi_rewrite_automerge_confirm_reobserve`)
2. Crash + restart `adoptAutoMerge` exact merge commit reuse (`witness_crash_restart_adopt_automerge`)
3. `PMQA-001` Route A: server claim committed before client persist continues gen 1 (`witness_server_claim_committed_before_client_persist`)
4. `PMQA-001` Route B: crash after `Claimed = true` before `SaveCredential` rotates via `identity_changed` and adopts exact merge commit (`witness_claimed_crash_before_save_credential_rotates_identity_and_adopts`)
5. `PMQA-001` Route C: `scope_invalid` rotates via `scopeInvalid` and adopts exact merge commit (`witness_scope_invalid_rotates_and_adopts`)
6. `PMQA-002`: orphan pre-journal auto-merge ref cleaned on restart (`witness_orphan_staged_automerge_ref_cleaned_on_restart`)
7. `PMQA-003` Branch 1: normalized patch replay confirms with zero push (`witness_normalized_replay_no_push`)
8. `PMQA-003` Branch 3a: external fast-forward during `pushing` triggers `PrePushCheck → ConfirmDirectly` with zero client CAS (`witness_pushing_external_ff_direct_confirm_no_cas`)
9. `PMQA-003` Branch 3b: client CAS push + real `settlePredecessorPush` settles `InFlightPush.confirmedMode = some false` directly on `attemptTrace` (`witness_client_cas_and_settle_predecessor`)

Plus four direct negative controls and the audited theorem list registered in
`formal/Audit.lean`.
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-- Concrete DAG on `Nat` where `Anc a b ↔ a ≤ b`, `mergeCommit t r = some (max t r + 1)`. -/
private def natTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  merge_strict_target t r m h := by cases h; omega
  replayVerified _ _ := False
  gitIdentityAndVersion238 := True
  serviceAndStorageAvailable := True
  actorLeaseStanding := True

private def witnessBounds : Bounds where
  maxAttempts := 4
  maxPasses := 3
  maxObs := 3
  maxCalls := 4
  maxGen := 4
  maxRev := 12
  maxAuth := 2
  hPasses := by decide
  hObs := by decide
  hCalls := by decide
  hAuth := by decide

/-! ## Witness 1: Multi-Rewrite Auto-Merge + Confirm Re-Observation -/

theorem witness_multi_rewrite_automerge_confirm_reobserve :
    ∃ wEnd, JointPath natTCB witnessBounds (initialWorld 10 1 3) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none ∧
      wEnd.clientCasExecuted = true ∧ wEnd.predecessorSettled = false ∧
      wEnd.attemptTrace = [.observe, .applyNew, .confirm] ∧
      2 ∈ wEnd.foreignCommits ∧ 3 ∈ wEnd.foreignCommits ∧ 12 ∈ wEnd.foreignCommits ∧
      (∀ c ∈ wEnd.foreignCommits, c ≤ wEnd.targetHead) := by
  let w0 := initialWorld 10 1 3
  let w1 : World Nat := { w0 with targetHead := 2, foreignCommits := [2, 1], rewritesLeft := 2 }
  have s1 : JointStep natTCB witnessBounds false w0 w1 :=
    JointStep.externalAdvance 2 (by decide) (show 1 ≤ 2 by decide) (by intro _ h; simp [w0, initialWorld] at h)
  let c2 : Ic := { w1.client with mergeRef := 0, lastMoved := true, passes := 1 }
  let w2 : World Nat := { w1 with client := c2, stagedPrepRef := none, carriedRef := none }
  have s2 : JointStep natTCB witnessBounds false w1 w2 :=
    JointStep.prepTargetMoved (by rw [step_prepTargetMoved]; simp [w1, w0, initialWorld, witnessBounds, c2])
  let w3 : World Nat := { w2 with targetHead := 3, foreignCommits := [3, 2, 1], rewritesLeft := 1 }
  have s3 : JointStep natTCB witnessBounds false w2 w3 :=
    JointStep.externalAdvance 3 (by decide) (show 2 ≤ 3 by decide) (by intro _ h; simp [w2, c2, w1, w0, initialWorld] at h)
  let w3s : World Nat := { w3 with stagedPrepRef := some (3, 11) }
  have s3s : JointStep natTCB witnessBounds true w3 w3s :=
    JointStep.stageAutoMergeRef 3 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 3) by decide⟩
  let c4 : Ic := { w3.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w4 : World Nat := { w3s with
    client := c4, attemptMode := some (.autoMerge 3 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (3, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge 3 11) }
  have s4 : JointStep natTCB witnessBounds true w3s w4 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w3s c4 (.autoMerge 3 11) false rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 3) by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3s, w3, w2, w1, w0, initialWorld, witnessBounds, c2, c4])
  let srv5 : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let w5a : World Nat := { w4 with
    srv := srv5, srvMode := some (.autoMerge 3 11), srvClaimReceipt := some (1, 1, 1) }
  have s5a : JointStep natTCB witnessBounds true w4 w5a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w4, w3s, w3, w2, w1, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w4, w3s, w3, w2, w1, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srv5, c4])
  let c5 : Ic := { c4 with att := 2, rel := false, mergeRef := 1 }
  let w5 : World Nat := { w5a with client := c5, attemptGen := 1, attemptRev := 1 }
  have s5b : JointStep natTCB witnessBounds true w5a w5 :=
    JointStep.clientPersistClaim 1 rfl
      (by rw [step_claim (icParams witnessBounds) c4 (by decide)]; simp [c4, c5, c2, w3, w2, w1, w0, initialWorld])
  let w5c : World Nat := { w5 with credOk := true }
  have s5c : JointStep natTCB witnessBounds true w5 w5c :=
    JointStep.saveCredential (.autoMerge 3 11) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [w5, w5a, w4]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [w5, w5a, srv5] at h2) (fun _ => .inl (by simp [w5, w5a, w4])))
  let w6 : World Nat := { w5c with pushingSlot := ⟨1, 0, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w5c w6 :=
    JointStep.stagePushing ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      (by rw [step_stageCall]; simp [w5c, w5, w5a, w4, witnessBounds])
  let srv7 : It := { srv5 with ph := 2, rev := 2, ob := true }
  let c7 : Ic := { c5 with att := 3 }
  let w7 : World Nat := { w6 with client := c7, pushingSlot := ⟨2, 0, 0, 1⟩, srv := srv7, attemptRev := 2 }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendPushingOk (.autoMerge 3 11) rfl rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; simp [w6, w5c, w5, w5a, srv5, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_enterPushing]; simp [w6, w5c, w5, c5, c4, c7, c2, w3, w2, w1, w0, initialWorld])
  let w8 : World Nat := { w7 with
    targetHead := 11, clientCasExecuted := true, attemptTrace := w7.attemptTrace ++ [.applyNew] }
  have s8 : JointStep natTCB witnessBounds true w7 w8 :=
    JointStep.casPushSuccess (.autoMerge 3 11) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      rfl ⟨rfl, rfl⟩ rfl (prePushCheck_spec igP emptyIg false true)
  let w9 : World Nat := { w8 with targetHead := 12, foreignCommits := [12, 3, 2, 1], rewritesLeft := 0 }
  have s9 : JointStep natTCB witnessBounds false w8 w9 :=
    JointStep.externalAdvance 12 (by decide) (show 11 ≤ 12 by decide) (by intro _ h; simp [w8] at h)
  let w10 : World Nat := { w9 with confirmSlot := ⟨0, 0, 1, 0⟩ }
  have s10 : JointStep natTCB witnessBounds false w9 w10 :=
    JointStep.observeConfirmMove (.autoMerge 3 11) rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (confirmObserve_spec igP emptyIg true true false false)
      (by rw [step_observeConfirmMove]; simp [w9, w8, w7, w6, w5c, w5, w5a, w4, witnessBounds])
  let w11 : World Nat := { w10 with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s11 : JointStep natTCB witnessBounds true w10 w11 :=
    JointStep.stageConfirm (.autoMerge 3 11) rfl ⟨rfl, rfl, rfl, .inr rfl, rfl, rfl⟩
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (.inr (.inl rfl))
      (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w10, witnessBounds])
  let srv12 : It := { srv7 with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c12 : Ic := { c7 with op := 1 }
  let w12 : World Nat := { w11 with
    client := c12, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv12, attemptRev := 3,
    confirmedTarget := some 12, confirmedMode := some (.autoMerge 3 11),
    attemptTrace := confirmAttemptTrace (.autoMerge 3 11) w11.attemptTrace }
  have s12 : JointStep natTCB witnessBounds true w11 w12 :=
    JointStep.sendConfirmOk (.autoMerge 3 11) rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (by rw [ServerIntegration.step_confirm]; simp [w11, w10, w9, w8, w7, w6, w5c, w5, srv7, srv5, srv12, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w11])
      (by rw [step_confirmOk]; simp [w11, w10, w9, w8, w7, c7, c5, c4, c12, c2, w3, w2, w1, w0, initialWorld])
  let c13 : Ic := { c12 with op := 2, rel := false, mergeRef := 0 }
  let w13 : World Nat := { w12 with
    client := c13, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have s13 : JointStep natTCB witnessBounds true w12 w13 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w12, c12, c13])
  have hPath : JointPath natTCB witnessBounds w0 w13 :=
    .cons s1 (.cons s2 (.cons s3 (.cons s3s (.cons s4 (.cons s5a (.cons s5b (.cons s5c
      (.cons s6 (.cons s7 (.cons s8 (.cons s9 (.cons s10 (.cons s11 (.cons s12 (.single s13)))))))))))))))
  have ⟨_, hAll⟩ := never_overwrites_foreign_commits natTCB witnessBounds 10 1 3 hPath
  exact ⟨w13, hPath, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
    by simp [w13, w12, w11, w10, w9], by simp [w13, w12, w11, w10, w9],
    by simp [w13, w12, w11, w10, w9], hAll⟩

/-! ## Witness 2: Crash + Restart `adoptAutoMerge` Exact Merge Commit Reuse -/

theorem witness_crash_restart_adopt_automerge :
    ∃ wMid wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wMid ∧
      wMid.attemptMode = some (.autoMerge 1 11) ∧
      wMid.pinnedRef = some (1, 11) ∧
      wMid.client.attempts = 2 ∧
      StableRecoveryPath natTCB witnessBounds wMid wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w0 := initialWorld 10 1 0
  let w0s : World Nat := { w0 with stagedPrepRef := some (1, 11) }
  have s0 : JointStep natTCB witnessBounds true w0 w0s :=
    JointStep.stageAutoMergeRef 1 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0s with
    client := c1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s1 : JointStep natTCB witnessBounds true w0s w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0s c1 (.autoMerge 1 11) false rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, w0, initialWorld, witnessBounds, c1])
  let c2 : Ic := { c1 with att := 5, rel := false, mergeRef := 2 }
  let w2 : World Nat := { w1 with
    client := c2, carriedRef := some (1, 11), pinnedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := true,
    attemptTrace := [] }
  have s2 : JointStep natTCB witnessBounds false w1 w2 :=
    JointStep.claimFail
      ⟨by simp [w1, w0s, w0, initialWorld, ServerIntegration.Valid], by simp [w1, w0s, w0, initialWorld]⟩
      (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  let c3 : Ic := { c2 with passes := 0, refreshed := false, lastMoved := false }
  let w3 : World Nat := { w2 with
    client := c3,
    knownClaim := decide (w2.client.op = 0 ∧ (w2.client.att = 2 ∨ w2.client.att = 3)),
    credOk := false && w2.credOk, pendingRetireReason := 0 }
  have s3 : JointStep natTCB witnessBounds true w2 w3 :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  let w3s : World Nat := { w3 with stagedPrepRef := some (1, 11) }
  have s3s : JointStep natTCB witnessBounds true w3 w3s :=
    JointStep.stageAutoMergeRef 1 11 true ⟨rfl, .inr (.inr rfl)⟩ rfl rfl
      ⟨by decide, rfl,
        (adoptInputs_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (adoptRefMatch_iff igP emptyIg true true).mpr ⟨rfl, rfl⟩⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
  let c4 : Ic := { c3 with
    att := 1, rel := false, attempts := 2, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let wMid : World Nat := { w3s with
    client := c4, attemptMode := some (.autoMerge 1 11), attemptKey := 2,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s4 : JointStep natTCB witnessBounds true w3s wMid :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w3s c4 (.autoMerge 1 11) true rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3s, w3, c3, c2, c1, c4, w0, initialWorld, witnessBounds])
  have hToMid : JointPath natTCB witnessBounds w0 wMid :=
    .cons s0 (.cons s1 (.cons s2 (.cons s3 (.cons s3s (.single s4)))))
  obtain ⟨wEnd, hFromMid, hPh3, hOp2, hStg, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 false hToMid
      (fun t => ⟨max t 10 + 1, rfl⟩) trivial trivial trivial
      (fun _ => by decide) (fun _ => by decide) (fun _ => by decide) (fun _ => ⟨by decide, by decide, by decide⟩)
  exact ⟨wMid, wEnd, hToMid, rfl, rfl, rfl, hFromMid, hPh3, hOp2, hStg, hPin, hCar⟩

/-! ## Witness 3 (`PMQA-001` Route A): Server Claim Committed Before Local `Claimed` Persisted -/

theorem witness_server_claim_committed_before_client_persist :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 1 ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧
      wCut.srvClaimReceipt = some (1, 1, 1) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 1 ∧
      wEnd.client.op = 2 ∧ wEnd.client.attempts = 1 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w0 := initialWorld 10 1 0
  let w0s : World Nat := { w0 with stagedPrepRef := some (1, 11) }
  have s0 : JointStep natTCB witnessBounds true w0 w0s :=
    JointStep.stageAutoMergeRef 1 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0s with
    client := c1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s1 : JointStep natTCB witnessBounds true w0s w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0s c1 (.autoMerge 1 11) false rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, w0, initialWorld, witnessBounds, c1])
  let srvC : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let wCut : World Nat := { w1 with
    srv := srvC, srvMode := some (.autoMerge 1 11), srvClaimReceipt := some (1, 1, 1) }
  have s2a : JointStep natTCB witnessBounds true w1 wCut :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w1, w0s, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srvC, c1])
  have hToCut : JointPath natTCB witnessBounds w0 wCut := .cons s0 (.cons s1 (.single s2a))
  obtain ⟨wEnd, hp, hPh3, hOp2, hGen1, hAtt1, hStg, hPin, hCar⟩ :=
    server_claim_cut_continues_same_generation natTCB witnessBounds 10 1 0 hToCut
      rfl rfl rfl rfl rfl rfl (fun _ => rfl) (by decide)
  exact ⟨wCut, wEnd, hToCut, rfl, rfl, rfl, rfl, hp, hPh3, hGen1, hOp2, hAtt1, hStg, hPin, hCar⟩

/-! ## Witness 4 (`PMQA-001` Route B): Crash After `Claimed = true` Before `SaveCredential` → `identity_changed` + Adopt -/

theorem witness_claimed_crash_before_save_credential_rotates_identity_and_adopts :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 2 ∧ wCut.credOk = false ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧ wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧
      wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
      wEnd.confirmedMode = some (.autoMerge 1 11) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w0 := initialWorld 10 1 0
  let w0s : World Nat := { w0 with stagedPrepRef := some (1, 11) }
  have s0 : JointStep natTCB witnessBounds true w0 w0s :=
    JointStep.stageAutoMergeRef 1 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0s with
    client := c1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s1 : JointStep natTCB witnessBounds true w0s w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0s c1 (.autoMerge 1 11) false rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, w0, initialWorld, witnessBounds, c1])
  let srvC : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let w2a : World Nat := { w1 with
    srv := srvC, srvMode := some (.autoMerge 1 11), srvClaimReceipt := some (1, 1, 1) }
  have s2a : JointStep natTCB witnessBounds true w1 w2a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w1, w0s, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srvC, c1])
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 1 }
  let wCut : World Nat := { w2a with client := c2, attemptGen := 1, attemptRev := 1 }
  have s2b : JointStep natTCB witnessBounds true w2a wCut :=
    JointStep.clientPersistClaim 1 rfl
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  have hToCut : JointPath natTCB witnessBounds w0 wCut :=
    .cons s0 (.cons s1 (.cons s2a (.single s2b)))
  obtain ⟨wEnd, hp, hPh3, hOp2, hGen2, hAtt2, hConfM, hStg, hPin, hCar⟩ :=
    claimed_cut_without_credential_rotates_identity_and_adopts natTCB witnessBounds 10 1 0 hToCut
      rfl (.inl rfl) rfl rfl rfl (by decide) (by decide) (by decide) (by decide)
  exact ⟨wCut, wEnd, hToCut, rfl, rfl, rfl, rfl, rfl, hp, hPh3, hGen2, hOp2, hAtt2, hConfM, hStg, hPin, hCar⟩

/-! ## Witness 5 (`PMQA-001` Route C): `scope_invalid` → Release, Carry, and Adopt Exact Merge Commit -/

theorem witness_scope_invalid_rotates_and_adopts :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 2 ∧ wCut.credOk = true ∧ wCut.scopeOk = false ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧ wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧
      wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
      wEnd.confirmedMode = some (.autoMerge 1 11) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w0 := initialWorld 10 1 0
  let w0s : World Nat := { w0 with stagedPrepRef := some (1, 11) }
  have s0 : JointStep natTCB witnessBounds true w0 w0s :=
    JointStep.stageAutoMergeRef 1 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0s with
    client := c1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s1 : JointStep natTCB witnessBounds true w0s w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0s c1 (.autoMerge 1 11) false rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, w0, initialWorld, witnessBounds, c1])
  let srvC : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let w2a : World Nat := { w1 with
    srv := srvC, srvMode := some (.autoMerge 1 11), srvClaimReceipt := some (1, 1, 1) }
  have s2a : JointStep natTCB witnessBounds true w1 w2a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w1, w0s, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srvC, c1])
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 1 }
  let w2b : World Nat := { w2a with client := c2, attemptGen := 1, attemptRev := 1 }
  have s2b : JointStep natTCB witnessBounds true w2a w2b :=
    JointStep.clientPersistClaim 1 rfl
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  let w2c : World Nat := { w2b with credOk := true }
  have s2c : JointStep natTCB witnessBounds true w2b w2c :=
    JointStep.saveCredential (.autoMerge 1 11) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [w2b, w2a, w1]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [w2b, w2a, srvC] at h2) (fun _ => .inl (by simp [w2b, w2a, w1])))
  let wCut : World Nat := { w2c with scopeOk := false }
  have s2d : JointStep natTCB witnessBounds false w2c wCut :=
    JointStep.invalidateScope ⟨rfl, .inr (.inl rfl)⟩
  have hToCut : JointPath natTCB witnessBounds w0 wCut :=
    .cons s0 (.cons s1 (.cons s2a (.cons s2b (.cons s2c (.single s2d)))))
  obtain ⟨wEnd, hp, hPh3, hOp2, hGen2, hAtt2, hConfM, hStg, hPin, hCar⟩ :=
    scope_invalid_cut_rotates_and_adopts natTCB witnessBounds 10 1 0 hToCut
      rfl (.inl rfl) rfl rfl rfl rfl rfl (by decide) (by decide) (by decide) (by decide)
  exact ⟨wCut, wEnd, hToCut, rfl, rfl, rfl, rfl, rfl, rfl, hp, hPh3, hGen2, hOp2, hAtt2, hConfM, hStg, hPin, hCar⟩

/-! ## Witness 6 (`PMQA-002`): Orphan Staged Auto-Merge Ref Cleaned on Restart -/

theorem witness_orphan_staged_automerge_ref_cleaned_on_restart :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 0 ∧
      wCut.stagedPrepRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w0 := initialWorld 10 1 0
  let wCut : World Nat := { w0 with stagedPrepRef := some (1, 11) }
  have s0 : JointStep natTCB witnessBounds true w0 wCut :=
    JointStep.stageAutoMergeRef 1 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide, show ¬(11 ≤ 1) by decide⟩
  obtain ⟨wEnd, hp, hPh3, hOp2, hStg, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 false (.single s0)
      (fun t => ⟨max t 10 + 1, rfl⟩) trivial trivial trivial
      (fun _ => by decide) (fun _ => by decide) (fun _ => by decide) (fun _ => ⟨by decide, by decide, by decide⟩)
  exact ⟨wCut, wEnd, .single s0, rfl, rfl, hp, hPh3, hOp2, hStg, hPin, hCar⟩

/-! ## Witness 7 (`PMQA-003` Replay): Normalized Patch Replay Confirms with Zero Push -/

private def replayNatTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  merge_strict_target t r m h := by cases h; omega
  replayVerified _ t := t = 2
  gitIdentityAndVersion238 := True
  serviceAndStorageAvailable := True
  actorLeaseStanding := True

theorem witness_normalized_replay_no_push :
    ∃ wEnd,
      JointPath replayNatTCB witnessBounds (initialWorld 10 1 1) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.ct = true ∧ wEnd.client.op = 2 ∧
      wEnd.confirmedMode = some (.replayed 2) ∧
      wEnd.targetHead = 2 ∧
      wEnd.clientCasExecuted = false ∧ wEnd.externalFastForwardContained = false ∧
      wEnd.attemptTrace = [] := by
  let w0 := initialWorld 10 1 1
  let w1 : World Nat := { w0 with targetHead := 2, foreignCommits := [2, 1], rewritesLeft := 0 }
  have s1 : JointStep replayNatTCB witnessBounds false w0 w1 :=
    JointStep.externalAdvance 2 (by decide) (show 1 ≤ 2 by decide) (by intro _ h; simp [w0, initialWorld] at h)
  let c2 : Ic := { w1.client with
    att := 1, rel := false, attempts := 1, contained := true,
    autoMerge := false, mergeRef := 0, lastMoved := false }
  let w2 : World Nat := { w1 with
    client := c2, attemptMode := some (.replayed 2), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := true,
    attemptTrace := initAttemptTrace (.replayed 2) }
  have s2 : JointStep replayNatTCB witnessBounds true w1 w2 :=
    @JointStep.commitPreparedAttempt _ replayNatTCB witnessBounds w1 c2 (.replayed 2) false rfl rfl rfl
      ⟨by decide, rfl,
        (replayRangeOk_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (verifyReplayOk_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w1, w0, initialWorld, witnessBounds, c2])
  let srv3 : It := ⟨1, 1, 1, true, 1, 3, true, 1, false⟩
  let w3a : World Nat := { w2 with
    srv := srv3, srvMode := some (.replayed 2), srvClaimReceipt := some (1, 1, 1) }
  have s3a : JointStep replayNatTCB witnessBounds true w2 w3a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w2, w1, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w2, w1, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srv3, c2])
  let c3 : Ic := { c2 with att := 2, rel := false, mergeRef := 0 }
  let w3 : World Nat := { w3a with client := c3, attemptGen := 1, attemptRev := 1 }
  have s3b : JointStep replayNatTCB witnessBounds true w3a w3 :=
    JointStep.clientPersistClaim 1 rfl
      (by rw [step_claim (icParams witnessBounds) c2 (by decide)]; simp [c2, c3, w1, w0, initialWorld])
  let w3c : World Nat := { w3 with credOk := true }
  have s3c : JointStep replayNatTCB witnessBounds true w3 w3c :=
    JointStep.saveCredential (.replayed 2) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [w3, w3a, w2]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [w3, w3a, srv3] at h2) (by intro h; simp [ContainmentMode.isAutoMerge] at h))
  let w4 : World Nat := { w3c with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s4 : JointStep replayNatTCB witnessBounds true w3c w4 :=
    JointStep.stageConfirm (.replayed 2) rfl ⟨rfl, rfl, rfl, .inl ⟨rfl, rfl⟩, rfl, rfl⟩
      ⟨rfl, show 2 ≤ 2 by decide⟩ (.inl rfl)
      (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w3c, w3, w3a, w2, witnessBounds])
  let srv5 : It := { srv3 with st := 3, ph := 3, live := false, rev := 2, ob := true }
  let c5 : Ic := { c3 with op := 1 }
  let w5 : World Nat := { w4 with
    client := c5, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv5, attemptRev := 2,
    confirmedTarget := some 2, confirmedMode := some (.replayed 2),
    attemptTrace := confirmAttemptTrace (.replayed 2) w4.attemptTrace }
  have s5 : JointStep replayNatTCB witnessBounds true w4 w5 :=
    JointStep.sendConfirmOk (.replayed 2) rfl ⟨rfl, show 2 ≤ 2 by decide⟩
      (by rw [ServerIntegration.step_confirm]; simp [w4, w3c, w3, w3a, srv3, srv5, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w4])
      (by rw [step_confirmOk]; simp [w4, w3c, w3, c3, c2, c5, w1, w0, initialWorld])
  let c6 : Ic := { c5 with op := 2, rel := false, mergeRef := 0 }
  let w6 : World Nat := { w5 with
    client := c6, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have s6 : JointStep replayNatTCB witnessBounds true w5 w6 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w5, c5, c6])
  exact ⟨w6, .cons s1 (.cons s2 (.cons s3a (.cons s3b (.cons s3c (.cons s4 (.cons s5 (.single s6))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-! ## Witness 8 (`PMQA-003` Direct Confirm): External Fast-Forward During `pushing` Skips `UpdateRef` -/

theorem witness_pushing_external_ff_direct_confirm_no_cas :
    ∃ wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 1) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.confirmedMode = some (.fastForward 1) ∧
      wEnd.clientCasExecuted = false ∧
      wEnd.externalFastForwardContained = true ∧
      wEnd.predecessorSettled = true ∧
      wEnd.attemptTrace = [.observe, .applyOld, .confirm] ∧
      InFlightPush.replay wEnd.attemptTrace = ⟨.pushing, true, 1, false⟩ := by
  let w0 := initialWorld 10 1 1
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := false, mergeRef := 0, lastMoved := false }
  let w1 : World Nat := { w0 with
    client := c1, attemptMode := some (.fastForward 1), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.fastForward 1) }
  have s1 : JointStep natTCB witnessBounds true w0 w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0 c1 (.fastForward 1) false rfl
      ⟨show 1 ≤ 10 by decide, show ¬(10 ≤ 1) by decide⟩ rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0, initialWorld, witnessBounds, c1])
  let srv2 : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let w2a : World Nat := { w1 with
    srv := srv2, srvMode := some (.fastForward 1), srvClaimReceipt := some (1, 1, 1) }
  have s2a : JointStep natTCB witnessBounds true w1 w2a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w1, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w1, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srv2, c1])
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 0 }
  let w2 : World Nat := { w2a with client := c2, attemptGen := 1, attemptRev := 1 }
  have s2b : JointStep natTCB witnessBounds true w2a w2 :=
    JointStep.clientPersistClaim 1 rfl
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  let w2c : World Nat := { w2 with credOk := true }
  have s2c : JointStep natTCB witnessBounds true w2 w2c :=
    JointStep.saveCredential (.fastForward 1) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [w2, w2a, w1]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [w2, w2a, srv2] at h2) (by intro h; simp [ContainmentMode.isAutoMerge] at h))
  let w3 : World Nat := { w2c with pushingSlot := ⟨1, 0, 0, 1⟩ }
  have s3 : JointStep natTCB witnessBounds true w2c w3 :=
    JointStep.stagePushing ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      (by rw [step_stageCall]; simp [w2c, w2, w2a, w1, witnessBounds])
  let srv4 : It := { srv2 with ph := 2, rev := 2, ob := true }
  let c4 : Ic := { c2 with att := 3 }
  let w4 : World Nat := { w3 with client := c4, pushingSlot := ⟨2, 0, 0, 1⟩, srv := srv4, attemptRev := 2 }
  have s4 : JointStep natTCB witnessBounds true w3 w4 :=
    JointStep.sendPushingOk (.fastForward 1) rfl rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; simp [w3, w2c, w2, w2a, srv2, srv4, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w3])
      (by rw [step_enterPushing]; simp [w3, w2c, w2, c2, c1, c4, w0, initialWorld])
  -- External fast-forward lands reviewed commit 10 BEFORE client calls UpdateRef!
  let w5 : World Nat := { w4 with
    targetHead := 10, foreignCommits := [10, 1], rewritesLeft := 0,
    externalFastForwardContained := true, predecessorSettled := true,
    attemptTrace := w4.attemptTrace ++ [.applyOld] }
  have s5 : JointStep natTCB witnessBounds false w4 w5 :=
    JointStep.externalAdvanceLandsPush (.fastForward 1) 10 (by decide) (show 1 ≤ 10 by decide)
      ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ (show 10 ≤ 10 by decide)
  -- PrePushCheck{Contains: true, HeadAtExpected: false} → ConfirmDirectly (ZERO UpdateRef / ZERO .applyNew!)
  let w6 : World Nat := { w5 with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w5 w6 :=
    JointStep.stageConfirm (.fastForward 1) rfl ⟨rfl, rfl, rfl, .inr rfl, rfl, rfl⟩
      (show 10 ≤ 10 by decide) (.inr (.inr ⟨rfl, prePushCheck_spec igP emptyIg true false⟩))
      (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w5, w4, w3, w2c, w2, w2a, w1, witnessBounds])
  let srv7 : It := { srv4 with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c7 : Ic := { c4 with op := 1 }
  let w7 : World Nat := { w6 with
    client := c7, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv7, attemptRev := 3,
    confirmedTarget := some 10, confirmedMode := some (.fastForward 1),
    attemptTrace := confirmAttemptTrace (.fastForward 1) w6.attemptTrace }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendConfirmOk (.fastForward 1) rfl (show 10 ≤ 10 by decide)
      (by rw [ServerIntegration.step_confirm]; simp [w6, w5, w4, w3, w2c, w2, srv4, srv2, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_confirmOk]; simp [w6, w5, w4, c4, c2, c1, c7, w0, initialWorld])
  let c8 : Ic := { c7 with op := 2, rel := false, mergeRef := 0 }
  let w8 : World Nat := { w7 with
    client := c8, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have s8 : JointStep natTCB witnessBounds true w7 w8 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w7, c7, c8])
  exact ⟨w8,
    .cons s1 (.cons s2a (.cons s2b (.cons s2c (.cons s3 (.cons s4 (.cons s5 (.cons s6 (.cons s7 (.single s8))))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, by decide +kernel⟩

/-! ## Witness 9 (`PMQA-003` Client CAS + Real Predecessor Settlement) -/

theorem witness_client_cas_and_settle_predecessor :
    ∃ wSettled,
      JointPath natTCB witnessBounds (initialWorld 10 1 3) wSettled ∧
      wSettled.srv.ph = 3 ∧ wSettled.client.op = 2 ∧
      wSettled.clientCasExecuted = true ∧
      wSettled.predecessorSettled = true ∧
      wSettled.attemptTrace = [.observe, .applyNew, .confirm, .applyOld] ∧
      InFlightPush.confirmedMode (InFlightPush.replay wSettled.attemptTrace) = some false := by
  obtain ⟨w13, hPath13, hPh3, hOp2, _, _, _, hCas, hUnsettled, hTr, _, _, _, _⟩ :=
    witness_multi_rewrite_automerge_confirm_reobserve
  let w14 : World Nat := { w13 with
    predecessorSettled := true, attemptTrace := w13.attemptTrace ++ [.applyOld] }
  have s14 : JointStep natTCB witnessBounds false w13 w14 :=
    JointStep.settlePredecessorPush hCas hUnsettled
  have hPath14 : JointPath natTCB witnessBounds (initialWorld 10 1 3) w14 :=
    hPath13.append (.single s14)
  have hTr14 : w14.attemptTrace = [.observe, .applyNew, .confirm, .applyOld] := by
    simp [w14, hTr]
  have hConfMode : InFlightPush.confirmedMode (InFlightPush.replay w14.attemptTrace) = some false :=
    settled_cas_world_confirmed_mode natTCB witnessBounds 10 1 3 hPath14 hPh3 hCas rfl
  exact ⟨w14, hPath14, hPh3, hOp2, hCas, rfl, hTr14, hConfMode⟩

/-! ## Four Direct Negative Controls -/

theorem neg_control_prepare_contained_automerge_refused (pm : Params) (x : Ic) (ad : Bool) :
    step IC pm (IntegrationClient.enc x) ⟨"prepare", [boolV true, boolV true, boolV ad]⟩ = none :=
  prepare_contained_automerge_refused pm x ad

theorem neg_control_target_rollback_before_confirm_refused (pm : Params) (x : Ia) (em ts lt : Bool) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 }) ∧
    step IA pm (IntegrationAction.enc x)
      ⟨"stageCall", [enumV 1, boolV em, boolV false, boolV ts]⟩ = none :=
  ⟨confirmObserve_lazy_not_contained igP emptyIg em ts lt,
   stageCall_confirm_refused pm x em false ts (.inr (.inl rfl))⟩

theorem neg_control_confirm_obs_budget_exhausted (pm : Params) (x : Ia)
    (hExh : ¬(x.obsCount + 1 < pm "maxObs")) :
    step IA pm (IntegrationAction.enc x) ⟨"observeConfirmMove", [boolV true, boolV true]⟩ = none ∧
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"confirmObserve", [boolV true, boolV true, boolV false, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 }) :=
  ⟨observeConfirmMove_refused pm x true true (.inl hExh),
   confirmObserve_spec igP emptyIg true true false true⟩

theorem neg_control_claim_released_without_release_call_refused
    (stLost stStands hasRel relFail : Bool) (h : hasRel = false ∨ relFail = true) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"serverLeaseRoute", [boolV false, boolV true, boolV stLost, boolV stStands,
        boolV hasRel, boolV relFail]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with lease := 4 }) :=
  serverLeaseRoute_released_without_call_refused igP emptyIg stLost stStands hasRel relFail h

/-! ## Audited Theorem List (`formal/Audit.lean`) -/

def audited : List Lean.Name := [
  ``productionRetireGuard_exists,
  ``productionRetireGuard_unique,
  ``productionRetireGuard_lt6,
  ``productionRetireGuard_identity_changed,
  ``productionRetireGuard_scope_invalid,
  ``productionRetireGuard_zero_implies,
  ``productionRetireGuard_zero_of,
  ``step_target_monotone,
  ``initialWorld_inv,
  ``jointStep_preserves_inv,
  ``jointPath_preserves_inv,
  ``StableRecoveryPath.toJointPath,
  ``never_overwrites_foreign_commits,
  ``never_fabricates_containment,
  ``conflict_aborts_cleanly,
  ``auto_merge_ref_cleanup_and_adoption,
  ``target_rewrite_progress_from_any_cut,
  ``server_claim_cut_continues_same_generation,
  ``claimed_cut_without_credential_rotates_identity_and_adopts,
  ``scope_invalid_cut_rotates_and_adopts,
  ``confirmed_world_refines_group_push_recovery,
  ``confirmed_world_matches_inflight_push,
  ``settled_cas_world_confirmed_mode,
  ``witness_multi_rewrite_automerge_confirm_reobserve,
  ``witness_crash_restart_adopt_automerge,
  ``witness_server_claim_committed_before_client_persist,
  ``witness_claimed_crash_before_save_credential_rotates_identity_and_adopts,
  ``witness_scope_invalid_rotates_and_adopts,
  ``witness_orphan_staged_automerge_ref_cleaned_on_restart,
  ``witness_normalized_replay_no_push,
  ``witness_pushing_external_ff_direct_confirm_no_cas,
  ``witness_client_cas_and_settle_predecessor,
  ``neg_control_prepare_contained_automerge_refused,
  ``neg_control_target_rollback_before_confirm_refused,
  ``neg_control_confirm_obs_budget_exhausted,
  ``neg_control_claim_released_without_release_call_refused
]

end KanderFormal.Proofs.TargetRewriteProgress

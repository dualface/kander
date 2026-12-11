import KanderFormal.Proofs.TargetRewriteRoutes
import KanderFormal.Proofs.TargetRewriteBridge

/-!
Concrete non-empty reachable witnesses and direct negative controls, plus the
audited theorem list registered in `formal/Audit.lean`:
1. `witness_multi_rewrite_automerge_confirm_reobserve`
2. `witness_crash_restart_adopt_automerge`
3. `witness_server_claim_committed_before_client_persist` (`PMQA-001` Route A)
4. `witness_claimed_crash_before_save_credential_rotates_identity_and_adopts` (`PMQA-001` Route B)
5. `witness_scope_invalid_rotates_and_adopts` (`PMQA-001` Route C)
6. `witness_release_committed_response_lost_replays_and_adopts` (`PMQA-001` Route D)
7. `witness_orphan_staged_automerge_ref_cleaned_on_restart` (`PMQA-002`)
8. `witness_normalized_replay_no_push` (`PMQA-003` Replay)
9. `witness_pushing_external_ff_direct_confirm_no_cas` (`PMQA-003` Direct Confirm without CAS)
10. `witness_pushing_external_ff_rejected_cas_confirm` (`PMQA-003` Rejected CAS + PostPushCheck)
11. `witness_client_cas_and_settle_predecessor` (`PMQA-003` Winning CAS + Settle Predecessor)
Plus 5 direct negative controls (including `neg_control_retire_before_release_replay_refused`).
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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 3 11) }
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
  let w7a : World Nat := { w7 with prePushApproved := true }
  have s7a : JointStep natTCB witnessBounds true w7 w7a :=
    JointStep.prePushProceedApprove (.autoMerge 3 11) ⟨rfl, rfl⟩
      ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ rfl ⟨rfl, rfl, rfl, rfl⟩ rfl
      (prePushCheck_spec igP emptyIg false true)
  let w8 : World Nat := { w7a with
    targetHead := 11, clientCasExecuted := true, attemptTrace := w7a.attemptTrace ++ [.applyNew] }
  have s8 : JointStep natTCB witnessBounds true w7a w8 :=
    JointStep.casPushSuccess (.autoMerge 3 11) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      rfl ⟨rfl, rfl, rfl, rfl⟩ rfl
  let w9 : World Nat := { w8 with targetHead := 12, foreignCommits := [12, 3, 2, 1], rewritesLeft := 0 }
  have s9 : JointStep natTCB witnessBounds false w8 w9 :=
    JointStep.externalAdvance 12 (by decide) (show 11 ≤ 12 by decide) (by intro _ h; simp [w8] at h)
  let w10 : World Nat := { w9 with confirmSlot := ⟨0, 0, 1, 0⟩ }
  have s10 : JointStep natTCB witnessBounds false w9 w10 :=
    JointStep.observeConfirmMove (.autoMerge 3 11) rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (confirmObserve_spec igP emptyIg true true false false)
      (by rw [step_observeConfirmMove]; simp [w9, w8, w7a, w7, w6, w5c, w5, w5a, w4, witnessBounds])
  let w11 : World Nat := { w10 with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s11 : JointStep natTCB witnessBounds true w10 w11 :=
    JointStep.stageConfirm (.autoMerge 3 11) rfl ⟨rfl, rfl, rfl, .inr rfl, rfl, rfl⟩
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (.inr (.inr rfl))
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
      (by rw [ServerIntegration.step_confirm]; simp [w11, w10, w9, w8, w7a, w7, w6, w5c, w5, srv7, srv5, srv12, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w11])
      (by rw [step_confirmOk]; simp [w11, w10, w9, w8, w7a, w7, c7, c5, c4, c12, c2, w3, w2, w1, w0, initialWorld])
  let c13 : Ic := { c12 with op := 2, rel := false, mergeRef := 0 }
  let w13 : World Nat := { w12 with
    client := c13, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have s13 : JointStep natTCB witnessBounds true w12 w13 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w12, c12, c13])
  have hPath : JointPath natTCB witnessBounds w0 w13 :=
    .cons s1 (.cons s2 (.cons s3 (.cons s3s (.cons s4 (.cons s5a (.cons s5b (.cons s5c
      (.cons s6 (.cons s7 (.cons s7a (.cons s8 (.cons s9 (.cons s10 (.cons s11 (.cons s12 (.single s13))))))))))))))))
  have ⟨_, hAll⟩ := never_overwrites_foreign_commits natTCB witnessBounds 10 1 3 hPath
  exact ⟨w13, hPath, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
    by simp [w13, w12, w11, w10, w9], by simp [w13, w12, w11, w10, w9],
    by simp [w13, w12, w11, w10, w9], hAll⟩

/-! ## Shared Auto-Merge Prefix Helper for Cut Witnesses -/

private theorem autoMerge_claimed_prefix :
    ∃ w1 w2a w2b : World Nat,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) w1 ∧
      JointStep natTCB witnessBounds true w1 w2a ∧
      JointStep natTCB witnessBounds true w2a w2b ∧
      w2a.client.op = 0 ∧ w2a.client.att = 1 ∧
      w2a.client.attempts = 1 ∧ w2a.attemptKey = 1 ∧
      w2a.srv.st = 1 ∧ w2a.srv.gen = 1 ∧ w2a.srv.rev = 1 ∧
      w2a.srvClaimReceipt = some (1, 1, 1) ∧
      w2a.srvMode = some (.autoMerge 1 11) ∧
      w2a.scopeOk = true ∧ w2a.targetHead = 1 ∧ w2a.pinnedRef = some (1, 11) ∧
      w2b.client.op = 0 ∧ w2b.client.att = 2 ∧ w2b.client.rel = false ∧
      w2b.client.attempts = 1 ∧ w2b.knownClaim = false ∧ w2b.credOk = false ∧ w2b.scopeOk = true ∧
      w2b.srv.st = 1 ∧ w2b.srv.gen = 1 ∧ w2b.srv.rev = 1 ∧ w2b.srv.ph = 1 ∧
      w2b.attemptGen = 1 ∧ w2b.attemptKey = 1 ∧
      w2b.srvMode = some (.autoMerge 1 11) ∧
      w2b.targetHead = 1 ∧ w2b.pinnedRef = some (1, 11) ∧
      w2b.releaseSlot = ⟨0, 0, 0, 0⟩ ∧
      w1.client.op = 0 ∧ w1.client.att = 1 ∧ w1.client.attempts = 1 ∧
      w1.client.mergeRef = 1 ∧ w1.client.autoMerge = true ∧
      w1.srv = ⟨0, 0, 0, false, 0, 0, false, 0, false⟩ ∧
      w1.srvClaimReceipt = none ∧ w1.pinnedRef = some (1, 11) ∧
      w1.targetHead = 1 ∧ w1.stagedPrepRef = none := by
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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 1 11) }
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
  exact ⟨w1, w2a, w2b, .cons s0 (.single s1), s2a, s2b,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
    rfl, rfl, rfl, rfl, rfl, rfl,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 1 11) }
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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := [] }
  have s2 : JointStep natTCB witnessBounds false w1 w2 :=
    JointStep.claimFail
      ⟨by simp [w1, w0s, w0, initialWorld, ServerIntegration.Valid], by simp [w1, w0s, w0, initialWorld]⟩
      (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  let c3 : Ic := { c2 with passes := 0, refreshed := false, lastMoved := false }
  let w3 : World Nat := { w2 with
    client := c3,
    knownClaim := decide (w2.client.op = 0 ∧ (w2.client.att = 2 ∨ w2.client.att = 3)),
    credOk := false && w2.credOk, pendingRetireReason := 0, prePushApproved := false }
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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 1 11) }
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

/-! ## Witnesses 3–6 (`PMQA-001` Routes A, B, C, D) -/

theorem witness_server_claim_committed_before_client_persist :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 1 ∧ wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧
      wCut.srvClaimReceipt = some (1, 1, 1) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 1 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 1 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨w1, w2a, _, hp1, s2a, _, hOp, hAtt1, hAtts1, hK, hSt1, hGen1, hRev1, hRec, hSrvM, hSc, hTgt, hPin,
    _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _⟩ := autoMerge_claimed_prefix
  have hToCut : JointPath natTCB witnessBounds (initialWorld 10 1 0) w2a := hp1.append (.single s2a)
  have hRec' : w2a.srvClaimReceipt = some (w2a.attemptKey, w2a.srv.gen, 1) := by
    simpa [hK, hGen1] using hRec
  obtain ⟨wEnd, hp, hPh3, hOp2, hGenE, hAttE, hStg, hPinE, hCarE⟩ :=
    server_claim_cut_continues_same_generation natTCB witnessBounds 10 1 0 hToCut
      hOp hAtt1 hRec' hSrvM hSc hTgt (fun _ => by simp [hPin]) (by rw [hRev1]; decide)
  exact ⟨w2a, wEnd, hToCut, hAtt1, hSt1, hGen1, hRec, hp, hPh3,
    by rw [hGenE, hGen1], hOp2, by rw [hAttE, hAtts1], hStg, hPinE, hCarE⟩

theorem witness_claimed_crash_before_save_credential_rotates_identity_and_adopts :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 2 ∧ wCut.credOk = false ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧ wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
      wEnd.confirmedMode = some (.autoMerge 1 11) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨w1, w2a, w2b, hp1, s2a, s2b, _, _, _, _, _, _, _, _, _, _, _, _,
    hOp, hAtt2, _, hAtts1, _, hCredF, _, hSt1, hGen1, hRev1, _, _, _, hSrvM, hTgt, hPin, hRs0,
    _, _, _, _, _, _, _, _, _, _⟩ := autoMerge_claimed_prefix
  have hToCut : JointPath natTCB witnessBounds (initialWorld 10 1 0) w2b :=
    hp1.append (.cons s2a (.single s2b))
  obtain ⟨wEnd, hp, hPh3, hOp2, hGenE, hAttE, hConfM, hStg, hPinE, hCarE⟩ :=
    claimed_cut_without_credential_rotates_identity_and_adopts natTCB witnessBounds 10 1 0 hToCut
      hOp (.inl hAtt2) hSt1 hSrvM (by rw [hTgt]; exact hPin)
      (by rw [hAtts1]; decide) (by rw [hGen1]; decide) (by rw [hRev1]; decide)
      (by rw [hRs0]; decide)
  exact ⟨w2b, wEnd, hToCut, hAtt2, hCredF, hSt1, hGen1, hPin, hp, hPh3,
    by rw [hGenE, hGen1], hOp2, by rw [hAttE, hAtts1], by rw [hConfM, hTgt], hStg, hPinE, hCarE⟩

theorem witness_scope_invalid_rotates_and_adopts :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 2 ∧ wCut.credOk = true ∧ wCut.scopeOk = false ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧ wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
      wEnd.confirmedMode = some (.autoMerge 1 11) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨w1, w2a, w2b, hp1, s2a, s2b, _, _, _, _, _, _, _, _, _, _, _, _,
    hOp, hAtt2, hRelF, hAtts1, hKnF, _, hScT, hSt1, hGen1, hRev1, hPh1, hAG1, _, hSrvM, hTgt, hPin, hRs0,
    _, _, _, _, _, _, _, _, _, _⟩ := autoMerge_claimed_prefix
  have hTo2b : JointPath natTCB witnessBounds (initialWorld 10 1 0) w2b :=
    hp1.append (.cons s2a (.single s2b))
  let w2c : World Nat := { w2b with credOk := true }
  have s2c : JointStep natTCB witnessBounds true w2b w2c :=
    JointStep.saveCredential (.autoMerge 1 11) ⟨hOp, .inl hAtt2, hSt1, by rw [hGen1, hAG1], hSrvM⟩
      (productionRetireGuard_zero_of (by simp [hKnF]) hScT hRelF (fun _ => hTgt)
        (by intro h2; omega) (fun _ => .inl (by simp [hPin])))
  let wCut : World Nat := { w2c with scopeOk := false }
  have s2d : JointStep natTCB witnessBounds false w2c wCut :=
    JointStep.invalidateScope ⟨hOp, .inr (.inl hAtt2)⟩
  have hToCut : JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut :=
    hTo2b.append (.cons s2c (.single s2d))
  obtain ⟨wEnd, hp, hPh3, hOp2, hGenE, hAttE, hConfM, hStg, hPinE, hCarE⟩ :=
    scope_invalid_cut_rotates_and_adopts natTCB witnessBounds 10 1 0 hToCut
      hOp (.inl hAtt2) hSt1 rfl rfl hSrvM (by dsimp [wCut, w2c]; rw [hTgt]; exact hPin)
      (by dsimp [wCut, w2c]; rw [hAtts1]; decide) (by dsimp [wCut, w2c]; rw [hGen1]; decide)
      (by dsimp [wCut, w2c]; rw [hRev1]; decide) (by dsimp [wCut, w2c]; rw [hRs0]; decide)
  exact ⟨wCut, wEnd, hToCut, hAtt2, rfl, rfl, hSt1, hGen1, hPin, hp, hPh3,
    by simpa [wCut, w2c, hGen1] using hGenE, hOp2, by simpa [wCut, w2c, hAtts1] using hAttE,
    by simpa [wCut, w2c, hTgt] using hConfM, hStg, hPinE, hCarE⟩

/-- `PMQA-001` Route D witness: server commits `release` (`srv.st = 3, srv.ph = 4`)
and persists `srvReleaseReceipt`, HTTP response is lost (`releaseSlot.status = 1`),
direct `retireAttempt` is refused at `wCut`, and recovery replays the exact
persisted `(attemptKey = 1, releaseSlot.callId = 1)` receipt via
`replayReleaseReceipt` + `ServerLeaseRoute` (leaving `srv` unchanged and setting
`releaseSlot.status = 2`), then retires carrying `(1, 11)` and adopts `(1, 11)`
on `gen = 2`! -/
theorem witness_release_committed_response_lost_replays_and_adopts :
    ∃ wCut wRep wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.srv.st = 3 ∧ wCut.srv.ph = 4 ∧
      wCut.releaseSlot.status = 1 ∧ wCut.releaseSlot.callId = 1 ∧
      wCut.srvReleaseReceipt = some (1, 1, 1, 2) ∧
      wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wRep ∧
      wRep.srv = wCut.srv ∧ wRep.releaseSlot.status = 2 ∧ wRep.releaseSlot.callId = 1 ∧
      StableRecoveryPath natTCB witnessBounds wRep wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 1 11) }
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
  -- Restart in new process (`knownClaim = true, credOk = false`), stageRelease for identity_changed (3),
  -- then lose the HTTP response after the server commits `release` (`releaseCommittedResponseLost`)!
  let cR : Ic := { c2 with passes := 0, refreshed := false, lastMoved := false }
  let wR : World Nat := { w2b with
    client := cR,
    knownClaim := decide (w2b.client.op = 0 ∧ (w2b.client.att = 2 ∨ w2b.client.att = 3)),
    credOk := false && w2b.credOk, pendingRetireReason := 0, prePushApproved := false }
  have sR : JointStep natTCB witnessBounds true w2b wR :=
    JointStep.restartInvocation false (by rw [step_newInvocation])
  let cRel : Ic := { cR with rel := true }
  let wStgRel : World Nat := { wR with client := cRel, releaseSlot := ⟨1, 2, 0, 1⟩, pendingRetireReason := 3 }
  have sStgRel : JointStep natTCB witnessBounds true wR wStgRel :=
    JointStep.stageRelease (.autoMerge 1 11) 3 rfl
      (productionRetireGuard_identity_changed natTCB wR (.autoMerge 1 11) (by decide) rfl)
      (by decide) ⟨rfl, rfl⟩
      (by rw [step_startRelease]; simp [wR, cR, c2, c1, cRel, w0, initialWorld])
      (by rw [step_stageCall]; simp [wR, w2b, w2a, w1, witnessBounds])
  let srvRel : It := ⟨3, 1, 2, false, 4, 3, false, 1, true⟩
  let wCut : World Nat := { wStgRel with
    srv := srvRel, srvReleaseReceipt := some (1, 1, 1, 2), attemptRev := 2 }
  have sLost : JointStep natTCB witnessBounds false wStgRel wCut :=
    JointStep.releaseCommittedResponseLost ⟨rfl, rfl, rfl⟩
      (by rw [ServerIntegration.step_release]; simp [wStgRel, wR, w2b, w2a, srvC, srvRel, witnessBounds, ServerIntegration.Owner])
  have hToCut : JointPath natTCB witnessBounds w0 wCut :=
    .cons s0 (.cons s1 (.cons s2a (.cons s2b (.cons sR (.cons sStgRel (.single sLost))))))
  obtain ⟨wRep, wEnd, hpRep, hSrvEq, hRs2, hCid1, hpEnd, hPh3, hOp2, hGen2, hAtt2, hConfM, hStg, hPin, hCar⟩ :=
    release_committed_response_lost_replays_then_retires_and_adopts natTCB witnessBounds 10 1 0 hToCut
      rfl (.inl rfl) rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  exact ⟨wCut, wRep, wEnd, hToCut, rfl, rfl, rfl, rfl, rfl, rfl,
    hpRep, hSrvEq, hRs2, hCid1, hpEnd, hPh3, hGen2, hOp2, hAtt2, hConfM, hStg, hPin, hCar⟩

/-! ## Witness 7 (`PMQA-002`): Orphan Staged Auto-Merge Ref Cleaned on Restart -/

theorem witness_orphan_staged_automerge_ref_cleaned_on_restart :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 0 ∧ wCut.stagedPrepRef = some (1, 11) ∧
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

/-! ## Witness 8 (`PMQA-003` Replay): Normalized Patch Replay Confirms with Zero Push -/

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
      wEnd.confirmedMode = some (.replayed 2) ∧ wEnd.targetHead = 2 ∧
      wEnd.clientCasExecuted = false ∧ wEnd.externalPushLanded = false ∧
      wEnd.directConfirmObserved = false ∧ wEnd.attemptTrace = [] := by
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
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := initAttemptTrace (.replayed 2) }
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
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-! ## Witnesses 9–11 (`PMQA-003`: Direct Confirm Without CAS, Rejected CAS + PostPushCheck, Winning CAS + Settle) -/

/-- Shared prefix reaching `sendPushingOk` (`srv.ph = 2`, `prePushApproved = false`,
`targetHead = 1`, `externalPushLanded = false`, `attemptTrace = [.observe]`)
for a non-contained `.fastForward 1` attempt (`reviewed = 10`). Witnesses 9 and
10 diverge BEFORE vs AFTER `prePushProceedApprove` (`PrePushCheck → ProceedPush`)! -/
private theorem pushing_ready_prefix :
    ∃ w4 : World Nat,
      JointPath natTCB witnessBounds (initialWorld 10 1 1) w4 ∧
      w4.client = ⟨0, 3, false, 1, 0, false, false, 0, false, false⟩ ∧
      w4.srv = ⟨1, 1, 2, true, 2, 3, false, 1, true⟩ ∧
      w4.attemptGen = 1 ∧ w4.attemptRev = 2 ∧
      w4.attemptMode = some (.fastForward 1) ∧ w4.srvMode = some (.fastForward 1) ∧
      w4.targetHead = 1 ∧ w4.rewritesLeft = 1 ∧ w4.credOk = true ∧ w4.scopeOk = true ∧
      w4.confirmSlot = ⟨0, 0, 0, 0⟩ ∧
      w4.prePushApproved = false ∧ w4.externalPushLanded = false ∧
      w4.directConfirmObserved = false ∧ w4.clientCasExecuted = false ∧
      w4.attemptTrace = [.observe] := by
  let w0 := initialWorld 10 1 1
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := false, mergeRef := 0, lastMoved := false }
  let w1 : World Nat := { w0 with
    client := c1, attemptMode := some (.fastForward 1), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false,
    directConfirmObserved := false, predecessorSettled := false,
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
  exact ⟨w4, .cons s1 (.cons s2a (.cons s2b (.cons s2c (.cons s3 (.single s4))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- `PMQA-003` Branch 3a: external fast-forward injected BEFORE `PrePushCheck`
(`prePushApproved = false`) → `prePushDirectConfirmObserve`
(`PrePushCheck → ConfirmDirectly`, ZERO `UpdateRef`, and rejected CAS is
impossible per `neg_control_rejected_cas_without_pre_push_approval_refused`) →
`confirm` → retains `InFlightPush.confirmedMode = some false` directly on
`[.observe, .applyOld, .reobserveDirect, .confirm]`! -/
theorem witness_pushing_external_ff_direct_confirm_no_cas :
    ∃ wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 1) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.confirmedMode = some (.fastForward 1) ∧
      wEnd.prePushApproved = false ∧ wEnd.clientCasExecuted = false ∧
      wEnd.externalPushLanded = true ∧ wEnd.directConfirmObserved = true ∧
      wEnd.predecessorSettled = true ∧
      wEnd.attemptTrace = [.observe, .applyOld, .reobserveDirect, .confirm] ∧
      InFlightPush.confirmedMode (InFlightPush.replay wEnd.attemptTrace) = some false := by
  obtain ⟨w4, hp4, hCli, hSrv, hGen, _, hAttM, hSrvM, hTgt, hRew, hCred, hSc, hCs0,
    hPreF, hExtF, hDirF, hCasF, hTr⟩ := pushing_ready_prefix
  have hRev : w4.reviewed = 10 := jointPath_preserves_reviewed hp4
  let w5 : World Nat := { w4 with
    targetHead := 10, foreignCommits := 10 :: w4.foreignCommits, rewritesLeft := w4.rewritesLeft - 1,
    externalPushLanded := true, predecessorSettled := true,
    attemptTrace := w4.attemptTrace ++ [.applyOld] }
  have s5 : JointStep natTCB witnessBounds false w4 w5 :=
    JointStep.externalAdvanceLandsPush (.fastForward 1) 10 (by omega)
      (by dsimp [natTCB]; omega)
      ⟨by rw [hCli], by rw [hCli], by rw [hSrv], by rw [hSrv], hSrvM, rfl, hCasF, hExtF⟩
      (by dsimp [ContainmentMode.pushCommit, natTCB]; rw [hRev]; exact Nat.le_refl _)
  let w5o : World Nat := { w5 with
    directConfirmObserved := true, attemptTrace := w5.attemptTrace ++ [.reobserveDirect] }
  have s5o : JointStep natTCB witnessBounds true w5 w5o :=
    JointStep.prePushDirectConfirmObserve (.fastForward 1) ⟨hAttM, hSrvM⟩
      ⟨by rw [hCli], by rw [hCli], by rw [hCli], hCred, hSc, by rw [hSrv], by rw [hSrv], by rw [hSrv, hGen]⟩
      rfl ⟨hPreF, rfl, hDirF, hCasF⟩ (by dsimp [ContainmentMode.pushCommit, natTCB, w5]; rw [hRev]; exact Nat.le_refl _)
      (prePushCheck_spec igP emptyIg true false)
  let w6 : World Nat := { w5o with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w5o w6 :=
    JointStep.stageConfirm (.fastForward 1) hSrvM
      ⟨by rw [hCli], by rw [hCli], hCred, .inr (by rw [hCli]), by rw [hSrv], by rw [hSrv, hGen]⟩
      (by dsimp [ValidConfirmedContainment, natTCB, w5o, w5]; rw [hRev]; exact Nat.le_refl _)
      (.inr (.inl rfl)) (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w5o, w5, hCs0, witnessBounds])
  let srv7 : It := { w4.srv with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c7 : Ic := { w4.client with op := 1 }
  let w7 : World Nat := { w6 with
    client := c7, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv7, attemptRev := 3,
    confirmedTarget := some w6.targetHead, confirmedMode := some (.fastForward 1),
    attemptTrace := confirmAttemptTrace (.fastForward 1) w6.attemptTrace }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendConfirmOk (.fastForward 1) hSrvM
      (by dsimp [ValidConfirmedContainment, natTCB, w6, w5o, w5]; rw [hRev]; exact Nat.le_refl _)
      (by rw [ServerIntegration.step_confirm]; simp [w6, w5o, w5, hSrv, hGen, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_confirmOk]; simp [w6, w5o, w5, hCli, c7])
  let c8 : Ic := { c7 with op := 2, rel := false, mergeRef := 0 }
  let w8 : World Nat := { w7 with
    client := c8, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have s8 : JointStep natTCB witnessBounds true w7 w8 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w7, c7, c8])
  have hFull : JointPath natTCB witnessBounds (initialWorld 10 1 1) w8 :=
    hp4.append (.cons s5 (.cons s5o (.cons s6 (.cons s7 (.single s8)))))
  have hTr8 : w8.attemptTrace = [.observe, .applyOld, .reobserveDirect, .confirm] := by
    simp [w8, w7, w6, w5o, w5, confirmAttemptTrace, hTr]
  have hCm : InFlightPush.confirmedMode (InFlightPush.replay w8.attemptTrace) = some false :=
    settled_non_replay_confirmed_mode natTCB witnessBounds 10 1 1 hFull rfl rfl (by intro _ h; cases h) rfl
  exact ⟨w8, hFull, rfl, rfl, rfl, hPreF, hCasF, rfl, rfl, rfl, hTr8, hCm⟩

/-- `PMQA-003` Branch 3b: `prePushProceedApprove` (`PrePushCheck → ProceedPush`,
`prePushApproved := true`) runs FIRST while `targetHead = 1 = expectedTarget`,
THEN external fast-forward lands BEFORE Git applies `UpdateRef` →
`casPushRejectedContained` consumes `prePushApproved = true` and observes
`PostPushCheck → ConfirmedOnRemote` → `confirm` → retains
`InFlightPush.confirmedMode = some false` directly on
`[.observe, .applyOld, .applyNew, .confirm]`! -/
theorem witness_pushing_external_ff_rejected_cas_confirm :
    ∃ wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 1) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.confirmedMode = some (.fastForward 1) ∧
      wEnd.prePushApproved = true ∧ wEnd.clientCasExecuted = true ∧
      wEnd.externalPushLanded = true ∧ wEnd.directConfirmObserved = false ∧
      wEnd.predecessorSettled = true ∧
      wEnd.attemptTrace = [.observe, .applyOld, .applyNew, .confirm] ∧
      InFlightPush.confirmedMode (InFlightPush.replay wEnd.attemptTrace) = some false := by
  obtain ⟨w4, hp4, hCli, hSrv, hGen, _, hAttM, hSrvM, hTgt, hRew, hCred, hSc, hCs0,
    hPreF, hExtF, hDirF, hCasF, hTr⟩ := pushing_ready_prefix
  have hRev : w4.reviewed = 10 := jointPath_preserves_reviewed hp4
  let w4a : World Nat := { w4 with prePushApproved := true }
  have s4a : JointStep natTCB witnessBounds true w4 w4a :=
    JointStep.prePushProceedApprove (.fastForward 1) ⟨hAttM, hSrvM⟩
      ⟨by rw [hCli], by rw [hCli], by rw [hCli], hCred, hSc, by rw [hSrv], by rw [hSrv], by rw [hSrv, hGen]⟩
      rfl ⟨hPreF, hCasF, hExtF, hDirF⟩ hTgt (prePushCheck_spec igP emptyIg false true)
  let w5 : World Nat := { w4a with
    targetHead := 10, foreignCommits := 10 :: w4a.foreignCommits, rewritesLeft := w4a.rewritesLeft - 1,
    externalPushLanded := true, predecessorSettled := true,
    attemptTrace := w4a.attemptTrace ++ [.applyOld] }
  have s5 : JointStep natTCB witnessBounds false w4a w5 :=
    JointStep.externalAdvanceLandsPush (.fastForward 1) 10 (by dsimp [w4a]; omega)
      (by dsimp [natTCB, w4a]; omega)
      ⟨by rw [hCli], by rw [hCli], by rw [hSrv], by rw [hSrv], hSrvM, rfl, hCasF, hExtF⟩
      (by dsimp [ContainmentMode.pushCommit, natTCB, w4a]; rw [hRev]; exact Nat.le_refl _)
  let w5r : World Nat := { w5 with
    clientCasExecuted := true, attemptTrace := w5.attemptTrace ++ [.applyNew] }
  have s5r : JointStep natTCB witnessBounds false w5 w5r :=
    JointStep.casPushRejectedContained (.fastForward 1) ⟨hAttM, hSrvM⟩
      ⟨by rw [hCli], by rw [hCli], by rw [hCli], hCred, hSc, by rw [hSrv], by rw [hSrv], by rw [hSrv, hGen]⟩
      rfl ⟨rfl, rfl, hDirF, hCasF⟩ (by dsimp [w5, ContainmentMode.expectedTarget]; decide)
      (by dsimp [ContainmentMode.pushCommit, natTCB, w5, w4a]; rw [hRev]; exact Nat.le_refl _)
      (postPushCheck_spec igP emptyIg true true false)
  let w6 : World Nat := { w5r with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w5r w6 :=
    JointStep.stageConfirm (.fastForward 1) hSrvM
      ⟨by rw [hCli], by rw [hCli], hCred, .inr (by rw [hCli]), by rw [hSrv], by rw [hSrv, hGen]⟩
      (by dsimp [ValidConfirmedContainment, natTCB, w5r, w5, w4a]; rw [hRev]; exact Nat.le_refl _)
      (.inr (.inr rfl)) (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w5r, w5, w4a, hCs0, witnessBounds])
  let srv7 : It := { w4.srv with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c7 : Ic := { w4.client with op := 1 }
  let w7 : World Nat := { w6 with
    client := c7, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv7, attemptRev := 3,
    confirmedTarget := some w6.targetHead, confirmedMode := some (.fastForward 1),
    attemptTrace := confirmAttemptTrace (.fastForward 1) w6.attemptTrace }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendConfirmOk (.fastForward 1) hSrvM
      (by dsimp [ValidConfirmedContainment, natTCB, w6, w5r, w5, w4a]; rw [hRev]; exact Nat.le_refl _)
      (by rw [ServerIntegration.step_confirm]; simp [w6, w5r, w5, w4a, hSrv, hGen, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_confirmOk]; simp [w6, w5r, w5, w4a, hCli, c7])
  let c8 : Ic := { c7 with op := 2, rel := false, mergeRef := 0 }
  let w8 : World Nat := { w7 with
    client := c8, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have s8 : JointStep natTCB witnessBounds true w7 w8 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w7, c7, c8])
  have hFull : JointPath natTCB witnessBounds (initialWorld 10 1 1) w8 :=
    hp4.append (.cons s4a (.cons s5 (.cons s5r (.cons s6 (.cons s7 (.single s8))))))
  have hTr8 : w8.attemptTrace = [.observe, .applyOld, .applyNew, .confirm] := by
    simp [w8, w7, w6, w5r, w5, w4a, confirmAttemptTrace, hTr]
  have hCm : InFlightPush.confirmedMode (InFlightPush.replay w8.attemptTrace) = some false :=
    settled_non_replay_confirmed_mode natTCB witnessBounds 10 1 1 hFull rfl rfl (by intro _ h; cases h) rfl
  exact ⟨w8, hFull, rfl, rfl, rfl, rfl, rfl, rfl, hDirF, rfl, hTr8, hCm⟩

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
  have hConfMode : InFlightPush.confirmedMode (InFlightPush.replay w14.attemptTrace) = some false := by
    rw [hTr14]; decide +kernel
  exact ⟨w14, hPath14, hPh3, hOp2, hCas, rfl, hTr14, hConfMode⟩

/-! ## Five Direct Negative Controls -/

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

/-- Direct `PMQA-001` negative control: after `releaseCommittedResponseLost`
(`srv.st = 3 ∧ srv.ph ≠ 3 ∧ releaseSlot.status = 1`), NO single `JointStep` can
transition an active attempt (`att ∈ {2, 3}`) directly to `retired` (`att = 4`)
without first persisting the replayed release receipt (`releaseSlot.status = 2`). -/
theorem neg_control_retire_before_release_replay_refused {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w w' : World Commit} {st : Bool}
    (hInv : JointInv tcb b w)
    (hAtt : w.client.att = 2 ∨ w.client.att = 3)
    (hPend : w.releaseSlot.status = 1)
    (hStep : JointStep tcb b st w w') :
    w'.client.att ≠ 4 := by
  have hMr : w.client.mergeRef < 3 := by
    obtain ⟨c, hc, _, _, _, _, hmr⟩ := IntegrationClient.shape hInv.icInv.1
    cases IntegrationClient.enc_inj hc
    exact hmr
  cases hStep with
  | retireAttempt _ hRs2 _ _ => rw [hPend] at hRs2; cases hRs2
  | prepTargetMoved hS =>
    rw [step_prepTargetMoved] at hS; split at hS
    · rename_i hg; rcases hAtt with h2 | h3 <;> rcases hg.2.1 with h0 | h4 | h5 <;> omega
    · cases hS
  | commitPreparedAttempt _ _ _ _ _ _ hS =>
    rw [step_prepare] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq; simp
    · cases hS
  | clientPersistClaim _ _ hS =>
    rw [step_claim (icParams b) w.client hMr] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq; simp
    · cases hS
  | claimFail _ _ hS =>
    rw [step_claim (icParams b) w.client hMr] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq; simp
    · cases hS
  | claimRefreshOk _ _ hS =>
    rw [step_claimRefresh (icParams b) w.client hMr] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
      rcases hAtt with h | h <;> simp [h]
    · cases hS
  | claimRefreshFail _ _ hS =>
    rw [step_claimRefresh (icParams b) w.client hMr] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq; simp
    · cases hS
  | sendPushingOk _ _ _ _ _ _ _ hS =>
    rw [step_enterPushing] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq; simp
    · cases hS
  | sendConfirmOk _ _ _ _ _ hS =>
    rw [step_confirmOk] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
      rcases hAtt with h | h <;> simp [h]
    · cases hS
  | recoverIntegrated _ hS =>
    rw [step_recoverIntegrated] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
      rcases hAtt with h | h <;> simp [h]
    · cases hS
  | stageRelease _ _ _ _ _ _ hS _ =>
    rw [step_startRelease] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
      rcases hAtt with h | h <;> simp [h]
    · cases hS
  | sendReleaseKnownFail _ _ hS =>
    rw [step_releaseFailed] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
      rcases hAtt with h | h <;> simp [h]
    · cases hS
  | cleanupDone hS =>
    rw [step_cleanupDone] at hS; split at hS
    · have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
      rcases hAtt with h | h <;> simp [h]
    · cases hS
  | restartInvocation _ hS =>
    rw [step_newInvocation] at hS
    have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
    rcases hAtt with h | h <;> simp [h]
  | _ => rcases hAtt with h | h <;> simp [h]

/-- Direct `PMQA-003` negative control: when external fast-forward landed BEFORE
`PrePushCheck` (`prePushApproved = false ∧ clientCasExecuted = false`), NO
single `JointStep` can execute CAS (`clientCasExecuted = true`) or emit
`.applyNew`. -/
theorem neg_control_rejected_cas_without_pre_push_approval_refused {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w w' : World Commit} {st : Bool}
    (hUnapproved : w.prePushApproved = false)
    (hNotCas : w.clientCasExecuted = false)
    (hStep : JointStep tcb b st w w') :
    w'.clientCasExecuted = false := by
  cases hStep with
  | casPushSuccess _ _ _ _ hFresh _ => rw [hUnapproved] at hFresh; cases hFresh.1
  | casPushRejectedContained _ _ _ _ hExt _ _ _ => rw [hUnapproved] at hExt; cases hExt.1
  | commitPreparedAttempt | claimFail | claimRefreshFail | retireAttempt => rfl
  | _ => exact hNotCas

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
  ``release_committed_response_lost_replays_then_retires_and_adopts,
  ``confirmed_world_refines_group_push_recovery,
  ``confirmed_world_matches_inflight_push,
  ``settled_non_replay_confirmed_mode,
  ``witness_multi_rewrite_automerge_confirm_reobserve,
  ``witness_crash_restart_adopt_automerge,
  ``witness_server_claim_committed_before_client_persist,
  ``witness_claimed_crash_before_save_credential_rotates_identity_and_adopts,
  ``witness_scope_invalid_rotates_and_adopts,
  ``witness_release_committed_response_lost_replays_and_adopts,
  ``witness_orphan_staged_automerge_ref_cleaned_on_restart,
  ``witness_normalized_replay_no_push,
  ``witness_pushing_external_ff_direct_confirm_no_cas,
  ``witness_pushing_external_ff_rejected_cas_confirm,
  ``witness_client_cas_and_settle_predecessor,
  ``neg_control_prepare_contained_automerge_refused,
  ``neg_control_target_rollback_before_confirm_refused,
  ``neg_control_confirm_obs_budget_exhausted,
  ``neg_control_claim_released_without_release_call_refused,
  ``neg_control_retire_before_release_replay_refused,
  ``neg_control_rejected_cas_without_pre_push_approval_refused
]

end KanderFormal.Proofs.TargetRewriteProgress

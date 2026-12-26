import KanderFormal.Proofs.TargetRewriteRoutes
import KanderFormal.Proofs.TargetRewriteBridge
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration
open KanderFormal.Proofs.ProofKit

private def natTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  merge_strict_target t r m h := by cases h; omega
  replayVerified _ _ := False

private theorem nat_anc {a b : Nat} (h : a ≤ b := by decide) : natTCB.Anc a b := h
private theorem nat_not_anc {a b : Nat} (h : ¬(a ≤ b) := by decide) : ¬natTCB.Anc a b := h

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

private def wCleanup (w : World Nat) : World Nat :=
  { w with
    client := { w.client with op := 2, rel := false, mergeRef := 0 },
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }

private theorem step_wCleanup {tcb : ExternalTCB Nat} {w : World Nat} (hOp1 : w.client.op = 1) :
    JointStep tcb witnessBounds true w (wCleanup w) :=
  JointStep.cleanupDone (by rw [step_cleanupDone]; simp [hOp1])

private def wRestart (w : World Nat) : World Nat :=
  { w with
    client := { w.client with passes := 0, refreshed := false, lastMoved := false },
    knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
    credOk := false && w.credOk, pendingRetireReason := 0, prePushApproved := false }

private theorem step_wRestart {tcb : ExternalTCB Nat} (w : World Nat) :
    JointStep tcb witnessBounds true w (wRestart w) :=
  JointStep.restartInvocation false (by rw [step_newInvocation])

private def amW0 : World Nat := initialWorld 10 1 0
private def amW0s : World Nat := { amW0 with stagedPrepRef := some (1, 11) }
private def amC1 : Ic := { amW0.client with att := 1, rel := false, attempts := 1, contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
private def amW1 : World Nat :=
  { amW0s with
    client := amC1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 1 11) }
private def amSrvC : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
private def amW2a : World Nat := { amW1 with srv := amSrvC, srvMode := some (.autoMerge 1 11), srvClaimReceipt := some (1, 1, 1) }
private def amC2 : Ic := { amC1 with att := 2, rel := false, mergeRef := 1 }
private def amW2b : World Nat := { amW2a with client := amC2, attemptGen := 1, attemptRev := 1 }

private theorem am_s0 : JointStep natTCB witnessBounds true amW0 amW0s :=
  JointStep.stageAutoMergeRef 1 11 false ⟨rfl, .inl rfl⟩ rfl rfl
    ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
    ⟨nat_anc, nat_anc, nat_not_anc⟩

private theorem am_s1 : JointStep natTCB witnessBounds true amW0s amW1 :=
  @JointStep.commitPreparedAttempt _ natTCB witnessBounds amW0s amC1 (.autoMerge 1 11) false rfl
    ⟨nat_anc, nat_anc, nat_not_anc⟩ rfl ⟨by decide, rfl⟩
    (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, amW0s, amW0, initialWorld, witnessBounds, amC1])

private theorem am_s2a : JointStep natTCB witnessBounds true amW1 amW2a :=
  JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [amW1, amW0s, amW0, initialWorld] at h)
    (by rw [ServerIntegration.step_claim]; simp [amW1, amW0s, amW0, initialWorld, witnessBounds, ServerIntegration.Valid, amSrvC, amC1])

private theorem am_s2b : JointStep natTCB witnessBounds true amW2a amW2b :=
  JointStep.clientPersistClaim 1 rfl
    (by dsimp [amW2a, amW1]; rw [step_claim (icParams witnessBounds) amC1 (by decide)]; simp [amC1, amC2, amW0, initialWorld])

private theorem am_to_w1 : JointPath natTCB witnessBounds amW0 amW1 := .cons am_s0 (.single am_s1)
private theorem am_to_w2a : JointPath natTCB witnessBounds amW0 amW2a := .cons am_s0 (.cons am_s1 (.single am_s2a))
private theorem am_to_w2b : JointPath natTCB witnessBounds amW0 amW2b := .cons am_s0 (.cons am_s1 (.cons am_s2a (.single am_s2b)))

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
    JointStep.externalAdvance 2 (by decide) nat_anc (by intro _ h; simp [w0, initialWorld] at h)
  let c2 : Ic := { w1.client with mergeRef := 0, lastMoved := true, passes := 1 }
  let w2 : World Nat := { w1 with client := c2, stagedPrepRef := none, carriedRef := none }
  have s2 : JointStep natTCB witnessBounds false w1 w2 :=
    JointStep.prepTargetMoved (by rw [step_prepTargetMoved]; simp [w1, w0, initialWorld, witnessBounds, c2])
  let w3 : World Nat := { w2 with targetHead := 3, foreignCommits := [3, 2, 1], rewritesLeft := 1 }
  have s3 : JointStep natTCB witnessBounds false w2 w3 :=
    JointStep.externalAdvance 3 (by decide) nat_anc (by intro _ h; simp [w2, c2, w1, w0, initialWorld] at h)
  let w3s : World Nat := { w3 with stagedPrepRef := some (3, 11) }
  have s3s : JointStep natTCB witnessBounds true w3 w3s :=
    JointStep.stageAutoMergeRef 3 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨nat_anc, nat_anc, nat_not_anc⟩
  let c4 : Ic := { w3.client with att := 1, rel := false, attempts := 1, contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  let w4 : World Nat := { w3s with
    client := c4, attemptMode := some (.autoMerge 3 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (3, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 3 11) }
  have s4 : JointStep natTCB witnessBounds true w3s w4 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w3s c4 (.autoMerge 3 11) false rfl
      ⟨nat_anc, nat_anc, nat_not_anc⟩ rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3s, w3, w2, w1, w0, initialWorld, witnessBounds, c2, c4])
  let w5a : World Nat := { w4 with srv := amSrvC, srvMode := some (.autoMerge 3 11), srvClaimReceipt := some (1, 1, 1) }
  have s5a : JointStep natTCB witnessBounds true w4 w5a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w4, w3s, w3, w2, w1, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w4, w3s, w3, w2, w1, w0, initialWorld, witnessBounds, ServerIntegration.Valid, amSrvC, c4])
  let c5 : Ic := { c4 with att := 2, rel := false, mergeRef := 1 }
  let w5 : World Nat := { w5a with client := c5, attemptGen := 1, attemptRev := 1 }
  have s5b : JointStep natTCB witnessBounds true w5a w5 :=
    JointStep.clientPersistClaim 1 rfl
      (by rw [step_claim (icParams witnessBounds) c4 (by decide)]; simp [c4, c5, c2, w3, w2, w1, w0, initialWorld])
  let w5c : World Nat := { w5 with credOk := true }
  have s5c : JointStep natTCB witnessBounds true w5 w5c :=
    JointStep.saveCredential (.autoMerge 3 11) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [w5, w5a, w4]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [w5, w5a, amSrvC] at h2) (fun _ => .inl (by simp [w5, w5a, w4])))
  let w6 : World Nat := { w5c with pushingSlot := ⟨1, 0, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w5c w6 :=
    JointStep.stagePushing ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      (by rw [step_stageCall]; simp [w5c, w5, w5a, w4, witnessBounds])
  let srv7 : It := { amSrvC with ph := 2, rev := 2, ob := true }
  let c7 : Ic := { c5 with att := 3 }
  let w7 : World Nat := { w6 with client := c7, pushingSlot := ⟨2, 0, 0, 1⟩, srv := srv7, attemptRev := 2 }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendPushingOk (.autoMerge 3 11) rfl rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; simp [w6, w5c, w5, w5a, amSrvC, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_enterPushing]; simp [w6, w5c, w5, c5, c4, c7, c2, w3, w2, w1, w0, initialWorld])
  let w7a : World Nat := { w7 with prePushApproved := true }
  have s7a : JointStep natTCB witnessBounds true w7 w7a :=
    JointStep.prePushProceedApprove (.autoMerge 3 11) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      rfl ⟨rfl, rfl, rfl, rfl⟩ rfl (prePushCheck_spec igP emptyIg false true)
  let w8 : World Nat := { w7a with targetHead := 11, clientCasExecuted := true, attemptTrace := w7a.attemptTrace ++ [.applyNew] }
  have s8 : JointStep natTCB witnessBounds true w7a w8 :=
    JointStep.casPushSuccess (.autoMerge 3 11) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ rfl ⟨rfl, rfl, rfl, rfl⟩ rfl
  let w9 : World Nat := { w8 with targetHead := 12, foreignCommits := [12, 3, 2, 1], rewritesLeft := 0 }
  have s9 : JointStep natTCB witnessBounds false w8 w9 :=
    JointStep.externalAdvance 12 (by decide) nat_anc (by intro _ h; simp [w8] at h)
  let w10 : World Nat := { w9 with confirmSlot := ⟨0, 0, 1, 0⟩ }
  have s10 : JointStep natTCB witnessBounds false w9 w10 :=
    JointStep.observeConfirmMove (.autoMerge 3 11) rfl ⟨nat_anc, nat_anc, nat_anc⟩
      (confirmObserve_spec igP emptyIg true true false false)
      (by rw [step_observeConfirmMove]; simp [w9, w8, w7a, w7, w6, w5c, w5, w5a, w4, witnessBounds])
  let w11 : World Nat := { w10 with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s11 : JointStep natTCB witnessBounds true w10 w11 :=
    JointStep.stageConfirm (.autoMerge 3 11) rfl ⟨rfl, rfl, rfl, .inr rfl, rfl, rfl⟩
      ⟨nat_anc, nat_anc, nat_anc⟩ (.inr (.inr rfl))
      (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w10, witnessBounds])
  let srv12 : It := { srv7 with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c12 : Ic := { c7 with op := 1 }
  let w12 : World Nat := { w11 with
    client := c12, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv12, attemptRev := 3,
    confirmedTarget := some 12, confirmedMode := some (.autoMerge 3 11),
    attemptTrace := confirmAttemptTrace (.autoMerge 3 11) w11.attemptTrace }
  have s12 : JointStep natTCB witnessBounds true w11 w12 :=
    JointStep.sendConfirmOk (.autoMerge 3 11) rfl ⟨nat_anc, nat_anc, nat_anc⟩
      (by rw [ServerIntegration.step_confirm]; simp [w11, w10, w9, w8, w7a, w7, w6, w5c, w5, srv7, amSrvC, srv12, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w11])
      (by rw [step_confirmOk]; simp [w11, w10, w9, w8, w7a, w7, c7, c5, c4, c12, c2, w3, w2, w1, w0, initialWorld])
  let w13 := wCleanup w12
  have hPath : JointPath natTCB witnessBounds w0 w13 :=
    .cons s1 (.cons s2 (.cons s3 (.cons s3s (.cons s4 (.cons s5a (.cons s5b (.cons s5c
      (.cons s6 (.cons s7 (.cons s7a (.cons s8 (.cons s9 (.cons s10 (.cons s11 (.cons s12 (.single (step_wCleanup (w := w12) rfl)))))))))))))))))
  have ⟨_, hAll⟩ := never_overwrites_foreign_commits natTCB witnessBounds 10 1 3 hPath
  exact ⟨w13, hPath, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
    by simp [w13, wCleanup, w12, w11, w10, w9], by simp [w13, wCleanup, w12, w11, w10, w9],
    by simp [w13, wCleanup, w12, w11, w10, w9], hAll⟩

theorem witness_crash_restart_adopt_automerge :
    ∃ wMid wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wMid ∧
      wMid.attemptMode = some (.autoMerge 1 11) ∧
      wMid.pinnedRef = some (1, 11) ∧
      wMid.client.attempts = 2 ∧
      StableRecoveryPath natTCB witnessBounds wMid wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let c2 : Ic := { amC1 with att := 5, rel := false, mergeRef := 2 }
  let w2 : World Nat := { amW1 with
    client := c2, carriedRef := some (1, 11), pinnedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := [] }
  have s2 : JointStep natTCB witnessBounds false amW1 w2 :=
    JointStep.claimFail
      ⟨by simp [amW1, amW0s, amW0, initialWorld, ServerIntegration.Valid], by simp [amW1, amW0s, amW0, initialWorld]⟩
      (by intro k g r h; simp [amW1, amW0s, amW0, initialWorld] at h)
      (by dsimp [amW1]; rw [step_claim (icParams witnessBounds) amC1 (by decide)]; simp [amC1, c2, amW0, initialWorld])
  let w3 := wRestart w2
  let w3s : World Nat := { w3 with stagedPrepRef := some (1, 11) }
  have s3s : JointStep natTCB witnessBounds true w3 w3s :=
    JointStep.stageAutoMergeRef 1 11 true ⟨rfl, .inr (.inr rfl)⟩ rfl rfl
      ⟨by decide, rfl, (adoptInputs_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (adoptRefMatch_iff igP emptyIg true true).mpr ⟨rfl, rfl⟩⟩ ⟨nat_anc, nat_anc, nat_not_anc⟩
  let c4 : Ic := { w3.client with att := 1, rel := false, attempts := 2, contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  let wMid : World Nat := { w3s with
    client := c4, attemptMode := some (.autoMerge 1 11), attemptKey := 2,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := false, attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s4 : JointStep natTCB witnessBounds true w3s wMid :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w3s c4 (.autoMerge 1 11) true rfl
      ⟨nat_anc, nat_anc, nat_not_anc⟩ rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3s, w3, wRestart, w2, c2, amC1, c4, amW0, initialWorld, witnessBounds])
  have hToMid : JointPath natTCB witnessBounds amW0 wMid :=
    am_to_w1.append (.cons s2 (.cons (step_wRestart w2) (.cons s3s (.single s4))))
  obtain ⟨wEnd, hFromMid, hPh3, hOp2, hStg, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 false hToMid
      (fun t => ⟨max t 10 + 1, rfl⟩) (fun _ => by decide) (fun _ => by decide) (fun _ => by decide) (fun _ => ⟨by decide, by decide, by decide⟩)
  exact ⟨wMid, wEnd, hToMid, rfl, rfl, rfl, hFromMid, hPh3, hOp2, hStg, hPin, hCar⟩

theorem witness_server_claim_committed_before_client_persist :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 1 ∧ wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧
      wCut.srvClaimReceipt = some (1, 1, 1) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 1 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 1 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨wEnd, hp, hPh3, hOp2, hGenE, hAttE, hStg, hPinE, hCarE⟩ :=
    server_claim_cut_continues_same_generation natTCB witnessBounds 10 1 0 am_to_w2a
      rfl rfl rfl rfl rfl rfl (fun _ => rfl) (by decide)
  exact ⟨amW2a, wEnd, am_to_w2a, rfl, rfl, rfl, rfl, hp, hPh3, hGenE, hOp2, hAttE, hStg, hPinE, hCarE⟩

theorem witness_claimed_crash_before_save_credential_rotates_identity_and_adopts :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 2 ∧ wCut.credOk = false ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧ wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
      wEnd.confirmedMode = some (.autoMerge 1 11) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨wEnd, hp, hPh3, hOp2, hGenE, hAttE, hConfM, hStg, hPinE, hCarE⟩ :=
    claimed_cut_without_credential_rotates_identity_and_adopts natTCB witnessBounds 10 1 0 am_to_w2b
      rfl (.inl rfl) rfl rfl rfl (by decide) (by decide) (by decide) (by decide)
  exact ⟨amW2b, wEnd, am_to_w2b, rfl, rfl, rfl, rfl, rfl, hp, hPh3, hGenE, hOp2, hAttE, hConfM, hStg, hPinE, hCarE⟩

theorem witness_scope_invalid_rotates_and_adopts :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 2 ∧ wCut.credOk = true ∧ wCut.scopeOk = false ∧
      wCut.srv.st = 1 ∧ wCut.srv.gen = 1 ∧ wCut.pinnedRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.gen = 2 ∧ wEnd.client.op = 2 ∧ wEnd.client.attempts = 2 ∧
      wEnd.confirmedMode = some (.autoMerge 1 11) ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  let w2c : World Nat := { amW2b with credOk := true }
  have s2c : JointStep natTCB witnessBounds true amW2b w2c :=
    JointStep.saveCredential (.autoMerge 1 11) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [amW2b, amW2a, amW1]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [amW2b, amW2a, amSrvC] at h2) (fun _ => .inl rfl))
  let wCut : World Nat := { w2c with scopeOk := false }
  have hToCut : JointPath natTCB witnessBounds amW0 wCut :=
    am_to_w2b.append (.cons s2c (.single (JointStep.invalidateScope ⟨rfl, .inr (.inl rfl)⟩)))
  obtain ⟨wEnd, hp, hPh3, hOp2, hGenE, hAttE, hConfM, hStg, hPinE, hCarE⟩ :=
    scope_invalid_cut_rotates_and_adopts natTCB witnessBounds 10 1 0 hToCut
      rfl (.inl rfl) rfl rfl rfl rfl rfl (by decide) (by decide) (by decide) (by decide)
  exact ⟨wCut, wEnd, hToCut, rfl, rfl, rfl, rfl, rfl, rfl, hp, hPh3, hGenE, hOp2, hAttE, hConfM, hStg, hPinE, hCarE⟩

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
  let wR := wRestart amW2b
  let cRel : Ic := { wR.client with rel := true }
  let wStgRel : World Nat := { wR with client := cRel, releaseSlot := ⟨1, 2, 0, 1⟩, pendingRetireReason := 3 }
  have sStgRel : JointStep natTCB witnessBounds true wR wStgRel :=
    JointStep.stageRelease (.autoMerge 1 11) 3 rfl
      (productionRetireGuard_identity_changed natTCB wR (.autoMerge 1 11) (by decide) rfl)
      (by decide) ⟨rfl, rfl⟩
      (by rw [step_startRelease]; simp [wR, wRestart, amW2b, amC2, amC1, cRel, amW0, initialWorld])
      (by rw [step_stageCall]; simp [wR, wRestart, amW2b, amW2a, amW1, witnessBounds])
  let srvRel : It := ⟨3, 1, 2, false, 4, 3, false, 1, true⟩
  let wCut : World Nat := { wStgRel with srv := srvRel, srvReleaseReceipt := some (1, 1, 1, 2), attemptRev := 2 }
  have sLost : JointStep natTCB witnessBounds false wStgRel wCut :=
    JointStep.releaseCommittedResponseLost ⟨rfl, rfl, rfl⟩
      (by rw [ServerIntegration.step_release]; simp [wStgRel, wR, wRestart, amW2b, amW2a, amSrvC, srvRel, witnessBounds, ServerIntegration.Owner])
  have hToCut : JointPath natTCB witnessBounds amW0 wCut :=
    am_to_w2b.append (.cons (step_wRestart amW2b) (.cons sStgRel (.single sLost)))
  obtain ⟨wRep, wEnd, hpRep, hSrvEq, hRs2, hCid1, hpEnd, hPh3, hOp2, hGen2, hAtt2, hConfM, hStg, hPin, hCar⟩ :=
    release_committed_response_lost_replays_then_retires_and_adopts natTCB witnessBounds 10 1 0 hToCut
      rfl (.inl rfl) rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  exact ⟨wCut, wRep, wEnd, hToCut, rfl, rfl, rfl, rfl, rfl, rfl,
    hpRep, hSrvEq, hRs2, hCid1, hpEnd, hPh3, hGen2, hOp2, hAtt2, hConfM, hStg, hPin, hCar⟩

theorem witness_orphan_staged_automerge_ref_cleaned_on_restart :
    ∃ wCut wEnd,
      JointPath natTCB witnessBounds (initialWorld 10 1 0) wCut ∧
      wCut.client.att = 0 ∧ wCut.stagedPrepRef = some (1, 11) ∧
      StableRecoveryPath natTCB witnessBounds wCut wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨wEnd, hp, hPh3, hOp2, hStg, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 false (.single am_s0)
      (fun t => ⟨max t 10 + 1, rfl⟩) (fun _ => by decide) (fun _ => by decide) (fun _ => by decide) (fun _ => ⟨by decide, by decide, by decide⟩)
  exact ⟨amW0s, wEnd, .single am_s0, rfl, rfl, hp, hPh3, hOp2, hStg, hPin, hCar⟩

private def replayNatTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  merge_strict_target t r m h := by cases h; omega
  replayVerified _ t := t = 2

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
  let c2 : Ic := { w1.client with att := 1, rel := false, attempts := 1, contained := true, autoMerge := false, mergeRef := 0, lastMoved := false }
  let w2 : World Nat := { w1 with
    client := c2, attemptMode := some (.replayed 2), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false, directConfirmObserved := false,
    predecessorSettled := true, attemptTrace := initAttemptTrace (.replayed 2) }
  have s2 : JointStep replayNatTCB witnessBounds true w1 w2 :=
    @JointStep.commitPreparedAttempt _ replayNatTCB witnessBounds w1 c2 (.replayed 2) false rfl rfl rfl
      ⟨by decide, rfl, (replayRangeOk_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (verifyReplayOk_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w1, w0, initialWorld, witnessBounds, c2])
  let srv3 : It := ⟨1, 1, 1, true, 1, 3, true, 1, false⟩
  let w3a : World Nat := { w2 with srv := srv3, srvMode := some (.replayed 2), srvClaimReceipt := some (1, 1, 1) }
  have s3a : JointStep replayNatTCB witnessBounds true w2 w3a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w2, w1, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w2, w1, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srv3, c2])
  let c3 : Ic := { c2 with att := 2, rel := false, mergeRef := 0 }
  let w3 : World Nat := { w3a with client := c3, attemptGen := 1, attemptRev := 1 }
  have s3b : JointStep replayNatTCB witnessBounds true w3a w3 :=
    JointStep.clientPersistClaim 1 rfl (by rw [step_claim (icParams witnessBounds) c2 (by decide)]; simp [c2, c3, w1, w0, initialWorld])
  let w3c : World Nat := { w3 with credOk := true }
  have s3c : JointStep replayNatTCB witnessBounds true w3 w3c :=
    JointStep.saveCredential (.replayed 2) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [w3, w3a, w2]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [w3, w3a, srv3] at h2) (by intro h; simp [ContainmentMode.isAutoMerge] at h))
  let w4 : World Nat := { w3c with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s4 : JointStep replayNatTCB witnessBounds true w3c w4 :=
    JointStep.stageConfirm (.replayed 2) rfl ⟨rfl, rfl, rfl, .inl ⟨rfl, rfl⟩, rfl, rfl⟩
      ⟨rfl, show 2 ≤ 2 by decide⟩ (.inl rfl) (confirmObserve_spec igP emptyIg true true true false)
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
  exact ⟨wCleanup w5, .cons s1 (.cons s2 (.cons s3a (.cons s3b (.cons s3c (.cons s4 (.cons s5 (.single (step_wCleanup (w := w5) rfl)))))))),
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private def pushW0 : World Nat := initialWorld 10 1 1
private def pushC1 : Ic := { pushW0.client with att := 1, rel := false, attempts := 1, contained := false, autoMerge := false, mergeRef := 0, lastMoved := false }
private def pushW1 : World Nat :=
  { pushW0 with
    client := pushC1, attemptMode := some (.fastForward 1), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    prePushApproved := false, clientCasExecuted := false, externalPushLanded := false,
    directConfirmObserved := false, predecessorSettled := false, attemptTrace := initAttemptTrace (.fastForward 1) }
private def pushW2a : World Nat := { pushW1 with srv := amSrvC, srvMode := some (.fastForward 1), srvClaimReceipt := some (1, 1, 1) }
private def pushC2 : Ic := { pushC1 with att := 2, rel := false, mergeRef := 0 }
private def pushW2 : World Nat := { pushW2a with client := pushC2, attemptGen := 1, attemptRev := 1 }
private def pushW2c : World Nat := { pushW2 with credOk := true }
private def pushW3 : World Nat := { pushW2c with pushingSlot := ⟨1, 0, 0, 1⟩ }
private def pushSrv4 : It := { amSrvC with ph := 2, rev := 2, ob := true }
private def pushC4 : Ic := { pushC2 with att := 3 }
private def pushW4 : World Nat := { pushW3 with client := pushC4, pushingSlot := ⟨2, 0, 0, 1⟩, srv := pushSrv4, attemptRev := 2 }

private theorem push_to_w4 : JointPath natTCB witnessBounds pushW0 pushW4 := by
  have s1 : JointStep natTCB witnessBounds true pushW0 pushW1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds pushW0 pushC1 (.fastForward 1) false rfl
      ⟨nat_anc, nat_not_anc⟩ rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, pushW0, initialWorld, witnessBounds, pushC1])
  have s2a : JointStep natTCB witnessBounds true pushW1 pushW2a :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [pushW1, pushW0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [pushW1, pushW0, initialWorld, witnessBounds, ServerIntegration.Valid, amSrvC, pushC1])
  have s2b : JointStep natTCB witnessBounds true pushW2a pushW2 :=
    JointStep.clientPersistClaim 1 rfl (by dsimp [pushW2a, pushW1]; rw [step_claim (icParams witnessBounds) pushC1 (by decide)]; simp [pushC1, pushC2, pushW0, initialWorld])
  have s2c : JointStep natTCB witnessBounds true pushW2 pushW2c :=
    JointStep.saveCredential (.fastForward 1) ⟨rfl, .inl rfl, rfl, rfl, rfl⟩
      (productionRetireGuard_zero_of (by simp [pushW2, pushW2a, pushW1]) rfl rfl (fun _ => rfl)
        (by intro h2; simp [pushW2, pushW2a, amSrvC] at h2) (by intro h; simp [ContainmentMode.isAutoMerge] at h))
  have s3 : JointStep natTCB witnessBounds true pushW2c pushW3 :=
    JointStep.stagePushing ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      (by rw [step_stageCall]; simp [pushW2c, pushW2, pushW2a, pushW1, witnessBounds])
  have s4 : JointStep natTCB witnessBounds true pushW3 pushW4 :=
    JointStep.sendPushingOk (.fastForward 1) rfl rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; simp [pushW3, pushW2c, pushW2, pushW2a, amSrvC, pushSrv4, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [pushW3])
      (by rw [step_enterPushing]; simp [pushW3, pushW2c, pushW2, pushC2, pushC1, pushC4, pushW0, initialWorld])
  exact .cons s1 (.cons s2a (.cons s2b (.cons s2c (.cons s3 (.single s4)))))

private theorem finish_ff_witness {w : World Nat}
    (hp : JointPath natTCB witnessBounds pushW0 w)
    (hRev : w.reviewed = 10) (hTgt : w.targetHead = 10)
    (hCli : w.client = pushC4) (hSrv : w.srv = pushSrv4) (hGen : w.attemptGen = 1)
    (hSrvM : w.srvMode = some (.fastForward 1)) (hCred : w.credOk = true)
    (hCs0 : w.confirmSlot = ⟨0, 0, 0, 0⟩) (hPred : w.predecessorSettled = true)
    (hProv : w.directConfirmObserved = true ∨ w.clientCasExecuted = true) :
    ∃ wEnd,
      JointPath natTCB witnessBounds pushW0 wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.confirmedMode = some (.fastForward 1) ∧
      wEnd.prePushApproved = w.prePushApproved ∧ wEnd.clientCasExecuted = w.clientCasExecuted ∧
      wEnd.externalPushLanded = w.externalPushLanded ∧ wEnd.directConfirmObserved = w.directConfirmObserved ∧
      wEnd.predecessorSettled = true ∧
      wEnd.attemptTrace = w.attemptTrace ++ [.confirm] ∧
      InFlightPush.confirmedMode (InFlightPush.replay wEnd.attemptTrace) = some false := by
  let w6 : World Nat := { w with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w w6 :=
    JointStep.stageConfirm (.fastForward 1) hSrvM
      ⟨by rw [hCli]; rfl, by rw [hCli]; rfl, hCred, .inr (by rw [hCli]; rfl), by rw [hSrv]; rfl, by rw [hSrv, hGen]; rfl⟩
      (by dsimp [ValidConfirmedContainment, natTCB]; rw [hRev, hTgt]; exact Nat.le_refl _)
      (.inr hProv) (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [hCs0, witnessBounds])
  let srv7 : It := { pushSrv4 with st := 3, ph := 3, live := false, rev := 3, ob := true }
  let c7 : Ic := { pushC4 with op := 1 }
  let w7 : World Nat := { w6 with
    client := c7, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv7, attemptRev := 3,
    confirmedTarget := some w6.targetHead, confirmedMode := some (.fastForward 1),
    attemptTrace := confirmAttemptTrace (.fastForward 1) w6.attemptTrace }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendConfirmOk (.fastForward 1) hSrvM
      (by dsimp [ValidConfirmedContainment, natTCB, w6]; rw [hRev, hTgt]; exact Nat.le_refl _)
      (by rw [ServerIntegration.step_confirm]; simp [w6, hSrv, hGen, pushSrv4, amSrvC, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_confirmOk]; simp [w6, hCli, pushC4, pushC2, pushC1, pushW0, initialWorld, c7])
  let w8 := wCleanup w7
  have hFull : JointPath natTCB witnessBounds pushW0 w8 := hp.append (.cons s6 (.cons s7 (.single (step_wCleanup (w := w7) rfl))))
  have hCm := settled_non_replay_confirmed_mode natTCB witnessBounds 10 1 1 hFull rfl rfl (by intro _ h; cases h) hPred
  exact ⟨w8, hFull, rfl, rfl, rfl, rfl, rfl, rfl, rfl, hPred, rfl, hCm⟩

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
  let w5 : World Nat := { pushW4 with
    targetHead := 10, foreignCommits := 10 :: pushW4.foreignCommits, rewritesLeft := 0,
    externalPushLanded := true, predecessorSettled := true, attemptTrace := pushW4.attemptTrace ++ [.applyOld] }
  have s5 : JointStep natTCB witnessBounds false pushW4 w5 :=
    JointStep.externalAdvanceLandsPush (.fastForward 1) 10 (by decide) nat_anc
      ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ nat_anc
  let w5o : World Nat := { w5 with directConfirmObserved := true, attemptTrace := w5.attemptTrace ++ [.reobserveDirect] }
  have s5o : JointStep natTCB witnessBounds true w5 w5o :=
    JointStep.prePushDirectConfirmObserve (.fastForward 1) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      rfl ⟨rfl, rfl, rfl, rfl⟩ nat_anc (prePushCheck_spec igP emptyIg true false)
  exact finish_ff_witness (push_to_w4.append (.cons s5 (.single s5o))) rfl rfl rfl rfl rfl rfl rfl rfl rfl (.inl rfl)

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
  let w4a : World Nat := { pushW4 with prePushApproved := true }
  have s4a : JointStep natTCB witnessBounds true pushW4 w4a :=
    JointStep.prePushProceedApprove (.fastForward 1) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      rfl ⟨rfl, rfl, rfl, rfl⟩ rfl (prePushCheck_spec igP emptyIg false true)
  let w5 : World Nat := { w4a with
    targetHead := 10, foreignCommits := 10 :: w4a.foreignCommits, rewritesLeft := 0,
    externalPushLanded := true, predecessorSettled := true, attemptTrace := w4a.attemptTrace ++ [.applyOld] }
  have s5 : JointStep natTCB witnessBounds false w4a w5 :=
    JointStep.externalAdvanceLandsPush (.fastForward 1) 10 (by decide) nat_anc
      ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ nat_anc
  let w5r : World Nat := { w5 with clientCasExecuted := true, attemptTrace := w5.attemptTrace ++ [.applyNew] }
  have s5r : JointStep natTCB witnessBounds false w5 w5r :=
    JointStep.casPushRejectedContained (.fastForward 1) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      rfl ⟨rfl, rfl, rfl, rfl⟩ (by decide) nat_anc (postPushCheck_spec igP emptyIg true true false)
  exact finish_ff_witness (push_to_w4.append (.cons s4a (.cons s5 (.single s5r)))) rfl rfl rfl rfl rfl rfl rfl rfl rfl (.inr rfl)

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
  let w14 : World Nat := { w13 with predecessorSettled := true, attemptTrace := w13.attemptTrace ++ [.applyOld] }
  have hTr14 : w14.attemptTrace = [.observe, .applyNew, .confirm, .applyOld] := by simp [w14, hTr]
  exact ⟨w14, hPath13.append (.single (JointStep.settlePredecessorPush hCas hUnsettled)),
    hPh3, hOp2, hCas, rfl, hTr14, by rw [hTr14]; decide +kernel⟩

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

theorem neg_control_retire_before_release_replay_refused {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w w' : World Commit} {st : Bool}
    (hInv : JointInv tcb b w)
    (hAtt : w.client.att = 2 ∨ w.client.att = 3)
    (hPend : w.releaseSlot.status = 1)
    (hStep : JointStep tcb b st w w') :
    w'.client.att ≠ 4 := by
  have hMr : w.client.mergeRef < 3 := by
    obtain ⟨c, hc, _, _, _, _, hmr⟩ := IntegrationClient.shape hInv.icInv.1
    cases IntegrationClient.enc_inj hc; exact hmr
  cases hStep with
  | retireAttempt _ hRs2 _ _ => rw [hPend] at hRs2; cases hRs2
  | prepTargetMoved hS =>
    unpack_step step_prepTargetMoved using IntegrationClient.enc_inj at hS with hg
    rcases hAtt with h2 | h3 <;> rcases hg.2.1 with h0 | h4 | h5 <;> omega
  | commitPreparedAttempt _ _ _ _ _ _ hS => unpack_step step_prepare using IntegrationClient.enc_inj at hS; simp
  | clientPersistClaim _ _ hS | claimFail _ _ hS =>
    unpack_step step_claim (icParams b) w.client hMr using IntegrationClient.enc_inj at hS; simp
  | claimRefreshOk _ _ hS =>
    unpack_step step_claimRefresh (icParams b) w.client hMr using IntegrationClient.enc_inj at hS
    rcases hAtt with h | h <;> simp [h]
  | claimRefreshFail _ _ hS =>
    unpack_step step_claimRefresh (icParams b) w.client hMr using IntegrationClient.enc_inj at hS; simp
  | sendPushingOk _ _ _ _ _ _ _ hS => unpack_step step_enterPushing using IntegrationClient.enc_inj at hS; simp
  | sendConfirmOk _ _ _ _ _ hS =>
    unpack_step step_confirmOk using IntegrationClient.enc_inj at hS; rcases hAtt with h | h <;> simp [h]
  | recoverIntegrated _ hS =>
    unpack_step step_recoverIntegrated using IntegrationClient.enc_inj at hS; rcases hAtt with h | h <;> simp [h]
  | stageRelease _ _ _ _ _ _ hS _ =>
    unpack_step step_startRelease using IntegrationClient.enc_inj at hS; rcases hAtt with h | h <;> simp [h]
  | sendReleaseKnownFail _ _ hS =>
    unpack_step step_releaseFailed using IntegrationClient.enc_inj at hS; rcases hAtt with h | h <;> simp [h]
  | cleanupDone hS =>
    unpack_step step_cleanupDone using IntegrationClient.enc_inj at hS; rcases hAtt with h | h <;> simp [h]
  | restartInvocation _ hS =>
    rw [step_newInvocation] at hS
    have hEq := IntegrationClient.enc_inj (Option.some.inj hS).symm; subst hEq
    rcases hAtt with h | h <;> simp [h]
  | _ => rcases hAtt with h | h <;> simp [h]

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
  ``confirmed_world_refines_target_push_recovery,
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

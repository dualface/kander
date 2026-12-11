import KanderFormal.Proofs.TargetRewriteProgress

/-!
Concrete non-empty reachable witnesses (including the split-persistence
`PMQA-001` server-claim-before-client-persist cut and `PMQA-002` orphan
pre-journal auto-merge ref cut) and four direct negative controls, plus the
audited theorem list registered in `formal/Audit.lean`.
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
      2 ∈ wEnd.foreignCommits ∧ 3 ∈ wEnd.foreignCommits ∧ 12 ∈ wEnd.foreignCommits ∧
      (∀ c ∈ wEnd.foreignCommits, c ≤ wEnd.targetHead) := by
  let w0 := initialWorld 10 1 3
  let w1 : World Nat := { w0 with targetHead := 2, foreignCommits := [2, 1], rewritesLeft := 2 }
  have s1 : JointStep natTCB witnessBounds false w0 w1 :=
    JointStep.externalAdvance 2 (by decide) (show 1 ≤ 2 by decide)
  let c2 : Ic := { w1.client with mergeRef := 0, lastMoved := true, passes := 1 }
  let w2 : World Nat := { w1 with client := c2, stagedPrepRef := none, carriedRef := none }
  have s2 : JointStep natTCB witnessBounds false w1 w2 :=
    JointStep.prepTargetMoved (by rw [step_prepTargetMoved]; simp [w1, w0, initialWorld, witnessBounds, c2])
  let w3 : World Nat := { w2 with targetHead := 3, foreignCommits := [3, 2, 1], rewritesLeft := 1 }
  have s3 : JointStep natTCB witnessBounds false w2 w3 :=
    JointStep.externalAdvance 3 (by decide) (show 2 ≤ 3 by decide)
  let w3s : World Nat := { w3 with stagedPrepRef := some (3, 11) }
  have s3s : JointStep natTCB witnessBounds true w3 w3s :=
    JointStep.stageAutoMergeRef 3 11 false ⟨rfl, .inl rfl⟩ rfl rfl
      ⟨by decide, rfl, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
  let c4 : Ic := { w3.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w4 : World Nat := { w3s with
    client := c4, attemptMode := some (.autoMerge 3 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (3, 11), carriedRef := none,
    attemptTrace := initAttemptTrace (.autoMerge 3 11) }
  have s4 : JointStep natTCB witnessBounds true w3s w4 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w3s c4 (.autoMerge 3 11) false rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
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
  let w6 : World Nat := { w5 with pushingSlot := ⟨1, 0, 0, 1⟩ }
  have s6 : JointStep natTCB witnessBounds true w5 w6 :=
    JointStep.stagePushing ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ (by rw [step_stageCall]; simp [w5, w5a, w4, witnessBounds])
  let srv7 : It := { srv5 with ph := 2, rev := 2, ob := true }
  let c7 : Ic := { c5 with att := 3 }
  let w7 : World Nat := { w6 with client := c7, pushingSlot := ⟨2, 0, 0, 1⟩, srv := srv7, attemptRev := 2 }
  have s7 : JointStep natTCB witnessBounds true w6 w7 :=
    JointStep.sendPushingOk (.autoMerge 3 11) rfl rfl rfl
      (by rw [ServerIntegration.step_pushing]; simp [w6, w5, w5a, srv5, srv7, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w6])
      (by rw [step_enterPushing]; simp [w6, w5, c5, c4, c7, c2, w3, w2, w1, w0, initialWorld])
  let w8 : World Nat := { w7 with targetHead := 11, attemptTrace := [.observe, .applyNew] }
  have s8 : JointStep natTCB witnessBounds true w7 w8 :=
    JointStep.casPushSuccess (.autoMerge 3 11) ⟨rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩ rfl rfl
      (prePushCheck_spec igP emptyIg false true)
  let w9 : World Nat := { w8 with targetHead := 12, foreignCommits := [12, 3, 2, 1], rewritesLeft := 0 }
  have s9 : JointStep natTCB witnessBounds false w8 w9 :=
    JointStep.externalAdvance 12 (by decide) (show 11 ≤ 12 by decide)
  let w10 : World Nat := { w9 with confirmSlot := ⟨0, 0, 1, 0⟩ }
  have s10 : JointStep natTCB witnessBounds false w9 w10 :=
    JointStep.observeConfirmMove (.autoMerge 3 11) rfl
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
      (confirmObserve_spec igP emptyIg true true false false)
      (by rw [step_observeConfirmMove]; simp [w9, w8, w7, w6, w5, w5a, w4, witnessBounds])
  let w11 : World Nat := { w10 with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s11 : JointStep natTCB witnessBounds true w10 w11 :=
    JointStep.stageConfirm (.autoMerge 3 11) rfl ⟨rfl, rfl, .inr rfl, rfl, rfl⟩
      ⟨show 3 ≤ 11 by decide, show 10 ≤ 11 by decide, show 11 ≤ 12 by decide⟩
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
      (by rw [ServerIntegration.step_confirm]; simp [w11, w10, w9, w8, w7, w6, w5, srv7, srv5, srv12, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w11])
      (by rw [step_confirmOk]; simp [w11, w10, w9, w8, w7, c7, c5, c4, c12, c2, w3, w2, w1, w0, initialWorld])
  let c13 : Ic := { c12 with op := 2, rel := false, mergeRef := 0 }
  let w13 : World Nat := { w12 with client := c13, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
  have s13 : JointStep natTCB witnessBounds true w12 w13 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w12, c12, c13])
  have hPath : JointPath natTCB witnessBounds w0 w13 :=
    .cons s1 (.cons s2 (.cons s3 (.cons s3s (.cons s4 (.cons s5a (.cons s5b
      (.cons s6 (.cons s7 (.cons s8 (.cons s9 (.cons s10 (.cons s11 (.cons s12 (.single s13))))))))))))))
  have ⟨_, hAll⟩ := never_overwrites_foreign_commits natTCB witnessBounds 10 1 3 hPath
  exact ⟨w13, hPath, rfl, rfl, rfl, rfl, rfl, by simp [w13, w12, w11, w10, w9],
    by simp [w13, w12, w11, w10, w9], by simp [w13, w12, w11, w10, w9], hAll⟩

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
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0s with
    client := c1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s1 : JointStep natTCB witnessBounds true w0s w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0s c1 (.autoMerge 1 11) false rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, w0, initialWorld, witnessBounds, c1])
  let c2 : Ic := { c1 with att := 5, rel := false, mergeRef := 2 }
  let w2 : World Nat := { w1 with
    client := c2, carriedRef := some (1, 11), pinnedRef := none,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    attemptTrace := [] }
  have s2 : JointStep natTCB witnessBounds false w1 w2 :=
    JointStep.claimFail
      ⟨by simp [w1, w0s, w0, initialWorld, ServerIntegration.Valid], by simp [w1, w0s, w0, initialWorld]⟩
      (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [step_claim (icParams witnessBounds) c1 (by decide)]; simp [c1, c2, w0, initialWorld])
  let c3 : Ic := { c2 with passes := 0, refreshed := false, lastMoved := false }
  let w3 : World Nat := { w2 with client := c3 }
  have s3 : JointStep natTCB witnessBounds true w2 w3 :=
    JointStep.restartInvocation (by rw [step_newInvocation])
  let w3s : World Nat := { w3 with stagedPrepRef := some (1, 11) }
  have s3s : JointStep natTCB witnessBounds true w3 w3s :=
    JointStep.stageAutoMergeRef 1 11 true ⟨rfl, .inr (.inr rfl)⟩ rfl rfl
      ⟨by decide, rfl,
        (adoptInputs_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (adoptRefMatch_iff igP emptyIg true true).mpr ⟨rfl, rfl⟩⟩
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
  let c4 : Ic := { c3 with
    att := 1, rel := false, attempts := 2, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let wMid : World Nat := { w3s with
    client := c4, attemptMode := some (.autoMerge 1 11), attemptKey := 2,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s4 : JointStep natTCB witnessBounds true w3s wMid :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w3s c4 (.autoMerge 1 11) true rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w3s, w3, c3, c2, c1, c4, w0, initialWorld, witnessBounds])
  have hToMid : JointPath natTCB witnessBounds w0 wMid :=
    .cons s0 (.cons s1 (.cons s2 (.cons s3 (.cons s3s (.single s4)))))
  obtain ⟨wEnd, hFromMid, hPh3, hOp2, hStg, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 hToMid
      (fun t => ⟨max t 10 + 1, rfl⟩) trivial trivial trivial
      (fun _ => by decide) (fun _ => by decide) (fun _ => by decide) (fun _ => ⟨by decide, by decide, by decide⟩)
  exact ⟨wMid, wEnd, hToMid, rfl, rfl, rfl, hFromMid, hPh3, hOp2, hStg, hPin, hCar⟩

/-! ## Witness 3 (`PMQA-001`): Server Claim Committed Before Local `Claimed` Persisted -/

/-- Exact `PMQA-001` crash cut: server commits claim at `gen = 1` for
`attemptKey = 1`, client crashes before persisting `Claimed = true` (`att = 1`),
restarts (`newInvocation`), replays the SAME `attemptKey = 1` via
`clientPersistClaim`, and completes directly on generation `1` with `attempts = 1`
via a `StableRecoveryPath`. -/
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
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
  let c1 : Ic := { w0.client with
    att := 1, rel := false, attempts := 1, contained := false,
    autoMerge := true, mergeRef := 1, lastMoved := false }
  let w1 : World Nat := { w0s with
    client := c1, attemptMode := some (.autoMerge 1 11), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (1, 11), carriedRef := none,
    attemptTrace := initAttemptTrace (.autoMerge 1 11) }
  have s1 : JointStep natTCB witnessBounds true w0s w1 :=
    @JointStep.commitPreparedAttempt _ natTCB witnessBounds w0s c1 (.autoMerge 1 11) false rfl
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
      rfl ⟨by decide, rfl⟩
      (by rw [step_prepare]; simp [ContainmentMode.isContained, ContainmentMode.isAutoMerge, w0s, w0, initialWorld, witnessBounds, c1])
  let srvC : It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  let wCut : World Nat := { w1 with
    srv := srvC, srvMode := some (.autoMerge 1 11), srvClaimReceipt := some (1, 1, 1) }
  have s2a : JointStep natTCB witnessBounds true w1 wCut :=
    JointStep.serverCommitClaim ⟨rfl, rfl⟩ (by intro k g r h; simp [w1, w0s, w0, initialWorld] at h)
      (by rw [ServerIntegration.step_claim]; simp [w1, w0s, w0, initialWorld, witnessBounds, ServerIntegration.Valid, srvC, c1])
  -- Crash & restart at wCut: server_claim_cut_continues_same_generation proves direct gen-1 continuation!
  have hToCut : JointPath natTCB witnessBounds w0 wCut := .cons s0 (.cons s1 (.single s2a))
  have hNoRetCut : ¬ActiveNeedsRetire natTCB wCut (.autoMerge 1 11) := by
    intro hRet
    rcases hRet with ⟨_, hne⟩ | ⟨h2, _, _⟩ | ⟨_, hPin, _⟩
    · exact hne rfl
    · simp [wCut, srvC] at h2
    · simp [wCut, w1] at hPin
  obtain ⟨wEnd, hp, hPh3, hOp2, hGen1, hAtt1, hStg, hPin, hCar⟩ :=
    server_claim_cut_continues_same_generation natTCB witnessBounds 10 1 0 hToCut
      rfl rfl rfl rfl hNoRetCut (by decide)
  exact ⟨wCut, wEnd, hToCut, rfl, rfl, rfl, rfl, hp, hPh3, hGen1, hOp2, hAtt1, hStg, hPin, hCar⟩

/-! ## Witness 4 (`PMQA-002`): Orphan Staged Auto-Merge Ref Cleaned on Restart -/

/-- Exact `PMQA-002` crash cut: `stageAutoMergeRef` persists `pending_auto_merges`
ownership (`stagedPrepRef = some (1, 11)`) and creates the private ref, process
crashes BEFORE `commitPreparedAttempt` persists the attempt to `state.Attempts`;
on restart, `StableRecoveryPath` cleans the orphan via `abortStagedPrepRef` and
converges to `srv.ph = 3 ∧ client.op = 2` with zero residual refs. -/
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
      ⟨show 1 ≤ 11 by decide, show 10 ≤ 11 by decide⟩
  obtain ⟨wEnd, hp, hPh3, hOp2, hStg, hPin, hCar, _, _, _, _⟩ :=
    target_rewrite_progress_from_any_cut natTCB witnessBounds 10 1 0 (.single s0)
      (fun t => ⟨max t 10 + 1, rfl⟩) trivial trivial trivial
      (fun _ => by decide) (fun _ => by decide) (fun _ => by decide) (fun _ => ⟨by decide, by decide, by decide⟩)
  exact ⟨wCut, wEnd, .single s0, rfl, rfl, hp, hPh3, hOp2, hStg, hPin, hCar⟩

/-! ## Witness 5 (`PMQA-003`): Normalized Patch Replay Confirms with Zero Push -/

private def replayNatTCB : ExternalTCB Nat where
  Anc a b := a ≤ b
  anc_refl _ := Nat.le_refl _
  anc_trans h1 h2 := Nat.le_trans h1 h2
  mergeCommit t r := some (max t r + 1)
  merge_anc_target t r m h := by cases h; omega
  merge_anc_source t r m h := by cases h; omega
  replayVerified _ t := t = 2
  gitIdentityAndVersion238 := True
  serviceAndStorageAvailable := True
  actorLeaseStanding := True

/-- Concrete witness for normalized patch replay (`PMQA-003`): confirms directly
from `reserved` (`srv.ct = true`) with ZERO Git push and `attemptTrace = []`
(explicitly separated from `InFlightPush.Event.applyOld` / `.applyNew`). -/
theorem witness_normalized_replay_no_push :
    ∃ wEnd,
      JointPath replayNatTCB witnessBounds (initialWorld 10 1 1) wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.srv.ct = true ∧ wEnd.client.op = 2 ∧
      wEnd.confirmedMode = some (.replayed 2) ∧
      wEnd.targetHead = 2 ∧
      wEnd.attemptTrace = [] := by
  let w0 := initialWorld 10 1 1
  let w1 : World Nat := { w0 with targetHead := 2, foreignCommits := [2, 1], rewritesLeft := 0 }
  have s1 : JointStep replayNatTCB witnessBounds false w0 w1 :=
    JointStep.externalAdvance 2 (by decide) (show 1 ≤ 2 by decide)
  let c2 : Ic := { w1.client with
    att := 1, rel := false, attempts := 1, contained := true,
    autoMerge := false, mergeRef := 0, lastMoved := false }
  let w2 : World Nat := { w1 with
    client := c2, attemptMode := some (.replayed 2), attemptKey := 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := none, carriedRef := none,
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
  let w4 : World Nat := { w3 with confirmSlot := ⟨1, 1, 0, 1⟩ }
  have s4 : JointStep replayNatTCB witnessBounds true w3 w4 :=
    JointStep.stageConfirm (.replayed 2) rfl ⟨rfl, rfl, .inl ⟨rfl, rfl⟩, rfl, rfl⟩
      ⟨rfl, show 2 ≤ 2 by decide⟩
      (confirmObserve_spec igP emptyIg true true true false)
      (by rw [step_stageCall]; simp [w3, w3a, w2, witnessBounds])
  let srv5 : It := { srv3 with st := 3, ph := 3, live := false, rev := 2, ob := true }
  let c5 : Ic := { c3 with op := 1 }
  let w5 : World Nat := { w4 with
    client := c5, confirmSlot := ⟨2, 1, 0, 1⟩, srv := srv5, attemptRev := 2,
    confirmedTarget := some 2, confirmedMode := some (.replayed 2),
    attemptTrace := confirmAttemptTrace (.replayed 2) w4.attemptTrace }
  have s5 : JointStep replayNatTCB witnessBounds true w4 w5 :=
    JointStep.sendConfirmOk (.replayed 2) rfl ⟨rfl, show 2 ≤ 2 by decide⟩
      (by rw [ServerIntegration.step_confirm]; simp [w4, w3, w3a, srv3, srv5, witnessBounds, ServerIntegration.Owner, ServerIntegration.Actor])
      (by rw [step_sendSucceeded]; simp [w4])
      (by rw [step_confirmOk]; simp [w4, w3, c3, c2, c5, w1, w0, initialWorld])
  let c6 : Ic := { c5 with op := 2, rel := false, mergeRef := 0 }
  let w6 : World Nat := { w5 with client := c6, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
  have s6 : JointStep replayNatTCB witnessBounds true w5 w6 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w5, c5, c6])
  exact ⟨w6, .cons s1 (.cons s2 (.cons s3a (.cons s3b (.cons s4 (.cons s5 (.single s6)))))),
    rfl, rfl, rfl, rfl, rfl, rfl⟩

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
  ``confirmed_world_refines_group_push_recovery,
  ``confirmed_world_matches_inflight_push,
  ``witness_multi_rewrite_automerge_confirm_reobserve,
  ``witness_crash_restart_adopt_automerge,
  ``witness_server_claim_committed_before_client_persist,
  ``witness_orphan_staged_automerge_ref_cleaned_on_restart,
  ``witness_normalized_replay_no_push,
  ``neg_control_prepare_contained_automerge_refused,
  ``neg_control_target_rollback_before_confirm_refused,
  ``neg_control_confirm_obs_budget_exhausted,
  ``neg_control_claim_released_without_release_call_refused
]

end KanderFormal.Proofs.TargetRewriteProgress

import KanderFormal.Proofs.TargetRewriteInv

/-!
Core safety theorems and production-guarded universal stable-window progress:
- `never_overwrites_foreign_commits`
- `never_fabricates_containment`
- `conflict_aborts_cleanly`
- `auto_merge_ref_cleanup_and_adoption`
- `target_rewrite_progress_from_any_cut` (for BOTH new-process crash restart
  `sameProcess = false` and same-process retry `sameProcess = true`, driven
  strictly by `ProductionRetireGuard`)
- `server_claim_cut_continues_same_generation` (`PMQA-001`: `att = 1` with
  committed server claim continues gen 1 after `saveCredential`)
- `claimed_cut_without_credential_rotates_identity_and_adopts` (`PMQA-001`:
  `Claimed = true` before `SaveCredential` / new-PID restart triggers
  `identity_changed (3)`, releases, carries, and adopts exact merge commit)
- `scope_invalid_cut_rotates_and_adopts` (`PMQA-001`: `scopeOk = false`
  triggers `scope_invalid (4)`, releases, carries, and adopts exact merge commit)
-/
namespace KanderFormal.Proofs.TargetRewriteProgress

open KanderFormal
open KanderFormal.Proofs.IntegrationClient
open KanderFormal.Proofs.IntegrationAction
open KanderFormal.Proofs.IntegrationClientGuards
open KanderFormal.Proofs.Containment
open KanderFormal.Proofs.ServerIntegration

/-! ## Core Theorem 1: Never Overwrites Foreign Commits -/

theorem never_overwrites_foreign_commits {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    tcb.Anc t0 w.targetHead ∧ ∀ c ∈ w.foreignCommits, tcb.Anc c w.targetHead := by
  obtain ⟨hInv, hMono⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  exact ⟨hMono, hInv.foreignPreserved⟩

/-! ## Core Theorem 2: Never Fabricates Containment -/

theorem never_fabricates_containment {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    ((w.srv.ph = 3 ∨ w.client.op = 1 ∨ w.client.op = 2) →
      ∃ t m, w.confirmedTarget = some t ∧ w.confirmedMode = some m ∧
        ValidConfirmedContainment tcb reviewed t m ∧ tcb.Anc t w.targetHead) ∧
    (∀ (em ts lt : Bool),
      step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"confirmObserve", [boolV false, boolV em, boolV ts, boolV lt]⟩ =
        some (IntegrationClientGuards.enc { emptyIg with observeResult := 2 })) ∧
    (∀ (x : Ia) (em ts : Bool),
      step IA (iaParams b) (IntegrationAction.enc x)
        ⟨"stageCall", [enumV 1, boolV em, boolV false, boolV ts]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  refine ⟨?_, fun em ts lt => confirmObserve_lazy_not_contained igP emptyIg em ts lt,
    fun x em ts => stageCall_confirm_refused (iaParams b) x em false ts (.inr (.inl rfl))⟩
  intro hDone
  have hPh3 : w.srv.ph = 3 := by
    rcases hDone with h3 | h1 | h2
    · exact h3
    · exact hInv.finishedNeedsReceipt (.inl h1)
    · exact hInv.finishedNeedsReceipt (.inr h2)
  obtain ⟨t, m, ht, hm, hv, ha, _, _⟩ := hInv.integratedVerified hPh3
  rw [hRevEq] at hv
  exact ⟨t, m, ht, hm, hv, ha⟩

/-! ## Core Theorem 3: Content Conflict Aborts Cleanly -/

theorem conflict_aborts_cleanly {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit}
    (hOpen : w.client.op = 0 ∧ (w.client.att = 0 ∨ w.client.att = 4 ∨ w.client.att = 5))
    (hNoDirect : ¬tcb.Anc w.reviewed w.targetHead)
    (hNoForward : ¬tcb.Anc w.targetHead w.reviewed)
    (hNoReplay : ¬tcb.replayVerified w.reviewed w.targetHead)
    (hConflict : tcb.mergeCommit w.targetHead w.reviewed = none)
    (hNoCarriedMatch : ∀ m, w.carriedRef ≠ some (w.targetHead, m)) :
    step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }) ∧
    JointStep tcb b false w w ∧
    (∀ (mode : ContainmentMode Commit) (adopt : Bool),
      mode.expectedTarget = w.targetHead →
      ValidPreparedMode tcb w.reviewed mode →
      (match mode with
        | .contained _ => containmentRoute 2 0 0 = some (enumV 3) ∧ adopt = false
        | .fastForward _ => containmentRoute 1 2 0 = some (enumV 5) ∧ adopt = false
        | .replayed _ => containmentRoute 1 1 2 = some (enumV 7) ∧ adopt = false ∧ True
        | .autoMerge t m =>
            containmentRoute 1 1 1 = some (enumV 8) ∧
            if adopt then w.carriedRef = some (t, m) else tcb.mergeCommit t w.reviewed = some m) →
      False) := by
  have hCl : step IG igP (IntegrationClientGuards.enc emptyIg)
      ⟨"mergeTreeClassify", [boolV false, enumV 1, boolV true, boolV true]⟩ =
      some (IntegrationClientGuards.enc { emptyIg with mergeResult := 1 }) :=
    mergeTreeClassify_spec igP emptyIg false 1 (by decide) true true
  refine ⟨hCl, JointStep.prepConflictAbort hOpen (by decide) hCl hConflict, ?_⟩
  intro mode adopt hAt hVal hRt
  cases mode with
  | contained t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoDirect hVal
  | fastForward t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoForward hVal.1
  | replayed t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoReplay hVal
  | autoMerge t m =>
    dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt
    cases adopt
    · simp only [Bool.false_eq_true, ↓reduceIte] at hRt; rw [hConflict] at hRt; cases hRt.2
    · simp only [↓reduceIte] at hRt; exact hNoCarriedMatch m hRt.2

/-! ## Core Theorem 4: Auto-Merge Private Ref Ownership, Carry, Adoption, and Cleanup -/

theorem auto_merge_ref_cleanup_and_adoption {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w) :
    (∀ r, r < 6 →
      ((step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV r]⟩).isSome = true ↔
        (r = 2 ∨ r = 3 ∨ r = 4))) ∧
    (w.client.op = 2 →
      w.stagedPrepRef = none ∧ w.pinnedRef = none ∧ w.carriedRef = none ∧ w.client.mergeRef = 0) ∧
    (w.client.op = 1 →
      ∃ wClean, JointStep tcb b true w wClean ∧
        wClean.client.op = 2 ∧ wClean.stagedPrepRef = none ∧ wClean.pinnedRef = none ∧
        wClean.carriedRef = none ∧ wClean.client.mergeRef = 0) ∧
    (∀ t m, w.stagedPrepRef = some (t, m) →
      ∃ wClr, JointStep tcb b true w wClr ∧ wClr.stagedPrepRef = none) ∧
    (∀ pm x ct am, x.mergeRef ≠ 2 →
      step IC pm (IntegrationClient.enc x) ⟨"prepare", [boolV ct, boolV am, boolV true]⟩ = none) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  refine ⟨fun r hr => keepMergeOnRetire_iff igP emptyIg r hr, hInv.cleanedNoRefs, ?_, ?_, ?_⟩
  · intro hop1
    let cClean : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let wClean : World Commit := { w with
      client := cClean, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
      knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
    refine ⟨wClean, ?_, rfl, rfl, rfl, rfl, rfl⟩
    apply JointStep.cleanupDone
    rw [step_cleanupDone]; simp [hop1, cClean]
  · intro t m hSt
    exact ⟨{ w with stagedPrepRef := none }, JointStep.abortStagedPrepRef t m hSt, rfl⟩
  · intro pm x ct am hne
    exact prepare_adopt_requires_carried_automerge pm x ct am (.inl hne)

/-! ## Core Theorem 5: Production-Guarded Universal Stable-Window Progress -/

/-- Clear any pre-journal orphan `stagedPrepRef` via `abortStagedPrepRef`. -/
private theorem clear_staged_ref {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (w : World Commit) :
    ∃ w', StableRecoveryPath tcb b w w' ∧ w'.stagedPrepRef = none ∧
      w' = { w with stagedPrepRef := none } := by
  cases hs : w.stagedPrepRef with
  | none => exact ⟨w, .nil w, hs, by cases w; simp_all⟩
  | some p =>
    exact ⟨{ w with stagedPrepRef := none }, .single (JointStep.abortStagedPrepRef p.1 p.2 hs), rfl, rfl⟩

/-- Complete confirmation directly on the current generation (`stageConfirm` if
not already pending → `sendConfirmOk` → `cleanupDone`), preserving `srv.gen`,
`client.attempts`, and `confirmedMode = some mode` without ever releasing. -/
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
    (hProv : mode.isContained = true ∨ w.clientCasExecuted = true ∨ w.externalFastForwardContained = true)
    (hRevRoom : w.srv.rev + 1 ≤ b.maxRev)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.confirmedMode = some mode := by
  obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  simp only [siParams_gen] at hGenLe
  have hSiProps := hInv.siInv.2 w.srv rfl
  have hRevPos : w.srv.rev ≠ 0 := by
    intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
  obtain ⟨_, hEncCs, hCsStLt, _, _, _⟩ := IntegrationAction.shape hInv.csInv.1
  have := IntegrationAction.enc_inj hEncCs; subst this
  have hAtt23 : w.client.att = 2 ∨ w.client.att = 3 := by
    rcases hReady with ⟨h2, _, _⟩ | ⟨h3, _⟩
    · exact .inl h2
    · exact .inr h3
  have hCsNot2 : w.confirmSlot.status ≠ 2 := (hInv.slotCoherent ⟨hOp0, hAtt23, hSt1⟩).2.1
  have hCsPrep : ∃ wc, StableRecoveryPath tcb b w wc ∧
      wc.reviewed = w.reviewed ∧ wc.targetHead = w.targetHead ∧
      wc.client = w.client ∧ wc.srv = w.srv ∧ wc.srvMode = some mode ∧
      wc.attemptGen = w.attemptGen ∧ wc.confirmSlot.status = 1 := by
    match hSt : w.confirmSlot.status, hCsStLt with
    | 1, _ => exact ⟨w, .nil w, rfl, rfl, rfl, rfl, hMode, rfl, hSt⟩
    | 2, _ => exfalso; exact hCsNot2 hSt
    | 0, _ | 3, _ =>
      have hCidLt : w.confirmSlot.callId < b.maxCalls := by omega
      let cs1 : Ia := ⟨1, 1, 0, w.confirmSlot.callId + 1⟩
      let wc : World Commit := { w with confirmSlot := cs1 }
      have hPhase : w.client.op = 0 ∧ w.client.rel = false ∧ w.credOk = true ∧
          ((w.client.att = 2 ∧ w.client.contained = true) ∨ w.client.att = 3) ∧
          w.srv.st = 1 ∧ w.srv.gen = w.attemptGen := by
        refine ⟨hOp0, hRelF, hCredOk, ?_, hSt1, hGenEq⟩
        rcases hReady with ⟨h2, _, hc⟩ | ⟨h3, _⟩
        · exact .inl ⟨h2, hc⟩
        · exact .inr h3
      have hProvFull : mode.isContained = true ∨ w.clientCasExecuted = true ∨
          (w.externalFastForwardContained = true ∧
            step IG igP (IntegrationClientGuards.enc emptyIg)
              ⟨"prePushCheck", [boolV true, boolV false]⟩ =
              some (IntegrationClientGuards.enc { emptyIg with pushAction := 0 })) := by
        rcases hProv with h1 | h2 | h3
        · exact .inl h1
        · exact .inr (.inl h2)
        · exact .inr (.inr ⟨h3, prePushCheck_spec igP emptyIg true false⟩)
      have hStg : JointStep tcb b true w wc :=
        JointStep.stageConfirm mode hMode hPhase hHolds hProvFull
          (confirmObserve_spec igP emptyIg true true true false)
          (by rw [step_stageCall]; simp [cs1, hSt, hCidLt])
      exact ⟨wc, .single hStg, rfl, rfl, rfl, rfl, hMode, rfl, rfl⟩
  obtain ⟨wc, hpCs, hWcRev, hWcTgt, hWcCli, hWcSrv, hWcMode, hWcGen, hWcCs1⟩ := hCsPrep
  let srvEnd : It := { w.srv with st := 3, ph := 3, live := false, rev := w.srv.rev + 1, ob := true }
  let cs2 : Ia := { wc.confirmSlot with status := 2 }
  let cEnd1 : Ic := { w.client with op := 1 }
  let wEnd1 : World Commit := { wc with
    client := cEnd1, confirmSlot := cs2, srv := srvEnd, attemptRev := srvEnd.rev,
    confirmedTarget := some wc.targetHead, confirmedMode := some mode,
    attemptTrace := confirmAttemptTrace mode wc.attemptTrace }
  have hConfSrv : step SI (siParams b) (ServerIntegration.enc wc.srv)
      ⟨"confirm", [boolV true, natV wc.attemptGen, natV wc.attemptGen, boolV true,
        boolV true, natV 1, boolV true, boolV true, natV wc.srv.rev, boolV true,
        boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc srvEnd) := by
    rw [hWcSrv, hWcGen, ServerIntegration.step_confirm]
    have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
    have hGenLe' : w.attemptGen ≤ b.maxGen := by omega
    have hRevLe' : w.srv.rev ≤ b.maxRev := by omega
    have hSrvPh : (w.srv.ph = 1 ∧ w.srv.ct = true) ∨ w.srv.ph = 2 := by
      rcases hReady with ⟨_, h1, hc⟩ | ⟨_, h2⟩
      · exact .inl ⟨h1, by rw [hCtEq, hc]⟩
      · exact .inr h2
    simp [ServerIntegration.Owner, ServerIntegration.Actor, hSt1, hGenEq, hAu1,
      hGenLe', hAuth1, hRevLe', hRevRoom, hRevPos, hSrvPh, srvEnd]
  have hConfAct : step IA (iaParams b) (IntegrationAction.enc wc.confirmSlot) ⟨"sendSucceeded", []⟩ =
      some (IntegrationAction.enc cs2) := by
    rw [step_sendSucceeded]; simp [hWcCs1, cs2]
  have hConfCli : step IC (icParams b) (IntegrationClient.enc wc.client) ⟨"confirmOk", []⟩ =
      some (IntegrationClient.enc cEnd1) := by
    rw [hWcCli, step_confirmOk]
    have hCliReady : (w.client.att = 2 ∧ w.client.contained = true) ∨ w.client.att = 3 := by
      rcases hReady with ⟨h2, _, hc⟩ | ⟨h3, _⟩
      · exact .inl ⟨h2, hc⟩
      · exact .inr h3
    simp [hOp0, hRelF, hCliReady, cEnd1]
  have hHoldsWc : ValidConfirmedContainment tcb wc.reviewed wc.targetHead mode := by
    rw [hWcRev, hWcTgt]; exact hHolds
  have hSendConf : JointStep tcb b true wc wEnd1 :=
    JointStep.sendConfirmOk mode hWcMode hHoldsWc hConfSrv hConfAct hConfCli
  let cEnd2 : Ic := { cEnd1 with op := 2, rel := false, mergeRef := 0 }
  let wEnd2 : World Commit := { wEnd1 with
    client := cEnd2, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
  have hClean : JointStep tcb b true wEnd1 wEnd2 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [wEnd1, cEnd1, cEnd2])
  exact ⟨wEnd2, hpCs.append (.cons hSendConf (.single hClean)), rfl, rfl, rfl, rfl, rfl⟩

/-- Production-faithful continuation on the SAME generation when `srv.st = 1`
and `ProductionRetireGuard tcb w mode 0` (`PMQA-001`): runs `saveCredential`,
then continues directly with pushing (if `ph = 1 ∧ !ct`), CAS push (if not yet
landed), and confirmation — ZERO release and ZERO new generation! -/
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
    (hGuard0 : ProductionRetireGuard tcb w mode 0)
    (hRevRoom : w.srv.rev + 2 ≤ b.maxRev)
    (hPushCallRoom : w.pushingSlot.callId + 1 ≤ b.maxCalls)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.confirmedMode = some mode := by
  obtain ⟨_, hScope, hRelF, hPh1Eq, hPh2Cont, _⟩ := productionRetireGuard_zero_implies hGuard0
  have hAtt23 : w.client.att = 2 ∨ w.client.att = 3 := by
    rcases hPhPair with ⟨h2, _⟩ | ⟨h3, _, _⟩
    · exact .inl h2
    · exact .inr h3
  let wCred : World Commit := { w with credOk := true }
  have hSaveStep : JointStep tcb b true w wCred :=
    JointStep.saveCredential mode ⟨hOp0, hAtt23, hSt1, hGenEq, hSrvMode⟩ hGuard0
  have hInvC := jointStep_preserves_inv hInv hSaveStep
  have ⟨hModeVal, _⟩ := hInvC.srvModeSound mode hSrvMode
  rcases hPhPair with ⟨hAtt2, hPh1⟩ | ⟨hAtt3, hPh2, hNotCt⟩
  · have hAtExp : w.targetHead = mode.expectedTarget := hPh1Eq hPh1
    have ⟨hCasF0, hExtF0⟩ := (hInvC.pushContainmentProvenance ⟨hOp0, .inl hAtt2, hSt1⟩).1 hPh1
    cases hCtB : w.client.contained
    · have hModeNotCt : mode.isContained = false := by rw [hModeCt, hCtB]
      obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInvC.siInv.1
      have := ServerIntegration.enc_inj hEncSi; subst this
      simp only [siParams_gen] at hGenLe
      have hSiProps := hInvC.siInv.2 w.srv rfl
      have hRevPos : w.srv.rev ≠ 0 := by
        intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
      obtain ⟨_, hEncPs, hPsStLt, _, _, _⟩ := IntegrationAction.shape hInvC.psInv.1
      have := IntegrationAction.enc_inj hEncPs; subst this
      have hPsNot2 : w.pushingSlot.status ≠ 2 :=
        (hInvC.slotCoherent ⟨hOp0, .inl hAtt2, hSt1⟩).1 hPh1
      have hPsPrep : ∃ wp, StableRecoveryPath tcb b wCred wp ∧ JointInv tcb b wp ∧
          wp.reviewed = w.reviewed ∧ wp.targetHead = w.targetHead ∧
          wp.client = w.client ∧ wp.srv = w.srv ∧
          wp.attemptMode = some mode ∧ wp.srvMode = some mode ∧
          wp.attemptGen = w.attemptGen ∧ wp.confirmSlot = w.confirmSlot ∧
          wp.credOk = true ∧ wp.scopeOk = true ∧
          wp.clientCasExecuted = false ∧ wp.externalFastForwardContained = false ∧
          wp.pushingSlot.status = 1 := by
        match hSt : w.pushingSlot.status, hPsStLt with
        | 1, _ =>
          exact ⟨wCred, .nil wCred, hInvC, rfl, rfl, rfl, rfl, hAttMode, hSrvMode, rfl, rfl,
            rfl, hScope, hCasF0, hExtF0, hSt⟩
        | 2, _ => exfalso; exact hPsNot2 hSt
        | 0, _ | 3, _ =>
          have hCidLt : w.pushingSlot.callId < b.maxCalls := by omega
          let ps1 : Ia := ⟨1, 0, 0, w.pushingSlot.callId + 1⟩
          let wp : World Commit := { wCred with pushingSlot := ps1 }
          have hStg : JointStep tcb b true wCred wp :=
            JointStep.stagePushing ⟨hOp0, hAtt2, hCtB, hRelF, rfl, hScope, hSt1, hPh1, hGenEq⟩
              (by rw [step_stageCall]; simp [wCred, ps1, hSt, hCidLt])
          exact ⟨wp, .single hStg, jointStep_preserves_inv hInvC hStg, rfl, rfl, rfl, rfl,
            hAttMode, hSrvMode, rfl, rfl, rfl, hScope, hCasF0, hExtF0, rfl⟩
      obtain ⟨wp, hpPs, hInvP, hWpRev, hWpTgt, hWpCli, hWpSrv, hWpAttM, hWpSrvM, hWpGen, hWpCs,
        hWpCred, hWpScope, hWpCasF, hWpExtF, hWpPs1⟩ := hPsPrep
      let srvP : It := { w.srv with ph := 2, rev := w.srv.rev + 1, ob := true }
      let ps2 : Ia := { wp.pushingSlot with status := 2 }
      let cP : Ic := { w.client with att := 3 }
      let wPushed : World Commit := { wp with
        client := cP, pushingSlot := ps2, srv := srvP, attemptRev := srvP.rev }
      have hPushSrv : step SI (siParams b) (ServerIntegration.enc wp.srv)
          ⟨"pushing", [boolV true, natV wp.attemptGen, natV wp.attemptGen, boolV true,
            boolV true, natV 1, boolV true, boolV true, natV wp.srv.rev, boolV true,
            boolV true, boolV true]⟩ = some (ServerIntegration.enc srvP) := by
        rw [hWpSrv, hWpGen, ServerIntegration.step_pushing]
        have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
        have hGenLe' : w.attemptGen ≤ b.maxGen := by dsimp [wCred] at hGenLe; omega
        have hRevLe' : w.srv.rev ≤ b.maxRev := by omega
        have hRev1 : w.srv.rev + 1 ≤ b.maxRev := by omega
        simp [ServerIntegration.Owner, ServerIntegration.Actor, hSt1, hGenEq, hAu1, hCtEq, hCtB, hPh1,
          hGenLe', hAuth1, hRevLe', hRev1, hRevPos, srvP]
      have hPushAct : step IA (iaParams b) (IntegrationAction.enc wp.pushingSlot) ⟨"sendSucceeded", []⟩ =
          some (IntegrationAction.enc ps2) := by
        rw [step_sendSucceeded]; simp [hWpPs1, ps2]
      have hPushCli : step IC (icParams b) (IntegrationClient.enc wp.client) ⟨"enterPushing", []⟩ =
          some (IntegrationClient.enc cP) := by
        rw [hWpCli, step_enterPushing]; simp [hOp0, hAtt2, hCtB, cP]
      have hSendPush : JointStep tcb b true wp wPushed :=
        JointStep.sendPushingOk mode hWpSrvM (by rw [hWpTgt]; exact hAtExp)
          (by rw [hWpCli]; exact hRelF) hWpCred hPushSrv hPushAct hPushCli
      have hInvPushed := jointStep_preserves_inv hInvP hSendPush
      let wCas : World Commit := { wPushed with
        targetHead := mode.pushCommit wPushed.reviewed,
        clientCasExecuted := true,
        attemptTrace := wPushed.attemptTrace ++ [.applyNew] }
      have hCasStep : JointStep tcb b true wPushed wCas :=
        JointStep.casPushSuccess mode ⟨hWpAttM, hWpSrvM⟩
          ⟨by simp [wPushed, cP, hOp0], rfl, by simp [wPushed, cP, hRelF],
            hWpCred, hWpScope, by simp [wPushed, srvP, hSt1], rfl, by simp [wPushed, srvP, hWpGen, hGenEq]⟩
          hModeNotCt ⟨hWpCasF, hWpExtF⟩ (by simp [wPushed, hWpTgt, hAtExp])
          (prePushCheck_spec igP emptyIg false true)
      have hInvCas := jointStep_preserves_inv hInvPushed hCasStep
      have hValidAfterCas : ValidConfirmedContainment tcb wCas.reviewed wCas.targetHead mode := by
        dsimp [wCas, wPushed]; rw [hWpRev]
        cases mode with
        | contained _ | replayed _ => cases hModeNotCt
        | fastForward _ => exact tcb.anc_refl _
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2.1, tcb.anc_refl m⟩
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvCas
        hWpSrvM (by simp [wCas, wPushed, cP, hOp0]) (by simp [wCas, wPushed, cP, hRelF])
        hWpCred (.inr ⟨rfl, rfl⟩) (by simp [wCas, wPushed, srvP, hSt1])
        (by simp [wCas, wPushed, srvP, hWpGen, hGenEq])
        (by simp [wCas, wPushed, srvP, hAu1])
        (by simp [wCas, wPushed, srvP, cP, hCtEq])
        hValidAfterCas (.inr (.inl rfl)) (by simp [wCas, wPushed, srvP]; omega)
        (by simp [wCas, wPushed, hWpCs]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep (hpPs.append (.cons hSendPush (.cons hCasStep hpConf))),
        h3, h2, by simpa [wCas, wPushed, srvP] using hGenEnd,
        by simpa [wCas, wPushed, cP] using hAttEnd, hConfM⟩
    · have hModeIsCt : mode.isContained = true := by rw [hModeCt, hCtB]
      have hValidCt : ValidConfirmedContainment tcb wCred.reviewed wCred.targetHead mode := by
        dsimp [wCred]; rw [hAtExp]
        cases mode with
        | contained t => exact ⟨hModeVal, tcb.anc_refl t⟩
        | replayed t => exact ⟨hModeVal, tcb.anc_refl t⟩
        | fastForward _ | autoMerge _ _ =>
          simp [ContainmentMode.isContained] at hModeIsCt
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvC
        hSrvMode hOp0 hRelF rfl (.inl ⟨hAtt2, hPh1, hCtB⟩) hSt1 hGenEq hAu1 hCtEq
        hValidCt (.inl hModeIsCt) (by dsimp [wCred]; omega) (by dsimp [wCred]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩
  · have hProvIff := (hInvC.pushContainmentProvenance ⟨hOp0, .inr hAtt3, hSt1⟩).2 hPh2 mode hSrvMode hNotCt
    by_cases hAlready : tcb.Anc (mode.pushCommit w.reviewed) w.targetHead
    · have hOr : wCred.clientCasExecuted = true ∨ wCred.externalFastForwardContained = true :=
        hProvIff.mp hAlready
      have hProv : mode.isContained = true ∨ wCred.clientCasExecuted = true ∨
          wCred.externalFastForwardContained = true := by
        rcases hOr with h1 | h2
        · exact .inr (.inl h1)
        · exact .inr (.inr h2)
      have hValidAlready : ValidConfirmedContainment tcb wCred.reviewed wCred.targetHead mode := by
        dsimp [wCred]
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ => exact hAlready
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2.1, hAlready⟩
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvC
        hSrvMode hOp0 hRelF rfl (.inr ⟨hAtt3, hPh2⟩) hSt1 hGenEq hAu1 hCtEq
        hValidAlready hProv (by dsimp [wCred]; omega) (by dsimp [wCred]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩
    · have hAtExp : w.targetHead = mode.expectedTarget :=
        Classical.byContradiction fun hne => hAlready (hPh2Cont hPh2 hne)
      have hFresh : wCred.clientCasExecuted = false ∧ wCred.externalFastForwardContained = false := by
        constructor
        · cases hc : wCred.clientCasExecuted
          · rfl
          · exact False.elim (hAlready (hProvIff.mpr (.inl hc)))
        · cases he : wCred.externalFastForwardContained
          · rfl
          · exact False.elim (hAlready (hProvIff.mpr (.inr he)))
      let wCas : World Commit := { wCred with
        targetHead := mode.pushCommit w.reviewed,
        clientCasExecuted := true,
        attemptTrace := wCred.attemptTrace ++ [.applyNew] }
      have hCasStep : JointStep tcb b true wCred wCas :=
        JointStep.casPushSuccess mode ⟨hAttMode, hSrvMode⟩
          ⟨hOp0, hAtt3, hRelF, rfl, hScope, hSt1, hPh2, hGenEq⟩ hNotCt hFresh hAtExp
          (prePushCheck_spec igP emptyIg false true)
      have hInvCas := jointStep_preserves_inv hInvC hCasStep
      have hValidAfterCas : ValidConfirmedContainment tcb wCas.reviewed wCas.targetHead mode := by
        dsimp [wCas, wCred]
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ => exact tcb.anc_refl _
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2.1, tcb.anc_refl m⟩
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd, hConfM⟩ := finish_confirm_direct tcb b mode hInvCas
        hSrvMode hOp0 hRelF rfl (.inr ⟨hAtt3, hPh2⟩) hSt1 hGenEq hAu1 hCtEq
        hValidAfterCas (.inr (.inl rfl)) (by dsimp [wCas, wCred]; omega)
        (by dsimp [wCas, wCred]; exact hConfCallRoom)
      exact ⟨wEnd, .cons hSaveStep (.cons hCasStep hpConf), h3, h2, hGenEnd, hAttEnd, hConfM⟩

/-- Shared open-attempt completion: prepares an auto-merge attempt at `w.targetHead`
(either adopting `w.carriedRef = some (w.targetHead, m)` when `adopt = true`, or
computing `tcb.mergeCommit w.targetHead w.reviewed = some m` when `adopt = false`),
claims, saves credential, pushes, confirms, and cleans up. -/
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
  have hStageRt : containmentRoute 1 1 1 = some (enumV 8) ∧
      if adopt then
        w.carriedRef = some (w.targetHead, m) ∧
        (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"adoptInputs", [boolV true, boolV true, boolV true, boolV true]⟩).isSome = true ∧
        (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"adoptRefMatch", [boolV true, boolV true]⟩).isSome = true
      else
        tcb.mergeCommit w.targetHead w.reviewed = some m ∧
        step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"mergeTreeClassify", [boolV false, enumV 0, boolV true, boolV false]⟩ =
          some (IntegrationClientGuards.enc { emptyIg with mergeResult := 0 }) := by
    refine ⟨by decide, ?_⟩
    cases adopt
    · simp only [Bool.false_eq_true, ↓reduceIte] at hSource ⊢
      exact ⟨hSource, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
    · simp only [↓reduceIte] at hSource ⊢
      exact ⟨hSource.1,
        (adoptInputs_iff igP emptyIg true true true true).mpr ⟨rfl, rfl, rfl, rfl⟩,
        (adoptRefMatch_iff igP emptyIg true true).mpr ⟨rfl, rfl⟩⟩
  have hS0 : JointStep tcb b true w w0s :=
    JointStep.stageAutoMergeRef w.targetHead m adopt ⟨hOp0, hOpen⟩ hNoStaged rfl hStageRt hValid
  let c1 : Ic := { w.client with
    att := 1, rel := false, attempts := w.client.attempts + 1,
    contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  have hPrepStep : step IC (icParams b) (IntegrationClient.enc w0s.client)
      ⟨"prepare", [boolV false, boolV true, boolV adopt]⟩ = some (IntegrationClient.enc c1) := by
    rw [step_prepare]
    cases adopt
    · simp [w0s, hOp0, hOpen, hAttLt, hPassLt, c1]
    · simp only [↓reduceIte] at hSource
      simp [w0s, hOp0, hOpen, hAttLt, hPassLt, hSource.2, c1]
  have hPrepRt : containmentRoute 1 1 1 = some (enumV 8) ∧
      if adopt then w0s.carriedRef = some (w.targetHead, m)
      else tcb.mergeCommit w.targetHead w0s.reviewed = some m := by
    refine ⟨by decide, ?_⟩
    cases adopt
    · simpa [w0s] using hSource
    · simp only [↓reduceIte] at hSource ⊢; exact hSource.1
  let w1 : World Commit := { w0s with
    client := c1, attemptMode := some (.autoMerge w.targetHead m),
    attemptKey := w.attemptKey + 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (w.targetHead, m), carriedRef := none,
    knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0,
    clientCasExecuted := false, externalFastForwardContained := false, predecessorSettled := false,
    attemptTrace := initAttemptTrace (.autoMerge w.targetHead m) }
  have hS1 : JointStep tcb b true w0s w1 :=
    @JointStep.commitPreparedAttempt _ tcb b w0s c1 (.autoMerge w.targetHead m) adopt rfl hValid
      rfl hPrepRt hPrepStep
  let srv2 : It := ⟨1, w.srv.gen + 1, w.srv.rev + 1, true, 1, 3, false, 1, false⟩
  have hClaimSrv : step SI (siParams b) (ServerIntegration.enc w.srv)
      ⟨"claim", [natV w.srv.gen, natV w.srv.rev, boolV true, boolV true, boolV false,
        boolV true, boolV true, natV 1, enumV 3, boolV false]⟩ = some (ServerIntegration.enc srv2) := by
    rw [ServerIntegration.step_claim]
    have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
    have hGenLe' : w.srv.gen ≤ b.maxGen := by omega
    have hRev1 : w.srv.rev + 1 ≤ b.maxRev := by omega
    have hRevLe' : w.srv.rev ≤ b.maxRev := by omega
    simp [hGenLe', hRevLe', hAuth1, hHeadGen, hRev1, hNotValid, srv2]
  have hFreshKey : ∀ k g r, w1.srvClaimReceipt = some (k, g, r) → k ≠ w1.attemptKey := by
    intro k g r hr; have := hInv.receiptKeyLe k g r hr; dsimp [w1, w0s]; omega
  let w2a : World Commit := { w1 with
    srv := srv2, srvMode := some (.autoMerge w.targetHead m),
    srvClaimReceipt := some (w1.attemptKey, srv2.gen, srv2.rev) }
  have hS2a : JointStep tcb b true w1 w2a :=
    JointStep.serverCommitClaim ⟨hOp0, rfl⟩ hFreshKey hClaimSrv
  let c2 : Ic := { c1 with att := 2, rel := false, mergeRef := 1 }
  have hClaimCli : step IC (icParams b) (IntegrationClient.enc c1) ⟨"claim", [boolV true]⟩ =
      some (IntegrationClient.enc c2) := by
    rw [step_claim (icParams b) c1 (by simp [c1])]; simp [c1, c2, hOp0]
  let w2 : World Commit := { w2a with client := c2, attemptGen := srv2.gen, attemptRev := srv2.rev }
  have hS2b : JointStep tcb b true w2a w2 :=
    JointStep.clientPersistClaim srv2.rev rfl hClaimCli
  have hInv2 := jointStep_preserves_inv (jointStep_preserves_inv (jointStep_preserves_inv
    (jointStep_preserves_inv hInv hS0) hS1) hS2a) hS2b
  have hGuard0 : ProductionRetireGuard tcb w2 (.autoMerge w.targetHead m) 0 :=
    productionRetireGuard_zero_of (by simp [w2, w2a, w1]) rfl rfl (fun _ => rfl)
      (by intro h2; simp [w2, w2a, srv2] at h2) (fun _ => .inl (by simp [w2, w2a, w1]))
  obtain ⟨wEnd, hpCont, h3, h2, hGenEnd, hAttEnd, hConfM⟩ :=
    continue_same_generation tcb b (.autoMerge w.targetHead m) hInv2
      (by simp [w2, c2, c1, hOp0]) rfl rfl rfl rfl rfl rfl rfl (.inl ⟨rfl, rfl⟩)
      hGuard0 (by simp [w2, w2a, srv2]; omega)
      (by simp [w2, w2a, w1]; omega) (by simp [w2, w2a, w1]; omega)
  exact ⟨wEnd, .cons hS0 (.cons hS1 (.cons hS2a (.cons hS2b hpCont))), h3, h2,
    by simpa [w2, w2a, srv2] using hGenEnd, by simpa [w2, c2, c1] using hAttEnd, hConfM⟩

/-- Open-attempt completion: prefers adopting `w.carriedRef = some (w.targetHead, m)`
whenever the carried ref matches `w.targetHead`, and otherwise builds a fresh
auto-merge from `hConflictFree`. -/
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

/-- Guard-driven release + retire sequence on an active attempt (`srv.st = 1`)
when `ProductionRetireGuard tcb wr mode r` returns `r ≠ 0`: stages release if
needed (threading `r`), executes `sendReleaseOk`, retires with exact guard
reason `r`, and returns the retired world `wRet` (with `carriedRef = wr.pinnedRef`
whenever `r ∈ {2, 3, 4}` and `wr.pinnedRef = some _`). -/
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
  have hSiProps := hInvR.siInv.2 wr.srv rfl
  have hRevPos : wr.srv.rev ≠ 0 := by
    intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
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
    · have hRs03 := hRsCoh.1 hRelB
      have hCidLt : wr.releaseSlot.callId < b.maxCalls := by omega
      let cRel : Ic := { wr.client with rel := true }
      let rs1 : Ia := ⟨1, 2, 0, wr.releaseSlot.callId + 1⟩
      let wRel : World Commit := { wr with client := cRel, releaseSlot := rs1, pendingRetireReason := r }
      have hStg : JointStep tcb b true wr wRel :=
        JointStep.stageRelease mode r hSrvM hGuard hNe0 ⟨hSt1, hGenEq⟩
          (by rw [step_startRelease]; simp [cRel, hOp, hAtt23, hRelB])
          (by rw [step_stageCall]; simp [rs1, hRs03, hCidLt])
      exact ⟨wRel, .single hStg, jointStep_preserves_inv hInvR hStg, rfl, rfl, rfl, rfl,
        rfl, rfl, hSrvM, rfl, rfl, .inl rfl⟩
    · refine ⟨wr, .nil wr, hInvR, rfl, rfl, rfl, rfl, ?_, rfl, hSrvM, rfl,
        hRsCoh.2 ⟨hRelB, hSt1⟩, .inr ⟨hPend0, hGuard⟩⟩
      cases hcl : wr.client; simp_all
  obtain ⟨wRel, hpRel, hInvRel, hRelRev, hRelTgt, hRelStg, hRelPin, hRelCli,
    hRelSrv, hRelSrvM, hRelGen, hRelSlot1, hRelReason⟩ := hRelPrep
  have hRelOp : wRel.client.op = 0 := by rw [hRelCli]; exact hOp
  have hRelAtt : wRel.client.att = 2 ∨ wRel.client.att = 3 := by rw [hRelCli]; exact hAtt23
  have hRelTrue : wRel.client.rel = true := by rw [hRelCli]
  have hRelPass : wRel.client.passes = 0 := by rw [hRelCli]; exact hPass0
  let srvRel : It := ⟨3, wr.srv.gen, wr.srv.rev + 1, false,
    (if wr.srv.ph = 2 then 5 else 4), wr.srv.pu, wr.srv.ct, wr.srv.au, true⟩
  let rs2 : Ia := { wRel.releaseSlot with status := 2 }
  let wAfterRel : World Commit := { wRel with
    srv := srvRel, releaseSlot := rs2, attemptRev := srvRel.rev, pendingRetireReason := r }
  have hReasonCond : if wRel.pendingRetireReason ≠ 0 then r = wRel.pendingRetireReason
      else ∃ m0, wRel.srvMode = some m0 ∧ ProductionRetireGuard tcb wRel m0 r ∧ r ≠ 0 := by
    rcases hRelReason with hEq | ⟨h0, hG⟩
    · simp [hEq, hNe0]
    · simp [h0]; exact ⟨mode, hRelSrvM, hG, hNe0⟩
  have hSrvRelStep : step SI (siParams b) (ServerIntegration.enc wRel.srv)
      ⟨"release", [boolV true, natV wRel.attemptGen, natV wRel.attemptGen, boolV true,
        natV wRel.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
      some (ServerIntegration.enc srvRel) := by
    rw [hRelSrv, hRelGen, ServerIntegration.step_release]
    have hGenLe' : wr.attemptGen ≤ b.maxGen := by omega
    have hRevLe' : wr.srv.rev ≤ b.maxRev := by omega
    simp [ServerIntegration.Owner, hSt1, hGenEq, hGenLe', hRevLe', hHR, hRevPos, srvRel]
  have hSendRel : JointStep tcb b true wRel wAfterRel :=
    JointStep.sendReleaseOk r ⟨hRelOp, hRelTrue⟩ hReasonCond hSrvRelStep
      (by rw [step_sendSucceeded]; simp [hRelSlot1, rs2])
  have hInvAfterRel := jointStep_preserves_inv hInvRel hSendRel
  have hPassLt : wRel.client.passes < b.maxPasses := by have := b.hPasses; omega
  let keepB : Bool := (step IG igP (IntegrationClientGuards.enc emptyIg)
    ⟨"keepMergeOnRetire", [enumV r]⟩).isSome
  let cRet : Ic := { wRel.client with
    att := 4, rel := false, passes := wRel.client.passes + 1,
    lastMoved := decide (r = 1),
    mergeRef := if wRel.client.autoMerge && decide (wRel.client.mergeRef = 1) && keepB then 2 else 0 }
  let wRet : World Commit := { wAfterRel with
    client := cRet, carriedRef := if cRet.mergeRef = 2 then wAfterRel.pinnedRef else none,
    pinnedRef := none, knownClaim := false, credOk := false, scopeOk := true,
    pendingRetireReason := 0, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
    releaseSlot := ⟨0, 0, 0, 0⟩, clientCasExecuted := false,
    externalFastForwardContained := false, predecessorSettled := true, attemptTrace := [] }
  have hPhNot3 : srvRel.ph ≠ 3 := by dsimp [srvRel]; split <;> omega
  have hRet : JointStep tcb b true wAfterRel wRet :=
    JointStep.retireAttempt ⟨rfl, hPhNot3⟩ (by
      dsimp only
      simp [wAfterRel, hNe0, step_retire, cRet, keepB, hRelOp, hRelAtt, hPassLt])
  have hInvRet := jointStep_preserves_inv hInvAfterRel hRet
  refine ⟨wRet, hpRel.append (.cons hSendRel (.single hRet)), hInvRet,
    hRelRev, hRelTgt, hRelStg, hRelOp, rfl, by simp [wRet, cRet, hRelCli], rfl, rfl, ?_⟩
  intro hCarryR t m hPin
  have hKeepT : keepB = true := (keepMergeOnRetire_iff igP emptyIg r hrLt).mpr hCarryR
  obtain ⟨hAm, hMr1, _, _, _⟩ := hInvR.pinnedSound t m hPin
  have hMr2 : cRet.mergeRef = 2 := by
    simp [cRet, hRelCli, hAm, hMr1, hKeepT]
  exact ⟨by simp [wRet, wAfterRel, hMr2, hRelPin, hPin], hMr2⟩

/-- From any active (`claimed`/`pushing`) invariant state with `op = 0`,
`passes = 0`, `pendingRetireReason = 0`, and `srv.ph ≠ 3`:
- if the server already released (`srv.st = 3`), retires with `claimEnded (2)`,
  adopting `carriedRef` when unmoved;
- if `srv.st = 1`, evaluates `ProductionRetireGuard tcb wr mode r`:
  - if `r = 0`: continues the SAME generation directly (`saveCredential` → push/confirm);
  - if `r ≠ 0`: releases & retires with exact guard reason `r`, carrying & adopting
    the auto-merge ref when `r ∈ {2, 3, 4}` and target did not move! -/
private theorem complete_from_active_zero_pass {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {wr : World Commit}
    (hInvR : JointInv tcb b wr)
    (hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m)
    (hOp : wr.client.op = 0)
    (hAtt23 : wr.client.att = 2 ∨ wr.client.att = 3)
    (hPass0 : wr.client.passes = 0)
    (hPend0 : wr.pendingRetireReason = 0)
    (hPh3 : wr.srv.ph ≠ 3)
    (hHA : wr.client.attempts + 1 ≤ b.maxAttempts)
    (hHG : wr.srv.gen + 1 ≤ b.maxGen)
    (hHR : wr.srv.rev + 4 ≤ b.maxRev)
    (hHC : wr.pushingSlot.callId + 1 ≤ b.maxCalls ∧
      wr.confirmSlot.callId + 1 ≤ b.maxCalls ∧ wr.releaseSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b wr wEnd ∧ wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 := by
  have hNoStaged : wr.stagedPrepRef = none := by
    cases hs : wr.stagedPrepRef with
    | none => rfl
    | some _ =>
      have hO := hInvR.stagedOnlyWhenOpen (by simp [hs])
      rcases hAtt23 with h2 | h3 <;> rcases hO.2 with h0 | h4 | h5 <;> omega
  have hActCoh := hInvR.activeCoherent ⟨hOp, hAtt23⟩
  rcases hActCoh with h3 | ⟨hSt3, hNot3⟩ | ⟨hSt1, hGenEq, _, hAu1, hCtEq, mode, hAttM, hSrvM, hMCt, _, hPhPair⟩
  · exfalso; exact hPh3 h3
  · have hPassLt : (0 : Nat) < b.maxPasses := by have := b.hPasses; omega
    have hKeepTrue : (step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"keepMergeOnRetire", [enumV 2]⟩).isSome = true :=
      (keepMergeOnRetire_iff igP emptyIg 2 (by decide)).mpr (.inl rfl)
    let cret : Ic := { wr.client with
      att := 4, rel := false, passes := 1, lastMoved := false,
      mergeRef := if wr.client.autoMerge && decide (wr.client.mergeRef = 1) && true then 2 else 0 }
    let wret : World Commit := { wr with
      client := cret, carriedRef := if cret.mergeRef = 2 then wr.pinnedRef else none,
      pinnedRef := none, knownClaim := false, credOk := false, scopeOk := true,
      pendingRetireReason := 0, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
      releaseSlot := ⟨0, 0, 0, 0⟩, clientCasExecuted := false,
      externalFastForwardContained := false, predecessorSettled := true, attemptTrace := [] }
    have hRet : JointStep tcb b true wr wret :=
      JointStep.retireAttempt ⟨hSt3, hNot3⟩ (by
        simp only [hPend0, ne_eq, not_true_eq_false, ↓reduceIte]
        rw [hKeepTrue, step_retire]; simp [cret, hOp, hAtt23, hPass0, hPassLt])
    have hInvRet := jointStep_preserves_inv hInvR hRet
    let cret2 : Ic := { cret with passes := 0, refreshed := false, lastMoved := false }
    let wret2 : World Commit := { wret with
      client := cret2,
      knownClaim := decide (wret.client.op = 0 ∧ (wret.client.att = 2 ∨ wret.client.att = 3)),
      credOk := false && wret.credOk, pendingRetireReason := 0 }
    have hRestart2 : JointStep tcb b true wret wret2 :=
      JointStep.restartInvocation false (by rw [step_newInvocation])
    have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
    obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF hOp
      (.inr (.inl rfl)) rfl hNoStaged hHA hHG (by dsimp [wret2, wret]; omega)
    exact ⟨wEnd, .cons hRet (.cons hRestart2 hp), h3, h2⟩
  · obtain ⟨r, _, hGuard⟩ := productionRetireGuard_exists tcb wr mode
    by_cases hr0 : r = 0
    · subst hr0
      obtain ⟨wEnd, hpCont, h3, h2, _, _, _⟩ := continue_same_generation tcb b mode hInvR
        hOp hSt1 hGenEq hAu1 hCtEq hAttM hSrvM hMCt hPhPair hGuard
        (by omega) hHC.1 hHC.2.1
      exact ⟨wEnd, hpCont, h3, h2⟩
    · obtain ⟨wRet, hpRet, hInvRet, hRetRev, _, hRetStg, hRetOp, hRetAtt, hRetAttempts,
        hRetGen, hRetSrvRev, _⟩ := release_and_retire_guarded tcb b mode r hInvR
        hOp hAtt23 hPass0 hSt1 hGenEq hSrvM hPend0 hGuard hr0 (by omega) hHC.2.2
      let cRet2 : Ic := { wRet.client with passes := 0, refreshed := false, lastMoved := false }
      let wRet2 : World Commit := { wRet with
        client := cRet2,
        knownClaim := decide (wRet.client.op = 0 ∧ (wRet.client.att = 2 ∨ wRet.client.att = 3)),
        credOk := false && wRet.credOk, pendingRetireReason := 0 }
      have hRestart2 : JointStep tcb b true wRet wRet2 :=
        JointStep.restartInvocation false (by rw [step_newInvocation])
      have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
      have hCF2 : ∀ t, ∃ m, tcb.mergeCommit t wRet2.reviewed = some m := by
        intro t; simpa [wRet2, hRetRev] using hCF t
      obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF2
        hRetOp (.inr (.inl hRetAtt)) rfl (by simp [wRet2, hRetStg, hNoStaged])
        (by simp [wRet2, cRet2, hRetAttempts, hHA])
        (by simp [wRet2, hRetGen, hHG]) (by simp [wRet2, hRetSrvRev]; omega)
      exact ⟨wEnd, hpRet.append (.cons hRestart2 hpEnd), h3, h2⟩

/-- Universal progress from ANY reachable crash or interruption cut `w` under
EITHER new-process crash restart (`sameProcess = false`) OR same-process retry
(`sameProcess = true`), restricted strictly to production-guarded
`StableRecoveryPath` steps (`PMQA-001`, `PMQA-002`). -/
theorem target_rewrite_progress_from_any_cut {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    (sameProcess : Bool)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hConflictFree : ∀ t, ∃ m, tcb.mergeCommit t reviewed = some m)
    (_hGit : tcb.gitIdentityAndVersion238)
    (_hSvc : tcb.serviceAndStorageAvailable)
    (_hLease : tcb.actorLeaseStanding)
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
    have hEndRev : wEnd.reviewed = reviewed := by
      rw [jointPath_preserves_reviewed hp.toJointPath, hRevEq]
    rw [hEndRev] at hv
    exact ⟨wEnd, hp, hPh3, hOp2, hStg, hPin, hCar, hMr, ⟨t, mode, ht, hm, hv, ha⟩,
      hInvEnd.foreignPreserved, hMono⟩
  obtain ⟨_, hEncIc, hOpLt, hAttLt, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  match hOp : w.client.op, hOpLt with
  | 2, _ =>
    exact ⟨w, .nil w, hInv.finishedNeedsReceipt (.inr hOp), hOp⟩
  | 1, _ =>
    let c' : Ic := { w.client with op := 2, rel := false, mergeRef := 0 }
    let w' : World Commit := { w with
      client := c', stagedPrepRef := none, pinnedRef := none, carriedRef := none,
      knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
    have hClean : JointStep tcb b true w w' :=
      JointStep.cleanupDone (by rw [step_cleanupDone]; simp [hOp, c'])
    exact ⟨w', .single hClean, hInv.finishedNeedsReceipt (.inl hOp), rfl⟩
  | 0, _ =>
    by_cases hPh3 : w.srv.ph = 3
    · obtain ⟨_, _, _, _, _, _, hAttPos, _⟩ := hInv.integratedVerified hPh3
      let c1 : Ic := { w.client with op := 1, rel := false }
      let w1 : World Commit := { w with client := c1 }
      have hRec : JointStep tcb b true w w1 :=
        JointStep.recoverIntegrated hPh3 (by rw [step_recoverIntegrated]; simp [hOp, hAttPos, c1])
      let c2 : Ic := { c1 with op := 2, rel := false, mergeRef := 0 }
      let w2 : World Commit := { w1 with
        client := c2, stagedPrepRef := none, pinnedRef := none, carriedRef := none,
        knownClaim := false, credOk := false, scopeOk := true, pendingRetireReason := 0 }
      have hClean : JointStep tcb b true w1 w2 :=
        JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w1, c1, c2])
      exact ⟨w2, .cons hRec (.single hClean), hPh3, rfl⟩
    · have hHA := hHeadAtt ⟨hOp, hPh3⟩
      have hHG := hHeadGen ⟨hOp, hPh3⟩
      have hHR := hHeadRev ⟨hOp, hPh3⟩
      have hHC := hHeadCalls ⟨hOp, hPh3⟩
      let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
      let wr0 : World Commit := { w with
        client := cr,
        knownClaim := decide (w.client.op = 0 ∧ (w.client.att = 2 ∨ w.client.att = 3)),
        credOk := sameProcess && w.credOk,
        pendingRetireReason := 0 }
      have hRestart : JointStep tcb b true w wr0 :=
        JointStep.restartInvocation sameProcess (by rw [step_newInvocation])
      have hInvR0 := jointStep_preserves_inv hInv hRestart
      obtain ⟨wr, hpClr, hNoStaged, hWrEq⟩ := clear_staged_ref tcb b wr0
      have hInvR := (jointPath_preserves_inv hInvR0 hpClr.toJointPath).1
      have hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m := by
        intro t; rw [hWrEq]; simpa [wr0, hRevEq] using hConflictFree t
      have hOpWr : wr.client.op = 0 := by rw [hWrEq]; exact hOp
      have hPassWr : wr.client.passes = 0 := by rw [hWrEq]
      have hAttWr : wr.client.att = w.client.att := by rw [hWrEq]
      have hAttemptsWr : wr.client.attempts = w.client.attempts := by rw [hWrEq]
      have hPendWr : wr.pendingRetireReason = 0 := by rw [hWrEq]
      match hAtt : w.client.att, hAttLt with
      | 0, _ | 4, _ | 5, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr hNoStaged (by rw [hAttemptsWr]; exact hHA)
          (by rw [hWrEq]; dsimp [wr0]; omega) (by rw [hWrEq]; dsimp [wr0]; omega)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩
      | 1, _ =>
        have hPrepCoh := hInvR.preparedCoherent ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩
        have hMrWr : wr.client.mergeRef < 3 := by rw [hWrEq]; exact hMrLt
        have ⟨_, hPsId0, _, hCsId0, _, hRsId0⟩ := hInvR.preparedSlotsIdle ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩
        rcases hPrepCoh with ⟨hNotValid, _, hFresh⟩ | ⟨recR, hRec, _, _, _, _, _⟩
        · obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
          have := ServerIntegration.enc_inj hEncSi; subst this
          let srvC : It := ⟨1, wr.srv.gen + 1, wr.srv.rev + 1, true, 1, 3, wr.client.contained, 1, false⟩
          have hClaimSrv : step SI (siParams b) (ServerIntegration.enc wr.srv)
              ⟨"claim", [natV wr.srv.gen, natV wr.srv.rev, boolV true, boolV true, boolV false,
                boolV true, boolV true, natV 1, enumV 3, boolV wr.client.contained]⟩ =
              some (ServerIntegration.enc srvC) := by
            rw [ServerIntegration.step_claim]
            have hAuth1 : 1 ≤ b.maxAuth := b.hAuth
            have hGen1 : wr.srv.gen + 1 ≤ b.maxGen := by rw [hWrEq]; dsimp [wr0]; omega
            have hGenLe' : wr.srv.gen ≤ b.maxGen := by omega
            have hRev1 : wr.srv.rev + 1 ≤ b.maxRev := by rw [hWrEq]; dsimp [wr0]; omega
            have hRevLe' : wr.srv.rev ≤ b.maxRev := by omega
            simp [hGenLe', hRevLe', hAuth1, hGen1, hRev1, hNotValid, srvC]
          let wSrv : World Commit := { wr with
            srv := srvC, srvMode := wr.attemptMode,
            srvClaimReceipt := some (wr.attemptKey, srvC.gen, srvC.rev) }
          have hSCommit : JointStep tcb b true wr wSrv :=
            JointStep.serverCommitClaim ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩ hFresh hClaimSrv
          have hInvSrv := jointStep_preserves_inv hInvR hSCommit
          let cP : Ic := { wr.client with att := 2, rel := false }
          let wPer : World Commit := { wSrv with client := cP, attemptGen := srvC.gen, attemptRev := srvC.rev }
          have hSPersist : JointStep tcb b true wSrv wPer :=
            JointStep.clientPersistClaim srvC.rev rfl (by
              rw [step_claim (icParams b) wr.client hMrWr]; simp [cP, hOpWr, hAttWr, hAtt])
          have hInvPer := jointStep_preserves_inv hInvSrv hSPersist
          obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvPer hCF
            (by simp [wPer, cP, hOpWr]) (.inl rfl) (by simp [wPer, cP, hPassWr])
            (by simp [wPer, wSrv, hPendWr]) (by simp [wPer, wSrv, srvC])
            (by simp [wPer, cP, hAttemptsWr, hHA])
            (by simp [wPer, wSrv, srvC, hWrEq, wr0]; omega)
            (by simp [wPer, wSrv, srvC, hWrEq, wr0]; omega)
            (by simp [wPer, wSrv, hPsId0, hCsId0, hRsId0]; have := b.hCalls; omega)
          exact ⟨wEnd,
            ((StableRecoveryPath.cons hRestart hpClr).append
              (.cons hSCommit (.single hSPersist))).append hpEnd,
            h3, h2⟩
        · let cP : Ic := { wr.client with att := 2, rel := false }
          let wPer : World Commit := { wr with client := cP, attemptGen := wr.srv.gen, attemptRev := wr.srv.rev }
          have hSPersist : JointStep tcb b true wr wPer :=
            JointStep.clientPersistClaim recR hRec (by
              rw [step_claim (icParams b) wr.client hMrWr]; simp [cP, hOpWr, hAttWr, hAtt])
          have hInvPer := jointStep_preserves_inv hInvR hSPersist
          obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvPer hCF
            (by simp [wPer, cP, hOpWr]) (.inl rfl) (by simp [wPer, cP, hPassWr])
            (by simp [wPer, hPendWr]) (by simp [wPer, hWrEq, wr0]; exact hPh3)
            (by simp [wPer, cP, hAttemptsWr, hHA])
            (by simp [wPer, hWrEq, wr0]; omega)
            (by simp [wPer, hWrEq, wr0]; omega)
            (by simp [wPer, hPsId0, hCsId0, hRsId0]; have := b.hCalls; omega)
          exact ⟨wEnd,
            ((StableRecoveryPath.cons hRestart hpClr).append
              (.single hSPersist)).append hpEnd,
            h3, h2⟩
      | 2, _ | 3, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr hPendWr (by rw [hWrEq]; dsimp [wr0]; exact hPh3)
          (by rw [hAttemptsWr]; exact hHA) (by rw [hWrEq]; dsimp [wr0]; omega)
          (by rw [hWrEq]; dsimp [wr0]; omega) (by rw [hWrEq]; dsimp [wr0]; exact hHC)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩

end KanderFormal.Proofs.TargetRewriteProgress

import KanderFormal.Proofs.TargetRewriteInv
import KanderFormal.Proofs.GroupPushRecovery
import KanderFormal.Proofs.InFlightPush

/-!
Core safety theorems, production-guarded universal stable-window progress
(`StableRecoveryPath` with `ActiveNeedsRetire`-gated `stageRelease` and direct
same-generation continuation), and path-projected semantic bridges to
`GroupPushRecovery` and `InFlightPush`.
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
  | fastForward t => dsimp [ContainmentMode.expectedTarget] at hAt; subst hAt; exact hNoForward hVal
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
    let wClean : World Commit := { w with client := cClean, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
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
      w'.reviewed = w.reviewed ∧ w'.targetHead = w.targetHead ∧ w'.client = w.client ∧
      w'.srv = w.srv ∧ w'.attemptKey = w.attemptKey ∧ w'.srvClaimReceipt = w.srvClaimReceipt ∧
      w'.attemptGen = w.attemptGen ∧ w'.attemptRev = w.attemptRev ∧
      w'.attemptMode = w.attemptMode ∧ w'.srvMode = w.srvMode ∧
      w'.pinnedRef = w.pinnedRef ∧
      w'.pushingSlot = w.pushingSlot ∧ w'.confirmSlot = w.confirmSlot ∧ w'.releaseSlot = w.releaseSlot := by
  cases hs : w.stagedPrepRef with
  | none => exact ⟨w, .nil w, hs, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  | some p =>
    let hAbort : JointStep tcb b true w { w with stagedPrepRef := none } :=
      JointStep.abortStagedPrepRef p.1 p.2 hs
    exact ⟨{ w with stagedPrepRef := none }, .single hAbort,
      rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Complete confirmation directly on the current generation (`stageConfirm` if
not already pending → `sendConfirmOk` → `cleanupDone`), preserving `srv.gen`
and `client.attempts` without ever releasing. -/
private theorem finish_confirm_direct {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit} (mode : ContainmentMode Commit)
    (hInv : JointInv tcb b w)
    (hMode : w.srvMode = some mode)
    (hOp0 : w.client.op = 0)
    (hRelF : w.client.rel = false)
    (hReady : (w.client.att = 2 ∧ w.srv.ph = 1 ∧ w.client.contained = true) ∨
      (w.client.att = 3 ∧ w.srv.ph = 2))
    (hSt1 : w.srv.st = 1)
    (hGenEq : w.srv.gen = w.attemptGen)
    (hAu1 : w.srv.au = 1)
    (hCtEq : w.srv.ct = w.client.contained)
    (hHolds : ValidConfirmedContainment tcb w.reviewed w.targetHead mode)
    (hRevRoom : w.srv.rev + 1 ≤ b.maxRev)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts := by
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
      let wc : World Commit := { w with
        confirmSlot := cs1,
        attemptTrace := if mode.isContained = false && w.attemptTrace == [.observe] then
          [.observe, .applyOld, .applyNew] else w.attemptTrace }
      have hPhase : w.client.op = 0 ∧ w.client.rel = false ∧
          ((w.client.att = 2 ∧ w.client.contained = true) ∨ w.client.att = 3) ∧
          w.srv.st = 1 ∧ w.srv.gen = w.attemptGen := by
        refine ⟨hOp0, hRelF, ?_, hSt1, hGenEq⟩
        rcases hReady with ⟨h2, _, hc⟩ | ⟨h3, _⟩
        · exact .inl ⟨h2, hc⟩
        · exact .inr h3
      have hStg : JointStep tcb b true w wc :=
        JointStep.stageConfirm mode hMode hPhase hHolds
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
    client := cEnd2, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
  have hClean : JointStep tcb b true wEnd1 wEnd2 :=
    JointStep.cleanupDone (by rw [step_cleanupDone]; simp [wEnd1, cEnd1, cEnd2])
  exact ⟨wEnd2, hpCs.append (.cons hSendConf (.single hClean)), rfl, rfl, rfl, rfl⟩

/-- Production-faithful continuation on the SAME generation when `srv.st = 1`,
`client.rel = false`, and `¬ActiveNeedsRetire tcb w mode` (`PMQA-001`):
continues directly with pushing (if `ph = 1 ∧ !contained`), CAS push (if not yet
landed), and confirmation — ZERO release and ZERO new generation! -/
private theorem continue_same_generation {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {w : World Commit} (mode : ContainmentMode Commit)
    (hInv : JointInv tcb b w)
    (hOp0 : w.client.op = 0)
    (hRelF : w.client.rel = false)
    (hSt1 : w.srv.st = 1)
    (hGenEq : w.srv.gen = w.attemptGen)
    (hAu1 : w.srv.au = 1)
    (hCtEq : w.srv.ct = w.client.contained)
    (hAttMode : w.attemptMode = some mode)
    (hSrvMode : w.srvMode = some mode)
    (hModeCt : mode.isContained = w.client.contained)
    (hPhPair : (w.client.att = 2 ∧ w.srv.ph = 1) ∨
      (w.client.att = 3 ∧ w.srv.ph = 2 ∧ mode.isContained = false))
    (hNoRetire : ¬ActiveNeedsRetire tcb w mode)
    (hRevRoom : w.srv.rev + 2 ≤ b.maxRev)
    (hPushCallRoom : w.pushingSlot.callId + 1 ≤ b.maxCalls)
    (hConfCallRoom : w.confirmSlot.callId + 1 ≤ b.maxCalls) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts := by
  have ⟨hModeVal, _⟩ := hInv.srvModeSound mode hSrvMode
  rcases hPhPair with ⟨hAtt2, hPh1⟩ | ⟨hAtt3, hPh2, hNotCt⟩
  · -- Phase reserved (`att = 2 ∧ srv.ph = 1`): ¬ActiveNeedsRetire gives targetHead = expectedTarget
    have hAtExp : w.targetHead = mode.expectedTarget :=
      Classical.byContradiction fun hne => hNoRetire (.inl ⟨hPh1, hne⟩)
    cases hCtB : w.client.contained
    · -- Non-contained (`fastForward` or `autoMerge`): stagePushing (if needed) → sendPushingOk → casPushSuccess → confirm
      have hModeNotCt : mode.isContained = false := by rw [hModeCt, hCtB]
      obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
      have := ServerIntegration.enc_inj hEncSi; subst this
      simp only [siParams_gen] at hGenLe
      have hSiProps := hInv.siInv.2 w.srv rfl
      have hRevPos : w.srv.rev ≠ 0 := by
        intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
      obtain ⟨_, hEncPs, hPsStLt, _, _, _⟩ := IntegrationAction.shape hInv.psInv.1
      have := IntegrationAction.enc_inj hEncPs; subst this
      have hPsNot2 : w.pushingSlot.status ≠ 2 :=
        (hInv.slotCoherent ⟨hOp0, .inl hAtt2, hSt1⟩).1 hPh1
      have hPsPrep : ∃ wp, StableRecoveryPath tcb b w wp ∧ JointInv tcb b wp ∧
          wp.reviewed = w.reviewed ∧ wp.targetHead = w.targetHead ∧
          wp.client = w.client ∧ wp.srv = w.srv ∧
          wp.attemptMode = some mode ∧ wp.srvMode = some mode ∧
          wp.attemptGen = w.attemptGen ∧ wp.confirmSlot = w.confirmSlot ∧
          wp.pushingSlot.status = 1 := by
        match hSt : w.pushingSlot.status, hPsStLt with
        | 1, _ => exact ⟨w, .nil w, hInv, rfl, rfl, rfl, rfl, hAttMode, hSrvMode, rfl, rfl, hSt⟩
        | 2, _ => exfalso; exact hPsNot2 hSt
        | 0, _ | 3, _ =>
          have hCidLt : w.pushingSlot.callId < b.maxCalls := by omega
          let ps1 : Ia := ⟨1, 0, 0, w.pushingSlot.callId + 1⟩
          let wp : World Commit := { w with pushingSlot := ps1 }
          have hStg : JointStep tcb b true w wp :=
            JointStep.stagePushing ⟨hOp0, hAtt2, hCtB, hRelF, hSt1, hPh1, hGenEq⟩
              (by rw [step_stageCall]; simp [ps1, hSt, hCidLt])
          exact ⟨wp, .single hStg, jointStep_preserves_inv hInv hStg, rfl, rfl, rfl, rfl,
            hAttMode, hSrvMode, rfl, rfl, rfl⟩
      obtain ⟨wp, hpPs, hInvP, hWpRev, hWpTgt, hWpCli, hWpSrv, hWpAttM, hWpSrvM, hWpGen, hWpCs, hWpPs1⟩ := hPsPrep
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
        have hGenLe' : w.attemptGen ≤ b.maxGen := by omega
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
          (by rw [hWpCli]; exact hRelF) hPushSrv hPushAct hPushCli
      have hInvPushed := jointStep_preserves_inv hInvP hSendPush
      let wCas : World Commit := { wPushed with
        targetHead := mode.pushCommit wPushed.reviewed,
        attemptTrace := [.observe, .applyNew] }
      have hCasStep : JointStep tcb b true wPushed wCas :=
        JointStep.casPushSuccess mode ⟨hWpAttM, hWpSrvM⟩
          ⟨by simp [wPushed, cP, hOp0], rfl, by simp [wPushed, cP, hRelF],
            by simp [wPushed, srvP, hSt1], rfl, by simp [wPushed, srvP, hWpGen, hGenEq]⟩
          hModeNotCt (by simp [wPushed, hWpTgt, hAtExp])
          (prePushCheck_spec igP emptyIg false true)
      have hInvCas := jointStep_preserves_inv hInvPushed hCasStep
      have hValidAfterCas : ValidConfirmedContainment tcb wCas.reviewed wCas.targetHead mode := by
        dsimp [wCas, wPushed]; rw [hWpRev]
        cases mode with
        | contained _ | replayed _ => cases hModeNotCt
        | fastForward _ => exact tcb.anc_refl _
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2, tcb.anc_refl m⟩
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd⟩ := finish_confirm_direct tcb b mode hInvCas
        hWpSrvM (by simp [wCas, wPushed, cP, hOp0]) (by simp [wCas, wPushed, cP, hRelF])
        (.inr ⟨rfl, rfl⟩) (by simp [wCas, wPushed, srvP, hSt1])
        (by simp [wCas, wPushed, srvP, hWpGen, hGenEq])
        (by simp [wCas, wPushed, srvP, hAu1])
        (by simp [wCas, wPushed, srvP, cP, hCtEq])
        hValidAfterCas (by simp [wCas, wPushed, srvP]; omega)
        (by simp [wCas, wPushed, hWpCs]; exact hConfCallRoom)
      exact ⟨wEnd, hpPs.append (.cons hSendPush (.cons hCasStep hpConf)),
        h3, h2, by simpa [wCas, wPushed, srvP] using hGenEnd, by simpa [wCas, wPushed, cP] using hAttEnd⟩
    · -- Already contained (`contained` or `replayed`): confirm directly on same generation!
      have hValidCt : ValidConfirmedContainment tcb w.reviewed w.targetHead mode := by
        rw [hAtExp]
        cases mode with
        | contained t => exact ⟨hModeVal, tcb.anc_refl t⟩
        | replayed t => exact ⟨hModeVal, tcb.anc_refl t⟩
        | fastForward _ | autoMerge _ _ =>
          simp [ContainmentMode.isContained] at hModeCt; rw [hCtB] at hModeCt; cases hModeCt
      exact finish_confirm_direct tcb b mode hInv hSrvMode hOp0 hRelF
        (.inl ⟨hAtt2, hPh1, hCtB⟩) hSt1 hGenEq hAu1 hCtEq hValidCt (by omega) hConfCallRoom
  · -- Phase pushing (`att = 3 ∧ srv.ph = 2`): either push already landed or CAS push lands now
    by_cases hAlready : tcb.Anc (mode.pushCommit w.reviewed) w.targetHead
    · have hValidAlready : ValidConfirmedContainment tcb w.reviewed w.targetHead mode := by
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ => exact hAlready
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2, hAlready⟩
      exact finish_confirm_direct tcb b mode hInv hSrvMode hOp0 hRelF
        (.inr ⟨hAtt3, hPh2⟩) hSt1 hGenEq hAu1 hCtEq hValidAlready (by omega) hConfCallRoom
    · have hAtExp : w.targetHead = mode.expectedTarget :=
        Classical.byContradiction fun hne => hNoRetire (.inr (.inl ⟨hPh2, hne, hAlready⟩))
      let wCas : World Commit := { w with
        targetHead := mode.pushCommit w.reviewed,
        attemptTrace := [.observe, .applyNew] }
      have hCasStep : JointStep tcb b true w wCas :=
        JointStep.casPushSuccess mode ⟨hAttMode, hSrvMode⟩
          ⟨hOp0, hAtt3, hRelF, hSt1, hPh2, hGenEq⟩ hNotCt hAtExp
          (prePushCheck_spec igP emptyIg false true)
      have hInvCas := jointStep_preserves_inv hInv hCasStep
      have hValidAfterCas : ValidConfirmedContainment tcb wCas.reviewed wCas.targetHead mode := by
        dsimp [wCas]
        cases mode with
        | contained _ | replayed _ => cases hNotCt
        | fastForward _ => exact tcb.anc_refl _
        | autoMerge _ m => exact ⟨hModeVal.1, hModeVal.2, tcb.anc_refl m⟩
      obtain ⟨wEnd, hpConf, h3, h2, hGenEnd, hAttEnd⟩ := finish_confirm_direct tcb b mode hInvCas
        hSrvMode hOp0 hRelF (.inr ⟨hAtt3, hPh2⟩) hSt1 hGenEq hAu1 hCtEq
        hValidAfterCas (by dsimp [wCas]; omega) hConfCallRoom
      exact ⟨wEnd, .cons hCasStep hpConf, h3, h2, hGenEnd, hAttEnd⟩

/-- From any invariant state with `op = 0`, `att ∈ {0, 4, 5}`, `passes = 0`,
`stagedPrepRef = none`, and headroom, a clean stable-window auto-merge cycle
completes to `srv.ph = 3 ∧ client.op = 2`. -/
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
  have ⟨hNotValid, _⟩ := hInv.openNotValid ⟨hOp0, hOpen⟩
  obtain ⟨_, hEncIc, _, _, _, _, _⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  obtain ⟨_, hEncSi, _, hGenLe, _, _, _, _⟩ := ServerIntegration.shape hInv.siInv.1
  have := ServerIntegration.enc_inj hEncSi; subst this
  simp only [siParams_gen] at hGenLe
  obtain ⟨m, hm⟩ := hConflictFree w.targetHead
  have hAncT := tcb.merge_anc_target w.targetHead w.reviewed m hm
  have hAncR := tcb.merge_anc_source w.targetHead w.reviewed m hm
  have hPassLt : w.client.passes < b.maxPasses := by have := b.hPasses; omega
  have hAttLt : w.client.attempts < b.maxAttempts := by omega
  have hCallsPos : 0 < b.maxCalls := by have := b.hCalls; omega
  let w0s : World Commit := { w with stagedPrepRef := some (w.targetHead, m) }
  have hS0 : JointStep tcb b true w w0s :=
    JointStep.stageAutoMergeRef w.targetHead m false ⟨hOp0, hOpen⟩ hNoStaged rfl
      ⟨by decide, hm, mergeTreeClassify_spec igP emptyIg false 0 (by decide) true false⟩
      ⟨hAncT, hAncR⟩
  let c1 : Ic := { w.client with
    att := 1, rel := false, attempts := w.client.attempts + 1,
    contained := false, autoMerge := true, mergeRef := 1, lastMoved := false }
  have hPrepStep : step IC (icParams b) (IntegrationClient.enc w0s.client)
      ⟨"prepare", [boolV false, boolV true, boolV false]⟩ = some (IntegrationClient.enc c1) := by
    rw [step_prepare]; simp [w0s, hOp0, hOpen, hAttLt, hPassLt, c1]
  let w1 : World Commit := { w0s with
    client := c1, attemptMode := some (.autoMerge w.targetHead m),
    attemptKey := w.attemptKey + 1,
    pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
    stagedPrepRef := none, pinnedRef := some (w.targetHead, m), carriedRef := none,
    attemptTrace := initAttemptTrace (.autoMerge w.targetHead m) }
  have hS1 : JointStep tcb b true w0s w1 :=
    @JointStep.commitPreparedAttempt _ tcb b w0s c1 (.autoMerge w.targetHead m) false rfl ⟨hAncT, hAncR⟩
      rfl ⟨by decide, hm⟩ hPrepStep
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
  have hNoRet2 : ¬ActiveNeedsRetire tcb w2 (.autoMerge w.targetHead m) := by
    intro hRet
    rcases hRet with ⟨_, hne⟩ | ⟨h2, _, _⟩ | ⟨_, hPin, _⟩
    · exact hne rfl
    · simp [w2, w2a, srv2] at h2
    · simp [w2, w2a, w1] at hPin
  obtain ⟨wEnd, hpCont, h3, h2, _, _⟩ := continue_same_generation tcb b (.autoMerge w.targetHead m) hInv2
    (by simp [w2, c2, c1, hOp0]) rfl rfl rfl rfl rfl rfl rfl rfl (.inl ⟨rfl, rfl⟩)
    hNoRet2 (by simp [w2, w2a, srv2]; omega) (by simp [w2, w2a, w1]; omega) (by simp [w2, w2a, w1]; omega)
  exact ⟨wEnd, .cons hS0 (.cons hS1 (.cons hS2a (.cons hS2b hpCont))), h3, h2⟩

/-- From any active (`claimed`/`pushing`) invariant state with `op = 0`,
`passes = 0`, and `srv.ph ≠ 3`:
- if the server already released (`srv.st = 3`), retires and starts a fresh attempt;
- if `client.rel = true` (`PendingReleaseRetire`), finishes releasing, retires, and completes;
- if `client.rel = false ∧ ActiveNeedsRetire`, stages a guard-authorized release, retires, and completes;
- if `client.rel = false ∧ ¬ActiveNeedsRetire`, continues the SAME generation directly (`PMQA-001`)! -/
private theorem complete_from_active_zero_pass {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) {wr : World Commit}
    (hInvR : JointInv tcb b wr)
    (hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m)
    (hOp : wr.client.op = 0)
    (hAtt23 : wr.client.att = 2 ∨ wr.client.att = 3)
    (hPass0 : wr.client.passes = 0)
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
  · -- Server already released (`srv.st = 3 ∧ srv.ph ≠ 3`): retire → restart → complete
    have hPassLt : (0 : Nat) < b.maxPasses := by have := b.hPasses; omega
    have hKeepTrue : (step IG igP (IntegrationClientGuards.enc emptyIg)
        ⟨"keepMergeOnRetire", [enumV 2]⟩).isSome = true :=
      (keepMergeOnRetire_iff igP emptyIg 2 (by decide)).mpr (.inl rfl)
    let cret : Ic := { wr.client with
      att := 4, rel := false, passes := 1, lastMoved := false,
      mergeRef := if wr.client.autoMerge && decide (wr.client.mergeRef = 1) && true then 2 else 0 }
    let wret : World Commit := { wr with
      client := cret, carriedRef := if cret.mergeRef = 2 then wr.pinnedRef else none,
      pinnedRef := none, pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩,
      releaseSlot := ⟨0, 0, 0, 0⟩, attemptTrace := [] }
    have hRet : JointStep tcb b true wr wret :=
      JointStep.retireAttempt 2 (by decide) ⟨hSt3, hNot3⟩ (by
        rw [hKeepTrue, step_retire]; simp [cret, hOp, hAtt23, hPass0, hPassLt])
    have hInvRet := jointStep_preserves_inv hInvR hRet
    let cret2 : Ic := { cret with passes := 0, refreshed := false, lastMoved := false }
    let wret2 : World Commit := { wret with client := cret2 }
    have hRestart2 : JointStep tcb b true wret wret2 :=
      JointStep.restartInvocation (by rw [step_newInvocation])
    have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
    obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF hOp
      (.inr (.inl rfl)) rfl hNoStaged hHA hHG (by dsimp [wret2, wret]; omega)
    exact ⟨wEnd, .cons hRet (.cons hRestart2 hp), h3, h2⟩
  · -- Server lease active (`srv.st = 1`): dispatch strictly on production guards!
    by_cases hRelOrRet : wr.client.rel = true ∨ ActiveNeedsRetire tcb wr mode
    · -- Either PendingReleaseRetire (rel = true) or ActiveNeedsRetire (target_moved / auto_merge_lost)
      obtain ⟨_, hEncSi, _, _, _, _, _, _⟩ := ServerIntegration.shape hInvR.siInv.1
      have := ServerIntegration.enc_inj hEncSi; subst this
      have hSiProps := hInvR.siInv.2 wr.srv rfl
      have hRevPos : wr.srv.rev ≠ 0 := by
        intro hz; have h0 := hSiProps.noneRev.mpr hz; omega
      have hRsCoh := hInvR.releaseSlotCoherent ⟨hOp, hAtt23⟩
      have hRelPrep : ∃ wRel, StableRecoveryPath tcb b wr wRel ∧ JointInv tcb b wRel ∧
          wRel.reviewed = wr.reviewed ∧ wRel.stagedPrepRef = none ∧ wRel.client.op = 0 ∧
          (wRel.client.att = 2 ∨ wRel.client.att = 3) ∧ wRel.client.rel = true ∧
          wRel.client.passes = 0 ∧ wRel.client.attempts = wr.client.attempts ∧
          wRel.srv = wr.srv ∧ wRel.attemptGen = wr.attemptGen ∧
          wRel.releaseSlot.status = 1 := by
        cases hRelB : wr.client.rel
        · have hWhy : ActiveNeedsRetire tcb wr mode := by
            rcases hRelOrRet with hT | hW
            · rw [hRelB] at hT; cases hT
            · exact hW
          have hRs03 := hRsCoh.1 hRelB
          have hCidLt : wr.releaseSlot.callId < b.maxCalls := by omega
          let cRel : Ic := { wr.client with rel := true }
          let rs1 : Ia := ⟨1, 2, 0, wr.releaseSlot.callId + 1⟩
          let wRel : World Commit := { wr with client := cRel, releaseSlot := rs1 }
          have hStg : JointStep tcb b true wr wRel :=
            JointStep.stageRelease mode hSrvM hWhy ⟨hSt1, hGenEq⟩
              (by rw [step_startRelease]; simp [cRel, hOp, hAtt23, hRelB])
              (by rw [step_stageCall]; simp [rs1, hRs03, hCidLt])
          exact ⟨wRel, .single hStg, jointStep_preserves_inv hInvR hStg, rfl, hNoStaged,
            hOp, hAtt23, rfl, hPass0, rfl, rfl, rfl, rfl⟩
        · exact ⟨wr, .nil wr, hInvR, rfl, hNoStaged, hOp, hAtt23, hRelB, hPass0, rfl, rfl, rfl,
            hRsCoh.2 ⟨hRelB, hSt1⟩⟩
      obtain ⟨wRel, hpRel, hInvRel, hRelRevEq, hRelNoSt, hRelOp, hRelAtt, hRelTrue, hRelPass,
        hRelAttempts, hRelSrvEq, hRelGenEq, hRelSlot1⟩ := hRelPrep
      let srvRel : It := ⟨3, wr.srv.gen, wr.srv.rev + 1, false,
        (if wr.srv.ph = 2 then 5 else 4), wr.srv.pu, wr.srv.ct, wr.srv.au, true⟩
      let rs2 : Ia := { wRel.releaseSlot with status := 2 }
      let wAfterRel : World Commit := { wRel with srv := srvRel, releaseSlot := rs2, attemptRev := srvRel.rev }
      have hSrvRelStep : step SI (siParams b) (ServerIntegration.enc wRel.srv)
          ⟨"release", [boolV true, natV wRel.attemptGen, natV wRel.attemptGen, boolV true,
            natV wRel.srv.rev, boolV true, boolV true, boolV false, boolV true]⟩ =
          some (ServerIntegration.enc srvRel) := by
        rw [hRelSrvEq, hRelGenEq, ServerIntegration.step_release]
        have hGenLe' : wr.attemptGen ≤ b.maxGen := by omega
        have hRevLe' : wr.srv.rev ≤ b.maxRev := by omega
        have hRev1 : wr.srv.rev + 1 ≤ b.maxRev := by omega
        simp [ServerIntegration.Owner, hSt1, hGenEq, hGenLe', hRevLe', hRev1, hRevPos, srvRel]
      have hSendRel : JointStep tcb b true wRel wAfterRel :=
        JointStep.sendReleaseOk ⟨hRelOp, hRelTrue⟩ hSrvRelStep
          (by rw [step_sendSucceeded]; simp [hRelSlot1, rs2])
      have hInvAfterRel := jointStep_preserves_inv hInvRel hSendRel
      have hPassLt : wRel.client.passes < b.maxPasses := by have := b.hPasses; omega
      have hKeepFalse : (step IG igP (IntegrationClientGuards.enc emptyIg)
          ⟨"keepMergeOnRetire", [enumV 1]⟩).isSome = false := by
        cases hk : (step IG igP (IntegrationClientGuards.enc emptyIg) ⟨"keepMergeOnRetire", [enumV 1]⟩).isSome
        · rfl
        · have := (keepMergeOnRetire_iff igP emptyIg 1 (by decide)).mp hk; omega
      let cRet : Ic := { wRel.client with
        att := 4, rel := false, passes := wRel.client.passes + 1,
        lastMoved := true, mergeRef := 0 }
      let wRet : World Commit := { wAfterRel with
        client := cRet, carriedRef := none, pinnedRef := none,
        pushingSlot := ⟨0, 0, 0, 0⟩, confirmSlot := ⟨0, 0, 0, 0⟩, releaseSlot := ⟨0, 0, 0, 0⟩,
        attemptTrace := [] }
      have hPhNot3 : srvRel.ph ≠ 3 := by dsimp [srvRel]; split <;> omega
      have hRet : JointStep tcb b true wAfterRel wRet :=
        JointStep.retireAttempt 1 (by decide) ⟨rfl, hPhNot3⟩ (by
          rw [hKeepFalse, step_retire]; simp [wAfterRel, cRet, hRelOp, hRelAtt, hPassLt])
      have hInvRet := jointStep_preserves_inv hInvAfterRel hRet
      let cRet2 : Ic := { cRet with passes := 0, refreshed := false, lastMoved := false }
      let wRet2 : World Commit := { wRet with client := cRet2 }
      have hRestart2 : JointStep tcb b true wRet wRet2 :=
        JointStep.restartInvocation (by rw [step_newInvocation])
      have hInvRet2 := jointStep_preserves_inv hInvRet hRestart2
      have hCF2 : ∀ t, ∃ m, tcb.mergeCommit t wRet2.reviewed = some m := by
        intro t; simpa [wRet2, wRet, wAfterRel, hRelRevEq] using hCF t
      obtain ⟨wEnd, hpEnd, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvRet2 hCF2
        hRelOp (.inr (.inl rfl)) rfl hRelNoSt (by simp [wRet2, cRet2, cRet, hRelAttempts, hHA])
        (by simp [wRet2, wRet, wAfterRel, srvRel, hHG])
        (by simp [wRet2, wRet, wAfterRel, srvRel]; omega)
      exact ⟨wEnd, hpRel.append (.cons hSendRel (.cons hRet (.cons hRestart2 hpEnd))), h3, h2⟩
    · -- No retirement guard fired: continue SAME generation directly without releasing!
      have hRelF : wr.client.rel = false := by
        cases hrb : wr.client.rel
        · rfl
        · exact False.elim (hRelOrRet (.inl hrb))
      have hNoRet : ¬ActiveNeedsRetire tcb wr mode := fun h => hRelOrRet (.inr h)
      obtain ⟨wEnd, hpCont, h3, h2, _, _⟩ := continue_same_generation tcb b mode hInvR
        hOp hRelF hSt1 hGenEq hAu1 hCtEq hAttM hSrvM hMCt hPhPair hNoRet
        (by omega) hHC.1 hHC.2.1
      exact ⟨wEnd, hpCont, h3, h2⟩

/-- Universal progress from ANY reachable crash or interruption cut `w`
restricted strictly to production-guarded `StableRecoveryPath` steps:
never executes a release unless `PendingReleaseRetire` or `ActiveNeedsRetire`
authorizes it, and continues the current generation directly whenever no
retirement guard fires (`PMQA-001`, `PMQA-002`). -/
theorem target_rewrite_progress_from_any_cut {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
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
    let w' : World Commit := { w with client := c', stagedPrepRef := none, pinnedRef := none, carriedRef := none }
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
      let w2 : World Commit := { w1 with client := c2, stagedPrepRef := none, pinnedRef := none, carriedRef := none }
      have hClean : JointStep tcb b true w1 w2 :=
        JointStep.cleanupDone (by rw [step_cleanupDone]; simp [w1, c1, c2])
      exact ⟨w2, .cons hRec (.single hClean), hPh3, rfl⟩
    · have hHA := hHeadAtt ⟨hOp, hPh3⟩
      have hHG := hHeadGen ⟨hOp, hPh3⟩
      have hHR := hHeadRev ⟨hOp, hPh3⟩
      have hHC := hHeadCalls ⟨hOp, hPh3⟩
      let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
      let wr0 : World Commit := { w with client := cr }
      have hRestart : JointStep tcb b true w wr0 :=
        JointStep.restartInvocation (by rw [step_newInvocation])
      have hInvR0 := jointStep_preserves_inv hInv hRestart
      obtain ⟨wr, hpClr, hNoStaged, hWrRev, _, hWrCli, hWrSrv, _, _, _, _, _, _, _, hWrPs, hWrCs, hWrRs⟩ :=
        clear_staged_ref tcb b wr0
      dsimp only [wr0] at hWrSrv hWrPs hWrCs hWrRs
      have hInvR := (jointPath_preserves_inv hInvR0 hpClr.toJointPath).1
      have hCF : ∀ t, ∃ m, tcb.mergeCommit t wr.reviewed = some m := by
        intro t; rw [hWrRev]; simpa [wr0, hRevEq] using hConflictFree t
      have hOpWr : wr.client.op = 0 := by rw [hWrCli]; exact hOp
      have hPassWr : wr.client.passes = 0 := by rw [hWrCli]
      have hAttWr : wr.client.att = w.client.att := by rw [hWrCli]
      have hAttemptsWr : wr.client.attempts = w.client.attempts := by rw [hWrCli]
      match hAtt : w.client.att, hAttLt with
      | 0, _ | 4, _ | 5, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_open_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr hNoStaged (by rw [hAttemptsWr]; exact hHA)
          (by rw [hWrSrv]; omega) (by rw [hWrSrv]; omega)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩
      | 1, _ =>
        have hPrepCoh := hInvR.preparedCoherent ⟨hOpWr, by rw [hAttWr]; exact hAtt⟩
        have hMrWr : wr.client.mergeRef < 3 := by rw [hWrCli]; exact hMrLt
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
            have hGen1 : wr.srv.gen + 1 ≤ b.maxGen := by rw [hWrSrv]; omega
            have hGenLe' : wr.srv.gen ≤ b.maxGen := by omega
            have hRev1 : wr.srv.rev + 1 ≤ b.maxRev := by rw [hWrSrv]; omega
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
            (by simp [wPer, wSrv, srvC]) (by simp [wPer, cP, hAttemptsWr, hHA])
            (by simp [wPer, wSrv, srvC, hWrSrv]; omega)
            (by simp [wPer, wSrv, srvC, hWrSrv]; omega)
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
            (by simp [wPer, hWrSrv]; exact hPh3) (by simp [wPer, cP, hAttemptsWr, hHA])
            (by simp [wPer, hWrSrv]; omega) (by simp [wPer, hWrSrv]; omega)
            (by simp [wPer, hPsId0, hCsId0, hRsId0]; have := b.hCalls; omega)
          exact ⟨wEnd,
            ((StableRecoveryPath.cons hRestart hpClr).append
              (.single hSPersist)).append hpEnd,
            h3, h2⟩
      | 2, _ | 3, _ =>
        obtain ⟨wEnd, hp, h3, h2⟩ := complete_from_active_zero_pass tcb b hInvR hCF hOpWr
          (by rw [hAttWr]; simp [hAtt]) hPassWr (by rw [hWrSrv]; exact hPh3)
          (by rw [hAttemptsWr]; exact hHA) (by rw [hWrSrv]; omega) (by rw [hWrSrv]; omega)
          (by rw [hWrPs, hWrCs, hWrRs]; exact hHC)
        exact ⟨wEnd, (StableRecoveryPath.cons hRestart hpClr).append hp, h3, h2⟩

/-- Direct `PMQA-001` theorem: from ANY reachable server-committed-claim cut
(`w.client.att = 1`, `w.srvClaimReceipt = some (w.attemptKey, w.srv.gen, r)`)
where the target has not moved and the pinned auto-merge ref (if any) is intact
(`¬ActiveNeedsRetire tcb w mode`), production recovery replays `attemptKey` via
`clientPersistClaim` and completes directly on the SAME generation (`wEnd.srv.gen = w.srv.gen`)
and SAME attempt (`wEnd.client.attempts = w.client.attempts`) with ZERO release. -/
theorem server_claim_cut_continues_same_generation {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} {r : Nat} {mode : ContainmentMode Commit}
    (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hOp0 : w.client.op = 0)
    (hAtt1 : w.client.att = 1)
    (hReceipt : w.srvClaimReceipt = some (w.attemptKey, w.srv.gen, r))
    (hSrvMode : w.srvMode = some mode)
    (hNoRetire : ¬ActiveNeedsRetire tcb w mode)
    (hRevRoom : w.srv.rev + 2 ≤ b.maxRev) :
    ∃ wEnd, StableRecoveryPath tcb b w wEnd ∧
      wEnd.srv.ph = 3 ∧ wEnd.client.op = 2 ∧
      wEnd.srv.gen = w.srv.gen ∧ wEnd.client.attempts = w.client.attempts ∧
      wEnd.stagedPrepRef = none ∧ wEnd.pinnedRef = none ∧ wEnd.carriedRef = none := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  obtain ⟨_, hEncIc, _, _, _, _, hMrLt⟩ := IntegrationClient.shape hInv.icInv.1
  have := IntegrationClient.enc_inj hEncIc; subst this
  let cr : Ic := { w.client with passes := 0, refreshed := false, lastMoved := false }
  let wr : World Commit := { w with client := cr }
  have hRestart : JointStep tcb b true w wr :=
    JointStep.restartInvocation (by rw [step_newInvocation])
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
    have hNoRetPer : ¬ActiveNeedsRetire tcb wPer m0 := by simpa [ActiveNeedsRetire, wPer, wr] using hNoRetire
    have hCallsPos : 0 < b.maxCalls := by have := b.hCalls; omega
    obtain ⟨wEnd, hpCont, h3, h2, hGenEnd, hAttEnd⟩ := continue_same_generation tcb b m0 hInvPer
      (by simp [wPer, cP, cr, hOp0]) rfl hSt1 hGenEq hAu1 hCtEq hAttM hSrvM hMCt hPhPair hNoRetPer
      (by simp [wPer, wr, hRevRoom]) (by simp [wPer, wr, hPsId0]; omega) (by simp [wPer, wr, hCsId0]; omega)
    have hpFull : StableRecoveryPath tcb b w wEnd := .cons hRestart (.cons hSPersist hpCont)
    have hInvEnd := (jointPath_preserves_inv hInv hpFull.toJointPath).1
    obtain ⟨hStg, hPin, hCar, _⟩ := hInvEnd.cleanedNoRefs h2
    exact ⟨wEnd, hpFull, h3, h2, by simpa [wPer, wr] using hGenEnd, by simpa [wPer, cP, cr] using hAttEnd,
      hStg, hPin, hCar⟩

/-! ## Semantic Bridges to `GroupPushRecovery` and `InFlightPush` (`PMQA-003`) -/

def toGroupPushSnapshot {Commit : Type} (w : World Commit) : GroupPushRecovery.Snapshot where
  phase := if w.srv.ph = 3 then .integrated else if w.srv.ph = 2 then .pushing else .reserved
  targetAdvanced := decide (w.srv.ph = 3)
  online := true
  call := if w.client.op = 0 then .prepared else .received
  doneA := false
  doneB := false

theorem confirmed_world_refines_group_push_recovery {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    (∃ t mode, w.confirmedTarget = some t ∧ w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧ tcb.Anc t w.targetHead) ∧
    (w.srv.st = 3 ∧ w.srv.ob = true) ∧
    (∃ sRec, GroupPushRecovery.record .integrated = some sRec ∧
      lookup "status" sRec = some (enumV w.srv.st) ∧
      lookup "phase" sRec = some (enumV w.srv.ph) ∧
      lookup "obs" sRec = some (boolV w.srv.ob)) ∧
    (∃ sDone,
      (if w.client.op = 0 then
        ((GroupPushRecovery.next (toGroupPushSnapshot w) .replay).bind
          (fun s1 => (GroupPushRecovery.next s1 .finishA).bind
            (fun s2 => GroupPushRecovery.next s2 .finishB)))
       else
        ((GroupPushRecovery.next (toGroupPushSnapshot w) .finishA).bind
          (fun s1 => GroupPushRecovery.next s1 .finishB))) = some sDone ∧
      sDone.phase = .integrated ∧ sDone.targetAdvanced = true ∧
      sDone.doneA = true ∧ sDone.doneB = true) := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _, _⟩ := hInv.integratedVerified hInt
  rw [hRevEq] at hv
  have hSiProps := hInv.siInv.2 w.srv rfl
  have hSt3 : w.srv.st = 3 := hSiProps.releasedPhase.2 (.inl hInt)
  have hOb : w.srv.ob = true := hSiProps.integratedObs hInt
  refine ⟨⟨t, mode, ht, hm, hv, ha⟩, ⟨hSt3, hOb⟩, ?_, ?_⟩
  · rw [hSt3, hInt, hOb]
    have hRec : ∃ sRec, GroupPushRecovery.record .integrated = some sRec ∧
        lookup "status" sRec = some (enumV 3) ∧
        lookup "phase" sRec = some (enumV 3) ∧
        lookup "obs" sRec = some (boolV true) := by
      cases hr : GroupPushRecovery.record .integrated with
      | none => exact absurd hr (by decide +kernel)
      | some sRec =>
        refine ⟨sRec, rfl, ?_, ?_, ?_⟩
        · have : (GroupPushRecovery.record .integrated).bind (lookup "status") = some (enumV 3) := by decide +kernel
          simpa [hr] using this
        · have : (GroupPushRecovery.record .integrated).bind (lookup "phase") = some (enumV 3) := by decide +kernel
          simpa [hr] using this
        · have : (GroupPushRecovery.record .integrated).bind (lookup "obs") = some (boolV true) := by decide +kernel
          simpa [hr] using this
    exact hRec
  · by_cases hop : w.client.op = 0
    · have hSnap : toGroupPushSnapshot w = ⟨.integrated, true, true, .prepared, false, false⟩ := by
        simp [toGroupPushSnapshot, hInt, hop]
      simp only [hop, ↓reduceIte, hSnap]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩
    · have hSnap : toGroupPushSnapshot w = ⟨.integrated, true, true, .received, false, false⟩ := by
        simp [toGroupPushSnapshot, hInt, hop]
      simp only [hop, ↓reduceIte, hSnap]
      exact ⟨⟨.integrated, true, true, .received, true, true⟩, by decide +kernel, rfl, rfl, rfl, rfl⟩

/-- Path-projected semantic bridge to `InFlightPush` (`PMQA-003`):
for ANY reachable confirmed world `w` (`w.srv.ph = 3`), the ACTUAL attempt
trace `w.attemptTrace` accumulated by `hReach` satisfies the exact trichotomy:
1. **Normalized patch replay (`mode = .replayed t0`):** explicitly separated
   from `InFlightPush` — `w.attemptTrace = []` (zero `.applyOld`/`.applyNew`),
   `w.srv.ct = true`, `tcb.replayVerified reviewed t0`, `tcb.Anc t0 w.targetHead`.
2. **Commit-level contained (`mode = .contained t0`):** `w.attemptTrace =
   [.applyOld, .observe, .confirm]` (exact predecessor-push order) with
   `InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some true`
   and `tcb.Anc reviewed w.targetHead`.
3. **Pushed (`mode = .fastForward _` or `.autoMerge _ _`):** `w.attemptTrace`
   is either `[.observe, .applyNew, .confirm]` (client CAS push landed; settling
   predecessor yields `confirmedMode = some false`) or
   `[.observe, .applyOld, .applyNew, .confirm]` (external/predecessor push
   landed during `pushing`; `confirmedMode = some false`), with
   `tcb.Anc (mode.pushCommit reviewed) w.targetHead`. -/
theorem confirmed_world_matches_inflight_push {Commit : Type}
    (tcb : ExternalTCB Commit) (b : Bounds) (reviewed t0 : Commit) (budget : Nat)
    {w : World Commit} (hReach : JointPath tcb b (initialWorld reviewed t0 budget) w)
    (hInt : w.srv.ph = 3) :
    ∃ t mode,
      w.confirmedTarget = some t ∧
      w.confirmedMode = some mode ∧
      ValidConfirmedContainment tcb reviewed t mode ∧
      tcb.Anc t w.targetHead ∧
      match mode with
      | .replayed tExp =>
          w.attemptTrace = [] ∧ w.srv.ct = true ∧
          tcb.replayVerified reviewed tExp ∧ tcb.Anc tExp w.targetHead
      | .contained _ =>
          w.attemptTrace = [.applyOld, .observe, .confirm] ∧
          InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some true ∧
          tcb.Anc reviewed w.targetHead
      | .fastForward _ | .autoMerge _ _ =>
          ((w.attemptTrace = [.observe, .applyNew, .confirm] ∧
            InFlightPush.confirmedMode (InFlightPush.replay (w.attemptTrace ++ [.applyOld])) = some false) ∨
           (w.attemptTrace = [.observe, .applyOld, .applyNew, .confirm] ∧
            InFlightPush.confirmedMode (InFlightPush.replay w.attemptTrace) = some false)) ∧
          tcb.Anc (mode.pushCommit reviewed) w.targetHead := by
  obtain ⟨hInv, _⟩ := jointPath_preserves_inv (initialWorld_inv tcb b reviewed t0 budget) hReach
  have hRevEq : w.reviewed = reviewed := jointPath_preserves_reviewed hReach
  obtain ⟨t, mode, ht, hm, hv, ha, _, hTr⟩ := hInv.integratedVerified hInt
  rw [hRevEq] at hv
  refine ⟨t, mode, ht, hm, hv, ha, ?_⟩
  cases mode with
  | replayed tExp =>
    exact ⟨hTr.1, hTr.2, hv.1, tcb.anc_trans hv.2 ha⟩
  | contained tExp =>
    have hEq : w.attemptTrace = [.applyOld, .observe, .confirm] := hTr
    refine ⟨hEq, ?_, tcb.anc_trans hv.1 (tcb.anc_trans hv.2 ha)⟩
    rw [hEq]; decide +kernel
  | fastForward tExp =>
    refine ⟨?_, tcb.anc_trans hv ha⟩
    rcases hTr with h1 | h2
    · left; refine ⟨h1, ?_⟩; rw [h1]; decide +kernel
    · right; refine ⟨h2, ?_⟩; rw [h2]; decide +kernel
  | autoMerge tExp m =>
    refine ⟨?_, tcb.anc_trans hv.2.2 ha⟩
    rcases hTr with h1 | h2
    · left; refine ⟨h1, ?_⟩; rw [h1]; decide +kernel
    · right; refine ⟨h2, ?_⟩; rw [h2]; decide +kernel

end KanderFormal.Proofs.TargetRewriteProgress

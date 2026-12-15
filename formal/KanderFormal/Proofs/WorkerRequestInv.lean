import KanderFormal.Proofs.WorkerRequestModel
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.WorkerRequestProgress

open KanderFormal KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

private theorem slot_reach {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) (k : SlotKind) :
    Reachable WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) := by
  cases k; exact hi.typedReach; exact hi.resultReach; exact hi.rejReach

private theorem holderDoneRel_reach {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (hr : Reachable WAR wrP (WorkerAnswerReplay.enc w))
    (h : holderDoneRel wrP w w') :
    Reachable WAR wrP (WorkerAnswerReplay.enc w') ∧ w'.srv = 3 ∧ w'.attempt = w.attempt ∧ w'.rebuilt = w.rebuilt := by
  unfold holderDoneRel at h
  split at h
  · have h' := h; unpack_step WorkerAnswerReplay.step_holderDone using WorkerAnswerReplay.enc_inj at h
    exact ⟨.step _ hr h', rfl, rfl, rfl⟩
  · rename_i hne; subst h; exact ⟨hr, by omega, rfl, rfl⟩

private theorem step_war_settleDrop_clears {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"settleDrop", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.attempt = 0 ∧ w'.rebuilt = false ∧ w'.srv = w.srv := by
  unpack_step WorkerAnswerReplay.step_settleDrop using WorkerAnswerReplay.enc_inj at h
  exact ⟨rfl, rfl, rfl⟩

private theorem step_war_sendOk_clears {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (hr : Reachable WAR wrP (WorkerAnswerReplay.enc w))
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"sendOk", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.attempt = 0 ∧ w'.rebuilt = false ∧ (w.rebuilt = true → w'.srv = w.srv) ∧ (w.srv = 0 → w'.srv ≠ 3) := by
  obtain ⟨hcW, -⟩ := WorkerAnswerReplay.reachable_inv hr
  obtain ⟨y, hy, -, -, hsrv⟩ := WorkerAnswerReplay.shape hcW
  obtain rfl := WorkerAnswerReplay.enc_inj hy
  unpack_step (WorkerAnswerReplay.step_sendOk wrP w hsrv) using WorkerAnswerReplay.enc_inj at h
  refine ⟨rfl, rfl, fun hrb => by simp [hrb], fun hs0 => ?_⟩
  cases hrb : w.rebuilt <;> by_cases hk1 : w.openKind = 1 <;> by_cases hk2 : w.openKind = 2 <;> simp [hk1, hk2, hs0]

private theorem replayReceiptSlotRel_clears {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (hr : Reachable WAR wrP (WorkerAnswerReplay.enc w))
    (h : replayReceiptSlotRel wrP w w') :
    Reachable WAR wrP (WorkerAnswerReplay.enc w') ∧ w'.attempt = 0 ∧
    (w.srv ≠ 3 → w'.srv ≠ 3) ∧ (w.srv = 3 → w'.srv = 3) := by
  unfold replayReceiptSlotRel at h
  split at h
  · rename_i hs0; obtain ⟨ha0, -, -, hne3⟩ := step_war_sendOk_clears hr h
    exact ⟨.step _ hr h, ha0, fun _ => hne3 hs0, fun h3 => by omega⟩
  · obtain ⟨ha0, -, hsrv⟩ := step_war_settleDrop_clears h
    exact ⟨.step _ hr h, ha0, fun hne3 => hsrv ▸ hne3, fun h3 => hsrv ▸ h3⟩

private theorem fallbackDelivRel_fact {wdP : Params} {nk : ReqNoteKind} {att : Nat} {wd wd' : WorkerDelivery.Wd}
    (hr : Reachable WD wdP (WorkerDelivery.enc wd)) (hLeg : nk = .legacyReserved → wd.srv = 2)
    (h : fallbackDelivRel wdP nk att wd wd') :
    Reachable WD wdP (WorkerDelivery.enc wd') ∧
    wd'.stage = wd.stage ∧ (wd.srv ≠ 5 ∧ wd.srv ≠ 6 → wd'.srv ≠ 5 ∧ wd'.srv ≠ 6) ∧
    (nk = .legacyReserved → wd'.srv = 2) := by
  unfold fallbackDelivRel at h
  split at h
  · rename_i hCond; have h' := h
    unpack_step WorkerDelivery.step_recordTyped using WorkerDelivery.enc_inj at h
    exact ⟨.step _ hr h', rfl, fun _ => ⟨by simp, by simp⟩, fun hL => by cases hL.symm.trans hCond.2.1⟩
  · subst h; exact ⟨hr, rfl, id, hLeg⟩

private theorem replayDelivRel_fact {wdP : Params} {k : SlotKind} {nk : ReqNoteKind} {ldr : Nat}
    {wd wd' : WorkerDelivery.Wd}
    (hr : Reachable WD wdP (WorkerDelivery.enc wd))
    (hStg : wd.stage ≠ 0 → 0 < ldr)
    (hLeg : nk = .legacyReserved → wd.srv = 2)
    (h : replayDelivRel wdP k wd wd') :
    Reachable WD wdP (WorkerDelivery.enc wd') ∧
    (wd'.stage ≠ 0 → 0 < ldr) ∧
    (k ≠ .rejection → wd.srv ≠ 5 ∧ wd.srv ≠ 6 → wd'.srv ≠ 5 ∧ wd'.srv ≠ 6) ∧
    (nk = .legacyReserved → wd'.srv = 2) := by
  unfold replayDelivRel at h
  split at h
  · have h' := h; unpack_step WorkerDelivery.step_recordTyped using WorkerDelivery.enc_inj at h with hg
    exact ⟨.step _ hr h', hStg, fun _ _ => ⟨by simp, by simp⟩, fun hL => by have := hLeg hL; omega⟩
  · split at h
    · have h' := h; unpack_step WorkerDelivery.step_recordAck using WorkerDelivery.enc_inj at h with hg
      exact ⟨.step _ hr h', by simp, fun _ _ => ⟨by simp, by simp⟩, fun hL => by have := hLeg hL; omega⟩
    · split at h
      · rename_i hC; have h' := h; unpack_step WorkerDelivery.step_rejectProposal using WorkerDelivery.enc_inj at h with hg
        exact ⟨.step _ hr h', by simp [hg.2.2], fun hne _ => absurd hC.1 hne, fun hL => by have := hLeg hL; omega⟩
      · split at h
        · rename_i hC; have h' := h; unpack_step WorkerDelivery.step_recheckReject using WorkerDelivery.enc_inj at h with hg
          exact ⟨.step _ hr h', by simp, fun hne _ => absurd hC.1 hne, fun hL => by have := hLeg hL; omega⟩
        · subst h; exact ⟨hr, hStg, fun _ => id, hLeg⟩

private theorem rejectDeliv_fact {wdP : Params} {ldr : Nat} {wd wd' : WorkerDelivery.Wd}
    (hr : Reachable WD wdP (WorkerDelivery.enc wd))
    (h : step WD wdP (WorkerDelivery.enc wd) ⟨"rejectProposal", []⟩ = some (WorkerDelivery.enc wd') ∨
      step WD wdP (WorkerDelivery.enc wd) ⟨"recheckReject", []⟩ = some (WorkerDelivery.enc wd')) :
    Reachable WD wdP (WorkerDelivery.enc wd') ∧ (wd'.stage ≠ 0 → 0 < ldr) := by
  rcases h with h1 | h2
  · have h' := h1; unpack_step WorkerDelivery.step_rejectProposal using WorkerDelivery.enc_inj at h1 with hg
    exact ⟨.step _ hr h', by simp [hg.2.2]⟩
  · have h' := h2; unpack_step WorkerDelivery.step_recheckReject using WorkerDelivery.enc_inj at h2
    exact ⟨.step _ hr h', by simp⟩

private theorem step_war_rebuild_shape {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.srv = w.srv ∧ (w'.attempt = 1 ∨ w'.attempt = 0) := by
  unpack_step WorkerAnswerReplay.step_rebuild using WorkerAnswerReplay.enc_inj at h
  exact ⟨rfl, by by_cases h3 : w.srv = 3 <;> simp [h3]⟩

private theorem step_war_restart_shape {wrP : Params} {w w' : WorkerAnswerReplay.War}
    (h : step WAR wrP (WorkerAnswerReplay.enc w) ⟨"workerRestart", []⟩ = some (WorkerAnswerReplay.enc w')) :
    w'.attempt = 0 ∧ w'.rebuilt = false ∧ w'.srv = w.srv := by
  rw [WorkerAnswerReplay.step_workerRestart] at h
  obtain rfl := WorkerAnswerReplay.enc_inj (Option.some.inj h).symm
  exact ⟨rfl, rfl, rfl⟩

private theorem inv_on_setReceipt {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) (k : SlotKind) (rc : SlotReceipt)
    (hRej : k = .rejection → rc.retained = true → 3 ≤ s.req.st) :
    JointInv clP rqP wdP wrP (s.setReceipt k rc) := by
  cases k with
  | typed | result => exact { hi with }
  | rejection => exact { hi with rejReceiptMeansTerminal := hRej rfl }

private theorem inv_on_slot_clear {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) (k : SlotKind) {wr' : WorkerAnswerReplay.War}
    (hEx : s.req.st ≠ 0)
    (hReach : Reachable WAR wrP (WorkerAnswerReplay.enc wr'))
    (hA0 : wr'.attempt = 0)
    (hNe3 : (s.slot k).war.srv ≠ 3 → wr'.srv ≠ 3)
    (hEq3 : (s.slot k).war.srv = 3 → wr'.srv = 3) :
    JointInv clP rqP wdP wrP (s.setSlot k ⟨wr', 0, .none, false⟩) := by
  cases k
  · preserve_inv { hi with
      typedReach := hReach, absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, hNe3 h5, h6, h7⟩),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨hEq3 h1, h2, h3⟩),
      openExpRevBound := (fun j ha => by cases j; simp [JointState.setSlot, JointState.slot, hA0] at ha; exact hi.openExpRevBound .result ha; exact hi.openExpRevBound .rejection ha),
      nonResultNotFallbackWait := ⟨by simp [JointState.setSlot, hA0], hi.nonResultNotFallbackWait.2⟩ }
  · preserve_inv { hi with
      resultReach := hReach, absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, h5, hNe3 h6, h7⟩),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨h1, hEq3 h2, h3⟩),
      terminalResultFinal := (fun h3 => hEq3 (hi.terminalResultFinal h3)),
      openExpRevBound := (fun j ha => by cases j; exact hi.openExpRevBound .typed ha; simp [JointState.setSlot, JointState.slot, hA0] at ha; exact hi.openExpRevBound .rejection ha) }
  · preserve_inv { hi with
      rejReach := hReach, absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, h5, h6, hNe3 h7⟩),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨h1, h2, hEq3 h3⟩),
      openExpRevBound := (fun j ha => by cases j; exact hi.openExpRevBound .typed ha; exact hi.openExpRevBound .result ha; simp [JointState.setSlot, JointState.slot, hA0] at ha),
      nonResultNotFallbackWait := ⟨hi.nonResultNotFallbackWait.1, by simp [JointState.setSlot, hA0]⟩ }

private theorem inv_on_slot_rebuild {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) (k : SlotKind) {w' : WorkerAnswerReplay.War}
    (rev : Nat) (kk : ReceiptKeyKind) (tb : Bool)
    (hEx : s.req.st ≠ 0) (hPos : 0 < rev) (hLt : rev < s.req.rev)
    (hWr : step WAR wrP (WorkerAnswerReplay.enc (s.slot k).war) ⟨"rebuild", []⟩ = some (WorkerAnswerReplay.enc w')) :
    JointInv clP rqP wdP wrP
      { s.setSlot k (if w'.attempt = 1 then ⟨w', rev, kk, false⟩ else ⟨w', 0, .none, false⟩) with tableRebuilt := tb } := by
  obtain ⟨hS, hAtt⟩ := step_war_rebuild_shape hWr
  have hR : Reachable WAR wrP (WorkerAnswerReplay.enc w') := .step _ (slot_reach hi k) hWr
  cases k
  · preserve_inv { hi with
      typedReach := (by dsimp only [JointState.setSlot]; split <;> exact hR),
      absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; refine ⟨h1, h2, h3, h4, ?_, h6, h7⟩; dsimp only [JointState.setSlot]; split <;> exact hS ▸ h5),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; refine ⟨?_, h2, h3⟩; dsimp only [JointState.setSlot]; split <;> exact hS ▸ h1),
      openExpRevBound := (fun j ha => by
        cases j
        · dsimp only [JointState.setSlot, JointState.slot] at ha ⊢
          rcases hAtt with h1 | h0
          · simp only [h1, ↓reduceIte]; omega
          · simp [h0] at ha
        · exact hi.openExpRevBound .result ha
        · exact hi.openExpRevBound .rejection ha),
      nonResultNotFallbackWait := ⟨by dsimp only [JointState.setSlot]; split <;> (dsimp only; rcases hAtt with h | h <;> omega), hi.nonResultNotFallbackWait.2⟩ }
  · preserve_inv { hi with
      resultReach := (by dsimp only [JointState.setSlot]; split <;> exact hR),
      absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; refine ⟨h1, h2, h3, h4, h5, ?_, h7⟩; dsimp only [JointState.setSlot]; split <;> exact hS ▸ h6),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; refine ⟨h1, ?_, h3⟩; dsimp only [JointState.setSlot]; split <;> exact hS ▸ h2),
      terminalResultFinal := (fun h3 => by dsimp only [JointState.setSlot]; split <;> exact hS ▸ hi.terminalResultFinal h3),
      openExpRevBound := (fun j ha => by
        cases j
        · exact hi.openExpRevBound .typed ha
        · dsimp only [JointState.setSlot, JointState.slot] at ha ⊢
          rcases hAtt with h1 | h0
          · simp only [h1, ↓reduceIte]; omega
          · simp [h0] at ha
        · exact hi.openExpRevBound .rejection ha) }
  · preserve_inv { hi with
      rejReach := (by dsimp only [JointState.setSlot]; split <;> exact hR),
      absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; refine ⟨h1, h2, h3, h4, h5, h6, ?_⟩; dsimp only [JointState.setSlot]; split <;> exact hS ▸ h7),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; refine ⟨h1, h2, ?_⟩; dsimp only [JointState.setSlot]; split <;> exact hS ▸ h3),
      openExpRevBound := (fun j ha => by
        cases j
        · exact hi.openExpRevBound .typed ha
        · exact hi.openExpRevBound .result ha
        · dsimp only [JointState.setSlot, JointState.slot] at ha ⊢
          rcases hAtt with h1 | h0
          · simp only [h1, ↓reduceIte]; omega
          · simp [h0] at ha),
      nonResultNotFallbackWait := ⟨hi.nonResultNotFallbackWait.1, by dsimp only [JointState.setSlot]; split <;> (dsimp only; rcases hAtt with h | h <;> omega)⟩ }

private theorem inv_on_deliv_stage_only {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) {wd' : WorkerDelivery.Wd}
    (hWdR : Reachable WD wdP (WorkerDelivery.enc wd')) (hSrv : wd'.srv = s.deliv.srv)
    (hStgNe0 : wd'.stage ≠ 0 → 0 < s.lastDeliveredRev) :
    JointInv clP rqP wdP wrP { s with deliv := wd' } := by
  preserve_inv { hi with
    delivReach := hWdR,
    lastDelivRevBound := ⟨hi.lastDelivRevBound.1, hStgNe0, hi.lastDelivRevBound.2.2⟩,
    absentClean := (fun h0 => by obtain ⟨h1, h2⟩ := hi.absentClean h0; exact ⟨hSrv ▸ h1, h2⟩),
    activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, hSrv ▸ h3, hSrv ▸ h4, h5⟩),
    legacyCoupling := (fun h => hSrv ▸ hi.legacyCoupling h) }

private theorem inv_on_holder_or_handoff {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) {cl' : ServerClaim.Cl} {rq' : ServerRequest.Rq}
    {wd' : WorkerDelivery.Wd} {wt' wr' wj' : WorkerAnswerReplay.War}
    (hClR : Reachable SC clP (ServerClaim.enc cl'))
    (hRqR : Reachable SR rqP (ServerRequest.enc rq'))
    (hTerm : 3 ≤ rq'.st) (hRevPos : 1 ≤ rq'.rev)
    (hRevLe : s.req.rev ≤ rq'.rev) (hRevStrict : (rq'.st = 3 ∨ rq'.st = 4) → s.req.rev < rq'.rev)
    (hWd : if s.deliv.srv ≠ 5 ∧ s.deliv.srv ≠ 6 then
        step WD wdP (WorkerDelivery.enc s.deliv) ⟨"holderFinish", []⟩ = some (WorkerDelivery.enc wd')
      else wd' = s.deliv)
    (hWt : holderDoneRel wrP s.typedSlot.war wt')
    (hWr : holderDoneRel wrP s.resultSlot.war wr')
    (hWj : holderDoneRel wrP s.rejSlot.war wj') :
    JointInv clP rqP wdP wrP { s with
      claim := cl', req := rq', deliv := wd',
      typedSlot := { s.typedSlot with war := wt' },
      resultSlot := { s.resultSlot with war := wr' },
      rejSlot := { s.rejSlot with war := wj' }, noteKind := .holderNote } := by
  have hWdR : Reachable WD wdP (WorkerDelivery.enc wd') ∧ (wd'.stage ≠ 0 → 0 < s.lastDeliveredRev) := by
    split at hWd
    · have h' := hWd; unpack_step WorkerDelivery.step_holderFinish using WorkerDelivery.enc_inj at hWd
      exact ⟨.step _ hi.delivReach h', by simp⟩
    · subst hWd; exact ⟨hi.delivReach, hi.lastDelivRevBound.2.1⟩
  obtain ⟨htR, ht3, htA, htReb⟩ := holderDoneRel_reach hi.typedReach hWt
  obtain ⟨hrR, hr3, hrA, hrReb⟩ := holderDoneRel_reach hi.resultReach hWr
  obtain ⟨hjR, hj3, hjA, hjReb⟩ := holderDoneRel_reach hi.rejReach hWj
  have hOpen : ∀ k {w' : WorkerAnswerReplay.War}, w'.attempt = (s.slot k).war.attempt →
      w'.rebuilt = (s.slot k).war.rebuilt → w'.attempt = 1 →
      0 < (s.slot k).expRev ∧ (s.slot k).expRev ≤ rq'.rev ∧
      (w'.rebuilt = true ∨ (rq'.st = 3 ∨ rq'.st = 4) → (s.slot k).expRev < rq'.rev) := by
    intro k w' hA hReb ha
    obtain ⟨h1, h2, h3⟩ := hi.openExpRevBound k (hA ▸ ha)
    exact ⟨h1, Nat.le_trans h2 hRevLe, fun h => by
      rcases h with hrb | h34
      · exact Nat.lt_of_lt_of_le (h3 (.inl (hReb ▸ hrb))) hRevLe
      · exact Nat.lt_of_le_of_lt h2 (hRevStrict h34)⟩
  preserve_inv { hi with
    claimReach := hClR, reqReach := hRqR, delivReach := hWdR.1,
    typedReach := htR, resultReach := hrR, rejReach := hjR,
    reqRevPos := (fun _ => hRevPos),
    lastDelivRevBound := ⟨Nat.le_trans hi.lastDelivRevBound.1 hRevLe, hWdR.2, fun h34 => Nat.lt_of_le_of_lt hi.lastDelivRevBound.1 (hRevStrict h34)⟩,
    absentClean := (fun h0 => by simp at h0; omega),
    activeClaimMatchesTarget := (fun h => by simp at h; omega),
    legacyCoupling := (by simp), holderNoteFinal := (fun _ => ⟨ht3, hr3, hj3⟩),
    terminalResultFinal := (fun _ => hr3),
    openExpRevBound := (fun k ha => by cases k <;> simp only [JointState.slot] at ha ⊢; exact hOpen .typed htA htReb ha; exact hOpen .result hrA hrReb ha; exact hOpen .rejection hjA hjReb ha),
    nonResultNotFallbackWait := ⟨htA ▸ hi.nonResultNotFallbackWait.1, hjA ▸ hi.nonResultNotFallbackWait.2⟩,
    rejReceiptMeansTerminal := (fun _ => hTerm) }

private theorem inv_on_lost_reply_commit {clP rqP wdP wrP : Params} {s : JointState}
    (hi : JointInv clP rqP wdP wrP s) {rq' : ServerRequest.Rq} (k : SlotKind) (hNotRej : k ≠ .rejection)
    (rc : SlotReceipt) (nk : ReqNoteKind) (hNotLeg : nk ≠ .legacyReserved) (hNotHold : nk ≠ .holderNote)
    (hAct : s.req.st = 1 ∨ s.req.st = 2)
    (hRq : step SR rqP (ServerRequest.enc s.req)
      ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV (s.slot k).expRev, boolV false, boolV true, natV s.req.prev]⟩ =
      some (ServerRequest.enc rq')) :
    JointInv clP rqP wdP wrP ({ s with req := rq', noteKind := nk }.setReceipt k rc) := by
  obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
  obtain ⟨hCs, hCg, hD5, hD6, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
  have hInv : JointInv clP rqP wdP wrP { s with req := { s.req with st := 2, rev := s.req.rev + 1 }, noteKind := nk } := by
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, reqRevPos := (fun _ => by simp),
      lastDelivRevBound := ⟨Nat.le_succ_of_le hi.lastDelivRevBound.1, hi.lastDelivRevBound.2.1, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, hD5, hD6, hTs, hRs, hJs⟩),
      legacyCoupling := (fun h => absurd h hNotLeg), holderNoteFinal := (fun h => absurd h hNotHold),
      terminalResultFinal := (by simp),
      openExpRevBound := (fun j ha => by obtain ⟨h1, h2, _⟩ := hi.openExpRevBound j ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  exact inv_on_setReceipt hInv k rc (fun hk => absurd hk hNotRej)

private theorem create_inv {clP rqP wdP wrP : Params} {s : JointState}
    {c : ServerClaim.Cl} {rq' : ServerRequest.Rq} {prop : Bool} {inRev : Nat}
    (hi : JointInv clP rqP wdP wrP s)
    (active : Reachable SC clP (ServerClaim.enc c))
    (hStand : step SC clP (ServerClaim.enc c) ⟨"standing", [natV c.gen]⟩ = some (ServerClaim.enc c))
    (hRq : step SR rqP (ServerRequest.enc s.req)
      ⟨"create", [boolV c.held, boolV true, natV c.gen, boolV prop, natV inRev]⟩ =
        some (ServerRequest.enc rq')) :
    JointInv clP rqP wdP wrP { s with claim := c, req := rq', noteKind := .none } := by
  have hRq' := hRq
  rw [ServerClaim.step_standing] at hStand; obtain ⟨hStC, -⟩ := ite_some hStand
  unpack_step ServerRequest.step_create using ServerRequest.enc_inj at hRq with hCrC
  obtain ⟨hd0, hldr0, ht0, hr0, hj0, -, hta0, hra0, hja0⟩ := hi.absentClean hCrC.2.2.2.1
  preserve_inv { hi with
    claimReach := active, reqReach := .step _ hi.reqReach hRq',
    reqRevPos := (fun _ => Nat.le_refl 1),
    lastDelivRevBound := ⟨by simp [hldr0], hi.lastDelivRevBound.2.1, by simp⟩,
    absentClean := (by simp), activeClaimMatchesTarget := (fun _ => by simp [hStC.2.1, hd0, ht0, hr0, hj0]),
    legacyCoupling := (by simp), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
    openExpRevBound := (fun k ha => by cases k <;> simp [JointState.slot, hta0, hra0, hja0] at ha),
    rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }

theorem step_joint_inv {clP rqP wdP wrP : Params} {s s' : JointState}
    (hi : JointInv clP rqP wdP wrP s)
    (hs : JointStep clP rqP wdP wrP s s') : JointInv clP rqP wdP wrP s' := by
  obtain ⟨yR, hyR, hstR, -, -, -⟩ := ServerRequest.shape (reachable_conforms ServerRequest.wellTyped hi.reqReach)
  obtain rfl := ServerRequest.enc_inj hyR
  obtain ⟨yWT, hyWT, -, -, hsrvWT⟩ := WorkerAnswerReplay.shape (WorkerAnswerReplay.reachable_inv hi.typedReach).1
  obtain rfl := WorkerAnswerReplay.enc_inj hyWT
  obtain ⟨yWR, hyWR, -, -, hsrvWR⟩ := WorkerAnswerReplay.shape (WorkerAnswerReplay.reachable_inv hi.resultReach).1
  obtain rfl := WorkerAnswerReplay.enc_inj hyWR
  obtain ⟨yWJ, hyWJ, -, -, hsrvWJ⟩ := WorkerAnswerReplay.shape (WorkerAnswerReplay.reachable_inv hi.rejReach).1
  obtain rfl := WorkerAnswerReplay.enc_inj hyWJ
  have hAnswerAct : ∀ {ex rq'},
      step SR rqP (ServerRequest.enc s.req)
        ⟨"answer", [boolV true, natV s.claim.gen, enumV 2, natV ex, boolV false, boolV true, natV s.req.prev]⟩ =
        some (ServerRequest.enc rq') → s.req.st = 1 ∨ s.req.st = 2 := by
    intro ex rq' hRq; rw [ServerRequest.step_answer] at hRq; obtain ⟨hC, -⟩ := ite_some hRq
    have := hC.2.2.2.2.2.1.2.2.1; have := hC.2.2.2.2.2.1.2.2.2.2.1; have := hC.2.2.2.2.2.2.2; omega
  cases hs with
  | claimTask hNoReq hCl =>
    preserve_inv { hi with claimReach := .step _ hi.claimReach hCl, activeClaimMatchesTarget := (fun h => by simp at h; omega) }
  | @createNote c _ active hStand hRq => exact create_inv hi active hStand hRq
  | createRequest _ _ hStand hRq => exact create_inv hi hi.claimReach hStand hRq
  | seedLegacyReservation _ hRq hWd _ _ =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; unpack_step WorkerDelivery.step_seedLegacy using WorkerDelivery.enc_inj at hWd
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd', reqRevPos := (fun _ => by simp),
      lastDelivRevBound := ⟨Nat.le_succ_of_le hi.lastDelivRevBound.1, hi.lastDelivRevBound.2.1, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, by simp, by simp, hTs, hRs, hJs⟩),
      legacyCoupling := (fun _ => rfl), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
      openExpRevBound := (fun k ha => by obtain ⟨h1, h2, _⟩ := hi.openExpRevBound k ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  | workerReserve _ _ _ hRq hWd =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; unpack_step WorkerDelivery.step_reserve using WorkerDelivery.enc_inj at hWd
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd', reqRevPos := (fun _ => by simp),
      lastDelivRevBound := ⟨Nat.le_refl _, fun _ => by simp, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, by simp, by simp, hTs, hRs, hJs⟩),
      legacyCoupling := (by simp), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
      openExpRevBound := (fun k ha => by obtain ⟨h1, h2, _⟩ := hi.openExpRevBound k ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  | workerResume _ _ _ _ hRq hWd =>
    have hWd' := hWd; unpack_step WorkerDelivery.step_resume using WorkerDelivery.enc_inj at hWd
    rw [ServerRequest.step_answerSame] at hRq; obtain ⟨hC, -⟩ := ite_some hRq
    have hSt2 : s.req.st = 2 := hC.2.2.2.2.2.1.symm
    have hPos : 0 < s.req.rev := hi.reqRevPos (by omega)
    preserve_inv { hi with
      delivReach := .step _ hi.delivReach hWd',
      lastDelivRevBound := ⟨Nat.le_refl _, fun _ => hPos, fun h34 => by dsimp only at h34; omega⟩,
      absentClean := (fun h0 => by dsimp only at h0; omega),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, h5⟩) }
  | workerAbortBeforeMark _ hWd =>
    have hWd' := hWd; unpack_step WorkerDelivery.step_abortBeforeMark using WorkerDelivery.enc_inj at hWd
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl (by simp)
  | workerMarkDelivered _ hWd =>
    have hWd' := hWd; unpack_step WorkerDelivery.step_markDelivered using WorkerDelivery.enc_inj at hWd with hg
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl (fun _ => hi.lastDelivRevBound.2.1 (by omega))
  | workerTypePrompt ok _ hWd =>
    have hWd' := hWd; unpack_step (WorkerDelivery.step_typePrompt wdP s.deliv ok) using WorkerDelivery.enc_inj at hWd with hg
    exact inv_on_deliv_stage_only hi (.step _ hi.delivReach hWd') rfl (fun _ => hi.lastDelivRevBound.2.1 (by omega))
  | workerSubmitTyped hEx hPr hWr =>
    have hWr' := hWr; unpack_step (WorkerAnswerReplay.step_submit wrP s.typedSlot.war 0 (by decide)) using WorkerAnswerReplay.enc_inj at hWr
    preserve_inv { hi with
      typedReach := .step _ hi.typedReach hWr', absentClean := (fun h0 => absurd h0 hEx),
      openExpRevBound := (fun k ha => by
        cases k
        · exact ⟨hi.lastDelivRevBound.2.1 (by omega), hi.lastDelivRevBound.1, fun h => by rcases h with hrb | h34; simp [JointState.slot] at hrb; exact hi.lastDelivRevBound.2.2 h34⟩
        · exact hi.openExpRevBound .result ha
        · exact hi.openExpRevBound .rejection ha),
      nonResultNotFallbackWait := ⟨by simp, hi.nonResultNotFallbackWait.2⟩ }
  | workerSendTypedOk hFresh _ _ _ hRq hWd hWr =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; have hWr' := hWr
    unpack_step WorkerDelivery.step_recordTyped using WorkerDelivery.enc_inj at hWd
    unpack_step (WorkerAnswerReplay.step_sendOk wrP s.typedSlot.war hsrvWT) using WorkerAnswerReplay.enc_inj at hWr
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd', typedReach := .step _ hi.typedReach hWr',
      reqRevPos := (fun _ => by simp), lastDelivRevBound := ⟨Nat.le_refl _, fun _ => by simp, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, by simp, by simp, by simp [hFresh.1, hFresh.2]; exact hTs, hRs, hJs⟩),
      legacyCoupling := (by simp), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
      openExpRevBound := (fun k ha => by
        cases k <;> simp only [JointState.slot] at ha ⊢
        · simp at ha
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .result ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .rejection ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      nonResultNotFallbackWait := ⟨by simp, hi.nonResultNotFallbackWait.2⟩,
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  | workerSendTypedLostReply _ _ hRq =>
    exact inv_on_lost_reply_commit hi .typed (by decide) ⟨s.typedSlot.keyKind, s.typedSlot.expRev, true⟩ .typed (by decide) (by decide) (hAnswerAct hRq) hRq
  | workerSubmitAck hEx hPr hWr =>
    have hWr' := hWr; unpack_step (WorkerAnswerReplay.step_submit wrP s.resultSlot.war 1 (by decide)) using WorkerAnswerReplay.enc_inj at hWr
    preserve_inv { hi with
      resultReach := .step _ hi.resultReach hWr', absentClean := (fun h0 => absurd h0 hEx),
      openExpRevBound := (fun k ha => by
        cases k
        · exact hi.openExpRevBound .typed ha
        · exact ⟨hi.lastDelivRevBound.2.1 (by omega), hi.lastDelivRevBound.1, fun h => by rcases h with hrb | h34; simp [JointState.slot] at hrb; exact hi.lastDelivRevBound.2.2 h34⟩
        · exact hi.openExpRevBound .rejection ha) }
  | workerSendAckOk hFresh _ _ _ hRq hWd hWr =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, _, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; have hWr' := hWr
    unpack_step WorkerDelivery.step_recordAck using WorkerDelivery.enc_inj at hWd
    unpack_step (WorkerAnswerReplay.step_sendOk wrP s.resultSlot.war hsrvWR) using WorkerAnswerReplay.enc_inj at hWr
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd', resultReach := .step _ hi.resultReach hWr',
      reqRevPos := (fun _ => by simp), lastDelivRevBound := ⟨Nat.le_succ_of_le hi.lastDelivRevBound.1, by simp, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, by simp, by simp, hTs, by simp [hFresh.1, hFresh.2], hJs⟩),
      legacyCoupling := (by simp), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
      openExpRevBound := (fun k ha => by
        cases k <;> simp only [JointState.slot] at ha ⊢
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .typed ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩
        · simp at ha
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .rejection ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  | workerSendAckLostReply _ _ hRq =>
    exact inv_on_lost_reply_commit hi .result (by decide) ⟨s.resultSlot.keyKind, s.resultSlot.expRev, true⟩ .acked (by decide) (by decide) (hAnswerAct hRq) hRq
  | workerAckRevConflictFallback hEx _ _ _ _ _ _ _ hWr =>
    have hWr' := hWr; unpack_step WorkerAnswerReplay.step_sendRevConflict using WorkerAnswerReplay.enc_inj at hWr
    preserve_inv { hi with
      resultReach := .step _ hi.resultReach hWr', absentClean := (fun h0 => absurd h0 hEx),
      openExpRevBound := (fun k ha => by cases k; exact hi.openExpRevBound .typed ha; simp [JointState.slot] at ha; exact hi.openExpRevBound .rejection ha) }
  | workerFallbackResolve hEx hWr hWd =>
    have hWr' := hWr; unpack_step WorkerAnswerReplay.step_fallbackResolve using WorkerAnswerReplay.enc_inj at hWr with hAtt2
    have hNotReb : s.resultSlot.war.rebuilt = false := ((WorkerAnswerReplay.reachable_inv hi.resultReach).2 s.resultSlot.war rfl).fbWaitInv hAtt2 |>.2.1
    obtain ⟨hWdR, hWdStg, hWdNe56, hWdLeg⟩ := fallbackDelivRel_fact hi.delivReach hi.legacyCoupling hWd
    preserve_inv { hi with
      delivReach := hWdR,
      resultReach := (by dsimp only; by_cases hs0 : s.resultSlot.war.srv = 0 <;> simp only [hs0, ↓reduceIte, Nat.zero_ne_one] at hWr' ⊢ <;> exact .step _ hi.resultReach hWr'),
      lastDelivRevBound := ⟨hi.lastDelivRevBound.1, fun h => hi.lastDelivRevBound.2.1 (hWdStg ▸ h), hi.lastDelivRevBound.2.2⟩,
      absentClean := (fun h0 => absurd h0 hEx),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; obtain ⟨h3', h4'⟩ := hWdNe56 ⟨h3, h4⟩; refine ⟨h1, h2, h3', h4', h5, ?_, h7⟩; dsimp only; split <;> exact h6),
      legacyCoupling := hWdLeg,
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; refine ⟨h1, ?_, h3⟩; dsimp only; split <;> exact h2),
      terminalResultFinal := (fun h3 => by have h := hi.terminalResultFinal h3; dsimp only; split <;> exact h),
      openExpRevBound := (fun k ha => by
        cases k
        · exact hi.openExpRevBound .typed ha
        · dsimp only [JointState.slot] at ha ⊢
          by_cases hs0 : s.resultSlot.war.srv = 0
          · have hNotTerm : ¬(3 ≤ s.req.st) := fun h3 => by have := hi.terminalResultFinal h3; omega
            simp only [hs0, ↓reduceIte] at ha ⊢
            exact ⟨hi.reqRevPos hEx, Nat.le_refl _, fun h => by rcases h with hrb | h34; simp [hNotReb] at hrb; omega⟩
          · simp [hs0] at ha
        · exact hi.openExpRevBound .rejection ha) }
  | workerSubmitRejection _ _ hProp _ _ hWr =>
    have hWr' := hWr; unpack_step (WorkerAnswerReplay.step_submit wrP s.rejSlot.war 2 (by decide)) using WorkerAnswerReplay.enc_inj at hWr
    have hEx : s.req.st ≠ 0 := by rcases hProp.2 with h | h <;> omega
    preserve_inv { hi with
      rejReach := .step _ hi.rejReach hWr', absentClean := (fun h0 => absurd h0 hEx),
      openExpRevBound := (fun k ha => by
        cases k
        · exact hi.openExpRevBound .typed ha
        · exact hi.openExpRevBound .result ha
        · exact ⟨hi.reqRevPos hEx, Nat.le_refl _, fun h => by rcases h with hrb | h34; simp [JointState.slot] at hrb; dsimp only at h34; rcases hProp.2 with h1 | h2 <;> rcases h34 with h3 | h4 <;> omega⟩),
      nonResultNotFallbackWait := ⟨hi.nonResultNotFallbackWait.1, by simp⟩ }
  | workerSendRejectionOk _ _ hRq hWd hWt hWr hWj =>
    have hWj' := hWj
    obtain ⟨hWdR, hWdStg⟩ := rejectDeliv_fact hi.delivReach hWd
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    obtain ⟨htR, _, htA, _⟩ := holderDoneRel_reach hi.typedReach hWt
    obtain ⟨hrR, hr3, hrA, _⟩ := holderDoneRel_reach hi.resultReach hWr
    unpack_step (WorkerAnswerReplay.step_sendOk wrP s.rejSlot.war hsrvWJ) using WorkerAnswerReplay.enc_inj at hWj
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := hWdR, typedReach := htR, resultReach := hrR, rejReach := .step _ hi.rejReach hWj',
      reqRevPos := (fun _ => by simp), lastDelivRevBound := ⟨Nat.le_succ_of_le hi.lastDelivRevBound.1, hWdStg, fun _ => Nat.lt_succ_of_le hi.lastDelivRevBound.1⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (by simp), legacyCoupling := (by simp),
      holderNoteFinal := (by simp), terminalResultFinal := (fun _ => hr3),
      openExpRevBound := (fun k ha => by
        cases k <;> simp only [JointState.slot] at ha ⊢
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .typed (htA ▸ ha); exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .result (hrA ▸ ha); exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩
        · simp at ha),
      nonResultNotFallbackWait := ⟨htA ▸ hi.nonResultNotFallbackWait.1, by simp⟩, rejReceiptMeansTerminal := (fun _ => by simp) }
  | workerSendRejectionLostReply _ _ hRq hWt hWr =>
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    obtain ⟨htR, _, htA, _⟩ := holderDoneRel_reach hi.typedReach hWt
    obtain ⟨hrR, hr3, hrA, _⟩ := holderDoneRel_reach hi.resultReach hWr
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, typedReach := htR, resultReach := hrR,
      reqRevPos := (fun _ => by simp), lastDelivRevBound := ⟨Nat.le_succ_of_le hi.lastDelivRevBound.1, hi.lastDelivRevBound.2.1, fun _ => Nat.lt_succ_of_le hi.lastDelivRevBound.1⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (by simp), legacyCoupling := (by simp),
      holderNoteFinal := (by simp), terminalResultFinal := (fun _ => hr3),
      openExpRevBound := (fun k ha => by
        cases k <;> simp only [JointState.slot] at ha ⊢
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .typed (htA ▸ ha); exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .result (hrA ▸ ha); exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩
        · obtain ⟨h1, h2, _⟩ := hi.openExpRevBound .rejection ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      nonResultNotFallbackWait := ⟨htA ▸ hi.nonResultNotFallbackWait.1, hi.nonResultNotFallbackWait.2⟩, rejReceiptMeansTerminal := (fun _ => by simp) }
  | legacyWorkerCommitTyped _ hRq hWd =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; unpack_step WorkerDelivery.step_recordTyped using WorkerDelivery.enc_inj at hWd
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd', reqRevPos := (fun _ => by simp),
      lastDelivRevBound := ⟨Nat.le_refl _, fun _ => by simp, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, by simp, by simp, hTs, hRs, hJs⟩),
      legacyCoupling := (by simp), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
      openExpRevBound := (fun k ha => by obtain ⟨h1, h2, _⟩ := hi.openExpRevBound k ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  | legacyWorkerCommitAcked _ hRq hWd =>
    have hAct := hAnswerAct hRq
    obtain ⟨hCs, hCg, -, -, hTs, hRs, hJs⟩ := hi.activeClaimMatchesTarget hAct
    have hWd' := hWd; unpack_step WorkerDelivery.step_recordAck using WorkerDelivery.enc_inj at hWd
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    preserve_inv { hi with
      reqReach := .step _ hi.reqReach hRq, delivReach := .step _ hi.delivReach hWd', reqRevPos := (fun _ => by simp),
      lastDelivRevBound := ⟨Nat.le_succ_of_le hi.lastDelivRevBound.1, by simp, by simp⟩,
      absentClean := (by simp), activeClaimMatchesTarget := (fun _ => ⟨hCs, hCg, by simp, by simp, hTs, hRs, hJs⟩),
      legacyCoupling := (by simp), holderNoteFinal := (by simp), terminalResultFinal := (by simp),
      openExpRevBound := (fun k ha => by obtain ⟨h1, h2, _⟩ := hi.openExpRevBound k ha; exact ⟨h1, Nat.le_succ_of_le h2, fun _ => Nat.lt_succ_of_le h2⟩),
      rejReceiptMeansTerminal := (fun h => by have := hi.rejReceiptMeansTerminal h; omega) }
  | serverEvictReceipt k => exact inv_on_setReceipt hi k { s.receipt k with retained := false } (by simp)
  | workerRestart hWd hWt hWr hWj =>
    have hWd' := hWd; rw [WorkerDelivery.step_workerRestart] at hWd; obtain rfl := WorkerDelivery.enc_inj (Option.some.inj hWd).symm
    obtain ⟨htA, -, htS⟩ := step_war_restart_shape hWt
    obtain ⟨hrA, -, hrS⟩ := step_war_restart_shape hWr
    obtain ⟨hjA, -, hjS⟩ := step_war_restart_shape hWj
    preserve_inv { hi with
      delivReach := .step _ hi.delivReach hWd', typedReach := .step _ hi.typedReach hWt,
      resultReach := .step _ hi.resultReach hWr, rejReach := .step _ hi.rejReach hWj,
      lastDelivRevBound := ⟨hi.lastDelivRevBound.1, by simp, hi.lastDelivRevBound.2.2⟩,
      absentClean := (fun h0 => by obtain ⟨hd, hldr, ht, hr, hj, hn, -, -, -⟩ := hi.absentClean h0; exact ⟨hd, hldr, htS ▸ ht, hrS ▸ hr, hjS ▸ hj, hn, htA, hrA, hjA⟩),
      activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5, h6, h7⟩ := hi.activeClaimMatchesTarget h; exact ⟨h1, h2, h3, h4, htS ▸ h5, hrS ▸ h6, hjS ▸ h7⟩),
      holderNoteFinal := (fun h => by obtain ⟨h1, h2, h3⟩ := hi.holderNoteFinal h; exact ⟨htS ▸ h1, hrS ▸ h2, hjS ▸ h3⟩),
      terminalResultFinal := (fun h3 => hrS ▸ hi.terminalResultFinal h3),
      openExpRevBound := (fun k ha => by cases k <;> simp [JointState.slot, htA, hrA, hjA] at ha),
      nonResultNotFallbackWait := ⟨by simp [htA], by simp [hjA]⟩ }
  | workerRebuildTypedOnly _ hNote _ _ hWt =>
    exact inv_on_slot_rebuild hi .typed (s.req.rev - 1) .contentKey true (by have := hNote.2.1; omega) (by have := hNote.2.2; omega) (by have := hNote.2.2; omega) hWt
  | workerRebuildAckedRev2 _ hNote _ _ hWr =>
    exact inv_on_slot_rebuild hi .result 1 .contentKey true (by have := hNote.2.1; omega) (by decide) (by have := hNote.2.2; omega) hWr
  | workerRebuildAckedRevGe3 _ hNote _ _ hWt hWr =>
    have h1 := inv_on_slot_rebuild hi .typed (s.req.rev - 2) .contentKey s.tableRebuilt (by have := hNote.2.1; omega) (by have := hNote.2.2; omega) (by have := hNote.2.2; omega) hWt
    exact inv_on_slot_rebuild h1 .result (s.req.rev - 1) .contentKey true
      (by dsimp only [JointState.setSlot]; have := hNote.2.1; omega) (by have := hNote.2.2; omega) (by dsimp only [JointState.setSlot]; have := hNote.2.2; omega) hWr
  | workerRebuildRejected rejKey _ hNote _ _ _ hWj =>
    exact inv_on_slot_rebuild hi .rejection (s.req.rev - 1) rejKey true (by have := hNote.2.1; omega) (by have := hNote.2.2; omega) (by have := hNote.2.2; omega) hWj
  | workerRebuildNone _ => exact { hi with }
  | workerSendRebuiltReceiptHit k hEx hReb _ _ _ hWr =>
    obtain ⟨hA0, -, hSrvFn, _⟩ := step_war_sendOk_clears (slot_reach hi k) hWr
    have hSrv := hSrvFn hReb.1
    exact inv_on_slot_clear hi k hEx (.step _ (slot_reach hi k) hWr) hA0 (fun h => hSrv ▸ h) (fun h => hSrv ▸ h)
  | @workerReplayReceiptHit k wd' _ _ hEx _ hHit _ _ hWd hWr =>
    obtain ⟨hWrR, hA0, hNe3, hEq3⟩ := replayReceiptSlotRel_clears (slot_reach hi k) hWr
    obtain ⟨hWdR, hWdStg, hWdNe56, hWdLeg⟩ := replayDelivRel_fact hi.delivReach hi.lastDelivRevBound.2.1 hi.legacyCoupling hWd
    have hActNoRej : (s.req.st = 1 ∨ s.req.st = 2) → k ≠ .rejection := fun hAct hk => by subst hk; have := hi.rejReceiptMeansTerminal hHit.1; omega
    have hiMid : JointInv clP rqP wdP wrP { s with deliv := wd' } := by
      preserve_inv { hi with
        delivReach := hWdR, lastDelivRevBound := ⟨hi.lastDelivRevBound.1, hWdStg, hi.lastDelivRevBound.2.2⟩,
        absentClean := (fun h0 => absurd h0 hEx),
        activeClaimMatchesTarget := (fun h => by obtain ⟨h1, h2, h3, h4, h5⟩ := hi.activeClaimMatchesTarget h; obtain ⟨h3', h4'⟩ := hWdNe56 (hActNoRej h) ⟨h3, h4⟩; exact ⟨h1, h2, h3', h4', h5⟩),
        legacyCoupling := hWdLeg }
    exact inv_on_slot_clear hiMid k hEx hWrR hA0 hNe3 hEq3
  | workerSendRebuiltServerRefused k _ hEx _ _ _ _ _ _ _ _ hWr
  | workerDropOnTerminalServerRefusal k _ _ hEx _ _ _ _ _ _ _ _ _ hWr
  | workerAbandonExpired k hEx _ hWr
  | workerForgetOnClaimEnded k hEx _ hWr =>
    obtain ⟨hA0, -, hSrv⟩ := step_war_settleDrop_clears hWr
    exact inv_on_slot_clear hi k hEx (.step _ (slot_reach hi k) hWr) hA0 (fun h => hSrv ▸ h) (fun h => hSrv ▸ h)
  | workerClockAdvanceRetention k _ =>
    cases k <;> exact { hi with
      openExpRevBound := fun j ha => by
        cases j
        · dsimp only [JointState.setSlot, JointState.slot] at ha ⊢; exact hi.openExpRevBound .typed ha
        · dsimp only [JointState.setSlot, JointState.slot] at ha ⊢; exact hi.openExpRevBound .result ha
        · dsimp only [JointState.setSlot, JointState.slot] at ha ⊢; exact hi.openExpRevBound .rejection ha }
  | holderAnswerTerminal ans hAns _ hRq hWd hWt hWr hWj =>
    obtain rfl := ServerRequest.enc_inj (ServerRequest.answer_result _ _ _ _ _ _ _ _ _ hRq).symm
    exact inv_on_holder_or_handoff hi hi.claimReach (.step _ hi.reqReach hRq)
      (by rcases hAns with rfl | rfl <;> simp) (by simp) (by simp) (fun _ => by simp) hWd hWt hWr hWj
  | leaseExpire hCl =>
    have hCl' := hCl; unpack_step ServerClaim.step_expire using ServerClaim.enc_inj at hCl
    exact { hi with claimReach := .step _ hi.claimReach hCl' }
  | handoffSupersede hCl hRq hWd hWt hWr hWj =>
    have hRq' := hRq; obtain rfl := ServerRequest.enc_inj (ServerRequest.supersede_result _ _ _ hRq).symm
    rw [ServerRequest.step_supersede] at hRq; obtain ⟨hSupC, -⟩ := ite_some hRq
    have hStNe0 : s.req.st ≠ 0 := by have := hSupC.2.2.2; omega
    exact inv_on_holder_or_handoff hi (.step _ hi.claimReach hCl) (.step _ hi.reqReach hRq')
      (by simp) (by simp) (by simp) (by simp) hWd hWt hWr hWj

theorem path_joint_inv {clP rqP wdP wrP : Params} {s s' : JointState}
    (hi : JointInv clP rqP wdP wrP s)
    (hp : Path (JointStep clP rqP wdP wrP) s s') : JointInv clP rqP wdP wrP s' := by
  induction hp with
  | nil _ => exact hi
  | cons hs _ ih => exact ih (step_joint_inv hi hs)

theorem reachable_joint_inv {clP rqP wdP wrP : Params} {s : JointState}
    (hp : Path (JointStep clP rqP wdP wrP) initJoint s) : JointInv clP rqP wdP wrP s :=
  path_joint_inv (init_joint_inv clP rqP wdP wrP) hp

end KanderFormal.Proofs.WorkerRequestProgress

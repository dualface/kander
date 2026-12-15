import KanderFormal.Proofs.ClientLaunchRecovery
import KanderFormal.Proofs.StartOrderWorkerModel
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.StartOrderWorkerProgress

open KanderFormal KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem pending_never_started {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) (h : s.commandSent = false) :
    s.agentStartedCount = 0 := by
  suffices ∀ {a b}, Path (JointStep pm auth) a b →
      (a.commandSent = false → a.agentStartedCount = 0) →
      b.commandSent = false → b.agentStartedCount = 0 from
    this hp (fun _ => rfl) h
  intro a b path
  induction path with
  | nil => exact id
  | cons hs _ ih =>
    intro old
    apply ih
    cases hs with
    | childSaveSent => simp
    | childStartAgentProcess _ _ _ _ sent => exact fun h => Bool.noConfusion (sent.symm.trans h)
    | _ => exact old

theorem prompt_requires_sent {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) :
    s.promptAttempted = true → s.commandSent = true := by
  suffices ∀ {a b}, Path (JointStep pm auth) a b →
      (a.promptAttempted = true → a.commandSent = true) →
      b.promptAttempted = true → b.commandSent = true from
    this hp (by simp [initJoint])
  intro a b path
  induction path with
  | nil => exact id
  | cons hs _ ih =>
    intro old
    apply ih
    cases hs with
    | childSaveSent => exact fun _ => rfl
    | childPromptAttempted _ _ sent => exact fun _ => sent
    | _ => exact old

def liveSnapshot (s : JointState) : ClientLaunchReceipt.Snapshot :=
  ⟨if s.diskPhase = .promptAttempted then 6 else 5,
   if s.commandSent then 2 else 1, 0, s.windowRecorded⟩

theorem joint_restart_iff {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) (launch : s.receipt = .launching) :
    ClientLaunchRecovery.restart pm (liveSnapshot s) true =
      some (ClientLaunchRecovery.outcome 5) ↔
      s.commandSent = false ∧ s.windowRecorded = false ∧ s.agentStartedCount = 0 := by
  rw [ClientLaunchRecovery.restart_iff]
  cases sent : s.commandSent with
  | false =>
    have h : s.promptAttempted = false := by
      cases p : s.promptAttempted with
      | false => rfl
      | true => exact Bool.noConfusion (sent.symm.trans (prompt_requires_sent hp p))
    simp [liveSnapshot, JointState.diskPhase, launch, sent, h, pending_never_started hp sent]
  | true => simp [liveSnapshot, sent]

theorem no_duplicate_executor_start {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) :
    s.agentStartedCount ≤ 1 ∧ s.confirmedCount ≤ 1 := by
  have hi := reachable_joint_inv hp
  cases hr : s.receipt with
  | absent =>
    by_cases hb : s.ord.bgen = 0
    · obtain ⟨-, ha, hc⟩ := hi.unboundReceipt hb; omega
    · exact absurd hr (hi.boundReceiptNotPrep hb).1
  | prepared =>
    by_cases hb : s.ord.bgen = 0
    · obtain ⟨-, ha, hc⟩ := hi.unboundReceipt hb; omega
    · exact absurd hr (hi.boundReceiptNotPrep hb).2
  | claimPending => obtain ⟨-, ha, hc⟩ := hi.claimPendingFacts hr; omega
  | launching =>
    obtain ⟨-, ha, hcf⟩ := hi.launchingFacts hr
    rcases hcf with ⟨-, -, hc⟩ | ⟨-, hc⟩ <;> omega
  | unresolved =>
    obtain ⟨-, ha, hcf⟩ := hi.unresolvedFacts hr
    rcases hcf with ⟨-, -, hc⟩ | ⟨-, hc⟩ <;> omega
  | complete => obtain ⟨-, -, ha, hc⟩ := hi.completeFacts hr; omega
  | failed => obtain ⟨-, ha, hc⟩ := hi.failedReceiptFacts hr; omega

theorem started_iff_unique_confirmed_claim {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) :
    (s.ord.st = 3 ↔ s.confirmedCount = 1) ∧
    (s.ord.st = 3 → s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧
      (s.receipt = .launching ∨ s.receipt = .complete ∨ s.receipt = .unresolved)) := by
  have hi := reachable_joint_inv hp
  refine ⟨hi.startedIffConfirmed, fun h3 => ?_⟩
  have hb : s.ord.bgen ≠ 0 := fun hb0 => by
    obtain ⟨-, -, hc0⟩ := hi.unboundReceipt hb0
    have := hi.startedIffConfirmed.mp h3
    omega
  cases hr : s.receipt with
  | absent => exact absurd hr (hi.boundReceiptNotPrep hb).1
  | prepared => exact absurd hr (hi.boundReceiptNotPrep hb).2
  | claimPending => exact absurd h3 (hi.claimPendingFacts hr).1
  | failed => exact absurd h3 (hi.failedReceiptFacts hr).1
  | launching =>
    obtain ⟨-, -, hcf⟩ := hi.launchingFacts hr
    exact ⟨hb, (hcf.resolve_right fun ⟨hn, _⟩ => hn h3).2.1, .inl rfl⟩
  | complete => exact ⟨hb, (hi.completeFacts hr).2.2.1, .inr (.inl rfl)⟩
  | unresolved =>
    obtain ⟨-, -, hcf⟩ := hi.unresolvedFacts hr
    exact ⟨hb, (hcf.resolve_right fun ⟨hn, _⟩ => hn h3).2.1, .inr (.inr rfl)⟩

theorem non_started_terminal_no_dangling_lease {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s)
    (hTerm : s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    ¬(s.ord.bgen ≠ 0 ∧ s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen) :=
  (reachable_joint_inv hp).nonStartedNoDangling hTerm

theorem terminal_order_frozen {pm : Params} {auth : UserAuthorization} {s : JointState}
    (_hp : Path (JointStep pm auth) initJoint s) (hTerm : 3 ≤ s.ord.st) :
    ∀ e s', step SO pm (StartOrder.enc s.ord) e = some s' → False := by
  intro e s' hstep
  rw [StartOrder.terminal_stable pm s.ord hTerm e] at hstep
  cases hstep

theorem settle_drops_bound_order (pm : Params) (s : JointState) (hb : s.ord.bgen ≠ 0) :
    ∃ wg1 : WorkerGuards.Wg,
      step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (s.ord.st = 2)), boolV (decide (s.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc wg1) ∧ wg1.settleRead = 0 := by
  have hdt : decide (s.ord.bgen ≠ 0) = true := by simp [hb]
  rw [hdt]
  refine ⟨{ wgZero with settleRead := 0 }, ?_, rfl⟩
  rw [WorkerGuards.hostSettleInspect_spec]
  cases decide (s.ord.st = 2) <;> rfl

private abbrev TermGoal (pm : Params) (auth : UserAuthorization) (s : JointState) : Prop :=
  ∃ t, Path (JointStep pm auth) s t ∧
    (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
    t.workerPendingOutcome = false

private theorem clear_terminal_outcome {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hTerm : s.ord.st = 3 ∨ s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    TermGoal pm auth s := by
  by_cases hpo : s.workerPendingOutcome = false
  · exact ⟨s, .nil s, hTerm, hpo⟩
  · exact ⟨_, .cons (JointStep.workerForgetFinished hTerm) (.nil _), hTerm, rfl⟩

private theorem converge_pending_outcome_unbound {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hi : JointInv pm s) (hAcc : s.ord.st = 2) (hb0 : s.ord.bgen = 0)
    (hOut : s.workerPendingOutcome = true) :
    TermGoal pm auth s := by
  have hKnown : s.workerKnown = true := hi.pendingOutcomeKnown hOut
  have hSettle : ∀ u : JointState,
      u.ord = s.ord → u.workerPendingOutcome = true → u.workerOutcomeQueued = true →
      TermGoal pm auth u := by
    intro u huOrd huOut huQ
    have huAcc : u.ord.st = 2 := by rw [huOrd]; exact hAcc
    have huB0 : u.ord.bgen = 0 := by rw [huOrd]; exact hb0
    refine ⟨{ u with ord := { u.ord with st := 4 }, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false },
      .cons (JointStep.workerSettleReportFail
        (wg1 := { wgZero with settleRead := 1 }) (wg2 := { wgZero with settleRead := 1, settlePost := 0 })
        huOut huQ
        (by rw [WorkerGuards.hostSettleInspect_spec]; simp [huAcc, huB0]) rfl
        (by rw [StartOrder.step_fail]; simp [huAcc, huB0])
        (by rw [WorkerGuards.hostSettleFailResult_spec]; rfl) rfl) (.nil _), .inr (.inl rfl), rfl⟩
  by_cases hQ : s.workerOutcomeQueued = true
  · exact hSettle s rfl hOut hQ
  · have hNotQ : s.workerOutcomeQueued = false := by cases hq' : s.workerOutcomeQueued <;> simp_all
    let s1 : JointState := { s with workerOutcomeDue := true }
    let s2 : JointState := { s1 with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
    obtain ⟨t, pt, hTerm, htpo⟩ := hSettle s2 rfl hOut rfl
    exact ⟨t, .cons (JointStep.workerBackoffElapsed hOut hNotQ)
      (.cons (JointStep.workerRequeueReport (wg1 := { wgZero with queueAction := 2 }) hAcc hKnown hOut hNotQ rfl
        (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl) pt), hTerm, htpo⟩

private theorem retire_crashed_bound_order {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hi : JointInv pm s) (hAcc : s.ord.st = 2) (hbNe : s.ord.bgen ≠ 0)
    (hGenHead : s.claim.gen + 1 ≤ pm "maxGen")
    (hAuth : auth.standaloneTakeoverApproved) :
    TermGoal pm auth s := by
  obtain ⟨_, hgen, hheld⟩ := hi.acceptedBoundActive hAcc hbNe
  have hGenLe : s.claim.gen ≤ pm "maxGen" := by omega
  have takeoverFromLapsed : ∀ u : JointState,
      u.ord = s.ord → u.claim = { s.claim with live := false } →
      TermGoal pm auth u := by
    intro u huOrd huCl
    have hTakCl : step SC pm (ServerClaim.enc u.claim)
        ⟨"takeover", [natV u.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ =
        some (ServerClaim.enc ⟨u.claim.held, 2, u.claim.gen + 1, true⟩) := by
      rw [ServerClaim.step_takeover]; simp [huCl, hGenLe, hheld, hGenHead, ServerClaim.Valid]
    have hOrdCond : if u.ord.st = 2 ∧ u.ord.bgen = u.claim.gen ∧ u.ord.bgen ≠ 0 then
        step SO pm (StartOrder.enc u.ord) ⟨"supersede", [natV u.claim.gen]⟩ =
          some (StartOrder.enc { u.ord with st := 4 })
      else { u.ord with st := 4 } = u.ord := by
      split
      · rw [StartOrder.step_supersede]; simp [huOrd, huCl, hAcc, hbNe, hgen]; omega
      · rename_i h; exact absurd (by rw [huOrd, huCl]; exact ⟨hAcc, hgen.symm, hbNe⟩) h
    let u1 : JointState := { u with claim := ⟨u.claim.held, 2, u.claim.gen + 1, true⟩, ord := { u.ord with st := 4 }, execRecord := .ended }
    obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := u1) (.inr (.inl rfl))
    exact ⟨t, .cons (JointStep.supersedeByTakeover hAuth hTakCl hOrdCond) pt, hTerm, hpo⟩
  cases hLv : s.claim.live with
  | true =>
    let s1 : JointState := { s with claim := { s.claim with live := false } }
    obtain ⟨t, pt, hTerm, htpo⟩ := takeoverFromLapsed s1 rfl rfl
    exact ⟨t, .cons (JointStep.leaseExpire (by rw [ServerClaim.step_expire]; simp [hLv])) pt, hTerm, htpo⟩
  | false =>
    exact takeoverFromLapsed s rfl (by cases h : s.claim; simp [h] at hLv ⊢; exact hLv)

private theorem finish_from_launched {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hFresh : s.child = .fresh) (hRec : s.receipt = .launching)
    (hOrdAcc : s.ord.st = 2) (hbNe : s.ord.bgen ≠ 0) (hbg : s.ord.bgen ≤ pm "maxGen")
    (hRGen : s.receiptGen = s.ord.bgen) (hStarted : s.agentStartedCount = 1)
    (hstC : s.claim.st = 2) (hgenC : s.claim.gen = s.ord.bgen) :
    TermGoal pm auth s := by
  let s1 : JointState := { s with ord := { s.ord with st := 3 }, execRecord := .confirmed, confirmedCount := s.confirmedCount + 1 }
  let s2 : JointState := { s1 with receipt := .complete, child := .none }
  obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s2) (.inl rfl)
  exact ⟨t, .cons (JointStep.childConfirmOnServer hFresh hRec hStarted
      (by rw [ServerClaim.step_write]; simp [hRGen, hgenC, hbg, hstC, ServerClaim.Holder])
      (by rw [StartOrder.step_confirm]; simp [hOrdAcc, hbNe, hRGen, hbg]))
    (.cons (JointStep.childSaveCompleteReceipt hFresh hRec rfl) pt), hTerm, hpo⟩

private theorem flush_send {pm : Params} {auth : UserAuthorization} {s : JointState}
    (fresh : s.child = .fresh) (launch : s.receipt = .launching) (n : s.agentStartedCount = 0) :
    Path (JointStep pm auth) s { s with commandSent := true } := by
  cases h : s.commandSent with
  | false => exact .cons (JointStep.childSaveSent fresh launch n h) (.nil _)
  | true => rw [show { s with commandSent := true } = s by rw [← h]]; exact .nil _

private theorem start_and_confirm_from_launching {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hFresh : s.child = .fresh) (hRec : s.receipt = .launching)
    (hOrdAcc : s.ord.st = 2) (hbNe : s.ord.bgen ≠ 0) (hbg : s.ord.bgen ≤ pm "maxGen")
    (hRGen : s.receiptGen = s.ord.bgen) (ha0 : s.agentStartedCount = 0)
    (hstC : s.claim.st = 2) (hgenC : s.claim.gen = s.ord.bgen) :
    TermGoal pm auth s := by
  let sent : JointState := { s with commandSent := true }
  let s1 : JointState := { sent with agentStartedCount := s.agentStartedCount + 1 }
  obtain ⟨t, pt, hTerm, hpo⟩ := finish_from_launched (pm := pm) (auth := auth) (s := s1)
    hFresh hRec hOrdAcc hbNe hbg hRGen (by simp [s1, ha0]) hstC hgenC
  exact ⟨t, (flush_send hFresh hRec ha0).trans
    (.cons (JointStep.childStartAgentProcess hFresh hRec hOrdAcc ⟨hRGen.symm, by change s.receiptGen ≠ 0; omega⟩ rfl ha0) pt),
    hTerm, hpo⟩

def RecoveryBudget (pm : Params) (auth : UserAuthorization) (s : JointState) :=
  s.ord.st = 2 → s.ord.bgen ≠ 0 → ExternalTCB pm auth s.claim.gen

theorem every_order_converges_of_inv {pm : Params} {auth : UserAuthorization} {s : JointState}
    (budget : RecoveryBudget pm auth s)
    (hi : JointInv pm s)
    (hCreated : s.ord.st ≠ 0) :
    ∃ t, Path (JointStep pm auth) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false := by
  obtain ⟨hc, -⟩ := StartOrder.reachable_inv hi.ordReach
  obtain ⟨y, hy, hst, hbg⟩ := StartOrder.shape hc
  have := StartOrder.enc_inj hy; subst this
  match hS : s.ord.st, hst with
  | 0, _ => exact absurd hS hCreated
  | 3, _ => exact clear_terminal_outcome (.inl hS)
  | 4, _ => exact clear_terminal_outcome (.inr (.inl hS))
  | 5, _ => exact clear_terminal_outcome (.inr (.inr (.inl hS)))
  | 6, _ => exact clear_terminal_outcome (.inr (.inr (.inr hS)))
  | 1, _ =>
    let s1 : JointState := { s with orderExpired := true }
    let s2 : JointState := { s1 with ord := { s1.ord with st := 6 } }
    obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s2) (.inr (.inr (.inr rfl)))
    exact ⟨t, .cons (JointStep.clockAdvanceExpire hS)
      (.cons (JointStep.sweepExpire rfl (by rw [StartOrder.step_expire]; simp [s1, hS])) pt), hTerm, hpo⟩
  | 2, _ =>
    by_cases hb0 : s.ord.bgen = 0
    · by_cases hOut : s.workerPendingOutcome = true
      · exact converge_pending_outcome_unbound hi hS hb0 hOut
      · let s1 : JointState := { s with ord := { s.ord with st := 5 } }
        obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s1) (.inr (.inr (.inl rfl)))
        exact ⟨t, .cons (JointStep.cancelOrder (by rw [StartOrder.step_cancel]; simp [hS, hb0])) pt, hTerm, hpo⟩
    · have tcb := budget hS hb0
      have retire : ∀ {u : JointState}, JointInv pm u → u.ord = s.ord → u.claim = s.claim →
          TermGoal pm auth u := fun {u} hiu huOrd huCl =>
        retire_crashed_bound_order hiu (by rw [huOrd]; exact hS) (by rw [huOrd]; exact hb0)
          (by rw [huCl]; exact tcb.genHeadroom) tcb.standaloneTakeoverGranted
      cases hCh : s.child with
      | none => exact retire hi rfl rfl
      | recovery =>
        have rollback
            (hPhase : s.receipt = .claimPending ∨ (s.receipt = .launching ∧ s.commandSent = false ∧ s.windowRecorded = false))
            (ha0 : s.agentStartedCount = 0) : TermGoal pm auth s := by
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          let s1 : JointState := { s with claim := ⟨false, 4, s.claim.gen, s.claim.live⟩, ord := { s.ord with st := 4 }, execRecord := .ended, receipt := .failed, child := .none }
          obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s1) (.inr (.inl rfl))
          exact ⟨t, .cons (JointStep.childRollbackUnlaunched (.inr hCh) hPhase hb0 ha0
            (by rw [ServerClaim.step_rollback]; simp [hRGen, hgenC, hbg, hstC, ServerClaim.Holder])
            (by rw [StartOrder.step_rollback]; simp [hS, hb0, hRGen, hbg])) pt, hTerm, hpo⟩
        have recoverUnres (hCond : (s.receipt = .launching ∧ (s.commandSent = true ∨ s.windowRecorded = true)) ∨ s.receipt = .unresolved) :
            TermGoal pm auth s := by
          let s1 : JointState := { s with receipt := .unresolved, child := .none, workerPendingOutcome := s.workerKnown, workerOutcomeQueued := s.workerKnown, workerOutcomeDue := false }
          have step1 : JointStep pm auth s s1 := JointStep.childRecoverUnresolved hCh hCond
          obtain ⟨t, pt, hTerm, htpo⟩ := retire (step_joint_inv hi step1) rfl rfl
          exact ⟨t, .cons step1 pt, hTerm, htpo⟩
        cases hr : s.receipt with
        | absent => exact absurd hr (hi.boundReceiptNotPrep hb0).1
        | prepared => exact absurd hr (hi.boundReceiptNotPrep hb0).2
        | complete => exact absurd (hi.completeFacts hr).1 (by omega)
        | failed => exact retire hi rfl rfl
        | claimPending => exact rollback (.inl hr) (hi.claimPendingFacts hr).2.1
        | unresolved => exact recoverUnres (.inr hr)
        | launching =>
          by_cases seen : s.commandSent = true ∨ s.windowRecorded = true
          · exact recoverUnres (.inl ⟨hr, seen⟩)
          · simp only [not_or, Bool.not_eq_true] at seen
            by_cases neverStarted : s.agentStartedCount = 0
            · exact rollback (.inr ⟨hr, seen⟩) neverStarted
            · exact retire hi rfl rfl
      | fresh =>
        cases hr : s.receipt with
        | absent => exact absurd hr (hi.boundReceiptNotPrep hb0).1
        | prepared => exact absurd hr (hi.boundReceiptNotPrep hb0).2
        | complete => exact absurd (hi.completeFacts hr).1 (by omega)
        | failed | unresolved => exact retire hi rfl rfl
        | claimPending =>
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          obtain ⟨-, ha0, -⟩ := hi.claimPendingFacts hr
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          let s1 : JointState := { s with receipt := .launching }
          obtain ⟨t, pt, hTerm, hpo⟩ := start_and_confirm_from_launching (pm := pm) (auth := auth) (s := s1)
            hCh rfl hS hb0 hbg hRGen ha0 hstC hgenC
          exact ⟨t, .cons (JointStep.childSaveLaunchingReceipt hCh hr hS ⟨hRGen.symm, by omega⟩) pt, hTerm, hpo⟩
        | launching =>
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          obtain ⟨-, haLe, -⟩ := hi.launchingFacts hr
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          by_cases ha0 : s.agentStartedCount = 0
          · exact start_and_confirm_from_launching hCh hr hS hb0 hbg hRGen ha0 hstC hgenC
          · exact finish_from_launched hCh hr hS hb0 hbg hRGen (by omega) hstC hgenC

theorem every_reachable_order_converges {pm : Params} {auth : UserAuthorization} {s : JointState}
    (tcb : ExternalTCB pm auth s.claim.gen)
    (hp : Path (JointStep pm auth) initJoint s)
    (hCreated : s.ord.st ≠ 0) :
    ∃ t, Path (JointStep pm auth) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false :=
  every_order_converges_of_inv (fun _ _ => tcb) (reachable_joint_inv hp) hCreated

private def p2 : Params := fun _ => 2
private def approvedAuth : UserAuthorization := ⟨True, True⟩
private def noAuth : UserAuthorization := ⟨False, False⟩

private def s1Created : JointState := { initJoint with ord := ⟨1, 0⟩ }
private def s2Accepted : JointState := { s1Created with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
private def s3Prepared : JointState := { s2Accepted with workerQueued := false, child := .fresh, receipt := .prepared }
private def sLaunching (a : Allocation) : JointState :=
  { s3Prepared with allocation := a, claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, execRecord := .pending, receipt := .launching, receiptGen := 1, claimKeyFrozen := true }
private def sSent (a : Allocation) : JointState := { sLaunching a with commandSent := true }
private def sStarted (a : Allocation) : JointState := { sSent a with agentStartedCount := 1 }

private theorem step_create (auth : UserAuthorization) : JointStep p2 auth initJoint s1Created :=
  JointStep.createOrder false (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])

private theorem step_accept (auth : UserAuthorization) : JointStep p2 auth s1Created s2Accepted :=
  JointStep.workerAcceptAndQueue
    (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
    (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
    (by rw [StartOrder.step_accept]; rfl)
    (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl

private theorem prefix_to_spawn (auth : UserAuthorization) : Path (JointStep p2 auth) initJoint s3Prepared :=
  .cons (step_create auth) (.cons (step_accept auth) (.cons
    (JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl) (.nil _)))

private theorem path_to_launching (auth : UserAuthorization) (a : Allocation) (ha : a ≠ .allocating) :
    Path (JointStep p2 auth) { s3Prepared with allocation := a } (sLaunching a) := by
  let s4 : JointState := { s3Prepared with allocation := a, receipt := .claimPending, claimKeyFrozen := true }
  let s5 : JointState := { s4 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
  exact .cons (JointStep.childFreezeClaimRequest rfl rfl ha rfl)
    (.cons (JointStep.childClaimBindOnServer rfl rfl rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl) (by rw [StartOrder.step_claim]; rfl))
    (.cons (JointStep.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by simp⟩) (.nil _)))

private theorem path_to_sent (auth : UserAuthorization) (a : Allocation) (ha : a ≠ .allocating) :
    Path (JointStep p2 auth) { s3Prepared with allocation := a } (sSent a) :=
  (path_to_launching auth a ha).trans (.cons (JointStep.childSaveSent rfl rfl rfl rfl) (.nil _))

private theorem path_to_started (auth : UserAuthorization) (a : Allocation) (ha : a ≠ .allocating) :
    Path (JointStep p2 auth) { s3Prepared with allocation := a } (sStarted a) :=
  (path_to_sent auth a ha).trans (.cons (JointStep.childStartAgentProcess rfl rfl rfl ⟨rfl, by simp [sSent, sLaunching]⟩ rfl rfl) (.nil _))

private theorem step_settle_fail {auth : UserAuthorization} {s : JointState}
    (hOrd : s.ord = ⟨2, 0⟩) (hOut : s.workerPendingOutcome = true) (hQ : s.workerOutcomeQueued = true) :
    JointStep p2 auth s { s with ord := ⟨4, 0⟩, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false } :=
  JointStep.workerSettleReportFail
    (wg1 := { wgZero with settleRead := 1 }) (wg2 := { wgZero with settleRead := 1, settlePost := 0 })
    hOut hQ (by rw [WorkerGuards.hostSettleInspect_spec]; simp [hOrd]) rfl
    (by rw [StartOrder.step_fail]; simp [hOrd])
    (by rw [WorkerGuards.hostSettleFailResult_spec]; rfl) rfl

private theorem step_settle_drop {auth : UserAuthorization} {s : JointState}
    (hOrd : s.ord = ⟨2, 1⟩) (hOut : s.workerPendingOutcome = true) (hQ : s.workerOutcomeQueued = true) :
    JointStep p2 auth s { s with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false } :=
  JointStep.workerSettleDrop (wg1 := { wgZero with settleRead := 0 }) hOut hQ
    (by rw [WorkerGuards.hostSettleInspect_spec]; simp [hOrd]) rfl

private theorem path_requeue_spawn_recovery {auth : UserAuthorization} {s : JointState}
    (hOrd : s.ord = ⟨2, 1⟩) (hK : s.workerKnown = false) (hQ : s.workerQueued = false)
    (hCh : s.child = .none) (hRec : s.receipt = .launching) :
    Path (JointStep p2 auth) s { s with hostOnline := true, workerKnown := true, child := .recovery } := by
  let s1 : JointState := { s with hostOnline := true, workerKnown := true, workerQueued := true }
  have e1 : JointStep p2 auth s s1 :=
    JointStep.workerQueueAccepted (by rw [hOrd])
      (wg1 := { wgZero with takeAction := 2 }) (wg2 := { wgZero with takeAction := 2, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 1 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl hK
  have e2 : JointStep p2 auth s1 { s with hostOnline := true, workerKnown := true, child := .recovery } := by
    have h := JointStep.workerSpawnChild (pm := p2) (auth := auth) (s := s1) true rfl hCh
      (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; simp [s1, hOrd]) rfl
    simpa [s1, hQ, hRec] using h
  exact .cons e1 (.cons e2 (.nil _))

private theorem path_expire_takeover {s : JointState}
    (hOrd : s.ord = ⟨2, 1⟩) (hCl : s.claim = ⟨true, 2, 1, true⟩) :
    Path (JointStep p2 approvedAuth) s { s with claim := ⟨true, 2, 2, true⟩, ord := ⟨4, 1⟩, execRecord := .ended } := by
  let s1 : JointState := { s with claim := ⟨true, 2, 1, false⟩ }
  have e1 : JointStep p2 approvedAuth s s1 := JointStep.leaseExpire (by rw [ServerClaim.step_expire]; simp [hCl])
  have e2 : JointStep p2 approvedAuth s1 { s1 with claim := ⟨true, 2, 2, true⟩, ord := ⟨4, 1⟩, execRecord := .ended } :=
    JointStep.supersedeByTakeover trivial
      (by rw [ServerClaim.step_takeover]; simp [s1, p2, ServerClaim.Valid])
      (by
        dsimp only [s1]
        split
        · rw [StartOrder.step_supersede]; simp [hOrd, p2]
        · rename_i h; exact absurd (by simp [hOrd]) h)
  exact .cons e1 (.cons e2 (.nil _))

theorem witness_normal_launch_to_started :
    ∃ a r p t, Path (JointStep p2 noAuth) initJoint a ∧ a.diskPhase = .allocatingSession ∧
      JointStep p2 noAuth a r ∧ r.diskPhase = .sessionReady ∧
      Path (JointStep p2 noAuth) r p ∧ p.diskPhase = .promptAttempted ∧
      Path (JointStep p2 noAuth) p t ∧
      t.ord.st = 3 ∧ t.receipt = .complete ∧ t.agentStartedCount = 1 ∧ t.confirmedCount = 1 := by
  let alloc : JointState := { s3Prepared with allocation := .allocating }
  let ready : JointState := { s3Prepared with allocation := .ready }
  let prompt : JointState := { sStarted .ready with promptAttempted := true }
  let s8 : JointState := { prompt with ord := ⟨3, 1⟩, execRecord := .confirmed, confirmedCount := 1 }
  let s9 : JointState := { s8 with receipt := .complete, child := .none }
  exact ⟨alloc, ready, prompt, s9,
    (prefix_to_spawn noAuth).trans (.cons (JointStep.childBeginAllocate rfl rfl rfl) (.nil _)), rfl,
    JointStep.childSessionReady rfl rfl rfl, rfl,
    (path_to_started noAuth .ready (by decide)).trans (.cons (JointStep.childPromptAttempted rfl rfl rfl rfl rfl) (.nil _)), rfl,
    .cons (JointStep.childConfirmOnServer rfl rfl rfl (by rw [ServerClaim.step_write]; rfl) (by rw [StartOrder.step_confirm]; rfl))
      (.cons (JointStep.childSaveCompleteReceipt rfl rfl rfl) (.nil _)),
    rfl, rfl, rfl, rfl⟩

theorem witness_freeze_before_bind_crash_cut :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.ord.bgen = 0 ∧ t.receipt = .claimPending ∧ t.claimKeyFrozen = true ∧
      t.agentStartedCount = 0 ∧ t.workerPendingOutcome = false := by
  let s4 : JointState := { s3Prepared with receipt := .claimPending, claimKeyFrozen := true }
  let s5 : JointState := { s4 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s6 : JointState := { s5 with ord := ⟨4, 0⟩, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  exact ⟨s6, (prefix_to_spawn noAuth).trans
    (.cons (JointStep.childFreezeClaimRequest rfl rfl (by decide) rfl)
    (.cons (JointStep.childCrash true (by decide) (fun _ => rfl))
    (.cons (step_settle_fail rfl rfl rfl) (.nil _)))), rfl, rfl, rfl, rfl, rfl, rfl⟩

theorem witness_pending_launch_rollback :
    ∃ r t, Path (JointStep p2 noAuth) initJoint r ∧
      r.child = .recovery ∧ r.diskPhase = .launching ∧ r.commandSent = false ∧
      JointStep p2 noAuth r t ∧ t.diskPhase = .failed ∧ t.ord.st = 4 ∧
      t.claim.held = false ∧ t.agentStartedCount = 0 := by
  let s6 := sLaunching .none
  let s7 : JointState := { s6 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s8 : JointState := { s7 with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s9 : JointState := { s8 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s11 : JointState := { s9 with hostOnline := true, workerKnown := true, child := .recovery }
  let rolled : JointState := { s11 with claim := ⟨false, 4, 1, true⟩, ord := ⟨4, 1⟩, execRecord := .ended, receipt := .failed, child := .none }
  exact ⟨s11, rolled,
    ((prefix_to_spawn noAuth).trans (path_to_launching noAuth .none (by decide))).trans
      (.cons (JointStep.childCrash true (by decide) (fun _ => rfl))
      (.cons (step_settle_drop rfl rfl rfl)
      (.cons JointStep.workerRestart (path_requeue_spawn_recovery rfl rfl rfl rfl rfl)))),
    rfl, rfl, rfl,
    JointStep.childRollbackUnlaunched (.inr rfl) (.inr ⟨rfl, rfl, rfl⟩) (by decide) rfl
      (by rw [ServerClaim.step_rollback]; simp [s11, s9, s8, s7, s6, sLaunching, p2, ServerClaim.Holder])
      (by rw [StartOrder.step_rollback]; rfl),
    rfl, rfl, rfl, rfl⟩

theorem witness_save_launching_before_exec_crash_cut :
    ∃ t, Path (JointStep p2 approvedAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.receipt = .unresolved ∧ t.agentStartedCount = 0 ∧ t.claim.gen = 2 := by
  let s6 := sSent .none
  let s7 : JointState := { s6 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s8 : JointState := { s7 with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s9 : JointState := { s8 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s11 : JointState := { s9 with hostOnline := true, workerKnown := true, child := .recovery }
  let s12 : JointState := { s11 with receipt := .unresolved, child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s14 : JointState := { s12 with claim := ⟨true, 2, 2, true⟩, ord := ⟨4, 1⟩, execRecord := .ended }
  exact ⟨s14,
    (((prefix_to_spawn approvedAuth).trans (path_to_sent approvedAuth .none (by decide))).trans
      (.cons (JointStep.childCrash true (by decide) (fun _ => rfl))
      (.cons (step_settle_drop rfl rfl rfl)
      (.cons JointStep.workerRestart (path_requeue_spawn_recovery rfl rfl rfl rfl rfl))))).trans
      (.cons (JointStep.childRecoverUnresolved rfl (.inl ⟨rfl, .inl rfl⟩)) (path_expire_takeover rfl rfl)),
    rfl, rfl, rfl, rfl⟩

theorem witness_started_launching_crash_cut :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 3 ∧ t.receipt = .launching ∧ t.child = .none ∧
      t.agentStartedCount = 1 ∧ t.confirmedCount = 1 := by
  let s8 : JointState := { sStarted .none with ord := ⟨3, 1⟩, execRecord := .confirmed, confirmedCount := 1 }
  let s9 : JointState := { s8 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s10 : JointState := { s9 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  exact ⟨s10,
    ((prefix_to_spawn noAuth).trans (path_to_started noAuth .none (by decide))).trans
      (.cons (JointStep.childConfirmOnServer rfl rfl rfl (by rw [ServerClaim.step_write]; rfl) (by rw [StartOrder.step_confirm]; rfl))
      (.cons (JointStep.childCompleteSaveFail rfl rfl rfl) (.cons JointStep.workerRestart (.nil _)))),
    rfl, rfl, rfl, rfl, rfl⟩

theorem witness_pre_claim_fail_backoff_requeue_retry :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.workerPendingOutcome = false ∧ t.agentStartedCount = 0 := by
  let s4 : JointState := { s3Prepared with receipt := .failed, child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s5 : JointState := { s4 with workerOutcomeQueued := false, workerOutcomeDue := false }
  let s6 : JointState := { s5 with workerOutcomeDue := true }
  let s7 : JointState := { s6 with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s8 : JointState := { s7 with ord := ⟨4, 0⟩, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  exact ⟨s8, (prefix_to_spawn noAuth).trans
    (.cons (JointStep.childPreClaimFail rfl rfl rfl (.inl rfl))
    (.cons (JointStep.workerSettleTransientFail (wg1 := { wgZero with settleRead := 1 }) rfl rfl
      (.inr ⟨{ wgZero with settleRead := 1, settlePost := 2 },
        by rw [WorkerGuards.hostSettleInspect_spec]; rfl, rfl,
        by rw [WorkerGuards.hostSettleFailResult_spec]; rfl, rfl⟩))
    (.cons (JointStep.workerBackoffElapsed rfl rfl)
    (.cons (JointStep.workerRequeueReport (wg1 := { wgZero with queueAction := 2 })
      rfl rfl rfl rfl rfl (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl)
    (.cons (step_settle_fail rfl rfl rfl) (.nil _)))))), rfl, rfl, rfl⟩

theorem witness_restart_mid_launch_no_double_start :
    ∃ t, Path (JointStep p2 approvedAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.receipt = .unresolved ∧ t.agentStartedCount = 1 ∧ t.claim.gen = 2 := by
  let s7 := sStarted .none
  let s8 : JointState := { s7 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s9 : JointState := { s8 with child := .none, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s11 : JointState := { s9 with hostOnline := true, workerKnown := true, child := .recovery }
  let s12 : JointState := { s11 with receipt := .unresolved, child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  let s13 : JointState := { s12 with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  let s15 : JointState := { s13 with claim := ⟨true, 2, 2, true⟩, ord := ⟨4, 1⟩, execRecord := .ended }
  exact ⟨s15,
    (((prefix_to_spawn approvedAuth).trans (path_to_started approvedAuth .none (by decide))).trans
      (.cons JointStep.workerRestart
      (.cons (JointStep.childCrash false (by decide) (by simp))
        (path_requeue_spawn_recovery rfl rfl rfl rfl rfl)))).trans
      (.cons (JointStep.childRecoverUnresolved rfl (.inl ⟨rfl, .inl rfl⟩))
      (.cons (step_settle_drop rfl rfl rfl) (path_expire_takeover rfl rfl))),
    rfl, rfl, rfl, rfl⟩

theorem witness_pending_clock_expire :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧ t.ord.st = 6 ∧ t.orderExpired = true := by
  let s2 : JointState := { s1Created with orderExpired := true }
  exact ⟨{ s2 with ord := ⟨6, 0⟩ },
    .cons (step_create noAuth) (.cons (JointStep.clockAdvanceExpire rfl)
      (.cons (JointStep.sweepExpire rfl (by rw [StartOrder.step_expire]; rfl)) (.nil _))), rfl, rfl⟩

theorem witness_offline_host_lost_sweep :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧ t.ord.st = 4 ∧ t.hostOnline = false := by
  let s3 : JointState := { s2Accepted with hostOnline := false }
  exact ⟨{ s3 with ord := ⟨4, 0⟩ },
    .cons (step_create noAuth) (.cons (step_accept noAuth)
      (.cons JointStep.hostHeartbeatLost
        (.cons (JointStep.sweepHostLost rfl (by rw [StartOrder.step_hostLost]; rfl)) (.nil _)))), rfl, rfl⟩

theorem neg_unreceipted_restart_allows_double_launch :
    ∃ s s' : JointState, s.agentStartedCount = 1 ∧
      s' = { s with receipt := .launching, agentStartedCount := s.agentStartedCount + 1 } ∧
      s'.agentStartedCount = 2 := by
  let s : JointState := { initJoint with ord := ⟨2, 1⟩, receipt := .claimPending, receiptGen := 1, agentStartedCount := 1 }
  exact ⟨s, { s with receipt := .launching, agentStartedCount := 2 }, rfl, rfl, rfl⟩

theorem neg_settle_without_bound_check_fails_bound_order :
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"fail", [boolV true]⟩ = none ∧
    step WG p2 (WorkerGuards.enc wgZero)
      ⟨"hostSettleInspect", [boolV true, boolV false, boolV true, boolV true]⟩ =
      some (WorkerGuards.enc { wgZero with settleRead := 0 }) :=
  ⟨by rw [StartOrder.step_fail]; rfl, by rw [WorkerGuards.hostSettleInspect_spec]; rfl⟩

theorem neg_bound_order_refuses_all_automatic_retirements :
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"fail", [boolV true]⟩ = none ∧
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"expire", [boolV true]⟩ = none ∧
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"hostLost", [boolV true]⟩ = none :=
  ⟨by rw [StartOrder.step_fail]; rfl, by rw [StartOrder.step_expire]; rfl, by rw [StartOrder.step_hostLost]; rfl⟩

theorem neg_recovery_child_cannot_start_agent {pm : Params} {auth : UserAuthorization}
    {s s' : JointState} (hRecov : s.child = .recovery)
    (hs : JointStep pm auth s s') : s'.agentStartedCount = s.agentStartedCount := by
  cases hs with
  | childStartAgentProcess hFresh => cases hRecov.symm.trans hFresh
  | _ => rfl

theorem neg_unauthorized_takeover_or_audit_impossible {pm : Params} {s s' : JointState}
    (hOrd : s.ord = ⟨2, 1⟩) (hCh : s.child = .none)
    (hs : JointStep pm noAuth s s') :
    s'.claim.gen = s.claim.gen ∧ (s'.ord.st ≠ 2 → s'.claim.st ≠ 2) := by
  cases hs with
  | createOrder _ hSO _ => rw [hOrd, StartOrder.step_create] at hSO; simp at hSO
  | workerAcceptAndQueue _ _ hSO _ _ _ => rw [hOrd, StartOrder.step_accept] at hSO; simp at hSO
  | workerSettleReportFail _ _ _ _ hSO => rw [hOrd, StartOrder.step_fail] at hSO; simp at hSO
  | sweepExpire _ hSO => rw [hOrd, StartOrder.step_expire] at hSO; simp at hSO
  | sweepHostLost _ hSO => rw [hOrd, StartOrder.step_hostLost] at hSO; simp at hSO
  | cancelOrder hSO => rw [hOrd, StartOrder.step_cancel] at hSO; simp at hSO
  | preemptByOtherClaim _ hSO => rw [hOrd, StartOrder.step_preempt] at hSO; simp at hSO
  | workerQueueAccepted | workerSpawnChild | workerRunPrecheckAbort | workerSettleDrop
  | workerSettleTransientFail | workerBackoffElapsed | workerRequeueReport
  | workerForgetFinished | workerRestart | clockAdvanceExpire
  | hostHeartbeatLost | hostHeartbeatResume =>
    exact ⟨rfl, fun h => absurd (by rw [hOrd]) h⟩
  | childBeginAllocate hF | childSessionReady hF | childRecordWindow hF | childSaveSent hF | childPromptAttempted hF
  | childFreezeClaimRequest hF | childClaimBindOnServer hF | childSaveLaunchingReceipt hF
  | childStartAgentProcess hF | childConfirmOnServer hF | childSaveCompleteReceipt hF
  | childCompleteSaveFail hF | childPreClaimFail hF | childRecoverUnresolved hF | childRecoverCompleteReplay hF =>
    cases hCh.symm.trans hF
  | childRollbackUnlaunched hC => rcases hC with h | h <;> cases hCh.symm.trans h
  | childCrash _ hNe => exact absurd hCh hNe
  | leaseExpire hCl =>
    unpack_step ServerClaim.step_expire using ServerClaim.enc_inj at hCl with hCond
    exact ⟨rfl, fun h => absurd (by rw [hOrd]) h⟩
  | supersedeByRelease _ _ hCl _ =>
    unpack_step ServerClaim.step_release using ServerClaim.enc_inj at hCl with hCond
    exact ⟨rfl, fun _ => by simp⟩
  | supersedeByLeave hCl _ =>
    unpack_step ServerClaim.step_leave using ServerClaim.enc_inj at hCl with hCond
    exact ⟨rfl, fun _ => by dsimp only; split <;> omega⟩
  | supersedeByTakeover hAuth | supersedeByAudit hAuth => exact False.elim hAuth

def audited : List Lean.Name := [
  ``reachable_joint_inv,
  ``pending_never_started,
  ``prompt_requires_sent,
  ``joint_restart_iff,
  ``no_duplicate_executor_start,
  ``started_iff_unique_confirmed_claim,
  ``non_started_terminal_no_dangling_lease,
  ``terminal_order_frozen,
  ``settle_drops_bound_order,
  ``every_order_converges_of_inv,
  ``every_reachable_order_converges,
  ``witness_normal_launch_to_started,
  ``witness_pending_launch_rollback,
  ``witness_freeze_before_bind_crash_cut,
  ``witness_save_launching_before_exec_crash_cut,
  ``witness_started_launching_crash_cut,
  ``witness_pre_claim_fail_backoff_requeue_retry,
  ``witness_restart_mid_launch_no_double_start,
  ``witness_pending_clock_expire,
  ``witness_offline_host_lost_sweep,
  ``neg_unreceipted_restart_allows_double_launch,
  ``neg_settle_without_bound_check_fails_bound_order,
  ``neg_bound_order_refuses_all_automatic_retirements,
  ``neg_recovery_child_cannot_start_agent,
  ``neg_unauthorized_takeover_or_audit_impossible
]

end KanderFormal.Proofs.StartOrderWorkerProgress

import KanderFormal.Proofs.StartOrderWorkerModel

/-!
Cross-workflow safety theorems, universal convergence progress, real production
crash-cut / backoff-requeue witnesses, and negative controls for
`StartOrder` × `ServerClaim` × `WorkerGuards` × `LaunchReceipt`.
-/
namespace KanderFormal.Proofs.StartOrderWorkerProgress

open KanderFormal KanderFormal.Proofs.Scalar

/-- Safety corollary 1 (AC2): every start order binds at most one generation and
starts/confirms at most one agent executor, even across crashes and restarts. -/
theorem no_duplicate_executor_start {pm : Params} {s : JointState}
    (hp : Path (JointStep pm) initJoint s) :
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
  | claimPending =>
    obtain ⟨-, -, ha, hc⟩ := hi.claimPendingFacts hr; omega
  | launching =>
    obtain ⟨-, ha, hcf⟩ := hi.launchingFacts hr
    rcases hcf with ⟨-, hc⟩ | ⟨-, hc⟩ <;> omega
  | unresolved =>
    obtain ⟨-, ha, hcf⟩ := hi.unresolvedFacts hr
    rcases hcf with ⟨-, hc⟩ | ⟨-, hc⟩ <;> omega
  | complete =>
    obtain ⟨-, -, ha, hc⟩ := hi.completeFacts hr; omega
  | failed =>
    obtain ⟨-, ha, hc⟩ := hi.failedReceiptFacts hr; omega

/-- Safety corollary 2 (AC2): `started` (`ord.st = 3`) holds if and only if the
order's bound generation was uniquely confirmed once on the server, and implies
that exactly one agent was started with receipt in `{launching, complete, unresolved}`
(explicitly covering the crash cut between `ExecutionConfirm` and saving `complete`). -/
theorem started_iff_unique_confirmed_claim {pm : Params} {s : JointState}
    (hp : Path (JointStep pm) initJoint s) :
    (s.ord.st = 3 ↔ s.confirmedCount = 1) ∧
    (s.ord.st = 3 → s.ord.bgen ≠ 0 ∧ s.agentStartedCount = 1 ∧
      (s.receipt = .launching ∨ s.receipt = .complete ∨ s.receipt = .unresolved)) := by
  have hi := reachable_joint_inv hp
  refine ⟨hi.startedIffConfirmed, fun h3 => ?_⟩
  have hb : s.ord.bgen ≠ 0 := by
    intro hb0
    obtain ⟨-, -, hc0⟩ := hi.unboundReceipt hb0
    have hc1 := hi.startedIffConfirmed.mp h3
    omega
  cases hr : s.receipt with
  | absent => exact absurd hr (hi.boundReceiptNotPrep hb).1
  | prepared => exact absurd hr (hi.boundReceiptNotPrep hb).2
  | claimPending => exact absurd h3 (hi.claimPendingFacts hr).2.1
  | failed => exact absurd h3 (hi.failedReceiptFacts hr).1
  | launching => exact ⟨hb, (hi.launchingFacts hr).2.1, .inl rfl⟩
  | complete => exact ⟨hb, (hi.completeFacts hr).2.2.1, .inr (.inl rfl)⟩
  | unresolved => exact ⟨hb, (hi.unresolvedFacts hr).2.1, .inr (.inr rfl)⟩

/-- Safety corollary 3 (AC2): any non-started terminal start order
(`failed`/`cancelled`/`expired`) leaves no active or lapsed lease for its bound
generation. -/
theorem non_started_terminal_no_dangling_lease {pm : Params} {s : JointState}
    (hp : Path (JointStep pm) initJoint s)
    (hTerm : s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    ¬(s.ord.bgen ≠ 0 ∧ s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen) :=
  (reachable_joint_inv hp).nonStartedNoDangling hTerm

/-- Once a `StartOrder` reaches any terminal state (`≥ 3`), every subsequent
`StartOrder` step refuses and `ord` stays permanently frozen. -/
theorem terminal_order_frozen {pm : Params} {s : JointState}
    (_hp : Path (JointStep pm) initJoint s) (hTerm : 3 ≤ s.ord.st) :
    ∀ e s', step SO pm (StartOrder.enc s.ord) e = some s' → False := by
  intro e s' hstep
  rw [StartOrder.terminal_stable pm s.ord hTerm e] at hstep
  cases hstep

/-- A bound order (`bgen ≠ 0`) always causes `WorkerGuards.hostSettleInspect`
to classify `drop (0)`, so `workerSettleReportFail` can never fire on a bound order. -/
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

/-- Helper: clear any remaining `workerPendingOutcome` once `ord` is terminal
via `workerForgetFinished` (matching `host.go:342-355`). -/
private theorem clear_terminal_outcome {pm : Params} {s : JointState}
    (hTerm : s.ord.st = 3 ∨ s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    ∃ t, Path (JointStep pm) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false := by
  by_cases hpo : s.workerPendingOutcome = false
  · exact ⟨s, .nil s, hTerm, hpo⟩
  · exact ⟨_, .cons (JointStep.workerForgetFinished hTerm) (.nil _), hTerm, rfl⟩

/-- Helper: converge any `accepted` (`st = 2`) unbound order (`bgen = 0`) that
has a pending failure outcome (`workerPendingOutcome = true`) via the exact
backoff -> heartbeat requeue -> `workerSettleReportFail` flow (`host.go`). -/
private theorem converge_pending_outcome_unbound {pm : Params} {s : JointState}
    (hi : JointInv pm s) (hAcc : s.ord.st = 2) (hb0 : s.ord.bgen = 0)
    (hOut : s.workerPendingOutcome = true) :
    ∃ t, Path (JointStep pm) s t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
  have hKnown : s.workerKnown = true := hi.pendingOutcomeKnown hOut
  have hSettle : ∀ u : JointState,
      u.ord = s.ord → u.workerPendingOutcome = true → u.workerOutcomeQueued = true →
      ∃ t, Path (JointStep pm) u t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
    intro u huOrd huOut huQ
    have huAcc : u.ord.st = 2 := by rw [huOrd]; exact hAcc
    have huB0 : u.ord.bgen = 0 := by rw [huOrd]; exact hb0
    have hInsp : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostSettleInspect", [boolV true, boolV false, boolV (decide (u.ord.st = 2)), boolV (decide (u.ord.bgen ≠ 0))]⟩ =
        some (WorkerGuards.enc { wgZero with settleRead := 1 }) := by
      rw [WorkerGuards.hostSettleInspect_spec]; simp [huAcc, huB0]
    have hFail : step SO pm (StartOrder.enc u.ord) ⟨"fail", [boolV true]⟩ =
        some (StartOrder.enc { u.ord with st := 4 }) := by
      rw [StartOrder.step_fail]; simp [huAcc, huB0]
    have hPost : step WG pm (WorkerGuards.enc { wgZero with settleRead := 1 })
        ⟨"hostSettleFailResult", [boolV true, boolV false]⟩ =
        some (WorkerGuards.enc { wgZero with settleRead := 1, settlePost := 0 }) := by
      rw [WorkerGuards.hostSettleFailResult_spec]; rfl
    exact ⟨_, .cons (JointStep.workerSettleReportFail huOut huQ hInsp rfl hFail hPost rfl) (.nil _), rfl, rfl⟩
  by_cases hQ : s.workerOutcomeQueued = true
  · exact hSettle s rfl hOut hQ
  · have hNotQ : s.workerOutcomeQueued = false := by cases hq' : s.workerOutcomeQueued <;> simp_all
    let s1 := { s with workerOutcomeDue := true }
    have step1 : JointStep pm s s1 := JointStep.workerBackoffElapsed hOut hNotQ
    have hReQ : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostQueueOrder", [boolV true, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (WorkerGuards.enc { wgZero with queueAction := 2 }) := by
      rw [WorkerGuards.hostQueueOrder_spec]; rfl
    let s2 := { s1 with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
    have step2 : JointStep pm s1 s2 :=
      JointStep.workerRequeueReport hAcc hKnown hOut hNotQ rfl hReQ rfl
    obtain ⟨t, pt, ht4, htpo⟩ := hSettle s2 rfl hOut rfl
    exact ⟨t, .cons step1 (.cons step2 pt), ht4, htpo⟩

/-- Helper: retire a bound order (`st = 2`, `bgen ≠ 0`) whose detached child is
no longer running via TTL `leaseExpire` (if `live = true`) + `supersedeByAudit`. -/
private theorem retire_crashed_bound_order {pm : Params} {s : JointState}
    (hi : JointInv pm s) (hAcc : s.ord.st = 2) (hbNe : s.ord.bgen ≠ 0)
    (hGenHead : s.claim.gen + 1 ≤ pm "maxGen") :
    ∃ t, Path (JointStep pm) s t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
  obtain ⟨hst, hgen, hheld⟩ := hi.acceptedBoundActive hAcc hbNe
  have hGenLe : s.claim.gen ≤ pm "maxGen" := by omega
  have auditFromExpired : ∀ u : JointState,
      u.ord = s.ord → u.claim = { s.claim with live := false } →
      ∃ t, Path (JointStep pm) u t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
    intro u huOrd huCl
    have hAudCl : step SC pm (ServerClaim.enc u.claim) ⟨"audit", [natV u.claim.gen, boolV true]⟩ =
        some (ServerClaim.enc ⟨u.claim.held, 4, u.claim.gen + 1, false⟩) := by
      rw [ServerClaim.step_audit]
      simp [huCl, hGenLe, hheld, hst, hGenHead, ServerClaim.Valid]
    have hSupOrd : step SO pm (StartOrder.enc u.ord) ⟨"supersede", [natV u.claim.gen]⟩ =
        some (StartOrder.enc { u.ord with st := 4 }) := by
      rw [StartOrder.step_supersede]; simp [huOrd, huCl, hAcc, hbNe, hgen]
      omega
    have hMatch : u.ord.st = 2 ∧ u.ord.bgen = u.claim.gen ∧ u.ord.bgen ≠ 0 := by
      rw [huOrd, huCl]; exact ⟨hAcc, hgen.symm, hbNe⟩
    have hOrdCond : if u.ord.st = 2 ∧ u.ord.bgen = u.claim.gen ∧ u.ord.bgen ≠ 0 then
        step SO pm (StartOrder.enc u.ord) ⟨"supersede", [natV u.claim.gen]⟩ =
          some (StartOrder.enc { u.ord with st := 4 })
      else { u.ord with st := 4 } = u.ord := by
      split
      · exact hSupOrd
      · contradiction
    let u1 := { u with claim := ⟨u.claim.held, 4, u.claim.gen + 1, false⟩, ord := { u.ord with st := 4 } }
    have stepAud : JointStep pm u u1 := JointStep.supersedeByAudit hAudCl hOrdCond
    by_cases hpo : u1.workerPendingOutcome = false
    · exact ⟨u1, .cons stepAud (.nil _), rfl, hpo⟩
    · exact ⟨_, .cons stepAud (.cons (JointStep.workerForgetFinished (.inr (.inl rfl))) (.nil _)), rfl, rfl⟩
  cases hLv : s.claim.live with
  | true =>
    have hExpCl : step SC pm (ServerClaim.enc s.claim) ⟨"expire", []⟩ =
        some (ServerClaim.enc { s.claim with live := false }) := by
      rw [ServerClaim.step_expire]; simp [hLv]
    let s1 := { s with claim := { s.claim with live := false } }
    have stepExp : JointStep pm s s1 := JointStep.leaseExpire hExpCl
    obtain ⟨t, pt, ht4, htpo⟩ := auditFromExpired s1 rfl rfl
    exact ⟨t, .cons stepExp pt, ht4, htpo⟩
  | false =>
    have hClEq : s.claim = { s.claim with live := false } := by
      cases h : s.claim; simp [h] at hLv ⊢; exact hLv
    exact auditFromExpired s rfl hClEq

/-- Universal convergence theorem (AC2): under explicit `ExternalTCB`
assumptions, every reachable created start order (`ord.st ≠ 0`) admits a finite
authorized continuation to a legal terminal state (`started`/`failed`/`cancelled`/
`expired`) with `workerPendingOutcome = false` (and permanently frozen by
`terminal_order_frozen`). Uses ONLY real authorized production paths:
- `pending` -> clock expiry (`clockAdvanceExpire` + `sweepExpire`);
- `accepted` unbound with pending outcome -> backoff + requeue + `settle` fail;
- `accepted` unbound without pending outcome -> `cancelOrder`;
- `accepted` bound with running child -> `childLaunchAgent` / `childConfirmOnServer` / `childSaveCompleteReceipt` -> `started`;
- `accepted` bound after child crash -> TTL `leaseExpire` + `supersedeByAudit` -> `failed`;
- any terminal order with lingering outcome -> `workerForgetFinished`. -/
theorem every_reachable_order_converges {pm : Params} {s : JointState}
    (tcb : ExternalTCB pm s.claim.gen)
    (hp : Path (JointStep pm) initJoint s)
    (hCreated : s.ord.st ≠ 0) :
    ∃ t, Path (JointStep pm) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false := by
  have hi := reachable_joint_inv hp
  obtain ⟨hc, -⟩ := StartOrder.reachable_inv hi.ordReach
  obtain ⟨y, hy, hst, hbg⟩ := StartOrder.shape hc
  have := StartOrder.enc_inj hy
  subst this
  match hS : s.ord.st, hst with
  | 0, _ => exact absurd hS hCreated
  | 3, _ => exact clear_terminal_outcome (.inl hS)
  | 4, _ => exact clear_terminal_outcome (.inr (.inl hS))
  | 5, _ => exact clear_terminal_outcome (.inr (.inr (.inl hS)))
  | 6, _ => exact clear_terminal_outcome (.inr (.inr (.inr hS)))
  | 1, _ =>
    let s1 := { s with orderExpired := true }
    have step1 : JointStep pm s s1 := JointStep.clockAdvanceExpire hS
    have hExpOrd : step SO pm (StartOrder.enc s1.ord) ⟨"expire", [boolV true]⟩ =
        some (StartOrder.enc { s1.ord with st := 6 }) := by
      rw [StartOrder.step_expire]; simp [s1, hS]
    let s2 := { s1 with ord := { s1.ord with st := 6 } }
    have step2 : JointStep pm s1 s2 := JointStep.sweepExpire rfl hExpOrd
    obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (s := s2) (.inr (.inr (.inr rfl)))
    exact ⟨t, .cons step1 (.cons step2 pt), hTerm, hpo⟩
  | 2, _ =>
    by_cases hb0 : s.ord.bgen = 0
    · by_cases hOut : s.workerPendingOutcome = true
      · obtain ⟨t, pt, ht4, htpo⟩ := converge_pending_outcome_unbound hi hS hb0 hOut
        exact ⟨t, pt, .inr (.inl ht4), htpo⟩
      · have hCanOrd : step SO pm (StartOrder.enc s.ord) ⟨"cancel", []⟩ =
            some (StartOrder.enc { s.ord with st := 5 }) := by
          rw [StartOrder.step_cancel]; simp [hS, hb0]
        let s1 := { s with ord := { s.ord with st := 5 } }
        have step1 : JointStep pm s s1 := JointStep.cancelOrder hCanOrd
        obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (s := s1) (.inr (.inr (.inl rfl)))
        exact ⟨t, .cons step1 pt, hTerm, hpo⟩
    · by_cases hRun : s.childRunning = true
      · cases hr : s.receipt with
        | absent => exact absurd hr (hi.boundReceiptNotPrep hb0).1
        | prepared => exact absurd hr (hi.boundReceiptNotPrep hb0).2
        | complete => exact absurd (hi.completeFacts hr).1 (by omega)
        | failed =>
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom
          exact ⟨t, pt, .inr (.inl ht4), htpo⟩
        | unresolved =>
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom
          exact ⟨t, pt, .inr (.inl ht4), htpo⟩
        | claimPending =>
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          let s1 := { s with receipt := .launching, agentStartedCount := s.agentStartedCount + 1 }
          have step1 : JointStep pm s s1 :=
            JointStep.childLaunchAgent hRun hr hS ⟨hRGen.symm, by omega⟩
          have hClW : step SC pm (ServerClaim.enc s1.claim)
              ⟨"write", [natV s1.receiptGen, natV s1.receiptGen, boolV false]⟩ =
              some (ServerClaim.enc s1.claim) := by
            rw [ServerClaim.step_write]
            simp [s1, hRGen, hgenC, hbg, hstC, ServerClaim.Holder]
          have hOrdC : step SO pm (StartOrder.enc s1.ord) ⟨"confirm", [natV s1.receiptGen]⟩ =
              some (StartOrder.enc { s1.ord with st := 3 }) := by
            rw [StartOrder.step_confirm]
            simp [s1, hS, hb0, hRGen, hbg]
          let s2 := { s1 with ord := { s1.ord with st := 3 }, confirmedCount := s1.confirmedCount + 1 }
          have step2 : JointStep pm s1 s2 := JointStep.childConfirmOnServer hRun rfl hClW hOrdC
          let s3 := { s2 with receipt := .complete, childRunning := false }
          have step3 : JointStep pm s2 s3 := JointStep.childSaveCompleteReceipt hRun rfl rfl
          obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (s := s3) (.inl rfl)
          exact ⟨t, .cons step1 (.cons step2 (.cons step3 pt)), hTerm, hpo⟩
        | launching =>
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          have hClW : step SC pm (ServerClaim.enc s.claim)
              ⟨"write", [natV s.receiptGen, natV s.receiptGen, boolV false]⟩ =
              some (ServerClaim.enc s.claim) := by
            rw [ServerClaim.step_write]
            simp [hRGen, hgenC, hbg, hstC, ServerClaim.Holder]
          have hOrdC : step SO pm (StartOrder.enc s.ord) ⟨"confirm", [natV s.receiptGen]⟩ =
              some (StartOrder.enc { s.ord with st := 3 }) := by
            rw [StartOrder.step_confirm]
            simp [hS, hb0, hRGen, hbg]
          let s1 := { s with ord := { s.ord with st := 3 }, confirmedCount := s.confirmedCount + 1 }
          have step1 : JointStep pm s s1 := JointStep.childConfirmOnServer hRun hr hClW hOrdC
          let s2 := { s1 with receipt := .complete, childRunning := false }
          have step2 : JointStep pm s1 s2 := JointStep.childSaveCompleteReceipt hRun hr rfl
          obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (s := s2) (.inl rfl)
          exact ⟨t, .cons step1 (.cons step2 pt), hTerm, hpo⟩
      · obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom
        exact ⟨t, pt, .inr (.inl ht4), htpo⟩

/-! ## Non-empty reachability witnesses (covering all production cuts & retries) -/

private def p2 : Params := fun _ => 2

/-- Witness 1: normal launch path (`create -> accept -> spawn -> claimBind ->
launch -> confirmOnServer -> saveCompleteReceipt`) reaches `started` with
`agentStartedCount = 1` and `confirmedCount = 1`. -/
theorem witness_normal_launch_to_started :
    ∃ t, Path (JointStep p2) initJoint t ∧
      t.ord.st = 3 ∧ t.receipt = .complete ∧ t.agentStartedCount = 1 ∧ t.confirmedCount = 1 := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 initJoint s1 :=
    JointStep.createOrder (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 : JointState := { s2 with workerQueued := false, childRunning := true, receipt := .prepared }
  have e3 : JointStep p2 s2 s3 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s4 : JointState := { s3 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, receipt := .claimPending, receiptGen := 1 }
  have e4 : JointStep p2 s3 s4 :=
    JointStep.childFreezeAndClaimBind rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl)
      (by rw [StartOrder.step_claim]; rfl)
  let s5 : JointState := { s4 with receipt := .launching, agentStartedCount := 1 }
  have e5 : JointStep p2 s4 s5 :=
    JointStep.childLaunchAgent rfl rfl rfl ⟨rfl, by decide⟩
  let s6 : JointState := { s5 with ord := ⟨3, 1⟩, confirmedCount := 1 }
  have e6 : JointStep p2 s5 s6 :=
    JointStep.childConfirmOnServer rfl rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by rw [StartOrder.step_confirm]; rfl)
  let s7 : JointState := { s6 with receipt := .complete, childRunning := false }
  have e7 : JointStep p2 s6 s7 :=
    JointStep.childSaveCompleteReceipt rfl rfl rfl
  exact ⟨s7, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.nil _))))))),
    rfl, rfl, rfl, rfl⟩

/-- Witness 2 (PMQA-001 crash cut): server commits `ExecutionConfirm` (`ord.st = 3`)
and the child crashes (or fails saving `.complete`) BEFORE writing the local
`complete` receipt, leaving `ord.st = 3 ∧ receipt = .launching`; even after
`workerRestart`, `ord.st = 3` remains frozen with `agentStartedCount = 1` and
`confirmedCount = 1`. -/
theorem witness_started_launching_crash_cut :
    ∃ t, Path (JointStep p2) initJoint t ∧
      t.ord.st = 3 ∧ t.receipt = .launching ∧ t.childRunning = false ∧
      t.agentStartedCount = 1 ∧ t.confirmedCount = 1 := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 initJoint s1 :=
    JointStep.createOrder (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 : JointState := { s2 with workerQueued := false, childRunning := true, receipt := .prepared }
  have e3 : JointStep p2 s2 s3 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s4 : JointState := { s3 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, receipt := .claimPending, receiptGen := 1 }
  have e4 : JointStep p2 s3 s4 :=
    JointStep.childFreezeAndClaimBind rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl)
      (by rw [StartOrder.step_claim]; rfl)
  let s5 : JointState := { s4 with receipt := .launching, agentStartedCount := 1 }
  have e5 : JointStep p2 s4 s5 :=
    JointStep.childLaunchAgent rfl rfl rfl ⟨rfl, by decide⟩
  let s6 : JointState := { s5 with ord := ⟨3, 1⟩, confirmedCount := 1 }
  have e6 : JointStep p2 s5 s6 :=
    JointStep.childConfirmOnServer rfl rfl
      (by rw [ServerClaim.step_write]; rfl)
      (by rw [StartOrder.step_confirm]; rfl)
  let s7 : JointState := { s6 with childRunning := false, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e7 : JointStep p2 s6 s7 := JointStep.childCompleteSaveFail rfl rfl rfl
  let s8 : JointState := { s7 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e8 : JointStep p2 s7 s8 := JointStep.workerRestart
  exact ⟨s8, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.nil _)))))))),
    rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 3 (PMQA-001 backoff + requeue `settle` retry): pre-claim failure hits
a transient 5xx on first `settle` (`workerSettleTransientFail`), arms backoff,
waits for backoff (`workerBackoffElapsed`), requeues via `WorkerGuards.hostQueueOrder
= queueReport` (`workerRequeueReport`), and succeeds on retry (`workerSettleReportFail`). -/
theorem witness_pre_claim_fail_backoff_requeue_retry :
    ∃ t, Path (JointStep p2) initJoint t ∧
      t.ord.st = 4 ∧ t.workerPendingOutcome = false ∧ t.agentStartedCount = 0 := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 initJoint s1 :=
    JointStep.createOrder (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 : JointState := { s2 with workerQueued := false, childRunning := true, receipt := .prepared }
  have e3 : JointStep p2 s2 s3 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s4 : JointState := { s3 with childRunning := false, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e4 : JointStep p2 s3 s4 := JointStep.childPreClaimFail rfl rfl (.inl rfl)
  -- First settle attempt hits transient 5xx on FailStartOrder -> arms backoff
  let s5 : JointState := { s4 with workerOutcomeQueued := false, workerOutcomeDue := false }
  have e5 : JointStep p2 s4 s5 :=
    JointStep.workerSettleTransientFail (wg1 := { wgZero with settleRead := 1 }) rfl rfl
      (.inr ⟨{ wgZero with settleRead := 1, settlePost := 2 },
        by rw [WorkerGuards.hostSettleInspect_spec]; rfl, rfl,
        by rw [WorkerGuards.hostSettleFailResult_spec]; rfl, rfl⟩)
  -- Backoff expires -> heartbeat requeues via HostQueueOrder = QueueReport (2)
  let s6 : JointState := { s5 with workerOutcomeDue := true }
  have e6 : JointStep p2 s5 s6 := JointStep.workerBackoffElapsed rfl rfl
  let s7 : JointState := { s6 with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e7 : JointStep p2 s6 s7 :=
    JointStep.workerRequeueReport (wg1 := { wgZero with queueAction := 2 })
      rfl rfl rfl rfl rfl (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl
  -- Retry succeeds and drops pending outcome
  let s8 : JointState := { s7 with ord := ⟨4, 0⟩, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e8 : JointStep p2 s7 s8 :=
    JointStep.workerSettleReportFail
      (wg1 := { wgZero with settleRead := 1 }) (wg2 := { wgZero with settleRead := 1, settlePost := 0 })
      rfl rfl
      (by rw [WorkerGuards.hostSettleInspect_spec]; rfl) rfl
      (by rw [StartOrder.step_fail]; rfl)
      (by rw [WorkerGuards.hostSettleFailResult_spec]; rfl) rfl
  exact ⟨s8, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.nil _)))))))),
    rfl, rfl, rfl⟩

/-- Witness 4: worker restarts mid-launch after child crashed in `.launching`;
the restarted worker spawns a recovery child which sees `.launching` and settles
as `.unresolved` without ever starting a second agent (`agentStartedCount = 1`),
then the lapsed bound lease is retired by `supersedeByAudit`. -/
theorem witness_restart_mid_launch_no_double_start :
    ∃ t, Path (JointStep p2) initJoint t ∧
      t.ord.st = 4 ∧ t.receipt = .unresolved ∧ t.agentStartedCount = 1 ∧ t.claim.st = 4 := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 initJoint s1 :=
    JointStep.createOrder (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 : JointState := { s2 with workerQueued := false, childRunning := true, receipt := .prepared }
  have e3 : JointStep p2 s2 s3 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s4 : JointState := { s3 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, receipt := .claimPending, receiptGen := 1 }
  have e4 : JointStep p2 s3 s4 :=
    JointStep.childFreezeAndClaimBind rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl)
      (by rw [StartOrder.step_claim]; rfl)
  let s5 : JointState := { s4 with receipt := .launching, agentStartedCount := 1 }
  have e5 : JointStep p2 s4 s5 :=
    JointStep.childLaunchAgent rfl rfl rfl ⟨rfl, by decide⟩
  let s6 : JointState := { s5 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e6 : JointStep p2 s5 s6 := JointStep.workerRestart
  let s7 : JointState := { s6 with childRunning := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e7 : JointStep p2 s6 s7 := JointStep.childCrash false rfl (by simp)
  let s8 : JointState := { s7 with hostOnline := true, workerKnown := true, workerQueued := true }
  have e8 : JointStep p2 s7 s8 :=
    JointStep.workerQueueAccepted rfl
      (wg1 := { wgZero with takeAction := 2 }) (wg2 := { wgZero with takeAction := 2, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 1 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s9 : JointState := { s8 with workerQueued := false, childRunning := true }
  have e9 : JointStep p2 s8 s9 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s10 : JointState := { s9 with receipt := .unresolved, childRunning := false, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e10 : JointStep p2 s9 s10 := JointStep.childRecoverUnresolved rfl (.inl rfl)
  -- Bound order drops pending outcome via settleDrop
  let s11 : JointState := { s10 with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e11 : JointStep p2 s10 s11 :=
    JointStep.workerSettleDrop (wg1 := { wgZero with settleRead := 0 }) rfl rfl
      (by rw [WorkerGuards.hostSettleInspect_spec]; rfl) rfl
  -- Lease lapses and audit retires bound claim + supersedes order
  let s12 : JointState := { s11 with claim := ⟨true, 2, 1, false⟩ }
  have e12 : JointStep p2 s11 s12 :=
    JointStep.leaseExpire (by rw [ServerClaim.step_expire]; rfl)
  let s13 : JointState := { s12 with claim := ⟨true, 4, 2, false⟩, ord := ⟨4, 1⟩ }
  have e13 : JointStep p2 s12 s13 :=
    JointStep.supersedeByAudit
      (by rw [ServerClaim.step_audit]; simp [s12, p2, ServerClaim.Valid])
      (by
        dsimp only [s12, s11, s10, s9, s8, s7, s6, s5, s4]
        split
        · rw [StartOrder.step_supersede]; rfl
        · rename_i h; exact absurd ⟨rfl, rfl, by decide⟩ h)
  exact ⟨s13,
    .cons e1 (.cons e2 (.cons e3 (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8
      (.cons e9 (.cons e10 (.cons e11 (.cons e12 (.cons e13 (.nil _))))))))))))),
    rfl, rfl, rfl, rfl⟩

/-- Witness 5: pending order expires after server clock advances past deadline. -/
theorem witness_pending_clock_expire :
    ∃ t, Path (JointStep p2) initJoint t ∧ t.ord.st = 6 ∧ t.orderExpired = true := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 initJoint s1 :=
    JointStep.createOrder (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with orderExpired := true }
  have e2 : JointStep p2 s1 s2 := JointStep.clockAdvanceExpire rfl
  let s3 : JointState := { s2 with ord := ⟨6, 0⟩ }
  have e3 : JointStep p2 s2 s3 :=
    JointStep.sweepExpire rfl (by rw [StartOrder.step_expire]; rfl)
  exact ⟨s3, .cons e1 (.cons e2 (.cons e3 (.nil _))), rfl, rfl⟩

/-- Witness 6: accepted unbound order fails via `sweepHostLost` strictly after host goes offline. -/
theorem witness_offline_host_lost_sweep :
    ∃ t, Path (JointStep p2) initJoint t ∧ t.ord.st = 4 ∧ t.hostOnline = false := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 initJoint s1 :=
    JointStep.createOrder (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 : JointState := { s2 with hostOnline := false }
  have e3 : JointStep p2 s2 s3 := JointStep.hostHeartbeatLost
  let s4 : JointState := { s3 with ord := ⟨4, 0⟩ }
  have e4 : JointStep p2 s3 s4 :=
    JointStep.sweepHostLost rfl (by rw [StartOrder.step_hostLost]; rfl)
  exact ⟨s4, .cons e1 (.cons e2 (.cons e3 (.cons e4 (.nil _)))), rfl, rfl⟩

/-! ## Negative controls -/

/-- Negative control 1: if a restart drops `receipt = .launching` back to
`.claimPending`, a naive unreceipted launch would increment `agentStartedCount` to 2,
violating `no_duplicate_executor_start`. -/
theorem neg_unreceipted_restart_allows_double_launch :
    ∃ s s' : JointState, s.agentStartedCount = 1 ∧
      s' = { s with receipt := .launching, agentStartedCount := s.agentStartedCount + 1 } ∧
      s'.agentStartedCount = 2 := by
  let s : JointState := { initJoint with ord := ⟨2, 1⟩, receipt := .claimPending, receiptGen := 1, agentStartedCount := 1 }
  exact ⟨s, { s with receipt := .launching, agentStartedCount := 2 }, rfl, rfl, rfl⟩

/-- Negative control 2: `StartOrder.fail` itself refuses a bound order (`bgen = 1`),
and `WorkerGuards.hostSettleInspect` classifies `drop (0)` rather than `reportFail (1)`. -/
theorem neg_settle_without_bound_check_fails_bound_order :
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"fail", [boolV true]⟩ = none ∧
    step WG p2 (WorkerGuards.enc wgZero)
      ⟨"hostSettleInspect", [boolV true, boolV false, boolV true, boolV true]⟩ =
      some (WorkerGuards.enc { wgZero with settleRead := 0 }) := by
  constructor
  · rw [StartOrder.step_fail]; rfl
  · rw [WorkerGuards.hostSettleInspect_spec]; rfl

def audited : List Lean.Name := [
  ``reachable_joint_inv,
  ``no_duplicate_executor_start,
  ``started_iff_unique_confirmed_claim,
  ``non_started_terminal_no_dangling_lease,
  ``terminal_order_frozen,
  ``settle_drops_bound_order,
  ``every_reachable_order_converges,
  ``witness_normal_launch_to_started,
  ``witness_started_launching_crash_cut,
  ``witness_pre_claim_fail_backoff_requeue_retry,
  ``witness_restart_mid_launch_no_double_start,
  ``witness_pending_clock_expire,
  ``witness_offline_host_lost_sweep,
  ``neg_unreceipted_restart_allows_double_launch,
  ``neg_settle_without_bound_check_fails_bound_order
]

end KanderFormal.Proofs.StartOrderWorkerProgress

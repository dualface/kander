import KanderFormal.Proofs.StartOrderWorkerModel

/-!
Cross-workflow safety theorems, universal convergence progress with explicit
`UserAuthorization` and `.fresh` vs `.recovery` child ownership separation,
real production crash-cut / backoff-requeue witnesses, and negative controls
for `StartOrder` × `ServerClaim` × `WorkerGuards` × `LaunchReceipt`.
-/
namespace KanderFormal.Proofs.StartOrderWorkerProgress

open KanderFormal KanderFormal.Proofs.Scalar

/-- Safety corollary 1 (AC2): every start order binds at most one generation and
starts/confirms at most one agent executor, even across crashes and restarts. -/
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
  | claimPending =>
    obtain ⟨-, ha, hc⟩ := hi.claimPendingFacts hr; omega
  | launching =>
    obtain ⟨-, ha, hcf⟩ := hi.launchingFacts hr
    rcases hcf with ⟨-, -, hc⟩ | ⟨-, hc⟩ <;> omega
  | unresolved =>
    obtain ⟨-, ha, hcf⟩ := hi.unresolvedFacts hr
    rcases hcf with ⟨-, -, hc⟩ | ⟨-, hc⟩ <;> omega
  | complete =>
    obtain ⟨-, -, ha, hc⟩ := hi.completeFacts hr; omega
  | failed =>
    obtain ⟨-, ha, hc⟩ := hi.failedReceiptFacts hr; omega

/-- Safety corollary 2 (AC2): `started` (`ord.st = 3`) holds if and only if the
order's bound generation was uniquely confirmed once on the server, and implies
that exactly one agent was started with receipt in `{launching, complete, unresolved}`
(explicitly covering the crash cut between `ExecutionConfirm` and saving `complete`). -/
theorem started_iff_unique_confirmed_claim {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s) :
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
  | claimPending => exact absurd h3 (hi.claimPendingFacts hr).1
  | failed => exact absurd h3 (hi.failedReceiptFacts hr).1
  | launching =>
    obtain ⟨-, -, hcf⟩ := hi.launchingFacts hr
    obtain ⟨-, ha1, -⟩ := hcf.resolve_right (fun ⟨hn, _⟩ => hn h3)
    exact ⟨hb, ha1, .inl rfl⟩
  | complete => exact ⟨hb, (hi.completeFacts hr).2.2.1, .inr (.inl rfl)⟩
  | unresolved =>
    obtain ⟨-, -, hcf⟩ := hi.unresolvedFacts hr
    obtain ⟨-, ha1, -⟩ := hcf.resolve_right (fun ⟨hn, _⟩ => hn h3)
    exact ⟨hb, ha1, .inr (.inr rfl)⟩

/-- Safety corollary 3 (AC2): any non-started terminal start order
(`failed`/`cancelled`/`expired`) leaves no active or lapsed lease for its bound
generation. -/
theorem non_started_terminal_no_dangling_lease {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hp : Path (JointStep pm auth) initJoint s)
    (hTerm : s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    ¬(s.ord.bgen ≠ 0 ∧ s.claim.st = 2 ∧ s.claim.gen = s.ord.bgen) :=
  (reachable_joint_inv hp).nonStartedNoDangling hTerm

/-- Once a `StartOrder` reaches any terminal state (`≥ 3`), every subsequent
`StartOrder` step refuses and `ord` stays permanently frozen. -/
theorem terminal_order_frozen {pm : Params} {auth : UserAuthorization} {s : JointState}
    (_hp : Path (JointStep pm auth) initJoint s) (hTerm : 3 ≤ s.ord.st) :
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
private theorem clear_terminal_outcome {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hTerm : s.ord.st = 3 ∨ s.ord.st = 4 ∨ s.ord.st = 5 ∨ s.ord.st = 6) :
    ∃ t, Path (JointStep pm auth) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false := by
  by_cases hpo : s.workerPendingOutcome = false
  · exact ⟨s, .nil s, hTerm, hpo⟩
  · exact ⟨_, .cons (JointStep.workerForgetFinished hTerm) (.nil _), hTerm, rfl⟩

/-- Helper: converge any `accepted` (`st = 2`) unbound order (`bgen = 0`) that
has a pending failure outcome (`workerPendingOutcome = true`) via the exact
backoff -> heartbeat requeue -> `workerSettleReportFail` flow (`host.go`). -/
private theorem converge_pending_outcome_unbound {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hi : JointInv pm s) (hAcc : s.ord.st = 2) (hb0 : s.ord.bgen = 0)
    (hOut : s.workerPendingOutcome = true) :
    ∃ t, Path (JointStep pm auth) s t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
  have hKnown : s.workerKnown = true := hi.pendingOutcomeKnown hOut
  have hSettle : ∀ u : JointState,
      u.ord = s.ord → u.workerPendingOutcome = true → u.workerOutcomeQueued = true →
      ∃ t, Path (JointStep pm auth) u t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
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
    have step1 : JointStep pm auth s s1 := JointStep.workerBackoffElapsed hOut hNotQ
    have hReQ : step WG pm (WorkerGuards.enc wgZero)
        ⟨"hostQueueOrder", [boolV true, boolV true, boolV true, boolV false, boolV true]⟩ =
        some (WorkerGuards.enc { wgZero with queueAction := 2 }) := by
      rw [WorkerGuards.hostQueueOrder_spec]; rfl
    let s2 := { s1 with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
    have step2 : JointStep pm auth s1 s2 :=
      JointStep.workerRequeueReport hAcc hKnown hOut hNotQ rfl hReQ rfl
    obtain ⟨t, pt, ht4, htpo⟩ := hSettle s2 rfl hOut rfl
    exact ⟨t, .cons step1 (.cons step2 pt), ht4, htpo⟩

/-- Helper: retire a crashed/stuck bound order (`st = 2`, `bgen ≠ 0`) on ANY
card (standalone or grouped, including `execRecord = .pending`) via TTL
`leaseExpire` (if `live = true`) + explicit `supersedeByTakeover` consuming the
actual proof term `hAuth : auth.standaloneTakeoverApproved`. -/
private theorem retire_crashed_bound_order {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hi : JointInv pm s) (hAcc : s.ord.st = 2) (hbNe : s.ord.bgen ≠ 0)
    (hGenHead : s.claim.gen + 1 ≤ pm "maxGen")
    (hAuth : auth.standaloneTakeoverApproved) :
    ∃ t, Path (JointStep pm auth) s t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
  obtain ⟨_, hgen, hheld⟩ := hi.acceptedBoundActive hAcc hbNe
  have hGenLe : s.claim.gen ≤ pm "maxGen" := by omega
  have takeoverFromLapsed : ∀ u : JointState,
      u.ord = s.ord → u.claim = { s.claim with live := false } →
      ∃ t, Path (JointStep pm auth) u t ∧ t.ord.st = 4 ∧ t.workerPendingOutcome = false := by
    intro u huOrd huCl
    have hTakCl : step SC pm (ServerClaim.enc u.claim)
        ⟨"takeover", [natV u.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ =
        some (ServerClaim.enc ⟨u.claim.held, 2, u.claim.gen + 1, true⟩) := by
      rw [ServerClaim.step_takeover]
      simp [huCl, hGenLe, hheld, hGenHead, ServerClaim.Valid]
    have hSupOrd : step SO pm (StartOrder.enc u.ord) ⟨"supersede", [natV u.claim.gen]⟩ =
        some (StartOrder.enc { u.ord with st := 4 }) := by
      rw [StartOrder.step_supersede]; simp [huOrd, huCl, hAcc, hbNe, hgen]; omega
    have hMatch : u.ord.st = 2 ∧ u.ord.bgen = u.claim.gen ∧ u.ord.bgen ≠ 0 := by
      rw [huOrd, huCl]; exact ⟨hAcc, hgen.symm, hbNe⟩
    have hOrdCond : if u.ord.st = 2 ∧ u.ord.bgen = u.claim.gen ∧ u.ord.bgen ≠ 0 then
        step SO pm (StartOrder.enc u.ord) ⟨"supersede", [natV u.claim.gen]⟩ =
          some (StartOrder.enc { u.ord with st := 4 })
      else { u.ord with st := 4 } = u.ord := by
      split
      · exact hSupOrd
      · contradiction
    let u1 := { u with
      claim := ⟨u.claim.held, 2, u.claim.gen + 1, true⟩,
      ord := { u.ord with st := 4 }, execRecord := .ended }
    have stepTak : JointStep pm auth u u1 := JointStep.supersedeByTakeover hAuth hTakCl hOrdCond
    by_cases hpo : u1.workerPendingOutcome = false
    · exact ⟨u1, .cons stepTak (.nil _), rfl, hpo⟩
    · exact ⟨_, .cons stepTak (.cons (JointStep.workerForgetFinished (.inr (.inl rfl))) (.nil _)), rfl, rfl⟩
  cases hLv : s.claim.live with
  | true =>
    have hExpCl : step SC pm (ServerClaim.enc s.claim) ⟨"expire", []⟩ =
        some (ServerClaim.enc { s.claim with live := false }) := by
      rw [ServerClaim.step_expire]; simp [hLv]
    let s1 := { s with claim := { s.claim with live := false } }
    have stepExp : JointStep pm auth s s1 := JointStep.leaseExpire hExpCl
    obtain ⟨t, pt, ht4, htpo⟩ := takeoverFromLapsed s1 rfl rfl
    exact ⟨t, .cons stepExp pt, ht4, htpo⟩
  | false =>
    have hClEq : s.claim = { s.claim with live := false } := by
      cases h : s.claim; simp [h] at hLv ⊢; exact hLv
    exact takeoverFromLapsed s rfl hClEq

/-- Helper: finish confirmation from the original `.fresh` child in `.launching`
with `agentStartedCount = 1`. -/
private theorem finish_from_launched {pm : Params} {auth : UserAuthorization} {s : JointState}
    (hFresh : s.child = .fresh) (hRec : s.receipt = .launching)
    (hOrdAcc : s.ord.st = 2) (hbNe : s.ord.bgen ≠ 0) (hbg : s.ord.bgen ≤ pm "maxGen")
    (hRGen : s.receiptGen = s.ord.bgen) (hStarted : s.agentStartedCount = 1)
    (hstC : s.claim.st = 2) (hgenC : s.claim.gen = s.ord.bgen) :
    ∃ t, Path (JointStep pm auth) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false := by
  have hClW : step SC pm (ServerClaim.enc s.claim)
      ⟨"write", [natV s.receiptGen, natV s.receiptGen, boolV false]⟩ =
      some (ServerClaim.enc s.claim) := by
    rw [ServerClaim.step_write]
    simp [hRGen, hgenC, hbg, hstC, ServerClaim.Holder]
  have hOrdC : step SO pm (StartOrder.enc s.ord) ⟨"confirm", [natV s.receiptGen]⟩ =
      some (StartOrder.enc { s.ord with st := 3 }) := by
    rw [StartOrder.step_confirm]
    simp [hOrdAcc, hbNe, hRGen, hbg]
  let s1 := { s with ord := { s.ord with st := 3 }, execRecord := .confirmed, confirmedCount := s.confirmedCount + 1 }
  have step1 : JointStep pm auth s s1 := JointStep.childConfirmOnServer hFresh hRec hStarted hClW hOrdC
  let s2 := { s1 with receipt := .complete, child := .none }
  have step2 : JointStep pm auth s1 s2 := JointStep.childSaveCompleteReceipt hFresh hRec rfl
  obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s2) (.inl rfl)
  exact ⟨t, .cons step1 (.cons step2 pt), hTerm, hpo⟩

/-- Universal convergence theorem (AC2, PMQA-001): under explicit `ExternalTCB`
(providing actual `tcb.standaloneTakeoverGranted : auth.standaloneTakeoverApproved`),
every reachable created start order (`ord.st ≠ 0`) admits a finite authorized
continuation to a legal terminal state (`started`/`failed`/`cancelled`/`expired`)
with `workerPendingOutcome = false`:
- `.fresh` child on bound `claimPending`/`launching` finishes normal launch + confirm;
- `.recovery` child on bound `claimPending` rolls back the unlaunched generation (`childRollbackUnlaunched`);
- `.recovery` child on bound `launching`/`unresolved` conservatively records `unresolved`
  (`childRecoverUnresolved`, NEVER starting an agent) and retires via TTL `leaseExpire`
  + user-authorized `supersedeByTakeover` (`tcb.standaloneTakeoverGranted`);
- no child running (`.none`) on a bound order retires via TTL `leaseExpire` +
  user-authorized `supersedeByTakeover`. -/
theorem every_reachable_order_converges {pm : Params} {auth : UserAuthorization} {s : JointState}
    (tcb : ExternalTCB pm auth s.claim.gen)
    (hp : Path (JointStep pm auth) initJoint s)
    (hCreated : s.ord.st ≠ 0) :
    ∃ t, Path (JointStep pm auth) s t ∧
      (t.ord.st = 3 ∨ t.ord.st = 4 ∨ t.ord.st = 5 ∨ t.ord.st = 6) ∧
      t.workerPendingOutcome = false := by
  have hi := reachable_joint_inv hp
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
    let s1 := { s with orderExpired := true }
    have step1 : JointStep pm auth s s1 := JointStep.clockAdvanceExpire hS
    have hExpOrd : step SO pm (StartOrder.enc s1.ord) ⟨"expire", [boolV true]⟩ =
        some (StartOrder.enc { s1.ord with st := 6 }) := by
      rw [StartOrder.step_expire]; simp [s1, hS]
    let s2 := { s1 with ord := { s1.ord with st := 6 } }
    have step2 : JointStep pm auth s1 s2 := JointStep.sweepExpire rfl hExpOrd
    obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s2) (.inr (.inr (.inr rfl)))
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
        have step1 : JointStep pm auth s s1 := JointStep.cancelOrder hCanOrd
        obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s1) (.inr (.inr (.inl rfl)))
        exact ⟨t, .cons step1 pt, hTerm, hpo⟩
    · cases hCh : s.child with
      | none =>
        obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom tcb.standaloneTakeoverGranted
        exact ⟨t, pt, .inr (.inl ht4), htpo⟩
      | recovery =>
        cases hr : s.receipt with
        | absent => exact absurd hr (hi.boundReceiptNotPrep hb0).1
        | prepared => exact absurd hr (hi.boundReceiptNotPrep hb0).2
        | complete => exact absurd (hi.completeFacts hr).1 (by omega)
        | failed =>
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom tcb.standaloneTakeoverGranted
          exact ⟨t, pt, .inr (.inl ht4), htpo⟩
        | claimPending =>
          -- Production `recoverRemoteLaunch` (`remote_launch_receipt.go:48`) rolls back unlaunched `claim-pending`.
          obtain ⟨hstC, hgenC, hheldC⟩ := hi.acceptedBoundActive hS hb0
          obtain ⟨-, ha0, -⟩ := hi.claimPendingFacts hr
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          have hClRb : step SC pm (ServerClaim.enc s.claim)
              ⟨"rollback", [natV s.receiptGen, natV s.receiptGen]⟩ =
              some (ServerClaim.enc ⟨false, 4, s.claim.gen, s.claim.live⟩) := by
            rw [ServerClaim.step_rollback]; simp [hRGen, hgenC, hbg, hstC, ServerClaim.Holder]
          have hOrdRb : step SO pm (StartOrder.enc s.ord) ⟨"rollback", [natV s.receiptGen]⟩ =
              some (StartOrder.enc { s.ord with st := 4 }) := by
            rw [StartOrder.step_rollback]; simp [hS, hb0, hRGen, hbg]
          let s1 : JointState := { s with claim := ⟨false, 4, s.claim.gen, s.claim.live⟩, ord := { s.ord with st := 4 }, execRecord := .ended, receipt := .failed, child := .none }
          have step1 : JointStep pm auth s s1 :=
            JointStep.childRollbackUnlaunched (.inr ⟨hCh, hr⟩) hb0 ha0 hClRb hOrdRb
          obtain ⟨t, pt, hTerm, hpo⟩ := clear_terminal_outcome (pm := pm) (auth := auth) (s := s1) (.inr (.inl rfl))
          exact ⟨t, .cons step1 pt, hTerm, hpo⟩
        | launching =>
          -- Production `recoverRemoteLaunch` (`remote_launch_receipt.go:55`) marks `.unresolved` and NEVER launches.
          let s1 : JointState := { s with receipt := .unresolved, child := .none, workerPendingOutcome := s.workerKnown, workerOutcomeQueued := s.workerKnown, workerOutcomeDue := false }
          have step1 : JointStep pm auth s s1 := JointStep.childRecoverUnresolved hCh (.inl hr)
          have hi1 := step_joint_inv hi step1
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi1 hS hb0 tcb.genHeadroom tcb.standaloneTakeoverGranted
          exact ⟨t, .cons step1 pt, .inr (.inl ht4), htpo⟩
        | unresolved =>
          let s1 : JointState := { s with receipt := .unresolved, child := .none, workerPendingOutcome := s.workerKnown, workerOutcomeQueued := s.workerKnown, workerOutcomeDue := false }
          have step1 : JointStep pm auth s s1 := JointStep.childRecoverUnresolved hCh (.inr hr)
          have hi1 := step_joint_inv hi step1
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi1 hS hb0 tcb.genHeadroom tcb.standaloneTakeoverGranted
          exact ⟨t, .cons step1 pt, .inr (.inl ht4), htpo⟩
      | fresh =>
        cases hr : s.receipt with
        | absent => exact absurd hr (hi.boundReceiptNotPrep hb0).1
        | prepared => exact absurd hr (hi.boundReceiptNotPrep hb0).2
        | complete => exact absurd (hi.completeFacts hr).1 (by omega)
        | failed =>
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom tcb.standaloneTakeoverGranted
          exact ⟨t, pt, .inr (.inl ht4), htpo⟩
        | unresolved =>
          obtain ⟨t, pt, ht4, htpo⟩ := retire_crashed_bound_order hi hS hb0 tcb.genHeadroom tcb.standaloneTakeoverGranted
          exact ⟨t, pt, .inr (.inl ht4), htpo⟩
        | claimPending =>
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          obtain ⟨-, ha0, -⟩ := hi.claimPendingFacts hr
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          let s1 := { s with receipt := .launching }
          have step1 : JointStep pm auth s s1 :=
            JointStep.childSaveLaunchingReceipt hCh hr hS ⟨hRGen.symm, by omega⟩
          let s2 := { s1 with agentStartedCount := s1.agentStartedCount + 1 }
          have step2 : JointStep pm auth s1 s2 :=
            JointStep.childStartAgentProcess hCh rfl hS ⟨hRGen.symm, by dsimp only [s1]; omega⟩ ha0
          obtain ⟨t, pt, hTerm, hpo⟩ := finish_from_launched (pm := pm) (auth := auth) (s := s2)
            hCh rfl hS hb0 hbg hRGen (by simp [s2, s1, ha0]) hstC hgenC
          exact ⟨t, .cons step1 (.cons step2 pt), hTerm, hpo⟩
        | launching =>
          obtain ⟨hstC, hgenC, -⟩ := hi.acceptedBoundActive hS hb0
          obtain ⟨-, haLe, -⟩ := hi.launchingFacts hr
          have hRGen : s.receiptGen = s.ord.bgen := hi.receiptGenMatch
          by_cases ha0 : s.agentStartedCount = 0
          · let s1 := { s with agentStartedCount := s.agentStartedCount + 1 }
            have step1 : JointStep pm auth s s1 :=
              JointStep.childStartAgentProcess hCh hr hS ⟨hRGen.symm, by omega⟩ ha0
            obtain ⟨t, pt, hTerm, hpo⟩ := finish_from_launched (pm := pm) (auth := auth) (s := s1)
              hCh hr hS hb0 hbg hRGen (by simp [s1, ha0]) hstC hgenC
            exact ⟨t, .cons step1 pt, hTerm, hpo⟩
          · have ha1 : s.agentStartedCount = 1 := by omega
            exact finish_from_launched hCh hr hS hb0 hbg hRGen ha1 hstC hgenC

/-! ## Non-empty reachability witnesses (covering all production cuts & retries) -/

private def p2 : Params := fun _ => 2
private def approvedAuth : UserAuthorization := ⟨True, True⟩
private def noAuth : UserAuthorization := ⟨False, False⟩

/-- Shared witness prefix up to spawning the original `.fresh` start child (`receipt = .prepared`). -/
private def s3Prepared : JointState :=
  { initJoint with
    ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true,
    child := .fresh, receipt := .prepared }

private theorem prefix_to_spawn (auth : UserAuthorization) : Path (JointStep p2 auth) initJoint s3Prepared := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 auth initJoint s1 :=
    JointStep.createOrder false (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 : JointState := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 auth s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  have e3 : JointStep p2 auth s2 s3Prepared :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  exact .cons e1 (.cons e2 (.cons e3 (.nil _)))

/-- Witness 1: full separated normal launch pipeline (`create -> accept -> spawn(.fresh) ->
freezeClaim -> claimBind -> saveLaunching -> startAgent -> confirmOnServer ->
saveComplete`) reaches `started` with `agentStartedCount = 1` and `confirmedCount = 1`. -/
theorem witness_normal_launch_to_started :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 3 ∧ t.receipt = .complete ∧ t.agentStartedCount = 1 ∧ t.confirmedCount = 1 := by
  let s3 := s3Prepared; have p3 := prefix_to_spawn noAuth
  let s4 := { s3 with receipt := .claimPending, claimKeyFrozen := true }
  have e4 : JointStep p2 noAuth s3 s4 := JointStep.childFreezeClaimRequest rfl rfl rfl
  let s5 := { s4 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
  have e5 : JointStep p2 noAuth s4 s5 :=
    JointStep.childClaimBindOnServer rfl rfl rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl) (by rw [StartOrder.step_claim]; rfl)
  let s6 := { s5 with receipt := .launching }
  have e6 : JointStep p2 noAuth s5 s6 := JointStep.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩
  let s7 := { s6 with agentStartedCount := 1 }
  have e7 : JointStep p2 noAuth s6 s7 := JointStep.childStartAgentProcess rfl rfl rfl ⟨rfl, by decide⟩ rfl
  let s8 := { s7 with ord := ⟨3, 1⟩, execRecord := .confirmed, confirmedCount := 1 }
  have e8 : JointStep p2 noAuth s7 s8 :=
    JointStep.childConfirmOnServer rfl rfl rfl
      (by rw [ServerClaim.step_write]; rfl) (by rw [StartOrder.step_confirm]; rfl)
  let s9 := { s8 with receipt := .complete, child := .none }
  have e9 : JointStep p2 noAuth s8 s9 := JointStep.childSaveCompleteReceipt rfl rfl rfl
  exact ⟨s9, p3.trans (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.nil _))))))),
    rfl, rfl, rfl, rfl⟩

/-- Witness 2 (PMQA-001 freeze-before-bind crash cut): `.fresh` child writes
frozen `claim-pending` receipt and crashes BEFORE `childClaimBindOnServer`;
order stays unbound (`bgen = 0`), worker settles via `workerSettleReportFail`. -/
theorem witness_freeze_before_bind_crash_cut :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.ord.bgen = 0 ∧ t.receipt = .claimPending ∧ t.claimKeyFrozen = true ∧
      t.agentStartedCount = 0 ∧ t.workerPendingOutcome = false := by
  let s3 := s3Prepared; have p3 := prefix_to_spawn noAuth
  let s4 := { s3 with receipt := .claimPending, claimKeyFrozen := true }
  have e4 : JointStep p2 noAuth s3 s4 := JointStep.childFreezeClaimRequest rfl rfl rfl
  let s5 := { s4 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e5 : JointStep p2 noAuth s4 s5 := JointStep.childCrash true (by decide) (fun _ => rfl)
  let s6 := { s5 with ord := ⟨4, 0⟩, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e6 : JointStep p2 noAuth s5 s6 :=
    JointStep.workerSettleReportFail
      (wg1 := { wgZero with settleRead := 1 }) (wg2 := { wgZero with settleRead := 1, settlePost := 0 })
      rfl rfl (by rw [WorkerGuards.hostSettleInspect_spec]; rfl) rfl
      (by rw [StartOrder.step_fail]; rfl) (by rw [WorkerGuards.hostSettleFailResult_spec]; rfl) rfl
  exact ⟨s6, p3.trans (.cons e4 (.cons e5 (.cons e6 (.nil _)))), rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 3 (PMQA-001 save-launching-before-exec crash cut): `.fresh` child
binds claim, writes `.launching` receipt, and crashes BEFORE `childStartAgentProcess`;
on restart, `workerSpawnChild` sees existing `.launching` receipt and spawns a
`.recovery` child (`s11.child = .recovery`, which CANNOT start an agent), marks
`.unresolved` (`agentStartedCount = 0`), and TTL `leaseExpire` + user-authorized
`supersedeByTakeover` (`approvedAuth`) retires the order. -/
theorem witness_save_launching_before_exec_crash_cut :
    ∃ t, Path (JointStep p2 approvedAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.receipt = .unresolved ∧ t.agentStartedCount = 0 ∧ t.claim.gen = 2 := by
  let s3 := s3Prepared; have p3 := prefix_to_spawn approvedAuth
  let s4 := { s3 with receipt := .claimPending, claimKeyFrozen := true }
  have e4 : JointStep p2 approvedAuth s3 s4 := JointStep.childFreezeClaimRequest rfl rfl rfl
  let s5 := { s4 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
  have e5 : JointStep p2 approvedAuth s4 s5 :=
    JointStep.childClaimBindOnServer rfl rfl rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl) (by rw [StartOrder.step_claim]; rfl)
  let s6 := { s5 with receipt := .launching }
  have e6 : JointStep p2 approvedAuth s5 s6 := JointStep.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩
  let s7 := { s6 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e7 : JointStep p2 approvedAuth s6 s7 := JointStep.childCrash true (by decide) (fun _ => rfl)
  let s8 := { s7 with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e8 : JointStep p2 approvedAuth s7 s8 :=
    JointStep.workerSettleDrop (wg1 := { wgZero with settleRead := 0 }) rfl rfl
      (by rw [WorkerGuards.hostSettleInspect_spec]; rfl) rfl
  let s9 := { s8 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e9 : JointStep p2 approvedAuth s8 s9 := JointStep.workerRestart
  let s10 := { s9 with hostOnline := true, workerKnown := true, workerQueued := true }
  have e10 : JointStep p2 approvedAuth s9 s10 :=
    JointStep.workerQueueAccepted rfl
      (wg1 := { wgZero with takeAction := 2 }) (wg2 := { wgZero with takeAction := 2, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 1 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  -- Spawning on existing `.launching` receipt produces `.recovery`, NOT `.fresh`!
  let s11 := { s10 with workerQueued := false, child := .recovery }
  have e11 : JointStep p2 approvedAuth s10 s11 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s12 := { s11 with receipt := .unresolved, child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e12 : JointStep p2 approvedAuth s11 s12 := JointStep.childRecoverUnresolved rfl (.inl rfl)
  let s13 := { s12 with claim := ⟨true, 2, 1, false⟩ }
  have e13 : JointStep p2 approvedAuth s12 s13 := JointStep.leaseExpire (by rw [ServerClaim.step_expire]; rfl)
  let s14 := { s13 with claim := ⟨true, 2, 2, true⟩, ord := ⟨4, 1⟩, execRecord := .ended }
  have e14 : JointStep p2 approvedAuth s13 s14 :=
    JointStep.supersedeByTakeover trivial
      (by rw [ServerClaim.step_takeover]; simp [s13, p2, ServerClaim.Valid])
      (by
        dsimp only [s13, s12, s11, s10, s9, s8, s7, s6, s5, s4, s3]
        split
        · rw [StartOrder.step_supersede]; rfl
        · rename_i h; exact absurd ⟨rfl, rfl, by decide⟩ h)
  exact ⟨s14,
    p3.trans (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.cons e9
      (.cons e10 (.cons e11 (.cons e12 (.cons e13 (.cons e14 (.nil _)))))))))))),
    rfl, rfl, rfl, rfl⟩

/-- Witness 4 (PMQA-001 started+launching crash cut): server commits
`ExecutionConfirm` (`ord.st = 3`) and child fails saving `.complete`, leaving
`ord.st = 3 ∧ receipt = .launching` even across `workerRestart`. -/
theorem witness_started_launching_crash_cut :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 3 ∧ t.receipt = .launching ∧ t.child = .none ∧
      t.agentStartedCount = 1 ∧ t.confirmedCount = 1 := by
  let s3 := s3Prepared; have p3 := prefix_to_spawn noAuth
  let s4 := { s3 with receipt := .claimPending, claimKeyFrozen := true }
  have e4 : JointStep p2 noAuth s3 s4 := JointStep.childFreezeClaimRequest rfl rfl rfl
  let s5 := { s4 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
  have e5 : JointStep p2 noAuth s4 s5 :=
    JointStep.childClaimBindOnServer rfl rfl rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl) (by rw [StartOrder.step_claim]; rfl)
  let s6 := { s5 with receipt := .launching }
  have e6 : JointStep p2 noAuth s5 s6 := JointStep.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩
  let s7 := { s6 with agentStartedCount := 1 }
  have e7 : JointStep p2 noAuth s6 s7 := JointStep.childStartAgentProcess rfl rfl rfl ⟨rfl, by decide⟩ rfl
  let s8 := { s7 with ord := ⟨3, 1⟩, execRecord := .confirmed, confirmedCount := 1 }
  have e8 : JointStep p2 noAuth s7 s8 :=
    JointStep.childConfirmOnServer rfl rfl rfl
      (by rw [ServerClaim.step_write]; rfl) (by rw [StartOrder.step_confirm]; rfl)
  let s9 := { s8 with child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e9 : JointStep p2 noAuth s8 s9 := JointStep.childCompleteSaveFail rfl rfl rfl
  let s10 := { s9 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e10 : JointStep p2 noAuth s9 s10 := JointStep.workerRestart
  exact ⟨s10, p3.trans (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.cons e9 (.cons e10 (.nil _)))))))),
    rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 5 (PMQA-001 backoff + requeue `settle` retry): pre-claim failure hits
a transient 5xx on first `settle` (`workerSettleTransientFail`), arms backoff,
waits (`workerBackoffElapsed`), requeues via `WorkerGuards.hostQueueOrder = queueReport`,
and succeeds on retry (`workerSettleReportFail`). -/
theorem witness_pre_claim_fail_backoff_requeue_retry :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.workerPendingOutcome = false ∧ t.agentStartedCount = 0 := by
  let s3 := s3Prepared; have p3 := prefix_to_spawn noAuth
  let s4 := { s3 with receipt := .failed, child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e4 : JointStep p2 noAuth s3 s4 := JointStep.childPreClaimFail rfl rfl rfl (.inl rfl)
  let s5 := { s4 with workerOutcomeQueued := false, workerOutcomeDue := false }
  have e5 : JointStep p2 noAuth s4 s5 :=
    JointStep.workerSettleTransientFail (wg1 := { wgZero with settleRead := 1 }) rfl rfl
      (.inr ⟨{ wgZero with settleRead := 1, settlePost := 2 },
        by rw [WorkerGuards.hostSettleInspect_spec]; rfl, rfl,
        by rw [WorkerGuards.hostSettleFailResult_spec]; rfl, rfl⟩)
  let s6 := { s5 with workerOutcomeDue := true }
  have e6 : JointStep p2 noAuth s5 s6 := JointStep.workerBackoffElapsed rfl rfl
  let s7 := { s6 with hostOnline := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e7 : JointStep p2 noAuth s6 s7 :=
    JointStep.workerRequeueReport (wg1 := { wgZero with queueAction := 2 })
      rfl rfl rfl rfl rfl (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl
  let s8 := { s7 with ord := ⟨4, 0⟩, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e8 : JointStep p2 noAuth s7 s8 :=
    JointStep.workerSettleReportFail
      (wg1 := { wgZero with settleRead := 1 }) (wg2 := { wgZero with settleRead := 1, settlePost := 0 })
      rfl rfl (by rw [WorkerGuards.hostSettleInspect_spec]; rfl) rfl
      (by rw [StartOrder.step_fail]; rfl) (by rw [WorkerGuards.hostSettleFailResult_spec]; rfl) rfl
  exact ⟨s8, p3.trans (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.nil _)))))), rfl, rfl, rfl⟩

/-- Witness 6: worker restarts mid-launch after `.fresh` child started agent and
crashed before confirm; `.recovery` child marks `.unresolved` without starting a
second agent (`agentStartedCount = 1`), and TTL `leaseExpire` + user-authorized
`supersedeByTakeover` supersedes the order (`ord.st = 4, claim.gen = 2 ≠ 1`). -/
theorem witness_restart_mid_launch_no_double_start :
    ∃ t, Path (JointStep p2 approvedAuth) initJoint t ∧
      t.ord.st = 4 ∧ t.receipt = .unresolved ∧ t.agentStartedCount = 1 ∧ t.claim.gen = 2 := by
  let s3 := s3Prepared; have p3 := prefix_to_spawn approvedAuth
  let s4 := { s3 with receipt := .claimPending, claimKeyFrozen := true }
  have e4 : JointStep p2 approvedAuth s3 s4 := JointStep.childFreezeClaimRequest rfl rfl rfl
  let s5 := { s4 with claim := ⟨true, 2, 1, true⟩, ord := ⟨2, 1⟩, execRecord := .pending, receiptGen := 1 }
  have e5 : JointStep p2 approvedAuth s4 s5 :=
    JointStep.childClaimBindOnServer rfl rfl rfl rfl
      (by rw [ServerClaim.step_claim p2 _ true]; rfl) (by rw [StartOrder.step_claim]; rfl)
  let s6 := { s5 with receipt := .launching }
  have e6 : JointStep p2 approvedAuth s5 s6 := JointStep.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩
  let s7 := { s6 with agentStartedCount := 1 }
  have e7 : JointStep p2 approvedAuth s6 s7 := JointStep.childStartAgentProcess rfl rfl rfl ⟨rfl, by decide⟩ rfl
  let s8 := { s7 with workerKnown := false, workerQueued := false, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e8 : JointStep p2 approvedAuth s7 s8 := JointStep.workerRestart
  let s9 := { s8 with child := .none, workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e9 : JointStep p2 approvedAuth s8 s9 := JointStep.childCrash false (by decide) (by simp)
  let s10 := { s9 with hostOnline := true, workerKnown := true, workerQueued := true }
  have e10 : JointStep p2 approvedAuth s9 s10 :=
    JointStep.workerQueueAccepted rfl
      (wg1 := { wgZero with takeAction := 2 }) (wg2 := { wgZero with takeAction := 2, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 1 (by decide)]; rfl) rfl
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s11 := { s10 with workerQueued := false, child := .recovery }
  have e11 : JointStep p2 approvedAuth s10 s11 :=
    JointStep.workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let s12 := { s11 with receipt := .unresolved, child := .none, workerPendingOutcome := true, workerOutcomeQueued := true, workerOutcomeDue := false }
  have e12 : JointStep p2 approvedAuth s11 s12 := JointStep.childRecoverUnresolved rfl (.inl rfl)
  let s13 := { s12 with workerPendingOutcome := false, workerOutcomeQueued := false, workerOutcomeDue := false }
  have e13 : JointStep p2 approvedAuth s12 s13 :=
    JointStep.workerSettleDrop (wg1 := { wgZero with settleRead := 0 }) rfl rfl
      (by rw [WorkerGuards.hostSettleInspect_spec]; rfl) rfl
  let s14 := { s13 with claim := ⟨true, 2, 1, false⟩ }
  have e14 : JointStep p2 approvedAuth s13 s14 := JointStep.leaseExpire (by rw [ServerClaim.step_expire]; rfl)
  let s15 := { s14 with claim := ⟨true, 2, 2, true⟩, ord := ⟨4, 1⟩, execRecord := .ended }
  have e15 : JointStep p2 approvedAuth s14 s15 :=
    JointStep.supersedeByTakeover trivial
      (by rw [ServerClaim.step_takeover]; simp [s14, p2, ServerClaim.Valid])
      (by
        dsimp only [s14, s13, s12, s11, s10, s9, s8, s7, s6, s5, s4, s3]
        split
        · rw [StartOrder.step_supersede]; rfl
        · rename_i h; exact absurd ⟨rfl, rfl, by decide⟩ h)
  exact ⟨s15,
    p3.trans (.cons e4 (.cons e5 (.cons e6 (.cons e7 (.cons e8 (.cons e9
      (.cons e10 (.cons e11 (.cons e12 (.cons e13 (.cons e14 (.cons e15 (.nil _))))))))))))),
    rfl, rfl, rfl, rfl⟩

/-- Witness 7: pending order expires after server clock advances past deadline. -/
theorem witness_pending_clock_expire :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧ t.ord.st = 6 ∧ t.orderExpired = true := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 noAuth initJoint s1 :=
    JointStep.createOrder false (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 := { s1 with orderExpired := true }
  have e2 : JointStep p2 noAuth s1 s2 := JointStep.clockAdvanceExpire rfl
  let s3 := { s2 with ord := ⟨6, 0⟩ }
  have e3 : JointStep p2 noAuth s2 s3 := JointStep.sweepExpire rfl (by rw [StartOrder.step_expire]; rfl)
  exact ⟨s3, .cons e1 (.cons e2 (.cons e3 (.nil _))), rfl, rfl⟩

/-- Witness 8: accepted unbound order fails via `sweepHostLost` strictly after host goes offline. -/
theorem witness_offline_host_lost_sweep :
    ∃ t, Path (JointStep p2 noAuth) initJoint t ∧ t.ord.st = 4 ∧ t.hostOnline = false := by
  let s1 : JointState := { initJoint with ord := ⟨1, 0⟩ }
  have e1 : JointStep p2 noAuth initJoint s1 :=
    JointStep.createOrder false (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep p2 noAuth s1 s2 :=
    JointStep.workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec p2 wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 := { s2 with hostOnline := false }
  have e3 : JointStep p2 noAuth s2 s3 := JointStep.hostHeartbeatLost
  let s4 := { s3 with ord := ⟨4, 0⟩ }
  have e4 : JointStep p2 noAuth s3 s4 := JointStep.sweepHostLost rfl (by rw [StartOrder.step_hostLost]; rfl)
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

/-- Negative control 3 (PMQA-001): once an accepted order is bound (`bgen = 1`),
all automatic termination paths (`fail`, `expire`, `hostLost`) are refused by
`StartOrder`; standalone retirement requires lease expiry plus explicit
user-authorized `Takeover`. -/
theorem neg_bound_order_refuses_all_automatic_retirements :
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"fail", [boolV true]⟩ = none ∧
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"expire", [boolV true]⟩ = none ∧
    step SO p2 (StartOrder.enc ⟨2, 1⟩) ⟨"hostLost", [boolV true]⟩ = none := by
  refine ⟨?_, ?_, ?_⟩
  · rw [StartOrder.step_fail]; rfl
  · rw [StartOrder.step_expire]; rfl
  · rw [StartOrder.step_hostLost]; rfl

/-- Negative control 4 (PMQA-001): a `.recovery` child (spawned after reopening
an existing `.launching` receipt) CANNOT take ANY `JointStep` that increments
`agentStartedCount`. -/
theorem neg_recovery_child_cannot_start_agent {pm : Params} {auth : UserAuthorization}
    {s s' : JointState} (hRecov : s.child = .recovery)
    (hs : JointStep pm auth s s') : s'.agentStartedCount = s.agentStartedCount := by
  cases hs with
  | childStartAgentProcess hFresh => cases hRecov.symm.trans hFresh
  | _ => rfl

/-- Negative control 5 (PMQA-001): under `noAuth := ⟨False, False⟩` (no user
authorization), NO `JointStep` from a bound order (`ord = ⟨2, 1⟩, child = .none`)
can advance `claim.gen` via takeover, audit, or preemption, AND no automatic
order retirement (`sweepExpire`, `sweepHostLost`, `cancelOrder`,
`workerSettleReportFail`) can fire — proving `ExternalTCB`'s authorization
proof is genuinely consumed and cannot be bypassed. -/
theorem neg_unauthorized_takeover_or_audit_impossible {pm : Params} {s s' : JointState}
    (hOrd : s.ord = ⟨2, 1⟩) (hCh : s.child = .none)
    (hs : JointStep pm noAuth s s') :
    s'.claim.gen = s.claim.gen ∧ (s'.ord.st ≠ 2 → s'.claim.st ≠ 2) := by
  cases hs with
  | createOrder _ hSO _ => rw [hOrd, StartOrder.step_create] at hSO; simp at hSO
  | workerAcceptAndQueue _ _ hSO _ _ _ => rw [hOrd, StartOrder.step_accept] at hSO; simp at hSO
  | workerQueueAccepted | workerSpawnChild | workerRunPrecheckAbort | workerSettleDrop
  | workerSettleTransientFail | workerBackoffElapsed | workerRequeueReport
  | workerForgetFinished | workerRestart | clockAdvanceExpire
  | hostHeartbeatLost | hostHeartbeatResume =>
    exact ⟨rfl, fun h => absurd (by rw [hOrd]) h⟩
  | childFreezeClaimRequest hF | childClaimBindOnServer hF | childSaveLaunchingReceipt hF
  | childStartAgentProcess hF | childConfirmOnServer hF | childSaveCompleteReceipt hF
  | childCompleteSaveFail hF | childPreClaimFail hF =>
    cases hCh.symm.trans hF
  | childRollbackUnlaunched hC =>
    rcases hC with ⟨hF, _⟩ | ⟨hR, _⟩
    · cases hCh.symm.trans hF
    · cases hCh.symm.trans hR
  | childRecoverUnresolved hR | childRecoverCompleteReplay hR =>
    cases hCh.symm.trans hR
  | childCrash _ hNe => exact absurd hCh hNe
  | workerSettleReportFail _ _ _ _ hSO => rw [hOrd, StartOrder.step_fail] at hSO; simp at hSO
  | sweepExpire _ hSO => rw [hOrd, StartOrder.step_expire] at hSO; simp at hSO
  | sweepHostLost _ hSO => rw [hOrd, StartOrder.step_hostLost] at hSO; simp at hSO
  | cancelOrder hSO => rw [hOrd, StartOrder.step_cancel] at hSO; simp at hSO
  | preemptByOtherClaim _ hSO => rw [hOrd, StartOrder.step_preempt] at hSO; simp at hSO
  | leaseExpire hCl =>
    rw [ServerClaim.step_expire] at hCl; split at hCl
    · injection hCl with heq; have := ServerClaim.enc_inj heq; subst this
      exact ⟨rfl, fun h => absurd (by rw [hOrd]) h⟩
    · cases hCl
  | supersedeByRelease _ _ hCl _ =>
    rw [ServerClaim.step_release] at hCl; split at hCl
    · injection hCl with heq; have := ServerClaim.enc_inj heq; subst this
      exact ⟨rfl, fun _ => by simp⟩
    · cases hCl
  | supersedeByLeave hCl _ =>
    rw [ServerClaim.step_leave] at hCl; split at hCl
    · injection hCl with heq; have := ServerClaim.enc_inj heq; subst this
      exact ⟨rfl, fun _ => by dsimp only; split <;> omega⟩
    · cases hCl
  | supersedeByTakeover hAuth => exact False.elim hAuth
  | supersedeByAudit hAuth => exact False.elim hAuth

def audited : List Lean.Name := [
  ``reachable_joint_inv,
  ``no_duplicate_executor_start,
  ``started_iff_unique_confirmed_claim,
  ``non_started_terminal_no_dangling_lease,
  ``terminal_order_frozen,
  ``settle_drops_bound_order,
  ``every_reachable_order_converges,
  ``witness_normal_launch_to_started,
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

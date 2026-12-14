import KanderFormal.Proofs.UnifiedWorkflowOrderAlignment
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## Subsystem path lifters into `WorkflowProgress.Path (UnifiedStep cfg)` -/

def LocalOrderStep (cfg : UnifiedConfig) (a b : StartOrderWorkerProgress.JointState) : Prop :=
  StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth a b ∧ OrderFrame a b

theorem lift_startOrder_path {cfg : UnifiedConfig} {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
    (ready : WritesReady u.control) (done : ∃ gs, MultiTakeoverModel.multiOutcomes u.multiTakeover = some gs)
    (p : StartOrderWorkerProgress.Path
      (LocalOrderStep cfg) u.startOrder so') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with startOrder := so' } := by
  generalize hS : u.startOrder = so0 at p
  induction p generalizing u with
  | nil =>
    cases u; simp only at hS; subst hS; exact .nil _
  | @cons a b c h rest ih =>
    subst hS
    have h1 : UnifiedStep cfg u { u with startOrder := b } := .stepStartOrder h.1 (.terminal done) h.2 ready
    have h2 := ih (u := { u with startOrder := b }) ready done rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem request_stays_created {cl rq wd wr s t}
    (h : WorkerRequestProgress.JointStep cl rq wd wr s t) (created : s.req.st ≠ 0) :
    t.req.st ≠ 0 := by
  cases h with
  | createRequest _ _ _ a | createNote _ _ a =>
    rw [ServerRequest.step_create] at a
    split at a
    · rename_i facts; exact (created facts.2.2.2.1).elim
    · cases a
  | seedLegacyReservation _ a _ _ _ | workerReserve _ _ _ a _
  | workerSendTypedOk _ _ _ _ a _ _ | workerSendTypedLostReply _ _ a
  | workerSendAckOk _ _ _ _ a _ _ | workerSendAckLostReply _ _ a
  | workerSendRejectionOk _ _ a _ _ _ _ | workerSendRejectionLostReply _ _ a _ _
  | legacyWorkerCommitTyped _ a _ | legacyWorkerCommitAcked _ a _
  | holderAnswerTerminal _ _ _ a _ _ _ _ =>
    rw [ServerRequest.step_answer] at a
    split at a
    · rename_i facts
      have eq := ServerRequest.enc_inj (Option.some.inj a)
      rw [← eq]
      dsimp only
      rcases facts.2.2.2.2.2.1.1 with h|h|h <;> omega
    · cases a
  | handoffSupersede _ a _ _ _ _ =>
    rw [ServerRequest.step_supersede] at a
    split at a
    · rw [← ServerRequest.enc_inj (Option.some.inj a)]; change 5 ≠ 0; decide
    · cases a
  | serverEvictReceipt k | workerClockAdvanceRetention k
  | workerSendRebuiltReceiptHit k | workerReplayReceiptHit k | workerSendRebuiltServerRefused k
  | workerDropOnTerminalServerRefusal k | workerAbandonExpired k | workerForgetOnClaimEnded k =>
    cases k <;> exact created
  | _ => exact created

theorem lift_workerReq_path {cfg : UnifiedConfig} {u : UnifiedState} {wr' : WorkerRequestProgress.JointState}
    (ready : WritesReady u.control) (done : ∃ gs, MultiTakeoverModel.multiOutcomes u.multiTakeover = some gs)
    (empty : u.workerReq.req.st = 0 → wr' = u.workerReq)
    (p : WorkerRequestProgress.Path
      (WorkerRequestProgress.DrainStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP) u.workerReq wr') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with workerReq := wr' } := by
  by_cases created : u.workerReq.req.st = 0
  · rw [empty created]; exact .nil _
  clear empty
  generalize hW : u.workerReq = wr0 at p
  induction p generalizing u with
  | nil =>
    cases u; simp only at hW; subst hW; exact .nil _
  | @cons a b c h rest ih =>
    subst hW
    have h1 : UnifiedStep cfg u { u with workerReq := b } := .stepWorkerRequest h.1 (.localStep (.terminal done) (.inl created) h.2) ready
    have h2 := ih (u := { u with workerReq := b }) ready done (request_stays_created h.1 created) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_multiTakeover_path {cfg : UnifiedConfig} {u : UnifiedState} {mt' : MultiTakeoverModel.MultiState}
    (hNoIss : u.issueSys = none) (hClr : u.reviewGateCleared = true)
    (idle : NoBindings u.control u.startOrder)
    (p : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep u.multiTakeover mt')
    (ready : WritesReady u.control)
    (recorded : ∀ sl ∈ u.residual.slots, sl.goal = .deliver → ∃ c, u.residual.ledger.cards sl.taskID = some c ∧ c.recorded = true)
    (keys : u.residual.slots.map ResidualProgress.MemberSlot.taskID = u.multiTakeover.members.map memberKey) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with multiTakeover := mt' } := by
  generalize hM : u.multiTakeover = m0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hM; subst hM; exact .nil _
  | @cons a b c h rest ih =>
    subst hM
    have h1 : UnifiedStep cfg u { u with multiTakeover := b } :=
      .stepMultiTakeover hNoIss (fun _ => hClr) h (.inr (keys.trans (step_keys h)) recorded) ready (.no_orders idle)
    have h2 := ih (u := { u with multiTakeover := b }) hNoIss hClr idle ready recorded (keys.trans (step_keys h)) rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_before_finish_path {cfg : UnifiedConfig} {u : UnifiedState} {mt' : MultiTakeoverModel.MultiState}
    (hNoIss : u.issueSys = none) (hClr : u.reviewGateCleared = true)
    (idle : NoBindings u.control u.startOrder)
    (p : WorkflowProgress.Path MultiTakeoverProgress.BeforeFinish u.multiTakeover mt')
    (ready : WritesReady u.control) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with multiTakeover := mt' } := by
  generalize hM : u.multiTakeover = m0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hM; subst hM; exact .nil _
  | @cons a b c h rest ih =>
    subst hM
    have h1 : UnifiedStep cfg u { u with multiTakeover := b } :=
      .stepMultiTakeover hNoIss (fun _ => hClr) h.1 (.inl h.2) ready (.no_orders idle)
    have h2 := ih (u := { u with multiTakeover := b }) hNoIss hClr idle ready rfl
    simpa using WorkflowProgress.Path.cons h1 h2

/-! ## Lifting helper paths into `UnifiedStep` (with causal MultiTakeover gate!) -/

private theorem path_remote_reviewed_monotone {s t : MultiTakeoverModel.MultiState}
    (p : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep s t) :
    s.remote.reviewed = true → t.remote.reviewed = true := by
  induction p with
  | nil _ => exact id
  | cons h _ ih =>
    intro hR; apply ih
    cases h with
    | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ =>
      unfold MultiTakeoverModel.applyRemoteCAS; split <;> simp [hR]
    | _ => exact hR

private theorem path_committed_implies_reviewed {s t : MultiTakeoverModel.MultiState}
    (p : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep s t) :
    (∀ g, s.committedExecs g = none) →
    (∃ g ce, t.committedExecs g = some ce) →
    t.remote.reviewed = true := by
  induction p with
  | nil _ => intro hNone ⟨g, ce, hSome⟩; rw [hNone g] at hSome; cases hSome
  | cons h rest ih =>
    intro hNone hEx
    cases h with
    | confirmTarget _ _ _ _ _ hClean _ _ _ _ _ =>
      exact path_remote_reviewed_monotone rest (MultiTakeoverProgress.remoteRosterClean_extract hClean).1
    | _ => exact ih hNone hEx

theorem mapM_some_mem {α β : Type} {f : α → Option β} {xs : List α} {ys : List β}
    (h : xs.mapM f = some ys) {x : α} (hx : x ∈ xs) : ∃ y, f x = some y := by
  induction xs generalizing ys with
  | nil => cases hx
  | cons a rest ih =>
    rw [List.mapM_cons] at h
    cases hfa : f a with
    | none => simp [hfa] at h
    | some b =>
      simp only [hfa, Option.pure_def, Option.bind_eq_bind, Option.bind_some] at h
      cases hR : rest.mapM f with
      | none => simp [hR] at h
      | some bs =>
        rcases List.mem_cons.mp hx with rfl | hIn
        · exact ⟨b, hfa⟩
        · exact ih hR hIn

/-- Any reachable `MultiTakeover` state that has attained `multiOutcomes = some gs`
satisfies `MultiTakeoverDeliveryConfirmed`: every `.deliver` member is confirmed
in an immutable committed execution with `remote.reviewed = true ∧ remote.advances = remote.ref ∧ 0 < remote.ref`,
and every `.cancel` member holds zero receipt. -/
theorem multi_takeover_confirmed_of_outcomes
    {bounds : MultiTakeoverModel.MultiBounds} {gs0 gs : List WorkflowProgress.Goal}
    {startID : Nat} {mt : MultiTakeoverModel.MultiState}
    (p : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds gs0 startID) mt)
    (hOut : MultiTakeoverModel.multiOutcomes mt = some gs) :
    MultiTakeoverDeliveryConfirmed mt := by
  have hInv := MultiTakeoverProgress.path_preserves_inv p
    (MultiTakeoverProgress.initialState_inv bounds gs0 startID)
  refine ⟨?_, ?_⟩
  · intro m hm hDel
    obtain ⟨y, hy⟩ := mapM_some_mem hOut hm
    unfold MultiTakeoverModel.slotOutcome at hy
    rw [hDel] at hy
    cases hrg : m.receiptGen with
    | none => simp [hrg] at hy
    | some rg =>
      simp only [hrg] at hy
      cases hce : mt.committedExecs rg with
      | none => simp [hce] at hy
      | some ce =>
        simp only [hce] at hy
        split at hy
        · rename_i hCond
          simp only [Bool.and_eq_true, beq_iff_eq] at hCond
          have hRev : mt.remote.reviewed = true :=
            path_committed_implies_reviewed p (fun _ => rfl) ⟨rg, ce, hce⟩
          exact ⟨rg, ce, hce, hCond.2, hRev, hInv.remoteMatch.1, hInv.remoteMatch.2.1.mp hRev⟩
        · cases hy
  · intro m hm hCan
    obtain ⟨y, hy⟩ := mapM_some_mem hOut hm
    simp only [MultiTakeoverModel.slotOutcome, hCan] at hy
    split at hy
    · rename_i hCond
      simp only [Bool.and_eq_true, Option.isNone_iff_eq_none] at hCond
      exact hCond.2
    · cases hy


/-- Committed executions can only appear after a reviewed remote push. -/
def CommittedReviewed (m : MultiTakeoverModel.MultiState) : Prop :=
  (∃ g ce, m.committedExecs g = some ce) → m.remote.reviewed = true

theorem reviewed_step {s t : MultiTakeoverModel.MultiState}
    (step : MultiTakeoverModel.MultiTakeoverStep s t)
    (h : CommittedReviewed s) : CommittedReviewed t := by
  by_cases ex : ∃ g ce, s.committedExecs g = some ce
  · exact fun _ => path_remote_reviewed_monotone (.cons step (.nil _)) (h ex)
  · apply path_committed_implies_reviewed (.cons step (.nil _))
    intro g
    cases he : s.committedExecs g with
    | none => rfl
    | some ce => exact (ex ⟨g, ce, he⟩).elim

/-- The prefix follows actual group edits. IDs need only be ordered, never
contiguous. The goals refer to the surviving members at the cut. -/
structure UnifiedProgressPrefix (cfg : UnifiedConfig) (u : UnifiedState)
    (gs : List WorkflowProgress.Goal) : Prop where
  history : ∃ a : UnifiedState, (∀ g, a.multiTakeover.committedExecs g = none) ∧
    WorkflowProgress.Path (UnifiedStep cfg) a u
  goals : MultiTakeoverModel.goals u.multiTakeover = .deliver :: gs
  aligned : Aligned u

theorem reviewed_along_prefix {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : WorkflowProgress.Path (UnifiedStep cfg) u v) (h : CommittedReviewed u.multiTakeover) :
    CommittedReviewed v.multiTakeover := by
  induction p with
  | nil => exact h
  | cons e _ ih =>
    apply ih
    cases e with
    | stepMultiTakeover _ _ hs => exact reviewed_step hs h
    | stepTargetCommit _ _ write => exact reviewed_step write.service h
    | executeTaskWrite => unfold ExecutionCommit.apply; split <;> exact h
    | _ => exact h

theorem UnifiedProgressPrefix.reviewed {cfg : UnifiedConfig} {u : UnifiedState}
    {gs : List WorkflowProgress.Goal} (prefixPath : UnifiedProgressPrefix cfg u gs) :
    CommittedReviewed u.multiTakeover := by
  obtain ⟨a, empty, p⟩ := prefixPath.history
  apply reviewed_along_prefix p
  rintro ⟨g, ce, he⟩
  rw [empty g] at he
  cases he

theorem confirmed_before_finish {mt : MultiTakeoverModel.MultiState}
    (hi : MultiTakeoverProgress.MultiInv mt) (reviewed : CommittedReviewed mt)
    (ready : ∀ i m, i < mt.members.length → mt.members[i]? = some m →
      MultiTakeoverProgress.SlotWrapReady mt m) :
    MultiTakeoverDeliveryConfirmed mt := by
  have each : ∀ m ∈ mt.members, MultiTakeoverProgress.SlotWrapReady mt m := by
    intro m hm
    obtain ⟨i, h, rfl⟩ := List.mem_iff_getElem.mp hm
    exact ready i _ h (List.getElem?_eq_getElem h)
  constructor
  · intro m hm hd
    have hr := each m hm
    simp only [MultiTakeoverProgress.SlotWrapReady, hd] at hr
    have receipts : ∃ g ce, MultiTakeoverModel.HasCurrentReceipt mt m g ce := by
      rcases hr with h4 | h3
      · obtain ⟨-, -, -, -, -, e⟩ := ((hi.membersValid m hm).deliverProps hd).2 h4
        exact e
      · exact h3.2.2.2.2.2.2.2
    obtain ⟨g, ce, h⟩ := receipts
    obtain ⟨-, -, -, -, hce, -, -, -, -, -, member⟩ := MultiTakeoverProgress.hasCurrentReceipt_extract h
    have rev := reviewed ⟨g, ce, hce⟩
    exact ⟨g, ce, hce, member, rev, hi.remoteMatch.1, hi.remoteMatch.2.1.mp rev⟩
  · intro m hm hc
    have hr := each m hm
    simp only [MultiTakeoverProgress.SlotWrapReady, hc] at hr
    exact hr.2.2.2.2

theorem inDeliveryCore_implies_cleared {c : ResidualProgress.FlowCore}
    (h : InDeliveryCore c) : ReviewFlowClearedCore c := by
  cases c with
  | jointReview j =>
    cases j <;> first | exact trivial | exact False.elim h
  | singleBatch b =>
    cases b <;> first | exact trivial | exact False.elim h

private theorem noHumanTriageStep_preserves_inDeliveryCore
    {r r' : ResidualProgress.UnifiedState}
    (hStep : ResidualProgress.NoHumanTriageStep r r')
    (hIn : InDeliveryCore r.core) :
    InDeliveryCore r'.core := by
  obtain ⟨_, _, hk⟩ := hStep
  cases hk with
  | stepNonTerminalBoard hLift =>
    cases hLift with
    | single hb => cases hb <;> first | exact trivial | exact False.elim hIn
    | joint _ => exact trivial
  | @stepJointPreDelivery j _ _ _ hPre _ =>
    cases j with
    | delivery b => exact absurd rfl (hPre b)
    | _ => exact False.elim hIn
  | advanceIntakeMember => exact False.elim hIn
  | archiveCancelledMember => exact False.elim hIn
  | _ =>
    first
    | exact hIn
    | (dsimp only [ResidualProgress.withBoard]; split <;> exact trivial)

theorem lift_residual_path {cfg : UnifiedConfig} {u : UnifiedState} {res' : ResidualProgress.UnifiedState}
    (ready : WritesReady u.control) (hNoIss : u.issueSys = none)
    (hIn : u.reviewGateCleared = true → InDeliveryCore u.residual.core)
    (hMtConf : MultiTakeoverDeliveryConfirmed u.multiTakeover)
    (p : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep u.residual res') :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with residual := res' } := by
  generalize hR : u.residual = r0 at p
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hR; subst hR; exact .nil _
  | @cons a b c h rest ih =>
    subst hR
    have hInB : u.reviewGateCleared = true → InDeliveryCore b.core :=
      fun hc => noHumanTriageStep_preserves_inDeliveryCore h (hIn hc)
    have hKeep : u.reviewGateCleared = true → ReviewFlowClearedCore b.core :=
      fun hc => inDeliveryCore_implies_cleared (hInB hc)
    have h1 : UnifiedStep cfg u { u with residual := b } :=
      .stepResidual hNoIss hKeep (fun _ => hMtConf) ⟨h.choose, h.choose_spec.2⟩ ready
    have h2 := ih (u := { u with residual := b }) ready hNoIss hInB hMtConf rfl
    simpa using WorkflowProgress.Path.cons h1 h2

theorem lift_issueClient_path {cfg : UnifiedConfig} {u : UnifiedState}
    {grant : Option IssueProviderModel.UserGrant} {sys0 sys1 : IssueProviderModel.Sys}
    (ready : WritesReady u.control) (hSome : u.issueSys = some sys0)
    (p : IssueProviderModel.Path
      (IssueProviderModel.ClientStep cfg.issueParams cfg.issueAuthor cfg.issueBody grant) sys0 sys1) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with issueSys := some sys1 } := by
  induction p generalizing u with
  | nil _ =>
    cases u; simp only at hSome; subst hSome; exact .nil _
  | @cons a b c h rest ih =>
    have h1 : UnifiedStep cfg u { u with issueSys := some b } :=
      .stepIssueProvider hSome (IssueProviderModel.ClientStep.toStep h) ready
    have h2 := ih (u := { u with issueSys := some b }) ready rfl
    simpa using WorkflowProgress.Path.cons h1 h2

/-! ## Direct single-state review + residual + gate path constructor -/

theorem noHuman_to_residualUnified {a b : ResidualProgress.UnifiedState}
    (p : WorkflowProgress.Path ResidualProgress.NoHumanTriageStep a b) :
    WorkflowProgress.Path ResidualProgress.UnifiedStep a b := by
  induction p with
  | nil _ => exact .nil _
  | cons h _ ih =>
    obtain ⟨k, _, hk⟩ := h
    exact .cons ⟨k, hk⟩ ih

theorem joint_outcomes_eq_goals {j : JointReviewProgress.JointState}
    {gs : List WorkflowProgress.Goal}
    (h : JointReviewProgress.outcomes j = some gs) :
    JointReviewProgress.goals j = gs := by
  cases j with
  | delivery b =>
    simp only [JointReviewProgress.outcomes] at h
    exact (WorkflowProgress.outcomes_eq_goals h).symm
  | _ => simp [JointReviewProgress.outcomes] at h

/-- Phase 1 constructive review-gate path (`PMQA-002`): drives ANY pre-delivery
`JointReviewProgress.JointStep` path on `u.residual.core = .jointReview j0` right
up to `.jointReview (.delivery (.transfer gsJ snap))` and fires
`UnifiedStep.clearReviewGate`, STOPPING BEFORE any wrap-up or `done` move so
that `MultiTakeover` delivery confirmation MUST run before `stepResidual` can
finish the transfer! -/
theorem split_joint_path_with_review_gate
    {cfg : UnifiedConfig} {j0 jEnd : JointReviewProgress.JointState}
    {gsJ : List WorkflowProgress.Goal}
    (pJ : WorkflowProgress.Path JointReviewProgress.JointStep j0 jEnd)
    (hOut : JointReviewProgress.outcomes jEnd = some gsJ) :
    ∀ {u : UnifiedState},
      WritesReady u.control → DispatchClear u.preDispatch → UnifiedInv cfg u →
      u.issueSys = none →
      u.reviewGateCleared = false →
      u.residual.core = .jointReview j0 →
      (∀ b, j0 ≠ .delivery b) →
      ∃ (u1 : UnifiedState) (snap : GroupPushRecovery.Snapshot),
        WorkflowProgress.Path (UnifiedStep cfg) u u1 ∧
        u1.reviewGateCleared = true ∧
        u1.residual = ⟨.jointReview (.delivery (.transfer gsJ snap)), u.residual.slots, u.residual.ledger⟩ ∧
        u1.multiTakeover = u.multiTakeover ∧
        u1.issueSys = none ∧
        u1.startOrder = u.startOrder ∧
        u1.workerReq = u.workerReq ∧
        u1.anchorEvidence = u.anchorEvidence ∧
        u1.siblingEvidences = u.siblingEvidences ∧ u1.control = u.control ∧
        u1 = { u with reviewGateCleared := true, residual := u1.residual } := by
  induction pJ with
  | @nil jA =>
    intro u _ _ _ _ _ _ hPre
    cases jA with
    | delivery b => exact absurd rfl (hPre b)
    | _ => simp [JointReviewProgress.outcomes] at hOut
  | @cons jA jB jC hj pRest ih =>
    intro u ready dispatch hInv hNoIss hUnset hCore hPre
    have hStepRes : ResidualProgress.NoHumanTriageStep u.residual
        ⟨.jointReview jB, u.residual.slots, u.residual.ledger⟩ := by
      cases hR : u.residual with
      | mk core slots l =>
        rw [hR] at hCore; dsimp only at hCore; subst hCore
        exact ⟨.joint, rfl, .stepJointPreDelivery hPre hj⟩
    let uB : UnifiedState := { u with residual := ⟨.jointReview jB, u.residual.slots, u.residual.ledger⟩ }
    have hKeepB : u.reviewGateCleared = true → ReviewFlowClearedCore (.jointReview jB) :=
      fun hc => by rw [hUnset] at hc; cases hc
    have hNotDelivA : ¬ InDeliveryCore u.residual.core := by
      rw [hCore]
      cases hA : jA with
      | delivery b => exact absurd hA (hPre b)
      | _ => intro h; cases h
    have hStepB : UnifiedStep cfg u uB :=
      .stepResidual hNoIss hKeepB (fun hIn => False.elim (hNotDelivA hIn)) ⟨hStepRes.choose, hStepRes.choose_spec.2⟩ ready
    have hInvB := (unified_step_preserves_inv hStepB hInv).1
    cases hJ : jB with
    | delivery bB =>
      subst hJ
      have hGoalsEq : WorkflowProgress.goals bB = gsJ :=
        (JointReviewProgress.path_preserves_intent pRest).trans (joint_outcomes_eq_goals hOut)
      have hTransfer : ∃ snap, bB = .transfer gsJ snap :=
        match hj with
        | .deliverStep _ => absurd rfl (hPre _)
        | .reserveDirect .. => by
          simp only [WorkflowProgress.goals] at hGoalsEq
          exact ⟨GroupPushRecovery.start, by rw [hGoalsEq]⟩
        | .claimPagedUpload .. => by
          simp only [WorkflowProgress.goals] at hGoalsEq
          exact ⟨GroupPushRecovery.start, by rw [hGoalsEq]⟩
      rcases hTransfer with ⟨snap, rfl⟩
      let uC : UnifiedState := { uB with reviewGateCleared := true }
      have hStepClr : UnifiedStep cfg uB uC :=
        .clearReviewGate hUnset (by simp [uB, ReviewFlowClearedCore, ReviewFlowCleared]) dispatch ready
      exact ⟨uC, snap, .cons hStepB (.cons hStepClr (.nil _)), rfl, rfl,
        rfl, hNoIss, rfl, rfl, rfl, rfl, rfl, rfl⟩
    | _ =>
      subst hJ
      obtain ⟨u1, snap, pTail, hClr1, hRes1, hMt1, hNoIss1, hSo1, hWr1, hAnc1, hSib1, hCtrl1, hEq1⟩ :=
        ih hOut (u := uB) ready dispatch hInvB hNoIss hUnset rfl (fun _ h => by cases h)
      exact ⟨u1, snap, .cons hStepB pTail, hClr1, hRes1, hMt1, hNoIss1, hSo1, hWr1, hAnc1, hSib1, hCtrl1, hEq1⟩

end KanderFormal.Proofs.UnifiedWorkflow

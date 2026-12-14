import KanderFormal.Proofs.UnifiedWorkflowRecoveryJournal
import KanderFormal.Proofs.UnifiedWorkflowProdClock
import KanderFormal.Proofs.UnifiedWorkflowRefinementReads
import KanderFormal.Proofs.UnifiedWorkflowRouteControls
import KanderFormal.Proofs.UnifiedWorkflowRouteLifts
import KanderFormal.Proofs.UnifiedWorkflowProgress
import KanderFormal.Proofs.UnifiedWorkflowRefinementOps

/-! Constructor-category route lifting, terminal path refinement, negative
controls, and `Audit.lean` registration (`UnifiedWorkflowRefinement`). -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## 1. Constructor-Category Route Lifting (`unifiedStep_lifts_to_prodStep`) -/

private theorem lift_nonTerminalBoard_entry {u : UnifiedState} {core core' : ResidualProgress.FlowCore}
    {slots l}
    (hEq : u.residual = ⟨core, slots, l⟩)
    (h : ResidualProgress.LiftBoardStep ResidualProgress.NonTerminalBoardStep core core') :
    ∃ entry : ProdWriteEntry, entry ≠ .postTaskRenew ∧
      entryAllows entry u { u with residual := ⟨core', slots, l⟩ } := by
  have pick : ∀ {b b' : WorkflowProgress.Board},
      ResidualProgress.NonTerminalBoardStep b b' →
      (IsReviewBoard b ∧ IsReviewBoard b') ∨
      (IsUploadBoard b ∨ IsUploadBoard b') ∨
      (¬ IsUploadBoard b ∧ ¬ IsUploadBoard b' ∧ IsTransferBoard b') := by
    intro b b' hs
    cases hs
    · exact .inl ⟨trivial, trivial⟩
    · exact .inl ⟨trivial, trivial⟩
    · exact .inl ⟨trivial, trivial⟩
    · exact .inl ⟨trivial, trivial⟩
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inl (.inr trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inl (.inl trivial))
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
    · exact .inr (.inr ⟨by simp [IsUploadBoard], by simp [IsUploadBoard], trivial⟩)
  cases h with
  | @single b b' hb =>
    rcases pick hb with ⟨h1, h2⟩ | hUp | ⟨hNu1, hNu2, hTr⟩
    · exact ⟨.postReviewsClose, by decide, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsReview, h1], Or.inl (by simp [CoreIsReview, h2])⟩)⟩
    · exact ⟨.postIntegrationRosterParts, by decide, Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsUpload]; exact hUp⟩⟩
    · exact ⟨.postIntegrationAction, by decide, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsPreDeliveryJoint], by simp [hEq, CoreIsUpload]; exact hNu1,
        by simp [CoreIsUpload]; exact hNu2, by simp [CoreIsTransfer]; exact hTr⟩)⟩
  | @joint b b' hb =>
    rcases pick hb with ⟨h1, h2⟩ | hUp | ⟨hNu1, hNu2, hTr⟩
    · exact ⟨.postReviewsClose, by decide, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsReview, h1], Or.inl (by simp [CoreIsReview, h2])⟩)⟩
    · exact ⟨.postIntegrationRosterParts, by decide, Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsUpload]; exact hUp⟩⟩
    · exact ⟨.postIntegrationAction, by decide, Or.inr (Or.inr ⟨rfl, by simp [hEq], by simp [hEq],
        by simp [hEq, CoreIsPreDeliveryJoint],
        by simp [hEq, CoreIsUpload]; exact hNu1,
        by simp [CoreIsUpload]; exact hNu2, by simp [CoreIsTransfer]; exact hTr⟩)⟩

private theorem lift_residual_labeled_entry {u : UnifiedState} {r0 res' : ResidualProgress.UnifiedState}
    {k : ResidualProgress.StepKind}
    (hEq : u.residual = r0)
    (hLab : ResidualProgress.LabeledStep k r0 res') :
    ∃ entry : ProdWriteEntry, entry ≠ .postTaskRenew ∧ entryAllows entry u { u with residual := res' } := by
  have label := hLab
  cases hLab with
  | stepNonTerminalBoard h =>
    exact lift_nonTerminalBoard_entry hEq h
  | @stepJointPreDelivery j j' slots l hPre _ =>
    have hRev : CoreIsReview (.jointReview j) := by
      cases j with
      | delivery b => exact absurd rfl (hPre b)
      | _ => trivial
    exact ⟨.postReviewsAction, by decide, Or.inr (Or.inr (Or.inl ⟨rfl, by simp [hEq], by simp [hEq],
      by simp [hEq, hRev], Or.inr (by simp [hEq, CoreIsPreDeliveryJoint]; exact hPre)⟩))⟩
  | advanceIntakeMember =>
    exact ⟨.postTaskMove, by decide, Or.inr (Or.inr (Or.inr (Or.inl ⟨rfl, _, _, by rw [hEq], rfl⟩)))⟩
  | archiveCancelledMember =>
    exact ⟨.postTaskMove, by decide, Or.inr (Or.inr (Or.inr (Or.inl ⟨rfl, _, _, by rw [hEq], rfl⟩)))⟩
  | @advanceWrapMember core bs as before after sl l w w' d hCore _ _ _ _ =>
    have hWrap : CoreIsWrap u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hWrap' : CoreIsWrap (ResidualProgress.withBoard core (.wrap (bs ++ [some w'] ++ as))) := by
      rcases hCore with rfl | rfl <;> trivial
    have hDoneEq :
        (ResidualProgress.replaceSlot before (ResidualProgress.nextWrapSlot sl w w' d) after).map
          (·.doneCommitted) = u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [ResidualProgress.replaceSlot, nextWrapSlot_doneCommitted]
    exact ⟨.postDispatchAction, by decide, Or.inr (Or.inr ⟨rfl, hWrap, hWrap', hDoneEq, by simp [hEq]⟩)⟩
  | @authorizeWrapUpGrant core bs as before after sl l w _ _ hCore _ _ _ _ _ =>
    have hWrap : CoreIsWrap u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hWrap' : CoreIsWrap (ResidualProgress.withBoard core (.wrap (bs ++ [some .prepared] ++ as))) := by
      rcases hCore with rfl | rfl <;> trivial
    have hDoneEq :
        (ResidualProgress.replaceSlot before
          { sl with execEpoch := sl.execEpoch + 1, execAuth := none, wrapUpGrantActive := true } after).map
          (·.doneCommitted) = u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [ResidualProgress.replaceSlot]
    exact ⟨.postDispatchAction, by decide, Or.inr (Or.inr ⟨rfl, hWrap, hWrap', hDoneEq, by simp [hEq]⟩)⟩
  | recordOrdinary => exact ⟨.putTaskResiduals, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, .inl (by rw [hEq]; exact label)⟩⟩
  | recordWrapUpGrant => exact ⟨.putTaskResiduals, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, .inr (by rw [hEq]; exact label)⟩⟩
  | @completeWrapMember core bs as before after sl l l' _ hCore _ _ _ hNotDone _ _ _ _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hNe : (ResidualProgress.replaceSlot before
        { sl with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false } after).map
        (·.doneCommitted) ≠ u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]
      exact replaceSlot_doneCommitted_ne before after sl _ hNotDone rfl
    exact ⟨.postTaskMove, by decide, .inr (.inr (.inr (.inr (.inl ⟨rfl, hIn, hNe⟩))))⟩
  | @completeReplacement0 core _ _ s0 s1 s2 _ _ hCore _ _ hNotDone _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hNe : ([{ s0 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s1, s2].map
        (·.doneCommitted)) ≠ u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [hNotDone]
    exact ⟨.postTaskMove, by decide, .inr (.inr (.inr (.inr (.inl ⟨rfl, hIn, hNe⟩))))⟩
  | @completeReplacement1 core _ _ s0 s1 s2 _ _ hCore _ _ hNotDone _ _ =>
    have hIn : InDeliveryCore u.residual.core := by rw [hEq]; rcases hCore with rfl | rfl <;> trivial
    have hNe : ([s0, { s1 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s2].map
        (·.doneCommitted)) ≠ u.residual.slots.map (·.doneCommitted) := by
      rw [hEq]; simp [hNotDone]
    exact ⟨.postTaskMove, by decide, .inr (.inr (.inr (.inr (.inl ⟨rfl, hIn, hNe⟩))))⟩
  | proposeTriage => exact ⟨.postResidualsTriageAgent, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, by rw [hEq]; exact label⟩⟩
  | decideTriageHuman => exact ⟨.postResidualsTriageHuman, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, by rw [hEq]; exact label⟩⟩
  | decideTriageLeader => exact ⟨.postResidualsTriageLeader, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, by rw [hEq]; exact label⟩⟩
  | acceptProposalsHuman => exact ⟨.postResidualsAcceptHuman, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, by rw [hEq]; exact label⟩⟩
  | acceptProposalsLeader => exact ⟨.postResidualsAcceptLeader, by decide,
    ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, by rw [hEq]; exact label⟩⟩
  | pruneArchived => exact ⟨.loopArchiveCleanupCompaction, by decide,
    .inr ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, .inl (by rw [hEq]; exact label)⟩⟩
  | deleteExternalTarget => exact ⟨.loopArchiveCleanupCompaction, by decide,
    .inr ⟨⟨rfl, by simp [hEq], by simp [hEq]⟩, .inr (by rw [hEq]; exact label)⟩⟩

private theorem renewBinding_of_ne {e : ProdWriteEntry} (hNe : e ≠ .postTaskRenew)
    (u u' : UnifiedState) : RenewBinding e none u u' :=
  ⟨fun h => absurd h hNe, fun _ h => by cases h⟩

/-- Passive expiry is handled separately, without an HTTP request. -/
private theorem lift_active_write {cfg : UnifiedConfig} {a : ProdState} {u' : UnifiedState}
    (hU : UnifiedStep cfg (project a) u')
    (active : ∀ d, ¬ PassiveExpiry a u' d) (due : LeaseWriteReady a u') :
    ∃ (entry : ProdWriteEntry) (renewTask : Option Nat),
      entryAllows entry (project a) u' ∧
      ProdStep cfg a (applyUnifiedToProd a renewTask u' entry) := by
  cases hU with
  | orderTxn id txn clear ready evidence =>
    have edge := UnifiedStep.orderTxn (cfg := cfg) (u := project a) id txn clear ready evidence
    cases hk : txn.kind with
    | bind =>
      have allow : entryAllows .postTaskClaim (project a) (applyTxn (project a) id txn) :=
        .inr (.inr (.inr ⟨cfg, id, txn, evidence, hk, rfl⟩))
      exact ⟨_, none, allow, .execUnified .postTaskClaim none edge allow (renewBinding_of_ne (by decide) _ _) due⟩
    | takeover changes =>
      have allow : entryAllows .postTaskTakeover (project a) (applyTxn (project a) id txn) :=
        .inr ⟨changes, cfg, id, txn, evidence, hk, rfl⟩
      exact ⟨_, none, allow, .execUnified .postTaskTakeover none edge allow (renewBinding_of_ne (by decide) _ _) due⟩
    | release =>
      have allow : entryAllows .postTaskExecution (project a) (applyTxn (project a) id txn) :=
        .inr (.inr ⟨cfg, id, txn, evidence, hk, rfl⟩)
      exact ⟨_, none, allow, .execUnified .postTaskExecution none edge allow (renewBinding_of_ne (by decide) _ _) due⟩
  | reorder id ok ready =>
    exact ⟨.postStartOrders, none, .inr ⟨_, id, ok, rfl⟩,
      .execUnified .postStartOrders none (.reorder id ok ready) (.inr ⟨_, id, ok, rfl⟩)
        (renewBinding_of_ne (by decide) _ _) due⟩
  | @stepLinkedOrder id next other hs bound atomic ready =>
    obtain ⟨e, ne, ha⟩ := named_order_route_lift (p := cfg.startOrderParams) (auth := cfg.startOrderAuth)
      (project a) id (t := next) (by simpa [taskOrder, other] using hs)
    simp only [putFocus, ite_eq_right other] at ha
    exact lift_checked_commit (.stepLinkedOrder id other hs bound atomic ready)
      ha (renewBinding_of_ne ne _ _) due
  | stepStartOrder hs bound atomic ready =>
    obtain ⟨e, ne, ha⟩ := order_route_lift (project a) hs
    exact lift_checked_commit (.stepStartOrder hs bound atomic ready) ha (renewBinding_of_ne ne _ _) due
  | notePosted n t ok ready =>
    have allow : entryAllows .postTaskRequests (project a)
        {project a with control := postRequest (project a).control n t} :=
      ⟨_,_,_,_,n,t,ok,rfl⟩
    exact ⟨_,none,allow,.execUnified .postTaskRequests none (.notePosted n t ok ready)
      allow (renewBinding_of_ne (by decide) _ _) due⟩
  | @forgetLost key gen lost =>
    exact lift_checked_commit (e := .loopWorkerServe) (.forgetLost key gen lost)
      (.inr (.inr (.inr ⟨key,gen,lost,rfl⟩))) (renewBinding_of_ne (by decide) _ _) due
  | @stepOtherRequest id other t hs bound ready =>
    obtain ⟨e, ne, ha⟩ := named_request_route_lift (cl := cfg.wrClP) (rq := cfg.wrRqP)
      (wd := cfg.wrWdP) (wr := cfg.wrWrP) (project a) id (t := t)
      (by simpa [requestAt, other] using hs) (by simpa [requestAt, other] using bound)
    simp only [writeRequest, ite_eq_right other] at ha
    exact lift_checked_commit (.stepOtherRequest id other hs bound ready)
      ha (renewBinding_of_ne ne _ _) due
  | stepWorkerRequest hs bound ready =>
    obtain ⟨e, ne, ha⟩ := request_route_lift (project a) hs bound
    exact lift_checked_commit (.stepWorkerRequest hs bound ready) ha (renewBinding_of_ne ne _ _) due
  | stepPreExisting hSome hs bound ready =>
    exact ⟨.postDispatchAction, none, Or.inr (Or.inl rfl),
      .execUnified .postDispatchAction none (.stepPreExisting hSome hs bound ready) (Or.inr (Or.inl rfl)) (renewBinding_of_ne (by decide) _ _) due⟩
  | stepDynamicStray hSome hs bound ready =>
    exact ⟨.postReviewsAction, none, Or.inr (Or.inl rfl),
      .execUnified .postReviewsAction none (.stepDynamicStray hSome hs bound ready) (Or.inr (Or.inl rfl)) (renewBinding_of_ne (by decide) _ _) due⟩
  | stepDynamicReopen hSome hs bound ready =>
    exact ⟨.postGroupReconcile, none, .inl (.inl (.inl rfl)),
      .execUnified .postGroupReconcile none (.stepDynamicReopen hSome hs bound ready) (.inl (.inl (.inl rfl))) (renewBinding_of_ne (by decide) _ _) due⟩
  | stepReviewPub hs bound ready =>
    obtain ⟨e, ne, ha⟩ := publication_route_lift (project a) hs
    exact lift_checked_commit (.stepReviewPub hs bound ready) ha (renewBinding_of_ne ne _ _) due
  | clearReviewGate hUnset hCleared bound ready =>
    exact ⟨.postReviewsClose, none, Or.inl rfl,
      .execUnified .postReviewsClose none (.clearReviewGate hUnset hCleared bound ready) (Or.inl rfl) (renewBinding_of_ne (by decide) _ _) due⟩
  | prepareRun q run ok ready =>
    exact ⟨.postReviewsRuntimePrepare, none, ⟨q, run, ok, rfl⟩,
      .execUnified .postReviewsRuntimePrepare none (.prepareRun q run ok ready)
        ⟨q, run, ok, rfl⟩ (renewBinding_of_ne (by decide) _ _) due⟩
  | executeTaskWrite r x ok hi ready =>
    have frame := ledgerAllows (u := project a) cfg r x ok
    exact lift_checked_commit (.executeTaskWrite r x ok hi ready) frame
      (renewBinding_of_ne (ledgerNotRenew _) _ _) due
  | attestDelivery receipt m noIssue valid ready =>
    exact ⟨.postTaskDeliveries, none, ⟨receipt, m, valid, rfl⟩,
      .execUnified .postTaskDeliveries none (.attestDelivery receipt m noIssue valid ready)
        ⟨receipt, m, valid, rfl⟩ (renewBinding_of_ne (by decide) _ _) due⟩
  | @stepMultiTakeover mt' hNoIss hGate hMt recorded ready stable =>
    have hPick : ∃ (entry : ProdWriteEntry) (renewTask : Option Nat),
        entryAllows entry (project a) { project a with multiTakeover := mt' } ∧
        ∃ request, RenewBinding entry renewTask (project a) { project a with multiTakeover := mt' } request := by
      have renewBinding_of_ne {e : ProdWriteEntry} (ne : e ≠ .postTaskRenew)
          (u v : UnifiedState) : ∃ request, RenewBinding e none u v request :=
        ⟨none, renewBinding_of_ne ne u v⟩
      cases hMt with
      | advanceToTodo hGet _ hMove =>
        exact ⟨.postTaskMove, none, Or.inr (Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, Or.inl (card_move_col hMove)⟩)), renewBinding_of_ne (by decide) _ _⟩
      | claimMember publish hGet hCol hMove hClaim =>
        rw [ServerClaim.step_claim] at hClaim
        split at hClaim
        · have hEq := ServerClaim.enc_inj (Option.some.inj hClaim); subst hEq
          exact ⟨.postTaskClaim, none, .inl (memberSlotsRel_setSlot hGet
            ⟨hCol, card_move_col hMove, rfl, rfl, by cases publish <;> simp, rfl, rfl, rfl⟩), renewBinding_of_ne (by decide) _ _⟩
        · cases hClaim
      | @editSpec i m q hGet col auth =>
        exact ⟨.putTaskDocument, none, .inr (.inr ⟨i,m,q,hGet,col,auth,rfl⟩), renewBinding_of_ne (by decide) _ _⟩
      | submitMember _ _ hGet _ _ _ _ hMove _ pub =>
        exact ⟨.postTaskMove, none, .inr (.inr (.inr (.inr (.inr (.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, card_move_col hMove,
            eq_of_beq (MultiTakeoverProgress.memberAccepts_publication_iff .. |>.mp pub).2.2.1⟩)))))), renewBinding_of_ne (by decide) _ _⟩
      | republishMember _ _ hGet _ hCol _ _ _ _ pub =>
        exact ⟨.postTaskMove, none, .inr (.inr (.inr (.inr (.inr (.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, hCol,
            eq_of_beq (MultiTakeoverProgress.memberAccepts_publication_iff .. |>.mp pub).2.2.1⟩)))))), renewBinding_of_ne (by decide) _ _⟩
      | archiveCancelMember _ hGet _ _ _ _ hMove _ =>
        exact ⟨.postTaskMove, none, Or.inr (Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, Or.inr ⟨card_move_col hMove, rfl⟩⟩)), renewBinding_of_ne (by decide) _ _⟩
      | withdrawAfterReserve _ hGet _ _ _ _ _ _ hMove _ =>
        exact ⟨.postTaskMove, none, .inr (.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, Or.inr ⟨card_move_col hMove, rfl⟩⟩)), renewBinding_of_ne (by decide) _ _⟩
      | expireMember hGet hExp => exact (active _ (.member hGet hExp)).elim
      | @renewMember idx m cl' gen tok hGet hRen =>
        have kernel := hRen
        rw [ServerClaim.step_renew] at hRen
        split at hRen
        · rename_i hc
          have hEq := (ServerClaim.enc_inj (Option.some.inj hRen)).symm; subst hEq
          have hSt2 : m.claim.st = 2 := hc.2.2.1
          exact ⟨.postTaskRenew, some m.taskID,
            memberSlotsRel_setSlot hGet ⟨rfl, hSt2, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩,
            some ⟨idx, m.taskID, gen, tok⟩,
            fun _ => ⟨m.taskID, rfl, _, m, rfl, rfl, hGet, rfl, kernel, rfl⟩,
            fun tid hT => by cases hT; exact ⟨rfl, _, m, rfl, rfl, hGet, rfl, kernel, rfl⟩⟩
        · cases hRen
      | releaseMember _ _ hGet hRel =>
        rw [ServerClaim.step_release] at hRel
        split at hRel
        · rename_i hc
          have hEq := (ServerClaim.enc_inj (Option.some.inj hRel)).symm; subst hEq
          exact ⟨.postTaskExecution, none, .inl (memberSlotsRel_setSlot hGet
            ⟨rfl, hc.2.2.1, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩), renewBinding_of_ne (by decide) _ _⟩
        · cases hRel
      | auditMember _ hGet hAud =>
        rw [ServerClaim.step_audit] at hAud
        split at hAud
        · have hEq := (ServerClaim.enc_inj (Option.some.inj hAud)).symm; subst hEq
          exact ⟨.postGroupRecover, none, Or.inl (memberSlotsRel_setSlot hGet
            ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩), renewBinding_of_ne (by decide) _ _⟩
        · cases hAud
      | takeoverMember _ _ _ _ hGet hTk =>
        rw [ServerClaim.step_takeover] at hTk
        split at hTk
        · have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
          exact ⟨.postTaskTakeover, none, .inl (memberSlotsRel_setSlot hGet
            ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩), renewBinding_of_ne (by decide) _ _⟩
        · cases hTk
      | reclaimMember _ _ _ _ hGet hCol hMove hTk =>
        rw [ServerClaim.step_takeover] at hTk
        split at hTk
        · have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
          exact ⟨.postTaskReclaim, none, memberSlotsRel_setSlot hGet
            ⟨hCol, card_move_col hMove, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, renewBinding_of_ne (by decide) _ _⟩
        · cases hTk
      | sealReview => exact ⟨.postReviewsClose, none, Or.inr (Or.inl rfl), renewBinding_of_ne (by decide) _ _⟩
      | claimCoord g room d h =>
        exact ⟨.postGroupClaim, none, ⟨rfl, ⟨g, room, d, h⟩, claim_advances_checkpoint _ ⟨g, room, d, h⟩⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | renewCoord g tg h =>
        exact ⟨.postGroupRenew, none, ⟨rfl, g, tg, h⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | expireCoord h => exact (active _ (.coordinator h)).elim
      | stopCoord g tg h =>
        exact ⟨.postGroupObservation, none, ⟨rfl, g, tg, h⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | releaseCoord g tg h =>
        exact ⟨.postGroupRelease, none, ⟨rfl, g, tg, h⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | startPagedUpload _ _ up =>
        refine ⟨.postIntegrationRosterParts, none, .inl ⟨rfl, ?_⟩, renewBinding_of_ne (by decide) _ _⟩
        rintro ⟨a, hs, hf, ht⟩
        simp [up] at hs
      | storeUploadPart _ up =>
        refine ⟨.postIntegrationRosterParts, none, .inl ⟨rfl, ?_⟩, renewBinding_of_ne (by decide) _ _⟩
        rintro ⟨a, hs, hf, ht⟩
        rw [up] at hs; cases hs; simp [hf] at ht
      | repeatUploadPart _ _ up =>
        refine ⟨.postIntegrationRosterParts, none, .inl ⟨rfl, ?_⟩, renewBinding_of_ne (by decide) _ _⟩
        rintro ⟨a, hs, hf, ht⟩
        rw [up] at hs; cases hs; rw [up] at ht; have e := congrArg MultiTakeoverModel.UploadSession.fresh (Option.some.inj ht); simp [hf] at e
      | expireUpload h hFresh => exact (active _ (.upload h hFresh)).elim
      | refreshUpload up =>
        refine ⟨.postIntegrationRosterParts, none, .inl ⟨rfl, ?_⟩, renewBinding_of_ne (by decide) _ _⟩
        rintro ⟨a, hs, hf, ht⟩
        rw [up] at hs; cases hs; simp at ht
      | abortUpload up =>
        refine ⟨.postIntegrationRosterParts, none, .inl ⟨rfl, ?_⟩, renewBinding_of_ne (by decide) _ _⟩
        rintro ⟨a, hs, hf, ht⟩
        rw [up] at hs; cases hs; simp at ht
      | reserveDirect g r a rg rr c _ _ _ _ _ _ _ h =>
        exact ⟨.postIntegrationClaim, none, .inl ⟨rfl, ⟨g, r, a, rg, rr, c, h⟩, rfl⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | reserveFromUpload g r a rg rr c _ up _ _ _ _ _ _ _ _ _ h =>
        exact ⟨.postIntegrationRosterClaim, none, .inl ⟨rfl, ⟨g, r, a, rg, rr, c, h⟩, by simp [up], rfl⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | renewTarget g tg ag _ h =>
        exact ⟨.postIntegrationRenew, none, ⟨rfl, g, tg, ag, h⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | expireTarget h => exact (active _ (.target h)).elim
      | releaseTarget g tg rev room _ h =>
        exact ⟨.postIntegrationAction, none, .inl ⟨rfl, .inl ⟨rfl, g, tg, rev, room, h⟩⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | recordPushIntent g tg ag rev room _ _ h =>
        exact ⟨.postIntegrationAction, none, .inl ⟨rfl, .inr (.inl ⟨rfl, g, tg, ag, rev, room, h⟩)⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | applyCurrentPush => exact ⟨.loopSessionIntegrate, none, Or.inl rfl, renewBinding_of_ne (by decide) _ _⟩
      | applyRacedPush => exact ⟨.loopSessionIntegrate, none, Or.inl rfl, renewBinding_of_ne (by decide) _ _⟩
      | confirmTarget g tg ag rev room _ _ _ _ _ h =>
        exact ⟨.postIntegrationAction, none, .inl ⟨rfl, .inr (.inr ⟨rfl, g, tg, ag, rev, room, h⟩)⟩,
          renewBinding_of_ne (by decide) _ _⟩
      | prepareWrap hGet =>
        exact ⟨.postDispatchAction, none, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, Or.inl rfl⟩), renewBinding_of_ne (by decide) _ _⟩
      | endWrap _ _ hGet =>
        exact ⟨.postDispatchAction, none, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, Or.inl rfl⟩), renewBinding_of_ne (by decide) _ _⟩
      | acceptWrap _ _ hGet hCol _ _ hMove =>
        exact ⟨.postDispatchAction, none, Or.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, rfl, rfl, Or.inr ⟨hCol, card_move_col hMove⟩⟩), renewBinding_of_ne (by decide) _ _⟩
      | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ _ hMove =>
        exact ⟨.postTaskMove, none, .inr (.inr (.inl (memberSlotsRel_setSlot hGet
          ⟨rfl, rfl, rfl, card_move_col hMove, rfl⟩))), renewBinding_of_ne (by decide) _ _⟩
    obtain ⟨entry, renewTask, hAllow, _, hRB⟩ := hPick
    exact lift_checked_commit (.stepMultiTakeover hNoIss hGate hMt recorded ready stable) hAllow hRB due
  | stepTargetCommit stable client write ready =>
    exact ⟨.loopSessionIntegrate, none, .inr (.inr (.inr ⟨_, _, write, rfl⟩)),
      .execUnified .loopSessionIntegrate none (.stepTargetCommit stable client write ready)
        (.inr (.inr (.inr ⟨_, _, write, rfl⟩))) (renewBinding_of_ne (by decide) _ _) due⟩
  | stepTargetRewrite allowFaults hSome hs before bound ready =>
    exact ⟨.loopSessionIntegrate, none, Or.inr (Or.inl rfl),
      .execUnified .loopSessionIntegrate none (.stepTargetRewrite allowFaults hSome hs before bound ready)
        (Or.inr (Or.inl rfl)) (renewBinding_of_ne (by decide) _ _) due⟩
  | @stepResidual res' hNoIss hKeep hMtConf hs ready =>
    obtain ⟨k, hLab⟩ := hs
    obtain ⟨entry, hNe, hAllow⟩ := lift_residual_labeled_entry (u := project a) rfl hLab
    exact lift_checked_commit (.stepResidual hNoIss hKeep hMtConf ⟨k, hLab⟩ ready) hAllow (renewBinding_of_ne hNe _ _) due
  | recoverHolders noneYet confirmed membersReady ready =>
    exact ⟨.postGroupRecover, none, .inr (.inr (.inr rfl)), .execUnified .postGroupRecover none
      (.recoverHolders noneYet confirmed membersReady ready) (.inr (.inr (.inr rfl))) (renewBinding_of_ne (by decide) _ _) due⟩
  | stepRoster current gate update kept ready =>
    have hu := UnifiedStep.stepRoster (cfg := cfg) current gate update kept ready
    cases update with
    | add =>
      exact ⟨.postReviewsAction, none, .inr (.inr (.inr (.inl ⟨_, rfl, rfl⟩))), .execUnified .postReviewsAction
        none hu (.inr (.inr (.inr (.inl ⟨_, rfl, rfl⟩)))) (renewBinding_of_ne (by decide) _ _) due⟩
    | remove => simp at kept
  | @stepDetach r r' m card i current gate update slot removed free idle ready =>
    have hu := UnifiedStep.stepDetach (cfg := cfg) i current gate update slot removed free idle ready
    have ha : entryAllows .postGroupRemoveMember (project a) (withoutPeer (project a) r' i) := by
      refine ⟨r, r', m, card, current, gate, update, List.mem_of_getElem? slot, ?_, ?_, removed, i, slot, rfl⟩
      · exact free.1
      · exact free.2
    exact ⟨.postGroupRemoveMember, none, ha, .execUnified .postGroupRemoveMember none hu ha
      (renewBinding_of_ne (by decide) _ _) due⟩
  | stepDetached claim current op ready =>
    have hu := UnifiedStep.stepDetached (cfg := cfg) claim current op ready
    cases claim with
    | false =>
      have ha := fun {r r'} (hr : (project a).roster = some r)
          (step : DetachedStep (project a).multiTakeover r false r') =>
        show entryAllows .postTaskMove (project a) { project a with roster := some r' } from
          .inr (.inr (.inr (.inr (.inr (.inr ⟨_, _, hr, step, rfl⟩)))))
      exact ⟨_, none, ha current op, .execUnified .postTaskMove none hu (ha current op)
        (renewBinding_of_ne (by decide) _ _) due⟩
    | true =>
      exact ⟨.postTaskClaim, none, .inr (.inl ⟨_, _, current, op, rfl⟩), .execUnified .postTaskClaim none hu
        (.inr (.inl ⟨_, _, current, op, rfl⟩)) (renewBinding_of_ne (by decide) _ _) due⟩
  | reconcile q next checked ready =>
    exact ⟨.postGroupReconcile, none, .inl (.inr ⟨_, q, next, checked, rfl⟩),
      .execUnified .postGroupReconcile none (.reconcile q next checked ready)
        (.inl (.inr ⟨_, q, next, checked, rfl⟩)) (renewBinding_of_ne (by decide) _ _) due⟩
  | @stepControl c' hC scope =>
    have hPick : ∃ entry : ProdWriteEntry, entry ≠ .postTaskRenew ∧ entryAllows entry (project a) { project a with control := c' } := by
      cases hC with
      | @shell k e s h =>
        by_cases reclaim : ReclaimSchedule k e
        · exact ⟨.loopWorkerReclaim, by decide, _, k, e, s, reclaim, h, rfl⟩
        refine ⟨shellOwner k, by cases k <;> decide, ?_⟩
        have frame : OnlyShell (shellOwner k) (project a)
            { project a with control := putShell (project a).control k s } := ⟨k, s, rfl, rfl⟩
        cases k <;> first | exact Or.inr frame | exact Or.inr (Or.inl frame)
      | recoverPolicy => exact ⟨.putProjectPolicy, by decide, rfl⟩
      | recoverBinding => exact ⟨.postProjectBinding, by decide, Or.inl rfl⟩
      | beginImport | resumeImport => exact ⟨.postProjectImport, by decide, rfl⟩
      | @cardMgmt e s _ h =>
        by_cases confirm : e.name = "confirmRequest"
        · cases e; simp only at confirm; subst confirm
          exact ⟨.postTaskConfirm, by decide, ⟨_, _, s, h, rfl⟩⟩
        · exact ⟨.postTasks, by decide, rfl⟩
      | serverReceipt => exact ⟨.postTaskObservation, by decide, rfl⟩
      | policy => exact ⟨.putProjectPolicy, by decide, rfl⟩
      | @binding e s _ _ _ h =>
        by_cases reg : RegistrationEvent e
        · exact ⟨.postProjects, by decide, ⟨_, e, s, reg, h, rfl⟩⟩
        · exact ⟨.postProjectBinding, by decide, Or.inl rfl⟩
      | hostHeartbeat => exact ⟨.postHostHeartbeat, by decide, rfl⟩
      | issueImport => exact ⟨.postIssuesImport, by decide, rfl⟩
      | archivePrune => exact ⟨.loopArchiveCleanupCompaction, by decide, Or.inl rfl⟩
      | reviewCompaction => exact ⟨.loopArchiveCleanupCompaction, by decide, Or.inl rfl⟩
      | serverGC => exact ⟨.postServerGC, by decide, rfl⟩
      | serverGCRoster => exact ⟨.postServerGC, by decide, rfl⟩
      | clientGC => exact ⟨.loopClientGC, by decide, Or.inl rfl⟩
      | startupLoad => exact ⟨.loopStartupOpenReopen, by decide, rfl⟩
      | importPub => exact ⟨.postProjectImport, by decide, rfl⟩
      | maintStep => exact ⟨.loopRebuildWorkerRecovery, by decide, rfl⟩
    obtain ⟨entry, hNe, hAllow⟩ := hPick
    exact lift_checked_commit (.stepControl hC scope) hAllow (renewBinding_of_ne hNe _ _) due
  | attachAnchorReport rep hNoIss ready =>
    exact ⟨.putTaskDocument, none, .inr (.inl rfl),
      .execUnified .putTaskDocument none (.attachAnchorReport rep hNoIss ready) (.inr (.inl rfl)) (renewBinding_of_ne (by decide) _ _) due⟩
  | attachSiblingReport rep hNoIss hSibs ready =>
    exact ⟨.putTaskDocument, none, .inr (.inl rfl),
      .execUnified .putTaskDocument none (.attachSiblingReport rep hNoIss hSibs ready) (.inr (.inl rfl)) (renewBinding_of_ne (by decide) _ _) due⟩
  | admitIssueResult gs ev sys0 hNone hAdm ready =>
    exact ⟨.postIssuesResultsSave, none, rfl,
      .execUnified .postIssuesResultsSave none (.admitIssueResult gs ev sys0 hNone hAdm ready) rfl (renewBinding_of_ne (by decide) _ _) due⟩
  | stepIssueProvider hSome hs ready =>
    exact ⟨.postIssuesResultsSave, none, rfl,
      .execUnified .postIssuesResultsSave none (.stepIssueProvider hSome hs ready) rfl (renewBinding_of_ne (by decide) _ _) due⟩

private theorem lift_published {cfg : UnifiedConfig} {a : ProdState} {u' : UnifiedState}
    (clear : MainClear (project a))
    (published : a.controlFiles.recoveryLeasePending = false)
    (hU : UnifiedStep cfg (project a) u') :
    ∃ b, WorkflowProgress.Path (ProdStep cfg) a b ∧ project b = u' := by
  by_cases passive : ∃ d, PassiveExpiry a u' d
  · obtain ⟨d, event⟩ := passive
    exact ⟨clockCut a u' (d - a.env.now), .cons (.tickClock _ (.expire event (by omega) hU published)) (.nil _),
      (passive_projection event _).1⟩
  by_cases due : LeaseWriteReady a u'
  · obtain ⟨e, task, _, step⟩ := lift_active_write hU (fun d h => passive ⟨d, h⟩) due
    exact ⟨applyUnifiedToProd a task u' e, .cons step (.nil _), rfl⟩
  let delta := takeoverFloor a u' - a.env.now
  let c := clockCut a (project a) delta
  have wait : ProdStep cfg a c := .tickClock _ (.waitForProtection u' hU due rfl)
  have reached : LeaseWriteReady c u' := by
    refine ⟨?_, .inl published, .inr (.inr (.inl clear))⟩
    change takeoverFloor a u' ≤ a.env.now + (takeoverFloor a u' - a.env.now)
    omega
  by_cases expiry : ∃ d, PassiveExpiry c u' d
  · obtain ⟨d, event⟩ := expiry
    exact ⟨clockCut c u' (d - c.env.now), .cons wait (.cons (.tickClock _ (.expire event (by omega) hU published))
      (.nil _)), (passive_projection event _).1⟩
  obtain ⟨e, task, _, hs⟩ := lift_active_write (a := c) hU (fun d h => expiry ⟨d, h⟩) reached
  exact ⟨_, .cons wait (.cons hs (.nil _)), rfl⟩

theorem unifiedStep_lifts_to_prodStep {cfg : UnifiedConfig} {a : ProdState} {u' : UnifiedState}
    (clear : MainClear (project a))
    (hU : UnifiedStep cfg (project a) u') :
    ∃ b, WorkflowProgress.Path (ProdStep cfg) a b ∧ project b = u' := by
  cases h : a.controlFiles.recoveryLeasePending with
  | false => exact lift_published clear h hU
  | true =>
    obtain ⟨s,worker,proj,published,_⟩ := companion_recovery_progress cfg (invalidate a) rfl clear
    have same : project s = project a := proj
    obtain ⟨b,path,eq⟩ := lift_published (a := s) (same.symm ▸ clear) published (same.symm ▸ hU : UnifiedStep cfg (project s) u')
    exact ⟨b, .cons .invalidateIndex (worker.append path), eq⟩

private theorem path_well_formed {cfg : UnifiedConfig} {p q : ProdState}
    (path : WorkflowProgress.Path (ProdStep cfg) p q) (wf : ProdWellFormed cfg p) : ProdWellFormed cfg q := by
  induction path with
  | nil => exact wf
  | cons hs _ ih => exact ih (prod_step_refines_unified wf hs).1

/-! ## 2. Concrete terminal path refinement (`prod_refines_unified_terminal_path`) -/

theorem prod_refines_unified_terminal_path
    {cfg : UnifiedConfig}
    {gs : List WorkflowProgress.Goal}
    {p : ProdState} {sMid : JointReviewProgress.JointState}
    {ops : List JointReviewReworkOps.ReworkOp}
    {mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry} {basis : String}
    {pages : List JointReviewProgress.DeliveryUploadPage}
    {o : ReviewedDelivery.Observation} {header : JointReviewProgress.UploadHeader}
    {actor : JointReviewProgress.UploadActor}
    {grant : Option IssueProviderModel.UserGrant} {goal : IssueProviderModel.Outcome}
    (inputs : RecoveryInputs cfg.control)
    (hWF : ProdWellFormed cfg p)
    (hNoIss : (project p).issueSys = none)
    (linked : FiniteOrders (project p).control)
    (hWrPref : WorkerRequestProgress.Path
      (WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP)
      WorkerRequestProgress.initJoint (project p).workerReq)
    (hCore : (project p).residual.core = .jointReview sMid)
    (hPre : ∀ b, sMid ≠ .delivery b)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (hMultiPref : UnifiedProgressPrefix cfg (project p) gs)
    (pre : UnifiedProgressPreconditions cfg (project p) gs grant goal) :
    ∃ (pEnd : ProdState) (sysEnd : IssueProviderModel.Sys),
      WorkflowProgress.Path (ProdStep cfg) p pEnd ∧
      ProdWellFormed cfg pEnd ∧
      (∃ mid tick stale, WorkflowProgress.Path (ProdStep cfg) p mid ∧
        tick = clockCut mid (project mid) 1 ∧ ProdStep cfg mid tick ∧
        stale = invalidate tick ∧
        ProdStep cfg tick stale ∧ (readView stale).taskList = none ∧
        WorkflowProgress.Path (ProdStep cfg) stale pEnd ∧ pEnd.taskIndex.indexVersion = mid.taskIndex.indexVersion + 1) ∧
      pEnd.taskIndex.rebuilding = false ∧
      readView pEnd = abstractReadViews (project pEnd) pEnd.controlFiles.claimExpiresAt
        false pEnd.env.now
        pEnd.controlFiles.groupBranchSnapshot pEnd.localJournals.eventLogCursor
        pEnd.localJournals.eventRetentionFloor pEnd.boardFiles.compactionWarning (readMetadata pEnd) ∧
      AllOrdersDrained (project p) (project pEnd) ∧ AllRequestsDrained (project p) (project pEnd) ∧
      (readView pEnd).outcomes = some (.deliver :: gs) ∧
      (readView pEnd).issueSys = some sysEnd ∧
      IssueProviderModel.satisfies goal sysEnd ∧
      IssueProviderModel.durableReadBack cfg.issueParams sysEnd =
        some ⟨sysEnd.rev, sysEnd.workSet, sysEnd.priorRecords, sysEnd.record, sysEnd.decisions⟩ := by
  have start : ProdStep cfg p (invalidate p) := .invalidateIndex
  obtain ⟨base,box,worker,same,history,clean,_⟩ :=
    recovery_worker_progress inputs (prod_step_refines_unified hWF start).1 rfl
  have initial : WorkflowProgress.Path (ProdStep cfg) p base := .cons start worker
  have valid := path_well_formed initial hWF
  have recovered : UnifiedInv cfg (withJournal (project p) box) := same ▸ valid.unifiedInv
  have prefix' : UnifiedProgressPrefix cfg (withJournal (project p) box) gs := by
    obtain ⟨a,empty,hist⟩ := hMultiPref.history
    exact ⟨⟨a,empty,hist.append (same ▸ history)⟩,hMultiPref.goals,hMultiPref.aligned⟩
  have pre' : UnifiedProgressPreconditions cfg (withJournal (project p) box) gs grant goal :=
    {pre with}
  obtain ⟨v, sysEnd, pUni, _, orders, _, requests, hOutV, _, hIssV, hSat, hRB, _⟩ :=
    unified_workflow_progress_rework (actor := actor) recovered hNoIss
      linked hWrPref hCore hPre hAdm prefix' pre'
  let absView : ProdState → UnifiedState → ReadViews := fun a u =>
    abstractReadViews u a.controlFiles.claimExpiresAt a.taskIndex.rebuilding a.env.now
      a.controlFiles.groupBranchSnapshot a.localJournals.eventLogCursor
      a.localJournals.eventRetentionFloor a.boardFiles.compactionWarning (readMetadata a)
  let inv := fun a => ProdWellFormed cfg a ∧ MainClear (project a)
  have hLiftStep : ∀ a {u'}, inv a → UnifiedStep cfg (project a) u' →
      ∃ b, WorkflowProgress.Path (ProdStep cfg) a b ∧ inv b ∧ project b = u' := by
    intro a u' hWa hU
    obtain ⟨b, hs, hp⟩ := unifiedStep_lifts_to_prodStep hWa.2 hU
    exact ⟨b, hs, ⟨path_well_formed hs hWa.1, hp.symm ▸ hWa.2.preserved hU⟩, hp⟩
  obtain ⟨pMid, suffix, hWFMid, hProjMid, _⟩ :=
    lift_unified_terminal_path inv (ProdStep cfg) project readView absView
      hLiftStep (fun _ hW => readView_agrees_with_project hW.1) base ⟨valid,clean⟩
      (same.symm ▸ pUni : WorkflowProgress.Path (UnifiedStep cfg) (project base) v)
  have pProd1 := initial.append suffix
  let tick := clockCut pMid (project pMid) 1
  have time : ProdStep cfg pMid tick := .tickClock 1 (.sealed (by rw [hProjMid, hIssV]; simp))
  let stale := invalidate tick
  have invalidated : ProdStep cfg tick stale := .invalidateIndex
  obtain ⟨pEnd,rebuild,unchanged,_,visible,version⟩ := companion_recovery_progress cfg stale rfl hWFMid.2
  have pProdFull : WorkflowProgress.Path (ProdStep cfg) p pEnd :=
    pProd1.append (.cons time (.cons invalidated rebuild))
  have hWFEnd := path_well_formed pProdFull hWF
  have hProjEnd : project pEnd = v := unchanged.trans hProjMid
  have hViewEnd := readView_agrees_with_project hWFEnd
  rw [visible] at hViewEnd
  have hOutEnd : (readView pEnd).outcomes = some (.deliver :: gs) := by
    change concreteOutcomes pEnd.boardFiles pEnd.controlFiles = some (.deliver :: gs)
    rw [concreteOutcomes_eq_unifiedOutcomes, hProjEnd, hOutV]
  have hIssEnd : (readView pEnd).issueSys = some sysEnd := by
    have : pEnd.boardFiles.issueSys = (project pEnd).issueSys := rfl
    simp [readView, this, hProjEnd, hIssV]
  exact ⟨pEnd, sysEnd, pProdFull, hWFEnd,
    ⟨pMid,tick,stale,pProd1,rfl,time,rfl,invalidated,rfl,rebuild,version⟩, visible, hViewEnd, hProjEnd.symm ▸ orders, hProjEnd.symm ▸ requests, hOutEnd, hIssEnd, hSat, hRB⟩

/-! ## 3. Route-Misuse, Stale-Read, Stale-Index, and Deferred-Filter Negative Controls -/

/-- Negative control 1 (constructor-category route-misuse & `RenewBinding` refusals):
1. `PUT .../policy` CANNOT mutate `multiTakeover`;
2. `POST .../tasks/{task}/claim` CANNOT mutate `multiTakeover.target`, CANNOT
   execute `submitMember` (review publication), and CANNOT move a non-done card to
   `done` (`col = 4`);
3. `PUT .../residuals` CANNOT mutate `residual.core`;
4. `POST .../tasks/{task}/assignee` CANNOT mutate `residual` at all;
5. `POST .../integrations/{id}/roster/parts` CANNOT advance pre-delivery joint review;
6. `POST .../tasks/{task}/execution` CANNOT execute `takeoverMember` (`st = 2, gen + 1, live = true`);
7. `POST .../tasks/{task}/observation` CANNOT mutate `multiTakeover.members` at all;
8. `POST .../tasks/{task}/dispatches/actions/{action}` CANNOT mutate `residual`
   outside `CoreIsWrap` (blocking delivery transfer/receipts/transport/storePart/seal/replacement);
9. Valid `UnifiedStep` violating `entryAllows` is operationally rejected by
   `evalProdWrite` with `.rejected .routeDisallowed p`;
10. `.routeDispatch .postTaskRenew none uNext` is rejected with `.invalidTransition`
    by bidirectional `RenewBinding` (forbidding no-refresh renewal). -/
theorem neg_wrong_route_refused_by_entryAllows (cfg : UnifiedConfig) (p : ProdState)
    (uNext : UnifiedState) :
    (uNext.multiTakeover ≠ (project p).multiTakeover → ¬ entryAllows .putProjectPolicy (project p) uNext) ∧
    (uNext.multiTakeover.target ≠ (project p).multiTakeover.target → ¬ entryAllows .postTaskClaim (project p) uNext) ∧
    ((∃ (i : Nat) (m m' : MultiTakeoverModel.MemberSlot),
        (project p).multiTakeover.members[i]? = some m ∧ uNext.multiTakeover.members[i]? = some m' ∧
        ((m'.cardRev ≠ m.cardRev ∧ (m'.cardRev ≠ m.cardRev + 1 ∨ m'.card.col ≠ 2)) ∨ (m.card.col ≠ 4 ∧ m'.card.col = 4))) →
      ¬ entryAllows .postTaskClaim (project p) uNext) ∧
    (uNext.residual.core ≠ (project p).residual.core → ¬ entryAllows .putTaskResiduals (project p) uNext) ∧
    (uNext.residual ≠ (project p).residual → ¬ entryAllows .postTaskAssignee (project p) uNext) ∧
    (CoreIsPreDeliveryJoint (project p).residual.core → ¬ CoreIsUpload uNext.residual.core →
      uNext.residual ≠ (project p).residual → ¬ entryAllows .postIntegrationRosterParts (project p) uNext) ∧
    ((∃ (i : Nat) (m m' : MultiTakeoverModel.MemberSlot),
        (project p).multiTakeover.members[i]? = some m ∧ uNext.multiTakeover.members[i]? = some m' ∧
        m'.claim.st = 2 ∧ m'.claim.gen = m.claim.gen + 1 ∧ m'.claim.live = true) →
      ¬ entryAllows .postTaskExecution (project p) uNext) ∧
    (uNext.multiTakeover.members ≠ (project p).multiTakeover.members →
      ¬ entryAllows .postTaskObservation (project p) uNext) ∧
    ((¬ CoreIsWrap (project p).residual.core ∨ ¬ CoreIsWrap uNext.residual.core) →
      uNext.residual ≠ (project p).residual → ¬ entryAllows .postDispatchAction (project p) uNext) ∧
    (UnifiedStep cfg (project p) uNext → ¬ entryAllows .putProjectPolicy (project p) uNext →
      ProdRefused cfg p (.routeDispatch .putProjectPolicy none uNext) .routeDisallowed p) ∧
    (UnifiedStep cfg (project p) uNext → entryAllows .postTaskRenew (project p) uNext →
      ProdRefused cfg p (.routeDispatch .postTaskRenew none uNext) .invalidTransition p) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro hNe hAllow
    simp only [entryAllows, OnlyPolicy] at hAllow
    have hEq := congrArg UnifiedState.multiTakeover hAllow
    exact hNe hEq
  · intro hNe hAllow
    simp only [entryAllows, OnlyMtClaimAcquire, MemberSlotsRel, OnlyMtMembers] at hAllow
    rcases hAllow with h | ⟨_, _, _, _, h⟩ | ledger | ⟨_, _, _, _, _, rfl⟩
    · exact hNe (congrArg (fun u => u.multiTakeover.target) h.1)
    · exact hNe (congrArg (fun u => u.multiTakeover.target) h)
    · exact hNe (congrArg (fun mt => mt.target) ledger.claim_frame)
    · exact hNe rfl
  · rintro ⟨i, m, m', hx, hy, hBad⟩ hAllow
    simp only [entryAllows, OnlyMtClaimAcquire, MemberSlotsRel] at hAllow
    rcases hAllow with hAllow | hOther
    case inr =>
      rcases hOther with detached | (ledger | txn)
      · obtain ⟨_, _, _, _, rfl⟩ := detached
        change (project p).multiTakeover.members[i]? = some m' at hy
        rw [hx] at hy; cases hy
        exact hBad.elim (fun f => f.1 rfl) (fun f => f.1 f.2)
      case inr.inr =>
        rcases txn.slot_frame hx hy with rfl | ⟨rev, col, _⟩
        · exact hBad.elim (fun f => f.1 rfl) (fun f => f.1 f.2)
        · have working := col rfl
          rcases hBad with bad | ⟨_, done⟩
          · exact bad.2.elim (fun h => h rev) (fun h => h working)
          · omega
      have eq : uNext.multiTakeover = (project p).multiTakeover := by
        exact ledger.claim_frame
      rw [eq] at hy
      change (project p).multiTakeover.members[i]? = some m' at hy
      rw [hx] at hy; cases hy
      rcases hBad with bad | ⟨bad, done⟩
      · exact bad.1 rfl
      · exact bad done
    rcases hAllow.2.2 i m m' hx hy with rfl | ⟨_, hCol2, _, _, hRev, _, _, _⟩
    · rcases hBad with hR | ⟨hNe4, h4⟩
      · exact hR.1 rfl
      · exact hNe4 h4
    · rcases hBad with hR | ⟨_, h4⟩
      · exact hRev.elim hR.1 (fun e => hR.2.elim (fun h => h e) (fun h => h hCol2))
      · omega
  · intro hNe hAllow
    simp only [entryAllows, OnlyResLedger] at hAllow
    exact hNe hAllow.1.2.1
  · intro hNe hAllow
    simp only [entryAllows, OnlyCardMgmt] at hAllow
    have hEq := congrArg UnifiedState.residual hAllow
    exact hNe hEq
  · intro hPre hNotUp hNe hAllow
    simp only [entryAllows, OnlyMtUpload, OnlyResUpload] at hAllow
    rcases hAllow with ⟨hUp, _⟩ | ⟨_, _, _, hU1 | hU2⟩
    · have hEq := congrArg UnifiedState.residual hUp
      exact hNe hEq
    · cases hC : (project p).residual.core with
      | singleBatch _ => simp [CoreIsPreDeliveryJoint, hC] at hPre
      | jointReview j =>
        cases j with
        | delivery b => simp only [CoreIsPreDeliveryJoint, hC] at hPre; exact hPre b rfl
        | _ => simp [CoreIsUpload, hC] at hU1
    · exact hNotUp hU2
  · rintro ⟨i, m, m', hx, hy, hSt2, hGenSucc, hLiveT⟩ hAllow
    simp only [entryAllows, OnlyMtClaimRelease, MemberSlotsRel] at hAllow
    rcases hAllow with hRel | ledger | txn
    · rcases hRel.2.2 i m m' hx hy with rfl | ⟨_, _, hSt3, hGenEq, hLiveF, _, _, _, _, _⟩
      · omega
      · omega
    · have he := congrArg (fun xs => xs[i]?) ledger.fence_frame
      simp only [List.getElem?_map, hx, hy, Option.map_some, Option.some.injEq, Prod.mk.injEq] at he
      have gen := he.2.1
      omega
    · rcases txn.slot_frame hx hy with rfl | ⟨_, _, release⟩
      · omega
      · have same := (release rfl).2
        omega
  · intro hNe hAllow
    simp only [entryAllows, OnlyServerReceipt] at hAllow
    have hEq := congrArg (fun u => u.multiTakeover.members) hAllow
    exact hNe hEq
  · intro hNotWrap hNe hAllow
    simp only [entryAllows, OnlyMtDispatch, MemberSlotsRel, OnlyMtMembers, OnlyPreDispatch, OnlyResWrapDispatch] at hAllow
    rcases hAllow with hMt | hPre | hWrap
    · have hEq := congrArg UnifiedState.residual hMt.1; exact hNe hEq
    · have hEq := congrArg UnifiedState.residual hPre; exact hNe hEq
    · rcases hNotWrap with h1 | h2
      · exact h1 hWrap.2.1
      · exact h2 hWrap.2.2.1
  · intro hU hNotAllow
    unfold ProdRefused evalProdWrite
    letI := Classical.propDecidable
    simp [hU, hNotAllow]
  · intro hU hAllow
    unfold ProdRefused evalProdWrite
    letI := Classical.propDecidable
    have hNotRB : ¬ RenewBinding .postTaskRenew none (project p) uNext := by
      intro hRB; obtain ⟨_, hEq, _⟩ := hRB.1 rfl; cases hEq
    simp [hU, hAllow, hNotRB]

/-- Negative control 2 (stale GET claim generation refused by `evalProdWrite`,
then fresh generation read from `readView` ACCEPTED via `applyUnifiedToProd`
refining to `ProdStep` and refreshing `claimExpiresAt`!): -/
theorem neg_stale_get_claim_gen_refused_then_fresh_accepted {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p)
    (ready : WritesReady (project p).control)
    (hNoIss : p.boardFiles.issueSys = none)
    (hGate : p.boardFiles.reviewGateCleared = true)
    (hSolo : p.boardFiles.roster = none)
    (hMem : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [{ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }] }) :
    ProdRefused cfg p (.memberRenew 0 1 1) .staleMemberClaim p ∧
    (∀ q, ProdRefused cfg p (.memberRenew 0 1 1) .staleMemberClaim q → readView q = readView p) ∧
    (∀ td ∈ (readView p).taskDetails, td.claimGen = 2 ∧
      ∃ q, evalProdWrite cfg p (.memberRenew 0 td.claimGen td.claimGen) = .accepted q ∧
        ProdStep cfg p q ∧
        q.controlFiles.claimExpiresAt 1 = p.env.now + p.env.leaseTTL ∧
        q.localJournals.eventLogCursor = p.localJournals.eventLogCursor) := by
  have hFail : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"renew", [natV 1, natV 1]⟩ = none := by
    rw [ServerClaim.step_renew]
    simp [hMem, MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
      MultiTakeoverModel.MultiBounds.claimParams, ServerClaim.Holder]
  have hRef : ProdRefused cfg p (.memberRenew 0 1 1) .staleMemberClaim p := by
    unfold ProdRefused evalProdWrite
    simp only [ready, not_true_eq_false, ↓reduceIte]
    simp only [hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false]
    have hGet0 : p.controlFiles.multiTakeover.members[0]? =
        some { MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ } := by
      simp [hMem]
    rw [hGet0]
    dsimp only
    rw [hFail]
  refine ⟨hRef, fun _ hR => (evalProdWrite_rejected_preserves_readView hR).2.2, ?_⟩
  intro td hTd
  simp only [readView, renderTaskDetails, projectTasks, hSolo, List.append_nil, hMem, List.map_cons, List.map_nil,
    List.mem_cons, List.not_mem_nil, or_false] at hTd
  subst hTd
  refine ⟨rfl, ?_⟩
  have hOk : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc ({ MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }).claim)
      ⟨"renew", [natV 2, natV 2]⟩ = some (ServerClaim.enc ⟨true, 2, 2, true⟩) := by
    rw [ServerClaim.step_renew]
    simp [hMem, MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
      MultiTakeoverModel.MultiBounds.claimParams, ServerClaim.Holder]
  let m' : MultiTakeoverModel.MemberSlot :=
    { MultiTakeoverProgress.readySlot 1 .deliver with claim := ⟨true, 2, 2, true⟩ }
  let mt' : MultiTakeoverModel.MultiState :=
    { p.controlFiles.multiTakeover with
      members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members 0 m' }
  let q : ProdState := applyUnifiedToProd p (some 1) { project p with multiTakeover := mt' }
  have hAcc : evalProdWrite cfg p (.memberRenew 0 2 2) = .accepted q := by
    unfold evalProdWrite
    simp only [ready, not_true_eq_false, ↓reduceIte]
    simp only [hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false]
    have hGet0 : p.controlFiles.multiTakeover.members[0]? = some m' := by simp [hMem, m']
    rw [hGet0]
    dsimp only
    rw [show step ServerClaim.M _ _ _ = _ from hOk]
    rfl
  have hExpQ : q.controlFiles.claimExpiresAt 1 = p.env.now + p.env.leaseTTL := by
    simp [q, mt', m', applyUnifiedToProd, updateClaimExpiry, projectTasks, project, hSolo, hMem, MultiTakeoverModel.setSlot,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  have hCurQ : q.localJournals.eventLogCursor = p.localJournals.eventLogCursor := rfl
  have hRefQ := evalProdWrite_accepted_refines_prodStep hWF hAcc
  have hStepQ : ProdStep cfg p q := by
    exact hRefQ.1.resolve_left (fun h => by cases h.2)
  exact ⟨q, hAcc, hStepQ, hExpQ, hCurQ⟩

/-- Negative control 3 (stale GET target generation refused by `evalProdWrite`):
with `remote` already clean and matching target gen 2 (`remoteOk = true`),
stale `reqGen = 1` is rejected specifically by `ServerIntegration.guard = none`. -/
theorem neg_stale_get_target_gen_refused (cfg : UnifiedConfig) (p : ProdState)
    (ready : WritesReady (project p).control)
    (hNoIss : p.boardFiles.issueSys = none)
    (hGate : p.boardFiles.reviewGateCleared = true)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        coord := ⟨1, 1, true⟩,
        target := ⟨1, 2, 4, true, 2, 3, false, 1, true⟩,
        remote := ⟨1, true, 1, some 2, [], []⟩ }) :
    ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration p ∧
    (readView p).targetGen = 2 ∧
    (∀ q, ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration q → readView q = readView p) := by
  have hFailG : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true,
        natV 1, boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [ServerIntegration.step_guard]
    simp [hMt, ServerIntegration.Owner]
  have hRemOk : (MultiTakeoverModel.remoteRosterClean p.controlFiles.multiTakeover.remote
      p.controlFiles.multiTakeover.members &&
      p.controlFiles.multiTakeover.remote.lastRoster.all
        (fun x => p.controlFiles.multiTakeover.reservedMembers x.1 == some x.2) &&
      (p.controlFiles.multiTakeover.target.ct ||
        p.controlFiles.multiTakeover.remote.landedExecGen ==
          some p.controlFiles.multiTakeover.target.gen)) = true := by
    rw [hMt]; decide
  have hRef : ProdRefused cfg p (.targetConfirm 1 1 4) .staleTargetIntegration p := by
    unfold ProdRefused evalProdWrite
    simp only [ready, not_true_eq_false, ↓reduceIte]
    simp only [hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false, hRemOk]
    rw [hFailG]
    cases step ServerGroupLease.M p.controlFiles.multiTakeover.bounds.coordParams
        (ServerGroupLease.enc p.controlFiles.multiTakeover.coord) ⟨"standing", [natV 1]⟩ <;> rfl
  exact ⟨hRef, by simp [readView, hMt], fun _ hR => (evalProdWrite_rejected_preserves_readView hR).2.2⟩

/-- Negative control 4 (unflagged stale SQLite `taskindex` violates refinement): -/
theorem neg_unflagged_stale_taskindex_violates_refinement (cfg : UnifiedConfig) (p : ProdState)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver] 1 with
        members := [MultiTakeoverProgress.readySlot 1 .deliver] })
    (hStaleIdx : p.taskIndex = ⟨[⟨1, 2, true, 1, 2, p.controlFiles.claimExpiresAt 1, 2⟩], false, 1⟩) :
    ¬ ProdWellFormed cfg p ∧
    (readView p).taskList ≠
      (abstractReadViews (project p) p.controlFiles.claimExpiresAt
        p.taskIndex.rebuilding p.env.now
        p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
        p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning (readMetadata p)).taskList := by
  have hDiff : (readView p).taskList ≠
      (abstractReadViews (project p) p.controlFiles.claimExpiresAt
        p.taskIndex.rebuilding p.env.now
        p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
        p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning (readMetadata p)).taskList := by
    simp [readView, abstractReadViews, project, hStaleIdx, hMt,
      renderVisibleList, projectTasks, authoritativeTaskRows, authoritativeRowOfSlot,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  refine ⟨fun hWF => hDiff (congrArg ReadViews.taskList (readView_agrees_with_project hWF)), hDiff⟩

/-- Negative control 5 (`GET .../residuals` default hiding of `review-deferred`
without masking the residual completion gate). -/
theorem neg_default_residual_list_hides_deferred_without_masking_gate (p : ProdState)
    (it : ResidualLedgerModel.LedgerItem)
    (hDef : it.category = 6) (hID : it.itemID = "item-def-1")
    (hItems : it ∈ residualItems p.boardFiles.residual) :
    "item-def-1" ∉ (readView p).residuals.defaultItems ∧
    "item-def-1" ∈ (readView p).residuals.withDeferredItems ∧
    "item-def-1" ∈ (readView p).residuals.categoryDeferredItems ∧
    (readView p).outcomes = unifiedOutcomes (project p) := by
  have hIn : "item-def-1" ∈ (readView p).residuals.categoryDeferredItems := by
    simp only [readView, renderResidualList, renderResidualItems, List.mem_eraseDups, List.mem_map]
    exact ⟨it, List.mem_filter.mpr ⟨hItems, by simp [hDef]⟩, hID⟩
  refine ⟨?_, ?_, hIn, concreteOutcomes_eq_unifiedOutcomes p⟩
  · change "item-def-1" ∉ (readView p).residuals.withDeferredItems.filter
      (fun id => !(readView p).residuals.categoryDeferredItems.contains id)
    simp [hIn]
  · simp only [readView, renderResidualList, renderResidualItems, List.mem_eraseDups, List.mem_map]
    exact ⟨it, hItems, hID⟩

/-! ## Audit registry for `formal/Audit.lean` -/

def audited : List Lean.Name :=
  [ ``prodWriteEntry_count,
    ``prodWriteEntry_nodup,
    ``order_route_lift,
    ``named_request_route_lift, ``read_written_request, ``request_route_lift,
    ``publication_route_lift,
    ``Triage.proposed,
    ``Triage.humanAccept,
    ``Triage.leaderAccept,
    ``human_leader_triage_prod_paths,
    ``neg_cross_route_actions,
    ``neg_target_action_arbitrary_members,
    ``neg_gc_cross_surface,
    ``prodWriteEntry_complete,
    ``prodReadEntry_count,
    ``prodReadEntry_complete,
    ``project_applyUnifiedToProd,
    ``lift_unified_terminal_path,
    ``readOnlyQuery_preserves_state,
    ``concreteOutcomes_eq_unifiedOutcomes,
    ``readView_agrees_with_project,
    ``claim_advances_checkpoint,
    ``prod_step_refines_unified,
    ``evalProdWrite_rejected_preserves_readView,
    ``evalProdWrite_accepted_refines_prodStep,
    ``renewBinding_request_target,
    ``neg_live_renewal_sibling,
    ``neg_dispatch_renewal,
    ``renderResidualList_nodup,
    ``neg_duplicate_deferred,
    ``neg_dispatch_expiry_override,
    ``held_sibling_expiry_unchanged,
    ``execRead_agrees_with_project,
    ``execRead_route,
    ``neg_closed_batch_fix_evidence,
    ``neg_group_cleanup_before_settlement,
    ``passive_expiry_not_a_write,
    ``fromUnified_wf, ``ProdWellFormed.clockAgreement, ``reachable_expiry_boundary,
    ``passive_projection, ``expire_at_deadline, ``observation_at_deadline,
    ``clock_advance_flips_visibleClaim_lapsed,
    ``renew_refreshes_claimExpiresAt_and_keeps_visibleClaim_live,
    ``visible_index_requires_complete_scan, ``MainClear.preserved, ``companion_recovery_progress, ``recovery_worker_progress, ``visible_index_requires_publication, ``failed_recovery_keeps_list_closed,
    ``RecoveryPlan.settle_iff, ``RecoveryPlan.publish_iff, ``RecoveryPlan.index_iff,
    ``mark_enters_recovery, ``RecoveryPlan.primary_mark,
    ``RecoveryPlan.replay_head, ``RecoveryPlan.partition_head, ``ReplayQueue.next,
    ``unifiedStep_lifts_to_prodStep,
    ``prod_refines_unified_terminal_path,
    ``neg_wrong_route_refused_by_entryAllows,
    ``neg_stale_get_claim_gen_refused_then_fresh_accepted,
    ``neg_stale_get_target_gen_refused,
    ``neg_unflagged_stale_taskindex_violates_refinement,
    ``neg_default_residual_list_hides_deferred_without_masking_gate ]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

import KanderFormal.Proofs.UnifiedWorkflowWitness

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

theorem handoffCommit_is_pred {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffCommit cfg u) : x.write.m.taskID = x.pred := x.isPred

theorem handoffCommit_supersedes_bound_order_and_preserves_others {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffCommit cfg u)
    (openBound : OpenBinding (taskOrder u.control u.startOrder x.write.m.taskID)) :
    x.write.m.taskID = x.pred ∧
    x.write.n.card.col = 7 ∧ x.write.n.claim.held = false ∧ x.write.n.claim.st = 4 ∧
    x.write.n.claim.gen = x.write.m.claim.gen ∧ x.write.n.cardRev = x.write.m.cardRev + 1 ∧
    (taskOrder u.control u.startOrder x.write.m.taskID).ord.bgen = x.write.m.claim.gen ∧
    taskOrder x.apply.control x.apply.startOrder x.write.m.taskID =
      { taskOrder u.control u.startOrder x.write.m.taskID with
        claim := x.write.n.claim, ord := ⟨4, x.write.m.claim.gen⟩, execRecord := .ended } ∧
    (∀ j, j ≠ x.write.m.taskID →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j) ∧
    (∀ i, i ≠ x.write.index → x.apply.board.members[i]? = u.board.members[i]?) := by
  have hFence := task_handoff_fences_predecessor x.write x.isHandoff
  have hPred := handoffCommit_is_pred x
  have hSt4 : x.write.n.claim.st = 4 := by
    have gate := x.write.guard
    rw [x.isHandoff] at gate
    obtain ⟨_, _, evName, evArgs⟩ := gate
    have lease := x.write.lease
    have ev : x.write.event = ⟨"leave", [natV x.write.m.claim.gen, natV x.write.m.claim.gen, boolV false]⟩ := by
      rw [← evName, ← evArgs]
    rw [ev, ServerClaim.step_leave] at lease
    split at lease
    · rename_i ok
      have eq := ServerClaim.enc_inj (Option.some.inj lease)
      have hst : x.write.m.claim.st = 2 := by
        rcases ok.2.2.2 with hHold | ⟨hF, _⟩
        · exact hHold.1
        · cases hF
      rw [← eq]
      simp [hst]
    · cases lease
  have hReadSelf : taskOrder x.apply.control x.apply.startOrder x.write.m.taskID = x.nextOrder :=
    (read_written_order u.control u.startOrder x.write.m.taskID x.write.m.taskID x.nextOrder).trans
      (ite_eq_left rfl)
  have hReadOther : ∀ j, j ≠ x.write.m.taskID →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j := fun j ne =>
    (read_written_order u.control u.startOrder x.write.m.taskID j x.nextOrder).trans (ite_eq_right ne)
  have hSlotOther : ∀ i, i ≠ x.write.index → x.apply.board.members[i]? = u.board.members[i]? := fun i ne => by
    simp [HandoffCommit.apply, setSlot, List.getElem?_set_ne ne.symm]
  have heff := x.orderEffect
  generalize hnext : x.nextOrder = next at heff hReadSelf
  cases heff with
  | noneApplicable notOpen => exact (notOpen openBound).elim
  | @supersede ord' _ sameGen _ _ ordStep =>
    rw [StartOrder.step_supersede] at ordStep
    split at ordStep
    · have ordEq := StartOrder.enc_inj (Option.some.inj ordStep)
      have ordVal : ord' = ⟨4, x.write.m.claim.gen⟩ := by rw [← ordEq, sameGen]
      refine ⟨hPred, hFence.1, hFence.2.1, hSt4, hFence.2.2.1, hFence.2.2.2.1, sameGen, ?_, hReadOther, hSlotOther⟩
      rw [hReadSelf, ordVal]
    · cases ordStep

theorem handoffCommit_no_applicable_order_preserves_all_orders {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffCommit cfg u)
    (notOpen : ¬ OpenBinding (taskOrder u.control u.startOrder x.write.m.taskID)) :
    (∀ j, taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j) ∧
    step StartOrder.M cfg.startOrderParams
      (StartOrder.enc (taskOrder u.control u.startOrder x.write.m.taskID).ord)
      ⟨"supersede", [natV x.write.m.claim.gen]⟩ = none := by
  have hRead : ∀ j, taskOrder x.apply.control x.apply.startOrder j =
      if j = x.write.m.taskID then x.nextOrder else taskOrder u.control u.startOrder j := fun j =>
    read_written_order u.control u.startOrder x.write.m.taskID j x.nextOrder
  have heff := x.orderEffect
  generalize hnext : x.nextOrder = next at heff hRead
  cases heff with
  | supersede openBound => exact (notOpen openBound).elim
  | noneApplicable _ noSupersede =>
    refine ⟨?_, noSupersede⟩
    intro j
    rw [hRead j]
    split
    · rename_i eq; rw [eq]
    · rfl

theorem handoffCommit_unbound_order_not_superseded {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffCommit cfg u)
    (unbound : (taskOrder u.control u.startOrder x.write.m.taskID).ord.bgen = 0) :
    ∀ j, taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j :=
  (handoffCommit_no_applicable_order_preserves_all_orders x (fun h => h.2 unbound)).1

theorem handoffCommit_rejects_wrong_card {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffCommit cfg u) (wrong : x.write.m.taskID ≠ x.pred) : False :=
  wrong (handoffCommit_is_pred x)

theorem handoffCommit_rejects_wrong_gen_open_order {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffCommit cfg u)
    (openBound : OpenBinding (taskOrder u.control u.startOrder x.write.m.taskID))
    (wrongGen : (taskOrder u.control u.startOrder x.write.m.taskID).ord.bgen ≠ x.write.m.claim.gen) : False :=
  wrongGen (handoffCommit_supersedes_bound_order_and_preserves_others x openBound).2.2.2.2.2.2.1

theorem handoffReplay_noop_and_preserves_orders {cfg : UnifiedConfig} {u : UnifiedState}
    (inv : UnifiedInv cfg u) (x : HandoffReplayTxn cfg u) :
    x.samePayload = true ∧ x.apply = u ∧ x.apply.board = u.board ∧
    ∀ j, taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j := by
  obtain ⟨hc, eqH, _⟩ := HandoffContract.shape (HandoffContract.reachable_inv inv.controlInv.handoffReach).1
  have hStep := x.contract
  rw [eqH, HandoffContract.step_replayHandoff] at hStep
  split at hStep
  · rename_i ok
    have hSame : x.handoff = u.control.handoff := (Option.some.inj hStep).symm.trans eqH.symm
    have hApply : x.apply = u := by
      cases u
      simp [HandoffReplayTxn.apply, hSame]
    exact ⟨ok.2.2.1, hApply, by rw [hApply], fun j => by rw [hApply]⟩
  · cases hStep

theorem handoffReplay_rejects_mismatch {cfg : UnifiedConfig} {u : UnifiedState}
    {hc : HandoffContract.HC} (encH : u.control.handoff = HandoffContract.enc hc)
    (x : HandoffReplayTxn cfg u)
    (bad : x.m.taskID ≠ x.pred ∨ x.gen ≠ x.m.claim.gen ∨
      x.gen ≠ hc.handoffGen ∨ x.samePayload = false ∨ hc.handoffRecorded = false) : False := by
  have hStep := x.contract
  rw [encH, HandoffContract.step_replayHandoff] at hStep
  split at hStep
  · rename_i ok
    rcases bad with h | h | h | h | h
    · exact h x.isPred
    · exact h x.sameGen
    · exact h ok.2.2.2
    · exact Bool.false_ne_true (h.symm.trans ok.2.2.1)
    · exact Bool.false_ne_true (h.symm.trans ok.2.1)
  · cases hStep

theorem handoffOrderCreate_targets_succ_unbound_and_preserves_others {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffOrderCreate cfg u) :
    x.taskID = x.succ ∧
    (taskOrder x.apply.control x.apply.startOrder x.succ).ord = ⟨1, 0⟩ ∧
    x.apply.control.orderSeq x.succ = u.control.orderSeq x.succ + 1 ∧
    (∀ j, j ≠ x.succ → x.apply.control.orderSeq j = u.control.orderSeq j) ∧
    x.apply.board = u.board ∧
    ∀ j, j ≠ x.succ →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j := by
  have hReadSelf : taskOrder x.apply.control x.apply.startOrder x.taskID = x.nextOrder :=
    (read_written_order u.control u.startOrder x.taskID x.taskID x.nextOrder).trans (ite_eq_left rfl)
  have hOrd : x.nextOrder.ord = ⟨1, 0⟩ := by
    have ho := x.order
    have hb := x.unbound
    generalize hnext : x.nextOrder = next at ho hb
    cases ho with
    | fresh _ created _ =>
      rw [StartOrder.step_create] at created
      split at created
      · have eq := StartOrder.enc_inj (Option.some.inj created)
        rw [← eq] at hb ⊢
        dsimp only at hb ⊢
        rw [hb]
      · cases created
    | retry _ => rfl
  refine ⟨x.isSucc, ?_, ?_, ?_, rfl, ?_⟩
  · rw [← x.isSucc, hReadSelf, hOrd]
  · simp [HandoffOrderCreate.apply, bumpOrderSeq, putOrder, x.isSucc]
  · intro j ne
    simp [HandoffOrderCreate.apply, bumpOrderSeq, putOrder, x.isSucc, ne]
  · intro j ne
    exact (read_written_order u.control u.startOrder x.taskID j x.nextOrder).trans
      (ite_eq_right (x.isSucc.symm ▸ ne))

theorem handoffOrderCreate_rejects_wrong_card {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffOrderCreate cfg u)
    (wrong : x.taskID ≠ x.succ ∨
      (∃ p s, u.control.handoffActiveEdge = some (p, s) ∧ x.taskID ≠ s) ∨
      (x.auto = true ∧ ¬ u.board.hasMatchingAuth u.control x.pred x.succ)) : False := by
  rcases wrong with h | ⟨p, s, hAct, hNe⟩ | ⟨hAuto, hNotAuth⟩
  · exact h x.isSucc
  · have hEq := Option.some.inj (x.activeEdge.symm.trans hAct)
    exact hNe (x.isSucc.trans (congrArg Prod.snd hEq))
  · exact hNotAuth (x.autoAuth hAuto)

theorem handoffOrderRelease_unbound_only_and_preserves_others {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffOrderRelease cfg u) :
    x.taskID = x.succ ∧
    (taskOrder u.control u.startOrder x.succ).ord.bgen = 0 ∧
    (taskOrder x.apply.control x.apply.startOrder x.succ).ord.bgen = 0 ∧
    x.apply.board = u.board ∧
    ∀ j, j ≠ x.succ →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j := by
  have hReadSelf : taskOrder x.apply.control x.apply.startOrder x.taskID = x.nextOrder :=
    (read_written_order u.control u.startOrder x.taskID x.taskID x.nextOrder).trans (ite_eq_left rfl)
  refine ⟨x.isSucc, x.isSucc ▸ x.unboundBefore, ?_, rfl, ?_⟩
  · rw [← x.isSucc, hReadSelf]; exact x.unboundAfter
  · intro j ne
    exact (read_written_order u.control u.startOrder x.taskID j x.nextOrder).trans
      (ite_eq_right (x.isSucc.symm ▸ ne))

theorem handoffClaimOrder_successor_binds_exact_task_and_gen {cfg : UnifiedConfig}
    {u : UnifiedState} {sh auto : Bool} (x : HandoffClaimOrder cfg u)
    (hRole : x.role = .successor sh auto) :
    x.taskID = x.succ ∧ x.orderTask = x.succ ∧
    x.requestOrderID = u.control.orderSeq x.succ ∧ x.requestOrderID ≠ 0 ∧
    (taskOrder u.control u.startOrder x.succ).ord = ⟨2, 0⟩ ∧
    (taskOrder x.apply.control x.apply.startOrder x.succ).ord = ⟨2, x.after.claim.gen⟩ ∧
    x.after.card.col = 2 ∧ x.after.claim.held = true ∧ x.after.claim.gen ≠ 0 ∧
    ∀ j, j ≠ x.succ →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j := by
  have hSucc : x.taskID = x.succ := by
    have hr := x.roleMatch
    rw [hRole] at hr
    exact hr.symm
  have hOrdTask : x.orderTask = x.succ := x.orderTask_eq.trans hSucc
  have hBound := x.bound_gen
  have hBefore : (taskOrder u.control u.startOrder x.succ).ord = ⟨2, 0⟩ := by
    have hc := x.orderClaim
    rw [StartOrder.step_claim] at hc
    split at hc
    · rename_i ok
      rw [← hOrdTask]
      cases hord : (taskOrder u.control u.startOrder x.orderTask).ord with
      | mk st bgen =>
        rw [hord] at ok
        dsimp only at ok
        rw [ok.2.1, ok.2.2.1]
    · cases hc
  have hReadSelf : taskOrder x.apply.control x.apply.startOrder x.taskID = x.nextOrder :=
    (read_written_order u.control u.startOrder x.taskID x.taskID x.nextOrder).trans (ite_eq_left rfl)
  have hEff : x.after.card.col = 2 ∧ x.after.claim.held = true := by
    cases he : x.effect with
    | bind _ _ _ own => exact ⟨own.working, own.held⟩
  refine ⟨hSucc, hOrdTask, hOrdTask ▸ x.orderIDMatch, x.orderIDPos, hBefore, ?_, hEff.1, hEff.2, hBound.2.2, ?_⟩
  · rw [← hSucc, hReadSelf, hBound.1]
  · intro j ne
    exact (read_written_order u.control u.startOrder x.taskID j x.nextOrder).trans
      (ite_eq_right (hSucc.symm ▸ ne))

theorem handoffClaimOrder_rejects_mismatches {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffClaimOrder cfg u) :
    ((∃ sh auto, x.role = .successor sh auto) → x.taskID ≠ x.succ → False) ∧
    ((∃ sh auto, x.role = .successor sh auto) →
      ∀ p s, u.control.handoffActiveEdge = some (p, s) → x.taskID ≠ s → False) ∧
    ((∃ sh, x.role = .successor sh true) → ¬ u.board.hasMatchingAuth u.control x.pred x.succ → False) ∧
    ((∃ g p b, x.role = .head g p b) → x.taskID ≠ x.pred → False) ∧
    (x.orderTask ≠ x.taskID → False) ∧
    (x.requestOrderID ≠ u.control.orderSeq x.orderTask → False) ∧
    (x.requestOrderID = 0 → False) ∧
    ((taskOrder u.control u.startOrder x.orderTask).ord.bgen ≠ 0 → False) ∧
    ((taskOrder u.control u.startOrder x.orderTask).ord.st ≠ 2 → False) ∧
    (x.nextOrder.ord.bgen ≠ x.after.claim.gen → False) := by
  refine ⟨?_, ?_, ?_, ?_, fun ne => ne x.orderTask_eq, fun ne => ne x.orderIDMatch, x.orderIDPos, ?_, ?_, fun ne => ne x.bound_gen.2.1⟩
  · rintro ⟨sh, auto, h⟩ ne
    have hr := x.roleMatch; rw [h] at hr; exact ne hr.symm
  · rintro hS p s hAct ne
    have hEq := Option.some.inj ((x.succEdge hS).1.symm.trans hAct)
    rcases hS with ⟨sh, auto, h⟩
    have hr := x.roleMatch; rw [h] at hr
    exact ne (hr.symm.trans (congrArg Prod.snd hEq))
  · rintro ⟨sh, h⟩ hNotAuth
    exact hNotAuth (x.succAuth sh h)
  · rintro ⟨g, p, b, h⟩ ne
    have hr := x.roleMatch; rw [h] at hr; exact ne hr.symm
  · intro ne
    have hc := x.orderClaim
    rw [StartOrder.step_claim] at hc
    split at hc
    · rename_i ok; exact ne ok.2.2.1
    · cases hc
  · intro ne
    have hc := x.orderClaim
    rw [StartOrder.step_claim] at hc
    split at hc
    · rename_i ok; exact ne ok.2.1
    · cases hc

theorem preemptClaimOrder_preempts_unbound_and_preserves_others {cfg : UnifiedConfig}
    {u : UnifiedState} (x : PreemptClaimOrder cfg u) :
    x.write.m.card.col = 1 ∧ x.write.n.card.col = 2 ∧ x.write.n.claim.held = true ∧
    x.write.n.cardRev = x.write.m.cardRev + 1 ∧
    (taskOrder x.apply.control x.apply.startOrder x.write.m.taskID).ord = ⟨4, 0⟩ ∧
    (∀ j, j ≠ x.write.m.taskID →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j) ∧
    (∀ i, i ≠ x.write.index → x.apply.board.members[i]? = u.board.members[i]?) := by
  have gate := x.write.guard
  rw [x.isClaim] at gate
  obtain ⟨hCol1, hCol2, hEv⟩ := gate
  have hHeld : x.write.n.claim.held = true := by
    have hL := x.leaseOrd
    rw [ServerClaim.step_claim] at hL
    split at hL
    · have eq := ServerClaim.enc_inj (Option.some.inj hL)
      rw [← eq]
    · cases hL
  have hRev : x.write.n.cardRev = x.write.m.cardRev + 1 := by
    simp [x.write.revision, hCol1, hCol2]
  have hReadSelf : taskOrder x.apply.control x.apply.startOrder x.write.m.taskID = x.nextOrder :=
    (read_written_order u.control u.startOrder x.write.m.taskID x.write.m.taskID x.nextOrder).trans (ite_eq_left rfl)
  refine ⟨hCol1, hCol2, hHeld, hRev, ?_, ?_, ?_⟩
  · rw [hReadSelf]
    exact x.preempted_ord
  · intro j ne
    exact (read_written_order u.control u.startOrder x.write.m.taskID j x.nextOrder).trans (ite_eq_right ne)
  · intro i ne
    simp [PreemptClaimOrder.apply, setSlot, List.getElem?_set_ne ne.symm]

theorem route_postTaskHandoff_no_bypass {u v : UnifiedState} {hc : HandoffContract.HC}
    (encH : u.control.handoff = HandoffContract.enc hc)
    (unrecorded : hc.handoffRecorded = false)
    (hRoute : entryAllows .postTaskHandoff u v) :
    ∃ cfg, ∃ x : HandoffCommit cfg u, v = x.apply ∧
      (OpenBinding (taskOrder u.control u.startOrder x.pred) →
        (taskOrder v.control v.startOrder x.pred).ord.st = 4) := by
  rcases hRoute with ⟨cfg, x, rfl⟩ | ⟨cfg, xr, rfl⟩
  · refine ⟨cfg, x, rfl, ?_⟩
    intro openPred
    have hPred := handoffCommit_is_pred x
    have hOpen : OpenBinding (taskOrder u.control u.startOrder x.write.m.taskID) := hPred.symm ▸ openPred
    have hRes := (handoffCommit_supersedes_bound_order_and_preserves_others x hOpen).2.2.2.2.2.2.2.1
    rw [← hPred, hRes]
  · exact (handoffReplay_rejects_mismatch encH xr (.inr (.inr (.inr (.inr unrecorded))))).elim

theorem route_postStartOrders_no_bypass {u v : UnifiedState} {pred succ : Nat}
    (edge : u.board.hasHandoffEdge pred succ)
    (hRoute : entryAllows .postStartOrders u v) :
    (v.control.handoff ≠ u.control.handoff → OnlyHandoffOrderCreate u v) ∧
    (taskOrder v.control v.startOrder succ ≠ taskOrder u.control u.startOrder succ →
      OnlyHandoffOrderCreate u v) := by
  have isSucc : u.board.isHandoffSucc succ := ⟨pred, edge⟩
  constructor
  · intro hDiff
    rcases hRoute with ⟨id, next, _, _, rfl⟩ | ⟨pm, id, _, _, rfl⟩ | hJoint
    · exact (hDiff rfl).elim
    · exact (hDiff rfl).elim
    · exact hJoint
  · intro hDiff
    rcases hRoute with ⟨id, next, notSucc, _, rfl⟩ | ⟨pm, id, notSucc, _, rfl⟩ | hJoint
    · have ne : succ ≠ id := fun eq => notSucc (eq ▸ isSucc)
      have same : taskOrder (bumpOrderSeq (putOrder u.control id next) id)
          (putFocus u.control u.startOrder id next) succ = taskOrder u.control u.startOrder succ :=
        (read_written_order u.control u.startOrder id succ next).trans (ite_eq_right ne)
      exact (hDiff same).elim
    · have ne : succ ≠ id := fun eq => notSucc (eq ▸ isSucc)
      have same : taskOrder (restartOrder u id).control (restartOrder u id).startOrder succ =
          taskOrder u.control u.startOrder succ :=
        (read_written_order u.control u.startOrder id succ _).trans (ite_eq_right ne)
      exact (hDiff same).elim
    · exact hJoint

theorem route_postTaskClaim_no_bypass {u v : UnifiedState} {pred succ : Nat}
    (edge : u.board.hasHandoffEdge pred succ)
    (hRoute : entryAllows .postTaskClaim u v)
    (openSucc : (taskOrder u.control u.startOrder succ).ord.st = 1 ∨
      (taskOrder u.control u.startOrder succ).ord.st = 2)
    (claimedSucc : ∃ (i : Nat) (m n : MemberSlot), u.board.members[i]? = some m ∧ v.board.members[i]? = some n ∧
      m.taskID = succ ∧ m.card.col = 1 ∧ n.card.col = 2) :
    OnlyHandoffClaimOrder u v ∨
      (OnlyPreemptClaimOrder u v ∧ (taskOrder v.control v.startOrder succ).ord = ⟨4, 0⟩) := by
  obtain ⟨i, m, n, hm, hn, hId, hCol1, hCol2⟩ := claimedSucc
  rcases hRoute with ⟨cfg, x, hClaim, hNe1, hNe2, rfl⟩ | ⟨cfg, xp, rfl⟩ | hLed | ⟨cfg, id, txn, _, hBind, rfl⟩ | hJoint
  · by_cases eq : i = x.index
    · subst i
      rw [x.selected] at hm
      cases hm
      rw [hId] at hNe1 hNe2
      rcases openSucc with h1 | h2
      · exact (hNe1 h1).elim
      · exact (hNe2 h2).elim
    · simp only [TaskWrite.apply, setSlot, List.getElem?_set_ne (Ne.symm eq), hm, Option.some.injEq] at hn
      subst n; omega
  · by_cases eq : i = xp.write.index
    · subst i
      rw [xp.write.selected] at hm
      cases hm
      refine .inr ⟨⟨cfg, xp, rfl⟩, ?_⟩
      rw [← hId]
      exact (preemptClaimOrder_preempts_unbound_and_preserves_others xp).2.2.2.2.1
    · simp only [PreemptClaimOrder.apply, setSlot, List.getElem?_set_ne (Ne.symm eq), hm, Option.some.injEq] at hn
      subst n; omega
  · have hEq := OnlyExecutionLedger.claim_frame hLed
    rw [hEq, hm] at hn
    cases hn; omega
  · by_cases eq : i = txn.index
    · subst i
      rw [txn.slot] at hm
      cases hm
      have hIdEq : id = succ := txn.identity.symm.trans hId
      exact ((txn.standaloneBind hBind).2 ⟨pred, hIdEq.symm ▸ edge⟩).elim
    · simp only [applyTxn, OrderTxn.board, setSlot, List.getElem?_set_ne (Ne.symm eq), hm, Option.some.injEq] at hn
      subst n; omega
  · exact .inl hJoint

theorem route_postTaskClaim_preserves_handoffTo {u v : UnifiedState}
    (hRoute : entryAllows .postTaskClaim u v) :
    v.board.members.map (fun m => (m.taskID, m.handoffTo)) =
      u.board.members.map (fun m => (m.taskID, m.handoffTo)) := by
  rcases hRoute with ⟨cfg, x, _, _, _, rfl⟩ | ⟨cfg, xp, rfl⟩ | hLed | ⟨cfg, id, txn, _, _, rfl⟩ | ⟨cfg, xh, rfl⟩
  · exact setSlot_map_eq _ _ x.m x.n (fun m => (m.taskID, m.handoffTo)) x.selected
      (by rw [x.id, x.unmodified])
  · exact setSlot_map_eq _ _ xp.write.m xp.write.n (fun m => (m.taskID, m.handoffTo)) xp.write.selected
      (by rw [xp.write.id, xp.write.unmodified])
  · rw [OnlyExecutionLedger.claim_frame hLed]
  · exact txn.handoff_map
  · exact setSlot_map_eq _ _ xh.before xh.after (fun m => (m.taskID, m.handoffTo)) xh.slot
      (by rw [xh.key, xh.identity, xh.unmodified])

theorem route_postStartOrderCancel_fail_sweep_no_bypass {u v : UnifiedState} {succ : Nat}
    (ordered : HandoffOrdered u.board u.control succ)
    (hChanged : taskOrder v.control v.startOrder succ ≠ taskOrder u.control u.startOrder succ) :
    (entryAllows .postStartOrderCancel u v → OnlyHandoffOrderRelease .cancel u v) ∧
    (entryAllows .postStartOrderFail u v → OnlyHandoffOrderRelease .fail u v) ∧
    (entryAllows .loopStartOrderSweeper u v → OnlyHandoffOrderRelease .sweep u v) := by
  have noStandalone : ∀ {action : JointState → JointState → Prop},
      OnlyStandaloneOrderEnd action u v → False := by
    rintro action ⟨id, next, notOrd, _, rfl⟩
    have ne : succ ≠ id := fun eq => notOrd (eq ▸ ordered)
    have same : taskOrder (putOrder u.control id next) (putFocus u.control u.startOrder id next) succ =
        taskOrder u.control u.startOrder succ :=
      (read_written_order u.control u.startOrder id succ next).trans (ite_eq_right ne)
    exact hChanged same
  refine ⟨?_, ?_, ?_⟩
  · intro h; rcases h with hS | hRel; exact (noStandalone hS).elim; exact hRel
  · intro h; rcases h with hS | hRel; exact (noStandalone hS).elim; exact hRel
  · intro h
    rcases h with hS | hRel | ⟨_, _, _, _, _, rfl⟩
    · exact (noStandalone hS).elim
    · exact hRel
    · exact (hChanged rfl).elim

theorem unifiedStep_handoff_ordered_blocks_generic_end {cfg : UnifiedConfig} {u v : UnifiedState}
    {succ : Nat} (inv : UnifiedInv cfg u)
    (hOrd : HandoffOrdered u.board u.control succ)
    (hSuccTodo : ∃ m ∈ u.board.members, m.taskID = succ ∧ m.card.col = 1)
    (hTerm : UnboundTermination (taskOrder u.control u.startOrder succ) (taskOrder v.control v.startOrder succ))
    (hSameBoard : v.board = u.board)
    (hSameHandoff : v.control.handoff = u.control.handoff)
    (hStep : UnifiedStep cfg u v) : False := by
  have hDiffSt : (taskOrder v.control v.startOrder succ).ord.st ≠ (taskOrder u.control u.startOrder succ).ord.st := by
    rcases hTerm.1 with h1 | h1 <;> rcases hTerm.2.2 with h2 | h2 | h2 <;> omega
  have hNoSameOrd : taskOrder v.control v.startOrder succ = taskOrder u.control u.startOrder succ → False :=
    fun h => hDiffSt (congrArg (fun s => s.ord.st) h)
  cases hStep with
  | taskWrite x => exact hNoSameOrd rfl
  | linkHandoffEdge x => exact hNoSameOrd rfl
  | preemptClaimOrder x =>
    by_cases hId : x.write.m.taskID = succ
    · have hCol := congrArg (fun b => b.members[x.write.index]?) hSameBoard
      have hLt := (List.getElem?_eq_some_iff.mp x.write.selected).1
      simp only [PreemptClaimOrder.apply, setSlot, List.getElem?_set_self hLt, x.write.selected,
        Option.some.injEq] at hCol
      have hGate := x.write.guard
      rw [x.isClaim] at hGate
      dsimp only [TaskMutation.gate] at hGate
      have hC := congrArg (fun m => m.card.col) hCol
      omega
    · exact hNoSameOrd ((read_written_order u.control u.startOrder x.write.m.taskID succ x.nextOrder).trans
        (ite_eq_right (Ne.symm hId)))
  | handoffCommit x =>
    by_cases hId : x.write.m.taskID = succ
    · have hCol := congrArg (fun b => b.members[x.write.index]?) hSameBoard
      have hLt := (List.getElem?_eq_some_iff.mp x.write.selected).1
      simp only [HandoffCommit.apply, setSlot, List.getElem?_set_self hLt, x.write.selected,
        Option.some.injEq] at hCol
      have hGate := x.write.guard
      rw [x.isHandoff] at hGate
      dsimp only [TaskMutation.gate] at hGate
      have hC := congrArg (fun m => m.card.col) hCol
      omega
    · exact hNoSameOrd ((read_written_order u.control u.startOrder x.write.m.taskID succ x.nextOrder).trans
        (ite_eq_right (Ne.symm hId)))
  | handoffReplay x => exact hNoSameOrd rfl
  | handoffOrderCreate x =>
    by_cases hId : x.taskID = succ
    · have hRead : taskOrder x.apply.control x.apply.startOrder succ = x.nextOrder := by
        rw [← hId]
        exact (read_written_order u.control u.startOrder x.taskID x.taskID x.nextOrder).trans (ite_eq_left rfl)
      have hOrd1 := (handoffOrderCreate_targets_succ_unbound_and_preserves_others x).2.1
      rw [← x.isSucc, hId] at hOrd1
      have hSt : (taskOrder x.apply.control x.apply.startOrder succ).ord.st = 1 := by rw [hOrd1]
      rcases hTerm.2.2 with h4 | h5 | h6 <;> omega
    · exact hNoSameOrd ((read_written_order u.control u.startOrder x.taskID succ x.nextOrder).trans
        (ite_eq_right (Ne.symm hId)))
  | handoffOrderRelease x =>
    obtain ⟨hc, eqH, hb⟩ := HandoffContract.shape (HandoffContract.reachable_inv inv.controlInv.handoffReach).1
    have hRel := x.contract
    rw [eqH, HandoffContract.step_releaseOrder _ _ hb] at hRel
    split at hRel
    · have hH : x.handoff = HandoffContract.enc hc := hSameHandoff.trans eqH
      have hEq := HandoffContract.enc_inj ((Option.some.inj hRel).trans hH)
      have hInt := congrArg HandoffContract.HC.intentState hEq
      have hWas2 := hOrd.choose_spec.2.2
      rw [eqH] at hWas2
      have hHc2 : hc.intentState = 2 := by
        simp [HandoffContract.enc, lookup, enumV] at hWas2
        exact hWas2
      dsimp only at hInt
      split at hInt
      · omega
      · split at hInt <;> omega
    · cases hRel
  | handoffClaimOrder x =>
    by_cases hId : x.taskID = succ
    · have hRead : taskOrder x.apply.control x.apply.startOrder succ = x.nextOrder := by
        rw [← hId]
        exact (read_written_order u.control u.startOrder x.taskID x.taskID x.nextOrder).trans (ite_eq_left rfl)
      have hSt : (taskOrder x.apply.control x.apply.startOrder succ).ord.st = 2 := by
        rw [hRead, x.bound_gen.1]
      rcases hTerm.2.2 with h4 | h5 | h6 <;> omega
    · exact hNoSameOrd ((read_written_order u.control u.startOrder x.taskID succ x.nextOrder).trans
        (ite_eq_right (Ne.symm hId)))
  | orderTxn id txn =>
    by_cases hId : id = succ
    · subst hId
      have hEff := txn.effect
      have hStBind := txn.standaloneBind
      generalize hk : txn.kind = kind at hEff hStBind
      cases hEff with
      | bind => exact ((hStBind rfl).2 ⟨hOrd.choose, hOrd.choose_spec.1⟩).elim
      | release _ _ openB => exact openB.2 hTerm.2.1
      | takeover _ _ _ hChk =>
        have hBgen := hTerm.2.1
        simp [TakeoverInput.checked, hBgen] at hChk
    · exact hNoSameOrd ((read_written_order u.control u.startOrder id succ txn.next).trans
        (ite_eq_right (Ne.symm hId)))
  | executeTaskWrite r x =>
    by_cases hId : r.taskID = succ
    · subst hId
      obtain ⟨m, hm, hmId, hmCol⟩ := hSuccTodo
      have hxMem : x.member ∈ u.board.members := List.mem_of_getElem? x.slot
      have hEq : x.member = m := by
        obtain ⟨i, hi, hxi⟩ := List.mem_iff_getElem.mp hxMem
        obtain ⟨j, hj, hmj⟩ := List.mem_iff_getElem.mp hm
        have hSameIdx : i = j := by
          have hPair := inv.boardInv.idsOrdered
          have hIds : u.board.members[i].taskID = u.board.members[j].taskID := by
            rw [hxi, hmj, x.identity, hmId]
          exact Classical.byContradiction fun hNe => by
            rcases Nat.lt_or_gt_of_ne hNe with hLt | hGt
            · have h := List.pairwise_iff_getElem.mp hPair i j (by simp [hi]) (by simp [hj]) hLt
              simp at h
              omega
            · have h := List.pairwise_iff_getElem.mp hPair j i (by simp [hj]) (by simp [hi]) hGt
              simp at h
              omega
        subst hSameIdx
        exact hxi.symm.trans hmj
      have hW := x.working
      rw [hEq, hmCol] at hW
      rcases hW with h | h <;> cases h
    · exact hNoSameOrd ((read_written_order u.control u.startOrder r.taskID succ x.order.next).trans
        (ite_eq_right (Ne.symm hId)))
  | reorder id notSucc =>
    have hNe : succ ≠ id := fun eq => notSucc (eq ▸ ⟨hOrd.choose, hOrd.choose_spec.1⟩)
    exact hNoSameOrd ((read_written_order u.control u.startOrder id succ _).trans (ite_eq_right hNe))
  | @stepLinkedOrder id next other _ _ _ _ noBypass _ =>
    have hOrdEq : taskOrder (maybeBumpOrderSeq (putOrder u.control id next) id (u.control.otherOrders id) next)
        u.startOrder succ = taskOrder (putOrder u.control id next) u.startOrder succ := by
      simp [taskOrder, maybeBumpOrderSeq_orderTask, maybeBumpOrderSeq_otherOrders]
    by_cases hId : id = succ
    · subst hId
      have hBefore : taskOrder u.control u.startOrder id = u.control.otherOrders id := by
        simp [taskOrder, other]
      have hAfter : taskOrder (putOrder u.control id next) u.startOrder id = next := by
        simp [taskOrder, putOrder, other]
      rw [hOrdEq, hBefore, hAfter] at hTerm
      exact noBypass hTerm ⟨hOrd, hSuccTodo⟩
    · rw [hOrdEq] at hNoSameOrd
      exact hNoSameOrd (by simp [taskOrder, putOrder, Ne.symm hId])
  | @stepStartOrder so' _ _ _ _ noBypass _ =>
    have hOrdEq : taskOrder (maybeBumpOrderSeq u.control u.control.orderTask u.startOrder so') so' succ =
        taskOrder u.control so' succ := by
      simp [taskOrder, maybeBumpOrderSeq_orderTask, maybeBumpOrderSeq_otherOrders]
    by_cases hId : succ = u.control.orderTask
    · rw [hOrdEq, hId] at hTerm
      simp only [taskOrder, ↓reduceIte] at hTerm
      exact noBypass hTerm ⟨hId ▸ hOrd, hId ▸ hSuccTodo⟩
    · rw [hOrdEq] at hNoSameOrd
      exact hNoSameOrd (by simp [taskOrder, hId])
  | stepControl hc => cases hc <;> exact hNoSameOrd rfl
  | handoffGrantAuth _ | handoffReconcileIntent _ => exact hNoSameOrd rfl
  | prepareRun | attestDelivery | notePosted | forgetLost | stepOtherRequest | stepWorkerRequest
  | editSpec | reviewWrite | publication | review | integration | residual | complete | issue | stepIssueProvider =>
    exact hNoSameOrd rfl

theorem handoffCommit_drifted_no_pending {cfg : UnifiedConfig} {u : UnifiedState}
    {hc : HandoffContract.HC} (x : HandoffCommit cfg u)
    (eqH : u.control.handoff = HandoffContract.enc hc)
    (hb : HandoffContract.Bounds cfg.control.handoff hc)
    (hAuth : hc.authStatus = 1) (hDrift : hc.authContractMatch = false) (hInt : hc.intentState = 0) :
    lookup "intentState" x.write.handoff = some (enumV 0) ∧
    lookup "authContractMatch" x.write.handoff = some (boolV false) := by
  have hFence := (task_handoff_fences_predecessor x.write x.isHandoff).2.2.2.2
  obtain ⟨pre, wt, tg, bs, hPre, hCommit⟩ := hFence
  rcases hPre with rfl | ⟨hNotAct, _⟩
  · rw [eqH, HandoffContract.step_commitHandoff _ hc hb _ wt tg bs] at hCommit
    split at hCommit
    · have eqAfter := Option.some.inj hCommit
      rw [← eqAfter, hDrift, hInt]
      simp [HandoffContract.enc, lookup]
    · cases hCommit
  · rw [eqH] at hNotAct
    simp [HandoffContract.enc, lookup, hAuth, enumV] at hNotAct

theorem handoffOrderCreate_drifted_rejects_auto {cfg : UnifiedConfig} {u : UnifiedState}
    {hc : HandoffContract.HC} (x : HandoffOrderCreate cfg u)
    (eqH : u.control.handoff = HandoffContract.enc hc)
    (hb : HandoffContract.Bounds cfg.control.handoff hc)
    (hDrift : hc.authContractMatch = false) (hAuto : x.auto = true) : False := by
  have hStep := x.contract
  rw [hAuto, eqH, HandoffContract.step_orderSuccessor _ hc hb x.sameHost true] at hStep
  split at hStep
  · rename_i ok
    rcases ok.2.2.2.2.2.2.2.2.2 with hF | ⟨_, hMatch, _⟩
    · cases hF
    · rw [hDrift] at hMatch; cases hMatch
  · cases hStep

theorem handoffCommit_unmatched_auth_no_pending {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffCommit cfg u) (hUnmatch : ¬ u.board.hasMatchingAuth u.control x.pred x.succ) :
    lookup "intentState" x.write.handoff ≠ some (enumV 1) :=
  fun hPend => hUnmatch (x.authTargetMatch.mp hPend).1

theorem handoffReconcileIntent_rejects_unmatched_auth {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffReconcileIntent cfg u) (hUnmatch : ¬ u.board.hasMatchingAuth u.control x.pred x.succ) :
    False :=
  hUnmatch x.matchingAuth

theorem specEdit_todo_contract_change_requires_decision {b : Bounds} {m : MemberSlot} {q : SpecEdit}
    (hTodo : m.card.col = 1) (hFrozen : m.card.frozen = true)
    (hChanged : q.contractChanged m = true) (hAuth : q.authorized b m) :
    q.approved = true ∧ (q.apply m).card.dec = m.card.dec + 1 ∧
    (q.apply m).cardRev = m.cardRev + 1 ∧
    (q.apply m).contractDigest = q.body.contractDigest ∧
    (q.apply m).git.target = q.git.target := by
  have hCh2 : q.change m = 2 := by simp [SpecEdit.change, hChanged]
  have hCard := hAuth.2.2.2.2.2.2.2.2.2.2.1
  rw [hCh2] at hCard
  have hApp : q.approved = true := by
    cases ha : q.approved with
    | true => rfl
    | false =>
      rw [ha, CardLifecycle.update_todo_other_requires_decision (Bounds.cardParamsFor m.card) m.card hTodo hFrozen] at hCard
      cases hCard
  have hRec : CardLifecycle.records m.card 2 q.approved = true := by
    simp [CardLifecycle.records, hFrozen, hApp]
  exact ⟨hApp, by simp [SpecEdit.apply, SpecEdit.snapshot, hCh2, hRec], rfl, rfl, rfl⟩

theorem specEdit_contract_change_invalidates_auth {mt : BoardState} {i : Nat}
    {m : MemberSlot} {q : SpecEdit} {b : HandoffAuthBinding}
    (inv : BoardInv mt) (slot : mt.members[i]? = some m) (hId : b.taskID = m.taskID)
    (hMismatch : q.body.contractDigest ≠ b.contractDigest ∨ q.git.target ≠ b.integrationTarget) :
    ¬ (edit mt i m q).authBindingMatches b := by
  rintro ⟨n, hn, hnId, _, hnDig, hnTgt, _⟩
  obtain ⟨j, hj, rfl⟩ := List.mem_iff_getElem.mp hn
  have hLt := (List.getElem?_eq_some_iff.mp slot).1
  have hVal : mt.members[i]'hLt = m := (List.getElem?_eq_some_iff.mp slot).2
  by_cases hji : j = i
  · subst hji
    have hSet : (edit mt j m q).members[j]'hj = q.apply m := by
      simp [edit, setSlot]
    rw [hSet] at hnDig hnTgt
    rcases hMismatch with hD | hT
    · exact hD hnDig
    · exact hT hnTgt
  · have hjLt : j < mt.members.length := by simpa [edit, setSlot] using hj
    have hSet : (edit mt i m q).members[j]'hj = mt.members[j]'hjLt := by
      simp [edit, setSlot, List.getElem_set_ne (Ne.symm hji)]
    rw [hSet] at hnId
    have hIds : mt.members[j].taskID = mt.members[i].taskID := by
      rw [hnId, hId, hVal]
    rcases Nat.lt_or_gt_of_ne hji with hlt | hgt
    · have h := List.pairwise_iff_getElem.mp inv.idsOrdered j i (by simp [hjLt]) (by simp [hLt]) hlt
      simp at h; omega
    · have h := List.pairwise_iff_getElem.mp inv.idsOrdered i j (by simp [hLt]) (by simp [hjLt]) hgt
      simp at h; omega

theorem specEdit_contract_change_clears_matching_auth {mt : BoardState} {c : ControlPlaneState}
    {i : Nat} {m : MemberSlot} {q : SpecEdit} {pred : Nat}
    (inv : BoardInv mt) (slot : mt.members[i]? = some m)
    (hAllDrift : ∀ b ∈ c.handoffAuths, b.taskID = m.taskID → b.incomingPred = some pred →
      q.body.contractDigest ≠ b.contractDigest ∨ q.git.target ≠ b.integrationTarget) :
    ¬ (edit mt i m q).hasMatchingAuth c pred m.taskID := by
  rintro ⟨b, hb, hTid, hInc, hMatch⟩
  exact specEdit_contract_change_invalidates_auth inv slot hTid (hAllDrift b hb hTid hInc) hMatch

theorem specEdit_frozen_chain_rejects_target_change {u : UnifiedState} {m : MemberSlot} {q : SpecEdit}
    (hFrozen : lookup "frozen" u.control.handoff = some (boolV true))
    (hChain : u.board.isHandoffPred m.taskID ∨ u.board.isHandoffSucc m.taskID)
    (hDiff : q.git.target ≠ m.git.target) :
    ¬ SpecEdit.frozenChainGuard u m q :=
  fun hGuard => hDiff (hGuard hFrozen hChain)

theorem route_putTaskDocument_frozen_chain_rejects_target_change {u v : UnifiedState}
    {i : Nat} {m n : MemberSlot}
    (hm : u.board.members[i]? = some m)
    (hn : v.board.members[i]? = some n)
    (hFrozen : lookup "frozen" u.control.handoff = some (boolV true))
    (hChain : u.board.isHandoffPred m.taskID ∨ u.board.isHandoffSucc m.taskID)
    (hDiff : n.git.target ≠ m.git.target) :
    ¬ entryAllows .putTaskDocument u v := by
  intro hRoute
  rcases hRoute with hCM | ⟨_, j, mj, q, _, hSlot, _, hGuard, _, rfl⟩ | ⟨x, rfl⟩ | ⟨_, _, _, _, _, rfl⟩
  · rw [hCM, hm] at hn; cases hn; exact hDiff rfl
  · by_cases eq : i = j
    · subst eq
      rw [hSlot] at hm; cases hm
      have hLt := (List.getElem?_eq_some_iff.mp hSlot).1
      simp only [edit, setSlot, List.getElem?_set_self hLt, Option.some.injEq] at hn
      subst hn
      exact hDiff (hGuard hFrozen hChain)
    · simp only [edit, setSlot, List.getElem?_set_ne (Ne.symm eq), hm, Option.some.injEq] at hn
      subst hn; exact hDiff rfl
  · rw [x.notFrozen] at hFrozen; cases hFrozen
  · rw [hm] at hn; cases hn; exact hDiff rfl

theorem specEdit_preserves_hasHandoffEdge_iff {mt : BoardState} {i : Nat}
    {m : MemberSlot} {q : SpecEdit} (slot : mt.members[i]? = some m) (a b : Nat) :
    (edit mt i m q).hasHandoffEdge a b ↔ mt.hasHandoffEdge a b := by
  have hLt := (List.getElem?_eq_some_iff.mp slot).1
  have hVal : mt.members[i]'hLt = m := (List.getElem?_eq_some_iff.mp slot).2
  have hAppliedMem : q.apply m ∈ (edit mt i m q).members :=
    List.mem_of_getElem? (i := i) (by simp [edit, setSlot, hLt])
  have hMapPair : ∀ x, x ∈ (edit mt i m q).members →
      ∃ y ∈ mt.members, y.taskID = x.taskID ∧ y.handoffTo = x.handoffTo := by
    intro x hx
    rcases mem_setSlot_iff hx with rfl | old
    · exact ⟨m, List.mem_of_getElem? slot, rfl, rfl⟩
    · exact ⟨x, old, rfl, rfl⟩
  have hMapPairRev : ∀ y, y ∈ mt.members →
      ∃ x ∈ (edit mt i m q).members, x.taskID = y.taskID ∧ x.handoffTo = y.handoffTo := by
    intro y hy
    by_cases eq : y = m
    · subst eq; exact ⟨q.apply y, hAppliedMem, rfl, rfl⟩
    · exact ⟨y, keep_other slot hy eq (q.apply m), rfl, rfl⟩
  constructor
  · rintro ⟨hNe, ⟨x, hx, hxId, hxTo⟩, ⟨z, hz, hzId⟩⟩
    obtain ⟨x', hx', hx'Id, hx'To⟩ := hMapPair x hx
    obtain ⟨z', hz', hz'Id, _⟩ := hMapPair z hz
    exact ⟨hNe, ⟨x', hx', hx'Id.trans hxId, hx'To.trans hxTo⟩, ⟨z', hz', hz'Id.trans hzId⟩⟩
  · rintro ⟨hNe, ⟨x, hx, hxId, hxTo⟩, ⟨z, hz, hzId⟩⟩
    obtain ⟨x', hx', hx'Id, hx'To⟩ := hMapPairRev x hx
    obtain ⟨z', hz', hz'Id, _⟩ := hMapPairRev z hz
    exact ⟨hNe, ⟨x', hx', hx'Id.trans hxId, hx'To.trans hxTo⟩, ⟨z', hz', hz'Id.trans hzId⟩⟩

theorem specEdit_non_contract_preserves_auth {mt : BoardState} {i : Nat}
    {m : MemberSlot} {q : SpecEdit} {b : HandoffAuthBinding}
    (slot : mt.members[i]? = some m)
    (hUnchanged : q.contractChanged m = false)
    (hMatch : mt.authBindingMatches b) :
    (edit mt i m q).authBindingMatches b := by
  have hUn : q.git.target = m.git.target ∧ q.body.contractDigest = m.contractDigest := by
    simp only [SpecEdit.contractChanged, Bool.or_eq_false_iff, bne_eq_false_iff_eq] at hUnchanged
    exact hUnchanged
  have hLt := (List.getElem?_eq_some_iff.mp slot).1
  have hAppliedMem : q.apply m ∈ (edit mt i m q).members :=
    List.mem_of_getElem? (i := i) (by simp [edit, setSlot, hLt])
  obtain ⟨n, hn, hnId, hnTo, hnDig, hnTgt, hnInc⟩ := hMatch
  have hInc' : match b.incomingPred with
      | none => ¬ (edit mt i m q).isHandoffSucc b.taskID
      | some p => (edit mt i m q).hasHandoffEdge p b.taskID := by
    cases hbp : b.incomingPred with
    | none =>
      rw [hbp] at hnInc
      rintro ⟨p, hp⟩
      exact hnInc ⟨p, (specEdit_preserves_hasHandoffEdge_iff slot p b.taskID).mp hp⟩
    | some p =>
      rw [hbp] at hnInc
      exact (specEdit_preserves_hasHandoffEdge_iff slot p b.taskID).mpr hnInc
  by_cases eq : n = m
  · subst eq
    exact ⟨q.apply n, hAppliedMem, hnId, hnTo, hUn.2.trans hnDig, hUn.1.trans hnTgt, hInc'⟩
  · exact ⟨n, keep_other slot hn eq (q.apply m), hnId, hnTo, hnDig, hnTgt, hInc'⟩

theorem route_postTaskHandoff_unmatched_auth_no_pending {u v : UnifiedState}
    {hc : HandoffContract.HC} {pred succ : Nat}
    (encH : u.control.handoff = HandoffContract.enc hc)
    (unrecorded : hc.handoffRecorded = false)
    (activeEdge : u.control.handoffActiveEdge = some (pred, succ))
    (hUnmatch : ¬ u.board.hasMatchingAuth u.control pred succ)
    (hRoute : entryAllows .postTaskHandoff u v) :
    lookup "intentState" v.control.handoff ≠ some (enumV 1) := by
  obtain ⟨cfg, x, rfl, _⟩ := route_postTaskHandoff_no_bypass encH unrecorded hRoute
  have hPair := Option.some.inj (x.activeEdge.symm.trans activeEdge)
  have hp : x.pred = pred := congrArg Prod.fst hPair
  have hs : x.succ = succ := congrArg Prod.snd hPair
  exact handoffCommit_unmatched_auth_no_pending x (by rw [hp, hs]; exact hUnmatch)

theorem route_postHandoffIntents_unmatched_auth_noop {u v : UnifiedState} {pred succ : Nat}
    (activeEdge : u.control.handoffActiveEdge = some (pred, succ))
    (hUnmatch : ¬ u.board.hasMatchingAuth u.control pred succ)
    (hRoute : entryAllows .postHandoffIntents u v) :
    v = u := by
  rcases hRoute with rfl | ⟨_, x, rfl⟩
  · rfl
  · have hPair := Option.some.inj (x.activeEdge.symm.trans activeEdge)
    have hp : x.pred = pred := congrArg Prod.fst hPair
    have hs : x.succ = succ := congrArg Prod.snd hPair
    exact (handoffReconcileIntent_rejects_unmatched_auth x (by rw [hp, hs]; exact hUnmatch)).elim

theorem route_postStartOrders_unmatched_auth_no_auto_order {u v : UnifiedState}
    {hc : HandoffContract.HC} {pred succ : Nat}
    (encH : u.control.handoff = HandoffContract.enc hc)
    (hIntLt : hc.intentState < 6)
    (hNotOrd : hc.intentState ≠ 2)
    (activeEdge : u.control.handoffActiveEdge = some (pred, succ))
    (hUnmatch : ¬ u.board.hasMatchingAuth u.control pred succ)
    (hRoute : entryAllows .postStartOrders u v) :
    lookup "intentState" v.control.handoff ≠ some (enumV 2) ∧
    (u.board.hasHandoffEdge pred succ →
      taskOrder v.control v.startOrder succ ≠ taskOrder u.control u.startOrder succ →
      ∃ cfg, ∃ x : HandoffOrderCreate cfg u, x.auto = false ∧ v = x.apply) := by
  have hNe2 : lookup "intentState" (HandoffContract.enc hc) ≠ some (enumV 2) := by
    simp [HandoffContract.enc, lookup, enumV, hNotOrd]
  constructor
  · rcases hRoute with ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩ | ⟨_, x, rfl⟩
    · simp only [bumpOrderSeq, putOrder]; rw [encH]; exact hNe2
    · simp only [restartOrder, bumpOrderSeq, putOrder]; rw [encH]; exact hNe2
    · cases hAuto : x.auto with
      | true =>
        have hPair := Option.some.inj (x.activeEdge.symm.trans activeEdge)
        have hp : x.pred = pred := congrArg Prod.fst hPair
        have hs : x.succ = succ := congrArg Prod.snd hPair
        exact (hUnmatch (by rw [← hp, ← hs]; exact x.autoAuth hAuto)).elim
      | false =>
        have hStep := x.contract
        rw [encH, hAuto] at hStep
        have hEq := HandoffContract.orderSuccessor_manual_preserves_state hIntLt hStep
        simp only [HandoffOrderCreate.apply, bumpOrderSeq, putOrder, hEq]
        exact hNe2
  · intro hEdge hDiff
    obtain ⟨cfg, x, rfl⟩ := (route_postStartOrders_no_bypass hEdge hRoute).2 hDiff
    cases hAuto : x.auto with
    | true =>
      have hPair := Option.some.inj (x.activeEdge.symm.trans activeEdge)
      have hp : x.pred = pred := congrArg Prod.fst hPair
      have hs : x.succ = succ := congrArg Prod.snd hPair
      exact (hUnmatch (by rw [← hp, ← hs]; exact x.autoAuth hAuto)).elim
    | false => exact ⟨cfg, x, hAuto, rfl⟩

theorem handoffClaimOrder_unmatched_auth_rejects_auto {cfg : UnifiedConfig} {u : UnifiedState}
    {pred succ : Nat} {sh : Bool}
    (x : HandoffClaimOrder cfg u)
    (activeEdge : u.control.handoffActiveEdge = some (pred, succ))
    (hUnmatch : ¬ u.board.hasMatchingAuth u.control pred succ)
    (hAuto : x.role = .successor sh true) : False := by
  have hPair := Option.some.inj ((x.succEdge ⟨sh, true, hAuto⟩).1.symm.trans activeEdge)
  have hp : x.pred = pred := congrArg Prod.fst hPair
  have hs : x.succ = succ := congrArg Prod.snd hPair
  exact hUnmatch (by rw [← hp, ← hs]; exact x.succAuth sh hAuto)

end KanderFormal.Proofs.UnifiedWorkflowRefinement

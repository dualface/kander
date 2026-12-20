import KanderFormal.Proofs.UnifiedWorkflowWitness

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow TaskBoard StartOrderWorkerProgress

theorem handoffCommit_is_pred {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffCommit cfg u) : x.write.m.taskID = u.control.handoffPred := by
  have hc := x.write.contract
  rw [x.isHandoff] at hc
  generalize he : x.write.handoff = endState at hc
  cases hc with
  | standalone no => exact (no rfl).elim
  | first _ isPred => exact isPred
  | head h | successor h => cases h

theorem handoffCommit_supersedes_bound_order_and_preserves_others {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffCommit cfg u)
    (openBound : OpenBinding (taskOrder u.control u.startOrder x.write.m.taskID)) :
    x.write.m.taskID = u.control.handoffPred ∧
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
    (x : HandoffCommit cfg u) (wrong : x.write.m.taskID ≠ u.control.handoffPred) : False :=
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
    (bad : x.m.taskID ≠ u.control.handoffPred ∨ x.gen ≠ x.m.claim.gen ∨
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
    x.taskID = u.control.handoffSucc ∧
    (taskOrder x.apply.control x.apply.startOrder u.control.handoffSucc).ord = ⟨1, 0⟩ ∧
    x.apply.board = u.board ∧
    ∀ j, j ≠ u.control.handoffSucc →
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
  refine ⟨x.isSucc, ?_, rfl, ?_⟩
  · rw [← x.isSucc, hReadSelf, hOrd]
  · intro j ne
    exact (read_written_order u.control u.startOrder x.taskID j x.nextOrder).trans
      (ite_eq_right (x.isSucc.symm ▸ ne))

theorem handoffOrderCreate_rejects_wrong_card {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffOrderCreate cfg u) (wrong : x.taskID ≠ u.control.handoffSucc) : False :=
  wrong x.isSucc

theorem handoffOrderRelease_unbound_only_and_preserves_others {cfg : UnifiedConfig}
    {u : UnifiedState} (x : HandoffOrderRelease cfg u) :
    x.taskID = u.control.handoffSucc ∧
    (taskOrder u.control u.startOrder u.control.handoffSucc).ord.bgen = 0 ∧
    (taskOrder x.apply.control x.apply.startOrder u.control.handoffSucc).ord.bgen = 0 ∧
    x.apply.board = u.board ∧
    ∀ j, j ≠ u.control.handoffSucc →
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
    x.taskID = u.control.handoffSucc ∧ x.orderTask = u.control.handoffSucc ∧
    (taskOrder u.control u.startOrder u.control.handoffSucc).ord = ⟨2, 0⟩ ∧
    (taskOrder x.apply.control x.apply.startOrder u.control.handoffSucc).ord = ⟨2, x.after.claim.gen⟩ ∧
    x.after.card.col = 2 ∧ x.after.claim.held = true ∧ x.after.claim.gen ≠ 0 ∧
    ∀ j, j ≠ u.control.handoffSucc →
      taskOrder x.apply.control x.apply.startOrder j = taskOrder u.control u.startOrder j := by
  have hSucc : x.taskID = u.control.handoffSucc := by
    have hr := x.roleMatch
    rw [hRole] at hr
    exact hr.symm
  have hOrdTask : x.orderTask = u.control.handoffSucc := x.orderTask_eq.trans hSucc
  have hBound := x.bound_gen
  have hBefore : (taskOrder u.control u.startOrder u.control.handoffSucc).ord = ⟨2, 0⟩ := by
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
  refine ⟨hSucc, hOrdTask, hBefore, ?_, hEff.1, hEff.2, hBound.2.2, ?_⟩
  · rw [← hSucc, hReadSelf, hBound.1]
  · intro j ne
    exact (read_written_order u.control u.startOrder x.taskID j x.nextOrder).trans
      (ite_eq_right (hSucc.symm ▸ ne))

theorem handoffClaimOrder_rejects_mismatches {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffClaimOrder cfg u) :
    ((∃ sh auto, x.role = .successor sh auto) → x.taskID ≠ u.control.handoffSucc → False) ∧
    ((∃ g p b, x.role = .head g p b) → x.taskID ≠ u.control.handoffPred → False) ∧
    (x.orderTask ≠ x.taskID → False) ∧
    ((taskOrder u.control u.startOrder x.orderTask).ord.bgen ≠ 0 → False) ∧
    ((taskOrder u.control u.startOrder x.orderTask).ord.st ≠ 2 → False) ∧
    (x.nextOrder.ord.bgen ≠ x.after.claim.gen → False) := by
  refine ⟨?_, ?_, fun ne => ne x.orderTask_eq, ?_, ?_, fun ne => ne x.bound_gen.2.1⟩
  · rintro ⟨sh, auto, h⟩ ne
    have hr := x.roleMatch; rw [h] at hr; exact ne hr.symm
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

theorem route_postTaskHandoff_no_bypass {u v : UnifiedState} {hc : HandoffContract.HC}
    (encH : u.control.handoff = HandoffContract.enc hc)
    (unrecorded : hc.handoffRecorded = false)
    (hRoute : entryAllows .postTaskHandoff u v) :
    OnlyHandoffCommit u v ∧
    (OpenBinding (taskOrder u.control u.startOrder u.control.handoffPred) →
      (taskOrder v.control v.startOrder u.control.handoffPred).ord.st = 4) := by
  rcases hRoute with hCommit | ⟨cfg, xr, rfl⟩
  · refine ⟨hCommit, ?_⟩
    intro openPred
    obtain ⟨cfg, x, rfl⟩ := hCommit
    have hPred := handoffCommit_is_pred x
    have hOpen : OpenBinding (taskOrder u.control u.startOrder x.write.m.taskID) := hPred.symm ▸ openPred
    have hRes := (handoffCommit_supersedes_bound_order_and_preserves_others x hOpen).2.2.2.2.2.2.2.1
    rw [← hPred, hRes]
  · exact (handoffReplay_rejects_mismatch encH xr (.inr (.inr (.inr (.inr unrecorded))))).elim

theorem route_postStartOrders_no_bypass {u v : UnifiedState}
    (hRoute : entryAllows .postStartOrders u v) :
    (v.control.handoff ≠ u.control.handoff → OnlyHandoffOrderCreate u v) ∧
    (taskOrder v.control v.startOrder u.control.handoffSucc ≠
      taskOrder u.control u.startOrder u.control.handoffSucc → OnlyHandoffOrderCreate u v) := by
  constructor
  · intro hDiff
    rcases hRoute with ⟨id, next, _, _, rfl⟩ | ⟨pm, id, _, _, rfl⟩ | hJoint
    · exact (hDiff rfl).elim
    · exact (hDiff rfl).elim
    · exact hJoint
  · intro hDiff
    rcases hRoute with ⟨id, next, ne, _, rfl⟩ | ⟨pm, id, ne, _, rfl⟩ | hJoint
    · have same : taskOrder (putOrder u.control id next) (putFocus u.control u.startOrder id next)
          u.control.handoffSucc = taskOrder u.control u.startOrder u.control.handoffSucc :=
        (read_written_order u.control u.startOrder id u.control.handoffSucc next).trans (ite_eq_right ne.symm)
      exact (hDiff same).elim
    · have same : taskOrder (restartOrder u id).control (restartOrder u id).startOrder
          u.control.handoffSucc = taskOrder u.control u.startOrder u.control.handoffSucc :=
        (read_written_order u.control u.startOrder id u.control.handoffSucc _).trans (ite_eq_right ne.symm)
      exact (hDiff same).elim
    · exact hJoint

theorem route_postTaskClaim_no_bypass {u v : UnifiedState}
    (hRoute : entryAllows .postTaskClaim u v)
    (openSucc : (taskOrder u.control u.startOrder u.control.handoffSucc).ord.st = 1 ∨
      (taskOrder u.control u.startOrder u.control.handoffSucc).ord.st = 2)
    (claimedSucc : ∃ (i : Nat) (m n : MemberSlot), u.board.members[i]? = some m ∧ v.board.members[i]? = some n ∧
      m.taskID = u.control.handoffSucc ∧ m.card.col = 1 ∧ n.card.col = 2) :
    OnlyHandoffClaimOrder u v := by
  obtain ⟨i, m, n, hm, hn, hId, hCol1, hCol2⟩ := claimedSucc
  rcases hRoute with ⟨cfg, x, hClaim, hNe1, hNe2, rfl⟩ | hLed | ⟨cfg, id, txn, _, hBind, rfl⟩ | hJoint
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
  · have hEq := OnlyExecutionLedger.claim_frame hLed
    rw [hEq, hm] at hn
    cases hn; omega
  · by_cases eq : i = txn.index
    · subst i
      rw [txn.slot] at hm
      cases hm
      have hIdEq : id = u.control.handoffSucc := txn.identity.symm.trans hId
      exact ((txn.standaloneBind hBind).2 hIdEq).elim
    · simp only [applyTxn, OrderTxn.board, setSlot, List.getElem?_set_ne (Ne.symm eq), hm, Option.some.injEq] at hn
      subst n; omega
  · exact hJoint

theorem route_postStartOrderCancel_fail_no_bypass {u v : UnifiedState}
    (hDiff : v.control.handoff ≠ u.control.handoff) :
    (entryAllows .postStartOrderCancel u v → OnlyHandoffOrderRelease .cancel u v) ∧
    (entryAllows .postStartOrderFail u v → OnlyHandoffOrderRelease .fail u v) := by
  constructor
  · intro h; rcases h with ⟨_, _, _, rfl⟩ | hRel; exact (hDiff rfl).elim; exact hRel
  · intro h; rcases h with ⟨_, _, _, rfl⟩ | hRel; exact (hDiff rfl).elim; exact hRel

end KanderFormal.Proofs.UnifiedWorkflowRefinement

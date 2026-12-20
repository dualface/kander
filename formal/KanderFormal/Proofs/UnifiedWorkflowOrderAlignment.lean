import KanderFormal.Proofs.UnifiedWorkflowModel

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal StartOrderWorkerProgress TaskBoard

def Aligned (u : UnifiedState) := OrdersAligned u.control u.startOrder u.board

theorem NoBindings.aligned {c f mt} (clear : NoBindings c f) : OrdersAligned c f mt :=
  fun id active => (clear id active).elim

private theorem frame_keep {s t : JointState} (frame : OrderFrame s t)
    (active : OpenBinding t) :
    OpenBinding s ∧ t.claim = s.claim := by
  rcases frame with ⟨_, eq, _⟩ | ⟨eq, same, _⟩
  · exact (active.2 eq).elim
  exact ⟨by simpa only [OpenBinding, ← eq] using active, same⟩

private theorem local_keep {u v : UnifiedState} (h : Aligned u)
    (members : v.board.members = u.board.members)
    (stored : v.control.execution = u.control.execution)
    (frame : ∀ id, OrderFrame (taskOrder u.control u.startOrder id)
      (taskOrder v.control v.startOrder id)) : Aligned v := by
  intro id openNext
  obtain ⟨active, same⟩ := frame_keep (frame id) openNext
  obtain ⟨⟨m, mem, key, own⟩, recd⟩ := h id active
  refine ⟨⟨m, members.symm ▸ mem, key, {own with same := own.same.trans (congrArg _ same.symm)}⟩, ?_⟩
  unfold OwnsRecord
  rw [stored, same]
  exact recd

private theorem preserve_others {u v : UnifiedState} (h : Aligned u)
    (i id : Nat) (a n : MemberSlot) (slot : u.board.members[i]? = some a)
    (key : a.taskID = id)
    (board : v.board.members = setSlot u.board.members i n)
    (rest : ∀ j, j ≠ id →
      taskOrder v.control v.startOrder j = taskOrder u.control u.startOrder j ∧
      v.control.execution j = u.control.execution j)
    (selected : let s := taskOrder v.control v.startOrder id
                OpenBinding s → OwnsOrder n s ∧ n.taskID = id ∧ OwnsRecord v.control id s) :
    Aligned v := by
  intro j active
  rw [board]
  by_cases eq : j = id
  · subst j
    obtain ⟨own, idEq, recd⟩ := selected active
    exact ⟨⟨n, List.mem_of_getElem? (i := i) (by simp [setSlot, (List.getElem?_eq_some_iff.mp slot).1]),
      idEq, own⟩, recd⟩
  obtain ⟨same, record⟩ := rest j eq
  rw [same] at active ⊢
  obtain ⟨⟨m, mem, jkey, own⟩, recd⟩ := h j active
  have diff : m ≠ a := by intro he; subst m; exact eq (jkey.symm.trans key)
  exact ⟨⟨m, keep_other slot mem diff _, jkey, own⟩, by unfold OwnsRecord; rw [record]; exact recd⟩

private theorem effect_active {lp c id i m n s t r kind}
    (e : OrderEffect lp c id i m n s t r kind) (active : OpenBinding t) :
    OwnsOrder n t ∧ r.generation = t.claim.gen ∧ r.boundOrder = true ∧ r.released = none := by
  cases e with
  | takeover _ _ _ _ _ closed => have := active.1; rw [closed] at this; contradiction
  | release _ _ _ _ _ _ _ closed => have := active.1; rw [closed] at this; contradiction
  | bind _ _ _ own _ _ _ _ _ _ _ _ gen bound fresh => exact ⟨own, gen, bound, fresh⟩

private theorem preserve_order_txn {u : UnifiedState} {lp pm auth id}
    (x : OrderTxn lp pm auth u.board u.control u.startOrder id) (h : Aligned u) :
    Aligned (applyTxn u id x) := by
  apply preserve_others h x.index id x.before x.after x.slot x.identity rfl
  · intro j other
    exact ⟨(read_written_order u.control u.startOrder id j x.next).trans (ite_eq_right other),
      by simp [applyTxn, OrderTxn.store, other]⟩
  · have eq : taskOrder (applyTxn u id x).control (applyTxn u id x).startOrder id = x.next :=
      (read_written_order u.control u.startOrder id id x.next).trans (ite_eq_left rfl)
    dsimp only
    rw [eq]
    intro active
    obtain ⟨own, facts⟩ := effect_active x.effect active
    exact ⟨own, x.key, x.record, by simp [applyTxn,OrderTxn.store], facts⟩

private theorem preserve_execution {u : UnifiedState} {pm auth r}
    (x : ExecutionCommit pm auth u.board (taskOrder u.control u.startOrder r.taskID) r)
    (h : Aligned u) : Aligned (x.apply u) := by
  let a := if r.action.event.name = "start" then x.member else x.updated
  have board : (x.apply u).board.members =
      setSlot u.board.members r.index a := by
    unfold ExecutionCommit.apply a
    split
    · obtain ⟨hi, eq⟩ := List.getElem?_eq_some_iff.mp x.slot
      rw [setSlot, ← eq, List.set_getElem_self]
    rfl
  apply preserve_others h r.index r.taskID x.member a x.slot x.identity board
  · intro j other
    exact ⟨(read_written_order u.control u.startOrder r.taskID j x.order.next).trans (ite_eq_right other),
      by simp [ExecutionCommit.apply, ExecutionCommit.store, other]⟩
  · have eq : taskOrder (x.apply u).control (x.apply u).startOrder r.taskID = x.order.next :=
      (read_written_order u.control u.startOrder r.taskID r.taskID x.order.next).trans (ite_eq_left rfl)
    dsimp only; rw [eq]; intro active
    have sync := x.sync
    simp [PendingMatches, active.1, active.2] at sync
    obtain ⟨⟨⟨⟨⟨⟨⟨⟨undo,work⟩,identified⟩,held⟩,st⟩,gen⟩,rev⟩,bind⟩,fresh⟩ := sync
    refine ⟨?_, ?_, x.record, by simp [ExecutionCommit.apply,ExecutionCommit.store], rev, bind, fresh⟩
    · unfold a; split
      · exact ⟨work,identified,held,st,gen⟩
      simp [ExecutionCommit.updated, changeSlot, undo]
      exact ⟨work,identified,held,st,gen⟩
    · unfold a; split <;> simp [ExecutionCommit.updated, changeSlot, undo, x.identity]

private theorem preserve_handoff_commit {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffCommit cfg u) (h : Aligned u) :
    Aligned x.apply := by
  apply preserve_others h x.write.index x.write.m.taskID x.write.m x.write.n x.write.selected rfl rfl
  · intro j other
    exact ⟨(read_written_order u.control u.startOrder x.write.m.taskID j x.nextOrder).trans (ite_eq_right other), rfl⟩
  · have eq : taskOrder x.apply.control x.apply.startOrder x.write.m.taskID = x.nextOrder :=
      (read_written_order u.control u.startOrder x.write.m.taskID x.write.m.taskID x.nextOrder).trans (ite_eq_left rfl)
    dsimp only
    rw [eq]
    intro active
    exact (x.orderEffect.not_open active).elim

private theorem preserve_handoff_claim_order {cfg : UnifiedConfig} {u : UnifiedState}
    (x : HandoffClaimOrder cfg u) (h : Aligned u) :
    Aligned x.apply := by
  have oeq := x.orderTask_eq
  apply preserve_others h x.index x.taskID x.before x.after x.slot x.identity rfl
  · intro j other
    exact ⟨(read_written_order u.control u.startOrder x.taskID j x.nextOrder).trans (ite_eq_right other),
      by simp [HandoffClaimOrder.apply, other]⟩
  · have eq : taskOrder x.apply.control x.apply.startOrder x.taskID = x.nextOrder :=
      (read_written_order u.control u.startOrder x.taskID x.taskID x.nextOrder).trans (ite_eq_left rfl)
    dsimp only
    rw [eq]
    intro active
    obtain ⟨own, facts⟩ := effect_active x.effect active
    exact ⟨own, x.key, x.record, by simp [HandoffClaimOrder.apply], facts⟩

private theorem preserve_preempt_claim_order {cfg : UnifiedConfig} {u : UnifiedState}
    (x : PreemptClaimOrder cfg u) (h : Aligned u) :
    Aligned x.apply := by
  apply preserve_others h x.write.index x.write.m.taskID x.write.m x.write.n x.write.selected rfl rfl
  · intro j other
    exact ⟨(read_written_order u.control u.startOrder x.write.m.taskID j x.nextOrder).trans (ite_eq_right other), rfl⟩
  · have eq : taskOrder x.apply.control x.apply.startOrder x.write.m.taskID = x.nextOrder :=
      (read_written_order u.control u.startOrder x.write.m.taskID x.write.m.taskID x.nextOrder).trans (ite_eq_left rfl)
    dsimp only
    rw [eq]
    intro active
    exact (x.not_open active).elim

theorem orders_aligned_step {cfg : UnifiedConfig} {u v : UnifiedState}
    (step : UnifiedStep cfg u v) (h : Aligned u) : Aligned v := by
  cases step with
  | preemptClaimOrder x => exact preserve_preempt_claim_order x h
  | linkHandoffEdge x =>
    intro id active
    obtain ⟨⟨m, mem, key, own⟩, recd⟩ := h id active
    have diff : m ≠ x.pred := by
      intro eq
      have hW := own.working
      rw [eq, x.predTodo] at hW
      cases hW
    exact ⟨⟨m, keep_other x.slot mem diff _, key, own⟩, recd⟩
  | handoffCommit x => exact preserve_handoff_commit x h
  | handoffGrantAuth _ => exact h
  | handoffReconcileIntent _ => exact h
  | handoffReplay x => exact h
  | handoffOrderCreate x =>
    intro j
    have read : taskOrder x.apply.control x.apply.startOrder j =
        if j = x.taskID then x.nextOrder else taskOrder u.control u.startOrder j :=
      read_written_order u.control u.startOrder x.taskID j x.nextOrder
    rw [read]
    split
    · intro active; exact (active.2 x.unbound).elim
    exact h j
  | handoffOrderRelease x =>
    intro j
    have read : taskOrder x.apply.control x.apply.startOrder j =
        if j = x.taskID then x.nextOrder else taskOrder u.control u.startOrder j :=
      read_written_order u.control u.startOrder x.taskID j x.nextOrder
    rw [read]
    split
    · intro active; exact (active.2 x.unboundAfter).elim
    exact h j
  | handoffClaimOrder x => exact preserve_handoff_claim_order x h
  | orderTxn _ x => exact preserve_order_txn x h
  | executeTaskWrite _ x => exact preserve_execution x h
  | stepControl change => cases change <;> exact h
  | @stepLinkedOrder id next other _ _ frame _ _ _ =>
    refine local_keep (u := u) h rfl (maybeBumpOrderSeq_execution _ _ _ _) ?_
    intro j
    have hOrd : taskOrder (maybeBumpOrderSeq (putOrder u.control id next) id (u.control.otherOrders id) next) u.startOrder j =
        taskOrder (putOrder u.control id next) u.startOrder j := by
      simp [taskOrder, maybeBumpOrderSeq_orderTask, maybeBumpOrderSeq_otherOrders]
    rw [hOrd]
    by_cases eq : j = id
    · subst j; simpa [taskOrder, putOrder, other] using frame
    exact .inr (by simp [taskOrder, putOrder, eq])
  | @stepStartOrder so' _ _ frame _ _ _ =>
    refine local_keep (u := u) h rfl (maybeBumpOrderSeq_execution _ _ _ _) ?_
    intro j
    have hOrd : taskOrder (maybeBumpOrderSeq u.control u.control.orderTask u.startOrder so') so' j =
        taskOrder u.control so' j := by
      simp [taskOrder, maybeBumpOrderSeq_orderTask, maybeBumpOrderSeq_otherOrders]
    rw [hOrd]
    by_cases eq : j = u.control.orderTask
    · simpa [taskOrder, eq, OrderWritable] using frame
    exact .inr (by simp [taskOrder, eq])
  | reorder id _ ok =>
    intro j
    have read : taskOrder (restartOrder u id).control (restartOrder u id).startOrder j =
        if j = id then retryState (taskOrder u.control u.startOrder id) else taskOrder u.control u.startOrder j :=
      read_written_order u.control u.startOrder id j (retryState (taskOrder u.control u.startOrder id))
    rw [read]
    split
    · intro active; cases active.1
    exact h j
  | attestDelivery a m _ valid =>
    intro id active
    obtain ⟨⟨b,mem,key,own⟩,recd⟩ := h id active
    refine ⟨?_, recd⟩
    by_cases eq : b = m
    · subst b
      refine ⟨{m with delivery := a.result m}, List.mem_of_getElem? (i := a.index) ?_, key, {own with}⟩
      simp [Attestation.apply,setSlot,(List.getElem?_eq_some_iff.mp valid.slot).1]
    exact ⟨b,keep_other valid.slot mem eq _,key,own⟩
  | taskWrite x _ _ _ settled =>
    intro id active
    obtain ⟨⟨m,mem,key,own⟩,recd⟩ := h id active
    have diff : m ≠ x.m := by intro eq; rw [eq] at key; exact settled (key.symm ▸ active)
    exact ⟨⟨m,keep_other x.selected mem diff _,key,own⟩,recd⟩
  | complete x _ settled =>
    intro id active
    obtain ⟨⟨m,mem,key,own⟩,recd⟩ := h id active
    have diff : m ≠ x.m := by intro eq; rw [eq] at key; exact settled (key.symm ▸ active)
    exact ⟨⟨m,keep_other x.selected mem diff _,key,own⟩,recd⟩
  | editSpec i m q _ slot =>
    intro id active
    obtain ⟨⟨a,mem,key,own⟩,recd⟩ := h id active
    refine ⟨?_,recd⟩
    by_cases eq : a = m
    · subst a
      exact ⟨q.apply m,List.mem_of_getElem? (i:=i)
        (List.getElem?_set_self (List.getElem?_eq_some_iff.mp slot).1),key,{own with}⟩
    exact ⟨a,keep_other slot mem eq _,key,own⟩
  | _ => exact h

theorem orders_aligned_follow {cfg : UnifiedConfig} {u v : UnifiedState}
    (path : WorkflowProgress.Path (UnifiedStep cfg) u v) (h : Aligned u) : Aligned v := by
  induction path with
  | nil => exact h
  | cons e _ ih => exact ih (orders_aligned_step e h)

end KanderFormal.Proofs.UnifiedWorkflow

import KanderFormal.Proofs.UnifiedWorkflowModel

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal StartOrderWorkerProgress MultiTakeoverModel

def Aligned (u : UnifiedState) := OrdersAligned u.control u.startOrder u.multiTakeover

theorem NoBindings.aligned {c f mt} (clear : NoBindings c f) : OrdersAligned c f mt :=
  fun id active => (clear id active).elim

private theorem frame_keep {s t : JointState} (frame : OrderFrame s t)
    (active : OpenBinding t) :
    OpenBinding s ∧ t.claim = s.claim := by
  rcases frame with ⟨_, eq, _⟩ | ⟨eq, same, _⟩
  · exact (active.2 eq).elim
  exact ⟨by simpa only [OpenBinding, ← eq] using active, same⟩

private theorem local_keep {u v : UnifiedState} (h : Aligned u)
    (members : v.multiTakeover.members = u.multiTakeover.members)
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
    (i id : Nat) (a n : MemberSlot) (slot : u.multiTakeover.members[i]? = some a)
    (key : a.taskID = id)
    (board : v.multiTakeover.members = setSlot u.multiTakeover.members i n)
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
    (x : OrderTxn lp pm auth u.multiTakeover u.control u.startOrder id) (h : Aligned u) :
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
    (x : ExecutionCommit pm auth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r)
    (h : Aligned u) : Aligned (x.apply u) := by
  let a := if r.action.event.name = "start" then x.member else x.updated
  have board : (x.apply u).multiTakeover.members =
      setSlot u.multiTakeover.members r.index a := by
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
    obtain ⟨⟨⟨⟨⟨⟨⟨⟨undo,work⟩,group⟩,held⟩,st⟩,gen⟩,rev⟩,bind⟩,fresh⟩ := sync
    refine ⟨?_, ?_, x.record, by simp [ExecutionCommit.apply,ExecutionCommit.store], rev, bind, fresh⟩
    · unfold a; split
      · exact ⟨work,group,held,st,gen⟩
      simp [ExecutionCommit.updated, changeSlot, undo]
      exact ⟨work,group,held,st,gen⟩
    · unfold a; split <;> simp [ExecutionCommit.updated, changeSlot, undo, x.identity]

private theorem preserve_target {u : UnifiedState} {mt w w'} (x : RewriteWriteback u mt w w')
    (h : Aligned u) : OrdersAligned u.control u.startOrder mt := by
  intro id active
  obtain ⟨⟨a, mem, key, own⟩, recd⟩ := h id active
  refine ⟨?_, recd⟩
  have hs := x.service
  have change := x.changed
  generalize he : u.multiTakeover = s at hs change mem
  cases hs <;> try exact ⟨a,mem,key,own⟩
  all_goals try exact (change.elim (fun h => h rfl) (fun h => h rfl)).elim
  refine ⟨_, List.mem_map_of_mem mem, ?_, ?_⟩
  · split <;> exact key
  · split <;> exact {own with}

theorem orders_aligned_step {cfg : UnifiedConfig} {u v : UnifiedState}
    (step : UnifiedStep cfg u v) (h : Aligned u) : Aligned v := by
  cases step with
  | orderTxn _ x => exact preserve_order_txn x h
  | executeTaskWrite _ x => exact preserve_execution x h
  | stepTargetCommit _ _ x => exact preserve_target (u := u) x h
  | stepMultiTakeover _ _ _ _ _ stable => exact stable h
  | stepControl change => cases change <;> exact h
  | stepLinkedOrder id other _ _ frame =>
    refine local_keep (u := u) h rfl rfl ?_
    intro j
    by_cases eq : j = id
    · subst j; simpa [taskOrder, putOrder, other] using frame
    exact .inr (by simp [taskOrder, putOrder, eq])
  | stepStartOrder _ _ frame =>
    refine local_keep (u := u) h rfl rfl ?_
    intro j
    by_cases eq : j = u.control.orderTask
    · simpa [taskOrder, eq, OrderWritable] using frame
    exact .inr (by simp [taskOrder, eq])
  | reorder id ok =>
    intro j
    have read := read_written_order u.control u.startOrder id j (retryState (taskOrder u.control u.startOrder id))
    dsimp only [restartOrder]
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
  | @stepDetach _ _ m _ i _ _ _ slot _ free =>
    intro id active
    obtain ⟨⟨b,mem,key,own⟩,recd⟩ := h id active
    refine ⟨⟨b, ?_, key, own⟩, recd⟩
    have ne : b ≠ m := by intro e; subst b; have := own.working; have := free.2; omega
    obtain ⟨j,hj,rfl⟩ := List.mem_iff_getElem.mp mem
    have diff : j ≠ i := by intro eq; subst j; rw [List.getElem?_eq_getElem hj] at slot; exact ne (Option.some.inj slot)
    change _ ∈ u.multiTakeover.members.eraseIdx i
    by_cases lt : j < i
    · exact List.mem_of_getElem? (i := j) (by simp [List.getElem?_eraseIdx, lt, hj])
    exact List.mem_of_getElem? (i := j-1) (by
      rw [List.getElem?_eraseIdx]; split <;> first | omega | rw [show j-1+1=j by omega, List.getElem?_eq_getElem hj])
  | _ => exact h

theorem orders_aligned_follow {cfg : UnifiedConfig} {u v : UnifiedState}
    (path : WorkflowProgress.Path (UnifiedStep cfg) u v) (h : Aligned u) : Aligned v := by
  induction path with
  | nil => exact h
  | cons e _ ih => exact ih (orders_aligned_step e h)

end KanderFormal.Proofs.UnifiedWorkflow

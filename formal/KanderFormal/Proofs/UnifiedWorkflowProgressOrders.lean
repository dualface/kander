import KanderFormal.Proofs.UnifiedWorkflowProgressLifts

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal StartOrderWorkerProgress

def OrderDrained (a b : JointState) : Prop :=
  if a.ord.st = 0 then b = a else
  (b.ord.st = 3 ∨ b.ord.st = 4 ∨ b.ord.st = 5 ∨ b.ord.st = 6) ∧ b.workerPendingOutcome = false

def orderAt (u : UnifiedState) (id : Nat) := taskOrder u.control u.startOrder id

def AllOrdersDrained (u v : UnifiedState) : Prop :=
  v.control.orderTask = u.control.orderTask ∧
  ∀ id, OrderDrained (orderAt u id) (orderAt v id)

def FiniteOrders (c : ControlPlaneState) : Prop :=
  ∃ keys : List Nat, ∀ id, (c.otherOrders id).ord.st ≠ 0 → id ∈ keys

theorem FiniteOrders.empty {c : ControlPlaneState}
    (h : ∀ id, c.otherOrders id = initJoint) : FiniteOrders c :=
  ⟨[], fun id ne => (ne (by rw [h]; rfl)).elim⟩

theorem FiniteOrders.write {c : ControlPlaneState}
    (h : FiniteOrders c) (id : Nat) (next : JointState) :
    FiniteOrders (putOrder c id next) := by
  obtain ⟨keys, cover⟩ := h
  refine ⟨id :: keys, ?_⟩
  intro key active
  by_cases e : key = id
  · exact List.mem_cons.mpr (.inl e)
  exact List.mem_cons.mpr (.inr (cover key (by simpa [putOrder, e] using active)))

theorem FiniteOrders.follow {cfg : UnifiedConfig} {u v : UnifiedState}
    (path : WorkflowProgress.Path (UnifiedStep cfg) u v) (h : FiniteOrders u.control) :
    FiniteOrders v.control := by
  induction path with
  | nil => exact h
  | cons e _ ih =>
    apply ih
    cases e with
    | preemptClaimOrder x => exact h.write x.write.m.taskID x.nextOrder
    | handoffCommit x => exact h.write x.write.m.taskID x.nextOrder
    | handoffOrderCreate x => exact h.write x.taskID x.nextOrder
    | handoffOrderRelease x => exact h.write x.taskID x.nextOrder
    | handoffClaimOrder x => exact h.write x.taskID x.nextOrder
    | orderTxn id x => exact h.write id x.next
    | reorder id _ => exact h.write id _
    | stepLinkedOrder id _ step =>
      unfold FiniteOrders
      rw [maybeBumpOrderSeq_otherOrders]
      exact h.write id _
    | stepStartOrder =>
      unfold FiniteOrders
      rw [maybeBumpOrderSeq_otherOrders]
      exact h
    | executeTaskWrite r x => exact h.write r.taskID x.order.next
    | stepControl change => cases change <;> exact h
    | _ => exact h

theorem lift_linked_order_path {cfg : UnifiedConfig} {u : UnifiedState} {id : Nat} {t : JointState}
    (ready : WritesReady u.control) (done : ∃ gs, TaskBoard.outcomes u.board = some gs)
    (other : id ≠ u.control.orderTask)
    (p : Path (LocalOrderStep cfg) (u.control.otherOrders id) t) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with control := putOrder u.control id t } := by
  generalize hS : u.control.otherOrders id = s at p
  induction p generalizing u with
  | nil =>
    subst hS
    have same : (putOrder u.control id (u.control.otherOrders id)).otherOrders = u.control.otherOrders := by
      funext key; by_cases h : key = id <;> simp [putOrder, h]
    change WorkflowProgress.Path _ _ { u with control := { u.control with otherOrders := (putOrder _ _ _).otherOrders } }
    rw [same]; exact .nil _
  | @cons a b c step rest ih =>
    subst hS
    obtain ⟨gs, hgs⟩ := done
    let v := {u with control := putOrder u.control id b}
    have hNoop : maybeBumpOrderSeq (putOrder u.control id b) id (u.control.otherOrders id) b =
        putOrder u.control id b :=
      maybeBumpOrderSeq_noop _ _ step.2.2
    have edge : UnifiedStep cfg u v := by
      have hs := UnifiedStep.stepLinkedOrder (cfg := cfg) (u := u) id other step.1 (.terminal ⟨gs, hgs⟩) step.2.1
        (fun h0 h1 => (step.2.2 h0 h1).elim)
        (fun _ ⟨_, m, hm, _, hcol⟩ => outcomes_no_todo hgs hm hcol) ready
      rwa [hNoop] at hs
    have tail := ih (u := v) ready ⟨gs, hgs⟩ other (by simp [v, putOrder, other])
    have same : (putOrder v.control id c).otherOrders = (putOrder u.control id c).otherOrders := by
      funext key; by_cases h : key = id <;> simp [v, putOrder, h, other]
    change WorkflowProgress.Path _ v { u with control := {u.control with
      otherOrders := (putOrder v.control id c).otherOrders} } at tail
    rw [same] at tail
    exact .cons edge tail

theorem drain_unbound {cfg : UnifiedConfig} {s : JointState}
    (valid : JointInv cfg.startOrderParams s) (idle : ¬ OpenBinding s) :
    ∃ t, Path (LocalOrderStep cfg) s t ∧ OrderDrained s t := by
  by_cases empty : s.ord.st = 0
  · exact ⟨s, .nil _, by simp [OrderDrained, empty]⟩
  obtain ⟨hc, prop⟩ := StartOrder.reachable_inv valid.ordReach
  obtain ⟨o, enc, st, _⟩ := StartOrder.shape hc
  obtain rfl := StartOrder.enc_inj enc
  have clear : ∀ a : JointState, (a.ord.st = 3 ∨ a.ord.st = 4 ∨ a.ord.st = 5 ∨ a.ord.st = 6) →
      ∃ t, Path (LocalOrderStep cfg) a t ∧ OrderDrained s t := by
    intro a term
    exact ⟨_, .cons ⟨.workerForgetFinished term, .inr ⟨rfl,rfl,rfl⟩, fun h0 => by omega⟩ (.nil _),
      by rw [OrderDrained, ite_eq_right empty]; exact ⟨term, rfl⟩⟩
  by_cases live : s.ord.st = 1 ∨ s.ord.st = 2
  · have unbound : s.ord.bgen = 0 := by
      rcases live with one | two
      · exact (prop _ rfl).pendingUnbound one
      exact Classical.byContradiction (fun ne => idle ⟨two,ne⟩)
    let a := {s with ord := {s.ord with st := 5}}
    have cancel : JointStep cfg.startOrderParams cfg.startOrderAuth s a :=
      .cancelOrder (by rw [StartOrder.step_cancel]; simp [unbound,live])
    obtain ⟨t,p,h⟩ := clear a (.inr (.inr (.inl rfl)))
    exact ⟨t, .cons ⟨cancel, .inl ⟨unbound,unbound,rfl,rfl⟩, fun h0 => by omega⟩ p, h⟩
  exact clear s (by omega)

private theorem drainKeys {cfg : UnifiedConfig} (u : UnifiedState)
    (ready : WritesReady u.control) (done : ∃ gs, TaskBoard.outcomes u.board = some gs)
    (valid : ∀ id, JointInv cfg.startOrderParams (u.control.otherOrders id)) (idle : ∀ id, id ≠ u.control.orderTask → ¬ OpenBinding (u.control.otherOrders id)) (keys : List Nat) :
    ∃ c, WorkflowProgress.Path (UnifiedStep cfg) u {u with control := c} ∧
      c.requestTask = u.control.requestTask ∧ c.otherRequests = u.control.otherRequests ∧
      c.orderTask = u.control.orderTask ∧ WritesReady c ∧
      (∀ id ∈ keys, id ≠ u.control.orderTask →
        OrderDrained (u.control.otherOrders id) (c.otherOrders id)) ∧
      ∀ id ∉ keys, c.otherOrders id = u.control.otherOrders id := by
  induction keys with
  | nil => exact ⟨_, .nil _, rfl, rfl, rfl, ready, by simp, fun _ _ => rfl⟩
  | cons id keys ih =>
    obtain ⟨c, path, keyEq, rowsEq, focus, live, settled, untouched⟩ := ih
    by_cases skip : id ∈ keys ∨ id = u.control.orderTask ∨ (u.control.otherOrders id).ord.st = 0
    · refine ⟨c, path, keyEq, rowsEq, focus, live, ?_, fun key h => untouched key (fun m => h (List.mem_cons_of_mem _ m))⟩
      intro key mem other
      rcases List.mem_cons.mp mem with rfl | old
      · by_cases prior : key ∈ keys
        · exact settled key prior other
        have absent := (skip.resolve_left prior).resolve_left other
        simpa [OrderDrained, absent] using untouched key prior
      exact settled key old other
    have fresh : id ∉ keys := fun h => skip (.inl h)
    have other : id ≠ u.control.orderTask := fun h => skip (.inr (.inl h))
    have created : (u.control.otherOrders id).ord.st ≠ 0 := fun h => skip (.inr (.inr h))
    obtain ⟨t, steps, terminal⟩ :=
      drain_unbound (cfg := cfg) (valid id) (idle id other)
    have linked : id ≠ c.orderTask := focus.symm ▸ other
    have update := lift_linked_order_path (cfg := cfg) (u := {u with control := c})
      (t := t) live done linked (by rw [untouched id fresh]; exact steps)
    refine ⟨putOrder c id t, path.append update, keyEq, rowsEq, focus, live, ?_, ?_⟩
    · intro key mem diff
      rcases List.mem_cons.mp mem with eq | old
      · subst key
        simpa [putOrder, linked] using terminal
      have ne : key ≠ id := fun eq => fresh (eq ▸ old)
      simpa [putOrder, ne] using settled key old diff
    · intro key mem
      have ne : key ≠ id := fun eq => mem (List.mem_cons.mpr (.inl eq))
      simpa [putOrder, ne] using
        untouched key (fun m => mem (List.mem_cons_of_mem _ m))

theorem drain_linked_orders {cfg : UnifiedConfig} (u : UnifiedState) (finite : FiniteOrders u.control)
    (ready : WritesReady u.control) (done : ∃ gs, TaskBoard.outcomes u.board = some gs)
    (valid : ∀ id, JointInv cfg.startOrderParams (u.control.otherOrders id)) (idle : ∀ id, id ≠ u.control.orderTask → ¬ OpenBinding (u.control.otherOrders id)) :
    ∃ c, WorkflowProgress.Path (UnifiedStep cfg) u {u with control := c} ∧
      c.requestTask = u.control.requestTask ∧ c.otherRequests = u.control.otherRequests ∧
      c.orderTask = u.control.orderTask ∧ WritesReady c ∧
      ∀ id, id ≠ u.control.orderTask →
        OrderDrained (u.control.otherOrders id) (c.otherOrders id) := by
  obtain ⟨keys, cover⟩ := finite
  obtain ⟨c, path, keyEq, rowsEq, focus, live, settled, untouched⟩ := drainKeys u ready done valid idle keys
  refine ⟨c, path, keyEq, rowsEq, focus, live, ?_⟩
  intro id other
  by_cases h : id ∈ keys
  · exact settled id h other
  have absent := Classical.byContradiction (mt (cover id) h)
  simpa [OrderDrained, absent] using untouched id h

end KanderFormal.Proofs.UnifiedWorkflow

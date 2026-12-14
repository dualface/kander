import KanderFormal.Proofs.UnifiedWorkflowProgressLifts

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal WorkerRequestProgress

/-- Absence is preserved. An existing protocol must reach a terminal state
and drain its outstanding local work. -/
def RequestDrained (a b : WorkerRequestProgress.JointState) : Prop :=
  if a.req.st = 0 then b = a else
  (b.req.st = 3 ∨ b.req.st = 4 ∨ b.req.st = 5) ∧
    b.typedSlot.war.attempt = 0 ∧ b.resultSlot.war.attempt = 0 ∧ b.rejSlot.war.attempt = 0

def RequestBudget (cfg : UnifiedConfig) (c : ControlPlaneState) :=
  ∀ id, id ≠ c.requestTask → (c.otherRequests id).req.st ≠ 0 → ExternalTCB cfg.wrRqP (c.otherRequests id).req.rev

def AllRequestsDrained (u v : UnifiedState) :=
  v.control.requestTask = u.control.requestTask ∧
  ∀ id, RequestDrained (requestAt u.control u.workerReq id) (requestAt v.control v.workerReq id)

theorem lift_other_request_path {cfg : UnifiedConfig} {u : UnifiedState} {id : RequestKey} {t : JointState}
    (ready : WritesReady u.control) (done : ∃ gs, MultiTakeoverModel.multiOutcomes u.multiTakeover = some gs)
    (other : id ≠ u.control.requestTask)
    (created : (u.control.otherRequests id).req.st ≠ 0)
    (p : Path (DrainStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP) (u.control.otherRequests id) t) :
    WorkflowProgress.Path (UnifiedStep cfg) u { u with control := putRequest u.control id t } := by
  generalize hS : u.control.otherRequests id = s at p
  induction p generalizing u with
  | nil =>
    subst hS
    have same : (putRequest u.control id (u.control.otherRequests id)).otherRequests = u.control.otherRequests := by
      funext key; by_cases h : key = id <;> simp [putRequest, h]
    change WorkflowProgress.Path _ _ { u with control := { u.control with otherRequests := (putRequest _ _ _).otherRequests } }
    rw [same]; exact .nil _
  | @cons a b c step rest ih =>
    subst hS
    let v := {u with control := putRequest u.control id b}
    have edge : UnifiedStep cfg u v := .stepOtherRequest id other step.1 (.localStep (.terminal done) (.inl created) step.2) ready
    have tail := ih (u := v) ready done other
      (by simpa [v, putRequest] using request_stays_created step.1 created) (by simp [v, putRequest])
    have same : (putRequest v.control id c).otherRequests = (putRequest u.control id c).otherRequests := by
      funext key; by_cases h : key = id <;> simp [v, putRequest, h]
    change WorkflowProgress.Path _ v { u with control := {u.control with
      otherRequests := (putRequest v.control id c).otherRequests} } at tail
    rw [same] at tail
    exact .cons edge tail

private theorem drainRequestKeys {cfg : UnifiedConfig} (u : UnifiedState)
    (ready : WritesReady u.control) (done : ∃ gs, MultiTakeoverModel.multiOutcomes u.multiTakeover = some gs)
    (valid : ∀ id, RequestPrefix cfg (u.control.otherRequests id)) (tcb : RequestBudget cfg u.control) (keys : List RequestKey) :
    ∃ c, WorkflowProgress.Path (UnifiedStep cfg) u {u with control := c} ∧
      c.orderTask = u.control.orderTask ∧ c.otherOrders = u.control.otherOrders ∧
      c.requestTask = u.control.requestTask ∧ WritesReady c ∧
      (∀ id ∈ keys, id ≠ u.control.requestTask →
        RequestDrained (u.control.otherRequests id) (c.otherRequests id)) ∧
      ∀ id ∉ keys, c.otherRequests id = u.control.otherRequests id := by
  induction keys with
  | nil => exact ⟨_, .nil _, rfl, rfl, rfl, ready, by simp, fun _ _ => rfl⟩
  | cons id keys ih =>
    obtain ⟨c, path, keyEq, rowsEq, focus, live, settled, untouched⟩ := ih
    by_cases skip : id ∈ keys ∨ id = u.control.requestTask ∨ (u.control.otherRequests id).req.st = 0
    · refine ⟨c, path, keyEq, rowsEq, focus, live, ?_, fun key h => untouched key (fun m => h (List.mem_cons_of_mem _ m))⟩
      intro key mem other
      rcases List.mem_cons.mp mem with rfl | old
      · by_cases prior : key ∈ keys
        · exact settled key prior other
        have absent := (skip.resolve_left prior).resolve_left other
        simpa [RequestDrained, absent] using untouched key prior
      exact settled key old other
    have fresh : id ∉ keys := fun h => skip (.inl h)
    have other : id ≠ u.control.requestTask := fun h => skip (.inr (.inl h))
    have created : (u.control.otherRequests id).req.st ≠ 0 := fun h => skip (.inr (.inr h))
    obtain ⟨t, steps, terminal, clear⟩ :=
      request_converges_without_handoff (tcb id other created) (valid id) created
    have linked : id ≠ c.requestTask := focus.symm ▸ other
    have update := lift_other_request_path (cfg := cfg) (u := {u with control := c})
      (t := t) live done linked (by rw [untouched id fresh]; exact created)
      (by rw [untouched id fresh]; exact steps)
    refine ⟨putRequest c id t, path.append update, keyEq, rowsEq, focus, live, ?_, ?_⟩
    · intro key mem diff
      rcases List.mem_cons.mp mem with eq | old
      · subst key
        simp only [putRequest, ↓reduceIte, RequestDrained,
          ite_eq_right created]
        exact ⟨terminal, clear⟩
      have ne : key ≠ id := fun eq => fresh (eq ▸ old)
      simpa [putRequest, ne] using settled key old diff
    · intro key mem
      have ne : key ≠ id := fun eq => mem (List.mem_cons.mpr (.inl eq))
      simpa [putRequest, ne] using
        untouched key (fun m => mem (List.mem_cons_of_mem _ m))

theorem drain_other_requests {cfg : UnifiedConfig} (u : UnifiedState) (finite : FiniteRequests u.control)
    (ready : WritesReady u.control) (done : ∃ gs, MultiTakeoverModel.multiOutcomes u.multiTakeover = some gs)
    (valid : ∀ id, RequestPrefix cfg (u.control.otherRequests id)) (tcb : RequestBudget cfg u.control) :
    ∃ c, WorkflowProgress.Path (UnifiedStep cfg) u {u with control := c} ∧
      c.orderTask = u.control.orderTask ∧ c.otherOrders = u.control.otherOrders ∧
      c.requestTask = u.control.requestTask ∧ WritesReady c ∧
      ∀ id, id ≠ u.control.requestTask →
        RequestDrained (u.control.otherRequests id) (c.otherRequests id) := by
  obtain ⟨keys, cover⟩ := finite
  obtain ⟨c, path, keyEq, rowsEq, focus, live, settled, untouched⟩ := drainRequestKeys u ready done valid tcb keys
  refine ⟨c, path, keyEq, rowsEq, focus, live, ?_⟩
  intro id other
  by_cases h : id ∈ keys
  · exact settled id h other
  have absent := Classical.byContradiction (mt (cover id) h)
  simpa [RequestDrained, absent] using untouched id h

end KanderFormal.Proofs.UnifiedWorkflow

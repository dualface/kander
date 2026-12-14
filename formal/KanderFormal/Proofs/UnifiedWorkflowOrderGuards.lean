import KanderFormal.Proofs.UnifiedWorkflowOrderRelease

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal StartOrderWorkerProgress

def SameOrderAuthority (s t : JointState) : Prop :=
  t.ord = s.ord ∧ t.claim = s.claim ∧ t.execRecord = s.execRecord

/-- A bound order can be settled by an execution write or by a checked
service release or takeover for its own task. This includes the terminal group phase. -/
theorem bound_change_requires_service {cfg : UnifiedConfig} {u v : UnifiedState} {id : Nat}
    (edge : UnifiedStep cfg u v) (active : OpenBinding (orderAt u id))
    (changed : ¬ SameOrderAuthority (orderAt u id) (orderAt v id)) :
    (∃ x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.multiTakeover u.control u.startOrder id,
      (x.kind = .release ∨ ∃ changes, x.kind = .takeover changes) ∧ StopVerified cfg x ∧ v = applyTxn u id x) ∨
    (∃ r : ExecutionRequest, r.taskID = id ∧
      ∃ x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth
          u.multiTakeover (orderAt u r.taskID) r,
        executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
          u.multiTakeover (orderAt u r.taskID) u.control r = some x ∧ v = x.apply u) := by
  have blocked : ∀ t, OrderFrame (orderAt u id) t →
      ¬ SameOrderAuthority (orderAt u id) t → False := by
    intro t frame diff
    rcases frame with h | h
    · exact active.2 h.1
    exact diff h
  cases edge with
  | orderTxn key x _ _ verified =>
    by_cases eq : id = key
    · subst key
      refine .inl ⟨x,?_,verified,rfl⟩
      have effect := x.effect
      generalize x.kind = kind at effect ⊢
      cases effect with
      | bind _ _ empty => exact (active.2 empty).elim
      | release => exact .inl rfl
      | takeover q => exact .inr ⟨q.changes,rfl⟩
    have same : orderAt (applyTxn u key x) id = orderAt u id :=
      (read_written_order u.control u.startOrder key id x.next).trans (ite_eq_right eq)
    rw [same] at changed
    exact (changed ⟨rfl,rfl,rfl⟩).elim
  | executeTaskWrite r x ok =>
    by_cases eq : id = r.taskID
    · exact .inr ⟨r,eq.symm,x,ok,rfl⟩
    have same : orderAt (x.apply u) id = orderAt u id :=
      (read_written_order u.control u.startOrder r.taskID id x.order.next).trans (ite_eq_right eq)
    rw [same] at changed
    exact (changed ⟨rfl,rfl,rfl⟩).elim
  | reorder key ok =>
    by_cases eq : id = key
    · subst key
      have h := ok.terminal
      have a := active.1
      unfold orderAt at a
      omega
    have same : orderAt (restartOrder u key) id = orderAt u id :=
      (read_written_order u.control u.startOrder key id _).trans (ite_eq_right eq)
    rw [same] at changed
    exact (changed ⟨rfl,rfl,rfl⟩).elim
  | stepLinkedOrder key other _ _ frame =>
    refine (blocked _ ?_ changed).elim
    by_cases eq : id = key
    · subst key; simpa [orderAt,taskOrder,putOrder,other] using frame
    exact .inr (by simp [orderAt,taskOrder,putOrder,eq])
  | stepStartOrder _ _ frame =>
    refine (blocked _ ?_ changed).elim
    by_cases eq : id = u.control.orderTask
    · simpa [orderAt,taskOrder,eq,OrderWritable] using frame
    exact .inr (by simp [orderAt,taskOrder,eq])
  | stepControl change => cases change <;> exact (changed ⟨rfl,rfl,rfl⟩).elim
  | _ => exact (changed ⟨rfl,rfl,rfl⟩).elim

theorem verified_release_evidence {cfg : UnifiedConfig} {lp pm auth mt c f id}
    (x : OrderTxn lp pm auth mt c f id) (release : x.kind = .release)
    (verified : StopVerified cfg x) :
    ∃ prior ticket, c.execution id = some prior ∧ prior.released = none ∧
      x.record = {prior with released := some ticket} ∧
      ticket.Valid id x.before.claim.gen x.before.cardRev ∧
      cfg.stopVerified id x.before.claim.gen x.before.cardRev prior.ledger ticket := by
  obtain ⟨ticket,stored,ok⟩ := verified release
  have effect := x.effect
  rw [release] at effect
  cases effect with
  | release t valid _ _ _ _ _ _ prior found _ _ fresh write =>
    rw [write] at stored ok
    cases stored
    exact ⟨prior,ticket,found,fresh,write,valid,ok⟩

end KanderFormal.Proofs.UnifiedWorkflow

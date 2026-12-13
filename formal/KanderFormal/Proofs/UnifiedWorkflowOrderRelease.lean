import KanderFormal.Proofs.UnifiedWorkflowProgressOrders

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal MultiTakeoverModel MultiTakeoverProgress StartOrderWorkerProgress

/-- External stop evidence is required only for an outstanding binding and
is verified against the current task, holder, revision and execution ledger. -/
def StopInputs (cfg : UnifiedConfig) (u : UnifiedState) :=
  ∀ id, OpenBinding (orderAt u id) →
    ∀ m ∈ u.multiTakeover.members, m.taskID = id →
    ∀ prior, u.control.execution id = some prior →
    ∃ ticket : StopTicket, ticket.Valid id m.claim.gen m.cardRev ∧
      cfg.stopVerified id m.claim.gen m.cardRev prior.ledger ticket

def stoppedMember (m : MemberSlot) :=
  {m with claim := ⟨true,3,m.claim.gen,false⟩}

private theorem claim_eq {a b : ServerClaim.Cl}
    (ha : a.held = true) (hb : b.held = true) (sa : a.st = 2) (sb : b.st = 2)
    (gen : a.gen = b.gen) : a = {b with live := a.live} := by
  cases a; cases b; simp_all

theorem release_bound {cfg : UnifiedConfig} {u : UnifiedState} {id : Nat}
    (inv : UnifiedInv cfg u) (aligned : Aligned u) (stops : StopInputs cfg u)
    (active : OpenBinding (orderAt u id)) :
    ∃ x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.multiTakeover u.control u.startOrder id,
      x.kind = .release ∧ StopVerified cfg x ∧ x.next.ord.st = 4 ∧
      x.before.card.col = 2 ∧ x.after = stoppedMember x.before ∧
      x.next.execRecord = .ended ∧ x.record.released.isSome = true := by
  let s := taskOrder u.control u.startOrder id
  change OpenBinding s at active
  obtain ⟨⟨m,mem,key,own⟩,prior,found,gen,bound,fresh⟩ := aligned id active
  obtain ⟨ticket,ok,verified⟩ := stops id active m mem key prior found
  have valid : JointInv cfg.startOrderParams s := by
    unfold s taskOrder; split; exact inv.startOrderInv; exact inv.linkedInv _
  obtain ⟨st,eq,held⟩ := valid.acceptedBoundActive active.1 active.2
  obtain ⟨o, enc, _, room⟩ := StartOrder.shape (StartOrder.reachable_inv valid.ordReach).1
  obtain rfl := StartOrder.enc_inj enc
  have cap : m.claim.gen ≤ u.multiTakeover.bounds.claimParams "maxGen" :=
    (inv.multiInv.membersValid m mem).claimGenBound
  obtain ⟨i,hi,hi'⟩ := List.mem_iff_getElem.mp mem
  have slot : u.multiTakeover.members[i]? = some m :=
    (List.getElem?_eq_getElem hi).trans (congrArg some hi')
  let next := {s with claim := ⟨true,3,s.claim.gen,false⟩, ord := ⟨4,s.ord.bgen⟩, execRecord := .ended}
  let x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      u.multiTakeover u.control u.startOrder id := {
    kind := .release
    index := i
    before := m
    after := stoppedMember m
    next := next
    record := {prior with released := some ticket}
    slot := slot
    identity := key
    key := key
    notDone := by simp [stoppedMember, own.working]
    revision := rfl
    releaseGen := fun _ => rfl
    scope := .lapsed ⟨m,mem,key,own.group,claim_eq own.held held own.active st own.same⟩
    service := .releaseMember (m := m) m.claim.gen m.claim.gen slot
      (by rw [ServerClaim.step_release]; simp [ServerClaim.Holder,stoppedMember,own.active,own.held,cap])
    order := .supersedeByRelease (s := s) true rfl
      (by rw [ServerClaim.step_release]; simp [ServerClaim.Holder,st,held,eq,room])
      (by simp [StartOrder.step_supersede,active.1,active.2,eq,room])
    effect := .release ticket ok active own (by simp [stoppedMember,next,own.same,s])
      rfl rfl rfl prior found (gen.trans own.same.symm) bound fresh rfl }
  exact ⟨x,rfl,fun _ => ⟨ticket,rfl,verified⟩,rfl,own.working,rfl,rfl,rfl⟩

theorem release_budget {lp pm auth mt c f id} (x : OrderTxn lp pm auth mt c f id)
    (working : x.before.card.col = 2) (after : x.after = stoppedMember x.before)
    (budget : ProgressBudget mt) : ProgressBudget x.board := by
  have mem := List.mem_of_getElem? x.slot
  rcases budget with tcb | standing
  · refine .inl ⟨{ tcb.headroom with memberRoom := ?_ }, ?_⟩
    · intro m hm
      rcases mem_setSlot_iff hm with rfl | old
      · rw [after]; exact tcb.headroom.memberRoom x.before mem
      exact tcb.headroom.memberRoom _ old
    intro p hp m hm
    rcases mem_setSlot_iff hm with rfl | old
    · rw [after]; exact tcb.noCancelLanded p hp x.before mem
    exact tcb.noCancelLanded p hp m old
  have norm := standing.normalized _ mem
  cases g : x.before.goal <;> simp [SlotNormalized,g,working] at norm

theorem stops_after_release {cfg id lp pm auth} {u : UnifiedState}
    (x : OrderTxn lp pm auth u.multiTakeover u.control u.startOrder id)
    (closed : x.next.ord.st = 4) (stops : StopInputs cfg u) : StopInputs cfg (applyTxn u id x) := by
  intro j active m mem key prior found
  have read : orderAt (applyTxn u id x) j = if j = id then x.next else orderAt u j :=
    read_written_order u.control u.startOrder id j x.next
  rw [read] at active
  split at active
  · have := active.1; omega
  rename_i other
  rcases mem_setSlot_iff mem with rfl | old
  · exact (other (key.symm.trans x.key)).elim
  exact stops j active m old key prior (by simpa [applyTxn,OrderTxn.store,other] using found)

end KanderFormal.Proofs.UnifiedWorkflow

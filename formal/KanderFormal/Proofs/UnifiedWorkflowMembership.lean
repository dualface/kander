import KanderFormal.Proofs.UnifiedWorkflowModel

/-! Conservation of membership. Every administrative deletion transfers exactly
one card to standalone storage. All other writes preserve group intent. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open MultiTakeoverModel MultiTakeoverProgress WorkflowProgress

private theorem service_preserves_mirror {s t : MultiState} (h : MultiTakeoverStep s t) :
    t.mirror = s.mirror := by cases h <;> rfl

/-- No other workflow operation can publish a new coordinator mirror. -/
theorem mirror_change_checked {cfg : UnifiedConfig} {u v : UnifiedState}
    (step : UnifiedStep cfg u v) (change : v.multiTakeover.mirror ≠ u.multiTakeover.mirror) :
    ∃ q next, CheckedReconcile cfg.control.checkpointParams u.multiTakeover u.roster u.control q next ∧
      v.multiTakeover = reconcileResult u.multiTakeover u.roster q next ∧
      (checkpointOf v.multiTakeover v.roster).rev = (checkpointOf u.multiTakeover u.roster).rev + 1 := by
  cases step with
  | reconcile q next checked =>
    refine ⟨q, next, checked, rfl, ?_⟩
    cases eq : changedMirrors u.multiTakeover q next
    · exact (change (by simp [reconcileResult, eq])).elim
    · simp [reconcileResult, checkpointOf, checkpointExtra, eq, Nat.add_right_comm, Nat.add_assoc]; omega
  | stepMultiTakeover _ _ h => exact (change (service_preserves_mirror h)).elim
  | stepTargetCommit _ _ write => exact (change (service_preserves_mirror write.service)).elim
  | executeTaskWrite => unfold ExecutionCommit.apply at change; split at change <;> exact (change rfl).elim
  | _ => exact (change rfl).elim

/-- A valid member read may block on revision regression or failed delivery
evidence. A kernel acceptance of the bare block event supplies neither. -/
theorem block_requires_evidence {p : Params} {mt : MultiState} {r c q next}
    (h : CheckedReconcile p mt r c q next) {m : MemberSlot}
    (member : m ∈ mt.members) (active : m.inGroup = true)
    (fits : CoordinatorMember.Fits p (mt.mirror.entries m.taskID))
    (blocked : (next m.taskID).blocked = true) :
    m.cardRev < (mt.mirror.entries m.taskID).rev ∨
      deliveryAllowed c m q = false := by
  by_cases backwards : m.cardRev < (mt.mirror.entries m.taskID).rev
  · exact .inl backwards
  cases ok : deliveryAllowed c m q
  · exact .inr rfl
  have good := CoordinatorMember.accept_clears_block (y := next m.taskID)
    fits (h.verified m member active) rfl
  apply False.elim
  apply (show true ≠ false from by decide)
  refine blocked.symm.trans (good ?_)
  unfold memberDecision
  simp only [backwards, ok, ite_true, ite_false]
  split
  · exact .inr (.inl ⟨_,_,_,rfl⟩)
  split
  · exact .inr (.inr ⟨_,_,_,_,_,_,_,_,rfl⟩)
  · exact .inl ⟨_,_,_,_,_,_,_,rfl⟩

theorem mirror_epoch_not_ahead {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : Path (UnifiedStep cfg) u v) (inv : UnifiedInv cfg u)
    (initial : u.multiTakeover.mirror.epoch ≤ u.multiTakeover.coord.gen) :
    v.multiTakeover.mirror.epoch ≤ v.multiTakeover.coord.gen := by
  induction p with
  | nil => exact initial
  | @cons a b _ h _ ih =>
    have facts := unified_safety_invariants (.cons h (.nil _)) inv
    apply ih facts.1
    by_cases eq : b.multiTakeover.mirror = a.multiTakeover.mirror
    · rw [eq]; exact Nat.le_trans initial facts.2.2.2.1
    obtain ⟨q, next, _, result, _⟩ := mirror_change_checked h eq
    rw [result]
    unfold reconcileResult
    split <;> first | exact initial | exact Nat.le_refl _

def groupIDs (u : UnifiedState) := u.multiTakeover.members.map MemberSlot.taskID

private theorem single_membership {cfg : UnifiedConfig} {u v : UnifiedState}
    (h : UnifiedStep cfg u v) : (groupIDs v).Sublist (groupIDs u) ∧
    (groupIDs v).length + detachedCount v = (groupIDs u).length + detachedCount u := by
  cases h with
  | orderTxn _ x =>
    have e := (multi_takeover_step_preserves_intent x.service).2.1
    exact ⟨by unfold groupIDs; exact e ▸ List.Sublist.refl _, by
      unfold groupIDs; dsimp only [applyTxn, OrderTxn.board] at *; rw [← e]; rfl⟩
  | executeTaskWrite r x =>
    have id : x.updated.taskID = x.member.taskID := by
      unfold ExecutionCommit.updated changeSlot; split <;> rfl
    have e := setSlot_map_eq _ _ _ x.updated MemberSlot.taskID x.slot id
    unfold ExecutionCommit.apply
    split <;> simp only [groupIDs, detachedCount, ExecutionCommit.board, setSlot, e] <;> exact ⟨.refl _, trivial⟩
  | stepTargetCommit _ _ write =>
    have e := (multi_takeover_step_preserves_intent write.service).2.1
    simp only [groupIDs, detachedCount, e]
    exact ⟨.refl _, trivial⟩
  | stepMultiTakeover _ _ hs =>
    have e := (multi_takeover_step_preserves_intent hs).2.1
    simp only [groupIDs, detachedCount, e]
    exact ⟨.refl _, trivial⟩
  | attestDelivery a m _ valid =>
    have e := setSlot_map_eq _ _ m { m with delivery := a.result m } MemberSlot.taskID valid.slot rfl
    simp only [groupIDs, detachedCount, Attestation.apply, setSlot, e]
    exact ⟨.refl _, trivial⟩
  | stepRoster current _ _ kept =>
    refine ⟨.refl _, ?_⟩
    rw [current.count]; simp [detachedCount, groupIDs, kept]
  | stepDetach i current _ _ slot removed =>
    refine ⟨(u.multiTakeover.members.eraseIdx_sublist i).map _, ?_⟩
    have lt := (List.getElem?_eq_some_iff.mp slot).1
    rw [current.count]
    simp [groupIDs, withoutPeer, detachGroup, detachedCount, List.length_eraseIdx, lt, removed]
    omega
  | stepDetached _ current op =>
    refine ⟨.refl _, ?_⟩
    cases op <;> simp [groupIDs, detachedCount, current]
  | _ => exact ⟨.refl _, rfl⟩

theorem membership_conservation {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : Path (UnifiedStep cfg) u v) :
    (groupIDs v).Sublist (groupIDs u) ∧
    (groupIDs v).length + detachedCount v = (groupIDs u).length + detachedCount u := by
  induction p with
  | nil => exact ⟨.refl _, rfl⟩
  | cons hs _ ih =>
    have one := single_membership hs
    exact ⟨ih.1.trans one.1, ih.2.trans one.2⟩

theorem no_detach_preserves_intent {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : Path (UnifiedStep cfg) u v) (inv : UnifiedInv cfg u)
    (same : detachedCount u = detachedCount v) :
    groupIDs v = groupIDs u ∧ MultiTakeoverModel.goals v.multiTakeover = MultiTakeoverModel.goals u.multiTakeover ∧
    v.residual.slots.map ResidualProgress.MemberSlot.goal = u.residual.slots.map ResidualProgress.MemberSlot.goal := by
  obtain ⟨sub, n⟩ := membership_conservation p
  obtain ⟨inv', g, _⟩ := unified_safety_invariants p inv
  rw [same] at n
  have len := Nat.add_right_cancel n
  have eq := g.eq_of_length (by simpa [groupIDs, MultiTakeoverModel.goals] using len)
  exact ⟨sub.eq_of_length len, eq, inv'.goalsSyncResidual.trans (eq.trans inv.goalsSyncResidual.symm)⟩

/-- All group claim, delivery, reservation and completion transitions require
a member lookup. Removal persists through any later sequence of transitions. -/
theorem absent_peer_stays_out {cfg : UnifiedConfig} {u v : UnifiedState} {id : Nat}
    (p : Path (UnifiedStep cfg) u v) (absent : id ∉ groupIDs u) :
    (∀ (i : Nat) (m : MemberSlot), v.multiTakeover.members[i]? = some m → m.taskID ≠ id) ∧
    (∀ a : Attestation, a.taskID = id → ∀ m, ¬ a.Valid v.multiTakeover m) ∧
    rosterMemberMap v.multiTakeover.members id = none ∧
    (∀ gen, (id, gen) ∉ rosterPairs v.multiTakeover.members) := by
  have out : id ∉ groupIDs v := fun h => absent ((membership_conservation p).1.subset h)
  have missing : ∀ m ∈ v.multiTakeover.members, m.taskID ≠ id :=
    fun m hm eq => out (List.mem_map.mpr ⟨m, hm, eq⟩)
  refine ⟨fun i m h => missing m (List.mem_of_getElem? h), ?_, ?_, ?_⟩
  · intro a eq m h
    exact missing m (List.mem_of_getElem? h.slot) (h.id.trans eq)
  · have none : v.multiTakeover.members.find? (fun m => m.taskID == id) = none := by
      rw [List.find?_eq_none]; simpa using missing
    simp [rosterMemberMap, none]
  · intro gen mem
    obtain ⟨m, hm, eq⟩ := List.mem_filterMap.mp mem
    split at eq
    · exact missing m hm (Prod.mk.inj (Option.some.inj eq)).1
    · cases eq

end KanderFormal.Proofs.UnifiedWorkflow

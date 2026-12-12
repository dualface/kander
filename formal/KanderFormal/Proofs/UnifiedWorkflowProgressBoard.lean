import KanderFormal.Proofs.UnifiedWorkflowProgressLifts

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal ResidualLedgerModel

structure LedgerRoom (r : ResidualProgress.UnifiedState) : Prop where
  seq : r.ledger.seq + (r.slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit
  next : ∀ sl ∈ r.slots, (cardOrInit r.ledger sl.taskID).next + sl.reviewDisps.length < uint64Limit
  recorded : ResidualProgress.DoneRecorded r

def AllRecorded (r : ResidualProgress.UnifiedState) : Prop :=
  ∀ sl ∈ r.slots, sl.goal = .deliver → ResidualProgress.Recorded r.ledger sl.taskID

open ResidualProgress in
theorem all_recorded_of_outcome {r : ResidualProgress.UnifiedState} (h : DoneRecorded r)
    {outs} (outcome : cardOutcomes r = some outs) : AllRecorded r := by
  unfold cardOutcomes at outcome
  split at outcome <;> try contradiction
  split at outcome <;> try contradiction
  intro sl hm hd
  obtain ⟨y, hy⟩ := mapM_some_mem outcome hm
  apply h sl hm
  simp only [hd] at hy
  split at hy
  · assumption
  · contradiction

open ResidualProgress in
theorem finish_recovered_board (r : ResidualProgress.UnifiedState) (h : ConsistentState r)
    (b : WorkflowProgress.Board)
    (hb : r.core = .singleBatch b ∨ r.core = .jointReview (.delivery b))
    (hNotIntake : ∀ xs, b ≠ .intake xs) (room : LedgerRoom r) :
    ∃ t, WorkflowProgress.Path NoHumanTriageStep (recoverHolders r) t ∧
      cardOutcomes t = some (t.slots.map expectedTerminalOfSlot) ∧ AllRecorded t := by
  let s := recoverHolders r
  have hc := recoverHolders_consistent r h
  have hrec : DoneRecorded s := by
    intro sl hm hd
    obtain ⟨x, hx, rfl⟩ := List.mem_map.mp hm
    unfold recoverHolder at hd ⊢
    split at hd <;> simp_all only [↓reduceIte] <;> exact room.recorded x hx hd
  have hh : ∀ sl ∈ s.slots, sl.goal = .deliver → sl.holderClaimed = true := by
    intro sl hm hd
    obtain ⟨x, hx, rfl⟩ := List.mem_map.mp hm
    simp [recoverHolder_goal] at hd
    simp [recoverHolder, hd]
  have hs : s.ledger.seq + (s.slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit := by
    have eq : ∀ x, (recoverHolder x).reviewDisps = x.reviewDisps := by
      intro x; unfold recoverHolder; split <;> rfl
    simpa only [s, recoverHolders, List.map_map, Function.comp_def, eq] using room.seq
  have hn : ∀ sl ∈ s.slots, (cardOrInit s.ledger sl.taskID).next + sl.reviewDisps.length < uint64Limit := by
    intro sl hm
    obtain ⟨x, hx, rfl⟩ := List.mem_map.mp hm
    unfold recoverHolder; split <;> exact room.next x hx
  obtain ⟨joint, core⟩ : ∃ joint : Bool,
      (if joint then FlowCore.jointReview (.delivery b) else .singleBatch b) = r.core := by
    rcases hb with hb | hb
    · exact ⟨false, hb.symm⟩
    · exact ⟨true, hb.symm⟩
  obtain ⟨t, pt, out⟩ := ResidualProgressSuffix.finish_board_from_consistent joint (recoveredOracle r) b
    s.slots s.ledger (by rw [core]; exact hc) hh
    (by rw [core]; exact recovered_slot_authorized r h b hb)
    (fun xs he => False.elim (hNotIntake xs he)) hs hn (fun xs he => False.elim (hNotIntake xs he))
  rw [core] at pt
  have path := recorded_no_triage pt
  have inv := ResidualProgressInvariant.consistent_path (noHuman_to_residualUnified path) hc
  have hg : t.slots.map MemberSlot.goal = s.slots.map MemberSlot.goal := by
    suffices ∀ {a b}, WorkflowProgress.Path ResidualProgress.UnifiedStep a b →
        b.slots.map MemberSlot.goal = a.slots.map MemberSlot.goal from this (noHuman_to_residualUnified path)
    intro a b p
    induction p with
    | nil => rfl
    | cons e _ ih =>
      obtain ⟨_, hk⟩ := e
      exact ih.trans (labeled_step_preserves_goals hk).2.1
  exact ⟨t, path, out.trans (congrArg some (ResidualProgressWrap.map_expectedTerminal_eq hg inv.2.2.2.1).symm),
    all_recorded_of_outcome (recorded_path_preserves pt hrec) out⟩

/-- The join used by all delivery phases. The path is split at confirmation,
so the first new member completion is strictly after the recorded suffix. -/
theorem complete_delivery {cfg : UnifiedConfig} {u : UnifiedState}
    {bounds : MultiTakeoverModel.MultiBounds} {gs : List WorkflowProgress.Goal} {startID : Nat}
    (ready : WritesReady u.control) (clr : u.reviewGateCleared = true)
    (noIssue : u.issueSys = none) (inv : UnifiedInv cfg u)
    (inside : InDeliveryCore u.residual.core)
    (legal : ∀ xs, u.residual.core ≠ .jointReview (.delivery (.intake xs)))
    (mt : WorkflowProgress.Path MultiTakeoverModel.MultiTakeoverStep
      (MultiTakeoverModel.initialState bounds (.deliver :: gs) startID) u.multiTakeover)
    (tcb : MultiTakeoverProgress.ProgressBudget u.multiTakeover) (room : LedgerRoom u.residual) :
    ∃ r t, WorkflowProgress.Path (UnifiedStep cfg) u { u with residual := r, multiTakeover := t } ∧
      unifiedOutcomes { u with residual := r, multiTakeover := t } = some (.deliver :: gs) := by
  obtain ⟨mid, t, first, slots, last, out, -⟩ :=
    MultiTakeoverProgress.multi_takeover_reachable_split_progress bounds (.deliver :: gs) startID mt tcb
  have confirmed := confirmed_before_finish (mt.append (MultiTakeoverProgress.before_path first)) slots
  let a := { u with multiTakeover := mid }
  have p1 : WorkflowProgress.Path (UnifiedStep cfg) u a :=
    lift_before_finish_path noIssue clr first ready
  let b := { a with residual := ResidualProgress.recoverHolders u.residual }
  have e : UnifiedStep cfg a b := .recoverHolders noIssue confirmed slots ready
  obtain ⟨board, hb, hi⟩ : ∃ board, (u.residual.core = .singleBatch board ∨
      u.residual.core = .jointReview (.delivery board)) ∧ ∀ xs, board ≠ .intake xs := by
    cases h : u.residual.core with
    | singleBatch x =>
      exact ⟨x, .inl rfl, fun xs he => by rw [h, he] at inside; cases inside⟩
    | jointReview j =>
      rw [h] at inside
      cases j with
      | delivery x => exact ⟨x, .inr rfl, fun xs he => legal xs (by rw [h, he])⟩
      | _ => cases inside
  obtain ⟨r, pr, hr, ha⟩ := finish_recovered_board _ inv.residualCons board hb hi room
  let c := { b with residual := r }
  have p2 : WorkflowProgress.Path (UnifiedStep cfg) b c :=
    lift_residual_path ready noIssue (fun _ => inside) confirmed pr
  have p3 : WorkflowProgress.Path (UnifiedStep cfg) c { c with multiTakeover := t } :=
    lift_multiTakeover_path noIssue clr last ready ha
      (unified_safety_invariants (p1.append (.cons e p2)) inv).1.idsSyncResidual
  have full := p1.append (.cons e (p2.append p3))
  have goal := (unified_safety_invariants full inv).1.goalsSyncResidual
  have ge : r.slots.map ResidualProgress.MemberSlot.goal = .deliver :: gs := by
    have ge := (MultiTakeoverProgress.multi_takeover_preserves_intent
      ((mt.append (MultiTakeoverProgress.before_path first)).append last)).1.symm
    exact goal.trans (ge.trans (by
      unfold MultiTakeoverModel.goals MultiTakeoverModel.initialState MultiTakeoverModel.initSlots
      rw [List.map_map]
      exact MultiTakeoverProgress.list_map_fst_zipIdx _ _))
  exact ⟨r, t, full, by simp [unifiedOutcomes, clr, out, hr, ge]⟩

end KanderFormal.Proofs.UnifiedWorkflow

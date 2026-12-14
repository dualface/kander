import KanderFormal.Proofs.ResidualProgress

namespace KanderFormal.Proofs.ResidualProgress

/-- Only an unfinished delivery may receive the exact prepared dispatch.
An expired or waiting slot must prepare the next round first. -/
def dispatchDue (core : FlowCore) (i : Nat) (sl : MemberSlot) : ExecAuth :=
  let dp := execDpOf core i sl
  if dp.bound && dp.ph == 1 then ⟨sl.execRound, sl.execEpoch⟩ else ⟨sl.execRound + 1, 1⟩

/-- Successful external receipt delivery, scoped to a matching pending slot.
This describes a cooperative continuation, not transport fairness. -/
def recoveredOracle (r : UnifiedState) : ExecAuthOracle :=
  fun id round epoch =>
    if r.slots.zipIdx.any fun (sl, i) =>
      sl.taskID == id && sl.goal == .deliver && !sl.doneCommitted &&
        dispatchDue r.core i sl == ⟨round, epoch⟩ then
      some ⟨id, ⟨round, epoch⟩, true, true⟩
    else none

/-- The cooperative caller cannot supply an unrelated task, a completed
or cancelled slot, or an epoch other than the one due. -/
theorem recovered_receipt_scoped (r : UnifiedState) (id : String) (round epoch : Nat)
    (cf : CallerExecFact) (h : recoveredOracle r id round epoch = some cf) :
    ∃ (i : Nat) (sl : MemberSlot), r.slots[i]? = some sl ∧ sl.taskID = id ∧ sl.goal = .deliver ∧
      sl.doneCommitted = false ∧ dispatchDue r.core i sl = ⟨round, epoch⟩ ∧
      cf = ⟨id, ⟨round, epoch⟩, true, true⟩ := by
  unfold recoveredOracle at h
  split at h
  · rename_i ok
    obtain ⟨⟨sl, i⟩, hm, hv⟩ := List.any_eq_true.mp ok
    simp [List.mem_zipIdx_iff_getElem?] at hm
    simp only [Bool.and_eq_true, beq_iff_eq, Bool.not_eq_true'] at hv
    exact ⟨i, sl, hm, hv.1.1.1, hv.1.1.2, hv.1.2, hv.2, (Option.some.inj h).symm⟩
  · contradiction

/-- Project the confirmed member's claim into its delivery slot. The accepted
dispatch reuses its round and epoch. An unbound caller presents zeroes.
A finished member retains historical claim evidence without a live credential.
Prepared and expired dispatches cannot write until Dispatch.exec accepts them. -/
def recoverHolder (sl : MemberSlot) : MemberSlot :=
  if sl.goal = .deliver then
    { sl with holderClaimed := true, execAuth :=
        if sl.doneCommitted then none
        else if sl.execBound then some ⟨sl.taskID, ⟨sl.execRound, sl.execEpoch⟩, true, true⟩
        else some ⟨sl.taskID, ⟨0, 0⟩, false, true⟩ }
  else sl

def recoverHolders (r : UnifiedState) : UnifiedState :=
  { r with slots := r.slots.map recoverHolder }

@[simp] theorem recoverHolder_goal (sl : MemberSlot) : (recoverHolder sl).goal = sl.goal := by
  unfold recoverHolder; split <;> rfl

theorem recoverHolders_goals (r : UnifiedState) :
    (recoverHolders r).slots.map MemberSlot.goal = r.slots.map MemberSlot.goal := by
  simp [recoverHolders, List.map_map, Function.comp_def]

theorem recoverHolders_consistent (r : UnifiedState) (h : ConsistentState r) :
    ConsistentState (recoverHolders r) := by
  have atSlot : ∀ (i : Nat) sl, (recoverHolders r).slots[i]? = some sl →
      ∃ x, r.slots[i]? = some x ∧ recoverHolder x = sl := by
    intro i sl hi
    simpa [recoverHolders] using hi
  refine ⟨(recoverHolders_goals r).trans h.goalsMatch, ?_, h.coherent, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · have hID : MemberSlot.taskID ∘ recoverHolder = MemberSlot.taskID := by
      funext x; unfold Function.comp recoverHolder; split <;> rfl
    simpa only [recoverHolders, List.map_map, hID] using h.idsUnique
  · intro i sl hi
    obtain ⟨x, hx, rfl⟩ := atSlot i sl hi
    unfold recoverHolder; split <;> exact h.slotCol i x hx
  · intro sl hsl
    obtain ⟨x, hx, rfl⟩ := List.mem_map.mp hsl
    unfold recoverHolder; split <;> exact h.cardValid x hx
  · intro i sl hi
    obtain ⟨x, hx, rfl⟩ := atSlot i sl hi
    unfold recoverHolder; split <;> exact h.doneSync i x hx
  · intro i sl hi
    obtain ⟨x, hx, rfl⟩ := atSlot i sl hi
    unfold recoverHolder; split <;> exact h.cancelSync i x hx
  · intro i sl hi
    obtain ⟨x, hx, rfl⟩ := atSlot i sl hi
    have he := h.execSync i x hx
    simp only [recoverHolders, wrapExecConsistent] at he ⊢
    unfold recoverHolder
    split <;> split <;> try split
    all_goals simp_all
  · intro i sl hi
    obtain ⟨x, hx, rfl⟩ := atSlot i sl hi
    unfold recoverHolder; split
    · intro hg
      obtain ⟨hd, -, hw, hp⟩ := h.grantSync i x hx hg
      exact ⟨hd, rfl, hw, hp⟩
    · exact h.grantSync i x hx

theorem recovered_slot_authorized (r : UnifiedState) (h : ConsistentState r)
    (b : WorkflowProgress.Board)
    (hb : r.core = .singleBatch b ∨ r.core = .jointReview (.delivery b))
    (i : Nat) (sl : MemberSlot) (hi : (recoverHolders r).slots[i]? = some sl)
    (hd : sl.goal = .deliver) : SlotExecAuthorized r.core i sl (recoveredOracle r) := by
  simp only [recoverHolders, List.getElem?_map, Option.map_eq_some_iff] at hi
  obtain ⟨x, hx, rfl⟩ := hi
  rw [recoverHolder_goal] at hd
  have he := h.execSync i x hx
  have hex : wrapExecConsistent (.singleBatch b) i x := by
    rcases hb with hb | hb <;> rw [hb] at he
    · exact he
    · cases b <;> exact he
  have hdone : x.doneCommitted = true ↔ memberColOfBoard b i = some .done := by
    have h0 := (h.doneSync i x hx).1
    rcases hb with hb | hb <;> rw [hb] at h0 <;> exact h0
  have hdp : execDpOf r.core i x = execDpOf (.singleBatch b) i x := by
    rcases hb with hb | hb <;> rw [hb] <;> cases b <;> rfl
  have prep (y : MemberSlot) (hy : y.taskID = x.taskID)
      (due : dispatchDue r.core i x = ⟨y.execRound, y.execEpoch⟩)
      (nd : x.doneCommitted ≠ true) : PreparedOrGrantAuthorized y .prepared (recoveredOracle r) := by
    left
    refine ⟨⟨y.taskID, ⟨y.execRound, y.execEpoch⟩, true, true⟩, ?_, rfl, rfl, rfl⟩
    unfold recoveredOracle
    rw [ite_eq_left]
    apply List.any_eq_true.mpr
    exact ⟨(x,i), by simpa [List.mem_zipIdx_iff_getElem?] using hx, by simp [hy, hd, due, nd]⟩
  suffices BoardExecAuthorized b i (recoverHolder x) (recoveredOracle r) by
    rcases hb with hb | hb <;> rw [hb] <;> assumption
  cases b with
  | wrap xs =>
    simp only [BoardExecAuthorized, wrapExecConsistent] at hex ⊢
    cases heq : xs[i]? with
    | none => trivial
    | some w =>
      cases w with
      | none => trivial
      | some a =>
        cases a <;> simp only [heq, memberColOfBoard, wrapToCol] at hex hdone
        all_goals simp at hdone
        all_goals first
          | trivial
          | (refine prep _ ?_ ?_ ?_)
          | (left; simp [recoverHolder, hd, hdone, hex.1, requireExecAuthor_iff, wrapDpOf, Dispatch.Fenced])
        all_goals try exact ⟨Nat.ne_of_gt hex.2.1, Nat.ne_of_gt hex.2.2⟩
        all_goals try simp only [dispatchDue, hdp]
        all_goals simp [hdone, execDpOf, heq, wrapDpOf, recoverHolder, hd, nextWrapSlot]
  | replacement =>
    simp only [BoardExecAuthorized]
    split
    · trivial
    · rename_i hn
      have nd : x.doneCommitted ≠ true := by
        rw [Ne, hdone]
        cases i with
        | zero => simp [memberColOfBoard]; simp at hn; simp [hn]
        | succ j =>
          cases j with
          | zero => simp at hn; simp [memberColOfBoard, hn]
          | succ k => cases k <;> simp [memberColOfBoard]
      simp only [wrapExecConsistent] at hex
      simp [recoverHolder, hd, nd, hex.1, requireExecAuthor_iff]
  | racing =>
    simp only [wrapExecConsistent] at hex
    have nd : x.doneCommitted ≠ true := by
      rw [Ne, hdone]; simp only [memberColOfBoard]; split <;> simp
    simp [BoardExecAuthorized, recoverHolder, hd, nd, hex.1, requireExecAuthor_iff]
  | _ =>
    refine prep _ ?_ ?_ ?_
    · simp [recoverHolder, hd, nextWrapSlot]
    · simp only [dispatchDue, hdp] <;> simp [execDpOf, nextWrapSlot, recoverHolder, hd]
    · rw [Ne, hdone]; simp only [memberColOfBoard]; split <;> try simp
      all_goals first | contradiction | (rename_i _ st _; cases st <;> simp [intakeToCol])

end KanderFormal.Proofs.ResidualProgress

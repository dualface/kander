import KanderFormal.Proofs.ResidualProgress

namespace KanderFormal.Proofs.ResidualProgress

/-- Successful delivery of the dispatch to the recovered holder, with a receipt
bound to this card and the exact round and epoch. Dispatch.exec still checks it. -/
def recoveredOracle : ExecAuthOracle :=
  fun id round epoch => some ⟨id, ⟨round, epoch⟩, true, true⟩

/-- Project the confirmed member's claim into its delivery slot. The accepted
dispatch reuses its round and epoch. An unbound caller presents zeroes. -/
def recoverHolder (sl : MemberSlot) : MemberSlot :=
  if sl.goal = .deliver then
    { sl with holderClaimed := true, execAuth :=
        if sl.execBound then recoveredOracle sl.taskID sl.execRound sl.execEpoch
        else recoveredOracle sl.taskID 0 0 }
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
    (i : Nat) (sl : MemberSlot) (hi : (recoverHolders r).slots[i]? = some sl)
    (hd : sl.goal = .deliver) : SlotExecAuthorized r.core i sl recoveredOracle := by
  simp only [recoverHolders, List.getElem?_map, Option.map_eq_some_iff] at hi
  obtain ⟨x, hx, rfl⟩ := hi
  rw [recoverHolder_goal] at hd
  have he := h.execSync i x hx
  have prep : ∀ y, PreparedOrGrantAuthorized y .prepared recoveredOracle :=
    fun y => .inl ⟨_, rfl, rfl, rfl, rfl⟩
  have board : ∀ b, (r.core = .singleBatch b ∨ r.core = .jointReview (.delivery b)) →
      BoardExecAuthorized b i (recoverHolder x) recoveredOracle := by
    intro b hb
    have hex : wrapExecConsistent (.singleBatch b) i x := by
      rcases hb with hb | hb <;> rw [hb] at he
      · exact he
      · cases b <;> exact he
    cases b with
    | wrap xs =>
      simp only [BoardExecAuthorized, wrapExecConsistent] at hex ⊢
      cases heq : xs[i]? with
      | none => trivial
      | some w =>
        cases w with
        | none => trivial
        | some a =>
          cases a <;> first | exact prep _ | trivial | skip
          simp only [heq] at hex
          left
          simp [recoverHolder, hd, hex.1, recoveredOracle, requireExecAuthor_iff, wrapDpOf, Dispatch.Fenced]
          exact ⟨Nat.ne_of_gt hex.2.1, Nat.ne_of_gt hex.2.2⟩
    | replacement | racing =>
      simp only [wrapExecConsistent] at hex
      simp [BoardExecAuthorized, recoverHolder, hd, hex.1, recoveredOracle, requireExecAuthor_iff]
    | _ => exact prep _
  cases hc : r.core with
  | singleBatch b => exact board b (.inl hc)
  | jointReview j =>
    cases j with
    | delivery b => exact board b (.inr hc)
    | _ => exact prep _

end KanderFormal.Proofs.ResidualProgress

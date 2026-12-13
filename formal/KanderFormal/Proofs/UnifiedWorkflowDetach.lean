import KanderFormal.Proofs.MultiTakeoverProgress
import KanderFormal.Proofs.UnifiedWorkflowCoupling
import KanderFormal.Proofs.ResidualProgressJoint

/-! Removing an unstarted peer shortens the actual ordered group, source rows
and residual slots together. Ledger cards remain addressable by task ID. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open MultiTakeoverModel MultiTakeoverProgress

theorem erase_map (f : α → β) (xs : List α) (i : Nat) :
    (xs.eraseIdx i).map f = (xs.map f).eraseIdx i := by
  simp [List.eraseIdx_eq_take_drop_succ, List.map_take, List.map_drop]

def detachGroup (mt : MultiState) (i : Nat) : MultiState :=
  { mt with members := mt.members.eraseIdx i }

theorem detachGroup_inv (mt : MultiState) (i : Nat) (inv : MultiInv mt) :
    MultiInv (detachGroup mt i) := by
  refine { inv with
    idsOrdered := List.Pairwise.sublist ((mt.members.eraseIdx_sublist i).map _) inv.idsOrdered
    membersValid := ?_ }
  intro m mem
  have h := inv.membersValid m ((mt.members.eraseIdx_sublist i).subset mem)
  exact { h with deliverProps := h.deliverProps }

open ResidualProgress

def detachReview (core : FlowCore) (w : ReviewBatchClosure.SealWindow) (i : Nat) : FlowCore :=
  match core with
  | .jointReview (.schedule p a b _ c d rows) =>
    .jointReview (.schedule p a b w c d (rows.eraseIdx i))
  | .jointReview (.rework p a b c d e f _ g h rows pending) =>
    .jointReview (.rework p a b c d e f w g h (rows.eraseIdx i) pending)
  | other => other

def detachResidual (s : ResidualProgress.UnifiedState) (w : ReviewBatchClosure.SealWindow) (i : Nat) :=
  { s with core := detachReview s.core w i, slots := s.slots.eraseIdx i }

def IsOpenPlan : FlowCore → Prop
  | .jointReview (.schedule ..) | .jointReview (.rework ..) => True
  | _ => False

private theorem erase_consistent (s : ResidualProgress.UnifiedState) (i : Nat) (next : FlowCore)
    (inv : ConsistentState s) (hg : next.goals = s.core.goals.eraseIdx i)
    (coh : coreCoherent next)
    (cols : ∀ j, memberColOfCore next j = memberColOfCore s.core (if j < i then j else j + 1))
    (exec : ∀ j sl, wrapExecConsistent s.core (if j < i then j else j + 1) sl → wrapExecConsistent next j sl)
    (grant : ∀ j, wrapGrantWindow s.core (if j < i then j else j + 1) → wrapGrantWindow next j) :
    ConsistentState ⟨next, s.slots.eraseIdx i, s.ledger⟩ := by
  have orig : ∀ j sl, (s.slots.eraseIdx i)[j]? = some sl →
      s.slots[if j < i then j else j + 1]? = some sl := by
    intro j sl h
    rw [List.getElem?_eraseIdx] at h
    split at h <;> rename_i cond <;> simpa [cond] using h
  refine ⟨by dsimp; rw [erase_map, inv.goalsMatch, hg],
    ((s.slots.eraseIdx_sublist i).map _).nodup inv.idsUnique, coh,
    fun j sl h => (inv.slotCol _ _ (orig j sl h)).trans (cols j).symm,
    fun sl mem => inv.cardValid sl ((s.slots.eraseIdx_sublist i).subset mem), ?_, ?_,
    fun j sl h => exec j sl (inv.execSync _ _ (orig j sl h)), ?_⟩
  · intro j sl h
    dsimp only; rw [cols]; exact inv.doneSync _ _ (orig j sl h)
  · intro j sl h
    dsimp only; rw [cols]; exact inv.cancelSync _ _ (orig j sl h)
  · intro j sl h ha
    obtain ⟨a,b,c,d⟩ := inv.grantSync _ _ (orig j sl h) ha
    exact ⟨a,b,grant j c,d⟩

theorem detachResidual_inv (s : ResidualProgress.UnifiedState) (w : ReviewBatchClosure.SealWindow)
    (i : Nat) (inv : ConsistentState s) (active : IsOpenPlan s.core) :
    ConsistentState (detachResidual s w i) := by
  apply erase_consistent s i (detachReview s.core w i) inv
  all_goals
    cases hs : s.core with
    | singleBatch => simp [IsOpenPlan, hs] at active
    | jointReview j =>
      cases j <;> simp [IsOpenPlan, hs] at active <;> first
        | exact trivial
        | exact fun _ _ h => h
        | exact fun _ h => h
        | exact erase_map _ _ _
        | intro j
          simp only [detachReview, memberColOfCore, JointReviewProgress.goals, erase_map, List.getElem?_eraseIdx]
          by_cases cond : j < i <;> simp [cond]

/-- Independent cards retain their own move and claim history. Neither
operation puts the task back in the group member array. -/
inductive DetachedStep (mt : MultiState) (r : PlanRoster) : Bool → PlanRoster → Prop where
  | move (i : Nat) (m : MultiTakeoverModel.MemberSlot) (d : CardLifecycle.Card)
      (get : r.detached[i]? = some m) (out : m.taskID ∉ mt.members.map MultiTakeoverModel.MemberSlot.taskID)
      (room : m.cardRev < revisionLimit)
      (old : m.card.col = 0)
      (move : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 1, boolV true]⟩ = some (CardLifecycle.enc d)) :
      DetachedStep mt r false { r with detached := r.detached.set i (detachedWrite m d) }
  | claim (i : Nat) (m : MultiTakeoverModel.MemberSlot) (d : CardLifecycle.Card) (cl : ServerClaim.Cl)
      (get : r.detached[i]? = some m) (out : m.taskID ∉ mt.members.map MultiTakeoverModel.MemberSlot.taskID)
      (room : m.cardRev < revisionLimit)
      (fresh : m.claim.gen = 0) (old : m.card.col = 1)
      (move : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc m.card)
        ⟨"move", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc d))
      (claim : step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
        ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc cl)) :
      DetachedStep mt r true { r with
        detached := r.detached.set i { detachedWrite m d with claim := cl } }

end KanderFormal.Proofs.UnifiedWorkflow

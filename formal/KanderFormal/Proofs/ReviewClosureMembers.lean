import KanderFormal.Proofs.ReviewBatchClosure

/-! Member completion after closing the plan. The board reads the same central
closures for each member. Assignment, role and recovery floors are specific
to that member. A recovery without a plan may require a conclusion for the
current cycle. A recovery bound to the plan may require a later batch. -/
namespace KanderFormal.Proofs.ReviewClosureMembers
open KanderFormal ReviewObligation ReviewBatchDispositions

/-- The task projection and the plan consult the same stored closure at each
batch position. The member's other fields come from its own snapshot. -/
def project (p : Plan) (st : St) := {st with
  count := p.count, closed := fun i => p.closed[i]? == some true}

/-- Assignment and role witnesses refer to actual positions in the plan. -/
def AssignedAt (count : Nat) (st : St) (floor : Nat) := ∃ i, floor ≤ i ∧ i < count ∧ st.has i = true

def ReviewedAt (count : Nat) (st : St) (floor r : Nat) (current : Bool) :=
  ∃ i, floor ≤ i ∧ i < count ∧ st.has i = true ∧ st.req i r = true ∧ (current = true → st.cur i r = true)

structure Evidence (count : Nat) (st : St) : Prop where
  planned : st.planned = true
  bound : st.bound = true
  active : st.done = false
  assigned : AssignedAt count st 0
  rebound : st.cycNeed = true → AssignedAt count st st.cycFrom
  dropped : ∀ r, r < 2 → st.dropRec r = true → ReviewedAt count st (st.dropFloor r) r false
  release : st.recKind ≠ 0 → (∀ r, r < 2 → recRoleIn {st with count := count} r = false) → st.recReleased = true
  recovery : ∀ r, r < 2 → recRoleIn {st with count := count} r = true →
    if st.recKind = 2 then ReviewedAt count st st.recFloor r false else ReviewedAt count st 0 r true

private theorem assigned_from {p : Plan} (w : AssignedAt p.count st lo) : anyFrom (project p st) lo st.has = true := by
  obtain ⟨i, lower, upper, yes⟩ := w
  exact List.any_eq_true.mpr ⟨i, mem_indexRange.mpr ⟨lower, upper⟩, yes⟩

private theorem has_review {p : Plan} (closed : ∀ i, i < p.count → st.has i = true → p.closed[i]? = some true)
    (w : ReviewedAt p.count st lo r false) : closedReq (project p st) lo r = true := by
  obtain ⟨i, lower, upper, member, req, _⟩ := w
  exact List.any_eq_true.mpr ⟨i, mem_indexRange.mpr ⟨lower, upper⟩, by simp [project, member, req, closed i upper member]⟩

private theorem has_current {p : Plan} (closed : ∀ i, i < p.count → st.has i = true → p.closed[i]? = some true)
    (w : ReviewedAt p.count st 0 r true) : closedCur (project p st) r = true := by
  obtain ⟨i, lower, upper, member, req, current⟩ := w
  exact List.any_eq_true.mpr ⟨i, mem_indexRange.mpr ⟨lower, upper⟩, by simp [project, member, req, closed i upper member, current rfl]⟩

theorem member_ready {p : Plan} (closed : ∀ i, i < p.count → st.has i = true → p.closed[i]? = some true) (w : Evidence p.count st) :
    doneReadyS 2 (project p st) = true := by
  let s := project p st
  have own : ownClosedS s = true := by
    suffices none : (indexRange 0 p.count).any (fun i => st.has i && !(s.closed i)) = false by
      exact congrArg Bool.not none
    apply Bool.eq_false_iff.mpr
    intro any
    obtain ⟨i, hi, bad⟩ := List.any_eq_true.mp any
    simp only [Bool.and_eq_true] at bad
    obtain ⟨has, openSlot⟩ := bad
    simp [s, project, closed i (mem_indexRange.mp hi).2 has] at openSlot
  have cycle : cycMissing s = false := by
    cases h : st.cycNeed
    · simp [cycMissing, s, project, h]
    · have after := assigned_from (w.rebound h)
      change (st.cycNeed && !anyFrom (project p st) st.cycFrom st.has) = false
      simp [after]
  have drops : noneOf 2 (dropOwedR s true) = true := by
    apply decide_eq_true
    intro r hr
    cases hd : st.dropRec r
    · simp [dropOwedR, s, project, hd]
    · have checked := has_review closed (w.dropped r hr hd)
      change (st.dropRec r && !closedReq (project p st) (st.dropFloor r) r) = false
      simp [checked]
  have recovery : recOwed 2 s = false := by
    by_cases noRecord : st.recKind = 0
    · simp [recOwed, s, project, noRecord]
    change (!decide (st.recKind = 0) && (if noneOf 2 (recRoleIn s) then !st.recReleased else
      !noneOf 2 (recMissing s))) = false
    cases empty : noneOf 2 (recRoleIn s)
    · have clear : noneOf 2 (recMissing s) = true := by
        apply decide_eq_true
        intro r hr
        cases due : recRoleIn s r
        · simp [recMissing, due]
        · have required := w.recovery r hr due
          have done : recReviewed s r = true := by
            change (if st.recKind = 2 then closedReq (project p st) st.recFloor r else closedCur (project p st) r) = true
            by_cases bound : st.recKind = 2
            · have pair : ReviewedAt p.count st st.recFloor r false := by simpa [bound] using required
              simpa only [bound, ite_true] using has_review closed pair
            · have pair : ReviewedAt p.count st 0 r true := by simpa [bound] using required
              simpa only [bound, ite_false] using has_current closed pair
          simp [recMissing, done]
      simp [clear]
    · have released := w.release noRecord (of_decide_eq_true empty)
      simp [released]
  change (s.planned && (s.bound && (!s.done && (assignedS s && (ownClosedS s &&
    (!cycMissing s && (!recOwed 2 s && noneOf 2 (dropOwedR s true)))))))) = true
  have assign : assignedS s = true := assigned_from w.assigned
  rw [own, cycle, drops, recovery, assign, show s.planned = true from w.planned,
    show s.bound = true from w.bound, show s.done = false from w.active]
  rfl

theorem projected_query (p : Plan) (st : St) (room : p.count < p.closed.length) :
    NormalGroup.roleReady (enc 2 p.closed.length (project p st)) = doneReadyS 2 (project p st) := by
  let params : Params := fun _ => p.closed.length
  have h := ev_doneReady (roles := Machines.ReviewObligation.productionRoles) (p := params)
    (st := project p st) (args := []) (bnd := []) (Nat.le_of_lt room)
  have slots : lookup "has" (enc 2 p.closed.length (project p st)) =
      some (.arr ((List.range p.closed.length).map (fun i => boolV (st.has i)))) := rfl
  simp only [NormalGroup.roleReady, slots, List.length_map, List.length_range]
  change (eval (E Machines.ReviewObligation.productionRoles params (project p st) [] [])
    Machines.ReviewObligation.doneReady == some (boolV true)) = _
  rw [h]
  change (some (boolV (doneReadyS 2 (project p st))) == some (boolV true)) = _
  cases doneReadyS 2 (project p st) <;> rfl

end KanderFormal.Proofs.ReviewClosureMembers

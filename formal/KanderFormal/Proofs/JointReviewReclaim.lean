import KanderFormal.Proofs.JointReviewProgress

/-! Post-seal multi-member reclaim, exact-set rebind, and partial cycle-batch
continuation on the unified `JointStep` relation. -/
namespace KanderFormal.Proofs.JointReviewReclaim

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress

private theorem find_rebind :
    Machines.ReviewPlan.reviewPlanMachine.findEvent "rebind" = some Machines.ReviewPlan.rebindEvent := rfl

private theorem find_append :
    Machines.ReviewPlan.reviewPlanMachine.findEvent "append" = some Machines.ReviewPlan.appendEvent := rfl

private theorem fieldClosed :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "closed" = some (.arr "maxBatch" (.scalar .bool)) := rfl

private theorem fieldTouched :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "touched" = some (.arr "maxBatch" (.scalar .bool)) := rfl

private theorem fieldCount :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "count" = some (.scalar (.nat "maxBatch")) := rfl

private theorem fieldSealed :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "sealed" = some (.scalar .bool) := rfl

private theorem plan_rebind_open (p : Plan) :
    planRebind p p.state true true true = some p.state := by
  simp [planRebind, step, find_rebind,
    Machines.ReviewPlan.rebindEvent, Machines.ReviewPlan.boolArgs, Machines.ReviewPlan.allArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.f, Machines.ReviewPlan.a,
    bindArgs, Ty.conforms, STy.conforms, boolV, Plan.state, lookup, eval, boolAnd,
    evalAssigns, applyUpdates]

private theorem plan_append_cycle_sealed (p : Plan) (sealed : p.sealed = true)
    (room : p.count < p.closed.length) (sameSize : p.touched.length = p.closed.length) :
    planAppendCycle p p.state true = some
      ({p with
          count := p.count + 1
          closed := p.closed.set p.count false
          touched := p.touched.set p.count false}.state) := by
  have hClosed : ∀ v ∈ (p.closed.map boolV).set p.count (boolV false),
      Ty.conforms Machines.ReviewPlan.reviewPlanMachine (fun _ => p.closed.length) (.scalar .bool) v = true := by
    intro v hv
    rw [← List.map_set] at hv
    obtain ⟨b, _, rfl⟩ := List.mem_map.mp hv
    rfl
  have hTouched : ∀ v ∈ (p.touched.map boolV).set p.count (boolV false),
      Ty.conforms Machines.ReviewPlan.reviewPlanMachine (fun _ => p.closed.length) (.scalar .bool) v = true := by
    intro v hv
    rw [← List.map_set] at hv
    obtain ⟨b, _, rfl⟩ := List.mem_map.mp hv
    rfl
  have hBound : p.count + 1 ≤ p.closed.length := room
  simp [planAppendCycle, step, find_append,
    Machines.ReviewPlan.appendEvent, Machines.ReviewPlan.appendFacts,
    Machines.ReviewPlan.boolArgs, Machines.ReviewPlan.allArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.orE, Machines.ReviewPlan.notE,
    Machines.ReviewPlan.f, Machines.ReviewPlan.a, Machines.ReviewPlan.lt,
    Machines.ReviewPlan.count, Machines.ReviewPlan.nat, Machines.ReviewPlan.ff,
    bindArgs, Ty.conforms, STy.conforms, boolV, natV, Plan.state, lookup, eval, evalCmp, natAdd,
    boolNot, boolOr, boolAnd, sealed, room, hBound, evalAssigns, arrPut, sameSize,
    fieldClosed, fieldTouched, fieldCount, fieldSealed, applyUpdates, List.map_set]
  exact ⟨_, ⟨hClosed, hTouched, rfl⟩, by simp [lookup]⟩

private theorem appended_member_covers_cycle_le (s : ReviewObligation.St)
    (le : s.cycFrom ≤ s.count) (roles : Nat → Bool) :
    ReviewObligation.cycMissing (ReviewObligation.addBatchS s true roles) = false := by
  simp only [ReviewObligation.cycMissing, ReviewObligation.addBatchS, ReviewObligation.anyFrom]
  have hMem : s.count ∈ indexRange s.cycFrom (s.count + 1) := by
    simp only [indexRange, List.mem_range']
    exact ⟨s.count - s.cycFrom, by omega, by omega⟩
  have hAny : (indexRange s.cycFrom (s.count + 1)).any (ReviewObligation.upd s.has s.count true) = true :=
    List.any_eq_true.mpr ⟨s.count, hMem, by simp [ReviewObligation.upd]⟩
  simp [hAny]

/-- For ANY finite number of previously closed batches (`p.count`), when two
distinct members `c1, c2` reclaim on a sealed plan, ONE exact-set `rebindCycles`
sets `cycMissing = true` for both; appending and closing a cycle batch covering
ONLY `c1.member` discharges `c1.member` while keeping `c2.member`'s `cycMissing = true`;
then appending and closing a second cycle batch covering `c2.member` discharges
`c2.member` and completes delivery (direct or paged) preserving user intent. -/
theorem multi_member_reclaim_partial_cycle_batches_can_finish
    (p : Plan) (completed : List Slot) (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (pages : List UploadPage)
    (c1 c2 : CycleChange) (next1 next2 : Action) (roles1 roles2 : Nat → Bool)
    (distinct : c1.member ≠ c2.member)
    (sealed : p.sealed = true)
    (countEq : p.count = completed.length)
    (closedLayout : p.closed = ReviewBatchSchedule.layout completed 0)
    (sameSize : p.touched.length = p.closed.length)
    (representable : p.closed.length + 2 < 2^32)
    (can1 : c1.authority.canReclaim = true) (can2 : c2.authority.canReclaim = true)
    (listed1 : c1.member ∈ source.memberIDs) (listed2 : c2.member ∈ source.memberIDs)
    (inc1 : source.excluded c1.member = false) (inc2 : source.excluded c2.member = false)
    (wAssigned1 : ReviewObligation.assignedS ((recordedWindow source completed.reverse cycle).member c1.member) = true)
    (wAssigned2 : ReviewObligation.assignedS ((recordedWindow source completed.reverse (updateCycle cycle c1.member c1.newCycle)).member c2.member) = true)
    (sAssigned1 : ReviewObligation.assignedS (source.member c1.member) = true)
    (sAssigned2 : ReviewObligation.assignedS (source.member c2.member) = true)
    (wClosed1 : ∀ i < p.count,
      ((recordedWindow source completed.reverse cycle).member c1.member).has i = true →
      p.closed[i]? = some true)
    (wClosed2 : ∀ i < p.count,
      ((recordedWindow source completed.reverse (updateCycle cycle c1.member c1.newCycle)).member c2.member).has i = true →
      p.closed[i]? = some true)
    (sClosed1 : ∀ i < (source.member c1.member).count,
      (source.member c1.member).has i = true → (source.member c1.member).closed i = true)
    (sClosed2 : ∀ i < (source.member c2.member).count,
      (source.member c2.member).has i = true → (source.member c2.member).closed i = true)
    (named1 : c1.member ∈ next1.slot.batch.members)
    (omits2 : c2.member ∉ next1.slot.batch.members)
    (named2 : c2.member ∈ next2.slot.batch.members)
    (history : ReviewBatchSchedule.History source.excluded completed)
    (inputs1 : ReviewBatchSchedule.Inputs source.excluded completed [next1])
    (inputs2 : ReviewBatchSchedule.Inputs source.excluded (next1.slot :: completed) [next2])
    (debts : ∀ s ∈ order (next1.slot :: completed) [next2], ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (o : ReviewedDelivery.Observation)
    (target : effectiveTarget source (order (next1.slot :: completed) [next2]) = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ rows, ∀ d, r.member = .inr d →
      Standing (p.count + 2)
        (recordedWindow
          (addBatchMembers (addBatchMembers (rebindMembers source [c1, c2]) next1.slot.batch.members roles1)
            next2.slot.batch.members roles2)
          (order (next1.slot :: completed) [next2])
          (updateCycle (updateCycle cycle c1.member c1.newCycle) c2.member c2.newCycle)) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    let rebound := rebindMembers source [c1, c2]
    let afterBatch1 := addBatchMembers rebound next1.slot.batch.members roles1
    let afterBatch2 := addBatchMembers afterBatch1 next2.slot.batch.members roles2
    ReviewObligation.cycMissing (rebound.member c1.member) = true ∧
    ReviewObligation.cycMissing (rebound.member c2.member) = true ∧
    ReviewObligation.cycMissing (afterBatch1.member c1.member) = false ∧
    ReviewObligation.cycMissing (afterBatch1.member c2.member) = true ∧
    ReviewObligation.cycMissing (afterBatch2.member c2.member) = false ∧
    ∃ t, Path JointStep (.sealed p completed p.state source cycle rows pages []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  intro rebound afterBatch1 afterBatch2
  have ne21 : c2.member ≠ c1.member := distinct.symm
  obtain ⟨floor1, owed1⟩ := ReviewReclaimCycle.rebound_floor (source.member c1.member) sAssigned1 sClosed1
  obtain ⟨floor2, owed2⟩ := ReviewReclaimCycle.rebound_floor (source.member c2.member) sAssigned2 sClosed2
  have hReb1 : rebound.member c1.member = ReviewObligation.rebindS (source.member c1.member) := by
    simp [rebound, rebindMembers, updateMember, distinct]
  have hReb2 : rebound.member c2.member = ReviewObligation.rebindS (source.member c2.member) := by
    simp [rebound, rebindMembers, updateMember, ne21]
  have hOwed1 : ReviewObligation.cycMissing (rebound.member c1.member) = true := by rw [hReb1]; exact owed1
  have hOwed2 : ReviewObligation.cycMissing (rebound.member c2.member) = true := by rw [hReb2]; exact owed2
  have hDisch1 : ReviewObligation.cycMissing (afterBatch1.member c1.member) = false := by
    have := ReviewReclaimCycle.appended_member_covers_cycle (rebound.member c1.member)
      (by rw [hReb1]; simpa [ReviewObligation.rebindS] using floor1) roles1
    simpa [afterBatch1, addBatchMembers, named1] using this
  have hStill2 : ReviewObligation.cycMissing (afterBatch1.member c2.member) = true := by
    have hNeed2 : (rebound.member c2.member).cycNeed = true := by
      rw [hReb2]; simp [ReviewObligation.rebindS, sAssigned2]
    have hFloor2 : (rebound.member c2.member).cycFrom = (rebound.member c2.member).count := by
      rw [hReb2]; simpa [ReviewObligation.rebindS] using floor2
    have := ReviewReclaimCycle.other_member_still_owes (rebound.member c2.member) hFloor2 hNeed2 roles1
    simpa [afterBatch1, addBatchMembers, omits2] using this
  have hDisch2 : ReviewObligation.cycMissing (afterBatch2.member c2.member) = false := by
    have hFloor2After : (afterBatch1.member c2.member).cycFrom ≤ (afterBatch1.member c2.member).count := by
      have hF : (rebound.member c2.member).cycFrom = (rebound.member c2.member).count := by
        rw [hReb2]; simpa [ReviewObligation.rebindS] using floor2
      simp only [afterBatch1, addBatchMembers, omits2, decide_false, ReviewObligation.addBatchS, hF]
      exact Nat.le_succ _
    have := appended_member_covers_cycle_le (afterBatch1.member c2.member) hFloor2After roles2
    simpa [afterBatch2, addBatchMembers, named2] using this
  refine ⟨hOwed1, hOwed2, hDisch1, hStill2, hDisch2, ?_⟩
  let cyc1 := updateCycle cycle c1.member c1.newCycle
  let cyc2 := updateCycle cyc1 c2.member c2.newCycle
  have sRecl1 : JointStep (.sealed p completed p.state source cycle rows pages [])
      (.sealed p completed p.state source cyc1 rows pages [c1]) :=
    .reclaimMember c1 can1 listed1 inc1 (by simp) wAssigned1 wClosed1
  have sRecl2 : JointStep (.sealed p completed p.state source cyc1 rows pages [c1])
      (.sealed p completed p.state source cyc2 rows pages [c1, c2]) :=
    .reclaimMember c2 can2 listed2 inc2 (by simp [ne21]) wAssigned2 wClosed2
  have sRebind : JointStep (.sealed p completed p.state source cyc2 rows pages [c1, c2])
      (.sealed p completed p.state rebound cyc2 rows pages []) :=
    .rebindCycles (by simp) (plan_rebind_open p)
  have room1 : p.count < p.closed.length := by simp [closedLayout, ReviewBatchSchedule.layout, countEq]
  let p1 : Plan := {p with
    count := p.count + 1
    closed := p.closed.set p.count false ++ [false]
    touched := p.touched.set p.count false ++ [false]}
  have sApp1 : JointStep (.sealed p completed p.state rebound cyc2 rows pages [])
      (.schedule p1 completed [next1] afterBatch1 cyc2 rows pages) :=
    .appendCycleBatch c1.member next1 _ roles1 listed1 inc1 hOwed1 room1 named1
      (by rw [hOwed1]; exact plan_append_cycle_sealed p sealed room1 sameSize)
  have sameExcl1 : afterBatch1.excluded = source.excluded := rfl
  have layout1 : p1.closed = ReviewBatchSchedule.layout completed 1 := by
    simp [p1, closedLayout, ReviewBatchSchedule.layout, countEq, List.set_append_right]
  obtain ⟨p1Done, steps1, p1Sealed, p1Count, p1Closed, hist1⟩ :=
    ReviewBatchSchedule.complete (sameExcl1 ▸ history) (sameExcl1 ▸ inputs1) p1
      (by simp [p1, countEq]) layout1
  have pSched1 : Path JointStep (.schedule p1 completed [next1] afterBatch1 cyc2 rows pages)
      (.schedule p1Done (next1.slot :: completed) [] afterBatch1 cyc2 rows pages) := by
    simpa [order] using lift_schedule afterBatch1 cyc2 rows pages steps1
  have p1SealedTrue : p1Done.sealed = true := by simpa [p1, sealed] using p1Sealed
  have sSeal1 : JointStep (.schedule p1Done (next1.slot :: completed) [] afterBatch1 cyc2 rows pages)
      (.sealed p1Done (next1.slot :: completed) p1Done.state afterBatch1 cyc2 rows pages []) :=
    .sealPlan p1Done.state (by simp [finishSeal, p1SealedTrue])
  have room2 : p1Done.count < p1Done.closed.length := by
    simp [p1Closed, p1Count, p1, countEq, order]
  have sameSize1 : p1Done.touched.length = p1Done.closed.length := by
    cases steps1 with
    | cons _ tail =>
      cases tail
      simp [Action.after, mark, p1]
      split <;> simp [sameSize]
  let p2 : Plan := {p1Done with
    count := p1Done.count + 1
    closed := p1Done.closed.set p1Done.count false ++ [false]
    touched := p1Done.touched.set p1Done.count false ++ [false]}
  have sApp2 : JointStep (.sealed p1Done (next1.slot :: completed) p1Done.state afterBatch1 cyc2 rows pages [])
      (.schedule p2 (next1.slot :: completed) [next2] afterBatch2 cyc2 rows pages) :=
    .appendCycleBatch c2.member next2 _ roles2 listed2 inc2 hStill2 room2 named2
      (by rw [hStill2]; exact plan_append_cycle_sealed p1Done p1SealedTrue room2 sameSize1)
  have p2Count : p2.count = (next1.slot :: completed).length + [next2].length := by
    simp [p2, p1Count, p1, countEq]
  have p2Layout : p2.closed = ReviewBatchSchedule.layout (next1.slot :: completed) 1 := by
    have hLen : p1Done.count = (order completed [next1]).length := by simp [p1Count, p1, countEq, order]
    have hRev : (next1.slot :: completed).reverse = order completed [next1] := by simp [order]
    simp [p2, p1Closed, ReviewBatchSchedule.layout, hLen, hRev, List.set_append_right]
  have p2Rep : p2.closed.length < 2^32 := by
    have hL : p2.closed.length = p.closed.length + 2 := by
      simp [p2Layout, closedLayout, ReviewBatchSchedule.layout]
    omega
  have sameExcl2 : afterBatch2.excluded = source.excluded := rfl
  have samePeers2 : afterBatch2.peers = source.peers := rfl
  have p2CountEq : p2.count = p.count + 2 := by simp [p2, p1Count, p1, countEq]
  have hist1' : ReviewBatchSchedule.History afterBatch2.excluded (next1.slot :: completed) := by
    simpa [sameExcl2, order] using hist1
  obtain ⟨term, tailPath, out⟩ := schedule_prefix_can_finish afterBatch2 cyc2
    hist1' (sameExcl2 ▸ inputs2) p2 p2Count (by omega) p2Layout p2Rep
    (sameExcl2 ▸ debts) (fun h => by simp [p2, p1SealedTrue] at h)
    rows pages o (by simpa [effectiveTarget, sameExcl2] using target)
    (samePeers2 ▸ roster) versions (by simpa [sameExcl2] using withdrawn)
    (by simpa [p2CountEq] using memberStanding) live frozen ordered
  exact ⟨term, .cons sRecl1 (.cons sRecl2 (.cons sRebind (.cons sApp1 (pSched1.append (.cons sSeal1 (.cons sApp2 tailPath)))))), out⟩

def audited := [``multi_member_reclaim_partial_cycle_batches_can_finish]

end KanderFormal.Proofs.JointReviewReclaim

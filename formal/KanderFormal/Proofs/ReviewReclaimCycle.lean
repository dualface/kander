import KanderFormal.Proofs.ReviewTailRecovery
import KanderFormal.Proofs.ReviewObligation
import KanderFormal.Proofs.ReviewPlan

/-! A reclaimed member whose previous reviews have all closed needs a review
at a new batch position. Sealing allows this extension when the actual member
query reports that debt. -/
namespace KanderFormal.Proofs.ReviewReclaimCycle
open KanderFormal ReviewObligation

theorem rebound_floor (s : St) (named : assignedS s = true)
    (closed : ∀ i < s.count, s.has i = true → s.closed i = true) :
    (rebindS s).cycFrom = s.count ∧ cycMissing (rebindS s) = true := by
  have gone : ((indexRange 0 s.count).find? fun i => s.has i && !s.closed i) = none := by
    apply List.find?_eq_none.mpr
    intro i hi
    have bound : i < s.count := by simpa [indexRange] using hi
    by_cases member : s.has i = true <;> simp_all
  have floor : firstOpen s = s.count := by rw [firstOpen, gone]; rfl
  simp [rebindS, named, floor, cycMissing, anyFrom, indexRange]

theorem appended_member_covers_cycle (s : St) (floor : s.cycFrom = s.count) (roles : Nat → Bool) :
    cycMissing (addBatchS s true roles) = false := by
  simp [cycMissing, anyFrom, indexRange, floor, addBatchS, upd]

theorem other_member_still_owes (s : St) (floor : s.cycFrom = s.count) (needed : s.cycNeed = true)
    (roles : Nat → Bool) : cycMissing (addBatchS s false roles) = true := by
  simp [cycMissing, anyFrom, indexRange, floor, addBatchS, upd, needed]

private abbrev plan := Machines.ReviewPlan.reviewPlanMachine
private def facts (values : List Bool) := values.map boolV
private def actP (s : State) (name : String) (args : List Val) := step plan p3 s ⟨name, args⟩
private def actM (s : State) (e : Event) := step ReviewObligation.M p3 s e
private def queryMember (s : State) (name : String) :=
  ((ReviewObligation.M.queries.find? (fun q => q.name == name)).bind (evalQuery ReviewObligation.M p3 s)) == some (boolV true)

private def role := rolesV true false

private def original : Option (State × State) := do
  let planState ← actP (initial plan p3) "create" (natV 1 :: facts (List.replicate 7 true))
  let member ← runList ReviewObligation.M p3 (initial ReviewObligation.M p3)
    [evCreate, evAdd true role, evClose 0 role]
  let closedPlan ← actP planState "close" (natV 0 :: facts (List.replicate 7 true))
  return (closedPlan, member)

private def rebound := original.bind fun (p, m) => do
  let changed ← actM m ⟨"newCycle", []⟩
  let accepted ← actP p "rebind" (facts [true, true, true])
  let member ← actM changed evRebind
  return (accepted, member)

private def addReview (p member : State) := actP p "append"
  (facts ([false, queryMember member "cycleBatchOwed"] ++ List.replicate 8 true))

theorem sealed_append_depends_on_reclaim :
    (original.bind fun (p, m) => addReview p m) = none ∧
    (rebound.bind fun (_, m) => actM m evDone) = none ∧
    (rebound.bind fun (p, m) => addReview p m).isSome = true := by decide

private def reviewNewCycle (current : Val) := rebound.bind fun (p, m) => do
  let appended ← addReview p m
  let member ← actM m (evAdd true role)
  let started ← actP appended "run" [natV 1]
  let member ← actM member ⟨"close", [natV 1, current, current]⟩
  let closed ← actP started "close" (natV 1 :: facts [true, true, true, true, true, true, true])
  let done ← actM member evDone
  return (closed, done)

theorem successor_requires_current_review :
    (reviewNewCycle (rolesV false false)) = none ∧
    (reviewNewCycle role).isSome = true := by decide

def audited := [
  ``ReviewReclaimCycle.rebound_floor,
  ``ReviewReclaimCycle.appended_member_covers_cycle,
  ``ReviewReclaimCycle.other_member_still_owes,
  ``ReviewReclaimCycle.sealed_append_depends_on_reclaim,
  ``ReviewReclaimCycle.successor_requires_current_review,
  ``ReviewTailRecovery.early_advance_blocks_predecessor,
  ``ReviewTailRecovery.only_unreviewed_without_waiver,
  ``ReviewTailRecovery.closed_predecessor_blocks_exception,
  ``ReviewTailRecovery.replan_restores_advance]

end KanderFormal.Proofs.ReviewReclaimCycle

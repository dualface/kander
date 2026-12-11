import KanderFormal.Machines.ReviewPlan
import KanderFormal.Proofs.ReviewPlan

/-! A planned successor can have a target-only advance before its predecessor
closes. The plan keeps the original batch records outside its active list.
The board supplies run history and whether the drop carries a user waiver. -/
namespace KanderFormal.Proofs.ReviewTailRecovery
open KanderFormal
private abbrev M := Machines.ReviewPlan.reviewPlanMachine
private def limits : Params := fun _ => 3
private def flags (values : List Bool) := values.map boolV
private def act (s : State) (name : String) (args : List Val) := step M limits s ⟨name, args⟩
private def start := act (initial M limits) "create" ([natV 2, boolV true] ++ flags (List.replicate 6 true))
private def advance (slot : Nat) (noSuccessor : Bool) (s : State) :=
  act s "advance" (natV slot :: flags [true, true, noSuccessor, true, true, true])
private def close (slot : Nat) (s : State) := act s "close" (natV slot :: flags (List.replicate 7 true))
private def drop (noRuns keepRoles : Bool) (s : State) :=
  act s "drop" (natV 1 :: flags [true, true, noRuns, keepRoles, true, true])
private def prepared := start.bind (advance 1 true)
private def available (s : Option State) := s.isSome

theorem early_advance_blocks_predecessor :
    available prepared = true ∧ prepared.bind (advance 0 false) = none := by decide

theorem only_unreviewed_without_waiver (noRuns keepRoles : Bool) :
    available (prepared.bind (drop noRuns keepRoles)) = (noRuns && keepRoles) := by
  cases noRuns <;> cases keepRoles <;> decide

theorem closed_predecessor_blocks_exception :
    available (prepared.bind (close 0)) = true ∧
    ((prepared.bind (close 0)).bind (drop true true)) = none := by decide

theorem replan_restores_advance :
    available ((prepared.bind (drop true true)).bind (advance 0 true)) = true := by decide

end KanderFormal.Proofs.ReviewTailRecovery

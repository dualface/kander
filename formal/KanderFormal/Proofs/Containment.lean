import KanderFormal.Machines.Containment
import KanderFormal.Obligations

namespace KanderFormal.Proofs.Containment
open KanderFormal KanderFormal.Machines.Containment
private abbrev M := containmentMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) :
    M.StateConforms p s := cert.reachable h

private def routeOn (direct forward replay : Nat) :=
  eval ⟨M, fun _ => 0, [("deliver", boolV true), ("via", boolV false), ("direct", enumV direct),
    ("forward", enumV forward), ("replayed", enumV replay)], [], []⟩ selectRoute

/-- Asking for ancestry cannot silently select a fallback before the observation. -/
theorem observations :
    routeOn 0 0 0 = some (enumV 2) ∧ routeOn 2 0 0 = some (enumV 3) ∧
    routeOn 1 0 0 = some (enumV 4) ∧ routeOn 1 2 0 = some (enumV 5) ∧
    routeOn 1 1 0 = some (enumV 6) ∧ routeOn 1 1 2 = some (enumV 7) ∧
    routeOn 1 1 1 = some (enumV 8) := by decide

theorem legacy (flag : Bool) :
    eval ⟨M, fun _ => 0, [("declared", enumV 0), ("contained", boolV flag)], [], []⟩ effective =
      some (enumV (if flag then 2 else 1)) := by cases flag <;> rfl

def audited := [``reachable_inv, ``wellTyped, ``observations, ``legacy]
end KanderFormal.Proofs.Containment

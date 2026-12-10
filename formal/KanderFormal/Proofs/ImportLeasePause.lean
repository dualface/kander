import KanderFormal.Machines.ImportLeasePause
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for the board import lease-clock pause decision-table kernel
(`Machines.ImportLeasePause`).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay (all 132 input tuples)
   and source SHA-256 verification in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/server/import_lease_pause.go`:
   exclusive `p.mu` lock serialization, monotonic `p.server.now()` clock,
   accurate existence checks for `control/import-pending.json` and
   `board.RequireNoPendingFor(p.board, serviceGroup)`, and atomic JSON writes. -/
namespace KanderFormal.Proofs.ImportLeasePause

open KanderFormal KanderFormal.Machines.ImportLeasePause KanderFormal.Proofs.Scalar

private abbrev M := importLeasePauseMachine
private def p0 : Params := fun _ => 0

theorem wellTyped : M.wellTyped = true := by decide

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s

theorem init (p : Params) : Inv p (initial M p) :=
  initial_conforms wellTyped p

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' :=
  step_preserves_conforms hi hstep

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Total decision-table evaluators and exact specifications -/

def runProjectPauseGate (importBroken crashed heldPositive importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool) : Nat :=
  match lookup "decision" (run M p0 (initial M p0) ⟨"projectPauseGate", [
    boolV importBroken,
    boolV crashed,
    boolV heldPositive,
    boolV importPending,
    boolV pendingErr,
    boolV serviceGroupPending,
    boolV serviceGroupErr
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 0

def expectedProjectPauseGate (importBroken crashed heldPositive importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool) : Nat :=
  if !importBroken && !crashed && heldPositive && !importPending && !pendingErr &&
      !serviceGroupPending && !serviceGroupErr
  then 1 else 0

theorem projectPauseGate_spec (importBroken crashed heldPositive importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool) :
    runProjectPauseGate importBroken crashed heldPositive importPending pendingErr
      serviceGroupPending serviceGroupErr =
    expectedProjectPauseGate importBroken crashed heldPositive importPending pendingErr
      serviceGroupPending serviceGroupErr := by
  cases importBroken <;> cases crashed <;> cases heldPositive <;>
    cases importPending <;> cases pendingErr <;>
    cases serviceGroupPending <;> cases serviceGroupErr <;> rfl

/-- Any single protection blocker forces `projectPauseGate` to return `skip` (0),
guaranteeing zero lease rewrites. -/
theorem projectPauseGate_skips_on_any_blocker (importBroken crashed heldPositive importPending
    pendingErr serviceGroupPending serviceGroupErr : Bool)
    (hblock : importBroken = true ∨ crashed = true ∨ heldPositive = false ∨
      importPending = true ∨ pendingErr = true ∨
      serviceGroupPending = true ∨ serviceGroupErr = true) :
    runProjectPauseGate importBroken crashed heldPositive importPending pendingErr
      serviceGroupPending serviceGroupErr = 0 := by
  rw [projectPauseGate_spec]
  rcases hblock with h | h | h | h | h | h | h <;>
    simp [expectedProjectPauseGate, h]

def runLeaseExtendGate (startupActive expiresAfterLock : Bool) : Nat :=
  match lookup "decision" (run M p0 (initial M p0) ⟨"leaseExtendGate", [
    boolV startupActive,
    boolV expiresAfterLock
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 0

def expectedLeaseExtendGate (startupActive expiresAfterLock : Bool) : Nat :=
  if startupActive && expiresAfterLock then 1 else 0

theorem leaseExtendGate_spec (startupActive expiresAfterLock : Bool) :
    runLeaseExtendGate startupActive expiresAfterLock =
      expectedLeaseExtendGate startupActive expiresAfterLock := by
  cases startupActive <;> cases expiresAfterLock <;> rfl

/-- Inactive leases and leases already expired before the import lock (`expiresAfterLock = false`)
are never shifted forward by `pauseImportLeases`. -/
theorem lapsed_or_inactive_lease_never_extended :
    (∀ sa, runLeaseExtendGate sa false = 0) ∧
    (∀ ea, runLeaseExtendGate false ea = 0) ∧
    runLeaseExtendGate true true = 1 := by
  refine ⟨fun sa => ?_, fun ea => ?_, rfl⟩
  · cases sa <;> rfl
  · cases ea <;> rfl

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``projectPauseGate_spec,
  ``projectPauseGate_skips_on_any_blocker,
  ``leaseExtendGate_spec,
  ``lapsed_or_inactive_lease_never_extended
]

end KanderFormal.Proofs.ImportLeasePause

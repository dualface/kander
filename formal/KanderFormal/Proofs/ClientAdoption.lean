import KanderFormal.Machines.ClientAdoption
import KanderFormal.Obligations
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.ClientAdoption

open KanderFormal KanderFormal.Machines.ClientAdoption KanderFormal.Proofs.ProofKit

abbrev M := clientAdoptionMachine

theorem wellTyped : M.wellTyped = true := by decide

def enc (n : Nat) : State := [("phase", enumV n)]

theorem holder_spec (pm : Params) (n : Nat) (found lost : Bool) :
    step M pm (enc n) ⟨"holder", [boolV found, boolV lost]⟩ =
      if (found && !lost) then some (enc n) else none := by
  kander_step_simp [enc]

theorem unfinished_spec (pm : Params) (n : Nat) (declared unfinishedStart : Bool) :
    step M pm (enc n) ⟨"unfinished", [boolV declared, boolV unfinishedStart]⟩ =
      if (!declared && unfinishedStart) then some (enc n) else none := by
  kander_step_simp [enc]

theorem identify_spec (pm : Params) (n : Nat) (sessionKnown windowSame sessionSame reconcilable : Bool) :
    step M pm (enc n) ⟨"identify", [boolV sessionKnown, boolV windowSame, boolV sessionSame, boolV
    reconcilable]⟩ =
      if ((n == 0) && sessionKnown && windowSame && (sessionSame || reconcilable)) then some (enc 1) else none
    := by
  kander_step_simp [enc]

theorem observe_spec (pm : Params) (n : Nat) (alive unmarked : Bool) :
    step M pm (enc n) ⟨"observe", [boolV alive, boolV unmarked]⟩ =
      if ((n == 1) && (alive || unmarked)) then some (enc 2) else none := by
  kander_step_simp [enc]

theorem withoutPane_spec (pm : Params) (n : Nat) (behind : Bool) :
    step M pm (enc n) ⟨"withoutPane", [boolV behind]⟩ =
      if ((n == 2) && !behind) then some (enc 8) else none := by
  kander_step_simp [enc]

theorem candidate_spec (pm : Params) (n : Nat) (unique nonempty : Bool) :
    step M pm (enc n) ⟨"candidate", [boolV unique, boolV nonempty]⟩ =
      if (unique && nonempty) then some (enc n) else none := by
  kander_step_simp [enc]

theorem inspectPane_spec (pm : Params) (n : Nat) (empty markerSame bare behind : Bool) :
    step M pm (enc n) ⟨"inspectPane", [boolV empty, boolV markerSame, boolV bare, boolV behind]⟩ =
      if ((n == 2) && ((empty && !markerSame && !behind) || (!empty && markerSame && !(bare && behind)))) then
    some (enc (if empty then (if bare then 3 else 4) else (if bare then 5 else (if behind then 6 else 8))))
    else none := by
  kander_step_simp [enc]
  cases empty <;> cases bare <;> cases behind <;> cases markerSame <;> simp

theorem verifySession_spec (pm : Params) (n : Nat) (record status card revision owner sessionSame windowSame
    before : Bool) :
    step M pm (enc n) ⟨"verifySession", [boolV record, boolV status, boolV card, boolV revision, boolV owner,
    boolV sessionSame, boolV windowSame, boolV before]⟩ =
      if (record && status && card && (!before || revision) && owner && sessionSame && windowSame) then some
    (enc n) else none := by
  kander_step_simp [enc]

theorem paneMarker_spec (pm : Params) (n : Nat) (bare : Bool) :
    step M pm (enc n) ⟨"paneMarker", [boolV bare]⟩ =
      if (((n == 3) && bare) || ((n == 4) && !bare)) then some (enc (if bare then 5 else 7)) else none := by
  kander_step_simp [enc]
  cases bare <;> simp

theorem serverSession_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"serverSession", []⟩ =
      if (n == 5) then some (enc 6) else none := by
  kander_step_simp [enc]

theorem localCredential_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"localCredential", []⟩ =
      if (n == 6) then some (enc 7) else none := by
  kander_step_simp [enc]

theorem recheck_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"recheck", []⟩ =
      if (n == 7) then some (enc 8) else none := by
  kander_step_simp [enc]

theorem serverAdopt_spec (pm : Params) (n : Nat) (alive : Bool) :
    step M pm (enc n) ⟨"serverAdopt", [boolV alive]⟩ =
      if ((n == 8) && alive) then some (enc 9) else none := by
  kander_step_simp [enc]

theorem signal_spec (pm : Params) (n : Nat) (finished foreground interrupt seen delivered : Bool) :
    step M pm (enc n) ⟨"signal", [boolV finished, boolV foreground, boolV interrupt, boolV seen, boolV
    delivered]⟩ =
      if (n == 0) then some (enc (if (finished || (foreground && interrupt)) then 10 else (if seen then 11
    else (if !delivered then 12 else (if foreground then 14 else 13))))) else none := by
  kander_step_simp [enc]
  cases finished <;> cases foreground <;> cases interrupt <;> cases seen <;> cases delivered <;> simp

theorem checkpoint_spec (pm : Params) (n : Nat) (delivered seen : Bool) :
    step M pm (enc n) ⟨"checkpoint", [boolV delivered, boolV seen]⟩ =
      if (delivered || !seen) then some (enc n) else none := by
  kander_step_simp [enc]

theorem deliver_spec (pm : Params) (n : Nat) (seen : Bool) :
    step M pm (enc n) ⟨"deliver", [boolV seen]⟩ =
      if !seen then some (enc n) else none := by
  kander_step_simp [enc]

theorem cancellation_spec (pm : Params) (n : Nat) (interrupted unclaimed rolledBack released : Bool) :
    step M pm (enc n) ⟨"cancellation", [boolV interrupted, boolV unclaimed, boolV rolledBack, boolV released]⟩
    =
      if (interrupted && (unclaimed || rolledBack || released)) then some (enc n) else none := by
  kander_step_simp [enc]

inductive Cut where
  | bare
  | marker
  | server
  | localCopy
  deriving DecidableEq

def readback : Cut → Event
  | .bare => ⟨"inspectPane", [boolV true, boolV false, boolV true, boolV false]⟩
  | .marker => ⟨"inspectPane", [boolV false, boolV true, boolV true, boolV false]⟩
  | .server => ⟨"inspectPane", [boolV false, boolV true, boolV false, boolV true]⟩
  | .localCopy => ⟨"inspectPane", [boolV false, boolV true, boolV false, boolV false]⟩

def suffix : Cut → List Event
  | .bare => ⟨"paneMarker", [boolV true]⟩ :: suffix .marker
  | .marker => ⟨"serverSession", []⟩ :: suffix .server
  | .server => ⟨"localCredential", []⟩ :: ⟨"recheck", []⟩ :: suffix .localCopy
  | .localCopy => [⟨"serverAdopt", [boolV true]⟩]
termination_by c => match c with
  | .bare => 3
  | .marker => 2
  | .server => 1
  | .localCopy => 0

def replay (pm : Params) (s : State) : List Event → Option State
  | [] => some s
  | e :: rest => (step M pm s e).bind fun next => replay pm next rest

theorem repair_from_every_cut (pm : Params) (c : Cut) :
    replay pm (enc 2) (readback c :: suffix c) = some (enc 9) := by
  cases c <;> simp [replay, suffix, readback, inspectPane_spec, paneMarker_spec,
    serverSession_spec, localCredential_spec, recheck_spec, serverAdopt_spec]

theorem conflicting_marker_refused (pm : Params) (bare behind : Bool) :
    step M pm (enc 2) ⟨"inspectPane", [boolV false, boolV false, boolV bare, boolV behind]⟩ = none := by
  simp [inspectPane_spec]

theorem interrupted_server_needs_marker (pm : Params) (same : Bool) :
    step M pm (enc 2) ⟨"inspectPane", [boolV true, boolV same, boolV false, boolV true]⟩ = none := by
  simp [inspectPane_spec]

theorem no_adopt_before_recheck (pm : Params) (n : Nat) (alive : Bool) (h : n ≠ 8) :
    step M pm (enc n) ⟨"serverAdopt", [boolV alive]⟩ = none := by
  simp [serverAdopt_spec, h]

theorem signal_wins_before_delivery (pm : Params) (interrupt : Bool) :
    step M pm (enc 0) ⟨"signal", [boolV false, boolV false, boolV interrupt, boolV false,
      boolV false]⟩ = some (enc 12) ∧
    step M pm (enc 0) ⟨"deliver", [boolV true]⟩ = none ∧
    step M pm (enc 0) ⟨"checkpoint", [boolV false, boolV true]⟩ = none := by
  simp [signal_spec, deliver_spec, checkpoint_spec]

theorem delivered_survives_signal (pm : Params) (seen : Bool) :
    step M pm (enc 0) ⟨"signal", [boolV false, boolV true, boolV true, boolV seen,
      boolV true]⟩ = some (enc 10) ∧
    step M pm (enc 0) ⟨"checkpoint", [boolV true, boolV seen]⟩ = some (enc 0) := by
  simp [signal_spec, checkpoint_spec]

theorem marker_write_requires_empty_pane (pm : Params) (n : Nat) (bare : Bool) :
    (step M pm (enc n) ⟨"paneMarker", [boolV bare]⟩).isSome = true ↔
      (n = 3 ∧ bare = true) ∨ (n = 4 ∧ bare = false) := by
  cases bare <;> simp [paneMarker_spec]

theorem cannot_skip_repair_order (pm : Params) (n : Nat) :
    ((step M pm (enc n) ⟨"serverSession", []⟩).isSome = true ↔ n = 5) ∧
    ((step M pm (enc n) ⟨"localCredential", []⟩).isSome = true ↔ n = 6) ∧
    ((step M pm (enc n) ⟨"recheck", []⟩).isSome = true ↔ n = 7) := by
  simp [serverSession_spec, localCredential_spec, recheck_spec]

theorem witness_adopted (pm : Params) : Reachable M pm (enc 9) := by
  have h0 : Reachable M pm (enc 0) := .init
  have h1 : Reachable M pm (enc 1) := .step _ h0 (by rw [identify_spec pm 0 true true true false]; rfl)
  have h2 : Reachable M pm (enc 2) := .step _ h1 (by rw [observe_spec pm 1 false true]; rfl)
  have h3 : Reachable M pm (enc 3) := .step _ h2 (by rw [inspectPane_spec pm 2 true false true false]; rfl)
  have h5 : Reachable M pm (enc 5) := .step _ h3 (by rw [paneMarker_spec pm 3 true]; rfl)
  have h6 : Reachable M pm (enc 6) := .step _ h5 (by rw [serverSession_spec pm 5]; rfl)
  have h7 : Reachable M pm (enc 7) := .step _ h6 (by rw [localCredential_spec pm 6]; rfl)
  have h8 : Reachable M pm (enc 8) := .step _ h7 (by rw [recheck_spec pm 7]; rfl)
  exact .step _ h8 (by rw [serverAdopt_spec pm 8 true]; rfl)

def audited : List Lean.Name := [
  ``wellTyped,
  ``holder_spec,
  ``unfinished_spec,
  ``identify_spec,
  ``observe_spec,
  ``withoutPane_spec,
  ``candidate_spec,
  ``inspectPane_spec,
  ``verifySession_spec,
  ``paneMarker_spec,
  ``serverSession_spec,
  ``localCredential_spec,
  ``recheck_spec,
  ``serverAdopt_spec,
  ``signal_spec,
  ``checkpoint_spec,
  ``deliver_spec,
  ``cancellation_spec,
  ``repair_from_every_cut,
  ``conflicting_marker_refused,
  ``interrupted_server_needs_marker,
  ``no_adopt_before_recheck,
  ``signal_wins_before_delivery,
  ``delivered_survives_signal,
  ``marker_write_requires_empty_pane,
  ``cannot_skip_repair_order,
  ``witness_adopted]

end KanderFormal.Proofs.ClientAdoption

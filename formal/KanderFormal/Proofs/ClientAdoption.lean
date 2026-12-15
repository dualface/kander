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

theorem member_spec (pm : Params) (n : Nat) (active missing lost lapsed released : Bool) :
    step M pm (enc n) ⟨"member", [boolV active, boolV missing, boolV lost, boolV lapsed, boolV released]⟩ =
      if (n == 0) then some (enc (if active then (if (missing || lost || lapsed || released) then 11 else 12)
    else 10)) else none := by
  kander_step_simp [enc]
  cases active <;> cases missing <;> cases lost <;> cases lapsed <;> cases released <;> simp

theorem memberCredential_spec (pm : Params) (n : Nat) (own found lost generation execution : Bool) :
    step M pm (enc n) ⟨"memberCredential", [boolV own, boolV found, boolV lost, boolV generation, boolV
    execution]⟩ =
      if ((n == 12) && own && found && !lost && generation && execution) then some (enc 25) else none := by
  kander_step_simp [enc]

theorem memberStop_spec (pm : Params) (n : Nat) (stopped : Bool) :
    step M pm (enc n) ⟨"memberStop", [boolV stopped]⟩ =
      if ((n == 25) && stopped) then some (enc 13) else none := by
  kander_step_simp [enc]

theorem memberRevision_spec (pm : Params) (n : Nat) (same : Bool) :
    step M pm (enc n) ⟨"memberRevision", [boolV same]⟩ =
      if ((n == 13) && same) then some (enc 14) else none := by
  kander_step_simp [enc]

theorem authority_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"authority", []⟩ =
      if ((n == 14) || (n == 11) || (n == 10)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem beginRecovery_spec (pm : Params) (n : Nat) (absent preparedOnly priorFailure payload hasResult : Bool)
    :
    step M pm (enc n) ⟨"beginRecovery", [boolV absent, boolV preparedOnly, boolV priorFailure, boolV payload,
    boolV hasResult]⟩ =
      if ((n == 0) && (((absent || preparedOnly) && !payload) || (priorFailure && payload && !hasResult)))
    then some (enc 15) else none := by
  kander_step_simp [enc]

theorem validCall_spec (pm : Params) (n : Nat) (schema key same execution : Bool) :
    step M pm (enc n) ⟨"validCall", [boolV schema, boolV key, boolV same, boolV execution]⟩ =
      if (schema && key && same && execution) then some (enc n) else none := by
  kander_step_simp [enc]

theorem loadRecovery_spec (pm : Params) (n : Nat) (frozen done valid hasResult : Bool) :
    step M pm (enc n) ⟨"loadRecovery", [boolV frozen, boolV done, boolV valid, boolV hasResult]⟩ =
      if ((n == 0) && valid && ((frozen && !done && !hasResult) || (done && !frozen && hasResult))) then some
    (enc (if done then 19 else 16)) else none := by
  kander_step_simp [enc]
  cases done <;> simp

theorem freeze_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"freeze", []⟩ =
      if (n == 15) then some (enc 16) else none := by
  kander_step_simp [enc]

theorem dispatch_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"dispatch", []⟩ =
      if (n == 16) then some (enc 17) else none := by
  kander_step_simp [enc]

theorem outcome_spec (pm : Params) (n : Nat) (success known : Bool) :
    step M pm (enc n) ⟨"outcome", [boolV success, boolV known]⟩ =
      if ((n == 17) && !(success && known)) then some (enc (if success then 19 else (if known then 18 else
    16))) else none := by
  kander_step_simp [enc]
  cases success <;> cases known <;> simp

theorem signal_spec (pm : Params) (n : Nat) (finished foreground interrupt seen delivered : Bool) :
    step M pm (enc n) ⟨"signal", [boolV finished, boolV foreground, boolV interrupt, boolV seen, boolV
    delivered]⟩ =
      if (n == 0) then some (enc (if (finished || (foreground && interrupt)) then 20 else (if seen then 21
    else (if !delivered then 22 else (if foreground then 24 else 23))))) else none := by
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

theorem held_authority_iff (pm : Params) (own found lost generation execution stopped same : Bool) :
    replay pm (enc 12) [
      ⟨"memberCredential", [boolV own, boolV found, boolV lost, boolV generation, boolV execution]⟩,
      ⟨"memberStop", [boolV stopped]⟩, ⟨"memberRevision", [boolV same]⟩, ⟨"authority", []⟩] =
      some (enc 14) ↔
    own = true ∧ found = true ∧ lost = false ∧ generation = true ∧ execution = true ∧
      stopped = true ∧ same = true := by
  simp [replay, memberCredential_spec, memberStop_spec, memberRevision_spec, authority_spec,
    Option.bind_eq_some_iff, and_assoc]

theorem only_frozen_dispatches (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"dispatch", []⟩ = some (enc 17) ↔ n = 16 := by
  simp [dispatch_spec]

theorem no_refreeze_or_repeat (pm : Params) :
    step M pm (enc 16) ⟨"freeze", []⟩ = none ∧
    step M pm (enc 19) ⟨"dispatch", []⟩ = none ∧
    step M pm (enc 18) ⟨"dispatch", []⟩ = none := by
  simp [freeze_spec, dispatch_spec]

def replies : Nat → List Event
  | 0 => [⟨"dispatch", []⟩, ⟨"outcome", [boolV true, boolV false]⟩]
  | n+1 => ⟨"dispatch", []⟩ :: ⟨"outcome", [boolV false, boolV false]⟩ :: replies n

theorem finite_lost_replies (pm : Params) (n : Nat) :
    replay pm (enc 16) (replies n) = some (enc 19) := by
  induction n with
  | zero => simp [replies, replay, dispatch_spec, outcome_spec]
  | succ n ih => simp [replies, replay, dispatch_spec, outcome_spec, ih]

theorem retry_frozen_after_restart (pm : Params) (n : Nat) :
    replay pm (enc 0) (⟨"loadRecovery", [boolV true, boolV false, boolV true, boolV false]⟩ ::
      replies n) = some (enc 19) := by
  simp [replay, loadRecovery_spec, finite_lost_replies]

theorem signal_wins_before_delivery (pm : Params) (interrupt : Bool) :
    step M pm (enc 0) ⟨"signal", [boolV false, boolV false, boolV interrupt, boolV false,
      boolV false]⟩ = some (enc 22) ∧
    step M pm (enc 0) ⟨"deliver", [boolV true]⟩ = none ∧
    step M pm (enc 0) ⟨"checkpoint", [boolV false, boolV true]⟩ = none := by
  simp [signal_spec, deliver_spec, checkpoint_spec]

theorem delivered_survives_signal (pm : Params) (seen : Bool) :
    step M pm (enc 0) ⟨"signal", [boolV false, boolV true, boolV true, boolV seen,
      boolV true]⟩ = some (enc 20) ∧
    step M pm (enc 0) ⟨"checkpoint", [boolV true, boolV seen]⟩ = some (enc 0) := by
  simp [signal_spec, checkpoint_spec]

theorem prepared_before_dispatch (pm : Params) (n : Nat) :
    replay pm (enc 0) (⟨"beginRecovery", [boolV true, boolV false, boolV false, boolV false,
        boolV false]⟩ :: ⟨"freeze", []⟩ :: replies n) = some (enc 19) := by
  simp [replay, beginRecovery_spec, freeze_spec, finite_lost_replies]

theorem marker_write_requires_empty_pane (pm : Params) (n : Nat) (bare : Bool) :
    (step M pm (enc n) ⟨"paneMarker", [boolV bare]⟩).isSome = true ↔
      (n = 3 ∧ bare = true) ∨ (n = 4 ∧ bare = false) := by
  cases bare <;> simp [paneMarker_spec]

theorem cannot_skip_repair_order (pm : Params) (n : Nat) :
    ((step M pm (enc n) ⟨"serverSession", []⟩).isSome = true ↔ n = 5) ∧
    ((step M pm (enc n) ⟨"localCredential", []⟩).isSome = true ↔ n = 6) ∧
    ((step M pm (enc n) ⟨"recheck", []⟩).isSome = true ↔ n = 7) := by
  simp [serverSession_spec, localCredential_spec, recheck_spec]

theorem completed_call_cannot_lose_result (pm : Params) (valid : Bool) :
    step M pm (enc 0) ⟨"loadRecovery", [boolV false, boolV true, boolV valid, boolV false]⟩ = none := by
  simp [loadRecovery_spec]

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
  ``member_spec,
  ``memberCredential_spec,
  ``memberStop_spec,
  ``memberRevision_spec,
  ``authority_spec,
  ``beginRecovery_spec,
  ``validCall_spec,
  ``loadRecovery_spec,
  ``freeze_spec,
  ``dispatch_spec,
  ``outcome_spec,
  ``signal_spec,
  ``checkpoint_spec,
  ``deliver_spec,
  ``cancellation_spec,
  ``repair_from_every_cut,
  ``conflicting_marker_refused,
  ``interrupted_server_needs_marker,
  ``no_adopt_before_recheck,
  ``held_authority_iff,
  ``only_frozen_dispatches,
  ``no_refreeze_or_repeat,
  ``finite_lost_replies,
  ``retry_frozen_after_restart,
  ``signal_wins_before_delivery,
  ``delivered_survives_signal,
  ``prepared_before_dispatch,
  ``marker_write_requires_empty_pane,
  ``cannot_skip_repair_order,
  ``completed_call_cannot_lose_result,
  ``witness_adopted]

end KanderFormal.Proofs.ClientAdoption

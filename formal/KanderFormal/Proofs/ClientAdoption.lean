import KanderFormal.Machines.ClientAdoption
import KanderFormal.Obligations

namespace KanderFormal.Proofs.ClientAdoption

open KanderFormal KanderFormal.Machines.ClientAdoption

abbrev M := clientAdoptionMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- The indices follow Machines.ClientAdoption.phases. -/
def enc (n : Nat) : State := [("phase", enumV n)]

private theorem phaseSize : M.enumSize "protocolPhase" = some 26 := rfl
private theorem phaseType : M.fieldTy "phase" = some (.scalar (.enum "protocolPhase")) := rfl
private theorem phaseCtors : M.ctorsOf "protocolPhase" = some phases := rfl

macro "adoption_step" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, enc, $ts,*, event, arg, atPhase, phase, phaseType, phaseSize, phaseCtors,
      phases, and_assoc, or_assoc, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, lookup,
      boolAnd, boolOr, boolNot, enumV, boolV, indexOf, evalAssigns, applyUpdates])

private theorem find_holder : M.findEvent "holder" = some holder := rfl

theorem holder_spec (pm : Params) (n : Nat) (found lost : Bool) :
    step M pm (enc n) ⟨"holder", [boolV found, boolV lost]⟩ =
      if (found && !lost) then some (enc n) else none := by
  adoption_step [holder, find_holder]

private theorem find_unfinished : M.findEvent "unfinished" = some unfinished := rfl

theorem unfinished_spec (pm : Params) (n : Nat) (declared unfinishedStart : Bool) :
    step M pm (enc n) ⟨"unfinished", [boolV declared, boolV unfinishedStart]⟩ =
      if (!declared && unfinishedStart) then some (enc n) else none := by
  adoption_step [unfinished, find_unfinished]

private theorem find_identify : M.findEvent "identify" = some identify := rfl

theorem identify_spec (pm : Params) (n : Nat) (sessionKnown windowSame sessionSame reconcilable : Bool) :
    step M pm (enc n) ⟨"identify", [boolV sessionKnown, boolV windowSame, boolV sessionSame, boolV
    reconcilable]⟩ =
      if ((n == 0) && sessionKnown && windowSame && (sessionSame || reconcilable)) then some (enc 1) else none
    := by
  adoption_step [identify, find_identify]

private theorem find_observe : M.findEvent "observe" = some observe := rfl

theorem observe_spec (pm : Params) (n : Nat) (alive unmarked : Bool) :
    step M pm (enc n) ⟨"observe", [boolV alive, boolV unmarked]⟩ =
      if ((n == 1) && (alive || unmarked)) then some (enc 2) else none := by
  adoption_step [observe, find_observe]

private theorem find_withoutPane : M.findEvent "withoutPane" = some withoutPane := rfl

theorem withoutPane_spec (pm : Params) (n : Nat) (behind : Bool) :
    step M pm (enc n) ⟨"withoutPane", [boolV behind]⟩ =
      if ((n == 2) && !behind) then some (enc 8) else none := by
  adoption_step [withoutPane, find_withoutPane]

private theorem find_candidate : M.findEvent "candidate" = some candidate := rfl

theorem candidate_spec (pm : Params) (n : Nat) (unique nonempty : Bool) :
    step M pm (enc n) ⟨"candidate", [boolV unique, boolV nonempty]⟩ =
      if (unique && nonempty) then some (enc n) else none := by
  adoption_step [candidate, find_candidate]

private theorem find_inspectPane : M.findEvent "inspectPane" = some inspectPane := rfl

theorem inspectPane_spec (pm : Params) (n : Nat) (empty markerSame bare behind : Bool) :
    step M pm (enc n) ⟨"inspectPane", [boolV empty, boolV markerSame, boolV bare, boolV behind]⟩ =
      if ((n == 2) && ((empty && !markerSame && !behind) || (!empty && markerSame && !(bare && behind)))) then
    some (enc (if empty then (if bare then 3 else 4) else (if bare then 5 else (if behind then 6 else 8))))
    else none := by
  cases empty <;>
  cases bare <;>
  cases behind <;>
  adoption_step [inspectPane, find_inspectPane]

private theorem find_verifySession : M.findEvent "verifySession" = some verifySession := rfl

theorem verifySession_spec (pm : Params) (n : Nat) (record status card revision owner sessionSame windowSame
    before : Bool) :
    step M pm (enc n) ⟨"verifySession", [boolV record, boolV status, boolV card, boolV revision, boolV owner,
    boolV sessionSame, boolV windowSame, boolV before]⟩ =
      if (record && status && card && (!before || revision) && owner && sessionSame && windowSame) then some
    (enc n) else none := by
  adoption_step [verifySession, find_verifySession]

private theorem find_paneMarker : M.findEvent "paneMarker" = some paneMarker := rfl

theorem paneMarker_spec (pm : Params) (n : Nat) (bare : Bool) :
    step M pm (enc n) ⟨"paneMarker", [boolV bare]⟩ =
      if (((n == 3) && bare) || ((n == 4) && !bare)) then some (enc (if bare then 5 else 7)) else none := by
  cases bare <;>
  adoption_step [paneMarker, find_paneMarker]

private theorem find_serverSession : M.findEvent "serverSession" = some serverSession := rfl

theorem serverSession_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"serverSession", []⟩ =
      if (n == 5) then some (enc 6) else none := by
  adoption_step [serverSession, find_serverSession]

private theorem find_localCredential : M.findEvent "localCredential" = some localCredential := rfl

theorem localCredential_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"localCredential", []⟩ =
      if (n == 6) then some (enc 7) else none := by
  adoption_step [localCredential, find_localCredential]

private theorem find_recheck : M.findEvent "recheck" = some recheck := rfl

theorem recheck_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"recheck", []⟩ =
      if (n == 7) then some (enc 8) else none := by
  adoption_step [recheck, find_recheck]

private theorem find_serverAdopt : M.findEvent "serverAdopt" = some serverAdopt := rfl

theorem serverAdopt_spec (pm : Params) (n : Nat) (alive : Bool) :
    step M pm (enc n) ⟨"serverAdopt", [boolV alive]⟩ =
      if ((n == 8) && alive) then some (enc 9) else none := by
  adoption_step [serverAdopt, find_serverAdopt]

private theorem find_member : M.findEvent "member" = some member := rfl

theorem member_spec (pm : Params) (n : Nat) (active missing lost lapsed released : Bool) :
    step M pm (enc n) ⟨"member", [boolV active, boolV missing, boolV lost, boolV lapsed, boolV released]⟩ =
      if (n == 0) then some (enc (if active then (if (missing || lost || lapsed || released) then 11 else 12)
    else 10)) else none := by
  cases active <;>
  cases missing <;>
  cases lost <;>
  cases lapsed <;>
  cases released <;>
  adoption_step [member, find_member]

private theorem find_memberCredential : M.findEvent "memberCredential" = some memberCredential := rfl

theorem memberCredential_spec (pm : Params) (n : Nat) (own found lost generation execution : Bool) :
    step M pm (enc n) ⟨"memberCredential", [boolV own, boolV found, boolV lost, boolV generation, boolV
    execution]⟩ =
      if ((n == 12) && own && found && !lost && generation && execution) then some (enc 25) else none := by
  adoption_step [memberCredential, find_memberCredential]

private theorem find_memberStop : M.findEvent "memberStop" = some memberStop := rfl

theorem memberStop_spec (pm : Params) (n : Nat) (stopped : Bool) :
    step M pm (enc n) ⟨"memberStop", [boolV stopped]⟩ =
      if ((n == 25) && stopped) then some (enc 13) else none := by
  adoption_step [memberStop, find_memberStop]

private theorem find_memberRevision : M.findEvent "memberRevision" = some memberRevision := rfl

theorem memberRevision_spec (pm : Params) (n : Nat) (same : Bool) :
    step M pm (enc n) ⟨"memberRevision", [boolV same]⟩ =
      if ((n == 13) && same) then some (enc 14) else none := by
  adoption_step [memberRevision, find_memberRevision]

private theorem find_authority : M.findEvent "authority" = some authority := rfl

theorem authority_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"authority", []⟩ =
      if ((n == 14) || (n == 11) || (n == 10)) then some (enc n) else none := by
  adoption_step [authority, find_authority]

private theorem find_beginRecovery : M.findEvent "beginRecovery" = some beginRecovery := rfl

theorem beginRecovery_spec (pm : Params) (n : Nat) (absent preparedOnly priorFailure payload hasResult : Bool)
    :
    step M pm (enc n) ⟨"beginRecovery", [boolV absent, boolV preparedOnly, boolV priorFailure, boolV payload,
    boolV hasResult]⟩ =
      if ((n == 0) && (((absent || preparedOnly) && !payload) || (priorFailure && payload && !hasResult)))
    then some (enc 15) else none := by
  adoption_step [beginRecovery, find_beginRecovery]

private theorem find_validCall : M.findEvent "validCall" = some validCall := rfl

theorem validCall_spec (pm : Params) (n : Nat) (schema key same execution : Bool) :
    step M pm (enc n) ⟨"validCall", [boolV schema, boolV key, boolV same, boolV execution]⟩ =
      if (schema && key && same && execution) then some (enc n) else none := by
  adoption_step [validCall, find_validCall]

private theorem find_loadRecovery : M.findEvent "loadRecovery" = some loadRecovery := rfl

theorem loadRecovery_spec (pm : Params) (n : Nat) (frozen done valid hasResult : Bool) :
    step M pm (enc n) ⟨"loadRecovery", [boolV frozen, boolV done, boolV valid, boolV hasResult]⟩ =
      if ((n == 0) && valid && ((frozen && !done && !hasResult) || (done && !frozen && hasResult))) then some
    (enc (if done then 19 else 16)) else none := by
  cases done <;>
  adoption_step [loadRecovery, find_loadRecovery]

private theorem find_freeze : M.findEvent "freeze" = some freeze := rfl

theorem freeze_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"freeze", []⟩ =
      if (n == 15) then some (enc 16) else none := by
  adoption_step [freeze, find_freeze]

private theorem find_dispatch : M.findEvent "dispatch" = some dispatch := rfl

theorem dispatch_spec (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"dispatch", []⟩ =
      if (n == 16) then some (enc 17) else none := by
  adoption_step [dispatch, find_dispatch]

private theorem find_outcome : M.findEvent "outcome" = some outcome := rfl

theorem outcome_spec (pm : Params) (n : Nat) (success known : Bool) :
    step M pm (enc n) ⟨"outcome", [boolV success, boolV known]⟩ =
      if ((n == 17) && !(success && known)) then some (enc (if success then 19 else (if known then 18 else
    16))) else none := by
  cases success <;>
  cases known <;>
  adoption_step [outcome, find_outcome]

private theorem find_signal : M.findEvent "signal" = some signal := rfl

theorem signal_spec (pm : Params) (n : Nat) (finished foreground interrupt seen delivered : Bool) :
    step M pm (enc n) ⟨"signal", [boolV finished, boolV foreground, boolV interrupt, boolV seen, boolV
    delivered]⟩ =
      if (n == 0) then some (enc (if (finished || (foreground && interrupt)) then 20 else (if seen then 21
    else (if !delivered then 22 else (if foreground then 24 else 23))))) else none := by
  cases finished <;>
  cases foreground <;>
  cases interrupt <;>
  cases seen <;>
  cases delivered <;>
  adoption_step [signal, find_signal]

private theorem find_checkpoint : M.findEvent "checkpoint" = some checkpoint := rfl

theorem checkpoint_spec (pm : Params) (n : Nat) (delivered seen : Bool) :
    step M pm (enc n) ⟨"checkpoint", [boolV delivered, boolV seen]⟩ =
      if (delivered || !seen) then some (enc n) else none := by
  adoption_step [checkpoint, find_checkpoint]

private theorem find_deliver : M.findEvent "deliver" = some deliver := rfl

theorem deliver_spec (pm : Params) (n : Nat) (seen : Bool) :
    step M pm (enc n) ⟨"deliver", [boolV seen]⟩ =
      if !seen then some (enc n) else none := by
  adoption_step [deliver, find_deliver]

private theorem find_cancellation : M.findEvent "cancellation" = some cancellation := rfl

theorem cancellation_spec (pm : Params) (n : Nat) (interrupted unclaimed rolledBack released : Bool) :
    step M pm (enc n) ⟨"cancellation", [boolV interrupted, boolV unclaimed, boolV rolledBack, boolV released]⟩
    =
      if (interrupted && (unclaimed || rolledBack || released)) then some (enc n) else none := by
  adoption_step [cancellation, find_cancellation]


/-- A failed write ends the invocation. A retry observes one of these
durable prefixes. The trace contains only writes missing at that cut. -/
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

/-- After the last of finitely many interruptions, a corroborated read
and successful remaining effects suffice from every durable repair cut. -/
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

/-- A pending call cannot be rebound to fresh authority. A completed
call cannot be dispatched again. -/
theorem no_refreeze_or_repeat (pm : Params) :
    step M pm (enc 16) ⟨"freeze", []⟩ = none ∧
    step M pm (enc 19) ⟨"dispatch", []⟩ = none ∧
    step M pm (enc 18) ⟨"dispatch", []⟩ = none := by
  simp [freeze_spec, dispatch_spec]

def replies : Nat → List Event
  | 0 => [⟨"dispatch", []⟩, ⟨"outcome", [boolV true, boolV false]⟩]
  | n+1 => ⟨"dispatch", []⟩ :: ⟨"outcome", [boolV false, boolV false]⟩ :: replies n

/-- Lost replies leave pending intact. A later success closes exactly
that call without another freeze. -/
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
  have start : Reachable M pm (enc 0) := .init
  have identified : Reachable M pm (enc 1) :=
    .step _ start (by rw [identify_spec pm 0 true true true false]; rfl)
  have observed : Reachable M pm (enc 2) :=
    .step _ identified (by rw [observe_spec pm 1 false true]; rfl)
  have bare : Reachable M pm (enc 3) :=
    .step _ observed (by rw [inspectPane_spec pm 2 true false true false]; rfl)
  have pane : Reachable M pm (enc 5) :=
    .step _ bare (by rw [paneMarker_spec pm 3 true]; rfl)
  have server : Reachable M pm (enc 6) := .step _ pane (by rw [serverSession_spec pm 5]; rfl)
  have credential : Reachable M pm (enc 7) := .step _ server (by rw [localCredential_spec pm 6]; rfl)
  have checked : Reachable M pm (enc 8) := .step _ credential (by rw [recheck_spec pm 7]; rfl)
  exact .step _ checked (by rw [serverAdopt_spec pm 8 true]; rfl)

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

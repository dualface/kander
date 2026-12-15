import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientResume

namespace KanderFormal.Proofs.ClientResume
open KanderFormal KanderFormal.Machines.ClientResume KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := clientResumeMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

def enc (n : Nat) : State := [("phase", enumV n)]

theorem reachable_phase {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ n, s = enc n ∧ n < 3 := by
  obtain ⟨hn, hc⟩ := cert.reachable h
  match s, hn with
  | [(_, v)], hn =>
    simp [clientResumeMachine] at hn
    subst_vars
    obtain ⟨n, rfl, hn⟩ := conforms_field_enum hc (f := "phase") (v := v) (by simp [lookup]) rfl rfl
    exact ⟨n, rfl, hn⟩

theorem freeze_spec (pm : Params) (n : Nat) (sameTask sameDecision native confirmed : Bool) :
    step M pm (enc n) ⟨"freeze", [boolV sameTask, boolV sameDecision, boolV native, boolV confirmed]⟩ =
      if n = 0 ∧ (sameTask && (sameDecision && (native && confirmed))) then some (enc 1) else none := by
  kander_step_simp [enc]

theorem replay_spec (pm : Params) (n : Nat) (sameTask sameDecision handed childMatches : Bool) :
    step M pm (enc n) ⟨"replay", [boolV sameTask, boolV sameDecision, boolV handed, boolV childMatches]⟩ =
      if n = 1 ∧ (sameTask && (sameDecision && (handed && childMatches))) then some (enc 1) else none := by
  kander_step_simp [enc]

theorem redecide_spec (pm : Params) (n : Nat) (handed : Bool) :
    step M pm (enc n) ⟨"redecide", [boolV handed]⟩ =
      if n = 1 ∧ (!handed) then some (enc 0) else none := by
  kander_step_simp [enc]

theorem finish_spec (pm : Params) (n : Nat) (sameInput childMatches executionKnown roundReady : Bool) :
    step M pm (enc n) ⟨"finish", [boolV sameInput, boolV childMatches, boolV executionKnown, boolV roundReady]⟩ =
      if n = 1 ∧ (sameInput && (childMatches && (executionKnown && roundReady))) then some (enc 2) else none := by
  kander_step_simp [enc]

theorem rotate_spec (pm : Params) (n : Nat) (sameExecution stopped : Bool) :
    step M pm (enc n) ⟨"rotate", [boolV sameExecution, boolV stopped]⟩ =
      if n = 2 ∧ (sameExecution && stopped) then some (enc 0) else none := by
  kander_step_simp [enc]

theorem notify_spec (pm : Params) (n : Nat) (continuing launcher : Bool) :
    step M pm (enc n) ⟨"notify", [boolV continuing, boolV launcher]⟩ =
      if n = 0 ∧ ((!continuing) && (!launcher)) then some (enc 0) else none := by
  kander_step_simp [enc]

theorem beginLaunch_spec (pm : Params) (n : Nat) (absent prepared ready failed retry : Bool) :
    step M pm (enc n) ⟨"beginLaunch", [boolV absent, boolV prepared, boolV ready, boolV failed, boolV retry]⟩ =
      if (absent || (prepared || (ready || (failed && retry)))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem pendingLaunch_spec (pm : Params) (n : Nat) (handed continuing retryChild : Bool) :
    step M pm (enc n) ⟨"pendingLaunch", [boolV handed, boolV continuing, boolV retryChild]⟩ =
      if n = 1 ∧ (((!handed) && continuing) || (handed && retryChild)) then some (enc 1) else none := by
  kander_step_simp [enc]

theorem completedLaunch_spec (pm : Params) (n : Nat) (continuing sameExecution : Bool) :
    step M pm (enc n) ⟨"completedLaunch", [boolV continuing, boolV sameExecution]⟩ =
      if n = 2 ∧ (continuing && sameExecution) then some (enc 2) else none := by
  kander_step_simp [enc]

theorem preparedLaunch_spec (pm : Params) (n : Nat) (continuing : Bool) :
    step M pm (enc n) ⟨"preparedLaunch", [boolV continuing]⟩ =
      if n = 0 ∧ continuing then some (enc 0) else none := by
  kander_step_simp [enc]

theorem implicit_spec (pm : Params) (n : Nat) (agent decision : Bool) :
    step M pm (enc n) ⟨"implicit", [boolV agent, boolV decision]⟩ =
      if ((!agent) && (!decision)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem decision_spec (pm : Params) (n : Nat) (specified : Bool) :
    step M pm (enc n) ⟨"decision", [boolV specified]⟩ =
      if specified then some (enc n) else none := by
  kander_step_simp [enc]

theorem resumableState_spec (pm : Params) (n : Nat) (working review : Bool) :
    step M pm (enc n) ⟨"resumableState", [boolV working, boolV review]⟩ =
      if (working || review) then some (enc n) else none := by
  kander_step_simp [enc]

theorem sameHolder_spec (pm : Params) (n : Nat) (found lost standing sameClient sameExecution : Bool) :
    step M pm (enc n) ⟨"sameHolder", [boolV found, boolV lost, boolV standing, boolV sameClient, boolV sameExecution]⟩ =
      if (found && ((!lost) && (standing && (sameClient && sameExecution)))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem selfClaim_spec (pm : Params) (n : Nat) (terminal claimKind blankRecord ungrouped : Bool) :
    step M pm (enc n) ⟨"selfClaim", [boolV terminal, boolV claimKind, boolV blankRecord, boolV ungrouped]⟩ =
      if ((!terminal) && (claimKind && (blankRecord && ungrouped))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem legacy_spec (pm : Params) (n : Nat) (takeover pending blankRecord blankCard ungrouped : Bool) :
    step M pm (enc n) ⟨"legacy", [boolV takeover, boolV pending, boolV blankRecord, boolV blankCard, boolV ungrouped]⟩ =
      if (takeover && (pending && (blankRecord && (blankCard && ungrouped)))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem declare_spec (pm : Params) (n : Nat) (eligible noProcess noLocation : Bool) :
    step M pm (enc n) ⟨"declare", [boolV eligible, boolV noProcess, boolV noLocation]⟩ =
      if (eligible && (noProcess && noLocation)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem noLaunch_spec (pm : Params) (n : Nat) (readable missing otherTask : Bool) :
    step M pm (enc n) ⟨"noLaunch", [boolV readable, boolV missing, boolV otherTask]⟩ =
      if (readable && (missing || otherTask)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem release_spec (pm : Params) (n : Nat) (found lost stopped : Bool) :
    step M pm (enc n) ⟨"release", [boolV found, boolV lost, boolV stopped]⟩ =
      if (found && ((!lost) && stopped)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem continueNative_spec (pm : Params) (n : Nat) (ownedStopped readable unfinished claimed : Bool) :
    step M pm (enc n) ⟨"continueNative", [boolV ownedStopped, boolV readable, boolV unfinished, boolV claimed]⟩ =
      if (ownedStopped && (readable && ((!unfinished) && (!claimed)))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem plainResume_spec (pm : Params) (n : Nat) (terminal claimed unfinished : Bool) :
    step M pm (enc n) ⟨"plainResume", [boolV terminal, boolV claimed, boolV unfinished]⟩ =
      if (terminal || ((!claimed) && (!unfinished))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem restartLocal_spec (pm : Params) (n : Nat) (native localHolder : Bool) :
    step M pm (enc n) ⟨"restartLocal", [boolV native, boolV localHolder]⟩ =
      if ((!native) || localHolder) then some (enc n) else none := by
  kander_step_simp [enc]

theorem activeHolder_spec (pm : Params) (n : Nat) (localHolder lost : Bool) :
    step M pm (enc n) ⟨"activeHolder", [boolV localHolder, boolV lost]⟩ =
      if (localHolder && (!lost)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem stopProof_spec (pm : Params) (n : Nat) (stopped native receiptOnly : Bool) :
    step M pm (enc n) ⟨"stopProof", [boolV stopped, boolV native, boolV receiptOnly]⟩ =
      if (stopped && ((!native) || (!receiptOnly))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem identity_spec (pm : Params) (n : Nat) (sameSession sameWindow : Bool) :
    step M pm (enc n) ⟨"identity", [boolV sameSession, boolV sameWindow]⟩ =
      if (sameSession && sameWindow) then some (enc n) else none := by
  kander_step_simp [enc]

theorem retryClaim_spec (pm : Params) (n : Nat) (found failed identified : Bool) :
    step M pm (enc n) ⟨"retryClaim", [boolV found, boolV failed, boolV identified]⟩ =
      if (found && ((!failed) && identified)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem replayRound_spec (pm : Params) (n : Nat) (sameExecution sameGeneration : Bool) :
    step M pm (enc n) ⟨"replayRound", [boolV sameExecution, boolV sameGeneration]⟩ =
      if (sameExecution && sameGeneration) then some (enc n) else none := by
  kander_step_simp [enc]

theorem requestCurrent_spec (pm : Params) (n : Nat) (sameGeneration superseded rejected : Bool) :
    step M pm (enc n) ⟨"requestCurrent", [boolV sameGeneration, boolV superseded, boolV rejected]⟩ =
      if (sameGeneration && ((!superseded) && (!rejected))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem proposal_spec (pm : Params) (n : Nat) (sameMessage sameKind sameBase : Bool) :
    step M pm (enc n) ⟨"proposal", [boolV sameMessage, boolV sameKind, boolV sameBase]⟩ =
      if (sameMessage && (sameKind && sameBase)) then some (enc n) else none := by
  kander_step_simp [enc]

theorem roundAllowed_spec (pm : Params) (n : Nat) (named sameDispatch replaying existsRequest : Bool) :
    step M pm (enc n) ⟨"roundAllowed", [boolV named, boolV sameDispatch, boolV replaying, boolV existsRequest]⟩ =
      if ((!named) || (sameDispatch || (replaying || (!existsRequest)))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem dispatchAllowed_spec (pm : Params) (n : Nat) (sameDispatch completed : Bool) :
    step M pm (enc n) ⟨"dispatchAllowed", [boolV sameDispatch, boolV completed]⟩ =
      if (sameDispatch || completed) then some (enc n) else none := by
  kander_step_simp [enc]

theorem reviewRound_spec (pm : Params) (n : Nat) (review grouped newRound bound : Bool) :
    step M pm (enc n) ⟨"reviewRound", [boolV review, boolV grouped, boolV newRound, boolV bound]⟩ =
      if (review && (grouped && ((!newRound) && (!bound)))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem nativeChild_spec (pm : Params) (n : Nat) (matchingTask matchingDecision native takeover : Bool) :
    step M pm (enc n) ⟨"nativeChild", [boolV matchingTask, boolV matchingDecision, boolV native, boolV takeover]⟩ =
      if (matchingTask && (matchingDecision && (native && takeover))) then some (enc n) else none := by
  kander_step_simp [enc]

theorem validReceipt_spec (pm : Params) (n : Nat) (matchingTask matchingExecution : Bool) :
    step M pm (enc n) ⟨"validReceipt", [boolV matchingTask, boolV matchingExecution]⟩ =
      if (matchingTask && matchingExecution) then some (enc n) else none := by
  kander_step_simp [enc]

theorem epoch_spec (pm : Params) (n : Nat) (parsed sameEpoch : Bool) :
    step M pm (enc n) ⟨"epoch", [boolV parsed, boolV sameEpoch]⟩ =
      if (parsed && sameEpoch) then some (enc n) else none := by
  kander_step_simp [enc]

theorem base_spec (pm : Params) (n : Nat) (specified sameHead : Bool) :
    step M pm (enc n) ⟨"base", [boolV specified, boolV sameHead]⟩ =
      if ((!specified) || sameHead) then some (enc n) else none := by
  kander_step_simp [enc]

theorem no_unproven_release (pm : Params) (n : Nat) (found lost : Bool) :
    step M pm (enc n) ⟨"release", [boolV found, boolV lost, boolV false]⟩ = none := by
  rw [release_spec]; simp

theorem no_unproven_restart (pm : Params) (n : Nat) (native receipt : Bool) :
    step M pm (enc n) ⟨"stopProof", [boolV false, boolV native, boolV receipt]⟩ = none := by
  rw [stopProof_spec]; simp

theorem no_mismatched_child (pm : Params) (n : Nat) (task decision handed : Bool) :
    step M pm (enc n) ⟨"replay", [boolV task, boolV decision, boolV handed, boolV false]⟩ = none := by
  rw [replay_spec]; simp

theorem no_mismatched_completion (pm : Params) (n : Nat) (sameInput identified ready : Bool) :
    step M pm (enc n) ⟨"finish", [boolV sameInput, boolV false, boolV identified, boolV ready]⟩ = none := by
  rw [finish_spec]; simp

theorem no_rotation_for_another_execution (pm : Params) (n : Nat) (stopped : Bool) :
    step M pm (enc n) ⟨"rotate", [boolV false, boolV stopped]⟩ = none := by
  rw [rotate_spec]; simp

theorem no_native_from_unsent_command (pm : Params) (n : Nat) (stopped : Bool) :
    step M pm (enc n) ⟨"stopProof", [boolV stopped, boolV true, boolV true]⟩ = none := by
  rw [stopProof_spec]; simp

theorem no_redecision_after_handoff (pm : Params) (n : Nat) :
    step M pm (enc n) ⟨"redecide", [boolV true]⟩ = none := by
  rw [redecide_spec]; simp

theorem stale_generation_refused (pm : Params) (n : Nat) (s r : Bool) :
    step M pm (enc n) ⟨"requestCurrent", [boolV false, boolV s, boolV r]⟩ = none := by
  rw [requestCurrent_spec]; simp

def freeze : Event := ⟨"freeze", List.replicate 4 (boolV true)⟩
def replay : Event := ⟨"replay", List.replicate 4 (boolV true)⟩
def finish : Event := ⟨"finish", List.replicate 4 (boolV true)⟩

theorem finite_recovery {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ suffix : List Event, suffix.length ≤ 2 ∧ suffix.foldlM (step M pm) s = some (enc 2) := by
  obtain ⟨n, rfl, hn⟩ := reachable_phase h
  split_fin hn
  · exact ⟨[freeze, finish], by decide, rfl⟩
  · exact ⟨[replay, finish], by decide, rfl⟩
  · exact ⟨[], by decide, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped, ``reachable_phase, ``finite_recovery, ``no_unproven_release, ``no_unproven_restart,
  ``no_rotation_for_another_execution, ``no_native_from_unsent_command, ``no_mismatched_completion,
  ``no_mismatched_child, ``no_redecision_after_handoff, ``stale_generation_refused,
  ``freeze_spec,
  ``replay_spec,
  ``redecide_spec,
  ``finish_spec,
  ``rotate_spec,
  ``notify_spec,
  ``beginLaunch_spec,
  ``pendingLaunch_spec,
  ``completedLaunch_spec,
  ``preparedLaunch_spec,
  ``implicit_spec,
  ``decision_spec,
  ``resumableState_spec,
  ``sameHolder_spec,
  ``selfClaim_spec,
  ``legacy_spec,
  ``declare_spec,
  ``noLaunch_spec,
  ``release_spec,
  ``continueNative_spec,
  ``plainResume_spec,
  ``restartLocal_spec,
  ``activeHolder_spec,
  ``stopProof_spec,
  ``identity_spec,
  ``retryClaim_spec,
  ``replayRound_spec,
  ``requestCurrent_spec,
  ``proposal_spec,
  ``roundAllowed_spec,
  ``dispatchAllowed_spec,
  ``reviewRound_spec,
  ``nativeChild_spec,
  ``validReceipt_spec,
  ``epoch_spec,
  ``base_spec]

end KanderFormal.Proofs.ClientResume

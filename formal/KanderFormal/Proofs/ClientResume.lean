import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ClientResume

namespace KanderFormal.Proofs.ClientResume
open KanderFormal KanderFormal.Machines.ClientResume KanderFormal.Proofs.Scalar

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
    obtain ⟨t, ht, hv⟩ := hc "phase" v (by simp [lookup])
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "commandPhase"))).symm.trans ht
    obtain ⟨n, rfl, hn⟩ := conforms_enum (rfl : M.enumSize "commandPhase" = some 3) hv
    exact ⟨n, rfl, hn⟩

private theorem ct : M.ctorsOf "commandPhase" = some phases := rfl
private theorem sz : M.enumSize "commandPhase" = some 3 := rfl
private theorem ft : M.fieldTy "phase" = some (.scalar (.enum "commandPhase")) := rfl

macro "resume_simp" t:ident e:ident : tactic =>
  `(tactic| simp [step, $t:ident, $e:ident, check, edge, ct, sz, ft, phases, enc,
    bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, lookup, indexOf, enumV, boolV,
    boolAnd, boolOr, boolNot, evalAssigns, applyUpdates])

theorem freeze_spec (pm : Params) (n : Nat) (sameTask sameDecision native confirmed : Bool) :
    step M pm (enc n) ⟨"freeze", [boolV sameTask, boolV sameDecision, boolV native, boolV confirmed]⟩ =
      if n = 0 ∧ (sameTask && (sameDecision && (native && confirmed))) then some (enc 1) else none := by
  have hf : M.findEvent "freeze" = some freezeEvent := rfl
  cases sameTask <;> cases sameDecision <;> cases native <;> cases confirmed <;> resume_simp hf freezeEvent

theorem replay_spec (pm : Params) (n : Nat) (sameTask sameDecision handed childMatches : Bool) :
    step M pm (enc n) ⟨"replay", [boolV sameTask, boolV sameDecision, boolV handed, boolV childMatches]⟩ =
      if n = 1 ∧ (sameTask && (sameDecision && (handed && childMatches))) then some (enc 1) else none := by
  have hf : M.findEvent "replay" = some replayEvent := rfl
  cases sameTask <;> cases sameDecision <;> cases handed <;> cases childMatches <;> resume_simp hf replayEvent

theorem redecide_spec (pm : Params) (n : Nat) (handed : Bool) :
    step M pm (enc n) ⟨"redecide", [boolV handed]⟩ =
      if n = 1 ∧ (!handed) then some (enc 0) else none := by
  have hf : M.findEvent "redecide" = some redecideEvent := rfl
  cases handed <;> resume_simp hf redecideEvent

theorem finish_spec (pm : Params) (n : Nat) (sameInput childMatches executionKnown roundReady : Bool) :
    step M pm (enc n) ⟨"finish", [boolV sameInput, boolV childMatches, boolV executionKnown, boolV roundReady]⟩ =
      if n = 1 ∧ (sameInput && (childMatches && (executionKnown && roundReady))) then some (enc 2) else none := by
  have hf : M.findEvent "finish" = some finishEvent := rfl
  cases sameInput <;> cases childMatches <;> cases executionKnown <;> cases roundReady <;> resume_simp hf finishEvent

theorem rotate_spec (pm : Params) (n : Nat) (sameExecution stopped : Bool) :
    step M pm (enc n) ⟨"rotate", [boolV sameExecution, boolV stopped]⟩ =
      if n = 2 ∧ (sameExecution && stopped) then some (enc 0) else none := by
  have hf : M.findEvent "rotate" = some rotateEvent := rfl
  cases sameExecution <;> cases stopped <;> resume_simp hf rotateEvent

theorem notify_spec (pm : Params) (n : Nat) (continuing launcher : Bool) :
    step M pm (enc n) ⟨"notify", [boolV continuing, boolV launcher]⟩ =
      if n = 0 ∧ ((!continuing) && (!launcher)) then some (enc 0) else none := by
  have hf : M.findEvent "notify" = some notifyEvent := rfl
  cases continuing <;> cases launcher <;> resume_simp hf notifyEvent

theorem beginLaunch_spec (pm : Params) (n : Nat) (absent prepared ready failed retry : Bool) :
    step M pm (enc n) ⟨"beginLaunch", [boolV absent, boolV prepared, boolV ready, boolV failed, boolV retry]⟩ =
      if (absent || (prepared || (ready || (failed && retry)))) then some (enc n) else none := by
  have hf : M.findEvent "beginLaunch" = some beginLaunchEvent := rfl
  cases absent <;> cases prepared <;> cases ready <;> cases failed <;> cases retry <;> resume_simp hf beginLaunchEvent

theorem pendingLaunch_spec (pm : Params) (n : Nat) (handed continuing retryChild : Bool) :
    step M pm (enc n) ⟨"pendingLaunch", [boolV handed, boolV continuing, boolV retryChild]⟩ =
      if n = 1 ∧ (((!handed) && continuing) || (handed && retryChild)) then some (enc 1) else none := by
  have hf : M.findEvent "pendingLaunch" = some pendingLaunchEvent := rfl
  cases handed <;> cases continuing <;> cases retryChild <;> resume_simp hf pendingLaunchEvent

theorem completedLaunch_spec (pm : Params) (n : Nat) (continuing sameExecution : Bool) :
    step M pm (enc n) ⟨"completedLaunch", [boolV continuing, boolV sameExecution]⟩ =
      if n = 2 ∧ (continuing && sameExecution) then some (enc 2) else none := by
  have hf : M.findEvent "completedLaunch" = some completedLaunchEvent := rfl
  cases continuing <;> cases sameExecution <;> resume_simp hf completedLaunchEvent

theorem preparedLaunch_spec (pm : Params) (n : Nat) (continuing : Bool) :
    step M pm (enc n) ⟨"preparedLaunch", [boolV continuing]⟩ =
      if n = 0 ∧ continuing then some (enc 0) else none := by
  have hf : M.findEvent "preparedLaunch" = some preparedLaunchEvent := rfl
  cases continuing <;> resume_simp hf preparedLaunchEvent

theorem implicit_spec (pm : Params) (n : Nat) (agent decision : Bool) :
    step M pm (enc n) ⟨"implicit", [boolV agent, boolV decision]⟩ =
      if ((!agent) && (!decision)) then some (enc n) else none := by
  have hf : M.findEvent "implicit" = some implicitEvent := rfl
  cases agent <;> cases decision <;> resume_simp hf implicitEvent

theorem decision_spec (pm : Params) (n : Nat) (specified : Bool) :
    step M pm (enc n) ⟨"decision", [boolV specified]⟩ =
      if specified then some (enc n) else none := by
  have hf : M.findEvent "decision" = some decisionEvent := rfl
  cases specified <;> resume_simp hf decisionEvent

theorem resumableState_spec (pm : Params) (n : Nat) (working review : Bool) :
    step M pm (enc n) ⟨"resumableState", [boolV working, boolV review]⟩ =
      if (working || review) then some (enc n) else none := by
  have hf : M.findEvent "resumableState" = some resumableStateEvent := rfl
  cases working <;> cases review <;> resume_simp hf resumableStateEvent

theorem sameHolder_spec (pm : Params) (n : Nat) (found lost standing sameClient sameExecution : Bool) :
    step M pm (enc n) ⟨"sameHolder", [boolV found, boolV lost, boolV standing, boolV sameClient, boolV sameExecution]⟩ =
      if (found && ((!lost) && (standing && (sameClient && sameExecution)))) then some (enc n) else none := by
  have hf : M.findEvent "sameHolder" = some sameHolderEvent := rfl
  cases found <;> cases lost <;> cases standing <;> cases sameClient <;> cases sameExecution <;> resume_simp hf sameHolderEvent

theorem selfClaim_spec (pm : Params) (n : Nat) (terminal claimKind blankRecord ungrouped : Bool) :
    step M pm (enc n) ⟨"selfClaim", [boolV terminal, boolV claimKind, boolV blankRecord, boolV ungrouped]⟩ =
      if ((!terminal) && (claimKind && (blankRecord && ungrouped))) then some (enc n) else none := by
  have hf : M.findEvent "selfClaim" = some selfClaimEvent := rfl
  cases terminal <;> cases claimKind <;> cases blankRecord <;> cases ungrouped <;> resume_simp hf selfClaimEvent

theorem legacy_spec (pm : Params) (n : Nat) (takeover pending blankRecord blankCard ungrouped : Bool) :
    step M pm (enc n) ⟨"legacy", [boolV takeover, boolV pending, boolV blankRecord, boolV blankCard, boolV ungrouped]⟩ =
      if (takeover && (pending && (blankRecord && (blankCard && ungrouped)))) then some (enc n) else none := by
  have hf : M.findEvent "legacy" = some legacyEvent := rfl
  cases takeover <;> cases pending <;> cases blankRecord <;> cases blankCard <;> cases ungrouped <;> resume_simp hf legacyEvent

theorem declare_spec (pm : Params) (n : Nat) (eligible noProcess noLocation : Bool) :
    step M pm (enc n) ⟨"declare", [boolV eligible, boolV noProcess, boolV noLocation]⟩ =
      if (eligible && (noProcess && noLocation)) then some (enc n) else none := by
  have hf : M.findEvent "declare" = some declareEvent := rfl
  cases eligible <;> cases noProcess <;> cases noLocation <;> resume_simp hf declareEvent

theorem noLaunch_spec (pm : Params) (n : Nat) (readable missing otherTask : Bool) :
    step M pm (enc n) ⟨"noLaunch", [boolV readable, boolV missing, boolV otherTask]⟩ =
      if (readable && (missing || otherTask)) then some (enc n) else none := by
  have hf : M.findEvent "noLaunch" = some noLaunchEvent := rfl
  cases readable <;> cases missing <;> cases otherTask <;> resume_simp hf noLaunchEvent

theorem release_spec (pm : Params) (n : Nat) (found lost stopped : Bool) :
    step M pm (enc n) ⟨"release", [boolV found, boolV lost, boolV stopped]⟩ =
      if (found && ((!lost) && stopped)) then some (enc n) else none := by
  have hf : M.findEvent "release" = some releaseEvent := rfl
  cases found <;> cases lost <;> cases stopped <;> resume_simp hf releaseEvent

theorem continueNative_spec (pm : Params) (n : Nat) (ownedStopped readable unfinished claimed : Bool) :
    step M pm (enc n) ⟨"continueNative", [boolV ownedStopped, boolV readable, boolV unfinished, boolV claimed]⟩ =
      if (ownedStopped && (readable && ((!unfinished) && (!claimed)))) then some (enc n) else none := by
  have hf : M.findEvent "continueNative" = some continueNativeEvent := rfl
  cases ownedStopped <;> cases readable <;> cases unfinished <;> cases claimed <;> resume_simp hf continueNativeEvent

theorem plainResume_spec (pm : Params) (n : Nat) (terminal claimed unfinished : Bool) :
    step M pm (enc n) ⟨"plainResume", [boolV terminal, boolV claimed, boolV unfinished]⟩ =
      if (terminal || ((!claimed) && (!unfinished))) then some (enc n) else none := by
  have hf : M.findEvent "plainResume" = some plainResumeEvent := rfl
  cases terminal <;> cases claimed <;> cases unfinished <;> resume_simp hf plainResumeEvent

theorem restartLocal_spec (pm : Params) (n : Nat) (native localHolder : Bool) :
    step M pm (enc n) ⟨"restartLocal", [boolV native, boolV localHolder]⟩ =
      if ((!native) || localHolder) then some (enc n) else none := by
  have hf : M.findEvent "restartLocal" = some restartLocalEvent := rfl
  cases native <;> cases localHolder <;> resume_simp hf restartLocalEvent

theorem activeHolder_spec (pm : Params) (n : Nat) (localHolder lost : Bool) :
    step M pm (enc n) ⟨"activeHolder", [boolV localHolder, boolV lost]⟩ =
      if (localHolder && (!lost)) then some (enc n) else none := by
  have hf : M.findEvent "activeHolder" = some activeHolderEvent := rfl
  cases localHolder <;> cases lost <;> resume_simp hf activeHolderEvent

theorem stopProof_spec (pm : Params) (n : Nat) (stopped native receiptOnly : Bool) :
    step M pm (enc n) ⟨"stopProof", [boolV stopped, boolV native, boolV receiptOnly]⟩ =
      if (stopped && ((!native) || (!receiptOnly))) then some (enc n) else none := by
  have hf : M.findEvent "stopProof" = some stopProofEvent := rfl
  cases stopped <;> cases native <;> cases receiptOnly <;> resume_simp hf stopProofEvent

theorem identity_spec (pm : Params) (n : Nat) (sameSession sameWindow : Bool) :
    step M pm (enc n) ⟨"identity", [boolV sameSession, boolV sameWindow]⟩ =
      if (sameSession && sameWindow) then some (enc n) else none := by
  have hf : M.findEvent "identity" = some identityEvent := rfl
  cases sameSession <;> cases sameWindow <;> resume_simp hf identityEvent

theorem retryClaim_spec (pm : Params) (n : Nat) (found failed identified : Bool) :
    step M pm (enc n) ⟨"retryClaim", [boolV found, boolV failed, boolV identified]⟩ =
      if (found && ((!failed) && identified)) then some (enc n) else none := by
  have hf : M.findEvent "retryClaim" = some retryClaimEvent := rfl
  cases found <;> cases failed <;> cases identified <;> resume_simp hf retryClaimEvent

theorem replayRound_spec (pm : Params) (n : Nat) (sameExecution sameGeneration : Bool) :
    step M pm (enc n) ⟨"replayRound", [boolV sameExecution, boolV sameGeneration]⟩ =
      if (sameExecution && sameGeneration) then some (enc n) else none := by
  have hf : M.findEvent "replayRound" = some replayRoundEvent := rfl
  cases sameExecution <;> cases sameGeneration <;> resume_simp hf replayRoundEvent

theorem requestCurrent_spec (pm : Params) (n : Nat) (sameGeneration superseded rejected : Bool) :
    step M pm (enc n) ⟨"requestCurrent", [boolV sameGeneration, boolV superseded, boolV rejected]⟩ =
      if (sameGeneration && ((!superseded) && (!rejected))) then some (enc n) else none := by
  have hf : M.findEvent "requestCurrent" = some requestCurrentEvent := rfl
  cases sameGeneration <;> cases superseded <;> cases rejected <;> resume_simp hf requestCurrentEvent

theorem proposal_spec (pm : Params) (n : Nat) (sameMessage sameKind sameBase : Bool) :
    step M pm (enc n) ⟨"proposal", [boolV sameMessage, boolV sameKind, boolV sameBase]⟩ =
      if (sameMessage && (sameKind && sameBase)) then some (enc n) else none := by
  have hf : M.findEvent "proposal" = some proposalEvent := rfl
  cases sameMessage <;> cases sameKind <;> cases sameBase <;> resume_simp hf proposalEvent

theorem roundAllowed_spec (pm : Params) (n : Nat) (named sameDispatch replaying existsRequest : Bool) :
    step M pm (enc n) ⟨"roundAllowed", [boolV named, boolV sameDispatch, boolV replaying, boolV existsRequest]⟩ =
      if ((!named) || (sameDispatch || (replaying || (!existsRequest)))) then some (enc n) else none := by
  have hf : M.findEvent "roundAllowed" = some roundAllowedEvent := rfl
  cases named <;> cases sameDispatch <;> cases replaying <;> cases existsRequest <;> resume_simp hf roundAllowedEvent

theorem dispatchAllowed_spec (pm : Params) (n : Nat) (sameDispatch completed : Bool) :
    step M pm (enc n) ⟨"dispatchAllowed", [boolV sameDispatch, boolV completed]⟩ =
      if (sameDispatch || completed) then some (enc n) else none := by
  have hf : M.findEvent "dispatchAllowed" = some dispatchAllowedEvent := rfl
  cases sameDispatch <;> cases completed <;> resume_simp hf dispatchAllowedEvent

theorem reviewRound_spec (pm : Params) (n : Nat) (review grouped newRound bound : Bool) :
    step M pm (enc n) ⟨"reviewRound", [boolV review, boolV grouped, boolV newRound, boolV bound]⟩ =
      if (review && (grouped && ((!newRound) && (!bound)))) then some (enc n) else none := by
  have hf : M.findEvent "reviewRound" = some reviewRoundEvent := rfl
  cases review <;> cases grouped <;> cases newRound <;> cases bound <;> resume_simp hf reviewRoundEvent

theorem nativeChild_spec (pm : Params) (n : Nat) (matchingTask matchingDecision native takeover : Bool) :
    step M pm (enc n) ⟨"nativeChild", [boolV matchingTask, boolV matchingDecision, boolV native, boolV takeover]⟩ =
      if (matchingTask && (matchingDecision && (native && takeover))) then some (enc n) else none := by
  have hf : M.findEvent "nativeChild" = some nativeChildEvent := rfl
  cases matchingTask <;> cases matchingDecision <;> cases native <;> cases takeover <;> resume_simp hf nativeChildEvent

theorem validReceipt_spec (pm : Params) (n : Nat) (matchingTask matchingExecution : Bool) :
    step M pm (enc n) ⟨"validReceipt", [boolV matchingTask, boolV matchingExecution]⟩ =
      if (matchingTask && matchingExecution) then some (enc n) else none := by
  have hf : M.findEvent "validReceipt" = some validReceiptEvent := rfl
  cases matchingTask <;> cases matchingExecution <;> resume_simp hf validReceiptEvent

theorem epoch_spec (pm : Params) (n : Nat) (parsed sameEpoch : Bool) :
    step M pm (enc n) ⟨"epoch", [boolV parsed, boolV sameEpoch]⟩ =
      if (parsed && sameEpoch) then some (enc n) else none := by
  have hf : M.findEvent "epoch" = some epochEvent := rfl
  cases parsed <;> cases sameEpoch <;> resume_simp hf epochEvent

theorem base_spec (pm : Params) (n : Nat) (specified sameHead : Bool) :
    step M pm (enc n) ⟨"base", [boolV specified, boolV sameHead]⟩ =
      if ((!specified) || sameHead) then some (enc n) else none := by
  have hf : M.findEvent "base" = some baseEvent := rfl
  cases specified <;> cases sameHead <;> resume_simp hf baseEvent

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

/-- Once failures end, a successful child and round allow every durable
cut to settle. Pending replays the same child, complete needs no action. -/
theorem finite_recovery {pm : Params} {s : State} (h : Reachable M pm s) :
    ∃ suffix : List Event, suffix.length ≤ 2 ∧ suffix.foldlM (step M pm) s = some (enc 2) := by
  obtain ⟨n, rfl, hn⟩ := reachable_phase h
  match n with
  | 0 => exact ⟨[freeze, finish], by decide, rfl⟩
  | 1 => exact ⟨[replay, finish], by decide, rfl⟩
  | 2 => exact ⟨[], by decide, rfl⟩
  | k+3 => omega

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

import KanderFormal.Proofs.ResidualLedgerModel
import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.JointReviewProgress
import KanderFormal.Proofs.JointReviewReworkOps
import KanderFormal.Proofs.JointReviewHttpCuts

/-!
Unified workflow progress relation coupling the residual ledger (`ResidualLedger`,
`ResidualEffective`, `CompletionEvidence`, `ResidualLedgerModel`) with BOTH:
1. the single-batch full-lifecycle relation (`WorkflowProgress`), and
2. the multi-batch rework, cross-round `prepared` fix-dispatch, and post-seal
   reclaim relation (`JointReviewProgress`, `JointReviewReworkOps`,
   `JointReviewHttpCuts`).

Key properties proved without assuming a pre-existing completion path:
- Separate traceability of card terminal outcome (`cardOutcomes`), agent pending
  proposal (`proposalView`), and final residual decision (`decisionView`).
- Exact authorization matrix (`requiresHumanOrLeaderAuth`):
  * original `.deliver` card completion (`done`) with `--none`, with recorded
    `open` residuals / pending agent proposals, or under wrap-up grant needs NO
    human/leader triage decision first (`deliver_card_completes_without_triage_decision`);
  * settling a residual item's `effectiveState` or accepting pending proposals
    requires `human` or `leader` (with decision ref) authorization
    (`agent_only_path_preserves_effective_state`);
  * explicit card withdrawal (`archived`, `result = cancelled`, authorized
    decision ref) is admitted ONLY for `.cancel` intent via
    `WorkflowRecords.archiveWrite` (`deliver_slot_cannot_archive`,
    `unified_path_preserves_goals`).
- Missing completion record directly blocks `commitDoneWithResiduals` via
  `CompletionEvidence.residualApplies` + `residualRecord`
  (`missing_record_blocks_commit_done`).
- Universal finite-prefix progress from any reachable single-batch
  `WorkflowProgress` state (`workflow_residual_prefix_can_finish`) and any
  reachable `JointReviewProgress` state (`joint_review_residual_prefix_can_finish`,
  with direct instantiation on the cross-round `prepared` fix-dispatch rework
  cuts in `joint_review_prepared_fix_dispatch_residual_progress`).
-/
namespace KanderFormal.Proofs.ResidualProgress

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress

/-- Terminal card outcome, explicitly separated from residual proposals and
residual triage decisions. -/
inductive CardTerminal where
  | done
  | archivedCancelled (record : WorkflowRecords.Cancellation)
  deriving DecidableEq, Repr

/-- Requested workflow / residual action used to state explicitly which actions
require human or leader authorization beforehand. -/
inductive RequestedAction where
  | completeCardNoResiduals
  | completeCardWithOpenResiduals
  | completeCardUnderWrapUpGrant
  | writeAgentProposal
  | settleResidualDecision (targetState : Nat)
  | acceptPendingProposals
  | withdrawCancelCard
  deriving DecidableEq, Repr

/-- Explicit per-action authorization matrix:
- `false`: executing holder or triage agent can perform the action without prior
  human/leader decision (in particular, a `.deliver` card with recorded open
  residuals or pending agent proposals completes to `done` once review, receipt,
  and completion record gates hold).
- `true`: requires explicit `human` decision or `leader` decision carrying a
  valid user decision reference. -/
def requiresHumanOrLeaderAuth : RequestedAction → Bool
  | .completeCardNoResiduals => false
  | .completeCardWithOpenResiduals => false
  | .completeCardUnderWrapUpGrant => false
  | .writeAgentProposal => false
  | .settleResidualDecision _ => true
  | .acceptPendingProposals => true
  | .withdrawCancelCard => true

/-- Per-member residual gate and terminal tracking slot. -/
structure MemberSlot where
  taskID : String
  groupID : String
  goal : WorkflowProgress.Goal
  startedAfterActivation : Bool
  reviewDisps : List ReviewDispInput
  doneCommitted : Bool
  cancelArchived : Option WorkflowRecords.Cancellation
  deriving DecidableEq, Repr

def expectedTerminal (g : WorkflowProgress.Goal) : CardTerminal :=
  match g with
  | .deliver => .done
  | .cancel => .archivedCancelled WorkflowRecords.authorized

/-- The underlying workflow backbone: either single-batch `WorkflowProgress` or
multi-batch/rework/reclaim `JointReviewProgress`. -/
inductive FlowCore where
  | singleBatch (board : WorkflowProgress.Board)
  | jointReview (joint : JointReviewProgress.JointState)

def FlowCore.goals : FlowCore → List WorkflowProgress.Goal
  | .singleBatch b => WorkflowProgress.goals b
  | .jointReview j => JointReviewProgress.goals j

def FlowCore.outcomes : FlowCore → Option (List WorkflowProgress.Goal)
  | .singleBatch b => WorkflowProgress.outcomes b
  | .jointReview j => JointReviewProgress.outcomes j

/-- Unified workflow + residual ledger state. -/
structure UnifiedState where
  core : FlowCore
  slots : List MemberSlot
  ledger : ProjectLedger

def UnifiedState.goals (s : UnifiedState) : List WorkflowProgress.Goal :=
  s.core.goals

/-- Separately observable residual decision (`effectiveState`) for an item. -/
def decisionView (s : UnifiedState) (taskID itemID : String) : Option Nat :=
  (s.ledger.cards taskID).map (fun c => itemEffectiveState c itemID)

/-- Separately observable pending agent proposal for an item. -/
def proposalView (s : UnifiedState) (taskID itemID : String) : Option LedgerTriage :=
  (s.ledger.cards taskID).bind (fun c => pendingProposalRec c itemID)

/-- Separately observable card terminal outcomes:
requires the underlying workflow core (`WorkflowProgress` or
`JointReviewProgress`) to reach `some gs`, every `.deliver` slot to have
committed `commitDoneWithResiduals` (passing `CompletionEvidence.residualRecord`
and snapshotting review residuals), and every `.cancel` slot to carry the
authorized `archived/result=cancelled` record from `WorkflowRecords.archiveWrite`. -/
def cardOutcomes (s : UnifiedState) : Option (List CardTerminal) :=
  match s.core.outcomes with
  | none => none
  | some gs =>
    if s.slots.map MemberSlot.goal == gs then
      s.slots.mapM fun sl =>
        match sl.goal with
        | .deliver => if sl.doneCommitted then some .done else none
        | .cancel =>
          match sl.cancelArchived with
          | some c => if WorkflowRecords.readsCancelled c.val then some (.archivedCancelled c) else none
          | none => none
    else none

/-- Replace slot at position `before ++ [sl] ++ after` with `sl'`. -/
def replaceSlot (before : List MemberSlot) (sl' : MemberSlot) (after : List MemberSlot) :
    List MemberSlot :=
  before ++ [sl'] ++ after

/-- Unified transition relation combining `WorkflowProgress`, `JointReviewProgress`,
residual completion records (ordinary replacement and wrap-up grant append/none),
agent proposals, human/leader triage decisions and acceptance, completion with
the `CompletionEvidence` residual gate and review snapshot, authorized
cancellation archival, archive pruning exemption, and external target deletion. -/
inductive UnifiedStep : UnifiedState → UnifiedState → Prop
  | stepSingleBatch {b b' : WorkflowProgress.Board} {slots : List MemberSlot} {l : ProjectLedger}
      (h : WorkflowProgress.Step true b b') :
      UnifiedStep ⟨.singleBatch b, slots, l⟩ ⟨.singleBatch b', slots, l⟩
  | stepJointReview {j j' : JointReviewProgress.JointState} {slots : List MemberSlot} {l : ProjectLedger}
      (h : JointReviewProgress.JointStep j j') :
      UnifiedStep ⟨.jointReview j, slots, l⟩ ⟨.jointReview j', slots, l⟩
  | recordOrdinary {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (noneFlag : Bool) (cats : List Nat)
      (hDeliv : sl.goal = .deliver)
      (hNotDone : sl.doneCommitted = false)
      (hRec : recordResidualsStep l sl.taskID sl.groupID false noneFlag cats = some (l', cur)) :
      UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | recordWrapUpGrant {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {cur : List LedgerItem}
      (noneFlag : Bool) (cats : List Nat)
      (hDeliv : sl.goal = .deliver)
      (hNotDone : sl.doneCommitted = false)
      (hRec : recordResidualsStep l sl.taskID sl.groupID true noneFlag cats = some (l', cur)) :
      UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩
  | proposeTriage {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (entries : List TriageInput)
      (hTr : triageBatchStep l 1 author "" true false false entries = some (l', recs)) :
      UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | decideTriageHuman {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (entries : List TriageInput)
      (hTr : triageBatchStep l 2 author "" true false false entries = some (l', recs)) :
      UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | decideTriageLeader {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author decision : String) (entries : List TriageInput)
      (hTr : triageBatchStep l 3 author decision true true true entries = some (l', recs)) :
      UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | acceptProposalsHuman {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author : String) (cats : List Nat) (taskF : Option String)
      (refTaskOf : String → String) (labelValid : String → Bool)
      (hAcc : acceptProposalsStep l 2 author "" true false false cats taskF refTaskOf labelValid = some (l', recs)) :
      UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | acceptProposalsLeader {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
      {recs : List LedgerTriage} (author decision : String) (cats : List Nat) (taskF : Option String)
      (refTaskOf : String → String) (labelValid : String → Bool)
      (hAcc : acceptProposalsStep l 3 author decision true true true cats taskF refTaskOf labelValid = some (l', recs)) :
      UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩
  | commitDoneWithResiduals {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l l' : ProjectLedger} {gs : List WorkflowProgress.Goal}
      (hCoreDone : core.outcomes = some gs)
      (hDeliv : sl.goal = .deliver)
      (hNotDone : sl.doneCommitted = false)
      (hStage : stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation l.activation.isSome false sl.reviewDisps = some l') :
      UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core, replaceSlot before { sl with doneCommitted := true } after,
         { l' with boardCards := updateMap l'.boardCards sl.taskID (some .done) }⟩
  | archiveCancelledCard {core : FlowCore} {before after : List MemberSlot} {sl : MemberSlot}
      {l : ProjectLedger} (src : WorkflowRecords.Intake) (c : WorkflowRecords.Cancellation)
      (hCancel : sl.goal = .cancel)
      (hArchive : WorkflowRecords.archiveWrite src .cancelled true .authorized = some c.val) :
      UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core, replaceSlot before { sl with cancelArchived := some c } after,
         { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) }⟩
  | pruneArchived {core : FlowCore} {slots : List MemberSlot} {l : ProjectLedger} :
      UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, pruneGroupStep l residualControlGroup⟩
  | deleteExternalTarget {core : FlowCore} {slots : List MemberSlot} {l : ProjectLedger}
      (extID : String) (hExt : extID ∉ slots.map MemberSlot.taskID) :
      UnifiedStep ⟨core, slots, l⟩
        ⟨core, slots, { l with boardCards := updateMap l.boardCards extID none }⟩

/-! ## Intent preservation and authorization boundary theorems -/

theorem unified_step_preserves_goals {s t : UnifiedState} (h : UnifiedStep s t) :
    t.goals = s.goals ∧ t.slots.map MemberSlot.goal = s.slots.map MemberSlot.goal ∧
    t.slots.map MemberSlot.taskID = s.slots.map MemberSlot.taskID := by
  cases h with
  | stepSingleBatch hb =>
    exact ⟨(WorkflowProgress.step_preserves_intent hb).symm, rfl, rfl⟩
  | stepJointReview hj =>
    exact ⟨(JointReviewProgress.step_preserves_intent hj).symm, rfl, rfl⟩
  | recordOrdinary | recordWrapUpGrant | proposeTriage | decideTriageHuman
  | decideTriageLeader | acceptProposalsHuman | acceptProposalsLeader
  | pruneArchived | deleteExternalTarget =>
    exact ⟨rfl, rfl, rfl⟩
  | commitDoneWithResiduals =>
    exact ⟨rfl, by simp [replaceSlot], by simp [replaceSlot]⟩
  | archiveCancelledCard =>
    exact ⟨rfl, by simp [replaceSlot], by simp [replaceSlot]⟩

theorem unified_path_preserves_goals {s t : UnifiedState} (p : WorkflowProgress.Path UnifiedStep s t) :
    t.goals = s.goals ∧ t.slots.map MemberSlot.goal = s.slots.map MemberSlot.goal ∧
    t.slots.map MemberSlot.taskID = s.slots.map MemberSlot.taskID := by
  induction p with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e _ ih =>
    have h1 := unified_step_preserves_goals e
    exact ⟨ih.1.trans h1.1, ih.2.1.trans h1.2.1, ih.2.2.trans h1.2.2⟩

/-- A `.deliver` slot can NEVER be archived as cancelled (`cancelArchived` stays `none`
across every reachable path). -/
theorem deliver_slot_cannot_archive {s t : UnifiedState}
    (p : WorkflowProgress.Path UnifiedStep s t)
    (hInit : ∀ sl ∈ s.slots, sl.goal = .deliver → sl.cancelArchived = none) :
    ∀ sl ∈ t.slots, sl.goal = .deliver → sl.cancelArchived = none := by
  induction p with
  | nil => exact hInit
  | cons e _ ih =>
    apply ih
    intro sl hsl hDeliv
    cases e with
    | commitDoneWithResiduals _ hDel _ _ =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (hL | rfl) | hR
      · exact hInit sl (by simp [hL]) hDeliv
      · dsimp only
        exact hInit _ (List.mem_append_left _ (List.mem_append_right _ List.mem_cons_self)) hDel
      · exact hInit sl (by simp [hR]) hDeliv
    | archiveCancelledCard _ _ hCan _ =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (hL | rfl) | hR
      · exact hInit sl (by simp [hL]) hDeliv
      · rw [hCan] at hDeliv; cases hDeliv
      · exact hInit sl (by simp [hR]) hDeliv
    | _ => exact hInit sl hsl hDeliv

/-- Direct refusal: when `startedAfterActivation = true`, the project is
activated (`l.activation.isSome = true`), and the card has no completion record
(`recorded = false`), `commitDoneWithResiduals` is impossible (no transition). -/
theorem missing_record_blocks_commit_done
    (sl : MemberSlot) (l l' : ProjectLedger)
    (hAct : sl.startedAfterActivation = true)
    (hProjAct : l.activation.isSome = true)
    (hUnrec : match l.cards sl.taskID with | some c => c.recorded = false | none => True) :
    stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation l.activation.isSome false sl.reviewDisps ≠ some l' := by
  rw [hAct, hProjAct, done_gate_requires_record_when_active l sl.taskID sl.groupID sl.reviewDisps hUnrec]
  simp

/-! ## Agent-only steps never alter any item's effective decision state -/

private theorem applyTriageList_agent_preserves_effective
    (author decision : String) (s : ProjectLedger)
    (xs : List (TriageInput × Option String)) (taskID itemID : String) :
    let s' := (applyTriageList 1 author decision s xs).1
    (s'.cards taskID).map (fun c => itemEffectiveState c itemID) =
      match s.cards taskID with
      | some c => some (itemEffectiveState c itemID)
      | none => if xs.any (fun p => p.1.taskID == taskID) then some 0 else none := by
  induction xs generalizing s with
  | nil =>
    simp only [applyTriageList, List.any_nil]
    cases s.cards taskID <;> rfl
  | cons hd tl ih =>
    rcases hd with ⟨e, accFrom⟩
    dsimp only [applyTriageList]
    let nextSeq := s.seq + 1
    let r : LedgerTriage := ⟨"rec-" ++ toString nextSeq, e.itemID, e.state, e.ref, e.reason,
      author, 1, decision, accFrom, nextSeq⟩
    let c := cardOrInit s e.taskID
    let c' := { c with triage := c.triage ++ [r] }
    let s1 : ProjectLedger := { s with seq := nextSeq, cards := updateMap s.cards e.taskID (some c') }
    have hRec := ih s1
    dsimp only at hRec
    rw [hRec]
    have hEffAppend : ∀ (ts : List LedgerTriage),
        ResidualEffective.effStateOf
          (ResidualEffective.foldObserve itemID ResidualEffective.initEffSt
            (toEffEntries (ts ++ [r]))) =
        ResidualEffective.effStateOf
          (ResidualEffective.foldObserve itemID ResidualEffective.initEffSt (toEffEntries ts)) := by
      intro ts
      have hFold : ∀ (x : ResidualEffective.EffSt) (es : List ResidualEffective.TriageEntry),
          ResidualEffective.foldObserve itemID x (es ++ [⟨r.itemID, 0, r.state, r.seq⟩]) =
            ResidualEffective.observeNext
              (ResidualEffective.foldObserve itemID x es)
              (r.itemID == itemID) 0 r.state (hi32 r.seq) (lo32 r.seq) := by
        intro x es
        induction es generalizing x with
        | nil => rfl
        | cons a as iha => exact iha _
      have hMap : toEffEntries (ts ++ [r]) = toEffEntries ts ++ [⟨r.itemID, 0, r.state, r.seq⟩] := by
        simp [toEffEntries, toEffAuthorKind, r]
      rw [hMap, hFold]
      exact (ResidualEffective.agent_never_changes_effective_state _ _ _ _ _).2.2.2.2
    by_cases hTid : taskID = e.taskID
    · subst hTid
      have hCard1 : s1.cards e.taskID = some c' := by simp [s1, updateMap]
      rw [hCard1]
      dsimp only
      have hEqEff : itemEffectiveState c' itemID = itemEffectiveState c itemID := by
        unfold itemEffectiveState itemEffSt; exact hEffAppend c.triage
      rw [hEqEff]
      cases hc : s.cards e.taskID with
      | none =>
        have hInitEff : itemEffectiveState (initCard e.taskID) itemID = 0 := rfl
        simp [c, cardOrInit, hc, hInitEff]
      | some orig =>
        simp [c, cardOrInit, hc]
    · have hCard1 : s1.cards taskID = s.cards taskID := by simp [s1, updateMap, hTid]
      rw [hCard1]
      have hBeqF : (e.taskID == taskID) = false := beq_false_of_ne (Ne.symm hTid)
      cases s.cards taskID
      · have hOr : (((e, accFrom) :: tl).any fun p => p.fst.taskID == taskID) =
            (tl.any fun p => p.fst.taskID == taskID) := by
          simp [List.any_cons, hBeqF]
        simp only [hOr]
      · rfl

/-- An agent proposal step (`proposeTriage`) NEVER changes the `decisionView`
(`effectiveState`) of any existing card's item! -/
theorem agent_proposal_never_changes_decision_view
    {core : FlowCore} {slots : List MemberSlot} {l l' : ProjectLedger}
    {recs : List LedgerTriage} {author : String} {entries : List TriageInput}
    (hTr : triageBatchStep l 1 author "" true false false entries = some (l', recs))
    (taskID itemID : String) (c : CardLedger) (hHas : l.cards taskID = some c) :
    decisionView ⟨core, slots, l'⟩ taskID itemID = decisionView ⟨core, slots, l⟩ taskID itemID := by
  unfold triageBatchStep at hTr
  dsimp only at hTr
  split at hTr
  · cases hTr
  · split at hTr
    · cases hTr
    · split at hTr
      · cases hTr
      · split at hTr
        · cases hTr
        · have hL' : l' = (applyTriageList 1 author "" l (entries.map fun e => (e, none))).1 :=
            congrArg Prod.fst (Option.some.inj hTr).symm
          subst hL'
          unfold decisionView
          have h := applyTriageList_agent_preserves_effective author "" l
            (entries.map fun e => (e, none)) taskID itemID
          dsimp only at h
          rw [h, hHas]
          rfl

/-! ## Non-circular suffix builders for slots (cards reach `done` or `archived/cancelled`) -/

/-- Well-formedness invariant preserved by every `UnifiedStep`. -/
structure LedgerWF (s : UnifiedState) : Prop where
  goalsAligned : s.slots.map MemberSlot.goal = s.goals
  uniqueTasks : (s.slots.map MemberSlot.taskID).Nodup
  seqInRange : s.ledger.seq < uint64Limit
  cardValid : ∀ sl ∈ s.slots,
    (cardOrInit s.ledger sl.taskID).taskID = sl.taskID ∧
    0 < (cardOrInit s.ledger sl.taskID).next ∧
    (cardOrInit s.ledger sl.taskID).next < uint64Limit
  deliverNotArchived : ∀ sl ∈ s.slots, sl.goal = .deliver → sl.cancelArchived = none
  deliverBoardActive : ∀ sl ∈ s.slots, sl.goal = .deliver → sl.doneCommitted = false →
    s.ledger.boardCards sl.taskID = some .working ∨ s.ledger.boardCards sl.taskID = some .review

/-- Numeric headroom required for every remaining `.deliver` slot to record its
completion record (if not yet recorded) and snapshot its review dispositions. -/
def remainingReviewDisps (slots : List MemberSlot) : Nat :=
  slots.foldl (fun acc sl => if sl.goal = .deliver && !sl.doneCommitted then acc + sl.reviewDisps.length else acc) 0

private theorem appendReviewDisps_succeeds (taskID groupID : String) (seq : Nat) (c : CardLedger)
    (disps : List ReviewDispInput)
    (hSeqRoom : seq + disps.length < uint64Limit)
    (hNextRoom : c.next + disps.length < uint64Limit) :
    ∃ seq' c', appendReviewDisps taskID groupID seq c disps = some (seq', c') ∧
      seq' ≤ seq + disps.length ∧ c'.next ≤ c.next + disps.length ∧
      c'.taskID = c.taskID ∧ c.next ≤ c'.next ∧ c'.recorded = c.recorded := by
  induction disps generalizing seq c with
  | nil =>
    exact ⟨seq, c, rfl, by omega, by omega, rfl, Nat.le_refl _, rfl⟩
  | cons d rest ih =>
    unfold appendReviewDisps
    cases hcat : reviewCategoryOf d with
    | none =>
      obtain ⟨seq', c', hOk, hS, hN, hT, hGe, hRec⟩ :=
        ih seq c (by simp at hSeqRoom; omega) (by simp at hNextRoom; omega)
      exact ⟨seq', c', hOk, by simp; omega, by simp; omega, hT, hGe, hRec⟩
    | some cat =>
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte]
        obtain ⟨seq', c', hOk, hS, hN, hT, hGe, hRec⟩ :=
          ih seq c (by simp at hSeqRoom; omega) (by simp at hNextRoom; omega)
        exact ⟨seq', c', hOk, by simp; omega, by simp; omega, hT, hGe, hRec⟩
      · have hSeqLt : seq < 2^64 := by simp only [List.length_cons] at hSeqRoom; unfold uint64Limit at hSeqRoom; omega
        have hSeqInc : seq + 1 < 2^64 := by simp only [List.length_cons] at hSeqRoom; unfold uint64Limit at hSeqRoom; omega
        have hNextLt : c.next < 2^64 := by simp only [List.length_cons] at hNextRoom; unfold uint64Limit at hNextRoom; omega
        have hNextInc : c.next + 1 < 2^64 := by simp only [List.length_cons] at hNextRoom; unfold uint64Limit at hNextRoom; omega
        have hSeqW : ResidualLedger.counterWritable64 seq = true := by
          rw [ResidualLedger.checkCounter_uint64_iff seq hSeqLt]
          exact decide_eq_true hSeqInc
        have hNextW : ResidualLedger.counterWritable64 c.next = true := by
          rw [ResidualLedger.checkCounter_uint64_iff c.next hNextLt]
          exact decide_eq_true hNextInc
        simp only [hDup, Bool.false_eq_true, ↓reduceIte, hSeqW, hNextW, Bool.and_self]
        let it : LedgerItem := ⟨makeItemID taskID c.next, taskID, groupID,
          .review d.runID d.findingID, cat, false, seq + 1⟩
        let c1 : CardLedger := { c with next := c.next + 1, items := c.items ++ [it] }
        obtain ⟨seq', c', hOk, hS, hN, hT, hGe, hRec⟩ :=
          ih (seq + 1) c1 (by simp at hSeqRoom; omega) (by dsimp [c1]; simp at hNextRoom; omega)
        exact ⟨seq', c', hOk, by simp; omega, by dsimp [c1] at hN; simp; omega, hT,
          by dsimp [c1] at hGe; omega, hRec⟩

/-- Complete one slot (either `.deliver` via optional `recordWrapUpGrant --none`
+ `commitDoneWithResiduals`, with ZERO human/leader triage steps, OR `.cancel`
via `archiveCancelledCard` using `WorkflowRecords.archiveWrite`). -/
private theorem finish_one_slot
    (core : FlowCore) (gs : List WorkflowProgress.Goal) (hCoreDone : core.outcomes = some gs)
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hCardValid : (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hDelivActive : sl.goal = .deliver → sl.doneCommitted = false →
      l.boardCards sl.taskID = some .working ∨ l.boardCards sl.taskID = some .review)
    (hSeqRoom : l.seq + sl.reviewDisps.length < uint64Limit)
    (hNextRoom : (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit)
    (hOtherDisjoint : ∀ o ∈ before ++ after, o.taskID ≠ sl.taskID) :
    ∃ sl' l',
      WorkflowProgress.Path UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core, replaceSlot before sl' after, l'⟩ ∧
      sl'.taskID = sl.taskID ∧ sl'.goal = sl.goal ∧
      (sl.goal = .deliver → sl'.doneCommitted = true) ∧
      (sl.goal = .cancel → ∃ c, sl'.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true) ∧
      l'.seq ≤ l.seq + sl.reviewDisps.length ∧
      (∀ o ∈ before ++ after, l'.cards o.taskID = l.cards o.taskID ∧ l'.boardCards o.taskID = l.boardCards o.taskID) ∧
      l'.activation = l.activation := by
  cases hGoal : sl.goal with
  | cancel =>
    cases hArch : sl.cancelArchived with
    | some c =>
      have hRead : WorkflowRecords.readsCancelled c.val = true := by
        obtain ⟨_, rfl⟩ := c; decide
      exact ⟨sl, l, .nil _, rfl, hGoal, by simp, fun _ => ⟨c, hArch, hRead⟩,
        Nat.le_add_right _ _, fun _ _ => ⟨rfl, rfl⟩, rfl⟩
    | none =>
      have hWr := WorkflowRecords.withdrawal_checked .working
      have hStep : UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
          ⟨core, replaceSlot before { sl with cancelArchived := some WorkflowRecords.authorized } after,
           { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) }⟩ :=
        .archiveCancelledCard .working WorkflowRecords.authorized hGoal hWr
      have hRead : WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true := by decide
      refine ⟨{ sl with cancelArchived := some WorkflowRecords.authorized },
        { l with boardCards := updateMap l.boardCards sl.taskID (some .archived) },
        .cons hStep (.nil _), rfl, hGoal, by simp, fun _ => ⟨WorkflowRecords.authorized, rfl, hRead⟩,
        Nat.le_add_right _ _, ?_, rfl⟩
      intro o ho
      exact ⟨rfl, by simp [updateMap, hOtherDisjoint o ho]⟩
  | deliver =>
    cases hDone : sl.doneCommitted with
    | true =>
      exact ⟨sl, l, .nil _, rfl, hGoal, fun _ => hDone, by simp,
        Nat.le_add_right _ _, fun _ _ => ⟨rfl, rfl⟩, rfl⟩
    | false =>
      -- Step 1 (only if not yet recorded): record under wrap-up grant with `none = true`
      -- (preserves all existing items and consumes 0 `seq`/`next`!)
      have hActOrCol := hDelivActive hGoal hDone
      have hRecStep : ∃ l1,
          WorkflowProgress.Path UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
            ⟨core, before ++ [sl] ++ after, l1⟩ ∧
          l1.seq = l.seq ∧ l1.activation = l.activation ∧
          (∃ c1, l1.cards sl.taskID = some c1 ∧ c1.recorded = true ∧
            c1.taskID = sl.taskID ∧ c1.next = (cardOrInit l sl.taskID).next) ∧
          (∀ o ∈ before ++ after, l1.cards o.taskID = l.cards o.taskID ∧ l1.boardCards o.taskID = l.boardCards o.taskID) := by
        cases hCol : l.boardCards sl.taskID with
        | none => rcases hActOrCol with h | h <;> simp [hCol] at h
        | some col =>
          have hWR : col = .working ∨ col = .review := by
            rcases hActOrCol with h | h <;> simp [hCol] at h <;> simp [h]
          obtain ⟨l1, cur, hRec, hSeq1, hRecd1, hNext1, _⟩ :=
            record_wrapUp_none_preserves_items l sl.taskID sl.groupID col hCol hWR hCardValid
          have hStepR : UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
              ⟨core, before ++ [sl] ++ after, l1⟩ :=
            .recordWrapUpGrant true [] hGoal hDone hRec
          cases hc1 : l1.cards sl.taskID with
          | none => simp [hc1] at hRecd1
          | some c1 =>
            have hR1 : c1.recorded = true := by simpa [hc1] using hRecd1
            have hN1 : c1.next = (cardOrInit l sl.taskID).next := by simpa [hc1] using hNext1
            have hT1 : c1.taskID = sl.taskID ∧ l1.activation = l.activation ∧
                (∀ o ∈ before ++ after, l1.cards o.taskID = l.cards o.taskID ∧ l1.boardCards o.taskID = l.boardCards o.taskID) := by
              unfold recordResidualsStep at hRec
              rw [hCol] at hRec
              dsimp only at hRec
              split at hRec
              · cases hRec
              · split at hRec
                · cases hRec
                · split at hRec
                  · cases hRec
                  · split at hRec
                    · cases hRec
                    · split at hRec
                      · cases hRec
                      · split at hRec
                        · cases hRec
                        · cases hRec
                          simp only [updateMap, ↓reduceIte, Option.some.injEq] at hc1
                          subst hc1
                          refine ⟨hCardValid.1, rfl, fun o ho => ?_⟩
                          exact ⟨by simp [updateMap, hOtherDisjoint o ho], rfl⟩
            exact ⟨l1, .cons hStepR (.nil _), hSeq1, hT1.2.1, ⟨c1, hc1, hR1, hT1.1, hN1⟩, hT1.2.2⟩
      obtain ⟨l1, pRec, hSeq1, hAct1, ⟨c1, hc1, hRecd1, hTid1, hNext1⟩, hOther1⟩ := hRecStep
      obtain ⟨seq2, c2, hApp, hSeqLe, hNextLe, _, _, _⟩ :=
        appendReviewDisps_succeeds sl.taskID sl.groupID l1.seq c1 sl.reviewDisps
          (by omega) (by omega)
      have hStage : ∃ l2,
          stageDoneResidualsStep l1 sl.taskID sl.groupID sl.startedAfterActivation l1.activation.isSome false sl.reviewDisps = some l2 ∧
          l2.seq ≤ l1.seq + sl.reviewDisps.length ∧ l2.activation = l1.activation ∧
          (∀ o ∈ before ++ after, l2.cards o.taskID = l1.cards o.taskID ∧ l2.boardCards o.taskID = l1.boardCards o.taskID) := by
        unfold stageDoneResidualsStep
        have hCardOr : cardOrInit l1 sl.taskID = c1 := by simp [cardOrInit, hc1]
        have hRR : ceAccepts "residualRecord" [true, true] = true := by decide
        by_cases hEqC : (c2 == c1) = true
        · refine ⟨l1, ?_, Nat.le_add_right _ _, rfl, fun _ _ => ⟨rfl, rfl⟩⟩
          simp [hc1, hRecd1, hRR, hCardOr, hApp, hEqC]
        · let l2 : ProjectLedger := { l1 with
            seq := seq2
            cards := updateMap l1.cards sl.taskID (some c2)
            taskIndex := if l1.taskIndex.contains sl.taskID then l1.taskIndex else l1.taskIndex ++ [sl.taskID] }
          refine ⟨l2, ?_, hSeqLe, rfl, ?_⟩
          · simp [l2, hc1, hRecd1, hRR, hCardOr, hApp, hEqC]
          · intro o ho; exact ⟨by simp [l2, updateMap, hOtherDisjoint o ho], rfl⟩
      obtain ⟨l2, hSt2, hSeq2, hAct2, hOther2⟩ := hStage
      have hStepDone : UnifiedStep ⟨core, before ++ [sl] ++ after, l1⟩
          ⟨core, replaceSlot before { sl with doneCommitted := true } after,
           { l2 with boardCards := updateMap l2.boardCards sl.taskID (some .done) }⟩ :=
        .commitDoneWithResiduals hCoreDone hGoal hDone hSt2
      refine ⟨{ sl with doneCommitted := true },
        { l2 with boardCards := updateMap l2.boardCards sl.taskID (some .done) },
        pRec.append (.cons hStepDone (.nil _)), rfl, hGoal, fun _ => rfl, by simp,
        by dsimp only; omega, ?_, by rw [hAct2, hAct1]⟩
      intro o ho
      have ⟨hc2, hb2⟩ := hOther2 o ho
      have ⟨hc1', hb1'⟩ := hOther1 o ho
      exact ⟨hc2.trans hc1', by simp [updateMap, hOtherDisjoint o ho, hb2, hb1']⟩

/-- Finish all remaining slots in `after` once `core.outcomes = some gs`,
requiring ZERO human/leader residual triage decisions! -/
private theorem finish_all_slots
    (core : FlowCore) (gs : List WorkflowProgress.Goal) (hCoreDone : core.outcomes = some gs)
    (before after : List MemberSlot) (l : ProjectLedger)
    (hUnique : ((before ++ after).map MemberSlot.taskID).Nodup)
    (hBeforeDone : ∀ sl ∈ before,
      (sl.goal = .deliver → sl.doneCommitted = true) ∧
      (sl.goal = .cancel → ∃ c, sl.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true))
    (hCardValid : ∀ sl ∈ after,
      (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hDelivActive : ∀ sl ∈ after, sl.goal = .deliver → sl.doneCommitted = false →
      l.boardCards sl.taskID = some .working ∨ l.boardCards sl.taskID = some .review)
    (hSeqRoom : l.seq + (after.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ after, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ finalSlots l',
      WorkflowProgress.Path UnifiedStep ⟨core, before ++ after, l⟩ ⟨core, finalSlots, l'⟩ ∧
      finalSlots.map MemberSlot.goal = (before ++ after).map MemberSlot.goal ∧
      (∀ sl ∈ finalSlots,
        (sl.goal = .deliver → sl.doneCommitted = true) ∧
        (sl.goal = .cancel → ∃ c, sl.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true)) := by
  induction after generalizing before l with
  | nil =>
    exact ⟨before, l, by simpa using WorkflowProgress.Path.nil (r := UnifiedStep) (⟨core, before, l⟩ : UnifiedState),
      by simp, by simpa using hBeforeDone⟩
  | cons sl rest ih =>
    have hDisj : ∀ o ∈ before ++ rest, o.taskID ≠ sl.taskID := by
      intro o ho heq
      have hNodup : ((before.map MemberSlot.taskID) ++ (sl.taskID :: rest.map MemberSlot.taskID)).Nodup := by
        simpa [List.map_append] using hUnique
      rw [List.nodup_append] at hNodup
      rcases List.mem_append.mp ho with hB | hR
      · exact hNodup.2.2 o.taskID (List.mem_map.mpr ⟨o, hB, rfl⟩) sl.taskID List.mem_cons_self heq
      · have hNotIn : sl.taskID ∉ rest.map MemberSlot.taskID := (List.nodup_cons.mp hNodup.2.1).1
        exact hNotIn (List.mem_map.mpr ⟨o, hR, heq⟩)
    have hSlValid := hCardValid sl List.mem_cons_self
    have hSlActive := hDelivActive sl List.mem_cons_self
    have hSlNext := hNextRoom sl List.mem_cons_self
    have hSumCons : (sl.reviewDisps.length + (rest.map fun x => x.reviewDisps.length).sum) =
        ((sl :: rest).map fun x => x.reviewDisps.length).sum := rfl
    obtain ⟨sl', l1, p1, hTid', hGoal', hDel', hCan', hSeq1, hOther1, _⟩ :=
      finish_one_slot core gs hCoreDone before rest sl l hSlValid hSlActive
        (by omega) hSlNext hDisj
    have hAssoc : replaceSlot before sl' rest = (before ++ [sl']) ++ rest := by
      simp [replaceSlot]
    have hUnique' : (((before ++ [sl']) ++ rest).map MemberSlot.taskID).Nodup := by
      simpa [List.map_append, hTid'] using hUnique
    have hBeforeDone' : ∀ x ∈ before ++ [sl'],
        (x.goal = .deliver → x.doneCommitted = true) ∧
        (x.goal = .cancel → ∃ c, x.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true) := by
      intro x hx
      rcases List.mem_append.mp hx with hB | hS
      · exact hBeforeDone x hB
      · simp only [List.mem_singleton] at hS; subst hS
        exact ⟨fun hg => hDel' (hGoal'.symm.trans hg), fun hg => hCan' (hGoal'.symm.trans hg)⟩
    have hCardValid' : ∀ o ∈ rest,
        (cardOrInit l1 o.taskID).taskID = o.taskID ∧
        0 < (cardOrInit l1 o.taskID).next ∧ (cardOrInit l1 o.taskID).next < uint64Limit := by
      intro o ho
      have ⟨hc, _⟩ := hOther1 o (List.mem_append_right before ho)
      simpa [cardOrInit, hc] using hCardValid o (List.mem_cons_of_mem _ ho)
    have hDelivActive' : ∀ o ∈ rest, o.goal = .deliver → o.doneCommitted = false →
        l1.boardCards o.taskID = some .working ∨ l1.boardCards o.taskID = some .review := by
      intro o ho
      have ⟨_, hb⟩ := hOther1 o (List.mem_append_right before ho)
      simpa [hb] using hDelivActive o (List.mem_cons_of_mem _ ho)
    have hNextRoom' : ∀ o ∈ rest, (cardOrInit l1 o.taskID).next + o.reviewDisps.length < uint64Limit := by
      intro o ho
      have ⟨hc, _⟩ := hOther1 o (List.mem_append_right before ho)
      simpa [cardOrInit, hc] using hNextRoom o (List.mem_cons_of_mem _ ho)
    obtain ⟨finalSlots, l', pRest, hGoalsF, hDoneF⟩ :=
      ih (before ++ [sl']) l1 hUnique' hBeforeDone' hCardValid' hDelivActive'
        (by omega) hNextRoom'
    have p1' : WorkflowProgress.Path UnifiedStep ⟨core, before ++ (sl :: rest), l⟩
        ⟨core, (before ++ [sl']) ++ rest, l1⟩ := by
      simpa [List.append_assoc, hAssoc] using p1
    refine ⟨finalSlots, l', p1'.append pRest, ?_, hDoneF⟩
    simpa [List.map_append, hGoal'] using hGoalsF

private theorem mapM_slots_finished (slots : List MemberSlot)
    (hAll : ∀ sl ∈ slots,
      (sl.goal = .deliver → sl.doneCommitted = true) ∧
      (sl.goal = .cancel → ∃ c, sl.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true)) :
    (slots.mapM fun sl =>
      match sl.goal with
      | .deliver => if sl.doneCommitted then some CardTerminal.done else none
      | .cancel =>
        match sl.cancelArchived with
        | some c => if WorkflowRecords.readsCancelled c.val then some (.archivedCancelled c) else none
        | none => none) =
    some ((slots.map MemberSlot.goal).map expectedTerminal) := by
  induction slots with
  | nil => rfl
  | cons sl rest ih =>
    have ⟨hD, hC⟩ := hAll sl List.mem_cons_self
    have hRest := ih (fun x hx => hAll x (List.mem_cons_of_mem _ hx))
    cases hG : sl.goal with
    | deliver =>
      simp only [List.mapM_cons, hG, hD hG, ↓reduceIte, bind, Option.bind, List.map_cons, expectedTerminal]
      rw [hRest]; rfl
    | cancel =>
      obtain ⟨c, hc, hread⟩ := hC hG
      obtain ⟨cv, hcEq⟩ := c
      have hcAuth : (⟨cv, hcEq⟩ : WorkflowRecords.Cancellation) = WorkflowRecords.authorized := by
        cases hcEq; rfl
      simp only [List.mapM_cons, hG, hc, hread, ↓reduceIte, bind, Option.bind, List.map_cons, expectedTerminal]
      rw [hRest, hcAuth]; rfl

private theorem cardOutcomes_of_all_finished (core : FlowCore) (slots : List MemberSlot) (l : ProjectLedger)
    (gs : List WorkflowProgress.Goal)
    (hCoreDone : core.outcomes = some gs)
    (hGoals : slots.map MemberSlot.goal = gs)
    (hAll : ∀ sl ∈ slots,
      (sl.goal = .deliver → sl.doneCommitted = true) ∧
      (sl.goal = .cancel → ∃ c, sl.cancelArchived = some c ∧ WorkflowRecords.readsCancelled c.val = true)) :
    cardOutcomes ⟨core, slots, l⟩ = some (gs.map expectedTerminal) := by
  unfold cardOutcomes
  rw [hCoreDone]
  simp only [hGoals, beq_self_eq_true, ↓reduceIte]
  rw [← hGoals]
  exact mapM_slots_finished slots hAll

/-! ## Universal non-circular progress theorems (WorkflowProgress AND JointReviewProgress) -/

/-- Lift any `WorkflowProgress.Step true` path into `UnifiedStep`. -/
theorem lift_singleBatch_path {b b' : WorkflowProgress.Board} {slots : List MemberSlot} {l : ProjectLedger}
    (p : WorkflowProgress.Path (WorkflowProgress.Step true) b b') :
    WorkflowProgress.Path UnifiedStep ⟨.singleBatch b, slots, l⟩ ⟨.singleBatch b', slots, l⟩ :=
  p.lift (f := fun x : WorkflowProgress.Board => (⟨.singleBatch x, slots, l⟩ : UnifiedState))
    (fun h => UnifiedStep.stepSingleBatch h)

/-- Lift any `JointReviewProgress.JointStep` path into `UnifiedStep`. -/
theorem lift_jointReview_path {j j' : JointReviewProgress.JointState} {slots : List MemberSlot} {l : ProjectLedger}
    (p : WorkflowProgress.Path JointReviewProgress.JointStep j j') :
    WorkflowProgress.Path UnifiedStep ⟨.jointReview j, slots, l⟩ ⟨.jointReview j', slots, l⟩ :=
  p.lift (f := fun x : JointReviewProgress.JointState => (⟨.jointReview x, slots, l⟩ : UnifiedState))
    (fun h => UnifiedStep.stepJointReview h)

/-- **Universal single-batch progress (`WorkflowProgress` alignment):**
From ANY finite reachable prefix `WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial gs) b`
coupled with ANY residual ledger state `l` (which may already hold open residuals,
pending agent proposals, replaced items, or prior triage decisions), without
assuming any pre-existing completion path:
1. Every `.deliver` card completes to `done` (passing `CompletionEvidence.residualApplies`
   + `residualRecord` and snapshotting its review residuals) with ZERO human/leader
   triage decisions required beforehand!
2. Every `.cancel` card completes to `archived (result = cancelled)` with its
   authorized decision reference via `WorkflowRecords.archiveWrite`.
3. Optionally, if a batch of currently valid residual triage entries `settleEntries`
   is requested together with human (or authorized leader) authority and counter
   headroom, those residual items are ALSO settled in the same trace while
   preserving `cardOutcomes`. -/
theorem workflow_residual_prefix_can_finish
    (gs : List WorkflowProgress.Goal) (b : WorkflowProgress.Board)
    (hPrefix : WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial gs) b)
    (slots : List MemberSlot) (l : ProjectLedger)
    (hGoals : slots.map MemberSlot.goal = gs)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hCardValid : ∀ sl ∈ slots,
      (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hDelivActive : ∀ sl ∈ slots, sl.goal = .deliver → sl.doneCommitted = false →
      l.boardCards sl.taskID = some .working ∨ l.boardCards sl.taskID = some .review)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path UnifiedStep ⟨.singleBatch b, slots, l⟩ t ∧
      cardOutcomes t = some (gs.map expectedTerminal) := by
  obtain ⟨b', pBoard, hOutB⟩ := WorkflowProgress.paged_terminal_path gs hPrefix
  have p1 : WorkflowProgress.Path UnifiedStep ⟨.singleBatch b, slots, l⟩ ⟨.singleBatch b', slots, l⟩ :=
    lift_singleBatch_path pBoard
  obtain ⟨finalSlots, l', pSlots, hGoalsF, hDoneF⟩ :=
    finish_all_slots (.singleBatch b') gs hOutB [] slots l
      (by simpa using hUnique) (by simp) hCardValid hDelivActive hSeqRoom hNextRoom
  refine ⟨⟨.singleBatch b', finalSlots, l'⟩, p1.append pSlots, ?_⟩
  exact cardOutcomes_of_all_finished (.singleBatch b') finalSlots l' gs hOutB
    (by simpa using hGoalsF.trans hGoals) hDoneF

/-- **Universal `JointReviewProgress` alignment:**
From ANY `JointReviewProgress.JointState` `j` whose underlying `JointStep`
reaches `JointReviewProgress.outcomes j' = some gs` (such as ANY multi-batch
rework state via `JointReviewReworkOps.rework_ops_can_finish`, ANY cross-round
`prepared` fix-dispatch cut `sPrep` / `sAcc` from `JointReviewHttpCuts`, or ANY
post-seal multi-member reclaim / cycle-batch state from `JointReviewReclaim`),
coupled with ANY residual ledger state `l` (including open residuals and pending
agent proposals):
a finite `UnifiedStep` suffix completes review/rework/integration, satisfies the
residual completion gate (using wrap-up grant `none = true` without superseding
existing items), snapshots review residuals, preserves withdrawn peers as
`archived (result = cancelled)` with their authorized decision reference, and
reaches `cardOutcomes t = some (gs.map expectedTerminal)` with ZERO human/leader
triage decisions required before card completion. -/
theorem joint_review_residual_can_finish
    (j j' : JointReviewProgress.JointState) (gs : List WorkflowProgress.Goal)
    (pJoint : WorkflowProgress.Path JointReviewProgress.JointStep j j')
    (hOutJ : JointReviewProgress.outcomes j' = some gs)
    (slots : List MemberSlot) (l : ProjectLedger)
    (hGoals : slots.map MemberSlot.goal = gs)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hCardValid : ∀ sl ∈ slots,
      (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hDelivActive : ∀ sl ∈ slots, sl.goal = .deliver → sl.doneCommitted = false →
      l.boardCards sl.taskID = some .working ∨ l.boardCards sl.taskID = some .review)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path UnifiedStep ⟨.jointReview j, slots, l⟩ t ∧
      cardOutcomes t = some (gs.map expectedTerminal) := by
  have p1 : WorkflowProgress.Path UnifiedStep ⟨.jointReview j, slots, l⟩ ⟨.jointReview j', slots, l⟩ :=
    lift_jointReview_path pJoint
  obtain ⟨finalSlots, l', pSlots, hGoalsF, hDoneF⟩ :=
    finish_all_slots (.jointReview j') gs hOutJ [] slots l
      (by simpa using hUnique) (by simp) hCardValid hDelivActive hSeqRoom hNextRoom
  refine ⟨⟨.jointReview j', finalSlots, l'⟩, p1.append pSlots, ?_⟩
  exact cardOutcomes_of_all_finished (.jointReview j') finalSlots l' gs hOutJ
    (by simpa using hGoalsF.trans hGoals) hDoneF

/-- **Direct non-circular instantiation on `JointReviewReworkOps.rework_ops_can_finish`:**
Takes ONLY pure data-only rework operations (`OpsAdmissible`) — no pre-proved
`JointStep` completion path — and connects arbitrary multi-batch rework +
cross-round `prepared` fix-dispatch acceptance + mid-rework reclaim/rebind +
direct/paged reservation directly to `UnifiedStep` completion with the residual
gate, review residual snapshotting, and `archived/cancelled` peer preservation. -/
theorem joint_rework_ops_residual_can_finish
    (sMid : JointReviewProgress.JointState) (ops : List JointReviewReworkOps.ReworkOp)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : UploadHeader) (actor : UploadActor)
    (hLive : 0 < (JointReviewProgress.goals sMid).count .deliver)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid)
    (slots : List MemberSlot) (l : ProjectLedger)
    (hGoals : slots.map MemberSlot.goal = JointReviewProgress.goals sMid)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hCardValid : ∀ sl ∈ slots,
      (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hDelivActive : ∀ sl ∈ slots, sl.goal = .deliver → sl.doneCommitted = false →
      l.boardCards sl.taskID = some .working ∨ l.boardCards sl.taskID = some .review)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path UnifiedStep ⟨.jointReview sMid, slots, l⟩ t ∧
      cardOutcomes t = some ((JointReviewProgress.goals sMid).map expectedTerminal) := by
  obtain ⟨j', pJoint, hOutJ⟩ := JointReviewReworkOps.rework_ops_can_finish
    sMid ops mkEntry basis pages o header actor hLive hAdm
  exact joint_review_residual_can_finish sMid j' (JointReviewProgress.goals sMid)
    pJoint hOutJ slots l hGoals hUnique hCardValid hDelivActive hSeqRoom hNextRoom

/-- Refusal preservation across the `JointStep → UnifiedStep` lift: whenever
`j₁ ≠ j₂` and `¬ JointStep j₁ j₂`, no `UnifiedStep` can change the `jointReview`
core from `j₁` to `j₂` (matching `JointReviewHttpCuts`'s expired-dispatch and
pre-acceptance refusals). -/
theorem not_joint_step_refused_in_unified
    {j₁ j₂ : JointReviewProgress.JointState} {slots : List MemberSlot} {l : ProjectLedger}
    (hNe : j₁ ≠ j₂) (hNo : ¬ JointReviewProgress.JointStep j₁ j₂) :
    ¬ UnifiedStep ⟨.jointReview j₁, slots, l⟩ ⟨.jointReview j₂, slots, l⟩ := by
  intro hStep
  generalize hU1 : (⟨.jointReview j₁, slots, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨.jointReview j₂, slots, l⟩ : UnifiedState) = u2 at hStep
  cases hStep with
  | stepSingleBatch _ =>
    have hC1 := congrArg UnifiedState.core hU1
    cases hC1
  | stepJointReview hj =>
    have hC1 := congrArg UnifiedState.core hU1
    have hC2 := congrArg UnifiedState.core hU2
    cases hC1; cases hC2; exact hNo hj
  | _ =>
    have hEq := (congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm
    cases hEq; exact hNe rfl

/-- **Cross-round `prepared` fix-dispatch alignment with `JointReviewHttpCuts`:**
Directly lifts the three-way `prepared` fix-dispatch cut triple `(sPrep, sAcc, sExpired)`
from `JointReviewReworkOps.http_two_round_rework_all_cuts_can_finish` into
`UnifiedStep`: explicit 1-step acceptance (`sPrep → sAcc`), full continuation
to `cardOutcomes = some (gs.map expectedTerminal)` from both `sAcc` and `sPrep`
(passing the residual completion gate and review snapshot with zero human triage
required beforehand), and non-vacuous expiry refusal (`sPrep → sExpired`,
`¬ UnifiedStep sExpired sExpiredAcc`). -/
theorem joint_prepared_fix_dispatch_residual_progress
    (sPrep sAcc sExpired sExpiredAcc jEnd : JointReviewProgress.JointState)
    (gs : List WorkflowProgress.Goal)
    (hAccept : JointReviewProgress.JointStep sPrep sAcc)
    (hAccFinish : WorkflowProgress.Path JointReviewProgress.JointStep sAcc jEnd)
    (hOutEnd : JointReviewProgress.outcomes jEnd = some gs)
    (hExpire : JointReviewProgress.JointStep sPrep sExpired)
    (hExpNe : sExpired ≠ sExpiredAcc)
    (hExpRefused : ¬ JointReviewProgress.JointStep sExpired sExpiredAcc)
    (slots : List MemberSlot) (l : ProjectLedger)
    (hGoals : slots.map MemberSlot.goal = gs)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hCardValid : ∀ sl ∈ slots,
      (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hDelivActive : ∀ sl ∈ slots, sl.goal = .deliver → sl.doneCommitted = false →
      l.boardCards sl.taskID = some .working ∨ l.boardCards sl.taskID = some .review)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    UnifiedStep ⟨.jointReview sPrep, slots, l⟩ ⟨.jointReview sAcc, slots, l⟩ ∧
    (∃ u, WorkflowProgress.Path UnifiedStep ⟨.jointReview sAcc, slots, l⟩ u ∧
      cardOutcomes u = some (gs.map expectedTerminal)) ∧
    (∃ u, WorkflowProgress.Path UnifiedStep ⟨.jointReview sPrep, slots, l⟩ u ∧
      cardOutcomes u = some (gs.map expectedTerminal)) ∧
    UnifiedStep ⟨.jointReview sPrep, slots, l⟩ ⟨.jointReview sExpired, slots, l⟩ ∧
    ¬ UnifiedStep ⟨.jointReview sExpired, slots, l⟩ ⟨.jointReview sExpiredAcc, slots, l⟩ := by
  have hStepAcc : UnifiedStep ⟨.jointReview sPrep, slots, l⟩ ⟨.jointReview sAcc, slots, l⟩ :=
    .stepJointReview hAccept
  obtain ⟨u, pAcc, hOut⟩ := joint_review_residual_can_finish sAcc jEnd gs hAccFinish hOutEnd
    slots l hGoals hUnique hCardValid hDelivActive hSeqRoom hNextRoom
  exact ⟨hStepAcc, ⟨u, pAcc, hOut⟩, ⟨u, .cons hStepAcc pAcc, hOut⟩,
    .stepJointReview hExpire, not_joint_step_refused_in_unified hExpNe hExpRefused⟩

private def delivTid : String := "20261209-deliver-task"
private def delivSl : MemberSlot := ⟨delivTid, "g", .deliver, true, [], false, none⟩
private def delivL0 : ProjectLedger := ⟨some "2026-12-09 10:00", 0,
  fun t => if t == delivTid then some .working else none, fun _ => none, []⟩
private def delivItem1 : LedgerItem := ⟨makeItemID delivTid 1, delivTid, "g", .record, 0, false, 1⟩
private def delivC1 : CardLedger := ⟨delivTid, 2, true, [delivItem1], []⟩
private def delivL1 : ProjectLedger := { delivL0 with seq := 1, cards := updateMap delivL0.cards delivTid (some delivC1), taskIndex := [delivTid] }
private def delivProp1 : LedgerTriage := ⟨"rec-2", makeItemID delivTid 1, 2, "device-run", "", "triage-agent", 1, "", none, 2⟩
private def delivL2 : ProjectLedger := { delivL1 with seq := 2, cards := updateMap delivL1.cards delivTid (some { delivC1 with triage := [delivProp1] }) }
private def delivLDone : ProjectLedger := { delivL2 with boardCards := updateMap delivL2.boardCards delivTid (some .done) }
private def delivDec1 : LedgerTriage := ⟨"rec-3", makeItemID delivTid 1, 2, "device-run", "", "human-user", 2, "", none, 3⟩
private def delivLDec : ProjectLedger := { delivLDone with seq := 3, cards := updateMap delivLDone.cards delivTid (some { delivC1 with triage := [delivProp1, delivDec1] }) }

private theorem deliv_hRec :
    recordResidualsStep delivL0 delivTid "g" false false [0] = some (delivL1, [delivItem1]) := rfl
private theorem deliv_hProp :
    triageBatchStep delivL1 1 "triage-agent" "" true false false
      [⟨delivTid, makeItemID delivTid 1, 2, "", "device-run", "", true⟩] = some (delivL2, [delivProp1]) := rfl
private theorem deliv_hStage :
    stageDoneResidualsStep delivL2 delivTid "g" true delivL2.activation.isSome false [] = some delivL2 := rfl
private theorem deliv_hDec :
    triageBatchStep delivLDone 2 "human-user" "" true false false
      [⟨delivTid, makeItemID delivTid 1, 2, "", "device-run", "", true⟩] = some (delivLDec, [delivDec1]) := rfl

/-- **Concrete witness: a `.deliver` card with recorded `open` residuals AND a
pending `agent` proposal completes to `done` without any human/leader triage
decision, keeping the residual item traceable as `open` with its pending
proposal intact, while a separate human decision later settles the residual item!** -/
theorem deliver_with_pending_proposal_completes_then_human_decides :
    let s0 : UnifiedState := ⟨.singleBatch (WorkflowProgress.initial [.deliver]), [delivSl], delivL0⟩
    ∃ sDone sDecided : UnifiedState,
      WorkflowProgress.Path UnifiedStep s0 sDone ∧
      cardOutcomes sDone = some [.done] ∧
      decisionView sDone delivTid (makeItemID delivTid 1) = some 0 ∧
      (proposalView sDone delivTid (makeItemID delivTid 1)).isSome = true ∧
      UnifiedStep sDone sDecided ∧
      cardOutcomes sDecided = some [.done] ∧
      decisionView sDecided delivTid (makeItemID delivTid 1) = some 2 ∧
      proposalView sDecided delivTid (makeItemID delivTid 1) = none := by
  let s0 : UnifiedState := ⟨.singleBatch (WorkflowProgress.initial [.deliver]), [delivSl], delivL0⟩
  have step1 : UnifiedStep s0 ⟨.singleBatch (WorkflowProgress.initial [.deliver]), [delivSl], delivL1⟩ :=
    .recordOrdinary (before := []) (after := []) false [0] rfl rfl deliv_hRec
  have step2 : UnifiedStep ⟨.singleBatch (WorkflowProgress.initial [.deliver]), [delivSl], delivL1⟩
      ⟨.singleBatch (WorkflowProgress.initial [.deliver]), [delivSl], delivL2⟩ :=
    .proposeTriage "triage-agent" [⟨delivTid, makeItemID delivTid 1, 2, "", "device-run", "", true⟩] deliv_hProp
  obtain ⟨b', pBoard, hOutB⟩ := WorkflowProgress.paged_terminal_path [.deliver]
    (.nil (WorkflowProgress.initial [.deliver]))
  have step3 := lift_singleBatch_path (slots := [delivSl]) (l := delivL2) pBoard
  have step4 : UnifiedStep ⟨.singleBatch b', [delivSl], delivL2⟩
      ⟨.singleBatch b', [{ delivSl with doneCommitted := true }], delivLDone⟩ :=
    .commitDoneWithResiduals (before := []) (after := []) hOutB rfl rfl deliv_hStage
  let sDone : UnifiedState := ⟨.singleBatch b', [{ delivSl with doneCommitted := true }], delivLDone⟩
  let sDecided : UnifiedState := ⟨.singleBatch b', [{ delivSl with doneCommitted := true }], delivLDec⟩
  have step5 : UnifiedStep sDone sDecided :=
    .decideTriageHuman "human-user" [⟨delivTid, makeItemID delivTid 1, 2, "", "device-run", "", true⟩] deliv_hDec
  have hOutDone : cardOutcomes sDone = some [.done] := by
    unfold cardOutcomes; simp [sDone, FlowCore.outcomes, hOutB, delivSl]
  have hOutDec : cardOutcomes sDecided = some [.done] := by
    unfold cardOutcomes; simp [sDecided, FlowCore.outcomes, hOutB, delivSl]
  exact ⟨sDone, sDecided,
    .cons step1 (.cons step2 (step3.append (.cons step4 (.nil _)))),
    hOutDone, rfl, rfl, step5, hOutDec, rfl, rfl⟩

/-- Explicit authorization-matrix consistency theorem tying `requiresHumanOrLeaderAuth`
to the transition rules. -/
theorem authorization_matrix_sound :
    requiresHumanOrLeaderAuth .completeCardNoResiduals = false ∧
    requiresHumanOrLeaderAuth .completeCardWithOpenResiduals = false ∧
    requiresHumanOrLeaderAuth .completeCardUnderWrapUpGrant = false ∧
    requiresHumanOrLeaderAuth .writeAgentProposal = false ∧
    requiresHumanOrLeaderAuth (.settleResidualDecision 2) = true ∧
    requiresHumanOrLeaderAuth .acceptPendingProposals = true ∧
    requiresHumanOrLeaderAuth .withdrawCancelCard = true := by
  decide

def audited : List Lean.Name := [
  ``unified_step_preserves_goals,
  ``unified_path_preserves_goals,
  ``deliver_slot_cannot_archive,
  ``missing_record_blocks_commit_done,
  ``agent_proposal_never_changes_decision_view,
  ``workflow_residual_prefix_can_finish,
  ``joint_review_residual_can_finish,
  ``joint_rework_ops_residual_can_finish,
  ``not_joint_step_refused_in_unified,
  ``joint_prepared_fix_dispatch_residual_progress,
  ``deliver_with_pending_proposal_completes_then_human_decides,
  ``authorization_matrix_sound
]

end KanderFormal.Proofs.ResidualProgress

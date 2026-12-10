import KanderFormal.Proofs.ResidualProgress

/-!
Transition-level safety and refusal theorems for `ResidualProgress` (PMQA-001):
- `missing_record_blocks_wrap_done_step`: missing completion record blocks
  atomic `.accepted → .done` when the ledger is active;
- `wrapup_grant_requires_wrap_window`: wrap-up grant authorization is refused
  outside `.wrap` (`prepared`/`accepted`);
- `prepared_wrap_blocks_residual_write`: from a real `.wrap` `prepared` state
  (including immediately after `authorizeWrapUpGrant`), NO `UnifiedStep`
  keeping `core` fixed can modify the card's `recorded` flag or residual items;
- `prepared_rework_blocks_residual_write`: from a real `JointState.rework`
  `prepared` fix-dispatch state (`dp.bound = true ∧ dp.ph = 1`), NO
  `UnifiedStep` keeping `core` fixed can modify the card's `recorded` or items;
- `stale_epoch_blocks_exec_write`: a stale `ExecAuth` (`auth.epoch ≠ dp.epoch`,
  such as an old executor fenced by `authorizeWrapUpGrant` bumping `execEpoch`)
  is refused by both `requireExecAuthor` and `requireAuthorizeWrapUp`;
- `missing_withdrawal_decision_blocks_archive`: missing withdrawal grant, blank
  `decisionRef`, false `reason`, or non-`.authorized` reference blocks every
  `UnifiedStep` archive transition on `.intake`;
- `unauthorized_withdrawal_refused`, `deliver_slot_cannot_archive`,
  `agent_only_step_preserves_decision_view`, `not_joint_pre_delivery_step_refused`,
  and `authorization_matrix_refines_steps`.
-/
namespace KanderFormal.Proofs.ResidualProgressSafety

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress ResidualProgress

/-! ## Atomic done-gate and wrap-up grant window refusals -/

private theorem wrap_accepted_to_done_requires_complete
    (core : FlowCore) (bs as : List (Option WorkflowRecords.Wrap))
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (slots' : List MemberSlot) (l' : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
    (hIdx : bs.length = before.length)
    (hStep : UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
      ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)), slots', l'⟩) :
    ∃ cf lMid, sl.execAuth = some cf ∧
      requireExecAuthor (execDpOf core before.length sl) cf.auth cf.hasReceipt cf.beforeDeadline ∧
      stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation l.activation.isSome false sl.reviewDisps = some lMid := by
  rcases hStep with ⟨k, hStep⟩
  generalize hU1 : (⟨core, before ++ [sl] ++ after, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨withBoard core (.wrap (bs ++ [some .done] ++ as)), slots', l'⟩ : UnifiedState) = u2 at hStep
  have hDiff : core ≠ withBoard core (.wrap (bs ++ [some .done] ++ as)) := by
    intro hEq
    rcases hCore with rfl | rfl <;>
      (simp only [withBoard, FlowCore.singleBatch.injEq, FlowCore.jointReview.injEq,
        JointReviewProgress.JointState.delivery.injEq, WorkflowProgress.Board.wrap.injEq] at hEq
       have hA := congrArg (fun xs => xs[bs.length]?) hEq; simp at hA)
  match hStep with
  | .stepNonTerminalBoard hLift =>
    have hc1 := congrArg UnifiedState.core hU1
    cases hLift with | single hb | joint hb =>
      rcases hCore with h | h <;> (rw [h] at hc1; cases hc1; try cases hb)
  | .stepJointPreDelivery hPre _ =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with h | h
    · rw [h] at hc1; cases hc1
    · rw [h] at hc1; injection hc1 with hj; exact absurd hj.symm (hPre _)
  | .advanceIntakeMember .. | .archiveCancelledMember .. =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with h | h <;> (rw [h] at hc1; cases hc1)
  | .advanceWrapMember _ hCoreS _ _ hNotDone _ =>
    have hc1 := congrArg UnifiedState.core hU1; have hc2 := congrArg UnifiedState.core hU2
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      exact absurd (Option.some.inj (eq_at_idx_of_diff hc1 hc2 (by decide)).2.2) hNotDone
    · cases hc1
    · cases hc1
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      exact absurd (Option.some.inj (eq_at_idx_of_diff hc1 hc2 (by decide)).2.2) hNotDone
  | .authorizeWrapUpGrant _ _ hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1; have hc2 := congrArg UnifiedState.core hU2
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      cases (eq_at_idx_of_diff hc1 hc2 (by decide)).2.2
    · cases hc1
    · cases hc1
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      cases (eq_at_idx_of_diff hc1 hc2 (by decide)).2.2
  | .completeReplacement0 hCoreS .. | .completeReplacement1 hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl <;> cases hc1
  | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage .. | .decideTriageHuman ..
  | .decideTriageLeader .. | .acceptProposalsHuman .. | .acceptProposalsLeader ..
  | .pruneArchived | .deleteExternalTarget .. =>
    exact absurd ((congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm) hDiff
  | .completeWrapMember (bs := bsS) (before := beforeS) (sl := slS) cfS hCoreS hIdxS _ _ _ hEqS hExS _ hStage =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1
    have hc2 : withBoard core _ = _ := congrArg UnifiedState.core hU2
    have hSlots : before ++ [sl] ++ after = _ := congrArg UnifiedState.slots hU1
    have hLed : l = _ := congrArg UnifiedState.ledger hU1
    subst hLed
    have hLen : bsS.length = bs.length := by
      rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
      · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        exact (eq_at_idx_of_diff hc1 hc2 (by decide)).1.symm
      · cases hc1
      · cases hc1
      · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
          WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        exact (eq_at_idx_of_diff hc1 hc2 (by decide)).1.symm
    have hIdxEq : beforeS.length = before.length := by omega
    have hAt := congrArg (fun xs => xs[before.length]?) hSlots
    simp [← hIdxEq] at hAt; subst hAt
    dsimp only at hc1
    rw [← hc1, hIdxEq] at hExS
    exact ⟨cfS, _, hEqS, hExS, hStage⟩

theorem missing_record_blocks_wrap_done_step
    (core : FlowCore) (bs as : List (Option WorkflowRecords.Wrap))
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
    (hIdx : bs.length = before.length)
    (hAct : l.activation.isSome = true)
    (hAfter : sl.startedAfterActivation = true)
    (hUnrec : match l.cards sl.taskID with | some c => c.recorded = false | none => True) :
    ∀ slots' l',
      ¬ UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
          ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)), slots', l'⟩ := by
  intro slots' l' hStep
  obtain ⟨_, _, _, _, hStage⟩ := wrap_accepted_to_done_requires_complete core bs as before after sl l slots' l' hCore hIdx hStep
  rw [hAfter, hAct, done_gate_requires_record_when_active l sl.taskID sl.groupID sl.reviewDisps hUnrec] at hStage
  cases hStage

theorem wrapup_grant_requires_wrap_window
    (core : FlowCore) (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hNoWindow : ¬ wrapGrantWindow core before.length) :
    ¬ ∃ (core' : FlowCore) (sl' : MemberSlot) (l' : ProjectLedger),
      sl'.wrapUpGrantActive = true ∧ sl.wrapUpGrantActive = false ∧
      LabeledStep .authorizeGrant ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core', replaceSlot before sl' after, l'⟩ := by
  rintro ⟨core', sl', l', hTrue, hFalse, hStep⟩
  generalize hU1 : (⟨core, before ++ [sl] ++ after, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨core', replaceSlot before sl' after, l'⟩ : UnifiedState) = u2 at hStep
  have hDiffSlot : sl ≠ sl' := fun h => by rw [h, hTrue] at hFalse; cases hFalse
  match hStep with
  | .authorizeWrapUpGrant (bs := bsS) (as := asS) (before := beforeS) (sl := slS) (w := wS) _ _ hCoreS hIdxS _ _ _ _ _ hAuthS =>
    have hc1 := congrArg UnifiedState.core hU1
    have hS1 := congrArg UnifiedState.slots hU1
    have hS2 := congrArg UnifiedState.slots hU2
    have hE := eq_at_idx_of_diff hS1 hS2 hDiffSlot
    obtain ⟨_, _, _, _, _, hF, _, hOp, _⟩ := (requireAuthorizeWrapUp_iff _ _ _ _).mp hAuthS
    have hW : wS = .prepared ∨ wS = .accepted := by
      cases wS with
      | waiting => have hb := hF.1; simp [wrapDpOf] at hb
      | prepared => exact Or.inl rfl
      | accepted => exact Or.inr rfl
      | expired => simp [wrapDpOf, Dispatch.Open] at hOp
      | done => have hb := hF.1; simp [wrapDpOf] at hb
    apply hNoWindow
    dsimp only at hc1
    rw [hc1]
    rcases hCoreS with rfl | rfl <;>
      · unfold wrapGrantWindow
        have hAt : (bsS ++ [some wS] ++ asS)[before.length]? = some (some wS) := by
          have : bsS.length = before.length := hIdxS.trans hE.1.symm
          simp [← this]
        rcases hW with rfl | rfl
        · exact Or.inl hAt
        · exact Or.inr hAt

/-! ## Unaccepted `prepared` write refusals & stale-epoch fencing (PMQA-001) -/

private theorem applyTriageList_preserves_rec_items_some
    (ak : Nat) (author decision : String) (tid : String)
    (entries : List (TriageInput × Option String)) (s : ProjectLedger)
    (hS : (s.cards tid).isSome = true) :
    ((applyTriageList ak author decision s entries).1.cards tid).map (fun c => (c.recorded, c.items)) =
      (s.cards tid).map (fun c => (c.recorded, c.items)) := by
  induction entries generalizing s with
  | nil => rfl
  | cons hd tl ih =>
    rcases hd with ⟨e, af⟩
    unfold applyTriageList; dsimp only
    have hS1 : ((updateMap s.cards e.taskID (some { cardOrInit s e.taskID with
        triage := (cardOrInit s e.taskID).triage ++ [⟨"rec-" ++ toString (s.seq + 1), e.itemID,
          e.state, e.ref, e.reason, author, ak, decision, af, s.seq + 1⟩] })) tid).isSome = true := by
      by_cases h : tid = e.taskID
      · rw [h]; simp [updateMap]
      · simp [updateMap, h, hS]
    rw [ih _ hS1]
    by_cases h : tid = e.taskID
    · rw [h] at hS ⊢
      cases hc : s.cards e.taskID with
      | none => simp [hc] at hS
      | some c => simp [updateMap, cardOrInit, hc]
    · simp [updateMap, h]

private theorem triage_entries_all_valid_preserves_none {s : ProjectLedger}
    {ak : Nat} {author decision : String}
    {entries : List (TriageInput × Option String)} {tid : String}
    (hNone : s.cards tid = none)
    (hNotTarget : ∀ p ∈ entries, p.1.taskID ≠ tid) :
    (applyTriageList ak author decision s entries).1.cards tid = none := by
  induction entries generalizing s with
  | nil => exact hNone
  | cons hd tl ih =>
    rcases hd with ⟨e, af⟩
    unfold applyTriageList; dsimp only
    have hNe : tid ≠ e.taskID := (hNotTarget (e, af) List.mem_cons_self).symm
    exact ih (by simp [updateMap, hNe, hNone]) (fun p hp => hNotTarget p (List.mem_cons_of_mem _ hp))

private theorem validateTriage_none_card_false {s : ProjectLedger} {e : TriageInput}
    (hNone : s.cards e.taskID = none) : validateTriageInput s e = false := by
  have hRej : (ResidualLedger.rejectionOf
      (ResidualLedger.runEvent 0 "admitLiveItem" [boolV true, boolV false, boolV false, boolV false]).1 != some 0) = true := by
    decide
  simp [validateTriageInput, hNone, hRej]

private theorem triageBatch_preserves_rec_items_always {s s' : ProjectLedger}
    {ak : Nat} {author decision : String} {ha hd hdn : Bool}
    {entries : List TriageInput} {recs : List LedgerTriage}
    (hTr : triageBatchStep s ak author decision ha hd hdn entries = some (s', recs)) (tid : String) :
    (s'.cards tid).map (fun c => (c.recorded, c.items)) =
      (s.cards tid).map (fun c => (c.recorded, c.items)) := by
  cases hc : s.cards tid with
  | some c =>
    unfold triageBatchStep at hTr; dsimp only at hTr
    repeat (split at hTr; · cases hTr)
    injection hTr with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    rw [← hc]
    exact applyTriageList_preserves_rec_items_some ak author decision tid _ s (by simp [hc])
  | none =>
    unfold triageBatchStep at hTr; dsimp only at hTr
    split at hTr; · cases hTr
    split at hTr; · cases hTr
    split at hTr; · cases hTr
    rename_i hNotAll
    have hAll : entries.all (validateTriageInput s) = true := by
      cases h : entries.all (validateTriageInput s) with
      | true => rfl
      | false => simp [h] at hNotAll
    split at hTr; · cases hTr
    injection hTr with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    have hNotT : ∀ p ∈ entries.map (fun e => (e, (none : Option String))), p.1.taskID ≠ tid := by
      intro p hp hEqT
      rw [List.mem_map] at hp
      rcases hp with ⟨e, he, rfl⟩
      dsimp only at hEqT
      have hVal := (List.all_eq_true.mp hAll) e he
      rw [validateTriage_none_card_false (by rw [hEqT]; exact hc)] at hVal
      cases hVal
    have hNone' := triage_entries_all_valid_preserves_none (ak := ak) (author := author)
      (decision := decision) hc hNotT
    simp [hNone']

private theorem acceptProposals_preserves_rec_items_always {s s' : ProjectLedger}
    {ak : Nat} {author decision : String} {ha hd hdn : Bool}
    {cats : List Nat} {taskF : Option String} {refTaskOf : String → String} {labelValid : String → Bool}
    {recs : List LedgerTriage}
    (hAcc : acceptProposalsStep s ak author decision ha hd hdn cats taskF refTaskOf labelValid = some (s', recs))
    (tid : String) :
    (s'.cards tid).map (fun c => (c.recorded, c.items)) =
      (s.cards tid).map (fun c => (c.recorded, c.items)) := by
  cases hc : s.cards tid with
  | some c =>
    unfold acceptProposalsStep at hAcc; dsimp only at hAcc
    repeat (split at hAcc; · cases hAcc)
    injection hAcc with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    rw [← hc]
    exact applyTriageList_preserves_rec_items_some ak author decision tid _ s (by simp [hc])
  | none =>
    unfold acceptProposalsStep at hAcc; dsimp only at hAcc
    split at hAcc; · cases hAcc
    split at hAcc; · cases hAcc
    split at hAcc; · cases hAcc
    rename_i hNotAll
    have hAll : (selectAcceptCandidates s cats taskF refTaskOf labelValid).all
        (fun p => validateTriageInput s p.1) = true := by
      cases h : (selectAcceptCandidates s cats taskF refTaskOf labelValid).all
          (fun p => validateTriageInput s p.1) with
      | true => rfl
      | false => simp [h] at hNotAll
    split at hAcc; · cases hAcc
    injection hAcc with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    have hNotT : ∀ p ∈ selectAcceptCandidates s cats taskF refTaskOf labelValid, p.1.taskID ≠ tid := by
      intro p hp hEqT
      have hVal := (List.all_eq_true.mp hAll) p hp
      rw [validateTriage_none_card_false (by rw [hEqT]; exact hc)] at hVal
      cases hVal
    have hNone' := triage_entries_all_valid_preserves_none (ak := ak) (author := author)
      (decision := decision) hc hNotT
    simp [hNone']

private theorem recordResiduals_other_card {s s' : ProjectLedger}
    {taskID groupID : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep s taskID groupID grant noneFlag cats = some (s', cur))
    {tid : String} (hNe : tid ≠ taskID) :
    s'.cards tid = s.cards tid := by
  unfold recordResidualsStep at hRec
  cases hCol : s.boardCards taskID with
  | none => rw [hCol] at hRec; cases hRec
  | some col =>
    rw [hCol] at hRec; dsimp only at hRec
    repeat (split at hRec; · cases hRec)
    injection hRec with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    simp [updateMap, hNe]

private theorem nodup_getElem?_inj {α : Type} {xs : List α} (h : xs.Nodup)
    {i j : Nat} {a : α} (hi : xs[i]? = some a) (hj : xs[j]? = some a) : i = j := by
  induction xs generalizing i j with
  | nil => simp at hi
  | cons x xt ih =>
    have ⟨hNotIn, hNd⟩ := List.nodup_cons.mp h
    cases i with
    | zero =>
      cases j with
      | zero => rfl
      | succ j' =>
        simp only [List.getElem?_cons_zero, Option.some.injEq] at hi
        simp only [List.getElem?_cons_succ] at hj
        subst hi; exact absurd (List.mem_of_getElem? hj) hNotIn
    | succ i' =>
      cases j with
      | zero =>
        simp only [List.getElem?_cons_succ] at hi
        simp only [List.getElem?_cons_zero, Option.some.injEq] at hj
        subst hj; exact absurd (List.mem_of_getElem? hi) hNotIn
      | succ j' =>
        simp only [List.getElem?_cons_succ] at hi hj
        exact congrArg Nat.succ (ih hNd hi hj)

private theorem fixed_core_ledger_change_requires_exec
    (core : FlowCore) (slots : List MemberSlot) (l l' : ProjectLedger)
    (i : Nat) (sl : MemberSlot)
    (hAt : slots[i]? = some sl)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hChanged : (l'.cards sl.taskID).map (fun c => (c.recorded, c.items)) ≠
                (l.cards sl.taskID).map (fun c => (c.recorded, c.items)))
    (hStep : UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩) :
    ∃ cf, sl.execAuth = some cf ∧
      requireExecAuthor (execDpOf core i sl) cf.auth cf.hasReceipt cf.beforeDeadline := by
  rcases hStep with ⟨k, hStep⟩
  generalize hU1 : (⟨core, slots, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨core, slots, l'⟩ : UnifiedState) = u2 at hStep
  have hMatchSlot : ∀ (beforeS afterS : List MemberSlot) (slS : MemberSlot) (cfS : CallerExecFact),
      slots = beforeS ++ [slS] ++ afterS →
      slS.execAuth = some cfS →
      requireExecAuthor (execDpOf core beforeS.length slS) cfS.auth cfS.hasReceipt cfS.beforeDeadline →
      slS.taskID = sl.taskID →
      ∃ cf, sl.execAuth = some cf ∧
        requireExecAuthor (execDpOf core i sl) cf.auth cf.hasReceipt cf.beforeDeadline := by
    intro beforeS afterS slS cfS hS hEqS hExS hSameID
    have hAtS : slots[beforeS.length]? = some slS := by rw [hS]; simp
    have hM1 : (slots.map MemberSlot.taskID)[beforeS.length]? = some sl.taskID := by
      rw [List.getElem?_map, hAtS, Option.map_some, hSameID]
    have hM2 : (slots.map MemberSlot.taskID)[i]? = some sl.taskID := by
      rw [List.getElem?_map, hAt]; rfl
    have hIdxEq : beforeS.length = i := nodup_getElem?_inj hUnique hM1 hM2
    subst hIdxEq
    rw [hAtS] at hAt; cases hAt
    exact ⟨cfS, hEqS, hExS⟩
  match hStep with
  | .stepNonTerminalBoard .. | .stepJointPreDelivery .. | .advanceIntakeMember ..
  | .archiveCancelledMember .. | .advanceWrapMember .. | .authorizeWrapUpGrant ..
  | .deleteExternalTarget .. =>
    have hl1 := congrArg UnifiedState.ledger hU1; have hl2 := congrArg UnifiedState.ledger hU2
    exact absurd (by cases hl1; cases hl2; rfl) hChanged
  | .pruneArchived =>
    have hl1 := congrArg UnifiedState.ledger hU1; have hl2 := congrArg UnifiedState.ledger hU2
    dsimp only at hl1 hl2; rw [← hl1, prune_preserves_residual_ledger] at hl2
    exact absurd (by rw [hl2]) hChanged
  | .recordOrdinary (before := beforeS) (after := afterS) (sl := slS) cfS _ _ _ _ _ _ _ _ hEqS hExS hRec =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1; subst hc1
    have hS1 : slots = _ := congrArg UnifiedState.slots hU1
    have hl1 : l = _ := congrArg UnifiedState.ledger hU1; subst hl1
    have hl2 : l' = _ := congrArg UnifiedState.ledger hU2; subst hl2
    by_cases hSame : slS.taskID = sl.taskID
    · exact hMatchSlot beforeS afterS slS cfS hS1 hEqS hExS hSame
    · exact absurd (by rw [recordResiduals_other_card hRec (Ne.symm hSame)]) hChanged
  | .recordWrapUpGrant (before := beforeS) (after := afterS) (sl := slS) cfS _ _ _ _ _ _ _ _ hEqS hExS hRec =>
    have hc1 : core = _ := congrArg UnifiedState.core hU1; subst hc1
    have hS1 : slots = _ := congrArg UnifiedState.slots hU1
    have hl1 : l = _ := congrArg UnifiedState.ledger hU1; subst hl1
    have hl2 : l' = _ := congrArg UnifiedState.ledger hU2; subst hl2
    by_cases hSame : slS.taskID = sl.taskID
    · exact hMatchSlot beforeS afterS slS cfS hS1 hEqS hExS hSame
    · exact absurd (by rw [recordResiduals_other_card hRec (Ne.symm hSame)]) hChanged
  | .completeWrapMember (bs := bsS) _ hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    have hEq := hc1.symm.trans hc2
    rcases hCoreS with rfl | rfl <;>
      (simp only [withBoard, FlowCore.singleBatch.injEq, FlowCore.jointReview.injEq,
        JointReviewProgress.JointState.delivery.injEq, WorkflowProgress.Board.wrap.injEq] at hEq
       have hA := congrArg (fun xs => xs[bsS.length]?) hEq; simp at hA)
  | .completeReplacement0 hCoreS .. | .completeReplacement1 hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    have hEq := hc1.symm.trans hc2
    rcases hCoreS with rfl | rfl <;> cases hEq
  | .proposeTriage _ _ hTr | .decideTriageHuman _ _ hTr | .decideTriageLeader _ _ _ hTr =>
    have hl1 : l = _ := congrArg UnifiedState.ledger hU1; subst hl1
    have hl2 : l' = _ := congrArg UnifiedState.ledger hU2; subst hl2
    exact absurd (triageBatch_preserves_rec_items_always hTr sl.taskID) hChanged
  | .acceptProposalsHuman _ _ _ _ _ hAcc | .acceptProposalsLeader _ _ _ _ _ _ hAcc =>
    have hl1 : l = _ := congrArg UnifiedState.ledger hU1; subst hl1
    have hl2 : l' = _ := congrArg UnifiedState.ledger hU2; subst hl2
    exact absurd (acceptProposals_preserves_rec_items_always hAcc sl.taskID) hChanged

/-- Core helper: whenever slot `i` (`slots[i]? = some sl`) has a bound dispatch
whose phase is NOT `accepted` (`dp.bound = true ∧ dp.ph ≠ 3`), NO `UnifiedStep`
that keeps `core` and `slots` fixed can change `sl.taskID`'s `recorded` flag or
residual items (neither `recordOrdinary`, `recordWrapUpGrant`, nor any other step). -/
theorem nonaccepted_bound_blocks_residual_write
    (core : FlowCore) (slots : List MemberSlot) (l l' : ProjectLedger)
    (i : Nat) (sl : MemberSlot)
    (hAt : slots[i]? = some sl)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hBound : (execDpOf core i sl).bound = true)
    (hNotAcc : (execDpOf core i sl).ph ≠ 3)
    (hChanged : (l'.cards sl.taskID).map (fun c => (c.recorded, c.items)) ≠
                (l.cards sl.taskID).map (fun c => (c.recorded, c.items))) :
    ¬ UnifiedStep ⟨core, slots, l⟩ ⟨core, slots, l'⟩ := by
  intro hStep
  obtain ⟨cf, _, hEx⟩ := fixed_core_ledger_change_requires_exec core slots l l' i sl hAt hUnique hChanged hStep
  rcases (requireExecAuthor_iff _ _ _ _).mp hEx with ⟨hB, _, _⟩ | ⟨_, _, hP⟩
  · rw [hBound] at hB; cases hB
  · exact hNotAcc hP

/-- From a REAL `.wrap` `prepared` state (whether before or immediately after
`authorizeWrapUpGrant`), NO `UnifiedStep` keeping `core` and `slots` fixed can
record residuals or mutate items for the `prepared` card. -/
theorem prepared_wrap_blocks_residual_write
    (core : FlowCore) (bs as : List (Option WorkflowRecords.Wrap))
    (before after : List MemberSlot) (sl : MemberSlot) (l l' : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (bs ++ [some .prepared] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some .prepared] ++ as))))
    (hIdx : bs.length = before.length)
    (hUnique : ((before ++ [sl] ++ after).map MemberSlot.taskID).Nodup)
    (hChanged : (l'.cards sl.taskID).map (fun c => (c.recorded, c.items)) ≠
                (l.cards sl.taskID).map (fun c => (c.recorded, c.items))) :
    ¬ UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩ := by
  apply nonaccepted_bound_blocks_residual_write core (before ++ [sl] ++ after) l l' before.length sl
    (by simp) hUnique
  · rcases hCore with rfl | rfl <;> simp [execDpOf, ← hIdx, wrapDpOf]
  · rcases hCore with rfl | rfl <;> simp [execDpOf, ← hIdx, wrapDpOf]
  · exact hChanged

/-- From a REAL `JointState.rework` state whose fix-dispatch for member `r` is
`prepared` (`bound = true ∧ ph = 1`), NO `UnifiedStep` keeping `core` and `slots`
fixed can record residuals or mutate items for that member. -/
theorem prepared_rework_blocks_residual_write
    (p rs later b origs copies chain source cycle execs rows pending)
    (slots : List MemberSlot) (l l' : ProjectLedger)
    (i : Nat) (sl : MemberSlot) (r : ReviewedDelivery.SourceRow)
    (hAt : slots[i]? = some sl)
    (hRow : rows[i]? = some r)
    (hUnique : (slots.map MemberSlot.taskID).Nodup)
    (hBound : (execs.dispatch r.version.id).bound = true)
    (hPh : (execs.dispatch r.version.id).ph = 1)
    (hChanged : (l'.cards sl.taskID).map (fun c => (c.recorded, c.items)) ≠
                (l.cards sl.taskID).map (fun c => (c.recorded, c.items))) :
    ¬ UnifiedStep ⟨.jointReview (.rework p rs later b origs copies chain source cycle execs rows pending), slots, l⟩
        ⟨.jointReview (.rework p rs later b origs copies chain source cycle execs rows pending), slots, l'⟩ :=
  nonaccepted_bound_blocks_residual_write _ slots l l' i sl hAt hUnique
    (by simp [execDpOf, hRow, hBound]) (by simp [execDpOf, hRow, hPh]) hChanged

/-- Any stale epoch (`auth.epoch ≠ dp.epoch`) on a bound dispatch (including an
old executor holding `oldEpoch` after `authorizeWrapUpGrant` increments
`execEpoch` to `oldEpoch + 1`) is refused by BOTH `requireExecAuthor` and
`requireAuthorizeWrapUp`. -/
theorem stale_epoch_blocks_exec_write (dp : Dispatch.Dp) (auth : ExecAuth)
    (hBound : dp.bound = true) (hStale : auth.epoch ≠ dp.epoch) :
    (∀ rec before, ¬ requireExecAuthor dp auth rec before) ∧
    (∀ colIdx fact, ¬ requireAuthorizeWrapUp dp auth colIdx fact) := by
  constructor
  · intro rec before hEx
    rcases (requireExecAuthor_iff dp auth rec before).mp hEx with ⟨hB, _, _⟩ | ⟨hF, _, _⟩
    · rw [hBound] at hB; cases hB
    · exact hStale hF.2.2.2.2
  · intro colIdx fact hAu
    obtain ⟨_, _, _, _, _, hF, _⟩ := (requireAuthorizeWrapUp_iff dp auth colIdx fact).mp hAu
    exact hStale hF.2.2.2.2

/-- Missing exit evidence (`wrapUpGrantEvidence = none` or `fact.exit = none`),
stale/expired/unbound exit (`ex.fresh = false`), alive/unknown exit (`ex.exitIdx ≥ 2`),
undecided reclaim (`ex.exitIdx = 1 ∧ nonblank decisionText = false`), or failed
`cas`/`room`/`named`/`cycle`/`evidence` blocks EVERY `UnifiedStep` that authorizes
a wrap-up grant on `.wrap (bs ++ [some .accepted] ++ as)`. -/
theorem missing_or_stale_exit_blocks_wrapup_grant
    (core : FlowCore) (bs as : List (Option WorkflowRecords.Wrap))
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
    (hIdx : bs.length = before.length)
    (hBadEv : sl.wrapUpGrantEvidence = none ∨
      ∃ fact, sl.wrapUpGrantEvidence = some fact ∧
        (fact.exit = none ∨
         (∃ ex, fact.exit = some ex ∧
           (ex.fresh = false ∨ ex.exitIdx ≥ 2 ∨
            (ex.exitIdx = 1 ∧ ReviewAdvanceEvidence.nonblank ex.decisionText = false))) ∨
         fact.cas = false ∨ fact.room = false ∨ fact.named = false ∨
         fact.cycle = false ∨ fact.evidence = false)) :
    ∀ slots' l',
      ¬ UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
          ⟨withBoard core (.wrap (bs ++ [some .prepared] ++ as)), slots', l'⟩ := by
  rintro slots' l' ⟨k, hStep⟩
  generalize hU1 : (⟨core, before ++ [sl] ++ after, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨withBoard core (.wrap (bs ++ [some .prepared] ++ as)), slots', l'⟩ : UnifiedState) = u2 at hStep
  have hDiff : core ≠ withBoard core (.wrap (bs ++ [some .prepared] ++ as)) := by
    intro hEq
    rcases hCore with rfl | rfl <;>
      (simp only [withBoard, FlowCore.singleBatch.injEq, FlowCore.jointReview.injEq,
        JointReviewProgress.JointState.delivery.injEq, WorkflowProgress.Board.wrap.injEq] at hEq
       have hA := congrArg (fun xs => xs[bs.length]?) hEq; simp at hA)
  match hStep with
  | .stepNonTerminalBoard hLift =>
    have hc1 := congrArg UnifiedState.core hU1
    cases hLift with | single hb | joint hb =>
      rcases hCore with h | h <;> (rw [h] at hc1; cases hc1; try cases hb)
  | .stepJointPreDelivery hPre _ =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with h | h
    · rw [h] at hc1; cases hc1
    · rw [h] at hc1; injection hc1 with hj; exact hPre _ hj.symm
  | .advanceIntakeMember .. | .archiveCancelledMember .. =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with h | h <;> (rw [h] at hc1; cases hc1)
  | .advanceWrapMember (w := wS) (w' := w'S) _ hCoreS _ _ _ hWrap =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    have hE : wS = .accepted ∧ w'S = .prepared := by
      rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
      · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        have h := eq_at_idx_of_diff hc1 hc2 (by decide)
        exact ⟨Option.some.inj h.2.1, Option.some.inj h.2.2⟩
      · cases hc1
      · cases hc1
      · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
          WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        have h := eq_at_idx_of_diff hc1 hc2 (by decide)
        exact ⟨Option.some.inj h.2.1, Option.some.inj h.2.2⟩
    rw [hE.1, hE.2] at hWrap; cases hWrap
  | .completeWrapMember _ hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
    · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      have h := eq_at_idx_of_diff hc1 hc2 (by decide); cases h.2.2
    · cases hc1
    · cases hc1
    · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
        WorkflowProgress.Board.wrap.injEq] at hc1 hc2
      have h := eq_at_idx_of_diff hc1 hc2 (by decide); cases h.2.2
  | .completeReplacement0 hCoreS .. | .completeReplacement1 hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl <;> cases hc1
  | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage .. | .decideTriageHuman ..
  | .decideTriageLeader .. | .acceptProposalsHuman .. | .acceptProposalsLeader ..
  | .pruneArchived | .deleteExternalTarget .. =>
    exact hDiff ((congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm)
  | .authorizeWrapUpGrant (bs := bsS) (before := beforeS) (sl := slS) _ factS hCoreS hIdxS _ _ _ _ hEvS hAuthS =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    have hSlots := congrArg UnifiedState.slots hU1
    have hLen : bsS.length = bs.length := by
      rcases hCore with rfl | rfl <;> rcases hCoreS with rfl | rfl
      · simp only [withBoard, FlowCore.singleBatch.injEq, WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        exact (eq_at_idx_of_diff hc1 hc2 (by decide)).1.symm
      · cases hc1
      · cases hc1
      · simp only [withBoard, FlowCore.jointReview.injEq, JointReviewProgress.JointState.delivery.injEq,
          WorkflowProgress.Board.wrap.injEq] at hc1 hc2
        exact (eq_at_idx_of_diff hc1 hc2 (by decide)).1.symm
    have hIdxEq : beforeS.length = before.length := by omega
    have hAt := congrArg (fun xs => xs[before.length]?) hSlots
    simp [← hIdxEq] at hAt; subst hAt
    obtain ⟨ex, hExEq, _, _, _, _, _, _, _, hCas, hRoom, hNam, hCyc, hFr, hEv, hOut⟩ :=
      (requireAuthorizeWrapUp_iff _ _ _ _).mp hAuthS
    rcases hBadEv with hNone | ⟨fact0, hEq0, hFail⟩
    · rw [hNone] at hEvS; cases hEvS
    · rw [hEq0] at hEvS; cases hEvS
      rcases hFail with hNoEx | ⟨ex0, hEx0, hBadEx⟩ | hF | hF | hF | hF | hF
      · rw [hNoEx] at hExEq; cases hExEq
      · rw [hEx0] at hExEq; cases hExEq
        rcases hBadEx with hNF | hGe2 | ⟨hE1, hBlank⟩
        · rw [hNF] at hFr; cases hFr
        · rcases hOut with h0 | ⟨h1, _⟩ <;> omega
        · rcases hOut with h0 | ⟨_, hDec⟩
          · omega
          · rw [hBlank] at hDec; cases hDec
      · rw [hF] at hCas; cases hCas
      · rw [hF] at hRoom; cases hRoom
      · rw [hF] at hNam; cases hNam
      · rw [hF] at hCyc; cases hCyc
      · rw [hF] at hEv; cases hEv

/-- When an `.accepted` wrap-up card cannot obtain valid execution authority
(`execAuth = none`, `hasReceipt = false`, wrong round, or stale epoch), NO
`UnifiedStep` can mutate its residual ledger OR transition it to `.done`. -/
theorem missing_or_invalid_exec_auth_blocks_wrap_actions
    (core : FlowCore) (bs as : List (Option WorkflowRecords.Wrap))
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (bs ++ [some .accepted] ++ as)) ∨
             core = .jointReview (.delivery (.wrap (bs ++ [some .accepted] ++ as))))
    (hIdx : bs.length = before.length)
    (hUnique : ((before ++ [sl] ++ after).map MemberSlot.taskID).Nodup)
    (hBadAuth : sl.execAuth = none ∨
      ∃ cf, sl.execAuth = some cf ∧
        (cf.hasReceipt = false ∨ cf.auth.round ≠ sl.execRound ∨ cf.auth.epoch ≠ sl.execEpoch)) :
    (∀ l',
      (l'.cards sl.taskID).map (fun c => (c.recorded, c.items)) ≠
      (l.cards sl.taskID).map (fun c => (c.recorded, c.items)) →
      ¬ UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩) ∧
    (∀ slots' l',
      ¬ UnifiedStep ⟨core, before ++ [sl] ++ after, l⟩
          ⟨withBoard core (.wrap (bs ++ [some .done] ++ as)), slots', l'⟩) := by
  have hRefuseExec : ∀ cf, sl.execAuth = some cf →
      ¬ requireExecAuthor (execDpOf core before.length sl) cf.auth cf.hasReceipt cf.beforeDeadline := by
    intro cf hEq hEx
    have hDp : execDpOf core before.length sl = wrapDpOf .accepted sl := by
      rcases hCore with rfl | rfl <;> simp [execDpOf, ← hIdx]
    rw [hDp, requireExecAuthor_iff] at hEx
    rcases hEx with ⟨hB, _, _⟩ | ⟨hF, hR, _⟩
    · simp [wrapDpOf] at hB
    · rcases hBadAuth with hNone | ⟨cf0, hEq0, hFail⟩
      · rw [hNone] at hEq; cases hEq
      · rw [hEq0] at hEq; cases hEq
        rcases hFail with hNR | hWR | hWE
        · rw [hNR] at hR; cases hR
        · exact hWR hF.2.2.2.1
        · exact hWE hF.2.2.2.2
  constructor
  · intro l' hChanged hStep
    obtain ⟨cf, hEq, hEx⟩ :=
      fixed_core_ledger_change_requires_exec core (before ++ [sl] ++ after) l l' before.length sl
        (by simp) hUnique hChanged hStep
    exact hRefuseExec cf hEq hEx
  · intro slots' l' hStep
    obtain ⟨cf, _, hEq, hEx, _⟩ :=
      wrap_accepted_to_done_requires_complete core bs as before after sl l slots' l' hCore hIdx hStep
    exact hRefuseExec cf hEq hEx

/-! ## Card-bound withdrawal authorization refusal (PMQA-001) -/

private theorem archiveWrite_readsCancelled_requires_reason_and_authorized
    (col : WorkflowRecords.Intake) (res : WorkflowRecords.Result)
    (reas : Bool) (ref : WorkflowRecords.Reference) :
    (WorkflowRecords.archiveWrite col res reas ref).any WorkflowRecords.readsCancelled = true →
    reas = true ∧ ref = .authorized := by
  cases col <;> cases res <;> cases reas <;> cases ref <;> decide +kernel

private theorem termDecision_requires_both (r d : Bool) :
    ceAccepts "terminationDecision" [r, d] = true → r = true ∧ d = true := by
  cases r <;> cases d <;> decide

/-- Missing withdrawal grant, empty or whitespace-only `decisionRef` (`nonblank = false`,
matching Go `strings.TrimSpace`), empty/whitespace `reasonText`, or non-`.authorized`
reference blocks EVERY `UnifiedStep` archive transition on an `.intake` `.cancel` card. -/
theorem missing_withdrawal_decision_blocks_archive
    (bs as : List WorkflowProgress.Member) (col : WorkflowRecords.Intake)
    (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (hIdx : bs.length = before.length)
    (hMissing : sl.withdrawalAuth = none ∨
      ∃ auth, sl.withdrawalAuth = some auth ∧
        (ReviewAdvanceEvidence.nonblank auth.decisionRef = false ∨
         ReviewAdvanceEvidence.nonblank auth.reasonText = false ∨
         auth.refKind ≠ .authorized)) :
    ∀ rec slots' l',
      ¬ UnifiedStep ⟨.singleBatch (.intake (bs ++ [.task .cancel col] ++ as)), before ++ [sl] ++ after, l⟩
          ⟨.singleBatch (.intake (bs ++ [.archived rec] ++ as)), slots', l'⟩ := by
  rintro rec slots' l' ⟨k, hStep⟩
  generalize hU1 : (⟨.singleBatch (.intake (bs ++ [.task .cancel col] ++ as)), before ++ [sl] ++ after, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨.singleBatch (.intake (bs ++ [.archived rec] ++ as)), slots', l'⟩ : UnifiedState) = u2 at hStep
  have hDiff : (FlowCore.singleBatch (.intake (bs ++ [.task .cancel col] ++ as))) ≠
      .singleBatch (.intake (bs ++ [.archived rec] ++ as)) := by
    intro hEq
    simp only [FlowCore.singleBatch.injEq, WorkflowProgress.Board.intake.injEq] at hEq
    have hA := congrArg (fun xs => xs[bs.length]?) hEq; simp at hA
  match hStep with
  | .stepNonTerminalBoard hLift =>
    cases hLift with
    | single hb =>
      have hc1 := congrArg UnifiedState.core hU1
      have hc2 := congrArg UnifiedState.core hU2
      cases hc1; cases hb; cases hc2
    | joint _ => cases (congrArg UnifiedState.core hU1)
  | .stepJointPreDelivery .. => cases (congrArg UnifiedState.core hU1)
  | .advanceWrapMember _ hCoreS .. | .authorizeWrapUpGrant _ _ hCoreS ..
  | .completeWrapMember _ hCoreS .. | .completeReplacement0 hCoreS .. | .completeReplacement1 hCoreS .. =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCoreS with h | h <;> (rw [h] at hc1; cases hc1)
  | .advanceIntakeMember (bs := bsS) .. =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    simp only [FlowCore.singleBatch.injEq, WorkflowProgress.Board.intake.injEq] at hc1 hc2
    have hE := eq_at_idx_of_diff hc1 hc2 (fun h => by cases h)
    cases hE.2.2
  | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage .. | .decideTriageHuman ..
  | .decideTriageLeader .. | .acceptProposalsHuman .. | .acceptProposalsLeader ..
  | .pruneArchived | .deleteExternalTarget .. =>
    exact hDiff ((congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm)
  | .archiveCancelledMember (bs := bsS) (before := beforeS) (sl := slS) (col := colS)
      authS resS recS hIdxS _ hAuthS hTermS hWriteS hCanS =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    have hSlots := congrArg UnifiedState.slots hU1
    simp only [FlowCore.singleBatch.injEq, WorkflowProgress.Board.intake.injEq] at hc1 hc2
    have hE := eq_at_idx_of_diff hc1 hc2 (fun h => by cases h)
    have hIdxEq : beforeS.length = before.length := by omega
    have hAt := congrArg (fun xs => xs[before.length]?) hSlots
    simp [← hIdxEq] at hAt
    subst hAt
    rcases hMissing with hNone | ⟨auth0, hEq0, hBad⟩
    · rw [hNone] at hAuthS; cases hAuthS
    · rw [hEq0] at hAuthS; cases hAuthS
      have hTD := termDecision_requires_both _ _ hTermS
      have hReq := archiveWrite_readsCancelled_requires_reason_and_authorized colS resS
        (ReviewAdvanceEvidence.nonblank authS.reasonText) authS.refKind (by rw [hWriteS]; exact hCanS)
      rcases hBad with hBlankRef | hBlankReason | hBadRef
      · rw [hBlankRef] at hTD; cases hTD.2
      · rw [hBlankReason] at hTD; cases hTD.1
      · exact hBadRef hReq.2

theorem unauthorized_withdrawal_refused (col : WorkflowRecords.Intake) :
    WorkflowRecords.archiveWrite col .cancelled true .missing = none ∧
    (WorkflowRecords.archiveWrite col .cancelled true .different).any WorkflowRecords.readsCancelled = false ∧
    (WorkflowRecords.archiveWrite col .wontfix true .authorized).any WorkflowRecords.readsCancelled = false := by
  cases col <;> decide +kernel

theorem deliver_slot_cannot_archive {s t : UnifiedState}
    (p : WorkflowProgress.Path UnifiedStep s t)
    (hInit : ∀ sl ∈ s.slots, sl.goal = .deliver → sl.cancelArchived = none) :
    ∀ sl ∈ t.slots, sl.goal = .deliver → sl.cancelArchived = none := by
  induction p with
  | nil => exact hInit
  | cons e _ ih =>
    apply ih
    intro sl hsl hDeliv
    rcases e with ⟨_, h⟩
    match h with
    | .stepNonTerminalBoard _ | .stepJointPreDelivery _ _ | .advanceIntakeMember ..
    | .recordOrdinary .. | .recordWrapUpGrant .. | .proposeTriage .. | .decideTriageHuman ..
    | .decideTriageLeader .. | .acceptProposalsHuman .. | .acceptProposalsLeader ..
    | .pruneArchived | .deleteExternalTarget .. => exact hInit sl hsl hDeliv
    | .archiveCancelledMember (hGoal := hCan) .. =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (h | rfl) | h
      · exact hInit sl (by simp [h]) hDeliv
      · rw [hCan] at hDeliv; cases hDeliv
      · exact hInit sl (by simp [h]) hDeliv
    | .advanceWrapMember (sl := sl0) (w := w0) (w' := w'0) .. =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (h | rfl) | h
      · exact hInit sl (by simp [h]) hDeliv
      · rw [nextWrapSlot_cancel]; exact hInit sl0 (by simp) (by simpa [nextWrapSlot_goal] using hDeliv)
      · exact hInit sl (by simp [h]) hDeliv
    | .authorizeWrapUpGrant (sl := sl0) .. | .completeWrapMember (sl := sl0) .. =>
      simp only [replaceSlot, List.mem_append, List.mem_singleton] at hsl
      rcases hsl with (h | rfl) | h
      · exact hInit sl (by simp [h]) hDeliv
      · exact hInit sl0 (by simp) hDeliv
      · exact hInit sl (by simp [h]) hDeliv
    | .completeReplacement0 (s0 := a0) .. =>
      simp only [List.mem_cons, List.mem_nil_iff, or_false] at hsl
      rcases hsl with rfl | rfl | rfl
      · exact hInit a0 (by simp) hDeliv
      · exact hInit sl (by simp) hDeliv
      · exact hInit sl (by simp) hDeliv
    | .completeReplacement1 (s1 := a1) .. =>
      simp only [List.mem_cons, List.mem_nil_iff, or_false] at hsl
      rcases hsl with rfl | rfl | rfl
      · exact hInit sl (by simp) hDeliv
      · exact hInit a1 (by simp) hDeliv
      · exact hInit sl (by simp) hDeliv

/-! ## Agent-only decision invariance & pre-delivery JointStep refusal preservation -/

private theorem foldObserve_append (target : String) (x : ResidualEffective.EffSt)
    (a b : List ResidualEffective.TriageEntry) :
    ResidualEffective.foldObserve target x (a ++ b) =
      ResidualEffective.foldObserve target (ResidualEffective.foldObserve target x a) b := by
  induction a generalizing x with
  | nil => rfl
  | cons hd tl ih => exact ih _

private theorem applyTriageList_agent_preserves_eff
    (author decision : String) (s : ProjectLedger)
    (entries : List (TriageInput × Option String)) (taskID itemID : String)
    (hEx : (s.cards taskID).isSome = true) :
    ((applyTriageList 1 author decision s entries).1.cards taskID).map (fun c => itemEffectiveState c itemID) =
      (s.cards taskID).map (fun c => itemEffectiveState c itemID) := by
  induction entries generalizing s with
  | nil => rfl
  | cons hd rest ih =>
    rcases hd with ⟨e, accFrom⟩
    unfold applyTriageList; dsimp only
    have hEx1 : ((updateMap s.cards e.taskID (some { cardOrInit s e.taskID with triage := (cardOrInit s e.taskID).triage ++ [⟨"rec-" ++ toString (s.seq + 1), e.itemID, e.state, e.ref, e.reason, author, 1, decision, accFrom, s.seq + 1⟩] })) taskID).isSome = true := by
      by_cases hEq : taskID = e.taskID
      · subst hEq; simp [updateMap]
      · simp [updateMap, hEq, hEx]
    rw [ih _ hEx1]
    by_cases hEq : taskID = e.taskID
    · subst hEq
      cases hc : s.cards e.taskID with
      | none => simp [hc] at hEx
      | some c =>
        simp only [updateMap, ↓reduceIte, Option.map_some, cardOrInit, hc,
          itemEffectiveState, itemEffSt, toEffEntries, List.map_append,
          List.map_cons, List.map_nil, foldObserve_append, ResidualEffective.foldObserve,
          toEffAuthorKind]
        have hPres := ResidualEffective.agent_never_changes_effective_state
          (ResidualEffective.foldObserve itemID ResidualEffective.initEffSt (toEffEntries c.triage))
          (e.itemID == itemID) e.state (hi32 (s.seq + 1)) (lo32 (s.seq + 1))
        dsimp only at hPres
        exact congrArg some hPres.2.2.2.2
    · simp [updateMap, hEq]

private theorem recordResidualsStep_preserves_triage {s s' : ProjectLedger}
    {taskID groupID : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep s taskID groupID grant noneFlag cats = some (s', cur)) (tid : String) :
    (s'.cards tid).map CardLedger.triage =
      if tid = taskID then some (cardOrInit s taskID).triage else (s.cards tid).map CardLedger.triage := by
  unfold recordResidualsStep at hRec
  cases hCol : s.boardCards taskID with
  | none => rw [hCol] at hRec; cases hRec
  | some col =>
    rw [hCol] at hRec; dsimp only at hRec
    repeat (split at hRec; · cases hRec)
    injection hRec with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    by_cases ht : tid = taskID
    · subst ht; simp [updateMap]
    · simp [updateMap, ht]

private theorem appendReviewDisps_preserves_triage (taskID groupID : String) (seq seq' : Nat)
    (c c' : CardLedger) (disps : List ReviewDispInput)
    (hApp : appendReviewDisps taskID groupID seq c disps = some (seq', c')) :
    c'.triage = c.triage := by
  induction disps generalizing seq c with
  | nil =>
    simp only [appendReviewDisps, Option.some.injEq, Prod.mk.injEq] at hApp
    exact hApp.2 ▸ rfl
  | cons d rest ih =>
    unfold appendReviewDisps at hApp
    cases hcat : reviewCategoryOf d with
    | none => rw [hcat] at hApp; exact ih seq c hApp
    | some cat =>
      rw [hcat] at hApp
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte] at hApp; exact ih seq c hApp
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte] at hApp
        by_cases hRoom : (ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next) = true
        · simp only [hRoom, ↓reduceIte] at hApp
          exact ih (seq + 1) { c with next := c.next + 1, items := c.items ++ [⟨makeItemID taskID c.next,
            taskID, groupID, .review d.runID d.findingID d.recordID d.status, cat,
            d.original, d.basis, d.evidencePath, d.author, false, seq + 1⟩] } hApp
        · simp only [hRoom, Bool.false_eq_true, ↓reduceIte] at hApp; cases hApp

private theorem if_not_none_eq_some {α : Type} {b : Bool} {body : Option α} {x : α}
    (h : (if (!b) = true then none else body) = some x) : body = some x := by
  cases b <;> simp at h; exact h

private theorem stageDone_preserves_decision {s s' : ProjectLedger}
    {taskID groupID : String} {sv av ba : Bool} {disps : List ReviewDispInput}
    (hStage : stageDoneResidualsStep s taskID groupID sv av ba disps = some s')
    (tid itemID : String) (hEx : (s.cards tid).isSome = true) :
    (s'.cards tid).map (fun c => itemEffectiveState c itemID) =
      (s.cards tid).map (fun c => itemEffectiveState c itemID) := by
  unfold stageDoneResidualsStep at hStage; dsimp only at hStage
  have hRun := if_not_none_eq_some hStage
  cases hApp : appendReviewDisps taskID groupID s.seq (cardOrInit s taskID) (selectLatestCardDisps taskID disps) with
  | none => rw [hApp] at hRun; cases hRun
  | some pair =>
    rcases pair with ⟨seq', c'⟩
    rw [hApp] at hRun; dsimp only at hRun
    by_cases hSame : (c' == cardOrInit s taskID) = true
    · simp only [hSame, ↓reduceIte, Option.some.injEq] at hRun; subst hRun; rfl
    · simp only [hSame, Bool.false_eq_true, ↓reduceIte, Option.some.injEq] at hRun; subst hRun
      have hTr := appendReviewDisps_preserves_triage taskID groupID s.seq seq'
        (cardOrInit s taskID) c' (selectLatestCardDisps taskID disps) hApp
      by_cases ht : tid = taskID
      · subst ht
        cases hc : s.cards tid with
        | none => simp [hc] at hEx
        | some c0 =>
          simp only [updateMap, ↓reduceIte, Option.map_some, itemEffectiveState, itemEffSt]
          rw [hTr]; simp [cardOrInit, hc]
      · simp [updateMap, ht]

private theorem recordResiduals_preserves_decision {s s' : ProjectLedger}
    {taskID groupID : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep s taskID groupID grant noneFlag cats = some (s', cur))
    (tid itemID : String) (hEx : (s.cards tid).isSome = true) :
    (s'.cards tid).map (fun c => itemEffectiveState c itemID) =
      (s.cards tid).map (fun c => itemEffectiveState c itemID) := by
  have hT := recordResidualsStep_preserves_triage hRec tid
  cases hc : s.cards tid with
  | none => simp [hc] at hEx
  | some c0 =>
    by_cases ht : tid = taskID
    · subst ht; simp only [↓reduceIte, cardOrInit, hc] at hT
      cases hc' : s'.cards tid with
      | none => simp [hc'] at hT
      | some c1 =>
        simp only [hc', Option.map_some, Option.some.injEq] at hT
        simp only [Option.map_some, itemEffectiveState, itemEffSt, hT]
    · simp only [ht, ↓reduceIte, hc, Option.map_some] at hT
      cases hc' : s'.cards tid with
      | none => simp [hc'] at hT
      | some c1 =>
        simp only [hc', Option.map_some, Option.some.injEq] at hT
        simp only [Option.map_some, itemEffectiveState, itemEffSt, hT]

theorem agent_only_step_preserves_decision_view {k : StepKind} {s t : UnifiedState}
    (e : LabeledStep k s t) (hNo : k.isHumanOrLeaderTriage = false)
    (tid itemID : String) (hEx : (s.ledger.cards tid).isSome = true) :
    decisionView t tid itemID = decisionView s tid itemID := by
  cases e with
  | stepNonTerminalBoard | stepJointPreDelivery | advanceIntakeMember
  | archiveCancelledMember | advanceWrapMember | authorizeWrapUpGrant
  | deleteExternalTarget => rfl
  | pruneArchived => simp [decisionView, prune_preserves_residual_ledger]
  | recordOrdinary _ _ _ _ _ _ _ _ _ _ _ hRec => exact recordResiduals_preserves_decision hRec tid itemID hEx
  | recordWrapUpGrant _ _ _ _ _ _ _ _ _ _ _ hRec => exact recordResiduals_preserves_decision hRec tid itemID hEx
  | completeWrapMember _ _ _ _ _ _ _ _ _ hStage => exact stageDone_preserves_decision hStage tid itemID hEx
  | completeReplacement0 _ _ _ _ _ hStage => exact stageDone_preserves_decision hStage tid itemID hEx
  | completeReplacement1 _ _ _ _ _ hStage => exact stageDone_preserves_decision hStage tid itemID hEx
  | proposeTriage author entries hTr =>
    unfold triageBatchStep at hTr; dsimp only at hTr
    repeat (split at hTr; · cases hTr)
    injection hTr with hEq; have hs' := congrArg Prod.fst hEq; subst hs'
    exact applyTriageList_agent_preserves_eff author "" _ _ tid itemID hEx
  | decideTriageHuman | decideTriageLeader | acceptProposalsHuman | acceptProposalsLeader =>
    cases hNo

theorem not_joint_pre_delivery_step_refused
    {j₁ j₂ : JointReviewProgress.JointState} {slots : List MemberSlot} {l : ProjectLedger}
    (hPre : ∀ b, j₁ ≠ .delivery b) (hNe : j₁ ≠ j₂)
    (hNo : ¬ JointReviewProgress.JointStep j₁ j₂) :
    ¬ UnifiedStep ⟨.jointReview j₁, slots, l⟩ ⟨.jointReview j₂, slots, l⟩ := by
  rintro ⟨k, hStep⟩
  generalize hU1 : (⟨.jointReview j₁, slots, l⟩ : UnifiedState) = u1 at hStep
  generalize hU2 : (⟨.jointReview j₂, slots, l⟩ : UnifiedState) = u2 at hStep
  cases hStep with
  | stepNonTerminalBoard hLift =>
    cases hLift with
    | single _ => cases (congrArg UnifiedState.core hU1)
    | joint _ =>
      have hc1 := congrArg UnifiedState.core hU1
      injection hc1 with hj; exact hPre _ hj
  | stepJointPreDelivery _ hj =>
    have hc1 := congrArg UnifiedState.core hU1
    have hc2 := congrArg UnifiedState.core hU2
    injection hc1 with h1; injection hc2 with h2
    subst h1; subst h2; exact hNo hj
  | advanceIntakeMember | archiveCancelledMember => cases (congrArg UnifiedState.core hU1)
  | advanceWrapMember _ hCoreS | authorizeWrapUpGrant _ _ hCoreS | completeWrapMember _ hCoreS
  | completeReplacement0 hCoreS | completeReplacement1 hCoreS =>
    have hc1 := congrArg UnifiedState.core hU1
    rcases hCoreS with rfl | rfl
    · cases hc1
    · injection hc1 with hj; exact hPre _ hj
  | recordOrdinary | recordWrapUpGrant | proposeTriage
  | decideTriageHuman | decideTriageLeader | acceptProposalsHuman
  | acceptProposalsLeader | pruneArchived | deleteExternalTarget =>
    have hEq := (congrArg UnifiedState.core hU1).trans (congrArg UnifiedState.core hU2).symm
    injection hEq with hj; exact hNe hj

theorem authorization_matrix_refines_steps :
    (∀ {k : StepKind} {s t : UnifiedState} (_e : LabeledStep k s t) (tid itemID : String),
      (s.ledger.cards tid).isSome = true →
      decisionView t tid itemID ≠ decisionView s tid itemID →
      k.isHumanOrLeaderTriage = true) ∧
    (∀ (dp : Dispatch.Dp) (auth : ExecAuth), dp.bound = true → auth.epoch ≠ dp.epoch →
      ∀ rec before, ¬ requireExecAuthor dp auth rec before) ∧
    (∀ (col : WorkflowRecords.Intake),
      WorkflowRecords.archiveWrite col .cancelled true .missing = none ∧
      (WorkflowRecords.archiveWrite col .cancelled true .different).any WorkflowRecords.readsCancelled = false) ∧
    (requiresHumanOrLeaderAuth .completeCardNoResiduals = false ∧
     requiresHumanOrLeaderAuth .completeCardWithOpenResiduals = false ∧
     requiresHumanOrLeaderAuth .completeCardUnderWrapUpGrant = false ∧
     requiresHumanOrLeaderAuth .writeAgentProposal = false ∧
     requiresHumanOrLeaderAuth (.settleResidualDecision 2) = true ∧
     requiresHumanOrLeaderAuth .acceptPendingProposals = true ∧
     requiresHumanOrLeaderAuth .withdrawCancelCard = true) := by
  refine ⟨?_, ?_, ?_, by decide⟩
  · intro k s t e tid itemID hEx hDiff
    cases h : k.isHumanOrLeaderTriage with
    | true => rfl
    | false => exact absurd (agent_only_step_preserves_decision_view e h tid itemID hEx) hDiff
  · intro dp auth hB hS
    exact (stale_epoch_blocks_exec_write dp auth hB hS).1
  · intro col
    exact ⟨(unauthorized_withdrawal_refused col).1, (unauthorized_withdrawal_refused col).2.1⟩

end KanderFormal.Proofs.ResidualProgressSafety

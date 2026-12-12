import KanderFormal.Proofs.ResidualProgressSuffix

/-!
Inductive invariant preservation (`consistent_step`, `consistent_path`) for ALL
18 `LabeledStep` transitions, and universal single-batch prefix continuation
(`workflow_residual_prefix_can_finish`) proving that from ANY `ConsistentState`
and ANY `UnifiedStep`-reachable prefix, every `.deliver` card completes via
atomic `stageDoneResidualsStep` without requiring human/leader residual triage.
-/
namespace KanderFormal.Proofs.ResidualProgressInvariant

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress ResidualProgress
open ResidualProgressWrap ResidualProgressSuffix

private theorem boardCoherent_nonTerminal {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (hc : boardCoherent b) : boardCoherent b' :=
  match h with
  | .openPlan _ hLive _ => hLive
  | .publish _ | .close _ | .seal _ | .repeatPart _ _ _ | .expireUpload | .refreshUpload _ _ _ _ _ => hc
  | .reserve _ _ => ⟨hc, .initial⟩
  | .startUpload _ hOrd => ⟨hc, hOrd⟩
  | .storePart _ _ => by simpa [boardCoherent, List.append_assoc] using hc
  | .claimUpload _ _ _ => ⟨by simpa [boardCoherent] using hc.1, .initial⟩
  | .transport op ok => ⟨hc.1, GroupPushRecovery.transfer_reachable hc.2 op ok⟩
  | .applyReceived ok =>
    let midSnap : GroupPushRecovery.Snapshot := {GroupPushRecovery.start with phase := GroupPushRecovery.Phase.pushing}
    ⟨by decide, GroupPushRecovery.transfer_reachable (.step (t := midSnap) .initial .intent (by decide +kernel)) .push ok⟩
  | .receipts _ | .receiveOld | .takeover _ | .race _ | .replacementReceipt _ => trivial

private theorem nonTerminal_no_wrap_window {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (isJoint : Bool) (i : Nat) :
    ¬ wrapGrantWindow (if isJoint then .jointReview (.delivery b) else .singleBatch b) i := by
  cases h <;> cases isJoint <;> intro hw <;> cases hw

private theorem nonDelivery_col_eq {j1 j2 : JointReviewProgress.JointState}
    (h1 : ∀ b, j1 ≠ .delivery b) (h2 : ∀ b, j2 ≠ .delivery b)
    (hg : JointReviewProgress.goals j1 = JointReviewProgress.goals j2) (i : Nat) :
    memberColOfCore (.jointReview j2) i = memberColOfCore (.jointReview j1) i := by
  match j1, j2 with
  | .delivery b, _ => exact absurd rfl (h1 b)
  | _, .delivery b => exact absurd rfl (h2 b)
  | .rework .., .rework .. | .rework .., .schedule .. | .rework .., .sealed .. | .rework .., .deliveryReady .. | .rework .., .pagedUpload ..
  | .schedule .., .rework .. | .schedule .., .schedule .. | .schedule .., .sealed .. | .schedule .., .deliveryReady .. | .schedule .., .pagedUpload ..
  | .sealed .., .rework .. | .sealed .., .schedule .. | .sealed .., .sealed .. | .sealed .., .deliveryReady .. | .sealed .., .pagedUpload ..
  | .deliveryReady .., .rework .. | .deliveryReady .., .schedule .. | .deliveryReady .., .sealed .. | .deliveryReady .., .deliveryReady .. | .deliveryReady .., .pagedUpload ..
  | .pagedUpload .., .rework .. | .pagedUpload .., .schedule .. | .pagedUpload .., .sealed .. | .pagedUpload .., .deliveryReady .. | .pagedUpload .., .pagedUpload .. =>
    simp only [memberColOfCore, ← hg]

private theorem nonDelivery_no_wrap_window {j : JointReviewProgress.JointState}
    (hPre : ∀ b, j ≠ .delivery b) (i : Nat) : ¬ wrapGrantWindow (.jointReview j) i :=
  match j with
  | .delivery b => absurd rfl (hPre b)
  | .rework .. | .schedule .. | .sealed .. | .deliveryReady .. | .pagedUpload .. =>
    fun h => by cases h

theorem joint_pre_delivery_coherent_and_col {j j' : JointReviewProgress.JointState}
    (hPre : ∀ b, j ≠ .delivery b) (hj : JointReviewProgress.JointStep j j') :
    coreCoherent (.jointReview j') ∧
    (∀ i, memberColOfCore (.jointReview j') i = memberColOfCore (.jointReview j) i) := by
  have hGoals := JointReviewProgress.step_preserves_intent hj
  cases hj with
  | deliverStep _ => exact absurd rfl (hPre _)
  | reserveDirect _ _ _ _ _ hLive =>
    exact ⟨⟨hLive, .initial⟩, fun i => by simp [memberColOfCore, memberColOfBoard, JointReviewProgress.goals]⟩
  | claimPagedUpload _ _ _ _ _ _ _ _ _ hLive =>
    exact ⟨⟨hLive, .initial⟩, fun i => by simp [memberColOfCore, memberColOfBoard, JointReviewProgress.goals]⟩
  | _ =>
    exact ⟨trivial, fun i => nonDelivery_col_eq hPre (fun _ h => by cases h) hGoals i⟩

private theorem wrapStep_not_from_done (w' : WorkflowRecords.Wrap) :
    WorkflowRecords.wrapStep .done w' = false := by cases w' <;> decide

private theorem if_bool_none_eq_some {α : Type} {b : Bool} {body : Option α} {x : α}
    (h : (if b = true then none else body) = some x) : b = false ∧ body = some x := by
  cases b with
  | true => simp at h
  | false => exact ⟨rfl, by simpa using h⟩

private theorem recordResidualsStep_preserves_meta {l l' : ProjectLedger}
    {tid gid : String} {grant noneFlag : Bool} {cats : List Nat} {cur : List LedgerItem}
    (hRec : recordResidualsStep l tid gid grant noneFlag cats = some (l', cur))
    (hV : (cardOrInit l tid).taskID = tid ∧ 0 < (cardOrInit l tid).next ∧ (cardOrInit l tid).next < uint64Limit) :
    l'.boardCards = l.boardCards ∧
    (∀ x, x ≠ tid → l'.cards x = l.cards x) ∧
    ((cardOrInit l' tid).taskID = tid ∧ 0 < (cardOrInit l' tid).next ∧ (cardOrInit l' tid).next < uint64Limit) := by
  unfold recordResidualsStep at hRec
  cases hbc : l.boardCards tid with
  | none => rw [hbc] at hRec; cases hRec
  | some col =>
    rw [hbc] at hRec; dsimp only at hRec
    have h1 := (if_bool_none_eq_some hRec).2
    have h2 := (if_bool_none_eq_some h1).2
    have h3 := (if_bool_none_eq_some h2).2
    have h4 := (if_bool_none_eq_some h3).2
    have h5 := (if_bool_none_eq_some h4).2
    obtain ⟨hNotRoom, h6⟩ := if_bool_none_eq_some h5
    injection h6 with hEq
    have hs' := congrArg Prod.fst hEq; subst hs'
    have hR : counterRoomSteps (cardOrInit l tid).next cats.length = true := by
      cases hcr : counterRoomSteps (cardOrInit l tid).next cats.length with
      | true => rfl
      | false => simp [hcr] at hNotRoom
    rw [counterRoomSteps_iff _ _ hV.2.2] at hR
    have hLt : (cardOrInit l tid).next + cats.length < uint64Limit := of_decide_eq_true hR
    refine ⟨rfl, fun x hx => by simp [updateMap, hx], ?_⟩
    simp only [cardOrInit, updateMap, ↓reduceIte]
    have hT := hV.1; have hPos := hV.2.1
    simp only [cardOrInit] at hT hPos hLt
    exact ⟨hT, by omega, hLt⟩

private theorem appendReviewDisps_preserves_valid (tid gid : String) (seq seq' : Nat)
    (c c' : CardLedger) (disps : List ReviewDispInput)
    (hApp : appendReviewDisps tid gid seq c disps = some (seq', c'))
    (hV : c.taskID = tid ∧ 0 < c.next ∧ c.next < uint64Limit) :
    c'.taskID = tid ∧ 0 < c'.next ∧ c'.next < uint64Limit := by
  induction disps generalizing seq c with
  | nil =>
    simp only [appendReviewDisps, Option.some.injEq, Prod.mk.injEq] at hApp
    exact hApp.2 ▸ hV
  | cons d rest ih =>
    unfold appendReviewDisps at hApp
    cases hcat : reviewCategoryOf d with
    | none => rw [hcat] at hApp; exact ih seq c hApp hV
    | some cat =>
      rw [hcat] at hApp
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte] at hApp; exact ih seq c hApp hV
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte] at hApp
        by_cases hRoom : (ResidualLedger.counterWritable64 seq && ResidualLedger.counterWritable64 c.next) = true
        · simp only [hRoom, ↓reduceIte] at hApp
          have hNw : ResidualLedger.counterWritable64 c.next = true := (Bool.and_eq_true _ _).mp hRoom |>.2
          rw [ResidualLedger.checkCounter_uint64_iff c.next hV.2.2] at hNw
          have hLt : c.next + 1 < uint64Limit := of_decide_eq_true hNw
          exact ih (seq + 1) _ hApp ⟨hV.1, by simp, hLt⟩
        · simp only [hRoom, Bool.false_eq_true, ↓reduceIte] at hApp; cases hApp

private theorem stageDone_preserves_meta {l l' : ProjectLedger}
    {tid gid : String} {sv av ba : Bool} {disps : List ReviewDispInput}
    (hStage : stageDoneResidualsStep l tid gid sv av ba disps = some l')
    (hV : (cardOrInit l tid).taskID = tid ∧ 0 < (cardOrInit l tid).next ∧ (cardOrInit l tid).next < uint64Limit) :
    l'.boardCards = l.boardCards ∧
    (∀ x, x ≠ tid → l'.cards x = l.cards x) ∧
    ((cardOrInit l' tid).taskID = tid ∧ 0 < (cardOrInit l' tid).next ∧ (cardOrInit l' tid).next < uint64Limit) := by
  unfold stageDoneResidualsStep at hStage; dsimp only at hStage
  have hRun := (if_bool_none_eq_some hStage).2
  cases hApp : appendReviewDisps tid gid l.seq (cardOrInit l tid) (selectLatestCardDisps tid disps) with
  | none => rw [hApp] at hRun; cases hRun
  | some pair =>
    rcases pair with ⟨seq', c'⟩
    rw [hApp] at hRun; dsimp only at hRun
    have hV' := appendReviewDisps_preserves_valid tid gid l.seq seq' (cardOrInit l tid) c' _ hApp hV
    by_cases hSame : (c' == cardOrInit l tid) = true
    · simp only [hSame, ↓reduceIte, Option.some.injEq] at hRun; subst hRun
      exact ⟨rfl, fun _ _ => rfl, hV⟩
    · simp only [hSame, Bool.false_eq_true, ↓reduceIte, Option.some.injEq] at hRun; subst hRun
      refine ⟨rfl, fun x hx => by simp [updateMap, hx], ?_⟩
      simp only [cardOrInit, updateMap, ↓reduceIte]; exact hV'

private theorem applyTriageList_preserves_meta (ak : Nat) (author decision : String)
    (l : ProjectLedger) (entries : List (TriageInput × Option String)) :
    (applyTriageList ak author decision l entries).1.boardCards = l.boardCards ∧
    ∀ tid, (cardOrInit (applyTriageList ak author decision l entries).1 tid).taskID = (cardOrInit l tid).taskID ∧
           (cardOrInit (applyTriageList ak author decision l entries).1 tid).next = (cardOrInit l tid).next := by
  induction entries generalizing l with
  | nil => exact ⟨rfl, fun _ => ⟨rfl, rfl⟩⟩
  | cons hd rest ih =>
    rcases hd with ⟨e, accFrom⟩
    unfold applyTriageList; dsimp only
    obtain ⟨hBC, hC⟩ := ih _
    refine ⟨hBC, fun tid => ?_⟩
    obtain ⟨h1, h2⟩ := hC tid
    by_cases heq : tid = e.taskID
    · subst heq; simp only [cardOrInit, updateMap, ↓reduceIte] at h1 h2; exact ⟨h1, h2⟩
    · simp only [cardOrInit, updateMap, heq, ↓reduceIte] at h1 h2; exact ⟨h1, h2⟩

private theorem triageBatchStep_preserves_meta {l l' : ProjectLedger}
    {ak : Nat} {author decision : String} {ha hd hc : Bool}
    {entries : List TriageInput} {recs : List LedgerTriage}
    (hTr : triageBatchStep l ak author decision ha hd hc entries = some (l', recs)) :
    l'.boardCards = l.boardCards ∧
    ∀ tid, (cardOrInit l' tid).taskID = (cardOrInit l tid).taskID ∧
           (cardOrInit l' tid).next = (cardOrInit l tid).next := by
  unfold triageBatchStep at hTr; dsimp only at hTr
  repeat (split at hTr; · cases hTr)
  injection hTr with hEq
  have hs' := congrArg Prod.fst hEq; subst hs'
  exact applyTriageList_preserves_meta ak author decision l _

private theorem acceptProposalsStep_preserves_meta {l l' : ProjectLedger}
    {ak : Nat} {author decision : String} {ha hd hc : Bool}
    {cats : List Nat} {taskF : Option String}
    {refTaskOf : String → String} {labelValid : String → Bool} {recs : List LedgerTriage}
    (hAcc : acceptProposalsStep l ak author decision ha hd hc cats taskF refTaskOf labelValid = some (l', recs)) :
    l'.boardCards = l.boardCards ∧
    ∀ tid, (cardOrInit l' tid).taskID = (cardOrInit l tid).taskID ∧
           (cardOrInit l' tid).next = (cardOrInit l tid).next := by
  unfold acceptProposalsStep at hAcc; dsimp only at hAcc
  repeat (split at hAcc; · cases hAcc)
  injection hAcc with hEq
  have hs' := congrArg Prod.fst hEq; subst hs'
  exact applyTriageList_preserves_meta ak author decision l _

private theorem slot_at_replaceSlot {before after : List MemberSlot} {sl sl' x : MemberSlot} {i : Nat}
    (hi : (replaceSlot before sl' after)[i]? = some x) :
    (i = before.length ∧ x = sl') ∨ (i ≠ before.length ∧ (before ++ [sl] ++ after)[i]? = some x) := by
  by_cases hEq : i = before.length
  · subst hEq; simp [replaceSlot] at hi; exact Or.inl ⟨rfl, hi.symm⟩
  · refine Or.inr ⟨hEq, ?_⟩
    simp only [replaceSlot, List.append_assoc, List.singleton_append] at hi ⊢
    by_cases hLt : i < before.length
    · rw [List.getElem?_append_left hLt] at hi ⊢; exact hi
    · have hGe : before.length ≤ i := by omega
      rw [List.getElem?_append_right hGe] at hi ⊢
      cases hSub : i - before.length with
      | zero => omega
      | succ d => simpa [hSub] using hi

private theorem slot_id_ne_of_nodup {before after : List MemberSlot} {sl x : MemberSlot} {i : Nat}
    (hNd : ((before ++ [sl] ++ after).map MemberSlot.taskID).Nodup)
    (hi : (before ++ [sl] ++ after)[i]? = some x) (hne : i ≠ before.length) :
    x.taskID ≠ sl.taskID := by
  intro hEq
  have hNd' : (before.map MemberSlot.taskID ++ sl.taskID :: after.map MemberSlot.taskID).Nodup := by
    simpa [List.map_append, List.append_assoc] using hNd
  have hSplit := List.nodup_append.mp hNd'
  have hNotAfter := (List.nodup_cons.mp hSplit.2.1).1
  rw [List.append_assoc, List.singleton_append] at hi
  by_cases hLt : i < before.length
  · rw [List.getElem?_append_left hLt] at hi
    exact hSplit.2.2 x.taskID (List.mem_map.mpr ⟨x, List.mem_of_getElem? hi, rfl⟩) sl.taskID (by simp) hEq
  · have hGe : before.length ≤ i := by omega
    rw [List.getElem?_append_right hGe] at hi
    cases hSub : i - before.length with
    | zero => omega
    | succ d =>
      rw [hSub, List.getElem?_cons_succ] at hi
      exact hNotAfter (hEq ▸ List.mem_map.mpr ⟨x, List.mem_of_getElem? hi, rfl⟩)

private theorem nonTerminal_exec_preserved {b b' : WorkflowProgress.Board}
    (h : NonTerminalBoardStep b b') (isJoint : Bool) (i : Nat) (sl : MemberSlot)
    (hEx : wrapExecConsistent (if isJoint then .jointReview (.delivery b) else .singleBatch b) i sl) :
    wrapExecConsistent (if isJoint then .jointReview (.delivery b') else .singleBatch b') i sl :=
  match h with
  | .receipts (gs := gs) _ => by
    cases isJoint <;> (
      simp [wrapExecConsistent, List.getElem?_map] at hEx ⊢
      cases gs[i]? with
      | none => exact hEx
      | some g => cases g <;> exact hEx)
  | .openPlan .. | .publish .. | .close .. | .seal .. | .reserve .. | .startUpload ..
  | .storePart .. | .repeatPart .. | .expireUpload | .refreshUpload .. | .claimUpload ..
  | .transport .. | .receiveOld | .applyReceived .. | .takeover .. | .race ..
  | .replacementReceipt .. => by cases isJoint <;> simpa [wrapExecConsistent] using hEx

private theorem nonDelivery_exec_preserved {j j' : JointReviewProgress.JointState}
    (hPre : ∀ b, j ≠ .delivery b) (hj : JointReviewProgress.JointStep j j') (i : Nat) (sl : MemberSlot)
    (hEx : wrapExecConsistent (.jointReview j) i sl) :
    wrapExecConsistent (.jointReview j') i sl := by
  have hUnb : sl.execBound = false ∧ sl.wrapUpGrantActive = false := by
    cases j with
    | delivery b => exact absurd rfl (hPre b)
    | _ => exact hEx
  cases hj with
  | deliverStep _ => exact absurd rfl (hPre _)
  | _ => exact hUnb

/-- Every `LabeledStep` preserves `ConsistentState`, `holderClaimed`, `reviewDisps`,
`withdrawalAuth`, and `.singleBatch` flow kind. -/
theorem consistent_step {k : StepKind} {s t : UnifiedState}
    (e : LabeledStep k s t) (hCons : ConsistentState s) :
    ConsistentState t ∧
    t.slots.map MemberSlot.holderClaimed = s.slots.map MemberSlot.holderClaimed ∧
    t.slots.map MemberSlot.reviewDisps = s.slots.map MemberSlot.reviewDisps ∧
    t.slots.map MemberSlot.withdrawalAuth = s.slots.map MemberSlot.withdrawalAuth ∧
    ((∃ b, s.core = .singleBatch b) → ∃ b', t.core = .singleBatch b') := by
  have hG := labeled_step_preserves_goals e
  have hGoalsT : t.slots.map MemberSlot.goal = t.core.goals := by
    simpa [UnifiedState.goals] using hG.2.1.trans (hCons.goalsMatch.trans hG.1.symm)
  match e with
  | .stepNonTerminalBoard hLift =>
    cases hLift with
    | single hb =>
      refine ⟨{
        goalsMatch := hGoalsT
        idsUnique := hCons.idsUnique
        coherent := boardCoherent_nonTerminal hb hCons.coherent
        slotCol := fun i sl hi => by simpa [memberColOfCore, nonTerminalBoard_col hb] using hCons.slotCol i sl hi
        cardValid := hCons.cardValid
        doneSync := fun i sl hi => by simpa [memberColOfCore, nonTerminalBoard_col hb] using hCons.doneSync i sl hi
        cancelSync := fun i sl hi => by simpa [memberColOfCore, nonTerminalBoard_col hb] using hCons.cancelSync i sl hi
        execSync := fun i sl hi => nonTerminal_exec_preserved hb false i sl (hCons.execSync i sl hi)
        grantSync := fun i sl hi hg => absurd (hCons.grantSync i sl hi hg).2.2.1 (nonTerminal_no_wrap_window hb false i)
      }, rfl, rfl, rfl, fun _ => ⟨_, rfl⟩⟩
    | joint hb =>
      refine ⟨{
        goalsMatch := hGoalsT
        idsUnique := hCons.idsUnique
        coherent := boardCoherent_nonTerminal hb hCons.coherent
        slotCol := fun i sl hi => by simpa [memberColOfCore, nonTerminalBoard_col hb] using hCons.slotCol i sl hi
        cardValid := hCons.cardValid
        doneSync := fun i sl hi => by simpa [memberColOfCore, nonTerminalBoard_col hb] using hCons.doneSync i sl hi
        cancelSync := fun i sl hi => by simpa [memberColOfCore, nonTerminalBoard_col hb] using hCons.cancelSync i sl hi
        execSync := fun i sl hi => nonTerminal_exec_preserved hb true i sl (hCons.execSync i sl hi)
        grantSync := fun i sl hi hg => absurd (hCons.grantSync i sl hi hg).2.2.1 (nonTerminal_no_wrap_window hb true i)
      }, rfl, rfl, rfl, fun ⟨_, h⟩ => by cases h⟩
  | .stepJointPreDelivery hPre hj =>
    obtain ⟨hCoh, hColEq⟩ := joint_pre_delivery_coherent_and_col hPre hj
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := hCons.idsUnique
      coherent := hCoh
      slotCol := fun i sl hi => by rw [hColEq i]; exact hCons.slotCol i sl hi
      cardValid := hCons.cardValid
      doneSync := fun i sl hi => by rw [hColEq i]; exact hCons.doneSync i sl hi
      cancelSync := fun i sl hi => by rw [hColEq i]; exact hCons.cancelSync i sl hi
      execSync := fun i sl hi => nonDelivery_exec_preserved hPre hj i sl (hCons.execSync i sl hi)
      grantSync := fun i sl hi hg => absurd (hCons.grantSync i sl hi hg).2.2.1 (nonDelivery_no_wrap_window hPre i)
    }, rfl, rfl, rfl, fun ⟨_, h⟩ => by cases h⟩
  | .advanceIntakeMember (bs := bs) (as := as) (before := before) (after := after) (sl := sl) (src := src) (dst := dst) hIdx hGoal _ =>
    have hColAt : ∀ i, memberColOfCore (.singleBatch (.intake (bs ++ [.task .deliver dst] ++ as))) i =
        if i = before.length then some (intakeToCol dst) else memberColOfCore (.singleBatch (.intake (bs ++ [.task .deliver src] ++ as))) i := by
      intro i
      by_cases hEq : i = before.length
      · subst hEq; simp [memberColOfCore, memberColOfBoard, ← hIdx]
      · simp only [hEq, ↓reduceIte, memberColOfCore, memberColOfBoard, List.append_assoc, List.singleton_append]
        by_cases hLt : i < bs.length
        · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
        · have hGe : bs.length ≤ i := by omega
          rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
          cases hSub : i - bs.length with
          | zero => omega
          | succ d => simp
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := hCons.idsUnique
      coherent := trivial
      slotCol := fun i x hi => by
        rw [hColAt i]
        by_cases hEq : i = before.length
        · subst hEq; simp at hi; subst hi; simp [updateMap]
        · have hNe := slot_id_ne_of_nodup hCons.idsUnique hi hEq
          simp only [hEq, ↓reduceIte, updateMap, hNe]; exact hCons.slotCol i x hi
      cardValid := hCons.cardValid
      doneSync := fun i x hi => by
        rw [hColAt i]
        by_cases hEq : i = before.length
        · subst hEq; simp at hi; subst hi
          have hOld := hCons.doneSync before.length sl (by simp)
          have hSrcNe : memberColOfCore (.singleBatch (.intake (bs ++ [.task .deliver src] ++ as))) before.length ≠ some .done := by
            simp [memberColOfCore, memberColOfBoard, ← hIdx]; cases src <;> decide
          have hDstNe : some (intakeToCol dst) ≠ some .done := by cases dst <;> decide
          simp only [↓reduceIte]
          exact ⟨⟨fun hd => absurd (hOld.1.mp hd) hSrcNe, fun h => absurd h hDstNe⟩, hOld.2⟩
        · simp only [hEq, ↓reduceIte]; exact hCons.doneSync i x hi
      cancelSync := fun i x hi => by
        rw [hColAt i]
        by_cases hEq : i = before.length
        · subst hEq; simp at hi; subst hi
          have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte]
          exact ⟨fun hd => ⟨(hOld.1 hd).1, by cases dst <;> decide⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hEq, ↓reduceIte]; exact hCons.cancelSync i x hi
      execSync := fun i x hi => hCons.execSync i x hi
      grantSync := fun i x hi hg => absurd (hCons.grantSync i x hi hg).2.2.1 (by intro h; cases h)
    }, rfl, rfl, rfl, fun _ => ⟨_, rfl⟩⟩
  | .archiveCancelledMember (bs := bs) (as := as) (before := before) (after := after) (sl := sl) (col := col)
      auth _ rec hIdx hGoal hAuth hTermDec _ hCan =>
    have hRefNB : ReviewAdvanceEvidence.nonblank auth.decisionRef = true := by
      cases hR : ReviewAdvanceEvidence.nonblank auth.reasonText <;>
        cases hD : ReviewAdvanceEvidence.nonblank auth.decisionRef <;>
        simp [hR, hD] at hTermDec ⊢ <;> cases hTermDec
    let sl' : MemberSlot := { sl with cancelArchived := some ⟨⟨rec, beq_iff_eq.mp hCan⟩, auth.decisionRef⟩ }
    have hColAt : ∀ i, memberColOfCore (.singleBatch (.intake (bs ++ [.archived ⟨rec, beq_iff_eq.mp hCan⟩] ++ as))) i =
        if i = before.length then some .archived else memberColOfCore (.singleBatch (.intake (bs ++ [.task .cancel col] ++ as))) i := by
      intro i
      by_cases hEq : i = before.length
      · subst hEq; simp [memberColOfCore, memberColOfBoard, ← hIdx]
      · simp only [hEq, ↓reduceIte, memberColOfCore, memberColOfBoard, List.append_assoc, List.singleton_append]
        by_cases hLt : i < bs.length
        · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
        · have hGe : bs.length ≤ i := by omega
          rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
          cases hSub : i - bs.length with
          | zero => omega
          | succ d => simp
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := by simpa [hG.2.2] using hCons.idsUnique
      coherent := trivial
      slotCol := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [updateMap]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe]; exact hCons.slotCol i x hOldHi
      cardValid := fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact hCons.cardValid sl (by simp)
        · exact hCons.cardValid x (List.mem_of_getElem? hOldHi)
      doneSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.doneSync before.length sl (by simp)
          have hDc0 : sl.doneCommitted = false := hOld.2 hGoal
          simp only [↓reduceIte]
          exact ⟨⟨(fun h => by rw [hDc0] at h; cases h), (fun h => by cases h)⟩, fun _ => hDc0⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi
      cancelSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp only [↓reduceIte]
          exact ⟨(fun hd => by rw [hGoal] at hd; cases hd),
            fun _ => ⟨fun _ => ⟨⟨⟨rec, beq_iff_eq.mp hCan⟩, auth.decisionRef⟩, auth, rfl, hAuth, hRefNB, rfl, hCan⟩, fun _ => trivial⟩⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi
      execSync := fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact hCons.execSync before.length sl (by simp)
        · exact hCons.execSync i x hOldHi
      grantSync := fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact absurd (hCons.grantSync before.length sl (by simp) hg).2.2.1 (by intro h; cases h)
        · exact absurd (hCons.grantSync i x hOldHi hg).2.2.1 (by intro h; cases h)
    }, by simp [replaceSlot], by simp [replaceSlot], by simp [replaceSlot], fun _ => ⟨_, rfl⟩⟩
  | .advanceWrapMember (core := core) (bs := bs) (as := as) (before := before) (after := after) (sl := sl) (w := w) (w' := w') da hCore hIdx hGoal hNotDone hWrap =>
    let sl' : MemberSlot := nextWrapSlot sl w w' da
    have hWNotDone : w ≠ .done := fun h => by rw [h, wrapStep_not_from_done] at hWrap; cases hWrap
    have hListAt : ∀ i, (bs ++ [some w'] ++ as)[i]? =
        if i = before.length then some (some w') else (bs ++ [some w] ++ as)[i]? := by
      intro i
      by_cases hEq : i = before.length
      · subst hEq; simp [← hIdx]
      · simp only [hEq, ↓reduceIte, List.append_assoc, List.singleton_append]
        by_cases hLt : i < bs.length
        · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
        · have hGe : bs.length ≤ i := by omega
          rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
          cases hSub : i - bs.length with
          | zero => omega
          | succ d => simp
    have hColAt : ∀ i, memberColOfCore (withBoard core (.wrap (bs ++ [some w'] ++ as))) i =
        if i = before.length then some (wrapToCol w') else memberColOfCore core i := by
      intro i
      rcases hCore with rfl | rfl <;> (
        simp only [withBoard, memberColOfCore, memberColOfBoard]
        rw [hListAt i]
        by_cases hEq : i = before.length <;> simp [hEq])
    have hExecAt : wrapExecConsistent (withBoard core (.wrap (bs ++ [some w'] ++ as))) before.length sl' := by
      have hOldEx := hCons.execSync before.length sl (by simp)
      have hAtOld : (bs ++ [some w] ++ as)[before.length]? = some (some w) := by simp [← hIdx]
      have hAtNew : (bs ++ [some w'] ++ as)[before.length]? = some (some w') := by simp [← hIdx]
      rcases hCore with rfl | rfl <;> (
        simp only [withBoard, wrapExecConsistent, hAtOld, hAtNew] at hOldEx ⊢
        cases w <;> cases w' <;> simp [WorkflowRecords.wrapStep] at hWrap
        all_goals (try exact hNotDone rfl)
        all_goals (simp [sl', nextWrapSlot, hOldEx]))
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := by simpa [replaceSlot, nextWrapSlot_taskID] using hCons.idsUnique
      coherent := by rcases hCore with rfl | rfl <;> trivial
      slotCol := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [nextWrapSlot_taskID, updateMap]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe]; exact hCons.slotCol i x hOldHi
      cardValid := fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · simpa [cardOrInit, nextWrapSlot_taskID] using hCons.cardValid sl (by simp)
        · exact hCons.cardValid x (List.mem_of_getElem? hOldHi)
      doneSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.doneSync before.length sl (by simp)
          have hSrcNe : memberColOfCore core before.length ≠ some .done := by
            rcases hCore with rfl | rfl <;> (simp [memberColOfCore, memberColOfBoard, ← hIdx]; cases w <;> simp [wrapToCol] at hWNotDone ⊢)
          have hDstNe : some (wrapToCol w') ≠ some .done := by cases w' <;> simp [wrapToCol] at hNotDone ⊢
          simp only [↓reduceIte, nextWrapSlot_done, nextWrapSlot_goal]
          exact ⟨⟨fun hd => absurd (hOld.1.mp hd) hSrcNe, fun h => absurd h hDstNe⟩, hOld.2⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi
      cancelSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte, nextWrapSlot_goal, nextWrapSlot_cancel, nextWrapSlot_withdraw]
          exact ⟨fun hd => ⟨(hOld.1 hd).1, by cases w' <;> decide⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi
      execSync := fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · exact hExecAt
        · have hOldEx := hCons.execSync i x hOldHi
          rcases hCore with rfl | rfl <;> (
            simp only [withBoard, wrapExecConsistent, hListAt i, hNe, ↓reduceIte] at hOldEx ⊢
            exact hOldEx)
      grantSync := fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · cases w <;> cases w' <;> simp [WorkflowRecords.wrapStep] at hWrap
          all_goals (try exact absurd rfl hNotDone)
          all_goals (try (simp [nextWrapSlot] at hg; done))
          simp only [nextWrapSlot] at hg ⊢
          have hOld := hCons.grantSync before.length sl (by simp) hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;>
            simp [withBoard, wrapGrantWindow, ← hIdx]
        · have hOld := hCons.grantSync i x hOldHi hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;> (
            simp only [withBoard, wrapGrantWindow, hListAt i, hNe, ↓reduceIte]
            exact hOld.2.2.1)
    }, by simp [replaceSlot, nextWrapSlot_holder], by simp [replaceSlot, nextWrapSlot_disps],
      by simp [replaceSlot, nextWrapSlot_withdraw],
      fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
  | .authorizeWrapUpGrant (core := core) (bs := bs) (as := as) (before := before) (after := after)
      (sl := sl) (w := w) _ _ hCore hIdx hGoal hHolder hNotDone hAuth =>
    obtain ⟨_, _, _, _, _, _, _, _, _, _, _, hF, _, hOp, _⟩ := (requireAuthorizeWrapUp_iff _ _ _ _ _).mp hAuth
    have hWOpen : w = .prepared ∨ w = .accepted := by
      cases w with
      | waiting => have hb := hF.1; simp [wrapDpOf] at hb
      | prepared => exact Or.inl rfl
      | accepted => exact Or.inr rfl
      | expired => simp [wrapDpOf, Dispatch.Open] at hOp
      | done => have hb := hF.1; simp [wrapDpOf] at hb
    have hOldEx := hCons.execSync before.length sl (by simp)
    have hSlEx : sl.execBound = true ∧ 0 < sl.execRound ∧ 0 < sl.execEpoch := by
      have hAt : (bs ++ [some w] ++ as)[before.length]? = some (some w) := by simp [← hIdx]
      rcases hCore with rfl | rfl <;> (
        simp only [wrapExecConsistent, hAt] at hOldEx
        rcases hWOpen with rfl | rfl <;> exact hOldEx)
    have hListAt : ∀ i, (bs ++ [some .prepared] ++ as)[i]? =
        if i = before.length then some (some .prepared) else (bs ++ [some w] ++ as)[i]? := by
      intro i
      by_cases hEq : i = before.length
      · subst hEq; simp [← hIdx]
      · simp only [hEq, ↓reduceIte, List.append_assoc, List.singleton_append]
        by_cases hLt : i < bs.length
        · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
        · have hGe : bs.length ≤ i := by omega
          rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
          cases hSub : i - bs.length with
          | zero => omega
          | succ d => simp
    have hColAt : ∀ i, memberColOfCore (withBoard core (.wrap (bs ++ [some .prepared] ++ as))) i =
        if i = before.length then some .review else memberColOfCore core i := by
      intro i
      rcases hCore with rfl | rfl <;> (
        simp only [withBoard, memberColOfCore, memberColOfBoard]
        rw [hListAt i]
        by_cases hEq : i = before.length <;> simp [hEq, wrapToCol])
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := by simpa [hG.2.2] using hCons.idsUnique
      coherent := by rcases hCore with rfl | rfl <;> trivial
      slotCol := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [updateMap]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe]; exact hCons.slotCol i x hOldHi
      cardValid := fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨_, hOldHi⟩
        · exact hCons.cardValid sl (by simp)
        · exact hCons.cardValid x (List.mem_of_getElem? hOldHi)
      doneSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp only [↓reduceIte]
          exact ⟨⟨(fun h => by rw [hNotDone] at h; cases h), (fun h => by cases h)⟩,
            fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi
      cancelSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte]
          exact ⟨fun hd => ⟨(hOld.1 hd).1, by decide⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi
      execSync := fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · rcases hCore with rfl | rfl <;>
            simp [withBoard, wrapExecConsistent, ← hIdx, hSlEx.1, hSlEx.2.1]
        · have hOldEx' := hCons.execSync i x hOldHi
          rcases hCore with rfl | rfl <;> (
            simp only [withBoard, wrapExecConsistent, hListAt i, hNe, ↓reduceIte] at hOldEx' ⊢
            exact hOldEx')
      grantSync := fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · refine ⟨hGoal, hHolder, ?_, hSlEx.1, hSlEx.2.1, Nat.succ_pos _⟩
          rcases hCore with rfl | rfl <;>
            simp [withBoard, wrapGrantWindow, ← hIdx]
        · have hOld := hCons.grantSync i x hOldHi hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;> (
            simp only [withBoard, wrapGrantWindow, hListAt i, hNe, ↓reduceIte]
            exact hOld.2.2.1)
    }, by simp [replaceSlot], by simp [replaceSlot], by simp [replaceSlot],
      fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
  | .recordOrdinary (sl := sl) _ _ _ _ _ _ _ _ _ _ _ _ hRec | .recordWrapUpGrant (sl := sl) _ _ _ _ _ _ _ _ _ _ _ _ hRec =>
    obtain ⟨hBC, hOtherC, hVSl⟩ := recordResidualsStep_preserves_meta hRec (hCons.cardValid sl (by simp))
    refine ⟨{
      goalsMatch := hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := hCons.coherent
      slotCol := fun i x hi => by rw [hBC]; exact hCons.slotCol i x hi
      cardValid := fun x hx => by
        by_cases heq : x.taskID = sl.taskID
        · rw [heq]; exact hVSl
        · simpa [cardOrInit, hOtherC x.taskID heq] using hCons.cardValid x hx
      doneSync := hCons.doneSync
      cancelSync := hCons.cancelSync
      execSync := hCons.execSync
      grantSync := hCons.grantSync
    }, rfl, rfl, rfl, fun h => h⟩
  | .completeWrapMember (core := core) (bs := bs) (as := as) (before := before) (after := after) (sl := sl) _ hCore hIdx hGoal _ _ _ _ _ _ hStage =>
    obtain ⟨hBC, hOtherC, hVSl⟩ := stageDone_preserves_meta hStage (hCons.cardValid sl (by simp))
    have hListAt : ∀ i, (bs ++ [some .done] ++ as)[i]? =
        if i = before.length then some (some .done) else (bs ++ [some .accepted] ++ as)[i]? := by
      intro i
      by_cases hEq : i = before.length
      · subst hEq; simp [← hIdx]
      · simp only [hEq, ↓reduceIte, List.append_assoc, List.singleton_append]
        by_cases hLt : i < bs.length
        · rw [List.getElem?_append_left hLt, List.getElem?_append_left hLt]
        · have hGe : bs.length ≤ i := by omega
          rw [List.getElem?_append_right hGe, List.getElem?_append_right hGe]
          cases hSub : i - bs.length with
          | zero => omega
          | succ d => simp
    have hColAt : ∀ i, memberColOfCore (withBoard core (.wrap (bs ++ [some .done] ++ as))) i =
        if i = before.length then some .done else memberColOfCore core i := by
      intro i
      rcases hCore with rfl | rfl <;> (
        simp only [withBoard, memberColOfCore, memberColOfBoard]
        rw [hListAt i]
        by_cases hEq : i = before.length <;> simp [hEq, wrapToCol])
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := by simpa [hG.2.2] using hCons.idsUnique
      coherent := by rcases hCore with rfl | rfl <;> trivial
      slotCol := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp [updateMap]
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simp only [hNe, ↓reduceIte, updateMap, hIdNe, hBC]; exact hCons.slotCol i x hOldHi
      cardValid := fun x hx => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hx
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · exact hVSl
        · have hIdNe := slot_id_ne_of_nodup hCons.idsUnique hOldHi hNe
          simpa [cardOrInit, hOtherC x.taskID hIdNe] using hCons.cardValid x (List.mem_of_getElem? hOldHi)
      doneSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · simp only [↓reduceIte]
          exact ⟨trivial, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.doneSync i x hOldHi
      cancelSync := fun i x hi => by
        rw [hColAt i]
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · have hOld := hCons.cancelSync before.length sl (by simp)
          simp only [↓reduceIte]
          exact ⟨fun hd => ⟨(hOld.1 hd).1, by intro h; cases h⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        · simp only [hNe, ↓reduceIte]; exact hCons.cancelSync i x hOldHi
      execSync := fun i x hi => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · rcases hCore with rfl | rfl <;> simp [withBoard, wrapExecConsistent, ← hIdx]
        · have hOldEx := hCons.execSync i x hOldHi
          rcases hCore with rfl | rfl <;> (
            simp only [withBoard, wrapExecConsistent, hListAt i, hNe, ↓reduceIte] at hOldEx ⊢
            exact hOldEx)
      grantSync := fun i x hi hg => by
        rcases slot_at_replaceSlot (sl := sl) hi with ⟨rfl, rfl⟩ | ⟨hNe, hOldHi⟩
        · cases hg
        · have hOld := hCons.grantSync i x hOldHi hg
          refine ⟨hOld.1, hOld.2.1, ?_, hOld.2.2.2⟩
          rcases hCore with rfl | rfl <;> (
            simp only [withBoard, wrapGrantWindow, hListAt i, hNe, ↓reduceIte]
            exact hOld.2.2.1)
    }, by simp [replaceSlot], by simp [replaceSlot], by simp [replaceSlot],
      fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
  | .completeReplacement0 (core := core) (c := c) (b := b) (s0 := s0) (s1 := s1) (s2 := s2) hCore hGoal _ _ _ hStage =>
    obtain ⟨hBC, hOtherC, hV0⟩ := stageDone_preserves_meta hStage (hCons.cardValid s0 (by simp))
    have hNd := hCons.idsUnique
    simp only [List.map_cons, List.map_nil, List.nodup_cons, List.mem_cons, List.not_mem_nil, or_false, not_or] at hNd
    have h10 : s1.taskID ≠ s0.taskID := Ne.symm hNd.1.1
    have h20 : s2.taskID ≠ s0.taskID := Ne.symm hNd.1.2
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := by simpa [hG.2.2] using hCons.idsUnique
      coherent := by rcases hCore with rfl | rfl <;> trivial
      slotCol := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> simp [updateMap, withBoard, memberColOfCore, memberColOfBoard]
        | 1 => simp at hi; subst hi; simp only [updateMap, h10, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 1 s1 rfl
        | 2 => simp at hi; subst hi; simp only [updateMap, h20, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 2 s2 rfl
        | _ + 3 => simp at hi
      cardValid := fun x hx => by
        simp only [List.mem_cons, List.not_mem_nil, or_false] at hx
        rcases hx with rfl | rfl | rfl
        · exact hV0
        · simpa [cardOrInit, hOtherC x.taskID h10] using hCons.cardValid x (by simp)
        · simpa [cardOrInit, hOtherC x.taskID h20] using hCons.cardValid x (by simp)
      doneSync := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨⟨fun _ => rfl, fun _ => rfl⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 1 s1 rfl
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 2 s2 rfl
        | _ + 3 => simp at hi
      cancelSync := fun i x hi => by
        match i with
        | 0 =>
          simp at hi; subst hi; have hOld := hCons.cancelSync 0 s0 rfl
          rcases hCore with rfl | rfl <;> exact ⟨fun hd => ⟨(hOld.1 hd).1, fun h => by cases h⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 1 s1 rfl
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 2 s2 rfl
        | _ + 3 => simp at hi
      execSync := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨rfl, rfl⟩
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 1 s1 rfl
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 2 s2 rfl
        | _ + 3 => simp at hi
      grantSync := fun i x hi hg => by
        match i with
        | 0 => simp at hi; subst hi; cases hg
        | 1 => simp at hi; subst hi; have hW := (hCons.grantSync 1 s1 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | 2 => simp at hi; subst hi; have hW := (hCons.grantSync 2 s2 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | _ + 3 => simp at hi
    }, rfl, rfl, rfl, fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
  | .completeReplacement1 (core := core) (c := c) (a := a) (s0 := s0) (s1 := s1) (s2 := s2) hCore hGoal _ _ _ hStage =>
    obtain ⟨hBC, hOtherC, hV1⟩ := stageDone_preserves_meta hStage (hCons.cardValid s1 (by simp))
    have hNd := hCons.idsUnique
    simp only [List.map_cons, List.map_nil, List.nodup_cons, List.mem_cons, List.not_mem_nil, or_false, not_or] at hNd
    have h01 : s0.taskID ≠ s1.taskID := hNd.1.1
    have h21 : s2.taskID ≠ s1.taskID := Ne.symm hNd.2.1
    refine ⟨{
      goalsMatch := hGoalsT
      idsUnique := by simpa [hG.2.2] using hCons.idsUnique
      coherent := by rcases hCore with rfl | rfl <;> trivial
      slotCol := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; simp only [updateMap, h01, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 0 s0 rfl
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> simp [updateMap, withBoard, memberColOfCore, memberColOfBoard]
        | 2 => simp at hi; subst hi; simp only [updateMap, h21, ↓reduceIte, hBC]; rcases hCore with rfl | rfl <;> simpa [withBoard, memberColOfCore, memberColOfBoard] using hCons.slotCol 2 s2 rfl
        | _ + 3 => simp at hi
      cardValid := fun x hx => by
        simp only [List.mem_cons, List.not_mem_nil, or_false] at hx
        rcases hx with rfl | rfl | rfl
        · simpa [cardOrInit, hOtherC x.taskID h01] using hCons.cardValid x (by simp)
        · exact hV1
        · simpa [cardOrInit, hOtherC x.taskID h21] using hCons.cardValid x (by simp)
      doneSync := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 0 s0 rfl
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨⟨fun _ => rfl, fun _ => rfl⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.doneSync 2 s2 rfl
        | _ + 3 => simp at hi
      cancelSync := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 0 s0 rfl
        | 1 =>
          simp at hi; subst hi; have hOld := hCons.cancelSync 1 s1 rfl
          rcases hCore with rfl | rfl <;> exact ⟨fun hd => ⟨(hOld.1 hd).1, fun h => by cases h⟩, fun hc => by rw [hGoal] at hc; cases hc⟩
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.cancelSync 2 s2 rfl
        | _ + 3 => simp at hi
      execSync := fun i x hi => by
        match i with
        | 0 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 0 s0 rfl
        | 1 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact ⟨rfl, rfl⟩
        | 2 => simp at hi; subst hi; rcases hCore with rfl | rfl <;> exact hCons.execSync 2 s2 rfl
        | _ + 3 => simp at hi
      grantSync := fun i x hi hg => by
        match i with
        | 0 => simp at hi; subst hi; have hW := (hCons.grantSync 0 s0 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | 1 => simp at hi; subst hi; cases hg
        | 2 => simp at hi; subst hi; have hW := (hCons.grantSync 2 s2 rfl hg).2.2.1; rcases hCore with rfl | rfl <;> cases hW
        | _ + 3 => simp at hi
    }, rfl, rfl, rfl, fun ⟨_, hc⟩ => by rcases hCore with rfl | rfl <;> (try exact ⟨_, rfl⟩); cases hc⟩
  | .proposeTriage _ _ hTr | .decideTriageHuman _ _ _ hTr | .decideTriageLeader _ _ _ _ _ hTr =>
    obtain ⟨hBC, hMeta⟩ := triageBatchStep_preserves_meta hTr
    refine ⟨{
      goalsMatch := hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := hCons.coherent
      slotCol := fun i x hi => by rw [hBC]; exact hCons.slotCol i x hi
      cardValid := fun x hx => by
        obtain ⟨hT, hN⟩ := hMeta x.taskID
        have hV := hCons.cardValid x hx; exact ⟨hT.trans hV.1, hN ▸ hV.2.1, hN ▸ hV.2.2⟩
      doneSync := hCons.doneSync
      cancelSync := hCons.cancelSync
      execSync := hCons.execSync
      grantSync := hCons.grantSync
    }, rfl, rfl, rfl, fun h => h⟩
  | .acceptProposalsHuman _ _ _ _ _ _ hAcc | .acceptProposalsLeader _ _ _ _ _ _ _ _ hAcc =>
    obtain ⟨hBC, hMeta⟩ := acceptProposalsStep_preserves_meta hAcc
    refine ⟨{
      goalsMatch := hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := hCons.coherent
      slotCol := fun i x hi => by rw [hBC]; exact hCons.slotCol i x hi
      cardValid := fun x hx => by
        obtain ⟨hT, hN⟩ := hMeta x.taskID
        have hV := hCons.cardValid x hx; exact ⟨hT.trans hV.1, hN ▸ hV.2.1, hN ▸ hV.2.2⟩
      doneSync := hCons.doneSync
      cancelSync := hCons.cancelSync
      execSync := hCons.execSync
      grantSync := hCons.grantSync
    }, rfl, rfl, rfl, fun h => h⟩
  | .pruneArchived =>
    refine ⟨{
      goalsMatch := hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := hCons.coherent
      slotCol := hCons.slotCol
      cardValid := hCons.cardValid
      doneSync := hCons.doneSync
      cancelSync := hCons.cancelSync
      execSync := hCons.execSync
      grantSync := hCons.grantSync
    }, rfl, rfl, rfl, fun h => h⟩
  | .deleteExternalTarget extID hExt =>
    refine ⟨{
      goalsMatch := hCons.goalsMatch
      idsUnique := hCons.idsUnique
      coherent := hCons.coherent
      slotCol := fun i sl hi => by
        have hNe : sl.taskID ≠ extID := fun h => hExt (h ▸ List.mem_map.mpr ⟨sl, List.mem_of_getElem? hi, rfl⟩)
        simp only [updateMap, hNe, ↓reduceIte]; exact hCons.slotCol i sl hi
      cardValid := hCons.cardValid
      doneSync := hCons.doneSync
      cancelSync := hCons.cancelSync
      execSync := hCons.execSync
      grantSync := hCons.grantSync
    }, rfl, rfl, rfl, fun h => h⟩

theorem consistent_path {s t : UnifiedState} (p : WorkflowProgress.Path UnifiedStep s t)
    (hCons : ConsistentState s) :
    ConsistentState t ∧
    t.slots.map MemberSlot.holderClaimed = s.slots.map MemberSlot.holderClaimed ∧
    t.slots.map MemberSlot.reviewDisps = s.slots.map MemberSlot.reviewDisps ∧
    t.slots.map MemberSlot.withdrawalAuth = s.slots.map MemberSlot.withdrawalAuth ∧
    ((∃ b, s.core = .singleBatch b) → ∃ b', t.core = .singleBatch b') := by
  induction p with
  | nil => exact ⟨hCons, rfl, rfl, rfl, id⟩
  | cons e _ ih =>
    rcases e with ⟨_, hk⟩
    obtain ⟨hC1, hH1, hD1, hW1, hS1⟩ := consistent_step hk hCons
    obtain ⟨hC2, hH2, hD2, hW2, hS2⟩ := ih hC1
    exact ⟨hC2, hH2.trans hH1, hD2.trans hD1, hW2.trans hW1, fun h => hS2 (hS1 h)⟩

/-- **Universal single-batch prefix continuation (PMQA-001)**:
From ANY `ConsistentState` single-batch start `s0` and ANY `UnifiedStep`-reachable
prefix `sMid` (arbitrarily interleaving residual records, wrap-up grants, agent
proposals, human/leader triage, prunes, external target deletions, and board
steps), given external holder claims for `.deliver` cards and explicit card-bound
`WithdrawalGrant`s for `.cancel` cards, plus counter headroom, there exists a
**zero-human-triage** `Path NoHumanTriageStep sMid t` that atomically passes
`requireExecAuthor` and `stageDoneResidualsStep` on every `.deliver` card and
reaches `cardOutcomes t = some (s0.slots.map expectedTerminalOfSlot)` preserving
each cancelled card's exact decision reference. -/
theorem workflow_residual_prefix_can_finish
    (s0 sMid : UnifiedState) (b0 : WorkflowProgress.Board)
    (oracle : ExecAuthOracle)
    (hSingle : s0.core = .singleBatch b0)
    (hCons0 : ConsistentState s0)
    (hHolders0 : ∀ sl ∈ s0.slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hWithdraw0 : ∀ sl ∈ s0.slots, sl.goal = .cancel →
      ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
        auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true)
    (hPref : WorkflowProgress.Path UnifiedStep s0 sMid)
    (hExecMid : ∀ i sl, sMid.slots[i]? = some sl → sl.goal = .deliver →
      SlotExecAuthorized sMid.core i sl oracle)
    (hSeqRoom : sMid.ledger.seq + (sMid.slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ sMid.slots, (cardOrInit sMid.ledger sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ t : UnifiedState,
      WorkflowProgress.Path NoHumanTriageStep sMid t ∧
      cardOutcomes t = some (s0.slots.map expectedTerminalOfSlot) := by
  obtain ⟨hConsMid, hHoldEq, _, hWithEq, hSingleMid⟩ := consistent_path hPref hCons0
  obtain ⟨_, hSlotGoalEq, _⟩ := unified_path_preserves_goals hPref
  obtain ⟨bMid, hCoreMid⟩ := hSingleMid ⟨b0, hSingle⟩
  have hHoldMid : ∀ sl ∈ sMid.slots, sl.goal = .deliver → sl.holderClaimed = true := by
    intro sl hsl hDel
    obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
    have hEqG := congrArg (fun ys => ys[i]?) hSlotGoalEq
    have hEqH := congrArg (fun ys => ys[i]?) hHoldEq
    rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEqG hEqH
    cases h0 : s0.slots[i]? with
    | none => simp [h0] at hEqG
    | some sl0 =>
      simp only [h0, Option.map_some, Option.some.injEq] at hEqG hEqH
      rw [hEqH]; exact hHolders0 sl0 (List.mem_of_getElem? h0) (hEqG.symm.trans hDel)
  have hWithMid : ∀ sl ∈ sMid.slots, sl.goal = .cancel →
      ∃ auth, sl.withdrawalAuth = some auth ∧ ReviewAdvanceEvidence.nonblank auth.reasonText = true ∧
        auth.refKind = .authorized ∧ ReviewAdvanceEvidence.nonblank auth.decisionRef = true := by
    intro sl hsl hCan
    obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
    have hEqG := congrArg (fun ys => ys[i]?) hSlotGoalEq
    have hEqW := congrArg (fun ys => ys[i]?) hWithEq
    rw [List.getElem?_map, hi, Option.map_some, List.getElem?_map] at hEqG hEqW
    cases h0 : s0.slots[i]? with
    | none => simp [h0] at hEqG
    | some sl0 =>
      simp only [h0, Option.map_some, Option.some.injEq] at hEqG hEqW
      rw [hEqW]; exact hWithdraw0 sl0 (List.mem_of_getElem? h0) (hEqG.symm.trans hCan)
  rcases sMid with ⟨coreMid, slotsMid, ledgerMid⟩
  dsimp only at hCoreMid hConsMid hSlotGoalEq hWithEq hHoldMid hWithMid hExecMid hSeqRoom hNextRoom
  subst hCoreMid
  obtain ⟨t, pFin, hOut⟩ := finish_board_from_consistent false oracle bMid slotsMid ledgerMid
    hConsMid hHoldMid hExecMid (fun _ _ => hWithMid) hSeqRoom hNextRoom (fun _ _ => rfl)
  exact ⟨t, recorded_no_triage pFin, by rw [hOut, map_expectedTerminal_eq hSlotGoalEq hWithEq]⟩

end KanderFormal.Proofs.ResidualProgressInvariant

import KanderFormal.Proofs.ResidualProgressRecorded

namespace KanderFormal.Proofs.ResidualProgressWrap

open KanderFormal ResidualLedger ResidualEffective CompletionEvidence ResidualLedgerModel
open WorkflowProgress WorkflowRecords JointReviewProgress ResidualProgress

private theorem appendUniqueRunID_nodup {acc : List String} (h : acc.Nodup) (r : String) :
    (appendUniqueRunID acc r).Nodup := by
  unfold appendUniqueRunID
  by_cases hc : acc.contains r = true
  · rw [ite_eq_left_iff.mpr (fun hn => absurd hc hn)]; exact h
  · rw [ite_eq_right_iff.mpr (fun hy => absurd hy hc)]
    have hNotIn : r ∉ acc := fun hIn => hc (List.contains_iff_mem.mpr hIn)
    rw [List.nodup_append]
    exact ⟨h, List.nodup_cons.mpr ⟨by simp, List.nodup_nil⟩, fun a ha b hb => by
      simp only [List.mem_singleton] at hb; subst hb; intro hEq; subst hEq; exact hNotIn ha⟩

private theorem distinctRunIDs_nodup (xs : List ReviewDispInput) : (distinctRunIDs xs).Nodup := by
  unfold distinctRunIDs
  have hFold : ∀ (a : List String), a.Nodup → (xs.foldl (fun acc d => appendUniqueRunID acc d.runID) a).Nodup := by
    induction xs with
    | nil => intro a ha; exact ha
    | cons d _ ih => intro a ha; exact ih _ (appendUniqueRunID_nodup ha d.runID)
  exact hFold [] List.nodup_nil

private theorem sortByDispKey_length (xs : List ReviewDispInput) :
    (sortByDispKey xs).length = xs.length := by
  have hIns : ∀ (d : ReviewDispInput) (ys : List ReviewDispInput),
      (insertSortedByDispKey d ys).length = ys.length + 1 := fun d ys => by
    induction ys with
    | nil => rfl
    | cons y yt ih => unfold insertSortedByDispKey; split <;> simp [ih]
  induction xs with | nil => rfl | cons d _ ih => simp [sortByDispKey, hIns, ih]

private theorem selectLatestRunDisps_length_le (xs : List ReviewDispInput) :
    (selectLatestRunDisps xs).length ≤ xs.length := by
  unfold selectLatestRunDisps; rw [sortByDispKey_length]
  have hFold : ∀ (ys acc : List ReviewDispInput),
      (ys.foldl (fun a d => upsertLatestDispKey d a) acc).length ≤ acc.length + ys.length := by
    intro ys; induction ys with
    | nil => intro acc; simp
    | cons d rest ih =>
      intro acc
      have hUp : ∀ (zs : List ReviewDispInput), (upsertLatestDispKey d zs).length ≤ zs.length + 1 := by
        intro zs; induction zs with
        | nil => simp [upsertLatestDispKey]
        | cons z zt ihz => unfold upsertLatestDispKey; split <;> simp <;> omega
      have h1 := ih (upsertLatestDispKey d acc); have h2 := hUp acc
      simp only [List.foldl_cons, List.length_cons]; omega
  simpa using hFold xs []

private theorem sum_filter_runID_le {rs : List String} (hNd : rs.Nodup) (xs : List ReviewDispInput) :
    (rs.map fun r => (xs.filter fun d => d.runID == r).length).sum ≤ xs.length := by
  induction xs with
  | nil =>
    have h0 : ∀ l : List String, (l.map fun _ => (0 : Nat)).sum = 0 := fun l => by
      induction l with | nil => rfl | cons _ _ iht => simp [iht]
    simpa using Nat.le_of_eq (h0 rs)
  | cons d rest ih =>
    have hStep : ∀ (l : List String), l.Nodup →
        (l.map fun r => ((d :: rest).filter fun x => x.runID == r).length).sum ≤
        (l.map fun r => (rest.filter fun x => x.runID == r).length).sum + 1 := by
      intro l; induction l with
      | nil => intro _; simp
      | cons r rt ihr =>
        intro hL; have ⟨hNotIn, hNdT⟩ := List.nodup_cons.mp hL
        by_cases hEq : (d.runID == r) = true
        · have hMapEq : rt.map (fun r' => ((d :: rest).filter fun x => x.runID == r').length) =
              rt.map (fun r' => (rest.filter fun x => x.runID == r').length) :=
            List.map_congr_left fun r' hr' => by
              have hf : (d.runID == r') = false := Bool.eq_false_iff.mpr fun hT =>
                hNotIn ((beq_iff_eq.mp hEq) ▸ (beq_iff_eq.mp hT) ▸ hr')
              simp [hf]
          have hHead : ((d :: rest).filter fun x => x.runID == r).length = (rest.filter fun x => x.runID == r).length + 1 := by simp [hEq]
          simp only [List.map_cons, List.sum_cons, hHead, hMapEq]; omega
        · have hF : (d.runID == r) = false := Bool.eq_false_iff.mpr hEq
          have hT := ihr hNdT
          have hHead : ((d :: rest).filter fun x => x.runID == r).length = (rest.filter fun x => x.runID == r).length := by simp [hF]
          simp only [List.map_cons, List.sum_cons, hHead]; omega
    have h1 := hStep rs hNd; simp only [List.length_cons]; omega

theorem selectLatestCardDisps_length_le (taskID : String) (history : List ReviewDispInput) :
    (selectLatestCardDisps taskID history).length ≤ history.length := by
  unfold selectLatestCardDisps; dsimp only
  have hEach : ∀ (rs : List String) (live : List ReviewDispInput),
      (rs.map fun r => ((selectLatestRunDisps (live.filter fun d => d.runID == r)).filter fun d => d.taskID == taskID).length).sum ≤
      (rs.map fun r => (live.filter fun d => d.runID == r).length).sum := by
    intro rs live; induction rs with
    | nil => simp
    | cons r rt ih =>
      simp only [List.map_cons, List.sum_cons]
      have h1 := List.length_filter_le (fun d : ReviewDispInput => d.taskID == taskID) (selectLatestRunDisps (live.filter fun d => d.runID == r))
      have h2 := selectLatestRunDisps_length_le (live.filter fun d => d.runID == r)
      omega
  rw [List.length_flatMap]
  exact Nat.le_trans (hEach _ _) (Nat.le_trans (sum_filter_runID_le (distinctRunIDs_nodup _) _) (List.length_filter_le _ history))

theorem appendReviewDisps_succeeds_with_room
    (taskID groupID : String) (seq : Nat) (c : CardLedger) (disps : List ReviewDispInput)
    (hSeq : seq + disps.length < uint64Limit)
    (hNext : c.next + disps.length < uint64Limit)
    (hNextPos : 0 < c.next) :
    ∃ seq' c',
      appendReviewDisps taskID groupID seq c disps = some (seq', c') ∧
      seq' ≤ seq + disps.length ∧
      c'.next ≤ c.next + disps.length ∧
      c'.taskID = c.taskID ∧
      c'.recorded = c.recorded ∧
      0 < c'.next := by
  induction disps generalizing seq c with
  | nil => exact ⟨seq, c, rfl, Nat.le_refl _, Nat.le_refl _, rfl, rfl, hNextPos⟩
  | cons d rest ih =>
    unfold appendReviewDisps
    cases hcat : reviewCategoryOf d with
    | none =>
      obtain ⟨s', c', hEq, hS, hN, hT, hR, hP⟩ := ih seq c (by simp at hSeq; omega) (by simp at hNext; omega) hNextPos
      exact ⟨s', c', hEq, by simp; omega, by simp; omega, hT, hR, hP⟩
    | some cat =>
      by_cases hDup : hasReviewSnapshot c.items d.runID d.findingID = true
      · simp only [hDup, ↓reduceIte]
        obtain ⟨s', c', hEq, hS, hN, hT, hR, hP⟩ := ih seq c (by simp at hSeq; omega) (by simp at hNext; omega) hNextPos
        exact ⟨s', c', hEq, by simp; omega, by simp; omega, hT, hR, hP⟩
      · simp only [hDup, Bool.false_eq_true, ↓reduceIte]
        have hS1 : ResidualLedger.counterWritable64 seq = true := by
          rw [ResidualLedger.checkCounter_uint64_iff seq (by unfold uint64Limit at hSeq; simp at hSeq; omega)]
          exact decide_eq_true (by unfold uint64Limit at hSeq; simp at hSeq; omega)
        have hN1 : ResidualLedger.counterWritable64 c.next = true := by
          rw [ResidualLedger.checkCounter_uint64_iff c.next (by unfold uint64Limit at hNext; simp at hNext; omega)]
          exact decide_eq_true (by unfold uint64Limit at hNext; simp at hNext; omega)
        simp only [hS1, hN1, Bool.and_self, ↓reduceIte]
        let c1 : CardLedger := { c with
          next := c.next + 1
          items := c.items ++ [⟨makeItemID taskID c.next, taskID, groupID,
            .review d.runID d.findingID d.recordID d.status, cat,
            d.original, d.basis, d.evidencePath, d.author, false, seq + 1⟩] }
        obtain ⟨s', c', hEq, hS, hN, hT, hR, hP⟩ := ih (seq + 1) c1
          (by simp at hSeq; omega) (by simp [c1] at hNext ⊢; omega) (by simp [c1])
        exact ⟨s', c', hEq, by simp; omega, by simp [c1] at hN ⊢; omega, hT, hR, hP⟩

theorem stageDone_succeeds_when_recorded (l : ProjectLedger) (sl : MemberSlot)
    (hRec : ∃ c, l.cards sl.taskID = some c ∧ c.recorded = true)
    (hCardValid : (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hSeq : l.seq + sl.reviewDisps.length < uint64Limit)
    (hNext : (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ l',
      stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation
        l.activation.isSome false sl.reviewDisps = some l' ∧
      l'.seq ≤ l.seq + sl.reviewDisps.length ∧
      l'.activation = l.activation ∧
      l'.boardCards = l.boardCards ∧
      (∀ tid, tid ≠ sl.taskID → l'.cards tid = l.cards tid) ∧
      (cardOrInit l' sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l' sl.taskID).next ∧
      (cardOrInit l' sl.taskID).next < uint64Limit ∧ Recorded l' sl.taskID := by
  rcases hRec with ⟨c0, hc0, hRec0⟩
  have hLenLe := selectLatestCardDisps_length_le sl.taskID sl.reviewDisps
  obtain ⟨seq', c', hApp, hS, hN, hT, hR, hP⟩ :=
    appendReviewDisps_succeeds_with_room sl.taskID sl.groupID l.seq (cardOrInit l sl.taskID)
      (selectLatestCardDisps sl.taskID sl.reviewDisps) (by omega) (by omega) hCardValid.2.1
  have hRecOK : ceAccepts "residualRecord" [true, true] = true := by decide
  have hPass : stageDoneResidualsStep l sl.taskID sl.groupID sl.startedAfterActivation
      l.activation.isSome false sl.reviewDisps =
      if c' == cardOrInit l sl.taskID then some l else some { l with
        seq := seq', cards := updateMap l.cards sl.taskID (some c'),
        taskIndex := insertSortedUnique sl.taskID l.taskIndex } := by
    unfold stageDoneResidualsStep; dsimp only
    cases ceAccepts "residualApplies" [sl.startedAfterActivation, l.activation.isSome, false]
    · simp only [Bool.false_eq_true, ↓reduceIte, Bool.not_true, hApp]
    · simp only [↓reduceIte, hc0, Option.isSome_some, hRec0, hRecOK, Bool.not_true, Bool.false_eq_true, hApp]
  rw [hPass]
  by_cases hSame : (c' == cardOrInit l sl.taskID) = true
  · simp only [hSame, ↓reduceIte]
    exact ⟨l, rfl, by omega, rfl, rfl, fun _ _ => rfl, hCardValid.1, hCardValid.2.1, hCardValid.2.2, c0, hc0, hRec0⟩
  · simp only [hSame, Bool.false_eq_true, ↓reduceIte]
    refine ⟨_, rfl, by dsimp only; omega, rfl, rfl, fun tid hNe => by simp [updateMap, hNe],
      by simp only [cardOrInit, updateMap, ↓reduceIte]; exact hT.trans hCardValid.1,
      by simp [cardOrInit, updateMap, hP], by simp [cardOrInit, updateMap]; omega,
      ⟨c', by simp [updateMap], by simpa [cardOrInit, hc0, hRec0] using hR⟩⟩

private theorem record_none_in_active_col (l : ProjectLedger) (taskID groupID : String)
    (grant : Bool) (col : BoardCol)
    (hCol : col = .working ∨ col = .review)
    (hBC : l.boardCards taskID = some col)
    (hCardValid : (cardOrInit l taskID).taskID = taskID ∧
      0 < (cardOrInit l taskID).next ∧ (cardOrInit l taskID).next < uint64Limit) :
    let c0 := cardOrInit l taskID
    let c' : CardLedger := { c0 with recorded := true, items := applySupersede grant c0.items }
    let l' : ProjectLedger := { l with
      cards := updateMap l.cards taskID (some c')
      taskIndex := insertSortedUnique taskID l.taskIndex }
    recordResidualsStep l taskID groupID grant true [] =
      some (l', c'.items.filter fun it => !it.superseded) := by
  intro c0 c' l'
  have hSt : ResidualLedger.rejectionOf (ResidualLedger.runEvent 0 "admitRecordState" [enumV col.toKernel]).1 = some 0 := by
    rcases hCol with rfl | rfl <;> decide
  have hSh : ResidualLedger.rejectionOf (ResidualLedger.runEvent 0 "admitRecordShape" [boolV true, boolV false, boolV false]).1 = some 0 := by decide
  have hCR : (ResidualLedger.runEvent 4294967295 "checkCardRecord"
      [boolV true, boolV (c0.taskID == taskID), natV (hi32 c0.next), natV (lo32 c0.next)]).2 = true := by
    simpa [c0, hi32, lo32, hCardValid.1, hCardValid.2.1] using ResidualLedger.checkCardRecord_spec true true c0.next hCardValid.2.2
  unfold recordResidualsStep
  simp only [hBC, hSt, hSh, hCR, counterRoomSteps, buildRecordItems, List.isEmpty_nil,
    List.length_nil, Nat.not_lt_zero, decide_false, List.all_nil, List.append_nil,
    Nat.add_zero, bne_self_eq_false, Bool.false_eq_true, Bool.not_true, ↓reduceIte, c0]
  rfl

theorem ensure_recorded_in_active_col
    (core : FlowCore) (before after : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (cf : CallerExecFact)
    (hGoal : sl.goal = .deliver)
    (hHolder : sl.holderClaimed = true)
    (hNotDone : sl.doneCommitted = false)
    (hGrantMatch : (execDpOf core before.length sl).grant = sl.wrapUpGrantActive)
    (hCaller : sl.execAuth = some cf)
    (hCard : cf.taskID = sl.taskID)
    (hExec : requireExecAuthor (execDpOf core before.length sl) cf.auth cf.hasReceipt cf.beforeDeadline)
    (hCol : memberColOfCore core before.length = some .working ∨
            memberColOfCore core before.length = some .review)
    (hBoardCol : l.boardCards sl.taskID = memberColOfCore core before.length)
    (hCardValid : (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit) :
    ∃ l',
      WorkflowProgress.Path RecordedStep ⟨core, before ++ [sl] ++ after, l⟩
        ⟨core, before ++ [sl] ++ after, l'⟩ ∧
      (∃ c, l'.cards sl.taskID = some c ∧ c.recorded = true) ∧
      l'.seq = l.seq ∧
      l'.activation = l.activation ∧
      l'.boardCards = l.boardCards ∧
      (∀ tid, tid ≠ sl.taskID → l'.cards tid = l.cards tid) ∧
      (cardOrInit l' sl.taskID).taskID = sl.taskID ∧
      (cardOrInit l' sl.taskID).next = (cardOrInit l sl.taskID).next := by
  by_cases hAlready : ∃ c, l.cards sl.taskID = some c ∧ c.recorded = true
  · exact ⟨l, .nil _, hAlready, rfl, rfl, rfl, fun _ _ => rfl, hCardValid.1, rfl⟩
  · have ⟨col, hColEq, hColAct⟩ : ∃ col, memberColOfCore core before.length = some col ∧ (col = .working ∨ col = .review) := by
      rcases hCol with hW | hR
      · exact ⟨.working, hW, Or.inl rfl⟩
      · exact ⟨.review, hR, Or.inr rfl⟩
    let c0 := cardOrInit l sl.taskID
    let c' : CardLedger := { c0 with recorded := true, items := applySupersede sl.wrapUpGrantActive c0.items }
    let l' : ProjectLedger := { l with cards := updateMap l.cards sl.taskID (some c'), taskIndex := insertSortedUnique sl.taskID l.taskIndex }
    have hStepRec : recordResidualsStep l sl.taskID sl.groupID sl.wrapUpGrantActive true [] =
        some (l', c'.items.filter fun it => !it.superseded) :=
      record_none_in_active_col l sl.taskID sl.groupID sl.wrapUpGrantActive col hColAct (hBoardCol.trans hColEq) hCardValid
    have keep : DoneRecorded ⟨core, before ++ [sl] ++ after, l⟩ → DoneRecorded ⟨core, before ++ [sl] ++ after, l'⟩ := fun h => by
      refine record_update_preserves (h := h) (id := sl.taskID) ?_ ⟨c', ?_, rfl⟩ ?_
      · rfl
      · simp [l', updateMap]
      · intro tid hne; simp [l', updateMap, hne]
    have hStep : RecordedStep ⟨core, before ++ [sl] ++ after, l⟩ ⟨core, before ++ [sl] ++ after, l'⟩ := by
      cases hGr : sl.wrapUpGrantActive
      · rw [hGr] at hStepRec
        exact ⟨.recordOrdinary, keep, .recordOrdinary cf true [] hGoal hHolder hGr (hGrantMatch.trans hGr) hNotDone hCol hCaller hCard hExec hStepRec⟩
      · rw [hGr] at hStepRec
        exact ⟨.recordGrant, keep, .recordWrapUpGrant cf true [] hGoal hHolder hGr (hGrantMatch.trans hGr) hNotDone hCol hCaller hCard hExec hStepRec⟩
    exact ⟨l', .cons hStep (.nil _), ⟨c', by simp [l', updateMap], rfl⟩, rfl, rfl, rfl,
      fun tid hne => by simp [l', updateMap, hne], by simp [l', cardOrInit, updateMap, c']; exact hCardValid.1, by simp [l', cardOrInit, updateMap, c']; rfl⟩

def wrapGoalOf : Option WorkflowRecords.Wrap → WorkflowProgress.Goal
  | some _ => .deliver | none => .cancel

def finishedWrap : Option WorkflowRecords.Wrap → Option WorkflowRecords.Wrap
  | some _ => some .done | none => none

private theorem opt_eq_some_of_bind_singleton {α : Type} {o : Option α} {x : α}
    (h : (o.bind fun a => some [a]) = some [x]) : o = some x := by
  cases o with | none => cases h | some a => simp at h; rw [h]

theorem wrap_outcomes_all_done (xs : List (Option WorkflowRecords.Wrap)) :
    WorkflowProgress.outcomes (.wrap (xs.map finishedWrap)) = some (xs.map wrapGoalOf) := by
  have hCan : WorkflowProgress.outcomes (.wrap [none]) = some [.cancel] := by decide
  simp only [WorkflowProgress.outcomes, List.mapM_cons, List.mapM_nil, bind, pure] at hCan
  have hCanOpt := opt_eq_some_of_bind_singleton hCan
  have hw : WorkflowRecords.written = true := WorkflowRecords.wrap_checked.2.2.2
  induction xs with
  | nil => rfl
  | cons a _ ih =>
    cases a with
    | none =>
      simp only [WorkflowProgress.outcomes, List.map_cons, List.mapM_cons, finishedWrap, wrapGoalOf, bind, pure] at ih ⊢
      rw [hCanOpt] at ih ⊢; dsimp only [Option.bind]; rw [ih]
    | some _ =>
      simp only [WorkflowProgress.outcomes, List.map_cons, List.mapM_cons, finishedWrap, wrapGoalOf, hw, ↓reduceIte, bind, pure] at ih ⊢
      dsimp only [Option.bind]; rw [ih]

theorem cardOutcomes_of_done_wrap (core : FlowCore) (xs : List (Option WorkflowRecords.Wrap))
    (slots : List MemberSlot) (l : ProjectLedger)
    (hCore : core = .singleBatch (.wrap (xs.map finishedWrap)) ∨
             core = .jointReview (.delivery (.wrap (xs.map finishedWrap))))
    (hGoals : slots.map MemberSlot.goal = xs.map wrapGoalOf)
    (hAll : ∀ sl ∈ slots,
      (sl.goal = .deliver → sl.doneCommitted = true) ∧
      (sl.goal = .cancel → ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
        ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
        WorkflowRecords.readsCancelled ac.record.val = true)) :
    cardOutcomes ⟨core, slots, l⟩ = some (slots.map expectedTerminalOfSlot) := by
  have hOut : core.outcomes = some (xs.map wrapGoalOf) := by rcases hCore with rfl | rfl <;> exact wrap_outcomes_all_done xs
  unfold cardOutcomes; simp only [hOut, hGoals, beq_self_eq_true, ↓reduceIte]
  clear hGoals hOut hCore
  induction slots with
  | nil => rfl
  | cons sl _ ih =>
    simp only [List.mapM_cons, List.map_cons]
    have hsl := hAll sl List.mem_cons_self
    have ih' := ih (fun x hx => hAll x (List.mem_cons_of_mem _ hx))
    cases hg : sl.goal with
    | deliver =>
      simp only [hsl.1 hg, ↓reduceIte, expectedTerminalOfSlot, hg, bind, Option.bind]; rw [ih']; rfl
    | cancel =>
      obtain ⟨ac, auth, hac, hauth, hnb, hrefeq, _⟩ := hsl.2 hg
      have hRecEq : ac.record = WorkflowRecords.authorized := by
        rcases ac with ⟨⟨v, hv⟩, dr⟩; rcases WorkflowRecords.authorized with ⟨v0, hv0⟩; cases hv; cases hv0; rfl
      simp only [hac, hauth, hnb, hrefeq, beq_self_eq_true, Bool.and_self, expectedTerminalOfSlot, hg, hRecEq, bind, Option.bind]
      rw [ih']; rfl

private theorem complete_accepted_wrap_member
    (core : FlowCore) (doneWs restWs : List (Option WorkflowRecords.Wrap))
    (doneSlots restSlots : List MemberSlot) (sl : MemberSlot) (l : ProjectLedger)
    (cf : CallerExecFact)
    (hCore : core = .singleBatch (.wrap (doneWs ++ [some .accepted] ++ restWs)) ∨
             core = .jointReview (.delivery (.wrap (doneWs ++ [some .accepted] ++ restWs))))
    (hLen : doneWs.length = doneSlots.length)
    (hGoal : sl.goal = .deliver) (hHolder : sl.holderClaimed = true)
    (hNotDone : sl.doneCommitted = false)
    (hCaller : sl.execAuth = some cf) (hCard : cf.taskID = sl.taskID)
    (hExecAuth : requireExecAuthor (wrapDpOf .accepted sl) cf.auth cf.hasReceipt cf.beforeDeadline)
    (hBC : l.boardCards sl.taskID = some .working)
    (hCardValid : (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hSeq : l.seq + sl.reviewDisps.length < uint64Limit)
    (hNext : (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    ∃ l1,
      WorkflowProgress.Path RecordedStep
        ⟨core, doneSlots ++ [sl] ++ restSlots, l⟩
        ⟨withBoard core (.wrap (doneWs ++ [some .done] ++ restWs)),
          doneSlots ++ [{ sl with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }] ++ restSlots, l1⟩ ∧
      l1.seq ≤ l.seq + sl.reviewDisps.length ∧
      (∀ tid, tid ≠ sl.taskID → l1.boardCards tid = l.boardCards tid) ∧
      (∀ tid, tid ≠ sl.taskID → l1.cards tid = l.cards tid) := by
  have hColWork : memberColOfCore core doneSlots.length = some .working := by
    rcases hCore with rfl | rfl <;> simp [memberColOfCore, memberColOfBoard, ← hLen, wrapToCol]
  have hDpEq : execDpOf core doneSlots.length sl = wrapDpOf .accepted sl := by
    rcases hCore with rfl | rfl <;> simp [execDpOf, ← hLen]
  have hExecCore : requireExecAuthor (execDpOf core doneSlots.length sl) cf.auth cf.hasReceipt cf.beforeDeadline := hDpEq ▸ hExecAuth
  obtain ⟨lRec, pRec, hHasRec, hSeqR, _, hBCR, hOtherC, hTIdR, hNextR⟩ :=
    ensure_recorded_in_active_col core doneSlots restSlots sl l cf hGoal hHolder hNotDone
      (by rw [hDpEq]; rfl) hCaller hCard hExecCore (Or.inl hColWork) (by rw [hBC, hColWork]) hCardValid
  obtain ⟨lStage, hStage, hSeqS, _, hBCS, hOtherCS, _, _, _, hRecS⟩ :=
    stageDone_succeeds_when_recorded lRec sl hHasRec ⟨hTIdR, hNextR ▸ hCardValid.2.1, hNextR ▸ hCardValid.2.2⟩
      (by rw [hSeqR]; exact hSeq) (by rw [hNextR]; exact hNext)
  have hDoneStep : RecordedStep
      ⟨core, doneSlots ++ [sl] ++ restSlots, lRec⟩
      ⟨withBoard core (.wrap (doneWs ++ [some .done] ++ restWs)),
        doneSlots ++ [{ sl with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }] ++ restSlots,
        { lStage with boardCards := updateMap lStage.boardCards sl.taskID (some .done) }⟩ :=
    ⟨.completeWrap, (fun h => by refine complete_preserves (h := h) doneSlots restSlots sl _ ?_ rfl ?_ hRecS hOtherCS <;> rfl),
      LabeledStep.completeWrapMember (after := restSlots) cf hCore hLen
        hGoal hHolder hNotDone hCaller hCard hExecCore WorkflowRecords.wrap_checked.2.2.1 hStage⟩
  exact ⟨_, pRec.append (.cons hDoneStep (.nil _)), by dsimp only; omega,
    fun tid hne => by simp [updateMap, hne, hBCS, hBCR], fun tid hne => by rw [hOtherCS tid hne, hOtherC tid hne]⟩

theorem finish_wrap_suffix
    (isJoint : Bool) (oracle : ExecAuthOracle)
    (doneWs remWs : List (Option WorkflowRecords.Wrap))
    (doneSlots remSlots : List MemberSlot) (l : ProjectLedger)
    (hLen : doneWs.length = doneSlots.length)
    (hLenRem : remWs.length = remSlots.length)
    (hGoalsDone : doneSlots.map MemberSlot.goal = doneWs.map wrapGoalOf)
    (hGoalsRem : remSlots.map MemberSlot.goal = remWs.map wrapGoalOf)
    (hIdsUnique : ((doneSlots ++ remSlots).map MemberSlot.taskID).Nodup)
    (hDoneOK : ∀ sl ∈ doneSlots,
      (sl.goal = .deliver → sl.doneCommitted = true) ∧
      (sl.goal = .cancel → ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
        ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
        WorkflowRecords.readsCancelled ac.record.val = true))
    (hRemCan : ∀ sl ∈ remSlots, sl.goal = .cancel →
      ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
        ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
        WorkflowRecords.readsCancelled ac.record.val = true)
    (hRemDeliv : ∀ (i : Nat) (sl : MemberSlot), remSlots[i]? = some sl → sl.goal = .deliver →
      sl.holderClaimed = true ∧
      (sl.doneCommitted = true ↔ remWs[i]? = some (some WorkflowRecords.Wrap.done)) ∧
      ((remWs[i]? = some (some WorkflowRecords.Wrap.prepared) ∨
        remWs[i]? = some (some WorkflowRecords.Wrap.accepted)) → 0 < sl.execRound ∧ 0 < sl.execEpoch) ∧
      BoardExecAuthorized (.wrap remWs) i sl oracle ∧
      l.boardCards sl.taskID = (remWs[i]?.bind fun (ow : Option WorkflowRecords.Wrap) => ow.map wrapToCol))
    (hCardValid : ∀ sl ∈ remSlots,
      (cardOrInit l sl.taskID).taskID = sl.taskID ∧
      0 < (cardOrInit l sl.taskID).next ∧ (cardOrInit l sl.taskID).next < uint64Limit)
    (hSeqRoom : l.seq + (remSlots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ remSlots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    let mkCore (ws : List (Option WorkflowRecords.Wrap)) : FlowCore :=
      if isJoint then .jointReview (.delivery (.wrap ws)) else .singleBatch (.wrap ws)
    ∃ finalSlots l',
      WorkflowProgress.Path RecordedStep
        ⟨mkCore (doneWs ++ remWs), doneSlots ++ remSlots, l⟩
        ⟨mkCore (doneWs ++ remWs.map finishedWrap), doneSlots ++ finalSlots, l'⟩ ∧
      finalSlots.map MemberSlot.goal = remSlots.map MemberSlot.goal ∧
      finalSlots.map MemberSlot.withdrawalAuth = remSlots.map MemberSlot.withdrawalAuth ∧
      (∀ sl ∈ finalSlots,
        (sl.goal = .deliver → sl.doneCommitted = true) ∧
        (sl.goal = .cancel → ∃ ac auth, sl.cancelArchived = some ac ∧ sl.withdrawalAuth = some auth ∧
          ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
          WorkflowRecords.readsCancelled ac.record.val = true)) := by
  induction remWs generalizing doneWs doneSlots remSlots l with
  | nil =>
    cases remSlots with
    | nil => exact ⟨[], l, .nil _, rfl, rfl, fun _ h => by cases h⟩
    | cons _ _ => simp at hLenRem
  | cons ow restWs ih =>
    cases remSlots with
    | nil => simp at hLenRem
    | cons sl restSlots =>
      have hRestLen : restWs.length = restSlots.length := by simp at hLenRem; exact hLenRem
      have ⟨hGoalHd, hGoalTl⟩ : sl.goal = wrapGoalOf ow ∧ restSlots.map MemberSlot.goal = restWs.map wrapGoalOf := by
        simpa [List.map_cons] using hGoalsRem
      have hSlNotInRest : sl.taskID ∉ restSlots.map MemberSlot.taskID :=
        (List.nodup_cons.mp (List.nodup_append.mp (by simpa [List.map_append] using hIdsUnique)).2.1).1
      let TermOK (x : MemberSlot) : Prop :=
        (x.goal = .deliver → x.doneCommitted = true) ∧
        (x.goal = .cancel → ∃ ac auth, x.cancelArchived = some ac ∧ x.withdrawalAuth = some auth ∧
          ReviewAdvanceEvidence.nonblank auth.decisionRef = true ∧ ac.decisionRef = auth.decisionRef ∧
          WorkflowRecords.readsCancelled ac.record.val = true)
      cases ow with
      | none =>
        have hNextDoneOK : ∀ x ∈ doneSlots ++ [sl], TermOK x := fun x hx => by
          rcases List.mem_append.mp hx with hd | hs
          · exact hDoneOK x hd
          · rw [List.mem_singleton.mp hs]; exact ⟨(fun h => by rw [hGoalHd] at h; cases h), hRemCan sl List.mem_cons_self⟩
        obtain ⟨finRest, l', pRest, hGR, hWR, hAR⟩ := ih (doneWs ++ [none]) (doneSlots ++ [sl]) restSlots l
          (by simp [hLen]) hRestLen (by simp [hGoalsDone, hGoalHd, wrapGoalOf]) hGoalTl
          (by simpa [List.append_assoc] using hIdsUnique) hNextDoneOK
          (fun x hx => hRemCan x (List.mem_cons_of_mem _ hx)) (fun i x hx hg => hRemDeliv (i + 1) x hx hg)
          (fun x hx => hCardValid x (List.mem_cons_of_mem _ hx)) (by simp at hSeqRoom; omega)
          (fun x hx => hNextRoom x (List.mem_cons_of_mem _ hx))
        exact ⟨sl :: finRest, l', by simpa [List.append_assoc, finishedWrap] using pRest,
          by simp [hGR], by simp [hWR], fun x hx => by rcases List.mem_cons.mp hx with rfl | hx'; exact hNextDoneOK x (by simp); exact hAR x hx'⟩
      | some w =>
        have hSlInfo := hRemDeliv 0 sl rfl hGoalHd
        have hSlDoneIff : sl.doneCommitted = true ↔ w = .done := by simpa using hSlInfo.2.1
        have hSlExecPos : (w = .prepared ∨ w = .accepted) → 0 < sl.execRound ∧ 0 < sl.execEpoch := fun hw =>
          hSlInfo.2.2.1 (by rcases hw with rfl | rfl <;> simp)
        have hSlBoardCol : l.boardCards sl.taskID = some (wrapToCol w) := by simpa using hSlInfo.2.2.2.2
        let mkCore (ws : List (Option WorkflowRecords.Wrap)) : FlowCore :=
          if isJoint then .jointReview (.delivery (.wrap ws)) else .singleBatch (.wrap ws)
        have hCoreEq (ws : List (Option WorkflowRecords.Wrap)) :
            mkCore ws = .singleBatch (.wrap ws) ∨ mkCore ws = .jointReview (.delivery (.wrap ws)) := by cases isJoint <;> simp [mkCore]
        have hWithBoard (ws ws' : List (Option WorkflowRecords.Wrap)) : withBoard (mkCore ws) (.wrap ws') = mkCore ws' := by cases isJoint <;> rfl
        have hFinishOne : ∃ slDone l1,
            slDone.goal = .deliver ∧ slDone.taskID = sl.taskID ∧ slDone.doneCommitted = true ∧
            slDone.withdrawalAuth = sl.withdrawalAuth ∧
            WorkflowProgress.Path RecordedStep
              ⟨mkCore (doneWs ++ [some w] ++ restWs), doneSlots ++ [sl] ++ restSlots, l⟩
              ⟨mkCore (doneWs ++ [some .done] ++ restWs), doneSlots ++ [slDone] ++ restSlots, l1⟩ ∧
            l1.seq ≤ l.seq + sl.reviewDisps.length ∧
            (∀ tid, tid ≠ sl.taskID → l1.boardCards tid = l.boardCards tid) ∧
            (∀ tid, tid ≠ sl.taskID → l1.cards tid = l.cards tid) := by
          have hMkAdv (u u' : WorkflowRecords.Wrap) (da : Option CallerExecFact) (slCur : MemberSlot) (lCur : ProjectLedger)
              (hGCur : slCur.goal = .deliver) (hNeD : u' ≠ .done) (hWS : WorkflowRecords.wrapStep u u' = true) :
              RecordedStep ⟨mkCore (doneWs ++ [some u] ++ restWs), doneSlots ++ [slCur] ++ restSlots, lCur⟩
                ⟨mkCore (doneWs ++ [some u'] ++ restWs), doneSlots ++ [nextWrapSlot slCur u u' da] ++ restSlots,
                  { lCur with boardCards := updateMap lCur.boardCards slCur.taskID (some (wrapToCol u')) }⟩ :=
            ⟨.wrapAdvance, trivial, by simpa [hWithBoard, replaceSlot] using LabeledStep.advanceWrapMember da (hCoreEq _) hLen hGCur hNeD hWS⟩
          let GoalOne (wCur : WorkflowRecords.Wrap) (slCur : MemberSlot) (lCur : ProjectLedger) : Prop :=
            ∃ slDone l1, slDone.goal = .deliver ∧ slDone.taskID = sl.taskID ∧ slDone.doneCommitted = true ∧
              slDone.withdrawalAuth = sl.withdrawalAuth ∧
              WorkflowProgress.Path RecordedStep
                ⟨mkCore (doneWs ++ [some wCur] ++ restWs), doneSlots ++ [slCur] ++ restSlots, lCur⟩
                ⟨mkCore (doneWs ++ [some .done] ++ restWs), doneSlots ++ [slDone] ++ restSlots, l1⟩ ∧
              l1.seq ≤ l.seq + sl.reviewDisps.length ∧
              (∀ tid, tid ≠ sl.taskID → l1.boardCards tid = l.boardCards tid) ∧
              (∀ tid, tid ≠ sl.taskID → l1.cards tid = l.cards tid)
          have hAcceptAndFinish (slCur : MemberSlot) (lCur : ProjectLedger) (cf : CallerExecFact)
              (hGCur : slCur.goal = .deliver) (hTId : slCur.taskID = sl.taskID) (hHCur : slCur.holderClaimed = true)
              (hNDCur : slCur.doneCommitted = false) (hWCur : slCur.withdrawalAuth = sl.withdrawalAuth)
              (hDCur : slCur.reviewDisps = sl.reviewDisps) (hPos : 0 < slCur.execRound ∧ 0 < slCur.execEpoch)
              (hCfCard : cf.taskID = slCur.taskID) (hCfAuth : cf.auth = ⟨slCur.execRound, slCur.execEpoch⟩)
              (hCfRec : cf.hasReceipt = true) (hLSeq : lCur.seq = l.seq) (hLCards : lCur.cards = l.cards)
              (hLBC : ∀ tid, tid ≠ sl.taskID → lCur.boardCards tid = l.boardCards tid) :
              GoalOne .prepared slCur lCur := by
            have hS := hMkAdv .prepared .accepted (some cf) slCur lCur hGCur (by decide) WorkflowRecords.wrap_checked.2.1
            let slA := nextWrapSlot slCur .prepared .accepted (some cf)
            let lAdv : ProjectLedger := { lCur with boardCards := updateMap lCur.boardCards slCur.taskID (some .working) }
            have hReq : requireExecAuthor (wrapDpOf .accepted slA) cf.auth cf.hasReceipt cf.beforeDeadline := by
              rw [requireExecAuthor_iff, hCfAuth]; exact Or.inr ⟨⟨rfl, Nat.ne_of_gt hPos.1, Nat.ne_of_gt hPos.2, rfl, rfl⟩, hCfRec, rfl⟩
            obtain ⟨l1, p1, hS1, hBC1, hC1⟩ := complete_accepted_wrap_member
              (mkCore (doneWs ++ [some .accepted] ++ restWs)) doneWs restWs doneSlots restSlots slA lAdv cf
              (hCoreEq _) hLen hGCur hHCur hNDCur rfl hCfCard hReq
              (by simp [slA, nextWrapSlot, lAdv, updateMap])
              (by simpa [slA, nextWrapSlot, lAdv, cardOrInit, hTId, hLCards] using hCardValid sl List.mem_cons_self)
              (by simp [lAdv, slA, nextWrapSlot, hLSeq, hDCur] at hSeqRoom ⊢; omega)
              (by simpa [slA, nextWrapSlot, lAdv, cardOrInit, hTId, hLCards, hDCur] using hNextRoom sl List.mem_cons_self)
            rw [hWithBoard] at p1
            exact ⟨{ slA with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }, l1, hGCur, hTId, rfl, hWCur, .cons hS p1, by simpa [lAdv, slA, nextWrapSlot, hLSeq, hDCur] using hS1,
              fun tid hne => by rw [hBC1 tid (hTId ▸ hne)]; simp [lAdv, updateMap, hTId, hne, hLBC tid hne],
              fun tid hne => by rw [hC1 tid (hTId ▸ hne)]; simp [lAdv, hLCards]⟩
          have hGrantThenFinish (wCur : WorkflowRecords.Wrap) (slCur : MemberSlot) (lCur : ProjectLedger)
              (fact : WrapUpGrantFact) (cf : CallerExecFact)
              (hGCur : slCur.goal = .deliver) (hTId : slCur.taskID = sl.taskID) (hHCur : slCur.holderClaimed = true)
              (hNDCur : slCur.doneCommitted = false) (hWCur : slCur.withdrawalAuth = sl.withdrawalAuth)
              (hDCur : slCur.reviewDisps = sl.reviewDisps) (hPos : 0 < slCur.execRound ∧ 0 < slCur.execEpoch)
              (hGrant : requireAuthorizeWrapUp slCur.taskID (wrapDpOf wCur slCur) ⟨slCur.execRound, slCur.execEpoch⟩ (wrapColIdx wCur) fact)
              (hCfCard : cf.taskID = slCur.taskID) (hCfAuth : cf.auth = ⟨slCur.execRound, slCur.execEpoch + 1⟩)
              (hCfRec : cf.hasReceipt = true) (hLSeq : lCur.seq = l.seq) (hLCards : lCur.cards = l.cards)
              (hLBC : ∀ tid, tid ≠ sl.taskID → lCur.boardCards tid = l.boardCards tid) :
              GoalOne wCur slCur lCur := by
            let slG : MemberSlot := { slCur with execEpoch := slCur.execEpoch + 1, execAuth := none, wrapUpGrantActive := true }
            let lG : ProjectLedger := { lCur with boardCards := updateMap lCur.boardCards slCur.taskID (some .review) }
            have hSG : RecordedStep ⟨mkCore (doneWs ++ [some wCur] ++ restWs), doneSlots ++ [slCur] ++ restSlots, lCur⟩
                ⟨mkCore (doneWs ++ [some .prepared] ++ restWs), doneSlots ++ [slG] ++ restSlots, lG⟩ :=
              ⟨.authorizeGrant ⟨slCur.execRound, slCur.execEpoch⟩ fact, trivial, by
                simpa [hWithBoard, replaceSlot, slG, lG] using
                  LabeledStep.authorizeWrapUpGrant ⟨slCur.execRound, slCur.execEpoch⟩ fact (hCoreEq _) hLen hGCur hHCur hNDCur hGrant⟩
            obtain ⟨slDone, l1, h1, h2, h3, h4, pRest, h5, h6, h7⟩ := hAcceptAndFinish slG lG cf hGCur hTId hHCur hNDCur hWCur hDCur
              ⟨hPos.1, Nat.succ_pos _⟩ hCfCard hCfAuth hCfRec hLSeq hLCards (fun tid hne => by simp [lG, updateMap, hTId, hne, hLBC tid hne])
            exact ⟨slDone, l1, h1, h2, h3, h4, .cons hSG pRest, h5, h6, h7⟩
          have hFinishPrepared (slCur : MemberSlot) (lCur : ProjectLedger)
              (hGCur : slCur.goal = .deliver) (hTId : slCur.taskID = sl.taskID) (hHCur : slCur.holderClaimed = true)
              (hNDCur : slCur.doneCommitted = false) (hWCur : slCur.withdrawalAuth = sl.withdrawalAuth)
              (hDCur : slCur.reviewDisps = sl.reviewDisps) (hPos : 0 < slCur.execRound ∧ 0 < slCur.execEpoch)
              (hAuthP : PreparedOrGrantAuthorized slCur .prepared oracle) (hLSeq : lCur.seq = l.seq) (hLCards : lCur.cards = l.cards)
              (hLBC : ∀ tid, tid ≠ sl.taskID → lCur.boardCards tid = l.boardCards tid) :
              GoalOne .prepared slCur lCur := by
            rcases hAuthP with ⟨cf, _, hCfCard, hCfAuth, hCfRec⟩ | ⟨fact, cf, hGrant, _, hCfCard, hCfAuth, hCfRec⟩
            · exact hAcceptAndFinish slCur lCur cf hGCur hTId hHCur hNDCur hWCur hDCur hPos hCfCard hCfAuth hCfRec hLSeq hLCards hLBC
            · exact hGrantThenFinish .prepared slCur lCur fact cf hGCur hTId hHCur hNDCur hWCur hDCur hPos hGrant hCfCard hCfAuth hCfRec hLSeq hLCards hLBC
          cases w with
          | done => exact ⟨sl, l, hGoalHd, rfl, hSlDoneIff.mpr rfl, rfl, .nil _, by omega, fun _ _ => rfl, fun _ _ => rfl⟩
          | accepted =>
            have hNotDone : sl.doneCommitted = false := Bool.eq_false_iff.mpr fun h => by cases hSlDoneIff.mp h
            rcases hSlInfo.2.2.2.1 with ⟨cf, hCfEq, hCfCard, hCfEx⟩ | ⟨fact, cf, hGrant, _, hCfCard, hCfAuth, hCfRec⟩
            · obtain ⟨l1, p1, hS1, hBC1, hC1⟩ := complete_accepted_wrap_member
                (mkCore (doneWs ++ [some .accepted] ++ restWs)) doneWs restWs doneSlots restSlots sl l cf
                (hCoreEq _) hLen hGoalHd hSlInfo.1 hNotDone hCfEq hCfCard hCfEx hSlBoardCol
                (hCardValid sl List.mem_cons_self) (by simp at hSeqRoom; omega) (hNextRoom sl List.mem_cons_self)
              rw [hWithBoard] at p1
              exact ⟨{ sl with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false }, l1, hGoalHd, rfl, rfl, rfl, p1, hS1, hBC1, hC1⟩
            · exact hGrantThenFinish .accepted sl l fact cf hGoalHd rfl hSlInfo.1 hNotDone rfl rfl (hSlExecPos (Or.inr rfl)) hGrant hCfCard hCfAuth hCfRec rfl rfl (fun _ _ => rfl)
          | prepared =>
            have hNotDone : sl.doneCommitted = false := Bool.eq_false_iff.mpr fun h => by cases hSlDoneIff.mp h
            exact hFinishPrepared sl l hGoalHd rfl hSlInfo.1 hNotDone rfl rfl (hSlExecPos (Or.inl rfl)) hSlInfo.2.2.2.1 rfl rfl (fun _ _ => rfl)
          | waiting =>
            have hNotDone : sl.doneCommitted = false := Bool.eq_false_iff.mpr fun h => by cases hSlDoneIff.mp h
            have hS1 := hMkAdv .waiting .prepared none sl l hGoalHd (by decide) WorkflowRecords.wrap_checked.1
            obtain ⟨slDone, l1, h1, h2, h3, h4, pRest, h5, h6, h7⟩ :=
              hFinishPrepared (nextWrapSlot sl .waiting .prepared none)
                { l with boardCards := updateMap l.boardCards sl.taskID (some .review) }
                hGoalHd rfl hSlInfo.1 hNotDone rfl rfl ⟨Nat.succ_pos _, Nat.succ_pos _⟩ hSlInfo.2.2.2.1 rfl rfl
                (fun tid hne => by simp [updateMap, hne])
            exact ⟨slDone, l1, h1, h2, h3, h4, .cons hS1 pRest, h5, h6, h7⟩
          | expired =>
            have hNotDone : sl.doneCommitted = false := Bool.eq_false_iff.mpr fun h => by cases hSlDoneIff.mp h
            have hS0 := hMkAdv .expired .waiting none sl l hGoalHd (by decide) WorkflowRecords.expired_checked.2
            let slW := nextWrapSlot sl .expired .waiting none
            let l0p : ProjectLedger := { l with boardCards := updateMap l.boardCards sl.taskID (some .review) }
            have hS1 := hMkAdv .waiting .prepared none slW l0p hGoalHd (by decide) WorkflowRecords.wrap_checked.1
            obtain ⟨slDone, l1, h1, h2, h3, h4, pRest, h5, h6, h7⟩ :=
              hFinishPrepared (nextWrapSlot slW .waiting .prepared none)
                { l0p with boardCards := updateMap l0p.boardCards slW.taskID (some .review) }
                hGoalHd rfl hSlInfo.1 hNotDone rfl rfl ⟨Nat.succ_pos _, Nat.succ_pos _⟩ hSlInfo.2.2.2.1 rfl rfl
                (fun tid hne => by simp [l0p, slW, nextWrapSlot, updateMap, hne])
            exact ⟨slDone, l1, h1, h2, h3, h4, .cons hS0 (.cons hS1 pRest), h5, h6, h7⟩
        obtain ⟨slDone, l1, hSDGoal, hSDId, hSDDone, hSDWith, pOne, hSeq1, hBC1, hC1⟩ := hFinishOne
        have hNextDoneOK : ∀ x ∈ doneSlots ++ [slDone], TermOK x := fun x hx => by
          rcases List.mem_append.mp hx with hd | hs
          · exact hDoneOK x hd
          · rw [List.mem_singleton.mp hs]; exact ⟨fun _ => hSDDone, fun h => by rw [hSDGoal] at h; cases h⟩
        have hOtherNotSl : ∀ x ∈ restSlots, x.taskID ≠ sl.taskID := fun x hx heq =>
          hSlNotInRest (heq ▸ List.mem_map.mpr ⟨x, hx, rfl⟩)
        obtain ⟨finRest, l', pRest, hGR, hWR, hAR⟩ := ih (doneWs ++ [some .done]) (doneSlots ++ [slDone]) restSlots l1
          (by simp [hLen]) hRestLen (by simp [hGoalsDone, hSDGoal, wrapGoalOf]) hGoalTl
          (by simpa [List.append_assoc, hSDId] using hIdsUnique) hNextDoneOK
          (fun x hx => hRemCan x (List.mem_cons_of_mem _ hx))
          (fun i x hx hg => by
            have hOld := hRemDeliv (i + 1) x hx hg
            exact ⟨hOld.1, hOld.2.1, hOld.2.2.1, hOld.2.2.2.1, (hBC1 x.taskID (hOtherNotSl x (List.mem_of_getElem? hx))).trans hOld.2.2.2.2⟩)
          (fun x hx => by simpa [cardOrInit, hC1 x.taskID (hOtherNotSl x hx)] using hCardValid x (List.mem_cons_of_mem _ hx))
          (by simp at hSeqRoom; omega)
          (fun x hx => by simpa [cardOrInit, hC1 x.taskID (hOtherNotSl x hx)] using hNextRoom x (List.mem_cons_of_mem _ hx))
        refine ⟨slDone :: finRest, l', ?_, by simp [hGR, hSDGoal, hGoalHd, wrapGoalOf], by simp [hWR, hSDWith],
          fun x hx => by rcases List.mem_cons.mp hx with rfl | hx'; exact hNextDoneOK x (by simp); exact hAR x hx'⟩
        have pOne' : WorkflowProgress.Path RecordedStep
            ⟨mkCore (doneWs ++ some w :: restWs), doneSlots ++ sl :: restSlots, l⟩
            ⟨mkCore ((doneWs ++ [some .done]) ++ restWs), (doneSlots ++ [slDone]) ++ restSlots, l1⟩ := by
          simpa [List.append_assoc] using pOne
        simpa [List.append_assoc, finishedWrap] using pOne'.append pRest

theorem lift_nonTerminal_path {isJoint : Bool} {slots : List MemberSlot} {l : ProjectLedger}
    {b1 b2 : WorkflowProgress.Board} (p : WorkflowProgress.Path NonTerminalBoardStep b1 b2) :
    let mkCore (b : WorkflowProgress.Board) : FlowCore :=
      if isJoint then .jointReview (.delivery b) else .singleBatch b
    WorkflowProgress.Path RecordedStep ⟨mkCore b1, slots, l⟩ ⟨mkCore b2, slots, l⟩ := by
  induction p with
  | nil _ => exact .nil _
  | @cons x y _ e _ ih =>
    cases isJoint
    · exact .cons ⟨.board, trivial, .stepNonTerminalBoard (.single e)⟩ ih
    · exact .cons ⟨.board, trivial, .stepNonTerminalBoard (.joint e)⟩ ih

theorem transfer_nonTerminal_path (gs : List WorkflowProgress.Goal)
    {s t : GroupPushRecovery.Snapshot} (ops : List GroupPushRecovery.Op)
    (ok : ops.foldlM GroupPushRecovery.transferNext s = some t) :
    WorkflowProgress.Path NonTerminalBoardStep (.transfer gs s) (.transfer gs t) := by
  induction ops generalizing s with
  | nil => simp at ok; cases ok; exact .nil _
  | cons e _ ih =>
    cases hx : GroupPushRecovery.transferNext s e with
    | none => simp [List.foldlM_cons, hx] at ok
    | some _ => simp [List.foldlM_cons, hx] at ok; exact .cons (.transport e hx) (ih ok)

theorem race_nonTerminal (es suffix : List InFlightPush.Event) :
    WorkflowProgress.Path NonTerminalBoardStep (.racing es) (.racing (es ++ suffix)) := by
  induction suffix generalizing es with
  | nil => simpa using WorkflowProgress.Path.nil (r := NonTerminalBoardStep) (.racing es)
  | cons e _ ih => exact .cons (.race e) (by simpa [List.append_assoc] using ih (es ++ [e]))

private theorem map_wrapGoalOf_init (gs : List WorkflowProgress.Goal) :
    (gs.map fun g => match g with | .deliver => some WorkflowRecords.Wrap.waiting | .cancel => none).map wrapGoalOf = gs := by
  induction gs with | nil => rfl | cons g _ ih => cases g <;> simp [wrapGoalOf, ih]

theorem map_expectedTerminal_eq {xs ys : List MemberSlot}
    (hG : xs.map MemberSlot.goal = ys.map MemberSlot.goal)
    (hW : xs.map MemberSlot.withdrawalAuth = ys.map MemberSlot.withdrawalAuth) :
    xs.map expectedTerminalOfSlot = ys.map expectedTerminalOfSlot := by
  induction xs generalizing ys with
  | nil => cases ys with | nil => rfl | cons _ _ => simp at hG
  | cons x _ ih =>
    cases ys with
    | nil => simp at hG
    | cons y _ =>
      simp only [List.map_cons, List.cons.injEq] at hG hW ⊢
      exact ⟨by unfold expectedTerminalOfSlot; rw [hG.1, hW.1], ih hG.2 hW.2⟩

theorem finish_transfer_from_consistent
    (isJoint : Bool) (oracle : ExecAuthOracle)
    (gs : List WorkflowProgress.Goal) (snap : GroupPushRecovery.Snapshot)
    (slots : List MemberSlot) (l : ProjectLedger)
    (hCons : ConsistentState ⟨if isJoint then .jointReview (.delivery (.transfer gs snap)) else .singleBatch (.transfer gs snap), slots, l⟩)
    (hHolders : ∀ sl ∈ slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hExec : ∀ i sl, slots[i]? = some sl → sl.goal = .deliver →
      SlotExecAuthorized (if isJoint then .jointReview (.delivery (.transfer gs snap)) else .singleBatch (.transfer gs snap)) i sl oracle)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    let core0 : FlowCore := if isJoint then .jointReview (.delivery (.transfer gs snap)) else .singleBatch (.transfer gs snap)
    ∃ t : UnifiedState,
      WorkflowProgress.Path RecordedStep ⟨core0, slots, l⟩ t ∧
      cardOutcomes t = some (slots.map expectedTerminalOfSlot) := by
  have hReach : GroupPushRecovery.Reachable snap := by cases isJoint <;> exact hCons.coherent.2
  obtain ⟨ops, _, hOps, hReady⟩ := GroupPushRecovery.transfer_can_confirm hReach
  have p1 := lift_nonTerminal_path (isJoint := isJoint) (slots := slots) (l := l)
    ((transfer_nonTerminal_path gs ops hOps).append (.cons (.receipts hReady) (.nil _)))
  let ws := gs.map fun g => match g with | .deliver => some WorkflowRecords.Wrap.waiting | .cancel => none
  have hGoalsEq : slots.map MemberSlot.goal = gs := by cases isJoint <;> exact hCons.goalsMatch
  have hWsGoals : ws.map wrapGoalOf = gs := map_wrapGoalOf_init gs
  have hLenWs : ws.length = slots.length := by have := congrArg List.length hGoalsEq; simp [ws, ← this]
  obtain ⟨finSlots, l', pWrap, hFinGoals, hFinWith, hFinAll⟩ :=
    finish_wrap_suffix isJoint oracle [] ws [] slots l rfl hLenWs rfl (hGoalsEq.trans hWsGoals.symm)
      hCons.idsUnique (fun _ h => by cases h)
      (fun sl hsl hCan => by
        obtain ⟨i, hi⟩ := List.mem_iff_getElem?.mp hsl
        have hGi : gs[i]? = some .cancel := by
          have hm := congrArg (fun xs => xs[i]?) hGoalsEq; rw [List.getElem?_map, hi, Option.map_some, hCan] at hm; exact hm.symm
        exact ((hCons.cancelSync i sl hi).2 hCan).mp (by cases isJoint <;> simp [memberColOfCore, memberColOfBoard, hGi]))
      (fun i sl hi hDeliv => by
        have hGi : gs[i]? = some .deliver := by
          have hm := congrArg (fun xs => xs[i]?) hGoalsEq; rw [List.getElem?_map, hi, Option.map_some, hDeliv] at hm; exact hm.symm
        have hWsi : ws[i]? = some (some .waiting) := by simp [ws, List.getElem?_map, hGi]
        have hColI : memberColOfCore (if isJoint then .jointReview (.delivery (.transfer gs snap)) else .singleBatch (.transfer gs snap)) i = some .review := by
          cases isJoint <;> simp [memberColOfCore, memberColOfBoard, hGi]
        have hDoneFalse : sl.doneCommitted = false := Bool.eq_false_iff.mpr fun hd => by have := ((hCons.doneSync i sl hi).1).mp hd; rw [hColI] at this; cases this
        exact ⟨hHolders sl (List.mem_of_getElem? hi) hDeliv, by simp [hWsi, hDoneFalse],
          by rintro (h | h) <;> simp [hWsi] at h,
          by have hEx := hExec i sl hi hDeliv; simp only [BoardExecAuthorized, hWsi]; cases isJoint <;> exact hEx,
          by rw [hCons.slotCol i sl hi, hColI, hWsi]; rfl⟩)
      hCons.cardValid hSeqRoom hNextRoom
  refine ⟨⟨_, finSlots, l'⟩, p1.append pWrap, ?_⟩
  rw [cardOutcomes_of_done_wrap _ ws finSlots l' (by cases isJoint <;> simp) (hFinGoals.trans (hGoalsEq.trans hWsGoals.symm)) hFinAll,
    map_expectedTerminal_eq hFinGoals hFinWith]

theorem finish_replacement_from_consistent
    (isJoint : Bool) (oracle : ExecAuthOracle)
    (c doneA doneB : Bool) (slots : List MemberSlot) (l : ProjectLedger)
    (hCons : ConsistentState ⟨if isJoint then .jointReview (.delivery (.replacement c doneA doneB)) else .singleBatch (.replacement c doneA doneB), slots, l⟩)
    (hHolders : ∀ sl ∈ slots, sl.goal = .deliver → sl.holderClaimed = true)
    (hExec : ∀ i sl, slots[i]? = some sl → sl.goal = .deliver →
      SlotExecAuthorized (if isJoint then .jointReview (.delivery (.replacement c doneA doneB)) else .singleBatch (.replacement c doneA doneB)) i sl oracle)
    (hSeqRoom : l.seq + (slots.map fun sl => sl.reviewDisps.length).sum < uint64Limit)
    (hNextRoom : ∀ sl ∈ slots, (cardOrInit l sl.taskID).next + sl.reviewDisps.length < uint64Limit) :
    let core0 : FlowCore := if isJoint then .jointReview (.delivery (.replacement c doneA doneB)) else .singleBatch (.replacement c doneA doneB)
    ∃ t : UnifiedState,
      WorkflowProgress.Path RecordedStep ⟨core0, slots, l⟩ t ∧
      cardOutcomes t = some (slots.map expectedTerminalOfSlot) := by
  have hGoalsEq : slots.map MemberSlot.goal = [.deliver, .deliver, .cancel] := by cases isJoint <;> exact hCons.goalsMatch
  rcases slots with _ | ⟨s0, _ | ⟨s1, _ | ⟨s2, _ | _⟩⟩⟩ <;> try (simp at hGoalsEq)
  rcases hGoalsEq with ⟨hg0, hg1, hg2⟩
  have hUnique := hCons.idsUnique
  simp only [List.map_cons, List.map_nil, List.nodup_cons, List.mem_cons, List.not_mem_nil, or_false, not_or] at hUnique
  have h01 : s1.taskID ≠ s0.taskID := Ne.symm hUnique.1.1
  let mkCore (a b : Bool) : FlowCore :=
    if isJoint then .jointReview (.delivery (.replacement c a b)) else .singleBatch (.replacement c a b)
  have hCoreEq (a b : Bool) : mkCore a b = .singleBatch (.replacement c a b) ∨
      mkCore a b = .jointReview (.delivery (.replacement c a b)) := by cases isJoint <;> simp [mkCore]
  have hWB (a b a' b' : Bool) : withBoard (mkCore a b) (.replacement c a' b') = mkCore a' b' := by cases isJoint <;> rfl
  have hOk (r : Bool) : GroupDeliveryHandoff.memberCompleted c r = true := by cases c <;> cases r <;> decide +kernel
  have hConf : GroupDeliveryHandoff.inFlightConfirmation c = true := by cases c <;> decide +kernel
  have hNoGr0 : s0.wrapUpGrantActive = false := by have h := hCons.execSync 0 s0 rfl; cases isJoint <;> exact h.2
  have hNoGr1 : s1.wrapUpGrantActive = false := by have h := hCons.execSync 1 s1 rfl; cases isJoint <;> exact h.2
  have hStepA : ∃ s0' l1, s0'.goal = .deliver ∧ s0'.doneCommitted = true ∧ s0'.withdrawalAuth = s0.withdrawalAuth ∧
      WorkflowProgress.Path RecordedStep ⟨mkCore doneA doneB, [s0, s1, s2], l⟩ ⟨mkCore true doneB, [s0', s1, s2], l1⟩ ∧
      l1.seq ≤ l.seq + s0.reviewDisps.length ∧ l1.boardCards s1.taskID = l.boardCards s1.taskID ∧ l1.cards s1.taskID = l.cards s1.taskID := by
    cases doneA with
    | true => exact ⟨s0, l, hg0, ((hCons.doneSync 0 s0 rfl).1).mpr (by cases isJoint <;> rfl), rfl, .nil _, by omega, rfl, rfl⟩
    | false =>
      have hCol0 : memberColOfCore (mkCore false doneB) 0 = some .review := by cases isJoint <;> rfl
      have hNotDone0 : s0.doneCommitted = false := Bool.eq_false_iff.mpr fun h => by have := ((hCons.doneSync 0 s0 rfl).1).mp h; rw [hCol0] at this; cases this
      have hDp0 : execDpOf (mkCore false doneB) 0 s0 = ⟨0, 0, false, 0, 0, false, false, false, false, false⟩ := by cases isJoint <;> rfl
      obtain ⟨cf0, hCf0Eq, hCf0Card, hCf0Ex⟩ : ∃ cf0, s0.execAuth = some cf0 ∧ cf0.taskID = s0.taskID ∧
          requireExecAuthor (execDpOf (mkCore false doneB) 0 s0) cf0.auth cf0.hasReceipt cf0.beforeDeadline := by
        have hEx0 := hExec 0 s0 rfl hg0; rw [hDp0]; cases isJoint <;> simpa [SlotExecAuthorized, BoardExecAuthorized] using hEx0
      obtain ⟨lRec, pRec, hHasRec, hSeqR, _, hBCR, hOtherC, hTIdR, hNextR⟩ :=
        ensure_recorded_in_active_col (mkCore false doneB) [] [s1, s2] s0 l cf0 hg0 (hHolders s0 (by simp) hg0)
          hNotDone0 (by simp [hDp0, hNoGr0]) hCf0Eq hCf0Card hCf0Ex (Or.inr hCol0) (hCons.slotCol 0 s0 rfl) (hCons.cardValid s0 (by simp))
      have h0 := hCons.cardValid s0 (by simp)
      obtain ⟨lStage, hStage, hSeqS, _, hBCS, hOtherCS, _, _, _, hRecS⟩ :=
        stageDone_succeeds_when_recorded lRec s0 hHasRec ⟨hTIdR, hNextR ▸ h0.2.1, hNextR ▸ h0.2.2⟩
          (by rw [hSeqR]; simp at hSeqRoom; omega) (by rw [hNextR]; exact hNextRoom s0 (by simp))
      have hDone0 : RecordedStep ⟨mkCore false doneB, [s0, s1, s2], lRec⟩
          ⟨mkCore true doneB, [{ s0 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s1, s2],
            { lStage with boardCards := updateMap lStage.boardCards s0.taskID (some .done) }⟩ :=
        ⟨.completeRepl0, (fun h => by refine complete_preserves (h := h) [] [s1, s2] s0 _ ?_ rfl ?_ hRecS hOtherCS <;> rfl), by
          simpa [hWB] using LabeledStep.completeReplacement0 (hCoreEq false doneB) hg0 (hHolders s0 (by simp) hg0) hNotDone0 (hOk true) hStage⟩
      exact ⟨{ s0 with doneCommitted := true, execBound := false, wrapUpGrantActive := false },
        { lStage with boardCards := updateMap lStage.boardCards s0.taskID (some .done) },
        hg0, rfl, rfl, pRec.append (.cons hDone0 (.nil _)), by dsimp only; omega,
        by simp [updateMap, h01, hBCS, hBCR], by rw [hOtherCS s1.taskID h01, hOtherC s1.taskID h01]⟩
  obtain ⟨s0', l1, hg0', hd0', hw0', pA, hSeq1, hBC1, hC1⟩ := hStepA
  have hStepB : ∃ s1' l2, s1'.goal = .deliver ∧ s1'.doneCommitted = true ∧ s1'.withdrawalAuth = s1.withdrawalAuth ∧
      WorkflowProgress.Path RecordedStep ⟨mkCore true doneB, [s0', s1, s2], l1⟩ ⟨mkCore true true, [s0', s1', s2], l2⟩ := by
    cases doneB with
    | true => exact ⟨s1, l1, hg1, ((hCons.doneSync 1 s1 rfl).1).mpr (by cases isJoint <;> rfl), rfl, .nil _⟩
    | false =>
      have hCol1 : memberColOfCore (mkCore true false) 1 = some .review := by cases isJoint <;> rfl
      have hNotDone1 : s1.doneCommitted = false := Bool.eq_false_iff.mpr fun h => by
        have := ((hCons.doneSync 1 s1 rfl).1).mp h; have hc1 : memberColOfCore (mkCore doneA false) 1 = some .review := by cases isJoint <;> rfl
        rw [hc1] at this; cases this
      have hBC1Eq : l1.boardCards s1.taskID = memberColOfCore (mkCore true false) 1 := by rw [hBC1, hCons.slotCol 1 s1 rfl]; cases isJoint <;> rfl
      have hCV1 : (cardOrInit l1 s1.taskID).taskID = s1.taskID ∧ 0 < (cardOrInit l1 s1.taskID).next ∧ (cardOrInit l1 s1.taskID).next < uint64Limit := by
        simpa [cardOrInit, hC1] using hCons.cardValid s1 (by simp)
      have hDp1 : execDpOf (mkCore true false) 1 s1 = ⟨0, 0, false, 0, 0, false, false, false, false, false⟩ := by cases isJoint <;> rfl
      obtain ⟨cf1, hCf1Eq, hCf1Card, hCf1Ex⟩ : ∃ cf1, s1.execAuth = some cf1 ∧ cf1.taskID = s1.taskID ∧
          requireExecAuthor (execDpOf (mkCore true false) 1 s1) cf1.auth cf1.hasReceipt cf1.beforeDeadline := by
        have hEx1 := hExec 1 s1 rfl hg1; rw [hDp1]; cases isJoint <;> simpa [SlotExecAuthorized, BoardExecAuthorized] using hEx1
      obtain ⟨lRec, pRec, hHasRec, hSeqR, _, _, _, hTIdR, hNextR⟩ :=
        ensure_recorded_in_active_col (mkCore true false) [s0'] [s2] s1 l1 cf1 hg1 (hHolders s1 (by simp) hg1)
          hNotDone1 (by simp [hDp1, hNoGr1]) hCf1Eq hCf1Card hCf1Ex (Or.inr hCol1) hBC1Eq hCV1
      obtain ⟨lStage, hStage, _, _, _, hOtherCS, _, _, _, hRecS⟩ :=
        stageDone_succeeds_when_recorded lRec s1 hHasRec ⟨hTIdR, hNextR ▸ hCV1.2.1, hNextR ▸ hCV1.2.2⟩
          (by rw [hSeqR]; simp at hSeqRoom; omega) (by rw [hNextR]; simpa [cardOrInit, hC1] using hNextRoom s1 (by simp))
      have hDone1 : RecordedStep ⟨mkCore true false, [s0', s1, s2], lRec⟩
          ⟨mkCore true true, [s0', { s1 with doneCommitted := true, execBound := false, wrapUpGrantActive := false }, s2],
            { lStage with boardCards := updateMap lStage.boardCards s1.taskID (some .done) }⟩ :=
        ⟨.completeRepl1, (fun h => by refine complete_preserves (h := h) [s0'] [s2] s1 _ ?_ rfl ?_ hRecS hOtherCS <;> rfl), by
          simpa [hWB] using LabeledStep.completeReplacement1 (hCoreEq true false) hg1 (hHolders s1 (by simp) hg1) hNotDone1 (hOk false) hStage⟩
      exact ⟨{ s1 with doneCommitted := true, execBound := false, wrapUpGrantActive := false },
        { lStage with boardCards := updateMap lStage.boardCards s1.taskID (some .done) },
        hg1, rfl, rfl, pRec.append (.cons hDone1 (.nil _))⟩
  obtain ⟨s1', l2, hg1', hd1', hw1', pB⟩ := hStepB
  obtain ⟨ac2, auth2, hac2, hauth2, hnb2, hrefeq2, _⟩ := ((hCons.cancelSync 2 s2 rfl).2 hg2).mp (by cases isJoint <;> rfl)
  have hRecEq2 : ac2.record = WorkflowRecords.authorized := by
    rcases ac2 with ⟨⟨v, hv⟩, dr⟩; rcases WorkflowRecords.authorized with ⟨v0, hv0⟩; cases hv; cases hv0; rfl
  have hRAuth : WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true := by decide
  have hOutCore : (mkCore true true).outcomes = some WorkflowProgress.handoffRoster := by
    cases isJoint <;> simp [mkCore, FlowCore.outcomes, WorkflowProgress.outcomes, JointReviewProgress.outcomes, hConf, hRAuth]
  exact ⟨⟨mkCore true true, [s0', s1', s2], l2⟩, pA.append pB, by
    unfold cardOutcomes
    simp [hOutCore, hg0, hg1, hg0', hg1', hg2, hd0', hd1', hac2, hauth2, hnb2, hrefeq2, hRAuth, hRecEq2,
      WorkflowProgress.handoffRoster, expectedTerminalOfSlot]⟩

end KanderFormal.Proofs.ResidualProgressWrap

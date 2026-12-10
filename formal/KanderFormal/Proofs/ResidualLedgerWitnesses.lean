import KanderFormal.Proofs.ResidualLedgerModel

/-!
Concrete multi-card witnesses and negative controls for `ResidualLedgerModel`:
- Cross-card `duplicate` stale-reference atomic refusal, recovery with fresh
  authorized replacement, and idempotent repeat acceptance
  (`cross_card_stale_duplicate_refuses_then_recovers`);
- Deleted target-card `covered` stale-reference atomic refusal and leader
  recovery (`deleted_target_card_refuses_then_recovers`);
- End-to-end `review-deferred` contrast between `ListResiduals` and
  `AcceptResidualProposals` (`list_vs_accept_review_deferred_model`);
- Negative control showing that omitting `validateTriageInput` during acceptance
  commits a stale superseded `duplicate` reference
  (`neg_control_accept_without_revalidate_commits_stale_ref`).
-/
namespace KanderFormal.Proofs.ResidualLedgerWitnesses

open KanderFormal ResidualLedger ResidualEffective ResidualLedgerModel

private def cardATask : String := "20261209-card-a-task"
private def cardBTask : String := "20261209-card-b-task"
private def cardCTask : String := "20261209-card-c-task"

private def testRefTaskOf (ref : String) : String :=
  if hasPrefix ref cardATask then cardATask
  else if hasPrefix ref cardBTask then cardBTask
  else if hasPrefix ref cardCTask then cardCTask
  else ""

private def testLabelValid (ref : String) : Bool := ref == "device-run"

private theorem eq_some_getD {α : Type} {o : Option α} {d : α} (h : o.isSome = true) :
    o = some (o.getD d) := by
  cases o with
  | none => cases h
  | some _ => rfl

/-! ## Scenario 1: cross-card `duplicate` stale reference -> atomic refusal -> recovery -> idempotent repeat -/

private def dupBoard : String → Option BoardCol := fun t =>
  if t == cardATask || t == cardBTask then some .working else none

private def dupS0 : ProjectLedger :=
  ⟨some "2026-12-09 10:00", 0, dupBoard, fun _ => none, []⟩

private def dupItemA1 : LedgerItem := ⟨makeItemID cardATask 1, cardATask, "g", .record, 0, false, 1⟩
private def dupItemA2 : LedgerItem := ⟨makeItemID cardATask 2, cardATask, "g", .record, 1, false, 2⟩
private def dupItemB1 : LedgerItem := ⟨makeItemID cardBTask 1, cardBTask, "g", .record, 0, false, 3⟩
private def dupCA1 : CardLedger := ⟨cardATask, 3, true, [dupItemA1, dupItemA2], []⟩
private def dupS1 : ProjectLedger := { dupS0 with seq := 2, cards := updateMap dupS0.cards cardATask (some dupCA1), taskIndex := [cardATask] }
private def dupCB1 : CardLedger := ⟨cardBTask, 2, true, [dupItemB1], []⟩
private def dupS2 : ProjectLedger := { dupS1 with seq := 3, cards := updateMap dupS1.cards cardBTask (some dupCB1), taskIndex := [cardATask, cardBTask] }
private def dupRec3a : LedgerTriage := ⟨"rec-4", makeItemID cardATask 1, 5, makeItemID cardBTask 1, "", "triage-agent", 1, "", none, 4⟩
private def dupRec3b : LedgerTriage := ⟨"rec-5", makeItemID cardATask 2, 2, "device-run", "", "triage-agent", 1, "", none, 5⟩
private def dupS3a : ProjectLedger := { dupS2 with seq := 4, cards := updateMap dupS2.cards cardATask (some { dupCA1 with triage := [dupRec3a] }) }
private def dupS3 : ProjectLedger := { dupS3a with seq := 5, cards := updateMap dupS3a.cards cardATask (some { dupCA1 with triage := [dupRec3a, dupRec3b] }) }
private def dupCB2 : CardLedger := { dupCB1 with items := [{ dupItemB1 with superseded := true }] }
private def dupS4 : ProjectLedger := { dupS3 with cards := updateMap dupS3.cards cardBTask (some dupCB2) }
private def dupRec5 : LedgerTriage := ⟨"rec-6", makeItemID cardATask 1, 3, "", "superseded on B", "triage-agent", 1, "", none, 6⟩
private def dupS5 : ProjectLedger := { dupS4 with seq := 6, cards := updateMap dupS4.cards cardATask (some { dupCA1 with triage := [dupRec3a, dupRec3b, dupRec5] }) }
private def dupRec6a : LedgerTriage := ⟨"rec-7", makeItemID cardATask 1, 3, "", "superseded on B", "human-user", 2, "", some "rec-6", 7⟩
private def dupRec6b : LedgerTriage := ⟨"rec-8", makeItemID cardATask 2, 2, "device-run", "", "human-user", 2, "", some "rec-5", 8⟩
private def dupS6a : ProjectLedger := { dupS5 with seq := 7, cards := updateMap dupS5.cards cardATask (some { dupCA1 with triage := [dupRec3a, dupRec3b, dupRec5, dupRec6a] }) }
private def dupS6 : ProjectLedger := { dupS6a with seq := 8, cards := updateMap dupS6a.cards cardATask (some { dupCA1 with triage := [dupRec3a, dupRec3b, dupRec5, dupRec6a, dupRec6b] }) }

private theorem dup_step1 :
    recordResidualsStep dupS0 cardATask "g" false false [0, 1] = some (dupS1, [dupItemA1, dupItemA2]) := rfl
private theorem dup_step2 :
    recordResidualsStep dupS1 cardBTask "g" false false [0] = some (dupS2, [dupItemB1]) := rfl
private theorem dup_step3 :
    triageBatchStep dupS2 1 "triage-agent" "" true false false
      [⟨cardATask, makeItemID cardATask 1, 5, cardBTask, makeItemID cardBTask 1, "", false⟩,
       ⟨cardATask, makeItemID cardATask 2, 2, "", "device-run", "", true⟩] = some (dupS3, [dupRec3a, dupRec3b]) := rfl
private theorem dup_step4 :
    recordResidualsStep dupS3 cardBTask "g" false true [] = some (dupS4, []) := rfl
private theorem dup_stepRef :
    acceptProposalsStep dupS4 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = none := rfl
private theorem dup_step5 :
    triageBatchStep dupS4 1 "triage-agent" "" true false false
      [⟨cardATask, makeItemID cardATask 1, 3, "", "", "superseded on B", false⟩] = some (dupS5, [dupRec5]) := rfl
private theorem dup_step6 :
    acceptProposalsStep dupS5 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = some (dupS6, [dupRec6a, dupRec6b]) := rfl
private theorem dup_step7 :
    acceptProposalsStep dupS6 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = some (dupS6, []) := rfl

/-- Cross-card `duplicate` stale-reference refusal (atomic zero writes) and
recovery via fresh authorized replacement + idempotent repeat acceptance. -/
theorem cross_card_stale_duplicate_refuses_then_recovers :
    ∃ s1 s2 s3 s4 s5 s6 s7 r1 r2 r3 r5 r6 r7,
      recordResidualsStep dupS0 cardATask "g" false false [0, 1] = some (s1, r1) ∧
      recordResidualsStep s1 cardBTask "g" false false [0] = some (s2, r2) ∧
      triageBatchStep s2 1 "triage-agent" "" true false false
        [⟨cardATask, makeItemID cardATask 1, 5, cardBTask, makeItemID cardBTask 1, "", false⟩,
         ⟨cardATask, makeItemID cardATask 2, 2, "", "device-run", "", true⟩] = some (s3, r3) ∧
      recordResidualsStep s3 cardBTask "g" false true [] = some (s4, []) ∧
      acceptProposalsStep s4 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = none ∧
      triageBatchStep s4 1 "triage-agent" "" true false false
        [⟨cardATask, makeItemID cardATask 1, 3, "", "", "superseded on B", false⟩] = some (s5, r5) ∧
      acceptProposalsStep s5 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = some (s6, r6) ∧
      r6.length = 2 ∧
      (s6.cards cardATask).map (fun c => itemEffectiveState c (makeItemID cardATask 1)) = some 3 ∧
      (s6.cards cardATask).map (fun c => itemEffectiveState c (makeItemID cardATask 2)) = some 2 ∧
      acceptProposalsStep s6 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = some (s7, r7) ∧
      r7 = [] ∧ s7.seq = s6.seq :=
  ⟨dupS1, dupS2, dupS3, dupS4, dupS5, dupS6, dupS6,
   [dupItemA1, dupItemA2], [dupItemB1], [dupRec3a, dupRec3b], [dupRec5], [dupRec6a, dupRec6b], [],
   dup_step1, dup_step2, dup_step3, dup_step4, dup_stepRef, dup_step5, dup_step6,
   rfl, rfl, rfl, dup_step7, rfl, rfl⟩

/-! ## Scenario 2: deleted target card -> atomic refusal -> leader recovery -/

private def delBoard : String → Option BoardCol := fun t =>
  if t == cardATask || t == cardCTask then some .working else none

private def delS0 : ProjectLedger :=
  ⟨some "2026-12-09 10:00", 0, delBoard, fun _ => none, []⟩

private def delS1 : ProjectLedger := { delS0 with seq := 2, cards := updateMap delS0.cards cardATask (some dupCA1), taskIndex := [cardATask] }
private def delRec2a : LedgerTriage := ⟨"rec-3", makeItemID cardATask 1, 1, cardCTask, "", "triage-agent", 1, "", none, 3⟩
private def delRec2b : LedgerTriage := ⟨"rec-4", makeItemID cardATask 2, 2, "device-run", "", "triage-agent", 1, "", none, 4⟩
private def delS2a : ProjectLedger := { delS1 with seq := 3, cards := updateMap delS1.cards cardATask (some { dupCA1 with triage := [delRec2a] }) }
private def delS2 : ProjectLedger := { delS2a with seq := 4, cards := updateMap delS2a.cards cardATask (some { dupCA1 with triage := [delRec2a, delRec2b] }) }
private def delSDeleted : ProjectLedger := { delS2 with boardCards := updateMap delS2.boardCards cardCTask none }
private def delRec4 : LedgerTriage := ⟨"rec-5", makeItemID cardATask 1, 1, cardATask, "", "triage-agent", 1, "", none, 5⟩
private def delS4 : ProjectLedger := { delSDeleted with seq := 5, cards := updateMap delSDeleted.cards cardATask (some { dupCA1 with triage := [delRec2a, delRec2b, delRec4] }) }
private def delRec5a : LedgerTriage := ⟨"rec-6", makeItemID cardATask 1, 1, cardATask, "", "leader", 3, "user 2026-12-10: accept", some "rec-5", 6⟩
private def delRec5b : LedgerTriage := ⟨"rec-7", makeItemID cardATask 2, 2, "device-run", "", "leader", 3, "user 2026-12-10: accept", some "rec-4", 7⟩
private def delS5a : ProjectLedger := { delS4 with seq := 6, cards := updateMap delS4.cards cardATask (some { dupCA1 with triage := [delRec2a, delRec2b, delRec4, delRec5a] }) }
private def delS5 : ProjectLedger := { delS5a with seq := 7, cards := updateMap delS5a.cards cardATask (some { dupCA1 with triage := [delRec2a, delRec2b, delRec4, delRec5a, delRec5b] }) }

private theorem del_step1 :
    recordResidualsStep delS0 cardATask "g" false false [0, 1] = some (delS1, [dupItemA1, dupItemA2]) := rfl
private theorem del_step2 :
    triageBatchStep delS1 1 "triage-agent" "" true false false
      [⟨cardATask, makeItemID cardATask 1, 1, "", cardCTask, "", false⟩,
       ⟨cardATask, makeItemID cardATask 2, 2, "", "device-run", "", true⟩] = some (delS2, [delRec2a, delRec2b]) := rfl
private theorem del_stepRef :
    acceptProposalsStep delSDeleted 3 "leader" "user 2026-12-10: accept" true true true [] none testRefTaskOf testLabelValid = none := rfl
private theorem del_step4 :
    triageBatchStep delSDeleted 1 "triage-agent" "" true false false
      [⟨cardATask, makeItemID cardATask 1, 1, "", cardATask, "", false⟩] = some (delS4, [delRec4]) := rfl
private theorem del_step5 :
    acceptProposalsStep delS4 3 "leader" "user 2026-12-10: accept" true true true [] none testRefTaskOf testLabelValid = some (delS5, [delRec5a, delRec5b]) := rfl

/-- Target-card deletion invalidates a previously valid `covered` proposal,
refusing `acceptProposalsStep` atomically across all items, until a fresh
authorized replacement restores validity. -/
theorem deleted_target_card_refuses_then_recovers :
    ∃ s1 s2 s4 s5 r1 r2 r4 r5,
      recordResidualsStep delS0 cardATask "g" false false [0, 1] = some (s1, r1) ∧
      triageBatchStep s1 1 "triage-agent" "" true false false
        [⟨cardATask, makeItemID cardATask 1, 1, "", cardCTask, "", false⟩,
         ⟨cardATask, makeItemID cardATask 2, 2, "", "device-run", "", true⟩] = some (s2, r2) ∧
      let sDeleted : ProjectLedger := { s2 with boardCards := updateMap s2.boardCards cardCTask none }
      acceptProposalsStep sDeleted 3 "leader" "user 2026-12-10: accept" true true true [] none testRefTaskOf testLabelValid = none ∧
      triageBatchStep sDeleted 1 "triage-agent" "" true false false
        [⟨cardATask, makeItemID cardATask 1, 1, "", cardATask, "", false⟩] = some (s4, r4) ∧
      acceptProposalsStep s4 3 "leader" "user 2026-12-10: accept" true true true [] none testRefTaskOf testLabelValid = some (s5, r5) ∧
      r5.length = 2 ∧
      (s5.cards cardATask).map (fun c => itemEffectiveState c (makeItemID cardATask 1)) = some 1 ∧
      (s5.cards cardATask).map (fun c => itemEffectiveState c (makeItemID cardATask 2)) = some 2 :=
  ⟨delS1, delS2, delS4, delS5, [dupItemA1, dupItemA2], [delRec2a, delRec2b], [delRec4], [delRec5a, delRec5b],
   del_step1, del_step2, del_stepRef, del_step4, del_step5, rfl, rfl, rfl⟩

/-! ## Scenario 3: `review-deferred` contrast between `ListResiduals` and `AcceptResidualProposals` -/

theorem list_vs_accept_review_deferred_model :
    let item : LedgerItem := ⟨makeItemID cardATask 1, cardATask, "g", .review "r1" "PM-02", 6, false, 1⟩
    let prop : LedgerTriage := ⟨"rec-2", makeItemID cardATask 1, 3, "", "later", "triage-agent", 1, "", none, 2⟩
    let card : CardLedger := ⟨cardATask, 2, true, [item], [prop]⟩
    let s : ProjectLedger := ⟨some "2026-12-09 10:00", 2, fun _ => some .done,
      updateMap (fun _ => none) cardATask (some card), [cardATask]⟩
    listResidualsView s 0 0 none none [] false = [] ∧
    listResidualsView s 0 0 none none [] true = [item] ∧
    listResidualsView s 0 0 none none [6] false = [item] ∧
    (∃ s' recs,
      acceptProposalsStep s 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = some (s', recs) ∧
      recs.length = 1 ∧
      (s'.cards cardATask).map (fun c => itemEffectiveState c (makeItemID cardATask 1)) = some 3) := by
  let item : LedgerItem := ⟨makeItemID cardATask 1, cardATask, "g", .review "r1" "PM-02", 6, false, 1⟩
  let prop : LedgerTriage := ⟨"rec-2", makeItemID cardATask 1, 3, "", "later", "triage-agent", 1, "", none, 2⟩
  let card : CardLedger := ⟨cardATask, 2, true, [item], [prop]⟩
  let s : ProjectLedger := ⟨some "2026-12-09 10:00", 2, fun _ => some .done,
    updateMap (fun _ => none) cardATask (some card), [cardATask]⟩
  let o := acceptProposalsStep s 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid
  have hs : o.isSome = true := by decide
  let p := o.getD (s, [])
  have hCheck : p.2.length = 1 ∧
      (p.1.cards cardATask).map (fun c => itemEffectiveState c (makeItemID cardATask 1)) = some 3 := by decide
  exact ⟨by decide, by decide, by decide, p.1, p.2, eq_some_getD hs, hCheck.1, hCheck.2⟩

/-! ## Scenario 4: negative control omitting stale-reference revalidation during acceptance -/

def acceptProposalsMutatedSkipRevalidate (s : ProjectLedger) (authorKind : Nat)
    (author decision : String) (ap dv dnb : Bool)
    (refTaskOf : String → String) (labelValid : String → Bool) :
    Option (ProjectLedger × List LedgerTriage) :=
  let aRes := ResidualLedger.runEvent 0 "admitTriageAuthor"
    [boolV true, enumV authorKind, boolV ap, boolV dv, boolV dnb]
  if ResidualLedger.rejectionOf aRes.1 != some 0 then none
  else
    let cands := selectAcceptCandidates s [] none refTaskOf labelValid
    if !(counterRoomSteps s.seq cands.length) then none
    else some (applyTriageList authorKind author decision s cands)

theorem neg_control_accept_without_revalidate_commits_stale_ref :
    let itemA : LedgerItem := ⟨makeItemID cardATask 1, cardATask, "g", .record, 0, false, 1⟩
    let itemB : LedgerItem := ⟨makeItemID cardBTask 1, cardBTask, "g", .record, 0, true, 2⟩
    let propA : LedgerTriage := ⟨"rec-3", makeItemID cardATask 1, 5, makeItemID cardBTask 1, "", "agent", 1, "", none, 3⟩
    let cA : CardLedger := ⟨cardATask, 2, true, [itemA], [propA]⟩
    let cB : CardLedger := ⟨cardBTask, 2, true, [itemB], []⟩
    let s : ProjectLedger := ⟨some "2026-12-09 10:00", 3, dupBoard,
      updateMap (updateMap (fun _ => none) cardATask (some cA)) cardBTask (some cB),
      [cardATask, cardBTask]⟩
    acceptProposalsStep s 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid = none ∧
    (acceptProposalsMutatedSkipRevalidate s 2 "human-user" "" true false false testRefTaskOf testLabelValid).isSome = true := by
  let itemA : LedgerItem := ⟨makeItemID cardATask 1, cardATask, "g", .record, 0, false, 1⟩
  let itemB : LedgerItem := ⟨makeItemID cardBTask 1, cardBTask, "g", .record, 0, true, 2⟩
  let propA : LedgerTriage := ⟨"rec-3", makeItemID cardATask 1, 5, makeItemID cardBTask 1, "", "agent", 1, "", none, 3⟩
  let cA : CardLedger := ⟨cardATask, 2, true, [itemA], [propA]⟩
  let cB : CardLedger := ⟨cardBTask, 2, true, [itemB], []⟩
  let s : ProjectLedger := ⟨some "2026-12-09 10:00", 3, dupBoard,
    updateMap (updateMap (fun _ => none) cardATask (some cA)) cardBTask (some cB),
    [cardATask, cardBTask]⟩
  have hNone : (acceptProposalsStep s 2 "human-user" "" true false false [] none testRefTaskOf testLabelValid).isNone = true := by
    decide
  exact ⟨Option.isNone_iff_eq_none.mp hNone, by decide⟩

def audited : List Lean.Name := [
  ``cross_card_stale_duplicate_refuses_then_recovers,
  ``deleted_target_card_refuses_then_recovers,
  ``list_vs_accept_review_deferred_model,
  ``neg_control_accept_without_revalidate_commits_stale_ref
]

end KanderFormal.Proofs.ResidualLedgerWitnesses

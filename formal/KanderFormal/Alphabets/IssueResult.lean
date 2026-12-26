import KanderFormal.RegistryTypes
import KanderFormal.Proofs.IssueWorkAdmission
import KanderFormal.Proofs.IssueDecisionProgress
import KanderFormal.Proofs.IssueResult
import KanderFormal.Proofs.IssueResultDecision
import KanderFormal.Proofs.IssueResultSave

/-
The differential vector alphabets of the issue result machines. They live in
their own file so that the registry stays below the file size limit.
-/
namespace KanderFormal.Registry

def issueAssessmentEntries : List Entry := [
  { machine := Machines.IssueAssessment.machine, source := "KanderFormal/Machines/IssueAssessment.lean",
    vectors := { depth := 1, paramSets := [[]], natDomain := [] },
    theorems := [``Proofs.IssueDecisionProgress.blocker_forbids_append, ``Proofs.IssueDecisionProgress.already_closed_returns_original,
      ``Proofs.IssueDecisionProgress.repeat_no_returns_original, ``Proofs.IssueDecisionProgress.scan_current, ``Proofs.IssueDecisionProgress.changed_snapshot_refused,
      ``Proofs.IssueDecisionProgress.fresh_decision_appends, ``Proofs.IssueDecisionProgress.reconcile_status,
      ``Proofs.IssueDecisionProgress.consent_history_preserved, ``Proofs.IssueDecisionProgress.appended_effect,
      ``Proofs.IssueDecisionProgress.open_uncertain_stays, ``Proofs.IssueDecisionProgress.fresh_effect,
      ``Proofs.IssueDecisionProgress.observed_close_settles, ``Proofs.IssueDecisionProgress.reopened_excludes_old,
      ``Proofs.IssueAssessment.close_after_append, ``Proofs.IssueAssessment.current_observation,
      ``Proofs.IssueAssessment.work_admission, ``Proofs.IssueAssessment.service_work,
      ``Proofs.IssueAssessment.save_receipt, ``Proofs.IssueAssessment.launch_resume,
      ``Proofs.IssueAssessment.launch_replay, ``Proofs.IssueAssessment.stored_decision,
      ``Proofs.IssueAssessment.sibling_inclusion, ``Proofs.IssueAssessment.result_body,
      ``Proofs.IssueAssessment.fresh_consent,
      ``Proofs.IssueWorkAdmission.delivery_admits_issue_read, ``Proofs.IssueWorkAdmission.withdrawn_anchor_stops_read,
      ``Proofs.IssueAssessment.wellTyped, ``Proofs.IssueAssessment.comment_identity,
      ``Proofs.IssueAssessment.complete_card, ``Proofs.IssueAssessment.withdrawn_card,
      ``Proofs.IssueProviderObservation.saved_intent_reachable,
      ``Proofs.IssueProviderObservation.matches_iff, ``Proofs.IssueProviderObservation.visible_publication_finishes,
      ``Proofs.IssueProviderObservation.no_safe_retry_from_listing, ``Proofs.IssueProviderObservation.unseen_inspections_preserve] }]

/-- The issue result vector alphabet. Each event is tried with every fact holding and with one fact failing; the
statuses are `none` 0, `uncertain` 1, `published` 2, `equivalent` 3, `rejected` 4, and `other` 5; the scan classes are
`open` 0 and `returned` 4 (an event that needs the scan blocked is tried with `refusal` 2). The update and work
checks try the new status, the failures, and the decisions of the first counts. -/
def issueResultEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"read", [t, t, n 1]⟩, ⟨"read", [t, x, n 1]⟩, ⟨"read", [x, t, n 1]⟩, ⟨"read", [t, t, n 2]⟩,
    ⟨"read", [t, t, n 0]⟩,
    ⟨"reconcile", [t, n 1]⟩, ⟨"reconcile", [x, n 1]⟩, ⟨"reconcile", [t, n 0]⟩, ⟨"reassess", []⟩,
    ⟨"intent", [x, x, x, t, n 1, n 1, t]⟩, ⟨"intent", [t, t, x, t, n 2, n 1, t]⟩,
    ⟨"intent", [t, x, x, t, n 1, n 1, t]⟩, ⟨"intent", [x, x, t, t, n 1, n 1, t]⟩,
    ⟨"intent", [x, x, x, x, n 1, n 1, t]⟩, ⟨"intent", [x, x, x, t, n 0, n 1, t]⟩,
    ⟨"intent", [x, x, x, t, n 1, n 1, x]⟩,
    ⟨"equivalent", [x, x, t, n 1, n 1, n 1, t]⟩, ⟨"equivalent", [t, t, t, n 2, n 2, n 1, t]⟩,
    ⟨"equivalent", [x, x, x, n 1, n 1, n 1, t]⟩, ⟨"equivalent", [x, x, t, n 1, n 0, n 1, t]⟩,
    ⟨"publish", [t, n 1]⟩, ⟨"publish", [x, n 1]⟩, ⟨"publish", [t, n 0]⟩, ⟨"reject", [n 1]⟩, ⟨"reject", [n 0]⟩,
    ⟨"decide", [t, x, enumV 0, t]⟩, ⟨"decide", [x, x, enumV 0, t]⟩, ⟨"decide", [t, t, enumV 0, t]⟩,
    ⟨"decide", [t, x, enumV 1, t]⟩, ⟨"decide", [t, x, enumV 0, x]⟩,
    ⟨"keep", [t, t, enumV 0]⟩, ⟨"keep", [t, x, enumV 4]⟩, ⟨"keep", [t, x, enumV 0]⟩, ⟨"keep", [x, t, enumV 0]⟩,
    ⟨"failClose", [n 1]⟩, ⟨"failClose", [n 2]⟩, ⟨"failClose", [n 0]⟩, ⟨"otherIntent", []⟩, ⟨"otherSettle", []⟩,
    ⟨"update", [t, enumV 2, t, n 0, t, n 0]⟩, ⟨"update", [t, enumV 1, t, n 1, t, n 1]⟩,
    ⟨"update", [x, enumV 2, t, n 0, t, n 0]⟩, ⟨"update", [t, enumV 2, x, n 0, t, n 0]⟩,
    ⟨"update", [t, enumV 4, t, n 0, t, n 0]⟩, ⟨"update", [t, enumV 2, t, n 0, x, n 0]⟩,
    ⟨"work", [enumV 1, x, t, t, t]⟩, ⟨"work", [enumV 3, x, t, t, t]⟩, ⟨"work", [enumV 2, x, t, t, t]⟩,
    ⟨"work", [enumV 1, x, t, x, t]⟩, ⟨"work", [enumV 4, t, t, t, t]⟩, ⟨"work", [enumV 1, x, x, t, t]⟩,
    ⟨"idKeep", [t]⟩, ⟨"idKeep", [x]⟩,
    ⟨"valid", [enumV 1, t, x, t, x, x]⟩, ⟨"valid", [enumV 2, t, t, t, t, t]⟩, ⟨"valid", [enumV 2, t, x, t, x, x]⟩,
    ⟨"valid", [enumV 0, t, x, t, x, x]⟩, ⟨"valid", [enumV 1, t, x, t, t, x]⟩,
    ⟨"issueNeeded", [t, t]⟩, ⟨"issueNeeded", [t, x]⟩ ]

/-- The issue close decision vector alphabet. Statuses are `none` 0, `declined` 1, `uncertain` 2, `closed` 3,
`observed` 4, `superseded` 5, `rejected` 6, and `other` 7. Scan visits are `(decision, reconsider, newNo)`. -/
def decisionEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"appendNo", [n 1]⟩, ⟨"appendNo", [n 0]⟩, ⟨"appendYes", [n 1]⟩, ⟨"appendYes", [n 2]⟩, ⟨"closeDone", []⟩, ⟨"closeRejected", []⟩,
    ⟨"reconcile", [t, t]⟩, ⟨"reconcile", [t, x]⟩, ⟨"reconcile", [x, x]⟩, ⟨"reconcile", [x, t]⟩,
    ⟨"visit", [enumV 1, x, x]⟩, ⟨"visit", [enumV 1, x, t]⟩, ⟨"visit", [enumV 1, t, x]⟩,
    ⟨"visit", [enumV 2, x, x]⟩, ⟨"visit", [enumV 2, t, x]⟩, ⟨"visit", [enumV 3, x, x]⟩, ⟨"visit", [enumV 3, t, x]⟩,
    ⟨"visit", [enumV 4, x, x]⟩, ⟨"visit", [enumV 5, x, x]⟩, ⟨"visit", [enumV 6, x, x]⟩, ⟨"visit", [enumV 6, t, x]⟩,
    ⟨"visit", [enumV 0, x, x]⟩, ⟨"visit", [enumV 7, x, x]⟩,
    ⟨"settle", [enumV 2, t]⟩, ⟨"settle", [enumV 3, t]⟩, ⟨"settle", [enumV 1, t]⟩, ⟨"settle", [enumV 2, x]⟩,
    ⟨"settle", [enumV 6, t]⟩, ⟨"settle", [enumV 0, t]⟩,
    ⟨"valid", [t, enumV 2]⟩, ⟨"valid", [t, enumV 3]⟩, ⟨"valid", [t, enumV 6]⟩, ⟨"valid", [t, enumV 1]⟩,
    ⟨"valid", [x, enumV 1]⟩, ⟨"valid", [x, enumV 2]⟩, ⟨"valid", [t, enumV 0]⟩, ⟨"valid", [x, enumV 7]⟩ ]

/-- The issue result resource vector alphabet: reads, saves with every fact failing in turn, and the replay. -/
def issueSaveEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"read", [t]⟩, ⟨"read", [x]⟩,
    ⟨"save", [t, n 0, t, t, t]⟩, ⟨"save", [t, n 1, t, t, t]⟩, ⟨"save", [t, n 2, t, t, t]⟩, ⟨"save", [t, n 3, t, t, t]⟩,
    ⟨"save", [x, n 0, t, t, t]⟩, ⟨"save", [x, n 1, t, t, t]⟩, ⟨"save", [t, n 0, x, t, t]⟩, ⟨"save", [t, n 1, x, t, t]⟩,
    ⟨"save", [t, n 0, t, x, t]⟩, ⟨"save", [t, n 1, t, x, t]⟩, ⟨"save", [t, n 0, t, t, x]⟩, ⟨"save", [t, n 1, t, t, x]⟩,
    ⟨"replay", []⟩ ]

def issueResultEntries : List Entry := [
  { machine := Machines.IssueResult.issueResultMachine
    source := "KanderFormal/Machines/IssueResult.lean"
    vectors := { depth := 4, paramSets := [[("maxN", 2), ("maxId", 2)]], natDomain := [], events := issueResultEvents }
    theorems := [
      ``KanderFormal.Proofs.IssueResult.wellTyped,
      ``KanderFormal.Proofs.IssueResult.update_spec,
      ``KanderFormal.Proofs.IssueResult.update_append_only,
      ``KanderFormal.Proofs.IssueResult.update_published_frozen,
      ``KanderFormal.Proofs.IssueResult.update_uncertain_any,
      ``KanderFormal.Proofs.IssueResult.update_rejected_spec,
      ``KanderFormal.Proofs.IssueResult.update_refused_removed,
      ``KanderFormal.Proofs.IssueResult.update_refused_failures,
      ``KanderFormal.Proofs.IssueResult.update_refused_prefix,
      ``KanderFormal.Proofs.IssueResult.update_refused_decisions,
      ``KanderFormal.Proofs.IssueResult.update_refused_regress,
      ``KanderFormal.Proofs.IssueResult.update_refused_identity,
      ``KanderFormal.Proofs.IssueResult.work_spec,
      ``KanderFormal.Proofs.IssueResult.work_new_record,
      ``KanderFormal.Proofs.IssueResult.work_rejected_only,
      ``KanderFormal.Proofs.IssueResult.work_kept,
      ``KanderFormal.Proofs.IssueResult.work_refused_other_uncertain,
      ``KanderFormal.Proofs.IssueResult.work_refused_status,
      ``KanderFormal.Proofs.IssueResult.work_refused_work,
      ``KanderFormal.Proofs.IssueResult.idKeep_spec,
      ``KanderFormal.Proofs.IssueResult.idKeep_refused,
      ``KanderFormal.Proofs.IssueResult.valid_spec,
      ``KanderFormal.Proofs.IssueResult.valid_refused,
      ``KanderFormal.Proofs.IssueResult.issueNeeded_spec,
      ``KanderFormal.Proofs.IssueResult.apply_refused_uncertain,
      ``KanderFormal.Proofs.IssueResult.apply_refused_uncertain_record,
      ``KanderFormal.Proofs.IssueResult.reassess_spec,
      ``KanderFormal.Proofs.IssueResult.intent_spec,
      ``KanderFormal.Proofs.IssueResult.intent_result,
      ``KanderFormal.Proofs.IssueResult.intent_refused,
      ``KanderFormal.Proofs.IssueResult.equivalent_spec,
      ``KanderFormal.Proofs.IssueResult.equivalent_result,
      ``KanderFormal.Proofs.IssueResult.publish_spec,
      ``KanderFormal.Proofs.IssueResult.publish_result,
      ``KanderFormal.Proofs.IssueResult.reject_spec,
      ``KanderFormal.Proofs.IssueResult.reject_result,
      ``KanderFormal.Proofs.IssueResult.decide_spec,
      ``KanderFormal.Proofs.IssueResult.decide_result,
      ``KanderFormal.Proofs.IssueResult.decide_refused,
      ``KanderFormal.Proofs.IssueResult.keep_spec,
      ``KanderFormal.Proofs.IssueResult.keep_keeps,
      ``KanderFormal.Proofs.IssueResult.keep_decide_exclusive,
      ``KanderFormal.Proofs.IssueResult.failClose_spec,
      ``KanderFormal.Proofs.IssueResult.failClose_result,
      ``KanderFormal.Proofs.IssueResult.reconcile_spec,
      ``KanderFormal.Proofs.IssueResult.reconcile_result,
      ``KanderFormal.Proofs.IssueResult.reconcile_refused,
      ``KanderFormal.Proofs.IssueResult.read_spec,
      ``KanderFormal.Proofs.IssueResult.read_result,
      ``KanderFormal.Proofs.IssueResult.read_refused,
      ``KanderFormal.Proofs.IssueResult.status_flow,
      ``KanderFormal.Proofs.IssueResult.published_frozen,
      ``KanderFormal.Proofs.IssueResult.rejected_only_replaced,
      ``KanderFormal.Proofs.IssueResult.client_update_ok,
      ``KanderFormal.Proofs.IssueResult.client_work_ok,
      ``KanderFormal.Proofs.IssueResult.read_idKeep_ok,
      ``KanderFormal.Proofs.IssueResult.props_valid,
      ``KanderFormal.Proofs.IssueResult.props_issueNeeded,
      ``KanderFormal.Proofs.IssueResult.reachable_client_save,
      ``KanderFormal.Proofs.IssueResult.init,
      ``KanderFormal.Proofs.IssueResult.step_inv,
      ``KanderFormal.Proofs.IssueResult.reachable_inv,
      ``KanderFormal.Proofs.IssueResult.reachable_one_uncertain,
      ``KanderFormal.Proofs.IssueResult.reachable_uncertain_counted,
      ``KanderFormal.Proofs.IssueResult.reachable_issue_identity,
      ``KanderFormal.Proofs.IssueResult.reachable_comment,
      ``KanderFormal.Proofs.IssueResult.reachable_resolved_met,
      ``KanderFormal.Proofs.IssueResult.reachable_no_decision
    ] },
  { machine := Machines.IssueResultDecision.issueResultDecisionMachine
    source := "KanderFormal/Machines/IssueResultDecision.lean"
    vectors := { depth := 4, paramSets := [[("maxId", 2)]], natDomain := [], events := decisionEvents }
    theorems := [
      ``KanderFormal.Proofs.IssueResultDecision.wellTyped,
      ``KanderFormal.Proofs.IssueResultDecision.flow,
      ``KanderFormal.Proofs.IssueResultDecision.settled_frozen,
      ``KanderFormal.Proofs.IssueResultDecision.declined_only_new,
      ``KanderFormal.Proofs.IssueResultDecision.append_spec,
      ``KanderFormal.Proofs.IssueResultDecision.close_spec,
      ``KanderFormal.Proofs.IssueResultDecision.reconcile_spec,
      ``KanderFormal.Proofs.IssueResultDecision.reconcile_result,
      ``KanderFormal.Proofs.IssueResultDecision.reconcile_refused_settled,
      ``KanderFormal.Proofs.IssueResultDecision.settle_spec,
      ``KanderFormal.Proofs.IssueResultDecision.settle_keeps,
      ``KanderFormal.Proofs.IssueResultDecision.settle_identity_refused,
      ``KanderFormal.Proofs.IssueResultDecision.settle_settled_refused,
      ``KanderFormal.Proofs.IssueResultDecision.settle_absent_refused,
      ``KanderFormal.Proofs.IssueResultDecision.valid_spec,
      ``KanderFormal.Proofs.IssueResultDecision.valid_refused,
      ``KanderFormal.Proofs.IssueResultDecision.scanAcc_first,
      ``KanderFormal.Proofs.IssueResultDecision.scan_first_blocker,
      ``KanderFormal.Proofs.IssueResultDecision.scan_open_iff,
      ``KanderFormal.Proofs.IssueResultDecision.cls_uncertain,
      ``KanderFormal.Proofs.IssueResultDecision.cls_declined,
      ``KanderFormal.Proofs.IssueResultDecision.cls_consent,
      ``KanderFormal.Proofs.IssueResultDecision.cls_other,
      ``KanderFormal.Proofs.IssueResultDecision.did_kept,
      ``KanderFormal.Proofs.IssueResultDecision.client_settle_ok,
      ``KanderFormal.Proofs.IssueResultDecision.props_valid,
      ``KanderFormal.Proofs.IssueResultDecision.visitAll_enc,
      ``KanderFormal.Proofs.IssueResultDecision.init,
      ``KanderFormal.Proofs.IssueResultDecision.step_inv,
      ``KanderFormal.Proofs.IssueResultDecision.reachable_inv
    ] },
  { machine := Machines.IssueResultSave.issueResultSaveMachine
    source := "KanderFormal/Machines/IssueResultSave.lean"
    vectors := { depth := 5, paramSets := [[("maxRev", 3)]], natDomain := [], events := issueSaveEvents }
    theorems := [
      ``KanderFormal.Proofs.IssueResultSave.wellTyped,
      ``KanderFormal.Proofs.IssueResultSave.save_spec,
      ``KanderFormal.Proofs.IssueResultSave.save_result,
      ``KanderFormal.Proofs.IssueResultSave.save_refused,
      ``KanderFormal.Proofs.IssueResultSave.save_ceiling,
      ``KanderFormal.Proofs.IssueResultSave.replay_keeps,
      ``KanderFormal.Proofs.IssueResultSave.read_spec,
      ``KanderFormal.Proofs.IssueResultSave.read_refused,
      ``KanderFormal.Proofs.IssueResultSave.rev_step,
      ``KanderFormal.Proofs.IssueResultSave.init,
      ``KanderFormal.Proofs.IssueResultSave.step_inv,
      ``KanderFormal.Proofs.IssueResultSave.reachable_inv
    ] }
]

end KanderFormal.Registry

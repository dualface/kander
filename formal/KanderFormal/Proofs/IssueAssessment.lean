import KanderFormal.Machines.IssueAssessment
import KanderFormal.Typing

namespace KanderFormal.Proofs.IssueAssessment
open KanderFormal Machines.IssueAssessment

theorem wellTyped : machine.wellTyped = true := by decide

def accepts (name : String) (facts : List Bool) : Bool :=
  (run machine (fun _ => 0) [] ⟨name, facts.map boolV⟩).2

/-- The evidence is identical for the response to a write and for a later
inspection recovering that write. Missing any one observation is insufficient. -/
theorem comment_identity (positiveId author body : Bool) :
    accepts "comment" [positiveId, author, body] = (positiveId && author && body) := by
  cases positiveId <;> cases author <;> cases body <;> decide

theorem complete_card (done archived completed : Bool) :
    accepts "complete" [done, archived, completed] = (done || archived && completed) := by
  cases done <;> cases archived <;> cases completed <;> decide

theorem withdrawn_card (trash archived completed : Bool) :
    accepts "withdrawn" [trash, archived, completed] = (trash || archived && !completed) := by
  cases trash <;> cases archived <;> cases completed <;> decide

theorem close_after_append (consent uncertain : Bool) :
    accepts "closeAfterAppend" [consent, uncertain] = (consent && uncertain) := by
  cases consent <;> cases uncertain <;> decide

theorem current_observation (same : Bool) :
    accepts "currentObservation" [same] = same := by cases same <;> decide

theorem work_admission (found anchorMatch ready : Bool) :
    accepts "workAdmission" [found, anchorMatch, ready] = (found && anchorMatch && ready) := by
  cases found <;> cases anchorMatch <;> cases ready <;> decide

theorem service_work (hasCards anchorMatch hasDigest : Bool) :
    accepts "serviceWork" [hasCards, anchorMatch, hasDigest] = (hasCards && anchorMatch && hasDigest) := by
  cases hasCards <;> cases anchorMatch <;> cases hasDigest <;> decide

theorem save_receipt (schema sameInput : Bool) :
    accepts "saveReceipt" [schema, sameInput] = (schema && sameInput) := by
  cases schema <;> cases sameInput <;> decide

theorem launch_resume (fresh prepared sessionReady : Bool) :
    accepts "launchResume" [fresh, prepared, sessionReady] = (fresh || prepared || sessionReady) := by
  cases fresh <;> cases prepared <;> cases sessionReady <;> decide

theorem launch_replay (complete validOutcome : Bool) :
    accepts "launchReplay" [complete, validOutcome] = (complete && validOutcome) := by
  cases complete <;> cases validOutcome <;> decide

theorem stored_decision (stateVersion yes no reference : Bool) :
    accepts "storedDecision" [stateVersion, yes, no, reference] = (stateVersion && reference && (yes || no)) := by
  cases stateVersion <;> cases yes <;> cases no <;> cases reference <;> decide

theorem sibling_inclusion (knownSource anchorMatch alreadyIncluded : Bool) :
    accepts "siblingInclusion" [knownSource, anchorMatch, alreadyIncluded] =
      (knownSource && anchorMatch && !alreadyIncluded) := by
  cases knownSource <;> cases anchorMatch <;> cases alreadyIncluded <;> decide

theorem result_body (nonblank withinLimit validUtf8 sanitized redacted noPrivateText : Bool) :
    accepts "resultBody" [nonblank, withinLimit, validUtf8, sanitized, redacted, noPrivateText] =
      (nonblank && withinLimit && validUtf8 && sanitized && redacted && noPrivateText) := by
  cases nonblank <;> cases withinLimit <;> cases validUtf8 <;> cases sanitized <;> cases redacted <;>
    cases noPrivateText <;> decide

theorem fresh_consent (yes reusedPrior : Bool) :
    accepts "freshConsent" [yes, reusedPrior] = (!yes || !reusedPrior) := by
  cases yes <;> cases reusedPrior <;> decide

end KanderFormal.Proofs.IssueAssessment

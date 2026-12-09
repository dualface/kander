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

end KanderFormal.Proofs.IssueAssessment

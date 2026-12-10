import KanderFormal.Proofs.IssueAssessment
import KanderFormal.Proofs.IssueResultSpecs

/-! The complete observed comment list may lag a successful POST. A missing
comment cannot be turned into evidence that the POST was rejected. -/
namespace KanderFormal.Proofs.IssueProviderObservation
open KanderFormal IssueResult

structure Comment where
  id : Nat
  author : Nat
  body : String
  deriving DecidableEq

def commentMatches (author : Nat) (body : String) (c : Comment) : Bool :=
  IssueAssessment.accepts "comment" [decide (0 < c.id), decide (c.author = author), decide (c.body = body)]

theorem matches_iff (author : Nat) (body : String) (c : Comment) :
    commentMatches author body c = true ↔ 0 < c.id ∧ c.author = author ∧ c.body = body := by
  simp [commentMatches, IssueAssessment.comment_identity, and_assoc]

/-- InspectResult takes the first exact match in the provider's returned order.
No record is changed when this ordered scan has no match. -/
def inspect (p : Params) (record : State) (author : Nat) (body : String)
    (identity : Nat → Nat) (comments : List Comment) : Option State :=
  match comments.find? (commentMatches author body) with
  | none => some record
  | some c => step M p record ⟨"reconcile", [boolV true, natV (identity c.id)]⟩

theorem visible_publication_finishes {p : Params} {x : Rq} (h : Reachable M p (enc x))
    (pending : x.st = 1) (author : Nat) (body : String) (identity : Nat → Nat) (comments : List Comment)
    (c : Comment) (seen : comments.find? (commentMatches author body) = some c)
    (pos : 0 < identity c.id) (bound : identity c.id ≤ p "maxId") :
    inspect p (enc x) author body identity comments =
      some (enc { x with st := 2, cpos := true, unc := 0, cid := identity c.id }) := by
  have count := reachable_uncertain_counted h pending
  have room := (bounds (reachable_inv h)).2.1
  simp [inspect, seen, step_reconcile p x room, count, pending, bound, Nat.ne_of_gt pos]

/-- A concrete prefix of the production kernel reaches the ambiguous state.
The first read binds the issue and current work; the second step persists a
fully resolved, checked intent before the caller may make the POST. -/
def freshRecord : Rq := ⟨0, 0, false, false, false, false, 0, 0, 0, 0, 0, 0, 0, 0, 0, false⟩
def inspectedRecord : Rq := { freshRecord with iid := true, cw := 1 }
def pendingRecord : Rq :=
  { inspectedRecord with st := 1, unc := 1, full := true, met := true, bod := 1, chk := 1, wk := 1, sound := true }

theorem saved_intent_reachable : Reachable M (fun _ => 2) (enc pendingRecord) := by
  have observed : Reachable M (fun _ => 2) (enc inspectedRecord) :=
    Reachable.step ⟨"read", [boolV true, boolV true, natV 1]⟩ Reachable.init (by decide)
  exact Reachable.step ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩
    observed (by decide)

/-- Independent cuts after the service has saved the intent. The provider can
accept a request before its comment appears in a listing. A crash can also
prevent the client from sending the POST in the first place. -/
inductive Cut | beforePost | acceptedInvisible deriving DecidableEq

def acceptedCount : Cut → Nat | .beforePost => 0 | .acceptedInvisible => 1
def visibleComments : Cut → List Comment | .beforePost | .acceptedInvisible => []

theorem no_safe_retry_from_listing (repost : List Comment → Bool) :
    ¬ ((acceptedCount .beforePost + (repost (visibleComments .beforePost)).toNat = 1) ∧
       (acceptedCount .acceptedInvisible + (repost (visibleComments .acceptedInvisible)).toNat = 1)) := by
  simp only [visibleComments, acceptedCount]
  omega

/-- Repeated complete inspections without matching evidence preserve the exact
record, even when unrelated comments arrive or change between observations. -/
theorem unseen_inspections_preserve (p : Params) (x : Rq) (author : Nat) (body : String)
    (identity : Nat → Nat) (history : List (List Comment))
    (absent : ∀ cs ∈ history, cs.find? (commentMatches author body) = none) :
    history.foldl (fun record cs => record.bind (fun s => inspect p s author body identity cs)) (some (enc x)) = some (enc x) := by
  induction history with
  | nil => rfl
  | cons cs rest ih =>
    have first := absent cs (by simp)
    simpa [List.foldl, inspect, first] using ih (fun cs membership => absent cs (by simp [membership]))

end KanderFormal.Proofs.IssueProviderObservation

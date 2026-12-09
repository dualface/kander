import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.IssueProviderObservation

/-! The issue index supplies the binding from group members to an anchor and
its siblings. A withdrawn sibling is excluded. A withdrawn anchor remains the
anchor and blocks issue-result submission even when all siblings delivered. -/
namespace KanderFormal.Proofs.IssueWorkAdmission
open KanderFormal WorkflowProgress

structure CardHeader where
  done : Bool
  archived : Bool
  completed : Bool

def header : Goal → CardHeader
  | .deliver => ⟨true, false, true⟩
  | .cancel => ⟨false, true, false⟩

def complete (c : CardHeader) : Bool :=
  IssueAssessment.accepts "complete" [c.done, c.archived, c.completed]

def withdrawn (c : CardHeader) : Bool :=
  IssueAssessment.accepts "withdrawn" [false, c.archived, c.completed]

def ready (anchor : CardHeader) (siblings : List CardHeader) : Bool :=
  complete anchor && (siblings.filter (fun c => !(withdrawn c))).all complete

theorem sibling_outcomes_ready (gs : List Goal) :
    ((gs.map header).filter (fun c => !(withdrawn c))).all complete = true := by
  induction gs with
  | nil => rfl
  | cons g gs ih =>
    cases g <;> simpa [header, withdrawn, complete, IssueAssessment.withdrawn_card,
      IssueAssessment.complete_card, List.filter] using ih

theorem anchor_controls_admission (a : Goal) (gs : List Goal) :
    ready (header a) (gs.map header) = decide (a = .deliver) := by
  rw [ready, sibling_outcomes_ready]
  cases a <;> decide

/-- The read follows the work-set gate. A missing root card or an incomplete
work set stops the command before the external observation can start a record. -/
def beginFromBoard (t : Board) (remoteOK : Bool) : Option State := do
  let first :: rest ← outcomes t | none
  if !(ready (header first) (rest.map header)) then none
  else step IssueResult.M (fun _ => 2) (IssueResult.enc IssueProviderObservation.freshRecord)
         ⟨"read", [boolV remoteOK, boolV true, natV 1]⟩

/-- For a bound work set headed by a contributor, every prefix of paged group
delivery has a continuation that discharges the issue work-set readiness gate.
The source binding, intact completion documents, stable digest and provider
identity are the inputs needed for the subsequent result read. -/
theorem delivery_admits_issue_read (gs : List Goal) (s : Board)
    (prefixPath : Path (Step true) (WorkflowProgress.initial (.deliver :: gs)) s) :
    ∃ t, Path (Step true) s t ∧ outcomes t = some (.deliver :: gs) ∧
      beginFromBoard t true = some (IssueResult.enc IssueProviderObservation.inspectedRecord) := by
  obtain ⟨t, path, outcome⟩ := paged_terminal_path (.deliver :: gs) prefixPath
  refine ⟨t, path, outcome, ?_⟩
  simp [beginFromBoard, outcome, anchor_controls_admission]
  decide

theorem withdrawn_anchor_stops_read (t : Board) (gs : List Goal)
    (outcome : outcomes t = some (.cancel :: gs)) (remoteOK : Bool) :
    beginFromBoard t remoteOK = none := by
  simp [beginFromBoard, outcome, anchor_controls_admission]

end KanderFormal.Proofs.IssueWorkAdmission

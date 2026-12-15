import KanderFormal.Proofs.WorkflowProgress
import KanderFormal.Proofs.IssueProviderObservation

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
  | cons g _ ih =>
    cases g <;> simpa [header, withdrawn, complete, IssueAssessment.withdrawn_card,
      IssueAssessment.complete_card, List.filter] using ih

theorem anchor_controls_admission (a : Goal) (gs : List Goal) :
    ready (header a) (gs.map header) = decide (a = .deliver) := by
  rw [ready, sibling_outcomes_ready]; cases a <;> decide

def beginFromBoard (t : Board) (remoteOK : Bool) : Option State := do
  let first :: rest ← outcomes t | none
  if !(ready (header first) (rest.map header)) then none
  else step IssueResult.M (fun _ => 2) (IssueResult.enc IssueProviderObservation.freshRecord)
         ⟨"read", [boolV remoteOK, boolV true, natV 1]⟩

theorem delivery_admits_issue_read (gs : List Goal) (s : Board)
    (prefixPath : Path (Step true) (WorkflowProgress.initial (.deliver :: gs)) s) :
    ∃ t, Path (Step true) s t ∧ outcomes t = some (.deliver :: gs) ∧
      beginFromBoard t true = some (IssueResult.enc IssueProviderObservation.inspectedRecord) := by
  obtain ⟨t, path, outcome⟩ := paged_terminal_path (.deliver :: gs) prefixPath
  exact ⟨t, path, outcome, by simp [beginFromBoard, outcome, anchor_controls_admission]; decide⟩

theorem withdrawn_anchor_stops_read (t : Board) (gs : List Goal)
    (outcome : outcomes t = some (.cancel :: gs)) (remoteOK : Bool) :
    beginFromBoard t remoteOK = none := by
  simp [beginFromBoard, outcome, anchor_controls_admission]

end KanderFormal.Proofs.IssueWorkAdmission

import KanderFormal.Proofs.IssueProviderProgress

/-! Joint coupling from `WorkflowProgress` group delivery to the authorized
issue result workflow, constructing the initial issue state directly from the
admitted board work set and completion-report evidence (with negative control
for a missing large-card report), and verifying separate durable read-back of
both board completion and committed central issue state. -/
namespace KanderFormal.Proofs.IssueProviderJoint

open KanderFormal IssueProviderModel IssueProviderInvariant IssueProviderProgress

/-- Concrete evidence read from the completed board work set before admitting
the issue result workflow: anchor binding, work-set readiness derived from
`WorkflowProgress.outcomes`, and whether every large member has a non-blank
completion report (`IssueAssessment.report`). -/
structure BoardWorkEvidence where
  anchorBound : Bool
  anchorLarge : Bool
  reportFound : Bool
  reportNonblank : Bool

/-- Admission gate from a completed `WorkflowProgress.Board` into the issue
result workflow. Uses the production `IssueWorkAdmission.ready`,
`IssueAssessment.workAdmission`, and `IssueAssessment.report` guards to construct
the initial `Sys` (returns `none` whenever the work set is not ready or a large
card lacks its completion report). -/
def admitFromBoard (gs : List WorkflowProgress.Goal) (b : WorkflowProgress.Board)
    (ev : BoardWorkEvidence) : Option Sys :=
  match WorkflowProgress.outcomes b with
  | some (.deliver :: gs') =>
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
        (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission" [ev.anchorBound, ev.anchorBound, ready]
      let reportOk := IssueAssessment.accepts "report" [ev.anchorLarge, ev.reportFound, ev.reportNonblank]
      if gs' = gs ∧ workOk = true ∧ reportOk = true then some init else none
  | _ => none

/-- Negative control (PMQA-003): even when every card in the group completed
delivery (`WorkflowProgress.outcomes b' = some (.deliver :: gs)`), a large card
missing its completion report (`anchorLarge = true, reportFound = false`) is
rejected by `IssueAssessment.report` and `admitFromBoard` returns `none`. -/
theorem missing_report_blocks_admission (gs : List WorkflowProgress.Goal)
    (b : WorkflowProgress.Board) (anchorBound reportNonblank : Bool) :
    admitFromBoard gs b ⟨anchorBound, true, false, reportNonblank⟩ = none := by
  unfold admitFromBoard
  cases WorkflowProgress.outcomes b with
  | none => rfl
  | some xs =>
    cases xs with
    | nil => rfl
    | cons h tl =>
      cases h with
      | cancel => rfl
      | deliver =>
        have hrep : IssueAssessment.accepts "report" [true, false, reportNonblank] = false := by
          cases reportNonblank <;> decide
        simp [hrep]

/-- Joint theorem coupling `WorkflowProgress` (paged group delivery) to the
authorized issue result workflow through `admitFromBoard`:
1. The board prefix completes to `b'` with `WorkflowProgress.outcomes b' = some (.deliver :: gs)`.
2. `admitFromBoard` actually consumes the board outcome and completion-report
   evidence to construct the initial issue state `s0`.
3. From `s0`, real production commands reach ANY fixed `goal : Outcome` at `t`
   with non-trivial central read-back (`durableReadBack p t = some ...`, which
   requires `0 < t.rev` and fails at `s0` where `rev = 0`). -/
theorem joint_group_delivery_to_issue_outcome (gs : List WorkflowProgress.Goal)
    (b : WorkflowProgress.Board)
    (prefixPath : WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial (.deliver :: gs)) b)
    (ev : BoardWorkEvidence)
    (hanchor : ev.anchorBound = true)
    (hrep : IssueAssessment.accepts "report" [ev.anchorLarge, ev.reportFound, ev.reportNonblank] = true)
    (p : Params) (author : Nat) (body ref : String) (href : ref.trimAscii.isEmpty = false)
    (hp : HasRoom 5 p init) (goal : Outcome) :
    ∃ (b' : WorkflowProgress.Board) (s0 t : Sys),
      WorkflowProgress.Path (WorkflowProgress.Step true) b b' ∧
      WorkflowProgress.outcomes b' = some (.deliver :: gs) ∧
      admitFromBoard gs b' ev = some s0 ∧
      durableReadBack p s0 = none ∧
      Path (Step p author body) s0 t ∧
      satisfies goal t ∧
      durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
  obtain ⟨b', hbpath, hbout, hadmit⟩ := IssueWorkAdmission.delivery_admits_issue_read gs b prefixPath
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hadm : admitFromBoard gs b' ev = some init := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission" [ev.anchorBound, ev.anchorBound,
        IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header)] = true := by
      rw [hanchor, hready]; decide
    simp [hwa, hrep]
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (s := init) (.inl rfl) rfl rfl rfl (by intro _ he _; cases he) hp goal ref href
  exact ⟨b', init, t, hbpath, hbout, hadm, durableReadBack_none_at_zero p init rfl, htpath, hsat, hrb⟩

def audited : List Lean.Name := [
  ``missing_report_blocks_admission,
  ``joint_group_delivery_to_issue_outcome
]

end KanderFormal.Proofs.IssueProviderJoint

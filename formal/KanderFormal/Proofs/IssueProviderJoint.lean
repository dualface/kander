import KanderFormal.Proofs.IssueProviderProgress

/-! Joint coupling from `WorkflowProgress` group delivery to the authorized
issue result workflow: constructs the initial issue state directly from the
admitted group work set (carrying anchor and every sibling's `taskID`,
`deliveryDigest`, binding, and completion report evidence into `WorkSetIdentity`),
proves negative controls for both missing anchor reports and missing sibling
large-card reports, proves distinct groups of equal size yield distinct
`WorkSetIdentity` values, and verifies separate durable read-back of board
completion (`WorkflowProgress.outcomes`) and committed central issue state
(`PersistedStore` via `durableReadBack`). -/
namespace KanderFormal.Proofs.IssueProviderJoint

open KanderFormal IssueProviderModel IssueProviderInvariant IssueProviderProgress

/-- Per-card evidence read from a completed board member before admitting the
issue result workflow, including its concrete task identity and delivery digest. -/
structure MemberEvidence where
  taskID : Nat
  deliveryDigest : Nat
  boundToIssue : Bool
  isLarge : Bool
  reportFound : Bool
  reportNonblank : Bool

/-- Full group work-set evidence read from the completed board: anchor card plus
one `MemberEvidence` entry per sibling card in the task group. -/
structure GroupWorkEvidence where
  anchor : MemberEvidence
  siblings : List MemberEvidence

/-- Extract the concrete `WorkSetIdentity` (anchor + sibling task IDs and
delivery digests) from the board's group evidence. -/
def workSetOf (ev : GroupWorkEvidence) : WorkSetIdentity :=
  ⟨⟨ev.anchor.taskID, ev.anchor.deliveryDigest⟩,
    ev.siblings.map (fun m => ⟨m.taskID, m.deliveryDigest⟩)⟩

/-- Whether every member in `ms` satisfies `IssueAssessment.report` (a large
member must have a non-blank completion report) and `siblingInclusion` when
bound to the same issue source. -/
def allMembersAdmitted (ms : List MemberEvidence) : Bool :=
  ms.all (fun m =>
    IssueAssessment.accepts "siblingInclusion" [true, true, m.boundToIssue, false] &&
    IssueAssessment.accepts "report" [m.isLarge, m.reportFound, m.reportNonblank])

/-- Admission gate from a completed `WorkflowProgress.Board` into the issue
result workflow. Consumes `WorkflowProgress.outcomes b`, checks
`IssueWorkAdmission.ready`, `IssueAssessment.workAdmission`, anchor
`IssueAssessment.report`, and per-sibling `siblingInclusion` + `report` for
every sibling in `gs`, and constructs the initial `Sys` carrying the concrete
board-derived `workSetOf ev` and `workVer = 1 + gs.length` with `persisted = none`. -/
def admitFromBoard (gs : List WorkflowProgress.Goal) (b : WorkflowProgress.Board)
    (ev : GroupWorkEvidence) : Option Sys :=
  match WorkflowProgress.outcomes b with
  | some (.deliver :: gs') =>
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
        (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission" [ev.anchor.boundToIssue, ev.anchor.boundToIssue, ready]
      let anchorRepOk := IssueAssessment.accepts "report" [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank]
      if gs' = gs ∧ ev.siblings.length = gs.length ∧
          workOk = true ∧ anchorRepOk = true ∧ allMembersAdmitted ev.siblings = true
      then some (initForWork (1 + gs.length) (some (workSetOf ev)))
      else none
  | _ => none

/-- Two admitted groups of the same size (`gs.length`) whose member identities or
delivery digests differ produce distinct initial `WorkSetIdentity` values. -/
theorem distinct_groups_yield_distinct_worksets (gs : List WorkflowProgress.Goal)
    (b1 b2 : WorkflowProgress.Board) (ev1 ev2 : GroupWorkEvidence) (s1 s2 : Sys)
    (h1 : admitFromBoard gs b1 ev1 = some s1)
    (h2 : admitFromBoard gs b2 ev2 = some s2)
    (hdiff : workSetOf ev1 ≠ workSetOf ev2) :
    s1.workSet ≠ s2.workSet := by
  unfold admitFromBoard at h1 h2
  split at h1
  · dsimp only at h1; split at h1
    · split at h2
      · dsimp only at h2; split at h2
        · cases h1; cases h2
          intro heq
          exact hdiff (Option.some.inj (by simpa [initForWork] using heq))
        · cases h2
      · cases h2
    · cases h1
  · cases h1

/-- Negative control (PMQA-003a): when the anchor is a large card missing its
completion report (`isLarge = true, reportFound = false`), `admitFromBoard`
returns `none` even if the board completed delivery. -/
theorem missing_anchor_report_blocks_admission (gs : List WorkflowProgress.Goal)
    (b : WorkflowProgress.Board) (tid dig : Nat) (anchorBound reportNonblank : Bool)
    (siblings : List MemberEvidence) :
    admitFromBoard gs b ⟨⟨tid, dig, anchorBound, true, false, reportNonblank⟩, siblings⟩ = none := by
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

/-- Negative control (PMQA-003b): even when the anchor card has a valid
completion report AND the group completed delivery, if ANY completed sibling
large card lacks its completion report (`isLarge = true, reportFound = false`),
`allMembersAdmitted` rejects the work set and `admitFromBoard` returns `none`. -/
theorem missing_sibling_report_blocks_admission (gs : List WorkflowProgress.Goal)
    (b : WorkflowProgress.Board) (anchor : MemberEvidence)
    (before after : List MemberEvidence) (tid dig : Nat) (sibBound sibNonblank : Bool) :
    admitFromBoard gs b
      ⟨anchor, before ++ [⟨tid, dig, sibBound, true, false, sibNonblank⟩] ++ after⟩ = none := by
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
        have hrep : IssueAssessment.accepts "report" [true, false, sibNonblank] = false := by
          cases sibNonblank <;> decide
        have hall : allMembersAdmitted (before ++ [⟨tid, dig, sibBound, true, false, sibNonblank⟩] ++ after) = false := by
          unfold allMembersAdmitted
          simp [List.all_append, hrep]
        simp only [hall, Bool.false_eq_true, and_false, ↓reduceIte]

/-- Joint theorem coupling `WorkflowProgress` (paged group delivery) to the
authorized issue result workflow through `admitFromBoard`:
1. The board prefix completes to `b'` with `WorkflowProgress.outcomes b' = some (.deliver :: gs)`.
2. `admitFromBoard` consumes the board outcome, anchor binding/report, and every
   sibling's inclusion/report evidence to construct
   `s0 = initForWork (1 + gs.length) (some (workSetOf ev))` with
   `durableReadBack p s0 = none`.
3. From `s0`, whenever the sourced inputs for `goal` are present (`¬ MissingInput`),
   real `ClientStep` commands (preserving `workVer`, `stateVer`, and `workSet`)
   reach `satisfies goal t` with independent durable read-back
   `durableReadBack p t = some store` whose `store.workSet = some (workSetOf ev)`. -/
theorem joint_group_delivery_to_issue_outcome (gs : List WorkflowProgress.Goal)
    (b : WorkflowProgress.Board)
    (prefixPath : WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial (.deliver :: gs)) b)
    (ev : GroupWorkEvidence)
    (hanchor : ev.anchor.boundToIssue = true)
    (hanchorRep : IssueAssessment.accepts "report" [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank] = true)
    (hsibLen : ev.siblings.length = gs.length)
    (hsibAdm : allMembersAdmitted ev.siblings = true)
    (p : Params) (author : Nat) (body : String)
    (hp : HasRoom 5 p (initForWork (1 + gs.length) (some (workSetOf ev))))
    (goal : Outcome) (grant : Option UserGrant)
    (hinputs : ¬ MissingInput p author body goal grant (initForWork (1 + gs.length) (some (workSetOf ev)))) :
    ∃ (b' : WorkflowProgress.Board) (s0 t : Sys) (store : PersistedStore),
      WorkflowProgress.Path (WorkflowProgress.Step true) b b' ∧
      WorkflowProgress.outcomes b' = some (.deliver :: gs) ∧
      admitFromBoard gs b' ev = some s0 ∧
      s0.workSet = some (workSetOf ev) ∧
      durableReadBack p s0 = none ∧
      Path (ClientStep p author body grant) s0 t ∧
      t.workVer = 1 + gs.length ∧
      t.workSet = some (workSetOf ev) ∧
      satisfies goal t ∧
      durableReadBack p t = some store ∧
      store.workSet = some (workSetOf ev) ∧
      store.rev = t.rev ∧
      store.record = t.record ∧
      store.decisions = t.decisions := by
  obtain ⟨b', hbpath, hbout, _⟩ := IssueWorkAdmission.delivery_admits_issue_read gs b prefixPath
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  let s0 := initForWork (1 + gs.length) (some (workSetOf ev))
  have hadm : admitFromBoard gs b' ev = some s0 := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission" [ev.anchor.boundToIssue, ev.anchor.boundToIssue,
        IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header)] = true := by
      rw [hanchor, hready]; decide
    simp [s0, hsibLen, hwa, hanchorRep, hsibAdm]
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (grant := grant) (s := s0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he) hp goal hinputs
  obtain ⟨hwkT, _, _, hwsT⟩ := clientPath_preserves_versions htpath
  exact ⟨b', s0, t, ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩,
    hbpath, hbout, hadm, rfl, durableReadBack_none_of_none p s0 rfl,
    htpath, hwkT, hwsT, hsat, hrb, hwsT, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``distinct_groups_yield_distinct_worksets,
  ``missing_anchor_report_blocks_admission,
  ``missing_sibling_report_blocks_admission,
  ``joint_group_delivery_to_issue_outcome
]

end KanderFormal.Proofs.IssueProviderJoint

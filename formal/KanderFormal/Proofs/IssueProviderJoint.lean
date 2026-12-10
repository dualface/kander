import KanderFormal.Proofs.IssueProviderProgress

/-! Joint coupling from `WorkflowProgress` group delivery to the authorized
issue result workflow: constructs the initial issue state directly from the
admitted group work set (carrying anchor and every sibling's `taskID`,
`deliveryDigest`, binding, and completion report evidence into `WorkSetIdentity`
verified against the board snapshot's `BoardGroup`), proves non-vacuous
admissibility for a real non-empty group with bound siblings using the exact
3-argument `IssueAssessment.siblingInclusion`, proves negative controls for
same-size wrong-group substitution, missing anchor reports, and missing sibling
large-card reports, proves distinct groups of equal size yield distinct
`WorkSetIdentity` values, and verifies separate durable read-back of board
completion (`WorkflowProgress.outcomes`) and committed central issue state
(`PersistedStore` via `durableReadBack`). -/
namespace KanderFormal.Proofs.IssueProviderJoint

open KanderFormal IssueProviderModel IssueProviderInvariant IssueProviderProgress

/-- Per-card evidence read from a completed board member before admitting the
issue result workflow, including its concrete task identity, delivery digest,
and anchor binding. -/
structure MemberEvidence where
  taskID : Nat
  deliveryDigest : Nat
  boundToIssue : Bool
  anchorTaskID : Nat
  isLarge : Bool
  reportFound : Bool
  reportNonblank : Bool
  deriving DecidableEq, Repr

/-- Full group work-set evidence read from the completed board: anchor card plus
one `MemberEvidence` entry per sibling card in the task group. -/
structure GroupWorkEvidence where
  anchor : MemberEvidence
  siblings : List MemberEvidence
  deriving DecidableEq, Repr

/-- Concrete board snapshot coupling `WorkflowProgress.Board` with the group's
anchor and sibling cards residing on that board. -/
structure BoardGroup where
  board : WorkflowProgress.Board
  anchor : MemberEvidence
  siblings : List MemberEvidence

/-- Extract the concrete `WorkSetIdentity` (anchor + sibling task IDs and
delivery digests) from group evidence. -/
def workSetOf (ev : GroupWorkEvidence) : WorkSetIdentity :=
  ⟨⟨ev.anchor.taskID, ev.anchor.deliveryDigest⟩,
    ev.siblings.map (fun m => ⟨m.taskID, m.deliveryDigest⟩)⟩

/-- Extract the concrete `WorkSetIdentity` directly from the board snapshot. -/
def boardWorkSet (bg : BoardGroup) : WorkSetIdentity :=
  workSetOf ⟨bg.anchor, bg.siblings⟩

/-- Whether every sibling in `ms` satisfies the production 3-argument
`IssueAssessment.siblingInclusion` (`[knownSource, anchorMatch, alreadyIncluded]`)
and `IssueAssessment.report` (`[large, found, nonblank]`), with no duplicate
task IDs against `seen` (initialized with `[anchorTaskID]`). -/
def allMembersAdmitted (anchorTaskID : Nat) : List Nat → List MemberEvidence → Bool
  | _, [] => true
  | seen, m :: rest =>
      IssueAssessment.accepts "siblingInclusion"
        [m.boundToIssue, decide (m.anchorTaskID = anchorTaskID), decide (m.taskID ∈ seen)] &&
      IssueAssessment.accepts "report" [m.isLarge, m.reportFound, m.reportNonblank] &&
      allMembersAdmitted anchorTaskID (m.taskID :: seen) rest

private theorem allMembersAdmitted_append_false (anchorTaskID : Nat) (seen : List Nat)
    (before after : List MemberEvidence) (m : MemberEvidence)
    (hrep : IssueAssessment.accepts "report" [m.isLarge, m.reportFound, m.reportNonblank] = false) :
    allMembersAdmitted anchorTaskID seen (before ++ [m] ++ after) = false := by
  induction before generalizing seen with
  | nil =>
    simp [allMembersAdmitted, hrep]
  | cons x xs ih =>
    simp only [List.cons_append, allMembersAdmitted, ih (x.taskID :: seen), Bool.and_false]

/-- Admission gate from a completed `BoardGroup` into the issue result workflow.
Consumes `WorkflowProgress.outcomes bg.board`, verifies that `ev` matches the
board snapshot's concrete group identity (`workSetOf ev = boardWorkSet bg`),
checks `IssueWorkAdmission.ready`, `IssueAssessment.workAdmission`, anchor
`IssueAssessment.report`, and per-sibling 3-argument `siblingInclusion` +
`report` for every sibling in `gs`, and constructs the initial `Sys` carrying
`workSetOf ev` and `workVer = 1 + gs.length` with `persisted = none`. -/
def admitFromBoard (gs : List WorkflowProgress.Goal) (bg : BoardGroup)
    (ev : GroupWorkEvidence) : Option Sys :=
  match WorkflowProgress.outcomes bg.board with
  | some (.deliver :: gs') =>
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
        (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission"
        [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = bg.anchor.taskID), ready]
      let anchorRepOk := IssueAssessment.accepts "report"
        [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank]
      if gs' = gs ∧ workSetOf ev = boardWorkSet bg ∧ ev.siblings.length = gs.length ∧
          workOk = true ∧ anchorRepOk = true ∧
          allMembersAdmitted ev.anchor.taskID [ev.anchor.taskID] ev.siblings = true
      then some (initForWork (1 + gs.length) (some (workSetOf ev)))
      else none
  | _ => none

/-- Constructive non-vacuity witness (PMQA-003): a real non-empty 2-sibling
group (`gs = [.deliver, .deliver]`) with large bound anchor and sibling cards
having distinct task IDs and non-blank reports satisfies the 3-argument
`allMembersAdmitted` check and is admitted by `admitFromBoard`. -/
theorem nonempty_group_admissible :
    ∃ (b' : WorkflowProgress.Board) (bg : BoardGroup) (s0 : Sys),
      let gs : List WorkflowProgress.Goal := [.deliver, .deliver]
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, true, true⟩
      let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, true, true⟩
      let sib2 : MemberEvidence := ⟨3, 103, true, 1, true, true, true⟩
      let ev : GroupWorkEvidence := ⟨anchor, [sib1, sib2]⟩
      WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial (.deliver :: gs)) b' ∧
      bg = ⟨b', anchor, [sib1, sib2]⟩ ∧
      allMembersAdmitted anchor.taskID [anchor.taskID] [sib1, sib2] = true ∧
      admitFromBoard gs bg ev = some s0 ∧
      s0.workSet = some (boardWorkSet bg) := by
  let gs : List WorkflowProgress.Goal := [.deliver, .deliver]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, true, true⟩
  let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, true, true⟩
  let sib2 : MemberEvidence := ⟨3, 103, true, 1, true, true, true⟩
  let ev : GroupWorkEvidence := ⟨anchor, [sib1, sib2]⟩
  obtain ⟨b', hbpath, hbout, _⟩ :=
    IssueWorkAdmission.delivery_admits_issue_read gs (WorkflowProgress.initial (.deliver :: gs)) (.nil _)
  let bg : BoardGroup := ⟨b', anchor, [sib1, sib2]⟩
  have hall : allMembersAdmitted anchor.taskID [anchor.taskID] [sib1, sib2] = true := by decide
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hadm : admitFromBoard gs bg ev = some (initForWork (1 + gs.length) (some (workSetOf ev))) := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
    have hrep : IssueAssessment.accepts "report" [true, true, true] = true := by decide
    dsimp only
    rw [hready]
    simp [bg, ev, anchor, sib1, sib2, gs, boardWorkSet, hwa, hrep, hall]
  exact ⟨b', bg, initForWork (1 + gs.length) (some (workSetOf ev)), hbpath, rfl, hall, hadm, rfl⟩

/-- Negative control (PMQA-003): substituting evidence `evWrong` from a different
group of the EXACT same size (`evWrong.siblings.length = bg.siblings.length`,
`workSetOf evWrong ≠ boardWorkSet bg`) is rejected by `admitFromBoard`. -/
theorem same_size_wrong_group_rejected (gs : List WorkflowProgress.Goal)
    (bg : BoardGroup) (evWrong : GroupWorkEvidence)
    (_hsameSize : evWrong.siblings.length = bg.siblings.length)
    (hwrong : workSetOf evWrong ≠ boardWorkSet bg) :
    admitFromBoard gs bg evWrong = none := by
  unfold admitFromBoard
  cases WorkflowProgress.outcomes bg.board with
  | none => rfl
  | some xs =>
    cases xs with
    | nil => rfl
    | cons h tl =>
      cases h with
      | cancel => rfl
      | deliver =>
        simp [hwrong]

/-- Two admitted groups of the same size (`gs.length`) whose member identities or
delivery digests differ produce distinct initial `WorkSetIdentity` values. -/
theorem distinct_groups_yield_distinct_worksets (gs : List WorkflowProgress.Goal)
    (bg1 bg2 : BoardGroup) (ev1 ev2 : GroupWorkEvidence) (s1 s2 : Sys)
    (h1 : admitFromBoard gs bg1 ev1 = some s1)
    (h2 : admitFromBoard gs bg2 ev2 = some s2)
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
    (bg : BoardGroup) (tid dig anchorTid : Nat) (anchorBound reportNonblank : Bool)
    (siblings : List MemberEvidence) :
    admitFromBoard gs bg ⟨⟨tid, dig, anchorBound, anchorTid, true, false, reportNonblank⟩, siblings⟩ = none := by
  unfold admitFromBoard
  cases WorkflowProgress.outcomes bg.board with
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
    (bg : BoardGroup) (anchor : MemberEvidence)
    (before after : List MemberEvidence) (tid dig anchorTid : Nat) (sibBound sibNonblank : Bool) :
    admitFromBoard gs bg
      ⟨anchor, before ++ [⟨tid, dig, sibBound, anchorTid, true, false, sibNonblank⟩] ++ after⟩ = none := by
  unfold admitFromBoard
  cases WorkflowProgress.outcomes bg.board with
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
        have hall : allMembersAdmitted anchor.taskID [anchor.taskID]
            (before ++ [⟨tid, dig, sibBound, anchorTid, true, false, sibNonblank⟩] ++ after) = false :=
          allMembersAdmitted_append_false anchor.taskID [anchor.taskID] before after _ hrep
        simp only [hall, Bool.false_eq_true, and_false, ↓reduceIte]

/-- Joint theorem coupling `WorkflowProgress` (paged group delivery) to the
authorized issue result workflow through `admitFromBoard`:
1. The board prefix completes to `b'` with `WorkflowProgress.outcomes b' = some (.deliver :: gs)`.
2. `admitFromBoard` consumes the completed `BoardGroup` `⟨b', bg.anchor, bg.siblings⟩`,
   verifies `workSetOf ev = boardWorkSet bg`, anchor binding/report, and every
   sibling's 3-argument `siblingInclusion` + `report` evidence to construct
   `s0 = initForWork (1 + gs.length) (some (boardWorkSet bg))` with
   `durableReadBack p s0 = none`.
3. From `s0`, whenever the sourced inputs for `goal` are present (`¬ MissingInput`),
   real `ClientStep` commands (preserving `workVer`, `stateVer`, and `workSet`)
   reach `satisfies goal t` with independent durable read-back
   `durableReadBack p t = some store` whose `store.workSet = some (boardWorkSet bg)`. -/
theorem joint_group_delivery_to_issue_outcome (gs : List WorkflowProgress.Goal)
    (bg : BoardGroup)
    (prefixPath : WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial (.deliver :: gs)) bg.board)
    (hanchor : bg.anchor.boundToIssue = true)
    (hanchorSelf : bg.anchor.anchorTaskID = bg.anchor.taskID)
    (hanchorRep : IssueAssessment.accepts "report" [bg.anchor.isLarge, bg.anchor.reportFound, bg.anchor.reportNonblank] = true)
    (hsibLen : bg.siblings.length = gs.length)
    (hsibAdm : allMembersAdmitted bg.anchor.taskID [bg.anchor.taskID] bg.siblings = true)
    (p : Params) (author : Nat) (body : String)
    (hp : HasRoom 5 p (initForWork (1 + gs.length) (some (boardWorkSet bg))))
    (goal : Outcome) (grant : Option UserGrant)
    (hinputs : ¬ MissingInput p author body goal grant (initForWork (1 + gs.length) (some (boardWorkSet bg)))) :
    ∃ (b' : WorkflowProgress.Board) (s0 t : Sys) (store : PersistedStore),
      let bg' : BoardGroup := ⟨b', bg.anchor, bg.siblings⟩
      let ev : GroupWorkEvidence := ⟨bg.anchor, bg.siblings⟩
      WorkflowProgress.Path (WorkflowProgress.Step true) bg.board b' ∧
      WorkflowProgress.outcomes b' = some (.deliver :: gs) ∧
      admitFromBoard gs bg' ev = some s0 ∧
      s0.workSet = some (boardWorkSet bg') ∧
      durableReadBack p s0 = none ∧
      Path (ClientStep p author body grant) s0 t ∧
      t.workVer = 1 + gs.length ∧
      t.workSet = some (boardWorkSet bg') ∧
      satisfies goal t ∧
      durableReadBack p t = some store ∧
      store.workSet = some (boardWorkSet bg') ∧
      store.rev = t.rev ∧
      store.record = t.record ∧
      store.decisions = t.decisions := by
  obtain ⟨b', hbpath, hbout, _⟩ := IssueWorkAdmission.delivery_admits_issue_read gs bg.board prefixPath
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  let bg' : BoardGroup := ⟨b', bg.anchor, bg.siblings⟩
  let ev : GroupWorkEvidence := ⟨bg.anchor, bg.siblings⟩
  let s0 := initForWork (1 + gs.length) (some (boardWorkSet bg))
  have hadm : admitFromBoard gs bg' ev = some s0 := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission"
        [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = bg'.anchor.taskID),
          IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header)] = true := by
      simp only [ev, bg', hanchor, hanchorSelf, hready]; decide
    simp [s0, bg', ev, boardWorkSet, hsibLen, hwa, hanchorRep, hsibAdm]
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (grant := grant) (s := s0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he) hp goal hinputs
  obtain ⟨hwkT, _, _, hwsT⟩ := clientPath_preserves_versions htpath
  exact ⟨b', s0, t, ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩,
    hbpath, hbout, hadm, rfl, durableReadBack_none_of_none p s0 rfl,
    htpath, hwkT, hwsT, hsat, hrb, hwsT, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``nonempty_group_admissible,
  ``same_size_wrong_group_rejected,
  ``distinct_groups_yield_distinct_worksets,
  ``missing_anchor_report_blocks_admission,
  ``missing_sibling_report_blocks_admission,
  ``joint_group_delivery_to_issue_outcome
]

end KanderFormal.Proofs.IssueProviderJoint

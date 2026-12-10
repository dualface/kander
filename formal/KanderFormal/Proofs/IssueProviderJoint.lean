import KanderFormal.Proofs.IssueProviderProgress

/-! Joint coupling from `WorkflowProgress` group delivery to the authorized
issue result workflow: models concrete reachable group delivery via `GroupStep`
over `BoardGroup` starting from `initGroup a sibs gs` (locking the group's
anchor and sibling identities across every delivery step), derives each card's
`reportFound`, `reportNonblank`, and `deliveryDigest` deterministically from a
single completion snapshot `(specDigest, report : Option String)` so
`GroupStep.attachSiblingReport` cannot supply an arbitrary digest, projects
ONLY the completed (`.deliver`) siblings from `WorkflowProgress.outcomes` into
`WorkSetIdentity` while excluding withdrawn (`.cancel`) siblings (mirroring
production `WorkSet.Excluded` and `ResultWork.combine()`), proves non-vacuous
admissibility for a 2-delivered-sibling group, a mixed group with a withdrawn
sibling, and a same-group report-completion transition (including rejecting
both forged evidence before report attachment and stale pre-report digests
after attachment), proves negative controls for Group A terminal rejecting
same-size Group B evidence and missing anchor/sibling reports, proves distinct
groups yield distinct `WorkSetIdentity` values, and verifies separate durable
read-back of board completion (`WorkflowProgress.outcomes`) and committed
central issue state (`PersistedStore` via `durableReadBack`). -/
namespace KanderFormal.Proofs.IssueProviderJoint

open KanderFormal IssueProviderModel IssueProviderInvariant IssueProviderProgress

/-- Concrete completion snapshot of one board card: task ID, spec digest,
issue-binding metadata, size flag, and optional `report.md` content. Both the
report-eligibility flags (`reportFound`, `reportNonblank`) and the card's
`deliveryDigest` are deterministically derived from this single snapshot. -/
structure MemberEvidence where
  taskID : Nat
  specDigest : Nat
  boundToIssue : Bool
  anchorTaskID : Nat
  isLarge : Bool
  report : Option String
  deriving DecidableEq, Repr

/-- Whether `report.md` is present in the card snapshot. -/
def MemberEvidence.reportFound (m : MemberEvidence) : Bool := m.report.isSome

/-- Whether `report.md` is present and non-blank (under the same Unicode
`consentRefKey` whitespace predicate as Go's `strings.TrimSpace`). -/
def MemberEvidence.reportNonblank (m : MemberEvidence) : Bool :=
  match m.report with
  | some text => !(IssueDecisionProgress.consentRefKey text).isEmpty
  | none => false

/-- Deterministic card digest derived from `(specDigest, report)`: even when
`report = none`, odd when `report = some text`, so adding a report always
produces a distinct digest from the pre-report snapshot. -/
def MemberEvidence.deliveryDigest (m : MemberEvidence) : Nat :=
  match m.report with
  | none => 2 * m.specDigest
  | some text => 2 * (m.specDigest + 1 + text.length) + 1

/-- Adding a `report.md` to a card snapshot that lacked one strictly changes
its derived `deliveryDigest` (even vs odd parity). -/
theorem deliveryDigest_changes_on_report_attach (m : MemberEvidence) (text : String)
    (hnone : m.report = none) :
    ({ m with report := some text } : MemberEvidence).deliveryDigest ≠ m.deliveryDigest := by
  simp only [MemberEvidence.deliveryDigest, hnone]
  omega

/-- Full group work-set evidence read from the completed board: anchor card plus
one `MemberEvidence` entry per completed (non-withdrawn) sibling card. -/
structure GroupWorkEvidence where
  anchor : MemberEvidence
  siblings : List MemberEvidence
  deriving DecidableEq, Repr

/-- Concrete board state coupling `WorkflowProgress.Board` with the group's
anchor and sibling cards residing on that board. -/
structure BoardGroup where
  board : WorkflowProgress.Board
  anchor : MemberEvidence
  siblings : List MemberEvidence

/-- Initial `BoardGroup` for a concrete group `(anchor, siblings)` with goal
vector `.deliver :: gs`. -/
def initGroup (anchor : MemberEvidence) (siblings : List MemberEvidence)
    (gs : List WorkflowProgress.Goal) : BoardGroup :=
  ⟨WorkflowProgress.initial (.deliver :: gs), anchor, siblings⟩

/-- Reachable group-delivery transition on `BoardGroup`: either advances the
underlying `WorkflowProgress.Board` by `WorkflowProgress.Step true` (preserving
all card snapshots), or updates a sibling's `report.md` snapshot on the board
(deterministically recomputing `reportFound`, `reportNonblank`, and
`deliveryDigest` from the new `report`, while preserving `taskID`, `specDigest`,
`boundToIssue`, `anchorTaskID`, `isLarge`). -/
inductive GroupStep : BoardGroup → BoardGroup → Prop
  | board {b b' : WorkflowProgress.Board} {a : MemberEvidence} {sibs : List MemberEvidence}
      (h : WorkflowProgress.Step true b b') :
      GroupStep ⟨b, a, sibs⟩ ⟨b', a, sibs⟩
  | attachSiblingReport {b : WorkflowProgress.Board} {a : MemberEvidence}
      {before after : List MemberEvidence} {m : MemberEvidence}
      (report : Option String) :
      GroupStep ⟨b, a, before ++ [m] ++ after⟩
        ⟨b, a, before ++ [{ m with report := report }] ++ after⟩

/-- Project only the completed (`.deliver`) siblings from the paired terminal
board outcomes `gs` and group sibling cards `ms`, excluding withdrawn
(`.cancel`) cards just as production `WorkSet.Excluded` excludes withdrawn
siblings from `WorkSet.Members()` and `ResultWork.combine()`. -/
def deliveredSiblings : List WorkflowProgress.Goal → List MemberEvidence → List MemberEvidence
  | [], _ => []
  | _, [] => []
  | .deliver :: gs, m :: ms => m :: deliveredSiblings gs ms
  | .cancel :: gs, _ :: ms => deliveredSiblings gs ms

/-- Extract the concrete `WorkSetIdentity` (anchor + sibling task IDs, spec
digests, and exact optional report contents) from group evidence. Carrying the
exact `(taskID, specDigest, report)` tuple makes the projection injective: any
change to a member's report content (including equal-length edits) produces a
distinct `WorkSetIdentity`. -/
def workSetOf (ev : GroupWorkEvidence) : WorkSetIdentity :=
  ⟨⟨ev.anchor.taskID, ev.anchor.specDigest, ev.anchor.report⟩,
    ev.siblings.map (fun m => ⟨m.taskID, m.specDigest, m.report⟩)⟩

/-- Extract the concrete `WorkSetIdentity` projected from a `BoardGroup` and its
terminal sibling outcomes `gs` (anchor plus delivered siblings only; withdrawn
siblings are excluded). -/
def projectedWorkSet (gs : List WorkflowProgress.Goal) (bg : BoardGroup) : WorkSetIdentity :=
  workSetOf ⟨bg.anchor, deliveredSiblings gs bg.siblings⟩

private theorem deliveredSiblings_map_taskID :
    ∀ (gs : List WorkflowProgress.Goal) (ms1 ms2 : List MemberEvidence),
      ms1.map (·.taskID) = ms2.map (·.taskID) →
      (deliveredSiblings gs ms1).map (·.taskID) = (deliveredSiblings gs ms2).map (·.taskID)
  | [], _, _, _ => rfl
  | _ :: _, [], [], _ => rfl
  | _ :: _, [], _ :: _, h => by cases h
  | _ :: _, _ :: _, [], h => by cases h
  | .deliver :: gs, m1 :: ms1, m2 :: ms2, h => by
      simp only [List.map_cons, List.cons.injEq] at h
      simp only [deliveredSiblings, List.map_cons, h.1, deliveredSiblings_map_taskID gs ms1 ms2 h.2]
  | .cancel :: gs, _ :: ms1, _ :: ms2, h => by
      simp only [List.map_cons, List.cons.injEq] at h
      exact deliveredSiblings_map_taskID gs ms1 ms2 h.2

/-- Every reachable `GroupStep` path preserves the group's anchor card and
sibling task IDs (and length) from `initGroup`. -/
theorem groupPath_preserves_identities {bg0 bg : BoardGroup} (h : WorkflowProgress.Path GroupStep bg0 bg) :
    bg.anchor = bg0.anchor ∧ bg.siblings.map (·.taskID) = bg0.siblings.map (·.taskID) ∧
    bg.siblings.length = bg0.siblings.length := by
  induction h with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e _ ih =>
    cases e with
    | board _ => exact ih
    | attachSiblingReport _ =>
      obtain ⟨ha, hids, hlen⟩ := ih
      refine ⟨ha, ?_, ?_⟩
      · simpa [List.map_append] using hids
      · simpa [List.length_append] using hlen

/-- Project a `GroupStep` path down to its underlying `WorkflowProgress.Path`. -/
theorem groupPath_board {bg0 bg : BoardGroup} (h : WorkflowProgress.Path GroupStep bg0 bg) :
    WorkflowProgress.Path (WorkflowProgress.Step true) bg0.board bg.board := by
  induction h with
  | nil => exact .nil _
  | cons e _ ih =>
    cases e with
    | board hb => exact .cons hb ih
    | attachSiblingReport _ => exact ih

/-- Lift a `WorkflowProgress.Path` on `bg.board` into a `GroupStep` path
preserving `bg.anchor` and `bg.siblings`. -/
theorem liftBoardPath {a : MemberEvidence} {sibs : List MemberEvidence}
    {b b' : WorkflowProgress.Board}
    (h : WorkflowProgress.Path (WorkflowProgress.Step true) b b') :
    WorkflowProgress.Path GroupStep ⟨b, a, sibs⟩ ⟨b', a, sibs⟩ := by
  induction h with
  | nil => exact .nil _
  | cons hb _ ih => exact .cons (.board hb) ih

/-- Whether every delivered sibling in `ms` satisfies the production 3-argument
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
Consumes `WorkflowProgress.outcomes bg.board`, projects ONLY the completed
(`.deliver`) siblings via `deliveredSiblings gs' bg.siblings` (excluding
withdrawn `.cancel` cards), requires `ev = ⟨bg.anchor, delivered⟩` directly
from the board's actual card snapshots (so both report flags and delivery
digests are deterministically derived from the board's completion snapshots),
checks `IssueWorkAdmission.ready`, `IssueAssessment.workAdmission`, anchor
`IssueAssessment.report`, and per-delivered-sibling 3-argument
`siblingInclusion` + `report`, and constructs the initial `Sys` carrying
`workSetOf ev` and `workVer = 1 + delivered.length` with `persisted = none`. -/
def admitFromBoard (gs : List WorkflowProgress.Goal) (bg : BoardGroup)
    (ev : GroupWorkEvidence) : Option Sys :=
  match WorkflowProgress.outcomes bg.board with
  | some (.deliver :: gs') =>
      let delivered := deliveredSiblings gs' bg.siblings
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
        (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission"
        [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = bg.anchor.taskID), ready]
      let anchorRepOk := IssueAssessment.accepts "report"
        [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank]
      if gs' = gs ∧ bg.siblings.length = gs.length ∧
          ev = ⟨bg.anchor, delivered⟩ ∧
          workOk = true ∧ anchorRepOk = true ∧
          allMembersAdmitted ev.anchor.taskID [ev.anchor.taskID] ev.siblings = true
      then some (initForWork (1 + delivered.length) (some (workSetOf ev)))
      else none
  | _ => none

/-- Constructive non-vacuity witness (PMQA-003): a real reachable non-empty
2-delivered-sibling group (`gs = [.deliver, .deliver]`) with large bound anchor
and sibling cards having distinct task IDs and non-blank reports completes via
`WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sib2] gs) bg'`,
satisfies the 3-argument `allMembersAdmitted` check, and is admitted by
`admitFromBoard` with `s0.workSet = some (workSetOf ⟨anchor, [sib1, sib2]⟩)`. -/
theorem nonempty_group_admissible :
    ∃ (bg' : BoardGroup) (s0 : Sys),
      let gs : List WorkflowProgress.Goal := [.deliver, .deliver]
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
      let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, some "sib1 report"⟩
      let sib2 : MemberEvidence := ⟨3, 103, true, 1, true, some "sib2 report"⟩
      WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sib2] gs) bg' ∧
      WorkflowProgress.outcomes bg'.board = some (.deliver :: gs) ∧
      allMembersAdmitted anchor.taskID [anchor.taskID] [sib1, sib2] = true ∧
      admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 ∧
      s0.workSet = some (workSetOf ⟨anchor, [sib1, sib2]⟩) := by
  let gs : List WorkflowProgress.Goal := [.deliver, .deliver]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
  let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, some "sib1 report"⟩
  let sib2 : MemberEvidence := ⟨3, 103, true, 1, true, some "sib2 report"⟩
  obtain ⟨b', hbpath, hbout, _⟩ :=
    IssueWorkAdmission.delivery_admits_issue_read gs (WorkflowProgress.initial (.deliver :: gs)) (.nil _)
  let bg' : BoardGroup := ⟨b', anchor, [sib1, sib2]⟩
  have hgpath : WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sib2] gs) bg' := liftBoardPath hbpath
  have hall : allMembersAdmitted anchor.taskID [anchor.taskID] [sib1, sib2] = true := by decide
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hadm : admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ =
      some (initForWork (1 + 2) (some (workSetOf ⟨anchor, [sib1, sib2]⟩))) := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
    have hrep : IssueAssessment.accepts "report" [anchor.isLarge, anchor.reportFound, anchor.reportNonblank] = true := by
      decide
    dsimp only
    rw [hready]
    simp [bg', anchor, sib1, sib2, gs, deliveredSiblings, hwa, hrep, hall]
  exact ⟨bg', initForWork (1 + 2) (some (workSetOf ⟨anchor, [sib1, sib2]⟩)),
    hgpath, hbout, hall, hadm, rfl⟩

/-- Mixed delivered + withdrawn group witness (PMQA-003): when a group has a
delivered anchor, one delivered sibling (`sib1`), and one withdrawn (`.cancel`)
large sibling (`sibWithdrawn`, with `report = none`), the reachable
`GroupStep` terminal state excludes `sibWithdrawn` from `deliveredSiblings` and
`WorkSetIdentity`, admits `⟨anchor, [sib1]⟩`, and rejects any `ev` that tries
to include `sibWithdrawn`. -/
theorem withdrawn_sibling_excluded_from_workset :
    ∃ (bg' : BoardGroup) (s0 : Sys),
      let gs : List WorkflowProgress.Goal := [.deliver, .cancel]
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
      let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, some "sib1 report"⟩
      let sibWithdrawn : MemberEvidence := ⟨3, 999, true, 1, true, none⟩
      WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sibWithdrawn] gs) bg' ∧
      WorkflowProgress.outcomes bg'.board = some (.deliver :: gs) ∧
      deliveredSiblings gs bg'.siblings = [sib1] ∧
      admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 ∧
      s0.workSet = some (workSetOf ⟨anchor, [sib1]⟩) ∧
      admitFromBoard gs bg' ⟨anchor, [sib1, sibWithdrawn]⟩ = none := by
  let gs : List WorkflowProgress.Goal := [.deliver, .cancel]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
  let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, some "sib1 report"⟩
  let sibWithdrawn : MemberEvidence := ⟨3, 999, true, 1, true, none⟩
  obtain ⟨b', hbpath, hbout, _⟩ :=
    IssueWorkAdmission.delivery_admits_issue_read gs (WorkflowProgress.initial (.deliver :: gs)) (.nil _)
  let bg' : BoardGroup := ⟨b', anchor, [sib1, sibWithdrawn]⟩
  have hgpath : WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sibWithdrawn] gs) bg' := liftBoardPath hbpath
  have hall : allMembersAdmitted anchor.taskID [anchor.taskID] [sib1] = true := by decide
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hadm : admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ =
      some (initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩))) := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
    have hrep : IssueAssessment.accepts "report" [anchor.isLarge, anchor.reportFound, anchor.reportNonblank] = true := by
      decide
    dsimp only
    rw [hready]
    simp [bg', anchor, sib1, sibWithdrawn, gs, deliveredSiblings, hwa, hrep, hall]
  have hrej : admitFromBoard gs bg' ⟨anchor, [sib1, sibWithdrawn]⟩ = none := by
    unfold admitFromBoard
    rw [hbout]
    simp [bg', anchor, sib1, sibWithdrawn, gs, deliveredSiblings]
  exact ⟨bg', initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩)),
    hgpath, hbout, rfl, hadm, rfl, hrej⟩

/-- Same-group report-completion witness with stale-digest negative control
(PMQA-003): on a single reachable group whose delivered large sibling initially
lacks `report.md` (`bgBefore`), BOTH the real board snapshot AND any forged
`evForged` claiming a report are REFUSED by `admitFromBoard`. After
`GroupStep.attachSiblingReport (some "sib1 report")` updates the snapshot on
the SAME group (`bgAfter`), the sibling's derived `deliveryDigest` strictly
changes (`sibWithReport.deliveryDigest ≠ sibMissing.deliveryDigest`),
`admitFromBoard` admits `bgAfter` with the new digest, and any `evStale`
carrying the old pre-report snapshot/digest is REFUSED (`= none`). -/
theorem same_group_report_completion_transitions_refused_to_admitted :
    ∃ (bgBefore bgAfter : BoardGroup) (s0 : Sys),
      let gs : List WorkflowProgress.Goal := [.deliver]
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
      let sibMissing : MemberEvidence := ⟨2, 102, true, 1, true, none⟩
      let sibWithReport : MemberEvidence := ⟨2, 102, true, 1, true, some "sib1 report"⟩
      WorkflowProgress.Path GroupStep (initGroup anchor [sibMissing] gs) bgBefore ∧
      admitFromBoard gs bgBefore ⟨bgBefore.anchor, deliveredSiblings gs bgBefore.siblings⟩ = none ∧
      admitFromBoard gs bgBefore ⟨anchor, [sibWithReport]⟩ = none ∧
      GroupStep bgBefore bgAfter ∧
      sibWithReport.deliveryDigest ≠ sibMissing.deliveryDigest ∧
      admitFromBoard gs bgAfter ⟨anchor, [sibMissing]⟩ = none ∧
      admitFromBoard gs bgAfter ⟨bgAfter.anchor, deliveredSiblings gs bgAfter.siblings⟩ = some s0 ∧
      s0.workSet = some (workSetOf ⟨anchor, [sibWithReport]⟩) := by
  let gs : List WorkflowProgress.Goal := [.deliver]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
  let sibMissing : MemberEvidence := ⟨2, 102, true, 1, true, none⟩
  let sibWithReport : MemberEvidence := ⟨2, 102, true, 1, true, some "sib1 report"⟩
  obtain ⟨b', hbpath, hbout, _⟩ :=
    IssueWorkAdmission.delivery_admits_issue_read gs (WorkflowProgress.initial (.deliver :: gs)) (.nil _)
  let bgBefore : BoardGroup := ⟨b', anchor, [sibMissing]⟩
  let bgAfter : BoardGroup := ⟨b', anchor, [sibWithReport]⟩
  have hreachBefore : WorkflowProgress.Path GroupStep (initGroup anchor [sibMissing] gs) bgBefore :=
    liftBoardPath hbpath
  have hrefReal : admitFromBoard gs bgBefore ⟨bgBefore.anchor, deliveredSiblings gs bgBefore.siblings⟩ = none := by
    unfold admitFromBoard
    rw [hbout]
    have hall : allMembersAdmitted 1 [1] [sibMissing] = false := by decide
    simp [bgBefore, anchor, sibMissing, gs, deliveredSiblings, hall]
  have hrefForged : admitFromBoard gs bgBefore ⟨anchor, [sibWithReport]⟩ = none := by
    unfold admitFromBoard
    rw [hbout]
    have hne : (⟨anchor, [sibWithReport]⟩ : GroupWorkEvidence) ≠ ⟨anchor, [sibMissing]⟩ := by decide
    simp [bgBefore, anchor, sibMissing, sibWithReport, gs, deliveredSiblings, hne]
  have hattach : GroupStep bgBefore bgAfter :=
    GroupStep.attachSiblingReport (before := []) (after := []) (m := sibMissing) (some "sib1 report")
  have hdigNe : sibWithReport.deliveryDigest ≠ sibMissing.deliveryDigest :=
    deliveryDigest_changes_on_report_attach sibMissing "sib1 report" rfl
  have hrefStaleAfter : admitFromBoard gs bgAfter ⟨anchor, [sibMissing]⟩ = none := by
    unfold admitFromBoard
    rw [hbout]
    have hne : (⟨anchor, [sibMissing]⟩ : GroupWorkEvidence) ≠ ⟨anchor, [sibWithReport]⟩ := by decide
    simp [bgAfter, anchor, sibMissing, sibWithReport, gs, deliveredSiblings, hne]
  have hallAfter : allMembersAdmitted 1 [1] [sibWithReport] = true := by decide
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hadmAfter : admitFromBoard gs bgAfter ⟨bgAfter.anchor, deliveredSiblings gs bgAfter.siblings⟩ =
      some (initForWork (1 + 1) (some (workSetOf ⟨anchor, [sibWithReport]⟩))) := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
    have hrep : IssueAssessment.accepts "report" [anchor.isLarge, anchor.reportFound, anchor.reportNonblank] = true := by
      decide
    dsimp only
    rw [hready]
    simp [bgAfter, anchor, sibWithReport, gs, deliveredSiblings, hwa, hrep, hallAfter]
  exact ⟨bgBefore, bgAfter, initForWork (1 + 1) (some (workSetOf ⟨anchor, [sibWithReport]⟩)),
    hreachBefore, hrefReal, hrefForged, hattach, hdigNe, hrefStaleAfter, hadmAfter, rfl⟩

/-- Negative control (PMQA-003): given ANY terminal `bgA` reached by Group A
(`WorkflowProgress.Path GroupStep (initGroup aA sibsA gs) bgA`), substituting
evidence `evB` from a different Group B of the EXACT same size (differing in
anchor or delivered sibling task IDs) is rejected by `admitFromBoard`. -/
theorem groupA_terminal_rejects_groupB_evidence (gs : List WorkflowProgress.Goal)
    (aA : MemberEvidence) (sibsA : List MemberEvidence) (bgA : BoardGroup)
    (hreachA : WorkflowProgress.Path GroupStep (initGroup aA sibsA gs) bgA)
    (evB : GroupWorkEvidence)
    (_hsameSize : evB.siblings.length = (deliveredSiblings gs sibsA).length)
    (hwrong : evB.anchor.taskID ≠ aA.taskID ∨
      evB.siblings.map (·.taskID) ≠ (deliveredSiblings gs sibsA).map (·.taskID)) :
    admitFromBoard gs bgA evB = none := by
  obtain ⟨ha, hids, _⟩ := groupPath_preserves_identities hreachA
  unfold admitFromBoard
  cases WorkflowProgress.outcomes bgA.board with
  | none => rfl
  | some xs =>
    cases xs with
    | nil => rfl
    | cons h tl =>
      cases h with
      | cancel => rfl
      | deliver =>
        by_cases hgs : tl = gs
        · subst hgs
          have hne : evB ≠ ⟨bgA.anchor, deliveredSiblings tl bgA.siblings⟩ := by
            intro heq
            rcases hwrong with haNe | hsNe
            · exact haNe (by rw [heq, ha]; rfl)
            · have hdelIds := deliveredSiblings_map_taskID tl bgA.siblings sibsA hids
              exact hsNe (by rw [heq]; exact hdelIds)
          simp [hne]
        · simp [hgs]

/-- Two admitted groups whose projected member identities or delivery digests
differ produce distinct initial `WorkSetIdentity` values. -/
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
completion report (`isLarge = true, report = none`), `admitFromBoard`
returns `none` even if the board completed delivery. -/
theorem missing_anchor_report_blocks_admission (gs : List WorkflowProgress.Goal)
    (bg : BoardGroup) (tid specDig anchorTid : Nat) (anchorBound : Bool)
    (siblings : List MemberEvidence) :
    admitFromBoard gs bg ⟨⟨tid, specDig, anchorBound, anchorTid, true, none⟩, siblings⟩ = none := by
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
        have hrep : IssueAssessment.accepts "report" [true, false, false] = false := by decide
        simp [MemberEvidence.reportFound, MemberEvidence.reportNonblank, hrep]

/-- Negative control (PMQA-003b): even when the anchor card has a valid
completion report AND the group completed delivery, if ANY delivered sibling
large card lacks its completion report (`isLarge = true, report = none`),
`allMembersAdmitted` rejects the work set and `admitFromBoard` returns `none`. -/
theorem missing_sibling_report_blocks_admission (gs : List WorkflowProgress.Goal)
    (bg : BoardGroup) (anchor : MemberEvidence)
    (before after : List MemberEvidence) (tid specDig anchorTid : Nat) (sibBound : Bool) :
    admitFromBoard gs bg
      ⟨anchor, before ++ [⟨tid, specDig, sibBound, anchorTid, true, none⟩] ++ after⟩ = none := by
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
        have hrep : IssueAssessment.accepts "report" [true, false, false] = false := by decide
        have hall : allMembersAdmitted anchor.taskID [anchor.taskID]
            (before ++ [⟨tid, specDig, sibBound, anchorTid, true, none⟩] ++ after) = false :=
          allMembersAdmitted_append_false anchor.taskID [anchor.taskID] before after _ hrep
        simp only [hall, Bool.false_eq_true, and_false, ↓reduceIte]

/-- Joint theorem coupling concrete reachable group delivery (`GroupStep` from
`initGroup a sibs gs`) to the authorized issue result workflow through
`admitFromBoard`:
1. Any reachable prefix `WorkflowProgress.Path GroupStep (initGroup a sibs gs) bg`
   completes via `WorkflowProgress.Path GroupStep bg bg'` with
   `WorkflowProgress.outcomes bg'.board = some (.deliver :: gs)`, preserving
   `bg'.anchor = a` and `bg'.siblings.map (·.taskID) = sibs.map (·.taskID)`.
2. `admitFromBoard` projects ONLY the delivered siblings
   `delivered := deliveredSiblings gs bg'.siblings` (excluding withdrawn
   `.cancel` siblings), derives both report flags and `deliveryDigest` from the
   actual board snapshots, checks `IssueWorkAdmission.ready`,
   `IssueAssessment.workAdmission`, anchor `IssueAssessment.report`, and every
   delivered sibling's 3-argument `siblingInclusion` + `report` to construct
   `s0 = initForWork (1 + delivered.length) (some (projectedWorkSet gs bg'))`
   with `durableReadBack p s0 = none`.
3. From `s0`, whenever the sourced inputs for `goal` are present (`¬ MissingInput`),
   real `ClientStep` commands (preserving `workVer`, `stateVer`, and `workSet`)
   reach `satisfies goal t` with independent durable read-back
   `durableReadBack p t = some store` whose
   `store.workSet = some (projectedWorkSet gs bg')`. -/
theorem joint_group_delivery_to_issue_outcome (gs : List WorkflowProgress.Goal)
    (a : MemberEvidence) (sibs : List MemberEvidence) (bg : BoardGroup)
    (prefixPath : WorkflowProgress.Path GroupStep (initGroup a sibs gs) bg)
    (hanchor : a.boundToIssue = true)
    (hanchorSelf : a.anchorTaskID = a.taskID)
    (hanchorRep : IssueAssessment.accepts "report" [a.isLarge, a.reportFound, a.reportNonblank] = true)
    (hsibLen : sibs.length = gs.length)
    (hsibAdm : allMembersAdmitted a.taskID [a.taskID] (deliveredSiblings gs bg.siblings) = true)
    (p : Params) (author : Nat) (body : String)
    (hp : HasRoom 5 p (initForWork (1 + (deliveredSiblings gs bg.siblings).length)
      (some (projectedWorkSet gs bg))))
    (goal : Outcome) (grant : Option UserGrant)
    (hinputs : ¬ MissingInput p author body goal grant
      (initForWork (1 + (deliveredSiblings gs bg.siblings).length) (some (projectedWorkSet gs bg)))) :
    ∃ (bg' : BoardGroup) (s0 t : Sys) (store : PersistedStore),
      let delivered := deliveredSiblings gs bg'.siblings
      WorkflowProgress.Path GroupStep bg bg' ∧
      WorkflowProgress.outcomes bg'.board = some (.deliver :: gs) ∧
      bg'.anchor = a ∧
      bg'.siblings.map (·.taskID) = sibs.map (·.taskID) ∧
      admitFromBoard gs bg' ⟨bg'.anchor, delivered⟩ = some s0 ∧
      s0.workSet = some (projectedWorkSet gs bg') ∧
      durableReadBack p s0 = none ∧
      Path (ClientStep p author body grant) s0 t ∧
      t.workVer = 1 + delivered.length ∧
      t.workSet = some (projectedWorkSet gs bg') ∧
      satisfies goal t ∧
      durableReadBack p t = some store ∧
      store.workSet = some (projectedWorkSet gs bg') ∧
      store.rev = t.rev ∧
      store.record = t.record ∧
      store.decisions = t.decisions := by
  obtain ⟨ha, hids, hlen0⟩ := groupPath_preserves_identities prefixPath
  have hbPrefix : WorkflowProgress.Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (.deliver :: gs)) bg.board := groupPath_board prefixPath
  obtain ⟨b', hbpath, hbout, _⟩ := IssueWorkAdmission.delivery_admits_issue_read gs bg.board hbPrefix
  let bg' : BoardGroup := ⟨b', bg.anchor, bg.siblings⟩
  have hgpath : WorkflowProgress.Path GroupStep bg bg' := by
    cases bg with
    | mk b anc sb => exact liftBoardPath hbpath
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  let s0 := initForWork (1 + (deliveredSiblings gs bg.siblings).length) (some (projectedWorkSet gs bg))
  have hadm : admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission"
        [bg'.anchor.boundToIssue, decide (bg'.anchor.anchorTaskID = bg'.anchor.taskID),
          IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header)] = true := by
      simp only [bg', ha, initGroup, hanchor, hanchorSelf, hready]; decide
    have hrep : IssueAssessment.accepts "report" [bg'.anchor.isLarge, bg'.anchor.reportFound, bg'.anchor.reportNonblank] = true := by
      dsimp [bg']; rw [ha]; exact hanchorRep
    have hlen : bg'.siblings.length = gs.length := by dsimp [bg']; rw [hlen0]; exact hsibLen
    have hall : allMembersAdmitted bg'.anchor.taskID [bg'.anchor.taskID] (deliveredSiblings gs bg'.siblings) = true := by
      dsimp [bg']; rw [ha]; exact hsibAdm
    dsimp only
    rw [hall]
    simp [s0, projectedWorkSet, bg', hlen, hwa, hrep]
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (grant := grant) (s := s0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he) hp goal hinputs
  obtain ⟨hwkT, _, _, hwsT⟩ := clientPath_preserves_versions htpath
  exact ⟨bg', s0, t, ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩,
    hgpath, hbout, ha, hids, hadm, rfl, durableReadBack_none_of_none p s0 rfl,
    htpath, hwkT, hwsT, hsat, hrb, hwsT, rfl, rfl, rfl⟩

/-- Equal-length report-edit witness (PMQA-003): amending an already-present
report on the same delivered large sibling with a different string of the EXACT
same length (`"Verified 12 cases.\n"` → `"Verified 13 cases.\n"`, both length
19) yields two independently admissible board snapshots whose persisted
`WorkSetIdentity` values are strictly distinct (`s1.workSet ≠ s2.workSet`). -/
theorem equal_length_report_edit_yields_distinct_workset :
    ∃ (bg1 bg2 : BoardGroup) (s1 s2 : Sys),
      let gs : List WorkflowProgress.Goal := [.deliver]
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
      let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, some "Verified 12 cases.\n"⟩
      let sib2 : MemberEvidence := ⟨2, 102, true, 1, true, some "Verified 13 cases.\n"⟩
      WorkflowProgress.Path GroupStep (initGroup anchor [sib1] gs) bg1 ∧
      GroupStep bg1 bg2 ∧
      admitFromBoard gs bg1 ⟨bg1.anchor, deliveredSiblings gs bg1.siblings⟩ = some s1 ∧
      admitFromBoard gs bg2 ⟨bg2.anchor, deliveredSiblings gs bg2.siblings⟩ = some s2 ∧
      s1.workSet = some (workSetOf ⟨anchor, [sib1]⟩) ∧
      s2.workSet = some (workSetOf ⟨anchor, [sib2]⟩) ∧
      s1.workSet ≠ s2.workSet := by
  let gs : List WorkflowProgress.Goal := [.deliver]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, some "anchor report"⟩
  let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, some "Verified 12 cases.\n"⟩
  let sib2 : MemberEvidence := ⟨2, 102, true, 1, true, some "Verified 13 cases.\n"⟩
  obtain ⟨b', hbpath, hbout, _⟩ :=
    IssueWorkAdmission.delivery_admits_issue_read gs (WorkflowProgress.initial (.deliver :: gs)) (.nil _)
  let bg1 : BoardGroup := ⟨b', anchor, [sib1]⟩
  let bg2 : BoardGroup := ⟨b', anchor, [sib2]⟩
  have hreach1 : WorkflowProgress.Path GroupStep (initGroup anchor [sib1] gs) bg1 := liftBoardPath hbpath
  have hstep12 : GroupStep bg1 bg2 :=
    GroupStep.attachSiblingReport (before := []) (after := []) (m := sib1) (some "Verified 13 cases.\n")
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
      (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hwa : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
  have hrep : IssueAssessment.accepts "report" [anchor.isLarge, anchor.reportFound, anchor.reportNonblank] = true := by
    decide
  have hall1 : allMembersAdmitted 1 [1] [sib1] = true := by decide
  have hall2 : allMembersAdmitted 1 [1] [sib2] = true := by decide
  have hadm1 : admitFromBoard gs bg1 ⟨bg1.anchor, deliveredSiblings gs bg1.siblings⟩ =
      some (initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩))) := by
    unfold admitFromBoard; rw [hbout]; dsimp only; rw [hready]
    simp [bg1, anchor, sib1, gs, deliveredSiblings, hwa, hrep, hall1]
  have hadm2 : admitFromBoard gs bg2 ⟨bg2.anchor, deliveredSiblings gs bg2.siblings⟩ =
      some (initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib2]⟩))) := by
    unfold admitFromBoard; rw [hbout]; dsimp only; rw [hready]
    simp [bg2, anchor, sib2, gs, deliveredSiblings, hwa, hrep, hall2]
  have hdiff : (initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩))).workSet ≠
      (initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib2]⟩))).workSet := by
    decide
  exact ⟨bg1, bg2, initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩)),
    initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib2]⟩)),
    hreach1, hstep12, hadm1, hadm2, rfl, rfl, hdiff⟩

def audited : List Lean.Name := [
  ``deliveryDigest_changes_on_report_attach,
  ``groupPath_preserves_identities,
  ``nonempty_group_admissible,
  ``withdrawn_sibling_excluded_from_workset,
  ``same_group_report_completion_transitions_refused_to_admitted,
  ``equal_length_report_edit_yields_distinct_workset,
  ``groupA_terminal_rejects_groupB_evidence,
  ``distinct_groups_yield_distinct_worksets,
  ``missing_anchor_report_blocks_admission,
  ``missing_sibling_report_blocks_admission,
  ``joint_group_delivery_to_issue_outcome
]

end KanderFormal.Proofs.IssueProviderJoint

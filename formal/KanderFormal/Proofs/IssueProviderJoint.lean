import KanderFormal.Proofs.IssueProviderProgress

/-! Joint coupling from `WorkflowProgress` group delivery to the authorized
issue result workflow: models concrete reachable group delivery via `GroupStep`
over `BoardGroup` starting from `initGroup a sibs gs` (locking the group's
anchor and sibling identities/digests across every delivery step), projects
ONLY the completed (`.deliver`) siblings from `WorkflowProgress.outcomes` into
`WorkSetIdentity` while excluding withdrawn (`.cancel`) siblings (mirroring
production `WorkSet.Excluded` and `ResultWork.combine()`), proves non-vacuous
admissibility for both a 2-delivered-sibling group and a mixed group with a
withdrawn sibling, proves negative controls for Group A terminal rejecting
same-size Group B evidence, missing anchor reports, and missing delivered
sibling large-card reports, proves distinct groups yield distinct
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

/-- Reachable group-delivery transition on `BoardGroup`: advances the
underlying `WorkflowProgress.Board` by `WorkflowProgress.Step true` while
preserving the concrete board-resident cards (`anchor`, `siblings`) created at
`initGroup`. -/
inductive GroupStep : BoardGroup → BoardGroup → Prop
  | board {b b' : WorkflowProgress.Board} {a : MemberEvidence} {sibs : List MemberEvidence}
      (h : WorkflowProgress.Step true b b') :
      GroupStep ⟨b, a, sibs⟩ ⟨b', a, sibs⟩

/-- Project only the completed (`.deliver`) siblings from the paired terminal
board outcomes `gs` and group sibling cards `ms`, excluding withdrawn
(`.cancel`) cards just as production `WorkSet.Excluded` excludes withdrawn
siblings from `WorkSet.Members()` and `ResultWork.combine()`. -/
def deliveredSiblings : List WorkflowProgress.Goal → List MemberEvidence → List MemberEvidence
  | [], _ => []
  | _, [] => []
  | .deliver :: gs, m :: ms => m :: deliveredSiblings gs ms
  | .cancel :: gs, _ :: ms => deliveredSiblings gs ms

/-- Extract the concrete `WorkSetIdentity` (anchor + sibling task IDs and
delivery digests) from group evidence. -/
def workSetOf (ev : GroupWorkEvidence) : WorkSetIdentity :=
  ⟨⟨ev.anchor.taskID, ev.anchor.deliveryDigest⟩,
    ev.siblings.map (fun m => ⟨m.taskID, m.deliveryDigest⟩)⟩

/-- Extract the concrete `WorkSetIdentity` projected from a `BoardGroup` and its
terminal sibling outcomes `gs` (anchor plus delivered siblings only; withdrawn
siblings are excluded). -/
def projectedWorkSet (gs : List WorkflowProgress.Goal) (bg : BoardGroup) : WorkSetIdentity :=
  workSetOf ⟨bg.anchor, deliveredSiblings gs bg.siblings⟩

/-- Every reachable `GroupStep` path preserves the group's concrete anchor and
sibling cards from `initGroup`. -/
theorem groupPath_preserves_members {bg0 bg : BoardGroup} (h : WorkflowProgress.Path GroupStep bg0 bg) :
    bg.anchor = bg0.anchor ∧ bg.siblings = bg0.siblings := by
  induction h with
  | nil => exact ⟨rfl, rfl⟩
  | cons e _ ih =>
    cases e
    exact ih

/-- Project a `GroupStep` path down to its underlying `WorkflowProgress.Path`. -/
theorem groupPath_board {bg0 bg : BoardGroup} (h : WorkflowProgress.Path GroupStep bg0 bg) :
    WorkflowProgress.Path (WorkflowProgress.Step true) bg0.board bg.board := by
  induction h with
  | nil => exact .nil _
  | cons e _ ih =>
    cases e with
    | board hb => exact .cons hb ih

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
withdrawn `.cancel` cards), verifies that `ev` matches the projected work set
(`workSetOf ev = workSetOf ⟨bg.anchor, delivered⟩`), checks
`IssueWorkAdmission.ready`, `IssueAssessment.workAdmission`, anchor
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
          workSetOf ev = workSetOf ⟨bg.anchor, delivered⟩ ∧
          ev.siblings.length = delivered.length ∧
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
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, true, true⟩
      let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, true, true⟩
      let sib2 : MemberEvidence := ⟨3, 103, true, 1, true, true, true⟩
      WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sib2] gs) bg' ∧
      WorkflowProgress.outcomes bg'.board = some (.deliver :: gs) ∧
      allMembersAdmitted anchor.taskID [anchor.taskID] [sib1, sib2] = true ∧
      admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 ∧
      s0.workSet = some (workSetOf ⟨anchor, [sib1, sib2]⟩) := by
  let gs : List WorkflowProgress.Goal := [.deliver, .deliver]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, true, true⟩
  let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, true, true⟩
  let sib2 : MemberEvidence := ⟨3, 103, true, 1, true, true, true⟩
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
    have hrep : IssueAssessment.accepts "report" [true, true, true] = true := by decide
    dsimp only
    rw [hready]
    simp [bg', anchor, sib1, sib2, gs, deliveredSiblings, hwa, hrep, hall]
  exact ⟨bg', initForWork (1 + 2) (some (workSetOf ⟨anchor, [sib1, sib2]⟩)),
    hgpath, hbout, hall, hadm, rfl⟩

/-- Mixed delivered + withdrawn group witness (PMQA-003): when a group has a
delivered anchor, one delivered sibling (`sib1`), and one withdrawn (`.cancel`)
large sibling (`sibWithdrawn`, even with `reportFound = false`), the reachable
`GroupStep` terminal state excludes `sibWithdrawn` from `deliveredSiblings` and
`WorkSetIdentity`, admits `⟨anchor, [sib1]⟩`, and rejects any `ev` that tries
to include `sibWithdrawn`. -/
theorem withdrawn_sibling_excluded_from_workset :
    ∃ (bg' : BoardGroup) (s0 : Sys),
      let gs : List WorkflowProgress.Goal := [.deliver, .cancel]
      let anchor : MemberEvidence := ⟨1, 101, true, 1, true, true, true⟩
      let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, true, true⟩
      let sibWithdrawn : MemberEvidence := ⟨3, 999, true, 1, true, false, false⟩
      WorkflowProgress.Path GroupStep (initGroup anchor [sib1, sibWithdrawn] gs) bg' ∧
      WorkflowProgress.outcomes bg'.board = some (.deliver :: gs) ∧
      deliveredSiblings gs bg'.siblings = [sib1] ∧
      admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 ∧
      s0.workSet = some (workSetOf ⟨anchor, [sib1]⟩) ∧
      admitFromBoard gs bg' ⟨anchor, [sib1, sibWithdrawn]⟩ = none := by
  let gs : List WorkflowProgress.Goal := [.deliver, .cancel]
  let anchor : MemberEvidence := ⟨1, 101, true, 1, true, true, true⟩
  let sib1 : MemberEvidence := ⟨2, 102, true, 1, true, true, true⟩
  let sibWithdrawn : MemberEvidence := ⟨3, 999, true, 1, true, false, false⟩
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
    have hrep : IssueAssessment.accepts "report" [true, true, true] = true := by decide
    dsimp only
    rw [hready]
    simp [bg', anchor, sib1, sibWithdrawn, gs, deliveredSiblings, hwa, hrep, hall]
  have hrej : admitFromBoard gs bg' ⟨anchor, [sib1, sibWithdrawn]⟩ = none := by
    unfold admitFromBoard
    rw [hbout]
    simp [bg', anchor, sib1, sibWithdrawn, gs, deliveredSiblings]
  exact ⟨bg', initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩)),
    hgpath, hbout, rfl, hadm, rfl, hrej⟩

/-- Negative control (PMQA-003): given ANY terminal `bgA` reached by Group A
(`WorkflowProgress.Path GroupStep (initGroup aA sibsA gs) bgA`), substituting
evidence `evB` from a different Group B of the EXACT same size
(`evB.siblings.length = (deliveredSiblings gs sibsA).length`,
`workSetOf evB ≠ workSetOf ⟨aA, deliveredSiblings gs sibsA⟩`) is rejected by
`admitFromBoard`. -/
theorem groupA_terminal_rejects_groupB_evidence (gs : List WorkflowProgress.Goal)
    (aA : MemberEvidence) (sibsA : List MemberEvidence) (bgA : BoardGroup)
    (hreachA : WorkflowProgress.Path GroupStep (initGroup aA sibsA gs) bgA)
    (evB : GroupWorkEvidence)
    (_hsameSize : evB.siblings.length = (deliveredSiblings gs sibsA).length)
    (hwrong : workSetOf evB ≠ workSetOf ⟨aA, deliveredSiblings gs sibsA⟩) :
    admitFromBoard gs bgA evB = none := by
  obtain ⟨ha, hsibs⟩ := groupPath_preserves_members hreachA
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
          have hws : workSetOf ⟨bgA.anchor, deliveredSiblings tl bgA.siblings⟩ =
              workSetOf ⟨aA, deliveredSiblings tl sibsA⟩ := by
            rw [ha, hsibs]; rfl
          simp [hws, hwrong]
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
completion report AND the group completed delivery, if ANY delivered sibling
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

/-- Joint theorem coupling concrete reachable group delivery (`GroupStep` from
`initGroup a sibs gs`) to the authorized issue result workflow through
`admitFromBoard`:
1. Any reachable prefix `WorkflowProgress.Path GroupStep (initGroup a sibs gs) bg`
   completes via `WorkflowProgress.Path GroupStep bg bg'` with
   `WorkflowProgress.outcomes bg'.board = some (.deliver :: gs)`, preserving
   `bg'.anchor = a` and `bg'.siblings = sibs`.
2. `admitFromBoard` projects ONLY the delivered siblings
   `delivered := deliveredSiblings gs sibs` (excluding withdrawn `.cancel`
   siblings), checks `IssueWorkAdmission.ready`, `IssueAssessment.workAdmission`,
   anchor `IssueAssessment.report`, and every delivered sibling's 3-argument
   `siblingInclusion` + `report` to construct
   `s0 = initForWork (1 + delivered.length) (some (workSetOf ⟨a, delivered⟩))`
   with `durableReadBack p s0 = none`.
3. From `s0`, whenever the sourced inputs for `goal` are present (`¬ MissingInput`),
   real `ClientStep` commands (preserving `workVer`, `stateVer`, and `workSet`)
   reach `satisfies goal t` with independent durable read-back
   `durableReadBack p t = some store` whose
   `store.workSet = some (workSetOf ⟨a, delivered⟩)`. -/
theorem joint_group_delivery_to_issue_outcome (gs : List WorkflowProgress.Goal)
    (a : MemberEvidence) (sibs : List MemberEvidence) (bg : BoardGroup)
    (prefixPath : WorkflowProgress.Path GroupStep (initGroup a sibs gs) bg)
    (hanchor : a.boundToIssue = true)
    (hanchorSelf : a.anchorTaskID = a.taskID)
    (hanchorRep : IssueAssessment.accepts "report" [a.isLarge, a.reportFound, a.reportNonblank] = true)
    (hsibLen : sibs.length = gs.length)
    (hsibAdm : allMembersAdmitted a.taskID [a.taskID] (deliveredSiblings gs sibs) = true)
    (p : Params) (author : Nat) (body : String)
    (hp : HasRoom 5 p (initForWork (1 + (deliveredSiblings gs sibs).length) (some (workSetOf ⟨a, deliveredSiblings gs sibs⟩))))
    (goal : Outcome) (grant : Option UserGrant)
    (hinputs : ¬ MissingInput p author body goal grant
      (initForWork (1 + (deliveredSiblings gs sibs).length) (some (workSetOf ⟨a, deliveredSiblings gs sibs⟩)))) :
    ∃ (bg' : BoardGroup) (s0 t : Sys) (store : PersistedStore),
      let delivered := deliveredSiblings gs sibs
      WorkflowProgress.Path GroupStep bg bg' ∧
      WorkflowProgress.outcomes bg'.board = some (.deliver :: gs) ∧
      projectedWorkSet gs bg' = workSetOf ⟨a, delivered⟩ ∧
      admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 ∧
      s0.workSet = some (workSetOf ⟨a, delivered⟩) ∧
      durableReadBack p s0 = none ∧
      Path (ClientStep p author body grant) s0 t ∧
      t.workVer = 1 + delivered.length ∧
      t.workSet = some (workSetOf ⟨a, delivered⟩) ∧
      satisfies goal t ∧
      durableReadBack p t = some store ∧
      store.workSet = some (workSetOf ⟨a, delivered⟩) ∧
      store.rev = t.rev ∧
      store.record = t.record ∧
      store.decisions = t.decisions := by
  obtain ⟨ha, hsibs⟩ := groupPath_preserves_members prefixPath
  have hbPrefix : WorkflowProgress.Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (.deliver :: gs)) bg.board := groupPath_board prefixPath
  obtain ⟨b', hbpath, hbout, _⟩ := IssueWorkAdmission.delivery_admits_issue_read gs bg.board hbPrefix
  let bg' : BoardGroup := ⟨b', bg.anchor, bg.siblings⟩
  have hgpath : WorkflowProgress.Path GroupStep bg bg' := by
    cases bg with
    | mk b anc sb => exact liftBoardPath hbpath
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  let delivered := deliveredSiblings gs sibs
  have hdel : deliveredSiblings gs bg'.siblings = delivered := by
    dsimp [bg', delivered]; rw [hsibs]; rfl
  have hws : projectedWorkSet gs bg' = workSetOf ⟨a, delivered⟩ := by
    unfold projectedWorkSet; dsimp [bg', delivered]; rw [ha, hsibs]; rfl
  let s0 := initForWork (1 + delivered.length) (some (workSetOf ⟨a, delivered⟩))
  have hadm : admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 := by
    unfold admitFromBoard
    rw [hbout]
    have hwa : IssueAssessment.accepts "workAdmission"
        [bg'.anchor.boundToIssue, decide (bg'.anchor.anchorTaskID = bg'.anchor.taskID),
          IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header)] = true := by
      simp only [bg', ha, initGroup, hanchor, hanchorSelf, hready]; decide
    have hrep : IssueAssessment.accepts "report" [bg'.anchor.isLarge, bg'.anchor.reportFound, bg'.anchor.reportNonblank] = true := by
      dsimp [bg']; rw [ha]; exact hanchorRep
    have hlen : bg'.siblings.length = gs.length := by dsimp [bg']; rw [hsibs]; exact hsibLen
    have hall : allMembersAdmitted bg'.anchor.taskID [bg'.anchor.taskID] (deliveredSiblings gs bg'.siblings) = true := by
      rw [hdel]; dsimp [bg']; rw [ha]; exact hsibAdm
    have hwsEv : workSetOf ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = workSetOf ⟨a, delivered⟩ := hws
    dsimp only
    rw [hall, hwsEv]
    simp [s0, hlen, hwa, hrep, hdel]
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (grant := grant) (s := s0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he) hp goal hinputs
  obtain ⟨hwkT, _, _, hwsT⟩ := clientPath_preserves_versions htpath
  exact ⟨bg', s0, t, ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩,
    hgpath, hbout, hws, hadm, rfl, durableReadBack_none_of_none p s0 rfl,
    htpath, hwkT, hwsT, hsat, hrb, hwsT, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``groupPath_preserves_members,
  ``nonempty_group_admissible,
  ``withdrawn_sibling_excluded_from_workset,
  ``groupA_terminal_rejects_groupB_evidence,
  ``distinct_groups_yield_distinct_worksets,
  ``missing_anchor_report_blocks_admission,
  ``missing_sibling_report_blocks_admission,
  ``joint_group_delivery_to_issue_outcome
]

end KanderFormal.Proofs.IssueProviderJoint

import KanderFormal.Proofs.IssueProviderProgress

namespace KanderFormal.Proofs.IssueProviderJoint

open KanderFormal IssueProviderModel IssueProviderInvariant IssueProviderProgress

structure MemberEvidence where
  taskID : Nat
  specDigest : Nat
  boundToIssue : Bool
  anchorTaskID : Nat
  isLarge : Bool
  report : Option String
  deriving DecidableEq, Repr

def MemberEvidence.reportFound (m : MemberEvidence) : Bool := m.report.isSome

def MemberEvidence.reportNonblank (m : MemberEvidence) : Bool :=
  match m.report with
  | some text => !(IssueDecisionProgress.consentRefKey text).isEmpty
  | none => false

def MemberEvidence.deliveryDigest (m : MemberEvidence) : Nat :=
  match m.report with
  | none => 2 * m.specDigest
  | some text => 2 * (m.specDigest + 1 + text.length) + 1

theorem deliveryDigest_changes_on_report_attach (m : MemberEvidence) (text : String)
    (hnone : m.report = none) :
    ({ m with report := some text } : MemberEvidence).deliveryDigest ≠ m.deliveryDigest := by
  simp only [MemberEvidence.deliveryDigest, hnone]; omega

structure GroupWorkEvidence where
  anchor : MemberEvidence
  siblings : List MemberEvidence
  deriving DecidableEq, Repr

structure BoardGroup where
  board : WorkflowProgress.Board
  anchor : MemberEvidence
  siblings : List MemberEvidence

def initGroup (anchor : MemberEvidence) (siblings : List MemberEvidence)
    (gs : List WorkflowProgress.Goal) : BoardGroup :=
  ⟨WorkflowProgress.initial (.deliver :: gs), anchor, siblings⟩

inductive GroupStep : BoardGroup → BoardGroup → Prop
  | board {b b' : WorkflowProgress.Board} {a : MemberEvidence} {sibs : List MemberEvidence}
      (h : WorkflowProgress.Step true b b') :
      GroupStep ⟨b, a, sibs⟩ ⟨b', a, sibs⟩
  | attachSiblingReport {b : WorkflowProgress.Board} {a : MemberEvidence}
      {before after : List MemberEvidence} {m : MemberEvidence}
      (report : Option String) :
      GroupStep ⟨b, a, before ++ [m] ++ after⟩ ⟨b, a, before ++ [{ m with report := report }] ++ after⟩

def deliveredSiblings : List WorkflowProgress.Goal → List MemberEvidence → List MemberEvidence
  | [], _ => []
  | _, [] => []
  | .deliver :: gs, m :: ms => m :: deliveredSiblings gs ms
  | .cancel :: gs, _ :: ms => deliveredSiblings gs ms

def workSetOf (ev : GroupWorkEvidence) : WorkSetIdentity :=
  ⟨⟨ev.anchor.taskID, ev.anchor.specDigest, ev.anchor.report⟩,
    ev.siblings.map (fun m => ⟨m.taskID, m.specDigest, m.report⟩)⟩

def projectedWorkSet (gs : List WorkflowProgress.Goal) (bg : BoardGroup) : WorkSetIdentity :=
  workSetOf ⟨bg.anchor, deliveredSiblings gs bg.siblings⟩

private theorem deliveredSiblings_map_taskID :
    ∀ (gs : List WorkflowProgress.Goal) (ms1 ms2 : List MemberEvidence),
      ms1.map (·.taskID) = ms2.map (·.taskID) →
      (deliveredSiblings gs ms1).map (·.taskID) = (deliveredSiblings gs ms2).map (·.taskID)
  | [], _, _, _ | _ :: _, [], [], _ => rfl
  | _ :: _, [], _ :: _, h | _ :: _, _ :: _, [], h => by cases h
  | .deliver :: gs, m1 :: ms1, m2 :: ms2, h => by
      simp only [List.map_cons, List.cons.injEq] at h
      simp only [deliveredSiblings, List.map_cons, h.1, deliveredSiblings_map_taskID gs ms1 ms2 h.2]
  | .cancel :: gs, _ :: ms1, _ :: ms2, h => by
      simp only [List.map_cons, List.cons.injEq] at h
      exact deliveredSiblings_map_taskID gs ms1 ms2 h.2

theorem groupPath_preserves_identities {bg0 bg : BoardGroup} (h : WorkflowProgress.Path GroupStep bg0 bg) :
    bg.anchor = bg0.anchor ∧ bg.siblings.map (·.taskID) = bg0.siblings.map (·.taskID) ∧
    bg.siblings.length = bg0.siblings.length := by
  induction h with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e _ ih =>
    cases e with
    | board _ => exact ih
    | attachSiblingReport _ => exact ⟨ih.1, by simpa [List.map_append] using ih.2.1, by simpa [List.length_append] using ih.2.2⟩

theorem groupPath_board {bg0 bg : BoardGroup} (h : WorkflowProgress.Path GroupStep bg0 bg) :
    WorkflowProgress.Path (WorkflowProgress.Step true) bg0.board bg.board := by
  induction h with
  | nil => exact .nil _
  | cons e _ ih => cases e with | board hb => exact .cons hb ih | attachSiblingReport _ => exact ih

theorem liftBoardPath {a : MemberEvidence} {sibs : List MemberEvidence}
    {b b' : WorkflowProgress.Board}
    (h : WorkflowProgress.Path (WorkflowProgress.Step true) b b') :
    WorkflowProgress.Path GroupStep ⟨b, a, sibs⟩ ⟨b', a, sibs⟩ := by
  induction h with | nil => exact .nil _ | cons hb _ ih => exact .cons (.board hb) ih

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
  | nil => simp [allMembersAdmitted, hrep]
  | cons x _ ih => simp only [List.cons_append, allMembersAdmitted, ih (x.taskID :: seen), Bool.and_false]

def admitFromBoard (gs : List WorkflowProgress.Goal) (bg : BoardGroup)
    (ev : GroupWorkEvidence) : Option Sys :=
  match WorkflowProgress.outcomes bg.board with
  | some (.deliver :: gs') =>
      let delivered := deliveredSiblings gs' bg.siblings
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission"
        [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = bg.anchor.taskID), ready]
      let anchorRepOk := IssueAssessment.accepts "report"
        [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank]
      if gs' = gs ∧ bg.siblings.length = gs.length ∧ ev = ⟨bg.anchor, delivered⟩ ∧
          workOk = true ∧ anchorRepOk = true ∧
          allMembersAdmitted ev.anchor.taskID [ev.anchor.taskID] ev.siblings = true
      then some (initForWork (1 + delivered.length) (some (workSetOf ev)))
      else none
  | _ => none

private theorem admitFromBoard_ok (gs : List WorkflowProgress.Goal) (b : WorkflowProgress.Board)
    (anchor : MemberEvidence) (sibs : List MemberEvidence)
    (hbout : WorkflowProgress.outcomes b = some (.deliver :: gs))
    (hlen : sibs.length = gs.length)
    (hbound : anchor.boundToIssue = true) (hself : anchor.anchorTaskID = anchor.taskID)
    (hrep : IssueAssessment.accepts "report" [anchor.isLarge, anchor.reportFound, anchor.reportNonblank] = true)
    (hall : allMembersAdmitted anchor.taskID [anchor.taskID] (deliveredSiblings gs sibs) = true) :
    admitFromBoard gs ⟨b, anchor, sibs⟩ ⟨anchor, deliveredSiblings gs sibs⟩ =
      some (initForWork (1 + (deliveredSiblings gs sibs).length) (some (workSetOf ⟨anchor, deliveredSiblings gs sibs⟩))) := by
  unfold admitFromBoard; rw [hbout]; dsimp only
  have hready : IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true := by
    rw [IssueWorkAdmission.anchor_controls_admission]; rfl
  have hwa : IssueAssessment.accepts "workAdmission" [true, true, true] = true := by decide
  simp [hready, hbound, hself, hwa, hrep, hlen, hall]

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
  have hall : allMembersAdmitted anchor.taskID [anchor.taskID] [sib1, sib2] = true := by decide
  exact ⟨bg', initForWork (1 + 2) (some (workSetOf ⟨anchor, [sib1, sib2]⟩)),
    liftBoardPath hbpath, hbout, hall,
    admitFromBoard_ok gs b' anchor [sib1, sib2] hbout rfl rfl rfl (by decide) hall, rfl⟩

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
  exact ⟨bg', initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩)),
    liftBoardPath hbpath, hbout, rfl,
    admitFromBoard_ok gs b' anchor [sib1, sibWithdrawn] hbout rfl rfl rfl (by decide) (by decide), rfl,
    by unfold admitFromBoard; rw [hbout]; simp [bg', anchor, sib1, sibWithdrawn, gs, deliveredSiblings]⟩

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
  have hne1 : (⟨anchor, [sibWithReport]⟩ : GroupWorkEvidence) ≠ ⟨anchor, [sibMissing]⟩ := by decide
  have hne2 : (⟨anchor, [sibMissing]⟩ : GroupWorkEvidence) ≠ ⟨anchor, [sibWithReport]⟩ := by decide
  have hall0 : allMembersAdmitted 1 [1] [sibMissing] = false := by decide
  exact ⟨bgBefore, bgAfter, initForWork (1 + 1) (some (workSetOf ⟨anchor, [sibWithReport]⟩)),
    liftBoardPath hbpath,
    by unfold admitFromBoard; rw [hbout]; simp [bgBefore, anchor, sibMissing, gs, deliveredSiblings, hall0],
    by unfold admitFromBoard; rw [hbout]; simp [bgBefore, anchor, sibMissing, sibWithReport, gs, deliveredSiblings, hne1],
    GroupStep.attachSiblingReport (before := []) (after := []) (m := sibMissing) (some "sib1 report"),
    deliveryDigest_changes_on_report_attach sibMissing "sib1 report" rfl,
    by unfold admitFromBoard; rw [hbout]; simp [bgAfter, anchor, sibMissing, sibWithReport, gs, deliveredSiblings, hne2],
    admitFromBoard_ok gs b' anchor [sibWithReport] hbout rfl rfl rfl (by decide) (by decide), rfl⟩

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
          have hne : evB ≠ ⟨bgA.anchor, deliveredSiblings tl bgA.siblings⟩ := fun heq =>
            hwrong.elim (fun haNe => haNe (by rw [heq, ha]; rfl))
              (fun hsNe => hsNe (by rw [heq]; exact deliveredSiblings_map_taskID tl bgA.siblings sibsA hids))
          simp [hne]
        · simp [hgs]

theorem distinct_groups_yield_distinct_worksets (gs : List WorkflowProgress.Goal)
    (bg1 bg2 : BoardGroup) (ev1 ev2 : GroupWorkEvidence) (s1 s2 : Sys)
    (h1 : admitFromBoard gs bg1 ev1 = some s1)
    (h2 : admitFromBoard gs bg2 ev2 = some s2)
    (hdiff : workSetOf ev1 ≠ workSetOf ev2) :
    s1.workSet ≠ s2.workSet := by
  unfold admitFromBoard at h1 h2
  split at h1
  · dsimp only at h1
    split at h1
    · split at h2
      · dsimp only at h2
        split at h2
        · cases h1; cases h2; exact fun heq => hdiff (Option.some.inj (by simpa [initForWork] using heq))
        · cases h2
      · cases h2
    · cases h1
  · cases h1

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
    | cons h _ =>
      cases h with
      | cancel => rfl
      | deliver =>
        have hrep : IssueAssessment.accepts "report" [true, false, false] = false := by decide
        simp [MemberEvidence.reportFound, MemberEvidence.reportNonblank, hrep]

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
    | cons h _ =>
      cases h with
      | cancel => rfl
      | deliver =>
        have hrep : IssueAssessment.accepts "report" [true, false, false] = false := by decide
        have hall := allMembersAdmitted_append_false anchor.taskID [anchor.taskID] before after
          ⟨tid, specDig, sibBound, anchorTid, true, none⟩ hrep
        simp only [hall, Bool.false_eq_true, and_false, ↓reduceIte]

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
  obtain ⟨b', hbpath, hbout, _⟩ := IssueWorkAdmission.delivery_admits_issue_read gs bg.board (groupPath_board prefixPath)
  let bg' : BoardGroup := ⟨b', bg.anchor, bg.siblings⟩
  let s0 := initForWork (1 + (deliveredSiblings gs bg.siblings).length) (some (projectedWorkSet gs bg))
  have hadm : admitFromBoard gs bg' ⟨bg'.anchor, deliveredSiblings gs bg'.siblings⟩ = some s0 :=
    admitFromBoard_ok gs b' bg.anchor bg.siblings hbout (hlen0.trans hsibLen)
      (ha ▸ hanchor) (ha ▸ hanchorSelf) (ha ▸ hanchorRep) (ha ▸ hsibAdm)
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (grant := grant) (s := s0) (.inl rfl) rfl rfl (fun _ _ he _ => by cases he) hp goal hinputs
  obtain ⟨hwkT, _, _, hwsT⟩ := clientPath_preserves_versions htpath
  exact ⟨bg', s0, t, ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩,
    by cases bg; exact liftBoardPath hbpath, hbout, ha, hids, hadm, rfl,
    durableReadBack_none_of_none p s0 rfl, htpath, hwkT, hwsT, hsat, hrb, hwsT, rfl, rfl, rfl⟩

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
  exact ⟨bg1, bg2, initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib1]⟩)),
    initForWork (1 + 1) (some (workSetOf ⟨anchor, [sib2]⟩)),
    liftBoardPath hbpath,
    GroupStep.attachSiblingReport (before := []) (after := []) (m := sib1) (some "Verified 13 cases.\n"),
    admitFromBoard_ok gs b' anchor [sib1] hbout rfl rfl rfl (by decide) (by decide),
    admitFromBoard_ok gs b' anchor [sib2] hbout rfl rfl rfl (by decide) (by decide),
    rfl, rfl, by decide⟩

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

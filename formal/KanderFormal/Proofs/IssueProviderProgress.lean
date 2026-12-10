import KanderFormal.Proofs.IssueProviderInvariant

/-! Authorized continuation suffixes from every reachable prefix (quantifying over
all five terminal outcomes, including reassessment after evidence changes and
multi-version history). -/
namespace KanderFormal.Proofs.IssueProviderProgress

open KanderFormal IssueProviderModel IssueProviderSafety IssueProviderInvariant

/-! ## Concrete authorized continuation lemmas -/

/-- Once an `acceptedInvisible` or `visible` publication is present, `inspect`
(preceded by `providerRevealPost` if still invisible) reconciles the uncertain
record to `published` with zero additional posts. -/
theorem settle_publication {p : Params} {author : Nat} {body : String}
    {s : Sys} {cid : Nat}
    (hst : s.record.st = 1) (hunc : s.record.unc = 1)
    (hp : s.postPending = some (.acceptedInvisible cid) ∨ s.postPending = some (.visible cid))
    (hcid : 0 < cid) (hbound : cid ≤ p "maxId")
    (hex : ∀ c ∈ s.existingComments, c.body ≠ body) (hroom : HasRoom 1 p s) :
    ∃ t, Path (Step p author body) s t ∧
      t.record.st = 2 ∧ t.record.cpos = true ∧ t.record.unc = 0 ∧ t.record.cid = cid ∧
      t.record.full = s.record.full ∧ t.remoteClosed = s.remoteClosed ∧
      t.stateVer = s.stateVer ∧ t.workVer = s.workVer ∧ t.rev = s.rev + 1 ∧
      t.record.nd = s.record.nd ∧ t.record.nf = s.record.nf ∧
      t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses ∧
      t.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)) ∧
      0 < t.rev ∧ durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
  have fromVis : ∀ (s1 : Sys), s1.record = s.record → s1.rev = s.rev → s1.workVer = s.workVer →
      s1.stateVer = s.stateVer → s1.remoteClosed = s.remoteClosed →
      s1.closePending = s.closePending → s1.decisions = s.decisions →
      s1.existingComments = s.existingComments →
      s1.providerPosts = s.providerPosts → s1.providerCloses = s.providerCloses →
      s1.postPending = some (.visible cid) →
      ∃ t, Step p author body s1 t ∧
        t.record.st = 2 ∧ t.record.cpos = true ∧ t.record.unc = 0 ∧ t.record.cid = cid ∧
        t.record.full = s.record.full ∧ t.remoteClosed = s.remoteClosed ∧
        t.stateVer = s.stateVer ∧ t.workVer = s.workVer ∧ t.rev = s.rev + 1 ∧
        t.record.nd = s.record.nd ∧ t.record.nf = s.record.nf ∧
        t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses ∧
        t.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)) ∧
        0 < t.rev ∧ durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
    intro s1 hrecEq hrevEq hwEq hsvEq hrcEq hcpEq hdecEq hexEq hppEq hpcEq hvis
    let r1 : IssueResult.Rq := { s1.record with iid := true, cw := s1.workVer }
    let r2 : IssueResult.Rq := { r1 with st := 2, cpos := true, unc := 0, cid := cid }
    have hread : step IssueResult.M p (IssueResult.enc s1.record)
        ⟨"read", [boolV true, boolV true, natV s1.workVer]⟩ = some (IssueResult.enc r1) :=
      read_ok (hwEq ▸ hroom.2.2.2.2.2.1) (by have := hroom.2.2.2.2.1; omega)
    have hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true := by
      simp [IssueProviderObservation.matches_iff, hcid]
    have hexNone : s1.existingComments.find? (IssueProviderObservation.commentMatches author body) = none := by
      rw [hexEq]; exact find_existing_none hex
    have hrec : IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
        (visibleListing author body s1) = some (IssueResult.enc r2) := by
      simp only [visibleListing, hvis, IssueProviderObservation.inspect, find_append_of_none hexNone, List.find?, hmatch]
      rw [IssueResult.step_reconcile p r1 (by dsimp [r1]; rw [hrecEq]; exact hroom.2.2.2.1)]
      have hne : cid ≠ 0 := Nat.ne_of_gt hcid
      simp [r1, r2, hrecEq, hst, hunc, hbound, hne]
    have hsave : saveRev p s1.rev := saveRev_of_le (by have := hroom.1; omega)
    let t : Sys :=
      { s1 with
        rev := s1.rev + 1, record := r2,
        decisions := s1.decisions.map (IssueDecisionProgress.reconcile p (currentObs s1)),
        postPending := none,
        closePending :=
          if visibleRemoteClosed s1 = true ∨
             !(s1.decisions.map (IssueDecisionProgress.reconcile p (currentObs s1))).any
                (fun e => decide (e.consent.version = versionTag s1.stateVer ∧ e.status.val = 2))
          then none else s1.closePending }
    have h2 : Step p author body s1 t := by
      have hr1st : r1.st = 1 := by simp [r1, hrecEq, hst]
      have hs := Step.inspect (p := p) (author := author) (body := body) (s := s1) (r1 := r1) (r2 := r2)
        hread (by simp [hr1st, hrec]) hsave
      simpa [t, r2] using hs
    have hobsEq : currentObs s1 = currentObs s := by
      simp only [currentObs, visibleRemoteClosed, hwEq, hsvEq, hrcEq, hcpEq]
      rfl
    exact ⟨t, h2, rfl, rfl, rfl, rfl, by simp [t, r2, r1, hrecEq], hrcEq, hsvEq, hwEq,
      by simp [t, hrevEq], by simp [t, r2, r1, hrecEq], by simp [t, r2, r1, hrecEq], hppEq, hpcEq,
      by simp [t, hdecEq, hobsEq], Nat.succ_pos _, durableReadBack_of_pos p t (Nat.succ_pos _)⟩
  rcases hp with hacc | hvis
  · let s1 := { s with postPending := some (.visible cid) }
    obtain ⟨t, h2, rest⟩ := fromVis s1 rfl rfl rfl rfl rfl rfl rfl rfl rfl rfl rfl
    exact ⟨t, .cons (Step.providerRevealPost hacc) (.single h2), rest⟩
  · obtain ⟨t, h2, rest⟩ := fromVis s rfl rfl rfl rfl rfl rfl rfl rfl rfl rfl hvis
    exact ⟨t, .single h2, rest⟩

/-- Once an `acceptedInvisible` close becomes visible at the provider, one
`providerRevealClose` + `inspect` settles the uncertain consent to
`observed-closed` (status 4) with zero additional close calls, achieving
`authorizedClose` with durable read-back. -/
theorem reveal_and_inspect_settles_close {p : Params} {author : Nat} {body : String} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
    (hclosed : s.remoteClosed = true) (hcp : s.closePending = some .acceptedInvisible)
    (hdec : hasUncertainCloseOn s.stateVer s.decisions) (hroom : HasRoom 1 p s) :
    ∃ t, Path (Step p author body) s t ∧
      satisfies .authorizedClose t ∧
      t.providerCloses = s.providerCloses ∧
      durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
  let s1 := { s with closePending := some .visible }
  have h1 : Step p author body s s1 := Step.providerRevealClose hcp
  let r1 : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
  have hread : step IssueResult.M p (IssueResult.enc s1.record)
      ⟨"read", [boolV true, boolV true, natV s1.workVer]⟩ = some (IssueResult.enc r1) :=
    read_ok hroom.2.2.2.2.2.1 (by have := hroom.2.2.2.2.1; dsimp [s1]; omega)
  have hnst1 : r1.st ≠ 1 := by rcases hpub with h | h <;> simp [r1, h]
  have hsave : saveRev p s1.rev := saveRev_of_le (by have := hroom.1; dsimp [s1]; omega)
  have hvis1 : visibleRemoteClosed s1 = true := by simp [visibleRemoteClosed, s1, hclosed]
  let ds' := s1.decisions.map (IssueDecisionProgress.reconcile p (currentObs s1))
  let t : Sys :=
    { s1 with
      rev := s1.rev + 1, record := r1, decisions := ds',
      postPending := if r1.st = 2 then none else s1.postPending, closePending := none }
  have h2 : Step p author body s1 t := by
    have hs := Step.inspect (p := p) (author := author) (body := body) (s := s1) (r1 := r1) (r2 := r1)
      hread (by simp [hnst1]) hsave
    simpa [t, ds', hvis1] using hs
  refine ⟨t, .cons h1 (.single h2), ?_, rfl, durableReadBack_of_pos p t (Nat.succ_pos _)⟩
  refine ⟨Nat.succ_pos _, hpub, hunc0, hclosed, by simp [visibleRemoteClosed, t, s1, hclosed], .inr ?_⟩
  obtain ⟨e, he, hveq, hst2⟩ := hdec
  refine ⟨IssueDecisionProgress.reconcile p (currentObs s1) e, List.mem_map_of_mem he, hveq, ?_⟩
  rw [IssueDecisionProgress.reconcile_status]
  simp [currentObs, hvis1, hst2]

/-- From any published/equivalent open state with `decisionOpenOn`, first
reassessing if `record.wk ≠ workVer` (after evidence change) and then applying
explicit human authorization reaches either `declined` (zero close calls) or
`authorizedClose` (one close call), with durable read-back. -/
theorem decide_from_published_open {p : Params} {author : Nat} {body : String} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hfull : s.record.full = true) (hunc0 : s.record.unc = 0)
    (hvis : visibleRemoteClosed s = false)
    (hopenDec : decisionOpenOn s.stateVer s.decisions)
    (hroom : HasRoom 3 p s) (wantClose : Bool) (ref : String) (href : ref.trimAscii.isEmpty = false) :
    ∃ t, Path (Step p author body) s t ∧
      satisfies (if wantClose then .authorizedClose else .declined) t ∧
      t.providerCloses = s.providerCloses + wantClose.toNat ∧
      durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
  have fromCurrent : ∀ (u : Sys), (u.record.st = 2 ∨ u.record.st = 3) → u.record.full = true →
      u.record.unc = 0 → u.record.wk = u.workVer → visibleRemoteClosed u = false →
      decisionOpenOn u.stateVer u.decisions → HasRoom 2 p u →
      ∃ t, Path (Step p author body) u t ∧
        satisfies (if wantClose then .authorizedClose else .declined) t ∧
        t.providerCloses = u.providerCloses + wantClose.toNat ∧
        durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
    intro u hpubU hfullU huncU hwkU hvisU hopenU hroomU
    let rRead : IssueResult.Rq := { u.record with iid := true, cw := u.workVer }
    have hread : step IssueResult.M p (IssueResult.enc u.record)
        ⟨"read", [boolV true, boolV true, natV u.workVer]⟩ = some (IssueResult.enc rRead) :=
      read_ok hroomU.2.2.2.2.2.1 (by have := hroomU.2.2.2.2.1; omega)
    have hdg : decide (rRead.wk = u.workVer) = true := by simp [rRead, hwkU]
    let q : IssueDecisionProgress.Request := ⟨(currentObs u).token, wantClose, ref, true⟩
    have hprior : ∀ d ∈ IssueDecisionProgress.current (currentObs u) u.decisions,
        IssueResultDecision.cls d true (!wantClose) = 0 := by
      intro d hd
      unfold IssueDecisionProgress.current at hd
      obtain ⟨e, he1, rfl⟩ := List.mem_map.mp hd
      obtain ⟨he, hf⟩ := List.mem_filter.mp he1
      have hveq : e.consent.version = versionTag u.stateVer := of_decide_eq_true hf
      rcases hopenU e he hveq with h1 | h6
      · rw [h1]; cases wantClose <;> decide
      · rw [h6]; cases wantClose <;> decide
    have hauth0 := IssueDecisionProgress.fresh_decision_appends p rRead (currentObs u) u.decisions q 1
      hpubU hfullU (by have := hroomU.2.1; dsimp [rRead]; omega) rfl hvisU href (by decide)
      (by have := hroomU.2.2.2.2.2.2.1; omega) hprior
    have hsd0 := IssueDecisionProgress.fresh_effect p rRead (currentObs u) u.decisions q 1
      hpubU hfullU (by have := hroomU.2.1; dsimp [rRead]; omega) rfl hvisU href (by decide)
      (by have := hroomU.2.2.2.2.2.2.1; omega) hprior
    have hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = u.workVer)) (currentObs u) u.decisions q 1 =
        some (IssueResult.enc { rRead with nd := rRead.nd + 1 }, IssueResultDecision.enc ⟨if wantClose then 2 else 1, 0, 1⟩) := by
      rw [hdg]; exact hauth0
    have hsd : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = u.workVer)) (currentObs u) u.decisions q 1 =
        some (u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q], wantClose) := by
      rw [hdg]; exact hsd0
    cases wantClose with
    | false =>
      have hsave : saveRev p u.rev := saveRev_of_le (by have := hroomU.1; omega)
      let t : Sys :=
        { u with
          rev := u.rev + 1, record := { rRead with nd := rRead.nd + 1 },
          decisions := u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q] }
      have hstep : Step p author body u t := Step.decideNo rfl hread hauth hsd hsave
      refine ⟨t, .single hstep, ?_, by simp [t], durableReadBack_of_pos p t (Nat.succ_pos _)⟩
      refine ⟨Nat.succ_pos _, hpubU, huncU, hvisU, ?_, ?_⟩
      · rintro ⟨e, he, hveq, hst2⟩
        rcases List.mem_append.mp he with he | he
        · rcases hopenU e he hveq with h1 | h6 <;> omega
        · simp [IssueDecisionProgress.freshEntry, q] at he; subst he; simp at hst2
      · exact ⟨IssueDecisionProgress.freshEntry (currentObs u) q, by simp [t], rfl, rfl⟩
    | true =>
      have hsave1 : saveRev p u.rev := saveRev_of_le (by have := hroomU.1; omega)
      have hsave2 : saveRev p (u.rev + 1) := saveRev_of_le (by have := hroomU.1; omega)
      let entry := IssueDecisionProgress.freshEntry (currentObs u) q
      let doneEntry : IssueDecisionProgress.Entry := { entry with status := ⟨3, by decide⟩ }
      have hsingle : updateLastDecision p ⟨"closeDone", []⟩ [entry] = some [doneEntry] := by
        have hst : entry.status.val = 2 := rfl
        simp only [updateLastDecision, hst]
        rw [IssueResultDecision.step_closeDone]
        rfl
      have hdone : updateLastDecision p ⟨"closeDone", []⟩ (u.decisions ++ [entry]) =
          some (u.decisions ++ [doneEntry]) :=
        updateLastDecision_append p ⟨"closeDone", []⟩ u.decisions entry doneEntry hsingle
      let t : Sys :=
        { u with
          rev := u.rev + 2, record := { rRead with nd := rRead.nd + 1 },
          decisions := u.decisions ++ [doneEntry], remoteClosed := true, closePending := none,
          providerCloses := u.providerCloses + 1 }
      have hstep : Step p author body u t := Step.decideYesClose rfl hread hauth hsd hsave1 hdone hsave2
      refine ⟨t, .single hstep, ?_, rfl, durableReadBack_of_pos p t (by dsimp [t]; omega)⟩
      refine ⟨by dsimp [t]; omega, hpubU, huncU, rfl, rfl, .inl ⟨doneEntry, by simp [t], rfl, rfl⟩⟩
  by_cases hwk : s.record.wk = s.workVer
  · exact fromCurrent s hpub hfull hunc0 hwk hvis hopenDec
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
  · -- Evidence changed since publication: reassess first to re-bind `wk := workVer`.
    let rRead : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
    have hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead) :=
      read_ok hroom.2.2.2.2.2.1 (by have := hroom.2.2.2.2.1; omega)
    let rRe : IssueResult.Rq := { rRead with wk := s.workVer }
    have hre : step IssueResult.M p (IssueResult.enc rRead) ⟨"reassess", []⟩ = some (IssueResult.enc rRe) := by
      rw [IssueResult.step_reassess p rRead (by have := hroom.2.2.2.2.1; dsimp [rRead]; omega)]
      simp [rRead, rRe, hunc0, hpub]
    have hsave : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
    let sRe : Sys := { s with rev := s.rev + 1, record := rRe }
    have hstepRe : Step p author body s sRe := Step.reassess hread hre hsave
    obtain ⟨t, ht, hsat, hcl, hrb⟩ := fromCurrent sRe hpub hfull hunc0 rfl hvis hopenDec
      ⟨by have := hroom.1; dsimp [sRe]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
    exact ⟨t, .cons hstepRe ht, hsat, hcl, hrb⟩

/-- From any clean (initial or definitely rejected) state, authorized commands
reach ANY of the five intended terminal outcomes with durable server read-back.
For `equivalentOnly`, a pre-existing equivalent comment must first be observed
in `visibleListing` (here via `providerExternalComment`). -/
theorem authorized_progress_from_clean {p : Params} {author : Nat} {body : String} {s : Sys}
    (hclean : s.record.st = 0 ∨ s.record.st = 4) (hunc0 : s.record.unc = 0)
    (hopen : s.remoteClosed = false) (hvis : visibleRemoteClosed s = false)
    (hopenDec : decisionOpenOn s.stateVer s.decisions)
    (hroom : HasRoom 5 p s) (goal : Outcome) (ref : String) (href : ref.trimAscii.isEmpty = false) :
    ∃ t, Path (Step p author body) s t ∧
      satisfies goal t ∧
      durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
  let rRead : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
  have hread : step IssueResult.M p (IssueResult.enc s.record)
      ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead) :=
    read_ok hroom.2.2.2.2.2.1 (by have := hroom.2.2.2.2.1; omega)
  have h1id : 1 ≤ p "maxId" := by have := hroom.2.2.2.2.2.2.1; omega
  have h1n : 1 ≤ p "maxN" := by have := hroom.2.2.2.2.2.2.2; omega
  have hcw : rRead.cw ≤ p "maxId" := by have := hroom.2.2.2.2.1; dsimp [rRead]; omega
  let rInt : IssueResult.Rq :=
    { rRead with
      st := 1, unc := 1, full := true, met := true, cpos := false, nd := 0,
      bod := 1, cid := 0, chk := 1, wk := s.workVer, sound := true }
  have hint : step IssueResult.M p (IssueResult.enc rRead)
      ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
      some (IssueResult.enc rInt) := by
    rw [IssueResult.step_intent p rRead hcw]
    simp [rRead, rInt, h1id, h1n, hunc0, hclean]
  let rPub : IssueResult.Rq := { rInt with st := 2, cpos := true, unc := 0, cid := 1 }
  have hpub : step IssueResult.M p (IssueResult.enc rInt)
      ⟨"publish", [boolV true, natV 1]⟩ = some (IssueResult.enc rPub) := by
    rw [IssueResult.step_publish p rInt h1n]
    simp [rInt, rPub, h1id]
  have hsave1 : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
  have hsave2 : saveRev p (s.rev + 1) := saveRev_of_le (by have := hroom.1; omega)
  let sPub : Sys :=
    { s with rev := s.rev + 2, record := rPub, postPending := none, providerPosts := s.providerPosts + 1 }
  have hstepPub : Step p author body s sPub :=
    Step.applyPublish (cid := 1) hread hint hsave1 (by decide)
      (by simp [IssueProviderObservation.matches_iff]) hpub hsave2
  have hroomPub : HasRoom 3 p sPub := by
    obtain ⟨a, b, c, d, e, f, g, h⟩ := hroom
    refine ⟨by dsimp [sPub]; omega, by dsimp [sPub, rPub, rInt, rRead]; omega, c,
      by dsimp [sPub, rPub]; omega, e, f, g, h⟩
  cases goal with
  | publishedOnly =>
    exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, rfl, rfl, rfl⟩,
      durableReadBack_of_pos p sPub (by dsimp [sPub]; omega)⟩
  | equivalentOnly =>
    let eqComment : IssueProviderObservation.Comment := ⟨1, author, body ++ "-eq"⟩
    have hnonce : eqComment.body ≠ body := by
      intro heq
      have hl := congrArg (fun x : String => x.toList.length) heq
      simp [eqComment, String.toList_append] at hl
    let sObs : Sys := { s with existingComments := s.existingComments ++ [eqComment] }
    have hstepObs : Step p author body s sObs := Step.providerExternalComment (Nat.succ_pos 0) h1id hnonce
    let rEq : IssueResult.Rq :=
      { rRead with
        st := 3, cpos := true, full := true, met := true, nd := 0,
        bod := 1, cid := 1, chk := 1, wk := s.workVer, sound := true }
    have heq : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rEq) := by
      rw [IssueResult.step_equivalent p rRead hcw]
      simp [rRead, rEq, h1id, hunc0, hclean]
    have hvisEq : ∃ c ∈ visibleListing author body sObs, c.id = 1 ∧ 0 < 1 :=
      ⟨eqComment, by simp [visibleListing, sObs], rfl, by decide⟩
    let sEq : Sys := { sObs with rev := sObs.rev + 1, record := rEq, postPending := none }
    have hstepEq : Step p author body sObs sEq := Step.applyEquivalent (cid := 1) hread hvisEq heq hsave1
    exact ⟨sEq, .cons hstepObs (.single hstepEq), ⟨Nat.succ_pos _, rfl, rfl, hunc0⟩,
      durableReadBack_of_pos p sEq (Nat.succ_pos _)⟩
  | declined =>
    obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
      (s := sPub) (.inl rfl) rfl rfl hvis hopenDec hroomPub false ref href
    exact ⟨t, .cons hstepPub ht, hsat, hrb⟩
  | authorizedClose =>
    obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
      (s := sPub) (.inl rfl) rfl rfl hvis hopenDec hroomPub true ref href
    exact ⟨t, .cons hstepPub ht, hsat, hrb⟩
  | remoteAlreadyClosed =>
    let sClosed : Sys := { sPub with remoteClosed := true, stateVer := sPub.stateVer + 1, closePending := none }
    have hcl : Step p author body sPub sClosed := Step.remoteCloseExternal hopen
    exact ⟨sClosed, .cons hstepPub (.single hcl), ⟨by dsimp [sClosed, sPub]; omega, .inl rfl, rfl, rfl, rfl⟩,
      durableReadBack_of_pos p sClosed (by dsimp [sClosed, sPub]; omega)⟩

/-! ## Universal reachable-prefix progress theorem -/

/-- Universal prefix-to-authorized-suffix theorem: for EVERY prefix `s`
reachable from `init` via production transitions (including restarts, CAS
conflicts, evidence changes, definite rejections, reopens, and multi-version
history), and for EVERY fixed outcome (`publishedOnly`, `equivalentOnly`,
`declined`, `authorizedClose`, `remoteAlreadyClosed`), either:
1. `s` is blocked on an unobservable `beforePost` cut (`st = 1, postPending = some .beforePost`),
2. `s` is blocked on an unobservable `beforeClose` cut (`closePending = some .beforeClose`),
3. Or there exists a concrete finite path of authorized production commands
   from `s` to a terminal state `t` satisfying `goal`, preserving every prior
   close consent and prior version record monotonically, with verified durable read-back. -/
theorem reachable_prefix_classified_progress {p : Params} {author : Nat} {body ref : String}
    (href : ref.trimAscii.isEmpty = false) {s : Sys}
    (hreach : Path (Step p author body) init s) (hroom : HasRoom 7 p s)
    (goal : Outcome) :
    (s.record.st = 1 ∧ s.postPending = some .beforePost) ∨
    (s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
    (∃ t, Path (Step p author body) s t ∧
      satisfies goal t ∧
      durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) ∧
      s.decisions.map IssueDecisionProgress.Entry.consent <+: t.decisions.map IssueDecisionProgress.Entry.consent ∧
      s.priorRecords <+: t.priorRecords) := by
  have inv := reachable_sys_inv hreach
  have finishPub : ∀ {u : Sys}, SysInv p body u → (u.record.st = 2 ∨ u.record.st = 3) → HasRoom 5 p u →
      (u.remoteClosed = false ∧ u.closePending = some .beforeClose ∧ hasUncertainCloseOn u.stateVer u.decisions) ∨
      ∃ t, Path (Step p author body) u t ∧ satisfies goal t ∧
        durableReadBack p t = some (t.rev, t.priorRecords, t.record, t.decisions) := by
    intro u invU hpubU hroomU
    obtain ⟨hunc0, hcpos, hfull, hrevPos⟩ := invU.pubFacts hpubU
    cases goal with
    | publishedOnly =>
      rcases hpubU with h2 | h3
      · exact .inr ⟨u, .nil u, ⟨hrevPos, h2, hcpos, hunc0⟩, durableReadBack_of_pos p u hrevPos⟩
      · right
        have h1id : 1 ≤ p "maxId" := by have := hroomU.2.2.2.2.2.2.1; omega
        have h1n : 1 ≤ p "maxN" := by have := hroomU.2.2.2.2.2.2.2; omega
        let uNew : Sys :=
          { u with
            priorRecords := u.priorRecords ++ [u.record]
            record := IssueProviderObservation.freshRecord
            postPending := none
            workVer := u.workVer + 1 }
        have hstepNew : Step p author body u uNew := Step.newWorkVersion (.inr h3) hunc0 hroomU.2.2.2.2.1
        let rRead : IssueResult.Rq := { uNew.record with iid := true, cw := uNew.workVer }
        have hread : step IssueResult.M p (IssueResult.enc uNew.record)
            ⟨"read", [boolV true, boolV true, natV uNew.workVer]⟩ = some (IssueResult.enc rRead) :=
          read_ok (by dsimp [uNew]; omega) hroomU.2.2.2.2.1
        let rInt : IssueResult.Rq :=
          { rRead with
            st := 1, unc := 1, full := true, met := true, cpos := false, nd := 0,
            bod := 1, cid := 0, chk := 1, wk := uNew.workVer, sound := true }
        have hint : step IssueResult.M p (IssueResult.enc rRead)
            ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
            some (IssueResult.enc rInt) := by
          rw [IssueResult.step_intent p rRead hroomU.2.2.2.2.1]
          simp [rRead, rInt, uNew, IssueProviderObservation.freshRecord, h1id, h1n]
        let rPub : IssueResult.Rq := { rInt with st := 2, cpos := true, unc := 0, cid := 1 }
        have hpubStep : step IssueResult.M p (IssueResult.enc rInt)
            ⟨"publish", [boolV true, natV 1]⟩ = some (IssueResult.enc rPub) := by
          rw [IssueResult.step_publish p rInt h1n]; simp [rInt, rPub, h1id]
        have hsave1 : saveRev p uNew.rev := saveRev_of_le (by have := hroomU.1; dsimp [uNew]; omega)
        have hsave2 : saveRev p (uNew.rev + 1) := saveRev_of_le (by have := hroomU.1; dsimp [uNew]; omega)
        let t : Sys :=
          { uNew with rev := uNew.rev + 2, record := rPub, postPending := none, providerPosts := uNew.providerPosts + 1 }
        have hstepPub : Step p author body uNew t :=
          Step.applyPublish (cid := 1) hread hint hsave1 (by decide)
            (by simp [IssueProviderObservation.matches_iff]) hpubStep hsave2
        exact ⟨t, .cons hstepNew (.single hstepPub), ⟨by dsimp [t, uNew]; omega, rfl, rfl, rfl⟩,
          durableReadBack_of_pos p t (by dsimp [t, uNew]; omega)⟩
    | equivalentOnly =>
      rcases hpubU with h2 | h3
      · right
        have h1id : 1 ≤ p "maxId" := by have := hroomU.2.2.2.2.2.2.1; omega
        let uNew : Sys :=
          { u with
            priorRecords := u.priorRecords ++ [u.record]
            record := IssueProviderObservation.freshRecord
            postPending := none
            workVer := u.workVer + 1 }
        have hstepNew : Step p author body u uNew := Step.newWorkVersion (.inl h2) hunc0 hroomU.2.2.2.2.1
        let eqComment : IssueProviderObservation.Comment := ⟨1, author, body ++ "-eq"⟩
        have hnonce : eqComment.body ≠ body := by
          intro heq; have hl := congrArg (fun x : String => x.toList.length) heq; simp [eqComment, String.toList_append] at hl
        let uObs : Sys := { uNew with existingComments := uNew.existingComments ++ [eqComment] }
        have hstepObs : Step p author body uNew uObs := Step.providerExternalComment (Nat.succ_pos 0) h1id hnonce
        let rRead : IssueResult.Rq := { uObs.record with iid := true, cw := uObs.workVer }
        have hread : step IssueResult.M p (IssueResult.enc uObs.record)
            ⟨"read", [boolV true, boolV true, natV uObs.workVer]⟩ = some (IssueResult.enc rRead) :=
          read_ok (by dsimp [uObs, uNew]; omega) hroomU.2.2.2.2.1
        let rEq : IssueResult.Rq :=
          { rRead with
            st := 3, cpos := true, full := true, met := true, nd := 0,
            bod := 1, cid := 1, chk := 1, wk := uObs.workVer, sound := true }
        have heq : step IssueResult.M p (IssueResult.enc rRead)
            ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV 1, natV 1, boolV true]⟩ =
            some (IssueResult.enc rEq) := by
          rw [IssueResult.step_equivalent p rRead hroomU.2.2.2.2.1]
          simp [rRead, rEq, uObs, uNew, IssueProviderObservation.freshRecord, h1id]
        have hvisEq : ∃ c ∈ visibleListing author body uObs, c.id = 1 ∧ 0 < 1 :=
          ⟨eqComment, by simp [visibleListing, uObs], rfl, by decide⟩
        have hsave1 : saveRev p uObs.rev := saveRev_of_le (by have := hroomU.1; dsimp [uObs, uNew]; omega)
        let t : Sys := { uObs with rev := uObs.rev + 1, record := rEq, postPending := none }
        have hstepEq : Step p author body uObs t := Step.applyEquivalent (cid := 1) hread hvisEq heq hsave1
        exact ⟨t, .cons hstepNew (.cons hstepObs (.single hstepEq)), ⟨Nat.succ_pos _, rfl, rfl, rfl⟩,
          durableReadBack_of_pos p t (Nat.succ_pos _)⟩
      · exact .inr ⟨u, .nil u, ⟨hrevPos, h3, hcpos, hunc0⟩, durableReadBack_of_pos p u hrevPos⟩
    | declined =>
      cases hrc : u.remoteClosed with
      | false =>
        rcases invU.openDecisions hrc with hdopen | ⟨hbp, huncC⟩
        · right
          have hvis : visibleRemoteClosed u = false := by
            unfold visibleRemoteClosed; cases u.closePending with | none => simp [hrc] | some ce => cases ce <;> simp [hrc]
          obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
            (s := u) hpubU hfull hunc0 hvis hdopen
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
            false ref href
          exact ⟨t, ht, hsat, hrb⟩
        · exact .inl ⟨rfl, hbp, huncC⟩
      | true =>
        right
        let uOpen := { u with remoteClosed := false, stateVer := u.stateVer + 1, closePending := none }
        have hinvOpen := step_preserves_inv invU (Step.remoteReopen (p := p) (author := author) (body := body) hrc)
        have hdopen : decisionOpenOn uOpen.stateVer uOpen.decisions := by
          rcases hinvOpen.openDecisions rfl with hd | ⟨hbp, _⟩
          · exact hd
          · simp at hbp
        obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
          (s := uOpen) hpubU hfull hunc0 rfl hdopen
          ⟨by have := hroomU.1; dsimp [uOpen]; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
            hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
          false ref href
        exact ⟨t, .cons (Step.remoteReopen hrc) ht, hsat, hrb⟩
    | authorizedClose =>
      cases hrc : u.remoteClosed with
      | false =>
        rcases invU.openDecisions hrc with hdopen | ⟨hbp, huncC⟩
        · right
          have hvis : visibleRemoteClosed u = false := by
            unfold visibleRemoteClosed; cases u.closePending with | none => simp [hrc] | some ce => cases ce <;> simp [hrc]
          obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
            (s := u) hpubU hfull hunc0 hvis hdopen
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
            true ref href
          exact ⟨t, ht, hsat, hrb⟩
        · exact .inl ⟨rfl, hbp, huncC⟩
      | true =>
        right
        rcases invU.closedDecisions hrc with ⟨hacc, huncC⟩ | _
        · have hroom1 : HasRoom 1 p u :=
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
          obtain ⟨t, ht, hsat, _, hrb⟩ := reveal_and_inspect_settles_close hpubU hunc0 hrc hacc huncC hroom1
          exact ⟨t, ht, hsat, hrb⟩
        · let uOpen := { u with remoteClosed := false, stateVer := u.stateVer + 1, closePending := none }
          have hinvOpen := step_preserves_inv invU (Step.remoteReopen (p := p) (author := author) (body := body) hrc)
          have hdopen : decisionOpenOn uOpen.stateVer uOpen.decisions := by
            rcases hinvOpen.openDecisions rfl with hd | ⟨hbp, _⟩
            · exact hd
            · simp at hbp
          obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
            (s := uOpen) hpubU hfull hunc0 rfl hdopen
            ⟨by have := hroomU.1; dsimp [uOpen]; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
            true ref href
          exact ⟨t, .cons (Step.remoteReopen hrc) ht, hsat, hrb⟩
    | remoteAlreadyClosed =>
      cases hrc : u.remoteClosed with
      | false =>
        rcases invU.openDecisions hrc with _ | ⟨hbp, huncC⟩
        · right
          let uCl := { u with remoteClosed := true, stateVer := u.stateVer + 1, closePending := none }
          exact ⟨uCl, .single (Step.remoteCloseExternal hrc), ⟨hrevPos, hpubU, hunc0, rfl, rfl⟩,
            durableReadBack_of_pos p uCl hrevPos⟩
        · exact .inl ⟨rfl, hbp, huncC⟩
      | true =>
        right
        rcases invU.closedDecisions hrc with ⟨hacc, huncC⟩ | hvisT
        · have hroom1 : HasRoom 1 p u :=
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
          obtain ⟨t, ht, hsat, _, hrb⟩ := reveal_and_inspect_settles_close hpubU hunc0 hrc hacc huncC hroom1
          exact ⟨t, ht, ⟨hsat.1, hsat.2.1, hsat.2.2.1, hsat.2.2.2.1, hsat.2.2.2.2.1⟩, hrb⟩
        · exact ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hrc, hvisT⟩, durableReadBack_of_pos p u hrevPos⟩
  -- Dispatch on the record status of the reachable prefix `s`.
  rcases inv.stBound with hst0 | hst1 | hst2 | hst3 | hst4
  · -- Clean initial record (`st = 0`).
    have hunc0 := (inv.cleanNoUnc (.inl hst0)).1
    cases hrc : s.remoteClosed with
    | false =>
      rcases inv.openDecisions hrc with hdopen | ⟨hbp, huncC⟩
      · right; right
        have hvis : visibleRemoteClosed s = false := by
          unfold visibleRemoteClosed
          cases s.closePending with | none => simp [hrc] | some ce => cases ce <;> simp [hrc]
        obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inl hst0) hunc0 hrc hvis hdopen
          ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
            hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          goal ref href
        have hp := path_preserves_consents_and_rev ht
        exact ⟨t, ht, hsat, hrb, hp.1, hp.2.1⟩
      · exact .inr (.inl ⟨rfl, hbp, huncC⟩)
    | true =>
      right; right
      let sOpen := { s with remoteClosed := false, stateVer := s.stateVer + 1, closePending := none }
      have hinvOpen := step_preserves_inv inv (Step.remoteReopen (p := p) (author := author) (body := body) hrc)
      have hdopen : decisionOpenOn sOpen.stateVer sOpen.decisions := by
        rcases hinvOpen.openDecisions rfl with hd | ⟨hbp, _⟩
        · exact hd
        · simp at hbp
      obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (s := sOpen) (.inl hst0) hunc0 rfl rfl hdopen
        ⟨by have := hroom.1; dsimp [sOpen]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
          hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
        goal ref href
      have hfullPath := Path.cons (Step.remoteReopen hrc) ht
      have hp := path_preserves_consents_and_rev hfullPath
      exact ⟨t, hfullPath, hsat, hrb, hp.1, hp.2.1⟩
  · -- Uncertain publication (`st = 1`).
    obtain ⟨hunc1, _, hpp1⟩ := inv.uncPost hst1
    rcases hpp1 with hbp | ⟨cid, hcid, hbound, haccOrVis⟩
    · exact .inl ⟨hst1, hbp⟩
    · obtain ⟨u, huPath, hust2, _, huUnc0, _, _, huRc, huSv, huWv, huRev, huNd, huNf, _, _, huDec, _, _⟩ :=
        settle_publication hst1 hunc1 haccOrVis hcid hbound inv.existingNonMatch
          ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
            hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      have invU := reachable_sys_inv (hreach.append huPath)
      have hroomU : HasRoom 5 p u :=
        ⟨by have := hroom.1; omega, by have := hroom.2.1; omega, by have := hroom.2.2.1; omega,
          by omega, by rw [huWv]; exact hroom.2.2.2.2.1, by rw [huWv]; exact hroom.2.2.2.2.2.1,
          hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      rcases finishPub invU (.inl hust2) hroomU with ⟨huOpen, huBp, huUncC⟩ | ⟨t, htPath, hsat, hrb⟩
      · have hopenS : s.remoteClosed = false := huRc ▸ huOpen
        rcases inv.openDecisions hopenS with hdopenS | ⟨hbpS, huncS⟩
        · exfalso
          obtain ⟨e, he, hveq, hst2⟩ := huUncC
          rw [huDec] at he
          obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
          have hconsEq : (IssueDecisionProgress.reconcile p (currentObs s) e0).consent = e0.consent := rfl
          have hveq0 : e0.consent.version = versionTag s.stateVer := by rw [← huSv, ← hveq, hconsEq]
          have hor := hdopenS e0 he0 hveq0
          rw [IssueDecisionProgress.reconcile_status] at hst2
          rcases hor with h1 | h6
          · simp [h1] at hst2
          · simp [h6] at hst2
        · exact .inr (.inl ⟨hopenS, hbpS, huncS⟩)
      · right; right
        have hfullPath := huPath.append htPath
        have hp := path_preserves_consents_and_rev hfullPath
        exact ⟨t, hfullPath, hsat, hrb, hp.1, hp.2.1⟩
  · -- Published (`st = 2`).
    rcases finishPub inv (.inl hst2)
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      with hblk | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hblk)
    · have hp := path_preserves_consents_and_rev ht
      exact .inr (.inr ⟨t, ht, hsat, hrb, hp.1, hp.2.1⟩)
  · -- Equivalent (`st = 3`).
    rcases finishPub inv (.inr hst3)
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      with hblk | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hblk)
    · have hp := path_preserves_consents_and_rev ht
      exact .inr (.inr ⟨t, ht, hsat, hrb, hp.1, hp.2.1⟩)
  · -- Definitely rejected (`st = 4`).
    have hunc0 := (inv.cleanNoUnc (.inr hst4)).1
    cases hrc : s.remoteClosed with
    | false =>
      rcases inv.openDecisions hrc with hdopen | ⟨hbp, huncC⟩
      · right; right
        have hvis : visibleRemoteClosed s = false := by
          unfold visibleRemoteClosed
          cases s.closePending with | none => simp [hrc] | some ce => cases ce <;> simp [hrc]
        obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inr hst4) hunc0 hrc hvis hdopen
          ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
            hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          goal ref href
        have hp := path_preserves_consents_and_rev ht
        exact ⟨t, ht, hsat, hrb, hp.1, hp.2.1⟩
      · exact .inr (.inl ⟨rfl, hbp, huncC⟩)
    | true =>
      right; right
      let sOpen := { s with remoteClosed := false, stateVer := s.stateVer + 1, closePending := none }
      have hinvOpen := step_preserves_inv inv (Step.remoteReopen (p := p) (author := author) (body := body) hrc)
      have hdopen : decisionOpenOn sOpen.stateVer sOpen.decisions := by
        rcases hinvOpen.openDecisions rfl with hd | ⟨hbp, _⟩
        · exact hd
        · simp at hbp
      obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (s := sOpen) (.inr hst4) hunc0 rfl rfl hdopen
        ⟨by have := hroom.1; dsimp [sOpen]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
          hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
        goal ref href
      have hfullPath := Path.cons (Step.remoteReopen hrc) ht
      have hp := path_preserves_consents_and_rev hfullPath
      exact ⟨t, hfullPath, hsat, hrb, hp.1, hp.2.1⟩

def audited : List Lean.Name := [
  ``IssueProviderInvariant.step_preserves_inv, ``IssueProviderInvariant.reachable_sys_inv, ``settle_publication,
  ``reveal_and_inspect_settles_close, ``decide_from_published_open, ``authorized_progress_from_clean,
  ``reachable_prefix_classified_progress]

end KanderFormal.Proofs.IssueProviderProgress

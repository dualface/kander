import KanderFormal.Proofs.IssueProviderInvariant

/-! Universal reachable-prefix progress for the fixed work version and state
version under `ClientStep` (no fabricated new work versions, external comments,
remote reopens, or unsourced human grants): every reachable prefix is classified
into (1) an unobservable pre-send cut (`beforePost` / `beforeClose`), (2) a
missing sourced external input (`MissingInput`, with converse impossibility
theorems under `ClientStep`), or (3) a finite `ClientStep` suffix reaching
`satisfies goal t` with independent `durableReadBack` and monotonic consent and
record history. -/
namespace KanderFormal.Proofs.IssueProviderProgress

open KanderFormal IssueProviderModel IssueProviderSafety IssueProviderInvariant

/-- Whether `grant` supplies a valid sourced human grant for `s` with the
requested `yes` choice: preserves `g.reconsider` verbatim (so a first decision
with `reconsider = false` is accepted when no prior decision on `s.stateVer`
exists), checks `IssueAssessment.freshConsent` when `yes = true`, and checks
the exact production `IssueResultDecision.cls` scan on `current (currentObs s) s.decisions`. -/
def hasGrant (s : Sys) (yes : Bool) (grant : Option UserGrant) : Prop :=
  ∃ g, grant = some g ∧ g.stateVer = s.stateVer ∧ g.yes = yes ∧
    (consentRefKey g.reference).isEmpty = false ∧
    (yes = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer g.reference s.decisions] = true) ∧
    ∀ d ∈ IssueDecisionProgress.current (currentObs s) s.decisions,
      IssueResultDecision.cls d g.reconsider (!yes) = 0

/-- Whether an external sourced input is missing for `goal` on the fixed
`(s.workVer, s.stateVer)` without fabricating `newWorkVersion`,
`providerExternalComment`, `remoteReopen`, `remoteCloseExternal`, or an
unsourced human grant. -/
def MissingInput (p : Params) (author : Nat) (body : String) (goal : Outcome)
    (grant : Option UserGrant) (s : Sys) : Prop :=
  match goal with
  | .publishedOnly => s.record.st = 3
  | .equivalentOnly =>
      s.record.st = 2 ∨
      (s.record.st = 1 ∧ ∃ cid, s.postPending = some (.acceptedInvisible cid) ∨ s.postPending = some (.visible cid)) ∨
      ((s.record.st = 0 ∨ s.record.st = 4) ∧
        ¬ ∃ c ∈ visibleListing author body s, 0 < c.id ∧ c.id ≤ p "maxId")
  | .declined =>
      s.remoteClosed = true ∨
      (¬ hasDecisionOn s.stateVer 1 s.decisions ∧
        (¬ decisionOpenOn s.stateVer s.decisions ∨ ¬ hasGrant s false grant))
  | .authorizedClose =>
      (s.remoteClosed = true ∧ ¬ hasUncertainCloseOn s.stateVer s.decisions ∧
        ¬ hasDecisionOn s.stateVer 3 s.decisions ∧ ¬ hasDecisionOn s.stateVer 4 s.decisions) ∨
      (s.remoteClosed = false ∧ ¬ hasUncertainCloseOn s.stateVer s.decisions ∧
        ¬ hasDecisionOn s.stateVer 3 s.decisions ∧ ¬ hasDecisionOn s.stateVer 4 s.decisions ∧
        (¬ decisionOpenOn s.stateVer s.decisions ∨ ¬ hasGrant s true grant))
  | .remoteAlreadyClosed => s.remoteClosed = false

/-- Once an accepted-but-invisible publication comment becomes visible,
`providerRevealPost` + `inspect` settles the record to `published` (`st = 2`)
with zero additional provider posts and independent durable read-back. -/
theorem reveal_and_inspect_settles_post {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s : Sys} {cid : Nat}
    (hst : s.record.st = 1) (hunc : s.record.unc = 1) (hfull : s.record.full = true)
    (hcid : 0 < cid) (hbound : cid ≤ p "maxId")
    (hex : ∀ c ∈ s.existingComments, c.body ≠ body)
    (hpp : s.postPending = some (.acceptedInvisible cid) ∨ s.postPending = some (.visible cid))
    (hroom : HasRoom 1 p s) :
    ∃ t, Path (ClientStep p author body grant) s t ∧
      t.record.st = 2 ∧ t.record.cpos = true ∧ t.record.unc = 0 ∧
      t.rev = s.rev + 1 ∧ t.record.nd = s.record.nd ∧ t.record.nf = s.record.nf ∧
      t.remoteClosed = s.remoteClosed ∧
      t.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)) ∧
      t.providerPosts = s.providerPosts ∧
      t.persisted = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
  have fromVis : ∀ u : Sys, u.record = s.record → u.rev = s.rev → u.workVer = s.workVer →
      u.stateVer = s.stateVer → u.existingComments = s.existingComments →
      u.remoteClosed = s.remoteClosed → u.closePending = s.closePending →
      u.decisions = s.decisions → u.providerPosts = s.providerPosts →
      u.postPending = some (.visible cid) →
      ∃ t, Path (ClientStep p author body grant) u t ∧
        t.record.st = 2 ∧ t.record.cpos = true ∧ t.record.unc = 0 ∧
        t.rev = s.rev + 1 ∧ t.record.nd = s.record.nd ∧ t.record.nf = s.record.nf ∧
        t.remoteClosed = s.remoteClosed ∧
        t.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)) ∧
        t.providerPosts = s.providerPosts ∧
        t.persisted = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ ∧
        durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
    intro u hrecU hrevU hwkU hsvU hexU hrcU hcpU hdsU hppCnt hvis
    let r1 : IssueResult.Rq := { u.record with iid := true, cw := u.workVer }
    have hread : step IssueResult.M p (IssueResult.enc u.record)
        ⟨"read", [boolV true, boolV true, natV u.workVer]⟩ = some (IssueResult.enc r1) :=
      read_ok (by rw [hwkU]; exact hroom.2.2.2.2.2.1) (by rw [hwkU]; have := hroom.2.2.2.2.1; omega)
    let r2 : IssueResult.Rq := { r1 with st := 2, cpos := true, unc := 0, cid := cid }
    have hm : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true := by
      simp [IssueProviderObservation.matches_iff, hcid]
    have hhexNone : u.existingComments.find? (IssueProviderObservation.commentMatches author body) = none := by
      rw [hexU]; exact find_existing_none hex
    have hinsp : IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
        (visibleListing author body u) = some (IssueResult.enc r2) := by
      simp only [visibleListing, hvis, IssueProviderObservation.inspect, find_append_of_none hhexNone, List.find?, hm]
      rw [IssueResult.step_reconcile p r1 (by dsimp [r1]; rw [hrecU]; exact hroom.2.2.2.1)]
      have hne0 : cid ≠ 0 := Nat.ne_of_gt hcid
      simp [r1, r2, hrecU, hst, hunc, hfull, hbound, hne0]
    have hsave : saveRev p u.rev := saveRev_of_le (by rw [hrevU]; have := hroom.1; omega)
    let t : Sys :=
      { u with
        rev := u.rev + 1, record := r2,
        decisions := u.decisions.map (IssueDecisionProgress.reconcile p (currentObs u)),
        persisted := commitStore (u.rev + 1) u.workSet u.priorRecords r2
          (u.decisions.map (IssueDecisionProgress.reconcile p (currentObs u))),
        postPending := none,
        closePending :=
          if visibleRemoteClosed u = true ∨
             !(u.decisions.map (IssueDecisionProgress.reconcile p (currentObs u))).any
                (fun e => decide (e.consent.version = versionTag u.stateVer ∧ e.status.val = 2))
          then none else u.closePending }
    have hobsEq : currentObs u = currentObs s := by
      unfold currentObs visibleRemoteClosed; rw [hwkU, hsvU, hrcU, hcpU]
    have hr1st : r1.st = 1 := by simp [r1, hrecU, hst]
    have hstep : ClientStep p author body grant u t :=
      ClientStep.inspect (r2 := r2) hread (by simp only [hr1st, ↓reduceIte]; exact hinsp) hsave
        (by dsimp [t]; simp only [r2, ↓reduceIte])
    exact ⟨t, .single hstep, rfl, rfl, rfl, by dsimp [t]; rw [hrevU], by dsimp [t, r2, r1]; rw [hrecU],
      by dsimp [t, r2, r1]; rw [hrecU], hrcU, by dsimp [t]; rw [hdsU, hobsEq], hppCnt, rfl,
      durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
  rcases hpp with hacc | hvis
  · let s1 := { s with postPending := some (.visible cid) }
    have h1 : ClientStep p author body grant s s1 := ClientStep.providerRevealPost hacc
    obtain ⟨t, ht, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩ := fromVis s1 rfl rfl rfl rfl rfl rfl rfl rfl rfl rfl
    exact ⟨t, .cons h1 ht, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩
  · exact fromVis s rfl rfl rfl rfl rfl rfl rfl rfl rfl hvis

/-- Once an accepted-but-invisible close becomes visible, `providerRevealClose`
+ `inspect` reconciles the uncertain consent to `observed-closed` (status 4)
with zero additional close calls and independent durable read-back. -/
theorem reveal_and_inspect_settles_close {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
    (hclosed : s.remoteClosed = true) (hcp : s.closePending = some .acceptedInvisible)
    (hdec : hasUncertainCloseOn s.stateVer s.decisions) (hroom : HasRoom 1 p s) :
    ∃ t, Path (ClientStep p author body grant) s t ∧
      satisfies .authorizedClose t ∧
      t.providerCloses = s.providerCloses ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
  let s1 := { s with closePending := some .visible }
  have h1 : ClientStep p author body grant s s1 := ClientStep.providerRevealClose hcp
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
      persisted := commitStore (s1.rev + 1) s1.workSet s1.priorRecords r1 ds',
      postPending := if r1.st = 2 then none else s1.postPending, closePending := none }
  have h2 : ClientStep p author body grant s1 t :=
    ClientStep.inspect (r2 := r1) hread (by simp [hnst1]) hsave (by dsimp [t, ds']; simp [hvis1])
  refine ⟨t, .cons h1 (.single h2), ?_, rfl, durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
  refine ⟨Nat.succ_pos _, hpub, hunc0, hclosed, by simp [visibleRemoteClosed, t, s1, hclosed], .inr ?_⟩
  obtain ⟨e, he, hveq, hst2⟩ := hdec
  refine ⟨IssueDecisionProgress.reconcile p (currentObs s1) e, List.mem_map_of_mem he, hveq, ?_⟩
  rw [IssueDecisionProgress.reconcile_status]
  simp [currentObs, s1, hvis1, hveq, hst2]

/-- From any published/equivalent open state with `decisionOpenOn` and a valid
sourced `UserGrant` for `s.stateVer`, real client commands (reassessing first if
`record.wk ≠ workVer`) execute `decideNo` or `decideYesClose` and reach
`declined` or `authorizedClose` with independent durable read-back. -/
theorem decide_from_published_open {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hfull : s.record.full = true)
    (hunc0 : s.record.unc = 0) (hvis : visibleRemoteClosed s = false)
    (hopenDec : decisionOpenOn s.stateVer s.decisions)
    (hroom : HasRoom 3 p s) (yes : Bool) (hgr : hasGrant s yes grant) :
    ∃ t, Path (ClientStep p author body grant) s t ∧
      satisfies (if yes then .authorizedClose else .declined) t ∧
      t.providerCloses = s.providerCloses + (if yes then 1 else 0) ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
  obtain ⟨g, hgeq, hgVer, hgYes, hgRef, hgFresh, hgScan⟩ := hgr
  have fromCurrent : ∀ u : Sys,
      (u.record.st = 2 ∨ u.record.st = 3) → u.record.full = true → u.record.unc = 0 →
      u.record.wk = u.workVer → visibleRemoteClosed u = false →
      decisionOpenOn u.stateVer u.decisions → u.stateVer = s.stateVer →
      u.decisions = s.decisions → HasRoom 2 p u →
      ∃ t, Path (ClientStep p author body grant) u t ∧
        satisfies (if yes then .authorizedClose else .declined) t ∧
        t.providerCloses = u.providerCloses + (if yes then 1 else 0) ∧
        durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
    intro u hpubU hfullU hunc0U hwkU hvisU hopenU hsvU hdsU hroomU
    let rRead : IssueResult.Rq := { u.record with iid := true, cw := u.workVer }
    have hread : step IssueResult.M p (IssueResult.enc u.record)
        ⟨"read", [boolV true, boolV true, natV u.workVer]⟩ = some (IssueResult.enc rRead) :=
      read_ok hroomU.2.2.2.2.2.1 (by have := hroomU.2.2.2.2.1; omega)
    let q : IssueDecisionProgress.Request := ⟨(currentObs u).token, yes, g.reference, g.reconsider⟩
    have hdg : decide (rRead.wk = u.workVer) = true := by simp [rRead, hwkU]
    have hprior : ∀ d ∈ IssueDecisionProgress.current (currentObs u) u.decisions,
        IssueResultDecision.cls d g.reconsider (!yes) = 0 := by
      intro d hd
      apply hgScan d
      dsimp only [IssueDecisionProgress.current, currentObs] at hd ⊢
      rw [hsvU, hdsU] at hd
      exact hd
    have h1id : 1 ≤ p "maxId" := by have := hroomU.2.2.2.2.2.2.1; omega
    have hnd : rRead.nd + 1 ≤ p "maxN" := by have := hroomU.2.1; dsimp [rRead]; omega
    have hauth0 := IssueDecisionProgress.fresh_decision_appends p rRead (currentObs u) u.decisions q 1
      hpubU hfullU hnd rfl hvisU hgRef (by decide) h1id hprior
    have hsd0 := IssueDecisionProgress.fresh_effect p rRead (currentObs u) u.decisions q 1
      hpubU hfullU hnd rfl hvisU hgRef (by decide) h1id hprior
    have hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = u.workVer)) (currentObs u) u.decisions q 1 =
        some (IssueResult.enc { rRead with nd := rRead.nd + 1 }, IssueResultDecision.enc ⟨if yes then 2 else 1, 0, 1⟩) := by
      rw [hdg]; exact hauth0
    have hsd : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = u.workVer)) (currentObs u) u.decisions q 1 =
        some (u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q], yes) := by
      rw [hdg]; exact hsd0
    have hsave1 : saveRev p u.rev := saveRev_of_le (by have := hroomU.1; omega)
    cases yes with
    | false =>
      let t : Sys :=
        { u with
          rev := u.rev + 1, record := { rRead with nd := rRead.nd + 1 },
          decisions := u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q],
          persisted := commitStore (u.rev + 1) u.workSet u.priorRecords { rRead with nd := rRead.nd + 1 }
            (u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q]) }
      have hstep : ClientStep p author body grant u t :=
        ClientStep.decideNo hgeq rfl hgYes rfl rfl (hgVer.trans hsvU.symm) hread hauth hsd hsave1 rfl
      refine ⟨t, .single hstep, ?_, by simp [t], durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
      refine ⟨Nat.succ_pos _, hpubU, hunc0U, hvisU, ?_, ?_⟩
      · rintro ⟨e, he, hveq, hst2⟩
        rcases List.mem_append.mp he with he | he
        · rcases hopenU e he hveq with h1 | h6 <;> omega
        · simp [IssueDecisionProgress.freshEntry, q] at he; subst he; simp at hst2
      · exact ⟨IssueDecisionProgress.freshEntry (currentObs u) q, by simp [t], rfl, rfl⟩
    | true =>
      have hsave2 : saveRev p (u.rev + 1) := saveRev_of_le (by have := hroomU.1; omega)
      let ent := IssueDecisionProgress.freshEntry (currentObs u) q
      let entDone : IssueDecisionProgress.Entry := { ent with status := ⟨3, by decide⟩ }
      have hdone : updateLastDecision p ⟨"closeDone", []⟩ (u.decisions ++ [ent]) =
          some (u.decisions ++ [entDone]) := by
        apply updateLastDecision_append p ⟨"closeDone", []⟩ u.decisions ent entDone
        simp only [updateLastDecision, ent, IssueDecisionProgress.freshEntry, q]
        rw [IssueResultDecision.step_closeDone]; rfl
      let t : Sys :=
        { u with
          rev := u.rev + 2, record := { rRead with nd := rRead.nd + 1 },
          decisions := u.decisions ++ [entDone],
          persisted := commitStore (u.rev + 2) u.workSet u.priorRecords { rRead with nd := rRead.nd + 1 }
            (u.decisions ++ [entDone]),
          remoteClosed := true, closePending := none, providerCloses := u.providerCloses + 1 }
      have hstep : ClientStep p author body grant u t :=
        ClientStep.decideYesClose hgeq rfl hgYes rfl rfl (hgVer.trans hsvU.symm)
          (by rw [hsvU, hdsU]; exact hgFresh rfl)
          hread hauth hsd hsave1 hdone hsave2 rfl
      refine ⟨t, .single hstep, ?_, rfl, durableReadBack_of_persisted p t _ rfl (by dsimp [t]; omega)⟩
      exact ⟨by dsimp [t]; omega, hpubU, hunc0U, rfl, rfl, .inl ⟨entDone, by simp [t], rfl, rfl⟩⟩
  by_cases hwk : s.record.wk = s.workVer
  · exact fromCurrent s hpub hfull hunc0 hwk hvis hopenDec rfl rfl
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
  · let rRead : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
    have hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead) :=
      read_ok hroom.2.2.2.2.2.1 (by have := hroom.2.2.2.2.1; omega)
    let rRe : IssueResult.Rq := { rRead with wk := s.workVer }
    have hre : step IssueResult.M p (IssueResult.enc rRead) ⟨"reassess", []⟩ = some (IssueResult.enc rRe) := by
      rw [IssueResult.step_reassess p rRead (by have := hroom.2.2.2.2.1; dsimp [rRead]; omega)]
      simp [rRead, rRe, hunc0, hpub]
    have hsave : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
    let sRe : Sys :=
      { s with rev := s.rev + 1, record := rRe, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rRe s.decisions }
    have hstepRe : ClientStep p author body grant s sRe := ClientStep.reassess hread hre hsave rfl
    obtain ⟨t, ht, hsat, hcl, hrb⟩ := fromCurrent sRe hpub hfull hunc0 rfl hvis hopenDec rfl rfl
      ⟨by have := hroom.1; dsimp [sRe]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
    exact ⟨t, .cons hstepRe ht, hsat, hcl, hrb⟩

/-- From any clean (initial or definitely rejected) state, whenever all sourced
inputs for `goal` are present (`¬ MissingInput`), a finite `ClientStep` suffix
(fixed `workVer` and `stateVer`, no fabricated comments/versions/reopens/grants)
reaches `satisfies goal t` with independent `durableReadBack`. -/
theorem authorized_progress_from_clean {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s : Sys}
    (hclean : s.record.st = 0 ∨ s.record.st = 4) (hunc0 : s.record.unc = 0)
    (hvis : visibleRemoteClosed s = s.remoteClosed)
    (hopenD : s.remoteClosed = false → decisionOpenOn s.stateVer s.decisions)
    (hroom : HasRoom 5 p s) (goal : Outcome)
    (hinputs : ¬ MissingInput p author body goal grant s) :
    ∃ t, Path (ClientStep p author body grant) s t ∧
      satisfies goal t ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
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
    rw [IssueResult.step_publish p rInt h1n]; simp [rInt, rPub, h1id]
  have hsave1 : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
  have hsave2 : saveRev p (s.rev + 1) := saveRev_of_le (by have := hroom.1; omega)
  let sPub : Sys :=
    { s with
      rev := s.rev + 2, record := rPub,
      persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rPub s.decisions,
      postPending := none, providerPosts := s.providerPosts + 1 }
  have hstepPub : ClientStep p author body grant s sPub :=
    ClientStep.applyPublish hread hint hsave1 (by decide)
      (by simp [IssueProviderObservation.matches_iff]) hpub hsave2 rfl
  have hroomPub : HasRoom 3 p sPub := by
    obtain ⟨a, b, c, d, e, f, g, h⟩ := hroom
    refine ⟨by dsimp [sPub]; omega, by dsimp [sPub, rPub, rInt, rRead]; omega, c,
      by dsimp [sPub, rPub]; omega, e, f, g, h⟩
  cases goal with
  | publishedOnly =>
    exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, rfl, rfl, rfl⟩,
      durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩
  | equivalentOnly =>
    have hexVis : ∃ c ∈ visibleListing author body s, 0 < c.id ∧ c.id ≤ p "maxId" :=
      Classical.byContradiction fun hno => hinputs (.inr (.inr ⟨hclean, hno⟩))
    obtain ⟨c, hcVis, hcPos, hcBound⟩ := hexVis
    let rEq : IssueResult.Rq :=
      { rRead with
        st := 3, cpos := true, full := true, met := true, nd := 0,
        bod := 1, cid := c.id, chk := 1, wk := s.workVer, sound := true }
    have heq : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV c.id, natV 1, boolV true]⟩ =
        some (IssueResult.enc rEq) := by
      rw [IssueResult.step_equivalent p rRead hcw]
      simp [rRead, rEq, h1id, hcBound, Nat.ne_of_gt hcPos, hunc0, hclean]
    let sEq : Sys :=
      { s with
        rev := s.rev + 1, record := rEq,
        persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rEq s.decisions,
        postPending := none }
    have hstepEq : ClientStep p author body grant s sEq :=
      ClientStep.applyEquivalent hread ⟨c, hcVis, rfl, hcPos⟩ heq hsave1 rfl
    exact ⟨sEq, .single hstepEq, ⟨Nat.succ_pos _, rfl, rfl, hunc0⟩,
      durableReadBack_of_persisted p sEq _ rfl (Nat.succ_pos _)⟩
  | declined =>
    unfold MissingInput at hinputs
    have hopen : s.remoteClosed = false := by
      cases hrc : s.remoteClosed with
      | false => rfl
      | true => exact False.elim (hinputs (.inl hrc))
    have hvisPub : visibleRemoteClosed sPub = false := by
      have : visibleRemoteClosed sPub = visibleRemoteClosed s := rfl
      rw [this, hvis, hopen]
    by_cases hdecl : hasDecisionOn s.stateVer 1 s.decisions
    · have hnoUnc : ¬ hasUncertainCloseOn s.stateVer s.decisions := by
        rintro ⟨e, he, hv, h2⟩; rcases hopenD hopen e he hv with ha | hb <;> omega
      exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, .inl rfl, rfl, hvisPub, hnoUnc, hdecl⟩,
        durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩
    · have hdopen : decisionOpenOn s.stateVer s.decisions :=
        Classical.byContradiction fun hno => hinputs (.inr ⟨hdecl, .inl hno⟩)
      have hgr : hasGrant s false grant :=
        Classical.byContradiction fun hno => hinputs (.inr ⟨hdecl, .inr hno⟩)
      have hgrPub : hasGrant sPub false grant := by
        obtain ⟨g, h1, h2, h3, h4, h5, h6⟩ := hgr
        exact ⟨g, h1, h2, h3, h4, h5, fun d hd => h6 d hd⟩
      obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (.inl rfl) rfl rfl
        hvisPub hdopen hroomPub false hgrPub
      exact ⟨t, .cons hstepPub ht, hsat, hrb⟩
  | authorizedClose =>
    unfold MissingInput at hinputs
    by_cases hcl : hasDecisionOn s.stateVer 3 s.decisions ∨ hasDecisionOn s.stateVer 4 s.decisions
    · by_cases hrc : s.remoteClosed = true
      · have hvisPub : visibleRemoteClosed sPub = true := by
          have : visibleRemoteClosed sPub = visibleRemoteClosed s := rfl
          rw [this, hvis, hrc]
        exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, .inl rfl, rfl, hrc, hvisPub, hcl⟩,
          durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩
      · have hopen : s.remoteClosed = false := by cases h : s.remoteClosed <;> simp_all
        have hd := hopenD hopen
        rcases hcl with ⟨e, he, hv, h3⟩ | ⟨e, he, hv, h4⟩ <;> rcases hd e he hv with ha | hb <;> omega
    · cases hrc : s.remoteClosed with
      | true =>
        have hunc : hasUncertainCloseOn s.stateVer s.decisions :=
          Classical.byContradiction fun hno => hinputs (.inl ⟨hrc, hno, fun h3 => hcl (.inl h3), fun h4 => hcl (.inr h4)⟩)
        let r1 : IssueResult.Rq := { sPub.record with iid := true, cw := sPub.workVer }
        have hread2 : step IssueResult.M p (IssueResult.enc sPub.record)
            ⟨"read", [boolV true, boolV true, natV sPub.workVer]⟩ = some (IssueResult.enc r1) :=
          read_ok hroomPub.2.2.2.2.2.1 (by have := hroomPub.2.2.2.2.1; omega)
        have hvisPub : visibleRemoteClosed sPub = true := by
          have : visibleRemoteClosed sPub = visibleRemoteClosed s := rfl
          rw [this, hvis, hrc]
        let ds' := sPub.decisions.map (IssueDecisionProgress.reconcile p (currentObs sPub))
        let t : Sys :=
          { sPub with
            rev := sPub.rev + 1, record := r1, decisions := ds',
            persisted := commitStore (sPub.rev + 1) sPub.workSet sPub.priorRecords r1 ds',
            postPending := none, closePending := none }
        have hstepInsp : ClientStep p author body grant sPub t :=
          ClientStep.inspect (r2 := r1) hread2 (by simp [r1, sPub, rPub]) (saveRev_of_le (by have := hroomPub.1; omega))
            (by dsimp [t, ds']; simp [hvisPub, r1, sPub, rPub])
        refine ⟨t, .cons hstepPub (.single hstepInsp), ?_, durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
        refine ⟨Nat.succ_pos _, .inl rfl, rfl, hrc, by simp [visibleRemoteClosed, t, sPub, hrc], .inr ?_⟩
        obtain ⟨e, he, hveq, hst2⟩ := hunc
        refine ⟨IssueDecisionProgress.reconcile p (currentObs sPub) e, List.mem_map_of_mem he, hveq, ?_⟩
        rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvisPub, hveq, hst2]
      | false =>
        have hdopen : decisionOpenOn s.stateVer s.decisions := hopenD hrc
        have hnoUnc : ¬ hasUncertainCloseOn s.stateVer s.decisions := by
          rintro ⟨e, he, hv, h2⟩; rcases hdopen e he hv with ha | hb <;> omega
        have hgr : hasGrant s true grant :=
          Classical.byContradiction fun hno => hinputs (.inr ⟨hrc, hnoUnc, fun h3 => hcl (.inl h3), fun h4 => hcl (.inr h4), .inr hno⟩)
        have hgrPub : hasGrant sPub true grant := by
          obtain ⟨g, h1, h2, h3, h4, h5, h6⟩ := hgr
          exact ⟨g, h1, h2, h3, h4, h5, fun d hd => h6 d hd⟩
        have hvisPub : visibleRemoteClosed sPub = false := by
          have : visibleRemoteClosed sPub = visibleRemoteClosed s := rfl
          rw [this, hvis, hrc]
        obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (.inl rfl) rfl rfl
          hvisPub hdopen hroomPub true hgrPub
        exact ⟨t, .cons hstepPub ht, hsat, hrb⟩
  | remoteAlreadyClosed =>
    unfold MissingInput at hinputs
    have hrc : s.remoteClosed = true := by
      cases h : s.remoteClosed with
      | true => rfl
      | false => exact False.elim (hinputs h)
    have hvisPub : visibleRemoteClosed sPub = true := by
      have : visibleRemoteClosed sPub = visibleRemoteClosed s := rfl
      rw [this, hvis, hrc]
    exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, .inl rfl, rfl, hrc, hvisPub⟩,
      durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩

/-- Admitted work sets use their own initial identity. The classification
depends only on the maintained invariant. -/
theorem invariant_classified_progress {p : Params} {author : Nat} {body : String}
    {s : Sys} (inv : SysInv p body s) (hroom : HasRoom 7 p s)
    (goal : Outcome) (grant : Option UserGrant) :
    (s.record.st = 1 ∧ s.postPending = some .beforePost) ∨
    (s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
    MissingInput p author body goal grant s ∨
    ∃ t, Path (ClientStep p author body grant) s t ∧
      t.workVer = s.workVer ∧
      t.stateVer = s.stateVer ∧
      satisfies goal t ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ ∧
      s.decisions.map IssueDecisionProgress.Entry.consent <+: t.decisions.map IssueDecisionProgress.Entry.consent ∧
      s.priorRecords <+: t.priorRecords := by
  have finishPub : ∀ {u : Sys}, SysInv p body u → (u.record.st = 2 ∨ u.record.st = 3) →
      HasRoom 5 p u →
      (u.remoteClosed = false ∧ u.closePending = some .beforeClose ∧ hasUncertainCloseOn u.stateVer u.decisions) ∨
      MissingInput p author body goal grant u ∨
      ∃ t, Path (ClientStep p author body grant) u t ∧
        satisfies goal t ∧
        durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
    intro u invU hpubU hroomU
    obtain ⟨hunc0, hcpos, hfull, hrevPos, hpersU⟩ := invU.pubFacts hpubU
    cases goal with
    | publishedOnly =>
      rcases hpubU with h2 | h3
      · exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, h2, hcpos, hunc0⟩, durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
      · exact .inr (.inl h3)
    | equivalentOnly =>
      rcases hpubU with h2 | h3
      · exact .inr (.inl (.inl h2))
      · exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, h3, hcpos, hunc0⟩, durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
    | declined =>
      cases hrc : u.remoteClosed with
      | true => exact .inr (.inl (.inl hrc))
      | false =>
        rcases invU.openDecisions hrc with hdopen | ⟨hbp, hunc⟩
        · have hvis : visibleRemoteClosed u = false := by
            cases hcp : u.closePending with
            | none => simp [visibleRemoteClosed, hcp, hrc]
            | some ce => cases ce <;> simp [visibleRemoteClosed, hcp, hrc]
          by_cases hdecl : hasDecisionOn u.stateVer 1 u.decisions
          · have hnoUnc : ¬ hasUncertainCloseOn u.stateVer u.decisions := by
              rintro ⟨e, he, hveq, hst2⟩; rcases hdopen e he hveq with h1 | h6 <;> omega
            exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hvis, hnoUnc, hdecl⟩,
              durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
          · by_cases hgr : hasGrant u false grant
            · obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open hpubU hfull hunc0 hvis hdopen
                ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
                  hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
                false hgr
              exact .inr (.inr ⟨t, ht, hsat, hrb⟩)
            · exact .inr (.inl (.inr ⟨hdecl, .inr hgr⟩))
        · exact .inl ⟨rfl, hbp, hunc⟩
    | authorizedClose =>
      cases hrc : u.remoteClosed with
      | false =>
        rcases invU.openDecisions hrc with hdopen | ⟨hbp, hunc⟩
        · have hvis : visibleRemoteClosed u = false := by
            cases hcp : u.closePending with
            | none => simp [visibleRemoteClosed, hcp, hrc]
            | some ce => cases ce <;> simp [visibleRemoteClosed, hcp, hrc]
          have hnoUnc : ¬ hasUncertainCloseOn u.stateVer u.decisions := by
            rintro ⟨e, he, hveq, hst2⟩; rcases hdopen e he hveq with h1 | h6 <;> omega
          have hno3 : ¬ hasDecisionOn u.stateVer 3 u.decisions := by
            rintro ⟨e, he, hveq, hst3⟩; rcases hdopen e he hveq with h1 | h6 <;> omega
          have hno4 : ¬ hasDecisionOn u.stateVer 4 u.decisions := by
            rintro ⟨e, he, hveq, hst4⟩; rcases hdopen e he hveq with h1 | h6 <;> omega
          by_cases hgr : hasGrant u true grant
          · obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open hpubU hfull hunc0 hvis hdopen
              ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
                hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
              true hgr
            exact .inr (.inr ⟨t, ht, hsat, hrb⟩)
          · exact .inr (.inl (.inr ⟨hrc, hnoUnc, hno3, hno4, .inr hgr⟩))
        · exact .inl ⟨rfl, hbp, hunc⟩
      | true =>
        rcases invU.closedDecisions hrc with ⟨hacc, hunc⟩ | hvis
        · obtain ⟨t, ht, hsat, _, hrb⟩ := reveal_and_inspect_settles_close hpubU hunc0 hrc hacc hunc
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
          exact .inr (.inr ⟨t, ht, hsat, hrb⟩)
        · by_cases hcl : hasDecisionOn u.stateVer 3 u.decisions ∨ hasDecisionOn u.stateVer 4 u.decisions
          · exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hrc, hvis, hcl⟩,
              durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
          · by_cases hunc : hasUncertainCloseOn u.stateVer u.decisions
            · let r1 : IssueResult.Rq := { u.record with iid := true, cw := u.workVer }
              have hread : step IssueResult.M p (IssueResult.enc u.record)
                  ⟨"read", [boolV true, boolV true, natV u.workVer]⟩ = some (IssueResult.enc r1) :=
                read_ok hroomU.2.2.2.2.2.1 (by have := hroomU.2.2.2.2.1; omega)
              have hnst1 : r1.st ≠ 1 := by rcases hpubU with h | h <;> simp [r1, h]
              let ds' := u.decisions.map (IssueDecisionProgress.reconcile p (currentObs u))
              let t : Sys :=
                { u with
                  rev := u.rev + 1, record := r1, decisions := ds',
                  persisted := commitStore (u.rev + 1) u.workSet u.priorRecords r1 ds',
                  postPending := if r1.st = 2 then none else u.postPending, closePending := none }
              have hstep : ClientStep p author body grant u t :=
                ClientStep.inspect (r2 := r1) hread (by simp [hnst1]) (saveRev_of_le (by have := hroomU.1; omega))
                  (by dsimp [t, ds']; simp [hvis])
              refine .inr (.inr ⟨t, .single hstep, ?_, durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩)
              refine ⟨Nat.succ_pos _, hpubU, hunc0, hrc, by simp [visibleRemoteClosed, t, hrc], .inr ?_⟩
              obtain ⟨e, he, hveq, hst2⟩ := hunc
              refine ⟨IssueDecisionProgress.reconcile p (currentObs u) e, List.mem_map_of_mem he, hveq, ?_⟩
              rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvis, hveq, hst2]
            · exact .inr (.inl (.inl ⟨hrc, hunc, fun h3 => hcl (.inl h3), fun h4 => hcl (.inr h4)⟩))
    | remoteAlreadyClosed =>
      cases hrc : u.remoteClosed with
      | false => exact .inr (.inl hrc)
      | true =>
        rcases invU.closedDecisions hrc with ⟨hacc, _⟩ | hvis
        · let t := { u with closePending := some .visible }
          have h1 : ClientStep p author body grant u t := ClientStep.providerRevealClose hacc
          exact .inr (.inr ⟨t, .single h1, ⟨hrevPos, hpubU, hunc0, hrc, by simp [visibleRemoteClosed, t, hrc]⟩,
            durableReadBack_of_persisted p t _ hpersU hrevPos⟩)
        · exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hrc, hvis⟩,
            durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
  have wrap : ∀ {t : Sys}, Path (ClientStep p author body grant) s t → satisfies goal t →
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ →
      ∃ t', Path (ClientStep p author body grant) s t' ∧
        t'.workVer = s.workVer ∧ t'.stateVer = s.stateVer ∧
        satisfies goal t' ∧
        durableReadBack p t' = some ⟨t'.rev, t'.workSet, t'.priorRecords, t'.record, t'.decisions⟩ ∧
        s.decisions.map IssueDecisionProgress.Entry.consent <+: t'.decisions.map IssueDecisionProgress.Entry.consent ∧
        s.priorRecords <+: t'.priorRecords := by
    intro t ht hsat hrb
    obtain ⟨hpresC, hpresP, _⟩ := path_preserves_consents_and_rev (Path.map ClientStep.toStep ht)
    obtain ⟨hwk, hsv, _, _⟩ := clientPath_preserves_versions ht
    exact ⟨t, ht, hwk, hsv, hsat, hrb, hpresC, hpresP⟩
  rcases inv.stBound with h0 | h1 | h2 | h3 | h4
  · -- st = 0 (clean)
    by_cases hcut : s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions
    · exact .inr (.inl hcut)
    · by_cases hmiss : MissingInput p author body goal grant s
      · exact .inr (.inr (.inl hmiss))
      · have hunc0 := (inv.cleanNoUnc (.inl h0)).1
        cases hrc : s.remoteClosed with
        | false =>
          have hvis : visibleRemoteClosed s = s.remoteClosed := by
            rcases inv.openDecisions hrc with _ | ⟨hbp, hunc⟩
            · cases hcp : s.closePending with
              | none => simp [visibleRemoteClosed, hcp, hrc]
              | some ce => cases ce <;> simp [visibleRemoteClosed, hcp, hrc]
            · exact absurd ⟨hrc, hbp, hunc⟩ hcut
          have hopenD : s.remoteClosed = false → decisionOpenOn s.stateVer s.decisions := fun h =>
            (inv.openDecisions h).elim id (fun ⟨hbp, hunc⟩ => absurd ⟨h, hbp, hunc⟩ hcut)
          obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inl h0) hunc0 hvis hopenD
            ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
              hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ goal hmiss
          exact .inr (.inr (.inr (wrap ht hsat hrb)))
        | true =>
          rcases inv.closedDecisions hrc with ⟨hacc, hunc⟩ | hvis
          · let s1 := { s with closePending := some .visible }
            have hrevStep : ClientStep p author body grant s s1 := ClientStep.providerRevealClose hacc
            have hmiss1 : ¬ MissingInput p author body goal grant s1 := by
              intro hm; apply hmiss
              cases goal <;> (dsimp only [MissingInput, hasGrant, IssueDecisionProgress.current, currentObs, s1, visibleListing] at hm ⊢; exact hm)
            obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (s := s1) (.inl h0) hunc0
              (by simp [visibleRemoteClosed, s1, hrc]) (fun h => by dsimp [s1] at h; rw [hrc] at h; cases h)
              ⟨by have := hroom.1; dsimp [s1]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
                hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ goal hmiss1
            exact .inr (.inr (.inr (wrap (.cons hrevStep ht) hsat hrb)))
          · obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inl h0) hunc0 (by rw [hvis, hrc])
              (fun h => by rw [hrc] at h; cases h)
              ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
                hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ goal hmiss
            exact .inr (.inr (.inr (wrap ht hsat hrb)))
  · -- st = 1 (uncertain publication)
    obtain ⟨hunc1, hfull1, hpp1⟩ := inv.uncPost h1
    rcases hpp1 with hbp | ⟨cid, hcid, hbound, haccVis⟩
    · exact .inl ⟨h1, hbp⟩
    · by_cases hcut : s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions
      · exact .inr (.inl hcut)
      · by_cases hmiss : MissingInput p author body goal grant s
        · exact .inr (.inr (.inl hmiss))
        · have hneEq : goal ≠ .equivalentOnly := by
            intro hge; subst hge; exact hmiss (.inr (.inl ⟨h1, cid, haccVis⟩))
          obtain ⟨s2, hs2, hst2, _, hunc2, hrev2, hnd2, hnf2, hrc2, hds2, _, _, _⟩ :=
            reveal_and_inspect_settles_post (grant := grant) h1 hunc1 hfull1 hcid hbound inv.existingNonMatch haccVis
              ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
                hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          have inv2 : SysInv p body s2 := by
            have liftInv : ∀ {a b}, Path (Step p author body) a b → SysInv p body a → SysInv p body b := by
              intro a b hab
              induction hab with
              | nil => exact id
              | cons e _ ih => exact fun h => ih (step_preserves_inv h e)
            exact liftInv (Path.map ClientStep.toStep hs2) inv
          obtain ⟨hwk2, hsv2, _, _⟩ := clientPath_preserves_versions hs2
          have hroom2 : HasRoom 5 p s2 :=
            ⟨by have := hroom.1; omega, by have := hroom.2.1; omega, by have := hroom.2.2.1; omega,
              by rw [hunc2]; exact Nat.zero_le _, by rw [hwk2]; exact hroom.2.2.2.2.1,
              by rw [hwk2]; exact hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          have hopenPres : decisionOpenOn s.stateVer s.decisions → decisionOpenOn s2.stateVer s2.decisions := by
            intro hd e he hv
            rw [hds2] at he; rw [hsv2] at hv
            obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
            rcases hd e0 he0 hv with h1' | h6'
            · left; rw [IssueDecisionProgress.reconcile_status]; simp [h1']
            · right; rw [IssueDecisionProgress.reconcile_status]; simp [h6']
          have hstatPres : ∀ st, st = 1 ∨ st = 3 ∨ st = 4 →
              hasDecisionOn s.stateVer st s.decisions → hasDecisionOn s2.stateVer st s2.decisions := by
            rintro st hst' ⟨e, he, hv, hse⟩
            refine ⟨IssueDecisionProgress.reconcile p (currentObs s) e, by rw [hds2]; exact List.mem_map_of_mem he,
              by rw [hsv2]; exact hv, ?_⟩
            rw [IssueDecisionProgress.reconcile_status]
            rcases hst' with rfl | rfl | rfl <;> simp [hse]
          rcases finishPub inv2 (.inl hst2) hroom2 with hcut2 | hmiss2 | ⟨t, ht, hsat, hrb⟩
          · exfalso
            have hrcS : s.remoteClosed = false := by rw [← hrc2]; exact hcut2.1
            rcases inv.openDecisions hrcS with hdopen | ⟨hbpC, huncC⟩
            · obtain ⟨e, he, hv, h2'⟩ := hcut2.2.2
              rcases hopenPres hdopen e he hv with ha | hb <;> omega
            · exact hcut ⟨hrcS, hbpC, huncC⟩
          · exfalso; apply hmiss
            cases goal with
            | publishedOnly => simp [MissingInput, hst2] at hmiss2
            | equivalentOnly => exact absurd rfl hneEq
            | declined =>
              have hgrPres : hasGrant s false grant → hasGrant s2 false grant := by
                rintro ⟨g, h1, h2, h3, h4, h5, h6⟩
                refine ⟨g, h1, by rw [hsv2]; exact h2, h3, h4, (fun hf => by cases hf), ?_⟩
                intro d hd
                unfold IssueDecisionProgress.current at hd
                rw [hds2] at hd
                obtain ⟨e, heF, rfl⟩ := List.mem_map.mp hd
                obtain ⟨he, hveq⟩ := List.mem_filter.mp heF
                obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
                have hveq0 : e0.consent.version = (currentObs s).version := by
                  have h' := of_decide_eq_true hveq
                  dsimp only [currentObs] at h' ⊢
                  rw [hsv2] at h'
                  exact h'
                have hd0 : e0.status.val ∈ IssueDecisionProgress.current (currentObs s) s.decisions :=
                  List.mem_map.mpr ⟨e0, List.mem_filter.mpr ⟨he0, decide_eq_true hveq0⟩, rfl⟩
                have hcls0 := h6 e0.status.val hd0
                rw [IssueDecisionProgress.reconcile_status]
                have hne2 : e0.status.val ≠ 2 := by
                  intro h2e; rw [h2e] at hcls0; cases g.reconsider <;> simp [IssueResultDecision.cls] at hcls0
                simp only [hne2, false_and, ↓reduceIte]; exact hcls0
              rcases hmiss2 with hrcT | ⟨hno1, hnoOpen | hnoGr⟩
              · exact .inl (by rw [← hrc2]; exact hrcT)
              · exact .inr ⟨fun h1' => hno1 (hstatPres 1 (.inl rfl) h1'), .inl (fun ho => hnoOpen (hopenPres ho))⟩
              · exact .inr ⟨fun h1' => hno1 (hstatPres 1 (.inl rfl) h1'), .inr (fun hgr => hnoGr (hgrPres hgr))⟩
            | authorizedClose =>
              have hgrPres : hasGrant s true grant → hasGrant s2 true grant := by
                rintro ⟨g, h1, h2, h3, h4, h5, h6⟩
                refine ⟨g, h1, by rw [hsv2]; exact h2, h3, h4, ?_, ?_⟩
                · intro _
                  have hreEq : reusedPriorYes s2.stateVer g.reference s2.decisions = reusedPriorYes s.stateVer g.reference s.decisions := by
                    unfold reusedPriorYes
                    rw [hds2, hsv2]
                    by_cases hk : (consentRefKey g.reference).isEmpty
                    · simp [hk]
                    · simp [hk, List.any_map]; rfl
                  rw [hreEq]; exact h5 rfl
                · intro d hd
                  unfold IssueDecisionProgress.current at hd
                  rw [hds2] at hd
                  obtain ⟨e, heF, rfl⟩ := List.mem_map.mp hd
                  obtain ⟨he, hveq⟩ := List.mem_filter.mp heF
                  obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
                  have hveq0 : e0.consent.version = (currentObs s).version := by
                    have h' := of_decide_eq_true hveq
                    dsimp only [currentObs] at h' ⊢
                    rw [hsv2] at h'
                    exact h'
                  have hd0 : e0.status.val ∈ IssueDecisionProgress.current (currentObs s) s.decisions :=
                    List.mem_map.mpr ⟨e0, List.mem_filter.mpr ⟨he0, decide_eq_true hveq0⟩, rfl⟩
                  have hcls0 := h6 e0.status.val hd0
                  rw [IssueDecisionProgress.reconcile_status]
                  have hne2 : e0.status.val ≠ 2 := by
                    intro h2e; rw [h2e] at hcls0; cases g.reconsider <;> simp [IssueResultDecision.cls] at hcls0
                  simp only [hne2, false_and, ↓reduceIte]; exact hcls0
              have huncPres : hasUncertainCloseOn s.stateVer s.decisions →
                  hasUncertainCloseOn s2.stateVer s2.decisions ∨ hasDecisionOn s2.stateVer 4 s2.decisions := by
                rintro ⟨e, he, hv, h2'⟩
                by_cases hvisS : visibleRemoteClosed s = true
                · right
                  refine ⟨IssueDecisionProgress.reconcile p (currentObs s) e, by rw [hds2]; exact List.mem_map_of_mem he,
                    by rw [hsv2]; exact hv, ?_⟩
                  rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvisS, hv, h2']
                · left
                  have hvisF : visibleRemoteClosed s = false := by cases h : visibleRemoteClosed s <;> simp_all
                  refine ⟨IssueDecisionProgress.reconcile p (currentObs s) e, by rw [hds2]; exact List.mem_map_of_mem he,
                    by rw [hsv2]; exact hv, ?_⟩
                  rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvisF, hv, h2']
              rcases hmiss2 with ⟨hrcT, hnoU, hno3, hno4⟩ | ⟨hrcF, hnoU, hno3, hno4, hnoOpen | hnoGr⟩
              · exact .inl ⟨by rw [← hrc2]; exact hrcT, fun hu => (huncPres hu).elim hnoU hno4,
                  fun h3' => hno3 (hstatPres 3 (.inr (.inl rfl)) h3'),
                  fun h4' => hno4 (hstatPres 4 (.inr (.inr rfl)) h4')⟩
              · exact .inr ⟨by rw [← hrc2]; exact hrcF, fun hu => (huncPres hu).elim hnoU hno4,
                  fun h3' => hno3 (hstatPres 3 (.inr (.inl rfl)) h3'),
                  fun h4' => hno4 (hstatPres 4 (.inr (.inr rfl)) h4'),
                  .inl (fun ho => hnoOpen (hopenPres ho))⟩
              · exact .inr ⟨by rw [← hrc2]; exact hrcF, fun hu => (huncPres hu).elim hnoU hno4,
                  fun h3' => hno3 (hstatPres 3 (.inr (.inl rfl)) h3'),
                  fun h4' => hno4 (hstatPres 4 (.inr (.inr rfl)) h4'),
                  .inr (fun hgr => hnoGr (hgrPres hgr))⟩
            | remoteAlreadyClosed => simpa [MissingInput, hrc2] using hmiss2
          · exact .inr (.inr (.inr (wrap (hs2.append ht) hsat hrb)))
  · -- st = 2 (published)
    rcases finishPub inv (.inl h2)
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ with hcut | hmiss | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hcut)
    · exact .inr (.inr (.inl hmiss))
    · exact .inr (.inr (.inr (wrap ht hsat hrb)))
  · -- st = 3 (equivalent)
    rcases finishPub inv (.inr h3)
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ with hcut | hmiss | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hcut)
    · exact .inr (.inr (.inl hmiss))
    · exact .inr (.inr (.inr (wrap ht hsat hrb)))
  · -- st = 4 (definitely rejected)
    by_cases hcut : s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions
    · exact .inr (.inl hcut)
    · by_cases hmiss : MissingInput p author body goal grant s
      · exact .inr (.inr (.inl hmiss))
      · have hunc0 := (inv.cleanNoUnc (.inr h4)).1
        cases hrc : s.remoteClosed with
        | false =>
          have hvis : visibleRemoteClosed s = s.remoteClosed := by
            rcases inv.openDecisions hrc with _ | ⟨hbp, hunc⟩
            · cases hcp : s.closePending with
              | none => simp [visibleRemoteClosed, hcp, hrc]
              | some ce => cases ce <;> simp [visibleRemoteClosed, hcp, hrc]
            · exact absurd ⟨hrc, hbp, hunc⟩ hcut
          have hopenD : s.remoteClosed = false → decisionOpenOn s.stateVer s.decisions := fun h =>
            (inv.openDecisions h).elim id (fun ⟨hbp, hunc⟩ => absurd ⟨h, hbp, hunc⟩ hcut)
          obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inr h4) hunc0 hvis hopenD
            ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
              hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ goal hmiss
          exact .inr (.inr (.inr (wrap ht hsat hrb)))
        | true =>
          rcases inv.closedDecisions hrc with ⟨hacc, _⟩ | hvis
          · let s1 := { s with closePending := some .visible }
            have hrevStep : ClientStep p author body grant s s1 := ClientStep.providerRevealClose hacc
            have hmiss1 : ¬ MissingInput p author body goal grant s1 := by
              intro hm; apply hmiss
              cases goal <;> (dsimp only [MissingInput, hasGrant, IssueDecisionProgress.current, currentObs, s1, visibleListing] at hm ⊢; exact hm)
            obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (s := s1) (.inr h4) hunc0
              (by simp [visibleRemoteClosed, s1, hrc]) (fun h => by dsimp [s1] at h; rw [hrc] at h; cases h)
              ⟨by have := hroom.1; dsimp [s1]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
                hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ goal hmiss1
            exact .inr (.inr (.inr (wrap (.cons hrevStep ht) hsat hrb)))
          · obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inr h4) hunc0 (by rw [hvis, hrc])
              (fun h => by rw [hrc] at h; cases h)
              ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
                hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩ goal hmiss
            exact .inr (.inr (.inr (wrap ht hsat hrb)))

/-! ## Blocked converse theorems when sourced external inputs are absent (PMQA-002) -/

/-- Universal reachable-prefix progress theorem (PMQA-002):
Fixing ANY of the five intended terminal outcomes `goal : Outcome` and an
optional sourced human grant `grant : Option UserGrant`, EVERY prefix `s`
reachable from the real initial state `init` satisfies exact 3-way classification:
1. Blocked on an unobservable pre-send cut (`beforePost` or `beforeClose`), OR
2. Blocked on a missing sourced external input (`MissingInput p author body goal grant s`), OR
3. Reaches `satisfies goal t` via a finite `ClientStep` suffix (preserving
   `t.workVer = s.workVer`, `t.stateVer = s.stateVer`, and `t.existingComments = s.existingComments`,
   with NO fabricated `newWorkVersion`, `providerExternalComment`, `remoteReopen`,
   or unsourced grant), with independent `durableReadBack` and monotonic consent
   and prior-record history. -/
theorem reachable_prefix_classified_progress {p : Params} {author : Nat} {body : String}
    {s : Sys} (hreach : Path (Step p author body) init s) (hroom : HasRoom 7 p s)
    (goal : Outcome) (grant : Option UserGrant) :
    (s.record.st = 1 ∧ s.postPending = some .beforePost) ∨
    (s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
    MissingInput p author body goal grant s ∨
    ∃ t, Path (ClientStep p author body grant) s t ∧
      t.workVer = s.workVer ∧
      t.stateVer = s.stateVer ∧
      satisfies goal t ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ ∧
      s.decisions.map IssueDecisionProgress.Entry.consent <+: t.decisions.map IssueDecisionProgress.Entry.consent ∧
      s.priorRecords <+: t.priorRecords := by
  exact invariant_classified_progress (reachable_sys_inv hreach) hroom goal grant

/-- Without an external `newWorkVersion`, an already-equivalent record (`st = 3`)
on the fixed `workVer` can never become `publishedOnly` (`st = 2`) under
`ClientStep`: `apply` can only reassess the existing record. -/
theorem equivalent_cannot_publish_without_new_version {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s t : Sys} (hst : s.record.st = 3)
    (hpath : Path (ClientStep p author body grant) s t) :
    t.record.st = 3 ∧ ¬ satisfies .publishedOnly t := by
  suffices hst3 : t.record.st = 3 from ⟨hst3, fun h => by have := h.2.1; omega⟩
  induction hpath with
  | nil => exact hst
  | @cons s1 s2 s3 e _ ih =>
    cases e with
    | inspect hread hrec _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hne1 : s1.record.st ≠ 1 := by omega
      simp only [hne1, ↓reduceIte] at hrec; subst hrec
      subst heq; exact ih hst
    | applyPublish hread hint _ _ _ _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hspec := (IssueResult.intent_spec p _ hcw true true false true 1 1 true).1 (by rw [hint]; simp)
      rcases hspec.2.2.2.2.2.1 with h0 | h4 <;> (dsimp only at *; omega)
    | applyEquivalent hread _ heqStep _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hspec := (IssueResult.equivalent_spec p _ hcw true true true 1 _ 1 true).1 (by rw [heqStep]; simp)
      rcases hspec.2.2.2.2.2.1 with h0 | h4 <;> (dsimp only at *; omega)
    | reassess hread hre _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hreSpec := (IssueResult.reassess_spec p _ hcw).1 (by rw [hre]; simp)
      rw [IssueResult.step_reassess p _ hcw] at hre
      simp [hreSpec.2] at hre
      have hrRe := IssueResult.enc_inj hre.2.symm; subst hrRe; subst heq; exact ih hst
    | providerRevealPost => exact ih hst
    | providerRevealClose => exact ih hst
    | decideNo _ _ _ _ _ _ hread hauth _ _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hrDec := authorize_record_eq hauth; subst hrDec; subst heq; exact ih hst
    | decideYesClose _ _ _ _ _ _ _ hread hauth _ _ _ _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hrDec := authorize_record_eq hauth; subst hrDec; subst heq; exact ih hst

/-- Without a visible equivalent comment in `visibleListing`, a clean state
(`st = 0` or `st = 4`) can never reach `equivalentOnly` (`st = 3`) under
`ClientStep`. -/
theorem clean_without_visible_comment_cannot_be_equivalent {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s t : Sys}
    (hclean : s.record.st ≠ 3) (hnovis : visibleListing author body s = [])
    (hpost : s.postPending = none)
    (hpath : Path (ClientStep p author body grant) s t) :
    t.record.st ≠ 3 ∧ ¬ satisfies .equivalentOnly t := by
  suffices hne : t.record.st ≠ 3 from ⟨hne, fun h => hne h.2.1⟩
  induction hpath with
  | nil => exact hclean
  | @cons s1 s2 s3 e _ ih =>
    cases e with
    | inspect hread hrec _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      subst heq
      by_cases h1 : s1.record.st = 1
      · simp only [h1, ↓reduceIte, hnovis, IssueProviderObservation.inspect, List.find?] at hrec
        have hr2 := IssueResult.enc_inj (Option.some.inj hrec.symm); subst hr2
        exact ih (by dsimp; omega) (by simpa [visibleListing, hpost] using hnovis) (by simp [hpost])
      · simp only [h1, ↓reduceIte] at hrec; subst hrec
        exact ih hclean (by simp [visibleListing, hpost] at hnovis ⊢; exact hnovis) (by split <;> simp [hpost])
    | applyPublish hread hint _ _ _ hpub _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hintSpec := (IssueResult.intent_spec p _ hcw true true false true 1 1 true).1 (by rw [hint]; simp)
      have hrInt := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst hrInt
      have hrPub := IssueResult.enc_inj (IssueResult.publish_result p _ hintSpec.2.2.1 true _ hpub); subst hrPub
      subst heq
      exact ih (by dsimp; decide) (by simpa [visibleListing, hpost] using hnovis) rfl
    | applyEquivalent _ hvis _ _ _ =>
      obtain ⟨c, hc, _⟩ := hvis; rw [hnovis] at hc; cases hc
    | reassess hread hre _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hreSpec := (IssueResult.reassess_spec p _ hcw).1 (by rw [hre]; simp)
      rw [IssueResult.step_reassess p _ hcw] at hre
      simp [hreSpec.2] at hre
      have hrRe := IssueResult.enc_inj hre.2.symm; subst hrRe; subst heq
      exact ih hclean hnovis hpost
    | providerRevealPost hp => rw [hpost] at hp; cases hp
    | providerRevealClose => exact ih hclean hnovis hpost
    | decideNo _ _ _ _ _ _ hread hauth _ _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hrDec := authorize_record_eq hauth; subst hrDec; subst heq
      exact ih hclean hnovis hpost
    | decideYesClose _ _ _ _ _ _ _ hread hauth _ _ _ _ heq =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
      have hrDec := authorize_record_eq hauth; subst hrDec; subst heq
      exact ih hclean hnovis hpost

/-- Without a sourced `yes` human grant for `s.stateVer`, an open issue can
never be closed under `ClientStep`. -/
theorem open_without_yes_grant_cannot_close {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s t : Sys}
    (hopen : s.remoteClosed = false)
    (hnoYes : ∀ g, grant = some g → g.yes = false ∨ g.stateVer ≠ s.stateVer)
    (hpath : Path (ClientStep p author body grant) s t) :
    t.remoteClosed = false ∧ t.providerCloses = s.providerCloses := by
  induction hpath with
  | nil => exact ⟨hopen, rfl⟩
  | cons e _ ih =>
    cases e with
    | inspect _ _ _ heq => subst heq; exact ih hopen hnoYes
    | applyPublish _ _ _ _ _ _ _ heq => subst heq; exact ih hopen hnoYes
    | applyEquivalent _ _ _ _ heq => subst heq; exact ih hopen hnoYes
    | reassess _ _ _ heq => subst heq; exact ih hopen hnoYes
    | providerRevealPost => exact ih hopen hnoYes
    | providerRevealClose => exact ih hopen hnoYes
    | decideNo _ _ _ _ _ _ _ _ _ _ heq => subst heq; exact ih hopen hnoYes
    | decideYesClose hgr _ hgYes _ _ hgVer _ _ _ _ _ _ _ _ =>
      rcases hnoYes _ hgr with hf | hne
      · rw [hgYes] at hf; cases hf
      · exact absurd hgVer hne

def audited : List Lean.Name := [
  ``reveal_and_inspect_settles_post,
  ``reveal_and_inspect_settles_close,
  ``decide_from_published_open,
  ``authorized_progress_from_clean,
  ``invariant_classified_progress,
  ``reachable_prefix_classified_progress,
  ``equivalent_cannot_publish_without_new_version,
  ``clean_without_visible_comment_cannot_be_equivalent,
  ``open_without_yes_grant_cannot_close
]

end KanderFormal.Proofs.IssueProviderProgress

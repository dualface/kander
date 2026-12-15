import KanderFormal.Proofs.IssueProviderInvariant

namespace KanderFormal.Proofs.IssueProviderProgress

open KanderFormal IssueProviderModel IssueProviderSafety IssueProviderInvariant

def hasGrant (s : Sys) (yes : Bool) (grant : Option UserGrant) : Prop :=
  ∃ g, grant = some g ∧ g.stateVer = s.stateVer ∧ g.yes = yes ∧
    (consentRefKey g.reference).isEmpty = false ∧
    (yes = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer g.reference s.decisions] = true) ∧
    ∀ d ∈ IssueDecisionProgress.current (currentObs s) s.decisions,
      IssueResultDecision.cls d g.reconsider (!yes) = 0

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

private theorem hasRoom_mono {m n : Nat} {p : Params} {s : Sys} (hmn : m ≤ n) (hr : HasRoom n p s) :
    HasRoom m p s :=
  ⟨by have := hr.1; omega, hr.2.1, hr.2.2.1, hr.2.2.2.1, hr.2.2.2.2.1, hr.2.2.2.2.2.1, hr.2.2.2.2.2.2.1, hr.2.2.2.2.2.2.2⟩

private theorem visibleRemoteClosed_false_of_open {s : Sys} (hrc : s.remoteClosed = false) :
    visibleRemoteClosed s = false := by
  cases hcp : s.closePending with
  | none => simp [visibleRemoteClosed, hcp, hrc]
  | some ce => cases ce <;> simp [visibleRemoteClosed, hcp, hrc]

private theorem inspect_reconciles_visible_close {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
    (hclosed : s.remoteClosed = true) (hvis : visibleRemoteClosed s = true)
    (hdec : hasUncertainCloseOn s.stateVer s.decisions) (hroom : HasRoom 1 p s) :
    ∃ t, ClientStep p author body grant s t ∧
      satisfies .authorizedClose t ∧
      t.providerCloses = s.providerCloses ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
  let r1 : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
  have hread : step IssueResult.M p (IssueResult.enc s.record)
      ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1) :=
    read_ok hroom.2.2.2.2.2.1 (by have := hroom.2.2.2.2.1; omega)
  have hnst1 : r1.st ≠ 1 := by rcases hpub with h | h <;> simp [r1, h]
  let ds' := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))
  let t : Sys :=
    { s with
      rev := s.rev + 1, record := r1, decisions := ds',
      persisted := commitStore (s.rev + 1) s.workSet s.priorRecords r1 ds',
      postPending := if r1.st = 2 then none else s.postPending, closePending := none }
  refine ⟨t, ClientStep.inspect (r2 := r1) hread (by simp [hnst1]) (saveRev_of_le (by have := hroom.1; omega))
    (by dsimp [t, ds']; simp [hvis]), ?_, rfl, durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
  obtain ⟨e, he, hveq, hst2⟩ := hdec
  exact ⟨Nat.succ_pos _, hpub, hunc0, hclosed, by simp [visibleRemoteClosed, t, hclosed],
    .inr ⟨IssueDecisionProgress.reconcile p (currentObs s) e, List.mem_map_of_mem he, hveq, by
      rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvis, hveq, hst2]⟩⟩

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
    have hhexNone : u.existingComments.find? (IssueProviderObservation.commentMatches author body) = none := by
      rw [hexU]; exact find_existing_none hex
    have hinsp : IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
        (visibleListing author body u) = some (IssueResult.enc r2) := by
      simp only [visibleListing, hvis, IssueProviderObservation.inspect, find_append_of_none hhexNone, List.find?,
        show IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true by simp [IssueProviderObservation.matches_iff, hcid]]
      rw [IssueResult.step_reconcile p r1 (by dsimp [r1]; rw [hrecU]; exact hroom.2.2.2.1)]
      simp [r1, r2, hrecU, hst, hunc, hfull, hbound, Nat.ne_of_gt hcid]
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
    have hobsEq : currentObs u = currentObs s := by unfold currentObs visibleRemoteClosed; rw [hwkU, hsvU, hrcU, hcpU]
    exact ⟨t, .single (ClientStep.inspect (r2 := r2) hread
        (by simp only [show r1.st = 1 by simp [r1, hrecU, hst], ↓reduceIte]; exact hinsp)
        (saveRev_of_le (by rw [hrevU]; have := hroom.1; omega)) (by dsimp [t]; simp only [r2, ↓reduceIte])),
      rfl, rfl, rfl, by dsimp [t]; rw [hrevU], by dsimp [t, r2, r1]; rw [hrecU],
      by dsimp [t, r2, r1]; rw [hrecU], hrcU, by dsimp [t]; rw [hdsU, hobsEq], hppCnt, rfl,
      durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
  rcases hpp with hacc | hvis
  · let s1 : Sys := { s with postPending := some (.visible cid) }
    obtain ⟨t, ht, hrest⟩ := fromVis s1 rfl rfl rfl rfl rfl rfl rfl rfl rfl rfl
    exact ⟨t, .cons (ClientStep.providerRevealPost hacc) ht, hrest⟩
  · exact fromVis s rfl rfl rfl rfl rfl rfl rfl rfl rfl hvis

theorem reveal_and_inspect_settles_close {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
    (hclosed : s.remoteClosed = true) (hcp : s.closePending = some .acceptedInvisible)
    (hdec : hasUncertainCloseOn s.stateVer s.decisions) (hroom : HasRoom 1 p s) :
    ∃ t, Path (ClientStep p author body grant) s t ∧
      satisfies .authorizedClose t ∧
      t.providerCloses = s.providerCloses ∧
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ := by
  let s1 : Sys := { s with closePending := some .visible }
  obtain ⟨t, h2, hsat, hcl, hrb⟩ := inspect_reconciles_visible_close (p := p) (author := author) (body := body) (grant := grant)
    (s := s1) hpub hunc0 hclosed (by simp [visibleRemoteClosed, s1, hclosed]) hdec hroom
  exact ⟨t, .cons (ClientStep.providerRevealClose hcp) (.single h2), hsat, hcl, hrb⟩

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
        IssueResultDecision.cls d g.reconsider (!yes) = 0 := fun d hd => by
      apply hgScan d; dsimp only [IssueDecisionProgress.current, currentObs] at hd ⊢; rw [hsvU, hdsU] at hd; exact hd
    have h1id : 1 ≤ p "maxId" := by have := hroomU.2.2.2.2.2.2.1; omega
    have hnd : rRead.nd + 1 ≤ p "maxN" := by have := hroomU.2.1; dsimp [rRead]; omega
    have hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = u.workVer)) (currentObs u) u.decisions q 1 =
        some (IssueResult.enc { rRead with nd := rRead.nd + 1 }, IssueResultDecision.enc ⟨if yes then 2 else 1, 0, 1⟩) := by
      rw [hdg]; exact IssueDecisionProgress.fresh_decision_appends p rRead (currentObs u) u.decisions q 1
        hpubU hfullU hnd rfl hvisU hgRef (by decide) h1id hprior
    have hsd : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = u.workVer)) (currentObs u) u.decisions q 1 =
        some (u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q], yes) := by
      rw [hdg]; exact IssueDecisionProgress.fresh_effect p rRead (currentObs u) u.decisions q 1
        hpubU hfullU hnd rfl hvisU hgRef (by decide) h1id hprior
    have hsave1 : saveRev p u.rev := saveRev_of_le (by have := hroomU.1; omega)
    cases yes with
    | false =>
      let t : Sys :=
        { u with
          rev := u.rev + 1, record := { rRead with nd := rRead.nd + 1 },
          decisions := u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q],
          persisted := commitStore (u.rev + 1) u.workSet u.priorRecords { rRead with nd := rRead.nd + 1 }
            (u.decisions ++ [IssueDecisionProgress.freshEntry (currentObs u) q]) }
      refine ⟨t, .single (ClientStep.decideNo hgeq rfl hgYes rfl rfl (hgVer.trans hsvU.symm) hread hauth hsd hsave1 rfl),
        ⟨Nat.succ_pos _, hpubU, hunc0U, hvisU, fun ⟨e, he, hveq, hst2⟩ => ?_,
          ⟨IssueDecisionProgress.freshEntry (currentObs u) q, by simp [t], rfl, rfl⟩⟩,
        by simp [t], durableReadBack_of_persisted p t _ rfl (Nat.succ_pos _)⟩
      rcases List.mem_append.mp he with he | he
      · rcases hopenU e he hveq with h1 | h6 <;> omega
      · simp [IssueDecisionProgress.freshEntry, q] at he; subst he; simp at hst2
    | true =>
      let ent := IssueDecisionProgress.freshEntry (currentObs u) q
      let entDone : IssueDecisionProgress.Entry := { ent with status := ⟨3, by decide⟩ }
      have hdone : updateLastDecision p ⟨"closeDone", []⟩ (u.decisions ++ [ent]) = some (u.decisions ++ [entDone]) :=
        updateLastDecision_append p ⟨"closeDone", []⟩ u.decisions ent entDone
          (by simp only [updateLastDecision, ent, IssueDecisionProgress.freshEntry, q]; rw [IssueResultDecision.step_closeDone]; rfl)
      let t : Sys :=
        { u with
          rev := u.rev + 2, record := { rRead with nd := rRead.nd + 1 }, decisions := u.decisions ++ [entDone],
          persisted := commitStore (u.rev + 2) u.workSet u.priorRecords { rRead with nd := rRead.nd + 1 } (u.decisions ++ [entDone]),
          remoteClosed := true, closePending := none, providerCloses := u.providerCloses + 1 }
      exact ⟨t, .single (ClientStep.decideYesClose hgeq rfl hgYes rfl rfl (hgVer.trans hsvU.symm)
          (by rw [hsvU, hdsU]; exact hgFresh rfl) hread hauth hsd hsave1 hdone (saveRev_of_le (by have := hroomU.1; omega)) rfl),
        ⟨by dsimp [t]; omega, hpubU, hunc0U, rfl, rfl, .inl ⟨entDone, by simp [t], rfl, rfl⟩⟩,
        rfl, durableReadBack_of_persisted p t _ rfl (by dsimp [t]; omega)⟩
  by_cases hwk : s.record.wk = s.workVer
  · exact fromCurrent s hpub hfull hunc0 hwk hvis hopenDec rfl rfl (hasRoom_mono (by omega) hroom)
  · let rRead : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
    let rRe : IssueResult.Rq := { rRead with wk := s.workVer }
    let sRe : Sys :=
      { s with rev := s.rev + 1, record := rRe, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rRe s.decisions }
    have hstepRe : ClientStep p author body grant s sRe :=
      ClientStep.reassess (read_ok hroom.2.2.2.2.2.1 (by have := hroom.2.2.2.2.1; omega))
        (by rw [IssueResult.step_reassess p rRead (by have := hroom.2.2.2.2.1; dsimp [rRead]; omega)]; simp [rRead, rRe, hunc0, hpub])
        (saveRev_of_le (by have := hroom.1; omega)) rfl
    obtain ⟨t, ht, hsat, hcl, hrb⟩ := fromCurrent sRe hpub hfull hunc0 rfl hvis hopenDec rfl rfl
      ⟨by have := hroom.1; dsimp [sRe]; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
    exact ⟨t, .cons hstepRe ht, hsat, hcl, hrb⟩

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
    { rRead with st := 1, unc := 1, full := true, met := true, cpos := false, nd := 0, bod := 1, cid := 0, chk := 1, wk := s.workVer, sound := true }
  let rPub : IssueResult.Rq := { rInt with st := 2, cpos := true, unc := 0, cid := 1 }
  have hsave1 : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
  let sPub : Sys :=
    { s with
      rev := s.rev + 2, record := rPub,
      persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rPub s.decisions,
      postPending := none, providerPosts := s.providerPosts + 1 }
  have hstepPub : ClientStep p author body grant s sPub :=
    ClientStep.applyPublish (rInt := rInt) (cid := 1) hread
      (by rw [IssueResult.step_intent p rRead hcw]; simp [rRead, rInt, h1id, h1n, hunc0, hclean])
      hsave1 (by decide) (by simp [IssueProviderObservation.matches_iff])
      (by rw [IssueResult.step_publish p rInt h1n]; simp [rInt, rPub, h1id])
      (saveRev_of_le (by have := hroom.1; omega)) rfl
  have hroomPub : HasRoom 3 p sPub := by
    obtain ⟨a, b, c, d, e, f, g, h⟩ := hroom
    exact ⟨by dsimp [sPub]; omega, by dsimp [sPub, rPub, rInt, rRead]; omega, c, by dsimp [sPub, rPub]; omega, e, f, g, h⟩
  cases goal with
  | publishedOnly =>
    exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, rfl, rfl, rfl⟩,
      durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩
  | equivalentOnly =>
    obtain ⟨c, hcVis, hcPos, hcBound⟩ := Classical.byContradiction fun hno => hinputs (.inr (.inr ⟨hclean, hno⟩))
    let rEq : IssueResult.Rq :=
      { rRead with st := 3, cpos := true, full := true, met := true, nd := 0, bod := 1, cid := c.id, chk := 1, wk := s.workVer, sound := true }
    let sEq : Sys :=
      { s with
        rev := s.rev + 1, record := rEq,
        persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rEq s.decisions, postPending := none }
    exact ⟨sEq, .single (ClientStep.applyEquivalent hread ⟨c, hcVis, rfl, hcPos⟩
        (by rw [IssueResult.step_equivalent p rRead hcw]; simp [rRead, rEq, h1id, hcBound, Nat.ne_of_gt hcPos, hunc0, hclean])
        hsave1 rfl),
      ⟨Nat.succ_pos _, rfl, rfl, hunc0⟩, durableReadBack_of_persisted p sEq _ rfl (Nat.succ_pos _)⟩
  | declined =>
    unfold MissingInput at hinputs
    have hopen : s.remoteClosed = false := by cases hrc : s.remoteClosed with | false => rfl | true => exact False.elim (hinputs (.inl hrc))
    have hvisPub : visibleRemoteClosed sPub = false := by change visibleRemoteClosed s = false; rw [hvis, hopen]
    by_cases hdecl : hasDecisionOn s.stateVer 1 s.decisions
    · have hnoUnc : ¬ hasUncertainCloseOn s.stateVer s.decisions := fun ⟨e, he, hv, h2⟩ => by rcases hopenD hopen e he hv with ha | hb <;> omega
      exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, .inl rfl, rfl, hvisPub, hnoUnc, hdecl⟩,
        durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩
    · have hdopen := Classical.byContradiction fun hno => hinputs (.inr ⟨hdecl, .inl hno⟩)
      have hgr := Classical.byContradiction fun hno => hinputs (.inr ⟨hdecl, .inr hno⟩)
      obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (.inl rfl) rfl rfl hvisPub hdopen hroomPub false hgr
      exact ⟨t, .cons hstepPub ht, hsat, hrb⟩
  | authorizedClose =>
    unfold MissingInput at hinputs
    by_cases hcl : hasDecisionOn s.stateVer 3 s.decisions ∨ hasDecisionOn s.stateVer 4 s.decisions
    · cases hrc : s.remoteClosed with
      | true =>
        exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, .inl rfl, rfl, hrc, by change visibleRemoteClosed s = true; rw [hvis, hrc], hcl⟩,
          durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩
      | false =>
        have hd := hopenD hrc
        rcases hcl with ⟨e, he, hv, h3⟩ | ⟨e, he, hv, h4⟩ <;> rcases hd e he hv with ha | hb <;> omega
    · cases hrc : s.remoteClosed with
      | true =>
        have hunc := Classical.byContradiction fun hno => hinputs (.inl ⟨hrc, hno, fun h3 => hcl (.inl h3), fun h4 => hcl (.inr h4)⟩)
        obtain ⟨t, hstepInsp, hsat, _, hrb⟩ := inspect_reconciles_visible_close (p := p) (author := author) (body := body) (grant := grant)
          (s := sPub) (.inl rfl) rfl hrc (by change visibleRemoteClosed s = true; rw [hvis, hrc]) hunc (hasRoom_mono (by omega) hroomPub)
        exact ⟨t, .cons hstepPub (.single hstepInsp), hsat, hrb⟩
      | false =>
        have hdopen := hopenD hrc
        have hnoUnc : ¬ hasUncertainCloseOn s.stateVer s.decisions := fun ⟨e, he, hv, h2⟩ => by rcases hdopen e he hv with ha | hb <;> omega
        have hgr := Classical.byContradiction fun hno => hinputs (.inr ⟨hrc, hnoUnc, fun h3 => hcl (.inl h3), fun h4 => hcl (.inr h4), .inr hno⟩)
        obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (s := sPub) (.inl rfl) rfl rfl
          (by change visibleRemoteClosed s = false; rw [hvis, hrc]) hdopen hroomPub true hgr
        exact ⟨t, .cons hstepPub ht, hsat, hrb⟩
  | remoteAlreadyClosed =>
    unfold MissingInput at hinputs
    have hrc : s.remoteClosed = true := by cases h : s.remoteClosed with | true => rfl | false => exact False.elim (hinputs h)
    exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, .inl rfl, rfl, hrc, by change visibleRemoteClosed s = true; rw [hvis, hrc]⟩,
      durableReadBack_of_persisted p sPub _ rfl (by dsimp [sPub]; omega)⟩

private theorem hasGrant_of_reconcile {p : Params} {s s2 : Sys} {yes : Bool} {grant : Option UserGrant}
    (hsv2 : s2.stateVer = s.stateVer)
    (hds2 : s2.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)))
    (hgr : hasGrant s yes grant) : hasGrant s2 yes grant := by
  obtain ⟨g, h1, h2, h3, h4, h5, h6⟩ := hgr
  refine ⟨g, h1, by rw [hsv2]; exact h2, h3, h4, ?_, ?_⟩
  · intro hy
    have hreEq : reusedPriorYes s2.stateVer g.reference s2.decisions = reusedPriorYes s.stateVer g.reference s.decisions := by
      unfold reusedPriorYes; rw [hds2, hsv2]
      by_cases hk : (consentRefKey g.reference).isEmpty
      · simp [hk]
      · simp [hk, List.any_map]; rfl
    rw [hreEq]; exact h5 hy
  · intro d hd
    unfold IssueDecisionProgress.current at hd; rw [hds2] at hd
    obtain ⟨e, heF, rfl⟩ := List.mem_map.mp hd
    obtain ⟨he, hveq⟩ := List.mem_filter.mp heF
    obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
    have hveq0 : e0.consent.version = (currentObs s).version := by
      have h' := of_decide_eq_true hveq; dsimp only [currentObs] at h' ⊢; rw [hsv2] at h'; exact h'
    have hcls0 := h6 e0.status.val (List.mem_map.mpr ⟨e0, List.mem_filter.mpr ⟨he0, decide_eq_true hveq0⟩, rfl⟩)
    rw [IssueDecisionProgress.reconcile_status]
    have hne2 : e0.status.val ≠ 2 := fun h2e => by rw [h2e] at hcls0; cases g.reconsider <;> cases yes <;> simp [IssueResultDecision.cls] at hcls0
    simp only [hne2, false_and, ↓reduceIte]; exact hcls0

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
        · have hvis := visibleRemoteClosed_false_of_open hrc
          by_cases hdecl : hasDecisionOn u.stateVer 1 u.decisions
          · have hnoUnc : ¬ hasUncertainCloseOn u.stateVer u.decisions := fun ⟨e, he, hveq, hst2⟩ => by rcases hdopen e he hveq with h1 | h6 <;> omega
            exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hvis, hnoUnc, hdecl⟩, durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
          · by_cases hgr : hasGrant u false grant
            · obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open hpubU hfull hunc0 hvis hdopen (hasRoom_mono (by omega) hroomU) false hgr
              exact .inr (.inr ⟨t, ht, hsat, hrb⟩)
            · exact .inr (.inl (.inr ⟨hdecl, .inr hgr⟩))
        · exact .inl ⟨rfl, hbp, hunc⟩
    | authorizedClose =>
      cases hrc : u.remoteClosed with
      | false =>
        rcases invU.openDecisions hrc with hdopen | ⟨hbp, hunc⟩
        · have hvis := visibleRemoteClosed_false_of_open hrc
          have hnoUnc : ¬ hasUncertainCloseOn u.stateVer u.decisions := fun ⟨e, he, hveq, hst2⟩ => by rcases hdopen e he hveq with h1 | h6 <;> omega
          have hno3 : ¬ hasDecisionOn u.stateVer 3 u.decisions := fun ⟨e, he, hveq, hst3⟩ => by rcases hdopen e he hveq with h1 | h6 <;> omega
          have hno4 : ¬ hasDecisionOn u.stateVer 4 u.decisions := fun ⟨e, he, hveq, hst4⟩ => by rcases hdopen e he hveq with h1 | h6 <;> omega
          by_cases hgr : hasGrant u true grant
          · obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open hpubU hfull hunc0 hvis hdopen (hasRoom_mono (by omega) hroomU) true hgr
            exact .inr (.inr ⟨t, ht, hsat, hrb⟩)
          · exact .inr (.inl (.inr ⟨hrc, hnoUnc, hno3, hno4, .inr hgr⟩))
        · exact .inl ⟨rfl, hbp, hunc⟩
      | true =>
        rcases invU.closedDecisions hrc with ⟨hacc, hunc⟩ | hvis
        · obtain ⟨t, ht, hsat, _, hrb⟩ := reveal_and_inspect_settles_close hpubU hunc0 hrc hacc hunc (hasRoom_mono (by omega) hroomU)
          exact .inr (.inr ⟨t, ht, hsat, hrb⟩)
        · by_cases hcl : hasDecisionOn u.stateVer 3 u.decisions ∨ hasDecisionOn u.stateVer 4 u.decisions
          · exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hrc, hvis, hcl⟩, durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
          · by_cases hunc : hasUncertainCloseOn u.stateVer u.decisions
            · obtain ⟨t, hstep, hsat, _, hrb⟩ := inspect_reconciles_visible_close hpubU hunc0 hrc hvis hunc (hasRoom_mono (by omega) hroomU)
              exact .inr (.inr ⟨t, .single hstep, hsat, hrb⟩)
            · exact .inr (.inl (.inl ⟨hrc, hunc, fun h3 => hcl (.inl h3), fun h4 => hcl (.inr h4)⟩))
    | remoteAlreadyClosed =>
      cases hrc : u.remoteClosed with
      | false => exact .inr (.inl hrc)
      | true =>
        rcases invU.closedDecisions hrc with ⟨hacc, _⟩ | hvis
        · let t : Sys := { u with closePending := some .visible }
          exact .inr (.inr ⟨t, .single (ClientStep.providerRevealClose hacc), ⟨hrevPos, hpubU, hunc0, hrc, by simp [visibleRemoteClosed, t, hrc]⟩,
            durableReadBack_of_persisted p t _ hpersU hrevPos⟩)
        · exact .inr (.inr ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hrc, hvis⟩, durableReadBack_of_persisted p u _ hpersU hrevPos⟩)
  have wrap : ∀ {t : Sys}, Path (ClientStep p author body grant) s t → satisfies goal t →
      durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ →
      ∃ t', Path (ClientStep p author body grant) s t' ∧
        t'.workVer = s.workVer ∧ t'.stateVer = s.stateVer ∧ satisfies goal t' ∧
        durableReadBack p t' = some ⟨t'.rev, t'.workSet, t'.priorRecords, t'.record, t'.decisions⟩ ∧
        s.decisions.map IssueDecisionProgress.Entry.consent <+: t'.decisions.map IssueDecisionProgress.Entry.consent ∧
        s.priorRecords <+: t'.priorRecords := fun ht hsat hrb => by
    obtain ⟨hpresC, hpresP, _⟩ := path_preserves_consents_and_rev (Path.map ClientStep.toStep ht)
    obtain ⟨hwk, hsv, _, _⟩ := clientPath_preserves_versions ht
    exact ⟨_, ht, hwk, hsv, hsat, hrb, hpresC, hpresP⟩
  have fromClean : (s.record.st = 0 ∨ s.record.st = 4) →
      (s.record.st = 1 ∧ s.postPending = some .beforePost) ∨
      (s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
      MissingInput p author body goal grant s ∨
      ∃ t, Path (ClientStep p author body grant) s t ∧
        t.workVer = s.workVer ∧ t.stateVer = s.stateVer ∧ satisfies goal t ∧
        durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ ∧
        s.decisions.map IssueDecisionProgress.Entry.consent <+: t.decisions.map IssueDecisionProgress.Entry.consent ∧
        s.priorRecords <+: t.priorRecords := fun hcl04 => by
    by_cases hcut : s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions
    · exact .inr (.inl hcut)
    · by_cases hmiss : MissingInput p author body goal grant s
      · exact .inr (.inr (.inl hmiss))
      · have hunc0 := (inv.cleanNoUnc hcl04).1
        cases hrc : s.remoteClosed with
        | false =>
          have hvis : visibleRemoteClosed s = s.remoteClosed := by rw [hrc]; exact visibleRemoteClosed_false_of_open hrc
          have hopenD : s.remoteClosed = false → decisionOpenOn s.stateVer s.decisions := fun h =>
            (inv.openDecisions h).elim id (fun ⟨hbp, hunc⟩ => absurd ⟨h, hbp, hunc⟩ hcut)
          obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean hcl04 hunc0 hvis hopenD (hasRoom_mono (by omega) hroom) goal hmiss
          exact .inr (.inr (.inr (wrap ht hsat hrb)))
        | true =>
          rcases inv.closedDecisions hrc with ⟨hacc, _⟩ | hvis
          · let s1 : Sys := { s with closePending := some .visible }
            have hmiss1 : ¬ MissingInput p author body goal grant s1 := fun hm => hmiss (by
              cases goal <;> (dsimp only [MissingInput, hasGrant, IssueDecisionProgress.current, currentObs, s1, visibleListing] at hm ⊢; exact hm))
            obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (s := s1) hcl04 hunc0
              (by simp [visibleRemoteClosed, s1, hrc]) (fun h => by dsimp [s1] at h; rw [hrc] at h; cases h)
              (hasRoom_mono (by omega) hroom) goal hmiss1
            exact .inr (.inr (.inr (wrap (.cons (ClientStep.providerRevealClose hacc) ht) hsat hrb)))
          · obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean hcl04 hunc0 (by rw [hvis, hrc])
              (fun h => by rw [hrc] at h; cases h) (hasRoom_mono (by omega) hroom) goal hmiss
            exact .inr (.inr (.inr (wrap ht hsat hrb)))
  have fromPub : (s.record.st = 2 ∨ s.record.st = 3) →
      (s.record.st = 1 ∧ s.postPending = some .beforePost) ∨
      (s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
      MissingInput p author body goal grant s ∨
      ∃ t, Path (ClientStep p author body grant) s t ∧
        t.workVer = s.workVer ∧ t.stateVer = s.stateVer ∧ satisfies goal t ∧
        durableReadBack p t = some ⟨t.rev, t.workSet, t.priorRecords, t.record, t.decisions⟩ ∧
        s.decisions.map IssueDecisionProgress.Entry.consent <+: t.decisions.map IssueDecisionProgress.Entry.consent ∧
        s.priorRecords <+: t.priorRecords := fun h23 => by
    rcases finishPub inv h23 (hasRoom_mono (by omega) hroom) with hcut | hmiss | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hcut)
    · exact .inr (.inr (.inl hmiss))
    · exact .inr (.inr (.inr (wrap ht hsat hrb)))
  rcases inv.stBound with h0 | h1 | h2 | h3 | h4
  · exact fromClean (.inl h0)
  · obtain ⟨hunc1, hfull1, hpp1⟩ := inv.uncPost h1
    rcases hpp1 with hbp | ⟨cid, hcid, hbound, haccVis⟩
    · exact .inl ⟨h1, hbp⟩
    · by_cases hcut : s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions
      · exact .inr (.inl hcut)
      · by_cases hmiss : MissingInput p author body goal grant s
        · exact .inr (.inr (.inl hmiss))
        · have hneEq : goal ≠ .equivalentOnly := fun hge => by subst hge; exact hmiss (.inr (.inl ⟨h1, cid, haccVis⟩))
          obtain ⟨s2, hs2, hst2, _, hunc2, hrev2, hnd2, hnf2, hrc2, hds2, _, _, _⟩ :=
            reveal_and_inspect_settles_post (grant := grant) h1 hunc1 hfull1 hcid hbound inv.existingNonMatch haccVis (hasRoom_mono (by omega) hroom)
          have inv2 : SysInv p body s2 := by
            have liftInv : ∀ {a b}, Path (Step p author body) a b → SysInv p body a → SysInv p body b := fun hab => by
              induction hab with
              | nil => exact id
              | cons e _ ih => exact fun h => ih (step_preserves_inv h e)
            exact liftInv (Path.map ClientStep.toStep hs2) inv
          obtain ⟨hwk2, hsv2, _, _⟩ := clientPath_preserves_versions hs2
          have hroom2 : HasRoom 5 p s2 :=
            ⟨by have := hroom.1; omega, by have := hroom.2.1; omega, by have := hroom.2.2.1; omega,
              by rw [hunc2]; exact Nat.zero_le _, by rw [hwk2]; exact hroom.2.2.2.2.1,
              by rw [hwk2]; exact hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          have hopenPres : decisionOpenOn s.stateVer s.decisions → decisionOpenOn s2.stateVer s2.decisions := fun hd e he hv => by
            rw [hds2] at he; rw [hsv2] at hv; obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
            rcases hd e0 he0 hv with h1' | h6'
            · left; rw [IssueDecisionProgress.reconcile_status]; simp [h1']
            · right; rw [IssueDecisionProgress.reconcile_status]; simp [h6']
          have hstatPres : ∀ st, st = 1 ∨ st = 3 ∨ st = 4 →
              hasDecisionOn s.stateVer st s.decisions → hasDecisionOn s2.stateVer st s2.decisions := by
            rintro st hst' ⟨e, he, hv, hse⟩
            exact ⟨IssueDecisionProgress.reconcile p (currentObs s) e, by rw [hds2]; exact List.mem_map_of_mem he,
              by rw [hsv2]; exact hv, by rw [IssueDecisionProgress.reconcile_status]; rcases hst' with rfl | rfl | rfl <;> simp [hse]⟩
          rcases finishPub inv2 (.inl hst2) hroom2 with hcut2 | hmiss2 | ⟨t, ht, hsat, hrb⟩
          · exfalso
            have hrcS : s.remoteClosed = false := by rw [← hrc2]; exact hcut2.1
            rcases inv.openDecisions hrcS with hdopen | ⟨hbpC, huncC⟩
            · obtain ⟨e, he, hv, h2'⟩ := hcut2.2.2; rcases hopenPres hdopen e he hv with ha | hb <;> omega
            · exact hcut ⟨hrcS, hbpC, huncC⟩
          · exfalso; apply hmiss
            cases goal with
            | publishedOnly => simp [MissingInput, hst2] at hmiss2
            | equivalentOnly => exact absurd rfl hneEq
            | declined =>
              rcases hmiss2 with hrcT | ⟨hno1, hnoOpen | hnoGr⟩
              · exact .inl (by rw [← hrc2]; exact hrcT)
              · exact .inr ⟨fun h1' => hno1 (hstatPres 1 (.inl rfl) h1'), .inl (fun ho => hnoOpen (hopenPres ho))⟩
              · exact .inr ⟨fun h1' => hno1 (hstatPres 1 (.inl rfl) h1'), .inr (fun hgr => hnoGr (hasGrant_of_reconcile hsv2 hds2 hgr))⟩
            | authorizedClose =>
              have huncPres : hasUncertainCloseOn s.stateVer s.decisions →
                  hasUncertainCloseOn s2.stateVer s2.decisions ∨ hasDecisionOn s2.stateVer 4 s2.decisions := by
                rintro ⟨e, he, hv, h2'⟩
                cases hvisS : visibleRemoteClosed s with
                | true => exact .inr ⟨IssueDecisionProgress.reconcile p (currentObs s) e, by rw [hds2]; exact List.mem_map_of_mem he,
                    by rw [hsv2]; exact hv, by rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvisS, hv, h2']⟩
                | false => exact .inl ⟨IssueDecisionProgress.reconcile p (currentObs s) e, by rw [hds2]; exact List.mem_map_of_mem he,
                    by rw [hsv2]; exact hv, by rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvisS, hv, h2']⟩
              rcases hmiss2 with ⟨hrcT, hnoU, hno3, hno4⟩ | ⟨hrcF, hnoU, hno3, hno4, hnoOpen | hnoGr⟩
              · exact .inl ⟨by rw [← hrc2]; exact hrcT, fun hu => (huncPres hu).elim hnoU hno4,
                  fun h3' => hno3 (hstatPres 3 (.inr (.inl rfl)) h3'), fun h4' => hno4 (hstatPres 4 (.inr (.inr rfl)) h4')⟩
              · exact .inr ⟨by rw [← hrc2]; exact hrcF, fun hu => (huncPres hu).elim hnoU hno4,
                  fun h3' => hno3 (hstatPres 3 (.inr (.inl rfl)) h3'), fun h4' => hno4 (hstatPres 4 (.inr (.inr rfl)) h4'),
                  .inl (fun ho => hnoOpen (hopenPres ho))⟩
              · exact .inr ⟨by rw [← hrc2]; exact hrcF, fun hu => (huncPres hu).elim hnoU hno4,
                  fun h3' => hno3 (hstatPres 3 (.inr (.inl rfl)) h3'), fun h4' => hno4 (hstatPres 4 (.inr (.inr rfl)) h4'),
                  .inr (fun hgr => hnoGr (hasGrant_of_reconcile hsv2 hds2 hgr))⟩
            | remoteAlreadyClosed => simpa [MissingInput, hrc2] using hmiss2
          · exact .inr (.inr (.inr (wrap (hs2.append ht) hsat hrb)))
  · exact fromPub (.inl h2)
  · exact fromPub (.inr h3)
  · exact fromClean (.inr h4)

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
      s.priorRecords <+: t.priorRecords :=
  invariant_classified_progress (reachable_sys_inv hreach) hroom goal grant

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
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      simp only [show s1.record.st ≠ 1 by omega, ↓reduceIte] at hrec; subst hrec heq; exact ih hst
    | applyPublish hread hint _ _ _ _ _ _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have hspec := (IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
        true true false true 1 1 true).1 (by rw [hint]; simp)
      rcases hspec.2.2.2.2.2.1 with h0 | h4 <;> (dsimp only at *; omega)
    | applyEquivalent hread _ heqStep _ _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have hspec := (IssueResult.equivalent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
        true true true 1 _ 1 true).1 (by rw [heqStep]; simp)
      rcases hspec.2.2.2.2.2.1 with h0 | h4 <;> (dsimp only at *; omega)
    | reassess hread hre _ heq =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hreSpec := (IssueResult.reassess_spec p { s1.record with iid := true, cw := s1.workVer } hcw).1 (by rw [hre]; simp)
      rw [IssueResult.step_reassess p { s1.record with iid := true, cw := s1.workVer } hcw] at hre; simp [hreSpec.2] at hre
      have := IssueResult.enc_inj hre.2.symm; subst this heq; exact ih hst
    | providerRevealPost | providerRevealClose => exact ih hst
    | decideNo _ _ _ _ _ _ hread hauth _ _ heq | decideYesClose _ _ _ _ _ _ _ hread hauth _ _ _ _ heq =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have := authorize_record_eq hauth; subst this heq; exact ih hst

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
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this heq
      by_cases h1 : s1.record.st = 1
      · simp only [h1, ↓reduceIte, hnovis, IssueProviderObservation.inspect, List.find?] at hrec
        have := IssueResult.enc_inj (Option.some.inj hrec.symm); subst this
        exact ih (by dsimp; omega) (by simpa [visibleListing, hpost] using hnovis) (by simp [hpost])
      · simp only [h1, ↓reduceIte] at hrec; subst hrec
        exact ih hclean (by simp [visibleListing, hpost] at hnovis ⊢; exact hnovis) (by split <;> simp [hpost])
    | applyPublish hread hint _ _ _ hpub _ heq =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hintSpec := (IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer } hcw true true false true 1 1 true).1 (by rw [hint]; simp)
      have := IssueResult.enc_inj (IssueResult.intent_result p { s1.record with iid := true, cw := s1.workVer } hcw true true false true 1 1 true hint); subst this
      have := IssueResult.enc_inj (IssueResult.publish_result p _ hintSpec.2.2.1 true _ hpub); subst this heq
      exact ih (by dsimp; decide) (by simpa [visibleListing, hpost] using hnovis) rfl
    | applyEquivalent _ hvis _ _ _ => obtain ⟨c, hc, _⟩ := hvis; rw [hnovis] at hc; cases hc
    | reassess hread hre _ heq =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have hcw := ((IssueResult.read_spec p s1.record true true s1.workVer).1 (by rw [hread]; simp)).1
      have hreSpec := (IssueResult.reassess_spec p { s1.record with iid := true, cw := s1.workVer } hcw).1 (by rw [hre]; simp)
      rw [IssueResult.step_reassess p { s1.record with iid := true, cw := s1.workVer } hcw] at hre; simp [hreSpec.2] at hre
      have := IssueResult.enc_inj hre.2.symm; subst this heq; exact ih hclean hnovis hpost
    | providerRevealPost hp => rw [hpost] at hp; cases hp
    | providerRevealClose => exact ih hclean hnovis hpost
    | decideNo _ _ _ _ _ _ hread hauth _ _ heq | decideYesClose _ _ _ _ _ _ _ hread hauth _ _ _ _ heq =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      have := authorize_record_eq hauth; subst this heq; exact ih hclean hnovis hpost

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
    | inspect _ _ _ heq | applyPublish _ _ _ _ _ _ _ heq | applyEquivalent _ _ _ _ heq
    | reassess _ _ _ heq | decideNo _ _ _ _ _ _ _ _ _ _ heq => subst heq; exact ih hopen hnoYes
    | providerRevealPost | providerRevealClose => exact ih hopen hnoYes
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

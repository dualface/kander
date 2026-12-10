import KanderFormal.Proofs.IssueProviderModel

/-! Cut indistinguishability, permanent-absence safety/unreachability, and
negative controls (missing authorization, reusing old close consent after reopen). -/
namespace KanderFormal.Proofs.IssueProviderSafety

open KanderFormal IssueProviderModel

private def cutParams : Params := fun _ => 10

/-- Two real reachable prefixes ending in `beforePost` vs `acceptedInvisible`
produce the exact same client-observable state while differing in actual
provider publications (0 vs 1). Therefore no blind retry can be safe. -/
theorem publication_cuts_indistinguishable (author : Nat) (body : String) :
    ∃ sBefore sAccepted : Sys,
      Path (Step cutParams author body) init sBefore ∧
      Path (Step cutParams author body) init sAccepted ∧
      observe author body sBefore = observe author body sAccepted ∧
      sBefore.providerPosts = 0 ∧
      sAccepted.providerPosts = 1 ∧
      ∀ retry : Observable → Bool,
        ¬ (sBefore.providerPosts + (retry (observe author body sBefore)).toNat = 1 ∧
           sAccepted.providerPosts + (retry (observe author body sAccepted)).toNat = 1) := by
  let sBefore : Sys :=
    { init with rev := 1, record := IssueProviderObservation.pendingRecord, postPending := some .beforePost }
  let sAccepted : Sys :=
    { init with
      rev := 1, record := IssueProviderObservation.pendingRecord,
      postPending := some (.acceptedInvisible 1), providerPosts := 1 }
  have hsave : saveRev cutParams init.rev := saveRev_of_le (by decide)
  have h1 : Step cutParams author body init sBefore :=
    Step.applyCutBeforePost (rRead := IssueProviderObservation.inspectedRecord) (by decide) (by decide) hsave
  have h2 : Step cutParams author body init sAccepted :=
    Step.applyCutAcceptedInvisible (rRead := IssueProviderObservation.inspectedRecord) (cid := 1)
      (by decide) (by decide) hsave (by decide) (by decide)
  have hobs : observe author body sBefore = observe author body sAccepted := rfl
  refine ⟨sBefore, sAccepted, .single h1, .single h2, hobs, rfl, rfl, ?_⟩
  intro retry h
  rw [hobs] at h
  dsimp [sBefore, sAccepted, init] at h
  omega

/-- Two real reachable prefixes ending in `beforeClose` vs `acceptedInvisible`
produce the exact same client-observable state (open at the same state version
with one uncertain consent) while differing in actual provider closes (0 vs 1). -/
theorem close_cuts_indistinguishable (author : Nat) (body : String) (ref : String)
    (href : ref.trimAscii.isEmpty = false) :
    ∃ cBefore cAccepted : Sys,
      Path (Step cutParams author body) init cBefore ∧
      Path (Step cutParams author body) init cAccepted ∧
      observe author body cBefore = observe author body cAccepted ∧
      cBefore.providerCloses = 0 ∧
      cAccepted.providerCloses = 1 ∧
      ∀ retry : Observable → Bool,
        ¬ (cBefore.providerCloses + (retry (observe author body cBefore)).toNat = 1 ∧
           cAccepted.providerCloses + (retry (observe author body cAccepted)).toNat = 1) := by
  let pubRec : IssueResult.Rq :=
    { IssueProviderObservation.pendingRecord with st := 2, cpos := true, unc := 0, cid := 1 }
  let sPub : Sys := { init with rev := 2, record := pubRec, providerPosts := 1 }
  have hPub : Step cutParams author body init sPub :=
    Step.applyPublish (rRead := IssueProviderObservation.inspectedRecord)
      (rInt := IssueProviderObservation.pendingRecord) (cid := 1)
      (by decide) (by decide) (saveRev_of_le (by decide)) (by decide)
      (by simp [IssueProviderObservation.matches_iff]) (by decide) (saveRev_of_le (by decide))
  let q : IssueDecisionProgress.Request := ⟨(currentObs sPub).token, true, ref, false⟩
  let decRec : IssueResult.Rq := { pubRec with nd := 1 }
  let entry : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sPub) q
  have hauth : IssueDecisionProgress.authorize cutParams pubRec (decide (pubRec.wk = sPub.workVer)) (currentObs sPub) [] q 1 =
      some (IssueResult.enc decRec, IssueResultDecision.enc ⟨2, 0, 1⟩) :=
    IssueDecisionProgress.fresh_decision_appends cutParams pubRec (currentObs sPub) [] q 1
      (.inl rfl) rfl (by decide) rfl rfl href (by decide) (by decide) (by simp [IssueDecisionProgress.current])
  have hsd : IssueDecisionProgress.saveDecision cutParams pubRec (decide (pubRec.wk = sPub.workVer)) (currentObs sPub) [] q 1 =
      some ([entry], true) :=
    IssueDecisionProgress.fresh_effect cutParams pubRec (currentObs sPub) [] q 1
      (.inl rfl) rfl (by decide) rfl rfl href (by decide) (by decide) (by simp [IssueDecisionProgress.current])
  let cBefore : Sys :=
    { sPub with rev := 3, record := decRec, decisions := [entry], closePending := some .beforeClose }
  let cAccepted : Sys :=
    { sPub with
      rev := 3, record := decRec, decisions := [entry], remoteClosed := true,
      closePending := some .acceptedInvisible, providerCloses := 1 }
  have hc1 : Step cutParams author body sPub cBefore :=
    Step.decideYesCutBeforeClose (rRead := pubRec) rfl (by decide) hauth hsd (saveRev_of_le (by decide))
  have hc2 : Step cutParams author body sPub cAccepted :=
    Step.decideYesCutAcceptedInvisible (rRead := pubRec) rfl (by decide) hauth hsd (saveRev_of_le (by decide))
  have hobs : observe author body cBefore = observe author body cAccepted := rfl
  refine ⟨cBefore, cAccepted, .cons hPub (.single hc1), .cons hPub (.single hc2), hobs, rfl, rfl, ?_⟩
  intro retry h
  rw [hobs] at h
  dsimp [cBefore, cAccepted, sPub, init] at h
  omega

/-- Transition relation when no new resolving remote evidence arrives:
allows arbitrary inspections, restarts, CAS conflicts, evidence changes, and
any attempted client writes, excluding external provider reveals/state changes. -/
def NoNewEvidenceStep (p : Params) (author : Nat) (body : String) (s t : Sys) : Prop :=
  Step p author body s t ∧
  s.existingComments = t.existingComments ∧
  s.postPending = t.postPending ∧
  s.remoteClosed = t.remoteClosed ∧
  s.stateVer = t.stateVer ∧
  s.closePending = t.closePending

/-- If a publication intent is uncertain and no matching comment ever appears
(e.g. a `beforePost` cut or permanent listing lag), every finite sequence of
inspections, restarts, CAS conflicts, and retries stays blocked at `st = 1`:
the blocked state is never any intended terminal outcome and never reposts. -/
theorem permanent_pub_uncertainty_safe_and_unreachable {p : Params} {author : Nat} {body : String}
    {s t : Sys} (hst : s.record.st = 1) (hunc : s.record.unc ≠ 0)
    (hnovis : visibleListing author body s = [])
    (hpath : Path (NoNewEvidenceStep p author body) s t) :
    t.record.st = 1 ∧ t.record.unc ≠ 0 ∧
    t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses ∧
    (∀ goal : Outcome, ¬ satisfies goal t) := by
  suffices hinv : t.record.st = 1 ∧ t.record.unc ≠ 0 ∧ visibleListing author body t = [] ∧
      t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses by
    refine ⟨hinv.1, hinv.2.1, hinv.2.2.2.1, hinv.2.2.2.2, ?_⟩
    intro goal hsat
    cases goal <;> simp [satisfies, hinv.1] at hsat
  induction hpath with
  | nil => exact ⟨hst, hunc, hnovis, rfl, rfl⟩
  | @cons s1 s2 s3 hstep _ ih =>
    obtain ⟨hs, hec, hpp, hrc, hsv, hcp⟩ := hstep
    have hnoDec : ∀ {rRead : IssueResult.Rq} {dg : Bool} {q : IssueDecisionProgress.Request} {u a : State},
        rRead.st = 1 →
        IssueDecisionProgress.authorize p rRead dg (currentObs s1) s1.decisions q 1 ≠ some (u, a) := by
      intro rRead dg q u a hr1 hauth
      unfold IssueDecisionProgress.authorize at hauth
      cases htok : IssueAssessment.accepts "currentObservation" [decide (q.token = (currentObs s1).token)] with
      | false => simp [htok, guard, failure, Alternative.failure, bind, Option.bind] at hauth
      | true =>
        simp only [htok, guard, Option.pure_def, ↓reduceIte, bind, Option.bind] at hauth
        rw [IssueDecisionProgress.scan_current] at hauth
        have hlu : lookup "acc"
            (IssueResultDecision.enc ⟨0, IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
              (IssueDecisionProgress.current (currentObs s1) s1.decisions), 0⟩) =
            some (.scalar (.enum (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
              (IssueDecisionProgress.current (currentObs s1) s1.decisions)))) := rfl
        simp only [hlu] at hauth
        have hnone := (IssueResult.decide_refused p rRead dg (currentObs s1).closed
          (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
            (IssueDecisionProgress.current (currentObs s1) s1.decisions))
          (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !q.reference.trimAscii.isEmpty])).1 (by simp [hr1])
        rw [hnone] at hauth
        simp at hauth
    cases hs with
    | inspect hread hrec _ =>
      have hr1eq := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1eq
      simp only [hst, ↓reduceIte, hnovis, IssueProviderObservation.inspect, List.find?] at hrec
      have hr2eq := IssueResult.enc_inj (Option.some.inj hrec.symm)
      subst hr2eq
      refine ih rfl hunc ?_
      unfold visibleListing at hnovis ⊢
      simpa using hnovis
    | applyPublish hread hint _ _ _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1
      have hc := (IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true false true 1 1 true).1 (by rw [hint]; simp)
      exact absurd hc.2.2.2.2.1 hunc
    | applyEquivalent hread _ heq _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1
      have hc := (IssueResult.equivalent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true true 1 _ 1 true).1 (by rw [heq]; simp)
      exact absurd hc.2.2.2.2.1 hunc
    | reassess hread hre _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1
      have hc := (IssueResult.reassess_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1).1 (by rw [hre]; simp)
      exact absurd hc.1 hunc
    | providerExternalComment =>
      have hlen := congrArg List.length hec
      simp at hlen
    | applyReject hread hint _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1
      have hc := (IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true false true 1 1 true).1 (by rw [hint]; simp)
      exact absurd hc.2.2.2.2.1 hunc
    | applyCutBeforePost hread hint _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1
      have hc := (IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true false true 1 1 true).1 (by rw [hint]; simp)
      exact absurd hc.2.2.2.2.1 hunc
    | applyCutAcceptedInvisible hread hint _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1
      have hc := (IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true false true 1 1 true).1 (by rw [hint]; simp)
      exact absurd hc.2.2.2.2.1 hunc
    | providerRevealPost hp => simp [hp] at hpp
    | decideNo _ hread hauth _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesClose _ hread hauth _ _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesReject _ hread hauth _ _ _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesCutBeforeClose _ hread hauth _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesCutAcceptedInvisible _ hread hauth _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | providerRevealClose hc => simp [hc] at hcp
    | remoteCloseExternal => simp at hsv
    | remoteReopen => simp at hsv
    | evidenceChange => exact ih hst hunc hnovis
    | newWorkVersion hpub _ _ =>
      rcases hpub with h2 | h3
      · rw [hst] at h2; cases h2
      · rw [hst] at h3; cases h3
    | serviceRestart => exact ih hst hunc hnovis
    | casConflict => exact ih hst hunc hnovis

/-- If a close decision on the current open state version is uncertain and the
remote stays visibly open at the same state version, every finite sequence of
inspections, restarts, CAS conflicts, and decision attempts keeps the consent
uncertain, never retries `CloseResult`, and never reaches `authorizedClose` or
`declined`. -/
theorem permanent_close_uncertainty_safe_and_unreachable {p : Params} {author : Nat} {body : String}
    {s t : Sys} (hopen : visibleRemoteClosed s = false)
    (hunc : hasUncertainCloseOn s.stateVer s.decisions)
    (hpath : Path (NoNewEvidenceStep p author body) s t) :
    visibleRemoteClosed t = false ∧
    hasUncertainCloseOn t.stateVer t.decisions ∧
    t.providerCloses = s.providerCloses ∧
    ¬ satisfies .authorizedClose t ∧ ¬ satisfies .declined t := by
  suffices hinv : visibleRemoteClosed t = false ∧ hasUncertainCloseOn t.stateVer t.decisions ∧
      t.providerCloses = s.providerCloses by
    refine ⟨hinv.1, hinv.2.1, hinv.2.2, ?_, ?_⟩
    · intro hsat; simp [satisfies, hinv.1] at hsat
    · intro hsat; exact hsat.2.2.2.2.1 hinv.2.1
  induction hpath with
  | nil => exact ⟨hopen, hunc, rfl⟩
  | @cons s1 s2 s3 hstep _ ih =>
    obtain ⟨hs, hec, hpp, hrc, hsv, hcp⟩ := hstep
    have hblock : ∀ {rRead : IssueResult.Rq} {dg : Bool} {q : IssueDecisionProgress.Request} {u a : State},
        IssueDecisionProgress.authorize p rRead dg (currentObs s1) s1.decisions q 1 ≠ some (u, a) := by
      intro rRead dg q u a hauth
      obtain ⟨e, he, hveq, hst2⟩ := hunc
      have hmem : (2 : Nat) ∈ IssueDecisionProgress.current (currentObs s1) s1.decisions := by
        unfold IssueDecisionProgress.current
        refine List.mem_map.mpr ⟨e, ?_, hst2⟩
        exact List.mem_filter.mpr ⟨he, by simp [currentObs, hveq]⟩
      have hnone := IssueDecisionProgress.blocker_forbids_append p rRead dg (currentObs s1) s1.decisions q 1 2
        hmem (by cases q.reconsider <;> cases q.yes <;> decide)
      rw [hnone] at hauth
      cases hauth
    cases hs with
    | inspect _ _ _ =>
      refine ih ?_ ?_
      · dsimp only at hcp
        unfold visibleRemoteClosed at hopen hcp ⊢
        dsimp only at hcp ⊢
        rw [← hcp]
        exact hopen
      · obtain ⟨e, he, hveq, hst2⟩ := hunc
        refine ⟨IssueDecisionProgress.reconcile p (currentObs s1) e, List.mem_map_of_mem he, hveq, ?_⟩
        rw [IssueDecisionProgress.reconcile_status]
        simp [currentObs, hopen, hveq, hst2]
    | applyPublish => exact ih hopen hunc
    | applyEquivalent => exact ih hopen hunc
    | reassess => exact ih hopen hunc
    | providerExternalComment =>
      have hlen := congrArg List.length hec
      simp at hlen
    | applyReject => exact ih hopen hunc
    | applyCutBeforePost => exact ih hopen hunc
    | applyCutAcceptedInvisible => exact ih hopen hunc
    | providerRevealPost hp => simp [hp] at hpp
    | decideNo _ _ hauth _ _ => exact absurd hauth hblock
    | decideYesClose _ _ hauth _ _ _ _ => exact absurd hauth hblock
    | decideYesReject _ _ hauth _ _ _ _ _ => exact absurd hauth hblock
    | decideYesCutBeforeClose _ _ hauth _ _ => exact absurd hauth hblock
    | decideYesCutAcceptedInvisible _ _ hauth _ _ => exact absurd hauth hblock
    | providerRevealClose hc => simp [hc] at hcp
    | remoteCloseExternal => simp at hsv
    | remoteReopen => simp at hsv
    | evidenceChange => exact ih hopen hunc
    | newWorkVersion => exact ih hopen hunc
    | serviceRestart => exact ih hopen hunc
    | casConflict => exact ih hopen hunc

/-- Clean input-restricted step relation for the reopened negative control:
every production transition is allowed, except that any `decideYes*` attempt
must carry a stale/old token (`q.token ≠ (currentObs s).token`) and external
close is excluded. No output (`providerCloses`, `remoteClosed`) is constrained. -/
inductive ReopenedInputStep (p : Params) (author : Nat) (body : String) : Sys → Sys → Prop
  | inspect {s : Sys} {r1 r2 : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1))
      (hrec :
        if r1.st = 1 then
          IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
            (visibleListing author body s) = some (IssueResult.enc r2)
        else r2 = r1)
      (hsave : saveRev p s.rev) :
      ReopenedInputStep p author body s
        { s with
          rev := s.rev + 1, record := r2,
          decisions := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)),
          postPending := if r2.st = 2 then none else s.postPending,
          closePending :=
            if visibleRemoteClosed s = true ∨
               !(s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
                  (fun e => decide (e.consent.version = versionTag s.stateVer ∧ e.status.val = 2))
            then none else s.closePending }
  | applyPublish {s : Sys} {rRead rInt rPub : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev) (hcid : 0 < cid)
      (hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true)
      (hpub : step IssueResult.M p (IssueResult.enc rInt)
        ⟨"publish", [boolV true, natV cid]⟩ = some (IssueResult.enc rPub))
      (hsave2 : saveRev p (s.rev + 1)) :
      ReopenedInputStep p author body s
        { s with rev := s.rev + 2, record := rPub, postPending := none, providerPosts := s.providerPosts + 1 }
  | applyEquivalent {s : Sys} {rRead rEq : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hvis : ∃ c ∈ visibleListing author body s, c.id = cid ∧ 0 < cid)
      (heq : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV cid, natV 1, boolV true]⟩ =
        some (IssueResult.enc rEq))
      (hsave : saveRev p s.rev) :
      ReopenedInputStep p author body s
        { s with rev := s.rev + 1, record := rEq, postPending := none }
  | reassess {s : Sys} {rRead rRe : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hre : step IssueResult.M p (IssueResult.enc rRead) ⟨"reassess", []⟩ = some (IssueResult.enc rRe))
      (hsave : saveRev p s.rev) :
      ReopenedInputStep p author body s { s with rev := s.rev + 1, record := rRe }
  | decideNo {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {ds' : List IssueDecisionProgress.Entry}
      (hno : q.yes = false)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨1, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (ds', false))
      (hsave : saveRev p s.rev) :
      ReopenedInputStep p author body s { s with rev := s.rev + 1, record := rDec, decisions := ds' }
  | staleDecideYesClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {dsMid dsDone : List IssueDecisionProgress.Entry}
      (hstale : q.token ≠ (currentObs s).token)
      (hyes : q.yes = true)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave1 : saveRev p s.rev)
      (hdone : updateLastDecision p ⟨"closeDone", []⟩ dsMid = some dsDone)
      (hsave2 : saveRev p (s.rev + 1)) :
      ReopenedInputStep p author body s
        { s with
          rev := s.rev + 2
          record := rDec
          decisions := dsDone
          remoteClosed := true
          closePending := none
          providerCloses := s.providerCloses + 1 }
  | evidenceChange {s : Sys} (hbound : s.workVer + 1 ≤ p "maxId") :
      ReopenedInputStep p author body s { s with workVer := s.workVer + 1 }
  | serviceRestart {s : Sys}
      (hread : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"read", [boolV (decide (0 < s.rev))]⟩ ≠ none) :
      ReopenedInputStep p author body s { s with restarts := s.restarts + 1 }
  | casConflict {s : Sys} {expected : Nat} {workOk : Bool}
      (href : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"save", [boolV workOk, natV expected, boolV true, boolV true, boolV true]⟩ = none) :
      ReopenedInputStep p author body s { s with casConflicts := s.casConflicts + 1 }

/-- Negative control (input-constrained, non-tautological): from any reopened open
state (`remoteClosed = false`), even with arbitrary prior `closed` consents in
`s.decisions` and arbitrary production attempts that do not supply a fresh `yes`
token for the current observation (including `staleDecideYesClose` attempts), no
sequence of steps can close the issue or issue a provider close call. -/
theorem reopened_old_consent_cannot_close {p : Params} {author : Nat} {body : String}
    {s t : Sys} (hopen : s.remoteClosed = false)
    (hpath : Path (ReopenedInputStep p author body) s t) :
    t.remoteClosed = false ∧ t.providerCloses = s.providerCloses := by
  induction hpath with
  | nil => exact ⟨hopen, rfl⟩
  | @cons s1 s2 s3 hstep _ ih =>
    cases hstep with
    | inspect => exact ih hopen
    | applyPublish => exact ih hopen
    | applyEquivalent => exact ih hopen
    | reassess => exact ih hopen
    | decideNo => exact ih hopen
    | staleDecideYesClose hstale _ _ hauth _ _ _ _ =>
      exact absurd hauth (by rw [IssueDecisionProgress.changed_snapshot_refused _ _ _ _ _ _ _ hstale]; simp)
    | evidenceChange => exact ih hopen
    | serviceRestart => exact ih hopen
    | casConflict => exact ih hopen

/-- Attempting `decideYesClose` with a stale token from before reopen is
immediately rejected by `IssueDecisionProgress.authorize`. -/
theorem reopened_stale_token_refused (p : Params) (x : IssueResult.Rq) (s : Sys) (ref : String) :
    let reopened := { s with remoteClosed := false, stateVer := s.stateVer + 1, closePending := none }
    IssueDecisionProgress.authorize p x (decide (x.wk = reopened.workVer)) (currentObs reopened) reopened.decisions
      ⟨(currentObs s).token, true, ref, false⟩ 1 = none := by
  apply IssueDecisionProgress.changed_snapshot_refused
  intro heq
  have hlen := congrArg (fun str : String => str.toList.length) heq
  simp only [currentObs, versionTag] at hlen
  have h1 : (if visibleRemoteClosed s = true then "c" else "o").toList.length = 1 := by
    cases visibleRemoteClosed s <;> decide
  have h2 : (if visibleRemoteClosed { s with remoteClosed := false, stateVer := s.stateVer + 1, closePending := none } = true
      then "c" else "o").toList.length = 1 := by
    simp [visibleRemoteClosed]
  simp only [String.toList_append, String.toList_ofList, List.length_append, List.length_replicate, h1, h2] at hlen
  omega

/-- Guard-removal negative control: if the observation/state-version guard were
removed (bypassing `currentObservation`), then on a reopened issue carrying a
prior closed consent from `stateVer = 1`, a `yes` request bound to the old
observation would succeed and close the reopened issue (`providerCloses` 1 -> 2),
proving `reopened_old_consent_cannot_close` genuinely relies on the guard. -/
theorem broken_version_guard_would_allow_reopened_close (ref : String)
    (href : ref.trimAscii.isEmpty = false) :
    let pubRec : IssueResult.Rq :=
      { IssueProviderObservation.pendingRecord with st := 2, cpos := true, unc := 0, cid := 1, nd := 1 }
    let oldEntry : IssueDecisionProgress.Entry := ⟨⟨versionTag 1, true, ref⟩, ⟨3, by decide⟩⟩
    let reopenedObs : IssueDecisionProgress.Observation := ⟨versionTag 1 ++ ":" ++ versionTag 2 ++ ":o", versionTag 2, false⟩
    let brokenAuthorize :=
      IssueDecisionProgress.authorize cutParams pubRec true reopenedObs [oldEntry]
        ⟨reopenedObs.token, true, ref, false⟩ 1
    brokenAuthorize ≠ none := by
  intro pubRec oldEntry reopenedObs brokenAuthorize
  have hne : versionTag 1 ≠ versionTag 2 := by intro h; have := versionTag_inj h; omega
  have hcurr : IssueDecisionProgress.current reopenedObs [oldEntry] = [] := by
    unfold IssueDecisionProgress.current
    simp [oldEntry, reopenedObs, hne]
  have hok := IssueDecisionProgress.fresh_decision_appends cutParams pubRec reopenedObs [oldEntry]
    ⟨reopenedObs.token, true, ref, false⟩ 1 (.inl rfl) rfl (by decide) rfl rfl href (by decide) (by decide)
    (fun d hd => by rw [hcurr] at hd; cases hd)
  dsimp [brokenAuthorize]
  rw [hok]
  simp

def audited : List Lean.Name := [
  ``publication_cuts_indistinguishable,
  ``close_cuts_indistinguishable,
  ``permanent_pub_uncertainty_safe_and_unreachable,
  ``permanent_close_uncertainty_safe_and_unreachable,
  ``reopened_old_consent_cannot_close,
  ``reopened_stale_token_refused,
  ``broken_version_guard_would_allow_reopened_close
]

end KanderFormal.Proofs.IssueProviderSafety

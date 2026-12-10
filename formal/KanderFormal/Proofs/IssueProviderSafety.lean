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
    { init with
      rev := 1, record := IssueProviderObservation.pendingRecord,
      persisted := commitStore 1 none [] IssueProviderObservation.pendingRecord [],
      postPending := some .beforePost }
  let sAccepted : Sys :=
    { init with
      rev := 1, record := IssueProviderObservation.pendingRecord,
      persisted := commitStore 1 none [] IssueProviderObservation.pendingRecord [],
      postPending := some (.acceptedInvisible 1), providerPosts := 1 }
  have hsave : saveRev cutParams init.rev := saveRev_of_le (by decide)
  have h1 : Step cutParams author body init sBefore :=
    StepM.applyCutBeforePost (rRead := IssueProviderObservation.inspectedRecord) (by decide) (by decide) hsave
  have h2 : Step cutParams author body init sAccepted :=
    StepM.applyCutAcceptedInvisible (rRead := IssueProviderObservation.inspectedRecord) (cid := 1)
      (by decide) (by decide) hsave (by decide) (by decide)
  have hobs : observe author body sBefore = observe author body sAccepted := rfl
  refine ⟨sBefore, sAccepted, .single h1, .single h2, hobs, rfl, rfl, ?_⟩
  intro retry h
  rw [hobs] at h
  dsimp [sBefore, sAccepted, init, initForWork] at h
  omega

/-- Two real reachable prefixes ending in `beforeClose` vs `acceptedInvisible`
produce the exact same client-observable state (open at the same state version
with one uncertain consent) while differing in actual provider closes (0 vs 1). -/
theorem close_cuts_indistinguishable (author : Nat) (body : String) (ref : String)
    (href : (consentRefKey ref).isEmpty = false) :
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
  let sPub : Sys :=
    { init with
      rev := 2, record := pubRec,
      persisted := commitStore 2 none [] pubRec [],
      providerPosts := 1 }
  have hPub : Step cutParams author body init sPub :=
    StepM.applyPublish (rRead := IssueProviderObservation.inspectedRecord)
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
    { sPub with
      rev := 3, record := decRec, decisions := [entry],
      persisted := commitStore 3 none [] decRec [entry],
      closePending := some .beforeClose }
  let cAccepted : Sys :=
    { sPub with
      rev := 3, record := decRec, decisions := [entry],
      persisted := commitStore 3 none [] decRec [entry],
      remoteClosed := true,
      closePending := some .acceptedInvisible, providerCloses := 1 }
  have hc1 : Step cutParams author body sPub cBefore :=
    StepM.decideYesCutBeforeClose (rRead := pubRec) (g := ⟨1, true, false, ref⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPub, init, initForWork]; decide) (fun _ h => by cases h) (by decide) hauth hsd (saveRev_of_le (by decide))
  have hc2 : Step cutParams author body sPub cAccepted :=
    StepM.decideYesCutAcceptedInvisible (rRead := pubRec) (g := ⟨1, true, false, ref⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPub, init, initForWork]; decide) (fun _ h => by cases h) (by decide) hauth hsd (saveRev_of_le (by decide))
  have hobs : observe author body cBefore = observe author body cAccepted := rfl
  refine ⟨cBefore, cAccepted, .cons hPub (.single hc1), .cons hPub (.single hc2), hobs, rfl, rfl, ?_⟩
  intro retry h
  rw [hobs] at h
  dsimp [cBefore, cAccepted, sPub, init, initForWork] at h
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
          (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !(consentRefKey q.reference).isEmpty])).1 (by simp [hr1])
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
    | decideNo _ _ _ _ _ hread hauth _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesClose _ _ _ _ _ _ _ hread hauth _ _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesReject _ _ _ _ _ _ _ hread hauth _ _ _ _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesCutBeforeClose _ _ _ _ _ _ _ hread hauth _ _ =>
      have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
      subst hr1; exact absurd hauth (hnoDec hst)
    | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ hread hauth _ _ =>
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
    | decideNo _ _ _ _ _ _ hauth _ _ => exact absurd hauth hblock
    | decideYesClose _ _ _ _ _ _ _ _ hauth _ _ _ _ => exact absurd hauth hblock
    | decideYesReject _ _ _ _ _ _ _ _ hauth _ _ _ _ _ => exact absurd hauth hblock
    | decideYesCutBeforeClose _ _ _ _ _ _ _ _ hauth _ _ => exact absurd hauth hblock
    | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ _ hauth _ _ => exact absurd hauth hblock
    | providerRevealClose hc => simp [hc] at hcp
    | remoteCloseExternal => simp at hsv
    | remoteReopen => simp at hsv
    | evidenceChange => exact ih hopen hunc
    | newWorkVersion => exact ih hopen hunc
    | serviceRestart => exact ih hopen hunc
    | casConflict => exact ih hopen hunc

/-- Input-restricted view of the SAME parameterized production transition
relation `StepM checkConsentVer (some vReopen)`: after an issue reopens at
`vReopen`, every client/service step is allowed—including `decideYes*` with ANY
observation token (even a freshly re-inspected current token
`q.token = (currentObs s).token`), capped purely on the input grant version
(`g.stateVer < vReopen`)—while keeping `stateVer` fixed (excluding external
close/reopen). No close output (`providerCloses`, `remoteClosed`) is constrained. -/
def NoFreshConsentStep (checkConsentVer : Bool) (p : Params) (author : Nat) (body : String)
    (vReopen : Nat) (s s' : Sys) : Prop :=
  StepM checkConsentVer true (some vReopen) p author body s s' ∧ s'.stateVer = s.stateVer

/-- Positive safety theorem (PMQA-004): under the production transition relation
(`StepM true`), from any reopened open state (`remoteClosed = false`,
`stateVer = vReopen`), ANY finite path without a fresh human consent for
`vReopen`—even after re-inspecting and supplying a freshly minted current
observation token paired with a historical `yes` consent—keeps
`remoteClosed = false` and performs zero additional provider closes. -/
theorem reopened_old_consent_cannot_close {p : Params} {author : Nat} {body : String}
    {vReopen : Nat} {s t : Sys}
    (hopen : s.remoteClosed = false) (hver : s.stateVer = vReopen)
    (hpath : Path (NoFreshConsentStep true p author body vReopen) s t) :
    t.remoteClosed = false ∧ t.providerCloses = s.providerCloses := by
  induction hpath with
  | nil => exact ⟨hopen, rfl⟩
  | @cons s1 s2 s3 hstep _ ih =>
    obtain ⟨hs, hsv⟩ := hstep
    cases hs with
    | inspect => exact ih hopen hver
    | applyPublish => exact ih hopen hver
    | applyEquivalent => exact ih hopen hver
    | reassess => exact ih hopen hver
    | providerExternalComment => exact ih hopen hver
    | applyReject => exact ih hopen hver
    | applyCutBeforePost => exact ih hopen hver
    | applyCutAcceptedInvisible => exact ih hopen hver
    | providerRevealPost => exact ih hopen hver
    | decideNo => exact ih hopen hver
    | decideYesClose _ _ _ _ hgVer _ hgCap =>
      have hlt := hgCap vReopen rfl
      have heq := hgVer rfl
      omega
    | decideYesReject _ _ _ _ hgVer _ hgCap =>
      have hlt := hgCap vReopen rfl
      have heq := hgVer rfl
      omega
    | decideYesCutBeforeClose _ _ _ _ hgVer _ hgCap =>
      have hlt := hgCap vReopen rfl
      have heq := hgVer rfl
      omega
    | decideYesCutAcceptedInvisible _ _ _ _ hgVer _ hgCap =>
      have hlt := hgCap vReopen rfl
      have heq := hgVer rfl
      omega
    | providerRevealClose => exact ih hopen hver
    | remoteCloseExternal => dsimp only at hsv; omega
    | remoteReopen => dsimp only at hsv; omega
    | evidenceChange => exact ih hopen hver
    | newWorkVersion => exact ih hopen hver
    | serviceRestart => exact ih hopen hver
    | casConflict => exact ih hopen hver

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

/-- Guard-mutation negative control (PMQA-004a): on a REAL reachable reopened
state `sReopen` (reached from `init` via publish → authorized close at
`stateVer = 1` → `remoteReopen` to `stateVer = 2`), mutating ONLY the
state-version guard (`checkConsentVer: true → false`, while `checkFreshConsent = true`
remains enabled) under `NoFreshConsentStep` allows pairing a historical
`stateVer = 1` grant with a freshly re-inspected `stateVer = 2` token to execute
`decideYesClose`, jumping `providerCloses` from 1 to 2. -/
theorem mutated_consent_guard_breaks_zero_extra_close (author : Nat) (body : String)
    (ref1 ref2 : String) (href1 : (consentRefKey ref1).isEmpty = false)
    (href2 : (consentRefKey ref2).isEmpty = false) (hdiff : consentRefKey ref1 ≠ consentRefKey ref2) :
    ∃ sReopen t : Sys,
      Path (Step cutParams author body) init sReopen ∧
      sReopen.remoteClosed = false ∧
      sReopen.stateVer = 2 ∧
      sReopen.providerCloses = 1 ∧
      Path (NoFreshConsentStep false cutParams author body 2) sReopen t ∧
      t.remoteClosed = true ∧
      t.providerCloses = sReopen.providerCloses + 1 := by
  let pubRec : IssueResult.Rq :=
    { IssueProviderObservation.pendingRecord with st := 2, cpos := true, unc := 0, cid := 1 }
  let sPub : Sys :=
    { init with
      rev := 2, record := pubRec,
      persisted := commitStore 2 none [] pubRec [],
      providerPosts := 1 }
  have hPub : Step cutParams author body init sPub :=
    StepM.applyPublish (rRead := IssueProviderObservation.inspectedRecord)
      (rInt := IssueProviderObservation.pendingRecord) (cid := 1)
      (by decide) (by decide) (saveRev_of_le (by decide)) (by decide)
      (by simp [IssueProviderObservation.matches_iff]) (by decide) (saveRev_of_le (by decide))
  let q1 : IssueDecisionProgress.Request := ⟨(currentObs sPub).token, true, ref1, false⟩
  let decRec1 : IssueResult.Rq := { pubRec with nd := 1 }
  let ent1 : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sPub) q1
  let ent1Done : IssueDecisionProgress.Entry := { ent1 with status := ⟨3, by decide⟩ }
  have hauth1 : IssueDecisionProgress.authorize cutParams pubRec (decide (pubRec.wk = sPub.workVer)) (currentObs sPub) [] q1 1 =
      some (IssueResult.enc decRec1, IssueResultDecision.enc ⟨2, 0, 1⟩) :=
    IssueDecisionProgress.fresh_decision_appends cutParams pubRec (currentObs sPub) [] q1 1
      (.inl rfl) rfl (by decide) rfl rfl href1 (by decide) (by decide) (by simp [IssueDecisionProgress.current])
  have hsd1 : IssueDecisionProgress.saveDecision cutParams pubRec (decide (pubRec.wk = sPub.workVer)) (currentObs sPub) [] q1 1 =
      some ([ent1], true) :=
    IssueDecisionProgress.fresh_effect cutParams pubRec (currentObs sPub) [] q1 1
      (.inl rfl) rfl (by decide) rfl rfl href1 (by decide) (by decide) (by simp [IssueDecisionProgress.current])
  have hdone1 : updateLastDecision cutParams ⟨"closeDone", []⟩ [ent1] = some [ent1Done] := by
    simp only [updateLastDecision, ent1, IssueDecisionProgress.freshEntry]
    rw [IssueResultDecision.step_closeDone]
    rfl
  let sClosed : Sys :=
    { sPub with
      rev := 4, record := decRec1, decisions := [ent1Done],
      persisted := commitStore 4 none [] decRec1 [ent1Done],
      remoteClosed := true, closePending := none, providerCloses := 1 }
  have hClose1 : Step cutParams author body sPub sClosed :=
    StepM.decideYesClose (rRead := pubRec) (g := ⟨1, true, false, ref1⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPub, init, initForWork]; decide) (fun _ h => by cases h)
      (read_ok (by decide) (by decide)) hauth1 hsd1
      (saveRev_of_le (by dsimp [sPub, cutParams]; omega)) hdone1
      (saveRev_of_le (by dsimp [sPub, cutParams]; omega))
  let sReopen : Sys := { sClosed with remoteClosed := false, stateVer := 2, closePending := none }
  have hReopen : Step cutParams author body sClosed sReopen := StepM.remoteReopen rfl
  let q2 : IssueDecisionProgress.Request := ⟨(currentObs sReopen).token, true, ref2, false⟩
  let decRec2 : IssueResult.Rq := { decRec1 with nd := 2 }
  let ent2 : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sReopen) q2
  let ent2Done : IssueDecisionProgress.Entry := { ent2 with status := ⟨3, by decide⟩ }
  have hne12 : versionTag 1 ≠ versionTag 2 := by intro h; have := versionTag_inj h; omega
  have hcurr2 : IssueDecisionProgress.current (currentObs sReopen) [ent1Done] = [] := by
    unfold IssueDecisionProgress.current
    simp [ent1Done, ent1, IssueDecisionProgress.freshEntry, currentObs, sReopen, sClosed, sPub, init, initForWork, hne12]
  have hauth2 : IssueDecisionProgress.authorize cutParams decRec1 (decide (decRec1.wk = sReopen.workVer)) (currentObs sReopen) [ent1Done] q2 1 =
      some (IssueResult.enc decRec2, IssueResultDecision.enc ⟨2, 0, 1⟩) :=
    IssueDecisionProgress.fresh_decision_appends cutParams decRec1 (currentObs sReopen) [ent1Done] q2 1
      (.inl rfl) rfl (by decide) rfl rfl href2 (by decide) (by decide) (fun d hd => by rw [hcurr2] at hd; cases hd)
  have hsd2 : IssueDecisionProgress.saveDecision cutParams decRec1 (decide (decRec1.wk = sReopen.workVer)) (currentObs sReopen) [ent1Done] q2 1 =
      some ([ent1Done, ent2], true) :=
    IssueDecisionProgress.fresh_effect cutParams decRec1 (currentObs sReopen) [ent1Done] q2 1
      (.inl rfl) rfl (by decide) rfl rfl href2 (by decide) (by decide) (fun d hd => by rw [hcurr2] at hd; cases hd)
  have hdone2 : updateLastDecision cutParams ⟨"closeDone", []⟩ [ent1Done, ent2] = some [ent1Done, ent2Done] := by
    apply updateLastDecision_append cutParams ⟨"closeDone", []⟩ [ent1Done] ent2 ent2Done
    simp only [updateLastDecision, ent2, IssueDecisionProgress.freshEntry]
    rw [IssueResultDecision.step_closeDone]
    rfl
  have hfresh2 : IssueAssessment.accepts "freshConsent" [true, reusedPriorYes sReopen.stateVer q2.reference sReopen.decisions] = true := by
    have hre : reusedPriorYes sReopen.stateVer q2.reference sReopen.decisions = false := by
      unfold reusedPriorYes
      by_cases hemp : (consentRefKey q2.reference).isEmpty
      · simp [hemp]
      · simp [hemp, sReopen, sClosed, ent1Done, ent1, IssueDecisionProgress.freshEntry, q1, q2, hdiff]
    rw [hre]; decide
  let t : Sys :=
    { sReopen with
      rev := 6, record := decRec2, decisions := [ent1Done, ent2Done],
      persisted := commitStore 6 none [] decRec2 [ent1Done, ent2Done],
      remoteClosed := true, closePending := none, providerCloses := 2 }
  have hMutStep : StepM false true (some 2) cutParams author body sReopen t :=
    StepM.decideYesClose (rRead := decRec1) (g := ⟨1, true, false, ref2⟩)
      rfl rfl rfl rfl (fun h => by cases h) (fun _ => hfresh2) (fun v hv => by cases hv; exact Nat.lt_succ_self 1)
      (read_ok (by dsimp [sReopen, sClosed, sPub, init, initForWork]; omega)
        (by dsimp [sReopen, sClosed, sPub, init, initForWork, cutParams]; omega)) hauth2 hsd2
      (saveRev_of_le (by dsimp [sReopen, sClosed, sPub, cutParams]; omega)) hdone2
      (saveRev_of_le (by dsimp [sReopen, sClosed, sPub, cutParams]; omega))
  have hWrapped : NoFreshConsentStep false cutParams author body 2 sReopen t :=
    ⟨hMutStep, rfl⟩
  exact ⟨sReopen, t, .cons hPub (.cons hClose1 (.single hReopen)), rfl, rfl, rfl, .single hWrapped, rfl, rfl⟩

/-- Cross-version positive safety (PMQA-004b): whenever any persisted `yes`
decision in `s.decisions` (including from an earlier result version preserved
across `newWorkVersion`) used a reference with the same canonical
`consentRefKey` (matching Go's `strings.TrimSpace`) on a different `stateVer`,
`IssueAssessment.freshConsent` returns `false`, blocking reuse. -/
theorem reused_prior_yes_ref_blocked_across_work_versions (s : Sys) (ref : String)
    (hnonempty : (consentRefKey ref).isEmpty = false)
    (hprior : ∃ e ∈ s.decisions, e.consent.yes = true ∧ e.consent.version ≠ versionTag s.stateVer ∧
      consentRefKey e.consent.reference = consentRefKey ref) :
    IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer ref s.decisions] = false := by
  have hre : reusedPriorYes s.stateVer ref s.decisions = true := by
    unfold reusedPriorYes
    simp only [hnonempty, Bool.false_eq_true, ↓reduceIte, List.any_eq_true]
    obtain ⟨e, he, hyes, hne, hrefEq⟩ := hprior
    exact ⟨e, he, by simp [hyes, hne, hrefEq]⟩
  rw [hre]; decide

/-- Single-guard mutation negative control (PMQA-004c): on a REAL reachable
cross-version reopened prefix (`init` → publish Result A → close with `refA` at
`stateVer = 1` → `remoteReopen` to `stateVer = 2` → `newWorkVersion` to Result B
→ publish Result B), for any `refB` sharing the same canonical `consentRefKey`
as `refA` (including whitespace variants like `"close-consent-A "` vs
`"close-consent-A"`), the enabled `freshConsent` guard blocks reuse on Result B,
whereas mutating ONLY `checkFreshConsent` (`true → false`, while
`checkConsentVer = true` stays enabled) allows closing a second time
(`providerCloses` jumps from 1 to 2). -/
theorem mutated_fresh_consent_guard_breaks_cross_version_reopen (author : Nat) (body : String)
    (refA refB : String) (hrefA : (consentRefKey refA).isEmpty = false)
    (hrefB : (consentRefKey refB).isEmpty = false)
    (hsameKey : consentRefKey refA = consentRefKey refB) :
    ∃ sB t : Sys,
      Path (Step cutParams author body) init sB ∧
      sB.workVer = 2 ∧
      sB.stateVer = 2 ∧
      sB.remoteClosed = false ∧
      sB.providerCloses = 1 ∧
      IssueAssessment.accepts "freshConsent" [true, reusedPriorYes sB.stateVer refB sB.decisions] = false ∧
      StepM true false none cutParams author body sB t ∧
      t.remoteClosed = true ∧
      t.providerCloses = sB.providerCloses + 1 := by
  let pubA : IssueResult.Rq :=
    { IssueProviderObservation.pendingRecord with st := 2, cpos := true, unc := 0, cid := 1 }
  let sPubA : Sys :=
    { init with
      rev := 2, record := pubA,
      persisted := commitStore 2 none [] pubA [],
      providerPosts := 1 }
  have hPubA : Step cutParams author body init sPubA :=
    StepM.applyPublish (rRead := IssueProviderObservation.inspectedRecord)
      (rInt := IssueProviderObservation.pendingRecord) (cid := 1)
      (by decide) (by decide) (saveRev_of_le (by decide)) (by decide)
      (by simp [IssueProviderObservation.matches_iff]) (by decide) (saveRev_of_le (by decide))
  let q1 : IssueDecisionProgress.Request := ⟨(currentObs sPubA).token, true, refA, false⟩
  let decA : IssueResult.Rq := { pubA with nd := 1 }
  let ent1 : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sPubA) q1
  let ent1Done : IssueDecisionProgress.Entry := { ent1 with status := ⟨3, by decide⟩ }
  have hauth1 : IssueDecisionProgress.authorize cutParams pubA (decide (pubA.wk = sPubA.workVer)) (currentObs sPubA) [] q1 1 =
      some (IssueResult.enc decA, IssueResultDecision.enc ⟨2, 0, 1⟩) :=
    IssueDecisionProgress.fresh_decision_appends cutParams pubA (currentObs sPubA) [] q1 1
      (.inl rfl) rfl (by decide) rfl rfl hrefA (by decide) (by decide) (by simp [IssueDecisionProgress.current])
  have hsd1 : IssueDecisionProgress.saveDecision cutParams pubA (decide (pubA.wk = sPubA.workVer)) (currentObs sPubA) [] q1 1 =
      some ([ent1], true) :=
    IssueDecisionProgress.fresh_effect cutParams pubA (currentObs sPubA) [] q1 1
      (.inl rfl) rfl (by decide) rfl rfl hrefA (by decide) (by decide) (by simp [IssueDecisionProgress.current])
  have hdone1 : updateLastDecision cutParams ⟨"closeDone", []⟩ [ent1] = some [ent1Done] := by
    simp only [updateLastDecision, ent1, IssueDecisionProgress.freshEntry]
    rw [IssueResultDecision.step_closeDone]; rfl
  let sClosedA : Sys :=
    { sPubA with
      rev := 4, record := decA, decisions := [ent1Done],
      persisted := commitStore 4 none [] decA [ent1Done],
      remoteClosed := true, closePending := none, providerCloses := 1 }
  have hCloseA : Step cutParams author body sPubA sClosedA :=
    StepM.decideYesClose (rRead := pubA) (g := ⟨1, true, false, refA⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPubA, init, initForWork]; decide) (fun _ h => by cases h)
      (read_ok (by decide) (by decide)) hauth1 hsd1
      (saveRev_of_le (by dsimp [sPubA, cutParams]; omega)) hdone1
      (saveRev_of_le (by dsimp [sPubA, cutParams]; omega))
  let sReopen : Sys := { sClosedA with remoteClosed := false, stateVer := 2, closePending := none }
  have hReopen : Step cutParams author body sClosedA sReopen := StepM.remoteReopen rfl
  let sNewB : Sys :=
    { sReopen with
      priorRecords := [decA],
      record := IssueProviderObservation.freshRecord,
      postPending := none,
      workVer := 2 }
  have hNewB : Step cutParams author body sReopen sNewB :=
    StepM.newWorkVersion (.inl rfl) rfl (by dsimp [sReopen, sClosedA, sPubA, init, initForWork, cutParams]; omega)
  let rReadB : IssueResult.Rq := { IssueProviderObservation.inspectedRecord with cw := 2 }
  let rIntB : IssueResult.Rq := { IssueProviderObservation.pendingRecord with wk := 2, cw := 2 }
  let pubB : IssueResult.Rq := { rIntB with st := 2, cpos := true, unc := 0, cid := 2 }
  let sB : Sys :=
    { sNewB with
      rev := 6, record := pubB,
      persisted := commitStore 6 none [decA] pubB [ent1Done],
      postPending := none, providerPosts := 2 }
  have hPubB : Step cutParams author body sNewB sB :=
    StepM.applyPublish (rRead := rReadB) (rInt := rIntB) (cid := 2)
      (by dsimp [sNewB, sReopen, sClosedA, sPubA, init, initForWork]; decide) (by decide)
      (saveRev_of_le (by dsimp [sNewB, sReopen, sClosedA, sPubA, cutParams]; omega))
      (by decide) (by simp [IssueProviderObservation.matches_iff]) (by decide)
      (saveRev_of_le (by dsimp [sNewB, sReopen, sClosedA, sPubA, cutParams]; omega))
  have hne12 : versionTag 1 ≠ versionTag 2 := by intro h; have := versionTag_inj h; omega
  have hBlocked : IssueAssessment.accepts "freshConsent" [true, reusedPriorYes sB.stateVer refB sB.decisions] = false :=
    reused_prior_yes_ref_blocked_across_work_versions sB refB hrefB
      ⟨ent1Done, by simp [sB, sNewB, sReopen, sClosedA], rfl, hne12, hsameKey⟩
  -- Under the mutated guard (`checkFreshConsent = false`, `checkConsentVer = true`),
  -- reusing Result A's consent key (`refB`) with Result B's fresh `stateVer = 2` token closes again.
  let q2 : IssueDecisionProgress.Request := ⟨(currentObs sB).token, true, refB, false⟩
  let decB : IssueResult.Rq := { pubB with nd := 1 }
  let ent2 : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sB) q2
  let ent2Done : IssueDecisionProgress.Entry := { ent2 with status := ⟨3, by decide⟩ }
  have hcurrB : IssueDecisionProgress.current (currentObs sB) [ent1Done] = [] := by
    unfold IssueDecisionProgress.current
    simp [ent1Done, ent1, IssueDecisionProgress.freshEntry, currentObs, sB, sNewB, sReopen, sClosedA, sPubA, init, initForWork, hne12]
  have hauth2 : IssueDecisionProgress.authorize cutParams pubB (decide (pubB.wk = sB.workVer)) (currentObs sB) [ent1Done] q2 1 =
      some (IssueResult.enc decB, IssueResultDecision.enc ⟨2, 0, 1⟩) :=
    IssueDecisionProgress.fresh_decision_appends cutParams pubB (currentObs sB) [ent1Done] q2 1
      (.inl rfl) rfl (by decide) rfl rfl hrefB (by decide) (by decide) (fun d hd => by rw [hcurrB] at hd; cases hd)
  have hsd2 : IssueDecisionProgress.saveDecision cutParams pubB (decide (pubB.wk = sB.workVer)) (currentObs sB) [ent1Done] q2 1 =
      some ([ent1Done, ent2], true) :=
    IssueDecisionProgress.fresh_effect cutParams pubB (currentObs sB) [ent1Done] q2 1
      (.inl rfl) rfl (by decide) rfl rfl hrefB (by decide) (by decide) (fun d hd => by rw [hcurrB] at hd; cases hd)
  have hdone2 : updateLastDecision cutParams ⟨"closeDone", []⟩ [ent1Done, ent2] = some [ent1Done, ent2Done] := by
    apply updateLastDecision_append cutParams ⟨"closeDone", []⟩ [ent1Done] ent2 ent2Done
    simp only [updateLastDecision, ent2, IssueDecisionProgress.freshEntry]
    rw [IssueResultDecision.step_closeDone]; rfl
  let t : Sys :=
    { sB with
      rev := 8, record := decB, decisions := [ent1Done, ent2Done],
      persisted := commitStore 8 none [decA] decB [ent1Done, ent2Done],
      remoteClosed := true, closePending := none, providerCloses := 2 }
  have hMutStep : StepM true false none cutParams author body sB t :=
    StepM.decideYesClose (rRead := pubB) (g := ⟨2, true, false, refB⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun h => by cases h) (fun _ h => by cases h)
      (by dsimp [sB, sNewB, sReopen, sClosedA, sPubA, init, initForWork]; decide) hauth2 hsd2
      (saveRev_of_le (by dsimp [sB, sNewB, sReopen, sClosedA, sPubA, cutParams]; omega)) hdone2
      (saveRev_of_le (by dsimp [sB, sNewB, sReopen, sClosedA, sPubA, cutParams]; omega))
  exact ⟨sB, t, .cons hPubA (.cons hCloseA (.cons hReopen (.cons hNewB (.single hPubB)))),
    rfl, rfl, rfl, rfl, hBlocked, hMutStep, rfl, rfl⟩

/-- Concrete cross-version whitespace-variant vector (PMQA-004d): Result A
saves `"close-consent-A "` (preserving raw text for audit), the issue reopens,
Result B is published, and submitting trimmed `"close-consent-A"` under B's
fresh token is rejected by the enabled `freshConsent` guard (zero extra close),
while mutating `checkFreshConsent` to `false` allows a second close. -/
theorem whitespace_variant_reused_ref_blocked_across_work_versions (author : Nat) (body : String) :
    ∃ sB t : Sys,
      Path (Step cutParams author body) init sB ∧
      sB.workVer = 2 ∧
      sB.stateVer = 2 ∧
      sB.remoteClosed = false ∧
      sB.providerCloses = 1 ∧
      IssueAssessment.accepts "freshConsent" [true, reusedPriorYes sB.stateVer "close-consent-A" sB.decisions] = false ∧
      StepM true false none cutParams author body sB t ∧
      t.remoteClosed = true ∧
      t.providerCloses = sB.providerCloses + 1 :=
  mutated_fresh_consent_guard_breaks_cross_version_reopen author body
    "close-consent-A " "close-consent-A" (by decide) (by decide) (by decide)

/-- Concrete cross-version U+00A0 (NBSP) whitespace-variant vector (PMQA-004e):
Result A saves `"close-consent-A\u00a0"` (trailing non-breaking space, matching
Go's `strings.TrimSpace` / `unicode.IsSpace`), the issue reopens, Result B is
published, and submitting trimmed `"close-consent-A"` under B's fresh token is
rejected by the enabled `freshConsent` guard (zero extra close), while mutating
ONLY `checkFreshConsent` to `false` allows a second close. -/
theorem nbsp_variant_reused_ref_blocked_across_work_versions (author : Nat) (body : String) :
    ∃ sB t : Sys,
      Path (Step cutParams author body) init sB ∧
      sB.workVer = 2 ∧
      sB.stateVer = 2 ∧
      sB.remoteClosed = false ∧
      sB.providerCloses = 1 ∧
      IssueAssessment.accepts "freshConsent" [true, reusedPriorYes sB.stateVer "close-consent-A" sB.decisions] = false ∧
      StepM true false none cutParams author body sB t ∧
      t.remoteClosed = true ∧
      t.providerCloses = sB.providerCloses + 1 :=
  mutated_fresh_consent_guard_breaks_cross_version_reopen author body
    "close-consent-A\u00a0" "close-consent-A" (by decide) (by decide) (by decide)

/-- Concrete NBSP-only reference rejection (PMQA-004f): submitting a reference
consisting solely of U+00A0 (`"\u00a0"`) with a fresh current observation token
is rejected by `IssueDecisionProgress.authorize` (`= none`), matching Go's
`strings.TrimSpace` so zero decisions are appended and zero provider close
calls occur. -/
theorem nbsp_only_ref_refused_in_authorize (p : Params) (x : IssueResult.Rq) (digestOk : Bool)
    (o : IssueDecisionProgress.Observation) (history : List IssueDecisionProgress.Entry)
    (yes reconsider : Bool) (id : Nat) :
    IssueDecisionProgress.authorize p x digestOk o history ⟨o.token, yes, "\u00a0", reconsider⟩ id = none := by
  have hemp : (consentRefKey "\u00a0").isEmpty = true := by decide
  have hfields : IssueAssessment.accepts "decisionFields" [yes, !yes, !(consentRefKey "\u00a0").isEmpty] = false := by
    rw [hemp]; cases yes <;> decide
  unfold IssueDecisionProgress.authorize
  simp only [IssueAssessment.current_observation, decide_true, guard, pure, Bind.bind, Option.bind,
    IssueDecisionProgress.scan_current, hfields]
  have hlook : lookup "acc" (IssueResultDecision.enc
      ⟨0, IssueResultDecision.scanAcc reconsider (!yes) 0 (IssueDecisionProgress.current o history), 0⟩) =
      some (.scalar (.enum (IssueResultDecision.scanAcc reconsider (!yes) 0 (IssueDecisionProgress.current o history)))) := rfl
  simp only [hlook]
  have hdec : step IssueResult.M p (IssueResult.enc x)
      ⟨"decide", [boolV digestOk, boolV o.closed,
        enumV (IssueResultDecision.scanAcc reconsider (!yes) 0 (IssueDecisionProgress.current o history)),
        boolV false]⟩ = none := by
    simp [IssueResult.step_decide]
  simp [hdec]

def audited : List Lean.Name := [
  ``publication_cuts_indistinguishable,
  ``close_cuts_indistinguishable,
  ``permanent_pub_uncertainty_safe_and_unreachable,
  ``permanent_close_uncertainty_safe_and_unreachable,
  ``reopened_old_consent_cannot_close,
  ``reopened_stale_token_refused,
  ``mutated_consent_guard_breaks_zero_extra_close,
  ``reused_prior_yes_ref_blocked_across_work_versions,
  ``mutated_fresh_consent_guard_breaks_cross_version_reopen,
  ``whitespace_variant_reused_ref_blocked_across_work_versions,
  ``nbsp_variant_reused_ref_blocked_across_work_versions,
  ``nbsp_only_ref_refused_in_authorize
]

end KanderFormal.Proofs.IssueProviderSafety

import KanderFormal.Proofs.IssueProviderModel

namespace KanderFormal.Proofs.IssueProviderSafety

open KanderFormal IssueProviderModel

private def cutParams : Params := fun _ => 10

private def pubRec1 : IssueResult.Rq :=
  { IssueProviderObservation.pendingRecord with st := 2, cpos := true, unc := 0, cid := 1 }

private def sPub1 : Sys :=
  { init with rev := 2, record := pubRec1, persisted := commitStore 2 none [] pubRec1 [], providerPosts := 1 }

private theorem step_pub1 (author : Nat) (body : String) : Step cutParams author body init sPub1 :=
  StepM.applyPublish (rRead := IssueProviderObservation.inspectedRecord)
    (rInt := IssueProviderObservation.pendingRecord) (cid := 1)
    (by decide) (by decide) (saveRev_of_le (by decide)) (by decide)
    (by simp [IssueProviderObservation.matches_iff]) (by decide) (saveRev_of_le (by decide))

private def qPub1 (ref : String) : IssueDecisionProgress.Request :=
  ⟨(currentObs sPub1).token, true, ref, false⟩

private def entPub1 (ref : String) : IssueDecisionProgress.Entry :=
  IssueDecisionProgress.freshEntry (currentObs sPub1) (qPub1 ref)

private def entPub1Done (ref : String) : IssueDecisionProgress.Entry :=
  { entPub1 ref with status := ⟨3, by decide⟩ }

private def decRec1 : IssueResult.Rq := { pubRec1 with nd := 1 }

private def sClosed1 (ref : String) : Sys :=
  { sPub1 with
    rev := 4, record := decRec1, decisions := [entPub1Done ref],
    persisted := commitStore 4 none [] decRec1 [entPub1Done ref],
    remoteClosed := true, closePending := none, providerCloses := 1 }

private def sReopen1 (ref : String) : Sys :=
  { sClosed1 ref with remoteClosed := false, stateVer := 2, closePending := none }

private theorem pub1_auth_and_save (ref : String) (href : (consentRefKey ref).isEmpty = false) :
    IssueDecisionProgress.authorize cutParams pubRec1 (decide (pubRec1.wk = sPub1.workVer)) (currentObs sPub1) [] (qPub1 ref) 1 =
      some (IssueResult.enc decRec1, IssueResultDecision.enc ⟨2, 0, 1⟩) ∧
    IssueDecisionProgress.saveDecision cutParams pubRec1 (decide (pubRec1.wk = sPub1.workVer)) (currentObs sPub1) [] (qPub1 ref) 1 =
      some ([entPub1 ref], true) :=
  ⟨IssueDecisionProgress.fresh_decision_appends cutParams pubRec1 (currentObs sPub1) [] (qPub1 ref) 1
      (.inl rfl) rfl (by decide) rfl rfl href (by decide) (by decide) (by simp [IssueDecisionProgress.current]),
   IssueDecisionProgress.fresh_effect cutParams pubRec1 (currentObs sPub1) [] (qPub1 ref) 1
      (.inl rfl) rfl (by decide) rfl rfl href (by decide) (by decide) (by simp [IssueDecisionProgress.current])⟩

private theorem path_to_reopen1 (author : Nat) (body : String) (ref : String)
    (href : (consentRefKey ref).isEmpty = false) :
    Path (Step cutParams author body) init (sReopen1 ref) := by
  obtain ⟨hauth1, hsd1⟩ := pub1_auth_and_save ref href
  have hdone1 : updateLastDecision cutParams ⟨"closeDone", []⟩ [entPub1 ref] = some [entPub1Done ref] := by
    simp only [updateLastDecision, entPub1, IssueDecisionProgress.freshEntry]
    rw [IssueResultDecision.step_closeDone]; rfl
  have hClose1 : Step cutParams author body sPub1 (sClosed1 ref) :=
    StepM.decideYesClose (rRead := pubRec1) (g := ⟨1, true, false, ref⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPub1, init, initForWork]; decide) (fun _ h => by cases h)
      (read_ok (by decide) (by decide)) hauth1 hsd1
      (saveRev_of_le (by dsimp [sPub1, cutParams]; omega)) hdone1
      (saveRev_of_le (by dsimp [sPub1, cutParams]; omega))
  exact .cons (step_pub1 author body) (.cons hClose1 (.single (StepM.remoteReopen rfl)))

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
      persisted := commitStore 1 none [] IssueProviderObservation.pendingRecord [], postPending := some .beforePost }
  let sAccepted : Sys :=
    { sBefore with postPending := some (.acceptedInvisible 1), providerPosts := 1 }
  have hsave : saveRev cutParams init.rev := saveRev_of_le (by decide)
  have hobs : observe author body sBefore = observe author body sAccepted := rfl
  refine ⟨sBefore, sAccepted,
    .single (StepM.applyCutBeforePost (rRead := IssueProviderObservation.inspectedRecord) (by decide) (by decide) hsave),
    .single (StepM.applyCutAcceptedInvisible (rRead := IssueProviderObservation.inspectedRecord) (cid := 1)
      (by decide) (by decide) hsave (by decide) (by decide)),
    hobs, rfl, rfl, fun retry h => by rw [hobs] at h; dsimp [sBefore, sAccepted, init, initForWork] at h; omega⟩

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
  obtain ⟨hauth, hsd⟩ := pub1_auth_and_save ref href
  let cBefore : Sys :=
    { sPub1 with
      rev := 3, record := decRec1, decisions := [entPub1 ref],
      persisted := commitStore 3 none [] decRec1 [entPub1 ref], closePending := some .beforeClose }
  let cAccepted : Sys :=
    { cBefore with remoteClosed := true, closePending := some .acceptedInvisible, providerCloses := 1 }
  have hobs : observe author body cBefore = observe author body cAccepted := rfl
  refine ⟨cBefore, cAccepted,
    .cons (step_pub1 author body) (.single (StepM.decideYesCutBeforeClose (rRead := pubRec1) (g := ⟨1, true, false, ref⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPub1, init, initForWork]; decide) (fun _ h => by cases h)
      (by decide) hauth hsd (saveRev_of_le (by decide)))),
    .cons (step_pub1 author body) (.single (StepM.decideYesCutAcceptedInvisible (rRead := pubRec1) (g := ⟨1, true, false, ref⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun _ => by simp [reusedPriorYes, sPub1, init, initForWork]; decide) (fun _ h => by cases h)
      (by decide) hauth hsd (saveRev_of_le (by decide)))),
    hobs, rfl, rfl, fun retry h => by rw [hobs] at h; dsimp [cBefore, cAccepted, sPub1, init, initForWork] at h; omega⟩

def NoNewEvidenceStep (p : Params) (author : Nat) (body : String) (s t : Sys) : Prop :=
  Step p author body s t ∧
  s.existingComments = t.existingComments ∧
  s.postPending = t.postPending ∧
  s.remoteClosed = t.remoteClosed ∧
  s.stateVer = t.stateVer ∧
  s.closePending = t.closePending

theorem permanent_pub_uncertainty_safe_and_unreachable {p : Params} {author : Nat} {body : String}
    {s t : Sys} (hst : s.record.st = 1) (hunc : s.record.unc ≠ 0)
    (hnovis : visibleListing author body s = [])
    (hpath : Path (NoNewEvidenceStep p author body) s t) :
    t.record.st = 1 ∧ t.record.unc ≠ 0 ∧
    t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses ∧
    (∀ goal : Outcome, ¬ satisfies goal t) := by
  suffices hinv : t.record.st = 1 ∧ t.record.unc ≠ 0 ∧ visibleListing author body t = [] ∧
      t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses from
    ⟨hinv.1, hinv.2.1, hinv.2.2.2.1, hinv.2.2.2.2, fun goal hsat => by cases goal <;> simp [satisfies, hinv.1] at hsat⟩
  induction hpath with
  | nil => exact ⟨hst, hunc, hnovis, rfl, rfl⟩
  | @cons s1 s2 s3 hstep _ ih =>
    obtain ⟨hs, hec, hpp, hrc, hsv, hcp⟩ := hstep
    have hnoDec : ∀ {rRead : IssueResult.Rq} {dg : Bool} {q : IssueDecisionProgress.Request} {u a : State},
        rRead.st = 1 → IssueDecisionProgress.authorize p rRead dg (currentObs s1) s1.decisions q 1 ≠ some (u, a) := by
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
          (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current (currentObs s1) s1.decisions))
          (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !(consentRefKey q.reference).isEmpty])).1 (by simp [hr1])
        rw [hnone] at hauth; simp at hauth
    cases hs with
    | inspect hread hrec _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      simp only [hst, ↓reduceIte, hnovis, IssueProviderObservation.inspect, List.find?] at hrec
      have := IssueResult.enc_inj (Option.some.inj hrec.symm); subst this
      exact ih rfl hunc (by unfold visibleListing at hnovis ⊢; simpa using hnovis)
    | applyPublish hread hint _ _ _ _ _ | applyReject hread hint _ _ _
    | applyCutBeforePost hread hint _ | applyCutAcceptedInvisible hread hint _ _ _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      exact absurd ((IssueResult.intent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true false true 1 1 true).1 (by rw [hint]; simp)).2.2.2.2.1 hunc
    | applyEquivalent hread _ heq _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      exact absurd ((IssueResult.equivalent_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
        true true true 1 _ 1 true).1 (by rw [heq]; simp)).2.2.2.2.1 hunc
    | reassess hread hre _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      exact absurd ((IssueResult.reassess_spec p { s1.record with iid := true, cw := s1.workVer }
        ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1).1 (by rw [hre]; simp)).1 hunc
    | providerExternalComment => have := congrArg List.length hec; simp at this
    | providerRevealPost hp => simp [hp] at hpp
    | providerRevealClose hc => simp [hc] at hcp
    | remoteCloseExternal | remoteReopen => simp at hsv
    | decideNo _ _ _ _ _ hread hauth _ _ | decideYesClose _ _ _ _ _ _ _ hread hauth _ _ _ _
    | decideYesReject _ _ _ _ _ _ _ hread hauth _ _ _ _ _ | decideYesCutBeforeClose _ _ _ _ _ _ _ hread hauth _ _
    | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ hread hauth _ _ =>
      have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
      exact absurd hauth (hnoDec hst)
    | newWorkVersion hpub _ _ => rcases hpub with h | h <;> rw [hst] at h <;> cases h
    | evidenceChange | serviceRestart | casConflict => exact ih hst hunc hnovis

theorem permanent_close_uncertainty_safe_and_unreachable {p : Params} {author : Nat} {body : String}
    {s t : Sys} (hopen : visibleRemoteClosed s = false)
    (hunc : hasUncertainCloseOn s.stateVer s.decisions)
    (hpath : Path (NoNewEvidenceStep p author body) s t) :
    visibleRemoteClosed t = false ∧
    hasUncertainCloseOn t.stateVer t.decisions ∧
    t.providerCloses = s.providerCloses ∧
    ¬ satisfies .authorizedClose t ∧ ¬ satisfies .declined t := by
  suffices hinv : visibleRemoteClosed t = false ∧ hasUncertainCloseOn t.stateVer t.decisions ∧
      t.providerCloses = s.providerCloses from
    ⟨hinv.1, hinv.2.1, hinv.2.2, (fun hsat => by simp [satisfies, hinv.1] at hsat), (fun hsat => hsat.2.2.2.2.1 hinv.2.1)⟩
  induction hpath with
  | nil => exact ⟨hopen, hunc, rfl⟩
  | @cons s1 s2 s3 hstep _ ih =>
    obtain ⟨hs, hec, hpp, hrc, hsv, hcp⟩ := hstep
    have hblock : ∀ {rRead : IssueResult.Rq} {dg : Bool} {q : IssueDecisionProgress.Request} {u a : State},
        IssueDecisionProgress.authorize p rRead dg (currentObs s1) s1.decisions q 1 ≠ some (u, a) := by
      intro rRead dg q u a hauth
      obtain ⟨e, he, hveq, hst2⟩ := hunc
      have hmem : (2 : Nat) ∈ IssueDecisionProgress.current (currentObs s1) s1.decisions :=
        List.mem_map.mpr ⟨e, List.mem_filter.mpr ⟨he, by simp [currentObs, hveq]⟩, hst2⟩
      rw [IssueDecisionProgress.blocker_forbids_append p rRead dg (currentObs s1) s1.decisions q 1 2
        hmem (by cases q.reconsider <;> cases q.yes <;> decide)] at hauth
      cases hauth
    cases hs with
    | inspect _ _ _ =>
      refine ih (by dsimp only at hcp; unfold visibleRemoteClosed at hopen hcp ⊢; dsimp only at hcp ⊢; rw [← hcp]; exact hopen) ?_
      obtain ⟨e, he, hveq, hst2⟩ := hunc
      exact ⟨IssueDecisionProgress.reconcile p (currentObs s1) e, List.mem_map_of_mem he, hveq, by
        rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hopen, hveq, hst2]⟩
    | providerExternalComment => have := congrArg List.length hec; simp at this
    | providerRevealPost hp => simp [hp] at hpp
    | providerRevealClose hc => simp [hc] at hcp
    | remoteCloseExternal | remoteReopen => simp at hsv
    | decideNo _ _ _ _ _ _ hauth _ _ | decideYesClose _ _ _ _ _ _ _ _ hauth _ _ _ _
    | decideYesReject _ _ _ _ _ _ _ _ hauth _ _ _ _ _ | decideYesCutBeforeClose _ _ _ _ _ _ _ _ hauth _ _
    | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ _ hauth _ _ => exact absurd hauth hblock
    | applyPublish | applyEquivalent | reassess | applyReject | applyCutBeforePost
    | applyCutAcceptedInvisible | evidenceChange | newWorkVersion | serviceRestart | casConflict => exact ih hopen hunc

def NoFreshConsentStep (checkConsentVer : Bool) (p : Params) (author : Nat) (body : String)
    (vReopen : Nat) (s s' : Sys) : Prop :=
  StepM checkConsentVer true (some vReopen) p author body s s' ∧ s'.stateVer = s.stateVer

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
    | decideYesClose _ _ _ _ hgVer _ hgCap | decideYesReject _ _ _ _ hgVer _ hgCap
    | decideYesCutBeforeClose _ _ _ _ hgVer _ hgCap | decideYesCutAcceptedInvisible _ _ _ _ hgVer _ hgCap =>
      have := hgCap vReopen rfl; have := hgVer rfl; omega
    | remoteCloseExternal | remoteReopen => dsimp only at hsv; omega
    | _ => exact ih hopen hver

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
      then "c" else "o").toList.length = 1 := by simp [visibleRemoteClosed]
  simp only [String.toList_append, String.toList_ofList, List.length_append, List.length_replicate, h1, h2] at hlen
  omega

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
  let sReopen := sReopen1 ref1
  let q2 : IssueDecisionProgress.Request := ⟨(currentObs sReopen).token, true, ref2, false⟩
  let decRec2 : IssueResult.Rq := { decRec1 with nd := 2 }
  let ent2 : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sReopen) q2
  let ent2Done : IssueDecisionProgress.Entry := { ent2 with status := ⟨3, by decide⟩ }
  have hne12 : versionTag 1 ≠ versionTag 2 := fun h => by have := versionTag_inj h; omega
  have hcurr2 : IssueDecisionProgress.current (currentObs sReopen) [entPub1Done ref1] = [] := by
    unfold IssueDecisionProgress.current
    simp [entPub1Done, entPub1, IssueDecisionProgress.freshEntry, currentObs, sReopen, sReopen1, sClosed1, sPub1, init, initForWork, hne12]
  have hauth2 := IssueDecisionProgress.fresh_decision_appends cutParams decRec1 (currentObs sReopen) [entPub1Done ref1] q2 1
      (.inl rfl) rfl (by decide) rfl rfl href2 (by decide) (by decide) (fun d hd => by rw [hcurr2] at hd; cases hd)
  have hsd2 := IssueDecisionProgress.fresh_effect cutParams decRec1 (currentObs sReopen) [entPub1Done ref1] q2 1
      (.inl rfl) rfl (by decide) rfl rfl href2 (by decide) (by decide) (fun d hd => by rw [hcurr2] at hd; cases hd)
  have hdone2 : updateLastDecision cutParams ⟨"closeDone", []⟩ [entPub1Done ref1, ent2] = some [entPub1Done ref1, ent2Done] :=
    updateLastDecision_append cutParams ⟨"closeDone", []⟩ [entPub1Done ref1] ent2 ent2Done
      (by simp only [updateLastDecision, ent2, IssueDecisionProgress.freshEntry]; rw [IssueResultDecision.step_closeDone]; rfl)
  have hfresh2 : IssueAssessment.accepts "freshConsent" [true, reusedPriorYes sReopen.stateVer q2.reference sReopen.decisions] = true := by
    have hre : reusedPriorYes sReopen.stateVer q2.reference sReopen.decisions = false := by
      unfold reusedPriorYes
      by_cases hemp : (consentRefKey q2.reference).isEmpty
      · simp [hemp]
      · simp [hemp, sReopen, sReopen1, sClosed1, entPub1Done, entPub1, IssueDecisionProgress.freshEntry, qPub1, q2, hdiff]
    rw [hre]; decide
  let t : Sys :=
    { sReopen with
      rev := 6, record := decRec2, decisions := [entPub1Done ref1, ent2Done],
      persisted := commitStore 6 none [] decRec2 [entPub1Done ref1, ent2Done],
      remoteClosed := true, closePending := none, providerCloses := 2 }
  have hMutStep : StepM false true (some 2) cutParams author body sReopen t :=
    StepM.decideYesClose (rRead := decRec1) (g := ⟨1, true, false, ref2⟩)
      rfl rfl rfl rfl (fun h => by cases h) (fun _ => hfresh2) (fun v hv => by cases hv; exact Nat.lt_succ_self 1)
      (read_ok (by simp [sReopen, sReopen1, sClosed1, sPub1, init, initForWork])
        (by simp [sReopen, sReopen1, sClosed1, sPub1, init, initForWork, cutParams])) hauth2 hsd2
      (saveRev_of_le (by simp [sReopen, sReopen1, sClosed1, sPub1, cutParams])) hdone2
      (saveRev_of_le (by simp [sReopen, sReopen1, sClosed1, sPub1, cutParams]))
  exact ⟨sReopen, t, path_to_reopen1 author body ref1 href1, rfl, rfl, rfl, .single ⟨hMutStep, rfl⟩, rfl, rfl⟩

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
  let sReopen := sReopen1 refA
  let sNewB : Sys := { sReopen with priorRecords := [decRec1], record := IssueProviderObservation.freshRecord, postPending := none, workVer := 2 }
  have hNewB : Step cutParams author body sReopen sNewB :=
    StepM.newWorkVersion (.inl rfl) rfl (by simp [sReopen, sReopen1, sClosed1, sPub1, init, initForWork, cutParams])
  let rReadB : IssueResult.Rq := { IssueProviderObservation.inspectedRecord with cw := 2 }
  let rIntB : IssueResult.Rq := { IssueProviderObservation.pendingRecord with wk := 2, cw := 2 }
  let pubB : IssueResult.Rq := { rIntB with st := 2, cpos := true, unc := 0, cid := 2 }
  let sB : Sys :=
    { sNewB with
      rev := 6, record := pubB, persisted := commitStore 6 none [decRec1] pubB [entPub1Done refA],
      postPending := none, providerPosts := 2 }
  have hPubB : Step cutParams author body sNewB sB :=
    StepM.applyPublish (rRead := rReadB) (rInt := rIntB) (cid := 2)
      (by dsimp [sNewB, sReopen, sReopen1, sClosed1, sPub1, init, initForWork]; decide) (by decide)
      (saveRev_of_le (by simp [sNewB, sReopen, sReopen1, sClosed1, sPub1, cutParams])) (by decide)
      (by simp [IssueProviderObservation.matches_iff]) (by decide)
      (saveRev_of_le (by simp [sNewB, sReopen, sReopen1, sClosed1, sPub1, cutParams]))
  have hne12 : versionTag 1 ≠ versionTag 2 := fun h => by have := versionTag_inj h; omega
  have hBlocked := reused_prior_yes_ref_blocked_across_work_versions sB refB hrefB
    ⟨entPub1Done refA, by simp [sB, sNewB, sReopen, sReopen1, sClosed1], rfl, hne12, hsameKey⟩
  let q2 : IssueDecisionProgress.Request := ⟨(currentObs sB).token, true, refB, false⟩
  let decB : IssueResult.Rq := { pubB with nd := 1 }
  let ent2 : IssueDecisionProgress.Entry := IssueDecisionProgress.freshEntry (currentObs sB) q2
  let ent2Done : IssueDecisionProgress.Entry := { ent2 with status := ⟨3, by decide⟩ }
  have hcurrB : IssueDecisionProgress.current (currentObs sB) [entPub1Done refA] = [] := by
    unfold IssueDecisionProgress.current
    simp [entPub1Done, entPub1, IssueDecisionProgress.freshEntry, currentObs, sB, sNewB, sReopen, sReopen1, sClosed1, sPub1, init, initForWork, hne12]
  have hauth2 := IssueDecisionProgress.fresh_decision_appends cutParams pubB (currentObs sB) [entPub1Done refA] q2 1
      (.inl rfl) rfl (by decide) rfl rfl hrefB (by decide) (by decide) (fun d hd => by rw [hcurrB] at hd; cases hd)
  have hsd2 := IssueDecisionProgress.fresh_effect cutParams pubB (currentObs sB) [entPub1Done refA] q2 1
      (.inl rfl) rfl (by decide) rfl rfl hrefB (by decide) (by decide) (fun d hd => by rw [hcurrB] at hd; cases hd)
  have hdone2 : updateLastDecision cutParams ⟨"closeDone", []⟩ [entPub1Done refA, ent2] = some [entPub1Done refA, ent2Done] :=
    updateLastDecision_append cutParams ⟨"closeDone", []⟩ [entPub1Done refA] ent2 ent2Done
      (by simp only [updateLastDecision, ent2, IssueDecisionProgress.freshEntry]; rw [IssueResultDecision.step_closeDone]; rfl)
  let t : Sys :=
    { sB with
      rev := 8, record := decB, decisions := [entPub1Done refA, ent2Done],
      persisted := commitStore 8 none [decRec1] decB [entPub1Done refA, ent2Done],
      remoteClosed := true, closePending := none, providerCloses := 2 }
  have hMutStep : StepM true false none cutParams author body sB t :=
    StepM.decideYesClose (rRead := pubB) (g := ⟨2, true, false, refB⟩)
      rfl rfl rfl rfl (fun _ => rfl) (fun h => by cases h) (fun _ h => by cases h)
      (by dsimp [sB, sNewB, sReopen, sReopen1, sClosed1, sPub1, init, initForWork]; decide) hauth2 hsd2
      (saveRev_of_le (by simp [sB, cutParams])) hdone2
      (saveRev_of_le (by simp [sB, cutParams]))
  exact ⟨sB, t, (path_to_reopen1 author body refA hrefA).append (.cons hNewB (.single hPubB)),
    rfl, rfl, rfl, rfl, hBlocked, hMutStep, rfl, rfl⟩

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

theorem nbsp_only_ref_refused_in_authorize (p : Params) (x : IssueResult.Rq) (digestOk : Bool)
    (o : IssueDecisionProgress.Observation) (history : List IssueDecisionProgress.Entry)
    (yes reconsider : Bool) (id : Nat) :
    IssueDecisionProgress.authorize p x digestOk o history ⟨o.token, yes, "\u00a0", reconsider⟩ id = none := by
  have hfields : IssueAssessment.accepts "decisionFields" [yes, !yes, !(consentRefKey "\u00a0").isEmpty] = false := by
    rw [show (consentRefKey "\u00a0").isEmpty = true by decide]; cases yes <;> decide
  unfold IssueDecisionProgress.authorize
  simp only [IssueAssessment.current_observation, decide_true, guard, pure, Bind.bind, Option.bind,
    IssueDecisionProgress.scan_current, hfields]
  have hlook : lookup "acc" (IssueResultDecision.enc
      ⟨0, IssueResultDecision.scanAcc reconsider (!yes) 0 (IssueDecisionProgress.current o history), 0⟩) =
      some (.scalar (.enum (IssueResultDecision.scanAcc reconsider (!yes) 0 (IssueDecisionProgress.current o history)))) := rfl
  simp [hlook, show step IssueResult.M p (IssueResult.enc x)
      ⟨"decide", [boolV digestOk, boolV o.closed,
        enumV (IssueResultDecision.scanAcc reconsider (!yes) 0 (IssueDecisionProgress.current o history)),
        boolV false]⟩ = none by simp [IssueResult.step_decide]]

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

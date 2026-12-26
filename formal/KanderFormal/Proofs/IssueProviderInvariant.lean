import KanderFormal.Proofs.IssueProviderModel
import KanderFormal.Proofs.IssueProviderSafety
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.IssueProviderInvariant

open KanderFormal IssueProviderModel IssueProviderSafety KanderFormal.Proofs.ProofKit

def HasRoom (need : Nat) (p : Params) (s : Sys) : Prop :=
  s.rev + need ≤ p "maxRev" ∧ s.record.nd + 2 ≤ p "maxN" ∧ s.record.nf + 2 ≤ p "maxN" ∧
  s.record.unc ≤ p "maxN" ∧ s.workVer + 1 ≤ p "maxId" ∧ 1 ≤ s.workVer ∧
  2 ≤ p "maxId" ∧ 2 ≤ p "maxN"

structure SysInv (p : Params) (body : String) (s : Sys) : Prop where
  stBound : s.record.st = 0 ∨ s.record.st = 1 ∨ s.record.st = 2 ∨ s.record.st = 3 ∨ s.record.st = 4
  uncBound : s.record.unc ≤ p "maxN"
  fhBound : s.record.fh ≤ p "maxId"
  cleanNoUnc : (s.record.st = 0 ∨ s.record.st = 4) → s.record.unc = 0 ∧ s.postPending = none
  uncPost : s.record.st = 1 →
    s.record.unc = 1 ∧ s.record.full = true ∧
    (s.postPending = some .beforePost ∨
     ∃ cid, 0 < cid ∧ cid ≤ p "maxId" ∧
       (s.postPending = some (.acceptedInvisible cid) ∨ s.postPending = some (.visible cid)))
  pubFacts : (s.record.st = 2 ∨ s.record.st = 3) →
    s.record.unc = 0 ∧ s.record.cpos = true ∧ s.record.full = true ∧ 0 < s.rev ∧
    s.persisted = some ⟨s.rev, s.workSet, s.priorRecords, s.record, s.decisions⟩
  verBound : ∀ e ∈ s.decisions, ∃ v ≤ s.stateVer, e.consent.version = versionTag v
  openDecisions : s.remoteClosed = false →
    decisionOpenOn s.stateVer s.decisions ∨
    (s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions)
  closedDecisions : s.remoteClosed = true →
    (s.closePending = some .acceptedInvisible ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
    visibleRemoteClosed s = true
  existingNonMatch : ∀ c ∈ s.existingComments, c.body ≠ body

theorem initForWork_inv (p : Params) (body : String) (w : Nat) : SysInv p body (initForWork w) where
  stBound := .inl rfl
  uncBound := Nat.zero_le _
  fhBound := Nat.zero_le _
  cleanNoUnc _ := ⟨rfl, rfl⟩
  uncPost h := by cases h
  pubFacts h := by rcases h with h | h <;> cases h
  verBound _ he := by cases he
  openDecisions _ := .inl (fun _ he _ => by cases he)
  closedDecisions h := by cases h
  existingNonMatch _ hc := by cases hc

theorem init_inv (p : Params) (body : String) : SysInv p body init := initForWork_inv p body 1

theorem find_existing_none {author : Nat} {body : String}
    {cs : List IssueProviderObservation.Comment} (h : ∀ c ∈ cs, c.body ≠ body) :
    cs.find? (IssueProviderObservation.commentMatches author body) = none := by
  induction cs with
  | nil => rfl
  | cons c rest ih =>
    have hm : IssueProviderObservation.commentMatches author body c = false := by
      cases hc : IssueProviderObservation.commentMatches author body c with
      | false => rfl
      | true => exact absurd (IssueProviderObservation.matches_iff author body c |>.mp hc).2.2 (h c List.mem_cons_self)
    simp [List.find?, hm, ih (fun x hx => h x (List.mem_cons_of_mem _ hx))]

theorem find_append_of_none {α : Type} {f : α → Bool} {xs ys : List α}
    (h : xs.find? f = none) : (xs ++ ys).find? f = ys.find? f := by
  induction xs with
  | nil => rfl
  | cons x rest ih =>
    simp only [List.find?] at h
    cases hx : f x with
    | true => simp [hx] at h
    | false => simp only [hx] at h; simp [List.cons_append, hx, ih h]

private theorem authorize_implies_open_no_unc {p : Params} {body : String} {rRead : IssueResult.Rq}
    {dg : Bool} {s : Sys} {q : IssueDecisionProgress.Request} {u a : State}
    (inv : SysInv p body s)
    (hauth : IssueDecisionProgress.authorize p rRead dg (currentObs s) s.decisions q 1 = some (u, a)) :
    s.remoteClosed = false ∧ ¬ hasUncertainCloseOn s.stateVer s.decisions := by
  have hvisFalse : visibleRemoteClosed s = false := by
    unfold IssueDecisionProgress.authorize at hauth
    cases htok : IssueAssessment.accepts "currentObservation" [decide (q.token = (currentObs s).token)] with
    | false => simp [htok, guard, failure, Alternative.failure, bind, Option.bind] at hauth
    | true =>
      simp only [htok, guard, Option.pure_def, ↓reduceIte, bind, Option.bind] at hauth
      rw [IssueDecisionProgress.scan_current] at hauth
      have hlu : lookup "acc"
          (IssueResultDecision.enc ⟨0, IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
            (IssueDecisionProgress.current (currentObs s) s.decisions), 0⟩) =
          some (.scalar (.enum (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
            (IssueDecisionProgress.current (currentObs s) s.decisions)))) := rfl
      simp only [hlu] at hauth
      cases hv : visibleRemoteClosed s with
      | false => rfl
      | true =>
        have hnone := (IssueResult.decide_refused p rRead dg (currentObs s).closed
          (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current (currentObs s) s.decisions))
          (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !(IssueDecisionProgress.consentRefKey q.reference).isEmpty])).2.2.2.1 hv
        rw [hnone] at hauth; simp at hauth
  have hnounc : ¬ hasUncertainCloseOn s.stateVer s.decisions := fun ⟨e, he, hveq, hst2⟩ => by
    have hmem : (2 : Nat) ∈ IssueDecisionProgress.current (currentObs s) s.decisions :=
      List.mem_map.mpr ⟨e, List.mem_filter.mpr ⟨he, by simp [currentObs, hveq]⟩, hst2⟩
    rw [IssueDecisionProgress.blocker_forbids_append p rRead dg (currentObs s) s.decisions q 1 2
      hmem (by cases q.reconsider <;> cases q.yes <;> decide)] at hauth
    cases hauth
  have hopen : s.remoteClosed = false := by
    cases hrc : s.remoteClosed with
    | false => rfl
    | true =>
      rcases inv.closedDecisions hrc with ⟨_, hunc⟩ | hvt
      · exact absurd hunc hnounc
      · rw [hvt] at hvisFalse; cases hvisFalse
  exact ⟨hopen, hnounc⟩

theorem authorize_record_eq {p : Params} {rRead rDec : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {a : State}
    (hauth : IssueDecisionProgress.authorize p rRead dg o ds q id = some (IssueResult.enc rDec, a)) :
    rDec = { rRead with nd := rRead.nd + 1 } := by
  unfold IssueDecisionProgress.authorize at hauth
  cases htok : IssueAssessment.accepts "currentObservation" [decide (q.token = o.token)] with
  | false => simp [htok, guard, failure, Alternative.failure, bind, Option.bind] at hauth
  | true =>
    simp only [htok, guard, Option.pure_def, ↓reduceIte, bind, Option.bind] at hauth
    rw [IssueDecisionProgress.scan_current] at hauth
    have hlu : lookup "acc"
        (IssueResultDecision.enc ⟨0, IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current o ds), 0⟩) =
        some (.scalar (.enum (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current o ds)))) := rfl
    simp only [hlu] at hauth
    cases hstep : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"decide", [boolV dg, boolV o.closed,
          enumV (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current o ds)),
          boolV (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !(IssueDecisionProgress.consentRefKey q.reference).isEmpty])]⟩ with
    | none => rw [hstep] at hauth; simp at hauth
    | some u =>
      rw [hstep] at hauth
      cases ha2 : step IssueResultDecision.M p (IssueResultDecision.enc ⟨0, 0, 0⟩)
          ⟨if q.yes = true then "appendYes" else "appendNo", [natV id]⟩ with
      | none => rw [ha2] at hauth; simp at hauth
      | some a2 =>
        rw [ha2] at hauth; simp only [Option.some.injEq, Prod.mk.injEq] at hauth
        have hres := IssueResult.decide_result _ _ _ _ _ _ hstep
        rw [hauth.1] at hres; exact IssueResult.enc_inj hres

private theorem saveDecision_appends_entry {p : Params} {x : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds ds' : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {eff : Bool} {u : State} {stVal : Nat}
    (hauth : IssueDecisionProgress.authorize p x dg o ds q id = some (u, IssueResultDecision.enc ⟨stVal, 0, id⟩))
    (hdec : IssueDecisionProgress.saveDecision p x dg o ds q id = some (ds', eff)) :
    ∃ e, ds' = ds ++ [e] ∧ e.consent = ⟨o.version, q.yes, q.reference⟩ ∧ e.status.val = stVal := by
  unfold IssueDecisionProgress.saveDecision at hdec; rw [hauth] at hdec
  have hlu : lookup "ds" (IssueResultDecision.enc ⟨stVal, 0, id⟩) = some (.scalar (.enum stVal)) := rfl
  simp only [hlu, bind, Option.bind, pure] at hdec
  by_cases hlt : stVal < 8
  · simp only [hlt, ↓reduceDIte, Option.some.injEq, Prod.mk.injEq] at hdec
    obtain ⟨rfl, _⟩ := hdec; exact ⟨⟨⟨o.version, q.yes, q.reference⟩, ⟨stVal, hlt⟩⟩, rfl, rfl, rfl⟩
  · simp [hlt] at hdec

theorem updateLastDecision_mem {p : Params} {ev : Event}
    {ds : List IssueDecisionProgress.Entry} {e : IssueDecisionProgress.Entry}
    {ds' : List IssueDecisionProgress.Entry} {status : Nat}
    (h : updateLastDecision p ev (ds ++ [e]) = some ds')
    (hlast : ∀ e', updateLastDecision p ev [e] = some [e'] → e'.status.val = status) :
    ∀ x ∈ ds', x ∈ ds ∨ (x.consent = e.consent ∧ x.status.val = status) := by
  induction ds generalizing ds' with
  | nil =>
    simp only [List.nil_append] at h
    have h1 := h
    simp only [updateLastDecision] at h
    cases hst : step IssueResultDecision.M p (IssueResultDecision.enc ⟨e.status.val, 0, 0⟩) ev with
    | none => simp [hst] at h
    | some st =>
      cases hlu : lookup "ds" st with
      | none => simp [hst, hlu] at h
      | some v =>
        cases v with
        | scalar sv =>
          cases sv with
          | enum dsv =>
            by_cases hlt : dsv < 8
            · simp only [hst, hlu, hlt, ↓reduceDIte, Option.some.injEq] at h
              subst h; intro x hx; simp only [List.mem_singleton] at hx; subst hx
              exact .inr ⟨rfl, hlast _ h1⟩
            · simp [hst, hlu, hlt] at h
          | _ => simp [hst, hlu] at h
        | _ => simp [hst, hlu] at h
  | cons a rest ih =>
    have hstep : (updateLastDecision p ev (rest ++ [e])).map (a :: ·) = some ds' := by
      cases rest <;> exact h
    cases hu : updateLastDecision p ev (rest ++ [e]) with
    | none => rw [hu] at hstep; cases hstep
    | some tail =>
      rw [hu] at hstep; simp only [Option.map_some, Option.some.injEq] at hstep; subst hstep
      intro x hx
      rcases List.mem_cons.mp hx with rfl | hx
      · exact .inl List.mem_cons_self
      · rcases ih hu x hx with hmem | hr
        · exact .inl (List.mem_cons_of_mem _ hmem)
        · exact .inr hr

private theorem reconcile_uncertain_kept {p : Params} {s : Sys} {c : CloseEffect}
    (hvis : visibleRemoteClosed s = false) (hcp : s.closePending = some c)
    (hunc : hasUncertainCloseOn s.stateVer s.decisions) :
    (if visibleRemoteClosed s = true ∨
        !(s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
          (fun d => decide (d.consent.version = versionTag s.stateVer ∧ d.status.val = 2))
      then none else s.closePending) = some c ∧
    hasUncertainCloseOn s.stateVer (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))) := by
  obtain ⟨e, he, hveq, hst2⟩ := hunc
  have heRec : (IssueDecisionProgress.reconcile p (currentObs s) e).status.val = 2 := by
    rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvis, hveq, hst2]
  have hveq' : (IssueDecisionProgress.reconcile p (currentObs s) e).consent.version = versionTag s.stateVer := hveq
  have hany : (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
      (fun d => decide (d.consent.version = versionTag s.stateVer ∧ d.status.val = 2)) = true :=
    List.any_eq_true.mpr ⟨IssueDecisionProgress.reconcile p (currentObs s) e, List.mem_map_of_mem he, by simp [hveq', heRec]⟩
  exact ⟨by rw [hvis, hany]; simp [hcp], ⟨IssueDecisionProgress.reconcile p (currentObs s) e, List.mem_map_of_mem he, hveq', heRec⟩⟩

private theorem verBound_append {p : Params} {body : String} {s : Sys} {ent : IssueDecisionProgress.Entry}
    (inv : SysInv p body s) (hce : ent.consent.version = versionTag s.stateVer) :
    ∀ e ∈ s.decisions ++ [ent], ∃ v ≤ s.stateVer, e.consent.version = versionTag v := fun e he => by
  rcases List.mem_append.mp he with he | he
  · exact inv.verBound e he
  · simp at he; subst he; exact ⟨s.stateVer, Nat.le_refl _, hce⟩

theorem step_preserves_inv {p : Params} {author : Nat} {body : String} {s t : Sys}
    (inv : SysInv p body s) (h : Step p author body s t) : SysInv p body t := by
  cases h with
  | @inspect r1 r2 hread hrec _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hrecFacts : (r2.st = 0 ∨ r2.st = 1 ∨ r2.st = 2 ∨ r2.st = 3 ∨ r2.st = 4) ∧
        r2.unc ≤ p "maxN" ∧ r2.fh ≤ p "maxId" ∧
        ((r2.st = 0 ∨ r2.st = 4) → r2.unc = 0 ∧ (if r2.st = 2 then none else s.postPending) = none) ∧
        (r2.st = 1 → r2.unc = 1 ∧ r2.full = true ∧
          ((if r2.st = 2 then none else s.postPending) = some .beforePost ∨
           ∃ cid, 0 < cid ∧ cid ≤ p "maxId" ∧
             ((if r2.st = 2 then none else s.postPending) = some (.acceptedInvisible cid) ∨
              (if r2.st = 2 then none else s.postPending) = some (.visible cid)))) ∧
        ((r2.st = 2 ∨ r2.st = 3) → r2.unc = 0 ∧ r2.cpos = true ∧ r2.full = true ∧ 0 < s.rev + 1) := by
      by_cases hst1 : s.record.st = 1
      · have hcond : IssueProviderObservation.inspect p (IssueResult.enc { s.record with iid := true, cw := s.workVer })
            author body id (visibleListing author body s) = some (IssueResult.enc r2) := by simpa [hst1] using hrec
        have hexNone := find_existing_none (author := author) inv.existingNonMatch
        obtain ⟨hunc1, hfull1, hpp1⟩ := inv.uncPost hst1
        rcases hpp1 with hbp | ⟨cid, hcid, hbound, hacc | Hvis⟩
        · simp only [visibleListing, hbp, List.append_nil, IssueProviderObservation.inspect, hexNone] at hcond
          have := IssueResult.enc_inj (Option.some.inj hcond.symm); subst this
          exact ⟨.inr (.inl hst1), inv.uncBound, inv.fhBound,
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h),
            (fun _ => ⟨hunc1, hfull1, by simp [hst1, hbp]⟩),
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h)⟩
        · simp only [visibleListing, hacc, List.append_nil, IssueProviderObservation.inspect, hexNone] at hcond
          have := IssueResult.enc_inj (Option.some.inj hcond.symm); subst this
          exact ⟨.inr (.inl hst1), inv.uncBound, inv.fhBound,
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h),
            (fun _ => ⟨hunc1, hfull1, .inr ⟨cid, hcid, hbound, .inl (by simp [hst1, hacc])⟩⟩),
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h)⟩
        · have hm : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true := by
            simp [IssueProviderObservation.matches_iff, hcid]
          simp only [visibleListing, Hvis, IssueProviderObservation.inspect, find_append_of_none hexNone, List.find?, hm] at hcond
          have := IssueResult.enc_inj (IssueResult.reconcile_result p { s.record with iid := true, cw := s.workVer } inv.uncBound true cid hcond)
          subst this
          exact ⟨.inr (.inr (.inl rfl)), by dsimp; omega, inv.fhBound, (fun h => by rcases h with h | h <;> cases h),
            (fun h => by cases h), (fun _ => ⟨by simp [hunc1], rfl, hfull1, Nat.succ_pos _⟩)⟩
      · have : r2 = { s.record with iid := true, cw := s.workVer } := by simpa [hst1] using hrec
        subst this
        refine ⟨inv.stBound, inv.uncBound, inv.fhBound, ?_, fun h => absurd h hst1, ?_⟩
        · intro hc; obtain ⟨hu, hp⟩ := inv.cleanNoUnc hc; exact ⟨hu, by split <;> first | rfl | exact hp⟩
        · intro hp; obtain ⟨hu, hc, hf, _, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, Nat.succ_pos _⟩
    preserve_inv { inv with
      stBound := hrecFacts.1, uncBound := hrecFacts.2.1, fhBound := hrecFacts.2.2.1,
      cleanNoUnc := hrecFacts.2.2.2.1, uncPost := hrecFacts.2.2.2.2.1,
      pubFacts := (fun hp => let ⟨a, b, c, d⟩ := hrecFacts.2.2.2.2.2 hp; ⟨a, b, c, d, rfl⟩),
      verBound := (fun e he => by obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he; exact inv.verBound e0 he0),
      openDecisions := (fun hopen => by
        rcases inv.openDecisions hopen with hdopen | ⟨hbp, hunc⟩
        · left; intro e he hveq; obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
          rcases hdopen e0 he0 hveq with h1 | h6
          · left; rw [IssueDecisionProgress.reconcile_status]; simp [h1]
          · right; rw [IssueDecisionProgress.reconcile_status]; simp [h6]
        · right; exact reconcile_uncertain_kept (by unfold visibleRemoteClosed; rw [hbp]; exact hopen) hbp hunc),
      closedDecisions := (fun hclosed => by
        rcases inv.closedDecisions hclosed with ⟨hacc, hunc⟩ | hvis
        · left; exact reconcile_uncertain_kept (by unfold visibleRemoteClosed; simp [hacc]) hacc hunc
        · right; simp only [visibleRemoteClosed] at hvis ⊢; simp [hvis]; exact hclosed) }
  | applyPublish hread hint _ _ _ hpub _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have hmax : s.record.unc + 1 ≤ p "maxN" := hintSpec.2.2.1
    have := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst this
    have := IssueResult.enc_inj (IssueResult.publish_result p _ hintSpec.2.2.1 true _ hpub); subst this
    preserve_inv { inv with
      stBound := .inr (.inr (.inl rfl)), uncBound := (by dsimp only; omega),
      cleanNoUnc := (fun h => by rcases h with h | h <;> cases h), uncPost := (fun h => by cases h),
      pubFacts := (fun _ => ⟨by dsimp only; omega, rfl, rfl, by dsimp only; omega, rfl⟩) }
  | applyEquivalent hread _ heq _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have heqSpec := (IssueResult.equivalent_spec p { s.record with iid := true, cw := s.workVer } hcw true true true 1 _ 1 true).1 (by rw [heq]; simp)
    have := IssueResult.enc_inj (IssueResult.equivalent_result p _ hcw true true true 1 _ 1 true heq); subst this
    preserve_inv { inv with
      stBound := .inr (.inr (.inr (.inl rfl))), cleanNoUnc := (fun h => by rcases h with h | h <;> cases h),
      uncPost := (fun h => by cases h), pubFacts := (fun _ => ⟨heqSpec.2.2.2.2.1, rfl, rfl, Nat.succ_pos _, rfl⟩) }
  | reassess hread hre _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hreSpec := (IssueResult.reassess_spec p { s.record with iid := true, cw := s.workVer } hcw).1 (by rw [hre]; simp)
    have huncRe : s.record.unc = 0 := hreSpec.1
    rw [IssueResult.step_reassess p _ hcw] at hre
    simp only [huncRe, hreSpec.2, and_self, ↓reduceIte, Option.some.injEq] at hre
    have := IssueResult.enc_inj hre.symm; subst this
    preserve_inv { inv with
      uncBound := Nat.zero_le _, cleanNoUnc := (fun hc => ⟨rfl, (inv.cleanNoUnc hc).2⟩),
      uncPost := (fun h1 => by rcases hreSpec.2 with h2 | h3 <;> (rw [h1] at *; cases ‹_›)),
      pubFacts := (fun hp => let ⟨_, hc, hf, _, _⟩ := inv.pubFacts hp; ⟨rfl, hc, hf, Nat.succ_pos _, rfl⟩) }
  | providerExternalComment _ _ hnonce =>
    preserve_inv { inv with
      existingNonMatch := (fun c hc => by
        rcases List.mem_append.mp hc with hc | hc
        · exact inv.existingNonMatch c hc
        · simp at hc; subst hc; exact hnonce) }
  | @applyReject rRead rInt rRej hread hint _ hrej _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have hmax : s.record.unc + 1 ≤ p "maxN" := hintSpec.2.2.1
    have hrInt := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint)
    have huncInt : rInt.unc ≤ p "maxN" := by rw [hrInt]; exact hintSpec.2.2.1
    have hfhInt : rInt.fh ≤ p "maxId" := by rw [hrInt]; exact inv.fhBound
    have hrejSpec := (IssueResult.reject_spec p rInt huncInt hfhInt 1).1 (by rw [hrej]; simp)
    have hrRej := IssueResult.enc_inj (IssueResult.reject_result p rInt huncInt hfhInt 1 hrej)
    subst hrRej; subst hrInt
    preserve_inv { inv with
      stBound := .inr (.inr (.inr (.inr rfl))), uncBound := (by dsimp only; omega), fhBound := hrejSpec.1,
      cleanNoUnc := (fun _ => ⟨by dsimp only; omega, rfl⟩), uncPost := (fun h => by cases h),
      pubFacts := (fun h => by rcases h with h | h <;> cases h) }
  | applyCutBeforePost hread hint _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst this
    preserve_inv { inv with
      stBound := .inr (.inl rfl), uncBound := hintSpec.2.2.1,
      cleanNoUnc := (fun h => by rcases h with h | h <;> cases h),
      uncPost := (fun _ => ⟨by dsimp only; omega, rfl, .inl rfl⟩),
      pubFacts := (fun h => by rcases h with h | h <;> cases h) }
  | applyCutAcceptedInvisible hread hint _ hcid hbound =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst this
    preserve_inv { inv with
      stBound := .inr (.inl rfl), uncBound := hintSpec.2.2.1,
      cleanNoUnc := (fun h => by rcases h with h | h <;> cases h),
      uncPost := (fun _ => ⟨by dsimp only; omega, rfl, .inr ⟨_, hcid, hbound, .inl rfl⟩⟩),
      pubFacts := (fun h => by rcases h with h | h <;> cases h) }
  | providerRevealPost hp =>
    preserve_inv { inv with
      cleanNoUnc := (fun hc => by have := (inv.cleanNoUnc hc).2; rw [hp] at this; cases this),
      uncPost := (fun hst1 => by
        obtain ⟨hunc1, hfull1, hpp1⟩ := inv.uncPost hst1
        rcases hpp1 with hbp | ⟨cid', hcid', hbound', hacc | Hvis⟩
        · rw [hp] at hbp; cases hbp
        · rw [hp] at hacc; cases hacc; exact ⟨hunc1, hfull1, .inr ⟨_, hcid', hbound', .inr rfl⟩⟩
        · rw [hp] at Hvis; cases Hvis) }
  | decideNo _ _ _ _ _ hread hauth hdec _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have := authorize_record_eq hauth; subst this
    obtain ⟨hopen, hnounc⟩ := authorize_implies_open_no_unc inv hauth
    obtain ⟨ent, rfl, hce, hst1⟩ := saveDecision_appends_entry hauth hdec
    preserve_inv { inv with
      pubFacts := (fun hp => let ⟨hu, hc, hf, _, _⟩ := inv.pubFacts hp; ⟨hu, hc, hf, Nat.succ_pos _, rfl⟩),
      verBound := verBound_append inv (by rw [hce]; rfl),
      openDecisions := (fun _ => .inl fun e he hveq => by
        rcases inv.openDecisions hopen with hdopen | ⟨_, hunc⟩
        · rcases List.mem_append.mp he with he | he
          · exact hdopen e he hveq
          · simp at he; subst he; exact .inl hst1
        · exact absurd hunc hnounc),
      closedDecisions := (fun hcl => by rw [hopen] at hcl; cases hcl) }
  | decideYesClose _ _ _ _ _ _ _ hread hauth hdec _ hdone _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have := authorize_record_eq hauth; subst this
    obtain ⟨ent, rfl, hce, _⟩ := saveDecision_appends_entry hauth hdec
    preserve_inv { inv with
      pubFacts := (fun hp => let ⟨hu, hc, hf, _, _⟩ := inv.pubFacts hp; ⟨hu, hc, hf, by dsimp only; omega, rfl⟩),
      verBound := (fun e he => by
        have hmem : e.consent ∈ (s.decisions ++ [ent]).map IssueDecisionProgress.Entry.consent := by
          rw [← updateLastDecision_consents p _ hdone]; exact List.mem_map_of_mem he
        obtain ⟨e0, he0, hceq⟩ := List.mem_map.mp hmem
        obtain ⟨v, hv, hveq⟩ := verBound_append inv (by rw [hce]; rfl) e0 he0
        exact ⟨v, hv, by rw [← hceq, hveq]⟩),
      openDecisions := (fun hcl => by cases hcl),
      closedDecisions := (fun _ => .inr rfl) }
  | @decideYesReject rRead rDec rFail q _ dsMid dsRej _ _ _ _ _ _ _ hread hauth hdec _ hrej hfail _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have hrDec := authorize_record_eq hauth
    have hfhDec : rDec.fh ≤ p "maxId" := by rw [hrDec]; exact inv.fhBound
    have hfailSpec := (IssueResult.failClose_spec p rDec hfhDec 1).1 (by rw [hfail]; simp)
    have hrFail := IssueResult.enc_inj (IssueResult.failClose_result p rDec hfhDec 1 hfail)
    subst hrFail; subst hrDec
    obtain ⟨hopen, hnounc⟩ := authorize_implies_open_no_unc inv hauth
    obtain ⟨ent, rfl, hce, hst2⟩ := saveDecision_appends_entry hauth hdec
    have hlast6 : ∀ e', updateLastDecision p ⟨"closeRejected", []⟩ [ent] = some [e'] → e'.status.val = 6 := by
      intro e' hu; simp only [updateLastDecision, hst2] at hu; rw [IssueResultDecision.step_closeRejected] at hu
      have hlu : lookup "ds" (IssueResultDecision.enc ⟨6, 0, 0⟩) = some (.scalar (.enum 6)) := rfl
      simp only [↓reduceIte, hlu, show (6 : Nat) < 8 by decide, ↓reduceDIte, Option.some.injEq, List.cons.injEq, and_true] at hu
      subst hu; rfl
    preserve_inv { inv with
      fhBound := hfailSpec.1,
      pubFacts := (fun hp => let ⟨hu, hc, hf, _, _⟩ := inv.pubFacts hp; ⟨hu, hc, hf, by dsimp only; omega, rfl⟩),
      verBound := (fun e he => by
        rcases updateLastDecision_mem hrej hlast6 e he with he0 | ⟨hceq, _⟩
        · exact inv.verBound e he0
        · exact ⟨s.stateVer, Nat.le_refl _, by rw [hceq, hce]; rfl⟩),
      openDecisions := (fun _ => .inl fun e he hveq => by
        rcases inv.openDecisions hopen with hdopen | ⟨_, hunc⟩
        · rcases updateLastDecision_mem hrej hlast6 e he with he0 | ⟨_, hst6⟩
          · exact hdopen e he0 hveq
          · exact .inr hst6
        · exact absurd hunc hnounc),
      closedDecisions := (fun hcl => by rw [hopen] at hcl; cases hcl) }
  | decideYesCutBeforeClose _ _ _ _ _ _ _ hread hauth hdec _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have := authorize_record_eq hauth; subst this
    obtain ⟨hopen, _⟩ := authorize_implies_open_no_unc inv hauth
    obtain ⟨ent, rfl, hce, hst2⟩ := saveDecision_appends_entry hauth hdec
    preserve_inv { inv with
      pubFacts := (fun hp => let ⟨hu, hc, hf, _, _⟩ := inv.pubFacts hp; ⟨hu, hc, hf, Nat.succ_pos _, rfl⟩),
      verBound := verBound_append inv (by rw [hce]; rfl),
      openDecisions := (fun _ => .inr ⟨rfl, ⟨ent, by simp, by rw [hce]; rfl, hst2⟩⟩),
      closedDecisions := (fun hcl => by rw [hopen] at hcl; cases hcl) }
  | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ hread hauth hdec _ =>
    have := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst this
    have := authorize_record_eq hauth; subst this
    obtain ⟨ent, rfl, hce, hst2⟩ := saveDecision_appends_entry hauth hdec
    preserve_inv { inv with
      pubFacts := (fun hp => let ⟨hu, hc, hf, _, _⟩ := inv.pubFacts hp; ⟨hu, hc, hf, Nat.succ_pos _, rfl⟩),
      verBound := verBound_append inv (by rw [hce]; rfl),
      openDecisions := (fun hcl => by cases hcl),
      closedDecisions := (fun _ => .inl ⟨rfl, ⟨ent, by simp, by rw [hce]; rfl, hst2⟩⟩) }
  | providerRevealClose hc =>
    preserve_inv { inv with
      openDecisions := (fun hopen => by
        rcases inv.openDecisions hopen with hd | ⟨hbp, _⟩
        · exact .inl hd
        · rw [hc] at hbp; cases hbp),
      closedDecisions := (fun hclosed => .inr hclosed) }
  | remoteCloseExternal _ =>
    preserve_inv { inv with
      verBound := (fun e he => let ⟨v, hv, hveq⟩ := inv.verBound e he; ⟨v, Nat.le_succ_of_le hv, hveq⟩),
      openDecisions := (fun h => by cases h), closedDecisions := (fun _ => .inr rfl) }
  | remoteReopen _ =>
    preserve_inv { inv with
      verBound := (fun e he => let ⟨v, hv, hveq⟩ := inv.verBound e he; ⟨v, Nat.le_succ_of_le hv, hveq⟩),
      openDecisions := (fun _ => .inl fun e he hveq => by
        obtain ⟨v, hv, hv2⟩ := inv.verBound e he
        have := versionTag_inj (hv2.symm.trans hveq); dsimp only at this; omega),
      closedDecisions := (fun h => by cases h) }
  | newWorkVersion _ _ _ =>
    preserve_inv { inv with
      stBound := .inl rfl, uncBound := Nat.zero_le _, fhBound := Nat.zero_le _,
      cleanNoUnc := (fun _ => ⟨rfl, rfl⟩), uncPost := (fun h => by cases h),
      pubFacts := (fun h => by rcases h with h | h <;> cases h) }
  | evidenceChange | serviceRestart | casConflict => preserve_inv inv

theorem reachable_sys_inv {p : Params} {author : Nat} {body : String} {s : Sys}
    (h : Path (Step p author body) init s) : SysInv p body s := by
  suffices ∀ {a b : Sys}, Path (Step p author body) a b → SysInv p body a → SysInv p body b from
    this h (init_inv p body)
  intro a b hab
  induction hab with
  | nil => exact id
  | cons e _ ih => exact fun inv => ih (step_preserves_inv inv e)

end KanderFormal.Proofs.IssueProviderInvariant

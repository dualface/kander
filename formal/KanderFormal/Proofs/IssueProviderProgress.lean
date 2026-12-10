import KanderFormal.Proofs.IssueProviderModel
import KanderFormal.Proofs.IssueProviderSafety

/-! Universal reachable-prefix invariant, authorized continuation suffixes from
every reachable prefix (distinguishing unobservable `beforePost`/`beforeClose`
cuts from recoverable prefixes), and joint coupling with `WorkflowProgress`. -/
namespace KanderFormal.Proofs.IssueProviderProgress

open KanderFormal IssueProviderModel IssueProviderSafety

/-- Liveness room assumptions on `p` (storage revision and counter ceilings
have headroom for the finite continuation suffix). -/
def HasRoom (need : Nat) (p : Params) (s : Sys) : Prop :=
  s.rev + need ≤ p "maxRev" ∧ s.record.nd + 2 ≤ p "maxN" ∧ s.record.nf + 2 ≤ p "maxN" ∧
  s.record.unc ≤ p "maxN" ∧ s.workVer ≤ p "maxId" ∧ 1 ≤ s.workVer ∧
  2 ≤ p "maxId" ∧ 2 ≤ p "maxN"

/-- Structural invariant preserved by every reachable prefix from `init`. -/
structure SysInv (p : Params) (s : Sys) : Prop where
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
    s.record.unc = 0 ∧ s.record.cpos = true ∧ s.record.full = true ∧ 0 < s.rev
  verBound : ∀ e ∈ s.decisions, ∃ v ≤ s.stateVer, e.consent.version = versionTag v
  openDecisions : s.remoteClosed = false →
    decisionOpenOn s.stateVer s.decisions ∨
    (s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions)
  closedDecisions : s.remoteClosed = true →
    (s.closePending = some .acceptedInvisible ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
    visibleRemoteClosed s = true

theorem init_inv (p : Params) : SysInv p init where
  stBound := .inl rfl
  uncBound := Nat.zero_le _
  fhBound := Nat.zero_le _
  cleanNoUnc _ := ⟨rfl, rfl⟩
  uncPost h := by cases h
  pubFacts h := by rcases h with h | h <;> cases h
  verBound _ he := by cases he
  openDecisions _ := .inl (fun _ he _ => by cases he)
  closedDecisions h := by cases h

private theorem authorize_implies_open_no_unc {p : Params} {rRead : IssueResult.Rq}
    {s : Sys} {q : IssueDecisionProgress.Request} {u a : State}
    (inv : SysInv p s)
    (hauth : IssueDecisionProgress.authorize p rRead true (currentObs s) s.decisions q 1 = some (u, a)) :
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
        have hcl : (currentObs s).closed = true := hv
        have hnone := (IssueResult.decide_refused p rRead true (currentObs s).closed
          (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
            (IssueDecisionProgress.current (currentObs s) s.decisions))
          (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !q.reference.trimAscii.isEmpty])).2.2.2.1 hcl
        rw [hnone] at hauth
        simp at hauth
  have hnounc : ¬ hasUncertainCloseOn s.stateVer s.decisions := by
    intro ⟨e, he, hveq, hst2⟩
    have hmem : (2 : Nat) ∈ IssueDecisionProgress.current (currentObs s) s.decisions := by
      unfold IssueDecisionProgress.current
      exact List.mem_map.mpr ⟨e, List.mem_filter.mpr ⟨he, by simp [currentObs, hveq]⟩, hst2⟩
    have hnone := IssueDecisionProgress.blocker_forbids_append p rRead true (currentObs s) s.decisions q 1 2
      hmem (by cases q.reconsider <;> cases q.yes <;> decide)
    rw [hnone] at hauth
    cases hauth
  have hopen : s.remoteClosed = false := by
    cases hrc : s.remoteClosed with
    | false => rfl
    | true =>
      rcases inv.closedDecisions hrc with ⟨_, hunc⟩ | hvt
      · exact absurd hunc hnounc
      · rw [hvt] at hvisFalse; cases hvisFalse
  exact ⟨hopen, hnounc⟩

private theorem authorize_record_eq {p : Params} {rRead rDec : IssueResult.Rq}
    {o : IssueDecisionProgress.Observation} {ds : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {a : State}
    (hauth : IssueDecisionProgress.authorize p rRead true o ds q id = some (IssueResult.enc rDec, a)) :
    rDec = { rRead with nd := rRead.nd + 1 } := by
  unfold IssueDecisionProgress.authorize at hauth
  cases htok : IssueAssessment.accepts "currentObservation" [decide (q.token = o.token)] with
  | false => simp [htok, guard, failure, Alternative.failure, bind, Option.bind] at hauth
  | true =>
    simp only [htok, guard, Option.pure_def, ↓reduceIte, bind, Option.bind] at hauth
    rw [IssueDecisionProgress.scan_current] at hauth
    have hlu : lookup "acc"
        (IssueResultDecision.enc ⟨0, IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
          (IssueDecisionProgress.current o ds), 0⟩) =
        some (.scalar (.enum (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
          (IssueDecisionProgress.current o ds)))) := rfl
    simp only [hlu] at hauth
    cases hstep : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"decide", [boolV true, boolV o.closed,
          enumV (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current o ds)),
          boolV (IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !q.reference.trimAscii.isEmpty])]⟩ with
    | none => rw [hstep] at hauth; simp at hauth
    | some u =>
      rw [hstep] at hauth
      cases ha2 : step IssueResultDecision.M p (IssueResultDecision.enc ⟨0, 0, 0⟩)
          ⟨if q.yes = true then "appendYes" else "appendNo", [natV id]⟩ with
      | none => rw [ha2] at hauth; simp at hauth
      | some a2 =>
        rw [ha2] at hauth
        simp only [Option.some.injEq, Prod.mk.injEq] at hauth
        have hres := IssueResult.decide_result _ _ _ _ _ _ hstep
        rw [hauth.1] at hres
        exact IssueResult.enc_inj hres

private theorem saveDecision_appends_entry {p : Params} {x : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds ds' : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {eff : Bool} {u : State} {stVal : Nat}
    (hauth : IssueDecisionProgress.authorize p x dg o ds q id = some (u, IssueResultDecision.enc ⟨stVal, 0, id⟩))
    (hdec : IssueDecisionProgress.saveDecision p x dg o ds q id = some (ds', eff)) :
    ∃ e, ds' = ds ++ [e] ∧ e.consent = ⟨o.version, q.yes, q.reference⟩ ∧ e.status.val = stVal := by
  unfold IssueDecisionProgress.saveDecision at hdec
  rw [hauth] at hdec
  have hlu : lookup "ds" (IssueResultDecision.enc ⟨stVal, 0, id⟩) = some (.scalar (.enum stVal)) := rfl
  simp only [hlu, bind, Option.bind, pure] at hdec
  by_cases hlt : stVal < 8
  · simp only [hlt, ↓reduceDIte, Option.some.injEq, Prod.mk.injEq] at hdec
    obtain ⟨rfl, _⟩ := hdec
    exact ⟨⟨⟨o.version, q.yes, q.reference⟩, ⟨stVal, hlt⟩⟩, rfl, rfl, rfl⟩
  · simp [hlt] at hdec

private theorem updateLastDecision_mem {p : Params} {ev : Event}
    {ds : List IssueDecisionProgress.Entry} {e : IssueDecisionProgress.Entry}
    {ds' : List IssueDecisionProgress.Entry} {status : Nat}
    (h : updateLastDecision p ev (ds ++ [e]) = some ds')
    (hlast : ∀ e', updateLastDecision p ev [e] = some [e'] → e'.status.val = status) :
    ∀ x ∈ ds', x ∈ ds ∨ (x.consent = e.consent ∧ x.status.val = status) := by
  induction ds generalizing ds' with
  | nil =>
    simp only [List.nil_append] at h
    cases hu : updateLastDecision p ev [e] with
    | none => rw [hu] at h; cases h
    | some res =>
      rw [hu] at h; cases h
      simp only [updateLastDecision] at hu
      cases hst : step IssueResultDecision.M p (IssueResultDecision.enc ⟨e.status.val, 0, 0⟩) ev with
      | none => rw [hst] at hu; cases hu
      | some st =>
        cases hlu : lookup "ds" st with
        | none => simp [hst, hlu] at hu
        | some v =>
          cases v with
          | scalar sv =>
            cases sv with
            | enum dsv =>
              by_cases hlt : dsv < 8
              · simp only [hst, hlu, hlt, ↓reduceDIte, Option.some.injEq] at hu
                subst hu
                intro x hx
                simp only [List.mem_singleton] at hx
                subst hx
                refine .inr ⟨rfl, hlast _ ?_⟩
                simp [updateLastDecision, hst, hlu, hlt]
              · simp [hst, hlu, hlt] at hu
            | _ => simp [hst, hlu] at hu
          | _ => simp [hst, hlu] at hu
  | cons a rest ih =>
    cases rest with
    | nil =>
      simp only [List.cons_append, List.nil_append, updateLastDecision] at h
      cases hu : updateLastDecision p ev [e] with
      | none =>
        simp only [updateLastDecision] at hu
        rw [hu] at h; cases h
      | some tail =>
        have hu' : updateLastDecision p ev [e] = some tail := hu
        simp only [updateLastDecision] at hu
        rw [hu] at h
        simp only [Option.map_some, Option.some.injEq] at h
        subst h
        intro x hx
        rcases List.mem_cons.mp hx with rfl | hx
        · exact .inl List.mem_cons_self
        · rcases ih (by simpa using hu') x hx with hnil | hr
          · cases hnil
          · exact .inr hr
    | cons b rest2 =>
      change (updateLastDecision p ev ((b :: rest2) ++ [e])).map (a :: ·) = some ds' at h
      cases hu : updateLastDecision p ev ((b :: rest2) ++ [e]) with
      | none => rw [hu] at h; cases h
      | some tail =>
        rw [hu] at h
        simp only [Option.map_some, Option.some.injEq] at h
        subst h
        intro x hx
        rcases List.mem_cons.mp hx with rfl | hx
        · exact .inl List.mem_cons_self
        · rcases ih hu x hx with hmem | hr
          · exact .inl (List.mem_cons_of_mem _ hmem)
          · exact .inr hr

theorem step_preserves_inv {p : Params} {author : Nat} {body : String} {s t : Sys}
    (inv : SysInv p s) (h : Step p author body s t) : SysInv p t := by
  cases h with
  | @inspect r1 r2 hread hrec _ =>
    have hr1eq := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread)
    subst hr1eq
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
            author body id (visibleListing author body s) = some (IssueResult.enc r2) := by
          simpa [hst1] using hrec
        obtain ⟨hunc1, hfull1, hpp1⟩ := inv.uncPost hst1
        rcases hpp1 with hbp | ⟨cid, hcid, hbound, hacc | Hvis⟩
        · simp [visibleListing, hbp, IssueProviderObservation.inspect] at hcond
          have hr2 := IssueResult.enc_inj hcond.symm; subst hr2
          exact ⟨.inr (.inl hst1), inv.uncBound, inv.fhBound,
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h),
            (fun _ => ⟨hunc1, hfull1, by simp [hst1, hbp]⟩),
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h)⟩
        · simp [visibleListing, hacc, IssueProviderObservation.inspect] at hcond
          have hr2 := IssueResult.enc_inj hcond.symm; subst hr2
          exact ⟨.inr (.inl hst1), inv.uncBound, inv.fhBound,
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h),
            (fun _ => ⟨hunc1, hfull1, .inr ⟨cid, hcid, hbound, .inl (by simp [hst1, hacc])⟩⟩),
            (fun h => by rcases h with h | h <;> rw [hst1] at h <;> cases h)⟩
        · have hm : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true := by
            simp [IssueProviderObservation.matches_iff, hcid]
          simp only [visibleListing, Hvis, IssueProviderObservation.inspect, List.find?, hm] at hcond
          have hstep := IssueResult.reconcile_result p { s.record with iid := true, cw := s.workVer }
            inv.uncBound true cid hcond
          have hr2 := IssueResult.enc_inj hstep
          subst hr2
          exact ⟨.inr (.inr (.inl rfl)), by dsimp; omega, inv.fhBound, (fun h => by rcases h with h | h <;> cases h),
            (fun h => by cases h), (fun _ => ⟨by simp [hunc1], rfl, hfull1, Nat.succ_pos _⟩)⟩
      · have hr2eq : r2 = { s.record with iid := true, cw := s.workVer } := by simpa [hst1] using hrec
        subst hr2eq
        refine ⟨inv.stBound, inv.uncBound, inv.fhBound, ?_, fun h => absurd h hst1, ?_⟩
        · intro hc; obtain ⟨hu, hp⟩ := inv.cleanNoUnc hc; exact ⟨hu, by split <;> first | rfl | exact hp⟩
        · intro hp; obtain ⟨hu, hc, hf, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, Nat.succ_pos _⟩
    refine ⟨hrecFacts.1, hrecFacts.2.1, hrecFacts.2.2.1, hrecFacts.2.2.2.1, hrecFacts.2.2.2.2.1,
      hrecFacts.2.2.2.2.2, ?_, ?_, ?_⟩
    · intro e he; obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he; exact inv.verBound e0 he0
    · intro hopen
      rcases inv.openDecisions hopen with hdopen | ⟨hbp, e, he, hveq, hst2⟩
      · left
        intro e he hveq
        obtain ⟨e0, he0, rfl⟩ := List.mem_map.mp he
        rcases hdopen e0 he0 hveq with h1 | h6
        · left; rw [IssueDecisionProgress.reconcile_status]; simp [h1]
        · right; rw [IssueDecisionProgress.reconcile_status]; simp [h6]
      · right
        have hvis : visibleRemoteClosed s = false := by unfold visibleRemoteClosed; rw [hbp]; exact hopen
        have heRec : (IssueDecisionProgress.reconcile p (currentObs s) e).status.val = 2 := by
          rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvis, hveq, hst2]
        have hveq' : (IssueDecisionProgress.reconcile p (currentObs s) e).consent.version = versionTag s.stateVer := hveq
        have hany : (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
            (fun d => decide (d.consent.version = versionTag s.stateVer ∧ d.status.val = 2)) = true :=
          List.any_eq_true.mpr ⟨IssueDecisionProgress.reconcile p (currentObs s) e,
            List.mem_map_of_mem he, by simp [hveq', heRec]⟩
        exact ⟨by dsimp only; rw [hvis, hany]; simp [hbp],
          ⟨IssueDecisionProgress.reconcile p (currentObs s) e, List.mem_map_of_mem he, hveq', heRec⟩⟩
    · intro hclosed
      rcases inv.closedDecisions hclosed with ⟨hacc, e, he, hveq, hst2⟩ | hvis
      · left
        have hvis : visibleRemoteClosed s = false := by unfold visibleRemoteClosed; simp [hacc]
        have heRec : (IssueDecisionProgress.reconcile p (currentObs s) e).status.val = 2 := by
          rw [IssueDecisionProgress.reconcile_status]; simp [currentObs, hvis, hveq, hst2]
        have hveq' : (IssueDecisionProgress.reconcile p (currentObs s) e).consent.version = versionTag s.stateVer := hveq
        have hany : (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
            (fun d => decide (d.consent.version = versionTag s.stateVer ∧ d.status.val = 2)) = true :=
          List.any_eq_true.mpr ⟨IssueDecisionProgress.reconcile p (currentObs s) e,
            List.mem_map_of_mem he, by simp [hveq', heRec]⟩
        exact ⟨by dsimp only; rw [hvis, hany]; simp [hacc],
          ⟨IssueDecisionProgress.reconcile p (currentObs s) e, List.mem_map_of_mem he, hveq', heRec⟩⟩
      · right; simp only [visibleRemoteClosed] at hvis ⊢; simp [hvis]; exact hclosed
  | applyPublish hread hint _ _ _ hpub _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw
      true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have hmax : s.record.unc + 1 ≤ p "maxN" := hintSpec.2.2.1
    have hrInt := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst hrInt
    have hrPub := IssueResult.enc_inj (IssueResult.publish_result p _ hintSpec.2.2.1 true _ hpub); subst hrPub
    exact ⟨.inr (.inr (.inl rfl)), by dsimp only; omega, inv.fhBound,
      (fun h => by rcases h with h | h <;> cases h),
      (fun h => by cases h), (fun _ => ⟨by dsimp only; omega, rfl, rfl, by dsimp only; omega⟩),
      inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | applyEquivalent hread heq _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have heqSpec := (IssueResult.equivalent_spec p { s.record with iid := true, cw := s.workVer } hcw
      true true true 1 _ 1 true).1 (by rw [heq]; simp)
    have hrEq := IssueResult.enc_inj (IssueResult.equivalent_result p _ hcw true true true 1 _ 1 true heq); subst hrEq
    exact ⟨.inr (.inr (.inr (.inl rfl))), inv.uncBound, inv.fhBound, (fun h => by rcases h with h | h <;> cases h),
      (fun h => by cases h), (fun _ => ⟨heqSpec.2.2.2.2.1, rfl, rfl, Nat.succ_pos _⟩),
      inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | @applyReject rRead rInt rRej hread hint _ hrej _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw
      true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have hmax : s.record.unc + 1 ≤ p "maxN" := hintSpec.2.2.1
    have hrInt := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint)
    have huncInt : rInt.unc ≤ p "maxN" := by rw [hrInt]; exact hintSpec.2.2.1
    have hfhInt : rInt.fh ≤ p "maxId" := by rw [hrInt]; exact inv.fhBound
    have hrejSpec := (IssueResult.reject_spec p rInt huncInt hfhInt 1).1 (by rw [hrej]; simp)
    have hrRej := IssueResult.enc_inj (IssueResult.reject_result p rInt huncInt hfhInt 1 hrej)
    subst hrRej; subst hrInt
    exact ⟨.inr (.inr (.inr (.inr rfl))), by dsimp only; omega, hrejSpec.1,
      (fun _ => ⟨by dsimp only; omega, rfl⟩), (fun h => by cases h),
      (fun h => by rcases h with h | h <;> cases h), inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | applyCutBeforePost hread hint _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw
      true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have hrInt := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst hrInt
    exact ⟨.inr (.inl rfl), hintSpec.2.2.1, inv.fhBound, (fun h => by rcases h with h | h <;> cases h),
      (fun _ => ⟨by dsimp only; omega, rfl, .inl rfl⟩), (fun h => by rcases h with h | h <;> cases h),
      inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | applyCutAcceptedInvisible hread hint _ hcid hbound =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hcw := ((IssueResult.read_spec _ _ _ _ _).1 (by rw [hread]; simp)).1
    have hintSpec := (IssueResult.intent_spec p { s.record with iid := true, cw := s.workVer } hcw
      true true false true 1 1 true).1 (by rw [hint]; simp)
    have hunc0 : s.record.unc = 0 := hintSpec.2.2.2.2.1
    have hrInt := IssueResult.enc_inj (IssueResult.intent_result p _ hcw true true false true 1 1 true hint); subst hrInt
    exact ⟨.inr (.inl rfl), hintSpec.2.2.1, inv.fhBound, (fun h => by rcases h with h | h <;> cases h),
      (fun _ => ⟨by dsimp only; omega, rfl, .inr ⟨_, hcid, hbound, .inl rfl⟩⟩),
      (fun h => by rcases h with h | h <;> cases h), inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | providerRevealPost hp =>
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, ?_, ?_, inv.pubFacts, inv.verBound,
      inv.openDecisions, inv.closedDecisions⟩
    · intro hc; have := (inv.cleanNoUnc hc).2; rw [hp] at this; cases this
    · intro hst1
      obtain ⟨hunc1, hfull1, hpp1⟩ := inv.uncPost hst1
      rcases hpp1 with hbp | ⟨cid', hcid', hbound', hacc | Hvis⟩
      · rw [hp] at hbp; cases hbp
      · rw [hp] at hacc; cases hacc; exact ⟨hunc1, hfull1, .inr ⟨_, hcid', hbound', .inr rfl⟩⟩
      · rw [hp] at Hvis; cases Hvis
  | decideNo _ hread hauth hdec _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hrDec := authorize_record_eq hauth; subst hrDec
    obtain ⟨hopen, hnounc⟩ := authorize_implies_open_no_unc inv hauth
    obtain ⟨ent, rfl, hce, hst1⟩ := saveDecision_appends_entry hauth hdec
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, ?_, ?_, ?_, ?_⟩
    · intro hp; obtain ⟨hu, hc, hf, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, Nat.succ_pos _⟩
    · intro e he
      rcases List.mem_append.mp he with he | he
      · exact inv.verBound e he
      · simp at he; subst he; exact ⟨s.stateVer, Nat.le_refl _, by rw [hce]; rfl⟩
    · intro _
      left
      rcases inv.openDecisions hopen with hdopen | ⟨_, hunc⟩
      · intro e he hveq
        rcases List.mem_append.mp he with he | he
        · exact hdopen e he hveq
        · simp at he; subst he; exact .inl hst1
      · exact absurd hunc hnounc
    · intro hcl; rw [hopen] at hcl; cases hcl
  | decideYesClose _ hread hauth hdec _ hdone _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hrDec := authorize_record_eq hauth; subst hrDec
    obtain ⟨ent, rfl, hce, _⟩ := saveDecision_appends_entry hauth hdec
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, ?_, ?_, ?_, ?_⟩
    · intro hp; obtain ⟨hu, hc, hf, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, by dsimp only; omega⟩
    · intro e he
      have hmem : e.consent ∈ (s.decisions ++ [ent]).map IssueDecisionProgress.Entry.consent := by
        rw [← updateLastDecision_consents p _ hdone]; exact List.mem_map_of_mem he
      obtain ⟨e0, he0, hceq⟩ := List.mem_map.mp hmem
      rcases List.mem_append.mp he0 with he0 | he0
      · obtain ⟨v, hv, hveq⟩ := inv.verBound e0 he0; exact ⟨v, hv, by rw [← hceq, hveq]⟩
      · simp at he0; subst he0; exact ⟨s.stateVer, Nat.le_refl _, by rw [← hceq, hce]; rfl⟩
    · intro hcl; cases hcl
    · intro _; right; rfl
  | @decideYesReject rRead rDec rFail q dsMid dsRej _ hread hauth hdec _ hrej hfail _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hrDec := authorize_record_eq hauth
    have hfhDec : rDec.fh ≤ p "maxId" := by rw [hrDec]; exact inv.fhBound
    have hfailSpec := (IssueResult.failClose_spec p rDec hfhDec 1).1 (by rw [hfail]; simp)
    have hrFail := IssueResult.enc_inj (IssueResult.failClose_result p rDec hfhDec 1 hfail)
    subst hrFail; subst hrDec
    obtain ⟨hopen, hnounc⟩ := authorize_implies_open_no_unc inv hauth
    obtain ⟨ent, rfl, hce, hst2⟩ := saveDecision_appends_entry hauth hdec
    have hlast6 : ∀ e', updateLastDecision p ⟨"closeRejected", []⟩ [ent] = some [e'] → e'.status.val = 6 := by
      intro e' hu
      simp only [updateLastDecision, hst2] at hu
      rw [IssueResultDecision.step_closeRejected] at hu
      have hlu : lookup "ds" (IssueResultDecision.enc ⟨6, 0, 0⟩) = some (.scalar (.enum 6)) := rfl
      simp only [↓reduceIte, hlu, show (6 : Nat) < 8 by decide, ↓reduceDIte, Option.some.injEq, List.cons.injEq, and_true] at hu
      subst hu; rfl
    refine ⟨inv.stBound, inv.uncBound, hfailSpec.1, inv.cleanNoUnc, inv.uncPost, ?_, ?_, ?_, ?_⟩
    · intro hp; obtain ⟨hu, hc, hf, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, by dsimp only; omega⟩
    · intro e he
      rcases updateLastDecision_mem hrej hlast6 e he with he0 | ⟨hceq, _⟩
      · exact inv.verBound e he0
      · exact ⟨s.stateVer, Nat.le_refl _, by rw [hceq, hce]; rfl⟩
    · intro _
      left
      rcases inv.openDecisions hopen with hdopen | ⟨_, hunc⟩
      · intro e he hveq
        rcases updateLastDecision_mem hrej hlast6 e he with he0 | ⟨_, hst6⟩
        · exact hdopen e he0 hveq
        · exact .inr hst6
      · exact absurd hunc hnounc
    · intro hcl; rw [hopen] at hcl; cases hcl
  | decideYesCutBeforeClose _ hread hauth hdec _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hrDec := authorize_record_eq hauth; subst hrDec
    obtain ⟨hopen, _⟩ := authorize_implies_open_no_unc inv hauth
    obtain ⟨ent, rfl, hce, hst2⟩ := saveDecision_appends_entry hauth hdec
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, ?_, ?_, ?_, ?_⟩
    · intro hp; obtain ⟨hu, hc, hf, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, Nat.succ_pos _⟩
    · intro e he
      rcases List.mem_append.mp he with he | he
      · exact inv.verBound e he
      · simp at he; subst he; exact ⟨s.stateVer, Nat.le_refl _, by rw [hce]; rfl⟩
    · intro _; right; exact ⟨rfl, ⟨ent, by simp, by rw [hce]; rfl, hst2⟩⟩
    · intro hcl; rw [hopen] at hcl; cases hcl
  | decideYesCutAcceptedInvisible _ hread hauth hdec _ =>
    have hr1 := IssueResult.enc_inj (IssueResult.read_result _ _ _ _ _ hread); subst hr1
    have hrDec := authorize_record_eq hauth; subst hrDec
    obtain ⟨ent, rfl, hce, hst2⟩ := saveDecision_appends_entry hauth hdec
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, ?_, ?_, ?_, ?_⟩
    · intro hp; obtain ⟨hu, hc, hf, _⟩ := inv.pubFacts hp; exact ⟨hu, hc, hf, Nat.succ_pos _⟩
    · intro e he
      rcases List.mem_append.mp he with he | he
      · exact inv.verBound e he
      · simp at he; subst he; exact ⟨s.stateVer, Nat.le_refl _, by rw [hce]; rfl⟩
    · intro hcl; cases hcl
    · intro _; left; exact ⟨rfl, ⟨ent, by simp, by rw [hce]; rfl, hst2⟩⟩
  | providerRevealClose hc =>
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, inv.pubFacts, inv.verBound, ?_, ?_⟩
    · intro hopen
      rcases inv.openDecisions hopen with hd | ⟨hbp, _⟩
      · exact .inl hd
      · rw [hc] at hbp; cases hbp
    · intro hclosed; right; unfold visibleRemoteClosed; exact hclosed
  | remoteCloseExternal _ =>
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, inv.pubFacts, ?_, ?_, ?_⟩
    · intro e he; obtain ⟨v, hv, hveq⟩ := inv.verBound e he; exact ⟨v, Nat.le_succ_of_le hv, hveq⟩
    · intro h; cases h
    · intro _; right; rfl
  | remoteReopen _ =>
    refine ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, inv.pubFacts, ?_, ?_, ?_⟩
    · intro e he; obtain ⟨v, hv, hveq⟩ := inv.verBound e he; exact ⟨v, Nat.le_succ_of_le hv, hveq⟩
    · intro _
      left
      intro e he hveq
      obtain ⟨v, hv, hv2⟩ := inv.verBound e he
      have := versionTag_inj (hv2.symm.trans hveq)
      dsimp only at this
      omega
    · intro h; cases h
  | evidenceChange =>
    exact ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, inv.pubFacts,
      inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | serviceRestart =>
    exact ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, inv.pubFacts,
      inv.verBound, inv.openDecisions, inv.closedDecisions⟩
  | casConflict =>
    exact ⟨inv.stBound, inv.uncBound, inv.fhBound, inv.cleanNoUnc, inv.uncPost, inv.pubFacts,
      inv.verBound, inv.openDecisions, inv.closedDecisions⟩

theorem reachable_sys_inv {p : Params} {author : Nat} {body : String} {s : Sys}
    (h : Path (Step p author body) init s) : SysInv p s := by
  suffices ∀ {a b : Sys}, Path (Step p author body) a b → SysInv p a → SysInv p b from
    this h (init_inv p)
  intro a b hab
  induction hab with
  | nil => exact id
  | cons e _ ih => exact fun inv => ih (step_preserves_inv inv e)

/-! ## Concrete authorized continuation lemmas -/

/-- Once an `acceptedInvisible` or `visible` publication is present, `inspect`
(preceded by `providerRevealPost` if still invisible) reconciles the uncertain
record to `published` with zero additional posts. -/
theorem settle_publication {p : Params} {author : Nat} {body : String}
    {s : Sys} {cid : Nat}
    (hst : s.record.st = 1) (hunc : s.record.unc = 1)
    (hp : s.postPending = some (.acceptedInvisible cid) ∨ s.postPending = some (.visible cid))
    (hcid : 0 < cid) (hbound : cid ≤ p "maxId") (hroom : HasRoom 1 p s) :
    ∃ t, Path (Step p author body) s t ∧
      t.record.st = 2 ∧ t.record.cpos = true ∧ t.record.unc = 0 ∧ t.record.cid = cid ∧
      t.record.full = s.record.full ∧ t.remoteClosed = s.remoteClosed ∧
      t.stateVer = s.stateVer ∧ t.workVer = s.workVer ∧ t.rev = s.rev + 1 ∧
      t.record.nd = s.record.nd ∧ t.record.nf = s.record.nf ∧
      t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses ∧
      t.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)) ∧
      0 < t.rev ∧ durableReadBack p t = some (t.rev, t.record, t.decisions) := by
  have fromVis : ∀ (s1 : Sys), s1.record = s.record → s1.rev = s.rev → s1.workVer = s.workVer →
      s1.stateVer = s.stateVer → s1.remoteClosed = s.remoteClosed →
      s1.closePending = s.closePending → s1.decisions = s.decisions →
      s1.providerPosts = s.providerPosts → s1.providerCloses = s.providerCloses →
      s1.postPending = some (.visible cid) →
      ∃ t, Step p author body s1 t ∧
        t.record.st = 2 ∧ t.record.cpos = true ∧ t.record.unc = 0 ∧ t.record.cid = cid ∧
        t.record.full = s.record.full ∧ t.remoteClosed = s.remoteClosed ∧
        t.stateVer = s.stateVer ∧ t.workVer = s.workVer ∧ t.rev = s.rev + 1 ∧
        t.record.nd = s.record.nd ∧ t.record.nf = s.record.nf ∧
        t.providerPosts = s.providerPosts ∧ t.providerCloses = s.providerCloses ∧
        t.decisions = s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)) ∧
        0 < t.rev ∧ durableReadBack p t = some (t.rev, t.record, t.decisions) := by
    intro s1 hrecEq hrevEq hwEq hsvEq hrcEq hcpEq hdecEq hppEq hpcEq hvis
    let r1 : IssueResult.Rq := { s1.record with iid := true, cw := s1.workVer }
    let r2 : IssueResult.Rq := { r1 with st := 2, cpos := true, unc := 0, cid := cid }
    have hread : step IssueResult.M p (IssueResult.enc s1.record)
        ⟨"read", [boolV true, boolV true, natV s1.workVer]⟩ = some (IssueResult.enc r1) :=
      read_ok (hwEq ▸ hroom.2.2.2.2.2.1) (hwEq ▸ hroom.2.2.2.2.1)
    have hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true := by
      simp [IssueProviderObservation.matches_iff, hcid]
    have hrec : IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
        (visibleListing author body s1) = some (IssueResult.enc r2) := by
      simp only [visibleListing, hvis, IssueProviderObservation.inspect, List.find?, hmatch]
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
      by simp [t, hdecEq, hobsEq], Nat.succ_pos _, durableReadBack_always p t⟩
  rcases hp with hacc | hvis
  · let s1 := { s with postPending := some (.visible cid) }
    obtain ⟨t, h2, rest⟩ := fromVis s1 rfl rfl rfl rfl rfl rfl rfl rfl rfl rfl
    exact ⟨t, .cons (Step.providerRevealPost hacc) (.single h2), rest⟩
  · obtain ⟨t, h2, rest⟩ := fromVis s rfl rfl rfl rfl rfl rfl rfl rfl rfl hvis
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
      durableReadBack p t = some (t.rev, t.record, t.decisions) := by
  let s1 := { s with closePending := some .visible }
  have h1 : Step p author body s s1 := Step.providerRevealClose hcp
  let r1 : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
  have hread : step IssueResult.M p (IssueResult.enc s1.record)
      ⟨"read", [boolV true, boolV true, natV s1.workVer]⟩ = some (IssueResult.enc r1) :=
    read_ok hroom.2.2.2.2.2.1 hroom.2.2.2.2.1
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
  refine ⟨t, .cons h1 (.single h2), ?_, rfl, durableReadBack_always p t⟩
  refine ⟨Nat.succ_pos _, hpub, hunc0, hclosed, by simp [visibleRemoteClosed, t, s1, hclosed], .inr ?_⟩
  obtain ⟨e, he, hveq, hst2⟩ := hdec
  refine ⟨IssueDecisionProgress.reconcile p (currentObs s1) e, List.mem_map_of_mem he, hveq, ?_⟩
  rw [IssueDecisionProgress.reconcile_status]
  simp [currentObs, hvis1, hst2]

/-- From any published/equivalent open state with `decisionOpenOn`, explicit
human authorization reaches either `declined` (zero close calls) or
`authorizedClose` (one close call), with durable read-back. -/
theorem decide_from_published_open {p : Params} {author : Nat} {body : String} {s : Sys}
    (hpub : s.record.st = 2 ∨ s.record.st = 3) (hfull : s.record.full = true) (hunc0 : s.record.unc = 0)
    (hvis : visibleRemoteClosed s = false)
    (hopenDec : decisionOpenOn s.stateVer s.decisions)
    (hroom : HasRoom 2 p s) (wantClose : Bool) (ref : String) (href : ref.trimAscii.isEmpty = false) :
    ∃ t, Path (Step p author body) s t ∧
      satisfies (if wantClose then .authorizedClose else .declined) t ∧
      t.providerCloses = s.providerCloses + wantClose.toNat ∧
      durableReadBack p t = some (t.rev, t.record, t.decisions) := by
  let rRead : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
  have hread : step IssueResult.M p (IssueResult.enc s.record)
      ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead) :=
    read_ok hroom.2.2.2.2.2.1 hroom.2.2.2.2.1
  let q : IssueDecisionProgress.Request := ⟨(currentObs s).token, wantClose, ref, true⟩
  have hprior : ∀ d ∈ IssueDecisionProgress.current (currentObs s) s.decisions,
      IssueResultDecision.cls d true (!wantClose) = 0 := by
    intro d hd
    unfold IssueDecisionProgress.current at hd
    obtain ⟨e, he1, rfl⟩ := List.mem_map.mp hd
    obtain ⟨he, hf⟩ := List.mem_filter.mp he1
    have hveq : e.consent.version = versionTag s.stateVer := of_decide_eq_true hf
    rcases hopenDec e he hveq with h1 | h6
    · rw [h1]; cases wantClose <;> decide
    · rw [h6]; cases wantClose <;> decide
  have hauth := IssueDecisionProgress.fresh_decision_appends p rRead (currentObs s) s.decisions q 1
    hpub hfull (by have := hroom.2.1; dsimp [rRead]; omega) rfl hvis href (by decide)
    (by have := hroom.2.2.2.2.2.2.1; omega) hprior
  have hsd := IssueDecisionProgress.fresh_effect p rRead (currentObs s) s.decisions q 1
    hpub hfull (by have := hroom.2.1; dsimp [rRead]; omega) rfl hvis href (by decide)
    (by have := hroom.2.2.2.2.2.2.1; omega) hprior
  cases wantClose with
  | false =>
    have hsave : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
    let t : Sys :=
      { s with
        rev := s.rev + 1, record := { rRead with nd := rRead.nd + 1 },
        decisions := s.decisions ++ [IssueDecisionProgress.freshEntry (currentObs s) q] }
    have hstep : Step p author body s t := Step.decideNo rfl hread hauth hsd hsave
    refine ⟨t, .single hstep, ?_, by simp [t], durableReadBack_always p t⟩
    refine ⟨Nat.succ_pos _, hpub, hunc0, hvis, ?_, ?_⟩
    · rintro ⟨e, he, hveq, hst2⟩
      rcases List.mem_append.mp he with he | he
      · rcases hopenDec e he hveq with h1 | h6 <;> omega
      · simp [IssueDecisionProgress.freshEntry, q] at he; subst he; simp at hst2
    · exact ⟨IssueDecisionProgress.freshEntry (currentObs s) q, by simp [t], rfl, rfl⟩
  | true =>
    have hsave1 : saveRev p s.rev := saveRev_of_le (by have := hroom.1; omega)
    have hsave2 : saveRev p (s.rev + 1) := saveRev_of_le (by have := hroom.1; omega)
    let entry := IssueDecisionProgress.freshEntry (currentObs s) q
    let doneEntry : IssueDecisionProgress.Entry := { entry with status := ⟨3, by decide⟩ }
    have hsingle : updateLastDecision p ⟨"closeDone", []⟩ [entry] = some [doneEntry] := by
      have hst : entry.status.val = 2 := rfl
      simp only [updateLastDecision, hst]
      rw [IssueResultDecision.step_closeDone]
      rfl
    have hdone : updateLastDecision p ⟨"closeDone", []⟩ (s.decisions ++ [entry]) =
        some (s.decisions ++ [doneEntry]) :=
      updateLastDecision_append p ⟨"closeDone", []⟩ s.decisions entry doneEntry hsingle
    let t : Sys :=
      { s with
        rev := s.rev + 2, record := { rRead with nd := rRead.nd + 1 },
        decisions := s.decisions ++ [doneEntry], remoteClosed := true, closePending := none,
        providerCloses := s.providerCloses + 1 }
    have hstep : Step p author body s t := Step.decideYesClose rfl hread hauth hsd hsave1 hdone hsave2
    refine ⟨t, .single hstep, ?_, rfl, durableReadBack_always p t⟩
    refine ⟨by dsimp [t]; omega, hpub, hunc0, rfl, rfl, .inl ⟨doneEntry, by simp [t], rfl, rfl⟩⟩

/-- From any clean (initial or definitely rejected) state, authorized commands
reach ANY of the five intended terminal outcomes with durable server read-back. -/
theorem authorized_progress_from_clean {p : Params} {author : Nat} {body : String} {s : Sys}
    (hclean : s.record.st = 0 ∨ s.record.st = 4) (hunc0 : s.record.unc = 0)
    (hopen : s.remoteClosed = false) (hvis : visibleRemoteClosed s = false)
    (hopenDec : decisionOpenOn s.stateVer s.decisions)
    (hroom : HasRoom 4 p s) (goal : Outcome) (ref : String) (href : ref.trimAscii.isEmpty = false) :
    ∃ t, Path (Step p author body) s t ∧
      satisfies goal t ∧
      durableReadBack p t = some (t.rev, t.record, t.decisions) := by
  let rRead : IssueResult.Rq := { s.record with iid := true, cw := s.workVer }
  have hread : step IssueResult.M p (IssueResult.enc s.record)
      ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead) :=
    read_ok hroom.2.2.2.2.2.1 hroom.2.2.2.2.1
  have h1id : 1 ≤ p "maxId" := by have := hroom.2.2.2.2.2.2.1; omega
  have h1n : 1 ≤ p "maxN" := by have := hroom.2.2.2.2.2.2.2; omega
  have hcw : rRead.cw ≤ p "maxId" := hroom.2.2.2.2.1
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
  have hroomPub : HasRoom 2 p sPub := by
    obtain ⟨a, b, c, d, e, f, g, h⟩ := hroom
    refine ⟨by dsimp [sPub]; omega, by dsimp [sPub, rPub, rInt, rRead]; omega, c,
      by dsimp [sPub, rPub]; omega, e, f, g, h⟩
  cases goal with
  | publishedOnly =>
    exact ⟨sPub, .single hstepPub, ⟨by dsimp [sPub]; omega, rfl, rfl, rfl⟩, durableReadBack_always p sPub⟩
  | equivalentOnly =>
    let rEq : IssueResult.Rq :=
      { rRead with
        st := 3, cpos := true, full := true, met := true, nd := 0,
        bod := 1, cid := 1, chk := 1, wk := s.workVer, sound := true }
    have heq : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rEq) := by
      rw [IssueResult.step_equivalent p rRead hcw]
      simp [rRead, rEq, h1id, hunc0, hclean]
    let sEq : Sys := { s with rev := s.rev + 1, record := rEq, postPending := none }
    have hstepEq : Step p author body s sEq := Step.applyEquivalent (cid := 1) hread heq hsave1
    exact ⟨sEq, .single hstepEq, ⟨Nat.succ_pos _, rfl, rfl, hunc0⟩, durableReadBack_always p sEq⟩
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
      durableReadBack_always p sClosed⟩

/-! ## Universal reachable-prefix progress theorem -/

/-- Universal prefix-to-authorized-suffix theorem: for EVERY prefix `s`
reachable from `init` via production transitions (including restarts, CAS
conflicts, evidence changes, definite rejections, reopens, and multi-version
history), and for any fixed decision outcome (`declined`, `authorizedClose`, or
`remoteAlreadyClosed`), either:
1. `s` is blocked on an unobservable `beforePost` cut (`st = 1, postPending = some .beforePost`),
2. `s` is blocked on an unobservable `beforeClose` cut (`closePending = some .beforeClose`),
3. Or there exists a concrete finite path of authorized production commands
   from `s` to a terminal state `t` satisfying `goal`, preserving every prior
   close consent monotonically, with verified durable read-back. -/
theorem reachable_prefix_classified_progress {p : Params} {author : Nat} {body ref : String}
    (href : ref.trimAscii.isEmpty = false) {s : Sys}
    (hreach : Path (Step p author body) init s) (hroom : HasRoom 6 p s)
    (goal : Outcome) (hdecGoal : goal = .declined ∨ goal = .authorizedClose ∨ goal = .remoteAlreadyClosed) :
    (s.record.st = 1 ∧ s.postPending = some .beforePost) ∨
    (s.remoteClosed = false ∧ s.closePending = some .beforeClose ∧ hasUncertainCloseOn s.stateVer s.decisions) ∨
    (∃ t, Path (Step p author body) s t ∧
      satisfies goal t ∧
      durableReadBack p t = some (t.rev, t.record, t.decisions) ∧
      s.decisions.map IssueDecisionProgress.Entry.consent <+: t.decisions.map IssueDecisionProgress.Entry.consent) := by
  have inv := reachable_sys_inv hreach
  -- Helper: finish any published/equivalent state `u` once `u.record.st ∈ {2, 3}`.
  have finishPub : ∀ {u : Sys}, SysInv p u → (u.record.st = 2 ∨ u.record.st = 3) → HasRoom 4 p u →
      (u.remoteClosed = false ∧ u.closePending = some .beforeClose ∧ hasUncertainCloseOn u.stateVer u.decisions) ∨
      ∃ t, Path (Step p author body) u t ∧ satisfies goal t ∧
        durableReadBack p t = some (t.rev, t.record, t.decisions) := by
    intro u invU hpubU hroomU
    obtain ⟨hunc0, _, hfull, hrevPos⟩ := invU.pubFacts hpubU
    cases hrc : u.remoteClosed with
    | false =>
      rcases invU.openDecisions hrc with hdopen | ⟨hbp, huncC⟩
      · right
        have hvis : visibleRemoteClosed u = false := by
          unfold visibleRemoteClosed
          cases u.closePending with
          | none => simp [hrc]
          | some ce => cases ce <;> simp [hrc]
        rcases hdecGoal with rfl | rfl | rfl
        · obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
            (s := u) hpubU hfull hunc0 hvis hdopen
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
            false ref href
          exact ⟨t, ht, hsat, hrb⟩
        · obtain ⟨t, ht, hsat, _, hrb⟩ := decide_from_published_open (p := p) (author := author) (body := body)
            (s := u) hpubU hfull hunc0 hvis hdopen
            ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
              hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
            true ref href
          exact ⟨t, ht, hsat, hrb⟩
        · let uCl := { u with remoteClosed := true, stateVer := u.stateVer + 1, closePending := none }
          exact ⟨uCl, .single (Step.remoteCloseExternal hrc), ⟨hrevPos, hpubU, hunc0, rfl, rfl⟩,
            durableReadBack_always p uCl⟩
      · exact .inl ⟨rfl, hbp, huncC⟩
    | true =>
      right
      rcases invU.closedDecisions hrc with ⟨hacc, huncC⟩ | hvisT
      · -- Unsettled acceptedInvisible close: reveal + inspect settles to authorizedClose, or reopen for declined.
        have hroom1 : HasRoom 1 p u :=
          ⟨by have := hroomU.1; omega, hroomU.2.1, hroomU.2.2.1, hroomU.2.2.2.1,
            hroomU.2.2.2.2.1, hroomU.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.1, hroomU.2.2.2.2.2.2.2⟩
        rcases hdecGoal with rfl | rfl | rfl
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
            false ref href
          exact ⟨t, .cons (Step.remoteReopen hrc) ht, hsat, hrb⟩
        · obtain ⟨t, ht, hsat, _, hrb⟩ := reveal_and_inspect_settles_close hpubU hunc0 hrc hacc huncC hroom1
          exact ⟨t, ht, hsat, hrb⟩
        · obtain ⟨t, ht, hsat, _, hrb⟩ := reveal_and_inspect_settles_close hpubU hunc0 hrc hacc huncC hroom1
          exact ⟨t, ht, ⟨hsat.1, hsat.2.1, hsat.2.2.1, hsat.2.2.2.1, hsat.2.2.2.2.1⟩, hrb⟩
      · rcases hdecGoal with rfl | rfl | rfl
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
            false ref href
          exact ⟨t, .cons (Step.remoteReopen hrc) ht, hsat, hrb⟩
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
        · exact ⟨u, .nil u, ⟨hrevPos, hpubU, hunc0, hrc, hvisT⟩, durableReadBack_always p u⟩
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
          cases s.closePending with
          | none => simp [hrc]
          | some ce => cases ce <;> simp [hrc]
        obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inl hst0) hunc0 hrc hvis hdopen
          ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
            hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          goal ref href
        exact ⟨t, ht, hsat, hrb, (path_preserves_consents_and_rev ht).1⟩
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
      exact ⟨t, hfullPath, hsat, hrb, (path_preserves_consents_and_rev hfullPath).1⟩
  · -- Uncertain publication (`st = 1`).
    obtain ⟨hunc1, _, hpp1⟩ := inv.uncPost hst1
    rcases hpp1 with hbp | ⟨cid, hcid, hbound, haccOrVis⟩
    · exact .inl ⟨hst1, hbp⟩
    · obtain ⟨u, huPath, hust2, _, huUnc0, _, _, huRc, huSv, huWv, huRev, huNd, huNf, _, _, huDec, _, _⟩ :=
        settle_publication hst1 hunc1 haccOrVis hcid hbound
          ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
            hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      have invU := reachable_sys_inv (hreach.append huPath)
      have hroomU : HasRoom 4 p u :=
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
          have hveq0 : e0.consent.version = versionTag s.stateVer := by
            rw [← huSv, ← hveq, hconsEq]
          have hor := hdopenS e0 he0 hveq0
          rw [IssueDecisionProgress.reconcile_status] at hst2
          rcases hor with h1 | h6
          · simp [h1] at hst2
          · simp [h6] at hst2
        · exact .inr (.inl ⟨hopenS, hbpS, huncS⟩)
      · right; right
        have hfullPath := huPath.append htPath
        exact ⟨t, hfullPath, hsat, hrb, (path_preserves_consents_and_rev hfullPath).1⟩
  · -- Published (`st = 2`).
    rcases finishPub inv (.inl hst2)
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      with hblk | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hblk)
    · exact .inr (.inr ⟨t, ht, hsat, hrb, (path_preserves_consents_and_rev ht).1⟩)
  · -- Equivalent (`st = 3`).
    rcases finishPub inv (.inr hst3)
      ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
        hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
      with hblk | ⟨t, ht, hsat, hrb⟩
    · exact .inr (.inl hblk)
    · exact .inr (.inr ⟨t, ht, hsat, hrb, (path_preserves_consents_and_rev ht).1⟩)
  · -- Definitely rejected (`st = 4`).
    have hunc0 := (inv.cleanNoUnc (.inr hst4)).1
    cases hrc : s.remoteClosed with
    | false =>
      rcases inv.openDecisions hrc with hdopen | ⟨hbp, huncC⟩
      · right; right
        have hvis : visibleRemoteClosed s = false := by
          unfold visibleRemoteClosed
          cases s.closePending with
          | none => simp [hrc]
          | some ce => cases ce <;> simp [hrc]
        obtain ⟨t, ht, hsat, hrb⟩ := authorized_progress_from_clean (.inr hst4) hunc0 hrc hvis hdopen
          ⟨by have := hroom.1; omega, hroom.2.1, hroom.2.2.1, hroom.2.2.2.1,
            hroom.2.2.2.2.1, hroom.2.2.2.2.2.1, hroom.2.2.2.2.2.2.1, hroom.2.2.2.2.2.2.2⟩
          goal ref href
        exact ⟨t, ht, hsat, hrb, (path_preserves_consents_and_rev ht).1⟩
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
      exact ⟨t, hfullPath, hsat, hrb, (path_preserves_consents_and_rev hfullPath).1⟩

/-- Joint theorem coupling `WorkflowProgress` (paged group delivery) to the
authorized issue result workflow with separate durable read-back of board
completion (`WorkflowProgress.outcomes` + `IssueWorkAdmission.ready`) and issue
outcome (`durableReadBack` + `satisfies goal`). -/
theorem joint_group_delivery_to_issue_outcome (gs : List WorkflowProgress.Goal)
    (b : WorkflowProgress.Board)
    (prefixPath : WorkflowProgress.Path (WorkflowProgress.Step true) (WorkflowProgress.initial (.deliver :: gs)) b)
    (p : Params) (author : Nat) (body ref : String) (href : ref.trimAscii.isEmpty = false)
    (hp : HasRoom 4 p init) (goal : Outcome) :
    ∃ (b' : WorkflowProgress.Board) (t : Sys),
      WorkflowProgress.Path (WorkflowProgress.Step true) b b' ∧
      WorkflowProgress.outcomes b' = some (.deliver :: gs) ∧
      IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver) (gs.map IssueWorkAdmission.header) = true ∧
      Path (Step p author body) init t ∧
      satisfies goal t ∧
      durableReadBack p t = some (t.rev, t.record, t.decisions) := by
  obtain ⟨b', hbpath, hbout, _⟩ := IssueWorkAdmission.delivery_admits_issue_read gs b prefixPath
  obtain ⟨t, htpath, hsat, hrb⟩ := authorized_progress_from_clean (p := p) (author := author) (body := body)
    (s := init) (.inl rfl) rfl rfl rfl (by intro _ he _; cases he) hp goal ref href
  exact ⟨b', t, hbpath, hbout, by rw [IssueWorkAdmission.anchor_controls_admission]; rfl, htpath, hsat, hrb⟩

def audited : List Lean.Name := [
  ``step_preserves_inv, ``reachable_sys_inv, ``settle_publication,
  ``reveal_and_inspect_settles_close, ``decide_from_published_open, ``authorized_progress_from_clean,
  ``reachable_prefix_classified_progress, ``joint_group_delivery_to_issue_outcome]

end KanderFormal.Proofs.IssueProviderProgress

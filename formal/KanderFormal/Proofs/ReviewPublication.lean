import KanderFormal.Proofs.ReviewPublicationSteps

/-
Single-instance safety theorems for `ReviewPublication`.
Every theorem holds for every member projection of an arbitrary-size publication.
-/
namespace KanderFormal.Proofs.ReviewPublication

open KanderFormal KanderFormal.Machines.ReviewPublication KanderFormal.Proofs.Scalar

/-! ## Unknown / corrupt persisted status isolation -/

/-- When persisted `status` is `other` (3), every event of the machine is refused. -/
theorem other_status_refused_all {p : Params} {x : Rp} {e : Event} (ho : x.status = 3) :
    step M p (enc x) e = none := by
  cases h : step M p (enc x) e with
  | none => rfl
  | some s' =>
    exfalso
    rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
      ⟨dm, mm, rm, ho', gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
      ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
    · rw [step_prepare] at h; simp [ho] at h
    · rw [step_prepareRetry] at h; simp [ho] at h
    · rw [step_confirm] at h; simp [ho] at h
    · rw [step_bindPrepared] at h; simp [ho] at h
    · rw [step_replayPublished] at h; simp [ho] at h
    · rw [step_validateMember] at h; simp [ho] at h
    · rw [step_commit] at h; simp [ho] at h

/-! ## Preparation and repeated-ID idempotency -/

/-- `prepare` succeeds only from `none` with every validity and standing fact holding. -/
theorem prepare_once {p : Params} {x : Rp} (hne : x.status ≠ 0) (v r mv mr ms : Bool) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ = none := by
  rw [step_prepare]; simp [hne]

/-- `prepare` refuses whenever any validity, roster, member, revision, or standing fact fails. -/
theorem prepare_refused {p : Params} {x : Rp} {v r mv mr ms : Bool}
    (h : x.status ≠ 0 ∨ v = false ∨ r = false ∨ mv = false ∨ mr = false ∨ ms = false) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ = none := by
  rw [step_prepare]
  split
  · rename_i hg; obtain ⟨h0, hv, hr, hmv, hmr, hms⟩ := hg
    rcases h with h | h | h | h | h | h <;> simp_all
  · rfl

/-- Repeated `prepare` with matching full `PublicationPrepare` digest replays unchanged
in both `prepared` and `published`. -/
theorem prepareRetry_same_noop {p : Params} {x : Rp} (hx : x.status = 1 ∨ x.status = 2) :
    step M p (enc x) ⟨"prepareRetry", [boolV true]⟩ = some (enc x) := by
  rw [step_prepareRetry]; simp [hx]

/-- Repeated `prepare` with a mismatched full `PublicationPrepare` digest is always refused. -/
theorem prepareRetry_mismatch_refused (p : Params) (x : Rp) :
    step M p (enc x) ⟨"prepareRetry", [boolV false]⟩ = none := by
  rw [step_prepareRetry]; simp

/-- Repeated `prepare` is refused when no publication exists (`none`). -/
theorem prepareRetry_none_refused (p : Params) (x : Rp) (h0 : x.status = 0) (sm : Bool) :
    step M p (enc x) ⟨"prepareRetry", [boolV sm]⟩ = none := by
  rw [step_prepareRetry]; simp [h0]

/-! ## Single-member confirmation -/

/-- An accepted `confirm` requires `prepared`, all seven verification facts (including
full-roster revision and standing freshness), and either no prior approval or an
identical approval, and leaves `approved = true`. -/
theorem confirm_spec {p : Params} {x y : Rp} {s' : State} {dm mm rm ho gm rrm rs sa : Bool}
    (h : step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ = some s')
    (hy : s' = enc y) :
    x.status = 1 ∧ dm = true ∧ mm = true ∧ rm = true ∧ ho = true ∧ gm = true ∧
      rrm = true ∧ rs = true ∧ (x.approved = false ∨ sa = true) ∧ y = { x with approved := true } := by
  rw [step_confirm] at h
  split at h
  · rename_i hg; cases h; have := enc_inj hy; subst this
    obtain ⟨h1, hdm, hmm, hrm, hho, hgm, hrrm, hrs, hsa⟩ := hg
    exact ⟨h1, hdm, hmm, hrm, hho, hgm, hrrm, hrs, hsa, rfl⟩
  · cases h

/-- Replaying the identical confirmation for an already-approved `prepared` member
is accepted when all roster versions and standing executions still match, and
leaves the state unchanged. -/
theorem confirm_replay_noop {p : Params} {x : Rp} (h1 : x.status = 1) (ha : x.approved = true) :
    step M p (enc x)
      ⟨"confirm", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
      some (enc x) := by
  cases x; simp only at h1 ha; subst h1; subst ha
  rw [step_confirm]; simp

/-- A conflicting confirmation (`sameApproval = false`) for an already-approved member is refused. -/
theorem confirm_conflict_refused (p : Params) (x : Rp) (ha : x.approved = true)
    (dm mm rm ho gm rrm rs : Bool) :
    step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV false]⟩ = none := by
  rw [step_confirm]; simp [ha]

/-- `confirm` is refused whenever the publication is not `prepared` or any binding,
confirmer revision/holder/generation, or full-roster revision/standing check fails. -/
theorem confirm_refused_facts {p : Params} {x : Rp} {dm mm rm ho gm rrm rs sa : Bool}
    (h : x.status ≠ 1 ∨ dm = false ∨ mm = false ∨ rm = false ∨ ho = false ∨ gm = false ∨
      rrm = false ∨ rs = false) :
    step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ = none := by
  rw [step_confirm]
  split
  · rename_i hg; obtain ⟨h1, hdm, hmm, hrm, hho, hgm, hrrm, hrs, -⟩ := hg
    rcases h with h | h | h | h | h | h | h | h <;> simp_all
  · rfl

/-! ## Binding, validation, and commit guards -/

/-- `bindPrepared` refuses any mismatch in operation, material digest, or member set. -/
theorem bindPrepared_refused {p : Params} {x : Rp} {om dm mm : Bool}
    (h : x.status ≠ 1 ∨ om = false ∨ dm = false ∨ mm = false) :
    step M p (enc x) ⟨"bindPrepared", [boolV om, boolV dm, boolV mm]⟩ = none := by
  rw [step_bindPrepared]
  split
  · rename_i hg; obtain ⟨h1, hom, hdm, hmm⟩ := hg
    rcases h with h | h | h | h <;> simp_all
  · rfl

/-- `replayPublished` refuses any mismatch in operation or material digest, or non-published status. -/
theorem replayPublished_refused {p : Params} {x : Rp} {om dm : Bool}
    (h : x.status ≠ 2 ∨ om = false ∨ dm = false) :
    step M p (enc x) ⟨"replayPublished", [boolV om, boolV dm]⟩ = none := by
  rw [step_replayPublished]
  split
  · rename_i hg; obtain ⟨h2, hom, hdm⟩ := hg
    rcases h with h | h | h <;> simp_all
  · rfl

/-- `validateMember` requires the member to have an existing confirmation (`approved = true`). -/
theorem validateMember_requires_approved (p : Params) (x : Rp) (hu : x.approved = false)
    (rm st am : Bool) :
    step M p (enc x) ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩ = none := by
  rw [step_validateMember]; simp [hu]

/-- `validateMember` refuses when not `prepared`, not `approved`, or when revision,
standing, or stored approval fields fail to match. -/
theorem validateMember_refused_facts {p : Params} {x : Rp} {rm st am : Bool}
    (h : x.status ≠ 1 ∨ x.approved = false ∨ rm = false ∨ st = false ∨ am = false) :
    step M p (enc x) ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩ = none := by
  rw [step_validateMember]
  split
  · rename_i hg; obtain ⟨h1, ha, hrm, hst, ham⟩ := hg
    rcases h with h | h | h | h | h <;> simp_all
  · rfl

/-- Single-instance `commit` is refused whenever this member projection is not approved. -/
theorem commit_refused_unapproved (p : Params) (x : Rp) (hu : x.approved = false)
    (av sc hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV hr]⟩ = none := by
  rw [step_commit]; simp [hu]

/-- `commit` is refused when not all members passed validation. -/
theorem commit_requires_all_validated (p : Params) (x : Rp) (sc hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV false, boolV sc, boolV hr]⟩ = none := by
  rw [step_commit]; simp

/-- `commit` is refused when a changed claimed card lies outside the confirmed member set. -/
theorem commit_refused_outside_scope (p : Params) (x : Rp) (av hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV false, boolV hr]⟩ = none := by
  rw [step_commit]; simp

/-- `commit` is refused when the marshaled result is absent. -/
theorem commit_refused_no_result (p : Params) (x : Rp) (av sc : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV false]⟩ = none := by
  rw [step_commit]; simp

/-! ## Terminal immutability and status monotonicity -/

/-- Once `published`, no accepted event changes the state: only `prepareRetry` (same
full prepare request) and `replayPublished` (same operation and material digest) are accepted. -/
theorem published_terminal {p : Params} {x y : Rp} {e : Event} {s' : State} (hp : x.status = 2)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    y = x ∧ (e = ⟨"prepareRetry", [boolV true]⟩ ∨ e = ⟨"replayPublished", [boolV true, boolV true]⟩) := by
  rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
    ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
  · rw [step_prepare] at h; simp [hp] at h
  · rw [step_prepareRetry] at h; split at h <;> cases h
    rename_i hg; have := enc_inj hy; subst this; exact ⟨rfl, .inl (by simp [hg.2])⟩
  · rw [step_confirm] at h; simp [hp] at h
  · rw [step_bindPrepared] at h; simp [hp] at h
  · rw [step_replayPublished] at h; split at h <;> cases h
    rename_i hg; have := enc_inj hy; subst this; exact ⟨rfl, .inr (by simp [hg.2.1, hg.2.2])⟩
  · rw [step_validateMember] at h; simp [hp] at h
  · rw [step_commit] at h; simp [hp] at h

/-- Once `published`, `confirm`, `validateMember`, `commit`, `bindPrepared`, and `prepare` are all refused. -/
theorem published_refuses_mutators (p : Params) (x : Rp) (hp : x.status = 2)
    (v r mv mr ms dm mm rm ho gm rrm rs sa om dm' mm' rm' st am av sc hr : Bool) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ = none ∧
      step M p (enc x)
        ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ = none ∧
      step M p (enc x) ⟨"bindPrepared", [boolV om, boolV dm', boolV mm']⟩ = none ∧
      step M p (enc x) ⟨"validateMember", [boolV rm', boolV st, boolV am]⟩ = none ∧
      step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV hr]⟩ = none := by
  refine ⟨?_, ?_, ?_, ?_, ?_⟩
  · rw [step_prepare]; simp [hp]
  · rw [step_confirm]; simp [hp]
  · rw [step_bindPrepared]; simp [hp]
  · rw [step_validateMember]; simp [hp]
  · rw [step_commit]; simp [hp]

/-- Status advances monotonically along `none (0) ≤ prepared (1) ≤ published (2)`. -/
theorem status_monotone {p : Params} {x y : Rp} {e : Event} {s' : State}
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    x.status ≤ y.status ∧ y.status ≤ 2 := by
  rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
    ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
  · rw [step_prepare] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; simp [hg.1]
  · rw [step_prepareRetry] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; omega
  · rw [step_confirm] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; simp [hg.1]
  · rw [step_bindPrepared] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; omega
  · rw [step_replayPublished] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; omega
  · rw [step_validateMember] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; omega
  · rw [step_commit] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; simp [hg.1]

/-! ## Safety invariant and certificate -/

/-- Safety properties of one member projection:
  - `none` is unapproved;
  - `published` implies `approved = true`;
  - no reachable state ever has `status = other` (3). -/
structure Props (x : Rp) : Prop where
  noneUnapproved : x.status = 0 → x.approved = false
  publishedApproved : x.status = 2 → x.approved = true
  notOther : x.status ≠ 3

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ?_⟩
  intro x hx
  have : x = ⟨0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  exact ⟨fun _ => rfl, by simp, by decide⟩

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hst⟩ := shape hc
  obtain ⟨P1, P2, P3⟩ := hp x rfl
  intro y hy
  rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
    ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
  · rw [step_prepare] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨by simp, by simp, by decide⟩
  · rw [step_prepareRetry] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3⟩
  · rw [step_confirm] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    exact ⟨by simp [hg.1], by simp [hg.1], by simp [hg.1]⟩
  · rw [step_bindPrepared] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3⟩
  · rw [step_replayPublished] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3⟩
  · rw [step_validateMember] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3⟩
  · rw [step_commit] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    exact ⟨by simp, fun _ => hg.2.1, by simp⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_published_approved {p : Params} {x : Rp} (hr : Reachable M p (enc x))
    (hp : x.status = 2) : x.approved = true :=
  ((reachable_inv hr).2 x rfl).publishedApproved hp

theorem reachable_not_other {p : Params} {x : Rp} (hr : Reachable M p (enc x)) : x.status ≠ 3 :=
  ((reachable_inv hr).2 x rfl).notOther

def audited : List Lean.Name := [
  ``wellTyped,
  ``other_status_refused_all,
  ``prepare_once,
  ``prepare_refused,
  ``prepareRetry_same_noop,
  ``prepareRetry_mismatch_refused,
  ``prepareRetry_none_refused,
  ``confirm_spec,
  ``confirm_replay_noop,
  ``confirm_conflict_refused,
  ``confirm_refused_facts,
  ``bindPrepared_refused,
  ``replayPublished_refused,
  ``validateMember_requires_approved,
  ``validateMember_refused_facts,
  ``commit_refused_unapproved,
  ``commit_requires_all_validated,
  ``commit_refused_outside_scope,
  ``commit_refused_no_result,
  ``published_terminal,
  ``published_refuses_mutators,
  ``status_monotone,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``reachable_published_approved,
  ``reachable_not_other
]

end KanderFormal.Proofs.ReviewPublication

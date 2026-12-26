import KanderFormal.Proofs.ReviewPublicationSteps

namespace KanderFormal.Proofs.ReviewPublication

open KanderFormal KanderFormal.Machines.ReviewPublication KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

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

theorem prepare_once {p : Params} {x : Rp} (hne : x.status ≠ 0) (v r mv mr ms : Bool) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ = none := by
  rw [step_prepare]; simp [hne]

theorem prepare_refused {p : Params} {x : Rp} {v r mv mr ms : Bool}
    (h : x.status ≠ 0 ∨ v = false ∨ r = false ∨ mv = false ∨ mr = false ∨ ms = false) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ = none := by
  rw [step_prepare]; apply ite_none; intro ⟨h0, hv, hr, hmv, hmr, hms⟩
  rcases h with h | h | h | h | h | h <;> simp_all

theorem prepareRetry_same_noop {p : Params} {x : Rp} (hx : x.status = 1 ∨ x.status = 2) :
    step M p (enc x) ⟨"prepareRetry", [boolV true]⟩ = some (enc x) := by
  rw [step_prepareRetry]; simp [hx]

theorem prepareRetry_mismatch_refused (p : Params) (x : Rp) :
    step M p (enc x) ⟨"prepareRetry", [boolV false]⟩ = none := by
  rw [step_prepareRetry]; simp

theorem prepareRetry_none_refused (p : Params) (x : Rp) (h0 : x.status = 0) (sm : Bool) :
    step M p (enc x) ⟨"prepareRetry", [boolV sm]⟩ = none := by
  rw [step_prepareRetry]; simp [h0]

theorem confirm_spec {p : Params} {x y : Rp} {s' : State} {dm mm rm ho gm rrm rs sa : Bool}
    (h : step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ = some s')
    (hy : s' = enc y) :
    x.status = 1 ∧ dm = true ∧ mm = true ∧ rm = true ∧ ho = true ∧ gm = true ∧
      rrm = true ∧ rs = true ∧ (x.approved = false ∨ sa = true) ∧ y = { x with approved := true } := by
  subst hy; unpack_step step_confirm at h with hg
  obtain ⟨h1, hdm, hmm, hrm, hho, hgm, hrrm, hrs, hsa⟩ := hg
  exact ⟨h1, hdm, hmm, hrm, hho, hgm, hrrm, hrs, hsa, rfl⟩

theorem confirm_replay_noop {p : Params} {x : Rp} (h1 : x.status = 1) (ha : x.approved = true) :
    step M p (enc x)
      ⟨"confirm", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
      some (enc x) := by
  cases x; simp only at h1 ha; subst h1; subst ha; rw [step_confirm]; simp

theorem confirm_conflict_refused (p : Params) (x : Rp) (ha : x.approved = true)
    (dm mm rm ho gm rrm rs : Bool) :
    step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV false]⟩ = none := by
  rw [step_confirm]; simp [ha]

theorem confirm_refused_facts {p : Params} {x : Rp} {dm mm rm ho gm rrm rs sa : Bool}
    (h : x.status ≠ 1 ∨ dm = false ∨ mm = false ∨ rm = false ∨ ho = false ∨ gm = false ∨
      rrm = false ∨ rs = false) :
    step M p (enc x)
      ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ = none := by
  rw [step_confirm]; apply ite_none; intro ⟨h1, hdm, hmm, hrm, hho, hgm, hrrm, hrs, _⟩
  rcases h with h | h | h | h | h | h | h | h <;> simp_all

theorem bindPrepared_refused {p : Params} {x : Rp} {om dm mm : Bool}
    (h : x.status ≠ 1 ∨ om = false ∨ dm = false ∨ mm = false) :
    step M p (enc x) ⟨"bindPrepared", [boolV om, boolV dm, boolV mm]⟩ = none := by
  rw [step_bindPrepared]; apply ite_none; intro ⟨h1, hom, hdm, hmm⟩
  rcases h with h | h | h | h <;> simp_all

theorem replayPublished_refused {p : Params} {x : Rp} {om dm : Bool}
    (h : x.status ≠ 2 ∨ om = false ∨ dm = false) :
    step M p (enc x) ⟨"replayPublished", [boolV om, boolV dm]⟩ = none := by
  rw [step_replayPublished]; apply ite_none; intro ⟨h2, hom, hdm⟩
  rcases h with h | h | h <;> simp_all

theorem validateMember_requires_approved (p : Params) (x : Rp) (hu : x.approved = false)
    (rm st am : Bool) :
    step M p (enc x) ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩ = none := by
  rw [step_validateMember]; simp [hu]

theorem validateMember_refused_facts {p : Params} {x : Rp} {rm st am : Bool}
    (h : x.status ≠ 1 ∨ x.approved = false ∨ rm = false ∨ st = false ∨ am = false) :
    step M p (enc x) ⟨"validateMember", [boolV rm, boolV st, boolV am]⟩ = none := by
  rw [step_validateMember]; apply ite_none; intro ⟨h1, ha, hrm, hst, ham⟩
  rcases h with h | h | h | h | h <;> simp_all

theorem commit_refused_unapproved (p : Params) (x : Rp) (hu : x.approved = false)
    (av sc hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV hr]⟩ = none := by
  rw [step_commit]; simp [hu]

theorem commit_requires_all_validated (p : Params) (x : Rp) (sc hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV false, boolV sc, boolV hr]⟩ = none := by
  rw [step_commit]; simp

theorem commit_refused_outside_scope (p : Params) (x : Rp) (av hr : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV false, boolV hr]⟩ = none := by
  rw [step_commit]; simp

theorem commit_refused_no_result (p : Params) (x : Rp) (av sc : Bool) :
    step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV false]⟩ = none := by
  rw [step_commit]; simp

theorem published_terminal {p : Params} {x y : Rp} {e : Event} {s' : State} (hp : x.status = 2)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    y = x ∧ (e = ⟨"prepareRetry", [boolV true]⟩ ∨ e = ⟨"replayPublished", [boolV true, boolV true]⟩) := by
  subst hy
  rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
    ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
  · rw [step_prepare] at h; simp [hp] at h
  · unpack_step step_prepareRetry at h with hg; exact ⟨rfl, .inl (by simp [hg.2])⟩
  · rw [step_confirm] at h; simp [hp] at h
  · rw [step_bindPrepared] at h; simp [hp] at h
  · unpack_step step_replayPublished at h with hg; exact ⟨rfl, .inr (by simp [hg.2.1, hg.2.2])⟩
  · rw [step_validateMember] at h; simp [hp] at h
  · rw [step_commit] at h; simp [hp] at h

theorem published_refuses_mutators (p : Params) (x : Rp) (hp : x.status = 2)
    (v r mv mr ms dm mm rm ho gm rrm rs sa om dm' mm' rm' st am av sc hr : Bool) :
    step M p (enc x) ⟨"prepare", [boolV v, boolV r, boolV mv, boolV mr, boolV ms]⟩ = none ∧
      step M p (enc x)
        ⟨"confirm", [boolV dm, boolV mm, boolV rm, boolV ho, boolV gm, boolV rrm, boolV rs, boolV sa]⟩ = none ∧
      step M p (enc x) ⟨"bindPrepared", [boolV om, boolV dm', boolV mm']⟩ = none ∧
      step M p (enc x) ⟨"validateMember", [boolV rm', boolV st, boolV am]⟩ = none ∧
      step M p (enc x) ⟨"commit", [boolV av, boolV sc, boolV hr]⟩ = none :=
  ⟨by rw [step_prepare]; simp [hp], by rw [step_confirm]; simp [hp],
   by rw [step_bindPrepared]; simp [hp], by rw [step_validateMember]; simp [hp],
   by rw [step_commit]; simp [hp]⟩

theorem status_monotone {p : Params} {x y : Rp} {e : Event} {s' : State}
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    x.status ≤ y.status ∧ y.status ≤ 2 := by
  subst hy
  rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
    ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
  · unpack_step step_prepare at h with hg; simp [hg.1]
  · unpack_step step_prepareRetry at h with hg; omega
  · unpack_step step_confirm at h with hg; simp [hg.1]
  · unpack_step step_bindPrepared at h with hg; omega
  · unpack_step step_replayPublished at h with hg; omega
  · unpack_step step_validateMember at h with hg; omega
  · unpack_step step_commit at h with hg; simp [hg.1]

structure Props (x : Rp) : Prop where
  noneUnapproved : x.status = 0 → x.approved = false
  publishedApproved : x.status = 2 → x.approved = true
  notOther : x.status ≠ 3

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hst⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨v, r, mv, mr, ms, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨dm, mm, rm, ho, gm, rrm, rs, sa, rfl⟩ | ⟨om, dm, mm, rfl⟩ | ⟨om, dm, rfl⟩ |
    ⟨rm, st, am, rfl⟩ | ⟨av, sc, hr, rfl⟩
  · unpack_step step_prepare at h; props_close
  · unpack_step step_prepareRetry at h; exact P
  · unpack_step step_confirm at h with hg; exact ⟨by simp [hg.1], by simp [hg.1], by simp [hg.1]⟩
  · unpack_step step_bindPrepared at h; exact P
  · unpack_step step_replayPublished at h; exact P
  · unpack_step step_validateMember at h; exact P
  · unpack_step step_commit at h with hg; exact ⟨by simp, fun _ => hg.2.1, by simp⟩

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

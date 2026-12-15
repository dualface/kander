import KanderFormal.Proofs.ReviewRunCases

namespace KanderFormal.Proofs.ReviewRun

open KanderFormal KanderFormal.Machines.ReviewRun KanderFormal.Proofs.Scalar

private theorem ite_some' {c : Prop} [Decidable c] {a b : State}
    (h : (if c then some a else none) = some b) : c ∧ a = b := by
  split at h
  · exact ⟨‹_›, Option.some.inj h⟩
  · cases h

private theorem ite_none' {c : Prop} [Decidable c] {v : State} (h : ¬c) : (if c then some v else none) = none := by
  simp [h]

local macro "rn_unpack" lem:term " at " h:ident : tactic =>
  `(tactic| (rw [$lem:term] at $h:ident; obtain ⟨_, _eq⟩ := ite_some' $h:term; try clear $h:ident; have $h:ident := enc_inj _eq.symm; clear _eq; try subst $h:ident))

local macro "rn_unpack_with" lem:term " at " h:ident " with " g:ident : tactic =>
  `(tactic| (rw [$lem:term] at $h:ident; obtain ⟨$g:ident, _eq⟩ := ite_some' $h:term; try clear $h:ident; have $h:ident := enc_inj _eq.symm; clear _eq; try subst $h:ident))

local macro "rn_props" : tactic =>
  `(tactic| (constructor <;> simp_all <;> omega))

theorem create_refused {p : Params} {z : Rn} {i c b r : Bool}
    (h : z.phase ≠ 0 ∨ i = false ∨ c = false ∨ b = false ∨ r = false) :
    step M p (enc z) ⟨"create", [boolV i, boolV c, boolV b, boolV r]⟩ = none := by
  rw [step_create]; apply ite_none'; intro ⟨h0, hi, hc, hb, hr⟩
  rcases h with h | h | h | h | h <;> simp_all

theorem store_only_prepared (p : Params) (z : Rn) (hn : z.phase ≠ 1) (sm : Bool) :
    step M p (enc z) ⟨"storePrompt", [boolV sm]⟩ = none ∧
      step M p (enc z) ⟨"storeContract", [boolV sm]⟩ = none ∧
      step M p (enc z) ⟨"storeEvidence", [boolV sm]⟩ = none :=
  ⟨by rw [step_storePrompt]; simp [hn], by rw [step_storeContract]; simp [hn],
   by rw [step_storeEvidence]; simp [hn]⟩

theorem update_refused_finalized (p : Params) (x : Rn) (hf : x.phase = 6) (tp tl te : Nat) (ez si : Bool) :
    step M p (enc x) ⟨"update", [enumV tp, enumV tl, enumV te, boolV ez, boolV si]⟩ = none := by
  rw [step_update]; simp [hf]

theorem update_refused_finalized_target (p : Params) (x : Rn) (tl te : Nat) (ez si : Bool) :
    step M p (enc x) ⟨"update", [enumV 6, enumV tl, enumV te, boolV ez, boolV si]⟩ = none := by
  rw [step_update]; simp

theorem update_refused_invalid_phase {p : Params} {x : Rn} {tp tl te : Nat} {ez si : Bool}
    (h : tp = 0 ∨ tp = 6 ∨ tp = 7) :
    step M p (enc x) ⟨"update", [enumV tp, enumV tl, enumV te, boolV ez, boolV si]⟩ = none := by
  rw [step_update]; rcases h with rfl | rfl | rfl <;> simp

theorem finalize_refused_finalized (p : Params) (x : Rn) (hf : x.phase = 6) (l e : Nat)
    (ez ro rs inv cm si : Bool) :
    step M p (enc x) ⟨"finalize", [enumV l, enumV e, boolV ez, boolV ro, boolV rs, boolV inv, boolV cm, boolV si]⟩ =
      none := by
  rw [step_finalize]; simp [hf]

theorem finalized_frozen {p : Params} {x y : Rn} {e : Event} {s' : State} (hf : x.phase = 6)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    y.phase = 6 ∧ y.launch = x.launch ∧ y.exec = x.exec ∧ y.exitZero = x.exitZero ∧ y.prompt = x.prompt ∧
      y.contract = x.contract ∧ y.evidence = x.evidence ∧ y.originals = x.originals := by
  subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rw [create_refused (.inl (by omega))] at h; cases h
  · rn_unpack_with step_retry at h with hg; simp [hf]
  · rw [update_refused_finalized p x hf] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.2] at h; cases h
  · rw [finalize_refused_finalized p x hf] at h; cases h
  · rn_unpack_with step_stage at h with hg; simp [hf]
  · rn_unpack_with step_skip at h with hg; simp [hf]
  · rn_unpack_with step_verify at h with hg; simp [hf]
  · rn_unpack_with step_passSkipped at h with hg; simp [hf]
  · rn_unpack_with step_abandon at h with hg; simp [hf]

def runSeq (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runSeq p s' es

def t : Val := boolV true
def x : Val := boolV false

def launching : Event := ⟨"update", [enumV 2, enumV 1, enumV 0, t, t]⟩
def running : Event := ⟨"update", [enumV 3, enumV 2, enumV 0, t, t]⟩
def prepared : Event := ⟨"create", [t, t, t, t]⟩

def finalizing (l e : Nat) (zero reason : Bool) : Event :=
  ⟨"finalize", [enumV l, enumV e, boolV zero, boolV zero, boolV reason, x, t, t]⟩

def archiveSequences : List (List Event) := [
  [prepared, launching, running, finalizing 2 1 true false],
  [prepared, launching, running, finalizing 2 3 false true],
  [prepared, launching, finalizing 0 2 false true],
  [prepared, finalizing 0 2 false true],
  [prepared, finalizing 0 4 false true],
  [prepared, launching, finalizing 1 4 false true],
  [prepared, launching, running, finalizing 2 4 false true],
  [prepared, launching, running, ⟨"finalize", [enumV 2, enumV 1, t, t, x, t, t, t]⟩]
]

theorem archive_sequences_accepted (p : Params) :
    ∀ seq ∈ archiveSequences, (runSeq p (initial M p) seq).isSome = true := by
  intro seq hseq
  simp only [archiveSequences, List.mem_cons, List.not_mem_nil, or_false] at hseq
  rcases hseq with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;> rfl

theorem finalize_ok {p : Params} {z y : Rn} {s' : State} {l e : Nat} {ez ro rs inv cm si : Bool}
    (h : step M p (enc z) ⟨"finalize", [enumV l, enumV e, boolV ez, boolV ro, boolV rs, boolV inv, boolV cm, boolV si]⟩ =
      some s') (hy : s' = enc y) (hok : y.exec = 1) :
    y.launch = 2 ∧ y.exitZero = true ∧ ro = true := by
  subst hy
  rn_unpack_with step_finalize at h with hg
  obtain ⟨-, -, -, -, -, hok1, -, -⟩ := hg
  simp only [finalized] at hok ⊢
  by_cases hv : e = 1 ∧ inv = true
  · simp [hv] at hok
  · simp [hv] at hok; subst hok; simp_all

theorem artifacts_only_prepared {p : Params} {z y : Rn} {e : Event} {s' : State}
    (h : step M p (enc z) e = some s') (hy : s' = enc y)
    (hc : y.prompt ≠ z.prompt ∨ y.contract ≠ z.contract ∨ y.evidence ≠ z.evidence) : z.phase = 1 := by
  subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rn_unpack_with step_create at h with hg; simp at hc
  · rn_unpack_with step_retry at h with hg; simp at hc
  · rn_unpack_with step_update at h with hg; simp at hc
  · rn_unpack_with step_storePrompt at h with hg; exact hg.1
  · rn_unpack_with step_storeContract at h with hg; exact hg.1
  · rn_unpack_with step_storeEvidence at h with hg; exact hg.1
  · rn_unpack_with step_finalize at h with hg; simp [finalized] at hc
  · rn_unpack_with step_stage at h with hg; simp at hc
  · rn_unpack_with step_skip at h with hg; simp at hc
  · rn_unpack_with step_verify at h with hg; simp at hc
  · rn_unpack_with step_passSkipped at h with hg; simp at hc
  · rn_unpack_with step_abandon at h with hg; simp at hc

theorem originals_only_finalize {p : Params} {z y : Rn} {e : Event} {s' : State}
    (h : step M p (enc z) e = some s') (hy : s' = enc y)
    (hc : y.originals ≠ z.originals) :
    ∃ l ex ez ro rs inv cm si,
      e = ⟨"finalize", [enumV l, enumV ex, boolV ez, boolV ro, boolV rs, boolV inv, boolV cm, boolV si]⟩ ∧
        z.originals = false ∧ y.originals = true ∧ z.phase ≠ 6 := by
  subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rn_unpack_with step_create at h with hg; simp at hc
  · rn_unpack_with step_retry at h with hg; simp at hc
  · rn_unpack_with step_update at h with hg; simp at hc
  · rn_unpack_with step_storePrompt at h with hg; simp at hc
  · rn_unpack_with step_storeContract at h with hg; simp at hc
  · rn_unpack_with step_storeEvidence at h with hg; simp at hc
  · rn_unpack_with step_finalize at h with hg
    refine ⟨l, ex, ez, ro, rs, inv, cm, si, rfl, ?_, rfl, hg.2.2.2.1⟩
    cases hz : z.originals; rfl; simp [finalized, hz] at hc
  · rn_unpack_with step_stage at h with hg; simp at hc
  · rn_unpack_with step_skip at h with hg; simp at hc
  · rn_unpack_with step_verify at h with hg; simp at hc
  · rn_unpack_with step_passSkipped at h with hg; simp at hc
  · rn_unpack_with step_abandon at h with hg; simp at hc

theorem retry_spec {p : Params} {z : Rn} {s' : State} {i c sa b r : Bool}
    (h : step M p (enc z) ⟨"retry", [boolV i, boolV c, boolV sa, boolV b, boolV r]⟩ = some s') :
    s' = enc z ∧ z.phase ≠ 0 ∧ i = true ∧ c = true ∧ sa = true ∧ b = true ∧ r = true ∧ z.abandoned = false := by
  rw [step_retry] at h
  split at h
  · cases h; exact ⟨rfl, ‹_›⟩
  · cases h

theorem retry_refused {p : Params} {z : Rn} {i c sa b r : Bool}
    (h : z.phase = 0 ∨ i = false ∨ c = false ∨ sa = false ∨ b = false ∨ r = false) :
    step M p (enc z) ⟨"retry", [boolV i, boolV c, boolV sa, boolV b, boolV r]⟩ = none := by
  rw [step_retry]; apply ite_none'; intro ⟨h0, hi, hc, hs, hb, hr, _⟩
  rcases h with h | h | h | h | h | h <;> simp_all

theorem stage_spec {p : Params} {z y : Rn} {s' : State} {si g ex m ig : Bool}
    (h : step M p (enc z) ⟨"stage", [boolV si, boolV g, boolV ex, boolV m, boolV ig]⟩ = some s')
    (hy : s' = enc y) :
    z.published = false ∧ z.skipped = false ∧ ex = false ∧ z.phase = 6 ∧ y = { z with published := true } := by
  subst hy; rn_unpack_with step_stage at h with hg
  obtain ⟨h6, -, -, hs, hp, hx, -, -, -⟩ := hg; exact ⟨hp, hs, hx, h6, rfl⟩

theorem skip_spec {p : Params} {z y : Rn} {s' : State} {si g ex : Bool}
    (h : step M p (enc z) ⟨"skip", [boolV si, boolV g, boolV ex]⟩ = some s') (hy : s' = enc y) :
    z.published = false ∧ z.skipped = false ∧ ex = true ∧ z.phase = 6 ∧
      y = { z with published := true, skipped := true } := by
  subst hy; rn_unpack_with step_skip at h with hg
  obtain ⟨h6, -, -, hs, hp, hx, -⟩ := hg; exact ⟨hp, hs, hx, h6, rfl⟩

theorem publish_once (p : Params) (z : Rn) (hp : z.published = true) (si g ex m ig : Bool) :
    step M p (enc z) ⟨"stage", [boolV si, boolV g, boolV ex, boolV m, boolV ig]⟩ = none ∧
      step M p (enc z) ⟨"skip", [boolV si, boolV g, boolV ex]⟩ = none :=
  ⟨by rw [step_stage]; simp [hp], by rw [step_skip]; simp [hp]⟩

theorem publish_needs_finalized (p : Params) (z : Rn) (hn : z.phase ≠ 6) (si g ex m ig ig' v : Bool) :
    step M p (enc z) ⟨"stage", [boolV si, boolV g, boolV ex, boolV m, boolV ig]⟩ = none ∧
      step M p (enc z) ⟨"skip", [boolV si, boolV g, boolV ex]⟩ = none ∧
      step M p (enc z) ⟨"verify", [boolV si, boolV g, boolV ig', boolV v]⟩ = none ∧
      step M p (enc z) ⟨"passSkipped", [boolV si, boolV g]⟩ = none :=
  ⟨by rw [step_stage]; simp [hn], by rw [step_skip]; simp [hn],
   by rw [step_verify]; simp [hn], by rw [step_passSkipped]; simp [hn]⟩

theorem input_conflict_refused (p : Params) (z : Rn) (g ex m ig ig' v : Bool) :
    step M p (enc z) ⟨"stage", [boolV false, boolV g, boolV ex, boolV m, boolV ig]⟩ = none ∧
      step M p (enc z) ⟨"skip", [boolV false, boolV g, boolV ex]⟩ = none ∧
      step M p (enc z) ⟨"verify", [boolV false, boolV g, boolV ig', boolV v]⟩ = none ∧
      step M p (enc z) ⟨"passSkipped", [boolV false, boolV g]⟩ = none ∧
      (∀ tp tl te ez, step M p (enc z) ⟨"update", [enumV tp, enumV tl, enumV te, boolV ez, boolV false]⟩ = none) ∧
      (∀ l e ez ro rs inv cm, step M p (enc z)
        ⟨"finalize", [enumV l, enumV e, boolV ez, boolV ro, boolV rs, boolV inv, boolV cm, boolV false]⟩ = none) :=
  ⟨by rw [step_stage]; simp, by rw [step_skip]; simp, by rw [step_verify]; simp,
   by rw [step_passSkipped]; simp, fun _ _ _ _ => by rw [step_update]; simp,
   fun _ _ _ _ _ _ _ => by rw [step_finalize]; simp⟩

structure Props (z : Rn) : Prop where
  fresh : z.phase = 0 → z = ⟨0, 0, 0, false, false, false, false, false, false, false, false⟩
  skippedPub : z.skipped = true → z.published = true
  pubFinal : z.published = true → z.phase = 6
  finalIffOrig : z.phase = 6 ↔ z.originals = true
  okFacts : z.originals = true → z.exec = 1 → z.launch = 2 ∧ z.exitZero = true
  abandonedSkipped : z.abandoned = true → z.skipped = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ z, s = enc z → Props z

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun z hz => ?_⟩
  have : z = ⟨0, 0, 0, false, false, false, false, false, false, false, false⟩ := enc_inj (hz.symm.trans rfl)
  subst this
  rn_props

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨z, rfl, hph, hl, hex⟩ := shape hc
  have P := hp z rfl
  have ⟨P1, P2, P3, P4, P5, P6⟩ := P
  intro y hy; subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rn_unpack_with step_create at h with hg; have := P1 hg.1; subst this; rn_props
  · rn_unpack_with step_retry at h with hg; exact P
  · rn_unpack_with step_update at h with hg; rn_props
  · rn_unpack_with step_storePrompt at h with hg; rn_props
  · rn_unpack_with step_storeContract at h with hg; rn_props
  · rn_unpack_with step_storeEvidence at h with hg; rn_props
  · rn_unpack_with step_finalize at h with hg
    by_cases hv : ex = 1 ∧ inv = true <;> by_cases hx : ex = 1 <;> (constructor <;> simp_all [finalized] <;> omega)
  · rn_unpack_with step_stage at h with hg; rn_props
  · rn_unpack_with step_skip at h with hg; rn_props
  · rn_unpack_with step_verify at h with hg; exact P
  · rn_unpack_with step_passSkipped at h with hg; exact P
  · rn_unpack_with step_abandon at h with hg; rn_props

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_finalized_iff_originals {p : Params} {z : Rn} (hr : Reachable M p (enc z)) :
    z.phase = 6 ↔ z.originals = true :=
  ((reachable_inv hr).2 z rfl).finalIffOrig

theorem reachable_published_finalized {p : Params} {z : Rn} (hr : Reachable M p (enc z)) :
    (z.published = true → z.phase = 6) ∧ (z.skipped = true → z.published = true) :=
  ⟨((reachable_inv hr).2 z rfl).pubFinal, ((reachable_inv hr).2 z rfl).skippedPub⟩

theorem reachable_ok_facts {p : Params} {z : Rn} (hr : Reachable M p (enc z)) (ho : z.originals = true)
    (he : z.exec = 1) : z.launch = 2 ∧ z.exitZero = true :=
  ((reachable_inv hr).2 z rfl).okFacts ho he

theorem reachable_abandoned_settled {p : Params} {z : Rn} (hr : Reachable M p (enc z))
    (ha : z.abandoned = true) : z.skipped = true ∧ z.published = true ∧ z.phase = 6 := by
  have hi := (reachable_inv hr).2 z rfl
  have hs := hi.abandonedSkipped ha
  have hp := hi.skippedPub hs
  exact ⟨hs, hp, hi.pubFinal hp⟩

theorem published_frozen {p : Params} {z y : Rn} {e : Event} {s' : State} (hr : Reachable M p (enc z))
    (hp : z.published = true) (hs : z.skipped = false) (h : step M p (enc z) e = some s') (hy : s' = enc y) :
    y = z := by
  have hf : z.phase = 6 := ((reachable_inv hr).2 z rfl).pubFinal hp
  subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rw [create_refused (.inl (by omega))] at h; cases h
  · rn_unpack_with step_retry at h with hg; rfl
  · rw [update_refused_finalized p z hf] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.2] at h; cases h
  · rw [finalize_refused_finalized p z hf] at h; cases h
  · rw [step_stage] at h; simp [hp] at h
  · rw [step_skip] at h; simp [hp] at h
  · rn_unpack_with step_verify at h with hg; rfl
  · rn_unpack_with step_passSkipped at h with hg; rfl
  · rw [step_abandon] at h; simp [hp, hs] at h

theorem skipped_only_abandon {p : Params} {z y : Rn} {e : Event} {s' : State} (hr : Reachable M p (enc z))
    (hs : z.skipped = true) (h : step M p (enc z) e = some s') (hy : s' = enc y) :
    y = z ∨ (y = { z with abandoned := true } ∧
      ∃ si g d lv nc bo ns : Bool,
        e = ⟨"abandon", [boolV si, boolV g, boolV d, boolV lv, boolV nc, boolV bo, boolV ns]⟩) := by
  have hi := (reachable_inv hr).2 z rfl
  have hp := hi.skippedPub hs
  have hf : z.phase = 6 := hi.pubFinal hp
  subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rw [create_refused (.inl (by omega))] at h; cases h
  · rn_unpack_with step_retry at h with hg; exact .inl rfl
  · rw [update_refused_finalized p z hf] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.2] at h; cases h
  · rw [finalize_refused_finalized p z hf] at h; cases h
  · rw [step_stage] at h; simp [hp] at h
  · rw [step_skip] at h; simp [hp] at h
  · rw [step_verify] at h; simp [hs] at h
  · rn_unpack_with step_passSkipped at h with hg; exact .inl rfl
  · rn_unpack_with step_abandon at h with hg; exact .inr ⟨by simp [hp, hs], si, g, d, lv, nc, bo, ns, rfl⟩

theorem abandoned_frozen {p : Params} {z y : Rn} {e : Event} {s' : State} (hr : Reachable M p (enc z))
    (ha : z.abandoned = true) (h : step M p (enc z) e = some s') (hy : s' = enc y) : y = z := by
  obtain ⟨hs, hp, hf⟩ := reachable_abandoned_settled hr ha
  subst hy
  rcases accepted_cases h with ⟨i, c, b, r, rfl⟩ | ⟨i, c, sa, b, r, rfl⟩ | ⟨tp, tl, te, ez, si, rfl⟩ | ⟨sm, rfl⟩ |
    ⟨sm, rfl⟩ | ⟨sm, rfl⟩ | ⟨l, ex, ez, ro, rs, inv, cm, si, rfl⟩ | ⟨si, g, ex, m, ig, rfl⟩ | ⟨si, g, ex, rfl⟩ |
    ⟨si, g, ig, v, rfl⟩ | ⟨si, g, rfl⟩ | ⟨si, g, d, lv, nc, bo, ns, rfl⟩
  · rw [create_refused (.inl (by omega))] at h; cases h
  · rw [step_retry] at h; simp [ha] at h
  · rw [update_refused_finalized p z hf] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.1] at h; cases h
  · rw [(store_only_prepared p _ (by omega) sm).2.2] at h; cases h
  · rw [finalize_refused_finalized p z hf] at h; cases h
  · rw [step_stage] at h; simp [ha] at h
  · rw [step_skip] at h; simp [ha] at h
  · rw [step_verify] at h; simp [ha] at h
  · rw [step_passSkipped] at h; simp [ha] at h
  · rw [step_abandon] at h; simp [ha] at h

theorem abandon_spec {p : Params} {z y : Rn} {s' : State} {si g d lv nc bo ns : Bool}
    (h : step M p (enc z) ⟨"abandon", [boolV si, boolV g, boolV d, boolV lv, boolV nc, boolV bo, boolV ns]⟩ =
      some s') (hy : s' = enc y) :
    z.phase = 6 ∧ (z.published = false ∨ z.skipped = true) ∧ z.abandoned = false ∧ si = true ∧ g = true ∧
      d = true ∧ lv = true ∧ nc = true ∧ bo = true ∧ ns = true ∧
      y = { z with published := true, skipped := true, abandoned := true } := by
  subst hy; rn_unpack_with step_abandon at h with hg
  obtain ⟨h6, hc, ha, hsi, hg, hd, hlv, hnc, hbo, hns⟩ := hg
  exact ⟨h6, hc, ha, hsi, hg, hd, hlv, hnc, hbo, hns, rfl⟩

theorem abandon_refused {p : Params} {z : Rn} {si g d lv nc bo ns : Bool}
    (h : z.phase ≠ 6 ∨ (z.published = true ∧ z.skipped = false) ∨ z.abandoned = true ∨ si = false ∨ g = false ∨
      d = false ∨ lv = false ∨ nc = false ∨ bo = false ∨ ns = false) :
    step M p (enc z) ⟨"abandon", [boolV si, boolV g, boolV d, boolV lv, boolV nc, boolV bo, boolV ns]⟩ = none := by
  rw [step_abandon]; apply ite_none'
  intro ⟨h6, hc, ha, hsi, hg, hd, hlv, hnc, hbo, hns⟩
  rcases h with h | h | h | h | h | h | h | h | h | h <;> simp_all

theorem abandoned_terminal (p : Params) (z : Rn) (ha : z.abandoned = true) (i c sa b r si g ex m ig ig' v d lv nc bo ns : Bool) :
    step M p (enc z) ⟨"retry", [boolV i, boolV c, boolV sa, boolV b, boolV r]⟩ = none ∧
      step M p (enc z) ⟨"stage", [boolV si, boolV g, boolV ex, boolV m, boolV ig]⟩ = none ∧
      step M p (enc z) ⟨"skip", [boolV si, boolV g, boolV ex]⟩ = none ∧
      step M p (enc z) ⟨"passSkipped", [boolV si, boolV g]⟩ = none ∧
      step M p (enc z) ⟨"verify", [boolV si, boolV g, boolV ig', boolV v]⟩ = none ∧
      step M p (enc z) ⟨"abandon", [boolV si, boolV g, boolV d, boolV lv, boolV nc, boolV bo, boolV ns]⟩ = none :=
  ⟨by rw [step_retry]; simp [ha], by rw [step_stage]; simp [ha], by rw [step_skip]; simp [ha],
   by rw [step_passSkipped]; simp [ha], by rw [step_verify]; simp [ha], by rw [step_abandon]; simp [ha]⟩

theorem abandoned_not_consumable (p : Params) (z : Rn) (ha : z.abandoned = true) :
    evalQuery M p (enc z) consumableQuery = some (boolV false) := by
  simp [evalQuery, consumableQuery, eval, phaseIs, eq, notE, andE, f, enc, lookup, indexOf, evalCmp, boolAnd,
    boolNot, enumV, boolV, M, reviewRunMachine, Machine.ctorsOf, ha]

end KanderFormal.Proofs.ReviewRun

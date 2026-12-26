import KanderFormal.Proofs.ReviewFindingsCases

namespace KanderFormal.Proofs.ReviewFindings

open KanderFormal KanderFormal.Machines.ReviewFindings KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

def Avail (z : Fd) : Prop :=
  z.opened = true ∧
    (z.schema = 2 ∧ (z.interp = true ∨ z.structured = true) ∨
      z.schema = 1 ∧ z.structured = true ∨ z.schema = 0 ∧ (z.structured = true ∨ z.legacy = true))

structure Props (z : Fd) : Prop where
  fresh : z.opened = false → z = ⟨false, 0, false, false, false, false, false, false⟩
  fence : z.structured = true → z.fenced = true
  interp : z.interp = true → z.opened = true ∧ z.schema = 2 ∧ z.structured = false
  legacy : z.legacy = true → z.opened = true ∧ z.schema = 0 ∧ z.fenced = false
  assigned : z.assigned = true → Avail z
  closed : z.closed = true → z.opened = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ z, s = enc z → Props z

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun z hz => ?_⟩
  have : z = ⟨false, 0, false, false, false, false, false, false⟩ := enc_inj (hz.symm.trans rfl)
  subst this
  props_close [Avail]

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨z, rfl, hsc⟩ := shape hc
  obtain ⟨P1, P2, P3, P4, P5, P6⟩ := hp z rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨sc, st, fe, co, rfl⟩ | rfl | ⟨v, sa, l, rfl⟩ | ⟨v, sa, l, rfl⟩ |
    ⟨pv, l, c, m, ac, o, sa, rfl⟩
  · unpack_step step_open at h with hg
    have := P1 hg.2.1; subst this; props_close [Avail]
  · unpack_step step_close at h with hg; props_close [Avail]
  · unpack_step step_interpret at h with hg
    obtain ⟨h0, h2, hv, hr⟩ := hg
    rcases hr with ⟨hi, -, -⟩ | ⟨hi, hc, hs, -⟩ <;> props_close [Avail]
  · unpack_step step_mapLegacy at h with hg; props_close [Avail]
  · unpack_step step_assign at h with hg; props_close [Avail]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_props {p : Params} {z : Fd} (hr : Reachable M p (enc z)) : Props z := (reachable_inv hr).2 z rfl

theorem open_spec {p : Params} {z y : Fd} {s' : State} {sc : Nat} {st fe co : Bool}
    (h : step M p (enc z) ⟨"open", [enumV sc, boolV st, boolV fe, boolV co]⟩ = some s') (hy : s' = enc y) :
    z.opened = false ∧ co = true ∧ (st = true → fe = true) ∧
      y = { z with opened := true, schema := sc, structured := st, fenced := fe } := by
  subst hy
  unpack_step step_open at h with hg
  obtain ⟨-, h0, hco, hf⟩ := hg
  exact ⟨h0, hco, fun hs => by rcases hf with hf | hf <;> simp_all, rfl⟩

theorem open_refused_unconsumable (p : Params) (z : Fd) (sc : Nat) (st fe : Bool) :
    step M p (enc z) ⟨"open", [enumV sc, boolV st, boolV fe, boolV false]⟩ = none := by
  rw [step_open]; simp

theorem open_once (p : Params) (z : Fd) (ho : z.opened = true) (sc : Nat) (st fe co : Bool) :
    step M p (enc z) ⟨"open", [enumV sc, boolV st, boolV fe, boolV co]⟩ = none := by
  rw [step_open]; simp [ho]

theorem unopened_refused (p : Params) (z : Fd) (hn : z.opened = false) (v sa l : Bool) (pv c m ac o : Bool) :
    step M p (enc z) ⟨"interpret", [boolV v, boolV sa, boolV l]⟩ = none ∧
      step M p (enc z) ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩ = none ∧
      step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV sa]⟩ = none :=
  ⟨by rw [step_interpret]; simp [hn], by rw [step_mapLegacy]; simp [hn], by rw [step_assign]; simp [hn]⟩

theorem interpret_refused_schema (p : Params) (z : Fd) (hs : z.schema ≠ 2) (v sa l : Bool) :
    step M p (enc z) ⟨"interpret", [boolV v, boolV sa, boolV l]⟩ = none := by
  rw [step_interpret]; simp [hs]

theorem mapLegacy_refused_schema (p : Params) (z : Fd) (hs : z.schema ≠ 0) (v sa l : Bool) :
    step M p (enc z) ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩ = none := by
  rw [step_mapLegacy]; simp [hs]

theorem mapLegacy_refused_fenced (p : Params) (z : Fd) (hf : z.fenced = true) (v sa l : Bool) :
    step M p (enc z) ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩ = none := by
  rw [step_mapLegacy]; simp [hf]

theorem interpret_refused_structured (p : Params) (z : Fd) (hs : z.structured = true) (hi : z.interp = false)
    (v sa l : Bool) : step M p (enc z) ⟨"interpret", [boolV v, boolV sa, boolV l]⟩ = none := by
  rw [step_interpret]; simp [hs, hi]

theorem reachable_structured_no_source {p : Params} {z : Fd} (hr : Reachable M p (enc z))
    (v sa l : Bool) (hs : z.structured = true) :
    step M p (enc z) ⟨"interpret", [boolV v, boolV sa, boolV l]⟩ = none ∧
      step M p (enc z) ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩ = none := by
  have P := reachable_props hr
  have hi : z.interp = false := by cases hi : z.interp; rfl; have := P.interp hi; simp_all
  exact ⟨interpret_refused_structured p z hs hi v sa l, mapLegacy_refused_fenced p z (P.fence hs) v sa l⟩

theorem reachable_one_source {p : Params} {z : Fd} (hr : Reachable M p (enc z)) :
    ¬(z.interp = true ∧ z.legacy = true) ∧ (z.interp = true → z.schema = 2) ∧ (z.legacy = true → z.schema = 0) := by
  have P := reachable_props hr
  exact ⟨fun ⟨hi, hl⟩ => by have := (P.interp hi).2.1; have := (P.legacy hl).2.1; omega,
    fun hi => (P.interp hi).2.1, fun hl => (P.legacy hl).2.1⟩

theorem interpret_spec {p : Params} {z y : Fd} {s' : State} {v sa l : Bool}
    (h : step M p (enc z) ⟨"interpret", [boolV v, boolV sa, boolV l]⟩ = some s') (hy : s' = enc y) :
    z.opened = true ∧ z.schema = 2 ∧ v = true ∧ l = true ∧
      ((z.interp = true ∧ sa = true ∧ y = z) ∨
        (z.interp = false ∧ z.closed = false ∧ z.structured = false ∧ y = { z with interp := true })) := by
  subst hy
  unpack_step step_interpret at h with hg
  obtain ⟨h0, h2, hv, hr⟩ := hg
  refine ⟨h0, h2, hv, by rcases hr with hr | hr <;> simp_all, ?_⟩
  rcases hr with ⟨hi, hs, -⟩ | ⟨hi, hc, hs, -⟩
  · exact .inl ⟨hi, hs, by cases z; simp_all⟩
  · exact .inr ⟨hi, hc, hs, rfl⟩

theorem mapLegacy_spec {p : Params} {z y : Fd} {s' : State} {v sa l : Bool}
    (h : step M p (enc z) ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩ = some s') (hy : s' = enc y) :
    z.opened = true ∧ z.closed = false ∧ z.schema = 0 ∧ v = true ∧ z.fenced = false ∧ l = true ∧
      (z.legacy = true → sa = true) ∧ y = { z with legacy := true } := by
  subst hy
  unpack_step step_mapLegacy at h with hg
  obtain ⟨h0, hc, h2, hv, hf, hl, hs⟩ := hg
  exact ⟨h0, hc, h2, hv, hf, hl, fun hz => by rcases hs with hs | hs <;> simp_all, rfl⟩

theorem interpret_replay {p : Params} {z : Fd} (hr : Reachable M p (enc z)) (hi : z.interp = true) :
    step M p (enc z) ⟨"interpret", [boolV true, boolV true, boolV true]⟩ = some (enc z) := by
  have P := (reachable_props hr).interp hi
  have e : ({ z with interp := true } : Fd) = z := by cases z; simp_all
  rw [step_interpret]; split
  · rw [e]
  · rename_i h; exfalso; exact h ⟨P.1, P.2.1, rfl, Or.inl ⟨hi, rfl, rfl⟩⟩

theorem interpret_conflict (p : Params) (z : Fd) (hi : z.interp = true) (v l : Bool) :
    step M p (enc z) ⟨"interpret", [boolV v, boolV false, boolV l]⟩ = none := by
  rw [step_interpret]; simp [hi]

theorem mapLegacy_replay {p : Params} {z : Fd} (hr : Reachable M p (enc z)) (hl : z.legacy = true)
    (hc : z.closed = false) :
    step M p (enc z) ⟨"mapLegacy", [boolV true, boolV true, boolV true]⟩ = some (enc z) := by
  have P := (reachable_props hr).legacy hl
  have e : ({ z with legacy := true } : Fd) = z := by cases z; simp_all
  rw [step_mapLegacy]; split
  · rw [e]
  · rename_i h; exfalso; exact h ⟨P.1, hc, P.2.1, rfl, P.2.2, rfl, Or.inr rfl⟩

theorem mapLegacy_conflict (p : Params) (z : Fd) (hl : z.legacy = true) (v l : Bool) :
    step M p (enc z) ⟨"mapLegacy", [boolV v, boolV false, boolV l]⟩ = none := by
  rw [step_mapLegacy]; simp [hl]

theorem assign_replay {p : Params} {z : Fd} (hr : Reachable M p (enc z)) (ha : z.assigned = true)
    (hc : z.closed = false) :
    step M p (enc z) ⟨"assign", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
      some (enc z) := by
  have P := (reachable_props hr).assigned ha
  have e : ({ z with assigned := true } : Fd) = z := by cases z; simp_all
  rw [step_assign]; split
  · rw [e]
  · rename_i h; exfalso; exact h ⟨P.1, hc, P.2, rfl, rfl, rfl, rfl, rfl, rfl, Or.inr rfl⟩

theorem assign_conflict (p : Params) (z : Fd) (ha : z.assigned = true) (pv l c m ac o : Bool) :
    step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV false]⟩ = none := by
  rw [step_assign]; simp [ha]

theorem written_frozen {p : Params} {z y : Fd} {e : Event} {s' : State} (h : step M p (enc z) e = some s')
    (hy : s' = enc y) (ho : z.opened = true) :
    y.opened = true ∧ y.schema = z.schema ∧ y.structured = z.structured ∧ y.fenced = z.fenced ∧
      (z.interp = true → y.interp = true) ∧ (z.legacy = true → y.legacy = true) ∧
      (z.assigned = true → y.assigned = true) ∧ (z.closed = true → y.closed = true) := by
  subst hy
  rcases accepted_cases h with ⟨sc, st, fe, co, rfl⟩ | rfl | ⟨v, sa, l, rfl⟩ | ⟨v, sa, l, rfl⟩ |
    ⟨pv, l, c, m, ac, o, sa, rfl⟩
  · rw [open_once p z ho] at h; cases h
  · unpack_step step_close at h; simp [ho]
  · unpack_step step_interpret at h; simp [ho]
  · unpack_step step_mapLegacy at h; simp [ho]
  · unpack_step step_assign at h; simp [ho]

theorem assign_refused_unavailable (p : Params) (z : Fd) (hn : ¬Avail z) (pv l c m ac o sa : Bool) :
    step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV sa]⟩ = none := by
  rw [step_assign]; exact ite_none fun ⟨h0, _, h2, _⟩ => hn ⟨h0, h2⟩

theorem assign_refused_pending (p : Params) (z : Fd) (h2 : z.schema = 2) (hi : z.interp = false)
    (hs : z.structured = false) (pv l c m ac o sa : Bool) :
    step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV sa]⟩ = none :=
  assign_refused_unavailable p z (fun ⟨_, hv⟩ => by simp_all) pv l c m ac o sa

theorem reachable_pending_unassigned {p : Params} {z : Fd} (hr : Reachable M p (enc z)) (h2 : z.schema = 2)
    (hi : z.interp = false) (hs : z.structured = false) : z.assigned = false := by
  have P := reachable_props hr
  cases ha : z.assigned; rfl; have := P.assigned ha; simp [Avail] at this; simp_all

theorem assign_spec {p : Params} {z y : Fd} {s' : State} {pv l c m ac o sa : Bool}
    (h : step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV sa]⟩ = some s')
    (hy : s' = enc y) :
    Avail z ∧ z.closed = false ∧ pv = true ∧ l = true ∧ c = true ∧ m = true ∧ ac = true ∧ o = true ∧
      (z.assigned = true → sa = true) ∧ y = { z with assigned := true } := by
  subst hy
  unpack_step step_assign at h with hg
  obtain ⟨h0, hc, hv, hpv, hl, hcv, hm, hac, ho, hs⟩ := hg
  exact ⟨⟨h0, hv⟩, hc, hpv, hl, hcv, hm, hac, ho, fun hz => by rcases hs with hs | hs <;> simp_all, rfl⟩

theorem assign_refused_coverage (p : Params) (z : Fd) (pv l m ac o sa : Bool) :
    step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV false, boolV m, boolV ac, boolV o, boolV sa]⟩ = none := by
  rw [step_assign]; simp

theorem assign_refused_foreign (p : Params) (z : Fd) (pv l c ac o sa : Bool) :
    step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV false, boolV ac, boolV o, boolV sa]⟩ = none := by
  rw [step_assign]; simp

theorem assign_refused_excluded (p : Params) (z : Fd) (pv l c m o sa : Bool) :
    step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV false, boolV o, boolV sa]⟩ = none := by
  rw [step_assign]; simp

theorem closed_writes_refused (p : Params) (z : Fd) (hc : z.closed = true) (v sa l pv c m ac o : Bool) :
    step M p (enc z) ⟨"mapLegacy", [boolV v, boolV sa, boolV l]⟩ = none ∧
      step M p (enc z) ⟨"assign", [boolV pv, boolV l, boolV c, boolV m, boolV ac, boolV o, boolV sa]⟩ = none :=
  ⟨by rw [step_mapLegacy]; simp [hc], by rw [step_assign]; simp [hc]⟩

theorem interpret_closed {p : Params} {z y : Fd} {s' : State} {v sa l : Bool} (hc : z.closed = true)
    (h : step M p (enc z) ⟨"interpret", [boolV v, boolV sa, boolV l]⟩ = some s') (hy : s' = enc y) :
    z.interp = true ∧ y = z := by
  obtain ⟨-, -, -, -, hr⟩ := interpret_spec h hy
  rcases hr with ⟨hi, -, hyz⟩ | ⟨-, hc', -⟩
  · exact ⟨hi, hyz⟩
  · simp_all

end KanderFormal.Proofs.ReviewFindings

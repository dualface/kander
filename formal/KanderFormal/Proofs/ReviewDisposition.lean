import KanderFormal.Proofs.ReviewDispositionCases

namespace KanderFormal.Proofs.ReviewDisposition

open KanderFormal KanderFormal.Machines.ReviewDisposition KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (z : Dp) : Prop where
  chain : z.chain = true → z.assigned = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ z, s = enc z → Props z

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun z hz => ?_⟩
  have : z = ⟨false, false, false⟩ := enc_inj (hz.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨z, rfl⟩ := shape hc
  have P := hp z rfl
  intro y hy; subst hy
  rcases accepted_cases h with hSame | rfl | rfl |
    ⟨st, du, rf, g, se, e1, e2, e3, e4, e5, e6, e7, e8, e9, e10, e11, e12, rfl⟩ |
    ⟨du, rf, e1, e2, e3, e4, e5, e6, e7, e8, e9, e10, e11, e12, rfl⟩
  · obtain rfl := enc_inj hSame.symm; exact P
  · unpack_step step_assign at h; exact ⟨by simp⟩
  · unpack_step step_close at h; exact ⟨by simpa using P.chain⟩
  · unpack_step step_submit at h with hg; exact ⟨fun _ => hg.2.2.2.2.1⟩
  · unpack_step step_withdraw at h with hg; exact ⟨fun _ => hg.2.2.2.1⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_props {p : Params} {z : Dp} (hr : Reachable M p (enc z)) : Props z := (reachable_inv hr).2 z rfl

theorem reachable_chain_assigned {p : Params} {z : Dp} (hr : Reachable M p (enc z)) (hc : z.chain = true) :
    z.assigned = true := (reachable_props hr).chain hc

theorem assign_once (p : Params) (z : Dp) (h : z.assigned = true) : step M p (enc z) ⟨"assign", []⟩ = none := by
  rw [step_assign]; simp [h]

theorem submit_spec {p : Params} {z y : Dp} {s' : State} {st du rf : Nat}
    {g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool}
    (h : step M p (enc z) ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = some s')
    (hy : s' = enc y) :
    z.closed = false ∧ z.assigned = true ∧
      (e1 = true ∧ e2 = true ∧ e3 = true ∧ e4 = true ∧ e5 = true ∧ e6 = true ∧ e7 = true ∧ e8 = true ∧
        e9 = true ∧ e10 = true ∧ e11 = true ∧ e12 = true) ∧
      StatusOk st g ∧ (st = 4 → se = true) ∧ ChainOk z.chain du rf ∧ y = { z with chain := true } := by
  subst hy
  unpack_step step_submit at h with hg
  obtain ⟨-, -, -, hc, ha, hf, hs, hw, hch⟩ := hg
  exact ⟨hc, ha, hf, hs, fun h4 => hw.resolve_left fun hne => hne h4, hch, rfl⟩

theorem submit_refused_unassigned (p : Params) (z : Dp) (hn : z.assigned = false) (st du rf : Nat)
    (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp [hn]

theorem submit_refused_gate_deferred (p : Params) (z : Dp) (du rf : Nat) (se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV 5, enumV du, enumV rf, boolV true, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp [StatusOk]

theorem submit_refused_nongate (p : Params) (z : Dp) (st du rf : Nat) (hs : st = 0 ∨ st = 3 ∨ st = 4)
    (se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV st, enumV du, enumV rf, boolV false, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]
  rcases hs with rfl | rfl | rfl <;> simp [StatusOk]

theorem submit_refused_waiver_role (p : Params) (z : Dp) (du rf : Nat) (g e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV 4, enumV du, enumV rf, boolV g, boolV false, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp

theorem submit_refused_other_status (p : Params) (z : Dp) (du rf : Nat)
    (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV 7, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp [StatusOk]

theorem submit_refuses_withdrawn (p : Params) (z : Dp) (du rf : Nat)
    (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV 6, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp [StatusOk]

theorem withdraw_spec {p : Params} {z y : Dp} {s' : State} {du rf : Nat}
    {e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool}
    (h : step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = some s') (hy : s' = enc y) :
    z.closed = false ∧ z.assigned = true ∧ e2 = true ∧ e3 = true ∧ e4 = true ∧
      (e1 = true ∧ e5 = true ∧ e6 = true ∧ e7 = true ∧ e8 = true ∧ e9 = true ∧ e10 = true ∧ e11 = true ∧
        e12 = true) ∧ ChainOk z.chain du rf ∧ y = { z with chain := true } := by
  subst hy
  unpack_step step_withdraw at h with hg
  obtain ⟨-, -, hc, ha, ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11, h12⟩, hch⟩ := hg
  exact ⟨hc, ha, h2, h3, h4, ⟨h1, h5, h6, h7, h8, h9, h10, h11, h12⟩, hch, rfl⟩

theorem withdraw_refused_not_excluded (p : Params) (z : Dp) (du rf : Nat) (e1 e2 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV false, boolV e4, boolV e5,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_withdraw]; simp

theorem withdraw_refused_unnamed (p : Params) (z : Dp) (du rf : Nat) (e1 e2 e3 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV false, boolV e5,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_withdraw]; simp

theorem withdraw_refused_unassigned (p : Params) (z : Dp) (hn : z.assigned = false) (du rf : Nat)
    (e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_withdraw]; simp [hn]

theorem submit_refused_no_findings (p : Params) (z : Dp) (st du rf : Nat)
    (g se e1 e2 e3 e4 e7 e8 e9 e10 e11 e12 : Bool) :
    (∀ e6, step M p (enc z) ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV false, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none) ∧
    (∀ e5, step M p (enc z) ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV false, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none) :=
  ⟨fun _ => by rw [step_submit]; simp, fun _ => by rw [step_submit]; simp⟩

theorem withdraw_refused_no_findings (p : Params) (z : Dp) (du rf : Nat)
    (e1 e2 e3 e4 e7 e8 e9 e10 e11 e12 : Bool) :
    (∀ e6, step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV false,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none) ∧
    (∀ e5, step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5,
        boolV false, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none) :=
  ⟨fun _ => by rw [step_withdraw]; simp, fun _ => by rw [step_withdraw]; simp⟩

theorem submit_chain_spec {p : Params} {z y : Dp} {s' : State} {st rf : Nat}
    {g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool}
    (h : step M p (enc z) ⟨"submit", [enumV st, enumV 0, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = some s')
    (hy : s' = enc y) :
    (rf = 0 ∧ z.chain = false ∨ rf = 1 ∧ z.chain = true) ∧ y.chain = true := by
  obtain ⟨-, -, -, -, -, ⟨-, -, hr⟩, rfl⟩ := submit_spec h hy
  exact ⟨by rcases hr with hr | hr | hr <;> simp_all, rfl⟩

theorem submit_stale_predecessor (p : Params) (z : Dp) (st rf : Nat)
    (hr : rf = 2 ∨ rf = 0 ∧ z.chain = true ∨ rf = 1 ∧ z.chain = false)
    (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV st, enumV 0, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; apply ite_none
  intro ⟨_, _, _, _, _, _, _, _, _, _, hc⟩
  rcases hc with hc | hc | hc <;> rcases hr with hr | hr | hr <;> simp_all

theorem submit_replay {p : Params} {z : Dp} (hr : Reachable M p (enc z)) (hch : z.chain = true) (st rf : Nat)
    (g se : Bool) (hok : StatusOk st g) (hse : st = 4 → se = true) (hlt : st < 8) (hrf : rf < 3)
    (hc : z.closed = false) :
    step M p (enc z) ⟨"submit", [enumV st, enumV 1, enumV rf, boolV g, boolV se, boolV true, boolV true, boolV true,
        boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true, boolV true,
        boolV true]⟩ = some (enc z) := by
  have ha := reachable_chain_assigned hr hch
  have e : ({ z with chain := true } : Dp) = z := by cases z; simp_all
  rw [step_submit]
  have hcond : st < 8 ∧ 1 < 3 ∧ rf < 3 ∧ z.closed = false ∧ z.assigned = true ∧
      (true = true ∧ true = true ∧ true = true ∧ true = true ∧ true = true ∧ true = true ∧ true = true ∧
        true = true ∧ true = true ∧ true = true ∧ true = true ∧ true = true) ∧
      StatusOk st g ∧ (st ≠ 4 ∨ se = true) ∧ ChainOk z.chain 1 rf :=
    ⟨hlt, by decide, hrf, hc, ha, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, hok,
      if h4 : st = 4 then .inr (hse h4) else .inl h4, ⟨by decide, .inr hch, .inl rfl⟩⟩
  split
  · rw [e]
  · exact absurd hcond ‹_›

theorem submit_conflict (p : Params) (z : Dp) (st rf : Nat) (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV st, enumV 2, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp [ChainOk]

theorem withdraw_conflict (p : Params) (z : Dp) (rf : Nat) (e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"withdraw", [enumV 2, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5, boolV e6,
        boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_withdraw]; simp [ChainOk]

theorem submit_same_needs_chain (p : Params) (z : Dp) (hn : z.chain = false) (st rf : Nat)
    (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV st, enumV 1, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none := by
  rw [step_submit]; simp [ChainOk, hn]

theorem withdraw_chain_spec {p : Params} {z y : Dp} {s' : State} {rf : Nat}
    {e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool}
    (h : step M p (enc z) ⟨"withdraw", [enumV 0, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5,
        boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = some s') (hy : s' = enc y) :
    (rf = 0 ∧ z.chain = false ∨ rf = 1 ∧ z.chain = true) ∧ y.chain = true := by
  obtain ⟨-, -, -, -, -, -, ⟨-, -, hr⟩, rfl⟩ := withdraw_spec h hy
  exact ⟨by rcases hr with hr | hr | hr <;> simp_all, rfl⟩

theorem closed_refused (p : Params) (z : Dp) (hc : z.closed = true) (st du rf : Nat)
    (g se e1 e2 e3 e4 e5 e6 e7 e8 e9 e10 e11 e12 : Bool) :
    step M p (enc z) ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se, boolV e1, boolV e2, boolV e3,
        boolV e4, boolV e5, boolV e6, boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none ∧
      step M p (enc z) ⟨"withdraw", [enumV du, enumV rf, boolV e1, boolV e2, boolV e3, boolV e4, boolV e5, boolV e6,
        boolV e7, boolV e8, boolV e9, boolV e10, boolV e11, boolV e12]⟩ = none :=
  ⟨by rw [step_submit]; simp [hc], by rw [step_withdraw]; simp [hc]⟩

theorem written_frozen {p : Params} {z y : Dp} {e : Event} {s' : State} (h : step M p (enc z) e = some s')
    (hy : s' = enc y) : (z.assigned = true → y.assigned = true) ∧ (z.chain = true → y.chain = true) ∧
      (z.closed = true → y.closed = true) := by
  subst hy
  rcases accepted_cases h with hSame | rfl | rfl |
    ⟨st, du, rf, g, se, e1, e2, e3, e4, e5, e6, e7, e8, e9, e10, e11, e12, rfl⟩ |
    ⟨du, rf, e1, e2, e3, e4, e5, e6, e7, e8, e9, e10, e11, e12, rfl⟩
  · obtain rfl := enc_inj hSame.symm; simp
  · unpack_step step_assign at h; simp
  · unpack_step step_close at h; simp
  · unpack_step step_submit at h; simp
  · unpack_step step_withdraw at h; simp

end KanderFormal.Proofs.ReviewDisposition

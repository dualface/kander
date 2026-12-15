import KanderFormal.Proofs.DispatchForms

namespace KanderFormal.Proofs.Dispatch

open KanderFormal KanderFormal.Machines.Dispatch KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem prepare_single {p : Params} {x : Dp} {kd cl : Nat} {free room : Bool} {s' : State}
    (h : step M p (enc x) ⟨"prepare", [enumV kd, enumV cl, boolV free, boolV room]⟩ = some s') :
    x.bound = false ∨ Term x := by
  rw [step_prepare] at h; exact (ite_some h).1.2.2.2.2.1

def PairLe (x y : Dp) : Prop := x.round < y.round ∨ x.round = y.round ∧ x.epoch ≤ y.epoch

theorem pair_monotone {p : Params} {x y : Dp} {s' : State} {e : Event} (h : step M p (enc x) e = some s')
    (hy : s' = enc y) : PairLe x y := by
  unfold PairLe
  rcases forms h hy with rfl | ⟨hr, -⟩ | ⟨rfl, -⟩ | ⟨rfl, -⟩ | ⟨rfl, -⟩ | ⟨rfl, -⟩ | ⟨hr, he, -⟩ | ⟨rfl, -⟩ |
    ⟨rfl, -⟩ | ⟨rfl, -⟩ <;> first | (right; simp) | (left; omega) | (right; omega)

theorem prepare_strict {p : Params} {x y : Dp} {kd cl : Nat} {free room : Bool} {s' : State}
    (h : step M p (enc x) ⟨"prepare", [enumV kd, enumV cl, boolV free, boolV room]⟩ = some s')
    (hy : s' = enc y) : y.round = x.round + 1 ∧ y.epoch = (if x.bound = true then x.epoch + 1 else 1) := by
  subst hy; unpack_step step_prepare at h; exact ⟨rfl, rfl⟩

theorem reauthorize_strict {p : Params} {x y : Dp} {ar ae : Nat} {cs rm cy fr bf : Bool} {s' : State}
    (h : step M p (enc x) ⟨"reauthorize", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV fr,
        boolV bf]⟩ = some s')
    (hy : s' = enc y) : y.round = x.round ∧ y.epoch = x.epoch + 1 ∧ y.ph = 1 := by
  subst hy; unpack_step step_reauthorize at h; exact ⟨rfl, rfl, rfl⟩

theorem fence_refused (p : Params) (x : Dp) (ar ae : Nat)
    (hne : ¬(x.bound = true ∧ ar = x.round ∧ ae = x.epoch)) (rc cy bf : Bool) :
    step M p (enc x) ⟨"accept", [natV ar, natV ae, boolV rc, boolV cy, boolV bf]⟩ = none ∧
    (∀ td cm ev dp sm cl, step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV rc, boolV cy, boolV td,
        boolV cm, boolV ev, boolV dp, boolV sm, enumV cl]⟩ = none) ∧
    (∀ cs rm dc tf, step M p (enc x) ⟨"end", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV dc,
        boolV tf]⟩ = none) ∧
    (∀ au, x.bound = true ∨ ar ≠ 0 ∨ ae ≠ 0 →
      step M p (enc x) ⟨"exec", [natV ar, natV ae, boolV rc, boolV bf, boolV au]⟩ = none) := by
  have hf : ¬Fenced x ar ae := fun ⟨h1, _, _, h4, h5⟩ => hne ⟨h1, h4, h5⟩
  refine ⟨by rw [step_accept]; simp [hf],
    fun _ _ _ _ _ _ => by rw [step_complete]; simp [hf],
    fun _ _ _ _ => by rw [step_end]; simp [hf],
    fun _ hb => by rw [step_exec]; simp only [hf, false_and, or_false]; split; rcases hb with hb | hb | hb <;> simp_all; rfl⟩

theorem accept_change {p : Params} {x y : Dp} {ar ae : Nat} {rc cy bf : Bool} {s' : State}
    (h : step M p (enc x) ⟨"accept", [natV ar, natV ae, boolV rc, boolV cy, boolV bf]⟩ = some s')
    (hy : s' = enc y) (hne : y.ph ≠ x.ph) : Pend x ∧ bf = true ∧ y.ph = 3 ∧ y.racc = true := by
  subst hy; unpack_step step_accept at h with hc
  by_cases hp : Pend x
  · rcases hc.2.2.2.2.2 with h3 | h3 | ⟨-, h3⟩ <;> first | (exfalso; unfold Pend at hp; omega) | simp [hp, h3]
  · simp [hp] at hne

theorem complete_change {p : Params} {x y : Dp} {ar ae : Nat} {rc cy td cm ev dp sm : Bool} {cl : Nat}
    {s' : State}
    (h : step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV rc, boolV cy, boolV td, boolV cm, boolV ev,
        boolV dp, boolV sm, enumV cl]⟩ = some s')
    (hy : s' = enc y) (hne : y.ph ≠ x.ph) : x.ph = 3 ∧ cl = 0 ∧ y.ph = 4 ∧ y.rcmp = true := by
  subst hy; unpack_step step_complete at h with hc
  rcases hc.2.2.2.2.2.2.2.2.2.2 with ⟨h3, -⟩ | ⟨h3, h4⟩
  · simp [h3] at hne
  · exact ⟨h3, h4, rfl, rfl⟩

theorem complete_kind {p : Params} {x : Dp} {ar ae : Nat} {rc cy td cm ev dp sm : Bool} {cl : Nat}
    {s' : State}
    (h : step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV rc, boolV cy, boolV td, boolV cm, boolV ev,
        boolV dp, boolV sm, enumV cl]⟩ = some s') :
    (x.kd = 2 → td = true) ∧ (x.kd ≠ 2 → td = false) := by
  rw [step_complete] at h
  have hk := (ite_some h).1.2.2.2.2.2.2.1
  cases td <;> simp at hk ⊢ <;> omega

theorem accept_replay (p : Params) (x : Dp) (ar ae : Nat) (rc cy bf : Bool)
    (hb1 : ar ≤ p "maxRound") (hb2 : ae ≤ p "maxEpoch") (hf : Fenced x ar ae) (hr : rc = true) (hc : cy = true)
    (hp : x.ph = 3 ∨ x.ph = 4) :
    step M p (enc x) ⟨"accept", [natV ar, natV ae, boolV rc, boolV cy, boolV bf]⟩ = some (enc x) := by
  rw [step_accept]; have hn : ¬Pend x := by unfold Pend; omega
  simp [hb1, hb2, hf, hr, hc, hp, hn]

theorem complete_replay (p : Params) (x : Dp) (ar ae : Nat) (td : Bool) (cl : Nat)
    (hb1 : ar ≤ p "maxRound") (hb2 : ae ≤ p "maxEpoch") (hcl : cl < 3) (hf : Fenced x ar ae)
    (hk : decide (x.kd = 2) = td) (hp : x.ph = 4) (hr : x.rcmp = true) :
    step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV true, boolV true, boolV td, boolV true, boolV true,
        boolV true, boolV true, enumV cl]⟩ = some (enc x) := by
  rw [step_complete]; have : { x with ph := 4, rcmp := true } = x := by cases x; simp_all
  simp [hb1, hb2, hcl, hf, hk, hp, this]

theorem terminal_stable {p : Params} {x y : Dp} {s' : State} {e : Event} (h : step M p (enc x) e = some s')
    (hy : s' = enc y) (ht : Term x) (hr : y.round = x.round) : y.ph = x.ph := by
  unfold Term at ht
  rcases forms h hy with rfl | ⟨h1, -⟩ | ⟨rfl, -, -, hp⟩ | ⟨rfl, -, -, ho⟩ | ⟨rfl, -, -, hp⟩ | ⟨rfl, -, -, hp⟩ |
    ⟨-, -, -, -, -, -, -, -, h4, -, hl, -⟩ | ⟨rfl, -, ho⟩ | ⟨rfl, -, -, ho, -⟩ | ⟨rfl, -, -⟩
  · rfl
  · omega
  · exfalso; unfold Pend at hp; omega
  · exfalso; unfold Open at ho; omega
  · have : ¬Pend x := (by unfold Pend; omega); simp [this]
  · simp; omega
  · exact hl (by unfold Leg; omega)
  · have : ¬Open x := (by unfold Open; omega); simp [this]
  · exfalso; unfold Open at ho; omega
  · rfl

theorem terminal_refused (p : Params) (x : Dp) (ht : Term x) (ar ae : Nat) (cs cy ev bf rm fr : Bool) :
    step M p (enc x) ⟨"attempt", [natV ar, natV ae, boolV cs, boolV cy, boolV ev, boolV bf]⟩ = none ∧
    step M p (enc x) ⟨"reauthorize", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV fr, boolV bf]⟩ =
      none := by
  have hp : ¬Pend x := by unfold Term at ht; unfold Pend; omega
  have ho : ¬Open x := by unfold Term at ht; unfold Open; omega
  exact ⟨by rw [step_attempt]; simp [hp], by rw [step_reauthorize]; simp [ho]⟩

theorem end_spec {p : Params} {x y : Dp} {ar ae : Nat} {cs rm cy dc tf : Bool} {s' : State}
    (h : step M p (enc x) ⟨"end", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV dc, boolV tf]⟩ =
      some s')
    (hy : s' = enc y) :
    (x.ph = 3 → dc = true) ∧ (Leg x → dc = true ∧ y.ph = x.ph) ∧ y.bound = false ∧ y.rel = true ∧
      x.rel = false ∧ y.round = x.round ∧ y.epoch = x.epoch := by
  subst hy; unpack_step step_end at h with hc
  obtain ⟨-, -, -, -, -, hr, -, -, h3, hl⟩ := hc
  refine ⟨fun h => by rcases h3 with h3 | h3; exact absurd h h3; exact h3, fun hleg => ?_, rfl, rfl, hr, rfl, rfl⟩
  rcases hl with hl | ⟨hd, hi⟩
  · exact absurd hleg hl
  · refine ⟨hd, ?_⟩; unfold Leg at hleg; cases tf <;> simp at hi ⊢ <;> omega

theorem end_once (p : Params) (x : Dp) (hr : x.rel = true) (ar ae : Nat) (cs rm cy dc tf : Bool) :
    step M p (enc x) ⟨"end", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV dc, boolV tf]⟩ = none := by
  rw [step_end]; simp [hr]

theorem release_once {p : Params} {x y : Dp} {s' : State} {e : Event} (h : step M p (enc x) e = some s')
    (hy : s' = enc y) (hr : x.rel = true) (hs : y.round = x.round) : y.rel = true := by
  rcases forms h hy with rfl | ⟨h1, -⟩ | ⟨rfl, -⟩ | ⟨rfl, -⟩ | ⟨rfl, -⟩ | ⟨rfl, -⟩ | ⟨-, -, -, hr', -⟩ | ⟨rfl, -⟩ |
    ⟨rfl, -⟩ | ⟨rfl, -⟩ <;> first | exact hr | exact hr' | omega

theorem reauthorize_spec {p : Params} {x y : Dp} {ar ae : Nat} {cs rm cy fr bf : Bool} {s' : State}
    (h : step M p (enc x) ⟨"reauthorize", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV fr,
        boolV bf]⟩ = some s')
    (hy : s' = enc y) :
    (x.ph = 3 → fr = true) ∧ (x.ph ≠ 3 → bf = true) ∧ y.epoch = x.epoch + 1 ∧ y.ph = 1 ∧
      y.round = x.round ∧ y.racc = false ∧ y.rcmp = false := by
  subst hy; unpack_step step_reauthorize at h with hc
  have h8 := hc.2.2.2.2.2.2.2.2.1
  exact ⟨fun h3 => by simpa [h3] using h8, fun h3 => by simpa [h3] using h8, rfl, rfl, rfl, rfl, rfl⟩

theorem cycle_refused (p : Params) (x : Dp) (ar ae : Nat) (b1 b2 b3 b4 : Bool) (td cm ev dp sm : Bool)
    (cl : Nat) (rs ao : Bool) :
    step M p (enc x) ⟨"attempt", [natV ar, natV ae, boolV b1, boolV false, boolV b2, boolV b3]⟩ = none ∧
    step M p (enc x) ⟨"reauthorize", [natV ar, natV ae, boolV b1, boolV b2, boolV false, boolV b3, boolV b4]⟩ =
      none ∧
    step M p (enc x) ⟨"accept", [natV ar, natV ae, boolV b1, boolV false, boolV b2]⟩ = none ∧
    step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV b1, boolV false, boolV td, boolV cm, boolV ev,
        boolV dp, boolV sm, enumV cl]⟩ = none ∧
    step M p (enc x) ⟨"end", [natV ar, natV ae, boolV b1, boolV b2, boolV false, boolV b3, boolV b4]⟩ = none ∧
    step M p (enc x) ⟨"cancel", [boolV rs, boolV ao, boolV false]⟩ = none ∧
    step M p (enc x) ⟨"retain", [natV ar, natV ae, boolV b1, boolV b2, boolV b3, boolV false]⟩ = none :=
  ⟨by rw [step_attempt]; simp, by rw [step_reauthorize]; simp, by rw [step_accept]; simp,
   by rw [step_complete]; simp, by rw [step_end]; simp, by rw [step_cancel]; simp, by rw [step_retain]; simp⟩

structure Props (x : Dp) : Prop where
  phaseRound : x.ph = 0 ↔ x.round = 0
  epochRound : x.epoch = 0 ↔ x.round = 0
  boundLive : x.bound = true → x.ph ≠ 0
  releasedUnbound : x.rel = true → x.bound = false ∧ Leg x
  unbound : x.bound = false → x.ph = 0 ∨ x.rel = true ∨ x.settled = true
  idleReceipts : (x.ph = 0 ∨ x.ph = 1 ∨ x.ph = 2) → x.racc = false ∧ x.rcmp = false
  acceptedReceipts : x.ph = 3 → x.racc = true ∧ x.rcmp = false
  completedReceipts : x.ph = 4 → x.racc = true ∧ x.rcmp = true
  endedReceipts : (x.ph = 5 ∨ x.ph = 6) → x.rcmp = false
  grantKind : x.grant = true → x.kd = 2 ∧ x.ph ≠ 0
  settledSpec : x.settled = true → x.ph = 4 ∧ x.bound = false ∧ x.rel = false

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have h0 : x = ⟨0, 0, false, 0, 0, false, false, false, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst h0; props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hlt, -⟩ := shape hc
  obtain ⟨P1, P2, P3, P4, P5, P6, P7, P8, P9, P10, P11⟩ := hp x rfl
  intro y hy
  have hrel : x.bound = true → x.rel = false := fun hb => by
    cases hq : x.rel; rfl; have := (P4 hq).1; simp_all
  have hsl : x.bound = true → x.settled = false := fun hb => by
    cases hq : x.settled; rfl; have := (P11 hq).2.1; simp_all
  rcases forms h hy with rfl | ⟨hr, hb, hph, hrl, -, he, hra, hrc, hg, hs⟩ | ⟨rfl, hb, hr, hp⟩ | ⟨rfl, hb, hr, ho⟩ |
    ⟨rfl, hb, hr, hp⟩ | ⟨rfl, hb, hr, hr'⟩ |
    ⟨hr, he, hb, hrl, hph, hkd, hxb, hxr, hx4, hxrel, -, hra, hrc, hg, hs⟩ | ⟨rfl, hb, ho⟩ |
    ⟨rfl, hb, hr, ho, hk, hng⟩ | ⟨rfl, hb, h4⟩
  · exact ⟨P1, P2, P3, P4, P5, P6, P7, P8, P9, P10, P11⟩
  · have : y.epoch ≠ 0 := by rw [he]; split <;> omega
    props_close [Pend, Open, Leg]
  · have := hrel hb; have := hsl hb; props_close [Pend, Open, Leg]
  · have := hrel hb; have := hsl hb; props_close [Pend, Open, Leg]
  · have := hrel hb; have := hsl hb; by_cases hq : x.ph = 1 ∨ x.ph = 2 <;> props_close [Pend, Open, Leg]
  · have := hrel hb; have := hsl hb; rcases hr' with hq | hq <;> props_close [Pend, Open, Leg]
  · have hx : x.ph ≠ 0 := P3 hxb
    have := hsl hxb
    have hq : x.ph = 1 ∨ x.ph = 2 ∨ x.ph = 3 ∨ x.ph = 5 ∨ x.ph = 6 := by omega
    refine ⟨by omega, by omega, by simp [hb], fun _ => ⟨hb, by unfold Leg; omega⟩, fun _ => Or.inr (Or.inl hrl),
      ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intros <;> rcases hq with hq | hq | hq | hq | hq <;> simp_all <;> omega
  · have := hrel hb; have := hsl hb
    have hx : x.ph = 1 ∨ x.ph = 2 ∨ x.ph = 3 ∨ x.ph = 5 ∨ x.ph = 6 := by unfold Open Leg at ho; omega
    rcases hx with hx | hx | hx | hx | hx <;> props_close [Pend, Open, Leg]
  · have := hrel hb; have := hsl hb; props_close [Pend, Open, Leg]
  · have := hrel hb; props_close [Pend, Open, Leg]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_receipts {p : Params} {x : Dp} (hr : Reachable M p (enc x)) :
    (x.ph = 0 ∨ x.ph = 1 ∨ x.ph = 2 → x.racc = false ∧ x.rcmp = false) ∧
    (x.ph = 3 → x.racc = true ∧ x.rcmp = false) ∧ (x.ph = 4 → x.racc = true ∧ x.rcmp = true) ∧
    (x.ph = 5 ∨ x.ph = 6 → x.rcmp = false) :=
  let h := (reachable_inv hr).2 x rfl
  ⟨h.idleReceipts, h.acceptedReceipts, h.completedReceipts, h.endedReceipts⟩

theorem reachable_unbound {p : Params} {x : Dp} (hr : Reachable M p (enc x)) (hb : x.bound = false)
    (hs : x.settled = false) : x.ph = 0 ∨ x.rel = true := by
  rcases ((reachable_inv hr).2 x rfl).unbound hb with h | h | h
  · exact Or.inl h
  · exact Or.inr h
  · simp_all

theorem reachable_unbound_settled {p : Params} {x : Dp} (hr : Reachable M p (enc x))
    (hb : x.bound = false) : x.ph = 0 ∨ x.rel = true ∨ x.settled = true :=
  ((reachable_inv hr).2 x rfl).unbound hb

end KanderFormal.Proofs.Dispatch

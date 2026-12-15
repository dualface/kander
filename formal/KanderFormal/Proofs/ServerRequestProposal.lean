import KanderFormal.Proofs.ServerRequest

namespace KanderFormal.Proofs.ServerRequest

open KanderFormal KanderFormal.Machines.ServerRequest KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem recreate_spec (p : Params) (x : Rq) (he sd : Bool) (tg ca : Nat) (sm : Bool) :
    step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ ≠ none ↔
      tg ≤ p "maxGen" ∧ ca ≤ p "maxRev" ∧ x.st ≠ 0 ∧ x.prop = true ∧
        he = true ∧ sd = true ∧ x.tgen = tg ∧ x.prev = ca ∧ sm = true := by
  rw [step_recreate, ite_ne_none_iff]

theorem recreate_keeps (p : Params) (x : Rq) (he sd : Bool) (tg ca : Nat) (sm : Bool) {s' : State}
    (h : step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ =
      some s') : s' = enc x := by
  rw [step_recreate] at h
  exact (ite_some_enc h).2

theorem recreate_refused (p : Params) (x : Rq) (he sd : Bool) (tg ca : Nat) (sm : Bool) :
    (x.tgen ≠ tg → step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ = none) ∧
    (x.prev ≠ ca → step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ = none) ∧
    (sm = false → step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ = none) ∧
    (sd = false → step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ = none) ∧
    (x.st = 0 → step M p (enc x) ⟨"recreate", [boolV he, boolV sd, natV tg, natV ca, boolV sm]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_recreate]; apply ite_none; intro ⟨_, _, c3, _, _, c6, c7, c8, c9⟩; simp_all)

theorem proposal_immutable {p : Params} {x y : Rq} {e : Event} {s' : State} (hx : x.st ≠ 0)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    y.tgen = x.tgen ∧ y.prop = x.prop ∧ y.prev = x.prev := by
  subst hy
  rcases accepted_cases h with ⟨tk, ir, ca, rfl⟩ | ⟨he, sd, tg, pr, ir, rfl⟩ |
    ⟨he, sd, tg, ca, sm, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ |
    ⟨ng, rfl⟩ | ⟨un, ho, cg, wi, ca, ma, rfl⟩ | ⟨co, fo, im, cg, rfl⟩
  · unpack_step step_bind at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_create at h with hc; exact absurd hc.2.2.2.1 hx
  · unpack_step step_recreate at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_answerSame at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_answer at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_supersede at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_prepare at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_complete at h; exact ⟨rfl, rfl, rfl⟩

theorem prepare_spec (p : Params) (x : Rq) (un ho : Bool) (cg : Nat) (wi : Bool) (ca : Nat) (ma : Bool) :
    step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ ≠ none ↔
      cg ≤ p "maxGen" ∧ ca ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧ un = true ∧ ho = true ∧ x.prop = true ∧
        x.tgen = cg ∧ (x.st = 1 ∨ x.st = 2) ∧ wi = true ∧ x.prev = ca ∧ ma = true := by
  rw [step_prepare, ite_ne_none_iff]

theorem prepare_result (p : Params) (x : Rq) (un ho : Bool) (cg : Nat) (wi : Bool) (ca : Nat) (ma : Bool)
    {s' : State}
    (h : step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ = some s') :
    s' = enc { x with st := 2, rev := x.rev + 1 } := by
  rw [step_prepare] at h
  exact (ite_some_enc h).2

theorem prepare_bumps_accepted {p : Params} {x y : Rq} {un ho : Bool} {cg : Nat} {wi : Bool} {ca : Nat}
    {ma : Bool} {s' : State} (hx : x.st = 2)
    (h : step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ = some s')
    (hy : s' = enc y) : y.st = x.st ∧ y.rev = x.rev + 1 := by
  subst hy
  unpack_step step_prepare at h
  exact ⟨hx.symm, rfl⟩

theorem prepare_binds (p : Params) (x : Rq) (un ho : Bool) (cg : Nat) (wi : Bool) (ca : Nat) (ma : Bool)
    (h : step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ ≠ none) :
    x.prev = ca ∧ wi = true ∧ ma = true ∧ un = true := by
  obtain ⟨-, -, -, hun, -, -, -, -, hwi, hprev, hma⟩ := (prepare_spec ..).mp h
  exact ⟨hprev, hwi, hma, hun⟩

theorem prepare_refused (p : Params) (x : Rq) (un ho : Bool) (cg : Nat) (wi : Bool) (ca : Nat) (ma : Bool) :
    (un = false → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ =
      none) ∧
    (ho = false → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ =
      none) ∧
    (x.tgen ≠ cg → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca,
      boolV ma]⟩ = none) ∧
    (x.st ≠ 1 ∧ x.st ≠ 2 → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca,
      boolV ma]⟩ = none) ∧
    (wi = false → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ =
      none) ∧
    (x.prev ≠ ca → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca,
      boolV ma]⟩ = none) ∧
    (ma = false → step M p (enc x) ⟨"prepare", [boolV un, boolV ho, natV cg, boolV wi, natV ca, boolV ma]⟩ =
      none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_prepare]; apply ite_none
     intro ⟨_, _, _, c4, c5, _, c7, c8, c9, c10, c11⟩; simp_all; try omega)

theorem complete_spec (p : Params) (x : Rq) (co fo im : Bool) (cg : Nat) :
    step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ ≠ none ↔
      cg ≤ p "maxGen" ∧ x.rev + 1 ≤ p "maxRev" ∧ co = true ∧ fo = true ∧ im = true ∧ x.prop = true ∧
        x.st = 2 ∧ x.tgen = cg := by
  rw [step_complete, ite_ne_none_iff]

theorem complete_result (p : Params) (x : Rq) (co fo im : Bool) (cg : Nat) {s' : State}
    (h : step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ = some s') :
    s' = enc { x with st := 3, rev := x.rev + 1 } := by
  rw [step_complete] at h
  exact (ite_some_enc h).2

theorem complete_refused (p : Params) (x : Rq) (co fo im : Bool) (cg : Nat) :
    (co = false → step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ = none) ∧
    (fo = false → step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ = none) ∧
    (im = false → step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ = none) ∧
    (x.st ≠ 2 → step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ = none) ∧
    (x.tgen ≠ cg → step M p (enc x) ⟨"complete", [boolV co, boolV fo, boolV im, natV cg]⟩ = none) := by
  refine ⟨fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_, fun hn => ?_⟩ <;>
    (rw [step_complete]; apply ite_none; intro ⟨_, _, c3, c4, c5, _, c7, c8⟩; simp_all)

structure Props (x : Rq) : Prop where
  noneEmpty : x.st = 0 → x.rev = 0 ∧ x.tgen = 0 ∧ x.prop = false ∧ x.prev = 0
  exists_rev : x.st ≠ 0 → 1 ≤ x.rev
  answered : 2 ≤ x.st → 2 ≤ x.rev
  bound : x.prop = true ↔ x.prev ≠ 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, false, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hs, hr, hg, hv⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨tk, ir, ca, rfl⟩ | ⟨he, sd, tg, pr, ir, rfl⟩ |
    ⟨he, sd, tg, ca, sm, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ |
    ⟨ng, rfl⟩ | ⟨un, ho, cg, wi, ca, ma, rfl⟩ | ⟨co, fo, im, cg, rfl⟩
  · unpack_step step_bind at h; exact P
  · unpack_step step_create at h with hc
    exact ⟨by simp, fun _ => by simp, fun h2 => by dsimp only at h2; omega, hc.2.2.2.2.2.2⟩
  · unpack_step step_recreate at h; exact P
  · unpack_step step_answerSame at h; exact P
  · unpack_step step_answer at h with hc
    have hrev := P.exists_rev hc.2.2.2.2.2.1.2.2.1
    preserve_inv { P with noneEmpty := fun h0 => by dsimp only at h0; have := hc.2.2.2.2.2.1.1; omega,
      exists_rev := fun _ => by dsimp only; omega, answered := fun _ => by dsimp only; omega }
  · unpack_step step_supersede at h with hc
    have hrev := P.exists_rev (by have := hc.2.2.2; omega)
    preserve_inv { P with noneEmpty := fun h0 => by dsimp only at h0; omega,
      exists_rev := fun _ => by dsimp only; omega, answered := fun _ => by dsimp only; omega }
  · unpack_step step_prepare at h with hc
    have hrev := P.exists_rev (by have := hc.2.2.2.2.2.2.2.1; omega)
    preserve_inv { P with noneEmpty := fun h0 => by dsimp only at h0; omega,
      exists_rev := fun _ => by dsimp only; omega, answered := fun _ => by dsimp only; omega }
  · unpack_step step_complete at h with hc
    have hrev := P.exists_rev (by have := hc.2.2.2.2.2.2.1; omega)
    preserve_inv { P with noneEmpty := fun h0 => by dsimp only at h0; omega,
      exists_rev := fun _ => by dsimp only; omega, answered := fun _ => by dsimp only; omega }

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_revision {p : Params} {x : Rq} (hr : Reachable M p (enc x)) (hx : x.st ≠ 0) : 1 ≤ x.rev :=
  ((reachable_inv hr).2 x rfl).exists_rev hx

theorem reachable_answered {p : Params} {x : Rq} (hr : Reachable M p (enc x)) (hx : 2 ≤ x.st) : 2 ≤ x.rev :=
  ((reachable_inv hr).2 x rfl).answered hx

theorem reachable_proposal_bound {p : Params} {x : Rq} (hr : Reachable M p (enc x)) (hp : x.prop = true) :
    x.prev ≠ 0 := (((reachable_inv hr).2 x rfl).bound).mp hp

end KanderFormal.Proofs.ServerRequest

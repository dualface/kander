import KanderFormal.Proofs.ServerRequest

namespace KanderFormal.Proofs.ServerRequest

open KanderFormal KanderFormal.Machines.ServerRequest KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem proposal_immutable {p : Params} {x y : Rq} {e : Event} {s' : State} (hx : x.st ≠ 0)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    y.tgen = x.tgen ∧ y.prop = x.prop ∧ y.prev = x.prev := by
  subst hy
  rcases accepted_cases h with ⟨he, sd, tg, pr, ir, rfl⟩ |
    ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ |
    ⟨ng, rfl⟩
  · unpack_step step_create at h with hc; exact absurd hc.2.2.2.1 hx
  · unpack_step step_answerSame at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_answer at h; exact ⟨rfl, rfl, rfl⟩
  · unpack_step step_supersede at h; exact ⟨rfl, rfl, rfl⟩

structure Props (x : Rq) : Prop where
  noneEmpty : x.st = 0 → x.rev = 0 ∧ x.tgen = 0 ∧ x.prop = false ∧ x.prev = 0
  exists_rev : x.st ≠ 0 → 1 ≤ x.rev
  answered : 2 ≤ x.st → 2 ≤ x.rev
  ordinary : x.prop = false ∧ x.prev = 0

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
  rcases accepted_cases h with ⟨he, sd, tg, pr, ir, rfl⟩ |
    ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ | ⟨ho, cg, an, ex, sn, wi, ca, rfl⟩ |
    ⟨ng, rfl⟩
  · unpack_step step_create at h with hc
    exact ⟨by simp, fun _ => by simp, fun h2 => by dsimp only at h2; omega, hc.2.2.2.2.2.2⟩
  · unpack_step step_answerSame at h; exact P
  · unpack_step step_answer at h with hc
    have hrev := P.exists_rev hc.2.2.2.2.2.1.2.2.1
    preserve_inv { P with noneEmpty := fun h0 => by dsimp only at h0; have := hc.2.2.2.2.2.1.1; omega,
      exists_rev := fun _ => by dsimp only; omega, answered := fun _ => by dsimp only; omega }
  · unpack_step step_supersede at h with hc
    have hrev := P.exists_rev (by have := hc.2.2.2; omega)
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

theorem reachable_ordinary {p : Params} {x : Rq} (hr : Reachable M p (enc x)) :
    x.prop = false ∧ x.prev = 0 := ((reachable_inv hr).2 x rfl).ordinary

end KanderFormal.Proofs.ServerRequest

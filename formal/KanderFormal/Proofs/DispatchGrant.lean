import KanderFormal.Proofs.DispatchSafety

namespace KanderFormal.Proofs.Dispatch

open KanderFormal KanderFormal.Machines.Dispatch KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

def Refused (p : Params) (x : Dp) (e : Event) : Prop := run M p (enc x) e = (enc x, false)

theorem refused_of_none {p : Params} {x : Dp} {e : Event} (h : step M p (enc x) e = none) : Refused p x e := by
  simp [Refused, run, h]

theorem authorize_spec {p : Params} {x y : Dp} {ar ae cl ot : Nat} {cs rm nm cy dc fr ev : Bool} {s' : State}
    (h : step M p (enc x) ⟨"authorizeWrapUp", [natV ar, natV ae, boolV cs, boolV rm, enumV cl, boolV nm,
        boolV cy, enumV ot, boolV dc, boolV fr, boolV ev]⟩ = some s')
    (hy : s' = enc y) :
    x.kd = 2 ∧ Open x ∧ ¬Term x ∧ x.grant = false ∧ (cl = 0 ∨ cl = 1) ∧ fr = true ∧ (ot = 0 ∨ ot = 1 ∧ dc = true) ∧
      y.epoch = x.epoch + 1 ∧ y.ph = 1 ∧ y.racc = false ∧ y.rcmp = false ∧ y.grant = true ∧ y.round = x.round ∧
      y.bound = true ∧ y.kd = x.kd := by
  subst hy; unpack_step step_authorize at h with hc
  obtain ⟨-, -, hc3, -, -, hf, hk, ho, hg, -, hcl, -, -, hot, hfr, -, -⟩ := hc
  exact ⟨hk, ho, by unfold Open at ho; unfold Term; omega, hg, by omega, hfr, hot, rfl, rfl, rfl, rfl, rfl, rfl, hf.1, rfl⟩

theorem grant_refused (p : Params) (x : Dp) (hg : x.grant = true) :
    (∀ ar ae cs cy ev bf, Refused p x ⟨"attempt", [natV ar, natV ae, boolV cs, boolV cy, boolV ev, boolV bf]⟩) ∧
    (∀ ar ae cs rm cy fr bf, Refused p x ⟨"reauthorize", [natV ar, natV ae, boolV cs, boolV rm, boolV cy,
        boolV fr, boolV bf]⟩) ∧
    (∀ ar ae cs rm cl nm cy ot dc fr ev, Refused p x ⟨"authorizeWrapUp", [natV ar, natV ae, boolV cs, boolV rm,
        enumV cl, boolV nm, boolV cy, enumV ot, boolV dc, boolV fr, boolV ev]⟩) ∧
    (x.bound = true → Refused p x ⟨"full", []⟩) ∧
    (x.bound = true → ∀ sp ap pa sm,
      Refused p x ⟨"wrapUpWrite", [boolV true, boolV sp, boolV ap, boolV pa, boolV sm]⟩) :=
  ⟨fun _ _ _ _ _ _ => refused_of_none (by rw [step_attempt]; simp [hg]),
   fun _ _ _ _ _ _ _ => refused_of_none (by rw [step_reauthorize]; simp [hg]),
   fun _ _ _ _ _ _ _ _ _ _ _ => refused_of_none (by rw [step_authorize]; simp [hg]),
   fun hb => refused_of_none (by rw [step_full]; simp [hb, hg]),
   fun hb _ _ _ _ => refused_of_none (by rw [step_wrapUpWrite]; simp [hb, hg])⟩

theorem wrapUpWrite_spec {p : Params} {x y : Dp} {ct sp ap pa sm : Bool} {s' : State}
    (h : step M p (enc x) ⟨"wrapUpWrite", [boolV ct, boolV sp, boolV ap, boolV pa, boolV sm]⟩ = some s')
    (hy : s' = enc y) (hb : x.bound = true) (hg : x.grant = true) :
    ct = false ∧ (sp = true → ap = true) ∧ (sp = false → pa = true ∧ sm = true) ∧ y = x := by
  subst hy; unpack_step step_wrapUpWrite at h with hc
  simp only [hb, hg] at hc; simp at hc
  obtain ⟨hct, hr⟩ := hc
  refine ⟨hct, ?_, ?_, rfl⟩ <;> cases sp <;> simp_all

theorem authorize_fences_previous {p : Params} {x y : Dp} {ar ae cl ot : Nat} {cs rm nm cy dc fr ev : Bool}
    {s' : State}
    (h : step M p (enc x) ⟨"authorizeWrapUp", [natV ar, natV ae, boolV cs, boolV rm, enumV cl, boolV nm,
        boolV cy, enumV ot, boolV dc, boolV fr, boolV ev]⟩ = some s')
    (hy : s' = enc y) (br : Nat) (rc cy' bf : Bool) :
    step M p (enc y) ⟨"accept", [natV br, natV x.epoch, boolV rc, boolV cy', boolV bf]⟩ = none ∧
    (∀ td cm ev dp sm cl, step M p (enc y) ⟨"complete", [natV br, natV x.epoch, boolV rc, boolV cy', boolV td,
        boolV cm, boolV ev, boolV dp, boolV sm, enumV cl]⟩ = none) ∧
    (∀ cs rm dc tf, step M p (enc y) ⟨"end", [natV br, natV x.epoch, boolV cs, boolV rm, boolV cy', boolV dc,
        boolV tf]⟩ = none) ∧
    (∀ au, step M p (enc y) ⟨"exec", [natV br, natV x.epoch, boolV rc, boolV bf, boolV au]⟩ = none) := by
  obtain ⟨-, -, -, -, -, -, -, he, -, -, -, -, -, hb, -⟩ := authorize_spec h hy
  obtain ⟨a1, a2, a3, a4⟩ := fence_refused p y br x.epoch (fun ⟨_, _, h⟩ => by omega) rc cy' bf
  exact ⟨a1, a2, a3, fun au => a4 au (Or.inl hb)⟩

theorem grant_complete_done {p : Params} {x : Dp} (hp : Props x) (hg : x.grant = true) {ar ae : Nat}
    {rc cy td cm ev dp sm : Bool} {cl : Nat} {s' : State}
    (h : step M p (enc x) ⟨"complete", [natV ar, natV ae, boolV rc, boolV cy, boolV td, boolV cm, boolV ev,
        boolV dp, boolV sm, enumV cl]⟩ = some s') : td = true :=
  (complete_kind h).1 (hp.grantKind hg).1

theorem authorize_complete_done {p : Params} {x y : Dp} {ar ae cl ot : Nat}
    {cs rm nm cy dc fr ev : Bool} {s' : State}
    (h : step M p (enc x) ⟨"authorizeWrapUp", [natV ar, natV ae, boolV cs, boolV rm, enumV cl, boolV nm,
        boolV cy, enumV ot, boolV dc, boolV fr, boolV ev]⟩ = some s')
    (hy : s' = enc y) {br be : Nat} {rc cy' td cm ev' dp sm : Bool} {cl' : Nat} {s'' : State}
    (h2 : step M p (enc y) ⟨"complete", [natV br, natV be, boolV rc, boolV cy', boolV td, boolV cm, boolV ev',
        boolV dp, boolV sm, enumV cl']⟩ = some s'') : td = true := by
  obtain ⟨hk, -, -, -, -, -, -, -, -, -, -, -, -, -, hk'⟩ := authorize_spec h hy
  exact (complete_kind h2).1 (by omega)

theorem settle_spec {p : Params} {x y : Dp} {ar ae cl : Nat} {cs cy : Bool} {s' : State}
    (h : step M p (enc x) ⟨"settle", [natV ar, natV ae, boolV cs, enumV cl, boolV cy]⟩ = some s')
    (hy : s' = enc y) :
    Fenced x ar ae ∧ x.ph = 4 ∧ x.settled = false ∧ (cl = 0 ∨ cl = 1) ∧
      y.ph = 4 ∧ y.bound = false ∧ y.settled = true ∧ y.round = x.round ∧ y.epoch = x.epoch ∧ y.rel = x.rel := by
  subst hy; unpack_step step_settle at h with hc
  obtain ⟨-, -, hc3, -, hf, h4, hs, hcl, -⟩ := hc
  exact ⟨hf, h4, hs, by omega, h4, rfl, rfl, rfl, rfl, rfl⟩

theorem terminate_settle_spec {p : Params} {x y : Dp} (hp : Props x) {rs ao cy : Bool} {s' : State}
    (h : step M p (enc x) ⟨"terminateSettle", [boolV rs, boolV ao, boolV cy]⟩ = some s')
    (hy : s' = enc y) :
    x.bound = true ∧ x.ph = 4 ∧ x.settled = false ∧
      y.ph = 4 ∧ y.bound = false ∧ y.settled = true ∧ y.round = x.round ∧ y.epoch = x.epoch ∧ y.rel = x.rel := by
  subst hy; unpack_step step_terminateSettle at h with hc
  obtain ⟨hb, -, -, -, h4⟩ := hc
  refine ⟨hb, h4, ?_, h4, rfl, rfl, rfl, rfl, rfl⟩
  cases hq : x.settled; rfl; have := (hp.settledSpec hq).2.1; simp_all

theorem takeover_settle_spec {p : Params} {x y : Dp} {ar ae : Nat} {dc rv rc cy : Bool} {s' : State}
    (h : step M p (enc x) ⟨"takeoverSettle", [natV ar, natV ae, boolV dc, boolV rv, boolV rc, boolV cy]⟩ =
      some s')
    (hy : s' = enc y) :
    Fenced x ar ae ∧ x.ph = 4 ∧ x.settled = false ∧
      y.ph = 4 ∧ y.bound = false ∧ y.settled = true ∧ y.round = x.round ∧ y.epoch = x.epoch ∧ y.rel = x.rel := by
  subst hy; unpack_step step_takeoverSettle at h with hc
  obtain ⟨-, -, hf, -, -, -, -, h4, hs⟩ := hc
  exact ⟨hf, h4, hs, h4, rfl, rfl, rfl, rfl, rfl⟩

theorem settle_once (p : Params) (x : Dp) (hp : Props x) (hs : x.settled = true) :
    (∀ ar ae cs cl cy, Refused p x ⟨"settle", [natV ar, natV ae, boolV cs, enumV cl, boolV cy]⟩) ∧
    (∀ rs ao cy, Refused p x ⟨"terminateSettle", [boolV rs, boolV ao, boolV cy]⟩) ∧
    (∀ ar ae dc rv rc cy, Refused p x ⟨"takeoverSettle", [natV ar, natV ae, boolV dc, boolV rv, boolV rc,
        boolV cy]⟩) :=
  have hb := (hp.settledSpec hs).2.1
  ⟨fun _ _ _ _ _ => refused_of_none (by rw [step_settle]; simp [hs]),
   fun _ _ _ => refused_of_none (by rw [step_terminateSettle]; simp [hb]),
   fun _ _ _ _ _ _ => refused_of_none (by rw [step_takeoverSettle]; simp [hs])⟩

theorem settled_fences (p : Params) (x : Dp) (hp : Props x) (hs : x.settled = true) (ar ae : Nat)
    (hr : ar = x.round) (rc cy bf : Bool) :
    Refused p x ⟨"accept", [natV ar, natV ae, boolV rc, boolV cy, boolV bf]⟩ ∧
    (∀ td cm ev dp sm cl, Refused p x ⟨"complete", [natV ar, natV ae, boolV rc, boolV cy, boolV td,
        boolV cm, boolV ev, boolV dp, boolV sm, enumV cl]⟩) ∧
    (∀ cs rm dc tf, Refused p x ⟨"end", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV dc,
        boolV tf]⟩) ∧
    (∀ au, Refused p x ⟨"exec", [natV ar, natV ae, boolV rc, boolV bf, boolV au]⟩) := by
  obtain ⟨h4, hb, -⟩ := hp.settledSpec hs
  have hr0 : x.round ≠ 0 := fun h0 => by have := hp.phaseRound.2 h0; omega
  obtain ⟨a1, a2, a3, a4⟩ := fence_refused p x ar ae (fun ⟨h, _, _⟩ => by simp_all) rc cy bf
  exact ⟨refused_of_none a1, fun _ _ _ _ _ _ => refused_of_none (a2 _ _ _ _ _ _),
    fun _ _ _ _ => refused_of_none (a3 _ _ _ _), fun au => refused_of_none (a4 au (Or.inr (Or.inl (by omega))))⟩

theorem release_settle_exclusive {p : Params} {x : Dp} (hr : Reachable M p (enc x)) :
    ¬(x.rel = true ∧ x.settled = true) ∧
    (x.rel = true →
      (∀ ar ae cs cl cy, Refused p x ⟨"settle", [natV ar, natV ae, boolV cs, enumV cl, boolV cy]⟩) ∧
      (∀ rs ao cy, Refused p x ⟨"terminateSettle", [boolV rs, boolV ao, boolV cy]⟩) ∧
      (∀ ar ae dc rv rc cy, Refused p x ⟨"takeoverSettle", [natV ar, natV ae, boolV dc, boolV rv, boolV rc,
          boolV cy]⟩)) ∧
    (x.settled = true → ∀ ar ae cs rm cy dc tf,
      Refused p x ⟨"end", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV dc, boolV tf]⟩) := by
  have hp := (reachable_inv hr).2 x rfl
  refine ⟨fun ⟨h1, h2⟩ => by have := (hp.settledSpec h2).2.2; simp_all, fun hrl => ?_, fun hs => ?_⟩
  · obtain ⟨hb, _⟩ := hp.releasedUnbound hrl
    exact ⟨fun _ _ _ _ _ => refused_of_none (by rw [step_settle]; simp [Fenced, hb]),
      fun _ _ _ => refused_of_none (by rw [step_terminateSettle]; simp [hb]),
      fun _ _ _ _ _ _ => refused_of_none (by rw [step_takeoverSettle]; simp [Fenced, hb])⟩
  · obtain ⟨-, hb, -⟩ := hp.settledSpec hs
    exact fun _ _ _ _ _ _ _ => refused_of_none (by rw [step_end]; simp [Fenced, hb])

theorem reachable_grant_kind {p : Params} {x : Dp} (hr : Reachable M p (enc x)) (hg : x.grant = true) :
    x.kd = 2 := (((reachable_inv hr).2 x rfl).grantKind hg).1

theorem cycle_refused_grant (p : Params) (x : Dp) (ar ae : Nat) (b1 b2 b3 b4 b5 b6 : Bool) (cl ot : Nat)
    (rs ao : Bool) :
    step M p (enc x) ⟨"authorizeWrapUp", [natV ar, natV ae, boolV b1, boolV b2, enumV cl, boolV b3, boolV false,
        enumV ot, boolV b4, boolV b5, boolV b6]⟩ = none ∧
    step M p (enc x) ⟨"settle", [natV ar, natV ae, boolV b1, enumV cl, boolV false]⟩ = none ∧
    step M p (enc x) ⟨"terminateSettle", [boolV rs, boolV ao, boolV false]⟩ = none ∧
    step M p (enc x) ⟨"takeoverSettle", [natV ar, natV ae, boolV b1, boolV b2, boolV b3, boolV false]⟩ = none :=
  ⟨by rw [step_authorize]; simp, by rw [step_settle]; simp,
   by rw [step_terminateSettle]; simp, by rw [step_takeoverSettle]; simp⟩

end KanderFormal.Proofs.Dispatch

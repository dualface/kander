import KanderFormal.Proofs.Dispatch

namespace KanderFormal.Proofs.Dispatch

open KanderFormal KanderFormal.Machines.Dispatch KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = prepareEvent ∨ ev = retryEvent ∨ ev = attemptEvent ∨ ev = reauthorizeEvent ∨ ev = acceptEvent ∨
      ev = completeEvent ∨ ev = endEvent ∨ ev = cancelEvent ∨ ev = retainEvent ∨ ev = execEvent ∨
      ev = authorizeWrapUpEvent ∨ ev = fullEvent ∨ ev = wrapUpWriteEvent ∨ ev = settleEvent ∨ ev = terminateSettleEvent ∨
      ev = takeoverSettleEvent := by
  simpa [dispatchMachine] using h

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
      (∃ kd cl fr rm, e = ⟨"prepare", [enumV kd, enumV cl, boolV fr, boolV rm]⟩) ∨
      (∃ sm, e = ⟨"retry", [boolV sm]⟩) ∨
      (∃ ar ae cs cy ev bf, e = ⟨"attempt", [natV ar, natV ae, boolV cs, boolV cy, boolV ev, boolV bf]⟩) ∨
      (∃ ar ae cs rm cy fr bf, e = ⟨"reauthorize", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV fr, boolV bf]⟩) ∨
      (∃ ar ae rc cy bf, e = ⟨"accept", [natV ar, natV ae, boolV rc, boolV cy, boolV bf]⟩) ∨
      (∃ ar ae rc cy td cm ev dp sm cl, e = ⟨"complete", [natV ar, natV ae, boolV rc, boolV cy, boolV td, boolV cm, boolV ev, boolV dp, boolV sm, enumV cl]⟩) ∨
      (∃ ar ae cs rm cy dc tf, e = ⟨"end", [natV ar, natV ae, boolV cs, boolV rm, boolV cy, boolV dc, boolV tf]⟩) ∨
      (∃ rs ao cy, e = ⟨"cancel", [boolV rs, boolV ao, boolV cy]⟩) ∨
      (∃ ar ae dc rv rc cy, e = ⟨"retain", [natV ar, natV ae, boolV dc, boolV rv, boolV rc, boolV cy]⟩) ∨
      (∃ ar ae rc bf au, e = ⟨"exec", [natV ar, natV ae, boolV rc, boolV bf, boolV au]⟩) ∨
      (∃ ar ae cs rm cl nm cy ot dc fr ev, e = ⟨"authorizeWrapUp", [natV ar, natV ae, boolV cs, boolV rm, enumV cl, boolV nm, boolV cy, enumV ot, boolV dc, boolV fr, boolV ev]⟩) ∨
      (e = ⟨"full", []⟩) ∨
      (∃ ct sp ap pa sm, e = ⟨"wrapUpWrite", [boolV ct, boolV sp, boolV ap, boolV pa, boolV sm]⟩) ∨
      (∃ ar ae cs cl cy, e = ⟨"settle", [natV ar, natV ae, boolV cs, enumV cl, boolV cy]⟩) ∨
      (∃ rs ao cy, e = ⟨"terminateSettle", [boolV rs, boolV ao, boolV cy]⟩) ∨
      (∃ ar ae dc rv rc cy, e = ⟨"takeoverSettle", [natV ar, natV ae, boolV dc, boolV rv, boolV rc, boolV cy]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

def Forms (x y : Dp) : Prop :=
  y = x ∨
  (y.round = x.round + 1 ∧ y.bound = true ∧ y.ph = 1 ∧ y.rel = false ∧ (x.bound = false ∨ Term x) ∧
      y.epoch = (if x.bound = true then x.epoch + 1 else 1) ∧ y.racc = false ∧ y.rcmp = false ∧
      y.grant = false ∧ y.settled = false) ∨
  (y = { x with ph := 2 } ∧ x.bound = true ∧ x.round ≠ 0 ∧ Pend x) ∨
  (y = { x with epoch := x.epoch + 1, ph := 1, racc := false, rcmp := false } ∧ x.bound = true ∧ x.round ≠ 0 ∧
      Open x) ∨
  (y = { x with ph := if Pend x then 3 else x.ph, racc := if Pend x then true else x.racc } ∧ x.bound = true ∧
      x.round ≠ 0 ∧ (Pend x ∨ x.ph = 3 ∨ x.ph = 4)) ∨
  (y = { x with ph := 4, rcmp := true } ∧ x.bound = true ∧ x.round ≠ 0 ∧ (x.ph = 3 ∨ x.ph = 4)) ∨
  (y.round = x.round ∧ y.epoch = x.epoch ∧ y.bound = false ∧ y.rel = true ∧ (y.ph = 5 ∨ y.ph = 6) ∧
      y.kd = x.kd ∧ x.bound = true ∧ x.round ≠ 0 ∧ x.ph ≠ 4 ∧ x.rel = false ∧ (Leg x → y.ph = x.ph) ∧
      y.racc = x.racc ∧ y.rcmp = x.rcmp ∧ y.grant = x.grant ∧ y.settled = x.settled) ∨
  (y = { x with ph := if Open x then 6 else x.ph } ∧ x.bound = true ∧ (Open x ∨ Leg x)) ∨
  (y = { x with epoch := x.epoch + 1, ph := 1, racc := false, rcmp := false, grant := true } ∧ x.bound = true ∧ x.round ≠ 0 ∧ Open x ∧
      x.kd = 2 ∧ x.grant = false) ∨
  (y = { x with bound := false, settled := true } ∧ x.bound = true ∧ x.ph = 4)

theorem ite_some_inv {c : Prop} [Decidable c] {a b : State} (h : (if c then some a else none) = some b) :
    c ∧ a = b :=
  ProofKit.ite_some h

theorem forms {p : Params} {x y : Dp} {s' : State} {e : Event} (h : step M p (enc x) e = some s')
    (hy : s' = enc y) : Forms x y := by
  subst hy
  rcases accepted_cases h with ⟨kd, cl, fr, rm, rfl⟩ | ⟨sm, rfl⟩ | ⟨ar, ae, cs, cy, ev, bf, rfl⟩ |
    ⟨ar, ae, cs, rm, cy, fr, bf, rfl⟩ | ⟨ar, ae, rc, cy, bf, rfl⟩ |
    ⟨ar, ae, rc, cy, td, cm, ev, dp, sm, cl, rfl⟩ | ⟨ar, ae, cs, rm, cy, dc, tf, rfl⟩ | ⟨rs, ao, cy, rfl⟩ |
    ⟨ar, ae, dc, rv, rc, cy, rfl⟩ | ⟨ar, ae, rc, bf, au, rfl⟩ |
    ⟨ar, ae, cs, rm, cl, nm, cy, ot, dc, fr, ev, rfl⟩ | rfl | ⟨ct, sp, ap, pa, sm, rfl⟩ |
    ⟨ar, ae, cs, cl, cy, rfl⟩ | ⟨rs, ao, cy, rfl⟩ | ⟨ar, ae, dc, rv, rc, cy, rfl⟩
  · unpack_step step_prepare at h with hc; right; left; simp_all
  · unpack_step step_retry at h; left; rfl
  · unpack_step step_attempt at h with hc; right; right; left; simp_all [Fenced] <;> omega
  · unpack_step step_reauthorize at h with hc; right; right; right; left; simp_all [Fenced] <;> omega
  · unpack_step step_accept at h with hc
    right; right; right; right; left; simp_all [Fenced]
    obtain ⟨-, -, hf, -, -, h3⟩ := hc
    refine ⟨by omega, ?_⟩
    rcases h3 with h3 | h3 | ⟨h3, -⟩ <;> simp [h3]
  · unpack_step step_complete at h with hc; right; right; right; right; right; left; simp_all [Fenced] <;> omega
  · unpack_step step_end at h with hc
    right; right; right; right; right; right; left
    have ⟨_, _, _, hf, h4, hrel, _, _, _, hl⟩ := hc
    refine ⟨rfl, rfl, rfl, rfl, by cases tf <;> simp, rfl, hf.1, by unfold Fenced at hf; omega, h4, hrel, fun hleg => ?_, rfl, rfl, rfl, rfl⟩
    rcases hl with hl | ⟨-, hl⟩
    · exact absurd hleg hl
    · unfold Leg at hleg; cases tf <;> simp at hl ⊢ <;> omega
  · unpack_step step_cancel at h with hc; right; right; right; right; right; right; right; simp_all
  · unpack_step step_retain at h; left; rfl
  · unpack_step step_exec at h; left; rfl
  · unpack_step step_authorize at h with hc; right; right; right; right; right; right; right; right; left; simp_all [Fenced] <;> omega
  · unpack_step step_full at h; left; rfl
  · unpack_step step_wrapUpWrite at h; left; rfl
  · unpack_step step_settle at h with hc; right; right; right; right; right; right; right; right; right; simp_all [Fenced] <;> omega
  · unpack_step step_terminateSettle at h with hc; right; right; right; right; right; right; right; right; right; simp_all
  · unpack_step step_takeoverSettle at h with hc; right; right; right; right; right; right; right; right; right; simp_all [Fenced] <;> omega

end KanderFormal.Proofs.Dispatch

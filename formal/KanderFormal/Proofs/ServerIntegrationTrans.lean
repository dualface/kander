import KanderFormal.Proofs.ServerIntegrationEv

namespace KanderFormal.Proofs.ServerIntegration

open KanderFormal KanderFormal.Machines.ServerIntegration KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

inductive Trans (x : It) : It → Prop where
  | keep : Trans x x
  | renew (hs : x.st = 1) : Trans x { x with live := true }
  | expire (hl : x.live = true) : Trans x { x with live := false }
  | claim (pu ag : Nat) (ct : Bool) (hv : ¬Valid x) (hpu : pu ≠ 0) :
      Trans x ⟨1, x.gen + 1, x.rev + 1, true, 1, pu, ct, ag, false⟩
  | pushing (ob : Bool) (hs : x.st = 1) (hr : x.rev ≠ 0) (hph : x.ph = 1)
      (hct : x.ct = false) : Trans x { x with ph := 2, rev := x.rev + 1, ob := ob }
  | confirm (hs : x.st = 1) (hr : x.rev ≠ 0) (hph : (x.ph = 1 ∧ x.ct = true) ∨ x.ph = 2) :
      Trans x { x with st := 3, ph := 3, live := false, rev := x.rev + 1, ob := true }
  | release (ob : Bool) (hs : x.st = 1) (hr : x.rev ≠ 0) :
      Trans x ⟨3, x.gen, x.rev + 1, false, (if x.ph = 2 then 5 else 4), x.pu, x.ct, x.au, ob⟩

theorem ite_ne_none {c : Prop} [Decidable c] {α : Type} {v : α} (h : (if c then some v else none) ≠ none) : c :=
  ite_ne_none_iff.mp h

def Ev.bumpsRev : Ev → Prop
  | .claim .. | .pushing .. | .confirm .. | .release .. => True
  | _ => False

def Ev.isClaim : Ev → Prop
  | .claim .. => True
  | _ => False

def Ev.res (x : It) : Ev → It → Prop
  | .claim _ _ _ _ _ _ _ ag pu ct, y => y = ⟨1, x.gen + 1, x.rev + 1, true, 1, pu, ct, ag, false⟩
  | .renew .., y => y = { x with live := true }
  | .pushing _ _ _ _ _ _ _ _ _ _ _ os, y => y = { x with ph := 2, rev := x.rev + 1, ob := os }
  | .confirm .., y => y = { x with st := 3, ph := 3, live := false, rev := x.rev + 1, ob := true }
  | .release _ _ _ _ _ _ _ _ os, y =>
    y = ⟨3, x.gen, x.rev + 1, false, (if x.ph = 2 then 5 else 4), x.pu, x.ct, x.au, os⟩
  | .expire, y => y = { x with live := false }
  | .startup, y => y = { x with live := true }
  | _, y => y = x

theorem accepted_trans {p : Params} {x : It} {s' : State} {v : Ev}
    (h : step M p (enc x) v.toEvent = some s') : ∃ y, s' = enc y ∧ Trans x y ∧ v.res x y := by
  cases v <;> simp only [Ev.toEvent] at h
  · rw [step_claim] at h; obtain ⟨⟨_, _, _, _, _, _, hv, _, _, _, _, _, _, _, hpu⟩, rfl⟩ := ite_some_enc h
    exact ⟨_, rfl, .claim _ _ _ hv hpu, rfl⟩
  · rw [step_claimGuard] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_require] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_requireOwner] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_renew] at h; obtain ⟨⟨_, _, _, ⟨_, hs, _, _, _⟩, _⟩, rfl⟩ := ite_some_enc h
    exact ⟨_, rfl, .renew hs, rfl⟩
  · rw [step_check] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_checkOwner] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_pushing] at h
    obtain ⟨⟨_, _, _, _, _, ⟨_, hs, _, _, _⟩, _, her, hne, _, hct, hph, _⟩, rfl⟩ := ite_some_enc h
    exact ⟨_, rfl, .pushing _ hs (her ▸ hne) hph hct, rfl⟩
  · rw [step_confirm] at h
    obtain ⟨⟨_, _, _, _, _, ⟨_, hs, _, _, _⟩, _, her, hne, _, hph, _⟩, rfl⟩ := ite_some_enc h
    exact ⟨_, rfl, .confirm hs (her ▸ hne) hph, rfl⟩
  · rw [step_release] at h
    obtain ⟨⟨_, _, _, _, ⟨_, hs, _, _, _⟩, her, hne, _⟩, rfl⟩ := ite_some_enc h
    exact ⟨_, rfl, .release _ hs (her ▸ hne), rfl⟩
  · rw [step_guard] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_guardRelease] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_completion] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_wrapUp] at h; obtain ⟨_, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .keep, rfl⟩
  · rw [step_expire] at h; obtain ⟨hl, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .expire hl, rfl⟩
  · rw [step_startup] at h; obtain ⟨hs, rfl⟩ := ite_some_enc h; exact ⟨_, rfl, .renew hs, rfl⟩

theorem accepted_trans' {p : Params} {x : It} {s' : State} {e : Event}
    (h : step M p (enc x) e = some s') : ∃ v : Ev, e = v.toEvent ∧ ∃ y, s' = enc y ∧ Trans x y ∧ v.res x y := by
  obtain ⟨v, rfl⟩ := accepted_ev h
  exact ⟨v, rfl, accepted_trans h⟩

end KanderFormal.Proofs.ServerIntegration

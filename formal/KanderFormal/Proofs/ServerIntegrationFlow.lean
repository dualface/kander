import KanderFormal.Proofs.ServerIntegration

namespace KanderFormal.Proofs.ServerIntegration

open KanderFormal KanderFormal.Machines.ServerIntegration KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem pushing_spec (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm om os : Bool) :
    step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, natV er, boolV rm, boolV om, boolV os]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ er ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
        Owner x hdr g tg client ∧ Actor x al ag ae ac ∧ er = x.rev ∧ er ≠ 0 ∧ rm = true ∧ x.ct = false ∧
        x.ph = 1 ∧ om = true := by
  rw [step_pushing, ite_ne_none_iff]

theorem pushing_result (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm om os : Bool) {s' : State}
    (h : step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, natV er, boolV rm, boolV om, boolV os]⟩ = some s') :
    s' = enc { x with ph := 2, rev := x.rev + 1, ob := os } := by
  rw [step_pushing] at h
  exact (ite_some_enc h).2

theorem pushing_refused (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm om os : Bool) (h : x.ct = true ∨ x.ph ≠ 1 ∨ om = false) :
    step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, natV er, boolV rm, boolV om, boolV os]⟩ = none := by
  rw [step_pushing]; apply ite_none
  intro ⟨_, _, _, _, _, _, _, _, _, _, h11, h12, h13⟩
  rcases h with h | h | h <;> simp_all

theorem confirm_spec (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm os oa ee : Bool) :
    step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, natV er, boolV rm, boolV os, boolV oa, boolV ee]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ er ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
        Owner x hdr g tg client ∧ Actor x al ag ae ac ∧ er = x.rev ∧ er ≠ 0 ∧ rm = true ∧
        ((x.ph = 1 ∧ x.ct = true) ∨ x.ph = 2) ∧ os = true ∧ oa = true ∧ ee = true := by
  rw [step_confirm, ite_ne_none_iff]

theorem confirm_result (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm os oa ee : Bool) {s' : State}
    (h : step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, natV er, boolV rm, boolV os, boolV oa, boolV ee]⟩ = some s') :
    s' = enc { x with st := 3, ph := 3, live := false, rev := x.rev + 1, ob := true } := by
  rw [step_confirm] at h
  exact (ite_some_enc h).2

theorem confirm_refused (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm os oa ee : Bool)
    (h : ¬((x.ph = 1 ∧ x.ct = true) ∨ x.ph = 2) ∨ os = false ∨ oa = false ∨ ee = false) :
    step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, natV er, boolV rm, boolV os, boolV oa, boolV ee]⟩ = none := by
  rw [step_confirm]; apply ite_none
  intro ⟨_, _, _, _, _, _, _, _, _, _, h11, h12, h13, h14⟩
  rcases h with h | h | h | h <;> simp_all

theorem release_spec (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat)
    (rm de oe os : Bool) :
    step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV rm, boolV de,
      boolV oe, boolV os]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ er ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
        Owner x hdr g tg client ∧ er = x.rev ∧ er ≠ 0 ∧ rm = true ∧ de = true ∧ (oe = true ∨ os = true) := by
  rw [step_release, ite_ne_none_iff]

theorem release_result (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat)
    (rm de oe os : Bool) {s' : State}
    (h : step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV rm, boolV de,
      boolV oe, boolV os]⟩ = some s') :
    s' = enc ⟨3, x.gen, x.rev + 1, false, (if x.ph = 2 then 5 else 4), x.pu, x.ct, x.au, os⟩ := by
  rw [step_release] at h
  exact (ite_some_enc h).2

theorem release_refused (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat)
    (rm os : Bool) :
    (∀ oe, step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV rm,
      boolV false, boolV oe, boolV os]⟩ = none) ∧
    (step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV rm,
      boolV true, boolV false, boolV false]⟩ = none) :=
  ⟨fun _ => by rw [step_release]; apply ite_none; intro c; simp at c,
   by rw [step_release]; apply ite_none; intro c; simp at c⟩

theorem refused_unchanged (p : Params) (s : State) (e : Event) (h : step M p s e = none) :
    run M p s e = (s, false) := by
  simp [run, h]

structure Props (x : It) : Prop where
  noneGen : x.st = 0 ↔ x.gen = 0
  noneRev : x.st = 0 ↔ x.rev = 0
  genRev : x.gen ≤ x.rev
  notLost : x.st ≠ 2 ∧ x.st ≠ 4
  noneClean : x.st = 0 → x.live = false ∧ x.ph = 0 ∧ x.pu = 0 ∧ x.ct = false ∧ x.au = 0 ∧ x.ob = false
  activePhase : x.st = 1 ↔ (x.ph = 1 ∨ x.ph = 2)
  releasedPhase : x.st = 3 ↔ (x.ph = 3 ∨ x.ph = 4 ∨ x.ph = 5)
  releasedDead : x.st = 3 → x.live = false
  integratedObs : x.ph = 3 → x.ob = true
  pushingPush : x.ph = 2 → x.ct = false
  purposeSet : x.st ≠ 0 → x.pu ≠ 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, 0, 0, false, 0, 0, false, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem props_step {x y : It} (P : Props x) (ht : Trans x y) : Props y := by
  obtain ⟨a1, a2, a3, a4, a5, a6, a7, a8, a9, a10, a11⟩ := P
  cases ht with
  | keep => exact ⟨a1, a2, a3, a4, a5, a6, a7, a8, a9, a10, a11⟩
  | renew hs =>
    refine ⟨a1, a2, a3, a4, ?_, a6, a7, ?_, a9, a10, a11⟩ <;> simp_all
  | expire hl =>
    refine ⟨a1, a2, a3, a4, ?_, a6, a7, ?_, a9, a10, a11⟩ <;> simp_all
  | claim pu ag ct hv hpu =>
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> simp_all
  | pushing ob hs hr hph hct =>
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> simp_all <;> omega
  | confirm hs hr hph =>
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> simp_all <;> omega
  | release ob hs hr =>
    by_cases hp : x.ph = 2 <;> refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> simp_all <;> omega

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -⟩ := shape hc
  obtain ⟨v, rfl, y, hy, ht, -⟩ := accepted_trans' h
  intro z hz
  obtain rfl := enc_inj (hz ▸ hy)
  exact props_step (hp x rfl) ht

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_valid {p : Params} {x : It} (hr : Reachable M p (enc x)) (hv : Valid x) :
    (x.ph = 1 ∨ x.ph = 2) ∧ 0 < x.gen ∧ 0 < x.rev := by
  have P := (reachable_inv hr).2 x rfl
  obtain ⟨h1, -⟩ := hv
  have := P.noneGen; have := P.noneRev
  refine ⟨P.activePhase.1 h1, ?_, ?_⟩ <;> omega

theorem reachable_ended_released {p : Params} {x : It} (hr : Reachable M p (enc x))
    (h : x.ph = 3 ∨ x.ph = 4 ∨ x.ph = 5) : x.st = 3 ∧ x.live = false ∧ ¬Valid x := by
  have P := (reachable_inv hr).2 x rfl
  have h3 := P.releasedPhase.2 h
  exact ⟨h3, P.releasedDead h3, fun ⟨a, _⟩ => by omega⟩

theorem reachable_integrated_obs {p : Params} {x : It} (hr : Reachable M p (enc x)) (h : x.ph = 3) :
    x.ob = true := ((reachable_inv hr).2 x rfl).integratedObs h

theorem trans_phase_flow {x y : It} (P : Props x) (ht : Trans x y) :
    (y.gen = x.gen + 1 ∧ y.ph = 1) ∨ y.ph = x.ph ∨ (x.ph = 1 ∧ (y.ph = 2 ∨ y.ph = 3 ∨ y.ph = 4)) ∨
      (x.ph = 2 ∧ (y.ph = 3 ∨ y.ph = 5)) := by
  have hap := P.activePhase
  cases ht with
  | keep | renew | expire | claim => simp
  | pushing _ _ _ hph _ => simp [hph]
  | confirm _ _ hph =>
    rcases hph with ⟨h1, -⟩ | h2
    · simp [h1]
    · simp [h2]
  | release _ hs _ => have := hap.1 hs; by_cases hp : x.ph = 2 <;> simp_all <;> omega

theorem phase_flow {p : Params} {x y : It} {e : Event} {s' : State} (hr : Reachable M p (enc x))
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    (y.gen = x.gen + 1 ∧ y.ph = 1) ∨ y.ph = x.ph ∨ (x.ph = 1 ∧ (y.ph = 2 ∨ y.ph = 3 ∨ y.ph = 4)) ∨
      (x.ph = 2 ∧ (y.ph = 3 ∨ y.ph = 5)) := by
  obtain ⟨_, -, z, hz, ht, -⟩ := accepted_trans' h
  obtain rfl := enc_inj (hy ▸ hz)
  exact trans_phase_flow ((reachable_inv hr).2 x rfl) ht

theorem terminal_frozen {p : Params} {x y : It} {e : Event} {s' : State} (hr : Reachable M p (enc x))
    (hph : x.ph = 3 ∨ x.ph = 4 ∨ x.ph = 5) (h : step M p (enc x) e = some s') (hy : s' = enc y)
    (hn : y.gen = x.gen) : y = x := by
  have P := (reachable_inv hr).2 x rfl
  have h3 := P.releasedPhase.2 hph
  have hd := P.releasedDead h3
  obtain ⟨_, -, z, hz, ht, -⟩ := accepted_trans' h
  obtain rfl := enc_inj (hy ▸ hz)
  cases ht with
  | keep => rfl
  | expire _ => simp_all
  | claim => simp at hn
  | renew hs => omega
  | pushing _ hs _ _ _ => omega
  | confirm hs _ _ => omega
  | release _ hs _ => omega

theorem terminal_keeps_counters {p : Params} {x y : It} {e : Event} {s' : State} (hr : Reachable M p (enc x))
    (hph : x.ph = 3 ∨ x.ph = 4 ∨ x.ph = 5) (h : step M p (enc x) e = some s') (hy : s' = enc y)
    (hn : y.gen = x.gen) : y.rev = x.rev := by
  rw [terminal_frozen hr hph h hy hn]

theorem renew_lapsed_keeps_gen (p : Params) (x : It) (hst : x.st = 1) (hg : x.gen ≤ p "maxGen")
    (hag : x.au ≤ p "maxAuth") :
    step M p (enc { x with live := false }) ⟨"renew", [boolV true, natV x.gen, natV x.gen, boolV true,
      boolV true, natV x.au, boolV true, boolV true, boolV true]⟩ = some (enc { x with live := true }) := by
  rw [step_renew]; simp [Owner, Actor, hst, hg, hag]

theorem startup_spec (p : Params) (x : It) {s' : State} (h : step M p (enc x) ⟨"startup", []⟩ = some s') :
    x.st = 1 ∧ s' = enc { x with live := true } := by
  rw [step_startup] at h
  exact ite_some_enc h

theorem reachable_not_lapsed {p : Params} {x : It} (hr : Reachable M p (enc x)) : x.st ≠ 4 :=
  ((reachable_inv hr).2 x rfl).notLost.2

end KanderFormal.Proofs.ServerIntegration

import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ServerClaim

namespace KanderFormal.Proofs.ServerClaim

open KanderFormal KanderFormal.Machines.ServerClaim KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := serverClaimMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Cl where
  held : Bool
  st : Nat
  gen : Nat
  live : Bool

def enc (x : Cl) : State :=
  [("held", boolV x.held), ("status", enumV x.st), ("gen", natV x.gen), ("live", boolV x.live)]

theorem enc_inj {x y : Cl} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.st < 6 ∧ x.gen ≤ p "maxGen" := by prove_shape

def Holder (x : Cl) (g tg : Nat) : Prop := x.st = 2 ∧ tg = x.gen ∧ g = x.gen

instance (x : Cl) (g tg : Nat) : Decidable (Holder x g tg) := by unfold Holder; infer_instance

def LeaseInvalid (x : Cl) (g tg : Nat) : Prop := x.st ≠ 2 ∨ tg = x.gen ∧ g ≠ x.gen

instance (x : Cl) (g tg : Nat) : Decidable (LeaseInvalid x g tg) := by unfold LeaseInvalid; infer_instance

def Valid (x : Cl) : Prop := x.st = 2 ∧ x.live = true

instance (x : Cl) : Decidable (Valid x) := by unfold Valid; infer_instance

theorem step_claim (p : Params) (x : Cl) (fresh : Bool) :
    step M p (enc x) ⟨"claim", [boolV fresh]⟩ =
      if x.held = false ∧ (x.st = 0 ∨ fresh = true) ∧ x.gen + 1 ≤ p "maxGen" then
        some (enc ⟨true, 2, x.gen + 1, true⟩) else none := by
  kander_step_simp [enc]

theorem step_renew (p : Params) (x : Cl) (g tg : Nat) :
    step M p (enc x) ⟨"renew", [natV g, natV tg]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x g tg then some (enc { x with live := true }) else none := by
  kander_step_simp [enc, Holder]
  ite_close

theorem step_write (p : Params) (x : Cl) (g tg : Nat) (terminate : Bool) :
    step M p (enc x) ⟨"write", [natV g, natV tg, boolV terminate]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ (Holder x g tg ∨ terminate = true ∧ LeaseInvalid x g tg) then
        some (enc x) else none := by
  kander_step_simp [enc, Holder, LeaseInvalid]
  ite_close

theorem step_leave (p : Params) (x : Cl) (g tg : Nat) (terminate : Bool) :
    step M p (enc x) ⟨"leave", [natV g, natV tg, boolV terminate]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ x.held = true ∧
          (Holder x g tg ∨ terminate = true ∧ LeaseInvalid x g tg) then
        some (enc ⟨false, if x.st = 0 then 0 else 4, x.gen, x.live⟩) else none := by
  by_cases h0 : x.st = 0 <;> kander_step_simp [enc, h0, Holder, LeaseInvalid] <;> ite_close

theorem step_release (p : Params) (x : Cl) (g tg : Nat) :
    step M p (enc x) ⟨"release", [natV g, natV tg]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x g tg then some (enc ⟨x.held, 3, x.gen, false⟩)
      else none := by
  kander_step_simp [enc, Holder]
  ite_close

theorem step_rollback (p : Params) (x : Cl) (g tg : Nat) :
    step M p (enc x) ⟨"rollback", [natV g, natV tg]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x g tg then some (enc ⟨false, 4, x.gen, x.live⟩)
      else none := by
  kander_step_simp [enc, Holder]
  ite_close

theorem step_takeover (p : Params) (x : Cl) (expected g tg : Nat)
    (fresh restart : Bool) :
    step M p (enc x) ⟨"takeover", [natV expected, boolV fresh, boolV restart, natV g, natV tg]⟩ =
      if expected ≤ p "maxGen" ∧ g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ x.held = true ∧ expected = x.gen ∧
          fresh = true ∧ (¬Valid x ∨ restart = true ∧ Holder x g tg) ∧ x.gen + 1 ≤ p "maxGen" then
        some (enc ⟨x.held, 2, x.gen + 1, true⟩) else none := by
  kander_step_simp [enc, Holder, Valid]
  ite_close

theorem step_expire (p : Params) (x : Cl) :
    step M p (enc x) ⟨"expire", []⟩ = if x.live = true then some (enc { x with live := false }) else none := by
  kander_step_simp [enc]

theorem step_pending (p : Params) (x : Cl) (moved : Bool) :
    step M p (enc x) ⟨"pending", [boolV moved]⟩ =
      if x.held = false ∧ x.gen + 1 ≤ p "maxGen" then some (enc ⟨moved, 1, x.gen + 1, false⟩) else none := by
  kander_step_simp [enc]

def reconciled (x : Cl) (owner : Bool) : Nat :=
  if x.st = 1 ∧ x.held = true ∧ owner = true then 2
  else if x.st = 1 ∨ x.st = 2 ∧ x.held = false then 4 else x.st

theorem step_reconcile (p : Params) (x : Cl) (hs : x.st < 6) (owner : Bool) :
    step M p (enc x) ⟨"reconcile", [boolV owner]⟩ =
      some (enc ⟨x.held, reconciled x owner, x.gen,
        x.live || (decide (x.st = 1) && x.held && owner)⟩) := by
  cases hh : x.held <;> cases owner <;> by_cases h1 : x.st = 1 <;> by_cases h2 : x.st = 2 <;>
    kander_step_simp [enc, hh, h1, h2, hs, reconciled]

theorem step_startup (p : Params) (x : Cl) :
    step M p (enc x) ⟨"startup", []⟩ = if x.st = 2 then some (enc { x with live := true }) else none := by
  kander_step_simp [enc]

def Standing (x : Cl) (g : Nat) : Prop := x.st = 2 ∧ x.gen = g

instance (x : Cl) (g : Nat) : Decidable (Standing x g) := by unfold Standing; infer_instance

theorem step_standing (p : Params) (x : Cl) (g : Nat) :
    step M p (enc x) ⟨"standing", [natV g]⟩ =
      if g ≤ p "maxGen" ∧ Standing x g then some (enc x) else none := by
  kander_step_simp [enc, Standing]
  ite_close

theorem step_audit (p : Params) (x : Cl) (expected : Nat) (fresh : Bool) :
    step M p (enc x) ⟨"audit", [natV expected, boolV fresh]⟩ =
      if expected ≤ p "maxGen" ∧ x.held = true ∧ expected = x.gen ∧ fresh = true ∧ x.st ≠ 1 ∧ ¬Valid x ∧
          x.gen + 1 ≤ p "maxGen" then
        some (enc ⟨x.held, 4, x.gen + 1, false⟩) else none := by
  kander_step_simp [enc, Valid]
  ite_close

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimEvent ∨ ev = renewEvent ∨ ev = writeEvent ∨ ev = leaveEvent ∨ ev = releaseEvent ∨
      ev = rollbackEvent ∨ ev = takeoverEvent ∨ ev = expireEvent ∨ ev = pendingEvent ∨ ev = reconcileEvent ∨
      ev = auditEvent ∨ ev = startupEvent ∨ ev = standingEvent := by
  simpa [serverClaimMachine] using h

theorem nat_arg {p : Params} {b : String} {v : Val} (h : Ty.conforms M p (.scalar (.nat b)) v = true) :
    ∃ n, v = natV n := by
  obtain ⟨n, rfl, -⟩ := conforms_nat h; exact ⟨n, rfl⟩

theorem holder_args {p : Params} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p holderArgs vs = some args) : ∃ g tg, vs = [natV g, natV tg] := by
  unpack_bindArgs h
  exact ⟨_, _, rfl⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ fr, e = ⟨"claim", [boolV fr]⟩) ∨ (∃ g tg, e = ⟨"renew", [natV g, natV tg]⟩) ∨
      (∃ g tg t, e = ⟨"write", [natV g, natV tg, boolV t]⟩) ∨
      (∃ g tg t, e = ⟨"leave", [natV g, natV tg, boolV t]⟩) ∨
      (∃ g tg, e = ⟨"release", [natV g, natV tg]⟩) ∨ (∃ g tg, e = ⟨"rollback", [natV g, natV tg]⟩) ∨
      (∃ ex fr rs g tg, e = ⟨"takeover", [natV ex, boolV fr, boolV rs, natV g, natV tg]⟩) ∨
      e = ⟨"expire", []⟩ ∨ (∃ m, e = ⟨"pending", [boolV m]⟩) ∨ (∃ o, e = ⟨"reconcile", [boolV o]⟩) ∨
      (∃ ex fr, e = ⟨"audit", [natV ex, boolV fr]⟩) ∨ e = ⟨"startup", []⟩ ∨ (∃ g, e = ⟨"standing", [natV g]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem holder_unique (p : Params) (x : Cl) {g1 tg1 g2 tg2 : Nat}
    (h1 : step M p (enc x) ⟨"write", [natV g1, natV tg1, boolV false]⟩ ≠ none)
    (h2 : step M p (enc x) ⟨"write", [natV g2, natV tg2, boolV false]⟩ ≠ none) :
    g1 = x.gen ∧ g2 = x.gen ∧ tg1 = x.gen ∧ tg2 = x.gen := by
  rw [step_write, ite_ne_none_iff] at h1 h2
  obtain ⟨-, -, ⟨-, ha2, ha3⟩ | ⟨ha, -⟩⟩ := h1
  · obtain ⟨-, -, ⟨-, hb2, hb3⟩ | ⟨hb, -⟩⟩ := h2
    · exact ⟨ha3, hb3, ha2, hb2⟩
    · cases hb
  · cases ha

theorem gen_monotone {p : Params} {x y : Cl} {e : Event} {s' : State} (hs : x.st < 6)
    (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    x.gen ≤ y.gen ∧ (e.name = "takeover" → y.gen = x.gen + 1) := by
  subst hy
  rcases accepted_cases h with ⟨fr, rfl⟩ | ⟨g, tg, rfl⟩ | ⟨g, tg, w, rfl⟩ | ⟨g, tg, t, rfl⟩ | ⟨g, tg, rfl⟩ |
    ⟨g, tg, rfl⟩ | ⟨ex, fr, rs, g, tg, rfl⟩ | rfl | ⟨m, rfl⟩ | ⟨o, rfl⟩ | ⟨ex, fr, rfl⟩ | rfl | ⟨g, rfl⟩
  · unpack_step step_claim at h; simp
  · unpack_step step_renew at h; simp
  · unpack_step step_write at h; simp
  · unpack_step step_leave at h; simp
  · unpack_step step_release at h; simp
  · unpack_step step_rollback at h; simp
  · unpack_step step_takeover at h; simp
  · unpack_step step_expire at h; simp
  · unpack_step step_pending at h; simp
  · rw [step_reconcile p x hs] at h; obtain rfl := enc_inj (Option.some.inj h).symm; simp
  · unpack_step step_audit at h; simp
  · unpack_step step_startup at h; simp
  · unpack_step step_standing at h; simp

theorem stale_holder_refused (p : Params) (x : Cl) (g tg : Nat)
    (h : g ≠ x.gen ∨ tg ≠ x.gen) :
    step M p (enc x) ⟨"renew", [natV g, natV tg]⟩ = none ∧
      step M p (enc x) ⟨"write", [natV g, natV tg, boolV false]⟩ = none ∧
      step M p (enc x) ⟨"release", [natV g, natV tg]⟩ = none ∧
      step M p (enc x) ⟨"rollback", [natV g, natV tg]⟩ = none ∧
      step M p (enc x) ⟨"leave", [natV g, natV tg, boolV false]⟩ = none := by
  have hh : ¬Holder x g tg := fun ⟨_, h2, h3⟩ => by omega
  exact ⟨by rw [step_renew]; simp [hh], by rw [step_write]; simp [hh], by rw [step_release]; simp [hh],
    by rw [step_rollback]; simp [hh], by rw [step_leave]; simp [hh]⟩

theorem stale_terminate_refused (p : Params) (x : Cl) (g tg : Nat)
    (hv : Valid x) (h : tg ≠ x.gen) (t : Bool) :
    step M p (enc x) ⟨"leave", [natV g, natV tg, boolV t]⟩ = none ∧
      step M p (enc x) ⟨"write", [natV g, natV tg, boolV t]⟩ = none := by
  have hh : ¬Holder x g tg := fun ⟨_, h2, _⟩ => h h2
  have hl : ¬LeaseInvalid x g tg := fun hl => by obtain ⟨h1, _⟩ := hv; rcases hl with hl | ⟨hl, -⟩ <;> contradiction
  exact ⟨by rw [step_leave]; simp [hh, hl], by rw [step_write]; simp [hh, hl]⟩

theorem stale_takeover_refused (p : Params) (x : Cl) (expected g tg : Nat)
    (fresh restart : Bool) (h : expected ≠ x.gen) :
    step M p (enc x) ⟨"takeover", [natV expected, boolV fresh, boolV restart, natV g, natV tg]⟩ = none := by
  rw [step_takeover]; simp [h]

structure Props (x : Cl) : Prop where
  validHeld : Valid x → x.held = true
  noneZero : x.st = 0 ↔ x.gen = 0
  pendingDead : x.st = 1 → x.live = false
  lapsedNever : x.st ≠ 5
  activeHeld : x.st = 2 → x.held = true

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨false, 0, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close [Valid]

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hs, hg⟩ := shape hc
  obtain ⟨P1, P2, P3, P4, P5⟩ := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨fr, rfl⟩ | ⟨g, tg, rfl⟩ | ⟨g, tg, w, rfl⟩ | ⟨g, tg, t, rfl⟩ | ⟨g, tg, rfl⟩ |
    ⟨g, tg, rfl⟩ | ⟨ex, fr, rs, g, tg, rfl⟩ | rfl | ⟨m, rfl⟩ | ⟨o, rfl⟩ | ⟨ex, fr, rfl⟩ | rfl | ⟨g, rfl⟩
  · unpack_step step_claim at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_renew at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_write at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_leave at h with hc; by_cases h0 : x.st = 0 <;> props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_release at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_rollback at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_takeover at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_expire at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_pending at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · rw [step_reconcile p x hs] at h; obtain rfl := enc_inj (Option.some.inj h).symm
    cases hh : x.held <;> cases o <;> by_cases h1 : x.st = 1 <;> by_cases h2 : x.st = 2 <;>
      props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_audit at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_startup at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]
  · unpack_step step_standing at h with hc; props_close [Valid, Holder, LeaseInvalid, reconciled]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_valid_held {p : Params} {x : Cl} (hr : Reachable M p (enc x)) (hv : Valid x) :
    x.held = true := ((reachable_inv hr).2 x rfl).validHeld hv

theorem audit_iff (p : Params) (x : Cl) (expected : Nat) (fresh : Bool) :
    step M p (enc x) ⟨"audit", [natV expected, boolV fresh]⟩ ≠ none ↔
      expected ≤ p "maxGen" ∧ x.held = true ∧ expected = x.gen ∧ fresh = true ∧ x.st ≠ 1 ∧ ¬Valid x ∧
        x.gen + 1 ≤ p "maxGen" := by
  rw [step_audit, ite_ne_none_iff]

theorem audit_result (p : Params) (x : Cl) (expected : Nat) (fresh : Bool) {s' : State}
    (h : step M p (enc x) ⟨"audit", [natV expected, boolV fresh]⟩ = some s') :
    s' = enc ⟨x.held, 4, x.gen + 1, false⟩ ∧ ¬Valid ⟨x.held, 4, x.gen + 1, false⟩ := by
  rw [step_audit] at h
  exact ⟨(ite_some_enc h).2, by simp [Valid]⟩

theorem audit_refused_valid (p : Params) (x : Cl) (expected : Nat) (fresh : Bool) (hv : Valid x) :
    step M p (enc x) ⟨"audit", [natV expected, boolV fresh]⟩ = none := by
  rw [step_audit]; exact ite_none fun hh => hh.2.2.2.2.2.1 hv

theorem audit_refused_stale (p : Params) (x : Cl) (expected : Nat) (fresh : Bool)
    (h : expected ≠ x.gen ∨ fresh = false) :
    step M p (enc x) ⟨"audit", [natV expected, boolV fresh]⟩ = none := by
  rw [step_audit]; apply ite_none; intro ⟨_, _, h1, h2, _⟩
  rcases h with h | h <;> simp_all

theorem renew_lapsed_keeps_gen (p : Params) (x : Cl) (hst : x.st = 2) (hg : x.gen ≤ p "maxGen") :
    step M p (enc { x with live := false }) ⟨"renew", [natV x.gen, natV x.gen]⟩ =
      some (enc { x with live := true }) := by
  rw [step_renew]; simp [Holder, hst, hg]

theorem taken_over_refused (p : Params) (x y : Cl) (ex g tg : Nat) (fr rs : Bool) {s' : State}
    (h : step M p (enc x) ⟨"takeover", [natV ex, boolV fr, boolV rs, natV g, natV tg]⟩ = some s')
    (hy : s' = enc y) (old : Nat) (ho : old = x.gen) :
    step M p (enc y) ⟨"renew", [natV old, natV old]⟩ = none ∧
      step M p (enc y) ⟨"write", [natV old, natV old, boolV false]⟩ = none := by
  subst hy
  unpack_step step_takeover at h
  obtain ⟨r1, r2, -⟩ := stale_holder_refused p ⟨x.held, 2, x.gen + 1, true⟩ old old (.inl (by simp; omega))
  exact ⟨r1, r2⟩

theorem startup_spec (p : Params) (x : Cl) {s' : State}
    (h : step M p (enc x) ⟨"startup", []⟩ = some s') :
    x.st = 2 ∧ s' = enc { x with live := true } := by
  rw [step_startup] at h
  exact ite_some_enc h

theorem reachable_not_lapsed {p : Params} {x : Cl} (hr : Reachable M p (enc x)) : x.st ≠ 5 :=
  ((reachable_inv hr).2 x rfl).lapsedNever

theorem standing_iff_write (p : Params) (x : Cl) (g : Nat) (hg : g ≤ p "maxGen") :
    step M p (enc x) ⟨"standing", [natV g]⟩ ≠ none ↔
      step M p (enc x) ⟨"write", [natV g, natV g, boolV false]⟩ ≠ none := by
  rw [step_standing, step_write, ite_ne_none_iff, ite_ne_none_iff]
  simp only [Standing, Holder, hg, true_and, Bool.false_eq_true, false_and, or_false, and_self, eq_comm]

theorem standing_unique (p : Params) (x : Cl) {g1 g2 : Nat}
    (h1 : step M p (enc x) ⟨"standing", [natV g1]⟩ ≠ none)
    (h2 : step M p (enc x) ⟨"standing", [natV g2]⟩ ≠ none) : g1 = g2 := by
  rw [step_standing, ite_ne_none_iff] at h1 h2
  exact h1.2.2.symm.trans h2.2.2

end KanderFormal.Proofs.ServerClaim

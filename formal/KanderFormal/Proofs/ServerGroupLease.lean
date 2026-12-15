import KanderFormal.Proofs.ServerGroupLeaseSteps

namespace KanderFormal.Proofs.ServerGroupLease

open KanderFormal KanderFormal.Machines.ServerGroupLease KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimEvent ∨ ev = renewEvent ∨ ev = observeEvent ∨ ev = releaseEvent ∨ ev = requireEvent ∨
      ev = writeAfterEvent ∨ ev = recoverOwnedEvent ∨ ev = recoverLostEvent ∨ ev = expireEvent ∨
      ev = startupEvent ∨ ev = standingEvent := by
  simpa [serverGroupLeaseMachine] using h

theorem holder_args {p : Params} {rest : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (holderArgs ++ rest) vs = some args) :
    ∃ hdr g tg vs' args', vs = boolV hdr :: natV g :: natV tg :: vs' ∧ bindArgs M p rest vs' = some args' := by
  obtain ⟨hdr, _, _, rfl, h1⟩ := ProofKit.bool_cons h
  obtain ⟨g, _, _, rfl, -, h2⟩ := ProofKit.nat_cons h1
  obtain ⟨tg, vs3, a3, rfl, -, h3⟩ := ProofKit.nat_cons h2
  exact ⟨hdr, g, tg, vs3, a3, rfl, h3⟩

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    (∃ hdr g tg se sc ex ro de,
      e = ⟨"claim", [boolV hdr, natV g, natV tg, boolV se, boolV sc, natV ex, boolV ro, boolV de]⟩) ∨
    (∃ hdr g tg, e = ⟨"renew", [boolV hdr, natV g, natV tg]⟩) ∨
    (∃ hdr g tg st, e = ⟨"observe", [boolV hdr, natV g, natV tg, boolV st]⟩) ∨
    (∃ hdr g tg, e = ⟨"release", [boolV hdr, natV g, natV tg]⟩) ∨
    (∃ hdr g tg, e = ⟨"require", [boolV hdr, natV g, natV tg]⟩) ∨
    (∃ hdr g tg m, e = ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV m]⟩) ∨
    (∃ hdr g tg st cl m tk pe,
      e = ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV st, boolV cl, boolV m, boolV tk, boolV pe]⟩) ∨
    (∃ hdr g tg de un ok, e = ⟨"recoverLost", [boolV hdr, natV g, natV tg, boolV de, boolV un, boolV ok]⟩) ∨
    e = ⟨"expire", []⟩ ∨ e = ⟨"startup", []⟩ ∨ (∃ g, e = ⟨"standing", [natV g]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

theorem ite_ne_none {c : Prop} [Decidable c] {α : Type} {v : α} (h : (if c then some v else none) ≠ none) : c :=
  ite_ne_none_iff.mp h

theorem require_iff (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg := by
  rw [step_require, ite_ne_none_iff]

theorem holder_unique (p : Params) (x : Gl) {hdr1 g1 tg1 hdr2 g2 tg2 : _}
    (h1 : step M p (enc x) ⟨"require", [boolV hdr1, natV g1, natV tg1]⟩ ≠ none)
    (h2 : step M p (enc x) ⟨"require", [boolV hdr2, natV g2, natV tg2]⟩ ≠ none) :
    g1 = x.gen ∧ g2 = x.gen ∧ tg1 = x.gen ∧ tg2 = x.gen ∧ x.st = 1 := by
  obtain ⟨-, -, -, hs1, ht1, hg1⟩ := (require_iff ..).mp h1
  obtain ⟨-, -, -, -, ht2, hg2⟩ := (require_iff ..).mp h2
  exact ⟨hg1, hg2, ht1, ht2, hs1⟩

theorem holder_required (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    (step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg]⟩ ≠ none → Holder x hdr g tg) ∧
    (∀ st, step M p (enc x) ⟨"observe", [boolV hdr, natV g, natV tg, boolV st]⟩ ≠ none → Holder x hdr g tg) ∧
    (step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg]⟩ ≠ none → Holder x hdr g tg) ∧
    (∀ m, step M p (enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV m]⟩ ≠ none → Holder x hdr g tg) ∧
    (∀ st cl m tk pe, step M p (enc x)
      ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV st, boolV cl, boolV m, boolV tk, boolV pe]⟩ ≠ none →
        Holder x hdr g tg) ∧
    (∀ de un ok, step M p (enc x) ⟨"recoverLost", [boolV hdr, natV g, natV tg, boolV de, boolV un, boolV ok]⟩ ≠ none →
      Holder x hdr g tg) :=
  ⟨fun h => by rw [step_renew] at h; exact (ite_ne_none h).2.2,
   fun _ h => by rw [step_observe] at h; exact (ite_ne_none h).2.2,
   fun h => by rw [step_release] at h; exact (ite_ne_none h).2.2,
   fun _ h => by rw [step_writeAfter] at h; exact (ite_ne_none h).2.2.1,
   fun _ _ _ _ _ h => by rw [step_recoverOwned] at h; exact (ite_ne_none h).2.2.1,
   fun _ _ _ h => by rw [step_recoverLost] at h; exact (ite_ne_none h).2.2.1⟩

theorem gen_monotone {p : Params} {x y : Gl} {e : Event} {s' : State}
    (h : step M p (enc x) e = some s') (hy : s' = enc y) : x.gen ≤ y.gen := by
  subst hy
  rcases accepted_cases h with ⟨hdr, g, tg, se, sc, ex, ro, de, rfl⟩ | ⟨hdr, g, tg, rfl⟩ |
    ⟨hdr, g, tg, st, rfl⟩ | ⟨hdr, g, tg, rfl⟩ | ⟨hdr, g, tg, rfl⟩ | ⟨hdr, g, tg, m, rfl⟩ |
    ⟨hdr, g, tg, st, cl, m, tk, pe, rfl⟩ | ⟨hdr, g, tg, de, un, ok, rfl⟩ | rfl | rfl | ⟨g, rfl⟩
  · unpack_step step_claim at h; cases se <;> simp
  · unpack_step step_renew at h; simp
  · unpack_step step_observe at h; simp
  · unpack_step step_release at h; simp
  · unpack_step step_require at h; simp
  · unpack_step step_writeAfter at h; simp
  · unpack_step step_recoverOwned at h; simp
  · unpack_step step_recoverLost at h; simp
  · unpack_step step_expire at h; simp
  · unpack_step step_startup at h; simp
  · unpack_step step_standing at h; simp

theorem gen_change {p : Params} {x y : Gl} {e : Event} {s' : State}
    (h : step M p (enc x) e = some s') (hy : s' = enc y) (hne : y.gen ≠ x.gen) :
    ∃ hdr g tg sc ex ro de,
      e = ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro, boolV de]⟩ ∧
        y.gen = x.gen + 1 := by
  subst hy
  rcases accepted_cases h with ⟨hdr, g, tg, se, sc, ex, ro, de, rfl⟩ | ⟨hdr, g, tg, rfl⟩ |
    ⟨hdr, g, tg, st, rfl⟩ | ⟨hdr, g, tg, rfl⟩ | ⟨hdr, g, tg, rfl⟩ | ⟨hdr, g, tg, m, rfl⟩ |
    ⟨hdr, g, tg, st, cl, m, tk, pe, rfl⟩ | ⟨hdr, g, tg, de, un, ok, rfl⟩ | rfl | rfl | ⟨g, rfl⟩
  · unpack_step step_claim at h
    cases se
    · exact ⟨hdr, g, tg, sc, ex, ro, de, rfl, rfl⟩
    · exact absurd rfl hne
  · unpack_step step_renew at h; exact absurd rfl hne
  · unpack_step step_observe at h; exact absurd rfl hne
  · unpack_step step_release at h; exact absurd rfl hne
  · unpack_step step_require at h; exact absurd rfl hne
  · unpack_step step_writeAfter at h; exact absurd rfl hne
  · unpack_step step_recoverOwned at h; exact absurd rfl hne
  · unpack_step step_recoverLost at h; exact absurd rfl hne
  · unpack_step step_expire at h; exact absurd rfl hne
  · unpack_step step_startup at h; exact absurd rfl hne
  · unpack_step step_standing at h; exact absurd rfl hne

theorem claim_reuse_keeps (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat) (ro de : Bool) {s' : State}
    (h : step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV true, boolV sc, natV ex, boolV ro,
      boolV de]⟩ = some s') : s' = enc { x with live := true } := by
  rw [step_claim] at h
  obtain ⟨⟨-, -, -, hh⟩, rfl⟩ := ite_some_enc h
  simp only [ite_true] at hh
  obtain ⟨-, ⟨-, hs, -, -⟩, -⟩ := hh
  cases x; simp_all

theorem claim_same_exec_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro de : Bool) (hno : ¬(sc = true ∧ x.st = 1)) :
    step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV true, boolV sc, natV ex, boolV ro,
      boolV de]⟩ = none := by
  rw [step_claim]; apply ite_none
  intro ⟨_, _, _, hh⟩
  simp only [ite_true] at hh
  exact hno ⟨hh.1, hh.2.1.2.1⟩

theorem claim_reuse_needs_holder (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro de : Bool) {s' : State}
    (h : step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV true, boolV sc, natV ex, boolV ro,
      boolV de]⟩ = some s') : sc = true ∧ Holder x hdr g tg := by
  rw [step_claim] at h
  obtain ⟨⟨-, -, -, hh⟩, -⟩ := ite_some_enc h
  simp only [ite_true] at hh
  exact ⟨hh.1, hh.2.1⟩

theorem claim_takeover_spec (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro de : Bool) :
    step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro,
      boolV de]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ex ≤ p "maxGen" ∧ ¬Valid x ∧ ex = x.gen ∧ ro = true ∧
        (x.st = 0 ∨ de = true) ∧ x.gen + 1 ≤ p "maxGen" := by
  rw [step_claim, ite_ne_none_iff]
  simp

theorem claim_takeover_result (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro de : Bool) {s' : State}
    (h : step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro,
      boolV de]⟩ = some s') : s' = enc ⟨1, x.gen + 1, true⟩ := by
  rw [step_claim] at h
  exact (ite_some_enc h).2

theorem claim_room_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat) (de : Bool) :
    step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV false,
      boolV de]⟩ = none := by
  rw [step_claim]; apply ite_none; intro ⟨_, _, _, hh⟩; simp at hh

theorem claim_decision_needed (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro : Bool) (hx : x.st ≠ 0) :
    step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro,
      boolV false]⟩ = none := by
  rw [step_claim]; apply ite_none; intro ⟨_, _, _, hh⟩; simp at hh; omega

theorem claim_valid_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro de : Bool) (hv : Valid x) :
    step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro,
      boolV de]⟩ = none := by
  rw [step_claim]; apply ite_none; intro ⟨_, _, _, hh⟩
  simp only [Bool.false_eq_true, ite_false] at hh
  exact hh.1 hv

theorem observe_stopped_spec (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) {s' : State}
    (h : step M p (enc x) ⟨"observe", [boolV hdr, natV g, natV tg, boolV true]⟩ = some s') :
    Holder x hdr g tg ∧ s' = enc ⟨2, x.gen, false⟩ := by
  rw [step_observe] at h
  obtain ⟨hc, rfl⟩ := ite_some_enc h
  exact ⟨hc.2.2, rfl⟩

theorem observe_other_keeps (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) {s' : State}
    (h : step M p (enc x) ⟨"observe", [boolV hdr, natV g, natV tg, boolV false]⟩ = some s') : s' = enc x := by
  rw [step_observe] at h
  exact (ite_some_enc h).2

theorem release_spec (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) {s' : State}
    (h : step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg]⟩ = some s') :
    Holder x hdr g tg ∧ s' = enc { x with st := 3 } := by
  rw [step_release] at h
  obtain ⟨hc, rfl⟩ := ite_some_enc h
  exact ⟨hc.2.2, rfl⟩

theorem ended_refuses_holder (p : Params) (y : Gl) (hy : y.st = 2 ∨ y.st = 3) (hdr : Bool) (g tg : Nat) :
    step M p (enc y) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none := by
  rw [step_require]; apply ite_none; intro ⟨_, _, _, hs, _⟩; omega

theorem write_after_spec (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (m : Bool) :
    step M p (enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV m]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg ∧ m = true := by
  rw [step_writeAfter, ite_ne_none_iff]

theorem write_after_members_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    step M p (enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV false]⟩ = none := by
  rw [step_writeAfter]; apply ite_none; intro hh; simp at hh

theorem stale_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (h : g ≠ x.gen ∨ tg ≠ x.gen) :
    step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none ∧
    (∀ m, step M p (enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV m]⟩ = none) ∧
    step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg]⟩ = none ∧
    (∀ st, step M p (enc x) ⟨"observe", [boolV hdr, natV g, natV tg, boolV st]⟩ = none) ∧
    step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg]⟩ = none := by
  have hh : ¬Holder x hdr g tg := fun ⟨_, _, h2, h3⟩ => by omega
  exact ⟨by rw [step_require]; exact ite_none fun c => hh c.2.2,
    fun _ => by rw [step_writeAfter]; exact ite_none fun c => hh c.2.2.1,
    by rw [step_renew]; exact ite_none fun c => hh c.2.2,
    fun _ => by rw [step_observe]; exact ite_none fun c => hh c.2.2,
    by rw [step_release]; exact ite_none fun c => hh c.2.2⟩

theorem recover_owned_spec (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (st cl m tk pe : Bool) :
    step M p (enc x) ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV st, boolV cl, boolV m, boolV tk,
      boolV pe]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg ∧ st = true ∧
        (cl = false ∨ m = true ∧ tk = true) ∧ pe = false := by
  rw [step_recoverOwned, ite_ne_none_iff]

theorem recover_owned_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) :
    (∀ cl m tk pe, step M p (enc x) ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV false, boolV cl, boolV m,
      boolV tk, boolV pe]⟩ = none) ∧
    (∀ st tk pe, step M p (enc x) ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV st, boolV true, boolV false,
      boolV tk, boolV pe]⟩ = none) ∧
    (∀ st m pe, step M p (enc x) ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV st, boolV true, boolV m,
      boolV false, boolV pe]⟩ = none) ∧
    (∀ st cl m tk, step M p (enc x) ⟨"recoverOwned", [boolV hdr, natV g, natV tg, boolV st, boolV cl, boolV m,
      boolV tk, boolV true]⟩ = none) := by
  refine ⟨fun _ _ _ _ => ?_, fun _ _ _ => ?_, fun _ _ _ => ?_, fun _ _ _ _ => ?_⟩ <;>
    (rw [step_recoverOwned]; apply ite_none; intro c; simp_all)

theorem recover_lost_spec (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (de un ok : Bool) :
    step M p (enc x) ⟨"recoverLost", [boolV hdr, natV g, natV tg, boolV de, boolV un, boolV ok]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Holder x hdr g tg ∧ de = true ∧ un = true ∧ ok = true := by
  rw [step_recoverLost, ite_ne_none_iff]

structure Props (x : Gl) : Prop where
  noneZero : x.st = 0 ↔ x.gen = 0
  noneDead : x.st = 0 → x.live = false
  lapsedNever : x.st ≠ 4

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hs, hg⟩ := shape hc
  have P := hp x rfl
  have ⟨P1, P2, P3⟩ := P
  intro y hy; subst hy
  rcases accepted_cases h with ⟨hdr, g, tg, se, sc, ex, ro, de, rfl⟩ | ⟨hdr, g, tg, rfl⟩ |
    ⟨hdr, g, tg, st, rfl⟩ | ⟨hdr, g, tg, rfl⟩ | ⟨hdr, g, tg, rfl⟩ | ⟨hdr, g, tg, m, rfl⟩ |
    ⟨hdr, g, tg, st, cl, m, tk, pe, rfl⟩ | ⟨hdr, g, tg, de, un, ok, rfl⟩ | rfl | rfl | ⟨g, rfl⟩
  · unpack_step step_claim at h with hc
    cases se
    · props_close
    · obtain ⟨-, -, -, -, ⟨-, hs1, -, -⟩, -⟩ := hc; props_close
  · unpack_step step_renew at h with hc
    obtain ⟨-, -, ⟨-, hs1, -, -⟩⟩ := hc; props_close
  · unpack_step step_observe at h with hc
    obtain ⟨-, -, ⟨-, hs1, -, -⟩⟩ := hc; cases st <;> props_close
  · unpack_step step_release at h with hc
    obtain ⟨-, -, ⟨-, hs1, -, -⟩⟩ := hc; props_close
  · unpack_step step_require at h; exact P
  · unpack_step step_writeAfter at h; exact P
  · unpack_step step_recoverOwned at h; exact P
  · unpack_step step_recoverLost at h; exact P
  · unpack_step step_expire at h; exact ⟨P1, fun _ => rfl, P3⟩
  · unpack_step step_startup at h with hs1; props_close
  · unpack_step step_standing at h; exact P

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_valid_gen {p : Params} {x : Gl} (hr : Reachable M p (enc x)) (hv : Valid x) : 0 < x.gen := by
  have := ((reachable_inv hr).2 x rfl).noneZero
  obtain ⟨h1, -⟩ := hv
  omega

theorem renew_lapsed_keeps_gen (p : Params) (x : Gl) (hst : x.st = 1) (hg : x.gen ≤ p "maxGen") :
    step M p (enc { x with live := false }) ⟨"renew", [boolV true, natV x.gen, natV x.gen]⟩ =
      some (enc { x with live := true }) := by
  rw [step_renew]; simp [Holder, hst, hg]

theorem taken_over_refused (p : Params) (x : Gl) (hdr : Bool) (g tg : Nat) (sc : Bool) (ex : Nat)
    (ro de : Bool) {s' : State}
    (h : step M p (enc x) ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro,
      boolV de]⟩ = some s') (hdr' : Bool) :
    step M p s' ⟨"renew", [boolV hdr', natV x.gen, natV x.gen]⟩ = none ∧
      step M p s' ⟨"require", [boolV hdr', natV x.gen, natV x.gen]⟩ = none := by
  rw [claim_takeover_result p x hdr g tg sc ex ro de h]
  obtain ⟨r1, -, r3, -⟩ := stale_refused p ⟨1, x.gen + 1, true⟩ hdr' x.gen x.gen (.inl (by simp))
  exact ⟨r3, r1⟩

theorem startup_spec (p : Params) (x : Gl) {s' : State} (h : step M p (enc x) ⟨"startup", []⟩ = some s') :
    x.st = 1 ∧ s' = enc { x with live := true } := by
  rw [step_startup] at h
  exact ite_some_enc h

theorem reachable_not_lapsed {p : Params} {x : Gl} (hr : Reachable M p (enc x)) : x.st ≠ 4 :=
  ((reachable_inv hr).2 x rfl).lapsedNever

theorem standing_iff_require (p : Params) (x : Gl) (g : Nat) (hg : g ≤ p "maxGen") :
    step M p (enc x) ⟨"standing", [natV g]⟩ ≠ none ↔
      step M p (enc x) ⟨"require", [boolV true, natV g, natV g]⟩ ≠ none := by
  rw [step_standing, step_require, ite_ne_none_iff, ite_ne_none_iff]
  simp only [Standing, Holder, hg, true_and, and_self, eq_comm]

theorem standing_unique (p : Params) (x : Gl) {g1 g2 : Nat}
    (h1 : step M p (enc x) ⟨"standing", [natV g1]⟩ ≠ none)
    (h2 : step M p (enc x) ⟨"standing", [natV g2]⟩ ≠ none) : g1 = g2 := by
  rw [step_standing] at h1 h2
  exact (ite_ne_none h1).2.2.symm.trans (ite_ne_none h2).2.2

end KanderFormal.Proofs.ServerGroupLease

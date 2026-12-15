import KanderFormal.Proofs.CoordinatorMemberCases

namespace KanderFormal.Proofs.CoordinatorMember

open KanderFormal KanderFormal.Machines.CoordinatorMember KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (z : Mb) : Prop where
  confirmed : z.confirmed = true → Finished z.col

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ z, s = enc z → Props z

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun z hz => ?_⟩
  have : z = ⟨0, 0, 0, 0, false, false⟩ := enc_inj (hz.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨z, rfl, hx⟩ := shape hc
  obtain ⟨P1⟩ := hp z rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨nc, nr, nt, nd, cs, ok, mi, rfl⟩ | ⟨nc, nr, cs, rfl⟩ |
    ⟨nc, nr, nt, nd, hr, cs, ok, mi, rfl⟩ | rfl | ⟨cc, nr, nt, nd, ok, rfl⟩ | ⟨cc, nr, tr, nt, dr, nd, rfl⟩
  · unpack_step step_accept p z hx at h; props_close
  · unpack_step step_acceptConfirmed p z hx at h with hg; exact ⟨fun _ => hg.2.2.2.1⟩
  · unpack_step step_acceptTerminal p z hx at h with hg
    exact ⟨fun _ => by rcases hg.2.2.2.2.2.2.1 with h | h <;> simp [h, Finished]⟩
  · rw [step_block p z hx] at h; obtain rfl := enc_inj (Option.some.inj h).symm; exact ⟨P1⟩
  · unpack_step step_recoverReset p z hx at h; props_close
  · unpack_step step_recoverConfirm p z hx at h with hg; exact ⟨fun _ => hg.2.2.2.2.2⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_props {p : Params} {z : Mb} (hr : Reachable M p (enc z)) : Props z := (reachable_inv hr).2 z rfl

theorem reachable_confirmed_finished {p : Params} {z : Mb} (hr : Reachable M p (enc z)) (hc : z.confirmed = true) :
    Finished z.col := (reachable_props hr).confirmed hc

theorem reachable_fits {p : Params} {z : Mb} (hr : Reachable M p (enc z)) : Fits p z := by
  obtain ⟨z', hz, h⟩ := shape (reachable_inv hr).1
  obtain rfl := enc_inj hz; exact h

theorem block_keeps_mirror (p : Params) (z : Mb) (hz : Fits p z) :
    step M p (enc z) ⟨"block", []⟩ = some (enc { z with blocked := true }) := step_block p z hz

theorem accept_clears_block {p : Params} {z y : Mb} {s' : State} {e : Event} (hz : Fits p z)
    (h : step M p (enc z) e = some s') (hy : s' = enc y)
    (hacc : (∃ nc nr nt nd cs ok mi,
        e = ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩) ∨
      (∃ nc nr cs, e = ⟨"acceptConfirmed", [enumV nc, natV nr, boolV cs]⟩) ∨
      (∃ nc nr nt nd hr cs ok mi,
        e = ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok, boolV mi]⟩)) :
    y.blocked = false := by
  subst hy
  rcases hacc with ⟨nc, nr, nt, nd, cs, ok, mi, rfl⟩ | ⟨nc, nr, cs, rfl⟩ | ⟨nc, nr, nt, nd, hr, cs, ok, mi, rfl⟩
  · unpack_step step_accept p z hz at h; rfl
  · unpack_step step_acceptConfirmed p z hz at h; rfl
  · unpack_step step_acceptTerminal p z hz at h; rfl

def runAll (p : Params) (ss : List State) (es : List Event) : List State :=
  List.zipWith (fun s e => (run M p s e).1) ss es

theorem member_isolated (p : Params) (ss : List State) (es : List Event) (i j : Nat) (hij : i ≠ j) (e' : Event) :
    (runAll p ss es)[i]? = (runAll p ss (es.set j e'))[i]? := by
  simp [runAll, List.getElem?_zipWith, List.getElem?_set_ne (Ne.symm hij)]

theorem member_step (p : Params) (ss : List State) (es : List Event) (i : Nat) (s : State) (e : Event)
    (hs : ss[i]? = some s) (he : es[i]? = some e) : (runAll p ss es)[i]? = some (run M p s e).1 := by
  simp [runAll, List.getElem?_zipWith, hs, he]

theorem accept_monotone {p : Params} {z y : Mb} {s' : State} {e : Event} (hz : Fits p z)
    (h : step M p (enc z) e = some s') (hy : s' = enc y)
    (hacc : (∃ nc nr nt nd cs ok mi,
        e = ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩) ∨
      (∃ nc nr cs, e = ⟨"acceptConfirmed", [enumV nc, natV nr, boolV cs]⟩) ∨
      (∃ nc nr nt nd hr cs ok mi,
        e = ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok, boolV mi]⟩)) :
    z.rev ≤ y.rev ∧ z.tseq ≤ y.tseq := by
  subst hy
  rcases hacc with ⟨nc, nr, nt, nd, cs, ok, mi, rfl⟩ | ⟨nc, nr, cs, rfl⟩ | ⟨nc, nr, nt, nd, hr, cs, ok, mi, rfl⟩
  · unpack_step step_accept p z hz at h with hg
    exact ⟨hg.2.2.2.2.2.2.2.2.1, hg.2.2.2.2.2.2.2.2.2⟩
  · unpack_step step_acceptConfirmed p z hz at h with hg
    exact ⟨hg.2.2.2.2.2, Nat.le_refl _⟩
  · unpack_step step_acceptTerminal p z hz at h with hg
    exact ⟨hg.2.2.2.2.2.2.2.2.1, hg.2.2.2.2.2.2.2.2.2⟩

theorem accept_refused_revision (p : Params) (z : Mb) (hz : Fits p z) (nr : Nat) (hlt : nr < z.rev)
    (nc nt nd : Nat) (cs ok mi hr : Bool) :
    step M p (enc z) ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩ = none ∧
    step M p (enc z) ⟨"acceptConfirmed", [enumV nc, natV nr, boolV cs]⟩ = none ∧
    step M p (enc z) ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok,
      boolV mi]⟩ = none :=
  ⟨by rw [step_accept p z hz]; exact ite_none fun hg => by omega,
   by rw [step_acceptConfirmed p z hz]; exact ite_none fun hg => by omega,
   by rw [step_acceptTerminal p z hz]; exact ite_none fun hg => by omega⟩

theorem accept_refused_chain (p : Params) (z : Mb) (hz : Fits p z) (nt : Nat) (hlt : nt < z.tseq)
    (nc nr nd : Nat) (cs ok mi hr : Bool) :
    step M p (enc z) ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩ = none ∧
    step M p (enc z) ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok,
      boolV mi]⟩ = none :=
  ⟨by rw [step_accept p z hz]; exact ite_none fun hg => by omega,
   by rw [step_acceptTerminal p z hz]; exact ite_none fun hg => by omega⟩

theorem accept_dseq {p : Params} {z y : Mb} {s' : State} {nc nr nt nd : Nat} {cs ok mi : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩ = some s')
    (hy : s' = enc y) : y.dseq = nd := by
  subst hy; unpack_step step_accept p z hz at h; rfl

theorem accept_dseq_monotone {p : Params} {z y : Mb} {s' : State} {nc nr nt nd : Nat} {cs ok mi : Bool}
    (hz : Fits p z)
    (h : step M p (enc z) ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV mi]⟩ = some s')
    (hy : s' = enc y) (hrounds : z.dseq ≤ nd) : z.dseq ≤ y.dseq := by
  rw [accept_dseq hz h hy]; exact hrounds

theorem acceptTerminal_dseq {p : Params} {z y : Mb} {s' : State} {nc nr nt nd : Nat} {hr cs ok mi : Bool}
    (hz : Fits p z)
    (h : step M p (enc z) ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok,
      boolV mi]⟩ = some s') (hy : s' = enc y) :
    (hr = true → y.dseq = nd) ∧ (hr = false → y.dseq = z.dseq) := by
  subst hy; unpack_step step_acceptTerminal p z hz at h; cases hr <;> simp

theorem accept_refused_missing (p : Params) (z : Mb) (hz : Fits p z) (nc nr nt nd : Nat) (cs ok hr : Bool) :
    step M p (enc z) ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV true]⟩ = none ∧
    step M p (enc z) ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok,
      boolV true]⟩ = none :=
  ⟨by rw [step_accept p z hz]; simp, by rw [step_acceptTerminal p z hz]; simp⟩

def MissingEvent (e : Event) : Prop :=
  (∃ nc nr nt nd cs ok,
      e = ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV true]⟩) ∨
    (∃ nc nr nt nd hr cs ok,
      e = ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok, boolV true]⟩) ∨
    e = ⟨"block", []⟩

theorem missing_blocks_forever (p : Params) (z : Mb) (hz : Fits p z) (hb : z.blocked = true) :
    ∀ es : List Event, (∀ e ∈ es, MissingEvent e) →
      es.foldl (fun s e => (run M p s e).1) (enc z) = enc z
  | [], _ => rfl
  | e :: es, h => by
    have he := h e List.mem_cons_self
    have hstep : (run M p (enc z) e).1 = enc z := by
      rcases he with ⟨nc, nr, nt, nd, cs, ok, rfl⟩ | ⟨nc, nr, nt, nd, hr, cs, ok, rfl⟩ | rfl
      · simp [run, (accept_refused_missing p z hz nc nr nt nd cs ok false).1]
      · simp [run, (accept_refused_missing p z hz nc nr nt nd cs ok hr).2]
      · simp only [run, step_block p z hz]
        cases z; simp at hb; subst hb; rfl
    simp only [List.foldl_cons, hstep]
    exact missing_blocks_forever p z hz hb es fun e he => h e (List.mem_cons_of_mem _ he)

theorem blocked_exit {p : Params} {z y : Mb} {s' : State} {e : Event} (hz : Fits p z)
    (h : step M p (enc z) e = some s') (hy : s' = enc y) (hb : z.blocked = true) (hn : y.blocked = false) :
    (∃ nc nr nt nd cs ok, e = ⟨"accept", [enumV nc, natV nr, natV nt, natV nd, boolV cs, boolV ok, boolV false]⟩) ∨
    (∃ nc nr cs, e = ⟨"acceptConfirmed", [enumV nc, natV nr, boolV cs]⟩) ∨
    (∃ nc nr nt nd hr cs ok,
      e = ⟨"acceptTerminal", [enumV nc, natV nr, natV nt, natV nd, boolV hr, boolV cs, boolV ok, boolV false]⟩) ∨
    (∃ cc nr nt nd ok, e = ⟨"recoverReset", [enumV cc, natV nr, natV nt, natV nd, boolV ok]⟩) ∨
    (∃ cc nr tr nt dr nd, e = ⟨"recoverConfirm", [enumV cc, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩) := by
  subst hy
  rcases accepted_cases h with ⟨nc, nr, nt, nd, cs, ok, mi, rfl⟩ | ⟨nc, nr, cs, rfl⟩ |
    ⟨nc, nr, nt, nd, hr, cs, ok, mi, rfl⟩ | rfl | ⟨cc, nr, nt, nd, ok, rfl⟩ | ⟨cc, nr, tr, nt, dr, nd, rfl⟩
  · unpack_step step_accept p z hz at h with hg
    have : mi = false := hg.2.2.2.2.2.1; subst this; exact .inl ⟨nc, nr, nt, nd, cs, ok, rfl⟩
  · exact .inr (.inl ⟨nc, nr, cs, rfl⟩)
  · unpack_step step_acceptTerminal p z hz at h with hg
    have : mi = false := hg.2.2.2.2.2.1; subst this; exact .inr (.inr (.inl ⟨nc, nr, nt, nd, hr, cs, ok, rfl⟩))
  · rw [step_block p z hz] at h; obtain rfl := enc_inj (Option.some.inj h).symm; simp at hn
  · exact .inr (.inr (.inr (.inl ⟨cc, nr, nt, nd, ok, rfl⟩)))
  · exact .inr (.inr (.inr (.inr ⟨cc, nr, tr, nt, dr, nd, rfl⟩)))

theorem reset_spec {p : Params} {z y : Mb} {s' : State} {cc nr nt nd : Nat} {ok : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"recoverReset", [enumV cc, natV nr, natV nt, natV nd, boolV ok]⟩ = some s')
    (hy : s' = enc y) :
    z.blocked = true ∧ Active cc ∧ ok = true ∧ y = ⟨1, nr, nt, nd, false, false⟩ := by
  subst hy; unpack_step step_recoverReset p z hz at h with hg
  exact ⟨hg.2.2.2.2.1, hg.2.2.2.2.2.1, hg.2.2.2.2.2.2, rfl⟩

theorem confirm_spec {p : Params} {z y : Mb} {s' : State} {cc nr : Nat} {tr : Bool} {nt : Nat} {dr : Bool} {nd : Nat}
    (hz : Fits p z)
    (h : step M p (enc z) ⟨"recoverConfirm", [enumV cc, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩ = some s')
    (hy : s' = enc y) :
    z.blocked = true ∧ Finished cc ∧
      y = ⟨cc, nr, if tr = true then nt else z.tseq, if dr = true then nd else z.dseq, false, true⟩ := by
  subst hy; unpack_step step_recoverConfirm p z hz at h with hg
  exact ⟨hg.2.2.2.2.1, hg.2.2.2.2.2, rfl⟩

theorem recover_refused_not_blocked (p : Params) (z : Mb) (hz : Fits p z) (hn : z.blocked = false)
    (cc nr nt nd : Nat) (ok : Bool) (tr dr : Bool) :
    step M p (enc z) ⟨"recoverReset", [enumV cc, natV nr, natV nt, natV nd, boolV ok]⟩ = none ∧
    step M p (enc z) ⟨"recoverConfirm", [enumV cc, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩ = none :=
  ⟨by rw [step_recoverReset p z hz]; simp [hn], by rw [step_recoverConfirm p z hz]; simp [hn]⟩

theorem recover_refused_early (p : Params) (z : Mb) (hz : Fits p z) (nr nt nd : Nat) (ok tr dr : Bool) :
    step M p (enc z) ⟨"recoverReset", [enumV 0, natV nr, natV nt, natV nd, boolV ok]⟩ = none ∧
    step M p (enc z) ⟨"recoverConfirm", [enumV 0, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩ = none :=
  ⟨by rw [step_recoverReset p z hz]; simp [Active], by rw [step_recoverConfirm p z hz]; simp [Finished]⟩

theorem recover_modes_exclusive (p : Params) (z : Mb) (hz : Fits p z) (cc nr nt nd : Nat) (ok tr dr : Bool) :
    ¬ (Active cc ∧ Finished cc) := by
  intro ⟨h1, h2⟩; omega

theorem recover_wrong_mode (p : Params) (z : Mb) (hz : Fits p z) (nr nt nd : Nat) (ok tr dr : Bool)
    (cc : Nat) :
    (Finished cc → step M p (enc z) ⟨"recoverReset", [enumV cc, natV nr, natV nt, natV nd, boolV ok]⟩ = none) ∧
    (Active cc → step M p (enc z) ⟨"recoverConfirm", [enumV cc, natV nr, boolV tr, natV nt, boolV dr, natV nd]⟩ = none) :=
  ⟨fun hf => by rw [step_recoverReset p z hz]; exact ite_none fun hg => by have := hg.2.2.2.2.2.1; omega,
   fun ha => by rw [step_recoverConfirm p z hz]; exact ite_none fun hg => by have := hg.2.2.2.2.2; omega⟩

theorem confirmed_accepts (p : Params) (z : Mb) (hz : Fits p z) (hc : z.confirmed = true) (nc nr : Nat)
    (hnc : nc < 6) (hf : Finished nc) (hnr : nr ≤ p "maxRev") (hge : z.rev ≤ nr) :
    step M p (enc z) ⟨"acceptConfirmed", [enumV nc, natV nr, boolV true]⟩ =
      some (enc { z with col := nc, rev := nr, blocked := false }) := by
  rw [step_acceptConfirmed p z hz]; simp [hc, hf, hnc, hnr, hge]

end KanderFormal.Proofs.CoordinatorMember

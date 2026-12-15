import KanderFormal.Proofs.CoordinatorCases

namespace KanderFormal.Proofs.Coordinator

open KanderFormal KanderFormal.Machines.Coordinator KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

def Fits (p : Params) (z : Gp) : Prop :=
  z.rev ≤ p "maxRev" ∧ z.epoch ≤ p "maxEpoch" ∧ z.blocked ≤ p "members"

structure Props (z : Gp) : Prop where
  none : z.exists_ = false → z.rev = 0 ∧ z.epoch = 0 ∧ z.last = false ∧ z.blocked = 0
  some : z.exists_ = true → 1 ≤ z.epoch ∧ z.epoch ≤ z.rev

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ z, s = enc z → Props z

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun z hz => ?_⟩
  have : z = ⟨false, 0, 0, false, 0⟩ := enc_inj (hz.symm.trans rfl)
  subst this
  props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨z, rfl, hr, he, hb⟩ := shape hc
  obtain ⟨P1, P2⟩ := hp z rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨er, ee, sm, ts, rm, mo, mb, rfl⟩ |
    ⟨os, ts, ea, er, sm, mo, mm, rc, rf, ch, ba, rm, rfl⟩ | ⟨er, ee, rm, kn, mb, ex, mo, rfl⟩ |
    ⟨er, ee, rm, kn, un, mb, rem, nd, ba, rfl⟩
  · rw [step_claim p z hr he] at h
    split at h
    · split at h
      · obtain rfl := enc_inj (Option.some.inj h).symm; exact ⟨P1, P2⟩
      · obtain ⟨_, heq⟩ := ite_some h; obtain rfl := enc_inj heq.symm
        cases hz : z.exists_
        · obtain ⟨b1, b2, -⟩ := P1 hz; props_close
        · obtain ⟨a1, a2⟩ := P2 hz; props_close
    · cases h
  · rw [step_reconcile p z hr hb] at h
    split at h
    · split at h
      · rename_i hg
        split at h
        · obtain ⟨_, heq⟩ := ite_some h; obtain rfl := enc_inj heq.symm
          obtain ⟨a1, a2⟩ := P2 hg.1.1; props_close
        · obtain rfl := enc_inj (Option.some.inj h).symm; exact ⟨P1, P2⟩
      · cases h
    · cases h
  · unpack_step step_recover p z he hb at h with hg
    obtain ⟨a1, a2⟩ := P2 hg.2.2.2.2.1.1; props_close
  · unpack_step step_removeMember p z he hb at h with hg
    obtain ⟨a1, a2⟩ := P2 hg.2.2.2.2.2.1.1; props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_props {p : Params} {z : Gp} (hr : Reachable M p (enc z)) : Props z := (reachable_inv hr).2 z rfl

theorem reachable_fits {p : Params} {z : Gp} (hr : Reachable M p (enc z)) : Fits p z := by
  obtain ⟨z', hz, h1, h2, h3⟩ := shape (reachable_inv hr).1
  obtain rfl := enc_inj hz; exact ⟨h1, h2, h3⟩

theorem reachable_exists {p : Params} {z : Gp} (hr : Reachable M p (enc z)) :
    (z.exists_ = false → z.rev = 0 ∧ z.epoch = 0 ∧ z.last = false ∧ z.blocked = 0) ∧
      (z.exists_ = true → 1 ≤ z.epoch ∧ z.epoch ≤ z.rev) := by
  obtain ⟨P1, P2⟩ := reachable_props hr; exact ⟨P1, P2⟩

theorem claim_spec {p : Params} {z y : Gp} {s' : State} {er ee : Nat} {sm ts rm mo mb : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"claim", [natV er, natV ee, boolV sm, boolV ts, boolV rm, boolV mo, boolV mb]⟩ = some s')
    (hy : s' = enc y) :
    (Replay z sm ∧ y = z) ∨
      (¬Replay z sm ∧ ClaimOk z er ee ts rm mo mb ∧ y = ⟨true, z.rev + 1, z.epoch + 1, false, z.blocked⟩) := by
  subst hy
  rw [step_claim p z hz.1 hz.2.1] at h
  split at h
  · split at h
    · exact .inl ⟨‹_›, (enc_inj (Option.some.inj h)).symm⟩
    · obtain ⟨hg, heq⟩ := ite_some h; exact .inr ⟨‹_›, hg.1, (enc_inj heq).symm⟩
  · cases h

theorem reconcile_spec {p : Params} {z y : Gp} {s' : State} {os ts : Bool} {ea er : Nat}
    {sm mo mm rc rf ch : Bool} {ba : Nat} {rm : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV ch, natV ba, boolV rm]⟩ = some s') (hy : s' = enc y) :
    RecOk z os ts ea mo mm rc rf ∧ (er = z.rev ∨ z.last = true ∧ sm = true) ∧
      (ch = false → y = z) ∧
      (ch = true → rm = true ∧ y = ⟨z.exists_, z.rev + 1, z.epoch, true, ba⟩) := by
  subst hy
  rw [step_reconcile p z hz.1 hz.2.2] at h
  split at h
  · split at h
    · rename_i hg
      cases ch
      · simp only [Bool.false_eq_true, ↓reduceIte] at h
        obtain rfl := enc_inj (Option.some.inj h).symm
        exact ⟨hg.1, hg.2.1, fun _ => rfl, by simp⟩
      · simp only [↓reduceIte] at h
        obtain ⟨_, heq⟩ := ite_some h; obtain rfl := enc_inj heq.symm
        exact ⟨hg.1, hg.2.1, by simp, fun _ => ⟨by rcases hg.2.2 with hc | hc <;> simp_all, rfl⟩⟩
    · cases h
  · cases h

theorem recover_spec {p : Params} {z y : Gp} {s' : State} {er ee : Nat} {rm kn mb ex mo : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV mb, boolV ex, boolV mo]⟩ = some s')
    (hy : s' = enc y) :
    er = z.rev ∧ ee = z.epoch ∧ RecvOk z rm kn mb ex mo ∧
      y = ⟨z.exists_, z.rev + 1, z.epoch, false, z.blocked - 1⟩ := by
  subst hy
  unpack_step step_recover p z hz.2.1 hz.2.2 at h with hg
  exact ⟨hg.2.2.1, hg.2.2.2.1, hg.2.2.2.2.1, rfl⟩

theorem removeMember_spec {p : Params} {z y : Gp} {s' : State} {er ee : Nat} {rm kn un mb rem nd : Bool} {ba : Nat}
    (hz : Fits p z)
    (h : step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem,
        boolV nd, natV ba]⟩ = some s')
    (hy : s' = enc y) :
    er = z.rev ∧ ee = z.epoch ∧ RemOk z rm kn un mb rem nd ∧ ba ≤ z.blocked ∧
      y = ⟨z.exists_, z.rev + 1, z.epoch, false, ba⟩ := by
  subst hy
  unpack_step step_removeMember p z hz.2.1 hz.2.2 at h with hg
  exact ⟨hg.2.2.2.1, hg.2.2.2.2.1, hg.2.2.2.2.2.1, hg.2.2.2.2.2.2.1, rfl⟩

theorem claim_replay (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (hr : er ≤ p "maxRev")
    (he : ee ≤ p "maxEpoch") (hx : z.exists_ = true) (ts rm mo mb : Bool) :
    step M p (enc z) ⟨"claim", [natV er, natV ee, boolV true, boolV ts, boolV rm, boolV mo, boolV mb]⟩ =
      some (enc z) := by
  rw [step_claim p z hz.1 hz.2.1]; simp [hr, he, Replay, hx]

theorem claim_refused_cas (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (hc : er ≠ z.rev ∨ ee ≠ z.epoch)
    (ts rm mo mb : Bool) :
    step M p (enc z) ⟨"claim", [natV er, natV ee, boolV false, boolV ts, boolV rm, boolV mo, boolV mb]⟩ = none := by
  rw [step_claim p z hz.1 hz.2.1]; simp [Replay, ClaimOk]
  intro _ _ h1 h2; rcases hc with hc | hc <;> simp_all

theorem claim_refused_token (p : Params) (z : Gp) (hz : Fits p z) (hx : z.exists_ = true) (er ee : Nat)
    (rm mo mb : Bool) :
    step M p (enc z) ⟨"claim", [natV er, natV ee, boolV false, boolV true, boolV rm, boolV mo, boolV mb]⟩ = none := by
  rw [step_claim p z hz.1 hz.2.1]; simp [Replay, ClaimOk, hx]

theorem claim_refused_room (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (ts mo mb : Bool) :
    step M p (enc z) ⟨"claim", [natV er, natV ee, boolV false, boolV ts, boolV false, boolV mo, boolV mb]⟩ = none := by
  rw [step_claim p z hz.1 hz.2.1]; simp [Replay, ClaimOk]

theorem claim_refused_members (p : Params) (z : Gp) (hz : Fits p z) (hx : z.exists_ = true) (er ee : Nat)
    (ts rm mb : Bool) :
    step M p (enc z) ⟨"claim", [natV er, natV ee, boolV false, boolV ts, boolV rm, boolV false, boolV mb]⟩ = none := by
  rw [step_claim p z hz.1 hz.2.1]; simp [Replay, ClaimOk, hx]

theorem claim_first_refused {p : Params} {z : Gp} (hr : Reachable M p (enc z)) (hx : z.exists_ = false) (er ee : Nat)
    (hc : er ≠ 0 ∨ ee ≠ 0) (sm ts rm mo mb : Bool) :
    step M p (enc z) ⟨"claim", [natV er, natV ee, boolV sm, boolV ts, boolV rm, boolV mo, boolV mb]⟩ = none := by
  obtain ⟨b1, b2, -⟩ := (reachable_props hr).none hx
  have hz := reachable_fits hr
  rw [step_claim p z hz.1 hz.2.1]
  cases sm <;> simp [Replay, ClaimOk, hx, b1, b2] <;>
    (intro _ _ h1 h2; rcases hc with hc | hc <;> simp_all)

theorem reconcile_refused_authority (p : Params) (z : Gp) (hz : Fits p z) (os ts : Bool) (ea er : Nat)
    (hc : os = false ∨ ts = false ∨ ea ≠ z.epoch) (sm mo mm rc rf ch : Bool) (ba : Nat) (rm : Bool) :
    step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV ch, natV ba, boolV rm]⟩ = none := by
  rw [step_reconcile p z hz.1 hz.2.2]
  have : ¬RecOk z os ts ea mo mm rc rf := by intro ⟨_, h1, h2, h3, _⟩; rcases hc with hc | hc | hc <;> simp_all
  simp [this]

theorem reconcile_refused_none (p : Params) (z : Gp) (hz : Fits p z) (hx : z.exists_ = false)
    (os ts : Bool) (ea er : Nat) (sm mo mm rc rf ch : Bool) (ba : Nat) (rm : Bool) :
    step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV ch, natV ba, boolV rm]⟩ = none := by
  rw [step_reconcile p z hz.1 hz.2.2]
  have : ¬RecOk z os ts ea mo mm rc rf := by intro ⟨h, _⟩; simp_all
  simp [this]

theorem reconcile_refused_revision (p : Params) (z : Gp) (hz : Fits p z) (os ts : Bool) (ea er : Nat)
    (hr : er ≠ z.rev) (hn : z.last = false ∨ sm = false) (mo mm rc rf ch : Bool) (ba : Nat) (rm : Bool) :
    step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV ch, natV ba, boolV rm]⟩ = none := by
  rw [step_reconcile p z hz.1 hz.2.2]
  have : ¬(er = z.rev ∨ z.last = true ∧ sm = true) := by
    intro h; rcases h with h | h <;> rcases hn with hn | hn <;> simp_all
  simp [this]

theorem reconcile_refused_request_failure (p : Params) (z : Gp) (hz : Fits p z) (os ts : Bool) (ea er : Nat)
    (sm mo mm rc ch : Bool) (ba : Nat) (rm : Bool) :
    step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV true, boolV ch, natV ba, boolV rm]⟩ = none := by
  rw [step_reconcile p z hz.1 hz.2.2]
  have : ¬RecOk z os ts ea mo mm rc true := by intro ⟨_, _, _, _, _, _, _, h⟩; simp at h
  simp [this]

theorem recover_refused_cas (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (hc : er ≠ z.rev ∨ ee ≠ z.epoch)
    (rm kn mb ex mo : Bool) :
    step M p (enc z) ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV mb, boolV ex, boolV mo]⟩ = none := by
  rw [step_recover p z hz.2.1 hz.2.2]
  apply ite_none; intro ⟨_, _, h1, h2, _⟩; rcases hc with hc | hc <;> simp_all

theorem recover_refused_not_blocked (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (rm kn ex mo : Bool) :
    step M p (enc z) ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV false, boolV ex, boolV mo]⟩ = none := by
  rw [step_recover p z hz.2.1 hz.2.2]; simp [RecvOk]

theorem recover_refused_count (p : Params) (z : Gp) (hz : Fits p z) (hb : z.blocked = 0) (er ee : Nat)
    (rm kn mb ex mo : Bool) :
    step M p (enc z) ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV mb, boolV ex, boolV mo]⟩ = none := by
  rw [step_recover p z hz.2.1 hz.2.2]; simp [RecvOk, hb]

theorem removeMember_refused_cas (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (hc : er ≠ z.rev ∨ ee ≠ z.epoch)
    (rm kn un mb rem nd : Bool) (ba : Nat) :
    step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd,
        natV ba]⟩ = none := by
  rw [step_removeMember p z hz.2.1 hz.2.2]
  apply ite_none; intro ⟨_, _, _, h1, h2, _⟩; rcases hc with hc | hc <;> simp_all

theorem removeMember_refused_none (p : Params) (z : Gp) (hz : Fits p z) (hx : z.exists_ = false) (er ee : Nat)
    (rm kn un mb rem nd : Bool) (ba : Nat) :
    step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd,
        natV ba]⟩ = none := by
  rw [step_removeMember p z hz.2.1 hz.2.2]; simp [RemOk, hx]

theorem removeMember_refused_member (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (rm un mb rem nd : Bool)
    (ba : Nat) :
    (step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV false, boolV un, boolV mb, boolV rem,
        boolV nd, natV ba]⟩ = none) ∧
    (step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV true, boolV un, boolV false, boolV rem,
        boolV nd, natV ba]⟩ = none) := by
  rw [step_removeMember p z hz.2.1 hz.2.2, step_removeMember p z hz.2.1 hz.2.2]; simp [RemOk]

theorem removeMember_refused_started (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (rm kn mb rem nd : Bool)
    (ba : Nat) :
    step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV false, boolV mb, boolV rem,
        boolV nd, natV ba]⟩ = none := by
  rw [step_removeMember p z hz.2.1 hz.2.2]; simp [RemOk]

theorem removeMember_refused_last (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat) (rm kn un mb nd : Bool)
    (ba : Nat) :
    step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV false,
        boolV nd, natV ba]⟩ = none := by
  rw [step_removeMember p z hz.2.1 hz.2.2]; simp [RemOk]

theorem removeMember_refused_dependents (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat)
    (rm kn un mb rem : Bool) (ba : Nat) :
    step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem,
        boolV false, natV ba]⟩ = none := by
  rw [step_removeMember p z hz.2.1 hz.2.2]; simp [RemOk]

theorem removeMember_refused_room (p : Params) (z : Gp) (hz : Fits p z) (er ee : Nat)
    (kn un mb rem nd : Bool) (ba : Nat) :
    step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV false, boolV kn, boolV un, boolV mb, boolV rem,
        boolV nd, natV ba]⟩ = none := by
  rw [step_removeMember p z hz.2.1 hz.2.2]; simp [RemOk]

theorem removeMember_blocked_not_higher {p : Params} {z y : Gp} {s' : State} {er ee : Nat}
    {rm kn un mb rem nd : Bool} {ba : Nat} (hz : Fits p z)
    (h : step M p (enc z) ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem,
        boolV nd, natV ba]⟩ = some s')
    (hy : s' = enc y) : y.blocked ≤ z.blocked ∧ y.exists_ = z.exists_ := by
  obtain ⟨-, -, -, hb, rfl⟩ := removeMember_spec hz h hy
  exact ⟨hb, rfl⟩

theorem stale_retry_after_write {p : Params} {z y : Gp} {s' : State} {e : Event} (hz : Fits p z)
    (h : step M p (enc z) e = some s') (hy : s' = enc y) (hw : y.rev ≠ z.rev) (hl : y.last = false)
    (hy' : Fits p y) (os ts : Bool) (ea er : Nat) (hr : er ≠ y.rev) (sm mo mm rc rf ch : Bool) (ba : Nat) (rm : Bool) :
    step M p (enc y) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV ch, natV ba, boolV rm]⟩ = none := by
  have _ := hz; have _ := h; have _ := hy; have _ := hw
  exact reconcile_refused_revision p y hy' os ts ea er hr (Or.inl hl) mo mm rc rf ch ba rm

theorem epoch_change {p : Params} {z y : Gp} {e : Event} {s' : State} (hz : Fits p z)
    (h : step M p (enc z) e = some s') (hy : s' = enc y) :
    z.epoch ≤ y.epoch ∧ (y.epoch ≠ z.epoch →
      (∃ er ee sm ts rm mo mb,
        e = ⟨"claim", [natV er, natV ee, boolV sm, boolV ts, boolV rm, boolV mo, boolV mb]⟩) ∧
        y.epoch = z.epoch + 1) := by
  rcases accepted_cases h with ⟨er, ee, sm, ts, rm, mo, mb, rfl⟩ |
    ⟨os, ts, ea, er, sm, mo, mm, rc, rf, ch, ba, rm, rfl⟩ | ⟨er, ee, rm, kn, mb, ex, mo, rfl⟩ |
    ⟨er, ee, rm, kn, un, mb, rem, nd, ba, rfl⟩
  · rcases claim_spec hz h hy with ⟨-, rfl⟩ | ⟨-, -, rfl⟩
    · simp
    · exact ⟨by simp, fun _ => ⟨⟨er, ee, sm, ts, rm, mo, mb, rfl⟩, rfl⟩⟩
  · obtain ⟨-, -, h1, h2⟩ := reconcile_spec hz h hy
    cases ch
    · obtain rfl := h1 rfl; simp
    · obtain ⟨-, rfl⟩ := h2 rfl; simp
  · obtain ⟨-, -, -, rfl⟩ := recover_spec hz h hy; simp
  · obtain ⟨-, -, -, -, rfl⟩ := removeMember_spec hz h hy; simp

theorem rev_monotone {p : Params} {z y : Gp} {e : Event} {s' : State} (hz : Fits p z)
    (h : step M p (enc z) e = some s') (hy : s' = enc y) : z.rev ≤ y.rev := by
  rcases accepted_cases h with ⟨er, ee, sm, ts, rm, mo, mb, rfl⟩ |
    ⟨os, ts, ea, er, sm, mo, mm, rc, rf, ch, ba, rm, rfl⟩ | ⟨er, ee, rm, kn, mb, ex, mo, rfl⟩ |
    ⟨er, ee, rm, kn, un, mb, rem, nd, ba, rfl⟩
  · rcases claim_spec hz h hy with ⟨-, rfl⟩ | ⟨-, -, rfl⟩ <;> simp
  · obtain ⟨-, -, h1, h2⟩ := reconcile_spec hz h hy
    cases ch
    · obtain rfl := h1 rfl; simp
    · obtain ⟨-, rfl⟩ := h2 rfl; simp
  · obtain ⟨-, -, -, rfl⟩ := recover_spec hz h hy; simp
  · obtain ⟨-, -, -, -, rfl⟩ := removeMember_spec hz h hy; simp

theorem reconcile_blocked_count {p : Params} {z y : Gp} {s' : State} {os ts : Bool} {ea er : Nat}
    {sm mo mm rc rf : Bool} {ba : Nat} {rm : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV true, natV ba, boolV rm]⟩ = some s') (hy : s' = enc y) : y.blocked = ba := by
  obtain ⟨-, -, -, h2⟩ := reconcile_spec hz h hy
  obtain ⟨-, rfl⟩ := h2 rfl; rfl

theorem reconcile_all_blocked_accepted (p : Params) (z : Gp) (hz : Fits p z) (os ts : Bool) (ea er : Nat)
    (hx : RecOk z os ts ea true true true false) (hr : er = z.rev) (hroom : z.rev + 1 ≤ p "maxRev")
    (he : ea ≤ p "maxEpoch") (hrr : er ≤ p "maxRev") (sm : Bool) :
    step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV true, boolV true,
        boolV true, boolV false, boolV true, natV (p "members"), boolV true]⟩ =
      some (enc ⟨z.exists_, z.rev + 1, z.epoch, true, p "members"⟩) := by
  have _ := hrr
  rw [step_reconcile p z hz.1 hz.2.2]
  simp [hx, hr, hroom, he, hz.1]

theorem reconcile_unchanged_no_write {p : Params} {z y : Gp} {s' : State} {os ts : Bool} {ea er : Nat}
    {sm mo mm rc rf : Bool} {ba : Nat} {rm : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"reconcile", [boolV os, boolV ts, natV ea, natV er, boolV sm, boolV mo, boolV mm, boolV rc,
        boolV rf, boolV false, natV ba, boolV rm]⟩ = some s') (hy : s' = enc y) : y = z := by
  obtain ⟨-, -, h1, -⟩ := reconcile_spec hz h hy
  exact h1 rfl

theorem wrapUpBlocked_eval (p : Params) (z : Gp) :
    evalQuery M p (enc z) (M.queries[0]!) =
      some (boolV (decide (z.exists_ = true ∧ 1 ≤ z.blocked))) := by
  obtain ⟨e, r, ep, l, b⟩ := z
  cases e <;> kander_step_simp [enc]

theorem reachable_blocked_exists {p : Params} {z : Gp} (hr : Reachable M p (enc z)) (hb : 1 ≤ z.blocked) :
    z.exists_ = true := by
  cases hx : z.exists_
  · obtain ⟨-, -, -, h4⟩ := (reachable_props hr).none hx; omega
  · rfl

theorem recover_unblocks {p : Params} {z y : Gp} {s' : State} {er ee : Nat} {rm kn mb ex mo : Bool} (hz : Fits p z)
    (h : step M p (enc z) ⟨"recover", [natV er, natV ee, boolV rm, boolV kn, boolV mb, boolV ex, boolV mo]⟩ = some s')
    (hy : s' = enc y) : y.blocked + 1 = z.blocked := by
  obtain ⟨-, -, hg, rfl⟩ := recover_spec hz h hy
  obtain ⟨-, -, -, -, -, -, hb⟩ := hg
  simp; omega

end KanderFormal.Proofs.Coordinator

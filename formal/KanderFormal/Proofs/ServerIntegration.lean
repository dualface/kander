import KanderFormal.Proofs.ServerIntegrationTrans

namespace KanderFormal.Proofs.ServerIntegration

open KanderFormal KanderFormal.Machines.ServerIntegration KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem require_owner_iff (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) :
    step M p (enc x) ⟨"requireOwner", [boolV hdr, natV g, natV tg, boolV client]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Owner x hdr g tg client := by
  rw [step_requireOwner, ite_ne_none_iff]

theorem require_iff (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) :
    step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ Owner x hdr g tg client ∧ Actor x al ag ae ac := by
  rw [step_require, ite_ne_none_iff]

theorem owner_unique (p : Params) (x : It) {hdr1 g1 tg1 c1 hdr2 g2 tg2 c2 : _}
    (h1 : step M p (enc x) ⟨"requireOwner", [boolV hdr1, natV g1, natV tg1, boolV c1]⟩ ≠ none)
    (h2 : step M p (enc x) ⟨"requireOwner", [boolV hdr2, natV g2, natV tg2, boolV c2]⟩ ≠ none) :
    g1 = x.gen ∧ g2 = x.gen ∧ tg1 = x.gen ∧ tg2 = x.gen ∧ x.st = 1 := by
  obtain ⟨-, -, -, hs1, hg1, -, ht1⟩ := (require_owner_iff ..).mp h1
  obtain ⟨-, -, -, -, hg2, -, ht2⟩ := (require_owner_iff ..).mp h2
  exact ⟨hg1, hg2, ht1, ht2, hs1⟩

theorem owner_required (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) :
    (step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ fa, step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac, boolV fa]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ er rm, step M p (enc x) ⟨"check", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag,
        boolV ae, boolV ac, natV er, boolV rm]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ er rm, step M p (enc x) ⟨"checkOwner", [boolV hdr, natV g, natV tg, boolV client, natV er,
        boolV rm]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ er rm om os, step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag,
        boolV ae, boolV ac, natV er, boolV rm, boolV om, boolV os]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ er rm os oa ee, step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al,
        natV ag, boolV ae, boolV ac, natV er, boolV rm, boolV os, boolV oa, boolV ee]⟩ ≠ none →
      Owner x hdr g tg client) ∧
    (∀ er rm de oe os, step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er,
        boolV rm, boolV de, boolV oe, boolV os]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ t fa, step M p (enc x) ⟨"guard", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac, boolV t, boolV fa]⟩ ≠ none → Owner x hdr g tg client) ∧
    (∀ t, step M p (enc x) ⟨"guardRelease", [boolV hdr, natV g, natV tg, boolV client, boolV t]⟩ ≠ none →
      Owner x hdr g tg client) :=
  ⟨fun h => by rw [step_require] at h; exact (ite_ne_none h).2.2.2.1,
   fun _ h => by rw [step_renew] at h; exact (ite_ne_none h).2.2.2.1,
   fun _ _ h => by rw [step_check] at h; exact (ite_ne_none h).2.2.2.2.1,
   fun _ _ h => by rw [step_checkOwner] at h; exact (ite_ne_none h).2.2.2.1,
   fun _ _ _ _ h => by rw [step_pushing] at h; exact (ite_ne_none h).2.2.2.2.2.1,
   fun _ _ _ _ _ h => by rw [step_confirm] at h; exact (ite_ne_none h).2.2.2.2.2.1,
   fun _ _ _ _ _ h => by rw [step_release] at h; exact (ite_ne_none h).2.2.2.2.1,
   fun _ _ h => by rw [step_guard] at h; exact (ite_ne_none h).2.2.2.1,
   fun _ h => by rw [step_guardRelease] at h; exact (ite_ne_none h).2.2.1⟩

theorem actor_required (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) :
    (step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac]⟩ ≠ none → Actor x al ag ae ac) ∧
    (∀ fa, step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac, boolV fa]⟩ ≠ none → Actor x al ag ae ac) ∧
    (∀ er rm, step M p (enc x) ⟨"check", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag,
        boolV ae, boolV ac, natV er, boolV rm]⟩ ≠ none → Actor x al ag ae ac) ∧
    (∀ er rm om os, step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag,
        boolV ae, boolV ac, natV er, boolV rm, boolV om, boolV os]⟩ ≠ none → Actor x al ag ae ac) ∧
    (∀ er rm os oa ee, step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al,
        natV ag, boolV ae, boolV ac, natV er, boolV rm, boolV os, boolV oa, boolV ee]⟩ ≠ none →
      Actor x al ag ae ac) ∧
    (∀ t fa, step M p (enc x) ⟨"guard", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac, boolV t, boolV fa]⟩ ≠ none → Actor x al ag ae ac) :=
  ⟨fun h => by rw [step_require] at h; exact (ite_ne_none h).2.2.2.2,
   fun _ h => by rw [step_renew] at h; exact (ite_ne_none h).2.2.2.2.1,
   fun _ _ h => by rw [step_check] at h; exact (ite_ne_none h).2.2.2.2.2.1,
   fun _ _ _ _ h => by rw [step_pushing] at h; exact (ite_ne_none h).2.2.2.2.2.2.1,
   fun _ _ _ _ _ h => by rw [step_confirm] at h; exact (ite_ne_none h).2.2.2.2.2.2.1,
   fun _ _ h => by rw [step_guard] at h; exact (ite_ne_none h).2.2.2.2.1⟩

theorem stale_refused (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (h : g ≠ x.gen ∨ tg ≠ x.gen) :
    step M p (enc x) ⟨"requireOwner", [boolV hdr, natV g, natV tg, boolV client]⟩ = none ∧
    step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac]⟩ = none ∧
    (∀ t, step M p (enc x) ⟨"guardRelease", [boolV hdr, natV g, natV tg, boolV client, boolV t]⟩ = none) := by
  have ho : ¬Owner x hdr g tg client := fun ⟨_, _, h2, _, h3⟩ => by omega
  exact ⟨by rw [step_requireOwner]; exact ite_none fun c => ho c.2.2,
    by rw [step_require]; exact ite_none fun c => ho c.2.2.2.1,
    fun _ => by rw [step_guardRelease]; exact ite_none fun c => ho c.2.2.1⟩

theorem claim_spec (p : Params) (x : It) (eg er : Nat) (roomGen roomRev sameExec actor actorMatch : Bool)
    (ag pu : Nat) (contained : Bool) :
    step M p (enc x) ⟨"claim", [natV eg, natV er, boolV roomGen, boolV roomRev, boolV sameExec, boolV actor,
        boolV actorMatch, natV ag, enumV pu, boolV contained]⟩ ≠ none ↔
      eg ≤ p "maxGen" ∧ er ≤ p "maxRev" ∧ ag ≤ p "maxAuth" ∧ pu < 4 ∧ x.gen + 1 ≤ p "maxGen" ∧
        x.rev + 1 ≤ p "maxRev" ∧ ¬Valid x ∧ eg = x.gen ∧ er = x.rev ∧ roomGen = true ∧ roomRev = true ∧
        sameExec = false ∧ actor = true ∧ actorMatch = true ∧ pu ≠ 0 := by
  rw [step_claim, ite_ne_none_iff]

theorem claim_result (p : Params) (x : It) (eg er : Nat) (roomGen roomRev sameExec actor actorMatch : Bool)
    (ag pu : Nat) (contained : Bool) {s' : State}
    (h : step M p (enc x) ⟨"claim", [natV eg, natV er, boolV roomGen, boolV roomRev, boolV sameExec,
      boolV actor, boolV actorMatch, natV ag, enumV pu, boolV contained]⟩ = some s') :
    s' = enc ⟨1, x.gen + 1, x.rev + 1, true, 1, pu, contained, ag, false⟩ := by
  rw [step_claim] at h
  exact (ite_some_enc h).2

theorem claim_accepts (p : Params) (x : It) (eg er : Nat) (ag pu : Nat) (contained : Bool)
    (hv : ¬Valid x) (hg : eg = x.gen) (hr : er = x.rev) (hpu : pu ≠ 0) (hpu4 : pu < 4)
    (hb : eg ≤ p "maxGen" ∧ er ≤ p "maxRev" ∧ ag ≤ p "maxAuth" ∧ x.gen + 1 ≤ p "maxGen" ∧
      x.rev + 1 ≤ p "maxRev") :
    step M p (enc x) ⟨"claim", [natV eg, natV er, boolV true, boolV true, boolV false, boolV true,
      boolV true, natV ag, enumV pu, boolV contained]⟩ ≠ none := by
  rw [claim_spec]
  obtain ⟨b1, b2, b3, b4, b5⟩ := hb
  exact ⟨b1, b2, b3, hpu4, b4, b5, hv, hg, hr, rfl, rfl, rfl, rfl, rfl, hpu⟩

theorem claim_accepts_expired (p : Params) (x : It) (ag pu : Nat) (contained : Bool)
    (hph : x.ph = 1 ∨ x.ph = 2) (hl : x.live = false) (hpu : pu ≠ 0) (hpu4 : pu < 4)
    (hb : x.gen ≤ p "maxGen" ∧ x.rev ≤ p "maxRev" ∧ ag ≤ p "maxAuth" ∧ x.gen + 1 ≤ p "maxGen" ∧
      x.rev + 1 ≤ p "maxRev") :
    step M p (enc x) ⟨"claim", [natV x.gen, natV x.rev, boolV true, boolV true, boolV false, boolV true,
      boolV true, natV ag, enumV pu, boolV contained]⟩ ≠ none := by
  have := hph
  exact claim_accepts p x x.gen x.rev ag pu contained (fun ⟨_, h⟩ => by simp [hl] at h) rfl rfl hpu hpu4 hb

theorem claim_valid_refused (p : Params) (x : It) (eg er : Nat) (rg rr se ac am : Bool) (ag pu : Nat)
    (ct : Bool) (hv : Valid x) :
    step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am, natV ag,
      enumV pu, boolV ct]⟩ = none := by
  rw [step_claim]; exact ite_none fun c => c.2.2.2.2.2.2.1 hv

theorem claim_stale_refused (p : Params) (x : It) (eg er : Nat) (rg rr se ac am : Bool) (ag pu : Nat)
    (ct : Bool) (h : eg ≠ x.gen ∨ er ≠ x.rev) :
    step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am, natV ag,
      enumV pu, boolV ct]⟩ = none := by
  rw [step_claim]; apply ite_none; intro ⟨_, _, _, _, _, _, _, hg, hr, _⟩; omega

theorem claim_room_refused (p : Params) (x : It) (eg er : Nat) (se ac am : Bool) (ag pu : Nat) (ct : Bool) :
    (∀ rr, step M p (enc x) ⟨"claim", [natV eg, natV er, boolV false, boolV rr, boolV se, boolV ac, boolV am,
      natV ag, enumV pu, boolV ct]⟩ = none) ∧
    (∀ rg, step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV false, boolV se, boolV ac, boolV am,
      natV ag, enumV pu, boolV ct]⟩ = none) :=
  ⟨fun _ => by rw [step_claim]; apply ite_none; intro c; simp at c,
   fun _ => by rw [step_claim]; apply ite_none; intro c; simp at c⟩

theorem claim_identity_refused (p : Params) (x : It) (eg er : Nat) (rg rr : Bool) (ag pu : Nat) (ct : Bool) :
    (∀ ac am, step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV true, boolV ac,
      boolV am, natV ag, enumV pu, boolV ct]⟩ = none) ∧
    (∀ se am, step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV false,
      boolV am, natV ag, enumV pu, boolV ct]⟩ = none) ∧
    (∀ se ac, step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac,
      boolV false, natV ag, enumV pu, boolV ct]⟩ = none) := by
  refine ⟨fun _ _ => ?_, fun _ _ => ?_, fun _ _ => ?_⟩ <;> (rw [step_claim]; apply ite_none; intro c; simp at c)

theorem renew_keeps (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac fa : Bool) {s' : State}
    (h : step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, boolV fa]⟩ = some s') : s' = enc { x with live := true } := by
  rw [step_renew] at h
  exact (ite_some_enc h).2

theorem action_cas (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (rm : Bool) :
    (∀ om os, step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag,
        boolV ae, boolV ac, natV er, boolV rm, boolV om, boolV os]⟩ ≠ none →
      er = x.rev ∧ er ≠ 0 ∧ rm = true ∧ x.rev + 1 ≤ p "maxRev") ∧
    (∀ os oa ee, step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag,
        boolV ae, boolV ac, natV er, boolV rm, boolV os, boolV oa, boolV ee]⟩ ≠ none →
      er = x.rev ∧ er ≠ 0 ∧ rm = true ∧ x.rev + 1 ≤ p "maxRev") ∧
    (∀ de oe os, step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV rm,
        boolV de, boolV oe, boolV os]⟩ ≠ none →
      er = x.rev ∧ er ≠ 0 ∧ rm = true ∧ x.rev + 1 ≤ p "maxRev") :=
  ⟨fun _ _ h => by rw [step_pushing] at h; obtain ⟨-, -, -, -, h5, -, -, h8, h9, h10, -⟩ := ite_ne_none h; exact ⟨h8, h9, h10, h5⟩,
   fun _ _ _ h => by rw [step_confirm] at h; obtain ⟨-, -, -, -, h5, -, -, h8, h9, h10, -⟩ := ite_ne_none h; exact ⟨h8, h9, h10, h5⟩,
   fun _ _ _ h => by rw [step_release] at h; obtain ⟨-, -, -, h4, -, h6, h7, h8, -⟩ := ite_ne_none h; exact ⟨h6, h7, h8, h4⟩⟩

theorem rev_change {p : Params} {x y : It} {v : Ev} {s' : State}
    (h : step M p (enc x) v.toEvent = some s') (hy : s' = enc y) (hne : y.rev ≠ x.rev) :
    y.rev = x.rev + 1 ∧ v.bumpsRev := by
  obtain ⟨z, hz, -, hr⟩ := accepted_trans h
  obtain rfl := enc_inj (hy ▸ hz)
  cases v <;> simp only [Ev.res] at hr <;> subst hr <;> simp_all [Ev.bumpsRev]

theorem gen_auth_change {p : Params} {x y : It} {v : Ev} {s' : State}
    (h : step M p (enc x) v.toEvent = some s') (hy : s' = enc y) (hne : y.gen ≠ x.gen ∨ y.au ≠ x.au) :
    y.gen = x.gen + 1 ∧ v.isClaim := by
  obtain ⟨z, hz, -, hr⟩ := accepted_trans h
  obtain rfl := enc_inj (hy ▸ hz)
  cases v <;> simp only [Ev.res] at hr <;> subst hr <;> simp_all [Ev.isClaim]

theorem claim_authority (p : Params) (x : It) (eg er : Nat) (rg rr se ac am : Bool) (ag pu : Nat) (ct : Bool)
    {s' : State} {y : It}
    (h : step M p (enc x) ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am, natV ag,
      enumV pu, boolV ct]⟩ = some s') (hy : s' = enc y) : y.au = ag := by
  subst hy
  unpack_step step_claim at h
  rfl

theorem claim_guard_spec (p : Params) (x : It) (t ac fa : Bool) :
    step M p (enc x) ⟨"claimGuard", [boolV t, boolV ac, boolV fa]⟩ ≠ none ↔
      t = true ∧ ac = true ∧ fa = true := by
  rw [step_claimGuard, ite_ne_none_iff]

theorem renew_spec (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac fa : Bool) :
    step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
      boolV fa]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ Owner x hdr g tg client ∧ Actor x al ag ae ac ∧
        fa = true := by
  rw [step_renew, ite_ne_none_iff]

theorem guard_spec (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac t fa : Bool) :
    step M p (enc x) ⟨"guard", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
      boolV t, boolV fa]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ Owner x hdr g tg client ∧ Actor x al ag ae ac ∧
        t = true ∧ fa = true := by
  rw [step_guard, ite_ne_none_iff]

theorem guard_release_spec (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client t : Bool) :
    step M p (enc x) ⟨"guardRelease", [boolV hdr, natV g, natV tg, boolV client, boolV t]⟩ ≠ none ↔
      g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Owner x hdr g tg client ∧ t = true := by
  rw [step_guardRelease, ite_ne_none_iff]

theorem facts_ticket_refused (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) :
    (∀ ac' fa, step M p (enc x) ⟨"claimGuard", [boolV false, boolV ac', boolV fa]⟩ = none) ∧
    (∀ t ac', step M p (enc x) ⟨"claimGuard", [boolV t, boolV ac', boolV false]⟩ = none) ∧
    (step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
      boolV false]⟩ = none) ∧
    (∀ fa, step M p (enc x) ⟨"guard", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, boolV false, boolV fa]⟩ = none) ∧
    (∀ t, step M p (enc x) ⟨"guard", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
      boolV ac, boolV t, boolV false]⟩ = none) ∧
    (step M p (enc x) ⟨"guardRelease", [boolV hdr, natV g, natV tg, boolV client, boolV false]⟩ = none) :=
  ⟨fun _ _ => by rw [step_claimGuard]; apply ite_none; intro c; simp at c,
   fun _ _ => by rw [step_claimGuard]; apply ite_none; intro c; simp at c,
   by rw [step_renew]; apply ite_none; intro c; simp at c,
   fun _ => by rw [step_guard]; apply ite_none; intro c; simp at c,
   fun _ => by rw [step_guard]; apply ite_none; intro c; simp at c,
   by rw [step_guardRelease]; apply ite_none; intro c; simp at c⟩

theorem completion_spec (p : Params) (x : It) (cl pn er nd me pc : Bool) :
    step M p (enc x) ⟨"completion", [boolV cl, boolV pn, boolV er, boolV nd, boolV me, boolV pc]⟩ ≠ none ↔
      (cl = true ∧ (pn = true ∨ er = true) ∧ nd = true) ∨
        (x.ph = 3 ∧ x.st = 3 ∧ x.pu = 3 ∧ x.ob = true ∧ me = true ∧ cl = true ∧ pc = true) := by
  rw [step_completion, ite_ne_none_iff]

theorem completion_needs_receipt (p : Params) (x : It) (cl pn er nd me pc : Bool)
    (hna : ¬(cl = true ∧ (pn = true ∨ er = true) ∧ nd = true))
    (h : step M p (enc x) ⟨"completion", [boolV cl, boolV pn, boolV er, boolV nd, boolV me, boolV pc]⟩ ≠ none) :
    x.ph = 3 ∧ x.st = 3 ∧ x.pu = 3 ∧ x.ob = true ∧ me = true ∧ cl = true ∧ pc = true :=
  ((completion_spec ..).mp h).resolve_left hna

theorem completion_wrong_receipt_refused (p : Params) (x : It) (cl pn er nd me pc : Bool)
    (hna : ¬(cl = true ∧ (pn = true ∨ er = true) ∧ nd = true)) (hw : x.ph ≠ 3 ∨ x.st ≠ 3 ∨ x.pu ≠ 3 ∨ x.ob = false) :
    step M p (enc x) ⟨"completion", [boolV cl, boolV pn, boolV er, boolV nd, boolV me, boolV pc]⟩ = none := by
  rw [step_completion]; apply ite_none
  rintro (c | ⟨h1, h2, h3, h4, -⟩)
  · exact hna c
  · rcases hw with hw | hw | hw | hw <;> simp_all

theorem completion_delivery_needs_receipt (p : Params) (x : It) (cl pn er me pc : Bool)
    (h : step M p (enc x) ⟨"completion", [boolV cl, boolV pn, boolV er, boolV false, boolV me, boolV pc]⟩ ≠ none) :
    x.ph = 3 ∧ x.st = 3 ∧ x.pu = 3 ∧ x.ob = true ∧ me = true ∧ cl = true ∧ pc = true :=
  completion_needs_receipt p x cl pn er false me pc (by simp) h

theorem wrapup_spec (p : Params) (x : It) (nr idg idm : Bool) (ig : Nat) (sm tm cm me cl ps rs : Bool) :
    step M p (enc x) ⟨"wrapUp", [boolV nr, boolV idg, boolV idm, natV ig, boolV sm, boolV tm, boolV cm,
      boolV me, boolV cl, boolV ps, boolV rs]⟩ ≠ none ↔
      ig ≤ p "maxGen" ∧ (nr = true ∨
        (idg = true ∧ ig ≠ 0 ∧ idm = true ∧ x.ph = 3 ∧ x.st = 3 ∧ ig = x.gen ∧ x.pu = 3 ∧ sm = true ∧
          tm = true ∧ cm = true ∧ me = true ∧ cl = true ∧ ps = true ∧ rs = true)) := by
  rw [step_wrapUp, ite_ne_none_iff]

theorem wrapup_needs_evidence (p : Params) (x : It) (idg idm : Bool) (ig : Nat) (sm tm cm me cl ps rs : Bool)
    (h : step M p (enc x) ⟨"wrapUp", [boolV false, boolV idg, boolV idm, natV ig, boolV sm, boolV tm, boolV cm,
      boolV me, boolV cl, boolV ps, boolV rs]⟩ ≠ none) :
    idg = true ∧ ig ≠ 0 ∧ idm = true ∧ x.ph = 3 ∧ x.st = 3 ∧ ig = x.gen ∧ x.pu = 3 ∧ sm = true ∧
      tm = true ∧ cm = true ∧ me = true ∧ cl = true ∧ ps = true ∧ rs = true :=
  ((wrapup_spec ..).mp h).2.resolve_left Bool.false_ne_true

theorem wrapup_not_required (p : Params) (x : It) (idg idm : Bool) (ig : Nat) (sm tm cm me cl ps rs : Bool)
    (hb : ig ≤ p "maxGen") :
    step M p (enc x) ⟨"wrapUp", [boolV true, boolV idg, boolV idm, natV ig, boolV sm, boolV tm, boolV cm,
      boolV me, boolV cl, boolV ps, boolV rs]⟩ ≠ none :=
  (wrapup_spec ..).mpr ⟨hb, .inl rfl⟩

end KanderFormal.Proofs.ServerIntegration

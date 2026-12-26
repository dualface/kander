import KanderFormal.Proofs.ProjectBindingSteps

namespace KanderFormal.Proofs.ProjectBinding

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (x : PB) : Prop where
  unregClean : x.registered = false →
    x.kind = 0 ∧ x.bindingRev = 0 ∧ x.broken = false ∧ x.phase = 0 ∧
      x.pendingKind = 0 ∧ x.attempt = 0 ∧ x.attemptRev = 0 ∧ x.lastAction = 0
  revPosBound : 0 < x.bindingRev → x.registered = true ∧ x.kind ≠ 0
  unboundClean : x.kind = 0 →
    x.bindingRev = 0 ∧ x.broken = false ∧ x.attempt = 0 ∧ x.attemptRev = 0
  phaseIdle : x.phase = 0 → x.pendingKind = 0
  phaseFirstBind : x.phase = 1 →
    x.registered = true ∧ x.kind = 0 ∧ x.pendingKind ≠ 0 ∧ x.broken = false ∧ x.attempt = 0
  phaseRebindAudit : x.phase = 2 →
    x.registered = true ∧ x.kind ≠ 0 ∧ x.pendingKind ≠ 0 ∧ x.broken = false ∧
      x.attempt = 1 ∧ x.attemptRev = x.bindingRev + 1
  phaseRebindReplaced : x.phase = 3 →
    x.registered = true ∧ x.kind ≠ 0 ∧ x.pendingKind = 0 ∧ x.broken = false ∧
      x.attempt = 2 ∧ 0 < x.bindingRev ∧ x.attemptRev = x.bindingRev
  attemptUnapplied : x.attempt = 1 →
    x.registered = true ∧ x.kind ≠ 0 ∧ x.attemptRev = x.bindingRev + 1 ∧
      (x.phase = 2 ∨ (x.phase = 0 ∧ x.broken = true))
  attemptApplied : x.attempt = 2 →
    x.registered = true ∧ x.kind ≠ 0 ∧ 0 < x.attemptRev ∧ x.attemptRev ≤ x.bindingRev
  brokenState : x.broken = true →
    x.registered = true ∧ x.kind ≠ 0 ∧ x.phase = 0 ∧ x.pendingKind = 0 ∧ x.attempt = 1

def Inv (p : Params) (s : State) : Prop :=
  ∃ x, s = enc x ∧ Bounds p x ∧ Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩, rfl,
    ⟨by decide, Nat.zero_le _, by decide, by decide, by decide, Nat.zero_le _, by decide⟩, ?_⟩
  props_close

theorem props_of_inv {p : Params} {x : PB} (h : Inv p (enc x)) : Props x := by
  obtain ⟨y, he, _, hp⟩ := h
  cases enc_inj he
  exact hp

theorem bounds_of_inv {p : Params} {x : PB} (h : Inv p (enc x)) : Bounds p x := by
  obtain ⟨y, he, hb, _⟩ := h
  cases enc_inj he
  exact hb

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hs : step M p s e = some s') : Inv p s' := by
  obtain ⟨x, rfl, hb, P⟩ := hi
  obtain ⟨hk, hrev, hph, hpk, hatt, harev, hla⟩ := hb
  have hb' : Bounds p x := ⟨hk, hrev, hph, hpk, hatt, harev, hla⟩
  rcases accepted_cases hs with
    ⟨nv, rv, lv, mv, ml, hr, hl, cl, un, ic, do_, rfl⟩ |
    ⟨ml, rr, rl, ss, hc, hi_, hso, hsch, hrr, hrl, hss, rfl⟩ |
    ⟨cl, rfl⟩ | rfl |
    ⟨cv, tv, em, st, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    ⟨cv, tv, em, rfl⟩ |
    ⟨tk, cv, tv, em, ss, hc, hi_, hso, hsch, rm, htk, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩ | ⟨sh, rfl⟩
  · unpack_step step_registerNew at hs with hg
    obtain ⟨_, _, hbr, _, hpk0, ha0, har0, _⟩ := P.unregClean hg.1
    have hnk : newKind ml hr hl < 3 := by cases ml <;> cases hr <;> cases hl <;> decide
    refine ⟨_, rfl, ⟨hnk, Nat.zero_le _, hph, hpk, hatt, harev, by dsimp; decide⟩, ?_⟩
    props_close
  · unpack_step (step_registerExisting p x hb') at hs with hg
    obtain ⟨_, _, _, hreg, hph0, _, _, _, _⟩ := hg
    by_cases hkx0 : x.kind = 0
    · obtain ⟨hr0, hbr0, ha0, har0⟩ := P.unboundClean hkx0
      refine ⟨_, rfl, ?_, ?_⟩
      · dsimp [regExistingNext]
        refine ⟨hk, hrev, ?_, ?_, hatt, harev, ?_⟩ <;> grind
      · dsimp [regExistingNext]; props_close
    · have hnext : regExistingNext x ml rr rl ss hc hi_ hso hsch =
          { x with phase := 0, pendingKind := 0, lastAction := 2 } := by
        simp [regExistingNext, regWillBindOrigin, regWillBindLocal, regWantLocalScan, hkx0]
      rw [hnext]
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, by dsimp; decide⟩, ?_⟩
      preserve_inv { P with
        attemptUnapplied := fun h => by
          obtain ⟨r1, r2, r3, r4⟩ := P.attemptUnapplied h
          refine ⟨r1, r2, r3, ?_⟩
          rcases r4 with h2 | ⟨_, hbr⟩
          · omega
          · exact .inr ⟨rfl, hbr⟩,
        brokenState := fun h => by
          obtain ⟨r1, r2, _, _, r5⟩ := P.brokenState h
          exact ⟨r1, r2, rfl, rfl, r5⟩ }
  · unpack_step (step_commitFirstBind p x hb') at hs with hg
    obtain ⟨hreg, _, hk0, hpkne, _⟩ := hg
    obtain ⟨hr0, hbr0, ha0, har0⟩ := P.unboundClean hk0
    refine ⟨_, rfl, ⟨hpk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, hla⟩, ?_⟩
    props_close
  · unpack_step step_rollbackFirstBind at hs with hg
    obtain ⟨hreg, _, hk0⟩ := hg
    obtain ⟨hr0, hbr0, ha0, har0⟩ := P.unboundClean hk0
    refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, by dsimp; decide⟩, ?_⟩
    props_close
  · unpack_step step_rebindCheck at hs; exact ⟨x, rfl, hb', P⟩
  · unpack_step step_rebindNoop at hs with hg
    have hreg := hg.1
    refine ⟨_, rfl, ⟨hk, hrev, hph, hpk, hatt, harev, by dsimp; decide⟩, ?_⟩
    preserve_inv P
  · unpack_step step_rebindBegin at hs with hg
    obtain ⟨_, _, hreg, hph0, hbr, _, _, _, hkne, htkne, _, _, _, hlt⟩ := hg
    refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, htk, by dsimp; decide, by dsimp; omega, hla⟩, ?_⟩
    preserve_inv { P with
      phaseRebindAudit := fun _ => ⟨hreg, hkne, htkne, hbr, rfl, rfl⟩,
      attemptUnapplied := fun _ => ⟨hreg, hkne, rfl, .inl rfl⟩ }
  · unpack_step (step_rebindCommit p x hb') at hs with hg
    obtain ⟨hreg, _, hbr, _, hpkne, _, harev_eq⟩ := hg
    refine ⟨_, rfl, ⟨hpk, harev, by dsimp; decide, by dsimp; decide, by dsimp; decide, harev, by dsimp; decide⟩, ?_⟩
    props_close
  · unpack_step step_rebindFinish at hs with hg
    obtain ⟨hreg, hph3, hbr⟩ := hg
    obtain ⟨_, hkne, hpk0, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced hph3
    refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, hpk, hatt, harev, hla⟩, ?_⟩
    preserve_inv { P with
      phaseIdle := fun _ => hpk0,
      attemptApplied := fun _ => ⟨hreg, hkne, by dsimp; omega, by dsimp; omega⟩ }
  · unpack_step step_rebindVoid at hs with hg
    obtain ⟨hreg, hph2, hbr, _⟩ := hg
    obtain ⟨_, hkne, _, _, _, _⟩ := P.phaseRebindAudit hph2
    refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, by dsimp; decide, harev, hla⟩, ?_⟩
    preserve_inv P
  · unpack_step step_rebindVoidFailed at hs with hg
    obtain ⟨hreg, hph2, hbr, ha1⟩ := hg
    obtain ⟨_, hkne, _, _, _, harev_eq⟩ := P.phaseRebindAudit hph2
    refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, hla⟩, ?_⟩
    preserve_inv { P with
      attemptUnapplied := fun _ => ⟨hreg, hkne, harev_eq, .inr ⟨rfl, rfl⟩⟩,
      brokenState := fun _ => ⟨hreg, hkne, rfl, rfl, ha1⟩ }
  · unpack_step (step_recoverOpen p x hb') at hs with hreg
    have hra : recoverAttempt x < 4 := by unfold recoverAttempt; split <;> (try split) <;> omega
    have hne1 : recoverAttempt x ≠ 1 := by unfold recoverAttempt; split <;> (try split) <;> omega
    refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hra, harev, hla⟩, ?_⟩
    preserve_inv { P with
      unboundClean := fun hk0 => by
        obtain ⟨hr0, _, ha0, har0⟩ := P.unboundClean hk0
        exact ⟨hr0, rfl, by simp [recoverAttempt, ha0], har0⟩,
      attemptApplied := fun ha2 => by
        dsimp at ha2
        by_cases hx1 : x.attempt = 1
        · obtain ⟨_, _, harev_eq, _⟩ := P.attemptUnapplied hx1
          simp [recoverAttempt, hx1, harev_eq] at ha2
        · rw [show recoverAttempt x = x.attempt by simp [recoverAttempt, hx1]] at ha2
          exact P.attemptApplied ha2 }
  · unpack_step step_checkApplied at hs; exact ⟨x, rfl, hb', P⟩
  · unpack_step step_allowStartHost at hs; exact ⟨x, rfl, hb', P⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

theorem props_of_reach {p : Params} {x : PB} (h : Reachable M p (enc x)) : Props x :=
  props_of_inv (reachable_inv h)

theorem bounds_of_reach {p : Params} {x : PB} (h : Reachable M p (enc x)) : Bounds p x :=
  bounds_of_inv (reachable_inv h)

theorem bound_project_never_silently_rebound_by_register {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) :
    (x.kind = 1 → ∀ ml rr rl ss hc hi hso hsch,
      (ml = true ∨ rr = 2) →
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV rr, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ = none) ∧
    (x.kind = 2 → ∀ ml rr rl ss hc hi hso hsch,
      rl = 2 →
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV rr, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ = none) ∧
    (∀ rr ss hc hi hso hsch,
      step M p (enc x) ⟨"registerExisting",
        [boolV true, enumV rr, enumV 0, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ = none) ∧
    (x.kind ≠ 0 → ∀ ml rr rl ss hc hi hso hsch s',
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV rr, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ = some s' →
      s' = enc { x with phase := 0, pendingKind := 0, lastAction := 2 }) := by
  have hb := bounds_of_reach hr
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hk1 ml rr rl ss hc hi hso hsch hbad
    rw [step_registerExisting p x hb]; apply ite_none; intro hg; rcases hbad with rfl | rfl <;> simp_all [regExistingGuard]
  · intro hk2 ml rr rl ss hc hi hso hsch hrl2
    rw [step_registerExisting p x hb]; apply ite_none; intro hg; simp_all [regExistingGuard]
  · intro rr ss hc hi hso hsch
    rw [step_registerExisting p x hb]; apply ite_none; intro hg; simp_all [regExistingGuard]
  · intro hkne ml rr rl ss hc hi hso hsch s' hs
    unpack_step (step_registerExisting p x hb) at hs
    simp [regExistingNext, regWillBindOrigin, regWillBindLocal, regWantLocalScan, hkne]

theorem rebind_enforces_cas_nonempty_blockers_and_fail_closed {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) :
    (∀ tk cv tv em ss hc hi hso hsch rm,
      (x.kind = 0 ∨ em = false ∨ ss = 1 ∨ ss = 2 ∨
       hc = true ∨ hi = true ∨ hso = true ∨ hsch = true) →
      step M p (enc x) ⟨"rebindBegin",
        [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
    (∀ cv tv em ss hc hi hso hsch rm,
      (x.kind = 0 ∨ em = false ∨ ss = 1 ∨ ss = 2 ∨
       hc = true ∨ hi = true ∨ hso = true ∨ hsch = true) →
      step M p (enc x) ⟨"rebindCheck",
        [boolV cv, boolV tv, boolV em, boolV false, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
    (x.registered = true → x.phase = 0 → x.kind = 0 →
      ∀ ml rl hc hi hso hsch, rl = 1 ∨ rl = 2 →
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV 0, enumV rl, enumV 2,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ = none) ∧
    (x.registered = true → x.phase = 0 → x.kind = 0 →
      ∀ rl ss hc hi hso hsch, (rl = 1 ∨ rl = 2) → (ss = 0 ∨ ss = 1) →
      (ss = 1 ∨ hc = true ∨ hi = true ∨ hso = true ∨ hsch = true) →
      step M p (enc x) ⟨"registerExisting",
        [boolV true, enumV 0, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ = none ∧
      step M p (enc x) ⟨"registerExisting",
        [boolV false, enumV 0, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch]⟩ =
        some (enc { x with phase := 0, pendingKind := 0, lastAction := 3 })) := by
  have hb := bounds_of_reach hr
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro tk cv tv em ss hc hi hso hsch rm hbad
    rw [step_rebindBegin]; apply ite_none; intro hg
    rcases hbad with hk0 | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;> simp_all [anyBlocker]
  · intro cv tv em ss hc hi hso hsch rm hbad
    rw [step_rebindCheck]; apply ite_none; intro hg
    rcases hbad with hk0 | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;> simp_all [anyBlocker]
  · intro hreg hph0 hk0 ml rl hc hi hso hsch hrl
    rw [step_registerExisting p x hb]; apply ite_none; intro hg
    rcases hrl with rfl | rfl <;> simp_all [regExistingGuard, regWantLocalScan]
  · intro hreg hph0 hk0 rl ss hc hi hso hsch hrl hss hblk
    have hrlne : rl ≠ 0 := by omega
    have hssne2 : ss ≠ 2 := by omega
    have hnotclean : ss ≠ 0 ∨ anyBlocker hc hi hso hsch = true := by
      rcases hblk with rfl | rfl | rfl | rfl | rfl <;> simp [anyBlocker]
    constructor
    · rw [step_registerExisting p x hb]; apply ite_none; intro hg
      rcases hnotclean with hne0 | hab1 <;> simp_all [regExistingGuard, regWantLocalScan]
    · rw [step_registerExisting p x hb]
      have hguard : regExistingGuard x false 0 rl ss hc hi hso hsch :=
        ⟨by omega, by omega, by omega, hreg, hph0, .inl rfl, .inl (by omega), .inl (by omega), .inr ⟨hssne2, .inl rfl⟩⟩
      have hwl : regWillBindLocal 0 false 0 rl ss hc hi hso hsch = false := by
        rcases hnotclean with hne0 | hab1 <;> simp [regWillBindLocal, *]
      simp [hguard, regExistingNext, regWillBindOrigin, hk0, hwl, hrlne, hssne2]

theorem binding_revision_monotonic_and_ceiling_safe {p : Params} {x y : PB} {e : Event}
    (hr : Reachable M p (enc x)) (hs : step M p (enc x) e = some (enc y)) :
    x.bindingRev ≤ y.bindingRev ∧ y.bindingRev ≤ x.bindingRev + 1 ∧ y.bindingRev ≤ p "maxRev" ∧
    (e.name ≠ "rebindCommit" → y.bindingRev = x.bindingRev) ∧
    (∀ tk cv tv em ss hc hi hso hsch rm,
      (rm = false ∨ x.bindingRev = p "maxRev") →
      step M p (enc x) ⟨"rebindBegin",
        [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
    (∀ cv tv em ss hc hi hso hsch rm,
      (rm = false ∨ x.bindingRev = p "maxRev") →
      step M p (enc x) ⟨"rebindCheck",
        [boolV cv, boolV tv, boolV em, boolV false, enumV ss,
         boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
    (x.registered = true → x.phase = 0 → x.broken = false → x.kind ≠ 0 →
      step M p (enc x) ⟨"rebindNoop", [boolV true, boolV true, boolV true]⟩ =
        some (enc { x with lastAction := 6 })) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hby := bounds_of_reach (.step _ hr hs)
  have hmono : x.bindingRev ≤ y.bindingRev ∧ y.bindingRev ≤ x.bindingRev + 1 ∧
      (e.name ≠ "rebindCommit" → y.bindingRev = x.bindingRev) := by
    rcases accepted_cases hs with
      ⟨nv, rv, lv, mv, ml, hr_, hl, cl, un, ic, do_, rfl⟩ |
      ⟨ml, rr, rl, ss, hc, hi_, hso, hsch, hrr, hrl, hss, rfl⟩ |
      ⟨cl, rfl⟩ | rfl |
      ⟨cv, tv, em, st, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
      ⟨cv, tv, em, rfl⟩ |
      ⟨tk, cv, tv, em, ss, hc, hi_, hso, hsch, rm, htk, hss, rfl⟩ |
      rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩ | ⟨sh, rfl⟩
    · unpack_step step_registerNew at hs with hg
      have := (P.unregClean hg.1).2.1; exact ⟨by dsimp; omega, by dsimp; omega, fun _ => by dsimp; omega⟩
    · unpack_step (step_registerExisting p x hb) at hs; exact ⟨Nat.le_refl _, by dsimp [regExistingNext]; omega, fun _ => rfl⟩
    · unpack_step (step_commitFirstBind p x hb) at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step step_rollbackFirstBind at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step step_rebindCheck at hs; exact ⟨Nat.le_refl _, by omega, fun _ => rfl⟩
    · unpack_step step_rebindNoop at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step step_rebindBegin at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step (step_rebindCommit p x hb) at hs with hg
      have := hg.2.2.2.2.2.2; exact ⟨by dsimp; omega, by dsimp; omega, fun h => absurd rfl h⟩
    · unpack_step step_rebindFinish at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step step_rebindVoid at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step step_rebindVoidFailed at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step (step_recoverOpen p x hb) at hs; exact ⟨Nat.le_refl _, by dsimp; omega, fun _ => rfl⟩
    · unpack_step step_checkApplied at hs; exact ⟨Nat.le_refl _, by omega, fun _ => rfl⟩
    · unpack_step step_allowStartHost at hs; exact ⟨Nat.le_refl _, by omega, fun _ => rfl⟩
  refine ⟨hmono.1, hmono.2.1, hby.2.1, hmono.2.2, ?_, ?_, ?_⟩
  · intro tk cv tv em ss hc hi hso hsch rm hceil
    rw [step_rebindBegin]; apply ite_none; intro hg; rcases hceil with rfl | heq <;> simp_all <;> omega
  · intro cv tv em ss hc hi hso hsch rm hceil
    rw [step_rebindCheck]; apply ite_none; intro hg; rcases hceil with rfl | heq <;> simp_all <;> omega
  · intro hreg hph0 hbr hkne; rw [step_rebindNoop]; simp [hreg, hph0, hbr, hkne]

theorem binding_crash_audit_soundness_and_broken_lock {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) :
    (x.phase = 0 → x.broken = false → x.attempt ≠ 1) ∧
    (x.broken = true →
      (∀ cv tv em st ss hc hi hso hsch rm,
        step M p (enc x) ⟨"rebindCheck",
          [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
           boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
      (∀ cv tv em, step M p (enc x) ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩ = none) ∧
      (∀ tk cv tv em ss hc hi hso hsch rm,
        step M p (enc x) ⟨"rebindBegin",
          [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
           boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
      step M p (enc x) ⟨"rebindCommit", []⟩ = none ∧
      step M p (enc x) ⟨"rebindFinish", []⟩ = none ∧
      step M p (enc x) ⟨"rebindVoid", []⟩ = none ∧
      step M p (enc x) ⟨"rebindVoidFailed", []⟩ = none ∧
      (∀ rm, step M p (enc x) ⟨"checkApplied", [boolV rm]⟩ = none)) ∧
    (x.phase = 2 →
      ∃ y, step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) ∧
        y.broken = false ∧ y.phase = 0 ∧ y.attempt = 3 ∧
        ∀ rm, step M p (enc y) ⟨"checkApplied", [boolV rm]⟩ = none) ∧
    (x.phase = 3 →
      ∃ y, step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) ∧
        y.broken = false ∧ y.phase = 0 ∧ y.attempt = 2 ∧
        step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y)) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hph0 hbr ha1
    rcases (P.attemptUnapplied ha1).2.2.2 with h2 | ⟨_, hbr1⟩ <;> simp_all
  · intro hbr
    refine ⟨fun _ _ _ _ _ _ _ _ _ _ => by rw [step_rebindCheck]; simp [hbr],
      fun _ _ _ => by rw [step_rebindNoop]; simp [hbr],
      fun _ _ _ _ _ _ _ _ _ _ => by rw [step_rebindBegin]; simp [hbr],
      by rw [step_rebindCommit p x hb]; simp [hbr],
      by rw [step_rebindFinish]; simp [hbr],
      by rw [step_rebindVoid]; simp [hbr],
      by rw [step_rebindVoidFailed]; simp [hbr],
      fun _ => by rw [step_checkApplied]; simp [hbr]⟩
  · intro hph2
    obtain ⟨hreg, _, _, _, ha1, harev_eq⟩ := P.phaseRebindAudit hph2
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hy3 : y.attempt = 3 := by simp [y, recoverAttempt, ha1, harev_eq]
    exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hreg, y], rfl, rfl, hy3,
      fun _ => by rw [step_checkApplied]; simp [hy3]⟩
  · intro hph3
    obtain ⟨hreg, _, _, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced hph3
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hy2 : y.attempt = 2 := by simp [y, recoverAttempt, ha2]
    exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hreg, y], rfl, rfl, hy2,
      by rw [step_checkApplied]; simp [y, recoverAttempt, hreg, ha2, harev_eq, hpos]⟩

theorem binding_local_start_host_restriction {p : Params} {x : PB}
    (_hr : Reachable M p (enc x)) (hreg : x.registered = true) :
    (x.kind = 0 → ∀ sh, step M p (enc x) ⟨"allowStartHost", [boolV sh]⟩ = none) ∧
    (x.kind = 1 → ∀ sh, step M p (enc x) ⟨"allowStartHost", [boolV sh]⟩ = some (enc x)) ∧
    (x.kind = 2 →
      step M p (enc x) ⟨"allowStartHost", [boolV true]⟩ = some (enc x) ∧
      step M p (enc x) ⟨"allowStartHost", [boolV false]⟩ = none) := by
  refine ⟨fun hk0 _ => by rw [step_allowStartHost]; simp [hk0],
    fun hk1 _ => by rw [step_allowStartHost]; simp [hreg, hk1],
    fun hk2 => ⟨by rw [step_allowStartHost]; simp [hreg, hk2], by rw [step_allowStartHost]; simp [hreg, hk2]⟩⟩

private def noCeilingFixedWidth : Machine :=
  { M with events := M.events.map fun ev =>
      if ev.name = "rebindBegin" then
        { ev with
          guard :=
            andE (f "registered") (andE (phaseIs "idle") (andE (notE (f "broken"))
              (andE (a "clientValid") (andE (a "targetValid") (andE (a "expectedMatch")
                (andE (notE (kindIs "unbound")) (andE (ne (a "targetKind") (kindLit "unbound"))
                  (andE (eq (a "scanStatus") (scanLit "clean"))
                    (andE (notE anyBlockerExpr) (a "room")))))))))),
          assigns := [
            ("phase", phaseLit "rebindAuditAppended"),
            ("pendingKind", a "targetKind"),
            ("attempt", attemptLit "unapplied"),
            ("attemptRev", .ite (eq (f "bindingRev") (p "maxRev")) (.natLit 0)
              (.add (f "bindingRev") (.natLit 1)))
          ] }
      else ev }

abbrev cleanBegin (tk : Nat) : Event :=
  ⟨"rebindBegin", [enumV tk, boolV true, boolV true, boolV true, enumV 0,
    boolV false, boolV false, boolV false, boolV false, boolV true]⟩

theorem idle_at_revision_reachable {p : Params} (k n : Nat) (hk : k < 3) (hk0 : k = 0 → n = 0)
    (hn : n ≤ p "maxRev") :
    Reachable M p (enc ⟨true, k, n, false, 0, 0, if n = 0 then 0 else 2, n, if n = 0 then 1 else 7⟩) := by
  have created : ∀ ml hr hl, (ml = false ∨ hl = true) →
      Reachable M p (enc ⟨true, newKind ml hr hl, 0, false, 0, 0, 0, 0, 1⟩) := fun ml hr hl hm =>
    .step ⟨"registerNew", [boolV true, boolV true, boolV true, boolV true, boolV ml,
        boolV hr, boolV hl, boolV false, boolV false, boolV false, boolV false]⟩ .init (by
      change step M p (enc ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩) _ = _
      rw [step_registerNew]; simp [hm])
  induction n generalizing k with
  | zero =>
    split_fin hk
    · exact created false false false (.inl rfl)
    · exact created false true false (.inl rfl)
    · exact created true false true (.inr rfl)
  | succ n ih =>
    have hkne : k ≠ 0 := fun h => by have := hk0 h; omega
    have hr := ih 1 (by decide) (fun h => by cases h) (by omega)
    let z1 : PB := ⟨true, 1, n, false, 2, k, 1, n + 1, if n = 0 then 1 else 7⟩
    let z2 : PB := ⟨true, k, n + 1, false, 3, 0, 2, n + 1, 7⟩
    have hr1 : Reachable M p (enc z1) := .step (cleanBegin k) hr (by
      rw [cleanBegin, step_rebindBegin]; simp [anyBlocker, z1, hk, hkne]; omega)
    have hs2 : step M p (enc z1) ⟨"rebindCommit", []⟩ = some (enc z2) := by
      rw [step_rebindCommit p z1 (bounds_of_reach hr1)]; simp [z1, z2, hkne]
    exact .step ⟨"rebindFinish", []⟩ (.step _ hr1 hs2) (by
      rw [step_rebindFinish]; simp [z2])

theorem neg_control_drop_binding_ceiling_wraps_to_zero :
    let p : Params := fun _ => 2^64 - 1
    let x : PB := ⟨true, 1, 2^64 - 1, false, 0, 0, 2, 2^64 - 1, 7⟩
    let y : PB := ⟨true, 1, 2^64 - 1, false, 2, 1, 1, 0, 7⟩
    (∀ n, n ≤ p "maxRev" →
      (UInt64.ofNat n + 1).toNat = if n = p "maxRev" then 0 else n + 1) ∧
    Reachable M p (enc x) ∧ step M p (enc x) (cleanBegin 1) = none ∧
    step noCeilingFixedWidth p (enc x) (cleanBegin 1) = some (enc y) ∧
    y.attemptRev = (UInt64.ofNat x.bindingRev + 1).toNat ∧ y.attemptRev = 0 ∧
    recoverAttempt y = 3 ∧ ¬ Inv p (enc y) := by
  intro p x y
  refine ⟨?_, ?_, by decide, by decide, by decide, rfl, by decide, fun h => ?_⟩
  · intro n hn
    have hn' : n ≤ 2^64 - 1 := hn
    show (UInt64.ofNat n + 1).toNat = if n = 2^64 - 1 then 0 else n + 1
    rw [UInt64.toNat_add, UInt64.toNat_ofNat']
    split <;> simp <;> omega
  · simpa [x] using idle_at_revision_reachable (p := p) 1 (2^64 - 1) (by decide) (fun h => by cases h) (Nat.le_refl _)
  · exact absurd ((props_of_inv h).phaseRebindAudit rfl).2.2.2.2.2 (by decide)

theorem neg_control_drop_binding_broken_guard (p : Params) (x : PB) (hbr : x.broken = true) :
    step M p (enc x) ⟨"rebindBegin",
      [enumV 1, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none ∧
    step M p (enc x) ⟨"rebindNoop", [boolV true, boolV true, boolV true]⟩ = none :=
  ⟨by rw [step_rebindBegin]; simp [hbr], by rw [step_rebindNoop]; simp [hbr]⟩

theorem neg_control_drop_incomplete_scan_fail_closed {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) (hreg : x.registered = true) (hph0 : x.phase = 0) :
    step M p (enc x) ⟨"rebindBegin",
      [enumV 1, boolV true, boolV true, boolV true, enumV 1,
       boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none ∧
    (x.kind = 0 →
      step M p (enc x) ⟨"registerExisting",
        [boolV true, enumV 0, enumV 1, enumV 1,
         boolV false, boolV false, boolV false, boolV false]⟩ = none) :=
  ⟨by rw [step_rebindBegin]; simp,
   fun hk0 => ((rebind_enforces_cas_nonempty_blockers_and_fail_closed hr).2.2.2
     hreg hph0 hk0 1 1 false false false false (.inl rfl) (.inr rfl) (.inl rfl)).1⟩

theorem neg_control_drop_local_start_host_check (p : Params) (x : PB) (hk2 : x.kind = 2) :
    step M p (enc x) ⟨"allowStartHost", [boolV false]⟩ = none := by
  rw [step_allowStartHost]; simp [hk2]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``bound_project_never_silently_rebound_by_register,
  ``rebind_enforces_cas_nonempty_blockers_and_fail_closed,
  ``binding_revision_monotonic_and_ceiling_safe,
  ``binding_crash_audit_soundness_and_broken_lock,
  ``binding_local_start_host_restriction,
  ``idle_at_revision_reachable,
  ``neg_control_drop_binding_ceiling_wraps_to_zero,
  ``neg_control_drop_binding_broken_guard,
  ``neg_control_drop_incomplete_scan_fail_closed,
  ``neg_control_drop_local_start_host_check
]

end KanderFormal.Proofs.ProjectBinding

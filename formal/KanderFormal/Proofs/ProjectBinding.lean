import KanderFormal.Proofs.ProjectBindingSteps

/-
Safety, registration matrix, blocker/fail-closed, revision monotonicity &
`uint64` ceiling, write-ahead crash audit soundness, `bindingBroken` latch,
local start-order host restriction, and negative-control proofs for
`Machines.ProjectBinding` (Group E4).
-/
namespace KanderFormal.Proofs.ProjectBinding

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.Scalar

/-- Inductive state invariant of `ProjectBinding`. -/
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
  refine ⟨⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩, rfl, ?_, ?_⟩
  · exact ⟨by decide, Nat.zero_le _, by decide, by decide, by decide, Nat.zero_le _, by decide⟩
  · exact ⟨fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩,
      fun h => by dsimp at h; omega,
      fun _ => ⟨rfl, rfl, rfl, rfl⟩,
      fun _ => rfl,
      fun h => by dsimp at h; omega,
      fun h => by dsimp at h; omega,
      fun h => by dsimp at h; omega,
      fun h => by dsimp at h; omega,
      fun h => by dsimp at h; omega,
      fun h => by dsimp at h; cases h⟩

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
    ⟨ml, rr, rl, ss, hc, hi_, hgl, hso, hg, hrr, hrl, hss, rfl⟩ |
    ⟨cl, rfl⟩ | rfl |
    ⟨cv, tv, em, st, ss, hc, hi_, hgl, hso, hg, rm, hss, rfl⟩ |
    ⟨cv, tv, em, rfl⟩ |
    ⟨tk, cv, tv, em, ss, hc, hi_, hgl, hso, hg, rm, htk, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩ | ⟨sh, rfl⟩
  · -- registerNew
    rw [step_registerNew] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, _, _, _, _, _, _, _, _, _, _, _⟩ := hg
      obtain ⟨_, _, hbr, _, hpk0, ha0, har0, _⟩ := P.unregClean hreg
      have hnk : newKind ml hr hl < 3 := by cases ml <;> cases hr <;> cases hl <;> decide
      refine ⟨_, rfl, ⟨hnk, Nat.zero_le _, hph, hpk, hatt, harev, by dsimp; decide⟩,
        ⟨(fun h => by dsimp at h; cases h),
         (fun h => by dsimp at h; omega),
         (fun _ => ⟨rfl, hbr, ha0, har0⟩),
         (fun _ => hpk0),
         (fun h => by dsimp at h; omega),
         (fun h => by dsimp at h; omega),
         (fun h => by dsimp at h; omega),
         (fun h => by dsimp at h; omega),
         (fun h => by dsimp at h; omega),
         (fun h => by dsimp at h; simp [hbr] at h)⟩⟩
    · cases hs
  · -- registerExisting
    rw [step_registerExisting p x hb'] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨_, _, _, hreg, hph0, _, _, _, _⟩ := hg
      have hpk0 := P.phaseIdle hph0
      by_cases hkx0 : x.kind = 0
      · obtain ⟨hr0, hbr0, ha0, har0⟩ := P.unboundClean hkx0
        have hbounds : Bounds p (regExistingNext x ml rr rl ss hc hi_ hgl hso hg) := by
          dsimp [regExistingNext]
          refine ⟨hk, hrev, ?_, ?_, hatt, harev, ?_⟩
          · dsimp; cases (regWillBindOrigin x.kind ml rr || regWillBindLocal x.kind ml rr rl ss hc hi_ hgl hso hg) <;> decide
          · dsimp; cases regWillBindOrigin x.kind ml rr <;> cases regWillBindLocal x.kind ml rr rl ss hc hi_ hgl hso hg <;> decide
          · dsimp; by_cases h0 : x.kind ≠ 0 <;>
              cases regWillBindOrigin x.kind ml rr <;>
              by_cases hrl0 : rl = 0 <;>
              cases regWillBindLocal x.kind ml rr rl ss hc hi_ hgl hso hg <;>
              simp [h0, hrl0]
        refine ⟨_, rfl, hbounds, ?_⟩
        refine ⟨fun h => by dsimp [regExistingNext] at h; simp [hreg] at h,
          fun h => by dsimp [regExistingNext] at h; omega,
          fun _ => ⟨hr0, hbr0, ha0, har0⟩, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
        · intro h; dsimp [regExistingNext] at h ⊢
          cases hwo : regWillBindOrigin x.kind ml rr <;>
            cases hwl : regWillBindLocal x.kind ml rr rl ss hc hi_ hgl hso hg <;> simp_all
        · intro h; dsimp [regExistingNext] at h ⊢
          refine ⟨hreg, hkx0, ?_, hbr0, ha0⟩
          cases hwo : regWillBindOrigin x.kind ml rr <;>
            cases hwl : regWillBindLocal x.kind ml rr rl ss hc hi_ hgl hso hg <;> simp_all
        · intro h; dsimp [regExistingNext] at h; split at h <;> omega
        · intro h; dsimp [regExistingNext] at h; split at h <;> omega
        · intro h; dsimp [regExistingNext] at h; omega
        · intro h; dsimp [regExistingNext] at h; omega
        · intro h; dsimp [regExistingNext] at h; simp [hbr0] at h
      · have hnext : regExistingNext x ml rr rl ss hc hi_ hgl hso hg =
            { x with phase := 0, pendingKind := 0, lastAction := 2 } := by
          simp [regExistingNext, regWillBindOrigin, regWillBindLocal, regWantLocalScan, hkx0]
        rw [hnext]
        refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, by dsimp; decide⟩,
          ⟨fun h => by dsimp at h; simp [hreg] at h, P.revPosBound, P.unboundClean,
           fun _ => rfl, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
           fun h => by dsimp at h; omega,
           fun h => by
             obtain ⟨r1, r2, r3, r4⟩ := P.attemptUnapplied h
             refine ⟨r1, r2, r3, ?_⟩
             rcases r4 with h2 | ⟨_, hbr⟩
             · omega
             · exact .inr ⟨rfl, hbr⟩,
           P.attemptApplied,
           fun h => by
             obtain ⟨r1, r2, _, _, r5⟩ := P.brokenState h
             exact ⟨r1, r2, rfl, rfl, r5⟩⟩⟩
    · cases hs
  · -- commitFirstBind
    rw [step_commitFirstBind p x hb'] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph1, hk0, hpkne, _⟩ := hg
      obtain ⟨hr0, hbr0, ha0, har0⟩ := P.unboundClean hk0
      refine ⟨_, rfl, ⟨hpk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, hla⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; exact absurd h hpkne,
         fun _ => rfl, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; simp [hbr0] at h⟩⟩
    · cases hs
  · -- rollbackFirstBind
    rw [step_rollbackFirstBind] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph1, hk0⟩ := hg
      obtain ⟨hr0, hbr0, ha0, har0⟩ := P.unboundClean hk0
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, by dsimp; decide⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hr0, hbr0, ha0, har0⟩,
         fun _ => rfl, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; simp [hbr0] at h⟩⟩
    · cases hs
  · -- rebindCheck
    rw [step_rebindCheck] at hs
    split at hs
    · cases hs; exact ⟨x, rfl, hb', P⟩
    · cases hs
  · -- rebindNoop
    rw [step_rebindNoop] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph0, hbr, _, _, _, hkne⟩ := hg
      have hpk0 := P.phaseIdle hph0
      refine ⟨_, rfl, ⟨hk, hrev, hph, hpk, hatt, harev, by dsimp; decide⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h, P.revPosBound, P.unboundClean,
         P.phaseIdle, P.phaseFirstBind, P.phaseRebindAudit, P.phaseRebindReplaced,
         P.attemptUnapplied, P.attemptApplied, P.brokenState⟩⟩
    · cases hs
  · -- rebindBegin
    rw [step_rebindBegin] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨_, _, hreg, hph0, hbr, _, _, _, hkne, htkne, _, _, _, hlt⟩ := hg
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, htk, by dsimp; decide, by dsimp; omega, hla⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h,
         P.revPosBound,
         fun h => by dsimp at h; exact absurd h hkne,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hkne, htkne, hbr, rfl, rfl⟩,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hkne, rfl, .inl rfl⟩,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; simp [hbr] at h⟩⟩
    · cases hs
  · -- rebindCommit
    rw [step_rebindCommit p x hb'] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph2, hbr, hkne, hpkne, ha1, harev_eq⟩ := hg
      refine ⟨_, rfl, ⟨hpk, harev, by dsimp; decide, by dsimp; decide, by dsimp; decide, harev, by dsimp; decide⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h,
         fun _ => ⟨hreg, hpkne⟩,
         fun h => by dsimp at h; exact absurd h hpkne,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hpkne, rfl, hbr, rfl, by dsimp; omega, rfl⟩,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hpkne, by dsimp; omega, Nat.le_refl _⟩,
         fun h => by dsimp at h; simp [hbr] at h⟩⟩
    · cases hs
  · -- rebindFinish
    rw [step_rebindFinish] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph3, hbr⟩ := hg
      obtain ⟨_, hkne, hpk0, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced hph3
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, hpk, hatt, harev, hla⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h, P.revPosBound, P.unboundClean,
         fun _ => hpk0, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hkne, by dsimp; omega, by dsimp; omega⟩,
         fun h => by dsimp at h; simp [hbr] at h⟩⟩
    · cases hs
  · -- rebindVoid
    rw [step_rebindVoid] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph2, hbr, _⟩ := hg
      obtain ⟨_, hkne, _, _, _, _⟩ := P.phaseRebindAudit hph2
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, by dsimp; decide, harev, hla⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h, P.revPosBound,
         fun h => by dsimp at h; exact absurd h hkne,
         fun _ => rfl, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; simp [hbr] at h⟩⟩
    · cases hs
  · -- rebindVoidFailed
    rw [step_rebindVoidFailed] at hs
    split at hs
    · rename_i hg; cases hs
      obtain ⟨hreg, hph2, hbr, ha1⟩ := hg
      obtain ⟨_, hkne, _, _, _, harev_eq⟩ := P.phaseRebindAudit hph2
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hatt, harev, hla⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h, P.revPosBound,
         fun h => by dsimp at h; exact absurd h hkne,
         fun _ => rfl, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hkne, harev_eq, .inr ⟨rfl, rfl⟩⟩,
         fun h => by dsimp at h; omega,
         fun _ => ⟨hreg, hkne, rfl, rfl, ha1⟩⟩⟩
    · cases hs
  · -- recoverOpen
    rw [step_recoverOpen p x hb'] at hs
    split at hs
    · rename_i hreg; cases hs
      have hra : recoverAttempt x < 4 := by
        unfold recoverAttempt
        split
        · split <;> decide
        · exact hatt
      have hne1 : recoverAttempt x ≠ 1 := by
        unfold recoverAttempt
        split
        · split <;> decide
        · assumption
      refine ⟨_, rfl, ⟨hk, hrev, by dsimp; decide, by dsimp; decide, hra, harev, hla⟩,
        ⟨fun h => by dsimp at h; simp [hreg] at h,
         P.revPosBound,
         fun hk0 => by
           obtain ⟨hr0, _, ha0, har0⟩ := P.unboundClean hk0
           exact ⟨hr0, rfl, by simp [recoverAttempt, ha0], har0⟩,
         fun _ => rfl, fun h => by dsimp at h; omega, fun h => by dsimp at h; omega,
         fun h => by dsimp at h; omega,
         fun h => by dsimp at h; exact absurd h hne1,
         fun ha2 => by
           dsimp at ha2
           by_cases hx1 : x.attempt = 1
           · obtain ⟨_, _, harev_eq, _⟩ := P.attemptUnapplied hx1
             have hrec3 : recoverAttempt x = 3 := by
               simp [recoverAttempt, hx1, harev_eq]
             omega
           · have hrecx : recoverAttempt x = x.attempt := by simp [recoverAttempt, hx1]
             rw [hrecx] at ha2
             exact P.attemptApplied ha2,
         fun h => by dsimp at h; cases h⟩⟩
    · cases hs
  · -- checkApplied
    rw [step_checkApplied] at hs
    split at hs
    · cases hs; exact ⟨x, rfl, hb', P⟩
    · cases hs
  · -- allowStartHost
    rw [step_allowStartHost] at hs
    split at hs
    · cases hs; exact ⟨x, rfl, hb', P⟩
    · cases hs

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

/-! ## Core safety theorems (E4) -/

/-- A bound project (`origin` or `local`) is NEVER silently rebound by
`registerExisting`:
- `origin` refuses explicit `modeLocal = true` and `reqRemote = different` (2);
- `local` refuses `reqLocal = different` (2);
- `modeLocal = true` with `reqLocal = absent` (0) is always refused;
- whenever `registerExisting` succeeds on a bound project, `kind`, `bindingRev`,
  `phase = 0`, and `pendingKind = 0` are preserved (`lastAction = keep`). -/
theorem bound_project_never_silently_rebound_by_register {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) :
    (x.kind = 1 → ∀ ml rr rl ss hc hi hgl hso hg,
      (ml = true ∨ rr = 2) →
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV rr, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ = none) ∧
    (x.kind = 2 → ∀ ml rr rl ss hc hi hgl hso hg,
      rl = 2 →
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV rr, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ = none) ∧
    (∀ rr ss hc hi hgl hso hg,
      step M p (enc x) ⟨"registerExisting",
        [boolV true, enumV rr, enumV 0, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ = none) ∧
    (x.kind ≠ 0 → ∀ ml rr rl ss hc hi hgl hso hg s',
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV rr, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ = some s' →
      s' = enc { x with phase := 0, pendingKind := 0, lastAction := 2 }) := by
  have hb := bounds_of_reach hr
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hk1 ml rr rl ss hc hi hgl hso hg hbad
    rw [step_registerExisting p x hb]
    split
    · rename_i hg; exfalso
      obtain ⟨_, _, _, _, _, _, _, h1, _⟩ := hg
      rcases h1 with hne | ⟨hml, hrr⟩
      · exact hne hk1
      · rcases hbad with rfl | rfl <;> simp_all
    · rfl
  · intro hk2 ml rr rl ss hc hi hgl hso hg hrl2
    rw [step_registerExisting p x hb]
    split
    · rename_i hg; exfalso
      obtain ⟨_, _, _, _, _, _, h2, _, _⟩ := hg
      rcases h2 with hne | hne2
      · exact hne hk2
      · exact hne2 hrl2
    · rfl
  · intro rr ss hc hi hgl hso hg
    rw [step_registerExisting p x hb]
    split
    · rename_i hg; exfalso
      obtain ⟨_, _, _, _, _, hml, _, _, _⟩ := hg
      rcases hml with h | h <;> simp_all
    · rfl
  · intro hkne ml rr rl ss hc hi hgl hso hg s' hs
    rw [step_registerExisting p x hb] at hs
    split at hs
    · cases hs
      simp [regExistingNext, regWillBindOrigin, regWillBindLocal, regWantLocalScan, hkne]
    · cases hs

/-- Explicit `rebind` enforces CAS (`expectedMatch`), non-unbound binding,
all 5 blocker categories individually, and fail-closed on BOTH
`incompleteInventory` (1) and `fatalError` (2); in contrast, automatic
(`modeLocal = false`) first-bind on an `unbound` project fails closed on
`fatalError` (2) while safely deferring to `unbound` (`lastAction = deferUnbound`)
on `incompleteInventory` (1) or any of the 5 blockers, whereas explicit
`modeLocal = true` refuses them. -/
theorem rebind_enforces_cas_nonempty_blockers_and_fail_closed {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) :
    (∀ tk cv tv em ss hc hi hgl hso hg rm,
      (x.kind = 0 ∨ em = false ∨ ss = 1 ∨ ss = 2 ∨
       hc = true ∨ hi = true ∨ hgl = true ∨ hso = true ∨ hg = true) →
      step M p (enc x) ⟨"rebindBegin",
        [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
    (∀ cv tv em ss hc hi hgl hso hg rm,
      (x.kind = 0 ∨ em = false ∨ ss = 1 ∨ ss = 2 ∨
       hc = true ∨ hi = true ∨ hgl = true ∨ hso = true ∨ hg = true) →
      step M p (enc x) ⟨"rebindCheck",
        [boolV cv, boolV tv, boolV em, boolV false, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
    (x.registered = true → x.phase = 0 → x.kind = 0 →
      ∀ ml rl hc hi hgl hso hg, rl = 1 ∨ rl = 2 →
      step M p (enc x) ⟨"registerExisting",
        [boolV ml, enumV 0, enumV rl, enumV 2,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ = none) ∧
    (x.registered = true → x.phase = 0 → x.kind = 0 →
      ∀ rl ss hc hi hgl hso hg, (rl = 1 ∨ rl = 2) → (ss = 0 ∨ ss = 1) →
      (ss = 1 ∨ hc = true ∨ hi = true ∨ hgl = true ∨ hso = true ∨ hg = true) →
      step M p (enc x) ⟨"registerExisting",
        [boolV true, enumV 0, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ = none ∧
      step M p (enc x) ⟨"registerExisting",
        [boolV false, enumV 0, enumV rl, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg]⟩ =
        some (enc { x with phase := 0, pendingKind := 0, lastAction := 3 })) := by
  have hb := bounds_of_reach hr
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro tk cv tv em ss hc hi hgl hso hg rm hbad
    rw [step_rebindBegin]
    split
    · rename_i hg; exfalso
      obtain ⟨_, _, _, _, _, _, _, hem, hkne, _, hss0, hab, _, _⟩ := hg
      rcases hbad with hk0 | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
        simp_all [anyBlocker]
    · rfl
  · intro cv tv em ss hc hi hgl hso hg rm hbad
    rw [step_rebindCheck]
    split
    · rename_i hg; exfalso
      obtain ⟨_, _, _, _, _, _, hem, hkne, hst⟩ := hg
      rcases hst with h | ⟨hss0, hab, _, _⟩
      · cases h
      · rcases hbad with hk0 | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl <;>
          simp_all [anyBlocker]
    · rfl
  · intro hreg hph0 hk0 ml rl hc hi hgl hso hg hrl
    rw [step_registerExisting p x hb]
    split
    · rename_i hg; exfalso
      obtain ⟨_, _, _, _, _, _, _, _, hscan⟩ := hg
      rcases hrl with rfl | rfl <;>
        simp_all [regWantLocalScan]
    · rfl
  · intro hreg hph0 hk0 rl ss hc hi hgl hso hg hrl hss hblk
    have hrlne : rl ≠ 0 := by rcases hrl with rfl | rfl <;> decide
    have hrllt : rl < 3 := by rcases hrl with rfl | rfl <;> decide
    have hsslt : ss < 3 := by rcases hss with rfl | rfl <;> decide
    have hssne2 : ss ≠ 2 := by rcases hss with rfl | rfl <;> decide
    have hnotclean : ss ≠ 0 ∨ anyBlocker hc hi hgl hso hg = true := by
      rcases hblk with rfl | rfl | rfl | rfl | rfl | rfl <;> simp [anyBlocker]
    constructor
    · rw [step_registerExisting p x hb]
      split
      · rename_i hg; exfalso
        obtain ⟨_, _, _, _, _, _, _, _, hscan⟩ := hg
        have hw : regWantLocalScan x.kind true 0 rl = true := by
          simp [regWantLocalScan, hk0, hrlne]
        rcases hscan with h | ⟨_, hml⟩
        · simp [hw] at h
        · rcases hml with h | ⟨hss0, hab0⟩
          · cases h
          · rcases hnotclean with hne0 | hab1
            · exact hne0 hss0
            · simp [hab0] at hab1
      · rfl
    · rw [step_registerExisting p x hb]
      have hguard : regExistingGuard x false 0 rl ss hc hi hgl hso hg := by
        refine ⟨by decide, hrllt, hsslt, hreg, hph0, .inl rfl, .inl (by omega),
          .inl (by omega), .inr ⟨hssne2, .inl rfl⟩⟩
      have hwl : regWillBindLocal 0 false 0 rl ss hc hi hgl hso hg = false := by
        rcases hnotclean with hne0 | hab1
        · simp [regWillBindLocal, hne0]
        · simp [regWillBindLocal, hab1]
      simp [hguard, regExistingNext, regWillBindOrigin, hk0, hwl, hrlne, hssne2]

/-- Binding revision monotonicity and `uint64` ceiling safety:
1. Every accepted step keeps `x.bindingRev ≤ y.bindingRev ≤ x.bindingRev + 1`
   and `y.bindingRev ≤ p "maxRev"`; only `rebindCommit` increments `bindingRev`.
2. When `room = false` (real `uint64` at `math.MaxUint64`) or `bindingRev = p "maxRev"`,
   both non-noop `rebindCheck` and `rebindBegin` are refused, while `rebindNoop`
   still succeeds without incrementing `bindingRev`. -/
theorem binding_revision_monotonic_and_ceiling_safe {p : Params} {x y : PB} {e : Event}
    (hr : Reachable M p (enc x)) (hs : step M p (enc x) e = some (enc y)) :
    x.bindingRev ≤ y.bindingRev ∧ y.bindingRev ≤ x.bindingRev + 1 ∧ y.bindingRev ≤ p "maxRev" ∧
    (e.name ≠ "rebindCommit" → y.bindingRev = x.bindingRev) ∧
    (∀ tk cv tv em ss hc hi hgl hso hg rm,
      (rm = false ∨ x.bindingRev = p "maxRev") →
      step M p (enc x) ⟨"rebindBegin",
        [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
    (∀ cv tv em ss hc hi hgl hso hg rm,
      (rm = false ∨ x.bindingRev = p "maxRev") →
      step M p (enc x) ⟨"rebindCheck",
        [boolV cv, boolV tv, boolV em, boolV false, enumV ss,
         boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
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
      ⟨ml, rr, rl, ss, hc, hi_, hgl, hso, hg, hrr, hrl, hss, rfl⟩ |
      ⟨cl, rfl⟩ | rfl |
      ⟨cv, tv, em, st, ss, hc, hi_, hgl, hso, hg, rm, hss, rfl⟩ |
      ⟨cv, tv, em, rfl⟩ |
      ⟨tk, cv, tv, em, ss, hc, hi_, hgl, hso, hg, rm, htk, hss, rfl⟩ |
      rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩ | ⟨sh, rfl⟩
    · rw [step_registerNew] at hs; split at hs
      · rename_i hg; cases enc_inj (Option.some.inj hs)
        have h0 := (P.unregClean hg.1).2.1
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => by dsimp; omega⟩
      · cases hs
    · rw [step_registerExisting p x hb] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp [regExistingNext]; omega, by dsimp [regExistingNext]; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_commitFirstBind p x hb] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rollbackFirstBind] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rebindCheck] at hs; split at hs
      · cases enc_inj (Option.some.inj hs); exact ⟨Nat.le_refl _, by omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rebindNoop] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rebindBegin] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rebindCommit p x hb] at hs; split at hs
      · rename_i hg; cases enc_inj (Option.some.inj hs)
        have heq := hg.2.2.2.2.2.2
        exact ⟨by dsimp; omega, by dsimp; omega, fun h => absurd rfl h⟩
      · cases hs
    · rw [step_rebindFinish] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rebindVoid] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_rebindVoidFailed] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_recoverOpen p x hb] at hs; split at hs
      · cases enc_inj (Option.some.inj hs)
        exact ⟨by dsimp; omega, by dsimp; omega, fun _ => rfl⟩
      · cases hs
    · rw [step_checkApplied] at hs; split at hs
      · cases enc_inj (Option.some.inj hs); exact ⟨Nat.le_refl _, by omega, fun _ => rfl⟩
      · cases hs
    · rw [step_allowStartHost] at hs; split at hs
      · cases enc_inj (Option.some.inj hs); exact ⟨Nat.le_refl _, by omega, fun _ => rfl⟩
      · cases hs
  refine ⟨hmono.1, hmono.2.1, hby.2.1, hmono.2.2, ?_, ?_, ?_⟩
  · intro tk cv tv em ss hc hi hgl hso hg rm hceil
    rw [step_rebindBegin]; split
    · rename_i hg; exfalso; rcases hceil with rfl | heq <;> simp_all <;> omega
    · rfl
  · intro cv tv em ss hc hi hgl hso hg rm hceil
    rw [step_rebindCheck]; split
    · rename_i hg; exfalso
      rcases hg.2.2.2.2.2.2.2.2 with h | ⟨_, _, hrm, hlt⟩
      · cases h
      · rcases hceil with rfl | heq <;> simp_all <;> omega
    · rfl
  · intro hreg hph0 hbr hkne
    rw [step_rebindNoop]; simp [hreg, hph0, hbr, hkne]

/-- Crash audit soundness and `bindingBroken` latch:
1. Clean idle states (`phase = 0, broken = false`) never carry an orphaned
   unapplied attempt (`attempt ≠ 1`).
2. `broken = true` blocks every rebind and `checkApplied` operation until
   `recoverOpen` runs.
3. `recoverOpen` from `rebindAuditAppended` (`phase = 2`) voids the unapplied
   attempt (`attempt = 3`), causing `checkApplied` to refuse.
4. `recoverOpen` from `rebindRegistryReplaced` (`phase = 3`) preserves
   `attempt = 2` and allows `checkApplied true` to replay cleanly. -/
theorem binding_crash_audit_soundness_and_broken_lock {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) :
    (x.phase = 0 → x.broken = false → x.attempt ≠ 1) ∧
    (x.broken = true →
      (∀ cv tv em st ss hc hi hgl hso hg rm,
        step M p (enc x) ⟨"rebindCheck",
          [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
           boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
      (∀ cv tv em, step M p (enc x) ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩ = none) ∧
      (∀ tk cv tv em ss hc hi hgl hso hg rm,
        step M p (enc x) ⟨"rebindBegin",
          [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
           boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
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
    obtain ⟨_, _, _, hcases⟩ := P.attemptUnapplied ha1
    rcases hcases with h2 | ⟨_, hbr1⟩ <;> simp_all
  · intro hbr
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro cv tv em st ss hc hi hgl hso hg rm; rw [step_rebindCheck]; simp [hbr]
    · intro cv tv em; rw [step_rebindNoop]; simp [hbr]
    · intro tk cv tv em ss hc hi hgl hso hg rm; rw [step_rebindBegin]; simp [hbr]
    · rw [step_rebindCommit p x hb]; simp [hbr]
    · rw [step_rebindFinish]; simp [hbr]
    · rw [step_rebindVoid]; simp [hbr]
    · rw [step_rebindVoidFailed]; simp [hbr]
    · intro rm; rw [step_checkApplied]; simp [hbr]
  · intro hph2
    obtain ⟨hreg, _, _, _, ha1, harev_eq⟩ := P.phaseRebindAudit hph2
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hy3 : y.attempt = 3 := by simp [y, recoverAttempt, ha1, harev_eq]
    refine ⟨y, ?_, rfl, rfl, hy3, fun rm => by rw [step_checkApplied]; simp [hy3]⟩
    rw [step_recoverOpen p x hb]; simp [hreg, y]
  · intro hph3
    obtain ⟨hreg, _, _, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced hph3
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hy2 : y.attempt = 2 := by simp [y, recoverAttempt, ha2]
    refine ⟨y, ?_, rfl, rfl, hy2, ?_⟩
    · rw [step_recoverOpen p x hb]; simp [hreg, y]
    · rw [step_checkApplied]; simp [y, recoverAttempt, hreg, ha2, harev_eq, hpos]

/-- Local-binding start-order single-host restriction (`start_orders.go`):
- `unbound` projects refuse every remote start order;
- `origin` projects accept any reported host;
- `local` projects accept a host if and only if `sameHost = true`. -/
theorem binding_local_start_host_restriction {p : Params} {x : PB}
    (_hr : Reachable M p (enc x)) (hreg : x.registered = true) :
    (x.kind = 0 → ∀ sh, step M p (enc x) ⟨"allowStartHost", [boolV sh]⟩ = none) ∧
    (x.kind = 1 → ∀ sh, step M p (enc x) ⟨"allowStartHost", [boolV sh]⟩ = some (enc x)) ∧
    (x.kind = 2 →
      step M p (enc x) ⟨"allowStartHost", [boolV true]⟩ = some (enc x) ∧
      step M p (enc x) ⟨"allowStartHost", [boolV false]⟩ = none) := by
  refine ⟨?_, ?_, ?_⟩
  · intro hk0 sh; rw [step_allowStartHost]; simp [hk0]
  · intro hk1 sh; rw [step_allowStartHost]; simp [hreg, hk1]
  · intro hk2; constructor <;> (rw [step_allowStartHost]; simp [hreg, hk2])

/-! ## Negative controls -/

/-- Negative control 1: dropping the `uint64` ceiling guard in `rebind` allows
`^uint64(0) + 1` to wrap to `0`, destroying revision monotonicity (`next = 0 < maxU64`),
whereas the proved `ProjectBinding` kernel refuses `room = false`. -/
theorem neg_control_drop_binding_ceiling_wraps_to_zero :
    let maxU64 : UInt64 := UInt64.ofNat (2^64 - 1)
    maxU64 + 1 = 0 ∧
    (∀ p : Params, ∀ x : PB,
      step M p (enc x) ⟨"rebindBegin",
        [enumV 1, boolV true, boolV true, boolV true, enumV 0,
         boolV false, boolV false, boolV false, boolV false, boolV false, boolV false]⟩ = none) := by
  refine ⟨by decide, fun p x => ?_⟩
  rw [step_rebindBegin]; simp

/-- Negative control 2: dropping the `bindingBroken` guard would admit a new
rebind write while an unvoided audit line remains on disk; the proved kernel
refuses `rebindBegin` and `rebindNoop` whenever `broken = true`. -/
theorem neg_control_drop_binding_broken_guard (p : Params) (x : PB) (hbr : x.broken = true) :
    step M p (enc x) ⟨"rebindBegin",
      [enumV 1, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none ∧
    step M p (enc x) ⟨"rebindNoop", [boolV true, boolV true, boolV true]⟩ = none := by
  constructor
  · rw [step_rebindBegin]; simp [hbr]
  · rw [step_rebindNoop]; simp [hbr]

/-- Negative control 3: dropping fail-closed on `incompleteInventory` (1) would
allow `rebind` or explicit `mode=local` registration to proceed despite missing
scan visibility; the proved kernel refuses both. -/
theorem neg_control_drop_incomplete_scan_fail_closed {p : Params} {x : PB}
    (hr : Reachable M p (enc x)) (hreg : x.registered = true) (hph0 : x.phase = 0) :
    step M p (enc x) ⟨"rebindBegin",
      [enumV 1, boolV true, boolV true, boolV true, enumV 1,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none ∧
    (x.kind = 0 →
      step M p (enc x) ⟨"registerExisting",
        [boolV true, enumV 0, enumV 1, enumV 1,
         boolV false, boolV false, boolV false, boolV false, boolV false]⟩ = none) := by
  refine ⟨?_, ?_⟩
  · rw [step_rebindBegin]; simp
  · intro hk0
    exact ((rebind_enforces_cas_nonempty_blockers_and_fail_closed hr).2.2.2
      hreg hph0 hk0 1 1 false false false false false (.inl rfl) (.inr rfl) (.inl rfl)).1

/-- Negative control 4: dropping the `sameHost` check for `local` projects
would allow a foreign host to receive a start order for a local-bound checkout;
the proved kernel refuses `allowStartHost false` on `local` projects. -/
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
  ``neg_control_drop_binding_ceiling_wraps_to_zero,
  ``neg_control_drop_binding_broken_guard,
  ``neg_control_drop_incomplete_scan_fail_closed,
  ``neg_control_drop_local_start_host_check
]

end KanderFormal.Proofs.ProjectBinding

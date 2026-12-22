import KanderFormal.Proofs.ProjectRenameSteps

namespace KanderFormal.Proofs.ProjectRename

open KanderFormal KanderFormal.Machines.ProjectRename KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (x : PR) : Prop where
  unregClean : x.registered = false →
    x.renameRev = 0 ∧ x.broken = false ∧ x.phase = 0 ∧ x.attempt = 0 ∧ x.attemptRev = 0
  attemptNone : x.attempt = 0 → x.renameRev = 0 ∧ x.attemptRev = 0 ∧ x.phase = 0 ∧ x.broken = false
  phaseAudit : x.phase = 1 →
    x.registered = true ∧ x.broken = false ∧ x.attempt = 1 ∧ x.attemptRev = x.renameRev + 1
  phaseReplaced : x.phase = 2 →
    x.registered = true ∧ x.broken = false ∧ x.attempt = 2 ∧ 0 < x.renameRev ∧
      x.attemptRev = x.renameRev
  attemptUnapplied : x.attempt = 1 →
    x.registered = true ∧ x.attemptRev = x.renameRev + 1 ∧
      (x.phase = 1 ∨ (x.phase = 0 ∧ x.broken = true))
  attemptApplied : x.attempt = 2 →
    x.registered = true ∧ x.broken = false ∧ 0 < x.attemptRev ∧ x.attemptRev = x.renameRev
  attemptVoided : x.attempt = 3 →
    x.registered = true ∧ x.broken = false ∧ x.phase = 0 ∧ x.attemptRev = x.renameRev + 1
  brokenState : x.broken = true → x.registered = true ∧ x.phase = 0 ∧ x.attempt = 1

def Inv (p : Params) (s : State) : Prop :=
  ∃ x, s = enc x ∧ Bounds p x ∧ Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨⟨false, 0, false, 0, 0, 0⟩, rfl,
    ⟨Nat.zero_le _, by decide, by decide, Nat.zero_le _⟩, ?_⟩
  props_close

theorem props_of_inv {p : Params} {x : PR} (h : Inv p (enc x)) : Props x := by
  obtain ⟨y, he, _, hp⟩ := h
  cases enc_inj he
  exact hp

theorem bounds_of_inv {p : Params} {x : PR} (h : Inv p (enc x)) : Bounds p x := by
  obtain ⟨y, he, hb, _⟩ := h
  cases enc_inj he
  exact hb

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hs : step M p s e = some s') : Inv p s' := by
  obtain ⟨x, rfl, hb, P⟩ := hi
  obtain ⟨hrev, hph, hatt, harev⟩ := hb
  have hb' : Bounds p x := ⟨hrev, hph, hatt, harev⟩
  rcases accepted_cases hs with
    rfl |
    ⟨cv, nv, em, same, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    ⟨cv, nv, em, rfl⟩ |
    ⟨cv, nv, em, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩
  · unpack_step step_registerInit at hs with hg
    obtain ⟨_, hbr, _, ha0, har0⟩ := P.unregClean hg.1
    refine ⟨_, rfl, ⟨Nat.zero_le _, hph, hatt, harev⟩, ?_⟩
    props_close
  · unpack_step step_renameCheck at hs; exact ⟨x, rfl, hb', P⟩
  · unpack_step step_renameNoop at hs; exact ⟨x, rfl, hb', P⟩
  · unpack_step step_renameBegin at hs with hg
    obtain ⟨_, ⟨hreg, hph0, hbr, _, _, _⟩, _, _, _, _, hlt⟩ := hg
    refine ⟨_, rfl, ⟨hrev, by dsimp; decide, by dsimp; decide, by dsimp; omega⟩, ?_⟩
    props_close
  · unpack_step (step_renameCommit p x hb') at hs with hg
    obtain ⟨hreg, _, hbr, _, harev_eq⟩ := hg
    refine ⟨_, rfl, ⟨harev, by dsimp; decide, by dsimp; decide, harev⟩, ?_⟩
    props_close
  · unpack_step step_renameFinish at hs with hg
    obtain ⟨hreg, hph2, hbr, ha2⟩ := hg
    obtain ⟨_, _, _, hpos, harev_eq⟩ := P.phaseReplaced hph2
    refine ⟨_, rfl, ⟨hrev, by dsimp; decide, hatt, harev⟩, ?_⟩
    props_close
  · unpack_step step_renameVoid at hs with hg
    obtain ⟨hreg, hph1, hbr, _⟩ := hg
    obtain ⟨_, _, _, harev_eq⟩ := P.phaseAudit hph1
    refine ⟨_, rfl, ⟨hrev, by dsimp; decide, by dsimp; decide, harev⟩, ?_⟩
    props_close
  · unpack_step step_renameVoidFailed at hs with hg
    obtain ⟨hreg, hph1, hbr, ha1⟩ := hg
    obtain ⟨_, _, _, harev_eq⟩ := P.phaseAudit hph1
    refine ⟨_, rfl, ⟨hrev, by dsimp; decide, hatt, harev⟩, ?_⟩
    props_close
  · unpack_step (step_recoverOpen p x hb') at hs with hreg
    have hra : recoverAttempt x < 4 := by unfold recoverAttempt; split <;> (try split) <;> omega
    refine ⟨_, rfl, ⟨hrev, by dsimp [recovered]; decide, hra, harev⟩, ?_⟩
    by_cases hx1 : x.attempt = 1
    · obtain ⟨_, harev_eq, _⟩ := P.attemptUnapplied hx1
      have hra3 : recoverAttempt x = 3 := by simp [recoverAttempt, hx1, harev_eq]
      simp only [recovered, hra3]
      props_close
    · have hrae : recoverAttempt x = x.attempt := by simp [recoverAttempt, hx1]
      simp only [recovered, hrae]
      obtain ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩ := P
      constructor <;> dsimp only <;> intro h <;> grind
  · unpack_step step_checkApplied at hs; exact ⟨x, rfl, hb', P⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

theorem props_of_reach {p : Params} {x : PR} (h : Reachable M p (enc x)) : Props x :=
  props_of_inv (reachable_inv h)

theorem bounds_of_reach {p : Params} {x : PR} (h : Reachable M p (enc x)) : Bounds p x :=
  bounds_of_inv (reachable_inv h)

abbrev Refuses (p : Params) (x : PR) (e : Event) : Prop :=
  step M p (enc x) e = none ∧ run M p (enc x) e = (enc x, false)

theorem refuses_of_none {p : Params} {x : PR} {e : Event} (h : step M p (enc x) e = none) :
    Refuses p x e := ⟨h, by simp [run, h]⟩

def checkEv (cv nv em same nc : Bool) (ss : Nat) (hc hi hso hsch rm : Bool) : Event :=
  ⟨"renameCheck", [boolV cv, boolV nv, boolV em, boolV same, boolV nc, enumV ss,
    boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩

def noopEv (cv nv em : Bool) : Event := ⟨"renameNoop", [boolV cv, boolV nv, boolV em]⟩

def beginEv (cv nv em nc : Bool) (ss : Nat) (hc hi hso hsch rm : Bool) : Event :=
  ⟨"renameBegin", [boolV cv, boolV nv, boolV em, boolV nc, enumV ss,
    boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩

theorem rename_enforces_cas_uniqueness_blockers_and_fail_closed (p : Params) (x : PR) :
    (∀ cv nv em, (x.registered = false ∨ x.broken = true ∨ x.phase ≠ 0 ∨
        cv = false ∨ nv = false ∨ em = false) →
      (∀ same nc ss hc hi hso hsch rm,
        Refuses p x (checkEv cv nv em same nc ss hc hi hso hsch rm)) ∧
      (∀ nc ss hc hi hso hsch rm, Refuses p x (beginEv cv nv em nc ss hc hi hso hsch rm)) ∧
      Refuses p x (noopEv cv nv em)) ∧
    (∀ cv nv em nc ss hc hi hso hsch rm,
      (nc = true ∨ ss ≠ 0 ∨ hc = true ∨ hi = true ∨ hso = true ∨ hsch = true ∨
        rm = false ∨ p "maxRev" ≤ x.renameRev) →
      Refuses p x (checkEv cv nv em false nc ss hc hi hso hsch rm) ∧
      Refuses p x (beginEv cv nv em nc ss hc hi hso hsch rm)) ∧
    (x.registered = true → x.phase = 0 → x.broken = false →
      (∀ nc ss hc hi hso hsch rm, ss < 3 →
        step M p (enc x) (checkEv true true true true nc ss hc hi hso hsch rm) = some (enc x)) ∧
      step M p (enc x) (noopEv true true true) = some (enc x)) := by
  refine ⟨?_, ?_, ?_⟩
  · intro cv nv em hbad
    have hn : ¬ ReadyFor x cv nv em := by
      rintro ⟨h1, h2, h3, h4, h5, h6⟩
      rcases hbad with h | h | h | h | h | h
      · rw [h1] at h; cases h
      · rw [h3] at h; cases h
      · exact h h2
      · rw [h4] at h; cases h
      · rw [h5] at h; cases h
      · rw [h6] at h; cases h
    refine ⟨?_, ?_, ?_⟩
    · intro same nc ss hc hi hso hsch rm
      apply refuses_of_none
      rw [checkEv, step_renameCheck]; exact ite_none fun h => hn h.2.1
    · intro nc ss hc hi hso hsch rm
      apply refuses_of_none
      rw [beginEv, step_renameBegin]; exact ite_none fun h => hn h.2.1
    · apply refuses_of_none
      rw [noopEv, step_renameNoop]; exact ite_none hn
  · intro cv nv em nc ss hc hi hso hsch rm hbad
    have hreal : ¬ RealAllowed p x nc ss hc hi hso hsch rm := by
      rintro ⟨h1, h2, h3, h4, h5⟩
      rcases hbad with rfl | h | rfl | rfl | rfl | rfl | rfl | h <;>
        first | (simp_all [anyBlocker]; done) | omega
    constructor <;> apply refuses_of_none
    · rw [checkEv, step_renameCheck]; apply ite_none
      rintro ⟨_, _, h | h⟩
      · cases h
      · exact hreal h
    · rw [beginEv, step_renameBegin]; apply ite_none
      exact fun h => hreal h.2.2
  · intro hreg hph hbr
    refine ⟨?_, ?_⟩
    · intro nc ss hc hi hso hsch rm hss
      rw [checkEv, step_renameCheck]; simp [ReadyFor, hreg, hph, hbr, hss]
    · rw [noopEv, step_renameNoop]; simp [ReadyFor, hreg, hph, hbr]

theorem rename_begin_accepted_iff_check (p : Params) (x : PR) (cv nv em nc : Bool) (ss : Nat)
    (hc hi hso hsch rm : Bool) :
    (step M p (enc x) (beginEv cv nv em nc ss hc hi hso hsch rm) =
        some (enc { x with phase := 1, attempt := 1, attemptRev := x.renameRev + 1 }) ↔
      step M p (enc x) (checkEv cv nv em false nc ss hc hi hso hsch rm) = some (enc x)) ∧
    (step M p (enc x) (checkEv cv nv em false nc ss hc hi hso hsch rm) = some (enc x) ↔
      ss < 3 ∧ ReadyFor x cv nv em ∧ RealAllowed p x nc ss hc hi hso hsch rm) := by
  rw [checkEv, beginEv, step_renameCheck, step_renameBegin]
  by_cases h : ss < 3 ∧ ReadyFor x cv nv em ∧ RealAllowed p x nc ss hc hi hso hsch rm
  · have h' : ss < 3 ∧ ReadyFor x cv nv em ∧
        (false = true ∨ RealAllowed p x nc ss hc hi hso hsch rm) := ⟨h.1, h.2.1, .inr h.2.2⟩
    rw [ite_eq_left h, ite_eq_left h']; exact ⟨⟨fun _ => rfl, fun _ => rfl⟩, ⟨fun _ => h, fun _ => rfl⟩⟩
  · have h' : ¬ (ss < 3 ∧ ReadyFor x cv nv em ∧
        (false = true ∨ RealAllowed p x nc ss hc hi hso hsch rm)) := by
      rintro ⟨h1, h2, h3 | h3⟩
      · cases h3
      · exact h ⟨h1, h2, h3⟩
    rw [ite_eq_right h, ite_eq_right h']
    exact ⟨⟨fun hn => (nomatch hn), fun hn => (nomatch hn)⟩,
      ⟨fun hn => (nomatch hn), fun hn => absurd hn h⟩⟩

theorem rename_revision_monotonic_and_ceiling_safe {p : Params} {x y : PR} {e : Event}
    (hr : Reachable M p (enc x)) (hs : step M p (enc x) e = some (enc y)) :
    x.renameRev ≤ y.renameRev ∧ y.renameRev ≤ p "maxRev" ∧
    (e.name ≠ "renameCommit" → y.renameRev = x.renameRev) ∧
    (e.name = "renameCommit" → y.renameRev = x.renameRev + 1) ∧
    (x.renameRev = p "maxRev" →
      y.renameRev = x.renameRev ∧
      (∀ cv nv em nc ss hc hi hso hsch rm,
        Refuses p x (checkEv cv nv em false nc ss hc hi hso hsch rm) ∧
        Refuses p x (beginEv cv nv em nc ss hc hi hso hsch rm)) ∧
      (x.registered = true → x.phase = 0 → x.broken = false →
        step M p (enc x) (noopEv true true true) = some (enc x))) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hby := bounds_of_reach (.step _ hr hs)
  have hmono : (e.name ≠ "renameCommit" → y.renameRev = x.renameRev) ∧
      (e.name = "renameCommit" → y.renameRev = x.renameRev + 1) := by
    rcases accepted_cases hs with
      rfl |
      ⟨cv, nv, em, same, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
      ⟨cv, nv, em, rfl⟩ |
      ⟨cv, nv, em, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
      rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩
    · unpack_step step_registerInit at hs with hg
      have := (P.unregClean hg.1).1
      exact ⟨fun _ => by dsimp; omega, fun h => by simp at h⟩
    · unpack_step step_renameCheck at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step step_renameNoop at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step step_renameBegin at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step (step_renameCommit p x hb) at hs with hg
      exact ⟨fun h => absurd rfl h, fun _ => hg.2.2.2.2⟩
    · unpack_step step_renameFinish at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step step_renameVoid at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step step_renameVoidFailed at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step (step_recoverOpen p x hb) at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
    · unpack_step step_checkApplied at hs; exact ⟨fun _ => rfl, fun h => by simp at h⟩
  have hle : x.renameRev ≤ y.renameRev := by
    by_cases hn : e.name = "renameCommit"
    · have := hmono.2 hn; omega
    · have := hmono.1 hn; omega
  refine ⟨hle, hby.1, hmono.1, hmono.2, fun hceil => ⟨?_, ?_, ?_⟩⟩
  · have := hby.1; omega
  · intro cv nv em nc ss hc hi hso hsch rm
    exact (rename_enforces_cas_uniqueness_blockers_and_fail_closed p x).2.1 cv nv em nc ss hc hi hso hsch rm
      (by simp [hceil])
  · exact fun h1 h2 h3 => ((rename_enforces_cas_uniqueness_blockers_and_fail_closed p x).2.2 h1 h2 h3).2

theorem rename_crash_audit_soundness_and_broken_lock {p : Params} {x : PR}
    (hr : Reachable M p (enc x)) :
    (x.phase = 0 → x.broken = false → x.attempt ≠ 1) ∧
    (x.broken = true →
      (∀ cv nv em same nc ss hc hi hso hsch rm,
        Refuses p x (checkEv cv nv em same nc ss hc hi hso hsch rm)) ∧
      (∀ cv nv em nc ss hc hi hso hsch rm,
        Refuses p x (beginEv cv nv em nc ss hc hi hso hsch rm)) ∧
      (∀ cv nv em, Refuses p x (noopEv cv nv em)) ∧
      (∀ rm, Refuses p x ⟨"checkApplied", [boolV rm]⟩) ∧
      (∀ e s', step M p (enc x) e = some s' →
        e = ⟨"recoverOpen", []⟩ ∧ s' = enc (recovered x)) ∧
      step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) ∧
      (recovered x).attempt = 3) ∧
    (x.phase = 1 →
      step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) ∧
        (recovered x).attempt = 3 ∧ (recovered x).renameRev = x.renameRev ∧
        ∀ rm, Refuses p (recovered x) ⟨"checkApplied", [boolV rm]⟩) ∧
    (x.phase = 2 →
      step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) ∧
        (recovered x).attempt = 2 ∧ (recovered x).renameRev = x.renameRev ∧
        step M p (enc (recovered x)) ⟨"checkApplied", [boolV true]⟩ = some (enc (recovered x))) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hcas := rename_enforces_cas_uniqueness_blockers_and_fail_closed p x
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hph0 hbr ha1
    rcases (P.attemptUnapplied ha1).2.2 with h2 | ⟨_, hbr1⟩
    · omega
    · rw [hbr] at hbr1; cases hbr1
  · intro hbr
    obtain ⟨hreg, hph0, ha1⟩ := P.brokenState hbr
    obtain ⟨_, harev_eq, _⟩ := P.attemptUnapplied ha1
    refine ⟨fun cv nv em => (hcas.1 cv nv em (.inr (.inl hbr))).1,
      fun cv nv em => (hcas.1 cv nv em (.inr (.inl hbr))).2.1,
      fun cv nv em => (hcas.1 cv nv em (.inr (.inl hbr))).2.2,
      fun rm => refuses_of_none (by rw [step_checkApplied]; simp [hbr]), ?_,
      by rw [step_recoverOpen p x hb]; simp [hreg],
      by simp [recovered, recoverAttempt, ha1, harev_eq]⟩
    intro e s' hs
    rcases accepted_cases hs with
      rfl |
      ⟨cv, nv, em, same, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
      ⟨cv, nv, em, rfl⟩ |
      ⟨cv, nv, em, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
      rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩
    · rw [step_registerInit] at hs; simp [hbr] at hs
    · rw [step_renameCheck] at hs; simp [ReadyFor, hbr] at hs
    · rw [step_renameNoop] at hs; simp [ReadyFor, hbr] at hs
    · rw [step_renameBegin] at hs; simp [ReadyFor, hbr] at hs
    · rw [step_renameCommit p x hb] at hs; simp [hbr] at hs
    · rw [step_renameFinish] at hs; simp [hbr] at hs
    · rw [step_renameVoid] at hs; simp [hbr] at hs
    · rw [step_renameVoidFailed] at hs; simp [hbr] at hs
    · rw [step_recoverOpen p x hb] at hs; simp [hreg] at hs; exact ⟨rfl, hs.symm⟩
    · rw [step_checkApplied] at hs; simp [hbr] at hs
  · intro hph1
    obtain ⟨hreg, _, ha1, harev_eq⟩ := P.phaseAudit hph1
    have hy3 : (recovered x).attempt = 3 := by simp [recovered, recoverAttempt, ha1, harev_eq]
    exact ⟨by rw [step_recoverOpen p x hb]; simp [hreg], hy3, rfl,
      fun _ => refuses_of_none (by rw [step_checkApplied]; simp [hy3])⟩
  · intro hph2
    obtain ⟨hreg, _, ha2, hpos, harev_eq⟩ := P.phaseReplaced hph2
    have hy2 : (recovered x).attempt = 2 := by simp [recovered, recoverAttempt, ha2]
    exact ⟨by rw [step_recoverOpen p x hb]; simp [hreg], hy2, rfl,
      by rw [step_checkApplied]; simp [recovered, recoverAttempt, hreg, ha2, harev_eq, hpos]⟩

private def weaken (name : String) (guard : Expr) : Machine :=
  { M with events := M.events.map fun ev => if ev.name = name then { ev with guard := guard } else ev }

private def noBrokenGuard : Machine :=
  weaken "renameBegin"
    (andE (f "registered") (andE (phaseIs "idle")
      (andE (a "clientValid") (andE (a "nameValid") (andE (a "expectedMatch") realRenameExpr)))))

private def noConflictOrBlockerGuard : Machine :=
  weaken "renameBegin"
    (readyExpr (andE (eq (a "scanStatus") (scanLit "clean"))
      (andE (a "room") (lt (f "renameRev") (p "maxRev")))))

theorem neg_control_drop_rename_ceiling_wraps_to_zero :
    let maxU64 : UInt64 := UInt64.ofNat (2^64 - 1)
    maxU64 + 1 = 0 ∧
    (∀ x : PR, x.attempt = 1 → x.attemptRev = (maxU64 + 1).toNat → recoverAttempt x = 3) ∧
    (∀ (p : Params) (x : PR) (rm : Bool), (rm = false ∨ x.renameRev = p "maxRev") →
      Refuses p x (beginEv true true true false 0 false false false false rm)) := by
  refine ⟨by decide, ?_, ?_⟩
  · intro x ha hz
    have hz0 : x.attemptRev = 0 := by rw [hz]; decide
    simp [recoverAttempt, ha, hz0]
  · intro p x rm h
    exact ((rename_enforces_cas_uniqueness_blockers_and_fail_closed p x).2.1
      true true true false 0 false false false false rm (by rcases h with h | h <;> simp [h])).2

theorem neg_control_drop_rename_broken_guard :
    let p : Params := fun _ => 1
    let x : PR := ⟨true, 0, true, 0, 1, 1⟩
    let y : PR := ⟨true, 0, true, 1, 1, 1⟩
    let ev := beginEv true true true false 0 false false false false true
    Reachable M p (enc x) ∧ Refuses p x ev ∧
      step noBrokenGuard p (enc x) ev = some (enc y) ∧ ¬ Inv p (enc y) := by
  intro p x y ev
  have hidle : Reachable M p (enc ⟨true, 0, false, 0, 0, 0⟩) :=
    .step ⟨"registerInit", []⟩ .init (by decide)
  have haudit : Reachable M p (enc ⟨true, 0, false, 1, 1, 1⟩) := .step ev hidle (by decide)
  have hreach : Reachable M p (enc x) := .step ⟨"renameVoidFailed", []⟩ haudit (by decide)
  refine ⟨hreach, refuses_of_none (by decide), by decide, fun h => ?_⟩
  exact absurd ((props_of_inv h).phaseAudit rfl).2.1 (by decide)

theorem neg_control_drop_rename_conflict_or_blocker_guard :
    let p : Params := fun _ => 1
    let x : PR := ⟨true, 0, false, 0, 0, 0⟩
    let y : PR := ⟨true, 0, false, 1, 1, 1⟩
    Reachable M p (enc x) ∧
      ∀ bad ∈ [beginEv true true true true 0 false false false false true,
        beginEv true true true false 0 true false false false true,
        beginEv true true true false 0 false true false false true,
        beginEv true true true false 0 false false true false true,
        beginEv true true true false 0 false false false true true],
        Refuses p x bad ∧ step noConflictOrBlockerGuard p (enc x) bad = some (enc y) := by
  intro p x y
  refine ⟨.step ⟨"registerInit", []⟩ .init (by decide), ?_⟩
  intro bad hbad
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hbad
  rcases hbad with rfl | rfl | rfl | rfl | rfl <;>
    exact ⟨refuses_of_none (by decide), by decide⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``rename_enforces_cas_uniqueness_blockers_and_fail_closed,
  ``rename_begin_accepted_iff_check,
  ``rename_revision_monotonic_and_ceiling_safe,
  ``rename_crash_audit_soundness_and_broken_lock,
  ``neg_control_drop_rename_ceiling_wraps_to_zero,
  ``neg_control_drop_rename_broken_guard,
  ``neg_control_drop_rename_conflict_or_blocker_guard
]

end KanderFormal.Proofs.ProjectRename

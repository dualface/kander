import KanderFormal.Proofs.ProjectPolicySteps

namespace KanderFormal.Proofs.ProjectPolicy

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (x : PP) : Prop where
  epochIffRevPos : x.hasEpoch = true ↔ 0 < x.rev
  phaseAudit : x.writePhase = 1 →
    x.broken = false ∧ x.attempt = 1 ∧ x.attemptRev = x.rev + 1 ∧ x.attemptSameEpoch = true
  phaseReplaced : x.writePhase = 2 →
    x.broken = false ∧ x.attempt = 2 ∧ 0 < x.rev ∧ x.attemptRev = x.rev ∧ x.attemptSameEpoch = true
  attemptUnapplied : x.attempt = 1 →
    x.attemptRev = x.rev + 1 ∧ x.attemptSameEpoch = true ∧ (x.writePhase = 1 ∨ x.broken = true)
  attemptApplied : x.attempt = 2 →
    0 < x.rev ∧ x.attemptSameEpoch = true ∧ x.attemptRev ≤ x.rev
  brokenIdle : x.broken = true → x.writePhase = 0 ∧ x.attempt = 1

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have : x = ⟨0, false, false, 0, 0, 0, false, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this; props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with
    ⟨cv, vv, re, sv, rfl⟩ | ⟨exp, rm, cv, vv, sv, _, rfl⟩ |
    rfl | rfl | rfl | rfl | ⟨df, dr, de, dv, rfl⟩ | ⟨km, rfl⟩ |
    ⟨rr, _, rfl⟩ | ⟨cr, rr, bmv, bme, _, rfl⟩ | ⟨bmv, rfl⟩ |
    ⟨aml, sr, lr, rl, na, hd, dom, rfl⟩ | ⟨cs, se, ngb, nrp, _, rfl⟩ | ⟨cs, se, ngb, _, rfl⟩
  · unpack_step step_admitPut at h; exact P
  · unpack_step step_writeBegin at h with hg
    have hbr := hg.2.2.1
    preserve_inv { P with phaseAudit := fun _ => ⟨hbr, rfl, rfl, rfl⟩, attemptUnapplied := fun _ => ⟨rfl, rfl, .inl rfl⟩ }
  · unpack_step (step_writeCommit p x hb) at h with hg
    obtain ⟨_, _, _, hse⟩ := P.phaseAudit hg.1
    have hbr := hg.2.1; have harev := hg.2.2.2
    props_close
  · unpack_step step_writeFinish at h with hg
    obtain ⟨_, ha2, hpos, harev, hse⟩ := P.phaseReplaced hg.1
    have hbr := hg.2
    preserve_inv { P with attemptApplied := fun _ => ⟨hpos, hse, by dsimp; omega⟩ }
  · unpack_step step_writeVoid at h with hg
    have hbr := hg.2.1
    preserve_inv P
  · unpack_step step_writeVoidFailed at h with hg
    obtain ⟨_, ha1, harev, hse⟩ := P.phaseAudit hg.1
    preserve_inv { P with attemptUnapplied := fun _ => ⟨harev, hse, .inr rfl⟩, brokenIdle := fun _ => ⟨rfl, ha1⟩ }
  · unpack_step (step_recoverOpen p x hb) at h
    preserve_inv { P with
      attemptUnapplied := fun h1 => by
        dsimp [recoverAttempt] at h1
        by_cases ha1 : x.attempt = 1
        · simp [ha1] at h1; split at h1 <;> omega
        · simp [ha1] at h1,
      attemptApplied := fun h2 => by
        dsimp [recoverAttempt] at h2
        by_cases ha1 : x.attempt = 1
        · simp [ha1] at h2; exact h2
        · simp [ha1] at h2; exact P.attemptApplied h2 }
  · unpack_step step_checkApplied at h; exact P
  · unpack_step step_requireCurrent at h; exact P
  · unpack_step step_checkSnapshotClaim at h; preserve_inv P
  · unpack_step step_selectSnapshotSource at h; preserve_inv P
  · unpack_step step_checkBatchRole at h; preserve_inv P
  · unpack_step step_cacheBehind at h; exact P
  · unpack_step step_cacheStore at h; exact P

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem bounds_of_reach {p : Params} {x : PP} (hr : Reachable M p (enc x)) : Bounds p x := by
  obtain ⟨y, hy, hb⟩ := shape (reachable_inv hr).1
  cases enc_inj hy
  exact hb

theorem props_of_reach {p : Params} {x : PP} (hr : Reachable M p (enc x)) : Props x :=
  (reachable_inv hr).2 x rfl

theorem policy_revision_monotonic_and_ceiling_safe {p : Params} {x y : PP} {s' : State} {e : Event}
    (hr : Reachable M p (enc x)) (h : step M p (enc x) e = some s') (hy : s' = enc y) :
    x.rev ≤ y.rev ∧ y.rev ≤ x.rev + 1 ∧
      (x.hasEpoch = true → y.hasEpoch = true) ∧
      (y.hasEpoch = true ↔ 0 < y.rev) ∧
      (∀ exp cv vv sv, step M p (enc x)
        ⟨"writeBegin", [natV exp, boolV false, boolV cv, boolV vv, boolV sv]⟩ = none) ∧
      (x.rev = p "maxRev" → ∀ exp rm cv vv sv, step M p (enc x)
        ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ = none) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hr' : Reachable M p (enc y) := hy ▸ .step e hr h
  have Py := props_of_reach hr'
  subst hy
  have hmono : x.rev ≤ y.rev ∧ y.rev ≤ x.rev + 1 := by
    rcases accepted_cases h with
      ⟨cv, vv, re, sv, rfl⟩ | ⟨exp, rm, cv, vv, sv, _, rfl⟩ |
      rfl | rfl | rfl | rfl | ⟨df, dr, de, dv, rfl⟩ | ⟨km, rfl⟩ |
      ⟨rr, _, rfl⟩ | ⟨cr, rr, bmv, bme, _, rfl⟩ | ⟨bmv, rfl⟩ |
      ⟨aml, sr, lr, rl, na, hd, dom, rfl⟩ | ⟨cs, se, ngb, nrp, _, rfl⟩ | ⟨cs, se, ngb, _, rfl⟩
    · unpack_step step_admitPut at h; omega
    · unpack_step step_writeBegin at h; dsimp; omega
    · unpack_step (step_writeCommit p x hb) at h with hg; have := hg.2.2.2; dsimp; omega
    · unpack_step step_writeFinish at h; dsimp; omega
    · unpack_step step_writeVoid at h; dsimp; omega
    · unpack_step step_writeVoidFailed at h; dsimp; omega
    · unpack_step (step_recoverOpen p x hb) at h; dsimp; omega
    · unpack_step step_checkApplied at h; omega
    · unpack_step step_requireCurrent at h; omega
    · unpack_step step_checkSnapshotClaim at h; dsimp; omega
    · unpack_step step_selectSnapshotSource at h; dsimp; omega
    · unpack_step step_checkBatchRole at h; dsimp; omega
    · unpack_step step_cacheBehind at h; omega
    · unpack_step step_cacheStore at h; omega
  exact ⟨hmono.1, hmono.2, fun hhe => Py.epochIffRevPos.mpr (by have := P.epochIffRevPos.mp hhe; omega),
    Py.epochIffRevPos,
    fun _ _ _ _ => by rw [step_writeBegin]; simp,
    fun hmax _ _ _ _ _ => by rw [step_writeBegin]; simp [hmax]⟩

theorem writeBegin_cas_mismatch_refused (p : Params) (x : PP) {exp : Nat} (hne : exp ≠ x.rev)
    (rm cv vv sv : Bool) :
    step M p (enc x) ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ = none := by
  rw [step_writeBegin]; simp [hne]

theorem policy_broken_blocks_writes_until_recovery {p : Params} {x : PP}
    (hr : Reachable M p (enc x)) (hbr : x.broken = true) :
    (∀ cv vv re sv, step M p (enc x) ⟨"admitPut", [boolV cv, boolV vv, boolV re, boolV sv]⟩ = none) ∧
    (∀ exp rm cv vv sv, step M p (enc x) ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ = none) ∧
    (step M p (enc x) ⟨"writeCommit", []⟩ = none) ∧
    (step M p (enc x) ⟨"writeFinish", []⟩ = none) ∧
    (step M p (enc x) ⟨"writeVoid", []⟩ = none) ∧
    (step M p (enc x) ⟨"writeVoidFailed", []⟩ = none) ∧
    (∀ km, step M p (enc x) ⟨"checkApplied", [boolV km]⟩ = none) ∧
    (let df := decide (0 < x.rev)
     ∃ y, step M p (enc x) ⟨"recoverOpen", [boolV df, boolV df, boolV x.hasEpoch, boolV df]⟩ = some (enc y) ∧
       y.broken = false ∧ y.writePhase = 0 ∧ y.attempt ≠ 1) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  refine ⟨fun _ _ _ _ => by rw [step_admitPut]; simp [hbr],
    fun _ _ _ _ _ => by rw [step_writeBegin]; simp [hbr],
    by rw [step_writeCommit p x hb]; simp [hbr],
    by rw [step_writeFinish]; simp [hbr],
    by rw [step_writeVoid]; simp [hbr],
    by rw [step_writeVoidFailed]; simp [hbr],
    fun _ => by rw [step_checkApplied]; simp [hbr], ?_⟩
  dsimp only
  let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
  have hne1 : y.attempt ≠ 1 := by dsimp [y, recoverAttempt]; split <;> (try split) <;> omega
  by_cases hz : x.rev = 0
  · have hhe : x.hasEpoch = false := by cases h : x.hasEpoch with | false => rfl | true => have := P.epochIffRevPos.mp h; omega
    exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hz, hhe, y], rfl, rfl, hne1⟩
  · have hpos : 0 < x.rev := by omega
    have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
    exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hpos, hhe, y], rfl, rfl, hne1⟩

theorem policy_crash_audit_soundness {p : Params} {x : PP} (hr : Reachable M p (enc x)) :
    (x.writePhase = 0 → x.broken = false → x.attempt ≠ 1) ∧
    (x.writePhase = 1 →
      let df := decide (0 < x.rev)
      ∃ y, step M p (enc x) ⟨"recoverOpen", [boolV df, boolV df, boolV x.hasEpoch, boolV df]⟩ = some (enc y) ∧
        y.rev = x.rev ∧ y.hasEpoch = x.hasEpoch ∧ y.broken = false ∧ y.writePhase = 0 ∧ y.attempt = 3 ∧
        step M p (enc y) ⟨"recoverOpen", [boolV df, boolV df, boolV y.hasEpoch, boolV df]⟩ = some (enc y) ∧
        ∀ km, step M p (enc y) ⟨"checkApplied", [boolV km]⟩ = none) ∧
    (x.writePhase = 2 →
      ∃ y, step M p (enc x) ⟨"recoverOpen", [boolV true, boolV true, boolV true, boolV true]⟩ = some (enc y) ∧
        y.rev = x.rev ∧ y.hasEpoch = true ∧ y.broken = false ∧ y.writePhase = 0 ∧ y.attempt = 2 ∧
        step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y)) ∧
    (∀ z : PP, z.attempt = 3 → ∀ km, step M p (enc z) ⟨"checkApplied", [boolV km]⟩ = none) ∧
    (∀ z : PP, z.writePhase = 0 → z.broken = false → z.attempt = 2 →
      0 < z.rev → z.attemptSameEpoch = true → z.attemptRev ≤ z.rev →
      step M p (enc z) ⟨"checkApplied", [boolV true]⟩ = some (enc z)) ∧
    (∀ z : PP, Bounds p z → ∀ dr de dv, (dr = false ∨ de = false ∨ dv = false) →
      step M p (enc z) ⟨"recoverOpen", [boolV true, boolV dr, boolV de, boolV dv]⟩ = none) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  refine ⟨?_, ?_, ?_,
    fun _ hz _ => by rw [step_checkApplied]; simp [hz],
    fun _ h0 hb0 ha2 hp hse hle => by rw [step_checkApplied]; simp [h0, hb0, ha2, hp, hse, hle],
    fun z hbz dr de dv hbad => by rw [step_recoverOpen p z hbz]; rcases hbad with rfl | rfl | rfl <;> simp⟩
  · intro hwp0 hbr0 ha1
    rcases (P.attemptUnapplied ha1).2.2 with h1 | hbr1 <;> simp_all
  · intro hwp1
    obtain ⟨_, ha1, harev, _⟩ := P.phaseAudit hwp1
    dsimp only
    let y := { x with broken := false, writePhase := 0, attempt := 3 }
    have hrec : recoverAttempt x = 3 := by simp [recoverAttempt, ha1, harev]
    have hby : Bounds p y := ⟨hb.1, by simp [y], by simp [y], hb.2.2.2⟩
    by_cases hz : x.rev = 0
    · have hhe : x.hasEpoch = false := by cases h : x.hasEpoch with | false => rfl | true => have := P.epochIffRevPos.mp h; omega
      exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hz, hhe, hrec, y], rfl, rfl, rfl, rfl, rfl,
        by rw [step_recoverOpen p y hby]; simp [hz, hhe, y, recoverAttempt],
        fun _ => by rw [step_checkApplied]; simp [y]⟩
    · have hpos : 0 < x.rev := by omega
      have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
      exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hpos, hhe, hrec, y], rfl, rfl, rfl, rfl, rfl,
        by rw [step_recoverOpen p y hby]; simp [hpos, hhe, y, recoverAttempt],
        fun _ => by rw [step_checkApplied]; simp [y]⟩
  · intro hwp2
    obtain ⟨_, ha2, hpos, harev, hse⟩ := P.phaseReplaced hwp2
    have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
    let y := { x with broken := false, writePhase := 0, attempt := 2 }
    have hrec : recoverAttempt x = 2 := by simp [recoverAttempt, ha2]
    exact ⟨y, by rw [step_recoverOpen p x hb]; simp [hpos, hhe, hrec, y], rfl, hhe, rfl, rfl, rfl,
      by rw [step_checkApplied]; simp [y, hpos, hse, harev]⟩

theorem policy_enforcement_guards (p : Params) (x : PP) :
    (0 < x.rev → ∀ rr, rr ≠ x.rev → step M p (enc x) ⟨"requireCurrent", [natV rr]⟩ = none) ∧
    (x.rev = 0 → ∀ rr, rr ≤ p "maxRev" → step M p (enc x) ⟨"requireCurrent", [natV rr]⟩ = some (enc x)) ∧
    (∀ rr bmv, step M p (enc x) ⟨"checkSnapshotClaim", [boolV true, natV rr, boolV bmv, boolV true]⟩ = none) ∧
    (∀ rr bme, step M p (enc x) ⟨"checkSnapshotClaim", [boolV true, natV rr, boolV false, boolV bme]⟩ = none) ∧
    (0 < x.rev → ∀ rr, rr ≠ x.rev →
      step M p (enc x) ⟨"checkSnapshotClaim", [boolV true, natV rr, boolV true, boolV false]⟩ = none) ∧
    (∀ rr, rr ≤ p "maxRev" →
      step M p (enc x) ⟨"checkSnapshotClaim", [boolV false, natV rr, boolV false, boolV true]⟩ =
        some (enc { x with lastSnapshotFromPolicy := decide (0 < x.rev) })) ∧
    (∀ rr, step M p (enc x) ⟨"checkSnapshotClaim", [boolV false, natV rr, boolV false, boolV false]⟩ = none) ∧
    (0 < x.rev → ∀ bmv, step M p (enc x) ⟨"selectSnapshotSource", [boolV bmv]⟩ =
      some (enc { x with lastSnapshotFromPolicy := true })) ∧
    (x.rev = 0 → step M p (enc x) ⟨"selectSnapshotSource", [boolV false]⟩ = none ∧
      step M p (enc x) ⟨"selectSnapshotSource", [boolV true]⟩ =
        some (enc { x with lastSnapshotFromPolicy := false })) ∧
    (0 < x.rev → ∀ aml sr lr hd dom,
      (if aml then lr else sr) = true → (hd = false ∨ dom = false) →
      step M p (enc x)
        ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV true, boolV true, boolV hd, boolV dom]⟩ = none) ∧
    (0 < x.rev → ∀ hd dom, (hd = false ∨ dom = false) →
      step M p (enc x)
        ⟨"checkBatchRole", [boolV true, boolV false, boolV true, boolV true, boolV true, boolV hd, boolV dom]⟩ = none) ∧
    (0 < x.rev → ∀ aml sr lr,
      (if aml then lr else sr) = true →
      step M p (enc x)
        ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (enc { x with lastRecordDecision := true })) ∧
    (∀ aml sr lr rl na hd dom,
      roleNeedsDecision x.rev aml sr lr rl na = false →
      step M p (enc x)
        ⟨"checkBatchRole", [boolV aml, boolV sr, boolV lr, boolV rl, boolV na, boolV hd, boolV dom]⟩ =
        some (enc { x with lastRecordDecision := false })) ∧
    (∀ cs, (cs = 2 ∨ cs = 3) →
      step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV true, boolV false, boolV true]⟩ = none ∧
      step M p (enc x) ⟨"cacheStore", [enumV cs, boolV true, boolV false]⟩ = none ∧
      step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV true, boolV true, boolV true]⟩ = some (enc x) ∧
      step M p (enc x) ⟨"cacheStore", [enumV cs, boolV true, boolV true]⟩ = some (enc x) ∧
      step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV false, boolV false, boolV false]⟩ = some (enc x) ∧
      step M p (enc x) ⟨"cacheStore", [enumV cs, boolV false, boolV false]⟩ = some (enc x)) ∧
    (∀ cs, (cs = 0 ∨ cs = 1) →
      step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV true, boolV false, boolV false]⟩ = none ∧
      step M p (enc x) ⟨"cacheBehind", [enumV cs, boolV true, boolV false, boolV true]⟩ = some (enc x) ∧
      step M p (enc x) ⟨"cacheStore", [enumV cs, boolV true, boolV false]⟩ = some (enc x)) := by
  refine ⟨fun hpos _ hne => by rw [step_requireCurrent]; simp [hne]; omega,
    fun hz _ hrr => by rw [step_requireCurrent]; simp [hz, hrr],
    fun _ _ => by rw [step_checkSnapshotClaim]; simp,
    fun _ _ => by rw [step_checkSnapshotClaim]; simp,
    fun hpos _ hne => by rw [step_checkSnapshotClaim]; simp [hne]; omega,
    fun _ hrr => by rw [step_checkSnapshotClaim]; simp [hrr],
    fun _ => by rw [step_checkSnapshotClaim]; simp,
    fun hpos _ => by rw [step_selectSnapshotSource]; simp [hpos],
    fun hz => ⟨by rw [step_selectSnapshotSource]; simp [hz], by rw [step_selectSnapshotSource]; simp [hz]⟩,
    fun hpos aml sr lr hd dom hreq hbad => by
      rw [step_checkBatchRole]; rcases hbad with rfl | rfl <;> simp [roleNeedsDecision, hpos, hreq],
    fun hpos hd dom hbad => by
      rw [step_checkBatchRole]; rcases hbad with rfl | rfl <;> simp [roleNeedsDecision, hpos],
    fun hpos aml sr lr hreq => by rw [step_checkBatchRole]; simp [roleNeedsDecision, hpos, hreq],
    fun _ _ _ _ _ _ _ hno => by rw [step_checkBatchRole]; simp [hno],
    fun _ hcs => by rcases hcs with rfl | rfl <;> simp [step_cacheBehind, step_cacheStore],
    fun _ hcs => by rcases hcs with rfl | rfl <;> simp [step_cacheBehind, step_cacheStore]⟩

structure PolicyWithEpoch (Epoch : Type) where
  st : PP
  epoch : Option Epoch
  pendingEpoch : Option Epoch
  deriving DecidableEq, Repr

def nextEpoch {Epoch : Type} (fresh : Epoch) (x : PolicyWithEpoch Epoch) (e : Event) :
    Option Epoch × Option Epoch :=
  if e.name = "writeBegin" then
    (x.epoch, if x.st.rev = 0 then some fresh else x.epoch)
  else if e.name = "writeCommit" then
    (x.pendingEpoch, x.pendingEpoch)
  else if e.name = "writeFinish" ∨ e.name = "writeVoid" ∨
      e.name = "writeVoidFailed" ∨ e.name = "recoverOpen" then
    (x.epoch, none)
  else
    (x.epoch, x.pendingEpoch)

def EpochStep {Epoch : Type} (p : Params) (fresh : Epoch)
    (x : PolicyWithEpoch Epoch) (e : Event) (y : PolicyWithEpoch Epoch) : Prop :=
  step M p (enc x.st) e = some (enc y.st) ∧
    (y.epoch, y.pendingEpoch) = nextEpoch fresh x e

inductive EpochReachable {Epoch : Type} (p : Params) : PolicyWithEpoch Epoch → Prop where
  | init : EpochReachable p ⟨⟨0, false, false, 0, 0, 0, false, false, false⟩, none, none⟩
  | step (fresh : Epoch) (e : Event) {x y : PolicyWithEpoch Epoch} :
      EpochReachable p x → EpochStep p fresh x e y → EpochReachable p y

inductive EpochTrace {Epoch : Type} (p : Params) :
    PolicyWithEpoch Epoch → PolicyWithEpoch Epoch → Prop where
  | refl (x : PolicyWithEpoch Epoch) : EpochTrace p x x
  | cons (fresh : Epoch) (e : Event) {x y z : PolicyWithEpoch Epoch} :
      EpochStep p fresh x e y → EpochTrace p y z → EpochTrace p x z

structure EpochInv {Epoch : Type} (p : Params) (x : PolicyWithEpoch Epoch) : Prop where
  reach : Reachable M p (enc x.st)
  epochMatches : x.st.hasEpoch = x.epoch.isSome
  pendingAtAudit : x.st.writePhase = 1 →
    (x.st.rev = 0 → x.pendingEpoch.isSome = true) ∧
    (0 < x.st.rev → x.pendingEpoch = x.epoch)

private theorem epoch_inv_step {Epoch : Type} {p : Params} {fresh : Epoch}
    {x y : PolicyWithEpoch Epoch} {e : Event}
    (hi : EpochInv p x) (hs : EpochStep p fresh x e y) : EpochInv p y := by
  obtain ⟨hstep, hne⟩ := hs
  have hb := bounds_of_reach hi.reach
  have P := props_of_reach hi.reach
  have hcheck : y.st.hasEpoch = y.epoch.isSome ∧
      (y.st.writePhase = 1 →
        (y.st.rev = 0 → y.pendingEpoch.isSome = true) ∧
        (0 < y.st.rev → y.pendingEpoch = y.epoch)) := by
    rcases accepted_cases hstep with
      ⟨cv, vv, re, sv, rfl⟩ | ⟨exp, rm, cv, vv, sv, _, rfl⟩ |
      rfl | rfl | rfl | rfl | ⟨df, dr, de, dv, rfl⟩ | ⟨km, rfl⟩ |
      ⟨rr, _, rfl⟩ | ⟨cr, rr, bmv, bme, _, rfl⟩ | ⟨bmv, rfl⟩ |
      ⟨aml, sr, lr, rl, na, hd, dom, rfl⟩ | ⟨cs, se, ngb, nrp, _, rfl⟩ | ⟨cs, se, ngb, _, rfl⟩
    · unpack_step step_admitPut at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_writeBegin at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]
      exact ⟨hi.epochMatches, fun _ => ⟨fun hz => by dsimp at hz; simp [hz],
        fun hpos => by dsimp at hpos; simp [show x.st.rev ≠ 0 by omega]⟩⟩
    · unpack_step (step_writeCommit p x.st hb) at hstep with hg
      simp [nextEpoch] at hne; rw [hstep, hne.1]
      refine ⟨?_, fun h1 => by simp at h1⟩
      by_cases hz : x.st.rev = 0
      · exact ((hi.pendingAtAudit hg.1).1 hz).symm
      · have hpos : 0 < x.st.rev := by omega
        rw [(hi.pendingAtAudit hg.1).2 hpos, ← hi.epochMatches]
        exact (P.epochIffRevPos.mpr hpos).symm
    · unpack_step step_writeFinish at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1]; exact ⟨hi.epochMatches, fun h1 => by simp at h1⟩
    · unpack_step step_writeVoid at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1]; exact ⟨hi.epochMatches, fun h1 => by simp at h1⟩
    · unpack_step step_writeVoidFailed at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1]; exact ⟨hi.epochMatches, fun h1 => by simp at h1⟩
    · unpack_step (step_recoverOpen p x.st hb) at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1]; exact ⟨hi.epochMatches, fun h1 => by simp at h1⟩
    · unpack_step step_checkApplied at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_requireCurrent at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_checkSnapshotClaim at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_selectSnapshotSource at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_checkBatchRole at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_cacheBehind at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
    · unpack_step step_cacheStore at hstep
      simp [nextEpoch] at hne; rw [hstep, hne.1, hne.2]; exact ⟨hi.epochMatches, hi.pendingAtAudit⟩
  exact ⟨.step e hi.reach hstep, hcheck.1, hcheck.2⟩

theorem epoch_reachable_inv {Epoch : Type} {p : Params} {x : PolicyWithEpoch Epoch}
    (hr : EpochReachable p x) : EpochInv p x := by
  induction hr with
  | init => exact ⟨Reachable.init, rfl, fun h => by simp at h⟩
  | step _ _ _ hs ih => exact epoch_inv_step ih hs

theorem policy_epoch_value_immutable_step {Epoch : Type} {p : Params} {fresh : Epoch}
    {x y : PolicyWithEpoch Epoch} {e : Event} {id : Epoch}
    (hr : EpochReachable p x) (hs : EpochStep p fresh x e y) (heq : x.epoch = some id) :
    y.epoch = some id := by
  have hi := epoch_reachable_inv hr
  have hpos : 0 < x.st.rev := (props_of_reach hi.reach).epochIffRevPos.mp (by rw [hi.epochMatches, heq]; rfl)
  obtain ⟨hstep, hne⟩ := hs
  by_cases hwb : e.name = "writeBegin"
  · simp [nextEpoch, hwb] at hne; rw [hne.1, heq]
  · by_cases hwc : e.name = "writeCommit"
    · simp [nextEpoch, hwc] at hne
      have hb := bounds_of_reach hi.reach
      have hphase : x.st.writePhase = 1 := by
        rcases accepted_cases hstep with
          ⟨_, _, _, _, rfl⟩ | ⟨_, _, _, _, _, _, rfl⟩ |
          rfl | rfl | rfl | rfl | ⟨_, _, _, _, rfl⟩ | ⟨_, rfl⟩ |
          ⟨_, _, rfl⟩ | ⟨_, _, _, _, _, rfl⟩ | ⟨_, rfl⟩ |
          ⟨_, _, _, _, _, _, _, rfl⟩ | ⟨_, _, _, _, _, rfl⟩ | ⟨_, _, _, _, rfl⟩
        all_goals try simp at hwc
        unpack_step (step_writeCommit p x.st hb) at hstep with hg; exact hg.1
      rw [hne.1, (hi.pendingAtAudit hphase).2 hpos, heq]
    · by_cases hclear : e.name = "writeFinish" ∨ e.name = "writeVoid" ∨
          e.name = "writeVoidFailed" ∨ e.name = "recoverOpen" <;>
        (simp [nextEpoch, hwb, hwc, hclear] at hne; rw [hne.1, heq])

theorem policy_epoch_value_immutable_trace {Epoch : Type} {p : Params}
    {x z : PolicyWithEpoch Epoch} {id : Epoch}
    (hr : EpochReachable p x) (ht : EpochTrace p x z) (heq : x.epoch = some id) :
    z.epoch = some id := by
  induction ht with
  | refl _ => exact heq
  | cons fresh e hs _ ih => exact ih (.step fresh e hr hs) (policy_epoch_value_immutable_step hr hs heq)

theorem policy_epoch_established_on_first_commit {Epoch : Type} {p : Params}
    {x : PolicyWithEpoch Epoch} (fresh : Epoch)
    (hr : EpochReachable p x) (hrev0 : x.st.rev = 0)
    (hidle : x.st.writePhase = 0) (hnotbr : x.st.broken = false)
    (hmax : 1 ≤ p "maxRev") :
    x.epoch = none ∧
    ∃ z, EpochTrace p x z ∧ z.st.rev = 1 ∧ z.st.hasEpoch = true ∧ z.epoch = some fresh ∧
      ∀ w, EpochTrace p z w → w.epoch = some fresh := by
  have hi := epoch_reachable_inv hr
  have P := props_of_reach hi.reach
  have hhe0 : x.st.hasEpoch = false := by cases h : x.st.hasEpoch with | false => rfl | true => have := P.epochIffRevPos.mp h; omega
  have heqNone : x.epoch = none := by cases hx : x.epoch with | none => rfl | some _ => have := hi.epochMatches; simp [hhe0, hx] at this
  let s1 : PP := { x.st with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  let y1 : PolicyWithEpoch Epoch := ⟨s1, x.epoch, some fresh⟩
  have hlt0 : 0 < p "maxRev" := by omega
  have hs1 : EpochStep p fresh x
      ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ y1 :=
    ⟨by rw [step_writeBegin]; simp [hidle, hnotbr, hrev0, hlt0, s1, y1], by simp [nextEpoch, hrev0, y1]⟩
  have hry1 : EpochReachable p y1 := .step fresh _ hr hs1
  let s2 : PP := { s1 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  let y2 : PolicyWithEpoch Epoch := ⟨s2, some fresh, some fresh⟩
  have hs2 : EpochStep p fresh y1 ⟨"writeCommit", []⟩ y2 :=
    ⟨by rw [step_writeCommit p s1 (bounds_of_reach (epoch_reachable_inv hry1).reach)]; simp [s1, s2, y2, hnotbr, hrev0],
     by simp [nextEpoch, y1, y2]⟩
  have hry2 : EpochReachable p y2 := .step fresh _ hry1 hs2
  exact ⟨heqNone, y2, .cons fresh _ hs1 (.cons fresh _ hs2 (.refl y2)), rfl, rfl, rfl,
    fun _ htw => policy_epoch_value_immutable_trace hry2 htw rfl⟩

theorem neg_control_drop_policy_ceiling_wraps_to_zero :
    let maxU64 : Nat := 2 ^ 64 - 1
    (maxU64 + 1) % (2 ^ 64) = 0 ∧ ¬(maxU64 ≤ (maxU64 + 1) % (2 ^ 64)) := by
  decide

theorem neg_control_drop_broken_guard :
    ∃ x : PP, x.broken = true ∧ x.writePhase = 0 ∧ x.attempt = 1 ∧
      step M (fun _ => 2) (enc x)
        ⟨"writeBegin", [natV x.rev, boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
      (x.writePhase = 0 ∧ x.rev < 2) :=
  ⟨⟨1, true, true, 0, 1, 2, true, false, false⟩, rfl, rfl, rfl, by rw [step_writeBegin]; simp, rfl, by decide⟩

theorem neg_control_drop_member_decision_check :
    let x : PP := ⟨1, true, false, 0, 2, 1, true, false, false⟩
    step M (fun _ => 2) (enc x)
      ⟨"checkBatchRole", [boolV false, boolV true, boolV true, boolV true, boolV true, boolV true, boolV false]⟩ = none := by
  dsimp only; rw [step_checkBatchRole]; simp [roleNeedsDecision]

theorem neg_control_epoch_rotation_violates_immutability :
    let p : Params := fun _ => 2
    ∃ x : PolicyWithEpoch Nat,
      EpochReachable p x ∧ x.st.rev = 1 ∧ x.epoch = some 1 ∧
      (∀ y, EpochStep p 2 x
        ⟨"writeBegin", [natV 1, boolV true, boolV true, boolV true, boolV true]⟩ y →
        ∀ z, EpochStep p 2 y ⟨"writeCommit", []⟩ z →
        z.st.rev = 2 ∧ z.st.hasEpoch = true ∧ z.epoch = some 1 ∧ z.epoch ≠ some 2) := by
  let p : Params := fun _ => 2
  let s0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let s1 : PP := { s0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  let s2 : PP := { s1 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  let s3 : PP := { s2 with writePhase := 0 }
  let x0 : PolicyWithEpoch Nat := ⟨s0, none, none⟩
  let x1 : PolicyWithEpoch Nat := ⟨s1, none, some 1⟩
  let x2 : PolicyWithEpoch Nat := ⟨s2, some 1, some 1⟩
  let x3 : PolicyWithEpoch Nat := ⟨s3, some 1, none⟩
  have hst1 : EpochStep p 1 x0 ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ x1 :=
    ⟨by rw [step_writeBegin]; simp [x0, x1, s0, s1, p], by simp [nextEpoch, x0, x1, s0]⟩
  have hrx1 : EpochReachable p x1 := .step 1 _ .init hst1
  have hst2 : EpochStep p 1 x1 ⟨"writeCommit", []⟩ x2 :=
    ⟨by rw [step_writeCommit p s1 (bounds_of_reach (epoch_reachable_inv hrx1).reach)]; simp [x2, s1, s2, s0],
     by simp [nextEpoch, x1, x2]⟩
  have hrx2 : EpochReachable p x2 := .step 1 _ hrx1 hst2
  have hst3 : EpochStep p 1 x2 ⟨"writeFinish", []⟩ x3 :=
    ⟨by rw [step_writeFinish]; simp [x2, x3, s2, s3, s1, s0], by simp [nextEpoch, x2, x3]⟩
  have hrx3 : EpochReachable p x3 := .step 1 _ hrx2 hst3
  refine ⟨x3, hrx3, rfl, rfl, fun y hy z hz => ?_⟩
  have hyep : y.epoch = some 1 := policy_epoch_value_immutable_step hrx3 hy rfl
  have hzep : z.epoch = some 1 := policy_epoch_value_immutable_step (.step 2 _ hrx3 hy) hz hyep
  have hy_st : y.st = { s3 with writePhase := 1, attempt := 1, attemptRev := 2, attemptSameEpoch := true } := by
    have hstep := hy.1; rw [step_writeBegin] at hstep; simp [x3, s3, s2, s1, s0] at hstep; exact (enc_inj hstep).symm
  have hz_st : z.st = ⟨2, true, false, 2, 2, 2, true, false, false⟩ := by
    have hstep := hz.1
    rw [step_writeCommit p y.st (bounds_of_reach (epoch_reachable_inv (.step 2 _ hrx3 hy)).reach)] at hstep
    simp [hy_st, s3, s2, s1, s0] at hstep; exact (enc_inj hstep).symm
  exact ⟨by rw [hz_st], by rw [hz_st], hzep, by rw [hzep]; decide⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``policy_revision_monotonic_and_ceiling_safe,
  ``writeBegin_cas_mismatch_refused,
  ``policy_broken_blocks_writes_until_recovery,
  ``policy_crash_audit_soundness,
  ``policy_enforcement_guards,
  ``epoch_reachable_inv,
  ``policy_epoch_value_immutable_step,
  ``policy_epoch_value_immutable_trace,
  ``policy_epoch_established_on_first_commit,
  ``neg_control_drop_policy_ceiling_wraps_to_zero,
  ``neg_control_drop_broken_guard,
  ``neg_control_drop_member_decision_check,
  ``neg_control_epoch_rotation_violates_immutability
]

end KanderFormal.Proofs.ProjectPolicy

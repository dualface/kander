import KanderFormal.Proofs.ProjectPolicySteps

/-
Safety invariant, certificate, enforcement guards, and negative controls for
`Machines.ProjectPolicy` (E3).
-/
namespace KanderFormal.Proofs.ProjectPolicy

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.Scalar

/-! ## Safety invariant and certificate -/

/-- Inductive safety properties of `ProjectPolicy`:
- `epochIffRevPos`: `hasEpoch = true` iff `rev > 0` (first commit establishes
  the epoch permanently).
- `phaseAudit`: in `auditAppended` (1), not broken, attempt is `unapplied` at
  `rev + 1` on the same epoch.
- `phaseReplaced`: in `policyReplaced` (2), not broken, attempt is `applied` at
  `rev > 0` on the same epoch.
- `attemptUnapplied`: an `unapplied` attempt is strictly ahead of committed
  `rev` (`attemptRev = rev + 1`) and exists only while in `auditAppended` or
  while `broken = true` (waiting for startup recovery).
- `attemptApplied`: an `applied` attempt satisfies `appliedTo(current)`:
  `0 < rev ∧ attemptSameEpoch = true ∧ attemptRev ≤ rev`.
- `brokenIdle`: `broken = true` only occurs in `writePhase = 0` (`idle`). -/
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
  refine ⟨initial_conforms wellTyped p, ?_⟩
  intro x hx
  have : x = ⟨0, false, false, 0, 0, 0, false, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  exact ⟨by simp, by simp, by simp, by simp, by simp, by simp⟩

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hb⟩ := shape hc
  obtain ⟨P1, P2, P3, P4, P5, P6⟩ := hp x rfl
  intro y hy
  rcases accepted_cases h with
    ⟨cv, vv, re, sv, rfl⟩ |
    ⟨exp, rm, cv, vv, sv, _, rfl⟩ |
    rfl | rfl | rfl | rfl |
    ⟨df, dr, de, dv, rfl⟩ |
    ⟨km, rfl⟩ |
    ⟨rr, _, rfl⟩ |
    ⟨cr, rr, bmv, bme, _, rfl⟩ |
    ⟨bmv, rfl⟩ |
    ⟨aml, sr, lr, rl, na, hd, dom, rfl⟩ |
    ⟨cs, se, ngb, nrp, _, rfl⟩ |
    ⟨cs, se, ngb, _, rfl⟩
  · rw [step_admitPut] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_writeBegin] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    exact ⟨P1, fun _ => ⟨hg.2.2.1, rfl, rfl, rfl⟩, by simp,
      fun _ => ⟨rfl, rfl, .inl rfl⟩, by simp, fun hbr => by simp [hg.2.2.1] at hbr⟩
  · rw [step_writeCommit p x hb] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    obtain ⟨_, _, _, hse⟩ := P2 hg.1
    exact ⟨by simp [hg.2.2.2], by simp,
      fun _ => ⟨hg.2.1, rfl, by dsimp; omega, rfl, hse⟩,
      by simp, fun _ => ⟨by dsimp; omega, hse, by dsimp; omega⟩, fun hbr => by simp [hg.2.1] at hbr⟩
  · rw [step_writeFinish] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    obtain ⟨_, ha2, hpos, harev, hse⟩ := P3 hg.1
    exact ⟨P1, by simp, by simp, fun h1 => by dsimp at h1; omega,
      fun _ => ⟨hpos, hse, by dsimp; omega⟩, fun hbr => by simp [hg.2] at hbr⟩
  · rw [step_writeVoid] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    exact ⟨P1, by simp, by simp, by simp, by simp, fun hbr => by simp [hg.2.1] at hbr⟩
  · rw [step_writeVoidFailed] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this
    obtain ⟨_, ha1, harev, hse⟩ := P2 hg.1
    exact ⟨P1, by simp, by simp, fun _ => ⟨harev, hse, .inr rfl⟩,
      fun h2 => by dsimp at h2; omega, fun _ => ⟨rfl, ha1⟩⟩
  · rw [step_recoverOpen p x hb] at h; split at h <;> cases h; have := enc_inj hy; subst this
    refine ⟨P1, by simp, by simp, ?_, ?_, by simp⟩
    · intro h1
      exfalso
      dsimp [recoverAttempt] at h1
      by_cases ha1 : x.attempt = 1
      · simp [ha1] at h1; split at h1 <;> omega
      · simp [ha1] at h1
    · intro h2
      dsimp [recoverAttempt] at h2
      by_cases ha1 : x.attempt = 1
      · simp [ha1] at h2; exact h2
      · simp [ha1] at h2; exact P5 h2
  · rw [step_checkApplied] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_requireCurrent] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_checkSnapshotClaim] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_selectSnapshotSource] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_checkBatchRole] at h; split at h <;> cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_cacheBehind] at h; rw [Option.ite_none_right_eq_some] at h
    obtain ⟨_, h⟩ := h; cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩
  · rw [step_cacheStore] at h; rw [Option.ite_none_right_eq_some] at h
    obtain ⟨_, h⟩ := h; cases h; have := enc_inj hy; subst this
    exact ⟨P1, P2, P3, P4, P5, P6⟩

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

/-! ## Revision monotonicity, ceiling safety, and epoch immutability -/

/-- Every accepted step keeps `rev` monotonically non-decreasing (`x.rev ≤ y.rev ≤ x.rev + 1`),
never resets `hasEpoch` once set, and preserves `hasEpoch = true ↔ 0 < rev`.
Furthermore, `writeBegin` refuses whenever the `uint64` ceiling guard `room = false`
or `x.rev = p "maxRev"` (preventing overflow wraparound to `0`). -/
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
  have hceil_room : ∀ exp cv vv sv,
      step M p (enc x) ⟨"writeBegin", [natV exp, boolV false, boolV cv, boolV vv, boolV sv]⟩ = none := by
    intro exp cv vv sv; rw [step_writeBegin]; simp
  have hceil_max : x.rev = p "maxRev" → ∀ exp rm cv vv sv,
      step M p (enc x) ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ = none := by
    intro hmax exp rm cv vv sv; rw [step_writeBegin]; simp [hmax]
  have hmono : x.rev ≤ y.rev ∧ y.rev ≤ x.rev + 1 := by
    rcases accepted_cases h with
      ⟨cv, vv, re, sv, rfl⟩ | ⟨exp, rm, cv, vv, sv, _, rfl⟩ |
      rfl | rfl | rfl | rfl | ⟨df, dr, de, dv, rfl⟩ | ⟨km, rfl⟩ |
      ⟨rr, _, rfl⟩ | ⟨cr, rr, bmv, bme, _, rfl⟩ | ⟨bmv, rfl⟩ |
      ⟨aml, sr, lr, rl, na, hd, dom, rfl⟩ | ⟨cs, se, ngb, nrp, _, rfl⟩ | ⟨cs, se, ngb, _, rfl⟩
    · rw [step_admitPut] at h; split at h <;> cases h; have := enc_inj hy; subst this; omega
    · rw [step_writeBegin] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_writeCommit p x hb] at h; split at h <;> cases h; rename_i hg; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_writeFinish] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_writeVoid] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_writeVoidFailed] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_recoverOpen p x hb] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_checkApplied] at h; split at h <;> cases h; have := enc_inj hy; subst this; omega
    · rw [step_requireCurrent] at h; split at h <;> cases h; have := enc_inj hy; subst this; omega
    · rw [step_checkSnapshotClaim] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_selectSnapshotSource] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_checkBatchRole] at h; split at h <;> cases h; have := enc_inj hy; subst this; dsimp; omega
    · rw [step_cacheBehind] at h; rw [Option.ite_none_right_eq_some] at h
      obtain ⟨_, h⟩ := h; cases h; have := enc_inj hy; subst this; omega
    · rw [step_cacheStore] at h; rw [Option.ite_none_right_eq_some] at h
      obtain ⟨_, h⟩ := h; cases h; have := enc_inj hy; subst this; omega
  refine ⟨hmono.1, hmono.2, fun hhe => Py.epochIffRevPos.mpr (by have := P.epochIffRevPos.mp hhe; omega),
    Py.epochIffRevPos, hceil_room, hceil_max⟩

/-- CAS mismatch always refuses `writeBegin`. -/
theorem writeBegin_cas_mismatch_refused (p : Params) (x : PP) {exp : Nat} (hne : exp ≠ x.rev)
    (rm cv vv sv : Bool) :
    step M p (enc x) ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ = none := by
  rw [step_writeBegin]; simp [hne]

/-! ## Broken latch blocks writes until startup recovery -/

/-- When `policyBroken = true`, every policy write and pending-receipt inspection
event is refused, and only `recoverOpen` (with valid persisted disk state) clears
`broken` and voids any unapplied attempt. -/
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
  refine ⟨fun cv vv re sv => by rw [step_admitPut]; simp [hbr],
    fun exp rm cv vv sv => by rw [step_writeBegin]; simp [hbr],
    by rw [step_writeCommit p x hb]; simp [hbr],
    by rw [step_writeFinish]; simp [hbr],
    by rw [step_writeVoid]; simp [hbr],
    by rw [step_writeVoidFailed]; simp [hbr],
    fun km => by rw [step_checkApplied]; simp [hbr], ?_⟩
  dsimp only
  let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
  have hne1 : y.attempt ≠ 1 := by
    dsimp [y, recoverAttempt]
    by_cases ha1 : x.attempt = 1
    · simp [ha1]; split <;> omega
    · simp [ha1]
  by_cases hz : x.rev = 0
  · have hhe : x.hasEpoch = false := by
      cases h : x.hasEpoch
      · rfl
      · have := P.epochIffRevPos.mp h; omega
    refine ⟨y, ?_, rfl, rfl, hne1⟩
    rw [step_recoverOpen p x hb]; simp [hz, hhe, y]
  · have hpos : 0 < x.rev := by omega
    have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
    refine ⟨y, ?_, rfl, rfl, hne1⟩
    rw [step_recoverOpen p x hb]; simp [hpos, hhe, y]

/-! ## Crash audit soundness and `policyApplied` recovery safety -/

/-- Crash audit soundness:
1. In any reachable idle, non-broken serving state, no unvoided unapplied audit
   attempt exists (`attempt ≠ 1`).
2. A crash at `auditAppended` (`writePhase = 1`) is voided by `recoverOpen`
   (`attempt = 3`, `rev` unchanged), a second `recoverOpen` is idempotent, and
   `checkApplied` refuses the voided attempt (even if a later write advances `rev`).
3. A crash at `policyReplaced` (`writePhase = 2`) keeps `attempt = 2` (`applied`)
   across `recoverOpen`, and `checkApplied(true)` recovers the original write
   without re-running `writeBegin` (also for any later `rev' ≥ attemptRev`).
4. Damaged persisted `policy.json` (`found = true` with missing revision, epoch,
   or values) is always refused by `recoverOpen`. -/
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
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro hwp0 hbr0 ha1
    obtain ⟨_, _, hdisj⟩ := P.attemptUnapplied ha1
    rcases hdisj with h1 | hbr1 <;> simp_all
  · intro hwp1
    obtain ⟨_, ha1, harev, _⟩ := P.phaseAudit hwp1
    dsimp only
    let y := { x with broken := false, writePhase := 0, attempt := 3 }
    have hrec : recoverAttempt x = 3 := by
      simp [recoverAttempt, ha1, harev]
    have hby : Bounds p y := ⟨hb.1, by simp [y], by simp [y], hb.2.2.2⟩
    by_cases hz : x.rev = 0
    · have hhe : x.hasEpoch = false := by
        cases h : x.hasEpoch
        · rfl
        · have := P.epochIffRevPos.mp h; omega
      refine ⟨y, ?_, rfl, rfl, rfl, rfl, rfl, ?_, fun km => by rw [step_checkApplied]; simp [y]⟩
      · rw [step_recoverOpen p x hb]; simp [hz, hhe, hrec, y]
      · rw [step_recoverOpen p y hby]; simp [hz, hhe, y, recoverAttempt]
    · have hpos : 0 < x.rev := by omega
      have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
      refine ⟨y, ?_, rfl, rfl, rfl, rfl, rfl, ?_, fun km => by rw [step_checkApplied]; simp [y]⟩
      · rw [step_recoverOpen p x hb]; simp [hpos, hhe, hrec, y]
      · rw [step_recoverOpen p y hby]; simp [hpos, hhe, y, recoverAttempt]
  · intro hwp2
    obtain ⟨_, ha2, hpos, harev, hse⟩ := P.phaseReplaced hwp2
    have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
    let y := { x with broken := false, writePhase := 0, attempt := 2 }
    have hrec : recoverAttempt x = 2 := by simp [recoverAttempt, ha2]
    refine ⟨y, ?_, rfl, hhe, rfl, rfl, rfl, ?_⟩
    · rw [step_recoverOpen p x hb]; simp [hpos, hhe, hrec, y]
    · rw [step_checkApplied]; simp [y, hpos, hse, harev]
  · intro z hz km; rw [step_checkApplied]; simp [hz]
  · intro z hwp0 hbr0 ha2 hpos hse hle
    rw [step_checkApplied]; simp [hwp0, hbr0, ha2, hpos, hse, hle]
  · intro z hbz dr de dv hbad
    rw [step_recoverOpen p z hbz]
    rcases hbad with rfl | rfl | rfl <;> simp

/-! ## Server enforcement and client cache monotonicity guards -/

/-- Server policy enforcement and client cache monotonicity guarantees:
1. `requireCurrent` refuses any `rr ≠ x.rev` when policy is set (`0 < x.rev`),
   and accepts any bounded `rr` when unset (`x.rev = 0`).
2. `checkSnapshotClaim`: first claim (`creates = true`) refuses empty or invalid
   `branchMode`, and refuses stale `rr ≠ x.rev` when `0 < x.rev`; non-creating
   claim (`creates = false`) permits empty `branchMode` and rejects invalid
   non-empty `branchMode`.
3. `selectSnapshotSource`: when `0 < x.rev`, sets `lastSnapshotFromPolicy = true`;
   when `x.rev = 0`, refuses invalid `branchMode` and sets `lastSnapshotFromPolicy = false`.
4. `checkBatchRole`: when `0 < x.rev`, a listed role marked `N/A` that is
   `required` for the effective scale (including mixed-size promotion
   `anyMemberLarge = true` upgrading `small` to `large`) MUST supply a decision
   record belonging to a batch member (`hd = true ∧ dom = true`), and sets
   `lastRecordDecision = true`; otherwise accepted with `lastRecordDecision = false`.
5. Client cache monotonicity: `cacheBehind` and `cacheStore` agree on `unset`/`set`
   (`!sameEpoch ∨ nextRevGtBase`), while on `missing`/`invalid` with `rev = 0`,
   `cacheBehind` returns false and `cacheStore` returns true. -/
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
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro hpos rr hne; rw [step_requireCurrent]; simp [hne]; omega
  · intro hz rr hrr; rw [step_requireCurrent]; simp [hz, hrr]
  · intro rr bmv; rw [step_checkSnapshotClaim]; simp
  · intro rr bme; rw [step_checkSnapshotClaim]; simp
  · intro hpos rr hne; rw [step_checkSnapshotClaim]; simp [hne]; omega
  · intro rr hrr; rw [step_checkSnapshotClaim]; simp [hrr]
  · intro rr; rw [step_checkSnapshotClaim]; simp
  · intro hpos bmv; rw [step_selectSnapshotSource]; simp [hpos]
  · intro hz; constructor <;> (rw [step_selectSnapshotSource]; simp [hz])
  · intro hpos aml sr lr hd dom hreq hbad
    rw [step_checkBatchRole]
    have hnd : roleNeedsDecision x.rev aml sr lr true true = true := by
      simp [roleNeedsDecision, hpos, hreq]
    rcases hbad with rfl | rfl <;> simp [hnd]
  · intro hpos hd dom hbad
    rw [step_checkBatchRole]
    have hnd : roleNeedsDecision x.rev true false true true true = true := by
      simp [roleNeedsDecision, hpos]
    rcases hbad with rfl | rfl <;> simp [hnd]
  · intro hpos aml sr lr hreq
    rw [step_checkBatchRole]
    have hnd : roleNeedsDecision x.rev aml sr lr true true = true := by
      simp [roleNeedsDecision, hpos, hreq]
    simp [hnd]
  · intro aml sr lr rl na hd dom hno
    rw [step_checkBatchRole]; simp [hno]
  · intro cs hcs
    rcases hcs with rfl | rfl <;>
      refine ⟨by rw [step_cacheBehind]; simp, by rw [step_cacheStore]; simp,
        by rw [step_cacheBehind]; simp, by rw [step_cacheStore]; simp,
        by rw [step_cacheBehind]; simp, by rw [step_cacheStore]; simp⟩
  · intro cs hcs
    rcases hcs with rfl | rfl <;>
      refine ⟨by rw [step_cacheBehind]; simp, by rw [step_cacheBehind]; simp,
        by rw [step_cacheStore]; simp⟩

/-! ## Negative controls -/

/-- Negative control 1: without the `uint64` ceiling guard, adding 1 to
`2^64 - 1` wraps modulo `2^64` to `0`, destroying policy revision monotonicity
and misclassifying a set policy as unset. -/
theorem neg_control_drop_policy_ceiling_wraps_to_zero :
    let maxU64 : Nat := 2 ^ 64 - 1
    (maxU64 + 1) % (2 ^ 64) = 0 ∧ ¬(maxU64 ≤ (maxU64 + 1) % (2 ^ 64)) := by
  decide

/-- Negative control 2: dropping the `broken = false` guard from `writeBegin`
would admit a new policy write while `broken = true` and an unvoided unapplied
audit row (`attempt = 1`) still sits on disk. -/
theorem neg_control_drop_broken_guard :
    ∃ x : PP, x.broken = true ∧ x.writePhase = 0 ∧ x.attempt = 1 ∧
      step M (fun _ => 2) (enc x)
        ⟨"writeBegin", [natV x.rev, boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
      (x.writePhase = 0 ∧ x.rev < 2) := by
  refine ⟨⟨1, true, true, 0, 1, 2, true, false, false⟩, rfl, rfl, rfl, ?_, rfl, by decide⟩
  rw [step_writeBegin]; simp

/-- Negative control 3: dropping `decisionOnMember` from `checkBatchRole` would
accept a foreign/unknown decision ID for a policy-required role marked `N/A`,
whereas `ProjectPolicy` refuses it. -/
theorem neg_control_drop_member_decision_check :
    let x : PP := ⟨1, true, false, 0, 2, 1, true, false, false⟩
    step M (fun _ => 2) (enc x)
      ⟨"checkBatchRole", [boolV false, boolV true, boolV true, boolV true, boolV true, boolV true, boolV false]⟩ = none := by
  dsimp only; rw [step_checkBatchRole]; simp [roleNeedsDecision]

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
  ``neg_control_drop_policy_ceiling_wraps_to_zero,
  ``neg_control_drop_broken_guard,
  ``neg_control_drop_member_decision_check
]

end KanderFormal.Proofs.ProjectPolicy

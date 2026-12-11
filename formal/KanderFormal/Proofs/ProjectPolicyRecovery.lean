import KanderFormal.Proofs.ProjectPolicy

/-! Restart recovery convergence proofs for `Machines.ProjectPolicy` (E3).

## Trusted Computing Base (TCB) assumptions

`policy_recovery_converges`, `policy_recovery_with_retry_converges`, and the
five constructive crash-cut witnesses below hold under these explicit
operational assumptions of the `internal/server` storage shell:

1. **Lean 4 kernel and standard axioms**: proofs rely only on `propext`,
   `Classical.choice`, and `Quot.sound`; the unverified Go/vector emitters are
   compensated by depth-4 differential vectors and SHA-256 source-digest checks.
2. **Exclusive project lock serialization**: `p.lockBoard()` serializes every
   `putPolicy` write, void attempt, and `policyApplied` inspection; startup
   `openPolicy` / `voidUnappliedPolicy` runs before any HTTP route is served.
3. **Atomic policy replacement**: `writeJSON` (`fs.WriteTextAtomic`) replaces
   `control/policy.json` atomically on the same volume, so a crash leaves
   either the complete prior policy or the complete new policy.
4. **Durable write-ahead audit log and torn-tail framing**: `appendPolicyLine`
   appends JSON lines via `fs.OpenAppendFile` and `Sync`; `readPolicyAudit`
   terminates a torn trailing line with `\n` and skips unparseable torn tails
   without modifying earlier lines.
5. **Eventual storage availability on restart**: after a crash or broken-latch
   stop, storage becomes readable and writable so `openPolicy` can inspect
   `control/policy.json`, append required void lines, and allow retries with
   sufficient `uint64` revision headroom (`room = true ∧ rev < maxRev`).
-/
namespace KanderFormal.Proofs.ProjectPolicyRecovery

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.ProjectPolicy

/-- Faithful recovery/retry events bound to the persisted disk state of `x`.
`recoverOpen` must supply the exact disk flags matching `(x.rev, x.hasEpoch)`.
Once an attempt is already `applied` (`x.attempt = 2`), `writeBegin` is
forbidden during recovery of that same key (the retry must replay via
`checkApplied` instead of writing a duplicate revision). -/
inductive FaithfulPolicyEvent (x : PP) : Event → Prop where
  | recoverOpen :
      FaithfulPolicyEvent x
        ⟨"recoverOpen", [boolV (decide (0 < x.rev)), boolV (decide (0 < x.rev)),
          boolV x.hasEpoch, boolV (decide (0 < x.rev))]⟩
  | checkApplied :
      FaithfulPolicyEvent x ⟨"checkApplied", [boolV true]⟩
  | writeVoid :
      FaithfulPolicyEvent x ⟨"writeVoid", []⟩
  | writeBegin (hnotApp : x.attempt ≠ 2) :
      FaithfulPolicyEvent x ⟨"writeBegin", [natV x.rev, boolV true, boolV true, boolV true, boolV true]⟩
  | writeCommit :
      FaithfulPolicyEvent x ⟨"writeCommit", []⟩
  | writeFinish :
      FaithfulPolicyEvent x ⟨"writeFinish", []⟩

/-- Count of physical `policy.json` commits (`writeCommit`) in a step. -/
def stepCommits (e : Event) : Nat :=
  if e.name = "writeCommit" then 1 else 0

/-- Multi-step faithful recovery trace accumulating the exact number of
`writeCommit` transitions performed. -/
inductive FaithfulPolicyTrace (p : Params) : PP → PP → Nat → Prop where
  | refl (x : PP) : FaithfulPolicyTrace p x x 0
  | cons {x y z : PP} {e : Event} {k : Nat}
      (hstep : step M p (enc x) e = some (enc y))
      (hfaith : FaithfulPolicyEvent x e)
      (rest : FaithfulPolicyTrace p y z k) :
      FaithfulPolicyTrace p x z (stepCommits e + k)

theorem FaithfulPolicyTrace.trans {p : Params} {x y z : PP} {k1 k2 : Nat}
    (h1 : FaithfulPolicyTrace p x y k1) (h2 : FaithfulPolicyTrace p y z k2) :
    FaithfulPolicyTrace p x z (k1 + k2) := by
  induction h1 with
  | refl _ => simpa using h2
  | cons hs hf _ ih =>
    simpa [Nat.add_assoc] using FaithfulPolicyTrace.cons hs hf (ih h2)

theorem FaithfulPolicyTrace.reachable {p : Params} {x y : PP} {k : Nat}
    (hr : Reachable M p (enc x)) (ht : FaithfulPolicyTrace p x y k) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ ih => exact ih (.step _ hr hs)

/-- Consistent recovered idle state: not broken, idle write phase, no orphaned
unvoided unapplied audit attempt (`attempt ≠ 1`), and at most one commit. -/
structure PolicyRecovered (x y : PP) (commits : Nat) : Prop where
  idle : y.writePhase = 0
  notBroken : y.broken = false
  noOrphanUnapplied : y.attempt ≠ 1
  revNonDecreasing : x.rev ≤ y.rev
  epochPreserved : x.hasEpoch = true → y.hasEpoch = true
  commitsLeOne : commits ≤ 1
  replacedPreservesNoDup : x.writePhase = 2 →
    commits = 0 ∧ y.rev = x.rev ∧ y.attempt = 2 ∧
      step M (fun _ => max y.rev 1) (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y)
  auditOrBrokenVoided : (x.writePhase = 1 ∨ x.broken = true) → commits = 0 →
    y.rev = x.rev ∧ y.attempt = 3 ∧
      ∀ p km, step M p (enc y) ⟨"checkApplied", [boolV km]⟩ = none

private theorem step_faithful_recoverOpen {p : Params} {x : PP} (hr : Reachable M p (enc x)) :
    let df := decide (0 < x.rev)
    let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
    step M p (enc x) ⟨"recoverOpen", [boolV df, boolV df, boolV x.hasEpoch, boolV df]⟩ = some (enc y) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  dsimp only
  by_cases hz : x.rev = 0
  · have hhe : x.hasEpoch = false := by
      cases h : x.hasEpoch
      · rfl
      · have := P.epochIffRevPos.mp h; omega
    rw [step_recoverOpen p x hb]; simp [hz, hhe]
  · have hpos : 0 < x.rev := by omega
    have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
    rw [step_recoverOpen p x hb]; simp [hpos, hhe]

/-- Universal restart-recovery convergence theorem for `ProjectPolicy`:
from ANY reachable state `x` (including every crash cut: `auditAppended`,
`policyReplaced`, `writeVoidFailed`/`broken`, or `idle`), there exists a finite
faithful recovery trace with `0` duplicate commits reaching a clean, non-broken
idle state with zero orphaned unvoided unapplied audit rows:
- a `policyReplaced` crash preserves `attempt = 2` and replays via `checkApplied`;
- an `auditAppended` or `broken` crash voids the unapplied attempt (`attempt = 3`),
  preventing `checkApplied` from misclassifying it as applied. -/
theorem policy_recovery_converges {p : Params} {x : PP} (hr : Reachable M p (enc x)) :
    ∃ y, FaithfulPolicyTrace p x y 0 ∧ PolicyRecovered x y 0 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hwp : x.writePhase = 0 ∨ x.writePhase = 1 ∨ x.writePhase = 2 := by have := hb.2.1; omega
  rcases hwp with h0 | h1 | h2
  · cases hbr : x.broken
    · have hne1 : x.attempt ≠ 1 := (policy_crash_audit_soundness hr).1 h0 hbr
      refine ⟨x, .refl x, ⟨h0, hbr, hne1, Nat.le_refl _, id, by decide,
        fun h => by omega, fun h _ => by rcases h with h | h <;> simp_all⟩⟩
    · have ha1 : x.attempt = 1 := (P.brokenIdle hbr).2
      obtain ⟨harev, _, _⟩ := P.attemptUnapplied ha1
      let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
      have hrec := step_faithful_recoverOpen hr
      have hy3 : y.attempt = 3 := by dsimp [y, recoverAttempt]; simp [ha1, harev]
      refine ⟨y, .cons hrec .recoverOpen (.refl y),
        ⟨rfl, rfl, by omega, Nat.le_refl _, id, by decide, fun h => by omega,
          fun _ _ => ⟨rfl, hy3, fun p' km => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨_, ha1, harev, _⟩ := P.phaseAudit h1
    let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
    have hrec := step_faithful_recoverOpen hr
    have hy3 : y.attempt = 3 := by dsimp [y, recoverAttempt]; simp [ha1, harev]
    refine ⟨y, .cons hrec .recoverOpen (.refl y),
      ⟨rfl, rfl, by omega, Nat.le_refl _, id, by decide, fun h => by omega,
        fun _ _ => ⟨rfl, hy3, fun p' km => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨_, ha2, hpos, harev, hse⟩ := P.phaseReplaced h2
    let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
    have hrec := step_faithful_recoverOpen hr
    have hy2 : y.attempt = 2 := by dsimp [y, recoverAttempt]; simp [ha2]
    have hca : step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y) := by
      rw [step_checkApplied]; simp [y, recoverAttempt, ha2, hpos, hse, harev]
    refine ⟨y, .cons hrec .recoverOpen (.cons hca .checkApplied (.refl y)),
      ⟨rfl, rfl, by omega, Nat.le_refl _, id, by decide,
        fun _ => ⟨rfl, rfl, hy2, by rw [step_checkApplied]; simp [y, recoverAttempt, ha2, hpos, hse, harev]⟩,
        fun h _ => by
          rcases h with h | h
          · omega
          · have := (P.brokenIdle h).1; omega⟩⟩

/-- Full recovery + retry convergence from any unapplied crash cut
(`auditAppended` or `broken = true`) when revision headroom exists
(`x.rev < p "maxRev"`): after `recoverOpen` voids the unapplied attempt,
retrying the write (`writeBegin → writeCommit → writeFinish`) commits exactly
once (`commits = 1`), advances `rev` by 1, sets `hasEpoch = true`, and leaves
`writePhase = 0, broken = false, attempt = 2`. -/
theorem policy_recovery_with_retry_converges {p : Params} {x : PP}
    (hr : Reachable M p (enc x)) (hcut : x.writePhase = 1 ∨ x.broken = true)
    (hroom : x.rev < p "maxRev") :
    ∃ z, FaithfulPolicyTrace p x z 1 ∧
      z.rev = x.rev + 1 ∧ z.hasEpoch = true ∧ z.writePhase = 0 ∧
      z.broken = false ∧ z.attempt = 2 := by
  obtain ⟨y, ht1, hrec⟩ := policy_recovery_converges hr
  obtain ⟨hyrev, hy3, _⟩ := hrec.auditOrBrokenVoided hcut rfl
  have hry : Reachable M p (enc y) := ht1.reachable hr
  have hby := bounds_of_reach hry
  have hy_lt : y.rev < p "maxRev" := by omega
  let z1 := { y with writePhase := 1, attempt := 1, attemptRev := y.rev + 1, attemptSameEpoch := true }
  have hs1 : step M p (enc y)
      ⟨"writeBegin", [natV y.rev, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc z1) := by
    rw [step_writeBegin]; simp [hrec.idle, hrec.notBroken, hy_lt, hby.1, z1]
  have hrz1 : Reachable M p (enc z1) := .step _ hry hs1
  have hbz1 := bounds_of_reach hrz1
  let z2 := { z1 with rev := z1.attemptRev, hasEpoch := true, writePhase := 2, attempt := 2 }
  have hs2 : step M p (enc z1) ⟨"writeCommit", []⟩ = some (enc z2) := by
    rw [step_writeCommit p z1 hbz1]; simp [z1, z2, hrec.notBroken]
  let z3 := { z2 with writePhase := 0 }
  have hs3 : step M p (enc z2) ⟨"writeFinish", []⟩ = some (enc z3) := by
    rw [step_writeFinish]; simp [z3, z2, z1, hrec.notBroken]
  have ht2 : FaithfulPolicyTrace p y z3 1 :=
    .cons hs1 (.writeBegin (by omega))
      (.cons hs2 .writeCommit
        (.cons hs3 .writeFinish (.refl z3)))
  refine ⟨z3, by simpa using ht1.trans ht2, ?_, rfl, rfl, hrec.notBroken, rfl⟩
  simp [z3, z2, z1, hyrev]

/-! ## Constructive crash-cut witnesses from initial state -/

private theorem init_reach (p : Params) :
    Reachable M p (enc ⟨0, false, false, 0, 0, 0, false, false, false⟩) :=
  Reachable.init

/-- Witness 1: audit sync failure followed by in-process `writeVoid` and clean retry. -/
theorem witness_policy_sync_fail_void_retry {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_void z,
      Reachable M p (enc x_void) ∧ x_void.rev = 0 ∧ x_void.attempt = 3 ∧ x_void.broken = false ∧
      FaithfulPolicyTrace p x_void z 1 ∧ z.rev = 1 ∧ z.hasEpoch = true ∧ z.writePhase = 0 ∧ z.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  let x2 := { x1 with writePhase := 0, attempt := 3 }
  have h2 : step M p (enc x1) ⟨"writeVoid", []⟩ = some (enc x2) := by
    rw [step_writeVoid]; simp [x1, x2]
  have hr2 : Reachable M p (enc x2) := .step _ (.step _ (init_reach p) h1) h2
  let z1 := { x2 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h3 : step M p (enc x2) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc z1) := by
    rw [step_writeBegin]; simp [x2, x1, x0, z1]; omega
  have hrz1 : Reachable M p (enc z1) := .step _ hr2 h3
  let z2 := { z1 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  have h4 : step M p (enc z1) ⟨"writeCommit", []⟩ = some (enc z2) := by
    rw [step_writeCommit p z1 (bounds_of_reach hrz1)]; simp [z1, z2, x2, x1, x0]
  let z3 := { z2 with writePhase := 0 }
  have h5 : step M p (enc z2) ⟨"writeFinish", []⟩ = some (enc z3) := by
    rw [step_writeFinish]; simp [z2, z3, z1, x2, x1, x0]
  exact ⟨x2, z3, hr2, rfl, rfl, rfl,
    .cons h3 (.writeBegin (by decide)) (.cons h4 .writeCommit (.cons h5 .writeFinish (.refl z3))),
    rfl, rfl, rfl, rfl⟩

/-- Witness 2: crash at `auditAppended` -> restart `recoverOpen` (voids) -> retry succeeds. -/
theorem witness_policy_crash_audit_appended_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut z,
      Reachable M p (enc x_cut) ∧ x_cut.writePhase = 1 ∧
      FaithfulPolicyTrace p x_cut z 1 ∧ z.rev = 1 ∧ z.hasEpoch = true ∧ z.writePhase = 0 ∧ z.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (init_reach p) h1
  obtain ⟨z, ht, hrev, hhe, hwp, _, ha⟩ :=
    policy_recovery_with_retry_converges hr1 (.inl rfl) (by simp [x1, x0]; omega)
  exact ⟨x1, z, hr1, rfl, ht, hrev, hhe, hwp, ha⟩

/-- Witness 3: `writeVoidFailed` latches `broken = true` (blocking writes) -> restart clears & voids -> retry succeeds. -/
theorem witness_policy_void_failed_broken_restart_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_broken z,
      Reachable M p (enc x_broken) ∧ x_broken.broken = true ∧
      (∀ exp rm cv vv sv, step M p (enc x_broken)
        ⟨"writeBegin", [natV exp, boolV rm, boolV cv, boolV vv, boolV sv]⟩ = none) ∧
      FaithfulPolicyTrace p x_broken z 1 ∧ z.rev = 1 ∧ z.hasEpoch = true ∧ z.broken = false ∧ z.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  let x2 := { x1 with writePhase := 0, broken := true }
  have h2 : step M p (enc x1) ⟨"writeVoidFailed", []⟩ = some (enc x2) := by
    rw [step_writeVoidFailed]; simp [x1, x2]
  have hr2 : Reachable M p (enc x2) := .step _ (.step _ (init_reach p) h1) h2
  obtain ⟨z, ht, hrev, hhe, _, hbr, ha⟩ :=
    policy_recovery_with_retry_converges hr2 (.inr rfl) (by simp [x2, x1, x0]; omega)
  exact ⟨x2, z, hr2, rfl, (policy_broken_blocks_writes_until_recovery hr2 rfl).2.1,
    ht, hrev, hhe, hbr, ha⟩

/-- Witness 4: crash at `policyReplaced` (before receipt done) -> restart keeps `applied` -> `checkApplied` replays with 0 duplicate commits. -/
theorem witness_policy_crash_policy_replaced_replays_no_dup {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut y,
      Reachable M p (enc x_cut) ∧ x_cut.writePhase = 2 ∧
      FaithfulPolicyTrace p x_cut y 0 ∧ y.rev = 1 ∧ y.hasEpoch = true ∧ y.writePhase = 0 ∧ y.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (init_reach p) h1
  let x2 := { x1 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  have h2 : step M p (enc x1) ⟨"writeCommit", []⟩ = some (enc x2) := by
    rw [step_writeCommit p x1 (bounds_of_reach hr1)]; simp [x1, x2, x0]
  have hr2 : Reachable M p (enc x2) := .step _ hr1 h2
  obtain ⟨y, ht, hrec⟩ := policy_recovery_converges hr2
  obtain ⟨_, hyrev, hya2, _⟩ := hrec.replacedPreservesNoDup rfl
  exact ⟨x2, y, hr2, rfl, ht, hyrev, hrec.epochPreserved rfl, hrec.idle, hya2⟩

/-- Witness 5: chained crashes (`auditAppended` -> restart voids -> retry -> `policyReplaced` -> restart -> `checkApplied` replays rev 1 with 1 total commit). -/
theorem witness_policy_chained_crashes_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ y, FaithfulPolicyTrace p ⟨0, false, false, 0, 0, 0, false, false, false⟩ y 1 ∧
      y.rev = 1 ∧ y.hasEpoch = true ∧ y.writePhase = 0 ∧ y.broken = false ∧ y.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (init_reach p) h1
  -- Crash 1 at auditAppended, restart voids it:
  let x2 := { x1 with broken := false, writePhase := 0, attempt := recoverAttempt x1 }
  have h2 : step M p (enc x1) ⟨"recoverOpen", [boolV false, boolV false, boolV false, boolV false]⟩ = some (enc x2) :=
    step_faithful_recoverOpen hr1
  have hr2 : Reachable M p (enc x2) := .step _ hr1 h2
  have hx2a : x2.attempt = 3 := by simp [x2, x1, x0, recoverAttempt]
  -- Retry begins attempt 2 and replaces policy.json (crash 2 at policyReplaced):
  let x3 := { x2 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h3 : step M p (enc x2) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x3) := by
    rw [step_writeBegin]; simp [x2, x1, x0, x3]; omega
  have hr3 : Reachable M p (enc x3) := .step _ hr2 h3
  let x4 := { x3 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  have h4 : step M p (enc x3) ⟨"writeCommit", []⟩ = some (enc x4) := by
    rw [step_writeCommit p x3 (bounds_of_reach hr3)]; simp [x3, x2, x1, x0, x4]
  have hr4 : Reachable M p (enc x4) := .step _ hr3 h4
  -- Restart 2 keeps applied, checkApplied replays without another commit:
  obtain ⟨y, ht4, hrec4⟩ := policy_recovery_converges hr4
  obtain ⟨_, hyrev, hya2, _⟩ := hrec4.replacedPreservesNoDup rfl
  have hfull : FaithfulPolicyTrace p x0 y 1 :=
    .cons h1 (.writeBegin (by decide))
      (.cons h2 .recoverOpen
        (.cons h3 (.writeBegin (by omega))
          (.cons h4 .writeCommit ht4)))
  exact ⟨y, hfull, hyrev, hrec4.epochPreserved rfl, hrec4.idle, hrec4.notBroken, hya2⟩

/-! ## Disk-reconstructed startup recovery and pending-receipt settlement -/

/-- Persisted `control/policy.json` snapshot read by `openPolicy` on restart. -/
structure PolicyDisk (Epoch : Type) where
  rev : Nat
  epoch : Option Epoch
  hasValues : Bool
  deriving DecidableEq, Repr

/-- Valid persisted `control/policy.json` accepted by `decideOpenPolicy`:
either absent/unset (`rev = 0, epoch = none, hasValues = false`) or a complete
set policy (`0 < rev, epoch.isSome, hasValues = true`). -/
def PolicyDisk.Valid {Epoch : Type} (disk : PolicyDisk Epoch) : Prop :=
  (disk.rev = 0 ∧ disk.epoch = none ∧ disk.hasValues = false) ∨
  (0 < disk.rev ∧ disk.epoch.isSome = true ∧ disk.hasValues = true)

/-- One physical write attempt line persisted in `control/policy-audit.jsonl`. -/
structure PolicyAuditWrite (Epoch Key AttemptId Payload : Type) where
  attemptId : AttemptId
  epoch : Epoch
  rev : Nat
  key : Key
  payload : Payload
  deriving DecidableEq, Repr

/-- Append-only line in `control/policy-audit.jsonl`: either a write attempt or
a void record cancelling a specific `attemptId`. -/
inductive PolicyAuditLine (Epoch Key AttemptId Payload : Type) where
  | write (w : PolicyAuditWrite Epoch Key AttemptId Payload)
  | void (attemptId : AttemptId)
  deriving DecidableEq, Repr

/-- Exact production `policyAuditWrite.appliedTo` predicate (`policy.go:110`). -/
abbrev policyAppliedTo {Epoch Key AttemptId Payload : Type}
    (disk : PolicyDisk Epoch) (w : PolicyAuditWrite Epoch Key AttemptId Payload) : Prop :=
  0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev

/-- Exact production `voidedPolicyAttempts` lookup (`policy.go:171`). -/
def voidedPolicyAttempts {Epoch Key AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (PolicyAuditLine Epoch Key AttemptId Payload)) (aid : AttemptId) : Bool :=
  log.any fun
    | .void id => decide (id = aid)
    | .write _ => false

/-- Distinct `attemptId` per physical write attempt (`newPolicyID`, `policy.go:39`). -/
def UniquePolicyAttemptIds {Epoch Key AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key AttemptId Payload)) : Prop :=
  ∀ w1 w2, .write w1 ∈ log → .write w2 ∈ log → w1.attemptId = w2.attemptId → w1 = w2

/-- All write rows in `log` have projected revisions within `p "maxRev"`. -/
def PolicyLogBounded {Epoch Key AttemptId Payload : Type}
    (p : Params) (log : List (PolicyAuditLine Epoch Key AttemptId Payload)) : Prop :=
  ∀ w, .write w ∈ log → w.rev ≤ p "maxRev"

/-- `recoverOpen` event arguments derived from `PolicyDisk` (`policy_kernel.go:105`). -/
def diskRecoverEvent {Epoch : Type} (disk : PolicyDisk Epoch) : Event :=
  ⟨"recoverOpen",
    [boolV (decide (0 < disk.rev)), boolV (decide (0 < disk.rev)),
     boolV disk.epoch.isSome, boolV disk.hasValues]⟩

/-- Exact Go disk reconstruction in `decidePolicyAuditVoid` (`policy_kernel.go:100`):
every unvoided disk audit row is projected with `attempt = 1` (`unapplied`),
even when `w.rev ≤ disk.rev` after a `policy-replaced` crash. This reconstructed
state intentionally does NOT assume `Reachable`. -/
def reconstructPolicyAuditState {Epoch Key AttemptId Payload : Type} [DecidableEq Epoch]
    (disk : PolicyDisk Epoch) (w : PolicyAuditWrite Epoch Key AttemptId Payload) : PP :=
  { rev := disk.rev
    hasEpoch := disk.epoch.isSome
    broken := false
    writePhase := 0
    attempt := 1
    attemptRev := w.rev
    attemptSameEpoch := decide (0 < disk.rev ∧ disk.epoch = some w.epoch)
    lastSnapshotFromPolicy := false
    lastRecordDecision := false }

/-- Kernel decision for `decidePolicyAuditVoid` (`policy_kernel.go:100-112`). -/
def decidePolicyAuditVoidKernel {Epoch Key AttemptId Payload : Type} [DecidableEq Epoch]
    (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key AttemptId Payload) : Bool :=
  let st := reconstructPolicyAuditState disk w
  match step M p (enc st) (diskRecoverEvent disk) with
  | some s' => decide (s' = enc { st with broken := false, writePhase := 0, attempt := 3 })
  | none => false

/-- Exact Go startup `voidUnappliedPolicy` transformation (`policy.go:153-169`):
appends one `.void w.attemptId` line for every unvoided `.write w` that
`recoverOpen` classifies as `voided`, without modifying earlier lines. -/
def startupVoidPolicyLog {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key AttemptId Payload)) :
    List (PolicyAuditLine Epoch Key AttemptId Payload) :=
  let newVoids := log.filterMap fun
    | .write w =>
        if !voidedPolicyAttempts log w.attemptId && decidePolicyAuditVoidKernel p disk w then
          some (.void w.attemptId)
        else none
    | .void _ => none
  log ++ newVoids

/-- Exact Go disk reconstruction in `decidePolicyApplied` (`policy_kernel.go:114-128`). -/
def reconstructPolicyAppliedState {Epoch Key AttemptId Payload : Type} [DecidableEq Epoch]
    (disk : PolicyDisk Epoch) (w : PolicyAuditWrite Epoch Key AttemptId Payload)
    (voided : Bool) : PP :=
  { rev := disk.rev
    hasEpoch := disk.epoch.isSome
    broken := false
    writePhase := 0
    attempt :=
      if voided then 3
      else if decide (policyAppliedTo disk w) then 2
      else 1
    attemptRev := w.rev
    attemptSameEpoch := decide (0 < disk.rev ∧ disk.epoch = some w.epoch)
    lastSnapshotFromPolicy := false
    lastRecordDecision := false }

/-- Kernel decision for `decidePolicyApplied` (`policy_kernel.go:114-128`). -/
def decidePolicyAppliedKernel {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key]
    (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key AttemptId Payload) (voided : Bool) (reqKey : Key) : Bool :=
  let st := reconstructPolicyAppliedState disk w voided
  (step M p (enc st) ⟨"checkApplied", [boolV (decide (w.key = reqKey))]⟩).isSome

/-- Exact Go `policyApplied` log scan (`policy.go:390-406`). -/
def findPolicyApplied {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key AttemptId Payload)) (reqKey : Key) : Option Payload :=
  log.findSome? fun
    | .void _ => none
    | .write w =>
        if decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log w.attemptId) reqKey then
          some w.payload
        else none

/-- Pending policy write request retried after restart (`receipts.go:220-244`). -/
structure PendingPolicyReq (Epoch Key AttemptId Payload : Type) where
  key : Key
  expectedRev : Nat
  room : Bool
  clientValid : Bool
  valuesValid : Bool
  submitterValid : Bool
  freshEpoch : Epoch
  newAttemptId : AttemptId
  newPayload : Payload

inductive PolicySettleResult (Payload : Type) where
  | replayed (payload : Payload)
  | committed (payload : Payload)
  | refused
  deriving DecidableEq, Repr

/-- Exact idle disk state passed to `writeBegin` (`policy_kernel.go:58-68,141-163`). -/
def idlePolicyDiskState {Epoch : Type} (disk : PolicyDisk Epoch) : PP :=
  ⟨disk.rev, disk.epoch.isSome, false, 0, 0, 0, false, false, false⟩

/-- Full production restart + pending-receipt settlement pipeline (`openPolicy` ->
`voidUnappliedPolicy` -> `receipts.go:ActionCheckApplied` -> `policyApplied` ->
either replay original payload with 0 commits, or execute `writeBegin`/`writeCommit`/`writeFinish`). -/
def settlePendingPolicy {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key AttemptId Payload))
    (req : PendingPolicyReq Epoch Key AttemptId Payload) :
    PolicySettleResult Payload × PolicyDisk Epoch ×
      List (PolicyAuditLine Epoch Key AttemptId Payload) × Nat :=
  let log1 := startupVoidPolicyLog p disk log
  match findPolicyApplied p disk log1 req.key with
  | some orig => (.replayed orig, disk, log1, 0)
  | none =>
      let st0 := idlePolicyDiskState disk
      match step M p (enc st0) ⟨"writeBegin",
          [natV req.expectedRev, boolV req.room, boolV req.clientValid,
           boolV req.valuesValid, boolV req.submitterValid]⟩ with
      | none => (.refused, disk, log1, 0)
      | some s1 =>
          match step M p s1 ⟨"writeCommit", []⟩ with
          | none => (.refused, disk, log1, 0)
          | some s2 =>
              match step M p s2 ⟨"writeFinish", []⟩ with
              | none => (.refused, disk, log1, 0)
              | some _ =>
                  let ep := match disk.epoch with | some e => e | none => req.freshEpoch
                  let disk' : PolicyDisk Epoch := ⟨disk.rev + 1, some ep, true⟩
                  let newRow : PolicyAuditWrite Epoch Key AttemptId Payload :=
                    ⟨req.newAttemptId, ep, disk.rev + 1, req.key, req.newPayload⟩
                  (.committed req.newPayload, disk', log1 ++ [.write newRow], 1)

private theorem findSome_none_of_forall {α β : Type} {xs : List α} {f : α → Option β}
    (h : ∀ a ∈ xs, f a = none) : xs.findSome? f = none := by
  induction xs with
  | nil => rfl
  | cons x rest ih =>
    simp [List.findSome?, h x (.head _), ih (fun a ha => h a (.tail _ ha))]

private theorem findSome_eq_some_of_unique {α β : Type} {xs : List α} {f : α → Option β} {b0 : β}
    (hex : ∃ a0 ∈ xs, f a0 = some b0) (huniq : ∀ a ∈ xs, ∀ b, f a = some b → b = b0) :
    xs.findSome? f = some b0 := by
  induction xs with
  | nil => obtain ⟨_, hm, _⟩ := hex; cases hm
  | cons x rest ih =>
    cases hx : f x with
    | none =>
      simp only [List.findSome?, hx]
      apply ih
      · obtain ⟨a0, ha0, hfa0⟩ := hex
        rcases List.mem_cons.mp ha0 with rfl | hrest
        · rw [hx] at hfa0; cases hfa0
        · exact ⟨a0, hrest, hfa0⟩
      · intro a ha b hfa; exact huniq a (.tail _ ha) b hfa
    | some b =>
      simp only [List.findSome?, hx]
      exact congrArg some (huniq x (.head _) b hx)

/-- Theorem 1 (disk-reconstructed `recoverOpen` classification): without assuming
`Reachable` on the reconstructed state (including when `attempt = 1` and
`w.rev ≤ disk.rev` after a `policy-replaced` crash), `step ... recoverOpen`
succeeds on every valid `PolicyDisk` and bounded `PolicyAuditWrite`, promoting
to `applied` (`2`) iff `policyAppliedTo disk w` and to `voided` (`3`) iff
`¬ policyAppliedTo disk w`. -/
theorem policy_disk_recoverOpen_classifies_exact {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] {p : Params} {disk : PolicyDisk Epoch}
    {w : PolicyAuditWrite Epoch Key AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev") (hw : w.rev ≤ p "maxRev") :
    let st := reconstructPolicyAuditState disk w
    ∃ y, step M p (enc st) (diskRecoverEvent disk) = some (enc y) ∧
      y.rev = disk.rev ∧ y.hasEpoch = disk.epoch.isSome ∧ y.broken = false ∧ y.writePhase = 0 ∧
      (y.attempt = 2 ↔ policyAppliedTo disk w) ∧
      (y.attempt = 3 ↔ ¬ policyAppliedTo disk w) ∧
      (decidePolicyAuditVoidKernel p disk w = true ↔ ¬ policyAppliedTo disk w) := by
  dsimp only
  let st := reconstructPolicyAuditState disk w
  have hb : Bounds p st := ⟨hrev, by dsimp [st, reconstructPolicyAuditState]; decide,
    by dsimp [st, reconstructPolicyAuditState]; decide, hw⟩
  let y := { st with broken := false, writePhase := 0, attempt := recoverAttempt st }
  have hstep : step M p (enc st) (diskRecoverEvent disk) = some (enc y) := by
    rw [diskRecoverEvent, step_recoverOpen p st hb]
    rcases hvalid with ⟨hr0, hep0, hv0⟩ | ⟨hrpos, hep1, hv1⟩
    · simp [st, y, reconstructPolicyAuditState, hr0, hep0, hv0]
    · simp [st, y, reconstructPolicyAuditState, hrpos, hep1, hv1]
  have ha_app : y.attempt = 2 ↔ policyAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructPolicyAuditState, policyAppliedTo]
    by_cases h : 0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev <;> simp [h]
  have ha_void : y.attempt = 3 ↔ ¬ policyAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructPolicyAuditState, policyAppliedTo]
    by_cases h : 0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev
    · simp [h]
    · simp [h]
      intro hpos hep; exact Nat.lt_of_not_ge fun hle => h ⟨hpos, hep, hle⟩
  have hdec : decidePolicyAuditVoidKernel p disk w = true ↔ ¬ policyAppliedTo disk w := by
    dsimp [decidePolicyAuditVoidKernel]
    rw [hstep]
    constructor
    · intro hd
      have heq : enc y = enc { st with broken := false, writePhase := 0, attempt := 3 } := by
        simpa using hd
      have hy3 : y.attempt = 3 := by
        have := enc_inj heq
        simpa using congrArg PP.attempt this
      exact ha_void.mp hy3
    · intro hna
      have hy3 : recoverAttempt st = 3 := by simpa [y] using ha_void.mpr hna
      have hy_eq : y = { st with broken := false, writePhase := 0, attempt := 3 } := by
        dsimp [y]; rw [hy3]
      simp [hy_eq, st]
  exact ⟨y, hstep, rfl, rfl, rfl, rfl, ha_app, ha_void, hdec⟩

/-- Theorem 2 (startup void log soundness and idempotence): on any valid disk
and bounded audit log with distinct attempt IDs, `startupVoidPolicyLog`:
1. is strictly append-only with `.void` lines only;
2. marks every unapplied write in `log` as voided;
3. leaves the void status of every applied write unchanged;
4. is idempotent when re-executed on the recovered log. -/
theorem policy_startupVoidLog_sound_and_idempotent {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key AttemptId Payload)}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (huniq : UniquePolicyAttemptIds log) :
    let log' := startupVoidPolicyLog p disk log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ policyAppliedTo disk w → voidedPolicyAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → policyAppliedTo disk w →
      voidedPolicyAttempts log' w.attemptId = voidedPolicyAttempts log w.attemptId) ∧
    startupVoidPolicyLog p disk log' = log' := by
  dsimp only
  let newVoids : List (PolicyAuditLine Epoch Key AttemptId Payload) := log.filterMap fun
    | .write w =>
        if !voidedPolicyAttempts log w.attemptId && decidePolicyAuditVoidKernel p disk w then
          some (.void w.attemptId)
        else none
    | .void _ => none
  have hv_only : ∀ v ∈ newVoids, ∃ aid, v = .void aid := by
    intro v hv
    rw [List.mem_filterMap] at hv
    obtain ⟨line, _, hline⟩ := hv
    cases line with
    | void _ => simp at hline
    | write w =>
      dsimp only at hline
      split at hline
      · exact ⟨w.attemptId, (Option.some.inj hline).symm⟩
      · cases hline
  have hmem_write : ∀ w, .write w ∈ log ++ newVoids ↔ .write w ∈ log := by
    intro w
    simp only [List.mem_append]
    constructor
    · rintro (h | h)
      · exact h
      · obtain ⟨aid, heq⟩ := hv_only _ h; cases heq
    · exact Or.inl
  have hunapp_voided : ∀ w, .write w ∈ log → ¬ policyAppliedTo disk w →
      voidedPolicyAttempts (log ++ newVoids) w.attemptId = true := by
    intro w hw hna
    obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := policy_disk_recoverOpen_classifies_exact hvalid hrev (hlog w hw)
    have hdec := hdecIff.mpr hna
    dsimp [voidedPolicyAttempts]
    rw [List.any_append]
    cases hv : voidedPolicyAttempts log w.attemptId
    · apply Bool.or_eq_true_iff.mpr; right
      rw [List.any_eq_true]
      refine ⟨PolicyAuditLine.void w.attemptId, ?_, by simp⟩
      rw [List.mem_filterMap]
      exact ⟨PolicyAuditLine.write w, hw, by simp [hv, hdec]⟩
    · apply Bool.or_eq_true_iff.mpr; left; exact hv
  have happ_pres : ∀ w, .write w ∈ log → policyAppliedTo disk w →
      voidedPolicyAttempts (log ++ newVoids) w.attemptId = voidedPolicyAttempts log w.attemptId := by
    intro w hw happ
    dsimp [voidedPolicyAttempts]
    rw [List.any_append]
    have hnone : (newVoids.any fun | .void id => decide (id = w.attemptId) | .write _ => false) = false := by
      cases h : (newVoids.any fun | .void id => decide (id = w.attemptId) | .write _ => false)
      · rfl
      · exfalso
        rw [List.any_eq_true] at h
        obtain ⟨v, hv, hmatch⟩ := h
        rw [List.mem_filterMap] at hv
        obtain ⟨line, hline_mem, hline⟩ := hv
        cases line with
        | void _ => simp at hline
        | write w2 =>
          dsimp only at hline
          split at hline
          · rename_i hcond
            have hv_eq := (Option.some.inj hline).symm
            subst hv_eq
            simp at hmatch
            have heq := huniq w2 w hline_mem hw hmatch
            subst heq
            have hdec : decidePolicyAuditVoidKernel p disk w2 = true := (Bool.and_eq_true _ _).mp hcond |>.2
            obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := policy_disk_recoverOpen_classifies_exact hvalid hrev (hlog w2 hw)
            exact (hdecIff.mp hdec) happ
          · cases hline
    simp [hnone]
  have hidem : startupVoidPolicyLog p disk (log ++ newVoids) = log ++ newVoids := by
    dsimp [startupVoidPolicyLog]
    suffices hnil : List.filterMap (fun (x : PolicyAuditLine Epoch Key AttemptId Payload) =>
        match x with
        | .write w =>
            if !voidedPolicyAttempts (log ++ newVoids) w.attemptId && decidePolicyAuditVoidKernel p disk w then
              some (PolicyAuditLine.void w.attemptId)
            else none
        | .void _ => none) (log ++ newVoids) = [] by
      rw [hnil, List.append_nil]
    rw [List.filterMap_eq_nil_iff]
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw : .write w ∈ log := (hmem_write w).mp hline
      by_cases happ : policyAppliedTo disk w
      · have hdec : decidePolicyAuditVoidKernel p disk w = false := by
          cases hd : decidePolicyAuditVoidKernel p disk w
          · rfl
          · exfalso
            obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := policy_disk_recoverOpen_classifies_exact hvalid hrev (hlog w hw)
            exact (hdecIff.mp hd) happ
        simp [hdec]
      · have hv := hunapp_voided w hw happ
        simp [hv]
  exact ⟨⟨newVoids, rfl, hv_only⟩, hmem_write, hunapp_voided, happ_pres, hidem⟩

private theorem decidePolicyAppliedKernel_iff {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key]
    (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key AttemptId Payload) (voided : Bool) (reqKey : Key) :
    decidePolicyAppliedKernel p disk w voided reqKey = true ↔
      voided = false ∧ policyAppliedTo disk w ∧ w.key = reqKey := by
  dsimp [decidePolicyAppliedKernel, reconstructPolicyAppliedState]
  rw [step_checkApplied]
  cases voided
  · by_cases happ : policyAppliedTo disk w
    · obtain ⟨hpos, hep, hle⟩ := happ
      by_cases hk : w.key = reqKey
      · simp [policyAppliedTo, hpos, hep, hle, hk]
      · simp [policyAppliedTo, hpos, hep, hle, hk]
    · simp [happ]
  · simp

/-- Theorem 3 (disk-reconstructed applied pending request replays original result):
if a pending request's committed write `w0` took effect in `disk` (including
after a `policy-replaced` crash or after later writes advanced `disk.rev ≥ w0.rev`),
startup recovery preserves `w0`, `findPolicyApplied` selects `w0.payload` via
`step ... checkApplied`, and `settlePendingPolicy` replays `w0.payload` with
`0` duplicate commits and unchanged `disk` — even if `req.expectedRev ≠ disk.rev`
or `req.room = false`. -/
theorem policy_disk_pending_applied_replays_original_no_dup
    {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key AttemptId Payload)}
    {req : PendingPolicyReq Epoch Key AttemptId Payload}
    {w0 : PolicyAuditWrite Epoch Key AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (huniq : UniquePolicyAttemptIds log)
    (hw0_mem : .write w0 ∈ log) (hw0_nv : voidedPolicyAttempts log w0.attemptId = false)
    (hw0_app : policyAppliedTo disk w0) (hw0_key : w0.key = req.key)
    (hw0_uniq : ∀ w, .write w ∈ log → voidedPolicyAttempts log w.attemptId = false →
      policyAppliedTo disk w → w.key = req.key → w = w0) :
    let log1 := startupVoidPolicyLog p disk log
    findPolicyApplied p disk log1 req.key = some w0.payload ∧
    settlePendingPolicy p disk log req = (.replayed w0.payload, disk, log1, 0) := by
  obtain ⟨_, hmem_w, _, happ_pres, _⟩ :=
    policy_startupVoidLog_sound_and_idempotent hvalid hrev hlog huniq
  dsimp only
  let log1 := startupVoidPolicyLog p disk log
  have hfind : findPolicyApplied p disk log1 req.key = some w0.payload := by
    dsimp [findPolicyApplied]
    apply findSome_eq_some_of_unique
    · refine ⟨.write w0, (hmem_w w0).mpr hw0_mem, ?_⟩
      have hnv1 : voidedPolicyAttempts log1 w0.attemptId = false := by
        rw [happ_pres w0 hw0_mem hw0_app, hw0_nv]
      have hok : decidePolicyAppliedKernel p disk w0 (voidedPolicyAttempts log1 w0.attemptId) req.key = true :=
        (decidePolicyAppliedKernel_iff p disk w0 _ req.key).mpr ⟨hnv1, hw0_app, hw0_key⟩
      simp [hok]
    · intro line hline b hb
      cases line with
      | void _ => simp at hb
      | write w =>
        cases hok : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId) req.key
        · simp [hok] at hb
        · simp [hok] at hb
          obtain ⟨hnv1, happ, hkey⟩ := (decidePolicyAppliedKernel_iff p disk w _ req.key).mp hok
          have hw_mem : .write w ∈ log := (hmem_w w).mp hline
          have hnv0 : voidedPolicyAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_mem happ]; exact hnv1
          have heq := hw0_uniq w hw_mem hnv0 happ hkey
          subst heq; exact hb.symm
  refine ⟨hfind, ?_⟩
  dsimp [settlePendingPolicy]
  rw [hfind]

/-- Theorem 4 (disk-reconstructed unapplied pending request is voided and CAS-gated):
when no unvoided applied write for `req.key` exists in `log` (for instance after
an `audit-appended` crash), startup recovery voids every unapplied row,
`findPolicyApplied` returns `none`, and `settlePendingPolicy`:
- commits **exactly once** (`commits = 1`, `disk'.rev = disk.rev + 1`, preserving
  `disk.epoch` when set or establishing `some req.freshEpoch` when unset) iff
  CAS, ceiling, and input validation guards all hold;
- otherwise refuses with `0` commits and unchanged `disk`. -/
theorem policy_disk_pending_unapplied_voided_and_cas_gated
    {Epoch Key AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key AttemptId Payload)}
    {req : PendingPolicyReq Epoch Key AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (huniq : UniquePolicyAttemptIds log)
    (hnoapp : ∀ w, .write w ∈ log → voidedPolicyAttempts log w.attemptId = false →
      w.key = req.key → ¬ policyAppliedTo disk w) :
    let log1 := startupVoidPolicyLog p disk log
    (∀ w, .write w ∈ log → ¬ policyAppliedTo disk w → voidedPolicyAttempts log1 w.attemptId = true) ∧
    findPolicyApplied p disk log1 req.key = none ∧
    ((req.expectedRev = disk.rev ∧ req.room = true ∧ disk.rev < p "maxRev" ∧
      req.clientValid = true ∧ req.valuesValid = true ∧ req.submitterValid = true) →
      ∃ disk' log', settlePendingPolicy p disk log req = (.committed req.newPayload, disk', log', 1) ∧
        disk'.rev = disk.rev + 1 ∧ disk'.Valid ∧
        (∀ e, disk.epoch = some e → disk'.epoch = some e) ∧
        (disk.epoch = none → disk'.epoch = some req.freshEpoch)) ∧
    (¬ (req.expectedRev = disk.rev ∧ req.room = true ∧ disk.rev < p "maxRev" ∧
      req.clientValid = true ∧ req.valuesValid = true ∧ req.submitterValid = true) →
      settlePendingPolicy p disk log req = (.refused, disk, log1, 0)) := by
  obtain ⟨_, hmem_w, hunapp, happ_pres, _⟩ :=
    policy_startupVoidLog_sound_and_idempotent hvalid hrev hlog huniq
  dsimp only
  let log1 := startupVoidPolicyLog p disk log
  have hfind : findPolicyApplied p disk log1 req.key = none := by
    dsimp [findPolicyApplied]
    apply findSome_none_of_forall
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw_mem : .write w ∈ log := (hmem_w w).mp hline
      have hfalse : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId) req.key = false := by
        cases h : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId) req.key
        · rfl
        · exfalso
          obtain ⟨hnv1, happ, hkey⟩ := (decidePolicyAppliedKernel_iff p disk w _ req.key).mp h
          have hnv0 : voidedPolicyAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_mem happ]; exact hnv1
          exact hnoapp w hw_mem hnv0 hkey happ
      simp [hfalse]
  refine ⟨hunapp, hfind, ?_, ?_⟩
  · rintro ⟨hexp, hrm, hlt, hcv, hvv, hsv⟩
    let st1 : PP := { idlePolicyDiskState disk with writePhase := 1, attempt := 1, attemptRev := disk.rev + 1, attemptSameEpoch := true }
    have hs1 : step M p (enc (idlePolicyDiskState disk)) ⟨"writeBegin",
        [natV req.expectedRev, boolV req.room, boolV req.clientValid,
         boolV req.valuesValid, boolV req.submitterValid]⟩ = some (enc st1) := by
      rw [step_writeBegin]; simp [st1, idlePolicyDiskState, hexp, hrm, hlt, hrev, hcv, hvv, hsv]
    have hb1 : Bounds p st1 := ⟨hrev, by dsimp [st1, idlePolicyDiskState]; decide,
      by dsimp [st1, idlePolicyDiskState]; decide, by dsimp [st1, idlePolicyDiskState]; omega⟩
    let st2 : PP := { st1 with rev := disk.rev + 1, hasEpoch := true, writePhase := 2, attempt := 2 }
    have hs2 : step M p (enc st1) ⟨"writeCommit", []⟩ = some (enc st2) := by
      rw [step_writeCommit p st1 hb1]; simp [st1, st2, idlePolicyDiskState]
    let st3 : PP := { st2 with writePhase := 0 }
    have hs3 : step M p (enc st2) ⟨"writeFinish", []⟩ = some (enc st3) := by
      rw [step_writeFinish]; simp [st2, st3, st1, idlePolicyDiskState]
    let ep := match disk.epoch with | some e => e | none => req.freshEpoch
    let disk' : PolicyDisk Epoch := ⟨disk.rev + 1, some ep, true⟩
    let newRow : PolicyAuditWrite Epoch Key AttemptId Payload :=
      ⟨req.newAttemptId, ep, disk.rev + 1, req.key, req.newPayload⟩
    refine ⟨disk', log1 ++ [.write newRow], ?_, rfl, .inr ⟨Nat.succ_pos _, rfl, rfl⟩,
      fun e he => by simp [disk', ep, he], fun hn => by simp [disk', ep, hn]⟩
    dsimp [log1] at hfind
    dsimp [settlePendingPolicy, log1]
    rw [hfind]
    simp [hs1, hs2, hs3, disk', newRow, ep]
  · intro hnot
    dsimp [settlePendingPolicy]
    rw [hfind]
    have hnone : step M p (enc (idlePolicyDiskState disk)) ⟨"writeBegin",
        [natV req.expectedRev, boolV req.room, boolV req.clientValid,
         boolV req.valuesValid, boolV req.submitterValid]⟩ = none := by
      rw [step_writeBegin]
      simp only [idlePolicyDiskState]
      split
      · rename_i hg; exfalso; apply hnot
        obtain ⟨_, _, _, hcv, hvv, hsv, hexp, hrm, hlt⟩ := hg
        exact ⟨hexp, hrm, hlt, hcv, hvv, hsv⟩
      · rfl
    rw [hnone]

def audited : List Lean.Name := [
  ``policy_recovery_converges,
  ``policy_recovery_with_retry_converges,
  ``witness_policy_sync_fail_void_retry,
  ``witness_policy_crash_audit_appended_converges,
  ``witness_policy_void_failed_broken_restart_converges,
  ``witness_policy_crash_policy_replaced_replays_no_dup,
  ``witness_policy_chained_crashes_converges,
  ``policy_disk_recoverOpen_classifies_exact,
  ``policy_startupVoidLog_sound_and_idempotent,
  ``policy_disk_pending_applied_replays_original_no_dup,
  ``policy_disk_pending_unapplied_voided_and_cas_gated
]

end KanderFormal.Proofs.ProjectPolicyRecovery

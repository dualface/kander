import KanderFormal.Proofs.ProjectPolicy
import KanderFormal.Proofs.ProjectPolicyDiskRecovery

namespace KanderFormal.Proofs.ProjectPolicyRecovery

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.ProjectPolicy KanderFormal.Proofs.ProofKit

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

def stepCommits (e : Event) : Nat :=
  if e.name = "writeCommit" then 1 else 0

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
  | cons hs hf _ ih => simpa [Nat.add_assoc] using FaithfulPolicyTrace.cons hs hf (ih h2)

theorem FaithfulPolicyTrace.reachable {p : Params} {x y : PP} {k : Nat}
    (hr : Reachable M p (enc x)) (ht : FaithfulPolicyTrace p x y k) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ ih => exact ih (.step _ hr hs)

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
  · have hhe : x.hasEpoch = false := by cases h : x.hasEpoch with | false => rfl | true => have := P.epochIffRevPos.mp h; omega
    rw [step_recoverOpen p x hb]; simp [hz, hhe]
  · have hpos : 0 < x.rev := by omega
    have hhe : x.hasEpoch = true := P.epochIffRevPos.mpr hpos
    rw [step_recoverOpen p x hb]; simp [hpos, hhe]

theorem policy_recovery_converges {p : Params} {x : PP} (hr : Reachable M p (enc x)) :
    ∃ y, FaithfulPolicyTrace p x y 0 ∧ PolicyRecovered x y 0 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  split_fin hb.2.1 with hwp
  · cases hbr : x.broken
    · have hne1 := (policy_crash_audit_soundness hr).1 hwp hbr
      refine ⟨x, .refl x, ?_⟩; props_close
    · have ha1 := (P.brokenIdle hbr).2
      obtain ⟨harev, _, _⟩ := P.attemptUnapplied ha1
      let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
      have hy3 : y.attempt = 3 := by simp [y, recoverAttempt, ha1, harev]
      refine ⟨y, .cons (step_faithful_recoverOpen hr) .recoverOpen (.refl y),
        ⟨rfl, rfl, by omega, Nat.le_refl _, id, by decide, fun h => by omega,
          fun _ _ => ⟨rfl, hy3, fun _ _ => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨_, ha1, harev, _⟩ := P.phaseAudit hwp
    let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
    have hy3 : y.attempt = 3 := by simp [y, recoverAttempt, ha1, harev]
    refine ⟨y, .cons (step_faithful_recoverOpen hr) .recoverOpen (.refl y),
      ⟨rfl, rfl, by omega, Nat.le_refl _, id, by decide, fun h => by omega,
        fun _ _ => ⟨rfl, hy3, fun _ _ => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨_, ha2, hpos, harev, hse⟩ := P.phaseReplaced hwp
    let y := { x with broken := false, writePhase := 0, attempt := recoverAttempt x }
    have hy2 : y.attempt = 2 := by simp [y, recoverAttempt, ha2]
    have hca : step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y) := by
      rw [step_checkApplied]; simp [y, recoverAttempt, ha2, hpos, hse, harev]
    refine ⟨y, .cons (step_faithful_recoverOpen hr) .recoverOpen (.cons hca .checkApplied (.refl y)),
      ⟨rfl, rfl, by omega, Nat.le_refl _, id, by decide,
        fun _ => ⟨rfl, rfl, hy2, by rw [step_checkApplied]; simp [y, recoverAttempt, ha2, hpos, hse, harev]⟩,
        fun h _ => by rcases h with h | h; omega; have := (P.brokenIdle h).1; omega⟩⟩

theorem policy_recovery_with_retry_converges {p : Params} {x : PP}
    (hr : Reachable M p (enc x)) (hcut : x.writePhase = 1 ∨ x.broken = true)
    (hroom : x.rev < p "maxRev") :
    ∃ z, FaithfulPolicyTrace p x z 1 ∧
      z.rev = x.rev + 1 ∧ z.hasEpoch = true ∧ z.writePhase = 0 ∧
      z.broken = false ∧ z.attempt = 2 := by
  obtain ⟨y, ht1, hrec⟩ := policy_recovery_converges hr
  obtain ⟨hyrev, hy3, _⟩ := hrec.auditOrBrokenVoided hcut rfl
  have hry := ht1.reachable hr
  have hby := bounds_of_reach hry
  have hy_lt : y.rev < p "maxRev" := by omega
  let z1 := { y with writePhase := 1, attempt := 1, attemptRev := y.rev + 1, attemptSameEpoch := true }
  have hs1 : step M p (enc y)
      ⟨"writeBegin", [natV y.rev, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc z1) := by
    rw [step_writeBegin]; simp [hrec.idle, hrec.notBroken, hy_lt, hby.1, z1]
  have hbz1 := bounds_of_reach (.step _ hry hs1)
  let z2 := { z1 with rev := z1.attemptRev, hasEpoch := true, writePhase := 2, attempt := 2 }
  have hs2 : step M p (enc z1) ⟨"writeCommit", []⟩ = some (enc z2) := by
    rw [step_writeCommit p z1 hbz1]; simp [z1, z2, hrec.notBroken]
  let z3 := { z2 with writePhase := 0 }
  have hs3 : step M p (enc z2) ⟨"writeFinish", []⟩ = some (enc z3) := by
    rw [step_writeFinish]; simp [z3, z2, z1, hrec.notBroken]
  have ht2 : FaithfulPolicyTrace p y z3 1 :=
    .cons hs1 (.writeBegin (by omega)) (.cons hs2 .writeCommit (.cons hs3 .writeFinish (.refl z3)))
  exact ⟨z3, by simpa using ht1.trans ht2, by simp [z3, z2, z1, hyrev], rfl, rfl, hrec.notBroken, rfl⟩

private theorem init_reach (p : Params) :
    Reachable M p (enc ⟨0, false, false, 0, 0, 0, false, false, false⟩) :=
  Reachable.init

theorem witness_policy_sync_fail_void_retry {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_void z,
      Reachable M p (enc x_void) ∧ x_void.rev = 0 ∧ x_void.attempt = 3 ∧ x_void.broken = false ∧
      FaithfulPolicyTrace p x_void z 1 ∧ z.rev = 1 ∧ z.hasEpoch = true ∧ z.writePhase = 0 ∧ z.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  let x2 := { x1 with writePhase := 0, attempt := 3 }
  have h2 : step M p (enc x1) ⟨"writeVoid", []⟩ = some (enc x2) := by rw [step_writeVoid]; simp [x1, x2]
  have hr2 : Reachable M p (enc x2) := .step _ (.step _ (init_reach p) h1) h2
  let z1 := { x2 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h3 : step M p (enc x2) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc z1) := by
    rw [step_writeBegin]; simp [x2, x1, x0, z1]; omega
  let z2 := { z1 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  have h4 : step M p (enc z1) ⟨"writeCommit", []⟩ = some (enc z2) := by
    rw [step_writeCommit p z1 (bounds_of_reach (.step _ hr2 h3))]; simp [z1, z2, x2, x1, x0]
  let z3 := { z2 with writePhase := 0 }
  have h5 : step M p (enc z2) ⟨"writeFinish", []⟩ = some (enc z3) := by
    rw [step_writeFinish]; simp [z2, z3, z1, x2, x1, x0]
  exact ⟨x2, z3, hr2, rfl, rfl, rfl,
    .cons h3 (.writeBegin (by decide)) (.cons h4 .writeCommit (.cons h5 .writeFinish (.refl z3))),
    rfl, rfl, rfl, rfl⟩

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
  have h2 : step M p (enc x1) ⟨"writeVoidFailed", []⟩ = some (enc x2) := by rw [step_writeVoidFailed]; simp [x1, x2]
  have hr2 : Reachable M p (enc x2) := .step _ (.step _ (init_reach p) h1) h2
  obtain ⟨z, ht, hrev, hhe, _, hbr, ha⟩ :=
    policy_recovery_with_retry_converges hr2 (.inr rfl) (by simp [x2, x1, x0]; omega)
  exact ⟨x2, z, hr2, rfl, (policy_broken_blocks_writes_until_recovery hr2 rfl).2.1, ht, hrev, hhe, hbr, ha⟩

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

theorem witness_policy_chained_crashes_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ y, FaithfulPolicyTrace p ⟨0, false, false, 0, 0, 0, false, false, false⟩ y 1 ∧
      y.rev = 1 ∧ y.hasEpoch = true ∧ y.writePhase = 0 ∧ y.broken = false ∧ y.attempt = 2 := by
  let x0 : PP := ⟨0, false, false, 0, 0, 0, false, false, false⟩
  let x1 := { x0 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h1 : step M p (enc x0) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x1) := by
    rw [step_writeBegin]; simp [x0, x1]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (init_reach p) h1
  let x2 := { x1 with broken := false, writePhase := 0, attempt := recoverAttempt x1 }
  have h2 : step M p (enc x1) ⟨"recoverOpen", [boolV false, boolV false, boolV false, boolV false]⟩ = some (enc x2) :=
    step_faithful_recoverOpen hr1
  have hr2 : Reachable M p (enc x2) := .step _ hr1 h2
  have hx2a : x2.attempt = 3 := by simp [x2, x1, x0, recoverAttempt]
  let x3 := { x2 with writePhase := 1, attempt := 1, attemptRev := 1, attemptSameEpoch := true }
  have h3 : step M p (enc x2) ⟨"writeBegin", [natV 0, boolV true, boolV true, boolV true, boolV true]⟩ = some (enc x3) := by
    rw [step_writeBegin]; simp [x2, x1, x0, x3]; omega
  have hr3 : Reachable M p (enc x3) := .step _ hr2 h3
  let x4 := { x3 with rev := 1, hasEpoch := true, writePhase := 2, attempt := 2 }
  have h4 : step M p (enc x3) ⟨"writeCommit", []⟩ = some (enc x4) := by
    rw [step_writeCommit p x3 (bounds_of_reach hr3)]; simp [x3, x2, x1, x0, x4]
  obtain ⟨y, ht4, hrec4⟩ := policy_recovery_converges (.step _ hr3 h4)
  obtain ⟨_, hyrev, hya2, _⟩ := hrec4.replacedPreservesNoDup rfl
  exact ⟨y, .cons h1 (.writeBegin (by decide)) (.cons h2 .recoverOpen (.cons h3 (.writeBegin (by omega)) (.cons h4 .writeCommit ht4))),
    hyrev, hrec4.epochPreserved rfl, hrec4.idle, hrec4.notBroken, hya2⟩

def audited : List Lean.Name := [
  ``policy_recovery_converges,
  ``policy_recovery_with_retry_converges,
  ``witness_policy_sync_fail_void_retry,
  ``witness_policy_crash_audit_appended_converges,
  ``witness_policy_void_failed_broken_restart_converges,
  ``witness_policy_crash_policy_replaced_replays_no_dup,
  ``witness_policy_chained_crashes_converges
] ++ KanderFormal.Proofs.ProjectPolicyDiskRecovery.audited

end KanderFormal.Proofs.ProjectPolicyRecovery

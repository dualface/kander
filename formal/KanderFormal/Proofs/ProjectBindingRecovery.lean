import KanderFormal.Proofs.ProjectBinding
import KanderFormal.Proofs.AuditLogVoid

namespace KanderFormal.Proofs.ProjectBindingRecovery

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.ProjectBinding
open KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid

inductive FaithfulBindingEvent (x : PB) : Event → Prop where
  | recoverOpen :
      FaithfulBindingEvent x ⟨"recoverOpen", []⟩
  | checkApplied :
      FaithfulBindingEvent x ⟨"checkApplied", [boolV true]⟩
  | rollbackFirstBind :
      FaithfulBindingEvent x ⟨"rollbackFirstBind", []⟩
  | rebindVoid :
      FaithfulBindingEvent x ⟨"rebindVoid", []⟩
  | rebindBegin (tk : Nat) (htk : tk = 1 ∨ tk = 2) (hnotApp : x.attempt ≠ 2) :
      FaithfulBindingEvent x ⟨"rebindBegin",
        [enumV tk, boolV true, boolV true, boolV true, enumV 0,
         boolV false, boolV false, boolV false, boolV false, boolV true]⟩
  | rebindCommit :
      FaithfulBindingEvent x ⟨"rebindCommit", []⟩
  | rebindFinish :
      FaithfulBindingEvent x ⟨"rebindFinish", []⟩

def stepCommits (e : Event) : Nat :=
  if e.name = "rebindCommit" then 1 else 0

inductive FaithfulBindingTrace (p : Params) : PB → PB → Nat → Prop where
  | refl (x : PB) : FaithfulBindingTrace p x x 0
  | cons {x y z : PB} {e : Event} {k : Nat}
      (hstep : step M p (enc x) e = some (enc y))
      (hfaith : FaithfulBindingEvent x e)
      (rest : FaithfulBindingTrace p y z k) :
      FaithfulBindingTrace p x z (stepCommits e + k)

theorem FaithfulBindingTrace.trans {p : Params} {x y z : PB} {k1 k2 : Nat}
    (h1 : FaithfulBindingTrace p x y k1) (h2 : FaithfulBindingTrace p y z k2) :
    FaithfulBindingTrace p x z (k1 + k2) := by
  induction h1 with
  | refl _ => simpa using h2
  | cons hs hf _ ih => simpa [Nat.add_assoc] using FaithfulBindingTrace.cons hs hf (ih h2)

theorem FaithfulBindingTrace.reachable {p : Params} {x y : PB} {k : Nat}
    (hr : Reachable M p (enc x)) (ht : FaithfulBindingTrace p x y k) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ ih => exact ih (.step _ hr hs)

structure BindingRecovered (x y : PB) (commits : Nat) : Prop where
  idle : y.phase = 0
  notBroken : y.broken = false
  noPending : y.pendingKind = 0
  noOrphanUnapplied : y.attempt ≠ 1
  revNonDecreasing : x.bindingRev ≤ y.bindingRev
  kindPreservedWhenZeroCommits : commits = 0 → y.kind = x.kind
  commitsLeOne : commits ≤ 1
  firstBindRestoredUnbound : x.phase = 1 → commits = 0 → y.kind = 0 ∧ y.bindingRev = 0
  replacedPreservesNoDup : x.phase = 3 →
    commits = 0 ∧ y.bindingRev = x.bindingRev ∧ y.attempt = 2 ∧
      step M (fun _ => max y.bindingRev 1) (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y)
  auditOrBrokenVoided : (x.phase = 2 ∨ x.broken = true) → commits = 0 →
    y.bindingRev = x.bindingRev ∧ y.attempt = 3 ∧
      ∀ p rm, step M p (enc y) ⟨"checkApplied", [boolV rm]⟩ = none

theorem recovered_eq_self {p : Params} {x : PB} (hr : Reachable M p (enc x))
    (hph : x.phase = 0) (hbr : x.broken = false) : recovered x = x := by
  have h1 := (binding_crash_audit_soundness_and_broken_lock hr).1 hph hbr
  have hpk := (props_of_reach hr).phaseIdle hph
  obtain ⟨_, _, _, _, _, _, _, _, _⟩ := x
  dsimp only at hph hbr h1 hpk
  subst hph hbr hpk
  simp [recovered, recoverAttempt, h1]

theorem binding_recovered_settles {p : Params} {x : PB} (hr : Reachable M p (enc x)) :
    FaithfulBindingTrace p x (recovered x) 0 ∧ BindingRecovered x (recovered x) 0 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  split_fin hb.2.2.1 with hph
  · cases hbr : x.broken
    · have hne1 := (binding_crash_audit_soundness_and_broken_lock hr).1 hph hbr
      have hpk0 := P.phaseIdle hph
      rw [recovered_eq_self hr hph hbr]
      refine ⟨.refl x, ?_⟩; props_close
    · obtain ⟨hreg, _, _, _, ha1⟩ := P.brokenState hbr
      obtain ⟨_, _, harev_eq, _⟩ := P.attemptUnapplied ha1
      have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) := by
        rw [step_recoverOpen p x hb]; simp [hreg, recovered]
      have hy3 : (recovered x).attempt = 3 := by simp [recovered, recoverAttempt, ha1, harev_eq]
      exact ⟨.cons hrec .recoverOpen (.refl _),
        ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
          fun h => by omega, fun h => by omega,
          fun _ _ => ⟨rfl, hy3, fun _ _ => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨hreg, hk0, _, hbr0, ha0⟩ := P.phaseFirstBind hph
    obtain ⟨hr0, _, _, _⟩ := P.unboundClean hk0
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) := by
      rw [step_recoverOpen p x hb]; simp [hreg, recovered]
    have hy0 : (recovered x).attempt = 0 := by simp [recovered, recoverAttempt, ha0]
    refine ⟨.cons hrec .recoverOpen (.refl _), ?_⟩; props_close [recovered]
  · obtain ⟨hreg, _, _, hbr0, ha1, harev_eq⟩ := P.phaseRebindAudit hph
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) := by
      rw [step_recoverOpen p x hb]; simp [hreg, recovered]
    have hy3 : (recovered x).attempt = 3 := by simp [recovered, recoverAttempt, ha1, harev_eq]
    exact ⟨.cons hrec .recoverOpen (.refl _),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega, fun h => by omega,
        fun _ _ => ⟨rfl, hy3, fun _ _ => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨hreg, _, _, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced hph
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) := by
      rw [step_recoverOpen p x hb]; simp [hreg, recovered]
    have hy2 : (recovered x).attempt = 2 := by simp [recovered, recoverAttempt, ha2]
    have hca : ∀ q, step M q (enc (recovered x)) ⟨"checkApplied", [boolV true]⟩ = some (enc (recovered x)) := by
      intro q; rw [step_checkApplied]; simp [recovered, recoverAttempt, hreg, ha2, hpos, harev_eq]
    exact ⟨.cons hrec .recoverOpen (.cons (hca p) .checkApplied (.refl _)),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega,
        fun _ => ⟨rfl, rfl, hy2, hca _⟩,
        fun h _ => by rcases h with h | h; omega; have := (P.brokenState h).2.2.1; omega⟩⟩

theorem binding_recovery_converges {p : Params} {x : PB} (hr : Reachable M p (enc x)) :
    ∃ y, FaithfulBindingTrace p x y 0 ∧ BindingRecovered x y 0 :=
  ⟨recovered x, binding_recovered_settles hr⟩

theorem binding_recovery_with_retry_converges {p : Params} {x : PB} {tk : Nat}
    (hr : Reachable M p (enc x)) (hcut : x.phase = 2 ∨ x.broken = true)
    (htk : tk = 1 ∨ tk = 2) (hroom : x.bindingRev < p "maxRev") :
    ∃ z, FaithfulBindingTrace p x z 1 ∧
      z.kind = tk ∧ z.bindingRev = x.bindingRev + 1 ∧ z.phase = 0 ∧
      z.broken = false ∧ z.attempt = 2 := by
  have P := props_of_reach hr
  have hreg_kind : x.registered = true ∧ x.kind ≠ 0 := by
    rcases hcut with h2 | hbr
    · have := P.phaseRebindAudit h2; exact ⟨this.1, this.2.1⟩
    · have := P.brokenState hbr; exact ⟨this.1, this.2.1⟩
  obtain ⟨y, ht1, hrec⟩ := binding_recovery_converges hr
  obtain ⟨hyrev, hy3, _⟩ := hrec.auditOrBrokenVoided hcut rfl
  have hry : Reachable M p (enc y) := ht1.reachable hr
  have hykind : y.kind = x.kind := hrec.kindPreservedWhenZeroCommits rfl
  have hyreg : y.registered = true := by
    cases hyr : y.registered
    · have := ((props_of_reach hry).unregClean hyr).1; omega
    · rfl
  have hy_lt : y.bindingRev < p "maxRev" := by omega
  have htk_lt : tk < 3 := by omega
  have htk_ne : tk ≠ 0 := by omega
  let z1 := { y with phase := 2, pendingKind := tk, attempt := 1, attemptRev := y.bindingRev + 1 }
  have hs1 : step M p (enc y)
      ⟨"rebindBegin", [enumV tk, boolV true, boolV true, boolV true, enumV 0,
        boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc z1) := by
    rw [step_rebindBegin]
    simp [htk_lt, hyreg, hrec.idle, hrec.notBroken, hykind, hreg_kind.2, htk_ne, anyBlocker, hy_lt, z1]
  have hbz1 := bounds_of_reach (.step _ hry hs1)
  let z2 := { z1 with
    kind := z1.pendingKind, pendingKind := 0, bindingRev := z1.attemptRev,
    phase := 3, attempt := 2, lastAction := 7 }
  have hs2 : step M p (enc z1) ⟨"rebindCommit", []⟩ = some (enc z2) := by
    rw [step_rebindCommit p z1 hbz1]; simp [z1, z2, hyreg, hrec.notBroken, hykind, hreg_kind.2, htk_ne]
  let z3 := { z2 with phase := 0 }
  have hs3 : step M p (enc z2) ⟨"rebindFinish", []⟩ = some (enc z3) := by
    rw [step_rebindFinish]; simp [z3, z2, z1, hyreg, hrec.notBroken]
  have ht2 : FaithfulBindingTrace p y z3 1 :=
    .cons hs1 (.rebindBegin tk htk (by omega)) (.cons hs2 .rebindCommit (.cons hs3 .rebindFinish (.refl z3)))
  exact ⟨z3, by simpa using ht1.trans ht2, rfl, by simp [z3, z2, z1, hyrev], rfl, hrec.notBroken, rfl⟩

private theorem init_reach (p : Params) :
    Reachable M p (enc ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩) :=
  Reachable.init

private theorem reach_origin (p : Params) :
    Reachable M p (enc ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩) :=
  .step ⟨"registerNew", [boolV true, boolV true, boolV true, boolV true, boolV false, boolV true, boolV false,
      boolV false, boolV false, boolV false, boolV false]⟩
    (init_reach p) (by rw [step_registerNew]; simp [newKind])

private theorem reach_unbound (p : Params) :
    Reachable M p (enc ⟨true, 0, 0, false, 0, 0, 0, 0, 1⟩) :=
  .step ⟨"registerNew", [boolV true, boolV true, boolV true, boolV true, boolV false, boolV false, boolV false,
      boolV false, boolV false, boolV false, boolV false]⟩
    (init_reach p) (by rw [step_registerNew]; simp [newKind])

theorem witness_binding_first_bind_rollback_keeps_unbound (p : Params) :
    ∃ x_pend y,
      Reachable M p (enc x_pend) ∧ x_pend.phase = 1 ∧ x_pend.pendingKind = 2 ∧
      FaithfulBindingTrace p x_pend y 0 ∧ y.kind = 0 ∧ y.bindingRev = 0 ∧ y.phase = 0 := by
  let x0 : PB := ⟨true, 0, 0, false, 0, 0, 0, 0, 1⟩
  have hr0 := reach_unbound p
  let x1 : PB := { x0 with phase := 1, pendingKind := 2, lastAction := 5 }
  have h1 : step M p (enc x0) ⟨"registerExisting",
      [boolV true, enumV 0, enumV 1, enumV 0,
       boolV false, boolV false, boolV false, boolV false]⟩ = some (enc x1) := by
    rw [step_registerExisting p x0 (bounds_of_reach hr0)]
    simp [x0, x1, regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal, anyBlocker]
  let y : PB := { x1 with pendingKind := 0, phase := 0, lastAction := 0 }
  have h2 : step M p (enc x1) ⟨"rollbackFirstBind", []⟩ = some (enc y) := by
    rw [step_rollbackFirstBind]; simp [x1, x0, y]
  exact ⟨x1, y, .step _ hr0 h1, rfl, rfl, .cons h2 .rollbackFirstBind (.refl y), rfl, rfl, rfl⟩

theorem witness_binding_audit_crash_voids_and_retries {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut z,
      Reachable M p (enc x_cut) ∧ x_cut.phase = 2 ∧ x_cut.kind = 1 ∧
      FaithfulBindingTrace p x_cut z 1 ∧ z.kind = 2 ∧ z.bindingRev = 1 ∧ z.phase = 0 ∧ z.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  obtain ⟨z, ht, hkd, hrev, hph, _, ha⟩ :=
    binding_recovery_with_retry_converges hr1 (.inl rfl) (.inr rfl) (by simp [x1, x0]; omega)
  exact ⟨x1, z, hr1, rfl, rfl, ht, hkd, hrev, hph, ha⟩

theorem witness_binding_void_failed_broken_restart_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_broken z,
      Reachable M p (enc x_broken) ∧ x_broken.broken = true ∧
      (∀ tk cv tv em ss hc hi hso hsch rm,
        step M p (enc x_broken) ⟨"rebindBegin",
          [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
           boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
      FaithfulBindingTrace p x_broken z 1 ∧ z.kind = 2 ∧ z.bindingRev = 1 ∧ z.broken = false ∧ z.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  let x2 := { x1 with phase := 0, pendingKind := 0, broken := true }
  have h2 : step M p (enc x1) ⟨"rebindVoidFailed", []⟩ = some (enc x2) := by
    rw [step_rebindVoidFailed]; simp [x1, x2, x0]
  have hr2 : Reachable M p (enc x2) := .step _ (.step _ (reach_origin p) h1) h2
  obtain ⟨z, ht, hkd, hrev, _, hbr, ha⟩ :=
    binding_recovery_with_retry_converges hr2 (.inr rfl) (.inr rfl) (by simp [x2, x1, x0]; omega)
  exact ⟨x2, z, hr2, rfl, (binding_crash_audit_soundness_and_broken_lock hr2).2.1 rfl |>.2.2.1,
    ht, hkd, hrev, hbr, ha⟩

theorem witness_binding_registry_replaced_replays_no_dup {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut y,
      Reachable M p (enc x_cut) ∧ x_cut.phase = 3 ∧ x_cut.kind = 2 ∧
      FaithfulBindingTrace p x_cut y 0 ∧ y.kind = 2 ∧ y.bindingRev = 1 ∧ y.phase = 0 ∧ y.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  let x2 := { x1 with kind := 2, pendingKind := 0, bindingRev := 1, phase := 3, attempt := 2, lastAction := 7 }
  have h2 : step M p (enc x1) ⟨"rebindCommit", []⟩ = some (enc x2) := by
    rw [step_rebindCommit p x1 (bounds_of_reach hr1)]; simp [x1, x2, x0]
  have hr2 : Reachable M p (enc x2) := .step _ hr1 h2
  obtain ⟨y, ht, hrec⟩ := binding_recovery_converges hr2
  obtain ⟨_, hyrev, hya2, _⟩ := hrec.replacedPreservesNoDup rfl
  exact ⟨x2, y, hr2, rfl, rfl, ht, hrec.kindPreservedWhenZeroCommits rfl, hyrev, hrec.idle, hya2⟩

theorem witness_binding_noop_at_ceiling_and_real_rebind_refused :
    let p : Params := fun _ => 1
    ∃ x_ceil y_noop,
      Reachable M p (enc x_ceil) ∧ x_ceil.bindingRev = 1 ∧
      step M p (enc x_ceil) ⟨"rebindNoop", [boolV true, boolV true, boolV true]⟩ = some (enc y_noop) ∧
      y_noop.bindingRev = 1 ∧ y_noop.lastAction = 6 ∧
      step M p (enc x_ceil) ⟨"rebindBegin",
        [enumV 1, boolV true, boolV true, boolV true, enumV 0,
         boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none := by
  let p : Params := fun _ => 1
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker, p]
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  let x2 := { x1 with kind := 2, pendingKind := 0, bindingRev := 1, phase := 3, attempt := 2, lastAction := 7 }
  have h2 : step M p (enc x1) ⟨"rebindCommit", []⟩ = some (enc x2) := by
    rw [step_rebindCommit p x1 (bounds_of_reach hr1)]; simp [x1, x2, x0]
  let x3 := { x2 with phase := 0 }
  have h3 : step M p (enc x2) ⟨"rebindFinish", []⟩ = some (enc x3) := by
    rw [step_rebindFinish]; simp [x2, x3, x1, x0]
  let y := { x3 with lastAction := 6 }
  exact ⟨x3, y, .step _ (.step _ hr1 h2) h3, rfl,
    by rw [step_rebindNoop]; simp [x3, x2, x1, x0, y], rfl, rfl,
    by rw [step_rebindBegin]; simp [x3, x2, x1, x0]⟩

structure BindingDisk (Remote : Type) where
  remote : Remote
  kind : Nat
  bindingRev : Nat
  deriving DecidableEq, Repr

def BindingDisk.Valid {Remote : Type} (disk : BindingDisk Remote) : Prop :=
  disk.kind < 3 ∧ (disk.kind = 0 → disk.bindingRev = 0)

structure BindingAuditWrite (ReceiptId AttemptId Payload : Type) where
  attemptId : AttemptId
  rev : Nat
  receipt : ReceiptId
  payload : Payload
  deriving DecidableEq, Repr

inductive BindingAuditLine (ReceiptId AttemptId Payload : Type) where
  | write (w : BindingAuditWrite ReceiptId AttemptId Payload)
  | void (attemptId : AttemptId)
  deriving DecidableEq, Repr

abbrev bindingAuditOps {ReceiptId AttemptId Payload : Type} :
    AuditLineOps (BindingAuditLine ReceiptId AttemptId Payload)
      (BindingAuditWrite ReceiptId AttemptId Payload) AttemptId where
  mkWrite := .write
  mkVoid := .void
  asWrite := fun | .write w => some w | .void _ => none
  asVoid := fun | .void a => some a | .write _ => none
  attemptId := BindingAuditWrite.attemptId
  asWrite_mkWrite := fun _ => rfl
  asWrite_mkVoid := fun _ => rfl
  asVoid_mkWrite := fun _ => rfl
  asVoid_mkVoid := fun _ => rfl
  line_cases := fun | .write w => .inl ⟨w, rfl⟩ | .void a => .inr ⟨a, rfl⟩

abbrev bindingAppliedTo {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (w : BindingAuditWrite ReceiptId AttemptId Payload) : Prop :=
  0 < w.rev ∧ w.rev ≤ disk.bindingRev

def voidedBindingAttempts {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (aid : AttemptId) : Bool :=
  isVoided bindingAuditOps log aid

def bindingWrites {ReceiptId AttemptId Payload : Type}
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    List (BindingAuditWrite ReceiptId AttemptId Payload) :=
  filterWrites bindingAuditOps log fun _ => true

def liveBindings {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    List (BindingAuditWrite ReceiptId AttemptId Payload) :=
  filterWrites bindingAuditOps log fun w => !voidedBindingAttempts log w.attemptId

def liveAppliedBindings {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (disk : BindingDisk Remote) (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    List (BindingAuditWrite ReceiptId AttemptId Payload) :=
  filterWrites bindingAuditOps log fun w =>
    !voidedBindingAttempts log w.attemptId && decide (bindingAppliedTo disk w)

structure BindingRecordsValid {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop where
  diskValid : disk.Valid
  diskBounded : disk.bindingRev ≤ p "maxRev"
  logBounded : ∀ w ∈ bindingWrites log, w.rev ≤ p "maxRev"
  attemptsUnique : (writeAttemptIds bindingAuditOps log).Nodup
  receiptsUnique : ((liveBindings log).map BindingAuditWrite.receipt).Nodup
  revisionsUnique : ((liveAppliedBindings disk log).map BindingAuditWrite.rev).Nodup
  historyComplete : ∀ r ∈ List.range disk.bindingRev,
    r + 1 ∈ (liveAppliedBindings disk log).map BindingAuditWrite.rev

instance {Remote ReceiptId AttemptId Payload : Type} [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    Decidable (BindingRecordsValid p disk log) :=
  decidable_of_iff
    ((disk.kind < 3 ∧ (disk.kind = 0 → disk.bindingRev = 0)) ∧
      disk.bindingRev ≤ p "maxRev" ∧ (∀ w ∈ bindingWrites log, w.rev ≤ p "maxRev") ∧
      (writeAttemptIds bindingAuditOps log).Nodup ∧
      ((liveBindings log).map BindingAuditWrite.receipt).Nodup ∧
      ((liveAppliedBindings disk log).map BindingAuditWrite.rev).Nodup ∧
      ∀ r ∈ List.range disk.bindingRev, r + 1 ∈ (liveAppliedBindings disk log).map BindingAuditWrite.rev)
    ⟨fun ⟨h0, h1, h2, h3, h4, h5, h6⟩ => ⟨h0, h1, h2, h3, h4, h5, h6⟩,
      fun ⟨h0, h1, h2, h3, h4, h5, h6⟩ => ⟨h0, h1, h2, h3, h4, h5, h6⟩⟩

theorem mem_bindingWrites {ReceiptId AttemptId Payload : Type}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload} :
    w ∈ bindingWrites log ↔ .write w ∈ log := by
  unfold bindingWrites
  rw [filterWrites_mem_iff]
  simp

theorem mem_liveBindings {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload} :
    w ∈ liveBindings log ↔ .write w ∈ log ∧ voidedBindingAttempts log w.attemptId = false := by
  unfold liveBindings
  rw [filterWrites_mem_iff]
  simp

theorem mem_liveAppliedBindings {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {disk : BindingDisk Remote} {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload} :
    w ∈ liveAppliedBindings disk log ↔
      .write w ∈ log ∧ voidedBindingAttempts log w.attemptId = false ∧ bindingAppliedTo disk w := by
  unfold liveAppliedBindings
  rw [filterWrites_mem_iff]
  simp

def FreshBindingAttempt {ReceiptId AttemptId Payload : Type}
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (aid : AttemptId) : Prop :=
  .void aid ∉ log ∧ ∀ w, .write w ∈ log → w.attemptId ≠ aid

def bindingLineAttempt {ReceiptId AttemptId Payload : Type} :
    BindingAuditLine ReceiptId AttemptId Payload → AttemptId
  | .write w => w.attemptId
  | .void a => a

theorem freshBindingAttempt_iff {ReceiptId AttemptId Payload : Type}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId} :
    aid ∉ log.map bindingLineAttempt ↔ FreshBindingAttempt log aid := by
  refine ⟨fun hn => ⟨fun h => hn (List.mem_map.mpr ⟨_, h, rfl⟩),
    fun w h he => hn (List.mem_map.mpr ⟨_, h, he⟩)⟩, fun h hm => ?_⟩
  obtain ⟨line, hline, he⟩ := List.mem_map.mp hm
  cases line with
  | write w => exact h.2 w hline he
  | void a => exact h.1 (by simpa [← he, bindingLineAttempt] using hline)

instance {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (aid : AttemptId) :
    Decidable (FreshBindingAttempt log aid) := decidable_of_iff _ freshBindingAttempt_iff

def FreshBindingReceipt {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (receipt : ReceiptId) : Prop :=
  ∀ w ∈ liveBindings log, w.receipt ≠ receipt

theorem voided_append_write {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (w : BindingAuditWrite ReceiptId AttemptId Payload) (aid : AttemptId) :
    voidedBindingAttempts (log ++ [.write w]) aid = voidedBindingAttempts log aid := by
  simp [voidedBindingAttempts, isVoided]

theorem not_voided_of_fresh {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : FreshBindingAttempt log aid) : voidedBindingAttempts log aid = false := by
  cases hv : voidedBindingAttempts log aid
  · rfl
  · exfalso
    rw [voidedBindingAttempts, isVoided, List.any_eq_true] at hv
    obtain ⟨line, hline, hmatch⟩ := hv
    cases line with
    | write w => simp at hmatch
    | void a =>
      have : a = aid := by simpa using hmatch
      subst this
      exact h.1 hline

def reconstructBindingAuditState {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (w : BindingAuditWrite ReceiptId AttemptId Payload) : PB :=
  { registered := true, kind := disk.kind, bindingRev := disk.bindingRev,
    broken := false, phase := 0, pendingKind := 0, attempt := 1, attemptRev := w.rev, lastAction := 0 }

def decideBindingAuditVoidKernel {Remote ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : BindingDisk Remote)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) : Bool :=
  let st := reconstructBindingAuditState disk w
  match step M p (enc st) ⟨"recoverOpen", []⟩ with
  | some s' => decide (s' = enc { st with broken := false, phase := 0, pendingKind := 0, attempt := 3 })
  | none => false

def startupVoidBindingLog {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    List (BindingAuditLine ReceiptId AttemptId Payload) :=
  startupVoidLog bindingAuditOps (decideBindingAuditVoidKernel p disk) log

def settleBindingLog {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    Option (List (BindingAuditLine ReceiptId AttemptId Payload)) :=
  if BindingRecordsValid p disk log then some (startupVoidBindingLog p disk log) else none

def reconstructBindingAppliedState {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (w : BindingAuditWrite ReceiptId AttemptId Payload)
    (voided : Bool) : PB :=
  { registered := true, kind := disk.kind, bindingRev := disk.bindingRev,
    broken := false, phase := 0, pendingKind := 0,
    attempt := if voided then 3 else if decide (bindingAppliedTo disk w) then 2 else 1,
    attemptRev := w.rev, lastAction := 0 }

def decideBindingAppliedKernel {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId]
    (p : Params) (disk : BindingDisk Remote)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) (voided : Bool) (reqReceipt : ReceiptId) : Bool :=
  let st := reconstructBindingAppliedState disk w voided
  (step M p (enc st) ⟨"checkApplied", [boolV (decide (w.receipt = reqReceipt))]⟩).isSome

def findBindingApplied {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (reqReceipt : ReceiptId) : Option Payload :=
  log.findSome? fun
    | .void _ => none
    | .write w =>
        if decideBindingAppliedKernel p disk w (voidedBindingAttempts log w.attemptId) reqReceipt then
          some w.payload
        else none

structure PendingBindingReq (Remote ReceiptId AttemptId Payload : Type) where
  receipt : ReceiptId
  expectedRemote : Remote
  targetRemote : Remote
  targetKind : Nat
  clientValid : Bool
  targetValid : Bool
  scanStatus : Nat
  hasCards : Bool
  hasIntegrations : Bool
  hasStartOrders : Bool
  hasSchedules : Bool
  room : Bool
  newAttemptId : AttemptId
  newPayload : Payload
  noopPayload : Payload

inductive BindingSettleResult (Payload : Type) where
  | replayed (payload : Payload)
  | noop (payload : Payload)
  | committed (payload : Payload)
  | refused
  | corruptRecords
  deriving DecidableEq, Repr

def idleBindingDiskState {Remote : Type} (disk : BindingDisk Remote) : PB :=
  ⟨true, disk.kind, disk.bindingRev, false, 0, 0, if disk.bindingRev = 0 then 0 else 2,
    disk.bindingRev, if disk.bindingRev = 0 then 1 else 7⟩

theorem idleBindingDiskState_reachable {Remote : Type} {p : Params} {disk : BindingDisk Remote}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev") :
    Reachable M p (enc (idleBindingDiskState disk)) :=
  idle_at_revision_reachable disk.kind disk.bindingRev hvalid.1 hvalid.2 hrev

def bindingRequestValid {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Prop :=
  req.clientValid = true ∧ req.targetValid = true ∧ req.expectedRemote = disk.remote ∧ disk.kind ≠ 0

def bindingRealRebindAllowed {Remote ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : BindingDisk Remote)
    (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Prop :=
  bindingRequestValid disk req ∧
    (req.targetKind = 1 ∨ req.targetKind = 2) ∧
    req.scanStatus = 0 ∧
    anyBlocker req.hasCards req.hasIntegrations req.hasStartOrders req.hasSchedules = false ∧
    req.room = true ∧ disk.bindingRev < p "maxRev"

def rebindCheckEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindCheck",
    [boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote)),
     boolV (decide (req.targetRemote = disk.remote)),
     enumV req.scanStatus, boolV req.hasCards, boolV req.hasIntegrations,
     boolV req.hasStartOrders, boolV req.hasSchedules, boolV req.room]⟩

def rebindBeginEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindBegin",
    [enumV req.targetKind, boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote)),
     enumV req.scanStatus, boolV req.hasCards, boolV req.hasIntegrations,
     boolV req.hasStartOrders, boolV req.hasSchedules, boolV req.room]⟩

def rebindNoopEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindNoop",
    [boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote))]⟩

def settlePendingBinding {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (req : PendingBindingReq Remote ReceiptId AttemptId Payload) :
    BindingSettleResult Payload × BindingDisk Remote ×
      List (BindingAuditLine ReceiptId AttemptId Payload) × Nat :=
  match settleBindingLog p disk log with
  | none => (.corruptRecords, disk, log, 0)
  | some log1 =>
    match findBindingApplied p disk log1 req.receipt with
    | some orig => (.replayed orig, disk, log1, 0)
    | none =>
        let s0 := enc (idleBindingDiskState disk)
        match step M p s0 (rebindCheckEv disk req) with
        | none => (.refused, disk, log1, 0)
        | some _ =>
            if req.targetRemote = disk.remote then
              match step M p s0 (rebindNoopEv disk req) with
              | some _ => (.noop req.noopPayload, disk, log1, 0)
              | none => (.refused, disk, log1, 0)
            else if ¬ FreshBindingAttempt log1 req.newAttemptId then (.refused, disk, log1, 0)
            else
              match step M p s0 (rebindBeginEv disk req) with
              | none => (.refused, disk, log1, 0)
              | some s1 =>
                  match step M p s1 ⟨"rebindCommit", []⟩ with
                  | none => (.refused, disk, log1, 0)
                  | some s2 =>
                      match step M p s2 ⟨"rebindFinish", []⟩ with
                      | none => (.refused, disk, log1, 0)
                      | some _ =>
                          (.committed req.newPayload, ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩,
                            log1 ++ [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩], 1)

theorem binding_disk_recoverOpen_classifies_exact {Remote ReceiptId AttemptId Payload : Type}
    {p : Params} {disk : BindingDisk Remote}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev") (hw : w.rev ≤ p "maxRev") :
    let st := reconstructBindingAuditState disk w
    ∃ y, step M p (enc st) ⟨"recoverOpen", []⟩ = some (enc y) ∧
      y.kind = disk.kind ∧ y.bindingRev = disk.bindingRev ∧ y.broken = false ∧ y.phase = 0 ∧
      (y.attempt = 2 ↔ bindingAppliedTo disk w) ∧
      (y.attempt = 3 ↔ ¬ bindingAppliedTo disk w) ∧
      (decideBindingAuditVoidKernel p disk w = true ↔ ¬ bindingAppliedTo disk w) := by
  dsimp only
  let st := reconstructBindingAuditState disk w
  have hb : Bounds p st := ⟨hvalid.1, hrev, by dsimp [st, reconstructBindingAuditState]; decide,
    by dsimp [st, reconstructBindingAuditState]; decide, by dsimp [st, reconstructBindingAuditState]; decide, hw,
    by dsimp [st, reconstructBindingAuditState]; decide⟩
  let y := { st with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt st }
  have hstep : step M p (enc st) ⟨"recoverOpen", []⟩ = some (enc y) := by
    rw [step_recoverOpen p st hb]; simp [st, y, reconstructBindingAuditState]
  have ha_app : y.attempt = 2 ↔ bindingAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructBindingAuditState, bindingAppliedTo]
    by_cases h : 0 < w.rev ∧ w.rev ≤ disk.bindingRev <;> simp [h]
  have ha_void : y.attempt = 3 ↔ ¬ bindingAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructBindingAuditState, bindingAppliedTo]
    by_cases h : 0 < w.rev ∧ w.rev ≤ disk.bindingRev <;> simp [h]
  have hdec : decideBindingAuditVoidKernel p disk w = true ↔ ¬ bindingAppliedTo disk w := by
    dsimp [decideBindingAuditVoidKernel]; rw [hstep]
    constructor
    · intro hd; exact ha_void.mp (by simpa using congrArg PB.attempt (enc_inj (by simpa using hd)))
    · intro hna
      have hy3 : recoverAttempt st = 3 := by simpa [y] using ha_void.mpr hna
      simp [show y = { st with broken := false, phase := 0, pendingKind := 0, attempt := 3 } by dsimp [y]; rw [hy3], st]
  exact ⟨y, hstep, rfl, rfl, rfl, rfl, ha_app, ha_void, hdec⟩

private theorem startupVoid_sound {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (valid : BindingRecordsValid p disk log) :
    let log' := startupVoidBindingLog p disk log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → bindingAppliedTo disk w →
      voidedBindingAttempts log' w.attemptId = voidedBindingAttempts log w.attemptId) ∧
    startupVoidBindingLog p disk log' = log' :=
  startupVoidLog_sound_and_idempotent bindingAuditOps
    (decideBindingAuditVoidKernel p disk) (bindingAppliedTo disk) log
    (fun _ _ h1 h2 h => unique_write_of_nodup bindingAuditOps valid.attemptsUnique h1 h2 h)
    (fun w hw => by
      obtain ⟨_, _, _, _, _, _, _, _, hdec⟩ := binding_disk_recoverOpen_classifies_exact
        valid.diskValid valid.diskBounded (valid.logBounded w (mem_bindingWrites.mpr hw))
      exact hdec)

theorem liveApplied_settled {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (valid : BindingRecordsValid p disk log) :
    liveAppliedBindings disk (startupVoidBindingLog p disk log) = liveAppliedBindings disk log := by
  obtain ⟨⟨vs, hvs, hvoid⟩, _, _, happ, _⟩ := startupVoid_sound valid
  have hnil : ∀ pred, filterWrites bindingAuditOps vs pred = [] := fun pred =>
    filterWrites_eq_nil bindingAuditOps fun w hw => by
      obtain ⟨_, h⟩ := hvoid _ hw; cases h
  unfold liveAppliedBindings
  rw [hvs, filterWrites_append, hnil, List.append_nil, ← hvs]
  apply filterWrites_congr
  intro w hw
  by_cases h : bindingAppliedTo disk w
  · simp [happ w hw h]
  · simp [h]

theorem live_settled {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (valid : BindingRecordsValid p disk log) :
    (liveBindings (startupVoidBindingLog p disk log)).Sublist (liveBindings log) := by
  obtain ⟨⟨vs, hvs, hvoid⟩, _, hun, happ, _⟩ := startupVoid_sound valid
  have hnil : ∀ pred, filterWrites bindingAuditOps vs pred = [] := fun pred =>
    filterWrites_eq_nil bindingAuditOps fun w hw => by
      obtain ⟨_, h⟩ := hvoid _ hw; cases h
  unfold liveBindings
  rw [hvs, filterWrites_append, hnil, List.append_nil, ← hvs]
  apply filterWrites_sublist
  intro w hw hlive
  by_cases h : bindingAppliedTo disk w
  · rwa [happ w hw h] at hlive
  · rw [hun w hw h] at hlive; cases hlive

theorem fresh_settled {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId} :
    FreshBindingAttempt (startupVoidBindingLog p disk log) aid ↔ FreshBindingAttempt log aid := by
  have hnew : ∀ line ∈ newVoidLines bindingAuditOps (decideBindingAuditVoidKernel p disk) log,
      ∃ w, .write w ∈ log ∧ line = .void w.attemptId := by
    intro line hline
    rw [newVoidLines, List.mem_filterMap] at hline
    obtain ⟨source, hs, hmap⟩ := hline
    cases source with
    | void _ => simp at hmap
    | write w =>
      simp only at hmap
      split at hmap
      · exact ⟨w, hs, (Option.some.inj hmap).symm⟩
      · cases hmap
  refine ⟨fun h => ⟨fun hv => h.1 (List.mem_append_left _ hv),
    fun w hw => h.2 w (List.mem_append_left _ hw)⟩, fun h => ⟨fun hv => ?_, fun w hw => ?_⟩⟩
  · rcases List.mem_append.mp hv with hv | hv
    · exact h.1 hv
    · obtain ⟨w, hw, he⟩ := hnew _ hv
      cases he
      exact h.2 w hw rfl
  · rcases List.mem_append.mp hw with hw | hw
    · exact h.2 w hw
    · obtain ⟨_, _, he⟩ := hnew _ hw; cases he

theorem binding_startupVoidLog_sound_and_idempotent {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (valid : BindingRecordsValid p disk log) :
    let log' := startupVoidBindingLog p disk log
    settleBindingLog p disk log = some log' ∧
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → bindingAppliedTo disk w →
      voidedBindingAttempts log' w.attemptId = voidedBindingAttempts log w.attemptId) ∧
    BindingRecordsValid p disk log' ∧ settleBindingLog p disk log' = some log' := by
  dsimp only
  obtain ⟨⟨vs, hvs, hvoid⟩, hmem, hun, happ, hidem⟩ := startupVoid_sound valid
  have valid' : BindingRecordsValid p disk (startupVoidBindingLog p disk log) := {
    diskValid := valid.diskValid
    diskBounded := valid.diskBounded
    logBounded := fun w hw => valid.logBounded w (mem_bindingWrites.mpr ((hmem w).mp (mem_bindingWrites.mp hw)))
    attemptsUnique := by
      rw [hvs]; exact nodup_append_voids bindingAuditOps valid.attemptsUnique hvoid
    receiptsUnique := valid.receiptsUnique.sublist ((live_settled valid).map _)
    revisionsUnique := by rw [liveApplied_settled valid]; exact valid.revisionsUnique
    historyComplete := by rw [liveApplied_settled valid]; exact valid.historyComplete }
  exact ⟨ite_eq_left valid, ⟨vs, hvs, hvoid⟩, hmem, hun, happ, valid',
    (ite_eq_left valid').trans (congrArg some hidem)⟩

theorem binding_invalid_records_refused {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)} :
    (settleBindingLog p disk log = none ↔ ¬ BindingRecordsValid p disk log) ∧
    (¬ BindingRecordsValid p disk log →
      ∀ req : PendingBindingReq Remote ReceiptId AttemptId Payload,
        settlePendingBinding p disk log req = (.corruptRecords, disk, log, 0)) := by
  have hnone : settleBindingLog p disk log = none ↔ ¬ BindingRecordsValid p disk log := by
    unfold settleBindingLog; split <;> simp_all
  exact ⟨hnone, fun h req => by unfold settlePendingBinding; rw [hnone.mpr h]⟩

theorem witness_binding_untrusted_logs_refused :
    let p : Params := fun _ => 2
    let sameAttempt : List (BindingAuditLine Nat Nat Nat) := [.write ⟨7, 1, 10, 100⟩, .write ⟨7, 2, 11, 200⟩]
    let sameReceipt : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩, .write ⟨2, 2, 9, 200⟩]
    let sameRevision : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩, .write ⟨2, 1, 8, 200⟩]
    let beyondCeiling : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 3, 9, 100⟩]
    let missingRow : List (BindingAuditLine Nat Nat Nat) := [.write ⟨2, 2, 8, 200⟩]
    let complete : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩, .write ⟨2, 2, 8, 200⟩]
    let retried : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩, .void 1, .write ⟨2, 1, 9, 200⟩]
    let disk0 : BindingDisk Nat := ⟨0, 1, 0⟩
    let disk1 : BindingDisk Nat := ⟨0, 1, 1⟩
    let disk2 : BindingDisk Nat := ⟨0, 2, 2⟩
    let unbound2 : BindingDisk Nat := ⟨0, 0, 2⟩
    (startupVoidBindingLog p disk1 sameAttempt = sameAttempt ++ [.void 7] ∧
      findBindingApplied p disk1 sameAttempt 10 = some 100 ∧
      findBindingApplied p disk1 (startupVoidBindingLog p disk1 sameAttempt) 10 = none ∧
      findBindingApplied p disk2 sameReceipt 9 = some 100 ∧
      findBindingApplied p disk2 sameReceipt.reverse 9 = some 200) ∧
    (settleBindingLog p disk1 sameAttempt = none ∧ settleBindingLog p disk2 sameReceipt = none ∧
      settleBindingLog p disk1 sameReceipt = none ∧ settleBindingLog p disk0 sameReceipt = none ∧
      settleBindingLog p disk1 sameRevision = none ∧ settleBindingLog p disk0 beyondCeiling = none ∧
      settleBindingLog p disk1 ([] : List (BindingAuditLine Nat Nat Nat)) = none ∧
      settleBindingLog p disk2 missingRow = none ∧ settleBindingLog p unbound2 complete = none) ∧
    settleBindingLog p disk2 complete = some complete ∧ settleBindingLog p disk1 retried = some retried ∧
    ∀ req : PendingBindingReq Nat Nat Nat Nat,
      settlePendingBinding p disk1 sameAttempt req = (.corruptRecords, disk1, sameAttempt, 0) ∧
      settlePendingBinding p disk2 sameReceipt req = (.corruptRecords, disk2, sameReceipt, 0) := by
  intro p sameAttempt sameReceipt sameRevision beyondCeiling missingRow complete retried disk0 disk1 disk2 unbound2
  have h1 : settleBindingLog p disk1 sameAttempt = none := by decide
  have h2 : settleBindingLog p disk2 sameReceipt = none := by decide
  exact ⟨by decide, ⟨h1, h2, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩,
    by decide, by decide, fun req =>
    ⟨binding_invalid_records_refused.2 (binding_invalid_records_refused (Remote := Nat).1.mp h1) req,
      binding_invalid_records_refused.2 (binding_invalid_records_refused (Remote := Nat).1.mp h2) req⟩⟩

private theorem decideBindingAppliedKernel_iff {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId]
    (p : Params) (disk : BindingDisk Remote)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) (voided : Bool) (reqReceipt : ReceiptId) :
    decideBindingAppliedKernel p disk w voided reqReceipt = true ↔
      voided = false ∧ bindingAppliedTo disk w ∧ w.receipt = reqReceipt := by
  dsimp [decideBindingAppliedKernel, reconstructBindingAppliedState]
  rw [step_checkApplied]
  cases voided
  · by_cases happ : bindingAppliedTo disk w
    · by_cases hr : w.receipt = reqReceipt <;> simp [bindingAppliedTo, happ.1, happ.2, hr]
    · simp [happ]
  · simp

theorem binding_disk_pending_applied_replays_original_no_dup
    {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload}
    {w0 : BindingAuditWrite ReceiptId AttemptId Payload}
    (valid : BindingRecordsValid p disk log)
    (hw0_mem : .write w0 ∈ log) (hw0_nv : voidedBindingAttempts log w0.attemptId = false)
    (hw0_app : bindingAppliedTo disk w0) (hw0_rec : w0.receipt = req.receipt) :
    let log1 := startupVoidBindingLog p disk log
    findBindingApplied p disk log1 req.receipt = some w0.payload ∧
    settlePendingBinding p disk log req = (.replayed w0.payload, disk, log1, 0) := by
  obtain ⟨hsettle, _, hmem_w, _, happ_pres, _, _⟩ := binding_startupVoidLog_sound_and_idempotent valid
  dsimp only
  let log1 := startupVoidBindingLog p disk log
  have hfind : findBindingApplied p disk log1 req.receipt = some w0.payload := by
    dsimp [findBindingApplied]
    apply findSome_eq_some_of_unique
    · refine ⟨.write w0, (hmem_w w0).mpr hw0_mem, ?_⟩
      have hnv1 : voidedBindingAttempts log1 w0.attemptId = false := by rw [happ_pres w0 hw0_mem hw0_app, hw0_nv]
      have hok := (decideBindingAppliedKernel_iff p disk w0 _ req.receipt).mpr ⟨hnv1, hw0_app, hw0_rec⟩
      simp [hok]
    · intro line hline b hb
      cases line with
      | void _ => simp at hb
      | write w =>
        cases hok : decideBindingAppliedKernel p disk w (voidedBindingAttempts log1 w.attemptId) req.receipt
        · simp [hok] at hb
        · simp [hok] at hb
          obtain ⟨hnv1, happ, hrec⟩ := (decideBindingAppliedKernel_iff p disk w _ req.receipt).mp hok
          have hw_mem := (hmem_w w).mp hline
          have hnv0 : voidedBindingAttempts log w.attemptId = false := by rw [← happ_pres w hw_mem happ]; exact hnv1
          have heq : w = w0 := eq_of_nodup_image valid.receiptsUnique (mem_liveBindings.mpr ⟨hw_mem, hnv0⟩)
            (mem_liveBindings.mpr ⟨hw0_mem, hw0_nv⟩) (hrec.trans hw0_rec.symm)
          subst heq; exact hb.symm
  exact ⟨hfind, by unfold settlePendingBinding; rw [hsettle]; dsimp only; rw [hfind]⟩

theorem binding_disk_pending_unapplied_voided_and_guarded
    {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload}
    (valid : BindingRecordsValid p disk log)
    (hnoapp : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ bindingAppliedTo disk w) :
    let log1 := startupVoidBindingLog p disk log
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log1 w.attemptId = true) ∧
    findBindingApplied p disk log1 req.receipt = none ∧
    ((req.targetRemote = disk.remote ∧ req.scanStatus < 3 ∧ bindingRequestValid disk req) →
      settlePendingBinding p disk log req = (.noop req.noopPayload, disk, log1, 0)) ∧
    ((req.targetRemote ≠ disk.remote ∧ bindingRealRebindAllowed p disk req ∧
        FreshBindingAttempt log req.newAttemptId) →
      settlePendingBinding p disk log req =
        (.committed req.newPayload, ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩,
          log1 ++ [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩], 1)) ∧
    ((¬ bindingRequestValid disk req ∨ ¬ req.scanStatus < 3 ∨ (req.targetRemote ≠ disk.remote ∧
        ¬ (bindingRealRebindAllowed p disk req ∧ FreshBindingAttempt log req.newAttemptId))) →
      settlePendingBinding p disk log req = (.refused, disk, log1, 0)) := by
  obtain ⟨hsettle, _, hmem_w, hunapp, happ_pres, _, _⟩ := binding_startupVoidLog_sound_and_idempotent valid
  dsimp only
  let log1 := startupVoidBindingLog p disk log
  have hfind : findBindingApplied p disk log1 req.receipt = none := by
    dsimp [findBindingApplied]
    apply findSome_none_of_forall
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw_mem := (hmem_w w).mp hline
      cases h : decideBindingAppliedKernel p disk w (voidedBindingAttempts log1 w.attemptId) req.receipt
      · simp [h]
      · obtain ⟨hnv1, happ, hrec⟩ := (decideBindingAppliedKernel_iff p disk w _ req.receipt).mp h
        exact absurd happ (hnoapp w hw_mem (by rw [← happ_pres w hw_mem happ]; exact hnv1) hrec)
  refine ⟨hunapp, hfind, ?_, ?_, ?_⟩
  · rintro ⟨hsame, hss, hcv, htv, hexp, hkd⟩
    have hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) =
        some (enc (idleBindingDiskState disk)) := by
      rw [rebindCheckEv, step_rebindCheck]; simp [idleBindingDiskState, hsame, hss, hcv, htv, hexp, hkd]
    have hnoop : step M p (enc (idleBindingDiskState disk)) (rebindNoopEv disk req) =
        some (enc { idleBindingDiskState disk with lastAction := 6 }) := by
      rw [rebindNoopEv, step_rebindNoop]; simp [idleBindingDiskState, hcv, htv, hexp, hkd]
    unfold settlePendingBinding; rw [hsettle]; dsimp only; rw [hfind]; dsimp only; rw [hchk]; dsimp only
    rw [ite_eq_left hsame, hnoop]
  · rintro ⟨hne, ⟨⟨hcv, htv, hexp, hkd⟩, htk, hss0, hnoBlk, hrm, hlt⟩, hfresh⟩
    have htk_lt : req.targetKind < 3 := by omega
    have htk_ne : req.targetKind ≠ 0 := by omega
    have hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) =
        some (enc (idleBindingDiskState disk)) := by
      rw [rebindCheckEv, step_rebindCheck]; simp [idleBindingDiskState, hcv, htv, hexp, hkd, hss0, hnoBlk, hrm, hlt]
    let st1 : PB := { idleBindingDiskState disk with phase := 2, pendingKind := req.targetKind, attempt := 1, attemptRev := disk.bindingRev + 1 }
    have hs1 : step M p (enc (idleBindingDiskState disk)) (rebindBeginEv disk req) = some (enc st1) := by
      rw [rebindBeginEv, step_rebindBegin]
      simp [st1, idleBindingDiskState, htk_lt, htk_ne, hcv, htv, hexp, hkd, hss0, hnoBlk, hrm, hlt]
    have hb1 : Bounds p st1 := bounds_of_reach
      (.step _ (idleBindingDiskState_reachable valid.diskValid valid.diskBounded) hs1)
    let st2 : PB := { st1 with kind := req.targetKind, pendingKind := 0, bindingRev := disk.bindingRev + 1, phase := 3, attempt := 2, lastAction := 7 }
    have hs2 : step M p (enc st1) ⟨"rebindCommit", []⟩ = some (enc st2) := by
      rw [step_rebindCommit p st1 hb1]; simp [st1, st2, idleBindingDiskState, hkd, htk_ne]
    have hs3 : step M p (enc st2) ⟨"rebindFinish", []⟩ = some (enc { st2 with phase := 0 }) := by
      rw [step_rebindFinish]; simp [st2, st1, idleBindingDiskState]
    unfold settlePendingBinding; rw [hsettle]; dsimp only; rw [hfind]; dsimp only; rw [hchk]; dsimp only
    rw [ite_eq_right hne, ite_eq_right (not_not_intro (fresh_settled.mpr hfresh)), hs1]; dsimp only; rw [hs2]; dsimp only; rw [hs3]
  · intro hbad
    have hbegNone : req.targetRemote ≠ disk.remote → FreshBindingAttempt log req.newAttemptId →
        step M p (enc (idleBindingDiskState disk)) (rebindBeginEv disk req) = none := by
      intro hne hfresh
      rw [rebindBeginEv, step_rebindBegin]; apply ite_none; intro hg
      obtain ⟨htk_lt, hss, _, _, _, hcv, htv, hem, hkd, htk_ne, hss0, hnoBlk, hrm, hlt⟩ := hg
      have hvalid : bindingRequestValid disk req := ⟨hcv, htv, of_decide_eq_true hem, hkd⟩
      rcases hbad with h | h | ⟨_, h⟩
      · exact h hvalid
      · exact h hss
      · exact h ⟨⟨hvalid, by omega, hss0, hnoBlk, hrm, hlt⟩, hfresh⟩
    have hnoopNone : req.targetRemote = disk.remote → req.scanStatus < 3 →
        step M p (enc (idleBindingDiskState disk)) (rebindNoopEv disk req) = none := by
      intro hsame hss
      rw [rebindNoopEv, step_rebindNoop]; apply ite_none
      rintro ⟨_, _, _, hcv, htv, hem, hkd⟩
      rcases hbad with h | h | ⟨h, _⟩
      · exact h ⟨hcv, htv, of_decide_eq_true hem, hkd⟩
      · exact h hss
      · exact h hsame
    unfold settlePendingBinding; rw [hsettle]; dsimp only; rw [hfind]; dsimp only
    cases hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) with
    | none => rfl
    | some _ =>
      have hss : req.scanStatus < 3 := by
        rw [rebindCheckEv, step_rebindCheck] at hchk
        split at hchk
        · rename_i hg; exact hg.1
        · cases hchk
      dsimp only
      by_cases hsame : req.targetRemote = disk.remote
      · rw [ite_eq_left hsame, hnoopNone hsame hss]
      · rw [ite_eq_right hsame]
        by_cases hfresh : FreshBindingAttempt log req.newAttemptId
        · rw [ite_eq_right (not_not_intro (fresh_settled.mpr hfresh)), hbegNone hsame hfresh]
        · rw [ite_eq_left fun h => hfresh (fresh_settled.mp h)]

def audited : List Lean.Name := [
  ``binding_recovered_settles,
  ``binding_recovery_converges,
  ``binding_recovery_with_retry_converges,
  ``witness_binding_first_bind_rollback_keeps_unbound,
  ``witness_binding_audit_crash_voids_and_retries,
  ``witness_binding_void_failed_broken_restart_converges,
  ``witness_binding_registry_replaced_replays_no_dup,
  ``witness_binding_noop_at_ceiling_and_real_rebind_refused,
  ``idleBindingDiskState_reachable,
  ``binding_disk_recoverOpen_classifies_exact,
  ``binding_startupVoidLog_sound_and_idempotent,
  ``binding_invalid_records_refused,
  ``witness_binding_untrusted_logs_refused,
  ``binding_disk_pending_applied_replays_original_no_dup,
  ``binding_disk_pending_unapplied_voided_and_guarded
]

end KanderFormal.Proofs.ProjectBindingRecovery

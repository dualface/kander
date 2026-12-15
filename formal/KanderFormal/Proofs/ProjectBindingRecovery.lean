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
         boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩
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

theorem binding_recovery_converges {p : Params} {x : PB} (hr : Reachable M p (enc x)) :
    ∃ y, FaithfulBindingTrace p x y 0 ∧ BindingRecovered x y 0 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  split_fin hb.2.2.1 with hph
  · cases hbr : x.broken
    · have hne1 := (binding_crash_audit_soundness_and_broken_lock hr).1 hph hbr
      have hpk0 := P.phaseIdle hph
      refine ⟨x, .refl x, ?_⟩; props_close
    · obtain ⟨hreg, _, _, _, ha1⟩ := P.brokenState hbr
      obtain ⟨_, _, harev_eq, _⟩ := P.attemptUnapplied ha1
      let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
      have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by rw [step_recoverOpen p x hb]; simp [hreg, y]
      have hy3 : y.attempt = 3 := by simp [y, recoverAttempt, ha1, harev_eq]
      refine ⟨y, .cons hrec .recoverOpen (.refl y),
        ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
          fun h => by omega, fun h => by omega,
          fun _ _ => ⟨rfl, hy3, fun _ _ => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨hreg, hk0, _, hbr0, ha0⟩ := P.phaseFirstBind hph
    obtain ⟨hr0, _, _, _⟩ := P.unboundClean hk0
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by rw [step_recoverOpen p x hb]; simp [hreg, y]
    have hy0 : y.attempt = 0 := by simp [y, recoverAttempt, ha0]
    refine ⟨y, .cons hrec .recoverOpen (.refl y), ?_⟩; props_close [y]
  · obtain ⟨hreg, _, _, hbr0, ha1, harev_eq⟩ := P.phaseRebindAudit hph
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by rw [step_recoverOpen p x hb]; simp [hreg, y]
    have hy3 : y.attempt = 3 := by simp [y, recoverAttempt, ha1, harev_eq]
    refine ⟨y, .cons hrec .recoverOpen (.refl y),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega, fun h => by omega,
        fun _ _ => ⟨rfl, hy3, fun _ _ => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨hreg, _, _, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced hph
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by rw [step_recoverOpen p x hb]; simp [hreg, y]
    have hy2 : y.attempt = 2 := by simp [y, recoverAttempt, ha2]
    have hca : step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y) := by
      rw [step_checkApplied]; simp [y, recoverAttempt, hreg, ha2, hpos, harev_eq]
    refine ⟨y, .cons hrec .recoverOpen (.cons hca .checkApplied (.refl y)),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega,
        fun _ => ⟨rfl, rfl, hy2, by rw [step_checkApplied]; simp [y, recoverAttempt, hreg, ha2, hpos, harev_eq]⟩,
        fun h _ => by rcases h with h | h; omega; have := (P.brokenState h).2.2.1; omega⟩⟩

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
        boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc z1) := by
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
       boolV false, boolV false, boolV false, boolV false, boolV false]⟩ = some (enc x1) := by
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
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  obtain ⟨z, ht, hkd, hrev, hph, _, ha⟩ :=
    binding_recovery_with_retry_converges hr1 (.inl rfl) (.inr rfl) (by simp [x1, x0]; omega)
  exact ⟨x1, z, hr1, rfl, rfl, ht, hkd, hrev, hph, ha⟩

theorem witness_binding_void_failed_broken_restart_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_broken z,
      Reachable M p (enc x_broken) ∧ x_broken.broken = true ∧
      (∀ tk cv tv em ss hc hi hgl hso hg rm,
        step M p (enc x_broken) ⟨"rebindBegin",
          [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
           boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
      FaithfulBindingTrace p x_broken z 1 ∧ z.kind = 2 ∧ z.bindingRev = 1 ∧ z.broken = false ∧ z.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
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
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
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
         boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none := by
  let p : Params := fun _ => 1
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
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

private abbrev bindingAuditOps {ReceiptId AttemptId Payload : Type} :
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

def UniqueBindingAttemptIds {ReceiptId AttemptId Payload : Type}
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop :=
  ∀ w1 w2, .write w1 ∈ log → .write w2 ∈ log → w1.attemptId = w2.attemptId → w1 = w2

def BindingLogBounded {ReceiptId AttemptId Payload : Type}
    (p : Params) (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop :=
  ∀ w, .write w ∈ log → w.rev ≤ p "maxRev"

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
  hasGroupLeases : Bool
  hasStartOrders : Bool
  hasGroups : Bool
  room : Bool
  newAttemptId : AttemptId
  newPayload : Payload
  noopPayload : Payload

inductive BindingSettleResult (Payload : Type) where
  | replayed (payload : Payload)
  | noop (payload : Payload)
  | committed (payload : Payload)
  | refused
  deriving DecidableEq, Repr

def idleBindingDiskState {Remote : Type} (disk : BindingDisk Remote) : PB :=
  ⟨true, disk.kind, disk.bindingRev, false, 0, 0, 0, 0, 0⟩

def bindingRealRebindAllowed {Remote ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : BindingDisk Remote)
    (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Prop :=
  req.clientValid = true ∧ req.targetValid = true ∧
    req.expectedRemote = disk.remote ∧ disk.kind ≠ 0 ∧
    (req.targetKind = 1 ∨ req.targetKind = 2) ∧
    req.scanStatus = 0 ∧
    anyBlocker req.hasCards req.hasIntegrations req.hasGroupLeases req.hasStartOrders req.hasGroups = false ∧
    req.room = true ∧ disk.bindingRev < p "maxRev"

def rebindCheckEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindCheck",
    [boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote)),
     boolV (decide (req.targetRemote = disk.remote)),
     enumV req.scanStatus, boolV req.hasCards, boolV req.hasIntegrations,
     boolV req.hasGroupLeases, boolV req.hasStartOrders, boolV req.hasGroups, boolV req.room]⟩

def rebindBeginEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindBegin",
    [enumV req.targetKind, boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote)),
     enumV req.scanStatus, boolV req.hasCards, boolV req.hasIntegrations,
     boolV req.hasGroupLeases, boolV req.hasStartOrders, boolV req.hasGroups, boolV req.room]⟩

def settlePendingBinding {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (req : PendingBindingReq Remote ReceiptId AttemptId Payload) :
    BindingSettleResult Payload × BindingDisk Remote ×
      List (BindingAuditLine ReceiptId AttemptId Payload) × Nat :=
  let log1 := startupVoidBindingLog p disk log
  match findBindingApplied p disk log1 req.receipt with
  | some orig => (.replayed orig, disk, log1, 0)
  | none =>
      let st0 := idleBindingDiskState disk
      let em := decide (req.expectedRemote = disk.remote)
      match step M p (enc st0) (rebindCheckEv disk req) with
      | none => (.refused, disk, log1, 0)
      | some _ =>
          if req.targetRemote = disk.remote then
            match step M p (enc st0) ⟨"rebindNoop", [boolV req.clientValid, boolV req.targetValid, boolV em]⟩ with
            | some _ => (.noop req.noopPayload, disk, log1, 0)
            | none => (.refused, disk, log1, 0)
          else
            match step M p (enc st0) (rebindBeginEv disk req) with
            | none => (.refused, disk, log1, 0)
            | some s1 =>
                match step M p s1 ⟨"rebindCommit", []⟩ with
                | none => (.refused, disk, log1, 0)
                | some s2 =>
                    match step M p s2 ⟨"rebindFinish", []⟩ with
                    | none => (.refused, disk, log1, 0)
                    | some _ =>
                        let disk' : BindingDisk Remote :=
                          ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩
                        let newRow : BindingAuditWrite ReceiptId AttemptId Payload :=
                          ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩
                        (.committed req.newPayload, disk', log1 ++ [.write newRow], 1)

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

theorem binding_startupVoidLog_sound_and_idempotent {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev")
    (hlog : BindingLogBounded p log) (huniq : UniqueBindingAttemptIds log) :
    let log' := startupVoidBindingLog p disk log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → bindingAppliedTo disk w →
      voidedBindingAttempts log' w.attemptId = voidedBindingAttempts log w.attemptId) ∧
    startupVoidBindingLog p disk log' = log' :=
  startupVoidLog_sound_and_idempotent bindingAuditOps
    (decideBindingAuditVoidKernel p disk) (bindingAppliedTo disk) log huniq
    (fun w hw => by obtain ⟨_, _, _, _, _, _, _, _, hdec⟩ := binding_disk_recoverOpen_classifies_exact hvalid hrev (hlog w hw); exact hdec)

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
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev")
    (hlog : BindingLogBounded p log) (huniq : UniqueBindingAttemptIds log)
    (hw0_mem : .write w0 ∈ log) (hw0_nv : voidedBindingAttempts log w0.attemptId = false)
    (hw0_app : bindingAppliedTo disk w0) (hw0_rec : w0.receipt = req.receipt)
    (hw0_uniq : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      bindingAppliedTo disk w → w.receipt = req.receipt → w = w0) :
    let log1 := startupVoidBindingLog p disk log
    findBindingApplied p disk log1 req.receipt = some w0.payload ∧
    settlePendingBinding p disk log req = (.replayed w0.payload, disk, log1, 0) := by
  obtain ⟨_, hmem_w, _, happ_pres, _⟩ :=
    binding_startupVoidLog_sound_and_idempotent hvalid hrev hlog huniq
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
          have heq := hw0_uniq w hw_mem hnv0 happ hrec
          subst heq; exact hb.symm
  exact ⟨hfind, by dsimp [settlePendingBinding]; rw [hfind]⟩

theorem binding_disk_pending_unapplied_voided_and_guarded
    {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev")
    (hlog : BindingLogBounded p log) (huniq : UniqueBindingAttemptIds log)
    (hnoapp : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ bindingAppliedTo disk w) :
    let log1 := startupVoidBindingLog p disk log
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log1 w.attemptId = true) ∧
    findBindingApplied p disk log1 req.receipt = none ∧
    ((req.targetRemote = disk.remote ∧ req.scanStatus < 3 ∧
      req.clientValid = true ∧ req.targetValid = true ∧
      req.expectedRemote = disk.remote ∧ disk.kind ≠ 0) →
      settlePendingBinding p disk log req = (.noop req.noopPayload, disk, log1, 0)) ∧
    ((req.targetRemote ≠ disk.remote ∧ bindingRealRebindAllowed p disk req) →
      ∃ disk' log', settlePendingBinding p disk log req = (.committed req.newPayload, disk', log', 1) ∧
        disk'.remote = req.targetRemote ∧ disk'.kind = req.targetKind ∧
        disk'.bindingRev = disk.bindingRev + 1 ∧ disk'.Valid) ∧
    ((req.targetRemote ≠ disk.remote ∧ ¬ bindingRealRebindAllowed p disk req) →
      settlePendingBinding p disk log req = (.refused, disk, log1, 0)) := by
  obtain ⟨_, hmem_w, hunapp, happ_pres, _⟩ :=
    binding_startupVoidLog_sound_and_idempotent hvalid hrev hlog huniq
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
    have hnoop : step M p (enc (idleBindingDiskState disk)) ⟨"rebindNoop",
        [boolV req.clientValid, boolV req.targetValid, boolV (decide (req.expectedRemote = disk.remote))]⟩ =
        some (enc { idleBindingDiskState disk with lastAction := 6 }) := by
      rw [step_rebindNoop]; simp [idleBindingDiskState, hcv, htv, hexp, hkd]
    dsimp [settlePendingBinding, log1]; rw [hfind, hchk]; simp [hsame, hnoop]
  · rintro ⟨hne, hcv, htv, hexp, hkd, htk, hss0, hnoBlk, hrm, hlt⟩
    have htk_lt : req.targetKind < 3 := by omega
    have htk_ne : req.targetKind ≠ 0 := by omega
    have hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) =
        some (enc (idleBindingDiskState disk)) := by
      rw [rebindCheckEv, step_rebindCheck]; simp [idleBindingDiskState, hcv, htv, hexp, hkd, hss0, hnoBlk, hrm, hlt]
    let st1 : PB := { idleBindingDiskState disk with phase := 2, pendingKind := req.targetKind, attempt := 1, attemptRev := disk.bindingRev + 1 }
    have hs1 : step M p (enc (idleBindingDiskState disk)) (rebindBeginEv disk req) = some (enc st1) := by
      rw [rebindBeginEv, step_rebindBegin]
      simp [st1, idleBindingDiskState, htk_lt, htk_ne, hcv, htv, hexp, hkd, hss0, hnoBlk, hrm, hlt]
    have hb1 : Bounds p st1 := ⟨hvalid.1, hrev, by dsimp [st1, idleBindingDiskState]; decide, htk_lt,
      by dsimp [st1, idleBindingDiskState]; decide, by dsimp [st1, idleBindingDiskState]; omega,
      by dsimp [st1, idleBindingDiskState]; decide⟩
    let st2 : PB := { st1 with kind := req.targetKind, pendingKind := 0, bindingRev := disk.bindingRev + 1, phase := 3, attempt := 2, lastAction := 7 }
    have hs2 : step M p (enc st1) ⟨"rebindCommit", []⟩ = some (enc st2) := by
      rw [step_rebindCommit p st1 hb1]; simp [st1, st2, idleBindingDiskState, hkd, htk_ne]
    let st3 : PB := { st2 with phase := 0 }
    have hs3 : step M p (enc st2) ⟨"rebindFinish", []⟩ = some (enc st3) := by
      rw [step_rebindFinish]; simp [st2, st3, st1, idleBindingDiskState]
    let disk' : BindingDisk Remote := ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩
    let newRow : BindingAuditWrite ReceiptId AttemptId Payload :=
      ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩
    refine ⟨disk', log1 ++ [.write newRow], ?_, rfl, rfl, rfl, ⟨htk_lt, fun h0 => absurd h0 htk_ne⟩⟩
    dsimp [settlePendingBinding, log1]; rw [hfind, hchk]; simp [hne, hs1, hs2, hs3, disk', newRow]
  · rintro ⟨hne, hnot⟩
    dsimp [settlePendingBinding]; rw [hfind]
    cases hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) with
    | none => rfl
    | some _ =>
      simp only [hne, ↓reduceIte]
      have hbegNone : step M p (enc (idleBindingDiskState disk)) (rebindBeginEv disk req) = none := by
        rw [rebindBeginEv, step_rebindBegin]; simp only [idleBindingDiskState]; apply ite_none; intro hg
        obtain ⟨htk_lt, _, _, _, _, hcv, htv, hem, hkd, htk_ne, hss0, hnoBlk, hrm, hlt⟩ := hg
        exact hnot ⟨hcv, htv, of_decide_eq_true hem, hkd, by omega, hss0, hnoBlk, hrm, hlt⟩
      rw [hbegNone]

def audited : List Lean.Name := [
  ``binding_recovery_converges,
  ``binding_recovery_with_retry_converges,
  ``witness_binding_first_bind_rollback_keeps_unbound,
  ``witness_binding_audit_crash_voids_and_retries,
  ``witness_binding_void_failed_broken_restart_converges,
  ``witness_binding_registry_replaced_replays_no_dup,
  ``witness_binding_noop_at_ceiling_and_real_rebind_refused,
  ``binding_disk_recoverOpen_classifies_exact,
  ``binding_startupVoidLog_sound_and_idempotent,
  ``binding_disk_pending_applied_replays_original_no_dup,
  ``binding_disk_pending_unapplied_voided_and_guarded
]

end KanderFormal.Proofs.ProjectBindingRecovery

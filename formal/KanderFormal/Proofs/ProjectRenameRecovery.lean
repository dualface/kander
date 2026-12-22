import KanderFormal.Proofs.ProjectRename
import KanderFormal.Proofs.AuditLogVoid

namespace KanderFormal.Proofs.ProjectRenameRecovery

open KanderFormal KanderFormal.Machines.ProjectRename KanderFormal.Proofs.ProjectRename
open KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid

abbrev cleanBegin : Event := beginEv true true true false 0 false false false false true

inductive FaithfulRenameEvent (x : PR) : Event → Prop where
  | recoverOpen : FaithfulRenameEvent x ⟨"recoverOpen", []⟩
  | checkApplied : FaithfulRenameEvent x ⟨"checkApplied", [boolV true]⟩
  | renameVoid : FaithfulRenameEvent x ⟨"renameVoid", []⟩
  | renameBegin (hnotApp : x.attempt ≠ 2) : FaithfulRenameEvent x cleanBegin
  | renameCommit : FaithfulRenameEvent x ⟨"renameCommit", []⟩
  | renameFinish : FaithfulRenameEvent x ⟨"renameFinish", []⟩

def stepCommits (e : Event) : Nat :=
  if e.name = "renameCommit" then 1 else 0

inductive FaithfulRenameTrace (p : Params) : PR → PR → Nat → Prop where
  | refl (x : PR) : FaithfulRenameTrace p x x 0
  | cons {x y z : PR} {e : Event} {k : Nat}
      (hstep : step M p (enc x) e = some (enc y))
      (hfaith : FaithfulRenameEvent x e)
      (rest : FaithfulRenameTrace p y z k) :
      FaithfulRenameTrace p x z (stepCommits e + k)

theorem FaithfulRenameTrace.trans {p : Params} {x y z : PR} {k1 k2 : Nat}
    (h1 : FaithfulRenameTrace p x y k1) (h2 : FaithfulRenameTrace p y z k2) :
    FaithfulRenameTrace p x z (k1 + k2) := by
  induction h1 with
  | refl _ => simpa using h2
  | cons hs hf _ ih => simpa [Nat.add_assoc] using FaithfulRenameTrace.cons hs hf (ih h2)

theorem FaithfulRenameTrace.reachable {p : Params} {x y : PR} {k : Nat}
    (hr : Reachable M p (enc x)) (ht : FaithfulRenameTrace p x y k) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ ih => exact ih (.step _ hr hs)

structure RenameRecovered (p : Params) (x y : PR) (commits : Nat) : Prop where
  idle : y.phase = 0
  notBroken : y.broken = false
  registeredKept : y.registered = x.registered
  noOrphanUnapplied : y.attempt ≠ 1
  zeroCommits : commits = 0
  revUnchanged : y.renameRev = x.renameRev
  replacedReplays : x.phase = 2 →
    y.attempt = 2 ∧ step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y)
  auditOrBrokenVoided : (x.phase = 1 ∨ x.broken = true) →
    y.attempt = 3 ∧ ∀ rm, Refuses p y ⟨"checkApplied", [boolV rm]⟩

theorem rename_recovery_converges {p : Params} {x : PR} (hr : Reachable M p (enc x)) :
    ∃ y, FaithfulRenameTrace p x y 0 ∧ RenameRecovered p x y 0 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hsound, hbroken, haudit, hreplaced⟩ := rename_crash_audit_soundness_and_broken_lock hr
  have hvoided : (recovered x).attempt = 3 →
      ∀ rm, Refuses p (recovered x) ⟨"checkApplied", [boolV rm]⟩ := fun h3 _ =>
    refuses_of_none (by rw [step_checkApplied]; simp [h3])
  split_fin hb.2.1 with hph
  · cases hbr : x.broken
    · exact ⟨x, .refl x, ⟨hph, hbr, rfl, hsound hph hbr, rfl, rfl, fun h => by omega,
        fun h => by rcases h with h | h; omega; rw [hbr] at h; cases h⟩⟩
    · obtain ⟨_, _, _, _, _, hrec, h3⟩ := hbroken hbr
      exact ⟨recovered x, .cons hrec .recoverOpen (.refl _),
        ⟨rfl, rfl, rfl, by omega, rfl, rfl, fun h => by omega, fun _ => ⟨h3, hvoided h3⟩⟩⟩
  · obtain ⟨hrec, h3, _, _⟩ := haudit hph
    exact ⟨recovered x, .cons hrec .recoverOpen (.refl _),
      ⟨rfl, rfl, rfl, by omega, rfl, rfl, fun h => by omega, fun _ => ⟨h3, hvoided h3⟩⟩⟩
  · obtain ⟨hrec, h2, _, hca⟩ := hreplaced hph
    exact ⟨recovered x, .cons hrec .recoverOpen (.cons hca .checkApplied (.refl _)),
      ⟨rfl, rfl, rfl, by omega, rfl, rfl, fun _ => ⟨h2, hca⟩,
        fun h => by
          rcases h with h | h
          · omega
          · have := (P.brokenState h).2.1; omega⟩⟩

theorem rename_clean_retry {p : Params} {y : PR} (hr : Reachable M p (enc y))
    (hreg : y.registered = true) (hph : y.phase = 0) (hbr : y.broken = false)
    (hatt : y.attempt ≠ 2) (hroom : y.renameRev < p "maxRev") :
    FaithfulRenameTrace p y ⟨true, y.renameRev + 1, false, 0, 2, y.renameRev + 1⟩ 1 := by
  let z1 : PR := ⟨true, y.renameRev, false, 1, 1, y.renameRev + 1⟩
  let z2 : PR := ⟨true, y.renameRev + 1, false, 2, 2, y.renameRev + 1⟩
  have hs1 : step M p (enc y) cleanBegin = some (enc z1) := by
    rw [cleanBegin, beginEv, step_renameBegin]
    simp [ReadyFor, RealAllowed, anyBlocker, hreg, hph, hbr, hroom, z1]
  have hs2 : step M p (enc z1) ⟨"renameCommit", []⟩ = some (enc z2) := by
    rw [step_renameCommit p z1 (bounds_of_reach (.step _ hr hs1))]; simp [z1, z2]
  have hs3 : step M p (enc z2) ⟨"renameFinish", []⟩ =
      some (enc ⟨true, y.renameRev + 1, false, 0, 2, y.renameRev + 1⟩) := by
    rw [step_renameFinish]; simp [z2]
  exact .cons hs1 (.renameBegin hatt) (.cons hs2 .renameCommit (.cons hs3 .renameFinish (.refl _)))

theorem rename_recovery_with_retry_converges {p : Params} {x : PR}
    (hr : Reachable M p (enc x)) (hcut : x.phase = 1 ∨ x.broken = true)
    (hroom : x.renameRev < p "maxRev") :
    ∃ z, FaithfulRenameTrace p x z 1 ∧ z.renameRev = x.renameRev + 1 ∧
      z.registered = true ∧ z.phase = 0 ∧ z.broken = false ∧ z.attempt = 2 ∧
      step M p (enc z) ⟨"checkApplied", [boolV true]⟩ = some (enc z) := by
  have P := props_of_reach hr
  have hreg : x.registered = true := by
    rcases hcut with h | h
    · exact (P.phaseAudit h).1
    · exact (P.brokenState h).1
  obtain ⟨y, ht1, hrec⟩ := rename_recovery_converges hr
  have hy3 := (hrec.auditOrBrokenVoided hcut).1
  have hyrev := hrec.revUnchanged
  have ht2 := rename_clean_retry (ht1.reachable hr) (hrec.registeredKept.trans hreg)
    hrec.idle hrec.notBroken (by omega) (by omega)
  exact ⟨_, by simpa using ht1.trans ht2, by simp [hyrev], rfl, rfl, rfl, rfl,
    by rw [step_checkApplied]; simp⟩

private theorem init_reach (p : Params) : Reachable M p (enc ⟨false, 0, false, 0, 0, 0⟩) :=
  Reachable.init

private theorem reach_idle (p : Params) : Reachable M p (enc ⟨true, 0, false, 0, 0, 0⟩) :=
  .step ⟨"registerInit", []⟩ (init_reach p) (by rw [step_registerInit]; simp)

private theorem reach_audit {p : Params} (hmax : 1 ≤ p "maxRev") :
    Reachable M p (enc ⟨true, 0, false, 1, 1, 1⟩) :=
  .step cleanBegin (reach_idle p) (by
    rw [cleanBegin, beginEv, step_renameBegin]; simp [ReadyFor, RealAllowed, anyBlocker]; omega)

private theorem reach_replaced {p : Params} (hmax : 1 ≤ p "maxRev") :
    Reachable M p (enc ⟨true, 1, false, 2, 2, 1⟩) :=
  .step ⟨"renameCommit", []⟩ (reach_audit hmax) (by
    rw [step_renameCommit p _ (bounds_of_reach (reach_audit hmax))]; simp)

private theorem reach_broken {p : Params} (hmax : 1 ≤ p "maxRev") :
    Reachable M p (enc ⟨true, 0, true, 0, 1, 1⟩) :=
  .step ⟨"renameVoidFailed", []⟩ (reach_audit hmax) (by rw [step_renameVoidFailed]; simp)

theorem witness_rename_audit_crash_voids_and_retries {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut z,
      Reachable M p (enc x_cut) ∧ x_cut.phase = 1 ∧
      FaithfulRenameTrace p x_cut z 1 ∧ z.renameRev = 1 ∧ z.phase = 0 ∧ z.attempt = 2 := by
  obtain ⟨z, ht, hrev, _, hph, _, ha, _⟩ :=
    rename_recovery_with_retry_converges (reach_audit hmax) (.inl rfl) (by dsimp; omega)
  exact ⟨_, z, reach_audit hmax, rfl, ht, hrev, hph, ha⟩

theorem witness_rename_void_failed_broken_restart_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_broken z,
      Reachable M p (enc x_broken) ∧ x_broken.broken = true ∧
      (∀ cv nv em nc ss hc hi hso hsch rm,
        Refuses p x_broken (beginEv cv nv em nc ss hc hi hso hsch rm)) ∧
      FaithfulRenameTrace p x_broken z 1 ∧ z.renameRev = 1 ∧ z.broken = false ∧ z.attempt = 2 := by
  obtain ⟨z, ht, hrev, _, _, hbr, ha, _⟩ :=
    rename_recovery_with_retry_converges (reach_broken hmax) (.inr rfl) (by dsimp; omega)
  exact ⟨_, z, reach_broken hmax, rfl,
    ((rename_crash_audit_soundness_and_broken_lock (reach_broken hmax)).2.1 rfl).2.1,
    ht, hrev, hbr, ha⟩

theorem witness_rename_registry_replaced_replays_no_dup {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut y,
      Reachable M p (enc x_cut) ∧ x_cut.phase = 2 ∧ x_cut.renameRev = 1 ∧
      FaithfulRenameTrace p x_cut y 0 ∧ y.renameRev = 1 ∧ y.phase = 0 ∧ y.attempt = 2 ∧
      step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y) := by
  obtain ⟨y, ht, hrec⟩ := rename_recovery_converges (reach_replaced hmax)
  obtain ⟨ha2, hca⟩ := hrec.replacedReplays rfl
  exact ⟨_, y, reach_replaced hmax, rfl, rfl, ht, hrec.revUnchanged, hrec.idle, ha2, hca⟩

theorem witness_rename_noop_at_ceiling_and_real_rename_refused :
    let p : Params := fun _ => 1
    ∃ x_ceil,
      Reachable M p (enc x_ceil) ∧ x_ceil.renameRev = p "maxRev" ∧
      step M p (enc x_ceil) (noopEv true true true) = some (enc x_ceil) ∧
      step M p (enc x_ceil) (checkEv true true true true true 2 true true true true false) =
        some (enc x_ceil) ∧
      Refuses p x_ceil (checkEv true true true false false 0 false false false false true) ∧
      Refuses p x_ceil cleanBegin := by
  intro p
  have hr : Reachable M p (enc ⟨true, 1, false, 0, 2, 1⟩) :=
    .step ⟨"renameFinish", []⟩ (reach_replaced (p := p) (Nat.le_refl 1))
      (by rw [step_renameFinish]; simp)
  obtain ⟨_, hreal, hnoop⟩ := rename_enforces_cas_uniqueness_blockers_and_fail_closed p
    ⟨true, 1, false, 0, 2, 1⟩
  have hat : p "maxRev" ≤ 1 := Nat.le_refl 1
  exact ⟨_, hr, rfl, (hnoop rfl rfl rfl).2, (hnoop rfl rfl rfl).1 true 2 true true true true false (by decide),
    (hreal true true true false 0 false false false false true (by simp [hat])).1,
    (hreal true true true false 0 false false false false true (by simp [hat])).2⟩

structure RenameDisk (Name : Type) where
  name : Name
  renameRev : Nat
  deriving DecidableEq, Repr

structure RenameAuditWrite (ReceiptId AttemptId Payload : Type) where
  attemptId : AttemptId
  rev : Nat
  receipt : ReceiptId
  payload : Payload
  deriving DecidableEq, Repr

inductive RenameAuditLine (ReceiptId AttemptId Payload : Type) where
  | write (w : RenameAuditWrite ReceiptId AttemptId Payload)
  | void (attemptId : AttemptId)
  deriving DecidableEq, Repr

private abbrev renameAuditOps {ReceiptId AttemptId Payload : Type} :
    AuditLineOps (RenameAuditLine ReceiptId AttemptId Payload)
      (RenameAuditWrite ReceiptId AttemptId Payload) AttemptId where
  mkWrite := .write
  mkVoid := .void
  asWrite := fun | .write w => some w | .void _ => none
  asVoid := fun | .void a => some a | .write _ => none
  attemptId := RenameAuditWrite.attemptId
  asWrite_mkWrite := fun _ => rfl
  asWrite_mkVoid := fun _ => rfl
  asVoid_mkWrite := fun _ => rfl
  asVoid_mkVoid := fun _ => rfl
  line_cases := fun | .write w => .inl ⟨w, rfl⟩ | .void a => .inr ⟨a, rfl⟩

abbrev renameAppliedTo {Name ReceiptId AttemptId Payload : Type}
    (disk : RenameDisk Name) (w : RenameAuditWrite ReceiptId AttemptId Payload) : Prop :=
  0 < w.rev ∧ w.rev ≤ disk.renameRev

def voidedRenameAttempts {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) (aid : AttemptId) : Bool :=
  isVoided renameAuditOps log aid

def renameWrites {ReceiptId AttemptId Payload : Type}
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) :
    List (RenameAuditWrite ReceiptId AttemptId Payload) :=
  filterWrites renameAuditOps log fun _ => true

def liveAppliedRenames {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (disk : RenameDisk Name) (log : List (RenameAuditLine ReceiptId AttemptId Payload)) :
    List (RenameAuditWrite ReceiptId AttemptId Payload) :=
  filterWrites renameAuditOps log fun w =>
    !voidedRenameAttempts log w.attemptId && decide (renameAppliedTo disk w)

structure RenameRecordsValid {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) : Prop where
  diskBounded : disk.renameRev ≤ p "maxRev"
  logBounded : ∀ w ∈ renameWrites log, w.rev ≤ p "maxRev"
  attemptsUnique : (writeAttemptIds renameAuditOps log).Nodup
  receiptsUnique : ((liveAppliedRenames disk log).map RenameAuditWrite.receipt).Nodup
  revisionsUnique : ((liveAppliedRenames disk log).map RenameAuditWrite.rev).Nodup

instance {Name ReceiptId AttemptId Payload : Type} [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) :
    Decidable (RenameRecordsValid p disk log) :=
  decidable_of_iff
    (disk.renameRev ≤ p "maxRev" ∧ (∀ w ∈ renameWrites log, w.rev ≤ p "maxRev") ∧
      (writeAttemptIds renameAuditOps log).Nodup ∧
      ((liveAppliedRenames disk log).map RenameAuditWrite.receipt).Nodup ∧
      ((liveAppliedRenames disk log).map RenameAuditWrite.rev).Nodup)
    ⟨fun ⟨h1, h2, h3, h4, h5⟩ => ⟨h1, h2, h3, h4, h5⟩, fun ⟨h1, h2, h3, h4, h5⟩ => ⟨h1, h2, h3, h4, h5⟩⟩

theorem mem_renameWrites {ReceiptId AttemptId Payload : Type}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload} :
    w ∈ renameWrites log ↔ .write w ∈ log := by
  unfold renameWrites
  rw [filterWrites_mem_iff]
  simp

theorem mem_liveAppliedRenames {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {disk : RenameDisk Name} {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload} :
    w ∈ liveAppliedRenames disk log ↔
      .write w ∈ log ∧ voidedRenameAttempts log w.attemptId = false ∧ renameAppliedTo disk w := by
  unfold liveAppliedRenames
  rw [filterWrites_mem_iff]
  simp

private theorem eq_of_nodup_map {α β : Type} {f : α → β} {xs : List α} (hd : (xs.map f).Nodup)
    {a b : α} (ha : a ∈ xs) (hb : b ∈ xs) (h : f a = f b) : a = b := by
  induction xs with
  | nil => cases ha
  | cons x xs ih =>
    simp only [List.map_cons, List.nodup_cons] at hd
    rcases List.mem_cons.mp ha with ha' | ha' <;> rcases List.mem_cons.mp hb with hb' | hb'
    · exact ha'.trans hb'.symm
    · exact absurd (List.mem_map.mpr ⟨b, hb', by rw [← h, ha']⟩) hd.1
    · exact absurd (List.mem_map.mpr ⟨a, ha', by rw [h, hb']⟩) hd.1
    · exact ih hd.2 ha' hb'

private theorem filterMap_congr_mem {α β : Type} {f g : α → Option β} {xs : List α}
    (h : ∀ a ∈ xs, f a = g a) : xs.filterMap f = xs.filterMap g := by
  induction xs with
  | nil => rfl
  | cons x xs ih =>
    simp only [List.filterMap_cons, h x (.head _), ih fun a ha => h a (.tail _ ha)]

def FreshRenameAttempt {ReceiptId AttemptId Payload : Type}
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) (aid : AttemptId) : Prop :=
  .void aid ∉ log ∧ ∀ w, .write w ∈ log → w.attemptId ≠ aid

def idleRenameDiskState {Name : Type} (disk : RenameDisk Name) : PR :=
  ⟨true, disk.renameRev, false, 0, if disk.renameRev = 0 then 0 else 2, disk.renameRev⟩

theorem idleRenameDiskState_reachable {Name : Type} {p : Params} (disk : RenameDisk Name)
    (hrev : disk.renameRev ≤ p "maxRev") : Reachable M p (enc (idleRenameDiskState disk)) := by
  exact idle_at_revision_reachable disk.renameRev hrev

def reconstructRenameAuditState {Name ReceiptId AttemptId Payload : Type}
    (disk : RenameDisk Name) (w : RenameAuditWrite ReceiptId AttemptId Payload) : PR :=
  ⟨true, disk.renameRev, false, 0, 1, w.rev⟩

def decideRenameAuditVoidKernel {Name ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : RenameDisk Name)
    (w : RenameAuditWrite ReceiptId AttemptId Payload) : Bool :=
  let st := reconstructRenameAuditState disk w
  match step M p (enc st) ⟨"recoverOpen", []⟩ with
  | some s' => decide (s' = enc { st with attempt := 3 })
  | none => false

def startupVoidRenameLog {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) :
    List (RenameAuditLine ReceiptId AttemptId Payload) :=
  startupVoidLog renameAuditOps (decideRenameAuditVoidKernel p disk) log

def settleRenameLog {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) :
    Option (List (RenameAuditLine ReceiptId AttemptId Payload)) :=
  if RenameRecordsValid p disk log then some (startupVoidRenameLog p disk log) else none

def reconstructRenameAppliedState {Name ReceiptId AttemptId Payload : Type}
    (disk : RenameDisk Name) (w : RenameAuditWrite ReceiptId AttemptId Payload)
    (voided : Bool) : PR :=
  ⟨true, disk.renameRev, false, 0,
    if voided then 3 else if decide (renameAppliedTo disk w) then 2 else 1, w.rev⟩

def decideRenameAppliedKernel {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId]
    (p : Params) (disk : RenameDisk Name)
    (w : RenameAuditWrite ReceiptId AttemptId Payload) (voided : Bool) (reqReceipt : ReceiptId) : Bool :=
  let st := reconstructRenameAppliedState disk w voided
  (step M p (enc st) ⟨"checkApplied", [boolV (decide (w.receipt = reqReceipt))]⟩).isSome

def findRenameApplied {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) (reqReceipt : ReceiptId) : Option Payload :=
  log.findSome? fun
    | .void _ => none
    | .write w =>
        if decideRenameAppliedKernel p disk w (voidedRenameAttempts log w.attemptId) reqReceipt then
          some w.payload
        else none

structure PendingRenameReq (Name ReceiptId AttemptId Payload : Type) where
  receipt : ReceiptId
  expectedName : Name
  newName : Name
  clientValid : Bool
  nameValid : Bool
  nameConflict : Bool
  scanStatus : Nat
  hasCards : Bool
  hasIntegrations : Bool
  hasStartOrders : Bool
  hasSchedules : Bool
  room : Bool
  newAttemptId : AttemptId
  newPayload : Payload
  noopPayload : Payload

inductive RenameSettleResult (Payload : Type) where
  | replayed (payload : Payload)
  | noop (payload : Payload)
  | committed (payload : Payload)
  | refused
  | corruptRecords
  deriving DecidableEq, Repr

def renameRequestValid {Name ReceiptId AttemptId Payload : Type}
    (disk : RenameDisk Name) (req : PendingRenameReq Name ReceiptId AttemptId Payload) : Prop :=
  req.clientValid = true ∧ req.nameValid = true ∧ req.expectedName = disk.name

def realRenameAllowed {Name ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : RenameDisk Name)
    (req : PendingRenameReq Name ReceiptId AttemptId Payload) : Prop :=
  renameRequestValid disk req ∧ req.nameConflict = false ∧ req.scanStatus = 0 ∧
    req.hasCards = false ∧ req.hasIntegrations = false ∧ req.hasStartOrders = false ∧
    req.hasSchedules = false ∧ req.room = true ∧ disk.renameRev < p "maxRev"

def renameCheckFor {Name ReceiptId AttemptId Payload : Type} [DecidableEq Name]
    (disk : RenameDisk Name) (req : PendingRenameReq Name ReceiptId AttemptId Payload) : Event :=
  checkEv req.clientValid req.nameValid (decide (req.expectedName = disk.name))
    (decide (req.newName = disk.name)) req.nameConflict req.scanStatus
    req.hasCards req.hasIntegrations req.hasStartOrders req.hasSchedules req.room

def renameBeginFor {Name ReceiptId AttemptId Payload : Type} [DecidableEq Name]
    (disk : RenameDisk Name) (req : PendingRenameReq Name ReceiptId AttemptId Payload) : Event :=
  beginEv req.clientValid req.nameValid (decide (req.expectedName = disk.name))
    req.nameConflict req.scanStatus
    req.hasCards req.hasIntegrations req.hasStartOrders req.hasSchedules req.room

def renameNoopFor {Name ReceiptId AttemptId Payload : Type} [DecidableEq Name]
    (disk : RenameDisk Name) (req : PendingRenameReq Name ReceiptId AttemptId Payload) : Event :=
  noopEv req.clientValid req.nameValid (decide (req.expectedName = disk.name))

def settlePendingRename {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload))
    (req : PendingRenameReq Name ReceiptId AttemptId Payload) :
    RenameSettleResult Payload × RenameDisk Name ×
      List (RenameAuditLine ReceiptId AttemptId Payload) × Nat :=
  match settleRenameLog p disk log with
  | none => (.corruptRecords, disk, log, 0)
  | some log1 =>
    match findRenameApplied p disk log1 req.receipt with
    | some orig => (.replayed orig, disk, log1, 0)
    | none =>
        let s0 := enc (idleRenameDiskState disk)
        match step M p s0 (renameCheckFor disk req) with
        | none => (.refused, disk, log1, 0)
        | some _ =>
            if req.newName = disk.name then
              match step M p s0 (renameNoopFor disk req) with
              | some _ => (.noop req.noopPayload, disk, log1, 0)
              | none => (.refused, disk, log1, 0)
            else
              match step M p s0 (renameBeginFor disk req) with
              | none => (.refused, disk, log1, 0)
              | some s1 =>
                  match step M p s1 ⟨"renameCommit", []⟩ with
                  | none => (.refused, disk, log1, 0)
                  | some s2 =>
                      match step M p s2 ⟨"renameFinish", []⟩ with
                      | none => (.refused, disk, log1, 0)
                      | some _ =>
                          (.committed req.newPayload, ⟨req.newName, disk.renameRev + 1⟩,
                            log1 ++ [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩], 1)

theorem rename_disk_recoverOpen_classifies_exact {Name ReceiptId AttemptId Payload : Type}
    {p : Params} {disk : RenameDisk Name}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (hrev : disk.renameRev ≤ p "maxRev") (hw : w.rev ≤ p "maxRev") :
    let st := reconstructRenameAuditState disk w
    ∃ y, step M p (enc st) ⟨"recoverOpen", []⟩ = some (enc y) ∧
      y.registered = true ∧ y.renameRev = disk.renameRev ∧ y.broken = false ∧ y.phase = 0 ∧
      (y.attempt = 2 ↔ renameAppliedTo disk w) ∧
      (y.attempt = 3 ↔ ¬ renameAppliedTo disk w) ∧
      (decideRenameAuditVoidKernel p disk w = true ↔ ¬ renameAppliedTo disk w) := by
  dsimp only
  let st := reconstructRenameAuditState disk w
  have hb : Bounds p st := ⟨hrev, by dsimp [st, reconstructRenameAuditState]; decide,
    by dsimp [st, reconstructRenameAuditState]; decide, hw⟩
  have hstep : step M p (enc st) ⟨"recoverOpen", []⟩ = some (enc (recovered st)) := by
    rw [step_recoverOpen p st hb]; simp [st, reconstructRenameAuditState]
  have ha_app : (recovered st).attempt = 2 ↔ renameAppliedTo disk w := by
    dsimp [recovered, recoverAttempt, st, reconstructRenameAuditState, renameAppliedTo]
    by_cases h : 0 < w.rev ∧ w.rev ≤ disk.renameRev <;> simp [h]
  have ha_void : (recovered st).attempt = 3 ↔ ¬ renameAppliedTo disk w := by
    dsimp [recovered, recoverAttempt, st, reconstructRenameAuditState, renameAppliedTo]
    by_cases h : 0 < w.rev ∧ w.rev ≤ disk.renameRev <;> simp [h]
  have hdec : decideRenameAuditVoidKernel p disk w = true ↔ ¬ renameAppliedTo disk w := by
    dsimp only [decideRenameAuditVoidKernel]; rw [hstep]
    constructor
    · intro hd
      exact ha_void.mp (by simpa using congrArg PR.attempt (enc_inj (of_decide_eq_true hd)))
    · intro hna
      have h3 : recoverAttempt st = 3 := ha_void.mpr hna
      exact decide_eq_true (by simp only [recovered, h3]; rfl)
  exact ⟨recovered st, hstep, rfl, rfl, rfl, rfl, ha_app, ha_void, hdec⟩

private theorem startupVoid_sound {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (valid : RenameRecordsValid p disk log) :
    let log' := startupVoidRenameLog p disk log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ renameAppliedTo disk w → voidedRenameAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → renameAppliedTo disk w →
      voidedRenameAttempts log' w.attemptId = voidedRenameAttempts log w.attemptId) ∧
    startupVoidRenameLog p disk log' = log' :=
  startupVoidLog_sound_and_idempotent renameAuditOps
    (decideRenameAuditVoidKernel p disk) (renameAppliedTo disk) log
    (fun _ _ h1 h2 h => unique_write_of_nodup renameAuditOps valid.attemptsUnique h1 h2 h)
    (fun w hw => by
      obtain ⟨_, _, _, _, _, _, _, _, hdec⟩ := rename_disk_recoverOpen_classifies_exact
        valid.diskBounded (valid.logBounded w (mem_renameWrites.mpr hw))
      exact hdec)

private theorem liveApplied_settled {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (valid : RenameRecordsValid p disk log) :
    liveAppliedRenames disk (startupVoidRenameLog p disk log) = liveAppliedRenames disk log := by
  obtain ⟨⟨vs, hvs, hvoid⟩, _, _, happ, _⟩ := startupVoid_sound valid
  have hnil : ∀ pred, filterWrites renameAuditOps vs pred = [] := fun pred =>
    filterWrites_eq_nil renameAuditOps fun w hw => by
      obtain ⟨_, h⟩ := hvoid _ hw; cases h
  have hsplit : ∀ pred, filterWrites renameAuditOps (log ++ vs) pred =
      filterWrites renameAuditOps log pred := fun pred => by
    have := hnil pred
    unfold filterWrites at this ⊢
    rw [List.filterMap_append, this, List.append_nil]
  unfold liveAppliedRenames
  rw [hvs, hsplit, ← hvs]
  apply filterMap_congr_mem
  intro line hline
  cases line with
  | void _ => rfl
  | write w =>
    by_cases h : renameAppliedTo disk w
    · simp [happ w hline h]
    · simp [h]

theorem rename_startupVoidLog_sound_and_idempotent {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (valid : RenameRecordsValid p disk log) :
    let log' := startupVoidRenameLog p disk log
    settleRenameLog p disk log = some log' ∧
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ renameAppliedTo disk w → voidedRenameAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → renameAppliedTo disk w →
      voidedRenameAttempts log' w.attemptId = voidedRenameAttempts log w.attemptId) ∧
    RenameRecordsValid p disk log' ∧ settleRenameLog p disk log' = some log' := by
  dsimp only
  obtain ⟨⟨vs, hvs, hvoid⟩, hmem, hun, happ, hidem⟩ := startupVoid_sound valid
  have valid' : RenameRecordsValid p disk (startupVoidRenameLog p disk log) := {
    diskBounded := valid.diskBounded
    logBounded := fun w hw => valid.logBounded w (mem_renameWrites.mpr ((hmem w).mp (mem_renameWrites.mp hw)))
    attemptsUnique := by
      rw [hvs]; exact nodup_append_voids renameAuditOps valid.attemptsUnique hvoid
    receiptsUnique := by rw [liveApplied_settled valid]; exact valid.receiptsUnique
    revisionsUnique := by rw [liveApplied_settled valid]; exact valid.revisionsUnique }
  exact ⟨ite_eq_left valid, ⟨vs, hvs, hvoid⟩, hmem, hun, happ, valid',
    (ite_eq_left valid').trans (congrArg some hidem)⟩

theorem rename_single_pending_write_settled {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name} {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (hdisk : disk.renameRev ≤ p "maxRev") (hw : w.rev ≤ p "maxRev") (pending : disk.renameRev < w.rev) :
    RenameRecordsValid p disk [.write w] ∧
      settleRenameLog p disk [.write w] = some [.write w, .void w.attemptId] := by
  have hna : ¬ renameAppliedTo disk w := fun h => absurd h.2 (Nat.not_le.mpr pending)
  have hlive : liveAppliedRenames disk [RenameAuditLine.write w] = [] := by
    have : decide (renameAppliedTo disk w) = false := decide_eq_false hna
    simp only [liveAppliedRenames, filterWrites, List.filterMap_cons, this, Bool.and_false]
    rfl
  have valid : RenameRecordsValid p disk [RenameAuditLine.write w] := {
    diskBounded := hdisk
    logBounded := by
      intro w' h
      have : w' = w := by simpa using mem_renameWrites.mp h
      subst this; exact hw
    attemptsUnique := by simp [writeAttemptIds]
    receiptsUnique := by rw [hlive]; exact List.nodup_nil
    revisionsUnique := by rw [hlive]; exact List.nodup_nil }
  have hk : decideRenameAuditVoidKernel p disk w = true := by
    obtain ⟨_, _, _, _, _, _, _, _, hdec⟩ := rename_disk_recoverOpen_classifies_exact hdisk hw
    exact hdec.mpr hna
  refine ⟨valid, (rename_startupVoidLog_sound_and_idempotent valid).1.trans ?_⟩
  simp [startupVoidRenameLog, startupVoidLog, newVoidLines, isVoided, hk]

theorem rename_crash_after_audit_append_keeps_records_valid {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (valid : RenameRecordsValid p disk log) (hfresh : FreshRenameAttempt log w.attemptId)
    (hrev : w.rev = disk.renameRev + 1) (hroom : disk.renameRev < p "maxRev") :
    RenameRecordsValid p disk (log ++ [.write w]) ∧
      ∃ log', settleRenameLog p disk (log ++ [.write w]) = some log' ∧
        voidedRenameAttempts log' w.attemptId = true := by
  have hna : ¬ renameAppliedTo disk w := fun h => by have := h.2; omega
  have hlive : liveAppliedRenames disk (log ++ [.write w]) = liveAppliedRenames disk log := by
    have hsame : ∀ aid, voidedRenameAttempts (log ++ [RenameAuditLine.write w]) aid =
        voidedRenameAttempts log aid := by
      intro aid; simp [voidedRenameAttempts, isVoided]
    have hd : decide (renameAppliedTo disk w) = false := decide_eq_false hna
    simp only [liveAppliedRenames, filterWrites, List.filterMap_append, hsame, List.filterMap_cons, hd,
      Bool.and_false]
    exact List.append_nil _
  have valid' : RenameRecordsValid p disk (log ++ [.write w]) := {
    diskBounded := valid.diskBounded
    logBounded := by
      intro w' h
      rcases List.mem_append.mp (mem_renameWrites.mp h) with h | h
      · exact valid.logBounded w' (mem_renameWrites.mpr h)
      · have : w' = w := by simpa using h
        subst this; omega
    attemptsUnique := by
      have hids : writeAttemptIds renameAuditOps (log ++ [RenameAuditLine.write w]) =
          writeAttemptIds renameAuditOps log ++ [w.attemptId] := by simp [writeAttemptIds]
      rw [hids, List.nodup_append]
      refine ⟨valid.attemptsUnique, by simp, ?_⟩
      intro a ha b hb heq
      rw [writeAttemptIds, List.mem_filterMap] at ha
      obtain ⟨line, hline, hid⟩ := ha
      cases line with
      | void _ => simp at hid
      | write w' => exact hfresh.2 w' hline (by simp at hid hb; rw [hid, heq, hb])
    receiptsUnique := by rw [hlive]; exact valid.receiptsUnique
    revisionsUnique := by rw [hlive]; exact valid.revisionsUnique }
  obtain ⟨settled, _, _, hun, _, _, _⟩ := rename_startupVoidLog_sound_and_idempotent valid'
  exact ⟨valid', _, settled, hun w (by simp) hna⟩

theorem rename_invalid_records_refused {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)} :
    (settleRenameLog p disk log = none ↔ ¬ RenameRecordsValid p disk log) ∧
    (¬ RenameRecordsValid p disk log →
      ∀ req : PendingRenameReq Name ReceiptId AttemptId Payload,
        settlePendingRename p disk log req = (.corruptRecords, disk, log, 0)) := by
  have hnone : settleRenameLog p disk log = none ↔ ¬ RenameRecordsValid p disk log := by
    unfold settleRenameLog; split <;> simp_all
  exact ⟨hnone, fun h req => by unfold settlePendingRename; rw [hnone.mpr h]⟩

theorem witness_rename_ambiguous_logs_refused :
    let p : Params := fun _ => 2
    let sameAttempt : List (RenameAuditLine Nat Nat Nat) := [.write ⟨7, 1, 10, 100⟩, .write ⟨7, 2, 11, 200⟩]
    let sameReceipt : List (RenameAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩, .write ⟨2, 2, 9, 200⟩]
    let sameRevision : List (RenameAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩, .write ⟨2, 1, 8, 200⟩]
    let beyondCeiling : List (RenameAuditLine Nat Nat Nat) := [.write ⟨1, 3, 9, 100⟩]
    let disk1 : RenameDisk Nat := ⟨0, 1⟩
    let disk2 : RenameDisk Nat := ⟨0, 2⟩
    (startupVoidRenameLog p disk1 sameAttempt = sameAttempt ++ [.void 7] ∧
      findRenameApplied p disk1 (startupVoidRenameLog p disk1 sameAttempt) 10 = none ∧
      findRenameApplied p disk2 sameReceipt 9 = some 100) ∧
    (settleRenameLog p disk1 sameAttempt = none ∧ settleRenameLog p disk2 sameReceipt = none ∧
      settleRenameLog p disk1 sameRevision = none ∧ settleRenameLog p disk1 beyondCeiling = none) ∧
    ∀ req : PendingRenameReq Nat Nat Nat Nat,
      settlePendingRename p disk1 sameAttempt req = (.corruptRecords, disk1, sameAttempt, 0) ∧
      settlePendingRename p disk2 sameReceipt req = (.corruptRecords, disk2, sameReceipt, 0) := by
  intro p sameAttempt sameReceipt sameRevision beyondCeiling disk1 disk2
  have h1 : settleRenameLog p disk1 sameAttempt = none := by decide
  have h2 : settleRenameLog p disk2 sameReceipt = none := by decide
  exact ⟨by decide, ⟨h1, h2, by decide, by decide⟩, fun req =>
    ⟨rename_invalid_records_refused.2 (rename_invalid_records_refused (Name := Nat).1.mp h1) req,
      rename_invalid_records_refused.2 (rename_invalid_records_refused (Name := Nat).1.mp h2) req⟩⟩

private theorem decideRenameAppliedKernel_iff {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId]
    (p : Params) (disk : RenameDisk Name)
    (w : RenameAuditWrite ReceiptId AttemptId Payload) (voided : Bool) (reqReceipt : ReceiptId) :
    decideRenameAppliedKernel p disk w voided reqReceipt = true ↔
      voided = false ∧ renameAppliedTo disk w ∧ w.receipt = reqReceipt := by
  dsimp only [decideRenameAppliedKernel, reconstructRenameAppliedState]
  rw [step_checkApplied]
  cases voided
  · by_cases happ : renameAppliedTo disk w
    · have hpos : 0 < disk.renameRev := by have := happ.1; have := happ.2; omega
      by_cases hr : w.receipt = reqReceipt <;> simp [renameAppliedTo, happ.1, happ.2, hpos, hr]
    · simp [happ]
  · simp

theorem rename_disk_pending_applied_replays_original_no_dup
    {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {req : PendingRenameReq Name ReceiptId AttemptId Payload}
    {w0 : RenameAuditWrite ReceiptId AttemptId Payload}
    (valid : RenameRecordsValid p disk log)
    (hw0_mem : .write w0 ∈ log) (hw0_nv : voidedRenameAttempts log w0.attemptId = false)
    (hw0_app : renameAppliedTo disk w0) (hw0_rec : w0.receipt = req.receipt) :
    let log1 := startupVoidRenameLog p disk log
    findRenameApplied p disk log1 req.receipt = some w0.payload ∧
    settlePendingRename p disk log req = (.replayed w0.payload, disk, log1, 0) := by
  obtain ⟨hsettle, _, hmem_w, _, happ_pres, _, _⟩ := rename_startupVoidLog_sound_and_idempotent valid
  dsimp only
  let log1 := startupVoidRenameLog p disk log
  have hfind : findRenameApplied p disk log1 req.receipt = some w0.payload := by
    dsimp [findRenameApplied]
    apply findSome_eq_some_of_unique
    · refine ⟨.write w0, (hmem_w w0).mpr hw0_mem, ?_⟩
      have hnv1 : voidedRenameAttempts log1 w0.attemptId = false := by
        rw [happ_pres w0 hw0_mem hw0_app, hw0_nv]
      have hok := (decideRenameAppliedKernel_iff p disk w0 _ req.receipt).mpr ⟨hnv1, hw0_app, hw0_rec⟩
      simp [hok]
    · intro line hline b hb
      cases line with
      | void _ => simp at hb
      | write w =>
        cases hok : decideRenameAppliedKernel p disk w (voidedRenameAttempts log1 w.attemptId) req.receipt
        · simp [hok] at hb
        · simp [hok] at hb
          obtain ⟨hnv1, happ, hrec⟩ := (decideRenameAppliedKernel_iff p disk w _ req.receipt).mp hok
          have hw_mem := (hmem_w w).mp hline
          have hnv0 : voidedRenameAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_mem happ]; exact hnv1
          have heq : w = w0 := eq_of_nodup_map valid.receiptsUnique
            (mem_liveAppliedRenames.mpr ⟨hw_mem, hnv0, happ⟩)
            (mem_liveAppliedRenames.mpr ⟨hw0_mem, hw0_nv, hw0_app⟩) (hrec.trans hw0_rec.symm)
          subst heq; exact hb.symm
  exact ⟨hfind, by unfold settlePendingRename; rw [hsettle]; dsimp only; rw [hfind]⟩

theorem rename_disk_pending_unapplied_voided_and_guarded
    {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {req : PendingRenameReq Name ReceiptId AttemptId Payload}
    (valid : RenameRecordsValid p disk log)
    (hnoapp : ∀ w, .write w ∈ log → voidedRenameAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ renameAppliedTo disk w) :
    let log1 := startupVoidRenameLog p disk log
    (∀ w, .write w ∈ log → ¬ renameAppliedTo disk w → voidedRenameAttempts log1 w.attemptId = true) ∧
    findRenameApplied p disk log1 req.receipt = none ∧
    ((req.newName = disk.name ∧ req.scanStatus < 3 ∧ renameRequestValid disk req) →
      settlePendingRename p disk log req = (.noop req.noopPayload, disk, log1, 0)) ∧
    ((req.newName ≠ disk.name ∧ realRenameAllowed p disk req) →
      settlePendingRename p disk log req =
        (.committed req.newPayload, ⟨req.newName, disk.renameRev + 1⟩,
          log1 ++ [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩], 1)) ∧
    ((¬ renameRequestValid disk req ∨ (req.newName ≠ disk.name ∧ ¬ realRenameAllowed p disk req)) →
      settlePendingRename p disk log req = (.refused, disk, log1, 0)) := by
  obtain ⟨hsettle, _, hmem_w, hunapp, happ_pres, _, _⟩ := rename_startupVoidLog_sound_and_idempotent valid
  dsimp only
  let log1 := startupVoidRenameLog p disk log
  have hfind : findRenameApplied p disk log1 req.receipt = none := by
    dsimp [findRenameApplied]
    apply findSome_none_of_forall
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw_mem := (hmem_w w).mp hline
      cases h : decideRenameAppliedKernel p disk w (voidedRenameAttempts log1 w.attemptId) req.receipt
      · simp [h]
      · obtain ⟨hnv1, happ, hrec⟩ := (decideRenameAppliedKernel_iff p disk w _ req.receipt).mp h
        exact absurd happ (hnoapp w hw_mem (by rw [← happ_pres w hw_mem happ]; exact hnv1) hrec)
  have hidle : (idleRenameDiskState disk).registered = true ∧ (idleRenameDiskState disk).phase = 0 ∧
      (idleRenameDiskState disk).broken = false := ⟨rfl, rfl, rfl⟩
  refine ⟨hunapp, hfind, ?_, ?_, ?_⟩
  · rintro ⟨hsame, hss, hcv, hnv, hexp⟩
    have hready : ReadyFor (idleRenameDiskState disk) req.clientValid req.nameValid
        (decide (req.expectedName = disk.name)) :=
      ⟨rfl, rfl, rfl, hcv, hnv, decide_eq_true hexp⟩
    have hchk : step M p (enc (idleRenameDiskState disk)) (renameCheckFor disk req) =
        some (enc (idleRenameDiskState disk)) := by
      rw [renameCheckFor, checkEv, step_renameCheck, ite_eq_left ⟨hss, hready, .inl (decide_eq_true hsame)⟩]
    have hnoop : step M p (enc (idleRenameDiskState disk)) (renameNoopFor disk req) =
        some (enc (idleRenameDiskState disk)) := by
      rw [renameNoopFor, noopEv, step_renameNoop, ite_eq_left hready]
    unfold settlePendingRename; rw [hsettle]; dsimp only; rw [hfind]; dsimp only; rw [hchk]; dsimp only
    rw [ite_eq_left hsame, hnoop]
  · rintro ⟨hne, ⟨hcv, hnv, hexp⟩, hnc, hss0, h1, h2, h3, h4, hrm, hlt⟩
    have hready : ReadyFor (idleRenameDiskState disk) req.clientValid req.nameValid
        (decide (req.expectedName = disk.name)) :=
      ⟨rfl, rfl, rfl, hcv, hnv, decide_eq_true hexp⟩
    have hreal : RealAllowed p (idleRenameDiskState disk) req.nameConflict req.scanStatus
        req.hasCards req.hasIntegrations req.hasStartOrders req.hasSchedules req.room :=
      ⟨hnc, hss0, by simp [anyBlocker, h1, h2, h3, h4], hrm, hlt⟩
    have hss : req.scanStatus < 3 := by omega
    let st1 : PR := ⟨true, disk.renameRev, false, 1, 1, disk.renameRev + 1⟩
    let st2 : PR := ⟨true, disk.renameRev + 1, false, 2, 2, disk.renameRev + 1⟩
    have hchk : step M p (enc (idleRenameDiskState disk)) (renameCheckFor disk req) =
        some (enc (idleRenameDiskState disk)) := by
      rw [renameCheckFor, checkEv, step_renameCheck, ite_eq_left ⟨hss, hready, .inr hreal⟩]
    have hs1 : step M p (enc (idleRenameDiskState disk)) (renameBeginFor disk req) = some (enc st1) := by
      rw [renameBeginFor, beginEv, step_renameBegin, ite_eq_left ⟨hss, hready, hreal⟩]; rfl
    have hb1 : Bounds p st1 := ⟨valid.diskBounded, by dsimp [st1]; decide, by dsimp [st1]; decide, hlt⟩
    have hs2 : step M p (enc st1) ⟨"renameCommit", []⟩ = some (enc st2) := by
      rw [step_renameCommit p st1 hb1]; simp [st1, st2]
    have hs3 : step M p (enc st2) ⟨"renameFinish", []⟩ = some (enc { st2 with phase := 0 }) := by
      rw [step_renameFinish]; simp [st2]
    unfold settlePendingRename; rw [hsettle]; dsimp only; rw [hfind]; dsimp only; rw [hchk]; dsimp only
    rw [ite_eq_right hne, hs1]; dsimp only; rw [hs2]; dsimp only; rw [hs3]
  · intro hbad
    have hbegNone : req.newName ≠ disk.name →
        step M p (enc (idleRenameDiskState disk)) (renameBeginFor disk req) = none := by
      intro hne
      rw [renameBeginFor, beginEv, step_renameBegin]; apply ite_none
      rintro ⟨_, ⟨_, _, _, hcv, hnv, hem⟩, hnc, hss0, hblk, hrm, hlt⟩
      have hvalid : renameRequestValid disk req := ⟨hcv, hnv, of_decide_eq_true hem⟩
      rcases hbad with h | ⟨_, h⟩
      · exact h hvalid
      · simp [anyBlocker] at hblk
        exact h ⟨hvalid, hnc, hss0, hblk.1, hblk.2.1, hblk.2.2.1, hblk.2.2.2, hrm, hlt⟩
    have hnoopNone : req.newName = disk.name →
        step M p (enc (idleRenameDiskState disk)) (renameNoopFor disk req) = none := by
      intro hsame
      rw [renameNoopFor, noopEv, step_renameNoop]; apply ite_none
      rintro ⟨_, _, _, hcv, hnv, hem⟩
      rcases hbad with h | ⟨h, _⟩
      · exact h ⟨hcv, hnv, of_decide_eq_true hem⟩
      · exact h hsame
    unfold settlePendingRename; rw [hsettle]; dsimp only; rw [hfind]; dsimp only
    cases hchk : step M p (enc (idleRenameDiskState disk)) (renameCheckFor disk req) with
    | none => rfl
    | some _ =>
      dsimp only
      by_cases hsame : req.newName = disk.name
      · rw [ite_eq_left hsame, hnoopNone hsame]
      · rw [ite_eq_right hsame, hbegNone hsame]

theorem rename_disk_committed_retry_replays_original
    {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk disk' : RenameDisk Name}
    {log log' : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {req : PendingRenameReq Name ReceiptId AttemptId Payload}
    (valid : RenameRecordsValid p disk log)
    (hnoapp : ∀ w, .write w ∈ log → voidedRenameAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ renameAppliedTo disk w)
    (hfresh : FreshRenameAttempt log req.newAttemptId)
    (hne : req.newName ≠ disk.name) (hok : realRenameAllowed p disk req)
    (hset : settlePendingRename p disk log req = (.committed req.newPayload, disk', log', 1)) :
    disk' = ⟨req.newName, disk.renameRev + 1⟩ ∧
    RenameRecordsValid p disk' log' ∧
    settlePendingRename p disk' log' req =
      (.replayed req.newPayload, disk', startupVoidRenameLog p disk' log', 0) := by
  obtain ⟨_, _, hmem_w, hunapp, happ_pres, valid1, _⟩ := rename_startupVoidLog_sound_and_idempotent valid
  have hcommit := (rename_disk_pending_unapplied_voided_and_guarded valid hnoapp).2.2.2.1 ⟨hne, hok⟩
  rw [hcommit] at hset
  obtain ⟨rfl, rfl⟩ : (⟨req.newName, disk.renameRev + 1⟩ : RenameDisk Name) = disk' ∧
      startupVoidRenameLog p disk log ++
        [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩] = log' := by
    simpa using hset
  let row : RenameAuditWrite ReceiptId AttemptId Payload :=
    ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩
  let log1 := startupVoidRenameLog p disk log
  have hlt : disk.renameRev < p "maxRev" := hok.2.2.2.2.2.2.2.2
  let disk1 : RenameDisk Name := ⟨req.newName, disk.renameRev + 1⟩
  have hvoid_app : ∀ aid, voidedRenameAttempts (log1 ++ [.write row]) aid = voidedRenameAttempts log1 aid := by
    intro aid; simp [voidedRenameAttempts, isVoided]
  have hrow_nv : voidedRenameAttempts (log1 ++ [.write row]) row.attemptId = false := by
    rw [hvoid_app]
    cases hv : voidedRenameAttempts log1 row.attemptId
    · rfl
    · exfalso
      rw [voidedRenameAttempts, isVoided, List.any_eq_true] at hv
      obtain ⟨line, hline, hmatch⟩ := hv
      cases line with
      | write w => simp at hmatch
      | void aid =>
        have haid : aid = req.newAttemptId := by simpa [row] using hmatch
        subst haid
        have hnew : RenameAuditLine.void req.newAttemptId ∈
            startupVoidLog renameAuditOps (decideRenameAuditVoidKernel p disk) log := hline
        rw [startupVoidLog, List.mem_append] at hnew
        rcases hnew with h | h
        · exact hfresh.1 h
        · rw [newVoidLines, List.mem_filterMap] at h
          obtain ⟨line, hl, hs⟩ := h
          cases line with
          | void _ => simp at hs
          | write w =>
            simp only at hs
            split at hs
            · exact hfresh.2 w hl (by simpa using hs)
            · cases hs
  have hlive : liveAppliedRenames disk1 (log1 ++ [.write row]) = liveAppliedRenames disk log ++ [row] := by
    have hrow : filterWrites renameAuditOps [RenameAuditLine.write row] (fun w =>
        !voidedRenameAttempts (log1 ++ [.write row]) w.attemptId && decide (renameAppliedTo disk1 w)) =
        [row] := by
      simp [filterWrites, hrow_nv, renameAppliedTo, disk1, row]
    have hsplit : liveAppliedRenames disk1 (log1 ++ [.write row]) =
        filterWrites renameAuditOps log1 (fun w =>
          !voidedRenameAttempts (log1 ++ [.write row]) w.attemptId &&
            decide (renameAppliedTo disk1 w)) ++ [row] := by
      rw [← hrow]; exact List.filterMap_append
    rw [hsplit, ← liveApplied_settled valid]
    congr 1
    apply filterMap_congr_mem
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw := (hmem_w w).mp hline
      have hv1 := hvoid_app w.attemptId
      by_cases happ : renameAppliedTo disk w
      · have happ1 : renameAppliedTo disk1 w := ⟨happ.1, Nat.le_succ_of_le happ.2⟩
        have e : decide (renameAppliedTo disk w) = true := decide_eq_true happ
        have e1 : decide (renameAppliedTo disk1 w) = true := decide_eq_true happ1
        simp only [hv1, e, e1]; rfl
      · have hv := hunapp w hw happ
        have hv2 : voidedRenameAttempts log1 w.attemptId = true := hv
        simp [hv1, hv2, hv]
  have valid' : RenameRecordsValid p disk1 (log1 ++ [.write row]) := {
    diskBounded := hlt
    logBounded := by
      intro w hw
      rcases List.mem_append.mp (mem_renameWrites.mp hw) with h | h
      · exact valid1.logBounded w (mem_renameWrites.mpr h)
      · have : w = row := by simpa using h
        subst this; exact hlt
    attemptsUnique := by
      have hids : writeAttemptIds renameAuditOps (log1 ++ [RenameAuditLine.write row]) =
          writeAttemptIds renameAuditOps log1 ++ [req.newAttemptId] := by
        simp [writeAttemptIds, row]
      rw [hids, List.nodup_append]
      refine ⟨valid1.attemptsUnique, by simp, ?_⟩
      intro a ha b hb heq
      rw [writeAttemptIds, List.mem_filterMap] at ha
      obtain ⟨line, hline, hid⟩ := ha
      cases line with
      | void _ => simp at hid
      | write w =>
        exact hfresh.2 w ((hmem_w w).mp hline) (by simp at hid hb; rw [hid, heq, hb])
    receiptsUnique := by
      rw [hlive, List.map_append, List.nodup_append]
      refine ⟨valid.receiptsUnique, by simp, ?_⟩
      intro a ha b hb heq
      obtain ⟨w, hw, rfl⟩ := List.mem_map.mp ha
      obtain ⟨hm, hnv, happ⟩ := mem_liveAppliedRenames.mp hw
      exact hnoapp w hm hnv (by simpa [row, heq] using hb) happ
    revisionsUnique := by
      rw [hlive, List.map_append, List.nodup_append]
      refine ⟨valid.revisionsUnique, by simp, ?_⟩
      intro a ha b hb heq
      obtain ⟨w, hw, rfl⟩ := List.mem_map.mp ha
      have hle := (mem_liveAppliedRenames.mp hw).2.2.2
      have : b = disk.renameRev + 1 := by simpa [row] using hb
      omega }
  exact ⟨rfl, valid', (rename_disk_pending_applied_replays_original_no_dup (w0 := row) (req := req)
    valid' (by simp) hrow_nv ⟨Nat.succ_pos _, Nat.le_refl _⟩ rfl).2⟩

def audited : List Lean.Name := [
  ``rename_recovery_converges,
  ``rename_recovery_with_retry_converges,
  ``witness_rename_audit_crash_voids_and_retries,
  ``witness_rename_void_failed_broken_restart_converges,
  ``witness_rename_registry_replaced_replays_no_dup,
  ``witness_rename_noop_at_ceiling_and_real_rename_refused,
  ``idleRenameDiskState_reachable,
  ``rename_disk_recoverOpen_classifies_exact,
  ``rename_startupVoidLog_sound_and_idempotent,
  ``rename_single_pending_write_settled,
  ``rename_crash_after_audit_append_keeps_records_valid,
  ``rename_invalid_records_refused,
  ``witness_rename_ambiguous_logs_refused,
  ``rename_disk_pending_applied_replays_original_no_dup,
  ``rename_disk_pending_unapplied_voided_and_guarded,
  ``rename_disk_committed_retry_replays_original
]

end KanderFormal.Proofs.ProjectRenameRecovery

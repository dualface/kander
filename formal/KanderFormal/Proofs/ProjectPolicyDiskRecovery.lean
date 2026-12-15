import KanderFormal.Proofs.ProjectPolicy
import KanderFormal.Proofs.AuditLogVoid

namespace KanderFormal.Proofs.ProjectPolicyDiskRecovery

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.ProjectPolicy
open KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid

structure PolicyDisk (Epoch : Type) where
  rev : Nat
  epoch : Option Epoch
  hasValues : Bool
  deriving DecidableEq, Repr

def PolicyDisk.Valid {Epoch : Type} (disk : PolicyDisk Epoch) : Prop :=
  (disk.rev = 0 ∧ disk.epoch = none ∧ disk.hasValues = false) ∨
  (0 < disk.rev ∧ disk.epoch.isSome = true ∧ disk.hasValues = true)

structure PolicyAuditWrite (Epoch Key ReceiptId AttemptId Payload : Type) where
  attemptId : AttemptId
  epoch : Epoch
  rev : Nat
  key : Key
  originScope : ReceiptId
  persistedReceipt : Option ReceiptId
  payload : Payload
  deriving DecidableEq, Repr

inductive PolicyAuditLine (Epoch Key ReceiptId AttemptId Payload : Type) where
  | write (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
  | void (attemptId : AttemptId)
  deriving DecidableEq, Repr

private abbrev policyAuditOps {Epoch Key ReceiptId AttemptId Payload : Type} :
    AuditLineOps (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)
      (PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) AttemptId where
  mkWrite := .write
  mkVoid := .void
  asWrite := fun | .write w => some w | .void _ => none
  asVoid := fun | .void a => some a | .write _ => none
  attemptId := PolicyAuditWrite.attemptId
  asWrite_mkWrite := fun _ => rfl
  asWrite_mkVoid := fun _ => rfl
  asVoid_mkWrite := fun _ => rfl
  asVoid_mkVoid := fun _ => rfl
  line_cases := fun | .write w => .inl ⟨w, rfl⟩ | .void a => .inr ⟨a, rfl⟩

abbrev policyAppliedTo {Epoch Key ReceiptId AttemptId Payload : Type}
    (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) : Prop :=
  0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev

def voidedPolicyAttempts {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq AttemptId]
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (aid : AttemptId) : Bool :=
  isVoided policyAuditOps log aid

def policyWriteAttemptIds {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : List AttemptId :=
  writeAttemptIds policyAuditOps log

def DistinctPolicyAttempts {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : Prop :=
  (policyWriteAttemptIds log).Nodup

def HonestPolicyLog {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : Prop :=
  ∀ w, .write w ∈ log → ∀ r, w.persistedReceipt = some r → r = w.originScope

def PolicyLogBounded {Epoch Key ReceiptId AttemptId Payload : Type}
    (p : Params)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : Prop :=
  ∀ w, .write w ∈ log → w.rev ≤ p "maxRev"

def diskRecoverEvent {Epoch : Type} (disk : PolicyDisk Epoch) : Event :=
  ⟨"recoverOpen",
    [boolV (decide (0 < disk.rev)), boolV (decide (0 < disk.rev)),
     boolV disk.epoch.isSome, boolV disk.hasValues]⟩

def reconstructPolicyAuditState {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) : PP :=
  { rev := disk.rev, hasEpoch := disk.epoch.isSome, broken := false, writePhase := 0,
    attempt := 1, attemptRev := w.rev,
    attemptSameEpoch := decide (0 < disk.rev ∧ disk.epoch = some w.epoch),
    lastSnapshotFromPolicy := false, lastRecordDecision := false }

def decidePolicyAuditVoidKernel {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) : Bool :=
  let st := reconstructPolicyAuditState disk w
  match step M p (enc st) (diskRecoverEvent disk) with
  | some s' => decide (s' = enc { st with broken := false, writePhase := 0, attempt := 3 })
  | none => false

def startupVoidPolicyLog {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) :
    List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload) :=
  startupVoidLog policyAuditOps (decidePolicyAuditVoidKernel p disk) log

def reconstructPolicyAppliedState {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
    (voided : Bool) : PP :=
  { rev := disk.rev, hasEpoch := disk.epoch.isSome, broken := false, writePhase := 0,
    attempt := if voided then 3 else if decide (policyAppliedTo disk w) then 2 else 1,
    attemptRev := w.rev,
    attemptSameEpoch := decide (0 < disk.rev ∧ disk.epoch = some w.epoch),
    lastSnapshotFromPolicy := false, lastRecordDecision := false }

def decidePolicyAppliedKernel {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
    (voided : Bool) (idMatch : Bool) : Bool :=
  let st := reconstructPolicyAppliedState disk w voided
  (step M p (enc st) ⟨"checkApplied", [boolV idMatch]⟩).isSome

def filterPolicyWrites {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (pred : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload → Bool) :
    List (PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) :=
  filterWrites policyAuditOps log pred

structure PendingPolicyReq (Epoch Key ReceiptId AttemptId Payload : Type) where
  key : Key
  receipt : ReceiptId
  expectedRev : Nat
  room : Bool
  clientValid : Bool
  valuesValid : Bool
  submitterValid : Bool
  freshEpoch : Epoch
  newAttemptId : AttemptId
  newPayload : Payload

def scopedPolicyMatches {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (reqReceipt : ReceiptId) :
    List (PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) :=
  filterPolicyWrites log fun w =>
    match w.persistedReceipt with
    | none => false
    | some r =>
        decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log w.attemptId)
          (decide (r = reqReceipt))

def legacyPolicyCandidates {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload) :
    List (PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) :=
  if !req.room then []
  else
    filterPolicyWrites log fun w =>
      match w.persistedReceipt with
      | some _ => false
      | none =>
          decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log w.attemptId)
            (decide (w.key = req.key)) &&
            decide (w.rev = req.expectedRev + 1)

inductive PolicyAppliedLookup (Payload : Type) where
  | found (payload : Payload)
  | notFound
  | evidenceIncomplete
  deriving DecidableEq, Repr

def findPolicyApplied {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload) :
    PolicyAppliedLookup Payload :=
  match scopedPolicyMatches p disk log req.receipt with
  | [w] => .found w.payload
  | _ :: _ :: _ => .evidenceIncomplete
  | [] =>
      match legacyPolicyCandidates p disk log req with
      | [] => .notFound
      | _ :: _ => .evidenceIncomplete

inductive PolicySettleResult (Payload : Type) where
  | replayed (payload : Payload)
  | committed (payload : Payload)
  | refused
  | evidenceIncomplete
  deriving DecidableEq, Repr

def idlePolicyDiskState {Epoch : Type} (disk : PolicyDisk Epoch) : PP :=
  ⟨disk.rev, disk.epoch.isSome, false, 0, 0, 0, false, false, false⟩

def settlePendingPolicy {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload) :
    PolicySettleResult Payload × PolicyDisk Epoch ×
      List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload) × Nat :=
  let log1 := startupVoidPolicyLog p disk log
  match findPolicyApplied p disk log1 req with
  | .found orig => (.replayed orig, disk, log1, 0)
  | .evidenceIncomplete => (.evidenceIncomplete, disk, log1, 0)
  | .notFound =>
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
                  let newRow : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload :=
                    ⟨req.newAttemptId, ep, disk.rev + 1, req.key, req.receipt, some req.receipt, req.newPayload⟩
                  (.committed req.newPayload, disk', log1 ++ [.write newRow], 1)

theorem policy_disk_recoverOpen_classifies_exact
    {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] {p : Params} {disk : PolicyDisk Epoch}
    {w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload}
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
    rcases hvalid with ⟨hr0, hep0, hv0⟩ | ⟨hrpos, hep1, hv1⟩ <;>
      simp [st, y, reconstructPolicyAuditState, *]
  have ha_app : y.attempt = 2 ↔ policyAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructPolicyAuditState, policyAppliedTo]
    by_cases h : 0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev <;> simp [h]
  have ha_void : y.attempt = 3 ↔ ¬ policyAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructPolicyAuditState, policyAppliedTo]
    by_cases h : 0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev
    · simp [h]
    · simp [h]; intro hpos hep; exact Nat.lt_of_not_ge fun hle => h ⟨hpos, hep, hle⟩
  have hdec : decidePolicyAuditVoidKernel p disk w = true ↔ ¬ policyAppliedTo disk w := by
    dsimp [decidePolicyAuditVoidKernel]; rw [hstep]
    constructor
    · intro hd; exact ha_void.mp (by simpa using congrArg PP.attempt (enc_inj (by simpa using hd)))
    · intro hna
      have hy3 : recoverAttempt st = 3 := by simpa [y] using ha_void.mpr hna
      simp [show y = { st with broken := false, writePhase := 0, attempt := 3 } by dsimp [y]; rw [hy3], st]
  exact ⟨y, hstep, rfl, rfl, rfl, rfl, ha_app, ha_void, hdec⟩

theorem policy_startupVoidLog_sound_and_idempotent
    {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (hdist : DistinctPolicyAttempts log) :
    let log' := startupVoidPolicyLog p disk log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    DistinctPolicyAttempts log' ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ policyAppliedTo disk w → voidedPolicyAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → policyAppliedTo disk w →
      voidedPolicyAttempts log' w.attemptId = voidedPolicyAttempts log w.attemptId) ∧
    startupVoidPolicyLog p disk log' = log' := by
  have hcore := startupVoidLog_sound_and_idempotent policyAuditOps
    (decidePolicyAuditVoidKernel p disk) (policyAppliedTo disk) log
    (fun _ _ h1 h2 heq => unique_write_of_nodup policyAuditOps hdist h1 h2 heq)
    (fun w hw => by obtain ⟨_, _, _, _, _, _, _, _, hdec⟩ := policy_disk_recoverOpen_classifies_exact hvalid hrev (hlog w hw); exact hdec)
  obtain ⟨⟨vs, hlog', hv⟩, hmem, hunapp, happ, hidem⟩ := hcore
  exact ⟨⟨vs, hlog', hv⟩, by dsimp [DistinctPolicyAttempts, policyWriteAttemptIds, startupVoidPolicyLog]; rw [hlog']; exact nodup_append_voids policyAuditOps hdist hv,
    hmem, hunapp, happ, hidem⟩

private theorem decidePolicyAppliedKernel_iff
    {Epoch Key ReceiptId AttemptId Payload : Type} [DecidableEq Epoch]
    (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
    (voided : Bool) (idMatch : Bool) :
    decidePolicyAppliedKernel p disk w voided idMatch = true ↔
      voided = false ∧ policyAppliedTo disk w ∧ idMatch = true := by
  dsimp [decidePolicyAppliedKernel, reconstructPolicyAppliedState]
  rw [step_checkApplied]
  cases voided
  · by_cases happ : policyAppliedTo disk w
    · obtain ⟨hpos, hep, hle⟩ := happ
      cases idMatch <;> simp [policyAppliedTo, hpos, hep, hle]
    · simp [happ]
  · simp

theorem policy_disk_replay_soundness_proves_true_ownership
    {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    {req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload}
    {out : Payload} {disk' : PolicyDisk Epoch}
    {log' : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)} {commits : Nat}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (hdist : DistinctPolicyAttempts log)
    (hhonest : HonestPolicyLog log)
    (hsettle : settlePendingPolicy p disk log req = (.replayed out, disk', log', commits)) :
    disk' = disk ∧ commits = 0 ∧
    ∃ w, .write w ∈ log ∧ voidedPolicyAttempts log w.attemptId = false ∧
      policyAppliedTo disk w ∧ w.originScope = req.receipt ∧ out = w.payload := by
  obtain ⟨_, _, hmem_w, _, happ_pres, _⟩ :=
    policy_startupVoidLog_sound_and_idempotent hvalid hrev hlog hdist
  dsimp [settlePendingPolicy] at hsettle
  cases hfind : findPolicyApplied p disk (startupVoidPolicyLog p disk log) req with
  | evidenceIncomplete => simp [hfind] at hsettle
  | notFound =>
    simp only [hfind] at hsettle
    repeat (split at hsettle <;> first | simp at hsettle | skip)
  | found orig =>
    simp only [hfind, Prod.mk.injEq, PolicySettleResult.replayed.injEq] at hsettle
    obtain ⟨hout, hd', _, hc⟩ := hsettle
    let log1 := startupVoidPolicyLog p disk log
    dsimp [findPolicyApplied] at hfind
    cases hsc : scopedPolicyMatches p disk log1 req.receipt with
    | nil =>
      rw [show scopedPolicyMatches p disk (startupVoidPolicyLog p disk log) req.receipt = [] from hsc] at hfind
      cases hleg : legacyPolicyCandidates p disk (startupVoidPolicyLog p disk log) req <;> rw [hleg] at hfind <;> cases hfind
    | cons w rest =>
      cases rest with
      | cons _ _ =>
        rw [show scopedPolicyMatches p disk (startupVoidPolicyLog p disk log) req.receipt = _ from hsc] at hfind; cases hfind
      | nil =>
        rw [show scopedPolicyMatches p disk (startupVoidPolicyLog p disk log) req.receipt = [w] from hsc] at hfind
        injection hfind with hpay
        have hw_mem_sc : w ∈ scopedPolicyMatches p disk log1 req.receipt := by rw [hsc]; exact .head _
        rw [scopedPolicyMatches, filterPolicyWrites, filterWrites_mem_iff] at hw_mem_sc
        obtain ⟨hw_log1, hpred⟩ := hw_mem_sc
        have hw_log := (hmem_w w).mp hw_log1
        cases hpr : w.persistedReceipt with
        | none => simp [hpr] at hpred
        | some r =>
          simp [hpr] at hpred
          obtain ⟨hnv1, happ, hreq⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp hpred
          have horig := (hhonest w hw_log r hpr).symm.trans (of_decide_eq_true hreq)
          have hnv0 : voidedPolicyAttempts log w.attemptId = false := by rw [← happ_pres w hw_log happ]; exact hnv1
          exact ⟨hd'.symm, hc.symm, w, hw_log, hnv0, happ, horig, hout.symm.trans hpay.symm⟩

theorem policy_disk_pending_applied_replays_original_no_dup
    {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    {req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload}
    {w0 : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (hdist : DistinctPolicyAttempts log)
    (hw0_mem : .write w0 ∈ log) (hw0_nv : voidedPolicyAttempts log w0.attemptId = false)
    (hw0_app : policyAppliedTo disk w0) (hw0_rec : w0.persistedReceipt = some req.receipt)
    (hw0_uniq : ∀ w, .write w ∈ log → voidedPolicyAttempts log w.attemptId = false →
      policyAppliedTo disk w → w.persistedReceipt = some req.receipt → w.attemptId = w0.attemptId) :
    let log1 := startupVoidPolicyLog p disk log
    findPolicyApplied p disk log1 req = .found w0.payload ∧
    settlePendingPolicy p disk log req = (.replayed w0.payload, disk, log1, 0) := by
  obtain ⟨_, hdist1, hmem_w, _, happ_pres, _⟩ :=
    policy_startupVoidLog_sound_and_idempotent hvalid hrev hlog hdist
  dsimp only
  let log1 := startupVoidPolicyLog p disk log
  have hscoped : scopedPolicyMatches p disk log1 req.receipt = [w0] := by
    dsimp [scopedPolicyMatches, filterPolicyWrites]
    apply filterWrites_eq_singleton policyAuditOps hdist1 ((hmem_w w0).mpr hw0_mem)
    · have hnv1 : voidedPolicyAttempts log1 w0.attemptId = false := by rw [happ_pres w0 hw0_mem hw0_app, hw0_nv]
      have hok := (decidePolicyAppliedKernel_iff p disk w0 _ true).mpr ⟨hnv1, hw0_app, rfl⟩
      simp [hw0_rec, hok]
    · intro w hw hmatch
      cases hwr : w.persistedReceipt with
      | none => simp [hwr] at hmatch
      | some r =>
        simp [hwr] at hmatch
        obtain ⟨hnv1, happ, hreq⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp hmatch
        have hw_mem := (hmem_w w).mp hw
        have hnv0 : voidedPolicyAttempts log w.attemptId = false := by rw [← happ_pres w hw_mem happ]; exact hnv1
        exact hw0_uniq w hw_mem hnv0 happ (by rw [hwr, of_decide_eq_true hreq])
  have hfind : findPolicyApplied p disk log1 req = .found w0.payload := by dsimp [findPolicyApplied]; rw [hscoped]
  exact ⟨hfind, by dsimp [settlePendingPolicy]; rw [hfind]⟩

theorem policy_disk_cross_scope_and_legacy_fail_closed
    {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (hdist : DistinctPolicyAttempts log) :
    let log1 := startupVoidPolicyLog p disk log
    (∀ (reqB : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload) wA recA,
      wA.persistedReceipt = some recA → recA ≠ reqB.receipt →
      wA ∉ scopedPolicyMatches p disk log1 reqB.receipt ∧
      wA ∉ legacyPolicyCandidates p disk log1 reqB) ∧
    (∀ (reqA : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload) wB,
      scopedPolicyMatches p disk log1 reqA.receipt = [] →
      reqA.room = true →
      .write wB ∈ log → voidedPolicyAttempts log wB.attemptId = false →
      policyAppliedTo disk wB → wB.persistedReceipt = none →
      wB.key = reqA.key → wB.rev = reqA.expectedRev + 1 →
      settlePendingPolicy p disk log reqA = (.evidenceIncomplete, disk, log1, 0)) ∧
    (∀ (req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload),
      2 ≤ (scopedPolicyMatches p disk log1 req.receipt).length →
      settlePendingPolicy p disk log req = (.evidenceIncomplete, disk, log1, 0)) := by
  obtain ⟨_, _, hmem_w, _, happ_pres, _⟩ :=
    policy_startupVoidLog_sound_and_idempotent hvalid hrev hlog hdist
  dsimp only
  let log1 := startupVoidPolicyLog p disk log
  refine ⟨?_, ?_, ?_⟩
  · intro reqB wA recA hwA_rec hdisj
    refine ⟨fun hmem => ?_, fun hmem => ?_⟩
    · rw [scopedPolicyMatches, filterPolicyWrites, filterWrites_mem_iff] at hmem
      have hp := hmem.2; rw [hwA_rec] at hp
      exact hdisj (of_decide_eq_true ((decidePolicyAppliedKernel_iff p disk wA _ _).mp hp).2.2)
    · dsimp [legacyPolicyCandidates, filterPolicyWrites] at hmem
      cases hrm : reqB.room
      · simp [hrm] at hmem
      · simp [hrm, filterWrites_mem_iff, hwA_rec] at hmem
  · intro reqA wB hsc hrm hm hnv happ hleg hkey hrv
    have hmem_leg : wB ∈ legacyPolicyCandidates p disk log1 reqA := by
      dsimp [legacyPolicyCandidates, filterPolicyWrites]
      simp only [hrm, Bool.not_true, Bool.false_eq_true, ↓reduceIte, filterWrites_mem_iff]
      have hnv1 : voidedPolicyAttempts log1 wB.attemptId = false := by rw [happ_pres wB hm happ, hnv]
      have hok := (decidePolicyAppliedKernel_iff p disk wB _ true).mpr ⟨hnv1, happ, rfl⟩
      exact ⟨(hmem_w wB).mpr hm, by simp [hleg, hkey, hrv, hok]⟩
    have hfind : findPolicyApplied p disk log1 reqA = .evidenceIncomplete := by
      dsimp [findPolicyApplied]; rw [hsc]
      cases hl : legacyPolicyCandidates p disk log1 reqA with
      | nil => rw [hl] at hmem_leg; cases hmem_leg
      | cons _ _ => rfl
    dsimp [settlePendingPolicy]; rw [hfind]
  · intro req hlen
    have hfind : findPolicyApplied p disk log1 req = .evidenceIncomplete := by
      dsimp [findPolicyApplied]
      cases hs : scopedPolicyMatches p disk log1 req.receipt with
      | nil => rw [hs] at hlen; simp at hlen
      | cons _ rest =>
        cases rest with
        | nil => rw [hs] at hlen; simp at hlen
        | cons _ _ => rfl
    dsimp [settlePendingPolicy]; rw [hfind]

theorem policy_disk_pending_unapplied_voided_and_cas_gated
    {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq Key] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : PolicyDisk Epoch}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    {req : PendingPolicyReq Epoch Key ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.rev ≤ p "maxRev")
    (hlog : PolicyLogBounded p log) (hdist : DistinctPolicyAttempts log)
    (hnoscoped : ∀ w, .write w ∈ log → voidedPolicyAttempts log w.attemptId = false →
      w.persistedReceipt = some req.receipt → ¬ policyAppliedTo disk w)
    (hnolegacy : ∀ w, .write w ∈ log → voidedPolicyAttempts log w.attemptId = false →
      w.persistedReceipt = none → w.key = req.key → w.rev = req.expectedRev + 1 →
      ¬ policyAppliedTo disk w) :
    let log1 := startupVoidPolicyLog p disk log
    (∀ w, .write w ∈ log → ¬ policyAppliedTo disk w → voidedPolicyAttempts log1 w.attemptId = true) ∧
    findPolicyApplied p disk log1 req = .notFound ∧
    ((req.expectedRev = disk.rev ∧ req.room = true ∧ disk.rev < p "maxRev" ∧
      req.clientValid = true ∧ req.valuesValid = true ∧ req.submitterValid = true) →
      ∃ disk' log', settlePendingPolicy p disk log req = (.committed req.newPayload, disk', log', 1) ∧
        disk'.rev = disk.rev + 1 ∧ disk'.Valid ∧
        (∀ e, disk.epoch = some e → disk'.epoch = some e) ∧
        (disk.epoch = none → disk'.epoch = some req.freshEpoch)) ∧
    (¬ (req.expectedRev = disk.rev ∧ req.room = true ∧ disk.rev < p "maxRev" ∧
      req.clientValid = true ∧ req.valuesValid = true ∧ req.submitterValid = true) →
      settlePendingPolicy p disk log req = (.refused, disk, log1, 0)) := by
  obtain ⟨_, _, hmem_w, hunapp, happ_pres, _⟩ :=
    policy_startupVoidLog_sound_and_idempotent hvalid hrev hlog hdist
  dsimp only
  let log1 := startupVoidPolicyLog p disk log
  have hsc_nil : scopedPolicyMatches p disk log1 req.receipt = [] := by
    dsimp [scopedPolicyMatches, filterPolicyWrites]
    apply filterWrites_eq_nil policyAuditOps
    intro w hw
    cases hwr : w.persistedReceipt with
    | none => rfl
    | some r =>
      cases h : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId) (decide (r = req.receipt))
      · exact h
      · obtain ⟨hnv1, happ, hreq⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp h
        have hw_mem := (hmem_w w).mp hw
        exact absurd happ (hnoscoped w hw_mem (by rw [← happ_pres w hw_mem happ]; exact hnv1)
          (by rw [hwr, of_decide_eq_true hreq]))
  have hleg_nil : legacyPolicyCandidates p disk log1 req = [] := by
    dsimp [legacyPolicyCandidates, filterPolicyWrites]
    cases hrm : req.room
    · rfl
    · simp only [Bool.not_true, Bool.false_eq_true, ↓reduceIte]
      apply filterWrites_eq_nil policyAuditOps
      intro w hw
      cases hwr : w.persistedReceipt with
      | some _ => rfl
      | none =>
        cases h : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId)
            (decide (w.key = req.key)) && decide (w.rev = req.expectedRev + 1)
        · rfl
        · simp only [Bool.and_eq_true, decide_eq_true_eq] at h
          obtain ⟨hnv1, happ, hkey⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp h.1
          have hw_mem := (hmem_w w).mp hw
          exact absurd happ (hnolegacy w hw_mem (by rw [← happ_pres w hw_mem happ]; exact hnv1)
            hwr (of_decide_eq_true hkey) h.2)
  have hfind : findPolicyApplied p disk log1 req = .notFound := by dsimp [findPolicyApplied]; rw [hsc_nil, hleg_nil]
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
    let newRow : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload :=
      ⟨req.newAttemptId, ep, disk.rev + 1, req.key, req.receipt, some req.receipt, req.newPayload⟩
    refine ⟨disk', log1 ++ [.write newRow], ?_, rfl, .inr ⟨Nat.succ_pos _, rfl, rfl⟩,
      fun e he => by simp [disk', ep, he], fun hn => by simp [disk', ep, hn]⟩
    dsimp [log1] at hfind; dsimp [settlePendingPolicy, log1]; rw [hfind]; simp [hs1, hs2, hs3, disk', newRow, ep]
  · intro hnot
    dsimp [settlePendingPolicy]; rw [hfind]
    have hnone : step M p (enc (idlePolicyDiskState disk)) ⟨"writeBegin",
        [natV req.expectedRev, boolV req.room, boolV req.clientValid,
         boolV req.valuesValid, boolV req.submitterValid]⟩ = none := by
      rw [step_writeBegin]; simp only [idlePolicyDiskState]; apply ite_none; intro hg
      obtain ⟨_, _, _, hcv, hvv, hsv, hexp, hrm, hlt⟩ := hg
      exact hnot ⟨hexp, hrm, hlt, hcv, hvv, hsv⟩
    rw [hnone]

def audited : List Lean.Name := [
  ``policy_disk_recoverOpen_classifies_exact,
  ``policy_startupVoidLog_sound_and_idempotent,
  ``policy_disk_replay_soundness_proves_true_ownership,
  ``policy_disk_pending_applied_replays_original_no_dup,
  ``policy_disk_cross_scope_and_legacy_fail_closed,
  ``policy_disk_pending_unapplied_voided_and_cas_gated
]

end KanderFormal.Proofs.ProjectPolicyDiskRecovery

import KanderFormal.Proofs.ProjectPolicy

/-! Disk-reconstructed startup recovery, receipt-scope ownership soundness
(under abstract `ReceiptId` and `HonestPolicyLog`; Go's SHA-256 `receiptScope`
encoding in `internal/server/receipt_scope.go` is an external TCB assumption),
cross-scope isolation, and fail-closed legacy audit refusal proofs for
`Machines.ProjectPolicy` (E3).
-/
namespace KanderFormal.Proofs.ProjectPolicyDiskRecovery

open KanderFormal KanderFormal.Machines.ProjectPolicy KanderFormal.Proofs.ProjectPolicy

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

/-- One physical write attempt line persisted in `control/policy-audit.jsonl`
(`internal/server/policy.go:41-52`):
- `originScope` is the ground-truth `receiptScope` of the request that actually
  executed this physical write (always defined in reality, even for pre-upgrade
  legacy lines);
- `persistedReceipt` is the `receipt` field actually written to disk:
  `some originScope` for scoped writes, or `none` for pre-upgrade legacy rows
  that did not record receipt scope on disk. -/
structure PolicyAuditWrite (Epoch Key ReceiptId AttemptId Payload : Type) where
  attemptId : AttemptId
  epoch : Epoch
  rev : Nat
  key : Key
  originScope : ReceiptId
  persistedReceipt : Option ReceiptId
  payload : Payload
  deriving DecidableEq, Repr

/-- Append-only line in `control/policy-audit.jsonl`: either a write attempt or
a void record cancelling a specific `attemptId`. -/
inductive PolicyAuditLine (Epoch Key ReceiptId AttemptId Payload : Type) where
  | write (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
  | void (attemptId : AttemptId)
  deriving DecidableEq, Repr

/-- Exact production `policyAuditWrite.appliedTo` predicate (`policy.go:110`). -/
abbrev policyAppliedTo {Epoch Key ReceiptId AttemptId Payload : Type}
    (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) : Prop :=
  0 < disk.rev ∧ disk.epoch = some w.epoch ∧ w.rev ≤ disk.rev

/-- Exact production `voidedPolicyAttempts` lookup (`policy.go:171`). -/
def voidedPolicyAttempts {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq AttemptId]
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (aid : AttemptId) : Bool :=
  log.any fun
    | .void id => decide (id = aid)
    | .write _ => false

/-- Physical write-attempt IDs listed in `log` (ignoring `.void` lines). -/
def policyWriteAttemptIds {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : List AttemptId :=
  log.filterMap fun
    | .write w => some w.attemptId
    | .void _ => none

/-- Pairwise distinct `attemptId` across physical write lines (`newPolicyID`, `policy.go:39`). -/
def DistinctPolicyAttempts {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : Prop :=
  (policyWriteAttemptIds log).Nodup

/-- Honesty of persisted receipt scopes: whenever a write line carries a
persisted `receipt` on disk, it faithfully records that row's ground-truth
`originScope`. Legacy lines omit it (`persistedReceipt = none`). -/
def HonestPolicyLog {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : Prop :=
  ∀ w, .write w ∈ log → ∀ r, w.persistedReceipt = some r → r = w.originScope

/-- All write rows in `log` have projected revisions within `p "maxRev"`. -/
def PolicyLogBounded {Epoch Key ReceiptId AttemptId Payload : Type}
    (p : Params)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) : Prop :=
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
def reconstructPolicyAuditState {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) : PP :=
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
def decidePolicyAuditVoidKernel {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) : Bool :=
  let st := reconstructPolicyAuditState disk w
  match step M p (enc st) (diskRecoverEvent disk) with
  | some s' => decide (s' = enc { st with broken := false, writePhase := 0, attempt := 3 })
  | none => false

/-- Exact Go startup `voidUnappliedPolicy` transformation (`policy.go:153-169`):
appends one `.void w.attemptId` line for every unvoided `.write w` that
`recoverOpen` classifies as `voided`, without modifying earlier lines. -/
def startupVoidPolicyLog {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] [DecidableEq AttemptId]
    (p : Params) (disk : PolicyDisk Epoch)
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)) :
    List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload) :=
  let newVoids := log.filterMap fun
    | .write w =>
        if !voidedPolicyAttempts log w.attemptId && decidePolicyAuditVoidKernel p disk w then
          some (.void w.attemptId)
        else none
    | .void _ => none
  log ++ newVoids

/-- Exact Go disk reconstruction in `decidePolicyApplied` (`policy_kernel.go:114-128`). -/
def reconstructPolicyAppliedState {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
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
def decidePolicyAppliedKernel {Epoch Key ReceiptId AttemptId Payload : Type}
    [DecidableEq Epoch] (p : Params) (disk : PolicyDisk Epoch)
    (w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload)
    (voided : Bool) (idMatch : Bool) : Bool :=
  let st := reconstructPolicyAppliedState disk w voided
  (step M p (enc st) ⟨"checkApplied", [boolV idMatch]⟩).isSome

/-- Filter `.write` lines of `log` by boolean predicate `pred`. -/
def filterPolicyWrites {Epoch Key ReceiptId AttemptId Payload : Type}
    (log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload))
    (pred : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload → Bool) :
    List (PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload) :=
  log.filterMap fun
    | .write w => if pred w then some w else none
    | .void _ => none

/-- Pending policy write request retried after restart (`policy.go:252-300`, `receipts.go:220-244`). -/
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

/-- Pass 1 of `policyApplied` (`policy.go:404-419`): unvoided applied scoped rows
whose persisted `receipt` equals `reqReceipt`. -/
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

/-- Pass 2 of `policyApplied` (`policy.go:420-434`): unvoided applied pre-upgrade
legacy rows (`persistedReceipt = none`) that match `(req.key, req.expectedRev + 1)`
and therefore could belong to either this scope or another scope. -/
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

/-- Exact 2-pass Go `policyApplied` lookup (`policy.go:393-436`):
- Pass 1 replays iff a unique scoped row binds `persistedReceipt = some req.receipt`;
  multiple scoped rows refuse fail-closed with `.evidenceIncomplete`.
- Pass 2 refuses fail-closed with `.evidenceIncomplete` whenever any unvoided
  applied legacy row (`persistedReceipt = none`) matches `(req.key, req.expectedRev + 1)`,
  because legacy rows lack receipt scope and cannot prove `originScope = req.receipt`.
- Only when both passes are empty does it return `.notFound`. -/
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

/-- Exact idle disk state passed to `writeBegin` (`policy_kernel.go:58-68,141-163`). -/
def idlePolicyDiskState {Epoch : Type} (disk : PolicyDisk Epoch) : PP :=
  ⟨disk.rev, disk.epoch.isSome, false, 0, 0, 0, false, false, false⟩

/-- Full production restart + pending-receipt settlement pipeline (`openPolicy` ->
`voidUnappliedPolicy` -> `receipts.go:ActionCheckApplied` -> `policyApplied` ->
proven scoped replay, fail-closed `CodeEvidenceIncomplete`, or CAS-gated write). -/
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

private theorem mem_policyWriteAttemptIds {Epoch Key ReceiptId AttemptId Payload : Type}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    {w : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload}
    (hw : .write w ∈ log) : w.attemptId ∈ policyWriteAttemptIds log := by
  rw [policyWriteAttemptIds, List.mem_filterMap]
  exact ⟨.write w, hw, rfl⟩

private theorem unique_write_of_distinct {Epoch Key ReceiptId AttemptId Payload : Type}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    (hd : DistinctPolicyAttempts log) {w1 w2}
    (h1 : .write w1 ∈ log) (h2 : .write w2 ∈ log) (heq : w1.attemptId = w2.attemptId) : w1 = w2 := by
  induction log with
  | nil => cases h1
  | cons line rest ih =>
    cases line with
    | void _ =>
      have hd' : DistinctPolicyAttempts rest := by simpa [DistinctPolicyAttempts, policyWriteAttemptIds] using hd
      exact ih hd' (by simpa using h1) (by simpa using h2)
    | write w =>
      have hd' : w.attemptId ∉ policyWriteAttemptIds rest ∧ DistinctPolicyAttempts rest := by
        simpa [DistinctPolicyAttempts, policyWriteAttemptIds, List.nodup_cons] using hd
      rcases List.mem_cons.mp h1 with h1' | h1' <;> rcases List.mem_cons.mp h2 with h2' | h2'
      · cases h1'; cases h2'; rfl
      · cases h1'; exfalso; exact hd'.1 (heq ▸ mem_policyWriteAttemptIds h2')
      · cases h2'; exfalso; exact hd'.1 (heq.symm ▸ mem_policyWriteAttemptIds h1')
      · exact ih hd'.2 h1' h2'

private theorem distinct_append_voids {Epoch Key ReceiptId AttemptId Payload : Type}
    {log vs : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)}
    (hd : DistinctPolicyAttempts log) (hv : ∀ v ∈ vs, ∃ aid, v = .void aid) :
    DistinctPolicyAttempts (log ++ vs) := by
  have hnil : policyWriteAttemptIds vs = [] := by
    rw [policyWriteAttemptIds, List.filterMap_eq_nil_iff]
    intro v hvm; obtain ⟨aid, rfl⟩ := hv v hvm; rfl
  dsimp [DistinctPolicyAttempts, policyWriteAttemptIds]
  rw [List.filterMap_append]
  have hnil' : List.filterMap
      (fun x => match x with | PolicyAuditLine.write w => some w.attemptId | PolicyAuditLine.void _ => none)
      vs = [] := hnil
  rw [hnil', List.append_nil]
  exact hd

private theorem filterPolicyWrites_eq_nil {Epoch Key ReceiptId AttemptId Payload : Type}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)} {pred}
    (h : ∀ w, .write w ∈ log → pred w = false) : filterPolicyWrites log pred = [] := by
  rw [filterPolicyWrites, List.filterMap_eq_nil_iff]
  intro line hline
  cases line with
  | void _ => rfl
  | write w => simp [h w hline]

private theorem filterPolicyWrites_eq_singleton {Epoch Key ReceiptId AttemptId Payload : Type}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)} {pred}
    {w0 : PolicyAuditWrite Epoch Key ReceiptId AttemptId Payload}
    (hd : DistinctPolicyAttempts log) (hm : .write w0 ∈ log) (hp : pred w0 = true)
    (hu : ∀ w, .write w ∈ log → pred w = true → w.attemptId = w0.attemptId) :
    filterPolicyWrites log pred = [w0] := by
  induction log with
  | nil => cases hm
  | cons line rest ih =>
    cases line with
    | void _ =>
      have hd' : DistinctPolicyAttempts rest := by simpa [DistinctPolicyAttempts, policyWriteAttemptIds] using hd
      simpa [filterPolicyWrites] using ih hd' (by simpa using hm) (fun w hw hpw => hu w (.tail _ hw) hpw)
    | write w =>
      have hd' : w.attemptId ∉ policyWriteAttemptIds rest ∧ DistinctPolicyAttempts rest := by
        simpa [DistinctPolicyAttempts, policyWriteAttemptIds, List.nodup_cons] using hd
      cases hpw : pred w
      · have hne : w ≠ w0 := fun heq => by rw [heq, hp] at hpw; cases hpw
        have hm' : .write w0 ∈ rest := by
          rcases List.mem_cons.mp hm with h | h
          · cases h; exact absurd rfl hne
          · exact h
        simpa [filterPolicyWrites, hpw] using ih hd'.2 hm' (fun w' hw' hpw' => hu w' (.tail _ hw') hpw')
      · have haid : w.attemptId = w0.attemptId := hu w (.head _) hpw
        have hw_eq : w = w0 := unique_write_of_distinct hd (.head _) hm haid
        have hrest : filterPolicyWrites rest pred = [] := by
          apply filterPolicyWrites_eq_nil
          intro w' hw'
          cases hp' : pred w'
          · rfl
          · exfalso
            have haid' := hu w' (.tail _ hw') hp'
            exact hd'.1 ((haid.trans haid'.symm) ▸ mem_policyWriteAttemptIds hw')
        subst hw_eq
        simp only [filterPolicyWrites, List.filterMap_cons, hpw, ↓reduceIte]
        exact congrArg (w :: ·) hrest

private theorem filterPolicyWrites_mem_iff {Epoch Key ReceiptId AttemptId Payload : Type}
    {log : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload)} {pred} {w} :
    w ∈ filterPolicyWrites log pred ↔ .write w ∈ log ∧ pred w = true := by
  rw [filterPolicyWrites, List.mem_filterMap]
  constructor
  · rintro ⟨line, hline, heq⟩
    cases line with
    | void _ => simp at heq
    | write w' =>
      dsimp only at heq
      cases hp : pred w'
      · simp [hp] at heq
      · simp [hp] at heq; subst heq; exact ⟨hline, hp⟩
  · rintro ⟨hw, hp⟩
    exact ⟨.write w, hw, by simp [hp]⟩

/-- Theorem 1 (disk-reconstructed `recoverOpen` classification): without assuming
`Reachable` on the reconstructed state (including when `attempt = 1` and
`w.rev ≤ disk.rev` after a `policy-replaced` crash), `step ... recoverOpen`
succeeds on every valid `PolicyDisk` and bounded `PolicyAuditWrite`, promoting
to `applied` (`2`) iff `policyAppliedTo disk w` and to `voided` (`3`) iff
`¬ policyAppliedTo disk w`. -/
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
and bounded audit log with pairwise distinct write attempt IDs,
`startupVoidPolicyLog` is append-only (`.void` lines only), preserves
`DistinctPolicyAttempts`, voids every unapplied write, preserves applied writes,
and is idempotent. -/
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
  dsimp only
  let newVoids : List (PolicyAuditLine Epoch Key ReceiptId AttemptId Payload) := log.filterMap fun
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
  have hdist' : DistinctPolicyAttempts (log ++ newVoids) := distinct_append_voids hdist hv_only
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
            have heq := unique_write_of_distinct hdist hline_mem hw hmatch
            subst heq
            have hdec : decidePolicyAuditVoidKernel p disk w2 = true := (Bool.and_eq_true _ _).mp hcond |>.2
            obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := policy_disk_recoverOpen_classifies_exact hvalid hrev (hlog w2 hw)
            exact (hdecIff.mp hdec) happ
          · cases hline
    simp [hnone]
  have hidem : startupVoidPolicyLog p disk (log ++ newVoids) = log ++ newVoids := by
    dsimp [startupVoidPolicyLog]
    suffices hnil : List.filterMap (fun (x : PolicyAuditLine Epoch Key ReceiptId AttemptId Payload) =>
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
  exact ⟨⟨newVoids, rfl, hv_only⟩, hdist', hmem_write, hunapp_voided, happ_pres, hidem⟩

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

/-- Theorem 3 (universal replay ownership soundness): over ANY valid disk and
ANY bounded honest audit log (containing any mix of scoped writes and legacy
unscoped writes across any number of callers, holders, whitespace variants,
shared bare keys, and identical payloads), `settlePendingPolicy` NEVER replays
a payload unless an unvoided applied row in `log` genuinely belongs to this
exact request's ground-truth `originScope = req.receipt` and produced that exact
payload, with `0` commits and unchanged `disk`. -/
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
    cases hs1 : step M p (enc (idlePolicyDiskState disk)) ⟨"writeBegin",
        [natV req.expectedRev, boolV req.room, boolV req.clientValid,
         boolV req.valuesValid, boolV req.submitterValid]⟩ with
    | none => simp [hs1] at hsettle
    | some s1 =>
      simp only [hs1] at hsettle
      cases hs2 : step M p s1 ⟨"writeCommit", []⟩ with
      | none => simp [hs2] at hsettle
      | some s2 =>
        simp only [hs2] at hsettle
        cases hs3 : step M p s2 ⟨"writeFinish", []⟩ with
        | none => simp [hs3] at hsettle
        | some _ => simp [hs3] at hsettle
  | found orig =>
    simp only [hfind, Prod.mk.injEq, PolicySettleResult.replayed.injEq] at hsettle
    obtain ⟨hout, hd', _, hc⟩ := hsettle
    let log1 := startupVoidPolicyLog p disk log
    dsimp [findPolicyApplied] at hfind
    cases hsc : scopedPolicyMatches p disk log1 req.receipt with
    | nil =>
      have hsc' : scopedPolicyMatches p disk (startupVoidPolicyLog p disk log) req.receipt = [] := hsc
      rw [hsc'] at hfind
      cases hleg : legacyPolicyCandidates p disk (startupVoidPolicyLog p disk log) req <;> rw [hleg] at hfind <;> cases hfind
    | cons w rest =>
      have hsc' : scopedPolicyMatches p disk (startupVoidPolicyLog p disk log) req.receipt = w :: rest := hsc
      cases rest with
      | cons _ _ => rw [hsc'] at hfind; cases hfind
      | nil =>
        rw [hsc'] at hfind
        injection hfind with hpay
        have hw_mem_sc : w ∈ scopedPolicyMatches p disk log1 req.receipt := by rw [hsc]; exact .head _
        rw [scopedPolicyMatches, filterPolicyWrites_mem_iff] at hw_mem_sc
        obtain ⟨hw_log1, hpred⟩ := hw_mem_sc
        have hw_log : .write w ∈ log := (hmem_w w).mp hw_log1
        cases hpr : w.persistedReceipt with
        | none => simp [hpr] at hpred
        | some r =>
          simp [hpr] at hpred
          obtain ⟨hnv1, happ, hreq⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp hpred
          have hr_eq : r = req.receipt := of_decide_eq_true hreq
          have horig : w.originScope = req.receipt := (hhonest w hw_log r hpr).symm.trans hr_eq
          have hnv0 : voidedPolicyAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_log happ]; exact hnv1
          exact ⟨hd'.symm, hc.symm, w, hw_log, hnv0, happ, horig, hout.symm.trans hpay.symm⟩

/-- Theorem 4 (scoped applied pending request replays original result without bare-key
uniqueness): if `log` contains the unique unvoided applied scoped row `w0` for
`req.receipt` (regardless of how many other callers' scoped or legacy rows share
`req.key`, and even if later writes advanced `disk.rev` or hit `req.room = false`),
`findPolicyApplied` returns `.found w0.payload` and `settlePendingPolicy` replays
`w0.payload` with `0` duplicate commits. -/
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
    dsimp [scopedPolicyMatches]
    apply filterPolicyWrites_eq_singleton hdist1 ((hmem_w w0).mpr hw0_mem)
    · have hnv1 : voidedPolicyAttempts log1 w0.attemptId = false := by
        rw [happ_pres w0 hw0_mem hw0_app, hw0_nv]
      have hok : decidePolicyAppliedKernel p disk w0 (voidedPolicyAttempts log1 w0.attemptId) true = true :=
        (decidePolicyAppliedKernel_iff p disk w0 _ true).mpr ⟨hnv1, hw0_app, rfl⟩
      simp [hw0_rec, hok]
    · intro w hw hmatch
      cases hwr : w.persistedReceipt with
      | none => simp [hwr] at hmatch
      | some r =>
        simp [hwr] at hmatch
        obtain ⟨hnv1, happ, hreq⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp hmatch
        have hr_eq : r = req.receipt := of_decide_eq_true hreq
        have hw_mem : .write w ∈ log := (hmem_w w).mp hw
        have hnv0 : voidedPolicyAttempts log w.attemptId = false := by
          rw [← happ_pres w hw_mem happ]; exact hnv1
        exact hw0_uniq w hw_mem hnv0 happ (by rw [hwr, hr_eq])
  have hfind : findPolicyApplied p disk log1 req = .found w0.payload := by
    dsimp [findPolicyApplied]; rw [hscoped]
  exact ⟨hfind, by dsimp [settlePendingPolicy]; rw [hfind]⟩

/-- Theorem 5 (cross-scope same-key isolation for both scoped and legacy logs):
1. Scoped rows from another scope `recA ≠ reqB.receipt` sharing `reqB.key` are
   excluded from both `scopedPolicyMatches` and `legacyPolicyCandidates`, so
   caller B replays its own scoped row `wB` (never `wA`).
2. Legacy unscoped rows (`wB.persistedReceipt = none`) written by another scope
   `wB.originScope ≠ reqA.receipt` with the same `key` and `rev = reqA.expectedRev + 1`
   (even if `wB` is the sole matching candidate on disk, e.g. different holder or
   whitespace-distinct raw caller) cause `settlePendingPolicy` for `reqA` to refuse
   fail-closed with `.evidenceIncomplete` (`0` commits) — NEVER replaying `wB.payload`.
3. Duplicate scoped rows (`≥ 2` matches for `req.receipt`) also refuse fail-closed
   with `.evidenceIncomplete` (`0` commits). -/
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
    constructor
    · intro hmem
      rw [scopedPolicyMatches, filterPolicyWrites_mem_iff] at hmem
      have hp := hmem.2
      rw [hwA_rec] at hp
      obtain ⟨_, _, hdec⟩ := (decidePolicyAppliedKernel_iff p disk wA _ _).mp hp
      exact hdisj (of_decide_eq_true hdec)
    · intro hmem
      dsimp [legacyPolicyCandidates] at hmem
      cases hrm : reqB.room
      · simp [hrm] at hmem
      · simp [hrm] at hmem
        rw [filterPolicyWrites_mem_iff] at hmem
        have hp := hmem.2
        simp [hwA_rec] at hp
  · intro reqA wB hsc hrm hm hnv happ hleg hkey hrv
    have hmem_leg : wB ∈ legacyPolicyCandidates p disk log1 reqA := by
      dsimp [legacyPolicyCandidates]
      simp only [hrm, Bool.not_true, Bool.false_eq_true, ↓reduceIte]
      rw [filterPolicyWrites_mem_iff]
      refine ⟨(hmem_w wB).mpr hm, ?_⟩
      have hnv1 : voidedPolicyAttempts log1 wB.attemptId = false := by
        rw [happ_pres wB hm happ, hnv]
      have hok := (decidePolicyAppliedKernel_iff p disk wB _ true).mpr ⟨hnv1, happ, rfl⟩
      simp [hleg, hkey, hrv, hok]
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
      | cons a rest =>
        cases rest with
        | nil => rw [hs] at hlen; simp at hlen
        | cons b tl => rfl
    dsimp [settlePendingPolicy]; rw [hfind]

/-- Theorem 6 (unapplied pending request is voided and CAS-gated even when other
scopes share bare `req.key` or legacy rows exist at unrelated revisions):
when no unvoided applied scoped row matches `req.receipt` and no unvoided applied
legacy row matches `(req.key, req.expectedRev + 1)`, startup recovery voids every
unapplied row, `findPolicyApplied = .notFound`, and `settlePendingPolicy` commits
once (recording `originScope = req.receipt` and `persistedReceipt = some req.receipt`)
iff CAS/ceiling/input guards hold, else refuses with `0` commits. -/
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
    dsimp [scopedPolicyMatches]
    apply filterPolicyWrites_eq_nil
    intro w hw
    cases hwr : w.persistedReceipt with
    | none => rfl
    | some r =>
      cases h : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId) (decide (r = req.receipt))
      · exact h
      · exfalso
        obtain ⟨hnv1, happ, hreq⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp h
        have hw_mem := (hmem_w w).mp hw
        have hnv0 : voidedPolicyAttempts log w.attemptId = false := by
          rw [← happ_pres w hw_mem happ]; exact hnv1
        exact hnoscoped w hw_mem hnv0 (by rw [hwr, of_decide_eq_true hreq]) happ
  have hleg_nil : legacyPolicyCandidates p disk log1 req = [] := by
    dsimp [legacyPolicyCandidates]
    cases hrm : req.room
    · rfl
    · simp only [Bool.not_true, Bool.false_eq_true, ↓reduceIte]
      apply filterPolicyWrites_eq_nil
      intro w hw
      cases hwr : w.persistedReceipt with
      | some _ => rfl
      | none =>
        cases h : decidePolicyAppliedKernel p disk w (voidedPolicyAttempts log1 w.attemptId)
            (decide (w.key = req.key)) && decide (w.rev = req.expectedRev + 1)
        · rfl
        · exfalso
          simp only [Bool.and_eq_true, decide_eq_true_eq] at h
          obtain ⟨hk, hrv⟩ := h
          obtain ⟨hnv1, happ, hkey⟩ := (decidePolicyAppliedKernel_iff p disk w _ _).mp hk
          have hw_mem := (hmem_w w).mp hw
          have hnv0 : voidedPolicyAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_mem happ]; exact hnv1
          exact hnolegacy w hw_mem hnv0 hwr (of_decide_eq_true hkey) hrv happ
  have hfind : findPolicyApplied p disk log1 req = .notFound := by
    dsimp [findPolicyApplied]; rw [hsc_nil, hleg_nil]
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
  ``policy_disk_recoverOpen_classifies_exact,
  ``policy_startupVoidLog_sound_and_idempotent,
  ``policy_disk_replay_soundness_proves_true_ownership,
  ``policy_disk_pending_applied_replays_original_no_dup,
  ``policy_disk_cross_scope_and_legacy_fail_closed,
  ``policy_disk_pending_unapplied_voided_and_cas_gated
]

end KanderFormal.Proofs.ProjectPolicyDiskRecovery

import KanderFormal.Machines.ImportPublication
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for the v1 board import publication and failure-settlement decision
kernel (`Machines.ImportPublication`).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by exhaustive `depth := 1` differential vector replay and source SHA-256 checks
   in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in the server shell: single-project lock serialization
   (`p.maintenance` / `p.mu`), atomic same-directory `os.Rename`, atomic durable
   JSON writes (`writeJSON`) and directory sync (`syncImportStage`), SHA-256
   collision resistance, and symlink/reparse-point refusal (`importDirectoryExists`). -/
namespace KanderFormal.Proofs.ImportPublication

open KanderFormal KanderFormal.Machines.ImportPublication KanderFormal.Proofs.Scalar

private abbrev M := importPublicationMachine

theorem wellTyped : M.wellTyped = true := by decide

private def p0 : Params := fun _ => 0

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s

theorem init (p : Params) : Inv p (initial M p) :=
  initial_conforms wellTyped p

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' :=
  step_preserves_conforms hi hstep

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Total kernel wrappers for proofs -/

def runValidateIntent (schema : Fin 3)
    (snapshotValid emptyDigestValid targetDigestValid stagedDigestPresent
      stagedDigestValid sourceNonEmpty countsValid : Bool) : Bool :=
  (run M p0 (initial M p0) ⟨"validateIntent", [
    enumV schema.val,
    boolV snapshotValid,
    boolV emptyDigestValid,
    boolV targetDigestValid,
    boolV stagedDigestPresent,
    boolV stagedDigestValid,
    boolV sourceNonEmpty,
    boolV countsValid
  ]⟩).2

def runDecideStep (intentPresent intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  match lookup "action" (run M p0 (initial M p0) ⟨"decideStep", [
    boolV intentPresent,
    boolV intentValid,
    boolV sameDigest,
    enumV board.val,
    enumV staging.val,
    enumV backup.val,
    enumV receipt.val
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 0

def runSettleFailure (simulatedCrash intentReadErr intentPresent recoverErr : Bool) : Nat :=
  match lookup "settle" (run M p0 (initial M p0) ⟨"settleFailure", [
    boolV simulatedCrash,
    boolV intentReadErr,
    boolV intentPresent,
    boolV recoverErr
  ]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 0

/-! ## Exact specification theorems -/

def expectedValidateIntent (schema : Fin 3)
    (snapshotValid emptyDigestValid targetDigestValid stagedDigestPresent
      stagedDigestValid sourceNonEmpty countsValid : Bool) : Bool :=
  snapshotValid && sourceNonEmpty && countsValid &&
    ((schema.val == 0 && emptyDigestValid && (!stagedDigestPresent || stagedDigestValid)) ||
     (schema.val == 1 && targetDigestValid && stagedDigestPresent && stagedDigestValid))

theorem validateIntent_spec (schema : Fin 3)
    (snapshotValid emptyDigestValid targetDigestValid stagedDigestPresent
      stagedDigestValid sourceNonEmpty countsValid : Bool) :
    runValidateIntent schema snapshotValid emptyDigestValid targetDigestValid
      stagedDigestPresent stagedDigestValid sourceNonEmpty countsValid =
    expectedValidateIntent schema snapshotValid emptyDigestValid targetDigestValid
      stagedDigestPresent stagedDigestValid sourceNonEmpty countsValid := by
  revert schema snapshotValid emptyDigestValid targetDigestValid
    stagedDigestPresent stagedDigestValid sourceNonEmpty countsValid
  decide

/-- Closed-form specification of `decideStep` matching the exact check order of
`recoverImport` and `publishImport`:
0=done, 1=discardStaging, 2=renameBoardToBackup, 3=renameStagingToBoard,
4=writeRecord, 5=removeStaging, 6=removeBackup, 7=removeIntent,
8=rejectInvalidIntent, 9=rejectBoardDigest, 10=rejectRecordConflict,
11=rejectRecordedWithoutPublished, 12=rejectBackupConflict,
13=rejectMissingStaging, 14=rejectStagingDigest, 15=rejectMissingBoard. -/
def expectedDecideStep (intentPresent intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) : Nat :=
  if !intentPresent then
    if staging.val != 0 then 1 else 0
  else if !intentValid then 8
  else if board.val == 3 then 9
  else if receipt.val == 2 then 10
  else if receipt.val == 1 && board.val != 2 then 11
  else if receipt.val == 0 && backup.val != 0 && (backup.val != 1 || board.val == 1 || sameDigest) then 12
  else if board.val != 2 && staging.val == 0 then 13
  else if receipt.val == 0 && staging.val != 0 && staging.val != 1 then 14
  else if board.val != 2 then
    if sameDigest then
      if board.val == 0 then 15 else 9
    else if backup.val == 0 then
      if board.val == 0 then 15 else 2
    else 3
  else if receipt.val == 0 then
    if sameDigest then
      if staging.val == 0 then 13 else 4
    else if staging.val != 0 then 9
    else if backup.val != 1 then 12
    else 4
  else if staging.val != 0 then 5
  else if backup.val != 0 then 6
  else 7

theorem decideStep_spec (intentPresent intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) :
    runDecideStep intentPresent intentValid sameDigest board staging backup receipt =
    expectedDecideStep intentPresent intentValid sameDigest board staging backup receipt := by
  revert intentPresent intentValid sameDigest board staging backup receipt
  decide

/-- Before `recorded` (`receipt = absent`), `decideStep` admits a non-reject
action (`< 8`) if and only if the projected disk state is one of the exact four
canonical reachable pre-recorded cuts (`prepared`, `backup-renamed`, `published`
for `sameDigest = false`, or `prepared` for `sameDigest = true`). -/
theorem pre_recorded_only_canonical_cuts_advance (sameDigest : Bool)
    (board staging backup : Fin 4) :
    runDecideStep true true sameDigest board staging backup ⟨0, by decide⟩ < 8 ↔
      (sameDigest = false ∧ board.val = 1 ∧ staging.val = 1 ∧ backup.val = 0) ∨
      (sameDigest = false ∧ board.val = 0 ∧ staging.val = 1 ∧ backup.val = 1) ∨
      (sameDigest = false ∧ board.val = 2 ∧ staging.val = 0 ∧ backup.val = 1) ∨
      (sameDigest = true  ∧ board.val = 2 ∧ staging.val = 1 ∧ backup.val = 0) := by
  rw [decideStep_spec]
  revert sameDigest board staging backup
  decide

/-- Closed-form specification of `settleFailure`:
0=leaveForStartup, 1=discardStaging, 2=markBroken, 3=markRecovered. -/
def expectedSettleFailure (simulatedCrash intentReadErr intentPresent recoverErr : Bool) : Nat :=
  if simulatedCrash then 0
  else if intentReadErr then 2
  else if !intentPresent then 1
  else if recoverErr then 2
  else 3

theorem settleFailure_spec (simulatedCrash intentReadErr intentPresent recoverErr : Bool) :
    runSettleFailure simulatedCrash intentReadErr intentPresent recoverErr =
    expectedSettleFailure simulatedCrash intentReadErr intentPresent recoverErr := by
  cases simulatedCrash <;> cases intentReadErr <;> cases intentPresent <;> cases recoverErr <;> rfl

/-! ## Lazy-observation independence lemmas for the server shell -/

theorem decide_no_intent_spec (intentValid sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) :
    runDecideStep false intentValid sameDigest board staging backup receipt =
      if staging.val != 0 then 1 else 0 := by
  rw [decideStep_spec]; rfl

theorem decide_invalid_intent_independent (sameDigest : Bool)
    (board staging backup : Fin 4) (receipt : Fin 3) :
    runDecideStep true false sameDigest board staging backup receipt = 8 := by
  rw [decideStep_spec]; rfl

theorem decide_board_other_independent (sameDigest : Bool)
    (staging backup : Fin 4) (receipt : Fin 3) :
    runDecideStep true true sameDigest ⟨3, by decide⟩ staging backup receipt = 9 := by
  rw [decideStep_spec]; rfl

theorem decide_record_conflict_independent (sameDigest : Bool)
    (board staging backup : Fin 4) (hboard : board.val ≠ 3) :
    runDecideStep true true sameDigest board staging backup ⟨2, by decide⟩ = 10 := by
  rw [decideStep_spec]
  revert sameDigest board staging backup hboard
  decide

theorem decide_recorded_without_published_independent (sameDigest : Bool)
    (board staging backup : Fin 4) (hother : board.val ≠ 3) (hpub : board.val ≠ 2) :
    runDecideStep true true sameDigest board staging backup ⟨1, by decide⟩ = 11 := by
  rw [decideStep_spec]
  revert sameDigest board staging backup hother hpub
  decide

theorem settle_crash_independent (intentReadErr intentPresent recoverErr : Bool) :
    runSettleFailure true intentReadErr intentPresent recoverErr = 0 := by
  rw [settleFailure_spec]; rfl

theorem settle_readErr_independent (intentPresent recoverErr : Bool) :
    runSettleFailure false true intentPresent recoverErr = 2 := by
  rw [settleFailure_spec]; rfl

theorem settle_absent_independent (recoverErr : Bool) :
    runSettleFailure false false false recoverErr = 1 := by
  rw [settleFailure_spec]; rfl

theorem settle_present_spec (recoverErr : Bool) :
    runSettleFailure false false true recoverErr = if recoverErr then 2 else 3 := by
  rw [settleFailure_spec]; cases recoverErr <;> rfl

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``validateIntent_spec,
  ``decideStep_spec,
  ``pre_recorded_only_canonical_cuts_advance,
  ``settleFailure_spec,
  ``decide_no_intent_spec,
  ``decide_invalid_intent_independent,
  ``decide_board_other_independent,
  ``decide_record_conflict_independent,
  ``decide_recorded_without_published_independent,
  ``settle_crash_independent,
  ``settle_readErr_independent,
  ``settle_absent_independent,
  ``settle_present_spec
]

end KanderFormal.Proofs.ImportPublication

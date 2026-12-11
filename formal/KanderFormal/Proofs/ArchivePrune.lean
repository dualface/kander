import KanderFormal.Machines.ArchivePrune
import KanderFormal.Machines.ArchivePruneGuards
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for M14 archive pruning crash recovery (`Machines.ArchivePrune`) and
entry guards (`Machines.ArchivePruneGuards`).

External Trusted Computing Base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by differential vector replay (`depth := 7` on `ArchivePrune` across 12
   events plus 5 targeted multi-step traces; exhaustive `depth := 1` over all 76
   tuples on `ArchivePruneGuards`) and source SHA-256 checks in
   `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/board/prune.go`: exclusive board lock
   serialization (`LockScope{ExclusiveBoard: true}`), no-follow directory
   listing (`fs.ListDirectoryWithLinks`) and regular-file checks, atomic JSON
   replacement (`fs.WriteTextAtomic`), accurate regular-file/directory existence
   reads, accurate projection of live on-disk `PreviousRunID` referrers, and
   eventual storage/process availability for recovery restarts. -/
namespace KanderFormal.Proofs.ArchivePrune

open KanderFormal KanderFormal.Machines.ArchivePrune
open KanderFormal.Proofs.Scalar

private abbrev M := archivePruneMachine
private abbrev G := KanderFormal.Machines.ArchivePruneGuards.archivePruneGuardsMachine
private def p0 : Params := fun _ => 0

theorem wellTyped : M.wellTyped = true := by decide
theorem guards_wellTyped : G.wellTyped = true := by decide

/-! ## Decoded state and inductive invariant of `ArchivePrune` -/

/-- Decoded state of `ArchivePrune`.
`receipt`: 0 = primary, 1 = both, 2 = backupOnly, 3 = absent. -/
structure AP where
  intentPresent : Bool
  pruneReceiptWritten : Bool
  hadReceipt : Bool
  receipt : Nat
  copiesPresent : Bool
  runPresent : Bool
  hasLiveReferrer : Bool
  stuck : Bool
  hadFailure : Bool
  deriving DecidableEq

def enc (x : AP) : State :=
  [ ("intentPresent", boolV x.intentPresent),
    ("pruneReceiptWritten", boolV x.pruneReceiptWritten),
    ("hadReceipt", boolV x.hadReceipt),
    ("receipt", enumV x.receipt),
    ("copiesPresent", boolV x.copiesPresent),
    ("runPresent", boolV x.runPresent),
    ("hasLiveReferrer", boolV x.hasLiveReferrer),
    ("stuck", boolV x.stuck),
    ("hadFailure", boolV x.hadFailure) ]

/-- Inductive safety invariant for `ArchivePrune` covering both compacted
(`hadReceipt = true`) and uncompacted (`hadReceipt = false`) archived runs,
with cross-run `PreviousRunID` live-referrer protection:
1. `receipt < 4`.
2. A compacted surviving run (`hadReceipt = true ∧ runPresent = true`) NEVER
   loses its compaction receipt (`receipt ≠ 3`).
3. An uncompacted run (and initial state prior to `writePruneReceipt`) has
   `receipt = absent` (3).
4. Removing copies or the run requires `pruneReceiptWritten = true`.
5. Copies are removed before the run (`runPresent = false → copiesPresent = false`).
6. No removed run can still be referenced by a live successor
   (`runPresent = false → hasLiveReferrer = false`).
7. Once the run is removed (`runPresent = false`), `receipt` can only be
   `backupOnly` (2) or `absent` (3) — never `primary` (0) or `both` (1).
8. Before `pruneReceiptWritten = true`, `hadReceipt = false`, `receipt = absent`
   (3), `copiesPresent = true`, `runPresent = true`, `hasLiveReferrer = false`,
   `stuck = false`, and `hadFailure = false`.
9. Once `intentPresent = false` (converged), `pruneReceiptWritten = true`,
   `copiesPresent = false`, `runPresent = false`, `hasLiveReferrer = false`,
   `receipt = absent`, `stuck = false`, and `hadFailure = false`. -/
def Good (x : AP) : Prop :=
  x.receipt < 4 ∧
  (x.hadReceipt = true → x.runPresent = true → x.receipt ≠ 3) ∧
  (x.hadReceipt = false → x.receipt = 3) ∧
  ((x.copiesPresent = false ∨ x.runPresent = false) → x.pruneReceiptWritten = true) ∧
  (x.runPresent = false → x.copiesPresent = false) ∧
  (x.runPresent = false → x.hasLiveReferrer = false) ∧
  (x.runPresent = false → x.receipt = 2 ∨ x.receipt = 3) ∧
  (x.pruneReceiptWritten = false →
    x.hadReceipt = false ∧ x.receipt = 3 ∧ x.copiesPresent = true ∧
    x.runPresent = true ∧ x.hasLiveReferrer = false ∧ x.stuck = false ∧ x.hadFailure = false) ∧
  (x.intentPresent = false →
    x.pruneReceiptWritten = true ∧ x.copiesPresent = false ∧ x.runPresent = false ∧
    x.hasLiveReferrer = false ∧ x.receipt = 3 ∧ x.stuck = false ∧ x.hadFailure = false)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : AP, s = enc x ∧ Good x

/-! ## Event step lemmas (fast kernel reduction) -/

theorem step_writePruneReceipt (p : Params) (x : AP) (hrec : x.receipt < 4)
    (txPending hasReceipt hasLiveRef : Bool) :
    step M p (enc x) ⟨"writePruneReceipt", [boolV txPending, boolV hasReceipt, boolV hasLiveRef]⟩ =
      if x.intentPresent = true ∧ txPending = false then
        some (enc { x with
          pruneReceiptWritten := true,
          hadReceipt := if x.pruneReceiptWritten then x.hadReceipt else hasReceipt,
          receipt := if x.pruneReceiptWritten then x.receipt else if hasReceipt then 0 else 3,
          hasLiveReferrer := if x.pruneReceiptWritten then x.hasLiveReferrer else hasLiveRef })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases txPending <;> cases hasReceipt <;> cases hasLiveRef <;> rfl

theorem step_backupReceipt (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"backupReceipt", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.runPresent = true ∧ x.hadReceipt = true ∧ x.receipt = 0 then
        some (enc { x with
          receipt := if ok then 1 else 0,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases run <;> cases hr <;> cases ok <;> rfl

theorem step_removePrimaryReceipt (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removePrimaryReceipt", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.runPresent = true ∧ x.hadReceipt = true ∧ x.receipt = 1 then
        some (enc { x with
          receipt := if ok then 2 else 1,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases run <;> cases hr <;> cases ok <;> rfl

theorem step_markStuckReplan (p : Params) (x : AP) :
    step M p (enc x) ⟨"markStuckReplan", []⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.runPresent = true ∧ x.stuck = false then
        some (enc { x with stuck := true, hadFailure := true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  cases ip <;> cases prw <;> cases run <;> cases stk <;> rfl

theorem step_restorePrimary (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"restorePrimary", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.runPresent = true ∧ x.hadReceipt = true ∧ x.receipt = 2 then
        some (enc { x with
          receipt := if ok then 1 else 2,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases run <;> cases hr <;> cases ok <;> rfl

theorem step_removeBackupForKept (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeBackupForKept", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.runPresent = true ∧ x.hadReceipt = true ∧ x.receipt = 1 then
        some (enc { x with
          receipt := if ok then 0 else 1,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases run <;> cases hr <;> cases ok <;> rfl

theorem step_removeCopies (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeCopies", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.copiesPresent = true ∧ x.runPresent = true ∧
         (if x.hadReceipt = true then x.receipt = 2 else x.receipt = 3) then
        some (enc { x with
          copiesPresent := if ok then false else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases cop <;> cases run <;> cases hr <;> cases ok <;> rfl

theorem step_clearReferrer (p : Params) (x : AP) :
    step M p (enc x) ⟨"clearReferrer", []⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧
         x.runPresent = true ∧ x.hasLiveReferrer = true then
        some (enc { x with hasLiveReferrer := false })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  cases ip <;> cases prw <;> cases run <;> cases ref <;> rfl

theorem step_removeRun (p : Params) (x : AP) (hrec : x.receipt < 4) (argLiveRef ok : Bool) :
    step M p (enc x) ⟨"removeRun", [boolV argLiveRef, boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.copiesPresent = false ∧ x.runPresent = true ∧
         x.hasLiveReferrer = false ∧ argLiveRef = false ∧
         (if x.hadReceipt = true then x.receipt = 2 else x.receipt = 3) then
        some (enc { x with
          runPresent := if ok then false else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> cases hr <;>
    cases ip <;> cases prw <;> cases stk <;> cases cop <;> cases run <;>
    cases ref <;> cases argLiveRef <;>
    first | rfl | (cases ok <;> rfl)

theorem step_removeBackupAfterRun (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeBackupAfterRun", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.runPresent = false ∧ x.hadReceipt = true ∧ x.receipt = 2 then
        some (enc { x with
          receipt := if ok then 3 else 2,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases run <;> cases hr <;> cases ok <;> rfl

theorem step_clearIntent (p : Params) (x : AP) (hrec : x.receipt < 4) :
    step M p (enc x) ⟨"clearIntent", []⟩ =
      if x.intentPresent = true ∧ x.hadFailure = false ∧ x.stuck = false ∧
         x.copiesPresent = false ∧ x.runPresent = false ∧
         x.hasLiveReferrer = false ∧ x.receipt = 3 then
        some (enc { x with intentPresent := false })
      else none := by
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases fail <;> cases stk <;> cases cop <;> cases run <;> cases ref <;> rfl

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨true, false, false, 3, true, true, false, false, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = writePruneReceiptEvent ∨ ev = backupReceiptEvent ∨ ev = removePrimaryReceiptEvent ∨
    ev = markStuckReplanEvent ∨ ev = restorePrimaryEvent ∨ ev = removeBackupForKeptEvent ∨
    ev = removeCopiesEvent ∨ ev = clearReferrerEvent ∨ ev = removeRunEvent ∨
    ev = removeBackupAfterRunEvent ∨ ev = clearIntentEvent := by
  simpa [M, archivePruneMachine] using h

private theorem args_2b {p : Params} {n1 n2 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2] vs = some args) :
    ∃ b1 b2, vs = [boolV b1, boolV b2] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2], _ => exact ⟨b1, b2, rfl⟩

private theorem args_3b {p : Params} {n1 n2 n3 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3] vs = some args) :
    ∃ b1 b2 b3, vs = [boolV b1, boolV b2, boolV b3] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3], _ => exact ⟨b1, b2, b3, rfl⟩

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hrec, hsurv, huncomp, hdel, hord, href, hrunf, hpre, hconv⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨txp, hsr, hlr, rfl⟩ := args_3b hargs
    dsimp only [writePruneReceiptEvent] at hstep; rw [step_writePruneReceipt p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    cases hprw : x.pruneReceiptWritten
    · have ⟨_, _, hcop, hrun, _, hstk, hfail⟩ := hpre hprw
      cases hsr <;> cases hlr <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
    · refine ⟨_, rfl, ?_⟩
      simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [backupReceiptEvent] at hstep; rw [step_backupReceipt p x hrec] at hstep
    split at hstep <;> cases hstep
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removePrimaryReceiptEvent] at hstep; rw [step_removePrimaryReceipt p x hrec] at hstep
    split at hstep <;> cases hstep
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [markStuckReplanEvent] at hstep; rw [step_markStuckReplan] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [restorePrimaryEvent] at hstep; rw [step_restorePrimary p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hprw : x.pruneReceiptWritten = true := by
      cases hp : x.pruneReceiptWritten
      · have := hpre hp; simp_all
      · rfl
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeBackupForKeptEvent] at hstep; rw [step_removeBackupForKept p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hprw : x.pruneReceiptWritten = true := by
      cases hp : x.pruneReceiptWritten
      · have := hpre hp; simp_all
      · rfl
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeCopiesEvent] at hstep; rw [step_removeCopies p x hrec] at hstep
    cases hhr : x.hadReceipt <;> simp only [hhr, ↓reduceIte, Bool.false_eq_true] at hstep <;>
      (split at hstep <;> cases hstep) <;>
      cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [clearReferrerEvent] at hstep; rw [step_clearReferrer] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨alr, ok, rfl⟩ := args_2b hargs
    dsimp only [removeRunEvent] at hstep; rw [step_removeRun p x hrec] at hstep
    cases hhr : x.hadReceipt <;> simp only [hhr, ↓reduceIte, Bool.false_eq_true] at hstep <;>
      (split at hstep <;> cases hstep) <;>
      cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeBackupAfterRunEvent] at hstep; rw [step_removeBackupAfterRun p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hprw : x.pruneReceiptWritten = true := hdel (Or.inr hg.2.1)
    have hcop : x.copiesPresent = false := hord hg.2.1
    have hlr : x.hasLiveReferrer = false := href hg.2.1
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [clearIntentEvent] at hstep; rw [step_clearIntent p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hprw : x.pruneReceiptWritten = true := hdel (Or.inr hg.2.2.2.2.1)
    refine ⟨_, rfl, ?_⟩; simp_all [Good]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety corollaries of `ArchivePrune` -/

/-- A compacted surviving run (`hadReceipt = true ∧ runPresent = true`) NEVER
loses its compaction receipt (`receipt ≠ absent` and `receiptReadable = true`),
while an uncompacted run (`hadReceipt = false`) stays at `receipt = absent`. -/
theorem surviving_run_never_loses_receipt {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : AP, s = enc x ∧
      (x.hadReceipt = true → x.runPresent = true → x.receipt ≠ 3 ∧
        evalQuery M p s receiptReadableQuery = some (boolV true)) ∧
      (x.hadReceipt = false → x.receipt = 3) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  refine ⟨x, rfl, fun hhr hrun => ?_, hgood.2.2.1⟩
  have hne : x.receipt ≠ 3 := hgood.2.1 hhr hrun
  refine ⟨hne, ?_⟩
  have hlt := hgood.1
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hlt hne
  have h012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
  rcases h012 with rfl | rfl | rfl <;> rfl

/-- Neither card copies nor the run directory can be removed unless
`pruneReceiptWritten = true`, and the run directory is never removed before
copies. -/
theorem deletion_requires_prune_receipt {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : AP, s = enc x ∧
      ((x.copiesPresent = false ∨ x.runPresent = false) → x.pruneReceiptWritten = true) ∧
      (x.runPresent = false → x.copiesPresent = false) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  exact ⟨x, rfl, hgood.2.2.2.1, hgood.2.2.2.2.1⟩

/-- Every reachable state satisfies cross-run predecessor preservation: a
removed run (`runPresent = false`) NEVER has a live referencing successor
(`hasLiveReferrer = false`). -/
theorem removed_run_has_no_live_referrer {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : AP, s = enc x ∧ (x.runPresent = false → x.hasLiveReferrer = false) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  exact ⟨x, rfl, hgood.2.2.2.2.2.1⟩

/-- Whenever a run is referenced by a live successor (either in kernel state
`x.hasLiveReferrer = true` or in the fresh on-disk observation `argLiveRef = true`),
`removeRun` is ALWAYS refused regardless of `ok`. -/
theorem live_referrer_refuses_removeRun (p : Params) (x : AP) (hrec : x.receipt < 4)
    (argLiveRef ok : Bool) (hlive : x.hasLiveReferrer = true ∨ argLiveRef = true) :
    step M p (enc x) ⟨"removeRun", [boolV argLiveRef, boolV ok]⟩ = none := by
  rw [step_removeRun p x hrec]
  rcases hlive with hs | ha
  · simp [hs]
  · simp [ha]

/-- A round with any failure (`hadFailure = true`) or any stuck run
(`stuck = true`) can NEVER clear the pending prune intent. -/
theorem failed_round_keeps_intent (p : Params) (x : AP) (hrec : x.receipt < 4)
    (hfail : x.hadFailure = true ∨ x.stuck = true) :
    step M p (enc x) ⟨"clearIntent", []⟩ = none := by
  rw [step_clearIntent p x hrec]
  rcases hfail with hf | hs
  · simp [hf]
  · simp [hs]

/-- A pending board transaction (`txPending = true`) always refuses
`writePruneReceipt`, regardless of `hasReceipt` or `hasLiveReferrer`. -/
theorem txPending_refuses_writePruneReceipt (p : Params) (x : AP) (hrec : x.receipt < 4)
    (hasReceipt hasLiveRef : Bool) :
    step M p (enc x) ⟨"writePruneReceipt", [boolV true, boolV hasReceipt, boolV hasLiveRef]⟩ = none := by
  rw [step_writePruneReceipt p x hrec]; simp

/-! ## Multi-step traces, fault-replan preservation, and restart convergence -/

/-- Ephemeral per-round crash-and-restart projection: preserves every persisted
on-disk artifact (`intentPresent`, `pruneReceiptWritten`, `hadReceipt`,
`receipt`, `copiesPresent`, `runPresent`, `hasLiveReferrer`) while resetting
in-memory per-round flags (`stuck := false`, `hadFailure := false`) as
`pruneArchived` does at the start of each new round. -/
def restartState (x : AP) : AP :=
  { x with stuck := false, hadFailure := false }

/-- Multi-step accepted trace in `ArchivePrune`. -/
def runTrace (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runTrace p s' es

/-- When a live successor fails and triggers fault replanning while still
referencing this predecessor (`hasLiveReferrer = true`), `removeRun` is refused
for every `(argLiveRef, ok)` and the replan rollback keeps the predecessor on
disk (`runPresent = true`, `hasLiveReferrer = true`), restores its primary
compaction receipt (for compacted runs) or keeps `absent` (for uncompacted
runs), and refuses `clearIntent`. -/
theorem referrer_failure_replan_preserves_predecessor (p : Params) (x : AP)
    (hgood : Good x) (hip : x.intentPresent = true) (hprw : x.pruneReceiptWritten = true)
    (hrun : x.runPresent = true) (href : x.hasLiveReferrer = true) (hstk : x.stuck = false)
    (hready : if x.hadReceipt = true then x.receipt = 2 else x.receipt = 3) :
    (∀ argLiveRef ok : Bool,
      step M p (enc x) ⟨"removeRun", [boolV argLiveRef, boolV ok]⟩ = none) ∧
    (∃ trace : List Event, ∃ xFin : AP,
      runTrace p (enc x) trace = some (enc xFin) ∧
      xFin.runPresent = true ∧
      xFin.hasLiveReferrer = true ∧
      xFin.stuck = true ∧
      xFin.hadFailure = true ∧
      xFin.receipt = (if x.hadReceipt then 0 else 3) ∧
      step M p (enc xFin) ⟨"clearIntent", []⟩ = none) := by
  refine ⟨fun alr ok => live_referrer_refuses_removeRun p x hgood.1 alr ok (Or.inl href), ?_⟩
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hip hprw hrun href hstk hready
  subst hip; subst hprw; subst hrun; subst href; subst hstk
  cases hr
  · simp only [Bool.false_eq_true, ↓reduceIte] at hready; subst hready
    refine ⟨[⟨"markStuckReplan", []⟩], ⟨true, true, false, 3, cop, true, true, true, true⟩, ?_, rfl, rfl, rfl, rfl, rfl, ?_⟩
    · cases cop <;> cases fail <;> rfl
    · cases cop <;> rfl
  · simp only [↓reduceIte] at hready; subst hready
    refine ⟨[⟨"markStuckReplan", []⟩, ⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩],
      ⟨true, true, true, 0, cop, true, true, true, true⟩, ?_, rfl, rfl, rfl, rfl, rfl, ?_⟩
    · cases cop <;> cases fail <;> rfl
    · cases cop <;> rfl

/-- Every valid on-disk restart cut projected by `archivePruneRunInitialState`
(both compacted `hadReceipt = true` with `receipt ∈ {primary, both, backupOnly}`
or orphan backup, AND uncompacted `hadReceipt = false` with `receipt = absent`,
and with `hasLiveReferrer ∈ {false, true}` whenever `run = true`) is genuinely
`Reachable` from `initial` (no unreachable shortcut states). -/
theorem restart_projection_reachable (p : Params)
    (hadReceipt : Bool) (rec : Nat) (cop run hasLiveRef : Bool)
    (hvalid :
      (hadReceipt = false ∧ rec = 3 ∧ (run = false → cop = false ∧ hasLiveRef = false)) ∨
      (hadReceipt = true ∧ run = true ∧ rec < 3) ∨
      (hadReceipt = true ∧ run = false ∧ cop = false ∧ hasLiveRef = false ∧ (rec = 2 ∨ rec = 3))) :
    Reachable M p (enc ⟨true, true, hadReceipt, rec, cop, run, hasLiveRef, false, false⟩) := by
  have h0 : Reachable M p (enc ⟨true, false, false, 3, true, true, false, false, false⟩) := Reachable.init
  -- Uncompacted, unreferenced
  have hU1f : Reachable M p (enc ⟨true, true, false, 3, true, true, false, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV false, boolV false]⟩ h0 rfl
  have hU2f : Reachable M p (enc ⟨true, true, false, 3, false, true, false, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ hU1f rfl
  have hU3 : Reachable M p (enc ⟨true, true, false, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeRun", [boolV false, boolV true]⟩ hU2f rfl
  -- Uncompacted, referenced
  have hU1t : Reachable M p (enc ⟨true, true, false, 3, true, true, true, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV false, boolV true]⟩ h0 rfl
  have hU2t : Reachable M p (enc ⟨true, true, false, 3, false, true, true, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ hU1t rfl
  -- Compacted, unreferenced
  have hC1f : Reachable M p (enc ⟨true, true, true, 0, true, true, false, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV true, boolV false]⟩ h0 rfl
  have hC2f : Reachable M p (enc ⟨true, true, true, 1, true, true, false, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ hC1f rfl
  have hC3f : Reachable M p (enc ⟨true, true, true, 2, true, true, false, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ hC2f rfl
  have hC4f : Reachable M p (enc ⟨true, true, true, 2, false, true, false, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ hC3f rfl
  have hC4bf : Reachable M p (enc ⟨true, true, true, 1, false, true, false, false, false⟩) :=
    Reachable.step ⟨"restorePrimary", [boolV true]⟩ hC4f rfl
  have hC4pf : Reachable M p (enc ⟨true, true, true, 0, false, true, false, false, false⟩) :=
    Reachable.step ⟨"removeBackupForKept", [boolV true]⟩ hC4bf rfl
  have hC5 : Reachable M p (enc ⟨true, true, true, 2, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeRun", [boolV false, boolV true]⟩ hC4f rfl
  have hC6 : Reachable M p (enc ⟨true, true, true, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeBackupAfterRun", [boolV true]⟩ hC5 rfl
  -- Compacted, referenced
  have hC1t : Reachable M p (enc ⟨true, true, true, 0, true, true, true, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV true, boolV true]⟩ h0 rfl
  have hC2t : Reachable M p (enc ⟨true, true, true, 1, true, true, true, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ hC1t rfl
  have hC3t : Reachable M p (enc ⟨true, true, true, 2, true, true, true, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ hC2t rfl
  have hC4t : Reachable M p (enc ⟨true, true, true, 2, false, true, true, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ hC3t rfl
  have hC4bt : Reachable M p (enc ⟨true, true, true, 1, false, true, true, false, false⟩) :=
    Reachable.step ⟨"restorePrimary", [boolV true]⟩ hC4t rfl
  have hC4pt : Reachable M p (enc ⟨true, true, true, 0, false, true, true, false, false⟩) :=
    Reachable.step ⟨"removeBackupForKept", [boolV true]⟩ hC4bt rfl
  rcases hvalid with ⟨rfl, rfl, hord⟩ | ⟨rfl, rfl, hlt⟩ | ⟨rfl, rfl, rfl, rfl, h23⟩
  · cases run
    · obtain ⟨hcf, hrf⟩ := hord rfl; subst hcf; subst hrf; exact hU3
    · cases hasLiveRef <;> cases cop
      · exact hU2f
      · exact hU1f
      · exact hU2t
      · exact hU1t
  · have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
    cases hasLiveRef <;> cases cop <;> rcases hr012 with rfl | rfl | rfl
    · exact hC4pf
    · exact hC4bf
    · exact hC4f
    · exact hC1f
    · exact hC2f
    · exact hC3f
    · exact hC4pt
    · exact hC4bt
    · exact hC4t
    · exact hC1t
    · exact hC2t
    · exact hC3t
  · rcases h23 with rfl | rfl
    · exact hC5
    · exact hC6

/-- Under the external TCB assumptions stated in the module header (exclusive
board lock, atomic writes, accurate reads, no concurrent pending transactions,
dependency-ordered removal clearing referencing successors before predecessors,
and eventual storage availability on retry), restarting `pruneArchived` from
ANY reachable on-disk crash cut — covering BOTH compacted and uncompacted runs,
and BOTH unreferenced (`hasLiveReferrer = false`) and referenced
(`hasLiveReferrer = true`, where `clearReferrer` precedes `removeRun`) runs —
converges via a finite sequence of accepted kernel steps to the clean converged
terminal state (`isConverged = true`). -/
theorem arbitrary_cut_restart_converges {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : AP, s = enc x ∧
      ∃ trace : List Event, ∃ sFin : State,
        runTrace p (enc (restartState x)) trace = some sFin ∧
        evalQuery M p sFin isConvergedQuery = some (boolV true) := by
  obtain ⟨_, x, rfl, hrec, hsurv, huncomp, hdel, hord, href, hrunf, hpre, hconv⟩ := reachable_inv h
  refine ⟨x, rfl, ?_⟩
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hrec hsurv huncomp hdel hord href hrunf hpre hconv
  cases ip
  · have ⟨hprw, hcop, hrun, hlr, hr3, _, _⟩ := hconv rfl
    subst_vars
    exact ⟨[], enc ⟨false, true, hr, 3, false, false, false, false, false⟩, rfl, rfl⟩
  · cases run
    · have hcop : cop = false := hord rfl
      have hlr : ref = false := href rfl
      have hprw : prw = true := hdel (Or.inr rfl)
      cases hr
      · have hr3 : rec = 3 := huncomp rfl
        subst_vars
        exact ⟨[⟨"clearIntent", []⟩],
          enc ⟨false, true, false, 3, false, false, false, false, false⟩, rfl, rfl⟩
      · rcases hrunf rfl with rfl | rfl
        · subst_vars
          exact ⟨[⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
            enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
        · subst_vars
          exact ⟨[⟨"clearIntent", []⟩],
            enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
    · cases hr
      · have hr3 : rec = 3 := huncomp rfl
        subst hr3
        cases ref
        · cases cop
          · have hprw : prw = true := hdel (Or.inl rfl)
            subst hprw
            exact ⟨[⟨"removeRun", [boolV false, boolV true]⟩, ⟨"clearIntent", []⟩],
              enc ⟨false, true, false, 3, false, false, false, false, false⟩, rfl, rfl⟩
          · cases prw
            · exact ⟨[⟨"writePruneReceipt", [boolV false, boolV false, boolV false]⟩,
                  ⟨"removeCopies", [boolV true]⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"clearIntent", []⟩],
                enc ⟨false, true, false, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"removeCopies", [boolV true]⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"clearIntent", []⟩],
                enc ⟨false, true, false, 3, false, false, false, false, false⟩, rfl, rfl⟩
        · have hprw : prw = true := by
            cases prw
            · have := hpre rfl; simp at this
            · rfl
          subst hprw
          cases cop
          · exact ⟨[⟨"clearReferrer", []⟩, ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"clearIntent", []⟩],
              enc ⟨false, true, false, 3, false, false, false, false, false⟩, rfl, rfl⟩
          · exact ⟨[⟨"removeCopies", [boolV true]⟩, ⟨"clearReferrer", []⟩,
                ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"clearIntent", []⟩],
              enc ⟨false, true, false, 3, false, false, false, false, false⟩, rfl, rfl⟩
      · have hprw : prw = true := by
          cases prw
          · have := hpre rfl; simp at this
          · rfl
        subst hprw
        have hne3 : rec ≠ 3 := hsurv rfl rfl
        have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
        cases ref
        · cases cop
          · rcases hr012 with rfl | rfl | rfl
            · exact ⟨[⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩,
                  ⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
          · rcases hr012 with rfl | rfl | rfl
            · exact ⟨[⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeCopies", [boolV true]⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"removePrimaryReceipt", [boolV true]⟩, ⟨"removeCopies", [boolV true]⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩,
                  ⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeCopies", [boolV true]⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
        · cases cop
          · rcases hr012 with rfl | rfl | rfl
            · exact ⟨[⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"clearReferrer", []⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"removePrimaryReceipt", [boolV true]⟩, ⟨"clearReferrer", []⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩,
                  ⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"clearReferrer", []⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
          · rcases hr012 with rfl | rfl | rfl
            · exact ⟨[⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeCopies", [boolV true]⟩, ⟨"clearReferrer", []⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"removePrimaryReceipt", [boolV true]⟩, ⟨"removeCopies", [boolV true]⟩,
                  ⟨"clearReferrer", []⟩, ⟨"removeRun", [boolV false, boolV true]⟩,
                  ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩
            · exact ⟨[⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩,
                  ⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                  ⟨"removeCopies", [boolV true]⟩, ⟨"clearReferrer", []⟩,
                  ⟨"removeRun", [boolV false, boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
                enc ⟨false, true, true, 3, false, false, false, false, false⟩, rfl, rfl⟩

/-! ## Non-vacuous reachability witnesses from `initial` -/

/-- Witness 1 (7 steps): compacted happy path reaches dual `(primary, backup)`,
`(copies=false, run=true, backup)`, orphan backup `(run=false, backup)`, and
final converged terminal state (`isConverged = true`). -/
theorem witness_full_prune_reaches_converged (p : Params) :
    ∃ s2 s4 s5 s7 : State,
      Reachable M p s2 ∧ Reachable M p s4 ∧ Reachable M p s5 ∧ Reachable M p s7 ∧
      s2 = enc ⟨true, true, true, 1, true, true, false, false, false⟩ ∧
      s4 = enc ⟨true, true, true, 2, false, true, false, false, false⟩ ∧
      s5 = enc ⟨true, true, true, 2, false, false, false, false, false⟩ ∧
      evalQuery M p s5 isOrphanBackupQuery = some (boolV true) ∧
      s7 = enc ⟨false, true, true, 3, false, false, false, false, false⟩ ∧
      evalQuery M p s7 isConvergedQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨true, false, false, 3, true, true, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, true, true, 0, true, true, false, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV true, boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, true, 1, true, true, false, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, true, 2, true, true, false, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨true, true, true, 2, false, true, false, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨true, true, true, 2, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeRun", [boolV false, boolV true]⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨true, true, true, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeBackupAfterRun", [boolV true]⟩ h5 rfl
  have h7 : Reachable M p (enc ⟨false, true, true, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"clearIntent", []⟩ h6 rfl
  exact ⟨_, _, _, _, h2, h4, h5, h7, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 2 (4 steps): uncompacted archived run (`hadReceipt = false`)
reaches `(receipt=absent, run=true)`, `(copies=false, run=true)`,
`(copies=false, run=false)`, and `isConverged = true` directly from `initial`. -/
theorem witness_uncompacted_prune_reaches_converged (p : Params) :
    ∃ s1 s2 s4 : State,
      Reachable M p s1 ∧ Reachable M p s2 ∧ Reachable M p s4 ∧
      s1 = enc ⟨true, true, false, 3, true, true, false, false, false⟩ ∧
      s2 = enc ⟨true, true, false, 3, false, true, false, false, false⟩ ∧
      s4 = enc ⟨false, true, false, 3, false, false, false, false, false⟩ ∧
      evalQuery M p s4 isConvergedQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨true, false, false, 3, true, true, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, true, false, 3, true, true, false, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV false, boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, false, 3, false, true, false, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, false, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeRun", [boolV false, boolV true]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨false, true, false, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"clearIntent", []⟩ h3 rfl
  exact ⟨_, _, _, h1, h2, h4, rfl, rfl, rfl, rfl⟩

/-- Witness 3 (6 steps): rollback path (`markStuckReplan → restorePrimary →
removeBackupForKept`) restores primary receipt and refuses `clearIntent`. -/
theorem witness_rollback_restores_primary_and_keeps_intent (p : Params) :
    ∃ s6 : State,
      Reachable M p s6 ∧
      s6 = enc ⟨true, true, true, 0, true, true, false, true, true⟩ ∧
      step M p s6 ⟨"clearIntent", []⟩ = none := by
  have h0 : Reachable M p (enc ⟨true, false, false, 3, true, true, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, true, true, 0, true, true, false, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV true, boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, true, 1, true, true, false, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, true, 2, true, true, false, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨true, true, true, 2, true, true, false, true, true⟩) :=
    Reachable.step ⟨"markStuckReplan", []⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨true, true, true, 1, true, true, false, true, true⟩) :=
    Reachable.step ⟨"restorePrimary", [boolV true]⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨true, true, true, 0, true, true, false, true, true⟩) :=
    Reachable.step ⟨"removeBackupForKept", [boolV true]⟩ h5 rfl
  exact ⟨_, h6, rfl, rfl⟩

/-- Witness 4: referenced predecessor (`hasLiveReferrer = true`) is blocked
(`blockedByReferrer = true`, `removeRun = none`), converges once its successor
is removed (`clearReferrer → removeRun → removeBackupAfterRun → clearIntent`),
and preserves primary receipt + predecessor run on successor-failure rollback. -/
theorem witness_referenced_predecessor_order_and_replan (p : Params) :
    ∃ sBlocked sDone sKept : State,
      Reachable M p sBlocked ∧ Reachable M p sDone ∧ Reachable M p sKept ∧
      evalQuery M p sBlocked blockedByReferrerQuery = some (boolV true) ∧
      step M p sBlocked ⟨"removeRun", [boolV true, boolV true]⟩ = none ∧
      step M p sBlocked ⟨"removeRun", [boolV false, boolV true]⟩ = none ∧
      evalQuery M p sDone isConvergedQuery = some (boolV true) ∧
      sKept = enc ⟨true, true, true, 0, false, true, true, true, true⟩ ∧
      step M p sKept ⟨"clearIntent", []⟩ = none := by
  have h0 : Reachable M p (enc ⟨true, false, false, 3, true, true, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, true, true, 0, true, true, true, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false, boolV true, boolV true]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, true, 1, true, true, true, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, true, 2, true, true, true, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨true, true, true, 2, false, true, true, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ h3 rfl
  -- Branch A: successor removed first -> clearReferrer -> removeRun -> converge
  have hA1 : Reachable M p (enc ⟨true, true, true, 2, false, true, false, false, false⟩) :=
    Reachable.step ⟨"clearReferrer", []⟩ h4 rfl
  have hA2 : Reachable M p (enc ⟨true, true, true, 2, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeRun", [boolV false, boolV true]⟩ hA1 rfl
  have hA3 : Reachable M p (enc ⟨true, true, true, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"removeBackupAfterRun", [boolV true]⟩ hA2 rfl
  have hA4 : Reachable M p (enc ⟨false, true, true, 3, false, false, false, false, false⟩) :=
    Reachable.step ⟨"clearIntent", []⟩ hA3 rfl
  -- Branch B: successor failed -> replan marks predecessor stuck and restores primary receipt
  have hB1 : Reachable M p (enc ⟨true, true, true, 2, false, true, true, true, true⟩) :=
    Reachable.step ⟨"markStuckReplan", []⟩ h4 rfl
  have hB2 : Reachable M p (enc ⟨true, true, true, 1, false, true, true, true, true⟩) :=
    Reachable.step ⟨"restorePrimary", [boolV true]⟩ hB1 rfl
  have hB3 : Reachable M p (enc ⟨true, true, true, 0, false, true, true, true, true⟩) :=
    Reachable.step ⟨"removeBackupForKept", [boolV true]⟩ hB2 rfl
  exact ⟨_, _, _, h4, hA4, hB3, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-! ## Proofs for `ArchivePruneGuards` (exhaustive 76-row stateless table) -/

def GuardsInv (p : Params) (s : State) : Prop := G.StateConforms p s

theorem guards_init (p : Params) : GuardsInv p (initial G p) :=
  initial_conforms guards_wellTyped p

theorem guards_step_inv (p : Params) (s s' : State) (e : Event)
    (hi : GuardsInv p s) (hstep : step G p s e = some s') : GuardsInv p s' :=
  step_preserves_conforms hi hstep

def guardsCert : SafetyCert G where
  Inv := GuardsInv
  init := guards_init
  step := guards_step_inv

theorem guards_reachable_inv {p : Params} {s : State} (h : Reachable G p s) : GuardsInv p s :=
  guardsCert.reachable h

def runSettleBackup (validRunID isRegularFile isLink runFileExists runDirExists receiptPresent : Bool) :
    Nat × Bool × Bool :=
  let st := (run G p0 (initial G p0) ⟨"settleBackupEntry", [
    boolV validRunID, boolV isRegularFile, boolV isLink,
    boolV runFileExists, boolV runDirExists, boolV receiptPresent
  ]⟩).1
  let act := match lookup "backupDecision" st with | some (.scalar (.enum i)) => i | _ => 99
  let fail := match lookup "marksFailure" st with | some (.scalar (.bool b)) => b | _ => false
  let stk := match lookup "marksStuck" st with | some (.scalar (.bool b)) => b | _ => false
  (act, fail, stk)

/-- Exact specification of `settleBackupEntry` across all 64 Boolean tuples. -/
theorem settleBackupEntry_spec
    (validRunID isRegularFile isLink runFileExists runDirExists receiptPresent : Bool) :
    runSettleBackup validRunID isRegularFile isLink runFileExists runDirExists receiptPresent =
      if !validRunID then
        (if isLink then (1, true, false) else (0, false, false))
      else if !isRegularFile || isLink then
        (if runFileExists || runDirExists then (3, true, true) else (2, true, false))
      else if runFileExists then
        (if receiptPresent then (5, false, false) else (4, false, false))
      else
        (6, false, false) := by
  cases validRunID <;> cases isRegularFile <;> cases isLink <;>
    cases runFileExists <;> cases runDirExists <;> cases receiptPresent <;> rfl

/-- An invalid-name symlink in `compaction-backups/` ALWAYS records a failure
(`backupDecision = failInvalidLink`, `marksFailure = true`), blocking
`clearPruneIntents`. -/
theorem invalid_link_blocks_clear_intent
    (isRegularFile runFileExists runDirExists receiptPresent : Bool) :
    runSettleBackup false isRegularFile true runFileExists runDirExists receiptPresent =
      (1, true, false) := by
  rw [settleBackupEntry_spec]; rfl

/-- Any valid-run non-regular entry (symlink, directory, FIFO) is NEVER removed,
always records a failure, and marks the run `stuck` whenever either `run.json`
or `runs/<id>` exists. -/
theorem non_regular_valid_backup_never_removed
    (isRegularFile isLink runFileExists runDirExists receiptPresent : Bool)
    (hnonreg : isRegularFile = false ∨ isLink = true) :
    let res := runSettleBackup true isRegularFile isLink runFileExists runDirExists receiptPresent
    res.2.1 = true ∧
    res.1 ≠ 4 ∧ res.1 ≠ 5 ∧ res.1 ≠ 6 ∧
    (res.2.2 = (runFileExists || runDirExists)) := by
  rw [settleBackupEntry_spec]
  cases isRegularFile <;> cases isLink <;> cases runFileExists <;> cases runDirExists <;>
    cases receiptPresent <;> simp_all

/-- `stuckReadGate` aborts before any `pruneReceipt` write or deletion whenever
a `stuck` run was not read by `planPrune`. -/
theorem unreadable_stuck_aborts_before_write (isStuck runRead : Bool) :
    (run G p0 (initial G p0) ⟨"stuckReadGate", [boolV isStuck, boolV runRead]⟩).2 =
      (!isStuck || runRead) := by
  cases isStuck <;> cases runRead <;> rfl

/-- `groupControlGate` permanently exempts every reserved `00000000-*` control
group (including `ResidualControlGroup = "00000000-residual-group"`),
regardless of group-name validity or checkpoint eligibility. -/
theorem reserved_control_group_exempt (validGroupName reservedPrefix checkpointEligible : Bool) :
    (run G p0 (initial G p0) ⟨"groupControlGate",
      [boolV validGroupName, boolV reservedPrefix, boolV checkpointEligible]⟩).2 =
      (validGroupName && !reservedPrefix && checkpointEligible) ∧
    (reservedPrefix = true →
      (run G p0 (initial G p0) ⟨"groupControlGate",
        [boolV validGroupName, boolV reservedPrefix, boolV checkpointEligible]⟩).2 = false) := by
  cases validGroupName <;> cases reservedPrefix <;> cases checkpointEligible <;>
    exact ⟨rfl, fun h => by cases h <;> rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``surviving_run_never_loses_receipt,
  ``deletion_requires_prune_receipt,
  ``removed_run_has_no_live_referrer,
  ``live_referrer_refuses_removeRun,
  ``failed_round_keeps_intent,
  ``txPending_refuses_writePruneReceipt,
  ``referrer_failure_replan_preserves_predecessor,
  ``restart_projection_reachable,
  ``arbitrary_cut_restart_converges,
  ``witness_full_prune_reaches_converged,
  ``witness_uncompacted_prune_reaches_converged,
  ``witness_rollback_restores_primary_and_keeps_intent,
  ``witness_referenced_predecessor_order_and_replan
]

def guardsAudited : List Lean.Name := [
  ``guards_wellTyped,
  ``guards_init,
  ``guards_step_inv,
  ``guards_reachable_inv,
  ``settleBackupEntry_spec,
  ``invalid_link_blocks_clear_intent,
  ``non_regular_valid_backup_never_removed,
  ``unreadable_stuck_aborts_before_write,
  ``reserved_control_group_exempt
]

end KanderFormal.Proofs.ArchivePrune

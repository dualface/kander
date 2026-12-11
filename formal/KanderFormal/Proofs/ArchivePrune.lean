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
   by differential vector replay (`depth := 7` on `ArchivePrune` across 11
   events; exhaustive `depth := 1` over all 76 tuples on `ArchivePruneGuards`)
   and source SHA-256 checks in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/board/prune.go`: exclusive board lock
   serialization (`LockScope{ExclusiveBoard: true}`), no-follow directory
   listing (`fs.ListDirectoryWithLinks`) and regular-file checks, atomic JSON
   replacement (`fs.WriteTextAtomic`), accurate regular-file/directory existence
   reads, and eventual storage/process availability for recovery restarts. -/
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
  receipt : Nat
  copiesPresent : Bool
  runPresent : Bool
  stuck : Bool
  hadFailure : Bool
  deriving DecidableEq

def enc (x : AP) : State :=
  [ ("intentPresent", boolV x.intentPresent),
    ("pruneReceiptWritten", boolV x.pruneReceiptWritten),
    ("receipt", enumV x.receipt),
    ("copiesPresent", boolV x.copiesPresent),
    ("runPresent", boolV x.runPresent),
    ("stuck", boolV x.stuck),
    ("hadFailure", boolV x.hadFailure) ]

/-- Inductive safety invariant for `ArchivePrune`:
1. `receipt < 4`.
2. A surviving run (`runPresent = true`) NEVER loses its compaction receipt
   (`receipt ≠ 3`).
3. Removing copies or the run requires `pruneReceiptWritten = true`.
4. Copies are removed before the run (`runPresent = false → copiesPresent = false`).
5. Once the run is removed (`runPresent = false`), `receipt` can only be
   `backupOnly` (2) or `absent` (3) — never `primary` (0) or `both` (1).
6. Before `pruneReceiptWritten = true`, `receipt` is `primary` (0), `copiesPresent`
   and `runPresent` are both `true`, and `stuck`/`hadFailure` are `false`.
7. Once `intentPresent = false` (converged), `copiesPresent = false`,
   `runPresent = false`, `receipt = absent`, `stuck = false`, `hadFailure = false`. -/
def Good (x : AP) : Prop :=
  x.receipt < 4 ∧
  (x.runPresent = true → x.receipt ≠ 3) ∧
  ((x.copiesPresent = false ∨ x.runPresent = false) → x.pruneReceiptWritten = true) ∧
  (x.runPresent = false → x.copiesPresent = false) ∧
  (x.runPresent = false → x.receipt = 2 ∨ x.receipt = 3) ∧
  (x.pruneReceiptWritten = false →
    x.receipt = 0 ∧ x.copiesPresent = true ∧ x.runPresent = true ∧
    x.stuck = false ∧ x.hadFailure = false) ∧
  (x.intentPresent = false →
    x.pruneReceiptWritten = true ∧ x.copiesPresent = false ∧ x.runPresent = false ∧
    x.receipt = 3 ∧ x.stuck = false ∧ x.hadFailure = false)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : AP, s = enc x ∧ Good x

/-! ## Event step lemmas (fast kernel reduction) -/

theorem step_writePruneReceipt (p : Params) (x : AP) (txPending : Bool) :
    step M p (enc x) ⟨"writePruneReceipt", [boolV txPending]⟩ =
      if x.intentPresent = true ∧ txPending = false then
        some (enc { x with pruneReceiptWritten := true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  cases ip <;> cases txPending <;> rfl

theorem step_backupReceipt (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"backupReceipt", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.runPresent = true ∧ x.receipt = 0 then
        some (enc { x with
          receipt := if ok then 1 else 0,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases run <;> cases ok <;> rfl

theorem step_removePrimaryReceipt (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removePrimaryReceipt", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.runPresent = true ∧ x.receipt = 1 then
        some (enc { x with
          receipt := if ok then 2 else 1,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases run <;> cases ok <;> rfl

theorem step_markStuckReplan (p : Params) (x : AP) :
    step M p (enc x) ⟨"markStuckReplan", []⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.runPresent = true ∧ x.stuck = false then
        some (enc { x with stuck := true, hadFailure := true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  cases ip <;> cases prw <;> cases run <;> cases stk <;> rfl

theorem step_restorePrimary (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"restorePrimary", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.runPresent = true ∧ x.receipt = 2 then
        some (enc { x with
          receipt := if ok then 1 else 2,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases run <;> cases ok <;> rfl

theorem step_removeBackupForKept (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeBackupForKept", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.runPresent = true ∧ x.receipt = 1 then
        some (enc { x with
          receipt := if ok then 0 else 1,
          stuck := if ok then x.stuck else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases run <;> cases ok <;> rfl

theorem step_removeCopies (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeCopies", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.copiesPresent = true ∧ x.runPresent = true ∧ (x.receipt = 2 ∨ x.receipt = 3) then
        some (enc { x with
          copiesPresent := if ok then false else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases cop <;> cases run <;> cases ok <;> rfl

theorem step_removeRun (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeRun", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.pruneReceiptWritten = true ∧ x.stuck = false ∧
         x.copiesPresent = false ∧ x.runPresent = true ∧ (x.receipt = 2 ∨ x.receipt = 3) then
        some (enc { x with
          runPresent := if ok then false else true,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases prw <;> cases stk <;> cases cop <;> cases run <;> cases ok <;> rfl

theorem step_removeBackupAfterRun (p : Params) (x : AP) (hrec : x.receipt < 4) (ok : Bool) :
    step M p (enc x) ⟨"removeBackupAfterRun", [boolV ok]⟩ =
      if x.intentPresent = true ∧ x.runPresent = false ∧ x.receipt = 2 then
        some (enc { x with
          receipt := if ok then 3 else 2,
          hadFailure := if ok then x.hadFailure else true })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases run <;> cases ok <;> rfl

theorem step_clearIntent (p : Params) (x : AP) (hrec : x.receipt < 4) :
    step M p (enc x) ⟨"clearIntent", []⟩ =
      if x.intentPresent = true ∧ x.hadFailure = false ∧ x.stuck = false ∧
         x.copiesPresent = false ∧ x.runPresent = false ∧ x.receipt = 3 then
        some (enc { x with intentPresent := false })
      else none := by
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec
  have h0123 : rec = 0 ∨ rec = 1 ∨ rec = 2 ∨ rec = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;>
    cases ip <;> cases fail <;> cases stk <;> cases cop <;> cases run <;> rfl

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨true, false, 0, true, true, false, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = writePruneReceiptEvent ∨ ev = backupReceiptEvent ∨ ev = removePrimaryReceiptEvent ∨
    ev = markStuckReplanEvent ∨ ev = restorePrimaryEvent ∨ ev = removeBackupForKeptEvent ∨
    ev = removeCopiesEvent ∨ ev = removeRunEvent ∨ ev = removeBackupAfterRunEvent ∨
    ev = clearIntentEvent := by
  simpa [M, archivePruneMachine] using h

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hrec, hsurv, hdel, hord, hrunf, hpre, hconv⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨txp, rfl⟩ := args_b hargs
    dsimp only [writePruneReceiptEvent] at hstep; rw [step_writePruneReceipt] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    refine ⟨_, rfl, hrec, hsurv, by simp, hord, hrunf, by simp, ?_⟩
    intro h; simp [hg.1] at h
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
      · have := hpre hp; omega
      · rfl
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeBackupForKeptEvent] at hstep; rw [step_removeBackupForKept p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hprw : x.pruneReceiptWritten = true := by
      cases hp : x.pruneReceiptWritten
      · have := hpre hp; omega
      · rfl
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeCopiesEvent] at hstep; rw [step_removeCopies p x hrec] at hstep
    split at hstep <;> cases hstep
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeRunEvent] at hstep; rw [step_removeRun p x hrec] at hstep
    split at hstep <;> cases hstep
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeBackupAfterRunEvent] at hstep; rw [step_removeBackupAfterRun p x hrec] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hprw : x.pruneReceiptWritten = true := hdel (Or.inr hg.2.1)
    have hcop : x.copiesPresent = false := hord hg.2.1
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

/-- A surviving run (`runPresent = true`) NEVER loses its compaction receipt
across any reachable sequence of archive-pruning operations (`receipt ≠ absent`
and `receiptReadable = true`). -/
theorem surviving_run_never_loses_receipt {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : AP, s = enc x ∧ (x.runPresent = true → x.receipt ≠ 3 ∧
      evalQuery M p s receiptReadableQuery = some (boolV true)) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  refine ⟨x, rfl, fun hr => ?_⟩
  have hne : x.receipt ≠ 3 := hgood.2.1 hr
  refine ⟨hne, ?_⟩
  have hlt := hgood.1
  cases x with | mk ip prw rec cop run stk fail =>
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
  exact ⟨x, rfl, hgood.2.2.1, hgood.2.2.2.1⟩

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
`writePruneReceipt`. -/
theorem txPending_refuses_writePruneReceipt (p : Params) (x : AP) :
    step M p (enc x) ⟨"writePruneReceipt", [boolV true]⟩ = none := by
  rw [step_writePruneReceipt]; simp

/-! ## Arbitrary crash-cut restart convergence -/

/-- Ephemeral per-round crash-and-restart projection: preserves every persisted
on-disk artifact (`intentPresent`, `pruneReceiptWritten`, `receipt`,
`copiesPresent`, `runPresent`) while resetting in-memory per-round flags
(`stuck := false`, `hadFailure := false`) as `pruneArchived` does at the start
of each new round. -/
def restartState (x : AP) : AP :=
  { x with stuck := false, hadFailure := false }

/-- Multi-step accepted trace in `ArchivePrune`. -/
def runTrace (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runTrace p s' es

/-- Under the external TCB assumptions stated in the module header (exclusive
board lock, atomic writes, accurate reads, no concurrent pending transactions,
and eventual storage availability on retry), restarting `pruneArchived` from
ANY reachable on-disk crash cut converges via a finite sequence of accepted
kernel steps to the clean converged terminal state (`isConverged = true`,
`intentPresent = false`, `copiesPresent = false`, `runPresent = false`,
`receipt = absent`). -/
theorem arbitrary_cut_restart_converges {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : AP, s = enc x ∧
      ∃ trace : List Event, ∃ sFin : State,
        runTrace p (enc (restartState x)) trace = some sFin ∧
        evalQuery M p sFin isConvergedQuery = some (boolV true) := by
  obtain ⟨_, x, rfl, hrec, hsurv, hdel, hord, hrunf, hpre, hconv⟩ := reachable_inv h
  refine ⟨x, rfl, ?_⟩
  cases x with | mk ip prw rec cop run stk fail =>
  simp only at hrec hsurv hdel hord hrunf hpre hconv
  cases ip
  · have ⟨hprw, hcop, hrun, hr3, _, _⟩ := hconv rfl
    subst_vars
    exact ⟨[], enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
  · cases run
    · have hcop : cop = false := hord rfl
      have hprw : prw = true := hdel (Or.inr rfl)
      rcases hrunf rfl with rfl | rfl
      · subst_vars
        exact ⟨[⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
          enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
      · subst_vars
        exact ⟨[⟨"clearIntent", []⟩],
          enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
    · have hne3 : rec ≠ 3 := hsurv rfl
      have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
      cases cop
      · have hprw : prw = true := hdel (Or.inl rfl)
        subst hprw
        rcases hr012 with rfl | rfl | rfl
        · exact ⟨[⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
              ⟨"removeRun", [boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
            enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
        · exact ⟨[⟨"removePrimaryReceipt", [boolV true]⟩,
              ⟨"removeRun", [boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
            enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
        · exact ⟨[⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩,
              ⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
              ⟨"removeRun", [boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
            enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
      · cases prw
        · have ⟨hr0, _, _, _, _⟩ := hpre rfl
          subst hr0
          exact ⟨[⟨"writePruneReceipt", [boolV false]⟩, ⟨"backupReceipt", [boolV true]⟩,
              ⟨"removePrimaryReceipt", [boolV true]⟩, ⟨"removeCopies", [boolV true]⟩,
              ⟨"removeRun", [boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
            enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
        · rcases hr012 with rfl | rfl | rfl
          · exact ⟨[⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                ⟨"removeCopies", [boolV true]⟩, ⟨"removeRun", [boolV true]⟩,
                ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
              enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
          · exact ⟨[⟨"removePrimaryReceipt", [boolV true]⟩, ⟨"removeCopies", [boolV true]⟩,
                ⟨"removeRun", [boolV true]⟩, ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
              enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩
          · exact ⟨[⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩,
                ⟨"backupReceipt", [boolV true]⟩, ⟨"removePrimaryReceipt", [boolV true]⟩,
                ⟨"removeCopies", [boolV true]⟩, ⟨"removeRun", [boolV true]⟩,
                ⟨"removeBackupAfterRun", [boolV true]⟩, ⟨"clearIntent", []⟩],
              enc ⟨false, true, 3, false, false, false, false⟩, rfl, rfl⟩

/-! ## Non-vacuous reachability witnesses from `initial` -/

/-- Witness 1 (7 steps): full happy path reaches dual `(primary, backup)`,
`(copies=false, run=true, backup)`, orphan backup `(run=false, backup)`, and
final converged terminal state (`isConverged = true`). -/
theorem witness_full_prune_reaches_converged (p : Params) :
    ∃ s2 s4 s5 s7 : State,
      Reachable M p s2 ∧ Reachable M p s4 ∧ Reachable M p s5 ∧ Reachable M p s7 ∧
      s2 = enc ⟨true, true, 1, true, true, false, false⟩ ∧
      s4 = enc ⟨true, true, 2, false, true, false, false⟩ ∧
      s5 = enc ⟨true, true, 2, false, false, false, false⟩ ∧
      evalQuery M p s5 isOrphanBackupQuery = some (boolV true) ∧
      s7 = enc ⟨false, true, 3, false, false, false, false⟩ ∧
      evalQuery M p s7 isConvergedQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨true, false, 0, true, true, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, true, 0, true, true, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, 1, true, true, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, 2, true, true, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨true, true, 2, false, true, false, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨true, true, 2, false, false, false, false⟩) :=
    Reachable.step ⟨"removeRun", [boolV true]⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨true, true, 3, false, false, false, false⟩) :=
    Reachable.step ⟨"removeBackupAfterRun", [boolV true]⟩ h5 rfl
  have h7 : Reachable M p (enc ⟨false, true, 3, false, false, false, false⟩) :=
    Reachable.step ⟨"clearIntent", []⟩ h6 rfl
  exact ⟨_, _, _, _, h2, h4, h5, h7, rfl, rfl, rfl, rfl, rfl, rfl⟩

/-- Witness 2 (6 steps): rollback path (`markStuckReplan → restorePrimary →
removeBackupForKept`) restores primary receipt and refuses `clearIntent`. -/
theorem witness_rollback_restores_primary_and_keeps_intent (p : Params) :
    ∃ s6 : State,
      Reachable M p s6 ∧
      s6 = enc ⟨true, true, 0, true, true, true, true⟩ ∧
      step M p s6 ⟨"clearIntent", []⟩ = none := by
  have h0 : Reachable M p (enc ⟨true, false, 0, true, true, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, true, 0, true, true, false, false⟩) :=
    Reachable.step ⟨"writePruneReceipt", [boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, 1, true, true, false, false⟩) :=
    Reachable.step ⟨"backupReceipt", [boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, 2, true, true, false, false⟩) :=
    Reachable.step ⟨"removePrimaryReceipt", [boolV true]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨true, true, 2, true, true, true, true⟩) :=
    Reachable.step ⟨"markStuckReplan", []⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨true, true, 1, true, true, true, true⟩) :=
    Reachable.step ⟨"restorePrimary", [boolV true]⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨true, true, 0, true, true, true, true⟩) :=
    Reachable.step ⟨"removeBackupForKept", [boolV true]⟩ h5 rfl
  exact ⟨_, h6, rfl, rfl⟩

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
  ``failed_round_keeps_intent,
  ``txPending_refuses_writePruneReceipt,
  ``arbitrary_cut_restart_converges,
  ``witness_full_prune_reaches_converged,
  ``witness_rollback_restores_primary_and_keeps_intent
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

import KanderFormal.Machines.ReviewCompaction
import KanderFormal.Machines.CompactionGuards
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for review run compaction (`Machines.ReviewCompaction`), its
preflight/receipt guards (`Machines.CompactionGuards`), and arbitrary finite
predecessor-graph transitive closure and successor lock-chain coverage
(`internal/board/compaction.go`, `compaction_receipt.go`, `internal/server/gc.go`).

External Trusted Computing Base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by differential vector replay (`depth := 6` on `ReviewCompaction` across 12
   events; exhaustive `depth := 1` over all 44 tuples on `CompactionGuards`)
   and source SHA-256 checks in `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/board/{compaction,compaction_receipt}.go`:
   exclusive board lock and non-blocking review-run execution lock serialization,
   atomic JSON replacement (`writeJSON`/`fs.WriteTextAtomic`), no-follow regular
   file reads/removals, accurate board/timestamp scans, and eventual storage
   availability for recovery restarts. -/
namespace KanderFormal.Proofs.ReviewCompaction

open KanderFormal KanderFormal.Machines.ReviewCompaction
open KanderFormal.Proofs.Scalar

private abbrev M := reviewCompactionMachine
private abbrev G := KanderFormal.Machines.CompactionGuards.compactionGuardsMachine
private def p0 : Params := fun _ => 0

theorem wellTyped : M.wellTyped = true := by decide
theorem guards_wellTyped : G.wellTyped = true := by decide

/-! ## Decoded state and inductive invariant of `ReviewCompaction` -/

structure RC where
  baseEvaluated : Bool
  lockChecked : Bool
  c1RunFinal : Bool
  c2Published : Bool
  c3BatchClosed : Bool
  c4MembersFinal : Bool
  c5GroupSettled : Bool
  c6Retention : Bool
  c7RunLock : Bool
  c8Successor : Bool
  c9Removal : Bool
  receiptWritten : Bool
  copiesRemoved : Bool
  controlRemoved : Bool
  deriving DecidableEq

def enc (x : RC) : State :=
  [ ("baseEvaluated", boolV x.baseEvaluated),
    ("lockChecked", boolV x.lockChecked),
    ("condRunFinal", boolV x.c1RunFinal),
    ("condPublished", boolV x.c2Published),
    ("condBatchClosed", boolV x.c3BatchClosed),
    ("condMembersFinal", boolV x.c4MembersFinal),
    ("condGroupSettled", boolV x.c5GroupSettled),
    ("condRetention", boolV x.c6Retention),
    ("condRunLock", boolV x.c7RunLock),
    ("condSuccessor", boolV x.c8Successor),
    ("condRemoval", boolV x.c9Removal),
    ("receiptWritten", boolV x.receiptWritten),
    ("copiesRemoved", boolV x.copiesRemoved),
    ("controlRemoved", boolV x.controlRemoved) ]

def rcBaseSix (x : RC) : Bool :=
  x.c1RunFinal && x.c2Published && x.c3BatchClosed &&
  x.c4MembersFinal && x.c5GroupSettled && x.c6Retention

def rcAllNine (x : RC) : Bool :=
  x.baseEvaluated && x.lockChecked && rcBaseSix x &&
  x.c7RunLock && x.c8Successor && x.c9Removal

/-- Inductive safety invariant for `ReviewCompaction`:
1. No file removal (card copies or control files) ever occurs without a
   persisted compaction receipt (`copiesRemoved = true → receiptWritten = true`).
2. Control files are never removed before card copies
   (`controlRemoved = true → copiesRemoved = true`).
3. Lock/target checks only occur after base conditions 1–6 and 8 hold. -/
def Good (x : RC) : Prop :=
  (x.copiesRemoved = true → x.receiptWritten = true) ∧
  (x.controlRemoved = true → x.copiesRemoved = true) ∧
  (x.lockChecked = true → x.baseEvaluated = true ∧ rcBaseSix x = true ∧ x.c8Successor = true)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : RC, s = enc x ∧ Good x

/-! ## Event step lemmas (fast kernel reduction) -/

theorem step_evalBase (p : Params) (x : RC) (c1 c2 c3 c4 c5 c6 : Bool) :
    step M p (enc x) ⟨"evalBase", [boolV c1, boolV c2, boolV c3, boolV c4, boolV c5, boolV c6]⟩ =
      if x.baseEvaluated = false then
        some (enc { x with
          baseEvaluated := true, lockChecked := false,
          c1RunFinal := c1, c2Published := c2, c3BatchClosed := c3,
          c4MembersFinal := c4, c5GroupSettled := c5, c6Retention := c6,
          c7RunLock := false, c8Successor := true, c9Removal := false })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be <;> rfl

theorem step_markSuccessorUnsettled (p : Params) (x : RC) :
    step M p (enc x) ⟨"markSuccessorUnsettled", []⟩ =
      if x.baseEvaluated = true ∧ x.c8Successor = true ∧ x.lockChecked = false then
        some (enc { x with c8Successor := false })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be <;> cases b8 <;> cases lc <;> rfl

theorem step_checkLockAndTargets (p : Params) (x : RC) (lockFree targetsValid : Bool) :
    step M p (enc x) ⟨"checkLockAndTargets", [boolV lockFree, boolV targetsValid]⟩ =
      if x.baseEvaluated = true ∧ x.lockChecked = false ∧ rcBaseSix x = true ∧ x.c8Successor = true then
        some (enc { x with lockChecked := true, c7RunLock := lockFree, c9Removal := targetsValid })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be; · rfl
  cases lc
  · cases b1; · rfl
    cases b2; · rfl
    cases b3; · rfl
    cases b4; · rfl
    cases b5; · rfl
    cases b6; · rfl
    cases b8 <;> rfl
  · rfl

theorem step_writeReceipt (p : Params) (x : RC) (txPending dryRun : Bool) :
    step M p (enc x) ⟨"writeReceipt", [boolV txPending, boolV dryRun]⟩ =
      if rcAllNine x = true ∧ txPending = false ∧ dryRun = false then
        some (enc { x with receiptWritten := true })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be; · rfl
  cases lc; · rfl
  cases b1; · rfl
  cases b2; · rfl
  cases b3; · rfl
  cases b4; · rfl
  cases b5; · rfl
  cases b6; · rfl
  cases b7; · rfl
  cases b8; · rfl
  cases b9; · rfl
  cases txPending <;> cases dryRun <;> rfl

theorem step_removeCopies (p : Params) (x : RC) (ok : Bool) :
    step M p (enc x) ⟨"removeCopies", [boolV ok]⟩ =
      if rcAllNine x = true ∧ x.receiptWritten = true ∧ x.copiesRemoved = false then
        some (enc { x with copiesRemoved := ok, c9Removal := ok })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be; · rfl
  cases lc; · rfl
  cases b1; · rfl
  cases b2; · rfl
  cases b3; · rfl
  cases b4; · rfl
  cases b5; · rfl
  cases b6; · rfl
  cases b7; · rfl
  cases b8; · rfl
  cases b9; · rfl
  cases rw; · rfl
  cases cr
  · cases ok <;> rfl
  · rfl

theorem step_removeControl (p : Params) (x : RC) (ok : Bool) :
    step M p (enc x) ⟨"removeControl", [boolV ok]⟩ =
      if rcAllNine x = true ∧ x.receiptWritten = true ∧ x.copiesRemoved = true ∧ x.controlRemoved = false then
        some (enc { x with controlRemoved := ok, c9Removal := ok })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be; · rfl
  cases lc; · rfl
  cases b1; · rfl
  cases b2; · rfl
  cases b3; · rfl
  cases b4; · rfl
  cases b5; · rfl
  cases b6; · rfl
  cases b7; · rfl
  cases b8; · rfl
  cases b9; · rfl
  cases rw; · rfl
  cases cr; · rfl
  cases ct
  · cases ok <;> rfl
  · rfl

theorem step_restartRound (p : Params) (x : RC) :
    step M p (enc x) ⟨"restartRound", []⟩ =
      if x.baseEvaluated = true then
        some (enc { x with
          baseEvaluated := false, lockChecked := false,
          c1RunFinal := false, c2Published := false, c3BatchClosed := false,
          c4MembersFinal := false, c5GroupSettled := false, c6Retention := false,
          c7RunLock := false, c8Successor := false, c9Removal := false })
      else none := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be <;> rfl

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p,
    ⟨false, false, false, false, false, false, false, false, false, false, false, false, false, false⟩,
    rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = evalBaseEvent ∨ ev = markSuccessorUnsettledEvent ∨ ev = checkLockAndTargetsEvent ∨
    ev = writeReceiptEvent ∨ ev = removeCopiesEvent ∨ ev = removeControlEvent ∨
    ev = restartRoundEvent := by
  simpa [M, reviewCompactionMachine] using h

private theorem args_2b {p : Params} {n1 n2 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2] vs = some args) :
    ∃ b1 b2, vs = [boolV b1, boolV b2] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2], _ => exact ⟨b1, b2, rfl⟩

private theorem args_6b {p : Params} {n1 n2 n3 n4 n5 n6 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3, boolArg n4, boolArg n5, boolArg n6] vs = some args) :
    ∃ b1 b2 b3 b4 b5 b6, vs = [boolV b1, boolV b2, boolV b3, boolV b4, boolV b5, boolV b6] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by
    intro d hd; simp [boolArg] at hd
    rcases hd with rfl | rfl | rfl | rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3, b4, b5, b6], _ => exact ⟨b1, b2, b3, b4, b5, b6, rfl⟩

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hcop, hctl, hlc⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨c1, c2, c3, c4, c5, c6, rfl⟩ := args_6b hargs
    dsimp only [evalBaseEvent] at hstep; rw [step_evalBase] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, hcop, hctl, by simp⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [markSuccessorUnsettledEvent] at hstep; rw [step_markSuccessorUnsettled] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    refine ⟨_, rfl, hcop, hctl, by intro h; simp [hg.2.2] at h⟩
  · obtain ⟨lf, tv, rfl⟩ := args_2b hargs
    dsimp only [checkLockAndTargetsEvent] at hstep; rw [step_checkLockAndTargets] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    refine ⟨_, rfl, hcop, hctl, fun _ => ⟨hg.1, hg.2.2.1, hg.2.2.2⟩⟩
  · obtain ⟨txp, dr, rfl⟩ := args_2b hargs
    dsimp only [writeReceiptEvent] at hstep; rw [step_writeReceipt] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, by simp, hctl, hlc⟩
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeCopiesEvent] at hstep; rw [step_removeCopies] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    cases ok
    · refine ⟨_, rfl, by simp, fun hc => absurd (hctl hc) (by simp [hg.2.2]), hlc⟩
    · refine ⟨_, rfl, fun _ => hg.2.1, by simp, hlc⟩
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeControlEvent] at hstep; rw [step_removeControl] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    cases ok
    · refine ⟨_, rfl, hcop, by simp, hlc⟩
    · refine ⟨_, rfl, hcop, fun _ => hg.2.2.1, hlc⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [restartRoundEvent] at hstep; rw [step_restartRound] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, hcop, hctl, by simp⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety corollaries of `ReviewCompaction` -/

/-- No card copy or control file is ever removed without a persisted compaction
receipt (`receiptWritten = true`). -/
theorem no_removal_without_receipt {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : RC, s = enc x ∧
      (x.copiesRemoved = true → x.receiptWritten = true) ∧
      (x.controlRemoved = true → x.receiptWritten = true) := by
  obtain ⟨_, x, rfl, hcop, hctl, _⟩ := reachable_inv h
  exact ⟨x, rfl, hcop, fun hc => hcop (hctl hc)⟩

/-- Control files (`originals`, `inputs`, `staging`) are strictly removed after
card copies (`copiesRemoved = true`). -/
theorem control_after_copies {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : RC, s = enc x ∧ (x.controlRemoved = true → x.copiesRemoved = true) := by
  obtain ⟨_, x, rfl, _, hctl, _⟩ := reachable_inv h
  exact ⟨x, rfl, hctl⟩

/-- `writeReceipt` is accepted IF AND ONLY IF all 9 `CompactionCondition`s hold,
`txPending = false`, and `dryRun = false`. -/
theorem all_nine_conditions_required_before_write_receipt (p : Params) (x : RC)
    (txPending dryRun : Bool) :
    (step M p (enc x) ⟨"writeReceipt", [boolV txPending, boolV dryRun]⟩).isSome = true ↔
      (x.baseEvaluated = true ∧ x.lockChecked = true ∧
       x.c1RunFinal = true ∧ x.c2Published = true ∧ x.c3BatchClosed = true ∧
       x.c4MembersFinal = true ∧ x.c5GroupSettled = true ∧ x.c6Retention = true ∧
       x.c7RunLock = true ∧ x.c8Successor = true ∧ x.c9Removal = true ∧
       txPending = false ∧ dryRun = false) := by
  rw [step_writeReceipt]
  by_cases h : rcAllNine x = true ∧ txPending = false ∧ dryRun = false
  · simp only [h, and_self, ite_true, Option.isSome_some, true_iff]
    simp only [rcAllNine, rcBaseSix, Bool.and_eq_true] at h
    exact ⟨h.1.1.1.1.1.1, h.1.1.1.1.1.2, h.1.1.1.1.2.1.1.1.1.1, h.1.1.1.1.2.1.1.1.1.2,
      h.1.1.1.1.2.1.1.1.2, h.1.1.1.1.2.1.1.2, h.1.1.1.1.2.1.2, h.1.1.1.1.2.2,
      h.1.1.1.2, h.1.1.2, h.1.2, trivial⟩
  · simp only [h, ite_false, Option.isSome_none, Bool.false_eq_true, false_iff]
    intro hr
    apply h
    obtain ⟨hbe, hlc, h1, h2, h3, h4, h5, h6, h7, h8, h9, htx, hdr⟩ := hr
    simp [rcAllNine, rcBaseSix, hbe, hlc, h1, h2, h3, h4, h5, h6, h7, h8, h9, htx, hdr]

/-- `DryRun` (`dryRun = true`) and `txPending = true` NEVER write a compaction
receipt. -/
theorem dryRun_never_mutates (p : Params) (x : RC) :
    (∀ txPending, step M p (enc x) ⟨"writeReceipt", [boolV txPending, boolV true]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"writeReceipt", [boolV true, boolV dryRun]⟩ = none) := by
  constructor
  · intro _; rw [step_writeReceipt]; simp
  · intro _; rw [step_writeReceipt]; simp

/-- Exact characterization of the `gcProtective` subset (`{1, 2, 3, 7, 9}` vs
normal-operation `{4, 5, 6, 8}` in `internal/server/gc.go:172, 195`):
`isProtectiveOnly` is true iff `baseEvaluated` holds, ALL normal conditions
`{4, 5, 6, 8}` hold, and at least one protective condition `{1, 2, 3}` (or
`{7, 9}` once `lockChecked = true`) failed. -/
theorem protective_subset_exact (p : Params) (x : RC) :
    evalQuery M p (enc x) isProtectiveOnlyQuery =
      some (boolV (
        x.baseEvaluated &&
        (x.c4MembersFinal && x.c5GroupSettled && x.c6Retention && x.c8Successor) &&
        (!x.c1RunFinal || !x.c2Published || !x.c3BatchClosed ||
          (x.lockChecked && (!x.c7RunLock || !x.c9Removal))))) := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be; · rfl
  cases b4; · rfl
  cases b5; · rfl
  cases b6; · rfl
  cases b8; · rfl
  cases b1; · rfl
  cases b2; · rfl
  cases b3; · rfl
  cases lc; · rfl
  cases b7 <;> cases b9 <;> rfl

/-! ## Arbitrary three-cut restart convergence -/

def runTrace (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runTrace p s' es

private def fullEval (x : RC) : List Event :=
  (if x.baseEvaluated then [⟨"restartRound", []⟩] else []) ++
  [ ⟨"evalBase", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩,
    ⟨"checkLockAndTargets", [boolV true, boolV true]⟩,
    ⟨"writeReceipt", [boolV false, boolV false]⟩ ]

private theorem runTrace_append (p : Params) (s : State) (t1 t2 : List Event) :
    runTrace p s (t1 ++ t2) = (runTrace p s t1).bind (fun s' => runTrace p s' t2) := by
  induction t1 generalizing s with
  | nil => rfl
  | cons e es ih =>
    simp only [List.cons_append, runTrace]
    cases step M p s e with
    | none => rfl
    | some s' => exact ih s'

private theorem runTrace_fullEval (p : Params) (x : RC) :
    runTrace p (enc x) (fullEval x) =
      some (enc ⟨true, true, true, true, true, true, true, true, true, true, true,
        true, x.copiesRemoved, x.controlRemoved⟩) := by
  cases x with | mk be lc b1 b2 b3 b4 b5 b6 b7 b8 b9 rw cr ct =>
  cases be <;> rfl

/-- Under the external TCB assumptions stated in the module header (exclusive
board lock, free execution locks, valid targets, no pending transactions, and
eventual storage availability), restarting `CompactReviewRuns` from ANY
reachable crash cut (before receipt, after `"receipts"`, after `"copies"`,
after failed removal, or after `"control"`) converges via a finite sequence of
accepted kernel steps to `isCompactedDone = true`. -/
theorem arbitrary_cut_restart_converges {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : RC, s = enc x ∧
      ∃ trace : List Event, ∃ sFin : State,
        runTrace p (enc x) trace = some sFin ∧
        evalQuery M p sFin isCompactedDoneQuery = some (boolV true) := by
  obtain ⟨_, x, rfl, hcop, hctl, _⟩ := reachable_inv h
  refine ⟨x, rfl, ?_⟩
  cases hc : x.copiesRemoved
  · have hct : x.controlRemoved = false := by
      cases h2 : x.controlRemoved
      · rfl
      · exact absurd (hctl h2) (by simp [hc])
    refine ⟨fullEval x ++ [⟨"removeCopies", [boolV true]⟩, ⟨"removeControl", [boolV true]⟩],
      enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, true, true⟩, ?_, rfl⟩
    rw [runTrace_append, runTrace_fullEval, hc, hct]
    rfl
  · cases hct : x.controlRemoved
    · refine ⟨fullEval x ++ [⟨"removeControl", [boolV true]⟩],
        enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, true, true⟩, ?_, rfl⟩
      rw [runTrace_append, runTrace_fullEval, hc, hct]
      rfl
    · have hrw : x.receiptWritten = true := hcop hc
      refine ⟨[], enc x, rfl, ?_⟩
      cases x; simp only at hrw hc hct; subst hrw hc hct; rfl

/-! ## Non-vacuous reachability witnesses from `initial` -/

/-- Witness 1 (5 steps): complete 5-step compaction path reaches `isCompactedDone = true`. -/
theorem witness_5step_compaction_done (p : Params) :
    ∃ s3 s4 s5 : State,
      Reachable M p s3 ∧ Reachable M p s4 ∧ Reachable M p s5 ∧
      s3 = enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, false, false⟩ ∧
      s4 = enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, true, false⟩ ∧
      s5 = enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, true, true⟩ ∧
      evalQuery M p s5 isCompactedDoneQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨false, false, false, false, false, false, false, false, false, false, false, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨true, false, true, true, true, true, true, true, false, true, false, false, false, false⟩) :=
    Reachable.step ⟨"evalBase", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨true, true, true, true, true, true, true, true, true, true, true, false, false, false⟩) :=
    Reachable.step ⟨"checkLockAndTargets", [boolV true, boolV true]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, false, false⟩) :=
    Reachable.step ⟨"writeReceipt", [boolV false, boolV false]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, true, false⟩) :=
    Reachable.step ⟨"removeCopies", [boolV true]⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨true, true, true, true, true, true, true, true, true, true, true, true, true, true⟩) :=
    Reachable.step ⟨"removeControl", [boolV true]⟩ h4 rfl
  exact ⟨_, _, _, h3, h4, h5, rfl, rfl, rfl, rfl⟩

/-! ## Arbitrary finite predecessor-graph transitive closure & lock-chain proofs -/

section PredecessorGraph

variable {N : Nat}

/-- `SuccChain prev s r` holds when `s` is `r` or follows `PreviousRunID` links
(directly or transitively) to `r`. -/
inductive SuccChain (prev : Fin N → Option (Fin N)) : Fin N → Fin N → Prop where
  | refl (r : Fin N) : SuccChain prev r r
  | step {s p r : Fin N} : prev s = some p → SuccChain prev p r → SuccChain prev s r

theorem SuccChain.trans {prev : Fin N → Option (Fin N)} {a b c : Fin N}
    (h1 : SuccChain prev a b) (h2 : SuccChain prev b c) : SuccChain prev a c := by
  induction h1 with
  | refl => exact h2
  | step h _ ih => exact SuccChain.step h (ih h2)

/-- One edge update matching `compaction.go:541-545`. -/
def applyPredEdge (prev : Fin N → Option (Fin N)) (id : Fin N)
    (st : (Fin N → Bool) × Bool) : (Fin N → Bool) × Bool :=
  match prev id with
  | some p =>
    if !st.1 id && st.1 p then
      (fun x => if x = p then false else st.1 x, true)
    else st
  | none => st

def sweepPredEdges (prev : Fin N → Option (Fin N)) :
    List (Fin N) → (Fin N → Bool) × Bool → (Fin N → Bool) × Bool
  | [], st => st
  | id :: rest, st => sweepPredEdges prev rest (applyPredEdge prev id st)

/-- One full fixpoint sweep matching `compaction.go:538-547`. -/
def predClosureRound (prev : Fin N → Option (Fin N)) (settled : Fin N → Bool) :
    (Fin N → Bool) × Bool :=
  sweepPredEdges prev (List.finRange N) (settled, false)

/-- Iterates `predClosureRound` up to `k` rounds, stopping when `changed = false`. -/
def predClosureIter (k : Nat) (prev : Fin N → Option (Fin N)) (settled : Fin N → Bool) :
    Fin N → Bool :=
  match k with
  | 0 => settled
  | k' + 1 =>
    let res := predClosureRound prev settled
    if res.2 then predClosureIter k' prev res.1 else res.1

private def trueCount (f : Fin N → Bool) : Nat :=
  ((List.finRange N).filter f).length

private theorem filter_length_le {α : Type} (l : List α) (f : α → Bool) :
    (l.filter f).length ≤ l.length := by
  induction l with
  | nil => simp
  | cons a t ih =>
    simp only [List.filter]
    cases hfa : f a <;> simp <;> omega

private theorem filter_length_mono {α : Type} (l : List α) (f g : α → Bool)
    (h : ∀ x, g x = true → f x = true) :
    (l.filter g).length ≤ (l.filter f).length := by
  induction l with
  | nil => simp
  | cons a t ih =>
    simp only [List.filter]
    cases hg : g a
    · cases hf : f a <;> simp <;> omega
    · rw [h a hg]; simp; omega

private theorem filter_length_strict {α : Type} [DecidableEq α] (l : List α) (f : α → Bool) (p : α)
    (hmem : p ∈ l) (hp : f p = true) :
    (l.filter (fun x => if x = p then false else f x)).length < (l.filter f).length := by
  induction l with
  | nil => cases hmem
  | cons a t ih =>
    simp only [List.filter]
    by_cases hap : a = p
    · subst hap
      simp only [ite_true, hp, List.length_cons]
      have hle := filter_length_mono t f (fun x => if x = a then false else f x) (by
        intro x hx; by_cases hxa : x = a <;> simp_all)
      omega
    · simp only [hap, ite_false]
      have hmem' : p ∈ t := by
        rcases List.mem_cons.mp hmem with rfl | ht
        · exact absurd rfl hap
        · exact ht
      have hlt := ih hmem'
      cases hfa : f a
      · exact hlt
      · simp only [List.length_cons]; omega

private theorem trueCount_le (f : Fin N → Bool) : trueCount f ≤ N := by
  simpa [trueCount, List.length_finRange] using filter_length_le (List.finRange N) f

private theorem applyPredEdge_deflationary (prev : Fin N → Option (Fin N)) (id : Fin N)
    (st : (Fin N → Bool) × Bool) :
    (∀ x, (applyPredEdge prev id st).1 x = true → st.1 x = true) ∧
    (st.2 = true → (applyPredEdge prev id st).2 = true) ∧
    trueCount (applyPredEdge prev id st).1 ≤ trueCount st.1 ∧
    (st.2 = false → (applyPredEdge prev id st).2 = true →
      trueCount (applyPredEdge prev id st).1 < trueCount st.1) := by
  unfold applyPredEdge
  cases hprev : prev id with
  | none => exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
  | some p =>
    cases hid : st.1 id <;> cases hp : st.1 p
    · simp only [Bool.not_false, hp, Bool.and_false, Bool.false_eq_true, ite_false]
      exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
    · simp only [Bool.not_false, hp, Bool.and_true, ite_true]
      refine ⟨?_, fun _ => trivial, ?_, fun _ _ => ?_⟩
      · intro x hx; by_cases hxp : x = p <;> simp_all
      · exact Nat.le_of_lt (filter_length_strict (List.finRange N) st.1 p (List.mem_finRange p) hp)
      · exact filter_length_strict (List.finRange N) st.1 p (List.mem_finRange p) hp
    · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]
      exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
    · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]
      exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩

private theorem sweepPredEdges_props (prev : Fin N → Option (Fin N)) (l : List (Fin N))
    (st : (Fin N → Bool) × Bool) :
    (∀ x, (sweepPredEdges prev l st).1 x = true → st.1 x = true) ∧
    (st.2 = true → (sweepPredEdges prev l st).2 = true) ∧
    trueCount (sweepPredEdges prev l st).1 ≤ trueCount st.1 ∧
    (st.2 = false → (sweepPredEdges prev l st).2 = true →
      trueCount (sweepPredEdges prev l st).1 < trueCount st.1) := by
  induction l generalizing st with
  | nil =>
    simp only [sweepPredEdges]
    exact ⟨fun _ h => h, fun h => h, Nat.le_refl _, fun h0 h1 => by rw [h0] at h1; cases h1⟩
  | cons id rest ih =>
    simp only [sweepPredEdges]
    have ⟨hd1, hc1, hle1, hlt1⟩ := applyPredEdge_deflationary prev id st
    have ⟨hd2, hc2, hle2, hlt2⟩ := ih (applyPredEdge prev id st)
    refine ⟨fun x hx => hd1 x (hd2 x hx), fun h => hc2 (hc1 h), Nat.le_trans hle2 hle1, ?_⟩
    intro h0 hchg
    cases hmid : (applyPredEdge prev id st).2
    · exact Nat.lt_of_lt_of_le (hlt2 hmid hchg) hle1
    · exact Nat.lt_of_le_of_lt hle2 (hlt1 h0 hmid)

private theorem sweepPredEdges_unchanged_closed (prev : Fin N → Option (Fin N)) (l : List (Fin N))
    (settled : Fin N → Bool)
    (hunch : (sweepPredEdges prev l (settled, false)).2 = false) :
    (sweepPredEdges prev l (settled, false)).1 = settled ∧
    ∀ id ∈ l, ∀ p, prev id = some p → settled id = false → settled p = false := by
  induction l with
  | nil => exact ⟨rfl, by simp⟩
  | cons id rest ih =>
    simp only [sweepPredEdges] at hunch ⊢
    have hmid : (applyPredEdge prev id (settled, false)).2 = false := by
      cases h : (applyPredEdge prev id (settled, false)).2
      · rfl
      · have := (sweepPredEdges_props prev rest (applyPredEdge prev id (settled, false))).2.1 h
        simp [this] at hunch
    have hstep_eq : applyPredEdge prev id (settled, false) = (settled, false) ∧
        ∀ p, prev id = some p → settled id = false → settled p = false := by
      unfold applyPredEdge at hmid ⊢
      cases hprev : prev id with
      | none => exact ⟨rfl, by simp⟩
      | some p =>
        cases hid : settled id <;> cases hp : settled p <;> simp_all
    rw [hstep_eq.1] at hunch ⊢
    have ⟨heq, hall⟩ := ih hunch
    refine ⟨heq, fun x hx p hpx hxf => ?_⟩
    rcases List.mem_cons.mp hx with rfl | ht
    · exact hstep_eq.2 p hpx hxf
    · exact hall x ht p hpx hxf

private theorem applyPredEdge_preserves_chain_clean (prev : Fin N → Option (Fin N))
    (base : Fin N → Bool) (id : Fin N) (st : (Fin N → Bool) × Bool)
    (hinv : ∀ r, (∀ s, SuccChain prev s r → base s = true) → st.1 r = true) :
    ∀ r, (∀ s, SuccChain prev s r → base s = true) → (applyPredEdge prev id st).1 r = true := by
  intro r hclean
  unfold applyPredEdge
  cases hprev : prev id with
  | none => exact hinv r hclean
  | some p =>
    cases hid : st.1 id <;> cases hp : st.1 p
    · simp only [Bool.not_false, hp, Bool.and_false, Bool.false_eq_true, ite_false]
      exact hinv r hclean
    · simp only [Bool.not_false, hp, Bool.and_true, ite_true]
      by_cases hrp : r = p
      · subst hrp
        have hid_clean : ∀ s, SuccChain prev s id → base s = true :=
          fun s hs => hclean s (SuccChain.trans hs (SuccChain.step hprev (SuccChain.refl r)))
        have := hinv id hid_clean
        simp [hid] at this
      · simp [hrp, hinv r hclean]
    · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]
      exact hinv r hclean
    · simp only [Bool.not_true, Bool.false_and, Bool.false_eq_true, ite_false]
      exact hinv r hclean

private theorem sweepPredEdges_preserves_chain_clean (prev : Fin N → Option (Fin N))
    (base : Fin N → Bool) (l : List (Fin N)) (st : (Fin N → Bool) × Bool)
    (hinv : ∀ r, (∀ s, SuccChain prev s r → base s = true) → st.1 r = true) :
    ∀ r, (∀ s, SuccChain prev s r → base s = true) → (sweepPredEdges prev l st).1 r = true := by
  induction l generalizing st with
  | nil => exact hinv
  | cons id rest ih =>
    exact ih (applyPredEdge prev id st) (applyPredEdge_preserves_chain_clean prev base id st hinv)

private theorem predClosureIter_props (k : Nat) (prev : Fin N → Option (Fin N))
    (settled : Fin N → Bool) (hk : trueCount settled ≤ k) :
    (∀ x, predClosureIter k prev settled x = true → settled x = true) ∧
    (∀ s p, prev s = some p →
      predClosureIter k prev settled s = false → predClosureIter k prev settled p = false) := by
  induction k generalizing settled with
  | zero =>
    have hzero : ∀ x, settled x = false := by
      intro x
      cases hx : settled x
      · rfl
      · have hmem : x ∈ (List.finRange N).filter settled :=
          List.mem_filter.mpr ⟨List.mem_finRange x, hx⟩
        have hpos : 0 < trueCount settled := List.length_pos_of_mem hmem
        omega
    simp [predClosureIter, hzero]
  | succ k' ih =>
    simp only [predClosureIter]
    have ⟨hd, _, _, hlt⟩ := sweepPredEdges_props prev (List.finRange N) (settled, false)
    cases hchg : (predClosureRound prev settled).2
    · simp only [Bool.false_eq_true, ite_false]
      have ⟨heq, hclosed⟩ := sweepPredEdges_unchanged_closed prev (List.finRange N) settled hchg
      refine ⟨fun x hx => by rw [predClosureRound, heq] at hx; exact hx, ?_⟩
      intro s p hsp hsf
      rw [predClosureRound, heq] at hsf ⊢
      exact hclosed s (List.mem_finRange s) p hsp hsf
    · simp only [ite_true]
      have hcnt : trueCount (predClosureRound prev settled).1 ≤ k' := by
        have hlt' : trueCount (predClosureRound prev settled).1 < trueCount settled :=
          hlt rfl hchg
        omega
      have ⟨hd2, hclosed2⟩ := ih (predClosureRound prev settled).1 hcnt
      exact ⟨fun x hx => hd x (hd2 x hx), hclosed2⟩

private theorem predClosureIter_preserves_clean (k : Nat) (prev : Fin N → Option (Fin N))
    (base settled : Fin N → Bool)
    (hinv : ∀ r, (∀ s, SuccChain prev s r → base s = true) → settled r = true) :
    ∀ r, (∀ s, SuccChain prev s r → base s = true) → predClosureIter k prev settled r = true := by
  induction k generalizing settled with
  | zero => exact hinv
  | succ k' ih =>
    simp only [predClosureIter]
    have hnext := sweepPredEdges_preserves_chain_clean prev base (List.finRange N) (settled, false) hinv
    cases (predClosureRound prev settled).2
    · exact hnext
    · exact ih (predClosureRound prev settled).1 hnext

/-- Arbitrary finite predecessor-graph fixed-point completeness theorem
(`compaction.go:538-547`): after at most `N` sweeps on ANY finite run graph
`prev : Fin N → Option (Fin N)` (including chains, trees, diamonds, and cycles),
run `r` remains settled IF AND ONLY IF `r` and every direct or transitive
successor `s` (`SuccChain prev s r`) had `baseSettled s = true`. -/
theorem predecessor_closure_fixedpoint_complete (prev : Fin N → Option (Fin N))
    (baseSettled : Fin N → Bool) (r : Fin N) :
    predClosureIter N prev baseSettled r = true ↔
      (∀ s, SuccChain prev s r → baseSettled s = true) := by
  have ⟨hdefl, hclosed⟩ := predClosureIter_props N prev baseSettled (trueCount_le baseSettled)
  constructor
  · intro hr s hchain
    have hs : predClosureIter N prev baseSettled s = true := by
      induction hchain with
      | refl => exact hr
      | @step s0 p0 r0 hsp _ ih =>
        have hpTrue : predClosureIter N prev baseSettled p0 = true := ih hr
        cases hval : predClosureIter N prev baseSettled s0
        · have hpf := hclosed s0 p0 hsp hval
          rw [hpTrue] at hpf
          exact absurd hpf (by decide)
        · rfl
    exact hdefl s hs
  · exact predClosureIter_preserves_clean N prev baseSettled baseSettled
      (fun x hx => hx x (SuccChain.refl x)) r

/-- Successor execution-lock chain coverage (`runLockSet.chain`,
`compaction.go:397-411`): a run's lock check passes iff `lockFree` holds for
`r` and every transitive successor `s` (`SuccChain prev s r`); equivalently, a
busy lock on ANY transitive successor blocks `r` with `CompactionRunLock`. -/
theorem successor_lock_chain_coverage (prev : Fin N → Option (Fin N))
    (lockFree : Fin N → Bool) (r : Fin N) :
    (∀ s, SuccChain prev s r → lockFree s = true) ↔
      (lockFree r = true ∧ ∀ s, prev s = some r → ∀ t, SuccChain prev t s → lockFree t = true) := by
  constructor
  · intro hall
    exact ⟨hall r (SuccChain.refl r), fun s hsr t hts =>
      hall t (SuccChain.trans hts (SuccChain.step hsr (SuccChain.refl r)))⟩
  · intro ⟨hr, hsucc⟩ s hchain
    have lastEdge : ∀ {x y : Fin N}, SuccChain prev x y →
        ∀ {w : Fin N}, prev w = some x → ∃ q, prev q = some y ∧ SuccChain prev w q := by
      intro x y hxy
      induction hxy with
      | refl => intro w hw; exact ⟨w, hw, SuccChain.refl w⟩
      | step ha _ ihb =>
        intro w hw
        obtain ⟨q, hqb, hsq⟩ := ihb ha
        exact ⟨q, hqb, SuccChain.step hw hsq⟩
    cases hchain with
    | refl => exact hr
    | step hsp hpr =>
      obtain ⟨q, hqr, hsq⟩ := lastEdge hpr hsp
      exact hsucc q hqr s hsq

end PredecessorGraph

/-! ## Proofs for `CompactionGuards` (exhaustive 44-row stateless table) -/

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

def runReadFallback (primaryErr primaryExists backupExists : Bool) : Nat :=
  match lookup "fallback" (run G p0 (initial G p0) ⟨"readReceiptFallback",
    [boolV primaryErr, boolV primaryExists, boolV backupExists]⟩).1 with
  | some (.scalar (.enum i)) => i
  | _ => 99

/-- Exact specification of `readReceiptFallback` across all 8 combinations:
0 = notFound, 1 = usePrimary, 2 = useBackup, 3 = errorNoFallback. -/
theorem readReceiptFallback_spec (primaryErr primaryExists backupExists : Bool) :
    runReadFallback primaryErr primaryExists backupExists =
      if primaryErr then 3
      else if primaryExists then 1
      else if backupExists then 2
      else 0 := by
  cases primaryErr <;> cases primaryExists <;> cases backupExists <;> rfl

/-- CRITICAL safety rule (`compaction_receipt.go:109-114`): a primary receipt
read error (`primaryErr = true`) NEVER falls back to `compaction-backups/`,
even when `backupExists = true`. -/
theorem primary_read_error_never_falls_back (primaryExists backupExists : Bool) :
    runReadFallback true primaryExists backupExists = 3 := by
  rw [readReceiptFallback_spec]; rfl

/-- `validateReceipt` enforces exact member-set equality (`tasksEqualRun`),
schema 1, run ID match, non-empty sorted task list, and valid file entries
across all 32 combinations. -/
theorem validateReceipt_member_binding
    (schemaOk runMatch tasksSortedNonEmpty tasksEqualRun filesValid : Bool) :
    (run G p0 (initial G p0) ⟨"validateReceipt",
      [boolV schemaOk, boolV runMatch, boolV tasksSortedNonEmpty,
       boolV tasksEqualRun, boolV filesValid]⟩).2 =
      (schemaOk && runMatch && tasksSortedNonEmpty && tasksEqualRun && filesValid) := by
  cases schemaOk <;> cases runMatch <;> cases tasksSortedNonEmpty <;>
    cases tasksEqualRun <;> cases filesValid <;> rfl

/-- `compactionPreflight` refuses non-positive `OlderThan` (`olderThanPositive = false`)
and any pending board transaction (`txPending = true`). -/
theorem compactionPreflight_spec (olderThanPositive txPending : Bool) :
    (run G p0 (initial G p0) ⟨"compactionPreflight",
      [boolV olderThanPositive, boolV txPending]⟩).2 =
      (olderThanPositive && !txPending) := by
  cases olderThanPositive <;> cases txPending <;> rfl

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``no_removal_without_receipt,
  ``control_after_copies,
  ``all_nine_conditions_required_before_write_receipt,
  ``dryRun_never_mutates,
  ``protective_subset_exact,
  ``arbitrary_cut_restart_converges,
  ``witness_5step_compaction_done,
  ``predecessor_closure_fixedpoint_complete,
  ``successor_lock_chain_coverage
]

def guardsAudited : List Lean.Name := [
  ``guards_wellTyped,
  ``guards_init,
  ``guards_step_inv,
  ``guards_reachable_inv,
  ``readReceiptFallback_spec,
  ``primary_read_error_never_falls_back,
  ``validateReceipt_member_binding,
  ``compactionPreflight_spec
]

end KanderFormal.Proofs.ReviewCompaction

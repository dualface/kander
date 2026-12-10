import KanderFormal.Proofs.ServerReceiptRecovery

/-! Constructive reachable witnesses for `Machines.ServerReceipt` (E6):
all 5 crash cuts, legacy schema-0 pending `new` conservative refusal,
`confirm:` pending-crash staged retry (with real transient `outKind = 2` on the
unpublished publication gate) and stale-revision `apiErr` conflict retry, plus
`liveSlot` sequential key takeover (Key A -> Key B). -/
namespace KanderFormal.Proofs.ServerReceiptWitnesses

open KanderFormal KanderFormal.Machines.ServerReceipt
open KanderFormal.Proofs.Scalar KanderFormal.Proofs.ServerReceipt
open KanderFormal.Proofs.ServerReceiptRecovery

private def p2 : Params := fun _ => 2
private def rfScoped : RequestIdentity := ⟨0, false, false, true⟩
private def rfConfirm : RequestIdentity := ⟨0, false, true, true⟩
private def rfLive : RequestIdentity := ⟨1, false, false, true⟩
private def rfLegacyNew : RequestIdentity := ⟨0, true, false, false⟩
private abbrev roConfirmUnpubTransient : RunOutcome := .stagedCommit false 2

private theorem reach_step {x y : RS} {e : Event}
    (hr : Reachable M p2 (enc x)) (hs : step M p2 (enc x) e = some (enc y)) :
    Reachable M p2 (enc y) := .step _ hr hs

private theorem reach_init : Reachable M p2 (enc initRS) := by
  have : initial M p2 = enc initRS := rfl
  rw [← this]; exact .init

private def sScopedRunning : RS :=
  nextGateCheckNew (nextLookup initRS 0 true false 0 false true false true false true) true

private theorem reach_scoped_running : Reachable M p2 (enc sScopedRunning) := by
  let s0 := nextLookup initRS 0 true false 0 false true false true false true
  have h1 : step M p2 (enc initRS) ⟨"lookup", [enumV 0, boolV true, boolV false, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ =
      some (enc s0) := by
    rw [step_lookup p2 initRS (bounds_of_reach reach_init)]; decide
  have hr1 := reach_step reach_init h1
  have h2 : step M p2 (enc s0) ⟨"gateCheckNew", [boolV true]⟩ = some (enc sScopedRunning) := by
    rw [step_gateCheckNew p2 s0 (bounds_of_reach hr1)]; decide
  exact reach_step hr1 h2

/-- Crash cut 1: crash after writing `pending` before domain effect lands. -/
theorem witness_cut1_crash_before_apply :
    ∃ sCrash y, Reachable M p2 (enc sCrash) ∧ sCrash.slotStatus = 1 ∧
      sCrash.domainCommitted = false ∧ FaithfulRecoveryTrace rfScoped .directOk p2 sCrash y ∧
      ConvergedFor rfScoped .directOk sCrash y ∧ y.domainCommitted = true ∧ y.commitCount = 1 := by
  let sCrash := nextCrashInRunning sScopedRunning false false false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV false, boolV false, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  let s1 := nextLookup sCrash 0 true true 0 false true false true false true
  have h1 : step M p2 (enc sCrash) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc s1) := by
    rw [step_lookup p2 sCrash (bounds_of_reach hrc)]; decide
  let s2 := nextPendingTxCheck s1 false
  have h2 : step M p2 (enc s1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc s2) := by
    rw [step_pendingTxCheck]; decide
  let s3 := nextInspectApplied s2 false
  have hr2 := reach_step (reach_step hrc h1) h2
  have h3 : step M p2 (enc s2) ⟨"inspectApplied", [boolV false]⟩ = some (enc s3) := by
    rw [step_inspectApplied p2 s2 (bounds_of_reach hr2)]; decide
  let s4 := nextGateCheckPending s3 true
  have hr3 := reach_step hr2 h3
  have h4 : step M p2 (enc s3) ⟨"gateCheckPending", [boolV true]⟩ = some (enc s4) := by
    rw [step_gateCheckPending p2 s3 (bounds_of_reach hr3)]; decide
  let s5 := nextFinish s4 false true 0 false true
  have hr4 := reach_step hr3 h4
  have h5 : step M p2 (enc s4) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc s5) := by
    rw [step_finish p2 s4 (bounds_of_reach hr4)]; decide
  let s6 := nextReplay s5 false true
  have h6 : step M p2 (enc s5) ⟨"replay", [boolV false, boolV true]⟩ = some (enc s6) := by
    rw [step_replay]; decide
  have hf1 : FaithfulEvent rfScoped .directOk sCrash ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ :=
    .lookup 0 true true 0 false true false true false true
      rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  have hf5 : FaithfulEvent rfScoped .directOk s4
      ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ :=
    .finish false true 0 false true (by decide) (fun _ => rfl) (by decide)
      (fun h => by cases h) (by decide) (by decide)
  have hf6 : FaithfulEvent rfScoped .directOk s5 ⟨"replay", [boolV false, boolV true]⟩ :=
    .replay false true (by decide) (by decide)
  refine ⟨sCrash, s6, hrc, by decide, by decide,
    .cons h1 hf1 (by decide) (by decide)
      (.cons h2 (.pendingTxCheck false (by decide)) (by decide) (by decide)
      (.cons h3 (.inspectApplied false (by decide)) (by decide) (by decide)
      (.cons h4 (.gateCheckPending true) (by decide) (by decide)
      (.cons h5 hf5 (by decide) (by decide)
      (.cons h6 hf6 (by decide) (by decide) (.refl _)))))),
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩,
    by decide, by decide⟩

/-- Crash cut 1b: crash after non-staged domain effect lands before `finish`. -/
theorem witness_cut1b_crash_after_nonstaged_apply :
    ∃ sCrash y, Reachable M p2 (enc sCrash) ∧ sCrash.slotStatus = 1 ∧
      sCrash.domainCommitted = true ∧ sCrash.commitCount = 1 ∧
      FaithfulRecoveryTrace rfScoped .directOk p2 sCrash y ∧
      ConvergedFor rfScoped .directOk sCrash y ∧
      y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  let sCrash := nextCrashInRunning sScopedRunning true false false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV true, boolV false, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  have hmf : StateMatchesIdentity rfScoped sCrash :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hrec : RecoverableRequest rfScoped sCrash := fun _ ⟨hn, _⟩ => by cases hn
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rfScoped) (ro := .directOk)
    hrc (by decide) rfl hmf hrec
  exact ⟨sCrash, y, hrc, by decide, by decide, by decide, ht, hc,
    (hc.preservesCommitted (by decide)).2, hc.zeroPostCommit⟩

/-- Crash cut 2: crash while a `serviceGroup` board tx is `prepared`. -/
theorem witness_cut2_crash_prepared_tx :
    ∃ sCrash sRefused y, Reachable M p2 (enc sCrash) ∧ sCrash.hasPreparedServiceTx = true ∧
      Reachable M p2 (enc sRefused) ∧ sRefused.lastAction = 3 ∧
      FaithfulRecoveryTrace rfScoped .directOk p2 sRefused y ∧
      ConvergedFor rfScoped .directOk sRefused y ∧ y.commitCount = 1 := by
  let sCrash := nextCrashInRunning sScopedRunning false true false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV false, boolV true, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  let sLook := nextLookup sCrash 0 true true 0 false true false true false true
  have h1 : step M p2 (enc sCrash) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc sLook) := by
    rw [step_lookup p2 sCrash (bounds_of_reach hrc)]; decide
  let sRefused := nextPendingTxCheck sLook false
  have h2 : step M p2 (enc sLook) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc sRefused) := by
    rw [step_pendingTxCheck]; decide
  have hrr := reach_step (reach_step hrc h1) h2
  let sRec := nextRecoverBoardTx sRefused
  have hrec : step M p2 (enc sRefused) ⟨"recoverBoardTx", []⟩ = some (enc sRec) := by
    rw [step_recoverBoardTx p2 sRefused (bounds_of_reach hrr)]; decide
  let sDone := nextReplay sRec false true
  have hrep : step M p2 (enc sRec) ⟨"replay", [boolV false, boolV true]⟩ = some (enc sDone) := by
    rw [step_replay]; decide
  have hfrep : FaithfulEvent rfScoped .directOk sRec ⟨"replay", [boolV false, boolV true]⟩ :=
    .replay false true (by decide) (by decide)
  refine ⟨sCrash, sRefused, sDone, hrc, by decide, hrr, by decide,
    .cons hrec .recoverBoardTx (by decide) (by decide)
      (.cons hrep hfrep (by decide) (by decide) (.refl _)),
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩,
    by decide⟩

/-- Crash cut 3: `confirm:` 200 OK staged tx commits before publication (`published = false`)
and returns a transient error (`outKind = 2`), `finish(committedDone = true, outKind = 2,
isConfirm200 = true, confirmPublished = false)` refuses with `6` while preserving
`slotStatus = done`, then `recoverBoardTx` + `replay` converges. -/
theorem witness_cut3_confirm_unpublished_then_recovered :
    ∃ sUnpub y, Reachable M p2 (enc sUnpub) ∧ sUnpub.slotStatus = 2 ∧
      sUnpub.lastAction = 6 ∧ sUnpub.confirmPublished = false ∧
      FaithfulRecoveryTrace rfConfirm roConfirmUnpubTransient p2 sUnpub y ∧
      ConvergedFor rfConfirm roConfirmUnpubTransient sUnpub y ∧ y.commitCount = 1 := by
  let sStaged := nextStageTxCommit sScopedRunning true true false
  have h1 : step M p2 (enc sScopedRunning) ⟨"stageTxCommit", [boolV true, boolV true, boolV false]⟩ =
      some (enc sStaged) := by
    rw [step_stageTxCommit p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hr1 := reach_step reach_scoped_running h1
  let sUnpub := nextFinish sStaged true true 2 true false
  have h2 : step M p2 (enc sStaged) ⟨"finish", [boolV true, boolV true, enumV 2, boolV true, boolV false]⟩ =
      some (enc sUnpub) := by
    rw [step_finish p2 sStaged (bounds_of_reach hr1)]; decide
  have hr2 := reach_step hr1 h2
  have hmf : StateMatchesIdentity rfConfirm sUnpub :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hrec : RecoverableRequest rfConfirm sUnpub := fun _ ⟨hn, _⟩ => by cases hn
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rfConfirm) (ro := roConfirmUnpubTransient)
    hr2 (by decide) (show (2 : Nat) < 3 by decide) hmf hrec
  exact ⟨sUnpub, y, hr2, by decide, by decide, by decide, ht, hc,
    (hc.preservesCommitted (by decide)).2⟩

/-- Witness for `PMQA-002` (staged-commit unpublished-gate branch): exact production
retry of a `confirm:` request that crashed after writing `pending` and before
preparing its board transaction, under `ro = .stagedCommit false 2`:
1. Retry `Lookup` reads `pending` (`isConfirm200 = false`, `receipts.go:153,161`).
2. `PendingTxCheck(false)` -> `InspectApplied(false)` -> `GateCheckPending(true)`.
3. Board confirm transaction executes `StageTxCommit(true, true, false)` (staging
   a 200 OK confirm receipt whose journal record is not yet published), and the
   rename/publish failure returns a real transient error (`outKind = 2`, matching
   `confirm.go:59-70`, `confirm_recovery_unix_test.go`, and `receipt_kernel_test.go`).
4. `Finish(committedDone = true, committedMatch = true, ok = 2, isConfirm200 = true, confirmPublished = false)`
   reads the staged 200 OK receipt and enforces the publication gate (`lastAction = 6`).
5. A retry `Lookup(isConfirm200 = true, confirmPublished = false)` stays refused (`6`).
6. `RecoverBoardTx` publishes the operation (`confirmPublished = true`), and the
   subsequent same-key `Lookup(isConfirm200 = true, confirmPublished = true)` replays
   with `lastAction = 7`, `commitCount = 1`, `postCommitRuns = 0`. -/
theorem witness_confirm_pending_crash_staged_gate_converges :
    ∃ sCrash sUnpub sFinal,
      Reachable M p2 (enc sCrash) ∧ sCrash.slotStatus = 1 ∧ sCrash.domainCommitted = false ∧
      FaithfulRecoveryTrace rfConfirm roConfirmUnpubTransient p2 sCrash sUnpub ∧
      sUnpub.slotStatus = 2 ∧ sUnpub.lastAction = 6 ∧ sUnpub.confirmPublished = false ∧
      FaithfulRecoveryTrace rfConfirm roConfirmUnpubTransient p2 sUnpub sFinal ∧
      ConvergedFor rfConfirm roConfirmUnpubTransient sCrash sFinal ∧
      sFinal.commitCount = 1 ∧ sFinal.postCommitRuns = 0 := by
  let sCrash := nextCrashInRunning sScopedRunning false false false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV false, boolV false, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  -- Stage 1: Lookup on pending passes isConfirm200 = false
  let s1 := nextLookup sCrash 0 true true 0 false true false true false true
  have h1 : step M p2 (enc sCrash) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc s1) := by
    rw [step_lookup p2 sCrash (bounds_of_reach hrc)]; decide
  let s2 := nextPendingTxCheck s1 false
  have h2 : step M p2 (enc s1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc s2) := by
    rw [step_pendingTxCheck]; decide
  let s3 := nextInspectApplied s2 false
  have hr2 := reach_step (reach_step hrc h1) h2
  have h3 : step M p2 (enc s2) ⟨"inspectApplied", [boolV false]⟩ = some (enc s3) := by
    rw [step_inspectApplied p2 s2 (bounds_of_reach hr2)]; decide
  let s4 := nextGateCheckPending s3 true
  have hr3 := reach_step hr2 h3
  have h4 : step M p2 (enc s3) ⟨"gateCheckPending", [boolV true]⟩ = some (enc s4) := by
    rw [step_gateCheckPending p2 s3 (bounds_of_reach hr3)]; decide
  -- Stage 2: Board confirm tx atomically stages 200 OK receipt (unpublished)
  let s5 := nextStageTxCommit s4 true true false
  have hr4 := reach_step hr3 h4
  have h5 : step M p2 (enc s4) ⟨"stageTxCommit", [boolV true, boolV true, boolV false]⟩ = some (enc s5) := by
    rw [step_stageTxCommit p2 s4 (bounds_of_reach hr4)]; decide
  -- Stage 3: Finish receives real transient error (outKind = 2), reads staged 200 OK -> refused (6)
  let sUnpub := nextFinish s5 true true 2 true false
  have hr5 := reach_step hr4 h5
  have h6 : step M p2 (enc s5) ⟨"finish", [boolV true, boolV true, enumV 2, boolV true, boolV false]⟩ =
      some (enc sUnpub) := by
    rw [step_finish p2 s5 (bounds_of_reach hr5)]; decide
  have hru := reach_step hr5 h6
  -- Stage 4: Retry Lookup while still unpublished -> still refused (6)
  let sStill := nextLookup sUnpub 0 true true 0 false true false true true false
  have h7 : step M p2 (enc sUnpub) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV true, boolV false]⟩ = some (enc sStill) := by
    rw [step_lookup p2 sUnpub (bounds_of_reach hru)]; decide
  have hr7 := reach_step hru h7
  -- Stage 5: RecoverBoardTx publishes the confirm operation
  let sPub := nextRecoverBoardTx sStill
  have h8 : step M p2 (enc sStill) ⟨"recoverBoardTx", []⟩ = some (enc sPub) := by
    rw [step_recoverBoardTx p2 sStill (bounds_of_reach hr7)]; decide
  have hr8 := reach_step hr7 h8
  -- Stage 6: Same-key Lookup after publication replays (7) with 0 extra runDomain calls
  let sFinal := nextLookup sPub 0 true true 0 false true false true true true
  have h9 : step M p2 (enc sPub) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV true, boolV true]⟩ = some (enc sFinal) := by
    rw [step_lookup p2 sPub (bounds_of_reach hr8)]; decide
  have hf1 : FaithfulEvent rfConfirm roConfirmUnpubTransient sCrash
      ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ :=
    .lookup 0 true true 0 false true false true false true
      rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  have hf6 : FaithfulEvent rfConfirm roConfirmUnpubTransient s5
      ⟨"finish", [boolV true, boolV true, enumV 2, boolV true, boolV false]⟩ :=
    .finish true true 2 true false (by decide) (fun _ => rfl) (by decide)
      (fun _ _ => rfl) (by decide) (by decide)
  have hf7 : FaithfulEvent rfConfirm roConfirmUnpubTransient sUnpub
      ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV true, boolV false]⟩ :=
    .lookup 0 true true 0 false true false true true false
      rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  have hf9 : FaithfulEvent rfConfirm roConfirmUnpubTransient sPub
      ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV true, boolV true]⟩ :=
    .lookup 0 true true 0 false true false true true true
      rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  have ht1 : FaithfulRecoveryTrace rfConfirm roConfirmUnpubTransient p2 sCrash sUnpub :=
    .cons h1 hf1 (by decide) (by decide)
      (.cons h2 (.pendingTxCheck false (by decide)) (by decide) (by decide)
      (.cons h3 (.inspectApplied false (by decide)) (by decide) (by decide)
      (.cons h4 (.gateCheckPending true) (by decide) (by decide)
      (.cons h5 (.stageTxCommit false 2 rfl) (by decide) (by decide)
      (.cons h6 hf6 (by decide) (by decide) (.refl _))))))
  have ht2 : FaithfulRecoveryTrace rfConfirm roConfirmUnpubTransient p2 sUnpub sFinal :=
    .cons h7 hf7 (by decide) (by decide)
      (.cons h8 .recoverBoardTx (by decide) (by decide)
      (.cons h9 hf9 (by decide) (by decide) (.refl _)))
  exact ⟨sCrash, sUnpub, sFinal, hrc, by decide, by decide, ht1,
    by decide, by decide, by decide, ht2,
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩,
    by decide, by decide⟩

/-- Witness for `PMQA-002` (deterministic revision-conflict branch):
`confirm:` writes `pending` and crashes before its board tx; another request
updates the card revision; the client retries with the original key and stale
`ExpectedRevision` (`ro = .apiErrRefusal`):
1. Retry `Lookup(pending, ic = false)` -> `PendingTxCheck(false)` ->
   `InspectApplied(false)` -> `GateCheckPending(true)`.
2. `board.ConfirmRequest` rejects with a deterministic `apiErr` (`outKind = 1`)
   WITHOUT calling `StageTxCommit`.
3. `Finish(committedDone = false, committedMatch = true, ok = 1, ic = false, cp = true)`
   persists `done` (`lastAction = 16`, `slotIsConfirm200 = false`,
   `domainCommitted = false`, `commitCount = 0`).
4. Subsequent same-key `Lookup(done, ic = false, cp = true)` replays the stored
   deterministic error (`lastAction = 7`, `domainCommitted = false`,
   `commitCount = 0`, `postCommitRuns = 0`). -/
theorem witness_confirm_pending_crash_revision_conflict_converges :
    ∃ sCrash sErrDone sFinal,
      Reachable M p2 (enc sCrash) ∧ sCrash.slotStatus = 1 ∧ sCrash.domainCommitted = false ∧
      FaithfulRecoveryTrace rfConfirm .apiErrRefusal p2 sCrash sErrDone ∧
      sErrDone.slotStatus = 2 ∧ sErrDone.lastAction = 16 ∧
      sErrDone.slotIsConfirm200 = false ∧ sErrDone.domainCommitted = false ∧
      sErrDone.commitCount = 0 ∧
      FaithfulRecoveryTrace rfConfirm .apiErrRefusal p2 sErrDone sFinal ∧
      ConvergedFor rfConfirm .apiErrRefusal sCrash sFinal ∧
      sFinal.slotIsConfirm200 = false ∧ sFinal.domainCommitted = false ∧
      sFinal.commitCount = 0 ∧ sFinal.postCommitRuns = 0 := by
  let sCrash := nextCrashInRunning sScopedRunning false false false
  have hs : step M p2 (enc sScopedRunning) ⟨"crashInRunning", [boolV false, boolV false, boolV false]⟩ =
      some (enc sCrash) := by
    rw [step_crashInRunning p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hrc := reach_step reach_scoped_running hs
  let s1 := nextLookup sCrash 0 true true 0 false true false true false true
  have h1 : step M p2 (enc sCrash) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc s1) := by
    rw [step_lookup p2 sCrash (bounds_of_reach hrc)]; decide
  let s2 := nextPendingTxCheck s1 false
  have h2 : step M p2 (enc s1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc s2) := by
    rw [step_pendingTxCheck]; decide
  let s3 := nextInspectApplied s2 false
  have hr2 := reach_step (reach_step hrc h1) h2
  have h3 : step M p2 (enc s2) ⟨"inspectApplied", [boolV false]⟩ = some (enc s3) := by
    rw [step_inspectApplied p2 s2 (bounds_of_reach hr2)]; decide
  let s4 := nextGateCheckPending s3 true
  have hr3 := reach_step hr2 h3
  have h4 : step M p2 (enc s3) ⟨"gateCheckPending", [boolV true]⟩ = some (enc s4) := by
    rw [step_gateCheckPending p2 s3 (bounds_of_reach hr3)]; decide
  let sErrDone := nextFinish s4 false true 1 false true
  have hr4 := reach_step hr3 h4
  have h5 : step M p2 (enc s4) ⟨"finish", [boolV false, boolV true, enumV 1, boolV false, boolV true]⟩ =
      some (enc sErrDone) := by
    rw [step_finish p2 s4 (bounds_of_reach hr4)]; decide
  have hre := reach_step hr4 h5
  let sFinal := nextLookup sErrDone 0 true true 0 false true false true false true
  have h6 : step M p2 (enc sErrDone) ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc sFinal) := by
    rw [step_lookup p2 sErrDone (bounds_of_reach hre)]; decide
  have hf1 : FaithfulEvent rfConfirm .apiErrRefusal sCrash
      ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ :=
    .lookup 0 true true 0 false true false true false true
      rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  have hf5 : FaithfulEvent rfConfirm .apiErrRefusal s4
      ⟨"finish", [boolV false, boolV true, enumV 1, boolV false, boolV true]⟩ :=
    .finish false true 1 false true (by decide) (fun h => by cases h) (by decide)
      (fun _ h0 => by cases h0) (by decide) (by decide)
  have hf6 : FaithfulEvent rfConfirm .apiErrRefusal sErrDone
      ⟨"lookup", [enumV 0, boolV true, boolV true, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ :=
    .lookup 0 true true 0 false true false true false true
      rfl rfl (by decide) rfl rfl rfl (by decide) (by decide) (by decide)
  have ht1 : FaithfulRecoveryTrace rfConfirm .apiErrRefusal p2 sCrash sErrDone :=
    .cons h1 hf1 (by decide) (by decide)
      (.cons h2 (.pendingTxCheck false (by decide)) (by decide) (by decide)
      (.cons h3 (.inspectApplied false (by decide)) (by decide) (by decide)
      (.cons h4 (.gateCheckPending true) (by decide) (by decide)
      (.cons h5 hf5 (by decide) (by decide) (.refl _)))))
  have ht2 : FaithfulRecoveryTrace rfConfirm .apiErrRefusal p2 sErrDone sFinal :=
    .cons h6 hf6 (by decide) (by decide) (.refl _)
  exact ⟨sCrash, sErrDone, sFinal, hrc, by decide, by decide, ht1,
    by decide, by decide, by decide, by decide, by decide, ht2,
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩,
    by decide, by decide, by decide, by decide⟩

/-- Crash cut 4: `finish` with transient error (`outKind = 2`) keeps `pending` and converges. -/
theorem witness_cut4_transient_error_retry :
    ∃ sKeep y, Reachable M p2 (enc sKeep) ∧ sKeep.slotStatus = 1 ∧
      sKeep.lastAction = 15 ∧ FaithfulRecoveryTrace rfScoped .directOk p2 sKeep y ∧
      ConvergedFor rfScoped .directOk sKeep y := by
  let sKeep := nextFinish sScopedRunning false true 2 false true
  have h1 : step M p2 (enc sScopedRunning) ⟨"finish", [boolV false, boolV true, enumV 2, boolV false, boolV true]⟩ =
      some (enc sKeep) := by
    rw [step_finish p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hr1 := reach_step reach_scoped_running h1
  have hmf : StateMatchesIdentity rfScoped sKeep :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hrec : RecoverableRequest rfScoped sKeep := fun _ ⟨hn, _⟩ => by cases hn
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rfScoped) (ro := .directOk)
    hr1 (by decide) rfl hmf hrec
  exact ⟨sKeep, y, hr1, by decide, by decide, ht, hc⟩

/-- Crash cut 5: response lost after `finish(ok)` persists `done`. -/
theorem witness_cut5_done_response_lost :
    ∃ sDone y, Reachable M p2 (enc sDone) ∧ sDone.slotStatus = 2 ∧
      sDone.domainCommitted = true ∧ FaithfulRecoveryTrace rfScoped .directOk p2 sDone y ∧
      ConvergedFor rfScoped .directOk sDone y ∧ y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  let sDone := nextFinish sScopedRunning false true 0 false true
  have h1 : step M p2 (enc sScopedRunning) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc sDone) := by
    rw [step_finish p2 sScopedRunning (bounds_of_reach reach_scoped_running)]; decide
  have hr1 := reach_step reach_scoped_running h1
  have hmf : StateMatchesIdentity rfScoped sDone :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hrec : RecoverableRequest rfScoped sDone := fun _ ⟨hn, _⟩ => by cases hn
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rfScoped) (ro := .directOk)
    hr1 (by decide) rfl hmf hrec
  exact ⟨sDone, y, hr1, by decide, by decide, ht, hc,
    (hc.preservesCommitted (by decide)).2, hc.zeroPostCommit⟩

/-- Witness for `PMQA-002`: retrying a legacy schema-0 pending `new` receipt
faithfully terminates conservatively in `refuseLegacyNew` (`4`). -/
theorem witness_legacy_new_pending_conservative_stop :
    ∃ sLegacy y, Reachable M p2 (enc sLegacy) ∧
      sLegacy.slotStatus = 0 ∧ sLegacy.legacyActive = true ∧
      sLegacy.slotIsNew = true ∧ sLegacy.slotSchemaCurrent = false ∧
      FaithfulRecoveryTrace rfLegacyNew .directOk p2 sLegacy y ∧
      y.phase = 0 ∧ y.lastAction = 4 ∧ y.slotStatus = 0 ∧ y.commitCount = 0 := by
  let s1 := nextLookup initRS 0 true false 1 true true true false false true
  have h1 : step M p2 (enc initRS) ⟨"lookup", [enumV 0, boolV true, boolV false, enumV 1,
      boolV true, boolV true, boolV true, boolV false, boolV false, boolV true]⟩ = some (enc s1) := by
    rw [step_lookup p2 initRS (bounds_of_reach reach_init)]; decide
  have hr1 := reach_step reach_init h1
  let sLegacy := nextPendingTxCheck s1 false
  have h2 : step M p2 (enc s1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc sLegacy) := by
    rw [step_pendingTxCheck]; decide
  have hr2 := reach_step hr1 h2
  have hmf : StateMatchesIdentity rfLegacyNew sLegacy :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  obtain ⟨y, ht, hp0, ha4, hs0, _, _, hcc, _⟩ :=
    legacy_new_pending_conservative_terminal (rf := rfLegacyNew) (ro := .directOk) hr2
      (by decide) (by decide) (by decide) (by decide) hmf rfl rfl
  exact ⟨sLegacy, y, hr2, by decide, by decide, by decide, by decide, ht, hp0, ha4, hs0, hcc⟩

private def sLiveKeyADone : RS :=
  let a1 := nextLookup initRS 1 true false 0 false true false true false true
  let a2 := nextGateCheckNew a1 true
  let a3 := nextSlotPendingTxCheck a2 false
  nextFinish a3 false true 0 false true

private def sLiveKeyBRunning : RS :=
  let b1 := nextLookup sLiveKeyADone 1 true false 0 false true false true false true
  let b2 := nextGateCheckNew b1 true
  nextSlotPendingTxCheck b2 false

private theorem reach_live_key_a_done : Reachable M p2 (enc sLiveKeyADone) := by
  let a1 := nextLookup initRS 1 true false 0 false true false true false true
  have h1 : step M p2 (enc initRS) ⟨"lookup", [enumV 1, boolV true, boolV false, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc a1) := by
    rw [step_lookup p2 initRS (bounds_of_reach reach_init)]; decide
  have hr1 := reach_step reach_init h1
  let a2 := nextGateCheckNew a1 true
  have h2 : step M p2 (enc a1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc a2) := by
    rw [step_gateCheckNew p2 a1 (bounds_of_reach hr1)]; decide
  have hr2 := reach_step hr1 h2
  let a3 := nextSlotPendingTxCheck a2 false
  have h3 : step M p2 (enc a2) ⟨"slotPendingTxCheck", [boolV false]⟩ = some (enc a3) := by
    rw [step_slotPendingTxCheck p2 a2 (bounds_of_reach hr2)]; decide
  have hr3 := reach_step hr2 h3
  have h4 : step M p2 (enc a3) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc sLiveKeyADone) := by
    rw [step_finish p2 a3 (bounds_of_reach hr3)]; decide
  exact reach_step hr3 h4

private theorem reach_live_key_b_running : Reachable M p2 (enc sLiveKeyBRunning) := by
  let b1 := nextLookup sLiveKeyADone 1 true false 0 false true false true false true
  have h5 : step M p2 (enc sLiveKeyADone) ⟨"lookup", [enumV 1, boolV true, boolV false, enumV 0,
      boolV false, boolV true, boolV false, boolV true, boolV false, boolV true]⟩ = some (enc b1) := by
    rw [step_lookup p2 sLiveKeyADone (bounds_of_reach reach_live_key_a_done)]; decide
  have hrb1 := reach_step reach_live_key_a_done h5
  let b2 := nextGateCheckNew b1 true
  have h6 : step M p2 (enc b1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc b2) := by
    rw [step_gateCheckNew p2 b1 (bounds_of_reach hrb1)]; decide
  have hrb2 := reach_step hrb1 h6
  have h7 : step M p2 (enc b2) ⟨"slotPendingTxCheck", [boolV false]⟩ = some (enc sLiveKeyBRunning) := by
    rw [step_slotPendingTxCheck p2 b2 (bounds_of_reach hrb2)]; decide
  exact reach_step hrb2 h7

/-- Witness for `PMQA-001`: Key A commits in `liveSlot`, Key B takes over,
Key B applies and crashes (Cut 1b), and Key B's faithful retry converges. -/
theorem witness_live_slot_key_b_crash_retry_converges :
    ∃ sA sBRun sBCrash y,
      Reachable M p2 (enc sA) ∧ sA.slotMode = 1 ∧ sA.slotStatus = 2 ∧ sA.slotOverwritten = false ∧
      Reachable M p2 (enc sBRun) ∧ sBRun.slotMode = 1 ∧ sBRun.slotOverwritten = true ∧ sBRun.commitCount = 0 ∧
      Reachable M p2 (enc sBCrash) ∧ sBCrash.slotOverwritten = true ∧ sBCrash.domainCommitted = true ∧
      FaithfulRecoveryTrace rfLive .directOk p2 sBCrash y ∧
      ConvergedFor rfLive .directOk sBCrash y ∧
      y.slotOverwritten = true ∧ y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  let sBCrash := nextCrashInRunning sLiveKeyBRunning true false false
  have hcr : step M p2 (enc sLiveKeyBRunning) ⟨"crashInRunning", [boolV true, boolV false, boolV false]⟩ =
      some (enc sBCrash) := by
    rw [step_crashInRunning p2 sLiveKeyBRunning (bounds_of_reach reach_live_key_b_running)]; decide
  have hrbc := reach_step reach_live_key_b_running hcr
  have hmf : StateMatchesIdentity rfLive sBCrash :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hrec : RecoverableRequest rfLive sBCrash := fun _ ⟨hn, _⟩ => by cases hn
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rfLive) (ro := .directOk)
    hrbc (by decide) rfl hmf hrec
  exact ⟨sLiveKeyADone, sLiveKeyBRunning, sBCrash, y,
    reach_live_key_a_done, by decide, by decide, by decide,
    reach_live_key_b_running, by decide, by decide, by decide,
    hrbc, by decide, by decide, ht, hc, hc.keptOverwritten,
    (hc.preservesCommitted (by decide)).2, hc.zeroPostCommit⟩

/-- Witness for `PMQA-001` (lost response after Key B finishes). -/
theorem witness_live_slot_key_b_lost_response_replays :
    ∃ sBDone y,
      Reachable M p2 (enc sBDone) ∧ sBDone.slotMode = 1 ∧ sBDone.slotStatus = 2 ∧
      sBDone.slotOverwritten = true ∧ sBDone.commitCount = 1 ∧
      FaithfulRecoveryTrace rfLive .directOk p2 sBDone y ∧
      ConvergedFor rfLive .directOk sBDone y ∧
      y.slotOverwritten = true ∧ y.commitCount = 1 ∧ y.postCommitRuns = 0 := by
  let sBDone := nextFinish sLiveKeyBRunning false true 0 false true
  have hf : step M p2 (enc sLiveKeyBRunning) ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ =
      some (enc sBDone) := by
    rw [step_finish p2 sLiveKeyBRunning (bounds_of_reach reach_live_key_b_running)]; decide
  have hrbd := reach_step reach_live_key_b_running hf
  have hmf : StateMatchesIdentity rfLive sBDone :=
    ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩
  have hrec : RecoverableRequest rfLive sBDone := fun _ ⟨hn, _⟩ => by cases hn
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rfLive) (ro := .directOk)
    hrbd (by decide) rfl hmf hrec
  exact ⟨sBDone, y, hrbd, by decide, by decide, by decide, by decide, ht, hc,
    hc.keptOverwritten, (hc.preservesCommitted (by decide)).2, hc.zeroPostCommit⟩

def audited : List Lean.Name := [
  ``witness_cut1_crash_before_apply,
  ``witness_cut1b_crash_after_nonstaged_apply,
  ``witness_cut2_crash_prepared_tx,
  ``witness_cut3_confirm_unpublished_then_recovered,
  ``witness_confirm_pending_crash_staged_gate_converges,
  ``witness_confirm_pending_crash_revision_conflict_converges,
  ``witness_cut4_transient_error_retry,
  ``witness_cut5_done_response_lost,
  ``witness_legacy_new_pending_conservative_stop,
  ``witness_live_slot_key_b_crash_retry_converges,
  ``witness_live_slot_key_b_lost_response_replays
]

end KanderFormal.Proofs.ServerReceiptWitnesses

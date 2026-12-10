import KanderFormal.Proofs.ServerReceipt

/-! Crash-replay convergence proofs for `Machines.ServerReceipt` (E6).

## Trusted Computing Base (TCB) assumptions for crash-replay convergence

`finish_committed_insensitive_to_outKind`, `crash_replay_converges`,
`confirm_pending_crash_staged_converges`, `confirm_pending_crash_apierr_converges`,
`legacy_new_pending_conservative_terminal`, and the constructive witnesses in
`ServerReceiptWitnesses.lean` hold under these explicit operational assumptions
of the `internal/server` storage shell:

1. **Atomic board transactions**: `internal/board` transaction commit/recovery
   is atomic and durable; `stageTxCommit` models a domain board transaction
   (e.g. `confirm.go:54-60` / `transaction.go:64-105`) staging its `done`
   receipt atomically with the card mutation, and `recoverBoardTx` models
   `board.Recover` / index rebuild completing any prepared `serviceGroup`
   transaction before serving normal retries.
2. **Atomic receipt persistence**: `stageReceiptAt` / `writeJSON` writes
   receipt files atomically (`fs.WriteTextAtomic`), so a persisted receipt is
   either absent, `pending`, or `done` with complete JSON fields.
3. **Stage-accurate disk observations & concrete `run()` outcome binding (`FaithfulEvent`)**:
   - `Lookup` (`receipts.go:151-187`) passes `isConfirm200 = false` while
     `slotStatus ≠ done`, and `x.slotIsConfirm200` with `x.confirmPublished`
     once `slotStatus = done`.
   - `PendingTxCheck` passes `x.hasPreparedServiceTx`; `InspectApplied` passes
     `x.domainCommitted`.
   - `StageTxCommit` is admitted ONLY when `ro = .stagedCommit published ok`
     and uses that exact `published` bit.
   - `Finish` (`receipts.go:305-324`) reads `x.committedDone`,
     `x.slotIsConfirm200`, and `x.confirmPublished`, and binds `outKind` to `0`
     when `applied()` bypassed `run()` (`lastAction = 13`) and to
     `ro.finishOutKind` otherwise — preventing the proof from substituting
     `run()`'s outcome (e.g. replacing a deterministic revision-conflict
     `apiErr` with a staged commit, or replacing a transient error with `ok`).
   - `Replay` (`receipts.go:366-376`) passes real `x.slotIsConfirm200` and
     `x.confirmPublished`.
4. **Same-request identity fidelity**: retries preserve immutable
   `RequestIdentity` (`mode`, `isNew`, `isConfirm`, `schemaCurrent`) and do not
   overwrite the occupying `liveSlot` key during its own recovery.
5. **Eventual external check & non-transient completion**: for recoverable
   requests (excluding legacy schema-0 pending `new` intents, proved separately
   to terminate conservatively in `refuseLegacyNew`), an unapplied request's
   `check()` eventually succeeds and `run()` eventually returns a concrete
   non-transient outcome `ro : RunOutcome`.
6. **Bounded step budget**: `p "maxOps" ≥ 1`. -/
namespace KanderFormal.Proofs.ServerReceiptRecovery

open KanderFormal KanderFormal.Machines.ServerReceipt
open KanderFormal.Proofs.Scalar KanderFormal.Proofs.ServerReceipt

/-- Immutable identity of the single retried request (strictly separated from
stage-dependent disk observations). -/
structure RequestIdentity where
  mode : Nat
  isNew : Bool
  isConfirm : Bool
  schemaCurrent : Bool

/-- Concrete non-transient outcome produced by `run()` when unapplied:
- `stagedCommit published finishOutKind`: atomic board tx stages the `done`
  receipt with `published` and returns `finishOutKind < 3` (e.g. `0` when
  published, or `2` transient on post-staging rename/partition failure).
- `directOk`: non-confirm `run()` succeeds without staging a receipt on disk
  (`outKind = 0`; forbidden when `rf.isConfirm = true`).
- `apiErrRefusal`: `run()` deterministically rejects with a non-transient
  `api.Error` (`outKind = 1`, e.g. stale `ExpectedRevision` conflict on a
  `confirm:` retry after concurrent card update), without staging 200 OK. -/
inductive RunOutcome where
  | stagedCommit (published : Bool) (finishOutKind : Nat)
  | directOk
  | apiErrRefusal

def RunOutcome.finishOutKind : RunOutcome → Nat
  | .stagedCommit _ ok => ok
  | .directOk => 0
  | .apiErrRefusal => 1

def ValidRunOutcome (rf : RequestIdentity) : RunOutcome → Prop
  | .stagedCommit _ ok => ok < 3
  | .directOk => rf.isConfirm = false
  | .apiErrRefusal => True

theorem ValidRunOutcome.finishOutKind_lt {rf : RequestIdentity} {ro : RunOutcome}
    (hv : ValidRunOutcome rf ro) : ro.finishOutKind < 3 := by
  cases ro with
  | stagedCommit _ ok => exact hv
  | directOk => decide
  | apiErrRefusal => decide

/-- Consistency between a machine state `x` and immutable request identity `rf`. -/
def StateMatchesIdentity (rf : RequestIdentity) (x : RS) : Prop :=
  rf.mode < 2 ∧
  (rf.isConfirm = true → rf.mode = 0 ∧ rf.isNew = false) ∧
  ((x.slotStatus ≠ 0 ∨ x.legacyActive = true) →
    x.slotMode = rf.mode ∧ x.slotIsNew = rf.isNew ∧ x.slotSchemaCurrent = rf.schemaCurrent) ∧
  (x.slotStatus = 2 → x.slotIsConfirm200 = true → rf.isConfirm = true) ∧
  (x.hasPreparedServiceTx = true → x.slotIsConfirm200 = true → rf.isConfirm = true) ∧
  (x.slotStatus = 0 ∧ x.legacyActive = false ∧ x.phase ≠ 0 → x.slotMode = rf.mode) ∧
  (rf.isConfirm = true → x.domainCommitted = true → x.committedDone = true)

/-- Recoverability precondition: excludes pending legacy schema-0 `new` intents. -/
def RecoverableRequest (rf : RequestIdentity) (x : RS) : Prop :=
  (x.slotStatus = 1 ∨ x.legacyActive = true) →
    ¬(rf.isNew = true ∧ rf.schemaCurrent = false)

/-- Stage-faithful recovery/retry event relation bound to BOTH immutable
`RequestIdentity` and concrete `run()` outcome `ro : RunOutcome`. -/
inductive FaithfulEvent (rf : RequestIdentity) (ro : RunOutcome) (x : RS) : Event → Prop where
  | lookup (m : Nat) (kv skm : Bool) (ls : Nat) (lm odm isn sc ic cp : Bool)
      (hm : m = rf.mode) (hkv : kv = true) (hskm : skm = decide (x.slotStatus ≠ 0))
      (hodm : odm = true) (hisn : isn = rf.isNew) (hsc : sc = rf.schemaCurrent)
      (hleg : if x.slotStatus == 0 && x.legacyActive then ls = 1 ∧ lm = true else ls = 0 ∧ lm = false)
      (hic : ic = (if x.slotStatus == 2 then x.slotIsConfirm200 else false))
      (hcp : if x.slotStatus == 2 && x.slotIsConfirm200 then cp = x.confirmPublished else cp = true) :
      FaithfulEvent rf ro x ⟨"lookup", [enumV m, boolV kv, boolV skm, enumV ls, boolV lm,
        boolV odm, boolV isn, boolV sc, boolV ic, boolV cp]⟩
  | pendingTxCheck (hp : Bool) (hhp : hp = x.hasPreparedServiceTx) :
      FaithfulEvent rf ro x ⟨"pendingTxCheck", [boolV hp]⟩
  | inspectApplied (aok : Bool) (haok : aok = x.domainCommitted) :
      FaithfulEvent rf ro x ⟨"inspectApplied", [boolV aok]⟩
  | gateCheckPending (cok : Bool) :
      FaithfulEvent rf ro x ⟨"gateCheckPending", [boolV cok]⟩
  | gateCheckNew (cok : Bool) :
      FaithfulEvent rf ro x ⟨"gateCheckNew", [boolV cok]⟩
  | slotPendingTxCheck (hp : Bool) (hno : hp = false → x.slotStatus = 0) :
      FaithfulEvent rf ro x ⟨"slotPendingTxCheck", [boolV hp]⟩
  | stageTxCommit (published : Bool) (ok : Nat)
      (hro : ro = .stagedCommit published ok) :
      FaithfulEvent rf ro x ⟨"stageTxCommit", [boolV true, boolV rf.isConfirm, boolV published]⟩
  | recoverBoardTx :
      FaithfulEvent rf ro x ⟨"recoverBoardTx", []⟩
  | finish (cd cm : Bool) (ok : Nat) (ic cp : Bool)
      (hcd : cd = x.committedDone)
      (hcm : cd = true → cm = true)
      (hok : if x.lastAction == 13 then ok = 0 else ok = ro.finishOutKind)
      (hconfirm_staged : rf.isConfirm = true → ok = 0 → cd = true)
      (hic : ic = (if cd then x.slotIsConfirm200 else false))
      (hcp : if cd && x.slotIsConfirm200 then cp = x.confirmPublished else cp = true) :
      FaithfulEvent rf ro x ⟨"finish", [boolV cd, boolV cm, enumV ok, boolV ic, boolV cp]⟩
  | replay (ic cp : Bool)
      (hic : ic = x.slotIsConfirm200)
      (hcp : if x.slotIsConfirm200 then cp = x.confirmPublished else cp = true) :
      FaithfulEvent rf ro x ⟨"replay", [boolV ic, boolV cp]⟩

/-- Multi-step stage-faithful recovery/retry trace for `(rf, ro)`. -/
inductive FaithfulRecoveryTrace (rf : RequestIdentity) (ro : RunOutcome) (p : Params) :
    RS → RS → Prop where
  | refl (x : RS) : FaithfulRecoveryTrace rf ro p x x
  | cons {x y z : RS} {e : Event}
      (hstep : step M p (enc x) e = some (enc y))
      (hfaith : FaithfulEvent rf ro x e)
      (hkeep : y.slotOverwritten = x.slotOverwritten)
      (hmon : x.domainCommitted = true →
        y.domainCommitted = true ∧ y.commitCount = x.commitCount ∧
        y.postCommitRuns = x.postCommitRuns ∧ ¬(y.phase = 6 ∧ y.lastAction = 14))
      (rest : FaithfulRecoveryTrace rf ro p y z) :
      FaithfulRecoveryTrace rf ro p x z

theorem FaithfulRecoveryTrace.trans {rf : RequestIdentity} {ro : RunOutcome} {p : Params}
    {x y z : RS} (h1 : FaithfulRecoveryTrace rf ro p x y)
    (h2 : FaithfulRecoveryTrace rf ro p y z) :
    FaithfulRecoveryTrace rf ro p x z := by
  induction h1 with
  | refl _ => exact h2
  | cons hs hf hk hm _ ih => exact .cons hs hf hk hm (ih h2)

theorem FaithfulRecoveryTrace.reachable {rf : RequestIdentity} {ro : RunOutcome} {p : Params}
    {x y : RS} (hr : Reachable M p (enc x)) (ht : FaithfulRecoveryTrace rf ro p x y) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ _ _ ih => exact ih (.step _ hr hs)

/-- Outcome-exact converged terminal predicate under concrete `run()` outcome `ro`. -/
structure ConvergedFor (rf : RequestIdentity) (ro : RunOutcome) (x y : RS) : Prop where
  phase0 : y.phase = 0
  slotDone : y.slotStatus = 2
  replayed : y.lastAction = 7
  keptOverwritten : y.slotOverwritten = x.slotOverwritten
  commitLeOne : y.commitCount ≤ 1
  zeroPostCommit : y.postCommitRuns = 0
  preservesCommitted : x.domainCommitted = true → y.domainCommitted = true ∧ y.commitCount = 1
  confirmPub : y.slotIsConfirm200 = true → y.confirmPublished = true
  outcomeExact : x.domainCommitted = false → x.hasPreparedServiceTx = false → x.slotStatus ≠ 2 →
    match ro with
    | .stagedCommit _ _ =>
        y.domainCommitted = true ∧ y.commitCount = 1 ∧
        y.committedDone = true ∧ y.slotIsConfirm200 = rf.isConfirm
    | .directOk =>
        y.domainCommitted = true ∧ y.commitCount = 1 ∧ y.slotIsConfirm200 = false
    | .apiErrRefusal =>
        y.domainCommitted = false ∧ y.commitCount = 0 ∧ y.slotIsConfirm200 = false

theorem bounds_of_reach {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    Bounds p x := by
  obtain ⟨y, hy, hb⟩ := shape (reachable_inv hr).1
  cases enc_inj hy
  exact hb

theorem props_of_reach {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    Props x :=
  (reachable_inv hr).2 x rfl

/-- Once a board transaction has staged a committed `done` receipt
(`x.committedDone = true`), `finish` produces the exact same next state and
machine `step` result for EVERY `outKind ∈ {0 (ok), 1 (apiErr), 2 (transient)}`. -/
theorem finish_committed_insensitive_to_outKind (p : Params) (x : RS)
    (hb : Bounds p x) (hcd : x.committedDone = true)
    (cd cm ic cp : Bool) {ok1 ok2 : Nat} (h1 : ok1 < 3) (h2 : ok2 < 3) :
    nextFinish x cd cm ok1 ic cp = nextFinish x cd cm ok2 ic cp ∧
    step M p (enc x) ⟨"finish", [boolV cd, boolV cm, enumV ok1, boolV ic, boolV cp]⟩ =
      step M p (enc x) ⟨"finish", [boolV cd, boolV cm, enumV ok2, boolV ic, boolV cp]⟩ := by
  have hnf : nextFinish x cd cm ok1 ic cp = nextFinish x cd cm ok2 ic cp := by
    simp [nextFinish, hcd]
  refine ⟨hnf, ?_⟩
  rw [step_finish p x hb, step_finish p x hb]
  simp [hcd, h1, h2, hnf]

private theorem converged_lift {rf : RequestIdentity} {ro : RunOutcome} {x x1 y : RS}
    (hc : ConvergedFor rf ro x1 y)
    (hkeep : x1.slotOverwritten = x.slotOverwritten)
    (hdom : x.domainCommitted = true → x1.domainCommitted = true)
    (huncom : x.domainCommitted = false → x.hasPreparedServiceTx = false → x.slotStatus ≠ 2 →
      x1.domainCommitted = false ∧ x1.hasPreparedServiceTx = false ∧ x1.slotStatus ≠ 2) :
    ConvergedFor rf ro x y where
  phase0 := hc.phase0
  slotDone := hc.slotDone
  replayed := hc.replayed
  keptOverwritten := hc.keptOverwritten.trans hkeep
  commitLeOne := hc.commitLeOne
  zeroPostCommit := hc.zeroPostCommit
  preservesCommitted hd := hc.preservesCommitted (hdom hd)
  confirmPub := hc.confirmPub
  outcomeExact hd hp hs := by
    obtain ⟨hd1, hp1, hs1⟩ := huncom hd hp hs
    exact hc.outcomeExact hd1 hp1 hs1

private theorem stateMatches_to_idle {rf : RequestIdentity} {x x1 : RS}
    (hmf : StateMatchesIdentity rf x) (hp0 : x1.phase = 0)
    (hs : x1.slotStatus = x.slotStatus) (hla : x1.legacyActive = x.legacyActive)
    (hm : x1.slotMode = x.slotMode) (hn : x1.slotIsNew = x.slotIsNew)
    (hsc : x1.slotSchemaCurrent = x.slotSchemaCurrent)
    (hic : x1.slotIsConfirm200 = x.slotIsConfirm200)
    (hpr : x1.hasPreparedServiceTx = x.hasPreparedServiceTx)
    (hdc : x1.domainCommitted = x.domainCommitted)
    (hcd : x1.committedDone = x.committedDone) :
    StateMatchesIdentity rf x1 := by
  refine ⟨hmf.1, hmf.2.1, ?_, ?_, ?_, fun ⟨_, _, hne⟩ => absurd hp0 hne, ?_⟩
  · simpa [hs, hla, hm, hn, hsc] using hmf.2.2.1
  · simpa [hs, hic] using hmf.2.2.2.1
  · simpa [hpr, hic] using hmf.2.2.2.2.1
  · simpa [hdc, hcd] using hmf.2.2.2.2.2.2

private theorem step_replay_faithful {rf : RequestIdentity} {ro : RunOutcome} {p : Params} {x : RS}
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2)
    (hpub : x.slotIsConfirm200 = true → x.confirmPublished = true) :
    let y := nextReplay x x.slotIsConfirm200 true
    step M p (enc x) ⟨"replay", [boolV x.slotIsConfirm200, boolV true]⟩ = some (enc y) ∧
    FaithfulEvent rf ro x ⟨"replay", [boolV x.slotIsConfirm200, boolV true]⟩ ∧
    y.phase = 0 ∧ y.slotStatus = 2 ∧ y.lastAction = 7 ∧
    y.slotOverwritten = x.slotOverwritten ∧ y.domainCommitted = x.domainCommitted ∧
    y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns ∧
    y.committedDone = x.committedDone ∧ y.slotIsConfirm200 = x.slotIsConfirm200 ∧
    y.confirmPublished = x.confirmPublished := by
  dsimp only
  have hcb : slotConfirmBlockedFn x x.slotIsConfirm200 true = false := by
    cases hc : x.slotIsConfirm200
    · simp [slotConfirmBlockedFn, hc]
    · simp [slotConfirmBlockedFn, hc, hpub hc]
  have hcp : (if x.slotIsConfirm200 then true = x.confirmPublished else true = true) := by
    cases hc : x.slotIsConfirm200
    · simp
    · simp [hpub hc]
  refine ⟨by rw [step_replay, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, hs2⟩)],
    .replay x.slotIsConfirm200 true rfl hcp, ?_⟩
  simp [nextReplay, hcb, hp0, hs2]

private theorem converge_from_done_idle_exact {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧ ConvergedFor rf ro x y ∧
      y.slotIsConfirm200 = x.slotIsConfirm200 ∧
      (x.committedDone = true → y.committedDone = true) ∧
      (x.slotIsConfirm200 = false →
        y.domainCommitted = x.domainCommitted ∧ y.commitCount = x.commitCount) := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, hpr⟩ := P.currentKeyCount
  by_cases hcp : x.slotIsConfirm200 = true ∧ x.confirmPublished = false
  · have hroom : x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps" := by
      intro hdc; simp [hdc] at hcc; omega
    let x1 := nextRecoverBoardTx x
    have hstep1 : step M p (enc x) ⟨"recoverBoardTx", []⟩ = some (enc x1) := by
      rw [step_recoverBoardTx p x hb,
        ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, .inr ⟨hs2, hcp.1, hcp.2⟩, hroom⟩)]
    obtain ⟨hstep2, hfaith2, h2p, h2s, h2a, h2o, h2d, h2c, h2pr, h2cd, h2ic, h2cp⟩ :=
      step_replay_faithful (rf := rf) (ro := ro) (p := p) (x := x1)
        (by simp [x1, nextRecoverBoardTx, hp0]) (by simp [x1, nextRecoverBoardTx])
        (fun _ => by simp [x1, nextRecoverBoardTx])
    refine ⟨nextReplay x1 x1.slotIsConfirm200 true,
      .cons hstep1 .recoverBoardTx (by simp [x1, nextRecoverBoardTx])
        (fun hdc => by simp [x1, nextRecoverBoardTx, hdc, hp0])
        (.cons hstep2 hfaith2 h2o (fun hdc => by simp [h2d, h2c, h2pr, h2p, hdc]) (.refl _)),
      ⟨h2p, h2s, h2a, by simp [nextReplay, x1, nextRecoverBoardTx],
        by rw [h2c]; dsimp [x1, nextRecoverBoardTx]; cases hdc : x.domainCommitted <;> simp [hdc] at hcc ⊢ <;> omega,
        by simp [nextReplay, x1, nextRecoverBoardTx, hpr],
        fun hdc => by simp [nextReplay, x1, nextRecoverBoardTx, hdc] at hcc ⊢; exact hcc,
        fun _ => by rw [h2cp]; simp [x1, nextRecoverBoardTx],
        fun _ _ hne => absurd hs2 hne⟩,
      by rw [h2ic]; simp [x1, nextRecoverBoardTx],
      fun _ => by rw [h2cd]; simp [x1, nextRecoverBoardTx],
      fun hf => absurd hcp.1 (by simp [hf])⟩
  · have hpub : x.slotIsConfirm200 = true → x.confirmPublished = true := by
      intro hx200; cases hcfp : x.confirmPublished
      · exact absurd ⟨hx200, hcfp⟩ hcp
      · rfl
    obtain ⟨hstep, hfaith, hp', hs', ha', ho', hd', hc', hpr', hcd', hic', hcp'⟩ :=
      step_replay_faithful (rf := rf) (ro := ro) (p := p) hp0 hs2 hpub
    refine ⟨nextReplay x x.slotIsConfirm200 true,
      .cons hstep hfaith ho' (fun hdc => by simp [hd', hc', hpr', hp', hdc]) (.refl _),
      ⟨hp', hs', ha', ho',
        by rw [hc']; cases hdc : x.domainCommitted <;> simp [hdc] at hcc <;> omega,
        by simp [hpr', hpr],
        fun hdc => by simp [hd', hc', hdc] at hcc ⊢; exact hcc,
        fun h2 => by rw [hcp']; exact hpub (hic' ▸ h2),
        fun _ _ hne => absurd hs2 hne⟩,
      hic', fun h => hcd'.trans h, fun _ => ⟨hd', hc'⟩⟩

private theorem finish_from_running_committed {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hv : ValidRunOutcome rf ro) (hp6 : x.phase = 6) (hcd : x.committedDone = true) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧ ConvergedFor rf ro x y ∧
      y.committedDone = true ∧ y.slotIsConfirm200 = x.slotIsConfirm200 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, _⟩ := P.currentKeyCount
  let okArg : Nat := if x.lastAction == 13 then 0 else ro.finishOutKind
  have hoklt : okArg < 3 := by
    dsimp [okArg]
    split
    · decide
    · exact hv.finishOutKind_lt
  let cpArg : Bool := if x.slotIsConfirm200 then x.confirmPublished else true
  have hroom : (((!(x.committedDone || true) && (okArg == 0)) ||
      ((x.committedDone || true) && (if x.committedDone then x.committedMatch else true))) &&
      !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps" := by
    intro hc; cases hdc : x.domainCommitted
    · simp [hdc] at hcc; omega
    · simp [hdc] at hc
  let x1 := nextFinish x true true okArg x.slotIsConfirm200 cpArg
  have hstep1 : step M p (enc x)
      ⟨"finish", [boolV true, boolV true, enumV okArg, boolV x.slotIsConfirm200, boolV cpArg]⟩ =
      some (enc x1) := by
    rw [step_finish p x hb]; dsimp only
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hoklt, hp6, hroom⟩)]
  have hfaith1 : FaithfulEvent rf ro x
      ⟨"finish", [boolV true, boolV true, enumV okArg, boolV x.slotIsConfirm200, boolV cpArg]⟩ := by
    refine .finish true true okArg x.slotIsConfirm200 cpArg hcd.symm (fun _ => rfl) ?_
      (fun _ _ => rfl) rfl ?_
    · dsimp [okArg]; split <;> rfl
    · cases hc2 : x.slotIsConfirm200 <;> simp [cpArg, hc2]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  obtain ⟨y, ht2, hc2, hyic, hycd, _⟩ :=
    converge_from_done_idle_exact (rf := rf) (ro := ro) hr1 hmax
      (by simp [x1, nextFinish]) (by simp [x1, nextFinish, hcd])
  have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextFinish]
  refine ⟨y, .cons hstep1 hfaith1 hkeep1 (fun hdc => by simp [x1, nextFinish, hdc]) ht2,
    converged_lift hc2 hkeep1 (fun hdc => by simp [x1, nextFinish, hdc])
      (fun _ _ hne => absurd (P.committedIsDone hcd) hne),
    hycd (by simp [x1, nextFinish, hcd]), hyic.trans (by simp [x1, nextFinish, hcd])⟩

private theorem converge_from_running {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hv : ValidRunOutcome rf ro) (hp6 : x.phase = 6)
    (hcf_dom : rf.isConfirm = true → x.domainCommitted = true → x.committedDone = true) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧ ConvergedFor rf ro x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, _⟩ := P.currentKeyCount
  cases hcd : x.committedDone
  · rcases P.runningAction hp6 with ⟨ha13, hdc1⟩ | ha14
    · have hncf : rf.isConfirm = false := by
        cases hcf : rf.isConfirm
        · rfl
        · exact absurd (hcf_dom hcf hdc1) (by simp [hcd])
      let x1 := nextFinish x false true 0 false true
      have hstep1 : step M p (enc x)
          ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ = some (enc x1) := by
        rw [step_finish p x hb]; dsimp only
        rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp6, fun hc => by simp [hdc1] at hc⟩)]
      have hfaith1 : FaithfulEvent rf ro x
          ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ :=
        .finish false true 0 false true hcd.symm (fun h => by cases h) (by simp [ha13])
          (fun hcf _ => absurd hcf (by simp [hncf])) rfl (by simp)
      have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextFinish]
      obtain ⟨y, ht2, hc2, _, _, _⟩ :=
        converge_from_done_idle_exact (rf := rf) (ro := ro) (.step _ hr hstep1) hmax
          (by simp [x1, nextFinish]) (by simp [x1, nextFinish, hcd])
      exact ⟨y, .cons hstep1 hfaith1 hkeep1 (fun hdc => by simp [x1, nextFinish, hdc]) ht2,
        converged_lift hc2 hkeep1 (fun hdc => by simp [x1, nextFinish, hdc])
          (fun h => absurd hdc1 (by simp [h]))⟩
    · have hdc0 : x.domainCommitted = false := P.runDomainUncommitted hp6 ha14 hcd
      have hnp : x.hasPreparedServiceTx = false := by
        cases hpr : x.hasPreparedServiceTx
        · rfl
        · exact absurd hp6 (P.preparedBlocksProgress hpr).2.2.1
      cases ro with
      | stagedCommit published ok =>
        have hroom : (true && !x.domainCommitted) = true → x.commitCount + 1 ≤ p "maxOps" := by
          intro _; simp [hdc0] at hcc; omega
        let x1 := nextStageTxCommit x true rf.isConfirm published
        have hstep1 : step M p (enc x)
            ⟨"stageTxCommit", [boolV true, boolV rf.isConfirm, boolV published]⟩ = some (enc x1) := by
          rw [step_stageTxCommit p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp6, ha14, hnp, hcd, hroom⟩)]
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextStageTxCommit]
        obtain ⟨y, ht2, hc2, hycd, hyic⟩ :=
          finish_from_running_committed (rf := rf) (ro := .stagedCommit published ok)
            (.step _ hr hstep1) hmax hv (by simp [x1, nextStageTxCommit, hp6]) (by simp [x1, nextStageTxCommit])
        refine ⟨y, .cons hstep1 (.stageTxCommit published ok rfl) hkeep1 (fun h => by simp [hdc0] at h) ht2,
          { hc2 with
            keptOverwritten := hc2.keptOverwritten.trans hkeep1
            preservesCommitted := fun h => by simp [hdc0] at h
            outcomeExact := fun _ _ _ => ?_ }⟩
        obtain ⟨hyd, hyc⟩ := hc2.preservesCommitted (by simp [x1, nextStageTxCommit])
        exact ⟨hyd, hyc, hycd, hyic.trans (by simp [x1, nextStageTxCommit])⟩
      | directOk =>
        have hncf : rf.isConfirm = false := hv
        have hroom : (((!(x.committedDone || false) && (0 == 0)) ||
            ((x.committedDone || false) && (if x.committedDone then x.committedMatch else true))) &&
            !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps" := by
          intro _; simp [hdc0] at hcc; omega
        let x1 := nextFinish x false true 0 false true
        have hstep1 : step M p (enc x)
            ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_finish p x hb]; dsimp only
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp6, hroom⟩)]
        have hfaith1 : FaithfulEvent rf .directOk x
            ⟨"finish", [boolV false, boolV true, enumV 0, boolV false, boolV true]⟩ :=
          .finish false true 0 false true hcd.symm (fun h => by cases h) (by simp [ha14, RunOutcome.finishOutKind])
            (fun hcf _ => absurd hcf (by simp [hncf])) rfl (by simp)
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextFinish]
        obtain ⟨y, ht2, hc2, hyic, _, _⟩ :=
          converge_from_done_idle_exact (rf := rf) (ro := .directOk) (.step _ hr hstep1) hmax
            (by simp [x1, nextFinish]) (by simp [x1, nextFinish, hcd])
        refine ⟨y, .cons hstep1 hfaith1 hkeep1 (fun h => by simp [hdc0] at h) ht2,
          { hc2 with
            keptOverwritten := hc2.keptOverwritten.trans hkeep1
            preservesCommitted := fun h => by simp [hdc0] at h
            outcomeExact := fun _ _ _ => ?_ }⟩
        obtain ⟨hyd, hyc⟩ := hc2.preservesCommitted (by simp [x1, nextFinish, hcd])
        exact ⟨hyd, hyc, hyic.trans (by simp [x1, nextFinish, hcd])⟩
      | apiErrRefusal =>
        let x1 := nextFinish x false true 1 false true
        have hstep1 : step M p (enc x)
            ⟨"finish", [boolV false, boolV true, enumV 1, boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_finish p x hb]; dsimp only
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp6, fun hc => by simp [hcd] at hc⟩)]
        have hfaith1 : FaithfulEvent rf .apiErrRefusal x
            ⟨"finish", [boolV false, boolV true, enumV 1, boolV false, boolV true]⟩ :=
          .finish false true 1 false true hcd.symm (fun h => by cases h)
            (by simp [ha14, RunOutcome.finishOutKind]) (fun _ h0 => by cases h0) rfl (by simp)
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextFinish]
        obtain ⟨y, ht2, hc2, hyic, _, hync⟩ :=
          converge_from_done_idle_exact (rf := rf) (ro := .apiErrRefusal) (.step _ hr hstep1) hmax
            (by simp [x1, nextFinish]) (by simp [x1, nextFinish, hcd])
        obtain ⟨hyd, hyc⟩ := hync (by simp [x1, nextFinish, hcd])
        exact ⟨y, .cons hstep1 hfaith1 hkeep1 (fun h => by simp [hdc0] at h) ht2,
          { hc2 with
            keptOverwritten := hc2.keptOverwritten.trans hkeep1
            preservesCommitted := fun h => by simp [hdc0] at h
            outcomeExact := fun _ _ _ =>
              ⟨hyd.trans (by simp [x1, nextFinish, hcd, hdc0]),
                hyc.trans (by simp [x1, nextFinish, hcd]; simp [hdc0] at hcc; exact hcc),
                hyic.trans (by simp [x1, nextFinish, hcd])⟩ }⟩
  · obtain ⟨y, ht, hc, _, _⟩ := finish_from_running_committed (rf := rf) (ro := ro) hr hmax hv hp6 hcd
    exact ⟨y, ht, hc⟩

private theorem converge_from_phase2 {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hv : ValidRunOutcome rf ro) (hp2 : x.phase = 2)
    (hcf_dom : rf.isConfirm = true → x.domainCommitted = true → x.committedDone = true) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧ ConvergedFor rf ro x y := by
  have hb := bounds_of_reach hr
  let x1 := nextInspectApplied x x.domainCommitted
  have hstep1 : step M p (enc x) ⟨"inspectApplied", [boolV x.domainCommitted]⟩ = some (enc x1) := by
    rw [step_inspectApplied p x hb,
      ite_eq_left_of_eq_true _ _ (eq_true ⟨hp2, fun hc => by cases hdc : x.domainCommitted <;> simp [hdc] at hc⟩)]
  have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextInspectApplied]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  cases hdc : x.domainCommitted
  · have hx1dc : x1.domainCommitted = false := by simp [x1, nextInspectApplied, hdc]
    let x2 := nextGateCheckPending x1 true
    have hstep2 : step M p (enc x1) ⟨"gateCheckPending", [boolV true]⟩ = some (enc x2) := by
      rw [step_gateCheckPending p x1 (bounds_of_reach hr1),
        ite_eq_left_of_eq_true _ _ (eq_true ⟨by simp [x1, nextInspectApplied, hdc], by simp [hx1dc]⟩)]
    have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextGateCheckPending]
    obtain ⟨y, ht3, hc3⟩ := converge_from_running (rf := rf) (ro := ro) (.step _ hr1 hstep2) hmax hv
      (by simp [x2, nextGateCheckPending]) (fun _ h => by simp [x2, nextGateCheckPending, hx1dc] at h)
    exact ⟨y, .cons hstep1 (.inspectApplied x.domainCommitted rfl) hkeep1
        (fun h => by simp [hdc] at h)
        (.cons hstep2 (.gateCheckPending true) hkeep2 (fun h => by simp [hx1dc] at h) ht3),
      converged_lift hc3 (hkeep2.trans hkeep1) (fun h => by simp [hdc] at h)
        (fun _ hp hs => ⟨by simp [x2, nextGateCheckPending, hx1dc],
          by simp [x2, nextGateCheckPending, x1, nextInspectApplied, hp],
          by simp [x2, nextGateCheckPending, x1, nextInspectApplied, hs]⟩)⟩
  · obtain ⟨y, ht2, hc2⟩ := converge_from_running (rf := rf) (ro := ro) hr1 hmax hv
      (by simp [x1, nextInspectApplied, hdc]) (fun hcf _ => hcf_dom hcf hdc)
    exact ⟨y, .cons hstep1 (.inspectApplied x.domainCommitted rfl) hkeep1
        (fun h => by simp [x1, nextInspectApplied, h]) ht2,
      converged_lift hc2 hkeep1 (fun h => by simp [x1, nextInspectApplied, h]) (fun h => by simp [hdc] at h)⟩

private theorem converge_from_idle {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hv : ValidRunOutcome rf ro) (hp0 : x.phase = 0)
    (hmf : StateMatchesIdentity rf x) (hrecov : RecoverableRequest rf x) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧ ConvergedFor rf ro x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, _⟩ := P.currentKeyCount
  obtain ⟨hrfm, _, hocc, _, _, _, hcf_dom⟩ := hmf
  by_cases hprep : x.hasPreparedServiceTx = true
  · have hroom : x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps" := by
      intro hdc; simp [hdc] at hcc; omega
    let x1 := nextRecoverBoardTx x
    have hstep1 : step M p (enc x) ⟨"recoverBoardTx", []⟩ = some (enc x1) := by
      rw [step_recoverBoardTx p x hb,
        ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, .inl hprep, hroom⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextRecoverBoardTx]
    obtain ⟨y, ht2, hc2, _, _, _⟩ :=
      converge_from_done_idle_exact (rf := rf) (ro := ro) (.step _ hr hstep1) hmax
        (by simp [x1, nextRecoverBoardTx, hp0]) (by simp [x1, nextRecoverBoardTx])
    exact ⟨y, .cons hstep1 .recoverBoardTx hkeep1 (fun hdc => by simp [x1, nextRecoverBoardTx, hdc, hp0]) ht2,
      converged_lift hc2 hkeep1 (fun hdc => by simp [x1, nextRecoverBoardTx, hdc])
        (fun _ hnp _ => absurd hprep (by simp [hnp]))⟩
  · have hnp : x.hasPreparedServiceTx = false := by
      cases h : x.hasPreparedServiceTx
      · rfl
      · exact absurd h hprep
    have hstat : x.slotStatus = 0 ∨ x.slotStatus = 1 ∨ x.slotStatus = 2 := by have := hb.status; omega
    rcases hstat with hs0 | hs1 | hs2
    · cases hla : x.legacyActive
      · have hdc : x.domainCommitted = false := (P.emptyUncommitted hs0 hla).1
        let x1 := nextLookup x rf.mode true false 0 false true rf.isNew rf.schemaCurrent false true
        have hstep1 : step M p (enc x)
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 0,
              boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inl ⟨hs0, hla⟩⟩)]
        have hfaith1 : FaithfulEvent rf ro x
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 0,
              boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ :=
          .lookup rf.mode true false 0 false true rf.isNew rf.schemaCurrent false true
            rfl rfl (by simp [hs0]) rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0]) (by simp [hs0])
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
        have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
        have hx1dc : x1.domainCommitted = false := by simp [x1, nextLookup, hdc]
        have hx1m : x1.slotMode = rf.mode := by simp [x1, nextLookup]
        have hx1s : x1.slotStatus = 0 := by simp [x1, nextLookup, hs0]
        let x2 := nextGateCheckNew x1 true
        have hstep2 : step M p (enc x1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc x2) := by
          rw [step_gateCheckNew p x1 (bounds_of_reach hr1),
            ite_eq_left_of_eq_true _ _ (eq_true ⟨by simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla], by simp [hx1dc]⟩)]
        have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextGateCheckNew]
        have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
        have hmode2 : rf.mode = 0 ∨ rf.mode = 1 := by omega
        rcases hmode2 with hm0 | hm1
        · obtain ⟨y, ht3, hc3⟩ := converge_from_running (rf := rf) (ro := ro) hr2 hmax hv
            (by simp [x2, nextGateCheckNew, hx1m, hm0]) (fun _ h => by simp [x2, nextGateCheckNew, hx1dc] at h)
          exact ⟨y, .cons hstep1 hfaith1 hkeep1 (fun h => by simp [hdc] at h)
              (.cons hstep2 (.gateCheckNew true) hkeep2 (fun h => by simp [hx1dc] at h) ht3),
            converged_lift hc3 (hkeep2.trans hkeep1) (fun h => by simp [hdc] at h)
              (fun _ _ _ => ⟨by simp [x2, nextGateCheckNew, hx1dc],
                by simp [x2, nextGateCheckNew, x1, nextLookup, hnp],
                by simp [x2, nextGateCheckNew, hx1m, hm0]⟩)⟩
        · have hx2s : x2.slotStatus = 0 := by simp [x2, nextGateCheckNew, hx1m, hm1, hx1s]
          have hx2dc : x2.domainCommitted = false := by simp [x2, nextGateCheckNew, hx1dc]
          have hx2np : x2.hasPreparedServiceTx = false := by simp [x2, nextGateCheckNew, x1, nextLookup, hnp]
          let x3 := nextSlotPendingTxCheck x2 false
          have hstep3 : step M p (enc x2) ⟨"slotPendingTxCheck", [boolV false]⟩ = some (enc x3) := by
            rw [step_slotPendingTxCheck p x2 (bounds_of_reach hr2),
              ite_eq_left_of_eq_true _ _ (eq_true ⟨by simp [x2, nextGateCheckNew, hx1m, hm1], by simp [hx2dc]⟩)]
          have hkeep3 : x3.slotOverwritten = x2.slotOverwritten := by
            simp [x3, nextSlotPendingTxCheck, hx2np, hx2s]
          obtain ⟨y, ht4, hc4⟩ := converge_from_running (rf := rf) (ro := ro) (.step _ hr2 hstep3) hmax hv
            (by simp [x3, nextSlotPendingTxCheck, hx2np]) (fun _ h => by simp [x3, nextSlotPendingTxCheck, hx2np, hx2dc] at h)
          exact ⟨y, .cons hstep1 hfaith1 hkeep1 (fun h => by simp [hdc] at h)
              (.cons hstep2 (.gateCheckNew true) hkeep2 (fun h => by simp [hx1dc] at h)
                (.cons hstep3 (.slotPendingTxCheck false (fun _ => hx2s)) hkeep3 (fun h => by simp [hx2dc] at h) ht4)),
            converged_lift hc4 (hkeep3.trans (hkeep2.trans hkeep1)) (fun h => by simp [hdc] at h)
              (fun _ _ _ => ⟨by simp [x3, nextSlotPendingTxCheck, hx2np, hx2dc],
                by simp [x3, nextSlotPendingTxCheck, hx2np],
                by simp [x3, nextSlotPendingTxCheck, hx2np]⟩)⟩
      · obtain ⟨hm_eq, _, _⟩ := hocc (.inr hla)
        have hm0 : x.slotMode = 0 := by
          have := hb.mode; by_cases h1 : x.slotMode = 1
          · have := P.liveNoLegacy h1; simp [hla] at this
          · omega
        have hrf0 : rf.mode = 0 := hm_eq.symm.trans hm0
        have hnot_ln : (rf.isNew && !rf.schemaCurrent) = false := by
          have hnr := hrecov (.inr hla)
          cases hn : rf.isNew <;> cases hs : rf.schemaCurrent <;> simp_all
        let x1 := nextLookup x rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
        have hstep1 : step M p (enc x)
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
              boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inr hm_eq⟩)]
        have hfaith1 : FaithfulEvent rf ro x
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
              boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ :=
          .lookup rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
            rfl rfl (by simp [hs0]) rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0]) (by simp [hs0])
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
        have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
        have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
        have hx1ln : (x1.slotIsNew && !x1.slotSchemaCurrent) = false := by
          simpa [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0] using hnot_ln
        let x2 := nextPendingTxCheck x1 false
        have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc x2) := by
          rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true (by simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0]))]
        have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextPendingTxCheck]
        obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 (rf := rf) (ro := ro) (.step _ hr1 hstep2) hmax hv
          (by simp [x2, nextPendingTxCheck, hx1np, hx1ln]) (by simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcf_dom)
        exact ⟨y, .cons hstep1 hfaith1 hkeep1
            (fun hdc => by simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0, hdc])
            (.cons hstep2 (.pendingTxCheck false hx1np.symm) hkeep2
              (fun hdc => by simp [x2, nextPendingTxCheck, hx1np, hx1ln, hdc]) ht3),
          converged_lift hc3 (hkeep2.trans hkeep1)
            (fun hdc => by simp [x2, nextPendingTxCheck, x1, nextLookup, hdc])
            (fun hd _ _ => ⟨by simp [x2, nextPendingTxCheck, x1, nextLookup, hd],
              by simp [x2, nextPendingTxCheck, hx1np],
              by simp [x2, nextPendingTxCheck, x1, nextLookup, hs0]⟩)⟩
    · obtain ⟨hm_eq, _, _⟩ := hocc (.inl (by omega))
      have hsh : slotHitFn x rf.mode true = true := by simp [slotHitFn, hs1]
      have hsc1 : x.slotSchemaCurrent = true := P.pendingSchemaCurrent hs1
      let x1 := nextLookup x rf.mode true true 0 false true rf.isNew rf.schemaCurrent false true
      have hstep1 : step M p (enc x)
          ⟨"lookup", [enumV rf.mode, boolV true, boolV true, enumV 0,
            boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
            boolV false, boolV true]⟩ = some (enc x1) := by
        rw [step_lookup p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inr hm_eq⟩)]
      have hfaith1 : FaithfulEvent rf ro x
          ⟨"lookup", [enumV rf.mode, boolV true, boolV true, enumV 0,
            boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
            boolV false, boolV true]⟩ :=
        .lookup rf.mode true true 0 false true rf.isNew rf.schemaCurrent false true
          rfl rfl (by simp [hs1]) rfl rfl rfl (by simp [hs1]) (by simp [hs1]) (by simp [hs1])
      have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
      have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
      have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
      have hx1sc : x1.slotSchemaCurrent = true := by simp [x1, nextLookup, hsh, hs1, hsc1]
      let x2 := nextPendingTxCheck x1 false
      have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc x2) := by
        rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true (by simp [x1, nextLookup, hsh, hs1]))]
      have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextPendingTxCheck]
      obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 (rf := rf) (ro := ro) (.step _ hr1 hstep2) hmax hv
        (by simp [x2, nextPendingTxCheck, hx1np, hx1sc]) (by simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcf_dom)
      exact ⟨y, .cons hstep1 hfaith1 hkeep1 (fun hdc => by simp [x1, nextLookup, hsh, hs1, hdc])
          (.cons hstep2 (.pendingTxCheck false hx1np.symm) hkeep2
            (fun hdc => by simp [x2, nextPendingTxCheck, hx1np, hx1sc, hdc]) ht3),
        converged_lift hc3 (hkeep2.trans hkeep1)
          (fun hdc => by simp [x2, nextPendingTxCheck, x1, nextLookup, hdc])
          (fun hd _ _ => ⟨by simp [x2, nextPendingTxCheck, x1, nextLookup, hd],
            by simp [x2, nextPendingTxCheck, hx1np],
            by simp [x2, nextPendingTxCheck, x1, nextLookup, hs1]⟩)⟩
    · obtain ⟨y, ht, hc, _, _, _⟩ := converge_from_done_idle_exact (rf := rf) (ro := ro) hr hmax hp0 hs2
      exact ⟨y, ht, hc⟩

/-- Universal stage-faithful, outcome-bound crash-replay convergence theorem for
BOTH `scoped` (including `confirm:` staged and revision-conflict paths) and
EVERY currently occupying `liveSlot` key (Key A, B, C, ...). -/
theorem crash_replay_converges {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hv : ValidRunOutcome rf ro) (hmf : StateMatchesIdentity rf x)
    (hrecov : RecoverableRequest rf x) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧ ConvergedFor rf ro x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hph : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨
      x.phase = 4 ∨ x.phase = 5 ∨ x.phase = 6 := by have := hb.phase; omega
  have hcf_dom := hmf.2.2.2.2.2.2
  rcases hph with hp0 | hp1 | hp2 | hp3 | hp4 | hp5 | hp6
  · exact converge_from_idle hr hmax hv hp0 hmf hrecov
  · let x1 := nextPendingTxCheck x x.hasPreparedServiceTx
    have hstep1 : step M p (enc x) ⟨"pendingTxCheck", [boolV x.hasPreparedServiceTx]⟩ = some (enc x1) := by
      rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hp1)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextPendingTxCheck]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc
      refine ⟨by simp [x1, nextPendingTxCheck, hdc], by simp [x1, nextPendingTxCheck],
        by simp [x1, nextPendingTxCheck], ?_⟩
      dsimp [x1, nextPendingTxCheck]; split <;> simp; split <;> simp
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    cases hprp : x.hasPreparedServiceTx
    · have hnot_ln : (x.slotIsNew && !x.slotSchemaCurrent) = false := by
        rcases P.pendingPhaseBacked (.inl hp1) with hs1 | hla
        · simp [P.pendingSchemaCurrent hs1]
        · obtain ⟨_, hnew, hsc⟩ := hmf.2.2.1 (.inr hla)
          have hnr := hrecov (.inr hla); rw [hnew, hsc]
          cases hn : rf.isNew <;> cases hs : rf.schemaCurrent <;> simp_all
      obtain ⟨y, ht2, hc2⟩ := converge_from_phase2 (rf := rf) (ro := ro) hr1 hmax hv
        (by simp [x1, nextPendingTxCheck, hprp, hnot_ln]) (by simpa [x1, nextPendingTxCheck] using hcf_dom)
      exact ⟨y, .cons hstep1 (.pendingTxCheck x.hasPreparedServiceTx rfl) hkeep1 hmon1 ht2,
        converged_lift hc2 hkeep1 (fun hdc => (hmon1 hdc).1)
          (fun hd hp hs => ⟨by simp [x1, nextPendingTxCheck, hd],
            by simp [x1, nextPendingTxCheck, hp], by simp [x1, nextPendingTxCheck, hs]⟩)⟩
    · have hx1p : x1.phase = 0 := by simp [x1, nextPendingTxCheck, hprp]
      have hx1mf := stateMatches_to_idle hmf hx1p (by simp [x1, nextPendingTxCheck])
        (by simp [x1, nextPendingTxCheck]) (by simp [x1, nextPendingTxCheck])
        (by simp [x1, nextPendingTxCheck]) (by simp [x1, nextPendingTxCheck])
        (by simp [x1, nextPendingTxCheck]) (by simp [x1, nextPendingTxCheck])
        (by simp [x1, nextPendingTxCheck]) (by simp [x1, nextPendingTxCheck])
      obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hv hx1p hx1mf
        (by simpa [RecoverableRequest, x1, nextPendingTxCheck] using hrecov)
      exact ⟨y, .cons hstep1 (.pendingTxCheck x.hasPreparedServiceTx rfl) hkeep1 hmon1 ht2,
        converged_lift hc2 hkeep1 (fun hdc => (hmon1 hdc).1) (fun _ hp _ => absurd hprp (by simp [hp]))⟩
  · exact converge_from_phase2 (rf := rf) (ro := ro) hr hmax hv hp2 hcf_dom
  · have hdc0 : x.domainCommitted = false := P.needCheckPendingUncommitted hp3
    let x1 := nextGateCheckPending x true
    have hstep1 : step M p (enc x) ⟨"gateCheckPending", [boolV true]⟩ = some (enc x1) := by
      rw [step_gateCheckPending p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp3, by simp [hdc0]⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextGateCheckPending]
    obtain ⟨y, ht2, hc2⟩ := converge_from_running (rf := rf) (ro := ro) (.step _ hr hstep1) hmax hv
      (by simp [x1, nextGateCheckPending]) (fun _ h => by simp [x1, nextGateCheckPending, hdc0] at h)
    exact ⟨y, .cons hstep1 (.gateCheckPending true) hkeep1 (fun h => by simp [hdc0] at h) ht2,
      converged_lift hc2 hkeep1 (fun h => by simp [hdc0] at h)
        (fun hd hp hs => ⟨by simp [x1, nextGateCheckPending, hd],
          by simp [x1, nextGateCheckPending, hp], by simp [x1, nextGateCheckPending, hs]⟩)⟩
  · let x1 := nextGateCheckNew x false
    have hstep1 : step M p (enc x) ⟨"gateCheckNew", [boolV false]⟩ = some (enc x1) := by
      rw [step_gateCheckNew p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp4, by simp⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextGateCheckNew]
    have hx1p : x1.phase = 0 := by simp [x1, nextGateCheckNew]
    have hx1mf := stateMatches_to_idle hmf hx1p (by simp [x1, nextGateCheckNew])
      (by simp [x1, nextGateCheckNew]) (by simp [x1, nextGateCheckNew])
      (by simp [x1, nextGateCheckNew]) (by simp [x1, nextGateCheckNew])
      (by simp [x1, nextGateCheckNew]) (by simp [x1, nextGateCheckNew])
      (by simp [x1, nextGateCheckNew]) (by simp [x1, nextGateCheckNew])
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle (.step _ hr hstep1) hmax hv hx1p hx1mf
      (by simpa [RecoverableRequest, x1, nextGateCheckNew] using hrecov)
    exact ⟨y, .cons hstep1 (.gateCheckNew false) hkeep1 (fun hdc => by simp [x1, nextGateCheckNew, hdc]) ht2,
      converged_lift hc2 hkeep1 (fun hdc => by simp [x1, nextGateCheckNew, hdc])
        (fun hd hp hs => ⟨by simp [x1, nextGateCheckNew, hd],
          by simp [x1, nextGateCheckNew, hp], by simp [x1, nextGateCheckNew, hs]⟩)⟩
  · let x1 := nextSlotPendingTxCheck x true
    have hstep1 : step M p (enc x) ⟨"slotPendingTxCheck", [boolV true]⟩ = some (enc x1) := by
      rw [step_slotPendingTxCheck p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp5, by simp⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextSlotPendingTxCheck]
    have hx1p : x1.phase = 0 := by simp [x1, nextSlotPendingTxCheck]
    have hx1mf := stateMatches_to_idle hmf hx1p (by simp [x1, nextSlotPendingTxCheck])
      (by simp [x1, nextSlotPendingTxCheck]) (by simp [x1, nextSlotPendingTxCheck])
      (by simp [x1, nextSlotPendingTxCheck]) (by simp [x1, nextSlotPendingTxCheck])
      (by simp [x1, nextSlotPendingTxCheck]) (by simp [x1, nextSlotPendingTxCheck])
      (by simp [x1, nextSlotPendingTxCheck]) (by simp [x1, nextSlotPendingTxCheck])
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle (.step _ hr hstep1) hmax hv hx1p hx1mf
      (by simpa [RecoverableRequest, x1, nextSlotPendingTxCheck] using hrecov)
    exact ⟨y, .cons hstep1 (.slotPendingTxCheck true (fun h => by cases h)) hkeep1
        (fun hdc => by simp [x1, nextSlotPendingTxCheck, hdc]) ht2,
      converged_lift hc2 hkeep1 (fun hdc => by simp [x1, nextSlotPendingTxCheck, hdc])
        (fun hd hp hs => ⟨by simp [x1, nextSlotPendingTxCheck, hd],
          by simp [x1, nextSlotPendingTxCheck, hp], by simp [x1, nextSlotPendingTxCheck, hs]⟩)⟩
  · exact converge_from_running (rf := rf) (ro := ro) hr hmax hv hp6 hcf_dom

/-- Staged-commit convergence theorem for a `confirm:` request that crashed
after persisting `pending`, for ANY `published : Bool` and ANY `ok < 3`
(including transient `ok = 2` on an unpublished transaction). -/
theorem confirm_pending_crash_staged_converges {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hcf : rf.isConfirm = true) (hmf : StateMatchesIdentity rf x)
    (hs1 : x.slotStatus = 1)
    (hdc0 : x.domainCommitted = false) (hnp : x.hasPreparedServiceTx = false)
    (published : Bool) {ok : Nat} (hok : ok < 3) :
    ∃ y, FaithfulRecoveryTrace rf (.stagedCommit published ok) p x y ∧
      ConvergedFor rf (.stagedCommit published ok) x y ∧
      y.domainCommitted = true ∧ y.commitCount = 1 ∧
      y.committedDone = true ∧ y.slotIsConfirm200 = true ∧
      y.confirmPublished = true ∧ y.postCommitRuns = 0 := by
  have hrec : RecoverableRequest rf x := by
    intro _ ⟨hnew, _⟩; simp [(hmf.2.1 hcf).2] at hnew
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rf) (ro := .stagedCommit published ok)
    hr hmax hok hmf hrec
  obtain ⟨hyd, hyc, hycd, hyic⟩ := hc.outcomeExact hdc0 hnp (by omega)
  have hyic' : y.slotIsConfirm200 = true := hyic.trans hcf
  exact ⟨y, ht, hc, hyd, hyc, hycd, hyic', hc.confirmPub hyic', hc.zeroPostCommit⟩

/-- Deterministic-conflict convergence theorem for a `confirm:` request that
crashed after persisting `pending` (e.g. concurrent card update caused stale
`ExpectedRevision` `apiErr` without staging 200 OK). -/
theorem confirm_pending_crash_apierr_converges {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hcf : rf.isConfirm = true) (hmf : StateMatchesIdentity rf x)
    (hs1 : x.slotStatus = 1)
    (hdc0 : x.domainCommitted = false) (hnp : x.hasPreparedServiceTx = false) :
    ∃ y, FaithfulRecoveryTrace rf .apiErrRefusal p x y ∧
      ConvergedFor rf .apiErrRefusal x y ∧
      y.domainCommitted = false ∧ y.commitCount = 0 ∧
      y.slotIsConfirm200 = false ∧ y.postCommitRuns = 0 := by
  have hrec : RecoverableRequest rf x := by
    intro _ ⟨hnew, _⟩; simp [(hmf.2.1 hcf).2] at hnew
  obtain ⟨y, ht, hc⟩ := crash_replay_converges (rf := rf) (ro := .apiErrRefusal)
    hr hmax trivial hmf hrec
  obtain ⟨hyd, hyc, hyic⟩ := hc.outcomeExact hdc0 hnp (by omega)
  exact ⟨y, ht, hc, hyd, hyc, hyic, hc.zeroPostCommit⟩

/-- Conservative terminal theorem for legacy schema-0 pending `new` receipts. -/
theorem legacy_new_pending_conservative_terminal {rf : RequestIdentity} {ro : RunOutcome}
    {p : Params} {x : RS} (hr : Reachable M p (enc x))
    (hp0 : x.phase = 0) (hs0 : x.slotStatus = 0) (hla : x.legacyActive = true)
    (hnp : x.hasPreparedServiceTx = false)
    (hmf : StateMatchesIdentity rf x)
    (hnew : rf.isNew = true) (hsch : rf.schemaCurrent = false) :
    ∃ y, FaithfulRecoveryTrace rf ro p x y ∧
      y.phase = 0 ∧ y.lastAction = 4 ∧
      y.slotStatus = 0 ∧ y.legacyActive = true ∧
      y.domainCommitted = x.domainCommitted ∧
      y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hm_eq, _, _⟩ := hmf.2.2.1 (.inr hla)
  have hm0 : x.slotMode = 0 := by
    have := hb.mode; by_cases h1 : x.slotMode = 1
    · have := P.liveNoLegacy h1; simp [hla] at this
    · omega
  have hrf0 : rf.mode = 0 := hm_eq.symm.trans hm0
  let x1 := nextLookup x rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
  have hstep1 : step M p (enc x)
      ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
        boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
        boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_lookup p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hmf.1, by decide, hp0, .inr hm_eq⟩)]
  have hfaith1 : FaithfulEvent rf ro x
      ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
        boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
        boolV false, boolV true]⟩ :=
    .lookup rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
      rfl rfl (by simp [hs0]) rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0]) (by simp [hs0])
  have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
  let y := nextPendingTxCheck x1 false
  have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc y) := by
    rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true (by simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0]))]
  refine ⟨y, .cons hstep1 hfaith1 (by simp [x1, nextLookup])
      (fun hdc => by simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0, hdc])
      (.cons hstep2 (.pendingTxCheck false hx1np.symm) (by simp [y, nextPendingTxCheck])
        (fun hdc => by
          have hdc0 : x.domainCommitted = true := by simpa [x1, nextLookup] using hdc
          simp [y, nextPendingTxCheck, x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn,
            hs0, hla, hrf0, hnp, hnew, hsch, hdc0])
        (.refl _)), ?_⟩
  simp [y, nextPendingTxCheck, x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn,
    hs0, hla, hrf0, hnp, hnew, hsch]

def audited : List Lean.Name := [
  ``finish_committed_insensitive_to_outKind,
  ``crash_replay_converges,
  ``confirm_pending_crash_staged_converges,
  ``confirm_pending_crash_apierr_converges,
  ``legacy_new_pending_conservative_terminal
]

end KanderFormal.Proofs.ServerReceiptRecovery

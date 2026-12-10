import KanderFormal.Proofs.ServerReceipt

/-! Crash-replay convergence proofs for `Machines.ServerReceipt` (E6).

## Trusted Computing Base (TCB) assumptions for crash-replay convergence

`crash_replay_converges`, `legacy_new_pending_conservative_terminal`, and the
constructive witnesses in `ServerReceiptWitnesses.lean` hold under these
explicit operational assumptions of the `internal/server` storage shell:

1. **Atomic board transactions**: `internal/board` transaction commit/recovery
   is atomic and durable; `recoverBoardTx` models `board.Recover` / index
   rebuild completing any prepared `serviceGroup` transaction (including staged
   done receipts and confirmation publications) before serving normal retries.
2. **Atomic receipt persistence**: `stageReceiptAt` / `writeJSON` writes
   receipt files atomically (`fs.WriteTextAtomic`), so a persisted receipt is
   either absent, `pending`, or `done` with complete JSON fields.
3. **Accurate inspection predicates**: `RequireNoPendingFor(serviceGroup)`
   returns an error whenever a prepared service-group board transaction exists
   (`hp = x.hasPreparedServiceTx`); `applied()` returns `true` iff a non-staged
   domain effect has landed on disk (`aok = x.domainCommitted`);
   `RequirePublishedOperation` reflects `confirmPublished` faithfully.
4. **Same-request retry fidelity (`FaithfulEvent`)**: the client retries the
   exact same `(key, operation, digest, mode)` with the real persisted receipt
   metadata (`isNew`, `schemaCurrent`, `isConfirm200`, `legacyStatus`), without
   altering request facts across retries and without a later key overwriting
   the currently occupying `liveSlot` during its own recovery.
5. **Eventual external check & non-transient completion**: for recoverable
   requests (explicitly excluding legacy schema-0 pending `new` intents, which
   are proved separately to terminate conservatively with `refuseLegacyNew`),
   an unapplied request's `check()` eventually succeeds and its domain run
   eventually completes with a non-transient outcome.
6. **Bounded step budget**: `p "maxOps" ≥ 1` so at least one domain commit can
   be recorded in the bounded counter model. -/
namespace KanderFormal.Proofs.ServerReceiptRecovery

open KanderFormal KanderFormal.Machines.ServerReceipt
open KanderFormal.Proofs.Scalar KanderFormal.Proofs.ServerReceipt

/-- Immutable identity and persisted-record facts of the single retried request. -/
structure RequestFacts where
  mode : Nat
  isNew : Bool
  schemaCurrent : Bool
  isConfirm200 : Bool

/-- Consistency between a machine state `x` and the concrete request facts `rf`. -/
def StateMatchesFacts (rf : RequestFacts) (x : RS) : Prop :=
  rf.mode < 2 ∧
  ((x.slotStatus ≠ 0 ∨ x.legacyActive = true) →
    x.slotMode = rf.mode ∧ x.slotIsNew = rf.isNew ∧ x.slotSchemaCurrent = rf.schemaCurrent) ∧
  (x.slotStatus = 2 → x.slotIsConfirm200 = rf.isConfirm200) ∧
  (x.hasPreparedServiceTx = true → x.slotIsConfirm200 = rf.isConfirm200) ∧
  (x.slotStatus = 0 ∧ x.legacyActive = false ∧ x.phase ≠ 0 → x.slotMode = rf.mode)

/-- Recoverability precondition: the state is NOT a pending legacy schema-0 `new`
receipt (which production conservatively refuses with `CodeEvidenceIncomplete`). -/
def RecoverableRequest (rf : RequestFacts) (x : RS) : Prop :=
  (x.slotStatus = 1 ∨ x.legacyActive = true) →
    ¬(rf.isNew = true ∧ rf.schemaCurrent = false)

/-- Step-level fidelity constraint: a recovery/retry event must supply the exact
same request identity (`mode`, `isNew`, `schemaCurrent`, `isConfirm200`,
`keyValid = true`, `opDigestMatch = true`), exact persisted disk observations
(`hasPreparedServiceTx`, `domainCommitted`, `legacyActive`, `confirmPublished`),
and must never overwrite an occupied `liveSlot` with a different key. -/
inductive FaithfulEvent (rf : RequestFacts) (x : RS) : Event → Prop where
  | lookup (m : Nat) (kv skm : Bool) (ls : Nat) (lm odm isn sc ic cp : Bool)
      (hm : m = rf.mode) (hkv : kv = true) (hskm : skm = decide (x.slotStatus ≠ 0))
      (hodm : odm = true) (hisn : isn = rf.isNew) (hsc : sc = rf.schemaCurrent)
      (hic : ic = rf.isConfirm200)
      (hleg : if x.slotStatus == 0 && x.legacyActive then ls = 1 ∧ lm = true else ls = 0 ∧ lm = false)
      (hcp : x.slotStatus = 2 ∧ rf.isConfirm200 = true → cp = x.confirmPublished) :
      FaithfulEvent rf x ⟨"lookup", [enumV m, boolV kv, boolV skm, enumV ls, boolV lm,
        boolV odm, boolV isn, boolV sc, boolV ic, boolV cp]⟩
  | pendingTxCheck (hp : Bool) (hhp : hp = x.hasPreparedServiceTx) :
      FaithfulEvent rf x ⟨"pendingTxCheck", [boolV hp]⟩
  | inspectApplied (aok : Bool) (haok : aok = x.domainCommitted) :
      FaithfulEvent rf x ⟨"inspectApplied", [boolV aok]⟩
  | gateCheckPending (cok : Bool) :
      FaithfulEvent rf x ⟨"gateCheckPending", [boolV cok]⟩
  | gateCheckNew (cok : Bool) :
      FaithfulEvent rf x ⟨"gateCheckNew", [boolV cok]⟩
  | slotPendingTxCheck (hp : Bool) (hno : hp = false → x.slotStatus = 0) :
      FaithfulEvent rf x ⟨"slotPendingTxCheck", [boolV hp]⟩
  | recoverBoardTx :
      FaithfulEvent rf x ⟨"recoverBoardTx", []⟩
  | finish (cd cm : Bool) (ok : Nat) (ic cp : Bool)
      (hcm : cd = true → cm = true) (hic : ic = rf.isConfirm200)
      (hcp1 : x.committedDone = true ∧ rf.isConfirm200 = true → cp = x.confirmPublished)
      (hcp2 : x.committedDone = false ∧ cd = false ∧ rf.isConfirm200 = true → cp = true) :
      FaithfulEvent rf x ⟨"finish", [boolV cd, boolV cm, enumV ok, boolV ic, boolV cp]⟩
  | replay (ic cp : Bool) (hic : ic = rf.isConfirm200)
      (hcp : rf.isConfirm200 = true → cp = x.confirmPublished) :
      FaithfulEvent rf x ⟨"replay", [boolV ic, boolV cp]⟩

/-- Multi-step faithful recovery/retry trace for a single request `rf`, preserving
the current occupying slot key (`y.slotOverwritten = x.slotOverwritten`), zero
post-commit `runDomain` entries, and zero duplicate commits after
`domainCommitted = true`. -/
inductive FaithfulRecoveryTrace (rf : RequestFacts) (p : Params) : RS → RS → Prop where
  | refl (x : RS) : FaithfulRecoveryTrace rf p x x
  | cons {x y z : RS} {e : Event}
      (hstep : step M p (enc x) e = some (enc y))
      (hfaith : FaithfulEvent rf x e)
      (hkeep : y.slotOverwritten = x.slotOverwritten)
      (hmon : x.domainCommitted = true →
        y.domainCommitted = true ∧ y.commitCount = x.commitCount ∧
        y.postCommitRuns = x.postCommitRuns ∧ ¬(y.phase = 6 ∧ y.lastAction = 14))
      (rest : FaithfulRecoveryTrace rf p y z) :
      FaithfulRecoveryTrace rf p x z

theorem FaithfulRecoveryTrace.trans {rf : RequestFacts} {p : Params} {x y z : RS}
    (h1 : FaithfulRecoveryTrace rf p x y) (h2 : FaithfulRecoveryTrace rf p y z) :
    FaithfulRecoveryTrace rf p x z := by
  induction h1 with
  | refl _ => exact h2
  | cons hs hf hk hm _ ih => exact .cons hs hf hk hm (ih h2)

theorem FaithfulRecoveryTrace.reachable {rf : RequestFacts} {p : Params} {x y : RS}
    (hr : Reachable M p (enc x)) (ht : FaithfulRecoveryTrace rf p x y) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ _ _ ih => exact ih (.step _ hr hs)

/-- Converged terminal predicate after crash recovery and faithful same-key retry.
Holds uniformly for both `scoped` receipts (`slotOverwritten = false`) and any
occupying `liveSlot` key (`slotOverwritten = false` for Key A or `true` for
subsequent Keys B, C, ...). -/
def Converged (x y : RS) : Prop :=
  y.phase = 0 ∧
  y.slotStatus = 2 ∧
  y.lastAction = 7 ∧
  y.slotOverwritten = x.slotOverwritten ∧
  y.commitCount ≤ 1 ∧
  y.postCommitRuns = 0 ∧
  (x.domainCommitted = true → y.domainCommitted = true ∧ y.commitCount = 1)

theorem bounds_of_reach {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    Bounds p x := by
  obtain ⟨y, hy, hb⟩ := shape (reachable_inv hr).1
  cases enc_inj hy
  exact hb

theorem props_of_reach {p : Params} {x : RS} (hr : Reachable M p (enc x)) :
    Props x :=
  (reachable_inv hr).2 x rfl

private theorem step_replay_faithful {rf : RequestFacts} {p : Params} {x : RS}
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2)
    (hmatch : x.slotIsConfirm200 = rf.isConfirm200)
    (hpub : rf.isConfirm200 = true → x.confirmPublished = true) :
    let y := nextReplay x rf.isConfirm200 true
    step M p (enc x) ⟨"replay", [boolV rf.isConfirm200, boolV true]⟩ = some (enc y) ∧
    FaithfulEvent rf x ⟨"replay", [boolV rf.isConfirm200, boolV true]⟩ ∧
    y.phase = 0 ∧ y.slotStatus = 2 ∧ y.lastAction = 7 ∧
    y.slotOverwritten = x.slotOverwritten ∧ y.domainCommitted = x.domainCommitted ∧
    y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns := by
  dsimp only
  have hcb : slotConfirmBlockedFn x rf.isConfirm200 true = false := by
    cases hc : rf.isConfirm200
    · simp [slotConfirmBlockedFn, hmatch, hc]
    · simp [slotConfirmBlockedFn, hmatch, hc, hpub hc]
  refine ⟨by rw [step_replay, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, hs2⟩)],
    .replay rf.isConfirm200 true rfl (fun hc => (hpub hc).symm), ?_⟩
  simp [nextReplay, hcb, hp0, hs2]

/-- From any reachable `done`, idle state (for either `scoped` or any `liveSlot`
key A, B, ...) matching `rf`, recovery (when an unpublished `confirm:` 200 OK
is pending) followed by faithful `replay` converges with zero `runDomain` calls. -/
private theorem converge_from_done_idle {rf : RequestFacts} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2)
    (hcf : x.slotIsConfirm200 = rf.isConfirm200) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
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
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextRecoverBoardTx, hdc, hp0]
    have hx1p : x1.phase = 0 := by simp [x1, nextRecoverBoardTx, hp0]
    have hx1s : x1.slotStatus = 2 := by simp [x1, nextRecoverBoardTx]
    have hx1c : x1.slotIsConfirm200 = rf.isConfirm200 := by simp [x1, nextRecoverBoardTx, hcf]
    have hx1pub : rf.isConfirm200 = true → x1.confirmPublished = true := by
      intro _; simp [x1, nextRecoverBoardTx]
    obtain ⟨hstep2, hfaith2, h2p, h2s, h2a, h2o, h2d, h2c, h2pr⟩ :=
      step_replay_faithful (rf := rf) (p := p) hx1p hx1s hx1c hx1pub
    refine ⟨nextReplay x1 rf.isConfirm200 true,
      .cons hstep1 .recoverBoardTx (by simp [x1, nextRecoverBoardTx]) hmon1
        (.cons hstep2 hfaith2 h2o (fun hdc => by simp [h2d, h2c, h2pr, h2p, hdc]) (.refl _)),
      h2p, h2s, h2a, ?_, ?_, ?_, ?_⟩
    · simp [nextReplay, x1, nextRecoverBoardTx]
    · rw [h2c]; dsimp [x1, nextRecoverBoardTx]
      cases hdc : x.domainCommitted <;> simp [hdc] at hcc ⊢ <;> omega
    · simp [nextReplay, x1, nextRecoverBoardTx, hpr]
    · intro hdc; simp [nextReplay, x1, nextRecoverBoardTx, hdc] at hcc ⊢; exact hcc
  · have hpub : rf.isConfirm200 = true → x.confirmPublished = true := by
      intro hc200
      have hx200 : x.slotIsConfirm200 = true := hcf.trans hc200
      cases hcfp : x.confirmPublished
      · exact absurd ⟨hx200, hcfp⟩ hcp
      · rfl
    obtain ⟨hstep, hfaith, hp', hs', ha', ho', hd', hc', hpr'⟩ :=
      step_replay_faithful (rf := rf) (p := p) hp0 hs2 hcf hpub
    refine ⟨nextReplay x rf.isConfirm200 true,
      .cons hstep hfaith ho' (fun hdc => by simp [hd', hc', hpr', hp', hdc]) (.refl _),
      hp', hs', ha', ho', ?_, ?_, ?_⟩
    · rw [hc']; cases hdc : x.domainCommitted <;> simp [hdc] at hcc <;> omega
    · simp [hpr', hpr]
    · intro hdc; simp [hd', hc', hdc] at hcc ⊢; exact hcc

/-- From `phase = 6` (`running`), faithful `finish` (preserving `isConfirm200`
and existing `confirmPublished` if already staged) followed by recovery/replay
converges without re-running `runDomain`. -/
private theorem converge_from_running {rf : RequestFacts} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp6 : x.phase = 6)
    (_hcm : x.committedDone = true → x.committedMatch = true)
    (hcf : x.committedDone = true → x.slotIsConfirm200 = rf.isConfirm200) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, _⟩ := P.currentKeyCount
  let cpArg : Bool := if x.committedDone then x.confirmPublished else true
  have hroom : (((!(x.committedDone || false) && (0 == 0)) ||
      ((x.committedDone || false) && (if x.committedDone then x.committedMatch else true))) &&
      !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps" := by
    intro hc
    cases hdc : x.domainCommitted
    · simp [hdc] at hcc; omega
    · simp [hdc] at hc
  let x1 := nextFinish x false true 0 rf.isConfirm200 cpArg
  have hstep1 : step M p (enc x)
      ⟨"finish", [boolV false, boolV true, enumV 0, boolV rf.isConfirm200, boolV cpArg]⟩ =
      some (enc x1) := by
    rw [step_finish p x hb]; dsimp only
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp6, hroom⟩)]
  have hfaith1 : FaithfulEvent rf x
      ⟨"finish", [boolV false, boolV true, enumV 0, boolV rf.isConfirm200, boolV cpArg]⟩ :=
    .finish false true 0 rf.isConfirm200 cpArg (fun h => by cases h) rfl
      (fun ⟨hcd, _⟩ => by simp [cpArg, hcd])
      (fun ⟨hcd, _, _⟩ => by simp [cpArg, hcd])
  have hmon1 : x.domainCommitted = true →
      x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
      x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
    intro hdc; simp [x1, nextFinish, hdc]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  have hx1p : x1.phase = 0 := by simp [x1, nextFinish]
  have hx1s : x1.slotStatus = 2 := by
    dsimp [x1, nextFinish]; cases x.committedDone <;> simp
  have hx1c : x1.slotIsConfirm200 = rf.isConfirm200 := by
    dsimp [x1, nextFinish]
    cases hcd : x.committedDone
    · simp
    · simp [hcf hcd]
  obtain ⟨y, ht2, hc2⟩ := converge_from_done_idle hr1 hmax hx1p hx1s hx1c
  have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextFinish]
  refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
    hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
    hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
  intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1

/-- From `phase = 2` (`pendingTxCleared`), faithful `inspectApplied` passes the
real `x.domainCommitted` fact, skipping `check()` and `runDomain` when already
applied, or executing once via `gateCheckPending(true)` when unapplied. -/
private theorem converge_from_phase2 {rf : RequestFacts} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp2 : x.phase = 2)
    (hcm : x.committedDone = true → x.committedMatch = true)
    (hcf : x.committedDone = true → x.slotIsConfirm200 = rf.isConfirm200) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  let x1 := nextInspectApplied x x.domainCommitted
  have hstep1 : step M p (enc x) ⟨"inspectApplied", [boolV x.domainCommitted]⟩ = some (enc x1) := by
    rw [step_inspectApplied p x hb]
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hp2, fun hc => by cases hdc : x.domainCommitted <;> simp [hdc] at hc⟩)]
  have hfaith1 : FaithfulEvent rf x ⟨"inspectApplied", [boolV x.domainCommitted]⟩ :=
    .inspectApplied x.domainCommitted rfl
  have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextInspectApplied]
  have hmon1 : x.domainCommitted = true →
      x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
      x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
    intro hdc; simp [x1, nextInspectApplied, hdc]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  cases hdc : x.domainCommitted
  · have hx1p : x1.phase = 3 := by simp [x1, nextInspectApplied, hdc]
    have hx1dc : x1.domainCommitted = false := by simp [x1, nextInspectApplied, hdc]
    have hb1 := bounds_of_reach hr1
    let x2 := nextGateCheckPending x1 true
    have hstep2 : step M p (enc x1) ⟨"gateCheckPending", [boolV true]⟩ = some (enc x2) := by
      rw [step_gateCheckPending p x1 hb1]
      rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hx1p, by simp [hx1dc]⟩)]
    have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextGateCheckPending]
    have hmon2 : x1.domainCommitted = true →
        x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
        x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
      intro h; simp [hx1dc] at h
    have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
    have hx2p : x2.phase = 6 := by simp [x2, nextGateCheckPending]
    have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
      simpa [x2, nextGateCheckPending, x1, nextInspectApplied] using hcm
    have hx2cf : x2.committedDone = true → x2.slotIsConfirm200 = rf.isConfirm200 := by
      simpa [x2, nextGateCheckPending, x1, nextInspectApplied] using hcf
    obtain ⟨y, ht3, hc3⟩ := converge_from_running hr2 hmax hx2p hx2cm hx2cf
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1
        (.cons hstep2 (.gateCheckPending true) hkeep2 hmon2 ht3),
      hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
      hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
    intro h; simp [hdc] at h
  · have hx1p : x1.phase = 6 := by simp [x1, nextInspectApplied, hdc]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextInspectApplied] using hcm
    have hx1cf : x1.committedDone = true → x1.slotIsConfirm200 = rf.isConfirm200 := by
      simpa [x1, nextInspectApplied] using hcf
    obtain ⟨y, ht2, hc2⟩ := converge_from_running hr1 hmax hx1p hx1cm hx1cf
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro h; exact hc2.2.2.2.2.2.2 (hmon1 h).1

/-- From `phase = 0` (`idle`) matching `rf` and excluding legacy schema-0 pending
`new` receipts, faithful recovery and same-request retry always converge. -/
private theorem converge_from_idle {rf : RequestFacts} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0)
    (hmf : StateMatchesFacts rf x)
    (hrecov : RecoverableRequest rf x)
    (hcm : x.committedDone = true → x.committedMatch = true) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, _⟩ := P.currentKeyCount
  obtain ⟨hrfm, hocc, hdonec, hprepc, _⟩ := hmf
  by_cases hprep : x.hasPreparedServiceTx = true
  · have hroom : x.domainCommitted = false → x.commitCount + 1 ≤ p "maxOps" := by
      intro hdc; simp [hdc] at hcc; omega
    let x1 := nextRecoverBoardTx x
    have hstep1 : step M p (enc x) ⟨"recoverBoardTx", []⟩ = some (enc x1) := by
      rw [step_recoverBoardTx p x hb,
        ite_eq_left_of_eq_true _ _ (eq_true ⟨hp0, .inl hprep, hroom⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextRecoverBoardTx]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextRecoverBoardTx, hdc, hp0]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextRecoverBoardTx, hp0]
    have hx1s : x1.slotStatus = 2 := by simp [x1, nextRecoverBoardTx]
    have hx1c : x1.slotIsConfirm200 = rf.isConfirm200 := by
      simp [x1, nextRecoverBoardTx, hprepc hprep]
    obtain ⟨y, ht2, hc2⟩ := converge_from_done_idle hr1 hmax hx1p hx1s hx1c
    refine ⟨y, .cons hstep1 .recoverBoardTx hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · have hnp : x.hasPreparedServiceTx = false := by
      cases h : x.hasPreparedServiceTx
      · rfl
      · exact absurd h hprep
    have hstat : x.slotStatus = 0 ∨ x.slotStatus = 1 ∨ x.slotStatus = 2 := by have := hb.status; omega
    rcases hstat with hs0 | hs1 | hs2
    · cases hla : x.legacyActive
      · -- Subcase 2a: empty non-legacy slot -> fresh request in rf.mode (scoped OR liveSlot)
        have hdc : x.domainCommitted = false := (P.emptyUncommitted hs0 hla).1
        let x1 := nextLookup x rf.mode true false 0 false true rf.isNew rf.schemaCurrent rf.isConfirm200 true
        have hstep1 : step M p (enc x)
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 0,
              boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV rf.isConfirm200, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inl ⟨hs0, hla⟩⟩)]
        have hfaith1 : FaithfulEvent rf x
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 0,
              boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV rf.isConfirm200, boolV true]⟩ :=
          .lookup rf.mode true false 0 false true rf.isNew rf.schemaCurrent rf.isConfirm200 true
            rfl rfl (by simp [hs0]) rfl rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0])
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
        have hmon1 : x.domainCommitted = true →
            x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
            x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
          intro h; simp [hdc] at h
        have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
        have hb1 := bounds_of_reach hr1
        have hx1p : x1.phase = 4 := by
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla]
        have hx1dc : x1.domainCommitted = false := by simp [x1, nextLookup, hdc]
        have hx1m : x1.slotMode = rf.mode := by simp [x1, nextLookup]
        have hx1s : x1.slotStatus = 0 := by simp [x1, nextLookup, hs0]
        let x2 := nextGateCheckNew x1 true
        have hstep2 : step M p (enc x1) ⟨"gateCheckNew", [boolV true]⟩ = some (enc x2) := by
          rw [step_gateCheckNew p x1 hb1]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hx1p, by simp [hx1dc]⟩)]
        have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextGateCheckNew]
        have hmon2 : x1.domainCommitted = true →
            x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
            x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
          intro h; simp [hx1dc] at h
        have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
        have hmode2 : rf.mode = 0 ∨ rf.mode = 1 := by omega
        rcases hmode2 with hm0 | hm1
        · have hx2p : x2.phase = 6 := by simp [x2, nextGateCheckNew, hx1m, hm0]
          have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
            intro hcd; simp [x2, nextGateCheckNew, hx1m, hm0] at hcd
          have hx2cf : x2.committedDone = true → x2.slotIsConfirm200 = rf.isConfirm200 := by
            intro hcd; simp [x2, nextGateCheckNew, hx1m, hm0] at hcd
          obtain ⟨y, ht3, hc3⟩ := converge_from_running hr2 hmax hx2p hx2cm hx2cf
          refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1
              (.cons hstep2 (.gateCheckNew true) hkeep2 hmon2 ht3),
            hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
            hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
          intro h; simp [hdc] at h
        · have hb2 := bounds_of_reach hr2
          have hx2p : x2.phase = 5 := by simp [x2, nextGateCheckNew, hx1m, hm1]
          have hx2s : x2.slotStatus = 0 := by simp [x2, nextGateCheckNew, hx1m, hm1, hx1s]
          have hx2dc : x2.domainCommitted = false := by simp [x2, nextGateCheckNew, hx1dc]
          have hx2np : x2.hasPreparedServiceTx = false := by simp [x2, nextGateCheckNew, x1, nextLookup, hnp]
          let x3 := nextSlotPendingTxCheck x2 false
          have hstep3 : step M p (enc x2) ⟨"slotPendingTxCheck", [boolV false]⟩ = some (enc x3) := by
            rw [step_slotPendingTxCheck p x2 hb2]
            rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hx2p, by simp [hx2dc]⟩)]
          have hfaith3 : FaithfulEvent rf x2 ⟨"slotPendingTxCheck", [boolV false]⟩ :=
            .slotPendingTxCheck false (fun _ => hx2s)
          have hkeep3 : x3.slotOverwritten = x2.slotOverwritten := by
            simp [x3, nextSlotPendingTxCheck, hx2np, hx2s]
          have hmon3 : x2.domainCommitted = true →
              x3.domainCommitted = true ∧ x3.commitCount = x2.commitCount ∧
              x3.postCommitRuns = x2.postCommitRuns ∧ ¬(x3.phase = 6 ∧ x3.lastAction = 14) := by
            intro h; simp [hx2dc] at h
          have hr3 : Reachable M p (enc x3) := .step _ hr2 hstep3
          have hx3p : x3.phase = 6 := by simp [x3, nextSlotPendingTxCheck, hx2np]
          have hx3cm : x3.committedDone = true → x3.committedMatch = true := by
            intro hcd; simp [x3, nextSlotPendingTxCheck, hx2np] at hcd
          have hx3cf : x3.committedDone = true → x3.slotIsConfirm200 = rf.isConfirm200 := by
            intro hcd; simp [x3, nextSlotPendingTxCheck, hx2np] at hcd
          obtain ⟨y, ht4, hc4⟩ := converge_from_running hr3 hmax hx3p hx3cm hx3cf
          refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1
              (.cons hstep2 (.gateCheckNew true) hkeep2 hmon2 (.cons hstep3 hfaith3 hkeep3 hmon3 ht4)),
            hc4.1, hc4.2.1, hc4.2.2.1, hc4.2.2.2.1.trans (hkeep3.trans (hkeep2.trans hkeep1)),
            hc4.2.2.2.2.1, hc4.2.2.2.2.2.1, ?_⟩
          intro h; simp [hdc] at h
      · -- Subcase 2b: legacyPending active (slotMode = 0 by liveNoLegacy)
        obtain ⟨hm_eq, _, _⟩ := hocc (.inr hla)
        have hm0 : x.slotMode = 0 := by
          have := hb.mode
          by_cases h1 : x.slotMode = 1
          · have := P.liveNoLegacy h1; simp [hla] at this
          · omega
        have hrf0 : rf.mode = 0 := hm_eq.symm.trans hm0
        have hnot_ln : (rf.isNew && !rf.schemaCurrent) = false := by
          have hnr := hrecov (.inr hla)
          cases hn : rf.isNew <;> cases hs : rf.schemaCurrent <;> simp_all
        let x1 := nextLookup x rf.mode true false 1 true true rf.isNew rf.schemaCurrent rf.isConfirm200 true
        have hstep1 : step M p (enc x)
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
              boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV rf.isConfirm200, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inr hm_eq⟩)]
        have hfaith1 : FaithfulEvent rf x
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
              boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV rf.isConfirm200, boolV true]⟩ :=
          .lookup rf.mode true false 1 true true rf.isNew rf.schemaCurrent rf.isConfirm200 true
            rfl rfl (by simp [hs0]) rfl rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0])
        have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
        have hmon1 : x.domainCommitted = true →
            x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
            x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
          intro hdc
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0, hdc]
        have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
        have hx1p : x1.phase = 1 := by
          simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0]
        have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
        have hx1ln : (x1.slotIsNew && !x1.slotSchemaCurrent) = false := by
          simpa [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0] using hnot_ln
        let x2 := nextPendingTxCheck x1 false
        have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc x2) := by
          rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hx1p)]
        have hfaith2 : FaithfulEvent rf x1 ⟨"pendingTxCheck", [boolV false]⟩ :=
          .pendingTxCheck false hx1np.symm
        have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextPendingTxCheck]
        have hmon2 : x1.domainCommitted = true →
            x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
            x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
          intro hdc; simp [x2, nextPendingTxCheck, hx1np, hx1ln, hdc]
        have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
        have hx2p : x2.phase = 2 := by simp [x2, nextPendingTxCheck, hx1np, hx1ln]
        have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
          simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcm
        have hx2cf : x2.committedDone = true → x2.slotIsConfirm200 = rf.isConfirm200 := by
          intro hcd
          have hxcd : x.committedDone = true := by simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcd
          have hxs2 := P.committedIsDone hxcd; omega
        obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 hr2 hmax hx2p hx2cm hx2cf
        refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 (.cons hstep2 hfaith2 hkeep2 hmon2 ht3),
          hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
          hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
        intro hdc; exact hc3.2.2.2.2.2.2 (hmon2 (hmon1 hdc).1).1
    · -- Case 3: slotStatus = pending (1) — works for scoped AND any liveSlot key (A, B, ...)
      obtain ⟨hm_eq, _, _⟩ := hocc (.inl (by omega))
      have hsh : slotHitFn x rf.mode true = true := by simp [slotHitFn, hs1]
      have hsc1 : x.slotSchemaCurrent = true := P.pendingSchemaCurrent hs1
      let x1 := nextLookup x rf.mode true true 0 false true rf.isNew rf.schemaCurrent rf.isConfirm200 true
      have hstep1 : step M p (enc x)
          ⟨"lookup", [enumV rf.mode, boolV true, boolV true, enumV 0,
            boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
            boolV rf.isConfirm200, boolV true]⟩ = some (enc x1) := by
        rw [step_lookup p x hb]
        rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inr hm_eq⟩)]
      have hfaith1 : FaithfulEvent rf x
          ⟨"lookup", [enumV rf.mode, boolV true, boolV true, enumV 0,
            boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
            boolV rf.isConfirm200, boolV true]⟩ :=
        .lookup rf.mode true true 0 false true rf.isNew rf.schemaCurrent rf.isConfirm200 true
          rfl rfl (by simp [hs1]) rfl rfl rfl rfl (by simp [hs1]) (by simp [hs1])
      have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
      have hmon1 : x.domainCommitted = true →
          x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
          x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
        intro hdc; simp [x1, nextLookup, hsh, hs1, hdc]
      have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
      have hx1p : x1.phase = 1 := by simp [x1, nextLookup, hsh, hs1]
      have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
      have hx1sc : x1.slotSchemaCurrent = true := by simp [x1, nextLookup, hsh, hs1, hsc1]
      let x2 := nextPendingTxCheck x1 false
      have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc x2) := by
        rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hx1p)]
      have hfaith2 : FaithfulEvent rf x1 ⟨"pendingTxCheck", [boolV false]⟩ :=
        .pendingTxCheck false hx1np.symm
      have hkeep2 : x2.slotOverwritten = x1.slotOverwritten := by simp [x2, nextPendingTxCheck]
      have hmon2 : x1.domainCommitted = true →
          x2.domainCommitted = true ∧ x2.commitCount = x1.commitCount ∧
          x2.postCommitRuns = x1.postCommitRuns ∧ ¬(x2.phase = 6 ∧ x2.lastAction = 14) := by
        intro hdc; simp [x2, nextPendingTxCheck, hx1np, hx1sc, hdc]
      have hr2 : Reachable M p (enc x2) := .step _ hr1 hstep2
      have hx2p : x2.phase = 2 := by simp [x2, nextPendingTxCheck, hx1np, hx1sc]
      have hx2cm : x2.committedDone = true → x2.committedMatch = true := by
        simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcm
      have hx2cf : x2.committedDone = true → x2.slotIsConfirm200 = rf.isConfirm200 := by
        intro hcd
        have hxcd : x.committedDone = true := by simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcd
        have hxs2 := P.committedIsDone hxcd; omega
      obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 hr2 hmax hx2p hx2cm hx2cf
      refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 (.cons hstep2 hfaith2 hkeep2 hmon2 ht3),
        hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
        hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc3.2.2.2.2.2.2 (hmon2 (hmon1 hdc).1).1
    · -- Case 4: slotStatus = done (2) — works for scoped AND any liveSlot key (A, B, ...)
      exact converge_from_done_idle hr hmax hp0 hs2 (hdonec hs2)

/-- Universal crash-replay convergence theorem for BOTH `scoped` and EVERY
currently occupying `liveSlot` key (initial Key A and subsequent Keys B, C, ...):
From ANY reachable state `x` (in any phase `0..6`) matching the concrete request
facts `rf` and excluding unrecoverable legacy schema-0 pending `new` receipts
(proved separately in `legacy_new_pending_conservative_terminal`), there exists
a finite `FaithfulRecoveryTrace rf p x y` reaching `Converged x y`:
- `commitCount ≤ 1` and `postCommitRuns = 0` for the occupying key,
- zero `runDomain` entries and zero additional commits on every step after
  `domainCommitted = true`. -/
theorem crash_replay_converges {rf : RequestFacts} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hmf : StateMatchesFacts rf x)
    (hrecov : RecoverableRequest rf x)
    (hcm : x.committedDone = true → x.committedMatch = true) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hph : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨
      x.phase = 4 ∨ x.phase = 5 ∨ x.phase = 6 := by have := hb.phase; omega
  have hcf_cd : x.committedDone = true → x.slotIsConfirm200 = rf.isConfirm200 := fun hcd =>
    hmf.2.2.1 (P.committedIsDone hcd)
  rcases hph with hp0 | hp1 | hp2 | hp3 | hp4 | hp5 | hp6
  · exact converge_from_idle hr hmax hp0 hmf hrecov hcm
  · -- phase = 1 (foundPending): faithful pendingTxCheck uses real x.hasPreparedServiceTx
    let x1 := nextPendingTxCheck x x.hasPreparedServiceTx
    have hstep1 : step M p (enc x) ⟨"pendingTxCheck", [boolV x.hasPreparedServiceTx]⟩ = some (enc x1) := by
      rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hp1)]
    have hfaith1 : FaithfulEvent rf x ⟨"pendingTxCheck", [boolV x.hasPreparedServiceTx]⟩ :=
      .pendingTxCheck x.hasPreparedServiceTx rfl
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
    · have hback := P.pendingPhaseBacked (.inl hp1)
      have hnot_ln : (x.slotIsNew && !x.slotSchemaCurrent) = false := by
        rcases hback with hs1 | hla
        · simp [P.pendingSchemaCurrent hs1]
        · obtain ⟨_, hnew, hsc⟩ := hmf.2.1 (.inr hla)
          have hnr := hrecov (.inr hla)
          rw [hnew, hsc]
          cases hn : rf.isNew <;> cases hs : rf.schemaCurrent <;> simp_all
      have hx1p : x1.phase = 2 := by simp [x1, nextPendingTxCheck, hprp, hnot_ln]
      have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
        simpa [x1, nextPendingTxCheck] using hcm
      have hx1cf : x1.committedDone = true → x1.slotIsConfirm200 = rf.isConfirm200 := by
        simpa [x1, nextPendingTxCheck] using hcf_cd
      obtain ⟨y, ht2, hc2⟩ := converge_from_phase2 hr1 hmax hx1p hx1cm hx1cf
      refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
        hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
        hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
    · have hx1p : x1.phase = 0 := by simp [x1, nextPendingTxCheck, hprp]
      have hx1mf : StateMatchesFacts rf x1 := by
        refine ⟨hmf.1, ?_, ?_, ?_, ?_⟩
        · simpa [x1, nextPendingTxCheck] using hmf.2.1
        · simpa [x1, nextPendingTxCheck] using hmf.2.2.1
        · simpa [x1, nextPendingTxCheck] using hmf.2.2.2.1
        · intro ⟨_, _, hne⟩; exact absurd hx1p hne
      have hx1rec : RecoverableRequest rf x1 := by
        simpa [RecoverableRequest, x1, nextPendingTxCheck] using hrecov
      have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
        simpa [x1, nextPendingTxCheck] using hcm
      obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1mf hx1rec hx1cm
      refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
        hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
        hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · exact converge_from_phase2 hr hmax hp2 hcm hcf_cd
  · -- phase = 3 (needCheckPending): domainCommitted = false; gateCheckPending(true) advances
    have hdc0 : x.domainCommitted = false := P.needCheckPendingUncommitted hp3
    let x1 := nextGateCheckPending x true
    have hstep1 : step M p (enc x) ⟨"gateCheckPending", [boolV true]⟩ = some (enc x1) := by
      rw [step_gateCheckPending p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp3, by simp [hdc0]⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextGateCheckPending]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro h; simp [hdc0] at h
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 6 := by simp [x1, nextGateCheckPending]
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextGateCheckPending] using hcm
    have hx1cf : x1.committedDone = true → x1.slotIsConfirm200 = rf.isConfirm200 := by
      simpa [x1, nextGateCheckPending] using hcf_cd
    obtain ⟨y, ht2, hc2⟩ := converge_from_running hr1 hmax hx1p hx1cm hx1cf
    refine ⟨y, .cons hstep1 (.gateCheckPending true) hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro h; simp [hdc0] at h
  · -- phase = 4 (needCheckNew): gateCheckNew(false) returns to idle without touching the slot
    let x1 := nextGateCheckNew x false
    have hstep1 : step M p (enc x) ⟨"gateCheckNew", [boolV false]⟩ = some (enc x1) := by
      rw [step_gateCheckNew p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp4, by simp⟩)]
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextGateCheckNew]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextGateCheckNew, hdc]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextGateCheckNew]
    have hx1mf : StateMatchesFacts rf x1 := by
      refine ⟨hmf.1, ?_, ?_, ?_, ?_⟩
      · simpa [x1, nextGateCheckNew] using hmf.2.1
      · simpa [x1, nextGateCheckNew] using hmf.2.2.1
      · simpa [x1, nextGateCheckNew] using hmf.2.2.2.1
      · intro ⟨_, _, hne⟩; exact absurd hx1p hne
    have hx1rec : RecoverableRequest rf x1 := by
      simpa [RecoverableRequest, x1, nextGateCheckNew] using hrecov
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextGateCheckNew] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1mf hx1rec hx1cm
    refine ⟨y, .cons hstep1 (.gateCheckNew false) hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · -- phase = 5 (needSlotTxCheck): slotPendingTxCheck(true) returns to idle without overwriting slot
    let x1 := nextSlotPendingTxCheck x true
    have hstep1 : step M p (enc x) ⟨"slotPendingTxCheck", [boolV true]⟩ = some (enc x1) := by
      rw [step_slotPendingTxCheck p x hb, ite_eq_left_of_eq_true _ _ (eq_true ⟨hp5, by simp⟩)]
    have hfaith1 : FaithfulEvent rf x ⟨"slotPendingTxCheck", [boolV true]⟩ :=
      .slotPendingTxCheck true (fun h => by cases h)
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextSlotPendingTxCheck]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextSlotPendingTxCheck, hdc]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextSlotPendingTxCheck]
    have hx1mf : StateMatchesFacts rf x1 := by
      refine ⟨hmf.1, ?_, ?_, ?_, ?_⟩
      · simpa [x1, nextSlotPendingTxCheck] using hmf.2.1
      · simpa [x1, nextSlotPendingTxCheck] using hmf.2.2.1
      · simpa [x1, nextSlotPendingTxCheck] using hmf.2.2.2.1
      · intro ⟨_, _, hne⟩; exact absurd hx1p hne
    have hx1rec : RecoverableRequest rf x1 := by
      simpa [RecoverableRequest, x1, nextSlotPendingTxCheck] using hrecov
    have hx1cm : x1.committedDone = true → x1.committedMatch = true := by
      simpa [x1, nextSlotPendingTxCheck] using hcm
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1mf hx1rec hx1cm
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · exact converge_from_running hr hmax hp6 hcm hcf_cd

/-- Conservative terminal theorem for legacy schema-0 pending `new` receipts:
When a legacy schema-0 `new` intent (`rf.isNew = true`, `rf.schemaCurrent = false`)
is pending (`slotStatus = 0 ∧ legacyActive = true`) with no prepared service-group
tx, a faithful same-request retry (`lookup` followed by `pendingTxCheck`)
deterministically terminates in `idle` with `lastAction = 4` (`refuseLegacyNew`),
preserving `slotStatus`, `legacyActive`, `domainCommitted`, `commitCount`, and
`postCommitRuns` without ever running `applied()`, `check()`, or `runDomain`. -/
theorem legacy_new_pending_conservative_terminal {rf : RequestFacts} {p : Params} {x : RS}
    (hr : Reachable M p (enc x))
    (hp0 : x.phase = 0) (hs0 : x.slotStatus = 0) (hla : x.legacyActive = true)
    (hnp : x.hasPreparedServiceTx = false)
    (hmf : StateMatchesFacts rf x)
    (hnew : rf.isNew = true) (hsch : rf.schemaCurrent = false) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧
      y.phase = 0 ∧ y.lastAction = 4 ∧
      y.slotStatus = 0 ∧ y.legacyActive = true ∧
      y.domainCommitted = x.domainCommitted ∧
      y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hm_eq, _, _⟩ := hmf.2.1 (.inr hla)
  have hm0 : x.slotMode = 0 := by
    have := hb.mode
    by_cases h1 : x.slotMode = 1
    · have := P.liveNoLegacy h1; simp [hla] at this
    · omega
  have hrf0 : rf.mode = 0 := hm_eq.symm.trans hm0
  let x1 := nextLookup x rf.mode true false 1 true true rf.isNew rf.schemaCurrent rf.isConfirm200 true
  have hstep1 : step M p (enc x)
      ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
        boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
        boolV rf.isConfirm200, boolV true]⟩ = some (enc x1) := by
    rw [step_lookup p x hb]
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hmf.1, by decide, hp0, .inr hm_eq⟩)]
  have hfaith1 : FaithfulEvent rf x
      ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
        boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
        boolV rf.isConfirm200, boolV true]⟩ :=
    .lookup rf.mode true false 1 true true rf.isNew rf.schemaCurrent rf.isConfirm200 true
      rfl rfl (by simp [hs0]) rfl rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0])
  have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextLookup]
  have hmon1 : x.domainCommitted = true →
      x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
      x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
    intro hdc
    simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0, hdc]
  have hx1p : x1.phase = 1 := by
    simp [x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn, hs0, hla, hrf0]
  have hx1np : x1.hasPreparedServiceTx = false := by simp [x1, nextLookup, hnp]
  let y := nextPendingTxCheck x1 false
  have hstep2 : step M p (enc x1) ⟨"pendingTxCheck", [boolV false]⟩ = some (enc y) := by
    rw [step_pendingTxCheck, ite_eq_left_of_eq_true _ _ (eq_true hx1p)]
  have hfaith2 : FaithfulEvent rf x1 ⟨"pendingTxCheck", [boolV false]⟩ :=
    .pendingTxCheck false hx1np.symm
  have hkeep2 : y.slotOverwritten = x1.slotOverwritten := by simp [y, nextPendingTxCheck]
  have hmon2 : x1.domainCommitted = true →
      y.domainCommitted = true ∧ y.commitCount = x1.commitCount ∧
      y.postCommitRuns = x1.postCommitRuns ∧ ¬(y.phase = 6 ∧ y.lastAction = 14) := by
    intro hdc
    have hdc0 : x.domainCommitted = true := by simpa [x1, nextLookup] using hdc
    simp [y, nextPendingTxCheck, x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn,
      hs0, hla, hrf0, hnp, hnew, hsch, hdc0]
  refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 (.cons hstep2 hfaith2 hkeep2 hmon2 (.refl _)), ?_⟩
  simp [y, nextPendingTxCheck, x1, nextLookup, slotHitFn, legacyDoneHitFn, legacyPendingHitFn,
    hs0, hla, hrf0, hnp, hnew, hsch]

def audited : List Lean.Name := [
  ``crash_replay_converges,
  ``legacy_new_pending_conservative_terminal
]

end KanderFormal.Proofs.ServerReceiptRecovery

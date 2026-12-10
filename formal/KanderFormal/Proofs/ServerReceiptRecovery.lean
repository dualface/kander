import KanderFormal.Proofs.ServerReceipt

/-! Crash-replay convergence proofs for `Machines.ServerReceipt` (E6).

## Trusted Computing Base (TCB) assumptions for crash-replay convergence

`crash_replay_converges`, `legacy_new_pending_conservative_terminal`, and the
constructive witnesses in `ServerReceiptWitnesses.lean` hold under these
explicit operational assumptions of the `internal/server` storage shell:

1. **Atomic board transactions**: `internal/board` transaction commit/recovery
   is atomic and durable; `stageTxCommit` models a domain board transaction
   (such as `confirm.go:54-60` / `transaction.go:64-105`) staging its `done`
   receipt atomically with the card mutation, and `recoverBoardTx` models
   `board.Recover` / index rebuild completing any prepared `serviceGroup`
   transaction (including staged done receipts and confirmation publications)
   before serving normal retries.
2. **Atomic receipt persistence**: `stageReceiptAt` / `writeJSON` writes
   receipt files atomically (`fs.WriteTextAtomic`), so a persisted receipt is
   either absent, `pending`, or `done` with complete JSON fields.
3. **Stage-accurate disk observations (`FaithfulEvent`)**:
   - `Lookup` (`receipts.go:151-187`) reads the current persisted slot:
     `isConfirm200` is `false` while `slotStatus ≠ done`, and equals
     `x.slotIsConfirm200` with real `confirmPublished = x.confirmPublished` once
     `slotStatus = done`.
   - `PendingTxCheck` passes `hp = x.hasPreparedServiceTx` (`RequireNoPendingFor`).
   - `InspectApplied` passes `aok = x.domainCommitted` (`applied()`).
   - `Finish` (`receipts.go:305-324`) reads `readReceiptAfterOperation`:
     `committedDone = x.committedDone`, `isConfirm200 = (if committedDone then x.slotIsConfirm200 else false)`,
     and real `confirmPublished = x.confirmPublished` whenever `committedDone && x.slotIsConfirm200`.
     For `confirm:` requests (`rf.isConfirm = true`), successful commits ALWAYS
     stage their 200 OK receipt atomically inside the board transaction
     (`stageTxCommit` before `finish(committedDone = true, ...)`), never via
     non-staged `finish(committedDone = false, ok = 0, ...)`.
   - `Replay` (`receipts.go:366-376`) passes real `x.slotIsConfirm200` and
     `x.confirmPublished`.
4. **Same-request identity fidelity**: the client retries the exact same
   `(key, operation, digest, mode)` with immutable `RequestIdentity`
   (`mode`, `isNew`, `isConfirm`, `schemaCurrent`), without altering request
   identity across retries and without a later key overwriting the currently
   occupying `liveSlot` during its own recovery.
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

/-- Immutable identity of the single retried request (strictly separated from
stage-dependent disk observations such as `slotStatus == done`,
`committedDone`, `slotIsConfirm200`, and `confirmPublished`). -/
structure RequestIdentity where
  mode : Nat
  isNew : Bool
  isConfirm : Bool
  schemaCurrent : Bool

/-- Consistency between a machine state `x` and the immutable request identity `rf`. -/
def StateMatchesIdentity (rf : RequestIdentity) (x : RS) : Prop :=
  rf.mode < 2 ∧
  (rf.isConfirm = true → rf.mode = 0 ∧ rf.isNew = false) ∧
  ((x.slotStatus ≠ 0 ∨ x.legacyActive = true) →
    x.slotMode = rf.mode ∧ x.slotIsNew = rf.isNew ∧ x.slotSchemaCurrent = rf.schemaCurrent) ∧
  (x.slotStatus = 2 → x.slotIsConfirm200 = true → rf.isConfirm = true) ∧
  (x.hasPreparedServiceTx = true → x.slotIsConfirm200 = true → rf.isConfirm = true) ∧
  (x.slotStatus = 0 ∧ x.legacyActive = false ∧ x.phase ≠ 0 → x.slotMode = rf.mode) ∧
  (rf.isConfirm = true → x.domainCommitted = true → x.committedDone = true)

/-- Recoverability precondition: the state is NOT a pending legacy schema-0 `new`
receipt (which production conservatively refuses with `CodeEvidenceIncomplete`). -/
def RecoverableRequest (rf : RequestIdentity) (x : RS) : Prop :=
  (x.slotStatus = 1 ∨ x.legacyActive = true) →
    ¬(rf.isNew = true ∧ rf.schemaCurrent = false)

/-- Stage-faithful recovery/retry event constraint matching `internal/server/receipts.go`,
`confirm.go`, and `transaction.go` at every stage:
- `lookup` reads `isConfirm200` from the persisted slot ONLY when `slotStatus = 2` (`done`),
  passing `false` when `none` or `pending` (`receipts.go:153, 161-163`).
- `stageTxCommit` models an atomic board transaction staging the `done` receipt with
  `isConfirm200 = rf.isConfirm` and `published : Bool`.
- `finish` reads `committedDone = x.committedDone` and `isConfirm200 = (if committedDone then x.slotIsConfirm200 else false)`
  from disk (`receipts.go:305-324`), forbidding non-staged `ok` finishes for `confirm:` requests.
- `replay` enforces real `x.slotIsConfirm200` and `x.confirmPublished` (`receipts.go:366-376`). -/
inductive FaithfulEvent (rf : RequestIdentity) (x : RS) : Event → Prop where
  | lookup (m : Nat) (kv skm : Bool) (ls : Nat) (lm odm isn sc ic cp : Bool)
      (hm : m = rf.mode) (hkv : kv = true) (hskm : skm = decide (x.slotStatus ≠ 0))
      (hodm : odm = true) (hisn : isn = rf.isNew) (hsc : sc = rf.schemaCurrent)
      (hleg : if x.slotStatus == 0 && x.legacyActive then ls = 1 ∧ lm = true else ls = 0 ∧ lm = false)
      (hic : ic = (if x.slotStatus == 2 then x.slotIsConfirm200 else false))
      (hcp : if x.slotStatus == 2 && x.slotIsConfirm200 then cp = x.confirmPublished else cp = true) :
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
  | stageTxCommit (published : Bool) :
      FaithfulEvent rf x ⟨"stageTxCommit", [boolV true, boolV rf.isConfirm, boolV published]⟩
  | recoverBoardTx :
      FaithfulEvent rf x ⟨"recoverBoardTx", []⟩
  | finish (cd cm : Bool) (ok : Nat) (ic cp : Bool)
      (hcd : cd = x.committedDone)
      (hcm : cd = true → cm = true)
      (hconfirm_staged : rf.isConfirm = true → ok = 0 → cd = true)
      (hic : ic = (if cd then x.slotIsConfirm200 else false))
      (hcp : if cd && x.slotIsConfirm200 then cp = x.confirmPublished else cp = true) :
      FaithfulEvent rf x ⟨"finish", [boolV cd, boolV cm, enumV ok, boolV ic, boolV cp]⟩
  | replay (ic cp : Bool)
      (hic : ic = x.slotIsConfirm200)
      (hcp : if x.slotIsConfirm200 then cp = x.confirmPublished else cp = true) :
      FaithfulEvent rf x ⟨"replay", [boolV ic, boolV cp]⟩

/-- Multi-step stage-faithful recovery/retry trace for a single request `rf`,
preserving the current occupying slot key (`y.slotOverwritten = x.slotOverwritten`),
zero post-commit `runDomain` entries, and zero duplicate commits after
`domainCommitted = true`. -/
inductive FaithfulRecoveryTrace (rf : RequestIdentity) (p : Params) : RS → RS → Prop where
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

theorem FaithfulRecoveryTrace.trans {rf : RequestIdentity} {p : Params} {x y z : RS}
    (h1 : FaithfulRecoveryTrace rf p x y) (h2 : FaithfulRecoveryTrace rf p y z) :
    FaithfulRecoveryTrace rf p x z := by
  induction h1 with
  | refl _ => exact h2
  | cons hs hf hk hm _ ih => exact .cons hs hf hk hm (ih h2)

theorem FaithfulRecoveryTrace.reachable {rf : RequestIdentity} {p : Params} {x y : RS}
    (hr : Reachable M p (enc x)) (ht : FaithfulRecoveryTrace rf p x y) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ _ _ ih => exact ih (.step _ hr hs)

/-- Converged terminal predicate after crash recovery and faithful same-key retry. -/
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

private theorem step_replay_faithful {rf : RequestIdentity} {p : Params} {x : RS}
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2)
    (hpub : x.slotIsConfirm200 = true → x.confirmPublished = true) :
    let y := nextReplay x x.slotIsConfirm200 true
    step M p (enc x) ⟨"replay", [boolV x.slotIsConfirm200, boolV true]⟩ = some (enc y) ∧
    FaithfulEvent rf x ⟨"replay", [boolV x.slotIsConfirm200, boolV true]⟩ ∧
    y.phase = 0 ∧ y.slotStatus = 2 ∧ y.lastAction = 7 ∧
    y.slotOverwritten = x.slotOverwritten ∧ y.domainCommitted = x.domainCommitted ∧
    y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns := by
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

/-- From any reachable `done`, idle state, recovery (when an unpublished `confirm:`
200 OK is pending) followed by faithful `replay` converges with zero `runDomain` calls. -/
private theorem converge_from_done_idle {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0) (hs2 : x.slotStatus = 2) :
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
    have hx1pub : x1.slotIsConfirm200 = true → x1.confirmPublished = true := by
      intro _; simp [x1, nextRecoverBoardTx]
    obtain ⟨hstep2, hfaith2, h2p, h2s, h2a, h2o, h2d, h2c, h2pr⟩ :=
      step_replay_faithful (rf := rf) (p := p) hx1p hx1s hx1pub
    refine ⟨nextReplay x1 x1.slotIsConfirm200 true,
      .cons hstep1 .recoverBoardTx (by simp [x1, nextRecoverBoardTx]) hmon1
        (.cons hstep2 hfaith2 h2o (fun hdc => by simp [h2d, h2c, h2pr, h2p, hdc]) (.refl _)),
      h2p, h2s, h2a, ?_, ?_, ?_, ?_⟩
    · simp [nextReplay, x1, nextRecoverBoardTx]
    · rw [h2c]; dsimp [x1, nextRecoverBoardTx]
      cases hdc : x.domainCommitted <;> simp [hdc] at hcc ⊢ <;> omega
    · simp [nextReplay, x1, nextRecoverBoardTx, hpr]
    · intro hdc; simp [nextReplay, x1, nextRecoverBoardTx, hdc] at hcc ⊢; exact hcc
  · have hpub : x.slotIsConfirm200 = true → x.confirmPublished = true := by
      intro hx200
      cases hcfp : x.confirmPublished
      · exact absurd ⟨hx200, hcfp⟩ hcp
      · rfl
    obtain ⟨hstep, hfaith, hp', hs', ha', ho', hd', hc', hpr'⟩ :=
      step_replay_faithful (rf := rf) (p := p) hp0 hs2 hpub
    refine ⟨nextReplay x x.slotIsConfirm200 true,
      .cons hstep hfaith ho' (fun hdc => by simp [hd', hc', hpr', hp', hdc]) (.refl _),
      hp', hs', ha', ho', ?_, ?_, ?_⟩
    · rw [hc']; cases hdc : x.domainCommitted <;> simp [hdc] at hcc <;> omega
    · simp [hpr', hpr]
    · intro hdc; simp [hd', hc', hdc] at hcc ⊢; exact hcc

/-- Helper: finish from `phase = 6` once either `x.committedDone = true` OR
`rf.isConfirm = false`, reading exact `x.committedDone`, `x.slotIsConfirm200`,
and `x.confirmPublished` from disk. -/
private theorem finish_from_running_ready {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp6 : x.phase = 6)
    (hready : rf.isConfirm = true → x.committedDone = true) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hcc, _⟩ := P.currentKeyCount
  let icArg : Bool := if x.committedDone then x.slotIsConfirm200 else false
  let cpArg : Bool := if x.committedDone && x.slotIsConfirm200 then x.confirmPublished else true
  have hroom : (((!(x.committedDone || x.committedDone) && (0 == 0)) ||
      ((x.committedDone || x.committedDone) && (if x.committedDone then x.committedMatch else true))) &&
      !x.domainCommitted = true) → x.commitCount + 1 ≤ p "maxOps" := by
    intro hc
    cases hdc : x.domainCommitted
    · simp [hdc] at hcc; omega
    · simp [hdc] at hc
  let x1 := nextFinish x x.committedDone true 0 icArg cpArg
  have hstep1 : step M p (enc x)
      ⟨"finish", [boolV x.committedDone, boolV true, enumV 0, boolV icArg, boolV cpArg]⟩ =
      some (enc x1) := by
    rw [step_finish p x hb]; dsimp only
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨by decide, hp6, hroom⟩)]
  have hfaith1 : FaithfulEvent rf x
      ⟨"finish", [boolV x.committedDone, boolV true, enumV 0, boolV icArg, boolV cpArg]⟩ := by
    refine .finish x.committedDone true 0 icArg cpArg rfl (fun _ => rfl) (fun hcf _ => hready hcf) rfl ?_
    cases hcd : x.committedDone <;> cases hc2 : x.slotIsConfirm200 <;> simp [cpArg, hcd, hc2]
  have hmon1 : x.domainCommitted = true →
      x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
      x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
    intro hdc; simp [x1, nextFinish, hdc]
  have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
  have hx1p : x1.phase = 0 := by simp [x1, nextFinish]
  have hx1s : x1.slotStatus = 2 := by
    dsimp [x1, nextFinish]; cases x.committedDone <;> simp
  obtain ⟨y, ht2, hc2⟩ := converge_from_done_idle (rf := rf) hr1 hmax hx1p hx1s
  have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextFinish]
  refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
    hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
    hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
  intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1

/-- From `phase = 6` (`running`), faithful completion converges:
- If `rf.isConfirm = true` and not yet staged (`committedDone = false`), the
  confirm board transaction MUST first execute `stageTxCommit(true, true, true)`
  and then `finish(committedDone = true, isConfirm200 = true, ...)`.
- Otherwise, `finish` reads exact `x.committedDone`, `x.slotIsConfirm200`, and
  `x.confirmPublished` from disk and converges via recovery/replay. -/
private theorem converge_from_running {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp6 : x.phase = 6)
    (hcf_dom : rf.isConfirm = true → x.domainCommitted = true → x.committedDone = true) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  by_cases hneed : rf.isConfirm = true ∧ x.committedDone = false
  · obtain ⟨hcf, hcd0⟩ := hneed
    have hb := bounds_of_reach hr
    have P := props_of_reach hr
    obtain ⟨hcc, _⟩ := P.currentKeyCount
    have hdc0 : x.domainCommitted = false := by
      cases hdc : x.domainCommitted
      · rfl
      · exact absurd (hcf_dom hcf hdc) (by simp [hcd0])
    have ha14 : x.lastAction = 14 := by
      rcases P.runningAction hp6 with ⟨_, hdc1⟩ | h14
      · simp [hdc0] at hdc1
      · exact h14
    have hnp : x.hasPreparedServiceTx = false := by
      cases hpr : x.hasPreparedServiceTx
      · rfl
      · exact absurd hp6 (P.preparedBlocksProgress hpr).2.2.1
    have hroom : (true && !x.domainCommitted) = true → x.commitCount + 1 ≤ p "maxOps" := by
      intro _; simp [hdc0] at hcc; omega
    let x1 := nextStageTxCommit x true true true
    have hstep1 : step M p (enc x) ⟨"stageTxCommit", [boolV true, boolV rf.isConfirm, boolV true]⟩ =
        some (enc x1) := by
      rw [hcf, step_stageTxCommit p x hb]
      rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hp6, ha14, hnp, hcd0, hroom⟩)]
    have hfaith1 : FaithfulEvent rf x ⟨"stageTxCommit", [boolV true, boolV rf.isConfirm, boolV true]⟩ :=
      .stageTxCommit true
    have hkeep1 : x1.slotOverwritten = x.slotOverwritten := by simp [x1, nextStageTxCommit]
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro h; simp [hdc0] at h
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 6 := by simp [x1, nextStageTxCommit, hp6]
    have hx1ready : rf.isConfirm = true → x1.committedDone = true := fun _ => by
      simp [x1, nextStageTxCommit]
    obtain ⟨y, ht2, hc2⟩ := finish_from_running_ready (rf := rf) hr1 hmax hx1p hx1ready
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro h; simp [hdc0] at h
  · have hready : rf.isConfirm = true → x.committedDone = true := by
      intro hcf
      cases hcd : x.committedDone
      · exact absurd ⟨hcf, hcd⟩ hneed
      · rfl
    exact finish_from_running_ready (rf := rf) hr hmax hp6 hready

/-- From `phase = 2` (`pendingTxCleared`), faithful `inspectApplied` passes the
real `x.domainCommitted` fact, skipping `check()` and `runDomain` when already
applied, or executing once via `gateCheckPending(true)` when unapplied. -/
private theorem converge_from_phase2 {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp2 : x.phase = 2)
    (hcf_dom : rf.isConfirm = true → x.domainCommitted = true → x.committedDone = true) :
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
    have hx2cf : rf.isConfirm = true → x2.domainCommitted = true → x2.committedDone = true := by
      intro _ h; simp [x2, nextGateCheckPending, hx1dc] at h
    obtain ⟨y, ht3, hc3⟩ := converge_from_running (rf := rf) hr2 hmax hx2p hx2cf
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1
        (.cons hstep2 (.gateCheckPending true) hkeep2 hmon2 ht3),
      hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
      hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
    intro h; simp [hdc] at h
  · have hx1p : x1.phase = 6 := by simp [x1, nextInspectApplied, hdc]
    have hx1cf : rf.isConfirm = true → x1.domainCommitted = true → x1.committedDone = true := by
      intro hcf _; exact hcf_dom hcf hdc
    obtain ⟨y, ht2, hc2⟩ := converge_from_running (rf := rf) hr1 hmax hx1p hx1cf
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro h; exact hc2.2.2.2.2.2.2 (hmon1 h).1

/-- From `phase = 0` (`idle`) matching `rf` and excluding legacy schema-0 pending
`new` receipts, stage-faithful recovery and same-request retry always converge. -/
private theorem converge_from_idle {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hp0 : x.phase = 0)
    (hmf : StateMatchesIdentity rf x)
    (hrecov : RecoverableRequest rf x) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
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
    have hmon1 : x.domainCommitted = true →
        x1.domainCommitted = true ∧ x1.commitCount = x.commitCount ∧
        x1.postCommitRuns = x.postCommitRuns ∧ ¬(x1.phase = 6 ∧ x1.lastAction = 14) := by
      intro hdc; simp [x1, nextRecoverBoardTx, hdc, hp0]
    have hr1 : Reachable M p (enc x1) := .step _ hr hstep1
    have hx1p : x1.phase = 0 := by simp [x1, nextRecoverBoardTx, hp0]
    have hx1s : x1.slotStatus = 2 := by simp [x1, nextRecoverBoardTx]
    obtain ⟨y, ht2, hc2⟩ := converge_from_done_idle (rf := rf) hr1 hmax hx1p hx1s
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
      · -- Subcase 2a: empty non-legacy slot -> lookup passes isConfirm200 = false (not done)
        have hdc : x.domainCommitted = false := (P.emptyUncommitted hs0 hla).1
        let x1 := nextLookup x rf.mode true false 0 false true rf.isNew rf.schemaCurrent false true
        have hstep1 : step M p (enc x)
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 0,
              boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inl ⟨hs0, hla⟩⟩)]
        have hfaith1 : FaithfulEvent rf x
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 0,
              boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ :=
          .lookup rf.mode true false 0 false true rf.isNew rf.schemaCurrent false true
            rfl rfl (by simp [hs0]) rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0]) (by simp [hs0])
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
          have hx2cf : rf.isConfirm = true → x2.domainCommitted = true → x2.committedDone = true := by
            intro _ h; simp [x2, nextGateCheckNew, hx1dc] at h
          obtain ⟨y, ht3, hc3⟩ := converge_from_running (rf := rf) hr2 hmax hx2p hx2cf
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
          have hx3cf : rf.isConfirm = true → x3.domainCommitted = true → x3.committedDone = true := by
            intro _ h; simp [x3, nextSlotPendingTxCheck, hx2np, hx2dc] at h
          obtain ⟨y, ht4, hc4⟩ := converge_from_running (rf := rf) hr3 hmax hx3p hx3cf
          refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1
              (.cons hstep2 (.gateCheckNew true) hkeep2 hmon2 (.cons hstep3 hfaith3 hkeep3 hmon3 ht4)),
            hc4.1, hc4.2.1, hc4.2.2.1, hc4.2.2.2.1.trans (hkeep3.trans (hkeep2.trans hkeep1)),
            hc4.2.2.2.2.1, hc4.2.2.2.2.2.1, ?_⟩
          intro h; simp [hdc] at h
      · -- Subcase 2b: legacyPending active -> lookup passes isConfirm200 = false (not done)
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
        let x1 := nextLookup x rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
        have hstep1 : step M p (enc x)
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
              boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ = some (enc x1) := by
          rw [step_lookup p x hb]
          rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inr hm_eq⟩)]
        have hfaith1 : FaithfulEvent rf x
            ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
              boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
              boolV false, boolV true]⟩ :=
          .lookup rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
            rfl rfl (by simp [hs0]) rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0]) (by simp [hs0])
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
        have hx2cf : rf.isConfirm = true → x2.domainCommitted = true → x2.committedDone = true := by
          simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcf_dom
        obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 (rf := rf) hr2 hmax hx2p hx2cf
        refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 (.cons hstep2 hfaith2 hkeep2 hmon2 ht3),
          hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
          hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
        intro hdc; exact hc3.2.2.2.2.2.2 (hmon2 (hmon1 hdc).1).1
    · -- Case 3: slotStatus = pending (1) -> lookup passes isConfirm200 = false (receipts.go:153,161)
      obtain ⟨hm_eq, _, _⟩ := hocc (.inl (by omega))
      have hsh : slotHitFn x rf.mode true = true := by simp [slotHitFn, hs1]
      have hsc1 : x.slotSchemaCurrent = true := P.pendingSchemaCurrent hs1
      let x1 := nextLookup x rf.mode true true 0 false true rf.isNew rf.schemaCurrent false true
      have hstep1 : step M p (enc x)
          ⟨"lookup", [enumV rf.mode, boolV true, boolV true, enumV 0,
            boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
            boolV false, boolV true]⟩ = some (enc x1) := by
        rw [step_lookup p x hb]
        rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hrfm, by decide, hp0, .inr hm_eq⟩)]
      have hfaith1 : FaithfulEvent rf x
          ⟨"lookup", [enumV rf.mode, boolV true, boolV true, enumV 0,
            boolV false, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
            boolV false, boolV true]⟩ :=
        .lookup rf.mode true true 0 false true rf.isNew rf.schemaCurrent false true
          rfl rfl (by simp [hs1]) rfl rfl rfl (by simp [hs1]) (by simp [hs1]) (by simp [hs1])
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
      have hx2cf : rf.isConfirm = true → x2.domainCommitted = true → x2.committedDone = true := by
        simpa [x2, nextPendingTxCheck, x1, nextLookup] using hcf_dom
      obtain ⟨y, ht3, hc3⟩ := converge_from_phase2 (rf := rf) hr2 hmax hx2p hx2cf
      refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 (.cons hstep2 hfaith2 hkeep2 hmon2 ht3),
        hc3.1, hc3.2.1, hc3.2.2.1, hc3.2.2.2.1.trans (hkeep2.trans hkeep1),
        hc3.2.2.2.2.1, hc3.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc3.2.2.2.2.2.2 (hmon2 (hmon1 hdc).1).1
    · -- Case 4: slotStatus = done (2) -> replay reads real x.slotIsConfirm200 & x.confirmPublished
      exact converge_from_done_idle (rf := rf) hr hmax hp0 hs2

/-- Universal stage-faithful crash-replay convergence theorem for BOTH `scoped`
(including `confirm:` staged requests) and EVERY currently occupying `liveSlot`
key (initial Key A and subsequent Keys B, C, ...):
From ANY reachable state `x` (`phase 0..6`) matching `rf : RequestIdentity` and
excluding unrecoverable legacy schema-0 pending `new` receipts, there exists a
finite `FaithfulRecoveryTrace rf p x y` reaching `Converged x y` where every
`Lookup`, `PendingTxCheck`, `InspectApplied`, `StageTxCommit`, `Finish`, and
`Replay` event matches real persisted disk state at that stage. -/
theorem crash_replay_converges {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x)) (hmax : 1 ≤ p "maxOps")
    (hmf : StateMatchesIdentity rf x)
    (hrecov : RecoverableRequest rf x) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧ Converged x y := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hph : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 ∨
      x.phase = 4 ∨ x.phase = 5 ∨ x.phase = 6 := by have := hb.phase; omega
  have hcf_dom := hmf.2.2.2.2.2.2
  rcases hph with hp0 | hp1 | hp2 | hp3 | hp4 | hp5 | hp6
  · exact converge_from_idle hr hmax hp0 hmf hrecov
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
        · obtain ⟨_, hnew, hsc⟩ := hmf.2.2.1 (.inr hla)
          have hnr := hrecov (.inr hla)
          rw [hnew, hsc]
          cases hn : rf.isNew <;> cases hs : rf.schemaCurrent <;> simp_all
      have hx1p : x1.phase = 2 := by simp [x1, nextPendingTxCheck, hprp, hnot_ln]
      have hx1cf : rf.isConfirm = true → x1.domainCommitted = true → x1.committedDone = true := by
        simpa [x1, nextPendingTxCheck] using hcf_dom
      obtain ⟨y, ht2, hc2⟩ := converge_from_phase2 (rf := rf) hr1 hmax hx1p hx1cf
      refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
        hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
        hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
    · have hx1p : x1.phase = 0 := by simp [x1, nextPendingTxCheck, hprp]
      have hx1mf : StateMatchesIdentity rf x1 := by
        refine ⟨hmf.1, hmf.2.1, ?_, ?_, ?_, ?_, ?_⟩
        · simpa [x1, nextPendingTxCheck] using hmf.2.2.1
        · simpa [x1, nextPendingTxCheck] using hmf.2.2.2.1
        · simpa [x1, nextPendingTxCheck] using hmf.2.2.2.2.1
        · intro ⟨_, _, hne⟩; exact absurd hx1p hne
        · simpa [x1, nextPendingTxCheck] using hcf_dom
      have hx1rec : RecoverableRequest rf x1 := by
        simpa [RecoverableRequest, x1, nextPendingTxCheck] using hrecov
      obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1mf hx1rec
      refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
        hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
        hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
      intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · exact converge_from_phase2 (rf := rf) hr hmax hp2 hcf_dom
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
    have hx1cf : rf.isConfirm = true → x1.domainCommitted = true → x1.committedDone = true := by
      intro _ h; simp [x1, nextGateCheckPending, hdc0] at h
    obtain ⟨y, ht2, hc2⟩ := converge_from_running (rf := rf) hr1 hmax hx1p hx1cf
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
    have hx1mf : StateMatchesIdentity rf x1 := by
      refine ⟨hmf.1, hmf.2.1, ?_, ?_, ?_, ?_, ?_⟩
      · simpa [x1, nextGateCheckNew] using hmf.2.2.1
      · simpa [x1, nextGateCheckNew] using hmf.2.2.2.1
      · simpa [x1, nextGateCheckNew] using hmf.2.2.2.2.1
      · intro ⟨_, _, hne⟩; exact absurd hx1p hne
      · simpa [x1, nextGateCheckNew] using hcf_dom
    have hx1rec : RecoverableRequest rf x1 := by
      simpa [RecoverableRequest, x1, nextGateCheckNew] using hrecov
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1mf hx1rec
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
    have hx1mf : StateMatchesIdentity rf x1 := by
      refine ⟨hmf.1, hmf.2.1, ?_, ?_, ?_, ?_, ?_⟩
      · simpa [x1, nextSlotPendingTxCheck] using hmf.2.2.1
      · simpa [x1, nextSlotPendingTxCheck] using hmf.2.2.2.1
      · simpa [x1, nextSlotPendingTxCheck] using hmf.2.2.2.2.1
      · intro ⟨_, _, hne⟩; exact absurd hx1p hne
      · simpa [x1, nextSlotPendingTxCheck] using hcf_dom
    have hx1rec : RecoverableRequest rf x1 := by
      simpa [RecoverableRequest, x1, nextSlotPendingTxCheck] using hrecov
    obtain ⟨y, ht2, hc2⟩ := converge_from_idle hr1 hmax hx1p hx1mf hx1rec
    refine ⟨y, .cons hstep1 hfaith1 hkeep1 hmon1 ht2,
      hc2.1, hc2.2.1, hc2.2.2.1, hc2.2.2.2.1.trans hkeep1,
      hc2.2.2.2.2.1, hc2.2.2.2.2.2.1, ?_⟩
    intro hdc; exact hc2.2.2.2.2.2.2 (hmon1 hdc).1
  · exact converge_from_running (rf := rf) hr hmax hp6 hcf_dom

/-- Conservative terminal theorem for legacy schema-0 pending `new` receipts:
When a legacy schema-0 `new` intent (`rf.isNew = true`, `rf.schemaCurrent = false`)
is pending (`slotStatus = 0 ∧ legacyActive = true`) with no prepared service-group
tx, a faithful same-request retry (`lookup` followed by `pendingTxCheck`)
deterministically terminates in `idle` with `lastAction = 4` (`refuseLegacyNew`),
preserving `slotStatus`, `legacyActive`, `domainCommitted`, `commitCount`, and
`postCommitRuns` without ever running `applied()`, `check()`, or `runDomain`. -/
theorem legacy_new_pending_conservative_terminal {rf : RequestIdentity} {p : Params} {x : RS}
    (hr : Reachable M p (enc x))
    (hp0 : x.phase = 0) (hs0 : x.slotStatus = 0) (hla : x.legacyActive = true)
    (hnp : x.hasPreparedServiceTx = false)
    (hmf : StateMatchesIdentity rf x)
    (hnew : rf.isNew = true) (hsch : rf.schemaCurrent = false) :
    ∃ y, FaithfulRecoveryTrace rf p x y ∧
      y.phase = 0 ∧ y.lastAction = 4 ∧
      y.slotStatus = 0 ∧ y.legacyActive = true ∧
      y.domainCommitted = x.domainCommitted ∧
      y.commitCount = x.commitCount ∧ y.postCommitRuns = x.postCommitRuns := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  obtain ⟨hm_eq, _, _⟩ := hmf.2.2.1 (.inr hla)
  have hm0 : x.slotMode = 0 := by
    have := hb.mode
    by_cases h1 : x.slotMode = 1
    · have := P.liveNoLegacy h1; simp [hla] at this
    · omega
  have hrf0 : rf.mode = 0 := hm_eq.symm.trans hm0
  let x1 := nextLookup x rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
  have hstep1 : step M p (enc x)
      ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
        boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
        boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_lookup p x hb]
    rw [ite_eq_left_of_eq_true _ _ (eq_true ⟨hmf.1, by decide, hp0, .inr hm_eq⟩)]
  have hfaith1 : FaithfulEvent rf x
      ⟨"lookup", [enumV rf.mode, boolV true, boolV false, enumV 1,
        boolV true, boolV true, boolV rf.isNew, boolV rf.schemaCurrent,
        boolV false, boolV true]⟩ :=
    .lookup rf.mode true false 1 true true rf.isNew rf.schemaCurrent false true
      rfl rfl (by simp [hs0]) rfl rfl rfl (by simp [hs0, hla]) (by simp [hs0]) (by simp [hs0])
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

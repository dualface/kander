import KanderFormal.Proofs.BoardRecovery
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.ImportLeasePause
import KanderFormal.Proofs.FormMigration
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.ServerIntegration
import KanderFormal.Proofs.ServerIntegrationFlow

/-! Composite crash-recovery proof for startup lease extension, in-process
board transaction recovery, two-tier claim-vs-index settlement preconditions,
strictly ordered `project.open()` stage transition trajectories, explicit
server-clock publication-boundary lease freshness, multi-project
`unopenedProject` fault isolation with background reopen trajectories, and
`pauseImportLeases` skip protection across
`internal/server/{board_recovery,project,startup_leases,task_index,project_reopen,import_lease_pause,server}.go`.

Together with `Proofs.JournalMaintenanceRecovery`, this closes all formalizable
gaps in residual item `20261209-journal-replay-decisions-v2-task.001`.

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by differential vector replay and source SHA-256 verification in
   `scripts/formal-check.sh`.
3. OS/runtime guarantees in `internal/server/`: mutex serialization (`p.mu`,
   `s.mu`), exclusive data-directory lock, exclusive board lock and shared/exclusive
   `journal.lock`, monotonic server clock `s.now()`, atomic JSON file writes,
   accurate filesystem existence/read checks, and eventual retry scheduling. -/
namespace KanderFormal.Proofs.StartupLeaseRecovery

open KanderFormal
open KanderFormal.Proofs.BoardRecovery
open KanderFormal.Proofs.JournalPartition
open KanderFormal.Proofs.ImportLeasePause
open KanderFormal.Proofs.FormMigration

private abbrev p0 : Params := fun _ => 0

/-! ## 1. `Prepared` vs `Unpartitioned` split and two-tier settlement preconditions -/

/-- Leaving `Prepared` sets `recoverySettle = true`, whereas leaving only
`Unpartitioned` (with `prepared = false`) leaves `recoverySettle` unchanged
(clearing caches, resetting the event log, and notifying hosts without triggering
claim/lease settlement). -/
theorem prepared_vs_unpartitioned_settlement_split (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ (x.phase = 2 ∧ x.settle = true)) (hw : x.worker = true) :
    -- Case A: prepared departs -> recoverySettle becomes true
    (x.prepared = true →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV true, boolV false, boolV false, boolV x.unpart]⟩ =
        some (enc { x with prepared := false, settle := true })) ∧
    -- Case B: only unpartitioned departs (prepared = false) -> recoverySettle stays false
    (x.prepared = false → x.unpart = true → x.settle = false →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x)
        ⟨"replayStep", [boolV false, boolV false, boolV true, boolV false]⟩ =
        some (enc { x with unpart := false, settle := false })) := by
  refine ⟨?_, ?_⟩
  · intro hprep
    rw [step_replayStep p0 x hp]
    cases hu : x.unpart <;> simp [ReplayGuard, hph, hw, hprep, hu]
  · intro hnp hu hns
    rw [step_replayStep p0 x hp]
    rcases hph with h3 | ⟨_, hs⟩
    · simp [ReplayGuard, h3, hw, hnp, hu, hns]
    · simp [hns] at hs

/-- Two-tier settlement precondition distinction:
- Tier 1 (`reconcileClaims` + `startupLeases` / `settleClaims`) executes as soon
  as `after.Prepared == 0 && recoverySettle == true`, EVEN WHEN
  `after.Unpartitioned > 0` (`unpart = true`) or `phase == ready` after
  `fullImportReconciled`.
- Tier 2 (`reconcileIndex` / `finishIndexRebuild`) additionally requires
  `after.Unpartitioned == 0 && !recoverySettle`; residual `Unpartitioned` blocks
  index reconciliation until a subsequent replay clears it. -/
theorem two_tier_settlement_preconditions (x : BR) (hp : x.phase < 5)
    (hph : x.phase = 3 ∨ x.phase = 2) (hw : x.worker = true)
    (hnp : x.prepared = false) (hunp : x.unpart = true) (hset : x.settle = true) :
    let x1 : BR := { x with settle := false, leases := true }
    let x2 : BR := { x1 with unpart := false }
    -- Tier 1 succeeds immediately with unpartitioned still true:
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x) ⟨"settleClaims", []⟩ = some (enc x1) ∧
    -- Tier 2 is still blocked while unpartitioned = true:
    step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1) ⟨"finishIndexRebuild", []⟩ = none ∧
    -- Once unpartitioned departs in rebuilding phase, Tier 2 succeeds:
    (x.phase = 3 →
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x1)
        ⟨"replayStep", [boolV false, boolV false, boolV true, boolV false]⟩ = some (enc x2) ∧
      step Machines.BoardRecovery.boardRecoveryMachine p0 (enc x2) ⟨"finishIndexRebuild", []⟩ =
        some (enc { x2 with phase := 2, idxValid := true, worker := false })) := by
  refine ⟨?_, ?_, ?_⟩
  · exact (unpartitioned_blocks_rebuild_not_settle p0 x hp hph hw hnp hunp hset).1
  · exact (unpartitioned_blocks_rebuild_not_settle p0 x hp hph hw hnp hunp hset).2.1
  · intro h3
    refine ⟨?_, ?_⟩
    · have hstep := step_replayStep p0 { x with settle := false, leases := true } hp false false true false
      simpa [ReplayGuard, h3, hw, hnp, hunp] using hstep
    · have hstep := step_finishIndexRebuild p0 { x with unpart := false, settle := false, leases := true } hp
      simpa [h3, hw, hnp] using hstep

/-! ## 2. Explicit clock projection and publication-boundary startup lease extension -/

/-- Exact clock-based `Live` projection matching `claim_kernel.go:62-67`
(`r.ExpiresAt.After(p.server.now())`). -/
def liveAt (now expiresAt : Nat) : Bool :=
  decide (now < expiresAt)

/-- Exact `startupLeases` expiry update (`internal/server/startup_leases.go:23-28`):
gives every active lease at least `now + ttl`, leaving longer expiries intact. -/
def extendStartupLease (now ttl expiresAt : Nat) : Nat :=
  if expiresAt < now + ttl then now + ttl else expiresAt

theorem liveAt_extendStartupLease (now ttl expiresAt reqNow : Nat)
    (hwin : reqNow < now + ttl) :
    liveAt reqNow (extendStartupLease now ttl expiresAt) = true := by
  unfold liveAt extendStartupLease
  split <;> simp <;> omega

/-- Publication-boundary startup lease recovery theorem across ALL THREE lease
kernels (`ServerClaim`, `ServerGroupLease`, `ServerIntegration`) with explicit
server clock progression:
Suppose `reconcileClaims` first ran `startupLeases` at `t0`, then slow index
reconstruction consumed `deltaIdx` ticks and opening remaining projects consumed
`deltaOthers` ticks (reaching publication boundary `tPub = t0 + deltaIdx + deltaOthers`,
even when `deltaIdx + deltaOthers ≥ ttl`). Because `project.open()` and
`Server.load()` run `refreshStartupLeases()` at `tPub` right before exposing the
project to HTTP requests:
- For EVERY request arriving at `tReq < tPub + ttl` (including immediately at
  readiness `tReq = tPub`), the clock-projected `liveAt tReq exp'` is `true`,
  and all three kernels (`ServerClaim`, `ServerGroupLease`, `ServerIntegration`)
  unconditionally REFUSE competing takeover / group claim / integration claim! -/
theorem publication_boundary_startup_leases_prevent_takeover (p : Params)
    (t0 deltaIdx deltaOthers ttl tReq : Nat)
    (_httl : ttl > 0)
    (hreq : tReq < t0 + deltaIdx + deltaOthers + ttl)
    -- Persisted expiries before startup (may be arbitrarily lapsed: 0, < t0, etc.):
    (expTask expGroup expInt : Nat)
    -- Task claim (active) + pending committed claim
    (cl : ServerClaim.Cl) (hclActive : cl.st = 2)
    (clPend : ServerClaim.Cl) (hpend : clPend.st = 1 ∧ clPend.held = true)
    -- Group lease (active)
    (gl : ServerGroupLease.Gl) (hglActive : gl.st = 1)
    -- Integration target lease (active)
    (it : ServerIntegration.It) (hitActive : it.st = 1) :
    let tPub := t0 + deltaIdx + deltaOthers
    -- Initial startupLeases at t0, followed by publication-boundary refresh at tPub:
    let expTask' := extendStartupLease tPub ttl (extendStartupLease t0 ttl expTask)
    let expGroup' := extendStartupLease tPub ttl (extendStartupLease t0 ttl expGroup)
    let expInt' := extendStartupLease tPub ttl (extendStartupLease t0 ttl expInt)
    -- Concrete clock projections at request time tReq:
    let clAtReq : ServerClaim.Cl := { cl with live := liveAt tReq expTask' }
    let glAtReq : ServerGroupLease.Gl := { gl with live := liveAt tReq expGroup' }
    let itAtReq : ServerIntegration.It := { it with live := liveAt tReq expInt' }
    -- (1a) Pending committed task claim reconciles to active + live:
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clPend)
      ⟨"reconcile", [boolV true]⟩ = some (ServerClaim.enc ⟨true, 2, clPend.gen, true⟩) ∧
    -- (1b) Active task claim projected at tReq has live = true and refuses non-restart takeover:
    (liveAt tReq expTask' = true ∧
     step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc cl) ⟨"startup", []⟩ =
       some (ServerClaim.enc clAtReq) ∧
     ∀ expected g tg fresh,
       step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clAtReq)
         ⟨"takeover", [natV expected, boolV fresh, boolV false, natV g, natV tg]⟩ = none) ∧
    -- (2) Active group lease projected at tReq has live = true and refuses competing claim:
    (liveAt tReq expGroup' = true ∧
     step Machines.ServerGroupLease.serverGroupLeaseMachine p (ServerGroupLease.enc gl) ⟨"startup", []⟩ =
       some (ServerGroupLease.enc glAtReq) ∧
     ∀ hdr g tg sc ex ro de,
       step Machines.ServerGroupLease.serverGroupLeaseMachine p (ServerGroupLease.enc glAtReq)
         ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro, boolV de]⟩ = none) ∧
    -- (3) Active integration lease projected at tReq has live = true and refuses competing claim:
    (liveAt tReq expInt' = true ∧
     step Machines.ServerIntegration.serverIntegrationMachine p (ServerIntegration.enc it) ⟨"startup", []⟩ =
       some (ServerIntegration.enc itAtReq) ∧
     ∀ eg er rg rr se ac am ag pu ct,
       step Machines.ServerIntegration.serverIntegrationMachine p (ServerIntegration.enc itAtReq)
         ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am,
           natV ag, enumV pu, boolV ct]⟩ = none) := by
  have hlt : liveAt tReq (extendStartupLease (t0 + deltaIdx + deltaOthers) ttl (extendStartupLease t0 ttl expTask)) = true :=
    liveAt_extendStartupLease _ ttl _ tReq hreq
  have hlg : liveAt tReq (extendStartupLease (t0 + deltaIdx + deltaOthers) ttl (extendStartupLease t0 ttl expGroup)) = true :=
    liveAt_extendStartupLease _ ttl _ tReq hreq
  have hli : liveAt tReq (extendStartupLease (t0 + deltaIdx + deltaOthers) ttl (extendStartupLease t0 ttl expInt)) = true :=
    liveAt_extendStartupLease _ ttl _ tReq hreq
  refine ⟨?_, ⟨hlt, ?_, ?_⟩, ⟨hlg, ?_, ?_⟩, ⟨hli, ?_, ?_⟩⟩
  · rw [ServerClaim.step_reconcile p clPend (by omega) true]
    simp [ServerClaim.reconciled, hpend.1, hpend.2]
  · rw [ServerClaim.step_startup]; simp [hclActive, hlt]
  · intro expected g tg fresh
    rw [ServerClaim.step_takeover]
    have hv : ServerClaim.Valid { cl with live := liveAt tReq (extendStartupLease (t0 + deltaIdx + deltaOthers) ttl (extendStartupLease t0 ttl expTask)) } :=
      ⟨hclActive, hlt⟩
    simp [hv]
  · rw [ServerGroupLease.step_startup]; simp [hglActive, hlg]
  · intro hdr g tg sc ex ro de
    exact ServerGroupLease.claim_valid_refused p _ hdr g tg sc ex ro de ⟨hglActive, hlg⟩
  · rw [ServerIntegration.step_startup]; simp [hitActive, hli]
  · intro eg er rg rr se ac am ag pu ct
    exact ServerIntegration.claim_valid_refused p _ eg er rg rr se ac am ag pu ct ⟨hitActive, hli⟩

/-! ## 3. Strictly ordered `project.open()` stage transition trajectory -/

/-- Exact ordered stages of `project.open()` (`internal/server/project.go:101-149`),
including the publication-boundary `refreshStartupLeases()` after `reconcileIndex()`. -/
inductive OpenStage where
  | s0_init
  | s1_controlDir
  | s2_bindingPolicy
  | s3_recoverImport
  | s4_initStorage
  | s5_journalOrMigrate
  | s6_residualActivation
  | s7_openEvents
  | s8_reconcileClaims
  | s9_reconcileIndex
  | s10_boundaryLeases
  | s11_ready
  deriving DecidableEq

/-- State of one `project.open()` execution tracking completed stages, server
clock `now`, and persisted active lease expiry `leaseExp`. -/
structure OpenState where
  stage               : OpenStage
  controlDirDone      : Bool
  bindingPolicyDone   : Bool
  recoverImportDone   : Bool
  initStorageDone     : Bool
  journalOrMigrateDone : Bool
  residualDone        : Bool
  eventsDone          : Bool
  claimsSettled       : Bool
  indexReconciled     : Bool
  boundaryRefreshed   : Bool
  now                 : Nat
  leaseExp            : Nat
  deriving DecidableEq

def initialOpenState (t0 exp0 : Nat) : OpenState :=
  { stage := .s0_init
    controlDirDone := false
    bindingPolicyDone := false
    recoverImportDone := false
    initStorageDone := false
    journalOrMigrateDone := false
    residualDone := false
    eventsDone := false
    claimsSettled := false
    indexReconciled := false
    boundaryRefreshed := false
    now := t0
    leaseExp := exp0 }

/-- Single-stage transition relation for `project.open()`: each stage can fire
ONLY from its exact immediate predecessor (offline maintenance skips `s2` and
`s6`), and the clock advances monotonically by arbitrary `delta : Nat` at each
I/O stage (including `reconcileIndex`). -/
inductive OpenStep (isMaintenance : Bool) (ttl : Nat) : OpenState → OpenState → Prop where
  | doControlDir {s : OpenState} (h : s.stage = .s0_init) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s1_controlDir, controlDirDone := true, now := s.now + d }
  | doBindingPolicy {s : OpenState} (h : s.stage = .s1_controlDir) (hm : isMaintenance = false) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s2_bindingPolicy, bindingPolicyDone := true, now := s.now + d }
  | skipBindingPolicy {s : OpenState} (h : s.stage = .s1_controlDir) (hm : isMaintenance = true) :
      OpenStep isMaintenance ttl s { s with stage := .s2_bindingPolicy }
  | doRecoverImport {s : OpenState} (h : s.stage = .s2_bindingPolicy) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s3_recoverImport, recoverImportDone := true, now := s.now + d }
  | doInitStorage {s : OpenState} (h : s.stage = .s3_recoverImport) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s4_initStorage, initStorageDone := true, now := s.now + d }
  | doJournalOrMigrate {s : OpenState} (h : s.stage = .s4_initStorage) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s5_journalOrMigrate, journalOrMigrateDone := true, now := s.now + d }
  | doResidual {s : OpenState} (h : s.stage = .s5_journalOrMigrate) (hm : isMaintenance = false) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s6_residualActivation, residualDone := true, now := s.now + d }
  | skipResidual {s : OpenState} (h : s.stage = .s5_journalOrMigrate) (hm : isMaintenance = true) :
      OpenStep isMaintenance ttl s { s with stage := .s6_residualActivation }
  | doOpenEvents {s : OpenState} (h : s.stage = .s6_residualActivation) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s7_openEvents, eventsDone := true, now := s.now + d }
  | doReconcileClaims {s : OpenState} (h : s.stage = .s7_openEvents) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with
          stage := .s8_reconcileClaims,
          claimsSettled := true,
          now := s.now + d,
          leaseExp := extendStartupLease (s.now + d) ttl s.leaseExp }
  | doReconcileIndex {s : OpenState} (h : s.stage = .s8_reconcileClaims) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s9_reconcileIndex, indexReconciled := true, now := s.now + d }
  | doBoundaryLeases {s : OpenState} (h : s.stage = .s9_reconcileIndex) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with
          stage := .s10_boundaryLeases,
          boundaryRefreshed := true,
          now := s.now + d,
          leaseExp := extendStartupLease (s.now + d) ttl s.leaseExp }
  | finishOpen {s : OpenState} (h : s.stage = .s10_boundaryLeases) :
      OpenStep isMaintenance ttl s { s with stage := .s11_ready }

def OpenStage.rank : OpenStage → Nat
  | .s0_init => 0
  | .s1_controlDir => 1
  | .s2_bindingPolicy => 2
  | .s3_recoverImport => 3
  | .s4_initStorage => 4
  | .s5_journalOrMigrate => 5
  | .s6_residualActivation => 6
  | .s7_openEvents => 7
  | .s8_reconcileClaims => 8
  | .s9_reconcileIndex => 9
  | .s10_boundaryLeases => 10
  | .s11_ready => 11

def OpenStageInv (isMaintenance : Bool) (ttl : Nat) (s : OpenState) : Prop :=
  (s.stage.rank ≥ 1 → s.controlDirDone = true) ∧
  (s.stage.rank ≥ 2 → isMaintenance = false → s.bindingPolicyDone = true) ∧
  (s.stage.rank ≥ 3 → s.recoverImportDone = true) ∧
  (s.stage.rank ≥ 4 → s.initStorageDone = true) ∧
  (s.stage.rank ≥ 5 → s.journalOrMigrateDone = true) ∧
  (s.stage.rank ≥ 6 → isMaintenance = false → s.residualDone = true) ∧
  (s.stage.rank ≥ 7 → s.eventsDone = true) ∧
  (s.stage.rank ≥ 8 → s.claimsSettled = true) ∧
  (s.stage.rank ≥ 9 → s.indexReconciled = true) ∧
  (s.stage.rank ≥ 10 → s.boundaryRefreshed = true ∧ s.now + ttl ≤ s.leaseExp)

private theorem openStep_preserves_inv (isMaintenance : Bool) (ttl : Nat) {s s' : OpenState}
    (hi : OpenStageInv isMaintenance ttl s) (hs : OpenStep isMaintenance ttl s s') :
    OpenStageInv isMaintenance ttl s' := by
  rcases hi with ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10⟩
  cases hs with
  | doControlDir h _ =>
    refine ⟨fun _ => rfl, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doBindingPolicy h _ _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]), fun _ _ => rfl, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intro hr <;> simp [OpenStage.rank] at hr
  | skipBindingPolicy h hm =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hfalse => (by rw [hm] at hfalse; cases hfalse),
      ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doRecoverImport h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf, fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doInitStorage h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doJournalOrMigrate h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doResidual h _ _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]), fun _ _ => rfl,
      ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | skipResidual h hm =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hfalse => (by rw [hm] at hfalse; cases hfalse),
      ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doOpenEvents h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf, fun _ => rfl,
      ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doReconcileClaims h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doReconcileIndex h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => h8 (by simp [h, OpenStage.rank]), fun _ => rfl, ?_⟩
    intro hr; simp [OpenStage.rank] at hr
  | doBoundaryLeases h d =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => h8 (by simp [h, OpenStage.rank]),
      fun _ => h9 (by simp [h, OpenStage.rank]),
      fun _ => ⟨rfl, by dsimp only; unfold extendStartupLease; split <;> omega⟩⟩
  | finishOpen h =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => h8 (by simp [h, OpenStage.rank]),
      fun _ => h9 (by simp [h, OpenStage.rank]),
      fun _ => h10 (by simp [h, OpenStage.rank])⟩

/-- Strict stage-order and lease-freshness theorem for `project.open()`:
Over ANY `StepTrace (OpenStep isMaintenance ttl)` from `initialOpenState t0 exp0`
that reaches `.s11_ready`, EVERY applicable stage executed in strict sequential
order (each step strictly increments `OpenStage.rank` by 1 — no permutation or
skip is possible) AND at `.s11_ready`, active leases hold `s.now + ttl ≤ s.leaseExp`
so `liveAt s.now s.leaseExp = true` (when `ttl > 0`), even if `reconcileIndex`
took longer than `ttl`! -/
theorem project_open_strict_stage_order_and_ready_leases (isMaintenance : Bool)
    (t0 exp0 ttl : Nat) (httl : ttl > 0) {s : OpenState}
    (htr : StepTrace (OpenStep isMaintenance ttl) (initialOpenState t0 exp0) s)
    (hready : s.stage = .s11_ready) :
    s.controlDirDone = true ∧
    (isMaintenance = false → s.bindingPolicyDone = true) ∧
    s.recoverImportDone = true ∧
    s.initStorageDone = true ∧
    s.journalOrMigrateDone = true ∧
    (isMaintenance = false → s.residualDone = true) ∧
    s.eventsDone = true ∧
    s.claimsSettled = true ∧
    s.indexReconciled = true ∧
    s.boundaryRefreshed = true ∧
    liveAt s.now s.leaseExp = true := by
  have hinv0 : OpenStageInv isMaintenance ttl (initialOpenState t0 exp0) := by
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intro hr <;> simp [initialOpenState, OpenStage.rank] at hr
  have hinv := htr.preserve (fun _ _ hi hs => openStep_preserves_inv isMaintenance ttl hi hs) hinv0
  rcases hinv with ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10⟩
  have h10' := h10 (by simp [hready, OpenStage.rank])
  refine ⟨h1 (by simp [hready, OpenStage.rank]),
    h2 (by simp [hready, OpenStage.rank]),
    h3 (by simp [hready, OpenStage.rank]),
    h4 (by simp [hready, OpenStage.rank]),
    h5 (by simp [hready, OpenStage.rank]),
    h6 (by simp [hready, OpenStage.rank]),
    h7 (by simp [hready, OpenStage.rank]),
    h8 (by simp [hready, OpenStage.rank]),
    h9 (by simp [hready, OpenStage.rank]),
    h10'.1, ?_⟩
  have hle : s.now + ttl ≤ s.leaseExp := h10'.2
  unfold liveAt
  simp; omega

/-- Every single `OpenStep` strictly advances `OpenStage.rank` by 1 (proving
stage order cannot be reordered or skipped). -/
theorem openStep_strict_rank_order (isMaintenance : Bool) (ttl : Nat) {s s' : OpenState}
    (hs : OpenStep isMaintenance ttl s s') :
    s'.stage.rank = s.stage.rank + 1 := by
  cases hs <;> simp_all [OpenStage.rank]

/-! ## 4. Multi-project `ServerLoadStep` trajectory, fault isolation & background reopen -/

/-- Server-wide multi-project startup and background reopen state
(`Server.load` in `internal/server/server.go:325-350` and `reopenProject` in
`internal/server/project_reopen.go:55-115`). -/
structure MultiProjectState where
  br            : String → BR
  leaseExp      : String → Nat
  now           : Nat
  serving       : Bool
  closing       : Bool
  offlineFailed : Bool

def initialMultiProjectState (t0 : Nat) (exp0 : String → Nat) : MultiProjectState :=
  { br := fun _ => ⟨0, false, false, false, false, false, false⟩
    leaseExp := exp0
    now := t0
    serving := false
    closing := false
    offlineFailed := false }

def updateFn [DecidableEq α] (f : α → β) (k : α) (v : β) : α → β :=
  fun x => if x = k then v else f x

/-- Multi-project server load and background reopen transition relation gated
by `BoardRecovery` (`openSucceed`, `openFail`, `reopenPublish`) and explicit
publication-boundary lease refresh. -/
inductive ServerLoadStep (ttl : Nat) : MultiProjectState → MultiProjectState → Prop where
  /-- One project opens cleanly during `Server.load` (`BoardRecovery.openSucceed`),
  refreshing its leases at completion time `now + d`. -/
  | loadOpenSucceed {s : MultiProjectState} (id : String) (d : Nat)
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id)) ⟨"openSucceed", []⟩ =
        some (enc { s.br id with phase := 2, leases := true, idxValid := true })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := 2, leases := true, idxValid := true }
          leaseExp := updateFn s.leaseExp id (extendStartupLease (s.now + d) ttl (s.leaseExp id))
          now := s.now + d }
  /-- One project fails to open during `Server.load` (`BoardRecovery.openFail`):
  if `offlineTarget = true`, server aborts (`offlineFailed = true`, `phase = 1`);
  if `offlineTarget = false`, project stays in `unopened` (`phase = 0`) and
  does not block healthy projects. -/
  | loadOpenFail {s : MultiProjectState} (id : String) (offlineTarget : Bool) (d : Nat)
      (hnot : s.serving = false) (hnof : s.offlineFailed = false)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id))
        ⟨"openFail", [boolV offlineTarget]⟩ =
        some (enc { s.br id with phase := if offlineTarget then 1 else 0 })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id { s.br id with phase := if offlineTarget then 1 else 0 }
          now := s.now + d
          offlineFailed := offlineTarget }
  /-- Publication boundary at the end of `Server.load`: refreshes active leases
  of EVERY opened (`phase = 2`) project at the server-ready clock `s.now`
  before exposing HTTP requests (`serving := true`). -/
  | finishServerLoad {s : MultiProjectState}
      (hnot : s.serving = false) (hnof : s.offlineFailed = false) :
      ServerLoadStep ttl s
        { s with
          leaseExp := fun id =>
            if (s.br id).phase == 2 then extendStartupLease s.now ttl (s.leaseExp id)
            else s.leaseExp id
          serving := true }
  /-- Background `reopenProject` failed retry attempt with backoff delay `d`:
  failing project stays `unopened` (`phase = 0`), healthy projects untouched. -/
  | reopenRetryFail {s : MultiProjectState} (id : String) (d : Nat)
      (hserv : s.serving = true) (hnc : s.closing = false)
      (hun : (s.br id).phase = 0) :
      ServerLoadStep ttl s { s with now := s.now + d }
  /-- Background `reopenProject` open succeeded and reaches publish check
  (`BoardRecovery.reopenPublish(s.closing)`): if `!closing`, publishes `id` to
  `ready` with fresh boundary leases; if `closing`, discards without publishing. -/
  | reopenRetryPublish {s : MultiProjectState} (id : String) (d : Nat)
      (hserv : s.serving = true)
      (hstep : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s.br id))
        ⟨"reopenPublish", [boolV s.closing]⟩ =
        some (enc { s.br id with
          phase := if s.closing then 0 else 2,
          leases := if s.closing then (s.br id).leases else true,
          idxValid := if s.closing then (s.br id).idxValid else true })) :
      ServerLoadStep ttl s
        { s with
          br := updateFn s.br id
            { s.br id with
              phase := if s.closing then 0 else 2,
              leases := if s.closing then (s.br id).leases else true,
              idxValid := if s.closing then (s.br id).idxValid else true }
          leaseExp := if s.closing then s.leaseExp
            else updateFn s.leaseExp id (extendStartupLease (s.now + d) ttl (s.leaseExp id))
          now := s.now + d }
  /-- Server enters graceful shutdown (`s.closing = true`). -/
  | beginClosing {s : MultiProjectState} :
      ServerLoadStep ttl s { s with closing := true }

/-- Multi-project fault isolation, publication-boundary lease freshness,
background reopen retry trajectory, closing discard, and offline fail-fast theorem:
1. Healthy project `ok` opens to `ready` (`phase = 2`, `servesRequests = true`),
   failing project `bad` (`bad ≠ ok`) enters `unopened` (`phase = 0`,
   `servesRequests = false`), and `finishServerLoad` brings the server to
   `serving = true` with `liveAt sReady.now (sReady.leaseExp ok) = true` EVEN IF
   `bad`'s open failure elapsed `dBad ≥ ttl`!
2. From `sReady`, after ANY finite number `k` of failed background reopen backoff
   retries (`reopenRetryFail`), `ok` stays `ready` throughout, and a final
   non-closing `reopenRetryPublish` transitions `bad` to `ready` (`servesRequests = true`)
   with `liveAt sDone.now (sDone.leaseExp bad) = true`!
3. If `beginClosing` fires before `bad` publishes, `reopenRetryPublish` discards
   `bad` (`phase = 0`, `servesRequests = false`)!
4. When `offlineTarget = true`, `loadOpenFail` sets `offlineFailed = true` and
   `phase = 1` (`openFailed`), preventing `finishServerLoad` from serving! -/
theorem multi_project_load_and_reopen_trajectory (t0 ttl dOk dBad dReopen : Nat)
    (httl : ttl > 0) (exp0 : String → Nat) (ok bad : String) (hne : bad ≠ ok)
    (retries : List Nat) :
    let s0 := initialMultiProjectState t0 exp0
    -- (1) Explicit Server.load trajectory isolating `bad` while `ok` reaches serving with fresh leases:
    (∃ sReady,
      StepTrace (ServerLoadStep ttl) s0 sReady ∧
      sReady.serving = true ∧
      (sReady.br ok).phase = 2 ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sReady.br ok))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV true) ∧
      liveAt sReady.now (sReady.leaseExp ok) = true ∧
      (sReady.br bad).phase = 0 ∧
      evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sReady.br bad))
        Machines.BoardRecovery.servesRequestsQuery = some (boolV false) ∧
      -- (2) Arbitrary failed backoff retries followed by successful non-closing reopen:
      (∃ sDone,
        StepTrace (ServerLoadStep ttl) sReady sDone ∧
        (sDone.br ok).phase = 2 ∧
        (sDone.br bad).phase = 2 ∧
        evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sDone.br bad))
          Machines.BoardRecovery.servesRequestsQuery = some (boolV true) ∧
        liveAt sDone.now (sDone.leaseExp bad) = true) ∧
      -- (3) Closing before reopen publish discards `bad` without exposing it:
      (∃ sClosed,
        StepTrace (ServerLoadStep ttl) sReady sClosed ∧
        sClosed.closing = true ∧
        (sClosed.br bad).phase = 0 ∧
        evalQuery Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sClosed.br bad))
          Machines.BoardRecovery.servesRequestsQuery = some (boolV false))) ∧
    -- (4) Offline target failure sets offlineFailed = true and blocks finishServerLoad:
    (∃ sOff,
      ServerLoadStep ttl s0 sOff ∧
      sOff.offlineFailed = true ∧
      (sOff.br bad).phase = 1 ∧
      ∀ sNext : MultiProjectState, ServerLoadStep ttl sOff sNext → sNext.serving = false) := by
  intro s0
  have hok0 : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s0.br ok)) ⟨"openSucceed", []⟩ =
      some (enc { s0.br ok with phase := 2, leases := true, idxValid := true }) := by
    rw [step_openSucceed]; rfl
  have hstep1 := ServerLoadStep.loadOpenSucceed (ttl := ttl) (s := s0) ok dOk rfl rfl hok0
  let s1 : MultiProjectState :=
    { s0 with
      br := updateFn s0.br ok { s0.br ok with phase := 2, leases := true, idxValid := true }
      leaseExp := updateFn s0.leaseExp ok (extendStartupLease (s0.now + dOk) ttl (s0.leaseExp ok))
      now := s0.now + dOk }
  have hbad1_eq : s1.br bad = ⟨0, false, false, false, false, false, false⟩ := by
    simp [s1, updateFn, hne, s0, initialMultiProjectState]
  have hbadFail : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s1.br bad))
      ⟨"openFail", [boolV false]⟩ = some (enc { s1.br bad with phase := 0 }) := by
    rw [hbad1_eq, step_openFail]; rfl
  have hstep2 := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s1) bad false dBad rfl rfl hbadFail
  let s2 : MultiProjectState :=
    { s1 with
      br := updateFn s1.br bad { s1.br bad with phase := 0 }
      now := s1.now + dBad
      offlineFailed := false }
  have hstep3 := ServerLoadStep.finishServerLoad (ttl := ttl) (s := s2) rfl rfl
  let sReady : MultiProjectState :=
    { s2 with
      leaseExp := fun id =>
        if (s2.br id).phase == 2 then extendStartupLease s2.now ttl (s2.leaseExp id)
        else s2.leaseExp id
      serving := true }
  have htrReady : StepTrace (ServerLoadStep ttl) s0 sReady :=
    StepTrace.cons hstep1 (StepTrace.cons hstep2 (StepTrace.single hstep3))
  have hokPhase : (sReady.br ok).phase = 2 := by
    have hne' : ok ≠ bad := hne.symm
    simp [sReady, s2, s1, updateFn, hne']
  have hbadPhase : (sReady.br bad).phase = 0 := by
    simp [sReady, s2, updateFn]
  have hokLive : liveAt sReady.now (sReady.leaseExp ok) = true := by
    have hok2 : (s2.br ok).phase = 2 := by
      have hne' : ok ≠ bad := hne.symm
      simp [s2, s1, updateFn, hne']
    simpa [sReady, hok2] using liveAt_extendStartupLease s2.now ttl (s2.leaseExp ok) s2.now (by omega)
  -- Helper: run any list of failed reopen backoff retries while keeping br/serving/closing unchanged.
  have runRetries : ∀ (ds : List Nat) (s : MultiProjectState),
      s.serving = true → s.closing = false → (s.br bad).phase = 0 →
      ∃ s', StepTrace (ServerLoadStep ttl) s s' ∧
        s'.br = s.br ∧ s'.serving = true ∧ s'.closing = false := by
    intro ds
    induction ds with
    | nil =>
      intro s hs hc hb
      exact ⟨s, StepTrace.nil s, rfl, hs, hc⟩
    | cons d rest ih =>
      intro s hs hc hb
      have hrf := ServerLoadStep.reopenRetryFail (ttl := ttl) (s := s) bad d hs hc hb
      obtain ⟨s', htr', hbr', hs', hc'⟩ := ih { s with now := s.now + d } hs hc hb
      exact ⟨s', StepTrace.cons hrf htr', hbr', hs', hc'⟩
  refine ⟨?_, ?_⟩
  · refine ⟨sReady, htrReady, rfl, hokPhase, ?_, hokLive, hbadPhase, ?_, ?_, ?_⟩
    · rw [query_servesRequests p0 _ (by omega)]; simp [hokPhase]
    · rw [query_servesRequests p0 _ (by omega)]; simp [hbadPhase]
    · -- (2) retries then reopenRetryPublish(closing = false)
      obtain ⟨sMid, htrMid, hbrMid, hservMid, hncMid⟩ := runRetries retries sReady rfl rfl hbadPhase
      have hbadMid : (sMid.br bad).phase = 0 := by rw [hbrMid]; exact hbadPhase
      have hpub : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sMid.br bad))
          ⟨"reopenPublish", [boolV sMid.closing]⟩ =
          some (enc { sMid.br bad with
            phase := if sMid.closing then 0 else 2,
            leases := if sMid.closing then (sMid.br bad).leases else true,
            idxValid := if sMid.closing then (sMid.br bad).idxValid else true }) := by
        have h := step_reopenPublish p0 (sMid.br bad) sMid.closing
        simpa [hbadMid, hncMid] using h
      have hstepPub := ServerLoadStep.reopenRetryPublish (ttl := ttl) (s := sMid) bad dReopen hservMid hpub
      let sDone : MultiProjectState :=
        { sMid with
          br := updateFn sMid.br bad
            { sMid.br bad with
              phase := if sMid.closing then 0 else 2,
              leases := if sMid.closing then (sMid.br bad).leases else true,
              idxValid := if sMid.closing then (sMid.br bad).idxValid else true }
          leaseExp := if sMid.closing then sMid.leaseExp
            else updateFn sMid.leaseExp bad (extendStartupLease (sMid.now + dReopen) ttl (sMid.leaseExp bad))
          now := sMid.now + dReopen }
      have hokDone : (sDone.br ok).phase = 2 := by
        have hne' : ok ≠ bad := hne.symm
        simp [sDone, updateFn, hne', hbrMid, hokPhase]
      have hbadDone : (sDone.br bad).phase = 2 := by
        simp [sDone, updateFn, hncMid]
      refine ⟨sDone, StepTrace.trans htrMid (StepTrace.single hstepPub), hokDone, hbadDone, ?_, ?_⟩
      · rw [query_servesRequests p0 _ (by omega)]; simp [hbadDone]
      · simp only [sDone, hncMid, Bool.false_eq_true, ↓reduceIte, updateFn]
        exact liveAt_extendStartupLease (sMid.now + dReopen) ttl (sMid.leaseExp bad) (sMid.now + dReopen) (by omega)
    · -- (3) beginClosing then reopenRetryPublish(closing = true) discards bad
      have hstepClose := ServerLoadStep.beginClosing (ttl := ttl) (s := sReady)
      let sC1 : MultiProjectState := { sReady with closing := true }
      have hpubC : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (sC1.br bad))
          ⟨"reopenPublish", [boolV sC1.closing]⟩ =
          some (enc { sC1.br bad with
            phase := if sC1.closing then 0 else 2,
            leases := if sC1.closing then (sC1.br bad).leases else true,
            idxValid := if sC1.closing then (sC1.br bad).idxValid else true }) := by
        have hbr0 : { sC1.br bad with
            phase := if sC1.closing then 0 else 2,
            leases := if sC1.closing then (sC1.br bad).leases else true,
            idxValid := if sC1.closing then (sC1.br bad).idxValid else true } = sC1.br bad := by
          cases h : sC1.br bad
          have hp : (sC1.br bad).phase = 0 := by simpa [sC1] using hbadPhase
          rw [h] at hp
          simp only at hp
          simp [sC1, hp]
        rw [hbr0]
        have h := step_reopenPublish p0 (sC1.br bad) sC1.closing
        simpa [sC1, hbadPhase] using h
      have hstepDisc := ServerLoadStep.reopenRetryPublish (ttl := ttl) (s := sC1) bad dReopen rfl hpubC
      let sClosed : MultiProjectState :=
        { sC1 with
          br := updateFn sC1.br bad
            { sC1.br bad with
              phase := if sC1.closing then 0 else 2,
              leases := if sC1.closing then (sC1.br bad).leases else true,
              idxValid := if sC1.closing then (sC1.br bad).idxValid else true }
          leaseExp := if sC1.closing then sC1.leaseExp
            else updateFn sC1.leaseExp bad (extendStartupLease (sC1.now + dReopen) ttl (sC1.leaseExp bad))
          now := sC1.now + dReopen }
      have hbadDisc : (sClosed.br bad).phase = 0 := by simp [sClosed, sC1, updateFn]
      refine ⟨sClosed, StepTrace.cons hstepClose (StepTrace.single hstepDisc),
        rfl, hbadDisc, ?_⟩
      rw [query_servesRequests p0 _ (by omega)]; simp [hbadDisc]
  · -- (4) Offline target failure sets offlineFailed = true and phase = 1
    have hbadOff : step Machines.BoardRecovery.boardRecoveryMachine p0 (enc (s0.br bad))
        ⟨"openFail", [boolV true]⟩ = some (enc { s0.br bad with phase := 1 }) := by
      rw [step_openFail]; rfl
    have hstepOff := ServerLoadStep.loadOpenFail (ttl := ttl) (s := s0) bad true dBad rfl rfl hbadOff
    refine ⟨_, hstepOff, rfl, by simp [updateFn], ?_⟩
    intro sNext hsNext
    cases hsNext <;> simp_all [s0, initialMultiProjectState]

/-! ## 5. `pauseImportLeases` skip protection -/

/-- One persisted lease record with its kernel-active flag and expiry timestamp
(abstracted as a `Nat` server tick). -/
structure PersistedLease where
  startupActive : Bool
  expiresAt : Nat
  deriving DecidableEq

/-- `pauseImportLeases` modeled directly over `ImportLeasePause`
(`projectPauseGate` + `leaseExtendGate`): writes a lease with `+held` ONLY when
both the project gate and the per-lease gate return `allow` (1). -/
def applyImportPause (importBroken crashed importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool)
    (lockedAt held : Nat) (leases : List PersistedLease) : List PersistedLease :=
  let projDec := runProjectPauseGate importBroken crashed (decide (held > 0))
    importPending pendingErr serviceGroupPending serviceGroupErr
  if projDec != 1 then leases
  else leases.map fun l =>
    let leaseDec := runLeaseExtendGate l.startupActive (decide (l.expiresAt > lockedAt))
    if leaseDec == 1 then { l with expiresAt := l.expiresAt + held } else l

/-- `pauseImportLeases` skip-protection theorem:
1. If `import-pending.json` exists (or is unreadable), `serviceGroup` has a
   `prepared` transaction (or is unreadable), `importBroken`, `crashed`, or
   `held == 0`, EVERY lease record is completely untouched (`applyImportPause = leases`).
2. Even when the project gate allows pausing, any lease that was inactive or
   already expired at or before `lockedAt` (`l.expiresAt ≤ lockedAt`) is NEVER
   extended, while active unexpired leases shift forward by exactly `+held`. -/
theorem pause_import_leases_protection (importBroken crashed importPending pendingErr
    serviceGroupPending serviceGroupErr : Bool) (lockedAt held : Nat)
    (leases : List PersistedLease) :
    ((importBroken = true ∨ crashed = true ∨ held = 0 ∨ importPending = true ∨
      pendingErr = true ∨ serviceGroupPending = true ∨ serviceGroupErr = true) →
      applyImportPause importBroken crashed importPending pendingErr
        serviceGroupPending serviceGroupErr lockedAt held leases = leases) ∧
    (importBroken = false → crashed = false → held > 0 →
      importPending = false → pendingErr = false →
      serviceGroupPending = false → serviceGroupErr = false →
      applyImportPause importBroken crashed importPending pendingErr
        serviceGroupPending serviceGroupErr lockedAt held leases =
      leases.map fun l =>
        if l.startupActive && decide (l.expiresAt > lockedAt) then
          { l with expiresAt := l.expiresAt + held }
        else l) := by
  refine ⟨?_, ?_⟩
  · intro hblk
    have hblk' : importBroken = true ∨ crashed = true ∨ decide (held > 0) = false ∨
        importPending = true ∨ pendingErr = true ∨
        serviceGroupPending = true ∨ serviceGroupErr = true := by
      rcases hblk with h | h | h | h | h | h | h
      · exact Or.inl h
      · exact Or.inr (Or.inl h)
      · exact Or.inr (Or.inr (Or.inl (by simp [h])))
      · exact Or.inr (Or.inr (Or.inr (Or.inl h)))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h))))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inl h)))))
      · exact Or.inr (Or.inr (Or.inr (Or.inr (Or.inr (Or.inr h)))))
    have hskip := projectPauseGate_skips_on_any_blocker importBroken crashed (decide (held > 0))
      importPending pendingErr serviceGroupPending serviceGroupErr hblk'
    simp [applyImportPause, hskip]
  · intro hb hc hpos hp hpe hsp hspe
    have hgt : decide (held > 0) = true := decide_eq_true hpos
    have hallow : runProjectPauseGate false false true false false false false = 1 := rfl
    simp only [applyImportPause, hb, hc, hgt, hp, hpe, hsp, hspe, hallow, bne_self_eq_false,
      Bool.false_eq_true, ↓reduceIte]
    apply List.map_congr_left
    intro l _
    rw [leaseExtendGate_spec]
    cases l.startupActive <;> cases decide (l.expiresAt > lockedAt) <;> rfl

/-! ## 6. Negative controls -/

/-- Negative control for publication-boundary lease refresh: WITHOUT the
publication-boundary refresh after `reconcileIndex` / multi-project loading, if
elapsed startup work `delta ≥ ttl`, a previously lapsed claim (`exp0 ≤ t0`)
whose expiry was only refreshed at `t0` (`t0 + ttl`) is ALREADY lapsed again
(`liveAt (t0 + delta) (t0 + ttl) = false`) at readiness, allowing immediate
competing `takeover`! With the boundary refresh at `t0 + delta`, `liveAt` is
`true` and `takeover` is refused. -/
theorem neg_ctrl_slow_index_or_load_lapses_without_boundary_refresh (p : Params)
    (hp : 2 ≤ p "maxGen") (t0 exp0 delta ttl : Nat)
    (hlapsed : exp0 ≤ t0) (httl : ttl > 0) (hslow : delta ≥ ttl) :
    let expWithoutBoundary := extendStartupLease t0 ttl exp0
    let expWithBoundary := extendStartupLease (t0 + delta) ttl expWithoutBoundary
    let clNoBoundary : ServerClaim.Cl := ⟨true, 2, 1, liveAt (t0 + delta) expWithoutBoundary⟩
    let clWithBoundary : ServerClaim.Cl := ⟨true, 2, 1, liveAt (t0 + delta) expWithBoundary⟩
    liveAt (t0 + delta) expWithoutBoundary = false ∧
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clNoBoundary)
      ⟨"takeover", [natV 1, boolV true, boolV false, natV 0, natV 0]⟩ =
      some (ServerClaim.enc ⟨true, 2, 2, true⟩) ∧
    liveAt (t0 + delta) expWithBoundary = true ∧
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clWithBoundary)
      ⟨"takeover", [natV 1, boolV true, boolV false, natV 0, natV 0]⟩ = none := by
  have hnb : liveAt (t0 + delta) (extendStartupLease t0 ttl exp0) = false := by
    unfold liveAt extendStartupLease
    split <;> simp <;> omega
  have hwb : liveAt (t0 + delta) (extendStartupLease (t0 + delta) ttl (extendStartupLease t0 ttl exp0)) = true :=
    liveAt_extendStartupLease (t0 + delta) ttl _ (t0 + delta) (by omega)
  refine ⟨hnb, ?_, hwb, ?_⟩
  · rw [ServerClaim.step_takeover]
    have h1 : 1 ≤ p "maxGen" := by omega
    have h0 : 0 ≤ p "maxGen" := by omega
    simp [ServerClaim.Valid, hnb, h1, h0, hp]
  · rw [ServerClaim.step_takeover]
    have hv : ServerClaim.Valid ⟨true, 2, 1, liveAt (t0 + delta) (extendStartupLease (t0 + delta) ttl (extendStartupLease t0 ttl exp0))⟩ :=
      ⟨rfl, hwb⟩
    simp [hv]

/-- Dropping the `serviceGroupPending` guard in `pauseImportLeases` overwrites
a staged lease file during an unfinished board transaction, whereas the real
kernel skips with zero writes. -/
def brokenApplyImportPauseNoServiceGroupCheck (lockedAt held : Nat)
    (leases : List PersistedLease) : List PersistedLease :=
  applyImportPause false false false false false false lockedAt held leases

theorem neg_ctrl_dropping_service_group_guard_overwrites_lease :
    let l : PersistedLease := ⟨true, 100⟩
    brokenApplyImportPauseNoServiceGroupCheck 50 30 [l] = [⟨true, 130⟩] ∧
    applyImportPause false false false false true false 50 30 [l] = [l] := by
  decide

def audited : List Lean.Name := [
  ``prepared_vs_unpartitioned_settlement_split,
  ``two_tier_settlement_preconditions,
  ``liveAt_extendStartupLease,
  ``publication_boundary_startup_leases_prevent_takeover,
  ``project_open_strict_stage_order_and_ready_leases,
  ``openStep_strict_rank_order,
  ``multi_project_load_and_reopen_trajectory,
  ``pause_import_leases_protection,
  ``neg_ctrl_slow_index_or_load_lapses_without_boundary_refresh,
  ``neg_ctrl_dropping_service_group_guard_overwrites_lease
]

end KanderFormal.Proofs.StartupLeaseRecovery

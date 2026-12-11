import KanderFormal.Proofs.FormMigration
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.ServerIntegration
import KanderFormal.Proofs.ServerIntegrationFlow

/-! Explicit server-clock lease projection (`liveAt`, `extendStartupLease`),
publication-boundary three-kernel startup lease safety, and the strictly
ordered 12-stage `project.open()` transition model (`OpenStage`, `OpenStep`)
used by `Proofs.StartupLeaseRecovery`. -/
namespace KanderFormal.Proofs.StartupLeaseOpen

open KanderFormal
open KanderFormal.Proofs.FormMigration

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
`deltaOthers` ticks (reaching boundary refresh start `tPub = t0 + deltaIdx + deltaOthers`,
even when `deltaIdx + deltaOthers ≥ ttl`). Because the publication barrier runs
`refreshStartupLeases()` at `tPub` and gates readiness on `tReady < tPub + ttl`,
for EVERY request arriving at `tReq < tPub + ttl`, `liveAt tReq exp' = true` and
all three kernels unconditionally REFUSE competing takeover/claim. -/
theorem publication_boundary_startup_leases_prevent_takeover (p : Params)
    (t0 deltaIdx deltaOthers ttl tReq : Nat)
    (_httl : ttl > 0)
    (hreq : tReq < t0 + deltaIdx + deltaOthers + ttl)
    (expTask expGroup expInt : Nat)
    (cl : ServerClaim.Cl) (hclActive : cl.st = 2)
    (clPend : ServerClaim.Cl) (hpend : clPend.st = 1 ∧ clPend.held = true)
    (gl : ServerGroupLease.Gl) (hglActive : gl.st = 1)
    (it : ServerIntegration.It) (hitActive : it.st = 1) :
    let tPub := t0 + deltaIdx + deltaOthers
    let expTask' := extendStartupLease tPub ttl (extendStartupLease t0 ttl expTask)
    let expGroup' := extendStartupLease tPub ttl (extendStartupLease t0 ttl expGroup)
    let expInt' := extendStartupLease tPub ttl (extendStartupLease t0 ttl expInt)
    let clAtReq : ServerClaim.Cl := { cl with live := liveAt tReq expTask' }
    let glAtReq : ServerGroupLease.Gl := { gl with live := liveAt tReq expGroup' }
    let itAtReq : ServerIntegration.It := { it with live := liveAt tReq expInt' }
    step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clPend)
      ⟨"reconcile", [boolV true]⟩ = some (ServerClaim.enc ⟨true, 2, clPend.gen, true⟩) ∧
    (liveAt tReq expTask' = true ∧
     step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc cl) ⟨"startup", []⟩ =
       some (ServerClaim.enc clAtReq) ∧
     ∀ expected g tg fresh,
       step Machines.ServerClaim.serverClaimMachine p (ServerClaim.enc clAtReq)
         ⟨"takeover", [natV expected, boolV fresh, boolV false, natV g, natV tg]⟩ = none) ∧
    (liveAt tReq expGroup' = true ∧
     step Machines.ServerGroupLease.serverGroupLeaseMachine p (ServerGroupLease.enc gl) ⟨"startup", []⟩ =
       some (ServerGroupLease.enc glAtReq) ∧
     ∀ hdr g tg sc ex ro de,
       step Machines.ServerGroupLease.serverGroupLeaseMachine p (ServerGroupLease.enc glAtReq)
         ⟨"claim", [boolV hdr, natV g, natV tg, boolV false, boolV sc, natV ex, boolV ro, boolV de]⟩ = none) ∧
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

/-! ## Strictly ordered `project.open()` stage transition trajectory -/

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

structure OpenState where
  stage                : OpenStage
  controlDirDone       : Bool
  bindingPolicyDone    : Bool
  recoverImportDone    : Bool
  initStorageDone      : Bool
  journalOrMigrateDone : Bool
  residualDone         : Bool
  eventsDone           : Bool
  claimsSettled        : Bool
  indexReconciled      : Bool
  boundaryRefreshed    : Bool
  now                  : Nat
  leaseExp             : Nat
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

/-- Single-stage transition relation for `project.open()`: each stage fires
ONLY from its immediate predecessor, clock advances monotonically by `d : Nat`
at every I/O stage, `doBoundaryLeases` computes `deadline = s.now + ttl` BEFORE
refresh I/O `dRefresh`, and `finishOpen` requires `liveAt s.now s.leaseExp = true`
(matching `startupLeaseLive(s.now())`). -/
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
          leaseExp := extendStartupLease s.now ttl s.leaseExp }
  | doReconcileIndex {s : OpenState} (h : s.stage = .s8_reconcileClaims) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s9_reconcileIndex, indexReconciled := true, now := s.now + d }
  | doBoundaryLeases {s : OpenState} (h : s.stage = .s9_reconcileIndex) (dRefresh : Nat) :
      OpenStep isMaintenance ttl s
        { s with
          stage := .s10_boundaryLeases,
          boundaryRefreshed := true,
          now := s.now + dRefresh,
          leaseExp := extendStartupLease s.now ttl s.leaseExp }
  | finishOpen {s : OpenState} (h : s.stage = .s10_boundaryLeases)
      (hlive : liveAt s.now s.leaseExp = true) :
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

def OpenStageInv (isMaintenance : Bool) (s : OpenState) : Prop :=
  (s.stage.rank ≥ 1 → s.controlDirDone = true) ∧
  (s.stage.rank ≥ 2 → isMaintenance = false → s.bindingPolicyDone = true) ∧
  (s.stage.rank ≥ 3 → s.recoverImportDone = true) ∧
  (s.stage.rank ≥ 4 → s.initStorageDone = true) ∧
  (s.stage.rank ≥ 5 → s.journalOrMigrateDone = true) ∧
  (s.stage.rank ≥ 6 → isMaintenance = false → s.residualDone = true) ∧
  (s.stage.rank ≥ 7 → s.eventsDone = true) ∧
  (s.stage.rank ≥ 8 → s.claimsSettled = true) ∧
  (s.stage.rank ≥ 9 → s.indexReconciled = true) ∧
  (s.stage.rank ≥ 10 → s.boundaryRefreshed = true) ∧
  (s.stage.rank ≥ 11 → liveAt s.now s.leaseExp = true)

private theorem openStep_preserves_inv (isMaintenance : Bool) (ttl : Nat) {s s' : OpenState}
    (hi : OpenStageInv isMaintenance s) (hs : OpenStep isMaintenance ttl s s') :
    OpenStageInv isMaintenance s' := by
  rcases hi with ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11⟩
  cases hs with
  | doControlDir h _ =>
    refine ⟨fun _ => rfl, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doBindingPolicy h _ _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]), fun _ _ => rfl, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intro hr <;> simp [OpenStage.rank] at hr
  | skipBindingPolicy h hm =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => (by rw [hm] at hf; cases hf),
      ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doRecoverImport h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf, fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doInitStorage h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doJournalOrMigrate h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doResidual h _ _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]), fun _ _ => rfl,
      ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | skipResidual h hm =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => (by rw [hm] at hf; cases hf),
      ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doOpenEvents h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf, fun _ => rfl,
      ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doReconcileClaims h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doReconcileIndex h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => h8 (by simp [h, OpenStage.rank]), fun _ => rfl, ?_, ?_⟩ <;>
      intro hr <;> simp [OpenStage.rank] at hr
  | doBoundaryLeases h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => h8 (by simp [h, OpenStage.rank]),
      fun _ => h9 (by simp [h, OpenStage.rank]), fun _ => rfl, ?_⟩
    intro hr; simp [OpenStage.rank] at hr
  | finishOpen h hlive =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ => h4 (by simp [h, OpenStage.rank]),
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ hf => h6 (by simp [h, OpenStage.rank]) hf,
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => h8 (by simp [h, OpenStage.rank]),
      fun _ => h9 (by simp [h, OpenStage.rank]),
      fun _ => h10 (by simp [h, OpenStage.rank]),
      fun _ => hlive⟩

theorem project_open_strict_stage_order_and_ready_leases (isMaintenance : Bool)
    (t0 exp0 ttl : Nat) {s : OpenState}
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
  have hinv0 : OpenStageInv isMaintenance (initialOpenState t0 exp0) := by
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intro hr <;> simp [initialOpenState, OpenStage.rank] at hr
  have hinv := htr.preserve (fun _ _ hi hs => openStep_preserves_inv isMaintenance ttl hi hs) hinv0
  rcases hinv with ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11⟩
  exact ⟨h1 (by simp [hready, OpenStage.rank]),
    h2 (by simp [hready, OpenStage.rank]),
    h3 (by simp [hready, OpenStage.rank]),
    h4 (by simp [hready, OpenStage.rank]),
    h5 (by simp [hready, OpenStage.rank]),
    h6 (by simp [hready, OpenStage.rank]),
    h7 (by simp [hready, OpenStage.rank]),
    h8 (by simp [hready, OpenStage.rank]),
    h9 (by simp [hready, OpenStage.rank]),
    h10 (by simp [hready, OpenStage.rank]),
    h11 (by simp [hready, OpenStage.rank])⟩

theorem openStep_strict_rank_order (isMaintenance : Bool) (ttl : Nat) {s s' : OpenState}
    (hs : OpenStep isMaintenance ttl s s') :
    s'.stage.rank = s.stage.rank + 1 := by
  cases hs <;> simp_all [OpenStage.rank]

end KanderFormal.Proofs.StartupLeaseOpen

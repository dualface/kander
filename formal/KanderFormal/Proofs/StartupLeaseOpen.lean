import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.ServerIntegration
import KanderFormal.Proofs.ServerIntegrationFlow

namespace KanderFormal.Proofs.StartupLeaseOpen

open KanderFormal

inductive StepTrace {α : Type} (R : α → α → Prop) : α → α → Prop where
  | nil (a) : StepTrace R a a
  | cons {a b c} : R a b → StepTrace R b c → StepTrace R a c

theorem StepTrace.preserve {α : Type} {R : α → α → Prop} {P : α → Prop}
    {a b : α} (tr : StepTrace R a b) (hstep : ∀ x y, P x → R x y → P y) (ha : P a) : P b := by
  induction tr with
  | nil _ => exact ha
  | cons h _ ih => exact ih (hstep _ _ ha h)

theorem StepTrace.single {α : Type} {R : α → α → Prop} {a b : α} (h : R a b) : StepTrace R a b :=
  .cons h (.nil b)

theorem StepTrace.trans {α : Type} {R : α → α → Prop} {a b c : α}
    (h1 : StepTrace R a b) (h2 : StepTrace R b c) : StepTrace R a c := by
  induction h1 with
  | nil _ => exact h2
  | cons h _ ih => exact .cons h (ih h2)

def liveAt (now expiresAt : Nat) : Bool :=
  decide (now < expiresAt)

def extendStartupLease (now ttl expiresAt : Nat) : Nat :=
  if expiresAt < now + ttl then now + ttl else expiresAt

theorem liveAt_extendStartupLease (now ttl expiresAt reqNow : Nat)
    (hwin : reqNow < now + ttl) :
    liveAt reqNow (extendStartupLease now ttl expiresAt) = true := by
  unfold liveAt extendStartupLease
  split <;> simp <;> omega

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

inductive OpenStage where
  | s0_init
  | s1_controlDir
  | s2_bindingPolicy
  | s3_initStorage
  | s4_residualActivation
  | s5_openEvents
  | s6_reconcileClaims
  | s7_boundaryLeases
  | s8_ready
  deriving DecidableEq

structure OpenState where
  stage             : OpenStage
  controlDirDone    : Bool
  bindingPolicyDone : Bool
  initStorageDone   : Bool
  residualDone      : Bool
  eventsDone        : Bool
  claimsSettled     : Bool
  boundaryRefreshed : Bool
  now               : Nat
  leaseExp          : Nat
  deriving DecidableEq

def initialOpenState (t0 exp0 : Nat) : OpenState :=
  { stage := .s0_init
    controlDirDone := false
    bindingPolicyDone := false
    initStorageDone := false
    residualDone := false
    eventsDone := false
    claimsSettled := false
    boundaryRefreshed := false
    now := t0
    leaseExp := exp0 }

inductive OpenStep (isMaintenance : Bool) (ttl : Nat) : OpenState → OpenState → Prop where
  | doControlDir {s : OpenState} (h : s.stage = .s0_init) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s1_controlDir, controlDirDone := true, now := s.now + d }
  | doBindingPolicy {s : OpenState} (h : s.stage = .s1_controlDir) (hm : isMaintenance = false) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s2_bindingPolicy, bindingPolicyDone := true, now := s.now + d }
  | skipBindingPolicy {s : OpenState} (h : s.stage = .s1_controlDir) (hm : isMaintenance = true) :
      OpenStep isMaintenance ttl s { s with stage := .s2_bindingPolicy }
  | doInitStorage {s : OpenState} (h : s.stage = .s2_bindingPolicy) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s3_initStorage, initStorageDone := true, now := s.now + d }
  | doResidual {s : OpenState} (h : s.stage = .s3_initStorage) (hm : isMaintenance = false) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s4_residualActivation, residualDone := true, now := s.now + d }
  | skipResidual {s : OpenState} (h : s.stage = .s3_initStorage) (hm : isMaintenance = true) :
      OpenStep isMaintenance ttl s { s with stage := .s4_residualActivation }
  | doOpenEvents {s : OpenState} (h : s.stage = .s4_residualActivation) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with stage := .s5_openEvents, eventsDone := true, now := s.now + d }
  | doReconcileClaims {s : OpenState} (h : s.stage = .s5_openEvents) (d : Nat) :
      OpenStep isMaintenance ttl s
        { s with
          stage := .s6_reconcileClaims,
          claimsSettled := true,
          now := s.now + d,
          leaseExp := extendStartupLease s.now ttl s.leaseExp }
  | doBoundaryLeases {s : OpenState} (h : s.stage = .s6_reconcileClaims) (dRefresh : Nat) :
      OpenStep isMaintenance ttl s
        { s with
          stage := .s7_boundaryLeases,
          boundaryRefreshed := true,
          now := s.now + dRefresh,
          leaseExp := extendStartupLease s.now ttl s.leaseExp }
  | finishOpen {s : OpenState} (h : s.stage = .s7_boundaryLeases)
      (hlive : liveAt s.now s.leaseExp = true) :
      OpenStep isMaintenance ttl s { s with stage := .s8_ready }

def OpenStage.rank : OpenStage → Nat
  | .s0_init => 0
  | .s1_controlDir => 1
  | .s2_bindingPolicy => 2
  | .s3_initStorage => 3
  | .s4_residualActivation => 4
  | .s5_openEvents => 5
  | .s6_reconcileClaims => 6
  | .s7_boundaryLeases => 7
  | .s8_ready => 8

def OpenStageInv (isMaintenance : Bool) (s : OpenState) : Prop :=
  (s.stage.rank ≥ 1 → s.controlDirDone = true) ∧
  (s.stage.rank ≥ 2 → isMaintenance = false → s.bindingPolicyDone = true) ∧
  (s.stage.rank ≥ 3 → s.initStorageDone = true) ∧
  (s.stage.rank ≥ 4 → isMaintenance = false → s.residualDone = true) ∧
  (s.stage.rank ≥ 5 → s.eventsDone = true) ∧
  (s.stage.rank ≥ 6 → s.claimsSettled = true) ∧
  (s.stage.rank ≥ 7 → s.boundaryRefreshed = true) ∧
  (s.stage.rank ≥ 8 → liveAt s.now s.leaseExp = true)

private theorem openStep_preserves_inv (isMaintenance : Bool) (ttl : Nat) {s s' : OpenState}
    (hi : OpenStageInv isMaintenance s) (hs : OpenStep isMaintenance ttl s s') :
    OpenStageInv isMaintenance s' := by
  rcases hi with ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩
  cases hs with
  | doControlDir h _ =>
    refine ⟨fun _ => rfl, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doBindingPolicy h _ _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]), fun _ _ => rfl, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intro hr <;> simp [OpenStage.rank] at hr
  | skipBindingPolicy h hm =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => (by rw [hm] at hf; cases hf),
      ?_, ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doInitStorage h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf, fun _ => rfl,
      ?_, ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doResidual h _ _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]), fun _ _ => rfl,
      ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | skipResidual h hm =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ hf => (by rw [hm] at hf; cases hf),
      ?_, ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doOpenEvents h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ hf => h4 (by simp [h, OpenStage.rank]) hf, fun _ => rfl,
      ?_, ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doReconcileClaims h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ hf => h4 (by simp [h, OpenStage.rank]) hf,
      fun _ => h5 (by simp [h, OpenStage.rank]), fun _ => rfl,
      ?_, ?_⟩ <;> intro hr <;> simp [OpenStage.rank] at hr
  | doBoundaryLeases h _ =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ hf => h4 (by simp [h, OpenStage.rank]) hf,
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ => h6 (by simp [h, OpenStage.rank]), fun _ => rfl, ?_⟩
    intro hr; simp [OpenStage.rank] at hr
  | finishOpen h hlive =>
    refine ⟨fun _ => h1 (by simp [h, OpenStage.rank]),
      fun _ hf => h2 (by simp [h, OpenStage.rank]) hf,
      fun _ => h3 (by simp [h, OpenStage.rank]),
      fun _ hf => h4 (by simp [h, OpenStage.rank]) hf,
      fun _ => h5 (by simp [h, OpenStage.rank]),
      fun _ => h6 (by simp [h, OpenStage.rank]),
      fun _ => h7 (by simp [h, OpenStage.rank]),
      fun _ => hlive⟩

theorem project_open_strict_stage_order_and_ready_leases (isMaintenance : Bool)
    (t0 exp0 ttl : Nat) {s : OpenState}
    (htr : StepTrace (OpenStep isMaintenance ttl) (initialOpenState t0 exp0) s)
    (hready : s.stage = .s8_ready) :
    s.controlDirDone = true ∧
    (isMaintenance = false → s.bindingPolicyDone = true) ∧
    s.initStorageDone = true ∧
    (isMaintenance = false → s.residualDone = true) ∧
    s.eventsDone = true ∧
    s.claimsSettled = true ∧
    s.boundaryRefreshed = true ∧
    liveAt s.now s.leaseExp = true := by
  have hinv0 : OpenStageInv isMaintenance (initialOpenState t0 exp0) := by
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩ <;>
      intro hr <;> simp [initialOpenState, OpenStage.rank] at hr
  have hinv := htr.preserve (fun _ _ hi hs => openStep_preserves_inv isMaintenance ttl hi hs) hinv0
  rcases hinv with ⟨h1, h2, h3, h4, h5, h6, h7, h8⟩
  exact ⟨h1 (by simp [hready, OpenStage.rank]),
    h2 (by simp [hready, OpenStage.rank]),
    h3 (by simp [hready, OpenStage.rank]),
    h4 (by simp [hready, OpenStage.rank]),
    h5 (by simp [hready, OpenStage.rank]),
    h6 (by simp [hready, OpenStage.rank]),
    h7 (by simp [hready, OpenStage.rank]),
    h8 (by simp [hready, OpenStage.rank])⟩

theorem openStep_strict_rank_order (isMaintenance : Bool) (ttl : Nat) {s s' : OpenState}
    (hs : OpenStep isMaintenance ttl s s') :
    s'.stage.rank = s.stage.rank + 1 := by
  cases hs <;> simp_all [OpenStage.rank]

end KanderFormal.Proofs.StartupLeaseOpen

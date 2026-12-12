import KanderFormal.Proofs.UnifiedWorkflowProdClock
import KanderFormal.Proofs.UnifiedWorkflow

/-! Operational routes from real reachable prefixes. In addition to refusing
malformed requests, the route relation rejects legitimate transitions that
belong to other handlers. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow MultiTakeoverModel

/-- Operational writes never take the indexed query's stutter branch. -/
theorem core_write_refines {cfg : UnifiedConfig} {p q : ProdState} {req : CoreWrite}
    (ok : evalProdWrite cfg p (.core req) = .accepted q) :
    ProdStep cfg p q ∧ UnifiedStep cfg (project p) (project q) := by
  unfold evalProdWrite at ok
  dsimp only at ok
  split at ok
  · cases ok
  · rename_i m h
    cases ok
    have rb : RenewBinding m.entry none (project p) m.next :=
      ⟨fun e => (m.notRenew e).elim, fun _ h => by cases h⟩
    exact ⟨.execUnified m.entry none m.transition m.allowed rb, m.transition⟩

theorem core_write_refusal {cfg : UnifiedConfig} {p q : ProdState} {req : CoreWrite} {err}
    (h : ProdRefused cfg p (.core req) err q) :
    q = p ∧ project q = project p ∧ readView q = readView p :=
  evalProdWrite_rejected_preserves_readView h

theorem delivery_frame {u v : UnifiedState} (h : entryAllows .postTaskDeliveries u v) :
    v.multiTakeover.members.map (fun m => (m.taskID, m.card, m.cardRev, m.claim)) =
    u.multiTakeover.members.map (fun m => (m.taskID, m.card, m.cardRev, m.claim)) := by
  obtain ⟨a, m, valid, rfl⟩ := h
  exact MultiTakeoverProgress.setSlot_map_eq _ _ m { m with delivery := a.result m }
    (fun x => (x.taskID, x.card, x.cardRev, x.claim)) valid.slot rfl

theorem removal_requires_unstarted {u v : UnifiedState} (h : entryAllows .postGroupRemoveMember u v) :
    (∃ m ∈ u.multiTakeover.members, m.claim.gen = 0 ∧ m.card.col < 2) ∧
    v.multiTakeover = u.multiTakeover := by
  obtain ⟨_, _, m, _, _, _, _, mem, gen, col, _, rfl⟩ := h
  exact ⟨⟨m, mem, gen, col⟩, rfl⟩

namespace CoreExamples

private def cfg := Prefix.config witnessUnifiedConfig
private def live := Prefix.running witnessUnifiedConfig true Prefix.claimed
private def p := fromUnified live 100 (fun _ => 130)

def AtFirstClaim : Prop :=
  WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project p) ∧
  ProdWellFormed cfg p

private theorem reached : AtFirstClaim := by
  have path := Prefix.claim_path witnessUnifiedConfig true
  exact ⟨path, fromUnified_wf (unified_safety_invariants path (Prefix.seed_inv _ _)).1 _ _⟩

private def after (s : ProdState) (r : CoreWrite) : ProdState :=
  match executeCore cfg (project s) r with
  | none => s
  | some m => applyUnifiedToProd s none m.next

private def registered : CoreWrite :=
  .register ⟨"registerNew", [true, true, true, true, false, true, false,
    false, false, false, false].map boolV⟩

private def receipt : UnifiedState :=
  { live with control := { live.control with
    serverReceipt := ServerReceipt.enc { ServerReceipt.initRS with otherScopeWrites := 1 } } }

private theorem refuse_wrong_handler {s : ProdState} {v : UnifiedState} {e : ProdWriteEntry}
    (hs : UnifiedStep cfg (project s) v) (bad : ¬entryAllows e (project s) v) :
    ProdRefused cfg s (.routeDispatch e none v) .routeDisallowed s := by
  unfold ProdRefused evalProdWrite
  letI := Classical.propDecidable
  simp [hs, bad]

private theorem liveReady : WritesReady live.control :=
  ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩

set_option maxRecDepth 6000 in
theorem registration_not_receipt :
    AtFirstClaim ∧ evalProdWrite cfg p (.core registered) = .accepted (after p registered) ∧
    lookup "registered" (project (after p registered)).control.binding = some (boolV true) ∧
    UnifiedStep cfg (project p) receipt ∧
    ProdRefused cfg p (.routeDispatch .postProjects none receipt) .routeDisallowed p := by
  have hs : UnifiedStep cfg (project p) receipt :=
    .stepControl (.serverReceipt (e := ⟨"otherScopeWrite", []⟩) liveReady.1
      (by rw [show (project p).control.serverReceipt = ServerReceipt.enc ServerReceipt.initRS from rfl,
        ServerReceipt.step_otherScopeWrite]; rfl))
  refine ⟨reached, rfl, rfl, hs, refuse_wrong_handler hs ?_⟩
  rintro ⟨_, _, _, _, _, eq⟩
  cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) eq

theorem confirmation_cannot_finish :
    AtFirstClaim ∧
    (∀ v, entryAllows .postTaskConfirm (project p) v →
      v.multiTakeover = live.multiTakeover ∧ v.residual = live.residual) ∧
    (∀ v : UnifiedState, (v.multiTakeover.members[0]?).map (fun m => m.card.col) = some 4 →
      ¬entryAllows .postTaskConfirm (project p) v) := by
  refine ⟨reached, ?_, ?_⟩
  · intro v h
    obtain ⟨_, _, _, _, rfl⟩ := h
    exact ⟨rfl, rfl⟩
  · intro v done h
    obtain ⟨_, _, _, _, rfl⟩ := h
    cases done

private def create : CoreWrite := .create true true true true true true true
private def confirm : CoreWrite := .confirm true true true true true false

set_option maxRecDepth 6000 in
theorem request_confirmation :
    let created := after p create
    let confirmed := after created confirm
    AtFirstClaim ∧ evalProdWrite cfg p (.core create) = .accepted created ∧
    lookup "column" (project created).control.cardMgmt = some (enumV 0) ∧
    evalProdWrite cfg created (.core confirm) = .accepted confirmed ∧
    lookup "column" (project confirmed).control.cardMgmt = some (enumV 1) ∧
    ProdRefused cfg confirmed (.core confirm) .invalidTransition confirmed ∧
    ProdRefused cfg created (.core (.confirm true true true true true true)) .invalidTransition created :=
  ⟨reached, rfl, rfl, rfl, rfl, rfl, rfl⟩

private def att : Attestation := ⟨0, 1, 1, 1, 1, true, false⟩
private def reviewed := { live with multiTakeover := { live.multiTakeover with
  members := [MultiTakeoverProgress.reviewSlot 1 .deliver] } }

private theorem submit : UnifiedStep cfg (project p) reviewed := by
  have hs : MultiTakeoverStep live.multiTakeover reviewed.multiTakeover :=
    .submitMember (idx := 0) (m := Prefix.claimed) (c' := ⟨3, true, 0, false⟩)
      (dl' := ⟨1, 1, 2, 1, true⟩) 1 1 rfl rfl rfl
      (by rw [ServerClaim.step_write]; rfl) (by rw [ServerClaim.step_standing]; rfl)
      rfl (by rw [ServerDelivery.step_publish]; rfl) (by decide)
  refine .stepMultiTakeover rfl (by intro h; cases h) hs (.inl ?_) liveReady
  intro m mem done
  obtain rfl := List.mem_singleton.mp mem
  cases done

set_option maxRecDepth 6000 in
theorem deliveries_do_not_submit :
    AtFirstClaim ∧
    evalProdWrite cfg p (.core (.deliver att)) = .accepted (after p (.deliver att)) ∧
    ((project (after p (.deliver att))).multiTakeover.members[0]?).map
      (fun m => (m.delivery.pur, m.delivery.rrev, m.card.col, m.cardRev)) = some (1, 1, 2, 1) ∧
    ProdRefused cfg p (.core (.deliver { att with revision := 2 })) .invalidTransition p ∧
    ProdRefused cfg p (.core (.deliver { att with generation := 2 })) .invalidTransition p ∧
    UnifiedStep cfg (project p) reviewed ∧
    ProdRefused cfg p (.routeDispatch .postTaskDeliveries none reviewed) .routeDisallowed p ∧
    ProdRefused cfg p (.routeDispatch .postTaskConfirm none reviewed) .routeDisallowed p := by
  refine ⟨reached, rfl, rfl, rfl, rfl, submit,
    refuse_wrong_handler submit ?_, refuse_wrong_handler submit ?_⟩
  · intro h
    cases delivery_frame h
  · rintro ⟨_, _, _, _, eq⟩
    cases congrArg (fun u => u.multiTakeover.members.map (·.card.col)) eq

private def begin : CoreWrite := .execute (.start 0 true)
private def started := after p begin
private def rollback : CoreWrite := .execute (.rollback 1 1 true true 0 0)
private def unresolved : CoreWrite := .execute (.unresolve 1 1 true false)
private def status (s : ProdState) :=
  lookup "status" ((project s).control.shell .executionLedger)

set_option maxRecDepth 6000 in
set_option maxHeartbeats 2000000 in
theorem ledger_rollback_and_fences :
    AtFirstClaim ∧ evalProdWrite cfg p (.core begin) = .accepted started ∧
    status started = some (enumV 1) ∧
    evalProdWrite cfg started (.core rollback) = .accepted (after started rollback) ∧
    status (after started rollback) = some (enumV 4) ∧
    lookup "col" ((project (after started rollback)).control.shell .executionLedger) = some (enumV 0) ∧
    ProdRefused cfg started (.core (.execute (.rollback 2 1 true true 0 0))) .invalidTransition started ∧
    ProdRefused cfg started (.core (.execute (.rollback 1 0 true true 0 0))) .invalidTransition started ∧
    ProdRefused cfg started (.core (.execute (.rollback 1 1 false true 0 0))) .invalidTransition started ∧
    ProdRefused cfg p (.routeDispatch .postTaskExecution none receipt) .routeDisallowed p := by
  have hs : UnifiedStep cfg (project p) receipt := registration_not_receipt.2.2.2.1
  refine ⟨reached, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, refuse_wrong_handler hs ?_⟩
  intro h
  rcases h with rel | ⟨_, _, _, _, _, eq⟩
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) rel.1
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) eq

private def accepts (s : ProdState) (op : ExecutionAction) : Prop :=
  evalProdWrite cfg s (.core (.execute op)) = .accepted (after s (.execute op)) ∧
  ledgerOwner op.event = .postTaskExecution

set_option maxRecDepth 6000 in
set_option maxHeartbeats 3000000 in
theorem ledger_execution_actions :
    AtFirstClaim ∧ evalProdWrite cfg p (.core begin) = .accepted started ∧
    accepts started (.confirm 1 true false) ∧
    accepts started (.window 1) ∧ accepts started (.session 1) ∧
    accepts started (.workspace 1 1 true true) ∧
    ProdRefused cfg started (.core (.execute (.workspace 1 1 true false))) .invalidTransition started ∧
    evalProdWrite cfg started (.core unresolved) = .accepted (after started unresolved) ∧
    status (after started unresolved) = some (enumV 3) ∧
    accepts (after started unresolved) (.adopt 1 true true) ∧
    status (after (after started unresolved) (.execute (.adopt 1 true true))) = some (enumV 2) :=
  ⟨reached, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl, rfl, rfl, ⟨rfl, rfl⟩, rfl⟩

open DynamicRosterProgress in
private def removal (claimed : Bool) : CoreWrite :=
  .removeMember 1 ⟨true, 2, 1, false, 0⟩ 1 1 3
    ⟨2, 1, 0, 4, claimed, true, true, true, true, true⟩

/-- The fourth group member is an unplanned peer. Only the review window
differs from the four-member witness, preserving all residual slot facts. -/
private def window := { Rework.witnessSealWindow with
  memberIDs := [1, 2, 3]
  peers := [⟨1, true, false⟩, ⟨2, true, false⟩, ⟨3, false, true⟩, ⟨4, false, false⟩] }

private def groupSeed := { witnessInitialUnified with
  residual := installWindow witnessInitialUnified.residual window }

private def groupOpen := { groupSeed with
  control := servingControlPlane witnessUnifiedConfig.control 0 (fun _ => 10) }

private def leased := { groupOpen with multiTakeover := { groupOpen.multiTakeover with coord := ⟨1, 1, true⟩ } }
private def holder := fromUnified leased 100 (fun _ => 130)

private theorem group_inv : UnifiedInv witnessUnifiedConfig groupSeed := by
  have inv := witnessInitialUnified_inv
  exact { inv with
    reviewClearedValid := by intro h; cases h
    residualCons := (window_preserves_slots _ _).2 inv.residualCons
    issueValid := by intro sys h; cases h }

private theorem group_path :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed leased := by
  have openPath : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed groupOpen :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have claim : MultiTakeoverStep groupOpen.multiTakeover leased.multiTakeover :=
    .claimCoord (gl' := ⟨1, 1, true⟩) 0 true true (by rw [ServerGroupLease.step_claim]; rfl)
  exact openPath.append (.cons (.stepMultiTakeover rfl (by intro h; cases h) claim
    (.inl fun m hm hd => ⟨m, hm, rfl, hd⟩)
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩) (.nil _))

set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem only_unstarted_peers_detach :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed (project holder) ∧
    ProdWellFormed witnessUnifiedConfig holder ∧
    (∃ q, evalProdWrite witnessUnifiedConfig holder (.core (removal false)) = .accepted q ∧
      ProdStep witnessUnifiedConfig holder q ∧
      activeIDs (project q).multiTakeover (project q).roster = [1, 2, 3] ∧
      (project q).multiTakeover.members = leased.multiTakeover.members) ∧
    ProdRefused witnessUnifiedConfig holder (.core (removal true)) .invalidTransition holder ∧
    AtFirstClaim ∧ (∀ v, ¬entryAllows .postGroupRemoveMember (project p) v) ∧
    ProdRefused cfg p (.routeDispatch .postGroupRemoveMember none reviewed) .routeDisallowed p := by
  have blocked : ∀ v, ¬entryAllows .postGroupRemoveMember (project p) v := by
    intro v allow
    obtain ⟨m, hm, zero, _⟩ := (removal_requires_unstarted allow).1
    change m ∈ [Prefix.claimed] at hm
    obtain rfl := List.mem_singleton.mp hm
    cases zero
  have success : evalProdWrite witnessUnifiedConfig holder (.core (removal false)) =
      .accepted (applyUnifiedToProd holder none
        (match executeCore witnessUnifiedConfig leased (removal false) with
         | some m => m.next
         | none => leased)) := rfl
  exact ⟨group_path, fromUnified_wf (unified_safety_invariants group_path group_inv).1 _ _,
    ⟨_, success, (core_write_refines success).1, rfl, rfl⟩, rfl, reached, blocked,
    refuse_wrong_handler submit (blocked _)⟩

end CoreExamples

def requestAudited : List Lean.Name := [
  ``Attestation.Valid.preserve, ``Attestation.Valid.recorded, ``witnessInitialUnified_inv,
  ``ledgerAllows, ``ledgerNotRenew, ``core_write_refines, ``core_write_refusal, ``delivery_frame,
  ``removal_requires_unstarted,
  ``CoreExamples.registration_not_receipt, ``CoreExamples.request_confirmation,
  ``CoreExamples.confirmation_cannot_finish, ``CoreExamples.deliveries_do_not_submit,
  ``CoreExamples.ledger_rollback_and_fences,
  ``CoreExamples.ledger_execution_actions, ``CoreExamples.only_unstarted_peers_detach
]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

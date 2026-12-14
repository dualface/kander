import KanderFormal.Proofs.UnifiedWorkflowDispatchChecks
import KanderFormal.Proofs.UnifiedWorkflowRewriteWitness
import KanderFormal.Proofs.UnifiedWorkflowMembership
import KanderFormal.Proofs.UnifiedWorkflowProdClock
import KanderFormal.Proofs.UnifiedWorkflow

/-! Operational routes from real reachable prefixes. In addition to refusing
malformed requests, the route relation rejects legitimate transitions that
belong to other handlers. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow MultiTakeoverModel

/-- Fresh operational writes commit. Replaying a note reads its receipt. -/
theorem core_write_refines {cfg : UnifiedConfig} {p q : ProdState} {req : CoreWrite}
    (ok : evalProdWrite cfg p (.core req) = .accepted q)
    (fresh : (replayReceipt p req).isSome = false := by rfl) :
    ProdStep cfg p q ∧ UnifiedStep cfg (project p) (project q) := by
  unfold evalProdWrite at ok
  dsimp only at ok
  split at ok
  · split at ok <;> cases ok
  rw [fresh] at ok
  simp only [Bool.false_eq_true, ↓reduceIte] at ok
  split at ok
  · cases ok
  · rename_i m h
    split at ok
    case isFalse => cases ok
    rename_i due
    cases ok
    have rb : RenewBinding m.entry none (project p) m.next :=
      ⟨fun e => (m.notRenew e).elim, fun _ h => by cases h⟩
    exact ⟨.execUnified m.entry none m.transition m.allowed rb due (.other m.notAnswer), m.transition⟩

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
    (∃ i m, u.multiTakeover.members[i]? = some m ∧ v.multiTakeover = detachGroup u.multiTakeover i) := by
  obtain ⟨_, _, m, _, _, _, _, mem, gen, col, _, i, get, rfl⟩ := h
  exact ⟨⟨m, mem, gen, col⟩, i, m, get, rfl⟩

/-- Ordered IDs ensure erasing a peer removes its only occurrence. The result
is independent of its position, even after earlier removals shifted indices. -/
theorem detach_removes_id {mt : MultiState} {i : Nat} {m : MemberSlot}
    (inv : MultiTakeoverProgress.MultiInv mt) (slot : mt.members[i]? = some m) :
    m.taskID ∉ (detachGroup mt i).members.map MemberSlot.taskID := by
  have distinct : (mt.members.map MemberSlot.taskID).Nodup := inv.idsOrdered.imp Nat.ne_of_lt
  have found : (mt.members.map MemberSlot.taskID)[i]? = some m.taskID := by
    rw [List.getElem?_map, slot]; rfl
  rw [show (detachGroup mt i).members = mt.members.eraseIdx i by rfl, erase_map]
  intro present
  obtain ⟨j, lt, ne, eq⟩ := List.mem_eraseIdx_iff_getElem.mp present
  exact ne ((List.Nodup.getElem?_inj lt distinct).mp (by rw [List.getElem?_eq_getElem lt, eq, found]))

private theorem cleanup_excludes_missing {mt : MultiState} {id : Nat}
    (absent : id ∉ mt.members.map MemberSlot.taskID) :
    id ∉ (renderCleanup mt).tasks ∧ id ∉ (renderCleanup mt).terminated := by
  have skip (pred : MemberSlot → Bool) :
      id ∉ ((mt.members.filter (·.inGroup)).filter pred).map MemberSlot.taskID :=
    fun h => absent (((List.filter_sublist.trans List.filter_sublist).map MemberSlot.taskID).subset h)
  simp only [renderCleanup]
  split
  · exact ⟨skip _, skip _⟩
  · simp

/-- A production remove transfers the selected card out of every future
group lookup. This covers the slot required by claim and completion, the
delivery route, both reservation views and the two cleanup lists. -/
theorem removed_peer_excluded {cfg : UnifiedConfig} {u v : UnifiedState}
    (inv : UnifiedInv cfg u) (remove : entryAllows .postGroupRemoveMember u v) :
    ∃ m ∈ u.multiTakeover.members, ∃ r card,
      v.roster = some r ∧ r.detached.head? = some (detachedWrite m card) ∧
      ∀ w, WorkflowProgress.Path (UnifiedStep cfg) v w →
        (∀ (j : Nat) (n : MemberSlot), w.multiTakeover.members[j]? = some n → n.taskID ≠ m.taskID) ∧
        (∀ a : Attestation, a.taskID = m.taskID → ∀ n, ¬a.Valid w.multiTakeover n) ∧
        rosterMemberMap w.multiTakeover.members m.taskID = none ∧
        (∀ gen, (m.taskID, gen) ∉ rosterPairs w.multiTakeover.members) ∧
        m.taskID ∉ (renderCleanup w.multiTakeover).tasks ∧
        m.taskID ∉ (renderCleanup w.multiTakeover).terminated := by
  obtain ⟨_, r, m, card, _, _, _, mem, _, _, transfer, i, slot, rfl⟩ := remove
  refine ⟨m, mem, r, card, rfl, by rw [transfer]; rfl, ?_⟩
  intro w path
  have out : m.taskID ∉ groupIDs (withoutPeer u r i) := detach_removes_id inv.multiInv slot
  obtain ⟨lookup, delivery, reserve, pairs⟩ := absent_peer_stays_out path out
  exact ⟨lookup, delivery, reserve, pairs,
    cleanup_excludes_missing (fun h => out ((membership_conservation path).1.subset h))⟩

namespace CoreExamples

private def cfg := Prefix.config witnessUnifiedConfig
private def live := Prefix.plain witnessUnifiedConfig true
private def p := fromUnified live 100 (fun _ => 130)

def AtFirstClaim : Prop :=
  WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project p) ∧
  ProdWellFormed cfg p

private theorem reached : AtFirstClaim := by
  have path := Prefix.plain_path witnessUnifiedConfig true
  exact ⟨path, fromUnified_wf (unified_safety_invariants path (Prefix.seed_inv _ _)).1 _ _⟩

def after (s : ProdState) (r : CoreWrite) : ProdState :=
  match executeCore cfg (project s) r with
  | none => s
  | some m => applyUnifiedToProd s none m.next m.entry

private def registered : CoreWrite :=
  .register ⟨"registerNew", [true, true, true, true, false, true, false,
    false, false, false, false].map boolV⟩

private def receipt : UnifiedState :=
  { live with control := { live.control with
    serverReceipt := ServerReceipt.enc { ServerReceipt.initRS with otherScopeWrites := 1 } } }

private theorem refuse_wrong_handler {s : ProdState} {v : UnifiedState} {e : ProdWriteEntry}
    (hs : UnifiedStep cfg (project s) v) (bad : ¬entryAllows e (project s) v)
    (ready : boardDispatchReady s e = true := by rfl) :
    ProdRefused cfg s (.routeDispatch e none v) .routeDisallowed s := by
  unfold ProdRefused evalProdWrite
  letI := Classical.propDecidable
  simp [-boardDispatchReady, ready, hs, bad]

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

private def submitted (spec : TaskGit) := { live with multiTakeover := { live.multiTakeover with
  members := [{ MultiTakeoverProgress.reviewSlot 1 .deliver with git := spec }] } }

private theorem submitSpec (spec : TaskGit) (valid : spec.valid = true) : UnifiedStep cfg (project p) (submitted spec) := by
  have hs : MultiTakeoverStep live.multiTakeover (submitted spec).multiTakeover :=
    .submitMember (idx := 0) (m := Prefix.claimed) (c' := ⟨3, true, 0, false⟩)
      (dl' := ⟨1, 1, 2, 1, true⟩) 1 1 rfl rfl rfl
      (by rw [ServerClaim.step_write]; rfl) (by rw [ServerClaim.step_standing]; rfl)
      rfl (by rw [ServerDelivery.step_publish]; rfl) (by decide) spec valid
  refine .stepMultiTakeover rfl (by intro h; cases h) hs (.inl ?_) liveReady (.no_orders (.init (fun _ => rfl)))
  intro m mem done
  obtain rfl := List.mem_singleton.mp mem
  cases done

private theorem submit : UnifiedStep cfg (project p) reviewed := submitSpec (MultiTakeoverProgress.reviewGit 1) (by decide)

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

private def taskOne (action : ExecutionAction) : CoreWrite := .execute ⟨0, 1, 1, 1, action⟩
private def begin : CoreWrite := taskOne (.start 0 true)
private def started := fromUnified (Prefix.running witnessUnifiedConfig true Prefix.boundMember) 100 (fun _ => 130)
private theorem startPath : WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true)
    (project started) := Prefix.claim_path witnessUnifiedConfig true
private def rollback : CoreWrite := taskOne (.rollback 1 2 true true 0 0)
private def unresolved : CoreWrite := taskOne (.unresolve 1 2 true false)
private def ledger (s : ProdState) : State :=
  ((readView s).executionRecord 1).map (·.ledger) |>.getD []
private def status (s : ProdState) :=
  lookup "status" (ledger s)

set_option maxRecDepth 6000 in
set_option maxHeartbeats 2000000 in
theorem ledger_rollback_and_fences :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project started) ∧
    ProdRefused cfg started (.core begin) .invalidTransition started ∧
    status started = some (enumV 1) ∧
    evalProdWrite cfg started (.core rollback) = .accepted (after started rollback) ∧
    status (after started rollback) = some (enumV 4) ∧
    lookup "col" (ledger (after started rollback)) = some (enumV 0) ∧
    ProdRefused cfg started (.core (taskOne (.rollback 2 2 true true 0 0))) .invalidTransition started ∧
    ProdRefused cfg started (.core (taskOne (.rollback 1 0 true true 0 0))) .invalidTransition started ∧
    ProdRefused cfg started (.core (taskOne (.rollback 1 2 false true 0 0))) .invalidTransition started ∧
    (project (after started rollback)).multiTakeover.members.map
      (fun m => (m.taskID, m.card.col, m.cardRev, m.claim.held, m.claim.st)) = [(1, 1, 3, false, 4)] ∧
    (readView (after started rollback)).order.st = 4 ∧
    (readView (after started rollback)).launchStatus = .ended ∧
    ProdRefused cfg started (.core (.execute ⟨0, 1, 2, 1, .rollback 1 2 true true 0 0⟩))
      .invalidTransition started ∧
    ProdRefused cfg started (.core (.execute ⟨0, 1, 1, 2, .rollback 1 2 true true 0 0⟩))
      .invalidTransition started ∧
    ProdRefused cfg p (.routeDispatch .postTaskExecution none receipt) .routeDisallowed p := by
  have hs : UnifiedStep cfg (project p) receipt := registration_not_receipt.2.2.2.1
  refine ⟨startPath, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, refuse_wrong_handler hs ?_⟩
  intro h
  rcases h with rel | ⟨_, _, _, _, _, eq⟩ | ⟨_,_,_,_,_,eq⟩
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) rel.1
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) eq
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) eq

private def accepts (s : ProdState) (op : ExecutionAction) : Prop :=
  evalProdWrite cfg s (.core (taskOne op)) = .accepted (after s (taskOne op)) ∧
  ledgerOwner op.event = .postTaskExecution

set_option maxRecDepth 6000 in
set_option maxHeartbeats 3000000 in
theorem ledger_execution_actions :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project started) ∧
    ProdRefused cfg started (.core begin) .invalidTransition started ∧
    ProdRefused cfg started (.core (taskOne (.confirm 1 true false))) .invalidTransition started ∧
    accepts started (.window 1) ∧ accepts started (.session 1) ∧
    accepts started (.workspace 1 2 true true) ∧
    ProdRefused cfg started (.core (taskOne (.workspace 1 2 true false))) .invalidTransition started ∧
    evalProdWrite cfg started (.core unresolved) = .accepted (after started unresolved) ∧
    status (after started unresolved) = some (enumV 3) ∧
    accepts (after started unresolved) (.adopt 1 true true) ∧
    status (after (after started unresolved) (taskOne (.adopt 1 true true))) = some (enumV 2) :=
  ⟨startPath, rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl, rfl, rfl, ⟨rfl, rfl⟩, rfl⟩

open StartOrderWorkerProgress in
set_option maxRecDepth 8000 in
set_option maxHeartbeats 3000000 in
theorem ledger_confirmation :
    ∃ s, WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project s) ∧
      accepts s (.confirm 1 true false) ∧
      (readView (after s (taskOne (.confirm 1 true false)))).order.st = 3 ∧
      (readView (after s (taskOne (.confirm 1 true false)))).launchStatus = .confirmed ∧
      status (after s (taskOne (.confirm 1 true false))) = some (enumV 2) ∧
      ProdRefused cfg s (.core rollback) .invalidTransition s := by
  let u := project started
  let launch := { u with startOrder := { u.startOrder with receipt := .launching } }
  let sent := { launch with startOrder := { launch.startOrder with commandSent := true } }
  let agent := { sent with startOrder := { sent.startOrder with agentStartedCount := 1 } }
  have claimed : OrderClaim u.multiTakeover 1 u.startOrder.claim :=
    .current ⟨Prefix.boundMember, List.mem_cons_self, rfl, rfl, rfl⟩
  have a : UnifiedStep cfg u launch :=
    .stepStartOrder (.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩)
      claimed (.inr ⟨rfl, rfl, rfl⟩) liveReady
  have b : UnifiedStep cfg launch sent :=
    .stepStartOrder (.childSaveSent rfl rfl rfl rfl)
      claimed (.inr ⟨rfl, rfl, rfl⟩) liveReady
  have d : UnifiedStep cfg sent agent :=
    .stepStartOrder (.childStartAgentProcess rfl rfl rfl ⟨rfl, by decide⟩ rfl rfl)
      claimed (.inr ⟨rfl, rfl, rfl⟩) liveReady
  exact ⟨fromUnified agent 100 (fun _ => 130),
    startPath.append (.cons a (.cons b (.cons d (.nil _)))), ⟨rfl, rfl⟩, rfl, rfl, rfl, rfl⟩

open DynamicRosterProgress in
def removal (claimed : Bool) : CoreWrite :=
  .removeMember 1 ⟨true, 1, 1, false, 0⟩ 1 1 3
    ⟨1, 1, 0, 4, claimed, true, true, true, true, true⟩

/-- The fourth group member is an unplanned peer. Only the review window
differs from the four-member witness, preserving all residual slot facts. -/
private def window := { Rework.witnessSealWindow with
  memberIDs := [1, 2, 3]
  peers := [⟨1, true, false⟩, ⟨2, true, false⟩, ⟨3, false, true⟩, ⟨4, false, false⟩] }

def groupSeed := { witnessInitialUnified with
  residual := installWindow witnessInitialUnified.residual window }

private def groupOpen := { groupSeed with
  control := servingControlPlane witnessUnifiedConfig.control 0 (fun _ => 10) }

private def leased := { groupOpen with multiTakeover := { groupOpen.multiTakeover with coord := ⟨1, 1, true⟩ } }
def holder := fromUnified leased 100 (fun _ => 130)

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
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩ (.same_members rfl)) (.nil _))

set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem only_unstarted_peers_detach :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed (project holder) ∧
    ProdWellFormed witnessUnifiedConfig holder ∧
    (∃ q, evalProdWrite witnessUnifiedConfig holder (.core (removal false)) = .accepted q ∧
      ProdStep witnessUnifiedConfig holder q ∧
      activeIDs (project q).multiTakeover (project q).roster = [1, 2, 3] ∧
      (project q).multiTakeover.members = leased.multiTakeover.members.eraseIdx 3) ∧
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
         | none => leased) .postGroupRemoveMember) := rfl
  exact ⟨group_path, fromUnified_wf (unified_safety_invariants group_path group_inv).1 _ _,
    ⟨_, success, (core_write_refines success).1, rfl, rfl⟩, rfl, reached, blocked,
    refuse_wrong_handler submit (blocked _)⟩

/- The path chooses both the task and the document. A missing report,
an unsafe path, and a missing task all fail. -/
set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem task_path_selection :
    ProdWellFormed witnessUnifiedConfig holder ∧
    execRead .getTask holder {taskID := 1} = .getTask (.found ⟨1,0,false,0,0,1,none,0⟩) ∧
    execRead .getTask holder {taskID := 2} = .getTask (.found ⟨2,0,false,0,0,1,none,0⟩) ∧
    execRead .getTask holder {taskID := 5} = .getTask .notFound ∧
    execRead .getTaskDocument holder {taskID := 1, path := "spec.md"} =
      .getTaskDocument (.found ⟨1,"spec.md",1,.spec (some 101)⟩) ∧
    execRead .getTaskDocument holder {taskID := 2, path := "spec.md"} =
      .getTaskDocument (.found ⟨2,"spec.md",1,.spec (some 102)⟩) ∧
    execRead .getTaskDocument holder {taskID := 2, path := "report.md"} =
      .getTaskDocument (.found ⟨2,"report.md",1,.text "sib2 unified report"⟩) ∧
    execRead .getTaskDocument holder {taskID := 3, path := "report.md"} = .getTaskDocument .notFound ∧
    execRead .getTaskDocument holder {taskID := 5, path := "spec.md"} = .getTaskDocument .notFound ∧
    execRead .getTaskDocument holder {taskID := 1, path := "../spec.md"} = .getTaskDocument .invalidPath :=
  ⟨only_unstarted_peers_detach.2.1, rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

/-- Even a well-formed second checkpoint claim cannot replace a live holder. -/
theorem live_holder_fences_checkpoint :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed leased ∧
    CheckpointClaim leased.multiTakeover
      { leased.multiTakeover with coord := ⟨1, 2, true⟩ } leased.roster ∧
    ∀ v, ¬ entryAllows .postGroupClaim leased v := by
  refine ⟨group_path, ?_, ?_⟩
  · unfold CheckpointClaim
    dsimp only
    rw [Coordinator.step_claim _ _ (by decide) (by decide)]
    rfl
  · intro v h
    obtain ⟨_, ⟨g, room, d, claim⟩, _⟩ := h
    unfold CoordEvent at claim
    rw [ServerGroupLease.step_claim] at claim
    have valid : ServerGroupLease.Valid leased.multiTakeover.coord := ⟨rfl, rfl⟩
    simp [valid] at claim
private def ticket (idx id : Nat) (a : ExecutionAction) : CoreWrite :=
  .execute ⟨idx, id, 1, 1, a⟩

private def secondStart := ticket 1 2 (.start 0 true)
private def undo := ExecutionAction.rollback 1 2 true true 0 0

private def twoTodo : UnifiedState :=
  { groupOpen with
    multiTakeover := { groupOpen.multiTakeover with
      members := [Prefix.todoAt 1, Prefix.todoAt 2, initSlot 3 .cancel, initSlot 4 .deliver] }
    workerReq := { WorkerRequestProgress.initJoint with claim := Prefix.claimed.claim } }

/-- A server can serve other projects while this one is still closed.
Publish this project with the startup kernel before the first HTTP write. -/
def publishProject (cfg : UnifiedConfig) (u : UnifiedState) : UnifiedState :=
  let c := u.control
  let sl := c.startupLease
  let id := "project"
  {u with control := {c with startupLease := {sl with
    br := StartupLeaseRecovery.updateFn sl.br id
      {sl.br id with phase := 2, leases := true, idxValid := true}
    leaseExp := StartupLeaseRecovery.updateFn sl.leaseExp id
      (StartupLeaseOpen.extendStartupLease sl.now cfg.control.startupTTL (sl.leaseExp id)) }}}

theorem publish_project_step (c : UnifiedConfig) (u : UnifiedState)
    (serving : u.control.startupLease.serving = true)
    (waiting : (u.control.startupLease.br "project").phase = 0)
    (openNow : u.control.startupLease.closing = false)
    (reserve : StartupLeaseRecovery.healthyAt u.control.startupLease.now c.control.startupTTL
      (StartupLeaseOpen.extendStartupLease u.control.startupLease.now c.control.startupTTL
        (u.control.startupLease.leaseExp "project")) = true) :
    UnifiedStep c u (publishProject c u) := by
  have h := StartupLeaseRecovery.ServerLoadStep.reopenRetryPublish (ttl := c.control.startupTTL)
    (s := u.control.startupLease) "project" 0 0 serving (fun _ => reserve)
    (by rw [BoardRecovery.step_reopenPublish]; simp [waiting,openNow])
  have edge : StartupLeaseRecovery.ServerLoadStep c.control.startupTTL u.control.startupLease
      (publishProject c u).control.startupLease := by
    simpa only [publishProject,openNow, Bool.false_eq_true, ↓reduceIte, Nat.add_zero] using h
  exact .stepControl (.startupLoad edge)

def activePair := Prefix.boundAt (Prefix.boundAt twoTodo 0 1) 1 2
def pair := fromUnified (publishProject cfg activePair) 100 (fun _ => 130)
def both := pair

set_option maxRecDepth 8000 in
set_option maxHeartbeats 3000000 in
theorem pair_reached :
    WorkflowProgress.Path (UnifiedStep cfg) groupSeed (project pair) ∧ ProdWellFormed cfg pair := by
  have boot : WorkflowProgress.Path (UnifiedStep cfg) groupSeed groupOpen :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have ready : WritesReady groupOpen.control :=
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩
  have initial : UnifiedInv cfg groupSeed :=
    { group_inv with
      dynReopenInv := by intro _ h; cases h
      targetRewriteInv := by intro _ h; cases h
      linkedInv := fun _ => StartOrderWorkerProgress.init_joint_inv _
      startOrderInv := StartOrderWorkerProgress.init_joint_inv _
      finiteRequests := .empty (fun _ => rfl)
      requestsValid := fun _ => .nil _
      workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _ }
  let first := initSlot 1 .deliver
  let second := initSlot 2 .deliver
  let todo1 := { first with card := ⟨1, true, 0, false⟩ }
  let todo2 := { second with card := ⟨1, true, 0, false⟩ }
  let state := fun m n => { twoTodo with multiTakeover := { groupOpen.multiTakeover with
    members := [m, n, initSlot 3 .cancel, initSlot 4 .deliver] } }
  have move : ∀ m n x y, MultiTakeoverStep (state m n).multiTakeover (state x y).multiTakeover →
      x.card.col ≠ 4 → y.card.col ≠ 4 → UnifiedStep cfg (state m n) (state x y) := by
    intro m n x y step hx hy
    refine .stepMultiTakeover rfl (by intro h; cases h) step (.inl ?_) ready (.no_orders (.init (fun _ => rfl)))
    intro slot member done
    change slot ∈ [x,y,initSlot 3 .cancel,initSlot 4 .deliver] at member
    simp at member
    rcases member with rfl | rfl | rfl | rfl <;> contradiction
  have a := move first second todo1 second
    (.advanceToTodo (idx := 0) (m := first) (c' := todo1.card) rfl rfl rfl) (by decide) (by decide)
  have b := move todo1 second todo1 todo2
    (.advanceToTodo (idx := 1) (m := second) (c' := todo2.card) rfl rfl rfl) (by decide) (by decide)
  have worker : UnifiedStep cfg groupOpen (state first second) :=
    .stepWorkerRequest (wr' := twoTodo.workerReq)
      (.claimTask rfl (by rw [ServerClaim.step_claim]; rfl))
      (.localStep (.current ⟨first,List.mem_cons_self,rfl,rfl,rfl⟩) (.inr rfl)) ready
  have firstPath := Prefix.bind_at cfg twoTodo 0 1 (by decide) rfl rfl (by decide) rfl rfl rfl ready
  have secondPath := Prefix.bind_at cfg (Prefix.boundAt twoTodo 0 1) 1 2
    (by decide) rfl rfl (by decide) rfl rfl rfl ready
  have path : WorkflowProgress.Path (UnifiedStep cfg) groupSeed activePair :=
    (boot.append (.cons worker (.cons a (.cons b (.nil _))))).append (firstPath.append secondPath)
  have published := path.append (.cons (publish_project_step cfg activePair rfl rfl rfl (by decide)) (.nil _))
  exact ⟨published, fromUnified_wf (unified_safety_invariants published initial).1 _ _⟩

private def snapshot (s : ProdState) :=
  [1,2].filterMap fun id =>
    match execRead .getTask s {taskID := id} with
    | .getTask (.found m) => some (m.taskID, m.col, m.cardRev, m.claimHeld, m.claimGen, m.claimSt)
    | _ => none

private def ledgerStatus (s : ProdState) (id : Nat) :=
  ((readView s).executionRecord id).bind (fun rec' => lookup "status" rec'.ledger)

set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem rollback_isolated :
    WorkflowProgress.Path (UnifiedStep cfg) groupSeed (project both) ∧ ProdWellFormed cfg both ∧
    ProdRefused cfg both (.core secondStart) .invalidTransition both ∧
    ProdRefused cfg both (.core (ticket 0 2 undo)) .invalidTransition both ∧
    ProdRefused cfg both (.core (ticket 1 1 undo)) .invalidTransition both ∧
    evalProdWrite cfg both (.core rollback) = .accepted (after both rollback) ∧
    (snapshot (after both rollback)).take 2 = [(1,1,3,false,1,4), (2,2,2,true,1,2)] ∧
    ledgerStatus (after both rollback) 1 = some (enumV 4) ∧
    ledgerStatus (after both rollback) 2 = some (enumV 1) ∧
    (readView (after both rollback)).order.st = 4 ∧
    evalProdWrite cfg both (.core (ticket 1 2 undo)) = .accepted (after both (ticket 1 2 undo)) ∧
    (snapshot (after both (ticket 1 2 undo))).take 2 = [(1,2,2,true,1,2), (2,1,3,false,1,4)] ∧
    ledgerStatus (after both (ticket 1 2 undo)) 1 = some (enumV 1) ∧
    ledgerStatus (after both (ticket 1 2 undo)) 2 = some (enumV 4) ∧
    (readView (after both (ticket 1 2 undo))).order.st = 2 ∧
    ProdRefused cfg (after both rollback) (.core rollback) .invalidTransition (after both rollback) := by
  exact ⟨pair_reached.1, pair_reached.2, rfl,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

/- The child could legally roll back in isolation. The generic worker
route cannot take this cut with the authoritative record still pending. -/
set_option maxRecDepth 8000 in
theorem order_only_rollback_refused :
    let u := project started
    let v := (project (after started rollback)).startOrder
    StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth u.startOrder v ∧
    ¬OrderWritable u v ∧
    ProdRefused cfg started (.routeDispatch .postTaskObservation none (project (after started rollback)))
      .routeDisallowed started := by
  intro u v
  refine ⟨.childRollbackUnlaunched (cl' := ⟨false,4,1,true⟩) (ord' := ⟨4,1⟩)
    (.inl rfl) (.inl rfl) (by decide) rfl rfl rfl, ?_,
    refuse_wrong_handler (core_write_refines ledger_rollback_and_fences.2.2.2.1).2 ?_⟩
  · rintro (⟨unbound, _⟩ | ⟨same, _⟩)
    · cases unbound
    · cases same
  · intro eq; cases congrArg (fun s => s.startOrder.ord.st) eq

private def beforeReview := Prefix.plain witnessUnifiedConfig false
private def inReview := { beforeReview with multiTakeover := reviewed.multiTakeover }
private def reviewState := fromUnified inReview 100 (fun _ => 130)
private def prep : PrepareRequest := ⟨⟨17, 1, 33, 1, [(1, 2, 1)], 1, 55⟩, 8, 72, 72, 1, false, true, 63⟩
private def prepared := after reviewState (.prepare prep)

private def readRun (out : ProdReadOutput) (id : Nat) : Option FrozenRun :=
  match out with
  | .getReviewRun (runs, _) => runs id
  | _ => none

private def readBatch (out : ProdReadOutput) (id : Nat) : Option RuntimeBatch :=
  match out with
  | .getReviewBatch (batches, _) => batches id
  | _ => none

private theorem readyForReview :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig false) (project reviewState) ∧
    ProdWellFormed cfg reviewState := by
  have step : UnifiedStep cfg beforeReview inReview := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.submitMember (idx := 0) (m := Prefix.claimed) (c' := ⟨3, true, 0, false⟩)
        (dl' := ⟨1, 1, 2, 1, true⟩) 1 1 rfl rfl rfl
        (by rw [ServerClaim.step_write]; rfl) (by rw [ServerClaim.step_standing]; rfl)
        rfl (by rw [ServerDelivery.step_publish]; rfl) (by decide) (MultiTakeoverProgress.reviewGit 1) (by decide)) (.inl ?_) liveReady (.no_orders (.init (fun _ => rfl)))
    intro m mem done
    obtain rfl := List.mem_singleton.mp mem
    cases done
  have path := (Prefix.plain_path witnessUnifiedConfig false).append (.cons step (.nil _))
  exact ⟨path, fromUnified_wf (unified_safety_invariants path (Prefix.seed_inv _ _)).1 _ _⟩

set_option maxRecDepth 8000 in
set_option maxHeartbeats 3000000 in
theorem prepare_creates_readable_run :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig false) (project prepared) ∧
    ProdWellFormed cfg prepared ∧
    evalProdWrite cfg reviewState (.core (.prepare prep)) = .accepted prepared ∧
    readRun (execRead .getReviewRun reviewState) 17 = none ∧
    readRun (execRead .getReviewRun prepared) 18 = none ∧
    (readRun (execRead .getReviewRun prepared) 17).map (·.input) = some prep.input ∧
    (readRun (execRead .getReviewRun prepared) 17).bind (fun r => lookup "phase" r.run) = some (enumV 1) ∧
    readBatch (execRead .getReviewBatch prepared) 33 = some prep.batch ∧
    ((project prepared).control.prepared 17).map (fun r => (r.client, r.writerHash)) = some (8,72) ∧
    (project prepared).control.prepareCount = 1 := by
  have ok : evalProdWrite cfg reviewState (.core (.prepare prep)) = .accepted prepared := rfl
  have step := core_write_refines ok
  exact ⟨readyForReview.1.append (.cons step.2 (.nil _)),
    (prod_step_refines_unified readyForReview.2 step.1).1, ok, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private def retryDenied (q : PrepareRequest) : Prop :=
  ProdRefused cfg prepared (.core (.prepare q)) .invalidTransition prepared

set_option maxRecDepth 8000 in
set_option maxHeartbeats 3000000 in
theorem retry_authenticates_frozen_batch :
    evalProdWrite cfg prepared (.core (.prepare prep)) = .accepted (after prepared (.prepare prep)) ∧
    project (after prepared (.prepare prep)) = project prepared ∧
    (after prepared (.prepare prep)).taskIndex = prepared.taskIndex ∧
    (after prepared (.prepare prep)).localJournals = prepared.localJournals ∧
    retryDenied { prep with client := 9 } ∧ retryDenied { prep with writerHash := 71 } ∧
    retryDenied { prep with requirements := 54 } ∧
    retryDenied { prep with input := { prep.input with digest := 81 } } ∧
    retryDenied { prep with input := { prep.input with batch := 34 } } ∧
    retryDenied { prep with input := { prep.input with cards := [(1, 2, 2)] } } ∧
    ProdRefused cfg reviewState (.core (.prepare
      { prep with input := { prep.input with planID := 0 } })) .invalidTransition reviewState ∧
    prepareFor {inReview with roster := none} {prep with input := {prep.input with planID := 0}} = none ∧
    ProdRefused cfg reviewState (.core (.prepare { prep with roleAllowed := false }))
      .invalidTransition reviewState ∧
    ProdRefused cfg reviewState (.core (.prepare
      { prep with input := { prep.input with cards := [(1, 1, 1)] } })) .invalidTransition reviewState :=
  ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

set_option maxRecDepth 8000 in
theorem wrong_runtime_route :
    ProdRefused cfg p (.routeDispatch .postReviewsRuntimePrepare none receipt) .routeDisallowed p ∧
    ProdRefused cfg reviewState (.routeDispatch .postReviewsRuntimeAction none (project prepared))
      .routeDisallowed reviewState ∧
    ProdRefused cfg reviewState (.routeDispatch .postTaskObservation none (project prepared))
      .routeDisallowed reviewState := by
  have step := (core_write_refines prepare_creates_readable_run.2.2.1).2
  refine ⟨refuse_wrong_handler registration_not_receipt.2.2.2.1 ?_,
    refuse_wrong_handler step ?_, refuse_wrong_handler step ?_⟩
  · rintro ⟨_, _, _, eq⟩
    cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) eq
  · rintro (eq | ⟨_, _, _, eq⟩) <;> cases congrArg (fun u => u.control.prepareCount) eq
  · intro eq; cases congrArg (fun u => u.control.prepareCount) eq

private def launchBoard := { (project started).multiTakeover with coord := ⟨1, 1, true⟩ }
private def owned := { project started with multiTakeover := launchBoard }
private def sha : String := "1234567890abcdef1234567890abcdef12345678"
private def report : MemberReport := {commit := sha}
private def failed : GroupObservation := ⟨1, 1, 1, [(1, 2, report)], []⟩
private def denied : Mirrors := fun _ => ⟨0, 0, 0, 0, true, false⟩
private def synced := { owned with multiTakeover := reconcileResult launchBoard owned.roster failed denied }

set_option maxRecDepth 8000 in
set_option maxHeartbeats 3000000 in
private theorem reconcile_ok : CheckedReconcile cfg.control.checkpointParams launchBoard
    owned.roster owned.control failed denied := by
  refine ⟨?_, rfl, by decide, by decide, rfl, ?_, ?_, ?_⟩
  · rw [ServerGroupLease.step_require]; rfl
  · intro m mem _
    change m ∈ [Prefix.boundMember] at mem
    obtain rfl := List.mem_singleton.mp mem
    exact CoordinatorMember.step_block cfg.control.checkpointParams
      ⟨0,0,0,0,false,false⟩ (by simp [CoordinatorMember.Fits])
  · dsimp only
    rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]
    rfl
  · rw [ServerGroupLease.step_writeAfter]; rfl

set_option maxRecDepth 10000 in
set_option maxHeartbeats 5000000 in
theorem pending_delivery_blocks_mirror :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) owned ∧
    UnifiedStep cfg owned synced ∧ entryAllows .postGroupReconcile owned synced ∧
    let v := readView (fromUnified synced 100 (fun _ => 130))
    v.checkpoint = Coordinator.enc ⟨true,2,1,true,1⟩ ∧
    v.mirrors = [(1, CoordinatorMember.enc (denied 1))] ∧
    synced.multiTakeover.members = owned.multiTakeover.members := by
  have lease : UnifiedStep cfg (project started) owned :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady (.same_members rfl)
  exact ⟨startPath.append (.cons lease (.nil _)),
    .reconcile failed denied reconcile_ok liveReady, .inl (.inr ⟨_,failed,denied,reconcile_ok,rfl⟩),
    rfl, rfl, rfl⟩

set_option maxRecDepth 10000 in
set_option maxHeartbeats 4000000 in
theorem local_block_needs_failure :
    step CoordinatorMember.M cfg.control.checkpointParams
      (CoordinatorMember.enc (launchBoard.mirror.entries 1)) ⟨"block", []⟩ =
        some (CoordinatorMember.enc (denied 1)) ∧
    ¬ CheckedReconcile cfg.control.checkpointParams launchBoard owned.roster owned.control
      {failed with rows := [(1, 2, {})]} denied ∧
    (∀ next, ¬ CheckedReconcile cfg.control.checkpointParams launchBoard owned.roster owned.control
      {failed with rows := [(1, 1, report)]} next) ∧
    (∀ next, ¬ CheckedReconcile cfg.control.checkpointParams launchBoard owned.roster owned.control
      {failed with rows := [(2, 1, report)]} next) ∧
    ¬ CheckedReconcile cfg.control.checkpointParams launchBoard owned.roster owned.control
      {failed with expected := 0} denied := by
  refine ⟨CoordinatorMember.step_block _ _ (by unfold CoordinatorMember.Fits; decide), ?_, ?_, ?_, ?_⟩
  · intro h
    have ev := h.verified Prefix.boundMember (by exact List.mem_singleton_self _) rfl
    change some (CoordinatorMember.enc ⟨1,2,2,0,false,false⟩) = some (CoordinatorMember.enc (denied 1)) at ev
    cases ev
  · intro _ h; cases h.snapshot
  · intro _ h; cases h.members
  · intro h
    have ev := h.checkpoint
    dsimp only at ev
    rw [Coordinator.step_reconcile _ _ (by decide) (by decide)] at ev
    cases ev

private def verdict : GitDelivery := ⟨1, "task/1", "v2", sha⟩
private def observation (rev : Nat) : GroupObservation :=
  ⟨1,1,1,[(1,rev,report)],[(verdict,true)]⟩

private def heldBoard := { live.multiTakeover with coord := ⟨1, 1, true⟩ }
private def beforeFirst := { live with multiTakeover := heldBoard }
private def accepted : Mirrors := fun _ => ⟨2,2,2,0,false,false⟩
def afterSubmit := { reviewed with multiTakeover := { reviewed.multiTakeover with
  coord := ⟨1,1,true⟩ } }

theorem submitted_snapshot :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) afterSubmit ∧
    WritesReady afterSubmit.control := by
  have lease : UnifiedStep cfg reviewed afterSubmit :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady (.same_members rfl)
  exact ⟨reached.1.append (.cons submit (.cons lease (.nil _))), liveReady⟩

def submittedProject := publishProject cfg afterSubmit

theorem published_submission :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) submittedProject ∧
    WritesReady submittedProject.control :=
  ⟨submitted_snapshot.1.append (.cons (publish_project_step cfg afterSubmit rfl rfl rfl (by decide))
    (.nil _)), liveReady⟩

set_option maxRecDepth 12000 in
set_option maxHeartbeats 5000000 in
theorem working_delivery_refused :
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) beforeFirst ∧
    unconfirmedExecution live.control Prefix.claimed = false ∧
    CheckedReconcile cfg.control.checkpointParams heldBoard live.roster live.control
      (observation 1) denied ∧
    (∀ next, CheckedReconcile cfg.control.checkpointParams heldBoard live.roster live.control
      (observation 1) next → next 1 = denied 1) ∧
    (reconcileResult heldBoard live.roster (observation 1) denied).mirror.deliveries 1 = none := by
  have lease : UnifiedStep cfg (project p) beforeFirst :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady (.same_members rfl)
  have failedStep := CoordinatorMember.step_block cfg.control.checkpointParams
    ⟨0,0,0,0,false,false⟩ (by simp [CoordinatorMember.Fits])
  refine ⟨reached.1.append (.cons lease (.nil _)), rfl, ?_, ?_, rfl⟩
  · refine ⟨?_, rfl, by decide, by decide, rfl, ?_, ?_, ?_⟩
    · rw [ServerGroupLease.step_require]; rfl
    · intro m mem _
      change m ∈ [Prefix.claimed] at mem
      obtain rfl := List.mem_singleton.mp mem
      exact failedStep
    · dsimp only; rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]; rfl
    · rw [ServerGroupLease.step_writeAfter]; rfl
  · intro next h
    have ev := h.verified Prefix.claimed (by exact List.mem_singleton_self _) rfl
    exact CoordinatorMember.enc_inj (Option.some.inj (ev.symm.trans failedStep))

set_option maxRecDepth 12000 in
set_option maxHeartbeats 7000000 in
theorem first_delivery_verified :
    let mt := afterSubmit.multiTakeover
    let q := observation 2
    let result := reconcileResult mt reviewed.roster q accepted
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true)
      { afterSubmit with multiTakeover := result } ∧
    result.mirror.deliveries 1 = some (1,sha) ∧
    result.mirror.version = 1 ∧
    (∀ next, CheckedReconcile cfg.control.checkpointParams mt reviewed.roster reviewed.control
      { q with checks := [] } next → next 1 = denied 1) ∧
    firstDelivery { MultiTakeoverProgress.reviewSlot 1 .deliver with git := ⟨"","v2"⟩ } q report = false ∧
    firstDelivery { MultiTakeoverProgress.reviewSlot 1 .deliver with git := ⟨"v2","v2"⟩ } q report = false ∧
    commitValid "deadbeef" = false ∧ commitValid "ABCDEF1234567890abcdef1234567890abcdef12" = false ∧
    deliveryAllowed reviewed.control (MultiTakeoverProgress.reviewSlot 1 .deliver)
      {q with checks := [({verdict with taskID := 2},true)]} = false ∧
    deliveryAllowed reviewed.control (MultiTakeoverProgress.reviewSlot 1 .deliver)
      {q with checks := [(verdict,false)]} = false := by
  have lease : UnifiedStep cfg reviewed afterSubmit :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady (.same_members rfl)
  have checked : CheckedReconcile cfg.control.checkpointParams afterSubmit.multiTakeover
      reviewed.roster reviewed.control (observation 2) accepted := by
    refine ⟨?_, rfl, by decide, by decide, rfl, ?_, ?_, ?_⟩
    · rw [ServerGroupLease.step_require]; rfl
    · intro m mem _
      change m ∈ [MultiTakeoverProgress.reviewSlot 1 .deliver] at mem
      obtain rfl := List.mem_singleton.mp mem
      rfl
    · dsimp only; rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]; rfl
    · rw [ServerGroupLease.step_writeAfter]; rfl
  refine ⟨reached.1.append (.cons submit (.cons lease
    (.cons (.reconcile (observation 2) accepted checked liveReady) (.nil _)))),
    rfl,rfl,?_,rfl,rfl,rfl,rfl,rfl,rfl⟩
  intro next h
  have ev := h.verified (MultiTakeoverProgress.reviewSlot 1 .deliver)
    (by exact List.mem_singleton_self _) rfl
  exact CoordinatorMember.enc_inj (Option.some.inj (ev.symm.trans
    (CoordinatorMember.step_block cfg.control.checkpointParams
      ⟨0,0,0,0,false,false⟩ (by simp [CoordinatorMember.Fits]))))

private def renamed : MemberSlot :=
  { MultiTakeoverProgress.reviewSlot 1 .deliver with git := ⟨"task/replacement", "v2"⟩ }

private def differentBranch :=
  { reviewed with multiTakeover := { reviewed.multiTakeover with members := [renamed] } }

private def differentLease :=
  { differentBranch with multiTakeover := { differentBranch.multiTakeover with coord := ⟨1,1,true⟩ } }

/- Identical task ID, generation, revision and commit, different submitted
branch. A successful check on the old branch cannot authorize this write. -/
set_option maxRecDepth 12000 in
set_option maxHeartbeats 6000000 in
theorem stale_branch_blocks_delivery :
    let mt := differentLease.multiTakeover
    let q := observation 2
    let result := reconcileResult mt differentLease.roster q denied
    WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true)
      { differentLease with multiTakeover := result } ∧
    q.rows = observationRows mt q ∧ result.mirror.deliveries 1 = none ∧
    deliveryAllowed differentLease.control renamed q = false ∧
    deliveryAllowed differentLease.control renamed
      {q with checks := [({verdict with branch := renamed.git.branch},true)]} = true ∧
    deliveryAllowed differentLease.control renamed
      {q with checks := [({verdict with branch := renamed.git.branch, target := "old"},true)]} = false ∧
    (∀ next, CheckedReconcile cfg.control.checkpointParams mt differentLease.roster
      differentLease.control q next → next 1 = denied 1) := by
  have lease : UnifiedStep cfg differentBranch differentLease :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady (.same_members rfl)
  have refused := CoordinatorMember.step_block cfg.control.checkpointParams
    ⟨0,0,0,0,false,false⟩ (by simp [CoordinatorMember.Fits])
  have checked : CheckedReconcile cfg.control.checkpointParams differentLease.multiTakeover
      differentLease.roster differentLease.control (observation 2) denied := by
    refine ⟨?_, rfl, by decide, by decide, rfl, ?_, ?_, ?_⟩
    · rw [ServerGroupLease.step_require]; rfl
    · intro m mem _
      change m ∈ [renamed] at mem
      obtain rfl := List.mem_singleton.mp mem
      exact refused
    · dsimp only; rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]; rfl
    · rw [ServerGroupLease.step_writeAfter]; rfl
  refine ⟨reached.1.append (.cons (submitSpec renamed.git (by decide)) (.cons lease
    (.cons (.reconcile (observation 2) denied checked liveReady) (.nil _)))),
    rfl,rfl,rfl,rfl,rfl,?_⟩
  intro next h
  have ev := h.verified renamed (by exact List.mem_singleton_self _) rfl
  exact CoordinatorMember.enc_inj (Option.some.inj (ev.symm.trans refused))

def firstInput : NoteInput := ⟨1,1,101,12,4,"first task",0,0,0,0⟩

set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem requests_by_task :
    let dst := after pair (.note firstInput)
    WorkflowProgress.Path (UnifiedStep cfg) groupSeed (project dst) ∧
    ProdStep cfg pair dst ∧
    execRead .getTaskRequests dst {taskID := 1} =
      .getTaskRequests (.found [⟨some firstInput.visible, firstInput.receipt.original⟩]) ∧
    execRead .getTaskRequests dst {taskID := 2} = .getTaskRequests (.found []) ∧
    execRead .getTaskRequests dst {taskID := 5} = .getTaskRequests .notFound := by
  intro dst
  have ok : evalProdWrite cfg pair (.core (.note firstInput)) = .accepted dst := rfl
  obtain ⟨step,edge⟩ := core_write_refines ok
  exact ⟨pair_reached.1.append (.cons edge (.nil _)),step,rfl,rfl,rfl⟩

private def failedOrder := after both rollback
private def retry := restartOrder (project failedOrder) 1

set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem orders_by_id :
    let dst := applyUnifiedToProd failedOrder none retry .postStartOrders
    WorkflowProgress.Path (UnifiedStep cfg) groupSeed (project dst) ∧
    ProdStep cfg both failedOrder ∧ ProdStep cfg failedOrder dst ∧
    execRead .getStartOrder failedOrder {orderID := 103} = .getStartOrder .notFound ∧
    execRead .getStartOrder dst {orderID := 101} = .getStartOrder (.found ⟨101,1,⟨4,1⟩⟩) ∧
    execRead .getStartOrder dst {orderID := 102} = .getStartOrder (.found ⟨102,2,⟨2,1⟩⟩) ∧
    execRead .getStartOrder dst {orderID := 103} = .getStartOrder (.found ⟨103,1,⟨1,0⟩⟩) ∧
    execRead .getStartOrder dst {taskID := 1} = .getStartOrder .notFound ∧
    ¬ CanReorder cfg.startOrderParams retry.multiTakeover 1 retry.startOrder := by
  have cut := core_write_refines (cfg := cfg) (p := both) (q := failedOrder) (req := rollback) rfl
  have ok : CanReorder cfg.startOrderParams (project failedOrder).multiTakeover 1
      (taskOrder (project failedOrder).control (project failedOrder).startOrder 1) :=
    ⟨.inl rfl, ⟨(project failedOrder).multiTakeover.members[0]'(by decide), .head _, rfl,
      rfl, rfl, rfl, rfl⟩, by rw [StartOrder.step_create]; rfl⟩
  have edge : UnifiedStep cfg (project failedOrder) retry := .reorder 1 ok liveReady
  refine ⟨rollback_isolated.1.append (.cons cut.2 (.cons edge (.nil _))), cut.1,
    .execUnified (request := none) .postStartOrders none edge (.inr ⟨_, 1, ok, rfl⟩)
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl),
    rfl, rfl, rfl, rfl, rfl, ?_⟩
  intro h
  rcases h.terminal with e | e | e <;> cases e

end CoreExamples

def transactionAudited : List Lean.Name := [
  ``ExecutionCommit.sibling_unchanged, ``ExecutionCommit.rollback_restores_todo,
  ``CoreExamples.order_only_rollback_refused, ``ExecutionCommit.preserve, ``ExecutionCommit.recorded, ``OnlyExecutionLedger.claim_frame,
  ``OnlyOrderTxn.slot_frame, ``OnlyExecutionLedger.fence_frame, ``retry_no_rewrite, ``Prefix.bind_at,
  ``CoreExamples.ledger_confirmation, ``CoreExamples.pair_reached, ``CoreExamples.rollback_isolated,
  ``CoreExamples.prepare_creates_readable_run, ``CoreExamples.retry_authenticates_frozen_batch,
  ``CoreExamples.wrong_runtime_route
]

def requestAudited : List Lean.Name := [
  ``DispatchChecks.settled_round_adopted, ``DispatchChecks.stale_receipts_rejected,
  ``DispatchChecks.invalid_card_fields, ``MultiTakeoverProgress.finish_prefix_with,
  ``MultiTakeoverProgress.finish_slot_at, ``MultiTakeoverProgress.reviewGit_valid,
  ``CoreExamples.working_delivery_refused, ``CoreExamples.first_delivery_verified, ``CoreExamples.stale_branch_blocks_delivery,
  ``CoreExamples.orders_by_id, ``CoreExamples.requests_by_task, ``CanReorder.scope, ``CanReorder.inv,
  ``mirror_epoch_not_ahead, ``claim_checkpoint_read,
  ``mirror_change_checked, ``block_requires_evidence,
  ``CoreExamples.pending_delivery_blocks_mirror, ``CoreExamples.local_block_needs_failure,
  ``CoreExamples.live_holder_fences_checkpoint,
  ``Rewrite.rewrite_advances_authority, ``Rewrite.stale_server_snapshot_refused,
  ``Rewrite.stale_remote_snapshot_refused,
  ``detach_removes_id, ``removed_peer_excluded,
  ``detachGroup_inv, ``detachResidual_inv, ``membership_conservation, ``no_detach_preserves_intent,
  ``CoreExamples.task_path_selection, ``absent_peer_stays_out,
  ``Attestation.Valid.preserve, ``Attestation.Valid.recorded, ``witnessInitialUnified_inv,
  ``ledgerAllows, ``ledgerNotRenew, ``core_write_refines, ``core_write_refusal, ``delivery_frame,
  ``removal_requires_unstarted,
  ``CoreExamples.registration_not_receipt, ``CoreExamples.request_confirmation,
  ``CoreExamples.confirmation_cannot_finish, ``CoreExamples.deliveries_do_not_submit,
  ``CoreExamples.ledger_rollback_and_fences,
  ``CoreExamples.ledger_execution_actions, ``CoreExamples.only_unstarted_peers_detach
]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

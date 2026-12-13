import KanderFormal.Proofs.UnifiedWorkflowRewriteWitness
import KanderFormal.Proofs.UnifiedWorkflowMembership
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
    split at ok
    case isFalse => cases ok
    rename_i due
    cases ok
    have rb : RenewBinding m.entry none (project p) m.next :=
      ⟨fun e => (m.notRenew e).elim, fun _ h => by cases h⟩
    exact ⟨.execUnified m.entry none m.transition m.allowed rb due, m.transition⟩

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
      v.roster = some r ∧ r.detached.head? = some (m.taskID, card) ∧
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
private def live := Prefix.running witnessUnifiedConfig true Prefix.claimed
private def p := fromUnified live 100 (fun _ => 130)

def AtFirstClaim : Prop :=
  WorkflowProgress.Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project p) ∧
  ProdWellFormed cfg p

private theorem reached : AtFirstClaim := by
  have path := Prefix.claim_path witnessUnifiedConfig true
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

private def taskOne (action : ExecutionAction) : CoreWrite := .execute ⟨0, 1, 1, 1, action⟩
private def begin : CoreWrite := taskOne (.start 0 true)
private def started := after p begin
private def rollback : CoreWrite := taskOne (.rollback 1 1 true true 0 0)
private def unresolved : CoreWrite := taskOne (.unresolve 1 1 true false)
private def ledger (s : ProdState) : State :=
  ((readView s).executionRecord 1).map (·.ledger) |>.getD []
private def status (s : ProdState) :=
  lookup "status" (ledger s)

set_option maxRecDepth 6000 in
set_option maxHeartbeats 2000000 in
theorem ledger_rollback_and_fences :
    AtFirstClaim ∧ evalProdWrite cfg p (.core begin) = .accepted started ∧
    status started = some (enumV 1) ∧
    evalProdWrite cfg started (.core rollback) = .accepted (after started rollback) ∧
    status (after started rollback) = some (enumV 4) ∧
    lookup "col" (ledger (after started rollback)) = some (enumV 0) ∧
    ProdRefused cfg started (.core (taskOne (.rollback 2 1 true true 0 0))) .invalidTransition started ∧
    ProdRefused cfg started (.core (taskOne (.rollback 1 0 true true 0 0))) .invalidTransition started ∧
    ProdRefused cfg started (.core (taskOne (.rollback 1 1 false true 0 0))) .invalidTransition started ∧
    (project (after started rollback)).multiTakeover.members.map
      (fun m => (m.taskID, m.card.col, m.cardRev, m.claim.held, m.claim.st)) = [(1, 1, 2, false, 4)] ∧
    (readView (after started rollback)).order.st = 4 ∧
    (readView (after started rollback)).launchStatus = .ended ∧
    ProdRefused cfg started (.core (.execute ⟨0, 1, 2, 1, .rollback 1 1 true true 0 0⟩))
      .invalidTransition started ∧
    ProdRefused cfg started (.core (.execute ⟨0, 1, 1, 2, .rollback 1 1 true true 0 0⟩))
      .invalidTransition started ∧
    ProdRefused cfg p (.routeDispatch .postTaskExecution none receipt) .routeDisallowed p := by
  have hs : UnifiedStep cfg (project p) receipt := registration_not_receipt.2.2.2.1
  refine ⟨reached, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, refuse_wrong_handler hs ?_⟩
  intro h
  rcases h with rel | ⟨_, _, _, _, _, eq⟩
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) rel.1
  · cases congrArg (fun u => lookup "otherScopeWrites" u.control.serverReceipt) eq

private def accepts (s : ProdState) (op : ExecutionAction) : Prop :=
  evalProdWrite cfg s (.core (taskOne op)) = .accepted (after s (taskOne op)) ∧
  ledgerOwner op.event = .postTaskExecution

set_option maxRecDepth 6000 in
set_option maxHeartbeats 3000000 in
theorem ledger_execution_actions :
    AtFirstClaim ∧ evalProdWrite cfg p (.core begin) = .accepted started ∧
    ProdRefused cfg started (.core (taskOne (.confirm 1 true false))) .invalidTransition started ∧
    accepts started (.window 1) ∧ accepts started (.session 1) ∧
    accepts started (.workspace 1 1 true true) ∧
    ProdRefused cfg started (.core (taskOne (.workspace 1 1 true false))) .invalidTransition started ∧
    evalProdWrite cfg started (.core unresolved) = .accepted (after started unresolved) ∧
    status (after started unresolved) = some (enumV 3) ∧
    accepts (after started unresolved) (.adopt 1 true true) ∧
    status (after (after started unresolved) (taskOne (.adopt 1 true true))) = some (enumV 2) :=
  ⟨reached, rfl, rfl, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, ⟨rfl, rfl⟩, rfl, rfl, rfl, ⟨rfl, rfl⟩, rfl⟩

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
    .current ⟨Prefix.claimed, List.mem_cons_self, rfl, rfl, rfl⟩
  have a : UnifiedStep cfg u launch :=
    .stepStartOrder (.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩)
      claimed (.inr (.inr ⟨rfl, rfl, rfl⟩)) liveReady
  have b : UnifiedStep cfg launch sent :=
    .stepStartOrder (.childSaveSent rfl rfl rfl rfl)
      claimed (.inr (.inr ⟨rfl, rfl, rfl⟩)) liveReady
  have d : UnifiedStep cfg sent agent :=
    .stepStartOrder (.childStartAgentProcess rfl rfl rfl ⟨rfl, by decide⟩ rfl rfl)
      claimed (.inr (.inr ⟨rfl, rfl, rfl⟩)) liveReady
  have e := (core_write_refines (req := begin) ledger_rollback_and_fences.2.1).2
  exact ⟨fromUnified agent 100 (fun _ => 130),
    reached.1.append (.cons e (.cons a (.cons b (.cons d (.nil _))))), ⟨rfl, rfl⟩, rfl, rfl, rfl, rfl⟩

open DynamicRosterProgress in
private def removal (claimed : Bool) : CoreWrite :=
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

/- A real removal leaves three group rows and transfers the fourth to the
independent claim store. An ordinary group member can still advance. -/
set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem detached_task_claims_independently :
    ∃ q : ProdState, evalProdWrite witnessUnifiedConfig holder (.core (removal false)) = .accepted q ∧
      ProdStep witnessUnifiedConfig holder q ∧
      (project q).residual.slots.map (·.taskID) = ["t1", "t2", "t3"] ∧
      execRead .getTask q {taskID := 4} = .getTask (.found ⟨4,0,false,0,0,1,none,0⟩) ∧
      ∃ s, WorkflowProgress.Path (ProdStep witnessUnifiedConfig) q s ∧
        ProdWellFormed witnessUnifiedConfig s ∧ (readView s).groupMembers = [1,2,3] ∧
        s.taskIndex.rows[3]? = some ⟨4,2,true,1,2,190,1⟩ ∧
        (readView s).taskList.bind (·[3]?) = some ⟨4,2,1,false,1⟩ ∧
        execRead .getTask s {taskID := 4} = .getTask (.found ⟨4,2,true,1,2,1,none,190⟩) ∧
        execRead .getTaskDocument s {taskID := 4, path := "spec.md"} =
          .getTaskDocument (.found ⟨4,"spec.md",1,.spec (some 104)⟩) ∧
        execRead .getTaskExecution s {taskID := 4} =
          .getTaskExecution (.found (⟨4,1,130,false⟩,⟨true,2,1,true⟩,190,none)) ∧
        (publishIndex s).taskIndex.rows = s.taskIndex.rows ∧
        (∃ later, ProdStep witnessUnifiedConfig s later ∧ later.env.now = 190 ∧
         execRead .getTask later {taskID := 4} = .getTask (.found ⟨4,2,true,1,5,1,none,190⟩) ∧
         (readView later).taskList.bind (·[3]?) = some ⟨4,2,1,true,1⟩) ∧
        ∃ v, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) (project q) v ∧
        groupIDs v = [1,2,3] ∧
        (∃ r, v.roster = some r ∧ r.detached = [(4, ⟨2,true,0,false⟩)] ∧
          r.soloClaims = [(4, ⟨true,2,1,true⟩)]) ∧
        (∀ a : Attestation, a.taskID = 4 → ∀ m, ¬a.Valid v.multiTakeover m) ∧
        rosterMemberMap v.multiTakeover.members 4 = none ∧
        (∀ gen, (4,gen) ∉ rosterPairs v.multiTakeover.members) ∧
        v.multiTakeover.members[0]?.map (·.card.col) = some 1 := by
  let q := applyUnifiedToProd holder none
    (match executeCore witnessUnifiedConfig leased (removal false) with
     | some m => m.next
     | none => leased) .postGroupRemoveMember
  have ok : evalProdWrite witnessUnifiedConfig holder (.core (removal false)) = .accepted q := rfl
  let u := project q
  let r : PlanRoster := ⟨1, window, Rework.witnessPlan, ⟨true,2,1,false,0⟩, [], []⟩
  let base := u.roster.getD r
  have hr : u.roster = some base := rfl
  have ready : WritesReady u.control :=
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩
  let todo : CardLifecycle.Card := ⟨1,true,0,false⟩
  let working : CardLifecycle.Card := ⟨2,true,0,false⟩
  let one := { base with detached := [(4,todo)] }
  let two := { one with detached := [(4,working)], soloClaims := [(4, ⟨true,2,1,true⟩)] }
  let t := { u with roster := some one }
  let w := { t with roster := some two }
  have next : UnifiedStep witnessUnifiedConfig u t :=
    .stepDetached false hr (.move 0 4 ⟨0,false,0,false⟩ todo rfl (by decide) rfl
      (by rw [CardLifecycle.step_move]; rfl)) ready
  have claim : UnifiedStep witnessUnifiedConfig t w :=
    .stepDetached true (r := one) rfl (.claim 0 4 todo working ⟨true,2,1,true⟩ rfl
      (by decide) (by decide) rfl (by rw [CardLifecycle.step_move]; rfl)
      (by rw [ServerClaim.step_claim]; rfl)) ready
  let v := { w with multiTakeover := { w.multiTakeover with
    members :=
    setSlot w.multiTakeover.members 0 { initSlot 1 .deliver with card := todo } } }
  have group : UnifiedStep witnessUnifiedConfig w v :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.advanceToTodo (m := initSlot 1 .deliver) (idx := 0) (c' := todo) rfl rfl
        (by rw [CardLifecycle.step_move]; rfl))
      (.inl (by
        intro m mem hd
        rcases MultiTakeoverProgress.mem_setSlot_iff mem with rfl | old
        · cases hd
        · exact ⟨m, old, rfl, hd⟩)) ready
  have path : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u v :=
    .cons next (.cons claim (.cons group (.nil _)))
  obtain ⟨_, denied, snapshot, pairs⟩ := absent_peer_stays_out path (id := 4) (by decide)
  let moved := applyUnifiedToProd q none t .postTaskMove
  let solo := applyUnifiedToProd moved none w .postTaskClaim
  have moveStep : ProdStep witnessUnifiedConfig q moved := by
    have allowed : OnlyDetached false u t :=
      ⟨base,one,hr,.move 0 4 ⟨0,false,0,false⟩ todo rfl (by decide) rfl
        (by rw [CardLifecycle.step_move]; rfl),rfl⟩
    exact .execUnified (request := none) .postTaskMove none next
      (.inr (.inr (.inr (.inr (.inr (.inr allowed))))))
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have soloStep : ProdStep witnessUnifiedConfig moved solo := by
    have allowed : OnlyDetached true t w :=
      ⟨one,two,rfl,.claim 0 4 todo working ⟨true,2,1,true⟩ rfl (by decide) (by decide) rfl
        (by rw [CardLifecycle.step_move]; rfl) (by rw [ServerClaim.step_claim]; rfl),rfl⟩
    exact .execUnified (request := none) .postTaskClaim none claim (.inr (.inl allowed))
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have wf := (prod_step_refines_unified only_unstarted_peers_detach.2.1 (core_write_refines ok).1).1
  have valid := (prod_step_refines_unified (prod_step_refines_unified wf moveStep).1 soloStep).1
  let expired := {w with multiTakeover := {w.multiTakeover with coord := ⟨1,1,false⟩}}
  have boundary : ProdStep witnessUnifiedConfig solo (clockCut solo expired 90) :=
    .tickClock 90 (.expire (.coordinator (g := ⟨1,1,false⟩)
      (by rw [ServerGroupLease.step_expire]; rfl)) (Nat.le_refl 190)
      (.stepMultiTakeover rfl (by intro h; cases h)
        (.expireCoord (by rw [ServerGroupLease.step_expire]; rfl))
        (.inl (fun m mem done => ⟨m,mem,rfl,done⟩)) ready))
  exact ⟨q, ok, (core_write_refines ok).1, rfl, rfl, solo, .cons moveStep (.cons soloStep (.nil _)),
    valid,rfl,rfl,rfl,rfl,rfl,rfl,rfl,⟨_,boundary,rfl,rfl,rfl⟩,v, path, rfl,
    ⟨two,rfl,rfl,rfl⟩, denied, snapshot, pairs, rfl⟩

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
private def undo := ExecutionAction.rollback 1 1 true true 0 0

def activePair : UnifiedState :=
  { groupOpen with
    control := putOrder groupOpen.control 2 Prefix.order
    multiTakeover := { groupOpen.multiTakeover with
      members := [Prefix.claimed, { Prefix.claimed with taskID := 2 },
        initSlot 3 .cancel, initSlot 4 .deliver] }
    startOrder := Prefix.order
    workerReq := { WorkerRequestProgress.initJoint with claim := Prefix.claimed.claim } }

def pair := fromUnified activePair 100 (fun _ => 130)
def both := after (after pair begin) secondStart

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
      workerReqInv := WorkerRequestProgress.init_joint_inv _ _ _ _ }
  have order := Prefix.local_path_from witnessUnifiedConfig groupOpen ready
    (.current ⟨initSlot 1 .deliver, rfl, rfl, rfl⟩)
    (.current ⟨initSlot 1 .deliver, List.mem_cons_self, rfl, rfl, rfl⟩)
  let once := { groupOpen with startOrder := Prefix.order, workerReq := { WorkerRequestProgress.initJoint with claim := Prefix.claimed.claim } }
  have order2 := Prefix.linked_path_from witnessUnifiedConfig once 2 (by decide) rfl
    (.current ⟨initSlot 2 .deliver, List.mem_cons_of_mem _ List.mem_cons_self, rfl, rfl, rfl⟩) ready
  let first := initSlot 1 .deliver
  let second := initSlot 2 .deliver
  let todo1 := { first with card := ⟨1, true, 0, false⟩ }
  let todo2 := { second with card := ⟨1, true, 0, false⟩ }
  let state := fun m n => { activePair with multiTakeover := { groupOpen.multiTakeover with
    members := [m, n, initSlot 3 .cancel, initSlot 4 .deliver] } }
  have move : ∀ m n x y, MultiTakeoverStep (state m n).multiTakeover (state x y).multiTakeover →
      x.card.col ≠ 4 → y.card.col ≠ 4 → UnifiedStep cfg (state m n) (state x y) := by
    intro m n x y step hx hy
    refine .stepMultiTakeover rfl (by intro h; cases h) step (.inl ?_) ready
    intro slot member done
    change slot ∈ [x,y,initSlot 3 .cancel,initSlot 4 .deliver] at member
    simp at member
    rcases member with rfl | rfl | rfl | rfl <;> contradiction
  have a := move first second todo1 second
    (.advanceToTodo (idx := 0) (m := first) (c' := todo1.card) rfl rfl rfl) (by decide) (by decide)
  have b := move todo1 second Prefix.claimed second
    (.claimMember (idx := 0) (m := todo1) (c' := Prefix.claimed.card)
      (cl' := Prefix.claimed.claim) rfl rfl rfl rfl) (by decide) (by decide)
  have c := move Prefix.claimed second Prefix.claimed todo2
    (.advanceToTodo (idx := 1) (m := second) (c' := todo2.card) rfl rfl rfl) (by decide) (by decide)
  have d := move Prefix.claimed todo2 Prefix.claimed { Prefix.claimed with taskID := 2 }
    (.claimMember (idx := 1) (m := todo2) (c' := Prefix.claimed.card)
      (cl' := Prefix.claimed.claim) rfl rfl rfl rfl) (by decide) (by decide)
  have path : WorkflowProgress.Path (UnifiedStep cfg) groupSeed activePair :=
    ((boot.append order).append order2).append (.cons a (.cons b (.cons c (.cons d (.nil _)))))
  exact ⟨path, fromUnified_wf (unified_safety_invariants path initial).1 _ _⟩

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
    ProdRefused cfg both (.core (ticket 0 2 undo)) .invalidTransition both ∧
    ProdRefused cfg both (.core (ticket 1 1 undo)) .invalidTransition both ∧
    evalProdWrite cfg both (.core rollback) = .accepted (after both rollback) ∧
    (snapshot (after both rollback)).take 2 = [(1,1,2,false,1,4), (2,2,1,true,1,2)] ∧
    ledgerStatus (after both rollback) 1 = some (enumV 4) ∧
    ledgerStatus (after both rollback) 2 = some (enumV 1) ∧
    (readView (after both rollback)).order.st = 4 ∧
    evalProdWrite cfg both (.core (ticket 1 2 undo)) = .accepted (after both (ticket 1 2 undo)) ∧
    (snapshot (after both (ticket 1 2 undo))).take 2 = [(1,2,1,true,1,2), (2,1,2,false,1,4)] ∧
    ledgerStatus (after both (ticket 1 2 undo)) 1 = some (enumV 1) ∧
    ledgerStatus (after both (ticket 1 2 undo)) 2 = some (enumV 4) ∧
    (readView (after both (ticket 1 2 undo))).order.st = 2 ∧
    ProdRefused cfg (after both rollback) (.core rollback) .invalidTransition (after both rollback) := by
  have first := core_write_refines (cfg := cfg) (p := pair) (q := after pair begin) (req := begin) rfl
  have second := core_write_refines (cfg := cfg) (p := after pair begin) (q := both) (req := secondStart) rfl
  have wf := (prod_step_refines_unified (prod_step_refines_unified pair_reached.2 first.1).1 second.1).1
  exact ⟨pair_reached.1.append (.cons first.2 (.cons second.2 (.nil _))), wf,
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
  · rintro (⟨_, done⟩ | unbound | ⟨same, _⟩)
    · cases done
    · cases unbound
    · cases same
  · intro eq; cases congrArg (fun s => s.startOrder.ord.st) eq

private def beforeReview := Prefix.running witnessUnifiedConfig false Prefix.claimed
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
        rfl (by rw [ServerDelivery.step_publish]; rfl) (by decide)) (.inl ?_) liveReady
    intro m mem done
    obtain rfl := List.mem_singleton.mp mem
    cases done
  have path := (Prefix.claim_path witnessUnifiedConfig false).append (.cons step (.nil _))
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
    ProdRefused cfg reviewState (.core (.prepare { prep with roleAllowed := false }))
      .invalidTransition reviewState ∧
    ProdRefused cfg reviewState (.core (.prepare
      { prep with input := { prep.input with cards := [(1, 1, 1)] } })) .invalidTransition reviewState :=
  ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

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

private def heldBoard := { (project started).multiTakeover with coord := ⟨1, 1, true⟩ }
private def owned := { project started with multiTakeover := heldBoard }
private def sha : String := "1234567890abcdef1234567890abcdef12345678"
private def report : MemberReport := {commit := sha}
private def failed : GroupObservation := ⟨1, 1, 1, [(1, 1, report)], []⟩
private def denied : Mirrors := fun _ => ⟨0, 0, 0, 0, true, false⟩
private def synced := { owned with multiTakeover := reconcileResult heldBoard owned.roster failed denied }

set_option maxRecDepth 8000 in
set_option maxHeartbeats 3000000 in
private theorem reconcile_ok : CheckedReconcile cfg.control.checkpointParams heldBoard
    owned.roster owned.control failed denied := by
  refine ⟨?_, rfl, by decide, by decide, rfl, ?_, ?_, ?_⟩
  · rw [ServerGroupLease.step_require]; rfl
  · intro m mem _
    change m ∈ [Prefix.claimed] at mem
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
  have start := (core_write_refines (req := begin) ledger_rollback_and_fences.2.1).2
  have lease : UnifiedStep cfg (project started) owned :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady
  exact ⟨reached.1.append (.cons start (.cons lease (.nil _))),
    .reconcile failed denied reconcile_ok liveReady, .inl (.inr ⟨_,failed,denied,reconcile_ok,rfl⟩),
    rfl, rfl, rfl⟩

set_option maxRecDepth 10000 in
set_option maxHeartbeats 4000000 in
theorem local_block_needs_failure :
    step CoordinatorMember.M cfg.control.checkpointParams
      (CoordinatorMember.enc (heldBoard.mirror.entries 1)) ⟨"block", []⟩ =
        some (CoordinatorMember.enc (denied 1)) ∧
    ¬ CheckedReconcile cfg.control.checkpointParams heldBoard owned.roster owned.control
      {failed with rows := [(1, 1, {})]} denied ∧
    (∀ next, ¬ CheckedReconcile cfg.control.checkpointParams heldBoard owned.roster owned.control
      {failed with rows := [(1, 2, report)]} next) ∧
    (∀ next, ¬ CheckedReconcile cfg.control.checkpointParams heldBoard owned.roster owned.control
      {failed with rows := [(2, 1, report)]} next) ∧
    ¬ CheckedReconcile cfg.control.checkpointParams heldBoard owned.roster owned.control
      {failed with expected := 0} denied := by
  refine ⟨CoordinatorMember.step_block _ _ (by unfold CoordinatorMember.Fits; decide), ?_, ?_, ?_, ?_⟩
  · intro h
    have ev := h.verified Prefix.claimed (by exact List.mem_singleton_self _) rfl
    change some (CoordinatorMember.enc ⟨1,1,1,0,false,false⟩) = some (CoordinatorMember.enc (denied 1)) at ev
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

private def beforeFirst := { live with multiTakeover := heldBoard }
private def accepted : Mirrors := fun _ => ⟨2,2,2,0,false,false⟩
private def afterSubmit := { reviewed with multiTakeover := { reviewed.multiTakeover with
  coord := ⟨1,1,true⟩ } }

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
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady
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
    firstDelivery ⟨"", "v2", "", none⟩ (MultiTakeoverProgress.reviewSlot 1 .deliver) q report = false ∧
    firstDelivery ⟨"v2", "v2", "", none⟩ (MultiTakeoverProgress.reviewSlot 1 .deliver) q report = false ∧
    commitValid "deadbeef" = false ∧ commitValid "ABCDEF1234567890abcdef1234567890abcdef12" = false ∧
    deliveryAllowed reviewed.control (MultiTakeoverProgress.reviewSlot 1 .deliver)
      {q with checks := [({verdict with taskID := 2},true)]} = false ∧
    deliveryAllowed reviewed.control (MultiTakeoverProgress.reviewSlot 1 .deliver)
      {q with checks := [(verdict,false)]} = false := by
  have lease : UnifiedStep cfg reviewed afterSubmit :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.claimCoord 0 true true (by rw [ServerGroupLease.step_claim]; rfl))
      (.inl fun m mem hd => ⟨m, mem, rfl, hd⟩) liveReady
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

end CoreExamples

def transactionAudited : List Lean.Name := [
  ``ExecutionCommit.sibling_unchanged, ``ExecutionCommit.rollback_restores_todo,
  ``CoreExamples.order_only_rollback_refused, ``ExecutionCommit.preserve, ``ExecutionCommit.recorded, ``OnlyExecutionLedger.claim_frame,
  ``OnlyExecutionLedger.fence_frame, ``retry_no_rewrite, ``Prefix.local_path_from,
  ``CoreExamples.ledger_confirmation, ``CoreExamples.pair_reached, ``CoreExamples.rollback_isolated,
  ``CoreExamples.prepare_creates_readable_run, ``CoreExamples.retry_authenticates_frozen_batch,
  ``CoreExamples.wrong_runtime_route
]

def requestAudited : List Lean.Name := [
  ``CoreExamples.working_delivery_refused, ``CoreExamples.first_delivery_verified,
  ``mirror_epoch_not_ahead, ``claim_checkpoint_read,
  ``mirror_change_checked, ``block_requires_evidence,
  ``CoreExamples.pending_delivery_blocks_mirror, ``CoreExamples.local_block_needs_failure,
  ``CoreExamples.live_holder_fences_checkpoint,
  ``Rewrite.rewrite_advances_authority, ``Rewrite.stale_server_snapshot_refused,
  ``Rewrite.stale_remote_snapshot_refused,
  ``detach_removes_id, ``removed_peer_excluded,
  ``detachGroup_inv, ``detachResidual_inv, ``membership_conservation, ``no_detach_preserves_intent,
  ``CoreExamples.task_path_selection, ``absent_peer_stays_out, ``CoreExamples.detached_task_claims_independently,
  ``Attestation.Valid.preserve, ``Attestation.Valid.recorded, ``witnessInitialUnified_inv,
  ``ledgerAllows, ``ledgerNotRenew, ``core_write_refines, ``core_write_refusal, ``delivery_frame,
  ``removal_requires_unstarted,
  ``CoreExamples.registration_not_receipt, ``CoreExamples.request_confirmation,
  ``CoreExamples.confirmation_cannot_finish, ``CoreExamples.deliveries_do_not_submit,
  ``CoreExamples.ledger_rollback_and_fences,
  ``CoreExamples.ledger_execution_actions, ``CoreExamples.only_unstarted_peers_detach
]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

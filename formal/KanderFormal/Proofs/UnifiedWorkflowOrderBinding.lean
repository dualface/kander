import KanderFormal.Proofs.UnifiedWorkflowModel

namespace KanderFormal.Proofs.UnifiedWorkflow.Prefix
open KanderFormal MultiTakeoverModel

set_option maxRecDepth 8000
set_option maxHeartbeats 2000000

def first : ServerClaim.Cl := ⟨true, 2, 1, true⟩
def todoAt (id : Nat) := { initSlot id .deliver with card := ⟨1, true, 0, false⟩ }
def claimed : MemberSlot := { todoAt 1 with card := ⟨2, true, 0, false⟩, claim := first }

def boundMember := {claimed with cardRev := claimed.cardRev + 1}

open StartOrderWorkerProgress
def order : JointState :=
  { initJoint with
    ord := ⟨2, 1⟩, inTaskGroup := true, hostOnline := true, workerKnown := true, child := .fresh, allocation := .ready
    receipt := .claimPending, claimKeyFrozen := true, claim := first, execRecord := .pending
    receiptGen := 1 }


def frozenOrder : JointState :=
  {order with ord := ⟨2,0⟩, claim := initJoint.claim, execRecord := .absent, receiptGen := 0}

def pendingRecord : ExecutionRecord :=
  (runLedger (fun _ => 8) true ⟨0,1,1,1,.start 1 true⟩ boundMember none).getD ⟨0,0,false,[],none⟩

def install (u : UnifiedState) (id : Nat) (s : JointState) :=
  {u with control := putOrder u.control id s, startOrder := putFocus u.control u.startOrder id s}

def boundAt (u : UnifiedState) (idx id : Nat) :=
  { install u id order with
    multiTakeover := {u.multiTakeover with members := u.multiTakeover.members.set idx {boundMember with taskID := id}}
    control := {putOrder u.control id order with
      execution := fun k => if k = id then some pendingRecord else u.control.execution k} }

private theorem prepare_path (cfg : UnifiedConfig) (atOrder : JointState → UnifiedState)
    (lift : ∀ {s t}, JointStep cfg.startOrderParams cfg.startOrderAuth s t → OrderFrame s t →
      s.claim = initJoint.claim → UnifiedStep cfg (atOrder s) (atOrder t)) :
    WorkflowProgress.Path (UnifiedStep cfg) (atOrder initJoint) (atOrder frozenOrder) := by
  let a := cfg.startOrderAuth
  let s1 := { initJoint with ord := ⟨1, 0⟩, inTaskGroup := true }
  have e1 : JointStep cfg.startOrderParams a initJoint s1 :=
    .createOrder true (by rw [StartOrder.step_create]; rfl) (by simp [initJoint])
  let s2 := { s1 with ord := ⟨2, 0⟩, hostOnline := true, workerKnown := true, workerQueued := true }
  have e2 : JointStep cfg.startOrderParams a s1 s2 :=
    .workerAcceptAndQueue
      (wg1 := { wgZero with takeAction := 1 }) (wg2 := { wgZero with takeAction := 1, queueAction := 1 })
      (by rw [WorkerGuards.hostTakeOrder_spec cfg.startOrderParams wgZero true 0 (by decide)]; rfl) rfl
      (by rw [StartOrder.step_accept]; rfl)
      (by rw [WorkerGuards.hostQueueOrder_spec]; rfl) rfl rfl
  let s3 := { s2 with workerQueued := false, child := .fresh, receipt := .prepared }
  have e3 : JointStep cfg.startOrderParams a s2 s3 :=
    .workerSpawnChild true rfl rfl (wg1 := { wgZero with runAction := 0 })
      (by rw [WorkerGuards.hostRunPrecheck_spec]; rfl) rfl
  let alloc := { s3 with allocation := .allocating }
  let ready := { alloc with allocation := .ready }
  let frozen := { ready with receipt := .claimPending, claimKeyFrozen := true }
  have e4 : JointStep cfg.startOrderParams a s3 alloc := .childBeginAllocate rfl rfl rfl
  have e5 : JointStep cfg.startOrderParams a alloc ready := .childSessionReady rfl rfl rfl
  have e6 : JointStep cfg.startOrderParams a ready frozen := .childFreezeClaimRequest rfl rfl (by intro h; cases h) rfl

  exact .cons (lift e1 (.inl ⟨rfl,rfl,rfl,rfl⟩) rfl)
    (.cons (lift e2 (.inl ⟨rfl,rfl,rfl,rfl⟩) rfl)
    (.cons (lift e3 (.inr ⟨rfl,rfl,rfl⟩) rfl)
    (.cons (lift e4 (.inr ⟨rfl,rfl,rfl⟩) rfl)
    (.cons (lift e5 (.inr ⟨rfl,rfl,rfl⟩) rfl)
    (.cons (lift e6 (.inr ⟨rfl,rfl,rfl⟩) rfl) (.nil _))))))

theorem bind_at (cfg : UnifiedConfig) (u : UnifiedState) (idx id : Nat)
    (room : 1 ≤ cfg.startOrderParams "maxGen") (params : cfg.control.ledgerParams = fun _ => 8)
    (slot : u.multiTakeover.members[idx]? = some (todoAt id))
    (gen : 1 ≤ u.multiTakeover.bounds.maxClaimGen)
    (empty : taskOrder u.control u.startOrder id = initJoint)
    (prior : u.control.execution id = none) (noIssue : u.issueSys = none) (ready : WritesReady u.control) :
    WorkflowProgress.Path (UnifiedStep cfg) u (boundAt u idx id) := by
  let fill := install u id
  have own : OrderClaim u.multiTakeover id initJoint.claim :=
    .current ⟨todoAt id, List.mem_of_getElem? slot, rfl, rfl, rfl⟩
  have start : fill initJoint = u := by
    have same : (putOrder u.control id initJoint).otherOrders = u.control.otherOrders := by
      funext k
      dsimp only [putOrder]
      split
      · rename_i h; rw [h.1]; simpa [taskOrder, h.2] using empty.symm
      rfl
    have focus : putFocus u.control u.startOrder id initJoint = u.startOrder := by
      unfold putFocus; split
      · rename_i h; simpa [taskOrder, h] using empty.symm
      rfl
    unfold fill install putOrder
    unfold putOrder at same
    dsimp only at same
    rw [same, focus]
  have here : ∀ s, taskOrder (fill s).control (fill s).startOrder id = s := by
    intro s; exact (read_written_order u.control u.startOrder id id s).trans (ite_eq_left rfl)
  have path : WorkflowProgress.Path (UnifiedStep cfg) (fill initJoint) (fill frozenOrder) := by
    apply prepare_path
    intro s t step frame cl
    by_cases primary : id = u.control.orderTask
    · have eq : (fill s).startOrder = s := by simp [fill, install, putFocus, primary]
      have edge := UnifiedStep.stepStartOrder (cfg := cfg) (u := fill s) (so' := t)
        (by rw [eq]; exact step) (by rw [eq, cl]; exact primary ▸ own)
        (by unfold OrderWritable; rw [eq]; exact frame) ready
      have control : (fill s).control = (fill t).control := by simp [fill, install, putOrder, primary]
      exact (show {fill s with startOrder := t} = fill t from by
        change {u with control := (fill s).control, startOrder := t} = _
        rw [control]; simp [fill, install, putFocus, primary]) ▸ edge
    · have eq : (fill s).control.otherOrders id = s := by simp [fill, install, putOrder, primary]
      have edge := UnifiedStep.stepLinkedOrder (cfg := cfg) (u := fill s) id (next := t)
        primary (by rw [eq]; exact step) (by rw [eq, cl]; exact own) (by rw [eq]; exact frame) ready
      have update : (putOrder (fill s).control id t).otherOrders = (fill t).control.otherOrders := by
        funext k; by_cases h : k = id <;> simp [fill, install, putOrder, h, primary]
      have changeState : {fill s with control := putOrder (fill s).control id t} = fill t := by
        change {u with startOrder := (fill s).startOrder, control := {u.control with
          otherOrders := (putOrder (fill s).control id t).otherOrders}} = _
        rw [update]; simp [fill, install, putFocus, primary, putOrder]
      rw [changeState] at edge
      exact edge
  rw [start] at path
  let a := fill frozenOrder
  let x : OrderTxn cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
      a.multiTakeover a.control a.startOrder id := {
    kind := .bind, index := idx, before := todoAt id, after := {boundMember with taskID := id}
    next := order, record := pendingRecord, slot := slot, identity := rfl, key := rfl
    revision := rfl, releaseGen := by intro h; cases h
    notDone := by change (2 : Nat) ≠ 4; decide
    scope := by rw [here]; exact own
    service := .claimMember true (idx := idx) (m := todoAt id) (c' := claimed.card) (cl' := first)
      slot rfl rfl (by rw [ServerClaim.step_claim]; simp [todoAt, initSlot, MultiBounds.claimParams, first, gen, a, fill, install])
    order := by
      rw [here]
      exact .childClaimBindOnServer (cl' := first) (ord' := ⟨2,1⟩) rfl rfl rfl rfl
        (by rw [ServerClaim.step_claim]; simp [orderSource, frozenOrder, initJoint, first, room])
        (by rw [StartOrder.step_claim]; simp [orderSource, frozenOrder, first, room])
    effect := by
      rw [here]
      refine .bind rfl rfl rfl ⟨rfl,rfl,rfl,rfl,rfl⟩ rfl ⟨rfl, by decide⟩ rfl 1 ?_ rfl rfl rfl rfl rfl rfl
      rw [params, show a.control.execution id = none from prior]
      rfl }
  have edge : UnifiedStep cfg a (applyTxn a id x) := .orderTxn id x noIssue ready (by intro h; cases h)
  have eq : (putOrder a.control id order).otherOrders = (putOrder u.control id order).otherOrders := by
    funext k; by_cases key : k = id <;> by_cases other : id = u.control.orderTask <;> simp [a, fill, install, putOrder, key, other]
  have endEq : applyTxn a id x = boundAt u idx id := by
    have focus : putFocus a.control a.startOrder id order = putFocus u.control u.startOrder id order := by
      by_cases h : id = u.control.orderTask <;> simp [a, fill, install, putOrder, putFocus, h]
    change {u with
      multiTakeover := (boundAt u idx id).multiTakeover,
      control := {(boundAt u idx id).control with otherOrders := (putOrder a.control id order).otherOrders},
      startOrder := putFocus a.control a.startOrder id order} = _
    rw [focus,eq]
    rfl
  rw [endEq] at edge
  exact path.append (.cons edge (.nil _))

end KanderFormal.Proofs.UnifiedWorkflow.Prefix

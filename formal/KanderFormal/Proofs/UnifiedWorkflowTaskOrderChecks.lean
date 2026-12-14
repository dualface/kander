import KanderFormal.Proofs.UnifiedWorkflowProdRequests
import KanderFormal.Proofs.UnifiedWorkflowRouteLifts

/-! Two active orders with the same generation and an independent,
working task with no prior plan or batch. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow MultiTakeoverModel StartOrderWorkerProgress

theorem commit_updates_own_order {pm auth} (s : UnifiedState) (r : ExecutionRequest)
    (x : ExecutionCommit pm auth s.multiTakeover (taskOrder s.control s.startOrder r.taskID) r)
    (id : Nat) :
    taskOrder (x.apply s).control (x.apply s).startOrder id =
      if id = r.taskID then x.order.next else taskOrder s.control s.startOrder id :=
  read_written_order s.control s.startOrder r.taskID id x.order.next

/-- The pending ledger and launch fence refer to the published working card.
A verified release changes the execution record without rewriting that card. -/
theorem order_revision_fence {lp pm auth mt c f id} (x : OrderTxn lp pm auth mt c f id) :
    (x.kind = .bind → x.after.cardRev = x.before.cardRev + 1 ∧
      x.record.launchRevision = x.after.cardRev ∧ revisionOf x.record.ledger = x.after.cardRev ∧
      lookup "recRev" x.record.ledger = some (natV x.after.cardRev)) ∧
    (x.kind = .release → x.after.cardRev = x.before.cardRev) := by
  constructor
  · intro k
    have e := x.effect
    rw [k] at e
    cases e with
    | bind _ _ _ _ _ _ _ _ _ launch published recorded =>
      exact ⟨by rw [x.revision, k]; rfl, launch, published, recorded⟩
  · intro k; rw [x.revision, k]; rfl

/-- The persisted task, execution and order are projections of one accepted
transaction. Every other task retains both records, even at the same generation. -/
theorem order_txn_persists_together {lp pm auth id} (p : ProdState)
    (x : OrderTxn lp pm auth (project p).multiTakeover (project p).control (project p).startOrder id) :
    let route := match x.kind with
      | .bind => ProdWriteEntry.postTaskClaim
      | .release => .postTaskExecution
      | .takeover _ => .postTaskTakeover
    let dst := applyUnifiedToProd p none (applyTxn (project p) id x) route
    dst.controlFiles.multiTakeover.members[x.index]? = some x.after ∧
    dst.controlFiles.control.execution id = some x.record ∧
    taskOrder dst.controlFiles.control dst.localJournals.startOrder id = x.next ∧
    x.after.claim = x.next.claim ∧
    ∀ k, k ≠ id →
      dst.controlFiles.control.execution k = p.controlFiles.control.execution k ∧
      taskOrder dst.controlFiles.control dst.localJournals.startOrder k =
        taskOrder p.controlFiles.control p.localJournals.startOrder k := by
  intro route dst
  have written (k : Nat) :
      taskOrder dst.controlFiles.control dst.localJournals.startOrder k =
        if k = id then x.next else taskOrder p.controlFiles.control p.localJournals.startOrder k :=
    read_written_order (project p).control (project p).startOrder id k x.next
  refine ⟨?_, ?_, by rw [written, ite_eq_left rfl], ?_, ?_⟩
  · exact List.getElem?_set_self (List.getElem?_eq_some_iff.mp x.slot).1
  · change (if id = id then some x.record else _) = _
    rw [ite_eq_left rfl]
  · have e := x.effect
    generalize x.kind = kind at e
    cases e with
    | bind _ _ _ _ same => exact same
    | release _ _ _ _ same => exact same
    | takeover _ _ _ _ same => exact same
  · intro k ne
    rw [written, ite_eq_right ne]
    exact ⟨ite_eq_right ne, rfl⟩

theorem bound_order_settlement {pm auth mt s} {q : ExecutionRequest} {m : MemberSlot}
    {slot : mt.members[q.index]? = some m} {id : m.taskID = q.taskID}
    {result : OrderResult pm auth mt s q.taskID}
    (h : settleOrder pm auth mt s q m slot id = some result)
    (accepted : s.ord.st = 2) (bound : s.ord.bgen = q.generation) :
    (q.action.undo = true → result.next.ord.st = 4 ∧ result.next.execRecord = .ended) ∧
    (q.action.confirming = true → result.next.ord.st = 3 ∧ result.next.execRecord = .confirmed) := by
  unfold settleOrder at h
  simp only [accepted, bound, Nat.reduceEqDiff, ne_eq, not_true_eq_false, or_self, ↓reduceDIte,
    Nat.not_succ_le_self] at h
  split at h
  · split at h
    · rename_i undo
      split at h
      · cases h
        exact ⟨fun _ => ⟨rfl,rfl⟩, by
          intro confirm; cases eq : q.action <;> rw [eq] at confirm undo <;> contradiction⟩
      · cases h
    · rename_i noUndo
      split at h
      · split at h
        · cases h; exact ⟨fun h => (noUndo h).elim, fun _ => ⟨rfl,rfl⟩⟩
        · cases h
      · rename_i noConfirm
        exact ⟨fun h => (noUndo h).elim, fun h => (noConfirm h).elim⟩
  · cases h

namespace TaskOrderChecks

private def cfg := Prefix.config witnessUnifiedConfig
private def both := CoreExamples.both
private def rollback (i id : Nat) : CoreWrite := .execute ⟨i, id, 1, 1, .rollback 1 2 true true 0 0⟩
private def confirm (i id : Nat) : CoreWrite := .execute ⟨i, id, 1, 1, .confirm 1 true false⟩
private def observe (s : ProdState) (id : Nat) : Option (Nat × Nat × ExecRecordStatus × Bool) :=
  match execRead .getStartOrder s {orderID := 100 + id},
      execRead .getTaskExecutionRecord s {taskID := id} with
  | .getStartOrder (.found o), .getTaskExecutionRecord (.found (r, status)) =>
    if o.taskID = id then some (o.order.st, o.order.bgen, status, r.boundOrder) else none
  | _, _ => none

set_option maxRecDepth 10000
set_option maxHeartbeats 700000

theorem claim_revision_checked :
    let start := fun expected => startBoundLedger (fun _ => 8) expected 0 1 1
      (Prefix.todoAt 1) Prefix.boundMember none
    start 0 = some Prefix.pendingRecord ∧ start 1 = some Prefix.pendingRecord ∧
    start 2 = none :=
  ⟨rfl, rfl, rfl⟩

theorem successor_revision_required :
    WorkflowProgress.Path (UnifiedStep cfg) CoreExamples.groupSeed (project both) ∧
    ((project both).multiTakeover.members[1]?.map (·.cardRev)) = some 2 ∧
    ((readView both).executionRecord 2).map (fun x =>
      (x.launchRevision, revisionOf x.ledger, lookup "recRev" x.ledger)) = some (2,2,some (natV 2)) ∧
    ProdRefused cfg both (.core (.execute ⟨1,2,1,1,.rollback 1 1 true true 0 0⟩)) .invalidTransition both ∧
    evalProdWrite cfg both (.core (rollback 1 2)) = .accepted (CoreExamples.after both (rollback 1 2)) :=
  ⟨CoreExamples.pair_reached.1, rfl, rfl, rfl, rfl⟩

theorem both_orders_bound :
    WorkflowProgress.Path (UnifiedStep cfg) CoreExamples.groupSeed (project both) ∧
    ProdWellFormed cfg both ∧
    observe both 1 = some (2,1,.pending,true) ∧ observe both 2 = some (2,1,.pending,true) ∧
    observe both 3 = none ∧
    evalProdWrite cfg both (.core (rollback 0 1)) = .accepted (CoreExamples.after both (rollback 0 1)) ∧
    observe (CoreExamples.after both (rollback 0 1)) 1 = some (4,1,.ended,true) ∧
    observe (CoreExamples.after both (rollback 0 1)) 2 = some (2,1,.pending,true) ∧
    evalProdWrite cfg both (.core (rollback 1 2)) = .accepted (CoreExamples.after both (rollback 1 2)) ∧
    observe (CoreExamples.after both (rollback 1 2)) 1 = some (2,1,.pending,true) ∧
    observe (CoreExamples.after both (rollback 1 2)) 2 = some (4,1,.ended,true) ∧
    ProdRefused cfg both (.core (.execute ⟨1, 2, 2, 2, .rollback 1 2 true true 0 0⟩))
      .invalidTransition both ∧
    ProdRefused cfg both (.core (confirm 1 2)) .invalidTransition both :=
  ⟨CoreExamples.rollback_isolated.1, CoreExamples.rollback_isolated.2.1,
    rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private def u : UnifiedState := project both
private def launch := { Prefix.order with receipt := .launching }
private def sent := { launch with commandSent := true }
private def running := { sent with agentStartedCount := 1 }
private def v := {u with control := putOrder u.control 2 launch}
private def w := {v with control := putOrder v.control 2 sent}
private def z := {w with control := putOrder w.control 2 running}

private def agent := fromUnified z 100 (fun _ => 130)

private theorem process_started :
    WorkflowProgress.Path (UnifiedStep cfg) CoreExamples.groupSeed (project agent) ∧
    ProdWellFormed cfg agent := by
  have live : OrderClaim u.multiTakeover 2 Prefix.boundMember.claim :=
    .current ⟨{Prefix.boundMember with taskID := 2}, List.mem_cons_of_mem _ List.mem_cons_self, rfl, rfl, rfl⟩
  have ready : WritesReady u.control :=
    ⟨servingControlPlane_ready witnessUnifiedConfig.control 0 (fun _ => 10),
     servingControlPlane_policyBindingReady witnessUnifiedConfig.control 0 (fun _ => 10)⟩
  have a : UnifiedStep cfg u v := .stepLinkedOrder 2 (next := launch) (by decide)
    (.childSaveLaunchingReceipt rfl rfl rfl ⟨rfl, by decide⟩) live (.inr ⟨rfl,rfl,rfl⟩) ready
  have b : UnifiedStep cfg v w := .stepLinkedOrder 2 (next := sent) (by decide)
    (.childSaveSent rfl rfl rfl rfl) live (.inr ⟨rfl,rfl,rfl⟩) ready
  have c : UnifiedStep cfg w z := .stepLinkedOrder 2 (next := running) (by decide)
    (.childStartAgentProcess rfl rfl rfl ⟨rfl, by decide⟩ rfl rfl) live (.inr ⟨rfl,rfl,rfl⟩) ready
  have path : WorkflowProgress.Path (UnifiedStep cfg) u z := .cons a (.cons b (.cons c (.nil _)))
  have inv := (unified_safety_invariants path both_orders_bound.2.1.unifiedInv).1
  exact ⟨both_orders_bound.1.append path, fromUnified_wf inv _ _⟩

/-- A sibling's process is started and confirmed, and then the first
task rolls back. The second order stays started across the rollback. -/
theorem confirm_second_then_rollback_first :
    ∃ s, WorkflowProgress.Path (UnifiedStep cfg) CoreExamples.groupSeed (project s) ∧
      ProdWellFormed cfg s ∧
      evalProdWrite cfg s (.core (confirm 1 2)) = .accepted (CoreExamples.after s (confirm 1 2)) ∧
      ProdRefused cfg s (.core (confirm 0 1)) .invalidTransition s ∧
      let confirmed := CoreExamples.after s (confirm 1 2)
      observe confirmed 1 = some (2,1,.pending,true) ∧ observe confirmed 2 = some (3,1,.confirmed,true) ∧
      evalProdWrite cfg confirmed (.core (rollback 0 1)) = .accepted (CoreExamples.after confirmed (rollback 0 1)) ∧
      observe (CoreExamples.after confirmed (rollback 0 1)) 1 = some (4,1,.ended,true) ∧
      observe (CoreExamples.after confirmed (rollback 0 1)) 2 = some (3,1,.confirmed,true) ∧
      ProdRefused cfg confirmed (.core (rollback 1 2)) .invalidTransition confirmed := by
  refine ⟨agent, process_started.1, process_started.2, ?_, ?_, ?_⟩
  · rfl
  · rfl
  · exact ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩

namespace Independent

private def residual : ResidualProgress.UnifiedState :=
  ⟨.singleBatch (.intake [.task .deliver .working]),
    [⟨"t1", "g1", .deliver, true, [], true, false, 0, 0, none, false, false, none, none⟩],
    ⟨some "activation", 1, fun _ => some .working, fun _ => none, ["t1"]⟩⟩

private def seed :=
  { Prefix.seed witnessUnifiedConfig false with
    preDispatch := none, roster := none, dynReopen := none, targetRewrite := none, residual := residual }

private def serving :=
  { seed with control := servingControlPlane witnessUnifiedConfig.control 0 (fun _ => 10) }

private def todo := { initSlot 1 .deliver with card := ⟨1,true,0,false⟩ }

private def task (m : MemberSlot) :=
  { serving with multiTakeover := { serving.multiTakeover with members := [m] } }

private def working := fromUnified (task Prefix.claimed) 100 (fun _ => 130)

private theorem consistent : ResidualProgress.ConsistentState residual := by
  refine ⟨rfl, by decide, trivial, ?_, ?_, ?_, ?_, ?_, ?_⟩
  all_goals
    first
    | intro i sl h; cases i <;> simp [residual] at h; subst sl
    | intro sl h; simp [residual] at h; subst sl
  all_goals simp [residual, ResidualLedgerModel.cardOrInit, ResidualLedgerModel.initCard,
    ResidualLedgerModel.uint64Limit, ResidualProgress.memberColOfCore, ResidualProgress.memberColOfBoard,
    ResidualProgress.intakeToCol, ResidualProgress.wrapExecConsistent]

private theorem initial : UnifiedInv cfg seed :=
  { Prefix.seed_inv witnessUnifiedConfig false with
    preDispatchGoals := by intro _ h; cases h
    dynReopenInv := by intro _ h; cases h
    targetRewriteInv := by intro _ h; cases h
    reviewClearedValid := by intro h; cases h
    residualCons := consistent
    issueValid := by intro _ h; cases h }

theorem direct_claim_without_plan :
    WorkflowProgress.Path (UnifiedStep cfg) seed (project working) ∧ ProdWellFormed cfg working ∧
    (project working).roster = none ∧ runtimeRoster (project working) = none ∧
    (project working).control.batches 33 = none ∧
    (project working).multiTakeover.members = [Prefix.claimed] := by
  have boot : WorkflowProgress.Path (UnifiedStep cfg) seed serving :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h))))
        (.nil _))
  have ready : WritesReady serving.control :=
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩
  have move : UnifiedStep cfg serving (task todo) := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.advanceToTodo (idx := 0) (m := initSlot 1 .deliver) (c' := todo.card) rfl rfl rfl)
      (.inl ?_) ready (.no_orders (.init (fun _ => rfl)))
    intro m mem done; obtain rfl := List.mem_singleton.mp mem; cases done
  have claim : UnifiedStep cfg (task todo) (task Prefix.claimed) := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.claimMember false (idx := 0) (m := todo) (c' := Prefix.claimed.card)
        (cl' := Prefix.claimed.claim) rfl rfl rfl rfl) (.inl ?_) ready (.no_orders (.init (fun _ => rfl)))
    intro m mem done; obtain rfl := List.mem_singleton.mp mem; cases done
  have path := boot.append (.cons move (.cons claim (.nil _)))
  exact ⟨path, fromUnified_wf (unified_safety_invariants path initial).1 _ _, rfl, rfl, rfl, rfl⟩

private def q : PrepareRequest := ⟨⟨17,0,33,1,[(1,1,1)],1,55⟩, 8,72,72,1,false,true,63⟩
private def prepared := CoreExamples.after working (.prepare q)
private def newer := {q with version := 2}
private def retried := CoreExamples.after prepared (.prepare newer)

private def runAt (s : ProdState) : Option FrozenRun :=
  match execRead .getReviewRun s with
  | .getReviewRun (frozen, _) => frozen 17
  | _ => none

private def batchAt (s : ProdState) : Option RuntimeBatch :=
  match execRead .getReviewBatch s with
  | .getReviewBatch (batches, _) => batches 33
  | _ => none

theorem independent_create_retry :
    WorkflowProgress.Path (UnifiedStep cfg) seed (project retried) ∧ ProdWellFormed cfg retried ∧
    evalProdWrite cfg working (.core (.prepare q)) = .accepted prepared ∧
    (project prepared).control.prepareCount = 1 ∧ batchAt prepared = some q.batch ∧
    (runAt prepared).map (·.input) = some q.input ∧
    (runAt prepared).bind (fun r => lookup "phase" r.run) = some (enumV 1) ∧
    ((project prepared).control.prepared 17).map (fun w => (w.client, w.writerHash)) = some (8,72) ∧
    evalProdWrite cfg prepared (.core (.prepare newer)) = .accepted retried ∧
    project retried = project prepared ∧ retried.localJournals = prepared.localJournals ∧
    retried.taskIndex = prepared.taskIndex ∧
    (runAt retried).map (·.version) = some 1 ∧ batchAt retried = some q.batch := by
  have first : evalProdWrite cfg working (.core (.prepare q)) = .accepted prepared := rfl
  have retry : evalProdWrite cfg prepared (.core (.prepare newer)) = .accepted retried := rfl
  have a := core_write_refines first
  have b := core_write_refines retry
  have wf := (prod_step_refines_unified (prod_step_refines_unified direct_claim_without_plan.2.1 a.1).1 b.1).1
  exact ⟨direct_claim_without_plan.1.append (.cons a.2 (.cons b.2 (.nil _))), wf,
    first, rfl, rfl, rfl, rfl, rfl, retry, rfl, rfl, rfl, rfl, rfl⟩

private def refused (s : ProdState) (req : PrepareRequest) :=
  ProdRefused cfg s (.core (.prepare req)) .invalidTransition s

theorem independent_refusals :
    refused working {q with requirements := 0} ∧ refused working {q with advance := true} ∧
    refused working {q with presentedHash := 73} ∧
    refused working {q with input := {q.input with planID := 1}} ∧
    refused working {q with input := {q.input with cards := [(2,1,1)]}} ∧
    refused working {q with input := {q.input with cards := [(1,2,1)]}} ∧
    refused working {q with input := {q.input with cards := [(1,1,2)]}} ∧
    refused prepared {newer with client := 9} ∧
    refused prepared {newer with writerHash := 73, presentedHash := 73} ∧
    refused prepared {newer with input := {q.input with digest := 77}} ∧
    refused prepared {newer with input := {q.input with batch := 34}} ∧
    refused prepared {newer with requirements := 64} ∧ refused prepared {newer with advance := true} :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

end Independent

end TaskOrderChecks

def taskOrderAudited : List Lean.Name := [
  ``read_written_order, ``order_inv, ``named_order_route_lift,
  ``TaskOrderChecks.claim_revision_checked, ``order_revision_fence, ``TaskOrderChecks.successor_revision_required,
  ``order_txn_persists_together, ``commit_updates_own_order, ``bound_order_settlement,
  ``TaskOrderChecks.both_orders_bound, ``TaskOrderChecks.confirm_second_then_rollback_first,
  ``TaskOrderChecks.Independent.direct_claim_without_plan,
  ``TaskOrderChecks.Independent.independent_create_retry,
  ``TaskOrderChecks.Independent.independent_refusals
]

end KanderFormal.Proofs.UnifiedWorkflowRefinement

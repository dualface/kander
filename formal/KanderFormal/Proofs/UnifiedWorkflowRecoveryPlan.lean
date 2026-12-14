import KanderFormal.Proofs.BoardRecovery
import KanderFormal.Proofs.JournalMaintenanceRecoveryBatch

/-! Durable pending-operation scans for the in-process rebuild worker.
The scheduler can fail between any two operations. Each successful replay
consumes a certified journal trace and passes the resulting committed
directory to the remaining operations. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal BoardRecovery JournalMaintenanceRecovery JournalMaintenanceOrder

structure ReplayQueue where
  keep : Nat
  ops : List (PendingOp Nat)
  history : List JournalEntry
  converges : ∃ out, BatchRecovery keep ops history out

def ReplayQueue.empty : ReplayQueue := ⟨0, [], [], ⟨[], .nil _⟩⟩

def ReplayQueue.scan (keep : Nat) (ops : List (PendingOp Nat)) (history : List JournalEntry)
    (unique : (ops.map PendingOp.id).Nodup)
    (sorted : SortedByModTime history) (valid : ∀ e ∈ history, e.jp.slot < 7)
    (fresh : ∀ e ∈ history, e.id ∉ ops.map PendingOp.id) : ReplayQueue :=
  ⟨keep,ops,history,by
    obtain ⟨out, path, _⟩ := batch_maintenance_converges ops keep
      (fun o h => ⟨o.start h,.nil _⟩) unique history sorted valid fresh
    exact ⟨out,path⟩⟩

structure ReplayQueue.Departed (before after : ReplayQueue) (op : PendingOp Nat) : Prop where
  same : after.keep = before.keep
  head : before.ops = op :: after.ops
  durable : BatchRecovery before.keep [op] before.history after.history

theorem ReplayQueue.next (q : ReplayQueue) (pending : q.ops ≠ []) :
    ∃ op tail, q.Departed tail op := by
  rcases q with ⟨keep,ops,h,out,tr⟩
  cases tr with
  | nil => exact (pending rfl).elim
  | @cons op ops _ out cut final crash keepHist read suffix committed visible clean safe tail =>
    exact ⟨op, ⟨keep,ops,final.history,⟨out,tail⟩⟩,rfl,rfl,
      .cons op cut final crash keepHist read suffix committed visible clean safe (.nil _)⟩

/-- The filesystem observation records both pending classes. The revision
changes even if replay rewrites a record under the same operation ID. -/
structure PendingScan where
  revision : Nat
  primaryID : String
  primarySlot : Nat
  prepared : List String
  unpartitioned : List String
  deriving DecidableEq

structure RecoveryPlan where
  revision : Nat := 0
  checked : Option PendingScan := none
  -- Durable companion journals, independent of the worker’s last scan.
  queue : ReplayQueue := .empty
  unpartitioned : List String := []
  settlement : Bool := false
  renewal : Bool := false
  indexed : Bool := false
  reserve : Option Nat := none

namespace RecoveryPlan

def pending (r : RecoveryPlan) := !r.queue.ops.isEmpty || r.settlement || r.renewal

/-- Any further mutation or failure invalidates the previous successful
reconcile and health sample. The durable queues and obligations survive. -/
def retry (r : RecoveryPlan) :=
  {r with revision := r.revision + 1, checked := none, indexed := false, reserve := none}

def marked (r : RecoveryPlan) (id : String) :=
  {r.retry with settlement := true, unpartitioned := id :: r.unpartitioned}

def replay (r : RecoveryPlan) (tail : ReplayQueue) :=
  {r.retry with queue := tail, settlement := true}

def partition (r : RecoveryPlan) (tail : List String) :=
  {r.retry with unpartitioned := tail}

def settled (r : RecoveryPlan) :=
  {r.retry with settlement := false, renewal := true}

def reconciled (r : RecoveryPlan) :=
  {r with indexed := true, reserve := none}

def scan (r : RecoveryPlan) : BR :=
  ⟨3, !r.queue.ops.isEmpty, !r.unpartitioned.isEmpty, r.settlement,
    !r.settlement && !r.renewal, false, true⟩

abbrev kernel := Machines.BoardRecovery.boardRecoveryMachine
abbrev params : Params := fun _ => 0

def replayAccepted (r s : RecoveryPlan) (prepared partitioned : Bool) :=
  step kernel params (enc r.scan) ⟨"replayStep",
    [boolV prepared, boolV s.scan.prepared, boolV partitioned, boolV s.scan.unpart]⟩ = some (enc s.scan)

/-- The tracked journal is separate from the other prepared operations.
Marking it committed departs the prepared scan but adds a pending rename.
Existing siblings keep their place, including across retry. -/
theorem primary_mark (r : RecoveryPlan) (id : String) :
    step kernel params (enc {r.scan with prepared := true}) ⟨"replayStep",
      [boolV true, boolV r.scan.prepared, boolV false, boolV true]⟩ =
        some (enc (r.marked id).scan) := by
  rw [step_replayStep _ _ (by change 3 < 5; decide)]
  simp [ReplayGuard, scan, marked, retry]

theorem replay_head {r : RecoveryPlan} {tail : ReplayQueue} {op : PendingOp Nat}
    (m : r.queue.Departed tail op) : replayAccepted r (r.replay tail) true false := by
  unfold replayAccepted
  rw [step_replayStep _ _ (by change 3 < 5; decide)]
  simp [ReplayGuard, scan, replay, retry, m.head]

theorem partition_head {r : RecoveryPlan} {id : String} {tail : List String}
    (m : r.unpartitioned = id :: tail) : replayAccepted r (r.partition tail) false true := by
  unfold replayAccepted
  rw [step_replayStep _ _ (show r.scan.phase < 5 from by change 3 < 5; decide)]
  simp [ReplayGuard, scan, partition, retry, m]

def canSettle (r : RecoveryPlan) :=
  evalQuery kernel params (enc r.scan) Machines.BoardRecovery.canSettleClaimsQuery = some (boolV true) ∧
  step kernel params (enc r.scan) ⟨"settleClaims", []⟩ = some (enc r.settled.scan)

def canIndex (r : RecoveryPlan) :=
  evalQuery kernel params (enc r.scan) Machines.BoardRecovery.canReconcileIndexQuery = some (boolV true)

theorem settle_iff (r : RecoveryPlan) : r.canSettle ↔ r.queue.ops = [] ∧ r.settlement = true := by
  unfold canSettle
  rw [query_canSettleClaims,step_settleClaims _ _ (show r.scan.phase < 5 from by change 3 < 5; decide)]
  cases h : r.settlement <;> cases e : r.queue.ops <;> simp [scan,settled,retry,h,e, boolV]

theorem index_iff (r : RecoveryPlan) :
    r.canIndex ↔ r.queue.ops = [] ∧ r.unpartitioned = [] ∧ r.settlement = false := by
  unfold canIndex
  rw [query_canReconcileIndex _ _ (show r.scan.phase < 5 from by change 3 < 5; decide)]
  simp [scan, boolV, and_assoc]

def healthy (r : RecoveryPlan) (now ttl : Nat) :=
  ∃ deadline, r.reserve = some deadline ∧ now + ttl / 2 < deadline

def canPublish (r : RecoveryPlan) (now ttl : Nat) :=
  r.canIndex ∧ r.indexed = true ∧
  (r.renewal = true → r.healthy now ttl ∧
    step kernel params (enc r.scan) ⟨"confirmRecoveryLeases", []⟩ = some (enc {r.scan with leases := true})) ∧
  step kernel params (enc {r.scan with leases := true}) ⟨"finishIndexRebuild", []⟩ =
    some (enc ⟨2,false,false,false,true,true,false⟩)

theorem publish_iff (r : RecoveryPlan) (now ttl : Nat) :
    r.canPublish now ttl ↔ r.canIndex ∧ r.indexed = true ∧ (r.renewal = true → r.healthy now ttl) := by
  unfold canPublish
  constructor
  · exact fun h => ⟨h.1,h.2.1,fun hr => (h.2.2.1 hr).1⟩
  rintro ⟨ok,ix,reserve⟩
  obtain ⟨a,b,c⟩ := r.index_iff.mp ok
  refine ⟨ok,ix,fun hr => ⟨reserve hr,?_⟩,?_⟩
  · rw [step_confirmRecoveryLeases _ _ (by change 3 < 5; decide)]
    simp [scan,a,b,c,hr]
  · rw [step_finishIndexRebuild _ _ (by change 3 < 5; decide)]
    simp [scan,a,b,c]

end RecoveryPlan
end KanderFormal.Proofs.UnifiedWorkflowRefinement

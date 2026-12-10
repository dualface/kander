import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.ReviewAdvanceRounds
import KanderFormal.Proofs.ReviewCopyProgress
import KanderFormal.Proofs.ReviewConclusion
import KanderFormal.Proofs.ReviewReclaimCycle

/-! Unified transition relation for multi-batch review rework, execution cycle
reclaim/rebind, independent versioned paged roster assembly, and group delivery.

Business review batches (`completed` / `remaining` / post-seal cycle batches)
are independent of network roster upload pages (`pagedUpload`, which invokes
`RosterAssembly` while preserving the versioned roster and re-verifying live
member versions and review standing at claim time).

Numeric ceilings and limit behavior:
- Batch, plan, and task revisions are bounded by `uint64` (`< 2^64`); at
  `2^64 - 1`, `ReviewAdvanceEvidence.revisionWritable` is `false` and further
  disposition/advance/seal writes are refused with state unchanged.
- Plan batch slots are bounded by the 32-bit kernel parameter (`< 2^32`); at
  `p.closed.length ≥ 2^32`, `ReviewedDelivery.reserve` returns `none`.
- Direct vs paged roster wire boundary is 256 members (`WorkflowProgress.fits`);
  above 256 members, `JointStep.startPagedUpload` enters `pagedUpload` and
  `claimPagedUpload` re-checks full roster binding and live versions before
  entering `WorkflowProgress.Board.transfer`.

Production boundary for sealed-plan cycle handoff (`rules/snippets/failure-recovery.md`):
- A launcher-backed execution with confirmed stopped observation, or a lapsed/
  released claim, can reclaim, rebind (exact set), append per-member or shared
  cycle batches on a sealed plan, and still deliver (`Goal.deliver`).
- A launcherless active group member (`claim`, `reclaim`, or legacy launcherless
  `takeover`) has no declared-stop release command: no `reclaimMember` step is
  enabled, and because every step preserves user intent (`step_preserves_intent`),
  archive authorization (`Goal.cancel`) cannot be borrowed for `Goal.deliver`. -/
namespace KanderFormal.Proofs.JointReviewProgress

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure
open ReviewBatchDispositions ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)

/-- Whether a member's execution can enter a new cycle on a sealed plan under
`rules/snippets/failure-recovery.md` (group-member entry). -/
inductive ExecutionAuthority where
  | launcherBacked (stoppedObserved : Bool)
  | lapsedOrReleased
  | launcherlessActive
  deriving DecidableEq, Repr

def ExecutionAuthority.canReclaim : ExecutionAuthority → Bool
  | .launcherBacked true => true
  | .lapsedOrReleased => true
  | .launcherBacked false | .launcherlessActive => false

structure CycleChange where
  member : Nat
  authority : ExecutionAuthority
  newCycle : String
  deriving DecidableEq

/-- Unified state spanning rework on an open batch, multi-batch scheduling and
closure, sealed-plan multi-member reclaim/rebind, versioned paged roster upload,
and delivery to terminal outcomes. -/
inductive JointState where
  | rework
      (plan : Plan) (completed : List Slot) (remaining : List Action)
      (active : ReviewAdvanceRounds.Batch) (copies : Copies)
      (chain : List ReviewConclusion.Node)
      (source : SealWindow) (cycle : Nat → String)
      (rows : List SourceRow) (pages : List UploadPage)
  | schedule
      (plan : Plan) (completed : List Slot) (remaining : List Action)
      (source : SealWindow) (cycle : Nat → String)
      (rows : List SourceRow) (pages : List UploadPage)
  | sealed
      (plan : Plan) (completed : List Slot) (sealedState : State)
      (source : SealWindow) (cycle : Nat → String)
      (rows : List SourceRow) (pages : List UploadPage)
      (pendingReclaims : List CycleChange)
  | pagedUpload
      (plan : Plan) (completed : List Slot) (sealedState : State)
      (source : SealWindow) (cycle : Nat → String)
      (rows : List SourceRow)
      (stored remaining : List UploadPage) (fresh : Bool)
  | delivery (board : WorkflowProgress.Board)

def goals : JointState → List Goal
  | .rework _ _ _ _ _ _ _ _ rows _ => rows.map SourceRow.goal
  | .schedule _ _ _ _ _ rows _ => rows.map SourceRow.goal
  | .sealed _ _ _ _ _ rows _ _ => rows.map SourceRow.goal
  | .pagedUpload _ _ _ _ _ rows _ _ _ => rows.map SourceRow.goal
  | .delivery b => WorkflowProgress.goals b

def outcomes : JointState → Option (List Goal)
  | .rework .. | .schedule .. | .sealed .. | .pagedUpload .. => none
  | .delivery b => WorkflowProgress.outcomes b

/-- Rebind step of the production `ReviewPlan` kernel. -/
def planRebind (p : Plan) (s : State) (cas exact active : Bool) :=
  step Machines.ReviewPlan.reviewPlanMachine (fun _ => p.closed.length) s
    ⟨"rebind", [cas, exact, active].map boolV⟩

/-- Append-batch step of the production `ReviewPlan` kernel (with `seal = false`
for a post-seal cycle batch). -/
def planAppendCycle (p : Plan) (s : State) (owed : Bool) :=
  step Machines.ReviewPlan.reviewPlanMachine (fun _ => p.closed.length) s
    ⟨"append", ([false, owed] ++ List.replicate 8 true).map boolV⟩

/-- Update the per-member cycle function for one reclaimed member. -/
def updateCycle (cycle : Nat → String) (id : Nat) (next : String) : Nat → String :=
  fun k => if k = id then next else cycle k

/-- Update one member's `ReviewObligation` snapshot inside `SealWindow`. -/
def updateMember (source : SealWindow) (id : Nat) (f : ReviewObligation.St → ReviewObligation.St) : SealWindow :=
  {source with member := fun k => if k = id then f (source.member k) else source.member k}

/-- Exact-set rebind: apply `ReviewObligation.rebindS` to every member in `changes`. -/
def rebindMembers (source : SealWindow) (changes : List CycleChange) : SealWindow :=
  changes.foldl (fun s c => updateMember s c.member ReviewObligation.rebindS) source

/-- Append a cycle batch affecting `members`: named members have `addBatchS _ true`,
while unnamed peers keep their existing cycle obligations via `addBatchS _ false`. -/
def addBatchMembers (source : SealWindow) (members : List Nat) (roles : Nat → Bool) : SealWindow :=
  {source with member := fun k => ReviewObligation.addBatchS (source.member k) (decide (k ∈ members)) roles}

/-- One unified transition relation covering rework (copy publication,
dispositions, target advances, incremental runs, bound rework closure),
multi-batch closure/skip, sealing, separated multi-member reclaim and exact-set
rebind, partial or shared post-seal cycle batches, versioned paged roster upload
with live-version claim verification, and delivery. -/
inductive JointStep : JointState → JointState → Prop
  | publishCopies
      (taskIDs : Nat → List String) (obs : Nat → String → ReviewCopyProgress.Observation)
      (orderRuns : List Nat) (finalCopies : Copies)
      (ok : Publications taskIDs obs copies orderRuns finalCopies) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages)
                (.rework plan completed remaining active finalCopies chain source cycle rows pages)
  | submitDisposition
      (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
      (r : ReviewReworkProgress.Run) (member : r ∈ active.runs)
      (orig : ReviewReworkProgress.Record)
      (room : ReviewAdvanceEvidence.revisionWritable (active.board.revision orig.pair.task) = true)
      (ok : ReviewReworkProgress.submit (w r) r (ledger active.board r.id) orig =
        some (ReviewDisposition.enc ⟨true, true, false⟩)) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages)
                (.rework plan completed remaining
                  {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
                  copies chain source cycle rows pages)
  | advanceBatch
      (members : List String) (slot : Nat) (c : Correction) (t : ReviewBatchDispositions.Board)
      (revRoom : ReviewAdvanceEvidence.revisionWritable active.revision = true)
      (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (aligned : active.planTarget = c.change.previous)
      (writes : CheckedActions c.window (c.published ++ active.runs) (observedBoard active.board c) t)
      (copyRoom : ∀ task ∈ c.planCopies, ReviewAdvanceEvidence.revisionWritable (t.revision task) = true)
      (ok : ReviewBatchDispositions.advance active.plan slot (c.request active members)
        ((c.published ++ active.runs).all fun r => ReviewReworkProgress.dispositionsPresent (ledger t r.id) r) =
        some ({active.plan with touched := active.plan.touched.set slot true}.state)) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages)
                (.rework plan completed remaining (nextBatch active c slot t) copies chain source cycle rows pages)
  | followupRun
      (n : ReviewConclusion.Node) (runKey : Nat)
      (members : List String) (excluded : String → Bool)
      (complete intact context : Bool)
      (obs : String → ReviewCopyProgress.Observation) (nextTable : ReviewCopyProgress.Table)
      (ran : executeFollowup n chain active.head members excluded complete intact context =
        some (ReviewRun.enc finalized))
      (published : Visits obs (fun _ => finalized) n.taskIDs nextTable) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages)
                (.rework plan completed remaining active (saveCopies copies runKey nextTable)
                  (n :: chain) source cycle rows pages)
  | finishRework
      (e : ReviewBatchClosure.Entry) (rest : List Action)
      (tip : ReviewConclusion.Node) (runKey : Nat) (basis : String)
      (selected : candidate chain tip.id tip.role basis tip.commit = true)
      (headMatch : tip.commit = active.head)
      (targetMatch : e.batch.target = active.head)
      (revMatch : e.batch.revision = active.revision)
      (tipSelected : ∃ role, e.view.selected role = tip.id)
      (copiesReady : ∀ id ∈ tip.taskIDs, completeCopy (ReviewRun.enc (copies runKey id)) = true)
      (ledgersBound : ∀ r ∈ active.runs,
        ∃ vr ∈ e.view.runs, vr.assignment = some r ∧
          vr.ledger = ledger active.board r.id ∧ vr.readable = true ∧
          ReviewReworkProgress.dispositionsPresent (ledger active.board r.id) r = true) :
      JointStep (.rework plan completed (Action.close e :: rest) active copies chain source cycle rows pages)
                (.schedule plan completed (Action.close e :: rest) source cycle rows pages)
  | stepBatch
      (a : Action) (rest : List Action)
      (ok : a.apply source.excluded plan completed = some (a.after plan completed.length).state) :
      JointStep (.schedule plan completed (a :: rest) source cycle rows pages)
                (.schedule (a.after plan completed.length) (a.slot :: completed) rest source cycle rows pages)
  | sealPlan
      (sealedState : State)
      (ok : finishSeal plan (recordedWindow source completed.reverse cycle) = some sealedState) :
      JointStep (.schedule plan completed [] source cycle rows pages)
                (.sealed plan completed sealedState source cycle rows pages [])
  | reclaimMember
      (change : CycleChange)
      (can : change.authority.canReclaim = true)
      (listed : change.member ∈ source.memberIDs)
      (included : source.excluded change.member = false)
      (fresh : change.member ∉ pendingReclaims.map CycleChange.member)
      (assigned : ReviewObligation.assignedS ((recordedWindow source completed.reverse cycle).member change.member) = true)
      (allClosed : ∀ i < plan.count,
        ((recordedWindow source completed.reverse cycle).member change.member).has i = true →
        plan.closed[i]? = some true) :
      JointStep (.sealed plan completed sealedState source cycle rows pages pendingReclaims)
                (.sealed plan completed sealedState source
                  (updateCycle cycle change.member change.newCycle)
                  rows pages (pendingReclaims ++ [change]))
  | rebindCycles
      (nonempty : pendingReclaims ≠ [])
      (ok : planRebind plan sealedState true true true = some sealedState) :
      JointStep (.sealed plan completed sealedState source cycle rows pages pendingReclaims)
                (.sealed plan completed sealedState
                  (rebindMembers source pendingReclaims)
                  cycle rows pages [])
  | appendCycleBatch
      (member : Nat) (nextAction : Action) (nextState : State) (roles : Nat → Bool)
      (listed : member ∈ source.memberIDs)
      (included : source.excluded member = false)
      (owed : ReviewObligation.cycMissing (source.member member) = true)
      (room : plan.count < plan.closed.length)
      (named : member ∈ nextAction.slot.batch.members)
      (ok : planAppendCycle plan sealedState (ReviewObligation.cycMissing (source.member member)) =
        some nextState) :
      JointStep (.sealed plan completed sealedState source cycle rows pages [])
                (.schedule
                  {plan with
                    count := plan.count + 1
                    closed := plan.closed.set plan.count false ++ [false]
                    touched := plan.touched.set plan.count false ++ [false]}
                  completed [nextAction]
                  (addBatchMembers source nextAction.slot.batch.members roles)
                  cycle rows pages)
  | reserveDirect
      (o : ReviewedDelivery.Observation)
      (small : WorkflowProgress.fits (rows.map SourceRow.goal))
      (reserved : ReviewedDelivery.reserve plan sealedState
        (recordedWindow source completed.reverse cycle) o completed.reverse rows =
        GroupPushRecovery.record .reserved)
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.sealed plan completed sealedState source cycle rows pages [])
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start))
  | startPagedUpload
      (large : ¬ WorkflowProgress.fits (rows.map SourceRow.goal))
      (sorted : Ordered pages)
      (bound : pages.flatMap (fun p => p.members) = rows.map fun r => (r.version, r.goal))
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.sealed plan completed sealedState source cycle rows pages [])
                (.pagedUpload plan completed sealedState source cycle rows [] pages true)
  | storeUploadPart
      (index : Nat) (page : UploadPage) (rest : List UploadPage)
      (ok : RosterAssembly.appendPage index stored.length
        (stored.length + (page :: rest).length) (decide (Ordered (stored ++ [page]))) = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows stored (page :: rest) fresh)
                (.pagedUpload plan completed sealedState source cycle rows (stored ++ [page]) rest fresh)
  | repeatUploadPart
      (index : Nat) (page : UploadPage)
      (ok : RosterAssembly.repeatPage stored index page = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows stored rest fresh)
                (.pagedUpload plan completed sealedState source cycle rows stored rest fresh)
  | expireUpload :
      JointStep (.pagedUpload plan completed sealedState source cycle rows stored rest true)
                (.pagedUpload plan completed sealedState source cycle rows stored rest false)
  | refreshUpload
      (current : List RosterAssembly.VersionedMember) (target revision generation : Bool)
      (ok : RosterAssembly.refresh true target revision generation
        (RosterAssembly.sameMembers ((stored ++ rest).flatMap (fun p => p.members.map Prod.fst)) current) = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows stored rest false)
                (.pagedUpload plan completed sealedState source cycle rows stored rest true)
  | claimPagedUpload
      (o : ReviewedDelivery.Observation)
      (ticket : RosterAssembly.freshClaim fresh = true)
      (ready : RosterAssembly.claimReady true (!stored.isEmpty) true true true = true)
      (sameRoster : RosterAssembly.sameMembers
        (stored.flatMap (fun p => p.members.map Prod.fst)) (rows.map SourceRow.version) = true)
      (reserved : ReviewedDelivery.reserve plan sealedState
        (recordedWindow source completed.reverse cycle) o completed.reverse rows =
        GroupPushRecovery.record .reserved)
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start))
  | deliverStep
      (ok : WorkflowProgress.Step true b b') :
      JointStep (.delivery b) (.delivery b')

/-- Every step in the unified transition relation preserves the initial user
intent for every member position. -/
theorem step_preserves_intent (h : JointStep s t) : goals s = goals t := by
  cases h with
  | deliverStep ok => exact WorkflowProgress.step_preserves_intent ok
  | _ => rfl

theorem path_preserves_intent (p : Path JointStep s t) : goals s = goals t := by
  induction p with
  | nil => rfl
  | cons e _ ih => exact (step_preserves_intent e).trans ih

/-- Because every step preserves user intent and every terminal outcome equals
the board's goals, a member whose goal is `deliver` can never reach an outcome
where its position was turned into `cancel` (cannot borrow archive authorization
to bypass a blocked delivery). -/
theorem deliver_intent_cannot_borrow_archive {s t : JointState} {i : Nat}
    (p : Path JointStep s t) (out : outcomes t = some gs)
    (want : (goals s)[i]? = some .deliver) :
    gs[i]? ≠ some .cancel := by
  have same := path_preserves_intent p
  cases t with
  | rework | schedule | sealed | pagedUpload => simp [outcomes] at out
  | delivery b =>
    have eqOut : gs = WorkflowProgress.goals b := WorkflowProgress.outcomes_eq_goals out
    rw [eqOut]
    change (goals (.delivery b))[i]? ≠ some .cancel
    rw [← same, want]
    decide

/-! ## Production boundary: launcherless active group member cannot reclaim -/

theorem launcherless_active_cannot_reclaim
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (pages : List UploadPage) (pending : List CycleChange)
    (cycle' : Nat → String) (change : CycleChange)
    (launcherless : change.authority = .launcherlessActive) :
    ¬ JointStep (.sealed plan completed sealedState source cycle rows pages pending)
                (.sealed plan completed sealedState source cycle' rows pages (pending ++ [change])) := by
  intro h
  generalize hTarget : JointState.sealed plan completed sealedState source cycle' rows pages (pending ++ [change]) = dst at h
  cases h with
  | reclaimMember c can _ _ _ _ _ =>
    injection hTarget with _ _ _ _ _ _ _ hList
    have hLast : change = c := by
      have := congrArg List.getLast? hList
      simpa using this
    subst hLast
    rw [launcherless] at can
    simp [ExecutionAuthority.canReclaim] at can
  | rebindCycles =>
    injection hTarget with _ _ _ _ _ _ _ hList
    exact List.append_ne_nil_of_right_ne_nil _ (List.cons_ne_nil change []) hList
  | _ => cases hTarget

theorem unstopped_launcher_cannot_reclaim
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (pages : List UploadPage) (pending : List CycleChange)
    (cycle' : Nat → String) (change : CycleChange)
    (running : change.authority = .launcherBacked false) :
    ¬ JointStep (.sealed plan completed sealedState source cycle rows pages pending)
                (.sealed plan completed sealedState source cycle' rows pages (pending ++ [change])) := by
  intro h
  generalize hTarget : JointState.sealed plan completed sealedState source cycle' rows pages (pending ++ [change]) = dst at h
  cases h with
  | reclaimMember c can _ _ _ _ _ =>
    injection hTarget with _ _ _ _ _ _ _ hList
    have hLast : change = c := by
      have := congrArg List.getLast? hList
      simpa using this
    subst hLast
    rw [running] at can
    simp [ExecutionAuthority.canReclaim] at can
  | rebindCycles =>
    injection hTarget with _ _ _ _ _ _ _ hList
    exact List.append_ne_nil_of_right_ne_nil _ (List.cons_ne_nil change []) hList
  | _ => cases hTarget

/-! ## Numeric ceilings and explicit behavior at limits -/

theorem revision_ceiling_refuses_disposition
    (active : ReviewAdvanceRounds.Batch) (orig : ReviewReworkProgress.Record)
    (atLimit : active.board.revision orig.pair.task = 2^64 - 1) :
    ReviewAdvanceEvidence.revisionWritable (active.board.revision orig.pair.task) = false := by
  rw [atLimit, ReviewAdvanceEvidence.revision_writable _ (by omega)]
  decide

theorem revision_ceiling_refuses_advance (n : Nat) (atLimit : n = 2^64 - 1) :
    ReviewAdvanceEvidence.revisionWritable n = false := by
  rw [atLimit, ReviewAdvanceEvidence.revision_writable _ (by omega)]
  decide

theorem batch_slot_ceiling_refuses_reserve
    (p : Plan) (sealed : State) (w : SealWindow) (o : ReviewedDelivery.Observation)
    (slots : List Slot) (rows : List SourceRow)
    (atLimit : 2^32 ≤ p.closed.length) :
    ReviewedDelivery.reserve p sealed w o slots rows = none := by
  have notLt : ¬ (p.closed.length < 2^32) := Nat.not_lt.mpr atLimit
  simp [ReviewedDelivery.reserve, guard, notLt]

/-! ## Negative / safety theorems on the unified JointStep relation -/

/-- An unadvanced or stale closing entry whose target differs from `active.head`
cannot exit rework into batch closure. -/
theorem stale_entry_target_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (pages : List UploadPage)
    (mismatch : e.batch.target ≠ active.head) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active copies chain source cycle rows pages)
                (.schedule plan completed (Action.close e :: rest) source cycle rows pages) := by
  intro h
  cases h with
  | finishRework _ _ _ _ _ _ _ targetMatch _ _ _ _ => exact mismatch targetMatch

/-- Unsettled dispositions on `active.board` block exiting rework into closure. -/
theorem unsettled_disposition_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (pages : List UploadPage)
    (r : ReviewReworkProgress.Run) (hr : r ∈ active.runs)
    (unsettled : ReviewReworkProgress.dispositionsPresent (ledger active.board r.id) r = false) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active copies chain source cycle rows pages)
                (.schedule plan completed (Action.close e :: rest) source cycle rows pages) := by
  intro h
  cases h with
  | finishRework _ _ _ _ _ _ _ _ _ _ _ ledgersBound =>
    obtain ⟨_, _, _, _, _, dispOK⟩ := ledgersBound r hr
    exact Bool.false_ne_true (unsettled.symm.trans dispOK)

private theorem not_ready_row_false
    (w : SealWindow) (o : ReviewedDelivery.Observation) (t : Option String)
    (r : SourceRow) (d : DeliverySnapshot)
    (live : r.member = .inr d) (included : w.excluded r.version.id = false) :
    rowOK w o t false r = false := by
  have actionT : lookup "action" (run Machines.MemberDelivery.memberDeliveryMachine (fun _ => 0)
      (initial Machines.MemberDelivery.memberDeliveryMachine (fun _ => 0))
      ⟨"memberAction", enumV 2 :: [true, false, false, true, true, false].map boolV⟩).1 = some (enumV 3) := by decide
  have actionF : lookup "action" (run Machines.MemberDelivery.memberDeliveryMachine (fun _ => 0)
      (initial Machines.MemberDelivery.memberDeliveryMachine (fun _ => 0))
      ⟨"memberAction", enumV 2 :: [true, false, false, false, true, false].map boolV⟩).1 = some (enumV 3) := by decide
  cases hEq : (t == some o.target) with
  | true =>
    simp only [rowOK, live, Sum.isRight, included, hEq, actionT]
    simp [enumV]
  | false =>
    simp only [rowOK, live, Sum.isRight, included, hEq, actionF]
    simp [enumV]

theorem stale_member_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow)
    (o : ReviewedDelivery.Observation) (r : SourceRow) (hr : r ∈ rows)
    (stale : o.revision r.version.id ≠ r.version.revision ∨
      o.generation r.version.id ≠ r.version.generation) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows = none := by
  have bad := ReviewedDelivery.stale_member (recordedWindow source completed.reverse cycle) o
    (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse)
    (progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse) r stale
  have allFalse : rows.all (rowOK (recordedWindow source completed.reverse cycle) o
      (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse)
      (progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse)) = false := by
    apply Bool.eq_false_iff.mpr
    intro h
    exact Bool.false_ne_true (bad.symm.trans (List.all_eq_true.mp h r hr))
  unfold ReviewedDelivery.reserve
  cases h1 : (plan.count > 0 && plan.closed.length < 2^32) <;>
    cases h2 : (rows.map (fun (r : SourceRow) => r.version.id) == (recordedWindow source completed.reverse cycle).peers.map Peer.id) <;>
    simp [guard, allFalse]

/-- If any member's revision or generation changed in the live observation `o`
during paged roster upload, `claimPagedUpload` is refused. -/
theorem stale_member_cannot_claim_paged_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (o : ReviewedDelivery.Observation) (r : SourceRow) (hr : r ∈ rows)
    (stale : o.revision r.version.id ≠ r.version.revision ∨
      o.generation r.version.id ≠ r.version.generation) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows ≠ GroupPushRecovery.record .reserved := by
  rw [stale_member_cannot_reserve plan completed sealedState source cycle rows o r hr stale]
  intro h
  cases h

/-- If the uploaded pages' versioned members do not match the reviewed roster
`rows`, `claimPagedUpload` cannot transition to delivery. -/
theorem mismatched_roster_cannot_claim_paged_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (stored : List UploadPage) (fresh : Bool)
    (mismatch : RosterAssembly.sameMembers
      (stored.flatMap (fun p => p.members.map Prod.fst)) (rows.map SourceRow.version) = false) :
    ¬ JointStep (.pagedUpload plan completed sealedState source cycle rows stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | claimPagedUpload _ _ _ sameRoster _ _ =>
    exact Bool.false_ne_true (mismatch.symm.trans sameRoster)

theorem wrong_target_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow)
    (o : ReviewedDelivery.Observation) (r : SourceRow) (d : DeliverySnapshot)
    (hr : r ∈ rows) (live : r.member = .inr d)
    (included : source.excluded r.version.id = false)
    (ready : progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse = true)
    (wrong : effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse ≠ some o.target) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows = none := by
  have bad := ReviewedDelivery.wrong_target (recordedWindow source completed.reverse cycle) o r d live included wrong
  have allFalse : rows.all (rowOK (recordedWindow source completed.reverse cycle) o
      (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse)
      (progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse)) = false := by
    apply Bool.eq_false_iff.mpr
    intro h
    rw [ready] at h
    exact Bool.false_ne_true (bad.symm.trans (List.all_eq_true.mp h r hr))
  unfold ReviewedDelivery.reserve
  cases h1 : (plan.count > 0 && plan.closed.length < 2^32) <;>
    cases h2 : (rows.map (fun (r : SourceRow) => r.version.id) == (recordedWindow source completed.reverse cycle).peers.map Peer.id) <;>
    simp [guard, allFalse]

theorem pending_withdrawal_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (o : ReviewedDelivery.Observation)
    (s : Slot) (hs : s ∈ completed.reverse)
    (pending : ¬ ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (live : ∃ r ∈ rows, ∃ d, r.member = .inr d ∧ source.excluded r.version.id = false) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows = none := by
  have notReady : progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse = false :=
    ReviewedDelivery.pending_withdrawal_blocks s hs pending
  obtain ⟨r, hr, d, hmem, hinc⟩ := live
  have bad := not_ready_row_false (recordedWindow source completed.reverse cycle) o
    (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse) r d hmem hinc
  have allFalse : rows.all (rowOK (recordedWindow source completed.reverse cycle) o
      (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse)
      (progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse)) = false := by
    apply Bool.eq_false_iff.mpr
    intro h
    rw [notReady] at h
    exact Bool.false_ne_true (bad.symm.trans (List.all_eq_true.mp h r hr))
  unfold ReviewedDelivery.reserve
  cases h1 : (plan.count > 0 && plan.closed.length < 2^32) <;>
    cases h2 : (rows.map (fun (r : SourceRow) => r.version.id) == (recordedWindow source completed.reverse cycle).peers.map Peer.id) <;>
    simp [guard, allFalse]

theorem old_conclusion_cannot_finish_rework
    (h : ReviewConclusion.Chain (r :: rs)) (old : ReviewConclusion.Node) (historical : old ∈ rs) :
    candidate (r :: rs) old.id role basis passedAt = false :=
  ReviewConclusion.old_conclusion_refused h historical

theorem unclosed_or_unsealed_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (o : ReviewedDelivery.Observation)
    (unsealed : lookup "sealed" sealedState ≠ some (boolV true))
    (live : ∃ r ∈ rows, ∃ d, r.member = .inr d ∧ source.excluded r.version.id = false) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows = none := by
  have notSealed : (lookup "sealed" sealedState == some (boolV true)) = false :=
    Bool.eq_false_iff.mpr (fun h => unsealed (eq_of_beq h))
  have notReady : progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse = false := by
    simp [progressReady, notSealed]
  obtain ⟨r, hr, d, hmem, hinc⟩ := live
  have bad := not_ready_row_false (recordedWindow source completed.reverse cycle) o
    (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse) r d hmem hinc
  have allFalse : rows.all (rowOK (recordedWindow source completed.reverse cycle) o
      (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse)
      (progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse)) = false := by
    apply Bool.eq_false_iff.mpr
    intro h
    rw [notReady] at h
    exact Bool.false_ne_true (bad.symm.trans (List.all_eq_true.mp h r hr))
  unfold ReviewedDelivery.reserve
  cases h1 : (plan.count > 0 && plan.closed.length < 2^32) <;>
    cases h2 : (rows.map (fun (r : SourceRow) => r.version.id) == (recordedWindow source completed.reverse cycle).peers.map Peer.id) <;>
    simp [guard, allFalse]

/-! ## Lifting sub-paths into the unified `JointStep` relation -/

theorem lift_schedule (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (pages : List UploadPage)
    {p final : Plan} {rs : List Slot} {es : List Action}
    (steps : ReviewBatchSchedule.Steps source.excluded p rs es final) :
    Path JointStep
      (.schedule p rs es source cycle rows pages)
      (.schedule final (order rs es).reverse [] source cycle rows pages) := by
  induction steps with
  | stop => simpa [order] using Path.nil (r := JointStep) (.schedule _ _ [] source cycle rows pages)
  | cons run _ ih =>
    exact .cons (.stepBatch _ _ run) (by simpa [order, List.append_assoc] using ih)

private theorem lift_rework_rounds (plan : Plan) (completed : List Slot) (remaining : List Action)
    (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (pages : List UploadPage)
    (members : List String) (slot : Nat) (cs : List Correction)
    {b final : ReviewAdvanceRounds.Batch}
    (steps : ReviewAdvanceRounds.Steps members slot b cs final) :
    Path JointStep
      (.rework plan completed remaining b copies chain source cycle rows pages)
      (.rework plan completed remaining final copies chain source cycle rows pages) := by
  induction steps with
  | stop => exact .nil _
  | advanceRound revRoom planRoom aligned writes copyRoom ok _ ih =>
    exact .cons (.advanceBatch members slot _ _ revRoom planRoom aligned writes copyRoom ok) ih

private theorem rework_steps_head {members : List String} {slot : Nat}
    {b final : ReviewAdvanceRounds.Batch} {cs : List Correction}
    (steps : ReviewAdvanceRounds.Steps members slot b cs final) :
    final.head = match cs.getLast? with | some c => c.change.target | none => b.head := by
  induction steps with
  | stop => rfl
  | @advanceRound b c rest t final _ _ _ _ _ _ tail ih =>
    cases rest with
    | nil => cases tail; rfl
    | cons c2 rest2 =>
      cases hg : (c2 :: rest2).getLast? with
      | none => simp at hg
      | some last => simpa [nextBatch, hg] using ih

private theorem rework_steps_revision {members : List String} {slot : Nat}
    {b final : ReviewAdvanceRounds.Batch} {cs : List Correction}
    (steps : ReviewAdvanceRounds.Steps members slot b cs final) :
    final.revision = b.revision + cs.length := by
  induction steps with
  | stop => simp
  | @advanceRound b c rest t final _ _ _ _ _ _ tail ih =>
    simp [nextBatch] at ih ⊢
    omega

private theorem lift_delivery {b b' : WorkflowProgress.Board} (p : Path (WorkflowProgress.Step true) b b') :
    Path JointStep (.delivery b) (.delivery b') :=
  p.lift JointState.delivery JointStep.deliverStep

private theorem ordered_prefix (ps rest : List UploadPage) (h : Ordered (ps ++ rest)) : Ordered ps := by
  have append : (pageIDs ps ++ pageIDs rest).Pairwise (· < ·) := by
    simpa [Ordered, pageIDs] using h
  exact (List.pairwise_append.mp append).1

private theorem send_upload_pages (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (fresh : Bool)
    (stored rest : List UploadPage) (sorted : Ordered (stored ++ rest)) :
    Path JointStep
      (.pagedUpload plan completed sealedState source cycle rows stored rest fresh)
      (.pagedUpload plan completed sealedState source cycle rows (stored ++ rest) [] fresh) := by
  induction rest generalizing stored with
  | nil => simp; exact .nil _
  | cons page tail ih =>
    have ord := ordered_prefix (stored ++ [page]) tail (by simpa [List.append_assoc] using sorted)
    have ok := (RosterAssembly.append_page_iff stored.length stored.length
      (stored.length + (page :: tail).length) (decide (Ordered (stored ++ [page])))).mpr
      ⟨rfl, by simp, decide_eq_true ord⟩
    exact .cons (.storeUploadPart _ page tail ok)
      (by simpa [List.append_assoc] using ih (stored ++ [page]) (by simpa [List.append_assoc] using sorted))

private theorem sealed_to_delivery
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (pages : List UploadPage)
    (o : ReviewedDelivery.Observation)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    ∃ t, Path JointStep (.sealed plan completed sealedState source cycle rows pages []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  obtain ⟨term, delivPath, termOut⟩ := WorkflowProgress.transfer_can_finish (rows.map SourceRow.goal)
  by_cases hFits : WorkflowProgress.fits (rows.map SourceRow.goal)
  · exact ⟨.delivery term, .cons (.reserveDirect o hFits reserved live) (lift_delivery delivPath), termOut⟩
  · have hVersions : pages.flatMap (fun p => p.members.map Prod.fst) = rows.map SourceRow.version := by
      have h := congrArg (List.map Prod.fst) frozen
      simpa [List.map_flatMap, List.map_map, Function.comp_def] using h
    have sameRoster : RosterAssembly.sameMembers
        (pages.flatMap (fun p => p.members.map Prod.fst)) (rows.map SourceRow.version) = true :=
      (RosterAssembly.same_members_iff _ _).mpr hVersions
    have nonempty : pages ≠ [] := by
      intro hEmpty
      subst hEmpty
      have hRowsNil : rows = [] := by
        cases rows with
        | nil => rfl
        | cons _ _ => simp at frozen
      subst hRowsNil
      simp at live
    have ready : RosterAssembly.claimReady true (!pages.isEmpty) true true true = true := by
      simpa [RosterAssembly.complete_claim] using nonempty
    have ticket : RosterAssembly.freshClaim true = true := by decide
    have pStart : JointStep (.sealed plan completed sealedState source cycle rows pages [])
        (.pagedUpload plan completed sealedState source cycle rows [] pages true) :=
      .startPagedUpload hFits ordered frozen live
    have pSend : Path JointStep
        (.pagedUpload plan completed sealedState source cycle rows [] pages true)
        (.pagedUpload plan completed sealedState source cycle rows pages [] true) :=
      send_upload_pages plan completed sealedState source cycle rows true [] pages (by simpa using ordered)
    have pClaim : JointStep
        (.pagedUpload plan completed sealedState source cycle rows pages [] true)
        (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) :=
      .claimPagedUpload o ticket ready sameRoster reserved live
    exact ⟨.delivery term, .cons pStart (pSend.append (.cons pClaim (lift_delivery delivPath))), termOut⟩

/-! ## Unified progress theorems -/

/-- From any multi-batch schedule prefix (quantified over arbitrary finite
verified prior slots `rs`, arbitrary finite remaining actions `es`, arbitrary
finite member roster `rows`, and arbitrary independent upload pages `pages`),
there exists a finite `Path JointStep` through real kernel guards to terminal
outcomes preserving the initial user intent. -/
theorem schedule_prefix_can_finish
    (source : SealWindow) (cycle : Nat → String)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs es)
    (p : Plan) (count : p.count = rs.length + es.length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs es.length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs es, ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow source (order rs es) cycle))
    (rows : List SourceRow) (pages : List UploadPage)
    (o : ReviewedDelivery.Observation)
    (target : effectiveTarget source (order rs es) = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (members : ∀ r ∈ rows, ∀ d, r.member = .inr d → Standing p.count (recordedWindow source (order rs es) cycle) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    ∃ t, Path JointStep (.schedule p rs es source cycle rows pages) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  obtain ⟨final, schedSteps, sealedState, sealedOK, reservedOK, _⟩ :=
    ReviewedDelivery.finish source cycle history inputs p count nonempty slots representable
      debts ready rows pages o target roster versions withdrawn members live frozen ordered
  have p1 : Path JointStep (.schedule p rs es source cycle rows pages)
      (.schedule final (order rs es).reverse [] source cycle rows pages) :=
    lift_schedule source cycle rows pages schedSteps
  have revEq : (order rs es).reverse.reverse = order rs es := List.reverse_reverse _
  have p2 : JointStep (.schedule final (order rs es).reverse [] source cycle rows pages)
      (.sealed final (order rs es).reverse sealedState source cycle rows pages []) :=
    .sealPlan sealedState (by simpa [revEq] using sealedOK)
  obtain ⟨term, p3, out⟩ := sealed_to_delivery final (order rs es).reverse sealedState source cycle
    rows pages o (by simpa [revEq] using reservedOK) live frozen ordered
  exact ⟨term, p1.append (.cons p2 p3), out⟩

/-- Full unified progress from an arbitrary finite rework prefix on an open
business batch, through repeated dispositions/advances within the `uint64`
revision budget, an incremental passing follow-up review bound to the updated
rework target and revision, actual disposition-ledger handoff into the closing
`Action.close e`, all remaining business batches, sealing, and direct or
versioned paged roster delivery. -/
theorem rework_prefix_can_finish
    (members : List String) (slot : Nat) (cs : List Correction)
    (active : ReviewAdvanceRounds.Batch) (copies : Copies)
    (headNode : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (headNode :: olderNodes))
    (last : slot + 1 = active.plan.count) (limit : active.plan.count ≤ active.plan.closed.length)
    (sizes : active.plan.touched.length = active.plan.closed.length)
    (unclosed : active.plan.closed[slot]? = some false)
    (revRoom : active.revision + cs.length < 2^64)
    (planRoom : active.planRevision + cs.length < 2^64)
    (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs cs < 2^64)
    (aligned : active.planTarget = active.head)
    (available : ReviewAdvanceRounds.Available members active.head active.runs cs)
    (priorAuthors : ReviewAdvanceRounds.Historical active cs)
    (readback : ReviewAdvanceEvidence.readTargets members active.head active.changes = some targets)
    (followup : ReviewConclusion.Node) (runKey : Nat)
    (excludedName : String → Bool) (basis : String)
    (named : followup.id ≠ "") (fresh : ∀ old ∈ headNode :: olderNodes, old.id ≠ followup.id)
    (link : followup.previous = headNode.id ∧ followup.reviewed = headNode.commit)
    (prevCommit : headNode.commit ≠ "")
    (binding : followup.batch = headNode.batch ∧ followup.role = headNode.role ∧
      followup.reviewer = headNode.reviewer ∧ followup.base = headNode.base)
    (followupCommit : followup.commit = match cs.getLast? with | some c => c.change.target | none => active.head)
    (followupValidCommit : ReviewAdvanceEvidence.validCommit followup.commit = true)
    (followupPass : followup.success = true)
    (basisOK : ReviewAdvanceEvidence.nonblank basis = true)
    (rosterOK : runMembers followup.taskIDs members excludedName = true)
    (uniqueTasks : followup.taskIDs.Nodup) (nonemptyTasks : followup.taskIDs ≠ [])
    (parentCopies : ReviewCopyProgress.Table) (oldNonempty : headNode.taskIDs ≠ [])
    (parentSettled : ∀ id ∈ headNode.taskIDs, completeCopy (ReviewRun.enc (parentCopies id)) = true)
    (copyObs : String → ReviewCopyProgress.Observation)
    (copyReady : ∀ id ∈ followup.taskIDs, ReviewCopyProgress.Ready finalized (copyObs id))
    (e : ReviewBatchClosure.Entry) (rest : List Action)
    (entryTarget : e.batch.target = match cs.getLast? with | some c => c.change.target | none => active.head)
    (entryRev : e.batch.revision = active.revision + cs.length)
    (entrySelects : ∃ role, e.view.selected role = followup.id)
    (entryLedgers : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot active cs finalActive →
      ∀ r ∈ finalActive.runs,
        ∃ vr ∈ e.view.runs, vr.assignment = some r ∧
          vr.ledger = ledger finalActive.board r.id ∧ vr.readable = true ∧
          ReviewReworkProgress.dispositionsPresent (ledger finalActive.board r.id) r = true)
    (source : SealWindow) (cycle : Nat → String)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs (Action.close e :: rest))
    (p : Plan) (count : p.count = rs.length + (Action.close e :: rest).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: rest).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: rest), ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow source (order rs (Action.close e :: rest)) cycle))
    (rows : List SourceRow) (pages : List UploadPage)
    (o : ReviewedDelivery.Observation)
    (target : effectiveTarget source (order rs (Action.close e :: rest)) = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ rows, ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow source (order rs (Action.close e :: rest)) cycle) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    ∃ t, Path JointStep
        (.rework p rs (Action.close e :: rest) active copies (headNode :: olderNodes) source cycle rows pages) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  obtain ⟨finalActive, reworkSteps, _, _, _, _, _⟩ :=
    ReviewAdvanceRounds.finish_rounds members slot cs active last limit sizes unclosed
      revRoom planRoom cardRoom aligned available priorAuthors readback
  have headEq := rework_steps_head reworkSteps
  have revEq := rework_steps_revision reworkSteps
  have pRework := lift_rework_rounds p rs (Action.close e :: rest) copies (headNode :: olderNodes)
    source cycle rows pages members slot cs reworkSteps
  obtain ⟨ranOK, nextChain, nextTable, visitsOK, copiesComplete⟩ :=
    ReviewConclusion.publish_successor followup headNode olderNodes chainValid named fresh
      link prevCommit binding finalActive.head members excludedName (followupCommit.trans headEq.symm)
      followupPass rosterOK uniqueTasks nonemptyTasks parentCopies oldNonempty parentSettled
      copyObs copyReady
  have pFollowup : JointStep
      (.rework p rs (Action.close e :: rest) finalActive copies (headNode :: olderNodes) source cycle rows pages)
      (.rework p rs (Action.close e :: rest) finalActive (saveCopies copies runKey nextTable)
        (followup :: headNode :: olderNodes) source cycle rows pages) :=
    .followupRun followup runKey members excludedName _ true true copyObs nextTable ranOK visitsOK
  have tipOK := ReviewConclusion.tip_can_be_selected nextChain followupPass basisOK followupValidCommit
  have copiesAll : followup.taskIDs.all (fun id => completeCopy (ReviewRun.enc (nextTable id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copiesComplete).2
  have copiesSaved : ∀ id ∈ followup.taskIDs,
      completeCopy (ReviewRun.enc (saveCopies copies runKey nextTable runKey id)) = true := by
    intro id hid
    simpa [saveCopies] using List.all_eq_true.mp copiesAll id hid
  have pFinish : JointStep
      (.rework p rs (Action.close e :: rest) finalActive (saveCopies copies runKey nextTable)
        (followup :: headNode :: olderNodes) source cycle rows pages)
      (.schedule p rs (Action.close e :: rest) source cycle rows pages) :=
    .finishRework e rest followup runKey basis tipOK
      (followupCommit.trans headEq.symm)
      (entryTarget.trans headEq.symm)
      (entryRev.trans revEq.symm)
      entrySelects copiesSaved (entryLedgers finalActive reworkSteps)
  obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish source cycle history inputs p count nonempty
    slots representable debts ready rows pages o target roster versions withdrawn memberStanding live frozen ordered
  exact ⟨term, pRework.append (.cons pFollowup (.cons pFinish pSched)), out⟩

/-! ## Independence of business review batches and network roster upload pages -/

/-- Business review batches (`completed` / `remaining`) and network roster
upload pages (`pages`) vary independently: from any sealed, reserved review
plan, a roster of `≤ 256` members reserves directly while a roster of `> 256`
members enters `pagedUpload`, uploads every page through `RosterAssembly`,
re-verifies full roster binding and live versions at `claimPagedUpload`, and
completes delivery preserving user intent. -/
theorem batches_independent_of_roster_pages
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (pages : List UploadPage)
    (o : ReviewedDelivery.Observation)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    (WorkflowProgress.fits (rows.map SourceRow.goal) →
      ∃ t, JointStep (.sealed plan completed sealedState source cycle rows pages [])
            (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) ∧
        Path JointStep (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) t ∧
        outcomes t = some (rows.map SourceRow.goal)) ∧
    (¬ WorkflowProgress.fits (rows.map SourceRow.goal) →
      ∃ t, JointStep (.sealed plan completed sealedState source cycle rows pages [])
            (.pagedUpload plan completed sealedState source cycle rows [] pages true) ∧
        Path JointStep (.pagedUpload plan completed sealedState source cycle rows [] pages true) t ∧
        outcomes t = some (rows.map SourceRow.goal)) := by
  obtain ⟨term, delivPath, termOut⟩ := WorkflowProgress.transfer_can_finish (rows.map SourceRow.goal)
  refine ⟨fun small => ?_, fun large => ?_⟩
  · exact ⟨.delivery term, .reserveDirect o small reserved live, lift_delivery delivPath, termOut⟩
  · have hVersions : pages.flatMap (fun p => p.members.map Prod.fst) = rows.map SourceRow.version := by
      have h := congrArg (List.map Prod.fst) frozen
      simpa [List.map_flatMap, List.map_map, Function.comp_def] using h
    have sameRoster : RosterAssembly.sameMembers
        (pages.flatMap (fun p => p.members.map Prod.fst)) (rows.map SourceRow.version) = true :=
      (RosterAssembly.same_members_iff _ _).mpr hVersions
    have nonempty : pages ≠ [] := by
      intro hEmpty
      subst hEmpty
      have hRowsNil : rows = [] := by
        cases rows with
        | nil => rfl
        | cons _ _ => simp at frozen
      subst hRowsNil
      simp at live
    have ready : RosterAssembly.claimReady true (!pages.isEmpty) true true true = true := by
      simpa [RosterAssembly.complete_claim] using nonempty
    have ticket : RosterAssembly.freshClaim true = true := by decide
    have pStart : JointStep (.sealed plan completed sealedState source cycle rows pages [])
        (.pagedUpload plan completed sealedState source cycle rows [] pages true) :=
      .startPagedUpload large ordered frozen live
    have pSend : Path JointStep
        (.pagedUpload plan completed sealedState source cycle rows [] pages true)
        (.pagedUpload plan completed sealedState source cycle rows pages [] true) :=
      send_upload_pages plan completed sealedState source cycle rows true [] pages (by simpa using ordered)
    have pClaim : JointStep
        (.pagedUpload plan completed sealedState source cycle rows pages [] true)
        (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) :=
      .claimPagedUpload o ticket ready sameRoster reserved live
    exact ⟨.delivery term, pStart, pSend.append (.cons pClaim (lift_delivery delivPath)), termOut⟩

def audited := [
  ``step_preserves_intent,
  ``path_preserves_intent,
  ``deliver_intent_cannot_borrow_archive,
  ``launcherless_active_cannot_reclaim,
  ``unstopped_launcher_cannot_reclaim,
  ``revision_ceiling_refuses_disposition,
  ``revision_ceiling_refuses_advance,
  ``batch_slot_ceiling_refuses_reserve,
  ``stale_entry_target_cannot_finish_rework,
  ``unsettled_disposition_cannot_finish_rework,
  ``stale_member_cannot_reserve,
  ``stale_member_cannot_claim_paged_upload,
  ``mismatched_roster_cannot_claim_paged_upload,
  ``wrong_target_cannot_reserve,
  ``pending_withdrawal_cannot_reserve,
  ``old_conclusion_cannot_finish_rework,
  ``unclosed_or_unsealed_cannot_reserve,
  ``schedule_prefix_can_finish,
  ``rework_prefix_can_finish,
  ``batches_independent_of_roster_pages
]

end KanderFormal.Proofs.JointReviewProgress

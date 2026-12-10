import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.ReviewAdvanceRounds
import KanderFormal.Proofs.ReviewCopyProgress
import KanderFormal.Proofs.ReviewConclusion
import KanderFormal.Proofs.ReviewReclaimCycle

/-! Unified transition relation for multi-batch review rework, mid-rework and
post-seal cycle reclaim/rebind (with computed CAS and exact-map guards),
versioned paged roster assembly (`RosterAssembly.acceptsSnapshot` derived from
the reassembled semantic request and authorization actor), and group delivery. -/
namespace KanderFormal.Proofs.JointReviewProgress

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure
open ReviewBatchDispositions ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)

/-- Whether a member's execution can enter a new cycle under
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

/-- Authorization actor identity for a paged roster upload (`integration_roster.go`). -/
structure UploadActor where
  client : String
  generation : Nat
  coordinatorExec : String
  integrationExec : String
  deriving DecidableEq

/-- All non-member, non-edge, non-ticket fields of `api.IntegrationRequest`
(`api/integration.go:51-72`) hashed by `api.IntegrationRosterDigest`.
Only `ObservationTicket` is excluded because it is refreshable. -/
structure UploadHeader where
  alreadyContained : Bool
  containment : String
  viaCommit : String
  viaAutoMerge : Bool
  viaSource : String
  replay : Option (String × String × String × String)
  expectedRevision : Nat
  purpose : String
  targetRef : String
  baseCommit : String
  expectedTarget : String
  commit : String
  groupID : String
  executionID : String
  actorExecutionID : String
  expectedGeneration : Nat
  decision : String
  deriving DecidableEq

/-- Complete semantic request hashed by `api.IntegrationRosterDigest` (header +
actor + reassembled versioned members with `DeliveryCommit` + reassembled
containment edges). Only `ObservationTicket` is excluded. -/
structure UploadRequest where
  header : UploadHeader
  actor : UploadActor
  members : List (RosterAssembly.VersionedMember × String)
  edges : List (Nat × Nat)
  deriving DecidableEq

/-- Unified state spanning rework on an open batch (including mid-rework member
reclaims awaiting CAS + exact-set rebind), multi-batch scheduling and closure,
sealed-plan multi-member reclaim/rebind, versioned paged roster upload bound to
a semantic `UploadRequest` and an independent live coordinator lease, and
delivery to terminal outcomes. -/
inductive JointState where
  | rework
      (plan : Plan) (completed : List Slot) (remaining : List Action)
      (active : ReviewAdvanceRounds.Batch) (copies : Copies)
      (chain : List ReviewConclusion.Node)
      (source : SealWindow) (cycle : Nat → String)
      (rows : List SourceRow) (pages : List UploadPage)
      (pendingReclaims : List CycleChange)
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
      (rows : List SourceRow) (uploadReq : UploadRequest) (liveCoord : UploadActor)
      (stored remaining : List UploadPage) (fresh : Bool)
  | delivery (board : WorkflowProgress.Board)

def goals : JointState → List Goal
  | .rework _ _ _ _ _ _ _ _ rows _ _ => rows.map SourceRow.goal
  | .schedule _ _ _ _ _ rows _ => rows.map SourceRow.goal
  | .sealed _ _ _ _ _ rows _ _ => rows.map SourceRow.goal
  | .pagedUpload _ _ _ _ _ rows _ _ _ _ _ => rows.map SourceRow.goal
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

/-- Expected cycle-rebind map derived from pending reclaimed members. -/
def expectedRebindMap (pending : List CycleChange) : List (Nat × String) :=
  pending.map fun c => (c.member, c.newCycle)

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

/-- Advance a reclaimed member's revision and generation strictly (`+ 1` each,
matching `internal/server/project.go`) and move its delivery snapshot from
`review` (`column = 3`) back to `working` (`column = 2`) with unpublished
current-generation evidence (`rgen = 0`), preserving every member's `Goal`. -/
def advanceRowVersion (rows : List SourceRow) (memberID : Nat) : List SourceRow :=
  rows.map fun r =>
    if r.version.id = memberID then
      {r with
        version := {r.version with revision := r.version.revision + 1, generation := r.version.generation + 1}
        member := r.member.map id fun d => {d with lifecycle := [("column", enumV 2)], publication := [("rgen", natV 0)]}}
    else r

theorem advanceRowVersion_goals (rows : List SourceRow) (id : Nat) :
    (advanceRowVersion rows id).map SourceRow.goal = rows.map SourceRow.goal := by
  simp only [advanceRowVersion, List.map_map, Function.comp_def]
  apply List.map_congr_left
  intro r _
  split
  · cases hM : r.member <;> simp [SourceRow.goal, hM]
  · rfl

/-- Update a reclaimed member's card revision by `delta` (`0 < delta`, e.g.
moving from `working` back to `review` at `R + 2` or later) and install its
verified new-execution `DeliverySnapshot` while preserving `generation` and
every member's `Goal`. -/
def applyReclaimedDelivery (rows : List SourceRow) (memberID delta : Nat) (d' : DeliverySnapshot) : List SourceRow :=
  rows.map fun r =>
    if r.version.id = memberID then
      {r with
        version := {r.version with revision := r.version.revision + delta}
        member := r.member.map id fun _ => d'}
    else r

theorem applyReclaimedDelivery_goals (rows : List SourceRow) (id delta : Nat) (d' : DeliverySnapshot) :
    (applyReclaimedDelivery rows id delta d').map SourceRow.goal = rows.map SourceRow.goal := by
  simp only [applyReclaimedDelivery, List.map_map, Function.comp_def]
  apply List.map_congr_left
  intro r _
  split
  · cases hM : r.member <;> simp [SourceRow.goal, hM]
  · rfl

/-- Whether `ReviewConclusion.latestAction` blocks batch closure: missing record
(`none`), `unresolved` (`confirmed`/`unverifiable` = 1), `equalFix` (3), or
`needsReview` (non-mechanical must-fix on the selected conclusion run = 7). -/
def actionBlocksClose (act : Option State) : Bool :=
  act.isNone ||
  act == some [("action", enumV 1)] ||
  act == some [("action", enumV 3)] ||
  act == some [("action", enumV 7)]

/-- Closure disposition check using the production `ReviewConclusion.classify`
kernel (`latestAction`) for every assigned finding-member pair in `run`,
evaluated against `run`'s own reviewed commit (`reviewed`). -/
def runConclusionReady (s : ReviewReworkProgress.Ledger) (run : ReviewReworkProgress.Run)
    (reviewed : String) (isTip : Bool) : Bool :=
  run.assigned.all fun k =>
    !actionBlocksClose (ReviewConclusion.latestAction s k reviewed (run.gate k.finding) isTip)

/-- Semantic request reassembled at paged-upload claim time from the request
header, actor, stored versioned members paired with their `DeliveryCommit`, and
stored containment `edges`. -/
def reassembleRequest (header : UploadHeader) (actor : UploadActor)
    (memberCommit : Nat → String) (stored : List UploadPage) : UploadRequest :=
  ⟨header, actor,
    stored.flatMap (fun p => p.members.map fun m => (m.1, memberCommit m.1.id)),
    stored.flatMap (fun p => p.edges)⟩

/-- One unified transition relation covering rework (copy publication,
dispositions, target advances, mid-rework member reclaim updating member
versions, CAS + exact-set rebind advancing plan revision, incremental runs
adding their assignment to `active.runs`, and per-required-role bound rework
closure), multi-batch closure/skip, sealing, separated post-seal reclaim and
exact-set rebind, partial or shared post-seal cycle batches, versioned paged
roster upload with reassembled-request digest/actor and live-version claim
verification, and delivery. -/
inductive JointStep : JointState → JointState → Prop
  | publishCopies
      (taskIDs : Nat → List String) (obs : Nat → String → ReviewCopyProgress.Observation)
      (orderRuns : List Nat) (finalCopies : Copies)
      (ok : Publications taskIDs obs copies orderRuns finalCopies) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining active finalCopies chain source cycle rows pages pending)
  | submitDisposition
      (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
      (r : ReviewReworkProgress.Run) (member : r ∈ active.runs)
      (orig : ReviewReworkProgress.Record)
      (room : ReviewAdvanceEvidence.revisionWritable (active.board.revision orig.pair.task) = true)
      (ok : ReviewReworkProgress.submit (w r) r (ledger active.board r.id) orig =
        some (ReviewDisposition.enc ⟨true, true, false⟩)) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining
                  {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
                  copies chain source cycle rows pages pending)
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
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining (nextBatch active c slot t) copies chain source cycle rows pages pending)
  | reclaimDuringRework
      (change : CycleChange)
      (can : change.authority.canReclaim = true)
      (listed : change.member ∈ source.memberIDs)
      (included : source.excluded change.member = false)
      (fresh : change.member ∉ pending.map CycleChange.member) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining active copies chain source
                  (updateCycle cycle change.member change.newCycle)
                  (advanceRowVersion rows change.member) pages (pending ++ [change]))
  | rebindDuringRework
      (expectedPlanRev : Nat) (proposed : List (Nat × String))
      (nonempty : pending ≠ [])
      (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (ok : planRebind plan plan.state
        (decide (expectedPlanRev = active.planRevision))
        (decide (proposed = expectedRebindMap pending)) true = some plan.state) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining
                  {active with planRevision := active.planRevision + 1}
                  copies chain (rebindMembers source pending)
                  cycle rows pages [])
  | refreshReworkMemberRevision
      (id delta : Nat) (d' : DeliverySnapshot)
      (listed : id ∈ source.memberIDs)
      (included : source.excluded id = false)
      (advanced : 0 < delta)
      (inReview : lookup "column" d'.lifecycle = some (enumV 3))
      (live : (lookup "excluded" d'.lifecycle == some (boolV true)) = false)
      (pub : ReviewedDelivery.published d'.publication = true)
      (currentGen : lookup "rgen" d'.publication = some (natV 1)) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining active copies chain source cycle
                  (applyReclaimedDelivery rows id delta d') pages pending)
  | followupRun
      (n : ReviewConclusion.Node) (runAssign : ReviewReworkProgress.Run)
      (members : List String) (excluded : String → Bool)
      (complete intact context : Bool)
      (obs : String → ReviewCopyProgress.Observation) (nextTable : ReviewCopyProgress.Table)
      (ran : executeFollowup n chain active.head members excluded complete intact context =
        some (ReviewRun.enc finalized))
      (published : Visits obs (fun _ => finalized) n.taskIDs nextTable) :
      JointStep (.rework plan completed remaining active copies chain source cycle rows pages pending)
                (.rework plan completed remaining
                  {active with runs := runAssign :: active.runs}
                  (saveCopies copies runAssign.id nextTable)
                  (n :: chain) source cycle rows pages pending)
  | finishRework
      (e : ReviewBatchClosure.Entry) (rest : List Action) (basis : String)
      (targetMatch : e.batch.target = active.head)
      (revMatch : e.batch.revision = active.revision)
      (requiredConclusions : ∀ role ∈ e.batch.required,
        ∃ n ∈ chain, ∃ r ∈ active.runs, ∃ vr ∈ e.view.runs,
          e.view.selected role = n.id ∧
          candidate chain n.id n.role basis n.commit = true ∧
          n.commit = active.head ∧
          vr.original.id = n.id ∧ vr.original.successful = true ∧
          vr.assignment = some r ∧ vr.ledger = ledger active.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger active.board r.id) r n.commit true = true ∧
          (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copies r.id id)) = true))
      (ledgersBound : ∀ r ∈ active.runs,
        ∃ vr ∈ e.view.runs, ∃ reviewed : String,
          vr.assignment = some r ∧
          (∀ n ∈ chain, vr.original.id = n.id → n.commit = reviewed) ∧
          vr.ledger = ledger active.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger active.board r.id) r reviewed false = true) :
      JointStep (.rework plan completed (Action.close e :: rest) active copies chain source cycle rows pages [])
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
      (proposed : List (Nat × String))
      (nonempty : pendingReclaims ≠ [])
      (ok : planRebind plan sealedState true (decide (proposed = expectedRebindMap pendingReclaims)) true =
        some sealedState) :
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
      (header : UploadHeader) (actor : UploadActor) (memberCommit : Nat → String)
      (large : ¬ WorkflowProgress.fits (rows.map SourceRow.goal))
      (sorted : Ordered pages)
      (bound : pages.flatMap (fun p => p.members) = rows.map fun r => (r.version, r.goal))
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.sealed plan completed sealedState source cycle rows pages [])
                (.pagedUpload plan completed sealedState source cycle rows
                  (reassembleRequest header actor memberCommit pages) actor [] pages true)
  | storeUploadPart
      (index : Nat) (page : UploadPage) (rest : List UploadPage)
      (ok : RosterAssembly.appendPage index stored.length
        (stored.length + (page :: rest).length) (decide (Ordered (stored ++ [page]))) = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored (page :: rest) fresh)
                (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord (stored ++ [page]) rest fresh)
  | repeatUploadPart
      (index : Nat) (page : UploadPage)
      (ok : RosterAssembly.repeatPage stored index page = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest fresh)
                (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest fresh)
  | expireUpload :
      JointStep (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest true)
                (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest false)
  | refreshUpload
      (current : List RosterAssembly.VersionedMember) (target revision generation : Bool)
      (ok : RosterAssembly.refresh true target revision generation
        (RosterAssembly.sameMembers ((stored ++ rest).flatMap (fun p => p.members.map Prod.fst)) current) = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest false)
                (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest true)
  | handoffCoordinator
      (nextCoord : UploadActor) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest fresh)
                (.pagedUpload plan completed sealedState source cycle rows uReq nextCoord stored rest fresh)
  | claimPagedUpload
      (o : ReviewedDelivery.Observation) (header : UploadHeader) (reqActor : UploadActor)
      (memberCommit : Nat → String)
      (commitOK : header.commit = o.target)
      (leaseOK : reqActor = liveCoord)
      (ticket : RosterAssembly.freshClaim fresh = true)
      (snapshotOK : RosterAssembly.acceptsSnapshot true (!stored.isEmpty) true
        (decide (reassembleRequest header reqActor memberCommit stored = uReq))
        (decide (reqActor = uReq.actor))
        (stored.flatMap (fun p => p.members.map Prod.fst)) (rows.map SourceRow.version) = true)
      (reserved : ReviewedDelivery.reserve plan sealedState
        (recordedWindow source completed.reverse cycle) o completed.reverse rows =
        GroupPushRecovery.record .reserved)
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start))
  | deliverStep
      (ok : WorkflowProgress.Step true b b') :
      JointStep (.delivery b) (.delivery b')

theorem step_preserves_intent (h : JointStep s t) : goals s = goals t := by
  cases h with
  | reclaimDuringRework _ _ _ _ _ => exact (advanceRowVersion_goals _ _).symm
  | refreshReworkMemberRevision _ _ _ _ _ _ _ _ _ _ => exact (applyReclaimedDelivery_goals _ _ _ _).symm
  | deliverStep ok => exact WorkflowProgress.step_preserves_intent ok
  | _ => rfl

theorem path_preserves_intent (p : Path JointStep s t) : goals s = goals t := by
  induction p with
  | nil => rfl
  | cons e _ ih => exact (step_preserves_intent e).trans ih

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

/-! ## Production boundary, CAS, and exact rebind refusals -/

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
    have hLast : change = c := by have := congrArg List.getLast? hList; simpa using this
    subst hLast; rw [launcherless] at can; simp [ExecutionAuthority.canReclaim] at can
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
    have hLast : change = c := by have := congrArg List.getLast? hList; simpa using this
    subst hLast; rw [running] at can; simp [ExecutionAuthority.canReclaim] at can
  | rebindCycles =>
    injection hTarget with _ _ _ _ _ _ _ hList
    exact List.append_ne_nil_of_right_ne_nil _ (List.cons_ne_nil change []) hList
  | _ => cases hTarget

/-! ## Numeric ceilings and explicit behavior at limits -/

theorem revision_ceiling_refuses_disposition
    (active : ReviewAdvanceRounds.Batch) (orig : ReviewReworkProgress.Record)
    (atLimit : active.board.revision orig.pair.task = 2^64 - 1) :
    ReviewAdvanceEvidence.revisionWritable (active.board.revision orig.pair.task) = false := by
  rw [atLimit, ReviewAdvanceEvidence.revision_writable _ (by omega)]; decide

theorem revision_ceiling_refuses_advance (n : Nat) (atLimit : n = 2^64 - 1) :
    ReviewAdvanceEvidence.revisionWritable n = false := by
  rw [atLimit, ReviewAdvanceEvidence.revision_writable _ (by omega)]; decide

theorem batch_slot_ceiling_refuses_reserve
    (p : Plan) (sealed : State) (w : SealWindow) (o : ReviewedDelivery.Observation)
    (slots : List Slot) (rows : List SourceRow) (atLimit : 2^32 ≤ p.closed.length) :
    ReviewedDelivery.reserve p sealed w o slots rows = none := by
  have notLt : ¬ (p.closed.length < 2^32) := Nat.not_lt.mpr atLimit
  simp [ReviewedDelivery.reserve, guard, notLt]

/-! ## Negative / safety theorems on the unified JointStep relation -/

theorem required_role_old_run_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (copies : Copies)
    (tip : ReviewConclusion.Node) (rs : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (tip :: rs))
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (pages : List UploadPage)
    (role : ReviewCycle.Role) (hReq : role ∈ e.batch.required)
    (old : ReviewConclusion.Node) (hOld : old ∈ rs)
    (pickedOld : e.view.selected role = old.id) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active copies (tip :: rs) source cycle rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle rows pages) := by
  intro h
  cases h with
  | finishRework _ _ basis _ _ reqConcl _ =>
    obtain ⟨n, hnMem, _, _, _, _, hSel, hCand, _⟩ := reqConcl role hReq
    rcases List.mem_cons.mp hnMem with rfl | hnOld
    · cases chainValid with
      | root => cases hOld
      | extend _ _ _ _ _ fresh _ _ => exact fresh old hOld (pickedOld.symm.trans hSel)
    · have hFalse := ReviewConclusion.old_conclusion_refused (role := n.role) (reason := basis) (passedAt := n.commit) chainValid hnOld
      exact Bool.false_ne_true (hFalse.symm.trans hCand)

theorem unrebound_reclaim_blocks_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (pages : List UploadPage)
    (pending : List CycleChange) (nonempty : pending ≠ []) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active copies chain source cycle rows pages pending)
                (.schedule plan completed (Action.close e :: rest) source cycle rows pages) := by
  intro h; cases h; exact nonempty rfl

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
  | true => simp only [rowOK, live, Sum.isRight, included, hEq, actionT]; simp [enumV]
  | false => simp only [rowOK, live, Sum.isRight, included, hEq, actionF]; simp [enumV]

theorem stale_member_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow)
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
    apply Bool.eq_false_iff.mpr; intro h
    exact Bool.false_ne_true (bad.symm.trans (List.all_eq_true.mp h r hr))
  unfold ReviewedDelivery.reserve
  cases h1 : (plan.count > 0 && plan.closed.length < 2^32) <;>
    cases h2 : (rows.map (fun (r : SourceRow) => r.version.id) == (recordedWindow source completed.reverse cycle).peers.map Peer.id) <;>
    simp [guard, allFalse]

theorem stale_member_cannot_claim_paged_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow)
    (o : ReviewedDelivery.Observation) (r : SourceRow) (hr : r ∈ rows)
    (stale : o.revision r.version.id ≠ r.version.revision ∨
      o.generation r.version.id ≠ r.version.generation) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows ≠ GroupPushRecovery.record .reserved := by
  rw [stale_member_cannot_reserve plan completed sealedState source cycle rows o r hr stale]
  intro h; cases h

theorem wrong_target_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow)
    (o : ReviewedDelivery.Observation) (r : SourceRow) (d : DeliverySnapshot)
    (hr : r ∈ rows) (live : r.member = .inr d) (included : source.excluded r.version.id = false)
    (ready : progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse = true)
    (wrong : effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse ≠ some o.target) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows = none := by
  have bad := ReviewedDelivery.wrong_target (recordedWindow source completed.reverse cycle) o r d live included wrong
  have allFalse : rows.all (rowOK (recordedWindow source completed.reverse cycle) o
      (effectiveTarget (recordedWindow source completed.reverse cycle) completed.reverse)
      (progressReady sealedState (recordedWindow source completed.reverse cycle) completed.reverse)) = false := by
    apply Bool.eq_false_iff.mpr; intro h; rw [ready] at h
    exact Bool.false_ne_true (bad.symm.trans (List.all_eq_true.mp h r hr))
  unfold ReviewedDelivery.reserve
  cases h1 : (plan.count > 0 && plan.closed.length < 2^32) <;>
    cases h2 : (rows.map (fun (r : SourceRow) => r.version.id) == (recordedWindow source completed.reverse cycle).peers.map Peer.id) <;>
    simp [guard, allFalse]

theorem pending_withdrawal_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (o : ReviewedDelivery.Observation)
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
    apply Bool.eq_false_iff.mpr; intro h; rw [notReady] at h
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
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (o : ReviewedDelivery.Observation)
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
    apply Bool.eq_false_iff.mpr; intro h; rw [notReady] at h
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

theorem lift_delivery {b b' : WorkflowProgress.Board} (p : Path (WorkflowProgress.Step true) b b') :
    Path JointStep (.delivery b) (.delivery b') :=
  p.lift JointState.delivery JointStep.deliverStep

private theorem lift_rework_rounds (plan : Plan) (completed : List Slot) (remaining : List Action)
    (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow) (pages : List UploadPage)
    (pending : List CycleChange) (members : List String) (slot : Nat) (cs : List Correction)
    {b final : ReviewAdvanceRounds.Batch}
    (steps : ReviewAdvanceRounds.Steps members slot b cs final) :
    Path JointStep
      (.rework plan completed remaining b copies chain source cycle rows pages pending)
      (.rework plan completed remaining final copies chain source cycle rows pages pending) := by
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
    simp [nextBatch] at ih ⊢; omega

private theorem ordered_prefix (ps rest : List UploadPage) (h : Ordered (ps ++ rest)) : Ordered ps := by
  have append : (pageIDs ps ++ pageIDs rest).Pairwise (· < ·) := by simpa [Ordered, pageIDs] using h
  exact (List.pairwise_append.mp append).1

theorem send_upload_pages (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String) (rows : List SourceRow)
    (uReq : UploadRequest) (liveCoord : UploadActor) (fresh : Bool)
    (stored rest : List UploadPage) (sorted : Ordered (stored ++ rest)) :
    Path JointStep
      (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord stored rest fresh)
      (.pagedUpload plan completed sealedState source cycle rows uReq liveCoord (stored ++ rest) [] fresh) := by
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
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (memberCommit : Nat → String)
    (headerCommit : header.commit = o.target)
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
      intro hEmpty; subst hEmpty
      have hRowsNil : rows = [] := by cases rows with | nil => rfl | cons _ _ => simp at frozen
      subst hRowsNil; simp at live
    let uReq : UploadRequest := reassembleRequest header actor memberCommit pages
    have snapOK : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true
        (decide (reassembleRequest header actor memberCommit pages = uReq))
        (decide (actor = uReq.actor))
        (pages.flatMap (fun p => p.members.map Prod.fst)) (rows.map SourceRow.version) = true := by
      simp [RosterAssembly.acceptsSnapshot, RosterAssembly.complete_claim, nonempty, sameRoster, uReq, reassembleRequest]
    have ticket : RosterAssembly.freshClaim true = true := by decide
    have pStart : JointStep (.sealed plan completed sealedState source cycle rows pages [])
        (.pagedUpload plan completed sealedState source cycle rows uReq actor [] pages true) :=
      .startPagedUpload header actor memberCommit hFits ordered frozen live
    have pSend : Path JointStep
        (.pagedUpload plan completed sealedState source cycle rows uReq actor [] pages true)
        (.pagedUpload plan completed sealedState source cycle rows uReq actor pages [] true) :=
      send_upload_pages plan completed sealedState source cycle rows uReq actor true [] pages (by simpa using ordered)
    have pClaim : JointStep
        (.pagedUpload plan completed sealedState source cycle rows uReq actor pages [] true)
        (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) :=
      .claimPagedUpload o header actor memberCommit headerCommit rfl ticket snapOK reserved live
    exact ⟨.delivery term, .cons pStart (pSend.append (.cons pClaim (lift_delivery delivPath))), termOut⟩

/-! ## Unified progress theorems -/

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
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (memberCommit : Nat → String)
    (headerCommit : header.commit = o.target)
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
    rows pages o header actor memberCommit headerCommit (by simpa [revEq] using reservedOK) live frozen ordered
  exact ⟨term, p1.append (.cons p2 p3), out⟩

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
    (followup : ReviewConclusion.Node) (followupAssign : ReviewReworkProgress.Run)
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
    (entrySelectsAll : ∀ role ∈ e.batch.required, e.view.selected role = followup.id)
    (entryFollowupRun : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot active cs finalActive →
      ∃ vr ∈ e.view.runs, vr.original.id = followup.id ∧ vr.original.successful = true ∧
        vr.assignment = some followupAssign ∧ vr.ledger = ledger finalActive.board followupAssign.id ∧
        vr.readable = true ∧
        runConclusionReady (ledger finalActive.board followupAssign.id) followupAssign followup.commit true = true ∧
        runConclusionReady (ledger finalActive.board followupAssign.id) followupAssign followup.commit false = true)
    (entryLedgers : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot active cs finalActive →
      ∀ r ∈ finalActive.runs,
        ∃ vr ∈ e.view.runs, ∃ reviewed : String,
          vr.assignment = some r ∧
          (∀ n ∈ followup :: headNode :: olderNodes, vr.original.id = n.id → n.commit = reviewed) ∧
          vr.ledger = ledger finalActive.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger finalActive.board r.id) r reviewed false = true)
    (source : SealWindow) (cycle : Nat → String)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs (Action.close e :: rest))
    (p : Plan) (count : p.count = rs.length + (Action.close e :: rest).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: rest).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: rest), ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow source (order rs (Action.close e :: rest)) cycle))
    (rows : List SourceRow) (pages : List UploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (memberCommit : Nat → String)
    (headerCommit : header.commit = o.target)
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
        (.rework p rs (Action.close e :: rest) active copies (headNode :: olderNodes) source cycle rows pages []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  obtain ⟨finalActive, reworkSteps, _, _, _, _, _⟩ :=
    ReviewAdvanceRounds.finish_rounds members slot cs active last limit sizes unclosed
      revRoom planRoom cardRoom aligned available priorAuthors readback
  have headEq := rework_steps_head reworkSteps
  have revEq := rework_steps_revision reworkSteps
  have pRework := lift_rework_rounds p rs (Action.close e :: rest) copies (headNode :: olderNodes)
    source cycle rows pages [] members slot cs reworkSteps
  obtain ⟨ranOK, nextChain, nextTable, visitsOK, copiesComplete⟩ :=
    ReviewConclusion.publish_successor followup headNode olderNodes chainValid named fresh
      link prevCommit binding finalActive.head members excludedName (followupCommit.trans headEq.symm)
      followupPass rosterOK uniqueTasks nonemptyTasks parentCopies oldNonempty parentSettled
      copyObs copyReady
  let withFollowup : ReviewAdvanceRounds.Batch := {finalActive with runs := followupAssign :: finalActive.runs}
  have pFollowup : JointStep
      (.rework p rs (Action.close e :: rest) finalActive copies (headNode :: olderNodes) source cycle rows pages [])
      (.rework p rs (Action.close e :: rest) withFollowup (saveCopies copies followupAssign.id nextTable)
        (followup :: headNode :: olderNodes) source cycle rows pages []) :=
    .followupRun followup followupAssign members excludedName _ true true copyObs nextTable ranOK visitsOK
  have tipOK := ReviewConclusion.tip_can_be_selected nextChain followupPass basisOK followupValidCommit
  have copiesAll : followup.taskIDs.all (fun id => completeCopy (ReviewRun.enc (nextTable id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copiesComplete).2
  have copiesSaved : ∀ id ∈ followup.taskIDs,
      completeCopy (ReviewRun.enc (saveCopies copies followupAssign.id nextTable followupAssign.id id)) = true := by
    intro id hid; simpa [saveCopies] using List.all_eq_true.mp copiesAll id hid
  obtain ⟨vrF, hVrFMem, hVrFId, hVrFSucc, hVrFAssign, hVrFLedger, hVrFRead, hVrFTip, hVrFPrior⟩ :=
    entryFollowupRun finalActive reworkSteps
  have reqConcl : ∀ role ∈ e.batch.required,
      ∃ n ∈ followup :: headNode :: olderNodes, ∃ r ∈ withFollowup.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧
        candidate (followup :: headNode :: olderNodes) n.id n.role basis n.commit = true ∧
        n.commit = withFollowup.head ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger withFollowup.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger withFollowup.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (saveCopies copies followupAssign.id nextTable r.id id)) = true) :=
    fun role hReq => ⟨followup, List.mem_cons_self .., followupAssign, List.mem_cons_self ..,
      vrF, hVrFMem, entrySelectsAll role hReq, tipOK, followupCommit.trans headEq.symm,
      hVrFId, hVrFSucc, hVrFAssign, hVrFLedger, hVrFRead, hVrFTip, copiesSaved⟩
  have allLedgers : ∀ r ∈ withFollowup.runs,
      ∃ vr ∈ e.view.runs, ∃ reviewed : String,
        vr.assignment = some r ∧
        (∀ n ∈ followup :: headNode :: olderNodes, vr.original.id = n.id → n.commit = reviewed) ∧
        vr.ledger = ledger withFollowup.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger withFollowup.board r.id) r reviewed false = true := by
    intro r hr
    rcases List.mem_cons.mp hr with rfl | hrOld
    · refine ⟨vrF, hVrFMem, followup.commit, hVrFAssign, ?_, hVrFLedger, hVrFRead, hVrFPrior⟩
      intro n hnMem hnId
      rcases List.mem_cons.mp hnMem with rfl | hnOld
      · rfl
      · exact False.elim (fresh n hnOld (hnId.symm.trans hVrFId))
    · exact entryLedgers finalActive reworkSteps r hrOld
  have pFinish : JointStep
      (.rework p rs (Action.close e :: rest) withFollowup (saveCopies copies followupAssign.id nextTable)
        (followup :: headNode :: olderNodes) source cycle rows pages [])
      (.schedule p rs (Action.close e :: rest) source cycle rows pages) :=
    .finishRework e rest basis (entryTarget.trans headEq.symm) (entryRev.trans revEq.symm) reqConcl allLedgers
  obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish source cycle history inputs p count nonempty
    slots representable debts ready rows pages o header actor memberCommit headerCommit target roster versions
    withdrawn memberStanding live frozen ordered
  exact ⟨term, pRework.append (.cons pFollowup (.cons pFinish pSched)), out⟩

def audited := [
  ``advanceRowVersion_goals,
  ``applyReclaimedDelivery_goals,
  ``step_preserves_intent,
  ``path_preserves_intent,
  ``deliver_intent_cannot_borrow_archive,
  ``launcherless_active_cannot_reclaim,
  ``unstopped_launcher_cannot_reclaim,
  ``revision_ceiling_refuses_disposition,
  ``revision_ceiling_refuses_advance,
  ``batch_slot_ceiling_refuses_reserve,
  ``required_role_old_run_cannot_finish_rework,
  ``unrebound_reclaim_blocks_finish_rework,
  ``stale_member_cannot_reserve,
  ``stale_member_cannot_claim_paged_upload,
  ``wrong_target_cannot_reserve,
  ``pending_withdrawal_cannot_reserve,
  ``old_conclusion_cannot_finish_rework,
  ``unclosed_or_unsealed_cannot_reserve,
  ``schedule_prefix_can_finish,
  ``rework_prefix_can_finish
]

end KanderFormal.Proofs.JointReviewProgress

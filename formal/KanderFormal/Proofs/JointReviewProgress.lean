import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.ReviewAdvanceRounds
import KanderFormal.Proofs.ReviewCopyProgress
import KanderFormal.Proofs.ReviewConclusion
import KanderFormal.Proofs.ReviewReclaimCycle
import KanderFormal.Proofs.Dispatch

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
  newExecutionID : String
  deriving DecidableEq

/-- A delivery record actually published by `publishReclaimedDelivery` under the
member's active reclaimed claim (`claimExec`), binding member, execution ID,
generation, published card revision, and delivery commit in one record. -/
structure PublishedDeliveryRecord where
  memberID : Nat
  executionID : String
  generation : Nat
  publishedRevision : Nat
  deliveryCommit : String
  deriving DecidableEq

/-- The deterministic `PublishedDeliveryRecord` produced after a mid-rework
reclaim advances `(R, G)` to `(R + 1, G + 1)` and `publishReclaimedDelivery`
publishes `delivCommit` at `(R + 2, G + 1)`. -/
def reclaimedPubRecord (change : CycleChange) (memberRow : SourceRow) (delivCommit : String) :
    PublishedDeliveryRecord :=
  ⟨change.member, change.newExecutionID, memberRow.version.generation + 1, memberRow.version.revision + 2, delivCommit⟩

/-- Per-member live claim execution ID (distinct from the review cycle digest),
published delivery record (cleared on reclaim until the new execution publishes),
and latest verified delivery execution/generation during an open rework batch. -/
structure ReworkExecState where
  claimExec : Nat → String
  publishedDelivery : Nat → Option PublishedDeliveryRecord
  deliveredExec : Nat → String
  deliveredGen : Nat → Nat
  dispatch : Nat → Dispatch.Dp

def updateDp (m : Nat → Dispatch.Dp) (id : Nat) (v : Dispatch.Dp) : Nat → Dispatch.Dp :=
  fun k => if k = id then v else m k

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

/-- One member entry stored inside an uploaded roster page, carrying its
versioned identity, `DeliveryCommit`, and authorized `Goal`. -/
structure DeliveredMember where
  version : RosterAssembly.VersionedMember
  deliveryCommit : String
  goal : Goal
  deriving DecidableEq

/-- Uploaded roster page storing `DeliveredMember` entries (including
`DeliveryCommit`) and containment `edges` under `RosterAssembly.partOK`. -/
abbrev DeliveryUploadPage := RosterAssembly.Page DeliveredMember

def deliveryPageIDs (ps : List DeliveryUploadPage) : List Nat :=
  ps.flatMap fun p => p.members.map fun m => m.version.id

abbrev DeliveryOrdered (ps : List DeliveryUploadPage) := (deliveryPageIDs ps).Pairwise (· < ·)

def stripDeliveryCommit (p : DeliveryUploadPage) : UploadPage :=
  ⟨p.members.map fun m => (m.version, m.goal), p.edges, by simpa using p.bounded⟩

/-- Project a `DeliverySnapshot` deterministically from a verified
`PublishedDeliveryRecord` (no caller-supplied snapshot). -/
def snapshotFromRecord (_ : PublishedDeliveryRecord) (reviewCopy : State) : DeliverySnapshot :=
  ⟨[("column", enumV 3), ("excluded", boolV false)],
   [("rec", enumV 1), ("rgen", natV 1), ("rrev", natV 1), ("latest", enumV 1), ("everDelivered", boolV true)],
   reviewCopy⟩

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
reclaims awaiting CAS + exact-set rebind and per-run reviewed-commit bindings),
multi-batch scheduling and closure, sealed-plan multi-member reclaim/rebind,
versioned paged roster upload bound to a semantic `UploadRequest` and an
independent live coordinator lease, and delivery to terminal outcomes. -/
inductive JointState where
  | rework
      (plan : Plan) (completed : List Slot) (later : List Action)
      (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String))
      (copies : Copies) (chain : List ReviewConclusion.Node)
      (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
      (rows : List SourceRow) (pendingReclaims : List CycleChange)
  | schedule
      (plan : Plan) (completed : List Slot) (remaining : List Action)
      (source : SealWindow) (cycle : Nat → String)
      (pubDeliveries : Nat → Option PublishedDeliveryRecord)
      (rows : List SourceRow)
  | sealed
      (plan : Plan) (completed : List Slot) (sealedState : State)
      (source : SealWindow) (cycle : Nat → String)
      (pubDeliveries : Nat → Option PublishedDeliveryRecord)
      (rows : List SourceRow) (pendingReclaims : List CycleChange)
  | deliveryReady
      (plan : Plan) (completed : List Slot) (sealedState : State)
      (source : SealWindow) (cycle : Nat → String)
      (pubDeliveries : Nat → Option PublishedDeliveryRecord)
      (rows : List SourceRow) (pages : List DeliveryUploadPage)
  | pagedUpload
      (plan : Plan) (completed : List Slot) (sealedState : State)
      (source : SealWindow) (cycle : Nat → String)
      (pubDeliveries : Nat → Option PublishedDeliveryRecord)
      (rows : List SourceRow) (uploadReq : UploadRequest) (liveCoord : UploadActor)
      (stored remaining : List DeliveryUploadPage) (fresh : Bool)
  | delivery (board : WorkflowProgress.Board)

def goals : JointState → List Goal
  | .rework _ _ _ _ _ _ _ _ _ _ rows _ => rows.map SourceRow.goal
  | .schedule _ _ _ _ _ _ rows => rows.map SourceRow.goal
  | .sealed _ _ _ _ _ _ rows _ => rows.map SourceRow.goal
  | .deliveryReady _ _ _ _ _ _ rows _ => rows.map SourceRow.goal
  | .pagedUpload _ _ _ _ _ _ rows _ _ _ _ _ => rows.map SourceRow.goal
  | .delivery b => WorkflowProgress.goals b

def outcomes : JointState → Option (List Goal)
  | .rework .. | .schedule .. | .sealed .. | .deliveryReady .. | .pagedUpload .. => none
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

/-- Update a reclaimed member's card revision to the observed post-reclaim
revision and install its verified new-execution `DeliverySnapshot` while
preserving `generation` and every member's `Goal`. -/
def applyReclaimedDelivery (rows : List SourceRow) (memberID observedRev : Nat) (d' : DeliverySnapshot) : List SourceRow :=
  rows.map fun r =>
    if r.version.id = memberID then
      {r with
        version := {r.version with revision := observedRev}
        member := r.member.map id fun _ => d'}
    else r

theorem applyReclaimedDelivery_goals (rows : List SourceRow) (id observedRev : Nat) (d' : DeliverySnapshot) :
    (applyReclaimedDelivery rows id observedRev d').map SourceRow.goal = rows.map SourceRow.goal := by
  simp only [applyReclaimedDelivery, List.map_map, Function.comp_def]
  apply List.map_congr_left
  intro r _
  split
  · cases hM : r.member <;> simp [SourceRow.goal, hM]
  · rfl

/-- Record a verified original `(origID, origCommit)` for `runID`. -/
def recordOriginal (origs : Nat → Option (String × String)) (runID : Nat)
    (orig : String × String) : Nat → Option (String × String) :=
  fun k => if k = runID then some orig else origs k

/-- Record a round's newly published verified originals `(r, n)` in `origs`. -/
def recordOriginals (origs : Nat → Option (String × String))
    (pubs : List (ReviewReworkProgress.Run × ReviewConclusion.Node)) :
    Nat → Option (String × String) :=
  pubs.foldl (fun acc p => recordOriginal acc p.1.id (p.2.id, p.2.commit)) origs

def recordRoundOriginals (origs : Nat → Option (String × String)) :
    List (Correction × List (ReviewReworkProgress.Run × ReviewConclusion.Node)) →
    (Nat → Option (String × String))
  | [] => origs
  | (_, pubs) :: rest => recordRoundOriginals (recordOriginals origs pubs) rest

def roundOriginalsValid (origs : Nat → Option (String × String)) :
    List (Correction × List (ReviewReworkProgress.Run × ReviewConclusion.Node)) → Prop
  | [] => True
  | (c, pubs) :: rest =>
    pubs.map Prod.fst = c.published ∧
    (∀ p ∈ pubs, p.2.id ≠ "" ∧ p.2.commit = c.change.previous ∧
      ∀ prev, origs p.1.id = some prev → prev = (p.2.id, p.2.commit)) ∧
    roundOriginalsValid (recordOriginals origs pubs) rest

/-- Update a per-member Nat map at `id`. -/
def updateNat (f : Nat → Nat) (id : Nat) (v : Nat) : Nat → Nat :=
  fun k => if k = id then v else f k

def updateOpt {α : Type} (f : Nat → Option α) (id : Nat) (v : Option α) : Nat → Option α :=
  fun k => if k = id then v else f k

/-- Advance only a member's card revision by 1 (when publishing a delivery). -/
def bumpRowRevision (rows : List SourceRow) (memberID : Nat) : List SourceRow :=
  rows.map fun r =>
    if r.version.id = memberID then
      {r with version := {r.version with revision := r.version.revision + 1}}
    else r

theorem bumpRowRevision_goals (rows : List SourceRow) (id : Nat) :
    (bumpRowRevision rows id).map SourceRow.goal = rows.map SourceRow.goal := by
  simp only [bumpRowRevision, List.map_map, Function.comp_def]
  apply List.map_congr_left
  intro r _; split <;> rfl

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

/-- Dispatch-preparation eligibility check (`dispatch_evidence_problems.go`):
base commit equals current head, run lies on `chain`, and no successor supersedes it. -/
def fixDispatchEligible (activeHead : String) (chain : List ReviewConclusion.Node)
    (baseCommit : String) (runNode : ReviewConclusion.Node) : Bool :=
  decide (baseCommit = activeHead) && chain.any (fun n => n.id == runNode.id && n.commit == runNode.commit) &&
    chain.all (fun n => n.previous != runNode.id)

/-- Semantic request reassembled at paged-upload claim time solely from the
request header, actor, and the stored `DeliveryUploadPage`s (both member
versions + `DeliveryCommit` and containment `edges`). -/
def reassembleRequest (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) : UploadRequest :=
  ⟨header, actor,
    stored.flatMap (fun p => p.members.map fun m => (m.version, m.deliveryCommit)),
    stored.flatMap (fun p => p.edges)⟩

/-- Every uploaded member entry whose card has a recorded
`PublishedDeliveryRecord` must carry that record's `deliveryCommit` and
`generation`. -/
def publishedPagesMatch (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (pages : List DeliveryUploadPage) : Prop :=
  ∀ p ∈ pages, ∀ m ∈ p.members, ∀ rec,
    pubDeliveries m.version.id = some rec →
    m.deliveryCommit = rec.deliveryCommit ∧ m.version.generation = rec.generation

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
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later active origs finalCopies chain source cycle execs rows pending)
  | prepareFixDispatch (memberID : Nat) (r : ReviewReworkProgress.Run) (baseCommit : String)
      (runNode : ReviewConclusion.Node) (params : Params) (col : Nat) (dpPrep : Dispatch.Dp)
      (origMatch : origs r.id = some (runNode.id, runNode.commit))
      (eligible : fixDispatchEligible active.head chain baseCommit runNode = true)
      (prepOK : step Dispatch.M params (Dispatch.enc (execs.dispatch memberID))
        ⟨"prepare", [enumV 0, enumV col, boolV true, boolV true]⟩ = some (Dispatch.enc dpPrep)) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later active origs copies chain source cycle
                  {execs with dispatch := updateDp execs.dispatch memberID dpPrep} rows pending)
  | acceptFixDispatch (memberID : Nat) (params : Params) (ar ae : Nat) (dpAcc : Dispatch.Dp)
      (accOK : step Dispatch.M params (Dispatch.enc (execs.dispatch memberID))
        ⟨"accept", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dpAcc)) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later active origs copies chain source cycle
                  {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending)
  | submitDisposition (w : ReviewReworkProgress.Run → ReviewReworkProgress.Window)
      (r : ReviewReworkProgress.Run) (member : r ∈ active.runs) (orig : ReviewReworkProgress.Record)
      (params : Params) (ar ae : Nat)
      (authOK : step Dispatch.M params (Dispatch.enc (execs.dispatch orig.pair.task))
        ⟨"exec", [natV ar, natV ae, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc (execs.dispatch orig.pair.task)))
      (room : ReviewAdvanceEvidence.revisionWritable (active.board.revision orig.pair.task) = true)
      (ok : ReviewReworkProgress.submit (w r) r (ledger active.board r.id) orig = some (ReviewDisposition.enc ⟨true, true, false⟩)) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later
                  {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
                  origs copies chain source cycle execs rows pending)
  | advanceBatch
      (members : List String) (slot : Nat) (c : Correction)
      (pubOrigs : List (ReviewReworkProgress.Run × ReviewConclusion.Node))
      (t : ReviewBatchDispositions.Board)
      (revRoom : ReviewAdvanceEvidence.revisionWritable active.revision = true)
      (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (aligned : active.planTarget = c.change.previous)
      (pubMatch : pubOrigs.map Prod.fst = c.published)
      (pubValid : ∀ p ∈ pubOrigs, p.2.id ≠ "" ∧ p.2.commit = c.change.previous ∧
        ∀ prev, origs p.1.id = some prev → prev = (p.2.id, p.2.commit))
      (writes : CheckedActions c.window (c.published ++ active.runs) (observedBoard active.board c) t)
      (copyRoom : ∀ task ∈ c.planCopies, ReviewAdvanceEvidence.revisionWritable (t.revision task) = true)
      (ok : ReviewBatchDispositions.advance active.plan slot (c.request active members)
        ((c.published ++ active.runs).all fun r => ReviewReworkProgress.dispositionsPresent (ledger t r.id) r) =
        some ({active.plan with touched := active.plan.touched.set slot true}.state)) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later (nextBatch active c slot t)
                  (recordOriginals origs pubOrigs) copies chain source cycle execs rows pending)
  | reclaimDuringRework
      (change : CycleChange)
      (can : change.authority.canReclaim = true)
      (listed : change.member ∈ source.memberIDs)
      (included : source.excluded change.member = false)
      (fresh : change.member ∉ pending.map CycleChange.member) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later active origs copies chain source
                  (updateCycle cycle change.member change.newCycle)
                  {execs with
                    claimExec := updateCycle execs.claimExec change.member change.newExecutionID
                    publishedDelivery := updateOpt execs.publishedDelivery change.member none}
                  (advanceRowVersion rows change.member) (pending ++ [change]))
  | rebindDuringRework
      (expectedPlanRev : Nat) (proposed : List (Nat × String))
      (nonempty : pending ≠ [])
      (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (ok : planRebind plan plan.state
        (decide (expectedPlanRev = active.planRevision))
        (decide (proposed = expectedRebindMap pending)) true = some plan.state) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later
                  {active with planRevision := active.planRevision + 1}
                  origs copies chain (rebindMembers source pending)
                  cycle execs rows [])
  | publishReclaimedDelivery
      (id : Nat) (deliveryCommit : String) (r : SourceRow)
      (listed : id ∈ source.memberIDs)
      (included : source.excluded id = false)
      (inRows : r ∈ rows) (sameID : r.version.id = id)
      (nonemptyCommit : deliveryCommit ≠ "") :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later active origs copies chain source cycle
                  {execs with
                    publishedDelivery := updateOpt execs.publishedDelivery id (some ⟨id, execs.claimExec id, r.version.generation, r.version.revision + 1, deliveryCommit⟩)}
                  (bumpRowRevision rows id) pending)
  | refreshReworkMemberRevision
      (id : Nat) (rec : PublishedDeliveryRecord) (reviewCopy : State)
      (listed : id ∈ source.memberIDs)
      (included : source.excluded id = false)
      (hasPub : execs.publishedDelivery id = some rec)
      (sameMember : rec.memberID = id)
      (matchesExec : rec.executionID = execs.claimExec id)
      (matchesGen : ∀ r ∈ rows, r.version.id = id → rec.generation = r.version.generation)
      (matchesRev : ∀ r ∈ rows, r.version.id = id → r.version.revision = rec.publishedRevision) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later active origs copies chain source cycle
                  {execs with
                    deliveredExec := updateCycle execs.deliveredExec id rec.executionID
                    deliveredGen := updateNat execs.deliveredGen id rec.generation}
                  (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy))
                  pending)
  | followupRun
      (n : ReviewConclusion.Node) (runAssign : ReviewReworkProgress.Run)
      (members : List String) (excluded : String → Bool)
      (complete intact context : Bool)
      (obs : String → ReviewCopyProgress.Observation) (nextTable : ReviewCopyProgress.Table)
      (consistent : ∀ prev, origs runAssign.id = some prev → prev = (n.id, n.commit))
      (ran : executeFollowup n chain active.head members excluded complete intact context =
        some (ReviewRun.enc finalized))
      (published : Visits obs (fun _ => finalized) n.taskIDs nextTable) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later
                  {active with runs := runAssign :: active.runs}
                  (recordOriginal origs runAssign.id (n.id, n.commit))
                  (saveCopies copies runAssign.id nextTable)
                  (n :: chain) source cycle execs rows pending)
  | finishRework
      (e : ReviewBatchClosure.Entry) (later : List Action) (basis : String)
      (targetMatch : e.batch.target = active.head)
      (revMatch : e.batch.revision = active.revision)
      (requiredConclusions : ∀ role ∈ e.batch.required,
        ∃ n ∈ chain, ∃ r ∈ active.runs, ∃ vr ∈ e.view.runs,
          e.view.selected role = n.id ∧
          candidate chain n.id n.role basis n.commit = true ∧
          n.commit = active.head ∧
          origs r.id = some (n.id, n.commit) ∧
          vr.original.id = n.id ∧ vr.original.successful = true ∧
          vr.assignment = some r ∧ vr.ledger = ledger active.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger active.board r.id) r n.commit true = true ∧
          (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copies r.id id)) = true))
      (ledgersBound : ∀ r ∈ active.runs,
        ∃ origID origCommit : String, origs r.id = some (origID, origCommit) ∧
        ∃ vr ∈ e.view.runs,
          vr.original.id = origID ∧
          vr.assignment = some r ∧
          vr.ledger = ledger active.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger active.board r.id) r origCommit false = true) :
      JointStep (.rework plan completed later active origs copies chain source cycle execs rows [])
                (.schedule plan completed (Action.close e :: later) source cycle execs.publishedDelivery rows)
  | stepBatch
      (a : Action) (rest : List Action)
      (ok : a.apply source.excluded plan completed = some (a.after plan completed.length).state) :
      JointStep (.schedule plan completed (a :: rest) source cycle pubDeliveries rows)
                (.schedule (a.after plan completed.length) (a.slot :: completed) rest source cycle pubDeliveries rows)
  | sealPlan
      (sealedState : State)
      (ok : finishSeal plan (recordedWindow source completed.reverse cycle) = some sealedState) :
      JointStep (.schedule plan completed [] source cycle pubDeliveries rows)
                (.sealed plan completed sealedState source cycle pubDeliveries rows [])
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
      JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pendingReclaims)
                (.sealed plan completed sealedState source
                  (updateCycle cycle change.member change.newCycle)
                  pubDeliveries rows (pendingReclaims ++ [change]))
  | rebindCycles
      (proposed : List (Nat × String))
      (nonempty : pendingReclaims ≠ [])
      (ok : planRebind plan sealedState true (decide (proposed = expectedRebindMap pendingReclaims)) true =
        some sealedState) :
      JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pendingReclaims)
                (.sealed plan completed sealedState
                  (rebindMembers source pendingReclaims)
                  cycle pubDeliveries rows [])
  | appendCycleBatch
      (member : Nat) (nextAction : Action) (nextState : State) (roles : Nat → Bool)
      (listed : member ∈ source.memberIDs)
      (included : source.excluded member = false)
      (owed : ReviewObligation.cycMissing (source.member member) = true)
      (room : plan.count < plan.closed.length)
      (named : member ∈ nextAction.slot.batch.members)
      (ok : planAppendCycle plan sealedState (ReviewObligation.cycMissing (source.member member)) =
        some nextState) :
      JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows [])
                (.schedule
                  {plan with
                    count := plan.count + 1
                    closed := plan.closed.set plan.count false ++ [false]
                    touched := plan.touched.set plan.count false ++ [false]}
                  completed [nextAction]
                  (addBatchMembers source nextAction.slot.batch.members roles)
                  cycle pubDeliveries rows)
  | prepareDelivery
      (pages : List DeliveryUploadPage) :
      JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows [])
                (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
  | discardDeliveryRoster :
      JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
                (.sealed plan completed sealedState source cycle pubDeliveries rows [])
  | reserveDirect
      (o : ReviewedDelivery.Observation)
      (small : WorkflowProgress.fits (rows.map SourceRow.goal))
      (bound : pages.flatMap (fun p => p.members.map fun m => (m.version, m.goal)) =
        rows.map fun r => (r.version, r.goal))
      (publishedOK : publishedPagesMatch pubDeliveries pages)
      (reserved : ReviewedDelivery.reserve plan sealedState
        (recordedWindow source completed.reverse cycle) o completed.reverse rows =
        GroupPushRecovery.record .reserved)
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start))
  | startPagedUpload
      (header : UploadHeader) (actor : UploadActor)
      (large : ¬ WorkflowProgress.fits (rows.map SourceRow.goal))
      (sorted : DeliveryOrdered pages)
      (publishedOK : publishedPagesMatch pubDeliveries pages)
      (bound : pages.flatMap (fun p => p.members.map fun m => (m.version, m.goal)) =
        rows.map fun r => (r.version, r.goal))
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows
                  (reassembleRequest header actor pages) actor [] pages true)
  | storeUploadPart
      (index : Nat) (page : DeliveryUploadPage) (rest : List DeliveryUploadPage)
      (ok : RosterAssembly.appendPage index stored.length
        (stored.length + (page :: rest).length) (decide (DeliveryOrdered (stored ++ [page]))) = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored (page :: rest) fresh)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord (stored ++ [page]) rest fresh)
  | repeatUploadPart
      (index : Nat) (page : DeliveryUploadPage)
      (ok : RosterAssembly.repeatPage stored index page = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest fresh)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest fresh)
  | expireUpload :
      JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest true)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest false)
  | refreshUpload
      (current : List RosterAssembly.VersionedMember) (target revision generation : Bool)
      (ok : RosterAssembly.refresh true target revision generation
        (RosterAssembly.sameMembers ((stored ++ rest).flatMap (fun p => p.members.map DeliveredMember.version)) current) = true) :
      JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest false)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest true)
  | handoffCoordinator
      (nextCoord : UploadActor) :
      JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest fresh)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq nextCoord stored rest fresh)
  | claimPagedUpload
      (o : ReviewedDelivery.Observation) (header : UploadHeader) (reqActor : UploadActor)
      (commitOK : header.commit = o.target)
      (leaseOK : reqActor = liveCoord)
      (ticket : RosterAssembly.freshClaim fresh = true)
      (publishedOK : publishedPagesMatch pubDeliveries stored)
      (snapshotOK : RosterAssembly.acceptsSnapshot true (!stored.isEmpty) true
        (decide (reassembleRequest header reqActor stored = uReq))
        (decide (reqActor = uReq.actor))
        (stored.flatMap (fun p => p.members.map DeliveredMember.version)) (rows.map SourceRow.version) = true)
      (reserved : ReviewedDelivery.reserve plan sealedState
        (recordedWindow source completed.reverse cycle) o completed.reverse rows =
        GroupPushRecovery.record .reserved)
      (live : 0 < (rows.map SourceRow.goal).count .deliver) :
      JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start))
  | deliverStep
      (ok : WorkflowProgress.Step true b b') :
      JointStep (.delivery b) (.delivery b')

theorem step_preserves_intent (h : JointStep s t) : goals s = goals t := by
  cases h with
  | reclaimDuringRework _ _ _ _ _ => exact (advanceRowVersion_goals _ _).symm
  | publishReclaimedDelivery _ _ _ _ _ _ _ _ => exact (bumpRowRevision_goals _ _).symm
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
  | rework | schedule | sealed | deliveryReady | pagedUpload => simp [outcomes] at out
  | delivery b =>
    have eqOut : gs = WorkflowProgress.goals b := WorkflowProgress.outcomes_eq_goals out
    rw [eqOut]
    change (goals (.delivery b))[i]? ≠ some .cancel
    rw [← same, want]
    decide

/-! ## Lifting sub-paths into the unified `JointStep` relation -/

theorem lift_schedule (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow)
    {p final : Plan} {rs : List Slot} {es : List Action}
    (steps : ReviewBatchSchedule.Steps source.excluded p rs es final) :
    Path JointStep
      (.schedule p rs es source cycle pubDeliveries rows)
      (.schedule final (order rs es).reverse [] source cycle pubDeliveries rows) := by
  induction steps with
  | stop => simpa [order] using Path.nil (r := JointStep) (.schedule _ _ [] source cycle pubDeliveries rows)
  | cons run _ ih =>
    exact .cons (.stepBatch _ _ run) (by simpa [order, List.append_assoc] using ih)

theorem lift_delivery {b b' : WorkflowProgress.Board} (p : Path (WorkflowProgress.Step true) b b') :
    Path JointStep (.delivery b) (.delivery b') :=
  p.lift JointState.delivery JointStep.deliverStep

theorem lift_rework_rounds (plan : Plan) (completed : List Slot) (later : List Action)
    (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow)
    (pending : List CycleChange) (members : List String) (slot : Nat)
    (rounds : List (Correction × List (ReviewReworkProgress.Run × ReviewConclusion.Node)))
    (origs : Nat → Option (String × String))
    (valid : roundOriginalsValid origs rounds)
    {b final : ReviewAdvanceRounds.Batch}
    (steps : ReviewAdvanceRounds.Steps members slot b (rounds.map Prod.fst) final) :
    Path JointStep
      (.rework plan completed later b origs copies chain source cycle execs rows pending)
      (.rework plan completed later final (recordRoundOriginals origs rounds) copies chain source cycle execs rows pending) := by
  induction rounds generalizing b origs with
  | nil => cases steps; exact .nil _
  | cons hd tl ih =>
    cases steps with
    | advanceRound revRoom planRoom aligned writes copyRoom ok tail =>
      exact .cons (.advanceBatch members slot hd.1 hd.2 _ revRoom planRoom aligned valid.1 valid.2.1 writes copyRoom ok)
        (ih _ valid.2.2 tail)

theorem rework_steps_head {members : List String} {slot : Nat}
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

theorem rework_steps_revision {members : List String} {slot : Nat}
    {b final : ReviewAdvanceRounds.Batch} {cs : List Correction}
    (steps : ReviewAdvanceRounds.Steps members slot b cs final) :
    final.revision = b.revision + cs.length := by
  induction steps with
  | stop => simp
  | @advanceRound b c rest t final _ _ _ _ _ _ tail ih =>
    simp [nextBatch] at ih ⊢; omega

private theorem delivery_ordered_prefix (ps rest : List DeliveryUploadPage) (h : DeliveryOrdered (ps ++ rest)) :
    DeliveryOrdered ps := by
  have append : (deliveryPageIDs ps ++ deliveryPageIDs rest).Pairwise (· < ·) := by
    simpa [DeliveryOrdered, deliveryPageIDs] using h
  exact (List.pairwise_append.mp append).1

theorem send_upload_pages (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord) (rows : List SourceRow)
    (uReq : UploadRequest) (liveCoord : UploadActor) (fresh : Bool)
    (stored rest : List DeliveryUploadPage) (sorted : DeliveryOrdered (stored ++ rest)) :
    Path JointStep
      (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest fresh)
      (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord (stored ++ rest) [] fresh) := by
  induction rest generalizing stored with
  | nil => simp; exact .nil _
  | cons page tail ih =>
    have ord := delivery_ordered_prefix (stored ++ [page]) tail (by simpa [List.append_assoc] using sorted)
    have ok := (RosterAssembly.append_page_iff stored.length stored.length
      (stored.length + (page :: tail).length) (decide (DeliveryOrdered (stored ++ [page])))).mpr
      ⟨rfl, by simp, decide_eq_true ord⟩
    exact .cons (.storeUploadPart _ page tail ok)
      (by simpa [List.append_assoc] using ih (stored ++ [page]) (by simpa [List.append_assoc] using sorted))

theorem sealed_to_delivery
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ∃ t, Path JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  obtain ⟨term, delivPath, termOut⟩ := WorkflowProgress.transfer_can_finish (rows.map SourceRow.goal)
  have pPrep : JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows [])
      (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages) :=
    .prepareDelivery pages
  by_cases hFits : WorkflowProgress.fits (rows.map SourceRow.goal)
  · exact ⟨.delivery term, .cons pPrep (.cons (.reserveDirect o hFits frozen publishedOK reserved live) (lift_delivery delivPath)), termOut⟩
  · have hVersions : pages.flatMap (fun p => p.members.map DeliveredMember.version) = rows.map SourceRow.version := by
      have h := congrArg (List.map Prod.fst) frozen
      simpa [List.map_flatMap, List.map_map, Function.comp_def] using h
    have sameRoster : RosterAssembly.sameMembers
        (pages.flatMap (fun p => p.members.map DeliveredMember.version)) (rows.map SourceRow.version) = true :=
      (RosterAssembly.same_members_iff _ _).mpr hVersions
    have nonempty : pages ≠ [] := by
      intro hEmpty; subst hEmpty
      have hRowsNil : rows = [] := by cases rows with | nil => rfl | cons _ _ => simp at frozen
      subst hRowsNil; simp at live
    let uReq : UploadRequest := reassembleRequest header actor pages
    have snapOK : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true
        (decide (reassembleRequest header actor pages = uReq))
        (decide (actor = uReq.actor))
        (pages.flatMap (fun p => p.members.map DeliveredMember.version)) (rows.map SourceRow.version) = true := by
      simp [RosterAssembly.acceptsSnapshot, RosterAssembly.complete_claim, nonempty, sameRoster, uReq, reassembleRequest]
    have ticket : RosterAssembly.freshClaim true = true := by decide
    have pStart : JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor [] pages true) :=
      .startPagedUpload header actor hFits ordered publishedOK frozen live
    have pSend : Path JointStep
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor [] pages true)
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor pages [] true) :=
      send_upload_pages plan completed sealedState source cycle pubDeliveries rows uReq actor true [] pages (by simpa using ordered)
    have pClaim : JointStep
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor pages [] true)
        (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) :=
      .claimPagedUpload o header actor headerCommit rfl ticket publishedOK snapOK reserved live
    exact ⟨.delivery term, .cons pPrep (.cons pStart (pSend.append (.cons pClaim (lift_delivery delivPath)))), termOut⟩

/-! ## Unified progress theorems -/

theorem schedule_prefix_can_finish
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs es)
    (p : Plan) (count : p.count = rs.length + es.length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs es.length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs es, ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow source (order rs es) cycle))
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget source (order rs es) = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (members : ∀ r ∈ rows, ∀ d, r.member = .inr d → Standing p.count (recordedWindow source (order rs es) cycle) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ∃ t, Path JointStep (.schedule p rs es source cycle pubDeliveries rows) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  have hStripFrozen : (pages.map stripDeliveryCommit).flatMap (fun page => page.members) =
      rows.map fun r => (r.version, r.goal) := by
    simpa [stripDeliveryCommit, List.flatMap_map, Function.comp_def] using frozen
  have hStripOrd : Ordered (pages.map stripDeliveryCommit) := by
    simpa [Ordered, pageIDs, DeliveryOrdered, deliveryPageIDs, stripDeliveryCommit, List.flatMap_map,
      List.map_map, Function.comp_def] using ordered
  obtain ⟨final, schedSteps, sealedState, sealedOK, reservedOK, _⟩ :=
    ReviewedDelivery.finish source cycle history inputs p count nonempty slots representable
      debts ready rows (pages.map stripDeliveryCommit) o target roster versions withdrawn members live
      hStripFrozen hStripOrd
  have p1 : Path JointStep (.schedule p rs es source cycle pubDeliveries rows)
      (.schedule final (order rs es).reverse [] source cycle pubDeliveries rows) :=
    lift_schedule source cycle pubDeliveries rows schedSteps
  have revEq : (order rs es).reverse.reverse = order rs es := List.reverse_reverse _
  have p2 : JointStep (.schedule final (order rs es).reverse [] source cycle pubDeliveries rows)
      (.sealed final (order rs es).reverse sealedState source cycle pubDeliveries rows []) :=
    .sealPlan sealedState (by simpa [revEq] using sealedOK)
  obtain ⟨term, p3, out⟩ := sealed_to_delivery final (order rs es).reverse sealedState source cycle pubDeliveries
    rows pages o header actor headerCommit (by simpa [revEq] using reservedOK) live publishedOK frozen ordered
  exact ⟨term, p1.append (.cons p2 p3), out⟩

theorem rework_prefix_can_finish
    (members : List String) (slot : Nat)
    (rounds : List (Correction × List (ReviewReworkProgress.Run × ReviewConclusion.Node)))
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (headNode : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (headNode :: olderNodes))
    (last : slot + 1 = active.plan.count) (limit : active.plan.count ≤ active.plan.closed.length)
    (sizes : active.plan.touched.length = active.plan.closed.length)
    (unclosed : active.plan.closed[slot]? = some false)
    (revRoom : active.revision + (rounds.map Prod.fst).length < 2^64)
    (planRoom : active.planRevision + (rounds.map Prod.fst).length < 2^64)
    (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs (rounds.map Prod.fst) < 2^64)
    (aligned : active.planTarget = active.head)
    (available : ReviewAdvanceRounds.Available members active.head active.runs (rounds.map Prod.fst))
    (priorAuthors : ReviewAdvanceRounds.Historical active (rounds.map Prod.fst))
    (roundsOK : roundOriginalsValid origs rounds)
    (readback : ReviewAdvanceEvidence.readTargets members active.head active.changes = some targets)
    (followup : ReviewConclusion.Node) (followupAssign : ReviewReworkProgress.Run)
    (followupOK : ∀ prev, recordRoundOriginals origs rounds followupAssign.id = some prev →
      prev = (followup.id, followup.commit))
    (excludedName : String → Bool) (basis : String)
    (named : followup.id ≠ "") (fresh : ∀ old ∈ headNode :: olderNodes, old.id ≠ followup.id)
    (link : followup.previous = headNode.id ∧ followup.reviewed = headNode.commit)
    (prevCommit : headNode.commit ≠ "")
    (binding : followup.batch = headNode.batch ∧ followup.role = headNode.role ∧
      followup.reviewer = headNode.reviewer ∧ followup.base = headNode.base)
    (followupCommit : followup.commit = match (rounds.map Prod.fst).getLast? with | some c => c.change.target | none => active.head)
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
    (entryTarget : e.batch.target = match (rounds.map Prod.fst).getLast? with | some c => c.change.target | none => active.head)
    (entryRev : e.batch.revision = active.revision + (rounds.map Prod.fst).length)
    (entrySelectsAll : ∀ role ∈ e.batch.required, e.view.selected role = followup.id)
    (entryFollowupRun : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot active (rounds.map Prod.fst) finalActive →
      ∃ vr ∈ e.view.runs, vr.original.id = followup.id ∧ vr.original.successful = true ∧
        vr.assignment = some followupAssign ∧ vr.ledger = ledger finalActive.board followupAssign.id ∧
        vr.readable = true ∧
        runConclusionReady (ledger finalActive.board followupAssign.id) followupAssign followup.commit true = true ∧
        runConclusionReady (ledger finalActive.board followupAssign.id) followupAssign followup.commit false = true)
    (entryLedgers : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot active (rounds.map Prod.fst) finalActive →
      ∀ r ∈ finalActive.runs,
        ∃ origID origCommit : String,
          recordOriginal (recordRoundOriginals origs rounds) followupAssign.id (followup.id, followup.commit) r.id =
            some (origID, origCommit) ∧
        ∃ vr ∈ e.view.runs,
          vr.original.id = origID ∧
          vr.assignment = some r ∧
          vr.ledger = ledger finalActive.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger finalActive.board r.id) r origCommit false = true)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs (Action.close e :: rest))
    (p : Plan) (count : p.count = rs.length + (Action.close e :: rest).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: rest).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: rest), ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow source (order rs (Action.close e :: rest)) cycle))
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget source (order rs (Action.close e :: rest)) = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ rows, ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow source (order rs (Action.close e :: rest)) cycle) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch execs.publishedDelivery pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ∃ t, Path JointStep
        (.rework p rs rest active origs copies (headNode :: olderNodes) source cycle execs rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  obtain ⟨finalActive, reworkSteps, _, _, _, _, _⟩ :=
    ReviewAdvanceRounds.finish_rounds members slot (rounds.map Prod.fst) active last limit sizes unclosed
      revRoom planRoom cardRoom aligned available priorAuthors readback
  have headEq := rework_steps_head reworkSteps
  have revEq := rework_steps_revision reworkSteps
  have pRework := lift_rework_rounds p rs rest copies (headNode :: olderNodes)
    source cycle execs rows [] members slot rounds origs roundsOK reworkSteps
  obtain ⟨ranOK, nextChain, nextTable, visitsOK, copiesComplete⟩ :=
    ReviewConclusion.publish_successor followup headNode olderNodes chainValid named fresh
      link prevCommit binding finalActive.head members excludedName (followupCommit.trans headEq.symm)
      followupPass rosterOK uniqueTasks nonemptyTasks parentCopies oldNonempty parentSettled
      copyObs copyReady
  let withFollowup : ReviewAdvanceRounds.Batch := {finalActive with runs := followupAssign :: finalActive.runs}
  let midOrigs := recordRoundOriginals origs rounds
  let finalOrigs := recordOriginal midOrigs followupAssign.id (followup.id, followup.commit)
  have pFollowup : JointStep
      (.rework p rs rest finalActive midOrigs copies (headNode :: olderNodes) source cycle execs rows [])
      (.rework p rs rest withFollowup finalOrigs (saveCopies copies followupAssign.id nextTable)
        (followup :: headNode :: olderNodes) source cycle execs rows []) :=
    .followupRun followup followupAssign members excludedName _ true true copyObs nextTable followupOK ranOK visitsOK
  have tipOK := ReviewConclusion.tip_can_be_selected nextChain followupPass basisOK followupValidCommit
  have copiesAll : followup.taskIDs.all (fun id => completeCopy (ReviewRun.enc (nextTable id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copiesComplete).2
  have copiesSaved : ∀ id ∈ followup.taskIDs,
      completeCopy (ReviewRun.enc (saveCopies copies followupAssign.id nextTable followupAssign.id id)) = true := by
    intro id hid; simpa [saveCopies] using List.all_eq_true.mp copiesAll id hid
  obtain ⟨vrF, hVrFMem, hVrFId, hVrFSucc, hVrFAssign, hVrFLedger, hVrFRead, hVrFTip, hVrFPrior⟩ :=
    entryFollowupRun finalActive reworkSteps
  have hFollowOrig : finalOrigs followupAssign.id = some (followup.id, followup.commit) := by
    simp [finalOrigs, recordOriginal]
  have reqConcl : ∀ role ∈ e.batch.required,
      ∃ n ∈ followup :: headNode :: olderNodes, ∃ r ∈ withFollowup.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧
        candidate (followup :: headNode :: olderNodes) n.id n.role basis n.commit = true ∧
        n.commit = withFollowup.head ∧
        finalOrigs r.id = some (n.id, n.commit) ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger withFollowup.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger withFollowup.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (saveCopies copies followupAssign.id nextTable r.id id)) = true) :=
    fun role hReq => ⟨followup, List.mem_cons_self .., followupAssign, List.mem_cons_self ..,
      vrF, hVrFMem, entrySelectsAll role hReq, tipOK, followupCommit.trans headEq.symm, hFollowOrig,
      hVrFId, hVrFSucc, hVrFAssign, hVrFLedger, hVrFRead, hVrFTip, copiesSaved⟩
  have allLedgers : ∀ r ∈ withFollowup.runs,
      ∃ origID origCommit : String, finalOrigs r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧
        vr.assignment = some r ∧
        vr.ledger = ledger withFollowup.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger withFollowup.board r.id) r origCommit false = true := by
    intro r hr
    rcases List.mem_cons.mp hr with rfl | hrOld
    · exact ⟨followup.id, followup.commit, hFollowOrig, vrF, hVrFMem, hVrFId, hVrFAssign, hVrFLedger, hVrFRead, hVrFPrior⟩
    · exact entryLedgers finalActive reworkSteps r hrOld
  have pFinish : JointStep
      (.rework p rs rest withFollowup finalOrigs (saveCopies copies followupAssign.id nextTable)
        (followup :: headNode :: olderNodes) source cycle execs rows [])
      (.schedule p rs (Action.close e :: rest) source cycle execs.publishedDelivery rows) :=
    .finishRework e rest basis (entryTarget.trans headEq.symm) (entryRev.trans revEq.symm) reqConcl allLedgers
  obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish source cycle execs.publishedDelivery history inputs p count nonempty
    slots representable debts ready rows pages o header actor headerCommit target roster versions
    withdrawn memberStanding live publishedOK frozen ordered
  exact ⟨term, pRework.append (.cons pFollowup (.cons pFinish pSched)), out⟩

def audited := [
  ``advanceRowVersion_goals,
  ``bumpRowRevision_goals,
  ``applyReclaimedDelivery_goals,
  ``step_preserves_intent,
  ``path_preserves_intent,
  ``deliver_intent_cannot_borrow_archive,
  ``schedule_prefix_can_finish,
  ``rework_prefix_can_finish
]

end KanderFormal.Proofs.JointReviewProgress

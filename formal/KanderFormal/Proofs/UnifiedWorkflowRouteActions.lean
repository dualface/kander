import KanderFormal.Proofs.UnifiedWorkflowModel

/-! Route-specific subrelations. A write needs both its exact server event
and the enclosing UnifiedStep with the configured authorization and local effects. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-- The worker decides whether to delegate to the shared client GC protocol.
Only these three scheduling events belong to the reclaim loop. -/
def ReclaimSchedule (k : Shell) (e : Event) : Prop :=
  k = .workerSchedule ∧ (e.name = "startLoop" ∨ e.name = "admitCard" ∨ e.name = "reclaim")

def OnlyWorkerReclaim (u v : UnifiedState) : Prop :=
  ∃ cp k e s, ReclaimSchedule k e ∧ ShellEnabled cp u.control k e s ∧
    v = { u with control := putShell u.control k s }

def OrderEvent (s t : StartOrderWorkerProgress.JointState) (e : Event) : Prop :=
  ∃ p, step StartOrder.M p (StartOrder.enc s.ord) e = some (StartOrder.enc t.ord)

def OrderCreate (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord, inTaskGroup := t.inTaskGroup } ∧ OrderEvent s t ⟨"create", []⟩

def OrderAccept (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord, hostOnline := true, workerKnown := true, workerQueued := true } ∧
  OrderEvent s t ⟨"accept", [boolV true]⟩

def OrderFail (s t : StartOrderWorkerProgress.JointState) : Prop :=
  s.workerPendingOutcome = true ∧ s.workerOutcomeQueued = true ∧
  t = { s with
    ord := t.ord, workerPendingOutcome := false, workerOutcomeQueued := false,
    workerOutcomeDue := false } ∧ OrderEvent s t ⟨"fail", [boolV true]⟩

def OrderCancel (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord } ∧ OrderEvent s t ⟨"cancel", []⟩

def OrderSweep (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord } ∧
    ((s.orderExpired = true ∧ OrderEvent s t ⟨"expire", [boolV true]⟩) ∨
     (s.hostOnline = false ∧ OrderEvent s t ⟨"hostLost", [boolV true]⟩))

/-- Local queue, child, and joint claim lifecycle. No create/accept/cancel,
report-failure, or sweep event is available to the host agent here. -/
def OrderHost (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t.ord = s.ord ∨
  OrderEvent s t ⟨"claim", [boolV true, boolV true, natV t.claim.gen]⟩ ∨
  OrderEvent s t ⟨"confirm", [natV s.receiptGen]⟩ ∨
  OrderEvent s t ⟨"rollback", [natV s.receiptGen]⟩ ∨
  (t.execRecord = .pending ∧ OrderEvent s t ⟨"preempt", []⟩) ∨
  OrderEvent s t ⟨"supersede", [natV s.claim.gen]⟩

def RequestEvent (s t : WorkerRequestProgress.JointState) (e : Event) : Prop :=
  ∃ p, step ServerRequest.M p (ServerRequest.enc s.req) e = some (ServerRequest.enc t.req)

def RequestCreate (s t : WorkerRequestProgress.JointState) : Prop :=
  t = { s with claim := t.claim, req := t.req, noteKind := .none } ∧
  ∃ prop rev, RequestEvent s t
    ⟨"create", [boolV t.claim.held, boolV true, natV t.claim.gen, boolV prop, natV rev]⟩

def RequestAnswer (s t : WorkerRequestProgress.JointState) : Prop :=
  t.claim = s.claim ∧ ∃ ans rev, RequestEvent s t
    ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV rev,
      boolV false, boolV true, natV s.req.prev]⟩

def RequestWorker (s t : WorkerRequestProgress.JointState) : Prop :=
  t.req = s.req ∨ RequestEvent s t ⟨"supersede", [natV t.claim.gen]⟩

open ReviewPublicationProgress in
def PublicationRoster (s t : MultiPubState) : Prop :=
  ∃ pub client, ∃ part : StoredRosterPart,
    part.binding.count > 0 ∧ (part.pubID = pub ∧ part.clientID = client) ∧
    ((s.rosterParts pub client part.binding.digest part.index = none ∧
      t = { s with rosterParts := storePut s.rosterParts pub client part.binding.digest part.index part }) ∨
    (t = s ∧ ∃ old, s.rosterParts pub client part.binding.digest part.index = some old ∧
      rosterCheck "repeat" [true, decide (old = part)] = true))

open ReviewPublicationProgress in
def PublicationPrepare (s t : MultiPubState) : Prop :=
  (s.status = 0 ∧ ∃ mat, t = { s with
    status := 1, material := some mat, approvals := fun _ => none,
    publishedResult := none }) ∨ (s.material.isSome ∧ (s.status = 1 ∨ s.status = 2) ∧ t = s)

open ReviewPublicationProgress in
def PublicationConfirm (s t : MultiPubState) : Prop :=
  s.status = 1 ∧ ∃ mat, s.material = some mat ∧ ∃ m ∈ mat.members,
    t = { s with
      approvals := fun id => if id = m.id then
        some ⟨mat.materialDigest, m.revision, m.generation, (s.world m.id).clientID,
          (s.world m.id).execID⟩ else s.approvals id }

open ReviewPublicationProgress in
def PublicationCommit (s t : MultiPubState) : Prop :=
  (s.status = 1 ∧ ∃ result, t = { s with status := 2, publishedResult := some result }) ∨
  (s.status = 2 ∧ t = s)

open ReviewPublicationProgress in
def PublicationDrift (s t : MultiPubState) : Prop :=
  ∃ id d, CanChange (s.world id) d ∧ t = interfere s id d

open MultiTakeoverModel

def CoordEvent (s t : MultiState) (e : Event) : Prop :=
  step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
    e = some (ServerGroupLease.enc t.coord)

def CoordClaim (s t : MultiState) : Prop :=
  ∃ expected room decision, CoordEvent s t ⟨"claim", [boolV false, natV 0, natV 0, boolV false,
    boolV false, natV expected, boolV room, boolV decision]⟩

def CheckpointClaim (s t : MultiState) (r : Option PlanRoster) : Prop :=
  let x := checkpointOf s r
  step Coordinator.M (fun _ => s.bounds.maxCoordGen + checkpointExtra s r) (Coordinator.enc x)
    ⟨"claim", [natV x.rev, natV x.epoch, boolV false, boolV false, boolV true, boolV true, boolV true]⟩ =
      some (Coordinator.enc ⟨decide (0 < t.coord.gen), t.coord.gen + checkpointExtra s r,
        t.coord.gen, false, blockedCount s⟩)

theorem claim_advances_checkpoint {s t : MultiState} (r : Option PlanRoster)
    (h : CoordClaim s t) : CheckpointClaim s t r := by
  obtain ⟨g, room, d, h⟩ := h
  unfold CoordEvent at h
  rw [ServerGroupLease.step_claim] at h
  simp only [Bool.false_eq_true, ite_false] at h
  split at h
  · rename_i ok
    have eq := (ServerGroupLease.enc_inj (Option.some.inj h)).symm
    have lim : s.coord.gen + 1 ≤ s.bounds.maxCoordGen := ok.2.2.2.2.2.2.2
    unfold CheckpointClaim
    dsimp only
    rw [Coordinator.step_claim _ _ (by simp only [checkpointOf]; omega)
      (by simp only [checkpointOf]; omega)]
    simp [Coordinator.Replay, Coordinator.ClaimOk, checkpointOf, eq, Nat.add_right_comm,
      show s.coord.gen ≤ s.bounds.maxCoordGen by omega,
      show s.coord.gen ≤ s.bounds.maxCoordGen + checkpointExtra s r by omega,
      show s.coord.gen + 1 ≤ s.bounds.maxCoordGen + checkpointExtra s r by omega, lim]
  · cases h

/-- On a reachable claim the group read exposes exactly the kernel result,
including clearing the preceding holder's retry identity. -/
theorem claim_checkpoint_read {s : MultiState} {g : ServerGroupLease.Gl} (r : Option PlanRoster)
    (bound : s.mirror.epoch ≤ s.coord.gen) (h : CoordClaim s { s with coord := g }) :
    let x := checkpointOf s r
    step Coordinator.M (fun _ => s.bounds.maxCoordGen + checkpointExtra s r) (Coordinator.enc x)
      ⟨"claim", [natV x.rev, natV x.epoch, boolV false, boolV false, boolV true, boolV true, boolV true]⟩ =
        some (Coordinator.enc (checkpointOf { s with coord := g } r)) := by
  have result := claim_advances_checkpoint r h
  obtain ⟨expected,room,decision,lease⟩ := h
  unfold CoordEvent at lease
  rw [ServerGroupLease.step_claim] at lease
  simp only [Bool.false_eq_true, ite_false] at lease
  split at lease
  · have eq := (ServerGroupLease.enc_inj (Option.some.inj lease)).symm
    change g = _ at eq
    have different : s.mirror.epoch ≠ g.gen := by rw [eq]; dsimp; omega
    have diff : (s.mirror.epoch == g.gen) = false := by simpa using different
    simpa only [CheckpointClaim, checkpointOf, checkpointExtra, blockedCount, diff,
      Bool.and_false, Bool.false_and] using result
  · cases lease

def CoordRenew (s t : MultiState) : Prop :=
  ∃ g tg, CoordEvent s t ⟨"renew", [boolV true, natV g, natV tg]⟩

def CoordObserve (s t : MultiState) : Prop :=
  ∃ g tg, CoordEvent s t ⟨"observe", [boolV true, natV g, natV tg, boolV true]⟩

def CoordRelease (s t : MultiState) : Prop :=
  ∃ g tg, CoordEvent s t ⟨"release", [boolV true, natV g, natV tg]⟩

def UploadExpired (s t : MultiState) : Prop :=
  ∃ a, s.upload = some a ∧ a.fresh = true ∧ t.upload = some { a with fresh := false }

def TargetEvent (s t : MultiState) (e : Event) : Prop :=
  step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
    e = some (ServerIntegration.enc t.target)

def TargetClaim (s t : MultiState) : Prop :=
  ∃ g rev ag rg rr contained, TargetEvent s t ⟨"claim", [natV g, natV rev, boolV rg, boolV rr,
    boolV false, boolV true, boolV true, natV ag, enumV 3, boolV contained]⟩

def TargetRenew (s t : MultiState) : Prop :=
  ∃ g tg ag, TargetEvent s t ⟨"renew", [boolV true, natV g, natV tg, boolV true,
    boolV true, natV ag, boolV true, boolV true, boolV true]⟩

def TargetRelease (s t : MultiState) : Prop :=
  t = { s with target := t.target } ∧
  ∃ g tg rev room, TargetEvent s t ⟨"release", [boolV true, natV g, natV tg, boolV true,
    natV rev, boolV room, boolV true, boolV false, boolV true]⟩

def TargetPush (s t : MultiState) : Prop :=
  t = { s with
    target := t.target
    inFlightPushes := s.inFlightPushes ++
      [⟨t.target.gen, t.target.au, s.reservedRef, s.reservedRef + 1, rosterPairs s.members, false⟩] } ∧
  ∃ g tg ag rev room, TargetEvent s t ⟨"pushing", [boolV true, natV g, natV tg, boolV true,
    boolV true, natV ag, boolV true, boolV true, natV rev, boolV room, boolV true, boolV true]⟩

def TargetConfirm (s t : MultiState) : Prop :=
  let cmap := confirmMemberMap s.reservedMembers s.members
  t = { s with
    target := t.target
    committedExecs := fun k => if k == t.target.gen then some ⟨t.target, cmap⟩ else s.committedExecs k
    members := attachReceipts t.target.gen cmap s.members } ∧
  ∃ g tg ag rev room, TargetEvent s t ⟨"confirm", [boolV true, natV g, natV tg, boolV true,
    boolV true, natV ag, boolV true, boolV true, natV rev, boolV room, boolV true, boolV true, boolV true]⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement

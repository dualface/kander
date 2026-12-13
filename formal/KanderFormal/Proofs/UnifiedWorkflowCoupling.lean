import KanderFormal.Proofs.MultiTakeoverModel
import KanderFormal.Proofs.PreExistingDispatchProgress
import KanderFormal.Proofs.DynamicRosterProgress
import KanderFormal.Proofs.DynamicRosterStrayClosure
import KanderFormal.Proofs.DynamicRosterReopen
import KanderFormal.Proofs.TargetRewriteProgress

/-! The member table supplies task IDs, revisions and claims to the client
snapshots. A local snapshot can lag after a service transition. Promotion
requires a fresh observation of the authoritative projection. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open MultiTakeoverModel

def PreDispatchBound (mt : MultiState) : PreExistingDispatchProgress.PreExistingJointState → Prop
  | .preRework _ _ _ batch _ _ _ _ _ execs rows _ col generation group _ =>
    rows.map (·.version.id) = mt.members.map (·.taskID) ∧
    ∀ m ∈ mt.members, col m.taskID = m.card.col ∧ generation m.taskID = m.claim.gen ∧
      group m.taskID = m.inGroup ∧ batch.board.revision m.taskID = m.cardRev ∧
      execs.dispatch m.taskID = m.dispatch
  | .joint j => JointReviewProgress.goals j = goals mt

def PublicationBound (mt : MultiState) (s : ReviewPublicationProgress.MultiPubState) : Prop :=
  ∀ mat, s.material = some mat → ∀ v ∈ mat.members,
    ∃ m ∈ mt.members, m.taskID = v.id ∧ m.inGroup = true ∧
      (s.world v.id).revision = m.cardRev ∧ (s.world v.id).claim = m.claim

def TargetBound (mt : MultiState) (w : TargetRewriteProgress.World Nat) : Prop :=
  w.targetHead = mt.remote.ref ∧ w.srv = mt.target

def reopenedIDs : DynamicRosterReopen.ReopenedBoard → List Nat
  | .admitting xs | .planReview xs _ | .transfer xs _ => xs.map fun
    | .historicalDone r => r.id
    | .historicalWithdrawn i _ | .active i _ _ | .activeWithdrawn i _ => i
  | .wrap xs => xs.map fun
    | .keptDone r => r.id
    | .keptWithdrawn i _ | .activeWrap i _ => i

/-- A plan can cover a subset of the group. Removal applies to an
unstarted peer, never a planned member. The historical intent vector stays
unchanged when the peer detaches from the live group. -/
structure PlanRoster where
  planID : Nat
  window : ReviewBatchClosure.SealWindow
  plan : ReviewBatchDispositions.Plan
  coordinator : Coordinator.Gp
  detached : List MemberSlot := []

/-- A board transaction touches a task once, including when removing its
group field from spec.md. Carry the entire slot into the project store. -/
def detachedWrite (m : MemberSlot) (c : CardLifecycle.Card) : MemberSlot :=
  { m with inGroup := false, card := c, cardRev := m.cardRev + 1 }

def revisionLimit : Nat := 18446744073709551615

def removalCount (r : Option PlanRoster) : Nat := r.elim 0 fun x => x.detached.length

def checkpointExtra (s : MultiState) (r : Option PlanRoster) := s.mirror.version + removalCount r

def blockedCount (s : MultiState) :=
  (s.members.filter fun m => m.inGroup && (s.mirror.entries m.taskID).blocked).length

/-- A new claim or removal invalidates the preceding request identity. -/
def checkpointOf (s : MultiState) (r : Option PlanRoster) : Coordinator.Gp :=
  ⟨decide (0 < s.coord.gen), s.coord.gen + checkpointExtra s r, s.coord.gen,
    s.mirror.version != 0 && s.mirror.epoch == s.coord.gen &&
      s.mirror.removals == removalCount r, blockedCount s⟩

def activeIDs (mt : MultiState) (roster : Option PlanRoster) : List Nat :=
  let ids := (mt.members.filter (·.inGroup)).map (·.taskID)
  match roster with
  | none => ids
  | some r => ids.filter fun i => !r.detached.any (·.taskID == i)

def StrayBound (mt : MultiState) (roster : Option PlanRoster)
    (s : DynamicRosterStrayClosure.GroupStrayState) : Prop :=
  ∀ m ∈ mt.members, (s.cards m.taskID).inGroup = true ↔ m.taskID ∈ activeIDs mt roster

open DynamicRosterProgress

inductive RosterStep (mt : MultiState) :
    PlanRoster → ReviewPublicationProgress.MultiPubState →
    PlanRoster → ReviewPublicationProgress.MultiPubState → Prop where
  | add {r : PlanRoster} {pub pub' : ReviewPublicationProgress.MultiPubState}
      (count : Nat) (req : AddMembersRequest)
      (active : req.newMemberID ∈ activeIDs mt (some r))
      (fresh : req.newMemberID ∉ r.window.memberIDs)
      (current : PublicationBound mt pub)
      (auth : AuthorizedAddMembersStep count req (r.planID, r.window, r.plan, pub)
        (r.planID, addMemberWindow r.window req.newMemberID count, r.plan, pub')) :
      RosterStep mt r pub { r with window := addMemberWindow r.window req.newMemberID count } pub'
  | remove {r : PlanRoster} {pub : ReviewPublicationProgress.MultiPubState}
      (params : Params) (req : RemoveMemberRequest) (m : MemberSlot) (card' : CardLifecycle.Card)
      (coord' : Coordinator.Gp)
      (member : m ∈ mt.members) (id : req.removedID = m.taskID)
      (live : m.taskID ∈ activeIDs mt (some r))
      (peer : ∃ p ∈ r.window.peers, p.id = m.taskID)
      (free : m.taskID ∉ r.window.memberIDs)
      (unclaimed : m.claim.gen = 0 ∧ m.card.col < 2) (room : m.cardRev < revisionLimit)
      (auth : AuthorizedRemoveMemberStep mt.bounds.coordParams params MultiBounds.cardParams
        mt.coord req (checkpointOf mt (some r), m.card, r.window)
          (coord', card', removePeerWindow r.window req.removedID)) :
      RosterStep mt r pub { r with
        window := removePeerWindow r.window req.removedID,
        coordinator := coord', detached := detachedWrite m card' :: r.detached } pub

theorem roster_publication {mt : MultiState} {r r' : PlanRoster} {p q}
    (h : RosterStep mt r p r' q) : p = q ∨ ReviewPublicationProgress.PubStep p q := by
  cases h with
  | add _ _ _ _ _ auth =>
    cases auth with
    | add _ _ _ _ _ a _ => exact .inr a.2.2.2.2.2.1
  | remove => exact .inl rfl

end KanderFormal.Proofs.UnifiedWorkflow

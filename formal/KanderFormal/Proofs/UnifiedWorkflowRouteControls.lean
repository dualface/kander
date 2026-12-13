import KanderFormal.Proofs.UnifiedWorkflow
import KanderFormal.Proofs.UnifiedWorkflowProdClock

/-! Nonempty production triage paths and cross-route refusal controls. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow ResidualLedgerModel

set_option maxHeartbeats 3000000
set_option maxRecDepth 4096

namespace Triage

def proposals := applyTriageList 1 "agent" "" Ledger.finished4Ledger
  [(Ledger.decision "t1", none), (Ledger.decision "t2", none)]
def human := applyTriageList 2 "owner" "" proposals.1 [(Ledger.decision "t1", some "rec-3")]
def leader := applyTriageList 3 "leader" "decision-2" human.1 [(Ledger.decision "t2", some "rec-4")]
def board (l : ProjectLedger) := { Ledger.finished4 with ledger := l }

theorem proposed : ResidualProgress.LabeledStep .proposeTriage Ledger.finished4 (board proposals.1) :=
  .proposeTriage (recs := proposals.2) "agent" [Ledger.decision "t1", Ledger.decision "t2"] rfl

theorem humanAccept : ResidualProgress.LabeledStep .acceptHuman (board proposals.1) (board human.1) :=
  .acceptProposalsHuman (recs := human.2) "owner" [] (some "t1") id (fun _ => false) rfl rfl

theorem leaderAccept : ResidualProgress.LabeledStep .acceptLeader (board human.1) (board leader.1) :=
  .acceptProposalsLeader (recs := leader.2) "leader" "decision-2" [] (some "t2") id (fun _ => false) rfl rfl rfl


/-- A particular route changes the ledger, preserving a well-formed concrete state. -/
def Write (e : ProdWriteEntry) (p q : ProdState) : Prop :=
  entryAllows e (project p) (project q) ∧ ProdStep witnessUnifiedConfig p q ∧
  (project p).residual.ledger.seq < (project q).residual.ledger.seq ∧
  ProdWellFormed witnessUnifiedConfig q

def AtLedger (p : ProdState) (l : ProjectLedger) : Prop :=
  ProdWellFormed witnessUnifiedConfig p ∧ (project p).issueSys = none ∧
  (project p).residual = board l ∧ MultiTakeoverDeliveryConfirmed (project p).multiTakeover ∧
  WritesReady (project p).control

private theorem write {p : ProdState} {l l' : ProjectLedger} {k : ResidualProgress.StepKind}
    (e : ProdWriteEntry) (ne : e ≠ .postTaskRenew)
    (label : ResidualProgress.LabeledStep k (board l) (board l'))
    (route : ∀ u : UnifiedState, u.residual = board l →
      entryAllows e u { u with residual := board l' })
    (inc : l.seq < l'.seq) (a : AtLedger p l) :
    ∃ q, Write e p q ∧ AtLedger q l' := by
  obtain ⟨wf, noneYet, eq, confirmed, ready⟩ := a
  let next := { project p with residual := board l' }
  have h : UnifiedStep witnessUnifiedConfig (project p) next :=
    .stepResidual noneYet (fun _ => trivial) (fun _ => confirmed) ⟨k, by rw [eq]; exact label⟩ ready
  have ha := route (project p) eq
  have hs : ProdStep witnessUnifiedConfig p (applyUnifiedToProd p none next e) :=
    .execUnified (request := none) e none h ha ⟨fun h => absurd h ne, fun _ h => by cases h⟩ (.unchanged rfl rfl)
  have wf' := (prod_step_refines_unified wf hs).1
  refine ⟨_, ⟨ha, hs, ?_, wf'⟩, wf', noneYet, rfl, confirmed, ready⟩
  rw [eq]
  exact inc

end Triage

open Triage in
theorem human_leader_triage_prod_paths :
    ∃ p q r s t v : ProdState,
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified (project p) ∧
      ProdWellFormed witnessUnifiedConfig p ∧
      Write .postResidualsTriageHuman p q ∧ Write .postResidualsTriageLeader q r ∧
      Write .postResidualsTriageAgent p s ∧ Write .postResidualsAcceptHuman s t ∧
      Write .postResidualsAcceptLeader t v ∧
      (project r).residual = Ledger.triaged ∧ (project v).residual = board leader.1 ∧
      (project v).residual.ledger.seq = 6 := by
  obtain ⟨_, _, _, _, _, ⟨u, path, inv, noIssue, eq, mt, ready⟩, _⟩ :=
    unified_rework_residual_takeover_to_issue_witness
  let p := fromUnified u 0 (fun _ => 30)
  have wf := fromUnified_wf inv 0 (fun _ => 30)
  have a : AtLedger p Ledger.finished4Ledger := ⟨wf, noIssue, eq, mt, ready⟩
  obtain ⟨q, wq, aq⟩ := write (l' := Ledger.human.1) .postResidualsTriageHuman
    (by decide) Ledger.human_step (fun _ h => ⟨⟨rfl, by rw [h]; rfl, by rw [h]; rfl⟩,
      by rw [h]; exact Ledger.human_step⟩) (by decide) a
  obtain ⟨r, wr, ar⟩ := write (l' := Ledger.leader.1) .postResidualsTriageLeader
    (by decide) Ledger.leader_step (fun _ h => ⟨⟨rfl, by rw [h]; rfl, by rw [h]; rfl⟩,
      by rw [h]; exact Ledger.leader_step⟩) (by decide) aq
  obtain ⟨s, ws, as⟩ := write (l' := proposals.1) .postResidualsTriageAgent
    (by decide) proposed (fun _ h => ⟨⟨rfl, by rw [h]; rfl, by rw [h]; rfl⟩,
      by rw [h]; exact proposed⟩) (by decide) a
  obtain ⟨t, wt, at'⟩ := write (l' := human.1) .postResidualsAcceptHuman
    (by decide) humanAccept (fun _ h => ⟨⟨rfl, by rw [h]; rfl, by rw [h]; rfl⟩,
      by rw [h]; exact humanAccept⟩) (by decide) as
  obtain ⟨v, wv, av⟩ := write (l' := leader.1) .postResidualsAcceptLeader
    (by decide) leaderAccept (fun _ h => ⟨⟨rfl, by rw [h]; rfl, by rw [h]; rfl⟩,
      by rw [h]; exact leaderAccept⟩) (by decide) at'
  exact ⟨p, q, r, s, t, v, path, wf, wq, wr, ws, wt, wv, ar.2.2.1, av.2.2.1,
    by rw [av.2.2.1]; rfl⟩

theorem prodWriteEntry_nodup : ProdWriteEntry.all.Nodup := by decide

/-- Changing generation cannot be renewal. Creating a request and accepting
an order each rule out the other mutations of that same server object. -/
theorem neg_cross_route_actions (u v : UnifiedState) :
    (v.multiTakeover.coord.gen ≠ u.multiTakeover.coord.gen → ¬ entryAllows .postGroupRenew u v) ∧
    (entryAllows .postTaskRequests u v → ¬ entryAllows .postTaskRequestAnswer u v) ∧
    (entryAllows .postStartOrderAccept u v → ¬ entryAllows .postStartOrderCancel u v) ∧
    (u.reviewPub.rosterParts ≠ v.reviewPub.rosterParts → ¬ entryAllows .postPublicationConfirm u v) ∧
    (u.reviewPub.approvals ≠ v.reviewPub.approvals → ¬ entryAllows .postPublicationRosterParts u v) ∧
    (u.residual.slots ≠ v.residual.slots →
      ¬ entryAllows .postResidualsTriageHuman u v ∧ ¬ entryAllows .postResidualsTriageLeader u v ∧
      ¬ entryAllows .postResidualsAcceptHuman u v ∧ ¬ entryAllows .postResidualsAcceptLeader u v) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
  · rintro ne ⟨_, g, tg, h⟩
    unfold CoordEvent at h
    rw [ServerGroupLease.step_renew] at h
    split at h
    · have eq := congrArg ServerGroupLease.Gl.gen (ServerGroupLease.enc_inj (Option.some.inj h)).symm
      exact ne eq
    · cases h
  · rintro ⟨id, t, ⟨_, _, _, _, a⟩, first⟩ ⟨key, z, ⟨_, _, _, _, b⟩, second⟩
    have eq := congrArg (fun s => requestAt s.control s.workerReq id) (first.symm.trans second)
    rw [read_written_request, read_written_request, ite_eq_left rfl] at eq
    by_cases same : id = key
    case neg =>
      rw [ite_eq_right same] at eq
      have result := ServerRequest.enc_inj (ServerRequest.create_result _ _ _ _ _ _ _ a)
      rw [ServerRequest.step_create] at a
      split at a
      · rename_i h
        rw [eq] at result
        have bad := congrArg ServerRequest.Rq.st result
        exact Nat.zero_ne_one (h.2.2.2.1.symm.trans bad)
      · cases a
    subst key
    rw [ServerRequest.step_create] at a
    rw [ServerRequest.step_answer] at b
    split at a
    · rename_i create
      split at b
      · rename_i answer
        exact answer.2.2.2.2.2.1.2.2.1 create.2.2.2.1
      · cases b
    · cases a
  · rintro ⟨id, t, ⟨_, p, a⟩, first⟩ ⟨key, t', ⟨_, q, b⟩, second⟩
    have eq := congrArg (fun s => taskOrder s.control s.startOrder id) (first.symm.trans second)
    dsimp only at eq
    rw [read_written_order, read_written_order, ite_eq_left rfl] at eq
    rw [StartOrder.step_accept] at a
    rw [StartOrder.step_cancel] at b
    split at a
    · rename_i yes
      split at b
      · by_cases same : id = key
        · rw [ite_eq_left same] at eq
          subst t'
          have impossible := StartOrder.enc_inj (Option.some.inj (a.trans b.symm))
          cases impossible
        · rw [ite_eq_right same] at eq
          have fact := StartOrder.enc_inj (Option.some.inj a)
          rw [eq] at fact
          have original := congrArg StartOrder.Ord.st fact
          simp [yes] at original
      · cases b
    · cases a
  · rintro ne ⟨_, _, _, _, _, _, h⟩
    exact ne (congrArg ReviewPublicationProgress.MultiPubState.rosterParts h).symm
  · rintro ne ⟨_, _, _, _, _, _, ⟨_, h⟩ | ⟨h, _⟩⟩ <;>
      exact ne (congrArg ReviewPublicationProgress.MultiPubState.approvals h).symm
  · intro ne
    exact ⟨fun h => ne h.1.2.2.symm, fun h => ne h.1.2.2.symm,
      fun h => ne h.1.2.2.symm, fun h => ne h.1.2.2.symm⟩

open MultiTakeoverModel in
theorem neg_target_action_arbitrary_members (u v : UnifiedState)
    (changed : v.multiTakeover.members ≠ u.multiTakeover.members)
    (wrong : v.multiTakeover.members ≠ attachReceipts v.multiTakeover.target.gen
      (confirmMemberMap u.multiTakeover.reservedMembers u.multiTakeover.members) u.multiTakeover.members) :
    ¬ entryAllows .postIntegrationAction u v := by
  rintro (⟨_, release | push | confirm⟩ | rewrite | transfer)
  · have eq := congrArg MultiState.members release.1
    exact changed eq
  · have eq := congrArg MultiState.members push.1
    exact changed eq
  · exact wrong (congrArg MultiState.members confirm.1)
  · exact changed (congrArg (fun u => u.multiTakeover.members) rewrite)
  · exact changed (congrArg (fun u => u.multiTakeover.members) transfer.1)

theorem neg_gc_cross_surface (u v : UnifiedState) :
    (u.control.clientGC ≠ v.control.clientGC →
      ¬ entryAllows .loopArchiveCleanupCompaction u v ∧ ¬ entryAllows .loopOfflineGC u v) ∧
    (u.control.serverGC ≠ v.control.serverGC →
      ¬ entryAllows .loopClientGC u v ∧ ¬ entryAllows .loopWorkerReclaim u v) := by
  constructor
  · intro ne
    constructor
    · rintro (h | ⟨⟨h, _⟩, _⟩) <;> exact ne (congrArg (fun x => x.control.clientGC) h).symm
    · exact fun h => ne (congrArg (fun x => x.control.clientGC) h).symm
  · intro ne
    constructor
    · rintro (h | ⟨k, s, _, h⟩) <;> exact ne (congrArg (fun x => x.control.serverGC) h).symm
    · rintro ⟨_, _, _, _, _, _, h⟩
      exact ne (congrArg (fun x => x.control.serverGC) h).symm

end KanderFormal.Proofs.UnifiedWorkflowRefinement

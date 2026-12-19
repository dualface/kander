import KanderFormal.Proofs.UnifiedWorkflow
import KanderFormal.Proofs.UnifiedWorkflowProdClock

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
    (inc : l.seq < l'.seq) (a : AtLedger p l)
    (other : e ≠ .postTaskRequestAnswer ∧ e ≠ .loopWorkerServe := by decide) :
    ∃ q, Write e p q ∧ AtLedger q l' := by
  obtain ⟨wf, noneYet, eq, confirmed, ready⟩ := a
  let next := { project p with residual := board l' }
  have h : UnifiedStep witnessUnifiedConfig (project p) next :=
    .stepResidual noneYet (fun _ => trivial) (fun _ => confirmed) ⟨k, by rw [eq]; exact label⟩ ready
  have ha := route (project p) eq
  have hs : ProdStep witnessUnifiedConfig p (applyUnifiedToProd p none next e) :=
    .execUnified (request := none) e none h ha ⟨fun h => absurd h ne, fun _ h => by cases h⟩ (.unchanged rfl rfl) (.other other)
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
  · rintro ⟨_,_,_,_,n,t,_,first⟩ ⟨key,z,_,second⟩
    have eq := congrArg (fun s => s.control.notes.length) (first.symm.trans second)
    unfold writeRequest at eq
    split at eq <;> simp [postRequest, putRequest] at eq
  · rintro ⟨id, t, ⟨_, p, a⟩, first⟩ hCancel
    have checkCancel : ∀ key t' q,
        v.control.otherOrders = (putOrder u.control key t').otherOrders ∧
        v.startOrder = putFocus u.control u.startOrder key t' →
        step StartOrder.M q (StartOrder.enc (taskOrder u.control u.startOrder key).ord) ⟨"cancel", []⟩ =
          some (StartOrder.enc t'.ord) → False := by
      intro key t' q hOrd bStep
      have eq1 : taskOrder v.control v.startOrder id = t := by
        rw [first]; dsimp only; rw [read_written_order, ite_eq_left rfl]
      have eq2 : taskOrder v.control v.startOrder id =
          if id = key then t' else taskOrder u.control u.startOrder id := by
        have hEq : taskOrder v.control v.startOrder id =
            taskOrder (putOrder u.control key t') (putFocus u.control u.startOrder key t') id := by
          unfold taskOrder; rw [hOrd.1, hOrd.2]
          have hTask : v.control.orderTask = (putOrder u.control key t').orderTask := by
            rw [first]; rfl
          rw [hTask]
        rw [hEq, read_written_order]
      have eq := eq1.symm.trans eq2
      rw [StartOrder.step_accept] at a
      rw [StartOrder.step_cancel] at bStep
      split at a
      · rename_i yes
        split at bStep
        · by_cases same : id = key
          · rw [ite_eq_left same] at eq
            subst t'
            have impossible := StartOrder.enc_inj (Option.some.inj (a.trans bStep.symm))
            cases impossible
          · rw [ite_eq_right same] at eq
            have fact := StartOrder.enc_inj (Option.some.inj a)
            rw [eq] at fact
            have original := congrArg StartOrder.Ord.st fact
            simp [yes] at original
        · cases bStep
      · cases a
    rcases hCancel with ⟨key, t', ⟨_, q, b⟩, second⟩ | ⟨_, _, _, mid, _, _, ⟨key, t', ⟨_, q, b⟩, second⟩, hEq⟩
    · exact checkCancel key t' q ⟨congrArg (fun s => s.control.otherOrders) second, congrArg (fun s => s.startOrder) second⟩ b
    · exact checkCancel key t' q
        ⟨by rw [hEq, second], by rw [hEq, second]⟩ b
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
    (u.control.reviewCompaction ≠ v.control.reviewCompaction →
      ¬ entryAllows .loopClientGC u v ∧ ¬ entryAllows .loopWorkerReclaim u v) := by
  constructor
  · intro ne
    constructor
    · rintro (h | ⟨⟨h, _⟩, _⟩) <;> exact ne (congrArg (fun x => x.control.clientGC) h).symm
    · exact fun h => ne (congrArg (fun x => x.control.clientGC) h).symm
  · intro ne
    constructor
    · rintro (h | ⟨k, s, _, h⟩) <;> exact ne (congrArg (fun x => x.control.reviewCompaction) h).symm
    · rintro ⟨_, _, _, _, _, _, h⟩
      exact ne (congrArg (fun x => x.control.reviewCompaction) h).symm

theorem neg_handoff_commit_shell_only_refused (u : UnifiedState) (s : State)
    (hNe : s ≠ u.control.handoff) :
    ¬ entryAllows .postTaskHandoff u { u with control := { u.control with handoff := s } } := by
  rintro (⟨_, _, _, _, _, _, mid1, mid2, _, _, hCard, hOrd, hEq⟩ | ⟨p, g, same, s', hRep, hEq⟩)
  · obtain ⟨r, r', i, m, m', hRos, hMid1, hGet, hR', _, _, hCol2, hCol7, _⟩ := hCard
    have hRosEq : mid2.roster = some r' := by
      rcases hOrd with ⟨_, _, rfl⟩ | ⟨_, _, rfl⟩ <;> simp [hMid1]
    have hSameRos := congrArg UnifiedState.roster hEq
    simp only [hRos, hRosEq, Option.some.injEq] at hSameRos
    have hDet := congrArg PlanRoster.detached hSameRos
    rw [hR'] at hDet
    have hElem := congrArg (fun xs => xs[i]?) hDet
    dsimp only at hElem
    have hLen : i < r.detached.length := (List.getElem?_eq_some_iff.mp hGet).1
    have hSet : (MultiTakeoverModel.setSlot r.detached i m')[i]? = some m' := by
      simp [MultiTakeoverModel.setSlot, hLen]
    rw [hGet, hSet] at hElem
    cases hElem
    omega
  · have hEqS : s = s' := by simpa using congrArg (fun x => x.control.handoff) hEq
    subst hEqS
    have hPres : s = u.control.handoff := by
      unfold step at hRep
      have hFind : HandoffContract.M.findEvent "replayHandoff" =
          some Machines.HandoffContract.replayHandoffEvent := rfl
      rw [hFind] at hRep
      simp only [Option.bind_some] at hRep
      cases hb : bindArgs HandoffContract.M p Machines.HandoffContract.replayHandoffEvent.args [natV g, boolV same] with
      | none => simp [hb] at hRep
      | some args =>
        rw [hb] at hRep
        simp only [Option.bind_some] at hRep
        cases hg : eval { m := HandoffContract.M, params := p, state := u.control.handoff, args := args, bound := [] }
            Machines.HandoffContract.replayHandoffEvent.guard with
        | none => simp [hg] at hRep
        | some gv =>
          rw [hg] at hRep
          simp only [Option.bind_some] at hRep
          split at hRep
          · simp only [Machines.HandoffContract.replayHandoffEvent, evalAssigns, Option.map_some, applyUpdates, Option.some.injEq, lookup, Option.getD_none] at hRep
            simpa using hRep.symm
          · cases hRep
    exact hNe hPres

theorem neg_import_cross_route {r1 r2 : ImportRoute} (hne : r1 ≠ r2) (u v : UnifiedState) :
    OnlyBoardImport r1 u v → ¬ entryAllows (importRouteEntry r2) u v := by
  rintro ⟨req1, hr1, _, hv1⟩ h2
  have hOnly : OnlyBoardImport r2 u v := by
    cases r2 <;> exact h2
  obtain ⟨req2, hr2, _, hv2⟩ := hOnly
  have hLast := congrArg (fun x => x.control.lastImport) (hv1.symm.trans hv2)
  have hRec := Option.some.inj hLast
  have hRoute := congrArg BoardImportRecord.route hRec
  exact hne (hr1.symm.trans (hRoute.trans hr2))

def BoardImportConflictOutcome (p : ProdState) (route : ImportRoute)
    (tasks : List ImportCardEntry) (records : List ImportRecordEntry)
    (expectedAdded : List ImportCardEntry) (expectedCopied : List ImportRecordEntry) : Prop :=
  evalProdWrite witnessUnifiedConfig p (.core (.importBoard ⟨route, tasks, records, false⟩)) =
    .rejected .invalidTransition p ∧
  (∀ b cs rs, ¬ entryAllows (importRouteEntry route) (project p)
    { project p with control := { (project p).control with
      importCount := (project p).control.importCount + 1
      lastImport := some ⟨route, tasks, records, b, false⟩
      importedCards := cs
      importedRecords := rs } }) ∧
  (∃ q : ProdState,
    evalProdWrite witnessUnifiedConfig p (.core (.importBoard ⟨route, tasks, records, true⟩)) = .accepted q ∧
    ProdStep witnessUnifiedConfig p q ∧
    ProdWellFormed witnessUnifiedConfig q ∧
    (project q).control.importCount = (project p).control.importCount + 1 ∧
    (project q).control.lastImport = some ⟨route, tasks, records, true, true⟩ ∧
    (project q).control.importedCards = (project p).control.importedCards ++ expectedAdded ∧
    (project q).control.importedRecords = (project p).control.importedRecords ++ expectedCopied)

private theorem board_import_conflict_pair {p : ProdState}
    (hWF : ProdWellFormed witnessUnifiedConfig p)
    (hReady : BusinessReady (project p).control)
    (tasks : List ImportCardEntry) (records : List ImportRecordEntry)
    (expectedAdded : List ImportCardEntry) (expectedCopied : List ImportRecordEntry)
    (hPlan : ∀ r s, boardImportPlan (boardImportTargetSnapshot (project p)) ⟨r, tasks, records, s⟩ =
      ⟨true, expectedAdded, expectedCopied⟩) :
    ∀ route : ImportRoute,
      BoardImportConflictOutcome p route tasks records expectedAdded expectedCopied := by
  intro route
  refine ⟨?_, ?_, ?_⟩
  · unfold evalProdWrite
    have hNot : ¬ BoardMergeAllowed true false := refuse_unsafe_maintenance.2.1
    simp only [receiptRouteReady, Bool.not_true, Bool.false_eq_true, ↓reduceIte, replayReceipt,
      Option.isSome_none, executeCore, hReady, hPlan, hNot, ↓reduceDIte, coreFailure]
  · intro b cs rs hAllow
    have hOnly : OnlyBoardImport route (project p)
        { project p with control := { (project p).control with
          importCount := (project p).control.importCount + 1
          lastImport := some ⟨route, tasks, records, b, false⟩
          importedCards := cs
          importedRecords := rs } } := by
      cases route <;> exact hAllow
    obtain ⟨req, hR, hMerge, hEq⟩ := hOnly
    have hRec := Option.some.inj (congrArg (fun x => x.control.lastImport) hEq)
    have hTasks : tasks = req.tasks := congrArg BoardImportRecord.tasks hRec
    have hRecs : records = req.records := congrArg BoardImportRecord.records hRec
    have hSkip : false = req.skipConflicts := congrArg BoardImportRecord.skipConflicts hRec
    have hReq : req = ⟨route, tasks, records, false⟩ := by
      cases req
      dsimp only at hR hTasks hRecs hSkip
      subst hR hTasks hRecs hSkip
      rfl
    rw [hReq, hPlan] at hMerge
    exact refuse_unsafe_maintenance.2.1 hMerge
  · let req : BoardImportInput := ⟨route, tasks, records, true⟩
    let uNext : UnifiedState :=
      { project p with control := { (project p).control with
        importCount := (project p).control.importCount + 1
        lastImport := some ⟨route, tasks, records, true, true⟩
        importedCards := (project p).control.importedCards ++ expectedAdded
        importedRecords := (project p).control.importedRecords ++ expectedCopied } }
    let q : ProdState := applyUnifiedToProd p none uNext (importRouteEntry route)
    have hAcc : evalProdWrite witnessUnifiedConfig p (.core (.importBoard req)) = .accepted q := by
      have hMerge : BoardMergeAllowed true true := refuse_unsafe_maintenance.1
      have hLease : LeaseWriteReady p uNext := .unchanged rfl rfl
      unfold evalProdWrite
      simp only [receiptRouteReady, Bool.not_true, Bool.false_eq_true, ↓reduceIte, replayReceipt,
        Option.isSome_none, executeCore, hReady, req, hPlan, hMerge, ↓reduceDIte]
      change (if LeaseWriteReady p uNext then ProdWriteOutcome.accepted q else ProdWriteOutcome.rejected .invalidTransition p) =
        ProdWriteOutcome.accepted q
      simp only [hLease, ↓reduceIte]
    have hRef := evalProdWrite_accepted_refines_prodStep hWF hAcc
    have hProjQ : project q = uNext := project_applyUnifiedToProd p none uNext (importRouteEntry route)
    have hStep : ProdStep witnessUnifiedConfig p q := by
      rcases hRef.1 with ⟨hEq, _⟩ | hStep
      · have hCnt := congrArg (fun s => (project s).control.importCount) hEq
        rw [hProjQ] at hCnt
        exact False.elim (Nat.succ_ne_self _ hCnt)
      · exact hStep
    exact ⟨q, hAcc, hStep, hRef.2.1, by simp [hProjQ, uNext], by simp [hProjQ, uNext],
      by simp [hProjQ, uNext], by simp [hProjQ, uNext]⟩

theorem board_import_conflict_refused_without_skip_and_accepted_with_skip :
    ∃ p : ProdState,
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified (project p) ∧
      ProdWellFormed witnessUnifiedConfig p ∧
      (∀ route : ImportRoute,
        BoardImportConflictOutcome p route [⟨1, 99⟩] [] [] []) := by
  let uServing : UnifiedState :=
    { witnessInitialUnified with
      control := servingControlPlane witnessUnifiedConfig.control 0 (fun _ => 10) }
  have hBoot : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified uServing :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h)))) (.nil _))
  have hInv : UnifiedInv witnessUnifiedConfig uServing := by
    have h0 : UnifiedInv witnessUnifiedConfig witnessInitialUnified := witnessInitialUnified_inv
    have h1 := (unified_step_preserves_inv
      (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h)))) h0).1
    exact (unified_step_preserves_inv
      (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h)))) h1).1
  let p := fromUnified uServing 0 (fun _ => 10)
  have hWF : ProdWellFormed witnessUnifiedConfig p := fromUnified_wf hInv 0 (fun _ => 10)
  have hSnap : boardImportTargetSnapshot (project p) =
      ⟨[⟨1, 1⟩, ⟨2, 1⟩, ⟨3, 1⟩, ⟨4, 1⟩], [], [], [], false⟩ := rfl
  have hPlan : ∀ r s, boardImportPlan (boardImportTargetSnapshot (project p)) ⟨r, [⟨1, 99⟩], [], s⟩ =
      ⟨true, [], []⟩ := fun _ _ => by rw [hSnap]; rfl
  exact ⟨p, hBoot, hWF, board_import_conflict_pair hWF ⟨rfl, rfl⟩ [⟨1, 99⟩] [] [] [] hPlan⟩

theorem board_import_identical_card_record_conflict_refused_and_skipped :
    ∃ p : ProdState,
      WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified (project p) ∧
      ProdWellFormed witnessUnifiedConfig p ∧
      (∀ route : ImportRoute,
        BoardImportConflictOutcome p route [⟨10, 1⟩] [⟨.dispatch, 10, [(0, 2)], [10]⟩] [] [] ∧
        BoardImportConflictOutcome p route [⟨10, 1⟩, ⟨11, 1⟩, ⟨12, 1⟩]
          [⟨.dispatch, 10, [(0, 2)], [10]⟩, ⟨.reviewPlan, 20, [(0, 1)], [10, 11]⟩, ⟨.dispatch, 11, [(0, 3)], [10]⟩]
          [⟨12, 1⟩] [] ∧
        BoardImportConflictOutcome p route [⟨10, 1⟩] [⟨.reviewTask, 10, [(0, 2)], [10]⟩] [] []) := by
  let uServing : UnifiedState :=
    { witnessInitialUnified with
      control := servingControlPlane witnessUnifiedConfig.control 0 (fun _ => 10) }
  have hBoot : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified uServing :=
    .cons (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h))))
      (.cons (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h)))) (.nil _))
  have hInv0 : UnifiedInv witnessUnifiedConfig uServing := by
    have h0 : UnifiedInv witnessUnifiedConfig witnessInitialUnified := witnessInitialUnified_inv
    have h1 := (unified_step_preserves_inv
      (.stepControl (.startupLoad (.finishOpenLoad rfl rfl rfl rfl (by intro id h; cases h)))) h0).1
    exact (unified_step_preserves_inv
      (.stepControl (.startupLoad (.publishServerReady rfl rfl rfl rfl (by intro id h; cases h)))) h1).1
  let seedRecs : List ImportRecordEntry :=
    [⟨.dispatch, 10, [(0, 1)], [10]⟩, ⟨.reviewTask, 10, [(0, 1)], [10]⟩]
  let seedReq : BoardImportInput := ⟨.server, [⟨10, 1⟩], seedRecs, false⟩
  have hSnap0 : boardImportTargetSnapshot uServing =
      ⟨[⟨1, 1⟩, ⟨2, 1⟩, ⟨3, 1⟩, ⟨4, 1⟩], [], [], [], false⟩ := rfl
  have hSeedPlan : boardImportPlan (boardImportTargetSnapshot uServing) seedReq =
      ⟨false, [⟨10, 1⟩], seedRecs⟩ := by rw [hSnap0]; rfl
  have hSeedMerge : BoardMergeAllowed (boardImportPlan (boardImportTargetSnapshot uServing) seedReq).hasConflicts false := by
    rw [hSeedPlan]
    rfl
  let uSeed : UnifiedState :=
    { uServing with control := { uServing.control with
      importCount := uServing.control.importCount + 1
      lastImport := some ⟨.server, [⟨10, 1⟩], seedRecs, false, false⟩
      importedCards := uServing.control.importedCards ++ [⟨10, 1⟩]
      importedRecords := uServing.control.importedRecords ++ seedRecs } }
  have hSeedStep : UnifiedStep witnessUnifiedConfig uServing uSeed := by
    have hStep := UnifiedStep.stepControl (cfg := witnessUnifiedConfig)
      (.importBoard ⟨rfl, rfl⟩ (boardImportTargetSnapshot uServing) seedReq hSeedMerge)
      ⟨fun _ diff => (diff rfl).elim, fun _ => ⟨_, rfl, rfl, hSeedMerge, rfl, rfl⟩⟩
    simpa [uSeed, seedReq, hSeedPlan] using hStep
  have hPath : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) witnessInitialUnified uSeed :=
    WorkflowProgress.Path.append hBoot (.cons hSeedStep (.nil _))
  have hInvSeed : UnifiedInv witnessUnifiedConfig uSeed :=
    (unified_step_preserves_inv hSeedStep hInv0).1
  let p := fromUnified uSeed 0 (fun _ => 10)
  have hWF : ProdWellFormed witnessUnifiedConfig p := fromUnified_wf hInvSeed 0 (fun _ => 10)
  have hSnap : boardImportTargetSnapshot (project p) =
      ⟨[⟨1, 1⟩, ⟨2, 1⟩, ⟨3, 1⟩, ⟨4, 1⟩, ⟨10, 1⟩], [], [], seedRecs, false⟩ := rfl
  have hPurePlan : ∀ r s, boardImportPlan (boardImportTargetSnapshot (project p))
      ⟨r, [⟨10, 1⟩], [⟨.dispatch, 10, [(0, 2)], [10]⟩], s⟩ = ⟨true, [], []⟩ := fun _ _ => by rw [hSnap]; rfl
  have hClosurePlan : ∀ r s, boardImportPlan (boardImportTargetSnapshot (project p))
      ⟨r, [⟨10, 1⟩, ⟨11, 1⟩, ⟨12, 1⟩],
        [⟨.dispatch, 10, [(0, 2)], [10]⟩, ⟨.reviewPlan, 20, [(0, 1)], [10, 11]⟩, ⟨.dispatch, 11, [(0, 3)], [10]⟩], s⟩ =
      ⟨true, [⟨12, 1⟩], []⟩ := fun _ _ => by rw [hSnap]; rfl
  have hExclPlan : ∀ r s, boardImportPlan (boardImportTargetSnapshot (project p))
      ⟨r, [⟨10, 1⟩], [⟨.reviewTask, 10, [(0, 2)], [10]⟩], s⟩ = ⟨true, [], []⟩ := fun _ _ => by rw [hSnap]; rfl
  exact ⟨p, hPath, hWF, fun route =>
    ⟨board_import_conflict_pair hWF ⟨rfl, rfl⟩ [⟨10, 1⟩] [⟨.dispatch, 10, [(0, 2)], [10]⟩] [] [] hPurePlan route,
     board_import_conflict_pair hWF ⟨rfl, rfl⟩ [⟨10, 1⟩, ⟨11, 1⟩, ⟨12, 1⟩]
       [⟨.dispatch, 10, [(0, 2)], [10]⟩, ⟨.reviewPlan, 20, [(0, 1)], [10, 11]⟩, ⟨.dispatch, 11, [(0, 3)], [10]⟩]
       [⟨12, 1⟩] [] hClosurePlan route,
     board_import_conflict_pair hWF ⟨rfl, rfl⟩ [⟨10, 1⟩] [⟨.reviewTask, 10, [(0, 2)], [10]⟩] [] [] hExclPlan route⟩⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement

import KanderFormal.Proofs.JointReviewProgress

/-! Reservation, paged-upload, and numeric-ceiling refusal theorems on the
unified `JointStep` transition relation. -/
namespace KanderFormal.Proofs.JointReviewRefusals

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions
open ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress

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

theorem pre_reclaim_rows_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (rows : List SourceRow) (o : ReviewedDelivery.Observation)
    (r : SourceRow) (hr : r ∈ rows)
    (genAdvanced : o.generation r.version.id = r.version.generation + 1) :
    ReviewedDelivery.reserve plan sealedState (recordedWindow source completed.reverse cycle)
      o completed.reverse rows = none :=
  stale_member_cannot_reserve plan completed sealedState source cycle rows o r hr
    (Or.inr (by rw [genAdvanced]; exact Nat.succ_ne_self _))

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

theorem revision_ceiling_refuses_disposition (active : ReviewAdvanceRounds.Batch)
    (orig : ReviewReworkProgress.Record) (atLimit : active.board.revision orig.pair.task = 2^64 - 1) :
    ReviewAdvanceEvidence.revisionWritable (active.board.revision orig.pair.task) = false := by
  rw [atLimit, ReviewAdvanceEvidence.revision_writable _ (by omega)]; decide

theorem revision_ceiling_refuses_advance (n : Nat) (atLimit : n = 2^64 - 1) :
    ReviewAdvanceEvidence.revisionWritable n = false := by
  rw [atLimit, ReviewAdvanceEvidence.revision_writable _ (by omega)]; decide

theorem batch_slot_ceiling_refuses_reserve (p : Plan) (sealed : State) (w : SealWindow)
    (o : ReviewedDelivery.Observation) (slots : List Slot) (rows : List SourceRow) (atLimit : 2^32 ≤ p.closed.length) :
    ReviewedDelivery.reserve p sealed w o slots rows = none := by
  have notLt : ¬ (p.closed.length < 2^32) := Nat.not_lt.mpr atLimit; simp [ReviewedDelivery.reserve, guard, notLt]

theorem mismatched_roster_cannot_claim_paged_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord) (rows : List SourceRow)
    (uReq : UploadRequest) (liveCoord : UploadActor) (stored : List DeliveryUploadPage) (fresh : Bool)
    (mismatch : RosterAssembly.sameMembers
      (stored.flatMap (fun p => p.members.map DeliveredMember.version)) (rows.map SourceRow.version) = false) :
    ¬ JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | claimPagedUpload _ _ _ _ _ _ _ snap _ _ => simp [RosterAssembly.acceptsSnapshot, mismatch] at snap

theorem stale_coordinator_cannot_claim_paged_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord) (rows : List SourceRow)
    (uReq : UploadRequest) (liveCoord : UploadActor) (stored : List DeliveryUploadPage) (fresh : Bool)
    (handedOff : liveCoord ≠ uReq.actor) :
    ¬ JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | claimPagedUpload _ header reqActor _ leaseOK _ _ snap _ _ =>
    subst leaseOK
    have hFalse : decide (reqActor = uReq.actor) = false := decide_eq_false handedOff
    have hClaim : RosterAssembly.claimReady true (!stored.isEmpty) true
        (decide (reassembleRequest header reqActor stored = uReq)) false = false := by
      cases (!stored.isEmpty) <;> cases decide (reassembleRequest header reqActor stored = uReq) <;> decide
    simp [RosterAssembly.acceptsSnapshot, hFalse, hClaim] at snap

theorem tampered_page_delivery_commit_cannot_claim_paged_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord) (rows : List SourceRow)
    (uReq : UploadRequest) (liveCoord : UploadActor) (stored : List DeliveryUploadPage) (fresh : Bool)
    (tampered : stored.flatMap (fun p => p.members.map fun m => (m.version, m.deliveryCommit)) ≠ uReq.members) :
    ¬ JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | claimPagedUpload _ header reqActor _ _ _ _ snap _ _ =>
    have wrongReq : reassembleRequest header reqActor stored ≠ uReq := by
      intro hEq; exact tampered (congrArg UploadRequest.members hEq)
    have hFalse : decide (reassembleRequest header reqActor stored = uReq) = false := decide_eq_false wrongReq
    have hClaim : RosterAssembly.claimReady true (!stored.isEmpty) true false (decide (reqActor = uReq.actor)) = false := by
      cases (!stored.isEmpty) <;> cases decide (reqActor = uReq.actor) <;> decide
    simp [RosterAssembly.acceptsSnapshot, hFalse, hClaim] at snap

theorem wrong_published_delivery_commit_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pg : DeliveryUploadPage) (hPg : pg ∈ pages)
    (m : DeliveredMember) (hM : m ∈ pg.members)
    (rec : PublishedDeliveryRecord) (hPub : pubDeliveries m.version.id = some rec)
    (wrongCommit : m.deliveryCommit ≠ rec.deliveryCommit) :
    ¬ JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | reserveDirect _ _ _ publishedOK _ _ =>
    exact wrongCommit (publishedOK pg hPg m hM rec hPub).1

theorem empty_roster_cannot_reserve
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) :
    ¬ JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows [])
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | reserveDirect _ _ bound _ _ live =>
    have hRowsNil : rows = [] := by cases rows with | nil => rfl | cons _ _ => simp at bound
    subst hRowsNil; simp at live

theorem wrong_published_delivery_commit_cannot_start_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (uReq : UploadRequest) (liveCoord : UploadActor)
    (pg : DeliveryUploadPage) (hPg : pg ∈ pages)
    (m : DeliveredMember) (hM : m ∈ pg.members)
    (rec : PublishedDeliveryRecord) (hPub : pubDeliveries m.version.id = some rec)
    (wrongCommit : m.deliveryCommit ≠ rec.deliveryCommit) :
    ¬ JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord [] pages true) := by
  intro h
  cases h with
  | startPagedUpload _ _ _ _ publishedOK _ _ =>
    exact wrongCommit (publishedOK pg hPg m hM rec hPub).1

theorem stale_delivery_roster_refused_then_fresh_succeeds
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (stalePages freshPages : List DeliveryUploadPage)
    (uReq : UploadRequest) (liveCoord : UploadActor)
    (staleBound : stalePages.flatMap (fun p => p.members.map fun m => (m.version, m.goal)) ≠
      rows.map fun r => (r.version, r.goal))
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch pubDeliveries freshPages)
    (freshFrozen : freshPages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (freshOrdered : DeliveryOrdered freshPages) :
    ¬ JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows stalePages)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) ∧
    ¬ JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows stalePages)
                (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord [] stalePages true) ∧
    ∃ t, Path JointStep (.deliveryReady plan completed sealedState source cycle pubDeliveries rows stalePages) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  refine ⟨?_, ?_, ?_⟩
  · intro h; cases h with | reserveDirect _ _ bound _ _ _ => exact staleBound bound
  · intro h; cases h with | startPagedUpload _ _ _ _ _ bound _ => exact staleBound bound
  · obtain ⟨term, pDeliv, out⟩ := sealed_to_delivery plan completed sealedState source cycle pubDeliveries
      rows freshPages o header actor headerCommit reserved live publishedOK freshFrozen freshOrdered
    exact ⟨term, .cons .discardDeliveryRoster pDeliv, out⟩

theorem wrong_published_delivery_commit_cannot_claim_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (uReq : UploadRequest) (liveCoord : UploadActor)
    (stored : List DeliveryUploadPage) (fresh : Bool)
    (pg : DeliveryUploadPage) (hPg : pg ∈ stored)
    (m : DeliveredMember) (hM : m ∈ pg.members)
    (rec : PublishedDeliveryRecord) (hPub : pubDeliveries m.version.id = some rec)
    (wrongCommit : m.deliveryCommit ≠ rec.deliveryCommit) :
    ¬ JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored [] fresh)
                (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  intro h
  cases h with
  | claimPagedUpload _ _ _ _ _ _ publishedOK _ _ _ =>
    exact wrongCommit (publishedOK pg hPg m hM rec hPub).1

theorem wrong_predecessor_followup_refused
    (plan : Plan) (completed : List Slot) (later : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node) (source : SealWindow) (cycle : Nat → String)
    (execs : ReworkExecState) (rows : List SourceRow)
    (pending : List CycleChange) (n : ReviewConclusion.Node) (runAssign : ReviewReworkProgress.Run)
    (nextTable : ReviewCopyProgress.Table)
    (missingPrev : ∀ old ∈ chain, old.id ≠ n.previous) :
    ¬ JointStep (.rework plan completed later active origs copies chain source cycle execs rows pending)
                (.rework plan completed later {active with runs := runAssign :: active.runs}
                  (recordOriginal origs runAssign.id (n.id, n.commit))
                  (saveCopies copies runAssign.id nextTable)
                  (n :: chain) source cycle execs rows pending) := by
  intro h
  generalize hDst : JointState.rework plan completed later
      {active with runs := runAssign :: active.runs}
      (recordOriginal origs runAssign.id (n.id, n.commit))
      (saveCopies copies runAssign.id nextTable)
      (n :: chain) source cycle execs rows pending = dst at h
  cases h with
  | followupRun n' _ _ _ _ _ _ _ _ _ ran _ =>
    injection hDst.symm with _ _ _ _ _ _ hChain _ _ _ _ _
    injection hChain with hNode _; subst hNode
    have hFindNone : chain.find? (fun r => r.id == n'.previous) = none := by
      apply List.find?_eq_none.mpr
      intro old hOld
      simp [missingPrev old hOld]
    have hPredFalse : predecessor n' chain = false := by
      have hPrev : PlanEvidence.accepts "previousRun" [false, false, false, false, false, false] = false := by decide
      simp [predecessor, hFindNone, hPrev]
    simp [executeFollowup, hPredFalse] at ran
  | publishCopies | submitDisposition | advanceBatch | reclaimDuringRework | rebindDuringRework | publishReclaimedDelivery | refreshReworkMemberRevision =>
    injection hDst.symm with _ _ _ _ _ _ hChain _ _ _ _ _
    have hLen := congrArg List.length hChain; simp at hLen
  | _ => cases hDst

private theorem wrong_req_cannot_claim_paged_upload
    (uReq : UploadRequest) (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) (current : List RosterAssembly.VersionedMember) (nonempty : Bool)
    (wrongReq : reassembleRequest header actor stored ≠ uReq) :
    RosterAssembly.acceptsSnapshot true nonempty true
      (decide (reassembleRequest header actor stored = uReq))
      (decide (actor = uReq.actor))
      (stored.flatMap (fun p => p.members.map DeliveredMember.version)) current = false := by
  have hFalse : decide (reassembleRequest header actor stored = uReq) = false := decide_eq_false wrongReq
  have hClaim : RosterAssembly.claimReady true nonempty true false (decide (actor = uReq.actor)) = false := by
    cases nonempty <;> cases decide (actor = uReq.actor) <;> decide
  simp [RosterAssembly.acceptsSnapshot, hFalse, hClaim]

theorem changed_commit_cannot_claim_paged_upload
    (uReq : UploadRequest) (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) (current : List RosterAssembly.VersionedMember) (nonempty : Bool)
    (changedCommit : header.commit ≠ uReq.header.commit) :
    RosterAssembly.acceptsSnapshot true nonempty true
      (decide (reassembleRequest header actor stored = uReq))
      (decide (actor = uReq.actor))
      (stored.flatMap (fun p => p.members.map DeliveredMember.version)) current = false :=
  wrong_req_cannot_claim_paged_upload uReq header actor stored current nonempty
    (fun hEq => changedCommit (congrArg (fun r => r.header.commit) hEq))

theorem changed_expected_target_cannot_claim_paged_upload
    (uReq : UploadRequest) (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) (current : List RosterAssembly.VersionedMember) (nonempty : Bool)
    (changedTarget : header.expectedTarget ≠ uReq.header.expectedTarget) :
    RosterAssembly.acceptsSnapshot true nonempty true
      (decide (reassembleRequest header actor stored = uReq))
      (decide (actor = uReq.actor))
      (stored.flatMap (fun p => p.members.map DeliveredMember.version)) current = false :=
  wrong_req_cannot_claim_paged_upload uReq header actor stored current nonempty
    (fun hEq => changedTarget (congrArg (fun r => r.header.expectedTarget) hEq))

theorem changed_edges_cannot_claim_paged_upload
    (uReq : UploadRequest) (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) (current : List RosterAssembly.VersionedMember) (nonempty : Bool)
    (changedEdges : stored.flatMap (fun p => p.edges) ≠ uReq.edges) :
    RosterAssembly.acceptsSnapshot true nonempty true
      (decide (reassembleRequest header actor stored = uReq))
      (decide (actor = uReq.actor))
      (stored.flatMap (fun p => p.members.map DeliveredMember.version)) current = false :=
  wrong_req_cannot_claim_paged_upload uReq header actor stored current nonempty
    (fun hEq => changedEdges (congrArg UploadRequest.edges hEq))

private theorem plan_rebind_open_refusal (p : Plan) :
    planRebind p p.state true true true = some p.state := by
  have hFind : Machines.ReviewPlan.reviewPlanMachine.findEvent "rebind" = some Machines.ReviewPlan.rebindEvent := rfl
  simp [planRebind, step, hFind,
    Machines.ReviewPlan.rebindEvent, Machines.ReviewPlan.boolArgs, Machines.ReviewPlan.allArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.f, Machines.ReviewPlan.a,
    bindArgs, Ty.conforms, STy.conforms, boolV, Plan.state, lookup, eval, boolAnd,
    evalAssigns, applyUpdates]

/-- External post-reclaim delivery publication + refresh input for one
reclaimed member: supplies the new execution's `delivCommit`, the current
reclaimed `SourceRow`, and `reviewCopy` so `JointStep.publishReclaimedDelivery`
and `JointStep.refreshReworkMemberRevision` advance `execs` and `rows` from
`working` back to `review`/`Standing`. -/
structure ReclaimRecovery where
  memberID : Nat
  delivCommit : String
  reclaimedRow : SourceRow
  reviewCopy : State

def applyRecoveryExecs (execs : ReworkExecState) (rec : ReclaimRecovery) : ReworkExecState :=
  let pubRec : PublishedDeliveryRecord :=
    ⟨rec.memberID, execs.claimExec rec.memberID, rec.reclaimedRow.version.generation,
     rec.reclaimedRow.version.revision + 1, rec.delivCommit⟩
  {execs with
    publishedDelivery := updateOpt execs.publishedDelivery rec.memberID (some pubRec)
    deliveredExec := updateCycle execs.deliveredExec rec.memberID pubRec.executionID
    deliveredGen := updateNat execs.deliveredGen rec.memberID pubRec.generation}

def applyRecoveryRows (rows : List SourceRow) (rec : ReclaimRecovery) (execs : ReworkExecState) : List SourceRow :=
  let pubRec : PublishedDeliveryRecord :=
    ⟨rec.memberID, execs.claimExec rec.memberID, rec.reclaimedRow.version.generation,
     rec.reclaimedRow.version.revision + 1, rec.delivCommit⟩
  applyReclaimedDelivery (bumpRowRevision rows rec.memberID) rec.memberID
    (pubRec.publishedRevision + 1) (snapshotFromRecord pubRec rec.reviewCopy)

def recoverExecs : ReworkExecState → List ReclaimRecovery → ReworkExecState
  | execs, [] => execs
  | execs, r :: rs => recoverExecs (applyRecoveryExecs execs r) rs

def recoverRows : ReworkExecState → List SourceRow → List ReclaimRecovery → List SourceRow
  | _, rows, [] => rows
  | execs, rows, r :: rs => recoverRows (applyRecoveryExecs execs r) (applyRecoveryRows rows r execs) rs

def RecoveriesValid (source : SealWindow) : ReworkExecState → List SourceRow → List ReclaimRecovery → Prop
  | _, _, [] => True
  | execs, rows, rec :: rest =>
    rec.memberID ∈ source.memberIDs ∧
    source.excluded rec.memberID = false ∧
    rec.reclaimedRow ∈ rows ∧
    rec.reclaimedRow.version.id = rec.memberID ∧
    (∀ r ∈ rows, r.version.id = rec.memberID → r = rec.reclaimedRow) ∧
    rec.delivCommit ≠ "" ∧
    RecoveriesValid source (applyRecoveryExecs execs rec) (applyRecoveryRows rows rec execs) rest

private theorem lift_reclaim_recoveries (p : Plan) (rs : List Slot) (later : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String))
    (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String)
    (recs : List ReclaimRecovery) (execs : ReworkExecState) (rows : List SourceRow)
    (valid : RecoveriesValid source execs rows recs) :
    Path JointStep
      (.rework p rs later active origs copies chain source cycle execs rows [])
      (.rework p rs later active origs copies chain source cycle (recoverExecs execs recs) (recoverRows execs rows recs) []) := by
  induction recs generalizing execs rows with
  | nil => exact .nil _
  | cons rec rest ih =>
    obtain ⟨hList, hInc, hIn, hSameID, hUniq, hNonempty, hTail⟩ := valid
    let pubRec : PublishedDeliveryRecord :=
      ⟨rec.memberID, execs.claimExec rec.memberID, rec.reclaimedRow.version.generation,
       rec.reclaimedRow.version.revision + 1, rec.delivCommit⟩
    let pubExecs : ReworkExecState :=
      {execs with publishedDelivery := updateOpt execs.publishedDelivery rec.memberID (some pubRec)}
    let pubRows := bumpRowRevision rows rec.memberID
    have sPub : JointStep
        (.rework p rs later active origs copies chain source cycle execs rows [])
        (.rework p rs later active origs copies chain source cycle pubExecs pubRows []) :=
      .publishReclaimedDelivery rec.memberID rec.delivCommit rec.reclaimedRow hList hInc hIn hSameID hNonempty
    have hGen : ∀ r ∈ pubRows, r.version.id = rec.memberID → pubRec.generation = r.version.generation := by
      intro r hr hId
      obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr
      by_cases h0 : r0.version.id = rec.memberID
      · have hEq := hUniq r0 hr0 h0; subst hEq; simp [pubRec, h0]
      · simp [h0] at hId
    have hRev : ∀ r ∈ pubRows, r.version.id = rec.memberID → r.version.revision = pubRec.publishedRevision := by
      intro r hr hId
      obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr
      by_cases h0 : r0.version.id = rec.memberID
      · have hEq := hUniq r0 hr0 h0; subst hEq; simp [pubRec, h0]
      · simp [h0] at hId
    have sRefr : JointStep
        (.rework p rs later active origs copies chain source cycle pubExecs pubRows [])
        (.rework p rs later active origs copies chain source cycle
          (applyRecoveryExecs execs rec) (applyRecoveryRows rows rec execs) []) :=
      .refreshReworkMemberRevision rec.memberID pubRec rec.reviewCopy hList hInc
        (by simp [pubExecs, updateOpt]) rfl rfl hGen hRev
    exact .cons sPub (.cons sRefr (ih (applyRecoveryExecs execs rec) (applyRecoveryRows rows rec execs) hTail))

/-- General finite rework-prefix continuation from an UNSETTLED `.rework` state:
neither the close entry `e` nor the delivery roster `pages` is pre-populated in
`.rework`. From ANY reachable finite prefix of `JointStep` transitions in
`.rework` — including when `pendingF` is nonempty, reclaimed members are still
in `working` (violating `Standing`), and remaining peer dispositions / rework
rounds (`rounds`) and the final follow-up review (`clean`) have NOT yet run —
this theorem executes the remaining authorized suffix inside `JointStep`:
1. `rebindDuringRework` (when `pendingF ≠ []`),
2. `publishReclaimedDelivery` + `refreshReworkMemberRevision` for each
   reclaimed member in `recs` (returning `rowsF` from `working` to `review`),
3. `advanceBatch` rounds (`rounds`, submitting missing peer dispositions via
   `CheckedActions` and updating `active` and `origs`),
4. `followupRun` for `clean`,
5. `finishRework` constructing `Action.close e` from the updated state,
6. `schedule_prefix_can_finish` → `sealPlan` → `prepareDelivery pages`
   constructing `pages` from the updated `rowsR` and `execsR.publishedDelivery`
   → direct or paged delivery preserving INITIAL `rows0.map SourceRow.goal`. -/
theorem any_rework_prefix_can_finish
    (p : Plan) (rs : List Slot) (later : List Action)
    (active0 activeF : ReviewAdvanceRounds.Batch)
    (origs0 origsF : Nat → Option (String × String))
    (copies0 copiesF : Copies)
    (chain0 : List ReviewConclusion.Node)
    (tipF : ReviewConclusion.Node) (olderF : List ReviewConclusion.Node)
    (chainFValid : ReviewConclusion.Chain (tipF :: olderF))
    (source0 sourceF : SealWindow) (cycle0 cycleF : Nat → String)
    (execs0 execsF : ReworkExecState)
    (rows0 rowsF : List SourceRow)
    (pending0 pendingF : List CycleChange)
    (prefixPath : Path JointStep
      (.rework p rs later active0 origs0 copies0 chain0 source0 cycle0 execs0 rows0 pending0)
      (.rework p rs later activeF origsF copiesF (tipF :: olderF) sourceF cycleF execsF rowsF pendingF))
    (rebindPlanRoom : pendingF ≠ [] → ReviewAdvanceEvidence.revisionWritable activeF.planRevision = true)
    (recs : List ReclaimRecovery)
    (recsValid : RecoveriesValid (rebindMembers sourceF pendingF) execsF rowsF recs)
    (members : List String) (slot : Nat)
    (rounds : List (Correction × List (ReviewReworkProgress.Run × ReviewConclusion.Node)))
    (activeA : ReviewAdvanceRounds.Batch)
    (roundsValid : roundOriginalsValid origsF rounds)
    (roundSteps : ReviewAdvanceRounds.Steps members slot
      (if pendingF = [] then activeF else {activeF with planRevision := activeF.planRevision + 1})
      (rounds.map Prod.fst) activeA)
    (clean : ReviewConclusion.Node) (cleanAssign : ReviewReworkProgress.Run)
    (cleanOrigOK : ∀ prev, recordRoundOriginals origsF rounds cleanAssign.id = some prev →
      prev = (clean.id, clean.commit))
    (excludedName : String → Bool) (basis : String)
    (cleanNamed : clean.id ≠ "") (cleanFresh : ∀ old ∈ tipF :: olderF, old.id ≠ clean.id)
    (cleanLink : clean.previous = tipF.id ∧ clean.reviewed = tipF.commit)
    (tipCommitNonempty : tipF.commit ≠ "")
    (cleanBinding : clean.batch = tipF.batch ∧ clean.role = tipF.role ∧
      clean.reviewer = tipF.reviewer ∧ clean.base = tipF.base)
    (cleanCommit : clean.commit = activeA.head)
    (cleanValidCommit : ReviewAdvanceEvidence.validCommit clean.commit = true)
    (cleanPass : clean.success = true)
    (basisOK : ReviewAdvanceEvidence.nonblank basis = true)
    (cleanRoster : runMembers clean.taskIDs members excludedName = true)
    (cleanUnique : clean.taskIDs.Nodup) (cleanNonempty : clean.taskIDs ≠ [])
    (tipCopies : ReviewCopyProgress.Table) (tipNonempty : tipF.taskIDs ≠ [])
    (tipSettled : ∀ id ∈ tipF.taskIDs, completeCopy (ReviewRun.enc (tipCopies id)) = true)
    (cleanObs : String → ReviewCopyProgress.Observation)
    (cleanCopyReady : ∀ id ∈ clean.taskIDs, ReviewCopyProgress.Ready finalized (cleanObs id))
    (e : ReviewBatchClosure.Entry)
    (targetMatch : e.batch.target = activeA.head)
    (revMatch : e.batch.revision = activeA.revision)
    (entrySelectsAll : ∀ role ∈ e.batch.required, e.view.selected role = clean.id)
    (entryCleanRun : ∃ vr ∈ e.view.runs, vr.original.id = clean.id ∧ vr.original.successful = true ∧
      vr.assignment = some cleanAssign ∧ vr.ledger = ledger activeA.board cleanAssign.id ∧ vr.readable = true ∧
      runConclusionReady (ledger activeA.board cleanAssign.id) cleanAssign clean.commit true = true ∧
      runConclusionReady (ledger activeA.board cleanAssign.id) cleanAssign clean.commit false = true)
    (entryPriorLedgers : ∀ r ∈ activeA.runs,
      ∃ origID origCommit : String,
        recordOriginal (recordRoundOriginals origsF rounds) cleanAssign.id (clean.id, clean.commit) r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger activeA.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeA.board r.id) r origCommit false = true)
    (history : ReviewBatchSchedule.History sourceF.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs sourceF.excluded rs (Action.close e :: later))
    (count : p.count = rs.length + (Action.close e :: later).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: later).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: later), ReviewBatchSchedule.WithdrawalsSettled sourceF.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow (rebindMembers sourceF pendingF)
      (order rs (Action.close e :: later)) cycleF))
    (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget sourceF (order rs (Action.close e :: later)) = some o.target)
    (roster : (recoverRows execsF rowsF recs).map (fun (r : SourceRow) => r.version.id) = sourceF.peers.map Peer.id)
    (versions : ∀ r ∈ recoverRows execsF rowsF recs, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ recoverRows execsF rowsF recs, ∀ c, r.member = .inl c → sourceF.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ recoverRows execsF rowsF recs, ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow (rebindMembers sourceF pendingF)
        (order rs (Action.close e :: later)) cycleF) r d)
    (live : 0 < (rows0.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch (recoverExecs execsF recs).publishedDelivery pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      (recoverRows execsF rowsF recs).map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ∃ t, Path JointStep
        (.rework p rs later active0 origs0 copies0 chain0 source0 cycle0 execs0 rows0 pending0) t ∧
      outcomes t = some (rows0.map SourceRow.goal) := by
  let sourceR := rebindMembers sourceF pendingF
  have hExclR : sourceR.excluded = sourceF.excluded := by
    suffices ∀ l s, (rebindMembers s l).excluded = s.excluded from this pendingF sourceF
    intro l; induction l with | nil => intro _; rfl | cons _ tl ih => intro s; exact ih _
  have hPeersR : sourceR.peers = sourceF.peers := by
    suffices ∀ l s, (rebindMembers s l).peers = s.peers from this pendingF sourceF
    intro l; induction l with | nil => intro _; rfl | cons _ tl ih => intro s; exact ih _
  let activeR : ReviewAdvanceRounds.Batch :=
    if pendingF = [] then activeF else {activeF with planRevision := activeF.planRevision + 1}
  have pRebind : Path JointStep
      (.rework p rs later activeF origsF copiesF (tipF :: olderF) sourceF cycleF execsF rowsF pendingF)
      (.rework p rs later activeR origsF copiesF (tipF :: olderF) sourceR cycleF execsF rowsF []) := by
    by_cases hPend : pendingF = []
    · subst hPend; simpa [activeR, sourceR, rebindMembers] using Path.nil (r := JointStep) _
    · have sReb : JointStep
          (.rework p rs later activeF origsF copiesF (tipF :: olderF) sourceF cycleF execsF rowsF pendingF)
          (.rework p rs later {activeF with planRevision := activeF.planRevision + 1} origsF copiesF
            (tipF :: olderF) sourceR cycleF execsF rowsF []) :=
        .rebindDuringRework activeF.planRevision (expectedRebindMap pendingF) hPend (rebindPlanRoom hPend)
          (by simpa using plan_rebind_open_refusal p)
      simpa [activeR, hPend] using Path.cons sReb (.nil _)
  let execsR := recoverExecs execsF recs
  let rowsR := recoverRows execsF rowsF recs
  have pRecover : Path JointStep
      (.rework p rs later activeR origsF copiesF (tipF :: olderF) sourceR cycleF execsF rowsF [])
      (.rework p rs later activeR origsF copiesF (tipF :: olderF) sourceR cycleF execsR rowsR []) :=
    lift_reclaim_recoveries p rs later activeR origsF copiesF (tipF :: olderF) sourceR cycleF recs execsF rowsF recsValid
  let origsA := recordRoundOriginals origsF rounds
  have pRounds : Path JointStep
      (.rework p rs later activeR origsF copiesF (tipF :: olderF) sourceR cycleF execsR rowsR [])
      (.rework p rs later activeA origsA copiesF (tipF :: olderF) sourceR cycleF execsR rowsR []) :=
    lift_rework_rounds p rs later copiesF (tipF :: olderF) sourceR cycleF execsR rowsR [] members slot
      rounds origsF roundsValid roundSteps
  have pMid : Path JointStep
      (.rework p rs later active0 origs0 copies0 chain0 source0 cycle0 execs0 rows0 pending0)
      (.rework p rs later activeA origsA copiesF (tipF :: olderF) sourceR cycleF execsR rowsR []) :=
    prefixPath.append (pRebind.append (pRecover.append pRounds))
  have hGoals : rows0.map SourceRow.goal = rowsR.map SourceRow.goal := path_preserves_intent pMid
  obtain ⟨ranClean, chain2, table2, visits2, copies2OK⟩ :=
    ReviewConclusion.publish_successor clean tipF olderF chainFValid cleanNamed cleanFresh
      cleanLink tipCommitNonempty cleanBinding activeA.head members excludedName cleanCommit
      cleanPass cleanRoster cleanUnique cleanNonempty tipCopies tipNonempty tipSettled cleanObs cleanCopyReady
  let activeC := {activeA with runs := cleanAssign :: activeA.runs}
  let origsC := recordOriginal origsA cleanAssign.id (clean.id, clean.commit)
  let copiesC := saveCopies copiesF cleanAssign.id table2
  have sClean : JointStep
      (.rework p rs later activeA origsA copiesF (tipF :: olderF) sourceR cycleF execsR rowsR [])
      (.rework p rs later activeC origsC copiesC (clean :: tipF :: olderF) sourceR cycleF execsR rowsR []) :=
    .followupRun clean cleanAssign members excludedName _ true true cleanObs table2 cleanOrigOK ranClean visits2
  have tipOK := ReviewConclusion.tip_can_be_selected chain2 cleanPass basisOK cleanValidCommit
  have cleanAll : clean.taskIDs.all (fun id => completeCopy (ReviewRun.enc (table2 id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copies2OK).2
  have cleanSaved : ∀ id ∈ clean.taskIDs, completeCopy (ReviewRun.enc (copiesC cleanAssign.id id)) = true := by
    intro id hid; simpa [copiesC, saveCopies] using List.all_eq_true.mp cleanAll id hid
  obtain ⟨vrC, hVrCMem, hVrCId, hVrCSucc, hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, hVrCPrior⟩ := entryCleanRun
  have hCleanOrig : origsC cleanAssign.id = some (clean.id, clean.commit) := by simp [origsC, recordOriginal]
  have reqConcl : ∀ role ∈ e.batch.required,
      ∃ n ∈ clean :: tipF :: olderF, ∃ r ∈ activeC.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧
        candidate (clean :: tipF :: olderF) n.id n.role basis n.commit = true ∧
        n.commit = activeC.head ∧ origsC r.id = some (n.id, n.commit) ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger activeC.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeC.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copiesC r.id id)) = true) :=
    fun role hReq => ⟨clean, List.mem_cons_self .., cleanAssign, List.mem_cons_self ..,
      vrC, hVrCMem, entrySelectsAll role hReq, tipOK, cleanCommit, hCleanOrig,
      hVrCId, hVrCSucc, hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, cleanSaved⟩
  have allLedgers : ∀ r ∈ activeC.runs,
      ∃ origID origCommit : String, origsC r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger activeC.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeC.board r.id) r origCommit false = true := by
    intro r hr
    rcases List.mem_cons.mp hr with rfl | hrOld
    · exact ⟨clean.id, clean.commit, hCleanOrig, vrC, hVrCMem, hVrCId, hVrCAssign, hVrCLedger, hVrCRead, hVrCPrior⟩
    · exact entryPriorLedgers r hrOld
  have sFinish : JointStep
      (.rework p rs later activeC origsC copiesC (clean :: tipF :: olderF) sourceR cycleF execsR rowsR [])
      (.schedule p rs (Action.close e :: later) sourceR cycleF execsR.publishedDelivery rowsR) :=
    .finishRework e later basis targetMatch revMatch reqConcl allLedgers
  obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish sourceR cycleF execsR.publishedDelivery
    (hExclR ▸ history) (hExclR ▸ inputs) p count nonempty slots representable (hExclR ▸ debts) ready
    rowsR pages o header actor headerCommit (by simpa [effectiveTarget, hExclR] using target)
    (hPeersR ▸ roster) versions (by simpa [hExclR] using withdrawn) memberStanding
    (by simpa [hGoals] using live) publishedOK frozen ordered
  exact ⟨term, pMid.append (.cons sClean (.cons sFinish pSched)), by simpa [hGoals] using out⟩

/-- Instantiation of `any_rework_prefix_can_finish` on the exact HTTP trajectory
of `TestGroupDeliveryAfterTwoBatchesAndTwoReworkRounds` AT THE UNSETTLED
MID-RECLAIM CUT: starting from the pre-reclaim, pre-rework state (no `e`, no
`pages`, pre-reclaim `rows`, only `shared`), `prefixPath` stops right after
`advanceBatch` round 1 → `followupRun` `nextRun(prev=shared)` →
`reclaimDuringRework` (where `pending = [change]`, member 0 is in `working` and
does NOT satisfy `Standing`, and member 1 still owes its round-2 disposition).
`any_rework_prefix_can_finish` then executes `rebindDuringRework`,
`publishReclaimedDelivery`, `refreshReworkMemberRevision`, `advanceBatch`
round 2 (with `nextAssign` in `active.runs`), `followupRun` `clean(prev=nextRun)`,
`finishRework` constructing `Action.close e`, multi-batch schedule, `sealPlan`,
`prepareDelivery` constructing `pages` from updated `rows` and
`publishedDelivery`, and delivery preserving initial `rows.map SourceRow.goal`. -/
theorem http_two_round_rework_with_mid_reclaim_can_finish
    (members : List String) (slot : Nat)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (shared : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (shared :: olderNodes))
    (c1 c2 : Correction)
    (pub1 pub2 : List (ReviewReworkProgress.Run × ReviewConclusion.Node))
    (t1 t2 : ReviewBatchDispositions.Board)
    (revRoom1 : ReviewAdvanceEvidence.revisionWritable active.revision = true)
    (planRoom1 : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
    (aligned1 : active.planTarget = c1.change.previous)
    (pubMatch1 : pub1.map Prod.fst = c1.published)
    (pubValid1 : ∀ p ∈ pub1, p.2.id ≠ "" ∧ p.2.commit = c1.change.previous ∧
      ∀ prev, origs p.1.id = some prev → prev = (p.2.id, p.2.commit))
    (writes1 : CheckedActions c1.window (c1.published ++ active.runs) (observedBoard active.board c1) t1)
    (copyRoom1 : ∀ task ∈ c1.planCopies, ReviewAdvanceEvidence.revisionWritable (t1.revision task) = true)
    (advOK1 : ReviewBatchDispositions.advance active.plan slot (c1.request active members)
      ((c1.published ++ active.runs).all fun r => ReviewReworkProgress.dispositionsPresent (ledger t1 r.id) r) =
      some ({active.plan with touched := active.plan.touched.set slot true}.state))
    (nextRun : ReviewConclusion.Node) (nextAssign : ReviewReworkProgress.Run)
    (nextOrigOK : ∀ prev, recordOriginals origs pub1 nextAssign.id = some prev →
      prev = (nextRun.id, nextRun.commit))
    (excludedName : String → Bool)
    (nextNamed : nextRun.id ≠ "") (nextFresh : ∀ old ∈ shared :: olderNodes, old.id ≠ nextRun.id)
    (nextLink : nextRun.previous = shared.id ∧ nextRun.reviewed = shared.commit)
    (sharedCommit : shared.commit ≠ "")
    (nextBinding : nextRun.batch = shared.batch ∧ nextRun.role = shared.role ∧
      nextRun.reviewer = shared.reviewer ∧ nextRun.base = shared.base)
    (nextCommit : nextRun.commit = c1.change.target) (nextCommitNonempty : nextRun.commit ≠ "")
    (nextPass : nextRun.success = true)
    (nextRoster : runMembers nextRun.taskIDs members excludedName = true)
    (nextUnique : nextRun.taskIDs.Nodup) (nextNonempty : nextRun.taskIDs ≠ [])
    (sharedCopies : ReviewCopyProgress.Table) (sharedNonempty : shared.taskIDs ≠ [])
    (sharedSettled : ∀ id ∈ shared.taskIDs, completeCopy (ReviewRun.enc (sharedCopies id)) = true)
    (nextObs : String → ReviewCopyProgress.Observation)
    (nextCopyReady : ∀ id ∈ nextRun.taskIDs, ReviewCopyProgress.Ready finalized (nextObs id))
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow)
    (change : CycleChange) (delivCommit : String) (reviewCopy : State) (memberRow : SourceRow)
    (memberRowIn : memberRow ∈ rows) (memberRowID : memberRow.version.id = change.member)
    (uniqueMemberRow : ∀ r ∈ rows, r.version.id = change.member → r = memberRow)
    (nonemptyDelivCommit : delivCommit ≠ "")
    (can : change.authority.canReclaim = true)
    (listed : change.member ∈ source.memberIDs)
    (included : source.excluded change.member = false)
    (rebindPlanRoom : ReviewAdvanceEvidence.revisionWritable (nextBatch active c1 slot t1).planRevision = true)
    (revRoom2 : ReviewAdvanceEvidence.revisionWritable (nextBatch active c1 slot t1).revision = true)
    (planRoom2 : ReviewAdvanceEvidence.revisionWritable ((nextBatch active c1 slot t1).planRevision + 1) = true)
    (aligned2 : (nextBatch active c1 slot t1).planTarget = c2.change.previous)
    (pubMatch2 : pub2.map Prod.fst = c2.published)
    (pubValid2 : ∀ p ∈ pub2, p.2.id ≠ "" ∧ p.2.commit = c2.change.previous ∧
      ∀ prev, recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit) p.1.id = some prev →
        prev = (p.2.id, p.2.commit))
    (writes2 : CheckedActions c2.window (c2.published ++ (nextAssign :: (nextBatch active c1 slot t1).runs))
      (observedBoard (nextBatch active c1 slot t1).board c2) t2)
    (copyRoom2 : ∀ task ∈ c2.planCopies, ReviewAdvanceEvidence.revisionWritable (t2.revision task) = true)
    (advOK2 : ReviewBatchDispositions.advance (nextBatch active c1 slot t1).plan slot
      (c2.request {nextBatch active c1 slot t1 with
        runs := nextAssign :: (nextBatch active c1 slot t1).runs
        planRevision := (nextBatch active c1 slot t1).planRevision + 1} members)
      ((c2.published ++ (nextAssign :: (nextBatch active c1 slot t1).runs)).all fun r =>
        ReviewReworkProgress.dispositionsPresent (ledger t2 r.id) r) =
      some ({(nextBatch active c1 slot t1).plan with touched := (nextBatch active c1 slot t1).plan.touched.set slot true}.state))
    (clean : ReviewConclusion.Node) (cleanAssign : ReviewReworkProgress.Run)
    (cleanOrigOK : ∀ prev,
      recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2 cleanAssign.id = some prev →
        prev = (clean.id, clean.commit))
    (basis : String)
    (cleanNamed : clean.id ≠ "") (cleanFresh : ∀ old ∈ nextRun :: shared :: olderNodes, old.id ≠ clean.id)
    (cleanLink : clean.previous = nextRun.id ∧ clean.reviewed = nextRun.commit)
    (cleanBinding : clean.batch = nextRun.batch ∧ clean.role = nextRun.role ∧
      clean.reviewer = nextRun.reviewer ∧ clean.base = nextRun.base)
    (cleanCommit : clean.commit = c2.change.target)
    (cleanValidCommit : ReviewAdvanceEvidence.validCommit clean.commit = true)
    (cleanPass : clean.success = true)
    (basisOK : ReviewAdvanceEvidence.nonblank basis = true)
    (cleanRoster : runMembers clean.taskIDs members excludedName = true)
    (cleanUnique : clean.taskIDs.Nodup) (cleanNonempty : clean.taskIDs ≠ [])
    (cleanObs : String → ReviewCopyProgress.Observation)
    (cleanCopyReady : ∀ id ∈ clean.taskIDs, ReviewCopyProgress.Ready finalized (cleanObs id))
    (e : ReviewBatchClosure.Entry) (later : List Action)
    (entryTarget : e.batch.target = c2.change.target)
    (entryRev : e.batch.revision = active.revision + 2)
    (entrySelectsAll : ∀ role ∈ e.batch.required, e.view.selected role = clean.id)
    (entryCleanRun : ∃ vr ∈ e.view.runs, vr.original.id = clean.id ∧ vr.original.successful = true ∧
      vr.assignment = some cleanAssign ∧
      vr.ledger = ledger (nextBatch {nextBatch active c1 slot t1 with runs := nextAssign :: (nextBatch active c1 slot t1).runs, planRevision := (nextBatch active c1 slot t1).planRevision + 1} c2 slot t2).board cleanAssign.id ∧
      vr.readable = true ∧
      runConclusionReady (ledger (nextBatch {nextBatch active c1 slot t1 with runs := nextAssign :: (nextBatch active c1 slot t1).runs, planRevision := (nextBatch active c1 slot t1).planRevision + 1} c2 slot t2).board cleanAssign.id) cleanAssign clean.commit true = true ∧
      runConclusionReady (ledger (nextBatch {nextBatch active c1 slot t1 with runs := nextAssign :: (nextBatch active c1 slot t1).runs, planRevision := (nextBatch active c1 slot t1).planRevision + 1} c2 slot t2).board cleanAssign.id) cleanAssign clean.commit false = true)
    (entryPriorLedgers : ∀ r ∈ (nextBatch {nextBatch active c1 slot t1 with runs := nextAssign :: (nextBatch active c1 slot t1).runs, planRevision := (nextBatch active c1 slot t1).planRevision + 1} c2 slot t2).runs,
      ∃ origID origCommit : String,
        recordOriginal (recordOriginals (recordOriginal (recordOriginals origs pub1) nextAssign.id (nextRun.id, nextRun.commit)) pub2)
          cleanAssign.id (clean.id, clean.commit) r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger (nextBatch {nextBatch active c1 slot t1 with runs := nextAssign :: (nextBatch active c1 slot t1).runs, planRevision := (nextBatch active c1 slot t1).planRevision + 1} c2 slot t2).board r.id ∧
        vr.readable = true ∧
        runConclusionReady (ledger (nextBatch {nextBatch active c1 slot t1 with runs := nextAssign :: (nextBatch active c1 slot t1).runs, planRevision := (nextBatch active c1 slot t1).planRevision + 1} c2 slot t2).board r.id) r origCommit false = true)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs (Action.close e :: later))
    (p : Plan) (count : p.count = rs.length + (Action.close e :: later).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: later).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: later), ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow (rebindMembers source [change])
      (order rs (Action.close e :: later)) (updateCycle cycle change.member change.newCycle)))
    (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget source (order rs (Action.close e :: later)) = some o.target)
    (roster : (applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy)).map
      (fun r => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      o.revision r.version.id = r.version.revision ∧ o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow (rebindMembers source [change])
        (order rs (Action.close e :: later)) (updateCycle cycle change.member change.newCycle)) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch
      (updateOpt (updateOpt execs.publishedDelivery change.member none) change.member
        (some (reclaimedPubRecord change memberRow delivCommit))) pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      (applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
        change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy)).map
        fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ∃ t, Path JointStep
        (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  let b1 := nextBatch active c1 slot t1
  let origs1 := recordOriginals origs pub1
  have sAdv1 : JointStep
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []) :=
    .advanceBatch members slot c1 pub1 t1 revRoom1 planRoom1 aligned1 pubMatch1 pubValid1 writes1 copyRoom1 advOK1
  obtain ⟨ranNext, chain1, table1, visits1, copies1OK⟩ :=
    ReviewConclusion.publish_successor nextRun shared olderNodes chainValid nextNamed nextFresh
      nextLink sharedCommit nextBinding b1.head members excludedName nextCommit nextPass
      nextRoster nextUnique nextNonempty sharedCopies sharedNonempty sharedSettled nextObs nextCopyReady
  let b1' := {b1 with runs := nextAssign :: b1.runs}
  let origs1' := recordOriginal origs1 nextAssign.id (nextRun.id, nextRun.commit)
  let copies1 := saveCopies copies nextAssign.id table1
  have sNext : JointStep
      (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source cycle execs rows []) :=
    .followupRun nextRun nextAssign members excludedName _ true true nextObs table1 nextOrigOK ranNext visits1
  let nextCycle := updateCycle cycle change.member change.newCycle
  let reclExecs : ReworkExecState :=
    {execs with
      claimExec := updateCycle execs.claimExec change.member change.newExecutionID
      publishedDelivery := updateOpt execs.publishedDelivery change.member none}
  let reclaimedRows := advanceRowVersion rows change.member
  have sRecl : JointStep
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) :=
    .reclaimDuringRework change can listed included (by simp)
  -- Prefix stops RIGHT HERE at the unsettled mid-reclaim state (`pending = [change]`,
  -- member 0 in `working` violating `Standing`, member 1 still owing round-2 disposition).
  have prefixPath : Path JointStep
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) :=
    .cons sAdv1 (.cons sNext (.cons sRecl (.nil _)))
  let reclaimedRow : SourceRow :=
    {memberRow with
      version := {memberRow.version with revision := memberRow.version.revision + 1, generation := memberRow.version.generation + 1}
      member := memberRow.member.map id fun d => {d with lifecycle := [("column", enumV 2)], publication := [("rgen", natV 0)]}}
  let rec0 : ReclaimRecovery := ⟨change.member, delivCommit, reclaimedRow, reviewCopy⟩
  have hReclRowIn : reclaimedRow ∈ reclaimedRows := by
    apply List.mem_map.mpr
    exact ⟨memberRow, memberRowIn, by simp [reclaimedRow, memberRowID]⟩
  have hReclUniq : ∀ r ∈ reclaimedRows, r.version.id = change.member → r = reclaimedRow := by
    intro r hr hId
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [reclaimedRow, h0]
    · simp [h0] at hId
  have hRecsValid : RecoveriesValid (rebindMembers source [change]) reclExecs reclaimedRows [rec0] :=
    ⟨listed, included, hReclRowIn, memberRowID, hReclUniq, nonemptyDelivCommit, trivial⟩
  let b1Reb := {b1' with planRevision := b1'.planRevision + 1}
  let b2 := nextBatch b1Reb c2 slot t2
  have hRound2Steps : ReviewAdvanceRounds.Steps members slot
      (if ([change] : List CycleChange) = [] then b1' else {b1' with planRevision := b1'.planRevision + 1})
      ([(c2, pub2)].map Prod.fst) b2 := by
    simpa [b1Reb, b2] using ReviewAdvanceRounds.Steps.advanceRound (b := b1Reb) revRoom2 planRoom2 aligned2 writes2 copyRoom2 advOK2
      (ReviewAdvanceRounds.Steps.stop b2)
  have hRoundsValid : roundOriginalsValid origs1' [(c2, pub2)] := ⟨pubMatch2, pubValid2, trivial⟩
  have nextAll : nextRun.taskIDs.all (fun id => completeCopy (ReviewRun.enc (table1 id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copies1OK).2
  have nextSettled : ∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (table1 id)) = true :=
    fun id hid => List.all_eq_true.mp nextAll id hid
  have hRevEq : e.batch.revision = b2.revision := by
    rw [entryRev]; simp [b2, b1Reb, b1', b1, nextBatch]
  have hExecEq : reclExecs.claimExec change.member = change.newExecutionID := by simp [reclExecs, updateCycle]
  have hRecPubEq : (⟨rec0.memberID, reclExecs.claimExec rec0.memberID, rec0.reclaimedRow.version.generation,
      rec0.reclaimedRow.version.revision + 1, rec0.delivCommit⟩ : PublishedDeliveryRecord) =
      reclaimedPubRecord change memberRow delivCommit := by
    simp [rec0, reclaimedRow, reclaimedPubRecord, hExecEq]
  have hRecRowsEq : recoverRows reclExecs reclaimedRows [rec0] =
      applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
        change.member (memberRow.version.revision + 3)
        (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy) := by
    simp [recoverRows, applyRecoveryRows, hRecPubEq, reclaimedRows, rec0, reclaimedRow, reclaimedPubRecord]
  have hRecPubDelivEq : (recoverExecs reclExecs [rec0]).publishedDelivery =
      updateOpt (updateOpt execs.publishedDelivery change.member none) change.member
        (some (reclaimedPubRecord change memberRow delivCommit)) := by
    simp [recoverExecs, applyRecoveryExecs, hRecPubEq, reclExecs, rec0]
  exact any_rework_prefix_can_finish p rs later active b1' origs origs1' copies copies1
    (shared :: olderNodes) nextRun (shared :: olderNodes) chain1 source source cycle nextCycle
    execs reclExecs rows reclaimedRows [] [change] prefixPath (fun _ => rebindPlanRoom)
    [rec0] hRecsValid members slot [(c2, pub2)] b2 hRoundsValid hRound2Steps
    clean cleanAssign cleanOrigOK excludedName basis cleanNamed cleanFresh cleanLink nextCommitNonempty
    cleanBinding cleanCommit cleanValidCommit cleanPass basisOK cleanRoster cleanUnique cleanNonempty
    table1 nextNonempty nextSettled cleanObs cleanCopyReady e entryTarget hRevEq entrySelectsAll
    entryCleanRun entryPriorLedgers history inputs count nonempty slots representable debts ready
    pages o header actor headerCommit target (by simpa [hRecRowsEq] using roster)
    (by simpa [hRecRowsEq] using versions) (by simpa [hRecRowsEq] using withdrawn)
    (by simpa [hRecRowsEq] using memberStanding) live (by simpa [hRecPubDelivEq] using publishedOK)
    (by simpa [hRecRowsEq] using frozen) ordered

def audited := [
  ``stale_member_cannot_reserve,
  ``stale_member_cannot_claim_paged_upload,
  ``pre_reclaim_rows_cannot_reserve,
  ``wrong_target_cannot_reserve,
  ``pending_withdrawal_cannot_reserve,
  ``old_conclusion_cannot_finish_rework,
  ``unclosed_or_unsealed_cannot_reserve,
  ``revision_ceiling_refuses_disposition,
  ``revision_ceiling_refuses_advance,
  ``batch_slot_ceiling_refuses_reserve,
  ``mismatched_roster_cannot_claim_paged_upload,
  ``stale_coordinator_cannot_claim_paged_upload,
  ``tampered_page_delivery_commit_cannot_claim_paged_upload,
  ``wrong_published_delivery_commit_cannot_reserve,
  ``empty_roster_cannot_reserve,
  ``wrong_published_delivery_commit_cannot_start_upload,
  ``stale_delivery_roster_refused_then_fresh_succeeds,
  ``wrong_published_delivery_commit_cannot_claim_upload,
  ``wrong_predecessor_followup_refused,
  ``any_rework_prefix_can_finish,
  ``http_two_round_rework_with_mid_reclaim_can_finish,
  ``changed_commit_cannot_claim_paged_upload,
  ``changed_expected_target_cannot_claim_paged_upload,
  ``changed_edges_cannot_claim_paged_upload
]

end KanderFormal.Proofs.JointReviewRefusals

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

/-- State-driven inductive rework continuation: consumes any finite sequence of
authorized rework `JointStep` transitions in ANY order — including direct
`refresh` on an already-published `PublishedDeliveryRecord` (advancing `R` to
`R + 1` without re-publishing) and intermediate `followup` runs between
`advance` rounds — until `pending = []` at a `.rework` state ready for
`finishRework`. -/
inductive ReworkSuffix : JointState → JointState → Prop
  | done :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows [])
        (.rework plan completed later active origs copies chain source cycle execs rows [])
  | rebind
      (sStep : JointStep
        (.rework plan completed later active origs copies chain source cycle execs rows pending)
        (.rework plan completed later {active with planRevision := active.planRevision + 1}
          origs copies chain (rebindMembers source pending) cycle execs rows []))
      (rest : ReworkSuffix
        (.rework plan completed later {active with planRevision := active.planRevision + 1}
          origs copies chain (rebindMembers source pending) cycle execs rows []) target) :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows pending) target
  | reclaim
      (sStep : JointStep
        (.rework plan completed later active origs copies chain source cycle execs rows pending)
        (.rework plan completed later active origs copies chain source
          (updateCycle cycle change.member change.newCycle)
          {execs with
            claimExec := updateCycle execs.claimExec change.member change.newExecutionID
            publishedDelivery := updateOpt execs.publishedDelivery change.member none}
          (advanceRowVersion rows change.member) (pending ++ [change])))
      (rest : ReworkSuffix
        (.rework plan completed later active origs copies chain source
          (updateCycle cycle change.member change.newCycle)
          {execs with
            claimExec := updateCycle execs.claimExec change.member change.newExecutionID
            publishedDelivery := updateOpt execs.publishedDelivery change.member none}
          (advanceRowVersion rows change.member) (pending ++ [change])) target) :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows pending) target
  | publish (memberID : Nat)
      (sStep : JointStep
        (.rework plan completed later active origs copies chain source cycle execs rows pending)
        (.rework plan completed later active origs copies chain source cycle
          {execs with publishedDelivery := updateOpt execs.publishedDelivery memberID (some pubRec)}
          (bumpRowRevision rows memberID) pending))
      (rest : ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle
          {execs with publishedDelivery := updateOpt execs.publishedDelivery memberID (some pubRec)}
          (bumpRowRevision rows memberID) pending) target) :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows pending) target
  | refresh (memberID : Nat)
      (sStep : JointStep
        (.rework plan completed later active origs copies chain source cycle execs rows pending)
        (.rework plan completed later active origs copies chain source cycle
          {execs with
            deliveredExec := updateCycle execs.deliveredExec memberID rec.executionID
            deliveredGen := updateNat execs.deliveredGen memberID rec.generation}
          (applyReclaimedDelivery rows memberID (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pending))
      (rest : ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle
          {execs with
            deliveredExec := updateCycle execs.deliveredExec memberID rec.executionID
            deliveredGen := updateNat execs.deliveredGen memberID rec.generation}
          (applyReclaimedDelivery rows memberID (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pending) target) :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows pending) target
  | advance
      (sStep : JointStep
        (.rework plan completed later active origs copies chain source cycle execs rows pending)
        (.rework plan completed later nextAct (recordOriginals origs pubOrigs) copies chain source cycle execs rows pending))
      (rest : ReworkSuffix
        (.rework plan completed later nextAct (recordOriginals origs pubOrigs) copies chain source cycle execs rows pending) target) :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows pending) target
  | followup
      (sStep : JointStep
        (.rework plan completed later active origs copies chain source cycle execs rows pending)
        (.rework plan completed later {active with runs := runAssign :: active.runs}
          (recordOriginal origs runAssign.id (n.id, n.commit))
          (saveCopies copies runAssign.id nextTable)
          (n :: chain) source cycle execs rows pending))
      (rest : ReworkSuffix
        (.rework plan completed later {active with runs := runAssign :: active.runs}
          (recordOriginal origs runAssign.id (n.id, n.commit))
          (saveCopies copies runAssign.id nextTable)
          (n :: chain) source cycle execs rows pending) target) :
      ReworkSuffix
        (.rework plan completed later active origs copies chain source cycle execs rows pending) target

theorem ReworkSuffix.toPath : ReworkSuffix s t → Path JointStep s t
  | .done => .nil _
  | .rebind e r | .reclaim e r | .publish _ e r | .refresh _ e r | .advance e r | .followup e r =>
    .cons e r.toPath

/-- General state-driven continuation from ANY `.rework` state (at any cut of
any finite prefix): executes the state-driven `ReworkSuffix` (consuming valid
rebind, reclaim, publish, direct refresh on an existing `PublishedDeliveryRecord`,
advance, and intermediate/final follow-up review steps in any order), then
constructs `Action.close e` at `finishRework`, closes remaining batches, seals,
constructs `pages` at `prepareDelivery` from the reached `rowsF` and
`execsF.publishedDelivery`, and completes direct or paged delivery preserving
`goals sMid`. -/
theorem rework_suffix_can_finish
    (sMid : JointState)
    (p : Plan) (rs : List Slot) (later : List Action)
    (activeF : ReviewAdvanceRounds.Batch)
    (origsF : Nat → Option (String × String))
    (copiesF : Copies) (chainF : List ReviewConclusion.Node)
    (sourceF : SealWindow) (cycleF : Nat → String)
    (execsF : ReworkExecState) (rowsF : List SourceRow)
    (suffix : ReworkSuffix sMid
      (.rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF []))
    (e : ReviewBatchClosure.Entry) (basis : String)
    (targetMatch : e.batch.target = activeF.head)
    (revMatch : e.batch.revision = activeF.revision)
    (requiredConclusions : ∀ role ∈ e.batch.required,
      ∃ n ∈ chainF, ∃ r ∈ activeF.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧
        candidate chainF n.id n.role basis n.commit = true ∧
        n.commit = activeF.head ∧ origsF r.id = some (n.id, n.commit) ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger activeF.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeF.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copiesF r.id id)) = true))
    (ledgersBound : ∀ r ∈ activeF.runs,
      ∃ origID origCommit : String, origsF r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger activeF.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeF.board r.id) r origCommit false = true)
    (history : ReviewBatchSchedule.History sourceF.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs sourceF.excluded rs (Action.close e :: later))
    (count : p.count = rs.length + (Action.close e :: later).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: later).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: later), ReviewBatchSchedule.WithdrawalsSettled sourceF.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow sourceF (order rs (Action.close e :: later)) cycleF))
    (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget sourceF (order rs (Action.close e :: later)) = some o.target)
    (roster : rowsF.map (fun (r : SourceRow) => r.version.id) = sourceF.peers.map Peer.id)
    (versions : ∀ r ∈ rowsF, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rowsF, ∀ c, r.member = .inl c → sourceF.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ rowsF, ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow sourceF (order rs (Action.close e :: later)) cycleF) r d)
    (live : 0 < (goals sMid).count .deliver)
    (publishedOK : publishedPagesMatch execsF.publishedDelivery pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rowsF.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ∃ t, Path JointStep sMid t ∧ outcomes t = some (goals sMid) := by
  have pSuff := suffix.toPath
  have hGoals : goals sMid = rowsF.map SourceRow.goal := path_preserves_intent pSuff
  have sFinish : JointStep
      (.rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF [])
      (.schedule p rs (Action.close e :: later) sourceF cycleF execsF.publishedDelivery rowsF) :=
    .finishRework e later basis targetMatch revMatch requiredConclusions ledgersBound
  obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish sourceF cycleF execsF.publishedDelivery
    history inputs p count nonempty slots representable debts ready rowsF pages o header actor headerCommit
    target roster versions withdrawn memberStanding (by simpa [hGoals] using live) publishedOK frozen ordered
  exact ⟨term, pSuff.append (.cons sFinish pSched), by simpa [hGoals] using out⟩

/-- Multi-cut instantiation of `rework_suffix_can_finish` on the single real
two-round HTTP trajectory of `TestGroupDeliveryAfterTwoBatchesAndTwoReworkRounds`:
proves in one theorem that `rework_suffix_can_finish` completes delivery
preserving `rows.map SourceRow.goal` (and using the exact post-refresh `R + 3`
roster without re-publishing) from ALL FOUR key cuts of the trajectory:
1. `s0`: initial pre-reclaim, pre-rework state (no `e`, no `pages`, only `shared`),
2. `s1`: after round-1 `advanceBatch`, BEFORE intermediate `nextRun` is published,
3. `s3`: right after `reclaimDuringRework` (`pending = [change]`, member 0 in
   `working`, peer still owing round-2 disposition),
4. `s5`: right after `publishReclaimedDelivery` (member 0 already has its
   `PublishedDeliveryRecord` at `R + 2`, still in `working` before `Move(review)`,
   peer still owing round-2 disposition — directly refreshing to `R + 3`). -/
theorem http_two_round_rework_all_cuts_can_finish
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
    let b1 := nextBatch active c1 slot t1
    let origs1 := recordOriginals origs pub1
    let b1' := {b1 with runs := nextAssign :: b1.runs}
    let origs1' := recordOriginal origs1 nextAssign.id (nextRun.id, nextRun.commit)
    let nextCycle := updateCycle cycle change.member change.newCycle
    let reclExecs : ReworkExecState :=
      {execs with
        claimExec := updateCycle execs.claimExec change.member change.newExecutionID
        publishedDelivery := updateOpt execs.publishedDelivery change.member none}
    let pubExecs : ReworkExecState :=
      {reclExecs with
        publishedDelivery := updateOpt reclExecs.publishedDelivery change.member (some (reclaimedPubRecord change memberRow delivCommit))}
    let reclaimedRows := advanceRowVersion rows change.member
    let pubRows := bumpRowRevision reclaimedRows change.member
    let b1Reb := {b1' with planRevision := b1'.planRevision + 1}
    let nextSource := rebindMembers source [change]
    (∃ t, Path JointStep
        (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal)) ∧
    (∃ t, Path JointStep
        (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal)) ∧
    (∃ copies1,
      (∃ t, Path JointStep
          (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) t ∧
        outcomes t = some (rows.map SourceRow.goal)) ∧
      (∃ t, Path JointStep
          (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle pubExecs pubRows []) t ∧
        outcomes t = some (rows.map SourceRow.goal))) := by
  intro b1 origs1 b1' origs1' nextCycle reclExecs pubExecs reclaimedRows pubRows b1Reb nextSource
  have sAdv1 : JointStep
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []) :=
    .advanceBatch members slot c1 pub1 t1 revRoom1 planRoom1 aligned1 pubMatch1 pubValid1 writes1 copyRoom1 advOK1
  obtain ⟨ranNext, chain1, table1, visits1, copies1OK⟩ :=
    ReviewConclusion.publish_successor nextRun shared olderNodes chainValid nextNamed nextFresh
      nextLink sharedCommit nextBinding b1.head members excludedName nextCommit nextPass
      nextRoster nextUnique nextNonempty sharedCopies sharedNonempty sharedSettled nextObs nextCopyReady
  let copies1 := saveCopies copies nextAssign.id table1
  have sNext : JointStep
      (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source cycle execs rows []) :=
    .followupRun nextRun nextAssign members excludedName _ true true nextObs table1 nextOrigOK ranNext visits1
  let letRec : PublishedDeliveryRecord := reclaimedPubRecord change memberRow delivCommit
  let finalExecs : ReworkExecState :=
    {pubExecs with
      deliveredExec := updateCycle pubExecs.deliveredExec change.member letRec.executionID
      deliveredGen := updateNat pubExecs.deliveredGen change.member letRec.generation}
  let finalRows := applyReclaimedDelivery pubRows change.member (memberRow.version.revision + 3) (snapshotFromRecord letRec reviewCopy)
  have sRecl : JointStep
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) :=
    .reclaimDuringRework change can listed included (by simp)
  have sReb : JointStep
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change])
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle reclExecs reclaimedRows []) :=
    .rebindDuringRework b1'.planRevision (expectedRebindMap [change]) (by simp) rebindPlanRoom
      (by simpa using plan_rebind_open_refusal p)
  have sameExcl : nextSource.excluded = source.excluded := rfl
  have samePeers : nextSource.peers = source.peers := rfl
  let reclaimedRow : SourceRow :=
    {memberRow with
      version := {memberRow.version with revision := memberRow.version.revision + 1, generation := memberRow.version.generation + 1}
      member := memberRow.member.map id fun d => {d with lifecycle := [("column", enumV 2)], publication := [("rgen", natV 0)]}}
  have hReclRowIn : reclaimedRow ∈ reclaimedRows := by
    apply List.mem_map.mpr
    exact ⟨memberRow, memberRowIn, by simp [reclaimedRow, memberRowID]⟩
  have sPub : JointStep
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle reclExecs reclaimedRows [])
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle pubExecs pubRows []) := by
    have hExecEq : reclExecs.claimExec change.member = change.newExecutionID := by simp [reclExecs, updateCycle]
    have hRecEq : (⟨change.member, reclExecs.claimExec change.member, reclaimedRow.version.generation,
        reclaimedRow.version.revision + 1, delivCommit⟩ : PublishedDeliveryRecord) = letRec := by
      simp [letRec, reclaimedPubRecord, reclaimedRow, hExecEq]
    have step := JointStep.publishReclaimedDelivery (plan := p) (completed := rs)
      (later := later) (active := b1Reb) (origs := origs1')
      (copies := copies1) (chain := nextRun :: shared :: olderNodes) (source := nextSource)
      (cycle := nextCycle) (execs := reclExecs) (rows := reclaimedRows) (pending := [])
      change.member delivCommit reclaimedRow listed (by simpa [sameExcl] using included)
      hReclRowIn memberRowID nonemptyDelivCommit
    simpa [pubExecs, pubRows, hRecEq] using step
  have hPubMatchesGen : ∀ r ∈ pubRows, r.version.id = change.member → letRec.generation = r.version.generation := by
    intro r hr hId
    obtain ⟨r1, hr1, rfl⟩ := List.mem_map.mp hr
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr1
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [letRec, reclaimedPubRecord, h0]
    · simp [h0] at hId
  have hPubMatchesRev : ∀ r ∈ pubRows, r.version.id = change.member → r.version.revision = letRec.publishedRevision := by
    intro r hr hId
    obtain ⟨r1, hr1, rfl⟩ := List.mem_map.mp hr
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr1
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [letRec, reclaimedPubRecord, h0]
    · simp [h0] at hId
  have sRefr : JointStep
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle pubExecs pubRows [])
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .refreshReworkMemberRevision change.member letRec reviewCopy listed
      (by simpa [sameExcl] using included) (by simp [pubExecs, updateOpt, letRec]) rfl
      (by simp [pubExecs, reclExecs, updateCycle, letRec, reclaimedPubRecord]) hPubMatchesGen hPubMatchesRev
  let b2 := nextBatch b1Reb c2 slot t2
  let origs2 := recordOriginals origs1' pub2
  have sAdv2 : JointStep
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows [])
      (.rework p rs later b2 origs2 copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .advanceBatch members slot c2 pub2 t2 revRoom2 planRoom2 aligned2 pubMatch2 pubValid2 writes2 copyRoom2 advOK2
  have nextAll : nextRun.taskIDs.all (fun id => completeCopy (ReviewRun.enc (table1 id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copies1OK).2
  have nextSettled : ∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (table1 id)) = true :=
    fun id hid => List.all_eq_true.mp nextAll id hid
  obtain ⟨ranClean, chain2, table2, visits2, copies2OK⟩ :=
    ReviewConclusion.publish_successor clean nextRun (shared :: olderNodes) chain1 cleanNamed cleanFresh
      cleanLink nextCommitNonempty cleanBinding b2.head members excludedName cleanCommit cleanPass
      cleanRoster cleanUnique cleanNonempty table1 nextNonempty nextSettled cleanObs cleanCopyReady
  let b2' := {b2 with runs := cleanAssign :: b2.runs}
  let origs2' := recordOriginal origs2 cleanAssign.id (clean.id, clean.commit)
  let copies2 := saveCopies copies1 cleanAssign.id table2
  have sClean : JointStep
      (.rework p rs later b2 origs2 copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows [])
      (.rework p rs later b2' origs2' copies2 (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .followupRun clean cleanAssign members excludedName _ true true cleanObs table2 cleanOrigOK ranClean visits2
  have tipOK := ReviewConclusion.tip_can_be_selected chain2 cleanPass basisOK cleanValidCommit
  have cleanAll : clean.taskIDs.all (fun id => completeCopy (ReviewRun.enc (table2 id))) = true :=
    (Bool.and_eq_true _ _ |>.mp copies2OK).2
  have cleanSaved : ∀ id ∈ clean.taskIDs, completeCopy (ReviewRun.enc (copies2 cleanAssign.id id)) = true := by
    intro id hid; simpa [copies2, saveCopies] using List.all_eq_true.mp cleanAll id hid
  obtain ⟨vrC, hVrCMem, hVrCId, hVrCSucc, hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, hVrCPrior⟩ := entryCleanRun
  have hCleanOrig : origs2' cleanAssign.id = some (clean.id, clean.commit) := by simp [origs2', recordOriginal]
  have reqConcl : ∀ role ∈ e.batch.required,
      ∃ n ∈ clean :: nextRun :: shared :: olderNodes, ∃ r ∈ b2'.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧
        candidate (clean :: nextRun :: shared :: olderNodes) n.id n.role basis n.commit = true ∧
        n.commit = b2'.head ∧ origs2' r.id = some (n.id, n.commit) ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger b2'.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger b2'.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copies2 r.id id)) = true) :=
    fun role hReq => ⟨clean, List.mem_cons_self .., cleanAssign, List.mem_cons_self ..,
      vrC, hVrCMem, entrySelectsAll role hReq, tipOK, cleanCommit, hCleanOrig,
      hVrCId, hVrCSucc, hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, cleanSaved⟩
  have allLedgers : ∀ r ∈ b2'.runs,
      ∃ origID origCommit : String, origs2' r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger b2'.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger b2'.board r.id) r origCommit false = true := by
    intro r hr
    rcases List.mem_cons.mp hr with rfl | hrOld
    · exact ⟨clean.id, clean.commit, hCleanOrig, vrC, hVrCMem, hVrCId, hVrCAssign, hVrCLedger, hVrCRead, hVrCPrior⟩
    · exact entryPriorLedgers r hrOld
  have hRevEq : e.batch.revision = b2'.revision := by
    rw [entryRev]; simp [b2', b2, b1Reb, b1', b1, nextBatch]
  have suff5 : ReworkSuffix
      (.rework p rs later b1Reb origs1' copies1 (nextRun :: shared :: olderNodes) nextSource nextCycle pubExecs pubRows [])
      (.rework p rs later b2' origs2' copies2 (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .refresh change.member sRefr (.advance sAdv2 (.followup sClean .done))
  have suff3 : ReworkSuffix
      (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change])
      (.rework p rs later b2' origs2' copies2 (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .rebind sReb (.publish change.member sPub suff5)
  have suff1 : ReworkSuffix
      (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b2' origs2' copies2 (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .followup sNext (.reclaim sRecl suff3)
  have suff0 : ReworkSuffix
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows [])
      (.rework p rs later b2' origs2' copies2 (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) :=
    .advance sAdv1 suff1
  have hReclGoals : reclaimedRows.map SourceRow.goal = rows.map SourceRow.goal := advanceRowVersion_goals rows change.member
  have hPubGoals : pubRows.map SourceRow.goal = rows.map SourceRow.goal :=
    (bumpRowRevision_goals reclaimedRows change.member).trans hReclGoals
  have finishFrom : ∀ (sMid : JointState),
      ReworkSuffix sMid (.rework p rs later b2' origs2' copies2 (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows []) →
      goals sMid = rows.map SourceRow.goal →
      ∃ t, Path JointStep sMid t ∧ outcomes t = some (rows.map SourceRow.goal) := by
    intro sMid suff hG
    have hRes := rework_suffix_can_finish sMid p rs later b2' origs2' copies2
      (clean :: nextRun :: shared :: olderNodes) nextSource nextCycle finalExecs finalRows suff
      e basis entryTarget hRevEq reqConcl allLedgers (sameExcl ▸ history) (sameExcl ▸ inputs)
      count nonempty slots representable (sameExcl ▸ debts) ready pages o header actor headerCommit
      (by simpa [effectiveTarget, sameExcl] using target) (samePeers ▸ roster) versions
      (by simpa [sameExcl] using withdrawn) memberStanding (by simpa [hG] using live)
      publishedOK frozen ordered
    simpa [hG] using hRes
  exact ⟨finishFrom _ suff0 rfl, finishFrom _ suff1 rfl,
    copies1, finishFrom _ suff3 hReclGoals, finishFrom _ suff5 hPubGoals⟩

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
  ``rework_suffix_can_finish,
  ``http_two_round_rework_all_cuts_can_finish,
  ``changed_commit_cannot_claim_paged_upload,
  ``changed_expected_target_cannot_claim_paged_upload,
  ``changed_edges_cannot_claim_paged_upload
]

end KanderFormal.Proofs.JointReviewRefusals

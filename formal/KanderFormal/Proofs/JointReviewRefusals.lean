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

/-- Pure data-only external rework operation inputs (no pre-proved `JointStep`
or `ReworkSuffix` values): a state-driven sequence of these operations can be
executed in ANY order by `build_rework_suffix` and `rework_ops_can_finish`. -/
inductive ReworkOp where
  | rebind (expectedPlanRev : Nat) (proposed : List (Nat × String))
  | reclaim (change : CycleChange)
  | publish (memberID : Nat) (delivCommit : String) (srcRow : SourceRow)
  | refresh (memberID : Nat) (rec : PublishedDeliveryRecord) (reviewCopy : State)
  | advance (members : List String) (slot : Nat) (c : Correction)
      (pubOrigs : List (ReviewReworkProgress.Run × ReviewConclusion.Node))
      (t : ReviewBatchDispositions.Board)
  | followup (n : ReviewConclusion.Node) (runAssign : ReviewReworkProgress.Run)
      (parentRunID : Nat) (members : List String) (excluded : String → Bool)
      (obs : String → ReviewCopyProgress.Observation)

/-- Independent external admissibility facts for executing a `List ReworkOp`
from a `.rework` state: contains NO `JointStep`, `Path`, or `ReworkSuffix`
proofs; every guard evaluation and `JointStep` construction happens inside
`build_rework_suffix`. -/
inductive OpsAdmissible (post : JointState → Prop) : List ReworkOp → JointState → Prop
  | stop :
      post (.rework p rs later active origs copies chain source cycle execs rows []) →
      OpsAdmissible post [] (.rework p rs later active origs copies chain source cycle execs rows [])
  | rebind
      (nonempty : pending ≠ [])
      (casEq : expectedPlanRev = active.planRevision)
      (mapEq : proposed = expectedRebindMap pending)
      (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (tail : OpsAdmissible post rest
        (.rework p rs later {active with planRevision := active.planRevision + 1}
          origs copies chain (rebindMembers source pending) cycle execs rows [])) :
      OpsAdmissible post (.rebind expectedPlanRev proposed :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | reclaim
      (can : change.authority.canReclaim = true)
      (listed : change.member ∈ source.memberIDs)
      (included : source.excluded change.member = false)
      (fresh : change.member ∉ pending.map CycleChange.member)
      (tail : OpsAdmissible post rest
        (.rework p rs later active origs copies chain source
          (updateCycle cycle change.member change.newCycle)
          {execs with
            claimExec := updateCycle execs.claimExec change.member change.newExecutionID
            publishedDelivery := updateOpt execs.publishedDelivery change.member none}
          (advanceRowVersion rows change.member) (pending ++ [change]))) :
      OpsAdmissible post (.reclaim change :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | publish
      (listed : memberID ∈ source.memberIDs)
      (included : source.excluded memberID = false)
      (inRows : srcRow ∈ rows) (sameID : srcRow.version.id = memberID)
      (nonemptyCommit : delivCommit ≠ "")
      (tail : OpsAdmissible post rest
        (.rework p rs later active origs copies chain source cycle
          {execs with
            publishedDelivery := updateOpt execs.publishedDelivery memberID
              (some ⟨memberID, execs.claimExec memberID, srcRow.version.generation, srcRow.version.revision + 1, delivCommit⟩)}
          (bumpRowRevision rows memberID) pending)) :
      OpsAdmissible post (.publish memberID delivCommit srcRow :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | refresh
      (listed : memberID ∈ source.memberIDs)
      (included : source.excluded memberID = false)
      (hasPub : execs.publishedDelivery memberID = some rec)
      (sameMember : rec.memberID = memberID)
      (matchesExec : rec.executionID = execs.claimExec memberID)
      (matchesGen : ∀ r ∈ rows, r.version.id = memberID → rec.generation = r.version.generation)
      (matchesRev : ∀ r ∈ rows, r.version.id = memberID → r.version.revision = rec.publishedRevision)
      (tail : OpsAdmissible post rest
        (.rework p rs later active origs copies chain source cycle
          {execs with
            deliveredExec := updateCycle execs.deliveredExec memberID rec.executionID
            deliveredGen := updateNat execs.deliveredGen memberID rec.generation}
          (applyReclaimedDelivery rows memberID (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pending)) :
      OpsAdmissible post (.refresh memberID rec reviewCopy :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | advance
      (revRoom : ReviewAdvanceEvidence.revisionWritable active.revision = true)
      (planRoom : ReviewAdvanceEvidence.revisionWritable active.planRevision = true)
      (aligned : active.planTarget = c.change.previous)
      (pubMatch : pubOrigs.map Prod.fst = c.published)
      (pubValid : ∀ pr ∈ pubOrigs, pr.2.id ≠ "" ∧ pr.2.commit = c.change.previous ∧
        ∀ prev, origs pr.1.id = some prev → prev = (pr.2.id, pr.2.commit))
      (writes : CheckedActions c.window (c.published ++ active.runs) (observedBoard active.board c) t)
      (copyRoom : ∀ task ∈ c.planCopies, ReviewAdvanceEvidence.revisionWritable (t.revision task) = true)
      (ok : ReviewBatchDispositions.advance active.plan slot (c.request active members)
        ((c.published ++ active.runs).all fun r => ReviewReworkProgress.dispositionsPresent (ledger t r.id) r) =
        some ({active.plan with touched := active.plan.touched.set slot true}.state))
      (tail : OpsAdmissible post rest
        (.rework p rs later (nextBatch active c slot t) (recordOriginals origs pubOrigs)
          copies chain source cycle execs rows pending)) :
      OpsAdmissible post (.advance members slot c pubOrigs t :: rest)
        (.rework p rs later active origs copies chain source cycle execs rows pending)
  | followup
      (headNode : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
      (chainValid : ReviewConclusion.Chain (headNode :: olderNodes))
      (consistent : ∀ prev, origs runAssign.id = some prev → prev = (n.id, n.commit))
      (named : n.id ≠ "") (fresh : ∀ old ∈ headNode :: olderNodes, old.id ≠ n.id)
      (link : n.previous = headNode.id ∧ n.reviewed = headNode.commit)
      (prevCommit : headNode.commit ≠ "")
      (binding : n.batch = headNode.batch ∧ n.role = headNode.role ∧
        n.reviewer = headNode.reviewer ∧ n.base = headNode.base)
      (commitEq : n.commit = active.head) (pass : n.success = true)
      (rosterOK : runMembers n.taskIDs members excluded = true)
      (uniqueTasks : n.taskIDs.Nodup) (nonemptyTasks : n.taskIDs ≠ [])
      (oldNonempty : headNode.taskIDs ≠ [])
      (parentSettled : ∀ id ∈ headNode.taskIDs, completeCopy (ReviewRun.enc (copies parentRunID id)) = true)
      (copyReady : ∀ id ∈ n.taskIDs, ReviewCopyProgress.Ready finalized (obs id))
      (tail : ∀ nextTable, ReviewConclusion.Chain (n :: headNode :: olderNodes) →
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
        OpsAdmissible post rest
          (.rework p rs later {active with runs := runAssign :: active.runs}
            (recordOriginal origs runAssign.id (n.id, n.commit))
            (saveCopies copies runAssign.id nextTable)
            (n :: headNode :: olderNodes) source cycle execs rows pending)) :
      OpsAdmissible post (.followup n runAssign parentRunID members excluded obs :: rest)
        (.rework p rs later active origs copies (headNode :: olderNodes) source cycle execs rows pending)

/-- General state-driven suffix builder: given ONLY pure `List ReworkOp` data
and independent external facts `OpsAdmissible`, evaluates the production guards
(`planRebind`, `ReviewConclusion.publish_successor`, `JointStep.*`) at each
step and PRODUCES a valid `Path JointStep` reaching a `.rework ... []` state
satisfying `post`. -/
theorem build_rework_suffix {post : JointState → Prop} {ops : List ReworkOp} {s0 : JointState}
    (hAdm : OpsAdmissible post ops s0) :
    ∃ sF, Path JointStep s0 sF ∧ post sF := by
  induction hAdm with
  | stop hPost => exact ⟨_, .nil _, hPost⟩
  | @rebind pending expectedPlanRev proposed rest p _ _ _ _ _ _ _ _ _ _ nonempty casEq mapEq planRoom _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.rebindDuringRework expectedPlanRev proposed nonempty planRoom
      (by subst casEq mapEq; simpa using plan_rebind_open_refusal p)) tailPath, hPost⟩
  | reclaim can listed included fresh _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.reclaimDuringRework _ can listed included fresh) tailPath, hPost⟩
  | publish listed included inRows sameID nonemptyCommit _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.publishReclaimedDelivery _ _ _ listed included inRows sameID nonemptyCommit) tailPath, hPost⟩
  | refresh listed included hasPub sameMember matchesExec matchesGen matchesRev _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.refreshReworkMemberRevision _ _ _ listed included hasPub sameMember matchesExec matchesGen matchesRev) tailPath, hPost⟩
  | advance revRoom planRoom aligned pubMatch pubValid writes copyRoom ok _ ih =>
    obtain ⟨sF, tailPath, hPost⟩ := ih
    exact ⟨sF, .cons (.advanceBatch _ _ _ _ _ revRoom planRoom aligned pubMatch pubValid writes copyRoom ok) tailPath, hPost⟩
  | followup headNode olderNodes chainValid consistent named fresh link prevCommit binding commitEq pass rosterOK uniqueTasks nonemptyTasks
      oldNonempty parentSettled copyReady _ ih =>
    obtain ⟨ranOK, nextChain, nextTable, visitsOK, copiesComplete⟩ :=
      ReviewConclusion.publish_successor _ headNode olderNodes chainValid named fresh
        link prevCommit binding _ _ _ commitEq pass rosterOK
        uniqueTasks nonemptyTasks _ oldNonempty parentSettled _ copyReady
    have copiesAll : _ = true := (Bool.and_eq_true _ _ |>.mp copiesComplete).2
    have hSettled : ∀ id ∈ _, completeCopy (ReviewRun.enc (nextTable id)) = true :=
      fun id hid => List.all_eq_true.mp copiesAll id hid
    obtain ⟨sF, tailPath, hPost⟩ := ih nextTable nextChain hSettled
    exact ⟨sF, .cons (.followupRun _ _ _ _ _ true true _ nextTable consistent ranOK visitsOK) tailPath, hPost⟩

/-- Final closure and delivery predicate evaluated at the `.rework ... []`
state produced by `build_rework_suffix` (independent of any pre-filled `e` or
`pages` in earlier states). -/
def ReworkReadyToClose (e : ReviewBatchClosure.Entry) (basis : String)
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : UploadHeader) : JointState → Prop
  | .rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF [] =>
    e.batch.target = activeF.head ∧
    e.batch.revision = activeF.revision ∧
    (∀ role ∈ e.batch.required,
      ∃ n ∈ chainF, ∃ r ∈ activeF.runs, ∃ vr ∈ e.view.runs,
        e.view.selected role = n.id ∧
        candidate chainF n.id n.role basis n.commit = true ∧
        n.commit = activeF.head ∧ origsF r.id = some (n.id, n.commit) ∧
        vr.original.id = n.id ∧ vr.original.successful = true ∧
        vr.assignment = some r ∧ vr.ledger = ledger activeF.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeF.board r.id) r n.commit true = true ∧
        (∀ id ∈ n.taskIDs, completeCopy (ReviewRun.enc (copiesF r.id id)) = true)) ∧
    (∀ r ∈ activeF.runs,
      ∃ origID origCommit : String, origsF r.id = some (origID, origCommit) ∧
      ∃ vr ∈ e.view.runs,
        vr.original.id = origID ∧ vr.assignment = some r ∧
        vr.ledger = ledger activeF.board r.id ∧ vr.readable = true ∧
        runConclusionReady (ledger activeF.board r.id) r origCommit false = true) ∧
    ReviewBatchSchedule.History sourceF.excluded rs ∧
    ReviewBatchSchedule.Inputs sourceF.excluded rs (Action.close e :: later) ∧
    p.count = rs.length + (Action.close e :: later).length ∧
    0 < p.count ∧
    p.closed = ReviewBatchSchedule.layout rs (Action.close e :: later).length ∧
    p.closed.length < 2^32 ∧
    (∀ s ∈ order rs (Action.close e :: later), ReviewBatchSchedule.WithdrawalsSettled sourceF.excluded s) ∧
    (p.sealed = false → CanSeal (recordedWindow sourceF (order rs (Action.close e :: later)) cycleF)) ∧
    header.commit = o.target ∧
    effectiveTarget sourceF (order rs (Action.close e :: later)) = some o.target ∧
    rowsF.map (fun (r : SourceRow) => r.version.id) = sourceF.peers.map Peer.id ∧
    (∀ r ∈ rowsF, o.revision r.version.id = r.version.revision ∧ o.generation r.version.id = r.version.generation) ∧
    (∀ r ∈ rowsF, ∀ c, r.member = .inl c → sourceF.excluded r.version.id = true) ∧
    (∀ r ∈ rowsF, ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow sourceF (order rs (Action.close e :: later)) cycleF) r d) ∧
    publishedPagesMatch execsF.publishedDelivery pages ∧
    pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      (rowsF.map fun r => (r.version, r.goal)) ∧
    DeliveryOrdered pages
  | _ => False

/-- General non-circular continuation from ANY `.rework` state: given ONLY pure
`List ReworkOp` data and independent external facts (`OpsAdmissible`),
`build_rework_suffix` evaluates all rework guards and produces the `JointStep`
path, then `finishRework` constructs `Action.close e`, `schedule_prefix_can_finish`
closes remaining batches, seals, constructs `pages` at `prepareDelivery`, and
delivers to terminal outcomes preserving `goals sMid`. -/
theorem rework_ops_can_finish
    (sMid : JointState) (ops : List ReworkOp)
    (e : ReviewBatchClosure.Entry) (basis : String)
    (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : UploadHeader) (actor : UploadActor)
    (live : 0 < (goals sMid).count .deliver)
    (hAdm : OpsAdmissible (ReworkReadyToClose e basis pages o header) ops sMid) :
    ∃ t, Path JointStep sMid t ∧ outcomes t = some (goals sMid) := by
  obtain ⟨sF, pSuff, hPost⟩ := build_rework_suffix hAdm
  cases sF with
  | schedule | sealed | deliveryReady | pagedUpload | delivery => exact hPost.elim
  | rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF pendingF =>
    cases pendingF with
    | cons _ _ => exact hPost.elim
    | nil =>
      obtain ⟨hTarg, hRev, hReq, hLed, hHist, hInp, hCnt, hPos, hSlots, hRep, hDebts, hSeal,
        hHdr, hEff, hRost, hVers, hWith, hStand, hPub, hFroz, hOrd⟩ := hPost
      have hGoals : goals sMid = rowsF.map SourceRow.goal := path_preserves_intent pSuff
      have sFinish : JointStep
          (.rework p rs later activeF origsF copiesF chainF sourceF cycleF execsF rowsF [])
          (.schedule p rs (Action.close e :: later) sourceF cycleF execsF.publishedDelivery rowsF) :=
        .finishRework e later basis hTarg hRev hReq hLed
      obtain ⟨term, pSched, out⟩ := schedule_prefix_can_finish sourceF cycleF execsF.publishedDelivery
        hHist hInp p hCnt hPos hSlots hRep hDebts hSeal rowsF pages o header actor hHdr hEff hRost
        hVers hWith hStand (by simpa [hGoals] using live) hPub hFroz hOrd
      exact ⟨term, pSuff.append (.cons sFinish pSched), by simpa [hGoals] using out⟩

/-- Multi-cut instantiation of `rework_ops_can_finish` in the EXACT HTTP order
of `TestGroupDeliveryAfterTwoBatchesAndTwoReworkRounds`
(`advance1 → followup(nextRun) → reclaim → publish → refresh → rebind →
advance2 → followup(clean)` — rebinding AFTER publish and refresh, just like
the HTTP test!). Zero `JointStep` proofs are pre-constructed by the caller;
all four cuts invoke `rework_ops_can_finish` with pure `List ReworkOp` slices:
1. `s0`: initial pre-reclaim, pre-rework state (no `e`, no `pages`, only `shared`),
2. `s1`: after round-1 `advance`, BEFORE intermediate `nextRun` is published,
3. `s3`: right after `reclaim` (`pending = [change]`, member 0 in `working`,
   peer still owing round-2 disposition),
4. `s4`: right after `publish` at `R + 2` — STILL in `working` (before `refresh`
   to `R + 3`) AND STILL awaiting `rebind` (`pending = [change]`), directly
   refreshing the existing `PublishedDeliveryRecord` without re-publishing. -/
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
    (sharedRunID : Nat) (sharedNonempty : shared.taskIDs ≠ [])
    (sharedSettled : ∀ id ∈ shared.taskIDs, completeCopy (ReviewRun.enc (copies sharedRunID id)) = true)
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
    (∃ t, Path JointStep
        (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal)) ∧
    (∃ t, Path JointStep
        (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []) t ∧
      outcomes t = some (rows.map SourceRow.goal)) ∧
    (∀ nextTable : ReviewCopyProgress.Table,
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      let copies1 := saveCopies copies nextAssign.id nextTable
      (∃ t, Path JointStep
          (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) t ∧
        outcomes t = some (rows.map SourceRow.goal)) ∧
      (∃ t, Path JointStep
          (.rework p rs later b1' origs1' copies1 (nextRun :: shared :: olderNodes) source nextCycle pubExecs pubRows [change]) t ∧
        outcomes t = some (rows.map SourceRow.goal))) := by
  intro b1 origs1 b1' origs1' nextCycle reclExecs pubExecs reclaimedRows pubRows
  let post := ReworkReadyToClose e basis pages o header
  let letRec : PublishedDeliveryRecord := reclaimedPubRecord change memberRow delivCommit
  let reclaimedRow : SourceRow :=
    {memberRow with
      version := {memberRow.version with revision := memberRow.version.revision + 1, generation := memberRow.version.generation + 1}
      member := memberRow.member.map id fun d => {d with lifecycle := [("column", enumV 2)], publication := [("rgen", natV 0)]}}
  have hReclRowIn : reclaimedRow ∈ reclaimedRows := by
    apply List.mem_map.mpr
    exact ⟨memberRow, memberRowIn, by simp [reclaimedRow, memberRowID]⟩
  have hExecEq : reclExecs.claimExec change.member = change.newExecutionID := by simp [reclExecs, updateCycle]
  have hRecEq : (⟨change.member, reclExecs.claimExec change.member, reclaimedRow.version.generation,
      reclaimedRow.version.revision + 1, delivCommit⟩ : PublishedDeliveryRecord) = letRec := by
    simp [letRec, reclaimedPubRecord, reclaimedRow, hExecEq]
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
  let b1Reb := {b1' with planRevision := b1'.planRevision + 1}
  let nextSource := rebindMembers source [change]
  have sameExcl : nextSource.excluded = source.excluded := rfl
  have samePeers : nextSource.peers = source.peers := rfl
  have hReclGoals : reclaimedRows.map SourceRow.goal = rows.map SourceRow.goal := advanceRowVersion_goals rows change.member
  have hPubGoals : pubRows.map SourceRow.goal = rows.map SourceRow.goal :=
    (bumpRowRevision_goals reclaimedRows change.member).trans hReclGoals
  have hChain1 : ReviewConclusion.Chain (nextRun :: shared :: olderNodes) :=
    .extend nextRun shared olderNodes chainValid nextNamed nextFresh nextLink nextBinding
  let ops4 : List ReworkOp :=
    [.refresh change.member letRec reviewCopy,
     .rebind b1'.planRevision (expectedRebindMap [change]),
     .advance members slot c2 pub2 t2,
     .followup clean cleanAssign nextAssign.id members excludedName cleanObs]
  let ops3 : List ReworkOp := .publish change.member delivCommit reclaimedRow :: ops4
  let ops1 : List ReworkOp :=
    .followup nextRun nextAssign sharedRunID members excludedName nextObs :: .reclaim change :: ops3
  let ops0 : List ReworkOp := .advance members slot c1 pub1 t1 :: ops1
  have mkAdm4 : ∀ (nextTable : ReviewCopyProgress.Table),
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      OpsAdmissible post ops4
        (.rework p rs later b1' origs1' (saveCopies copies nextAssign.id nextTable)
          (nextRun :: shared :: olderNodes) source nextCycle pubExecs pubRows [change]) := by
    intro nextTable hNextSettled
    dsimp only [ops4]
    apply OpsAdmissible.refresh listed included (by simp [pubExecs, updateOpt, letRec]) rfl
      (by simp [pubExecs, reclExecs, updateCycle, letRec, reclaimedPubRecord]) hPubMatchesGen hPubMatchesRev
    refine OpsAdmissible.rebind (List.cons_ne_nil change []) rfl rfl rebindPlanRoom ?_
    refine OpsAdmissible.advance revRoom2 planRoom2 aligned2 pubMatch2 pubValid2 writes2 copyRoom2 advOK2 ?_
    refine OpsAdmissible.followup nextRun (shared :: olderNodes) hChain1 cleanOrigOK cleanNamed cleanFresh
      cleanLink nextCommitNonempty cleanBinding cleanCommit cleanPass cleanRoster cleanUnique cleanNonempty
      nextNonempty (by intro id hid; simpa [saveCopies] using hNextSettled id hid) cleanCopyReady ?_
    intro table2 chain2 hCleanSettled
    apply OpsAdmissible.stop
    have tipOK := ReviewConclusion.tip_can_be_selected chain2 cleanPass basisOK cleanValidCommit
    obtain ⟨vrC, hVrCMem, hVrCId, hVrCSucc, hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, hVrCPrior⟩ := entryCleanRun
    have hRevEq : e.batch.revision = (nextBatch b1Reb c2 slot t2).revision := by
      rw [entryRev]; simp [b1Reb, b1', b1, nextBatch]
    refine ⟨entryTarget, hRevEq, ?_, ?_, sameExcl ▸ history, sameExcl ▸ inputs, count, nonempty, slots,
      representable, sameExcl ▸ debts, ready, headerCommit, target,
      samePeers ▸ roster, versions, withdrawn, memberStanding,
      publishedOK, frozen, ordered⟩
    · intro role hReq
      refine ⟨clean, List.mem_cons_self .., cleanAssign, List.mem_cons_self .., vrC, hVrCMem,
        entrySelectsAll role hReq, tipOK, cleanCommit, by simp [recordOriginal], hVrCId, hVrCSucc,
        hVrCAssign, hVrCLedger, hVrCRead, hVrCTip, ?_⟩
      intro id hid; simpa [saveCopies] using hCleanSettled id hid
    · intro r hr
      rcases List.mem_cons.mp hr with rfl | hrOld
      · exact ⟨clean.id, clean.commit, by simp [recordOriginal], vrC, hVrCMem, hVrCId, hVrCAssign,
          hVrCLedger, hVrCRead, hVrCPrior⟩
      · exact entryPriorLedgers r hrOld
  have mkAdm3 : ∀ (nextTable : ReviewCopyProgress.Table),
      (∀ id ∈ nextRun.taskIDs, completeCopy (ReviewRun.enc (nextTable id)) = true) →
      OpsAdmissible post ops3
        (.rework p rs later b1' origs1' (saveCopies copies nextAssign.id nextTable)
          (nextRun :: shared :: olderNodes) source nextCycle reclExecs reclaimedRows [change]) := by
    intro nextTable hNextSettled
    exact OpsAdmissible.publish listed included hReclRowIn memberRowID nonemptyDelivCommit
      (by simpa [pubExecs, pubRows, hRecEq, letRec] using mkAdm4 nextTable hNextSettled)
  have hAdm1 : OpsAdmissible post ops1
      (.rework p rs later b1 origs1 copies (shared :: olderNodes) source cycle execs rows []) := by
    apply OpsAdmissible.followup shared olderNodes chainValid nextOrigOK nextNamed nextFresh
      nextLink sharedCommit nextBinding nextCommit nextPass nextRoster nextUnique nextNonempty
      sharedNonempty sharedSettled nextCopyReady
    intro nextTable _ hNextSettled
    exact OpsAdmissible.reclaim can listed included (by simp) (mkAdm3 nextTable hNextSettled)
  have hAdm0 : OpsAdmissible post ops0
      (.rework p rs later active origs copies (shared :: olderNodes) source cycle execs rows []) :=
    OpsAdmissible.advance revRoom1 planRoom1 aligned1 pubMatch1 pubValid1 writes1 copyRoom1 advOK1 hAdm1
  refine ⟨rework_ops_can_finish _ ops0 e basis pages o header actor live hAdm0,
    rework_ops_can_finish _ ops1 e basis pages o header actor live hAdm1,
    fun nextTable hNextSettled =>
      ⟨by simpa [JointReviewProgress.goals, hReclGoals] using rework_ops_can_finish _ ops3 e basis pages o header actor
            (by simpa [JointReviewProgress.goals, hReclGoals] using live) (mkAdm3 nextTable hNextSettled),
       by simpa [JointReviewProgress.goals, hPubGoals] using rework_ops_can_finish _ ops4 e basis pages o header actor
            (by simpa [JointReviewProgress.goals, hPubGoals] using live) (mkAdm4 nextTable hNextSettled)⟩⟩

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
  ``build_rework_suffix,
  ``rework_ops_can_finish,
  ``http_two_round_rework_all_cuts_can_finish,
  ``changed_commit_cannot_claim_paged_upload,
  ``changed_expected_target_cannot_claim_paged_upload,
  ``changed_edges_cannot_claim_paged_upload
]

end KanderFormal.Proofs.JointReviewRefusals

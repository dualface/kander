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
  | publishCopies | prepareFixDispatch | expireFixDispatch | acceptFixDispatch | submitDisposition | advanceBatch | reclaimDuringRework | rebindDuringRework | publishReclaimedDelivery | refreshReworkMemberRevision =>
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


/-- Direct `¬ JointStep` refusal: a bound card whose dispatch is still `prepared`
(`ph = 1`, not yet `accepted`) cannot submit an author disposition, regardless
of `dispatchFacts`. -/
theorem prepared_dispatch_blocks_submit_step
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (r : ReviewReworkProgress.Run) (orig : ReviewReworkProgress.Record)
    (hBound : (execs.dispatch orig.pair.task).bound = true)
    (hPrep : (execs.dispatch orig.pair.task).ph = 1) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
        origs copies chain source cycle execs rows pending) := by
  intro hStep
  have hDiffBoard : store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig) ≠ active.board := by
    intro hEq
    have hLen := congrArg List.length (congrFun (congrArg ReviewBatchDispositions.Board.records hEq) r.id)
    simp [store, ReviewReworkProgress.write, ledger] at hLen
  generalize hS : JointState.rework p rs later active origs copies chain source cycle execs rows pending = s1 at hStep
  generalize hT : JointState.rework p rs later
    {active with board := store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig)}
    origs copies chain source cycle execs rows pending = s2 at hStep
  cases hStep with
  | publishCopies | prepareFixDispatch | expireFixDispatch | acceptFixDispatch
  | publishReclaimedDelivery | refreshReworkMemberRevision =>
    cases hS; injection hT with _ _ _ hActive; exact hDiffBoard (congrArg ReviewAdvanceRounds.Batch.board hActive)
  | submitDisposition _ r' _ orig' params ar ae authOK _ _ =>
    cases hS
    injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hBoardEq : store active.board r'.id (ReviewReworkProgress.write (ledger active.board r'.id) orig') =
        store active.board r.id (ReviewReworkProgress.write (ledger active.board r.id) orig) := by
      have := congrArg ReviewAdvanceRounds.Batch.board hActive; simpa using this.symm
    have hRecEq := congrFun (congrArg ReviewBatchDispositions.Board.records hBoardEq) r.id
    have hSameId : r'.id = r.id := by
      cases Decidable.em (r'.id = r.id) with
      | inl h => exact h
      | inr hNe =>
        have hLen := congrArg List.length hRecEq
        simp [store, ReviewReworkProgress.write, ledger, Ne.symm hNe] at hLen
    have hOrigEq : orig' = orig := by
      simp [store, ReviewReworkProgress.write, ledger, hSameId] at hRecEq
      exact hRecEq
    subst hOrigEq
    rw [Dispatch.step_exec] at authOK
    split at authOK
    · rename_i hCond
      rcases hCond.2.2 with ⟨hUnb, _⟩ | ⟨_, _, _, _, hAuth⟩
      · simp [hBound] at hUnb
      · rcases hAuth with hF | hAcc
        · cases hF
        · omega
    · cases authOK
  | advanceBatch =>
    cases hS; injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hRev := congrArg ReviewAdvanceRounds.Batch.revision hActive
    simp [nextBatch] at hRev
  | reclaimDuringRework =>
    cases hS; injection hT with _ _ _ _ _ _ _ _ _ _ _ hPend
    have hLen := congrArg List.length hPend; simp at hLen
  | rebindDuringRework =>
    cases hS; injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hPR := congrArg ReviewAdvanceRounds.Batch.planRevision hActive; simp at hPR
  | followupRun =>
    cases hS; injection hT with _ _ _ hActive _ _ _ _ _ _ _ _
    have hLen := congrArg (fun b => b.runs.length) hActive; simp at hLen
  | finishRework | stepBatch | sealPlan | reclaimMember | rebindCycles | appendCycleBatch
  | prepareDelivery | discardDeliveryRoster | reserveDirect | startPagedUpload
  | storeUploadPart | repeatUploadPart | expireUpload | refreshUpload | handoffCoordinator
  | claimPagedUpload | deliverStep =>
    cases hS; try cases hT

private theorem pending_dispatch_blocks_accept_step_of
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (memberID : Nat) (dpAcc : Dispatch.Dp)
    (hPend : Dispatch.Pend (execs.dispatch memberID))
    (hAccPh : dpAcc.ph = 3)
    (hBad : (execs.dispatch memberID).kd ≠ 0 ∨
      (execs.dispatchFacts memberID).recordMatches = false ∨
      (execs.dispatchFacts memberID).dispatchCycle ≠ cycle memberID ∨
      (execs.dispatchFacts memberID).beforeDeadline = false) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending) := by
  intro hStep
  have hDiffDp : execs.dispatch memberID ≠ dpAcc := by
    intro hEq
    have hPh := congrArg Dispatch.Dp.ph hEq
    rcases hPend with h1 | h2 <;> omega
  generalize hS : JointState.rework p rs later active origs copies chain source cycle execs rows pending = s1 at hStep
  generalize hT : JointState.rework p rs later active origs copies chain source cycle
    {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending = s2 at hStep
  cases hStep with
  | publishCopies | expireFixDispatch | submitDisposition | advanceBatch | reclaimDuringRework
  | rebindDuringRework | publishReclaimedDelivery | refreshReworkMemberRevision | followupRun =>
    cases hS
    injection hT with _ _ _ _ _ _ _ _ _ hExecs _ _
    have hAt := congrFun (congrArg ReworkExecState.dispatch hExecs) memberID
    simp only [updateDp, ↓reduceIte] at hAt
    exact hDiffDp hAt.symm
  | prepareFixDispatch id' _ _ _ _ _ _ _ dpPrep _ _ _ _ _ prepOK =>
    cases hS
    injection hT with _ _ _ _ _ _ _ _ _ hExecs _ _
    have hAt := congrFun (congrArg ReworkExecState.dispatch hExecs) memberID
    simp only [updateDp, ↓reduceIte] at hAt
    by_cases hId : memberID = id'
    · subst hId
      simp only [↓reduceIte] at hAt
      rw [Dispatch.step_prepare] at prepOK
      cases hb : (execs.dispatch memberID).bound <;> simp [hb] at prepOK <;>
        · have hEnc := Dispatch.enc_inj prepOK.2
          have hPh1 : dpPrep.ph = 1 := by rw [← hEnc]
          have hPh3 : dpPrep.ph = 3 := by rw [← hAt, hAccPh]
          omega
    · simp only [hId, ↓reduceIte] at hAt
      exact hDiffDp hAt.symm
  | acceptFixDispatch id' params ar ae dpAcc' kindFix accOK =>
    cases hS
    injection hT with _ _ _ _ _ _ _ _ _ hExecs _ _
    have hAt := congrFun (congrArg ReworkExecState.dispatch hExecs) memberID
    simp only [updateDp, ↓reduceIte] at hAt
    by_cases hId : memberID = id'
    · subst hId
      rw [Dispatch.step_accept] at accOK
      split at accOK
      · rename_i hCond
        rcases hBad with hNonFix | hRec | hCyc | hExp
        · exact hNonFix kindFix
        · rw [hRec] at hCond; exact Bool.false_ne_true hCond.2.2.2.1
        · have hC := hCond.2.2.2.2.1
          rw [decide_eq_true_iff] at hC
          exact hCyc hC
        · rcases hCond.2.2.2.2.2 with h3 | h4 | ⟨_, hBef⟩
          · rcases hPend with h1 | h2 <;> omega
          · rcases hPend with h1 | h2 <;> omega
          · rw [hExp] at hBef; exact Bool.false_ne_true hBef
      · cases accOK
    · simp only [hId, ↓reduceIte] at hAt
      exact hDiffDp hAt.symm
  | finishRework | stepBatch | sealPlan | reclaimMember | rebindCycles | appendCycleBatch
  | prepareDelivery | discardDeliveryRoster | reserveDirect | startPagedUpload
  | storeUploadPart | repeatUploadPart | expireUpload | refreshUpload | handoffCoordinator
  | claimPagedUpload | deliverStep =>
    cases hS; try cases hT

/-- Direct `¬ JointStep` refusal: an unaccepted dispatch (`Dispatch.Pend`, i.e.
`ph = 1` or `ph = 2`) whose acceptance window has expired (`beforeDeadline = false`)
cannot transition to an accepted phase (`ph = 3`). -/
theorem expired_pending_dispatch_blocks_accept_step
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (memberID : Nat) (dpAcc : Dispatch.Dp)
    (hPend : Dispatch.Pend (execs.dispatch memberID))
    (hAccPh : dpAcc.ph = 3)
    (hExpired : (execs.dispatchFacts memberID).beforeDeadline = false) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending) :=
  pending_dispatch_blocks_accept_step_of p rs later active origs copies chain source cycle execs
    rows pending memberID dpAcc hPend hAccPh (Or.inr (Or.inr (Or.inr hExpired)))

/-- Direct `¬ JointStep` refusal: an unaccepted dispatch (`Dispatch.Pend`, i.e.
`ph = 1` or `ph = 2`) prepared for a different review cycle cannot transition to
an accepted phase (`ph = 3`). -/
theorem wrong_cycle_pending_dispatch_blocks_accept_step
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (memberID : Nat) (dpAcc : Dispatch.Dp)
    (hPend : Dispatch.Pend (execs.dispatch memberID))
    (hAccPh : dpAcc.ph = 3)
    (hWrongCycle : (execs.dispatchFacts memberID).dispatchCycle ≠ cycle memberID) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending) :=
  pending_dispatch_blocks_accept_step_of p rs later active origs copies chain source cycle execs
    rows pending memberID dpAcc hPend hAccPh (Or.inr (Or.inr (Or.inl hWrongCycle)))

/-- Direct `¬ JointStep` refusal: an unaccepted dispatch (`Dispatch.Pend`, i.e.
`ph = 1` or `ph = 2`) whose persisted dispatch record does not match the card
binding (`recordMatches = false`) cannot transition to an accepted phase (`ph = 3`). -/
theorem mismatched_record_pending_dispatch_blocks_accept_step
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (memberID : Nat) (dpAcc : Dispatch.Dp)
    (hPend : Dispatch.Pend (execs.dispatch memberID))
    (hAccPh : dpAcc.ph = 3)
    (hBadRec : (execs.dispatchFacts memberID).recordMatches = false) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending) :=
  pending_dispatch_blocks_accept_step_of p rs later active origs copies chain source cycle execs
    rows pending memberID dpAcc hPend hAccPh (Or.inr (Or.inl hBadRec))

/-- Direct `¬ JointStep` refusal: an unaccepted non-fix dispatch (`kd ≠ 0`, i.e.
`sync` or `wrap-up`) cannot transition to an accepted phase (`ph = 3`) through
`JointStep.acceptFixDispatch`, even when its record, cycle, and deadline match. -/
theorem nonfix_pending_dispatch_blocks_accept_step
    (p : Plan) (rs : List Slot) (later : List Action) (active : ReviewAdvanceRounds.Batch)
    (origs : Nat → Option (String × String)) (copies : Copies) (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pending : List CycleChange)
    (memberID : Nat) (dpAcc : Dispatch.Dp)
    (hPend : Dispatch.Pend (execs.dispatch memberID))
    (hAccPh : dpAcc.ph = 3)
    (hNonFix : (execs.dispatch memberID).kd ≠ 0) :
    ¬ JointStep (.rework p rs later active origs copies chain source cycle execs rows pending)
      (.rework p rs later active origs copies chain source cycle
        {execs with dispatch := updateDp execs.dispatch memberID dpAcc} rows pending) :=
  pending_dispatch_blocks_accept_step_of p rs later active origs copies chain source cycle execs
    rows pending memberID dpAcc hPend hAccPh (Or.inl hNonFix)


def audited := [
  ``stale_member_cannot_reserve, ``stale_member_cannot_claim_paged_upload, ``pre_reclaim_rows_cannot_reserve,
  ``wrong_target_cannot_reserve, ``pending_withdrawal_cannot_reserve, ``old_conclusion_cannot_finish_rework,
  ``unclosed_or_unsealed_cannot_reserve, ``revision_ceiling_refuses_disposition, ``revision_ceiling_refuses_advance,
  ``batch_slot_ceiling_refuses_reserve, ``mismatched_roster_cannot_claim_paged_upload, ``stale_coordinator_cannot_claim_paged_upload,
  ``tampered_page_delivery_commit_cannot_claim_paged_upload, ``wrong_published_delivery_commit_cannot_reserve,
  ``empty_roster_cannot_reserve, ``wrong_published_delivery_commit_cannot_start_upload,
  ``stale_delivery_roster_refused_then_fresh_succeeds, ``wrong_published_delivery_commit_cannot_claim_upload,
  ``wrong_predecessor_followup_refused, ``changed_commit_cannot_claim_paged_upload,
  ``changed_expected_target_cannot_claim_paged_upload, ``changed_edges_cannot_claim_paged_upload,
  ``prepared_dispatch_blocks_submit_step, ``expired_pending_dispatch_blocks_accept_step,
  ``wrong_cycle_pending_dispatch_blocks_accept_step, ``mismatched_record_pending_dispatch_blocks_accept_step,
  ``nonfix_pending_dispatch_blocks_accept_step]

end KanderFormal.Proofs.JointReviewRefusals

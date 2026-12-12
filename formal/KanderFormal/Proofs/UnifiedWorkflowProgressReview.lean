import KanderFormal.Proofs.UnifiedWorkflowProgressSingle

namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure
open ReviewBatchDispositions ReviewAdvanceRounds
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress JointReviewReworkOps

/-- External observations for each stage. No path or terminal outcome is required. -/
inductive ReviewInputs : JointState → Prop where
  | rework {j} (ops : List ReworkOp)
      (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
      (pages : List DeliveryUploadPage) (o : ReviewedDelivery.Observation)
      (header : UploadHeader) (actor : UploadActor)
      (hAdm : OpsAdmissible (ReworkReadyToClose mkEntry basis pages o header) ops j) : ReviewInputs j
  | schedule {rs es}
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
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
      ReviewInputs (.schedule p rs es source cycle pubDeliveries rows)
  | sealed {pending : List CycleChange}
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (rebind : pending ≠ [] → planRebind plan sealedState true true true = some sealedState)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow (if pending.isEmpty then source else rebindMembers source pending)
        completed.reverse cycle) o completed.reverse rows = GroupPushRecovery.record .reserved)
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ReviewInputs (.sealed plan completed sealedState source cycle pubDeliveries rows pending)
  | deliveryReady
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    ReviewInputs (.deliveryReady plan completed sealedState source cycle pubDeliveries rows pages)
  | pagedUpload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (stored rest : List DeliveryUploadPage) (fresh : Bool)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor current : UploadActor)
    (headerCommit : header.commit = o.target)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (publishedOK : publishedPagesMatch pubDeliveries (stored ++ rest))
    (versions : (stored ++ rest).flatMap (fun p => p.members.map DeliveredMember.version) =
      rows.map SourceRow.version)
    (ordered : DeliveryOrdered (stored ++ rest)) :
    ReviewInputs (.pagedUpload plan completed sealedState source cycle pubDeliveries rows
      (reassembleRequest header actor (stored ++ rest)) current stored rest fresh)
  | delivery (b : WorkflowProgress.Board) (legal : ∀ xs, b ≠ .intake xs) : ReviewInputs (.delivery b)

def PhaseInputs : ResidualProgress.FlowCore → Prop
  | .jointReview j => ReviewInputs j
  | .singleBatch b => ResidualProgress.boardCoherent b

private def LateStep (a b : JointState) : Prop :=
  JointStep a b ∧ (∀ board, a ≠ .delivery board) ∧ ReviewFlowCleared b

private theorem delivery_ordered_prefix (ps rest : List DeliveryUploadPage) (h : DeliveryOrdered (ps ++ rest)) :
    DeliveryOrdered ps := by
  have append : (deliveryPageIDs ps ++ deliveryPageIDs rest).Pairwise (· < ·) := by
    simpa [DeliveryOrdered, deliveryPageIDs] using h
  exact (List.pairwise_append.mp append).1

private theorem send_late_pages (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord) (rows : List SourceRow)
    (uReq : UploadRequest) (liveCoord : UploadActor) (fresh : Bool)
    (stored rest : List DeliveryUploadPage) (sorted : DeliveryOrdered (stored ++ rest)) :
    Path LateStep
      (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord stored rest fresh)
      (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq liveCoord (stored ++ rest) [] fresh) := by
  induction rest generalizing stored with
  | nil => simp; exact .nil _
  | cons page tail ih =>
    have ord := delivery_ordered_prefix (stored ++ [page]) tail (by simpa [List.append_assoc] using sorted)
    have ok := (RosterAssembly.append_page_iff stored.length stored.length
      (stored.length + (page :: tail).length) (decide (DeliveryOrdered (stored ++ [page])))).mpr
      ⟨rfl, by simp, decide_eq_true ord⟩
    exact .cons ⟨.storeUploadPart _ page tail ok, ⟨(by intro _ h; cases h), trivial⟩⟩
      (by simpa [List.append_assoc] using ih (stored ++ [page]) (by simpa [List.append_assoc] using sorted))


private theorem resume_upload
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (stored rest : List DeliveryUploadPage) (fresh : Bool)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor current : UploadActor)
    (commit : header.commit = o.target)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (pub : publishedPagesMatch pubDeliveries (stored ++ rest))
    (versions : (stored ++ rest).flatMap (fun p => p.members.map DeliveredMember.version) =
      rows.map SourceRow.version)
    (ordered : DeliveryOrdered (stored ++ rest))
    (live : 0 < (rows.map SourceRow.goal).count .deliver) :
    Path LateStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows
      (reassembleRequest header actor (stored ++ rest)) current stored rest fresh)
      (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
  let pages := stored ++ rest
  let req := reassembleRequest header actor pages
  let pg := fun c f => JointState.pagedUpload plan completed sealedState source cycle pubDeliveries rows req c pages [] f
  have sent := send_late_pages plan completed sealedState source cycle pubDeliveries rows req current fresh stored rest ordered
  have hand : LateStep (pg current fresh) (pg actor fresh) :=
    ⟨.handoffCoordinator actor, ⟨(by intro _ h; cases h), trivial⟩⟩
  have tick : Path LateStep (pg actor fresh) (pg actor true) := by
    cases fresh with
    | true => exact .nil _
    | false =>
      let frozen : List RosterAssembly.VersionedMember := (pages ++ []).flatMap (fun (p : DeliveryUploadPage) => p.members.map DeliveredMember.version)
      exact .cons ⟨.refreshUpload frozen true true true (by
        rw [RosterAssembly.refresh_binding, (RosterAssembly.same_members_iff _ frozen).mpr rfl]; rfl),
        ⟨(by intro _ h; cases h), trivial⟩⟩ (.nil _)
  have same := (RosterAssembly.same_members_iff _ _).mpr versions
  have ne : pages ≠ [] := by
    intro he
    change pages.flatMap _ = _ at versions
    rw [he] at versions
    have nilRows : rows = [] := by cases rows <;> simp_all
    simp [nilRows] at live
  have edge : LateStep (pg actor true) (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) := by
    refine ⟨.claimPagedUpload o header actor commit rfl (by decide) pub ?_ reserved live,
      ⟨(by intro _ h; cases h), trivial⟩⟩
    simp only [RosterAssembly.acceptsSnapshot, req, pages, same]
    simpa [RosterAssembly.complete_claim, reassembleRequest] using (show stored ++ rest ≠ [] from ne)
  exact sent.append (.cons hand (tick.append (.cons edge (.nil _))))

private theorem lift_late {cfg : UnifiedConfig} {u : UnifiedState} {a b : JointState}
    (ready : WritesReady u.control) (no : u.issueSys = none)
    (start : u.residual.core = .jointReview a) (p : Path LateStep a b) :
    Path (UnifiedStep cfg) u { u with residual := { u.residual with core := .jointReview b } } := by
  induction p generalizing u with
  | nil => rw [← start]; exact .nil _
  | @cons a j _ e _ ih =>
    let v := { u with residual := { u.residual with core := .jointReview j } }
    have edge : UnifiedStep cfg u v := by
      refine .stepResidual no (fun _ => e.2.2) ?_ ?_ ready
      · rw [start]
        intro h
        have pre := e.2.1
        cases a with
        | delivery x => exact False.elim (pre x rfl)
        | _ => cases h
      · have eq : u.residual = ⟨.jointReview a, u.residual.slots, u.residual.ledger⟩ := by rw [← start]
        refine ⟨.joint, ?_⟩
        exact eq.symm ▸ ResidualProgress.LabeledStep.stepJointPreDelivery e.2.1 e.1
    exact .cons edge (ih (u := v) ready no rfl)

theorem review_progress {cfg : UnifiedConfig} {u : UnifiedState}
    (ready : WritesReady u.control) (dispatch : DispatchClear u.preDispatch)
    (no : u.issueSys = none) (room : LedgerRoom u.residual) (inv : UnifiedInv cfg u)
    {j : JointState} (start : u.residual.core = .jointReview j)
    (live : 0 < (JointReviewProgress.goals j).count .deliver) (inputs : ReviewInputs j) :
    AtDelivery cfg u := by
  have early (uncleared : ¬ReviewFlowCleared j) (pre : ∀ b, j ≠ .delivery b)
      (result : ∃ t, Path JointStep j t ∧ JointReviewProgress.outcomes t = some (JointReviewProgress.goals j)) :
      AtDelivery cfg u := by
    have unset : u.reviewGateCleared = false := by
      cases hg : u.reviewGateCleared with
      | false => rfl
      | true =>
        have h := inv.reviewClearedValid hg
        rw [start] at h
        exact False.elim (uncleared h)
    obtain ⟨t, p, out⟩ := result
    obtain ⟨v, snap, path, _, hr, _, _, _, _, _, _, _, he⟩ :=
      split_joint_path_with_review_gate p out ready dispatch inv no unset start pre
    refine ⟨v.residual, he ▸ path, ?_, ?_, ?_⟩
    · rw [hr]; exact room.recore _
    · rw [hr]; exact trivial
    · rw [hr]; intro _ h; cases h
  have late (p : Path LateStep j (.delivery (.transfer (JointReviewProgress.goals j) GroupPushRecovery.start))) :
      AtDelivery cfg u := by
    let v := { u with residual := { u.residual with core := .jointReview (.delivery (.transfer (JointReviewProgress.goals j) GroupPushRecovery.start)) } }
    have path := lift_late (cfg := cfg) ready no start p
    obtain ⟨r, pr, h⟩ := gate_now (cfg := cfg) (u := v) ready dispatch (room.recore _) trivial
      (by intro _ e; cases e)
    exact ⟨r, path.append pr, h⟩
  cases inputs with
  | rework ops mk basis pages o hdr actor adm =>
    apply early _ _ (rework_ops_can_finish _ ops mk basis pages o hdr actor live adm)
    · cases adm <;> exact id
    · cases adm <;> intro _ e <;> cases e
  | schedule src cyc pub hist inp p count ne slots rep debts sealReady rows pages o hdr actor hc ht roster vs wd mem pm fr ord =>
    exact early id (by intro _ e; cases e)
      (schedule_prefix_can_finish src cyc pub hist inp p count ne slots rep debts sealReady rows pages o hdr actor hc ht
        roster vs wd mem live pm fr ord)
  | @sealed pending plan completed st src cyc pub rows pages o hdr actor hc rebind reserve pm fr ord =>
    apply early id (by intro _ e; cases e)
    cases pending with
    | nil => exact sealed_to_delivery plan completed st src cyc pub rows pages o hdr actor hc reserve live pm fr ord
    | cons a tail =>
      obtain ⟨t, p, out⟩ := sealed_to_delivery plan completed st (rebindMembers src (a :: tail)) cyc pub
        rows pages o hdr actor hc reserve live pm fr ord
      refine ⟨t, .cons (.rebindCycles (expectedRebindMap (a :: tail)) (by simp) ?_) p, out⟩
      simpa using rebind (by simp)
  | deliveryReady plan completed st src cyc pub rows pages o hdr actor hc reserve pm fr ord =>
    apply late
    by_cases fits : WorkflowProgress.fits (rows.map SourceRow.goal)
    · exact .cons ⟨.reserveDirect o fits fr pm reserve live, ⟨(by intro _ e; cases e), trivial⟩⟩ (.nil _)
    · have versions : pages.flatMap (fun p => p.members.map DeliveredMember.version) = rows.map SourceRow.version := by
        simpa [List.map_flatMap, List.map_map, Function.comp_def] using congrArg (List.map Prod.fst) fr
      exact .cons ⟨.startPagedUpload hdr actor fits ord pm fr live, ⟨(by intro _ e; cases e), trivial⟩⟩
        (resume_upload plan completed st src cyc pub rows [] pages true o hdr actor actor hc reserve pm versions ord live)
  | pagedUpload p cs st src cyc pub rows stored rest fresh o hdr actor current hc res pm vs ord =>
    exact late (resume_upload p cs st src cyc pub rows stored rest fresh o hdr actor current hc res pm vs ord live)
  | delivery b legal =>
    exact gate_now ready dispatch room (by rw [start]; trivial) (by rw [start]; intro xs h; cases h; exact legal xs rfl)

end KanderFormal.Proofs.UnifiedWorkflow

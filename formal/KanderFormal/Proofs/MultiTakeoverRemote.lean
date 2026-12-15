import KanderFormal.Proofs.MultiTakeoverAuthority

namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

theorem remoteTainted_implies_not_clean {s : MultiState} (hTaint : RemoteTainted s) :
    remoteRosterClean s.remote s.members = false := by
  cases hC : remoteRosterClean s.remote s.members with
  | false => rfl
  | true =>
    obtain ⟨_, _, hNoW⟩ := remoteRosterClean_extract hC
    obtain ⟨p, hp, m, hm, hId, h5⟩ := hTaint
    exact absurd h5 (noWithdrawnInLanded_iff.mp hNoW p hp m hm hId)

theorem step_landedRoster_subset {s t : MultiState} (h : MultiTakeoverStep s t) :
    ∀ p ∈ s.remote.landedRoster, p ∈ t.remote.landedRoster := by
  cases h with
  | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ =>
    intro p hp; dsimp only [applyRemoteCAS]; split
    · exact List.mem_append_left _ hp
    · exact hp
  | _ => exact fun _ hp => hp

theorem path_landedRoster_subset {s t : MultiState} (p : Path MultiTakeoverStep s t) :
    ∀ x ∈ s.remote.landedRoster, x ∈ t.remote.landedRoster := by
  induction p with
  | nil _ => exact fun _ hx => hx
  | cons e _ ih => exact fun x hx => ih x (step_landedRoster_subset e x hx)

theorem noCancelLanded_of_path_same_remote {s t : MultiState}
    (p : Path MultiTakeoverStep s t) (hRem : t.remote = s.remote)
    (hNC : NoCancelLanded s) : NoCancelLanded t := by
  intro x hx m hm hId hCan
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
  have hInt := multi_takeover_preserves_intent p
  have hiS : i < s.members.length :=
    (by simpa [MultiTakeoverModel.goals] using congrArg List.length hInt.1.symm : t.members.length = s.members.length) ▸ hi
  have hIdS : s.members[i].taskID = x.1 := by
    have hEq := congrArg (fun xs => xs[i]?) hInt.2.1
    simp only [List.getElem?_map, List.getElem?_eq_getElem hi, List.getElem?_eq_getElem hiS, Option.map_some, Option.some.injEq] at hEq
    exact hEq.trans hId
  have hGS : s.members[i].goal = .cancel := by
    have hEq := congrArg (fun xs => xs[i]?) hInt.1
    simp only [MultiTakeoverModel.goals, List.getElem?_map, List.getElem?_eq_getElem hi, List.getElem?_eq_getElem hiS, Option.map_some, Option.some.injEq] at hEq
    exact hEq.trans hCan
  exact hNC x (hRem ▸ hx) s.members[i] (List.getElem_mem hiS) hIdS hGS

theorem step_preserves_remoteTainted {s t : MultiState} (h : MultiTakeoverStep s t)
    (hInv : MultiInv s) (hT : RemoteTainted s) : RemoteTainted t := by
  obtain ⟨p, hp, m, hm, hId, h5⟩ := hT
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
  have hi' : i < t.members.length :=
    (by simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_step_preserves_intent h).1.symm : t.members.length = s.members.length) ▸ hi
  have h1 : s.members[i]? = some s.members[i] := List.getElem?_eq_getElem hi
  have h2 : t.members[i]? = some t.members[i] := List.getElem?_eq_getElem hi'
  have hId' : t.members[i].taskID = s.members[i].taskID := by
    have hEq := congrArg (fun xs => xs[i]?) (multi_takeover_step_preserves_intent h).2.1
    simp only [List.getElem?_map, h1, h2, Option.map_some, Option.some.injEq] at hEq; exact hEq.symm
  exact ⟨p, step_landedRoster_subset h p hp, t.members[i], List.getElem_mem hi', hId'.trans hId,
    (archived_slot_excluded_step h hInv h1 h2 h5).1⟩

def singleUploadPages : List MemberSlot → List MultiUploadPage
  | [] => []
  | m :: rest =>
    ⟨[(slotVersion m, m.goal)], [], by change RosterAssembly.partOK 1 0 = true; decide⟩ ::
      singleUploadPages rest

theorem singleUploadPages_members (ms : List MemberSlot) :
    uploadPageMembers (singleUploadPages ms) = ms.map slotVersion := by
  induction ms with
  | nil => rfl
  | cons m rest ih => simpa [singleUploadPages, uploadPageMembers] using ih

theorem singleUploadPages_goals (ms : List MemberSlot) :
    uploadPageGoals (singleUploadPages ms) = ms.map (·.goal) := by
  induction ms with
  | nil => rfl
  | cons m rest ih => simpa [singleUploadPages, uploadPageGoals] using ih

theorem singleUploadPages_ordered (ms : List MemberSlot)
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) :
    uploadOrdered (singleUploadPages ms) := by
  unfold uploadOrdered; rw [singleUploadPages_members, List.map_map]; exact hOrd

theorem singleUploadPages_nonempty {ms : List MemberSlot} (hNe : ms ≠ []) :
    (!(singleUploadPages ms).isEmpty) = true := by
  cases ms with
  | nil => exact absurd rfl hNe
  | cons _ _ => rfl

theorem send_upload_pages (rem : List MultiUploadPage) :
    ∀ (s : MultiState) (stored : List MultiUploadPage) (fresh : Bool) (cg : Nat),
      s.upload = some ⟨stored, rem, fresh, cg⟩ →
      Path MultiTakeoverStep s { s with upload := some ⟨stored ++ rem, [], fresh, cg⟩ } := by
  induction rem with
  | nil =>
    intro s stored fresh cg hU
    have hEq : { s with upload := some ⟨stored ++ [], [], fresh, cg⟩ } = s := by
      cases s; simp only [List.append_nil] at *; simp_all
    rw [hEq]; exact .nil _
  | cons p ps ih =>
    intro s stored fresh cg hU
    have hApp : RosterAssembly.appendPage stored.length stored.length (stored.length + (p :: ps).length) true = true := by
      rw [RosterAssembly.append_page_iff]; exact ⟨rfl, by simp, rfl⟩
    have hStep : MultiTakeoverStep s { s with upload := some ⟨stored ++ [p], ps, fresh, cg⟩ } :=
      .storeUploadPart stored.length hU rfl hApp
    simpa [List.append_assoc] using Path.cons hStep (ih _ (stored ++ [p]) fresh cg rfl)

theorem tainted_remote_permanently_blocks_confirm {s t : MultiState}
    (hInv : MultiInv s) (hTaint : RemoteTainted s) (p : Path MultiTakeoverStep s t) :
    (∀ x ∈ s.remote.landedRoster, x ∈ t.remote.landedRoster) ∧
    RemoteTainted t ∧
    remoteRosterClean t.remote t.members = false ∧
    t.committedExecs = s.committedExecs := by
  induction p with
  | nil _ => exact ⟨fun _ hx => hx, hTaint, remoteTainted_implies_not_clean hTaint, rfl⟩
  | @cons a b c e rest ih =>
    have hCommEq : b.committedExecs = a.committedExecs := by
      cases e with
      | confirmTarget _ _ _ _ _ hClean _ _ _ _ _ =>
        rw [remoteTainted_implies_not_clean hTaint] at hClean; cases hClean
      | _ => rfl
    obtain ⟨hSub, hTC, hNotCleanC, hCommC⟩ :=
      ih (step_preserves_inv e hInv) (step_preserves_remoteTainted e hInv hTaint)
    exact ⟨fun x hx => hSub x (step_landedRoster_subset e x hx), hTC, hNotCleanC, hCommC.trans hCommEq⟩

theorem confirmed_remote_excludes_withdrawn {s : MultiState} (hInv : MultiInv s)
    (hClean : remoteRosterClean s.remote s.members = true)
    (hRes : ∀ p ∈ s.remote.lastRoster, s.reservedMembers p.1 = some p.2)
    (hOwn : s.target.ct = true ∨ s.remote.landedExecGen = some s.target.gen) :
    s.remote.reviewed = true ∧
    ¬ RemoteTainted s ∧
    s.remote.lastRoster = rosterPairs s.members ∧
    (s.target.ct = false → s.remote.landedExecGen = some s.target.gen) ∧
    (∀ m ∈ s.members, m.card.col = 5 →
      (∀ g', (m.taskID, g') ∉ s.remote.landedRoster) ∧
      (∀ g', (m.taskID, g') ∉ s.remote.lastRoster) ∧
      confirmMemberMap s.reservedMembers s.members m.taskID = none) ∧
    (∀ tid mgen, (tid, mgen) ∈ s.remote.lastRoster →
      (∃ m ∈ s.members, m.taskID = tid ∧ standingReviewSlot m = true ∧ m.claim.gen = mgen) ∧
      confirmMemberMap s.reservedMembers s.members tid = some mgen) := by
  obtain ⟨hRev, hLast, hNoW⟩ := remoteRosterClean_extract hClean
  refine ⟨hRev, (fun hT => by rw [remoteTainted_implies_not_clean hT] at hClean; cases hClean),
    hLast, (fun hCtF => hOwn.resolve_left (by simp [hCtF])), ?_, ?_⟩
  · intro m hm h5
    refine ⟨fun g' hIn => noWithdrawnInLanded_iff.mp hNoW (m.taskID, g') hIn m hm rfl h5,
      fun g' hIn => ?_, confirmMemberMap_none_of_col5 hInv.idsOrdered hm h5⟩
    rw [hLast] at hIn
    obtain ⟨m', hm', hStand, hId, _⟩ := mem_rosterPairs_iff.mp hIn
    have hEq := unique_of_pairwise_taskID hInv.idsOrdered hm' hm hId
    subst hEq; rw [standingReviewSlot_false_of_col5 h5] at hStand; cases hStand
  · intro tid mgen hIn
    obtain ⟨m, hm, hStand, rfl, rfl⟩ := mem_rosterPairs_iff.mp (hLast ▸ hIn)
    refine ⟨⟨m, hm, rfl, hStand, rfl⟩, ?_⟩
    unfold confirmMemberMap; rw [find_unique_of_pairwise hInv.idsOrdered hm]
    simp [hStand, hRes (m.taskID, m.claim.gen) hIn]

theorem multi_push_advances_match_ref {bounds : MultiBounds} {gs : List Goal} {startID : Nat}
    {s : MultiState} (p : Path MultiTakeoverStep (initialState bounds gs startID) s) :
    s.remote.advances = s.remote.ref ∧
    (s.remote.reviewed = true ↔ 0 < s.remote.ref) ∧
    (s.remote.ref = 0 → s.remote.landedRoster = []) ∧
    (∀ base g1 g2 r1 r2, s.remote.ref = base →
      let rFirst := applyRemoteCAS s.remote base (base + 1) g1 r1
      applyRemoteCAS rFirst base (base + 1) g2 r2 = rFirst) ∧
    (∀ m ∈ s.members, m.card.col = 5 →
      m.card.exc = true ∧ m.claim.held = false ∧ m.archivedRecord = some cancelledRecord ∧
      m.receiptGen = none ∧ m.receiptMemberGen = none) ∧
    (∀ m ∈ s.members, m.goal = .deliver → m.card.col ≠ 5) := by
  have hInv := path_preserves_inv p (initialState_inv bounds gs startID)
  refine ⟨hInv.remoteMatch.1, hInv.remoteMatch.2.1, hInv.remoteMatch.2.2, ?_, ?_,
    fun m hm hDel => ((hInv.membersValid m hm).deliverProps hDel).1⟩
  · intro base g1 g2 r1 r2 hRef
    dsimp only [applyRemoteCAS]
    simp [hRef, (show ((base + 1) == base) = false by simp)]
  · intro m hm h5
    have hA := (hInv.membersValid m hm).archivedProps h5
    exact ⟨hA.2.1, hA.2.2.1, hA.2.2.2.1, hA.2.2.2.2.1, hA.2.2.2.2.2⟩

end KanderFormal.Proofs.MultiTakeoverProgress

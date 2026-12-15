import KanderFormal.Proofs.MultiTakeoverModel
import KanderFormal.Proofs.ProofKit

namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel KanderFormal.Proofs.ProofKit

theorem memberAccepts_receiptMember_iff (a b c : Bool) :
    memberAccepts "receiptMember" [a, b, c] = true ↔ a = true ∧ b = true ∧ c = true := by
  cases a <;> cases b <;> cases c <;> decide

theorem memberAccepts_publication_iff (a b c d e : Bool) :
    memberAccepts "publication" [a, b, c, d, e] = true ↔
      a = true ∧ b = false ∧ c = true ∧ d = true ∧ e = true := by
  cases a <;> cases b <;> cases c <;> cases d <;> cases e <;> decide

theorem memberAccepts_contributorStanding_iff (a b : Bool) :
    memberAccepts "contributorStanding" [a, b] = true ↔ a = true ∧ b = true := by
  cases a <;> cases b <;> decide

theorem memberAccepts_archiveDecision_iff (a b c d : Bool) :
    memberAccepts "archiveDecision" [a, b, c, d] = true ↔
      a = true ∧ b = true ∧ c = true ∧ d = true := by
  cases a <;> cases b <;> cases c <;> cases d <;> decide

theorem memberAccepts_retainWithdrawal_iff (a b : Bool) :
    memberAccepts "retainWithdrawal" [a, b] = true ↔ a = true ∧ b = true := by
  cases a <;> cases b <;> decide

theorem completionAccepts_receiptMember_iff (a b c : Bool) :
    completionAccepts "receiptMember" [boolV a, boolV b, boolV c] = true ↔
      a = true ∧ b = true ∧ c = true := by
  cases a <;> cases b <;> cases c <;> decide

theorem completionAccepts_wrapIdentity_iff (a b c d : Bool) :
    completionAccepts "wrapIdentity" [boolV a, boolV b, boolV c, boolV d] = true ↔
      a = true ∨ (b = true ∧ c = true ∧ d = true) := by
  cases a <;> cases b <;> cases c <;> cases d <;> decide

theorem standingReviewSlot_extract {m : MemberSlot} (h : standingReviewSlot m = true) :
    m.card.col = 3 ∧ m.claim.st = 2 ∧ m.card.exc = false ∧ m.claim.held = true ∧
    m.archivedRecord = none := by
  unfold standingReviewSlot at h
  simp only [Bool.and_eq_true, Bool.not_eq_true'] at h
  have hCS := (memberAccepts_contributorStanding_iff _ _).mp h.1.2
  simp only [beq_iff_eq] at hCS
  have hArch : m.archivedRecord = none := by
    cases ha : m.archivedRecord with
    | none => rfl
    | some _ => simp [ha] at h
  exact ⟨hCS.1, hCS.2, h.1.1.1.1, h.1.1.1.2, hArch⟩

theorem doneResult_extract {m : MemberSlot} {c' : CardLifecycle.Card} {res : Result}
    (hCol2 : m.card.col = 2)
    (h : completionAccepts "explicitResult"
      [enumV (if c'.col == 4 then 2 else 0), enumV (resultCode res), boolV (m.card.col == 4)] = true) :
    c'.col = 4 ∧ res = .completed := by
  have hFromF : (m.card.col == 4) = false := by simp [hCol2]
  rw [hFromF] at h
  by_cases h4 : c'.col = 4
  · simp only [h4, beq_self_eq_true, ↓reduceIte] at h
    cases res with
    | completed => exact ⟨h4, rfl⟩
    | _ => simp [resultCode] at h; exact absurd h (by decide)
  · simp only [beq_eq_false_iff_ne.mpr h4, Bool.false_eq_true, ↓reduceIte] at h
    cases res <;> (simp [resultCode] at h; exact absurd h (by decide))

theorem cancelEvidenceGuard_extract {m : MemberSlot} {rec : ArchiveRecord}
    (h : CancelEvidenceGuard m rec) :
    rec = cancelledRecord ∧ m.card.col ≠ 4 := by
  obtain ⟨col, res, rsn, ref⟩ := rec
  unfold CancelEvidenceGuard at h
  dsimp only at h
  have hCol5 : col = 5 := by
    by_cases hc : col = 5
    · exact hc
    · have hTerm := h.2.1; rw [beq_eq_false_iff_ne.mpr hc] at hTerm; exact absurd hTerm (by decide)
  subst hCol5
  have hArch := (memberAccepts_archiveDecision_iff _ _ _ _).mp h.2.2.2.2.2.2
  have hRsn : rsn = true := hArch.1
  have hRes : res = .cancelled := by simpa using hArch.2.1
  have hRef : ref = .authorized := by simpa using hArch.2.2.2
  subst hRsn; subst hRes; subst hRef
  refine ⟨rfl, fun h4 => ?_⟩
  have hExp := h.1
  simp only [h4, beq_self_eq_true, ↓reduceIte, resultCode] at hExp
  exact absurd hExp (by decide)

theorem cancelEvidenceGuard_of_cancelled {m : MemberSlot} (hNe4 : m.card.col ≠ 4) :
    CancelEvidenceGuard m cancelledRecord := by
  unfold CancelEvidenceGuard cancelledRecord resultCode
  simp only [beq_eq_false_iff_ne.mpr hNe4]
  exact ⟨by decide, by decide, by decide, by decide, by decide, by decide, by decide⟩

theorem hasCurrentReceipt_extract {s : MultiState} {m : MemberSlot} {rg : Nat} {ce : CommittedExec}
    (h : HasCurrentReceipt s m rg ce) :
    m.goal = .deliver ∧ m.card.col ≠ 5 ∧ m.receiptGen = some rg ∧
    m.receiptMemberGen = some m.claim.gen ∧ s.committedExecs rg = some ce ∧
    ce.record.gen = rg ∧ ce.record.ph = 3 ∧ ce.record.st = 3 ∧ ce.record.pu = 3 ∧
    ce.record.ob = true ∧ ce.memberGens m.taskID = some m.claim.gen := by
  obtain ⟨hRg, hCe, hGen, hMem, hComp⟩ := h
  obtain ⟨hExec, hDel5, hNamed⟩ := (memberAccepts_receiptMember_iff _ _ _).mp hMem
  obtain ⟨_, hRecGen, _⟩ := (completionAccepts_receiptMember_iff _ _ _).mp hComp
  simp only [Bool.and_eq_true, beq_iff_eq, bne_iff_ne] at hExec hDel5 hNamed hRecGen
  exact ⟨hDel5.1, hDel5.2, hRg, hRecGen, hCe, hGen, hExec.1.1.1, hExec.1.1.2, hExec.1.2, hExec.2, hNamed⟩

theorem setSlot_map_eq {α β : Type} (xs : List α) (idx : Nat) (x x' : α) (f : α → β)
    (hGet : xs[idx]? = some x) (hEq : f x' = f x) :
    (xs.set idx x').map f = xs.map f := by
  have hVal : xs[idx]'(List.getElem?_eq_some_iff.mp hGet).1 = x :=
    (List.getElem?_eq_some_iff.mp hGet).2
  apply List.ext_getElem (by simp)
  intro i hi1 hi2
  by_cases hIdx : i = idx
  · subst hIdx; simp [hEq, hVal]
  · simp [List.getElem_set_ne (Ne.symm hIdx)]

theorem mem_setSlot_iff {xs : List MemberSlot} {idx : Nat} {m' x : MemberSlot}
    (hMem : x ∈ xs.set idx m') : x = m' ∨ x ∈ xs := by
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hMem
  by_cases hIdx : i = idx
  · subst hIdx; left; exact List.getElem_set_self hi
  · right; rw [List.getElem_set_ne (Ne.symm hIdx)]; exact List.getElem_mem (by simpa using hi)

theorem attachReceipts_map_goal (tgen : Nat) (f : Nat → Option Nat) (ms : List MemberSlot) :
    (attachReceipts tgen f ms).map (·.goal) = ms.map (·.goal) := by
  unfold attachReceipts; rw [List.map_map]; apply List.map_congr_left
  intro a _; simp only [Function.comp_def]; split <;> rfl

theorem attachReceipts_map_taskID (tgen : Nat) (f : Nat → Option Nat) (ms : List MemberSlot) :
    (attachReceipts tgen f ms).map (·.taskID) = ms.map (·.taskID) := by
  unfold attachReceipts; rw [List.map_map]; apply List.map_congr_left
  intro a _; simp only [Function.comp_def]; split <;> rfl

theorem find_unique_of_pairwise {ms : List MemberSlot}
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) {m : MemberSlot} (hMem : m ∈ ms) :
    ms.find? (fun x => x.taskID == m.taskID) = some m := by
  induction ms with
  | nil => cases hMem
  | cons a rest ih =>
    simp only [List.map_cons, List.pairwise_cons] at hOrd
    rcases List.mem_cons.mp hMem with rfl | hIn
    · simp
    · have hLt : a.taskID < m.taskID := hOrd.1 m.taskID (List.mem_map_of_mem hIn)
      simp [Nat.ne_of_lt hLt, ih hOrd.2 hIn]

theorem standingReviewSlot_false_of_col5 {m : MemberSlot} (h5 : m.card.col = 5) :
    standingReviewSlot m = false := by
  cases hS : standingReviewSlot m with
  | false => rfl
  | true => have := (standingReviewSlot_extract hS).1; omega

theorem confirmMemberMap_none_of_col5 {reserved : Nat → Option Nat} {ms : List MemberSlot}
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) {m : MemberSlot}
    (hMem : m ∈ ms) (h5 : m.card.col = 5) :
    confirmMemberMap reserved ms m.taskID = none := by
  unfold confirmMemberMap; rw [find_unique_of_pairwise hOrd hMem]
  simp [standingReviewSlot_false_of_col5 h5]

theorem unique_of_pairwise_taskID {ms : List MemberSlot}
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) {m1 m2 : MemberSlot}
    (h1 : m1 ∈ ms) (h2 : m2 ∈ ms) (hId : m1.taskID = m2.taskID) : m1 = m2 := by
  have hf1 := find_unique_of_pairwise hOrd h1
  have hf2 := find_unique_of_pairwise hOrd h2
  rw [hId] at hf1; rw [hf1] at hf2; exact Option.some.inj hf2

theorem noWithdrawnInLanded_iff {r : RemoteTarget} {ms : List MemberSlot} :
    noWithdrawnInLanded r ms = true ↔
      ∀ p ∈ r.landedRoster, ∀ m ∈ ms, m.taskID = p.1 → m.card.col ≠ 5 := by
  unfold noWithdrawnInLanded
  simp only [List.all_eq_true, Bool.not_eq_true', Bool.and_eq_false_iff, beq_eq_false_iff_ne]
  constructor
  · intro h p hp m hm hId h5; rcases h p hp m hm with hNe | hNe5 <;> contradiction
  · intro h p hp m hm; by_cases hId : m.taskID = p.1
    · exact .inr (h p hp m hm hId)
    · exact .inl hId

theorem noWithdrawnInLanded_attachReceipts (r : RemoteTarget) (tgen : Nat)
    (cmap : Nat → Option Nat) (ms : List MemberSlot) :
    noWithdrawnInLanded r (attachReceipts tgen cmap ms) = noWithdrawnInLanded r ms := by
  unfold noWithdrawnInLanded attachReceipts
  congr 1; funext p; rw [List.all_map]; congr 1; funext m; dsimp; split <;> rfl

theorem remoteRosterClean_extract {r : RemoteTarget} {ms : List MemberSlot}
    (h : remoteRosterClean r ms = true) :
    r.reviewed = true ∧ r.lastRoster = rosterPairs ms ∧ noWithdrawnInLanded r ms = true := by
  unfold remoteRosterClean at h; simp only [Bool.and_eq_true, beq_iff_eq] at h
  exact ⟨h.1.1, h.1.2, h.2⟩

theorem mem_rosterPairs_iff {ms : List MemberSlot} {tid g : Nat} :
    (tid, g) ∈ rosterPairs ms ↔
      ∃ m ∈ ms, standingReviewSlot m = true ∧ m.taskID = tid ∧ m.claim.gen = g := by
  unfold rosterPairs; rw [List.mem_filterMap]; constructor
  · rintro ⟨m, hm, hOpt⟩
    by_cases hS : standingReviewSlot m = true
    · simp only [hS, ↓reduceIte, Option.some.injEq, Prod.mk.injEq] at hOpt
      exact ⟨m, hm, hS, hOpt.1, hOpt.2⟩
    · simp [hS] at hOpt
  · rintro ⟨m, hm, hS, rfl, rfl⟩; exact ⟨m, hm, by simp [hS]⟩

theorem rosterMemberMap_of_mem_rosterPairs {ms : List MemberSlot}
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) {tid g : Nat}
    (hMem : (tid, g) ∈ rosterPairs ms) :
    rosterMemberMap ms tid = some g := by
  obtain ⟨m, hm, hS, rfl, rfl⟩ := mem_rosterPairs_iff.mp hMem
  unfold rosterMemberMap; rw [find_unique_of_pairwise hOrd hm]; simp [hS]

theorem rosterPairs_attachReceipts (tgen : Nat) (f : Nat → Option Nat) (ms : List MemberSlot) :
    rosterPairs (attachReceipts tgen f ms) = rosterPairs ms := by
  unfold rosterPairs attachReceipts; rw [List.filterMap_map]
  congr 1; funext m; dsimp only [Function.comp_def]; split <;> rfl

theorem multi_takeover_step_preserves_intent {s t : MultiState} (h : MultiTakeoverStep s t) :
    goals s = goals t ∧ s.members.map (·.taskID) = t.members.map (·.taskID) ∧ s.bounds = t.bounds := by
  cases h with
  | advanceToTodo hGet _ _ | claimMember _ hGet _ _ _
  | editSpec _ hGet _ _ | submitMember _ _ hGet _ _ _ _ _ _ _ | republishMember _ _ hGet _ _ _ _ _ _ _
  | archiveCancelMember _ hGet _ _ _ _ _ _ | withdrawAfterReserve _ hGet _ _ _ _ _ _ _ _
  | expireMember hGet _ | renewMember _ _ hGet _ | releaseMember _ _ hGet _
  | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _
  | reclaimMember _ _ _ _ hGet _ _ _ | prepareWrap hGet _ _ _ _ _
  | endWrap _ _ hGet _ | acceptWrap _ _ hGet _ _ _ _
  | finishMember _ _ _ hGet _ _ _ _ _ _ _ _ _ _ =>
    exact ⟨by simp only [MultiTakeoverModel.goals, setSlot]; apply Eq.symm; apply setSlot_map_eq _ _ _ _ (·.goal) hGet; rfl,
      by simp only [setSlot]; apply Eq.symm; apply setSlot_map_eq _ _ _ _ (·.taskID) hGet; rfl, rfl⟩
  | confirmTarget _ _ _ _ _ _ _ _ _ _ _ =>
    exact ⟨(attachReceipts_map_goal _ _ _).symm, (attachReceipts_map_taskID _ _ _).symm, rfl⟩
  | _ => exact ⟨rfl, rfl, rfl⟩

theorem multi_takeover_preserves_intent {s t : MultiState} (p : Path MultiTakeoverStep s t) :
    goals s = goals t ∧ s.members.map (·.taskID) = t.members.map (·.taskID) ∧ s.bounds = t.bounds := by
  induction p with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e _ ih =>
    obtain ⟨h1, h2, h3⟩ := multi_takeover_step_preserves_intent e
    exact ⟨h1.trans ih.1, h2.trans ih.2.1, h3.trans ih.2.2⟩

structure SlotInv (s : MultiState) (m : MemberSlot) : Prop where
  inGroupTrue : m.inGroup = true
  colBound : m.card.col < 6
  claimStBound : m.claim.st < 6 ∧ m.claim.st ≠ 1 ∧ m.claim.st ≠ 5
  claimGenBound : m.claim.gen ≤ s.bounds.maxClaimGen
  heldSync : m.claim.held = decide (m.card.col = 2 ∨ m.card.col = 3)
  unclaimedCol : m.claim.st = 0 → m.claim.held = false ∧ (m.card.col ≤ 1 ∨ m.card.col = 5)
  heldGenPos : m.claim.held = true → 1 ≤ m.claim.gen
  revPos : 1 ≤ m.cardRev
  dpBound : m.dispatch.ph < 7 ∧ m.dispatch.kd < 3 ∧
    m.dispatch.round ≤ s.bounds.maxRound ∧ m.dispatch.epoch ≤ s.bounds.maxEpoch
  dpBoundOpen : m.dispatch.bound = true →
    (m.dispatch.ph = 1 ∨ m.dispatch.ph = 3) ∧ m.dispatch.kd = 2 ∧ m.dispatch.rel = false ∧
    m.dispatch.round ≠ 0 ∧ m.dispatch.epoch ≠ 0
  nonArchivedProps : m.card.col ≠ 5 → m.card.exc = false ∧ m.archivedRecord = none
  archivedProps : m.card.col = 5 →
    m.goal = .cancel ∧ m.card.exc = true ∧ m.claim.held = false ∧
    m.archivedRecord = some cancelledRecord ∧ m.receiptGen = none ∧ m.receiptMemberGen = none
  cancelProps : m.goal = .cancel → m.card.col ≠ 4
  deliverProps : m.goal = .deliver →
    m.card.col ≠ 5 ∧
    (m.card.col = 4 → m.claim.held = false ∧ m.dispatch.bound = false ∧ m.dispatch.rcmp = true ∧
      m.dispatch.settled = true ∧ m.doneResult = some .completed ∧
      ∃ rg ce, HasCurrentReceipt s m rg ce)

structure MultiInv (s : MultiState) : Prop where
  idsOrdered : (s.members.map (·.taskID)).Pairwise (· < ·)
  remoteMatch : s.remote.advances = s.remote.ref ∧ (s.remote.reviewed = true ↔ 0 < s.remote.ref) ∧
    (s.remote.ref = 0 → s.remote.landedRoster = [])
  inFlightValid : ∀ a ∈ s.inFlightPushes,
    1 ≤ a.execGen ∧ a.execGen ≤ s.target.gen ∧ a.authGen ≤ s.coord.gen ∧
    a.expectedRef ≤ s.remote.ref ∧ a.targetRef = a.expectedRef + 1
  coordValid : s.coord.st < 5 ∧ s.coord.st ≠ 4 ∧ s.coord.gen ≤ s.bounds.maxCoordGen
  targetValid : s.target.st < 5 ∧ s.target.st ≠ 4 ∧ s.target.ph < 6 ∧ s.target.pu < 4 ∧
    s.target.gen ≤ s.bounds.maxTargetGen ∧ s.target.rev ≤ s.bounds.maxTargetRev ∧
    s.target.au ≤ s.bounds.maxCoordGen ∧
    (s.target.st = 1 → s.target.gen ≠ 0 ∧ s.target.rev ≠ 0 ∧ s.target.pu = 3 ∧
      (s.target.ph = 1 ∨ s.target.ph = 2) ∧ (s.target.ct = true → s.remote.reviewed = true) ∧
      s.reservedRef ≤ s.remote.ref)
  committedValid : ∀ g ce, s.committedExecs g = some ce →
    g ≠ 0 ∧ g ≤ s.target.gen ∧ (s.target.st = 1 → g < s.target.gen) ∧
    ce.record.gen = g ∧ ce.record.ph = 3 ∧ ce.record.st = 3 ∧ ce.record.pu = 3 ∧
    ce.record.ob = true
  membersValid : ∀ m ∈ s.members, SlotInv s m

private theorem initSlots_ids (gs : List Goal) (startID : Nat) :
    ((initSlots gs startID).map (·.taskID)).Pairwise (· < ·) ∧
    ∀ tid ∈ (initSlots gs startID).map (·.taskID), startID ≤ tid := by
  induction gs generalizing startID with
  | nil => simp [initSlots]
  | cons g rest ih =>
    obtain ⟨hPw, hGe⟩ := ih (startID + 1)
    simp only [initSlots, List.zipIdx_cons, List.map_cons, initSlot, List.pairwise_cons] at hPw hGe ⊢
    refine ⟨⟨fun b hb => Nat.lt_of_lt_of_le (Nat.lt_succ_self startID) (hGe b hb), hPw⟩, fun tid htid => ?_⟩
    rcases List.mem_cons.mp htid with rfl | hIn
    · exact Nat.le_refl _
    · exact Nat.le_trans (Nat.le_succ _) (hGe tid hIn)

theorem initialState_inv (bounds : MultiBounds) (gs : List Goal) (startID : Nat := 1) :
    MultiInv (initialState bounds gs startID) := by
  refine ⟨(initSlots_ids gs startID).1, ⟨rfl, by simp [initialState], fun _ => rfl⟩,
    (fun _ h => by cases h), ⟨by simp [initialState], by simp [initialState], Nat.zero_le _⟩,
    ⟨by simp [initialState], by simp [initialState], by simp [initialState], by simp [initialState],
      Nat.zero_le _, Nat.zero_le _, Nat.zero_le _, (fun h => by simp [initialState] at h)⟩,
    (fun _ _ h => by simp [initialState] at h), ?_⟩
  intro m hm
  simp only [initialState, initSlots, List.mem_map] at hm
  obtain ⟨⟨g, id⟩, _, rfl⟩ := hm
  constructor <;> simp [initSlot]

private theorem slotInv_change_state {s s' : MultiState} {m : MemberSlot}
    (hInv : SlotInv s m) (hB : s'.bounds = s.bounds)
    (hComm : ∀ g ce, s.committedExecs g = some ce → s'.committedExecs g = some ce) :
    SlotInv s' m := by
  preserve_inv { hInv with
    claimGenBound := hB ▸ hInv.claimGenBound,
    dpBound := ⟨hInv.dpBound.1, hInv.dpBound.2.1, hB ▸ hInv.dpBound.2.2.1, hB ▸ hInv.dpBound.2.2.2⟩,
    deliverProps := (by
      intro hDel
      obtain ⟨hNot5, hDone⟩ := hInv.deliverProps hDel
      refine ⟨hNot5, fun hCol4 => ?_⟩
      obtain ⟨hH, hBnd, hRcmp, hSet, hDoneRes, rg, ce, hRec⟩ := hDone hCol4
      exact ⟨hH, hBnd, hRcmp, hSet, hDoneRes, rg, ce, hRec.1, hComm rg ce hRec.2.1, hRec.2.2⟩) }

private theorem setSlot_preserve_inv {s : MultiState} {idx : Nat} {m m' : MemberSlot}
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m) (hId : m'.taskID = m.taskID)
    (hSlot' : SlotInv s m') :
    MultiInv { s with members := setSlot s.members idx m' } := by
  preserve_inv { hInv with
    idsOrdered := (by rw [setSlot, setSlot_map_eq _ _ _ _ (·.taskID) hGet hId]; exact hInv.idsOrdered),
    membersValid := (by
      intro x hx
      rcases mem_setSlot_iff hx with rfl | hOld
      · exact slotInv_change_state hSlot' rfl (fun _ _ hx => hx)
      · exact slotInv_change_state (hInv.membersValid x hOld) rfl (fun _ _ hx => hx)) }

private theorem card_move_extract {x c' : CardLifecycle.Card} {to : Nat} {m : Bool}
    (h : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc x) ⟨"move", [enumV to, boolV m]⟩ =
      some (CardLifecycle.enc c')) :
    CardLifecycle.Table x.col to ∧ c' = ⟨to, true, x.dec, CardLifecycle.excludedAfter x to m⟩ := by
  unpack_step CardLifecycle.step_move using CardLifecycle.enc_inj at h with hTab
  exact ⟨hTab, rfl⟩

private theorem excludedAfter_false_of_lt5 {x : CardLifecycle.Card} {to : Nat}
    (hExc : x.exc = false) (hLt : to < 5) :
    CardLifecycle.excludedAfter x to true = false := by
  unfold CardLifecycle.excludedAfter
  simp [hExc, (show to ≠ 5 by omega), (show to ≠ 6 by omega)]

theorem mem_settleAttemptAt_iff {ps : List InFlightAttempt} {idx : Nat} {a : InFlightAttempt}
    (h : a ∈ settleAttemptAt ps idx) :
    a ∈ ps ∨ ∃ orig ∈ ps, a = { orig with settled := true } := by
  unfold settleAttemptAt at h
  cases hAt : ps[idx]? with
  | none => simp [hAt] at h; exact .inl h
  | some orig =>
    simp only [hAt] at h
    obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp h
    by_cases hIdx : i = idx
    · subst hIdx; rw [List.getElem_set_self hi]
      exact .inr ⟨orig, List.mem_of_getElem? hAt, rfl⟩
    · rw [List.getElem_set_ne (Ne.symm hIdx)]
      exact .inl (List.getElem_mem (by simpa using hi))

private theorem slotInv_archive_cancel {s : MultiState} {m : MemberSlot} {cl' : ServerClaim.Cl}
    (hM : SlotInv s m) (hCan : m.goal = .cancel) (hNe4 : m.card.col ≠ 4)
    (hCl : cl'.held = false ∧ cl'.st < 6 ∧ cl'.st ≠ 1 ∧ cl'.st ≠ 5 ∧ cl'.gen ≤ s.bounds.maxClaimGen) :
    SlotInv s { m with
      card := ⟨5, true, m.card.dec, CardLifecycle.excludedAfter m.card 5 true⟩
      claim := cl', archivedRecord := some cancelledRecord,
      receiptGen := none, receiptMemberGen := none } := by
  have hExc : CardLifecycle.excludedAfter m.card 5 true = true := by
    simp [CardLifecycle.excludedAfter, hNe4]
  preserve_inv { hM with
    colBound := by dsimp; omega,
    claimStBound := ⟨hCl.2.1, hCl.2.2.1, hCl.2.2.2.1⟩,
    claimGenBound := hCl.2.2.2.2,
    heldSync := by simp [hCl.1],
    unclaimedCol := fun _ => ⟨hCl.1, .inr rfl⟩,
    heldGenPos := fun hh => by simp [hCl.1] at hh,
    nonArchivedProps := fun hNe5 => absurd rfl hNe5,
    archivedProps := fun _ => ⟨hCan, hExc, hCl.1, rfl, rfl, rfl⟩,
    cancelProps := fun _ => by dsimp; omega,
    deliverProps := fun hDel => False.elim (by dsimp at hDel; rw [hCan] at hDel; cases hDel) }

private theorem slotInv_claim_bump {s : MultiState} {m : MemberSlot}
    (st : Nat) (live : Bool) (hSt : st < 6 ∧ st ≠ 1 ∧ st ≠ 5 ∧ st ≠ 0)
    (hM : SlotInv s m) (hHeld : m.claim.held = true) (hGen : m.claim.gen + 1 ≤ s.bounds.maxClaimGen) :
    SlotInv s { m with claim := ⟨m.claim.held, st, m.claim.gen + 1, live⟩, cycleBound := false } := by
  have hColNot4 : m.card.col ≠ 4 := fun h4 => by have := hM.heldSync; rw [h4] at this; simp [hHeld] at this
  have hColNot5 : m.card.col ≠ 5 := fun h5 => by have := hM.heldSync; rw [h5] at this; simp [hHeld] at this
  preserve_inv { hM with
    claimStBound := ⟨hSt.1, hSt.2.1, hSt.2.2.1⟩,
    claimGenBound := hGen,
    unclaimedCol := fun h0 => absurd h0 hSt.2.2.2,
    heldGenPos := fun _ => by dsimp; omega,
    archivedProps := fun h5 => absurd h5 hColNot5,
    deliverProps := fun hDel => ⟨(hM.deliverProps hDel).1, fun h4 => absurd h4 hColNot4⟩ }

private theorem multiInv_reserve {s : MultiState} {it' : ServerIntegration.It}
    {g r ag : Nat} {t1 t2 contained : Bool} (u : Option UploadSession) (hInv : MultiInv s)
    (hCont : contained = remoteRosterClean s.remote s.members)
    (hClaim : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"claim", [natV g, natV r, boolV t1, boolV t2, boolV false, boolV true, boolV true,
        natV ag, enumV 3, boolV contained]⟩ = some (ServerIntegration.enc it')) :
    MultiInv { s with
      upload := u, target := it', reservedRef := s.remote.ref,
      reservedMembers := rosterMemberMap s.members } := by
  unpack_step ServerIntegration.step_claim using ServerIntegration.enc_inj at hClaim with hCond
  simp only [MultiBounds.targetParams] at hCond
  preserve_inv { hInv with
    inFlightValid := (fun a ha => let h := hInv.inFlightValid a ha; ⟨h.1, Nat.le_succ_of_le h.2.1, h.2.2⟩),
    targetValid := ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega, by dsimp; omega,
      hCond.2.2.2.2.1, hCond.2.2.2.2.2.1, hCond.2.2.1,
      fun _ => ⟨by dsimp; omega, by dsimp; omega, rfl, .inl rfl,
        fun hct => (remoteRosterClean_extract (hCont.symm.trans hct)).1, Nat.le_refl _⟩⟩,
    committedValid := (by
      intro g ce hce
      obtain ⟨hg0, hg1, _, hrg, hph, hst, hpu, hob⟩ := hInv.committedValid g ce hce
      exact ⟨hg0, by dsimp; omega, fun _ => by dsimp; omega, hrg, hph, hst, hpu, hob⟩),
    membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

theorem step_preserves_inv {s t : MultiState} (h : MultiTakeoverStep s t) (hInv : MultiInv s) :
    MultiInv t := by
  cases h with
  | @advanceToTodo idx m c' hGet hCol hMove =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hNA := hM.nonArchivedProps (by omega)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        colBound := by dsimp; omega,
        heldSync := by simpa [hCol] using hM.heldSync,
        unclaimedCol := fun _ => ⟨by simpa [hCol] using hM.heldSync, .inl (by dsimp; omega)⟩,
        nonArchivedProps := fun _ => ⟨excludedAfter_false_of_lt5 hNA.1 (by omega), hNA.2⟩,
        archivedProps := fun h5 => by dsimp at h5; omega,
        cancelProps := fun _ => by dsimp; omega,
        deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ })

  | @claimMember idx m c' cl' publish hGet hCol hMove hClaim =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    unpack_step ServerClaim.step_claim using ServerClaim.enc_inj at hClaim with hCond
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hNA := hM.nonArchivedProps (by omega)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        colBound := by dsimp; omega,
        claimStBound := ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩,
        claimGenBound := hCond.2.2,
        heldSync := rfl,
        unclaimedCol := fun h0 => by dsimp at h0; omega,
        heldGenPos := fun _ => by dsimp; omega,
        revPos := by dsimp; split <;> have := hM.revPos <;> omega,
        nonArchivedProps := fun _ => ⟨excludedAfter_false_of_lt5 hNA.1 (by omega), hNA.2⟩,
        archivedProps := fun h5 => by dsimp at h5; omega,
        cancelProps := fun _ => by dsimp; omega,
        deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ })

  | @submitMember idx m c' dl' _ _ hGet hCol _ _ _ hMove _ _ =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hHeldTrue : m.claim.held = true := by simpa [hCol] using hM.heldSync
    have hNA := hM.nonArchivedProps (by omega)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        colBound := by dsimp; omega,
        heldSync := by simpa [hCol] using hM.heldSync,
        unclaimedCol := fun h0 => absurd ((hM.unclaimedCol h0).1.symm.trans hHeldTrue) (by decide),
        revPos := by dsimp; omega,
        nonArchivedProps := fun _ => ⟨excludedAfter_false_of_lt5 hNA.1 (by omega), hNA.2⟩,
        archivedProps := fun h5 => by dsimp at h5; omega,
        cancelProps := fun _ => by dsimp; omega,
        deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ })

  | @editSpec idx m q hGet hCol _ =>
    have inv := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have kept := setSlot_preserve_inv (m' := q.apply m) hInv hGet rfl
      { inv with revPos := Nat.succ_pos _, deliverProps := fun _ =>
          ⟨by change m.card.col ≠ 5; omega, fun h => by change m.card.col = 4 at h; omega⟩ }
    exact { kept with membersValid := fun a ha => slotInv_change_state (kept.membersValid a ha) rfl (fun _ _ h => h) }

  | @republishMember idx m dl' _ _ hGet _ hCol _ _ _ _ _ =>
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        revPos := by dsimp; omega,
        deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ })

  | @archiveCancelMember idx m c' cl' rec hGet hCan hCol hGuard _ hMove hClaim =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    obtain ⟨rfl, _⟩ := cancelEvidenceGuard_extract hGuard
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hCl : cl'.held = false ∧ cl'.st < 6 ∧ cl'.st ≠ 1 ∧ cl'.st ≠ 5 ∧ cl'.gen ≤ s.bounds.maxClaimGen := by
      rcases hClaim with ⟨hH, rfl⟩ | ⟨_, hLeave⟩
      · exact ⟨hH, hM.claimStBound.1, hM.claimStBound.2.1, hM.claimStBound.2.2, hM.claimGenBound⟩
      · unpack_step ServerClaim.step_leave using ServerClaim.enc_inj at hLeave
        refine ⟨rfl, ?_, ?_, ?_, hM.claimGenBound⟩ <;> (dsimp; split <;> omega)
    exact setSlot_preserve_inv hInv hGet rfl (slotInv_archive_cancel hM hCan (by omega) hCl)

  | @withdrawAfterReserve idx m c' cl' rec hGet hCan hCol _ _ hGuard _ hMove hLeave =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    obtain ⟨rfl, _⟩ := cancelEvidenceGuard_extract hGuard
    unpack_step ServerClaim.step_leave using ServerClaim.enc_inj at hLeave
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl (slotInv_archive_cancel hM hCan (by omega)
      ⟨rfl, by dsimp; split <;> omega, by dsimp; split <;> omega, by dsimp; split <;> omega, hM.claimGenBound⟩)

  | @expireMember idx m cl' hGet hExp =>
    unpack_step ServerClaim.step_expire using ServerClaim.enc_inj at hExp
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl (by preserve_inv { hM with })

  | @renewMember idx m cl' _ _ hGet hRen =>
    unpack_step ServerClaim.step_renew using ServerClaim.enc_inj at hRen
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl (by preserve_inv { hM with })

  | @releaseMember idx m cl' _ _ hGet hRel =>
    unpack_step ServerClaim.step_release using ServerClaim.enc_inj at hRel
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        claimStBound := ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩,
        unclaimedCol := fun h0 => by dsimp at h0; omega })

  | @auditMember idx m cl' _ hGet hAud =>
    unpack_step ServerClaim.step_audit using ServerClaim.enc_inj at hAud with hCond
    exact setSlot_preserve_inv hInv hGet rfl
      (slotInv_claim_bump 4 false (by omega) (hInv.membersValid _ (List.mem_of_getElem? hGet)) hCond.2.1 hCond.2.2.2.2.2.2)

  | @takeoverMember idx m cl' _ _ _ _ hGet hTk =>
    unpack_step ServerClaim.step_takeover using ServerClaim.enc_inj at hTk with hCond
    exact setSlot_preserve_inv hInv hGet rfl
      (slotInv_claim_bump 2 true (by omega) (hInv.membersValid _ (List.mem_of_getElem? hGet)) hCond.2.2.2.1 hCond.2.2.2.2.2.2.2)

  | @reclaimMember idx m c' cl' _ _ _ _ hGet hCol hMove hTk =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    unpack_step ServerClaim.step_takeover using ServerClaim.enc_inj at hTk with hCond
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hNA := hM.nonArchivedProps (by omega)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        colBound := by dsimp; omega,
        claimStBound := ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩,
        claimGenBound := hCond.2.2.2.2.2.2.2,
        heldSync := by simpa [hCol] using hM.heldSync,
        unclaimedCol := fun h0 => by dsimp at h0; omega,
        heldGenPos := fun _ => by dsimp; omega,
        nonArchivedProps := fun _ => ⟨excludedAfter_false_of_lt5 hNA.1 (by omega), hNA.2⟩,
        archivedProps := fun h5 => by dsimp at h5; omega,
        cancelProps := fun _ => by dsimp; omega,
        deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ })

  | sealReview _ _ _ | startPagedUpload _ _ _ _ _ _ _ _ | storeUploadPart _ _ _ _
  | repeatUploadPart _ _ _ _ | expireUpload _ _ | refreshUpload _ _ _ | abortUpload _ =>
    preserve_inv { hInv with membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | claimCoord _ _ _ hClaim =>
    rw [ServerGroupLease.step_claim] at hClaim
    simp only [Bool.false_eq_true, ↓reduceIte] at hClaim
    split at hClaim
    · rename_i hCond
      have hEq := (ServerGroupLease.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      preserve_inv { hInv with
        inFlightValid := (fun a ha => let h := hInv.inFlightValid a ha; ⟨h.1, h.2.1, Nat.le_succ_of_le h.2.2.1, h.2.2.2⟩),
        coordValid := ⟨by dsimp; omega, by dsimp; omega, hCond.2.2.2.2.2.2.2⟩,
        membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }
    · cases hClaim

  | renewCoord _ _ hRen =>
    unpack_step ServerGroupLease.step_renew using ServerGroupLease.enc_inj at hRen
    preserve_inv { hInv with membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | expireCoord hExp =>
    unpack_step ServerGroupLease.step_expire using ServerGroupLease.enc_inj at hExp
    preserve_inv { hInv with membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | stopCoord _ _ hObs =>
    unpack_step ServerGroupLease.step_observe using ServerGroupLease.enc_inj at hObs
    preserve_inv { hInv with
      coordValid := ⟨by dsimp; omega, by dsimp; omega, hInv.coordValid.2.2⟩,
      membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | releaseCoord _ _ hRel =>
    unpack_step ServerGroupLease.step_release using ServerGroupLease.enc_inj at hRel
    preserve_inv { hInv with
      coordValid := ⟨by dsimp; omega, by dsimp; omega, hInv.coordValid.2.2⟩,
      membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | reserveDirect _ _ _ _ _ _ _ _ _ _ hCont _ _ hClaim =>
    exact multiInv_reserve s.upload hInv hCont hClaim

  | reserveFromUpload _ _ _ _ _ _ _ _ _ _ _ _ _ _ hCont _ _ hClaim =>
    exact multiInv_reserve none hInv hCont hClaim

  | renewTarget _ _ _ _ hRen =>
    unpack_step ServerIntegration.step_renew using ServerIntegration.enc_inj at hRen
    preserve_inv { hInv with membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | expireTarget hExp =>
    unpack_step ServerIntegration.step_expire using ServerIntegration.enc_inj at hExp
    preserve_inv { hInv with membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | releaseTarget _ _ _ _ _ hRel =>
    unpack_step ServerIntegration.step_release using ServerIntegration.enc_inj at hRel with hCond
    simp only [MultiBounds.targetParams] at hCond
    preserve_inv { hInv with
      targetValid := ⟨by dsimp; omega, by dsimp; omega, by dsimp; split <;> omega, hInv.targetValid.2.2.2.1,
        hInv.targetValid.2.2.2.2.1, hCond.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1, fun h1 => by dsimp at h1; omega⟩,
      committedValid := (by
        intro g ce hce; obtain ⟨hg0, hg1, _, rest⟩ := hInv.committedValid g ce hce
        exact ⟨hg0, hg1, fun h1 => by dsimp at h1; omega, rest⟩),
      membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | recordPushIntent _ _ ag _ _ hCoord hGuard hPush =>
    unpack_step ServerIntegration.step_pushing using ServerIntegration.enc_inj at hPush with hCond
    simp only [MultiBounds.targetParams] at hCond
    have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
    have hCtF : s.target.ct = false := hCond.2.2.2.2.2.2.2.2.2.2.1
    have hTv := hInv.targetValid.2.2.2.2.2.2.2 hSt1
    have hResLe : s.reservedRef ≤ s.remote.ref := hTv.2.2.2.2.2
    have hGenPos : 1 ≤ s.target.gen := Nat.pos_of_ne_zero hTv.1
    unpack_step ServerGroupLease.step_standing using ServerGroupLease.enc_inj at hCoord with hc
    unpack_step ServerIntegration.step_guard using ServerIntegration.enc_inj at hGuard with hg
    have hAuLe : s.target.au ≤ s.coord.gen := by
      simp [ServerIntegration.Owner, ServerIntegration.Actor] at hg; have := hc.2.2; omega
    preserve_inv { hInv with
      inFlightValid := (by
        intro a ha
        rcases List.mem_append.mp ha with hOld | hNew
        · exact hInv.inFlightValid a hOld
        · simp only [List.mem_singleton] at hNew; subst hNew
          exact ⟨hGenPos, Nat.le_refl _, hAuLe, hResLe, rfl⟩),
      targetValid := ⟨hInv.targetValid.1, hInv.targetValid.2.1, by dsimp; omega, hInv.targetValid.2.2.2.1,
        hInv.targetValid.2.2.2.2.1, hCond.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1,
        fun _ => ⟨hTv.1, by dsimp; omega, hTv.2.2.1, .inr rfl, fun hct => absurd hct (by dsimp; simp [hCtF]), hResLe⟩⟩,
      membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | @applyCurrentPush idx att hGet _ _ _ | @applyRacedPush idx att hGet _ _ =>
    have hTgtSucc : att.targetRef = att.expectedRef + 1 := (hInv.inFlightValid att (List.mem_of_getElem? hGet)).2.2.2.2
    let rem' := applyRemoteCAS s.remote att.expectedRef att.targetRef att.execGen att.roster
    have hRefLe : s.remote.ref ≤ rem'.ref := by
      dsimp only [rem', applyRemoteCAS]; split
      · rename_i hEq; simp only [beq_iff_eq] at hEq; dsimp; omega
      · exact Nat.le_refl _
    have hRem : rem'.advances = rem'.ref ∧ (rem'.reviewed = true ↔ 0 < rem'.ref) ∧ (rem'.ref = 0 → rem'.landedRoster = []) := by
      dsimp only [rem', applyRemoteCAS]; split
      · rename_i hEq; simp only [beq_iff_eq] at hEq
        exact ⟨by have := hInv.remoteMatch.1; dsimp; omega, by simp [hTgtSucc], fun h0 => by dsimp at h0; omega⟩
      · exact hInv.remoteMatch
    have hRevImp : s.remote.reviewed = true → rem'.reviewed = true := fun hr => by
      dsimp only [rem', applyRemoteCAS]; split <;> simp [hr]
    preserve_inv { hInv with
      remoteMatch := hRem,
      inFlightValid := (by
        intro a ha
        have liftAtt : ∀ orig ∈ s.inFlightPushes, 1 ≤ orig.execGen ∧ orig.execGen ≤ s.target.gen ∧
            orig.authGen ≤ s.coord.gen ∧ orig.expectedRef ≤ rem'.ref ∧ orig.targetRef = orig.expectedRef + 1 :=
          fun orig hOrig => let ho := hInv.inFlightValid orig hOrig
            ⟨ho.1, ho.2.1, ho.2.2.1, Nat.le_trans ho.2.2.2.1 hRefLe, ho.2.2.2.2⟩
        rcases mem_settleAttemptAt_iff ha with hOld | ⟨orig, hOrig, rfl⟩
        · exact liftAtt a hOld
        · exact liftAtt orig hOrig),
      targetValid := ⟨hInv.targetValid.1, hInv.targetValid.2.1, hInv.targetValid.2.2.1, hInv.targetValid.2.2.2.1,
        hInv.targetValid.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1,
        fun h1 => let tv := hInv.targetValid.2.2.2.2.2.2.2 h1
          ⟨tv.1, tv.2.1, tv.2.2.1, tv.2.2.2.1, fun hct => hRevImp (tv.2.2.2.2.1 hct), Nat.le_trans tv.2.2.2.2.2 hRefLe⟩⟩,
      membersValid := fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx) }

  | confirmTarget _ _ _ _ _ _ _ _ _ _ hConf =>
    unpack_step ServerIntegration.step_confirm using ServerIntegration.enc_inj at hConf with hCond
    simp only [MultiBounds.targetParams] at hCond
    have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
    have hTv := hInv.targetValid.2.2.2.2.2.2.2 hSt1
    let confirmed := confirmMemberMap s.reservedMembers s.members
    have hCommPres : ∀ g ce, s.committedExecs g = some ce →
        (if g == s.target.gen then some ⟨{ s.target with st := 3, ph := 3, live := false, rev := s.target.rev + 1, ob := true }, confirmed⟩ else s.committedExecs g) = some ce := by
      intro g ce hce
      have hLt : g < s.target.gen := (hInv.committedValid g ce hce).2.2.1 hSt1
      simp [Nat.ne_of_lt hLt, hce]
    preserve_inv { hInv with
      idsOrdered := (by rw [attachReceipts_map_taskID]; exact hInv.idsOrdered),
      targetValid := ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega, hInv.targetValid.2.2.2.1,
        hInv.targetValid.2.2.2.2.1, hCond.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1, fun h1 => by dsimp at h1; omega⟩,
      committedValid := (by
        intro g ce hce
        by_cases hEqG : g = s.target.gen
        · subst hEqG; simp only [beq_self_eq_true, ↓reduceIte, Option.some.injEq] at hce; subst hce
          exact ⟨hTv.1, Nat.le_refl _, fun h1 => by dsimp at h1; omega, rfl, rfl, rfl, hTv.2.2.1, rfl⟩
        · simp only [beq_eq_false_iff_ne.mpr hEqG, Bool.false_eq_true, ↓reduceIte] at hce
          obtain ⟨hg0, hg1, _, rest⟩ := hInv.committedValid g ce hce
          exact ⟨hg0, hg1, fun h1 => by dsimp at h1; omega, rest⟩),
      membersValid := (by
        intro x hx; simp only [attachReceipts, List.mem_map] at hx; obtain ⟨m, hm, rfl⟩ := hx
        have hM := hInv.membersValid m hm
        by_cases hC : (standingReviewSlot m && (confirmMemberMap s.reservedMembers s.members m.taskID == some m.claim.gen)) = true
        · simp only [hC, ↓reduceIte]
          have hCol3 : m.card.col = 3 := (standingReviewSlot_extract ((Bool.and_eq_true _ _).mp hC).1).1
          preserve_inv { hM with
            archivedProps := fun h5 => by dsimp at h5; omega,
            deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ }
        · simp only [Bool.not_eq_true] at hC; simp only [hC, Bool.false_eq_true, ↓reduceIte]
          exact slotInv_change_state hM rfl hCommPres) }

  | @prepareWrap idx m _ _ dp' hGet hCol _ _ _ hPrep =>
    rw [Dispatch.step_prepare] at hPrep
    cases hB : m.dispatch.bound <;> simp only [hB, Bool.false_eq_true, ↓reduceIte] at hPrep <;>
    · split at hPrep
      · rename_i hCond
        have hEq := (Dispatch.enc_inj (Option.some.inj hPrep)).symm; subst hEq
        simp only [MultiBounds.dispatchParams] at hCond
        have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
        exact setSlot_preserve_inv hInv hGet rfl (by
          preserve_inv { hM with
            dpBound := ⟨by dsimp; omega, by dsimp; omega, hCond.2.2.2.2.2.2.1, hCond.2.2.2.2.2.2.2⟩,
            dpBoundOpen := fun _ => ⟨.inl rfl, rfl, rfl, by dsimp; omega, by dsimp; omega⟩,
            deliverProps := fun hDel => ⟨(hM.deliverProps hDel).1, fun h4 => by dsimp at h4; omega⟩ })
      · cases hPrep

  | @endWrap idx m dp' _ _ hGet hEnd =>
    unpack_step Dispatch.step_end using Dispatch.enc_inj at hEnd with hCond
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hBnd : m.dispatch.bound = true := hCond.2.2.2.1.1
    have hColNot4 : m.card.col ≠ 4 := fun h4 => by
      cases hG : m.goal with
      | cancel => exact hM.cancelProps hG h4
      | deliver => have hB := (hM.deliverProps hG).2 h4; rw [hBnd] at hB; exact Bool.noConfusion hB.2.1
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        dpBound := ⟨by dsimp; split <;> omega, hM.dpBound.2.1, hM.dpBound.2.2.1, hM.dpBound.2.2.2⟩,
        dpBoundOpen := (fun hF => by dsimp at hF; cases hF),
        deliverProps := fun hDel => ⟨(hM.deliverProps hDel).1, fun h4 => absurd h4 hColNot4⟩ })

  | @acceptWrap idx m dp' c' _ _ hGet hCol _ hAcc hMove =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    unpack_step Dispatch.step_accept using Dispatch.enc_inj at hAcc with hCond
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hOpen := hM.dpBoundOpen hCond.2.2.1.1
    have hHeldTrue : m.claim.held = true := by simpa [hCol] using hM.heldSync
    have hNA := hM.nonArchivedProps (by omega)
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        colBound := by dsimp; omega,
        heldSync := by simpa [hCol] using hM.heldSync,
        unclaimedCol := fun h0 => absurd ((hM.unclaimedCol h0).1.symm.trans hHeldTrue) (by decide),
        dpBound := ⟨by dsimp; split; omega; exact hM.dpBound.1, hM.dpBound.2.1, hM.dpBound.2.2.1, hM.dpBound.2.2.2⟩,
        dpBoundOpen := fun _ => ⟨by dsimp; split; exact .inr rfl; exact hOpen.1, hOpen.2.1, hOpen.2.2.1, hOpen.2.2.2.1, hOpen.2.2.2.2⟩,
        nonArchivedProps := fun _ => ⟨excludedAfter_false_of_lt5 hNA.1 (by omega), hNA.2⟩,
        archivedProps := fun h5 => by dsimp at h5; omega,
        cancelProps := fun _ => by dsimp; omega,
        deliverProps := fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩ })

  | @finishMember idx m rg ce dp1 dp2 cl' c' _ _ res hGet hCol hRec _ hDoneRes _ _ hDpComp hDpSet hLeave hMove =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    have hDoneEx := doneResult_extract hCol hDoneRes
    unpack_step Dispatch.step_complete using Dispatch.enc_inj at hDpComp
    unpack_step Dispatch.step_settle using Dispatch.enc_inj at hDpSet
    unpack_step ServerClaim.step_leave using ServerClaim.enc_inj at hLeave with hLCond
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hRecEx := hasCurrentReceipt_extract hRec
    have hDel : m.goal = .deliver := hRecEx.1
    have hNA := hM.nonArchivedProps (by omega)
    have hStNe0 : m.claim.st ≠ 0 := fun h0 => by have := (hM.unclaimedCol h0).1; rw [hLCond.2.2.1] at this; cases this
    exact setSlot_preserve_inv hInv hGet rfl (by
      preserve_inv { hM with
        colBound := by dsimp; omega,
        claimStBound := ⟨by dsimp; split <;> omega, by dsimp; split <;> omega, by dsimp; split <;> omega⟩,
        heldSync := rfl,
        unclaimedCol := fun h0 => by dsimp at h0; split at h0 <;> omega,
        heldGenPos := (fun hh => by dsimp at hh; cases hh),
        dpBound := ⟨by dsimp; omega, hM.dpBound.2.1, hM.dpBound.2.2.1, hM.dpBound.2.2.2⟩,
        dpBoundOpen := (fun hF => by dsimp at hF; cases hF),
        nonArchivedProps := fun _ => ⟨excludedAfter_false_of_lt5 hNA.1 (by omega), hNA.2⟩,
        archivedProps := fun h5 => by dsimp at h5; omega,
        cancelProps := fun hCan => False.elim (by dsimp at hCan; rw [hDel] at hCan; cases hCan),
        deliverProps := (fun _ => ⟨by dsimp; omega, fun _ => ⟨rfl, rfl, rfl, rfl,
          congrArg some hDoneEx.2, rg, ce,
          ⟨hRecEx.2.2.1, hRec.2.1, hRec.2.2.1, by
            rw [memberAccepts_receiptMember_iff]
            exact ⟨by simp [hRecEx.2.2.2.2.2.2.1, hRecEx.2.2.2.2.2.2.2.1,
                hRecEx.2.2.2.2.2.2.2.2.1, hRecEx.2.2.2.2.2.2.2.2.2.1],
              by simp [hDel], by simp [hRecEx.2.2.2.2.2.2.2.2.2.2]⟩,
            by
              rw [completionAccepts_receiptMember_iff]
              exact ⟨by simp [hRecEx.2.2.2.2.2.2.2.2.2.2], by simp [hRecEx.2.2.2.1],
                by simp [hRecEx.2.2.2.2.2.2.2.2.2.1, hRecEx.2.2.1, hRecEx.2.2.2.2.2.1]⟩⟩⟩⟩) })

theorem path_preserves_inv {s t : MultiState} (p : Path MultiTakeoverStep s t) (hInv : MultiInv s) :
    MultiInv t := by
  induction p with
  | nil => exact hInv
  | cons e _ ih => exact ih (step_preserves_inv e hInv)

end KanderFormal.Proofs.MultiTakeoverProgress

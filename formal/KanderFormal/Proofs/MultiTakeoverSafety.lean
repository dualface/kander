import KanderFormal.Proofs.MultiTakeoverModel

/-! Safety invariants, intent preservation, generation/revision monotonicity,
single-authority exclusion, immutable committed execution history, and
at-most-once remote target advancement across arbitrary finite rosters and
arbitrary finite interleaved takeovers. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

/-! ## Helper lemmas on `setSlot`, `attachReceipts`, and `find?` -/

theorem setSlot_map_eq {α β : Type} (xs : List α) (idx : Nat) (x x' : α) (f : α → β)
    (hGet : xs[idx]? = some x) (hEq : f x' = f x) :
    (xs.set idx x').map f = xs.map f := by
  have hVal : xs[idx]'(List.getElem?_eq_some_iff.mp hGet).1 = x :=
    (List.getElem?_eq_some_iff.mp hGet).2
  apply List.ext_getElem
  · simp
  · intro i hi1 hi2
    by_cases hIdx : i = idx
    · subst hIdx; simp [hEq, hVal]
    · simp [List.getElem_set_ne (Ne.symm hIdx)]

theorem mem_setSlot_iff {xs : List MemberSlot} {idx : Nat} {m' x : MemberSlot}
    (hMem : x ∈ xs.set idx m') : x = m' ∨ x ∈ xs := by
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hMem
  have hi' : i < xs.length := by simpa using hi
  by_cases hIdx : i = idx
  · subst hIdx; left; exact List.getElem_set_self hi
  · right; rw [List.getElem_set_ne (Ne.symm hIdx)]; exact List.getElem_mem hi'

theorem attachReceipts_map_goal (tgen : Nat) (f : Nat → Option Nat) (ms : List MemberSlot) :
    (attachReceipts tgen f ms).map (·.goal) = ms.map (·.goal) := by
  unfold attachReceipts
  rw [List.map_map]
  apply List.map_congr_left
  intro a _
  simp only [Function.comp_def]
  split <;> rfl

theorem attachReceipts_map_taskID (tgen : Nat) (f : Nat → Option Nat) (ms : List MemberSlot) :
    (attachReceipts tgen f ms).map (·.taskID) = ms.map (·.taskID) := by
  unfold attachReceipts
  rw [List.map_map]
  apply List.map_congr_left
  intro a _
  simp only [Function.comp_def]
  split <;> rfl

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
      have hNe : (a.taskID == m.taskID) = false := by simp [Nat.ne_of_lt hLt]
      simp [hNe, ih hOrd.2 hIn]

/-! ## Intent preservation -/

theorem multi_takeover_step_preserves_intent {s t : MultiState} (h : MultiTakeoverStep s t) :
    goals s = goals t ∧ s.members.map (·.taskID) = t.members.map (·.taskID) ∧ s.bounds = t.bounds := by
  cases h with
  | advanceToTodo hGet _ _ | claimMember hGet _ _ _
  | submitMember _ _ hGet _ _ _ _ _ _ _ _ | republishMember _ _ hGet _ _ _ _ _ _ _
  | archiveCancelMember hGet _ _ _ _ _ | expireMember hGet _
  | renewMember _ _ hGet _ | releaseMember _ _ hGet _
  | auditMember _ hGet _ | takeoverMember _ _ _ _ hGet _
  | reclaimMember _ _ _ _ hGet _ _ _ | prepareWrap hGet _ _ _ _ _
  | endWrap _ _ hGet _ | acceptWrap _ _ hGet _ _ _ _
  | finishMember _ _ hGet _ _ _ _ _ _ _ _ =>
    exact ⟨by simp only [MultiTakeoverModel.goals, setSlot]; apply Eq.symm; apply setSlot_map_eq _ _ _ _ (·.goal) hGet; rfl,
      by simp only [setSlot]; apply Eq.symm; apply setSlot_map_eq _ _ _ _ (·.taskID) hGet; rfl, rfl⟩
  | confirmTarget _ _ _ _ _ _ _ _ _ =>
    exact ⟨(attachReceipts_map_goal _ _ _).symm, (attachReceipts_map_taskID _ _ _).symm, rfl⟩
  | _ => exact ⟨rfl, rfl, rfl⟩

theorem multi_takeover_preserves_intent {s t : MultiState} (p : Path MultiTakeoverStep s t) :
    goals s = goals t ∧ s.members.map (·.taskID) = t.members.map (·.taskID) ∧ s.bounds = t.bounds := by
  induction p with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e _ ih =>
    obtain ⟨h1, h2, h3⟩ := multi_takeover_step_preserves_intent e
    exact ⟨h1.trans ih.1, h2.trans ih.2.1, h3.trans ih.2.2⟩

/-! ## Inductive invariant covering all 9 production kernels -/

structure SlotInv (s : MultiState) (m : MemberSlot) : Prop where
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
  cancelProps : m.goal = .cancel →
    m.card.col ≠ 4 ∧ m.receiptGen = none ∧ m.receiptMemberGen = none ∧
    (m.card.col = 5 → m.card.exc = true ∧ m.archivedRecord = some cancelledRecord)
  deliverProps : m.goal = .deliver →
    m.card.col ≠ 5 ∧
    (m.card.col = 4 → m.claim.held = false ∧ m.dispatch.bound = false ∧ m.dispatch.rcmp = true ∧
      m.dispatch.settled = true ∧ ∃ rg ce, HasCurrentReceipt s m rg ce)

structure MultiInv (s : MultiState) : Prop where
  idsOrdered : (s.members.map (·.taskID)).Pairwise (· < ·)
  remoteMatch : s.remote.advances = if s.remote.reviewed then 1 else 0
  coordValid : s.coord.st < 5 ∧ s.coord.st ≠ 4 ∧ s.coord.gen ≤ s.bounds.maxCoordGen
  targetValid : s.target.st < 5 ∧ s.target.st ≠ 4 ∧ s.target.ph < 6 ∧ s.target.pu < 4 ∧
    s.target.gen ≤ s.bounds.maxTargetGen ∧ s.target.rev ≤ s.bounds.maxTargetRev ∧
    s.target.au ≤ s.bounds.maxCoordGen ∧
    (s.target.st = 1 → s.target.gen ≠ 0 ∧ s.target.rev ≠ 0 ∧ s.target.pu = 3 ∧
      (s.target.ph = 1 ∨ s.target.ph = 2) ∧ (s.target.ct = true → s.remote.reviewed = true))
  reservedNoCancel : ∀ m ∈ s.members, m.goal = .cancel → s.reservedMembers m.taskID = none
  committedValid : ∀ g ce, s.committedExecs g = some ce →
    g ≠ 0 ∧ g ≤ s.target.gen ∧ (s.target.st = 1 → g < s.target.gen) ∧
    ce.record.gen = g ∧ ce.record.ph = 3 ∧ ce.record.st = 3 ∧ ce.record.pu = 3 ∧
    ce.record.ob = true ∧
    (∀ m ∈ s.members, m.goal = .cancel → ce.memberGens m.taskID = none)
  membersValid : ∀ m ∈ s.members, SlotInv s m

private theorem initSlots_ids (gs : List Goal) (startID : Nat) :
    ((initSlots gs startID).map (·.taskID)).Pairwise (· < ·) ∧
    ∀ tid ∈ (initSlots gs startID).map (·.taskID), startID ≤ tid := by
  induction gs generalizing startID with
  | nil => simp [initSlots]
  | cons g rest ih =>
    obtain ⟨hPw, hGe⟩ := ih (startID + 1)
    simp only [initSlots, List.zipIdx_cons, List.map_cons, initSlot, List.pairwise_cons] at hPw hGe ⊢
    constructor
    · refine ⟨fun b hb => Nat.lt_of_lt_of_le (Nat.lt_succ_self startID) (hGe b hb), hPw⟩
    · intro tid htid
      rcases List.mem_cons.mp htid with rfl | hIn
      · exact Nat.le_refl _
      · exact Nat.le_trans (Nat.le_succ _) (hGe tid hIn)

theorem initialState_inv (bounds : MultiBounds) (gs : List Goal) (startID : Nat := 1) :
    MultiInv (initialState bounds gs startID) := by
  refine ⟨(initSlots_ids gs startID).1, rfl,
    ⟨by dsimp [initialState]; omega, by dsimp [initialState]; omega, Nat.zero_le _⟩,
    ⟨by dsimp [initialState]; omega, by dsimp [initialState]; omega, by dsimp [initialState]; omega,
      by dsimp [initialState]; omega, Nat.zero_le _, Nat.zero_le _, Nat.zero_le _,
      (fun h => by dsimp [initialState] at h; cases h)⟩,
    fun _ _ _ => rfl, (fun _ _ h => by dsimp [initialState] at h; cases h), ?_⟩
  intro m hm
  simp only [initialState, initSlots, List.mem_map] at hm
  obtain ⟨⟨g, id⟩, _, rfl⟩ := hm
  refine ⟨(by dsimp [initSlot]; omega),
    ⟨(by dsimp [initSlot]; omega), (by dsimp [initSlot]; omega), (by dsimp [initSlot]; omega)⟩,
    Nat.zero_le _, rfl, (fun _ => ⟨rfl, .inl (by dsimp [initSlot]; omega)⟩), (fun h => by cases h),
    Nat.le_refl _,
    ⟨(by dsimp [initSlot]; omega), (by dsimp [initSlot]; omega), Nat.zero_le _, Nat.zero_le _⟩,
    (fun h => by cases h),
    (fun _ => ⟨(by dsimp [initSlot]; omega), rfl, rfl, (fun h => by cases h)⟩),
    (fun _ => ⟨(by dsimp [initSlot]; omega), (fun h => by cases h)⟩)⟩

private theorem slotInv_change_state {s s' : MultiState} {m : MemberSlot}
    (hInv : SlotInv s m) (hB : s'.bounds = s.bounds)
    (hComm : ∀ g ce, s.committedExecs g = some ce → s'.committedExecs g = some ce) :
    SlotInv s' m := by
  refine ⟨hInv.colBound, hInv.claimStBound, hB ▸ hInv.claimGenBound, hInv.heldSync,
    hInv.unclaimedCol, hInv.heldGenPos, hInv.revPos,
    ⟨hInv.dpBound.1, hInv.dpBound.2.1, hB ▸ hInv.dpBound.2.2.1, hB ▸ hInv.dpBound.2.2.2⟩,
    hInv.dpBoundOpen, hInv.cancelProps, ?_⟩
  intro hDel
  obtain ⟨hNot5, hDone⟩ := hInv.deliverProps hDel
  refine ⟨hNot5, fun hCol4 => ?_⟩
  obtain ⟨hH, hBnd, hRcmp, hSet, rg, ce, hRec⟩ := hDone hCol4
  exact ⟨hH, hBnd, hRcmp, hSet, rg, ce,
    hRec.1, hRec.2.1, hRec.2.2.1, hComm rg ce hRec.2.2.2.1, hRec.2.2.2.2⟩

private theorem setSlot_preserve_inv {s : MultiState} {idx : Nat} {m m' : MemberSlot}
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m)
    (hId : m'.taskID = m.taskID) (hGoal : m'.goal = m.goal)
    (hSlot' : SlotInv { s with members := setSlot s.members idx m' } m') :
    MultiInv { s with members := setSlot s.members idx m' } := by
  have hOrd : ((setSlot s.members idx m').map (·.taskID)).Pairwise (· < ·) := by
    rw [setSlot, setSlot_map_eq _ _ _ _ (·.taskID) hGet hId]; exact hInv.idsOrdered
  refine ⟨hOrd, hInv.remoteMatch, hInv.coordValid, hInv.targetValid, ?_, ?_, ?_⟩
  · intro x hx hCan
    rcases mem_setSlot_iff hx with rfl | hOld
    · rw [hId]; exact hInv.reservedNoCancel m (List.mem_of_getElem? hGet) (hGoal ▸ hCan)
    · exact hInv.reservedNoCancel x hOld hCan
  · intro g ce hce
    obtain ⟨hg0, hg1, hg2, hrg, hph, hst, hpu, hob, hnc⟩ := hInv.committedValid g ce hce
    refine ⟨hg0, hg1, hg2, hrg, hph, hst, hpu, hob, fun x hx hCan => ?_⟩
    rcases mem_setSlot_iff hx with rfl | hOld
    · rw [hId]; exact hnc m (List.mem_of_getElem? hGet) (hGoal ▸ hCan)
    · exact hnc x hOld hCan
  · intro x hx
    rcases mem_setSlot_iff hx with rfl | hOld
    · exact hSlot'
    · exact slotInv_change_state (hInv.membersValid x hOld) rfl (fun _ _ hx => hx)

private theorem card_move_extract {x c' : CardLifecycle.Card} {to : Nat} {m : Bool}
    (h : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc x) ⟨"move", [enumV to, boolV m]⟩ =
      some (CardLifecycle.enc c')) :
    CardLifecycle.Table x.col to ∧ c' = ⟨to, true, x.dec, CardLifecycle.excludedAfter x to m⟩ := by
  rw [CardLifecycle.step_move] at h
  split at h
  · rename_i hTab; exact ⟨hTab, (CardLifecycle.enc_inj (Option.some.inj h)).symm⟩
  · cases h

private theorem rosterMemberMap_no_cancel {ms : List MemberSlot}
    (hOrd : (ms.map (·.taskID)).Pairwise (· < ·)) {m : MemberSlot}
    (hMem : m ∈ ms) (hCan : m.goal = .cancel) :
    rosterMemberMap ms m.taskID = none := by
  unfold rosterMemberMap
  rw [find_unique_of_pairwise hOrd hMem]
  simp [hCan]

theorem step_preserves_inv {s t : MultiState} (h : MultiTakeoverStep s t) (hInv : MultiInv s) :
    MultiInv t := by
  cases h with
  | @advanceToTodo idx m c' hGet hCol hMove =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl rfl
      ⟨by dsimp; omega, hM.claimStBound, hM.claimGenBound, by simpa [hCol] using hM.heldSync,
        fun _ => ⟨by simpa [hCol] using hM.heldSync, .inl (by dsimp; omega)⟩, hM.heldGenPos, hM.revPos,
        hM.dpBound, hM.dpBoundOpen,
        fun hCan => ⟨by dsimp; omega, (hM.cancelProps hCan).2.1, (hM.cancelProps hCan).2.2.1, fun h5 => by dsimp at h5; omega⟩,
        fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩⟩

  | @claimMember idx m c' cl' hGet hCol hMove hClaim =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    rw [ServerClaim.step_claim] at hClaim
    split at hClaim
    · rename_i hCond
      have hEq := (ServerClaim.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨by dsimp; omega, ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩, hCond.2.2, rfl,
          fun h0 => by dsimp at h0; omega, fun _ => by dsimp; omega, hM.revPos, hM.dpBound, hM.dpBoundOpen,
          fun hCan => ⟨by dsimp; omega, (hM.cancelProps hCan).2.1, (hM.cancelProps hCan).2.2.1, fun h5 => by dsimp at h5; omega⟩,
          fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩⟩
    · cases hClaim

  | @submitMember idx m c' dl' _ _ hGet hDel hCol _ _ _ hMove _ _ =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hHeldTrue : m.claim.held = true := by simpa [hCol] using hM.heldSync
    exact setSlot_preserve_inv hInv hGet rfl rfl
      ⟨by dsimp; omega, hM.claimStBound, hM.claimGenBound, by simpa [hCol] using hM.heldSync,
        fun h0 => absurd ((hM.unclaimedCol h0).1.symm.trans hHeldTrue) (by decide),
        hM.heldGenPos, by dsimp; omega, hM.dpBound, hM.dpBoundOpen,
        fun hCan => False.elim (by dsimp at hCan; rw [hDel] at hCan; cases hCan),
        fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩⟩

  | @republishMember idx m dl' _ _ hGet hDel hCol _ _ _ _ _ =>
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    exact setSlot_preserve_inv hInv hGet rfl rfl
      ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
        hM.heldGenPos, by dsimp; omega, hM.dpBound, hM.dpBoundOpen,
        fun hCan => False.elim (by dsimp at hCan; rw [hDel] at hCan; cases hCan),
        fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩⟩

  | @archiveCancelMember idx m c' cl' hGet hCan hCol _ hMove hClaim =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
    have hCl : cl'.held = false ∧ cl'.st < 6 ∧ cl'.st ≠ 1 ∧ cl'.st ≠ 5 ∧
        cl'.gen ≤ s.bounds.maxClaimGen := by
      rcases hClaim with ⟨hH, rfl⟩ | ⟨_, hLeave⟩
      · exact ⟨hH, hM.claimStBound.1, hM.claimStBound.2.1, hM.claimStBound.2.2, hM.claimGenBound⟩
      · rw [ServerClaim.step_leave] at hLeave
        split at hLeave
        · have hEq := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq
          refine ⟨rfl, ?_, ?_, ?_, hM.claimGenBound⟩ <;> (dsimp; split <;> omega)
        · cases hLeave
    have hExc : CardLifecycle.excludedAfter m.card 5 true = true := by
      unfold CardLifecycle.excludedAfter
      have hNe4 : m.card.col ≠ 4 := by omega
      simp [hNe4]
    exact setSlot_preserve_inv hInv hGet rfl rfl
      ⟨by dsimp; omega, ⟨hCl.2.1, hCl.2.2.1, hCl.2.2.2.1⟩, hCl.2.2.2.2, by simp [hCl.1],
        fun _ => ⟨hCl.1, .inr rfl⟩, fun hh => by simp [hCl.1] at hh, hM.revPos,
        hM.dpBound, hM.dpBoundOpen,
        fun _ => ⟨by dsimp; omega, rfl, rfl, fun _ => ⟨hExc, rfl⟩⟩,
        fun hDel => False.elim (by dsimp at hDel; rw [hCan] at hDel; cases hDel)⟩

  | @expireMember idx m cl' hGet hExp =>
    rw [ServerClaim.step_expire] at hExp
    split at hExp
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hExp)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
          hM.heldGenPos, hM.revPos, hM.dpBound, hM.dpBoundOpen, hM.cancelProps, hM.deliverProps⟩
    · cases hExp

  | @renewMember idx m cl' _ _ hGet hRen =>
    rw [ServerClaim.step_renew] at hRen
    split at hRen
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hRen)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
          hM.heldGenPos, hM.revPos, hM.dpBound, hM.dpBoundOpen, hM.cancelProps, hM.deliverProps⟩
    · cases hRen

  | @releaseMember idx m cl' _ _ hGet hRel =>
    rw [ServerClaim.step_release] at hRel
    split at hRel
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hRel)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨hM.colBound, ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩, hM.claimGenBound, hM.heldSync,
          fun h0 => by dsimp at h0; omega, hM.heldGenPos, hM.revPos, hM.dpBound, hM.dpBoundOpen,
          hM.cancelProps, hM.deliverProps⟩
    · cases hRel

  | @auditMember idx m cl' _ hGet hAud =>
    rw [ServerClaim.step_audit] at hAud
    split at hAud
    · rename_i hCond
      have hEq := (ServerClaim.enc_inj (Option.some.inj hAud)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      have hColNot4 : m.card.col ≠ 4 := by
        intro h4; have := hM.heldSync; rw [h4] at this; simp [hCond.2.1] at this
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨hM.colBound, ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩, hCond.2.2.2.2.2.2, hM.heldSync,
          fun h0 => by dsimp at h0; omega, fun _ => by dsimp; omega, hM.revPos, hM.dpBound, hM.dpBoundOpen,
          hM.cancelProps, fun hDel => ⟨(hM.deliverProps hDel).1, fun h4 => absurd h4 hColNot4⟩⟩
    · cases hAud

  | @takeoverMember idx m cl' _ _ _ _ hGet hTk =>
    rw [ServerClaim.step_takeover] at hTk
    split at hTk
    · rename_i hCond
      have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      have hColNot4 : m.card.col ≠ 4 := by
        intro h4; have := hM.heldSync; rw [h4] at this; simp [hCond.2.2.2.1] at this
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨hM.colBound, ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩, hCond.2.2.2.2.2.2.2, hM.heldSync,
          fun h0 => by dsimp at h0; omega, fun _ => by dsimp; omega, hM.revPos, hM.dpBound, hM.dpBoundOpen,
          hM.cancelProps, fun hDel => ⟨(hM.deliverProps hDel).1, fun h4 => absurd h4 hColNot4⟩⟩
    · cases hTk

  | @reclaimMember idx m c' cl' _ _ _ _ hGet hCol hMove hTk =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    rw [ServerClaim.step_takeover] at hTk
    split at hTk
    · rename_i hCond
      have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨by dsimp; omega, ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega⟩, hCond.2.2.2.2.2.2.2,
          by simpa [hCol] using hM.heldSync, fun h0 => by dsimp at h0; omega, fun _ => by dsimp; omega,
          hM.revPos, hM.dpBound, hM.dpBoundOpen,
          fun hCan => ⟨by dsimp; omega, (hM.cancelProps hCan).2.1, (hM.cancelProps hCan).2.2.1, fun h5 => by dsimp at h5; omega⟩,
          fun _ => ⟨by dsimp; omega, fun h4 => by dsimp at h4; omega⟩⟩
    · cases hTk

  | sealReview _ _ _ =>
    exact ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid, hInv.targetValid,
      hInv.reservedNoCancel, hInv.committedValid,
      fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩

  | claimCoord _ _ _ hClaim =>
    rw [ServerGroupLease.step_claim] at hClaim
    simp only [Bool.false_eq_true, ↓reduceIte] at hClaim
    split at hClaim
    · rename_i hCond
      have hEq := (ServerGroupLease.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, ⟨by dsimp; omega, by dsimp; omega, hCond.2.2.2.2.2.2.2⟩,
        hInv.targetValid, hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hClaim

  | renewCoord _ _ hRen =>
    rw [ServerGroupLease.step_renew] at hRen
    split at hRen
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid, hInv.targetValid,
        hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hRen

  | expireCoord hExp =>
    rw [ServerGroupLease.step_expire] at hExp
    split at hExp
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid, hInv.targetValid,
        hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hExp

  | stopCoord _ _ hObs =>
    rw [ServerGroupLease.step_observe] at hObs
    split at hObs
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hObs)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, ⟨by dsimp; omega, by dsimp; omega, hInv.coordValid.2.2⟩,
        hInv.targetValid, hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hObs

  | releaseCoord _ _ hRel =>
    rw [ServerGroupLease.step_release] at hRel
    split at hRel
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, ⟨by dsimp; omega, by dsimp; omega, hInv.coordValid.2.2⟩,
        hInv.targetValid, hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hRel

  | startPagedUpload _ _ _ _ _ _ _ _ | storeUploadPart _ _ _ _
  | repeatUploadPart _ _ _ _ | expireUpload _ _ | refreshUpload _ _ _ | abortUpload _ =>
    exact ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid, hInv.targetValid,
      hInv.reservedNoCancel, hInv.committedValid,
      fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩

  | reserveDirect _ _ _ _ _ _ _ _ _ _ hCont _ _ hClaim =>
    rw [ServerIntegration.step_claim] at hClaim
    split at hClaim
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      simp only [MultiBounds.targetParams] at hCond
      refine ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid,
        ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega, by dsimp; omega,
          hCond.2.2.2.2.1, hCond.2.2.2.2.2.1, hCond.2.2.1,
          fun _ => ⟨by dsimp; omega, by dsimp; omega, rfl, .inl rfl, hCont⟩⟩,
        fun m hm hCan => rosterMemberMap_no_cancel hInv.idsOrdered hm hCan, ?_,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
      intro g ce hce
      obtain ⟨hg0, hg1, _, hrg, hph, hst, hpu, hob, hnc⟩ := hInv.committedValid g ce hce
      exact ⟨hg0, by dsimp; omega, fun _ => by dsimp; omega, hrg, hph, hst, hpu, hob, hnc⟩
    · cases hClaim

  | reserveFromUpload _ _ _ _ _ _ _ _ _ _ _ _ _ _ hCont _ _ hClaim =>
    rw [ServerIntegration.step_claim] at hClaim
    split at hClaim
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      simp only [MultiBounds.targetParams] at hCond
      refine ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid,
        ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega, by dsimp; omega,
          hCond.2.2.2.2.1, hCond.2.2.2.2.2.1, hCond.2.2.1,
          fun _ => ⟨by dsimp; omega, by dsimp; omega, rfl, .inl rfl, hCont⟩⟩,
        fun m hm hCan => rosterMemberMap_no_cancel hInv.idsOrdered hm hCan, ?_,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
      intro g ce hce
      obtain ⟨hg0, hg1, _, hrg, hph, hst, hpu, hob, hnc⟩ := hInv.committedValid g ce hce
      exact ⟨hg0, by dsimp; omega, fun _ => by dsimp; omega, hrg, hph, hst, hpu, hob, hnc⟩
    · cases hClaim

  | renewTarget _ _ _ _ hRen =>
    rw [ServerIntegration.step_renew] at hRen
    split at hRen
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid, hInv.targetValid,
        hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hRen

  | expireTarget hExp =>
    rw [ServerIntegration.step_expire] at hExp
    split at hExp
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid, hInv.targetValid,
        hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hExp

  | releaseTarget _ _ _ _ _ hRel =>
    rw [ServerIntegration.step_release] at hRel
    split at hRel
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hRel)).symm; subst hEq
      simp only [MultiBounds.targetParams] at hCond
      refine ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid,
        ⟨by dsimp; omega, by dsimp; omega, by dsimp; split <;> omega, hInv.targetValid.2.2.2.1,
          hInv.targetValid.2.2.2.2.1, hCond.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1,
          fun h1 => by dsimp at h1; omega⟩,
        hInv.reservedNoCancel, ?_,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
      intro g ce hce
      obtain ⟨hg0, hg1, _, hrg, hph, hst, hpu, hob, hnc⟩ := hInv.committedValid g ce hce
      exact ⟨hg0, hg1, fun h1 => by dsimp at h1; omega, hrg, hph, hst, hpu, hob, hnc⟩
    · cases hRel

  | recordPushIntent _ _ _ _ _ _ _ hPush =>
    rw [ServerIntegration.step_pushing] at hPush
    split at hPush
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hPush)).symm; subst hEq
      simp only [MultiBounds.targetParams] at hCond
      have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
      refine ⟨hInv.idsOrdered, hInv.remoteMatch, hInv.coordValid,
        ⟨hInv.targetValid.1, hInv.targetValid.2.1, by dsimp; omega, hInv.targetValid.2.2.2.1,
          hInv.targetValid.2.2.2.2.1, hCond.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1,
          fun _ => ⟨(hInv.targetValid.2.2.2.2.2.2.2 hSt1).1, by dsimp; omega,
            (hInv.targetValid.2.2.2.2.2.2.2 hSt1).2.2.1, .inr rfl,
            fun hct => absurd hct (by dsimp; simp [hCond.2.2.2.2.2.2.2.2.2.2.1])⟩⟩,
        hInv.reservedNoCancel, hInv.committedValid,
        fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩
    · cases hPush

  | applyInFlightPush _ _ _ =>
    have hRem : (applyRemoteCAS s.remote).advances = if (applyRemoteCAS s.remote).reviewed then 1 else 0 := by
      unfold applyRemoteCAS
      cases hRev : s.remote.reviewed with
      | true => simpa [hRev] using hInv.remoteMatch
      | false => have hAdv := hInv.remoteMatch; simp [hRev] at hAdv; simp [hAdv]
    have hRevImp : s.remote.reviewed = true → (applyRemoteCAS s.remote).reviewed = true := by
      intro hr; simp [applyRemoteCAS, hr]
    exact ⟨hInv.idsOrdered, hRem, hInv.coordValid,
      ⟨hInv.targetValid.1, hInv.targetValid.2.1, hInv.targetValid.2.2.1, hInv.targetValid.2.2.2.1,
        hInv.targetValid.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1,
        fun h1 => ⟨(hInv.targetValid.2.2.2.2.2.2.2 h1).1, (hInv.targetValid.2.2.2.2.2.2.2 h1).2.1,
          (hInv.targetValid.2.2.2.2.2.2.2 h1).2.2.1, (hInv.targetValid.2.2.2.2.2.2.2 h1).2.2.2.1,
          fun hct => hRevImp ((hInv.targetValid.2.2.2.2.2.2.2 h1).2.2.2.2 hct)⟩⟩,
      hInv.reservedNoCancel, hInv.committedValid,
      fun m hm => slotInv_change_state (hInv.membersValid m hm) rfl (fun _ _ hx => hx)⟩

  | confirmTarget _ _ _ _ _ _ _ _ hConf =>
    rw [ServerIntegration.step_confirm] at hConf
    split at hConf
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hConf)).symm; subst hEq
      simp only [MultiBounds.targetParams] at hCond
      have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
      have hGenNe0 : s.target.gen ≠ 0 := (hInv.targetValid.2.2.2.2.2.2.2 hSt1).1
      have hPu3 : s.target.pu = 3 := (hInv.targetValid.2.2.2.2.2.2.2 hSt1).2.2.1
      have hOrd' : ((attachReceipts s.target.gen s.reservedMembers s.members).map (·.taskID)).Pairwise (· < ·) := by
        rw [attachReceipts_map_taskID]; exact hInv.idsOrdered
      have hCommPres : ∀ g ce, s.committedExecs g = some ce →
          (if g == s.target.gen then some ⟨{ s.target with st := 3, ph := 3, live := false, rev := s.target.rev + 1, ob := true }, s.reservedMembers⟩ else s.committedExecs g) = some ce := by
        intro g ce hce
        have hLt : g < s.target.gen := (hInv.committedValid g ce hce).2.2.1 hSt1
        have hNe : (g == s.target.gen) = false := by simp [Nat.ne_of_lt hLt]
        simp [hNe, hce]
      have hMemOrig : ∀ x ∈ attachReceipts s.target.gen s.reservedMembers s.members,
          ∃ m ∈ s.members, x.taskID = m.taskID ∧ x.goal = m.goal ∧
            (x = m ∨ (m.goal = .deliver ∧ m.card.col ≠ 4 ∧
              x = { m with receiptGen := some s.target.gen, receiptMemberGen := some m.claim.gen })) := by
        intro x hx
        simp only [attachReceipts, List.mem_map] at hx
        obtain ⟨m, hm, rfl⟩ := hx
        by_cases hC : (m.goal == .deliver && m.card.col != 4 && (s.reservedMembers m.taskID == some m.claim.gen)) = true
        · simp only [hC, ↓reduceIte]
          have hG : m.goal = .deliver := by simp at hC; exact hC.1.1
          have hCol : m.card.col ≠ 4 := by simp at hC; exact hC.1.2
          exact ⟨m, hm, rfl, rfl, .inr ⟨hG, hCol, rfl⟩⟩
        · simp only [Bool.not_eq_true] at hC
          simp only [hC, Bool.false_eq_true, ↓reduceIte]
          exact ⟨m, hm, rfl, rfl, .inl rfl⟩
      refine ⟨hOrd', hInv.remoteMatch, hInv.coordValid,
        ⟨by dsimp; omega, by dsimp; omega, by dsimp; omega, hInv.targetValid.2.2.2.1,
          hInv.targetValid.2.2.2.2.1, hCond.2.2.2.2.1, hInv.targetValid.2.2.2.2.2.2.1,
          fun h1 => by dsimp at h1; omega⟩, ?_, ?_, ?_⟩
      · intro x hx hCan
        obtain ⟨m, hm, hId, hG, _⟩ := hMemOrig x hx
        rw [hId]; exact hInv.reservedNoCancel m hm (hG ▸ hCan)
      · intro g ce hce
        by_cases hEqG : g = s.target.gen
        · subst hEqG
          simp only [beq_self_eq_true, ↓reduceIte, Option.some.injEq] at hce
          subst hce
          refine ⟨hGenNe0, Nat.le_refl _, fun h1 => by dsimp at h1; omega, rfl, rfl, rfl, hPu3, rfl, ?_⟩
          intro x hx hCan
          obtain ⟨m, hm, hId, hG, _⟩ := hMemOrig x hx
          rw [hId]; exact hInv.reservedNoCancel m hm (hG ▸ hCan)
        · have hNe : (g == s.target.gen) = false := by simp [hEqG]
          simp only [hNe, Bool.false_eq_true, ↓reduceIte] at hce
          obtain ⟨hg0, hg1, _, hrg, hph, hst, hpu, hob, hnc⟩ := hInv.committedValid g ce hce
          refine ⟨hg0, hg1, fun h1 => by dsimp at h1; omega, hrg, hph, hst, hpu, hob, ?_⟩
          intro x hx hCan
          obtain ⟨m, hm, hId, hG, _⟩ := hMemOrig x hx
          rw [hId]; exact hnc m hm (hG ▸ hCan)
      · intro x hx
        obtain ⟨m, hm, _, _, hEqM⟩ := hMemOrig x hx
        have hM := hInv.membersValid m hm
        rcases hEqM with rfl | ⟨hDel, hColNe4, rfl⟩
        · exact slotInv_change_state hM rfl hCommPres
        · refine ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
            hM.heldGenPos, hM.revPos, hM.dpBound, hM.dpBoundOpen,
            fun hCan => False.elim (by dsimp at hCan; rw [hDel] at hCan; cases hCan),
            fun _ => ⟨(hM.deliverProps hDel).1, fun h4 => absurd h4 hColNe4⟩⟩
    · cases hConf

  | @prepareWrap idx m _ _ dp' hGet hCol _ _ _ hPrep =>
    rw [Dispatch.step_prepare] at hPrep
    cases hB : m.dispatch.bound <;> simp only [hB, Bool.false_eq_true, ↓reduceIte] at hPrep
    · split at hPrep
      · rename_i hCond
        have hEq := (Dispatch.enc_inj (Option.some.inj hPrep)).symm; subst hEq
        simp only [MultiBounds.dispatchParams] at hCond
        have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
        exact setSlot_preserve_inv hInv hGet rfl rfl
          ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
            hM.heldGenPos, hM.revPos,
            ⟨by dsimp; omega, by dsimp; omega, hCond.2.2.2.2.2.2.1, hCond.2.2.2.2.2.2.2⟩,
            (fun _ => ⟨.inl rfl, rfl, rfl, (by dsimp; omega), (by dsimp; omega)⟩),
            hM.cancelProps, (fun hDel => ⟨(hM.deliverProps hDel).1, (fun h4 => by dsimp at h4; omega)⟩)⟩
      · cases hPrep
    · split at hPrep
      · rename_i hCond
        have hEq := (Dispatch.enc_inj (Option.some.inj hPrep)).symm; subst hEq
        simp only [MultiBounds.dispatchParams] at hCond
        have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
        exact setSlot_preserve_inv hInv hGet rfl rfl
          ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
            hM.heldGenPos, hM.revPos,
            ⟨by dsimp; omega, by dsimp; omega, hCond.2.2.2.2.2.2.1, hCond.2.2.2.2.2.2.2⟩,
            (fun _ => ⟨.inl rfl, rfl, rfl, (by dsimp; omega), (by dsimp; omega)⟩),
            hM.cancelProps, (fun hDel => ⟨(hM.deliverProps hDel).1, (fun h4 => by dsimp at h4; omega)⟩)⟩
      · cases hPrep

  | @endWrap idx m dp' _ _ hGet hEnd =>
    rw [Dispatch.step_end] at hEnd
    split at hEnd
    · rename_i hCond
      have hEq := (Dispatch.enc_inj (Option.some.inj hEnd)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      have hBnd : m.dispatch.bound = true := hCond.2.2.2.1.1
      have hColNot4 : m.card.col ≠ 4 := by
        intro h4
        cases hG : m.goal with
        | cancel => exact (hM.cancelProps hG).1 h4
        | deliver =>
          have hB := (hM.deliverProps hG).2 h4
          rw [hBnd] at hB; exact Bool.noConfusion hB.2.1
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨hM.colBound, hM.claimStBound, hM.claimGenBound, hM.heldSync, hM.unclaimedCol,
          hM.heldGenPos, hM.revPos,
          ⟨(by dsimp; split <;> omega), hM.dpBound.2.1, hM.dpBound.2.2.1, hM.dpBound.2.2.2⟩,
          (fun hF => by dsimp at hF; cases hF), hM.cancelProps,
          (fun hDel => ⟨(hM.deliverProps hDel).1, fun h4 => absurd h4 hColNot4⟩)⟩
    · cases hEnd

  | @acceptWrap idx m dp' c' _ _ hGet hCol _ hAcc hMove =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    rw [Dispatch.step_accept] at hAcc
    split at hAcc
    · rename_i hCond
      have hEq := (Dispatch.enc_inj (Option.some.inj hAcc)).symm; subst hEq
      have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
      have hBnd : m.dispatch.bound = true := hCond.2.2.1.1
      have hOpen := hM.dpBoundOpen hBnd
      have hHeldTrue : m.claim.held = true := by simpa [hCol] using hM.heldSync
      exact setSlot_preserve_inv hInv hGet rfl rfl
        ⟨(by dsimp; omega), hM.claimStBound, hM.claimGenBound, (by simpa [hCol] using hM.heldSync),
          (fun h0 => absurd ((hM.unclaimedCol h0).1.symm.trans hHeldTrue) (by decide)),
          hM.heldGenPos, hM.revPos,
          ⟨(by dsimp; split; omega; exact hM.dpBound.1), hM.dpBound.2.1,
            hM.dpBound.2.2.1, hM.dpBound.2.2.2⟩,
          (fun _ => ⟨(by dsimp; split; exact .inr rfl; exact hOpen.1), hOpen.2.1, hOpen.2.2.1,
            hOpen.2.2.2.1, hOpen.2.2.2.2⟩),
          (fun hCan => ⟨(by dsimp; omega), (hM.cancelProps hCan).2.1, (hM.cancelProps hCan).2.2.1, (fun h5 => by dsimp at h5; omega)⟩),
          (fun _ => ⟨(by dsimp; omega), (fun h4 => by dsimp at h4; omega)⟩)⟩
    · cases hAcc

  | @finishMember idx m rg ce dp1 dp2 cl' c' _ _ hGet hCol hRec _ _ hDpComp hDpSet hLeave hMove =>
    obtain ⟨_, rfl⟩ := card_move_extract hMove
    rw [Dispatch.step_complete] at hDpComp
    split at hDpComp
    · have hEq1 := (Dispatch.enc_inj (Option.some.inj hDpComp)).symm; subst hEq1
      rw [Dispatch.step_settle] at hDpSet
      split at hDpSet
      · have hEq2 := (Dispatch.enc_inj (Option.some.inj hDpSet)).symm; subst hEq2
        rw [ServerClaim.step_leave] at hLeave
        split at hLeave
        · rename_i hLCond
          have hEq3 := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq3
          have hM := hInv.membersValid _ (List.mem_of_getElem? hGet)
          have hDel : m.goal = .deliver := hRec.1
          have hStNe0 : m.claim.st ≠ 0 := by
            intro h0
            have := (hM.unclaimedCol h0).1
            rw [hLCond.2.2.1] at this; cases this
          exact setSlot_preserve_inv hInv hGet rfl rfl
            ⟨(by dsimp; omega),
              ⟨(by dsimp; split <;> omega), (by dsimp; split <;> omega), (by dsimp; split <;> omega)⟩,
              hM.claimGenBound, rfl, (fun h0 => by dsimp at h0; split at h0 <;> omega),
              (fun hh => by dsimp at hh; cases hh), hM.revPos,
              ⟨(by dsimp; omega), hM.dpBound.2.1, hM.dpBound.2.2.1, hM.dpBound.2.2.2⟩,
              (fun hF => by dsimp at hF; cases hF),
              (fun hCan => False.elim (by dsimp at hCan; rw [hDel] at hCan; cases hCan)),
              (fun _ => ⟨(by dsimp; omega), fun _ => ⟨rfl, rfl, rfl, rfl, rg, ce, hRec⟩⟩)⟩
        · cases hLeave
      · cases hDpSet
    · cases hDpComp

theorem path_preserves_inv {s t : MultiState} (p : Path MultiTakeoverStep s t) (hInv : MultiInv s) :
    MultiInv t := by
  induction p with
  | nil => exact hInv
  | cons e _ ih => exact ih (step_preserves_inv e hInv)

/-! ## Generation/revision monotonicity, single-authority exclusion & committed history -/

theorem step_monotone {s t : MultiState} (h : MultiTakeoverStep s t) (hInv : MultiInv s) :
    s.coord.gen ≤ t.coord.gen ∧
    s.target.gen ≤ t.target.gen ∧
    s.target.rev ≤ t.target.rev ∧
    (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
    (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) := by
  have hSameOther : ∀ (idx : Nat) (m m' : MemberSlot) (hGet : s.members[idx]? = some m),
      m.claim.gen ≤ m'.claim.gen → m.cardRev ≤ m'.cardRev →
      ∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → (setSlot s.members idx m')[i]? = some m2 →
        m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev := by
    intro idx m m' hGet hG hR i m1 m2 h1 h2
    by_cases hi : i = idx
    · subst hi
      rw [hGet] at h1; cases h1
      have hLt := (List.getElem?_eq_some_iff.mp hGet).1
      simp only [setSlot, List.getElem?_set_self hLt, Option.some.injEq] at h2
      subst h2; exact ⟨hG, hR⟩
    · simp only [setSlot, List.getElem?_set_ne (Ne.symm hi)] at h2
      rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩
  cases h with
  | advanceToTodo hGet _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | claimMember hGet _ _ hClaim =>
    rw [ServerClaim.step_claim] at hClaim
    split at hClaim
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hClaim
  | submitMember _ _ hGet _ _ _ _ _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_succ _), fun _ _ hx => hx⟩
  | republishMember _ _ hGet _ _ _ _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_succ _), fun _ _ hx => hx⟩
  | @archiveCancelMember idx m c' cl' hGet _ _ _ _ hClaim =>
    have hGenEq : cl'.gen = m.claim.gen := by
      rcases hClaim with ⟨_, rfl⟩ | ⟨_, hLeave⟩
      · rfl
      · rw [ServerClaim.step_leave] at hLeave
        split at hLeave
        · have hEq := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq; rfl
        · cases hLeave
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (by dsimp; omega) (Nat.le_refl _), fun _ _ hx => hx⟩
  | expireMember hGet hExp =>
    rw [ServerClaim.step_expire] at hExp
    split at hExp
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hExp
  | renewMember _ _ hGet hRen =>
    rw [ServerClaim.step_renew] at hRen
    split at hRen
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hRen
  | releaseMember _ _ hGet hRel =>
    rw [ServerClaim.step_release] at hRel
    split at hRel
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hRel
  | auditMember _ hGet hAud =>
    rw [ServerClaim.step_audit] at hAud
    split at hAud
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hAud)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hAud
  | takeoverMember _ _ _ _ hGet hTk =>
    rw [ServerClaim.step_takeover] at hTk
    split at hTk
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hTk
  | reclaimMember _ _ _ _ hGet _ _ hTk =>
    rw [ServerClaim.step_takeover] at hTk
    split at hTk
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hTk)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_succ _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hTk
  | claimCoord _ _ _ hClaim =>
    rw [ServerGroupLease.step_claim] at hClaim
    simp only [Bool.false_eq_true, ↓reduceIte] at hClaim
    split at hClaim
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_succ _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hClaim
  | renewCoord _ _ hRen =>
    rw [ServerGroupLease.step_renew] at hRen
    split at hRen
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hRen
  | expireCoord hExp =>
    rw [ServerGroupLease.step_expire] at hExp
    split at hExp
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hExp
  | stopCoord _ _ hObs =>
    rw [ServerGroupLease.step_observe] at hObs
    split at hObs
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hObs)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hObs
  | releaseCoord _ _ hRel =>
    rw [ServerGroupLease.step_release] at hRel
    split at hRel
    · have hEq := (ServerGroupLease.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hRel
  | reserveDirect _ _ _ _ _ _ _ _ _ _ _ _ _ hClaim =>
    rw [ServerIntegration.step_claim] at hClaim
    split at hClaim
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_succ _, Nat.le_succ _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hClaim
  | reserveFromUpload _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ _ hClaim =>
    rw [ServerIntegration.step_claim] at hClaim
    split at hClaim
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hClaim)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_succ _, Nat.le_succ _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hClaim
  | renewTarget _ _ _ _ hRen =>
    rw [ServerIntegration.step_renew] at hRen
    split at hRen
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hRen)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hRen
  | expireTarget hExp =>
    rw [ServerIntegration.step_expire] at hExp
    split at hExp
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hExp)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hExp
  | releaseTarget _ _ _ _ _ hRel =>
    rw [ServerIntegration.step_release] at hRel
    split at hRel
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hRel)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hRel
  | recordPushIntent _ _ _ _ _ _ _ hPush =>
    rw [ServerIntegration.step_pushing] at hPush
    split at hPush
    · have hEq := (ServerIntegration.enc_inj (Option.some.inj hPush)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩
    · cases hPush
  | confirmTarget _ _ _ _ _ _ _ _ hConf =>
    rw [ServerIntegration.step_confirm] at hConf
    split at hConf
    · rename_i hCond
      have hEq := (ServerIntegration.enc_inj (Option.some.inj hConf)).symm; subst hEq
      have hSt1 : s.target.st = 1 := hCond.2.2.2.2.2.1.2.1
      refine ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_succ _, ?_, ?_⟩
      · intro i m1 m2 h1 h2
        simp only [attachReceipts, List.getElem?_map, h1, Option.map_some, Option.some.injEq] at h2
        subst h2; split <;> exact ⟨Nat.le_refl _, Nat.le_refl _⟩
      · intro g ce hce
        have hLt := (hInv.committedValid g ce hce).2.2.1 hSt1
        have hNe : (g == s.target.gen) = false := by simp [Nat.ne_of_lt hLt]
        simp [hNe, hce]
    · cases hConf
  | prepareWrap hGet _ _ _ _ _ | endWrap _ _ hGet _ | acceptWrap _ _ hGet _ _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
  | finishMember _ _ hGet _ _ _ _ _ _ hLeave _ =>
    rw [ServerClaim.step_leave] at hLeave
    split at hLeave
    · have hEq := (ServerClaim.enc_inj (Option.some.inj hLeave)).symm; subst hEq
      exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, hSameOther _ _ _ hGet (Nat.le_refl _) (Nat.le_refl _), fun _ _ hx => hx⟩
    · cases hLeave
  | sealReview _ _ _ | startPagedUpload _ _ _ _ _ _ _ _ | storeUploadPart _ _ _ _
  | repeatUploadPart _ _ _ _ | expireUpload _ _ | refreshUpload _ _ _ | abortUpload _
  | applyInFlightPush _ _ _ =>
    exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩, fun _ _ hx => hx⟩

theorem multi_takeover_authority_safety {s t : MultiState}
    (hInv : MultiInv s) (p : Path MultiTakeoverStep s t) :
    s.coord.gen ≤ t.coord.gen ∧
    s.target.gen ≤ t.target.gen ∧
    s.target.rev ≤ t.target.rev ∧
    (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
      m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
    (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) ∧
    (∀ hdr1 g1 tg1 hdr2 g2 tg2,
      step ServerGroupLease.M t.bounds.coordParams (ServerGroupLease.enc t.coord)
        ⟨"require", [boolV hdr1, natV g1, natV tg1]⟩ ≠ none →
      step ServerGroupLease.M t.bounds.coordParams (ServerGroupLease.enc t.coord)
        ⟨"require", [boolV hdr2, natV g2, natV tg2]⟩ ≠ none →
      g1 = t.coord.gen ∧ g2 = t.coord.gen ∧ tg1 = t.coord.gen ∧ tg2 = t.coord.gen) ∧
    (∀ hdr1 g1 tg1 c1 hdr2 g2 tg2 c2,
      step ServerIntegration.M t.bounds.targetParams (ServerIntegration.enc t.target)
        ⟨"requireOwner", [boolV hdr1, natV g1, natV tg1, boolV c1]⟩ ≠ none →
      step ServerIntegration.M t.bounds.targetParams (ServerIntegration.enc t.target)
        ⟨"requireOwner", [boolV hdr2, natV g2, natV tg2, boolV c2]⟩ ≠ none →
      g1 = t.target.gen ∧ g2 = t.target.gen ∧ tg1 = t.target.gen ∧ tg2 = t.target.gen) ∧
    (∀ m ∈ t.members, ∀ g1 g2,
      step ServerClaim.M t.bounds.claimParams (ServerClaim.enc m.claim) ⟨"standing", [natV g1]⟩ ≠ none →
      step ServerClaim.M t.bounds.claimParams (ServerClaim.enc m.claim) ⟨"standing", [natV g2]⟩ ≠ none →
      g1 = m.claim.gen ∧ g2 = m.claim.gen) := by
  have hMono : s.coord.gen ≤ t.coord.gen ∧ s.target.gen ≤ t.target.gen ∧ s.target.rev ≤ t.target.rev ∧
      (∀ (i : Nat) (m1 m2 : MemberSlot), s.members[i]? = some m1 → t.members[i]? = some m2 →
        m1.claim.gen ≤ m2.claim.gen ∧ m1.cardRev ≤ m2.cardRev) ∧
      (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) := by
    induction p with
    | nil => exact ⟨Nat.le_refl _, Nat.le_refl _, Nat.le_refl _,
        fun _ _ _ h1 h2 => by rw [h1] at h2; cases h2; exact ⟨Nat.le_refl _, Nat.le_refl _⟩,
        fun _ _ hx => hx⟩
    | @cons a b c e rest ih =>
      have hInvB := step_preserves_inv e hInv
      obtain ⟨hc1, ht1, hr1, hm1, hce1⟩ := step_monotone e hInv
      obtain ⟨hc2, ht2, hr2, hm2, hce2⟩ := ih hInvB
      have hLenAB : a.members.length = b.members.length := by
        have hG := (multi_takeover_step_preserves_intent e).1
        simpa [MultiTakeoverModel.goals] using congrArg List.length hG
      refine ⟨Nat.le_trans hc1 hc2, Nat.le_trans ht1 ht2, Nat.le_trans hr1 hr2, ?_,
        fun g ce h => hce2 g ce (hce1 g ce h)⟩
      intro i m1 m3 h1 h3
      have hLtA : i < a.members.length := (List.getElem?_eq_some_iff.mp h1).1
      have hLtB : i < b.members.length := hLenAB ▸ hLtA
      obtain ⟨m2, h2⟩ : ∃ m2, b.members[i]? = some m2 := ⟨b.members[i], List.getElem?_eq_getElem hLtB⟩
      obtain ⟨g12, r12⟩ := hm1 i m1 m2 h1 h2
      obtain ⟨g23, r23⟩ := hm2 i m2 m3 h2 h3
      exact ⟨Nat.le_trans g12 g23, Nat.le_trans r12 r23⟩
  refine ⟨hMono.1, hMono.2.1, hMono.2.2.1, hMono.2.2.2.1, hMono.2.2.2.2, ?_, ?_, ?_⟩
  · intro hdr1 g1 tg1 hdr2 g2 tg2 h1 h2
    obtain ⟨a, b, c, d, _⟩ := ServerGroupLease.holder_unique t.bounds.coordParams t.coord h1 h2
    exact ⟨a, b, c, d⟩
  · intro hdr1 g1 tg1 c1 hdr2 g2 tg2 c2 h1 h2
    obtain ⟨a, b, c, d, _⟩ := ServerIntegration.owner_unique t.bounds.targetParams t.target h1 h2
    exact ⟨a, b, c, d⟩
  · intro m _ g1 g2 h1 h2
    rw [ServerClaim.step_standing] at h1 h2
    have h1' : g1 ≤ t.bounds.claimParams "maxGen" ∧ ServerClaim.Standing m.claim g1 := by
      split at h1; assumption; exact absurd rfl h1
    have h2' : g2 ≤ t.bounds.claimParams "maxGen" ∧ ServerClaim.Standing m.claim g2 := by
      split at h2; assumption; exact absurd rfl h2
    exact ⟨h1'.2.2.symm, h2'.2.2.symm⟩

/-- Multi-push CAS safety and withdrawn-member receipt exclusion across
arbitrary finite rosters and arbitrary finite interleaved takeovers. -/
theorem multi_push_advances_match_ref {bounds : MultiBounds} {gs : List Goal} {startID : Nat}
    {s : MultiState} (p : Path MultiTakeoverStep (initialState bounds gs startID) s) :
    s.remote.advances = (if s.remote.reviewed then 1 else 0) ∧
    (∀ m ∈ s.members, m.goal = .cancel →
      m.receiptGen = none ∧ m.receiptMemberGen = none ∧
      ∀ g ce, s.committedExecs g = some ce → ce.memberGens m.taskID = none) ∧
    (∀ m ∈ s.members, m.goal = .deliver → m.card.col ≠ 5) := by
  have hInv := path_preserves_inv p (initialState_inv bounds gs startID)
  refine ⟨hInv.remoteMatch, ?_, ?_⟩
  · intro m hm hCan
    have hS := (hInv.membersValid m hm).cancelProps hCan
    exact ⟨hS.2.1, hS.2.2.1, fun g ce hce => (hInv.committedValid g ce hce).2.2.2.2.2.2.2.2 m hm hCan⟩
  · intro m hm hDel
    exact ((hInv.membersValid m hm).deliverProps hDel).1

end KanderFormal.Proofs.MultiTakeoverProgress

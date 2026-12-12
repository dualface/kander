import KanderFormal.Proofs.MultiTakeoverRemote

/-! Constructive general progress theorem (`multi_takeover_reachable_progress`)
for arbitrary finite rosters (`≤ 256` inline and `> 256` protocol-8 paged
upload) and arbitrary finite reachable prefixes of interleaved `ServerClaim`,
`ServerGroupLease`, and `ServerIntegration` takeovers plus concurrent in-flight
Git CAS pushes. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

private theorem list_set_getElem?_self {α : Type _} {xs : List α} {idx : Nat} {x : α}
    (h : xs[idx]? = some x) : xs.set idx x = xs := by
  apply List.ext_getElem (by simp)
  intro i h1 h2
  by_cases hi : i = idx
  · subst hi
    rw [List.getElem_set_self]
    have hEq := List.getElem?_eq_getElem h2
    rw [h] at hEq
    exact Option.some.inj hEq
  · rw [List.getElem_set_ne (Ne.symm hi)]

private theorem setSlot_setSlot (xs : List MemberSlot) (idx : Nat) (a b : MemberSlot) :
    setSlot (setSlot xs idx a) idx b = setSlot xs idx b := by
  unfold setSlot
  apply List.ext_getElem (by simp)
  intro i h1 h2
  by_cases hi : i = idx
  · subst hi; simp [List.getElem_set_self]
  · simp [List.getElem_set_ne (Ne.symm hi)]

theorem list_map_fst_zipIdx {α : Type _} (xs : List α) (n : Nat) :
    (xs.zipIdx n).map Prod.fst = xs := by
  induction xs generalizing n with
  | nil => rfl
  | cons x rest ih => simp [List.zipIdx_cons, ih]

/-! ## Card move helper -/

theorem card_move_step (c : CardLifecycle.Card) (to : Nat) (hTab : CardLifecycle.Table c.col to) :
    step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc c) ⟨"move", [enumV to, boolV true]⟩ =
      some (CardLifecycle.enc ⟨to, true, c.dec, CardLifecycle.excludedAfter c to true⟩) := by
  rw [CardLifecycle.step_move]
  simp only [hTab, ↓reduceIte]

/-! ## Phase 1: Normalize every member slot to archived (`.cancel`) or review/done (`.deliver`) -/

def SlotNormalized (b : MultiBounds) (m : MemberSlot) : Prop :=
  match m.goal with
  | .cancel =>
    m.card.col = 5 ∧ m.card.exc = true ∧ m.claim.held = false ∧
    m.archivedRecord = some cancelledRecord ∧ m.receiptGen = none
  | .deliver =>
    (m.card.col = 4 ∧ m.claim.held = false ∧ m.dispatch.bound = false ∧
      m.dispatch.rcmp = true ∧ m.dispatch.settled = true ∧ m.receiptGen.isSome) ∨
    (m.card.col = 3 ∧ m.card.exc = false ∧ m.claim.held = true ∧ m.claim.st = 2 ∧
      m.archivedRecord = none ∧ m.claim.gen ≤ b.maxClaimGen ∧
      m.delivery.pur = 1 ∧ m.delivery.rgen = m.claim.gen ∧ m.delivery.rrev = m.cardRev ∧
      m.cardRev ≤ b.maxDeliveryRev ∧ m.cycleBound = true ∧ m.dispatch.bound = false ∧
      m.dispatch.round + 1 ≤ b.maxRound ∧ 1 ≤ b.maxEpoch)

theorem slotNormalized_ready {b : MultiBounds} {m : MemberSlot}
    (hNorm : SlotNormalized b m) : MemberReadyForIntegration b m := by
  cases hG : m.goal with
  | cancel =>
    simp only [MemberReadyForIntegration, SlotNormalized, hG] at hNorm ⊢
    exact .inl hNorm
  | deliver =>
    simp only [MemberReadyForIntegration, SlotNormalized, hG] at hNorm ⊢
    rcases hNorm with ⟨h4, hH, _, hR, _, hRec⟩ | ⟨h3, hExc, hH, hSt, hArch, hGen, hPur, hRg, hRr, hRev, hCyc, _, _, _⟩
    · exact .inl ⟨h4, hH, hR, hRec⟩
    · refine .inr ⟨h3, hExc, hH, hArch, ?_, ?_, ?_⟩
      · rw [ServerClaim.step_standing]
        simp [MultiBounds.claimParams, ServerClaim.Standing, hGen, hSt]
      · rw [ServerDelivery.step_guard]
        simp [MultiBounds.deliveryParams, hGen, hRev, hPur, hRg, hRr]
      · rw [memberAccepts_publication_iff]
        simp [hPur, hRg, hRr, hCyc]

private theorem normalize_deliver_from_held (s : MultiState) (idx : Nat) (m : MemberSlot)
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m) (hDel : m.goal = .deliver)
    (hCol : m.card.col = 2 ∨ m.card.col = 3)
    (hClaimRoom : m.claim.st = 2 ∨ m.claim.gen + 1 ≤ s.bounds.maxClaimGen)
    (hRevRoom : m.cardRev + 1 ≤ s.bounds.maxDeliveryRev)
    (hRoundRoom : m.dispatch.round + 1 ≤ s.bounds.maxRound)
    (hEpochRoom : 1 ≤ s.bounds.maxEpoch) :
    ∃ s1 m1, Path MultiTakeoverStep s s1 ∧
      s1 = { s with members := setSlot s.members idx m1 } ∧
      SlotNormalized s.bounds m1 := by
  have hM := hInv.membersValid m (List.mem_of_getElem? hGet)
  have hHeld : m.claim.held = true := by
    rcases hCol with h2 | h3
    · simpa [h2] using hM.heldSync
    · simpa [h3] using hM.heldSync
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  have hNAm : m.card.exc = false ∧ m.archivedRecord = none :=
    hM.nonArchivedProps (by rcases hCol with h2 | h3 <;> omega)
  have hStepA : ∃ mA, Path MultiTakeoverStep s { s with members := setSlot s.members idx mA } ∧
      mA.taskID = m.taskID ∧ mA.goal = .deliver ∧ mA.card = m.card ∧
      mA.archivedRecord = none ∧
      mA.claim.held = true ∧ mA.claim.st = 2 ∧ 1 ≤ mA.claim.gen ∧
      mA.claim.gen ≤ s.bounds.maxClaimGen ∧ mA.cardRev = m.cardRev ∧
      mA.dispatch = m.dispatch := by
    by_cases hSt2 : m.claim.st = 2
    · refine ⟨m, ?_, rfl, hDel, rfl, hNAm.2, hHeld, hSt2, hM.heldGenPos hHeld, hM.claimGenBound, rfl, rfl⟩
      have hEq : { s with members := setSlot s.members idx m } = s := by
        cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
        exact list_set_getElem?_self hGet
      rw [hEq]; exact .nil _
    · have hGenRoom : m.claim.gen + 1 ≤ s.bounds.maxClaimGen := by
        rcases hClaimRoom with h2 | hr; exact absurd h2 hSt2; exact hr
      have hNotValid : ¬ServerClaim.Valid m.claim := fun ⟨h2, _⟩ => hSt2 h2
      have hTk : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
          ⟨"takeover", [natV m.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ =
          some (ServerClaim.enc ⟨m.claim.held, 2, m.claim.gen + 1, true⟩) := by
        rw [ServerClaim.step_takeover]
        simp [MultiBounds.claimParams, hM.claimGenBound, hHeld, hNotValid, hGenRoom]
      exact ⟨{ m with claim := ⟨m.claim.held, 2, m.claim.gen + 1, true⟩, cycleBound := false },
        .cons (.takeoverMember m.claim.gen 0 0 false hGet hTk) (.nil _),
        rfl, hDel, rfl, hNAm.2, hHeld, rfl, by dsimp; omega, hGenRoom, rfl, rfl⟩
  obtain ⟨mA, pA, _, hDelA, hCardA, hArchA, hHeldA, hStA, hGenPosA, hGenBndA, hRevA, hDpA⟩ := hStepA
  let sA := { s with members := setSlot s.members idx mA }
  have hInvA := path_preserves_inv pA hInv
  have hGetA : sA.members[idx]? = some mA := by simp [sA, setSlot, List.getElem?_set_self hLt]
  have hMA := hInvA.membersValid mA (List.mem_of_getElem? hGetA)
  have hStepB : ∃ mB, Path MultiTakeoverStep sA { s with members := setSlot s.members idx mB } ∧
      mB.goal = .deliver ∧ mB.card = m.card ∧ mB.archivedRecord = none ∧
      mB.claim = mA.claim ∧ mB.cardRev = m.cardRev ∧
      mB.dispatch.bound = false ∧ mB.dispatch.round = m.dispatch.round := by
    by_cases hBnd : mA.dispatch.bound = false
    · exact ⟨mA, .nil _, hDelA, hCardA, hArchA, rfl, hRevA, hBnd, by rw [hDpA]⟩
    · have hBndT : mA.dispatch.bound = true := by cases hb : mA.dispatch.bound <;> simp_all
      have hOpen := hMA.dpBoundOpen hBndT
      have hFenced : Dispatch.Fenced mA.dispatch mA.dispatch.round mA.dispatch.epoch :=
        ⟨hBndT, hOpen.2.2.2.1, hOpen.2.2.2.2, rfl, rfl⟩
      have hNot4 : mA.dispatch.ph ≠ 4 := by rcases hOpen.1 with h1 | h3 <;> omega
      have hNotLeg : ¬Dispatch.Leg mA.dispatch := by
        unfold Dispatch.Leg; rcases hOpen.1 with h1 | h3 <;> omega
      have hEnd : step Dispatch.M sA.bounds.dispatchParams (Dispatch.enc mA.dispatch)
          ⟨"end", [natV mA.dispatch.round, natV mA.dispatch.epoch, boolV true, boolV true, boolV true,
            boolV true, boolV false]⟩ =
          some (Dispatch.enc ⟨mA.dispatch.round, mA.dispatch.epoch, false, 6, mA.dispatch.kd, true,
            mA.dispatch.racc, mA.dispatch.rcmp, mA.dispatch.grant, mA.dispatch.settled⟩) := by
        rw [Dispatch.step_end]
        simp [MultiBounds.dispatchParams, sA, hMA.dpBound.2.2.1, hMA.dpBound.2.2.2, hFenced, hNot4,
          hOpen.2.2.1, hNotLeg]
      let mB : MemberSlot := { mA with
        dispatch := ⟨mA.dispatch.round, mA.dispatch.epoch, false, 6, mA.dispatch.kd, true,
          mA.dispatch.racc, mA.dispatch.rcmp, mA.dispatch.grant, mA.dispatch.settled⟩ }
      have hSetEq : setSlot sA.members idx mB = setSlot s.members idx mB := setSlot_setSlot s.members idx mA mB
      refine ⟨mB, ?_, hDelA, hCardA, hArchA, rfl, hRevA, rfl, by dsimp [mB]; rw [hDpA]⟩
      have hS := MultiTakeoverStep.endWrap true false hGetA hEnd
      simpa [sA, mB, hSetEq] using Path.cons hS (.nil _)
  obtain ⟨mB, pB, hDelB, hCardB, hArchB, hClB, hRevB, hUnbndB, hRndB⟩ := hStepB
  let sB := { s with members := setSlot s.members idx mB }
  have hGetB : sB.members[idx]? = some mB := by simp [sB, setSlot, List.getElem?_set_self hLt]
  have hWrite : step ServerClaim.M sB.bounds.claimParams (ServerClaim.enc mB.claim)
      ⟨"write", [natV mB.claim.gen, natV mB.claim.gen, boolV false]⟩ = some (ServerClaim.enc mB.claim) := by
    rw [ServerClaim.step_write]
    simp [MultiBounds.claimParams, sB, ServerClaim.Holder, hClB, hGenBndA, hStA]
  have hStand : step ServerClaim.M sB.bounds.claimParams (ServerClaim.enc mB.claim)
      ⟨"standing", [natV mB.claim.gen]⟩ = some (ServerClaim.enc mB.claim) := by
    rw [ServerClaim.step_standing]
    simp [MultiBounds.claimParams, sB, ServerClaim.Standing, hClB, hGenBndA, hStA]
  have hPub : step ServerDelivery.M sB.bounds.deliveryParams (ServerDelivery.enc mB.delivery)
      ⟨"publish", [boolV true, boolV true, boolV false, natV mB.claim.gen, natV mB.claim.gen,
        natV (mB.cardRev + 1), natV (mB.cardRev + 1)]⟩ =
      some (ServerDelivery.enc ⟨1, mB.claim.gen, mB.cardRev + 1, 1, true⟩) := by
    rw [ServerDelivery.step_publish]
    have hGenNe0 : mA.claim.gen ≠ 0 := by omega
    have hRevLe : mB.cardRev + 1 ≤ s.bounds.maxDeliveryRev := by rw [hRevB]; exact hRevRoom
    simp [MultiBounds.deliveryParams, sB, hClB, hGenBndA, hRevLe, hGenNe0]
  have hMemPub : memberAccepts "publication"
      [(1 : Nat) != 0, (1 : Nat) == 2, (mB.cardRev + 1) == (mB.cardRev + 1),
       mB.claim.gen == mB.claim.gen, mB.claim.gen == mB.claim.gen] = true := by
    rw [memberAccepts_publication_iff]; simp
  rcases hCol with hCol2 | hCol3
  · have hColB2 : mB.card.col = 2 := by rw [hCardB, hCol2]
    have hMove := card_move_step mB.card 3 (by unfold CardLifecycle.Table; omega)
    let m1 : MemberSlot := { mB with
      card := ⟨3, true, mB.card.dec, CardLifecycle.excludedAfter mB.card 3 true⟩
      delivery := ⟨1, mB.claim.gen, mB.cardRev + 1, 1, true⟩
      cardRev := mB.cardRev + 1
      cycleBound := true }
    have hSetEq : setSlot sB.members idx m1 = setSlot s.members idx m1 := setSlot_setSlot s.members idx mB m1
    have hStepC := MultiTakeoverStep.submitMember mB.claim.gen mB.claim.gen hGetB hColB2
      hUnbndB hWrite hStand hMove hPub hMemPub
    have hExc3 : CardLifecycle.excludedAfter mB.card 3 true = false := by
      unfold CardLifecycle.excludedAfter; simp [hCardB, hNAm.1]
    refine ⟨{ s with members := setSlot s.members idx m1 }, m1,
      (pA.append pB).append (by simpa [sB, m1, hSetEq] using Path.cons hStepC (.nil _)), rfl, ?_⟩
    dsimp only [SlotNormalized, m1]; rw [hDelB]; dsimp only
    exact .inr ⟨rfl, hExc3, hClB ▸ hHeldA, hClB ▸ hStA, hArchB, hClB ▸ hGenBndA, rfl, rfl, rfl,
      hRevB ▸ hRevRoom, rfl, hUnbndB, hRndB ▸ hRoundRoom, hEpochRoom⟩
  · have hColB3 : mB.card.col = 3 := by rw [hCardB, hCol3]
    let m1 : MemberSlot := { mB with
      delivery := ⟨1, mB.claim.gen, mB.cardRev + 1, 1, true⟩
      cardRev := mB.cardRev + 1
      cycleBound := true }
    have hSetEq : setSlot sB.members idx m1 = setSlot s.members idx m1 := setSlot_setSlot s.members idx mB m1
    have hStepC := MultiTakeoverStep.republishMember mB.claim.gen mB.claim.gen hGetB hDelB hColB3
      hUnbndB hWrite hStand hPub hMemPub
    refine ⟨{ s with members := setSlot s.members idx m1 }, m1,
      (pA.append pB).append (by simpa [sB, m1, hSetEq] using Path.cons hStepC (.nil _)), rfl, ?_⟩
    dsimp only [SlotNormalized, m1]; rw [hDelB]; dsimp only
    exact .inr ⟨hColB3, hCardB ▸ hNAm.1, hClB ▸ hHeldA, hClB ▸ hStA, hArchB, hClB ▸ hGenBndA, rfl, rfl, rfl,
      hRevB ▸ hRevRoom, rfl, hUnbndB, hRndB ▸ hRoundRoom, hEpochRoom⟩

private theorem normalize_slot_at (s : MultiState) (idx : Nat) (m : MemberSlot)
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m)
    (hGenRoom : m.claim.gen + 1 ≤ s.bounds.maxClaimGen)
    (hRevRoom : m.cardRev + 2 ≤ s.bounds.maxDeliveryRev)
    (hRoundRoom : m.dispatch.round + 1 ≤ s.bounds.maxRound)
    (hEpochRoom : m.dispatch.epoch + 1 ≤ s.bounds.maxEpoch) :
    ∃ s1 m1, Path MultiTakeoverStep s s1 ∧
      s1 = { s with members := setSlot s.members idx m1 } ∧
      SlotNormalized s.bounds m1 := by
  have hM := hInv.membersValid m (List.mem_of_getElem? hGet)
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  cases hG : m.goal with
  | cancel =>
    have hCan := hM.cancelProps hG
    by_cases hCol5 : m.card.col = 5
    · have hArch := hM.archivedProps hCol5
      refine ⟨s, m, .nil _, ?_, ?_⟩
      · cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
        exact (list_set_getElem?_self hGet).symm
      · simp only [SlotNormalized, hG]
        exact ⟨hCol5, hArch.2.1, hArch.2.2.1, hArch.2.2.2.1, hArch.2.2.2.2.1⟩
    · have hColLt4 : m.card.col < 4 := by have := hM.colBound; omega
      have hMove := card_move_step m.card 5 (by unfold CardLifecycle.Table; omega)
      have hExc : CardLifecycle.excludedAfter m.card 5 true = true := by
        have hNe4 : m.card.col ≠ 4 := by omega
        simp [CardLifecycle.excludedAfter, hNe4]
      have hGuard := cancelEvidenceGuard_of_cancelled (m := m) (by omega)
      have hRetain : memberAccepts "retainWithdrawal"
          [m.inGroup, (⟨5, true, m.card.dec, CardLifecycle.excludedAfter m.card 5 true⟩ : CardLifecycle.Card).col == 5] = true := by
        rw [memberAccepts_retainWithdrawal_iff]; exact ⟨hM.inGroupTrue, rfl⟩
      by_cases hH : m.claim.held = false
      · let m1 : MemberSlot := { m with
          card := ⟨5, true, m.card.dec, CardLifecycle.excludedAfter m.card 5 true⟩
          archivedRecord := some cancelledRecord
          receiptGen := none
          receiptMemberGen := none }
        have hStep := MultiTakeoverStep.archiveCancelMember cancelledRecord hGet hG hColLt4 hGuard hRetain
          hMove (.inl ⟨hH, rfl⟩)
        refine ⟨{ s with members := setSlot s.members idx m1 }, m1, .cons hStep (.nil _), rfl, ?_⟩
        dsimp only [SlotNormalized, m1]; rw [hG]; dsimp only
        exact ⟨rfl, hExc, hH, rfl, rfl⟩
      · have hHT : m.claim.held = true := by cases hh : m.claim.held <;> simp_all
        let cl1 : ServerClaim.Cl := ⟨false, if m.claim.st = 0 then 0 else 4, m.claim.gen, m.claim.live⟩
        have hLeave : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
            ⟨"leave", [natV m.claim.gen, natV m.claim.gen, boolV true]⟩ = some (ServerClaim.enc cl1) := by
          rw [ServerClaim.step_leave]
          have hAuth : ServerClaim.Holder m.claim m.claim.gen m.claim.gen ∨
              ServerClaim.LeaseInvalid m.claim m.claim.gen m.claim.gen := by
            by_cases h2 : m.claim.st = 2
            · exact .inl ⟨h2, rfl, rfl⟩
            · exact .inr (.inl h2)
          simp [MultiBounds.claimParams, hM.claimGenBound, hHT, hAuth, cl1]
        let m1 : MemberSlot := { m with
          card := ⟨5, true, m.card.dec, CardLifecycle.excludedAfter m.card 5 true⟩
          claim := cl1
          archivedRecord := some cancelledRecord
          receiptGen := none
          receiptMemberGen := none }
        have hStep := MultiTakeoverStep.archiveCancelMember cancelledRecord hGet hG hColLt4 hGuard hRetain
          hMove (.inr ⟨hHT, hLeave⟩)
        refine ⟨{ s with members := setSlot s.members idx m1 }, m1, .cons hStep (.nil _), rfl, ?_⟩
        dsimp only [SlotNormalized, m1]; rw [hG]; dsimp only
        exact ⟨rfl, hExc, rfl, rfl, rfl⟩
  | deliver =>
    have hDel := hM.deliverProps hG
    by_cases hCol4 : m.card.col = 4
    · obtain ⟨hH, hBnd, hRcmp, hSet, _, rg, ce, hRec⟩ := hDel.2 hCol4
      refine ⟨s, m, .nil _, ?_, ?_⟩
      · cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
        exact (list_set_getElem?_self hGet).symm
      · simp only [SlotNormalized, hG]
        exact .inl ⟨hCol4, hH, hBnd, hRcmp, hSet, by simp [hRec.1]⟩
    · have hColLt4 : m.card.col < 4 := by have := hM.colBound; have := hDel.1; omega
      by_cases hCol23 : m.card.col = 2 ∨ m.card.col = 3
      · exact normalize_deliver_from_held s idx m hInv hGet hG hCol23 (.inr hGenRoom)
          (by omega) hRoundRoom (by omega)
      · have hStepTodo : ∃ mT, Path MultiTakeoverStep s { s with members := setSlot s.members idx mT } ∧
            mT.goal = .deliver ∧ mT.card.col = 1 ∧ mT.claim = m.claim ∧
            mT.cardRev = m.cardRev ∧ mT.dispatch = m.dispatch := by
          by_cases h0 : m.card.col = 0
          · have hMove := card_move_step m.card 1 (by unfold CardLifecycle.Table; omega)
            let mT : MemberSlot := { m with
              card := ⟨1, true, m.card.dec, CardLifecycle.excludedAfter m.card 1 true⟩ }
            exact ⟨mT, .cons (.advanceToTodo hGet h0 hMove) (.nil _), hG, rfl, rfl, rfl, rfl⟩
          · have h1 : m.card.col = 1 := by omega
            refine ⟨m, ?_, hG, h1, rfl, rfl, rfl⟩
            have hEq : { s with members := setSlot s.members idx m } = s := by
              cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
              exact list_set_getElem?_self hGet
            rw [hEq]; exact .nil _
        obtain ⟨mT, pT, hDelT, hColT1, hClT, hRevT, hDpT⟩ := hStepTodo
        let sT := { s with members := setSlot s.members idx mT }
        have hInvT := path_preserves_inv pT hInv
        have hGetT : sT.members[idx]? = some mT := by simp [sT, setSlot, List.getElem?_set_self hLt]
        have hMT := hInvT.membersValid mT (List.mem_of_getElem? hGetT)
        have hHeldF : mT.claim.held = false := by simpa [hColT1] using hMT.heldSync
        have hHeldFM : m.claim.held = false := hClT ▸ hHeldF
        have hMoveW := card_move_step mT.card 2 (by unfold CardLifecycle.Table; omega)
        have hClaim : step ServerClaim.M sT.bounds.claimParams (ServerClaim.enc mT.claim)
            ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc ⟨true, 2, mT.claim.gen + 1, true⟩) := by
          rw [ServerClaim.step_claim]
          simp [MultiBounds.claimParams, sT, hClT, hHeldFM, hGenRoom]
        let mW : MemberSlot := { mT with
          card := ⟨2, true, mT.card.dec, CardLifecycle.excludedAfter mT.card 2 true⟩
          claim := ⟨true, 2, mT.claim.gen + 1, true⟩ }
        have hSetEq : setSlot sT.members idx mW = setSlot s.members idx mW := setSlot_setSlot s.members idx mT mW
        let sW := { s with members := setSlot s.members idx mW }
        have hStepW := MultiTakeoverStep.claimMember hGetT hColT1 hMoveW hClaim
        have pW : Path MultiTakeoverStep s sW :=
          pT.append (by simpa [sT, sW, mW, hSetEq] using Path.cons hStepW (.nil _))
        have hInvW := path_preserves_inv pW hInv
        have hGetW : sW.members[idx]? = some mW := by simp [sW, setSlot, List.getElem?_set_self hLt]
        obtain ⟨s1, m1, p1, hEq1, hNorm1⟩ := normalize_deliver_from_held sW idx mW hInvW hGetW hDelT
          (.inl rfl) (.inl rfl) (by dsimp [sW, mW]; rw [hRevT]; omega)
          (by dsimp [sW, mW]; rw [hDpT]; exact hRoundRoom) (by dsimp [sW]; omega)
        have hSetEq1 : setSlot sW.members idx m1 = setSlot s.members idx m1 := setSlot_setSlot s.members idx mW m1
        refine ⟨s1, m1, pW.append p1, ?_, hNorm1⟩
        simpa [sW, hSetEq1] using hEq1

theorem normalize_prefix (k : Nat) :
    ∀ (s : MultiState), MultiInv s → k ≤ s.members.length →
      (∀ i m, i < k → s.members[i]? = some m →
        m.claim.gen + 1 ≤ s.bounds.maxClaimGen ∧ m.cardRev + 2 ≤ s.bounds.maxDeliveryRev ∧
        m.dispatch.round + 1 ≤ s.bounds.maxRound ∧ m.dispatch.epoch + 1 ≤ s.bounds.maxEpoch) →
      ∃ s1, Path MultiTakeoverStep s s1 ∧
        s1.bounds = s.bounds ∧ s1.review = s.review ∧ s1.coord = s.coord ∧
        s1.upload = s.upload ∧ s1.target = s.target ∧ s1.remote = s.remote ∧
        s1.inFlightPushes = s.inFlightPushes ∧ s1.committedExecs = s.committedExecs ∧
        s1.members.length = s.members.length ∧
        (∀ i m, i < k → s1.members[i]? = some m → SlotNormalized s.bounds m) ∧
        (∀ j, k ≤ j → s1.members[j]? = s.members[j]?) := by
  induction k with
  | zero =>
    intro s _ _ _
    exact ⟨s, .nil _, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl,
      fun _ _ h => absurd h (Nat.not_lt_zero _), fun _ _ => rfl⟩
  | succ k ih =>
    intro s hInv hLe hRoom
    obtain ⟨s0, p0, hB0, hRev0, hCo0, hUp0, hTg0, hRem0, hInf0, hCom0, hLen0, hNorm0, hUnch0⟩ :=
      ih s hInv (Nat.le_of_succ_le hLe) (fun i m hi => hRoom i m (Nat.lt_succ_of_lt hi))
    have hInv0 := path_preserves_inv p0 hInv
    have hLt : k < s.members.length := hLe
    obtain ⟨m, hGetS⟩ : ∃ m, s.members[k]? = some m := ⟨s.members[k], List.getElem?_eq_getElem hLt⟩
    have hGet0 : s0.members[k]? = some m := by rw [hUnch0 k (Nat.le_refl k), hGetS]
    obtain ⟨hGR, hRR, hDR, hER⟩ := hRoom k m (Nat.lt_succ_self k) hGetS
    obtain ⟨s1, m1, p1, hEq1, hNorm1⟩ := normalize_slot_at s0 k m hInv0 hGet0
      (hB0 ▸ hGR) (hB0 ▸ hRR) (hB0 ▸ hDR) (hB0 ▸ hER)
    have hLt0 : k < s0.members.length := by omega
    refine ⟨s1, p0.append p1, by rw [hEq1, hB0], by rw [hEq1, hRev0], by rw [hEq1, hCo0],
      by rw [hEq1, hUp0], by rw [hEq1, hTg0], by rw [hEq1, hRem0], by rw [hEq1, hInf0],
      by rw [hEq1, hCom0], by rw [hEq1]; simp [setSlot, hLen0], ?_, ?_⟩
    · intro i mi hi hGet1
      rw [hEq1] at hGet1
      by_cases hik : i = k
      · subst hik
        simp only [setSlot, List.getElem?_set_self hLt0, Option.some.injEq] at hGet1
        subst hGet1; exact hB0 ▸ hNorm1
      · simp only [setSlot, List.getElem?_set_ne (Ne.symm hik)] at hGet1
        exact hNorm0 i mi (by omega) hGet1
    · intro j hj
      rw [hEq1]
      have hNe : k ≠ j := by omega
      simp only [setSlot, List.getElem?_set_ne hNe]
      exact hUnch0 j (by omega)

/-! ## Phase 4: Finish every ready `.deliver` member through wrap-up -/

def SlotWrapReady (s : MultiState) (m : MemberSlot) : Prop :=
  match m.goal with
  | .cancel =>
    m.card.col = 5 ∧ m.card.exc = true ∧ m.claim.held = false ∧
    m.archivedRecord = some cancelledRecord ∧ m.receiptGen = none
  | .deliver =>
    m.card.col = 4 ∨
    (m.card.col = 3 ∧ m.claim.held = true ∧ m.claim.st = 2 ∧ m.claim.gen ≤ s.bounds.maxClaimGen ∧
      m.dispatch.bound = false ∧ m.dispatch.round + 1 ≤ s.bounds.maxRound ∧ 1 ≤ s.bounds.maxEpoch ∧
      ∃ rg ce, HasCurrentReceipt s m rg ce)

private theorem finish_slot_at (s : MultiState) (idx : Nat) (m : MemberSlot)
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m) (hReady : SlotWrapReady s m) :
    ∃ s1 m1, Path MultiTakeoverStep s s1 ∧
      s1 = { s with members := setSlot s.members idx m1 } ∧
      (m1.goal = .cancel → m1.card.col = 5) ∧ (m1.goal = .deliver → m1.card.col = 4) := by
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  cases hG : m.goal with
  | cancel =>
    simp only [SlotWrapReady, hG] at hReady
    refine ⟨s, m, .nil _, ?_, (fun _ => hReady.1), (fun h => by rw [hG] at h; cases h)⟩
    cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
    exact (list_set_getElem?_self hGet).symm
  | deliver =>
    simp only [SlotWrapReady, hG] at hReady
    rcases hReady with hCol4 | ⟨hCol3, hHeld, hSt2, hGenBnd, hUnbnd, hRndRoom, hEpRoom, rg, ce, hRec⟩
    · refine ⟨s, m, .nil _, ?_, (fun h => by rw [hG] at h; cases h), (fun _ => hCol4)⟩
      cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
      exact (list_set_getElem?_self hGet).symm
    · have hRecEx := hasCurrentReceipt_extract hRec
      have hCv := hInv.committedValid rg ce hRecEx.2.2.2.2.1
      have hRgNe0 : rg ≠ 0 := hCv.1
      have hRgLe : rg ≤ s.bounds.maxTargetGen := Nat.le_trans hCv.2.1 hInv.targetValid.2.2.2.2.1
      have hStand : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
          ⟨"standing", [natV m.claim.gen]⟩ = some (ServerClaim.enc m.claim) := by
        rw [ServerClaim.step_standing]
        simp [MultiBounds.claimParams, ServerClaim.Standing, hGenBnd, hSt2]
      have hWrapEv : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc ce.record)
          ⟨"wrapUp", [boolV false, boolV true, boolV true, natV rg, boolV true, boolV true, boolV true,
            boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc ce.record) := by
        rw [ServerIntegration.step_wrapUp]
        simp [MultiBounds.targetParams, hRgLe, hRgNe0, hCv.2.2.2.1, hCv.2.2.2.2.1,
          hCv.2.2.2.2.2.1, hCv.2.2.2.2.2.2.1]
      have hCompEv : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc ce.record)
          ⟨"completion", [boolV true, boolV false, boolV false, boolV false, boolV true, boolV true]⟩ =
          some (ServerIntegration.enc ce.record) := by
        rw [ServerIntegration.step_completion]
        simp [hCv.2.2.2.2.1, hCv.2.2.2.2.2.1, hCv.2.2.2.2.2.2.1, hCv.2.2.2.2.2.2.2]
      -- Step 1: prepareWrap
      let dpP : Dispatch.Dp := ⟨m.dispatch.round + 1, 1, true, 1, 2, false, false, false, false, false⟩
      have hPrep : step Dispatch.M s.bounds.dispatchParams (Dispatch.enc m.dispatch)
          ⟨"prepare", [enumV 2, enumV 1, boolV true, boolV true]⟩ = some (Dispatch.enc dpP) := by
        rw [Dispatch.step_prepare]
        simp [MultiBounds.dispatchParams, hUnbnd, hRndRoom, hEpRoom, dpP]
      let mP := { m with dispatch := dpP }
      let sP := { s with members := setSlot s.members idx mP }
      have hStep1 : MultiTakeoverStep s sP :=
        .prepareWrap hGet hCol3 hStand hRec hWrapEv hPrep
      -- Step 2: acceptWrap
      have hGetP : sP.members[idx]? = some mP := by simp [sP, setSlot, List.getElem?_set_self hLt]
      have hWriteP : step ServerClaim.M sP.bounds.claimParams (ServerClaim.enc mP.claim)
          ⟨"write", [natV mP.claim.gen, natV mP.claim.gen, boolV false]⟩ = some (ServerClaim.enc mP.claim) := by
        rw [ServerClaim.step_write]
        simp [MultiBounds.claimParams, sP, mP, ServerClaim.Holder, hGenBnd, hSt2]
      let dpA : Dispatch.Dp := { dpP with ph := 3, racc := true }
      have hAcc : step Dispatch.M sP.bounds.dispatchParams (Dispatch.enc mP.dispatch)
          ⟨"accept", [natV mP.dispatch.round, natV mP.dispatch.epoch, boolV true, boolV true, boolV true]⟩ =
          some (Dispatch.enc dpA) := by
        rw [Dispatch.step_accept]
        simp [MultiBounds.dispatchParams, sP, mP, dpP, dpA, Dispatch.Fenced, Dispatch.Pend, hRndRoom, hEpRoom]
      have hMove2 := card_move_step mP.card 2 (by unfold CardLifecycle.Table; dsimp [mP]; omega)
      let c2 : CardLifecycle.Card := ⟨2, true, mP.card.dec, CardLifecycle.excludedAfter mP.card 2 true⟩
      let mA := { mP with dispatch := dpA, card := c2 }
      let sA := { s with members := setSlot s.members idx mA }
      have hSetPA : setSlot sP.members idx mA = setSlot s.members idx mA := setSlot_setSlot s.members idx mP mA
      have hStep2 : MultiTakeoverStep sP sA := by
        have h := MultiTakeoverStep.acceptWrap mP.claim.gen mP.claim.gen hGetP hCol3 hWriteP hAcc hMove2
        simpa [sP, sA, hSetPA, mA, c2] using h
      -- Step 3: finishMember
      have hGetA : sA.members[idx]? = some mA := by simp [sA, setSlot, List.getElem?_set_self hLt]
      have hRecA : HasCurrentReceipt sA mA rg ce := by
        refine ⟨hRec.1, hRec.2.1, hRec.2.2.1, ?_, hRec.2.2.2.2⟩
        rw [memberAccepts_receiptMember_iff]
        exact ⟨by simp [hRecEx.2.2.2.2.2.2.1, hRecEx.2.2.2.2.2.2.2.1, hRecEx.2.2.2.2.2.2.2.2.1, hRecEx.2.2.2.2.2.2.2.2.2.1],
          by simp [mA, mP, c2, hG], by simp [mA, mP, hRecEx.2.2.2.2.2.2.2.2.2.2]⟩
      have hWrapIdA : completionAccepts "wrapIdentity"
          [boolV false, boolV (ce.memberGens mA.taskID == some mA.claim.gen),
           boolV (mA.receiptGen == some rg), boolV (mA.receiptMemberGen == some mA.claim.gen)] = true := by
        rw [completionAccepts_wrapIdentity_iff]
        right
        exact ⟨by simp [mA, mP, hRecEx.2.2.2.2.2.2.2.2.2.2], by simp [mA, mP, hRecEx.2.2.1],
          by simp [mA, mP, hRecEx.2.2.2.1]⟩
      let dpC : Dispatch.Dp := { dpA with ph := 4, rcmp := true }
      let dpS : Dispatch.Dp := { dpC with bound := false, settled := true }
      have hDpComp : step Dispatch.M sA.bounds.dispatchParams (Dispatch.enc mA.dispatch)
          ⟨"complete", [natV mA.dispatch.round, natV mA.dispatch.epoch, boolV true, boolV true, boolV true,
            boolV true, boolV true, boolV true, boolV false, enumV 0]⟩ = some (Dispatch.enc dpC) := by
        rw [Dispatch.step_complete]
        simp [MultiBounds.dispatchParams, sA, mA, dpA, dpP, dpC, Dispatch.Fenced, hRndRoom, hEpRoom]
      have hDpSet : step Dispatch.M sA.bounds.dispatchParams (Dispatch.enc dpC)
          ⟨"settle", [natV dpC.round, natV dpC.epoch, boolV true, enumV 0, boolV true]⟩ =
          some (Dispatch.enc dpS) := by
        rw [Dispatch.step_settle]
        simp [MultiBounds.dispatchParams, sA, dpC, dpA, dpP, dpS, Dispatch.Fenced, hRndRoom, hEpRoom]
      let clF : ServerClaim.Cl := ⟨false, 4, m.claim.gen, m.claim.live⟩
      have hLeave : step ServerClaim.M sA.bounds.claimParams (ServerClaim.enc mA.claim)
          ⟨"leave", [natV mA.claim.gen, natV mA.claim.gen, boolV false]⟩ = some (ServerClaim.enc clF) := by
        rw [ServerClaim.step_leave]
        simp [MultiBounds.claimParams, sA, mA, mP, ServerClaim.Holder, hGenBnd, hHeld, hSt2, clF]
      have hMove4 := card_move_step mA.card 4 (by unfold CardLifecycle.Table; dsimp [mA, c2]; omega)
      let c4 : CardLifecycle.Card := ⟨4, true, mA.card.dec, CardLifecycle.excludedAfter mA.card 4 true⟩
      have hDoneResA : completionAccepts "explicitResult"
          [enumV (if c4.col == 4 then 2 else 0), enumV (resultCode .completed), boolV (mA.card.col == 4)] = true := by
        dsimp [c4, mA, c2, resultCode]; decide
      let mF := { mA with dispatch := dpS, claim := clF, card := c4, doneResult := some .completed }
      let sF := { s with members := setSlot s.members idx mF }
      have hSetAF : setSlot sA.members idx mF = setSlot s.members idx mF := setSlot_setSlot s.members idx mA mF
      have hStep3 : MultiTakeoverStep sA sF := by
        have h := MultiTakeoverStep.finishMember mA.claim.gen mA.claim.gen .completed hGetA rfl hRecA
          hWrapIdA hDoneResA hCompEv hWrapEv hDpComp hDpSet hLeave hMove4
        simpa [sA, sF, hSetAF, mF, c4] using h
      exact ⟨sF, mF, .cons hStep1 (.cons hStep2 (.cons hStep3 (.nil _))), rfl,
        (fun h => by dsimp [mF, mA, mP] at h; rw [hG] at h; cases h), (fun _ => rfl)⟩

private theorem finish_prefix (k : Nat) :
    ∀ (s : MultiState), MultiInv s → k ≤ s.members.length →
      (∀ i m, i < k → s.members[i]? = some m → SlotWrapReady s m) →
      ∃ s1, Path MultiTakeoverStep s s1 ∧
        s1.bounds = s.bounds ∧ s1.remote = s.remote ∧ s1.committedExecs = s.committedExecs ∧
        s1.members.length = s.members.length ∧
        (∀ i m, i < k → s1.members[i]? = some m →
          (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4)) ∧
        (∀ j, k ≤ j → s1.members[j]? = s.members[j]?) := by
  induction k with
  | zero =>
    intro s _ _ _
    exact ⟨s, .nil _, rfl, rfl, rfl, rfl,
      fun _ _ h => absurd h (Nat.not_lt_zero _), fun _ _ => rfl⟩
  | succ k ih =>
    intro s hInv hLe hReady
    obtain ⟨s0, p0, hB0, hRem0, hCom0, hLen0, hTerm0, hUnch0⟩ :=
      ih s hInv (Nat.le_of_succ_le hLe) (fun i m hi => hReady i m (Nat.lt_succ_of_lt hi))
    have hInv0 := path_preserves_inv p0 hInv
    have hLt : k < s.members.length := hLe
    obtain ⟨m, hGetS⟩ : ∃ m, s.members[k]? = some m := ⟨s.members[k], List.getElem?_eq_getElem hLt⟩
    have hGet0 : s0.members[k]? = some m := by rw [hUnch0 k (Nat.le_refl k), hGetS]
    have hReadyS := hReady k m (Nat.lt_succ_self k) hGetS
    have hReady0 : SlotWrapReady s0 m := by
      cases hG : m.goal with
      | cancel => simpa [SlotWrapReady, hG] using hReadyS
      | deliver =>
        simp only [SlotWrapReady, hG] at hReadyS ⊢
        rcases hReadyS with h4 | ⟨h3, hH, hSt, hGB, hUb, hRR, hER, rg, ce, hRec⟩
        · exact .inl h4
        · refine .inr ⟨h3, hH, hSt, hB0 ▸ hGB, hUb, hB0 ▸ hRR, hB0 ▸ hER, rg, ce,
            hRec.1, hCom0 ▸ hRec.2.1, hRec.2.2⟩
    obtain ⟨s1, m1, p1, hEq1, hCan1, hDel1⟩ := finish_slot_at s0 k m hInv0 hGet0 hReady0
    have hLt0 : k < s0.members.length := by omega
    refine ⟨s1, p0.append p1, by rw [hEq1, hB0], by rw [hEq1, hRem0], by rw [hEq1, hCom0],
      by rw [hEq1]; simp [setSlot, hLen0], ?_, ?_⟩
    · intro i mi hi hGet1
      rw [hEq1] at hGet1
      by_cases hik : i = k
      · subst hik
        simp only [setSlot, List.getElem?_set_self hLt0, Option.some.injEq] at hGet1
        subst hGet1; exact ⟨hCan1, hDel1⟩
      · simp only [setSlot, List.getElem?_set_ne (Ne.symm hik)] at hGet1
        exact hTerm0 i mi (by omega) hGet1
    · intro j hj
      rw [hEq1]
      have hNe : k ≠ j := by omega
      simp only [setSlot, List.getElem?_set_ne hNe]
      exact hUnch0 j (by omega)

/-! ## Phase 5: Terminal outcome read-back -/

private theorem slotOutcome_of_terminal {s : MultiState} {m : MemberSlot}
    (hInv : SlotInv s m)
    (hTerm : (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4)) :
    slotOutcome s m = some m.goal := by
  cases hG : m.goal with
  | cancel =>
    have hCol5 := hTerm.1 hG
    have hArch := hInv.archivedProps hCol5
    simp [slotOutcome, hG, hCol5, hArch.2.1, hArch.2.2.1, hArch.2.2.2.1, hArch.2.2.2.2.1]
  | deliver =>
    have hCol4 := hTerm.2 hG
    obtain ⟨hH, _, hRcmp, hSet, hDoneRes, rg, ce, hRec⟩ := (hInv.deliverProps hG).2 hCol4
    have hEx := hasCurrentReceipt_extract hRec
    simp [slotOutcome, hG, hCol4, hH, hRcmp, hSet, hDoneRes, hEx.2.2.1, hEx.2.2.2.1, hEx.2.2.2.2.1,
      hEx.2.2.2.2.2.2.1, hEx.2.2.2.2.2.2.2.1, hEx.2.2.2.2.2.2.2.2.1,
      hEx.2.2.2.2.2.2.2.2.2.1, hEx.2.2.2.2.2.2.2.2.2.2]

private theorem all_terminal_outcomes {s : MultiState} (hInv : MultiInv s)
    (hAll : ∀ m ∈ s.members, (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4)) :
    multiOutcomes s = some (MultiTakeoverModel.goals s) := by
  unfold multiOutcomes MultiTakeoverModel.goals
  have hEach : ∀ m ∈ s.members, slotOutcome s m = some m.goal :=
    fun m hm => slotOutcome_of_terminal (hInv.membersValid m hm) (hAll m hm)
  have hAux : ∀ ms : List MemberSlot, (∀ m ∈ ms, slotOutcome s m = some m.goal) →
      ms.mapM (slotOutcome s) = some (ms.map (·.goal)) := by
    intro ms
    induction ms with
    | nil => intro _; rfl
    | cons m rest ih =>
      intro hM
      have hm := hM m (List.mem_cons_self ..)
      have hrest := ih (fun x hx => hM x (List.mem_cons_of_mem _ hx))
      simp [List.mapM_cons, hm, hrest]
  exact hAux s.members hEach

/-! ## Top-level general multi-takeover progress theorem -/

/-- Explicit substantive preconditions required for the generalized
multi-takeover progress continuation (`PMQA-011` Scheme 1):
1. `headroom`: bounded `uint64` counter headroom for the completion suffix.
2. `noCancelLanded`: under cumulative Git ancestry (`applyRemoteCAS` appending
   `r.landedRoster ++ roster`), no `.cancel` member's work has already landed on
   the remote target (`NoCancelLanded s`). Normal deliverable member takeovers
   (including AFTER a push landed and BEFORE confirmation!) satisfy
   `NoCancelLanded s` and converge by re-integrating from `ref → ref + 1`; ONLY
   prefixes where a withdrawn/cancelled member's work already entered Git history
   are excluded (and proved permanently unconfirmable by
   `tainted_remote_permanently_blocks_confirm`). -/
structure MultiTakeoverTCB (s : MultiState) : Prop where
  headroom : HasSuffixRoom s
  noCancelLanded : NoCancelLanded s

/-- General reachable progress theorem for arbitrary finite rosters (`≤ 256` inline
and `> 256` protocol-8 paged upload) and arbitrary finite interleaved takeovers
(including post-push deliverable member takeovers!) plus multi-push CAS races.
From ANY reachable prefix `s` with `MultiTakeoverTCB s` (`HasSuffixRoom s` and
`NoCancelLanded s`), reaches `multiOutcomes t = some gs` preserving
`committedExecs`, `remote.advances = remote.ref`, `reviewed ↔ 0 < ref`,
`advances ≤ s.remote.advances + 1`, exact global single-advance
`t.remote.advances = if t.remote.reviewed then 1 else 0` when starting from
`s.remote.reviewed = false`, and zero extra pushes (`t.remote = s.remote`) when
`s` is already normalized and `remoteRosterClean`. -/
theorem multi_takeover_reachable_progress
    (bounds : MultiBounds) (gs : List Goal) (startID : Nat := 1) {s : MultiState}
    (hPref : Path MultiTakeoverStep (initialState bounds gs startID) s)
    (tcb : MultiTakeoverTCB s) :
    ∃ t : MultiState,
      Path MultiTakeoverStep s t ∧
      multiOutcomes t = some gs ∧
      (∀ g ce, s.committedExecs g = some ce → t.committedExecs g = some ce) ∧
      t.remote.advances = t.remote.ref ∧
      (t.remote.reviewed = true ↔ 0 < t.remote.ref) ∧
      t.remote.advances ≤ s.remote.advances + 1 ∧
      NoCancelLanded t ∧
      (s.remote.reviewed = false → t.remote.advances = if t.remote.reviewed then 1 else 0) ∧
      ((∀ m ∈ s.members, SlotNormalized s.bounds m) → remoteRosterClean s.remote s.members = true →
        t.remote = s.remote) := by
  have hInvS := path_preserves_inv hPref (initialState_inv bounds gs startID)
  have hGoalsInit : MultiTakeoverModel.goals (initialState bounds gs startID) = gs := by
    unfold MultiTakeoverModel.goals initialState initSlots; rw [List.map_map]
    exact list_map_fst_zipIdx gs startID
  have hGoalsS : MultiTakeoverModel.goals s = gs :=
    (multi_takeover_preserves_intent hPref).1.symm.trans hGoalsInit
  -- Phase 0: abort any in-progress stale upload so upload = none
  have hP0 : ∃ s0, Path MultiTakeoverStep s s0 ∧ s0.upload = none ∧
      s0.bounds = s.bounds ∧ s0.members = s.members ∧ s0.review = s.review ∧
      s0.coord = s.coord ∧ s0.target = s.target ∧ s0.remote = s.remote ∧
      s0.committedExecs = s.committedExecs := by
    cases hU : s.upload with
    | none => exact ⟨s, .nil _, hU, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
    | some u => exact ⟨{ s with upload := none }, .cons (.abortUpload hU) (.nil _),
        rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  obtain ⟨s0, p0, hUp0, hB0, hMem0, _, hCo0, hTg0, hRem0, _⟩ := hP0
  have hInv0 := path_preserves_inv p0 hInvS
  have hRoom0 := tcb.headroom
  -- Phase 1: normalize all member slots (no-op if already normalized)
  have hP1 : ∃ s1, Path MultiTakeoverStep s0 s1 ∧ s1.bounds = s0.bounds ∧
      s1.coord = s0.coord ∧ s1.upload = s0.upload ∧ s1.target = s0.target ∧
      s1.remote = s0.remote ∧ (∀ m ∈ s1.members, SlotNormalized s1.bounds m) ∧
      ((∀ m ∈ s0.members, SlotNormalized s0.bounds m) → s1.members = s0.members) := by
    by_cases hAlr : ∀ m ∈ s0.members, SlotNormalized s0.bounds m
    · exact ⟨s0, .nil _, rfl, rfl, rfl, rfl, rfl, hAlr, fun _ => rfl⟩
    · obtain ⟨s1, p1, hB1, _, hCo1, hUp1, hTg1, hRem1, _, _, _, hNorm1, _⟩ :=
        normalize_prefix s0.members.length s0 hInv0 (Nat.le_refl _) (fun i m _ hGet => by
          simpa [hB0] using hRoom0.memberRoom m (hMem0 ▸ List.mem_of_getElem? hGet))
      refine ⟨s1, p1, hB1, hCo1, hUp1, hTg1, hRem1, fun m hm => ?_, fun h => absurd h hAlr⟩
      obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
      have hL : s1.members.length = s0.members.length := by
        simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_preserves_intent p1).1.symm
      exact hB1 ▸ hNorm1 i _ (by omega) (List.getElem?_eq_getElem hi)
  obtain ⟨s1, p1, hB1, hCo1, hUp1, hTg1, hRem1, hAllNorm1, hId1⟩ := hP1
  have hInv1 := path_preserves_inv p1 hInv0
  have hGoals1 : MultiTakeoverModel.goals s1 = gs :=
    (multi_takeover_preserves_intent (p0.append p1)).1.symm.trans hGoalsS
  -- Phase 2: check if any `.deliver` member is still unfinished (col = 3)
  by_cases hAnyUnfin : ∃ m ∈ s1.members, m.goal = .deliver ∧ m.card.col = 3
  · -- Phase 3: seal review, stand coordinator, reserve (inline or paged), push if needed, confirm
    obtain ⟨mUnf, hmUnf, hGUnf, hCol3Unf⟩ := hAnyUnfin
    have hLive1 : 0 < (MultiTakeoverModel.goals s1).count .deliver :=
      List.count_pos_iff.mpr (List.mem_map.mpr ⟨mUnf, hmUnf, hGUnf⟩)
    have hP3a : ∃ s2, Path MultiTakeoverStep s1 s2 ∧ s2.review = .reviewed ∧
        s2.bounds = s1.bounds ∧ s2.members = s1.members ∧ s2.coord = s1.coord ∧
        s2.upload = none ∧ s2.target = s1.target ∧ s2.remote = s1.remote := by
      cases hR : s1.review with
      | reviewed => exact ⟨s1, .nil _, hR, rfl, rfl, rfl, hUp1.trans hUp0, rfl, rfl⟩
      | intake => exact ⟨{ s1 with review := .reviewed },
          .cons (.sealReview hR hLive1 (fun m hm => slotNormalized_ready (hAllNorm1 m hm))) (.nil _),
          rfl, rfl, rfl, rfl, hUp1.trans hUp0, rfl, rfl⟩
    obtain ⟨s2, p3a, hRev2, hB2, hMem2, hCo2, hUp2, hTg2, hRem2⟩ := hP3a
    have hInv2 := path_preserves_inv p3a hInv1
    have hCoordRoom2 : s2.coord.gen + 1 ≤ s2.bounds.maxCoordGen := by
      rw [hCo2, hCo1, hCo0, hB2, hB1, hB0]; exact hRoom0.coordGenRoom
    have hP3b : ∃ s3, Path MultiTakeoverStep s2 s3 ∧ s3.coord.st = 1 ∧
        s3.coord.gen ≤ s3.bounds.maxCoordGen ∧ s3.review = .reviewed ∧
        s3.bounds = s2.bounds ∧ s3.members = s2.members ∧ s3.upload = none ∧
        s3.target = s2.target ∧ s3.remote = s2.remote := by
      by_cases hC1 : s2.coord.st = 1
      · exact ⟨s2, .nil _, hC1, hInv2.coordValid.2.2, hRev2, rfl, rfl, hUp2, rfl, rfl⟩
      · have hNotV : ¬ServerGroupLease.Valid s2.coord := fun ⟨h1, _⟩ => hC1 h1
        have hClC : step ServerGroupLease.M s2.bounds.coordParams (ServerGroupLease.enc s2.coord)
            ⟨"claim", [boolV false, natV 0, natV 0, boolV false, boolV false, natV s2.coord.gen,
              boolV true, boolV true]⟩ = some (ServerGroupLease.enc ⟨1, s2.coord.gen + 1, true⟩) := by
          rw [ServerGroupLease.step_claim]
          simp [MultiBounds.coordParams, hInv2.coordValid.2.2, hNotV, hCoordRoom2]
        exact ⟨{ s2 with coord := ⟨1, s2.coord.gen + 1, true⟩ },
          .cons (.claimCoord s2.coord.gen true true hClC) (.nil _),
          rfl, hCoordRoom2, hRev2, rfl, rfl, hUp2, rfl, rfl⟩
    obtain ⟨s3, p3b, hCSt3, hCGen3, hRev3, hB3, hMem3, hUp3, hTg3, hRem3⟩ := hP3b
    have hInv3 := path_preserves_inv p3b hInv2
    have hP3c : ∃ s4, Path MultiTakeoverStep s3 s4 ∧ ¬ServerIntegration.Valid s4.target ∧
        s4.coord = s3.coord ∧ s4.review = .reviewed ∧ s4.bounds = s3.bounds ∧
        s4.members = s3.members ∧ s4.upload = none ∧ s4.target.gen = s3.target.gen ∧
        s4.target.rev = s3.target.rev ∧ s4.remote = s3.remote := by
      by_cases hLv : s3.target.live = true
      · have hExp : step ServerIntegration.M s3.bounds.targetParams (ServerIntegration.enc s3.target)
            ⟨"expire", []⟩ = some (ServerIntegration.enc { s3.target with live := false }) := by
          rw [ServerIntegration.step_expire]; simp [hLv]
        exact ⟨{ s3 with target := { s3.target with live := false } }, .cons (.expireTarget hExp) (.nil _),
          (fun ⟨_, h⟩ => by cases h), rfl, hRev3, rfl, rfl, hUp3, rfl, rfl, rfl⟩
      · exact ⟨s3, .nil _, fun ⟨_, h⟩ => hLv h, rfl, hRev3, rfl, rfl, hUp3, rfl, rfl, rfl⟩
    obtain ⟨s4, p3c, hTNotV4, hCo4, hRev4, hB4, hMem4, hUp4, hTGen4, hTRev4, hRem4⟩ := hP3c
    have hInv4 := path_preserves_inv p3c hInv3
    have hTGenRoom4 : s4.target.gen + 1 ≤ s4.bounds.maxTargetGen := by
      rw [hTGen4, hTg3, hTg2, hTg1, hTg0, hB4, hB3, hB2, hB1, hB0]; exact hRoom0.targetGenRoom
    have hTRevRoom4 : s4.target.rev + 4 ≤ s4.bounds.maxTargetRev := by
      rw [hTRev4, hTg3, hTg2, hTg1, hTg0, hB4, hB3, hB2, hB1, hB0]; exact hRoom0.targetRevRoom
    have hAllNorm4 : ∀ m ∈ s4.members, SlotNormalized s4.bounds m := by
      rw [hMem4, hMem3, hMem2, hB4, hB3, hB2]; exact hAllNorm1
    have hLive4 : 0 < (MultiTakeoverModel.goals s4).count .deliver := by
      simpa [MultiTakeoverModel.goals, hMem4, hMem3, hMem2] using hLive1
    have hCoordStand4 : step ServerGroupLease.M s4.bounds.coordParams (ServerGroupLease.enc s4.coord)
        ⟨"standing", [natV s4.coord.gen]⟩ = some (ServerGroupLease.enc s4.coord) := by
      rw [ServerGroupLease.step_standing]
      simp [MultiBounds.coordParams, ServerGroupLease.Standing, hCo4, hB4, hCGen3, hCSt3]
    have hClaimGuard4 : step ServerIntegration.M s4.bounds.targetParams (ServerIntegration.enc s4.target)
        ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s4.target) := by
      rw [ServerIntegration.step_claimGuard]; simp
    let clean4 := remoteRosterClean s4.remote s4.members
    let itRes : ServerIntegration.It :=
      ⟨1, s4.target.gen + 1, s4.target.rev + 1, true, 1, 3, clean4, s4.coord.gen, false⟩
    have hClaimT4 : step ServerIntegration.M s4.bounds.targetParams (ServerIntegration.enc s4.target)
        ⟨"claim", [natV s4.target.gen, natV s4.target.rev, boolV true, boolV true, boolV false,
          boolV true, boolV true, natV s4.coord.gen, enumV 3, boolV clean4]⟩ =
        some (ServerIntegration.enc itRes) := by
      rw [ServerIntegration.step_claim]
      have hAG : s4.coord.gen ≤ s4.bounds.maxCoordGen := by rw [hCo4, hB4]; exact hCGen3
      simp [MultiBounds.targetParams, hInv4.targetValid.2.2.2.2.1, hInv4.targetValid.2.2.2.2.2.1,
        hAG, hTGenRoom4, (show s4.target.rev + 1 ≤ s4.bounds.maxTargetRev by omega), hTNotV4, itRes]
    -- 3d. Reserve target: inline (`≤ 256`) or protocol-8 paged upload (`> 256`)
    have hP3d : Path MultiTakeoverStep s4
        { s4 with upload := none, target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members } := by
      by_cases hFit : fits (MultiTakeoverModel.goals s4)
      · have hStep := MultiTakeoverStep.reserveDirect s4.target.gen s4.target.rev s4.coord.gen
          true true clean4 hRev4 hFit hLive4
          (fun m hm => slotNormalized_ready (hAllNorm4 m hm)) rfl hCoordStand4 hClaimGuard4 hClaimT4
        have hEq : { s4 with upload := none, target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members } =
            { s4 with target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members } := by
          cases s4; simp_all
        rw [hEq]; exact .cons hStep (.nil _)
      · let pages := singleUploadPages s4.members
        have hStart : MultiTakeoverStep s4 { s4 with upload := some ⟨[], pages, true, s4.coord.gen⟩ } :=
          .startPagedUpload pages hRev4 hUp4 hFit hCoordStand4
            (singleUploadPages_ordered s4.members hInv4.idsOrdered)
            (singleUploadPages_members s4.members) (singleUploadPages_goals s4.members)
        have hSend := send_upload_pages pages { s4 with upload := some ⟨[], pages, true, s4.coord.gen⟩ } [] true s4.coord.gen rfl
        have hNeMem : s4.members ≠ [] := fun hNil => by simp [MultiTakeoverModel.goals, hNil] at hLive4
        have hSnap : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true true true
            (uploadPageMembers pages) (currentVersions s4) = true := by
          unfold RosterAssembly.acceptsSnapshot currentVersions; dsimp only [pages]
          rw [singleUploadPages_nonempty hNeMem, RosterAssembly.complete_claim,
            (RosterAssembly.same_members_iff _ _).mpr (singleUploadPages_members s4.members)]; rfl
        let s4u : MultiState := { s4 with upload := some ⟨pages, [], true, s4.coord.gen⟩ }
        have hFresh : RosterAssembly.freshClaim true = true := by decide
        have hRes : MultiTakeoverStep s4u
            { s4u with upload := none, target := itRes, reservedRef := s4u.remote.ref, reservedMembers := rosterMemberMap s4u.members } :=
          .reserveFromUpload s4.target.gen s4.target.rev s4.coord.gen
            true true clean4 (s := s4u) hRev4 (u := ⟨pages, [], true, s4.coord.gen⟩) rfl rfl rfl
            hFresh hSnap hLive4 (fun m hm => slotNormalized_ready (hAllNorm4 m hm)) rfl
            hCoordStand4 hClaimGuard4 hClaimT4
        simpa [s4u] using (Path.cons hStart hSend).append (.cons hRes (.nil _))
    let s5 := { s4 with upload := none, target := itRes, reservedRef := s4.remote.ref, reservedMembers := rosterMemberMap s4.members }
    have hInv5 := path_preserves_inv hP3d hInv4
    -- 3e. Push ref → ref + 1 if clean4 = false (covers both ref = 0 and ref > 0 post-push member takeovers!)
    have hRemEq4 : s4.remote = s.remote := hRem4.trans (hRem3.trans (hRem2.trans (hRem1.trans hRem0)))
    have hNoCan5 : NoCancelLanded s5 :=
      noCancelLanded_of_path_same_remote (p0.append (p1.append (p3a.append (p3b.append (p3c.append hP3d)))))
        (by simpa [s5] using hRemEq4) tcb.noCancelLanded
    have hP3e : ∃ s6, Path MultiTakeoverStep s5 s6 ∧ remoteRosterClean s6.remote s6.members = true ∧
        (s6.target.ct = true ∨ s6.remote.landedExecGen = some s6.target.gen) ∧
        s6.remote.advances ≤ s4.remote.advances + 1 ∧
        NoCancelLanded s6 ∧
        (s.remote.reviewed = false → s6.remote.advances = if s6.remote.reviewed then 1 else 0) ∧
        (clean4 = true → s6.remote = s4.remote) ∧
        s6.bounds = s5.bounds ∧ s6.members = s5.members ∧ s6.coord = s5.coord ∧
        s6.reservedMembers = s5.reservedMembers ∧ s6.target.st = 1 ∧
        s6.target.gen = itRes.gen ∧ s6.target.au = itRes.au ∧
        ((s6.target.ph = 1 ∧ s6.target.ct = true) ∨ s6.target.ph = 2) ∧
        s6.target.rev ≠ 0 ∧ s6.target.rev + 1 ≤ s6.bounds.maxTargetRev := by
      cases hCleanR : clean4 with
      | true =>
        have hRevS : s.remote.reviewed = true := by
          have := (remoteRosterClean_extract (show remoteRosterClean s4.remote s4.members = true from hCleanR)).1
          rwa [hRemEq4] at this
        exact ⟨s5, .nil _, by simpa [s5, clean4] using hCleanR, .inl (by simp [s5, itRes, hCleanR]),
          Nat.le_succ _, hNoCan5, (fun hF => by rw [hRevS] at hF; cases hF), fun _ => rfl,
          rfl, rfl, rfl, rfl, rfl, rfl, rfl, .inl ⟨rfl, by simp [s5, itRes, hCleanR]⟩,
          by dsimp [s5, itRes]; omega, by dsimp [s5, itRes]; omega⟩
      | false =>
        have hAG : s5.coord.gen ≤ s5.bounds.maxCoordGen := by dsimp [s5]; rw [hCo4, hB4]; exact hCGen3
        have hGuard5 : step ServerIntegration.M s5.bounds.targetParams (ServerIntegration.enc s5.target)
            ⟨"guard", [boolV true, natV itRes.gen, natV itRes.gen, boolV true, boolV true,
              natV itRes.au, boolV true, boolV true, boolV true, boolV true]⟩ =
            some (ServerIntegration.enc s5.target) := by
          rw [ServerIntegration.step_guard]
          simp [MultiBounds.targetParams, s5, itRes, ServerIntegration.Owner, ServerIntegration.Actor, hTGenRoom4, hAG]
        let itP : ServerIntegration.It := { itRes with ph := 2, rev := itRes.rev + 1, ob := true }
        have hPush5 : step ServerIntegration.M s5.bounds.targetParams (ServerIntegration.enc s5.target)
            ⟨"pushing", [boolV true, natV itRes.gen, natV itRes.gen, boolV true, boolV true,
              natV itRes.au, boolV true, boolV true, natV itRes.rev, boolV true, boolV true, boolV true]⟩ =
            some (ServerIntegration.enc itP) := by
          rw [ServerIntegration.step_pushing]
          simp [MultiBounds.targetParams, s5, itRes, itP, ServerIntegration.Owner, ServerIntegration.Actor,
            hTGenRoom4, hAG, hCleanR, (show s4.target.rev + 1 ≤ s4.bounds.maxTargetRev by omega),
            (show s4.target.rev + 2 ≤ s4.bounds.maxTargetRev by omega)]
        let attP : InFlightAttempt := ⟨itP.gen, itP.au, s5.reservedRef, s5.reservedRef + 1, rosterPairs s5.members, false⟩
        let s5p : MultiState := { s5 with target := itP, inFlightPushes := s5.inFlightPushes ++ [attP] }
        have hStepP := MultiTakeoverStep.recordPushIntent (s := s5) itRes.gen itRes.gen itRes.au itRes.rev true
          hCoordStand4 hGuard5 hPush5
        have hGetAtt : s5p.inFlightPushes[s5.inFlightPushes.length]? = some attP := by simp [s5p]
        have hGuard5p : step ServerIntegration.M s5p.bounds.targetParams (ServerIntegration.enc s5p.target)
            ⟨"guard", [boolV true, natV itP.gen, natV itP.gen, boolV true, boolV true,
              natV itP.au, boolV true, boolV true, boolV true, boolV true]⟩ =
            some (ServerIntegration.enc s5p.target) := by
          rw [ServerIntegration.step_guard]
          simp [MultiBounds.targetParams, s5p, s5, itP, itRes, ServerIntegration.Owner, ServerIntegration.Actor, hTGenRoom4, hAG]
        have hStepA := MultiTakeoverStep.applyCurrentPush hGetAtt rfl hCoordStand4 hGuard5p
        have hNoCanAfter : NoCancelLanded
            { s5p with inFlightPushes := settleAttemptAt s5p.inFlightPushes s5.inFlightPushes.length
                       remote := applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster } := by
          intro p hp m hm hId hCan
          simp only [s5p, s5, attP, applyRemoteCAS, beq_self_eq_true, ↓reduceIte, List.mem_append] at hp
          rcases hp with hOld | hNew
          · exact hNoCan5 p hOld m hm hId hCan
          · obtain ⟨m', hm', hStand, hId', _⟩ := mem_rosterPairs_iff.mp hNew
            have hEq := unique_of_pairwise_taskID hInv5.idsOrdered hm' hm (hId'.trans hId.symm)
            subst hEq
            have h5 : m'.card.col = 5 := by have := hAllNorm4 m' hm'; simp [SlotNormalized, hCan] at this; exact this.1
            rw [standingReviewSlot_false_of_col5 h5] at hStand; cases hStand
        have hNoWAfter : noWithdrawnInLanded
            (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster)
            s5p.members = true := by
          rw [noWithdrawnInLanded_iff]
          intro p hp m hm hId h5
          exact hNoCanAfter p hp m hm hId ((hInv5.membersValid m hm).archivedProps h5).1
        have hCleanAfter : remoteRosterClean
            (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster)
            s5p.members = true := by
          unfold remoteRosterClean; rw [hNoWAfter]; simp [s5p, s5, attP, applyRemoteCAS]
        have hUnrevAdv : s.remote.reviewed = false →
            (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster).advances =
            if (applyRemoteCAS s5p.remote attP.expectedRef attP.targetRef attP.execGen attP.roster).reviewed
            then 1 else 0 := by
          intro hUnrevS
          have hRef0S : s.remote.ref = 0 := by
            by_cases h0 : s.remote.ref = 0
            · exact h0
            · have := hInvS.remoteMatch.2.1.mpr (Nat.pos_of_ne_zero h0); rw [hUnrevS] at this; cases this
          have hAdv0S : s.remote.advances = 0 := hInvS.remoteMatch.1.trans hRef0S
          simp [s5p, s5, attP, applyRemoteCAS, hRemEq4, hAdv0S]
        refine ⟨_, .cons hStepP (.cons hStepA (.nil _)),
          hCleanAfter,
          .inr (by simp [s5p, s5, attP, applyRemoteCAS]),
          by simp [s5p, s5, attP, applyRemoteCAS],
          hNoCanAfter,
          hUnrevAdv,
          (fun hT => by cases hT),
          rfl, rfl, rfl, rfl, rfl, rfl, rfl, .inr rfl, (by dsimp [s5p, s5, itP, itRes]; omega),
          (by dsimp [s5p, s5, itP, itRes]; omega)⟩
    obtain ⟨s6, p3e, hClean6, hOwn6, hAdvLe6, hNoCan6, hAdvSingle6, hSameRem6, hB6, hMem6, hCo6, hRes6, hTSt6, _, hTAu6, hTPh6, hTRevPos6, hTRevRoom6⟩ := hP3e
    have hInv6 := path_preserves_inv p3e hInv5
    have hCoord6 : step ServerGroupLease.M s6.bounds.coordParams (ServerGroupLease.enc s6.coord)
        ⟨"standing", [natV s6.target.au]⟩ = some (ServerGroupLease.enc s6.coord) := by
      rw [hB6, hCo6, hTAu6]; exact hCoordStand4
    have hGuard6 : step ServerIntegration.M s6.bounds.targetParams (ServerIntegration.enc s6.target)
        ⟨"guard", [boolV true, natV s6.target.gen, natV s6.target.gen, boolV true, boolV true,
          natV s6.target.au, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (ServerIntegration.enc s6.target) := by
      rw [ServerIntegration.step_guard]
      simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
        hInv6.targetValid.2.2.2.2.1, hInv6.targetValid.2.2.2.2.2.2.1, hTSt6]
    let itConf : ServerIntegration.It :=
      { s6.target with st := 3, ph := 3, live := false, rev := s6.target.rev + 1, ob := true }
    have hConf6 : step ServerIntegration.M s6.bounds.targetParams (ServerIntegration.enc s6.target)
        ⟨"confirm", [boolV true, natV s6.target.gen, natV s6.target.gen, boolV true, boolV true,
          natV s6.target.au, boolV true, boolV true, natV s6.target.rev, boolV true,
          boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc itConf) := by
      rw [ServerIntegration.step_confirm]
      simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
        hInv6.targetValid.2.2.2.2.1, hInv6.targetValid.2.2.2.2.2.1, hInv6.targetValid.2.2.2.2.2.2.1,
        hTSt6, hTRevPos6, hTRevRoom6, hTPh6, itConf]
    let confirmed6 := confirmMemberMap s6.reservedMembers s6.members
    let s7 := { s6 with
      target := itConf
      committedExecs := fun k => if k == itConf.gen then some ⟨itConf, confirmed6⟩ else s6.committedExecs k
      members := attachReceipts itConf.gen confirmed6 s6.members }
    have hRemRes6 : ∀ p ∈ s6.remote.lastRoster, s6.reservedMembers p.1 = some p.2 := by
      intro p hp
      have hRos := (remoteRosterClean_extract hClean6).2.1
      rw [hRos, hMem6] at hp; rw [hRes6]
      exact rosterMemberMap_of_mem_rosterPairs hInv4.idsOrdered hp
    have hStepConf : MultiTakeoverStep s6 s7 :=
      .confirmTarget s6.target.gen s6.target.gen s6.target.au s6.target.rev true
        hClean6 hRemRes6 hOwn6 hCoord6 hGuard6 hConf6
    have hInv7 := step_preserves_inv hStepConf hInv6
    have hWrapReady7 : ∀ i m, i < s7.members.length → s7.members[i]? = some m → SlotWrapReady s7 m := by
      intro i m _ hGet7
      have hm7 : m ∈ s7.members := List.mem_of_getElem? hGet7
      simp only [s7, attachReceipts, List.mem_map] at hm7
      obtain ⟨m0, hm0, rfl⟩ := hm7
      have hm04 : m0 ∈ s4.members := by simpa [hMem6, s5] using hm0
      have hN0 := hAllNorm4 m0 hm04
      cases hG : m0.goal with
      | cancel =>
        simp only [SlotNormalized, hG] at hN0
        simp [SlotWrapReady, hG, standingReviewSlot_false_of_col5 hN0.1, hN0]
      | deliver =>
        simp only [SlotNormalized, hG] at hN0
        rcases hN0 with ⟨h4, _, _, _, _, _⟩ | ⟨h3, hExc, hH, hSt, hArch, hGB, hPur, hRg, hRr, _, hCyc, hUb, hRR, hER⟩
        · have hStF : standingReviewSlot m0 = false := by
            cases hS : standingReviewSlot m0 with
            | false => rfl
            | true => have := (standingReviewSlot_extract hS).1; omega
          simp [SlotWrapReady, hG, hStF, h4]
        · have hStandM0 : standingReviewSlot m0 = true := by
            unfold standingReviewSlot
            have hMP : memberAccepts "publication"
                [m0.delivery.pur != 0, m0.delivery.pur == 2, m0.delivery.rrev == m0.cardRev,
                 m0.delivery.rgen == m0.claim.gen, m0.cycleBound] = true := by
              rw [memberAccepts_publication_iff]; simp [hPur, hRg, hRr, hCyc]
            simp only [h3, hExc, hH, hSt, hArch, hMP, beq_self_eq_true, Bool.not_false,
              Option.isNone_none, Bool.and_true, Bool.true_and]; decide
          have hResHit : s6.reservedMembers m0.taskID = some m0.claim.gen := by
            rw [hRes6]; dsimp only [s5]; unfold rosterMemberMap; rw [find_unique_of_pairwise hInv4.idsOrdered hm04]; simp [hStandM0]
          have hMapHit : confirmed6 m0.taskID = some m0.claim.gen := by
            unfold confirmed6 confirmMemberMap; rw [find_unique_of_pairwise hInv6.idsOrdered hm0]; simp [hStandM0, hResHit]
          have hCondA : (standingReviewSlot m0 && (confirmed6 m0.taskID == some m0.claim.gen)) = true := by
            simp [hStandM0, hMapHit]
          simp only [hCondA, ↓reduceIte]; dsimp only [SlotWrapReady]
          refine .inr ⟨h3, hH, hSt, by simpa [s7, hB6, s5] using hGB, hUb,
            by simpa [s7, hB6, s5] using hRR, by simpa [s7, hB6, s5] using hER,
            itConf.gen, ⟨itConf, confirmed6⟩, rfl, by simp [s7], rfl, ?_, ?_⟩
          · rw [memberAccepts_receiptMember_iff]
            exact ⟨by simp [itConf, (hInv6.targetValid.2.2.2.2.2.2.2 hTSt6).2.2.1], by simp [h3], by simp [hMapHit]⟩
          · rw [completionAccepts_receiptMember_iff]
            exact ⟨by simp [hMapHit], by simp, by simp [itConf]⟩
    -- Phase 4: finish every col=3 deliver member
    obtain ⟨s8, p4, _, hRem8, _, _, hTerm8, _⟩ := finish_prefix s7.members.length s7 hInv7 (Nat.le_refl _) hWrapReady7
    have hInv8 := path_preserves_inv p4 hInv7
    have hAllTerm8 : ∀ m ∈ s8.members, (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4) := by
      intro m hm; obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
      have hLen8 : s8.members.length = s7.members.length := by
        simpa [MultiTakeoverModel.goals] using congrArg List.length (multi_takeover_preserves_intent p4).1.symm
      exact hTerm8 i _ (hLen8 ▸ hi) (List.getElem?_eq_getElem hi)
    let pFull : Path MultiTakeoverStep s s8 :=
      p0.append (p1.append (p3a.append (p3b.append (p3c.append (hP3d.append (p3e.append (.cons hStepConf p4)))))))
    have hNoCan8 : NoCancelLanded s8 :=
      noCancelLanded_of_path_same_remote (.cons hStepConf p4) hRem8 hNoCan6
    refine ⟨s8, pFull, by rw [all_terminal_outcomes hInv8 hAllTerm8, (multi_takeover_preserves_intent pFull).1.symm, hGoalsS],
      (multi_takeover_authority_safety hInvS pFull).2.2.2.2.1, hInv8.remoteMatch.1, hInv8.remoteMatch.2.1,
      (by simpa [hRem8, s7, hRemEq4] using hAdvLe6), hNoCan8,
      (fun hF => by simpa [hRem8, s7] using hAdvSingle6 hF),
      (fun hNormS hCleanS => by
        have hMemEqS : s4.members = s.members :=
          hMem4.trans (hMem3.trans (hMem2.trans ((hId1 (by simpa [hMem0, hB0] using hNormS)).trans hMem0)))
        have hC4 : clean4 = true := by simpa [clean4, hRemEq4, hMemEqS] using hCleanS
        simpa [hRem8, s7, hRemEq4] using hSameRem6 hC4)⟩
  · -- Phase 2 fast path: every member is already terminal!
    have hAllTerm1 : ∀ m ∈ s1.members, (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4) := by
      intro m hm; have hN := hAllNorm1 m hm; constructor
      · intro hCan; simp only [SlotNormalized, hCan] at hN; exact hN.1
      · intro hDel; simp only [SlotNormalized, hDel] at hN
        rcases hN with h4 | h3
        · exact h4.1
        · exact absurd ⟨m, hm, hDel, h3.1⟩ hAnyUnfin
    let pFull := p0.append p1
    have hRem1S : s1.remote = s.remote := hRem1.trans hRem0
    refine ⟨s1, pFull, by rw [all_terminal_outcomes hInv1 hAllTerm1, hGoals1],
      (multi_takeover_authority_safety hInvS pFull).2.2.2.2.1, hInv1.remoteMatch.1, hInv1.remoteMatch.2.1,
      (by rw [hRem1S]; exact Nat.le_succ _),
      noCancelLanded_of_path_same_remote pFull hRem1S tcb.noCancelLanded,
      (fun hF => by
        have hRef0 : s.remote.ref = 0 := by
          by_cases h0 : s.remote.ref = 0
          · exact h0
          · have := hInvS.remoteMatch.2.1.mpr (Nat.pos_of_ne_zero h0); rw [hF] at this; cases this
        rw [hRem1S, hF]; exact hInvS.remoteMatch.1.trans hRef0),
      (fun _ _ => hRem1S)⟩

end KanderFormal.Proofs.MultiTakeoverProgress

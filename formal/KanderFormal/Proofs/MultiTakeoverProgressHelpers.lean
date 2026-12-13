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

/-- Preparation and confirmation never newly finish a member. -/
def BeforeFinish (a b : MultiState) : Prop :=
  MultiTakeoverStep a b ∧ ∀ m ∈ b.members, m.card.col = 4 →
    ∃ n ∈ a.members, n.taskID = m.taskID ∧ n.card.col = 4

theorem before_path {a b : MultiState} (p : Path BeforeFinish a b) : Path MultiTakeoverStep a b :=
  p.lift id (fun h => h.1)

theorem before_same {a b : MultiState} (e : MultiTakeoverStep a b) (h : b.members = a.members) :
    BeforeFinish a b :=
  ⟨e, fun m hm hd => ⟨m, h ▸ hm, rfl, hd⟩⟩

theorem before_set {a : MultiState} {i : Nat} {m n : MemberSlot}
    (get : a.members[i]? = some m)
    (e : MultiTakeoverStep a { a with members := setSlot a.members i n })
    (h : n.card.col = 4 → n.taskID = m.taskID ∧ m.card.col = 4) :
    BeforeFinish a { a with members := setSlot a.members i n } := by
  refine ⟨e, ?_⟩
  intro x hx hd
  rcases mem_setSlot_iff hx with rfl | hold
  · exact ⟨m, List.mem_of_getElem? get, (h hd).1.symm, (h hd).2⟩
  · exact ⟨x, hold, rfl, hd⟩

private theorem normalize_deliver_from_held (s : MultiState) (idx : Nat) (m : MemberSlot)
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m) (hDel : m.goal = .deliver)
    (hCol : m.card.col = 2 ∨ m.card.col = 3)
    (hClaimRoom : m.claim.st = 2 ∨ m.claim.gen + 1 ≤ s.bounds.maxClaimGen)
    (hRevRoom : m.cardRev + 1 ≤ s.bounds.maxDeliveryRev)
    (hRoundRoom : m.dispatch.round + 1 ≤ s.bounds.maxRound)
    (hEpochRoom : 1 ≤ s.bounds.maxEpoch) :
    ∃ s1 m1, Path BeforeFinish s s1 ∧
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
  have hStepA : ∃ mA, Path BeforeFinish s { s with members := setSlot s.members idx mA } ∧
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
        .cons (before_set hGet (.takeoverMember m.claim.gen 0 0 false hGet hTk) (fun h => ⟨rfl, h⟩)) (.nil _),
        rfl, hDel, rfl, hNAm.2, hHeld, rfl, by dsimp; omega, hGenRoom, rfl, rfl⟩
  obtain ⟨mA, pA, _, hDelA, hCardA, hArchA, hHeldA, hStA, hGenPosA, hGenBndA, hRevA, hDpA⟩ := hStepA
  let sA := { s with members := setSlot s.members idx mA }
  have hInvA := path_preserves_inv (before_path pA) hInv
  have hGetA : sA.members[idx]? = some mA := by simp [sA, setSlot, List.getElem?_set_self hLt]
  have hMA := hInvA.membersValid mA (List.mem_of_getElem? hGetA)
  have hStepB : ∃ mB, Path BeforeFinish sA { s with members := setSlot s.members idx mB } ∧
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
      simpa [sA, mB, hSetEq] using Path.cons (before_set hGetA hS (fun h => ⟨rfl, h⟩)) (.nil _)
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
    let git : TaskGit := ⟨"task/" ++ toString mB.taskID, ""⟩
    have valid : git.valid = true := by
      simp [TaskGit.valid, git, String.isEmpty_iff, validTarget]
    let m1 : MemberSlot := { mB with
      git := git
      card := ⟨3, true, mB.card.dec, CardLifecycle.excludedAfter mB.card 3 true⟩
      delivery := ⟨1, mB.claim.gen, mB.cardRev + 1, 1, true⟩
      cardRev := mB.cardRev + 1
      cycleBound := true }
    have hSetEq : setSlot sB.members idx m1 = setSlot s.members idx m1 := setSlot_setSlot s.members idx mB m1
    have hStepC := MultiTakeoverStep.submitMember mB.claim.gen mB.claim.gen hGetB hColB2
      hUnbndB hWrite hStand hMove hPub hMemPub git valid
    have hExc3 : CardLifecycle.excludedAfter mB.card 3 true = false := by
      unfold CardLifecycle.excludedAfter; simp [hCardB, hNAm.1]
    refine ⟨{ s with members := setSlot s.members idx m1 }, m1,
      (pA.append pB).append (by simpa [sB, m1, hSetEq] using Path.cons (before_set hGetB hStepC (by intro h; cases h)) (.nil _)), rfl, ?_⟩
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
      (pA.append pB).append (by simpa [sB, m1, hSetEq] using Path.cons (before_set hGetB hStepC (fun h => ⟨rfl, h⟩)) (.nil _)), rfl, ?_⟩
    dsimp only [SlotNormalized, m1]; rw [hDelB]; dsimp only
    exact .inr ⟨hColB3, hCardB ▸ hNAm.1, hClB ▸ hHeldA, hClB ▸ hStA, hArchB, hClB ▸ hGenBndA, rfl, rfl, rfl,
      hRevB ▸ hRevRoom, rfl, hUnbndB, hRndB ▸ hRoundRoom, hEpochRoom⟩

private theorem normalize_slot_at (s : MultiState) (idx : Nat) (m : MemberSlot)
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m)
    (hGenRoom : m.claim.gen + 1 ≤ s.bounds.maxClaimGen)
    (hRevRoom : m.cardRev + 2 ≤ s.bounds.maxDeliveryRev)
    (hRoundRoom : m.dispatch.round + 1 ≤ s.bounds.maxRound)
    (hEpochRoom : m.dispatch.epoch + 1 ≤ s.bounds.maxEpoch) :
    ∃ s1 m1, Path BeforeFinish s s1 ∧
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
        refine ⟨{ s with members := setSlot s.members idx m1 }, m1, .cons (before_set hGet hStep (by intro h; cases h)) (.nil _), rfl, ?_⟩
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
        refine ⟨{ s with members := setSlot s.members idx m1 }, m1, .cons (before_set hGet hStep (by intro h; cases h)) (.nil _), rfl, ?_⟩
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
      · have hStepTodo : ∃ mT, Path BeforeFinish s { s with members := setSlot s.members idx mT } ∧
            mT.goal = .deliver ∧ mT.card.col = 1 ∧ mT.claim = m.claim ∧
            mT.cardRev = m.cardRev ∧ mT.dispatch = m.dispatch := by
          by_cases h0 : m.card.col = 0
          · have hMove := card_move_step m.card 1 (by unfold CardLifecycle.Table; omega)
            let mT : MemberSlot := { m with
              card := ⟨1, true, m.card.dec, CardLifecycle.excludedAfter m.card 1 true⟩ }
            exact ⟨mT, .cons (before_set hGet (.advanceToTodo hGet h0 hMove) (by intro h; cases h)) (.nil _), hG, rfl, rfl, rfl, rfl⟩
          · have h1 : m.card.col = 1 := by omega
            refine ⟨m, ?_, hG, h1, rfl, rfl, rfl⟩
            have hEq : { s with members := setSlot s.members idx m } = s := by
              cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
              exact list_set_getElem?_self hGet
            rw [hEq]; exact .nil _
        obtain ⟨mT, pT, hDelT, hColT1, hClT, hRevT, hDpT⟩ := hStepTodo
        let sT := { s with members := setSlot s.members idx mT }
        have hInvT := path_preserves_inv (before_path pT) hInv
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
        have hStepW := MultiTakeoverStep.claimMember false hGetT hColT1 hMoveW hClaim
        have pW : Path BeforeFinish s sW :=
          pT.append (by simpa [sT, sW, mW, hSetEq] using Path.cons (before_set hGetT hStepW (by intro h; cases h)) (.nil _))
        have hInvW := path_preserves_inv (before_path pW) hInv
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
      ∃ s1, Path BeforeFinish s s1 ∧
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
    have hInv0 := path_preserves_inv (before_path p0) hInv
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

theorem finish_slot_at (source : WrapSource) (s : MultiState) (idx : Nat) (m : MemberSlot)
    (hInv : MultiInv s) (hGet : s.members[idx]? = some m) (hReady : SlotWrapReady s m) :
    ∃ s1 m1, Path MultiTakeoverStep s s1 ∧
      s1 = { s with members := setSlot s.members idx m1 } ∧
      (m1.goal = .cancel → m1.card.col = 5) ∧ (m1.goal = .deliver → m1.card.col = 4) ∧
      (m.goal = .deliver → m.card.col = 3 → settledDelivery m1 = some source.val ∧
        m1.taskID = m.taskID ∧ m1.claim.gen = m.claim.gen ∧ m1.card.col = 4) := by
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  cases hG : m.goal with
  | cancel =>
    simp only [SlotWrapReady, hG] at hReady
    refine ⟨s, m, .nil _, ?_, (fun _ => hReady.1), (fun h => by rw [hG] at h; cases h), (fun h => by simp at h)⟩
    cases s; simp only [setSlot, MultiState.mk.injEq, true_and, and_true]
    exact (list_set_getElem?_self hGet).symm
  | deliver =>
    simp only [SlotWrapReady, hG] at hReady
    rcases hReady with hCol4 | ⟨hCol3, hHeld, hSt2, hGenBnd, hUnbnd, hRndRoom, hEpRoom, rg, ce, hRec⟩
    · refine ⟨s, m, .nil _, ?_, (fun h => by rw [hG] at h; cases h), (fun _ => hCol4), (fun _ h => by omega)⟩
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
      let mP := { m with dispatch := dpP, dispatchRecord := some (preparedDispatch m rg dpP source) }
      let sP := { s with members := setSlot s.members idx mP }
      have hStep1 : MultiTakeoverStep s sP :=
        .prepareWrap hGet hCol3 hStand hRec hWrapEv hPrep source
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
      have matchOK : (preparedDispatch m rg dpP source).matchesMember mA = true := by
        simp [DispatchRecord.matchesMember, preparedDispatch, mA, mP, dpA, dpP,
          hRecEx.2.2.1, hRecEx.2.2.2.1, source.property]
      have receipt : completedDispatch mA c4.col =
          some {preparedDispatch m rg dpP source with completed := some (source.val, 4)} := by
        simp [completedDispatch, show mA.dispatchRecord = some (preparedDispatch m rg dpP source) from rfl,
          matchOK, c4, guard]
        rfl
      let mF := { mA with dispatch := dpS, claim := clF, card := c4, doneResult := some .completed, dispatchRecord := completedDispatch mA c4.col }
      let sF := { s with members := setSlot s.members idx mF }
      have hSetAF : setSlot sA.members idx mF = setSlot s.members idx mF := setSlot_setSlot s.members idx mA mF
      have hStep3 : MultiTakeoverStep sA sF := by
        have h := MultiTakeoverStep.finishMember mA.claim.gen mA.claim.gen .completed hGetA rfl hRecA
          hWrapIdA hDoneResA hCompEv hWrapEv hDpComp hDpSet hLeave hMove4 (by rw [receipt]; rfl)
        simpa [sA, sF, hSetAF, mF, c4] using h
      refine ⟨sF, mF, .cons hStep1 (.cons hStep2 (.cons hStep3 (.nil _))), rfl,
        (fun h => by dsimp [mF, mA, mP] at h; rw [hG] at h; cases h), (fun _ => rfl), ?_⟩
      intro _ _
      refine ⟨?_,rfl,rfl,rfl⟩
      simp only [mF, receipt]
      simp [settledDelivery, guard, DispatchRecord.matchesMember, preparedDispatch,
        dpS, dpC, dpA, dpP, mA, mP, c4, clF, hRecEx.2.2.1, hRecEx.2.2.2.1, source.property]

/-- The progress trace can use any externally supplied valid integration
source per member. This sample instantiates the existential theorem only. -/
def exampleSource : WrapSource := ⟨"1234567890abcdef1234567890abcdef12345678", by decide⟩

theorem finish_prefix_with (sources : MemberSlot → WrapSource) (k : Nat) :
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
    obtain ⟨s1, m1, p1, hEq1, hCan1, hDel1, _⟩ := finish_slot_at (sources m) s0 k m hInv0 hGet0 hReady0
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

theorem finish_prefix (k : Nat) :
  ∀ (s : MultiState), MultiInv s → k ≤ s.members.length →
      (∀ i m, i < k → s.members[i]? = some m → SlotWrapReady s m) →
      ∃ s1, Path MultiTakeoverStep s s1 ∧
        s1.bounds = s.bounds ∧ s1.remote = s.remote ∧ s1.committedExecs = s.committedExecs ∧
        s1.members.length = s.members.length ∧
        (∀ i m, i < k → s1.members[i]? = some m →
          (m.goal = .cancel → m.card.col = 5) ∧ (m.goal = .deliver → m.card.col = 4)) ∧
        (∀ j, k ≤ j → s1.members[j]? = s.members[j]?) :=
  finish_prefix_with (fun _ => exampleSource) k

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

theorem all_terminal_outcomes {s : MultiState} (hInv : MultiInv s)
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

theorem send_before_finish (rem : List MultiUploadPage) :
    ∀ (s : MultiState) (stored : List MultiUploadPage) (fresh : Bool) (cg : Nat),
      s.upload = some ⟨stored, rem, fresh, cg⟩ →
      Path BeforeFinish s { s with upload := some ⟨stored ++ rem, [], fresh, cg⟩ } := by
  induction rem with
  | nil =>
    intro s stored fresh cg hU
    have hEq : { s with upload := some ⟨stored ++ [], [], fresh, cg⟩ } = s := by
      cases s; simp only [List.append_nil] at *; simp_all
    rw [hEq]; exact .nil _
  | cons p ps ih =>
    intro s stored fresh cg hU
    have hApp : RosterAssembly.appendPage stored.length stored.length
        (stored.length + (p :: ps).length) true = true := by
      rw [RosterAssembly.append_page_iff]
      exact ⟨rfl, by simp, rfl⟩
    have hStep : MultiTakeoverStep s
        { s with upload := some ⟨stored ++ [p], ps, fresh, cg⟩ } :=
      .storeUploadPart stored.length hU rfl hApp
    have hRest := ih { s with upload := some ⟨stored ++ [p], ps, fresh, cg⟩ }
      (stored ++ [p]) fresh cg rfl
    simpa [List.append_assoc] using Path.cons (before_same hStep rfl) hRest


theorem finish_ready (s : MultiState) (hinv : MultiInv s)
    (ready : ∀ i m, i < s.members.length → s.members[i]? = some m → SlotWrapReady s m) :
    ∃ t, Path MultiTakeoverStep s t ∧ multiOutcomes t = some (MultiTakeoverModel.goals s) ∧
      t.remote = s.remote ∧ t.committedExecs = s.committedExecs := by
  obtain ⟨t, p, _, hr, hc, hl, ht, _⟩ := finish_prefix s.members.length s hinv (Nat.le_refl _) ready
  refine ⟨t, p, ?_, hr, hc⟩
  rw [all_terminal_outcomes (path_preserves_inv p hinv), (multi_takeover_preserves_intent p).1.symm]
  intro m hm
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
  exact ht i _ (hl ▸ hi) (List.getElem?_eq_getElem hi)

end KanderFormal.Proofs.MultiTakeoverProgress

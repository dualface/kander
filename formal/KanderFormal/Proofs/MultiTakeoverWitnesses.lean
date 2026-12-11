import KanderFormal.Proofs.MultiTakeoverProgress

/-! Concrete non-empty witnesses for generalized multi-takeover workflow progress
(`MultiTakeoverProgress`):
1. `multi_takeover_four_member_witness`: 4-member roster (`[deliver, deliver,
   cancel, deliver]`) with ≥ 2 member holder takeovers, ≥ 2 coordinator
   takeovers (`gen 1 → 2 → 3`), ≥ 2 target takeovers (`gen 1 → 2 → 3`),
   concurrent multi-push Git CAS race (`advances = 1`), historical committed
   execution readback, and `.cancel` zero receipt.
2. `multi_takeover_paged_257_witness`: 257-member (`> 256`) protocol-8 paged
   upload multi-takeover witness across coordinator and target takeovers. -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

/-! ## Exact fresh-slot preparation helper (works for any finite roster) -/

abbrev initCard : CardLifecycle.Card := ⟨0, false, 0, false⟩
abbrev initClaim : ServerClaim.Cl := ⟨false, 0, 0, false⟩
abbrev initDelivery : ServerDelivery.Dl := ⟨0, 0, 0, 0, false⟩
abbrev initDispatch : Dispatch.Dp := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
abbrev initCoord : ServerGroupLease.Gl := ⟨0, 0, false⟩
abbrev initTarget : ServerIntegration.It := ⟨0, 0, 0, false, 0, 0, false, 0, false⟩

def witnessBounds : MultiBounds := ⟨16, 16, 16, 32, 16, 16, 8⟩

def readySlot (tid : Nat) : Goal → MemberSlot
  | .deliver =>
    { taskID := tid
      goal := .deliver
      card := ⟨3, true, 0, false⟩
      claim := ⟨true, 2, 1, true⟩
      delivery := ⟨1, 1, 2, 1, true⟩
      cardRev := 2
      cycleBound := true
      dispatch := initDispatch
      receiptGen := none
      receiptMemberGen := none
      archivedRecord := none }
  | .cancel =>
    { taskID := tid
      goal := .cancel
      card := ⟨5, true, 0, true⟩
      claim := initClaim
      delivery := initDelivery
      cardRev := 1
      cycleBound := false
      dispatch := initDispatch
      receiptGen := none
      receiptMemberGen := none
      archivedRecord := some cancelledRecord }

private theorem setSlot_twice (xs : List MemberSlot) (idx : Nat) (a b : MemberSlot) :
    setSlot (setSlot xs idx a) idx b = setSlot xs idx b := by
  unfold setSlot
  apply List.ext_getElem (by simp)
  intro i h1 h2
  by_cases hi : i = idx
  · subst hi; simp [List.getElem_set_self]
  · simp [List.getElem_set_ne (Ne.symm hi)]

private theorem prepare_init_slot {s : MultiState} {idx tid : Nat} {g : Goal}
    (hGet : s.members[idx]? = some (initSlot tid g))
    (hClaim1 : 1 ≤ s.bounds.maxClaimGen) (hRev2 : 2 ≤ s.bounds.maxDeliveryRev) :
    Path MultiTakeoverStep s { s with members := setSlot s.members idx (readySlot tid g) } := by
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  cases g with
  | cancel =>
    have hMove := card_move_step initCard 5 (by unfold CardLifecycle.Table initCard; decide)
    have hExc : CardLifecycle.excludedAfter initCard 5 true = true := by decide
    have hStep := MultiTakeoverStep.archiveCancelMember hGet rfl (by dsimp [initSlot]; decide)
      authorizedCancelGuard_holds hMove (.inl ⟨rfl, rfl⟩)
    simpa [readySlot, initSlot, initCard, initClaim, initDelivery, initDispatch, hExc] using
      Path.cons hStep (.nil _)
  | deliver =>
    have hM1 := card_move_step initCard 1 (by unfold CardLifecycle.Table initCard; decide)
    have hE1 : CardLifecycle.excludedAfter initCard 1 true = false := by decide
    let m1 : MemberSlot := { initSlot tid .deliver with card := ⟨1, true, 0, false⟩ }
    let s1 : MultiState := { s with members := setSlot s.members idx m1 }
    have hS1 : MultiTakeoverStep s s1 := by
      have h := MultiTakeoverStep.advanceToTodo hGet rfl hM1
      simpa [s1, m1, initSlot, initCard, hE1] using h
    have hGet1 : s1.members[idx]? = some m1 := by simp [s1, setSlot, List.getElem?_set_self hLt]
    have hM2 := card_move_step m1.card 2 (by unfold CardLifecycle.Table; dsimp [m1]; decide)
    have hE2 : CardLifecycle.excludedAfter m1.card 2 true = false := by dsimp [m1]; decide
    have hCl : step ServerClaim.M s1.bounds.claimParams (ServerClaim.enc m1.claim)
        ⟨"claim", [boolV true]⟩ = some (ServerClaim.enc ⟨true, 2, 1, true⟩) := by
      rw [ServerClaim.step_claim]
      simp [MultiBounds.claimParams, s1, m1, initSlot, hClaim1]
    let m2 : MemberSlot := { m1 with card := ⟨2, true, 0, false⟩, claim := ⟨true, 2, 1, true⟩ }
    let s2 : MultiState := { s with members := setSlot s.members idx m2 }
    have hS2 : MultiTakeoverStep s1 s2 := by
      have h := MultiTakeoverStep.claimMember hGet1 rfl hM2 hCl
      have hEq : setSlot s1.members idx m2 = setSlot s.members idx m2 := setSlot_twice ..
      simpa [s1, s2, m2, m1, hE2, hEq] using h
    have hGet2 : s2.members[idx]? = some m2 := by simp [s2, setSlot, List.getElem?_set_self hLt]
    have hWr : step ServerClaim.M s2.bounds.claimParams (ServerClaim.enc m2.claim)
        ⟨"write", [natV 1, natV 1, boolV false]⟩ = some (ServerClaim.enc m2.claim) := by
      rw [ServerClaim.step_write]
      simp [MultiBounds.claimParams, s2, m2, ServerClaim.Holder, hClaim1]
    have hSt : step ServerClaim.M s2.bounds.claimParams (ServerClaim.enc m2.claim)
        ⟨"standing", [natV 1]⟩ = some (ServerClaim.enc m2.claim) := by
      rw [ServerClaim.step_standing]
      simp [MultiBounds.claimParams, s2, m2, ServerClaim.Standing, hClaim1]
    have hM3 := card_move_step m2.card 3 (by unfold CardLifecycle.Table; dsimp [m2]; decide)
    have hE3 : CardLifecycle.excludedAfter m2.card 3 true = false := by dsimp [m2]; decide
    have hPub : step ServerDelivery.M s2.bounds.deliveryParams (ServerDelivery.enc m2.delivery)
        ⟨"publish", [boolV true, boolV true, boolV false, natV 1, natV 1, natV 2, natV 2]⟩ =
        some (ServerDelivery.enc ⟨1, 1, 2, 1, true⟩) := by
      rw [ServerDelivery.step_publish]
      simp [MultiBounds.deliveryParams, s2, m2, hClaim1, hRev2]
    have hS3 : MultiTakeoverStep s2 { s with members := setSlot s.members idx (readySlot tid .deliver) } := by
      have h := MultiTakeoverStep.submitMember 1 1 hGet2 rfl rfl rfl hWr hSt hM3 hPub memberPub_holds
      simpa [s2, m2, m1, readySlot, initSlot, initDispatch, hE3, setSlot_twice] using h
    exact .cons hS1 (.cons hS2 (.cons hS3 (.nil _)))

def readyPrefix (gs : List Goal) (startID k : Nat) : List MemberSlot :=
  ((gs.zipIdx startID).zipIdx 0).map fun ⟨⟨g, tid⟩, i⟩ =>
    if i < k then readySlot tid g else initSlot tid g

private theorem readyPrefix_zero (gs : List Goal) (startID : Nat) :
    readyPrefix gs startID 0 = initSlots gs startID := by
  unfold readyPrefix initSlots
  have hAux : ∀ (xs : List (Goal × Nat)) (n : Nat),
      (xs.zipIdx n).map (fun ⟨⟨g, tid⟩, i⟩ => if i < 0 then readySlot tid g else initSlot tid g) =
        xs.map (fun ⟨g, tid⟩ => initSlot tid g) := by
    intro xs
    induction xs with
    | nil => intro _; rfl
    | cons p rest ih =>
      intro n
      rw [List.zipIdx_cons, List.map_cons, List.map_cons]
      simp only [Nat.not_lt_zero, ↓reduceIte]
      exact congrArg _ (ih (n + 1))
  exact hAux (gs.zipIdx startID) 0

theorem readyPrefix_full (gs : List Goal) (startID : Nat) :
    readyPrefix gs startID gs.length = (gs.zipIdx startID).map (fun ⟨g, tid⟩ => readySlot tid g) := by
  unfold readyPrefix
  have hAux : ∀ (xs : List (Goal × Nat)) (n k : Nat), n + xs.length ≤ k →
      (xs.zipIdx n).map (fun ⟨⟨g, tid⟩, i⟩ => if i < k then readySlot tid g else initSlot tid g) =
        xs.map (fun ⟨g, tid⟩ => readySlot tid g) := by
    intro xs
    induction xs with
    | nil => intro _ _ _; rfl
    | cons p rest ih =>
      intro n k hLe
      have hLt : n < k := by simp at hLe; omega
      simp [List.zipIdx_cons, hLt, ih (n + 1) k (by simp at hLe; omega)]
  exact hAux (gs.zipIdx startID) 0 gs.length (by simp)

private theorem readyPrefix_length (gs : List Goal) (startID k : Nat) :
    (readyPrefix gs startID k).length = gs.length := by
  simp [readyPrefix]

private theorem readyPrefix_getElem? (gs : List Goal) (startID k i : Nat) (hLt : i < gs.length) :
    (readyPrefix gs startID k)[i]? =
      some (if i < k then readySlot (startID + i) gs[i] else initSlot (startID + i) gs[i]) := by
  have hLen : i < (readyPrefix gs startID k).length := by simpa [readyPrefix_length] using hLt
  rw [List.getElem?_eq_getElem hLen]
  simp [readyPrefix, List.getElem_zipIdx]

private theorem setSlot_readyPrefix (gs : List Goal) (startID k : Nat) (hLt : k < gs.length) :
    setSlot (readyPrefix gs startID k) k (readySlot (startID + k) gs[k]) =
      readyPrefix gs startID (k + 1) := by
  unfold setSlot
  apply List.ext_getElem (by simp [readyPrefix_length])
  intro i h1 h2
  have hi : i < gs.length := by simpa [readyPrefix_length] using h2
  by_cases hik : i = k
  · subst hik
    rw [List.getElem_set_self]
    have hEq := readyPrefix_getElem? gs startID (i + 1) i hi
    rw [List.getElem?_eq_getElem h2] at hEq
    have hSimp : readySlot (startID + i) gs[i] =
        (if i < i + 1 then readySlot (startID + i) gs[i] else initSlot (startID + i) gs[i]) := by
      simp
    exact hSimp.trans (Option.some.inj hEq).symm
  · rw [List.getElem_set_ne (Ne.symm hik)]
    have hA := readyPrefix_getElem? gs startID k i hi
    have hB := readyPrefix_getElem? gs startID (k + 1) i hi
    rw [List.getElem?_eq_getElem (by simpa [readyPrefix_length] using hi)] at hA
    rw [List.getElem?_eq_getElem h2] at hB
    have hIff : (i < k) ↔ (i < k + 1) := by omega
    rw [Option.some.inj hA, Option.some.inj hB]
    by_cases h : i < k
    · simp [h, hIff.mp h]
    · simp [h, mt hIff.mpr h]

theorem prepare_init_prefix (bounds : MultiBounds) (gs : List Goal) (startID : Nat)
    (hClaim1 : 1 ≤ bounds.maxClaimGen) (hRev2 : 2 ≤ bounds.maxDeliveryRev) (k : Nat)
    (hLe : k ≤ gs.length) :
    Path MultiTakeoverStep (initialState bounds gs startID)
      { initialState bounds gs startID with members := readyPrefix gs startID k } := by
  induction k with
  | zero =>
    have hEq : { initialState bounds gs startID with members := readyPrefix gs startID 0 } =
        initialState bounds gs startID := by
      simp [readyPrefix_zero, initialState]
    rw [hEq]; exact .nil _
  | succ k ih =>
    have hLt : k < gs.length := hLe
    have pPrev := ih (Nat.le_of_succ_le hLe)
    let sK : MultiState := { initialState bounds gs startID with members := readyPrefix gs startID k }
    have hGetK : sK.members[k]? = some (initSlot (startID + k) gs[k]) := by
      dsimp [sK]; rw [readyPrefix_getElem? gs startID k k hLt]; simp
    have pStep := prepare_init_slot hGetK hClaim1 hRev2
    have hSet := setSlot_readyPrefix gs startID k hLt
    exact pPrev.append (by simpa [sK, hSet] using pStep)

/-! ## Step helpers for coordinator, target, and member takeovers -/

private theorem coord_claim_step {s : MultiState}
    (hBnd : s.coord.gen ≤ s.bounds.maxCoordGen) (hNotV : ¬ServerGroupLease.Valid s.coord)
    (hRoom : s.coord.gen + 1 ≤ s.bounds.maxCoordGen) :
    MultiTakeoverStep s { s with coord := ⟨1, s.coord.gen + 1, true⟩ } := by
  have hCl : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
      ⟨"claim", [boolV false, natV 0, natV 0, boolV false, boolV false, natV s.coord.gen,
        boolV true, boolV true]⟩ = some (ServerGroupLease.enc ⟨1, s.coord.gen + 1, true⟩) := by
    rw [ServerGroupLease.step_claim]
    simp [MultiBounds.coordParams, hBnd, hNotV, hRoom]
  exact .claimCoord s.coord.gen true true hCl

private theorem coord_expire_step {s : MultiState} (hLive : s.coord.live = true) :
    MultiTakeoverStep s { s with coord := ⟨s.coord.st, s.coord.gen, false⟩ } := by
  have hExp : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
      ⟨"expire", []⟩ = some (ServerGroupLease.enc ⟨s.coord.st, s.coord.gen, false⟩) := by
    rw [ServerGroupLease.step_expire]; simp [hLive]
  exact .expireCoord hExp

private theorem member_takeover_republish_step {s : MultiState} {idx : Nat} {m : MemberSlot}
    (hGet : s.members[idx]? = some m) (hDel : m.goal = .deliver) (hCol : m.card.col = 3)
    (hHeld : m.claim.held = true) (hLive : m.claim.live = true) (hUnbnd : m.dispatch.bound = false)
    (hGenBnd : m.claim.gen ≤ s.bounds.maxClaimGen) (hGenRoom : m.claim.gen + 1 ≤ s.bounds.maxClaimGen)
    (hRevRoom : m.cardRev + 1 ≤ s.bounds.maxDeliveryRev) :
    let m1 : MemberSlot := { m with
      claim := ⟨true, 2, m.claim.gen + 1, true⟩
      delivery := ⟨1, m.claim.gen + 1, m.cardRev + 1, 1, true⟩
      cardRev := m.cardRev + 1
      cycleBound := true }
    Path MultiTakeoverStep s { s with members := setSlot s.members idx m1 } := by
  intro m1
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  have hExp : step ServerClaim.M s.bounds.claimParams (ServerClaim.enc m.claim)
      ⟨"expire", []⟩ = some (ServerClaim.enc ⟨m.claim.held, m.claim.st, m.claim.gen, false⟩) := by
    rw [ServerClaim.step_expire]; simp [hLive]
  let mExp : MemberSlot := { m with claim := ⟨m.claim.held, m.claim.st, m.claim.gen, false⟩ }
  let sExp : MultiState := { s with members := setSlot s.members idx mExp }
  have hS1 : MultiTakeoverStep s sExp := .expireMember hGet hExp
  have hGetExp : sExp.members[idx]? = some mExp := by simp [sExp, setSlot, List.getElem?_set_self hLt]
  have hTk : step ServerClaim.M sExp.bounds.claimParams (ServerClaim.enc mExp.claim)
      ⟨"takeover", [natV m.claim.gen, boolV true, boolV false, natV 0, natV 0]⟩ =
      some (ServerClaim.enc ⟨true, 2, m.claim.gen + 1, true⟩) := by
    rw [ServerClaim.step_takeover]
    simp [MultiBounds.claimParams, sExp, mExp, ServerClaim.Valid, hGenBnd, hHeld, hGenRoom]
  let mTk : MemberSlot := { mExp with claim := ⟨true, 2, m.claim.gen + 1, true⟩, cycleBound := false }
  let sTk : MultiState := { s with members := setSlot s.members idx mTk }
  have hS2 : MultiTakeoverStep sExp sTk := by
    have h := MultiTakeoverStep.takeoverMember m.claim.gen 0 0 false hGetExp hTk
    simpa [sExp, sTk, mTk, setSlot_twice] using h
  have hGetTk : sTk.members[idx]? = some mTk := by simp [sTk, setSlot, List.getElem?_set_self hLt]
  have hWr : step ServerClaim.M sTk.bounds.claimParams (ServerClaim.enc mTk.claim)
      ⟨"write", [natV (m.claim.gen + 1), natV (m.claim.gen + 1), boolV false]⟩ =
      some (ServerClaim.enc mTk.claim) := by
    rw [ServerClaim.step_write]
    simp [MultiBounds.claimParams, sTk, mTk, ServerClaim.Holder, hGenRoom]
  have hSt : step ServerClaim.M sTk.bounds.claimParams (ServerClaim.enc mTk.claim)
      ⟨"standing", [natV (m.claim.gen + 1)]⟩ = some (ServerClaim.enc mTk.claim) := by
    rw [ServerClaim.step_standing]
    simp [MultiBounds.claimParams, sTk, mTk, ServerClaim.Standing, hGenRoom]
  have hPub : step ServerDelivery.M sTk.bounds.deliveryParams (ServerDelivery.enc mTk.delivery)
      ⟨"publish", [boolV true, boolV true, boolV false, natV (m.claim.gen + 1), natV (m.claim.gen + 1),
        natV (m.cardRev + 1), natV (m.cardRev + 1)]⟩ =
      some (ServerDelivery.enc ⟨1, m.claim.gen + 1, m.cardRev + 1, 1, true⟩) := by
    rw [ServerDelivery.step_publish]
    simp [MultiBounds.deliveryParams, sTk, mTk, hGenRoom, hRevRoom]
  have hS3 : MultiTakeoverStep sTk { s with members := setSlot s.members idx m1 } := by
    have h := MultiTakeoverStep.republishMember (m.claim.gen + 1) (m.claim.gen + 1)
      hGetTk hDel hCol hUnbnd hWr hSt hPub memberPub_holds
    simpa [sTk, mTk, mExp, m1, setSlot_twice] using h
  exact .cons hS1 (.cons hS2 (.cons hS3 (.nil _)))

private theorem path_remote_reviewed_monotone {s t : MultiState}
    (p : Path MultiTakeoverStep s t) : s.remote.reviewed = true → t.remote.reviewed = true := by
  induction p with
  | nil _ => exact id
  | cons h _ ih =>
    intro hR
    apply ih
    cases h with
    | applyInFlightPush _ _ _ => simp [applyRemoteCAS, hR]
    | _ => exact hR

private theorem path_committed_implies_reviewed {s t : MultiState}
    (p : Path MultiTakeoverStep s t) :
    (∀ g, s.committedExecs g = none) →
    (∃ g ce, t.committedExecs g = some ce) →
    t.remote.reviewed = true := by
  induction p with
  | nil _ =>
    intro hNone ⟨g, ce, hSome⟩
    rw [hNone g] at hSome; cases hSome
  | @cons s1 s2 s3 h rest ih =>
    intro hNone hEx
    cases h with
    | confirmTarget _ _ _ _ _ hRem _ _ _ =>
      exact path_remote_reviewed_monotone rest hRem
    | _ => exact ih hNone hEx

/-! ## Positive Witness 1: 4-member multi-takeover + multi-push CAS race -/

def goals4 : List Goal := [.deliver, .deliver, .cancel, .deliver]

/-- Concrete 4-member witness (`[deliver, deliver, cancel, deliver]`, strictly
exceeding the 3-member `WorkflowProgress.handoffRoster`) exercising:
- ≥ 2 distinct member holder takeovers & republications (slots 0 and 1, `gen 1 → 2`);
- ≥ 2 consecutive coordinator lease takeovers (`coord.gen 1 → 2 → 3`);
- ≥ 2 consecutive target execution takeovers (`target.gen 1 → 2 → 3`) with two
  concurrent in-flight Git CAS push attempts where only one advances remote (`advances = 1`);
- historical committed execution retention (`committedExecs 2` stays readable alongside `3`);
- zero integration receipt on the `.cancel` member (slot 2) and full terminal `multiOutcomes`. -/
theorem multi_takeover_four_member_witness :
    ∃ t : MultiState,
      Path MultiTakeoverStep (initialState witnessBounds goals4 1) t ∧
      multiOutcomes t = some goals4 ∧
      3 ≤ t.coord.gen ∧
      3 ≤ t.target.gen ∧
      (t.committedExecs 2).isSome ∧
      (t.committedExecs 3).isSome ∧
      t.remote.advances = 1 ∧
      ∀ m ∈ t.members, m.goal = .cancel → m.receiptGen = none ∧ m.archivedRecord = some cancelledRecord := by
  let s0 := initialState witnessBounds goals4 1
  have pPrep := prepare_init_prefix witnessBounds goals4 1 (by decide) (by decide) 4 (by decide)
  let msReady : List MemberSlot :=
    [readySlot 1 .deliver, readySlot 2 .deliver, readySlot 3 .cancel, readySlot 4 .deliver]
  have hMsEq : readyPrefix goals4 1 4 = msReady := rfl
  let s1 : MultiState := { s0 with members := msReady }
  have p1 : Path MultiTakeoverStep s0 s1 := by simpa [s0, s1, hMsEq] using pPrep
  -- Member 0 takeover & republish (gen 1 -> 2, cardRev 2 -> 3)
  have pTk0 := member_takeover_republish_step (s := s1) (idx := 0) (m := readySlot 1 .deliver)
    rfl rfl rfl rfl rfl rfl (by decide) (by decide) (by decide)
  let m0' : MemberSlot := { readySlot 1 .deliver with
    claim := ⟨true, 2, 2, true⟩, delivery := ⟨1, 2, 3, 1, true⟩, cardRev := 3, cycleBound := true }
  let s2 : MultiState := { s1 with members := [m0', readySlot 2 .deliver, readySlot 3 .cancel, readySlot 4 .deliver] }
  have p2 : Path MultiTakeoverStep s1 s2 := pTk0
  -- Member 1 takeover & republish (gen 1 -> 2, cardRev 2 -> 3)
  have pTk1 := member_takeover_republish_step (s := s2) (idx := 1) (m := readySlot 2 .deliver)
    rfl rfl rfl rfl rfl rfl (by decide) (by decide) (by decide)
  let m1' : MemberSlot := { readySlot 2 .deliver with
    claim := ⟨true, 2, 2, true⟩, delivery := ⟨1, 2, 3, 1, true⟩, cardRev := 3, cycleBound := true }
  let s3 : MultiState := { s1 with members := [m0', m1', readySlot 3 .cancel, readySlot 4 .deliver] }
  have p3 : Path MultiTakeoverStep s2 s3 := pTk1
  -- Seal review
  have hReady3 : ∀ m ∈ s3.members, MemberReadyForIntegration s3.bounds m := by
    intro m hm
    simp only [s3, List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl
    · refine .inr ⟨rfl, rfl, ?_, ?_, rfl⟩
      · rw [ServerClaim.step_standing]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, m0']
      · rw [ServerDelivery.step_guard]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.deliveryParams, m0']
    · refine .inr ⟨rfl, rfl, ?_, ?_, rfl⟩
      · rw [ServerClaim.step_standing]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, m1']
      · rw [ServerDelivery.step_guard]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.deliveryParams, m1']
    · exact ⟨rfl, rfl, rfl, rfl, rfl⟩
    · refine .inr ⟨rfl, rfl, ?_, ?_, rfl⟩
      · rw [ServerClaim.step_standing]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, readySlot]
      · rw [ServerDelivery.step_guard]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.deliveryParams, readySlot]
  let s4 : MultiState := { s3 with review := .reviewed }
  have hStep4 : MultiTakeoverStep s3 s4 := .sealReview rfl (by decide) hReady3
  -- Coordinator claim (gen 1) -> expire -> takeover (gen 2) -> expire -> takeover (gen 3)
  let s5a : MultiState := { s4 with coord := ⟨1, 1, true⟩ }
  have h5a : MultiTakeoverStep s4 s5a :=
    coord_claim_step (by decide) (by simp [s4, s3, s1, s0, initialState, ServerGroupLease.Valid]) (by decide)
  let s5b : MultiState := { s5a with coord := ⟨1, 1, false⟩ }
  have h5b : MultiTakeoverStep s5a s5b := coord_expire_step rfl
  let s5c : MultiState := { s5b with coord := ⟨1, 2, true⟩ }
  have h5c : MultiTakeoverStep s5b s5c := coord_claim_step (by decide) (by simp [s5b, ServerGroupLease.Valid]) (by decide)
  let s5d : MultiState := { s5c with coord := ⟨1, 2, false⟩ }
  have h5d : MultiTakeoverStep s5c s5d := coord_expire_step rfl
  let s5 : MultiState := { s5d with coord := ⟨1, 3, true⟩ }
  have h5e : MultiTakeoverStep s5d s5 := coord_claim_step (by decide) (by simp [s5d, ServerGroupLease.Valid]) (by decide)
  -- Target gen 1 reserve + push intent #1 + expire before push applies
  have hCoordSt5 : step ServerGroupLease.M s5.bounds.coordParams (ServerGroupLease.enc s5.coord)
      ⟨"standing", [natV 3]⟩ = some (ServerGroupLease.enc s5.coord) := by
    rw [ServerGroupLease.step_standing]
    simp [s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing]
  have hCG5 : step ServerIntegration.M s5.bounds.targetParams (ServerIntegration.enc s5.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s5.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  let it1 : ServerIntegration.It := ⟨1, 1, 1, true, 1, 3, false, 3, false⟩
  have hCT1 : step ServerIntegration.M s5.bounds.targetParams (ServerIntegration.enc s5.target)
      ⟨"claim", [natV 0, natV 0, boolV true, boolV true, boolV false, boolV true, boolV true,
        natV 3, enumV 3, boolV false]⟩ = some (ServerIntegration.enc it1) := by
    rw [ServerIntegration.step_claim]
    simp [s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, ServerIntegration.Valid, it1]
  let s6a : MultiState := { s5 with target := it1, reservedMembers := rosterMemberMap s5.members }
  have h6a : MultiTakeoverStep s5 s6a :=
    .reserveDirect 0 0 3 true true false rfl (by unfold fits; decide) (by decide) hReady3 (fun h => h) hCoordSt5 hCG5 hCT1
  have hG6a : step ServerIntegration.M s6a.bounds.targetParams (ServerIntegration.enc s6a.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3, boolV true, boolV true,
        boolV true, boolV true]⟩ = some (ServerIntegration.enc s6a.target) := by
    rw [ServerIntegration.step_guard]
    simp [s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds, MultiBounds.targetParams,
      it1, ServerIntegration.Owner, ServerIntegration.Actor]
  let it1p : ServerIntegration.It := { it1 with ph := 2, rev := 2, ob := true }
  have hP6a : step ServerIntegration.M s6a.bounds.targetParams (ServerIntegration.enc s6a.target)
      ⟨"pushing", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3, boolV true, boolV true,
        natV 1, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc it1p) := by
    rw [ServerIntegration.step_pushing]
    simp [s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds, MultiBounds.targetParams,
      it1, it1p, ServerIntegration.Owner, ServerIntegration.Actor]
  let s6b : MultiState := { s6a with target := it1p, inFlightPushes := [⟨1, 3, true, false⟩] }
  have h6b : MultiTakeoverStep s6a s6b := .recordPushIntent (s := s6a) 1 1 3 1 true hCoordSt5 hG6a hP6a
  let it1e : ServerIntegration.It := { it1p with live := false }
  have hExp1 : step ServerIntegration.M s6b.bounds.targetParams (ServerIntegration.enc s6b.target)
      ⟨"expire", []⟩ = some (ServerIntegration.enc it1e) := by
    rw [ServerIntegration.step_expire]; simp [s6b, it1p, it1, it1e]
  let s6c : MultiState := { s6b with target := it1e }
  have h6c : MultiTakeoverStep s6b s6c := .expireTarget hExp1
  -- Target gen 2 takeover + push intent #2 + BOTH concurrent CAS pushes apply (advances = 1!) + confirm gen 2
  have hCG6c : step ServerIntegration.M s6c.bounds.targetParams (ServerIntegration.enc s6c.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s6c.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  let it2 : ServerIntegration.It := ⟨1, 2, 3, true, 1, 3, false, 3, false⟩
  have hCT2 : step ServerIntegration.M s6c.bounds.targetParams (ServerIntegration.enc s6c.target)
      ⟨"claim", [natV 1, natV 2, boolV true, boolV true, boolV false, boolV true, boolV true,
        natV 3, enumV 3, boolV false]⟩ = some (ServerIntegration.enc it2) := by
    rw [ServerIntegration.step_claim]
    simp [s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, it1e, it1p, it1, ServerIntegration.Valid, it2]
  let s7a : MultiState := { s6c with target := it2, reservedMembers := rosterMemberMap s6c.members }
  have h7a : MultiTakeoverStep s6c s7a :=
    .reserveDirect (s := s6c) 1 2 3 true true false rfl (by unfold fits; decide) (by decide) hReady3 (fun h => h) hCoordSt5 hCG6c hCT2
  have hG7a : step ServerIntegration.M s7a.bounds.targetParams (ServerIntegration.enc s7a.target)
      ⟨"guard", [boolV true, natV 2, natV 2, boolV true, boolV true, natV 3, boolV true, boolV true,
        boolV true, boolV true]⟩ = some (ServerIntegration.enc s7a.target) := by
    rw [ServerIntegration.step_guard]
    simp [s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, it2, ServerIntegration.Owner, ServerIntegration.Actor]
  let it2p : ServerIntegration.It := { it2 with ph := 2, rev := 4, ob := true }
  have hP7a : step ServerIntegration.M s7a.bounds.targetParams (ServerIntegration.enc s7a.target)
      ⟨"pushing", [boolV true, natV 2, natV 2, boolV true, boolV true, natV 3, boolV true, boolV true,
        natV 3, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc it2p) := by
    rw [ServerIntegration.step_pushing]
    simp [s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, it2, it2p, ServerIntegration.Owner, ServerIntegration.Actor]
  let s7b : MultiState := { s7a with
    target := it2p, inFlightPushes := [⟨1, 3, true, false⟩, ⟨2, 3, true, false⟩] }
  have h7b : MultiTakeoverStep s7a s7b := .recordPushIntent (s := s7a) 2 2 3 3 true hCoordSt5 hG7a hP7a
  let s7c : MultiState := { s7b with
    inFlightPushes := [⟨1, 3, true, true⟩, ⟨2, 3, true, false⟩]
    remote := ⟨true, 1⟩ }
  have h7c : MultiTakeoverStep s7b s7c :=
    .applyInFlightPush (s := s7b) (idx := 0) (att := ⟨1, 3, true, false⟩) rfl rfl rfl
  let s7d : MultiState := { s7c with
    inFlightPushes := [⟨1, 3, true, true⟩, ⟨2, 3, true, true⟩]
    remote := ⟨true, 1⟩ }
  have h7d : MultiTakeoverStep s7c s7d :=
    .applyInFlightPush (s := s7c) (idx := 1) (att := ⟨2, 3, true, false⟩) rfl rfl rfl
  have hG7d : step ServerIntegration.M s7d.bounds.targetParams (ServerIntegration.enc s7d.target)
      ⟨"guard", [boolV true, natV 2, natV 2, boolV true, boolV true, natV 3, boolV true, boolV true,
        boolV true, boolV true]⟩ = some (ServerIntegration.enc s7d.target) := by
    rw [ServerIntegration.step_guard]
    simp [s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, it2p, it2, ServerIntegration.Owner, ServerIntegration.Actor]
  let it2c : ServerIntegration.It := { it2p with st := 3, ph := 3, live := false, rev := 5, ob := true }
  have hC7d : step ServerIntegration.M s7d.bounds.targetParams (ServerIntegration.enc s7d.target)
      ⟨"confirm", [boolV true, natV 2, natV 2, boolV true, boolV true, natV 3, boolV true, boolV true,
        natV 4, boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc it2c) := by
    rw [ServerIntegration.step_confirm]
    simp [s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, it2p, it2, it2c, ServerIntegration.Owner, ServerIntegration.Actor]
  let s8 : MultiState := { s7d with
    target := it2c
    committedExecs := fun k => if k == 2 then some ⟨it2c, s7d.reservedMembers⟩ else s7d.committedExecs k
    members := attachReceipts 2 s7d.reservedMembers s7d.members }
  have h8 : MultiTakeoverStep s7d s8 := .confirmTarget (s := s7d) 2 2 3 4 true rfl hCoordSt5 hG7d hC7d
  let pPref : Path MultiTakeoverStep s0 s8 :=
    p1.append (p2.append (p3.append (.cons hStep4 (.cons h5a (.cons h5b (.cons h5c (.cons h5d (.cons h5e
      (.cons h6a (.cons h6b (.cons h6c (.cons h7a (.cons h7b (.cons h7c (.cons h7d (.cons h8 (.nil _)))))))))))))))))
  have hRoom8 : HasSuffixRoom s8 := by
    refine ⟨by decide, by decide, by decide, ?_⟩
    intro m hm
    simp only [s8, attachReceipts, List.mem_map] at hm
    obtain ⟨m0, hm0, rfl⟩ := hm
    simp only [s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3,
      List.mem_cons, List.not_mem_nil, or_false] at hm0
    rcases hm0 with rfl | rfl | rfl | rfl <;> split <;>
      simp [s8, s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState,
        witnessBounds, m0', m1', readySlot, initClaim, initDispatch]
  -- Target gen 3 takeover (with ct=true, no second remote push!) + confirm gen 3 (preserving committedExecs 2!)
  have hReady8 : ∀ m ∈ s8.members, MemberReadyForIntegration s8.bounds m := by
    intro m hm
    simp only [s8, attachReceipts, List.mem_map] at hm
    obtain ⟨m0, hm0, rfl⟩ := hm
    have hR := hReady3 m0 hm0
    by_cases hc : (m0.goal == .deliver && m0.card.col != 4 && (s7d.reservedMembers m0.taskID == some m0.claim.gen)) = true
    · simp only [hc, ↓reduceIte]
      cases hG : m0.goal with
      | cancel => simp [hG] at hc
      | deliver =>
        simp only [MemberReadyForIntegration, hG] at hR ⊢
        rcases hR with h4 | ⟨h3, hH, hS, hD, hC⟩
        · exact .inl ⟨h4.1, h4.2.1, h4.2.2.1, by simp⟩
        · exact .inr ⟨h3, hH, hS, hD, hC⟩
    · simp only [hc]; exact hR
  have hCG8 : step ServerIntegration.M s8.bounds.targetParams (ServerIntegration.enc s8.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s8.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  let it3 : ServerIntegration.It := ⟨1, 3, 6, true, 1, 3, true, 3, false⟩
  have hCT3 : step ServerIntegration.M s8.bounds.targetParams (ServerIntegration.enc s8.target)
      ⟨"claim", [natV 2, natV 5, boolV true, boolV true, boolV false, boolV true, boolV true,
        natV 3, enumV 3, boolV true]⟩ = some (ServerIntegration.enc it3) := by
    rw [ServerIntegration.step_claim]
    simp [s8, s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState,
      witnessBounds, MultiBounds.targetParams, it2c, it2p, it2, ServerIntegration.Valid, it3]
  have hGoals8 : MultiTakeoverModel.goals s8 = goals4 := by
    have hG := (multi_takeover_preserves_intent pPref).1.symm
    have hI : MultiTakeoverModel.goals s0 = goals4 := by decide
    exact hG.trans hI
  let s8r : MultiState := { s8 with target := it3, reservedMembers := rosterMemberMap s8.members }
  have h8r : MultiTakeoverStep s8 s8r :=
    .reserveDirect (s := s8) 2 5 3 true true true rfl (by rw [hGoals8]; unfold fits; decide)
      (by rw [hGoals8]; decide) hReady8 (fun _ => rfl) hCoordSt5 hCG8 hCT3
  have hG8r : step ServerIntegration.M s8r.bounds.targetParams (ServerIntegration.enc s8r.target)
      ⟨"guard", [boolV true, natV 3, natV 3, boolV true, boolV true, natV 3, boolV true, boolV true,
        boolV true, boolV true]⟩ = some (ServerIntegration.enc s8r.target) := by
    rw [ServerIntegration.step_guard]
    simp [s8r, s8, s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState,
      witnessBounds, MultiBounds.targetParams, it3, ServerIntegration.Owner, ServerIntegration.Actor]
  let it3c : ServerIntegration.It := { it3 with st := 3, ph := 3, live := false, rev := 7, ob := true }
  have hC8r : step ServerIntegration.M s8r.bounds.targetParams (ServerIntegration.enc s8r.target)
      ⟨"confirm", [boolV true, natV 3, natV 3, boolV true, boolV true, natV 3, boolV true, boolV true,
        natV 6, boolV true, boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc it3c) := by
    rw [ServerIntegration.step_confirm]
    simp [s8r, s8, s7d, s7c, s7b, s7a, s6c, s6b, s6a, s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState,
      witnessBounds, MultiBounds.targetParams, it3, it3c, ServerIntegration.Owner, ServerIntegration.Actor]
  let s9 : MultiState := { s8r with
    target := it3c
    committedExecs := fun k => if k == 3 then some ⟨it3c, s8r.reservedMembers⟩ else s8r.committedExecs k
    members := attachReceipts 3 s8r.reservedMembers s8r.members }
  have h9 : MultiTakeoverStep s8r s9 := .confirmTarget (s := s8r) 3 3 3 6 true rfl hCoordSt5 hG8r hC8r
  have hRoom9 : HasSuffixRoom s9 := by
    refine ⟨by decide, by decide, by decide, ?_⟩
    intro m hm
    simp only [s9, s8r, attachReceipts, List.mem_map] at hm
    obtain ⟨m1, hm1, rfl⟩ := hm
    have hBase := hRoom8.memberRoom m1 hm1
    split <;> exact hBase
  let pPref9 := pPref.append (.cons h8r (.cons h9 (.nil _)))
  obtain ⟨t9, pSuf9, hOut9, hHist9, hRemMatch9⟩ :=
    multi_takeover_reachable_progress witnessBounds goals4 1 pPref9 ⟨hRoom9, trivial, trivial⟩
  have hInv0 := initialState_inv witnessBounds goals4 1
  have hInv9 := path_preserves_inv pPref9 hInv0
  have hInvT9 := path_preserves_inv pSuf9 hInv9
  have hSafe9 := multi_takeover_authority_safety hInv9 pSuf9
  have hRevT9 : t9.remote.reviewed = true := path_remote_reviewed_monotone pSuf9 rfl
  have hAdvT9 : t9.remote.advances = 1 := by rw [hRemMatch9, hRevT9]; rfl
  have hCom2_T9 : (t9.committedExecs 2).isSome := by
    have h2 : s9.committedExecs 2 = some ⟨it2c, s7d.reservedMembers⟩ := by simp [s9, s8r, s8]
    rw [hHist9 2 _ h2]; rfl
  have hCom3_T9 : (t9.committedExecs 3).isSome := by
    have h3 : s9.committedExecs 3 = some ⟨it3c, s8r.reservedMembers⟩ := by simp [s9]
    rw [hHist9 3 _ h3]; rfl
  refine ⟨t9, pPref9.append pSuf9, hOut9, hSafe9.1, hSafe9.2.1, hCom2_T9, hCom3_T9, hAdvT9, ?_⟩
  intro m hm hCan
  have hM := (hInvT9.membersValid m hm).cancelProps hCan
  have hAux : ∀ (ms : List MemberSlot) (gs : List Goal),
      ms.mapM (slotOutcome t9) = some gs → ∀ x ∈ ms, ∃ g, slotOutcome t9 x = some g := by
    intro ms
    induction ms with
    | nil => intro _ _ _ hx; cases hx
    | cons x rest ih =>
      intro gs hMp y hy
      rw [List.mapM_cons] at hMp
      cases hX : slotOutcome t9 x with
      | none => simp [hX] at hMp
      | some g =>
        simp only [hX, Option.pure_def, Option.bind_eq_bind, Option.bind_some] at hMp
        cases hRest : rest.mapM (slotOutcome t9) with
        | none => simp [hRest] at hMp
        | some restG =>
          rcases List.mem_cons.mp hy with rfl | hmem
          · exact ⟨g, hX⟩
          · exact ih restG hRest y hmem
  obtain ⟨g, hg⟩ := hAux t9.members goals4 hOut9 m hm
  have h5 : m.card.col = 5 := by
    cases hCol : m.card.col with
    | zero => simp [slotOutcome, hCan, hCol] at hg
    | succ n =>
      match n with
      | 0 | 1 | 2 | 3 => simp [slotOutcome, hCan, hCol] at hg
      | 4 => rfl
      | _ + 5 => simp [slotOutcome, hCan, hCol] at hg
  exact ⟨hM.2.1, (hM.2.2.2 h5).2⟩

/-! ## Positive Witness 2: 257-member (`> 256`) protocol-8 paged upload multi-takeover -/

def goals257 : List Goal := List.replicate 257 .deliver

theorem goals257_exceeds_inline : ¬fits goals257 := by
  unfold fits goals257
  rw [List.length_replicate]
  decide

/-- Concrete `> 256` protocol-8 paged upload multi-takeover witness:
a 257-member roster (`¬ fits goals257`) executes protocol-8 paged upload (`257`
pages), reserves target `gen = 1`, undergoes target expiry and coordinator
takeover (`coord.gen 1 → 2`), executes a second protocol-8 paged upload to
reserve target `gen = 2`, and completes all 257 members (`remote.advances = 1`). -/
theorem multi_takeover_paged_257_witness :
    ∃ t : MultiState,
      Path MultiTakeoverStep (initialState witnessBounds goals257 1) t ∧
      ¬fits goals257 ∧
      multiOutcomes t = some goals257 ∧
      2 ≤ t.coord.gen ∧
      2 ≤ t.target.gen ∧
      t.remote.advances = 1 := by
  let s0 := initialState witnessBounds goals257 1
  have hInv0 := initialState_inv witnessBounds goals257 1
  have hLen257 : goals257.length = 257 := List.length_replicate
  have pPrep := prepare_init_prefix witnessBounds goals257 1 (by decide) (by decide)
    goals257.length (Nat.le_refl _)
  let s1 : MultiState := { s0 with members := readyPrefix goals257 1 goals257.length }
  have hEachReady1 : ∀ m ∈ s1.members, ∃ tid, m = readySlot tid .deliver := by
    intro m hm
    dsimp [s1] at hm
    rw [readyPrefix_full] at hm
    obtain ⟨⟨g, tid⟩, hIn, rfl⟩ := List.mem_map.mp hm
    have hg : g = .deliver := by
      have hMemG : g ∈ goals257 := by
        have hFst : g ∈ (goals257.zipIdx 1).map Prod.fst := List.mem_map.mpr ⟨(g, tid), hIn, rfl⟩
        simpa [list_map_fst_zipIdx] using hFst
      exact List.eq_of_mem_replicate hMemG
    subst hg; exact ⟨tid, rfl⟩
  have hReady1 : ∀ m ∈ s1.members, MemberReadyForIntegration s1.bounds m := by
    intro m hm
    obtain ⟨tid, rfl⟩ := hEachReady1 m hm
    refine .inr ⟨rfl, rfl, ?_, ?_, rfl⟩
    · rw [ServerClaim.step_standing]
      simp [s1, s0, initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, readySlot]
    · rw [ServerDelivery.step_guard]
      simp [s1, s0, initialState, witnessBounds, MultiBounds.deliveryParams, readySlot]
  have hGoals1 : MultiTakeoverModel.goals s1 = goals257 := by
    have hG := (multi_takeover_preserves_intent pPrep).1.symm
    have hI : MultiTakeoverModel.goals s0 = goals257 := by
      unfold MultiTakeoverModel.goals s0 initialState initSlots
      rw [List.map_map]
      have : ((fun x => x.goal) ∘ fun (p : Goal × Nat) => initSlot p.2 p.1) = Prod.fst := rfl
      rw [this, list_map_fst_zipIdx]
    exact hG.trans hI
  have hLive1 : 0 < (MultiTakeoverModel.goals s1).count .deliver := by
    rw [hGoals1]; unfold goals257; rw [List.count_replicate_self]; decide
  have hNotFit1 : ¬fits (MultiTakeoverModel.goals s1) := by
    rw [hGoals1]; exact goals257_exceeds_inline
  let s2 : MultiState := { s1 with review := .reviewed }
  have hS2 : MultiTakeoverStep s1 s2 := .sealReview rfl hLive1 hReady1
  let s3 : MultiState := { s2 with coord := ⟨1, 1, true⟩ }
  have hS3 : MultiTakeoverStep s2 s3 :=
    coord_claim_step (by decide) (by simp [s2, s1, s0, initialState, ServerGroupLease.Valid]) (by decide)
  have hInv3 := path_preserves_inv (pPrep.append (.cons hS2 (.cons hS3 (.nil _)))) hInv0
  let pages := singleUploadPages s3.members
  have hCoord3 : step ServerGroupLease.M s3.bounds.coordParams (ServerGroupLease.enc s3.coord)
      ⟨"standing", [natV 1]⟩ = some (ServerGroupLease.enc s3.coord) := by
    rw [ServerGroupLease.step_standing]
    simp [s3, s2, s1, s0, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing]
  have hStartUp : MultiTakeoverStep s3 { s3 with upload := some ⟨[], pages, true, 1⟩ } :=
    .startPagedUpload pages rfl rfl hNotFit1 hCoord3
      (singleUploadPages_ordered s3.members hInv3.idsOrdered)
      (singleUploadPages_members s3.members) (singleUploadPages_goals s3.members)
  have hSendUp := send_upload_pages pages { s3 with upload := some ⟨[], pages, true, 1⟩ } [] true 1 rfl
  let s3u : MultiState := { s3 with upload := some ⟨pages, [], true, 1⟩ }
  have hNeMem3 : s3.members ≠ [] := by
    intro hNil
    have hL0 : s3.members.length = 0 := congrArg List.length hNil
    have hL : s3.members.length = 257 := by simpa [s3, s2, s1, readyPrefix_length] using hLen257
    rw [hL] at hL0; exact absurd hL0 (by decide)
  have hSnap3 : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true true true
      (uploadPageMembers pages) (currentVersions s3u) = true := by
    unfold RosterAssembly.acceptsSnapshot currentVersions
    dsimp only [s3u, pages]
    rw [singleUploadPages_nonempty hNeMem3, RosterAssembly.complete_claim,
      (RosterAssembly.same_members_iff _ _).mpr (singleUploadPages_members s3.members)]
    rfl
  have hCG3 : step ServerIntegration.M s3u.bounds.targetParams (ServerIntegration.enc s3u.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s3u.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  let it1 : ServerIntegration.It := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩
  have hCT1 : step ServerIntegration.M s3u.bounds.targetParams (ServerIntegration.enc s3u.target)
      ⟨"claim", [natV 0, natV 0, boolV true, boolV true, boolV false, boolV true, boolV true,
        natV 1, enumV 3, boolV false]⟩ = some (ServerIntegration.enc it1) := by
    rw [ServerIntegration.step_claim]
    simp [s3u, s3, s2, s1, s0, initialState, witnessBounds,
      MultiBounds.targetParams, ServerIntegration.Valid, it1]
  let s4 : MultiState := { s3 with upload := none, target := it1, reservedMembers := rosterMemberMap s3.members }
  have hRes1 : MultiTakeoverStep s3u s4 :=
    .reserveFromUpload 0 0 1 true true false (s := s3u) rfl (u := ⟨pages, [], true, 1⟩) rfl rfl rfl
      (by decide) hSnap3 hLive1 hReady1 (fun h => h) hCoord3 hCG3 hCT1
  let it1e : ServerIntegration.It := { it1 with live := false }
  have hExpT1 : step ServerIntegration.M s4.bounds.targetParams (ServerIntegration.enc s4.target)
      ⟨"expire", []⟩ = some (ServerIntegration.enc it1e) := by
    rw [ServerIntegration.step_expire]; simp [s4, it1, it1e]
  let s5a : MultiState := { s4 with target := it1e }
  have hS5a : MultiTakeoverStep s4 s5a := .expireTarget hExpT1
  let s5b : MultiState := { s5a with coord := ⟨1, 1, false⟩ }
  have hS5b : MultiTakeoverStep s5a s5b := coord_expire_step rfl
  let s5 : MultiState := { s5b with coord := ⟨1, 2, true⟩ }
  have hS5c : MultiTakeoverStep s5b s5 := coord_claim_step (by decide) (by simp [s5b, ServerGroupLease.Valid]) (by decide)
  have hCoord5 : step ServerGroupLease.M s5.bounds.coordParams (ServerGroupLease.enc s5.coord)
      ⟨"standing", [natV 2]⟩ = some (ServerGroupLease.enc s5.coord) := by
    rw [ServerGroupLease.step_standing]
    simp [s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds, MultiBounds.coordParams, ServerGroupLease.Standing]
  have hStartUp2 : MultiTakeoverStep s5 { s5 with upload := some ⟨[], pages, true, 2⟩ } :=
    .startPagedUpload pages rfl rfl hNotFit1 hCoord5
      (singleUploadPages_ordered s3.members hInv3.idsOrdered)
      (singleUploadPages_members s3.members) (singleUploadPages_goals s3.members)
  have hSendUp2 := send_upload_pages pages { s5 with upload := some ⟨[], pages, true, 2⟩ } [] true 2 rfl
  let s5u : MultiState := { s5 with upload := some ⟨pages, [], true, 2⟩ }
  have hCG5 : step ServerIntegration.M s5u.bounds.targetParams (ServerIntegration.enc s5u.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s5u.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  let it2 : ServerIntegration.It := ⟨1, 2, 2, true, 1, 3, false, 2, false⟩
  have hCT2 : step ServerIntegration.M s5u.bounds.targetParams (ServerIntegration.enc s5u.target)
      ⟨"claim", [natV 1, natV 1, boolV true, boolV true, boolV false, boolV true, boolV true,
        natV 2, enumV 3, boolV false]⟩ = some (ServerIntegration.enc it2) := by
    rw [ServerIntegration.step_claim]
    simp [s5u, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds, MultiBounds.targetParams,
      it1e, it1, ServerIntegration.Valid, it2]
  let s6 : MultiState := { s5 with upload := none, target := it2, reservedMembers := rosterMemberMap s3.members }
  have hRes2 : MultiTakeoverStep s5u s6 :=
    .reserveFromUpload 1 1 2 true true false (s := s5u) rfl (u := ⟨pages, [], true, 2⟩) rfl rfl rfl
      (by decide) hSnap3 hLive1 hReady1 (fun h => h) hCoord5 hCG5 hCT2
  let pUp1 : Path MultiTakeoverStep s3 s3u := .cons hStartUp (by simpa [s3u] using hSendUp)
  let pUp2 : Path MultiTakeoverStep s5 s5u := .cons hStartUp2 (by simpa [s5u] using hSendUp2)
  let pPref : Path MultiTakeoverStep s0 s6 :=
    pPrep.append (.cons hS2 (.cons hS3 (pUp1.append (.cons hRes1 (.cons hS5a (.cons hS5b (.cons hS5c
      (pUp2.append (.cons hRes2 (.nil _))))))))))
  have hRoom6 : HasSuffixRoom s6 := by
    refine ⟨by simp [s6, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds],
      by simp [s6, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds, it2],
      by simp [s6, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds, it2], ?_⟩
    intro m hm
    obtain ⟨tid, rfl⟩ := hEachReady1 m hm
    simp [s6, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds, readySlot, initDispatch]
  obtain ⟨t, pSuf, hOut, _, hRemMatch⟩ :=
    multi_takeover_reachable_progress witnessBounds goals257 1 pPref ⟨hRoom6, trivial, trivial⟩
  have hInv6 := path_preserves_inv pPref hInv0
  have hInvT := path_preserves_inv pSuf hInv6
  have hSafe := multi_takeover_authority_safety hInv6 pSuf
  have hM0In : ∃ m ∈ t.members, m.goal = .deliver ∧ m.card.col = 4 := by
    have hLenT : t.members.length = 257 := by
      have hG := (multi_takeover_preserves_intent (pPref.append pSuf)).1.symm
      have hI : MultiTakeoverModel.goals s0 = goals257 := by
        unfold MultiTakeoverModel.goals s0 initialState initSlots
        rw [List.map_map]
        have : ((fun x => x.goal) ∘ fun (p : Goal × Nat) => initSlot p.2 p.1) = Prod.fst := rfl
        rw [this, list_map_fst_zipIdx]
      simpa [MultiTakeoverModel.goals, hLen257] using congrArg List.length (hG.trans hI)
    have hPos : 0 < t.members.length := by omega
    let m0 := t.members[0]
    have hm0 : m0 ∈ t.members := List.getElem_mem hPos
    have hG0 : m0.goal = .deliver := by
      have hG := (multi_takeover_preserves_intent (pPref.append pSuf)).1.symm
      have hI : MultiTakeoverModel.goals s0 = goals257 := by
        unfold MultiTakeoverModel.goals s0 initialState initSlots
        rw [List.map_map]
        have : ((fun x => x.goal) ∘ fun (p : Goal × Nat) => initSlot p.2 p.1) = Prod.fst := rfl
        rw [this, list_map_fst_zipIdx]
      have hEq := congrArg (fun xs => xs[0]?) (hG.trans hI)
      simp only [MultiTakeoverModel.goals, goals257, List.getElem?_map,
        List.getElem?_eq_getElem hPos, List.getElem?_replicate] at hEq
      have h0lt : 0 < 257 := by decide
      simp only [h0lt, ↓reduceIte, Option.map_some, Option.some.injEq] at hEq
      exact hEq
    have hOut0 : slotOutcome t m0 = some .deliver := by
      cases hList : t.members with
      | nil => simp [hList] at hPos
      | cons hd tl =>
        have hEqHd : m0 = hd := by simp [m0, hList]
        rw [hEqHd]
        unfold multiOutcomes at hOut
        rw [hList, List.mapM_cons] at hOut
        cases hX : slotOutcome t hd with
        | none => simp [hX] at hOut
        | some g =>
          simp only [hX, Option.pure_def, Option.bind_eq_bind, Option.bind_some] at hOut
          cases hRest : tl.mapM (slotOutcome t) with
          | none => simp [hRest] at hOut
          | some restG =>
            simp only [hRest, Option.bind_some, Option.some.injEq] at hOut
            rw [show goals257 = .deliver :: List.replicate 256 .deliver from rfl] at hOut
            cases hOut; rfl
    have hCol4 : m0.card.col = 4 := by
      cases hC : m0.card.col with
      | zero =>
        simp [slotOutcome, hG0, hC] at hOut0
        cases hrg : m0.receiptGen <;> simp [hrg] at hOut0
        rename_i rg; cases hce : t.committedExecs rg <;> simp [hce] at hOut0
      | succ n =>
        match n with
        | 0 | 1 | 2 =>
          simp [slotOutcome, hG0, hC] at hOut0
          cases hrg : m0.receiptGen <;> simp [hrg] at hOut0
          rename_i rg; cases hce : t.committedExecs rg <;> simp [hce] at hOut0
        | 3 => rfl
        | _ + 4 =>
          simp [slotOutcome, hG0, hC] at hOut0
          cases hrg : m0.receiptGen <;> simp [hrg] at hOut0
          rename_i rg; cases hce : t.committedExecs rg <;> simp [hce] at hOut0
    exact ⟨m0, hm0, hG0, hCol4⟩
  obtain ⟨m0, hm0, hG0, hCol4⟩ := hM0In
  obtain ⟨_, _, _, _, rg, ce, hRec⟩ := ((hInvT.membersValid m0 hm0).deliverProps hG0).2 hCol4
  have hRevT : t.remote.reviewed = true :=
    path_committed_implies_reviewed (pPref.append pSuf) (fun _ => rfl) ⟨rg, ce, hRec.2.2.2.1⟩
  exact ⟨t, pPref.append pSuf, goals257_exceeds_inline, hOut,
    hSafe.1, hSafe.2.1, by rw [hRemMatch, hRevT]; rfl⟩

end KanderFormal.Proofs.MultiTakeoverProgress

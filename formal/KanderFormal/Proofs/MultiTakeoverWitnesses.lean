import KanderFormal.Proofs.MultiTakeoverProgress

/-! Concrete non-empty witnesses for generalized multi-takeover workflow progress
(`MultiTakeoverProgress`):
1. `multi_takeover_four_member_witness`: 4-member roster (`[deliver, deliver,
   cancel, deliver]`) with ≥ 2 member holder takeovers, ≥ 2 coordinator
   takeovers (`1 → 2 → 3`), post-reservation mid-push member withdrawal
   (`withdrawAfterReserve`), ≥ 2 genuine consecutive lapsed target lease
   takeovers on the SAME target (`gen 1 lapse → gen 2 lapse → gen 3`), 3-way
   concurrent in-flight Git CAS push race (`advances = 1`), immutable
   historical executions (`3` & `4`), and zero receipt / zero `committedExecs`
   inclusion on the withdrawn member.
2. `multi_takeover_paged_257_witness`: 257-member (`> 256`) protocol-8 paged
   upload witness across 2 consecutive lapsed target takeovers (`1 → 2 → 3`)
   and 2 coordinator takeovers (`1 → 2 → 3`). -/
namespace KanderFormal.Proofs.MultiTakeoverProgress

open KanderFormal Machines WorkflowProgress WorkflowRecords MultiTakeoverModel

/-! ## Exact fresh-slot preparation helpers -/

abbrev initCard : CardLifecycle.Card := ⟨0, false, 0, false⟩
abbrev initClaim : ServerClaim.Cl := ⟨false, 0, 0, false⟩
abbrev initDelivery : ServerDelivery.Dl := ⟨0, 0, 0, 0, false⟩
abbrev initDispatch : Dispatch.Dp := ⟨0, 0, false, 0, 0, false, false, false, false, false⟩
abbrev initCoord : ServerGroupLease.Gl := ⟨0, 0, false⟩
abbrev initTarget : ServerIntegration.It := ⟨0, 0, 0, false, 0, 0, false, 0, false⟩

def witnessBounds : MultiBounds := ⟨16, 16, 16, 32, 16, 16, 8⟩

def reviewGit (tid : Nat) : TaskGit := ⟨"task/" ++ toString tid, "v2"⟩

theorem reviewGit_valid (tid : Nat) : (reviewGit tid).valid = true := by
  have h : validTarget "v2" = true := by decide
  simp [TaskGit.valid, reviewGit, h]

def reviewSlot (tid : Nat) (g : Goal) : MemberSlot :=
  ⟨tid, g, true, ⟨3, true, 0, false⟩, ⟨true, 2, 1, true⟩, ⟨1, 1, 2, 1, true⟩, 2, true, initDispatch, none, none, none, none, reviewGit tid, none, none, false⟩

def readySlot (tid : Nat) : Goal → MemberSlot
  | .deliver => reviewSlot tid .deliver
  | .cancel => ⟨tid, .cancel, true, ⟨5, true, 0, true⟩, initClaim, initDelivery, 1, false, initDispatch, none, none, some cancelledRecord, none, {}, none, none, false⟩

theorem standingReviewSlot_reviewSlot (tid : Nat) (g : Goal) :
    standingReviewSlot (reviewSlot tid g) = true := by
  unfold standingReviewSlot reviewSlot
  simp only [beq_self_eq_true, Bool.not_false, Option.isNone_none, Bool.and_true, Bool.true_and]
  have h1 : memberAccepts "contributorStanding" [true, true] = true := by decide
  have h2 : memberAccepts "publication" [true, false, true, true, true] = true := by decide
  simp [h1, h2]

private theorem setSlot_twice (xs : List MemberSlot) (idx : Nat) (a b : MemberSlot) :
    setSlot (setSlot xs idx a) idx b = setSlot xs idx b := by
  unfold setSlot
  apply List.ext_getElem (by simp)
  intro i h1 h2
  by_cases hi : i = idx
  · subst hi; simp [List.getElem_set_self]
  · simp [List.getElem_set_ne (Ne.symm hi)]

theorem prepare_review_slot {s : MultiState} {idx tid : Nat} {g : Goal}
    (hGet : s.members[idx]? = some (initSlot tid g))
    (hClaim1 : 1 ≤ s.bounds.maxClaimGen) (hRev2 : 2 ≤ s.bounds.maxDeliveryRev) :
    Path MultiTakeoverStep s { s with members := setSlot s.members idx (reviewSlot tid g) } := by
  have hLt := (List.getElem?_eq_some_iff.mp hGet).1
  have hM1 := card_move_step initCard 1 (by unfold CardLifecycle.Table initCard; decide)
  have hE1 : CardLifecycle.excludedAfter initCard 1 true = false := by decide
  let m1 : MemberSlot := { initSlot tid g with card := ⟨1, true, 0, false⟩ }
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
    have h := MultiTakeoverStep.claimMember false hGet1 rfl hM2 hCl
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
  have hMemPub : memberAccepts "publication"
      [(1 : Nat) != 0, (1 : Nat) == 2, (2 : Nat) == (m2.cardRev + 1),
       (1 : Nat) == m2.claim.gen, (1 : Nat) == m2.claim.gen] = true := by
    dsimp [m2, m1, initSlot]; decide
  have hS3 : MultiTakeoverStep s2 { s with members := setSlot s.members idx (reviewSlot tid g) } := by
    have h := MultiTakeoverStep.submitMember 1 1 hGet2 rfl rfl hWr hSt hM3 hPub hMemPub (reviewGit tid) (reviewGit_valid tid)
    simpa [s2, m2, m1, reviewSlot, initSlot, initDispatch, hE3, setSlot_twice] using h
  exact .cons hS1 (.cons hS2 (.cons hS3 (.nil _)))

private theorem prepare_init_slot {s : MultiState} {idx tid : Nat} {g : Goal}
    (hGet : s.members[idx]? = some (initSlot tid g))
    (hClaim1 : 1 ≤ s.bounds.maxClaimGen) (hRev2 : 2 ≤ s.bounds.maxDeliveryRev) :
    Path MultiTakeoverStep s { s with members := setSlot s.members idx (readySlot tid g) } := by
  cases g with
  | cancel =>
    have hMove := card_move_step initCard 5 (by unfold CardLifecycle.Table initCard; decide)
    have hExc : CardLifecycle.excludedAfter initCard 5 true = true := by decide
    have hGuard := cancelEvidenceGuard_of_cancelled (m := initSlot tid .cancel) (by simp [initSlot])
    have hRet : memberAccepts "retainWithdrawal"
        [(initSlot tid .cancel).inGroup, (⟨5, true, initCard.dec, CardLifecycle.excludedAfter initCard 5 true⟩ : CardLifecycle.Card).col == 5] = true := by
      rw [memberAccepts_retainWithdrawal_iff]; exact ⟨rfl, rfl⟩
    have hStep := MultiTakeoverStep.archiveCancelMember cancelledRecord hGet rfl
      (by dsimp [initSlot]; decide) hGuard hRet hMove (.inl ⟨rfl, rfl⟩)
    simpa [readySlot, initSlot, initCard, initClaim, initDelivery, initDispatch, hExc] using
      Path.cons hStep (.nil _)
  | deliver => exact prepare_review_slot hGet hClaim1 hRev2

def readyPrefix (gs : List Goal) (startID k : Nat) : List MemberSlot :=
  ((gs.zipIdx startID).zipIdx 0).map fun ⟨⟨g, tid⟩, i⟩ =>
    if i < k then readySlot tid g else initSlot tid g

private theorem readyPrefix_zero (gs : List Goal) (startID : Nat) :
    readyPrefix gs startID 0 = initSlots gs startID := by
  unfold readyPrefix initSlots
  have hAux : ∀ (xs : List (Goal × Nat)) (n : Nat),
      (xs.zipIdx n).map (fun ⟨⟨g, tid⟩, i⟩ => if i < 0 then readySlot tid g else initSlot tid g) =
        xs.map (fun ⟨g, tid⟩ => initSlot tid g) := by
    intro xs; induction xs with
    | nil => intro _; rfl
    | cons p rest ih =>
      intro n; rw [List.zipIdx_cons, List.map_cons, List.map_cons]
      simp only [Nat.not_lt_zero, ↓reduceIte]; exact congrArg _ (ih (n + 1))
  exact hAux (gs.zipIdx startID) 0

theorem readyPrefix_full (gs : List Goal) (startID : Nat) :
    readyPrefix gs startID gs.length = (gs.zipIdx startID).map (fun ⟨g, tid⟩ => readySlot tid g) := by
  unfold readyPrefix
  have hAux : ∀ (xs : List (Goal × Nat)) (n k : Nat), n + xs.length ≤ k →
      (xs.zipIdx n).map (fun ⟨⟨g, tid⟩, i⟩ => if i < k then readySlot tid g else initSlot tid g) =
        xs.map (fun ⟨g, tid⟩ => readySlot tid g) := by
    intro xs; induction xs with
    | nil => intro _ _ _; rfl
    | cons p rest ih =>
      intro n k hLe; have hLt : n < k := by simp at hLe; omega
      simp [List.zipIdx_cons, hLt, ih (n + 1) k (by simp at hLe; omega)]
  exact hAux (gs.zipIdx startID) 0 gs.length (by simp)

private theorem readyPrefix_length (gs : List Goal) (startID k : Nat) :
    (readyPrefix gs startID k).length = gs.length := by simp [readyPrefix]

private theorem readyPrefix_getElem? (gs : List Goal) (startID k i : Nat) (hLt : i < gs.length) :
    (readyPrefix gs startID k)[i]? =
      some (if i < k then readySlot (startID + i) gs[i] else initSlot (startID + i) gs[i]) := by
  have hLen : i < (readyPrefix gs startID k).length := by simpa [readyPrefix_length] using hLt
  rw [List.getElem?_eq_getElem hLen]; simp [readyPrefix, List.getElem_zipIdx]

private theorem setSlot_readyPrefix (gs : List Goal) (startID k : Nat) (hLt : k < gs.length) :
    setSlot (readyPrefix gs startID k) k (readySlot (startID + k) gs[k]) =
      readyPrefix gs startID (k + 1) := by
  unfold setSlot; apply List.ext_getElem (by simp [readyPrefix_length])
  intro i h1 h2; have hi : i < gs.length := by simpa [readyPrefix_length] using h2
  by_cases hik : i = k
  · subst hik; rw [List.getElem_set_self]
    have hEq := readyPrefix_getElem? gs startID (i + 1) i hi
    rw [List.getElem?_eq_getElem h2] at hEq
    exact (show readySlot (startID + i) gs[i] =
      if i < i + 1 then readySlot (startID + i) gs[i] else initSlot (startID + i) gs[i] by simp).trans
      (Option.some.inj hEq).symm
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
        initialState bounds gs startID := by simp [readyPrefix_zero, initialState]
    rw [hEq]; exact .nil _
  | succ k ih =>
    have hLt : k < gs.length := hLe
    have pPrev := ih (Nat.le_of_succ_le hLe)
    let sK : MultiState := { initialState bounds gs startID with members := readyPrefix gs startID k }
    have hGetK : sK.members[k]? = some (initSlot (startID + k) gs[k]) := by
      dsimp [sK]; rw [readyPrefix_getElem? gs startID k k hLt]; simp
    exact pPrev.append (by simpa [sK, setSlot_readyPrefix gs startID k hLt] using prepare_init_slot hGetK hClaim1 hRev2)

/-! ## Compact reusable step helpers for coordinator, member, and target takeovers -/

theorem coord_claim_step {s : MultiState}
    (hBnd : s.coord.gen ≤ s.bounds.maxCoordGen) (hNotV : ¬ServerGroupLease.Valid s.coord)
    (hRoom : s.coord.gen + 1 ≤ s.bounds.maxCoordGen) :
    MultiTakeoverStep s { s with coord := ⟨1, s.coord.gen + 1, true⟩ } := by
  have hCl : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
      ⟨"claim", [boolV false, natV 0, natV 0, boolV false, boolV false, natV s.coord.gen,
        boolV true, boolV true]⟩ = some (ServerGroupLease.enc ⟨1, s.coord.gen + 1, true⟩) := by
    rw [ServerGroupLease.step_claim]; simp [MultiBounds.coordParams, hBnd, hNotV, hRoom]
  exact .claimCoord s.coord.gen true true hCl

private theorem coord_expire_step {s : MultiState} (hLive : s.coord.live = true) :
    MultiTakeoverStep s { s with coord := ⟨s.coord.st, s.coord.gen, false⟩ } := by
  have hExp : step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
      ⟨"expire", []⟩ = some (ServerGroupLease.enc ⟨s.coord.st, s.coord.gen, false⟩) := by
    rw [ServerGroupLease.step_expire]; simp [hLive]
  exact .expireCoord hExp

theorem coord_stand_eq {s : MultiState} (hSt : s.coord.st = 1)
    (hBnd : s.coord.gen ≤ s.bounds.maxCoordGen) :
    step ServerGroupLease.M s.bounds.coordParams (ServerGroupLease.enc s.coord)
      ⟨"standing", [natV s.coord.gen]⟩ = some (ServerGroupLease.enc s.coord) := by
  rw [ServerGroupLease.step_standing]
  simp [MultiBounds.coordParams, ServerGroupLease.Standing, hSt, hBnd]

theorem target_reserve_direct_step {s : MultiState} (contained : Bool)
    (hRev : s.review = .reviewed) (hFit : fits (goals s)) (hLive : 0 < (goals s).count .deliver)
    (hReady : ∀ m ∈ s.members, MemberReadyForIntegration s.bounds m)
    (hCont : contained = remoteRosterClean s.remote s.members)
    (hCoordSt : s.coord.st = 1) (hCoordBnd : s.coord.gen ≤ s.bounds.maxCoordGen)
    (hNotV : ¬ServerIntegration.Valid s.target)
    (hGenRoom : s.target.gen + 1 ≤ s.bounds.maxTargetGen)
    (hRevRoom : s.target.rev + 1 ≤ s.bounds.maxTargetRev) :
    MultiTakeoverStep s { s with
      target := ⟨1, s.target.gen + 1, s.target.rev + 1, true, 1, 3, contained, s.coord.gen, false⟩
      reservedRef := s.remote.ref
      reservedMembers := rosterMemberMap s.members } := by
  have hCG : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc s.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  have hCT : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"claim", [natV s.target.gen, natV s.target.rev, boolV true, boolV true, boolV false,
        boolV true, boolV true, natV s.coord.gen, enumV 3, boolV contained]⟩ =
      some (ServerIntegration.enc ⟨1, s.target.gen + 1, s.target.rev + 1, true, 1, 3, contained, s.coord.gen, false⟩) := by
    rw [ServerIntegration.step_claim]
    simp [MultiBounds.targetParams, hCoordBnd, hNotV, hGenRoom, hRevRoom,
      Nat.le_of_succ_le hGenRoom, Nat.le_of_succ_le hRevRoom]
  exact .reserveDirect s.target.gen s.target.rev s.coord.gen true true contained
    hRev hFit hLive hReady hCont (coord_stand_eq hCoordSt hCoordBnd) hCG hCT

theorem target_push_step {s : MultiState}
    (hCoordSt : s.coord.st = 1) (hCoordBnd : s.coord.gen ≤ s.bounds.maxCoordGen)
    (hAu : s.target.au = s.coord.gen) (hSt : s.target.st = 1) (hPh : s.target.ph = 1)
    (hCt : s.target.ct = false) (hRevPos : s.target.rev ≠ 0)
    (hGenBnd : s.target.gen ≤ s.bounds.maxTargetGen)
    (hRevRoom : s.target.rev + 1 ≤ s.bounds.maxTargetRev) :
    MultiTakeoverStep s { s with
      target := { s.target with ph := 2, rev := s.target.rev + 1, ob := true }
      inFlightPushes := s.inFlightPushes ++ [⟨s.target.gen, s.target.au, s.reservedRef, s.reservedRef + 1, rosterPairs s.members, false⟩] } := by
  have hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"guard", [boolV true, natV s.target.gen, natV s.target.gen, boolV true, boolV true,
        natV s.target.au, boolV true, boolV true, boolV true, boolV true]⟩ =
      some (ServerIntegration.enc s.target) := by
    rw [ServerIntegration.step_guard]
    simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
      hGenBnd, hAu, hCoordBnd, hSt]
  have hPush : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"pushing", [boolV true, natV s.target.gen, natV s.target.gen, boolV true, boolV true,
        natV s.target.au, boolV true, boolV true, natV s.target.rev, boolV true, boolV true, boolV true]⟩ =
      some (ServerIntegration.enc { s.target with ph := 2, rev := s.target.rev + 1, ob := true }) := by
    rw [ServerIntegration.step_pushing]
    simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
      hGenBnd, hAu, hCoordBnd, hSt, hPh, hCt, hRevPos, hRevRoom, Nat.le_of_succ_le hRevRoom]
  exact .recordPushIntent s.target.gen s.target.gen s.target.au s.target.rev true
    (hAu ▸ coord_stand_eq hCoordSt hCoordBnd) hGuard hPush

private theorem target_expire_step {s : MultiState} (hLive : s.target.live = true) :
    MultiTakeoverStep s { s with target := { s.target with live := false } } := by
  have hE : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"expire", []⟩ = some (ServerIntegration.enc { s.target with live := false }) := by
    rw [ServerIntegration.step_expire]; simp [hLive]
  exact .expireTarget hE

theorem target_confirm_step {s : MultiState}
    (hClean : remoteRosterClean s.remote s.members = true)
    (hRemRes : ∀ p ∈ s.remote.lastRoster, s.reservedMembers p.1 = some p.2)
    (hOwn : s.target.ct = true ∨ s.remote.landedExecGen = some s.target.gen)
    (hCoordSt : s.coord.st = 1) (hCoordBnd : s.coord.gen ≤ s.bounds.maxCoordGen)
    (hAu : s.target.au = s.coord.gen) (hSt : s.target.st = 1)
    (hPh : (s.target.ph = 1 ∧ s.target.ct = true) ∨ s.target.ph = 2)
    (hRevPos : s.target.rev ≠ 0)
    (hGenBnd : s.target.gen ≤ s.bounds.maxTargetGen)
    (hRevRoom : s.target.rev + 1 ≤ s.bounds.maxTargetRev) :
    let it' := { s.target with st := 3, ph := 3, live := false, rev := s.target.rev + 1, ob := true }
    let conf := confirmMemberMap s.reservedMembers s.members
    MultiTakeoverStep s { s with
      target := it'
      committedExecs := fun k => if k == it'.gen then some ⟨it', conf⟩ else s.committedExecs k
      members := attachReceipts it'.gen conf s.members } := by
  have hGuard : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"guard", [boolV true, natV s.target.gen, natV s.target.gen, boolV true, boolV true,
        natV s.target.au, boolV true, boolV true, boolV true, boolV true]⟩ =
      some (ServerIntegration.enc s.target) := by
    rw [ServerIntegration.step_guard]
    simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
      hGenBnd, hAu, hCoordBnd, hSt]
  have hConf : step ServerIntegration.M s.bounds.targetParams (ServerIntegration.enc s.target)
      ⟨"confirm", [boolV true, natV s.target.gen, natV s.target.gen, boolV true, boolV true,
        natV s.target.au, boolV true, boolV true, natV s.target.rev, boolV true, boolV true,
        boolV true, boolV true]⟩ =
      some (ServerIntegration.enc { s.target with st := 3, ph := 3, live := false, rev := s.target.rev + 1, ob := true }) := by
    rw [ServerIntegration.step_confirm]
    simp [MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor,
      hGenBnd, hAu, hCoordBnd, hSt, hPh, hRevPos, hRevRoom, Nat.le_of_succ_le hRevRoom]
  exact .confirmTarget s.target.gen s.target.gen s.target.au s.target.rev true
    hClean hRemRes hOwn (hAu ▸ coord_stand_eq hCoordSt hCoordBnd) hGuard hConf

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
    simpa [sExp, sTk, mTk, setSlot_twice] using MultiTakeoverStep.takeoverMember m.claim.gen 0 0 false hGetExp hTk
  have hGetTk : sTk.members[idx]? = some mTk := by simp [sTk, setSlot, List.getElem?_set_self hLt]
  have hWr : step ServerClaim.M sTk.bounds.claimParams (ServerClaim.enc mTk.claim)
      ⟨"write", [natV (m.claim.gen + 1), natV (m.claim.gen + 1), boolV false]⟩ =
      some (ServerClaim.enc mTk.claim) := by
    rw [ServerClaim.step_write]; simp [MultiBounds.claimParams, sTk, mTk, ServerClaim.Holder, hGenRoom]
  have hSt : step ServerClaim.M sTk.bounds.claimParams (ServerClaim.enc mTk.claim)
      ⟨"standing", [natV (m.claim.gen + 1)]⟩ = some (ServerClaim.enc mTk.claim) := by
    rw [ServerClaim.step_standing]; simp [MultiBounds.claimParams, sTk, mTk, ServerClaim.Standing, hGenRoom]
  have hPub : step ServerDelivery.M sTk.bounds.deliveryParams (ServerDelivery.enc mTk.delivery)
      ⟨"publish", [boolV true, boolV true, boolV false, natV (m.claim.gen + 1), natV (m.claim.gen + 1),
        natV (m.cardRev + 1), natV (m.cardRev + 1)]⟩ =
      some (ServerDelivery.enc ⟨1, m.claim.gen + 1, m.cardRev + 1, 1, true⟩) := by
    rw [ServerDelivery.step_publish]; simp [MultiBounds.deliveryParams, sTk, mTk, hGenRoom, hRevRoom]
  have hMemPub : memberAccepts "publication"
      [(1 : Nat) != 0, (1 : Nat) == 2, (m.cardRev + 1) == (mTk.cardRev + 1),
       (m.claim.gen + 1) == mTk.claim.gen, (m.claim.gen + 1) == mTk.claim.gen] = true := by
    rw [memberAccepts_publication_iff]; simp [mTk, mExp]
  have hS3 : MultiTakeoverStep sTk { s with members := setSlot s.members idx m1 } := by
    simpa [sTk, mTk, mExp, m1, setSlot_twice] using
      MultiTakeoverStep.republishMember (m.claim.gen + 1) (m.claim.gen + 1)
        hGetTk hDel hCol hUnbnd hWr hSt hPub hMemPub
  exact .cons hS1 (.cons hS2 (.cons hS3 (.nil _)))

private theorem path_remote_reviewed_monotone {s t : MultiState}
    (p : Path MultiTakeoverStep s t) : s.remote.reviewed = true → t.remote.reviewed = true := by
  induction p with
  | nil _ => exact id
  | cons h _ ih =>
    intro hR; apply ih
    cases h with
    | applyCurrentPush _ _ _ _ | applyRacedPush _ _ _ => unfold applyRemoteCAS; split <;> simp [hR]
    | _ => exact hR

private theorem path_committed_implies_reviewed {s t : MultiState}
    (p : Path MultiTakeoverStep s t) :
    (∀ g, s.committedExecs g = none) →
    (∃ g ce, t.committedExecs g = some ce) →
    t.remote.reviewed = true := by
  induction p with
  | nil _ => intro hNone ⟨g, ce, hSome⟩; rw [hNone g] at hSome; cases hSome
  | cons h rest ih =>
    intro hNone hEx
    cases h with
    | confirmTarget _ _ _ _ _ hClean _ _ _ _ _ =>
      exact path_remote_reviewed_monotone rest (remoteRosterClean_extract hClean).1
    | _ => exact ih hNone hEx

/-! ## Positive Witness 1: 4-member multi-takeover + 2 consecutive lapsed target takeovers
+ mid-push member withdrawal + 3-way concurrent Git CAS race -/

def goals4 : List Goal := [.deliver, .deliver, .cancel, .deliver]

def w4M0 : MemberSlot := { reviewSlot 1 .deliver with
  claim := ⟨true, 2, 2, true⟩, delivery := ⟨1, 2, 3, 1, true⟩, cardRev := 3, cycleBound := true }
def w4M1 : MemberSlot := { reviewSlot 2 .deliver with
  claim := ⟨true, 2, 2, true⟩, delivery := ⟨1, 2, 3, 1, true⟩, cardRev := 3, cycleBound := true }
def w4M2w : MemberSlot := { reviewSlot 3 .cancel with
  card := ⟨5, true, 0, true⟩, claim := ⟨false, 4, 1, true⟩,
  archivedRecord := some cancelledRecord, receiptGen := none, receiptMemberGen := none }
def w4MembersPre : List MemberSlot := [w4M0, w4M1, reviewSlot 3 .cancel, reviewSlot 4 .deliver]
def w4MembersPost : List MemberSlot := [w4M0, w4M1, w4M2w, reviewSlot 4 .deliver]
def w4RosterPre : List (Nat × Nat) := [(1, 2), (2, 2), (3, 1), (4, 1)]
def w4RosterPost : List (Nat × Nat) := [(1, 2), (2, 2), (4, 1)]

theorem standingReviewSlot_w4M0 : standingReviewSlot w4M0 = true := by
  unfold standingReviewSlot w4M0 reviewSlot; decide

theorem standingReviewSlot_w4M1 : standingReviewSlot w4M1 = true := by
  unfold standingReviewSlot w4M1 reviewSlot; decide

theorem rosterPairs_w4Pre : rosterPairs w4MembersPre = w4RosterPre := by
  unfold rosterPairs w4MembersPre w4RosterPre
  simp only [List.filterMap_cons, List.filterMap_nil, standingReviewSlot_w4M0, standingReviewSlot_w4M1,
    standingReviewSlot_reviewSlot 3 .cancel, standingReviewSlot_reviewSlot 4 .deliver, ↓reduceIte]; rfl

theorem rosterPairs_w4Post : rosterPairs w4MembersPost = w4RosterPost := by
  unfold rosterPairs w4MembersPost w4RosterPost
  simp only [List.filterMap_cons, List.filterMap_nil, standingReviewSlot_w4M0, standingReviewSlot_w4M1,
    standingReviewSlot_false_of_col5 (m := w4M2w) rfl, standingReviewSlot_reviewSlot 4 .deliver, ↓reduceIte, Bool.false_eq_true]; rfl

private theorem w4_ready_deliver {m : MemberSlot}
    (hm : m = w4M0 ∨ m = w4M1 ∨ m = reviewSlot 4 .deliver) :
    MemberReadyForIntegration witnessBounds m := by
  rcases hm with rfl | rfl | rfl
  · refine .inr ⟨rfl, rfl, rfl, rfl, ?_, ?_, by decide⟩
    · rw [ServerClaim.step_standing]; simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, w4M0]
    · rw [ServerDelivery.step_guard]; simp [witnessBounds, MultiBounds.deliveryParams, w4M0]
  · refine .inr ⟨rfl, rfl, rfl, rfl, ?_, ?_, by decide⟩
    · rw [ServerClaim.step_standing]; simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, w4M1]
    · rw [ServerDelivery.step_guard]; simp [witnessBounds, MultiBounds.deliveryParams, w4M1]
  · refine .inr ⟨rfl, rfl, rfl, rfl, ?_, ?_, by decide⟩
    · rw [ServerClaim.step_standing]; simp [witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, reviewSlot]
    · rw [ServerDelivery.step_guard]; simp [witnessBounds, MultiBounds.deliveryParams, reviewSlot]

private theorem w4_ready_post : ∀ m ∈ w4MembersPost, MemberReadyForIntegration witnessBounds m := by
  intro m hm
  simp only [w4MembersPost, List.mem_cons, List.not_mem_nil, or_false] at hm
  rcases hm with rfl | rfl | rfl | rfl
  · exact w4_ready_deliver (.inl rfl)
  · exact w4_ready_deliver (.inr (.inl rfl))
  · exact .inl ⟨rfl, rfl, rfl, rfl, rfl⟩
  · exact w4_ready_deliver (.inr (.inr rfl))

def w4_s6a : MultiState := { initialState witnessBounds goals4 1 with
  members := w4MembersPre, review := .reviewed, coord := ⟨1, 3, true⟩,
  target := ⟨1, 1, 1, true, 1, 3, false, 3, false⟩, reservedRef := 0, reservedMembers := rosterMemberMap w4MembersPre }
def w4_s6w : MultiState := { w4_s6a with
  members := w4MembersPost, target := ⟨1, 1, 2, true, 2, 3, false, 3, true⟩,
  inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, false⟩] }
def w4_s6c : MultiState := { w4_s6w with target := ⟨1, 1, 2, false, 2, 3, false, 3, true⟩ }
def w4_s7a : MultiState := { w4_s6c with
  target := ⟨1, 2, 3, true, 1, 3, false, 3, false⟩, reservedRef := 0, reservedMembers := rosterMemberMap w4MembersPost }
def w4_s7e : MultiState := { w4_s7a with
  target := ⟨1, 2, 4, false, 2, 3, false, 3, true⟩,
  inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, false⟩, ⟨2, 3, 0, 1, w4RosterPost, false⟩] }
def w4_s8a : MultiState := { w4_s7e with
  target := ⟨1, 3, 5, true, 1, 3, false, 3, false⟩, reservedRef := 0, reservedMembers := rosterMemberMap w4MembersPost }
def w4_s8b : MultiState := { w4_s8a with
  target := ⟨1, 3, 6, true, 2, 3, false, 3, true⟩,
  inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, false⟩, ⟨2, 3, 0, 1, w4RosterPost, false⟩, ⟨3, 3, 0, 1, w4RosterPost, false⟩] }
def w4_s8c_clean : MultiState := { w4_s8b with
  inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, false⟩, ⟨2, 3, 0, 1, w4RosterPost, false⟩, ⟨3, 3, 0, 1, w4RosterPost, true⟩],
  remote := ⟨1, true, 1, some 3, w4RosterPost, w4RosterPost⟩ }

theorem w4_s6a_reachable :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6a ∧
    w4_s6a.reservedMembers 3 = some 1 := by
  let s0 := initialState witnessBounds goals4 1
  have pPrep0 := prepare_review_slot (s := s0) (idx := 0) (tid := 1) (g := .deliver) rfl (by decide) (by decide)
  let s0a : MultiState := { s0 with members := [reviewSlot 1 .deliver, initSlot 2 .deliver, initSlot 3 .cancel, initSlot 4 .deliver] }
  have pPrep1 := prepare_review_slot (s := s0a) (idx := 1) (tid := 2) (g := .deliver) rfl (by decide) (by decide)
  let s0b : MultiState := { s0 with members := [reviewSlot 1 .deliver, reviewSlot 2 .deliver, initSlot 3 .cancel, initSlot 4 .deliver] }
  have pPrep2 := prepare_review_slot (s := s0b) (idx := 2) (tid := 3) (g := .cancel) rfl (by decide) (by decide)
  let s0c : MultiState := { s0 with members := [reviewSlot 1 .deliver, reviewSlot 2 .deliver, reviewSlot 3 .cancel, initSlot 4 .deliver] }
  have pPrep3 := prepare_review_slot (s := s0c) (idx := 3) (tid := 4) (g := .deliver) rfl (by decide) (by decide)
  let s1 : MultiState := { s0 with members := [reviewSlot 1 .deliver, reviewSlot 2 .deliver, reviewSlot 3 .cancel, reviewSlot 4 .deliver] }
  have pTk0 := member_takeover_republish_step (s := s1) (idx := 0) (m := reviewSlot 1 .deliver) rfl rfl rfl rfl rfl rfl (by decide) (by decide) (by decide)
  let s2 : MultiState := { s1 with members := [w4M0, reviewSlot 2 .deliver, reviewSlot 3 .cancel, reviewSlot 4 .deliver] }
  have pTk1 := member_takeover_republish_step (s := s2) (idx := 1) (m := reviewSlot 2 .deliver) rfl rfl rfl rfl rfl rfl (by decide) (by decide) (by decide)
  let s3 : MultiState := { s1 with members := w4MembersPre }
  have hReady3 : ∀ m ∈ s3.members, MemberReadyForIntegration s3.bounds m := by
    intro m hm
    simp only [s3, w4MembersPre, List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl
    · exact w4_ready_deliver (.inl rfl)
    · exact w4_ready_deliver (.inr (.inl rfl))
    · refine .inr ⟨standingReviewSlot_reviewSlot 3 .cancel, ?_, ?_⟩
      · rw [ServerClaim.step_standing]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, reviewSlot]
      · rw [ServerDelivery.step_guard]; simp [s3, s1, s0, initialState, witnessBounds, MultiBounds.deliveryParams, reviewSlot]
    · exact w4_ready_deliver (.inr (.inr rfl))
  let s4 : MultiState := { s3 with review := .reviewed }
  have hS4 : MultiTakeoverStep s3 s4 := .sealReview rfl (by decide) hReady3
  let s5a : MultiState := { s4 with coord := ⟨1, 1, true⟩ }
  have h5a : MultiTakeoverStep s4 s5a := coord_claim_step (by decide) (by simp [s4, s3, s1, s0, initialState, ServerGroupLease.Valid]) (by decide)
  let s5b : MultiState := { s5a with coord := ⟨1, 1, false⟩ }
  have h5b : MultiTakeoverStep s5a s5b := coord_expire_step rfl
  let s5c : MultiState := { s5b with coord := ⟨1, 2, true⟩ }
  have h5c : MultiTakeoverStep s5b s5c := coord_claim_step (by decide) (by simp [s5b, ServerGroupLease.Valid]) (by decide)
  let s5d : MultiState := { s5c with coord := ⟨1, 2, false⟩ }
  have h5d : MultiTakeoverStep s5c s5d := coord_expire_step rfl
  let s5 : MultiState := { s5d with coord := ⟨1, 3, true⟩ }
  have h5e : MultiTakeoverStep s5d s5 := coord_claim_step (by decide) (by simp [s5d, ServerGroupLease.Valid]) (by decide)
  have h6a : MultiTakeoverStep s5 w4_s6a :=
    target_reserve_direct_step false rfl (by unfold fits; decide) (by decide) hReady3
      (by simp [s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, remoteRosterClean]) rfl (by decide)
      (by simp [s5, s5d, s5c, s5b, s5a, s4, s3, s1, s0, initialState, ServerIntegration.Valid]) (by decide) (by decide)
  have hRes3 : rosterMemberMap w4MembersPre 3 = some 1 := by
    unfold rosterMemberMap
    have hFind : w4MembersPre.find? (fun m => m.taskID == 3) = some (reviewSlot 3 .cancel) := by
      simp [w4MembersPre, w4M0, w4M1, reviewSlot]
    rw [hFind]; dsimp only; rw [standingReviewSlot_reviewSlot 3 .cancel]; rfl
  exact ⟨pPrep0.append (pPrep1.append (pPrep2.append (pPrep3.append (pTk0.append (pTk1.append
    (.cons hS4 (.cons h5a (.cons h5b (.cons h5c (.cons h5d (.cons h5e (.cons h6a (.nil _))))))))))))), hRes3⟩

theorem w4_s6w_reachable :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6w ∧
    w4_s6w.reservedMembers 3 = some 1 := by
  let s6b : MultiState := { w4_s6a with target := ⟨1, 1, 2, true, 2, 3, false, 3, true⟩, inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, false⟩] }
  have h6b : MultiTakeoverStep w4_s6a s6b := by
    simpa [s6b, w4_s6a, initialState, rosterPairs_w4Pre] using
      target_push_step (s := w4_s6a) rfl (by decide) rfl rfl rfl rfl (by decide) (by decide) (by decide)
  have hMvW : step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc (reviewSlot 3 .cancel).card)
      ⟨"move", [enumV 5, boolV true]⟩ = some (CardLifecycle.enc ⟨5, true, 0, true⟩) := by
    have h := card_move_step (reviewSlot 3 .cancel).card 5 (by unfold CardLifecycle.Table reviewSlot; decide)
    have hExcW : CardLifecycle.excludedAfter ⟨3, true, 0, false⟩ 5 true = true := by decide
    simpa [reviewSlot, hExcW] using h
  have hLvW : step ServerClaim.M s6b.bounds.claimParams (ServerClaim.enc (reviewSlot 3 .cancel).claim)
      ⟨"leave", [natV 1, natV 1, boolV true]⟩ = some (ServerClaim.enc ⟨false, 4, 1, true⟩) := by
    rw [ServerClaim.step_leave]
    simp [s6b, w4_s6a, initialState, witnessBounds, MultiBounds.claimParams, reviewSlot, ServerClaim.Holder]
  have h6w : MultiTakeoverStep s6b w4_s6w :=
    MultiTakeoverStep.withdrawAfterReserve (s := s6b) (idx := 2) (m := reviewSlot 3 .cancel)
      cancelledRecord rfl rfl rfl ⟨rfl, .inr rfl⟩ w4_s6a_reachable.2
      (cancelEvidenceGuard_of_cancelled (by decide))
      (by rw [memberAccepts_retainWithdrawal_iff]; exact ⟨rfl, rfl⟩) hMvW hLvW
  exact ⟨w4_s6a_reachable.1.append (.cons h6b (.cons h6w (.nil _))), w4_s6a_reachable.2⟩

private theorem w4_phase1 :
    Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s6c ∧
    w4_s6c.reservedMembers 3 = some 1 :=
  ⟨w4_s6w_reachable.1.append (.cons (target_expire_step rfl) (.nil _)), w4_s6w_reachable.2⟩

theorem w4_phase2 :
    Path MultiTakeoverStep w4_s6c w4_s7a ∧
    Path MultiTakeoverStep w4_s7a w4_s7e ∧
    Path MultiTakeoverStep w4_s7e w4_s8a := by
  have h7a : MultiTakeoverStep w4_s6c w4_s7a :=
    target_reserve_direct_step false rfl (by unfold fits; decide) (by decide) w4_ready_post
      (by simp [w4_s6c, w4_s6w, w4_s6a, initialState, remoteRosterClean])
      rfl (by decide) (by simp [w4_s6c, w4_s6w, ServerIntegration.Valid]) (by decide) (by decide)
  let s7b : MultiState := { w4_s7a with
    target := ⟨1, 2, 4, true, 2, 3, false, 3, true⟩,
    inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, false⟩, ⟨2, 3, 0, 1, w4RosterPost, false⟩] }
  have h7b : MultiTakeoverStep w4_s7a s7b := by
    simpa [s7b, w4_s7a, w4_s6c, w4_s6w, rosterPairs_w4Post] using
      target_push_step (s := w4_s7a) rfl (by decide) rfl rfl rfl rfl (by decide) (by decide) (by decide)
  have h7e : MultiTakeoverStep s7b w4_s7e := target_expire_step rfl
  have h8a : MultiTakeoverStep w4_s7e w4_s8a :=
    target_reserve_direct_step false rfl (by unfold fits; decide) (by decide) w4_ready_post
      (by simp [w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, remoteRosterClean])
      rfl (by decide) (by simp [w4_s7e, ServerIntegration.Valid]) (by decide) (by decide)
  exact ⟨.cons h7a (.nil _), .cons h7b (.cons h7e (.nil _)), .cons h8a (.nil _)⟩

theorem w4_s8a_reachable : Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8a :=
  w4_phase1.1.append (w4_phase2.1.append (w4_phase2.2.1.append w4_phase2.2.2))

theorem w4_s8b_step : MultiTakeoverStep w4_s8a w4_s8b := by
  simpa [w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, rosterPairs_w4Post] using
    target_push_step (s := w4_s8a) rfl (by decide) rfl rfl rfl rfl (by decide) (by decide) (by decide)

theorem w4_s8b_reachable : Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8b :=
  w4_s8a_reachable.append (.cons w4_s8b_step (.nil _))

theorem w4_s8c_clean_step : MultiTakeoverStep w4_s8b w4_s8c_clean := by
  have hGuard : step ServerIntegration.M w4_s8b.bounds.targetParams (ServerIntegration.enc w4_s8b.target)
      ⟨"guard", [boolV true, natV 3, natV 3, boolV true, boolV true, natV 3, boolV true, boolV true, boolV true, boolV true]⟩ =
      some (ServerIntegration.enc w4_s8b.target) := by
    rw [ServerIntegration.step_guard]
    simp [w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds,
      MultiBounds.targetParams, ServerIntegration.Owner, ServerIntegration.Actor]
  have h := MultiTakeoverStep.applyCurrentPush (s := w4_s8b) (idx := 2) (att := ⟨3, 3, 0, 1, w4RosterPost, false⟩)
    rfl rfl (coord_stand_eq (s := w4_s8b) rfl (by decide)) hGuard
  simpa [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState,
    settleAttemptAt, applyRemoteCAS] using h

theorem w4_s8c_clean_reachable : Path MultiTakeoverStep (initialState witnessBounds goals4 1) w4_s8c_clean :=
  w4_s8b_reachable.append (.cons w4_s8c_clean_step (.nil _))

set_option maxHeartbeats 3000000 in
theorem w4_phase3 :
    ∃ s10 : MultiState,
      Path MultiTakeoverStep w4_s8a s10 ∧
      HasSuffixRoom s10 ∧
      (∀ m ∈ s10.members, SlotNormalized s10.bounds m) ∧
      remoteRosterClean s10.remote s10.members = true ∧
      s10.coord.gen = 3 ∧ s10.target.gen = 4 ∧
      (s10.committedExecs 3).isSome ∧ (s10.committedExecs 4).isSome ∧
      s10.remote = ⟨1, true, 1, some 3, w4RosterPost, w4RosterPost⟩ ∧
      Path (fun a b => MultiTakeoverStep a b ∧ ∀ m ∈ b.members, m.card.col ≠ 4) w4_s8a s10 ∧
      ∀ m ∈ s10.members, m.goal = .deliver → m.card.col ≠ 4 ∧
        ∃ ce, HasCurrentReceipt s10 m 4 ce ∧ ce.memberGens m.taskID = some m.claim.gen := by
  have hFence1 : step ServerIntegration.M w4_s8c_clean.bounds.targetParams (ServerIntegration.enc w4_s8c_clean.target)
      ⟨"guard", [boolV true, natV 1, natV 1, boolV true, boolV true, natV 3, boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [ServerIntegration.step_guard]
    simp [w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  let s8d : MultiState := { w4_s8c_clean with
    inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, true⟩, ⟨2, 3, 0, 1, w4RosterPost, false⟩, ⟨3, 3, 0, 1, w4RosterPost, true⟩] }
  have h8d : MultiTakeoverStep w4_s8c_clean s8d := by
    simpa [s8d, w4_s8c_clean, settleAttemptAt, applyRemoteCAS] using
      MultiTakeoverStep.applyRacedPush (s := w4_s8c_clean) (idx := 0) (att := ⟨1, 3, 0, 1, w4RosterPre, false⟩) rfl rfl hFence1
  have hFence2 : step ServerIntegration.M s8d.bounds.targetParams (ServerIntegration.enc s8d.target)
      ⟨"guard", [boolV true, natV 2, natV 2, boolV true, boolV true, natV 3, boolV true, boolV true, boolV true, boolV true]⟩ = none := by
    rw [ServerIntegration.step_guard]
    simp [s8d, w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4_s6a, initialState, witnessBounds, MultiBounds.targetParams, ServerIntegration.Owner]
  let s8e : MultiState := { s8d with
    inFlightPushes := [⟨1, 3, 0, 1, w4RosterPre, true⟩, ⟨2, 3, 0, 1, w4RosterPost, true⟩, ⟨3, 3, 0, 1, w4RosterPost, true⟩] }
  have h8e : MultiTakeoverStep s8d s8e := by
    simpa [s8e, s8d, w4_s8c_clean, settleAttemptAt, applyRemoteCAS] using
      MultiTakeoverStep.applyRacedPush (s := s8d) (idx := 1) (att := ⟨2, 3, 0, 1, w4RosterPost, false⟩) rfl rfl hFence2
  have hClean8e : remoteRosterClean s8e.remote s8e.members = true := by
    simp only [s8e, s8d, w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w,
      remoteRosterClean, rosterPairs_w4Post, Bool.and_eq_true, beq_self_eq_true, true_and]
    decide
  have hOrdPost : (w4MembersPost.map (·.taskID)).Pairwise (· < ·) := by
    simp [w4MembersPost, w4M0, w4M1, w4M2w, reviewSlot]
  have hRemRes8e : ∀ p ∈ s8e.remote.lastRoster, s8e.reservedMembers p.1 = some p.2 := by
    intro p hp
    have hp' : p ∈ rosterPairs w4MembersPost := by simpa [s8e, s8d, w4_s8c_clean, rosterPairs_w4Post] using hp
    exact rosterMemberMap_of_mem_rosterPairs hOrdPost hp'
  let it3c : ServerIntegration.It := ⟨3, 3, 7, false, 3, 3, false, 3, true⟩
  let conf3 := confirmMemberMap s8e.reservedMembers s8e.members
  let s9 : MultiState := { s8e with
    target := it3c
    committedExecs := fun k => if k == 3 then some ⟨it3c, conf3⟩ else s8e.committedExecs k
    members := attachReceipts 3 conf3 s8e.members }
  have h9 : MultiTakeoverStep s8e s9 :=
    target_confirm_step hClean8e hRemRes8e (.inr rfl) rfl (by decide) rfl rfl (.inr rfl) (by decide) (by decide) (by decide)
  have hReady9 : ∀ m ∈ s9.members, MemberReadyForIntegration s9.bounds m := by
    intro m hm
    simp only [s9, attachReceipts, List.mem_map] at hm
    obtain ⟨m0, hm0, rfl⟩ := hm
    have hR := w4_ready_post m0 hm0
    by_cases hc : (standingReviewSlot m0 && (conf3 m0.taskID == some m0.claim.gen)) = true
    · simp only [hc, ↓reduceIte]
      simp only [s8e, s8d, w4_s8c_clean, w4_s8b, w4_s8a, w4_s7e, w4_s7a, w4_s6c, w4_s6w, w4MembersPost,
        List.mem_cons, List.not_mem_nil, or_false] at hm0
      rcases hm0 with rfl | rfl | rfl | rfl
      · rcases hR with h4 | h3; exact .inl ⟨h4.1, h4.2.1, h4.2.2.1, by simp⟩; exact .inr h3
      · rcases hR with h4 | h3; exact .inl ⟨h4.1, h4.2.1, h4.2.2.1, by simp⟩; exact .inr h3
      · exact absurd (standingReviewSlot_false_of_col5 (m := w4M2w) rfl) (by simp at hc; rw [hc.1]; decide)
      · rcases hR with h4 | h3; exact .inl ⟨h4.1, h4.2.1, h4.2.2.1, by simp⟩; exact .inr h3
    · simp only [hc, Bool.false_eq_true, ↓reduceIte]; exact hR
  have hGoals9 : goals s9 = goals4 := by
    have hEq := attachReceipts_map_goal 3 conf3 s8e.members
    simpa [MultiTakeoverModel.goals, s9, hEq] using (by decide : goals s8e = goals4)
  have hClean9 : remoteRosterClean s9.remote s9.members = true := by
    unfold remoteRosterClean; simp only [s9, rosterPairs_attachReceipts, noWithdrawnInLanded_attachReceipts]
    exact hClean8e
  let s9r : MultiState := { s9 with
    target := ⟨1, 4, 8, true, 1, 3, true, 3, false⟩, reservedRef := 1, reservedMembers := rosterMemberMap s9.members }
  have h9r : MultiTakeoverStep s9 s9r :=
    target_reserve_direct_step true rfl (by rw [hGoals9]; unfold fits; decide) (by rw [hGoals9]; decide)
      hReady9 hClean9.symm rfl (by decide) (by simp [s9, it3c, ServerIntegration.Valid]) (by decide) (by decide)
  have hOrd9 : (s9.members.map (·.taskID)).Pairwise (· < ·) := by
    dsimp [s9]; rw [attachReceipts_map_taskID]; exact hOrdPost
  have hRemRes9r : ∀ p ∈ s9r.remote.lastRoster, s9r.reservedMembers p.1 = some p.2 := by
    intro p hp
    have hRos : s9r.remote.lastRoster = rosterPairs s9.members := (remoteRosterClean_extract hClean9).2.1
    rw [hRos] at hp; exact rosterMemberMap_of_mem_rosterPairs hOrd9 hp
  let it4c : ServerIntegration.It := ⟨3, 4, 9, false, 3, 3, true, 3, true⟩
  let conf4 := confirmMemberMap s9r.reservedMembers s9r.members
  let s10 : MultiState := { s9r with
    target := it4c
    committedExecs := fun k => if k == 4 then some ⟨it4c, conf4⟩ else s9r.committedExecs k
    members := attachReceipts 4 conf4 s9r.members }
  have h10 : MultiTakeoverStep s9r s10 :=
    target_confirm_step hClean9 hRemRes9r (.inl rfl) rfl (by decide) rfl rfl (.inl ⟨rfl, rfl⟩) (by decide) (by decide) (by decide)
  have hRoom10 : HasSuffixRoom s10 := by
    have hBase : ∀ m ∈ w4MembersPost,
        m.claim.gen + 1 ≤ witnessBounds.maxClaimGen ∧ m.cardRev + 2 ≤ witnessBounds.maxDeliveryRev ∧
        m.dispatch.round + 1 ≤ witnessBounds.maxRound ∧ m.dispatch.epoch + 1 ≤ witnessBounds.maxEpoch := by
      intro m hm; simp only [w4MembersPost, List.mem_cons, List.not_mem_nil, or_false] at hm
      rcases hm with rfl | rfl | rfl | rfl <;> simp [witnessBounds, w4M0, w4M1, w4M2w, reviewSlot, initDispatch]
    have hLift : ∀ (tg : Nat) (f : Nat → Option Nat) (ms : List MemberSlot),
        (∀ m ∈ ms, m.claim.gen + 1 ≤ witnessBounds.maxClaimGen ∧ m.cardRev + 2 ≤ witnessBounds.maxDeliveryRev ∧
          m.dispatch.round + 1 ≤ witnessBounds.maxRound ∧ m.dispatch.epoch + 1 ≤ witnessBounds.maxEpoch) →
        ∀ m ∈ attachReceipts tg f ms,
          m.claim.gen + 1 ≤ witnessBounds.maxClaimGen ∧ m.cardRev + 2 ≤ witnessBounds.maxDeliveryRev ∧
          m.dispatch.round + 1 ≤ witnessBounds.maxRound ∧ m.dispatch.epoch + 1 ≤ witnessBounds.maxEpoch := by
      intro tg f ms hMs m hm
      simp only [attachReceipts, List.mem_map] at hm; obtain ⟨m0, hm0, rfl⟩ := hm
      split
      · exact hMs m0 hm0
      · exact hMs m0 hm0
    exact ⟨by decide, by decide, by decide, hLift 4 conf4 _ (hLift 3 conf3 _ hBase)⟩
  have hNorm10 : ∀ m ∈ s10.members, SlotNormalized s10.bounds m := by
    have hBase : ∀ m ∈ w4MembersPost, SlotNormalized witnessBounds m := by
      intro m hm; simp only [w4MembersPost, List.mem_cons, List.not_mem_nil, or_false] at hm
      rcases hm with rfl | rfl | rfl | rfl
      · exact .inr ⟨rfl, rfl, rfl, rfl, rfl, by decide, rfl, rfl, rfl, by decide, rfl, rfl, by decide, by decide⟩
      · exact .inr ⟨rfl, rfl, rfl, rfl, rfl, by decide, rfl, rfl, rfl, by decide, rfl, rfl, by decide, by decide⟩
      · exact ⟨rfl, rfl, rfl, rfl, rfl⟩
      · exact .inr ⟨rfl, rfl, rfl, rfl, rfl, by decide, rfl, rfl, rfl, by decide, rfl, rfl, by decide, by decide⟩
    have hStep : ∀ (tg : Nat) (f : Nat → Option Nat) (ms : List MemberSlot),
        (∀ m ∈ ms, SlotNormalized witnessBounds m) → ∀ m ∈ attachReceipts tg f ms, SlotNormalized witnessBounds m := by
      intro tg f ms hMs m hm
      simp only [attachReceipts, List.mem_map] at hm; obtain ⟨m0, hm0, rfl⟩ := hm
      by_cases hc : (standingReviewSlot m0 && (f m0.taskID == some m0.claim.gen)) = true
      · simp only [hc, ↓reduceIte]
        have hN := hMs m0 hm0
        cases hG : m0.goal with
        | cancel =>
          simp only [SlotNormalized, hG] at hN
          have hStF := standingReviewSlot_false_of_col5 hN.1; simp [hStF] at hc
        | deliver =>
          simp only [SlotNormalized, hG] at hN ⊢
          rcases hN with ⟨h4, hH, hB, hR, hS, _⟩ | h3
          · exact .inl ⟨h4, hH, hB, hR, hS, rfl⟩
          · exact .inr h3
      · simp only [hc, Bool.false_eq_true, ↓reduceIte]; exact hMs m0 hm0
    exact hStep 4 conf4 _ (hStep 3 conf3 _ hBase)
  have hClean10 : remoteRosterClean s10.remote s10.members = true := by
    unfold remoteRosterClean; simp only [s10, rosterPairs_attachReceipts, noWithdrawnInLanded_attachReceipts]; exact hClean9
  refine ⟨s10, .cons w4_s8b_step (.cons w4_s8c_clean_step (.cons h8d (.cons h8e (.cons h9 (.cons h9r (.cons h10 (.nil _))))))),
    hRoom10, hNorm10, hClean10, rfl, rfl, ?_, ?_, rfl, ?_, ?_⟩
  · change (if (3 == 4) = true then some ⟨it4c, conf4⟩ else if (3 == 3) = true then some ⟨it3c, conf3⟩ else s8e.committedExecs 3).isSome = true
    rfl
  · change (if (4 == 4) = true then some ⟨it4c, conf4⟩ else s9r.committedExecs 4).isSome = true
    rfl

  · refine .cons ⟨w4_s8b_step, ?_⟩ (.cons ⟨w4_s8c_clean_step, ?_⟩ (.cons ⟨h8d, ?_⟩
      (.cons ⟨h8e, ?_⟩ (.cons ⟨h9, ?_⟩ (.cons ⟨h9r, ?_⟩ (.cons ⟨h10, ?_⟩ (.nil _)))))))
    all_goals decide +kernel
  · intro m hm hg
    change m ∈ [_, _, _, _] at hm
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl
    all_goals first | exact ⟨by decide, ⟨it4c,conf4⟩, ⟨rfl,rfl,rfl,rfl,rfl⟩,rfl⟩ | cases hg

/-- Concrete 4-member witness (`[deliver, deliver, cancel, deliver]`) exercising:
- ≥ 2 member holder takeovers (`gen 1 → 2` on slots 0 and 1);
- ≥ 2 consecutive coordinator lease takeovers (`coord.gen 1 → 2 → 3`);
- post-reservation mid-push withdrawal of slot 2 (`withdrawAfterReserve` while
  `s_t1_exp.reservedMembers 3 = some 1`);
- ≥ 2 genuine consecutive lapsed target lease takeovers on the SAME target
  (`s_t1_exp`: gen 1 lapsed → `s_t2`: gen 2 active → `s_t2_exp`: gen 2 lapsed → `s_t3`: gen 3 active);
- 3-way concurrent in-flight Git CAS push race where gen 3's guarded push wins
  CAS cleanly (`landedExecGen = some 3`, `(3, g') ∉ landedRoster`) and stale
  fenced gen 1 (carrying `(3, 1)`) and gen 2 pushes are rejected by Git CAS
  (`remote.ref = 1`, `remote.advances = 1`);
- immutable historical committed executions (`committedExecs 3` and `4`), zero receipt
  and zero `committedExecs` inclusion on the withdrawn member, and full terminal `multiOutcomes`. -/
theorem multi_takeover_four_member_witness :
    ∃ s_t1_exp s_t2 s_t2_exp s_t3 t : MultiState,
      Path MultiTakeoverStep (initialState witnessBounds goals4 1) s_t1_exp ∧
      Path MultiTakeoverStep s_t1_exp s_t2 ∧
      Path MultiTakeoverStep s_t2 s_t2_exp ∧
      Path MultiTakeoverStep s_t2_exp s_t3 ∧
      Path MultiTakeoverStep s_t3 t ∧
      (s_t1_exp.target.gen = 1 ∧ s_t1_exp.target.st = 1 ∧ s_t1_exp.target.live = false) ∧
      (s_t2.target.gen = 2 ∧ s_t2.target.st = 1 ∧ s_t2.target.live = true) ∧
      (s_t2_exp.target.gen = 2 ∧ s_t2_exp.target.st = 1 ∧ s_t2_exp.target.live = false) ∧
      (s_t3.target.gen = 3 ∧ s_t3.target.st = 1 ∧ s_t3.target.live = true) ∧
      s_t1_exp.reservedMembers 3 = some 1 ∧
      multiOutcomes t = some goals4 ∧
      3 ≤ t.coord.gen ∧
      4 ≤ t.target.gen ∧
      (t.committedExecs 3).isSome ∧
      (t.committedExecs 4).isSome ∧
      t.remote.ref = 1 ∧
      t.remote.advances = 1 ∧
      t.remote.landedExecGen = some 3 ∧
      (∀ g', (3, g') ∉ t.remote.landedRoster) ∧
      ∀ m ∈ t.members, m.goal = .cancel →
        m.receiptGen = none ∧ m.archivedRecord = some cancelledRecord ∧
        ∀ g ce, t.committedExecs g = some ce → ce.memberGens m.taskID = none := by
  obtain ⟨p1, hRes3⟩ := w4_phase1
  obtain ⟨p2a, p2b, p2c⟩ := w4_phase2
  obtain ⟨s10, p3, hRoom10, hNorm10, hClean10, hCg10, hTg10, hCom3_10, hCom4_10, hRem10, _, _⟩ := w4_phase3
  let pToS10 := p1.append (p2a.append (p2b.append (p2c.append p3)))
  have hNoCan10 : NoCancelLanded s10 := by
    intro p hp m hm hId hCan
    have hInv10 := path_preserves_inv pToS10 (initialState_inv witnessBounds goals4 1)
    have h5 : m.card.col = 5 := by have := hNorm10 m hm; simp [SlotNormalized, hCan] at this; exact this.1
    exact noWithdrawnInLanded_iff.mp (remoteRosterClean_extract hClean10).2.2 p hp m hm hId h5
  obtain ⟨t, pSuf, hOut, hHist, _, _, _, _, _, hSameRemT⟩ :=
    multi_takeover_reachable_progress witnessBounds goals4 1 pToS10 ⟨hRoom10, hNoCan10⟩
  have hInv0 := initialState_inv witnessBounds goals4 1
  have hInv6c := path_preserves_inv p1 hInv0
  have hInv10 := path_preserves_inv pToS10 hInv0
  have hInvT := path_preserves_inv pSuf hInv10
  have hSafe10 := multi_takeover_authority_safety hInv10 pSuf
  have hRemT : t.remote = ⟨1, true, 1, some 3, w4RosterPost, w4RosterPost⟩ :=
    (hSameRemT hNorm10 hClean10).trans hRem10
  have hCom3 : (t.committedExecs 3).isSome := by
    cases h : s10.committedExecs 3 with | none => simp [h] at hCom3_10 | some ce => rw [hHist 3 ce h]; rfl
  have hCom4 : (t.committedExecs 4).isSome := by
    cases h : s10.committedExecs 4 with | none => simp [h] at hCom4_10 | some ce => rw [hHist 4 ce h]; rfl
  let pFromS6c := p2a.append (p2b.append (p2c.append (p3.append pSuf)))
  refine ⟨w4_s6c, w4_s7a, w4_s7e, w4_s8a, t, p1, p2a, p2b, p2c, p3.append pSuf,
    ⟨rfl, rfl, rfl⟩, ⟨rfl, rfl, rfl⟩, ⟨rfl, rfl, rfl⟩, ⟨rfl, rfl, rfl⟩, hRes3,
    hOut, by rw [← hCg10]; exact hSafe10.1, by rw [← hTg10]; exact hSafe10.2.1,
    hCom3, hCom4, by rw [hRemT], by rw [hRemT], by rw [hRemT],
    (fun g' hIn => by rw [hRemT] at hIn; simp [w4RosterPost] at hIn), ?_⟩
  intro m hm hCan
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp hm
  have hGoalsT : MultiTakeoverModel.goals t = goals4 :=
    (multi_takeover_preserves_intent (pToS10.append pSuf)).1.symm.trans (by decide)
  have hLenT : t.members.length = 4 := by simpa [MultiTakeoverModel.goals, goals4] using congrArg List.length hGoalsT
  have hGi : goals4[i]? = some .cancel := by
    have hEq := congrArg (fun xs => xs[i]?) hGoalsT
    simp only [MultiTakeoverModel.goals, List.getElem?_map, List.getElem?_eq_getElem hi, Option.map_some, hCan] at hEq
    exact hEq.symm
  have hi2 : i = 2 := by match i with | 0 | 1 | 3 => simp [goals4] at hGi | 2 => rfl | n + 4 => omega
  subst hi2
  have hGetT : t.members[2]? = some t.members[2] := List.getElem?_eq_getElem hi
  obtain ⟨h5T, hRgT, _, hExclT⟩ := withdrawn_member_excluded_from_confirm hInv6c pFromS6c (i := 2) (m1 := w4M2w) rfl hGetT rfl
  have hArchT := (hInvT.membersValid _ (List.mem_of_getElem? hGetT)).archivedProps h5T
  have hIdT : t.members[2].taskID = 3 := by
    have hId := congrArg (fun xs => xs[2]?) (multi_takeover_preserves_intent pFromS6c).2.1
    simp only [List.getElem?_map, show w4_s6c.members[2]? = some w4M2w from rfl, hGetT, Option.map_some, Option.some.injEq] at hId
    exact hId.symm
  exact ⟨hRgT, hArchT.2.2.2.1, fun g ce hce => by rw [hIdT]; exact hExclT g ce hce rfl⟩

/-! ## Positive Witness 2: 257-member (`> 256`) protocol-8 paged upload multi-takeover -/

def goals257 : List Goal := List.replicate 257 .deliver

theorem goals257_exceeds_inline : ¬fits goals257 := by
  unfold fits goals257; rw [List.length_replicate]; decide

private theorem paged_reserve_cycle {s : MultiState}
    (hRev : s.review = .reviewed) (hUpNone : s.upload = none) (hLarge : ¬fits (goals s))
    (hOrd : (s.members.map (·.taskID)).Pairwise (· < ·)) (hNe : s.members ≠ [])
    (hLive : 0 < (goals s).count .deliver) (hReady : ∀ m ∈ s.members, MemberReadyForIntegration s.bounds m)
    (hRemF : s.remote.reviewed = false) (hCoordSt : s.coord.st = 1) (hCoordBnd : s.coord.gen ≤ s.bounds.maxCoordGen)
    (hNotV : ¬ServerIntegration.Valid s.target) (hGenRoom : s.target.gen + 1 ≤ s.bounds.maxTargetGen)
    (hRevRoom : s.target.rev + 1 ≤ s.bounds.maxTargetRev) :
    Path MultiTakeoverStep s { s with
      upload := none,
      target := ⟨1, s.target.gen + 1, s.target.rev + 1, true, 1, 3, false, s.coord.gen, false⟩,
      reservedRef := s.remote.ref, reservedMembers := rosterMemberMap s.members } := by
  let pages := singleUploadPages s.members
  have hCoord := coord_stand_eq hCoordSt hCoordBnd
  have hStart : MultiTakeoverStep s { s with upload := some ⟨[], pages, true, s.coord.gen⟩ } :=
    .startPagedUpload pages hRev hUpNone hLarge hCoord (singleUploadPages_ordered s.members hOrd)
      (singleUploadPages_members s.members) (singleUploadPages_goals s.members)
  have hSend := send_upload_pages pages { s with upload := some ⟨[], pages, true, s.coord.gen⟩ } [] true s.coord.gen rfl
  let su : MultiState := { s with upload := some ⟨pages, [], true, s.coord.gen⟩ }
  have hSnap : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true true true
      (uploadPageMembers pages) (currentVersions su) = true := by
    unfold RosterAssembly.acceptsSnapshot currentVersions; dsimp only [su, pages]
    rw [singleUploadPages_nonempty hNe, RosterAssembly.complete_claim,
      (RosterAssembly.same_members_iff _ _).mpr (singleUploadPages_members s.members)]; rfl
  have hCG : step ServerIntegration.M su.bounds.targetParams (ServerIntegration.enc su.target)
      ⟨"claimGuard", [boolV true, boolV true, boolV true]⟩ = some (ServerIntegration.enc su.target) := by
    rw [ServerIntegration.step_claimGuard]; simp
  have hCT : step ServerIntegration.M su.bounds.targetParams (ServerIntegration.enc su.target)
      ⟨"claim", [natV s.target.gen, natV s.target.rev, boolV true, boolV true, boolV false,
        boolV true, boolV true, natV s.coord.gen, enumV 3, boolV false]⟩ =
      some (ServerIntegration.enc ⟨1, s.target.gen + 1, s.target.rev + 1, true, 1, 3, false, s.coord.gen, false⟩) := by
    rw [ServerIntegration.step_claim]
    simp [MultiBounds.targetParams, su, hCoordBnd, hNotV, hGenRoom, hRevRoom, Nat.le_of_succ_le hGenRoom, Nat.le_of_succ_le hRevRoom]
  have hFresh : RosterAssembly.freshClaim (⟨pages, [], true, s.coord.gen⟩ : UploadSession).fresh = true := by
    change RosterAssembly.freshClaim true = true; decide
  have hRes : MultiTakeoverStep su { s with
      upload := none,
      target := ⟨1, s.target.gen + 1, s.target.rev + 1, true, 1, 3, false, s.coord.gen, false⟩,
      reservedRef := s.remote.ref, reservedMembers := rosterMemberMap s.members } :=
    .reserveFromUpload s.target.gen s.target.rev s.coord.gen true true false (s := su) hRev
      (u := ⟨pages, [], true, s.coord.gen⟩) rfl rfl rfl hFresh hSnap hLive hReady
      (by simp [su, remoteRosterClean, hRemF]) hCoord hCG hCT
  exact (Path.cons hStart (by simpa [su] using hSend)).append (.cons hRes (.nil _))

/-- Concrete `> 256` protocol-8 paged upload multi-takeover witness:
a 257-member roster (`¬ fits goals257`) executes three protocol-8 paged upload
reservations across two consecutive lapsed target takeovers (`1 → 2 → 3`) and
two coordinator takeovers (`1 → 2 → 3`), completing all 257 members with
`remote.advances = 1`. -/
theorem multi_takeover_paged_257_witness :
    ∃ t : MultiState,
      Path MultiTakeoverStep (initialState witnessBounds goals257 1) t ∧ ¬fits goals257 ∧
      multiOutcomes t = some goals257 ∧ 3 ≤ t.coord.gen ∧ 3 ≤ t.target.gen ∧ t.remote.advances = 1 := by
  let s0 := initialState witnessBounds goals257 1
  have hInv0 := initialState_inv witnessBounds goals257 1
  have hLen257 : goals257.length = 257 := List.length_replicate
  have pPrep := prepare_init_prefix witnessBounds goals257 1 (by decide) (by decide) goals257.length (Nat.le_refl _)
  let s1 : MultiState := { s0 with members := readyPrefix goals257 1 goals257.length }
  have hEachReady1 : ∀ m ∈ s1.members, ∃ tid, m = readySlot tid .deliver := by
    intro m hm; dsimp [s1] at hm; rw [readyPrefix_full] at hm
    obtain ⟨⟨g, tid⟩, hIn, rfl⟩ := List.mem_map.mp hm
    have hMemG : g ∈ goals257 := by
      simpa [list_map_fst_zipIdx] using (List.mem_map.mpr ⟨(g, tid), hIn, rfl⟩ : g ∈ (goals257.zipIdx 1).map Prod.fst)
    have hg : g = .deliver := List.eq_of_mem_replicate hMemG
    subst hg; exact ⟨tid, rfl⟩
  have hReady1 : ∀ m ∈ s1.members, MemberReadyForIntegration s1.bounds m := by
    intro m hm; obtain ⟨tid, rfl⟩ := hEachReady1 m hm
    refine .inr ⟨rfl, rfl, rfl, rfl, ?_, ?_, ?_⟩
    · rw [ServerClaim.step_standing]; simp [s1, s0, initialState, witnessBounds, MultiBounds.claimParams, ServerClaim.Standing, readySlot, reviewSlot]
    · rw [ServerDelivery.step_guard]; simp [s1, s0, initialState, witnessBounds, MultiBounds.deliveryParams, readySlot, reviewSlot]
    · rw [memberAccepts_publication_iff]; simp [readySlot, reviewSlot]
  have hGoals0 : MultiTakeoverModel.goals s0 = goals257 := by
    unfold MultiTakeoverModel.goals s0 initialState initSlots; rw [List.map_map]; exact list_map_fst_zipIdx goals257 1
  have hGoals1 : MultiTakeoverModel.goals s1 = goals257 := (multi_takeover_preserves_intent pPrep).1.symm.trans hGoals0
  have hLive1 : 0 < (MultiTakeoverModel.goals s1).count .deliver := by
    rw [hGoals1]; unfold goals257; rw [List.count_replicate_self]; decide
  have hNotFit1 : ¬fits (MultiTakeoverModel.goals s1) := by rw [hGoals1]; exact goals257_exceeds_inline
  have hNeMem1 : s1.members ≠ [] := fun hNil => by
    have hL : s1.members.length = 257 := by simpa [s1, readyPrefix_length] using hLen257
    rw [hNil] at hL; cases hL
  let s2 : MultiState := { s1 with review := .reviewed }
  have hS2 : MultiTakeoverStep s1 s2 := .sealReview rfl hLive1 hReady1
  let s3 : MultiState := { s2 with coord := ⟨1, 1, true⟩ }
  have hS3 : MultiTakeoverStep s2 s3 := coord_claim_step (by decide) (by simp [s2, s1, s0, initialState, ServerGroupLease.Valid]) (by decide)
  have hOrd1 := (path_preserves_inv (pPrep.append (.cons hS2 (.cons hS3 (.nil _)))) hInv0).idsOrdered
  let s4 : MultiState := { s3 with target := ⟨1, 1, 1, true, 1, 3, false, 1, false⟩, reservedRef := 0, reservedMembers := rosterMemberMap s1.members }
  have pR1 : Path MultiTakeoverStep s3 s4 := paged_reserve_cycle rfl rfl hNotFit1 hOrd1 hNeMem1 hLive1 hReady1 rfl rfl (by decide)
    (by simp [s3, s2, s1, s0, initialState, ServerIntegration.Valid]) (by decide) (by decide)
  let s5a : MultiState := { s4 with target := ⟨1, 1, 1, false, 1, 3, false, 1, false⟩ }
  let s5b : MultiState := { s5a with coord := ⟨1, 1, false⟩ }
  let s5 : MultiState := { s5b with coord := ⟨1, 2, true⟩ }
  let s6 : MultiState := { s5 with target := ⟨1, 2, 2, true, 1, 3, false, 2, false⟩, reservedRef := 0, reservedMembers := rosterMemberMap s1.members }
  have pR2 : Path MultiTakeoverStep s5 s6 := paged_reserve_cycle rfl rfl hNotFit1 hOrd1 hNeMem1 hLive1 hReady1 rfl rfl (by decide)
    (by simp [s5, s5b, s5a, ServerIntegration.Valid]) (by decide) (by decide)
  let s7a : MultiState := { s6 with target := ⟨1, 2, 2, false, 1, 3, false, 2, false⟩ }
  let s7b : MultiState := { s7a with coord := ⟨1, 2, false⟩ }
  let s7 : MultiState := { s7b with coord := ⟨1, 3, true⟩ }
  let s8 : MultiState := { s7 with target := ⟨1, 3, 3, true, 1, 3, false, 3, false⟩, reservedRef := 0, reservedMembers := rosterMemberMap s1.members }
  have pR3 : Path MultiTakeoverStep s7 s8 := paged_reserve_cycle rfl rfl hNotFit1 hOrd1 hNeMem1 hLive1 hReady1 rfl rfl (by decide)
    (by simp [s7, s7b, s7a, ServerIntegration.Valid]) (by decide) (by decide)
  have h5a : MultiTakeoverStep s4 s5a := target_expire_step rfl
  have h5b : MultiTakeoverStep s5a s5b := coord_expire_step rfl
  have h5c : MultiTakeoverStep s5b s5 := coord_claim_step (by decide) (by simp [s5b, ServerGroupLease.Valid]) (by decide)
  have h7a : MultiTakeoverStep s6 s7a := target_expire_step rfl
  have h7b : MultiTakeoverStep s7a s7b := coord_expire_step rfl
  have h7c : MultiTakeoverStep s7b s7 := coord_claim_step (by decide) (by simp [s7b, ServerGroupLease.Valid]) (by decide)
  let pPref : Path MultiTakeoverStep s0 s8 :=
    pPrep.append (.cons hS2 (.cons hS3 (pR1.append (.cons h5a (.cons h5b (.cons h5c (pR2.append (.cons h7a (.cons h7b (.cons h7c pR3))))))))))
  have hRoom8 : HasSuffixRoom s8 := ⟨by decide, by decide, by decide, fun m hm => by
    obtain ⟨tid, rfl⟩ := hEachReady1 m hm
    simp [s8, s7, s7b, s7a, s6, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState, witnessBounds, readySlot, reviewSlot, initDispatch]⟩
  obtain ⟨t, pSuf, hOut, _, _, _, _, _, hAdvSingle, _⟩ :=
    multi_takeover_reachable_progress witnessBounds goals257 1 pPref
      ⟨hRoom8, fun _ hp => by simp [s8, s7, s7b, s7a, s6, s5, s5b, s5a, s4, s3, s2, s1, s0, initialState] at hp⟩
  have hInv8 := path_preserves_inv pPref hInv0
  have hInvT := path_preserves_inv pSuf hInv8
  have hSafe := multi_takeover_authority_safety hInv8 pSuf
  have hGoalsT : MultiTakeoverModel.goals t = goals257 := (multi_takeover_preserves_intent (pPref.append pSuf)).1.symm.trans hGoals0
  have hPos : 0 < t.members.length := by
    have hL : t.members.length = 257 := by simpa [MultiTakeoverModel.goals, hLen257] using congrArg List.length hGoalsT
    omega
  let m0 := t.members[0]
  have hG0 : m0.goal = .deliver := by
    have hEq := congrArg (fun xs => xs[0]?) hGoalsT
    simp only [MultiTakeoverModel.goals, goals257, List.getElem?_map, List.getElem?_eq_getElem hPos,
      List.getElem?_replicate, show 0 < 257 by decide, ↓reduceIte, Option.map_some, Option.some.injEq] at hEq; exact hEq
  have hOut0 : slotOutcome t m0 = some .deliver := by
    cases hList : t.members with
    | nil => simp [hList] at hPos
    | cons hd tl =>
      rw [show m0 = hd by simp [m0, hList]]; unfold multiOutcomes at hOut; rw [hList, List.mapM_cons] at hOut
      cases hX : slotOutcome t hd with
      | none => simp [hX] at hOut
      | some g =>
        simp only [hX, Option.pure_def, Option.bind_eq_bind, Option.bind_some] at hOut
        cases hRest : tl.mapM (slotOutcome t) with
        | none => simp [hRest] at hOut
        | some restG =>
          simp only [hRest, Option.bind_some, Option.some.injEq] at hOut
          rw [show goals257 = .deliver :: List.replicate 256 .deliver from rfl] at hOut; cases hOut; rfl
  have hCol4 : m0.card.col = 4 := by
    by_cases h4 : m0.card.col = 4
    · exact h4
    · exfalso; have hB : (m0.card.col == 4) = false := by simp [h4]
      unfold slotOutcome at hOut0; rw [hG0] at hOut0
      cases hrg : m0.receiptGen <;> simp [hrg, hB] at hOut0
      rename_i rg; cases hce : t.committedExecs rg <;> simp [hce] at hOut0
  obtain ⟨_, _, _, _, _, rg, ce, hRec⟩ := ((hInvT.membersValid m0 (List.getElem_mem hPos)).deliverProps hG0).2 hCol4
  have hRevT : t.remote.reviewed = true := path_committed_implies_reviewed (pPref.append pSuf) (fun _ => rfl) ⟨rg, ce, hRec.2.1⟩
  have hAdv1 : t.remote.advances = 1 := by simpa [hRevT] using hAdvSingle rfl
  exact ⟨t, pPref.append pSuf, goals257_exceeds_inline, hOut, hSafe.1, hSafe.2.1, hAdv1⟩

end KanderFormal.Proofs.MultiTakeoverProgress

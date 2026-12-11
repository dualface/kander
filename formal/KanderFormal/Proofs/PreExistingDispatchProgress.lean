import KanderFormal.Proofs.PreExistingDispatchCleanup
import KanderFormal.Proofs.ServerRequest
import KanderFormal.Proofs.ServerRequestProposal
import KanderFormal.Proofs.ServerProposal
import KanderFormal.Proofs.JointReviewProgress

/-!
Group D1 Part 2 & 3: blocking collaboration proposals (`refuseBareMoveOfProposal`,
`preparableProposals`, `stageCompletedProposal`) and top-level composition into
`WorkflowProgress` and `JointReviewReworkOps`.

Uniqueness of `dispatchID` is computed by counting proposals sharing
`dispatchID` and projecting into `ServerProposal.State` to invoke production
`ServerProposal.lookup`, coupled with `ServerRequest.prepare`, `answer`,
`supersede`, and `complete`.

External TCB assumptions: Lean 4 kernel and three standard axioms (`propext`,
`Classical.choice`, `Quot.sound`); bounded integer counters (`maxRound`,
`maxEpoch`, `maxGen`, `maxRev`) with room for cleanup steps; exclusive board
locks and atomic transactions; monotonic server clock; valid holder/coordinator
credentials and external review/Git evidence as in `WorkflowProgress` and
`JointReviewReworkOps`.
-/
namespace KanderFormal.Proofs.PreExistingDispatchProgress

open KanderFormal KanderFormal.Proofs.Scalar
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.PreExistingDispatchCleanup

/-! ## Part 2: Blocking collaboration proposals (`refuseBareMoveOfProposal`) -/

/-- One collaboration request on a card, mirroring `api.CollabRequest` and the
per-proposal facts read by `preparableProposals` (`internal/server/move_proposal.go`).
Uniqueness is never stored as a manual boolean: it is computed by counting
proposals sharing `dispatchID` and stepping `Machines.ServerProposal.lookup`. -/
structure ProposalSlot where
  req : ServerRequest.Rq
  dispatchID : Nat
  window : Bool
  hasDispatch : Bool
  usable : Bool

/-- Count proposals in `reqs` naming `did` (mirrors `proposalsOf`). -/
def countForID (reqs : List ProposalSlot) (did : Nat) : Nat :=
  reqs.countP fun q => q.req.prop && decide (q.dispatchID = did)

/-- Project `countForID` into `ServerProposal.State` (capped at `maxCount = 2`,
mirroring `newProposalSlot`) and invoke production `ServerProposal.lookup`. -/
def proposalUnique (reqs : List ProposalSlot) (did : Nat) : Bool :=
  (step ServerProposal.M (fun _ => 2) (ServerProposal.enc (min (countForID reqs did) 2))
    ⟨"lookup", []⟩).isSome

theorem proposalUnique_iff (reqs : List ProposalSlot) (did : Nat) :
    proposalUnique reqs did = true ↔ countForID reqs did = 1 := by
  unfold proposalUnique
  rw [ServerProposal.step_lookup]
  by_cases h1 : countForID reqs did = 1
  · simp [h1]
  · have hNe : min (countForID reqs did) 2 ≠ 1 := by omega
    simp [h1, hNe]

/-- Whether `ServerRequest.prepareEvent` accepts preparing `q` for holder
generation `cgen` and card revision `cardRev`, with uniqueness decided by
`ServerProposal.lookup`. -/
def proposalPreparable (rp : Params) (reqs : List ProposalSlot) (cgen cardRev : Nat)
    (q : ProposalSlot) : Bool :=
  (step ServerRequest.M rp (ServerRequest.enc q.req)
    ⟨"prepare", [boolV (proposalUnique reqs q.dispatchID), boolV true, natV cgen,
      boolV q.window, natV cardRev, boolV true]⟩).isSome

/-- Exact mirror of `preparableProposals`: a proposal blocks a bare move when
`req.prop = true`, `ServerRequest.prepare` accepts it (under `ServerProposal.lookup`),
and no `dispatches/<id>/state.json` exists yet on this card (`hasDispatch = false`),
including `usable = false` proposals whose ID cannot be prepared. -/
def blocksBareMove (rp : Params) (reqs : List ProposalSlot) (cgen cardRev : Nat)
    (q : ProposalSlot) : Bool :=
  q.req.prop && proposalPreparable rp reqs cgen cardRev q && !q.hasDispatch

/-- Exact mirror of `refuseBareMoveOfProposal` (`internal/server/move_proposal.go:27-57`). -/
def bareMoveBlocked (rp : Params) (inGroup : Bool) (dp : Dispatch.Dp)
    (reqs : List ProposalSlot) (cgen cardRev : Nat) : Bool :=
  inGroup && !dp.bound && reqs.any (blocksBareMove rp reqs cgen cardRev)

/-- Card state for proposal-guarded `review → working` transitions. -/
structure ProposalCardState where
  inGroup : Bool
  col : Nat
  cardRev : Nat
  cgen : Nat
  dp : Dispatch.Dp
  reqs : List ProposalSlot

/-- Production server transitions governing blocking proposals and bare moves. -/
inductive ProposalStep (dpParams rqParams : Params) :
    ProposalCardState → ProposalCardState → Prop
  | bareMoveToWorking
      (hReview : s.col = 1)
      (hUnbound : s.dp.bound = false)
      (hClear : bareMoveBlocked rqParams s.inGroup s.dp s.reqs s.cgen s.cardRev = false) :
      ProposalStep dpParams rqParams s { s with col := 0, cardRev := s.cardRev + 1 }
  | prepareProposal (i : Nat) (hi : i < s.reqs.length) (kd : Nat)
      (rq' : ServerRequest.Rq) (dp' : Dispatch.Dp)
      (hUsable : (s.reqs[i]'hi).usable = true)
      (hNoDisp : (s.reqs[i]'hi).hasDispatch = false)
      (hReqStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
        ⟨"prepare", [boolV (proposalUnique s.reqs (s.reqs[i]'hi).dispatchID), boolV true,
          natV s.cgen, boolV (s.reqs[i]'hi).window, natV s.cardRev, boolV true]⟩ =
        some (ServerRequest.enc rq'))
      (hDispStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
        ⟨"prepare", [enumV kd, enumV s.col, boolV true, boolV true]⟩ =
        some (Dispatch.enc dp')) :
      ProposalStep dpParams rqParams s
        { s with
          cardRev := s.cardRev + 1
          dp := dp'
          reqs := s.reqs.set i { s.reqs[i]'hi with req := rq', hasDispatch := true } }
  | acceptPrepared (dp' : Dispatch.Dp)
      (hCol : s.col < 2)
      (hStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
        ⟨"accept", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true, boolV true]⟩ =
        some (Dispatch.enc dp')) :
      ProposalStep dpParams rqParams s { s with col := 0, cardRev := s.cardRev + 1, dp := dp' }
  | rejectProposal (i : Nat) (hi : i < s.reqs.length) (rq' : ServerRequest.Rq)
      (hReqStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
        ⟨"answer", [boolV true, natV s.cgen, enumV 4, natV (s.reqs[i]'hi).req.rev,
          boolV false, boolV (s.reqs[i]'hi).window, natV s.cardRev]⟩ =
        some (ServerRequest.enc rq')) :
      ProposalStep dpParams rqParams s
        { s with reqs := s.reqs.set i { s.reqs[i]'hi with req := rq' } }
  | completeWrapUpProposal (i : Nat) (hi : i < s.reqs.length) (rq' : ServerRequest.Rq)
      (hCompleted : s.dp.ph = 4)
      (hReqStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
        ⟨"complete", [boolV true, boolV true, boolV true, natV s.cgen]⟩ =
        some (ServerRequest.enc rq')) :
      ProposalStep dpParams rqParams s
        { s with reqs := s.reqs.set i { s.reqs[i]'hi with req := rq' } }

/-- Direct negative control: whenever a task-group card in `review` with no
bound dispatch has at least one blocking proposal (`blocksBareMove = true`),
`bareMoveBlocked` holds and a bare move into `working` is refused. -/
theorem blocking_proposal_refuses_bare_move (rqParams : Params) (s : ProposalCardState)
    (hGroup : s.inGroup = true) (hUnbound : s.dp.bound = false)
    (hExists : ∃ q ∈ s.reqs, blocksBareMove rqParams s.reqs s.cgen s.cardRev q = true) :
    bareMoveBlocked rqParams s.inGroup s.dp s.reqs s.cgen s.cardRev = true ∧
    ∀ _dpParams : Params, ¬ (s.col = 1 ∧ s.dp.bound = false ∧
      bareMoveBlocked rqParams s.inGroup s.dp s.reqs s.cgen s.cardRev = false) := by
  have hAny : s.reqs.any (blocksBareMove rqParams s.reqs s.cgen s.cardRev) = true :=
    List.any_eq_true.mpr hExists
  have hBlk : bareMoveBlocked rqParams s.inGroup s.dp s.reqs s.cgen s.cardRev = true := by
    simp [bareMoveBlocked, hGroup, hUnbound, hAny]
  exact ⟨hBlk, fun _ h => by simp [hBlk] at h⟩

/-- Preparing a usable blocking proposal runs `ServerRequest.prepare` +
`Dispatch.prepare` (bumping `cardRev` so every other proposal bound to the old
revision stops being preparable) and `Dispatch.accept` enters `working` with a
live fence (`bound = true, ph = 3`). -/
theorem prepare_usable_proposal_unblocks_with_fence (dpParams rqParams : Params)
    (s : ProposalCardState) (i : Nat) (hi : i < s.reqs.length) (kd : Nat)
    (hCol : s.col < 2) (hKd : kd < 3)
    (hBlk : blocksBareMove rqParams s.reqs s.cgen s.cardRev (s.reqs[i]'hi) = true)
    (hUsable : (s.reqs[i]'hi).usable = true)
    (hDispFree : s.dp.bound = false ∨ Dispatch.Term s.dp)
    (hRoomR : s.dp.round + 1 ≤ dpParams "maxRound")
    (hRoomE : (if s.dp.bound = true then s.dp.epoch + 1 else 1) ≤ dpParams "maxEpoch") :
    ∃ sMid sFinal,
      ProposalStep dpParams rqParams s sMid ∧
      ProposalStep dpParams rqParams sMid sFinal ∧
      sFinal.col = 0 ∧ sFinal.dp.bound = true ∧ sFinal.dp.ph = 3 ∧
      sFinal.cardRev = s.cardRev + 2 ∧
      (∀ q ∈ sMid.reqs, q.req.prev = s.cardRev →
        blocksBareMove rqParams sMid.reqs sMid.cgen sMid.cardRev q = false) := by
  let q := s.reqs[i]'hi
  have hParts : (q.req.prop = true ∧ proposalPreparable rqParams s.reqs s.cgen s.cardRev q = true) ∧
      q.hasDispatch = false := by
    simpa [blocksBareMove, Bool.and_eq_true] using hBlk
  obtain ⟨⟨_, hPrepBool⟩, hNoDisp⟩ := hParts
  unfold proposalPreparable at hPrepBool
  rw [Option.isSome_iff_exists] at hPrepBool
  obtain ⟨stReq, hReqStepRaw⟩ := hPrepBool
  have hReqRes := ServerRequest.prepare_result rqParams q.req
    (proposalUnique s.reqs q.dispatchID) true s.cgen q.window s.cardRev true hReqStepRaw
  subst hReqRes
  let rq' : ServerRequest.Rq := { q.req with st := 2, rev := q.req.rev + 1 }
  let dpPrep : Dispatch.Dp :=
    ⟨s.dp.round + 1, if s.dp.bound = true then s.dp.epoch + 1 else 1, true, 1, kd,
      false, false, false, false, false⟩
  have hDispPrep : step Dispatch.M dpParams (Dispatch.enc s.dp)
      ⟨"prepare", [enumV kd, enumV s.col, boolV true, boolV true]⟩ =
      some (Dispatch.enc dpPrep) := by
    rw [Dispatch.step_prepare, ite_eq_left_iff]
    intro h
    exact absurd ⟨hKd, by omega, by omega, rfl, hDispFree, rfl, hRoomR, hRoomE⟩ h
  let sMid : ProposalCardState :=
    { s with
      cardRev := s.cardRev + 1
      dp := dpPrep
      reqs := s.reqs.set i { q with req := rq', hasDispatch := true } }
  have hStep1 : ProposalStep dpParams rqParams s sMid :=
    .prepareProposal i hi kd rq' dpPrep hUsable hNoDisp hReqStepRaw hDispPrep
  let dpAcc : Dispatch.Dp := { dpPrep with ph := 3, racc := true }
  have hEpPos : dpPrep.epoch ≠ 0 := by dsimp [dpPrep]; split <;> omega
  have hDispAcc : step Dispatch.M dpParams (Dispatch.enc dpPrep)
      ⟨"accept", [natV dpPrep.round, natV dpPrep.epoch, boolV true, boolV true, boolV true]⟩ =
      some (Dispatch.enc dpAcc) := by
    rw [Dispatch.step_accept]
    have hCond : dpPrep.round ≤ dpParams "maxRound" ∧ dpPrep.epoch ≤ dpParams "maxEpoch" ∧
        Dispatch.Fenced dpPrep dpPrep.round dpPrep.epoch ∧ true = true ∧ true = true ∧
        (dpPrep.ph = 3 ∨ dpPrep.ph = 4 ∨ Dispatch.Pend dpPrep ∧ true = true) :=
      ⟨hRoomR, hRoomE, ⟨rfl, by dsimp [dpPrep]; omega, hEpPos, rfl, rfl⟩, rfl, rfl,
        Or.inr (Or.inr ⟨Or.inl rfl, rfl⟩)⟩
    split
    · simp [dpAcc, dpPrep, Dispatch.Pend]
    · exact absurd hCond ‹_›
  let sFinal : ProposalCardState := { sMid with col := 0, cardRev := sMid.cardRev + 1, dp := dpAcc }
  have hStep2 : ProposalStep dpParams rqParams sMid sFinal :=
    .acceptPrepared dpAcc hCol hDispAcc
  refine ⟨sMid, sFinal, hStep1, hStep2, rfl, rfl, rfl, by simp [sFinal, sMid], ?_⟩
  intro q' _ hPrevOld
  have hPrevNe : q'.req.prev ≠ sMid.cardRev := by simp [sMid]; omega
  have hNone := (ServerRequest.prepare_refused rqParams q'.req
    (proposalUnique sMid.reqs q'.dispatchID) true sMid.cgen q'.window sMid.cardRev true).2.2.2.2.2.1 hPrevNe
  simp [blocksBareMove, proposalPreparable, hNone]

/-- Rejecting a proposal keeps `req.prop` and `dispatchID` unchanged, so
`countForID` and `proposalUnique` are invariant across rejections. -/
private theorem countForID_set_same_prop (reqs : List ProposalSlot) (i : Nat) (hi : i < reqs.length)
    (q' : ProposalSlot) (hProp : q'.req.prop = (reqs[i]'hi).req.prop)
    (hDid : q'.dispatchID = (reqs[i]'hi).dispatchID) (did : Nat) :
    countForID (reqs.set i q') did = countForID reqs did := by
  induction reqs generalizing i with
  | nil => cases hi
  | cons hd tl ih =>
    cases i with
    | zero =>
      simp [countForID, List.set, List.countP_cons, hProp, hDid]
    | succ j =>
      have hj : j < tl.length := Nat.lt_of_succ_lt_succ hi
      simp only [List.set_cons_succ, countForID, List.countP_cons]
      have hRec := ih j hj (by simpa using hProp) (by simpa using hDid)
      simp only [countForID] at hRec
      rw [hRec]

private def blockingCount (rp : Params) (reqs : List ProposalSlot) (cgen cardRev : Nat) : Nat :=
  reqs.countP (blocksBareMove rp reqs cgen cardRev)

private theorem countP_set_true_to_false {α : Type} (p : α → Bool) (xs : List α)
    (i : Nat) (hi : i < xs.length) (x' : α)
    (hOld : p (xs[i]'hi) = true) (hNew : p x' = false) :
    (xs.set i x').countP p + 1 = xs.countP p := by
  induction xs generalizing i with
  | nil => cases hi
  | cons hd tl ih =>
    cases i with
    | zero =>
      have hHd : p hd = true := hOld
      simp [List.set, hHd, hNew]
    | succ j =>
      have hj : j < tl.length := Nat.lt_of_succ_lt_succ hi
      simp only [List.set_cons_succ, List.countP_cons]
      have hRec := ih j hj (by simpa using hOld)
      omega

/-- Rejecting all blocking proposals one by one (for ANY finite list of
requests, including multiple concurrent proposals, `open`/`accepted` mix, and
`usable = false` invalid-ID proposals) clears `bareMoveBlocked` without forging
a dispatch or changing `cardRev`, and then enables `bareMoveToWorking`. -/
theorem reject_all_blocking_proposals_unblocks_bare_move (dpParams rqParams : Params)
    (s : ProposalCardState)
    (hRevRoom : ∀ q ∈ s.reqs, blocksBareMove rqParams s.reqs s.cgen s.cardRev q = true →
      q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ s', Path (ProposalStep dpParams rqParams) s s' ∧
      s'.inGroup = s.inGroup ∧ s'.cgen = s.cgen ∧
      s'.dp = s.dp ∧ s'.col = s.col ∧ s'.cardRev = s.cardRev ∧
      bareMoveBlocked rqParams s'.inGroup s'.dp s'.reqs s'.cgen s'.cardRev = false ∧
      (s.col = 1 → s.dp.bound = false →
        ProposalStep dpParams rqParams s' { s' with col := 0, cardRev := s'.cardRev + 1 }) := by
  suffices hInd : ∀ n (st : ProposalCardState),
      blockingCount rqParams st.reqs st.cgen st.cardRev ≤ n →
      (∀ q ∈ st.reqs, blocksBareMove rqParams st.reqs st.cgen st.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev") →
      ∃ s', Path (ProposalStep dpParams rqParams) st s' ∧
        s'.inGroup = st.inGroup ∧ s'.cgen = st.cgen ∧
        s'.dp = st.dp ∧ s'.col = st.col ∧ s'.cardRev = st.cardRev ∧
        bareMoveBlocked rqParams s'.inGroup s'.dp s'.reqs s'.cgen s'.cardRev = false by
    obtain ⟨s', hPath, hGrp, hGen, hDp, hCol, hRev, hClr⟩ :=
      hInd (blockingCount rqParams s.reqs s.cgen s.cardRev) s (Nat.le_refl _) hRevRoom
    refine ⟨s', hPath, hGrp, hGen, hDp, hCol, hRev, hClr, fun h1 hU => ?_⟩
    exact .bareMoveToWorking (hCol.trans h1) (hDp ▸ hU) hClr
  intro n
  induction n with
  | zero =>
    intro st hLe hRoom
    have hZero : st.reqs.countP (blocksBareMove rqParams st.reqs st.cgen st.cardRev) = 0 :=
      Nat.eq_zero_of_le_zero hLe
    have hAnyFalse : st.reqs.any (blocksBareMove rqParams st.reqs st.cgen st.cardRev) = false := by
      cases hAny : st.reqs.any (blocksBareMove rqParams st.reqs st.cgen st.cardRev)
      · rfl
      · obtain ⟨q, hqMem, hqBlk⟩ := List.any_eq_true.mp hAny
        have hPos : 0 < st.reqs.countP (blocksBareMove rqParams st.reqs st.cgen st.cardRev) :=
          List.countP_pos_iff.mpr ⟨q, hqMem, hqBlk⟩
        omega
    exact ⟨st, .nil _, rfl, rfl, rfl, rfl, rfl, by simp [bareMoveBlocked, hAnyFalse]⟩
  | succ k ih =>
    intro st hLe hRoom
    by_cases hZero : blockingCount rqParams st.reqs st.cgen st.cardRev = 0
    · exact ih st (by omega) hRoom
    · have hPos : 0 < st.reqs.countP (blocksBareMove rqParams st.reqs st.cgen st.cardRev) := by
        unfold blockingCount at hZero; omega
      obtain ⟨q, hqMem, hqBlk⟩ := List.countP_pos_iff.mp hPos
      obtain ⟨i, hi, rfl⟩ := List.getElem_of_mem hqMem
      have hPrepBool : proposalPreparable rqParams st.reqs st.cgen st.cardRev (st.reqs[i]'hi) = true :=
        ((by simpa [blocksBareMove, Bool.and_eq_true] using hqBlk :
          ((st.reqs[i]'hi).req.prop = true ∧ proposalPreparable rqParams st.reqs st.cgen st.cardRev (st.reqs[i]'hi) = true) ∧
          (st.reqs[i]'hi).hasDispatch = false).1).2
      unfold proposalPreparable at hPrepBool
      rw [Option.isSome_iff_exists] at hPrepBool
      obtain ⟨_, hPrepSome⟩ := hPrepBool
      have hPrepNe : step ServerRequest.M rqParams (ServerRequest.enc (st.reqs[i]'hi).req)
          ⟨"prepare", [boolV (proposalUnique st.reqs (st.reqs[i]'hi).dispatchID), boolV true,
            natV st.cgen, boolV (st.reqs[i]'hi).window, natV st.cardRev, boolV true]⟩ ≠ none := by
        simp [hPrepSome]
      rw [ServerRequest.prepare_spec] at hPrepNe
      obtain ⟨hGenLe, hCardLe, hRevLe, _, _, hProp, hTgen, hSt12, _, _, _⟩ := hPrepNe
      let rq' : ServerRequest.Rq := { (st.reqs[i]'hi).req with st := 4, rev := (st.reqs[i]'hi).req.rev + 1 }
      have hAns : step ServerRequest.M rqParams (ServerRequest.enc (st.reqs[i]'hi).req)
          ⟨"answer", [boolV true, natV st.cgen, enumV 4, natV (st.reqs[i]'hi).req.rev,
            boolV false, boolV (st.reqs[i]'hi).window, natV st.cardRev]⟩ =
          some (ServerRequest.enc rq') := by
        rw [ServerRequest.step_answer, ite_eq_left_iff]
        intro h
        have hRevBound : (st.reqs[i]'hi).req.rev ≤ rqParams "maxRev" := by omega
        have hChecks : ServerRequest.AnsChecks (st.reqs[i]'hi).req true st.cgen 4
            (st.reqs[i]'hi).req.rev (st.reqs[i]'hi).window st.cardRev :=
          ⟨Or.inr (Or.inr rfl), rfl, by omega, hTgen, by omega, Or.inr rfl,
            Or.inl (by intro ⟨_, _, h2⟩; omega)⟩
        have hNotSame : ¬ServerRequest.SameAns (st.reqs[i]'hi).req 4 false := fun ⟨_, hf⟩ => by simp at hf
        have hNotSet : ¬((st.reqs[i]'hi).req.st = 3 ∨ (st.reqs[i]'hi).req.st = 4) := by omega
        exact absurd ⟨hGenLe, by omega, hRevBound, hCardLe, hRevLe, hChecks, hNotSame, hNotSet⟩ h
      let qNew : ProposalSlot := { st.reqs[i]'hi with req := rq' }
      let st1 : ProposalCardState := { st with reqs := st.reqs.set i qNew }
      have hStep1 : ProposalStep dpParams rqParams st st1 := .rejectProposal i hi rq' hAns
      have hPredEq : blocksBareMove rqParams st1.reqs st1.cgen st1.cardRev =
          blocksBareMove rqParams st.reqs st.cgen st.cardRev := by
        funext r
        have hCnt : countForID st1.reqs r.dispatchID = countForID st.reqs r.dispatchID :=
          countForID_set_same_prop st.reqs i hi qNew rfl rfl r.dispatchID
        simp [blocksBareMove, proposalPreparable, proposalUnique, st1, hCnt]
      have hNewFalse : blocksBareMove rqParams st.reqs st.cgen st.cardRev qNew = false := by
        have hRef := (ServerRequest.prepare_refused rqParams rq'
          (proposalUnique st.reqs qNew.dispatchID) true st.cgen qNew.window st.cardRev true).2.2.2.1
          ⟨by simp [rq'], by simp [rq']⟩
        simp [blocksBareMove, proposalPreparable, qNew, hRef]
      have hDec : blockingCount rqParams st1.reqs st1.cgen st1.cardRev + 1 =
          blockingCount rqParams st.reqs st.cgen st.cardRev := by
        unfold blockingCount
        rw [hPredEq]
        exact countP_set_true_to_false (blocksBareMove rqParams st.reqs st.cgen st.cardRev)
          st.reqs i hi qNew hqBlk hNewFalse
      have hRoom1 : ∀ r ∈ st1.reqs, blocksBareMove rqParams st1.reqs st1.cgen st1.cardRev r = true →
          r.req.rev + 1 ≤ rqParams "maxRev" := by
        intro r hrMem hrBlk
        rw [hPredEq] at hrBlk
        have hrMem' : r = qNew ∨ r ∈ st.reqs := by
          obtain ⟨j, hj, rfl⟩ := List.getElem_of_mem hrMem
          have hj' : j < st.reqs.length := by simpa [st1] using hj
          by_cases hji : j = i
          · left; simp [st1, hji]
          · right; rw [show st1.reqs[j] = st.reqs[j] by simp [st1, List.getElem_set_ne (Ne.symm hji)]]; exact List.getElem_mem hj'
        rcases hrMem' with rfl | hOldMem
        · simp [hNewFalse] at hrBlk
        · exact hRoom r hOldMem hrBlk
      obtain ⟨s', hRest, hGrp, hGen, hDp, hCol, hRev, hClr⟩ := ih st1 (by omega) hRoom1
      exact ⟨s', .cons hStep1 hRest, hGrp, hGen, hDp, hCol, hRev, hClr⟩

/-- Window expiry, card revision advance, generation mismatch, or handoff
supersession (`ServerRequest.supersede`) each make `ServerRequest.prepare`
return `none`, so the proposal no longer blocks a bare move. -/
theorem stale_or_expired_proposal_never_blocks (rqParams : Params) (reqs : List ProposalSlot)
    (cgen cardRev : Nat) (q : ProposalSlot)
    (hStale : q.window = false ∨ q.req.prev ≠ cardRev ∨ q.req.tgen ≠ cgen ∨ q.req.st = 5) :
    step ServerRequest.M rqParams (ServerRequest.enc q.req)
      ⟨"prepare", [boolV (proposalUnique reqs q.dispatchID), boolV true, natV cgen,
        boolV q.window, natV cardRev, boolV true]⟩ = none ∧
    blocksBareMove rqParams reqs cgen cardRev q = false := by
  have hRef := ServerRequest.prepare_refused rqParams q.req
    (proposalUnique reqs q.dispatchID) true cgen q.window cardRev true
  have hNone : step ServerRequest.M rqParams (ServerRequest.enc q.req)
      ⟨"prepare", [boolV (proposalUnique reqs q.dispatchID), boolV true, natV cgen,
        boolV q.window, natV cardRev, boolV true]⟩ = none := by
    rcases hStale with hW | hPrev | hGen | hSup
    · exact hRef.2.2.2.2.1 hW
    · exact hRef.2.2.2.2.2.1 hPrev
    · exact hRef.2.2.1 hGen
    · exact hRef.2.2.2.1 ⟨by omega, by omega⟩
  exact ⟨hNone, by simp [blocksBareMove, proposalPreparable, hNone]⟩

/-- After a takeover/handoff raises generation (`q.req.tgen < ngen`),
`ServerRequest.supersede` transitions an actionable proposal to `st = 5`
(`superseded`), where it never blocks a bare move. -/
theorem supersede_unblocks_proposal (rqParams : Params) (reqs : List ProposalSlot)
    (ngen cardRev : Nat) (q : ProposalSlot)
    (hGenLe : ngen ≤ rqParams "maxGen") (hRevRoom : q.req.rev + 1 ≤ rqParams "maxRev")
    (hOlder : q.req.tgen < ngen) (hAct : q.req.st = 1 ∨ q.req.st = 2) :
    let rq' : ServerRequest.Rq := { q.req with st := 5, rev := q.req.rev + 1 }
    step ServerRequest.M rqParams (ServerRequest.enc q.req) ⟨"supersede", [natV ngen]⟩ =
      some (ServerRequest.enc rq') ∧
    blocksBareMove rqParams reqs ngen cardRev { q with req := rq' } = false := by
  have hSup : step ServerRequest.M rqParams (ServerRequest.enc q.req) ⟨"supersede", [natV ngen]⟩ =
      some (ServerRequest.enc { q.req with st := 5, rev := q.req.rev + 1 }) := by
    rw [ServerRequest.step_supersede, ite_eq_left_iff]
    intro h; exact absurd ⟨hGenLe, hRevRoom, hOlder, hAct⟩ h
  exact ⟨hSup, (stale_or_expired_proposal_never_blocks rqParams reqs ngen cardRev
    { q with req := { q.req with st := 5, rev := q.req.rev + 1 } } (Or.inr (Or.inr (Or.inr rfl)))).2⟩

/-- `stageCompletedProposal`: when a dispatch completes (`dp.ph = 4`), its
accepted proposal of the claim's generation settles atomically to `done`
(`st = 3`) via `ServerRequest.completeEvent`. -/
theorem completed_wrapup_proposal_settles_done (dpParams rqParams : Params)
    (s : ProposalCardState) (i : Nat) (hi : i < s.reqs.length)
    (hCmp : s.dp.ph = 4)
    (hProp : (s.reqs[i]'hi).req.prop = true) (hAcc : (s.reqs[i]'hi).req.st = 2)
    (hGen : (s.reqs[i]'hi).req.tgen = s.cgen)
    (hGenLe : s.cgen ≤ rqParams "maxGen")
    (hRevRoom : (s.reqs[i]'hi).req.rev + 1 ≤ rqParams "maxRev") :
    let rq' : ServerRequest.Rq := { (s.reqs[i]'hi).req with st := 3, rev := (s.reqs[i]'hi).req.rev + 1 }
    ProposalStep dpParams rqParams s
      { s with reqs := s.reqs.set i { s.reqs[i]'hi with req := rq' } } ∧
      rq'.st = 3 ∧ rq'.rev = (s.reqs[i]'hi).req.rev + 1 := by
  have hStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
      ⟨"complete", [boolV true, boolV true, boolV true, natV s.cgen]⟩ =
      some (ServerRequest.enc { (s.reqs[i]'hi).req with st := 3, rev := (s.reqs[i]'hi).req.rev + 1 }) := by
    rw [ServerRequest.step_complete, ite_eq_left_iff]
    intro h; exact absurd ⟨hGenLe, hRevRoom, rfl, rfl, rfl, hProp, hAcc, hGen⟩ h
  exact ⟨.completeWrapUpProposal i hi _ hCmp hStep, rfl, rfl⟩

/-! ## Part 3: Top-level composed theorem with `WorkflowProgress` and `JointReviewProgress` -/

/-- One member card at intake carrying its original authorized goal, card
column (`0 = working`, `1 = review`), revision/generation, pre-existing
`Dispatch.Dp`, and finite list of collaboration requests/proposals. -/
structure PreExistingMember where
  goal : Goal
  inGroup : Bool
  col : Nat
  cardRev : Nat
  cgen : Nat
  dp : Dispatch.Dp
  reqs : List ProposalSlot

def PreExistingMember.toCleanup (m : PreExistingMember) : CleanupState := ⟨m.col, m.dp⟩
def PreExistingMember.toProposal (m : PreExistingMember) : ProposalCardState :=
  ⟨m.inGroup, m.col, m.cardRev, m.cgen, m.dp, m.reqs⟩

/-- Whether a member has finished pre-existing dispatch/proposal cleanup:
for `.deliver`, unbound and free of blocking proposals (ready for review
admission / multi-batch rework); for `.cancel`, either already unbound or its
bound dispatch terminated (`settled` or legacy `failed`/`cancelled`) ready for
authorized archival. -/
def PreExistingMember.clean (rqParams : Params) (m : PreExistingMember) : Prop :=
  m.col < 2 ∧
  match m.goal with
  | .deliver => m.dp.bound = false ∧
      bareMoveBlocked rqParams m.inGroup m.dp m.reqs m.cgen m.cardRev = false
  | .cancel => m.dp.bound = false ∨ Dispatch.Leg m.dp

/-- Project a cleaned pre-existing member into `WorkflowProgress.Member`
preserving its original `Goal`. -/
def PreExistingMember.toWorkflowMember (m : PreExistingMember) : WorkflowProgress.Member :=
  match m.goal with
  | .deliver => .task .deliver (if m.col = 0 then .working else .review)
  | .cancel => .task .cancel (if m.col = 0 then .working else .review)

theorem toWorkflowMember_goal (m : PreExistingMember) :
    m.toWorkflowMember.goal = m.goal := by
  cases hg : m.goal <;> simp [PreExistingMember.toWorkflowMember, WorkflowProgress.Member.goal, hg]

/-- Composed workflow state starting from arbitrary pre-existing dispatches and
blocking proposals and entering `WorkflowProgress.Board` (with `paged = true`). -/
inductive PreExistingBoard where
  | intake (ms : List PreExistingMember)
  | workflow (b : WorkflowProgress.Board)

def boardGoals : PreExistingBoard → List Goal
  | .intake ms => ms.map PreExistingMember.goal
  | .workflow b => WorkflowProgress.goals b

def boardOutcomes : PreExistingBoard → Option (List Goal)
  | .intake _ => none
  | .workflow b => WorkflowProgress.outcomes b

/-- Per-member cleanup step combining `DispatchCleanupStep` and `ProposalStep`,
strictly preserving `goal`. -/
inductive MemberIntakeStep (dpParams rqParams : Params) :
    PreExistingMember → PreExistingMember → Prop
  | dispatch (t : CleanupState)
      (h : DispatchCleanupStep dpParams m.toCleanup t) :
      MemberIntakeStep dpParams rqParams m { m with col := t.col, dp := t.dp }
  | proposal (t : ProposalCardState)
      (h : ProposalStep dpParams rqParams m.toProposal t) :
      MemberIntakeStep dpParams rqParams m
        { m with col := t.col, cardRev := t.cardRev, dp := t.dp, reqs := t.reqs }

theorem memberIntakeStep_goal {m m' : PreExistingMember}
    (h : MemberIntakeStep dpParams rqParams m m') : m'.goal = m.goal := by
  cases h <;> rfl

/-- Composed transition relation: clean pre-existing member dispatches and
blocking proposals one member at a time (`One`), enter `WorkflowProgress.Board`
once every member is clean, and execute `WorkflowProgress.Step true`. -/
inductive PreExistingStep (dpParams rqParams : Params) :
    PreExistingBoard → PreExistingBoard → Prop
  | cleanMember (h : One (MemberIntakeStep dpParams rqParams) ms ms') :
      PreExistingStep dpParams rqParams (.intake ms) (.intake ms')
  | enterWorkflow (hClean : ∀ m ∈ ms, m.clean rqParams) :
      PreExistingStep dpParams rqParams (.intake ms)
        (.workflow (.intake (ms.map PreExistingMember.toWorkflowMember)))
  | workflowStep (h : WorkflowProgress.Step true b b') :
      PreExistingStep dpParams rqParams (.workflow b) (.workflow b')

theorem preExistingStep_preserves_goals {s t : PreExistingBoard}
    (h : PreExistingStep dpParams rqParams s t) : boardGoals s = boardGoals t := by
  cases h with
  | cleanMember e =>
    exact e.map_eq PreExistingMember.goal (fun hx => (memberIntakeStep_goal hx).symm)
  | enterWorkflow _ =>
    simp [boardGoals, WorkflowProgress.goals, List.map_map, Function.comp_def, toWorkflowMember_goal]
  | workflowStep hw =>
    exact WorkflowProgress.step_preserves_intent hw

private theorem member_can_clean (dpParams rqParams : Params) (m : PreExistingMember)
    (hInv : Dispatch.Inv dpParams (Dispatch.enc m.dp)) (hCol : m.col < 2)
    (hRevRoom : ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
      q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ m', Path (MemberIntakeStep dpParams rqParams) m m' ∧
      m'.goal = m.goal ∧ m'.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m'.dp) := by
  cases hGoal : m.goal with
  | cancel =>
    cases hB : m.dp.bound with
    | false =>
      exact ⟨m, .nil _, hGoal, ⟨hCol, by simp [hGoal, hB]⟩, hInv⟩
    | true =>
      obtain ⟨s', hStep, hInv', hDone⟩ := valid_dispatch_cancel_exit hInv hCol hB
      let m' : PreExistingMember := { m with col := s'.col, dp := s'.dp }
      have hCol' : s'.col < 2 := (cleanupStep_preserves_inv hInv hCol hStep).2
      have hClean : m'.clean rqParams := by
        refine ⟨hCol', ?_⟩
        simp only [m', hGoal]
        rcases hDone with ⟨_, hU, _⟩ | ⟨_, hLeg⟩
        · exact Or.inl hU
        · exact Or.inr hLeg
      exact ⟨m', .cons (.dispatch s' hStep) (.nil _), hGoal, hClean, hInv'⟩
  | deliver =>
    obtain ⟨s1, hDispPath, hCol1, hUnb1, hInv1, _⟩ := valid_dispatch_can_unbind hInv hCol
    let m1 : PreExistingMember := { m with col := s1.col, dp := s1.dp }
    have hLift1 : Path (MemberIntakeStep dpParams rqParams) m m1 := by
      have hAux : ∀ {a b : CleanupState}, Path (DispatchCleanupStep dpParams) a b →
          ∀ (x : PreExistingMember), x.toCleanup = a →
          Path (MemberIntakeStep dpParams rqParams) x { x with col := b.col, dp := b.dp } := by
        intro a b p
        induction p with
        | nil => intro x hx; cases x; simp [PreExistingMember.toCleanup] at hx; rcases hx with ⟨rfl, rfl⟩; exact .nil _
        | cons e _ ih =>
          intro x hx
          have e' : DispatchCleanupStep dpParams x.toCleanup _ := hx ▸ e
          exact .cons (.dispatch _ e') (ih _ rfl)
      exact hAux hDispPath m rfl
    have hRoom1 : ∀ q ∈ m1.reqs, blocksBareMove rqParams m1.reqs m1.cgen m1.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev" := by
      simpa [m1] using hRevRoom
    obtain ⟨p2, hPropPath, hGrp2, hGen2, hDp2, hCol2, _, hClr2, _⟩ :=
      reject_all_blocking_proposals_unblocks_bare_move dpParams rqParams m1.toProposal hRoom1
    let m2 : PreExistingMember := { m1 with col := p2.col, cardRev := p2.cardRev, dp := p2.dp, reqs := p2.reqs }
    have hLift2 : Path (MemberIntakeStep dpParams rqParams) m1 m2 := by
      have hAux : ∀ {a b : ProposalCardState}, Path (ProposalStep dpParams rqParams) a b →
          ∀ (x : PreExistingMember), x.toProposal = a →
          Path (MemberIntakeStep dpParams rqParams) x
            { x with col := b.col, cardRev := b.cardRev, dp := b.dp, reqs := b.reqs } := by
        intro a b p
        induction p with
        | nil =>
          intro x hx; cases x; simp [PreExistingMember.toProposal] at hx
          rcases hx with ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩; exact .nil _
        | cons e _ ih =>
          intro x hx
          have e' : ProposalStep dpParams rqParams x.toProposal _ := hx ▸ e
          exact .cons (.proposal _ e') (ih _ (by cases e' <;> rfl))
      exact hAux hPropPath m1 rfl
    have hCol2' : m2.col < 2 := by simpa [m2, hCol2, PreExistingMember.toProposal, m1] using hCol1
    have hInv2 : Dispatch.Inv dpParams (Dispatch.enc m2.dp) := by
      simpa [m2, hDp2, PreExistingMember.toProposal, m1] using hInv1
    have hClean2 : m2.clean rqParams := by
      refine ⟨hCol2', ?_⟩
      simp only [m2, m1, hGoal]
      refine ⟨?_, ?_⟩
      · simpa [PreExistingMember.toProposal, m1] using hDp2.symm ▸ hUnb1
      · simpa [PreExistingMember.toProposal, m1, hGrp2, hGen2] using hClr2
    exact ⟨m2, hLift1.append hLift2, hGoal, hClean2, hInv2⟩

private theorem roster_can_clean (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ ms', Path (One (MemberIntakeStep dpParams rqParams)) ms ms' ∧
      ms'.map PreExistingMember.goal = ms.map PreExistingMember.goal ∧
      (∀ m ∈ ms', m.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m.dp)) := by
  induction ms with
  | nil => exact ⟨[], .nil _, rfl, fun _ hm => by cases hm⟩
  | cons hd tl ih =>
    obtain ⟨hInvHd, hColHd, hRoomHd⟩ := hValid hd (List.mem_cons_self ..)
    obtain ⟨hd', hPathHd, hGoalHd, hCleanHd, hInvHd'⟩ :=
      member_can_clean dpParams rqParams hd hInvHd hColHd hRoomHd
    obtain ⟨tl', hPathTl, hGoalTl, hCleanTl⟩ :=
      ih (fun m hm => hValid m (List.mem_cons_of_mem _ hm))
    refine ⟨hd' :: tl',
      (hPathHd.lift (· :: tl) One.first).append (hPathTl.lift (hd' :: ·) One.later),
      by simp [hGoalHd, hGoalTl], ?_⟩
    intro m hm
    rcases List.mem_cons.mp hm with rfl | hTl
    · exact ⟨hCleanHd, hInvHd'⟩
    · exact hCleanTl m hTl

private theorem intake_admit_path (ms : List PreExistingMember) :
    Path (One WorkflowProgress.Admit)
      (ms.map (fun m => WorkflowProgress.Member.task m.goal .backlog))
      (ms.map PreExistingMember.toWorkflowMember) := by
  induction ms with
  | nil => exact .nil _
  | cons m rest ih =>
    obtain ⟨a, b, c⟩ := WorkflowRecords.intake_checked
    have hSingle : Path WorkflowProgress.Admit (.task m.goal .backlog) m.toWorkflowMember := by
      cases hG : m.goal <;> simp only [PreExistingMember.toWorkflowMember, hG]
      · split
        · exact .cons (.advance a) (.cons (.advance b) (.nil _))
        · exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
      · split
        · exact .cons (.advance a) (.cons (.advance b) (.nil _))
        · exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
    exact (hSingle.lift (· :: _) One.first).append (ih.lift (m.toWorkflowMember :: ·) One.later)

private theorem intake_to_workflow_reachable (ms : List PreExistingMember) :
    Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (ms.map PreExistingMember.goal))
      (.intake (ms.map PreExistingMember.toWorkflowMember)) := by
  simpa [WorkflowProgress.initial, List.map_map, Function.comp_def] using
    (intake_admit_path ms).lift WorkflowProgress.Board.intake WorkflowProgress.Step.member

/-- Top-level D1 composed theorem: from ANY finite roster of members holding
arbitrary `Dispatch.Inv`-valid pre-existing dispatches (all 6 phases, all 3
kinds, expired or unexpired, with or without `grant`) and arbitrary finite lists
of blocking proposals (`refuseBareMoveOfProposal`), there exists a finite
authorized path that:
1. Cleans every member's pre-existing dispatch and blocking proposals through
   real `Machines.Dispatch`, `Machines.ServerProposal`, and
   `Machines.ServerRequest` steps (delivering every `.deliver` member unbound
   and ready for `JointReviewReworkOps.FixDispatchAvailable`);
2. Enters `WorkflowProgress` and reaches terminal authorized outcomes matching
   the exact original `Goal` vector (both `≤ 256` and `> 256` via paged upload). -/
theorem preexisting_intake_reaches_authorized_outcomes
    (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ msClean t,
      Path (PreExistingStep dpParams rqParams) (.intake ms) (.intake msClean) ∧
      (∀ m ∈ msClean, m.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m.dp)) ∧
      (∀ m ∈ msClean, m.goal = .deliver →
        m.dp.round + 1 ≤ dpParams "maxRound" → 1 ≤ dpParams "maxEpoch" →
        ∀ facts memberCycle,
          JointReviewReworkOps.FixDispatchAvailable dpParams m.dp facts memberCycle m.col) ∧
      Path (PreExistingStep dpParams rqParams) (.intake msClean) t ∧
      boardOutcomes t = some (ms.map PreExistingMember.goal) := by
  obtain ⟨msClean, hCleanPath, hGoalsEq, hCleanAll⟩ := roster_can_clean dpParams rqParams ms hValid
  have hStepClean : Path (PreExistingStep dpParams rqParams) (.intake ms) (.intake msClean) :=
    hCleanPath.lift PreExistingBoard.intake PreExistingStep.cleanMember
  have hEnter : PreExistingStep dpParams rqParams (.intake msClean)
      (.workflow (.intake (msClean.map PreExistingMember.toWorkflowMember))) :=
    .enterWorkflow (fun m hm => (hCleanAll m hm).1)
  have hReach : Path (WorkflowProgress.Step true)
      (WorkflowProgress.initial (msClean.map PreExistingMember.goal))
      (.intake (msClean.map PreExistingMember.toWorkflowMember)) :=
    intake_to_workflow_reachable msClean
  obtain ⟨bFinal, hWfPath, hWfOut⟩ :=
    WorkflowProgress.paged_terminal_path (msClean.map PreExistingMember.goal) hReach
  have hLiftWf : Path (PreExistingStep dpParams rqParams)
      (.workflow (.intake (msClean.map PreExistingMember.toWorkflowMember)))
      (.workflow bFinal) :=
    hWfPath.lift PreExistingBoard.workflow PreExistingStep.workflowStep
  refine ⟨msClean, .workflow bFinal, hStepClean, hCleanAll, ?_, .cons hEnter hLiftWf, ?_⟩
  · intro m hm hDel hRmR hRmE facts memberCycle
    obtain ⟨⟨hCol, hM⟩, _⟩ := hCleanAll m hm
    simp only [hDel] at hM
    exact unbound_satisfies_fixDispatchAvailable hCol hM.1 hRmR hRmE
  · simpa [boardOutcomes, hGoalsEq] using hWfOut

/-- Direct bridge into `JointReviewReworkOps.rework_ops_can_finish`: after
pre-existing cleanup of a member roster, any admissible multi-batch rework and
delivery suffix on `JointReviewProgress.JointStep` finishes to the exact
preserved `Goal` vector. -/
theorem preexisting_cleanup_bridges_joint_rework
    (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev")
    (sMid : JointReviewProgress.JointState) (ops : List JointReviewReworkOps.ReworkOp)
    (mkEntry : ReviewAdvanceRounds.Batch → ReviewBatchClosure.Entry) (basis : String)
    (pages : List JointReviewProgress.DeliveryUploadPage) (o : ReviewedDelivery.Observation)
    (header : JointReviewProgress.UploadHeader) (actor : JointReviewProgress.UploadActor)
    (hSameGoals : JointReviewProgress.goals sMid = ms.map PreExistingMember.goal)
    (live : 0 < (ms.map PreExistingMember.goal).count .deliver)
    (hAdm : JointReviewReworkOps.OpsAdmissible
      (JointReviewReworkOps.ReworkReadyToClose mkEntry basis pages o header) ops sMid) :
    ∃ msClean t,
      Path (PreExistingStep dpParams rqParams) (.intake ms) (.intake msClean) ∧
      msClean.map PreExistingMember.goal = ms.map PreExistingMember.goal ∧
      (∀ m ∈ msClean, m.clean rqParams) ∧
      Path JointReviewProgress.JointStep sMid t ∧
      JointReviewProgress.outcomes t = some (ms.map PreExistingMember.goal) := by
  obtain ⟨msClean, hCleanPath, hGoalsEq, hCleanAll⟩ := roster_can_clean dpParams rqParams ms hValid
  obtain ⟨t, hJointPath, hJointOut⟩ :=
    JointReviewReworkOps.rework_ops_can_finish sMid ops mkEntry basis pages o header actor
      (by simpa [hSameGoals] using live) hAdm
  exact ⟨msClean, t, hCleanPath.lift PreExistingBoard.intake PreExistingStep.cleanMember,
    hGoalsEq, fun m hm => (hCleanAll m hm).1, hJointPath, by simpa [hSameGoals] using hJointOut⟩

/-- Non-vacuous mixed-member concrete witness covering 5 distinct pre-existing
states simultaneously:
0. `.deliver`: legacy bound `failed` (`Dispatch.Inv`)
1. `.deliver`: `accepted` `sync` in `working`
2. `.deliver`: `completed` `fix` in `review`
3. `.deliver`: unbound in `review` with 2 blocking proposals (1 `usable = false`
   invalid dispatch ID + 1 `usable = true` `open` fix proposal)
4. `.cancel`: `prepared` `wrapUp` with `grant = true`
All 5 preserve their original `Goal` vector and converge to terminal outcomes. -/
theorem witness_mixed_preexisting_roster_reaches_outcomes :
    let dpParams : Params := fun _ => 4
    let rqParams : Params := fun _ => 8
    let m0 : PreExistingMember :=
      ⟨.deliver, true, 1, 2, 1, ⟨1, 1, true, 5, 0, false, true, false, false, false⟩, []⟩
    let m1 : PreExistingMember :=
      ⟨.deliver, true, 0, 2, 1, ⟨1, 1, true, 3, 1, false, true, false, false, false⟩, []⟩
    let m2 : PreExistingMember :=
      ⟨.deliver, true, 1, 3, 1, ⟨1, 1, true, 4, 0, false, true, true, false, false⟩, []⟩
    let badProp : ProposalSlot := ⟨⟨1, 1, 1, true, 3⟩, 10, true, false, false⟩
    let goodProp : ProposalSlot := ⟨⟨1, 1, 1, true, 3⟩, 11, true, false, true⟩
    let m3 : PreExistingMember :=
      ⟨.deliver, true, 1, 3, 1, ⟨0, 0, false, 0, 0, false, false, false, false, false⟩, [badProp, goodProp]⟩
    let m4 : PreExistingMember :=
      ⟨.cancel, true, 1, 2, 1, ⟨1, 2, true, 1, 2, false, false, false, true, false⟩, []⟩
    let roster := [m0, m1, m2, m3, m4]
    bareMoveBlocked rqParams m3.inGroup m3.dp m3.reqs m3.cgen m3.cardRev = true ∧
    ∃ msClean t,
      Path (PreExistingStep dpParams rqParams) (.intake roster) (.intake msClean) ∧
      Path (PreExistingStep dpParams rqParams) (.intake msClean) t ∧
      boardOutcomes t = some [.deliver, .deliver, .deliver, .deliver, .cancel] := by
  let dpParams : Params := fun _ => 4
  let rqParams : Params := fun _ => 8
  let m0 : PreExistingMember :=
    ⟨.deliver, true, 1, 2, 1, ⟨1, 1, true, 5, 0, false, true, false, false, false⟩, []⟩
  let m1 : PreExistingMember :=
    ⟨.deliver, true, 0, 2, 1, ⟨1, 1, true, 3, 1, false, true, false, false, false⟩, []⟩
  let m2 : PreExistingMember :=
    ⟨.deliver, true, 1, 3, 1, ⟨1, 1, true, 4, 0, false, true, true, false, false⟩, []⟩
  let badProp : ProposalSlot := ⟨⟨1, 1, 1, true, 3⟩, 10, true, false, false⟩
  let goodProp : ProposalSlot := ⟨⟨1, 1, 1, true, 3⟩, 11, true, false, true⟩
  let m3 : PreExistingMember :=
    ⟨.deliver, true, 1, 3, 1, ⟨0, 0, false, 0, 0, false, false, false, false, false⟩, [badProp, goodProp]⟩
  let m4 : PreExistingMember :=
    ⟨.cancel, true, 1, 2, 1, ⟨1, 2, true, 1, 2, false, false, false, true, false⟩, []⟩
  have hBlk3 : bareMoveBlocked rqParams m3.inGroup m3.dp m3.reqs m3.cgen m3.cardRev = true := by
    decide
  have hValid : ∀ m ∈ [m0, m1, m2, m3, m4],
      Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, blocksBareMove rqParams m.reqs m.cgen m.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev" := by
    intro m hm
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl | rfl | rfl | rfl
    · exact ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [m0], by simp [m0], by simp [m0], by simp [m0], by simp [m0],
          by simp [m0], by simp [m0], by simp [m0], by simp [m0], by simp [m0], by simp [m0]⟩,
        by decide, fun _ h => by cases h⟩
    · exact ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [m1], by simp [m1], by simp [m1], by simp [m1], by simp [m1],
          by simp [m1], by simp [m1], by simp [m1], by simp [m1], by simp [m1], by simp [m1]⟩,
        by decide, fun _ h => by cases h⟩
    · exact ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [m2], by simp [m2], by simp [m2], by simp [m2], by simp [m2],
          by simp [m2], by simp [m2], by simp [m2], by simp [m2], by simp [m2], by simp [m2]⟩,
        by decide, fun _ h => by cases h⟩
    · refine ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [m3], by simp [m3], by simp [m3], by simp [m3], by simp [m3],
          by simp [m3], by simp [m3], by simp [m3], by simp [m3], by simp [m3], by simp [m3]⟩,
        by decide, ?_⟩
      intro q hq _
      simp only [m3, List.mem_cons, List.not_mem_nil, or_false] at hq
      rcases hq with rfl | rfl <;> decide
    · exact ⟨mk_dispatch_inv (by decide) (by decide) (by decide) (by decide)
        ⟨by simp [m4], by simp [m4], by simp [m4], by simp [m4], by simp [m4],
          by simp [m4], by simp [m4], by simp [m4], by simp [m4], by simp [m4], by simp [m4]⟩,
        by decide, fun _ h => by cases h⟩
  obtain ⟨msClean, t, hP1, _, _, hP2, hOut⟩ :=
    preexisting_intake_reaches_authorized_outcomes dpParams rqParams [m0, m1, m2, m3, m4] hValid
  exact ⟨hBlk3, msClean, t, hP1, hP2, hOut⟩

def audited : List Lean.Name :=
  PreExistingDispatchCleanup.audited ++ [
    ``proposalUnique_iff,
    ``blocking_proposal_refuses_bare_move,
    ``prepare_usable_proposal_unblocks_with_fence,
    ``reject_all_blocking_proposals_unblocks_bare_move,
    ``stale_or_expired_proposal_never_blocks,
    ``supersede_unblocks_proposal,
    ``completed_wrapup_proposal_settles_done,
    ``preExistingStep_preserves_goals,
    ``preexisting_intake_reaches_authorized_outcomes,
    ``preexisting_cleanup_bridges_joint_rework,
    ``witness_mixed_preexisting_roster_reaches_outcomes
  ]

end KanderFormal.Proofs.PreExistingDispatchProgress

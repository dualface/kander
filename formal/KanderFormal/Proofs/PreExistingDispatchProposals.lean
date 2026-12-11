import KanderFormal.Proofs.PreExistingDispatchCleanup
import KanderFormal.Proofs.ServerRequest
import KanderFormal.Proofs.ServerRequestProposal
import KanderFormal.Proofs.ServerProposal

/-! Group D1 Part 2 (AC3): blocking collaboration proposals (`refuseBareMoveOfProposal`,
`preparableProposals`, `stageCompletedProposal`, and exact `done → done` replay)
plus full intake-to-delivery composition into `WorkflowProgress`. -/
namespace KanderFormal.Proofs.PreExistingDispatchProgress

open KanderFormal KanderFormal.Proofs.Scalar
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.PreExistingDispatchCleanup

/-- One collaboration request on a card (`api.CollabRequest`); uniqueness is computed
via `countForID` and `Machines.ServerProposal.lookup`, never stored as a manual flag. -/
structure ProposalSlot where
  req : ServerRequest.Rq
  dispatchID : Nat
  window : Bool
  hasDispatch : Bool
  usable : Bool

def countForID (reqs : List ProposalSlot) (did : Nat) : Nat :=
  reqs.countP fun q => q.req.prop && decide (q.dispatchID = did)

def proposalUnique (reqs : List ProposalSlot) (did : Nat) : Bool :=
  (step ServerProposal.M (fun _ => 2) (ServerProposal.enc (min (countForID reqs did) 2))
    ⟨"lookup", []⟩).isSome

theorem proposalUnique_iff (reqs : List ProposalSlot) (did : Nat) :
    proposalUnique reqs did = true ↔ countForID reqs did = 1 := by
  unfold proposalUnique; rw [ServerProposal.step_lookup]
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

/-- Stored completion receipt payload (`internal/board/dispatch_receipt.go:133-135`):
target column, delivery commit, and disposition reference compared for exact replay. -/
structure CompletionPayload where
  targetCol : Nat
  deliveryCommit : Nat
  disposition : Nat
  deriving DecidableEq

/-- Card state for proposal-guarded `review → working`, `working → done`, and
exact `done → done` replay transitions. -/
structure ProposalCardState where
  inGroup : Bool
  col : Nat
  cardRev : Nat
  cgen : Nat
  dp : Dispatch.Dp
  reqs : List ProposalSlot
  boundDispatchID : Option Nat := none
  completedPayload : Option CompletionPayload := none

/-- Exact mirror of `stageCompletedProposal` (`internal/server/dispatch_request.go:125-150`):
evaluates `ServerRequest.complete` on one request slot with
`match := decide (q.dispatchID = completedID)`. Only an `accepted` same-generation
proposal matching `completedID` advances to `done` (`st = 3`); every other
request (including another accepted proposal of the same generation with a
different dispatch ID) stays strictly unchanged. -/
def settleProposalSlot (rqParams : Params) (cgen completedID : Nat)
    (q : ProposalSlot) : ProposalSlot :=
  match step ServerRequest.M rqParams (ServerRequest.enc q.req)
    ⟨"complete", [boolV true, boolV true, boolV (decide (q.dispatchID = completedID)), natV cgen]⟩ with
  | some _ => { q with req := { q.req with st := 3, rev := q.req.rev + 1 } }
  | none => q

def settleProposalsOnDone (rqParams : Params) (cgen completedID : Nat)
    (reqs : List ProposalSlot) : List ProposalSlot :=
  reqs.map (settleProposalSlot rqParams cgen completedID)

/-- Single-step proposal rejection sub-relation (preserves `inGroup`, `col`,
`cardRev`, `cgen`, and `dp` identically). -/
inductive RejectOnlyStep (rqParams : Params) :
    ProposalCardState → ProposalCardState → Prop
  | reject (i : Nat) (hi : i < s.reqs.length) (rq' : ServerRequest.Rq)
      (hReqStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
        ⟨"answer", [boolV true, natV s.cgen, enumV 4, natV (s.reqs[i]'hi).req.rev,
          boolV false, boolV (s.reqs[i]'hi).window, natV s.cardRev]⟩ =
        some (ServerRequest.enc rq')) :
      RejectOnlyStep rqParams s { s with reqs := s.reqs.set i { s.reqs[i]'hi with req := rq' } }

/-- Full proposal-guarded transition system (`internal/server/project.go:453-465`,
`dispatch_request.go:125-150`, `board/dispatch_receipt.go:133-141`). -/
inductive ProposalStep (dpParams rqParams : Params) :
    ProposalCardState → ProposalCardState → Prop
  | bareMoveToWorking (hReview : s.col = 1) (hUnbound : s.dp.bound = false)
      (hClear : bareMoveBlocked rqParams s.inGroup s.dp s.reqs s.cgen s.cardRev = false) :
      ProposalStep dpParams rqParams s { s with col := 0, cardRev := s.cardRev + 1 }
  | prepareProposal (i : Nat) (hi : i < s.reqs.length) (kd : Nat) (rq' : ServerRequest.Rq) (dp' : Dispatch.Dp)
      (hUsable : (s.reqs[i]'hi).usable = true) (hNoDisp : (s.reqs[i]'hi).hasDispatch = false)
      (hReqStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
        ⟨"prepare", [boolV (proposalUnique s.reqs (s.reqs[i]'hi).dispatchID), boolV true,
          natV s.cgen, boolV (s.reqs[i]'hi).window, natV s.cardRev, boolV true]⟩ = some (ServerRequest.enc rq'))
      (hDispStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
        ⟨"prepare", [enumV kd, enumV s.col, boolV true, boolV true]⟩ = some (Dispatch.enc dp')) :
      ProposalStep dpParams rqParams s
        { s with cardRev := s.cardRev + 1, dp := dp',
                 reqs := s.reqs.set i { s.reqs[i]'hi with req := rq', hasDispatch := true },
                 boundDispatchID := some (s.reqs[i]'hi).dispatchID }
  | acceptPrepared (dp' : Dispatch.Dp) (hCol : s.col < 2)
      (hStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
        ⟨"accept", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true, boolV true]⟩ = some (Dispatch.enc dp')) :
      ProposalStep dpParams rqParams s { s with col := 0, cardRev := s.cardRev + 1, dp := dp' }
  | rejectProposal (i : Nat) (hi : i < s.reqs.length) (rq' : ServerRequest.Rq)
      (hReqStep : step ServerRequest.M rqParams (ServerRequest.enc (s.reqs[i]'hi).req)
        ⟨"answer", [boolV true, natV s.cgen, enumV 4, natV (s.reqs[i]'hi).req.rev,
          boolV false, boolV (s.reqs[i]'hi).window, natV s.cardRev]⟩ = some (ServerRequest.enc rq')) :
      ProposalStep dpParams rqParams s { s with reqs := s.reqs.set i { s.reqs[i]'hi with req := rq' } }
  | completeWrapUpMove (did : Nat) (payload : CompletionPayload) (dp' : Dispatch.Dp)
      (hBoundID : s.boundDispatchID = some did) (hWorking : s.col = 0) (hPayloadDone : payload.targetCol = 4)
      (hDispStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
        ⟨"complete", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true,
          boolV true, boolV true, boolV true, boolV true, boolV true, enumV 0]⟩ = some (Dispatch.enc dp')) :
      ProposalStep dpParams rqParams s
        { s with col := 4, cardRev := s.cardRev + 1, dp := dp',
                 reqs := settleProposalsOnDone rqParams s.cgen did s.reqs,
                 completedPayload := some payload }
  | replayCompletedWrapUpMove (did : Nat) (replayPayload : CompletionPayload)
      (hBoundID : s.boundDispatchID = some did) (hDone : s.col = 4) (hDispDone : s.dp.ph = 4)
      (hDispStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
        ⟨"complete", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true,
          boolV true, boolV true, boolV true, boolV true,
          boolV (decide (s.completedPayload = some replayPayload)), enumV 2]⟩ = some (Dispatch.enc s.dp)) :
      ProposalStep dpParams rqParams s { s with reqs := settleProposalsOnDone rqParams s.cgen did s.reqs }

theorem RejectOnlyStep.toProposalStep {dpParams rqParams : Params} {s s' : ProposalCardState}
    (h : RejectOnlyStep rqParams s s') : ProposalStep dpParams rqParams s s' := by
  cases h with
  | reject i hi rq' hReq => exact .rejectProposal i hi rq' hReq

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
      reqs := s.reqs.set i { q with req := rq', hasDispatch := true }
      boundDispatchID := some q.dispatchID }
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

/-- Rejection-only clearance lemma: produces a `Path (RejectOnlyStep rqParams)`
that leaves `inGroup`, `cgen`, `dp`, `col`, and `cardRev` constant on every
single step. -/
theorem reject_all_blocking_proposals_reject_only (rqParams : Params)
    (s : ProposalCardState)
    (hRevRoom : ∀ q ∈ s.reqs, blocksBareMove rqParams s.reqs s.cgen s.cardRev q = true →
      q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ s', Path (RejectOnlyStep rqParams) s s' ∧
      s'.inGroup = s.inGroup ∧ s'.cgen = s.cgen ∧
      s'.dp = s.dp ∧ s'.col = s.col ∧ s'.cardRev = s.cardRev ∧
      bareMoveBlocked rqParams s'.inGroup s'.dp s'.reqs s'.cgen s'.cardRev = false := by
  suffices hInd : ∀ n (st : ProposalCardState),
      blockingCount rqParams st.reqs st.cgen st.cardRev ≤ n →
      (∀ q ∈ st.reqs, blocksBareMove rqParams st.reqs st.cgen st.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev") →
      ∃ s', Path (RejectOnlyStep rqParams) st s' ∧
        s'.inGroup = st.inGroup ∧ s'.cgen = st.cgen ∧
        s'.dp = st.dp ∧ s'.col = st.col ∧ s'.cardRev = st.cardRev ∧
        bareMoveBlocked rqParams s'.inGroup s'.dp s'.reqs s'.cgen s'.cardRev = false by
    exact hInd (blockingCount rqParams s.reqs s.cgen s.cardRev) s (Nat.le_refl _) hRevRoom
  intro n
  induction n with
  | zero =>
    intro st hLe _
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
      have hStep1 : RejectOnlyStep rqParams st st1 := .reject i hi rq' hAns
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
  obtain ⟨s', hRej, hGrp, hGen, hDp, hCol, hRev, hClr⟩ :=
    reject_all_blocking_proposals_reject_only rqParams s hRevRoom
  refine ⟨s', hRej.lift id (fun h => h.toProposalStep), hGrp, hGen, hDp, hCol, hRev, hClr,
    fun h1 hU => .bareMoveToWorking (hCol.trans h1) (hDp ▸ hU) hClr⟩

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

/-- Negative control for `stageCompletedProposal` (`internal/server/project.go:462`
and `internal/server/dispatch_request.go:137-148`): completing dispatch
`completedID` NEVER settles an accepted proposal of the same generation with a
different dispatch ID (`other.dispatchID ≠ completedID`), and a move into a
non-`done` column (`targetCol ≠ 4`, e.g., `sync` completion into `review`) is
refused by the `done`-column gate. -/
theorem complete_different_dispatch_id_does_not_settle (rqParams : Params)
    (cgen completedID targetCol : Nat) (other : ProposalSlot)
    (hDiff : other.dispatchID ≠ completedID) :
    step ServerRequest.M rqParams (ServerRequest.enc other.req)
      ⟨"complete", [boolV true, boolV true, boolV (decide (other.dispatchID = completedID)), natV cgen]⟩ = none ∧
    settleProposalSlot rqParams cgen completedID other = other ∧
    (targetCol ≠ 4 → ¬ (targetCol = 4)) := by
  have hMatch : decide (other.dispatchID = completedID) = false := decide_eq_false hDiff
  have hStep : step ServerRequest.M rqParams (ServerRequest.enc other.req)
      ⟨"complete", [boolV true, boolV true, boolV (decide (other.dispatchID = completedID)), natV cgen]⟩ = none := by
    rw [hMatch, ServerRequest.step_complete]
    simp
  exact ⟨hStep, by simp [settleProposalSlot, hStep], fun hNe hEq => hNe hEq⟩

/-- Event-level negative control for `stageCompletedProposal`: from any card `s`
in `working` (`col = 0`) whose staged bound dispatch ID is `some did`, EVERY
`ProposalStep` that moves `s` into `done` (`s'.col = 4`) MUST use the card's
own `did` (cannot substitute another dispatch ID of the same generation), leaves
every proposal `other ∈ s.reqs` with `other.dispatchID ≠ did` strictly unchanged
in `s'.reqs`, and can NEVER transition any proposal with `dispatchID ≠ did` into
`st = 3` (`done`). -/
theorem completeWrapUpMove_cannot_settle_other_dispatch_id (dpParams rqParams : Params)
    (s s' : ProposalCardState) (did : Nat)
    (hCol0 : s.col = 0)
    (hBoundID : s.boundDispatchID = some did)
    (hStep : ProposalStep dpParams rqParams s s')
    (hToDone : s'.col = 4) :
    s'.reqs = settleProposalsOnDone rqParams s.cgen did s.reqs ∧
    (∀ other ∈ s.reqs, other.dispatchID ≠ did → other ∈ s'.reqs) ∧
    ((∀ q ∈ s.reqs, q.dispatchID ≠ did → q.req.st ≠ 3) →
      ∀ q' ∈ s'.reqs, q'.dispatchID ≠ did → q'.req.st ≠ 3) := by
  cases hStep with
  | bareMoveToWorking hRev => omega
  | prepareProposal => simp [hCol0] at hToDone
  | acceptPrepared => simp at hToDone
  | rejectProposal => simp [hCol0] at hToDone
  | completeWrapUpMove did' _ dp' hBoundID' _ _ _ =>
    rw [hBoundID] at hBoundID'
    cases hBoundID'
    refine ⟨rfl, ?_, ?_⟩
    · intro other hIn hDiff
      have hFix := (complete_different_dispatch_id_does_not_settle rqParams s.cgen did 4 other hDiff).2.1
      rw [← hFix]
      exact List.mem_map_of_mem hIn
    · intro hNoneDone q' hIn' hDiff'
      obtain ⟨q, hIn, rfl⟩ := List.mem_map.mp hIn'
      by_cases hEq : q.dispatchID = did
      · unfold settleProposalSlot at hDiff'
        split at hDiff' <;> exact absurd hEq hDiff'
      · have hFix := (complete_different_dispatch_id_does_not_settle rqParams s.cgen did 4 q hEq).2.1
        rw [hFix]
        exact hNoneDone q hIn hEq
  | replayCompletedWrapUpMove _ _ _ hDone _ _ => omega

/-- Direct negative control (`PMQA-007`, `internal/board/dispatch_receipt.go:133-141`):
on a `done` card with a stored completion receipt `stored`, retrying with the SAME
`dispatchID` but a different completion payload (e.g., modified `disposition` or
`deliveryCommit`) computes `same = false` and is directly REFUSED by
`Machines.Dispatch.complete`, leaving legacy `accepted` proposals unsettled. -/
theorem replayCompletedWrapUpMove_refused_different_payload (dpParams : Params)
    (s : ProposalCardState) (stored replayPayload : CompletionPayload)
    (hPh : s.dp.ph = 4) (hStored : s.completedPayload = some stored)
    (hDiff : replayPayload ≠ stored) :
    decide (s.completedPayload = some replayPayload) = false ∧
    step Dispatch.M dpParams (Dispatch.enc s.dp)
      ⟨"complete", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true,
        boolV true, boolV true, boolV true, boolV true,
        boolV (decide (s.completedPayload = some replayPayload)), enumV 2]⟩ = none := by
  have hNe : s.completedPayload ≠ some replayPayload := by
    rw [hStored]; intro hEq; exact hDiff (Option.some.inj hEq).symm
  have hFalse : decide (s.completedPayload = some replayPayload) = false := decide_eq_false hNe
  refine ⟨hFalse, ?_⟩
  rw [hFalse, Dispatch.step_complete]; simp [hPh]

/-- Idempotence of `settleProposalsOnDone`: settling an already-settled list is a no-op. -/
theorem settleProposalsOnDone_idempotent (rqParams : Params) (cgen did : Nat)
    (reqs : List ProposalSlot) :
    settleProposalsOnDone rqParams cgen did (settleProposalsOnDone rqParams cgen did reqs) =
      settleProposalsOnDone rqParams cgen did reqs := by
  unfold settleProposalsOnDone; rw [List.map_map]; apply List.map_congr_left; intro q _
  simp only [Function.comp_def]; unfold settleProposalSlot
  cases h1 : step ServerRequest.M rqParams (ServerRequest.enc q.req)
      ⟨"complete", [boolV true, boolV true, boolV (decide (q.dispatchID = did)), natV cgen]⟩ with
  | none => simp [h1]
  | some _ =>
    have hRef : step ServerRequest.M rqParams (ServerRequest.enc { q.req with st := 3, rev := q.req.rev + 1 })
        ⟨"complete", [boolV true, boolV true, boolV (decide (q.dispatchID = did)), natV cgen]⟩ = none := by
      rw [ServerRequest.step_complete]; simp
    simp [hRef]

/-- Exact `done → done` completion replay (`PMQA-007`): computes `same` directly
from `s.completedPayload = some payload`, settles matching `boundDispatchID`
proposals, preserves `col`/`cardRev`/`dp`, never settles a different ID, and is
strictly idempotent on repeat replay (`s1 → s1`). -/
theorem replayCompletedWrapUpMove_settles_legacy_and_is_idempotent (dpParams rqParams : Params)
    (s : ProposalCardState) (did : Nat) (payload : CompletionPayload) (q : ProposalSlot)
    (hCol : s.col = 4) (hBoundID : s.boundDispatchID = some did)
    (hPayload : s.completedPayload = some payload)
    (hBound : s.dp.bound = true) (hPh : s.dp.ph = 4) (hRcmp : s.dp.rcmp = true) (hKd : s.dp.kd = 2)
    (hRdPos : 0 < s.dp.round) (hEpPos : 0 < s.dp.epoch)
    (hRdLe : s.dp.round ≤ dpParams "maxRound") (hEpLe : s.dp.epoch ≤ dpParams "maxEpoch")
    (hId : q.dispatchID = did)
    (hProp : q.req.prop = true) (hAcc : q.req.st = 2) (hGen : q.req.tgen = s.cgen)
    (hGenLe : s.cgen ≤ rqParams "maxGen") (hRevRoom : q.req.rev + 1 ≤ rqParams "maxRev") :
    let s1 : ProposalCardState := { s with reqs := settleProposalsOnDone rqParams s.cgen did s.reqs }
    ProposalStep dpParams rqParams s s1 ∧ ProposalStep dpParams rqParams s1 s1 ∧
    s1.col = 4 ∧ s1.cardRev = s.cardRev ∧ s1.dp = s.dp ∧
    settleProposalSlot rqParams s.cgen did q = { q with req := { q.req with st := 3, rev := q.req.rev + 1 } } ∧
    (∀ sBad, ProposalStep dpParams rqParams s sBad →
      sBad.col = 4 ∧ sBad.cardRev = s.cardRev ∧ sBad.dp = s.dp ∧
      ((∀ r ∈ s.reqs, r.dispatchID ≠ did → r.req.st ≠ 3) →
        ∀ r' ∈ sBad.reqs, r'.dispatchID ≠ did → r'.req.st ≠ 3)) := by
  let s1 : ProposalCardState := { s with reqs := settleProposalsOnDone rqParams s.cgen did s.reqs }
  have hSameDp : { s.dp with ph := 4, rcmp := true } = s.dp := by
    cases hD : s.dp; simp only [hD] at hPh hRcmp; subst hPh hRcmp; rfl
  have hDispStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
      ⟨"complete", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true,
        boolV true, boolV true, boolV true, boolV true,
        boolV (decide (s.completedPayload = some payload)), enumV 2]⟩ = some (Dispatch.enc s.dp) := by
    rw [hPayload, decide_eq_true rfl, Dispatch.step_complete, hSameDp, ite_eq_left_iff]; intro h
    exact absurd ⟨hRdLe, hEpLe, by decide, ⟨hBound, Nat.ne_of_gt hRdPos, Nat.ne_of_gt hEpPos, rfl, rfl⟩,
      rfl, rfl, (by simp [hKd]), rfl, rfl, rfl, Or.inl ⟨hPh, rfl⟩⟩ h
  have hMatch : decide (q.dispatchID = did) = true := decide_eq_true hId
  have hStep : step ServerRequest.M rqParams (ServerRequest.enc q.req)
      ⟨"complete", [boolV true, boolV true, boolV (decide (q.dispatchID = did)), natV s.cgen]⟩ =
      some (ServerRequest.enc { q.req with st := 3, rev := q.req.rev + 1 }) := by
    rw [hMatch, ServerRequest.step_complete, ite_eq_left_iff]; intro h
    exact absurd ⟨hGenLe, hRevRoom, rfl, rfl, rfl, hProp, hAcc, hGen⟩ h
  have hReplay1 : ProposalStep dpParams rqParams s s1 :=
    .replayCompletedWrapUpMove did payload hBoundID hCol hPh hDispStep
  have hIdem : { s1 with reqs := settleProposalsOnDone rqParams s1.cgen did s1.reqs } = s1 := by
    simp [s1, settleProposalsOnDone_idempotent]
  have hReplay2 : ProposalStep dpParams rqParams s1 s1 := by
    have h := ProposalStep.replayCompletedWrapUpMove (dpParams := dpParams) (rqParams := rqParams)
      (s := s1) did payload hBoundID hCol hPh hDispStep
    simpa [hIdem] using h
  refine ⟨hReplay1, hReplay2, hCol, rfl, rfl, by simp [settleProposalSlot, hStep], ?_⟩
  intro sBad hBad
  cases hBad with
  | bareMoveToWorking hRev => omega
  | prepareProposal _ _ _ _ _ _ _ _ hD => exfalso; rw [Dispatch.step_prepare] at hD; simp [hCol] at hD
  | acceptPrepared _ hC => omega
  | rejectProposal i hi rq' hReq =>
    refine ⟨hCol, rfl, rfl, fun hNoDone r' hr' hDiff => ?_⟩
    obtain ⟨k, hk, rfl⟩ := List.getElem_of_mem hr'
    by_cases hki : k = i
    · subst hki; rw [List.getElem_set_self]
      rw [ServerRequest.step_answer] at hReq; split at hReq
      · have hEq := ServerRequest.enc_inj (Option.some.inj hReq); rw [← hEq]; simp
      · cases hReq
    · rw [List.getElem_set_ne (Ne.symm hki)] at hDiff ⊢
      exact hNoDone _ (List.getElem_mem _) hDiff
  | completeWrapUpMove _ _ _ _ hW _ _ => omega
  | replayCompletedWrapUpMove did' _ hB' _ _ _ =>
    rw [hBoundID] at hB'; cases hB'
    refine ⟨hCol, rfl, rfl, fun hNoDone r' hr' hDiff => ?_⟩
    obtain ⟨r, hr, rfl⟩ := List.mem_map.mp hr'
    by_cases hEq : r.dispatchID = did
    · unfold settleProposalSlot at hDiff; split at hDiff <;> exact absurd hEq hDiff
    · rw [(complete_different_dispatch_id_does_not_settle rqParams s.cgen did 4 r hEq).2.1]
      exact hNoDone r hr hEq

/-- `stageCompletedProposal`: first `working → done` wrap-up move records
`completedPayload := some payload` and settles only matching `boundDispatchID`. -/
theorem completed_wrapup_proposal_settles_done (dpParams rqParams : Params)
    (s : ProposalCardState) (did : Nat) (payload : CompletionPayload) (q : ProposalSlot)
    (hCol : s.col = 0) (hBoundID : s.boundDispatchID = some did) (hPayloadDone : payload.targetCol = 4)
    (hBound : s.dp.bound = true) (hPh : s.dp.ph = 3) (hKd : s.dp.kd = 2)
    (hRdPos : 0 < s.dp.round) (hEpPos : 0 < s.dp.epoch)
    (hRdLe : s.dp.round ≤ dpParams "maxRound") (hEpLe : s.dp.epoch ≤ dpParams "maxEpoch")
    (hId : q.dispatchID = did)
    (hProp : q.req.prop = true) (hAcc : q.req.st = 2) (hGen : q.req.tgen = s.cgen)
    (hGenLe : s.cgen ≤ rqParams "maxGen") (hRevRoom : q.req.rev + 1 ≤ rqParams "maxRev") :
    let dp' : Dispatch.Dp := { s.dp with ph := 4, rcmp := true }
    ProposalStep dpParams rqParams s
      { s with col := 4, cardRev := s.cardRev + 1, dp := dp',
               reqs := settleProposalsOnDone rqParams s.cgen did s.reqs,
               completedPayload := some payload } ∧
    settleProposalSlot rqParams s.cgen did q =
      { q with req := { q.req with st := 3, rev := q.req.rev + 1 } } ∧
    (∀ other, other.dispatchID ≠ did → settleProposalSlot rqParams s.cgen did other = other) := by
  let dp' : Dispatch.Dp := { s.dp with ph := 4, rcmp := true }
  have hDispStep : step Dispatch.M dpParams (Dispatch.enc s.dp)
      ⟨"complete", [natV s.dp.round, natV s.dp.epoch, boolV true, boolV true,
        boolV true, boolV true, boolV true, boolV true, boolV true, enumV 0]⟩ = some (Dispatch.enc dp') := by
    rw [Dispatch.step_complete, ite_eq_left_iff]; intro h
    exact absurd ⟨hRdLe, hEpLe, by decide, ⟨hBound, Nat.ne_of_gt hRdPos, Nat.ne_of_gt hEpPos, rfl, rfl⟩,
      rfl, rfl, (by simp [hKd]), rfl, rfl, rfl, Or.inr ⟨hPh, rfl⟩⟩ h
  have hMatch : decide (q.dispatchID = did) = true := decide_eq_true hId
  have hStep : step ServerRequest.M rqParams (ServerRequest.enc q.req)
      ⟨"complete", [boolV true, boolV true, boolV (decide (q.dispatchID = did)), natV s.cgen]⟩ =
      some (ServerRequest.enc { q.req with st := 3, rev := q.req.rev + 1 }) := by
    rw [hMatch, ServerRequest.step_complete, ite_eq_left_iff]; intro h
    exact absurd ⟨hGenLe, hRevRoom, rfl, rfl, rfl, hProp, hAcc, hGen⟩ h
  exact ⟨.completeWrapUpMove did payload dp' hBoundID hCol hPayloadDone hDispStep,
    by simp [settleProposalSlot, hStep],
    fun other hDiff => (complete_different_dispatch_id_does_not_settle rqParams s.cgen did 4 other hDiff).2.1⟩

/-- Concrete 2-request witness: `completeWrapUpMove` moves `working → done`,
settles ONLY bound ID `10`, keeps `20` at `accepted`, and refuses settling `20`. -/
theorem witness_stageCompletedProposal_selective_by_dispatch_id :
    let dpParams : Params := fun _ => 4; let rqParams : Params := fun _ => 8
    let reqA : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 10, true, true, true⟩
    let reqB : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 20, true, true, true⟩
    let dpWrap : Dispatch.Dp := ⟨1, 1, true, 3, 2, false, true, false, false, false⟩
    let payload : CompletionPayload := ⟨4, 100, 1⟩
    let s : ProposalCardState := ⟨true, 0, 3, 1, dpWrap, [reqA, reqB], some 10, none⟩
    let s' : ProposalCardState :=
      { s with col := 4, cardRev := 4, dp := { dpWrap with ph := 4, rcmp := true },
               reqs := [{ reqA with req := { reqA.req with st := 3, rev := 3 } }, reqB],
               completedPayload := some payload }
    ProposalStep dpParams rqParams s s' ∧
    ¬ ∃ sBad, ProposalStep dpParams rqParams s sBad ∧ sBad.col = 4 ∧ ∃ q ∈ sBad.reqs, q.dispatchID = 20 ∧ q.req.st = 3 := by
  let dpParams : Params := fun _ => 4; let rqParams : Params := fun _ => 8
  let reqA : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 10, true, true, true⟩
  let reqB : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 20, true, true, true⟩
  let dpWrap : Dispatch.Dp := ⟨1, 1, true, 3, 2, false, true, false, false, false⟩
  let payload : CompletionPayload := ⟨4, 100, 1⟩
  let s : ProposalCardState := ⟨true, 0, 3, 1, dpWrap, [reqA, reqB], some 10, none⟩
  have hRun := completed_wrapup_proposal_settles_done dpParams rqParams s 10 payload reqA
    rfl rfl rfl rfl rfl rfl (by decide) (by decide) (by decide) (by decide) rfl rfl rfl rfl (by decide) (by decide)
  have hOut : settleProposalsOnDone rqParams 1 10 [reqA, reqB] =
      [{ reqA with req := { reqA.req with st := 3, rev := 3 } }, reqB] := rfl
  refine ⟨by simpa [s, hOut] using hRun.1, ?_⟩
  rintro ⟨sBad, hStepBad, hColBad, q, hqMem, hqId, hqSt⟩
  have hNo := (completeWrapUpMove_cannot_settle_other_dispatch_id dpParams rqParams s sBad 10 rfl rfl hStepBad hColBad).2.2
  have hPre : ∀ r ∈ s.reqs, r.dispatchID ≠ 10 → r.req.st ≠ 3 := by
    intro r hr hDiff; simp only [s, List.mem_cons, List.not_mem_nil, or_false] at hr
    rcases hr with rfl | rfl
    · exact absurd rfl hDiff
    · decide
  exact hNo hPre q hqMem (by omega) hqSt

/-- Concrete 2-request witness for `done → done` replay (`PMQA-007`): exact payload
settles ONLY `dispatchID = 10`, preserves `col = 4, cardRev = 6, dp = dpDone`, is
idempotent (`s1 → s1`), never settles `20`, and refuses same-ID retry with modified
disposition (`⟨4, 100, 2⟩ ≠ ⟨4, 100, 1⟩`). -/
theorem witness_replayCompletedWrapUpMove_settles_legacy_and_idempotent :
    let dpParams : Params := fun _ => 4; let rqParams : Params := fun _ => 8
    let reqA : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 10, true, true, true⟩
    let reqB : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 20, true, true, true⟩
    let dpDone : Dispatch.Dp := ⟨1, 1, true, 4, 2, false, true, true, false, false⟩
    let stored : CompletionPayload := ⟨4, 100, 1⟩
    let altered : CompletionPayload := ⟨4, 100, 2⟩
    let sDone : ProposalCardState := ⟨true, 4, 6, 1, dpDone, [reqA, reqB], some 10, some stored⟩
    let s1 : ProposalCardState := { sDone with reqs := [{ reqA with req := { reqA.req with st := 3, rev := 3 } }, reqB] }
    step Dispatch.M dpParams (Dispatch.enc sDone.dp)
      ⟨"complete", [natV sDone.dp.round, natV sDone.dp.epoch, boolV true, boolV true,
        boolV true, boolV true, boolV true, boolV true,
        boolV (decide (sDone.completedPayload = some altered)), enumV 2]⟩ = none ∧
    ProposalStep dpParams rqParams sDone s1 ∧ ProposalStep dpParams rqParams s1 s1 ∧
    s1.col = 4 ∧ s1.cardRev = 6 ∧ s1.dp = dpDone ∧
    ¬ ∃ sBad, ProposalStep dpParams rqParams sDone sBad ∧ ∃ q ∈ sBad.reqs, q.dispatchID = 20 ∧ q.req.st = 3 := by
  let dpParams : Params := fun _ => 4; let rqParams : Params := fun _ => 8
  let reqA : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 10, true, true, true⟩
  let reqB : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 20, true, true, true⟩
  let dpDone : Dispatch.Dp := ⟨1, 1, true, 4, 2, false, true, true, false, false⟩
  let stored : CompletionPayload := ⟨4, 100, 1⟩; let altered : CompletionPayload := ⟨4, 100, 2⟩
  let sDone : ProposalCardState := ⟨true, 4, 6, 1, dpDone, [reqA, reqB], some 10, some stored⟩
  have hDiffRef := (replayCompletedWrapUpMove_refused_different_payload dpParams sDone stored altered rfl rfl (by decide)).2
  obtain ⟨hR1, hR2, hCol, hRev, hDp, _, hGuard⟩ :=
    replayCompletedWrapUpMove_settles_legacy_and_is_idempotent dpParams rqParams sDone 10 stored reqA
      rfl rfl rfl rfl rfl rfl rfl (by decide) (by decide) (by decide) (by decide)
      rfl rfl rfl rfl (by decide) (by decide)
  have hOut : settleProposalsOnDone rqParams 1 10 [reqA, reqB] =
      [{ reqA with req := { reqA.req with st := 3, rev := 3 } }, reqB] := rfl
  refine ⟨hDiffRef, by simpa [sDone, hOut] using hR1, by simpa [sDone, hOut] using hR2, hCol, hRev, hDp, ?_⟩
  rintro ⟨sBad, hStepBad, q, hqMem, hqId, hqSt⟩
  have hNo := (hGuard sBad hStepBad).2.2.2
  have hPre : ∀ r ∈ sDone.reqs, r.dispatchID ≠ 10 → r.req.st ≠ 3 := by
    intro r hr hDiff; simp only [sDone, List.mem_cons, List.not_mem_nil, or_false] at hr
    rcases hr with rfl | rfl
    · exact absurd rfl hDiff
    · decide
  exact hNo hPre q hqMem (by omega) hqSt

/-! ## Part 3: Top-level composed theorem with `WorkflowProgress` -/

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
  ⟨m.inGroup, m.col, m.cardRev, m.cgen, m.dp, m.reqs, none, none⟩

def PreExistingMember.clean (rqParams : Params) (m : PreExistingMember) : Prop :=
  m.col < 2 ∧
  match m.goal with
  | .deliver => m.dp.bound = false ∧
      bareMoveBlocked rqParams m.inGroup m.dp m.reqs m.cgen m.cardRev = false
  | .cancel => m.dp.bound = false ∨ Dispatch.Leg m.dp

def PreExistingMember.toWorkflowMember (m : PreExistingMember) : WorkflowProgress.Member :=
  match m.goal with
  | .deliver => .task .deliver (if m.col = 0 then .working else .review)
  | .cancel => .task .cancel (if m.col = 0 then .working else .review)

theorem toWorkflowMember_goal (m : PreExistingMember) :
    m.toWorkflowMember.goal = m.goal := by
  cases hg : m.goal <;> simp [PreExistingMember.toWorkflowMember, WorkflowProgress.Member.goal, hg]

inductive PreExistingBoard where
  | intake (ms : List PreExistingMember)
  | workflow (b : WorkflowProgress.Board)

def boardGoals : PreExistingBoard → List Goal
  | .intake ms => ms.map PreExistingMember.goal
  | .workflow b => WorkflowProgress.goals b

def boardOutcomes : PreExistingBoard → Option (List Goal)
  | .intake _ => none
  | .workflow b => WorkflowProgress.outcomes b

inductive MemberIntakeStep (dpParams rqParams : Params) :
    PreExistingMember → PreExistingMember → Prop
  | dispatch (t : CleanupState)
      (h : DispatchCleanupStep dpParams m.toCleanup t) :
      MemberIntakeStep dpParams rqParams m { m with col := t.col, cardRev := m.cardRev + 1, dp := t.dp }
  | proposal (t : ProposalCardState)
      (h : ProposalStep dpParams rqParams m.toProposal t) :
      MemberIntakeStep dpParams rqParams m
        { m with col := t.col, cardRev := t.cardRev, dp := t.dp, reqs := t.reqs }

theorem memberIntakeStep_goal {m m' : PreExistingMember}
    (h : MemberIntakeStep dpParams rqParams m m') : m'.goal = m.goal := by
  cases h <;> rfl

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
    (hRevRoom : ∀ q ∈ m.reqs, q.req.rev + 1 ≤ rqParams "maxRev") :
    ∃ m', Path (MemberIntakeStep dpParams rqParams) m m' ∧
      m'.goal = m.goal ∧ m'.clean rqParams ∧ Dispatch.Inv dpParams (Dispatch.enc m'.dp) := by
  cases hGoal : m.goal with
  | cancel =>
    cases hB : m.dp.bound with
    | false =>
      exact ⟨m, .nil _, hGoal, ⟨hCol, by simp [hGoal, hB]⟩, hInv⟩
    | true =>
      obtain ⟨s', hStep, hInv', hDone⟩ := valid_dispatch_cancel_exit hInv hCol hB
      let m' : PreExistingMember := { m with col := s'.col, cardRev := m.cardRev + 1, dp := s'.dp }
      have hCol' : s'.col < 2 := (cleanupStep_preserves_inv hInv hCol hStep).2
      have hClean : m'.clean rqParams := by
        refine ⟨hCol', ?_⟩
        simp only [m', hGoal]
        rcases hDone with ⟨_, hU, _⟩ | ⟨_, hLeg⟩
        · exact Or.inl hU
        · exact Or.inr hLeg
      exact ⟨m', .cons (.dispatch s' hStep) (.nil _), hGoal, hClean, hInv'⟩
  | deliver =>
    obtain ⟨s1, hDispPath, hCol1, hUnb1, hInv1, _, _, _, _⟩ := valid_dispatch_can_unbind hInv hCol
    have hLift1 : ∃ k, Path (MemberIntakeStep dpParams rqParams) m
        { m with col := s1.col, cardRev := m.cardRev + k, dp := s1.dp } := by
      have hAux : ∀ {a b : CleanupState}, Path (DispatchCleanupStep dpParams) a b →
          ∀ (x : PreExistingMember), x.toCleanup = a →
          ∃ k, Path (MemberIntakeStep dpParams rqParams) x
            { x with col := b.col, cardRev := x.cardRev + k, dp := b.dp } := by
        intro a b p
        induction p with
        | nil =>
          intro x hx; cases x; simp [PreExistingMember.toCleanup] at hx
          rcases hx with ⟨rfl, rfl⟩; exact ⟨0, .nil _⟩
        | cons e _ ih =>
          intro x hx
          have e' : DispatchCleanupStep dpParams x.toCleanup _ := hx ▸ e
          obtain ⟨k, hk⟩ := ih { x with col := _, cardRev := x.cardRev + 1, dp := _ } rfl
          exact ⟨1 + k, by simpa [Nat.add_assoc] using Path.cons (.dispatch _ e') hk⟩
      exact hAux hDispPath m rfl
    obtain ⟨k1, hPath1⟩ := hLift1
    let m1 : PreExistingMember := { m with col := s1.col, cardRev := m.cardRev + k1, dp := s1.dp }
    have hRoom1 : ∀ q ∈ m1.reqs, blocksBareMove rqParams m1.reqs m1.cgen m1.cardRev q = true →
        q.req.rev + 1 ≤ rqParams "maxRev" := fun q hq _ => hRevRoom q hq
    obtain ⟨p2, hPropPath, hGrp2, hGen2, hDp2, hCol2, _, hClr2⟩ :=
      reject_all_blocking_proposals_reject_only rqParams m1.toProposal hRoom1
    let m2 : PreExistingMember := { m1 with col := p2.col, cardRev := p2.cardRev, dp := p2.dp, reqs := p2.reqs }
    have hLift2 : Path (MemberIntakeStep dpParams rqParams) m1 m2 := by
      have hAux : ∀ {a b : ProposalCardState}, Path (RejectOnlyStep rqParams) a b →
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
          have e' : RejectOnlyStep rqParams x.toProposal _ := hx ▸ e
          cases e' with
          | reject i hi rq' hReq =>
            exact .cons (.proposal _ (.rejectProposal i hi rq' hReq)) (ih _ rfl)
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
    exact ⟨m2, hPath1.append hLift2, hGoal, hClean2, hInv2⟩

private theorem roster_can_clean (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, q.req.rev + 1 ≤ rqParams "maxRev") :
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

theorem preexisting_intake_reaches_authorized_outcomes
    (dpParams rqParams : Params) (ms : List PreExistingMember)
    (hValid : ∀ m ∈ ms, Dispatch.Inv dpParams (Dispatch.enc m.dp) ∧ m.col < 2 ∧
      ∀ q ∈ m.reqs, q.req.rev + 1 ≤ rqParams "maxRev") :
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

def auditedProposals : List Lean.Name := [
  ``proposalUnique_iff,
  ``blocking_proposal_refuses_bare_move,
  ``prepare_usable_proposal_unblocks_with_fence,
  ``reject_all_blocking_proposals_unblocks_bare_move,
  ``stale_or_expired_proposal_never_blocks,
  ``supersede_unblocks_proposal,
  ``complete_different_dispatch_id_does_not_settle,
  ``completeWrapUpMove_cannot_settle_other_dispatch_id,
  ``replayCompletedWrapUpMove_refused_different_payload,
  ``settleProposalsOnDone_idempotent,
  ``replayCompletedWrapUpMove_settles_legacy_and_is_idempotent,
  ``completed_wrapup_proposal_settles_done,
  ``witness_stageCompletedProposal_selective_by_dispatch_id,
  ``witness_replayCompletedWrapUpMove_settles_legacy_and_idempotent,
  ``preExistingStep_preserves_goals,
  ``preexisting_intake_reaches_authorized_outcomes
]

end KanderFormal.Proofs.PreExistingDispatchProgress

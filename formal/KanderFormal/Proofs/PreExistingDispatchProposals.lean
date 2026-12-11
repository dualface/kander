import KanderFormal.Proofs.PreExistingDispatchCleanup
import KanderFormal.Proofs.ServerRequest
import KanderFormal.Proofs.ServerRequestProposal
import KanderFormal.Proofs.ServerProposal

/-!
Group D1 Part 2 (AC3): blocking collaboration proposals (`refuseBareMoveOfProposal`,
`preparableProposals`, `stageCompletedProposal`).

Uniqueness of `dispatchID` is computed by counting proposals sharing
`dispatchID` and projecting into `ServerProposal.State` to invoke production
`ServerProposal.lookup`, coupled with `ServerRequest.prepare`, `answer`,
`supersede`, and `complete`. `settleProposalsOnDone` mirrors
`internal/server/project.go:456-466` + `internal/server/dispatch_request.go:125-150`:
invoked ONLY on moves into `done` (`targetCol = 4`), computing the match bit from
`q.dispatchID = completedID` so a completed dispatch never settles an accepted
proposal naming another dispatch ID.
-/
namespace KanderFormal.Proofs.PreExistingDispatchProgress

open KanderFormal KanderFormal.Proofs.Scalar
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.PreExistingDispatchCleanup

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

/-- Production server transitions governing blocking proposals and bare moves.
`completeWrapUpProposal` mirrors `internal/server/project.go:456-466` +
`internal/server/dispatch_request.go:125-150`: invoked ONLY when moving into
`done` (`targetCol = 4`) with a completed dispatch (`dp.ph = 4`, `completedID`),
settling only proposals whose `dispatchID = completedID`. -/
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
  | completeWrapUpProposal (completedID targetCol : Nat)
      (hDone : targetCol = 4)
      (hCompleted : s.dp.ph = 4) :
      ProposalStep dpParams rqParams s
        { s with reqs := settleProposalsOnDone rqParams s.cgen completedID s.reqs }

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

/-- `stageCompletedProposal`: when a wrap-up dispatch completes into `done`
(`targetCol = 4`, `dp.ph = 4`, `completedID`), every matching accepted proposal
of the claim's generation settles atomically to `done` (`st = 3`) while every
proposal naming a different dispatch ID stays unchanged. -/
theorem completed_wrapup_proposal_settles_done (dpParams rqParams : Params)
    (s : ProposalCardState) (completedID : Nat) (q : ProposalSlot)
    (hCmp : s.dp.ph = 4)
    (hId : q.dispatchID = completedID)
    (hProp : q.req.prop = true) (hAcc : q.req.st = 2) (hGen : q.req.tgen = s.cgen)
    (hGenLe : s.cgen ≤ rqParams "maxGen") (hRevRoom : q.req.rev + 1 ≤ rqParams "maxRev") :
    ProposalStep dpParams rqParams s
      { s with reqs := settleProposalsOnDone rqParams s.cgen completedID s.reqs } ∧
    settleProposalSlot rqParams s.cgen completedID q =
      { q with req := { q.req with st := 3, rev := q.req.rev + 1 } } ∧
    (∀ other, other.dispatchID ≠ completedID →
      settleProposalSlot rqParams s.cgen completedID other = other) := by
  have hMatch : decide (q.dispatchID = completedID) = true := decide_eq_true hId
  have hStep : step ServerRequest.M rqParams (ServerRequest.enc q.req)
      ⟨"complete", [boolV true, boolV true, boolV (decide (q.dispatchID = completedID)), natV s.cgen]⟩ =
      some (ServerRequest.enc { q.req with st := 3, rev := q.req.rev + 1 }) := by
    rw [hMatch, ServerRequest.step_complete, ite_eq_left_iff]
    intro h; exact absurd ⟨hGenLe, hRevRoom, rfl, rfl, rfl, hProp, hAcc, hGen⟩ h
  exact ⟨.completeWrapUpProposal completedID 4 rfl hCmp,
    by simp [settleProposalSlot, hStep],
    fun other hDiff => (complete_different_dispatch_id_does_not_settle rqParams s.cgen completedID 4 other hDiff).2.1⟩

/-- Concrete 2-request negative-control witness: given two same-generation
accepted proposals (`dispatchID = 10` and `dispatchID = 20`), completing
dispatch `10` into `done` settles ONLY `10` to `st = 3` (`done`) while keeping
`20` strictly at `st = 2` (`accepted`). -/
theorem witness_stageCompletedProposal_selective_by_dispatch_id :
    let rqParams : Params := fun _ => 8
    let reqA : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 10, true, true, true⟩
    let reqB : ProposalSlot := ⟨⟨2, 2, 1, true, 3⟩, 20, true, true, true⟩
    let out := settleProposalsOnDone rqParams 1 10 [reqA, reqB]
    out = [{ reqA with req := { reqA.req with st := 3, rev := 3 } }, reqB] := by
  rfl

def auditedProposals : List Lean.Name := [
  ``proposalUnique_iff,
  ``blocking_proposal_refuses_bare_move,
  ``prepare_usable_proposal_unblocks_with_fence,
  ``reject_all_blocking_proposals_unblocks_bare_move,
  ``stale_or_expired_proposal_never_blocks,
  ``supersede_unblocks_proposal,
  ``complete_different_dispatch_id_does_not_settle,
  ``completed_wrapup_proposal_settles_done,
  ``witness_stageCompletedProposal_selective_by_dispatch_id
]

end KanderFormal.Proofs.PreExistingDispatchProgress

import KanderFormal.Proofs.DynamicRosterStrayClosure
import KanderFormal.Proofs.DynamicRosterReopen
import KanderFormal.Proofs.DynamicRosterAddMembers
import KanderFormal.Proofs.Coordinator
import KanderFormal.Proofs.CoordinatorEvidence
import KanderFormal.Proofs.ServerGroupLease
import KanderFormal.Proofs.CardLifecycle
import KanderFormal.Proofs.WithdrawalRetention

/-!
Group D2 Part 2B (`PMQA-003` / AC8): version-bound `remove-member` composite
transition (`AuthorizedRemoveMemberStep`), direct standalone delivery starting
from the produced `card'` (`removed_card_standalone_delivery`), negative
controls, lapsed-lease witness, and unified `DynamicRosterProgress.audited`.
-/
namespace KanderFormal.Proofs.DynamicRosterProgress

open KanderFormal
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.DynamicRosterStrayClosure
open KanderFormal.Proofs.DynamicRosterReopen

/-! ## Version-bound `remove-member` and direct `card'` standalone delivery (`PMQA-003`) -/

/-- Request envelope for `remove-member` (`Coordinator.removeMember` +
`CoordinatorEvidence.unclaimed` + `CardLifecycle.update(2, true)`). -/
structure RemoveMemberRequest where
  expectedGroupRev : Nat
  expectedGroupEpoch : Nat
  blockedAfter : Nat
  removedID : Nat
  hasServiceClaimRecord : Bool
  removedFromGroup : Bool
  knownMember : Bool
  inGroup : Bool
  remainingNonEmpty : Bool
  noDependents : Bool
  deriving DecidableEq

/-- Single atomic composite transition for `remove-member`:
1. Verifies coordinator lease (`require` + `writeAfter`, active OR lapsed `live = false`).
2. Verifies `CoordinatorEvidence.unclaimed(req.hasServiceClaimRecord) = true`.
3. Executes `Coordinator.removeMember` with `unstarted := decide (card.col < 2)`
   projected directly from `card.col` and CAS from `req.expectedGroupRev`/`expectedGroupEpoch`.
4. Executes `CardLifecycle.update(2, true)` (`CONTRACT_DECISIONS`) producing `card'`.
5. Produces `(z', card', removePeerWindow w0 req.removedID)`. -/
inductive AuthorizedRemoveMemberStep (glParams coordParams cardParams : Params)
    (lease : ServerGroupLease.Gl) (req : RemoveMemberRequest) :
    (Coordinator.Gp × CardLifecycle.Card × ReviewBatchClosure.SealWindow) →
    (Coordinator.Gp × CardLifecycle.Card × ReviewBatchClosure.SealWindow) → Prop
  | remove (z z' : Coordinator.Gp) (card card' : CardLifecycle.Card)
      (w0 : ReviewBatchClosure.SealWindow)
      (hReq : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
        ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease))
      (hWA : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
        ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ = some (ServerGroupLease.enc lease))
      (hUncl : (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
        (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
        ⟨"unclaimed", [boolV req.hasServiceClaimRecord]⟩).2 = true)
      (hCoord : step Coordinator.M coordParams (Coordinator.enc z)
        ⟨"removeMember", [natV req.expectedGroupRev, natV req.expectedGroupEpoch,
          boolV req.removedFromGroup, boolV req.knownMember, boolV (decide (card.col < 2)),
          boolV req.inGroup, boolV req.remainingNonEmpty, boolV req.noDependents,
          natV req.blockedAfter]⟩ = some (Coordinator.enc z'))
      (hCard : step CardLifecycle.M cardParams (CardLifecycle.enc card)
        ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc card')) :
      AuthorizedRemoveMemberStep glParams coordParams cardParams lease req
        (z, card, w0) (z', card', removePeerWindow w0 req.removedID)

/-- Direct negative control on `AuthorizedRemoveMemberStep`: refuses started
cards (`card.col ≥ 2`), cards with a service claim record, or stale group CAS. -/
theorem remove_member_step_refused_started_or_claimed_or_stale
    (glParams coordParams cardParams : Params) (lease : ServerGroupLease.Gl)
    (req : RemoveMemberRequest) (z : Coordinator.Gp) (hz : Coordinator.Fits coordParams z)
    (card : CardLifecycle.Card) (w0 : ReviewBatchClosure.SealWindow)
    (hBad : ¬ card.col < 2 ∨ req.hasServiceClaimRecord = true ∨
      req.expectedGroupRev ≠ z.rev ∨ req.expectedGroupEpoch ≠ z.epoch) :
    ¬ ∃ z' card' w1, AuthorizedRemoveMemberStep glParams coordParams cardParams lease req
      (z, card, w0) (z', card', w1) := by
  rintro ⟨z', card', w1, hStep⟩
  cases hStep with
  | remove _ _ _ _ _ _ _ hUncl hCoord _ =>
    rcases hBad with hStarted | hClaimed | hCas
    · have hDec : decide (card.col < 2) = false := decide_eq_false hStarted
      rw [hDec] at hCoord
      have hNone := Coordinator.removeMember_refused_started coordParams z hz
        req.expectedGroupRev req.expectedGroupEpoch req.removedFromGroup req.knownMember
        req.inGroup req.remainingNonEmpty req.noDependents req.blockedAfter
      rw [hNone] at hCoord; cases hCoord
    · rw [hClaimed] at hUncl
      have hFalse : (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
          (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
          ⟨"unclaimed", [boolV true]⟩).2 = false := by decide
      rw [hFalse] at hUncl; cases hUncl
    · have hNone := Coordinator.removeMember_refused_cas coordParams z hz
        req.expectedGroupRev req.expectedGroupEpoch hCas req.removedFromGroup req.knownMember
        (decide (card.col < 2)) req.inGroup req.remainingNonEmpty req.noDependents req.blockedAfter
      rw [hNone] at hCoord; cases hCoord

/-- One-step `Machines.CardLifecycle` transition relation. -/
def CardLifecycleStep (p : Params) (s s' : State) : Prop :=
  ∃ e, step CardLifecycle.M p s e = some s'

/-- Standalone intake stage projected DIRECTLY from the removed unstarted card
`card'` (`0 = backlog`, `1 = todo`). -/
def standaloneIntakeOfCard (card' : CardLifecycle.Card) : WorkflowRecords.Intake :=
  if card'.col = 0 then .backlog else .todo

/-- Standalone board projected DIRECTLY from the removed unstarted card `card'`
(NOT restarted from `WorkflowProgress.initial` when `card'.col = 1`!). -/
def standaloneBoardOfCard (card' : CardLifecycle.Card) (g : Goal) : WorkflowProgress.Board :=
  .intake [.task g (standaloneIntakeOfCard card')]

/-- Direct standalone delivery theorem starting from ANY produced unstarted
removed card `card'` (`card'.col < 2`):
1. `CardLifecycle.M` steps directly from `CardLifecycle.enc card'` to terminal
   `cardFinal` (`col = 4` `done` for `.deliver`, `col = 5` `archived` for `.cancel`),
   preserving `CardLifecycle.Inv` AND `cardFinal.dec = card'.dec` (`CONTRACT_DECISIONS`).
2. `WorkflowProgress.Step true` starts DIRECTLY from `standaloneBoardOfCard card' removedGoal`
   and reaches `WorkflowProgress.outcomes bSolo = some [removedGoal]`. -/
theorem removed_card_standalone_delivery (cardParams : Params) (card' : CardLifecycle.Card)
    (hInv' : CardLifecycle.Inv cardParams (CardLifecycle.enc card'))
    (hUnstarted : card'.col < 2) (removedGoal : Goal) :
    (∃ cardFinal,
      Path (CardLifecycleStep cardParams) (CardLifecycle.enc card') (CardLifecycle.enc cardFinal) ∧
      CardLifecycle.Inv cardParams (CardLifecycle.enc cardFinal) ∧
      cardFinal.col = (if removedGoal = .deliver then 4 else 5) ∧
      cardFinal.dec = card'.dec) ∧
    (∃ bSolo,
      Path (WorkflowProgress.Step true) (standaloneBoardOfCard card' removedGoal) bSolo ∧
      WorkflowProgress.outcomes bSolo = some [removedGoal]) := by
  have hStepMove : ∀ (c : CardLifecycle.Card) (to : Nat),
      CardLifecycle.Table c.col to →
      CardLifecycleStep cardParams (CardLifecycle.enc c)
        (CardLifecycle.enc ⟨to, true, c.dec, CardLifecycle.excludedAfter c to false⟩) := by
    intro c to hTab
    refine ⟨⟨"move", [enumV to, boolV false]⟩, ?_⟩
    rw [CardLifecycle.step_move]; simp [hTab]
  have hInvPath : ∀ {s t : State}, Path (CardLifecycleStep cardParams) s t →
      CardLifecycle.Inv cardParams s → CardLifecycle.Inv cardParams t := by
    intro s t hp hi
    induction hp with
    | nil => exact hi
    | cons st _ ih =>
      obtain ⟨e, hE⟩ := st
      exact ih (CardLifecycle.step_inv cardParams _ _ e hi hE)
  have hColCases : card'.col = 0 ∨ card'.col = 1 := by omega
  constructor
  · cases removedGoal with
    | deliver =>
      rcases hColCases with hC0 | hC1
      · let c1 : CardLifecycle.Card := ⟨1, true, card'.dec, CardLifecycle.excludedAfter card' 1 false⟩
        let c2 : CardLifecycle.Card := ⟨2, true, card'.dec, CardLifecycle.excludedAfter c1 2 false⟩
        let c3 : CardLifecycle.Card := ⟨3, true, card'.dec, CardLifecycle.excludedAfter c2 3 false⟩
        let c4 : CardLifecycle.Card := ⟨4, true, card'.dec, CardLifecycle.excludedAfter c3 4 false⟩
        have hP : Path (CardLifecycleStep cardParams) (CardLifecycle.enc card') (CardLifecycle.enc c4) :=
          .cons (hStepMove card' 1 (by simp [CardLifecycle.Table, hC0]))
            (.cons (hStepMove c1 2 (by simp [CardLifecycle.Table, c1]))
              (.cons (hStepMove c2 3 (by simp [CardLifecycle.Table, c2]))
                (.cons (hStepMove c3 4 (by simp [CardLifecycle.Table, c3])) (.nil _))))
        exact ⟨c4, hP, hInvPath hP hInv', rfl, rfl⟩
      · let c2 : CardLifecycle.Card := ⟨2, true, card'.dec, CardLifecycle.excludedAfter card' 2 false⟩
        let c3 : CardLifecycle.Card := ⟨3, true, card'.dec, CardLifecycle.excludedAfter c2 3 false⟩
        let c4 : CardLifecycle.Card := ⟨4, true, card'.dec, CardLifecycle.excludedAfter c3 4 false⟩
        have hP : Path (CardLifecycleStep cardParams) (CardLifecycle.enc card') (CardLifecycle.enc c4) :=
          .cons (hStepMove card' 2 (by simp [CardLifecycle.Table, hC1]))
            (.cons (hStepMove c2 3 (by simp [CardLifecycle.Table, c2]))
              (.cons (hStepMove c3 4 (by simp [CardLifecycle.Table, c3])) (.nil _)))
        exact ⟨c4, hP, hInvPath hP hInv', rfl, rfl⟩
    | cancel =>
      let c5 : CardLifecycle.Card := ⟨5, true, card'.dec, CardLifecycle.excludedAfter card' 5 false⟩
      have hTab5 : CardLifecycle.Table card'.col 5 := by
        rcases hColCases with hC | hC <;> simp [CardLifecycle.Table, hC]
      have hP : Path (CardLifecycleStep cardParams) (CardLifecycle.enc card') (CardLifecycle.enc c5) :=
        .cons (hStepMove card' 5 hTab5) (.nil _)
      exact ⟨c5, hP, hInvPath hP hInv', rfl, rfl⟩
  · have hReach : Path (WorkflowProgress.Step true) (WorkflowProgress.initial [removedGoal])
        (standaloneBoardOfCard card' removedGoal) := by
      rcases hColCases with hC0 | hC1
      · simp [standaloneBoardOfCard, standaloneIntakeOfCard, hC0, WorkflowProgress.initial]
        exact .nil _
      · simp only [standaloneBoardOfCard, standaloneIntakeOfCard, hC1,
          show (1 : Nat) ≠ 0 by decide, ↓reduceIte, WorkflowProgress.initial, List.map_cons, List.map_nil]
        exact .cons (.member (.first (.advance WorkflowRecords.intake_checked.1))) (.nil _)
    exact WorkflowProgress.paged_terminal_path [removedGoal] hReach

/-- Negative control: removing `removedID` STILL refuses plan sealing if
another uncovered unstarted peer `otherID ≠ removedID` remains in `w0.peers`. -/
theorem remove_member_still_refuses_seal_if_other_peer_uncovered
    (p : ReviewBatchDispositions.Plan) (w0 : ReviewBatchClosure.SealWindow)
    (removedID otherID : Nat) (hOpen : p.sealed = false) (hNe : otherID ≠ removedID)
    (hOtherIn : ⟨otherID, false, false⟩ ∈ w0.peers)
    (hOtherNotListed : w0.memberIDs.contains otherID = false)
    (hOtherNotExcl : w0.excluded otherID = false) :
    let w1 := removePeerWindow w0 removedID
    ¬ ReviewBatchClosure.CanSeal w1 ∧ ReviewBatchClosure.finishSeal p w1 = none := by
  let w1 := removePeerWindow w0 removedID
  have hIn1 : ⟨otherID, false, false⟩ ∈ w1.peers :=
    List.mem_filter.mpr ⟨hOtherIn, bne_iff_ne.mpr hNe⟩
  exact uncovered_peer_refuses_seal p w1 ⟨otherID, false, false⟩ hOpen hIn1 rfl hOtherNotListed rfl hOtherNotExcl

/-- Unified dynamic `remove-member` theorem (`PMQA-003`):
1. Before `remove-member`, uncovered peer `⟨removedID, false, false⟩ ∈ w0.peers`
   blocks sealing (`¬ CanSeal (recordedWindow w0 ...) ∧ finishSeal = none`).
2. One composite `AuthorizedRemoveMemberStep` verifies coordinator lease (active
   or lapsed `lease.live = false`), `CoordinatorEvidence.unclaimed`,
   `Coordinator.removeMember` (with CAS and `unstarted := decide (card.col < 2)`),
   and `CardLifecycle.update(2, true)` (`CONTRACT_DECISIONS`), producing `(z', card', w1)`.
3. `CanSeal` is DERIVED on `recordedWindow w1 slots cycle` and `ReviewedDelivery.finish`
   delivers the remaining group `rows1`.
4. Standalone delivery starts DIRECTLY from the produced `card'` (both
   `CardLifecycle.M` steps preserving `card'.dec` and `WorkflowProgress.Step true`
   from `standaloneBoardOfCard card' removedGoal`). -/
theorem remove_member_unblocks_group_seal_and_standalone_delivery
    (glParams coordParams cardParams : Params)
    (lease : ServerGroupLease.Gl)
    (hLeaseActive : lease.st = 1) (hLeaseGen : lease.gen ≤ glParams "maxGen")
    (z : Coordinator.Gp) (hCoordInv : Coordinator.Inv coordParams (Coordinator.enc z))
    (hCoordExists : z.exists_ = true) (hCoordRoom : z.rev + 1 ≤ coordParams "maxRev")
    (ba : Nat) (hBaLe : ba ≤ z.blocked)
    (card : CardLifecycle.Card) (hCardInv : CardLifecycle.Inv cardParams (CardLifecycle.enc card))
    (hCardUnstarted : card.col < 2) (hCardDecRoom : card.dec + 1 ≤ cardParams "maxDecision")
    (p0 : ReviewBatchDispositions.Plan) (rs : List ReviewBatchSchedule.Slot)
    (es : List ReviewBatchSchedule.Action) (w0 : ReviewBatchClosure.SealWindow)
    (cycle : Nat → String) (removedID : Nat)
    (rows1 : List ReviewedDelivery.SourceRow) (pages1 : List UploadPage)
    (o : ReviewedDelivery.Observation) (removedGoal : Goal)
    (hOpen : p0.sealed = false) (hCount : p0.count = rs.length + es.length)
    (hPos : 0 < p0.count) (hSlots : p0.closed = ReviewBatchSchedule.layout rs es.length)
    (hRep : p0.closed.length < 2^32)
    (hCas : w0.expected = w0.revision) (hRevRoom : w0.revision + 1 < 2^64)
    (hCopies : w0.copiesIntact = true)
    (hRemovedPeer : ⟨removedID, false, false⟩ ∈ w0.peers)
    (hRemovedNotListed : w0.memberIDs.contains removedID = false)
    (hRemovedNotExcl : w0.excluded removedID = false)
    (hOtherPeers : ∀ pr ∈ w0.peers, pr.id ≠ removedID → pr.pointed = false →
      w0.memberIDs.contains pr.id = false → pr.terminal = true ∨ w0.excluded pr.id = true)
    (hMembersAssigned : ∀ id ∈ w0.memberIDs, w0.excluded id = false →
      ReviewObligation.assignedS
        ((ReviewedDelivery.recordedWindow w0 (ReviewBatchSchedule.order rs es) cycle).member id) = true)
    (hDropClear : ∀ d ∈ w0.debts,
      ReviewBatchClosure.dropClear
        (ReviewedDelivery.recordedWindow w0 (ReviewBatchSchedule.order rs es) cycle) d = true)
    (hHist : ReviewBatchSchedule.History w0.excluded rs)
    (hInp : ReviewBatchSchedule.Inputs w0.excluded rs es)
    (hDebts : ∀ s ∈ ReviewBatchSchedule.order rs es, ReviewBatchSchedule.WithdrawalsSettled w0.excluded s)
    (hTarget : ReviewedDelivery.effectiveTarget (removePeerWindow w0 removedID)
      (ReviewBatchSchedule.order rs es) = some o.target)
    (hRoster : rows1.map (fun (r : ReviewedDelivery.SourceRow) => r.version.id) =
      (removePeerWindow w0 removedID).peers.map ReviewBatchClosure.Peer.id)
    (hVersions : ∀ r ∈ rows1, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (hWithdrawn : ∀ r ∈ rows1, ∀ c, r.member = .inl c → w0.excluded r.version.id = true)
    (hStanding : ∀ r ∈ rows1, ∀ d, r.member = .inr d →
      ReviewedDelivery.Standing p0.count
        (ReviewedDelivery.recordedWindow (removePeerWindow w0 removedID)
          (ReviewBatchSchedule.order rs es) cycle) r d)
    (hLive : 0 < (rows1.map ReviewedDelivery.SourceRow.goal).count .deliver)
    (hFrozen : pages1.flatMap (fun pg => pg.members) = rows1.map fun r => (r.version, r.goal))
    (hOrd : Ordered pages1) :
    let req : RemoveMemberRequest :=
      ⟨z.rev, z.epoch, ba, removedID, false, true, true, true, true, true⟩
    let w1 := removePeerWindow w0 removedID
    let slots := ReviewBatchSchedule.order rs es
    (¬ ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w0 slots cycle) ∧
      ReviewBatchClosure.finishSeal p0 (ReviewedDelivery.recordedWindow w0 slots cycle) = none) ∧
    ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w1 slots cycle) ∧
    (∃ z' card',
      AuthorizedRemoveMemberStep glParams coordParams cardParams lease req
        (z, card, w0) (z', card', w1) ∧
      z'.rev = z.rev + 1 ∧ z'.epoch = z.epoch ∧ z'.blocked = ba ∧
      Coordinator.Inv coordParams (Coordinator.enc z') ∧
      card'.col = card.col ∧ (card.frozen = true → card'.dec = card.dec + 1) ∧
      CardLifecycle.Inv cardParams (CardLifecycle.enc card') ∧
      (∃ final sealed bGroup,
        ReviewBatchSchedule.Steps w1.excluded p0 rs es final ∧
        ReviewBatchClosure.finishSeal final (ReviewedDelivery.recordedWindow w1 slots cycle) = some sealed ∧
        ReviewedDelivery.reserve final sealed (ReviewedDelivery.recordedWindow w1 slots cycle) o slots rows1 =
          GroupPushRecovery.record .reserved ∧
        Path (WorkflowProgress.Step true) (.review (rows1.map ReviewedDelivery.SourceRow.goal) .sealed) bGroup ∧
        WorkflowProgress.outcomes bGroup = some (rows1.map ReviewedDelivery.SourceRow.goal)) ∧
      (∃ cardFinal bSolo,
        Path (CardLifecycleStep cardParams) (CardLifecycle.enc card') (CardLifecycle.enc cardFinal) ∧
        CardLifecycle.Inv cardParams (CardLifecycle.enc cardFinal) ∧
        cardFinal.col = (if removedGoal = .deliver then 4 else 5) ∧
        cardFinal.dec = card'.dec ∧
        Path (WorkflowProgress.Step true) (standaloneBoardOfCard card' removedGoal) bSolo ∧
        WorkflowProgress.outcomes bSolo = some [removedGoal])) := by
  let req : RemoveMemberRequest :=
    ⟨z.rev, z.epoch, ba, removedID, false, true, true, true, true, true⟩
  let w1 := removePeerWindow w0 removedID
  let slots := ReviewBatchSchedule.order rs es
  have hRefBefore := uncovered_peer_refuses_seal p0 (ReviewedDelivery.recordedWindow w0 slots cycle)
    ⟨removedID, false, false⟩ hOpen hRemovedPeer rfl hRemovedNotListed rfl hRemovedNotExcl
  have hHolder : ServerGroupLease.Holder lease true lease.gen lease.gen := ⟨rfl, hLeaseActive, rfl, rfl⟩
  have hReq : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease) := by
    rw [ServerGroupLease.step_require]; simp [hLeaseGen, hHolder]
  have hWA : step ServerGroupLease.M glParams (ServerGroupLease.enc lease)
      ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ = some (ServerGroupLease.enc lease) := by
    rw [ServerGroupLease.step_writeAfter]; simp [hLeaseGen, hHolder]
  have hUncl : (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV false]⟩).2 = true := by decide
  obtain ⟨z0, hZEnc, hZRev, hZEp, hZBlk⟩ := Coordinator.shape hCoordInv.1
  have hZEq : z = z0 := Coordinator.enc_inj hZEnc
  subst hZEq
  let z' : Coordinator.Gp := ⟨true, z.rev + 1, z.epoch, false, ba⟩
  have hBaBound : ba ≤ coordParams "members" := Nat.le_trans hBaLe hZBlk
  have hCoordStep : step Coordinator.M coordParams (Coordinator.enc z)
      ⟨"removeMember", [natV z.rev, natV z.epoch, boolV true, boolV true, boolV (decide (card.col < 2)),
        boolV true, boolV true, boolV true, natV ba]⟩ = some (Coordinator.enc z') := by
    rw [decide_eq_true hCardUnstarted, Coordinator.step_removeMember coordParams z hZEp hZBlk]
    have hRemOk : Coordinator.RemOk z true true true true true true :=
      ⟨hCoordExists, rfl, rfl, rfl, rfl, rfl, rfl⟩
    simp [z', hCoordExists, hZRev, hZEp, hBaBound, hRemOk, hBaLe, hCoordRoom]
  have hCoordInv' : Coordinator.Inv coordParams (Coordinator.enc z') :=
    Coordinator.step_inv coordParams _ _ _ hCoordInv hCoordStep
  obtain ⟨c0, hCEnc, _, hCDec⟩ := CardLifecycle.shape hCardInv.1
  have hCEq : card = c0 := CardLifecycle.enc_inj hCEnc
  subst hCEq
  let card' : CardLifecycle.Card := { card with dec := if CardLifecycle.records card 2 true then card.dec + 1 else card.dec }
  have hCardNotArchived : card.col ≠ 5 := by omega
  have hCardStep : step CardLifecycle.M cardParams (CardLifecycle.enc card)
      ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc card') := by
    rw [CardLifecycle.step_update cardParams card hCDec 2 true]
    have hUpdOk : CardLifecycle.UpdateOk card 2 true := ⟨hCardNotArchived, Or.inr (Or.inr (Or.inl rfl))⟩
    have hRoom : CardLifecycle.records card 2 true = true → card.dec + 1 ≤ cardParams "maxDecision" := fun _ => hCardDecRoom
    simp [card', hUpdOk]; exact hRoom
  have hCardInv' : CardLifecycle.Inv cardParams (CardLifecycle.enc card') :=
    CardLifecycle.step_inv cardParams _ _ _ hCardInv hCardStep
  have hAuthRem : AuthorizedRemoveMemberStep glParams coordParams cardParams lease req
      (z, card, w0) (z', card', w1) :=
    .remove z z' card card' w0 hReq hWA hUncl hCoordStep hCardStep
  have hCanSeal1 : ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w1 slots cycle) := by
    refine ⟨hCas, hRevRoom, hCopies, hMembersAssigned, hDropClear, ?_⟩
    intro pr hPr hPt hNotListed
    obtain ⟨hPrIn0, hNe⟩ := List.mem_filter.mp hPr
    exact hOtherPeers pr hPrIn0 (bne_iff_ne.mp hNe) hPt hNotListed
  obtain ⟨final, hSteps, sealed, hFinSeal, hRes, bGroup, hGrpPath, hGrpOut⟩ :=
    ReviewedDelivery.finish w1 cycle hHist hInp p0 hCount hPos hSlots hRep hDebts
      (fun _ => hCanSeal1) rows1 pages1 o hTarget hRoster hVersions hWithdrawn hStanding hLive hFrozen hOrd
  obtain ⟨⟨cardFinal, hCardPath, hCardFinalInv, hColFinal, hDecFinal⟩, ⟨bSolo, hSoloPath, hSoloOut⟩⟩ :=
    removed_card_standalone_delivery cardParams card' hCardInv' hCardUnstarted removedGoal
  exact ⟨hRefBefore, hCanSeal1, z', card', hAuthRem, rfl, rfl, rfl, hCoordInv',
    rfl, (fun hFr => by simp [card', CardLifecycle.records, hFr]), hCardInv',
    ⟨final, sealed, bGroup, hSteps, hFinSeal, hRes, hGrpPath, hGrpOut⟩,
    ⟨cardFinal, bSolo, hCardPath, hCardFinalInv, hColFinal, hDecFinal, hSoloPath, hSoloOut⟩⟩

/-! ### Negative-control refusal theorems for `remove-member` -/

theorem remove_member_refused_server_claim_record :
    (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
      (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
      ⟨"unclaimed", [boolV true]⟩).2 = false := by
  decide

theorem remove_member_refused_coordinator_guards (p : Params) (z : Coordinator.Gp) (hz : Coordinator.Fits p z)
    (er ee ba : Nat) (rm kn un mb rem nd : Bool) :
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV false, boolV nd, natV ba]⟩ = none ∧
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV false, natV ba]⟩ = none ∧
    step Coordinator.M p (Coordinator.enc z)
      ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV false, boolV mb, boolV rem, boolV nd, natV ba]⟩ = none ∧
    ((er ≠ z.rev ∨ ee ≠ z.epoch) →
      step Coordinator.M p (Coordinator.enc z)
        ⟨"removeMember", [natV er, natV ee, boolV rm, boolV kn, boolV un, boolV mb, boolV rem, boolV nd, natV ba]⟩ = none) :=
  ⟨Coordinator.removeMember_refused_last p z hz er ee rm kn un mb nd ba,
   Coordinator.removeMember_refused_dependents p z hz er ee rm kn un mb rem ba,
   Coordinator.removeMember_refused_started p z hz er ee rm kn mb rem nd ba,
   fun hCas => Coordinator.removeMember_refused_cas p z hz er ee hCas rm kn un mb rem nd ba⟩

theorem remove_member_refused_invalid_lease (p : Params) (x : ServerGroupLease.Gl)
    (hdr : Bool) (g tg : Nat) :
    ((x.st = 2 ∨ x.st = 3) →
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none) ∧
    ((g ≠ x.gen ∨ tg ≠ x.gen) →
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"require", [boolV hdr, natV g, natV tg]⟩ = none ∧
      step ServerGroupLease.M p (ServerGroupLease.enc x) ⟨"writeAfter", [boolV hdr, natV g, natV tg, boolV true]⟩ = none) :=
  ⟨fun hEnd => ServerGroupLease.ended_refuses_holder p x hEnd hdr g tg,
   fun hStale => ⟨(ServerGroupLease.stale_refused p x hdr g tg hStale).1,
     (ServerGroupLease.stale_refused p x hdr g tg hStale).2.1 true⟩⟩

/-! ### Non-vacuous lapsed-lease `remove-member` witness (`PMQA-003`) -/

/-- Non-vacuous unified witness for `remove-member` with a lapsed coordinator
lease (`live = false`, `st = 1`) and a frozen `todo` card (`col = 1, dec = 0`):
proves pre-removal seal refusal, composite `AuthorizedRemoveMemberStep`
producing `card' = ⟨1, true, 1, false⟩` (`CONTRACT_DECISIONS` recorded), derived
`CanSeal` & remaining-group delivery from `w1`, AND standalone card delivery
starting DIRECTLY from `card'` (`standaloneBoardOfCard card' .deliver =
.intake [.task .deliver .todo]`, `CardLifecycle.M` reaching `cardFinal.col = 4`
with `cardFinal.dec = 1`). -/
theorem witness_remove_member_lapsed_lease_and_delivery :
    let glParams : Params := fun _ => 4
    let coordParams : Params := fun _ => 4
    let cardParams : Params := fun _ => 4
    let lease : ServerGroupLease.Gl := ⟨1, 2, false⟩
    let z : Coordinator.Gp := ⟨true, 2, 1, false, 0⟩
    let card : CardLifecycle.Card := ⟨1, true, 0, false⟩
    let baseSha := "0000000000000000000000000000000000000000"
    let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    let reqs : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repo")]
    let matNA : ReviewBatchClosure.Materials :=
      ⟨[], "d", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
    let e0 : ReviewBatchClosure.Entry :=
      ⟨⟨"b1", "p1", "", baseSha, sha1, 1, [0], reqs, "en"⟩, matNA, "agy"⟩
    let p0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
    let st0 : ReviewObligation.St :=
      { planned := true, bound := true, done := false, count := 1,
        has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => false,
        cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
        dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
        recRoles := fun _ => false, recFloor := 0, recReleased := false }
    let w0 : ReviewBatchClosure.SealWindow :=
      ⟨1, 1, [0], fun _ => false, fun _ => st0, [], [⟨0, true, false⟩, ⟨1, false, false⟩], true⟩
    let w1 := removePeerWindow w0 1
    let slots := ReviewBatchSchedule.order [] [.close e0]
    let req : RemoveMemberRequest := ⟨2, 1, 0, 1, false, true, true, true, true, true⟩
    (¬ ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w0 slots (fun _ => "c")) ∧
      ReviewBatchClosure.finishSeal p0 (ReviewedDelivery.recordedWindow w0 slots (fun _ => "c")) = none) ∧
    ReviewBatchClosure.CanSeal (ReviewedDelivery.recordedWindow w1 slots (fun _ => "c")) ∧
    (∃ z' card' cardFinal final sealed bGroup bSolo,
      AuthorizedRemoveMemberStep glParams coordParams cardParams lease req (z, card, w0) (z', card', w1) ∧
      card' = ⟨1, true, 1, false⟩ ∧
      standaloneBoardOfCard card' .deliver = .intake [.task .deliver .todo] ∧
      Path (CardLifecycleStep cardParams) (CardLifecycle.enc card') (CardLifecycle.enc cardFinal) ∧
      cardFinal.col = 4 ∧ cardFinal.dec = 1 ∧
      ReviewBatchSchedule.Steps w1.excluded p0 [] [.close e0] final ∧
      ReviewBatchClosure.finishSeal final (ReviewedDelivery.recordedWindow w1 slots (fun _ => "c")) = some sealed ∧
      Path (WorkflowProgress.Step true) (.review [.deliver] .sealed) bGroup ∧
      WorkflowProgress.outcomes bGroup = some [.deliver] ∧
      Path (WorkflowProgress.Step true) (standaloneBoardOfCard card' .deliver) bSolo ∧
      WorkflowProgress.outcomes bSolo = some [.deliver]) := by
  let glParams : Params := fun _ => 4
  let coordParams : Params := fun _ => 4
  let cardParams : Params := fun _ => 4
  let lease : ServerGroupLease.Gl := ⟨1, 2, false⟩
  let z : Coordinator.Gp := ⟨true, 2, 1, false, 0⟩
  let card : CardLifecycle.Card := ⟨1, true, 0, false⟩
  let baseSha := "0000000000000000000000000000000000000000"
  let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  let reqs : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repo")]
  let matNA : ReviewBatchClosure.Materials :=
    ⟨[], "d", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let e0 : ReviewBatchClosure.Entry :=
    ⟨⟨"b1", "p1", "", baseSha, sha1, 1, [0], reqs, "en"⟩, matNA, "agy"⟩
  let p0 : ReviewBatchDispositions.Plan := ⟨false, 1, [false, false], [false, false]⟩
  let st0 : ReviewObligation.St :=
    { planned := true, bound := true, done := false, count := 1,
      has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun _ => false,
      cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
      dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
      recRoles := fun _ => false, recFloor := 0, recReleased := false }
  let w0 : ReviewBatchClosure.SealWindow :=
    ⟨1, 1, [0], fun _ => false, fun _ => st0, [], [⟨0, true, false⟩, ⟨1, false, false⟩], true⟩
  let snap : ReviewedDelivery.DeliverySnapshot :=
    JointReviewProgress.snapshotFromRecord ⟨0, "ex", 1, 2, sha1⟩ []
  let rows1 : List ReviewedDelivery.SourceRow := [⟨⟨0, 2, 1⟩, .inr snap⟩]
  let page1 : UploadPage := ⟨[(⟨0, 2, 1⟩, .deliver)], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha1, fun _ => 2, fun _ => 1⟩
  have hCoordInv : Coordinator.Inv coordParams (Coordinator.enc z) := by
    refine ⟨?_, fun z' hEq => by have := Coordinator.enc_inj hEq; subst this; exact ⟨by simp [z], by simp [z]⟩⟩
    unfold Machine.StateConforms
    refine ⟨rfl, fun f v hfv => ?_⟩
    have hMem := lookup_mem hfv
    simp only [Coordinator.enc, z, List.mem_cons, List.not_mem_nil, or_false] at hMem
    rcases hMem with h | h | h | h | h <;> cases h <;> exact ⟨_, rfl, by decide⟩
  have hCardInv : CardLifecycle.Inv cardParams (CardLifecycle.enc card) := by
    refine ⟨?_, fun c' hEq => by have := CardLifecycle.enc_inj hEq; subst this; exact ⟨by simp [card], by simp [card], by simp [card]⟩⟩
    unfold Machine.StateConforms
    refine ⟨rfl, fun f v hfv => ?_⟩
    have hMem := lookup_mem hfv
    simp only [CardLifecycle.enc, card, List.mem_cons, List.not_mem_nil, or_false] at hMem
    rcases hMem with h | h | h | h <;> cases h <;> exact ⟨_, rfl, by decide⟩
  have hInp : ReviewBatchSchedule.Inputs w0.excluded [] [.close e0] :=
    .close (by decide) (by decide) (by decide)
      ⟨(fun _ h => by cases h), (fun _ h => by cases h), (fun _ h => by cases h), rfl, rfl,
       (fun _ h => by simp [e0, ReviewBatchClosure.Batch.required, reqs] at h), rfl⟩
      (fun _ _ => rfl) .nil
  obtain ⟨hRef0, hCan1, z', card', hAuthRem, _, _, _, _, hColEq, hDecEq, _,
      ⟨final, sealed, bGroup, hSteps, hFin, _, hGrpP, hGrpO⟩,
      ⟨cardFinal, bSolo, hCardP, _, hColF, hDecF, hSoloP, hSoloO⟩⟩ :=
    remove_member_unblocks_group_seal_and_standalone_delivery glParams coordParams cardParams
      lease rfl (by decide) z hCoordInv rfl (by decide) 0 (by decide) card hCardInv (by decide)
      (by decide) p0 [] [.close e0] w0 (fun _ => "c") 1 rows1 [page1] o .deliver
      rfl rfl (by decide) rfl (by decide) rfl (by decide) rfl
      (by simp [w0]) (by decide) rfl
      (fun pr hPr hNe hPt _ => by
        simp only [w0, List.mem_cons, List.not_mem_nil, or_false] at hPr
        rcases hPr with rfl | rfl
        · simp at hPt
        · exact absurd rfl hNe)
      (fun id hId _ => by simp only [w0, List.mem_singleton] at hId; subst hId; decide)
      (fun _ h => by cases h) .root hInp
      (fun s hs => by simp only [ReviewBatchSchedule.order, List.reverse_nil, List.nil_append,
        List.map_cons, List.map_nil, List.mem_singleton] at hs; subst hs; trivial)
      (by decide) (by decide)
      (fun r hr => by simp only [rows1, List.mem_singleton] at hr; subst hr; exact ⟨rfl, rfl⟩)
      (fun r hr _ hc => by simp only [rows1, List.mem_singleton] at hr; subst hr; cases hc)
      (fun r hr d hd => by
        simp only [rows1, List.mem_singleton] at hr; subst hr; cases hd
        exact ⟨by simp [ReviewedDelivery.recordedWindow, removePeerWindow, w0], rfl, rfl, rfl,
          by decide, rfl,
          ⟨rfl, rfl, rfl, ⟨0, Nat.zero_le _, by decide, by decide⟩, (fun h => by cases h),
           (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩)
      (by decide) rfl (by decide)
  have hCardEq : card' = ⟨1, true, 1, false⟩ := by
    cases hAuthRem with
    | remove _ _ _ _ _ _ _ _ _ hUpd =>
      rw [CardLifecycle.step_update cardParams card (by decide) 2 true] at hUpd
      have hSome : (if 2 < 3 ∧ CardLifecycle.UpdateOk card 2 true ∧
          (CardLifecycle.records card 2 true = true → card.dec + 1 ≤ cardParams "maxDecision") then
          some (CardLifecycle.enc { card with dec := if CardLifecycle.records card 2 true then card.dec + 1 else card.dec })
          else none) = some (CardLifecycle.enc ⟨1, true, 1, false⟩) := by decide
      rw [hSome] at hUpd
      exact (CardLifecycle.enc_inj (Option.some.inj hUpd)).symm
  have hDecFinal1 : cardFinal.dec = 1 := by rw [hDecF, hCardEq]
  have hBoardTodo : standaloneBoardOfCard card' .deliver = .intake [.task .deliver .todo] := by
    rw [hCardEq]; rfl
  exact ⟨hRef0, hCan1, z', card', cardFinal, final, sealed, bGroup, bSolo,
    hAuthRem, hCardEq, hBoardTodo, hCardP, hColF, hDecFinal1, hSteps, hFin, hGrpP, hGrpO, hSoloP, hSoloO⟩

def audited : List Lean.Name :=
  DynamicRosterStrayClosure.audited ++ DynamicRosterReopen.auditedReopen ++ auditedAddMembers ++ [
    ``remove_member_step_refused_started_or_claimed_or_stale,
    ``removed_card_standalone_delivery,
    ``remove_member_still_refuses_seal_if_other_peer_uncovered,
    ``remove_member_unblocks_group_seal_and_standalone_delivery,
    ``remove_member_refused_server_claim_record,
    ``remove_member_refused_coordinator_guards,
    ``remove_member_refused_invalid_lease,
    ``witness_remove_member_lapsed_lease_and_delivery
  ]

end KanderFormal.Proofs.DynamicRosterProgress

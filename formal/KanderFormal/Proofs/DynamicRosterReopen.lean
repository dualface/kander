import KanderFormal.Machines.MemberDelivery
import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.WithdrawalRetention

namespace KanderFormal.Proofs.DynamicRosterReopen

open KanderFormal
open KanderFormal.Proofs.WorkflowProgress

abbrev MD := Machines.MemberDelivery.memberDeliveryMachine
abbrev mdInit : State := initial MD (fun _ => 0)

def mdHistoricalOk (done archived completed finished : Bool) : Bool :=
  (run MD (fun _ => 0) mdInit
    ⟨"historical", [boolV done, boolV archived, boolV completed, boolV finished]⟩).2

def mdDeliverAction (named excluded closed sameTarget grouped historic : Bool) : Option Val :=
  let (s', ok) := run MD (fun _ => 0) mdInit
    ⟨"memberAction", [enumV 2, boolV named, boolV excluded, boolV closed,
      boolV sameTarget, boolV grouped, boolV historic]⟩
  if ok then lookup "action" s' else none

def mdContributes (selected deliver remaining grouped historic : Bool) : Bool :=
  (run MD (fun _ => 0) mdInit
    ⟨"contributes", [boolV selected, boolV deliver, boolV remaining, boolV grouped, boolV historic]⟩).2

def mdSufficientDeliveries (hasContributor : Bool) : Bool :=
  (run MD (fun _ => 0) mdInit ⟨"sufficientDeliveries", [boolV false, boolV hasContributor]⟩).2

theorem member_delivery_mixed_roster_kernel_facts (closed sameTarget : Bool) :
    mdHistoricalOk true false true true = true ∧
    mdDeliverAction false false true true true true = some (enumV 0) ∧
    mdContributes false true true true true = false ∧
    mdDeliverAction false true closed sameTarget true false = some (enumV 0) ∧
    mdDeliverAction true false true true true false = some (enumV 5) ∧
    mdContributes true true true true false = true ∧
    mdDeliverAction false false true true true false = some (enumV 4) ∧
    mdSufficientDeliveries true = true ∧
    mdSufficientDeliveries false = false := by
  cases closed <;> cases sameTarget <;> decide

structure HistoricalDoneRecord where
  id : Nat
  revision : Nat
  generation : Nat
  bodyDigest : Nat
  snap : ReviewedDelivery.DeliverySnapshot
  hDone : lookup "column" snap.lifecycle = some (enumV 4)
  hResult : lookup "result" snap.lifecycle = some (enumV 1)
  hNotExcluded : lookup "excluded" snap.lifecycle = some (boolV false)
  hPublished : ReviewedDelivery.published snap.publication = true

inductive HistoricalMember where
  | withdrawn (id : Nat)
      (store : WithdrawalRetention.Store)
      (trace : Path WithdrawalRetention.Command ⟨some WorkflowRecords.authorized.val, none, false⟩ store)
  | completed (rec : HistoricalDoneRecord)

def HistoricalMember.goal : HistoricalMember → Goal
  | .withdrawn .. => .cancel
  | .completed .. => .deliver

inductive MixedRow where
  | historicalDone (rec : HistoricalDoneRecord)
  | historicalWithdrawn (id : Nat) (store : WithdrawalRetention.Store)
  | active (id : Nat) (goal : Goal) (stage : WorkflowRecords.Intake)
  | activeWithdrawn (id : Nat) (stored : WorkflowRecords.Cancellation)

def MixedRow.goal : MixedRow → Goal
  | .historicalDone _ => .deliver
  | .historicalWithdrawn _ _ => .cancel
  | .active _ g _ => g
  | .activeWithdrawn _ _ => .cancel

def MixedRow.isActiveContributor : MixedRow → Bool
  | .active _ .deliver _ => true
  | _ => false

def activeContributorCount (rows : List MixedRow) : Nat :=
  (rows.filter MixedRow.isActiveContributor).length

inductive ReopenedSlot where
  | keptDone (rec : HistoricalDoneRecord)
  | keptWithdrawn (id : Nat) (store : WithdrawalRetention.Store)
  | activeWrap (id : Nat) (wrap : Option WorkflowRecords.Wrap)

def toInitialWrapSlot : MixedRow → ReopenedSlot
  | .historicalDone rec => .keptDone rec
  | .historicalWithdrawn id store => .keptWithdrawn id store
  | .active id .deliver _ => .activeWrap id (some .waiting)
  | .active id .cancel _ => .activeWrap id none
  | .activeWithdrawn id _ => .activeWrap id none

inductive ReopenedBoard where
  | admitting (rows : List MixedRow)
  | planReview (rows : List MixedRow) (phase : WorkflowRecords.Review)
  | transfer (rows : List MixedRow) (git : GroupPushRecovery.Snapshot)
  | wrap (slots : List ReopenedSlot)

inductive AdmitMixedRow : MixedRow → MixedRow → Prop
  | reopenWithdrawn (id : Nat) {s t : WithdrawalRetention.Store}
      (cmd : WithdrawalRetention.Command s t) :
      AdmitMixedRow (.historicalWithdrawn id s) (.historicalWithdrawn id t)
  | advanceActive (id : Nat) (g : Goal) {i j : WorkflowRecords.Intake}
      (hOk : WorkflowRecords.admission i j = true) :
      AdmitMixedRow (.active id g i) (.active id g j)
  | archiveActive (id : Nat) {i : WorkflowRecords.Intake} (stored : WorkflowRecords.Cancellation)
      (hOk : WorkflowRecords.archiveWrite i .cancelled true .authorized = some stored.val) :
      AdmitMixedRow (.active id .cancel i) (.activeWithdrawn id stored)

inductive WrapMixedSlot : ReopenedSlot → ReopenedSlot → Prop
  | advanceActive (id : Nat) {i j : WorkflowRecords.Wrap}
      (hOk : WorkflowRecords.wrapStep i j = true) :
      WrapMixedSlot (.activeWrap id (some i)) (.activeWrap id (some j))

def rowReadyForNextPlan : MixedRow → Prop
  | .historicalDone _ => True
  | .historicalWithdrawn _ store =>
      store.reopened = true ∧ WithdrawalRetention.read store = some WorkflowRecords.authorized.val
  | .active _ .deliver .review => True
  | .active _ _ _ => False
  | .activeWithdrawn _ stored => WorkflowRecords.readsCancelled stored.val = true

def rowPassesMemberDelivery : MixedRow → Prop
  | .historicalDone _ =>
      mdHistoricalOk true false true true = true ∧
      mdDeliverAction false false true true true true = some (enumV 0) ∧
      mdContributes false true true true true = false
  | .historicalWithdrawn _ store =>
      store.reopened = true ∧
      WithdrawalRetention.read store = some WorkflowRecords.authorized.val ∧
      mdDeliverAction false true true true true false = some (enumV 0)
  | .activeWithdrawn _ stored =>
      WorkflowRecords.readsCancelled stored.val = true ∧
      mdDeliverAction false true true true true false = some (enumV 0)
  | .active _ .deliver .review =>
      mdDeliverAction true false true true true false = some (enumV 5) ∧
      mdContributes true true true true false = true
  | .active _ _ _ => False

inductive ReopenedStep : ReopenedBoard → ReopenedBoard → Prop
  | admitRow {xs ys : List MixedRow} (h : One AdmitMixedRow xs ys) :
      ReopenedStep (.admitting xs) (.admitting ys)
  | openNextPlan {rows : List MixedRow}
      (hReady : ∀ r ∈ rows, rowReadyForNextPlan r)
      (hLive : 0 < activeContributorCount rows)
      (hSuff : mdSufficientDeliveries true = true)
      (hOpen : WorkflowRecords.openReview = true) :
      ReopenedStep (.admitting rows) (.planReview rows .running)
  | publishNextPlan {rows : List MixedRow}
      (hPub : WorkflowRecords.publicationOK = true) :
      ReopenedStep (.planReview rows .running) (.planReview rows .published)
  | closeNextPlan {rows : List MixedRow}
      (hClose : WorkflowRecords.closeOK (activeContributorCount rows) = true) :
      ReopenedStep (.planReview rows .published) (.planReview rows .closed)
  | sealNextPlan {rows : List MixedRow}
      (hSeal : WorkflowRecords.sealOK = true) :
      ReopenedStep (.planReview rows .closed) (.planReview rows .sealed)
  | reserveMixed {rows : List MixedRow}
      (hMD : ∀ r ∈ rows, rowPassesMemberDelivery r)
      (hSuff : mdSufficientDeliveries (decide (0 < activeContributorCount rows)) = true)
      (hRes : WorkflowRecords.reserveOK (activeContributorCount rows) = true) :
      ReopenedStep (.planReview rows .sealed) (.transfer rows GroupPushRecovery.start)
  | transport {rows : List MixedRow} {s t : GroupPushRecovery.Snapshot}
      (op : GroupPushRecovery.Op) (hOk : GroupPushRecovery.transferNext s op = some t) :
      ReopenedStep (.transfer rows s) (.transfer rows t)
  | confirmReceipts {rows : List MixedRow} {s : GroupPushRecovery.Snapshot}
      (hReady : GroupPushRecovery.receiptReady s = true) :
      ReopenedStep (.transfer rows s) (.wrap (rows.map toInitialWrapSlot))
  | wrapActive {xs ys : List ReopenedSlot} (h : One WrapMixedSlot xs ys) :
      ReopenedStep (.wrap xs) (.wrap ys)

def slotOutcome : ReopenedSlot → Option Goal
  | .keptDone _ => some .deliver
  | .keptWithdrawn _ store =>
      if WithdrawalRetention.read store == some WorkflowRecords.authorized.val then some .cancel else none
  | .activeWrap _ none =>
      if WorkflowRecords.readsCancelled WorkflowRecords.authorized.val then some .cancel else none
  | .activeWrap _ (some .done) =>
      if WorkflowRecords.written then some .deliver else none
  | .activeWrap _ (some _) => none

def reopenedOutcomes : ReopenedBoard → Option (List Goal)
  | .wrap slots => slots.mapM slotOutcome
  | _ => none

def boardPreservesDoneAt (i : Nat) (rec : HistoricalDoneRecord) : ReopenedBoard → Prop
  | .admitting rows | .planReview rows _ | .transfer rows _ => rows[i]? = some (.historicalDone rec)
  | .wrap slots => slots[i]? = some (.keptDone rec)

private theorem one_preserves_fixed_at {α : Type} {r : α → α → Prop} {x : α} {xs ys : List α}
    (hNoStep : ∀ y, ¬ r x y) (h : One r xs ys) (i : Nat) (hAt : xs[i]? = some x) :
    ys[i]? = some x := by
  induction h generalizing i with
  | first e =>
    cases i with
    | zero => simp only [List.getElem?_cons_zero, Option.some.injEq] at hAt; subst hAt; exact False.elim (hNoStep _ e)
    | succ _ => simpa using hAt
  | later _ ih =>
    cases i with
    | zero => simpa using hAt
    | succ k => exact ih k (by simpa using hAt)

theorem historical_done_immutable_across_reopened_steps
    {b0 b1 : ReopenedBoard} (hPath : Path ReopenedStep b0 b1)
    (i : Nat) (rec : HistoricalDoneRecord) (h0 : boardPreservesDoneAt i rec b0) :
    boardPreservesDoneAt i rec b1 := by
  induction hPath with
  | nil => exact h0
  | cons st _ ih =>
    apply ih
    cases st with
    | admitRow hOne => exact one_preserves_fixed_at (fun _ e => by cases e) hOne i h0
    | confirmReceipts _ => simp only [boardPreservesDoneAt] at h0 ⊢; simp [List.getElem?_map, h0, toInitialWrapSlot]
    | wrapActive hOne => exact one_preserves_fixed_at (fun _ e => by cases e) hOne i h0
    | _ => exact h0

def initialRowOfHistorical : HistoricalMember → MixedRow
  | .withdrawn id store _ => .historicalWithdrawn id store
  | .completed rec => .historicalDone rec

def initialRowsOfAdded (base : Nat) : List Goal → List MixedRow
  | [] => []
  | g :: gs => .active base g .backlog :: initialRowsOfAdded (base + 1) gs

def initialMixedRows (hs : List HistoricalMember) (added : List Goal) : List MixedRow :=
  hs.map initialRowOfHistorical ++ initialRowsOfAdded hs.length added

private theorem one_append_left {r : α → α → Prop} {xs ys : List α} (zs : List α)
    (h : Path (One r) xs ys) : Path (One r) (xs ++ zs) (ys ++ zs) := by
  induction h with
  | nil => exact .nil _
  | cons e _ ih =>
    have hLift : ∀ {a b : List α}, One r a b → One r (a ++ zs) (b ++ zs) := fun oe => by
      induction oe with | first step => exact .first step | later _ iho => exact .later iho
    exact .cons (hLift e) ih

private theorem one_append_right {r : α → α → Prop} (xs : List α) {ys zs : List α}
    (h : Path (One r) ys zs) : Path (One r) (xs ++ ys) (xs ++ zs) := by
  induction xs with | nil => exact h | cons a _ ih => exact ih.lift (a :: ·) One.later

private theorem reopen_historical_prefix (hs : List HistoricalMember) :
    ∃ rowsH,
      Path (One AdmitMixedRow) (hs.map initialRowOfHistorical) rowsH ∧
      rowsH.length = hs.length ∧
      (∀ r ∈ rowsH, rowReadyForNextPlan r ∧ rowPassesMemberDelivery r) ∧
      (∀ r ∈ rowsH, r.isActiveContributor = false) ∧
      (∀ i (hi : i < hs.length), match hs[i]'hi with
        | .completed rec => rowsH[i]? = some (.historicalDone rec)
        | .withdrawn id store _ =>
            ∃ store', rowsH[i]? = some (.historicalWithdrawn id store') ∧
              Path WithdrawalRetention.Command store store' ∧
              store'.reopened = true ∧
              WithdrawalRetention.read store' = some WorkflowRecords.authorized.val) ∧
      (rowsH.map MixedRow.goal = hs.map HistoricalMember.goal) := by
  induction hs with
  | nil => exact ⟨[], .nil _, rfl, (fun _ h => by cases h), (fun _ h => by cases h), (fun _ hi => by cases hi), rfl⟩
  | cons hd tl ih =>
    obtain ⟨rowsT, hPathT, hLenT, hReadyT, hNoActT, hAtT, hGoalsT⟩ := ih
    cases hd with
    | completed rec =>
      refine ⟨.historicalDone rec :: rowsT, hPathT.lift (.historicalDone rec :: ·) One.later,
        by simp [hLenT], fun r hr => ?_, fun r hr => ?_, fun i hi => ?_, by simp [HistoricalMember.goal, MixedRow.goal, hGoalsT]⟩
      · rcases List.mem_cons.mp hr with rfl | hIn
        · exact ⟨trivial, by decide, by decide, by decide⟩
        · exact hReadyT r hIn
      · rcases List.mem_cons.mp hr with rfl | hIn
        · rfl
        · exact hNoActT r hIn
      · cases i with | zero => rfl | succ k => exact hAtT k (Nat.lt_of_succ_lt_succ hi)
    | withdrawn id store trace =>
      obtain ⟨store', hCmd, hReop⟩ : ∃ t, Path WithdrawalRetention.Command store t ∧ t.reopened = true := by
        obtain ⟨o, r, active⟩ := store; cases active with
        | false => exact ⟨_, .cons .reopen (.nil _), rfl⟩
        | true => exact ⟨_, .nil _, rfl⟩
      have hRead := (WithdrawalRetention.preserves_original hCmd).symm.trans (WithdrawalRetention.preserves_original trace).symm
      refine ⟨.historicalWithdrawn id store' :: rowsT,
        ((hCmd.lift (MixedRow.historicalWithdrawn id) (AdmitMixedRow.reopenWithdrawn id)).lift (· :: tl.map initialRowOfHistorical) One.first).append
          (hPathT.lift (.historicalWithdrawn id store' :: ·) One.later),
        by simp [hLenT], fun r hr => ?_, fun r hr => ?_, fun i hi => ?_, by simp [HistoricalMember.goal, MixedRow.goal, hGoalsT]⟩
      · rcases List.mem_cons.mp hr with rfl | hIn
        · exact ⟨⟨hReop, hRead⟩, ⟨hReop, hRead, by decide⟩⟩
        · exact hReadyT r hIn
      · rcases List.mem_cons.mp hr with rfl | hIn
        · rfl
        · exact hNoActT r hIn
      · cases i with | zero => exact ⟨store', rfl, hCmd, hReop, hRead⟩ | succ k => exact hAtT k (Nat.lt_of_succ_lt_succ hi)

private def readyAddedRows (base : Nat) : List Goal → List MixedRow
  | [] => []
  | .deliver :: gs => .active base .deliver .review :: readyAddedRows (base + 1) gs
  | .cancel :: gs => .activeWithdrawn base WorkflowRecords.authorized :: readyAddedRows (base + 1) gs

private theorem admit_added_rows (base : Nat) (added : List Goal) :
    Path (One AdmitMixedRow) (initialRowsOfAdded base added) (readyAddedRows base added) ∧
    (readyAddedRows base added).length = added.length ∧
    (∀ r ∈ readyAddedRows base added, rowReadyForNextPlan r ∧ rowPassesMemberDelivery r) ∧
    activeContributorCount (readyAddedRows base added) = added.count .deliver ∧
    (readyAddedRows base added).map MixedRow.goal = added ∧
    (∀ j (hj : j < added.length),
      (readyAddedRows base added)[j]? =
        match added[j]'hj with
        | .deliver => some (.active (base + j) .deliver .review)
        | .cancel => some (.activeWithdrawn (base + j) WorkflowRecords.authorized)) := by
  induction added generalizing base with
  | nil => exact ⟨.nil _, rfl, (fun _ h => by cases h), rfl, rfl, (fun _ hj => by cases hj)⟩
  | cons g gs ih =>
    obtain ⟨hTail, hLen, hReady, hCnt, hGoals, hAt⟩ := ih (base + 1)
    cases g with
    | deliver =>
      obtain ⟨a, b, c⟩ := WorkflowRecords.intake_checked
      have hOne : Path AdmitMixedRow (.active base .deliver .backlog) (.active base .deliver .review) :=
        .cons (.advanceActive base .deliver a) (.cons (.advanceActive base .deliver b) (.cons (.advanceActive base .deliver c) (.nil _)))
      refine ⟨(hOne.lift (· :: initialRowsOfAdded (base + 1) gs) One.first).append (hTail.lift (.active base .deliver .review :: ·) One.later),
        by simp [readyAddedRows, hLen],
        fun r hr => (List.mem_cons.mp hr).elim (fun h => h ▸ ⟨trivial, by decide, by decide⟩) (hReady r),
        by unfold activeContributorCount at hCnt ⊢; simp [readyAddedRows, MixedRow.isActiveContributor, List.filter_cons, hCnt, List.count_cons_self],
        by simp [readyAddedRows, MixedRow.goal, hGoals], fun j hj => ?_⟩
      cases j with
      | zero => simp [readyAddedRows]
      | succ k => simpa [readyAddedRows, show base + 1 + k = base + (k + 1) by omega] using hAt k (Nat.lt_of_succ_lt_succ hj)
    | cancel =>
      have hOne : Path AdmitMixedRow (.active base .cancel .backlog) (.activeWithdrawn base WorkflowRecords.authorized) :=
        .cons (.archiveActive base WorkflowRecords.authorized (WorkflowRecords.withdrawal_checked .backlog)) (.nil _)
      refine ⟨(hOne.lift (· :: initialRowsOfAdded (base + 1) gs) One.first).append (hTail.lift (.activeWithdrawn base WorkflowRecords.authorized :: ·) One.later),
        by simp [readyAddedRows, hLen],
        fun r hr => (List.mem_cons.mp hr).elim (fun h => h ▸ ⟨by change WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true; decide,
          by change WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true; decide, by decide⟩) (hReady r),
        by unfold activeContributorCount at hCnt ⊢; simp [readyAddedRows, MixedRow.isActiveContributor, hCnt, List.count_cons_of_ne],
        by simp [readyAddedRows, MixedRow.goal, hGoals], fun j hj => ?_⟩
      cases j with
      | zero => simp [readyAddedRows]
      | succ k => simpa [readyAddedRows, show base + 1 + k = base + (k + 1) by omega] using hAt k (Nat.lt_of_succ_lt_succ hj)

private def finishSlot : ReopenedSlot → ReopenedSlot
  | .keptDone rec => .keptDone rec
  | .keptWithdrawn id store => .keptWithdrawn id store
  | .activeWrap id (some _) => .activeWrap id (some .done)
  | .activeWrap id none => .activeWrap id none

private theorem finish_single_slot (s : ReopenedSlot) : Path WrapMixedSlot s (finishSlot s) := by
  obtain ⟨a, b, c, _⟩ := WorkflowRecords.wrap_checked
  cases s with
  | keptDone _ | keptWithdrawn _ _ => exact .nil _
  | activeWrap id w =>
    cases w with
    | none => exact .nil _
    | some st =>
      cases st with
      | waiting => exact .cons (.advanceActive id a) (.cons (.advanceActive id b) (.cons (.advanceActive id c) (.nil _)))
      | expired =>
        exact .cons (.advanceActive id WorkflowRecords.expired_checked.2)
          (.cons (.advanceActive id a) (.cons (.advanceActive id b) (.cons (.advanceActive id c) (.nil _))))
      | prepared => exact .cons (.advanceActive id b) (.cons (.advanceActive id c) (.nil _))
      | accepted => exact .cons (.advanceActive id c) (.nil _)
      | done => exact .nil _

private theorem finish_all_slots (xs : List ReopenedSlot) : Path (One WrapMixedSlot) xs (xs.map finishSlot) := by
  induction xs with
  | nil => exact .nil _
  | cons a xs ih => exact ((finish_single_slot a).lift (· :: xs) One.first).append (ih.lift (finishSlot a :: ·) One.later)

private theorem transfer_reopened_path (rows : List MixedRow) (ops : List GroupPushRecovery.Op)
    {s t : GroupPushRecovery.Snapshot} (ok : ops.foldlM GroupPushRecovery.transferNext s = some t) :
    Path ReopenedStep (.transfer rows s) (.transfer rows t) := by
  induction ops generalizing s with
  | nil => simp at ok; cases ok; exact .nil _
  | cons e _ ih =>
    cases hx : GroupPushRecovery.transferNext s e with
    | none => simp [List.foldlM_cons, hx] at ok
    | some _ => simp [List.foldlM_cons, hx] at ok; exact .cons (.transport e hx) (ih ok)

private theorem finished_rows_outcomes (rows : List MixedRow)
    (hReady : ∀ r ∈ rows, rowReadyForNextPlan r) :
    reopenedOutcomes (.wrap ((rows.map toInitialWrapSlot).map finishSlot)) = some (rows.map MixedRow.goal) := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    have hR := hReady r (by simp)
    have hRs := ih (fun x hx => hReady x (by simp [hx]))
    have hW := WorkflowRecords.wrap_checked.2.2.2
    have hCan : WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true := by decide
    cases r with
    | historicalDone _ =>
      simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons, slotOutcome, MixedRow.goal, bind, Option.bind, pure] at hRs ⊢
      rw [hRs]
    | historicalWithdrawn _ _ =>
      simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons, slotOutcome, MixedRow.goal, hR.2, beq_self_eq_true, ↓reduceIte, bind, Option.bind, pure] at hRs ⊢
      rw [hRs]
    | active _ g st =>
      cases g with
      | deliver =>
        cases st <;> try cases hR
        simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons, slotOutcome, MixedRow.goal, hW, ↓reduceIte, bind, Option.bind, pure] at hRs ⊢
        rw [hRs]
      | cancel => cases hR
    | activeWithdrawn _ _ =>
      simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons, slotOutcome, MixedRow.goal, hCan, ↓reduceIte, bind, Option.bind, pure] at hRs ⊢
      rw [hRs]

theorem reopened_group_multi_member_delivery (hs : List HistoricalMember) (added : List Goal)
    (hHistNonEmpty : hs ≠ []) (hAddedNonEmpty : added ≠ [])
    (hLiveAdded : 0 < added.count .deliver) :
    ∃ slotsFinal,
      Path ReopenedStep (.admitting (initialMixedRows hs added)) (.wrap slotsFinal) ∧
      reopenedOutcomes (.wrap slotsFinal) = some (hs.map HistoricalMember.goal ++ added) ∧
      (∀ i (hi : i < hs.length), match hs[i]'hi with
        | .completed rec =>
            slotsFinal[i]? = some (.keptDone rec) ∧
            mdHistoricalOk true false true true = true ∧
            mdDeliverAction false false true true true true = some (enumV 0) ∧
            mdContributes false true true true true = false
        | .withdrawn id store _ =>
            ∃ store', slotsFinal[i]? = some (.keptWithdrawn id store') ∧
              Path WithdrawalRetention.Command store store' ∧
              store'.reopened = true ∧
              WithdrawalRetention.read store' = some WorkflowRecords.authorized.val ∧
              mdDeliverAction false true true true true false = some (enumV 0)) ∧
      (∀ j (hj : j < added.length),
        slotsFinal[hs.length + j]? =
          match added[j]'hj with
          | .deliver => some (.activeWrap (hs.length + j) (some .done))
          | .cancel => some (.activeWrap (hs.length + j) none)) := by
  have _ := And.intro hHistNonEmpty hAddedNonEmpty
  obtain ⟨rowsH, hPathH, hLenH, hReadyH, hNoActH, hAtH, hGoalsH⟩ := reopen_historical_prefix hs
  obtain ⟨hPathA, _, hReadyA, hCntA, hGoalsA, hAtA⟩ := admit_added_rows hs.length added
  let rowsReady := rowsH ++ readyAddedRows hs.length added
  have hAllReady : ∀ r ∈ rowsReady, rowReadyForNextPlan r := fun r hr =>
    (List.mem_append.mp hr).elim (fun h => (hReadyH r h).1) (fun h => (hReadyA r h).1)
  have hAllMD : ∀ r ∈ rowsReady, rowPassesMemberDelivery r := fun r hr =>
    (List.mem_append.mp hr).elim (fun h => (hReadyH r h).2) (fun h => (hReadyA r h).2)
  have hCnt : activeContributorCount rowsReady = added.count .deliver := by
    have hFilt : rowsH.filter MixedRow.isActiveContributor = [] := List.filter_eq_nil_iff.mpr fun r hr => by simp [hNoActH r hr]
    simp [rowsReady, activeContributorCount, List.filter_append, hFilt, ← hCntA]
  have hPos : 0 < activeContributorCount rowsReady := hCnt.symm ▸ hLiveAdded
  obtain ⟨n, hn⟩ : ∃ n, activeContributorCount rowsReady = n + 1 := ⟨_, (Nat.sub_add_cancel hPos).symm⟩
  obtain ⟨hOpenRev, hPubOk, hSealOk⟩ := WorkflowRecords.review_checked
  obtain ⟨hCloseOk, hResOk⟩ := WorkflowRecords.count_checked n
  obtain ⟨ops, _, hFold, hGitReady⟩ := GroupPushRecovery.transfer_can_confirm GroupPushRecovery.Reachable.initial
  let slotsFinal := (rowsReady.map toInitialWrapSlot).map finishSlot
  refine ⟨slotsFinal,
    (((one_append_left (initialRowsOfAdded hs.length added) hPathH).append (one_append_right rowsH hPathA)).lift
        ReopenedBoard.admitting ReopenedStep.admitRow).append
      (.cons (.openNextPlan hAllReady hPos (by decide) hOpenRev)
        (.cons (.publishNextPlan hPubOk) (.cons (.closeNextPlan (hn ▸ hCloseOk)) (.cons (.sealNextPlan hSealOk)
          (.cons (.reserveMixed hAllMD (by rw [decide_eq_true hPos]; decide) (hn ▸ hResOk))
            ((transfer_reopened_path rowsReady ops hFold).append
              (.cons (.confirmReceipts hGitReady)
                ((finish_all_slots (rowsReady.map toInitialWrapSlot)).lift ReopenedBoard.wrap ReopenedStep.wrapActive)))))))),
    by rw [finished_rows_outcomes rowsReady hAllReady]; simp [rowsReady, List.map_append, hGoalsH, hGoalsA],
    fun i hi => ?_, fun j hj => ?_⟩
  · have hSlotEq : slotsFinal[i]? = (rowsH[i]?).map (fun r => finishSlot (toInitialWrapSlot r)) := by
      dsimp only [slotsFinal, rowsReady]; rw [List.getElem?_map, List.getElem?_map, List.getElem?_append_left (hLenH.symm ▸ hi), Option.map_map]; rfl
    generalize hElem : hs[i]'hi = elem
    have hSpec := hAtH i hi; rw [hElem] at hSpec
    cases elem with
    | completed rec => rw [hSlotEq, hSpec]; exact ⟨rfl, by decide, by decide, by decide⟩
    | withdrawn id store trace => obtain ⟨store', hRow, hCmd, hReop, hRd⟩ := hSpec; rw [hSlotEq, hRow]; exact ⟨store', rfl, hCmd, hReop, hRd, by decide⟩
  · have hSlotEq : slotsFinal[hs.length + j]? = ((readyAddedRows hs.length added)[j]?).map (fun r => finishSlot (toInitialWrapSlot r)) := by
      have hIdx : hs.length + j = rowsH.length + j := by rw [hLenH]
      rw [hIdx]; dsimp only [slotsFinal, rowsReady]
      rw [List.getElem?_map, List.getElem?_map, List.getElem?_append_right (Nat.le_add_right _ _), Nat.add_sub_cancel_left, Option.map_map]; rfl
    rw [hSlotEq, hAtA j hj]; cases added[j]'hj <;> rfl

theorem witness_reopened_group_mixed_historical_and_new :
    let doneSnap : ReviewedDelivery.DeliverySnapshot :=
      ⟨[("column", enumV 4), ("result", enumV 1), ("excluded", boolV false)],
       [("rec", enumV 1), ("rgen", natV 1), ("rrev", natV 1), ("latest", enumV 1), ("everDelivered", boolV true)],
       []⟩
    let doneRec : HistoricalDoneRecord :=
      ⟨0, 5, 1, 777, doneSnap, rfl, rfl, rfl, by decide⟩
    let hDone : HistoricalMember := .completed doneRec
    let hW1 : HistoricalMember :=
      .withdrawn 1 ⟨none, some WorkflowRecords.authorized.val, true⟩ WithdrawalRetention.cleanup_reopen
    let hW2 : HistoricalMember :=
      .withdrawn 2 ⟨none, some WorkflowRecords.authorized.val, true⟩ WithdrawalRetention.cleanup_reopen
    let hs := [hDone, hW1, hW2]
    ∃ slotsFinal,
      Path ReopenedStep (.admitting (initialMixedRows hs [.deliver, .deliver])) (.wrap slotsFinal) ∧
      reopenedOutcomes (.wrap slotsFinal) = some [.deliver, .cancel, .cancel, .deliver, .deliver] ∧
      slotsFinal[0]? = some (.keptDone doneRec) ∧
      mdHistoricalOk true false true true = true ∧
      mdDeliverAction false false true true true true = some (enumV 0) ∧
      mdContributes false true true true true = false ∧
      slotsFinal[3]? = some (.activeWrap 3 (some .done)) ∧
      slotsFinal[4]? = some (.activeWrap 4 (some .done)) := by
  intro doneSnap doneRec hDone hW1 hW2 hs
  obtain ⟨slotsFinal, hPath, hOut, hHistAt, hAddAt⟩ :=
    reopened_group_multi_member_delivery hs [.deliver, .deliver] (by decide) (by decide) (by decide)
  obtain ⟨hAt0, hMdH, hMdSkip, hMdNoC⟩ := hHistAt 0 (by decide)
  exact ⟨slotsFinal, hPath, hOut, hAt0, hMdH, hMdSkip, hMdNoC, hAddAt 0 (by decide), hAddAt 1 (by decide)⟩

def auditedReopen : List Lean.Name := [
  ``member_delivery_mixed_roster_kernel_facts,
  ``historical_done_immutable_across_reopened_steps,
  ``reopened_group_multi_member_delivery,
  ``witness_reopened_group_mixed_historical_and_new
]

end KanderFormal.Proofs.DynamicRosterReopen

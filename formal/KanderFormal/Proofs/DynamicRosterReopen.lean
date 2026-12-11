import KanderFormal.Machines.MemberDelivery
import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.WithdrawalRetention

/-!
Group D2 Part 3 (`PMQA-004` / AC8): cross-plan reopened-group delivery with
historical completed (`done`) AND historical archived/pruned (`cancelled`)
members carried directly as NON-CONTRIBUTING rows in the SAME reservation
roster alongside newly added active contributors.

Key faithfulness properties:
1. Every historical `done` card carries its original `HistoricalDoneRecord`
   (`id`, `revision`, `generation`, `bodyDigest`, `DeliverySnapshot` with
   `column = 4`, `result = completed`, `excluded = false`, published delivery)
   and is evaluated directly by `Machines.MemberDelivery.memberDeliveryMachine`
   (`historical = true`, `memberAction(deliver, named=false, excluded=false,
   closed=true, sameTarget=true, grouped=true, historical=true) = ActionSkip`,
   `contributes = false`).
2. Historical `done` rows NEVER re-enter review, NEVER contribute as review
   candidates, and NEVER wrap up. A structural invariance theorem proves that
   along EVERY `ReopenedStep` path, every `.historicalDone rec` row stays
   strictly identical (`=`) to its original record all the way to the delivery
   endpoint.
3. Historical archived/pruned rows reopen their `WithdrawalRetention.Store`
   preserving `WithdrawalRetention.read = some authorized.val`, evaluate to
   `ActionSkip` in `Machines.MemberDelivery`, and carry their reopened store
   unchanged to the delivery endpoint.
4. Negative control: omitting a non-historical live unexcluded member yields
   `ActionMissingDelivery` (`enumV 4`), NOT `ActionSkip` (`enumV 0`).
-/
namespace KanderFormal.Proofs.DynamicRosterReopen

open KanderFormal
open KanderFormal.Proofs.WorkflowProgress

/-! ## Production `Machines.MemberDelivery` evaluators -/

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

/-- Kernel checks directly on `Machines.MemberDelivery.memberDeliveryMachine`:
- Historical `done` card: `historical = true`, `memberAction = skip` (`enumV 0`),
  `contributes = false`.
- Historical withdrawn/excluded card: `memberAction = skip` (`enumV 0`) for any
  `closed`/`sameTarget`.
- Active contributing card: `memberAction = checkPublication` (`enumV 5`),
  `contributes = true`.
- Negative control: omitting a non-historical live unexcluded card yields
  `missingDelivery` (`enumV 4`), never `skip` (`enumV 0`). -/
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

/-! ## Mixed reopened-group roster model -/

/-- Exact immutable prior terminal `done` record carried across group reopening
and subsequent cross-plan group delivery. -/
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

/-- Historical member carried into a reopened group: either an archived/pruned
member whose authorized cancellation survives cleanup/reopen (`WithdrawalRetention`),
or a previously completed (`done`) member with its exact immutable `HistoricalDoneRecord`. -/
inductive HistoricalMember where
  | withdrawn (id : Nat)
      (store : WithdrawalRetention.Store)
      (trace : Path WithdrawalRetention.Command ⟨some WorkflowRecords.authorized.val, none, false⟩ store)
  | completed (rec : HistoricalDoneRecord)

def HistoricalMember.goal : HistoricalMember → Goal
  | .withdrawn .. => .cancel
  | .completed .. => .deliver

/-- One row in the unified reopened-group reservation roster.
Historical `done` and `withdrawn` rows carry their exact prior records and NEVER
enter review, contribute to review closure, or wrap up. -/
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

/-- Delivery-endpoint slot after group integration confirmation:
- `.keptDone rec`: original historical `done` record preserved verbatim (no wrap-up).
- `.keptWithdrawn id store`: original historical withdrawn record preserved verbatim (no wrap-up).
- `.activeWrap id w`: newly added member wrapping up (`waiting → done`) or newly archived (`none`). -/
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

/-- Unified cross-plan reopened-group state carrying the FULL mixed roster
(historical `done`, historical withdrawn, and active newly added members)
through admission, next-plan review, `MemberDelivery`-checked reservation,
Git push recovery, receipt confirmation, and active-only wrap-up. -/
inductive ReopenedBoard where
  | admitting (rows : List MixedRow)
  | planReview (rows : List MixedRow) (phase : WorkflowRecords.Review)
  | transfer (rows : List MixedRow) (git : GroupPushRecovery.Snapshot)
  | wrap (slots : List ReopenedSlot)

/-- Single-row admission step on the mixed roster:
- Reopens a `.historicalWithdrawn` store via `WithdrawalRetention.Command`.
- Advances an `.active` card via `WorkflowRecords.admission` or archives a
  cancelled `.active` card via `WorkflowRecords.archiveWrite`.
- Has NO rule that modifies, moves, or reviews `.historicalDone rec`. -/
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

/-- Single-slot wrap-up step: ONLY `.activeWrap id (some i)` wraps up;
`.keptDone rec` and `.keptWithdrawn id store` NEVER change. -/
inductive WrapMixedSlot : ReopenedSlot → ReopenedSlot → Prop
  | advanceActive (id : Nat) {i j : WorkflowRecords.Wrap}
      (hOk : WorkflowRecords.wrapStep i j = true) :
      WrapMixedSlot (.activeWrap id (some i)) (.activeWrap id (some j))

/-- Per-row readiness predicate before opening the next plan on the reopened group. -/
def rowReadyForNextPlan : MixedRow → Prop
  | .historicalDone _ => True
  | .historicalWithdrawn _ store =>
      store.reopened = true ∧ WithdrawalRetention.read store = some WorkflowRecords.authorized.val
  | .active _ .deliver .review => True
  | .active _ _ _ => False
  | .activeWithdrawn _ stored => WorkflowRecords.readsCancelled stored.val = true

/-- Per-row `Machines.MemberDelivery` check executed during group delivery
reservation on the FULL mixed roster:
- `.historicalDone rec`: `historical = true`, `memberAction = ActionSkip` (`enumV 0`),
  `contributes = false` (NON-CONTRIBUTING!).
- `.historicalWithdrawn _ store`: `memberAction = ActionSkip` (`enumV 0`),
  authorized cancellation preserved.
- `.activeWithdrawn _ stored`: `memberAction = ActionSkip` (`enumV 0`),
  authorized cancellation preserved.
- `.active _ .deliver .review`: `memberAction = ActionCheckPublication` (`enumV 5`),
  `contributes = true` (CONTRIBUTING!). -/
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

/-- End-to-end transition relation for a reopened group's cross-plan delivery. -/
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

/-- Outcomes projection on the unified reopened-group delivery endpoint:
- `.keptDone rec`: contributes `.deliver` ONLY from its intact immutable
  `HistoricalDoneRecord` (never re-wrapped).
- `.keptWithdrawn _ store`: contributes `.cancel` ONLY if `WithdrawalRetention.read`
  still reads `authorized.val`.
- `.activeWrap _ (some .done)`: contributes `.deliver` when `WorkflowRecords.written`.
- `.activeWrap _ none`: contributes `.cancel` when `readsCancelled authorized.val`. -/
def slotOutcome : ReopenedSlot → Option Goal
  | .keptDone _ => some .deliver
  | .keptWithdrawn _ store =>
      if WithdrawalRetention.read store == some WorkflowRecords.authorized.val
      then some .cancel else none
  | .activeWrap _ none =>
      if WorkflowRecords.readsCancelled WorkflowRecords.authorized.val
      then some .cancel else none
  | .activeWrap _ (some .done) =>
      if WorkflowRecords.written then some .deliver else none
  | .activeWrap _ (some _) => none

def reopenedOutcomes : ReopenedBoard → Option (List Goal)
  | .wrap slots => slots.mapM slotOutcome
  | _ => none

/-! ## Structural immutability of historical `done` records across EVERY step -/

/-- Check that index `i` of a `ReopenedBoard` holds the exact original
`HistoricalDoneRecord` `rec` (either as `.historicalDone rec` before receipt
confirmation or as `.keptDone rec` in the final wrap state). -/
def boardPreservesDoneAt (i : Nat) (rec : HistoricalDoneRecord) : ReopenedBoard → Prop
  | .admitting rows | .planReview rows _ | .transfer rows _ =>
      rows[i]? = some (.historicalDone rec)
  | .wrap slots =>
      slots[i]? = some (.keptDone rec)

private theorem one_admit_preserves_done_at {xs ys : List MixedRow} (h : One AdmitMixedRow xs ys)
    (i : Nat) (rec : HistoricalDoneRecord) (hAt : xs[i]? = some (.historicalDone rec)) :
    ys[i]? = some (.historicalDone rec) := by
  induction h generalizing i with
  | first e =>
    cases i with
    | zero =>
      simp only [List.getElem?_cons_zero, Option.some.injEq] at hAt
      subst hAt; cases e
    | succ k => simpa using hAt
  | later _ ih =>
    cases i with
    | zero => simpa using hAt
    | succ k => exact ih k (by simpa using hAt)

private theorem one_wrap_preserves_done_at {xs ys : List ReopenedSlot} (h : One WrapMixedSlot xs ys)
    (i : Nat) (rec : HistoricalDoneRecord) (hAt : xs[i]? = some (.keptDone rec)) :
    ys[i]? = some (.keptDone rec) := by
  induction h generalizing i with
  | first e =>
    cases i with
    | zero =>
      simp only [List.getElem?_cons_zero, Option.some.injEq] at hAt
      subst hAt; cases e
    | succ k => simpa using hAt
  | later _ ih =>
    cases i with
    | zero => simpa using hAt
    | succ k => exact ih k (by simpa using hAt)

/-- Structural safety invariant: along EVERY `ReopenedStep` path of arbitrary
length, every historical `done` record in the roster remains STRICTLY EQUAL
(`=`) to its original `HistoricalDoneRecord` (same `id`, `revision`,
`generation`, `bodyDigest`, and `DeliverySnapshot`) — it can NEVER be moved,
re-reviewed, re-delivered, or wrapped up. -/
theorem historical_done_immutable_across_reopened_steps
    {b0 b1 : ReopenedBoard} (hPath : Path ReopenedStep b0 b1)
    (i : Nat) (rec : HistoricalDoneRecord) (h0 : boardPreservesDoneAt i rec b0) :
    boardPreservesDoneAt i rec b1 := by
  induction hPath with
  | nil => exact h0
  | cons st _ ih =>
    apply ih
    cases st with
    | admitRow hOne => exact one_admit_preserves_done_at hOne i rec h0
    | openNextPlan _ _ _ _ => exact h0
    | publishNextPlan _ => exact h0
    | closeNextPlan _ => exact h0
    | sealNextPlan _ => exact h0
    | reserveMixed _ _ _ => exact h0
    | transport _ _ => exact h0
    | confirmReceipts _ =>
      simp only [boardPreservesDoneAt] at h0 ⊢
      simp [List.getElem?_map, h0, toInitialWrapSlot]
    | wrapActive hOne => exact one_wrap_preserves_done_at hOne i rec h0

/-! ## Generalized cross-plan reopened-group progress theorem -/

def initialRowOfHistorical : HistoricalMember → MixedRow
  | .withdrawn id store _ => .historicalWithdrawn id store
  | .completed rec => .historicalDone rec

def initialRowsOfAdded (base : Nat) : List Goal → List MixedRow
  | [] => []
  | g :: gs => .active base g .backlog :: initialRowsOfAdded (base + 1) gs

def initialMixedRows (hs : List HistoricalMember) (added : List Goal) : List MixedRow :=
  hs.map initialRowOfHistorical ++ initialRowsOfAdded hs.length added

private theorem can_reopen_store (s : WithdrawalRetention.Store) :
    ∃ t, Path WithdrawalRetention.Command s t ∧ t.reopened = true := by
  obtain ⟨o, r, active⟩ := s
  cases active with
  | false => exact ⟨_, .cons .reopen (.nil _), rfl⟩
  | true => exact ⟨_, .nil _, rfl⟩

private theorem one_append_left {r : α → α → Prop} {xs ys : List α} (zs : List α)
    (h : Path (One r) xs ys) : Path (One r) (xs ++ zs) (ys ++ zs) := by
  induction h with
  | nil => exact .nil _
  | cons e _ ih =>
    have hLift : ∀ {a b : List α}, One r a b → One r (a ++ zs) (b ++ zs) := by
      intro a b oe
      induction oe with
      | first step => exact .first step
      | later _ iho => exact .later iho
    exact .cons (hLift e) ih

private theorem one_append_right {r : α → α → Prop} (xs : List α) {ys zs : List α}
    (h : Path (One r) ys zs) : Path (One r) (xs ++ ys) (xs ++ zs) := by
  induction xs with
  | nil => exact h
  | cons a xs ih => exact ih.lift (a :: ·) One.later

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
  | nil =>
    exact ⟨[], .nil _, rfl, (fun _ h => by cases h), (fun _ h => by cases h),
      (fun _ hi => by cases hi), rfl⟩
  | cons hd tl ih =>
    obtain ⟨rowsT, hPathT, hLenT, hReadyT, hNoActT, hAtT, hGoalsT⟩ := ih
    cases hd with
    | completed rec =>
      refine ⟨.historicalDone rec :: rowsT, hPathT.lift (.historicalDone rec :: ·) One.later,
        by simp [hLenT], ?_, ?_, ?_, by simp [HistoricalMember.goal, MixedRow.goal, hGoalsT]⟩
      · intro r hr
        rcases List.mem_cons.mp hr with rfl | hIn
        · exact ⟨trivial, by decide, by decide, by decide⟩
        · exact hReadyT r hIn
      · intro r hr
        rcases List.mem_cons.mp hr with rfl | hIn
        · rfl
        · exact hNoActT r hIn
      · intro i hi
        cases i with
        | zero => rfl
        | succ k => exact hAtT k (Nat.lt_of_succ_lt_succ hi)
    | withdrawn id store trace =>
      obtain ⟨store', hCmd, hReop⟩ := can_reopen_store store
      have hRead : WithdrawalRetention.read store' = some WorkflowRecords.authorized.val :=
        (WithdrawalRetention.preserves_original hCmd).symm.trans
          (WithdrawalRetention.preserves_original trace).symm
      have hHeadPath : Path (One AdmitMixedRow)
          (.historicalWithdrawn id store :: tl.map initialRowOfHistorical)
          (.historicalWithdrawn id store' :: tl.map initialRowOfHistorical) :=
        (hCmd.lift (fun s => MixedRow.historicalWithdrawn id s) (fun c => AdmitMixedRow.reopenWithdrawn id c)).lift
          (· :: tl.map initialRowOfHistorical) One.first
      refine ⟨.historicalWithdrawn id store' :: rowsT,
        hHeadPath.append (hPathT.lift (.historicalWithdrawn id store' :: ·) One.later),
        by simp [hLenT], ?_, ?_, ?_, by simp [HistoricalMember.goal, MixedRow.goal, hGoalsT]⟩
      · intro r hr
        rcases List.mem_cons.mp hr with rfl | hIn
        · exact ⟨⟨hReop, hRead⟩, ⟨hReop, hRead, by decide⟩⟩
        · exact hReadyT r hIn
      · intro r hr
        rcases List.mem_cons.mp hr with rfl | hIn
        · rfl
        · exact hNoActT r hIn
      · intro i hi
        cases i with
        | zero => exact ⟨store', rfl, hCmd, hReop, hRead⟩
        | succ k => exact hAtT k (Nat.lt_of_succ_lt_succ hi)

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
  | nil =>
    exact ⟨.nil _, rfl, (fun _ h => by cases h), rfl, rfl, (fun _ hj => by cases hj)⟩
  | cons g gs ih =>
    obtain ⟨hTail, hLen, hReady, hCnt, hGoals, hAt⟩ := ih (base + 1)
    cases g with
    | deliver =>
      obtain ⟨a, b, c⟩ := WorkflowRecords.intake_checked
      have hOne : Path AdmitMixedRow (.active base .deliver .backlog) (.active base .deliver .review) :=
        .cons (.advanceActive base .deliver a) (.cons (.advanceActive base .deliver b)
          (.cons (.advanceActive base .deliver c) (.nil _)))
      refine ⟨(hOne.lift (· :: initialRowsOfAdded (base + 1) gs) One.first).append
        (hTail.lift (.active base .deliver .review :: ·) One.later),
        by simp [readyAddedRows, hLen], ?_, ?_, by simp [readyAddedRows, MixedRow.goal, hGoals], ?_⟩
      · intro r hr
        rcases List.mem_cons.mp hr with rfl | hIn
        · exact ⟨trivial, by decide, by decide⟩
        · exact hReady r hIn
      · unfold activeContributorCount at hCnt ⊢
        simp [readyAddedRows, MixedRow.isActiveContributor, List.filter_cons, hCnt, List.count_cons_self]
      · intro j hj
        cases j with
        | zero => simp [readyAddedRows]
        | succ k =>
          have hStep := hAt k (Nat.lt_of_succ_lt_succ hj)
          have hIdx : base + 1 + k = base + (k + 1) := by omega
          simpa [readyAddedRows, hIdx] using hStep
    | cancel =>
      have hOne : Path AdmitMixedRow (.active base .cancel .backlog)
          (.activeWithdrawn base WorkflowRecords.authorized) :=
        .cons (.archiveActive base WorkflowRecords.authorized (WorkflowRecords.withdrawal_checked .backlog))
          (.nil _)
      refine ⟨(hOne.lift (· :: initialRowsOfAdded (base + 1) gs) One.first).append
        (hTail.lift (.activeWithdrawn base WorkflowRecords.authorized :: ·) One.later),
        by simp [readyAddedRows, hLen], ?_, ?_, by simp [readyAddedRows, MixedRow.goal, hGoals], ?_⟩
      · intro r hr
        rcases List.mem_cons.mp hr with rfl | hIn
        · exact ⟨by change WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true; decide,
            by change WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true; decide, by decide⟩
        · exact hReady r hIn
      · unfold activeContributorCount at hCnt ⊢
        simp [readyAddedRows, MixedRow.isActiveContributor, hCnt, List.count_cons_of_ne]
      · intro j hj
        cases j with
        | zero => simp [readyAddedRows]
        | succ k =>
          have hStep := hAt k (Nat.lt_of_succ_lt_succ hj)
          have hIdx : base + 1 + k = base + (k + 1) := by omega
          simpa [readyAddedRows, hIdx] using hStep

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

private theorem finish_all_slots (xs : List ReopenedSlot) :
    Path (One WrapMixedSlot) xs (xs.map finishSlot) := by
  induction xs with
  | nil => exact .nil _
  | cons a xs ih =>
    exact ((finish_single_slot a).lift (· :: xs) One.first).append (ih.lift (finishSlot a :: ·) One.later)

private theorem transfer_reopened_path (rows : List MixedRow) (ops : List GroupPushRecovery.Op)
    {s t : GroupPushRecovery.Snapshot}
    (ok : ops.foldlM GroupPushRecovery.transferNext s = some t) :
    Path ReopenedStep (.transfer rows s) (.transfer rows t) := by
  induction ops generalizing s with
  | nil => simp at ok; cases ok; exact .nil _
  | cons e es ih =>
    cases hx : GroupPushRecovery.transferNext s e with
    | none => simp [List.foldlM_cons, hx] at ok
    | some u =>
      simp [List.foldlM_cons, hx] at ok
      exact .cons (.transport e hx) (ih ok)

private theorem active_count_append_no_active (xs ys : List MixedRow)
    (hNo : ∀ r ∈ xs, r.isActiveContributor = false) :
    activeContributorCount (xs ++ ys) = activeContributorCount ys := by
  have hFilt : xs.filter MixedRow.isActiveContributor = [] := by
    apply List.filter_eq_nil_iff.mpr
    intro r hr; simp [hNo r hr]
  simp [activeContributorCount, List.filter_append, hFilt]

private theorem finished_rows_outcomes (rows : List MixedRow)
    (hReady : ∀ r ∈ rows, rowReadyForNextPlan r) :
    reopenedOutcomes (.wrap ((rows.map toInitialWrapSlot).map finishSlot)) =
      some (rows.map MixedRow.goal) := by
  induction rows with
  | nil => rfl
  | cons r rs ih =>
    have hR := hReady r (by simp)
    have hRs := ih (fun x hx => hReady x (by simp [hx]))
    have hW := WorkflowRecords.wrap_checked.2.2.2
    have hCan : WorkflowRecords.readsCancelled WorkflowRecords.authorized.val = true := by decide
    cases r with
    | historicalDone rec =>
      simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons,
        slotOutcome, MixedRow.goal, bind, Option.bind, pure] at hRs ⊢
      rw [hRs]
    | historicalWithdrawn id store =>
      have hRd : WithdrawalRetention.read store = some WorkflowRecords.authorized.val := hR.2
      simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons,
        slotOutcome, MixedRow.goal, hRd, beq_self_eq_true, ↓reduceIte, bind, Option.bind, pure] at hRs ⊢
      rw [hRs]
    | active id g st =>
      cases g with
      | deliver =>
        cases st <;> try cases hR
        simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons,
          slotOutcome, MixedRow.goal, hW, ↓reduceIte, bind, Option.bind, pure] at hRs ⊢
        rw [hRs]
      | cancel => cases hR
    | activeWithdrawn id stored =>
      simp only [reopenedOutcomes, List.map_cons, toInitialWrapSlot, finishSlot, List.mapM_cons,
        slotOutcome, MixedRow.goal, hCan, ↓reduceIte, bind, Option.bind, pure] at hRs ⊢
      rw [hRs]

/-- Generalized multi-member cross-plan reopened-group delivery theorem (`PMQA-004`):
For ANY non-empty historical prefix `hs` (arbitrarily mixing `.completed` `done`
records and `.withdrawn` archived/pruned records) and ANY non-empty new-member
list `added` with at least one `.deliver` contributor (`0 < added.count .deliver`),
ONE continuous `ReopenedStep` path delivers the reopened group where:
1. Historical `done` rows pass `Machines.MemberDelivery` as NON-CONTRIBUTING
   (`historical = true`, `ActionSkip`, `contributes = false`) and NEVER enter
   review or wrap-up;
2. At the delivery endpoint `.wrap slotsFinal`, EVERY historical `done` member
   is STRICTLY EQUAL (`=`) to its original `HistoricalDoneRecord` (`revision`,
   `generation`, `bodyDigest`, `DeliverySnapshot`);
3. Every historical withdrawn member preserves `WithdrawalRetention.read = some authorized.val`
   as a non-contributing `ActionSkip` row;
4. Every newly added contributor wraps up to `some .done` and the combined
   outcome equals `some (hs.map HistoricalMember.goal ++ added)`. -/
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
  have _ := hHistNonEmpty
  have _ := hAddedNonEmpty
  obtain ⟨rowsH, hPathH, hLenH, hReadyH, hNoActH, hAtH, hGoalsH⟩ := reopen_historical_prefix hs
  obtain ⟨hPathA, hLenA, hReadyA, hCntA, hGoalsA, hAtA⟩ := admit_added_rows hs.length added
  let rowsReady := rowsH ++ readyAddedRows hs.length added
  have hAdmit : Path ReopenedStep (.admitting (initialMixedRows hs added)) (.admitting rowsReady) :=
    ((one_append_left (initialRowsOfAdded hs.length added) hPathH).append
      (one_append_right rowsH hPathA)).lift ReopenedBoard.admitting ReopenedStep.admitRow
  have hAllReady : ∀ r ∈ rowsReady, rowReadyForNextPlan r := by
    intro r hr
    rcases List.mem_append.mp hr with hInH | hInA
    · exact (hReadyH r hInH).1
    · exact (hReadyA r hInA).1
  have hAllMD : ∀ r ∈ rowsReady, rowPassesMemberDelivery r := by
    intro r hr
    rcases List.mem_append.mp hr with hInH | hInA
    · exact (hReadyH r hInH).2
    · exact (hReadyA r hInA).2
  have hCnt : activeContributorCount rowsReady = added.count .deliver := by
    rw [active_count_append_no_active rowsH (readyAddedRows hs.length added) hNoActH, hCntA]
  have hPos : 0 < activeContributorCount rowsReady := hCnt.symm ▸ hLiveAdded
  obtain ⟨n, hn⟩ : ∃ n, activeContributorCount rowsReady = n + 1 := ⟨_, (Nat.sub_add_cancel hPos).symm⟩
  obtain ⟨hOpenRev, hPubOk, hSealOk⟩ := WorkflowRecords.review_checked
  obtain ⟨hCloseOk, hResOk⟩ := WorkflowRecords.count_checked n
  have hCloseCnt : WorkflowRecords.closeOK (activeContributorCount rowsReady) = true := hn ▸ hCloseOk
  have hResCnt : WorkflowRecords.reserveOK (activeContributorCount rowsReady) = true := hn ▸ hResOk
  obtain ⟨ops, gitEnd, hFold, hGitReady⟩ :=
    GroupPushRecovery.transfer_can_confirm GroupPushRecovery.Reachable.initial
  let slotsFinal := (rowsReady.map toInitialWrapSlot).map finishSlot
  have hFull : Path ReopenedStep (.admitting (initialMixedRows hs added)) (.wrap slotsFinal) :=
    hAdmit.append
      (.cons (.openNextPlan hAllReady hPos (by decide) hOpenRev)
        (.cons (.publishNextPlan hPubOk)
          (.cons (.closeNextPlan hCloseCnt)
            (.cons (.sealNextPlan hSealOk)
              (.cons (.reserveMixed hAllMD (by simp [hPos]; decide) hResCnt)
                ((transfer_reopened_path rowsReady ops hFold).append
                  (.cons (.confirmReceipts hGitReady)
                    ((finish_all_slots (rowsReady.map toInitialWrapSlot)).lift
                      ReopenedBoard.wrap ReopenedStep.wrapActive))))))))
  have hOut : reopenedOutcomes (.wrap slotsFinal) = some (hs.map HistoricalMember.goal ++ added) := by
    rw [finished_rows_outcomes rowsReady hAllReady]
    simp [rowsReady, List.map_append, hGoalsH, hGoalsA]
  refine ⟨slotsFinal, hFull, hOut, ?_, ?_⟩
  · intro i hi
    have hiH : i < rowsH.length := hLenH.symm ▸ hi
    have hSlotEq : slotsFinal[i]? = (rowsH[i]?).map (fun r => finishSlot (toInitialWrapSlot r)) := by
      dsimp only [slotsFinal, rowsReady]
      rw [List.getElem?_map, List.getElem?_map, List.getElem?_append_left hiH, Option.map_map]
      rfl
    generalize hElem : hs[i]'hi = elem
    have hSpec := hAtH i hi
    rw [hElem] at hSpec
    cases elem with
    | completed rec =>
      rw [hSlotEq, hSpec]
      exact ⟨rfl, by decide, by decide, by decide⟩
    | withdrawn id store trace =>
      obtain ⟨store', hRow, hCmd, hReop, hRd⟩ := hSpec
      rw [hSlotEq, hRow]
      exact ⟨store', rfl, hCmd, hReop, hRd, by decide⟩
  · intro j hj
    have hIdx : hs.length + j = rowsH.length + j := by rw [hLenH]
    have hSlotEq : slotsFinal[hs.length + j]? =
        ((readyAddedRows hs.length added)[j]?).map (fun r => finishSlot (toInitialWrapSlot r)) := by
      rw [hIdx]
      dsimp only [slotsFinal, rowsReady]
      rw [List.getElem?_map, List.getElem?_map, List.getElem?_append_right (Nat.le_add_right _ _),
        Nat.add_sub_cancel_left, Option.map_map]
      rfl
    have hSpec := hAtA j hj
    rw [hSlotEq, hSpec]
    cases added[j]'hj <;> rfl

/-- Non-vacuous mixed historical witness (`PMQA-004`): 1 historical `done`
member (`id = 0, rev = 5, gen = 1, bodyDigest = 777`) + 2 historical
archived/pruned members (`id = 1, 2`) + 2 newly added contributors (`id = 3, 4`)
reopen and deliver across one continuous `ReopenedStep` path where the
historical `done` member is skipped as non-contributing and preserves its EXACT
`HistoricalDoneRecord` at the delivery endpoint. -/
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
  obtain ⟨slotsFinal, hPath, hOut, hHistAt, hAddAt⟩ :=
    reopened_group_multi_member_delivery hs [.deliver, .deliver] (by decide) (by decide) (by decide)
  obtain ⟨hAt0, hMdH, hMdSkip, hMdNoC⟩ := hHistAt 0 (by decide)
  have hAt3 := hAddAt 0 (by decide)
  have hAt4 := hAddAt 1 (by decide)
  exact ⟨slotsFinal, hPath, hOut, hAt0, hMdH, hMdSkip, hMdNoC, hAt3, hAt4⟩

def auditedReopen : List Lean.Name := [
  ``member_delivery_mixed_roster_kernel_facts,
  ``historical_done_immutable_across_reopened_steps,
  ``reopened_group_multi_member_delivery,
  ``witness_reopened_group_mixed_historical_and_new
]

end KanderFormal.Proofs.DynamicRosterReopen

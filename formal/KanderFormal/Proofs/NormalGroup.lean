import KanderFormal.Machines.CardLifecycle
import KanderFormal.Machines.Dispatch
import KanderFormal.Machines.MemberDelivery
import KanderFormal.Machines.ReviewDisposition
import KanderFormal.Machines.ReviewFindings
import KanderFormal.Machines.ReviewObligation
import KanderFormal.Machines.ReviewPlan
import KanderFormal.Machines.ReviewRun
import KanderFormal.Machines.ServerDelivery
import KanderFormal.Machines.ServerIntegration
import KanderFormal.Machines.WrapUpWitness

/-! A constructive trace through the normal, single-batch group workflow.
Each position in the member list is a distinct card, with its own card, publication and
dispatch. Plan and integration records belong to the whole group. Every kernel refusal
propagates through Option. Stable credentials, a passing external review with no findings,
matching Git observations, and successful file transactions are the environment inputs. -/
namespace KanderFormal.Proofs.NormalGroup

open KanderFormal Machines

private abbrev card := CardLifecycle.cardLifecycleMachine
private abbrev delivery := ServerDelivery.serverDeliveryMachine
private abbrev findings := ReviewFindings.reviewFindingsMachine
private abbrev disposition := ReviewDisposition.reviewDispositionMachine
private abbrev obligation := ReviewObligation.reviewObligationMachine
private abbrev plan := ReviewPlan.reviewPlanMachine
private abbrev review := ReviewRun.reviewRunMachine
private abbrev integration := ServerIntegration.serverIntegrationMachine
private abbrev member := MemberDelivery.memberDeliveryMachine
private abbrev dispatch := Dispatch.dispatchMachine
private abbrev witness := WrapUpWitness.wrapUpWitnessMachine

-- One batch, one generation and enough revision space for reserve, push and confirm.
private def limits : Params := fun key => if key == "maxRev" then 3 else 1
private def fresh (m : Machine) := initial m limits
private def act (m : Machine) (s : State) (name : String) (args : List Val) :=
  step m limits s ⟨name, args⟩
private def queried (m : Machine) (s : State) (name : String) : Bool :=
  ((m.queries.find? (fun q => q.name == name)).bind (evalQuery m limits s)) == some (boolV true)
/-- Read the obligation projection at its actual capacity, including plans
with multiple business batches and the board's spare slot. -/
def roleReady (s : State) : Bool :=
  match lookup "has" s with
  | some (.arr slots) =>
      let params : Params := fun _ => slots.length
      ((obligation.queries.find? (fun q => q.name == "doneReady")).bind (evalQuery obligation params s)) ==
        some (boolV true)
  | _ => false

private def has (s : State) (key : String) (v : Val) := lookup key s == some v
private def facts (xs : List Bool) := xs.map boolV
private abbrev yes := boolV true
private abbrev no := boolV false
private abbrev one := natV 1
private abbrev zero := natV 0

structure Contributor where
  lifecycle : State
  publication : State
  roles : State
  reviewCopy : State
  deriving DecidableEq

private def move (s : State) (column : Nat) := act card s "move" [enumV column, yes]

def contribute : Option Contributor := do
  let todo ← move (fresh card) 1
  let working ← move todo 2
  let publication ← act delivery (fresh delivery) "publish" [yes, yes, no, one, one, one, one]
  let submitted ← move working 3
  return ⟨submitted, publication, fresh obligation, fresh review⟩

private def openPlan := act plan (fresh plan) "create" ([one, no] ++ facts [true, true, true, true, true, true])

def startBatch := openPlan.bind fun p => act plan p "run" [zero]

def enroll (c : Contributor) : Option Contributor := do
  let bound ← act obligation c.roles "create" []
  let roles ← act obligation bound "addBatch" [yes, .set [true, false]]
  return {c with roles}

-- Finalization records a successful reviewer process. Findings are consumed separately.
def successfulRun : Option State := do
  let prepared ← act review (fresh review) "create" (facts [true, true, true, true])
  act review prepared "finalize" ([enumV 2, enumV 1] ++ facts [true, true, false, false, true, true])

def publishCopy (run : State) (c : Contributor) : Option Contributor := do
  let copy ← act review run "stage" (facts [true, true, false, has c.lifecycle "column" (enumV 3), true])
  return {c with reviewCopy := copy}

def closeMember (c : Contributor) : Option Contributor := do
  let pmqa := queried review c.reviewCopy "consumable"
  let conclusions := Val.set [pmqa, false]
  let roles ← act obligation c.roles "close" [zero, conclusions, conclusions]
  return {c with roles}

def closeBatch (p : State) (copies : List Contributor) : Option State := do
  let published := !copies.isEmpty && copies.all (fun c => queried review c.reviewCopy "consumable")
  let current := copies.all (fun c => roleReady c.roles)
  let view ← act plan p "aggregate" ([zero] ++ facts [published, true, true])
  act plan view "close" ([zero] ++ facts [true, true, published, true, current, true, true])

def sealBatch (closed : State) := act plan closed "seal" (facts [true, true, true, true])

private def closeAndSeal (p : State) (copies : List Contributor) := (closeBatch p copies).bind sealBatch

def closed (p : State) :=
  has p "planned" yes && has p "sealed" yes && queried plan p "allClosed"

private def eligibleWith (planned complete : Bool) (c : Contributor) : Bool := (do
  let entry ← act member (fresh member) "reviewEntry"
    (facts [planned, true, has c.lifecycle "excluded" yes, true, false, false])
  guard (has entry "gate" (enumV 0))
  let choice ← act member entry "memberAction"
    ([enumV 2] ++ facts [true, false, complete && roleReady c.roles, true, true, false])
  guard (has choice "action" (enumV 5))
  let _ ← act member choice "contributorStanding" (facts [has c.lifecycle "column" (enumV 3), true])
  act member choice "publication" (facts [queried delivery c.publication "delivered", false, true,
    has c.publication "rgen" one, true])).isSome

private abbrev eligible (p : State) := eligibleWith (has p "planned" yes) (closed p)

private def leaseArgs := [yes, one, one, yes, yes, one, yes, yes]
def reserveWithProgress (planned complete : Bool) (cs : List Contributor) : Option State := do
  let _ ← act member (fresh member) "sufficientDeliveries" [no, boolV (!cs.isEmpty)]
  let checked ← act integration (fresh integration) "claimGuard" [yes, yes, boolV (cs.all (eligibleWith planned complete))]
  act integration checked "claim" [zero, zero, yes, yes, no, yes, yes, one, enumV 3, no]

abbrev reserveGroup (p : State) := reserveWithProgress (has p "planned" yes) (closed p)

private def integrate (p : State) (cs : List Contributor) : Option State := do
  let reserved ← reserveGroup p cs
  let pushing ← act integration reserved "pushing" (leaseArgs ++ [one, yes, yes, yes])
  act integration pushing "confirm" (leaseArgs ++ [natV 2, yes, yes, yes, yes])

/-- Observations read from the resulting card, dispatch and witness records. -/
structure Outcome where
  column : Val
  completedReceipt : Val
  writtenWitness : Val
  deriving DecidableEq

def prepareWrap (p result : State) (listed : Bool) (c : Contributor) := do
  let _ ← act member (fresh member) "receiptMember"
    (facts [has result "phase" (enumV 3), has result "purpose" (enumV 3), listed])
  let verified ← act integration result "wrapUp"
    ([no, yes, yes, one] ++ facts [true, true, true, listed, closed p, true, true])
  let col := if has c.lifecycle "column" (enumV 3) then 1 else 2
  let round ← act dispatch (fresh dispatch) "prepare" [enumV 2, enumV col, yes, yes]
  return (verified, round)

def lateWrapRefused (round : State) :=
  (act dispatch round "accept" [one, one, yes, yes, no]).isNone

/-- End the expired binding. The next fresh dispatch ID is projected from
the now-unbound card, independently of the retained integration receipt. -/
def releaseWrap (round : State) :=
  (act dispatch round "end" [one, one, yes, yes, yes, no, yes]).any fun released =>
    has released "phase" (enumV 5) && has released "released" yes && has released "bound" no

def acceptWrap (round : State) (c : Contributor) := do
  let accepted ← act dispatch round "accept" [one, one, yes, yes, yes]
  let working ← move c.lifecycle 2
  return (accepted, working)

def completeWrap (p verified accepted working : State) (listed : Bool) (c : Contributor) : Option Outcome := do
  let _ ← act integration verified "completion" (facts [closed p, false, false, false, listed, true])
  let workingCol := if has working "column" (enumV 2) then 0 else 2
  let settled ← act dispatch accepted "complete" [one, one, yes, yes, yes, yes, yes, yes, no, enumV workingCol]
  let _ ← act obligation c.roles "done" [boolV (closed p)]
  let written ← act witness (fresh witness) "complete" [yes, boolV (has settled "completedReceipt" yes)]
  let doneCard ← move working 4
  return ⟨← lookup "column" doneCard, ← lookup "completedReceipt" settled, ← lookup "written" written⟩

private def finish (p result : State) (listed : Bool) (c : Contributor) : Option Outcome := do
  let (verified, round) ← prepareWrap p result listed c
  let (accepted, working) ← acceptWrap round c
  completeWrap p verified accepted working listed c

/-- The immutable roster supplied to the successful integration claim. A receipt is
constructed only after the confirmation step accepts the observed target. -/
private structure GroupReceipt where
  record : State
  contributors : List Contributor

private def deliver (p : State) (cs : List Contributor) : Option GroupReceipt := do
  return ⟨← integrate p cs, cs⟩

/-- A concrete execution from fresh records. The same roster is carried through every stage. -/
def execute (count : Nat) : Option (List Outcome) := do
  let members ← (List.replicate count ()).mapM (fun _ => contribute)
  let touched ← startBatch
  let assigned ← members.mapM enroll
  let run ← successfulRun
  let published ← assigned.mapM (publishCopy run)
  let copies ← published.mapM closeMember
  let sealedPlan ← closeAndSeal touched copies
  let receipt ← deliver sealedPlan copies
  receipt.contributors.mapM (finish sealedPlan receipt.record true)

private theorem mapM_replicate {α β : Type} (n : Nat) (x : α) (f : α → Option β) {y : β}
    (h : f x = some y) : (List.replicate n x).mapM f = some (List.replicate n y) := by
  induction n with
  | zero => rfl
  | succ n ih => simp [List.replicate_succ, List.mapM_cons, h, ih]

-- These names denote the concrete intermediate records only in the proof. The equations
-- below check success at each stage independently of these auxiliary default values.
def submitted := contribute.getD ⟨[], [], [], []⟩
private def runState := successfulRun.getD []
def enrolled := (enroll submitted).getD submitted
def published := (publishCopy runState enrolled).getD enrolled
def copy := (closeMember published).getD published
def touched := startBatch.getD []
def sealedPlan := (closeAndSeal touched [copy]).getD []
def integrated := (integrate sealedPlan [copy]).getD []

private theorem close_many (n : Nat) :
    closeAndSeal touched (List.replicate (n + 1) copy) = some sealedPlan := by
  have h : queried review copy.reviewCopy "consumable" = true := by decide
  have hr : roleReady copy.roles = true := by decide
  simp [closeAndSeal, closeBatch, List.all_replicate, List.replicate_succ, h, hr]
  rfl

theorem close_same_batch (n : Nat) :
    closeBatch touched (List.replicate (n+1) copy) = closeBatch touched [copy] := by
  have h : queried review copy.reviewCopy "consumable" = true := by decide
  have hr : roleReady copy.roles = true := by decide
  simp [closeBatch, List.all_replicate, List.replicate_succ, h, hr]

theorem reserve_same_group (n : Nat) :
    reserveGroup sealedPlan (List.replicate (n+1) copy) = reserveGroup sealedPlan [copy] := by
  have h : eligible sealedPlan copy = true := by decide
  simp [reserveGroup, reserveWithProgress, List.all_replicate, List.replicate_succ, h]

/-- Live observations used when a completed plan submits its contributors for
reservation. The shell normalizes the current claim generation to one in this
projection. Each card carries its own execution and publication states. -/
structure DeliveredMember (c : Contributor) : Prop where
  inReview : has c.lifecycle "column" (enumV 3) = true
  included : has c.lifecycle "excluded" yes = false
  reviewSatisfied : roleReady c.roles = true
  delivered : queried delivery c.publication "delivered" = true
  current : has c.publication "rgen" one = true

theorem progress_reserves (cs : List Contributor)
    (nonempty : cs ≠ []) (members : ∀ c ∈ cs, DeliveredMember c) :
    reserveWithProgress true true cs = reserveGroup sealedPlan [copy] := by
  have good : cs.all (eligibleWith true true) = true := List.all_eq_true.mpr (by
    intro c h
    obtain ⟨inReview, included, ready, delivered, current⟩ := members c h
    simp only [eligibleWith, included, inReview, ready, delivered, current, Bool.and_self]
    decide +kernel)
  have canonical : eligible sealedPlan copy = true := by decide +kernel
  cases cs with
  | nil => contradiction
  | cons c cs => simp [reserveGroup, reserveWithProgress, good, canonical, eligible] at *

theorem closed_plan_reserves (p : State) (cs : List Contributor) (allClosed : closed p = true)
    (nonempty : cs ≠ []) (members : ∀ c ∈ cs, DeliveredMember c) :
    reserveGroup p cs = reserveGroup sealedPlan [copy] := by
  have planned : has p "planned" yes = true := by
    have facts := allClosed
    unfold closed at facts
    simp only [Bool.and_eq_true] at facts
    exact facts.1.1
  simpa only [reserveGroup, planned, allClosed] using progress_reserves cs nonempty members

private theorem integrate_many (n : Nat) :
    integrate sealedPlan (List.replicate (n + 1) copy) = some integrated := by
  have h : eligible sealedPlan copy = true := by decide
  simp [integrate, reserveGroup, reserveWithProgress, List.all_replicate, List.replicate_succ, h]
  rfl

def completed : Outcome := ⟨enumV 4, yes, yes⟩

/-- Every member of any nonempty finite roster reaches done with its own completion
receipt and witness. This is an existence witness under the normal environment. -/
theorem normal_group_reaches_done (n : Nat) :
    execute (n + 1) = some (List.replicate (n + 1) completed) := by
  have hc : contribute = some submitted := by decide
  have hr : successfulRun = some runState := by decide
  have he : enroll submitted = some enrolled := by decide
  have hp : publishCopy runState enrolled = some published := by decide
  have ho : closeMember published = some copy := by decide
  have hf : finish sealedPlan integrated true copy = some completed := by decide
  have hb : startBatch = some touched := by decide
  simp [execute, mapM_replicate (n + 1) () (fun _ => contribute) hc, hb, hr,
    mapM_replicate _ _ enroll he, mapM_replicate _ _ (publishCopy runState) hp,
    mapM_replicate _ _ closeMember ho,
    close_many, deliver, integrate_many, mapM_replicate _ _ (finish sealedPlan integrated true) hf]

/-- An open batch cannot reserve the target even with a valid published delivery. -/
theorem open_batch_refuses_delivery :
    ∃ sealedOpen, act plan touched "seal" [yes, yes, yes, yes] = some sealedOpen ∧
      integrate sealedOpen [copy] = none := by
  exact ⟨(act plan touched "seal" [yes, yes, yes, yes]).getD [], by decide, by decide⟩

/-- The card cannot finish before the final integration record exists. -/
theorem missing_receipt_refuses_completion :
    finish sealedPlan (fresh integration) true copy = none := by decide

theorem unpublished_copy_refuses_close : closeMember enrolled = none := by decide

theorem unlisted_card_refuses_completion : finish sealedPlan integrated false copy = none := by decide

theorem empty_group_refused : execute 0 = none := by decide

-- A roster position either holds a reviewed contributor or the card left by an
-- unplanned group withdrawal. Its index remains its identity after selection.
private inductive Slot where
  | live (c : Contributor)
  | unplanned (lifecycle : State)

def unplannedChoice (s : State) (named : Bool) := do
  let archived := has s "column" (enumV 5)
  let bound := has s "excluded" yes && (act member (fresh member) "exclusionBinding"
    (facts [true, archived, true, true, true, true, false, true])).isSome
  let entry ← act member (fresh member) "reviewEntry" (facts [false, false, bound, true, false, archived])
  guard (has entry "gate" (enumV 2))
  act member entry "memberAction" ([enumV 2] ++ facts [named, has entry "gate" (enumV 2), false, false, true, false])

private def selectSlot (p : State) : Slot × Nat → Option (Option (Nat × Contributor))
  | (.live c, i) => do
    guard (eligible p c)
    return some (i, c)
  | (.unplanned s, _) => do
    let choice ← unplannedChoice s false
    guard (has choice "action" (enumV 0))
    return none

private def reviewedPair (p : State) (a b : Contributor) := do
  let run ← successfulRun
  let a ← (publishCopy run a).bind closeMember
  let b ← (publishCopy run b).bind closeMember
  return (← closeAndSeal p [a, b], a, b)

private def archiveWorking := do
  let todo ← move (fresh card) 1
  let working ← move todo 2
  move working 5

/-- One unplanned working member leaves a three-member group. The group request
uses the whole roster. The confirmed execution and the selected positions decide
receipt visibility for both remaining holders and the archived member. -/
private def withdrawnTrace := do
  let a ← contribute
  let b ← contribute
  let p ← startBatch
  let a ← enroll a
  let b ← enroll b
  let archived ← archiveWorking
  let (p, a, b) ← reviewedPair p a b
  let slots := [Slot.live a, .unplanned archived, .live b]
  let choices ← slots.zipIdx.mapM (selectSlot p)
  let selected := choices.reduceOption
  let receipt ← deliver p (selected.map Prod.snd)
  let listed := fun i => (selected.map Prod.fst).contains i
  let first ← finish p receipt.record (listed 0) a
  let middle ← lookup "column" b.lifecycle
  let last ← finish p receipt.record (listed 2) b
  let archiveReceipt := act member (fresh member) "receiptMember"
    (facts [has receipt.record "phase" (enumV 3), has receipt.record "purpose" (enumV 3), listed 1])
  return (first, middle, last, ← lookup "column" archived, archiveReceipt.isSome)

set_option maxHeartbeats 600000 in
theorem withdrawn_peer_group_reaches_done :
    withdrawnTrace = some (completed, enumV 3, completed, enumV 5, false) := by decide

theorem named_withdrawal_rejected :
    (archiveWorking.bind (fun s => unplannedChoice s true)).any
      (fun choice => has choice "action" (enumV 2)) = true := by decide

-- An archived card without a bound record must not be silently skipped.
theorem unplanned_without_exclusion_refused :
    ∃ archived, act card (fresh card) "move" [enumV 5, no] = some archived ∧
      unplannedChoice archived false = none := by
  exact ⟨(act card (fresh card) "move" [enumV 5, no]).getD [], by decide, by decide⟩

-- The advance guard consumes attribution, settled rounds and disposition evidence.
-- HTTP separately exercises the concrete finding, correction and incremental run.
private def advanceForFix (p : State) (recorded : Bool) :=
  act plan p "advance" ([zero] ++ facts [true, true, true, true, true, recorded])

theorem missing_disposition_refuses_advance :
    startBatch.bind (fun p => advanceForFix p false) = none := by decide

private def recordFix (c : Contributor) (assigned : State) := do
  guard (has assigned "assigned" yes)
  let chain ← act disposition (fresh disposition) "assign" []
  let working ← move c.lifecycle 2
  let record ← act disposition chain "submit" ([enumV 1, enumV 0, enumV 0] ++
    facts [true, false, true, has working "column" (enumV 2), true, true, true,
      queried findings assigned "available", true, true, true, true, true, true])
  let replacement ← act delivery (fresh delivery) "publish" [yes, yes, no, one, one, natV 2, natV 2]
  let returned ← move working 3
  return (record, {c with lifecycle := returned, publication := replacement})

private def fixedTrace := do
  let c ← contribute
  let d ← contribute
  let batch ← startBatch
  let c ← enroll c
  let d ← enroll d
  let firstRun ← successfulRun
  let c ← publishCopy firstRun c
  let d ← publishCopy firstRun d
  let published := queried review c.reviewCopy "consumable" && queried review d.reviewCopy "consumable"
  let report ← act findings (fresh findings) "open" [enumV 1, yes, yes, boolV published]
  let assigned ← act findings report "assign" (facts [true, true, true, true, true, true, false])
  let (record, c) ← recordFix c assigned
  let advanced ← advanceForFix batch (queried disposition record "recorded")
  let rerun ← act plan advanced "run" [zero]
  let (p, c, d) ← reviewedPair rerun c d
  let receipt ← deliver p [c, d]
  receipt.contributors.mapM (finish p receipt.record true)

set_option maxHeartbeats 2000000 in
theorem advanced_batch_reaches_done : fixedTrace = some [completed, completed] := by decide +kernel

def audited := [``normal_group_reaches_done, ``open_batch_refuses_delivery,
  ``missing_receipt_refuses_completion, ``unpublished_copy_refuses_close,
  ``unlisted_card_refuses_completion, ``empty_group_refused,
  ``withdrawn_peer_group_reaches_done, ``named_withdrawal_rejected, ``unplanned_without_exclusion_refused,
  ``missing_disposition_refuses_advance, ``advanced_batch_reaches_done]

end KanderFormal.Proofs.NormalGroup

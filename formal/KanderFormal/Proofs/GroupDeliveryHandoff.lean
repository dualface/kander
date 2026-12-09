import KanderFormal.Machines.ServerGroupLease
import KanderFormal.Machines.ServerIntegration
import KanderFormal.Machines.ServerClaim
import KanderFormal.Machines.CompletionEvidence
import KanderFormal.Machines.MemberDelivery
import KanderFormal.Proofs.GroupPushRecovery

/-! Executable witnesses for a single transfer after a recorded push intent.
The target has one writer at a time. Reviews, Git ancestry, durable receipts
and successful same-commit republication are the external evidence supplied
by the HTTP and bare Git fixture. A lease lapse occurs on a running server. -/
namespace KanderFormal.Proofs.GroupDeliveryHandoff
open KanderFormal Machines

inductive Cut | beforePush | beforeConfirm | responseLost deriving DecidableEq, Repr
private abbrev group := ServerGroupLease.serverGroupLeaseMachine
private abbrev target := ServerIntegration.serverIntegrationMachine
private abbrev task := ServerClaim.serverClaimMachine
private abbrev member := MemberDelivery.memberDeliveryMachine
private abbrev evidence := CompletionEvidence.completionEvidenceMachine
private abbrev card := CardLifecycle.cardLifecycleMachine
private abbrev y := boolV true
private abbrev n := boolV false
private def bounds : Params := fun k => if k == "maxRev" then 8 else 3
private def run (m : Machine) (s : State) (op : String) (args : List Val) :=
  step m bounds s ⟨op, args⟩
private def empty (m : Machine) := initial m bounds
private def fieldIs (s : State) (k : String) (v : Val) := lookup k s == some v
private def field (s : State) (k : String) : Option Val := lookup k s
private def claimGroup (s : State) (seen : Nat) :=
  run group s "claim" [n, natV 0, natV 0, n, n, natV seen, y, y]
private def firstGroup := claimGroup (empty group) 0
private def lapsedGroup := firstGroup.bind fun g => run group g "expire" []
private def successorGroup := lapsedGroup.bind fun g => claimGroup g 1
private def stands (g : State) (generation : Nat) :=
  (run group g "standing" [natV generation]).isSome

-- The header/token generation is independent of the actor's current lease.
private def lease (g : State) (owner actor : Nat) :=
  [y, natV owner, natV owner, y, boolV (stands g actor), natV actor, y, y]

private def reserve (s g : State) (actor : Nat) (contains : Bool) := do
  let ok := stands g actor
  let checked ← run target s "claimGuard" [y, boolV ok, y]
  run target checked "claim" [← field s "gen", ← field s "rev", y, y, n, boolV ok, y,
    natV actor, enumV 3, boolV contains]

private def pushIntent (s g : State) (generation : Nat) := do
  let h := lease g generation generation
  let checked ← run target s "guard" (h ++ [y, y])
  run target checked "pushing" (h ++ [← field s "rev", y, y, y])

private def confirm (s g : State) (generation : Nat) := do
  let h := lease g generation generation
  let checked ← run target s "guard" (h ++ [y, y])
  run target checked "confirm" (h ++ [← field s "rev", y, y, y, y])

private def firstRecord (cut : Cut) := do
  let g ← firstGroup
  let initialTarget ← reserve (empty target) g 1 false
  let pushing ← pushIntent initialTarget g 1
  if cut == Cut.responseLost then confirm pushing g 1 else pure pushing

-- stageIntegration upserts the execution-specific record along with the
-- current target. The two execution IDs are distinct in this finite trace.
-- Disk persistence is an assumption here and is exercised by the restart test.
private inductive Execution | original | successor deriving DecidableEq
private abbrev Executions := Execution → Option State

private def publish (rows : Executions) (id : Execution) (s : State) : Executions :=
  fun key => if key == id then some s else rows key

private def committed (rows : Executions) (id : Execution) := do
  let s ← rows id
  guard (fieldIs s "phase" (enumV 3))
  return s

private def afterLapse (cut : Cut) (s : State) :=
  if cut == Cut.responseLost then some s else run target s "expire" []

private def replacementInput (cut : Cut) := (firstRecord cut).bind (afterLapse cut)

private def firstMember := run task (empty task) "claim" [y]
private def successorMember := do
  let first ← firstMember
  let released ← run task first "release" [natV 1, natV 1]
  run task released "takeover" [natV 1, y, n, natV 0, natV 0]

-- Current task-generation equality is an input to the receipt lookup. A
-- positive check here means the stored receipt actually names a contribution.
private def namedReceipt (s : State) (named : Bool) (stored current : Val) :=
  (run member (empty member) "receiptMember"
    [boolV (fieldIs s "phase" (enumV 3)), boolV (fieldIs s "purpose" (enumV 3)), boolV named]).isSome &&
  (run evidence (empty evidence) "receiptMember" [y, boolV (stored == current), boolV named]).isSome

private def publication (holder : State) (publishedGen : Val) := do
  let gen ← field holder "gen"
  let standing := (run task holder "standing" [gen]).isSome
  let m ← run member (empty member) "contributorStanding" [y, boolV standing]
  run member m "publication" [y, n, y, boolV (publishedGen == gen), y]

private def finishCard (s holder : State) (wrapped : Bool) (publishedGen : Val) := do
  let gen ← field holder "gen"
  let eligible := namedReceipt s true publishedGen gen
  let _ ← run target s "completion" [y, n, n, n, boolV eligible, y]
  if wrapped then
    let _ ← run target s "wrapUp" [n, y, y, ← field s "gen", y, y, y, boolV eligible, y, y, y]
  let _ ← run task holder "write" [gen, gen, n]
  let released ← run task holder "leave" [gen, gen, n]
  guard (fieldIs released "held" n)
  let move (src : State) (col : Nat) := run card src "move" [enumV col, y]
  let working ← move (← move (empty card) 1) 2
  let reviewed ← move working 3
  let fromState ← if wrapped then move reviewed 2 else pure reviewed
  move fromState 4

-- If another submitted push wins after reservation, the successor observes
-- the reviewed commit again. Its recorded intent is still ready to confirm.
private def readyForConfirmation (reserved g : State) (contains : Bool) : Option State :=
  if contains then pure reserved else pushIntent reserved g 2

/-- The new holder may take over an outstanding push with this exact original
target record. Both source proofs use independent projections of the record. -/
def handoffSource := (firstRecord .beforePush).any fun first =>
  GroupPushRecovery.record .pushing == some first && successorGroup.isSome

private def handoffRecord (contained : Bool) := do
  let g ← successorGroup
  let previous ← replacementInput .beforePush
  let replaced ← successorMember
  let unchanged ← firstMember
  let _ ← publication replaced (← field replaced "gen")
  let _ ← publication unchanged (← field unchanged "gen")
  guard (GroupPushRecovery.fixedContributor false == some true &&
    GroupPushRecovery.fixedContributor true == some false)
  let reserved ← reserve previous g 2 contained
  let ready ← readyForConfirmation reserved g contained
  guard ((confirm previous g 1).isNone && (confirm ready g 1).isNone)
  let final ← confirm ready g 2
  guard (fieldIs final "phase" (enumV 3) && fieldIs final "gen" (natV 2) &&
    fieldIs final "auth" (natV 2) && !namedReceipt final false (natV 1) (natV 1))
  return final

def successorConfirmed (contained : Bool) := (handoffRecord contained).isSome

def memberCompleted (contained replaced : Bool) : Bool := (do
  let final ← handoffRecord contained
  let holder ← if replaced then successorMember else firstMember
  let done ← finishCard final holder replaced (← field holder "gen")
  return fieldIs done "column" (enumV 4)).getD false

def inFlightConfirmation (contained : Bool) :=
  successorConfirmed contained && memberCompleted contained true && memberCompleted contained false

private structure Outcome where
  executions : Executions
  nextRecord : State
  replacedDone : State
  unchangedDone : State
  advances : Nat

-- A contained target can confirm the replacement reservation immediately.
-- Otherwise the successor must obtain a push intent and advance the bare ref.
private def deliver (cut : Cut) : Option Outcome := do
  let g ← successorGroup
  let first ← firstRecord cut
  let original := publish (fun _ => none) .original first
  let previous ← afterLapse cut (← original .original)
  let priorAdvances := if cut == Cut.beforePush then 0 else 1
  let replaced ← successorMember
  let unchanged ← firstMember
  let pub ← field replaced "gen"
  let siblingPub ← field unchanged "gen"
  let _ ← publication replaced pub
  let _ ← publication unchanged siblingPub
  guard (GroupPushRecovery.fixedContributor false == some true &&
    GroupPushRecovery.fixedContributor true == some false)
  let contained := priorAdvances == 1
  let reserved ← reserve previous g 2 contained
  let ready ← readyForConfirmation reserved g contained
  let advances := if contained then priorAdvances else priorAdvances + 1
  let reservedRows := publish original .successor reserved
  let readyRows := publish reservedRows .successor ready
  let s ← confirm (← readyRows .successor) g 2
  let finalRows := publish readyRows .successor s
  return ⟨finalRows, s, ← finishCard s replaced true pub, ← finishCard s unchanged false siblingPub, advances⟩

theorem all_three_handoffs_finish (cut : Cut) :
    (deliver cut).any (fun o => fieldIs o.nextRecord "phase" (enumV 3) &&
      fieldIs o.nextRecord "gen" (natV 2) && fieldIs o.nextRecord "auth" (natV 2) &&
      fieldIs o.replacedDone "column" (enumV 4) && fieldIs o.unchangedDone "column" (enumV 4) &&
      (o.advances == 1) && !namedReceipt o.nextRecord false (natV 1) (natV 1)) = true := by
  cases cut <;> decide +kernel

theorem lapse_and_replacement_differ :
    (firstGroup.bind (fun g => claimGroup g 1)) = none ∧
    lapsedGroup.any (fun g => stands g 1) = true ∧
    successorGroup.any (fun g => !stands g 1 && stands g 2) = true := by decide +kernel

-- Evaluate the actor gate while the target still has its original generation.
theorem old_confirmation_fenced (cut : Cut) :
    (do let g ← successorGroup; let s ← replacementInput cut; confirm s g 1) = none := by cases cut <;> decide +kernel

-- Even the correct successor actor cannot confirm using the old target
-- generation. Use a ready-to-confirm state so phase cannot cause the refusal.
theorem old_target_generation_fenced (cut : Cut) :
    (do let g ← successorGroup
        let previous ← replacementInput cut
        let reserved ← reserve previous g 2 (cut != Cut.beforePush)
        let s ← if cut == Cut.beforePush then pushIntent reserved g 2 else pure reserved
        let args := lease g 1 2 ++ [← field s "rev", y, y, y, y]
        return (run target s "confirm" args).isNone && (confirm s g 2).isSome) = some true := by
  cases cut <;> decide +kernel

theorem republication_requires_current_generation :
    (do let s ← successorMember
        return (publication s (natV 1)).isNone && (publication s (natV 2)).isSome) = some true := by
  decide +kernel

theorem old_member_cannot_finish :
    successorMember.isSome = true ∧
    (successorMember.bind (fun s => run task s "leave" [natV 1, natV 1, n])) = none ∧
    (successorMember.bind (fun s => run task s "write" [natV 1, natV 1, n])) = none := by decide +kernel

-- Both reads use the final execution table after the new record was committed.
-- Only the committed cut can return the full predecessor result.
theorem historical_result_after_handoff (cut : Cut) :
    (deliver cut).any (fun o =>
      (committed o.executions .original == (if cut == Cut.responseLost then firstRecord cut else none)) &&
      (committed o.executions .successor == some o.nextRecord)) = true := by
  cases cut <;> decide +kernel

theorem old_member_receipt_cannot_transfer :
    ((deliver .responseLost).bind (fun o => committed o.executions .original)).any
      (fun s => namedReceipt s true (natV 1) (natV 1) && !namedReceipt s true (natV 1) (natV 2)) = true := by
  decide +kernel

def audited := [``all_three_handoffs_finish, ``lapse_and_replacement_differ, ``old_confirmation_fenced,
  ``old_target_generation_fenced, ``republication_requires_current_generation,
  ``old_member_cannot_finish, ``historical_result_after_handoff, ``old_member_receipt_cannot_transfer]
end KanderFormal.Proofs.GroupDeliveryHandoff

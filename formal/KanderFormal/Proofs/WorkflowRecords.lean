import KanderFormal.Proofs.NormalGroup
import KanderFormal.Proofs.GroupPushRecovery

/-! Canonical records at the boundaries of one joint passing review, a
fast-forward integration and the individual wrap-ups. A command succeeds
only if its production step produces the record used by the following stage.
All contributors deliver the same reviewed object under stable identities. -/
namespace KanderFormal.Proofs.WorkflowRecords
open KanderFormal Machines NormalGroup


inductive Intake | backlog | todo | working | review deriving DecidableEq, Repr
inductive Review | running | published | closed | sealed deriving DecidableEq, Repr
inductive Wrap | waiting | prepared | accepted | done deriving DecidableEq, Repr

private abbrev card := CardLifecycle.cardLifecycleMachine
private def bounds : Params := fun key => if key == "maxRev" then 3 else 1
private def move (s : State) (col : Nat) := step card bounds s ⟨"move", [enumV col, boolV true]⟩

private def backlog := initial card bounds
private def todo := move backlog 1
private def working := todo.bind (move · 2)
def cardAt : Intake → Option State
  | .backlog => some backlog
  | .todo => todo
  | .working => working
  | .review => working.bind (move · 3)

private def movedTo (src dst : Intake) (column : Nat) : Bool :=
  ((cardAt src).bind (move · column)).any fun next =>
    lookup "column" next == some (enumV column) && cardAt dst == some next

def admission (src dst : Intake) : Bool :=
  match src, dst with
  | .backlog, .todo => movedTo src dst 1
  | .todo, .working => movedTo src dst 2
  | .working, .review => movedTo src dst 3 && cardAt dst == some submitted.lifecycle &&
    contribute == some submitted
  | _, _ => false

def withdraw (src : Intake) : Bool :=
  ((cardAt src).bind (move · 5)).any fun s =>
    lookup "column" s == some (enumV 5) && lookup "excluded" s == some (boolV true) &&
    (unplannedChoice s false).any (fun selection => lookup "action" selection == some (enumV 0))

def openReview := startBatch == some touched && enroll submitted == some enrolled

def publicationOK := (successfulRun.bind (fun r => publishCopy r enrolled)) == some published &&
  closeMember published == some copy

private def batch := (closeBatch touched [copy]).getD []
def closeOK (count : Nat) := (closeBatch touched (List.replicate count copy)) == some batch
def sealOK := sealBatch batch == some sealedPlan && closed sealedPlan

def reserveOK (count : Nat) := (GroupPushRecovery.record .reserved).any fun expected =>
  reserveGroup sealedPlan (List.replicate count copy) == some expected

private def round := (prepareWrap sealedPlan integrated true copy).getD ([], [])
private def active := (acceptWrap round.2 copy).getD ([], [])

def wrapStep (src dst : Wrap) : Bool :=
  match src, dst with
  | .waiting, .prepared => GroupPushRecovery.record .integrated == some integrated &&
    prepareWrap sealedPlan integrated true copy == some round
  | .prepared, .accepted => acceptWrap round.2 copy == some active
  | .accepted, .done => completeWrap sealedPlan round.1 active.1 active.2 true copy == some completed
  | _, _ => false

def written := (completeWrap sealedPlan round.1 active.1 active.2 true copy).any (· == completed)

theorem intake_checked : admission .backlog .todo ∧ admission .todo .working ∧ admission .working .review := by decide +kernel
theorem withdrawal_checked (i : Intake) : withdraw i = true := by cases i <;> decide +kernel
theorem review_checked : openReview ∧ publicationOK ∧ sealOK := by decide +kernel
theorem wrap_checked : wrapStep .waiting .prepared ∧ wrapStep .prepared .accepted ∧ wrapStep .accepted .done ∧ written := by decide +kernel

theorem count_checked (n : Nat) : closeOK (n+1) ∧ reserveOK (n+1) := by
  unfold closeOK reserveOK
  rw [close_same_batch, reserve_same_group]
  decide +kernel

end KanderFormal.Proofs.WorkflowRecords

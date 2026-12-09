import KanderFormal.Machines.CompletionEvidence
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
inductive Wrap | waiting | prepared | expired | accepted | done deriving DecidableEq, Repr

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

/-- The reference is compared with the decision supplied for this member.
The projection keeps equality with that reference, even for same-column writes. -/
inductive Reference | authorized | different | missing deriving DecidableEq, Repr
inductive Result | cancelled | wontfix | duplicate | completed deriving DecidableEq, Repr

structure ArchiveRecord where
  column : Nat
  result : Result
  reason : Bool
  reference : Reference
  deriving DecidableEq, Repr

def cancelledRecord : ArchiveRecord := ⟨5, .cancelled, true, .authorized⟩
def readsCancelled (r : ArchiveRecord) : Bool := r == cancelledRecord

/-- The service writes RESULT and a LIFECYCLE_DECISION alongside the move.
The scope here uses cancellation and wontfix, which need no duplicate target. -/
def archiveWrite (src : Intake) (result : Result) (reason : Bool) (ref : Reference) : Option ArchiveRecord := do
  let policy := CompletionEvidence.completionEvidenceMachine
  let accepts := fun name args => (run policy bounds (initial policy bounds) ⟨name, args⟩).2
  let code := match result with | .cancelled => 3 | .wontfix => 5 | .duplicate => 4 | .completed => 1
  guard (accepts "explicitResult" [enumV 3, enumV code, boolV false])
  guard (accepts "terminationRecord" [enumV 3])
  guard (accepts "terminationDecision" [boolV reason, boolV (ref != .missing)])
  guard (accepts "archiveStanding" [enumV 3, enumV code, boolV false])
  -- This command carries no duplicate target.
  guard (!(accepts "needsDuplicateTarget" [enumV code]))
  guard (accepts "storedTerminalResult" [enumV 3, enumV code])
  let s ← (cardAt src).bind (move · 5)
  let .scalar (.enum col) ← lookup "column" s | none
  guard (lookup "excluded" s == some (boolV true))
  let selection ← unplannedChoice s false
  guard (lookup "action" selection == some (enumV 0))
  return ⟨col, result, reason, ref⟩

def Cancellation := { r : ArchiveRecord // r = cancelledRecord }
  deriving DecidableEq, Repr
def authorized : Cancellation := ⟨cancelledRecord, rfl⟩

theorem other_archive_is_not_cancellation :
    (archiveWrite .working .wontfix true .authorized).any readsCancelled = false ∧
    (archiveWrite .working .wontfix true .authorized).isSome ∧
    (archiveWrite .working .cancelled true .different).any readsCancelled = false ∧
    (archiveWrite .working .cancelled true .different).isSome ∧
    archiveWrite .working .cancelled true .missing = none := by decide +kernel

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
  | .prepared, .expired => lateWrapRefused round.2
  | .expired, .waiting => releaseWrap round.2 && GroupPushRecovery.record .integrated == some integrated
  | .prepared, .accepted => acceptWrap round.2 copy == some active
  | .accepted, .done => completeWrap sealedPlan round.1 active.1 active.2 true copy == some completed
  | _, _ => false

def written := (completeWrap sealedPlan round.1 active.1 active.2 true copy).any (· == completed)

theorem intake_checked : admission .backlog .todo ∧ admission .todo .working ∧ admission .working .review := by decide +kernel
theorem withdrawal_checked (i : Intake) : archiveWrite i .cancelled true .authorized = some authorized.val := by cases i <;> decide +kernel
theorem review_checked : openReview ∧ publicationOK ∧ sealOK := by decide +kernel
theorem wrap_checked : wrapStep .waiting .prepared ∧ wrapStep .prepared .accepted ∧ wrapStep .accepted .done ∧ written := by decide +kernel

theorem expired_checked : wrapStep .prepared .expired ∧ wrapStep .expired .waiting := by decide +kernel

theorem count_checked (n : Nat) : closeOK (n+1) ∧ reserveOK (n+1) := by
  unfold closeOK reserveOK
  rw [close_same_batch, reserve_same_group]
  decide +kernel

end KanderFormal.Proofs.WorkflowRecords

import KanderFormal.Proofs.UnifiedWorkflowReadKeys
import KanderFormal.Proofs.WorkerRequestProgress

namespace KanderFormal.Proofs.UnifiedWorkflow
open KanderFormal WorkerRequestProgress

/-- A credential names one task generation in this project. The note,
server request and local claim must all identify that credential. -/
def ownsReplay (c : ControlPlaneState) (task gen : Nat) (key : RequestKey) : Bool :=
  let s := c.otherRequests key
  key.1 == task && gen != 0 && s.req.st != 0 && s.req.tgen == gen && s.claim.gen == gen &&
    c.notes.any (fun n => n.input.address == key && n.input.generation == gen)

def scopePending (s : JointState) : Bool :=
  s.typedSlot.war.attempt != 0 || s.resultSlot.war.attempt != 0 ||
    s.rejSlot.war.attempt != 0 || s.deliv.stage != 0 || s.tableRebuilt

/-- A higher persisted generation is conclusive evidence of credential
loss. A missed heartbeat or elapsed deadline on its own is insufficient.
The supplied key witnesses a nonempty local scope. -/
def lostScope (mt : MultiTakeoverModel.MultiState) (c : ControlPlaneState)
    (key : RequestKey) (gen : Nat) : Bool :=
  ownsReplay c key.1 gen key && scopePending (c.otherRequests key) &&
    mt.members.any (fun m => m.taskID == key.1 && decide (gen < m.claim.gen))

private def discard (w : WorkerAnswerReplay.War) : ReplaySlotState :=
  ⟨{w with attempt := 0, rebuilt := false, fbUsed := false, closedRej := false, tableRebuilt := false}, 0, .none, false⟩

/-- The local effect of closeDeliveryScope + forgetReplays is identical
to resetting the volatile state of this credential. This also clears a
fallback in flight (attempt 2), which settleDrop alone cannot clear. -/
def closeReplay (s : JointState) : JointState :=
  {s with
    deliv := {s.deliv with stage := 0}
    typedSlot := discard s.typedSlot.war
    resultSlot := discard s.resultSlot.war
    rejSlot := discard s.rejSlot.war
    tableRebuilt := false}

theorem closeReplay_step (cl rq wd wr : Params) (s : JointState) :
    JointStep cl rq wd wr s (closeReplay s) :=
  .workerRestart (WorkerDelivery.step_workerRestart wd _)
    (WorkerAnswerReplay.step_workerRestart wr _) (WorkerAnswerReplay.step_workerRestart wr _)
    (WorkerAnswerReplay.step_workerRestart wr _)

def forgetReplays (c : ControlPlaneState) (task gen : Nat) : ControlPlaneState :=
  {c with otherRequests := fun k =>
    if ownsReplay c task gen k then closeReplay (c.otherRequests k) else c.otherRequests k}

theorem forget_row (c : ControlPlaneState) (task gen : Nat) (k : RequestKey) :
    ((forgetReplays c task gen).otherRequests k).req = (c.otherRequests k).req ∧
    ∀ kind, ((forgetReplays c task gen).otherRequests k).receipt kind =
      (c.otherRequests k).receipt kind := by
  dsimp only [forgetReplays]
  split <;> exact ⟨rfl,fun kind => by cases kind <;> rfl⟩

theorem forget_scope (c : ControlPlaneState) (task gen : Nat) (k : RequestKey) :
    let d := forgetReplays c task gen
    (ownsReplay c task gen k → scopePending (d.otherRequests k) = false) ∧
    (¬ ownsReplay c task gen k → d.otherRequests k = c.otherRequests k) := by
  intro d
  constructor
  · intro own
    simp only [d,forgetReplays,own,↓reduceIte]; rfl
  intro other
  simp [d,forgetReplays,other]

theorem forget_finite {c : ControlPlaneState} (task gen : Nat) (h : FiniteRequests c) :
    FiniteRequests (forgetReplays c task gen) := by
  obtain ⟨keys,cover⟩ := h
  exact ⟨keys,fun k active => cover k (by rwa [← (forget_row c task gen k).1])⟩

end KanderFormal.Proofs.UnifiedWorkflow

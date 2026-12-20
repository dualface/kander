import KanderFormal.Proofs.UnifiedWorkflowModel

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

def ReclaimSchedule (k : Shell) (e : Event) : Prop :=
  k = .workerSchedule ∧ (e.name = "startLoop" ∨ e.name = "admitCard" ∨ e.name = "reclaim")

def OnlyWorkerReclaim (u v : UnifiedState) : Prop :=
  ∃ cp k e s, ReclaimSchedule k e ∧ ShellEnabled cp u.control k e s ∧
    v = { u with control := putShell u.control k s }

def OrderEvent (s t : StartOrderWorkerProgress.JointState) (e : Event) : Prop :=
  ∃ p, step StartOrder.M p (StartOrder.enc s.ord) e = some (StartOrder.enc t.ord)

def OrderCreate (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord } ∧ OrderEvent s t ⟨"create", []⟩

def OrderAccept (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord, hostOnline := true, workerKnown := true, workerQueued := true } ∧
  OrderEvent s t ⟨"accept", [boolV true]⟩

def OrderFail (s t : StartOrderWorkerProgress.JointState) : Prop :=
  s.workerPendingOutcome = true ∧ s.workerOutcomeQueued = true ∧
  t = { s with
    ord := t.ord, workerPendingOutcome := false, workerOutcomeQueued := false,
    workerOutcomeDue := false } ∧ OrderEvent s t ⟨"fail", [boolV true]⟩

def OrderCancel (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord } ∧ OrderEvent s t ⟨"cancel", []⟩

def OrderSweep (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t = { s with ord := t.ord } ∧
    ((s.orderExpired = true ∧ OrderEvent s t ⟨"expire", [boolV true]⟩) ∨
     (s.hostOnline = false ∧ OrderEvent s t ⟨"hostLost", [boolV true]⟩))

def OrderHost (s t : StartOrderWorkerProgress.JointState) : Prop :=
  t.ord = s.ord ∨
  OrderEvent s t ⟨"claim", [boolV true, boolV true, natV t.claim.gen]⟩ ∨
  OrderEvent s t ⟨"confirm", [natV s.receiptGen]⟩ ∨
  OrderEvent s t ⟨"rollback", [natV s.receiptGen]⟩ ∨
  (t.execRecord = .pending ∧ OrderEvent s t ⟨"preempt", []⟩) ∨
  OrderEvent s t ⟨"supersede", [natV s.claim.gen]⟩

def RequestEvent (s t : WorkerRequestProgress.JointState) (e : Event) : Prop :=
  ∃ p, step ServerRequest.M p (ServerRequest.enc s.req) e = some (ServerRequest.enc t.req)

def RequestCreate (s t : WorkerRequestProgress.JointState) : Prop :=
  t = { s with claim := t.claim, req := t.req, noteKind := .none } ∧
  ∃ rev, RequestEvent s t
    ⟨"create", [boolV t.claim.held, boolV true, natV t.claim.gen, boolV false, natV rev]⟩

def RequestAnswer (s t : WorkerRequestProgress.JointState) : Prop :=
  t.claim = s.claim ∧ ∃ ans rev, RequestEvent s t
    ⟨"answer", [boolV true, natV s.claim.gen, enumV ans, natV rev,
      boolV false, boolV true, natV s.req.prev]⟩

def RequestWorker (s t : WorkerRequestProgress.JointState) : Prop :=
  t.req = s.req ∨ RequestEvent s t ⟨"supersede", [natV t.claim.gen]⟩

open ReviewPublicationProgress in
def PublicationPrepare (s t : MultiPubState) : Prop :=
  (s.status = 0 ∧ ∃ mat, t = { s with
    status := 1, material := some mat, approvals := fun _ => none,
    publishedResult := none }) ∨ (s.material.isSome ∧ (s.status = 1 ∨ s.status = 2) ∧ t = s)

open ReviewPublicationProgress in
def PublicationConfirm (s t : MultiPubState) : Prop :=
  s.status = 1 ∧ ∃ mat, s.material = some mat ∧ ∃ m ∈ mat.members,
    t = { s with
      approvals := fun id => if id = m.id then
        some ⟨mat.materialDigest, m.revision, m.generation, (s.world m.id).clientID,
          (s.world m.id).execID⟩ else s.approvals id }

open ReviewPublicationProgress in
def PublicationCommit (s t : MultiPubState) : Prop :=
  (s.status = 1 ∧ ∃ result, t = { s with status := 2, publishedResult := some result }) ∨
  (s.status = 2 ∧ t = s)

open ReviewPublicationProgress in
def PublicationDrift (s t : MultiPubState) : Prop :=
  ∃ id d, CanChange (s.world id) d ∧ t = interfere s id d

end KanderFormal.Proofs.UnifiedWorkflowRefinement

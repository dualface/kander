import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! HTTP owns the negative receipts. The successful PUT receipt is staged
with the card itself. A deterministic refusal changes only the outer store. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecHTTP
open KanderFormal UnifiedWorkflow MultiTakeoverModel CoreExamples WorkflowProgress

inductive Failure where
  | revisionConflict (taskID expected actual : Nat)
  | boardRefusal
  | idempotencyMismatch
  | invalidKey
  | invalidDigest
  | unavailable
  deriving DecidableEq

def Failure.status : Failure → Option Nat
  | .revisionConflict .. => some 409
  | .idempotencyMismatch | .invalidDigest => some 422
  | .invalidKey => some 400
  | .unavailable => some 503
  | .boardRefusal => none

structure Service where
  prod : ProdState
  refusals : List (SpecEdit × Failure) := []

def refusalAt (s : Service) (k : ScopedKey) :=
  s.refusals.find? fun r => r.1.scopedKey == k

def Service.save (s : Service) (q : SpecEdit) (f : Failure) :=
  {s with refusals := (q,f) :: s.refusals}

private instance (c : ControlPlaneState) : Decidable (WritesReady c) := by
  unfold WritesReady BusinessReady PolicyBindingReady
  infer_instance

/-- The holder check precedes Transaction.Expect. Keep the actual revision
observed by the failed request, even if the card is edited again later. -/
def refusalBody (p : ProdState) (q : SpecEdit) : Failure :=
  let mt := p.controlFiles.multiTakeover
  match mt.members.find? (·.taskID == q.taskID) with
  | none => .boardRefusal
  | some m =>
    if m.card.col = 3 ∧ m.claim.held = true ∧ q.holderTask = m.taskID ∧
        step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
          ⟨"write", [natV q.generation, natV q.tokenGen, boolV false]⟩ = some (ServerClaim.enc m.claim) ∧
        m.cardRev ≠ q.expected then .revisionConflict m.taskID q.expected m.cardRev
    else .boardRefusal

inductive Response where
  | ok (value : SpecResponse)
  | error (failure : Failure)
  | waiting (request : SpecEdit)

/-- Digest validation happens before idempotentAt. A lookup conflict never
overwrites an existing success or refusal. Transient unavailability does
not create a done slot. The service models successful receipt I/O. -/
noncomputable def evalSpec (cfg : UnifiedConfig) (s : Service) (q : SpecEdit) :
    Service × Response :=
  if !httpReady s.prod then
    if boardWaiting s.prod then (s,.waiting q) else (s,.error .unavailable)
  else if q.digest ≠ q.received then (s,.error .invalidDigest)
  else if q.key = 0 then (s,.error .invalidKey)
  else match refusalAt s q.scopedKey with
    | some (stored,body) =>
      if sameSpecRequest q stored then (s,.error body)
      else (s,.error .idempotencyMismatch)
    | none =>
      match UnifiedWorkflowRefinement.evalSpec cfg s.prod q with
      | (.accepted next,some response) => ({s with prod := next},.ok response)
      | (.rejected .idempotencyMismatch _,_) => (s,.error .idempotencyMismatch)
      | (.rejected .invalidTransition _,_) =>
        if WritesReady s.prod.controlFiles.control then
          let body := refusalBody s.prod q
          (s.save q body,.error body)
        else (s,.error .unavailable)
      | (.waiting ..,_) => (s,.waiting q)
      | _ => (s,.error .unavailable)

theorem refusal_preserves_production (cfg : UnifiedConfig) (s t : Service) (q : SpecEdit)
    (body : Failure) (outcome : evalSpec cfg s q = (t,.error body)) :
    t.prod = s.prod ∧ readView t.prod = readView s.prod := by
  unfold evalSpec at outcome
  repeat' first | split at outcome | cases outcome
  all_goals exact ⟨rfl,rfl⟩

theorem replay_saved (cfg : UnifiedConfig) (s : Service) (q : SpecEdit) (body : Failure)
    (ready : httpReady s.prod = true)
    (digest : q.digest = q.received) (key : q.key ≠ 0)
    (stored : refusalAt s q.scopedKey = some (q,body)) :
    evalSpec cfg s q = (s,.error body) := by
  unfold evalSpec
  rw [ready]
  simp only [Bool.not_true, Bool.false_eq_true, ↓reduceIte]
  rw [ite_eq_right (fun h => h digest),ite_eq_right key,stored]
  simp [sameSpecRequest]

theorem preserves_prior_refusals (cfg : UnifiedConfig) (s : Service) (q : SpecEdit)
    (k : ScopedKey) (r : SpecEdit × Failure) (hit : refusalAt s k = some r) :
    refusalAt (evalSpec cfg s q).1 k = some r := by
  unfold evalSpec
  split
  · split <;> exact hit
  split
  · exact hit
  split
  · exact hit
  split
  · split <;> exact hit
  rename_i empty
  have ne : q.scopedKey ≠ k := by
    intro e
    rw [e,hit] at empty
    cases empty
  split
  · exact hit
  · exact hit
  · split
    · unfold refusalAt at hit
      simp [refusalAt, Service.save, ne, hit]
    · exact hit
  · exact hit
  · exact hit

theorem recorded (s : Service) (q : SpecEdit) (body : Failure) :
    refusalAt (s.save q body) q.scopedKey = some (q,body) := by
  simp [refusalAt, Service.save]

set_option maxHeartbeats 5000000
set_option maxRecDepth 14000

private def cfg := Prefix.config witnessUnifiedConfig
private def start : Service := {prod := fromUnified submittedProject 100 (fun _ => 130)}
private def future : SpecEdit where
  key := 81
  scope := 11
  taskID := 1
  holderTask := 1
  generation := 1
  tokenGen := 1
  expected := 3
  digest := 110
  received := 110
  git := ⟨"task/next","v2"⟩

private def now := {future with expected := 2}
private def advance := {now with key := 82, git := ⟨"task/first","v2"⟩, digest := 109, received := 109}
private def fresh := {future with key := 83}
private def conflict := Failure.revisionConflict 1 3 2
private def saved := start.save future conflict
private def separate := {now with scope := 12}
private def callerResult := {saved with prod := after saved.prod (.editSpec separate)}
private def current := {saved with prod := after start.prod (.editSpec advance)}
private def latest := {current with prod := after current.prod (.editSpec fresh)}
private def original := MultiTakeoverProgress.reviewSlot 1 .deliver

theorem conflict_saved :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project start.prod) ∧
    ProdWellFormed cfg start.prod ∧
    evalSpec cfg start future = (saved,.error conflict) ∧
    conflict.status = some 409 ∧ saved.prod = start.prod ∧
    refusalAt saved future.scopedKey = some (future,conflict) ∧
    evalSpec cfg saved now = (saved,.error .idempotencyMismatch) ∧
    Failure.idempotencyMismatch.status = some 422 ∧
    evalSpec cfg saved {future with digest := 0} = (saved,.error .invalidDigest) ∧
    evalSpec cfg start {future with key := 0} = (start,.error .invalidKey) ∧
    evalSpec cfg saved future = (saved,.error conflict) ∧
    evalSpec cfg saved separate = (callerResult,.ok ⟨200,separate.apply original⟩) ∧
    evalSpec cfg callerResult future = (callerResult,.error conflict) := by
  have wf : ProdWellFormed cfg start.prod :=
    fromUnified_wf (unified_safety_invariants published_submission.1 (Prefix.seed_inv _ _)).1 _ _
  exact ⟨published_submission.1,wf,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

/-- Once revision 3 exists, re-executing the original request would
succeed. The HTTP entry point must still return its original conflict. -/
theorem conflict_after_revision_catches_up :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project latest.prod) ∧
    ProdWellFormed cfg latest.prod ∧ ProdStep cfg saved.prod current.prod ∧
    ProdStep cfg current.prod latest.prod ∧
    evalSpec cfg saved advance = (current,.ok ⟨200,advance.apply original⟩) ∧
    (project current.prod).multiTakeover.members = [advance.apply original] ∧
    (advance.apply original).cardRev = future.expected ∧
    refusalAt current future.scopedKey = some (future,conflict) ∧
    evalSpec cfg current future = (current,.error conflict) ∧
    evalSpec cfg current now = (current,.error .idempotencyMismatch) ∧
    evalSpec cfg current fresh = (latest,.ok ⟨200,fresh.apply (advance.apply original)⟩) ∧
    evalSpec cfg latest advance = (latest,.ok ⟨200,advance.apply original⟩) ∧
    evalSpec cfg latest future = (latest,.error conflict) := by
  have a : evalProdWrite cfg saved.prod (.core (.editSpec advance)) = .accepted current.prod := rfl
  have b : evalProdWrite cfg current.prod (.core (.editSpec fresh)) = .accepted latest.prod := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sb,eb⟩ := core_write_refines b
  have wf := (prod_step_refines_unified (prod_step_refines_unified conflict_saved.2.1 sa).1 sb).1
  exact ⟨conflict_saved.1.append (.cons ea (.cons eb (.nil _))),wf,sa,sb,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

def audited : List Lean.Name :=
  [``refusal_preserves_production,``replay_saved,``preserves_prior_refusals,``recorded,``conflict_saved,``conflict_after_revision_catches_up]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecHTTP

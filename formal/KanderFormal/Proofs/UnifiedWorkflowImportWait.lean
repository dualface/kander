import KanderFormal.Proofs.UnifiedWorkflowHTTPAdmission

/-! The mutex wait is internal to one HTTP request. Continue from the
captured input against the state observed when the lock is acquired. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement
open KanderFormal UnifiedWorkflow MultiTakeoverModel WorkflowProgress

noncomputable def SpecHTTP.resume (cfg : UnifiedConfig) (s : SpecHTTP.Service) :
    SpecHTTP.Response → Option (SpecHTTP.Service × SpecHTTP.Response)
  | .waiting q =>
    if boardHeld s.prod then some (s,.waiting q)
    else some (SpecHTTP.evalSpec cfg s q)
  | _ => none

noncomputable def resumeWrite (cfg : UnifiedConfig) (p : ProdState) :
    ProdWriteOutcome → Option ProdWriteOutcome
  | .waiting request _ =>
    if boardHeld p then some (.waiting request p)
    else some (evalProdWrite cfg p request)
  | _ => none

noncomputable def resumeNote (cfg : UnifiedConfig) (p : ProdState) :
    ProdWriteOutcome → Option (ProdWriteOutcome × Option NoteResponse)
  | .waiting (.core (.note n)) _ =>
    if boardHeld p then some (.waiting (.core (.note n)) p,none)
    else some (evalNote cfg p n)
  | _ => none

namespace HTTPAdmission
open ImportPublicationRecovery

theorem waiting_blocks_lookup (c : UnifiedConfig) (s : SpecHTTP.Service) (q : SpecEdit)
    (n : NoteInput) (held : boardWaiting s.prod = true) :
    SpecHTTP.evalSpec c s q = (s,.waiting q) ∧
    evalSpec c s.prod q = (.waiting (.core (.editSpec q)) s.prod,none) ∧
    evalNote c s.prod n = (.waiting (.core (.note n)) s.prod,none) := by
  have no : httpReady s.prod = false := by simp [httpReady,held]
  simp [SpecHTTP.evalSpec,evalSpec,evalNote,evalProdWrite,receiptRouteReady,held,no]

theorem waiting_blocks_dispatch (c : UnifiedConfig) (s : ProdState)
    (held : boardWaiting s = true) (next : UnifiedState) (renew : Option Nat)
    (entry : ProdWriteEntry) (handler : entry = .putTaskDocument ∨ entry = .postTaskRequests ∨
      entry = .postTaskRequestAnswer) :
    let r := ProdWriteRequest.routeDispatch entry renew next
    evalProdWrite c s r = .waiting r s := by
  have no : httpReady s = false := by simp [httpReady,held]
  rcases handler with rfl | rfl | rfl <;> simp [evalProdWrite,no,held]

theorem waiting_preserves_request {c : UnifiedConfig} {p t : ProdState} {req pending : ProdWriteRequest}
    (outcome : evalProdWrite c p req = .waiting pending t) :
    pending = req ∧ t = p ∧ boardWaiting p = true := by
  unfold evalProdWrite at outcome
  cases req <;> dsimp only at outcome
  all_goals repeat' first | split at outcome | cases outcome
  all_goals exact ⟨rfl,rfl,by assumption⟩

theorem same_document (c : UnifiedConfig) (s t : SpecHTTP.Service) (q : SpecEdit)
    (held : boardWaiting s.prod = true) :
    SpecHTTP.resume c t (SpecHTTP.evalSpec c s q).2 =
      if boardHeld t.prod then some (t,.waiting q) else some (SpecHTTP.evalSpec c t q) := by
  rw [(waiting_blocks_lookup c s q CoreExamples.firstInput held).1]
  rfl

theorem same_notification (c : UnifiedConfig) (s t : SpecHTTP.Service) (n : NoteInput)
    (held : boardWaiting s.prod = true) :
    resumeNote c t.prod (evalNote c s.prod n).1 =
      if boardHeld t.prod then some (.waiting (.core (.note n)) t.prod,none)
      else some (evalNote c t.prod n) := by
  rw [(waiting_blocks_lookup c s edit n held).2.2]
  rfl

set_option maxRecDepth 20000
set_option maxHeartbeats 8000000

private def cut (s : SpecHTTP.Service) (fs : PubFS) :=
  let p := s.prod
  {s with
    prod := applyUnifiedToProd p none
      {project p with control := {(project p).control with importPub := fs}} .postProjectImport}

private theorem publication (s : SpecHTTP.Service) (fs : PubFS)
    (next : PubStep cfg.control.importIntent s.prod.controlFiles.control.importPub fs) :
    ProdStep cfg s.prod (cut s fs).prod :=
  .execUnified (request := none) .postProjectImport none
    (.stepControl (.importPub rfl rfl rfl next)) rfl
    ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)

private def backed := cut importing ⟨true,.absent,.tree 1,.tree 0,.absent⟩
private def moved := cut backed ⟨true,.tree 1,.absent,.tree 0,.absent⟩
private def recorded := cut moved ⟨true,.tree 1,.absent,.tree 0,.matched⟩
private def cleaned := cut recorded ⟨true,.tree 1,.absent,.absent,.matched⟩
private def complete := cut cleaned (finalFS 1)

private def unlock (s : SpecHTTP.Service) :=
  let p := s.prod
  {s with
    prod := applyUnifiedToProd p none
      {project p with control := {(project p).control with importLeasePause := false}} .postProjectImport}

private theorem unlock_step (s : SpecHTTP.Service) (held : s.prod.controlFiles.control.importLeasePause = true)
    (clear : s.prod.controlFiles.control.importPub.intentPresent = false) :
    ProdStep cfg s.prod (unlock s).prod := by
  exact .execUnified (request := none) .postProjectImport none
    (.stepControl (.resumeImport held false false false false false
      (by change ImportLeasePause.runProjectPauseGate false false
            s.prod.controlFiles.control.importLeasePause s.prod.controlFiles.control.importPub.intentPresent
            false false false = 1
          rw [held,clear]; rfl))) rfl
    ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)

private def released := unlock complete
private noncomputable def queued := SpecHTTP.evalSpec cfg importing edit
private noncomputable def negative := SpecHTTP.evalSpec cfg importing stale
private noncomputable def posted := evalNote cfg importing.prod CoreExamples.firstInput

theorem requests_queued :
    ProdWellFormed cfg saved.prod ∧ Replies saved ∧ ProdStep cfg saved.prod importing.prod ∧
    queued = (importing,.waiting edit) ∧ negative = (importing,.waiting stale) ∧
    posted = (.waiting (.core (.note CoreExamples.firstInput)) importing.prod,none) ∧
    Path (ProdStep cfg) importing.prod complete.prod ∧
    complete.prod.controlFiles.control.importPub.intentPresent = false ∧
    SpecHTTP.resume cfg complete queued.2 = some (complete,.waiting edit) ∧
    ProdStep cfg complete.prod released.prod := by
  have path : Path (ProdStep cfg) importing.prod complete.prod :=
    .cons (publication importing _ (.exec rfl))
      (.cons (publication backed _ (.exec rfl))
      (.cons (publication moved _ (.exec rfl))
      (.cons (publication recorded _ (.exec rfl))
      (.cons (publication cleaned _ (.exec rfl)) (.nil _)))))
  exact ⟨written.2.1,closing_and_import.1,closing_and_import.2.2.2.2.2.2.2.1,
    rfl,rfl,rfl,path,rfl,rfl,unlock_step complete rfl rfl⟩

/-- No client retry or replacement body is supplied to the continuation. -/
theorem successful_import_resumes :
    Path (ProdStep cfg) saved.prod released.prod ∧
    SpecHTTP.resume cfg released queued.2 = some (released,.ok ⟨200,row⟩) ∧
    SpecHTTP.resume cfg released negative.2 = some (released,.error conflict) ∧
    resumeNote cfg released.prod posted.1 =
      some (.accepted released.prod,some (responseOf CoreExamples.firstInput.receipt)) ∧
    resumeWrite cfg released.prod posted.1 = some (.accepted released.prod) ∧
    SpecHTTP.resume cfg released (SpecHTTP.evalSpec cfg importing {edit with expected := 3}).2 =
      some (released,.error .idempotencyMismatch) := by
  obtain ⟨_,_,begin,_,_,_,path,_,_,finish⟩ := requests_queued
  exact ⟨.cons begin (path.append (.cons finish (.nil _))),rfl,rfl,rfl,rfl,rfl⟩

private def fresh := {edit with
  key := 23, expected := 3, git := ⟨"task/next","v2"⟩, digest := 120, received := 120}

private def committed := {released with prod := CoreExamples.after released.prod (.editSpec fresh)}

/-- A new key is also queued. Only the released state may receive its
commit. A final response cannot be resumed as another write. -/
theorem new_document_waits :
    SpecHTTP.evalSpec cfg importing fresh = (importing,.waiting fresh) ∧
    SpecHTTP.resume cfg complete (SpecHTTP.evalSpec cfg importing fresh).2 = some (complete,.waiting fresh) ∧
    SpecHTTP.resume cfg released (SpecHTTP.evalSpec cfg importing fresh).2 =
      some (committed,.ok ⟨200,fresh.apply row⟩) ∧
    ProdStep cfg released.prod committed.prod ∧
    (project committed.prod).multiTakeover.members = [fresh.apply row] ∧
    (fresh.apply row).cardRev = 4 ∧
    SpecHTTP.resume cfg committed (SpecHTTP.evalSpec cfg released fresh).2 = none := by
  have ok : evalProdWrite cfg released.prod (.core (.editSpec fresh)) = .accepted committed.prod := rfl
  exact ⟨rfl,rfl,rfl,(core_write_refines ok).1,rfl,rfl,rfl⟩

private def failedPublication := broken importing

theorem failed_import_resumes :
    ProdStep cfg saved.prod importing.prod ∧ ProdStep cfg importing.prod failedPublication.prod ∧
    SpecHTTP.resume cfg failedPublication queued.2 = some (failedPublication,.error .unavailable) ∧
    SpecHTTP.resume cfg failedPublication negative.2 = some (failedPublication,.error .unavailable) ∧
    resumeNote cfg failedPublication.prod posted.1 = some (.rejected .notReady failedPublication.prod,none) ∧
    SpecHTTP.Failure.unavailable.status = some 503 :=
  ⟨failed_import.2.2.2.2.1,failed_import.2.2.2.2.2.1,rfl,rfl,rfl,rfl⟩

private def closing := {complete with
  prod := startup complete.prod {complete.prod.controlFiles.control.startupLease with closing := true}}

theorem shutdown_while_waiting :
    ProdStep cfg complete.prod closing.prod ∧
    SpecHTTP.resume cfg closing queued.2 = some (closing,.waiting edit) ∧
    ProdStep cfg closing.prod (unlock closing).prod ∧
    SpecHTTP.resume cfg (unlock closing) queued.2 = some (unlock closing,.error .unavailable) := by
  have close : ProdStep cfg complete.prod closing.prod :=
    .execUnified (request := none) .loopStartupOpenReopen none
      (.stepControl (.startupLoad .beginClosing)) rfl
      ⟨(fun h => by cases h),(fun _ h => by cases h)⟩ (.unchanged rfl rfl)
  exact ⟨close,rfl,unlock_step closing rfl rfl,rfl⟩

theorem closing_stops_arrivals (c : UnifiedConfig) (s : SpecHTTP.Service) (q : SpecEdit) (n : NoteInput)
    (stop : s.prod.controlFiles.control.startupLease.closing = true) :
    SpecHTTP.evalSpec c s q = (s,.error .unavailable) ∧
    SpecHTTP.Failure.unavailable.status = some 503 ∧
    evalSpec c s.prod q = (.rejected .notReady s.prod,none) ∧
    evalNote c s.prod n = (.rejected .notReady s.prod,none) :=
  unavailable c s (lock_blocks _ (.inl stop)) (by simp [boardWaiting,routeReady,stop]) q n

theorem dispatch_on_close (c : UnifiedConfig) (s t : ProdState)
    (queued : boardWaiting s = true)
    (stop : t.controlFiles.control.startupLease.closing = true)
    (next : UnifiedState) (renew : Option Nat) (entry : ProdWriteEntry)
    (handler : entry = .putTaskDocument ∨ entry = .postTaskRequests ∨ entry = .postTaskRequestAnswer) :
    let r := ProdWriteRequest.routeDispatch entry renew next
    evalProdWrite c t r = .rejected .notReady t ∧
    resumeWrite c t (evalProdWrite c s r) =
      some (if boardHeld t then .waiting r t else .rejected .notReady t) := by
  intro r
  have fresh : evalProdWrite c t r = .rejected .notReady t := by
    have no := lock_blocks t (.inl stop)
    have done : boardWaiting t = false := by simp [boardWaiting,routeReady,stop]
    unfold r
    rcases handler with rfl | rfl | rfl <;> simp [evalProdWrite,no,done]
  refine ⟨fresh,?_⟩
  have start : evalProdWrite c s r = .waiting r s := waiting_blocks_dispatch c s queued next renew entry handler
  rw [start]
  simp only [resumeWrite, fresh]
  split <;> rfl

/-- Compare a new arrival and a previously admitted request with exactly
the same key and body while the importer still holds the mutex. -/
theorem shutdown_distinguishes_arrivals :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project saved.prod) ∧
    Path (ProdStep cfg) saved.prod closing.prod ∧
    closing.prod.controlFiles.control.startupLease.serving = true ∧
    routeReady closing.prod = false ∧ boardHeld closing.prod = true ∧
    Refuses closing ∧
    SpecHTTP.resume cfg closing queued.2 = some (closing,.waiting edit) ∧
    SpecHTTP.resume cfg closing negative.2 = some (closing,.waiting stale) ∧
    resumeNote cfg closing.prod posted.1 = some (.waiting (.core (.note CoreExamples.firstInput)) closing.prod,none) ∧
    resumeWrite cfg closing.prod posted.1 = some (.waiting (.core (.note CoreExamples.firstInput)) closing.prod) ∧
    resumeWrite cfg closing.prod (evalSpec cfg importing.prod edit).1 =
      some (.waiting (.core (.editSpec edit)) closing.prod) ∧
    ProdStep cfg closing.prod (unlock closing).prod ∧
    SpecHTTP.resume cfg (unlock closing) queued.2 = some (unlock closing,.error .unavailable) ∧
    SpecHTTP.resume cfg (unlock closing) negative.2 = some (unlock closing,.error .unavailable) ∧
    resumeNote cfg (unlock closing).prod posted.1 = some (.rejected .notReady (unlock closing).prod,none) ∧
    SpecHTTP.resume cfg (unlock closing) (SpecHTTP.evalSpec cfg closing edit).2 = none := by
  obtain ⟨_,_,enter,_,_,_,run,_,_,_⟩ := requests_queued
  obtain ⟨stop,held,release,refused⟩ := shutdown_while_waiting
  exact ⟨written.1,.cons enter (run.append (.cons stop (.nil _))),rfl,rfl,rfl,
    ⟨rfl,rfl,rfl,rfl⟩,held,rfl,rfl,rfl,rfl,release,refused,rfl,rfl,rfl⟩

def waitAudited : List Lean.Name := [``waiting_blocks_lookup,``waiting_blocks_dispatch,
  ``waiting_preserves_request,``same_document,``same_notification,``requests_queued,
  ``successful_import_resumes,``new_document_waits,``failed_import_resumes,``shutdown_while_waiting,
  ``closing_stops_arrivals,``dispatch_on_close,``shutdown_distinguishes_arrivals]

end HTTPAdmission
end KanderFormal.Proofs.UnifiedWorkflowRefinement

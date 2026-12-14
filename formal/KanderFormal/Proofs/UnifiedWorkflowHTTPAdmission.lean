import KanderFormal.Proofs.UnifiedWorkflowSpecReceipts

/-! Startup, shutdown and import failures surrounding a retry on a real
project. HTTP admission precedes both positive and negative receipts. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.HTTPAdmission
open KanderFormal UnifiedWorkflow MultiTakeoverModel CoreExamples WorkflowProgress

theorem unavailable (cfg : UnifiedConfig) (s : SpecHTTP.Service)
    (blocked : httpReady s.prod = false) (done : boardWaiting s.prod = false) (q : SpecEdit) (n : NoteInput) :
    SpecHTTP.evalSpec cfg s q = (s,.error .unavailable) ∧
    SpecHTTP.Failure.unavailable.status = some 503 ∧
    evalSpec cfg s.prod q = (.rejected .notReady s.prod,none) ∧
    evalNote cfg s.prod n = (.rejected .notReady s.prod,none) := by
  simp [SpecHTTP.evalSpec, SpecHTTP.Failure.status, evalNote, evalSpec, evalProdWrite,
    receiptRouteReady, blocked, done]

theorem dispatch_blocked (cfg : UnifiedConfig) (s : ProdState)
    (blocked : httpReady s = false) (done : boardWaiting s = false) (next : UnifiedState) :
    ProdRefused cfg s (.routeDispatch .putTaskDocument none next) .notReady s ∧
    ProdRefused cfg s (.routeDispatch .postTaskRequests none next) .notReady s ∧
    ProdRefused cfg s (.routeDispatch .postTaskRequestAnswer none next) .notReady s := by
  simp [ProdRefused,evalProdWrite,blocked,done]

/-- In a queued request the route lookup may already have succeeded.
Neither that result nor an old receipt authorizes bypassing lockBoard. -/
theorem lock_blocks (s : ProdState)
    (stop : s.controlFiles.control.startupLease.closing = true ∨
      s.controlFiles.importBroken = true) : httpReady s = false := by
  rcases stop with h | h <;> simp [httpReady, boardLockReady, h]

theorem route_blocks (s : ProdState)
    (stop : s.controlFiles.control.startupLease.serving = false ∨ s.controlFiles.projectOpen = false) :
    httpReady s = false := by
  rcases stop with h | h <;> simp [httpReady, routeReady, h]

set_option maxRecDepth 16000
set_option maxHeartbeats 6000000

def cfg := Prefix.config witnessUnifiedConfig
private def submitted := fromUnified submittedProject 100 (fun _ => 130)
private def noted := after submitted (.note firstInput)
def edit : SpecEdit where
  key := 21
  scope := 11
  taskID := 1
  holderTask := 1
  generation := 1
  tokenGen := 1
  expected := 2
  digest := 110
  received := 110
  git := ⟨"task/repaired","v2"⟩
def row := edit.apply (MultiTakeoverProgress.reviewSlot 1 .deliver)
private def updated : SpecHTTP.Service := {prod := after noted (.editSpec edit)}
def stale := {edit with key := 22}
def conflict := SpecHTTP.Failure.revisionConflict 1 2 3
def saved := updated.save stale conflict

def Replies (s : SpecHTTP.Service) :=
  SpecHTTP.evalSpec cfg s edit = (s,.ok ⟨200,row⟩) ∧
  SpecHTTP.evalSpec cfg s stale = (s,.error conflict) ∧
  evalNote cfg s.prod firstInput = (.accepted s.prod,some (responseOf firstInput.receipt))

theorem written :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project saved.prod) ∧
    ProdWellFormed cfg saved.prod ∧
    ProdStep cfg submitted noted ∧ ProdStep cfg noted updated.prod ∧
    evalNote cfg submitted firstInput = (.accepted noted,some (responseOf firstInput.receipt)) ∧
    SpecHTTP.evalSpec cfg {prod := noted} edit = (updated,.ok ⟨200,row⟩) ∧
    SpecHTTP.evalSpec cfg updated stale = (saved,.error conflict) ∧
    Replies saved := by
  have initial : ProdWellFormed cfg submitted :=
    fromUnified_wf (unified_safety_invariants published_submission.1 (Prefix.seed_inv _ _)).1 _ _
  have a : evalProdWrite cfg submitted (.core (.note firstInput)) = .accepted noted := rfl
  have b : evalProdWrite cfg noted (.core (.editSpec edit)) = .accepted updated.prod := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sb,eb⟩ := core_write_refines b
  have wf := (prod_step_refines_unified (prod_step_refines_unified initial sa).1 sb).1
  exact ⟨published_submission.1.append (.cons ea (.cons eb (.nil _))),wf,
    sa,sb,rfl,rfl,rfl,rfl,rfl,rfl⟩

def startup (p : ProdState) (sl : StartupLeaseRecovery.MultiProjectState) :=
  applyUnifiedToProd p none {project p with control := {p.controlFiles.control with
    startupLease := sl}} .loopStartupOpenReopen

private theorem startup_step (p : ProdState) (sl : StartupLeaseRecovery.MultiProjectState)
    (h : StartupLeaseRecovery.ServerLoadStep cfg.control.startupTTL p.controlFiles.control.startupLease sl) :
    ProdStep cfg p (startup p sl) :=
  .execUnified (request := none) .loopStartupOpenReopen none (.stepControl (.startupLoad h))
    rfl ⟨(fun h => by cases h),(fun _ h => by cases h)⟩ (.unchanged rfl rfl)

private def stopping := {saved with
  prod := startup saved.prod {saved.prod.controlFiles.control.startupLease with closing := true}}

def importing : SpecHTTP.Service :=
  let c := saved.prod.controlFiles.control
  let cp := cfg.control
  let u := {project saved.prod with control := {c with
    importLeasePause := true
    importPub := ImportPublicationRecovery.preparedFS cp.importTargetDigest cp.importSourceDigest}}
  {saved with prod := applyUnifiedToProd saved.prod none u .postProjectImport}

def Refuses (s : SpecHTTP.Service) :=
  SpecHTTP.evalSpec cfg s edit = (s,.error .unavailable) ∧
  SpecHTTP.evalSpec cfg s stale = (s,.error .unavailable) ∧
  evalNote cfg s.prod firstInput = (.rejected .notReady s.prod,none) ∧
  SpecHTTP.evalSpec cfg s {edit with expected := 3} = (s,.error .unavailable)

private theorem refuses (s : SpecHTTP.Service) (no : httpReady s.prod = false)
    (done : boardWaiting s.prod = false := by rfl) : Refuses s :=
  ⟨(unavailable cfg s no done edit firstInput).1,(unavailable cfg s no done stale firstInput).1,
    (unavailable cfg s no done edit firstInput).2.2.2,
    (unavailable cfg s no done {edit with expected := 3} firstInput).1⟩

theorem closing_and_import :
    Replies saved ∧ routeReady saved.prod = true ∧ boardLockReady saved.prod = true ∧
    ProdStep cfg saved.prod stopping.prod ∧ routeReady stopping.prod = false ∧
    boardLockReady stopping.prod = false ∧ Refuses stopping ∧
    ProdStep cfg saved.prod importing.prod ∧ routeReady importing.prod = true ∧
    boardWaiting importing.prod = true ∧ SpecHTTP.evalSpec cfg importing edit = (importing,.waiting edit) := by
  have begin : ProdStep cfg saved.prod importing.prod :=
    .execUnified (request := none) .postProjectImport none
      (.stepControl (.beginImport published_submission.2.1 false false rfl))
      rfl ⟨(fun h => by cases h),(fun _ h => by cases h)⟩ (.unchanged rfl rfl)
  exact ⟨written.2.2.2.2.2.2.2,rfl,rfl,startup_step _ _ .beginClosing,rfl,rfl,refuses _ rfl,
    begin,rfl,rfl,rfl⟩

def broken (s : SpecHTTP.Service) : SpecHTTP.Service :=
  {s with prod := {s.prod with controlFiles := {s.prod.controlFiles with importBroken := true}}}

/-- An unreadable intent and an unsuccessful recovery both mark the
project broken. The first case needs no readable publication record. -/
theorem failed_import :
    ProdStep cfg saved.prod (broken saved).prod ∧
    (broken saved).prod.controlFiles.control.importPub.intentPresent = false ∧
    routeReady (broken saved).prod = true ∧ Refuses (broken saved) ∧
    ProdStep cfg saved.prod importing.prod ∧
    ProdStep cfg importing.prod (broken importing).prod ∧ Refuses (broken importing) :=
  ⟨.markImportBroken true false rfl rfl rfl rfl,rfl,rfl,refuses _ rfl,
    closing_and_import.2.2.2.2.2.2.2.1,.markImportBroken false true rfl rfl rfl rfl,refuses _ rfl⟩

/-- Closing is terminal for one server. A fresh process starts from the
same durable state and has no published project until the startup kernel
publishes it. No old-process transition clears its closing flag. -/
def boot (s : SpecHTTP.Service) : SpecHTTP.Service :=
  let p := s.prod
  let c := p.controlFiles.control
  let sl := StartupLeaseRecovery.initialMultiProjectState c.startupLease.now c.startupLease.leaseExp
  {s with prod := {p with controlFiles := {p.controlFiles with
    projectOpen := false, importBroken := false, control := {c with startupLease := sl}}}}

theorem boot_preserves (s : SpecHTTP.Service) (wf : ProdWellFormed cfg s.prod) :
    ProdWellFormed cfg (boot s).prod ∧
    (boot s).prod.controlFiles.multiTakeover.specReceipts = s.prod.controlFiles.multiTakeover.specReceipts ∧
    (boot s).prod.controlFiles.control.notes = s.prod.controlFiles.control.notes ∧
    (boot s).refusals = s.refusals ∧ Refuses (boot s) := by
  have inv := wf.unifiedInv
  exact ⟨⟨{inv with controlInv := {inv.controlInv with
    startupLeaseInv := initialStartupLeaseInv _ _ _}}, wf.indexSynced,wf.eventBounds⟩,rfl,rfl,rfl,
    refuses _ rfl⟩

private def loading := boot stopping
private def failed :=
  let sl := loading.prod.controlFiles.control.startupLease
  startup loading.prod {sl with
    br := StartupLeaseRecovery.updateFn sl.br "project" {sl.br "project" with phase := 0}}

private def opened := startup failed {failed.controlFiles.control.startupLease with opened := true}
private def online := {loading with prod := startup opened {opened.controlFiles.control.startupLease with serving := true}}
private def published := {online with
  prod := applyUnifiedToProd online.prod none (publishProject cfg (project online.prod)) .loopStartupOpenReopen}

theorem recovered :
    ProdStep cfg saved.prod stopping.prod ∧ stopping.prod.controlFiles.control.startupLease.closing = true ∧
    loading = boot stopping ∧ Refuses loading ∧
    ProdStep cfg loading.prod failed ∧ ProdStep cfg failed opened ∧ ProdStep cfg opened online.prod ∧
    online.prod.controlFiles.control.startupLease.serving = true ∧
    online.prod.controlFiles.projectOpen = false ∧ Refuses online ∧
    ProdStep cfg online.prod published.prod ∧ ProdWellFormed cfg published.prod ∧
    httpReady published.prod = true ∧ Replies published := by
  have stop : ProdStep cfg saved.prod stopping.prod := startup_step _ _ .beginClosing
  have wf := (boot_preserves stopping (prod_step_refines_unified written.2.1 stop).1).1
  have fail : ProdStep cfg loading.prod failed :=
    startup_step _ _ (.loadOpenFail "project" false 0 rfl rfl rfl rfl
      (by rw [BoardRecovery.step_openFail]; rfl))
  have empty : ∀ id, (failed.controlFiles.control.startupLease.br id).phase = 0 := by
    intro id
    let sl := loading.prod.controlFiles.control.startupLease
    change (StartupLeaseRecovery.updateFn sl.br "project" {sl.br "project" with phase := 0} id).phase = 0
    unfold StartupLeaseRecovery.updateFn
    split <;> rfl
  have load : ProdStep cfg failed opened :=
    startup_step _ _ (.finishOpenLoad rfl rfl rfl rfl
      (by intro id h; exact ((by decide : (0 : Nat) ≠ 2) ((empty id).symm.trans h)).elim))
  have serve : ProdStep cfg opened online.prod :=
    startup_step _ _ (.publishServerReady rfl rfl rfl rfl
      (by intro id h; exact ((by decide : (0 : Nat) ≠ 2) ((empty id).symm.trans h)).elim))
  have publish : ProdStep cfg online.prod published.prod :=
    .execUnified (request := none) .loopStartupOpenReopen none
      (publish_project_step cfg _ rfl rfl rfl (by decide)) rfl
      ⟨(fun h => by cases h),(fun _ h => by cases h)⟩ (.unchanged rfl rfl)
  have ready := (prod_step_refines_unified (prod_step_refines_unified (prod_step_refines_unified wf fail).1 load).1 serve).1
  exact ⟨stop,rfl,rfl,refuses _ rfl,fail,load,serve,rfl,rfl,refuses _ rfl,publish,
    (prod_step_refines_unified ready publish).1,rfl,rfl,rfl,rfl⟩

private def waiting : SpecHTTP.Service :=
  let sl := loading.prod.controlFiles.control.startupLease
  {loading with prod := startup loading.prod {sl with
    br := StartupLeaseRecovery.updateFn sl.br "project"
      {sl.br "project" with phase := 2, leases := true, idxValid := true}
    leaseExp := StartupLeaseRecovery.updateFn sl.leaseExp "project"
      (StartupLeaseOpen.extendStartupLease sl.now cfg.control.startupTTL (sl.leaseExp "project"))}}

/-- Opening the project cannot, by itself, enable replay before the
process publishes readiness. -/
theorem open_before_serving :
    ProdStep cfg loading.prod waiting.prod ∧ waiting.prod.controlFiles.projectOpen = true ∧
    boardLockReady waiting.prod = true ∧ Refuses waiting :=
  ⟨startup_step _ _ (.loadOpenSucceed "project" 0 0 rfl rfl rfl rfl
    (by rw [BoardRecovery.step_openSucceed]; rfl)),rfl,rfl,refuses _ rfl⟩

def audited : List Lean.Name := [``unavailable,``dispatch_blocked,``lock_blocks,``route_blocks,
  ``written,``closing_and_import,``failed_import,``boot_preserves,``recovered,``open_before_serving]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.HTTPAdmission

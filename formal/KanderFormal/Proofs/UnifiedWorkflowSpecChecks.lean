import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! Repair the branch of a submitted review card through the concrete
document endpoint. Both reconciliation results start at that same write. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecChecks

open KanderFormal UnifiedWorkflow MultiTakeoverModel CoreExamples WorkflowProgress

set_option maxRecDepth 12000
set_option maxHeartbeats 5000000

private def cfg := Prefix.config witnessUnifiedConfig
private def before := fromUnified submittedProject 100 (fun _ => 130)
private def old := MultiTakeoverProgress.reviewSlot 1 .deliver
private def edit : SpecEdit where
  key := 71
  scope := 12
  taskID := 1
  expected := 2
  generation := 1
  tokenGen := 1
  holderTask := 1
  git := ⟨"task/repaired", "v2"⟩
  digest := 201
  received := 201

private def changed (q : SpecEdit) :=
  {submittedProject with multiTakeover := {submittedProject.multiTakeover with
    members := [q.apply old]
    specReceipts := [(q,q.apply old)]}}

private def persisted (q : SpecEdit) :=
  applyUnifiedToProd before none (changed q) .putTaskDocument

private def updated := persisted edit
private def row := edit.apply old
private def oid := MultiTakeoverProgress.exampleSource.val

private def observation (git : TaskGit) : GroupObservation :=
  ⟨1,1,1,[(1,3,{commit := oid})],[(⟨1,git.branch,git.target,oid⟩,true)]⟩

private def blocked : Mirrors := fun _ => ⟨0,0,0,0,true,false⟩
private def accepted : Mirrors := fun _ => ⟨2,3,3,0,false,false⟩
private def reconcile (q : GroupObservation) (next : Mirrors) :=
  let u := project updated
  applyUnifiedToProd updated none {u with multiTakeover := reconcileResult u.multiTakeover u.roster q next} .postGroupReconcile

private theorem written :
    evalProdWrite cfg before (.core (.editSpec edit)) = .accepted updated := rfl

theorem review_spec_written :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project before) ∧
    ProdWellFormed cfg before ∧
    (project before).multiTakeover.members = [old] ∧
    evalProdWrite cfg before (.core (.editSpec edit)) = .accepted updated ∧
    ProdStep cfg before updated ∧ ProdWellFormed cfg updated ∧
    (project updated).multiTakeover.members = [row] ∧
    row.cardRev = 3 ∧ row.claim = old.claim ∧ row.delivery = old.delivery ∧ row.card.dec = 0 ∧
    execRead .getTaskDocument updated {taskID := 1, path := "spec.md"} =
      .getTaskDocument (.found ⟨1,"spec.md",3,.editedSpec 201 "task/repaired" "v2"⟩) ∧
    execRead .getTask updated {taskID := 1} = .getTask (.found ⟨1,3,true,1,2,3,none,130⟩) ∧
    (readView updated).taskList = some [⟨1,3,1,false,3⟩] ∧
    updated.taskIndex.rows = [⟨1,3,true,1,2,130,3⟩] := by
  have wf : ProdWellFormed cfg before :=
    fromUnified_wf (unified_safety_invariants published_submission.1 (Prefix.seed_inv _ _)).1 _ _
  have step := (core_write_refines written).1
  exact ⟨published_submission.1,wf,rfl,written,step,(prod_step_refines_unified wf step).1,
    rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def refuses (p : ProdState) (q : SpecEdit) :=
  ProdRefused cfg p (.core (.editSpec q)) .invalidTransition p

private def retarget := {edit with git := ⟨"task/repaired","release/v3"⟩, digest := 202, received := 202}

theorem spec_guards :
    refuses before {edit with expected := 1} ∧ refuses updated {edit with key := 72} ∧
    refuses before {edit with generation := 2} ∧ refuses before {edit with tokenGen := 2} ∧
    refuses before {edit with holderTask := 2} ∧ refuses before {edit with taskID := 2} ∧ refuses before {edit with digest := 202} ∧
    refuses before {edit with epoch := 1, round := 1} ∧ refuses before {edit with path := "report.md"} ∧
    refuses before {retarget with git := ⟨"task/repaired","HEAD"⟩, decision := "approve target"} ∧
    refuses before retarget ∧
    let decided := {retarget with decision := "approve target"}
    evalProdWrite cfg before (.core (.editSpec decided)) = .accepted (persisted decided) ∧
    (readView (persisted decided)).tasks.decisions = [(1,1)] ∧
    deliveryAllowed submittedProject.control (decided.apply old) (observation edit.git) = false ∧
    deliveryAllowed submittedProject.control (decided.apply old) (observation decided.git) = true :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def Checked (q : GroupObservation) (next : Mirrors) :=
  CheckedReconcile cfg.control.checkpointParams (project updated).multiTakeover
    (project updated).roster (project updated).control q next

private theorem stale : Checked (observation old.git) blocked := by
  refine ⟨?_,rfl,by decide,by decide,rfl,?_,?_,?_⟩
  · rw [ServerGroupLease.step_require]; rfl
  · intro m mem _
    change m ∈ [row] at mem
    obtain rfl := List.mem_singleton.mp mem
    rfl
  · dsimp only; rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]; rfl
  · rw [ServerGroupLease.step_writeAfter]; rfl

private theorem fresh : Checked (observation edit.git) accepted := by
  refine ⟨?_,rfl,by decide,by decide,rfl,?_,?_,?_⟩
  · rw [ServerGroupLease.step_require]; rfl
  · intro m mem _
    change m ∈ [row] at mem
    obtain rfl := List.mem_singleton.mp mem
    rfl
  · dsimp only; rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]; rfl
  · rw [ServerGroupLease.step_writeAfter]; rfl

private theorem commit {q : GroupObservation} {next : Mirrors} (h : Checked q next) :
    ProdStep cfg updated (reconcile q next) :=
  .execUnified (request := none) .postGroupReconcile none
    (.reconcile q next h published_submission.2) (.inl (.inr ⟨_,q,next,h,rfl⟩))
    ⟨(by intro e; cases e),(by intro i e; cases e)⟩ (.unchanged rfl rfl)

theorem edited_branch_reconciled :
    ProdStep cfg before updated ∧
    (observation old.git).rows = (observation edit.git).rows ∧
    deliveryAllowed submittedProject.control row (observation old.git) = false ∧
    (∀ next, Checked (observation old.git) next → next 1 = blocked 1) ∧
    ProdStep cfg updated (reconcile (observation old.git) blocked) ∧
    (project (reconcile (observation old.git) blocked)).multiTakeover.mirror.deliveries 1 = none ∧
    deliveryAllowed submittedProject.control row (observation edit.git) = true ∧
    ProdStep cfg updated (reconcile (observation edit.git) accepted) ∧
    (project (reconcile (observation edit.git) accepted)).multiTakeover.mirror.deliveries 1 =
      some (1, oid) := by
  refine ⟨(core_write_refines written).1,rfl,rfl,?_,commit stale,rfl,rfl,commit fresh,rfl⟩
  intro next h
  exact CoordinatorMember.enc_inj (Option.some.inj
    ((h.verified row (List.mem_singleton_self _) rfl).symm.trans
      (stale.verified row (List.mem_singleton_self _) rfl)))

/-- An edit leaves the previous delivery revision behind. It cannot be
dispatched as a new delivery publication through the move endpoint. -/
theorem spec_edit_is_not_move :
    entryAllows .putTaskDocument (project before) (project updated) ∧
    ProdRefused cfg before (.routeDispatch .postTaskMove none (project updated))
      .routeDisallowed before := by
  have beforeRev : old.cardRev ≠ row.cardRev := by decide
  let rev := fun u : UnifiedState => u.multiTakeover.members.head?.map (·.cardRev)
  have deny : ¬entryAllows .postTaskMove (project before) (project updated) := by
    rintro (a | b | c | d | e | f | g)
    · have same := congrArg rev a; change some 3 = some 2 at same; cases same
    · rcases b.2.2 0 old row rfl rfl with eq | h
      · exact beforeRev (congrArg MemberSlot.cardRev eq)
      exact beforeRev h.2.1.symm
    · rcases c.2.2 0 old row rfl rfl with eq | h
      · exact beforeRev (congrArg MemberSlot.cardRev eq)
      exact beforeRev h.2.1.symm
    · have same := congrArg rev d.1; change some 3 = some 2 at same; cases same
    · have same := congrArg rev e.1; change some 3 = some 2 at same; cases same
    · rcases f.2.2 0 old row rfl rfl with eq | h
      · exact beforeRev (congrArg MemberSlot.cardRev eq)
      exact beforeRev h.2.2.2.2.2.2
    · obtain ⟨_,_,_,_,eq⟩ := g
      have same := congrArg rev eq; change some 3 = some 2 at same; cases same
  refine ⟨.inr (.inr ⟨0, old, edit, rfl, rfl, ⟨by decide,rfl⟩, rfl⟩), ?_⟩
  have hs := (core_write_refines written).2
  unfold ProdRefused evalProdWrite
  letI := Classical.propDecidable
  simp [hs, deny]

/-- The lifecycle decision and the retained bytes are governed by one
condition. A decision accompanying an unchanged target appends nothing. -/
theorem committed_digest (q : SpecEdit) (m : MemberSlot) :
    (q.apply m).specDigest = some (q.committedDigest m) ∧
    (q.committedDigest m ≠ q.baseDigest m ↔
      CardLifecycle.records m.card (q.change m) q.approved = true) := by
  refine ⟨rfl, ?_⟩
  unfold SpecEdit.committedDigest SpecEdit.snapshot
  cases CardLifecycle.records m.card (q.change m) q.approved
  · simp [StoredSpec.digest]
  · simp only [↓reduceIte, iff_true]
    exact appended_digest_ne_normalized _ _

private def approvedEdit := {retarget with decision := "approve target"}
private def targetState := persisted approvedEdit
private def targetMember := approvedEdit.apply old
private def stored : StoredSpec := ⟨202, some ⟨3,"approve target","v2","release/v3"⟩⟩
private def doc (digest : Nat) : ProdReadOutput :=
  .getTaskDocument (.found ⟨1,"spec.md",3,.editedSpec digest "task/repaired" "release/v3"⟩)
private def readSpec (p : ProdState) :=
  execRead .getTaskDocument p {taskID := 1, path := "spec.md"}
private def docs : List IssueProviderJoint.MemberEvidence := [⟨1,stored.digest,true,1,true,none⟩]
private theorem saved :
    evalProdWrite cfg before (.core (.editSpec approvedEdit)) = .accepted targetState := rfl

theorem approved_target_snapshot :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project before) ∧
    ProdWellFormed cfg before ∧
    evalProdWrite cfg before (.core (.editSpec approvedEdit)) = .accepted targetState ∧
    ProdStep cfg before targetState ∧ ProdWellFormed cfg targetState ∧
    (project targetState).multiTakeover.members = [targetMember] ∧
    targetMember.storedSpec = some stored ∧ targetMember.card.dec = 1 ∧
    readSpec targetState = doc stored.digest ∧ readSpec targetState ≠ doc approvedEdit.received ∧
    targetState.taskIndex.rows = [⟨1,3,true,1,2,130,3⟩] ∧
    (readView targetState).taskList = some [⟨1,3,1,false,3⟩] ∧
    execRead .getTask targetState {taskID := 1} = .getTask (.found ⟨1,3,true,1,2,3,none,130⟩) ∧
    execRead .querySnapshot targetState = .querySnapshot ([⟨1,3,true,1,2,3,none,130⟩],docs,[1]) ∧
    execRead .getIssuesIndex targetState = .getIssuesIndex (submittedProject.control.issueImport,docs) := by
  have step := (core_write_refines saved).1
  have wf := review_spec_written.2.1
  refine ⟨published_submission.1,wf,saved,step,(prod_step_refines_unified wf step).1,
    rfl,rfl,rfl,rfl,?_,rfl,rfl,rfl,rfl,rfl⟩
  intro eq
  change doc stored.digest = doc approvedEdit.received at eq
  have ne := (committed_digest approvedEdit old).2.mpr rfl
  change stored.digest ≠ approvedEdit.received at ne
  exact ne (by simpa only [doc, ProdReadOutput.getTaskDocument.injEq,
    TaskResponse.found.injEq, DocumentView.mk.injEq, DocumentBody.editedSpec.injEq,
    true_and, and_true] using eq)

theorem decision_body_guards :
    refuses before {retarget with decision := "   "} ∧
    refuses before {approvedEdit with digest := stored.digest} ∧
    (edit.apply old).storedSpec = some ⟨201,none⟩ ∧
    ({edit with decision := "approve target"} : SpecEdit).committedDigest old = 201 ∧
    ({approvedEdit with decision := "different"} : SpecEdit).committedDigest old ≠ stored.digest := by
  refine ⟨rfl,?_,rfl,rfl,by decide⟩
  rfl

private def TargetCheck (git : TaskGit) (next : Mirrors) :=
  CheckedReconcile cfg.control.checkpointParams (project targetState).multiTakeover
    (project targetState).roster (project targetState).control (observation git) next

private def checkpoint (git : TaskGit) (next : Mirrors) :=
  let u := project targetState
  let mt := reconcileResult u.multiTakeover u.roster (observation git) next
  applyUnifiedToProd targetState none {u with multiTakeover := mt} .postGroupReconcile

private theorem checkpointStep {git : TaskGit} {next : Mirrors} (h : TargetCheck git next) :
    ProdStep cfg targetState (checkpoint git next) :=
  .execUnified (request := none) .postGroupReconcile none
    (.reconcile (observation git) next h published_submission.2)
    (.inl (.inr ⟨_,observation git,next,h,rfl⟩))
    ⟨(by intro e; cases e),(by intro i e; cases e)⟩ (.unchanged rfl rfl)

theorem approved_target_reconciled :
    ProdStep cfg before targetState ∧
    edit.git.branch = approvedEdit.git.branch ∧
    (observation edit.git).rows = (observation approvedEdit.git).rows ∧
    ProdStep cfg targetState (checkpoint edit.git blocked) ∧
    (project (checkpoint edit.git blocked)).multiTakeover.mirror.deliveries 1 = none ∧
    readSpec (checkpoint edit.git blocked) = doc stored.digest ∧
    ProdStep cfg targetState (checkpoint approvedEdit.git accepted) ∧
    (project (checkpoint approvedEdit.git accepted)).multiTakeover.mirror.deliveries 1 = some (1,oid) ∧
    readSpec (checkpoint approvedEdit.git accepted) = doc stored.digest := by
  refine ⟨(core_write_refines saved).1,rfl,rfl,checkpointStep ?_,rfl,rfl,checkpointStep ?_,rfl,rfl⟩
  all_goals
    refine ⟨?_,rfl,by decide,by decide,rfl,?_,?_,?_⟩
    · rw [ServerGroupLease.step_require]; rfl
    · intro m mem _
      change m ∈ [targetMember] at mem
      obtain rfl := List.mem_singleton.mp mem
      rfl
    · dsimp only; rw [Coordinator.step_reconcile _ _ (by decide) (by decide)]; rfl
    · rw [ServerGroupLease.step_writeAfter]; rfl

/-- A committed request can be replayed even if the card and lease moved on. -/
theorem replay_spec (cfg : UnifiedConfig) (p : ProdState) (q : SpecEdit) (task : MemberSlot)
    (ready : httpReady p = true)
    (hit : specReplay p.controlFiles.multiTakeover q = some task) :
    evalSpec cfg p q = (.accepted p,some ⟨200,task⟩) := by
  simp [evalSpec, evalProdWrite, replayReceipt, hit, receiptRouteReady, ready]

theorem spec_commit_stores (s : MultiState) (i : Nat) (q : SpecEdit) (m : MemberSlot)
    (valid : q.authorized s.bounds m) (fresh : freeReceipt s q.scopedKey = true) :
    specReplay {s with
      members := setSlot s.members i (q.apply m)
      specReceipts := (q,q.apply m) :: s.specReceipts} q = some (q.apply m) := by
  have key : q.key ≠ 0 := by
    simp [freeReceipt,SpecEdit.scopedKey] at fresh
    exact fresh.1
  have same := valid.2.2.2.1
  cases q
  simp at same key
  simp [specReplay, sameSpecRequest, specAt, guard, key, same]

theorem service_preserves_spec_receipt {s t : MultiState} (step : MultiTakeoverStep s t)
    {k : ScopedKey} {v : SpecEdit × MemberSlot} (old : specAt s k = some v) :
    specAt t k = some v := by
  cases step with
  | editSpec q _ _ valid =>
    have ne : q.scopedKey ≠ k := by
      intro eq
      have fresh := valid.2
      simp [freeReceipt,eq,old] at fresh
    unfold specAt at *
    simp [ne,old]
  | _ => exact old

theorem unified_preserves_spec_receipt {cfg : UnifiedConfig} {s t : UnifiedState}
    (step : UnifiedStep cfg s t) {k : ScopedKey} {v : SpecEdit × MemberSlot}
    (old : specAt s.multiTakeover k = some v) :
    specAt t.multiTakeover k = some v := by
  cases step with
  | stepMultiTakeover _ _ hs => exact service_preserves_spec_receipt hs old
  | stepTargetCommit _ _ write => exact service_preserves_spec_receipt write.service old
  | executeTaskWrite => unfold ExecutionCommit.apply; split <;> exact old
  | _ => exact old

private def again : SpecEdit := {edit with
  expected := 3, key := 72, git := ⟨"task/second", "v2"⟩, digest := 205, received := 205}

private def revised := after updated (.editSpec again)
private def mismatch (q : SpecEdit) :=
  evalSpec cfg updated q = (.rejected .idempotencyMismatch updated,none)

theorem scoped_retries :
    ProdStep cfg before updated ∧
    evalSpec cfg before edit = (.accepted updated,some ⟨200,row⟩) ∧
    evalSpec cfg updated edit = (.accepted updated,some ⟨200,row⟩) ∧
    refuses updated {edit with key := 0} ∧
    refuses updated {edit with key := 72} ∧
    refuses updated {edit with scope := 13} ∧
    refuses updated {edit with proofs := 5} ∧
    refuses updated {edit with tokenGen := 2} ∧
    refuses updated {edit with holderTask := 2} ∧
    refuses updated {edit with path := "report.md"} ∧
    refuses updated {edit with taskID := 2} ∧
    refuses updated {edit with received := 203} ∧
    mismatch {edit with expected := 3} ∧
    mismatch {edit with digest := 203, received := 203} ∧
    mismatch {edit with git := ⟨"task/different","v2"⟩} ∧
    mismatch {edit with round := 1} ∧ mismatch {edit with epoch := 1} ∧
    mismatch {edit with decision := "approve target"} :=
  ⟨(core_write_refines written).1,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def anotherCaller := {again with scope := 13, key := edit.key}
private def anotherResult := after updated (.editSpec anotherCaller)

theorem same_operation_distinct_scopes :
    refuses before {edit with key := 0} ∧
    ProdStep cfg updated anotherResult ∧
    evalSpec cfg updated anotherCaller = (.accepted anotherResult,some ⟨200,anotherCaller.apply row⟩) ∧
    evalSpec cfg anotherResult edit = (.accepted anotherResult,some ⟨200,row⟩) ∧
    evalSpec cfg anotherResult anotherCaller = (.accepted anotherResult,some ⟨200,anotherCaller.apply row⟩) := by
  have next : evalProdWrite cfg updated (.core (.editSpec anotherCaller)) = .accepted anotherResult := rfl
  exact ⟨rfl,(core_write_refines next).1,rfl,rfl,rfl⟩

theorem replay_after_revision :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project revised) ∧
    ProdStep cfg updated revised ∧ ProdWellFormed cfg revised ∧
    evalSpec cfg updated again = (.accepted revised,some ⟨200,again.apply row⟩) ∧
    evalSpec cfg revised edit = (.accepted revised,some ⟨200,row⟩) ∧
    row.cardRev = 3 ∧
    (project revised).multiTakeover.members = [again.apply row] ∧
    (again.apply row).cardRev = 4 ∧
    (again.apply row).git.branch = "task/second" := by
  have next : evalProdWrite cfg updated (.core (.editSpec again)) = .accepted revised := rfl
  obtain ⟨s,h⟩ := core_write_refines next
  have path := review_spec_written.1.append (.cons (core_write_refines written).2 (.cons h (.nil _)))
  exact ⟨path,s,(prod_step_refines_unified review_spec_written.2.2.2.2.2.1 s).1,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def note : NoteInput := {
  taskID := edit.taskID, generation := edit.generation, key := edit.key, scope := edit.scope,
  holderTask := edit.holderTask, tokenGen := edit.tokenGen, proofs := edit.proofs,
  sender := 9, message := "check the branch" }

private def notified := after before (.note note)
private def repaired := after notified (.editSpec edit)

theorem same_key_distinct_operations :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project repaired) ∧
    ProdWellFormed cfg repaired ∧ ProdStep cfg before notified ∧ ProdStep cfg notified repaired ∧
    evalNote cfg repaired note = (.accepted repaired,some (responseOf note.receipt)) ∧
    evalSpec cfg repaired edit = (.accepted repaired,some ⟨200,row⟩) ∧
    evalNote cfg updated note = (.accepted (after updated (.note note)),some (responseOf note.receipt)) := by
  have a : evalProdWrite cfg before (.core (.note note)) = .accepted notified := rfl
  have b : evalProdWrite cfg notified (.core (.editSpec edit)) = .accepted repaired := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sb,eb⟩ := core_write_refines b
  have wf := (prod_step_refines_unified (prod_step_refines_unified review_spec_written.2.1 sa).1 sb).1
  exact ⟨review_spec_written.1.append (.cons ea (.cons eb (.nil _))),wf,sa,sb,rfl,rfl,rfl⟩

def audited : List Lean.Name :=
  [``appended_digest_ne_normalized, ``committed_digest, ``approved_target_snapshot,
   ``decision_body_guards, ``approved_target_reconciled, ``replay_spec, ``spec_commit_stores, ``service_preserves_spec_receipt, ``unified_preserves_spec_receipt,
   ``scoped_retries, ``same_operation_distinct_scopes, ``replay_after_revision, ``same_key_distinct_operations,
   ``submitted_snapshot, ``publish_project_step, ``published_submission, ``spec_edit_is_not_move, ``review_spec_written, ``spec_guards, ``edited_branch_reconciled]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecChecks

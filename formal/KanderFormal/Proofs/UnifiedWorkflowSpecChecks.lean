import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! Repair the branch of a submitted review card through the concrete
document endpoint. Both reconciliation results start at that same write. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecChecks

open KanderFormal UnifiedWorkflow MultiTakeoverModel CoreExamples WorkflowProgress

set_option maxRecDepth 12000
set_option maxHeartbeats 5000000

private def cfg := Prefix.config witnessUnifiedConfig
private def before := fromUnified afterSubmit 100 (fun _ => 130)
private def old := MultiTakeoverProgress.reviewSlot 1 .deliver
private def edit : SpecEdit where
  taskID := 1
  expected := 2
  generation := 1
  tokenGen := 1
  holderTask := 1
  git := ⟨"task/repaired", "v2"⟩
  digest := 201
  received := 201

private def changed (q : SpecEdit) :=
  {afterSubmit with multiTakeover := {afterSubmit.multiTakeover with members := [q.apply old]}}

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
    fromUnified_wf (unified_safety_invariants submitted_snapshot.1 (Prefix.seed_inv _ _)).1 _ _
  have step := (core_write_refines written).1
  exact ⟨submitted_snapshot.1,wf,rfl,written,step,(prod_step_refines_unified wf step).1,
    rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def refuses (p : ProdState) (q : SpecEdit) :=
  ProdRefused cfg p (.core (.editSpec q)) .invalidTransition p

private def retarget := {edit with git := ⟨"task/repaired","release/v3"⟩, digest := 202, received := 202}

theorem spec_guards :
    refuses before {edit with expected := 1} ∧ refuses updated edit ∧
    refuses before {edit with generation := 2} ∧ refuses before {edit with tokenGen := 2} ∧
    refuses before {edit with holderTask := 2} ∧ refuses before {edit with taskID := 2} ∧ refuses before {edit with digest := 202} ∧
    refuses before {edit with epoch := 1, round := 1} ∧ refuses before {edit with path := "report.md"} ∧
    refuses before {retarget with git := ⟨"task/repaired","HEAD"⟩, decision := true} ∧
    refuses before retarget ∧
    let decided := {retarget with decision := true}
    evalProdWrite cfg before (.core (.editSpec decided)) = .accepted (persisted decided) ∧
    (readView (persisted decided)).tasks.decisions = [(1,1)] ∧
    deliveryAllowed afterSubmit.control (decided.apply old) (observation edit.git) = false ∧
    deliveryAllowed afterSubmit.control (decided.apply old) (observation decided.git) = true :=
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
    (.reconcile q next h submitted_snapshot.2) (.inl (.inr ⟨_,q,next,h,rfl⟩))
    ⟨(by intro e; cases e),(by intro i e; cases e)⟩ (.unchanged rfl rfl)

theorem edited_branch_reconciled :
    ProdStep cfg before updated ∧
    (observation old.git).rows = (observation edit.git).rows ∧
    deliveryAllowed afterSubmit.control row (observation old.git) = false ∧
    (∀ next, Checked (observation old.git) next → next 1 = blocked 1) ∧
    ProdStep cfg updated (reconcile (observation old.git) blocked) ∧
    (project (reconcile (observation old.git) blocked)).multiTakeover.mirror.deliveries 1 = none ∧
    deliveryAllowed afterSubmit.control row (observation edit.git) = true ∧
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
  refine ⟨.inr (.inr ⟨0, old, edit, rfl, rfl, by decide, rfl⟩), ?_⟩
  have hs := (core_write_refines written).2
  unfold ProdRefused evalProdWrite
  letI := Classical.propDecidable
  simp [hs, deny]

def audited : List Lean.Name :=
  [``submitted_snapshot, ``spec_edit_is_not_move, ``review_spec_written, ``spec_guards, ``edited_branch_reconciled]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.SpecChecks

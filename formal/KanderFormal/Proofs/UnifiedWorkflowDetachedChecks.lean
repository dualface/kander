import KanderFormal.Proofs.UnifiedWorkflowProdRequests

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples
open KanderFormal UnifiedWorkflow MultiTakeoverModel

private def write (s : ProdState) (r : CoreWrite) : ProdState :=
  match executeCore witnessUnifiedConfig (project s) r with
  | none => s
  | some m => applyUnifiedToProd s none m.next m.entry

private def detached := write holder (removal false)
private def beforeMove := (project detached).roster.getD
  ⟨1, Rework.witnessSealWindow, Rework.witnessPlan, ⟨true,2,1,false,0⟩, []⟩
private def removedSlot := detachedWrite (initSlot 4 .deliver) ⟨0,false,0,false⟩
private def todoSlot := detachedWrite removedSlot ⟨1,true,0,false⟩
private def workingSlot := {detachedWrite todoSlot ⟨2,true,0,false⟩ with claim := ⟨true,2,1,true⟩}
private def movedSolo := applyUnifiedToProd detached none
  {project detached with roster := some {beforeMove with detached := [todoSlot]}} .postTaskMove
private def claimedSolo := applyUnifiedToProd movedSolo none
  {project movedSolo with roster := some {beforeMove with detached := [workingSlot]}} .postTaskClaim

/- A real removal leaves three group rows and transfers the fourth to the
independent claim store. An ordinary group member can still advance. -/
set_option maxRecDepth 10000 in
set_option maxHeartbeats 3000000 in
theorem detached_task_claims_independently :
    ∃ q : ProdState, q = detached ∧ evalProdWrite witnessUnifiedConfig holder (.core (removal false)) = .accepted q ∧
      ProdStep witnessUnifiedConfig holder q ∧
      (project q).residual.slots.map (·.taskID) = ["t1", "t2", "t3"] ∧
      execRead .getTask q {taskID := 4} = .getTask (.found ⟨4,0,false,0,0,2,none,0⟩) ∧
      ProdStep witnessUnifiedConfig q movedSolo ∧ ProdStep witnessUnifiedConfig movedSolo claimedSolo ∧
      ∃ s, s = claimedSolo ∧ WorkflowProgress.Path (ProdStep witnessUnifiedConfig) q s ∧
        ProdWellFormed witnessUnifiedConfig s ∧ (readView s).groupMembers = [1,2,3] ∧
        s.taskIndex.rows[3]? = some ⟨4,2,true,1,2,190,4⟩ ∧
        (readView s).taskList.bind (·[3]?) = some ⟨4,2,1,false,4⟩ ∧
        execRead .getTask s {taskID := 4} = .getTask (.found ⟨4,2,true,1,2,4,none,190⟩) ∧
        execRead .getTaskDocument s {taskID := 4, path := "spec.md"} =
          .getTaskDocument (.found ⟨4,"spec.md",4,.spec (some 104)⟩) ∧
        execRead .getTaskExecution s {taskID := 4} =
          .getTaskExecution (.found (⟨4,1,130,false⟩,⟨true,2,1,true⟩,190,none)) ∧
        (publishIndex s).taskIndex.rows = s.taskIndex.rows ∧
        (∃ later, ProdStep witnessUnifiedConfig s later ∧ later.env.now = 190 ∧
         execRead .getTask later {taskID := 4} = .getTask (.found ⟨4,2,true,1,5,4,none,190⟩) ∧
         (readView later).taskList.bind (·[3]?) = some ⟨4,2,1,true,4⟩) ∧
        ∃ v, WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) (project q) v ∧
        groupIDs v = [1,2,3] ∧
        (∃ r, v.roster = some r ∧ r.detached = [workingSlot]) ∧
        (∀ a : Attestation, a.taskID = 4 → ∀ m, ¬a.Valid v.multiTakeover m) ∧
        rosterMemberMap v.multiTakeover.members 4 = none ∧
        (∀ gen, (4,gen) ∉ rosterPairs v.multiTakeover.members) ∧
        v.multiTakeover.members[0]?.map (·.card.col) = some 1 := by
  let q := detached
  have ok : evalProdWrite witnessUnifiedConfig holder (.core (removal false)) = .accepted q := rfl
  let u := project q
  let base := beforeMove
  have hr : u.roster = some base := rfl
  have ready : WritesReady u.control :=
    ⟨servingControlPlane_ready _ _ _, servingControlPlane_policyBindingReady _ _ _⟩
  let todo : CardLifecycle.Card := ⟨1,true,0,false⟩
  let working : CardLifecycle.Card := ⟨2,true,0,false⟩
  let one := { base with detached := [todoSlot] }
  let two := { one with detached := [workingSlot] }
  let t := { u with roster := some one }
  let w := { t with roster := some two }
  have next : UnifiedStep witnessUnifiedConfig u t :=
    .stepDetached false hr (.move 0 removedSlot todo rfl (by decide) (by decide) rfl
      (by rw [CardLifecycle.step_move]; rfl)) ready
  have claim : UnifiedStep witnessUnifiedConfig t w :=
    .stepDetached true (r := one) rfl (.claim 0 todoSlot working ⟨true,2,1,true⟩ rfl
      (by decide) (by decide) rfl rfl (by rw [CardLifecycle.step_move]; rfl)
      (by rw [ServerClaim.step_claim]; rfl)) ready
  let v := { w with multiTakeover := { w.multiTakeover with
    members :=
    setSlot w.multiTakeover.members 0 { initSlot 1 .deliver with card := todo } } }
  have group : UnifiedStep witnessUnifiedConfig w v :=
    .stepMultiTakeover rfl (by intro h; cases h)
      (.advanceToTodo (m := initSlot 1 .deliver) (idx := 0) (c' := todo) rfl rfl
        (by rw [CardLifecycle.step_move]; rfl))
      (.inl (by
        intro m mem hd
        rcases MultiTakeoverProgress.mem_setSlot_iff mem with rfl | old
        · cases hd
        · exact ⟨m, old, rfl, hd⟩)) ready (.no_orders (.init (fun _ => rfl)))
  have path : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) u v :=
    .cons next (.cons claim (.cons group (.nil _)))
  obtain ⟨_, denied, snapshot, pairs⟩ := absent_peer_stays_out path (id := 4) (by decide)
  let moved := applyUnifiedToProd q none t .postTaskMove
  let solo := applyUnifiedToProd moved none w .postTaskClaim
  have moveStep : ProdStep witnessUnifiedConfig q moved := by
    have allowed : OnlyDetached false u t :=
      ⟨base,one,hr,.move 0 removedSlot todo rfl (by decide) (by decide) rfl
        (by rw [CardLifecycle.step_move]; rfl),rfl⟩
    exact .execUnified (request := none) .postTaskMove none next
      (.inr (.inr (.inr (.inr (.inr (.inr allowed))))))
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have soloStep : ProdStep witnessUnifiedConfig moved solo := by
    have allowed : OnlyDetached true t w :=
      ⟨one,two,rfl,.claim 0 todoSlot working ⟨true,2,1,true⟩ rfl (by decide) (by decide) rfl rfl
        (by rw [CardLifecycle.step_move]; rfl) (by rw [ServerClaim.step_claim]; rfl),rfl⟩
    exact .execUnified (request := none) .postTaskClaim none claim (.inr (.inl allowed))
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have wf := (prod_step_refines_unified only_unstarted_peers_detach.2.1 (core_write_refines ok).1).1
  have valid := (prod_step_refines_unified (prod_step_refines_unified wf moveStep).1 soloStep).1
  let expired := {w with multiTakeover := {w.multiTakeover with coord := ⟨1,1,false⟩}}
  have boundary : ProdStep witnessUnifiedConfig solo (clockCut solo expired 90) :=
    .tickClock 90 (.expire (.coordinator (g := ⟨1,1,false⟩)
      (by rw [ServerGroupLease.step_expire]; rfl)) (Nat.le_refl 190)
      (.stepMultiTakeover rfl (by intro h; cases h)
        (.expireCoord (by rw [ServerGroupLease.step_expire]; rfl))
        (.inl (fun m mem done => ⟨m,mem,rfl,done⟩)) ready (.same_members rfl)))
  exact ⟨q, rfl, ok, (core_write_refines ok).1, rfl, rfl, moveStep, soloStep,
    solo, rfl, .cons moveStep (.cons soloStep (.nil _)),
    valid,rfl,rfl,rfl,rfl,rfl,rfl,rfl,⟨_,boundary,rfl,rfl,rfl⟩,v, path, rfl,
    ⟨two,rfl,rfl⟩, denied, snapshot, pairs, rfl⟩


set_option maxRecDepth 10000
set_option maxHeartbeats 3000000

/-- All four authoritative observations agree with the transaction revision. -/
private def revisionAt (s : ProdState) (rev : Nat) : Prop :=
  s.taskIndex.rows[3]?.map (·.cardRev) = some rev ∧
  (readView s).taskList.bind (fun rows => rows[3]?.map (·.cardRev)) = some rev ∧
  (readView s).taskDetails[3]?.map (·.cardRev) = some rev ∧
  execRead .getTaskDocument s {taskID := 4, path := "spec.md"} =
    .getTaskDocument (.found ⟨4,"spec.md",rev,.spec (some 104)⟩)

theorem detach_commits_revision :
    ProdStep witnessUnifiedConfig holder detached ∧ ProdStep witnessUnifiedConfig detached movedSolo ∧
    ProdStep witnessUnifiedConfig movedSolo claimedSolo ∧
    revisionAt holder 1 ∧ revisionAt detached 2 ∧ revisionAt movedSolo 3 ∧ revisionAt claimedSolo 4 ∧
    execRead .getTask holder {taskID := 4} = .getTask (.found ⟨4,0,false,0,0,1,none,0⟩) ∧
    execRead .getTask movedSolo {taskID := 4} = .getTask (.found ⟨4,1,false,0,0,3,none,0⟩) := by
  obtain ⟨_, rfl, _, a, _, _, b, c, _⟩ := detached_task_claims_independently
  exact ⟨a,b,c,⟨rfl,rfl,rfl,rfl⟩,⟨rfl,rfl,rfl,rfl⟩,⟨rfl,rfl,rfl,rfl⟩,⟨rfl,rfl,rfl,rfl⟩,rfl,rfl⟩

private def soloRequest : PrepareRequest := ⟨⟨17,0,33,1,[(4,4,1)],1,55⟩, 8,72,72,1,false,true,63⟩
private def preparedSolo := write claimedSolo (.prepare soloRequest)
private def retrySolo := {soloRequest with version := 2}
private def retriedSolo := write preparedSolo (.prepare retrySolo)

private def soloRun (s : ProdState) : Option FrozenRun :=
  match execRead .getReviewRun s with
  | .getReviewRun (runs, _) => runs 17
  | _ => none

private def soloBatch (s : ProdState) : Option RuntimeBatch :=
  match execRead .getReviewBatch s with
  | .getReviewBatch (batches, _) => batches 33
  | _ => none

private theorem extendPath {s t : ProdState}
    (path : WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed (project s))
    (h : project t = project s ∨ UnifiedStep witnessUnifiedConfig (project s) (project t)) :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed (project t) := by
  rcases h with eq | st
  · rw [eq]; exact path
  · exact path.append (.cons st (.nil _))

/-- An unrelated open plan continues to cover precisely the three group
members. Retrying a run returns the frozen originals without a new commit. -/
theorem detached_prepare_retry :
    WorkflowProgress.Path (UnifiedStep witnessUnifiedConfig) groupSeed (project retriedSolo) ∧
    ProdWellFormed witnessUnifiedConfig retriedSolo ∧
    (runtimeRoster (project claimedSolo)).map (·.window.memberIDs) = some [1,2,3] ∧
    evalProdWrite witnessUnifiedConfig claimedSolo (.core (.prepare soloRequest)) = .accepted preparedSolo ∧
    soloBatch preparedSolo = some soloRequest.batch ∧
    (soloRun preparedSolo).map (·.input) = some soloRequest.input ∧
    (project preparedSolo).control.prepareCount = 1 ∧
    evalProdWrite witnessUnifiedConfig preparedSolo (.core (.prepare retrySolo)) = .accepted retriedSolo ∧
    (soloRun retriedSolo).map (·.version) = some 1 ∧ soloRun retriedSolo = soloRun preparedSolo ∧
    soloBatch retriedSolo = some soloRequest.batch ∧ project retriedSolo = project preparedSolo ∧
    retriedSolo.localJournals = preparedSolo.localJournals ∧ retriedSolo.taskIndex = preparedSolo.taskIndex ∧
    (project retriedSolo).roster = (project claimedSolo).roster ∧
    (project retriedSolo).residual = (project claimedSolo).residual ∧ revisionAt retriedSolo 4 := by
  have first : evalProdWrite witnessUnifiedConfig claimedSolo (.core (.prepare soloRequest)) =
      .accepted preparedSolo := rfl
  have retry : evalProdWrite witnessUnifiedConfig preparedSolo (.core (.prepare retrySolo)) =
      .accepted retriedSolo := rfl
  obtain ⟨rem, mv, cl, _⟩ := detach_commits_revision
  have a := prod_step_refines_unified only_unstarted_peers_detach.2.1 rem
  have b := prod_step_refines_unified a.1 mv
  have c := prod_step_refines_unified b.1 cl
  have d := prod_step_refines_unified c.1 (core_write_refines first).1
  have e := prod_step_refines_unified d.1 (core_write_refines retry).1
  have pa := extendPath only_unstarted_peers_detach.1 a.2
  have pb := extendPath pa b.2
  have pc := extendPath pb c.2
  exact ⟨extendPath (extendPath pc d.2) e.2, e.1, rfl,
    first,rfl,rfl,rfl,retry,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,⟨rfl,rfl,rfl,rfl⟩⟩

private def refusedSolo (s : ProdState) (req : PrepareRequest) :=
  ProdRefused witnessUnifiedConfig s (.core (.prepare req)) .invalidTransition s

private def cards (xs : List (Nat × Nat × Nat)) :=
  {soloRequest with input := {soloRequest.input with cards := xs}}

theorem detached_prepare_refusals :
    refusedSolo detached (cards [(4,2,0)]) ∧ refusedSolo movedSolo (cards [(4,3,0)]) ∧
    refusedSolo claimedSolo (cards [(4,1,1)]) ∧ refusedSolo claimedSolo (cards [(4,3,1)]) ∧
    refusedSolo claimedSolo (cards [(4,4,2)]) ∧ refusedSolo claimedSolo (cards [(1,4,1)]) ∧
    refusedSolo claimedSolo (cards [(4,4,1),(1,1,1)]) ∧
    refusedSolo claimedSolo {soloRequest with input := {soloRequest.input with planID := 1}} ∧
    refusedSolo preparedSolo {retrySolo with client := 9} ∧
    refusedSolo preparedSolo {retrySolo with writerHash := 73, presentedHash := 73} ∧
    refusedSolo preparedSolo {retrySolo with input := {retrySolo.input with digest := 77}} ∧
    refusedSolo preparedSolo (cards [(4,3,1)]) ∧ refusedSolo preparedSolo (cards [(4,4,2)]) :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

def detachedAudited : List Lean.Name := [``detached_task_claims_independently,
  ``detach_commits_revision, ``detached_prepare_retry, ``detached_prepare_refusals]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples

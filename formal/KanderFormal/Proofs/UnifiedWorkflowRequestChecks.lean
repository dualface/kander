import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! Two real note posts, answered in the opposite order. Each journal has
its own request revision, delivery state and three replay slots. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples
open KanderFormal UnifiedWorkflow WorkerRequestProgress

private def config := Prefix.config witnessUnifiedConfig
private def twoOnly := after pair (.note 2 1)
private def posted := after twoOnly (.note 1 1)
private def openNote : JointState :=
  { initJoint with claim := ⟨true,2,1,true⟩, req := ⟨1,1,1,false,0⟩ }

private def closedNote (ans : Nat) : JointState :=
  { openNote with
    req := ⟨ans,2,1,false,0⟩
    deliv := { openNote.deliv with srv := 6 }
    typedSlot := { openNote.typedSlot with war := { openNote.typedSlot.war with srv := 3 } }
    resultSlot := { openNote.resultSlot with war := { openNote.resultSlot.war with srv := 3 } }
    rejSlot := { openNote.rejSlot with war := { openNote.rejSlot.war with srv := 3 } }
    noteKind := .holderNote }

private def answer (s : ProdState) (id ans : Nat) :=
  applyUnifiedToProd s none (writeRequest (project s) id (closedNote ans)) .postTaskRequestAnswer

private def firstClosed := answer posted 1 3
private def bothClosed := answer firstClosed 2 4

private def listAt (s : ProdState) (id : Nat) (rows : List ServerRequest.Rq) :=
  execRead .getTaskRequests s {taskID := id} = .getTaskRequests (.found rows)

set_option maxRecDepth 12000
set_option maxHeartbeats 5000000

theorem post_both_notes :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project posted) ∧
    ProdWellFormed config posted ∧
    evalProdWrite config pair (.core (.note 2 1)) = .accepted twoOnly ∧
    evalProdWrite config twoOnly (.core (.note 1 1)) = .accepted posted ∧
    ProdStep config pair twoOnly ∧ ProdStep config twoOnly posted ∧
    listAt pair 1 [] ∧ listAt pair 2 [] ∧ listAt twoOnly 1 [] ∧ listAt twoOnly 2 [openNote.req] ∧
    listAt posted 1 [openNote.req] ∧ listAt posted 2 [openNote.req] ∧
    (project posted).control.otherRequests 2 = (project twoOnly).control.otherRequests 2 ∧
    (project twoOnly).workerReq = (project pair).workerReq := by
  have a : evalProdWrite config pair (.core (.note 2 1)) = .accepted twoOnly := rfl
  have b : evalProdWrite config twoOnly (.core (.note 1 1)) = .accepted posted := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sb,eb⟩ := core_write_refines b
  have wf := (prod_step_refines_unified (prod_step_refines_unified pair_reached.2 sa).1 sb).1
  exact ⟨pair_reached.1.append (.cons ea (.cons eb (.nil _))),wf,a,b,sa,sb,
    rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

private theorem finish (ans : Nat) (valid : ans = 3 ∨ ans = 4) :
    JointStep config.wrClP config.wrRqP config.wrWdP config.wrWrP openNote (closedNote ans) ∧
    RequestAnswer openNote (closedNote ans) := by
  have rq : step SR config.wrRqP (ServerRequest.enc openNote.req)
      ⟨"answer", [boolV true, natV 1, enumV ans, natV 0, boolV false, boolV true, natV 0]⟩ =
      some (ServerRequest.enc (closedNote ans).req) := by
    rcases valid with rfl|rfl <;> rw [ServerRequest.step_answer] <;> rfl
  have slot : holderDoneRel config.wrWrP initWar {initWar with srv := 3} := by
    unfold holderDoneRel; simp [initWar, WorkerAnswerReplay.step_holderDone]
  exact ⟨.holderAnswerTerminal ans valid (by rw [ServerClaim.step_write]; rfl) rq
    (by simp [openNote, initJoint, WorkerDelivery.step_holderFinish]) slot slot slot,
    rfl, ans, 0, config.wrRqP, rq⟩

theorem answer_both_notes :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project bothClosed) ∧
    ProdWellFormed config bothClosed ∧
    ProdStep config posted firstClosed ∧ ProdStep config firstClosed bothClosed ∧
    listAt firstClosed 1 [(closedNote 3).req] ∧ listAt firstClosed 2 [openNote.req] ∧
    listAt bothClosed 1 [(closedNote 3).req] ∧ listAt bothClosed 2 [(closedNote 4).req] ∧
    RequestDrained (project posted).workerReq (project bothClosed).workerReq ∧
    RequestDrained ((project posted).control.otherRequests 2) ((project bothClosed).control.otherRequests 2) := by
  have ready : WritesReady (project pair).control :=
    ⟨servingControlPlane_ready witnessUnifiedConfig.control 0 (fun _ => 10),
      servingControlPlane_policyBindingReady witnessUnifiedConfig.control 0 (fun _ => 10)⟩
  have ea : UnifiedStep config (project posted) (project firstClosed) :=
    .stepWorkerRequest (wr' := closedNote 3) (finish 3 (.inl rfl)).1
      (.localStep (.current ⟨Prefix.claimed, List.mem_cons_self, rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) ready
  have eb : UnifiedStep config (project firstClosed) (project bothClosed) :=
    .stepOtherRequest 2 (by change 2 ≠ 1; decide) (t := closedNote 4) (finish 4 (.inr rfl)).1
      (.localStep (.current ⟨{Prefix.claimed with taskID := 2}, List.mem_cons_of_mem _ List.mem_cons_self,
        rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) ready
  have sa : ProdStep config posted firstClosed :=
    .execUnified (request := none) .postTaskRequestAnswer none ea
      ⟨1,closedNote 3,(finish 3 (.inl rfl)).2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have sb : ProdStep config firstClosed bothClosed :=
    .execUnified (request := none) .postTaskRequestAnswer none eb
      ⟨2,closedNote 4,(finish 4 (.inr rfl)).2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
  have wf := (prod_step_refines_unified (prod_step_refines_unified post_both_notes.2.1 sa).1 sb).1
  exact ⟨post_both_notes.1.append (.cons ea (.cons eb (.nil _))), wf,sa,sb,rfl,rfl,rfl,rfl,
    ⟨.inl rfl,rfl,rfl,rfl⟩, ⟨.inr (.inl rfl),rfl,rfl,rfl⟩⟩

theorem refuse_unowned_notes :
    ProdRefused config pair (.core (.note 2 2)) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note 1 0)) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note 3 1)) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note 5 1)) .invalidTransition pair ∧
    ProdRefused config twoOnly (.core (.note 2 1)) .invalidTransition twoOnly ∧
    execRead .getTaskRequests posted {taskID := 5} = .getTaskRequests .notFound :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl⟩

def noteAudited : List Lean.Name := [``FiniteRequests.empty, ``FiniteRequests.write,
  ``lift_other_request_path, ``drain_other_requests, ``active_claim_reachable, ``request_stays_created,
  ``post_both_notes, ``answer_both_notes, ``refuse_unowned_notes]
end KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples

import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! Three real note posts across two tasks, answered independently. Each journal has
its own request revision, delivery state and three replay slots. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples
open KanderFormal UnifiedWorkflow WorkerRequestProgress

def config := Prefix.config witnessUnifiedConfig
def second : NoteInput := ⟨2,1,102,12,4,"notify",0,0,0,0⟩
def follow : NoteInput := {second with key := 103, message := "follow-up"}
private def twoOnly := after pair (.note second)
def posted := after twoOnly (.note firstInput)
def many := after posted (.note follow)
def openNote : JointState :=
  { initJoint with claim := ⟨true,2,1,true⟩, req := ⟨1,1,1,false,0⟩ }

def closedNote (ans : Nat) : JointState :=
  { openNote with
    req := ⟨ans,2,1,false,0⟩
    deliv := { openNote.deliv with srv := 6 }
    typedSlot := { openNote.typedSlot with war := { openNote.typedSlot.war with srv := 3 } }
    resultSlot := { openNote.resultSlot with war := { openNote.resultSlot.war with srv := 3 } }
    rejSlot := { openNote.rejSlot with war := { openNote.rejSlot.war with srv := 3 } }
    noteKind := .holderNote }

private def answer (s : ProdState) (n : NoteInput) (ans : Nat) :=
  applyUnifiedToProd s none (writeRequest (project s) n.address (closedNote ans)) .postTaskRequestAnswer

private def firstClosed := answer many firstInput 3
private def bothClosed := answer firstClosed second 4
private def allClosed := answer bothClosed follow 3

def view (n : NoteInput) (r : ServerRequest.Rq := openNote.req) : RequestView :=
  ⟨some n.visible,r⟩

def listAt (s : ProdState) (id : Nat) (rows : List RequestView) :=
  execRead .getTaskRequests s {taskID := id} = .getTaskRequests (.found rows)

set_option maxRecDepth 12000
set_option maxHeartbeats 5000000

theorem post_both_notes :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project posted) ∧
    ProdWellFormed config posted ∧
    evalProdWrite config pair (.core (.note second)) = .accepted twoOnly ∧
    evalProdWrite config twoOnly (.core (.note firstInput)) = .accepted posted ∧
    ProdStep config pair twoOnly ∧ ProdStep config twoOnly posted ∧
    listAt pair 1 [] ∧ listAt pair 2 [] ∧ listAt twoOnly 1 [] ∧ listAt twoOnly 2 [view second] ∧
    listAt posted 1 [view firstInput] ∧ listAt posted 2 [view second] ∧
    (project posted).control.otherRequests second.address = (project twoOnly).control.otherRequests second.address ∧
    (project twoOnly).workerReq = (project pair).workerReq := by
  have a : evalProdWrite config pair (.core (.note second)) = .accepted twoOnly := rfl
  have b : evalProdWrite config twoOnly (.core (.note firstInput)) = .accepted posted := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sb,eb⟩ := core_write_refines b
  have wf := (prod_step_refines_unified (prod_step_refines_unified pair_reached.2 sa).1 sb).1
  exact ⟨pair_reached.1.append (.cons ea (.cons eb (.nil _))),wf,a,b,sa,sb,
    rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

theorem replay_original (cfg : UnifiedConfig) (s : ProdState) (n : NoteInput) (r : NoteReceipt)
    (ready : httpReady s = true)
    (hit : noteReplay s.controlFiles.control n = some r) :
    evalNote cfg s n = (.accepted s,some (responseOf r)) := by
  simp [evalNote, evalProdWrite, replayReceipt, hit, receiptRouteReady, ready]

theorem post_stores_receipt (c : ControlPlaneState) (n : NoteInput) (t : JointState)
    (fresh : receiptFor c n.key = none) :
    noteReplay (postRequest c n t) n = some n.receipt := by
  unfold receiptFor at fresh
  simp [noteReplay, receiptFor, postRequest, List.find?_append, fresh, NoteInput.receipt, guard]

theorem receipt_survives {cfg : UnifiedConfig} {u v : UnifiedState} (step : UnifiedStep cfg u v)
    {k : Nat} {r : NoteReceipt} (old : receiptFor u.control k = some r) :
    receiptFor v.control k = some r := by
  cases step with
  | notePosted =>
    unfold receiptFor at old
    simp [receiptFor, postRequest, List.find?_append, old]
  | stepControl ch _ => cases ch <;> exact old
  | _ => exact old

/-- The directory remains injective even when requests on a task are
settled, the roster changes, or control-plane recovery runs. -/
theorem receipt_keys_unique {cfg : UnifiedConfig} {u v : UnifiedState}
    (step : UnifiedStep cfg u v)
    (unique : (u.control.notes.map (·.input.key)).Nodup) :
    (v.control.notes.map (·.input.key)).Nodup := by
  cases step with
  | notePosted n t ok _ =>
    have fresh := ok.unique
    unfold receiptFor at fresh
    simp [postRequest, NoteInput.receipt, List.nodup_append, unique]
    intro r mem key
    have miss := List.find?_eq_none.mp fresh r mem
    simp [key] at miss
  | stepControl ch _ => cases ch <;> exact unique
  | _ => exact unique

theorem post_more_notes :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project many) ∧
    ProdWellFormed config many ∧ ProdStep config posted many ∧
    evalNote config posted follow = (.accepted many, some (responseOf follow.receipt)) ∧
    evalNote config twoOnly second = (.accepted twoOnly, some (responseOf second.receipt)) ∧
    evalNote config many second = (.accepted many, some (responseOf second.receipt)) ∧
    listAt many 1 [view firstInput] ∧ listAt many 2 [view second,view follow] ∧
    evalNote config twoOnly {second with key := 104} =
      (.accepted (after twoOnly (.note {second with key := 104})),some (responseOf ({second with key := 104} : NoteInput).receipt)) := by
  have ok : evalProdWrite config posted (.core (.note follow)) = .accepted many := rfl
  obtain ⟨s,e⟩ := core_write_refines ok
  exact ⟨post_both_notes.1.append (.cons e (.nil _)),
    (prod_step_refines_unified post_both_notes.2.1 s).1,s,rfl,rfl,rfl,rfl,rfl,rfl⟩

theorem finish (ans : Nat) (valid : ans = 3 ∨ ans = 4) :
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
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project allClosed) ∧
    ProdWellFormed config allClosed ∧
    ProdStep config many firstClosed ∧ ProdStep config firstClosed bothClosed ∧
    ProdStep config bothClosed allClosed ∧
    listAt firstClosed 1 [view firstInput (closedNote 3).req] ∧
    listAt firstClosed 2 [view second,view follow] ∧
    listAt bothClosed 2 [view second (closedNote 4).req,view follow] ∧
    listAt allClosed 1 [view firstInput (closedNote 3).req] ∧
    listAt allClosed 2 [view second (closedNote 4).req,view follow (closedNote 3).req] ∧
    evalNote config allClosed second = (.accepted allClosed,some ⟨201,second.visible,openNote.req⟩) ∧
    RequestDrained ((project many).control.otherRequests firstInput.address)
      ((project allClosed).control.otherRequests firstInput.address) ∧
    RequestDrained ((project many).control.otherRequests second.address)
      ((project allClosed).control.otherRequests second.address) ∧
    RequestDrained ((project many).control.otherRequests follow.address)
      ((project allClosed).control.otherRequests follow.address) := by
  have ready : WritesReady (project pair).control :=
    ⟨servingControlPlane_ready witnessUnifiedConfig.control 0 (fun _ => 10),
      servingControlPlane_policyBindingReady witnessUnifiedConfig.control 0 (fun _ => 10)⟩
  have ea : UnifiedStep config (project many) (project firstClosed) :=
    .stepOtherRequest firstInput.address (by decide) (t := closedNote 3) (finish 3 (.inl rfl)).1
      (.localStep (.current ⟨Prefix.boundMember, List.mem_cons_self,
        rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) ready
  have sa : ProdStep config many firstClosed :=
    .execUnified (request := none) .postTaskRequestAnswer none ea
      ⟨firstInput.address,closedNote 3,(finish 3 (.inl rfl)).2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
      ⟨firstInput.address,⟨closedNote 3, (finish 3 (.inl rfl)).2,rfl⟩,rfl⟩
  have eb : UnifiedStep config (project firstClosed) (project bothClosed) :=
    .stepOtherRequest second.address (by decide) (t := closedNote 4) (finish 4 (.inr rfl)).1
      (.localStep (.current ⟨{Prefix.boundMember with taskID := 2}, List.mem_cons_of_mem _ List.mem_cons_self,
        rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) ready
  have sb : ProdStep config firstClosed bothClosed :=
    .execUnified (request := none) .postTaskRequestAnswer none eb
      ⟨second.address,closedNote 4,(finish 4 (.inr rfl)).2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
      ⟨second.address,⟨closedNote 4, (finish 4 (.inr rfl)).2,rfl⟩,rfl⟩
  have ec : UnifiedStep config (project bothClosed) (project allClosed) :=
    .stepOtherRequest follow.address (by decide) (t := closedNote 3) (finish 3 (.inl rfl)).1
      (.localStep (.current ⟨{Prefix.boundMember with taskID := 2}, List.mem_cons_of_mem _ List.mem_cons_self,
        rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) ready
  have sc : ProdStep config bothClosed allClosed :=
    .execUnified (request := none) .postTaskRequestAnswer none ec
      ⟨follow.address,closedNote 3,(finish 3 (.inl rfl)).2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
      ⟨follow.address,⟨closedNote 3, (finish 3 (.inl rfl)).2,rfl⟩,rfl⟩
  have wf := (prod_step_refines_unified (prod_step_refines_unified post_more_notes.2.1 sa).1 sb).1
  exact ⟨post_more_notes.1.append (.cons ea (.cons eb (.cons ec (.nil _)))),
    (prod_step_refines_unified wf sc).1,sa,sb,sc,rfl,rfl,rfl,rfl,rfl,rfl,
    ⟨.inl rfl,rfl,rfl,rfl⟩, ⟨.inr (.inl rfl),rfl,rfl,rfl⟩, ⟨.inl rfl,rfl,rfl,rfl⟩⟩

theorem refuse_unowned_notes :
    ProdRefused config pair (.core (.note {second with generation := 2})) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note {second with generation := 0})) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note {second with taskID := 3})) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note {second with taskID := 5})) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note {second with key := 0})) .invalidTransition pair ∧
    ProdRefused config pair (.core (.note {second with message := "  "})) .invalidTransition pair ∧
    ProdRefused config many (.core (.note {second with message := "changed"})) .idempotencyMismatch many ∧
    ProdRefused config many (.core (.note {second with scope := 19})) .idempotencyMismatch many ∧
    ProdRefused config many (.core (.note {second with sender := 7})) .idempotencyMismatch many ∧
    ProdRefused config many (.core (.note {second with taskID := 1})) .idempotencyMismatch many ∧
    ProdRefused config many (.core (.note {second with cardRevision := 3})) .idempotencyMismatch many ∧
    ProdRefused config many (.core (.note {second with generation := 2})) .idempotencyMismatch many ∧
    execRead .getTaskRequests posted {taskID := 5} = .getTaskRequests .notFound :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩

def noteAudited : List Lean.Name := [``FiniteRequests.empty, ``FiniteRequests.write,
  ``lift_other_request_path, ``drain_other_requests, ``active_claim_reachable, ``request_stays_created,
  ``replay_original, ``post_stores_receipt, ``receipt_survives, ``receipt_keys_unique, ``post_more_notes,
  ``post_both_notes, ``answer_both_notes, ``refuse_unowned_notes]
end KanderFormal.Proofs.UnifiedWorkflowRefinement.CoreExamples

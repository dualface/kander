import KanderFormal.Proofs.UnifiedWorkflowRequestHandoffChecks

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.LostReplayChecks
open KanderFormal UnifiedWorkflow WorkerRequestProgress CoreExamples RequestHandoffChecks
set_option maxRecDepth 24000
set_option maxHeartbeats 950000

/-- The reserved focus slot cannot be populated by an ordinary POST or
by a local worker. Every new notification uses the named directory. -/
theorem empty_focus {cfg u v}
    (path : WorkflowProgress.Path (UnifiedStep cfg) u v) (empty : u.workerReq.req.st = 0) :
    v.workerReq.req.st = 0 := by
  induction path with
  | nil => exact empty
  | cons edge _ ih =>
    apply ih
    cases edge with
    | stepWorkerRequest _ bound =>
      cases bound with
      | localStep _ live => exact live.resolve_left (fun h => h empty)
      | independent live => exact (live empty).elim
    | _ => exact empty

theorem credential_fence {mt c k gen} (ok : lostScope mt c k gen = true) :
    (c.otherRequests k).claim.gen = gen ∧ (c.otherRequests k).req.tgen = gen ∧
    ∃ m ∈ mt.members, m.taskID = k.1 ∧ gen < m.claim.gen := by
  simp only [lostScope, ownsReplay, Bool.and_eq_true, beq_iff_eq, List.any_eq_true,
    decide_eq_true_eq] at ok
  exact ⟨ok.1.1.1.2,ok.1.1.1.1.2,ok.2⟩

theorem flush_exact {cfg p} (wf : ProdWellFormed cfg p) (key : RequestKey) (gen : Nat) :
    flushLost p key gen = {p with controlFiles := {p.controlFiles with
      control := forgetReplays p.controlFiles.control key.1 gen}} := by
  have stable : stageSupersedeRequests p.controlFiles.retiredRequests (project p)
      (flushState (project p) key gen) = p.controlFiles.retiredRequests := by
    funext id
    apply preserve_other_task
    change incomingGeneration (project p).multiTakeover (project p).multiTakeover id = none
    unfold incomingGeneration
    cases (project p).multiTakeover.members.find? (·.taskID == id) <;> simp [guard]
  unfold flushLost applyUnifiedToProd
  dsimp only
  rw [stable]
  cases rb : p.taskIndex.rebuilding with
  | true => rfl
  | false =>
    have rows := wf.indexSynced rb
    simp only [flushState,project,markReplay,↓reduceIte,Bool.false_eq_true,ite_eq_left (show (ProdWriteEntry.loopWorkerServe == ProdWriteEntry.loopWorkerServe) = true from rfl),← rows]
    rw [← rb]; rfl

theorem flush_requests (prior : RetiredRequests) (c : ControlPlaneState) (focus : JointState)
    (pre : Option PreExistingDispatchProgress.PreExistingJointState) (task gen : Nat) :
    serverRequests prior (forgetReplays c task gen) focus pre = serverRequests prior c focus pre := by
  funext id
  unfold serverRequests
  dsimp only
  congr 1
  change c.notes.filterMap _ = c.notes.filterMap _
  congr 1
  funext n
  rw [(forget_row c task gen n.input.address).1]

theorem flush_readView {cfg p} (wf : ProdWellFormed cfg p) (key : RequestKey) (gen : Nat) :
    readView (flushLost p key gen) = readView p := by
  rw [flush_exact wf]
  simp only [readView,flush_requests]
  rfl

theorem flush_ready {cfg : UnifiedConfig} {p : ProdState} {key : RequestKey} {gen : Nat}
    (ok : lostScope (project p).multiTakeover (project p).control key gen = true) :
    evalProdWrite cfg p (.forgetLost key gen) = .accepted (flushLost p key gen) ∧
    ProdStep cfg p (flushLost p key gen) ∧
    ∀ k, ownsReplay (project p).control key.1 gen k = true →
      scopePending ((project (flushLost p key gen)).control.otherRequests k) = false := by
  exact ⟨by simp [evalProdWrite,ok],flush_step ok,
    fun k => (forget_scope (project p).control key.1 gen k).1⟩

private def mark := {accepted with deliv := ⟨1,true,2,0⟩}
private def prompted := {mark with deliv := ⟨1,true,3,1⟩}
private def queued := {prompted with typedSlot := ⟨{initWar with attempt := 1},2,.contentKey,false⟩}
private def unanswered := {queued with
  req := ⟨2,3,1,false,0⟩, typedReceipt := ⟨.contentKey,2,true⟩, noteKind := .typed}

private abbrev Edge := JointStep config.wrClP config.wrRqP config.wrWdP config.wrWrP
private theorem queue_steps :
    Edge accepted mark ∧ Edge mark prompted ∧ Edge prompted queued ∧
    Edge queued unanswered ∧ RequestAnswer queued unanswered := by
  have rq : step SR config.wrRqP (ServerRequest.enc queued.req)
      ⟨"answer",[boolV true,natV 1,enumV 2,natV 2,boolV false,boolV true,natV 0]⟩ =
      some (ServerRequest.enc unanswered.req) := by rw [ServerRequest.step_answer]; rfl
  exact ⟨.workerMarkDelivered (by decide) (by rw [WorkerDelivery.step_markDelivered]; rfl),
    .workerTypePrompt true (by decide) (by rw [WorkerDelivery.step_typePrompt]; rfl),
    .workerSubmitTyped (by decide) rfl (by rw [WorkerAnswerReplay.step_submit _ _ _ (by decide)]; rfl),
    .workerSendTypedLostReply ⟨rfl,rfl,rfl⟩ (by rw [ServerClaim.step_write];rfl) rq,
    rfl,2,2,config.wrRqP,rq⟩

private def push (p : ProdState) (key : RequestKey) (t : JointState)
    (e : ProdWriteEntry := .loopWorkerServe) :=
  applyUnifiedToProd p none (writeRequest (project p) key t) e

private theorem push_step {p : ProdState} {key : RequestKey} {s t : JointState}
    (created : s.req.st ≠ 0) (otherKey : key ≠ (project p).control.requestTask)
    (read : (project p).control.otherRequests key = s)
    (claim : ShellClaim (project p).multiTakeover s.claim key.1)
    (ready : WritesReady (project p).control)
    (edge : Edge s t) (noFive : t.req.st ≠ 5)
    (e : ProdWriteEntry)
    (kind : (e = .loopWorkerServe ∧ t.req = s.req) ∨
      (e = .postTaskRequestAnswer ∧ RequestAnswer s t ∧
        p.controlFiles.retiredRequests key.1 (.journal key.2) = none)) :
    ProdStep config p (push p key t e) := by
  let u := project p
  have h : UnifiedStep config u (writeRequest u key t) := by
    rw [writeRequest, ite_eq_right otherKey]
    refine .stepOtherRequest key otherKey ?_ ?_ ready
    · rw [read]; exact edge
    rw [read]
    exact .localStep claim (.inl created) (fun h => (noFive h).elim)
  have r : requestAt u.control u.workerReq key = s := by
    rw [requestAt,ite_eq_right otherKey]; exact read
  have due : LeaseWriteReady p (writeRequest u key t) := by
    rw [writeRequest,ite_eq_right otherKey]; exact .unchanged rfl rfl
  rcases kind with ⟨rfl,same⟩|⟨rfl,a,fresh⟩
  · refine .execUnified (request := none) .loopWorkerServe none h
      (.inl ⟨key,t,.inl (by rw [r];exact same),rfl⟩)
      ⟨(by intro x;cases x),(by intro i x;cases x)⟩ due ?_
    rintro k ⟨z,⟨_,_,_,_,ans⟩,eq⟩
    have readback := read_written_request u key k t
    dsimp only at readback
    rw [eq,read_written_request,ite_eq_left rfl] at readback
    have fixed : z.req = (requestAt u.control u.workerReq k).req := by
      rw [readback]; split
      · rename_i eqk; subst k; rw [r,same]
      rfl
    rw [fixed, ServerRequest.step_answer] at ans
    split at ans
    · have bad := congrArg ServerRequest.Rq.rev (ServerRequest.enc_inj (Option.some.inj ans))
      exact (Nat.succ_ne_self _ bad).elim
    cases ans
  · have a' : RequestAnswer (requestAt u.control u.workerReq key) t := r ▸ a
    exact .execUnified (request := none) .postTaskRequestAnswer none h
      ⟨key,t,a',rfl⟩ ⟨(by intro x;cases x),(by intro i x;cases x)⟩ due
      ⟨key,⟨t,a',rfl⟩,fresh⟩

private def follow1 := push staged follow.address mark .loopWorkerServe
private def follow2 := push follow1 follow.address prompted .loopWorkerServe
private def follow3 := push follow2 follow.address queued .loopWorkerServe
private def follow4 := push follow3 follow.address unanswered .postTaskRequestAnswer
private def second0 := push follow4 second.address accepted .postTaskRequestAnswer
private def second1 := push second0 second.address mark .loopWorkerServe
private def second2 := push second1 second.address prompted .loopWorkerServe
private def second3 := push second2 second.address queued .loopWorkerServe
private def first0 := push second3 firstInput.address accepted .postTaskRequestAnswer
private def first1 := push first0 firstInput.address mark .loopWorkerServe
private def first2 := push first1 firstInput.address prompted .loopWorkerServe
private def first3 := push first2 firstInput.address queued .loopWorkerServe
private def timed := LostHost.expire first3
private def next := LostHost.replaceHost config timed false
private def cleaned := flushLost next follow.address 1
private def journal (p : ProdState) (n : NoteInput) := p.controlFiles.control.otherRequests n.address

theorem pending_takeover :
    WorkflowProgress.Path (ProdStep config) staged first3 ∧
    ProdStep config first3 timed ∧
    evalProdWrite config timed (.core (.takeover 1 (LostHost.req false))) = .accepted next ∧
    ProdStep config timed next ∧
    (journal next follow).typedSlot.war.attempt = 1 ∧
    (journal next second).typedSlot.war.attempt = 1 ∧
    (journal next firstInput).typedSlot.war.attempt = 1 ∧
    receiptHit (journal next follow) .typed ∧
    listAt next 2 [view second ⟨5,3,1,false,0⟩,view follow ⟨5,4,1,false,0⟩,view other (closedNote 3).req] := by
  have efollow1 : ProdStep config staged follow1 :=
    push_step (p := staged) (key := follow.address) (t := mark) (s := accepted) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have efollow2 : ProdStep config follow1 follow2 :=
    push_step (p := follow1) (key := follow.address) (t := prompted) (s := mark) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have efollow3 : ProdStep config follow2 follow3 :=
    push_step (p := follow2) (key := follow.address) (t := queued) (s := prompted) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.2.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have efollow4 : ProdStep config follow3 follow4 :=
    push_step (p := follow3) (key := follow.address) (t := unanswered) (s := queued) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.2.2.1 (by decide) .postTaskRequestAnswer (.inr ⟨rfl,queue_steps.2.2.2.2,rfl⟩)
  have esecond0 : ProdStep config follow4 second0 :=
    push_step (p := follow4) (key := second.address) (t := accepted) (s := openNote) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live reserve.1 (by decide) .postTaskRequestAnswer (.inr ⟨rfl,reserve.2,rfl⟩)
  have esecond1 : ProdStep config second0 second1 :=
    push_step (p := second0) (key := second.address) (t := mark) (s := accepted) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have esecond2 : ProdStep config second1 second2 :=
    push_step (p := second1) (key := second.address) (t := prompted) (s := mark) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have esecond3 : ProdStep config second2 second3 :=
    push_step (p := second2) (key := second.address) (t := queued) (s := prompted) (by decide) (by decide) rfl
      (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.2.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have efirst0 : ProdStep config second3 first0 :=
    push_step (p := second3) (key := firstInput.address) (t := accepted) (s := openNote) (by decide) (by decide) rfl
      (.current ⟨Prefix.boundMember,List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live reserve.1 (by decide) .postTaskRequestAnswer (.inr ⟨rfl,reserve.2,rfl⟩)
  have efirst1 : ProdStep config first0 first1 :=
    push_step (p := first0) (key := firstInput.address) (t := mark) (s := accepted) (by decide) (by decide) rfl
      (.current ⟨Prefix.boundMember,List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have efirst2 : ProdStep config first1 first2 :=
    push_step (p := first1) (key := firstInput.address) (t := prompted) (s := mark) (by decide) (by decide) rfl
      (.current ⟨Prefix.boundMember,List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have efirst3 : ProdStep config first2 first3 :=
    push_step (p := first2) (key := firstInput.address) (t := queued) (s := prompted) (by decide) (by decide) rfl
      (.current ⟨Prefix.boundMember,List.mem_cons_self,rfl,rfl,rfl⟩)
      OrderProgressChecks.live queue_steps.2.2.1 (by decide) .loopWorkerServe (.inl ⟨rfl,rfl⟩)
  have clock := LostHost.deadline (c:=config) (p:=first3) rfl rfl (Nat.le_refl 130) rfl rfl OrderProgressChecks.live
  have claim : evalProdWrite config timed (.core (.takeover 1 (LostHost.req false))) = .accepted next := rfl
  exact ⟨.cons efollow1 (.cons efollow2 (.cons efollow3 (.cons efollow4 (.cons esecond0 (.cons esecond1 (.cons esecond2 (.cons esecond3 (.cons efirst0 (.cons efirst1 (.cons efirst2 (.cons efirst3 (.nil _)))))))))))),
    clock.1,claim,(core_write_refines claim).1,rfl,rfl,rfl,⟨rfl,by decide,rfl,rfl⟩,rfl⟩

private theorem follow_path {cfg p q} (wf : ProdWellFormed cfg p)
    (path : WorkflowProgress.Path (ProdStep cfg) p q) :
    ProdWellFormed cfg q ∧ WorkflowProgress.Path (UnifiedStep cfg) (project p) (project q) := by
  induction path with
  | nil => exact ⟨wf,.nil _⟩
  | cons s _ ih =>
    obtain ⟨w,h⟩ := prod_step_refines_unified wf s
    obtain ⟨w',t⟩ := ih w
    rcases h with e | u
    · exact ⟨w', by rw [← e];exact t⟩
    exact ⟨w',.cons u t⟩

theorem lost_reachable :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project next) ∧
    ProdWellFormed config next ∧
    WorkflowProgress.Path (ProdStep config) many next := by
  obtain ⟨path,wf,first⟩ := staged_reached
  obtain ⟨steps,time,_,take,_⟩ := pending_takeover
  have p := steps.append (.cons time (.cons take (.nil _)))
  obtain ⟨w,t⟩ := follow_path wf p
  exact ⟨path.append t,w,first.append p⟩

def Retained (p q : ProdState) :=
  journal q firstInput = journal p firstInput ∧
  journal q other = journal p other ∧
  (journal q follow).typedReceipt = (journal p follow).typedReceipt ∧
  ¬receiptHit (journal q follow) .typed ∧
  readView q = readView p ∧ q.taskIndex = p.taskIndex ∧ q.localJournals = p.localJournals

private theorem retained {p} (wf : ProdWellFormed config p)
    (otherClosed : journal p other = closedNote 3)
    (own : ownsReplay p.controlFiles.control 2 1 follow.address = true) :
    Retained p (flushLost p follow.address 1) := by
  have precise := flush_exact wf follow.address 1
  have reads := flush_readView wf follow.address 1
  unfold Retained
  rw [precise] at reads ⊢
  refine ⟨(forget_scope p.controlFiles.control 2 1 firstInput.address).2 ?_,?_,
    (forget_row p.controlFiles.control 2 1 follow.address).2 .typed,?_,reads,rfl,rfl⟩
  · simp [ownsReplay, firstInput, NoteInput.address]
  · change (if ownsReplay p.controlFiles.control 2 1 other.address then closeReplay (journal p other)
      else journal p other) = _
    split
    · rw [otherClosed];rfl
    rfl
  change ¬receiptHit (if ownsReplay p.controlFiles.control 2 1 follow.address then closeReplay (journal p follow)
      else journal p follow) .typed
  rw [ite_eq_left own]
  intro hit
  exact hit.2.1 hit.2.2.1

theorem nonterminal_cleanup :
    unifiedOutcomes (project next) = none ∧
    (project next).issueSys = none ∧
    evalProdWrite config next (.forgetLost follow.address 1) = .accepted cleaned ∧
    ProdStep config next cleaned ∧
    scopePending (journal cleaned follow) = false ∧
    scopePending (journal cleaned second) = false ∧
    evalNote config cleaned follow = (.accepted cleaned,some (responseOf follow.receipt)) ∧
    Retained next cleaned := by
  exact ⟨rfl,rfl,rfl,flush_step (p := next) (key := follow.address) (gen := 1) rfl,rfl,rfl,rfl,
    retained lost_reachable.2.1 rfl rfl⟩

theorem refuse_foreign_cleanup :
    ProdRefused config first3 (.forgetLost follow.address 1) .invalidTransition first3 ∧
    ProdRefused config timed (.forgetLost follow.address 1) .invalidTransition timed ∧
    ProdRefused config next (.forgetLost firstInput.address 1) .invalidTransition next ∧
    ProdRefused config next (.forgetLost (1,follow.key) 1) .invalidTransition next ∧
    ProdRefused config next (.forgetLost follow.address 2) .invalidTransition next ∧
    ProdRefused config next (.forgetLost follow.address 0) .invalidTransition next ∧
    ProdRefused config next (.forgetLost (2,999) 1) .invalidTransition next ∧
    ProdRefused config cleaned (.forgetLost follow.address 1) .invalidTransition cleaned :=
  ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩


private def closing := applyUnifiedToProd next none
  {project next with control := {(project next).control with
    startupLease := {(project next).control.startupLease with closing := true}}} .loopStartupOpenReopen

theorem closing_cleanup :
    ProdStep config next closing ∧ ¬WritesReady (project closing).control ∧
    evalProdWrite config closing (.forgetLost second.address 1) =
      .accepted (flushLost closing second.address 1) ∧
    ProdStep config closing (flushLost closing second.address 1) := by
  exact ⟨.execUnified (request := none) .loopStartupOpenReopen none
    (.stepControl (.startupLoad .beginClosing)) rfl
    ⟨(by intro h; cases h),(by intro i h; cases h)⟩ (.unchanged rfl rfl),
    (fun h => by cases h.1.2.1),rfl,flush_step (key := second.address) (gen := 1) rfl⟩

private def inputs : RecoveryInputs config.control where
  good := by constructor <;> intro i <;> exact Fin.elim0 i
  owners := by constructor <;> intro i <;> exact Fin.elim0 i
  names := by
    refine ⟨Fin.elim0,fun _ => false,?_,?_,?_,?_,?_,?_,?_⟩ <;> intro i <;> exact Fin.elim0 i
  old := fun i => Fin.elim0 i
  pending := rfl
  admitted := rfl
  valid := by intro e h; cases h
  sorted := .nil
  fresh := by intro e h; cases h
  window := .inl rfl

def Recovered (a : ProdState) :=
  ∃ q, WorkflowProgress.Path (ProdStep config) a q ∧
    q.taskIndex.rebuilding = false ∧ q.taskIndex.indexVersion = a.taskIndex.indexVersion + 1 ∧
    q.controlFiles.recoveryLeasePending = false ∧
    scopePending (journal q follow) = false ∧ scopePending (journal q second) = false ∧
    journal q firstInput = journal a firstInput ∧
    q.controlFiles.retiredRequests 2 (.journal follow.key) = some ⟨5,4,1,false,0⟩ ∧
    ProdRefused config q (.forgetLost follow.address 1) .invalidTransition q

private theorem recover {a} (good : ProdWellFormed config a)
    (lost : lostScope (project a).multiTakeover (project a).control follow.address 1 = true)
    (sameTask : ownsReplay a.controlFiles.control 2 1 second.address = true)
    (saved : a.controlFiles.retiredRequests 2 (.journal follow.key) = some ⟨5,4,1,false,0⟩) :
    Recovered a := by
  let p := invalidate a
  let f := flushLost p follow.address 1
  have hidden : ProdStep config a p := .invalidateIndex
  have wf := (prod_step_refines_unified good hidden).1
  have forget : ProdStep config p f := flush_step (key := follow.address) (gen := 1) lost
  have precise := flush_exact wf follow.address 1
  have wf' := (prod_step_refines_unified wf forget).1
  obtain ⟨q,box,path,same,_,_,done,visible,version⟩ :=
    recovery_worker_progress inputs wf' (by unfold f;rw [precise];rfl)
  have trace := WorkflowProgress.Path.cons hidden (.cons forget path)
  have retired := retired_survives trace saved
  have control : q.controlFiles.control = (withJournal (project f) box).control := by
    exact congrArg UnifiedState.control same
  have own : ownsReplay a.controlFiles.control 2 1 follow.address = true :=
    by simp only [lostScope, Bool.and_eq_true] at lost; exact lost.1.1
  have cleared : scopePending (journal q follow) = false := by
    unfold journal; rw [control]
    exact (forget_scope a.controlFiles.control 2 1 follow.address).1 own
  refine ⟨q,trace,visible,version,done,cleared,?_,?_,retired,?_⟩
  · unfold journal; rw [control]
    exact (forget_scope a.controlFiles.control 2 1 second.address).1 sameTask
  · unfold journal; rw [control]
    exact (forget_scope a.controlFiles.control 2 1 firstInput.address).2 (by simp [ownsReplay,firstInput,NoteInput.address])
  have no : lostScope (project q).multiTakeover (project q).control follow.address 1 = false := by
    change scopePending (q.controlFiles.control.otherRequests follow.address) = false at cleared
    simp [lostScope,project,cleared]
  simp [ProdRefused,evalProdWrite,no]

theorem recover_after_cleanup : Recovered next := recover lost_reachable.2.1 rfl rfl rfl
/-- No subsequent cleanup, service recovery or control-plane action can
turn the lost response into a fresh server write. -/
theorem refuse_late_replay {q v}
    (later : WorkflowProgress.Path (ProdStep config) next q)
    (answer : AnswerAt (project q) v follow.address) :
    let req := ProdWriteRequest.routeDispatch .postTaskRequestAnswer none v
    evalProdWrite config q req = if httpReady q then .rejected .invalidTransition q
      else if boardWaiting q then .waiting req q else .rejected .notReady q := by
  intro req
  unfold req
  have saved : next.controlFiles.retiredRequests 2 (.journal follow.key) = some ⟨5,4,1,false,0⟩ := rfl
  cases ready : httpReady q with
  | true => exact (retired_refuses_answer (cfg := config) (retired_survives later saved) answer ready).2
  | false => simp [evalProdWrite,boardDispatchReady,ready]


def audited : List Lean.Name := [
  ``closeReplay_step, ``forget_row, ``forget_scope, ``forget_finite, ``flush_not_answer, ``flush_step,
  ``empty_focus, ``credential_fence, ``flush_exact, ``flush_requests, ``flush_readView, ``flush_ready, ``staged_reached,
  ``pending_takeover, ``lost_reachable, ``nonterminal_cleanup, ``refuse_foreign_cleanup,
  ``closing_cleanup, ``refuse_late_replay, ``recover_after_cleanup]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.LostReplayChecks

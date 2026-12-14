import KanderFormal.Proofs.UnifiedWorkflowRequestChecks
import KanderFormal.Proofs.UnifiedWorkflowTakeoverChecks
import KanderFormal.Proofs.UnifiedWorkflowRefinement

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.RequestHandoffChecks
open KanderFormal UnifiedWorkflow MultiTakeoverModel WorkerRequestProgress CoreExamples
set_option maxRecDepth 20000
set_option maxHeartbeats 5000000

theorem retired_survives {cfg p q key id r}
    (path : WorkflowProgress.Path (ProdStep cfg) p q)
    (saved : p.controlFiles.retiredRequests id key = some r) :
    q.controlFiles.retiredRequests id key = some r := by
  induction path with
  | nil => exact saved
  | cons edge _ ih =>
    apply ih
    cases edge with
    | execUnified => simp [applyUnifiedToProd,stageSupersedeRequests,saved]
    | recovery _ action => cases action <;> exact saved
    | _ => exact saved

theorem retired_refuses_answer {cfg : UnifiedConfig} {p : ProdState} {v : UnifiedState}
    {key : RequestKey} {r : ServerRequest.Rq}
    (stored : p.controlFiles.retiredRequests key.1 (.journal key.2) = some r)
    (a : AnswerAt (project p) v key) (ready : httpReady p = true) :
    ¬AnswerGate p .postTaskRequestAnswer v ∧
    ProdRefused cfg p (.routeDispatch .postTaskRequestAnswer none v) .invalidTransition p := by
  have no : ¬AnswerGate p .postTaskRequestAnswer v := by
    rintro ⟨k,h,absent⟩
    have eq := answer_key_unique h a
    subst k
    rw [stored] at absent
    cases absent
  have allow : entryAllows .postTaskRequestAnswer (project p) v := ⟨key,a⟩
  exact ⟨no,by simp [ProdRefused,evalProdWrite,no,allow,ready]⟩

def other : NoteInput := {second with key := 104, message := "handled"}
private def created := after many (.note other)
def accepted : JointState :=
  {openNote with
    req := ⟨2,2,1,false,0⟩, deliv := ⟨1,false,1,0⟩
    lastDeliveredRev := 2, noteKind := .reserved}

theorem reserve :
    JointStep config.wrClP config.wrRqP config.wrWdP config.wrWrP openNote accepted ∧
    RequestAnswer openNote accepted := by
  have rq : step SR config.wrRqP (ServerRequest.enc openNote.req)
      ⟨"answer",[boolV true,natV 1,enumV 2,natV 1,boolV false,boolV true,natV 0]⟩ =
      some (ServerRequest.enc accepted.req) := by rw [ServerRequest.step_answer]; rfl
  exact ⟨.workerReserve (wg1 := {wgZero with candidate := 1})
    (by rw [WorkerGuards.candidateFilter_spec config.wrWrP wgZero 0 (by decide)]; rfl) rfl
    (by rw [ServerClaim.step_write]; rfl) rq (by rw [WorkerDelivery.step_reserve]; rfl),
    rfl,2,1,config.wrRqP,rq⟩

private def reply (s : ProdState) (n : NoteInput) (t : JointState) :=
  applyUnifiedToProd s none (writeRequest (project s) n.address t) .postTaskRequestAnswer
private def reserved := reply created follow accepted
def staged := reply reserved other (closedNote 3)
private def gone := LostHost.expire staged
private def taken := LostHost.replaceHost config gone false
private def rows := [view second ⟨5,2,1,false,0⟩,view follow ⟨5,3,1,false,0⟩,view other (closedNote 3).req]

theorem staged_reached :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project staged) ∧
    ProdWellFormed config staged ∧ WorkflowProgress.Path (ProdStep config) many staged := by
  have ok : evalProdWrite config many (.core (.note other)) = .accepted created := rfl
  obtain ⟨s,e⟩ := core_write_refines ok
  have ea : UnifiedStep config (project created) (project reserved) :=
    .stepOtherRequest follow.address (by decide) (t := accepted) reserve.1
      (.localStep (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,
        rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) OrderProgressChecks.live
  have sa : ProdStep config created reserved :=
    .execUnified (request := none) .postTaskRequestAnswer none ea
      ⟨follow.address,accepted,reserve.2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
      ⟨follow.address,⟨accepted,reserve.2,rfl⟩,rfl⟩
  have eb : UnifiedStep config (project reserved) (project staged) :=
    .stepOtherRequest other.address (by decide) (t := closedNote 3) (finish 3 (.inl rfl)).1
      (.localStep (.current ⟨OrderProgressChecks.second,List.mem_cons_of_mem _ List.mem_cons_self,
        rfl,rfl,rfl⟩) (.inl (by change 1 ≠ 0; decide))) OrderProgressChecks.live
  have sb : ProdStep config reserved staged :=
    .execUnified (request := none) .postTaskRequestAnswer none eb
      ⟨other.address,closedNote 3,(finish 3 (.inl rfl)).2,rfl⟩
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (.unchanged rfl rfl)
      ⟨other.address,⟨closedNote 3,(finish 3 (.inl rfl)).2,rfl⟩,rfl⟩
  have wf := (prod_step_refines_unified (prod_step_refines_unified post_more_notes.2.1 s).1 sa).1
  exact ⟨post_more_notes.1.append (.cons e (.cons ea (.cons eb (.nil _)))),
    (prod_step_refines_unified wf sb).1,.cons s (.cons sa (.cons sb (.nil _)))⟩

theorem mixed_takeover :
    WorkflowProgress.Path (UnifiedStep config) groupSeed (project taken) ∧ ProdWellFormed config taken ∧
    WorkflowProgress.Path (ProdStep config) many gone ∧
    listAt gone 2 [view second,view follow accepted.req,view other (closedNote 3).req] ∧
    evalProdWrite config gone (.core (.takeover 1 (LostHost.req false))) = .accepted taken ∧
    ProdStep config gone taken ∧ listAt taken 1 [view firstInput] ∧ listAt taken 2 rows := by
  have clock := LostHost.deadline (c:=config) (p:=staged) rfl rfl (Nat.le_refl 130) rfl rfl OrderProgressChecks.live
  have claim : evalProdWrite config gone (.core (.takeover 1 (LostHost.req false))) = .accepted taken := rfl
  obtain ⟨sc,ec⟩ := core_write_refines claim
  obtain ⟨path,wf,steps⟩ := staged_reached
  exact ⟨path.append (.cons clock.2 (.cons ec (.nil _))),
    (prod_step_refines_unified (prod_step_refines_unified wf clock.1).1 sc).1,
    steps.append (.cons clock.1 (.nil _)),rfl,claim,sc,rfl,rfl⟩

private def fresh := {second with generation := 2, key := 105}
private def more := after taken (.note fresh)

theorem handoff_replay :
    evalNote config taken second = (.accepted taken,some (responseOf second.receipt)) ∧
    evalNote config taken follow = (.accepted taken,some (responseOf follow.receipt)) ∧
    ProdRefused config taken (.core (.note {second with message := "changed"})) .idempotencyMismatch taken ∧
    ProdRefused config taken (.core (.note {second with key := 105})) .invalidTransition taken ∧
    ProdRefused config taken (.routeDispatch .postTaskRequestAnswer none
      (writeRequest (project taken) second.address (closedNote 3))) .invalidTransition taken ∧
    evalProdWrite config taken (.core (.note fresh)) = .accepted more ∧
    listAt more 2 (rows ++ [view fresh ⟨1,1,2,false,0⟩]) := by
  have late : AnswerAt (project taken) (writeRequest (project taken) second.address (closedNote 3))
      second.address := ⟨closedNote 3,(finish 3 (.inl rfl)).2,rfl⟩
  exact ⟨rfl,rfl,rfl,rfl,(retired_refuses_answer (r := ⟨5,2,1,false,0⟩) rfl late rfl).2,rfl,rfl⟩

theorem worker_cannot_supersede {u id s t} (h : RequestBinding u id s t)
    (active : s.req.st = 1 ∨ s.req.st = 2) : t.req.st ≠ 5 := by
  intro changed
  have old : s.req.st = 5 := by
    cases h with
    | localStep _ _ fence | independent _ _ fence => exact fence changed
  omega

theorem local_cleanup_quiet (p : ProdState) (v : UnifiedState) :
    let q := applyUnifiedToProd p none v .loopWorkerServe
    q.localJournals.eventLogCursor = p.localJournals.eventLogCursor ∧
    q.localJournals.eventAt = p.localJournals.eventAt ∧
    q.localJournals.eventEpoch = p.localJournals.eventEpoch ∧
    q.taskIndex.indexVersion = p.taskIndex.indexVersion := by
  intro q
  simp [q,applyUnifiedToProd,retryPrepare,recoveryCut]
  split <;> first | rfl | split <;> rfl

private def lone := fromUnified (publishProject config (Prefix.plain witnessUnifiedConfig true)) 100 (fun _ => 130)
private def waiting := after lone (.note firstInput)
private def expired := {Prefix.claimed with claim := ⟨true,2,1,false⟩}
private def successor := {expired with claim := ⟨true,2,2,true⟩}
private def lapse := clockCut waiting (lapseMember waiting 0 Prefix.claimed) 30
private def nextState := {project lapse with multiTakeover :=
  { (project lapse).multiTakeover with members := [successor]}}
private def unbound := applyUnifiedToProd lapse none nextState .postTaskTakeover

theorem unbound_takeover :
    WorkflowProgress.Path (UnifiedStep config) (Prefix.seed witnessUnifiedConfig true) (project unbound) ∧
    ProdWellFormed config unbound ∧
    evalProdWrite config lone (.core (.note firstInput)) = .accepted waiting ∧
    ProdStep config waiting lapse ∧ listAt lapse 1 [⟨none,⟨1,1,1,true,2⟩⟩,view firstInput] ∧
    ProdStep config lapse unbound ∧ listAt unbound 1 [⟨none,⟨5,2,1,true,2⟩⟩,view firstInput ⟨5,2,1,false,0⟩] := by
  have path := (Prefix.plain_path witnessUnifiedConfig true).append
    (.cons (publish_project_step config _ rfl rfl rfl (by decide)) (.nil _))
  have wf : ProdWellFormed config lone :=
    fromUnified_wf (unified_safety_invariants path (Prefix.seed_inv _ _)).1 _ _
  have ok : evalProdWrite config lone (.core (.note firstInput)) = .accepted waiting := rfl
  obtain ⟨s,e⟩ := core_write_refines ok
  have slot : waiting.controlFiles.multiTakeover.members[0]? = some Prefix.claimed := rfl
  have expires : step ServerClaim.M (project waiting).multiTakeover.bounds.claimParams
      (ServerClaim.enc Prefix.claimed.claim) ⟨"expire", []⟩ =
      some (ServerClaim.enc expired.claim) := by rw [ServerClaim.step_expire]; rfl
  have x : UnifiedStep config (project waiting) (lapseMember waiting 0 Prefix.claimed) := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.expireMember (idx := 0) (m := Prefix.claimed) (cl' := expired.claim) rfl expires)
      (.inl ?_) OrderProgressChecks.live (.expire slot)
    intro n mem hd
    change n ∈ [expired] at mem
    obtain rfl := List.mem_singleton.mp mem; cases hd
  have clock : ProdStep config waiting lapse :=
    .tickClock 30 (.expire (.member slot expires) (Nat.le_refl 130) x rfl)
  have take : UnifiedStep config (project lapse) nextState := by
    refine .stepMultiTakeover rfl (by intro h; cases h)
      (.takeoverMember (idx := 0) (m := expired) (cl' := successor.claim) 1 0 0 false rfl
        (by rw [ServerClaim.step_takeover];rfl)) (.inl ?_) OrderProgressChecks.live
        (.no_orders (.init (fun _ => rfl)))
    intro m hm done; change m ∈ [successor] at hm
    obtain rfl := List.mem_singleton.mp hm; cases done
  have commit : ProdStep config lapse unbound :=
    .execUnified (request := none) .postTaskTakeover none take
      (.inl (memberSlotsRel_setSlot (u := project lapse) (idx := 0) (m := expired) (m' := successor)
        rfl ⟨rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl,rfl⟩))
      ⟨(by intro h; cases h), (by intro i h; cases h)⟩ (by decide)
  have w := (prod_step_refines_unified (prod_step_refines_unified wf s).1 clock).1
  exact ⟨path.append (.cons e (.cons x (.cons take (.nil _)))),
    (prod_step_refines_unified w commit).1,ok,clock,rfl,commit,rfl⟩

private def solo := fromUnified (publishProject witnessUnifiedConfig OrderProgressChecks.cut) 100 (fun _ => 130)
private def notified := after solo (.note second)
private def replacement := LostHost.replaceHost witnessUnifiedConfig (LostHost.expire notified) true
private def confirm := CoreWrite.execute ⟨1,2,2,2,.confirm 2 true false⟩
private def confirmed :=
  match executeCore witnessUnifiedConfig (project replacement) confirm with
  | none => replacement
  | some m => applyUnifiedToProd replacement none m.next m.entry

open OrderProgressChecks in
theorem superseded_then_publish :
    let cfg := witnessUnifiedConfig
    let u := project confirmed
    WorkflowProgress.Path (UnifiedStep cfg) witnessInitialUnified u ∧
    WorkflowProgress.Path (ProdStep cfg) solo confirmed ∧
    listAt confirmed 2 [view CoreExamples.second ⟨5,2,1,false,0⟩] ∧
    ∃ v sys, WorkflowProgress.Path (UnifiedStep cfg) u v ∧
      unifiedOutcomes v = some MultiTakeoverProgress.goals4 ∧
      v.issueSys = some sys ∧ IssueProviderModel.satisfies .publishedOnly sys ∧
      AllOrdersDrained u v ∧ AllRequestsDrained u v := by
  intro cfg u
  have a : evalProdWrite cfg solo (.core (.note CoreExamples.second)) = .accepted notified := rfl
  have b := LostHost.deadline (c := cfg) (p := notified) rfl rfl (Nat.le_refl 130) rfl rfl live
  have c : evalProdWrite cfg (LostHost.expire notified) (.core (.takeover 1 (LostHost.req true))) =
      .accepted replacement := rfl
  have d : evalProdWrite cfg replacement (.core confirm) = .accepted confirmed := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sc,ec⟩ := core_write_refines c
  obtain ⟨sd,ed⟩ := core_write_refines d
  have reached : WorkflowProgress.Path (UnifiedStep cfg) witnessInitialUnified u :=
    (bound.append (.cons (publish_project_step cfg cut rfl rfl rfl (by decide)) (.nil _))).append (.cons ea (.cons b.2 (.cons ec (.cons ed (.nil _)))))
  have inv := (unified_safety_invariants reached witnessInitialUnified_inv).1
  have pref : UnifiedProgressPrefix cfg u [.deliver,.cancel,.deliver] :=
    ⟨⟨_,fun _ => rfl,reached⟩, rfl, orders_aligned_follow reached ((NoBindings.init (fun _ => rfl)).aligned)⟩
  have pre : UnifiedProgressPreconditions cfg u [.deliver,.cancel,.deliver] none .publishedOnly := by
    refine {LostHost.after_pre with otherTCB := ?_}
    intro key _ _
    constructor
    change (if key = CoreExamples.second.address then openNote else initJoint).req.rev + 1 ≤ 16
    split <;> decide
  obtain ⟨v, sys, path, _, orders, _, drained, done, _, issue, sat, -⟩ :=
    unified_workflow_progress (u := u) (grant := none) (goal := .publishedOnly)
      inv (FiniteOrders.follow reached (.empty (fun _ => rfl))) (.nil _)
      pref live pre.wrTCB pre.otherTCB (fun _ => ⟨phase, ⟨pre⟩⟩)
      (fun _ eq => by cases eq)
  exact ⟨reached,.cons sa (.cons b.1 (.cons sc (.cons sd (.nil _)))),rfl,
    v,sys,path,done,issue,sat,orders,drained⟩

def audited : List Lean.Name := [
  ``request_converges_without_handoff, ``drain_steps, ``supersedeRequest_spec,
  ``retire_old_active, ``preserve_current_or_closed, ``preserve_other_task, ``answer_key_unique,
  ``retired_survives, ``retired_refuses_answer, ``worker_cannot_supersede, ``local_cleanup_quiet,
  ``mixed_takeover, ``handoff_replay, ``unbound_takeover, ``superseded_then_publish]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.RequestHandoffChecks

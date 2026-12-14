import KanderFormal.Proofs.UnifiedWorkflowOrderTakeover
import KanderFormal.Proofs.UnifiedWorkflowProdModel

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## Concrete Operational Request Evaluator (`evalProdWrite`) & Non-Tautological `ProdRefused` -/

inductive ProdWriteError where
  | staleMemberClaim | staleTargetIntegration | indexRebuilding
  | notReady | admissionBlocked | routeDisallowed | invalidTransition | idempotencyMismatch
  deriving DecidableEq, Repr

/-! ## Executable write protocols

The inputs describe requests, never a proposed successor. The production
interpreter computes the new state. Each success carries erased evidence
for the exact transition and the route that owns it. No classical decision
procedure is used by this interpreter. -/

open MultiTakeoverModel DynamicRosterProgress

inductive CoreWrite where
  | editSpec (request : SpecEdit)
  | note (input : NoteInput)
  | register (e : Event)
  | create (slug title kind submitter description free request : Bool)
  | confirm (canonical nonzero revision actor reviewed questions : Bool)
  | execute (request : ExecutionRequest)
  | takeover (index : Nat) (request : TakeoverInput)
  | prepare (request : PrepareRequest)
  | deliver (a : Attestation)
  | policy (e : Event)
  | serverGC (e : Event)
  | serverGCRoster (e : Event)
  | importIssues (e : Event)
  | heartbeat (input : HostRegistry.HeartbeatInput)
  | removeMember (planID : Nat) (coordinator : Coordinator.Gp) (generation tokenGen index : Nat)
      (req : RemoveMemberRequest)

structure CoreMutation (cfg : UnifiedConfig) (u : UnifiedState) where
  entry : ProdWriteEntry
  next : UnifiedState
  transition : UnifiedStep cfg u next
  allowed : entryAllows entry u next
  notRenew : entry ≠ .postTaskRenew
  notAnswer : entry ≠ .postTaskRequestAnswer ∧ entry ≠ .loopWorkerServe

private instance (c : ControlPlaneState) : Decidable (BusinessReady c) := by
  unfold BusinessReady
  infer_instance

private instance (c : ControlPlaneState) : Decidable (PolicyBindingReady c) := by
  unfold PolicyBindingReady
  infer_instance

private instance (e : Event) : Decidable (RegistrationEvent e) := by
  unfold RegistrationEvent
  infer_instance

def checkDelivery (cfg : UnifiedConfig) (u : UnifiedState) (ready : WritesReady u.control)
    (a : Attestation) : Option (CoreMutation cfg u) :=
  let mt := u.multiTakeover
  match hi : u.issueSys with
  | some _ => none
  | none =>
    match hm : mt.members[a.index]? with
    | none => none
    | some m =>
      if h : m.taskID = a.taskID ∧
          step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
            ⟨"write", [natV a.generation, natV a.tokenGen, boolV false]⟩ = some (ServerClaim.enc m.claim) ∧
          step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
            ⟨"standing", [natV a.generation]⟩ = some (ServerClaim.enc m.claim) ∧
          step ServerDelivery.M mt.bounds.deliveryParams (ServerDelivery.enc m.delivery)
            (a.publish m) = some (ServerDelivery.enc (a.result m)) then
        let valid : a.Valid mt m := ⟨hm, h.1, h.2.1, h.2.2.1, h.2.2.2⟩
        some ⟨.postTaskDeliveries, _, .attestDelivery a m hi valid ready,
          ⟨a, m, valid, rfl⟩, by decide, by decide⟩
      else none

/-- Materialize an as-yet unattached plan from the active review. The
coordinator snapshot and request are checked by the coordinator CAS. -/
private def attachPlan (u : UnifiedState) (id : Nat) (z : Coordinator.Gp) :
    Option { r : PlanRoster // ActivePlan u r } := by
  cases hr : u.roster with
  | some => exact none
  | none =>
    cases hc : u.residual.core with
    | singleBatch => exact none
    | jointReview j =>
      cases j with
      | schedule p _ _ w _ _ _ | rework p _ _ _ _ _ _ w _ _ _ _ =>
        exact some ⟨⟨id, w, p, z, []⟩, .inr ⟨hr, rfl⟩, by rw [hc]; exact ⟨rfl, rfl⟩⟩
      | _ => exact none

private instance (p : Option PreExistingDispatchProgress.PreExistingJointState) :
    Decidable (DispatchClear p) := by
  cases p with
  | none => exact isTrue trivial
  | some x => cases x <;> unfold DispatchClear <;> infer_instance

private def detach (cfg : UnifiedConfig) (u : UnifiedState) (ready : WritesReady u.control)
    (r : PlanRoster) (current : ActivePlan u r) (params : Params)
    (index : Nat) (req : RemoveMemberRequest) : Option (CoreMutation cfg u) :=
  let mt := u.multiTakeover
  let lease := mt.coord
  let gp := mt.bounds.coordParams
  let z := checkpointOf mt (some r)
  let z' : Coordinator.Gp := ⟨z.exists_, z.rev + 1, z.epoch, false, req.blockedAfter⟩
  match hm : mt.members[index]? with
  | none => none
  | some m =>
    let c := m.card
    let c' := { c with dec := if CardLifecycle.records c 2 true then c.dec + 1 else c.dec }
    if hr : u.reviewGateCleared = false ∧ req.removedID = m.taskID ∧
        m.taskID ∈ activeIDs mt (some r) ∧ m.taskID ∉ r.window.memberIDs ∧
        m.claim.gen = 0 ∧ m.card.col < 2 ∧
        (activeIDs mt (some r)).any (· != m.taskID) = true then
      if hp : m.cardRev < revisionLimit ∧ r.window.peers.any (·.id == m.taskID) = true then
        if h : step ServerGroupLease.M gp (ServerGroupLease.enc lease)
            ⟨"require", [boolV true, natV lease.gen, natV lease.gen]⟩ = some (ServerGroupLease.enc lease) ∧
          step ServerGroupLease.M gp (ServerGroupLease.enc lease)
            ⟨"writeAfter", [boolV true, natV lease.gen, natV lease.gen, boolV true]⟩ =
            some (ServerGroupLease.enc lease) ∧
          (run Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0)
            (initial Machines.CoordinatorEvidence.coordinatorEvidenceMachine (fun _ => 0))
            ⟨"unclaimed", [boolV req.hasServiceClaimRecord]⟩).2 = true ∧
          step Coordinator.M params (Coordinator.enc z)
            ⟨"removeMember", [natV req.expectedGroupRev, natV req.expectedGroupEpoch,
              boolV req.removedFromGroup, boolV req.knownMember, boolV (decide (c.col < 2)),
              boolV req.inGroup, boolV req.remainingNonEmpty, boolV req.noDependents,
              natV req.blockedAfter]⟩ = some (Coordinator.enc z') ∧
          step CardLifecycle.M MultiBounds.cardParams (CardLifecycle.enc c)
            ⟨"update", [enumV 2, boolV true]⟩ = some (CardLifecycle.enc c') then
          let member := List.mem_of_getElem? hm
          let free := And.intro hr.2.2.2.2.1 hr.2.2.2.2.2.1
          let move := RosterStep.remove (mt := mt) (r := r) (pub := u.reviewPub)
            params req m c' z' member hr.2.1 hr.2.2.1
            (by simpa using hp.2) hr.2.2.2.1 free hp.1
            (.remove z z' c c' r.window h.1 h.2.1 h.2.2.1 h.2.2.2.1 h.2.2.2.2)
          if idle : DispatchClear u.preDispatch then
            some ⟨.postGroupRemoveMember, _, .stepDetach index current hr.1 move hm rfl free idle ready,
              ⟨_, _, m, c', current, hr.1, move, member, free.1, free.2, rfl, index, hm, rfl⟩, by decide, by decide⟩
          else none
        else none
      else none
    else none

/-- Projecting an active task into a new worker journal does not assume
reachability. Claim, expiry and takeover construct every bounded generation. -/
theorem active_claim_reachable (p : Params) (g : Nat) (live : Bool)
    (positive : 0 < g) (bounded : g ≤ p "maxGen") :
    Reachable ServerClaim.M p (ServerClaim.enc ⟨true,2,g,live⟩) := by
  induction g generalizing live with
  | zero => omega
  | succ n ih =>
    have active : Reachable ServerClaim.M p (ServerClaim.enc ⟨true,2,n+1,true⟩) := by
      by_cases h : n = 0
      · subst n
        have initialStateReach : Reachable ServerClaim.M p (ServerClaim.enc ⟨false,0,0,false⟩) := .init
        exact .step ⟨"claim", [boolV true]⟩ initialStateReach (by rw [ServerClaim.step_claim]; simp [bounded])
      · exact .step ⟨"takeover", [natV n, boolV true, boolV false, natV 0, natV 0]⟩
          (ih false (by omega) (by omega)) (by
            rw [ServerClaim.step_takeover]
            simp [ServerClaim.Valid, bounded, show n ≤ p "maxGen" by omega])
    cases live
    · exact .step ⟨"expire", []⟩ active (by rw [ServerClaim.step_expire]; rfl)
    · exact active

private def postNote (cfg : UnifiedConfig) (u : UnifiedState) (ready : WritesReady u.control)
    (n : NoteInput) : Option (CoreMutation cfg u) :=
  let s := u.control.otherRequests n.address
  let rows := u.multiTakeover.members ++ (u.roster.map (·.detached)).getD []
  match found : rows.find? (·.taskID == n.taskID) with
  | none => none
  | some m =>
    let c := m.claim
    let r := n.receipt.original
    if current : (m.card.col = 2 ∨ m.card.col = 3) ∧ c.gen = n.generation ∧
        c.held = true ∧ c.st = 2 ∧ 0 < c.gen ∧ c.gen ≤ cfg.wrClP "maxGen" then
      if checked : s.req.st = 0 ∧
          step ServerClaim.M cfg.wrClP (ServerClaim.enc c) ⟨"standing", [natV c.gen]⟩ =
            some (ServerClaim.enc c) ∧
          step ServerRequest.M cfg.wrRqP (ServerRequest.enc s.req)
            ⟨"create", [boolV c.held, boolV true, natV c.gen, boolV false, natV 0]⟩ =
            some (ServerRequest.enc r) then
        let t := {s with claim := c, req := r, noteKind := WorkerRequestProgress.ReqNoteKind.none}
        have reach : Reachable ServerClaim.M cfg.wrClP (ServerClaim.enc c) := by
          obtain ⟨_,_,held,active,pos,bound⟩ := current
          have eq : c = ⟨true,2,c.gen,c.live⟩ := by rw [← held, ← active]
          exact eq.symm ▸ active_claim_reachable cfg.wrClP c.gen c.live pos bound
        have edge : WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP s t :=
          .createNote reach checked.2.1 checked.2.2
        have key : m.taskID = n.taskID := by have h := List.find?_some found; exact eq_of_beq h
        match unique : receiptFor u.control n.key with
        | some _ => none
        | none =>
          if ok : n.valid = true ∧ n.address ≠ u.control.requestTask then
            let proof : CheckedNote cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP
                u.multiTakeover u.roster u.control n t :=
              ⟨ok.1,unique,ok.2,checked.1,⟨m,List.mem_of_find?_eq_some found,key,current.1,rfl,current.2.1⟩,rfl,edge⟩
            some ⟨.postTaskRequests, _, .notePosted n t proof ready, ⟨_,_,_,_,n,t,proof,rfl⟩, by decide, by decide⟩
          else none
      else none
    else none

/-- Board normalization is recomputed from the current card. Only the
received bytes participate in the HTTP request digest. -/
def sameSpecRequest (q stored : SpecEdit) : Bool :=
  decide ({q with generation := stored.generation, body := stored.body} = stored)

def specReplay (s : MultiState) (q : SpecEdit) : Option MemberSlot := do
  let (stored, result) ← specAt s q.scopedKey
  guard (q.key ≠ 0 ∧ q.digest = q.received ∧ sameSpecRequest q stored = true)
  return result

/-- domainWithBodyLimit checks ready before project lookup. The lock
holder checks closing and the outcome of import failure settlement
after queuing. A durable publication intent is not a lock state. -/
def routeReady (p : ProdState) : Bool :=
  let server := p.controlFiles.control.startupLease
  -- ServerLoadStep preserves serving during shutdown. Close clears
  -- the HTTP ready flag as it sets closing.
  server.serving && !server.closing && p.controlFiles.projectOpen

def boardLockReady (p : ProdState) : Bool :=
  !p.controlFiles.control.startupLease.closing && !p.controlFiles.importBroken

/-- The online importer owns the mutex through publication AND lease
settlement. markImportBroken models failure settlement and unlock.
An already queued request observes shutdown only when the mutex is free. -/
def boardHeld (p : ProdState) : Bool :=
  p.controlFiles.control.importLeasePause && !p.controlFiles.importBroken

/-- Only an admitted request can join the queue. A continuation has
already passed the HTTP gate and observes boardHeld directly. -/
def boardWaiting (p : ProdState) : Bool := routeReady p && boardHeld p

def httpReady (p : ProdState) : Bool := routeReady p && !boardWaiting p && boardLockReady p

@[simp] def boardDispatchReady (p : ProdState) : ProdWriteEntry → Bool
  | .putTaskDocument | .postTaskRequests | .postTaskRequestAnswer => httpReady p
  | _ => true

def receiptRouteReady (p : ProdState) : CoreWrite → Bool
  | .note _ | .editSpec _ => httpReady p
  | _ => true

def replayReceipt (p : ProdState) : CoreWrite → Option (NoteReceipt ⊕ MemberSlot)
  | .note n => (noteReplay p.controlFiles.control n).map Sum.inl
  | .editSpec q => (specReplay p.controlFiles.multiTakeover q).map Sum.inr
  | _ => none

def coreFailure (p : ProdState) : CoreWrite → ProdWriteError
  | .note n => if (receiptFor p.controlFiles.control n.key).isSome then .idempotencyMismatch else .invalidTransition
  | .editSpec q =>
    if q.key != 0 && q.digest == q.received && !freeReceipt p.controlFiles.multiTakeover q.scopedKey then
      .idempotencyMismatch
    else .invalidTransition
  | _ => .invalidTransition

/-- Resolve the row by task ID before checking the submitted revision,
holder credentials, document digest, dispatch authorization and contract. -/
def editReviewSpec (cfg : UnifiedConfig) (u : UnifiedState) (ready : WritesReady u.control)
    (q : SpecEdit) : Option (CoreMutation cfg u) :=
  let mt := u.multiTakeover
  let i := mt.members.findIdx (·.taskID == q.taskID)
  match slot : mt.members[i]? with
  | none => none
  | some m =>
    match clear : u.issueSys with
    | some _ => none
    | none =>
      if ok : m.card.col = 3 ∧ (q.authorized mt.bounds m ∧ freeReceipt mt q.scopedKey = true) ∧
          (mt.review = .reviewed → u.reviewGateCleared = true) then
        let next := {mt with
          members := setSlot mt.members i (q.apply m)
          specReceipts := (q,q.apply m) :: mt.specReceipts}
        have orders : OrdersStable u.control u.startOrder mt next := by
          intro aligned id active
          obtain ⟨⟨a, mem, key, own⟩, recd⟩ := aligned id active
          have ne : a ≠ m := fun e => by
            have col := own.working
            rw [e,ok.1] at col
            cases col
          exact ⟨⟨a, keep_other slot mem ne _, key, own⟩, recd⟩
        have history : FinishRecorded u.residual mt next := by
          apply FinishRecorded.inl
          intro a member done
          rcases MultiTakeoverProgress.mem_setSlot_iff member with rfl | old
          · change m.card.col = 4 at done
            rw [ok.1] at done
            cases done
          exact ⟨a,old,rfl,done⟩
        some ⟨.putTaskDocument, _,
          .stepMultiTakeover (mt' := next) clear (fun h => ok.2.2 h) (.editSpec q slot ok.1 ok.2.1) history ready orders,
          .inr (.inr ⟨i,m,q,slot,ok.1,ok.2.1,rfl⟩), by decide, by decide⟩
      else none

def executeCore (cfg : UnifiedConfig) (u : UnifiedState) (req : CoreWrite) :
    Option (CoreMutation cfg u) :=
  if ready : BusinessReady u.control then
    let cp := cfg.control
    let c := u.control
    match req with
    | .editSpec q =>
      if idle : PolicyBindingReady c then editReviewSpec cfg u ⟨ready, idle⟩ q else none
    | .takeover i q =>
      if allow : PolicyBindingReady c ∧ u.issueSys = none then
        match takeoverTxn cfg u i q with
        | none => none
        | some ⟨x, kind⟩ =>
          have evidence : StopVerified cfg x := by intro h; rw [kind] at h; cases h
          some ⟨.postTaskTakeover, _, .orderTxn q.taskID x allow.2 ⟨ready,allow.1⟩ evidence,
            .inr ⟨q.changes,cfg,q.taskID,x,evidence,kind,rfl⟩, by decide, by decide⟩
      else none
    | .note n =>
      if idle : PolicyBindingReady c then postNote cfg u ⟨ready, idle⟩ n else none
    | .register e =>
      if reg : RegistrationEvent e ∧ lookup "writePhase" c.policy = some (enumV 0) ∧
          lookup "broken" c.policy = some (boolV false) then
        match h : step ProjectBinding.M cp.binding c.binding e with
        | none => none
        | some s => some ⟨.postProjects, _,
            .stepControl (.binding ready reg.2.1 reg.2.2 h), ⟨_, e, s, reg.1, h, rfl⟩, by decide, by decide⟩
      else none
    | .create a b d f g i r =>
      match h : step CardManagement.M cp.cardMgmt c.cardMgmt
          ⟨"createCard", [a,b,d,f,g,i,r].map boolV⟩ with
      | none => none
      | some _ => some ⟨.postTasks, _, .stepControl (.cardMgmt ready h), rfl, by decide, by decide⟩
    | .confirm a b d f g i =>
      match h : step CardManagement.M cp.cardMgmt c.cardMgmt
          ⟨"confirmRequest", [a,b,d,f,g,i].map boolV⟩ with
      | none => none
      | some s => some ⟨.postTaskConfirm, _, .stepControl (.cardMgmt ready h),
          ⟨_, _, s, h, rfl⟩, by decide, by decide⟩
    | .execute r =>
      if idle : PolicyBindingReady c then
        match hi : u.issueSys with
        | some _ => none
        | none =>
          match h : executeTask cp.ledgerParams cfg.startOrderParams cfg.startOrderAuth
              u.multiTakeover (taskOrder c u.startOrder r.taskID) c r with
          | none => none
          | some x => some ⟨ledgerOwner r.action.event, _,
              .executeTaskWrite r x h hi ⟨ready, idle⟩,
              ledgerAllows cfg r x h, ledgerNotRenew r.action.event, by unfold ledgerOwner; split <;> decide⟩
      else none
    | .prepare q =>
      if idle : PolicyBindingReady c then
        match h : prepareFor u q with
        | none => none
        | some run => some ⟨.postReviewsRuntimePrepare, _,
            .prepareRun q run h ⟨ready, idle⟩, ⟨q, run, h, rfl⟩, by decide, by decide⟩
      else none
    | .deliver a =>
      if idle : PolicyBindingReady c then checkDelivery cfg u ⟨ready, idle⟩ a else none
    | .policy e =>
      match h : step ProjectPolicy.M cp.policy c.policy e with
      | none => none
      | some _ => some ⟨.putProjectPolicy, _, .stepControl (.policy ready h), rfl, by decide, by decide⟩
    | .serverGC e =>
      match h : step Machines.ServerGCReceipt.serverGCReceiptMachine cp.serverGC c.serverGC e with
      | none => none
      | some _ => some ⟨.postServerGC, _, .stepControl (.serverGC ready h), rfl, by decide, by decide⟩
    | .serverGCRoster e =>
      match h : step Machines.ServerGCRoster.serverGCRosterMachine cp.serverGCRoster c.serverGCRoster e with
      | none => none
      | some _ => some ⟨.postServerGC, _, .stepControl (.serverGCRoster ready h), rfl, by decide, by decide⟩
    | .importIssues e =>
      match h : step IssueImport.M cp.issueImport c.issueImport e with
      | none => none
      | some _ => some ⟨.postIssuesImport, _, .stepControl (.issueImport ready h), rfl, by decide, by decide⟩
    | .heartbeat input =>
      match h : HostRegistry.registryStep cp.hostMaxR c.hostReg input with
      | (_, false) => none
      | (_, true) => some ⟨.postHostHeartbeat, _, .stepControl (.hostHeartbeat input ready h), rfl, by decide, by decide⟩
    | .removeMember id z generation tokenGen index request =>
      let lease := u.multiTakeover.coord
      if generation == lease.gen && tokenGen == lease.gen &&
          Coordinator.enc z == Coordinator.enc (checkpointOf u.multiTakeover u.roster) then
        match attachPlan u id z with
        | none => none
        | some r =>
          if idle : PolicyBindingReady c then
            detach cfg u ⟨ready, idle⟩ r.val r.property cp.checkpointParams index request
          else none
      else none
  else none

inductive ProdWriteRequest where
  | core (request : CoreWrite)
  | forgetLost (key : RequestKey) (gen : Nat)
  | memberRenew (idx : Nat) (presGen presTokGen : Nat)
  | targetConfirm (reqGen reqCoordGen reqRev : Nat)
  | indexedListQuery
  | issueAdmit (gs : List WorkflowProgress.Goal) (ev : IssueProviderJoint.GroupWorkEvidence)
  | routeDispatch (entry : ProdWriteEntry) (renewTask : Option Nat) (uNext : UnifiedState)

inductive ProdWriteOutcome where
  | accepted (next : ProdState)
  | rejected (err : ProdWriteError) (next : ProdState)
  | waiting (request : ProdWriteRequest) (unchanged : ProdState)

/-- Request evaluator (`PMQA-001(d)`): the concrete operational constructors
(`core`, `forgetLost`, `memberRenew`, `targetConfirm`, `indexedListQuery`, `issueAdmit`) execute the
production Lean kernels/evaluators directly, while the generic specification-level
`routeDispatch` constructor decides `UnifiedStep ∧ entryAllows ∧ RenewBinding` via
`Classical.propDecidable`. Every accepted branch refines to `ProdStep`, and every
rejected branch returns `.rejected err p` preserving `p` and `readView p`. -/
noncomputable def evalProdWrite (cfg : UnifiedConfig) (p : ProdState) :
    ProdWriteRequest → ProdWriteOutcome
  | .core request =>
    if !receiptRouteReady p request then
      if boardWaiting p then .waiting (.core request) p else .rejected .notReady p
    else
    if (replayReceipt p request).isSome then .accepted p else
    match executeCore cfg (project p) request with
    | none => .rejected (coreFailure p request) p
    | some m => if LeaseWriteReady p m.next then .accepted (applyUnifiedToProd p none m.next m.entry)
      else .rejected .invalidTransition p
  | .memberRenew idx presGen presTokGen =>
    let mt := p.controlFiles.multiTakeover
    letI : Decidable (¬ WritesReady (project p).control) := Classical.propDecidable _
    if ¬ WritesReady (project p).control then .rejected .admissionBlocked p
    else if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else if mt.review == .reviewed && !p.boardFiles.reviewGateCleared then .rejected .invalidTransition p
    else
      match mt.members[idx]? with
      | none => .rejected .staleMemberClaim p
      | some m =>
        match step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
          ⟨"renew", [natV presGen, natV presTokGen]⟩ with
        | none => .rejected .staleMemberClaim p
        | some _ =>
          let m' : MultiTakeoverModel.MemberSlot := { m with claim := { m.claim with live := true } }
          let mt' : MultiTakeoverModel.MultiState :=
            { mt with members := MultiTakeoverModel.setSlot mt.members idx m' }
          .accepted (applyUnifiedToProd p (some m.taskID) { project p with multiTakeover := mt' })
  | .targetConfirm reqGen reqCoordGen reqRev =>
    let mt := p.controlFiles.multiTakeover
    let remoteOk : Bool :=
      MultiTakeoverModel.remoteRosterClean mt.remote mt.members &&
      mt.remote.lastRoster.all (fun x => mt.reservedMembers x.1 == some x.2) &&
      (mt.target.ct || mt.remote.landedExecGen == some mt.target.gen)
    letI : Decidable (¬ WritesReady (project p).control) := Classical.propDecidable _
    if ¬ WritesReady (project p).control then .rejected .admissionBlocked p
    else if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else if mt.review == .reviewed && !p.boardFiles.reviewGateCleared then .rejected .invalidTransition p
    else if !remoteOk then .rejected .staleTargetIntegration p
    else
      match step ServerGroupLease.M mt.bounds.coordParams (ServerGroupLease.enc mt.coord)
              ⟨"standing", [natV reqCoordGen]⟩,
            step ServerIntegration.M mt.bounds.targetParams (ServerIntegration.enc mt.target)
              ⟨"guard", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                natV reqCoordGen, boolV true, boolV true, boolV true, boolV true]⟩,
            step ServerIntegration.M mt.bounds.targetParams (ServerIntegration.enc mt.target)
              ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                natV reqCoordGen, boolV true, boolV true, natV reqRev,
                boolV true, boolV true, boolV true, boolV true]⟩ with
      | some _, some _, some _ =>
        let it' : ServerIntegration.It :=
          { mt.target with st := 3, ph := 3, live := false, rev := mt.target.rev + 1, ob := true }
        let cmap := MultiTakeoverModel.confirmMemberMap mt.reservedMembers mt.members
        let mt' : MultiTakeoverModel.MultiState :=
          { mt with
            target := it'
            committedExecs := fun k => if k == it'.gen then some ⟨it', cmap⟩ else mt.committedExecs k
            members := MultiTakeoverModel.attachReceipts it'.gen cmap mt.members }
        .accepted (applyUnifiedToProd p none { project p with multiTakeover := mt' } .postIntegrationAction)
      | _, _, _ => .rejected .staleTargetIntegration p
  | .indexedListQuery =>
    if p.taskIndex.rebuilding then .rejected .indexRebuilding p else .accepted p
  | .issueAdmit gs ev =>
    letI : Decidable (¬ WritesReady (project p).control) := Classical.propDecidable _
    if ¬ WritesReady (project p).control then .rejected .admissionBlocked p
    else if p.boardFiles.issueSys.isSome then .rejected .admissionBlocked p
    else
      match admitFromUnified gs (project p) ev with
      | none => .rejected .admissionBlocked p
      | some sys0 => .accepted (applyUnifiedToProd p none { project p with issueSys := some sys0 } .postIssuesResultsSave)
  | .forgetLost key gen =>
    if lostScope (project p).multiTakeover (project p).control key gen then
      .accepted (flushLost p key gen)
    else .rejected .invalidTransition p
  | .routeDispatch entry renewTask uNext =>
    letI := Classical.propDecidable
    if !boardDispatchReady p entry then
      if boardWaiting p then .waiting (.routeDispatch entry renewTask uNext) p else .rejected .notReady p
    else
    if UnifiedStep cfg (project p) uNext ∧ entryAllows entry (project p) uNext ∧
        RenewBinding entry renewTask (project p) uNext ∧ LeaseWriteReady p uNext ∧ AnswerGate p entry uNext then
      .accepted (applyUnifiedToProd p renewTask uNext entry)
    else if UnifiedStep cfg (project p) uNext ∧ ¬ entryAllows entry (project p) uNext then
      .rejected .routeDisallowed p
    else
      .rejected .invalidTransition p

/-- A completed document transaction freezes the resulting task with
its HTTP status. A later retry never rebuilds it from the current card. -/
structure SpecResponse where
  status : Nat
  task : MemberSlot

noncomputable def evalSpec (cfg : UnifiedConfig) (p : ProdState) (q : SpecEdit) :
    ProdWriteOutcome × Option SpecResponse :=
  let result := evalProdWrite cfg p (.core (.editSpec q))
  match result with
  | .accepted s => (result, (specReplay s.controlFiles.multiTakeover q).map (SpecResponse.mk 200))
  | .rejected .. | .waiting .. => (result, none)

structure NoteResponse where
  status : Nat
  note : NoteView
  request : ServerRequest.Rq

def responseOf (r : NoteReceipt) : NoteResponse := ⟨r.status, r.input.visible, r.original⟩

/-- HTTP response and state are read from the same committed operation.
An exact retry returns the frozen response rather than today's journal. -/
noncomputable def evalNote (cfg : UnifiedConfig) (p : ProdState) (n : NoteInput) :
    ProdWriteOutcome × Option NoteResponse :=
  let result := evalProdWrite cfg p (.core (.note n))
  match result with
  | .accepted s => (result, (noteReplay s.controlFiles.control n).map responseOf)
  | .rejected .. | .waiting .. => (result, none)

def StutteringRead (p : ProdState) : ProdWriteRequest → Prop
  | .indexedListQuery => True
  | .core r => (replayReceipt p r).isSome = true
  | _ => False

def ProdRefused (cfg : UnifiedConfig) (p : ProdState) (req : ProdWriteRequest)
    (err : ProdWriteError) (q : ProdState) : Prop :=
  evalProdWrite cfg p req = .rejected err q

end KanderFormal.Proofs.UnifiedWorkflowRefinement

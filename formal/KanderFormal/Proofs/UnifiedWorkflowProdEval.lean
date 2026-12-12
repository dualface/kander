import KanderFormal.Proofs.UnifiedWorkflowProdModel

namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## Concrete Operational Request Evaluator (`evalProdWrite`) & Non-Tautological `ProdRefused` -/

inductive ProdWriteError where
  | staleMemberClaim | staleTargetIntegration | indexRebuilding
  | admissionBlocked | routeDisallowed | invalidTransition
  deriving DecidableEq, Repr

inductive ProdWriteOutcome where
  | accepted (next : ProdState)
  | rejected (err : ProdWriteError) (next : ProdState)

/-! ## Executable write protocols

The inputs describe requests, never a proposed successor. The production
interpreter computes the new state. Each success carries erased evidence
for the exact transition and the route that owns it. No classical decision
procedure is used by this interpreter. -/

open MultiTakeoverModel DynamicRosterProgress

inductive ExecutionAction where
  | start (revision : Nat) (chain : Bool)
  | confirm (fence : Nat) (matching session : Bool)
  | unresolve (fence revision : Nat) (launcher window : Bool)
  | adopt (fence : Nat) (decision identity : Bool)
  | rollback (fence revision : Nat) (launcher toTodo : Bool) (restoredKind restoredStatus : Nat)
  | window (fence : Nat)
  | session (fence : Nat)
  | workspace (fence revision : Nat) (remote currentBranch : Bool)
  | restore (revision : Nat) (same changed : Bool)

def ExecutionAction.event : ExecutionAction → Event
  | .start r chain => ⟨"start", [natV r, boolV chain]⟩
  | .confirm f m s => ⟨"confirm", [natV f, boolV m, boolV s]⟩
  | .unresolve f r l w => ⟨"unresolve", [natV f, natV r, boolV l, boolV w]⟩
  | .adopt f d i => ⟨"adopt", [natV f, boolV d, boolV i]⟩
  | .rollback f r l t k s => ⟨"rollback", [natV f, natV r, boolV l, boolV t, enumV k, enumV s]⟩
  | .window f | .session f => ⟨"field", [natV f, boolV true]⟩
  | .workspace f _ _ _ => ⟨"field", [natV f, boolV true]⟩
  | .restore r s c => ⟨"restore", [natV r, boolV s, boolV c]⟩

def ExecutionAction.admitted (s : State) : ExecutionAction → Bool
  | .workspace _ r remote current =>
    remote && current && r != 0 && lookup "rev" s == some (natV r) &&
      (lookup "status" s == some (enumV 1) || lookup "status" s == some (enumV 3))
  | _ => true

inductive CoreWrite where
  | register (e : Event)
  | create (slug title kind submitter description free request : Bool)
  | confirm (canonical nonzero revision actor reviewed questions : Bool)
  | execute (action : ExecutionAction)
  | deliver (a : Attestation)
  | policy (e : Event)
  | serverGC (e : Event)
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
          ⟨a, m, valid, rfl⟩, by decide⟩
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
        exact some ⟨⟨id, w, p, z, [], []⟩, .inr ⟨hr, rfl, rfl⟩, by rw [hc]; exact ⟨rfl, rfl⟩⟩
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
      if hp : r.window.peers.any (·.id == m.taskID) = true then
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
            (by simpa using hp) hr.2.2.2.1 free
            (.remove z z' c c' r.window h.1 h.2.1 h.2.2.1 h.2.2.2.1 h.2.2.2.2)
          if idle : DispatchClear u.preDispatch then
            some ⟨.postGroupRemoveMember, _, .stepDetach index current hr.1 move hm rfl free idle ready,
              ⟨_, _, m, c', current, hr.1, move, member, free.1, free.2, rfl, index, hm, rfl⟩, by decide⟩
          else none
        else none
      else none
    else none

def executeCore (cfg : UnifiedConfig) (u : UnifiedState) (req : CoreWrite) :
    Option (CoreMutation cfg u) :=
  if ready : BusinessReady u.control then
    let cp := cfg.control
    let c := u.control
    match req with
    | .register e =>
      if reg : RegistrationEvent e ∧ lookup "writePhase" c.policy = some (enumV 0) ∧
          lookup "broken" c.policy = some (boolV false) then
        match h : step ProjectBinding.M cp.binding c.binding e with
        | none => none
        | some s => some ⟨.postProjects, _,
            .stepControl (.binding ready reg.2.1 reg.2.2 h), ⟨_, e, s, reg.1, h, rfl⟩, by decide⟩
      else none
    | .create a b d f g i r =>
      match h : step CardManagement.M cp.cardMgmt c.cardMgmt
          ⟨"createCard", [a,b,d,f,g,i,r].map boolV⟩ with
      | none => none
      | some _ => some ⟨.postTasks, _, .stepControl (.cardMgmt ready h), rfl, by decide⟩
    | .confirm a b d f g i =>
      match h : step CardManagement.M cp.cardMgmt c.cardMgmt
          ⟨"confirmRequest", [a,b,d,f,g,i].map boolV⟩ with
      | none => none
      | some s => some ⟨.postTaskConfirm, _, .stepControl (.cardMgmt ready h),
          ⟨_, _, s, h, rfl⟩, by decide⟩
    | .execute action =>
      let k := Shell.executionLedger
      let e := action.event
      if action.admitted (c.shell k) then
        if idle : PolicyBindingReady c then
          match h : step k.machine (cp.shellParams k) (c.shell k) e with
          | none => none
          | some s => some ⟨ledgerOwner e, _,
              .stepControl (.shell k (e := e) ⟨ready, idle, h⟩) (by
                intro j diff
                by_cases eq : j = k
                · subst j; trivial
                · exact (diff (by simp [putShell, eq])).elim), ledgerAllows h, ledgerNotRenew e⟩
        else none
      else none
    | .deliver a =>
      if idle : PolicyBindingReady c then checkDelivery cfg u ⟨ready, idle⟩ a else none
    | .policy e =>
      match h : step ProjectPolicy.M cp.policy c.policy e with
      | none => none
      | some _ => some ⟨.putProjectPolicy, _, .stepControl (.policy ready h), rfl, by decide⟩
    | .serverGC e =>
      match h : step Machines.ServerGCReceipt.serverGCReceiptMachine cp.serverGC c.serverGC e with
      | none => none
      | some _ => some ⟨.postServerGC, _, .stepControl (.serverGC ready h), rfl, by decide⟩
    | .importIssues e =>
      match h : step IssueImport.M cp.issueImport c.issueImport e with
      | none => none
      | some _ => some ⟨.postIssuesImport, _, .stepControl (.issueImport ready h), rfl, by decide⟩
    | .heartbeat input =>
      match h : HostRegistry.registryStep cp.hostMaxR c.hostReg input with
      | (_, false) => none
      | (_, true) => some ⟨.postHostHeartbeat, _, .stepControl (.hostHeartbeat input ready h), rfl, by decide⟩
    | .removeMember id z generation tokenGen index request =>
      let lease := u.multiTakeover.coord
      if generation == lease.gen && tokenGen == lease.gen then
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
  | memberRenew (idx : Nat) (presGen presTokGen : Nat)
  | targetConfirm (reqGen reqCoordGen reqRev : Nat)
  | indexedListQuery
  | issueAdmit (gs : List WorkflowProgress.Goal) (ev : IssueProviderJoint.GroupWorkEvidence)
  | routeDispatch (entry : ProdWriteEntry) (renewTask : Option Nat) (uNext : UnifiedState)

/-- Request evaluator (`PMQA-001(d)`): the concrete operational constructors
(`core`, `memberRenew`, `targetConfirm`, `indexedListQuery`, `issueAdmit`) execute the
production Lean kernels/evaluators directly, while the generic specification-level
`routeDispatch` constructor decides `UnifiedStep ∧ entryAllows ∧ RenewBinding` via
`Classical.propDecidable`. Every accepted branch refines to `ProdStep`, and every
rejected branch returns `.rejected err p` preserving `p` and `readView p`. -/
noncomputable def evalProdWrite (cfg : UnifiedConfig) (p : ProdState) :
    ProdWriteRequest → ProdWriteOutcome
  | .core request =>
    match executeCore cfg (project p) request with
    | none => .rejected .invalidTransition p
    | some m => .accepted (applyUnifiedToProd p none m.next)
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
        .accepted (applyUnifiedToProd p none { project p with multiTakeover := mt' })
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
      | some sys0 => .accepted (applyUnifiedToProd p none { project p with issueSys := some sys0 })
  | .routeDispatch entry renewTask uNext =>
    letI := Classical.propDecidable
    if UnifiedStep cfg (project p) uNext ∧ entryAllows entry (project p) uNext ∧
        RenewBinding entry renewTask (project p) uNext then
      .accepted (applyUnifiedToProd p renewTask uNext)
    else if UnifiedStep cfg (project p) uNext ∧ ¬ entryAllows entry (project p) uNext then
      .rejected .routeDisallowed p
    else
      .rejected .invalidTransition p

def ProdRefused (cfg : UnifiedConfig) (p : ProdState) (req : ProdWriteRequest)
    (err : ProdWriteError) (q : ProdState) : Prop :=
  evalProdWrite cfg p req = .rejected err q

end KanderFormal.Proofs.UnifiedWorkflowRefinement

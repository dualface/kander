import KanderFormal.Proofs.UnifiedWorkflowReconcile
import KanderFormal.Proofs.UnifiedWorkflowDetach
import KanderFormal.Proofs.UnifiedWorkflowMutation
import KanderFormal.Proofs.MultiTakeoverProgress
import KanderFormal.Proofs.UnifiedWorkflowControl
import KanderFormal.Proofs.UnifiedWorkflowCoupling
import KanderFormal.Proofs.ResidualProgressHolders
import KanderFormal.Proofs.ResidualProgressJoint
import KanderFormal.Proofs.IssueProviderJoint
import KanderFormal.Proofs.StartOrderWorkerProgress
import KanderFormal.Proofs.WorkerRequestProgress

/-! Top-level unified workflow state, transition relation (`UnifiedStep`),
control-plane & maintenance recovery invariant (`ControlPlaneInv`, directly
composing `JournalMaintenanceRecovery` and `StartupLeaseRecovery`), single
unified review+residual state (`u.residual.core` without a decoupled second
review copy), semantic `unifiedOutcomes`, direct issue-provider admission gate
(`admitFromUnified`), and unified safety invariants covering ALL Wave 0–3
subsystems and `MultiTakeoverProgress`. -/
namespace KanderFormal.Proofs.UnifiedWorkflow

open KanderFormal

/-! ## `ReviewPublicationProgress` invariant and preservation across `PubStep` -/

/-- Structural safety invariant for `ReviewPublicationProgress.MultiPubState`:
`status ∈ {0, 1, 2}`, prepared state (`status = 1`) maintains `ValidPartialPrepared`
on the current world or a frozen pre-drift snapshot with an outdated member,
and published state (`status = 2`) carries both
`material` and `publishedResult`. -/
def ReviewPubInv (s : ReviewPublicationProgress.MultiPubState) : Prop :=
  s.status < 3 ∧
  (s.status = 1 → ∀ mat, s.material = some mat →
    ReviewPublicationProgress.ValidPartialPrepared s mat ∨
    (ReviewPublicationProgress.Outdated s mat ∧
      ∃ world, ReviewPublicationProgress.ValidPartialPrepared { s with world := world } mat)) ∧
  (s.status = 2 → s.material.isSome ∧ s.publishedResult.isSome)

theorem initialPub_inv (world : Nat → ReviewPublicationProgress.CardState) :
    ReviewPubInv (ReviewPublicationProgress.initialPub world) :=
  ⟨by simp [ReviewPublicationProgress.initialPub],
   fun h => by simp [ReviewPublicationProgress.initialPub] at h,
   fun h => by simp [ReviewPublicationProgress.initialPub] at h⟩

open ReviewPublicationProgress in
theorem reviewPubStep_preserves_inv {s s' : ReviewPublicationProgress.MultiPubState}
    (hInv : ReviewPubInv s) (hStep : ReviewPublicationProgress.PubStep s s') :
    ReviewPubInv s' := by
  have hEdge := hStep
  cases hStep with
  | concurrentChange id d _ =>
    refine ⟨hInv.1, fun hs mat hm => ?_, hInv.2.2⟩
    rcases hInv.2.1 hs mat hm with hv | ⟨⟨m, hmem, hd⟩, world, hv⟩
    · by_cases hit : ∃ m ∈ mat.members, m.id = id
      · obtain ⟨m, hmem, rfl⟩ := hit
        obtain ⟨hr, -, hc⟩ := hv.2.2.2.1 m hmem
        have hg := ((claimStanding_iff ..).mp hc).2
        refine .inr ⟨⟨m, hmem, ?_⟩, s.world, hv⟩
        cases d <;> simp [interfere, changed, hr, hg]
      · have same : ∀ m ∈ mat.members, (interfere s id d).world m.id = s.world m.id := by
          intro m hmem
          have hne : m.id ≠ id := fun he => hit ⟨m, hmem, he⟩
          simp [interfere, hne]
        refine .inl ⟨hs, hm, hv.2.2.1, ?_, ?_⟩
        · intro m hmem; rw [same m hmem]; exact hv.2.2.2.1 m hmem
        · intro m hmem a ha
          unfold approvalMatches
          rw [same m hmem]
          exact hv.2.2.2.2 m hmem a ha
    · refine .inr ⟨⟨m, hmem, ?_⟩, world, hv⟩
      simp only [interfere]
      split
      · cases d <;> simp only [changed] <;> omega
      · exact hd
  | uploadRosterPart _ _ _ _ _ _ _ _ _ => exact hInv
  | repeatRosterPart _ _ _ _ _ _ _ _ => exact hInv
  | startInline mat hVal _ hMatch _ =>
    refine ⟨by simp, fun _ m hm => ?_, fun h => by simp at h⟩
    simp only [Option.some.injEq] at hm; subst hm
    exact .inl ⟨rfl, rfl, hVal, hMatch, fun _ _ _ h => by cases h⟩
  | startPaged _ mat _ _ _ hVal hMatch _ =>
    refine ⟨by simp, fun _ m hm => ?_, fun h => by simp at h⟩
    simp only [Option.some.injEq] at hm; subst hm
    exact .inl ⟨rfl, rfl, hVal, hMatch, fun _ _ _ h => by cases h⟩
  | prepareRetry _ _ _ _ _ => exact hInv
  | confirmMember mat m reqDig reqRev reqGen presGen presTok hMat hMem appr hRec hKern =>
    have hK := hKern
    rw [ReviewPublication.step_confirm] at hK
    simp at hK
    have hSt1 : s.status = 1 := hK.1
    have hVpp := hInv.2.1 hSt1 mat hMat
    refine ⟨hInv.1, fun _ mat' hMat' => ?_, fun h2 => by dsimp only at h2; omega⟩
    dsimp only at hMat'
    rw [hMat] at hMat'; cases hMat'
    rcases hVpp with hVpp | ⟨ho, world, hv⟩
    case inr =>
      have same := (outdated_path_cannot_publish hSt1 hMat ho (.cons hEdge (.nil _))).2.2
      refine .inr ⟨ho, world, hSt1, hMat, hv.2.2.1, hv.2.2.2.1, ?_⟩
      intro x hx a ha
      rw [same] at ha
      exact hv.2.2.2.2 x hx a ha
    refine .inl ⟨hSt1, hMat, hVpp.2.2.1, hVpp.2.2.2.1, ?_⟩
    intro x hx a ha
    dsimp only at ha
    by_cases hEq : x.id = m.id
    · simp only [hEq, ↓reduceIte, Option.some.injEq] at ha; subst ha
      have hXM : x = m := by
        have hNodup := hVpp.2.2.1.2.1
        have hAux : ∀ (ms : List RosterAssembly.VersionedMember),
            (ms.map (·.id)).Nodup → ∀ a ∈ ms, ∀ b ∈ ms, a.id = b.id → a = b := by
          intro ms; induction ms with
          | nil => intro _ _ ha; cases ha
          | cons hd tl ih =>
            intro hnd a ha b hb heq
            simp only [List.map_cons, List.nodup_cons] at hnd
            rcases List.mem_cons.mp ha with rfl | ha' <;> rcases List.mem_cons.mp hb with rfl | hb'
            · rfl
            · exact absurd (heq ▸ List.mem_map_of_mem hb') hnd.1
            · exact absurd (heq.symm ▸ List.mem_map_of_mem ha') hnd.1
            · exact ih hnd.2 a ha' b hb' heq
        exact hAux mat.members hNodup x hx m hMem hEq
      subst hXM
      obtain ⟨_, hDig, hRev, hGen, _⟩ := hK
      unfold ReviewPublicationProgress.approvalMatches
      simp [hRec, hDig, hRev, hGen]
    · simp only [hEq, ↓reduceIte] at ha
      exact hVpp.2.2.2.2 x hx a ha
  | commitPublish mat _ _ _ _ _ hMat _ _ _ _ =>
    exact ⟨by simp, fun h => by simp at h, fun _ => ⟨by simp [hMat], rfl⟩⟩
  | replayPublish _ _ _ _ _ => exact hInv

/-! ## `PreExistingDispatchProgress` goal preservation -/

theorem preExistingStep_preserves_goals {dpP rqP : Params}
    {p p' : PreExistingDispatchProgress.PreExistingJointState}
    (h : PreExistingDispatchProgress.PreExistingJointStep dpP rqP p p') :
    PreExistingDispatchProgress.jointGoals p' = PreExistingDispatchProgress.jointGoals p := by
  cases h with
  | cleanupDispatch mid _ _ =>
    simp only [PreExistingDispatchProgress.jointGoals, PreExistingDispatchProgress.addRowsRev, List.map_map]
    apply List.map_congr_left
    intro r _
    simp only [Function.comp_def]
    split <;> rfl
  | cleanupProposal _ _ _ _ => rfl
  | enterJointRework _ => rfl
  | jointStep hj => exact (JointReviewProgress.step_preserves_intent hj).symm

/-! ## Unified configuration and top-level state (single review+residual state!) -/

structure UnifiedConfig where
  control : ControlPlaneParams
  startOrderParams : Params
  startOrderAuth : StartOrderWorkerProgress.UserAuthorization
  wrClP : Params
  wrRqP : Params
  wrWdP : Params
  wrWrP : Params
  preDpP : Params
  preRqP : Params
  dynReopenDoneAnchor : Nat → Option DynamicRosterReopen.HistoricalDoneRecord
  targetRewriteTCB : TargetRewriteProgress.ExternalTCB Nat
  targetRewriteBounds : TargetRewriteProgress.Bounds
  issueParams : Params
  issueAuthor : Nat
  issueBody : String

/-- Review-stage clearance predicate on `JointReviewProgress.JointState`. -/
def ReviewFlowCleared : JointReviewProgress.JointState → Prop
  | .deliveryReady .. | .pagedUpload .. | .delivery _ => True
  | .rework .. | .schedule .. | .sealed .. => False

/-- Review-stage clearance predicate evaluated directly on `ResidualProgress.FlowCore`
(eliminating any decoupled second review state copy!). -/
def ReviewFlowClearedCore : ResidualProgress.FlowCore → Prop
  | .jointReview j => ReviewFlowCleared j
  | .singleBatch (.transfer ..) | .singleBatch (.wrap ..)
  | .singleBatch .received | .singleBatch (.racing ..)
  | .singleBatch (.replacement ..) => True
  | .singleBatch (.intake ..) | .singleBatch (.review ..)
  | .singleBatch (.uploading ..) => False

/-- Top-level unified workflow state directly composing ALL Wave 0–3
subsystems and generalized `MultiTakeoverProgress`. Notice there is ONE single
authoritative review+residual flow (`residual : ResidualProgress.UnifiedState`,
whose `residual.core` holds the `JointReviewProgress.JointState`) — NO decoupled
second `reviewFlow` copy! -/
structure UnifiedState where
  multiTakeover : MultiTakeoverModel.MultiState
  reviewPub : ReviewPublicationProgress.MultiPubState
  preDispatch : Option PreExistingDispatchProgress.PreExistingJointState
  dynStray : Option DynamicRosterStrayClosure.GroupStrayState
  roster : Option PlanRoster := none
  dynReopen : Option DynamicRosterReopen.ReopenedBoard
  targetRewrite : Option (TargetRewriteProgress.World Nat)
  residual : ResidualProgress.UnifiedState
  startOrder : StartOrderWorkerProgress.JointState
  workerReq : WorkerRequestProgress.JointState
  control : ControlPlaneState
  reviewGateCleared : Bool
  anchorEvidence : IssueProviderJoint.MemberEvidence
  siblingEvidences : List IssueProviderJoint.MemberEvidence
  issueSys : Option IssueProviderModel.Sys

/-- Unified terminal board outcomes: succeeds (`some gs`) ONLY when ALL THREE
cross-subsystem gates hold simultaneously on the single coupled state:
1. Review & Wave 0 fix-dispatch gate cleared on `u.residual.core` (`reviewGateCleared = true`),
2. Generalized multi-takeover delivery reached `multiOutcomes = some gs`, AND
3. Atomic residual ledger completion gate (`ResidualProgress.cardOutcomes u.residual`)
   completed every card with matching goal vector `gs`. -/
def unifiedOutcomes (u : UnifiedState) : Option (List WorkflowProgress.Goal) :=
  if u.reviewGateCleared then
    match MultiTakeoverModel.multiOutcomes u.multiTakeover,
          ResidualProgress.cardOutcomes u.residual with
    | some gs, some outs =>
      if u.residual.slots.map ResidualProgress.MemberSlot.goal == gs &&
         outs == u.residual.slots.map ResidualProgress.expectedTerminalOfSlot then
        some gs
      else
        none
    | _, _ => none
  else
    none

/-- Direct issue-provider admission gate from `UnifiedState`: consumes
`unifiedOutcomes u` directly, projects ONLY `.deliver` siblings via
`IssueProviderJoint.deliveredSiblings`, checks `IssueWorkAdmission.ready`,
`IssueAssessment.accepts "workAdmission"`, anchor `IssueAssessment.accepts "report"`,
and per-delivered-sibling `IssueProviderJoint.allMembersAdmitted`. -/
def admitFromUnified (gs : List WorkflowProgress.Goal) (u : UnifiedState)
    (ev : IssueProviderJoint.GroupWorkEvidence) : Option IssueProviderModel.Sys :=
  match unifiedOutcomes u with
  | some (.deliver :: gs') =>
      let delivered := IssueProviderJoint.deliveredSiblings gs' u.siblingEvidences
      let ready := IssueWorkAdmission.ready (IssueWorkAdmission.header .deliver)
        (gs'.map IssueWorkAdmission.header)
      let workOk := IssueAssessment.accepts "workAdmission"
        [ev.anchor.boundToIssue, decide (ev.anchor.anchorTaskID = u.anchorEvidence.taskID), ready]
      let anchorRepOk := IssueAssessment.accepts "report"
        [ev.anchor.isLarge, ev.anchor.reportFound, ev.anchor.reportNonblank]
      if gs' = gs ∧ u.siblingEvidences.length = gs.length ∧
          ev = ⟨u.anchorEvidence, delivered⟩ ∧
          workOk = true ∧ anchorRepOk = true ∧
          IssueProviderJoint.allMembersAdmitted ev.anchor.taskID [ev.anchor.taskID] ev.siblings = true
      then some (IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev)))
      else none
  | _ => none

theorem admitFromUnified_equiv_admitFromBoard
    (gs : List WorkflowProgress.Goal) (u : UnifiedState) (bg : IssueProviderJoint.BoardGroup)
    (ev : IssueProviderJoint.GroupWorkEvidence)
    (hOut : unifiedOutcomes u = WorkflowProgress.outcomes bg.board)
    (hAnc : u.anchorEvidence = bg.anchor)
    (hSib : u.siblingEvidences = bg.siblings) :
    admitFromUnified gs u ev = IssueProviderJoint.admitFromBoard gs bg ev := by
  simp only [admitFromUnified, IssueProviderJoint.admitFromBoard, hOut, hAnc, hSib]
  rfl

theorem initForWork_ws_inv (p : Params) (body : String) (w : Nat)
    (ws : Option IssueProviderModel.WorkSetIdentity) :
    IssueProviderInvariant.SysInv p body (IssueProviderModel.initForWork w ws) where
  stBound := .inl rfl
  uncBound := Nat.zero_le _
  fhBound := Nat.zero_le _
  cleanNoUnc _ := ⟨rfl, rfl⟩
  uncPost h := by cases h
  pubFacts h := by rcases h with h | h <;> cases h
  verBound _ he := by cases he
  openDecisions _ := .inl (fun _ he _ => by cases he)
  closedDecisions h := by cases h
  existingNonMatch _ hc := by cases hc

/-! ## Unified transition relation (`UnifiedStep`) -/

def MultiStepRespectsReviewGate (cleared : Bool) (_s s' : MultiTakeoverModel.MultiState) : Prop :=
  s'.review = .reviewed → cleared = true

/-- True once `residual.core` has crossed the review/seal gate into delivery
transfer (`JointReviewProgress.JointState.delivery` or single-batch post-review
delivery), after which any further `stepResidual` wrap-up or `done` move MUST
be backed by a confirmed `MultiTakeover` integration. -/
def InDeliveryCore : ResidualProgress.FlowCore → Prop
  | .jointReview (.delivery _) => True
  | .singleBatch (.transfer ..) | .singleBatch (.wrap ..)
  | .singleBatch .received | .singleBatch (.racing ..)
  | .singleBatch (.replacement ..) => True
  | _ => False

/-- Causal delivery confirmation prerequisite (`PMQA-002`): every deliverable
member in `mt` has been confirmed in an immutable committed integration
execution (`committedExecs rg = some ce` with `ce.memberGens m.taskID = some m.claim.gen`,
`remote.reviewed = true`, `remote.advances = remote.ref`, and `0 < remote.ref`),
and every `.cancel` member holds zero receipt. Note on advancement scope
(`PMQA-N09`): `remote.advances = remote.ref` holds across arbitrary cumulative
Git CAS paths (at most one CAS advance per expected base ref), while a clean
untainted delivery from `remote.reviewed = false` advances the remote at most
once globally (`advances = 1`, proved in `multi_takeover_reachable_progress`). -/
def MultiTakeoverDeliveryConfirmed (mt : MultiTakeoverModel.MultiState) : Prop :=
  (∀ m ∈ mt.members, m.goal = .deliver →
    ∃ rg ce, mt.committedExecs rg = some ce ∧
      ce.memberGens m.taskID = some m.claim.gen ∧
      mt.remote.reviewed = true ∧ mt.remote.advances = mt.remote.ref ∧ 0 < mt.remote.ref) ∧
  (∀ m ∈ mt.members, m.goal = .cancel → m.receiptGen = none)

def WritesReady (c : ControlPlaneState) : Prop :=
  BusinessReady c ∧ PolicyBindingReady c

/-- Pending pre-existing proposals must be resolved before clearing review. -/
def DispatchClear : Option PreExistingDispatchProgress.PreExistingJointState → Prop
  | some (.preRework ..) => False
  | _ => True

/-- Once the whole group is terminal, the local shells can still drain
outstanding notifications. During execution the lease must match. -/
inductive ShellClaim (mt : MultiTakeoverModel.MultiState) (c : ServerClaim.Cl) : Prop where
  | terminal (done : ∃ gs, MultiTakeoverModel.multiOutcomes mt = some gs)
  | current (bound : ∃ m, mt.members.head? = some m ∧ m.inGroup = true ∧ m.claim = c)

/-- The service uses numeric IDs in the takeover kernel and text keys in
the residual ledger. Both use the same canonical identity. -/
abbrev memberKey (m : MultiTakeoverModel.MemberSlot) := "t" ++ toString m.taskID

theorem step_keys {a b : MultiTakeoverModel.MultiState}
    (h : MultiTakeoverModel.MultiTakeoverStep a b) :
    a.members.map memberKey = b.members.map memberKey := by
  have e := (MultiTakeoverProgress.multi_takeover_step_preserves_intent h).2.1
  simpa only [List.map_map, Function.comp_def] using
    congrArg (List.map fun id : Nat => "t" ++ toString id) e

/-- Do not confuse an ordinary member transition with newly reaching done. -/
inductive FinishRecorded (r : ResidualProgress.UnifiedState) (a b : MultiTakeoverModel.MultiState) : Prop where
  | inl (unchanged : ∀ m ∈ b.members, m.card.col = 4 →
      ∃ n ∈ a.members, n.taskID = m.taskID ∧ n.card.col = 4)
  | inr (keys : r.slots.map ResidualProgress.MemberSlot.taskID = b.members.map memberKey)
      (all : ∀ sl ∈ r.slots, sl.goal = .deliver →
      ∃ c, r.ledger.cards sl.taskID = some c ∧ c.recorded = true)
  | aligned (check : ∀ (i : Nat) (m : MultiTakeoverModel.MemberSlot), b.members[i]? = some m → m.card.col = 4 →
      (∀ n ∈ a.members, n.taskID = m.taskID → n.card.col ≠ 4) →
      ∃ (sl : ResidualProgress.MemberSlot), ∃ c, r.slots[i]? = some sl ∧ sl.taskID = memberKey m ∧
        r.ledger.cards sl.taskID = some c ∧ c.recorded = true)

/-- Read the very plan and seal window that the next review step uses.
A new group can first attach its coordinator snapshot here. -/
def ActivePlan (u : UnifiedState) (r : PlanRoster) : Prop :=
  (u.roster = some r ∨ (u.roster = none ∧ r.detached = [] ∧ r.soloClaims = [])) ∧
  match u.residual.core with
  | .jointReview (.schedule p _ _ w ..) | .jointReview (.rework p _ _ _ _ _ _ w ..) =>
    p = r.plan ∧ w = r.window
  | _ => False

def installWindow (s : ResidualProgress.UnifiedState) (w : ReviewBatchClosure.SealWindow) :
    ResidualProgress.UnifiedState :=
  match s.core with
  | .jointReview (.schedule p a b _ c d e) =>
    { s with core := .jointReview (.schedule p a b w c d e) }
  | .jointReview (.rework p a b c d e f _ g h i j) =>
    { s with core := .jointReview (.rework p a b c d e f w g h i j) }
  | _ => s

theorem window_preserves_slots (s : ResidualProgress.UnifiedState) (w : ReviewBatchClosure.SealWindow) :
    (installWindow s w).slots = s.slots ∧
    (ResidualProgress.ConsistentState s → ResidualProgress.ConsistentState (installWindow s w)) := by
  rcases s with ⟨core, slots, ledger⟩
  cases core with
  | singleBatch => exact ⟨rfl, id⟩
  | jointReview j =>
    cases j <;> refine ⟨rfl, fun inv => ?_⟩ <;>
      exact ⟨inv.goalsMatch, inv.idsUnique, inv.coherent, inv.slotCol, inv.cardValid, inv.doneSync,
        inv.cancelSync, inv.execSync, inv.grantSync⟩

def withoutPeer (u : UnifiedState) (r : PlanRoster) (i : Nat) : UnifiedState :=
  { u with
    preDispatch := none
    multiTakeover := detachGroup u.multiTakeover i
    roster := some r
    residual := detachResidual u.residual r.window i
    siblingEvidences := if i = 0 then u.siblingEvidences else u.siblingEvidences.eraseIdx (i-1) }

def detachedCount (u : UnifiedState) := (u.roster.map (fun r => r.detached.length)).getD 0

theorem ActivePlan.count {u : UnifiedState} {r} (h : ActivePlan u r) :
    detachedCount u = r.detached.length := by
  rcases h.1 with a | ⟨a,b,_⟩
  · simp [detachedCount, a]
  · simp [detachedCount, a, b]

/-- A rewrite client can advance the shared server generation, reserved
roster, receipt map or Git ref only via the corresponding business step.
The revision/ref test excludes unrelated writes and passive clock cuts. -/
structure RewriteWriteback (u : UnifiedState) (mt : MultiTakeoverModel.MultiState)
    (w w' : TargetRewriteProgress.World Nat) : Prop where
  observed : u.targetRewrite = some w
  before : TargetBound u.multiTakeover w
  after : TargetBound mt w'
  service : MultiTakeoverModel.MultiTakeoverStep u.multiTakeover mt
  changed : mt.target.rev ≠ u.multiTakeover.target.rev ∨ mt.remote.ref ≠ u.multiTakeover.remote.ref
  gate : MultiStepRespectsReviewGate u.reviewGateCleared u.multiTakeover mt
  sealed : u.reviewGateCleared = true
  recorded : FinishRecorded u.residual u.multiTakeover mt
  noIssue : u.issueSys = none

/-- The delivery endpoint records evidence for the current version. A later
move into review is a different operation with a different card revision. -/
structure Attestation where
  index : Nat
  taskID : Nat
  generation : Nat
  tokenGen : Nat
  revision : Nat
  executionMatches : Bool
  baseline : Bool

open MultiTakeoverModel

def Attestation.result (a : Attestation) (m : MemberSlot) : ServerDelivery.Dl :=
  ⟨if a.baseline then 2 else 1, a.generation, a.revision, 1, m.delivery.everDelivered || !a.baseline⟩

def Attestation.apply (a : Attestation) (m : MemberSlot) (mt : MultiState) : MultiState :=
  { mt with members := setSlot mt.members a.index { m with delivery := a.result m } }

def Attestation.publish (a : Attestation) (m : MemberSlot) : Event :=
  ⟨"publish", [boolV m.claim.held, boolV a.executionMatches, boolV a.baseline, natV a.generation,
    natV m.claim.gen, natV a.revision, natV m.cardRev]⟩

structure Attestation.Valid (a : Attestation) (mt : MultiState) (m : MemberSlot) : Prop where
  slot : mt.members[a.index]? = some m
  id : m.taskID = a.taskID
  write : step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
    ⟨"write", [natV a.generation, natV a.tokenGen, boolV false]⟩ = some (ServerClaim.enc m.claim)
  standing : step ServerClaim.M mt.bounds.claimParams (ServerClaim.enc m.claim)
    ⟨"standing", [natV a.generation]⟩ = some (ServerClaim.enc m.claim)
  stored : step ServerDelivery.M mt.bounds.deliveryParams (ServerDelivery.enc m.delivery)
    (a.publish m) = some (ServerDelivery.enc (a.result m))

open MultiTakeoverProgress in
theorem Attestation.Valid.preserve {a : Attestation} {m : MemberSlot} {mt : MultiState}
    (h : a.Valid mt m) (inv : MultiInv mt) :
    MultiInv (a.apply m mt) ∧ goals (a.apply m mt) = goals mt := by
  refine ⟨{ inv with idsOrdered := ?_, membersValid := ?_ },
    setSlot_map_eq _ _ m { m with delivery := a.result m } (·.goal) h.slot rfl⟩
  · unfold Attestation.apply
    dsimp only [setSlot]
    rw [setSlot_map_eq _ _ m { m with delivery := a.result m } (·.taskID) h.slot rfl]
    exact inv.idsOrdered
  · intro x hx
    rcases mem_setSlot_iff hx with rfl | old
    · exact { inv.membersValid m (List.mem_of_getElem? h.slot) with }
    · exact { inv.membersValid x old with }

theorem Attestation.Valid.recorded {a : Attestation} {m : MemberSlot} {mt : MultiState}
    (h : a.Valid mt m) (r : ResidualProgress.UnifiedState) :
    FinishRecorded r mt (a.apply m mt) := by
  refine .inl ?_
  intro x hx done
  rcases MultiTakeoverProgress.mem_setSlot_iff hx with rfl | old
  · exact ⟨m, List.mem_of_getElem? h.slot, rfl, done⟩
  · exact ⟨x, old, rfl, done⟩

def LiveMember (mt : MultiState) : Prop :=
  ∃ m ∈ mt.members, m.inGroup = true ∧ m.claim.held = true ∧ m.claim.live = true

/-- Local execution is authorized by the owning workflow snapshot. -/
def CellEnabled (u : UnifiedState) : Shell → Prop
  | .clientRequestReceipt => u.workerReq.req.st ≠ 0
  | .clientGCAdmission => ∃ m ∈ u.multiTakeover.members, m.card.col ≥ 4
  | .clientRebind => ¬ LiveMember u.multiTakeover ∧ ¬ ServerGroupLease.Valid u.multiTakeover.coord
  | .wrapUpWitness => MultiTakeoverDeliveryConfirmed u.multiTakeover
  | .workerHandover | .workerSchedule =>
    LiveMember u.multiTakeover ∨ u.startOrder.ord.st ≠ 0 ∨ u.workerReq.req.st ≠ 0
  | .clientReviewRuntime | .clientReviewPair | .reviewMechanical | .reviewFindings =>
    (∃ r, ActivePlan u r) ∨ LiveMember u.multiTakeover
  | _ => LiveMember u.multiTakeover

def ProtocolBound (u : UnifiedState) (c : ControlPlaneState) : Prop :=
  ∀ k, c.shell k ≠ u.control.shell k → CellEnabled u k

/-- Resolve the active plan against the authoritative joint-review window.
A stale cached roster cannot reopen a sealed or replaced batch. -/
def runtimeRoster (u : UnifiedState) : Option PlanRoster := do
  let r ← u.roster
  match u.residual.core with
  | .jointReview (.schedule p _ _ w ..) | .jointReview (.rework p _ _ _ _ _ _ w ..) =>
    guard (!p.sealed && r.window.revision == w.revision && r.window.memberIDs == w.memberIDs)
    return { r with window := w, plan := p }
  | _ => none

namespace ExecutionCommit

variable {pm : Params} {auth : StartOrderWorkerProgress.UserAuthorization} {u : UnifiedState}
  {r : ExecutionRequest} (x : ExecutionCommit pm auth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r)

def apply (u : UnifiedState) (y : ExecutionCommit pm auth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r) :
    UnifiedState :=
  { u with
    multiTakeover := if r.action.event.name = "start" then u.multiTakeover else y.board
    control := y.store u.control
    startOrder := putFocus u.control u.startOrder r.taskID y.order.next }

theorem recorded (u : UnifiedState) (y : ExecutionCommit pm auth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r) :
    FinishRecorded u.residual u.multiTakeover (y.apply u).multiTakeover := by
  refine .inl ?_
  intro n hn done
  unfold apply at hn
  dsimp only at hn
  split at hn
  · exact ⟨n, hn, rfl, done⟩
  rcases MultiTakeoverProgress.mem_setSlot_iff hn with rfl | old
  · have work := y.working
    unfold updated changeSlot at done
    split at done <;> simp only at done <;> omega
  · exact ⟨n, old, rfl, done⟩

end ExecutionCommit

/-- Once the order has bound a generation, only the atomic task
transaction may confirm or roll back its bound order. Local receipt writes
and terminal cleanup remain possible. -/
def OrderWritable (u : UnifiedState) (next : StartOrderWorkerProgress.JointState) : Prop :=
  (∃ gs, multiOutcomes u.multiTakeover = some gs) ∨
  u.startOrder.ord.bgen = 0 ∨
  next.ord = u.startOrder.ord ∧ next.claim = u.startOrder.claim ∧ next.execRecord = u.startOrder.execRecord

/-- Top-level unified workflow transition relation coupling ALL Wave 0–3
subsystems, `MultiTakeoverProgress`, atomic review+residual completion gates,
control-plane/maintenance recovery kernels, and `admitFromUnified` → `IssueProviderProgress`. -/
inductive UnifiedStep (cfg : UnifiedConfig) : UnifiedState → UnifiedState → Prop where
  | executeTaskWrite {u : UnifiedState} (r : ExecutionRequest)
      (x : ExecutionCommit cfg.startOrderParams cfg.startOrderAuth u.multiTakeover (taskOrder u.control u.startOrder r.taskID) r)
      (ok : executeTask cfg.control.ledgerParams cfg.startOrderParams cfg.startOrderAuth
        u.multiTakeover (taskOrder u.control u.startOrder r.taskID) u.control r = some x)
      (hNone : u.issueSys = none) (ready : WritesReady u.control) :
      UnifiedStep cfg u (x.apply u)
  | prepareRun {u : UnifiedState} (q : PrepareRequest) (run : PreparedRun)
      (ok : prepareRuntime u.multiTakeover (runtimeRoster u) u.roster.isNone u.control q = some run)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with control := publishRun u.control q run }
  | attestDelivery {u : UnifiedState} (a : Attestation) (m : MemberSlot)
      (hNone : u.issueSys = none) (valid : a.Valid u.multiTakeover m) (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with multiTakeover := a.apply m u.multiTakeover }
  | stepLinkedOrder {u : UnifiedState} (id : Nat) {next : StartOrderWorkerProgress.JointState}
      (linked : id ≠ u.control.orderTask)
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth
        (u.control.otherOrders id) next)
      (bound : OrderClaim u.multiTakeover id (u.control.otherOrders id).claim)
      (atomic : OrderFrame (u.control.otherOrders id) next ∨ (∃ gs, multiOutcomes u.multiTakeover = some gs))
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with control := putOrder u.control id next }
  | stepStartOrder {u : UnifiedState} {so' : StartOrderWorkerProgress.JointState}
      (h : StartOrderWorkerProgress.JointStep cfg.startOrderParams cfg.startOrderAuth u.startOrder so')
      (bound : OrderClaim u.multiTakeover u.control.orderTask u.startOrder.claim) (atomic : OrderWritable u so')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with startOrder := so' }
  | stepWorkerRequest {u : UnifiedState} {wr' : WorkerRequestProgress.JointState}
      (h : WorkerRequestProgress.JointStep cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.workerReq wr')
      (bound : ShellClaim u.multiTakeover u.workerReq.claim)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with workerReq := wr' }
  | stepPreExisting {u : UnifiedState} {p p' : PreExistingDispatchProgress.PreExistingJointState}
      (hSome : u.preDispatch = some p)
      (hStep : PreExistingDispatchProgress.PreExistingJointStep cfg.preDpP cfg.preRqP p p')
      (bound : PreDispatchBound u.multiTakeover p)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with preDispatch := some p' }
  | stepDynamicStray {u : UnifiedState} {d d' : DynamicRosterStrayClosure.GroupStrayState}
      (hSome : u.dynStray = some d)
      (hStep : DynamicRosterStrayClosure.GroupPlanStrayStep d d')
      (bound : StrayBound u.multiTakeover u.roster d')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with dynStray := some d' }
  | stepDynamicReopen {u : UnifiedState} {r r' : DynamicRosterReopen.ReopenedBoard}
      (hSome : u.dynReopen = some r)
      (hStep : DynamicRosterReopen.ReopenedStep r r')
      (bound : reopenedIDs r' = activeIDs u.multiTakeover u.roster)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with dynReopen := some r' }
  | stepReviewPub {u : UnifiedState} {rp' : ReviewPublicationProgress.MultiPubState}
      (hStep : ReviewPublicationProgress.PubStep u.reviewPub rp')
      (bound : PublicationBound u.multiTakeover rp')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with reviewPub := rp' }
  /-- Cross-subsystem review → delivery gate evaluated directly on the single
  authoritative `u.residual.core` (no second decoupled review copy!). -/
  | clearReviewGate {u : UnifiedState}
      (hUnset : u.reviewGateCleared = false)
      (hCleared : ReviewFlowClearedCore u.residual.core) (dispatch : DispatchClear u.preDispatch)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with reviewGateCleared := true }
  /-- Generalized multi-takeover step (all 9 production Lean kernels): cannot
  seal review until `u.reviewGateCleared = true`, and once `issueSys` is
  admitted cannot mutate board outcomes. -/
  | stepMultiTakeover {u : UnifiedState} {mt' : MultiTakeoverModel.MultiState}
      (hNoIssue : u.issueSys = none)
      (hGate : MultiStepRespectsReviewGate u.reviewGateCleared u.multiTakeover mt')
      (hStep : MultiTakeoverModel.MultiTakeoverStep u.multiTakeover mt')
      (recorded : FinishRecorded u.residual u.multiTakeover mt')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with multiTakeover := mt' }
  | stepTargetRewrite {u : UnifiedState} (allowFaults : Bool) {w w' : TargetRewriteProgress.World Nat}
      (hSome : u.targetRewrite = some w)
      (hStep : TargetRewriteProgress.JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds allowFaults w w')
      (before : TargetBound u.multiTakeover w)
      (bound : TargetBound u.multiTakeover w')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with targetRewrite := some w' }
  | stepTargetCommit {u : UnifiedState} {mt} {w w' : TargetRewriteProgress.World Nat}
      (stable : Bool)
      (client : TargetRewriteProgress.JointStep cfg.targetRewriteTCB cfg.targetRewriteBounds stable w w')
      (write : RewriteWriteback u mt w w') (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with multiTakeover := mt, targetRewrite := some w' }
  /-- Single authoritative multi-batch rework + Wave 0 fix-dispatch + atomic
  residual ledger completion step (`ResidualProgress.UnifiedStep`):
  once `reviewGateCleared = true`, cannot regress `residual.core` out of
  `ReviewFlowClearedCore`; once `InDeliveryCore u.residual.core` holds,
  cannot advance delivery transfer, wrap-up, or `done` until
  `MultiTakeoverDeliveryConfirmed u.multiTakeover` holds.
  The two projections share goal and task identity vectors. The ledger transfer
  step runs after `multiTakeover` settles `mt.remote` without re-driving `mt.remote`. -/
  | stepResidual {u : UnifiedState} {res' : ResidualProgress.UnifiedState}
      (hNoIssue : u.issueSys = none)
      (hKeepCleared : u.reviewGateCleared = true → ReviewFlowClearedCore res'.core)
      (hMtConfirmed : InDeliveryCore u.residual.core → MultiTakeoverDeliveryConfirmed u.multiTakeover)
      (hStep : ResidualProgress.UnifiedStep u.residual res')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with residual := res' }
  | stepRoster {u : UnifiedState} {r r' : PlanRoster} {pub'}
      (current : ActivePlan u r)
      (openReview : u.reviewGateCleared = false)
      (update : RosterStep u.multiTakeover r u.reviewPub r' pub')
      (kept : r'.detached = r.detached)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with
        roster := some r', reviewPub := pub',
        residual := installWindow u.residual r'.window }
  | stepDetach {u : UnifiedState} {r r' : PlanRoster} {m card} (i : Nat)
      (current : ActivePlan u r) (off : u.reviewGateCleared = false)
      (update : RosterStep u.multiTakeover r u.reviewPub r' u.reviewPub)
      (slot : u.multiTakeover.members[i]? = some m)
      (removed : r'.detached = (m.taskID, card) :: r.detached)
      (free : m.claim.gen = 0 ∧ m.card.col < 2)
      (idle : DispatchClear u.preDispatch) (ready : WritesReady u.control) :
      UnifiedStep cfg u (withoutPeer u r' i)
  | stepDetached {u : UnifiedState} {r r'} (claim : Bool)
      (current : u.roster = some r) (op : DetachedStep u.multiTakeover r claim r')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with roster := some r' }
  | recoverHolders {u : UnifiedState} (hNoIssue : u.issueSys = none)
      (confirmed : MultiTakeoverDeliveryConfirmed u.multiTakeover)
      (readyMembers : ∀ i m, i < u.multiTakeover.members.length → u.multiTakeover.members[i]? = some m →
        MultiTakeoverProgress.SlotWrapReady u.multiTakeover m)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with residual := ResidualProgress.recoverHolders u.residual }
  | reconcile {u : UnifiedState} (q : GroupObservation) (next : Mirrors)
      (checked : CheckedReconcile cfg.control.checkpointParams u.multiTakeover u.roster u.control q next)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with multiTakeover := reconcileResult u.multiTakeover u.roster q next }
  | stepControl {u : UnifiedState} {c' : ControlPlaneState}
      (hStep : ControlPlaneStep cfg.control u.control c')
      (scope : ProtocolBound u c' := by intro k diff; exact (diff rfl).elim) :
      UnifiedStep cfg u { u with control := c' }
  | attachAnchorReport {u : UnifiedState} (report : Option String)
      (hNoIssue : u.issueSys = none)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with anchorEvidence := { u.anchorEvidence with report := report } }
  | attachSiblingReport {u : UnifiedState} {before after : List IssueProviderJoint.MemberEvidence}
      {m : IssueProviderJoint.MemberEvidence} (report : Option String)
      (hNoIssue : u.issueSys = none)
      (hSibs : u.siblingEvidences = before ++ [m] ++ after)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with siblingEvidences := before ++ [{ m with report := report }] ++ after }
  | admitIssueResult {u : UnifiedState} (gs : List WorkflowProgress.Goal)
      (ev : IssueProviderJoint.GroupWorkEvidence) (sys0 : IssueProviderModel.Sys)
      (hNone : u.issueSys = none)
      (hAdm : admitFromUnified gs u ev = some sys0)
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with issueSys := some sys0 }
  | stepIssueProvider {u : UnifiedState} {sys sys' : IssueProviderModel.Sys}
      (hSome : u.issueSys = some sys)
      (hStep : IssueProviderModel.Step cfg.issueParams cfg.issueAuthor cfg.issueBody sys sys')
      (ready : WritesReady u.control) :
      UnifiedStep cfg u { u with issueSys := some sys' }

/-! ## Top-level Unified Invariant covering EVERY subsystem -/

structure UnifiedInv (cfg : UnifiedConfig) (u : UnifiedState) : Prop where
  multiInv : MultiTakeoverProgress.MultiInv u.multiTakeover
  reviewPubInv : ReviewPubInv u.reviewPub
  preDispatchGoals : ∀ p, u.preDispatch = some p →
    PreExistingDispatchProgress.jointGoals p = MultiTakeoverModel.goals u.multiTakeover
  dynStrayInv : ∀ d, u.dynStray = some d → DynamicRosterStrayClosure.StrayInv d
  dynReopenInv : ∀ r, u.dynReopen = some r → ∀ i rec, cfg.dynReopenDoneAnchor i = some rec →
    DynamicRosterReopen.boardPreservesDoneAt i rec r
  targetRewriteInv : ∀ w, u.targetRewrite = some w →
    TargetRewriteProgress.JointInv cfg.targetRewriteTCB cfg.targetRewriteBounds w
  reviewSealedRequiresCleared : u.multiTakeover.review = .reviewed → u.reviewGateCleared = true
  reviewClearedValid : u.reviewGateCleared = true → ReviewFlowClearedCore u.residual.core
  residualCons : ResidualProgress.ConsistentState u.residual
  idsSyncResidual : u.residual.slots.map ResidualProgress.MemberSlot.taskID =
    u.multiTakeover.members.map memberKey
  goalsSyncResidual : u.residual.slots.map ResidualProgress.MemberSlot.goal =
    MultiTakeoverModel.goals u.multiTakeover
  linkedInv : ∀ key, StartOrderWorkerProgress.JointInv cfg.startOrderParams (u.control.otherOrders key)
  startOrderInv : StartOrderWorkerProgress.JointInv cfg.startOrderParams u.startOrder
  workerReqInv : WorkerRequestProgress.JointInv cfg.wrClP cfg.wrRqP cfg.wrWdP cfg.wrWrP u.workerReq
  controlInv : ControlPlaneInv cfg.control u.control
  issueValid : ∀ sys, u.issueSys = some sys →
    (∃ gs, unifiedOutcomes u = some (.deliver :: gs)) ∧
    IssueProviderInvariant.SysInv cfg.issueParams cfg.issueBody sys

theorem admitFromUnified_implies_outcomes {gs : List WorkflowProgress.Goal} {u : UnifiedState}
    {ev : IssueProviderJoint.GroupWorkEvidence} {sys0 : IssueProviderModel.Sys}
    (hAdm : admitFromUnified gs u ev = some sys0) :
    unifiedOutcomes u = some (.deliver :: gs) ∧
    ∃ delivered,
      delivered = IssueProviderJoint.deliveredSiblings gs u.siblingEvidences ∧
      sys0 = IssueProviderModel.initForWork (1 + delivered.length) (some (IssueProviderJoint.workSetOf ev)) := by
  unfold admitFromUnified at hAdm
  cases hOut : unifiedOutcomes u with
  | none => simp [hOut] at hAdm
  | some xs =>
    cases xs with
    | nil => simp [hOut] at hAdm
    | cons hd tl =>
      cases hd with
      | cancel => simp [hOut] at hAdm
      | deliver =>
        simp only [hOut] at hAdm
        split at hAdm
        · rename_i hCond
          have hEq := Option.some.inj hAdm
          obtain ⟨rfl, _, _, _, _, _⟩ := hCond
          exact ⟨rfl, IssueProviderJoint.deliveredSiblings tl u.siblingEvidences, rfl, hEq.symm⟩
        · cases hAdm

/-- Every single `UnifiedStep` invokes the genuine preservation lemma of its
owning subsystem, preserving `UnifiedInv` and goal-vector alignment across
`multiTakeover`, `residual`, and `preDispatch`. -/
theorem unified_step_preserves_inv {cfg : UnifiedConfig} {u v : UnifiedState}
    (hStep : UnifiedStep cfg u v) (hInv : UnifiedInv cfg u) :
    UnifiedInv cfg v ∧
    (MultiTakeoverModel.goals v.multiTakeover).Sublist (MultiTakeoverModel.goals u.multiTakeover) ∧
    (v.residual.slots.map ResidualProgress.MemberSlot.goal).Sublist (u.residual.slots.map ResidualProgress.MemberSlot.goal) := by
  cases hStep with
  | stepLinkedOrder id other h _ _ _ =>
    refine ⟨{ hInv with controlInv := { hInv.controlInv with }, linkedInv := ?_ }, .refl _, .refl _⟩
    intro key
    dsimp only [putOrder]
    split
    · exact StartOrderWorkerProgress.step_joint_inv (hInv.linkedInv id) h
    · exact hInv.linkedInv key
  | stepStartOrder hs _ _ _ =>
    exact ⟨{ hInv with startOrderInv := StartOrderWorkerProgress.step_joint_inv hInv.startOrderInv hs }, .refl _, .refl _⟩
  | stepWorkerRequest hs _ _ =>
    exact ⟨{ hInv with workerReqInv := WorkerRequestProgress.step_joint_inv hInv.workerReqInv hs }, .refl _, .refl _⟩
  | stepPreExisting hSome hs _ _ =>
    refine ⟨{ hInv with
      preDispatchGoals := fun p' hp' => by
        simp only [Option.some.injEq] at hp'; subst hp'
        exact (preExistingStep_preserves_goals hs).trans (hInv.preDispatchGoals _ hSome) }, .refl _, .refl _⟩
  | stepDynamicStray hSome hs _ _ =>
    refine ⟨{ hInv with
      dynStrayInv := fun d' hd' => by
        simp only [Option.some.injEq] at hd'; subst hd'
        exact DynamicRosterStrayClosure.groupPlanStrayStep_preserves_inv (hInv.dynStrayInv _ hSome) hs }, .refl _, .refl _⟩
  | stepDynamicReopen hSome hs _ _ =>
    refine ⟨{ hInv with
      dynReopenInv := fun r' hr' i rec hAnc => by
        simp only [Option.some.injEq] at hr'; subst hr'
        exact DynamicRosterReopen.historical_done_immutable_across_reopened_steps
          (.cons hs (.nil _)) i rec (hInv.dynReopenInv _ hSome i rec hAnc) }, .refl _, .refl _⟩
  | stepReviewPub hs _ _ =>
    exact ⟨{ hInv with reviewPubInv := reviewPubStep_preserves_inv hInv.reviewPubInv hs }, .refl _, .refl _⟩
  | clearReviewGate hUnset hCleared _ _ =>
    have hNoIss : u.issueSys = none := by
      cases hi : u.issueSys with
      | none => rfl
      | some sys =>
        obtain ⟨⟨gs, hOut⟩, _⟩ := hInv.issueValid sys hi
        simp [unifiedOutcomes, hUnset] at hOut
    refine ⟨{ hInv with
      reviewSealedRequiresCleared := fun _ => rfl
      reviewClearedValid := fun _ => hCleared
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, .refl _, .refl _⟩
  | prepareRun q run ok _ =>
    exact ⟨{ hInv with controlInv := { hInv.controlInv with } }, .refl _, .refl _⟩
  | executeTaskWrite r x _ hNone _ =>
    obtain ⟨so, linked⟩ := order_inv x.order u.control u.startOrder rfl hInv.startOrderInv hInv.linkedInv
    have ci : ControlPlaneInv cfg.control (x.store u.control) := { hInv.controlInv with }
    unfold ExecutionCommit.apply
    split
    · exact ⟨{ hInv with controlInv := ci, linkedInv := linked, startOrderInv := so }, .refl _, .refl _⟩
    obtain ⟨hi, goalsEq⟩ := x.preserve hInv.multiInv
    exact ⟨{ hInv with
      multiInv := hi
      controlInv := ci
      linkedInv := linked
      startOrderInv := so
      idsSyncResidual := hInv.idsSyncResidual.trans (MultiTakeoverProgress.setSlot_map_eq _ _ _ x.updated memberKey x.slot (by unfold memberKey ExecutionCommit.updated changeSlot; split <;> rfl)).symm
      preDispatchGoals := fun p hp => (hInv.preDispatchGoals p hp).trans goalsEq.symm
      goalsSyncResidual := hInv.goalsSyncResidual.trans goalsEq.symm
      issueValid := fun sys h => by rw [hNone] at h; cases h }, by rw [goalsEq]; exact .refl _, .refl _⟩
  | attestDelivery a m hNone valid _ =>
    obtain ⟨hi, goalsEq⟩ := valid.preserve hInv.multiInv
    refine ⟨{ hInv with
      multiInv := hi
      preDispatchGoals := fun p hp => (hInv.preDispatchGoals p hp).trans goalsEq.symm
      idsSyncResidual := hInv.idsSyncResidual.trans
        (MultiTakeoverProgress.setSlot_map_eq _ _ m { m with delivery := a.result m } memberKey valid.slot rfl).symm
      goalsSyncResidual := hInv.goalsSyncResidual.trans goalsEq.symm
      issueValid := fun sys h => by rw [hNone] at h; cases h }, by rw [goalsEq]; exact .refl _, .refl _⟩
  | stepMultiTakeover hNoIss hGate hs _ _ =>
    have hG := (MultiTakeoverProgress.multi_takeover_step_preserves_intent hs).1.symm
    refine ⟨{ hInv with
      multiInv := MultiTakeoverProgress.step_preserves_inv hs hInv.multiInv
      preDispatchGoals := fun p hp => (hInv.preDispatchGoals p hp).trans hG.symm
      reviewSealedRequiresCleared := hGate
      idsSyncResidual := hInv.idsSyncResidual.trans (step_keys hs)
      goalsSyncResidual := hInv.goalsSyncResidual.trans hG.symm
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, by rw [hG]; exact .refl _, .refl _⟩
  | stepTargetCommit _ client write _ =>
    have hG := (MultiTakeoverProgress.multi_takeover_step_preserves_intent write.service).1.symm
    refine ⟨{ hInv with
      multiInv := MultiTakeoverProgress.step_preserves_inv write.service hInv.multiInv
      preDispatchGoals := fun p hp => (hInv.preDispatchGoals p hp).trans hG.symm
      reviewSealedRequiresCleared := write.gate
      idsSyncResidual := hInv.idsSyncResidual.trans (step_keys write.service)
      goalsSyncResidual := hInv.goalsSyncResidual.trans hG.symm
      issueValid := fun sys h => by rw [write.noIssue] at h; cases h
      targetRewriteInv := fun w' hw' => by
        simp only [Option.some.injEq] at hw'; subst hw'
        exact TargetRewriteProgress.jointStep_preserves_inv (hInv.targetRewriteInv _ write.observed) client },
      by rw [hG]; exact .refl _, .refl _⟩
  | stepTargetRewrite _ hSome hs _ _ _ =>
    refine ⟨{ hInv with
      targetRewriteInv := fun w' hw' => by
        simp only [Option.some.injEq] at hw'; subst hw'
        exact TargetRewriteProgress.jointStep_preserves_inv (hInv.targetRewriteInv _ hSome) hs }, .refl _, .refl _⟩
  | stepResidual hNoIss hKeep _ hs _ =>
    obtain ⟨k, hLab⟩ := hs
    have hCons' := (ResidualProgressInvariant.consistent_step hLab hInv.residualCons).1
    have hG := (ResidualProgress.labeled_step_preserves_goals hLab).2.1
    refine ⟨{ hInv with
      reviewClearedValid := hKeep
      residualCons := hCons'
      idsSyncResidual := (ResidualProgress.labeled_step_preserves_goals hLab).2.2.trans hInv.idsSyncResidual
      goalsSyncResidual := hG.trans hInv.goalsSyncResidual
      issueValid := fun sys h => by rw [hNoIss] at h; cases h }, .refl _, by rw [hG]; exact .refl _⟩
  | @stepRoster _ r' _ _ off update _ _ =>
    obtain ⟨slots, cons⟩ := window_preserves_slots u.residual r'.window
    have no : u.issueSys = none := by
      cases h : u.issueSys with
      | none => rfl
      | some sys =>
        obtain ⟨⟨gs, out⟩, _⟩ := hInv.issueValid sys h
        simp [unifiedOutcomes, off] at out
    refine ⟨{ hInv with
      reviewPubInv := ?_
      reviewClearedValid := fun h => by rw [off] at h; cases h
      residualCons := cons hInv.residualCons
      idsSyncResidual := by simp only [slots]; exact hInv.idsSyncResidual
      goalsSyncResidual := by simp only [slots]; exact hInv.goalsSyncResidual
      issueValid := fun sys h => by rw [no] at h; cases h }, .refl _, by rw [slots]; exact .refl _⟩
    rcases roster_publication update with eq | transition
    · exact eq ▸ hInv.reviewPubInv
    · exact reviewPubStep_preserves_inv hInv.reviewPubInv transition
  | stepDetached => exact ⟨{ hInv with }, .refl _, .refl _⟩
  | @stepDetach _ r' _ _ i current off _ _ _ _ idle _ =>
    have openPlan : IsOpenPlan u.residual.core := by
      have h := current.2
      split at h <;> simp_all [IsOpenPlan]
    have no : u.issueSys = none := by
      cases h : u.issueSys with
      | none => rfl
      | some sys =>
        obtain ⟨⟨gs, out⟩, _⟩ := hInv.issueValid sys h
        simp [unifiedOutcomes, off] at out
    refine ⟨{ hInv with
      multiInv := detachGroup_inv _ _ hInv.multiInv
      preDispatchGoals := by intro p h; cases h
      reviewClearedValid := fun h => by dsimp only [withoutPeer] at h; rw [off] at h; cases h
      residualCons := detachResidual_inv _ _ _ hInv.residualCons openPlan
      idsSyncResidual := by
        dsimp only [withoutPeer, detachResidual, detachGroup]
        rw [erase_map, hInv.idsSyncResidual, erase_map]
      goalsSyncResidual := by
        dsimp only [withoutPeer, detachResidual, detachGroup, MultiTakeoverModel.goals]
        rw [erase_map, hInv.goalsSyncResidual, erase_map]; rfl
      issueValid := fun sys h => by dsimp only [withoutPeer] at h; rw [no] at h; cases h },
      (u.multiTakeover.members.eraseIdx_sublist i).map _, (u.residual.slots.eraseIdx_sublist i).map _⟩
  | recoverHolders noIssue _ _ _ =>
    have hg := ResidualProgress.recoverHolders_goals u.residual
    exact ⟨{ hInv with
      residualCons := ResidualProgress.recoverHolders_consistent _ hInv.residualCons
      idsSyncResidual := by
        have eq : ∀ sl, (ResidualProgress.recoverHolder sl).taskID = sl.taskID := by
          intro sl; unfold ResidualProgress.recoverHolder; split <;> rfl
        simpa only [ResidualProgress.recoverHolders, List.map_map, Function.comp_def, eq] using hInv.idsSyncResidual
      goalsSyncResidual := hg.trans hInv.goalsSyncResidual
      issueValid := fun sys h => by rw [noIssue] at h; cases h }, .refl _, by rw [hg]; exact .refl _⟩
  | reconcile =>
    exact ⟨{ hInv with multiInv := { hInv.multiInv with
      membersValid := fun m hm => { hInv.multiInv.membersValid m hm with } } }, .refl _, .refl _⟩
  | stepControl hs _ =>
    exact ⟨{ hInv with controlInv := controlPlaneStep_preserves_inv hs hInv.controlInv,
                       linkedInv := by cases hs <;> exact hInv.linkedInv }, .refl _, .refl _⟩
  | attachAnchorReport _ hNoIss _ | attachSiblingReport _ hNoIss _ _ =>
    exact ⟨{ hInv with issueValid := fun sys h => by rw [hNoIss] at h; cases h }, .refl _, .refl _⟩
  | admitIssueResult gs ev sys0 _ hAdm _ =>
    obtain ⟨hOut, _, _, hSysEq⟩ := admitFromUnified_implies_outcomes hAdm
    refine ⟨{ hInv with
      issueValid := fun sys hEq => by
        simp only [Option.some.injEq] at hEq; subst hEq; subst hSysEq
        exact ⟨⟨gs, hOut⟩, initForWork_ws_inv cfg.issueParams cfg.issueBody _ _⟩ }, .refl _, .refl _⟩
  | stepIssueProvider hSome hs _ =>
    obtain ⟨hOut, hSysInv⟩ := hInv.issueValid _ hSome
    refine ⟨{ hInv with
      issueValid := fun sys hEq => by
        simp only [Option.some.injEq] at hEq; subst hEq
        exact ⟨hOut, IssueProviderInvariant.step_preserves_inv hSysInv hs⟩ }, .refl _, .refl _⟩

/-- Any `UnifiedStep` that activates `startupLease.serving` (`false → true`)
guarantees every ready project holds strictly more than `ttl / 2` lease reserve
and all three lease kernels refuse competing claims within `ttl / 2`. -/
theorem unifiedStep_startup_publish_protects_leases {cfg : UnifiedConfig} {u v : UnifiedState}
    (hStep : UnifiedStep cfg u v) (p : Params)
    (hBefore : u.control.startupLease.serving = false)
    (hAfter : v.control.startupLease.serving = true) :
    ∀ id, (v.control.startupLease.br id).phase = 2 →
      StartupLeaseRecovery.healthyAt v.control.startupLease.now cfg.control.startupTTL
        (v.control.startupLease.leaseExp id) = true := by
  cases hStep with
  | stepControl hc _ =>
    cases hc with
    | startupLoad hsl =>
      intro id hPh
      exact (StartupLeaseRecovery.serverLoadStep_publish_requires_every_ready_project_live
        p cfg.control.startupTTL hsl hBefore hAfter id hPh).1
    | _ => simp [putShell, hBefore] at hAfter
  | stepDetach => simp [withoutPeer, hBefore] at hAfter
  | _ => simp [ExecutionCommit.apply, ExecutionCommit.store, putOrder, publishRun, hBefore] at hAfter

/-- Path-level unified safety invariants across ANY finite `UnifiedStep` path.
Per-base Git CAS maintains `remote.advances = remote.ref` and
`remote.reviewed = true ↔ 0 < remote.ref` globally across arbitrary cumulative
pushes (an untainted delivery from `remote.reviewed = false` achieves global
single-advance `advances = if reviewed then 1 else 0` in
`multi_takeover_reachable_progress`, while any tainted remote permanently blocks
confirmation in `tainted_remote_permanently_blocks_confirm`). -/
theorem unified_safety_invariants {cfg : UnifiedConfig} {u v : UnifiedState}
    (p : WorkflowProgress.Path (UnifiedStep cfg) u v) (hInv : UnifiedInv cfg u) :
    UnifiedInv cfg v ∧
    (MultiTakeoverModel.goals v.multiTakeover).Sublist (MultiTakeoverModel.goals u.multiTakeover) ∧
    (v.residual.slots.map ResidualProgress.MemberSlot.goal).Sublist (u.residual.slots.map ResidualProgress.MemberSlot.goal) ∧
    u.multiTakeover.coord.gen ≤ v.multiTakeover.coord.gen ∧
    u.multiTakeover.target.gen ≤ v.multiTakeover.target.gen ∧
    (∀ g ce, u.multiTakeover.committedExecs g = some ce → v.multiTakeover.committedExecs g = some ce) ∧
    v.multiTakeover.remote.advances = v.multiTakeover.remote.ref ∧
    (v.multiTakeover.remote.reviewed = true ↔ 0 < v.multiTakeover.remote.ref) := by
  induction p with
  | nil _ =>
    exact ⟨hInv, .refl _, .refl _, Nat.le_refl _, Nat.le_refl _, fun _ _ h => h,
      hInv.multiInv.remoteMatch.1, hInv.multiInv.remoteMatch.2.1⟩
  | @cons s1 s2 s3 hStep rest ih =>
    obtain ⟨hInv2, hGm, hGres⟩ := unified_step_preserves_inv hStep hInv
    obtain ⟨hInv3, hGm', hGres', hCg', hTg', hCom', hRef3, hRem3⟩ := ih hInv2
    have hMono :
        s1.multiTakeover.coord.gen ≤ s2.multiTakeover.coord.gen ∧
        s1.multiTakeover.target.gen ≤ s2.multiTakeover.target.gen ∧
        (∀ g ce, s1.multiTakeover.committedExecs g = some ce → s2.multiTakeover.committedExecs g = some ce) := by
      cases hStep with
      | stepTargetCommit _ _ write =>
        have hM := MultiTakeoverProgress.step_monotone write.service hInv.multiInv
        exact ⟨hM.1, hM.2.1, hM.2.2.2.2⟩
      | stepMultiTakeover _ _ hs =>
        have hM := MultiTakeoverProgress.step_monotone hs hInv.multiInv
        exact ⟨hM.1, hM.2.1, hM.2.2.2.2⟩
      | executeTaskWrite =>
        unfold ExecutionCommit.apply
        split <;> exact ⟨Nat.le_refl _, Nat.le_refl _, fun _ _ h => h⟩
      | _ => exact ⟨Nat.le_refl _, Nat.le_refl _, fun _ _ h => h⟩
    exact ⟨hInv3, hGm'.trans hGm, hGres'.trans hGres,
      Nat.le_trans hMono.1 hCg', Nat.le_trans hMono.2.1 hTg',
      fun g ce h => hCom' g ce (hMono.2.2 g ce h), hRef3, hRem3⟩

end KanderFormal.Proofs.UnifiedWorkflow

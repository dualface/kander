import KanderFormal.Proofs.JointReviewProgress

/-! Mid-rework and post-seal multi-member reclaim, CAS + exact-set cycle rebind,
partial cycle-batch continuation, and batch/page independence on `JointStep`. -/
namespace KanderFormal.Proofs.JointReviewReclaim

open KanderFormal WorkflowProgress ReviewedDelivery ReviewBatchClosure ReviewBatchDispositions
open ReviewAdvanceRounds ReviewCopyProgress ReviewConclusion
open ReviewBatchSchedule (Slot Action order)
open JointReviewProgress

private theorem find_rebind :
    Machines.ReviewPlan.reviewPlanMachine.findEvent "rebind" = some Machines.ReviewPlan.rebindEvent := rfl

private theorem find_append :
    Machines.ReviewPlan.reviewPlanMachine.findEvent "append" = some Machines.ReviewPlan.appendEvent := rfl

private theorem fieldClosed :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "closed" = some (.arr "maxBatch" (.scalar .bool)) := rfl

private theorem fieldTouched :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "touched" = some (.arr "maxBatch" (.scalar .bool)) := rfl

private theorem fieldCount :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "count" = some (.scalar (.nat "maxBatch")) := rfl

private theorem fieldSealed :
    Machines.ReviewPlan.reviewPlanMachine.fieldTy "sealed" = some (.scalar .bool) := rfl

private theorem plan_rebind_open (p : Plan) :
    planRebind p p.state true true true = some p.state := by
  simp [planRebind, step, find_rebind,
    Machines.ReviewPlan.rebindEvent, Machines.ReviewPlan.boolArgs, Machines.ReviewPlan.allArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.f, Machines.ReviewPlan.a,
    bindArgs, Ty.conforms, STy.conforms, boolV, Plan.state, lookup, eval, boolAnd,
    evalAssigns, applyUpdates]

private theorem plan_append_cycle_sealed (p : Plan) (sealed : p.sealed = true)
    (room : p.count < p.closed.length) (sameSize : p.touched.length = p.closed.length) :
    planAppendCycle p p.state true = some
      ({p with
          count := p.count + 1
          closed := p.closed.set p.count false
          touched := p.touched.set p.count false}.state) := by
  have hClosed : ∀ v ∈ (p.closed.map boolV).set p.count (boolV false),
      Ty.conforms Machines.ReviewPlan.reviewPlanMachine (fun _ => p.closed.length) (.scalar .bool) v = true := by
    intro v hv; rw [← List.map_set] at hv; obtain ⟨b, _, rfl⟩ := List.mem_map.mp hv; rfl
  have hTouched : ∀ v ∈ (p.touched.map boolV).set p.count (boolV false),
      Ty.conforms Machines.ReviewPlan.reviewPlanMachine (fun _ => p.closed.length) (.scalar .bool) v = true := by
    intro v hv; rw [← List.map_set] at hv; obtain ⟨b, _, rfl⟩ := List.mem_map.mp hv; rfl
  have hBound : p.count + 1 ≤ p.closed.length := room
  simp [planAppendCycle, step, find_append,
    Machines.ReviewPlan.appendEvent, Machines.ReviewPlan.appendFacts,
    Machines.ReviewPlan.boolArgs, Machines.ReviewPlan.allArgs,
    Machines.ReviewPlan.andE, Machines.ReviewPlan.orE, Machines.ReviewPlan.notE,
    Machines.ReviewPlan.f, Machines.ReviewPlan.a, Machines.ReviewPlan.lt,
    Machines.ReviewPlan.count, Machines.ReviewPlan.nat, Machines.ReviewPlan.ff,
    bindArgs, Ty.conforms, STy.conforms, boolV, natV, Plan.state, lookup, eval, evalCmp, natAdd,
    boolNot, boolOr, boolAnd, sealed, room, hBound, evalAssigns, arrPut, sameSize,
    fieldClosed, fieldTouched, fieldCount, fieldSealed, applyUpdates, List.map_set]
  exact ⟨_, ⟨hClosed, hTouched, rfl⟩, by simp [lookup]⟩

private theorem appended_member_covers_cycle_le (s : ReviewObligation.St)
    (le : s.cycFrom ≤ s.count) (roles : Nat → Bool) :
    ReviewObligation.cycMissing (ReviewObligation.addBatchS s true roles) = false := by
  simp only [ReviewObligation.cycMissing, ReviewObligation.addBatchS, ReviewObligation.anyFrom]
  have hMem : s.count ∈ indexRange s.cycFrom (s.count + 1) := by
    simp only [indexRange, List.mem_range']
    exact ⟨s.count - s.cycFrom, by omega, by omega⟩
  have hAny : (indexRange s.cycFrom (s.count + 1)).any (ReviewObligation.upd s.has s.count true) = true :=
    List.any_eq_true.mpr ⟨s.count, hMem, by simp [ReviewObligation.upd]⟩
  simp [hAny]

private theorem planRebind_refuses_false (p : Plan) (s : State) (cas exact : Bool)
    (bad : cas = false ∨ exact = false) :
    planRebind p s cas exact true = none := by
  have hFind : Machines.ReviewPlan.reviewPlanMachine.findEvent "rebind" = some Machines.ReviewPlan.rebindEvent := rfl
  cases cas <;> cases exact <;>
  · first
    | (simp at bad; done)
    | (cases hPl : lookup "planned" s with
      | none =>
        simp [planRebind, step, hFind, Machines.ReviewPlan.rebindEvent, Machines.ReviewPlan.boolArgs,
          Machines.ReviewPlan.allArgs, Machines.ReviewPlan.andE, Machines.ReviewPlan.f,
          Machines.ReviewPlan.a, bindArgs, Ty.conforms, STy.conforms, eval, hPl, boolV, boolAnd]
      | some v =>
        rcases v with ⟨(true | false) | _ | _⟩ | _ | _ | _ <;>
          simp [planRebind, step, hFind, Machines.ReviewPlan.rebindEvent, Machines.ReviewPlan.boolArgs,
            Machines.ReviewPlan.allArgs, Machines.ReviewPlan.andE, Machines.ReviewPlan.f,
            Machines.ReviewPlan.a, bindArgs, Ty.conforms, STy.conforms, eval, hPl, lookup, boolV, boolAnd])

theorem wrong_rebind_map_refused (p : Plan) (s : State) (cas : Bool)
    (proposed : List (Nat × String)) (pending : List CycleChange)
    (wrong : proposed ≠ expectedRebindMap pending) :
    planRebind p s cas (decide (proposed = expectedRebindMap pending)) true = none :=
  planRebind_refuses_false p s cas _ (Or.inr (decide_eq_false wrong))

theorem stale_plan_revision_refuses_rebind (p : Plan) (s : State) (exact : Bool)
    (expectedRev actualRev : Nat) (stale : expectedRev ≠ actualRev) :
    planRebind p s (decide (expectedRev = actualRev)) exact true = none :=
  planRebind_refuses_false p s _ exact (Or.inl (decide_eq_false stale))

theorem launcherless_active_cannot_reclaim (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (cycle' : Nat → String) (change : CycleChange)
    (launcherless : change.authority = .launcherlessActive) :
    ¬ JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pages pending)
                (.sealed plan completed sealedState source cycle' pubDeliveries rows pages (pending ++ [change])) := by
  intro h
  generalize hTarget : JointState.sealed plan completed sealedState source cycle' pubDeliveries rows pages (pending ++ [change]) = dst at h
  cases h with
  | reclaimMember c can _ _ _ _ _ =>
    injection hTarget with _ _ _ _ _ _ _ _ hList
    have hLast : change = c := by have := congrArg List.getLast? hList; simpa using this
    subst hLast; rw [launcherless] at can; simp [ExecutionAuthority.canReclaim] at can
  | rebindCycles =>
    injection hTarget with _ _ _ _ _ _ _ _ hList
    exact List.append_ne_nil_of_right_ne_nil _ (List.cons_ne_nil change []) hList
  | _ => cases hTarget

theorem unstopped_launcher_cannot_reclaim (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (cycle' : Nat → String) (change : CycleChange)
    (running : change.authority = .launcherBacked false) :
    ¬ JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pages pending)
                (.sealed plan completed sealedState source cycle' pubDeliveries rows pages (pending ++ [change])) := by
  intro h
  generalize hTarget : JointState.sealed plan completed sealedState source cycle' pubDeliveries rows pages (pending ++ [change]) = dst at h
  cases h with
  | reclaimMember c can _ _ _ _ _ =>
    injection hTarget with _ _ _ _ _ _ _ _ hList
    have hLast : change = c := by have := congrArg List.getLast? hList; simpa using this
    subst hLast; rw [running] at can; simp [ExecutionAuthority.canReclaim] at can
  | rebindCycles =>
    injection hTarget with _ _ _ _ _ _ _ _ hList
    exact List.append_ne_nil_of_right_ne_nil _ (List.cons_ne_nil change []) hList
  | _ => cases hTarget

theorem required_role_old_run_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (tip : ReviewConclusion.Node) (rs : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (tip :: rs))
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (role : ReviewCycle.Role) (hReq : role ∈ e.batch.required)
    (old : ReviewConclusion.Node) (hOld : old ∈ rs)
    (pickedOld : e.view.selected role = old.id) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies (tip :: rs) source cycle execs rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  intro h
  cases h with
  | finishRework _ _ basis _ _ reqConcl _ =>
    obtain ⟨n, hnMem, _, _, _, _, hSel, hCand, _⟩ := reqConcl role hReq
    rcases List.mem_cons.mp hnMem with rfl | hnOld
    · cases chainValid with
      | root => cases hOld
      | extend _ _ _ _ _ fresh _ _ => exact fresh old hOld (pickedOld.symm.trans hSel)
    · have hFalse := ReviewConclusion.old_conclusion_refused (role := n.role) (reason := basis) (passedAt := n.commit) chainValid hnOld
      exact Bool.false_ne_true (hFalse.symm.trans hCand)

theorem unrebound_reclaim_blocks_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (nonempty : pending ≠ []) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies chain source cycle execs rows pages pending)
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  intro h; cases h; exact nonempty rfl

theorem stale_entry_target_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (mismatch : e.batch.target ≠ active.head) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies chain source cycle execs rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  intro h
  cases h with
  | finishRework _ _ _ targetMatch _ _ _ => exact mismatch targetMatch

theorem unsettled_disposition_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (r : ReviewReworkProgress.Run) (hr : r ∈ active.runs)
    (unsettled : ∀ origID origCommit, origs r.id = some (origID, origCommit) →
      runConclusionReady (ledger active.board r.id) r origCommit false = false) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies chain source cycle execs rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  intro h
  cases h with
  | finishRework _ _ _ _ _ _ ledgersBound =>
    obtain ⟨origID, origCommit, hOrig, _, _, _, _, _, _, dispOK⟩ := ledgersBound r hr
    exact Bool.false_ne_true ((unsettled origID origCommit hOrig).symm.trans dispOK)

/-- An intermediate run `r ∈ active.runs` whose verified original is
`(origID, commitX)` cannot exit rework if a member's latest `fixed` disposition
names `fixCommit = commitX` (`equalFix` = `enumV 3`), even when a later run
passed on a different commit `commitY`. -/
theorem equal_fix_on_intermediate_run_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (r : ReviewReworkProgress.Run) (hr : r ∈ active.runs) (origID commitX : String)
    (hOrig : origs r.id = some (origID, commitX))
    (k : ReviewReworkProgress.Pair) (hk : k ∈ r.assigned)
    (rec : ReviewReworkProgress.Record)
    (hLatest : ReviewReworkProgress.latest (ledger active.board r.id) k = some rec)
    (hFixed : rec.status = .fixed) (hEqualFix : rec.evidence.fixCommit = commitX) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies chain source cycle execs rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  apply unsettled_disposition_cannot_finish_rework plan completed e rest active origs copies chain
    source cycle execs rows pages r hr
  intro id' reviewed hRev
  have hPair : (id', reviewed) = (origID, commitX) := Option.some.inj (hRev.symm.trans hOrig)
  have hEq : reviewed = commitX := congrArg Prod.snd hPair
  subst hEq
  apply Bool.eq_false_iff.mpr
  intro hAll
  have hK := List.all_eq_true.mp hAll k hk
  have hAct : ReviewConclusion.latestAction (ledger active.board r.id) k reviewed (r.gate k.finding) false =
      some [("action", enumV 3)] := by
    simp only [ReviewConclusion.latestAction, hLatest, bind, Option.bind]
    rw [ReviewConclusion.classify_spec]
    simp [hFixed, hEqualFix]; rfl
  rw [hAct] at hK
  simp [actionBlocksClose, enumV] at hK

theorem rebind_run_different_commit_refused
    (plan : Plan) (completed : List Slot) (remaining : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node) (source : SealWindow) (cycle : Nat → String)
    (execs : ReworkExecState) (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (n : ReviewConclusion.Node) (runAssign : ReviewReworkProgress.Run)
    (nextTable : ReviewCopyProgress.Table) (prev : String × String)
    (hBound : origs runAssign.id = some prev) (hDiff : prev ≠ (n.id, n.commit)) :
    ¬ JointStep (.rework plan completed remaining active origs copies chain source cycle execs rows pages pending)
                (.rework plan completed remaining {active with runs := runAssign :: active.runs}
                  (recordOriginal origs runAssign.id (n.id, n.commit))
                  (saveCopies copies runAssign.id nextTable)
                  (n :: chain) source cycle execs rows pages pending) := by
  intro h
  generalize hDst : JointState.rework plan completed remaining
      {active with runs := runAssign :: active.runs}
      (recordOriginal origs runAssign.id (n.id, n.commit))
      (saveCopies copies runAssign.id nextTable)
      (n :: chain) source cycle execs rows pages pending = dst at h
  cases h with
  | followupRun n' runAssign' _ _ _ _ _ _ _ consistent _ _ =>
    injection hDst.symm with _ _ _ hActive _ _ hChain _ _ _ _ _ _
    injection hChain with hNode _; subst hNode
    have hRunsEq := congrArg ReviewAdvanceRounds.Batch.runs hActive
    injection hRunsEq with hRunEq _; subst hRunEq
    exact hDiff (consistent prev hBound)
  | publishCopies | submitDisposition | advanceBatch | reclaimDuringRework | rebindDuringRework | publishReclaimedDelivery | refreshReworkMemberRevision =>
    injection hDst.symm with _ _ _ _ _ _ hChain _ _ _ _ _ _
    have hLen := congrArg List.length hChain; simp at hLen
  | _ => cases hDst

/-- Direct `JointStep` inversion: after reclaim clears `publishedDelivery id`
to `none`, no `refreshReworkMemberRevision` step can restore `review`/`Standing`
until `publishReclaimedDelivery` actually publishes under the new execution. -/
theorem unpub_reclaim_cannot_refresh
    (plan : Plan) (completed : List Slot) (remaining : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node) (source : SealWindow) (cycle : Nat → String)
    (execs : ReworkExecState) (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (id : Nat) (rec : PublishedDeliveryRecord) (reviewCopy : State)
    (noPub : execs.publishedDelivery id = none)
    (execChanged : execs.deliveredExec id ≠ rec.executionID) :
    ¬ JointStep (.rework plan completed remaining active origs copies chain source cycle execs rows pages pending)
                (.rework plan completed remaining active origs copies chain source cycle
                  {execs with deliveredExec := updateCycle execs.deliveredExec id rec.executionID, deliveredGen := updateNat execs.deliveredGen id rec.generation}
                  (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pages pending) := by
  intro h
  generalize hDst : JointState.rework plan completed remaining active origs copies chain source cycle
      {execs with deliveredExec := updateCycle execs.deliveredExec id rec.executionID, deliveredGen := updateNat execs.deliveredGen id rec.generation}
      (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pages pending = dst at h
  cases h with
  | refreshReworkMemberRevision id' rec' _ _ _ hasPub _ _ _ _ =>
    injection hDst.symm with _ _ _ _ _ _ _ _ _ hExecs _ _ _
    have hAtId := congrFun (congrArg ReworkExecState.deliveredExec hExecs) id
    simp only [updateCycle, ↓reduceIte] at hAtId
    by_cases hIdEq : id = id'
    · subst hIdEq; rw [noPub] at hasPub; cases hasPub
    · simp only [hIdEq, ↓reduceIte] at hAtId; exact execChanged hAtId
  | publishCopies | submitDisposition | advanceBatch | reclaimDuringRework | rebindDuringRework | publishReclaimedDelivery | followupRun =>
    injection hDst.symm with _ _ _ _ _ _ _ _ _ hExecs _ _ _
    have hAtId := congrFun (congrArg ReworkExecState.deliveredExec hExecs) id
    simp only [updateCycle, ↓reduceIte] at hAtId; exact execChanged hAtId
  | _ => cases hDst

theorem stale_generation_snapshot_cannot_refresh
    (plan : Plan) (completed : List Slot) (remaining : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node) (source : SealWindow) (cycle : Nat → String)
    (execs : ReworkExecState) (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (id : Nat) (rec : PublishedDeliveryRecord) (reviewCopy : State) (r : SourceRow)
    (hr : r ∈ rows) (sameID : r.version.id = id)
    (staleGen : rec.generation ≠ r.version.generation) (genChanged : execs.deliveredGen id ≠ rec.generation) :
    ¬ JointStep (.rework plan completed remaining active origs copies chain source cycle execs rows pages pending)
                (.rework plan completed remaining active origs copies chain source cycle
                  {execs with deliveredExec := updateCycle execs.deliveredExec id rec.executionID, deliveredGen := updateNat execs.deliveredGen id rec.generation}
                  (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pages pending) := by
  intro h
  generalize hDst : JointState.rework plan completed remaining active origs copies chain source cycle
      {execs with deliveredExec := updateCycle execs.deliveredExec id rec.executionID, deliveredGen := updateNat execs.deliveredGen id rec.generation}
      (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pages pending = dst at h
  cases h with
  | refreshReworkMemberRevision id' rec' _ _ _ _ _ _ matchesGen _ =>
    injection hDst.symm with _ _ _ _ _ _ _ _ _ hExecs _ _ _
    have hAtId := congrFun (congrArg ReworkExecState.deliveredGen hExecs) id
    simp only [updateNat, ↓reduceIte] at hAtId
    by_cases hIdEq : id = id'
    · subst hIdEq; simp only [↓reduceIte] at hAtId; exact staleGen (hAtId.symm.trans (matchesGen r hr sameID))
    · simp only [hIdEq, ↓reduceIte] at hAtId; exact genChanged hAtId
  | publishCopies | submitDisposition | advanceBatch | reclaimDuringRework | rebindDuringRework | publishReclaimedDelivery | followupRun =>
    injection hDst.symm with _ _ _ _ _ _ _ _ _ hExecs _ _ _
    have hAtId := congrFun (congrArg ReworkExecState.deliveredGen hExecs) id
    simp only [updateNat, ↓reduceIte] at hAtId; exact genChanged hAtId
  | _ => cases hDst

theorem wrong_execution_snapshot_cannot_refresh
    (plan : Plan) (completed : List Slot) (remaining : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node) (source : SealWindow) (cycle : Nat → String)
    (execs : ReworkExecState) (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (pending : List CycleChange) (id : Nat) (rec : PublishedDeliveryRecord) (reviewCopy : State)
    (wrongExec : rec.executionID ≠ execs.claimExec id) (execChanged : execs.deliveredExec id ≠ rec.executionID) :
    ¬ JointStep (.rework plan completed remaining active origs copies chain source cycle execs rows pages pending)
                (.rework plan completed remaining active origs copies chain source cycle
                  {execs with deliveredExec := updateCycle execs.deliveredExec id rec.executionID, deliveredGen := updateNat execs.deliveredGen id rec.generation}
                  (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pages pending) := by
  intro h
  generalize hDst : JointState.rework plan completed remaining active origs copies chain source cycle
      {execs with deliveredExec := updateCycle execs.deliveredExec id rec.executionID, deliveredGen := updateNat execs.deliveredGen id rec.generation}
      (applyReclaimedDelivery rows id (rec.publishedRevision + 1) (snapshotFromRecord rec reviewCopy)) pages pending = dst at h
  cases h with
  | refreshReworkMemberRevision id' rec' _ _ _ _ _ matchesExec _ _ =>
    injection hDst.symm with _ _ _ _ _ _ _ _ _ hExecs _ _ _
    have hAtId := congrFun (congrArg ReworkExecState.deliveredExec hExecs) id
    simp only [updateCycle, ↓reduceIte] at hAtId
    by_cases hIdEq : id = id'
    · subst hIdEq; simp only [↓reduceIte] at hAtId; exact wrongExec (hAtId.symm.trans matchesExec)
    · simp only [hIdEq, ↓reduceIte] at hAtId; exact execChanged hAtId
  | publishCopies | submitDisposition | advanceBatch | reclaimDuringRework | rebindDuringRework | publishReclaimedDelivery | followupRun =>
    injection hDst.symm with _ _ _ _ _ _ _ _ _ hExecs _ _ _
    have hAtId := congrFun (congrArg ReworkExecState.deliveredExec hExecs) id
    simp only [updateCycle, ↓reduceIte] at hAtId; exact execChanged hAtId
  | _ => cases hDst

/-- A prior run that reviewed `commitA` and received `fixed` dispositions at a
new commit `commitB ≠ commitA` is accepted by `runConclusionReady` against its
own reviewed commit `commitA` (`priorFix`/`ordinaryFix`), even when the new
batch head is `commitB`. -/
theorem prior_fix_to_new_head_ready
    (s : ReviewReworkProgress.Ledger) (r : ReviewReworkProgress.Run) (commitA commitB : String)
    (hDiff : commitB ≠ commitA)
    (allFixed : ∀ k ∈ r.assigned, ∃ rec, ReviewReworkProgress.latest s k = some rec ∧
      rec.status = .fixed ∧ rec.evidence.fixCommit = commitB) :
    runConclusionReady s r commitA false = true := by
  apply List.all_eq_true.mpr
  intro k hk
  obtain ⟨rec, hLatest, hFixed, hFixCommit⟩ := allFixed k hk
  have hEqFalse : (rec.evidence.fixCommit == commitA) = false := by
    rw [hFixCommit]; exact beq_false_of_ne hDiff
  have hAct : ReviewConclusion.latestAction s k commitA (r.gate k.finding) false =
      some [("action", enumV (if r.gate k.finding then 5 else 4))] := by
    simp only [ReviewConclusion.latestAction, hLatest, bind, Option.bind]
    rw [ReviewConclusion.classify_spec]
    cases hGate : r.gate k.finding <;> simp [hFixed, hEqFalse] <;> rfl
  rw [hAct]
  cases r.gate k.finding <;> decide

/-- Immediately after `reclaimDuringRework`, the reclaimed member's snapshot is
moved back to `working` (`column = 2`, `rgen = 0`), violating `Standing` until
the new execution publishes a delivery and moves back to `review`. -/
theorem reclaimed_working_member_not_standing
    (count : Nat) (w : SealWindow) (rows : List SourceRow) (id : Nat)
    (r : SourceRow) (hr : r ∈ advanceRowVersion rows id)
    (sameID : r.version.id = id) (d : DeliverySnapshot) (live : r.member = .inr d) :
    ¬ Standing count w r d := by
  intro hStand
  obtain ⟨orig, _, hEq⟩ := List.mem_map.mp hr
  split at hEq
  · subst hEq
    cases hOrig : orig.member with
    | inl _ => simp [hOrig] at live
    | inr d0 =>
      simp [hOrig] at live
      subst live
      have hCol := hStand.inReview
      simp [lookup, enumV] at hCol
  · rename_i hNe
    subst hEq
    exact hNe sameID

theorem confirmed_or_unverifiable_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (r : ReviewReworkProgress.Run) (hr : r ∈ active.runs)
    (k : ReviewReworkProgress.Pair) (hk : k ∈ r.assigned)
    (rec : ReviewReworkProgress.Record)
    (hLatest : ReviewReworkProgress.latest (ledger active.board r.id) k = some rec)
    (hOpen : rec.status = .confirmed ∨ rec.status = .unverifiable) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies chain source cycle execs rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  have hFalse : ∀ origID origCommit, origs r.id = some (origID, origCommit) →
      runConclusionReady (ledger active.board r.id) r origCommit false = false := by
    intro _ reviewed _
    apply Bool.eq_false_iff.mpr
    intro hAll
    have hK := List.all_eq_true.mp hAll k hk
    have hAct : ReviewConclusion.latestAction (ledger active.board r.id) k reviewed (r.gate k.finding) false =
        some [("action", enumV 1)] := by
      simp only [ReviewConclusion.latestAction, hLatest, bind, Option.bind]
      rw [ReviewConclusion.classify_spec]
      rcases hOpen with hS | hS <;> simp [hS] <;> rfl
    rw [hAct] at hK
    simp [actionBlocksClose, enumV] at hK
  exact unsettled_disposition_cannot_finish_rework plan completed e rest active origs copies chain
    source cycle execs rows pages r hr hFalse

/-- A non-mechanical `fixed` record for a must-fix finding on the selected
conclusion run classifies as `needsReview` (`enumV 7`) under the production
`ReviewConclusion.classify` kernel and blocks exiting rework into closure. -/
theorem nonmechanical_fix_on_conclusion_cannot_finish_rework
    (plan : Plan) (completed : List Slot) (e : ReviewBatchClosure.Entry) (rest : List Action)
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (chain : List ReviewConclusion.Node)
    (source : SealWindow) (cycle : Nat → String) (execs : ReworkExecState)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (role : ReviewCycle.Role) (hReq : role ∈ e.batch.required)
    (n : ReviewConclusion.Node) (r : ReviewReworkProgress.Run)
    (k : ReviewReworkProgress.Pair) (hk : k ∈ r.assigned)
    (rec : ReviewReworkProgress.Record)
    (selectedN : e.view.selected role = n.id)
    (boundRun : ∀ vr ∈ e.view.runs, vr.original.id = n.id → vr.assignment = some r)
    (sameCommit : ∀ n' ∈ chain, n'.id = n.id → n'.commit = n.commit)
    (hMust : r.gate k.finding = true)
    (hLatest : ReviewReworkProgress.latest (ledger active.board r.id) k = some rec)
    (hFixed : rec.status = .fixed) (hNonMech : rec.mechanical = "")
    (hDiffCommit : rec.evidence.fixCommit ≠ n.commit) :
    ¬ JointStep (.rework plan completed (Action.close e :: rest) active origs copies chain source cycle execs rows pages [])
                (.schedule plan completed (Action.close e :: rest) source cycle execs.publishedDelivery rows pages) := by
  intro h
  cases h with
  | finishRework _ _ _ _ _ reqConcl _ =>
    obtain ⟨n', hn'Mem, r', _, vr, hVrMem, hSel, _, _, _, hVrId, _, hVrAssign, _, _, hReady, _⟩ :=
      reqConcl role hReq
    have hIdEq : n'.id = n.id := hSel.symm.trans selectedN
    have hCommitEq : n'.commit = n.commit := sameCommit n' hn'Mem hIdEq
    have hRAssign : some r' = some r := hVrAssign.symm.trans (boundRun vr hVrMem (hVrId.trans hIdEq))
    injection hRAssign with hREq
    rw [hREq, hCommitEq] at hReady
    have hK := List.all_eq_true.mp hReady k hk
    have hEqFalse : (rec.evidence.fixCommit == n.commit) = false := beq_false_of_ne hDiffCommit
    have hMechFalse : (rec.mechanical != "") = false := by simp [hNonMech]
    have hAct : ReviewConclusion.latestAction (ledger active.board r.id) k n.commit (r.gate k.finding) true =
        some [("action", enumV 7)] := by
      simp only [ReviewConclusion.latestAction, hLatest, bind, Option.bind]
      rw [ReviewConclusion.classify_spec]
      simp [hFixed, hMust, hEqFalse, hMechFalse]; rfl
    rw [hAct] at hK
    simp [actionBlocksClose, enumV] at hK

/-- Mid-rework member reclaim, CAS + exact-set cycle rebind, new-execution
delivery publication (`publishReclaimedDelivery`), and return to `review`
(`refreshReworkMemberRevision` projecting `DeliverySnapshot` from the published
record): starting from pre-reclaim `rows` (at revision `R`, generation `G`) and
an open rework batch, `reclaimDuringRework` advances `change.member` to
`(R + 1, G + 1)`, clears `publishedDelivery`, and moves its snapshot to `working`,
both a stale plan revision and a wrong cycle map are refused by `planRebind`,
`rebindDuringRework` advances `planRevision` by 1, `publishReclaimedDelivery`
publishes under `change.newExecutionID` at `(R + 2, G + 1)`,
`refreshReworkMemberRevision` consumes that record and moves back to `review` at
`(R + 3, G + 1)` with `snapshotFromRecord`, and arbitrary per-round rework
advances (`rounds`, registering each round's verified originals dynamically),
follow-up review, batch closure, sealing, and direct/paged delivery complete
preserving initial intent. -/
private def reclaimedPubRecord (change : CycleChange) (memberRow : SourceRow) (delivCommit : String) :
    PublishedDeliveryRecord :=
  ⟨change.member, change.newExecutionID, memberRow.version.generation + 1, memberRow.version.revision + 2, delivCommit⟩

theorem rework_mid_reclaim_can_finish
    (active : ReviewAdvanceRounds.Batch) (origs : Nat → Option (String × String)) (copies : Copies)
    (change : CycleChange) (staleRev : Nat) (delivCommit : String) (reviewCopy : State)
    (memberRow : SourceRow) (wrongMap : List (Nat × String))
    (memberRowIn : memberRow ∈ rows) (memberRowID : memberRow.version.id = change.member)
    (uniqueMemberRow : ∀ r ∈ rows, r.version.id = change.member → r = memberRow)
    (nonemptyDelivCommit : delivCommit ≠ "")
    (can : change.authority.canReclaim = true)
    (listed : change.member ∈ source.memberIDs)
    (included : source.excluded change.member = false)
    (staleDiffers : staleRev ≠ active.planRevision)
    (wrongDiffers : wrongMap ≠ expectedRebindMap [change])
    (members : List String) (slot : Nat)
    (rounds : List (Correction × List (ReviewReworkProgress.Run × ReviewConclusion.Node)))
    (headNode : ReviewConclusion.Node) (olderNodes : List ReviewConclusion.Node)
    (chainValid : ReviewConclusion.Chain (headNode :: olderNodes))
    (last : slot + 1 = active.plan.count) (limit : active.plan.count ≤ active.plan.closed.length)
    (sizes : active.plan.touched.length = active.plan.closed.length)
    (unclosed : active.plan.closed[slot]? = some false)
    (revRoom : active.revision + (rounds.map Prod.fst).length < 2^64)
    (planRoom : active.planRevision + 1 + (rounds.map Prod.fst).length < 2^64)
    (cardRoom : ∀ task, active.board.revision task + writeBudget task active.runs (rounds.map Prod.fst) < 2^64)
    (aligned : active.planTarget = active.head)
    (available : ReviewAdvanceRounds.Available members active.head active.runs (rounds.map Prod.fst))
    (priorAuthors : ReviewAdvanceRounds.Historical {active with planRevision := active.planRevision + 1} (rounds.map Prod.fst))
    (roundsOK : roundOriginalsValid origs rounds)
    (readback : ReviewAdvanceEvidence.readTargets members active.head active.changes = some targets)
    (followup : ReviewConclusion.Node) (followupAssign : ReviewReworkProgress.Run)
    (followupOK : ∀ prev, recordRoundOriginals origs rounds followupAssign.id = some prev →
      prev = (followup.id, followup.commit))
    (excludedName : String → Bool) (basis : String)
    (named : followup.id ≠ "") (fresh : ∀ old ∈ headNode :: olderNodes, old.id ≠ followup.id)
    (link : followup.previous = headNode.id ∧ followup.reviewed = headNode.commit)
    (prevCommit : headNode.commit ≠ "")
    (binding : followup.batch = headNode.batch ∧ followup.role = headNode.role ∧
      followup.reviewer = headNode.reviewer ∧ followup.base = headNode.base)
    (followupCommit : followup.commit = match (rounds.map Prod.fst).getLast? with | some c => c.change.target | none => active.head)
    (followupValidCommit : ReviewAdvanceEvidence.validCommit followup.commit = true)
    (followupPass : followup.success = true)
    (basisOK : ReviewAdvanceEvidence.nonblank basis = true)
    (rosterOK : runMembers followup.taskIDs members excludedName = true)
    (uniqueTasks : followup.taskIDs.Nodup) (nonemptyTasks : followup.taskIDs ≠ [])
    (parentCopies : ReviewCopyProgress.Table) (oldNonempty : headNode.taskIDs ≠ [])
    (parentSettled : ∀ id ∈ headNode.taskIDs, completeCopy (ReviewRun.enc (parentCopies id)) = true)
    (copyObs : String → ReviewCopyProgress.Observation)
    (copyReady : ∀ id ∈ followup.taskIDs, ReviewCopyProgress.Ready finalized (copyObs id))
    (e : ReviewBatchClosure.Entry) (rest : List Action)
    (entryTarget : e.batch.target = match (rounds.map Prod.fst).getLast? with | some c => c.change.target | none => active.head)
    (entryRev : e.batch.revision = active.revision + (rounds.map Prod.fst).length)
    (entrySelectsAll : ∀ role ∈ e.batch.required, e.view.selected role = followup.id)
    (entryFollowupRun : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot {active with planRevision := active.planRevision + 1} (rounds.map Prod.fst) finalActive →
      ∃ vr ∈ e.view.runs, vr.original.id = followup.id ∧ vr.original.successful = true ∧
        vr.assignment = some followupAssign ∧ vr.ledger = ledger finalActive.board followupAssign.id ∧
        vr.readable = true ∧
        runConclusionReady (ledger finalActive.board followupAssign.id) followupAssign followup.commit true = true ∧
        runConclusionReady (ledger finalActive.board followupAssign.id) followupAssign followup.commit false = true)
    (entryLedgers : ∀ finalActive : ReviewAdvanceRounds.Batch,
      ReviewAdvanceRounds.Steps members slot {active with planRevision := active.planRevision + 1} (rounds.map Prod.fst) finalActive →
      ∀ r ∈ finalActive.runs,
        ∃ origID origCommit : String,
          recordOriginal (recordRoundOriginals origs rounds) followupAssign.id (followup.id, followup.commit) r.id =
            some (origID, origCommit) ∧
        ∃ vr ∈ e.view.runs,
          vr.original.id = origID ∧
          vr.assignment = some r ∧
          vr.ledger = ledger finalActive.board r.id ∧ vr.readable = true ∧
          runConclusionReady (ledger finalActive.board r.id) r origCommit false = true)
    (cycle : Nat → String) (execs : ReworkExecState)
    (history : ReviewBatchSchedule.History source.excluded rs)
    (inputs : ReviewBatchSchedule.Inputs source.excluded rs (Action.close e :: rest))
    (p : Plan) (count : p.count = rs.length + (Action.close e :: rest).length) (nonempty : 0 < p.count)
    (slots : p.closed = ReviewBatchSchedule.layout rs (Action.close e :: rest).length)
    (representable : p.closed.length < 2^32)
    (debts : ∀ s ∈ order rs (Action.close e :: rest), ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (ready : p.sealed = false → CanSeal (recordedWindow (rebindMembers source [change])
      (order rs (Action.close e :: rest)) (updateCycle cycle change.member change.newCycle)))
    (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget source (order rs (Action.close e :: rest)) = some o.target)
    (roster : (applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy)).map
      (fun r => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      o.revision r.version.id = r.version.revision ∧ o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
      change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy),
      ∀ d, r.member = .inr d →
      Standing p.count (recordedWindow (rebindMembers source [change])
        (order rs (Action.close e :: rest)) (updateCycle cycle change.member change.newCycle)) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch
      (updateOpt (updateOpt execs.publishedDelivery change.member none) change.member
        (some (reclaimedPubRecord change memberRow delivCommit))) pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      (applyReclaimedDelivery (bumpRowRevision (advanceRowVersion rows change.member) change.member)
        change.member (memberRow.version.revision + 3) (snapshotFromRecord (reclaimedPubRecord change memberRow delivCommit) reviewCopy)).map
        fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    planRebind p p.state (decide (staleRev = active.planRevision)) true true = none ∧
    planRebind p p.state true (decide (wrongMap = expectedRebindMap [change])) true = none ∧
    ∃ t, Path JointStep
        (.rework p rs (Action.close e :: rest) active origs copies (headNode :: olderNodes) source cycle execs rows pages []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  refine ⟨stale_plan_revision_refuses_rebind p p.state true staleRev active.planRevision staleDiffers,
    wrong_rebind_map_refused p p.state true wrongMap [change] wrongDiffers, ?_⟩
  let letRec : PublishedDeliveryRecord := reclaimedPubRecord change memberRow delivCommit
  let nextCycle := updateCycle cycle change.member change.newCycle
  let reclExecs : ReworkExecState :=
    {execs with
      claimExec := updateCycle execs.claimExec change.member change.newExecutionID
      publishedDelivery := updateOpt execs.publishedDelivery change.member none}
  let pubExecs : ReworkExecState :=
    {reclExecs with publishedDelivery := updateOpt reclExecs.publishedDelivery change.member (some letRec)}
  let finalExecs : ReworkExecState :=
    {pubExecs with
      deliveredExec := updateCycle pubExecs.deliveredExec change.member letRec.executionID
      deliveredGen := updateNat pubExecs.deliveredGen change.member letRec.generation}
  let nextSource := rebindMembers source [change]
  let reclaimedRows := advanceRowVersion rows change.member
  let pubRows := bumpRowRevision reclaimedRows change.member
  let finalRows := applyReclaimedDelivery pubRows change.member (memberRow.version.revision + 3) (snapshotFromRecord letRec reviewCopy)
  let nextActive := {active with planRevision := active.planRevision + 1}
  have hGoals : finalRows.map SourceRow.goal = rows.map SourceRow.goal :=
    (applyReclaimedDelivery_goals pubRows change.member _ _).trans
      ((bumpRowRevision_goals reclaimedRows change.member).trans (advanceRowVersion_goals rows change.member))
  have hWritable : ReviewAdvanceEvidence.revisionWritable active.planRevision = true := by
    rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]
    exact decide_eq_true (by omega)
  have sRecl : JointStep
      (.rework p rs (Action.close e :: rest) active origs copies (headNode :: olderNodes) source cycle execs rows pages [])
      (.rework p rs (Action.close e :: rest) active origs copies (headNode :: olderNodes) source nextCycle reclExecs reclaimedRows pages [change]) :=
    .reclaimDuringRework change can listed included (by simp)
  have sReb : JointStep
      (.rework p rs (Action.close e :: rest) active origs copies (headNode :: olderNodes) source nextCycle reclExecs reclaimedRows pages [change])
      (.rework p rs (Action.close e :: rest) nextActive origs copies (headNode :: olderNodes) nextSource nextCycle reclExecs reclaimedRows pages []) :=
    .rebindDuringRework active.planRevision (expectedRebindMap [change]) (by simp) hWritable
      (by simpa using plan_rebind_open p)
  have sameExcl : nextSource.excluded = source.excluded := rfl
  have samePeers : nextSource.peers = source.peers := rfl
  let reclaimedRow : SourceRow :=
    {memberRow with
      version := {memberRow.version with revision := memberRow.version.revision + 1, generation := memberRow.version.generation + 1}
      member := memberRow.member.map id fun d => {d with lifecycle := [("column", enumV 2)], publication := [("rgen", natV 0)]}}
  have hReclRowIn : reclaimedRow ∈ reclaimedRows := by
    apply List.mem_map.mpr
    exact ⟨memberRow, memberRowIn, by simp [reclaimedRow, memberRowID]⟩
  have hReclRowID : reclaimedRow.version.id = change.member := memberRowID
  have sPub : JointStep
      (.rework p rs (Action.close e :: rest) nextActive origs copies (headNode :: olderNodes) nextSource nextCycle reclExecs reclaimedRows pages [])
      (.rework p rs (Action.close e :: rest) nextActive origs copies (headNode :: olderNodes) nextSource nextCycle pubExecs pubRows pages []) := by
    have hExecEq : reclExecs.claimExec change.member = change.newExecutionID := by simp [reclExecs, updateCycle]
    have hRecEq : (⟨change.member, reclExecs.claimExec change.member, reclaimedRow.version.generation,
        reclaimedRow.version.revision + 1, delivCommit⟩ : PublishedDeliveryRecord) = letRec := by
      simp [letRec, reclaimedPubRecord, reclaimedRow, hExecEq]
    have step := JointStep.publishReclaimedDelivery (plan := p) (completed := rs)
      (remaining := Action.close e :: rest) (active := nextActive) (origs := origs)
      (copies := copies) (chain := headNode :: olderNodes) (source := nextSource)
      (cycle := nextCycle) (execs := reclExecs) (rows := reclaimedRows) (pages := pages) (pending := [])
      change.member delivCommit reclaimedRow listed (by simpa [sameExcl] using included)
      hReclRowIn hReclRowID nonemptyDelivCommit
    simpa [pubExecs, pubRows, hRecEq] using step
  have hPubMatchesGen : ∀ r ∈ pubRows, r.version.id = change.member → letRec.generation = r.version.generation := by
    intro r hr hId
    obtain ⟨r1, hr1, rfl⟩ := List.mem_map.mp hr
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr1
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [letRec, reclaimedPubRecord, h0]
    · simp [h0] at hId
  have hPubMatchesRev : ∀ r ∈ pubRows, r.version.id = change.member → r.version.revision = letRec.publishedRevision := by
    intro r hr hId
    obtain ⟨r1, hr1, rfl⟩ := List.mem_map.mp hr
    obtain ⟨r0, hr0, rfl⟩ := List.mem_map.mp hr1
    by_cases h0 : r0.version.id = change.member
    · have hEq := uniqueMemberRow r0 hr0 h0; subst hEq; simp [letRec, reclaimedPubRecord, h0]
    · simp [h0] at hId
  have sRefr : JointStep
      (.rework p rs (Action.close e :: rest) nextActive origs copies (headNode :: olderNodes) nextSource nextCycle pubExecs pubRows pages [])
      (.rework p rs (Action.close e :: rest) nextActive origs copies (headNode :: olderNodes) nextSource nextCycle finalExecs finalRows pages []) :=
    .refreshReworkMemberRevision change.member letRec reviewCopy listed
      (by simpa [sameExcl] using included) (by simp [pubExecs, updateOpt]) rfl
      (by simp [pubExecs, reclExecs, updateCycle, letRec, reclaimedPubRecord]) hPubMatchesGen hPubMatchesRev
  obtain ⟨term, tailPath, out⟩ := rework_prefix_can_finish members slot rounds nextActive origs copies headNode olderNodes
    chainValid last limit sizes unclosed revRoom planRoom cardRoom aligned available priorAuthors roundsOK readback
    followup followupAssign followupOK excludedName basis named fresh link prevCommit binding followupCommit followupValidCommit
    followupPass basisOK rosterOK uniqueTasks nonemptyTasks parentCopies oldNonempty parentSettled copyObs
    copyReady e rest entryTarget entryRev entrySelectsAll entryFollowupRun entryLedgers nextSource nextCycle finalExecs
    (sameExcl ▸ history) (sameExcl ▸ inputs) p count nonempty slots representable (sameExcl ▸ debts) ready
    finalRows pages o header actor headerCommit (by simpa [effectiveTarget, sameExcl] using target)
    (samePeers ▸ roster) versions (by simpa [sameExcl] using withdrawn) memberStanding
    (by simpa [hGoals] using live) publishedOK frozen ordered
  exact ⟨term, .cons sRecl (.cons sReb (.cons sPub (.cons sRefr tailPath))), by simpa [hGoals] using out⟩

/-- For ANY finite number of previously closed batches (`p.count`), when two
distinct members `c1, c2` reclaim on a sealed plan, ONE exact-set `rebindCycles`
sets `cycMissing = true` for both; appending and closing a cycle batch covering
ONLY `c1.member` discharges `c1.member` while keeping `c2.member`'s `cycMissing = true`;
then appending and closing a second cycle batch covering `c2.member` discharges
`c2.member` and completes delivery (direct or paged) preserving user intent. -/
theorem multi_member_reclaim_partial_cycle_batches_can_finish
    (p : Plan) (completed : List Slot) (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (c1 c2 : CycleChange) (next1 next2 : Action) (roles1 roles2 : Nat → Bool)
    (distinct : c1.member ≠ c2.member)
    (sealed : p.sealed = true)
    (countEq : p.count = completed.length)
    (closedLayout : p.closed = ReviewBatchSchedule.layout completed 0)
    (sameSize : p.touched.length = p.closed.length)
    (representable : p.closed.length + 2 < 2^32)
    (can1 : c1.authority.canReclaim = true) (can2 : c2.authority.canReclaim = true)
    (listed1 : c1.member ∈ source.memberIDs) (listed2 : c2.member ∈ source.memberIDs)
    (inc1 : source.excluded c1.member = false) (inc2 : source.excluded c2.member = false)
    (wAssigned1 : ReviewObligation.assignedS ((recordedWindow source completed.reverse cycle).member c1.member) = true)
    (wAssigned2 : ReviewObligation.assignedS ((recordedWindow source completed.reverse (updateCycle cycle c1.member c1.newCycle)).member c2.member) = true)
    (sAssigned1 : ReviewObligation.assignedS (source.member c1.member) = true)
    (sAssigned2 : ReviewObligation.assignedS (source.member c2.member) = true)
    (wClosed1 : ∀ i < p.count,
      ((recordedWindow source completed.reverse cycle).member c1.member).has i = true →
      p.closed[i]? = some true)
    (wClosed2 : ∀ i < p.count,
      ((recordedWindow source completed.reverse (updateCycle cycle c1.member c1.newCycle)).member c2.member).has i = true →
      p.closed[i]? = some true)
    (sClosed1 : ∀ i < (source.member c1.member).count,
      (source.member c1.member).has i = true → (source.member c1.member).closed i = true)
    (sClosed2 : ∀ i < (source.member c2.member).count,
      (source.member c2.member).has i = true → (source.member c2.member).closed i = true)
    (named1 : c1.member ∈ next1.slot.batch.members)
    (omits2 : c2.member ∉ next1.slot.batch.members)
    (named2 : c2.member ∈ next2.slot.batch.members)
    (history : ReviewBatchSchedule.History source.excluded completed)
    (inputs1 : ReviewBatchSchedule.Inputs source.excluded completed [next1])
    (inputs2 : ReviewBatchSchedule.Inputs source.excluded (next1.slot :: completed) [next2])
    (debts : ∀ s ∈ order (next1.slot :: completed) [next2], ReviewBatchSchedule.WithdrawalsSettled source.excluded s)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (target : effectiveTarget source (order (next1.slot :: completed) [next2]) = some o.target)
    (roster : rows.map (fun (r : SourceRow) => r.version.id) = source.peers.map Peer.id)
    (versions : ∀ r ∈ rows, o.revision r.version.id = r.version.revision ∧
      o.generation r.version.id = r.version.generation)
    (withdrawn : ∀ r ∈ rows, ∀ c, r.member = .inl c → source.excluded r.version.id = true)
    (memberStanding : ∀ r ∈ rows, ∀ d, r.member = .inr d →
      Standing (p.count + 2)
        (recordedWindow
          (addBatchMembers (addBatchMembers (rebindMembers source [c1, c2]) next1.slot.batch.members roles1)
            next2.slot.batch.members roles2)
          (order (next1.slot :: completed) [next2])
          (updateCycle (updateCycle cycle c1.member c1.newCycle) c2.member c2.newCycle)) r d)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    let rebound := rebindMembers source [c1, c2]
    let afterBatch1 := addBatchMembers rebound next1.slot.batch.members roles1
    let afterBatch2 := addBatchMembers afterBatch1 next2.slot.batch.members roles2
    ReviewObligation.cycMissing (rebound.member c1.member) = true ∧
    ReviewObligation.cycMissing (rebound.member c2.member) = true ∧
    ReviewObligation.cycMissing (afterBatch1.member c1.member) = false ∧
    ReviewObligation.cycMissing (afterBatch1.member c2.member) = true ∧
    ReviewObligation.cycMissing (afterBatch2.member c2.member) = false ∧
    ∃ t, Path JointStep (.sealed p completed p.state source cycle pubDeliveries rows pages []) t ∧
      outcomes t = some (rows.map SourceRow.goal) := by
  intro rebound afterBatch1 afterBatch2
  have ne21 : c2.member ≠ c1.member := distinct.symm
  obtain ⟨floor1, owed1⟩ := ReviewReclaimCycle.rebound_floor (source.member c1.member) sAssigned1 sClosed1
  obtain ⟨floor2, owed2⟩ := ReviewReclaimCycle.rebound_floor (source.member c2.member) sAssigned2 sClosed2
  have hReb1 : rebound.member c1.member = ReviewObligation.rebindS (source.member c1.member) := by
    simp [rebound, rebindMembers, updateMember, distinct]
  have hReb2 : rebound.member c2.member = ReviewObligation.rebindS (source.member c2.member) := by
    simp [rebound, rebindMembers, updateMember, ne21]
  have hOwed1 : ReviewObligation.cycMissing (rebound.member c1.member) = true := by rw [hReb1]; exact owed1
  have hOwed2 : ReviewObligation.cycMissing (rebound.member c2.member) = true := by rw [hReb2]; exact owed2
  have hDisch1 : ReviewObligation.cycMissing (afterBatch1.member c1.member) = false := by
    have := ReviewReclaimCycle.appended_member_covers_cycle (rebound.member c1.member)
      (by rw [hReb1]; simpa [ReviewObligation.rebindS] using floor1) roles1
    simpa [afterBatch1, addBatchMembers, named1] using this
  have hStill2 : ReviewObligation.cycMissing (afterBatch1.member c2.member) = true := by
    have hNeed2 : (rebound.member c2.member).cycNeed = true := by
      rw [hReb2]; simp [ReviewObligation.rebindS, sAssigned2]
    have hFloor2 : (rebound.member c2.member).cycFrom = (rebound.member c2.member).count := by
      rw [hReb2]; simpa [ReviewObligation.rebindS] using floor2
    have := ReviewReclaimCycle.other_member_still_owes (rebound.member c2.member) hFloor2 hNeed2 roles1
    simpa [afterBatch1, addBatchMembers, omits2] using this
  have hDisch2 : ReviewObligation.cycMissing (afterBatch2.member c2.member) = false := by
    have hFloor2After : (afterBatch1.member c2.member).cycFrom ≤ (afterBatch1.member c2.member).count := by
      have hF : (rebound.member c2.member).cycFrom = (rebound.member c2.member).count := by
        rw [hReb2]; simpa [ReviewObligation.rebindS] using floor2
      simp only [afterBatch1, addBatchMembers, omits2, decide_false, ReviewObligation.addBatchS, hF]
      exact Nat.le_succ _
    have := appended_member_covers_cycle_le (afterBatch1.member c2.member) hFloor2After roles2
    simpa [afterBatch2, addBatchMembers, named2] using this
  refine ⟨hOwed1, hOwed2, hDisch1, hStill2, hDisch2, ?_⟩
  let cyc1 := updateCycle cycle c1.member c1.newCycle
  let cyc2 := updateCycle cyc1 c2.member c2.newCycle
  have sRecl1 : JointStep (.sealed p completed p.state source cycle pubDeliveries rows pages [])
      (.sealed p completed p.state source cyc1 pubDeliveries rows pages [c1]) :=
    .reclaimMember c1 can1 listed1 inc1 (by simp) wAssigned1 wClosed1
  have sRecl2 : JointStep (.sealed p completed p.state source cyc1 pubDeliveries rows pages [c1])
      (.sealed p completed p.state source cyc2 pubDeliveries rows pages [c1, c2]) :=
    .reclaimMember c2 can2 listed2 inc2 (by simp [ne21]) wAssigned2 wClosed2
  have sRebind : JointStep (.sealed p completed p.state source cyc2 pubDeliveries rows pages [c1, c2])
      (.sealed p completed p.state rebound cyc2 pubDeliveries rows pages []) :=
    .rebindCycles (expectedRebindMap [c1, c2]) (by simp) (by simpa using plan_rebind_open p)
  have room1 : p.count < p.closed.length := by simp [closedLayout, ReviewBatchSchedule.layout, countEq]
  let p1 : Plan := {p with
    count := p.count + 1
    closed := p.closed.set p.count false ++ [false]
    touched := p.touched.set p.count false ++ [false]}
  have sApp1 : JointStep (.sealed p completed p.state rebound cyc2 pubDeliveries rows pages [])
      (.schedule p1 completed [next1] afterBatch1 cyc2 pubDeliveries rows pages) :=
    .appendCycleBatch c1.member next1 _ roles1 listed1 inc1 hOwed1 room1 named1
      (by rw [hOwed1]; exact plan_append_cycle_sealed p sealed room1 sameSize)
  have sameExcl1 : afterBatch1.excluded = source.excluded := rfl
  have layout1 : p1.closed = ReviewBatchSchedule.layout completed 1 := by
    simp [p1, closedLayout, ReviewBatchSchedule.layout, countEq, List.set_append_right]
  obtain ⟨p1Done, steps1, p1Sealed, p1Count, p1Closed, hist1⟩ :=
    ReviewBatchSchedule.complete (sameExcl1 ▸ history) (sameExcl1 ▸ inputs1) p1
      (by simp [p1, countEq]) layout1
  have pSched1 : Path JointStep (.schedule p1 completed [next1] afterBatch1 cyc2 pubDeliveries rows pages)
      (.schedule p1Done (next1.slot :: completed) [] afterBatch1 cyc2 pubDeliveries rows pages) := by
    simpa [order] using lift_schedule afterBatch1 cyc2 pubDeliveries rows pages steps1
  have p1SealedTrue : p1Done.sealed = true := by simpa [p1, sealed] using p1Sealed
  have sSeal1 : JointStep (.schedule p1Done (next1.slot :: completed) [] afterBatch1 cyc2 pubDeliveries rows pages)
      (.sealed p1Done (next1.slot :: completed) p1Done.state afterBatch1 cyc2 pubDeliveries rows pages []) :=
    .sealPlan p1Done.state (by simp [finishSeal, p1SealedTrue])
  have room2 : p1Done.count < p1Done.closed.length := by
    simp [p1Closed, p1Count, p1, countEq, order]
  have sameSize1 : p1Done.touched.length = p1Done.closed.length := by
    cases steps1 with
    | cons _ tail =>
      cases tail
      simp [Action.after, mark, p1]
      split <;> simp [sameSize]
  let p2 : Plan := {p1Done with
    count := p1Done.count + 1
    closed := p1Done.closed.set p1Done.count false ++ [false]
    touched := p1Done.touched.set p1Done.count false ++ [false]}
  have sApp2 : JointStep (.sealed p1Done (next1.slot :: completed) p1Done.state afterBatch1 cyc2 pubDeliveries rows pages [])
      (.schedule p2 (next1.slot :: completed) [next2] afterBatch2 cyc2 pubDeliveries rows pages) :=
    .appendCycleBatch c2.member next2 _ roles2 listed2 inc2 hStill2 room2 named2
      (by rw [hStill2]; exact plan_append_cycle_sealed p1Done p1SealedTrue room2 sameSize1)
  have p2Count : p2.count = (next1.slot :: completed).length + [next2].length := by
    simp [p2, p1Count, p1, countEq]
  have p2Layout : p2.closed = ReviewBatchSchedule.layout (next1.slot :: completed) 1 := by
    have hLen : p1Done.count = (order completed [next1]).length := by simp [p1Count, p1, countEq, order]
    have hRev : (next1.slot :: completed).reverse = order completed [next1] := by simp [order]
    simp [p2, p1Closed, ReviewBatchSchedule.layout, hLen, hRev, List.set_append_right]
  have p2Rep : p2.closed.length < 2^32 := by
    have hL : p2.closed.length = p.closed.length + 2 := by
      simp [p2Layout, closedLayout, ReviewBatchSchedule.layout]
    omega
  have sameExcl2 : afterBatch2.excluded = source.excluded := rfl
  have samePeers2 : afterBatch2.peers = source.peers := rfl
  have p2CountEq : p2.count = p.count + 2 := by simp [p2, p1Count, p1, countEq]
  have hist1' : ReviewBatchSchedule.History afterBatch2.excluded (next1.slot :: completed) := by
    simpa [sameExcl2, order] using hist1
  obtain ⟨term, tailPath, out⟩ := schedule_prefix_can_finish afterBatch2 cyc2 pubDeliveries
    hist1' (sameExcl2 ▸ inputs2) p2 p2Count (by omega) p2Layout p2Rep
    (sameExcl2 ▸ debts) (fun h => by simp [p2, p1SealedTrue] at h)
    rows pages o header actor headerCommit (by simpa [effectiveTarget, sameExcl2] using target)
    (samePeers2 ▸ roster) versions (by simpa [sameExcl2] using withdrawn)
    (by simpa [p2CountEq] using memberStanding) live publishedOK frozen ordered
  exact ⟨term, .cons sRecl1 (.cons sRecl2 (.cons sRebind (.cons sApp1 (pSched1.append (.cons sSeal1 (.cons sApp2 tailPath)))))), out⟩

/-- Business review batches and network `RosterAssembly` upload pages vary
independently: rosters of `≤ 256` members reserve directly, while rosters of
`> 256` members enter `pagedUpload` bound to the semantic `UploadRequest` and
re-verify reassembled request, actor, and live versions at `claimPagedUpload`. -/
theorem batches_independent_of_roster_pages
    (plan : Plan) (completed : List Slot) (sealedState : State)
    (source : SealWindow) (cycle : Nat → String)
    (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (rows : List SourceRow) (pages : List DeliveryUploadPage)
    (o : ReviewedDelivery.Observation) (header : UploadHeader) (actor : UploadActor)
    (headerCommit : header.commit = o.target)
    (reserved : ReviewedDelivery.reserve plan sealedState
      (recordedWindow source completed.reverse cycle) o completed.reverse rows =
      GroupPushRecovery.record .reserved)
    (live : 0 < (rows.map SourceRow.goal).count .deliver)
    (publishedOK : publishedPagesMatch pubDeliveries pages)
    (frozen : pages.flatMap (fun page => page.members.map fun m => (m.version, m.goal)) =
      rows.map fun r => (r.version, r.goal))
    (ordered : DeliveryOrdered pages) :
    (WorkflowProgress.fits (rows.map SourceRow.goal) →
      ∃ t, JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pages [])
            (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) ∧
        Path JointStep (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) t ∧
        outcomes t = some (rows.map SourceRow.goal)) ∧
    (¬ WorkflowProgress.fits (rows.map SourceRow.goal) →
      let uReq : UploadRequest := reassembleRequest header actor pages
      ∃ t, JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pages [])
            (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor [] pages true) ∧
        Path JointStep (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor [] pages true) t ∧
        outcomes t = some (rows.map SourceRow.goal)) := by
  obtain ⟨term, delivPath, termOut⟩ := WorkflowProgress.transfer_can_finish (rows.map SourceRow.goal)
  refine ⟨fun small => ?_, fun large => ?_⟩
  · exact ⟨.delivery term, .reserveDirect o small publishedOK reserved live, lift_delivery delivPath, termOut⟩
  · intro uReq
    have hVersions : pages.flatMap (fun p => p.members.map DeliveredMember.version) = rows.map SourceRow.version := by
      have h := congrArg (List.map Prod.fst) frozen
      simpa [List.map_flatMap, List.map_map, Function.comp_def] using h
    have sameRoster : RosterAssembly.sameMembers
        (pages.flatMap (fun p => p.members.map DeliveredMember.version)) (rows.map SourceRow.version) = true :=
      (RosterAssembly.same_members_iff _ _).mpr hVersions
    have nonempty : pages ≠ [] := by
      intro hEmpty; subst hEmpty
      have hRowsNil : rows = [] := by cases rows with | nil => rfl | cons _ _ => simp at frozen
      subst hRowsNil; simp at live
    have snapOK : RosterAssembly.acceptsSnapshot true (!pages.isEmpty) true
        (decide (reassembleRequest header actor pages = uReq))
        (decide (actor = uReq.actor))
        (pages.flatMap (fun p => p.members.map DeliveredMember.version)) (rows.map SourceRow.version) = true := by
      simp [RosterAssembly.acceptsSnapshot, RosterAssembly.complete_claim, nonempty, sameRoster, uReq, reassembleRequest]
    have ticket : RosterAssembly.freshClaim true = true := by decide
    have pStart : JointStep (.sealed plan completed sealedState source cycle pubDeliveries rows pages [])
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor [] pages true) :=
      .startPagedUpload header actor large ordered publishedOK frozen live
    have pSend : Path JointStep
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor [] pages true)
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor pages [] true) :=
      send_upload_pages plan completed sealedState source cycle pubDeliveries rows uReq actor true [] pages (by simpa using ordered)
    have pClaim : JointStep
        (.pagedUpload plan completed sealedState source cycle pubDeliveries rows uReq actor pages [] true)
        (.delivery (.transfer (rows.map SourceRow.goal) GroupPushRecovery.start)) :=
      .claimPagedUpload o header actor headerCommit rfl ticket publishedOK snapOK reserved live
    exact ⟨.delivery term, pStart, pSend.append (.cons pClaim (lift_delivery delivPath)), termOut⟩

def audited := [
  ``launcherless_active_cannot_reclaim,
  ``unstopped_launcher_cannot_reclaim,
  ``wrong_rebind_map_refused,
  ``stale_plan_revision_refuses_rebind,
  ``required_role_old_run_cannot_finish_rework,
  ``unrebound_reclaim_blocks_finish_rework,
  ``stale_entry_target_cannot_finish_rework,
  ``unsettled_disposition_cannot_finish_rework,
  ``equal_fix_on_intermediate_run_cannot_finish_rework,
  ``rebind_run_different_commit_refused,
  ``unpub_reclaim_cannot_refresh,
  ``stale_generation_snapshot_cannot_refresh,
  ``wrong_execution_snapshot_cannot_refresh,
  ``prior_fix_to_new_head_ready,
  ``reclaimed_working_member_not_standing,
  ``confirmed_or_unverifiable_cannot_finish_rework,
  ``nonmechanical_fix_on_conclusion_cannot_finish_rework,
  ``rework_mid_reclaim_can_finish,
  ``multi_member_reclaim_partial_cycle_batches_can_finish,
  ``batches_independent_of_roster_pages
]

end KanderFormal.Proofs.JointReviewReclaim

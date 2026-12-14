import KanderFormal.Proofs.MultiTakeoverWitnesses
import KanderFormal.Proofs.UnifiedWorkflowProdEval
import KanderFormal.Proofs.UnifiedWorkflowProdViews

/-! Operational production read/write refinement lemmas (`UnifiedWorkflowRefinementOps`):
1. `lift_unified_terminal_path` & `readOnlyQuery_preserves_state`;
2. Structural `concreteOutcomes_eq_unifiedOutcomes` & `readView_agrees_with_project`;
3. `prod_step_refines_unified`;
4. `evalProdWrite_rejected_preserves_readView` & universal
   `evalProdWrite_accepted_refines_prodStep` covering all six `ProdWriteRequest`
   constructors (`.core`, `.memberRenew`, `.targetConfirm`, `.indexedListQuery`,
   `.issueAdmit`, `.routeDispatch`);
5. `clock_advance_flips_visibleClaim_lapsed` & live-renewal theorem
   `renew_refreshes_claimExpiresAt_and_keeps_visibleClaim_live`. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement

open KanderFormal UnifiedWorkflow

/-! ## 1. General transfer theorem & read-only query preservation -/

theorem lift_unified_terminal_path {σ V : Type} {cfg : UnifiedConfig}
    (inv : σ → Prop)
    (command : σ → σ → Prop)
    (project : σ → UnifiedState)
    (readView : σ → V)
    (abstractView : σ → UnifiedState → V)
    (liftStep : ∀ a {u'}, inv a → UnifiedStep cfg (project a) u' →
      ∃ b, WorkflowProgress.Path command a b ∧ inv b ∧ project b = u')
    (viewAgrees : ∀ a, inv a → readView a = abstractView a (project a))
    {v : UnifiedState} (a : σ) (hInv : inv a)
    (p : WorkflowProgress.Path (UnifiedStep cfg) (project a) v) :
    ∃ b : σ,
      WorkflowProgress.Path command a b ∧
      inv b ∧
      project b = v ∧
      readView b = abstractView b v := by
  have liftPath : ∀ {s t : UnifiedState}, WorkflowProgress.Path (UnifiedStep cfg) s t →
      ∀ x : σ, inv x → project x = s → ∃ y : σ, WorkflowProgress.Path command x y ∧ inv y ∧ project y = t := by
    intro s t path
    induction path with
    | nil _ => intro x hIx hx; exact ⟨x, .nil _, hIx, hx⟩
    | cons e _ ih =>
      intro x hIx hx
      obtain ⟨mid, p1, hImid, hMid⟩ := liftStep x hIx (hx ▸ e)
      obtain ⟨y, p2, hIy, hY⟩ := ih mid hImid hMid
      exact ⟨y, p1.append p2, hIy, hY⟩
  obtain ⟨b, pCmd, hIb, hProj⟩ := liftPath p a hInv rfl
  exact ⟨b, pCmd, hIb, hProj, by rw [viewAgrees b hIb, hProj]⟩

theorem readOnlyQuery_preserves_state (entry : ProdReadEntry) (p : ProdState) (req : ReadSelection) :
    (readOnlyQuery entry p req).1 = p ∧
    project (readOnlyQuery entry p req).1 = project p ∧
    readView (readOnlyQuery entry p req).1 = readView p :=
  ⟨rfl, rfl, rfl⟩

/-! ## 2. Structural concrete read-view agreement -/

private theorem collectMemberGoals_eq_mapM (s : MultiTakeoverModel.MultiState)
    (ms : List MultiTakeoverModel.MemberSlot) :
    collectMemberGoals s ms = ms.mapM (MultiTakeoverModel.slotOutcome s) := by
  induction ms with
  | nil => rfl
  | cons m rest ih =>
    simp only [collectMemberGoals, List.mapM_cons, bind, Option.bind, ih]
    cases MultiTakeoverModel.slotOutcome s m with
    | none => rfl
    | some g =>
      cases rest.mapM (MultiTakeoverModel.slotOutcome s) with
      | none => rfl
      | some gs => rfl

private def slotTerminalFn (sl : ResidualProgress.MemberSlot) : Option ResidualProgress.CardTerminal :=
  match sl.goal with
  | .deliver => if sl.doneCommitted then some .done else none
  | .cancel =>
    match sl.cancelArchived, sl.withdrawalAuth with
    | some ac, some auth =>
      if ReviewAdvanceEvidence.nonblank auth.decisionRef &&
          ac.decisionRef == auth.decisionRef &&
          WorkflowRecords.readsCancelled ac.record.val then
        some (.archivedCancelled ac.record ac.decisionRef)
      else none
    | _, _ => none

private theorem collectResidualTerminals_eq_mapM (slots : List ResidualProgress.MemberSlot) :
    collectResidualTerminals slots = slots.mapM slotTerminalFn := by
  induction slots with
  | nil => rfl
  | cons sl rest ih =>
    simp only [collectResidualTerminals, List.mapM_cons, bind, Option.bind, ih, slotTerminalFn]
    cases sl.goal with
    | deliver =>
      cases sl.doneCommitted with
      | false => rfl
      | true =>
        simp only [↓reduceIte, Option.map]
        cases rest.mapM slotTerminalFn <;> rfl
    | cancel =>
      cases sl.cancelArchived with
      | none => rfl
      | some ac =>
        cases sl.withdrawalAuth with
        | none => rfl
        | some auth =>
          dsimp only
          split
          · simp only [Option.map]; cases rest.mapM slotTerminalFn <;> rfl
          · rfl

/-- Structural proof (not `rfl`) that concrete board+control terminal scan
`concreteOutcomes` equals `unifiedOutcomes (project p)`. -/
theorem concreteOutcomes_eq_unifiedOutcomes (p : ProdState) :
    concreteOutcomes p.boardFiles p.controlFiles = unifiedOutcomes (project p) := by
  unfold concreteOutcomes unifiedOutcomes MultiTakeoverModel.multiOutcomes
    ResidualProgress.cardOutcomes project
  dsimp only
  rw [collectMemberGoals_eq_mapM, collectResidualTerminals_eq_mapM]
  change (if p.boardFiles.reviewGateCleared = true then
      match p.controlFiles.multiTakeover.members.mapM (MultiTakeoverModel.slotOutcome p.controlFiles.multiTakeover),
            p.boardFiles.residual.core.outcomes,
            p.boardFiles.residual.slots.mapM slotTerminalFn with
      | some gs, some coreGs, some termCols =>
        if ((p.boardFiles.residual.slots.map ResidualProgress.MemberSlot.goal == coreGs) &&
            (p.boardFiles.residual.slots.map ResidualProgress.MemberSlot.goal == gs) &&
            (termCols == p.boardFiles.residual.slots.map ResidualProgress.expectedTerminalOfSlot)) = true then
          some gs
        else none
      | _, _, _ => none
    else none) =
    (if p.boardFiles.reviewGateCleared = true then
      match p.controlFiles.multiTakeover.members.mapM (MultiTakeoverModel.slotOutcome p.controlFiles.multiTakeover),
            match p.boardFiles.residual.core.outcomes with
            | none => none
            | some gs =>
              if (p.boardFiles.residual.slots.map ResidualProgress.MemberSlot.goal == gs) = true then
                p.boardFiles.residual.slots.mapM slotTerminalFn
              else none with
      | some gs, some outs =>
        if ((p.boardFiles.residual.slots.map ResidualProgress.MemberSlot.goal == gs) &&
            (outs == p.boardFiles.residual.slots.map ResidualProgress.expectedTerminalOfSlot)) = true then
          some gs
        else none
      | _, _ => none
    else none)
  cases p.boardFiles.reviewGateCleared with
  | false => rfl
  | true =>
    cases p.controlFiles.multiTakeover.members.mapM
        (MultiTakeoverModel.slotOutcome p.controlFiles.multiTakeover) with
    | none => rfl
    | some gs =>
      cases p.boardFiles.residual.core.outcomes with
      | none => rfl
      | some coreGs =>
        cases hEq : (p.boardFiles.residual.slots.map ResidualProgress.MemberSlot.goal == coreGs) with
        | false =>
          cases p.boardFiles.residual.slots.mapM slotTerminalFn <;> simp [hEq]
        | true =>
          cases p.boardFiles.residual.slots.mapM slotTerminalFn <;> simp [hEq]

theorem readView_agrees_with_project {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p) :
    readView p = abstractReadViews (project p) p.controlFiles.claimExpiresAt
      p.taskIndex.rebuilding p.env.now
      p.controlFiles.groupBranchSnapshot p.localJournals.eventLogCursor
      p.localJournals.eventRetentionFloor p.boardFiles.compactionWarning (readMetadata p) := by
  unfold readView abstractReadViews
  have hOut := concreteOutcomes_eq_unifiedOutcomes p
  cases hReb : p.taskIndex.rebuilding with
  | true => simp [hOut, project, readMetadata]
  | false =>
    have hSync := hWF.indexSynced hReb
    simp [hSync, hOut, project, readMetadata]

/-! ## 3. Shared helpers for constructor-category `entryAllows` -/

theorem memberSlotsRel_setSlot {u : UnifiedState} {idx : Nat}
    {m m' : MultiTakeoverModel.MemberSlot}
    {P : MultiTakeoverModel.MemberSlot → MultiTakeoverModel.MemberSlot → Prop}
    (hGet : u.multiTakeover.members[idx]? = some m) (hP : P m m') :
    MemberSlotsRel P u
      { u with multiTakeover := { u.multiTakeover with
          members := MultiTakeoverModel.setSlot u.multiTakeover.members idx m' } } := by
  refine ⟨rfl, by simp [MultiTakeoverModel.setSlot], fun i x y hx hy => ?_⟩
  by_cases hi : i = idx
  · subst hi
    rw [hGet] at hx; cases hx
    have hLt : i < u.multiTakeover.members.length := (List.getElem?_eq_some_iff.mp hGet).1
    simp [MultiTakeoverModel.setSlot, List.getElem?_set_self hLt] at hy
    cases hy; exact .inr hP
  · simp [MultiTakeoverModel.setSlot, List.getElem?_set_ne (Ne.symm hi)] at hy
    rw [hx] at hy; cases hy; exact .inl rfl

theorem card_move_col {c c' : CardLifecycle.Card} {to : Nat} {m : Bool}
    (h : step CardLifecycle.M MultiTakeoverModel.MultiBounds.cardParams (CardLifecycle.enc c)
      ⟨"move", [enumV to, boolV m]⟩ = some (CardLifecycle.enc c')) : c'.col = to := by
  rw [CardLifecycle.step_move] at h
  split at h
  · have hEq := CardLifecycle.enc_inj (Option.some.inj h)
    subst hEq; rfl
  · cases h

theorem nextWrapSlot_doneCommitted (sl : ResidualProgress.MemberSlot)
    (w w' : WorkflowRecords.Wrap) (d : Option ResidualProgress.CallerExecFact) :
    (ResidualProgress.nextWrapSlot sl w w' d).doneCommitted = sl.doneCommitted := by
  cases w <;> cases w' <;> rfl

theorem replaceSlot_doneCommitted_ne
    (before after : List ResidualProgress.MemberSlot)
    (sl sl' : ResidualProgress.MemberSlot)
    (hOld : sl.doneCommitted = false) (hNew : sl'.doneCommitted = true) :
    (ResidualProgress.replaceSlot before sl' after).map (·.doneCommitted) ≠
    (before ++ [sl] ++ after).map (·.doneCommitted) := by
  intro hEq
  have hAt := congrArg (fun xs => xs[before.length]?) hEq
  simp [ResidualProgress.replaceSlot, hOld, hNew] at hAt

/-! ## 4. Forward step refinement & universal operational `evalProdWrite` theorems -/

theorem passive_projection {p : ProdState} {u : UnifiedState} {deadline : Nat}
    (event : PassiveExpiry p u deadline) (delta : Nat) :
    project (clockCut p u delta) = u ∧
    authoritativeTaskRows p.controlFiles.claimExpiresAt (projectTasks u.multiTakeover p.boardFiles.roster) =
      authoritativeTaskRows p.controlFiles.claimExpiresAt (projectTasks p.controlFiles.multiTakeover p.boardFiles.roster) := by
  cases event with
  | @member i m c slot expires =>
    rw [ServerClaim.step_expire] at expires
    split at expires
    · have eq := ServerClaim.enc_inj (Option.some.inj expires)
      subst c
      refine ⟨rfl, ?_⟩
      change p.controlFiles.multiTakeover.members[i]? = some m at slot
      simp only [authoritativeTaskRows, projectTasks, List.map_append, project, MultiTakeoverModel.setSlot, List.map_set]
      obtain ⟨hi, hm⟩ := List.getElem?_eq_some_iff.mp slot
      subst m
      have eq := List.set_getElem_self (as := p.controlFiles.multiTakeover.members.map (authoritativeRowOfSlot p.controlFiles.claimExpiresAt)) (i := i) (by simpa using hi)
      rw [List.getElem_map] at eq
      exact congrArg (· ++ _) eq
    · contradiction
  | _ => exact ⟨rfl, rfl⟩

theorem prod_step_refines_unified {cfg : UnifiedConfig} {p q : ProdState}
    (hWF : ProdWellFormed cfg p) (hStep : ProdStep cfg p q) :
    ProdWellFormed cfg q ∧
    (project q = project p ∨ UnifiedStep cfg (project p) (project q)) := by
  cases hStep with
  | execUnified _ _ hU _ _ _ =>
    have hInv' := (unified_step_preserves_inv hU hWF.unifiedInv).1
    refine ⟨?_, .inr hU⟩
    refine ⟨by simpa [project_applyUnifiedToProd] using hInv', ?_, ?_⟩
    · intro hReb
      simp only [applyUnifiedToProd] at hReb ⊢
      split at hReb
      · contradiction
      rename_i noReplay
      simp only [noReplay]
      cases hOld : p.taskIndex.rebuilding with
      | true => simp [hOld] at hReb
      | false => simp
    · simp only [applyUnifiedToProd]; have := hWF.eventBounds; split <;> first | omega | split <;> omega
  | markImportBroken => exact ⟨⟨hWF.unifiedInv, hWF.indexSynced, hWF.eventBounds⟩, .inl rfl⟩
  | invalidateIndex =>
    exact ⟨⟨hWF.unifiedInv, fun h => Bool.noConfusion h, hWF.eventBounds⟩, .inl rfl⟩
  | recovery _ action =>
    cases action with
    | publish => exact ⟨⟨hWF.unifiedInv, fun _ => rfl, hWF.eventBounds⟩, .inl rfl⟩
    | replay | partition | settle =>
      exact ⟨⟨hWF.unifiedInv, fun h => Bool.noConfusion h, Nat.le_refl 0⟩, .inl rfl⟩
    | _ => exact ⟨⟨hWF.unifiedInv, fun h => Bool.noConfusion h, hWF.eventBounds⟩, .inl rfl⟩
  | trimEventLog newFloor _ hCur =>
    exact ⟨⟨hWF.unifiedInv, hWF.indexSynced, hCur⟩, .inl rfl⟩
  | tickClock delta cut =>
    cases cut with
    | expire event _ transition _ =>
      obtain ⟨projection, rows⟩ := passive_projection event delta
      refine ⟨⟨?_, fun h => (hWF.indexSynced h).trans rows.symm, hWF.eventBounds⟩, .inr ?_⟩
      · rw [projection]
        exact (unified_step_preserves_inv transition hWF.unifiedInv).1
      · rw [projection]
        exact transition
    | _ => exact ⟨⟨hWF.unifiedInv, hWF.indexSynced, hWF.eventBounds⟩, .inl rfl⟩

theorem evalProdWrite_rejected_preserves_readView {cfg : UnifiedConfig} {p q : ProdState}
    {req : ProdWriteRequest} {err : ProdWriteError}
    (hRef : ProdRefused cfg p req err q) :
    q = p ∧ project q = project p ∧ readView q = readView p := by
  unfold ProdRefused evalProdWrite at hRef
  cases req with
  | core request =>
    dsimp only at hRef
    split at hRef
    · split at hRef <;> cases hRef; exact ⟨rfl,rfl,rfl⟩
    split at hRef
    · cases hRef
    split at hRef
    · cases hRef; exact ⟨rfl, rfl, rfl⟩
    · split at hRef <;> cases hRef; exact ⟨rfl, rfl, rfl⟩
  | memberRenew idx presGen presTokGen =>
    dsimp only at hRef
    split at hRef
    · cases hRef; exact ⟨rfl, rfl, rfl⟩
    split at hRef
    · cases hRef; exact ⟨rfl, rfl, rfl⟩
    · split at hRef
      · cases hRef; exact ⟨rfl, rfl, rfl⟩
      · cases hGet : p.controlFiles.multiTakeover.members[idx]? with
        | none => simp [hGet] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
        | some m =>
          simp only [hGet] at hRef
          cases hK : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
              (ServerClaim.enc m.claim) ⟨"renew", [natV presGen, natV presTokGen]⟩ with
          | none => simp [hK] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
          | some _ => simp [hK] at hRef
  | targetConfirm reqGen reqCoordGen reqRev =>
    dsimp only at hRef
    split at hRef
    · cases hRef; exact ⟨rfl, rfl, rfl⟩
    split at hRef
    · cases hRef; exact ⟨rfl, rfl, rfl⟩
    · split at hRef
      · cases hRef; exact ⟨rfl, rfl, rfl⟩
      · split at hRef
        · cases hRef; exact ⟨rfl, rfl, rfl⟩
        · cases hC : step ServerGroupLease.M p.controlFiles.multiTakeover.bounds.coordParams
              (ServerGroupLease.enc p.controlFiles.multiTakeover.coord) ⟨"standing", [natV reqCoordGen]⟩ <;>
          cases hG : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
              (ServerIntegration.enc p.controlFiles.multiTakeover.target)
              ⟨"guard", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                natV reqCoordGen, boolV true, boolV true, boolV true, boolV true]⟩ <;>
          cases hK : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
              (ServerIntegration.enc p.controlFiles.multiTakeover.target)
              ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                natV reqCoordGen, boolV true, boolV true, natV reqRev,
                boolV true, boolV true, boolV true, boolV true]⟩ <;>
          simp [hC, hG, hK] at hRef
          all_goals (obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩)
  | indexedListQuery =>
    dsimp only at hRef
    cases hReb : p.taskIndex.rebuilding with
    | true => simp [hReb] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    | false => simp [hReb] at hRef
  | issueAdmit gs ev =>
    dsimp only at hRef
    split at hRef
    · cases hRef; exact ⟨rfl, rfl, rfl⟩
    cases hSome : p.boardFiles.issueSys.isSome with
    | true => simp [hSome] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
    | false =>
      simp only [hSome, Bool.false_eq_true, ↓reduceIte] at hRef
      cases hAdm : admitFromUnified gs (project p) ev with
      | none => simp [hAdm] at hRef; obtain ⟨_, rfl⟩ := hRef; exact ⟨rfl, rfl, rfl⟩
      | some _ => simp [hAdm] at hRef
  | forgetLost key gen =>
    dsimp only at hRef
    split at hRef <;> cases hRef
    exact ⟨rfl,rfl,rfl⟩
  | routeDispatch entry renewTask uNext =>
    dsimp only at hRef
    letI := Classical.propDecidable
    split at hRef
    · split at hRef <;> cases hRef; exact ⟨rfl,rfl,rfl⟩
    split at hRef
    · cases hRef
    · split at hRef
      · cases hRef; exact ⟨rfl, rfl, rfl⟩
      · cases hRef; exact ⟨rfl, rfl, rfl⟩

/-- Universal refinement theorem for `evalProdWrite`: EVERY accepted request
(across all constructors of `ProdWriteRequest` — `.core`, `.memberRenew`,
`.targetConfirm`, `.indexedListQuery`, `.issueAdmit`, `.routeDispatch`) either
stutters (indexed query or matching immutable receipt) or strictly executes a
valid constrained `ProdStep cfg p q`, preserving `ProdWellFormed cfg q` and
refining to stuttering or `UnifiedStep cfg (project p) (project q)`! -/
theorem evalProdWrite_accepted_refines_prodStep {cfg : UnifiedConfig} {p q : ProdState}
    {req : ProdWriteRequest}
    (hWF : ProdWellFormed cfg p)
    (hAcc : evalProdWrite cfg p req = .accepted q) :
    (q = p ∧ StutteringRead p req ∨ ProdStep cfg p q) ∧
    ProdWellFormed cfg q ∧
    (project q = project p ∨ UnifiedStep cfg (project p) (project q)) := by
  have hFromStep : ProdStep cfg p q →
      (q = p ∧ StutteringRead p req ∨ ProdStep cfg p q) ∧ ProdWellFormed cfg q ∧
      (project q = project p ∨ UnifiedStep cfg (project p) (project q)) := fun hs =>
    let ⟨hW, hU⟩ := prod_step_refines_unified hWF hs
    ⟨.inr hs, hW, hU⟩
  unfold evalProdWrite at hAcc
  cases req with
  | core request =>
    dsimp only at hAcc
    split at hAcc
    · split at hAcc <;> cases hAcc
    split at hAcc
    · rename_i hit
      cases hAcc
      exact ⟨.inl ⟨rfl, hit⟩, hWF, .inl rfl⟩
    split at hAcc
    · cases hAcc
    · rename_i m h
      split at hAcc
      case isFalse => cases hAcc
      rename_i due
      cases hAcc
      have rb : RenewBinding m.entry none (project p) m.next :=
        ⟨fun e => (m.notRenew e).elim, fun _ h => by cases h⟩
      exact hFromStep (.execUnified m.entry none m.transition m.allowed rb due (.other m.notAnswer))
  | memberRenew idx presGen presTokGen =>
    dsimp only at hAcc
    split at hAcc
    · cases hAcc
    · rename_i hr
      have ready := Classical.not_not.mp hr
      cases hIss : p.boardFiles.issueSys with
      | some _ => simp [hIss] at hAcc
      | none =>
        simp only [hIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte] at hAcc
        split at hAcc
        · cases hAcc
        · rename_i hNotBlocked
          cases hGet : p.controlFiles.multiTakeover.members[idx]? with
          | none => simp [hGet] at hAcc
          | some m =>
            simp only [hGet] at hAcc
            cases hK : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
                (ServerClaim.enc m.claim) ⟨"renew", [natV presGen, natV presTokGen]⟩ with
            | none => simp [hK] at hAcc
            | some _ =>
              simp only [hK, ProdWriteOutcome.accepted.injEq] at hAcc
              subst hAcc
              have hSt2 : m.claim.st = 2 := by
                rw [ServerClaim.step_renew] at hK
                split at hK
                · rename_i hc; exact hc.2.2.1
                · cases hK
              have hRen : step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams
                  (ServerClaim.enc m.claim) ⟨"renew", [natV presGen, natV presTokGen]⟩ =
                  some (ServerClaim.enc { m.claim with live := true }) := by
                rw [ServerClaim.step_renew] at hK ⊢
                split at hK
                · split
                  · rfl
                  · contradiction
                · cases hK
              have hMt : MultiTakeoverModel.MultiTakeoverStep p.controlFiles.multiTakeover
                  { p.controlFiles.multiTakeover with
                    members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members idx
                      { m with claim := { m.claim with live := true } } } :=
                .renewMember presGen presTokGen hGet hRen
              have hGate : MultiStepRespectsReviewGate (project p).reviewGateCleared
                  (project p).multiTakeover
                  { p.controlFiles.multiTakeover with
                    members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members idx
                      { m with claim := { m.claim with live := true } } } := by
                intro hRev
                simp only [project] at hRev ⊢
                cases hCl : p.boardFiles.reviewGateCleared with
                | true => rfl
                | false => simp [hRev, hCl] at hNotBlocked
              have hU : UnifiedStep cfg (project p)
                  { project p with multiTakeover :=
                    { p.controlFiles.multiTakeover with
                      members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members idx
                        { m with claim := { m.claim with live := true } } } } :=
                .stepMultiTakeover (by simp [project, hIss]) hGate hMt (.inl (by
                  intro n mem done
                  rcases List.mem_or_eq_of_mem_set mem with h | rfl
                  · exact ⟨n, h, rfl, done⟩
                  · exact ⟨m, List.mem_of_getElem? hGet, rfl, done⟩)) ready (by
                  intro aligned id active
                  obtain ⟨⟨a, mem, key, own⟩, recd⟩ := aligned id active
                  refine ⟨?_, recd⟩
                  by_cases same : a = m
                  · subst a
                    refine ⟨{m with claim := {m.claim with live := true}}, List.mem_of_getElem? (i := idx) ?_, key, {own with}⟩
                    simp [MultiTakeoverModel.setSlot, (List.getElem?_eq_some_iff.mp hGet).1]
                  exact ⟨a, keep_other hGet mem same _, key, own⟩)
              have hAllow : entryAllows .postTaskRenew (project p)
                  { project p with multiTakeover :=
                    { p.controlFiles.multiTakeover with
                      members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members idx
                        { m with claim := { m.claim with live := true } } } } :=
                memberSlotsRel_setSlot hGet ⟨rfl, hSt2, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
              let request : RenewRequest := ⟨idx, m.taskID, presGen, presTokGen⟩
              have hRB : RenewBinding .postTaskRenew (some m.taskID) (project p)
                  { project p with multiTakeover :=
                    { p.controlFiles.multiTakeover with
                      members := MultiTakeoverModel.setSlot p.controlFiles.multiTakeover.members idx
                        { m with claim := { m.claim with live := true } } } } (some request) := by
                constructor
                · exact fun _ => ⟨m.taskID, rfl, request, m, rfl, rfl, hGet, rfl, hRen, rfl⟩
                · intro tid eq; cases eq
                  exact ⟨rfl, request, m, rfl, rfl, hGet, rfl, hRen, rfl⟩
              exact hFromStep (.execUnified .postTaskRenew (some m.taskID) hU hAllow hRB (.unchanged rfl rfl (by
                simp only [generationKeys, MultiTakeoverModel.setSlot, List.map_set]
                have hi := List.getElem?_eq_some_iff.mp hGet
                have e := List.set_getElem_self (as := generationKeys p.controlFiles.multiTakeover)
                  (i := idx) (by simpa [generationKeys] using hi.1)
                simp only [generationKeys, List.getElem_map, hi.2] at e
                exact e.symm)))
  | targetConfirm reqGen reqCoordGen reqRev =>
    dsimp only at hAcc
    split at hAcc
    · cases hAcc
    · rename_i hr
      have ready := Classical.not_not.mp hr
      cases hIss : p.boardFiles.issueSys with
      | some _ => simp [hIss] at hAcc
      | none =>
        simp only [hIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte] at hAcc
        split at hAcc
        · cases hAcc
        · rename_i hNotBlocked
          cases hRemOk : (MultiTakeoverModel.remoteRosterClean p.controlFiles.multiTakeover.remote
              p.controlFiles.multiTakeover.members &&
              p.controlFiles.multiTakeover.remote.lastRoster.all
                (fun x => p.controlFiles.multiTakeover.reservedMembers x.1 == some x.2) &&
              (p.controlFiles.multiTakeover.target.ct ||
                p.controlFiles.multiTakeover.remote.landedExecGen ==
                  some p.controlFiles.multiTakeover.target.gen)) with
          | false => simp [hRemOk] at hAcc
          | true =>
            simp only [hRemOk, Bool.not_true, Bool.false_eq_true, ↓reduceIte] at hAcc
            simp only [Bool.and_eq_true, Bool.or_eq_true, List.all_eq_true, beq_iff_eq] at hRemOk
            cases hC : step ServerGroupLease.M p.controlFiles.multiTakeover.bounds.coordParams
                (ServerGroupLease.enc p.controlFiles.multiTakeover.coord) ⟨"standing", [natV reqCoordGen]⟩ with
            | none => simp [hC] at hAcc
            | some _ =>
              cases hG : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
                  (ServerIntegration.enc p.controlFiles.multiTakeover.target)
                  ⟨"guard", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                    natV reqCoordGen, boolV true, boolV true, boolV true, boolV true]⟩ with
              | none => simp [hC, hG] at hAcc
              | some _ =>
                cases hK : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
                    (ServerIntegration.enc p.controlFiles.multiTakeover.target)
                    ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                      natV reqCoordGen, boolV true, boolV true, natV reqRev,
                      boolV true, boolV true, boolV true, boolV true]⟩ with
                | none => simp [hC, hG, hK] at hAcc
                | some _ =>
                  simp only [hC, hG, hK, ProdWriteOutcome.accepted.injEq] at hAcc
                  subst hAcc
                  have hCoord : step ServerGroupLease.M p.controlFiles.multiTakeover.bounds.coordParams
                      (ServerGroupLease.enc p.controlFiles.multiTakeover.coord) ⟨"standing", [natV reqCoordGen]⟩ =
                      some (ServerGroupLease.enc p.controlFiles.multiTakeover.coord) := by
                    rw [ServerGroupLease.step_standing] at hC ⊢
                    split at hC
                    · split
                      · rfl
                      · contradiction
                    · cases hC
                  have hGuard : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
                      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
                      ⟨"guard", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                        natV reqCoordGen, boolV true, boolV true, boolV true, boolV true]⟩ =
                      some (ServerIntegration.enc p.controlFiles.multiTakeover.target) := by
                    rw [ServerIntegration.step_guard] at hG ⊢
                    split at hG
                    · split
                      · rfl
                      · contradiction
                    · cases hG
                  have hConf : step ServerIntegration.M p.controlFiles.multiTakeover.bounds.targetParams
                      (ServerIntegration.enc p.controlFiles.multiTakeover.target)
                      ⟨"confirm", [boolV true, natV reqGen, natV reqGen, boolV true, boolV true,
                        natV reqCoordGen, boolV true, boolV true, natV reqRev,
                        boolV true, boolV true, boolV true, boolV true]⟩ =
                      some (ServerIntegration.enc
                        { p.controlFiles.multiTakeover.target with
                          st := 3, ph := 3, live := false,
                          rev := p.controlFiles.multiTakeover.target.rev + 1, ob := true }) := by
                    rw [ServerIntegration.step_confirm] at hK ⊢
                    split at hK
                    · split
                      · rfl
                      · contradiction
                    · cases hK
                  let it' : ServerIntegration.It :=
                    { p.controlFiles.multiTakeover.target with
                      st := 3, ph := 3, live := false,
                      rev := p.controlFiles.multiTakeover.target.rev + 1, ob := true }
                  let cmap := MultiTakeoverModel.confirmMemberMap
                    p.controlFiles.multiTakeover.reservedMembers p.controlFiles.multiTakeover.members
                  let mt' : MultiTakeoverModel.MultiState :=
                    { p.controlFiles.multiTakeover with
                      target := it'
                      committedExecs := fun k => if k == it'.gen then some ⟨it', cmap⟩
                        else p.controlFiles.multiTakeover.committedExecs k
                      members := MultiTakeoverModel.attachReceipts it'.gen cmap
                        p.controlFiles.multiTakeover.members }
                  have hMt : MultiTakeoverModel.MultiTakeoverStep p.controlFiles.multiTakeover mt' :=
                    .confirmTarget reqGen reqGen reqCoordGen reqRev true
                      hRemOk.1.1 hRemOk.1.2 hRemOk.2 hCoord hGuard hConf
                  have hGate : MultiStepRespectsReviewGate (project p).reviewGateCleared
                      (project p).multiTakeover mt' := by
                    intro hRev
                    simp only [project] at hRev ⊢
                    cases hCl : p.boardFiles.reviewGateCleared with
                    | true => rfl
                    | false =>
                      simp only [hCl, Bool.not_false, Bool.and_true, beq_iff_eq] at hNotBlocked
                      exact absurd hRev hNotBlocked
                  have hU : UnifiedStep cfg (project p) { project p with multiTakeover := mt' } :=
                    .stepMultiTakeover (by simp [project, hIss]) hGate hMt (.inl (by
                      intro n mem done
                      simp only [mt', MultiTakeoverModel.attachReceipts, List.mem_map] at mem
                      obtain ⟨m, hm, eq⟩ := mem
                      refine ⟨m, hm, ?_⟩
                      split at eq <;> subst n <;> exact ⟨rfl, done⟩)) ready (by
                      intro aligned id active
                      obtain ⟨⟨a, mem, key, own⟩, recd⟩ := aligned id active
                      refine ⟨?_, recd⟩
                      simp only [mt', MultiTakeoverModel.attachReceipts, List.mem_map]
                      refine ⟨_, ⟨a, mem, rfl⟩, ?_⟩
                      split <;> exact ⟨key, {own with}⟩)
                  exact hFromStep (.execUnified (request := none) .postIntegrationAction none hU
                    (.inl ⟨rfl, .inr (.inr ⟨rfl, reqGen, reqGen, reqCoordGen, reqRev, true, hConf⟩)⟩)
                    ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (.unchanged rfl rfl (by
                      simp only [generationKeys, MultiTakeoverModel.attachReceipts, List.map_map]
                      apply List.map_congr_left
                      intro m _
                      simp only [Function.comp_def]
                      split <;> rfl)))
  | indexedListQuery =>
    dsimp only at hAcc
    cases hReb : p.taskIndex.rebuilding with
    | true => simp [hReb] at hAcc
    | false =>
      simp only [hReb, Bool.false_eq_true, ↓reduceIte, ProdWriteOutcome.accepted.injEq] at hAcc
      subst hAcc
      exact ⟨.inl ⟨rfl,trivial⟩, hWF, .inl rfl⟩
  | issueAdmit gs ev =>
    dsimp only at hAcc
    split at hAcc
    · cases hAcc
    · rename_i hr
      have ready := Classical.not_not.mp hr
      cases hIss : p.boardFiles.issueSys with
      | some _ => simp [hIss] at hAcc
      | none =>
        simp only [hIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte] at hAcc
        cases hAdm : admitFromUnified gs (project p) ev with
        | none => simp [hAdm] at hAcc
        | some sys0 =>
          simp only [hAdm, ProdWriteOutcome.accepted.injEq] at hAcc
          subst hAcc
          have hU : UnifiedStep cfg (project p) { project p with issueSys := some sys0 } :=
            .admitIssueResult gs ev sys0 (by simp [project, hIss]) hAdm ready
          exact hFromStep (.execUnified (request := none) .postIssuesResultsSave none hU rfl
            ⟨(fun h => by cases h), (fun _ h => by cases h)⟩ (.unchanged rfl rfl))
  | forgetLost key gen =>
    dsimp only at hAcc
    split at hAcc
    · rename_i ok
      cases hAcc
      exact hFromStep (flush_step ok)
    cases hAcc
  | routeDispatch entry renewTask uNext =>
    dsimp only at hAcc
    letI := Classical.propDecidable
    split at hAcc
    · split at hAcc <;> cases hAcc
    split at hAcc
    · rename_i hAll
      cases hAcc
      exact hFromStep (.execUnified entry renewTask hAll.1 hAll.2.1 hAll.2.2.1 hAll.2.2.2.1 hAll.2.2.2.2)
    · split at hAcc <;> cases hAcc

/-! ## 5. Clock-driven lease lapse & live `postTaskRenew` expiry-refresh theorems -/

def lapseMember (p : ProdState) (i : Nat) (m : MultiTakeoverModel.MemberSlot) : UnifiedState :=
  { project p with multiTakeover := { (project p).multiTakeover with
    members := MultiTakeoverModel.setSlot (project p).multiTakeover.members i
      {m with claim := { m.claim with live := false }} } }

theorem expire_at_deadline {cfg : UnifiedConfig} {p : ProdState} {i delta : Nat}
    {m : MultiTakeoverModel.MemberSlot}
    (slot : p.controlFiles.multiTakeover.members[i]? = some m)
    (live : m.claim.live = true) (due : p.controlFiles.claimExpiresAt m.taskID ≤ p.env.now + delta)
    (published : p.controlFiles.recoveryLeasePending = false)
    (noIssue : p.boardFiles.issueSys = none) (gate : p.boardFiles.reviewGateCleared = true)
    (ready : WritesReady (project p).control) :
    ProdStep cfg p (clockCut p (lapseMember p i m) delta) ∧
    ((clockCut p (lapseMember p i m) delta).controlFiles.multiTakeover.members[i]?).map
      (fun n => n.claim.live) = some false := by
  have expires : step ServerClaim.M (project p).multiTakeover.bounds.claimParams
      (ServerClaim.enc m.claim) ⟨"expire", []⟩ =
        some (ServerClaim.enc {m.claim with live := false}) := by
    rw [ServerClaim.step_expire]
    simp [live]
  have recorded : FinishRecorded (project p).residual (project p).multiTakeover
      (lapseMember p i m).multiTakeover := by
    apply FinishRecorded.inl
    intro n hn done
    obtain ⟨j,hj⟩ := List.mem_iff_getElem?.mp hn
    simp only [lapseMember, project, MultiTakeoverModel.setSlot, List.getElem?_set] at hj
    split at hj
    · split at hj
      · cases hj
        exact ⟨m,List.mem_of_getElem? slot,rfl,done⟩
      · contradiction
    · exact ⟨n,List.mem_of_getElem? hj,rfl,done⟩
  refine ⟨.tickClock _ (.expire (.member slot expires) due
    (.stepMultiTakeover noIssue (fun _ => gate) (.expireMember slot expires) recorded ready (.expire slot)) published), ?_⟩
  obtain ⟨hi, _⟩ := List.getElem?_eq_some_iff.mp slot
  simp [clockCut, lapseMember, project, MultiTakeoverModel.setSlot, hi]

theorem observation_at_deadline {p : ProdState} {m : MultiTakeoverModel.MemberSlot}
    (due : p.controlFiles.claimExpiresAt m.taskID ≤ p.env.now) :
    (observedClaim p m).live = false := by
  simp [observedClaim, Nat.not_lt.mpr due]

theorem clock_advance_flips_visibleClaim_lapsed {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p)
    (hNoIss : p.boardFiles.issueSys = none)
    (hGate : p.boardFiles.reviewGateCleared = true)
    (ready : WritesReady (project p).control)
    (pub : p.controlFiles.recoveryLeasePending = false)
    (hSolo : p.boardFiles.roster = none)
    (hNoReb : p.taskIndex.rebuilding = false)
    (hNow : p.env.now = 100)
    (hExp : p.controlFiles.claimExpiresAt 1 = 130)
    (hMem : p.controlFiles.multiTakeover.members = [MultiTakeoverProgress.readySlot 1 .deliver]) :
    let q : ProdState := clockCut p (lapseMember p 0 (MultiTakeoverProgress.readySlot 1 .deliver)) 30
    ProdStep cfg p q ∧
    ProdWellFormed cfg q ∧
    q.controlFiles.claimExpiresAt 1 = 130 ∧
    q.taskIndex.rows = p.taskIndex.rows ∧
    (readView p).taskList = some [⟨1, 3, 1, false, 2⟩] ∧
    (readView q).taskList = some [⟨1, 3, 1, true, 2⟩] := by
  intro q
  have hStep : ProdStep cfg p q := (expire_at_deadline (i := 0)
    (m := MultiTakeoverProgress.readySlot 1 .deliver) (by simp [hMem]) rfl
    (by change p.controlFiles.claimExpiresAt 1 ≤ _; omega) pub hNoIss hGate ready).1
  have hWFq := (prod_step_refines_unified hWF hStep).1
  have hRows : p.taskIndex.rows = [⟨1, 3, true, 1, 2, 130, 2⟩] := by
    have hSync := hWF.indexSynced hNoReb
    simp [hSync, projectTasks, hSolo, authoritativeTaskRows, authoritativeRowOfSlot, hMem,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot, hExp]
  have hListP : (readView p).taskList = some [⟨1, 3, 1, false, 2⟩] := by
    simp [readView, hNoReb, hRows, renderVisibleList, hNow]
  have hListQ : (readView q).taskList = some [⟨1, 3, 1, true, 2⟩] := by
    simp [q, clockCut, readView, hNoReb, hRows, renderVisibleList, hNow]
  exact ⟨hStep, hWFq, hExp, rfl, hListP, hListQ⟩

/-- Live heartbeat renewal theorem (`PMQA-001` item 2):
with two held & live members (task 1 and task 2, both expiring at `130`),
ticking `+20` (`now = 120`), calling `evalProdWrite cfg p1 (.memberRenew 0 1 1)`
on task 1 (which is ALREADY `live = true` and keeps `gen = 1`!) genuinely
refreshes persisted `claimExpiresAt 1 := 150` while leaving sibling task 2 at
`130`; then ticking another `+20` (`now = 140 > 130`), `GET .../tasks` renders
task 1 as `lapsed = false` and sibling task 2 as `lapsed = true`! -/
theorem renew_refreshes_claimExpiresAt_and_keeps_visibleClaim_live
    {cfg : UnifiedConfig} {p : ProdState}
    (hWF : ProdWellFormed cfg p)
    (hNoIss : p.boardFiles.issueSys = none)
    (hGate : p.boardFiles.reviewGateCleared = true)
    (pub : p.controlFiles.recoveryLeasePending = false)
    (hSolo : p.boardFiles.roster = none)
    (hNoReb : p.taskIndex.rebuilding = false)
    (ready : WritesReady (project p).control)
    (hNow : p.env.now = 100)
    (hTTL : p.env.leaseTTL = 30)
    (hExp1 : p.controlFiles.claimExpiresAt 1 = 130)
    (hExp2 : p.controlFiles.claimExpiresAt 2 = 130)
    (hMt : p.controlFiles.multiTakeover =
      { MultiTakeoverModel.initialState MultiTakeoverProgress.witnessBounds [.deliver, .deliver] 1 with
        members := [MultiTakeoverProgress.readySlot 1 .deliver, MultiTakeoverProgress.readySlot 2 .deliver] }) :
    ∃ p1 p2 p3 : ProdState,
      ProdStep cfg p p1 ∧
      evalProdWrite cfg p1 (.memberRenew 0 1 1) = .accepted p2 ∧
      ProdStep cfg p1 p2 ∧
      ProdStep cfg p2 p3 ∧
      p2.controlFiles.claimExpiresAt 1 = 150 ∧
      p2.controlFiles.claimExpiresAt 2 = 130 ∧
      (readView p).taskList = some [⟨1, 3, 1, false, 2⟩, ⟨2, 3, 1, false, 2⟩] ∧
      (readView p3).taskList = some [⟨1, 3, 1, false, 2⟩, ⟨2, 3, 1, true, 2⟩] := by
  let p1 : ProdState := { p with env := { p.env with now := p.env.now + 20 } }
  have hS1 : ProdStep cfg p p1 := .tickClock 20 (.before (by
    intro m hm _
    simp [hMt] at hm
    rcases hm with rfl | rfl <;> simp [MultiTakeoverProgress.readySlot,
      MultiTakeoverProgress.reviewSlot, hExp1, hExp2, hNow])
    (by simp [hMt, MultiTakeoverModel.initialState])
    (by simp [hMt, MultiTakeoverModel.initialState]))
  have hWF1 := (prod_step_refines_unified hWF hS1).1
  have hOk : step ServerClaim.M p1.controlFiles.multiTakeover.bounds.claimParams
      (ServerClaim.enc (MultiTakeoverProgress.readySlot 1 .deliver).claim)
      ⟨"renew", [natV 1, natV 1]⟩ =
      some (ServerClaim.enc { (MultiTakeoverProgress.readySlot 1 .deliver).claim with live := true }) := by
    rw [ServerClaim.step_renew]
    simp [p1, hMt, MultiTakeoverModel.initialState, MultiTakeoverProgress.witnessBounds,
      MultiTakeoverModel.MultiBounds.claimParams, MultiTakeoverProgress.readySlot,
      MultiTakeoverProgress.reviewSlot, ServerClaim.Holder]
  let m1' : MultiTakeoverModel.MemberSlot :=
    { MultiTakeoverProgress.readySlot 1 .deliver with
      claim := { (MultiTakeoverProgress.readySlot 1 .deliver).claim with live := true } }
  let mt2 : MultiTakeoverModel.MultiState :=
    { p1.controlFiles.multiTakeover with
      members := MultiTakeoverModel.setSlot p1.controlFiles.multiTakeover.members 0 m1' }
  let p2 : ProdState := applyUnifiedToProd p1 (some 1) { project p1 with multiTakeover := mt2 }
  have hAcc2 : evalProdWrite cfg p1 (.memberRenew 0 1 1) = .accepted p2 := by
    unfold evalProdWrite
    have hr : WritesReady (project p1).control := ready
    simp only [hr, not_true_eq_false, ↓reduceIte]
    simp only [p1, hNoIss, Option.isSome_none, Bool.false_eq_true, ↓reduceIte, hGate,
      Bool.not_true, Bool.and_false]
    have hGet0 : p.controlFiles.multiTakeover.members[0]? =
        some (MultiTakeoverProgress.readySlot 1 .deliver) := by simp [hMt]
    rw [hGet0]
    dsimp only
    rw [show step ServerClaim.M p.controlFiles.multiTakeover.bounds.claimParams _ _ = _ from hOk]
    rfl
  have hE1' : p2.controlFiles.claimExpiresAt 1 = 150 := by
    simp [p2, p1, mt2, m1', applyUnifiedToProd, updateClaimExpiry, projectTasks, project, hSolo, hMt, hNow, hTTL,
      MultiTakeoverModel.setSlot, MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  have hE2' : p2.controlFiles.claimExpiresAt 2 = 130 := by
    simp [p2, p1, mt2, m1', applyUnifiedToProd, updateClaimExpiry, projectTasks, project, hSolo, hMt, hExp2, leaseRefresh, recoveryCut,
      MultiTakeoverModel.setSlot, MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  have hNoReb2 : p2.taskIndex.rebuilding = false := by
    simp [p2, p1, applyUnifiedToProd, markReplay, hNoReb]
  have hMems2 : p2.controlFiles.multiTakeover.members =
      [MultiTakeoverProgress.readySlot 1 .deliver, MultiTakeoverProgress.readySlot 2 .deliver] := by
    simp [p2, p1, mt2, m1', applyUnifiedToProd, hMt, MultiTakeoverModel.setSlot,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot]
  have hRef2 := evalProdWrite_accepted_refines_prodStep hWF1 hAcc2
  have hS2 : ProdStep cfg p1 p2 := by
    exact hRef2.1.resolve_left (fun h => by cases h.2)
  have hWF2 := hRef2.2.1
  let p3 := clockCut p2 (lapseMember p2 1 (MultiTakeoverProgress.readySlot 2 .deliver)) 20
  have hNow2 : p2.env.now = 120 := by
    simp [p2, p1, applyUnifiedToProd, hNow]
  have hS3 : ProdStep cfg p2 p3 := (expire_at_deadline (i := 1) (p := p2)
    (m := MultiTakeoverProgress.readySlot 2 .deliver) (by simp [hMems2]) rfl
    (by change p2.controlFiles.claimExpiresAt 2 ≤ _; omega) (by simpa [p2,p1,applyUnifiedToProd,markReplay,journalAfterWrite,ControlFileSurface.recoveryLeasePending,RecoveryPlan.pending,RecoveryPlan.retry] using pub) hNoIss hGate ready).1
  have hRows2 : p2.taskIndex.rows = [⟨1, 3, true, 1, 2, 150, 2⟩, ⟨2, 3, true, 1, 2, 130, 2⟩] := by
    have hSync := hWF2.indexSynced hNoReb2
    have hSolo : p2.boardFiles.roster = none := hSolo
    simp [hSync, projectTasks, hSolo, authoritativeTaskRows, authoritativeRowOfSlot, hMems2,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot, hE1', hE2']
  have hList0 : (readView p).taskList = some [⟨1, 3, 1, false, 2⟩, ⟨2, 3, 1, false, 2⟩] := by
    have hSync := hWF.indexSynced hNoReb
    simp [readView, hNoReb, hSync, projectTasks, hSolo, authoritativeTaskRows, authoritativeRowOfSlot, hMt,
      MultiTakeoverProgress.readySlot, MultiTakeoverProgress.reviewSlot, hExp1, hExp2,
      renderVisibleList, hNow]
  have hList3 : (readView p3).taskList = some [⟨1, 3, 1, false, 2⟩, ⟨2, 3, 1, true, 2⟩] := by
    simp [p3, clockCut, readView, hNoReb2, hRows2, renderVisibleList, hNow2]
  exact ⟨p1, p2, p3, hS1, hAcc2, hS2, hS3, hE1', hE2', hList0, hList3⟩

end KanderFormal.Proofs.UnifiedWorkflowRefinement

import KanderFormal.Proofs.ArchivePruneComposition

/-! Multi-run backup-settlement and acyclic crash-restart convergence proofs
for `Machines.ArchivePrune` (`internal/board/prune.go` and `prune_kernel.go`).

Models the exact two-phase production restart sequence of `pruneArchived`:
1. `multiRestart_settleBackups_reaches_settled` (`settleCompactionBackups`):
   from ANY consistent multi-run crash cut `s`, restarting executes
   `restorePrimary → removeBackupForKept` on surviving `backupOnly` runs,
   `removeBackupForKept` on surviving `both` runs, and `removeBackupAfterRun`
   on orphan backups, reaching an explicit `BackupsSettled sSettled` state
   (`receipt = 0` for every surviving compacted run; `receipt = 3` for every
   removed run).
2. `acyclic_removable_multi_run_restart_converges`: under acyclic `prev` and
   per-run disk removability `∀ i, okFn i = true`, from `sSettled` each
   surviving compacted run re-runs `backupReceipt → removePrimaryReceipt`,
   removes copies, deletes successors strictly before predecessors (deriving
   `liveReferrerOf = false` from actual successor deletion to unlock
   `clearReferrer` and `removeRunOk`), clears intents, and converges every
   run `i : Fin N` to `isConverged = true`. -/
namespace KanderFormal.Proofs.ArchivePruneRecovery

open KanderFormal KanderFormal.Machines.ArchivePrune
open KanderFormal.Proofs.ArchivePrune KanderFormal.Proofs.ArchivePruneComposition

private abbrev M := archivePruneMachine

/-- Post-`settleCompactionBackups` invariant matching `internal/board/prune.go:150`
and `prune_kernel.go:294-314`: every surviving compacted run has its primary
compaction receipt restored and backup removed (`receipt = 0`), and every
removed run has its orphan backup removed (`receipt = 3`). -/
def RunBackupSettled (x : AP) : Prop :=
  (x.runPresent = true → x.hadReceipt = true → x.receipt = 0) ∧
  (x.runPresent = false → x.receipt = 3)

def BackupsSettled {N : Nat} (s : Fin N → AP) : Prop :=
  ∀ i : Fin N, RunBackupSettled (s i)

private theorem settle_one_backup {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunBackupSettled v ∧
      v.runPresent = (s i).runPresent ∧
      v.copiesPresent = (s i).copiesPresent ∧
      v.stuck = false ∧
      v.hadFailure = false := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  suffices h : ∀ x : AP, Good x → x.stuck = false → x.hadFailure = false →
      ∃ v : AP, MultiReachable prev p okFn (upd s i x) (upd s i v) ∧
        RunBackupSettled v ∧ v.runPresent = x.runPresent ∧ v.copiesPresent = x.copiesPresent ∧
        v.stuck = false ∧ v.hadFailure = false by
    obtain ⟨v, hreach, hs, hrun, hcop, hst, hfl⟩ := h (s i) hgood hstk hfail
    rw [heq] at hreach
    exact ⟨v, hreach, hs, hrun, hcop, hst, hfl⟩
  intro x hgx hsx hfx
  obtain ⟨hrec, hsurv, huncomp, _, _, _, hrunf, _, hconv⟩ := hgx
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hsx hfx hrec hsurv huncomp hrunf hconv
  subst hsx; subst hfx
  cases ip
  · have ⟨_, _, hrun, _, hr3, _, _⟩ := hconv rfl; subst hrun; subst hr3
    exact ⟨_, MultiReachable.refl _, ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl⟩
  · cases run
    · cases hr
      · have hr3 : rec = 3 := huncomp rfl; subst hr3
        exact ⟨_, MultiReachable.refl _, ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl⟩
      · rcases hrunf rfl with rfl | rfl
        · let x0 : AP := ⟨true, prw, true, 2, cop, false, ref, false, false⟩
          let x1 : AP := ⟨true, prw, true, 3, cop, false, ref, false, false⟩
          have hst1 : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
            rw [← upd_upd x0 x1]
            exact MultiStep.removeBackupAfterRun i true (by simp [upd, x0, x1]; cases prw <;> cases cop <;> cases ref <;> rfl)
          exact ⟨x1, MultiReachable.step hst1 (MultiReachable.refl _), ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl⟩
        · exact ⟨_, MultiReachable.refl _, ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl⟩
    · cases hr
      · exact ⟨_, MultiReachable.refl _, ⟨(fun _ h => by cases h), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl⟩
      · have hne3 : rec ≠ 3 := hsurv rfl rfl
        have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
        rcases hr012 with rfl | rfl | rfl
        · exact ⟨_, MultiReachable.refl _, ⟨(fun _ _ => rfl), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl⟩
        · let x1 : AP := ⟨true, prw, true, 1, cop, true, ref, false, false⟩
          let x0 : AP := ⟨true, prw, true, 0, cop, true, ref, false, false⟩
          have hs1 : MultiStep prev p okFn (upd s i x1) (upd s i x0) := by
            rw [← upd_upd x1 x0]
            exact MultiStep.removeBackupForKept i true (by simp [upd, x1, x0]; cases prw <;> cases cop <;> cases ref <;> rfl)
          exact ⟨x0, MultiReachable.step hs1 (MultiReachable.refl _), ⟨(fun _ _ => rfl), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl⟩
        · let x2 : AP := ⟨true, prw, true, 2, cop, true, ref, false, false⟩
          let x1 : AP := ⟨true, prw, true, 1, cop, true, ref, false, false⟩
          let x0 : AP := ⟨true, prw, true, 0, cop, true, ref, false, false⟩
          have hs1 : MultiStep prev p okFn (upd s i x2) (upd s i x1) := by
            rw [← upd_upd x2 x1]
            exact MultiStep.restorePrimary i true (by simp [upd, x2, x1]; cases prw <;> cases cop <;> cases ref <;> rfl)
          have hs2 : MultiStep prev p okFn (upd s i x1) (upd s i x0) := by
            rw [← upd_upd x1 x0]
            exact MultiStep.removeBackupForKept i true (by simp [upd, x1, x0]; cases prw <;> cases cop <;> cases ref <;> rfl)
          exact ⟨x0, MultiReachable.step hs1 (MultiReachable.step hs2 (MultiReachable.refl _)), ⟨(fun _ _ => rfl), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl⟩

private theorem settle_backups_list {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      (∀ j : Fin N, RunBackupSettled (s j) → RunBackupSettled (s' j)) ∧
      (∀ j : Fin N, j ∈ l → RunBackupSettled (s' j)) ∧
      (∀ j : Fin N, (s' j).runPresent = (s j).runPresent ∧ (s' j).copiesPresent = (s j).copiesPresent) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, (fun _ h => h), (fun _ h => by cases h), (fun _ => ⟨rfl, rfl⟩), hno_err⟩
  | cons i rest ih =>
    obtain ⟨v, hreach1, hvset, hvrun, hvcop, hvstk, hvfail⟩ := settle_one_backup s hc i (hno_err i).1 (hno_err i).2
    have hc1 : MultiConsistent prev (upd s i v) := multiReachable_preserves_consistency hc hreach1
    have hpres1 : ∀ j : Fin N, RunBackupSettled (s j) → RunBackupSettled (upd s i v j) := by
      intro j hj; by_cases hji : j = i
      · subst hji; simpa [upd] using hvset
      · simpa [upd, hji] using hj
    have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
      intro j; by_cases hji : j = i
      · subst hji; simp [upd, hvstk, hvfail]
      · simp [upd, hji]; exact hno_err j
    obtain ⟨s', hreach2, hc', hpres2, hrest', hrc2, herr'⟩ := ih (upd s i v) hc1 herr1
    refine ⟨s', multiReachable_trans hreach1 hreach2, hc',
      (fun j hj => hpres2 j (hpres1 j hj)), (fun j hj => ?_), (fun j => ?_), herr'⟩
    · rcases List.mem_cons.mp hj with rfl | hm
      · exact hpres2 j (by simpa [upd] using hvset)
      · exact hrest' j hm
    · obtain ⟨hr2, hc2⟩ := hrc2 j
      by_cases hji : j = i
      · subst hji; simp [upd, hvrun, hvcop] at hr2 hc2; exact ⟨hr2, hc2⟩
      · simp [upd, hji] at hr2 hc2; exact ⟨hr2, hc2⟩

/-- First production restart phase (`settleCompactionBackups` in
`internal/board/prune.go:150`): from ANY consistent multi-run crash cut `s`,
restarting (`multiRestart prev s`) executes `restorePrimary →
removeBackupForKept` on surviving `backupOnly` runs, `removeBackupForKept` on
surviving `both` runs, and `removeBackupAfterRun` on orphan backups, reaching
a consistent `BackupsSettled` state while preserving `runPresent` and
`copiesPresent` across all `N` runs. -/
theorem multiRestart_settleBackups_reaches_settled {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    {s : Fin N → AP} (hc : MultiConsistent prev s) :
    ∃ sSettled : Fin N → AP,
      MultiReachable prev p okFn (multiRestart prev s) sSettled ∧
      MultiConsistent prev sSettled ∧
      BackupsSettled sSettled ∧
      (∀ i : Fin N, (sSettled i).runPresent = (s i).runPresent ∧
        (sSettled i).copiesPresent = (s i).copiesPresent ∧
        (sSettled i).stuck = false ∧ (sSettled i).hadFailure = false) := by
  let s0 := multiRestart prev s
  have hc0 : MultiConsistent prev s0 := multiRestart_preserves_consistency hc
  have herr0 : ∀ j : Fin N, (s0 j).stuck = false ∧ (s0 j).hadFailure = false := fun _ => ⟨rfl, rfl⟩
  obtain ⟨sSettled, hreach, hcS, _, hall, hrc, herr⟩ := settle_backups_list (List.finRange N) s0 hc0 herr0
  exact ⟨sSettled, hreach, hcS, (fun i => hall i (List.mem_finRange i)),
    fun i => ⟨(hrc i).1, (hrc i).2, (herr i).1, (herr i).2⟩⟩

/-! ## Acyclic removable multi-run crash-restart convergence via backup settlement -/

private def RunRemovedClean (x : AP) : Prop :=
  x.pruneReceiptWritten = true ∧
  x.copiesPresent = false ∧
  x.runPresent = false ∧
  x.hasLiveReferrer = false ∧
  x.receipt = 3 ∧
  x.stuck = false ∧
  x.hadFailure = false

private theorem runRemovedClean_implies_backupSettled {x : AP} (h : RunRemovedClean x) :
    RunBackupSettled x :=
  ⟨(fun hr => by rw [h.2.2.1] at hr; cases hr), (fun _ => h.2.2.2.2.1)⟩

private theorem finish_one_settled_run {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
    (hset : RunBackupSettled (s i))
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false)
    (hnoRef : liveReferrerOf prev s i = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunRemovedClean v ∧
      v.intentPresent = (s i).intentPresent := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have hnoRef_same : ∀ x : AP, x.runPresent = (s i).runPresent →
      liveReferrerOf prev (upd s i x) i = false := by
    intro x hxeq; rw [liveReferrerOf_upd_same_runPresent prev s i i x hxeq]; exact hnoRef
  have hmain : ∀ x : AP, Good x → RunBackupSettled x → x.stuck = false → x.hadFailure = false →
      x.runPresent = (s i).runPresent →
      ∃ v : AP, MultiReachable prev p okFn (upd s i x) (upd s i v) ∧
        RunRemovedClean v ∧ v.intentPresent = x.intentPresent := by
    intro x hgx hsetx hsx hfx hrx
    have hnoX : liveReferrerOf prev (upd s i x) i = false := hnoRef_same x hrx
    obtain ⟨hrec, _, huncomp, hdel, hord, hrefx, _, hpre, hconv⟩ := hgx
    obtain ⟨hset_live, hset_gone⟩ := hsetx
    cases x with | mk ip prw hr rec cop run ref stk fail =>
    simp only at hsx hfx hrx hrec huncomp hdel hord hrefx hpre hconv hset_live hset_gone
    subst hsx; subst hfx
    cases ip
    · clear hrx
      have ⟨hprw, hcop, hrun, hlr, hr3, _, _⟩ := hconv rfl; subst_vars
      exact ⟨_, MultiReachable.refl _, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
    · cases run
      · have hcop : cop = false := hord rfl
        have hlr : ref = false := hrefx rfl
        have hprw : prw = true := hdel (Or.inr rfl)
        have hr3 : rec = 3 := hset_gone rfl
        subst_vars
        exact ⟨_, MultiReachable.refl _, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
      · have finishFromReady : ∀ (hr' ref' : Bool),
            let xR : AP := ⟨true, true, hr', if hr' then 2 else 3, false, true, ref', false, false⟩
            ∃ v : AP, MultiReachable prev p okFn (upd s i xR) (upd s i v) ∧
              RunRemovedClean v ∧ v.intentPresent = true := by
          intro hr' ref' xR
          have hnoR : liveReferrerOf prev (upd s i xR) i = false := hnoRef_same xR hrx
          let xNoRef : AP := ⟨true, true, hr', if hr' then 2 else 3, false, true, false, false, false⟩
          have hStepRef : MultiReachable prev p okFn (upd s i xR) (upd s i xNoRef) := by
            cases ref'
            · exact MultiReachable.refl _
            · rw [← upd_upd xR xNoRef]
              refine MultiReachable.step (MultiStep.clearReferrer i hnoR ?_) (MultiReachable.refl _)
              simp [upd, xR, xNoRef]; cases hr' <;> rfl
          have hnoNR : liveReferrerOf prev (upd s i xNoRef) i = false := hnoRef_same xNoRef hrx
          let xGone : AP := ⟨true, true, hr', if hr' then 2 else 3, false, false, false, false, false⟩
          have hStepRm : MultiStep prev p okFn (upd s i xNoRef) (upd s i xGone) := by
            rw [← upd_upd xNoRef xGone]
            refine MultiStep.removeRunOk i (hok i) ?_
            simp [upd, hnoNR, xNoRef, xGone]; cases hr' <;> rfl
          cases hr'
          · exact ⟨xGone, multiReachable_trans hStepRef (MultiReachable.step hStepRm (MultiReachable.refl _)),
              ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
          · let xFin : AP := ⟨true, true, true, 3, false, false, false, false, false⟩
            have hStepBkp : MultiStep prev p okFn (upd s i xGone) (upd s i xFin) := by
              rw [← upd_upd xGone xFin]
              exact MultiStep.removeBackupAfterRun i true (by simp [upd, xGone, xFin]; rfl)
            exact ⟨xFin, multiReachable_trans hStepRef (MultiReachable.step hStepRm (MultiReachable.step hStepBkp (MultiReachable.refl _))),
              ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
        have finishFromCopies : ∀ (hr' cop' ref' : Bool),
            let xC : AP := ⟨true, true, hr', if hr' then 2 else 3, cop', true, ref', false, false⟩
            ∃ v : AP, MultiReachable prev p okFn (upd s i xC) (upd s i v) ∧
              RunRemovedClean v ∧ v.intentPresent = true := by
          intro hr' cop' ref' xC
          cases cop'
          · exact finishFromReady hr' ref'
          · let xR : AP := ⟨true, true, hr', if hr' then 2 else 3, false, true, ref', false, false⟩
            have hStepCop : MultiStep prev p okFn (upd s i xC) (upd s i xR) := by
              rw [← upd_upd xC xR]
              refine MultiStep.removeCopies i true ?_
              simp [upd, xC, xR]; cases hr' <;> cases ref' <;> rfl
            obtain ⟨v, hreach, hclean, hipv⟩ := finishFromReady hr' ref'
            exact ⟨v, MultiReachable.step hStepCop hreach, hclean, hipv⟩
        cases hr
        · have hr3 : rec = 3 := huncomp rfl; subst hr3
          cases prw
          · have ⟨_, _, hcop, _, hlr, _, _⟩ := hpre rfl; subst hcop; subst hlr
            let x0 : AP := ⟨true, false, false, 3, true, true, false, false, false⟩
            let x1 : AP := ⟨true, true, false, 3, true, true, false, false, false⟩
            have hStepW : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
              rw [← upd_upd x0 x1]
              refine MultiStep.writePruneReceipt i false ?_
              simp [upd, hnoX, x0, x1]; rfl
            obtain ⟨v, hreach, hclean, hipv⟩ := finishFromCopies false true false
            exact ⟨v, MultiReachable.step hStepW hreach, hclean, hipv⟩
          · exact finishFromCopies false cop ref
        · have hprw : prw = true := by
            cases prw
            · have := hpre rfl; simp at this
            · rfl
          have hr0 : rec = 0 := hset_live rfl rfl
          subst hprw; subst hr0
          -- Surviving compacted run MUST re-run backupReceipt -> removePrimaryReceipt from primary (0).
          let x0 : AP := ⟨true, true, true, 0, cop, true, ref, false, false⟩
          let x1 : AP := ⟨true, true, true, 1, cop, true, ref, false, false⟩
          let x2 : AP := ⟨true, true, true, 2, cop, true, ref, false, false⟩
          have h1 : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
            rw [← upd_upd x0 x1]; refine MultiStep.backupReceipt i true ?_
            simp [upd, x0, x1]; cases cop <;> cases ref <;> rfl
          have h2 : MultiStep prev p okFn (upd s i x1) (upd s i x2) := by
            rw [← upd_upd x1 x2]; refine MultiStep.removePrimaryReceipt i true ?_
            simp [upd, x1, x2]; cases cop <;> cases ref <;> rfl
          obtain ⟨v, hreach, hclean, hipv⟩ := finishFromCopies true cop ref
          exact ⟨v, MultiReachable.step h1 (MultiReachable.step h2 hreach), hclean, hipv⟩
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  obtain ⟨v, hreach, hclean, hipv⟩ := hmain (s i) hgood hset hstk hfail rfl
  rw [heq] at hreach
  exact ⟨v, hreach, hclean, hipv⟩

private theorem clear_rank_layer {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (rank : Fin N → Nat) (hrank : ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (k : Nat) (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s) (hset : BackupsSettled s)
    (hclean_hi : ∀ j : Fin N, k < rank j → RunRemovedClean (s j))
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      BackupsSettled s' ∧
      (∀ j : Fin N, RunRemovedClean (s j) → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, j ∈ l → rank j = k → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, hset, (fun _ h => h), (fun _ h => by cases h), hno_err⟩
  | cons i rest ih =>
    by_cases hri : rank i = k
    · have hnoRef : liveReferrerOf prev s i = false := by
        rw [liveReferrerOf_eq_false_iff]; intro r hpr
        have hgt : k < rank r := by have := hrank r i hpr; omega
        exact (hclean_hi r hgt).2.2.1
      obtain ⟨v, hreach1, hvclean, _⟩ := finish_one_settled_run hok s hc i (hset i) (hno_err i).1 (hno_err i).2 hnoRef
      have hc1 : MultiConsistent prev (upd s i v) := multiReachable_preserves_consistency hc hreach1
      have hset1 : BackupsSettled (upd s i v) := by
        intro j; by_cases hji : j = i
        · subst hji; simpa [upd] using runRemovedClean_implies_backupSettled hvclean
        · simpa [upd, hji] using hset j
      have hpres1 : ∀ j : Fin N, RunRemovedClean (s j) → RunRemovedClean (upd s i v j) := by
        intro j hj; by_cases hji : j = i
        · subst hji; simpa [upd] using hvclean
        · simpa [upd, hji] using hj
      have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
        intro j; by_cases hji : j = i
        · subst hji; simp [upd, hvclean.2.2.2.2.2.1, hvclean.2.2.2.2.2.2]
        · simp [upd, hji]; exact hno_err j
      obtain ⟨s', hreach2, hc', hset', hpres2, hrest', herr'⟩ :=
        ih (upd s i v) hc1 hset1 (fun j hj => hpres1 j (hclean_hi j hj)) herr1
      refine ⟨s', multiReachable_trans hreach1 hreach2, hc', hset',
        fun j hj => hpres2 j (hpres1 j hj), fun j hj hrj => ?_, herr'⟩
      rcases List.mem_cons.mp hj with rfl | hmem
      · exact hpres2 j (by simpa [upd] using hvclean)
      · exact hrest' j hmem hrj
    · obtain ⟨s', hreach2, hc', hset', hpres2, hrest', herr'⟩ := ih s hc hset hclean_hi hno_err
      refine ⟨s', hreach2, hc', hset', hpres2, fun j hj hrj => ?_, herr'⟩
      rcases List.mem_cons.mp hj with rfl | hmem
      · exact False.elim (hri hrj)
      · exact hrest' j hmem hrj

private def maxRank {N : Nat} (rank : Fin N → Nat) : List (Fin N) → Nat
  | [] => 0
  | i :: rest => Nat.max (rank i) (maxRank rank rest)

private theorem rank_le_maxRank {N : Nat} (rank : Fin N → Nat) {l : List (Fin N)} {i : Fin N}
    (h : i ∈ l) : rank i ≤ maxRank rank l := by
  induction l with
  | nil => cases h
  | cons x rest ih =>
    rcases List.mem_cons.mp h with rfl | hm
    · exact Nat.le_max_left _ _
    · exact Nat.le_trans (ih hm) (Nat.le_max_right _ _)

private theorem clear_ranks_down {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (rank : Fin N → Nat) (hrank : ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (K : Nat) (hK : ∀ j : Fin N, rank j < K) (d : Nat) (hd : d ≤ K) (s : Fin N → AP)
    (hc : MultiConsistent prev s) (hset : BackupsSettled s)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      BackupsSettled s' ∧
      (∀ j : Fin N, K - d ≤ rank j → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction d with
  | zero =>
    refine ⟨s, MultiReachable.refl s, hc, hset, fun j hj => ?_, hno_err⟩
    have := hK j; omega
  | succ d' ih =>
    obtain ⟨s1, hr1, hc1, hset1, hclean1, herr1⟩ := ih (by omega)
    obtain ⟨s2, hr2, hc2, hset2, hpres2, hlayer2, herr2⟩ :=
      clear_rank_layer hok rank hrank (K - (d' + 1)) (List.finRange N) s1 hc1 hset1
        (fun j hj => hclean1 j (by omega)) herr1
    refine ⟨s2, multiReachable_trans hr1 hr2, hc2, hset2, fun j hj => ?_, herr2⟩
    by_cases heq : rank j = K - (d' + 1)
    · exact hlayer2 j (List.mem_finRange j) heq
    · exact hpres2 j (hclean1 j (by omega))

private theorem clear_intents_list {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (l : List (Fin N)) (s : Fin N → AP)
    (hclean : ∀ j : Fin N, RunRemovedClean (s j)) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      (∀ j : Fin N, RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s j).intentPresent = false → (s' j).intentPresent = false) ∧
      (∀ j : Fin N, j ∈ l → (s' j).intentPresent = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hclean, (fun _ h => h), (fun _ h => by cases h)⟩
  | cons i rest ih =>
    cases hip : (s i).intentPresent
    · obtain ⟨s', hr, hc', hpres, hrest⟩ := ih s hclean
      refine ⟨s', hr, hc', hpres, fun j hj => ?_⟩
      rcases List.mem_cons.mp hj with rfl | hm
      · exact hpres j hip
      · exact hrest j hm
    · obtain ⟨hprw, hcop, hrun, hlr, hrec, hstk, hfail⟩ := hclean i
      let v : AP := { s i with intentPresent := false }
      have hst : step M p (enc (s i)) ⟨"clearIntent", []⟩ = some (enc v) := by
        rw [step_clearIntent p (s i) (by omega)]
        simp [hip, hfail, hstk, hcop, hrun, hlr, hrec, v]
      have hall : ∀ j : Fin N, (s j).hadFailure = false ∧ (s j).stuck = false ∧ (s j).runPresent = false :=
        fun j => ⟨(hclean j).2.2.2.2.2.2, (hclean j).2.2.2.2.2.1, (hclean j).2.2.1⟩
      have hstep : MultiStep prev p okFn s (upd s i v) := MultiStep.clearIntent i hall hst
      have hclean1 : ∀ j : Fin N, RunRemovedClean (upd s i v j) := by
        intro j; by_cases hji : j = i
        · subst hji; simpa [upd, v, RunRemovedClean] using hclean j
        · simp [upd, hji, hclean j]
      obtain ⟨s', hr2, hc', hpres2, hrest⟩ := ih (upd s i v) hclean1
      refine ⟨s', MultiReachable.step hstep hr2, hc', fun j hj => ?_, fun j hj => ?_⟩
      · apply hpres2 j
        by_cases hji : j = i
        · subst hji; simp [upd, v]
        · simp [upd, hji, hj]
      · rcases List.mem_cons.mp hj with rfl | hm
        · exact hpres2 j (by simp [upd, v])
        · exact hrest j hm

/-- Under explicit cleanability conditions:
1. Acyclic `PreviousRunID` dependency graph (`∃ rank, ∀ r t, prev r = some t → rank t < rank r`), and
2. Every planned run directory is removable on disk (`∀ i, okFn i = true`),
restarting from ANY consistent multi-run crash cut `s` (`s0 := multiRestart prev s`)
FIRST executes the production `settleCompactionBackups` phase (`restorePrimary →
removeBackupForKept` for surviving `backupOnly` runs, `removeBackupForKept` for
`both`, `removeBackupAfterRun` for orphan backups) to reach an explicit
`BackupsSettled sSettled` state, and THEN re-backs up receipts, removes copies,
deletes successors before predecessors (deriving `liveReferrerOf = false` from
actual successor deletion to unlock `clearReferrer` and `removeRunOk`), clears
all pending intents, and converges EVERY run `i : Fin N` to `isConverged = true`. -/
theorem acyclic_removable_multi_run_restart_converges {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    {s : Fin N → AP}
    (hc : MultiConsistent prev s)
    (hacyc : ∃ rank : Fin N → Nat, ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (hok : ∀ i : Fin N, okFn i = true) :
    ∃ sSettled sFin : Fin N → AP,
      MultiReachable prev p okFn (multiRestart prev s) sSettled ∧
      BackupsSettled sSettled ∧
      MultiReachable prev p okFn sSettled sFin ∧
      MultiConsistent prev sFin ∧
      ∀ i : Fin N, evalQuery M p (enc (sFin i)) isConvergedQuery = some (boolV true) := by
  obtain ⟨rank, hrank⟩ := hacyc
  obtain ⟨sSettled, hrSettle, hcS, hsetS, hmetaS⟩ := multiRestart_settleBackups_reaches_settled (p := p) (okFn := okFn) hc
  have herrS : ∀ j : Fin N, (sSettled j).stuck = false ∧ (sSettled j).hadFailure = false :=
    fun j => ⟨(hmetaS j).2.2.1, (hmetaS j).2.2.2⟩
  let K := maxRank rank (List.finRange N) + 1
  have hK : ∀ j : Fin N, rank j < K := fun j =>
    Nat.lt_succ_of_le (rank_le_maxRank rank (List.mem_finRange j))
  obtain ⟨sMid, hrMid, _, _, hcleanMid, _⟩ :=
    clear_ranks_down hok rank hrank K hK K (Nat.le_refl K) sSettled hcS hsetS herrS
  obtain ⟨sFin, hrFin, hcleanFin, _, hintFin⟩ :=
    clear_intents_list (List.finRange N) sMid (fun j => hcleanMid j (by omega))
  have hrPost : MultiReachable prev p okFn sSettled sFin := multiReachable_trans hrMid hrFin
  refine ⟨sSettled, sFin, hrSettle, hsetS, hrPost, multiReachable_preserves_consistency hcS hrPost, fun i => ?_⟩
  obtain ⟨_, hcop, hrun, hlr, hrec, _, _⟩ := hcleanFin i
  have hip : (sFin i).intentPresent = false := hintFin i (List.mem_finRange i)
  cases hxi : sFin i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hip hcop hrun hlr hrec
  subst hip; subst hcop; subst hrun; subst hlr; subst hrec
  rfl

def audited : List Lean.Name := [
  ``multiRestart_settleBackups_reaches_settled,
  ``acyclic_removable_multi_run_restart_converges
]

end KanderFormal.Proofs.ArchivePruneRecovery

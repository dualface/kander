import KanderFormal.Proofs.ArchivePruneComposition

/-! Whole-round staged production-barrier restart & convergence proofs for
`Machines.ArchivePrune` (`internal/board/prune.go` and `prune_kernel.go`).

Refines the exact six whole-round barriers of `pruneArchived` across an
arbitrary finite set of `N` archived review runs (`Fin N`) linked by
`PreviousRunID` (`prev : Fin N → Option (Fin N)`):
1. Barrier 1 (`settleCompactionBackups`, `prune.go:150` -> `BackupsSettled`):
   every surviving compacted run settles `backupOnly`/`both` back to
   `primary (0)` via `restorePrimary → removeBackupForKept`, and every orphan
   backup settles to `absent (3)` via `removeBackupAfterRun`.
2. Barrier 2a (`writePruneReceipts`, `prune.go:180` -> `PruneReceiptsWritten`):
   every candidate run whose card prune receipt was not yet persisted executes
   `writePruneReceipt` (with true `liveReferrerOf` and arbitrary `hasRecFn i`),
   completing ALL card prune receipts BEFORE ANY `backupReceipt` fires
   (`BackupsSettled` still holds for every run, and already-written runs keep
   their settled `receipt` unchanged).
3. Barrier 2b (`backupAndRemoveCompactionReceipt`, `prune.go:204-214` ->
   `ReceiptsPrepared`): ONLY after `PruneReceiptsWritten` holds for ALL `N`
   runs, every surviving compacted run executes `backupReceipt →
   removePrimaryReceipt` (`0 → 1 → 2`), without deleting any copy or run dir.
4. Barrier 3 (`plan.runCopies` removal, `prune.go:231-237` ->
   `CopiesRemovedAll`): ONLY after `ReceiptsPrepared` holds for ALL `N` runs,
   every surviving run removes its card-side copies (`removeCopies`), while
   EVERY run's `runPresent` remains unchanged (zero run directories removed
   before all copies are gone).
5. Barrier 4 (`removePruneRunsWithKernel`, `prune_kernel.go:388-487` ->
   `RunRemovedClean`): ONLY after Barriers 1-3 complete for ALL `N` runs, runs
   are deleted in topological successor-before-predecessor order, deriving
   `liveReferrerOf = false` from actual successor deletion to unlock
   `clearReferrer` and `removeRunOk`, then `removeBackupAfterRun` (or on
   `okFn r = false`, triggering `removeRunFailReplan` keeping `r` and all
   transitive predecessors and restoring primary compaction receipts).
6. Barrier 5 (`clearPruneIntents`, `prune.go:325` -> `isConverged = true`):
   once every run has `runPresent = false, copiesPresent = false, receipt = 3,
   stuck = false, hadFailure = false`, clears all pending intents. -/
namespace KanderFormal.Proofs.ArchivePruneRecovery

open KanderFormal KanderFormal.Machines.ArchivePrune
open KanderFormal.Proofs.ArchivePrune KanderFormal.Proofs.ArchivePruneComposition

private abbrev M := archivePruneMachine

/-! ## Production barrier invariants -/

/-- Barrier 1 (`settleCompactionBackups`): surviving compacted runs are back at
`primary (0)` and removed runs have `receipt = absent (3)`. -/
def RunBackupSettled (x : AP) : Prop :=
  (x.runPresent = true → x.hadReceipt = true → x.receipt = 0) ∧
  (x.runPresent = false → x.receipt = 3)

def BackupsSettled {N : Nat} (s : Fin N → AP) : Prop :=
  ∀ i : Fin N, RunBackupSettled (s i)

/-- Barrier 2a (`writePruneReceipts`, `prune.go:180`): every candidate run has
its card-side prune receipt written (`pruneReceiptWritten = true`), while EVERY
surviving compacted run still holds its primary compaction receipt (`receipt = 0`,
`BackupsSettled` still holds — zero `backupReceipt` has fired yet). -/
def RunPruneReceiptWritten (x : AP) : Prop :=
  x.pruneReceiptWritten = true ∧ RunBackupSettled x

def PruneReceiptsWritten {N : Nat} (s : Fin N → AP) : Prop :=
  ∀ i : Fin N, RunPruneReceiptWritten (s i)

/-- Barrier 2b (`backupAndRemoveCompactionReceipt`, `prune.go:204-214`):
every run has `pruneReceiptWritten = true`, every surviving compacted run has
moved its receipt to `backupOnly (2)` (uncompacted at `absent (3)`), and every
already-removed run has `receipt = absent (3)`. -/
def RunReceiptPrepared (x : AP) : Prop :=
  x.pruneReceiptWritten = true ∧
  (x.runPresent = true → x.receipt = if x.hadReceipt then 2 else 3) ∧
  (x.runPresent = false → x.receipt = 3)

def ReceiptsPrepared {N : Nat} (s : Fin N → AP) : Prop :=
  ∀ i : Fin N, RunReceiptPrepared (s i)

/-- Barrier 3 (all card-side copies removed before ANY run directory deletion):
every run satisfies `RunReceiptPrepared` and has `copiesPresent = false`. -/
def RunCopiesRemoved (x : AP) : Prop :=
  RunReceiptPrepared x ∧ x.copiesPresent = false

def CopiesRemovedAll {N : Nat} (s : Fin N → AP) : Prop :=
  ∀ i : Fin N, RunCopiesRemoved (s i)

/-- Barrier 4 (`removePruneRunsWithKernel`): run directory and backup removed,
zero failures, ready for `clearIntent`. -/
def RunRemovedClean (x : AP) : Prop :=
  x.pruneReceiptWritten = true ∧
  x.copiesPresent = false ∧
  x.runPresent = false ∧
  x.hasLiveReferrer = false ∧
  x.receipt = 3 ∧
  x.stuck = false ∧
  x.hadFailure = false

private theorem runRemovedClean_implies_copiesRemoved {x : AP} (h : RunRemovedClean x) :
    RunCopiesRemoved x :=
  ⟨⟨h.1, (fun hr => by rw [h.2.2.1] at hr; cases hr), (fun _ => h.2.2.2.2.1)⟩, h.2.1⟩

/-! ## Barrier 1: Whole-round `settleCompactionBackups` -/

private theorem settle_one_backup {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunBackupSettled v ∧
      v.runPresent = (s i).runPresent ∧
      v.copiesPresent = (s i).copiesPresent ∧
      v.intentPresent = (s i).intentPresent ∧
      v.hadReceipt = (s i).hadReceipt ∧
      v.hasLiveReferrer = (s i).hasLiveReferrer ∧
      v.pruneReceiptWritten = (s i).pruneReceiptWritten ∧
      v.stuck = false ∧
      v.hadFailure = false := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  suffices h : ∀ x : AP, Good x → x.stuck = false → x.hadFailure = false →
      ∃ v : AP, MultiReachable prev p okFn (upd s i x) (upd s i v) ∧
        RunBackupSettled v ∧ v.runPresent = x.runPresent ∧ v.copiesPresent = x.copiesPresent ∧
        v.intentPresent = x.intentPresent ∧ v.hadReceipt = x.hadReceipt ∧
        v.hasLiveReferrer = x.hasLiveReferrer ∧ v.pruneReceiptWritten = x.pruneReceiptWritten ∧
        v.stuck = false ∧ v.hadFailure = false by
    obtain ⟨v, hreach, hs, hrun, hcop, hip, hhr, href, hprw, hst, hfl⟩ := h (s i) hgood hstk hfail
    rw [heq] at hreach
    exact ⟨v, hreach, hs, hrun, hcop, hip, hhr, href, hprw, hst, hfl⟩
  intro x hgx hsx hfx
  obtain ⟨hrec, hsurv, huncomp, _, _, _, hrunf, _, hconv⟩ := hgx
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hsx hfx hrec hsurv huncomp hrunf hconv
  subst hsx; subst hfx
  cases ip
  · have ⟨_, _, hrun, _, hr3, _, _⟩ := hconv rfl; subst hrun; subst hr3
    exact ⟨_, MultiReachable.refl _, ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
  · cases run
    · cases hr
      · have hr3 : rec = 3 := huncomp rfl; subst hr3
        exact ⟨_, MultiReachable.refl _, ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      · rcases hrunf rfl with rfl | rfl
        · let x0 : AP := ⟨true, prw, true, 2, cop, false, ref, false, false⟩
          let x1 : AP := ⟨true, prw, true, 3, cop, false, ref, false, false⟩
          have hst1 : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
            rw [← upd_upd x0 x1]
            exact MultiStep.removeBackupAfterRun i true (by simp [upd, x0, x1]; cases prw <;> cases cop <;> cases ref <;> rfl)
          exact ⟨x1, MultiReachable.step hst1 (MultiReachable.refl _), ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
        · exact ⟨_, MultiReachable.refl _, ⟨(fun h => by cases h), (fun _ => rfl)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
    · cases hr
      · exact ⟨_, MultiReachable.refl _, ⟨(fun _ h => by cases h), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
      · have hne3 : rec ≠ 3 := hsurv rfl rfl
        have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
        rcases hr012 with rfl | rfl | rfl
        · exact ⟨_, MultiReachable.refl _, ⟨(fun _ _ => rfl), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
        · let x1 : AP := ⟨true, prw, true, 1, cop, true, ref, false, false⟩
          let x0 : AP := ⟨true, prw, true, 0, cop, true, ref, false, false⟩
          have hs1 : MultiStep prev p okFn (upd s i x1) (upd s i x0) := by
            rw [← upd_upd x1 x0]
            exact MultiStep.removeBackupForKept i true (by simp [upd, x1, x0]; cases prw <;> cases cop <;> cases ref <;> rfl)
          exact ⟨x0, MultiReachable.step hs1 (MultiReachable.refl _), ⟨(fun _ _ => rfl), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩
        · let x2 : AP := ⟨true, prw, true, 2, cop, true, ref, false, false⟩
          let x1 : AP := ⟨true, prw, true, 1, cop, true, ref, false, false⟩
          let x0 : AP := ⟨true, prw, true, 0, cop, true, ref, false, false⟩
          have hs1 : MultiStep prev p okFn (upd s i x2) (upd s i x1) := by
            rw [← upd_upd x2 x1]
            exact MultiStep.restorePrimary i true (by simp [upd, x2, x1]; cases prw <;> cases cop <;> cases ref <;> rfl)
          have hs2 : MultiStep prev p okFn (upd s i x1) (upd s i x0) := by
            rw [← upd_upd x1 x0]
            exact MultiStep.removeBackupForKept i true (by simp [upd, x1, x0]; cases prw <;> cases cop <;> cases ref <;> rfl)
          exact ⟨x0, MultiReachable.step hs1 (MultiReachable.step hs2 (MultiReachable.refl _)), ⟨(fun _ _ => rfl), (fun h => by cases h)⟩, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩

private theorem settle_backups_list {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      (∀ j : Fin N, RunBackupSettled (s j) → RunBackupSettled (s' j)) ∧
      (∀ j : Fin N, j ∈ l → RunBackupSettled (s' j)) ∧
      (∀ j : Fin N, (s' j).runPresent = (s j).runPresent ∧ (s' j).copiesPresent = (s j).copiesPresent ∧
        (s' j).intentPresent = (s j).intentPresent ∧ (s' j).hadReceipt = (s j).hadReceipt ∧
        (s' j).hasLiveReferrer = (s j).hasLiveReferrer ∧ (s' j).pruneReceiptWritten = (s j).pruneReceiptWritten) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, (fun _ h => h), (fun _ h => by cases h),
      (fun _ => ⟨rfl, rfl, rfl, rfl, rfl, rfl⟩), hno_err⟩
  | cons i rest ih =>
    obtain ⟨v, hreach1, hvset, hvrun, hvcop, hvip, hvhr, hvref, hvprw, hvstk, hvfail⟩ :=
      settle_one_backup s hc i (hno_err i).1 (hno_err i).2
    have hc1 := multiReachable_preserves_consistency hc hreach1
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
    · obtain ⟨hr2, hc2, hi2, hh2, href2, hprw2⟩ := hrc2 j
      by_cases hji : j = i
      · subst hji; simp [upd, hvrun, hvcop, hvip, hvhr, hvref, hvprw] at hr2 hc2 hi2 hh2 href2 hprw2
        exact ⟨hr2, hc2, hi2, hh2, href2, hprw2⟩
      · simp [upd, hji] at hr2 hc2 hi2 hh2 href2 hprw2; exact ⟨hr2, hc2, hi2, hh2, href2, hprw2⟩

/-! ## Barrier 2a: Whole-round `writePruneReceipts` (before ANY `backupReceipt`) -/

private theorem write_one_prune_receipt {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hasRecFn : Fin N → Bool) (s : Fin N → AP)
    (hc : MultiConsistent prev s) (i : Fin N) (hset : RunBackupSettled (s i))
    (href_sync : (s i).hasLiveReferrer = if (s i).pruneReceiptWritten then liveReferrerOf prev s i else false)
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunPruneReceiptWritten v ∧
      ((s i).pruneReceiptWritten = true → v.receipt = (s i).receipt ∧ v.hadReceipt = (s i).hadReceipt) ∧
      v.hadReceipt = (if (s i).pruneReceiptWritten then (s i).hadReceipt else hasRecFn i) ∧
      v.runPresent = (s i).runPresent ∧
      v.copiesPresent = (s i).copiesPresent ∧
      v.intentPresent = (s i).intentPresent ∧
      v.hasLiveReferrer = liveReferrerOf prev s i ∧
      v.stuck = false ∧
      v.hadFailure = false := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  cases hxi : s i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hset href_sync hstk hfail hgood
  subst hstk; subst hfail
  cases prw
  · obtain ⟨_, _, _, _, _, _, _, hpre, hconv⟩ := hgood
    have hip : ip = true := by
      cases ip
      · have := hconv rfl; simp at this
      · rfl
    have ⟨hhr, hrec, hcop, hrun, hlr, _, _⟩ := hpre rfl
    subst hip; subst hhr; subst hrec; subst hcop; subst hrun; subst hlr
    let x0 : AP := ⟨true, false, false, 3, true, true, false, false, false⟩
    have hlr_eq : liveReferrerOf prev (upd s i x0) i = liveReferrerOf prev s i :=
      liveReferrerOf_upd_same_runPresent prev s i i x0 (by simp [hxi, x0])
    let x1 : AP := ⟨true, true, hasRecFn i, if hasRecFn i then 0 else 3, true, true, liveReferrerOf prev s i, false, false⟩
    have hsW : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
      rw [← upd_upd x0 x1]
      refine MultiStep.writePruneReceipt i (hasRecFn i) ?_
      simp only [upd, ↓reduceIte, hlr_eq, x0, x1]
      cases hasRecFn i <;> cases liveReferrerOf prev s i <;> rfl
    have hstart : upd s i x0 = s := by dsimp [x0]; rw [← hxi]; exact heq
    have hreach : MultiReachable prev p okFn s (upd s i x1) := by
      have h1 := MultiReachable.step hsW (MultiReachable.refl _)
      rw [hstart] at h1; exact h1
    have hset1 : RunBackupSettled x1 :=
      ⟨(fun _ hhr1 => by dsimp [x1] at hhr1 ⊢; simp [hhr1]), (fun h => by cases h)⟩
    exact ⟨x1, hreach, ⟨rfl, hset1⟩, (fun h => by simp at h),
      (by simp [x1]), (by simp [x1]), (by simp [x1]), (by simp [x1]), rfl, rfl, rfl⟩
  · exact ⟨s i, by rw [heq]; exact MultiReachable.refl s,
      ⟨by rw [hxi], by rw [hxi]; exact hset⟩,
      (fun _ => ⟨by rw [hxi], by rw [hxi]⟩), by simp [hxi],
      by rw [hxi], by rw [hxi], by rw [hxi],
      by rw [hxi]; simpa using href_sync, by rw [hxi], by rw [hxi]⟩

private theorem write_prune_receipts_list {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hasRecFn : Fin N → Bool) (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s) (hset : BackupsSettled s)
    (href_sync : ∀ j : Fin N, (s j).hasLiveReferrer = if (s j).pruneReceiptWritten then liveReferrerOf prev s j else false)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      BackupsSettled s' ∧
      (∀ j : Fin N, (s j).pruneReceiptWritten = true →
        (s' j).pruneReceiptWritten = true ∧ (s' j).receipt = (s j).receipt ∧ (s' j).hadReceipt = (s j).hadReceipt) ∧
      (∀ j : Fin N, j ∈ l →
        (s' j).pruneReceiptWritten = true ∧
        (s' j).hadReceipt = if (s j).pruneReceiptWritten then (s j).hadReceipt else hasRecFn j) ∧
      (∀ j : Fin N, (s' j).hasLiveReferrer = if (s' j).pruneReceiptWritten then liveReferrerOf prev s' j else false) ∧
      (∀ j : Fin N, (s' j).runPresent = (s j).runPresent ∧ (s' j).copiesPresent = (s j).copiesPresent ∧
        (s' j).intentPresent = (s j).intentPresent) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, hset, (fun _ h => ⟨h, rfl, rfl⟩), (fun _ h => by cases h),
      href_sync, (fun _ => ⟨rfl, rfl, rfl⟩), hno_err⟩
  | cons i rest ih =>
    obtain ⟨v, hreach1, hvprw, hvkeep, hvhr, hvrun, hvcop, hvip, hvref, hvstk, hvfail⟩ :=
      write_one_prune_receipt hasRecFn s hc i (hset i) (href_sync i) (hno_err i).1 (hno_err i).2
    have hc1 := multiReachable_preserves_consistency hc hreach1
    have hset1 : BackupsSettled (upd s i v) := by
      intro j; by_cases hji : j = i
      · subst hji; simpa [upd] using hvprw.2
      · simpa [upd, hji] using hset j
    have href1 : ∀ j : Fin N, (upd s i v j).hasLiveReferrer =
        if (upd s i v j).pruneReceiptWritten then liveReferrerOf prev (upd s i v) j else false := by
      intro j
      rw [liveReferrerOf_upd_same_runPresent prev s i j v hvrun]
      by_cases hji : j = i
      · subst hji; simp [upd, hvprw.1, hvref]
      · simpa [upd, hji] using href_sync j
    have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
      intro j; by_cases hji : j = i
      · subst hji; simp [upd, hvstk, hvfail]
      · simp [upd, hji]; exact hno_err j
    obtain ⟨s', hreach2, hc', hset', hkeep2, hrest', hrs2, hrc2, herr'⟩ :=
      ih (upd s i v) hc1 hset1 href1 herr1
    refine ⟨s', multiReachable_trans hreach1 hreach2, hc', hset', (fun j hj => ?_), (fun j hj => ?_),
      hrs2, (fun j => ?_), herr'⟩
    · by_cases hji : j = i
      · subst hji
        have ⟨hprw2, hrec2, hhr2⟩ := hkeep2 j (by simp [upd, hvprw.1])
        have ⟨hrec1, hhr1⟩ := hvkeep hj
        exact ⟨hprw2, by simpa [upd, hrec1] using hrec2, by simpa [upd, hhr1] using hhr2⟩
      · have ⟨hprw2, hrec2, hhr2⟩ := hkeep2 j (by simpa [upd, hji] using hj)
        simpa [upd, hji] using (⟨hprw2, hrec2, hhr2⟩ : _ ∧ _ ∧ _)
    · by_cases hji : j = i
      · subst hji
        have ⟨hprw2, _, hhr2⟩ := hkeep2 j (by simp [upd, hvprw.1])
        exact ⟨hprw2, by simpa [upd, hvhr] using hhr2⟩
      · rcases List.mem_cons.mp hj with rfl | hm
        · exact False.elim (hji rfl)
        · simpa [upd, hji] using hrest' j hm
    · obtain ⟨hr2, hc2, hi2⟩ := hrc2 j
      by_cases hji : j = i
      · subst hji; simp [upd, hvrun, hvcop, hvip] at hr2 hc2 hi2; exact ⟨hr2, hc2, hi2⟩
      · simp [upd, hji] at hr2 hc2 hi2; exact ⟨hr2, hc2, hi2⟩

/-! ## Barrier 2b: Whole-round `backupAndRemoveCompactionReceipt` (after ALL prune receipts) -/

private theorem backup_one_compaction_receipt {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
    (hprw : RunPruneReceiptWritten (s i))
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunReceiptPrepared v ∧
      v.runPresent = (s i).runPresent ∧
      v.copiesPresent = (s i).copiesPresent ∧
      v.intentPresent = (s i).intentPresent ∧
      v.hadReceipt = (s i).hadReceipt ∧
      v.hasLiveReferrer = (s i).hasLiveReferrer ∧
      v.stuck = false ∧
      v.hadFailure = false := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  obtain ⟨hpw, hset_live, hset_gone⟩ := hprw
  cases hxi : s i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hpw hset_live hset_gone hstk hfail hgood
  subst hstk; subst hfail; subst hpw
  cases run
  · have hr3 : rec = 3 := hset_gone rfl; subst hr3
    exact ⟨s i, by rw [heq]; exact MultiReachable.refl s,
      by rw [hxi]; exact ⟨rfl, (fun h => by cases h), (fun _ => rfl)⟩,
      by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi]⟩
  · cases hr
    · have hr3 : rec = 3 := hgood.2.2.1 rfl; subst hr3
      exact ⟨s i, by rw [heq]; exact MultiReachable.refl s,
        by rw [hxi]; exact ⟨rfl, (fun _ => rfl), (fun h => by cases h)⟩,
        by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi]⟩
    · have hip : ip = true := by
        cases ip
        · have := hgood.2.2.2.2.2.2.2.2 rfl; simp at this
        · rfl
      have hr0 : rec = 0 := hset_live rfl rfl
      subst hip; subst hr0
      let x0 : AP := ⟨true, true, true, 0, cop, true, ref, false, false⟩
      let x1 : AP := ⟨true, true, true, 1, cop, true, ref, false, false⟩
      let x2 : AP := ⟨true, true, true, 2, cop, true, ref, false, false⟩
      have hs1 : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
        rw [← upd_upd x0 x1]; refine MultiStep.backupReceipt i true ?_
        simp [upd, x0, x1]; cases cop <;> cases ref <;> rfl
      have hs2 : MultiStep prev p okFn (upd s i x1) (upd s i x2) := by
        rw [← upd_upd x1 x2]; refine MultiStep.removePrimaryReceipt i true ?_
        simp [upd, x1, x2]; cases cop <;> cases ref <;> rfl
      have hstart : upd s i x0 = s := by dsimp [x0]; rw [← hxi]; exact heq
      have hreach : MultiReachable prev p okFn s (upd s i x2) := by
        have h1 := MultiReachable.step hs1 (MultiReachable.step hs2 (MultiReachable.refl _))
        rw [hstart] at h1; exact h1
      exact ⟨x2, hreach, ⟨rfl, (fun _ => rfl), (fun h => by cases h)⟩,
        by simp [x2], by simp [x2], by simp [x2], by simp [x2], by simp [x2], rfl, rfl⟩

private theorem backup_compaction_receipts_list {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s)
    (hset : ∀ j : Fin N, RunReceiptPrepared (s j) ∨ RunPruneReceiptWritten (s j))
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      (∀ j : Fin N, RunReceiptPrepared (s j) → RunReceiptPrepared (s' j)) ∧
      (∀ j : Fin N, j ∈ l → RunReceiptPrepared (s' j)) ∧
      (∀ j : Fin N, (s' j).runPresent = (s j).runPresent ∧ (s' j).copiesPresent = (s j).copiesPresent ∧
        (s' j).intentPresent = (s j).intentPresent ∧ (s' j).hadReceipt = (s j).hadReceipt ∧
        (s' j).hasLiveReferrer = (s j).hasLiveReferrer) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, (fun _ h => h), (fun _ h => by cases h),
      (fun _ => ⟨rfl, rfl, rfl, rfl, rfl⟩), hno_err⟩
  | cons i rest ih =>
    rcases hset i with halready | hprw
    · obtain ⟨s', hreach2, hc', hpres2, hrest', hrc2, herr'⟩ := ih s hc hset hno_err
      refine ⟨s', hreach2, hc', hpres2, (fun j hj => ?_), hrc2, herr'⟩
      rcases List.mem_cons.mp hj with rfl | hm
      · exact hpres2 j halready
      · exact hrest' j hm
    · obtain ⟨v, hreach1, hvprep, hvrun, hvcop, hvip, hvhr, hvref, hvstk, hvfail⟩ :=
        backup_one_compaction_receipt s hc i hprw (hno_err i).1 (hno_err i).2
      have hc1 := multiReachable_preserves_consistency hc hreach1
      have hset1 : ∀ j : Fin N, RunReceiptPrepared (upd s i v j) ∨ RunPruneReceiptWritten (upd s i v j) := by
        intro j; by_cases hji : j = i
        · subst hji; exact Or.inl (by simpa [upd] using hvprep)
        · simpa [upd, hji] using hset j
      have hpres1 : ∀ j : Fin N, RunReceiptPrepared (s j) → RunReceiptPrepared (upd s i v j) := by
        intro j hj; by_cases hji : j = i
        · subst hji; simpa [upd] using hvprep
        · simpa [upd, hji] using hj
      have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
        intro j; by_cases hji : j = i
        · subst hji; simp [upd, hvstk, hvfail]
        · simp [upd, hji]; exact hno_err j
      obtain ⟨s', hreach2, hc', hpres2, hrest', hrc2, herr'⟩ := ih (upd s i v) hc1 hset1 herr1
      refine ⟨s', multiReachable_trans hreach1 hreach2, hc',
        (fun j hj => hpres2 j (hpres1 j hj)), (fun j hj => ?_), (fun j => ?_), herr'⟩
      · rcases List.mem_cons.mp hj with rfl | hm
        · exact hpres2 j (by simpa [upd] using hvprep)
        · exact hrest' j hm
      · obtain ⟨hr2, hc2, hi2, hh2, href2⟩ := hrc2 j
        by_cases hji : j = i
        · subst hji; simp [upd, hvrun, hvcop, hvip, hvhr, hvref] at hr2 hc2 hi2 hh2 href2
          exact ⟨hr2, hc2, hi2, hh2, href2⟩
        · simp [upd, hji] at hr2 hc2 hi2 hh2 href2
          exact ⟨hr2, hc2, hi2, hh2, href2⟩

/-! ## Barrier 3: Whole-round `plan.runCopies` removal (before ANY run deletion) -/

private theorem remove_copies_one {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
    (hprep : RunReceiptPrepared (s i))
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunCopiesRemoved v ∧
      v.runPresent = (s i).runPresent ∧
      v.intentPresent = (s i).intentPresent ∧
      v.hadReceipt = (s i).hadReceipt ∧
      v.hasLiveReferrer = (s i).hasLiveReferrer ∧
      v.stuck = false ∧
      v.hadFailure = false := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  obtain ⟨hprw, hrlive, hrgone⟩ := hprep
  cases hxi : s i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hstk hfail hprw hrlive hrgone hgood
  subst hstk; subst hfail; subst hprw
  cases cop
  · exact ⟨s i, by rw [heq]; exact MultiReachable.refl s,
      ⟨by rw [hxi]; exact ⟨rfl, hrlive, hrgone⟩, by rw [hxi]⟩,
      by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi], by rw [hxi]⟩
  · have hrun : run = true := by
      cases run
      · have := hgood.2.2.2.2.1 rfl; cases this
      · rfl
    have hip : ip = true := by
      cases ip
      · have := hgood.2.2.2.2.2.2.2.2 rfl; simp at this
      · rfl
    subst hrun; subst hip
    have hrec_eq : rec = if hr then 2 else 3 := hrlive rfl
    subst hrec_eq
    let x0 : AP := ⟨true, true, hr, if hr then 2 else 3, true, true, ref, false, false⟩
    let x1 : AP := ⟨true, true, hr, if hr then 2 else 3, false, true, ref, false, false⟩
    have hstep : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
      rw [← upd_upd x0 x1]
      refine MultiStep.removeCopies i true ?_
      simp [upd, x0, x1]; cases hr <;> cases ref <;> rfl
    have hreach : MultiReachable prev p okFn s (upd s i x1) := by
      have hstart : upd s i x0 = s := by dsimp [x0]; rw [← hxi]; exact heq
      have h1 : MultiReachable prev p okFn (upd s i x0) (upd s i x1) :=
        MultiReachable.step hstep (MultiReachable.refl _)
      rw [hstart] at h1
      exact h1
    exact ⟨x1, hreach, ⟨⟨rfl, (fun _ => rfl), (fun h => by cases h)⟩, rfl⟩,
      rfl, rfl, rfl, rfl, rfl, rfl⟩

private theorem remove_copies_list {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s) (hprep : ReceiptsPrepared s)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      ReceiptsPrepared s' ∧
      (∀ j : Fin N, RunCopiesRemoved (s j) → RunCopiesRemoved (s' j)) ∧
      (∀ j : Fin N, j ∈ l → RunCopiesRemoved (s' j)) ∧
      (∀ j : Fin N, (s' j).runPresent = (s j).runPresent ∧
        (s' j).intentPresent = (s j).intentPresent ∧ (s' j).hadReceipt = (s j).hadReceipt ∧
        (s' j).hasLiveReferrer = (s j).hasLiveReferrer) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, hprep, (fun _ h => h), (fun _ h => by cases h),
      (fun _ => ⟨rfl, rfl, rfl, rfl⟩), hno_err⟩
  | cons i rest ih =>
    obtain ⟨v, hreach1, hvrem, hvrun, hvip, hvhr, hvref, hvstk, hvfail⟩ :=
      remove_copies_one s hc i (hprep i) (hno_err i).1 (hno_err i).2
    have hc1 := multiReachable_preserves_consistency hc hreach1
    have hprep1 : ReceiptsPrepared (upd s i v) := by
      intro j; by_cases hji : j = i
      · subst hji; simpa [upd] using hvrem.1
      · simpa [upd, hji] using hprep j
    have hpres1 : ∀ j : Fin N, RunCopiesRemoved (s j) → RunCopiesRemoved (upd s i v j) := by
      intro j hj; by_cases hji : j = i
      · subst hji; simpa [upd] using hvrem
      · simpa [upd, hji] using hj
    have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
      intro j; by_cases hji : j = i
      · subst hji; simp [upd, hvstk, hvfail]
      · simp [upd, hji]; exact hno_err j
    obtain ⟨s', hreach2, hc', hprep', hpres2, hrest', hrc2, herr'⟩ := ih (upd s i v) hc1 hprep1 herr1
    refine ⟨s', multiReachable_trans hreach1 hreach2, hc', hprep',
      (fun j hj => hpres2 j (hpres1 j hj)), (fun j hj => ?_), (fun j => ?_), herr'⟩
    · rcases List.mem_cons.mp hj with rfl | hm
      · exact hpres2 j (by simpa [upd] using hvrem)
      · exact hrest' j hm
    · obtain ⟨hr2, hi2, hh2, href2⟩ := hrc2 j
      by_cases hji : j = i
      · subst hji; simp [upd, hvrun, hvip, hvhr, hvref] at hr2 hi2 hh2 href2; exact ⟨hr2, hi2, hh2, href2⟩
      · simp [upd, hji] at hr2 hi2 hh2 href2; exact ⟨hr2, hi2, hh2, href2⟩

/-- Combined Barriers 1 -> 2a -> 2b -> 3 theorem (`settleCompactionBackups` ->
`writePruneReceipts` -> `backupAndRemoveCompactionReceipt` -> `plan.runCopies`
removal) across ALL `N` runs for ARBITRARY `okFn` and `hasRecFn : Fin N → Bool`:
- Barrier 1 reaches `BackupsSettled sSettled`;
- Barrier 2a writes ALL missing card prune receipts (`PruneReceiptsWritten
  sPruneRec`) BEFORE ANY `backupReceipt` fires (`BackupsSettled sPruneRec` still
  holds and every already-written run keeps its settled `receipt` unchanged);
- Barrier 2b moves ALL surviving compacted runs `primary → both → backupOnly`
  (`ReceiptsPrepared sPrepared`);
- Barrier 3 removes ALL card-side copies (`CopiesRemovedAll sCopies`) while
  preserving `runPresent` on every run (zero run directories deleted yet) and
  synchronizing `hasLiveReferrer = liveReferrerOf prev sCopies i`. -/
theorem multiRestart_staged_prepare_reaches_copies_removed {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    (hasRecFn : Fin N → Bool) {s : Fin N → AP} (hc : MultiConsistent prev s) :
    ∃ sSettled sPruneRec sPrepared sCopies : Fin N → AP,
      MultiReachable prev p okFn (multiRestart prev s) sSettled ∧
      BackupsSettled sSettled ∧
      MultiReachable prev p okFn sSettled sPruneRec ∧
      PruneReceiptsWritten sPruneRec ∧
      (∀ i : Fin N, (s i).pruneReceiptWritten = true → (sPruneRec i).receipt = (sSettled i).receipt) ∧
      MultiReachable prev p okFn sPruneRec sPrepared ∧
      ReceiptsPrepared sPrepared ∧
      MultiReachable prev p okFn sPrepared sCopies ∧
      CopiesRemovedAll sCopies ∧
      MultiConsistent prev sCopies ∧
      (∀ i : Fin N, (sCopies i).hasLiveReferrer = liveReferrerOf prev sCopies i) ∧
      (∀ i : Fin N, (sCopies i).runPresent = (s i).runPresent ∧
        (sCopies i).intentPresent = (s i).intentPresent ∧
        (sCopies i).hadReceipt = (if (s i).pruneReceiptWritten then (s i).hadReceipt else hasRecFn i) ∧
        (sCopies i).stuck = false ∧ (sCopies i).hadFailure = false) := by
  let s0 := multiRestart prev s
  have hc0 := multiRestart_preserves_consistency hc
  have hlr_eq : ∀ a b : Fin N → AP, (∀ j, (a j).runPresent = (b j).runPresent) →
      ∀ j, liveReferrerOf prev a j = liveReferrerOf prev b j := by
    intro a b hab j
    cases h : liveReferrerOf prev b j
    · rw [liveReferrerOf_eq_false_iff] at h ⊢; intro r hr; rw [hab r]; exact h r hr
    · rw [liveReferrerOf_eq_true_iff] at h ⊢; obtain ⟨r, hrr, hpr⟩ := h; exact ⟨r, by rw [hab r]; exact hrr, hpr⟩
  obtain ⟨sSettled, hr1, hc1, _, hset1, hmeta1, herr1⟩ :=
    settle_backups_list (List.finRange N) s0 hc0 (fun _ => ⟨rfl, rfl⟩)
  have hB1 : BackupsSettled sSettled := fun i => hset1 i (List.mem_finRange i)
  have href1 : ∀ j : Fin N, (sSettled j).hasLiveReferrer =
      if (sSettled j).pruneReceiptWritten then liveReferrerOf prev sSettled j else false := by
    intro j
    rw [(hmeta1 j).2.2.2.2.1, (hmeta1 j).2.2.2.2.2,
      hlr_eq sSettled s (fun k => (hmeta1 k).1) j]
    rfl
  obtain ⟨sPruneRec, hr2a, hc2a, hset2a, hkeep2a, hprw2a, href2a, hmeta2a, herr2a⟩ :=
    write_prune_receipts_list hasRecFn (List.finRange N) sSettled hc1 hB1 href1 herr1
  have hB2a : PruneReceiptsWritten sPruneRec := fun i => ⟨(hprw2a i (List.mem_finRange i)).1, hset2a i⟩
  obtain ⟨sPrepared, hr2b, hc2b, _, hprep2b, hmeta2b, herr2b⟩ :=
    backup_compaction_receipts_list (List.finRange N) sPruneRec hc2a (fun j => Or.inr (hB2a j)) herr2a
  have hB2b : ReceiptsPrepared sPrepared := fun i => hprep2b i (List.mem_finRange i)
  obtain ⟨sCopies, hr3, hc3, _, _, hcop3, hmeta3, herr3⟩ :=
    remove_copies_list (List.finRange N) sPrepared hc2b hB2b herr2b
  have hB3 : CopiesRemovedAll sCopies := fun i => hcop3 i (List.mem_finRange i)
  refine ⟨sSettled, sPruneRec, sPrepared, sCopies, hr1, hB1, hr2a, hB2a, ?_, hr2b, hB2b, hr3, hB3, hc3, ?_, fun i => ?_⟩
  · intro i hprw_i
    have hprw_s : (sSettled i).pruneReceiptWritten = true := (hmeta1 i).2.2.2.2.2.trans hprw_i
    exact (hkeep2a i hprw_s).2.1
  · intro i
    rw [(hmeta3 i).2.2.2, (hmeta2b i).2.2.2.2, href2a i, (hB2a i).1]
    simp only [↓reduceIte]
    exact hlr_eq sPruneRec sCopies (fun k => ((hmeta3 k).1.trans (hmeta2b k).1).symm) i
  · have hhr_pr : (sPruneRec i).hadReceipt =
        if (s i).pruneReceiptWritten then (s i).hadReceipt else hasRecFn i := by
      have h1 := (hprw2a i (List.mem_finRange i)).2
      rw [(hmeta1 i).2.2.2.2.2, (hmeta1 i).2.2.2.1] at h1
      exact h1
    exact ⟨(hmeta3 i).1.trans ((hmeta2b i).1.trans ((hmeta2a i).1.trans (hmeta1 i).1)),
      (hmeta3 i).2.1.trans ((hmeta2b i).2.2.1.trans ((hmeta2a i).2.2.trans (hmeta1 i).2.2.1)),
      (hmeta3 i).2.2.1.trans ((hmeta2b i).2.2.2.1.trans hhr_pr),
      (herr3 i).1, (herr3 i).2⟩

/-! ## Barrier 4 & 5: Dependency-ordered run removal & `clearIntent` convergence -/

private theorem remove_one_ready_run {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
    (hready : RunCopiesRemoved (s i))
    (hstk : (s i).stuck = false) (hfail : (s i).hadFailure = false)
    (hnoRef : liveReferrerOf prev s i = false) :
    ∃ v : AP,
      MultiReachable prev p okFn s (upd s i v) ∧
      RunRemovedClean v ∧
      v.intentPresent = (s i).intentPresent := by
  have hgood := hc.1 i
  have upd_upd : ∀ x y : AP, upd (upd s i x) i y = upd s i y := by
    intro x y; funext j; by_cases hj : j = i <;> simp [upd, hj]
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  have hnoRef_same : ∀ x : AP, x.runPresent = (s i).runPresent →
      liveReferrerOf prev (upd s i x) i = false := by
    intro x hxeq; rw [liveReferrerOf_upd_same_runPresent prev s i i x hxeq]; exact hnoRef
  obtain ⟨⟨hprw, hrlive, hrgone⟩, hcop⟩ := hready
  cases hxi : s i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hstk hfail hprw hrlive hrgone hcop hgood
  subst hstk; subst hfail; subst hprw; subst hcop
  cases run
  · have hlr : ref = false := hgood.2.2.2.2.2.1 rfl
    have hr3 : rec = 3 := hrgone rfl
    subst hlr; subst hr3
    exact ⟨s i, by rw [heq]; exact MultiReachable.refl s,
      by rw [hxi]; exact ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, by rw [hxi]⟩
  · have hip : ip = true := by
      cases ip
      · have := hgood.2.2.2.2.2.2.2.2 rfl; simp at this
      · rfl
    have hrec_eq : rec = if hr then 2 else 3 := hrlive rfl
    subst hip; subst hrec_eq
    let xR : AP := ⟨true, true, hr, if hr then 2 else 3, false, true, ref, false, false⟩
    have hnoR : liveReferrerOf prev (upd s i xR) i = false := hnoRef_same xR (by simp [hxi, xR])
    let xNoRef : AP := ⟨true, true, hr, if hr then 2 else 3, false, true, false, false, false⟩
    have hStepRef : MultiReachable prev p okFn (upd s i xR) (upd s i xNoRef) := by
      cases ref
      · exact MultiReachable.refl _
      · rw [← upd_upd xR xNoRef]
        refine MultiReachable.step (MultiStep.clearReferrer i hnoR ?_) (MultiReachable.refl _)
        simp [upd, xR, xNoRef]; cases hr <;> rfl
    have hnoNR : liveReferrerOf prev (upd s i xNoRef) i = false := hnoRef_same xNoRef (by simp [hxi, xNoRef])
    let xGone : AP := ⟨true, true, hr, if hr then 2 else 3, false, false, false, false, false⟩
    have hStepRm : MultiStep prev p okFn (upd s i xNoRef) (upd s i xGone) := by
      rw [← upd_upd xNoRef xGone]
      refine MultiStep.removeRunOk i (hok i) ?_
      simp [upd, hnoNR, xNoRef, xGone]; cases hr <;> rfl
    have hstart : upd s i xR = s := by dsimp [xR]; rw [← hxi]; exact heq
    cases hr
    · have hr0 := multiReachable_trans hStepRef (MultiReachable.step hStepRm (MultiReachable.refl _))
      rw [hstart] at hr0
      exact ⟨xGone, hr0, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, by simp [xGone]⟩
    · let xFin : AP := ⟨true, true, true, 3, false, false, false, false, false⟩
      have hStepBkp : MultiStep prev p okFn (upd s i xGone) (upd s i xFin) := by
        rw [← upd_upd xGone xFin]
        exact MultiStep.removeBackupAfterRun i true (by simp [upd, xGone, xFin]; rfl)
      have hr0 := multiReachable_trans hStepRef (MultiReachable.step hStepRm (MultiReachable.step hStepBkp (MultiReachable.refl _)))
      rw [hstart] at hr0
      exact ⟨xFin, hr0, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, by simp [xFin]⟩

private theorem clear_rank_layer {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (rank : Fin N → Nat) (hrank : ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (k : Nat) (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s) (hcop : CopiesRemovedAll s)
    (hclean_hi : ∀ j : Fin N, k < rank j → RunRemovedClean (s j))
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      CopiesRemovedAll s' ∧
      (∀ j : Fin N, RunRemovedClean (s j) → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, j ∈ l → rank j = k → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, hcop, (fun _ h => h), (fun _ h => by cases h), hno_err⟩
  | cons i rest ih =>
    by_cases hri : rank i = k
    · have hnoRef : liveReferrerOf prev s i = false := by
        rw [liveReferrerOf_eq_false_iff]; intro r hpr
        have hgt : k < rank r := by have := hrank r i hpr; omega
        exact (hclean_hi r hgt).2.2.1
      obtain ⟨v, hreach1, hvclean, _⟩ :=
        remove_one_ready_run hok s hc i (hcop i) (hno_err i).1 (hno_err i).2 hnoRef
      have hc1 := multiReachable_preserves_consistency hc hreach1
      have hcop1 : CopiesRemovedAll (upd s i v) := by
        intro j; by_cases hji : j = i
        · subst hji; simpa [upd] using runRemovedClean_implies_copiesRemoved hvclean
        · simpa [upd, hji] using hcop j
      have hpres1 : ∀ j : Fin N, RunRemovedClean (s j) → RunRemovedClean (upd s i v j) := by
        intro j hj; by_cases hji : j = i
        · subst hji; simpa [upd] using hvclean
        · simpa [upd, hji] using hj
      have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
        intro j; by_cases hji : j = i
        · subst hji; simp [upd, hvclean.2.2.2.2.2.1, hvclean.2.2.2.2.2.2]
        · simp [upd, hji]; exact hno_err j
      obtain ⟨s', hreach2, hc', hcop', hpres2, hrest', herr'⟩ :=
        ih (upd s i v) hc1 hcop1 (fun j hj => hpres1 j (hclean_hi j hj)) herr1
      refine ⟨s', multiReachable_trans hreach1 hreach2, hc', hcop',
        fun j hj => hpres2 j (hpres1 j hj), fun j hj hrj => ?_, herr'⟩
      rcases List.mem_cons.mp hj with rfl | hmem
      · exact hpres2 j (by simpa [upd] using hvclean)
      · exact hrest' j hmem hrj
    · obtain ⟨s', hreach2, hc', hcop', hpres2, hrest', herr'⟩ := ih s hc hcop hclean_hi hno_err
      refine ⟨s', hreach2, hc', hcop', hpres2, fun j hj hrj => ?_, herr'⟩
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
    (hc : MultiConsistent prev s) (hcop : CopiesRemovedAll s)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      CopiesRemovedAll s' ∧
      (∀ j : Fin N, K - d ≤ rank j → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction d with
  | zero =>
    refine ⟨s, MultiReachable.refl s, hc, hcop, fun j hj => ?_, hno_err⟩
    have := hK j; omega
  | succ d' ih =>
    obtain ⟨s1, hr1, hc1, hcop1, hclean1, herr1⟩ := ih (by omega)
    obtain ⟨s2, hr2, hc2, hcop2, hpres2, hlayer2, herr2⟩ :=
      clear_rank_layer hok rank hrank (K - (d' + 1)) (List.finRange N) s1 hc1 hcop1
        (fun j hj => hclean1 j (by omega)) herr1
    refine ⟨s2, multiReachable_trans hr1 hr2, hc2, hcop2, fun j hj => ?_, herr2⟩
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

/-- Full whole-round staged convergence theorem matching all 6 production
barriers of `pruneArchived` (`internal/board/prune.go:150-325`):
under acyclic `prev`, arbitrary `hasRecFn : Fin N → Bool`, and `∀ i, okFn i = true`,
restarting from ANY consistent multi-run crash cut `s` progresses explicitly through:
  `multiRestart prev s →* sSettled` (`BackupsSettled`)
  `→* sPruneRec` (`PruneReceiptsWritten`, all card prune receipts written BEFORE any `backupReceipt`)
  `→* sPrepared` (`ReceiptsPrepared`, all compaction receipts backed up & primaries removed)
  `→* sCopies` (`CopiesRemovedAll`, all copies gone, zero run dirs deleted yet)
  `→* sRuns` (topological `clearReferrer → removeRunOk → removeBackupAfterRun`)
  `→* sFin` (`clearIntent`, EVERY run `i : Fin N` satisfies `isConverged = true`). -/
theorem acyclic_removable_multi_run_restart_converges {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    (hasRecFn : Fin N → Bool) {s : Fin N → AP}
    (hc : MultiConsistent prev s)
    (hacyc : ∃ rank : Fin N → Nat, ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (hok : ∀ i : Fin N, okFn i = true) :
    ∃ sSettled sPruneRec sPrepared sCopies sRuns sFin : Fin N → AP,
      MultiReachable prev p okFn (multiRestart prev s) sSettled ∧
      BackupsSettled sSettled ∧
      MultiReachable prev p okFn sSettled sPruneRec ∧
      PruneReceiptsWritten sPruneRec ∧
      MultiReachable prev p okFn sPruneRec sPrepared ∧
      ReceiptsPrepared sPrepared ∧
      MultiReachable prev p okFn sPrepared sCopies ∧
      CopiesRemovedAll sCopies ∧
      (∀ i : Fin N, (sCopies i).runPresent = (s i).runPresent) ∧
      MultiReachable prev p okFn sCopies sRuns ∧
      (∀ i : Fin N, RunRemovedClean (sRuns i)) ∧
      MultiReachable prev p okFn sRuns sFin ∧
      MultiConsistent prev sFin ∧
      ∀ i : Fin N, evalQuery M p (enc (sFin i)) isConvergedQuery = some (boolV true) := by
  obtain ⟨rank, hrank⟩ := hacyc
  obtain ⟨sSettled, sPruneRec, sPrepared, sCopies, hr1, hB1, hr2a, hB2a, _, hr2b, hB2b, hr3, hB3, hc3, _, hmeta3⟩ :=
    multiRestart_staged_prepare_reaches_copies_removed (p := p) (okFn := okFn) hasRecFn hc
  have herr3 : ∀ j : Fin N, (sCopies j).stuck = false ∧ (sCopies j).hadFailure = false :=
    fun j => ⟨(hmeta3 j).2.2.2.1, (hmeta3 j).2.2.2.2⟩
  let K := maxRank rank (List.finRange N) + 1
  have hK : ∀ j : Fin N, rank j < K := fun j =>
    Nat.lt_succ_of_le (rank_le_maxRank rank (List.mem_finRange j))
  obtain ⟨sRuns, hr4, hc4, _, hclean4, _⟩ :=
    clear_ranks_down hok rank hrank K hK K (Nat.le_refl K) sCopies hc3 hB3 herr3
  have hcleanAll : ∀ i : Fin N, RunRemovedClean (sRuns i) := fun i => hclean4 i (by omega)
  obtain ⟨sFin, hr5, hcleanFin, _, hintFin⟩ := clear_intents_list (List.finRange N) sRuns hcleanAll
  refine ⟨sSettled, sPruneRec, sPrepared, sCopies, sRuns, sFin,
    hr1, hB1, hr2a, hB2a, hr2b, hB2b, hr3, hB3, (fun i => (hmeta3 i).1), hr4, hcleanAll, hr5,
    multiReachable_preserves_consistency hc4 hr5, fun i => ?_⟩
  obtain ⟨_, hcop, hrun, hlr, hrec, _, _⟩ := hcleanFin i
  have hip : (sFin i).intentPresent = false := hintFin i (List.mem_finRange i)
  cases hxi : sFin i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hip hcop hrun hlr hrec
  subst hip; subst hcop; subst hrun; subst hlr; subst hrec
  rfl

/-- Staged failure recovery theorem: from ANY consistent raw crash cut `s`
(including mixed mid-`writePruneReceipts` cuts and `backupOnly` cuts), when leaf
successor `r` (`prev r = some t`, `liveReferrerOf prev s r = false`) is
unremovable on disk (`okFn r = false`), restarting executes the EXACT SAME
Barriers 1 -> 2a -> 2b -> 3 (`sSettled →* sPruneRec →* sPrepared →* sCopies`),
then `removeRunFailReplan r` reaches `sKept` preserving BOTH `r` and `t`,
restoring `t`'s primary compaction receipt (`receipt = 0` when compacted),
refusing `clearIntent`, AND NO consistent trace from `multiRestart prev s` can
ever delete `r` or `t`. -/
theorem successor_failure_after_staged_restart_preserves_predecessor {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    (hasRecFn : Fin N → Bool) {s : Fin N → AP} {r t : Fin N}
    (hc : MultiConsistent prev s) (hpr : prev r = some t)
    (hok : okFn r = false)
    (hr_live : (s r).runPresent = true ∧ liveReferrerOf prev s r = false)
    (hanc_intent : ∀ a : Fin N, IsAncestorOf prev r a → (s a).intentPresent = true) :
    (∃ sSettled sPruneRec sPrepared sCopies sKept : Fin N → AP,
      MultiReachable prev p okFn (multiRestart prev s) sSettled ∧
      BackupsSettled sSettled ∧
      MultiReachable prev p okFn sSettled sPruneRec ∧
      PruneReceiptsWritten sPruneRec ∧
      MultiReachable prev p okFn sPruneRec sPrepared ∧
      ReceiptsPrepared sPrepared ∧
      MultiReachable prev p okFn sPrepared sCopies ∧
      CopiesRemovedAll sCopies ∧
      MultiStep prev p okFn sCopies sKept ∧
      MultiConsistent prev sKept ∧
      (sKept r).runPresent = true ∧
      (sKept t).runPresent = true ∧
      liveReferrerOf prev sKept t = true ∧
      (sKept t).hasLiveReferrer = true ∧
      (sKept t).stuck = true ∧
      (sKept t).hadFailure = true ∧
      (sKept t).receipt = (if (if (s t).pruneReceiptWritten then (s t).hadReceipt else hasRecFn t) then 0 else 3) ∧
      step M p (enc (sKept r)) ⟨"clearIntent", []⟩ = none ∧
      step M p (enc (sKept t)) ⟨"clearIntent", []⟩ = none) ∧
    (∀ sAny : Fin N → AP, MultiReachable prev p okFn (multiRestart prev s) sAny →
      (sAny r).runPresent = true ∧ (sAny t).runPresent = true) := by
  have hc0 := multiRestart_preserves_consistency hc
  have hanc_rt : IsAncestorOf prev r t := IsAncestorOf.step hpr (IsAncestorOf.refl t)
  refine ⟨?_, ?_⟩
  · obtain ⟨sSettled, sPruneRec, sPrepared, sCopies, hr1, hB1, hr2a, hB2a, _, hr2b, hB2b, hr3, hB3, hc3, href3, hmeta3⟩ :=
      multiRestart_staged_prepare_reaches_copies_removed (p := p) (okFn := okFn) hasRecFn hc
    have hnoRef_c : liveReferrerOf prev sCopies r = false := by
      rw [liveReferrerOf_eq_false_iff]; intro u hu
      rw [(hmeta3 u).1]; exact (liveReferrerOf_eq_false_iff prev s r).mp hr_live.2 u hu
    have hr_run_c : (sCopies r).runPresent = true := (hmeta3 r).1.trans hr_live.1
    have hr_ip_c : (sCopies r).intentPresent = true := (hmeta3 r).2.1.trans (hanc_intent r (IsAncestorOf.refl r))
    have hr_ready_c : (sCopies r).intentPresent = true ∧ (sCopies r).pruneReceiptWritten = true ∧
        (sCopies r).copiesPresent = false ∧ (sCopies r).runPresent = true ∧
        liveReferrerOf prev sCopies r = false ∧
        (if (sCopies r).hadReceipt = true then (sCopies r).receipt = 2 else (sCopies r).receipt = 3) := by
      refine ⟨hr_ip_c, (hB3 r).1.1, (hB3 r).2, hr_run_c, hnoRef_c, ?_⟩
      have hrec := (hB3 r).1.2.1 hr_run_c
      cases hhr : (sCopies r).hadReceipt <;> simp [hhr] at hrec ⊢ <;> exact hrec
    have hanc_c : ∀ a : Fin N, IsAncestorOf prev r a →
        (sCopies a).intentPresent = true ∧ (sCopies a).pruneReceiptWritten = true :=
      fun a ha => ⟨(hmeta3 a).2.1.trans (hanc_intent a ha), (hB3 a).1.1⟩
    have heq_mr : multiRestart prev sCopies = sCopies := by
      funext j
      have hprw := (hB3 j).1.1
      have hstk := (hmeta3 j).2.2.2.1
      have hfail := (hmeta3 j).2.2.2.2
      have href := href3 j
      cases hj : sCopies j
      simp only [hj] at hprw hstk hfail href
      simp [multiRestart, hj, hprw, hstk, hfail, href]
    have hres := (successor_failure_replan_preserves_predecessor_chain (p := p) (okFn := okFn)
      hc3 hpr hok hr_ready_c hanc_c).1
    rw [heq_mr] at hres
    obtain ⟨sKept, hstep, hcK, hrK, htK, hliveK, hrefK, hstkK, hfailK, hrecK, hciR, hciT⟩ := hres
    rw [(hmeta3 t).2.2.1] at hrecK
    exact ⟨sSettled, sPruneRec, sPrepared, sCopies, sKept, hr1, hB1, hr2a, hB2a, hr2b, hB2b, hr3, hB3,
      hstep, hcK, hrK, htK, hliveK, hrefK, hstkK, hfailK, hrecK, hciR, hciT⟩
  · intro sAny hreach
    have ⟨hrA, htA, _⟩ := unremovable_successor_preserves_ancestor_chain_forever hc0 hreach hanc_rt hr_live.1 hok
    exact ⟨hrA, htA⟩

def audited : List Lean.Name := [
  ``multiRestart_staged_prepare_reaches_copies_removed,
  ``acyclic_removable_multi_run_restart_converges,
  ``successor_failure_after_staged_restart_preserves_predecessor
]

end KanderFormal.Proofs.ArchivePruneRecovery

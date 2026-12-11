import KanderFormal.Proofs.ArchivePrune

/-! Multi-run cross-reference composition proofs for `Machines.ArchivePrune`
(`internal/board/prune.go` and `internal/board/prune_kernel.go`).

Models an arbitrary finite set of `N` archived review runs (`Fin N`) linked by
`PreviousRunID` (`prev : Fin N → Option (Fin N)`) and per-run disk removability
(`okFn : Fin N → Bool`), binding every `writePruneReceipt`, `clearReferrer`,
`removeRun`, `removeRunFailReplan`, and `clearIntent` transition to the actual
on-disk states of all runs (`liveReferrerOf prev runs i`). Proves:
1. `multiReachable_preserves_consistency`: every trace preserves `Good` on all
   runs, referrer faithfulness, and global lineage preservation
   (`prev r = some t → runPresent r = true → runPresent t = true`).
2. `unremovable_successor_preserves_ancestor_chain_forever`: whenever a live
   successor `r` cannot be deleted on disk (`okFn r = false`), NO consistent
   trace can remove `r`, remove any transitive predecessor `t`, clear `t`'s
   live-referrer block, or clear pending prune intents.
3. `successor_failure_replan_preserves_predecessor_chain`: from any consistent
   crash cut (including when predecessor `t` already has `copiesPresent = false`
   and `receipt = backupOnly`), restarting under `okFn r = false` fails
   `removeRun` on `r`, triggers `removeRunFailReplan` preserving both `r` and
   `t`, restores `t`'s primary compaction receipt (`receipt = 0` when compacted),
   marks `stuck = true, hadFailure = true`, and refuses `clearIntent`.
4. `acyclic_removable_multi_run_restart_converges`: under explicit cleanability
   conditions (acyclic `prev` via topological rank + `∀ i, okFn i = true`),
   restarting from ANY consistent multi-run crash cut removes successors before
   predecessors, derives `liveReferrerOf = false` from successor deletion to
   unlock `clearReferrer` and `removeRun`, and converges every run `i : Fin N`
   to `isConverged = true`. -/
namespace KanderFormal.Proofs.ArchivePruneComposition

open KanderFormal KanderFormal.Machines.ArchivePrune KanderFormal.Proofs.ArchivePrune

private abbrev M := archivePruneMachine

/-! ## Multi-run graph projection and consistency invariant -/

/-- Exact Lean mirror of `runHasLiveReferrer` in `internal/board/prune_kernel.go`:
true iff some unremoved run `r : Fin N` currently references `target` via
`PreviousRunID` (`prev r = some target`). -/
def liveReferrerOf {N : Nat} (prev : Fin N → Option (Fin N)) (runs : Fin N → AP) (target : Fin N) : Bool :=
  (List.finRange N).any fun r => (runs r).runPresent && (prev r == some target)

theorem liveReferrerOf_eq_true_iff {N : Nat} (prev : Fin N → Option (Fin N)) (runs : Fin N → AP) (target : Fin N) :
    liveReferrerOf prev runs target = true ↔
      ∃ r : Fin N, (runs r).runPresent = true ∧ prev r = some target := by
  simp [liveReferrerOf, List.any_eq_true, List.mem_finRange]

theorem liveReferrerOf_eq_false_iff {N : Nat} (prev : Fin N → Option (Fin N)) (runs : Fin N → AP) (target : Fin N) :
    liveReferrerOf prev runs target = false ↔
      ∀ r : Fin N, prev r = some target → (runs r).runPresent = false := by
  rw [Bool.eq_false_iff, ne_eq, liveReferrerOf_eq_true_iff]
  constructor
  · intro h r hr
    cases hrun : (runs r).runPresent
    · rfl
    · exact False.elim (h ⟨r, hrun, hr⟩)
  · intro h ⟨r, hrun, hr⟩
    have hfalse := h r hr
    rw [hrun] at hfalse
    cases hfalse

/-- Reflexive-transitive closure of `prev`: `IsAncestorOf prev start target`
holds when `target` is `start` itself or reachable via `PreviousRunID` hops
(matching `retainReviewDependencies` in `internal/board/prune_dependencies.go`). -/
inductive IsAncestorOf {N : Nat} (prev : Fin N → Option (Fin N)) : Fin N → Fin N → Prop where
  | refl (x : Fin N) : IsAncestorOf prev x x
  | step {x y z : Fin N} : prev x = some y → IsAncestorOf prev y z → IsAncestorOf prev x z

/-- Pointwise update of one run's state in a multi-run snapshot. -/
def upd {N : Nat} (runs : Fin N → AP) (i : Fin N) (v : AP) : Fin N → AP :=
  fun j => if j = i then v else runs j

/-- Multi-run consistency invariant:
1. Every run satisfies `ArchivePrune`'s inductive invariant `Good`.
2. Global lineage preservation: if successor `r` is on disk (`runPresent = true`),
   its `PreviousRunID` predecessor `t` is also on disk (`runPresent = true`).
3. Referrer faithfulness: whenever a run `i` has written its prune receipt and
   has a live on-disk referrer (`liveReferrerOf prev runs i = true`), its kernel
   state records `hasLiveReferrer = true`. -/
def MultiConsistent {N : Nat} (prev : Fin N → Option (Fin N)) (runs : Fin N → AP) : Prop :=
  (∀ i : Fin N, Good (runs i)) ∧
  (∀ r t : Fin N, prev r = some t → (runs r).runPresent = true → (runs t).runPresent = true) ∧
  (∀ i : Fin N, (runs i).pruneReceiptWritten = true →
    liveReferrerOf prev runs i = true → (runs i).hasLiveReferrer = true)

theorem liveReferrerOf_upd_same_runPresent {N : Nat} (prev : Fin N → Option (Fin N))
    (runs : Fin N → AP) (i target : Fin N) (v : AP) (hrun : v.runPresent = (runs i).runPresent) :
    liveReferrerOf prev (upd runs i v) target = liveReferrerOf prev runs target := by
  cases h : liveReferrerOf prev runs target
  · rw [liveReferrerOf_eq_false_iff] at h ⊢
    intro r hr
    by_cases hri : r = i
    · subst hri; simpa [upd, hrun] using h r hr
    · simpa [upd, hri] using h r hr
  · rw [liveReferrerOf_eq_true_iff] at h ⊢
    obtain ⟨r, hrr, hpr⟩ := h
    refine ⟨r, ?_, hpr⟩
    by_cases hri : r = i
    · subst hri; simpa [upd, hrun] using hrr
    · simpa [upd, hri] using hrr

theorem liveReferrerOf_upd_false_le {N : Nat} (prev : Fin N → Option (Fin N))
    (runs : Fin N → AP) (i target : Fin N) (v : AP) (hrun : v.runPresent = false) :
    liveReferrerOf prev (upd runs i v) target = true → liveReferrerOf prev runs target = true := by
  rw [liveReferrerOf_eq_true_iff, liveReferrerOf_eq_true_iff]
  rintro ⟨r, hrr, hpr⟩
  by_cases hri : r = i
  · subst hri; simp [upd, hrun] at hrr
  · simp [upd, hri] at hrr; exact ⟨r, hrr, hpr⟩

/-! ## Multi-run rollback and trace-consistent step relation -/

/-- Exact kernel-trace rollback executed by `replanPruneKeepingStuck` on a
surviving withdrawn run `x`: calls `markStuckReplan` and, if compacted,
restores primary receipt (`restorePrimary`) and removes redundant backup
(`removeBackupForKept`), always preserving `runPresent` and `hasLiveReferrer`. -/
def ReplanRollbackStep (p : Params) (x x' : AP) : Prop :=
  ∃ trace : List Event,
    runTrace p (enc x) trace = some (enc x') ∧
    x'.intentPresent = x.intentPresent ∧
    x'.pruneReceiptWritten = x.pruneReceiptWritten ∧
    x'.hadReceipt = x.hadReceipt ∧
    x'.copiesPresent = x.copiesPresent ∧
    x'.runPresent = x.runPresent ∧
    x'.hasLiveReferrer = x.hasLiveReferrer ∧
    x'.stuck = true ∧
    x'.hadFailure = true ∧
    (x.hadReceipt = true → x.runPresent = true → x'.receipt = 0) ∧
    (x.hadReceipt = false → x'.receipt = 3)

private theorem enc_inj {a b : AP} (h : enc a = enc b) : a = b := by
  cases a; cases b; simp [enc, boolV, enumV] at h
  rcases h with ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩; rfl

private theorem enc_conforms (p : Params) (x : AP) (hrec : x.receipt < 4) :
    M.StateConforms p (enc x) := by
  refine ⟨rfl, fun f v h => ?_⟩
  have hrec_conf : (Ty.scalar (.enum "receiptSlot")).conforms M p (enumV x.receipt) = true := by
    have h0123 : x.receipt = 0 ∨ x.receipt = 1 ∨ x.receipt = 2 ∨ x.receipt = 3 := by omega
    rcases h0123 with hr | hr | hr | hr <;> rw [hr] <;> rfl
  simp only [enc, lookup] at h
  by_cases h1 : f = "intentPresent"; · subst h1; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h1] at h
  by_cases h2 : f = "pruneReceiptWritten"; · subst h2; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h2] at h
  by_cases h3 : f = "hadReceipt"; · subst h3; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h3] at h
  by_cases h4 : f = "receipt"; · subst h4; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, hrec_conf⟩
  simp [h4] at h
  by_cases h5 : f = "copiesPresent"; · subst h5; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h5] at h
  by_cases h6 : f = "runPresent"; · subst h6; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h6] at h
  by_cases h7 : f = "hasLiveReferrer"; · subst h7; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h7] at h
  by_cases h8 : f = "stuck"; · subst h8; simp only [↓reduceIte, Option.some.injEq] at h; subst h; exact ⟨_, rfl, rfl⟩
  simp [h8] at h
  by_cases h9 : f = "hadFailure"; · subst h9; exact ⟨_, rfl, by rw [← h.2]; rfl⟩
  simp [h9] at h

theorem runTrace_preserves_good {p : Params} {x x' : AP} {trace : List Event}
    (hgood : Good x) (htr : runTrace p (enc x) trace = some (enc x')) : Good x' := by
  induction trace generalizing x with
  | nil =>
    simp [runTrace] at htr
    have hxq := enc_inj htr; subst hxq; exact hgood
  | cons e es ih =>
    simp only [runTrace] at htr
    cases hst : step M p (enc x) e with
    | none => simp [hst] at htr
    | some sMid =>
      simp only [hst, Option.bind_some] at htr
      have hinv' := step_inv p (enc x) sMid e ⟨enc_conforms p x hgood.1, x, rfl, hgood⟩ hst
      obtain ⟨_, xMid, rfl, hgoodMid⟩ := hinv'
      exact ih hgoodMid htr

/-- Target state of `ReplanRollbackStep` for a surviving withdrawn run. -/
def rollbackAP (x : AP) : AP :=
  { x with
    receipt := if x.hadReceipt then 0 else 3,
    stuck := true,
    hadFailure := true }

theorem rollbackAP_is_valid (p : Params) (x : AP) (hgood : Good x)
    (hip : x.intentPresent = true) (hprw : x.pruneReceiptWritten = true)
    (hrun : x.runPresent = true) (hstk : x.stuck = false) :
    ReplanRollbackStep p x (rollbackAP x) := by
  obtain ⟨hrec, hsurv, huncomp, _, _, _, _, _, _⟩ := hgood
  cases x with | mk ip prw hr rec cop run ref stk fail =>
  simp only at hip hprw hrun hstk hrec hsurv huncomp
  subst hip; subst hprw; subst hrun; subst hstk
  cases hr
  · have hr3 : rec = 3 := huncomp rfl; subst hr3
    refine ⟨[⟨"markStuckReplan", []⟩], ?_, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, by simp, by simp [rollbackAP]⟩
    cases cop <;> cases ref <;> cases fail <;> rfl
  · have hne3 : rec ≠ 3 := hsurv rfl rfl
    have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
    rcases hr012 with rfl | rfl | rfl
    · refine ⟨[⟨"markStuckReplan", []⟩], ?_, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, by simp [rollbackAP], by simp⟩
      cases cop <;> cases ref <;> cases fail <;> rfl
    · refine ⟨[⟨"markStuckReplan", []⟩, ⟨"removeBackupForKept", [boolV true]⟩], ?_,
        rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, by simp [rollbackAP], by simp⟩
      cases cop <;> cases ref <;> cases fail <;> rfl
    · refine ⟨[⟨"markStuckReplan", []⟩, ⟨"restorePrimary", [boolV true]⟩, ⟨"removeBackupForKept", [boolV true]⟩], ?_,
        rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, by simp [rollbackAP], by simp⟩
      cases cop <;> cases ref <;> cases fail <;> rfl

/-- Trace-consistent multi-run transition relation for `N` runs linked by `prev`
and governed by disk removability `okFn`. Every transition executes actual
accepted `ArchivePrune.step` transitions while enforcing:
- `writePruneReceipt` observes the true `liveReferrerOf prev runs i`;
- `clearReferrer` is permitted ONLY when `liveReferrerOf prev runs i = false`
  (all referencing successors are already removed);
- `removeRunOk` is permitted ONLY when `okFn i = true` and passes the true
  `liveReferrerOf prev runs i` into `ArchivePrune.step`;
- `removeRunFailReplan` fires when `okFn i = false`, executes `removeRun(..., false)`
  on `i`, and rolls back `i` and every transitive ancestor `a` (`IsAncestorOf prev i a`)
  via accepted `ReplanRollbackStep`s;
- `clearIntent` requires zero failures, zero stuck runs, and every run already
  removed (`runPresent = false`), matching `archivePruneCanClearIntent`. -/
inductive MultiStep {N : Nat} (prev : Fin N → Option (Fin N)) (p : Params) (okFn : Fin N → Bool) :
    (Fin N → AP) → (Fin N → AP) → Prop where
  | writePruneReceipt {runs : Fin N → AP} (i : Fin N) (hasReceipt : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"writePruneReceipt", [boolV false, boolV hasReceipt, boolV (liveReferrerOf prev runs i)]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | backupReceipt {runs : Fin N → AP} (i : Fin N) (ok : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"backupReceipt", [boolV ok]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | removePrimaryReceipt {runs : Fin N → AP} (i : Fin N) (ok : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"removePrimaryReceipt", [boolV ok]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | removeCopies {runs : Fin N → AP} (i : Fin N) (ok : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"removeCopies", [boolV ok]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | restorePrimary {runs : Fin N → AP} (i : Fin N) (ok : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"restorePrimary", [boolV ok]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | removeBackupForKept {runs : Fin N → AP} (i : Fin N) (ok : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"removeBackupForKept", [boolV ok]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | markStuckReplan {runs : Fin N → AP} (i : Fin N) {next : AP} :
      step M p (enc (runs i)) ⟨"markStuckReplan", []⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | clearReferrer {runs : Fin N → AP} (i : Fin N) {next : AP} :
      liveReferrerOf prev runs i = false →
      step M p (enc (runs i)) ⟨"clearReferrer", []⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | removeRunOk {runs : Fin N → AP} (i : Fin N) {next : AP} :
      okFn i = true →
      step M p (enc (runs i)) ⟨"removeRun", [boolV (liveReferrerOf prev runs i), boolV true]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | removeRunFailReplan {runs runs' : Fin N → AP} (i : Fin N) {afterFail : AP} :
      okFn i = false →
      step M p (enc (runs i)) ⟨"removeRun", [boolV (liveReferrerOf prev runs i), boolV false]⟩ = some (enc afterFail) →
      ReplanRollbackStep p afterFail (runs' i) →
      (∀ a : Fin N, a ≠ i → IsAncestorOf prev i a → ReplanRollbackStep p (runs a) (runs' a)) →
      (∀ b : Fin N, ¬ IsAncestorOf prev i b → runs' b = runs b) →
      MultiStep prev p okFn runs runs'
  | removeBackupAfterRun {runs : Fin N → AP} (i : Fin N) (ok : Bool) {next : AP} :
      step M p (enc (runs i)) ⟨"removeBackupAfterRun", [boolV ok]⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)
  | clearIntent {runs : Fin N → AP} (i : Fin N) {next : AP} :
      (∀ j : Fin N, (runs j).hadFailure = false ∧ (runs j).stuck = false ∧ (runs j).runPresent = false) →
      step M p (enc (runs i)) ⟨"clearIntent", []⟩ = some (enc next) →
      MultiStep prev p okFn runs (upd runs i next)

/-- Multi-step consistent execution trace of `N` runs. -/
inductive MultiReachable {N : Nat} (prev : Fin N → Option (Fin N)) (p : Params) (okFn : Fin N → Bool) :
    (Fin N → AP) → (Fin N → AP) → Prop where
  | refl (s : Fin N → AP) : MultiReachable prev p okFn s s
  | step {s1 s2 s3 : Fin N → AP} :
      MultiStep prev p okFn s1 s2 →
      MultiReachable prev p okFn s2 s3 →
      MultiReachable prev p okFn s1 s3

theorem multiReachable_trans {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    {s1 s2 s3 : Fin N → AP}
    (h12 : MultiReachable prev p okFn s1 s2) (h23 : MultiReachable prev p okFn s2 s3) :
    MultiReachable prev p okFn s1 s3 := by
  induction h12 with
  | refl _ => exact h23
  | step hs _ ih => exact MultiReachable.step hs (ih h23)

private theorem single_step_preserves_good {p : Params} {x next : AP} {e : Event}
    (hgood : Good x) (hst : step M p (enc x) e = some (enc next)) : Good next :=
  runTrace_preserves_good (p := p) (trace := [e]) hgood (by simp only [runTrace, hst]; rfl)

private theorem ite_some_enc_eq {P : Prop} [Decidable P] {a b : AP}
    (h : (if P then some (enc a) else none) = some (enc b)) : P ∧ a = b := by
  split at h
  · rename_i hp
    injection h with he
    exact ⟨hp, enc_inj he⟩
  · cases h

/-! ## Theorem 1: Global lineage & consistency preservation -/

private theorem multiConsistent_upd_same {N : Nat} {prev : Fin N → Option (Fin N)}
    {s : Fin N → AP} {i : Fin N} {v : AP}
    (hc : MultiConsistent prev s) (hgv : Good v)
    (hrun : v.runPresent = (s i).runPresent)
    (hrefv : v.pruneReceiptWritten = true → liveReferrerOf prev s i = true → v.hasLiveReferrer = true) :
    MultiConsistent prev (upd s i v) := by
  obtain ⟨hgood, hlin, href⟩ := hc
  refine ⟨fun j => by by_cases hj : j = i <;> simp [upd, hj, hgv, hgood], ?_, ?_⟩
  · intro r t hpr hrr
    by_cases hri : r = i <;> by_cases hti : t = i <;> simp_all [upd]
    · exact hlin i t hpr hrr
    · exact hlin r i hpr hrr
    · exact hlin r t hpr hrr
  · intro j hprw hlr
    rw [liveReferrerOf_upd_same_runPresent prev s i j v hrun] at hlr
    by_cases hji : j = i
    · subst hji; simp [upd] at hprw ⊢; exact hrefv hprw hlr
    · simp [upd, hji] at hprw ⊢; exact href j hprw hlr

theorem multiStep_preserves_consistency {N : Nat} {prev : Fin N → Option (Fin N)}
    {p : Params} {okFn : Fin N → Bool} {s s' : Fin N → AP}
    (hc : MultiConsistent prev s) (hs : MultiStep prev p okFn s s') :
    MultiConsistent prev s' := by
  obtain ⟨hgood, hlin, href⟩ := hc
  cases hs with
  | writePruneReceipt i hasReceipt hst =>
    have hgn := single_step_preserves_good (hgood i) hst
    rw [step_writePruneReceipt p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq
    refine multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (fun _ hlr => ?_)
    cases hp : (s i).pruneReceiptWritten
    · simp [hlr]
    · simp [href i hp hlr]
  | backupReceipt i ok hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_backupReceipt p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | removePrimaryReceipt i ok hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_removePrimaryReceipt p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | removeCopies i ok hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_removeCopies p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | restorePrimary i ok hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_restorePrimary p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | removeBackupForKept i ok hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_removeBackupForKept p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | markStuckReplan i hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_markStuckReplan] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | clearReferrer i hnoRef hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_clearReferrer] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq
    exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (fun _ hlr => by rw [hnoRef] at hlr; cases hlr)
  | removeRunOk i _ hst =>
    have hgn := single_step_preserves_good (hgood i) hst
    rw [step_removeRun p (s i) (hgood i).1] at hst
    obtain ⟨hg, hq⟩ := ite_some_enc_eq hst; subst hq
    have hnoRef : liveReferrerOf prev s i = false := hg.2.2.2.2.2.2.1
    refine ⟨?_, ?_, ?_⟩
    · intro j
      by_cases hj : j = i
      · subst hj; simpa [upd] using hgn
      · simpa [upd, hj] using hgood j
    · intro r t hpr hrr
      by_cases hti : t = i
      · subst hti
        have hr_old : (s r).runPresent = true := by
          by_cases hri : r = t
          · subst hri; simp [upd] at hrr
          · simp [upd, hri] at hrr; exact hrr
        have hfalse := (liveReferrerOf_eq_false_iff prev s t).mp hnoRef r hpr
        rw [hr_old] at hfalse; cases hfalse
      · by_cases hri : r = i
        · subst hri; simp [upd] at hrr
        · simp [upd, hri, hti] at hrr ⊢; exact hlin r t hpr hrr
    · intro j hprw hlr
      have hlrOld := liveReferrerOf_upd_false_le prev s i j _ rfl hlr
      by_cases hji : j = i
      · subst hji; rw [hnoRef] at hlrOld; cases hlrOld
      · simp [upd, hji] at hprw ⊢; exact href j hprw hlrOld
  | removeRunFailReplan i _ hst hrb_i hrb_anc hkeep =>
    have hgfail := single_step_preserves_good (hgood i) hst
    rw [step_removeRun p (s i) (hgood i).1] at hst
    obtain ⟨hg, hq⟩ := ite_some_enc_eq hst; subst hq
    have hrun_eq : ∀ j : Fin N, (s' j).runPresent = (s j).runPresent := by
      intro j
      by_cases hj : IsAncestorOf prev i j
      · by_cases hji : j = i
        · subst hji; have h := hrb_i.choose_spec.2.2.2.2.2.1; simp only [hg.2.2.2.2.1] at h ⊢; exact h
        · exact (hrb_anc j hji hj).choose_spec.2.2.2.2.2.1
      · rw [hkeep j hj]
    have hgood' : ∀ j : Fin N, Good (s' j) := by
      intro j
      by_cases hj : IsAncestorOf prev i j
      · by_cases hji : j = i
        · subst hji; exact runTrace_preserves_good hgfail hrb_i.choose_spec.1
        · exact runTrace_preserves_good (hgood j) (hrb_anc j hji hj).choose_spec.1
      · rw [hkeep j hj]; exact hgood j
    have hlr_eq : ∀ j : Fin N, liveReferrerOf prev s' j = liveReferrerOf prev s j := by
      intro j
      cases h : liveReferrerOf prev s j
      · rw [liveReferrerOf_eq_false_iff] at h ⊢; intro r hr; rw [hrun_eq r]; exact h r hr
      · rw [liveReferrerOf_eq_true_iff] at h ⊢; obtain ⟨r, hrr, hpr⟩ := h; exact ⟨r, by rw [hrun_eq r]; exact hrr, hpr⟩
    refine ⟨hgood', ?_, ?_⟩
    · intro r t hpr hrr; rw [hrun_eq t]; rw [hrun_eq r] at hrr; exact hlin r t hpr hrr
    · intro j hprw hlr
      rw [hlr_eq j] at hlr
      by_cases hj : IsAncestorOf prev i j
      · by_cases hji : j = i
        · subst hji
          have h1 := hrb_i.choose_spec.2.2.1
          have h2 := hrb_i.choose_spec.2.2.2.2.2.2.1
          simp only at h1 h2; rw [h1] at hprw; rw [h2]; exact href j hprw hlr
        · have hspec := (hrb_anc j hji hj).choose_spec
          rw [hspec.2.2.1] at hprw; rw [hspec.2.2.2.2.2.2.1]; exact href j hprw hlr
      · rw [hkeep j hj] at hprw ⊢; exact href j hprw hlr
  | removeBackupAfterRun i ok hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_removeBackupAfterRun p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)
  | clearIntent i _ hst =>
    have hgn := single_step_preserves_good (hgood i) hst; rw [step_clearIntent p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact multiConsistent_upd_same ⟨hgood, hlin, href⟩ hgn rfl (href i)

theorem multiReachable_preserves_consistency {N : Nat} {prev : Fin N → Option (Fin N)}
    {p : Params} {okFn : Fin N → Bool} {s s' : Fin N → AP}
    (hc : MultiConsistent prev s) (hr : MultiReachable prev p okFn s s') :
    MultiConsistent prev s' := by
  induction hr with
  | refl _ => exact hc
  | step hs _ ih => exact ih (multiStep_preserves_consistency hc hs)

/-! ## Multi-run crash-and-restart projection -/

/-- Crash-and-restart projection for `N` runs: preserves all persisted on-disk
artifacts (`intentPresent`, `pruneReceiptWritten`, `hadReceipt`, `receipt`,
`copiesPresent`, `runPresent`), resets ephemeral per-round flags (`stuck`,
`hadFailure`), and re-projects `hasLiveReferrer` from the actual surviving
runs on disk. -/
def multiRestart {N : Nat} (prev : Fin N → Option (Fin N)) (runs : Fin N → AP) : Fin N → AP :=
  fun i =>
    { runs i with
      stuck := false,
      hadFailure := false,
      hasLiveReferrer := if (runs i).pruneReceiptWritten then liveReferrerOf prev runs i else false }

theorem multiRestart_preserves_consistency {N : Nat} {prev : Fin N → Option (Fin N)}
    {runs : Fin N → AP} (hc : MultiConsistent prev runs) :
    MultiConsistent prev (multiRestart prev runs) := by
  obtain ⟨hgood, hlin, _⟩ := hc
  have hlr_eq : ∀ i, liveReferrerOf prev (multiRestart prev runs) i = liveReferrerOf prev runs i := by
    intro i
    cases h : liveReferrerOf prev runs i
    · rw [liveReferrerOf_eq_false_iff] at h ⊢; intro r hr; simpa [multiRestart] using h r hr
    · rw [liveReferrerOf_eq_true_iff] at h ⊢; obtain ⟨r, hrr, hpr⟩ := h; exact ⟨r, hrr, hpr⟩
  refine ⟨?_, ?_, ?_⟩
  · intro i
    obtain ⟨hrec, hsurv, huncomp, hdel, hord, _, hrunf, hpre, hconv⟩ := hgood i
    refine ⟨hrec, hsurv, huncomp, hdel, hord, ?_, hrunf, ?_, ?_⟩
    · intro hrunf_i
      simp only [multiRestart] at hrunf_i ⊢
      have hno : liveReferrerOf prev runs i = false := by
        rw [liveReferrerOf_eq_false_iff]; intro r hpr
        cases hrr : (runs r).runPresent
        · rfl
        · have ht := hlin r i hpr hrr; rw [hrunf_i] at ht; cases ht
      simp [hno]
    · intro hprw
      simp only [multiRestart] at hprw ⊢
      have ⟨a1, a2, a3, a4, _, _, _⟩ := hpre hprw
      simp [hprw, a1, a2, a3, a4]
    · intro hip
      simp only [multiRestart] at hip ⊢
      have ⟨a1, a2, a3, _, a5, _, _⟩ := hconv hip
      have hno : liveReferrerOf prev runs i = false := by
        rw [liveReferrerOf_eq_false_iff]; intro r hpr
        cases hrr : (runs r).runPresent
        · rfl
        · have ht := hlin r i hpr hrr; rw [a3] at ht; cases ht
      simp [a1, a2, a3, a5, hno]
  · intro r t hpr hrr; exact hlin r t hpr hrr
  · intro i hprw hlr
    rw [hlr_eq i] at hlr
    simp only [multiRestart] at hprw ⊢
    simp [hprw, hlr]

/-! ## Theorem 2: Unremovable / live successor permanently blocks predecessor removal -/

private theorem upd_preserves_runPresent {N : Nat} {s : Fin N → AP} {i r : Fin N} {v : AP}
    (hv : v.runPresent = (s i).runPresent) (hrun : (s r).runPresent = true) :
    (upd s i v r).runPresent = true := by
  by_cases hri : r = i
  · subst hri; simpa [upd, hv] using hrun
  · simp [upd, hri, hrun]

private theorem multiStep_preserves_unremovable_run {N : Nat} {prev : Fin N → Option (Fin N)}
    {p : Params} {okFn : Fin N → Bool} {s s' : Fin N → AP} {r : Fin N}
    (hc : MultiConsistent prev s) (hs : MultiStep prev p okFn s s')
    (hok : okFn r = false) (hrun : (s r).runPresent = true) :
    (s' r).runPresent = true := by
  have hgood := hc.1
  cases hs with
  | writePruneReceipt i _ hst => rw [step_writePruneReceipt p (s i) (hgood i).1] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | backupReceipt i _ hst => rw [step_backupReceipt p (s i) (hgood i).1] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | removePrimaryReceipt i _ hst => rw [step_removePrimaryReceipt p (s i) (hgood i).1] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | removeCopies i _ hst => rw [step_removeCopies p (s i) (hgood i).1] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | restorePrimary i _ hst => rw [step_restorePrimary p (s i) (hgood i).1] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | removeBackupForKept i _ hst => rw [step_removeBackupForKept p (s i) (hgood i).1] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | markStuckReplan i hst => rw [step_markStuckReplan] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | clearReferrer i _ hst => rw [step_clearReferrer] at hst; obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | removeRunOk i hoki _ =>
    by_cases hri : r = i
    · subst hri; rw [hok] at hoki; cases hoki
    · simp [upd, hri, hrun]
  | removeRunFailReplan i _ hst hrb_i hrb_anc hkeep =>
    rw [step_removeRun p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq
    by_cases hanc : IsAncestorOf prev i r
    · by_cases hri : r = i
      · subst hri; simpa [hrun] using hrb_i.choose_spec.2.2.2.2.2.1
      · rw [(hrb_anc r hri hanc).choose_spec.2.2.2.2.2.1]; exact hrun
    · rw [hkeep r hanc]; exact hrun
  | removeBackupAfterRun i _ hst =>
    rw [step_removeBackupAfterRun p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun
  | clearIntent i _ hst =>
    rw [step_clearIntent p (s i) (hgood i).1] at hst
    obtain ⟨_, hq⟩ := ite_some_enc_eq hst; subst hq; exact upd_preserves_runPresent rfl hrun

private theorem ancestor_alive {N : Nat} {prev : Fin N → Option (Fin N)} {s : Fin N → AP}
    (hlin : ∀ r t : Fin N, prev r = some t → (s r).runPresent = true → (s t).runPresent = true)
    {r t : Fin N} (hanc : IsAncestorOf prev r t) (hrun : (s r).runPresent = true) :
    (s t).runPresent = true := by
  induction hanc with
  | refl _ => exact hrun
  | step hp _ ih => exact ih (hlin _ _ hp hrun)

/-- Whenever a live successor `r` cannot be deleted on disk (`okFn r = false`),
in EVERY state `s'` reachable along ANY consistent multi-run trace:
1. `r` stays alive (`(s' r).runPresent = true`);
2. Every transitive predecessor `t` (`IsAncestorOf prev r t`) stays alive
   (`(s' t).runPresent = true`);
3. For any direct predecessor `prev r = some t`, `liveReferrerOf prev s' t = true`
   (so `clearReferrer` on `t` is forbidden) and `ArchivePrune.step` refuses
   `removeRun` on `t` for every `ok : Bool`. -/
theorem unremovable_successor_preserves_ancestor_chain_forever {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    {s s' : Fin N → AP} {r t : Fin N}
    (hc : MultiConsistent prev s) (hr : MultiReachable prev p okFn s s')
    (hanc : IsAncestorOf prev r t) (hrun : (s r).runPresent = true) (hok : okFn r = false) :
    (s' r).runPresent = true ∧
    (s' t).runPresent = true ∧
    (prev r = some t →
      liveReferrerOf prev s' t = true ∧
      ∀ ok : Bool, step M p (enc (s' t)) ⟨"removeRun", [boolV (liveReferrerOf prev s' t), boolV ok]⟩ = none) := by
  have hkeep : (s' r).runPresent = true ∧ MultiConsistent prev s' := by
    induction hr with
    | refl _ => exact ⟨hrun, hc⟩
    | step hs _ ih =>
      exact ih (multiStep_preserves_consistency hc hs)
        (multiStep_preserves_unremovable_run hc hs hok hrun)
  obtain ⟨hr', hc'⟩ := hkeep
  refine ⟨hr', ancestor_alive hc'.2.1 hanc hr', fun hpr => ?_⟩
  have hlive : liveReferrerOf prev s' t = true :=
    (liveReferrerOf_eq_true_iff prev s' t).mpr ⟨r, hr', hpr⟩
  refine ⟨hlive, fun ok => live_referrer_refuses_removeRun p (s' t) (hc'.1 t).1 _ ok (Or.inr hlive)⟩

/-! ## Theorem 3: Successor failure triggers replan keeping predecessor & restoring receipt -/

/-- From ANY consistent multi-run crash cut `s` where successor `r` references
predecessor `t` (`prev r = some t`), `r` is ready for `removeRun` with
`okFn r = false` (its directory is unremovable on disk), and every ancestor of
`r` has `intentPresent = true` and `pruneReceiptWritten = true` (explicitly
covering the cut where compacted predecessor `t` ALREADY deleted its copies
and sits at `receipt = backupOnly (2)`):
1. On restart (`s0 := multiRestart prev s`), `r`'s failed `removeRun` triggers
   an accepted `MultiStep.removeRunFailReplan r` reaching `s1` where:
   - `MultiConsistent prev s1`;
   - BOTH `r` and `t` remain alive (`runPresent = true`), with
     `liveReferrerOf prev s1 t = true` and `(s1 t).hasLiveReferrer = true`;
   - `(s1 t).stuck = true` and `(s1 t).hadFailure = true`;
   - `(s1 t).receipt = 0` (primary compaction receipt restored!) if
     `(s t).hadReceipt = true`, or `3` if uncompacted;
   - `clearIntent` is refused on BOTH `r` and `t`.
2. Furthermore, NO consistent `MultiReachable prev p okFn s0 sAny` trace can
   ever delete `r` or `t`. -/
theorem successor_failure_replan_preserves_predecessor_chain {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    {s : Fin N → AP} {r t : Fin N}
    (hc : MultiConsistent prev s) (hpr : prev r = some t)
    (hok : okFn r = false)
    (hr_ready : (s r).intentPresent = true ∧ (s r).pruneReceiptWritten = true ∧
      (s r).copiesPresent = false ∧ (s r).runPresent = true ∧
      liveReferrerOf prev s r = false ∧
      (if (s r).hadReceipt = true then (s r).receipt = 2 else (s r).receipt = 3))
    (hanc_written : ∀ a : Fin N, IsAncestorOf prev r a →
      (s a).intentPresent = true ∧ (s a).pruneReceiptWritten = true) :
    let s0 := multiRestart prev s
    (∃ s1 : Fin N → AP,
      MultiStep prev p okFn s0 s1 ∧
      MultiConsistent prev s1 ∧
      (s1 r).runPresent = true ∧
      (s1 t).runPresent = true ∧
      liveReferrerOf prev s1 t = true ∧
      (s1 t).hasLiveReferrer = true ∧
      (s1 t).stuck = true ∧
      (s1 t).hadFailure = true ∧
      (s1 t).receipt = (if (s t).hadReceipt then 0 else 3) ∧
      step M p (enc (s1 r)) ⟨"clearIntent", []⟩ = none ∧
      step M p (enc (s1 t)) ⟨"clearIntent", []⟩ = none) ∧
    (∀ sAny : Fin N → AP, MultiReachable prev p okFn s0 sAny →
      (sAny r).runPresent = true ∧ (sAny t).runPresent = true) := by
  intro s0
  have hc0 : MultiConsistent prev s0 := multiRestart_preserves_consistency hc
  have hanc_rt : IsAncestorOf prev r t := IsAncestorOf.step hpr (IsAncestorOf.refl t)
  refine ⟨?_, ?_⟩
  · haveI : ∀ a : Fin N, Decidable (IsAncestorOf prev r a) := fun a => Classical.propDecidable _
    have hnoRef_r0 : liveReferrerOf prev s0 r = false := by
      rw [liveReferrerOf_eq_false_iff]; intro u hu
      exact (liveReferrerOf_eq_false_iff prev s r).mp hr_ready.2.2.2.2.1 u hu
    have hfail_r : step M p (enc (s0 r)) ⟨"removeRun", [boolV (liveReferrerOf prev s0 r), boolV false]⟩ =
        some (enc { s0 r with runPresent := true, hadFailure := true }) := by
      rw [step_removeRun p (s0 r) (hc0.1 r).1]
      simp [s0, multiRestart, hnoRef_r0, hr_ready.1, hr_ready.2.1, hr_ready.2.2.1, hr_ready.2.2.2.1,
        hr_ready.2.2.2.2.1, hr_ready.2.2.2.2.2]
    let afterFail : AP := { s0 r with runPresent := true, hadFailure := true }
    let s1 : Fin N → AP := fun j =>
      if IsAncestorOf prev r j then
        if j = r then rollbackAP afterFail else rollbackAP (s0 j)
      else s0 j
    have hg_af : Good afterFail := single_step_preserves_good (hc0.1 r) hfail_r
    have hrb_r : ReplanRollbackStep p afterFail (s1 r) := by
      have : s1 r = rollbackAP afterFail := by simp [s1, IsAncestorOf.refl]
      rw [this]; exact rollbackAP_is_valid p afterFail hg_af hr_ready.1 hr_ready.2.1 rfl rfl
    have hrb_anc : ∀ a : Fin N, a ≠ r → IsAncestorOf prev r a → ReplanRollbackStep p (s0 a) (s1 a) := by
      intro a hne hanc
      have : s1 a = rollbackAP (s0 a) := by simp [s1, hanc, hne]
      rw [this]
      have hrun_a : (s0 a).runPresent = true := ancestor_alive hc0.2.1 hanc hr_ready.2.2.2.1
      have ⟨hip_a, hprw_a⟩ := hanc_written a hanc
      exact rollbackAP_is_valid p (s0 a) (hc0.1 a) hip_a hprw_a hrun_a rfl
    have hkeep : ∀ b : Fin N, ¬ IsAncestorOf prev r b → s1 b = s0 b := fun b hnot => by simp [s1, hnot]
    have hstep : MultiStep prev p okFn s0 s1 :=
      MultiStep.removeRunFailReplan r hok hfail_r hrb_r hrb_anc hkeep
    have hc1 : MultiConsistent prev s1 := multiStep_preserves_consistency hc0 hstep
    have hr1_run : (s1 r).runPresent = true := by simp [s1, IsAncestorOf.refl, rollbackAP, afterFail]
    have ht1_run : (s1 t).runPresent = true := hc1.2.1 r t hpr hr1_run
    have hlive_t1 : liveReferrerOf prev s1 t = true :=
      (liveReferrerOf_eq_true_iff prev s1 t).mpr ⟨r, hr1_run, hpr⟩
    have hs1_t : s1 t = if t = r then rollbackAP afterFail else rollbackAP (s0 t) := by
      simp [s1, hanc_rt]
    have ht1_prw : (s1 t).pruneReceiptWritten = true := by
      rw [hs1_t]
      have htp := (hanc_written t hanc_rt).2
      by_cases htr : t = r
      · subst htr; simp [rollbackAP, afterFail, s0, multiRestart, htp]
      · simp [htr, rollbackAP, s0, multiRestart, htp]
    have ht1_ref : (s1 t).hasLiveReferrer = true := hc1.2.2 t ht1_prw hlive_t1
    have ht1_stk : (s1 t).stuck = true := by
      rw [hs1_t]; by_cases htr : t = r <;> simp [htr, rollbackAP]
    have ht1_fail : (s1 t).hadFailure = true := by
      rw [hs1_t]; by_cases htr : t = r <;> simp [htr, rollbackAP]
    have ht1_rec : (s1 t).receipt = (if (s t).hadReceipt then 0 else 3) := by
      rw [hs1_t]; by_cases htr : t = r
      · subst htr; simp [rollbackAP, afterFail, s0, multiRestart]
      · simp [htr, rollbackAP, s0, multiRestart]
    have hr1_fail : (s1 r).hadFailure = true := by simp [s1, IsAncestorOf.refl, rollbackAP]
    refine ⟨s1, hstep, hc1, hr1_run, ht1_run, hlive_t1, ht1_ref, ht1_stk, ht1_fail, ht1_rec,
      failed_round_keeps_intent p (s1 r) (hc1.1 r).1 (Or.inl hr1_fail),
      failed_round_keeps_intent p (s1 t) (hc1.1 t).1 (Or.inl ht1_fail)⟩
  · intro sAny hreach
    have ⟨hrA, htA, _⟩ := unremovable_successor_preserves_ancestor_chain_forever hc0 hreach hanc_rt hr_ready.2.2.2.1 hok
    exact ⟨hrA, htA⟩

/-! ## Theorem 4: Acyclic removable multi-run crash-restart convergence -/

private def RunRemovedClean (x : AP) : Prop :=
  x.pruneReceiptWritten = true ∧
  x.copiesPresent = false ∧
  x.runPresent = false ∧
  x.hasLiveReferrer = false ∧
  x.receipt = 3 ∧
  x.stuck = false ∧
  x.hadFailure = false

private theorem finish_one_run {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (s : Fin N → AP) (hc : MultiConsistent prev s) (i : Fin N)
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
  have hmain : ∀ x : AP, Good x → x.stuck = false → x.hadFailure = false →
      x.runPresent = (s i).runPresent →
      ∃ v : AP, MultiReachable prev p okFn (upd s i x) (upd s i v) ∧
        RunRemovedClean v ∧ v.intentPresent = x.intentPresent := by
    intro x hgx hsx hfx hrx
    have hnoX : liveReferrerOf prev (upd s i x) i = false := hnoRef_same x hrx
    obtain ⟨hrec, hsurv, huncomp, hdel, hord, hrefx, hrunf, hpre, hconv⟩ := hgx
    cases x with | mk ip prw hr rec cop run ref stk fail =>
    simp only at hsx hfx hrx hrec hsurv huncomp hdel hord hrefx hrunf hpre hconv
    subst hsx; subst hfx
    cases ip
    · clear hrx
      have ⟨hprw, hcop, hrun, hlr, hr3, _, _⟩ := hconv rfl; subst_vars
      exact ⟨_, MultiReachable.refl _, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
    · cases run
      · have hcop : cop = false := hord rfl
        have hlr : ref = false := hrefx rfl
        have hprw : prw = true := hdel (Or.inr rfl)
        cases hr
        · have hr3 : rec = 3 := huncomp rfl; subst_vars
          exact ⟨_, MultiReachable.refl _, ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
        · rcases hrunf rfl with rfl | rfl
          · subst_vars
            let x0 : AP := ⟨true, true, true, 2, false, false, false, false, false⟩
            let x1 : AP := ⟨true, true, true, 3, false, false, false, false, false⟩
            have hs1 : MultiStep prev p okFn (upd s i x0) (upd s i x1) := by
              rw [← upd_upd x0 x1]
              exact MultiStep.removeBackupAfterRun i true (by simp [upd, x0, x1]; rfl)
            exact ⟨x1, MultiReachable.step hs1 (MultiReachable.refl _), ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩, rfl⟩
          · subst_vars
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
          subst hprw
          have hne3 : rec ≠ 3 := hsurv rfl rfl
          have hr012 : rec = 0 ∨ rec = 1 ∨ rec = 2 := by omega
          rcases hr012 with rfl | rfl | rfl
          · let x0 : AP := ⟨true, true, true, 0, cop, true, ref, false, false⟩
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
          · let x1 : AP := ⟨true, true, true, 1, cop, true, ref, false, false⟩
            let x2 : AP := ⟨true, true, true, 2, cop, true, ref, false, false⟩
            have h2 : MultiStep prev p okFn (upd s i x1) (upd s i x2) := by
              rw [← upd_upd x1 x2]; refine MultiStep.removePrimaryReceipt i true ?_
              simp [upd, x1, x2]; cases cop <;> cases ref <;> rfl
            obtain ⟨v, hreach, hclean, hipv⟩ := finishFromCopies true cop ref
            exact ⟨v, MultiReachable.step h2 hreach, hclean, hipv⟩
          · exact finishFromCopies true cop ref
  have heq : upd s i (s i) = s := by funext j; by_cases hj : j = i <;> simp [upd, hj]
  obtain ⟨v, hreach, hclean, hipv⟩ := hmain (s i) hgood hstk hfail rfl
  rw [heq] at hreach
  exact ⟨v, hreach, hclean, hipv⟩

private theorem clear_rank_layer {N : Nat} {prev : Fin N → Option (Fin N)} {p : Params}
    {okFn : Fin N → Bool} (hok : ∀ j, okFn j = true)
    (rank : Fin N → Nat) (hrank : ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (k : Nat) (l : List (Fin N)) (s : Fin N → AP)
    (hc : MultiConsistent prev s)
    (hclean_hi : ∀ j : Fin N, k < rank j → RunRemovedClean (s j))
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      (∀ j : Fin N, RunRemovedClean (s j) → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, j ∈ l → rank j = k → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction l generalizing s with
  | nil =>
    exact ⟨s, MultiReachable.refl s, hc, (fun _ h => h), (fun _ h => by cases h), hno_err⟩
  | cons i rest ih =>
    by_cases hri : rank i = k
    · have hnoRef : liveReferrerOf prev s i = false := by
        rw [liveReferrerOf_eq_false_iff]; intro r hpr
        have hgt : k < rank r := by have := hrank r i hpr; omega
        exact (hclean_hi r hgt).2.2.1
      obtain ⟨v, hreach1, hvclean, _⟩ := finish_one_run hok s hc i (hno_err i).1 (hno_err i).2 hnoRef
      have hc1 : MultiConsistent prev (upd s i v) := multiReachable_preserves_consistency hc hreach1
      have hpres1 : ∀ j : Fin N, RunRemovedClean (s j) → RunRemovedClean (upd s i v j) := by
        intro j hj
        by_cases hji : j = i
        · subst hji; simpa [upd] using hvclean
        · simpa [upd, hji] using hj
      have herr1 : ∀ j : Fin N, (upd s i v j).stuck = false ∧ (upd s i v j).hadFailure = false := by
        intro j; by_cases hji : j = i
        · subst hji; simp [upd, hvclean.2.2.2.2.2.1, hvclean.2.2.2.2.2.2]
        · simp [upd, hji]; exact hno_err j
      obtain ⟨s', hreach2, hc', hpres2, hrest', herr'⟩ :=
        ih (upd s i v) hc1 (fun j hj => hpres1 j (hclean_hi j hj)) herr1
      refine ⟨s', multiReachable_trans hreach1 hreach2, hc',
        fun j hj => hpres2 j (hpres1 j hj), fun j hj hrj => ?_, herr'⟩
      rcases List.mem_cons.mp hj with rfl | hmem
      · exact hpres2 j (by simpa [upd] using hvclean)
      · exact hrest' j hmem hrj
    · obtain ⟨s', hreach2, hc', hpres2, hrest', herr'⟩ := ih s hc hclean_hi hno_err
      refine ⟨s', hreach2, hc', hpres2, fun j hj hrj => ?_, herr'⟩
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
    (hc : MultiConsistent prev s)
    (hno_err : ∀ j : Fin N, (s j).stuck = false ∧ (s j).hadFailure = false) :
    ∃ s' : Fin N → AP,
      MultiReachable prev p okFn s s' ∧
      MultiConsistent prev s' ∧
      (∀ j : Fin N, K - d ≤ rank j → RunRemovedClean (s' j)) ∧
      (∀ j : Fin N, (s' j).stuck = false ∧ (s' j).hadFailure = false) := by
  induction d with
  | zero =>
    refine ⟨s, MultiReachable.refl s, hc, fun j hj => ?_, hno_err⟩
    have := hK j; omega
  | succ d' ih =>
    obtain ⟨s1, hr1, hc1, hclean1, herr1⟩ := ih (by omega)
    obtain ⟨s2, hr2, hc2, hpres2, hlayer2, herr2⟩ :=
      clear_rank_layer hok rank hrank (K - (d' + 1)) (List.finRange N) s1 hc1
        (fun j hj => hclean1 j (by omega)) herr1
    refine ⟨s2, multiReachable_trans hr1 hr2, hc2, fun j hj => ?_, herr2⟩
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
    exact ⟨s, MultiReachable.refl s, hclean, fun _ h => h, fun _ h => by cases h⟩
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
deletes successors strictly before their predecessors, derives
`liveReferrerOf = false` from actual successor deletion to unlock
`clearReferrer` and `removeRunOk`, clears all pending intents once every run is
removed, and converges EVERY run `i : Fin N` to `isConverged = true`. -/
theorem acyclic_removable_multi_run_restart_converges {N : Nat}
    {prev : Fin N → Option (Fin N)} {p : Params} {okFn : Fin N → Bool}
    {s : Fin N → AP}
    (hc : MultiConsistent prev s)
    (hacyc : ∃ rank : Fin N → Nat, ∀ r t : Fin N, prev r = some t → rank t < rank r)
    (hok : ∀ i : Fin N, okFn i = true) :
    ∃ sFin : Fin N → AP,
      MultiReachable prev p okFn (multiRestart prev s) sFin ∧
      MultiConsistent prev sFin ∧
      ∀ i : Fin N, evalQuery M p (enc (sFin i)) isConvergedQuery = some (boolV true) := by
  obtain ⟨rank, hrank⟩ := hacyc
  let s0 := multiRestart prev s
  have hc0 : MultiConsistent prev s0 := multiRestart_preserves_consistency hc
  have herr0 : ∀ j : Fin N, (s0 j).stuck = false ∧ (s0 j).hadFailure = false := fun _ => ⟨rfl, rfl⟩
  let K := maxRank rank (List.finRange N) + 1
  have hK : ∀ j : Fin N, rank j < K := fun j =>
    Nat.lt_succ_of_le (rank_le_maxRank rank (List.mem_finRange j))
  obtain ⟨sMid, hrMid, _, hcleanMid, _⟩ :=
    clear_ranks_down hok rank hrank K hK K (Nat.le_refl K) s0 hc0 herr0
  obtain ⟨sFin, hrFin, hcleanFin, _, hintFin⟩ :=
    clear_intents_list (List.finRange N) sMid (fun j => hcleanMid j (by omega))
  have hrTotal : MultiReachable prev p okFn s0 sFin := multiReachable_trans hrMid hrFin
  refine ⟨sFin, hrTotal, multiReachable_preserves_consistency hc0 hrTotal, fun i => ?_⟩
  obtain ⟨_, hcop, hrun, hlr, hrec, _, _⟩ := hcleanFin i
  have hip : (sFin i).intentPresent = false := hintFin i (List.mem_finRange i)
  cases hxi : sFin i with | mk ip prw hr rec cop run ref stk fail =>
  simp only [hxi] at hip hcop hrun hlr hrec
  subst hip; subst hcop; subst hrun; subst hlr; subst hrec
  rfl

def audited : List Lean.Name := [
  ``multiReachable_preserves_consistency,
  ``unremovable_successor_preserves_ancestor_chain_forever,
  ``successor_failure_replan_preserves_predecessor_chain,
  ``acyclic_removable_multi_run_restart_converges
]

end KanderFormal.Proofs.ArchivePruneComposition

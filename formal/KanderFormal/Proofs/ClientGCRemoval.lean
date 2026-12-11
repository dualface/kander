import KanderFormal.Machines.ClientGCRemoval
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for client GC power-loss worktree/branch removal and resume recovery
(`Machines.ClientGCRemoval`, `internal/remote/gc_removal.go`).

External Trusted Computing Base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by `depth := 6` differential vector replay across 18 curated events plus
   targeted multi-step traces and source SHA-256 checks in
   `scripts/formal-check.sh`.
3. OS/Git guarantees in `internal/remote/gc_removal.go`: non-blocking exclusive
   per-execution lock (`worktree-<ExecutionID>.lock`), atomic file replacement
   (`fs.WriteTextAtomic`) and regular-file removal without following symlinks,
   accurate directory existence checks, local Git `worktree remove` / `worktree
   list --porcelain -z` / `worktree prune` / `for-each-ref` / `update-ref -d
   <ref> <tip>` CAS semantics, eventual local storage/Git availability for
   recovery retries, and (specifically for `reg = pinned`) external resolution
   of the worktree lock (`unlockRegistration`, e.g. `git worktree unlock`) before
   pruning can converge. -/
namespace KanderFormal.Proofs.ClientGCRemoval

open KanderFormal KanderFormal.Machines.ClientGCRemoval KanderFormal.Proofs.Scalar

private abbrev M := clientGCRemovalMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Decoded state of `ClientGCRemoval`:
- `dir`: 0 = present, 1 = gone
- `reg`: 0 = registered, 1 = prunable, 2 = pinned, 3 = unregistered
- `branch`: 0 = matchesTip, 1 = moved, 2 = gone -/
structure CGR where
  dir : Nat
  reg : Nat
  branch : Nat
  intentPresent : Bool
  recordPresent : Bool
  deriving DecidableEq

def enc (x : CGR) : State :=
  [ ("dir", enumV x.dir),
    ("reg", enumV x.reg),
    ("branch", enumV x.branch),
    ("intentPresent", boolV x.intentPresent),
    ("recordPresent", boolV x.recordPresent) ]

/-- Inductive safety invariant for `ClientGCRemoval`:
1. Enum bounds: `dir < 2`, `reg < 4`, `branch < 3`.
2. When `dir = present` (0): `reg = registered` (0), `branch ≠ gone` (2), and
   `intentPresent = true`.
3. When `dir = gone` (1): `reg ≠ registered` (0) (i.e. `reg ∈ {1, 2, 3}`).
4. Deleting the branch (`branch = gone`) or removing `worktree-intent`
   (`intentPresent = false`) requires `dir = gone` and `reg = unregistered` (3).
5. Removing `worktree-intent` (`intentPresent = false`) requires the branch
   to be settled (`branch = moved` or `branch = gone`).
6. On the `dir = gone` path, `gc-removals` stays present (`recordPresent = true`)
   until `intentPresent = false` (and therefore `reg = unregistered` and
   `branch ∈ {moved, gone}`). -/
def Good (x : CGR) : Prop :=
  x.dir < 2 ∧ x.reg < 4 ∧ x.branch < 3 ∧
  (x.dir = 0 → x.reg = 0 ∧ x.branch ≠ 2 ∧ x.intentPresent = true) ∧
  (x.dir = 1 → x.reg ≠ 0) ∧
  (x.branch = 2 → x.dir = 1 ∧ x.reg = 3) ∧
  (x.intentPresent = false → x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 1 ∨ x.branch = 2)) ∧
  (x.dir = 1 → x.recordPresent = false → x.intentPresent = false)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : CGR, s = enc x ∧ Good x

/-! ## Event step lemmas (fast kernel reduction) -/

theorem step_writeRecord (p : Params) (x : CGR) (hd : x.dir < 2) (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"writeRecord", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = false ∧ x.dir = 0 ∧ x.intentPresent = true ∧
         lockHeld = true ∧ dryRun = false then
        some (enc { x with recordPresent := true })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd
  have hd01 : d = 0 ∨ d = 1 := by omega
  rcases hd01 with rfl | rfl <;> cases rec <;> cases i <;> cases lockHeld <;> cases dryRun <;> rfl

theorem step_removeWorktreeDir (p : Params) (x : CGR) (hd : x.dir < 2)
    (unregNow lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"removeWorktreeDir", [boolV unregNow, boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 0 ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with dir := 1, reg := if unregNow then 3 else 1 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd
  have hd01 : d = 0 ∨ d = 1 := by omega
  rcases hd01 with rfl | rfl <;> cases rec <;> cases unregNow <;> cases lockHeld <;> cases dryRun <;> rfl

theorem step_dropStaleRecord (p : Params) (x : CGR) (hd : x.dir < 2) (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"dropStaleRecord", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 0 ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with recordPresent := false })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd
  have hd01 : d = 0 ∨ d = 1 := by omega
  rcases hd01 with rfl | rfl <;> cases rec <;> cases lockHeld <;> cases dryRun <;> rfl

theorem step_pruneRegistration (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4)
    (lockHeld dryRun stillRegistered stillPrunable : Bool) :
    step M p (enc x) ⟨"pruneRegistration", [boolV lockHeld, boolV dryRun, boolV stillRegistered, boolV stillPrunable]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 1 ∧
         lockHeld = true ∧ dryRun = false then
        some (enc { x with reg := if !stillRegistered then 3 else if stillPrunable then 1 else 2 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;>
    cases rec <;> cases lockHeld <;> cases dryRun <;> cases stillRegistered <;> cases stillPrunable <;> rfl

theorem step_observePinned (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) :
    step M p (enc x) ⟨"observePinned", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 1 then
        some (enc { x with reg := 2 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;> cases rec <;> rfl

theorem step_unlockRegistration (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) :
    step M p (enc x) ⟨"unlockRegistration", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 2 then
        some (enc { x with reg := 1 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;> cases rec <;> rfl

theorem step_unregisterDryRunCheck (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) :
    step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ (x.reg = 3 ∨ x.reg = 1) then
        some (enc x)
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;> cases rec <;> rfl

theorem step_branchMoved (p : Params) (x : CGR) (hb : x.branch < 3) :
    step M p (enc x) ⟨"branchMoved", []⟩ =
      if x.recordPresent = true ∧ x.branch = 0 then
        some (enc { x with branch := 1 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hb
  have hb02 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
  rcases hb02 with rfl | rfl | rfl <;> cases rec <;> rfl

theorem step_observeBranchGone (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3) :
    step M p (enc x) ⟨"observeBranchGone", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ x.branch = 0 then
        some (enc { x with branch := 2 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr hb
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  have hb02 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;>
    rcases hb02 with rfl | rfl | rfl <;> cases rec <;> rfl

theorem step_observeIntentGone (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3) :
    step M p (enc x) ⟨"observeIntentGone", []⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 2 ∨ x.branch = 1) ∧
         x.intentPresent = true then
        some (enc { x with intentPresent := false })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr hb
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  have hb02 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;>
    rcases hb02 with rfl | rfl | rfl <;> cases rec <;> cases i <;> rfl

theorem step_deleteBranch (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3)
    (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"deleteBranch", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ x.branch = 0 ∧
         lockHeld = true ∧ dryRun = false then
        some (enc { x with branch := 2 })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr hb
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  have hb02 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;>
    rcases hb02 with rfl | rfl | rfl <;> cases rec <;> cases lockHeld <;> cases dryRun <;> rfl

theorem step_removeIntent (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3)
    (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"removeIntent", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 2 ∨ x.branch = 1) ∧
         x.intentPresent = true ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with intentPresent := false })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr hb
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  have hb02 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;>
    rcases hb02 with rfl | rfl | rfl <;> cases rec <;> cases i <;>
    cases lockHeld <;> cases dryRun <;> rfl

theorem step_removeRecord (p : Params) (x : CGR) (hd : x.dir < 2) (hr : x.reg < 4) (hb : x.branch < 3)
    (lockHeld dryRun : Bool) :
    step M p (enc x) ⟨"removeRecord", [boolV lockHeld, boolV dryRun]⟩ =
      if x.recordPresent = true ∧ x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 2 ∨ x.branch = 1) ∧
         x.intentPresent = false ∧ lockHeld = true ∧ dryRun = false then
        some (enc { x with recordPresent := false })
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd hr hb
  have hd01 : d = 0 ∨ d = 1 := by omega
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  have hb02 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
  rcases hd01 with rfl | rfl <;> rcases hr03 with rfl | rfl | rfl | rfl <;>
    rcases hb02 with rfl | rfl | rfl <;> cases rec <;> cases i <;>
    cases lockHeld <;> cases dryRun <;> rfl

theorem step_preflightResume (p : Params) (x : CGR) (hd : x.dir < 2)
    (recordValid lockHeld repoOk : Bool) :
    step M p (enc x) ⟨"preflightResume", [boolV recordValid, boolV lockHeld, boolV repoOk]⟩ =
      if x.recordPresent = true ∧ recordValid = true ∧ lockHeld = true ∧
         (x.dir = 0 ∨ repoOk = true) then
        some (enc x)
      else none := by
  cases x with | mk d r b i rec =>
  simp only at hd
  have hd01 : d = 0 ∨ d = 1 := by omega
  rcases hd01 with rfl | rfl <;> cases rec <;> cases recordValid <;> cases lockHeld <;> cases repoOk <;> rfl

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0, 0, 0, true, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = writeRecordEvent ∨ ev = removeWorktreeDirEvent ∨ ev = dropStaleRecordEvent ∨
    ev = pruneRegistrationEvent ∨ ev = observePinnedEvent ∨ ev = unlockRegistrationEvent ∨
    ev = unregisterDryRunCheckEvent ∨ ev = branchMovedEvent ∨ ev = observeBranchGoneEvent ∨
    ev = observeIntentGoneEvent ∨ ev = deleteBranchEvent ∨ ev = removeIntentEvent ∨
    ev = removeRecordEvent ∨ ev = preflightResumeEvent := by
  simpa [M, clientGCRemovalMachine] using h

private theorem args_2b {p : Params} {n1 n2 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2] vs = some args) :
    ∃ b1 b2, vs = [boolV b1, boolV b2] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2], _ => exact ⟨b1, b2, rfl⟩

private theorem args_3b {p : Params} {n1 n2 n3 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3] vs = some args) :
    ∃ b1 b2 b3, vs = [boolV b1, boolV b2, boolV b3] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3], _ => exact ⟨b1, b2, b3, rfl⟩

private theorem args_4b {p : Params} {n1 n2 n3 n4 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3, boolArg n4] vs = some args) :
    ∃ b1 b2 b3 b4, vs = [boolV b1, boolV b2, boolV b3, boolV b4] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3, b4], _ => exact ⟨b1, b2, b3, b4, rfl⟩

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with
    rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [writeRecordEvent] at hstep; rw [step_writeRecord p x hd] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨un, lh, dr, rfl⟩ := args_3b hargs
    dsimp only [removeWorktreeDirEvent] at hstep; rw [step_removeWorktreeDir p x hd] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have ⟨_, hbrne2, _⟩ := hpres hg.2.1
    cases un <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [dropStaleRecordEvent] at hstep; rw [step_dropStaleRecord p x hd] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨lh, dr, sr, sp, rfl⟩ := args_4b hargs
    dsimp only [pruneRegistrationEvent] at hstep; rw [step_pruneRegistration p x hd hreg] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hbrne2 : x.branch ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
    have hintt : x.intentPresent = true := by
      cases hi2 : x.intentPresent
      · have := (hint hi2).2.1; omega
      · rfl
    cases sr <;> cases sp <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [observePinnedEvent] at hstep; rw [step_observePinned p x hd hreg] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hbrne2 : x.branch ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
    have hintt : x.intentPresent = true := by
      cases hi2 : x.intentPresent
      · have := (hint hi2).2.1; omega
      · rfl
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [unlockRegistrationEvent] at hstep; rw [step_unlockRegistration p x hd hreg] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hbrne2 : x.branch ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
    have hintt : x.intentPresent = true := by
      cases hi2 : x.intentPresent
      · have := (hint hi2).2.1; omega
      · rfl
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [unregisterDryRunCheckEvent] at hstep; rw [step_unregisterDryRunCheck p x hd hreg] at hstep
    split at hstep <;> cases hstep
    exact ⟨x, rfl, hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [branchMovedEvent] at hstep; rw [step_branchMoved p x hbr] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hintt : x.intentPresent = true := by
      cases hi2 : x.intentPresent
      · have := (hint hi2).2.2; omega
      · rfl
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [observeBranchGoneEvent] at hstep; rw [step_observeBranchGone p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hintt : x.intentPresent = true := by
      cases hi2 : x.intentPresent
      · have := (hint hi2).2.2; omega
      · rfl
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [observeIntentGoneEvent] at hstep; rw [step_observeIntentGone p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]; omega
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [deleteBranchEvent] at hstep; rw [step_deleteBranch p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    have hintt : x.intentPresent = true := by
      cases hi2 : x.intentPresent
      · have := (hint hi2).2.2; omega
      · rfl
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [removeIntentEvent] at hstep; rw [step_removeIntent p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]; omega
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [removeRecordEvent] at hstep; rw [step_removeRecord p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp_all [Good]
  · obtain ⟨rv, lh, ro, rfl⟩ := args_3b hargs
    dsimp only [preflightResumeEvent] at hstep; rw [step_preflightResume p x hd] at hstep
    split at hstep <;> cases hstep
    exact ⟨x, rfl, hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety theorems -/

/-- Once the task branch tip has moved (`branch = moved`), NO accepted event
can ever delete it (`branch` remains `moved`), while `removeIntent` and
`removeRecord` remain enabled so recovery still converges. -/
theorem moved_branch_never_deleted (p : Params) (x : CGR)
    (hd : x.dir < 2) (hreg : x.reg < 4) (hbr : x.branch < 3)
    (e : Event) (s' : State)
    (hmoved : x.branch = 1) (hstep : step M p (enc x) e = some s') :
    ∃ x' : CGR, s' = enc x' ∧ x'.branch = 1 := by
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with
    rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [writeRecordEvent] at hstep; rw [step_writeRecord p x hd] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨un, lh, dr, rfl⟩ := args_3b hargs
    dsimp only [removeWorktreeDirEvent] at hstep; rw [step_removeWorktreeDir p x hd] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [dropStaleRecordEvent] at hstep; rw [step_dropStaleRecord p x hd] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨lh, dr, sr, sp, rfl⟩ := args_4b hargs
    dsimp only [pruneRegistrationEvent] at hstep; rw [step_pruneRegistration p x hd hreg] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [observePinnedEvent] at hstep; rw [step_observePinned p x hd hreg] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [unlockRegistrationEvent] at hstep; rw [step_unlockRegistration p x hd hreg] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [unregisterDryRunCheckEvent] at hstep; rw [step_unregisterDryRunCheck p x hd hreg] at hstep
    split at hstep <;> cases hstep; exact ⟨x, rfl, hmoved⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [branchMovedEvent] at hstep; rw [step_branchMoved p x hbr] at hstep
    simp [hmoved] at hstep
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [observeBranchGoneEvent] at hstep; rw [step_observeBranchGone p x hd hreg hbr] at hstep
    simp [hmoved] at hstep
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [observeIntentGoneEvent] at hstep; rw [step_observeIntentGone p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [deleteBranchEvent] at hstep; rw [step_deleteBranch p x hd hreg hbr] at hstep
    simp [hmoved] at hstep
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [removeIntentEvent] at hstep; rw [step_removeIntent p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨lh, dr, rfl⟩ := args_2b hargs
    dsimp only [removeRecordEvent] at hstep; rw [step_removeRecord p x hd hreg hbr] at hstep
    split at hstep <;> cases hstep; exact ⟨_, rfl, hmoved⟩
  · obtain ⟨rv, lh, ro, rfl⟩ := args_3b hargs
    dsimp only [preflightResumeEvent] at hstep; rw [step_preflightResume p x hd] at hstep
    split at hstep <;> cases hstep; exact ⟨x, rfl, hmoved⟩

/-- Deleting the task branch (`branch = gone`) or removing `worktree-intent`
(`intentPresent = false`) requires the worktree directory to be gone (`dir = 1`)
AND Git registration completely removed (`reg = 3`). -/
theorem branch_and_intent_require_unregistered_gone_dir {p : Params} {s : State}
    (h : Reachable M p s) :
    ∃ x : CGR, s = enc x ∧
      (x.branch = 2 → x.dir = 1 ∧ x.reg = 3) ∧
      (x.intentPresent = false → x.dir = 1 ∧ x.reg = 3 ∧ (x.branch = 1 ∨ x.branch = 2)) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  exact ⟨x, rfl, hgood.2.2.2.2.2.1, hgood.2.2.2.2.2.2.1⟩

/-- Under the explicit premise `dir = gone` (`x.dir = 1`), the `gc-removals`
record is NEVER removed before `worktree-intent` (`recordPresent = false →
intentPresent = false`). -/
theorem record_removed_after_intent {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : CGR, s = enc x ∧
      (x.dir = 1 → x.recordPresent = false → x.intentPresent = false) := by
  obtain ⟨_, x, rfl, hgood⟩ := reachable_inv h
  exact ⟨x, rfl, hgood.2.2.2.2.2.2.2⟩

/-- When Git reports a `pinned` (locked/non-prunable) registration (`reg = 2`),
ALL GC progress actions are refused (`pruneRegistration`, `unregisterDryRunCheck`,
`deleteBranch`, `removeIntent`, `removeRecord`) and both `canFinishRemoval` and
`dryRunUnregisterAllows` are `false`, keeping the branch, intent, and removal
record safely intact until external `unlockRegistration` makes it `prunable`. -/
theorem pinned_blocks_all_gc_actions (p : Params) (x : CGR)
    (hd : x.dir < 2) (hbr : x.branch < 3) (hpin : x.reg = 2) :
    (∀ lh dr sr sp, step M p (enc x) ⟨"pruneRegistration", [boolV lh, boolV dr, boolV sr, boolV sp]⟩ = none) ∧
    step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ = none ∧
    (∀ lh dr, step M p (enc x) ⟨"deleteBranch", [boolV lh, boolV dr]⟩ = none) ∧
    (∀ lh dr, step M p (enc x) ⟨"removeIntent", [boolV lh, boolV dr]⟩ = none) ∧
    (∀ lh dr, step M p (enc x) ⟨"removeRecord", [boolV lh, boolV dr]⟩ = none) ∧
    evalQuery M p (enc x) canFinishRemovalQuery = some (boolV false) ∧
    evalQuery M p (enc x) dryRunUnregisterAllowsQuery = some (boolV false) := by
  have hr : x.reg < 4 := by omega
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro lh dr sr sp; rw [step_pruneRegistration p x hd hr]; simp [hpin]
  · rw [step_unregisterDryRunCheck p x hd hr]; simp [hpin]
  · intro lh dr; rw [step_deleteBranch p x hd hr hbr]; simp [hpin]
  · intro lh dr; rw [step_removeIntent p x hd hr hbr]; simp [hpin]
  · intro lh dr; rw [step_removeRecord p x hd hr hbr]; simp [hpin]
  · cases x with | mk d r b i rec =>
    simp only at hd hpin; subst hpin
    have hd01 : d = 0 ∨ d = 1 := by omega
    rcases hd01 with rfl | rfl <;> cases rec <;> rfl
  · cases x with | mk d r b i rec =>
    simp only at hd hpin; subst hpin
    have hd01 : d = 0 ∨ d = 1 := by omega
    rcases hd01 with rfl | rfl <;> cases rec <;> rfl

/-- Transient `git worktree prune` failure where Git still reports the entry as
`prunable` (`stillRegistered = true, stillPrunable = true`) keeps `reg = prunable`
(NOT `pinned`), preserves `DryRun` read-only admission, and allows a direct GC
retry (`stillRegistered = false`) to unregister without any `unlockRegistration`. -/
theorem transient_prune_failure_stays_prunable (p : Params) (x : CGR)
    (hrec : x.recordPresent = true) (hd : x.dir = 1) (hpr : x.reg = 1) :
    step M p (enc x) ⟨"pruneRegistration", [boolV true, boolV false, boolV true, boolV true]⟩ =
      some (enc x) ∧
    step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ = some (enc x) ∧
    step M p (enc x) ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩ =
      some (enc { x with reg := 3 }) := by
  cases x with | mk d r b i rec =>
  simp only at hrec hd hpr; subst hrec hd hpr
  exact ⟨rfl, rfl, rfl⟩

/-- `DryRun` `unregister` (`unregisterDryRunCheck` and `dryRunUnregisterAllows`)
admits `registered && prunable` (`reg = 1`) and `unregistered` (`reg = 3`) when
`dir = gone` with zero mutation, while refusing `pinned` (`reg = 2`) and
`dir = present` (`dir = 0`). -/
theorem dryRun_unregister_allows_prunable_readonly (p : Params) (x : CGR)
    (hreg : x.reg < 4) (hr : x.recordPresent = true) (hd : x.dir = 1) :
    (step M p (enc x) ⟨"unregisterDryRunCheck", []⟩ =
      if x.reg = 3 ∨ x.reg = 1 then some (enc x) else none) ∧
    (evalQuery M p (enc x) dryRunUnregisterAllowsQuery =
      some (boolV (decide (x.reg = 3 ∨ x.reg = 1)))) := by
  cases x with | mk d r b i rec =>
  simp only at hreg hr hd
  subst hr hd
  have hr03 : r = 0 ∨ r = 1 ∨ r = 2 ∨ r = 3 := by omega
  rcases hr03 with rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩

/-- Dropping a stale `gc-removals` record when `dir = present` removes only
`recordPresent` and preserves `dir`, `reg`, `branch`, and `intentPresent`. -/
theorem stale_record_dropped_without_touching_branch_or_intent (p : Params) (x : CGR)
    (hr : x.recordPresent = true) (hd : x.dir = 0) :
    step M p (enc x) ⟨"dropStaleRecord", [boolV true, boolV false]⟩ =
      some (enc { x with recordPresent := false }) := by
  rw [step_dropStaleRecord p x (by omega)]; simp [hr, hd]

/-- Every mutating event refuses whenever `dryRun = true` or `lockHeld = false`,
and `preflightResume` refuses damaged records (`recordValid = false`), unheld
locks (`lockHeld = false`), or missing repositories when `dir = gone`. -/
theorem dryRun_and_unlocked_never_mutate (p : Params) (x : CGR)
    (hd : x.dir < 2) (hreg : x.reg < 4) (hbr : x.branch < 3) :
    (∀ lockHeld, step M p (enc x) ⟨"writeRecord", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ unreg lockHeld, step M p (enc x) ⟨"removeWorktreeDir", [boolV unreg, boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"dropStaleRecord", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld sr sp, step M p (enc x) ⟨"pruneRegistration", [boolV lockHeld, boolV true, boolV sr, boolV sp]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"deleteBranch", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"removeIntent", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ lockHeld, step M p (enc x) ⟨"removeRecord", [boolV lockHeld, boolV true]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"writeRecord", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ unreg dryRun, step M p (enc x) ⟨"removeWorktreeDir", [boolV unreg, boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"dropStaleRecord", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun sr sp, step M p (enc x) ⟨"pruneRegistration", [boolV false, boolV dryRun, boolV sr, boolV sp]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"deleteBranch", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"removeIntent", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ dryRun, step M p (enc x) ⟨"removeRecord", [boolV false, boolV dryRun]⟩ = none) ∧
    (∀ lockHeld repoOk, step M p (enc x) ⟨"preflightResume", [boolV false, boolV lockHeld, boolV repoOk]⟩ = none) ∧
    (∀ recordValid repoOk, step M p (enc x) ⟨"preflightResume", [boolV recordValid, boolV false, boolV repoOk]⟩ = none) ∧
    (x.dir = 1 → ∀ recordValid lockHeld, step M p (enc x) ⟨"preflightResume", [boolV recordValid, boolV lockHeld, boolV false]⟩ = none) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro _; rw [step_writeRecord p x hd]; simp
  · intro _ _; rw [step_removeWorktreeDir p x hd]; simp
  · intro _; rw [step_dropStaleRecord p x hd]; simp
  · intro _ _ _; rw [step_pruneRegistration p x hd hreg]; simp
  · intro _; rw [step_deleteBranch p x hd hreg hbr]; simp
  · intro _; rw [step_removeIntent p x hd hreg hbr]; simp
  · intro _; rw [step_removeRecord p x hd hreg hbr]; simp
  · intro _; rw [step_writeRecord p x hd]; simp
  · intro _ _; rw [step_removeWorktreeDir p x hd]; simp
  · intro _; rw [step_dropStaleRecord p x hd]; simp
  · intro _ _ _; rw [step_pruneRegistration p x hd hreg]; simp
  · intro _; rw [step_deleteBranch p x hd hreg hbr]; simp
  · intro _; rw [step_removeIntent p x hd hreg hbr]; simp
  · intro _; rw [step_removeRecord p x hd hreg hbr]; simp
  · intro _ _; rw [step_preflightResume p x hd]; simp
  · intro _ _; rw [step_preflightResume p x hd]; simp
  · intro hd1 _ _; rw [step_preflightResume p x hd]; simp [hd1]

/-! ## Restart projection reachability and conditional power-loss convergence -/

/-- Every valid on-disk + Git restart cut projected by `resumeRemoval` (with
`recordPresent = true`) — including `dir = present`, `dir = gone` with
`reg ∈ {prunable, pinned, unregistered}`, externally moved or already-deleted
branch, and already-deleted `worktree-intent` — is genuinely `Reachable` from
`initial`. -/
theorem restart_projection_reachable (p : Params) (x : CGR)
    (hrec : x.recordPresent = true) (hgood : Good x) :
    Reachable M p (enc x) := by
  obtain ⟨hd, hreg, hbr, hpres, hgone, hbr2, hint, _⟩ := hgood
  have h0 : Reachable M p (enc ⟨0, 0, 0, true, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 0, 0, true, true⟩) :=
    Reachable.step ⟨"writeRecord", [boolV true, boolV false]⟩ h0 rfl
  have h1m : Reachable M p (enc ⟨0, 0, 1, true, true⟩) :=
    Reachable.step ⟨"branchMoved", []⟩ h1 rfl
  have hP0 : Reachable M p (enc ⟨1, 1, 0, true, true⟩) :=
    Reachable.step ⟨"removeWorktreeDir", [boolV false, boolV true, boolV false]⟩ h1 rfl
  have hP1 : Reachable M p (enc ⟨1, 1, 1, true, true⟩) :=
    Reachable.step ⟨"branchMoved", []⟩ hP0 rfl
  have hPin0 : Reachable M p (enc ⟨1, 2, 0, true, true⟩) :=
    Reachable.step ⟨"observePinned", []⟩ hP0 rfl
  have hPin1 : Reachable M p (enc ⟨1, 2, 1, true, true⟩) :=
    Reachable.step ⟨"branchMoved", []⟩ hPin0 rfl
  have hU0 : Reachable M p (enc ⟨1, 3, 0, true, true⟩) :=
    Reachable.step ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩ h1 rfl
  have hU1 : Reachable M p (enc ⟨1, 3, 1, true, true⟩) :=
    Reachable.step ⟨"branchMoved", []⟩ hU0 rfl
  have hU2 : Reachable M p (enc ⟨1, 3, 2, true, true⟩) :=
    Reachable.step ⟨"observeBranchGone", []⟩ hU0 rfl
  have hU1i : Reachable M p (enc ⟨1, 3, 1, false, true⟩) :=
    Reachable.step ⟨"observeIntentGone", []⟩ hU1 rfl
  have hU2i : Reachable M p (enc ⟨1, 3, 2, false, true⟩) :=
    Reachable.step ⟨"observeIntentGone", []⟩ hU2 rfl
  cases x with | mk d r b i recP =>
  simp only at hrec hd hreg hbr hpres hgone hbr2 hint; subst hrec
  have hd01 : d = 0 ∨ d = 1 := by omega
  rcases hd01 with rfl | rfl
  · have ⟨hr0, hbne2, hit⟩ := hpres rfl
    subst hr0 hit
    have hb01 : b = 0 ∨ b = 1 := by omega
    rcases hb01 with rfl | rfl
    · exact h1
    · exact h1m
  · have hrne0 := hgone rfl
    have hr123 : r = 1 ∨ r = 2 ∨ r = 3 := by omega
    rcases hr123 with rfl | rfl | rfl
    · have hbne2 : b ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
      have hit : i = true := by cases i with | false => have := (hint rfl).2.1; omega | true => rfl
      subst hit
      have hb01 : b = 0 ∨ b = 1 := by omega
      rcases hb01 with rfl | rfl
      · exact hP0
      · exact hP1
    · have hbne2 : b ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
      have hit : i = true := by cases i with | false => have := (hint rfl).2.1; omega | true => rfl
      subst hit
      have hb01 : b = 0 ∨ b = 1 := by omega
      rcases hb01 with rfl | rfl
      · exact hPin0
      · exact hPin1
    · have hb012 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
      rcases hb012 with rfl | rfl | rfl
      · have hit : i = true := by cases i with | false => have := (hint rfl).2.2; omega | true => rfl
        subst hit; exact hU0
      · cases i
        · exact hU1i
        · exact hU1
      · cases i
        · exact hU2i
        · exact hU2

def runTrace (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runTrace p s' es

/-- Predicate identifying a pure client-GC action trace (no external
`unlockRegistration` environment intervention). -/
def isPureGCTrace (trace : List Event) : Prop :=
  ∀ e ∈ trace, e.name ≠ "unlockRegistration"

/-- Honest conditional power-loss convergence:
1. From ANY reachable cut with `reg ≠ pinned`, client GC converges via a finite
   sequence of PURE GC steps (`isPureGCTrace`) to `isConverged = true` (leaving
   any moved branch untouched).
2. From ANY reachable cut with `reg = pinned`, pure GC steps are safely blocked
   (`pinned_blocks_all_gc_actions`), and ONLY AFTER external `unlockRegistration`
   (`pinned -> prunable`) does a finite sequence of pure GC steps converge to
   `isConverged = true`. -/
theorem arbitrary_cut_restart_converges {p : Params} {s : State} (h : Reachable M p s) :
    ∃ x : CGR, s = enc x ∧
      (x.reg ≠ 2 →
        ∃ trace : List Event, ∃ sFin : State,
          isPureGCTrace trace ∧
          runTrace p (enc x) trace = some sFin ∧
          evalQuery M p sFin isConvergedQuery = some (boolV true)) ∧
      (x.reg = 2 →
        ∃ trace : List Event, ∃ sFin : State,
          isPureGCTrace trace ∧
          runTrace p (enc x) (⟨"unlockRegistration", []⟩ :: trace) = some sFin ∧
          evalQuery M p sFin isConvergedQuery = some (boolV true)) := by
  obtain ⟨_, x, rfl, hd, hreg, hbr, hpres, hgone, hbr2, hint, hrec⟩ := reachable_inv h
  refine ⟨x, rfl, ?_, ?_⟩
  · intro hne2
    cases x with | mk d r b i recP =>
    simp only at hd hreg hbr hpres hgone hbr2 hint hrec hne2
    have hd01 : d = 0 ∨ d = 1 := by omega
    rcases hd01 with rfl | rfl
    · have ⟨hr0, hbne2, hit⟩ := hpres rfl
      subst hr0 hit
      have hb01 : b = 0 ∨ b = 1 := by omega
      cases recP <;> rcases hb01 with rfl | rfl
      · exact ⟨[⟨"writeRecord", [boolV true, boolV false]⟩,
            ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩,
            ⟨"deleteBranch", [boolV true, boolV false]⟩,
            ⟨"removeIntent", [boolV true, boolV false]⟩,
            ⟨"removeRecord", [boolV true, boolV false]⟩],
          enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
      · exact ⟨[⟨"writeRecord", [boolV true, boolV false]⟩,
            ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩,
            ⟨"removeIntent", [boolV true, boolV false]⟩,
            ⟨"removeRecord", [boolV true, boolV false]⟩],
          enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
      · exact ⟨[⟨"dropStaleRecord", [boolV true, boolV false]⟩,
            ⟨"writeRecord", [boolV true, boolV false]⟩,
            ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩,
            ⟨"deleteBranch", [boolV true, boolV false]⟩,
            ⟨"removeIntent", [boolV true, boolV false]⟩,
            ⟨"removeRecord", [boolV true, boolV false]⟩],
          enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
      · exact ⟨[⟨"dropStaleRecord", [boolV true, boolV false]⟩,
            ⟨"writeRecord", [boolV true, boolV false]⟩,
            ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩,
            ⟨"removeIntent", [boolV true, boolV false]⟩,
            ⟨"removeRecord", [boolV true, boolV false]⟩],
          enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
    · have hrne0 := hgone rfl
      cases recP
      · have hif : i = false := hrec rfl rfl
        have ⟨_, hr3, hb12⟩ := hint hif
        subst hif hr3
        rcases hb12 with rfl | rfl
        · exact ⟨[], enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
        · exact ⟨[], enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
      · have hr13 : r = 1 ∨ r = 3 := by omega
        rcases hr13 with rfl | rfl
        · have hbne2 : b ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
          have hit : i = true := by cases i with | false => have := (hint rfl).2.1; omega | true => rfl
          subst hit
          have hb01 : b = 0 ∨ b = 1 := by omega
          rcases hb01 with rfl | rfl
          · exact ⟨[⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩,
                ⟨"deleteBranch", [boolV true, boolV false]⟩,
                ⟨"removeIntent", [boolV true, boolV false]⟩,
                ⟨"removeRecord", [boolV true, boolV false]⟩],
              enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
          · exact ⟨[⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩,
                ⟨"removeIntent", [boolV true, boolV false]⟩,
                ⟨"removeRecord", [boolV true, boolV false]⟩],
              enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
        · have hb012 : b = 0 ∨ b = 1 ∨ b = 2 := by omega
          rcases hb012 with rfl | rfl | rfl
          · have hit : i = true := by cases i with | false => have := (hint rfl).2.2; omega | true => rfl
            subst hit
            exact ⟨[⟨"deleteBranch", [boolV true, boolV false]⟩,
                ⟨"removeIntent", [boolV true, boolV false]⟩,
                ⟨"removeRecord", [boolV true, boolV false]⟩],
              enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
          · cases i
            · exact ⟨[⟨"removeRecord", [boolV true, boolV false]⟩],
                enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
            · exact ⟨[⟨"removeIntent", [boolV true, boolV false]⟩,
                  ⟨"removeRecord", [boolV true, boolV false]⟩],
                enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
          · cases i
            · exact ⟨[⟨"removeRecord", [boolV true, boolV false]⟩],
                enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
            · exact ⟨[⟨"removeIntent", [boolV true, boolV false]⟩,
                  ⟨"removeRecord", [boolV true, boolV false]⟩],
                enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
  · intro hpin
    cases x with | mk d r b i recP =>
    simp only at hd hreg hbr hpres hgone hbr2 hint hrec hpin; subst hpin
    have hd1 : d = 1 := by
      have hd01 : d = 0 ∨ d = 1 := by omega
      rcases hd01 with rfl | rfl
      · have := (hpres rfl).1; omega
      · rfl
    subst hd1
    have hit : i = true := by cases i with | false => have := (hint rfl).2.1; omega | true => rfl
    subst hit
    have hrect : recP = true := by cases recP with | false => have := hrec rfl rfl; simp at this | true => rfl
    subst hrect
    have hbne2 : b ≠ 2 := by intro h2; have := (hbr2 h2).2; omega
    have hb01 : b = 0 ∨ b = 1 := by omega
    rcases hb01 with rfl | rfl
    · exact ⟨[⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩,
          ⟨"deleteBranch", [boolV true, boolV false]⟩,
          ⟨"removeIntent", [boolV true, boolV false]⟩,
          ⟨"removeRecord", [boolV true, boolV false]⟩],
        enc ⟨1, 3, 2, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩
    · exact ⟨[⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩,
          ⟨"removeIntent", [boolV true, boolV false]⟩,
          ⟨"removeRecord", [boolV true, boolV false]⟩],
        enc ⟨1, 3, 1, false, false⟩, by simp [isPureGCTrace], rfl, rfl⟩

/-! ## Non-vacuous reachability witnesses from `initial` -/

/-- Witness 1 (5 steps): normal path reaches `isConverged = true`. -/
theorem witness_normal_5step_converges (p : Params) :
    ∃ s5 : State,
      Reachable M p s5 ∧
      s5 = enc ⟨1, 3, 2, false, false⟩ ∧
      evalQuery M p s5 isConvergedQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨0, 0, 0, true, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 0, 0, true, true⟩) :=
    Reachable.step ⟨"writeRecord", [boolV true, boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨1, 3, 0, true, true⟩) :=
    Reachable.step ⟨"removeWorktreeDir", [boolV true, boolV true, boolV false]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨1, 3, 2, true, true⟩) :=
    Reachable.step ⟨"deleteBranch", [boolV true, boolV false]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨1, 3, 2, false, true⟩) :=
    Reachable.step ⟨"removeIntent", [boolV true, boolV false]⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨1, 3, 2, false, false⟩) :=
    Reachable.step ⟨"removeRecord", [boolV true, boolV false]⟩ h4 rfl
  exact ⟨_, h5, rfl, rfl⟩

/-- Witness 2 (6 steps): `pruneRegistration` recovery path with a moved branch
preserves the branch (`branch = moved`) and still converges cleanly through
`removeIntent → removeRecord`. -/
theorem witness_pruneRegistration_moved_branch_6step_converges (p : Params) :
    ∃ s2 s6 : State,
      Reachable M p s2 ∧ Reachable M p s6 ∧
      s2 = enc ⟨1, 1, 0, true, true⟩ ∧
      evalQuery M p s2 dryRunUnregisterAllowsQuery = some (boolV true) ∧
      s6 = enc ⟨1, 3, 1, false, false⟩ ∧
      evalQuery M p s6 isConvergedQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨0, 0, 0, true, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 0, 0, true, true⟩) :=
    Reachable.step ⟨"writeRecord", [boolV true, boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨1, 1, 0, true, true⟩) :=
    Reachable.step ⟨"removeWorktreeDir", [boolV false, boolV true, boolV false]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨1, 3, 0, true, true⟩) :=
    Reachable.step ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨1, 3, 1, true, true⟩) :=
    Reachable.step ⟨"branchMoved", []⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨1, 3, 1, false, true⟩) :=
    Reachable.step ⟨"removeIntent", [boolV true, boolV false]⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨1, 3, 1, false, false⟩) :=
    Reachable.step ⟨"removeRecord", [boolV true, boolV false]⟩ h5 rfl
  exact ⟨_, _, h2, h6, rfl, rfl, rfl, rfl⟩

/-- Witness 3 (8 steps): `pinned` refuses `pruneRegistration` and
`unregisterDryRunCheck`, then external `unlockRegistration` makes it `prunable`
so GC prunes and converges cleanly to `isConverged = true`. -/
theorem witness_pinned_stalls_until_unlock_converges (p : Params) :
    ∃ sPin sDone : State,
      Reachable M p sPin ∧ Reachable M p sDone ∧
      sPin = enc ⟨1, 2, 0, true, true⟩ ∧
      step M p sPin ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩ = none ∧
      evalQuery M p sPin canFinishRemovalQuery = some (boolV false) ∧
      sDone = enc ⟨1, 3, 2, false, false⟩ ∧
      evalQuery M p sDone isConvergedQuery = some (boolV true) := by
  have h0 : Reachable M p (enc ⟨0, 0, 0, true, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 0, 0, true, true⟩) :=
    Reachable.step ⟨"writeRecord", [boolV true, boolV false]⟩ h0 rfl
  have h2 : Reachable M p (enc ⟨1, 1, 0, true, true⟩) :=
    Reachable.step ⟨"removeWorktreeDir", [boolV false, boolV true, boolV false]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨1, 2, 0, true, true⟩) :=
    Reachable.step ⟨"observePinned", []⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨1, 1, 0, true, true⟩) :=
    Reachable.step ⟨"unlockRegistration", []⟩ h3 rfl
  have h5 : Reachable M p (enc ⟨1, 3, 0, true, true⟩) :=
    Reachable.step ⟨"pruneRegistration", [boolV true, boolV false, boolV false, boolV false]⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨1, 3, 2, true, true⟩) :=
    Reachable.step ⟨"deleteBranch", [boolV true, boolV false]⟩ h5 rfl
  have h7 : Reachable M p (enc ⟨1, 3, 2, false, true⟩) :=
    Reachable.step ⟨"removeIntent", [boolV true, boolV false]⟩ h6 rfl
  have h8 : Reachable M p (enc ⟨1, 3, 2, false, false⟩) :=
    Reachable.step ⟨"removeRecord", [boolV true, boolV false]⟩ h7 rfl
  exact ⟨_, _, h3, h8, rfl, rfl, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``moved_branch_never_deleted,
  ``branch_and_intent_require_unregistered_gone_dir,
  ``record_removed_after_intent,
  ``pinned_blocks_all_gc_actions,
  ``transient_prune_failure_stays_prunable,
  ``dryRun_unregister_allows_prunable_readonly,
  ``stale_record_dropped_without_touching_branch_or_intent,
  ``dryRun_and_unlocked_never_mutate,
  ``restart_projection_reachable,
  ``arbitrary_cut_restart_converges,
  ``witness_normal_5step_converges,
  ``witness_pruneRegistration_moved_branch_6step_converges,
  ``witness_pinned_stalls_until_unlock_converges
]

end KanderFormal.Proofs.ClientGCRemoval

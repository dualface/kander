import KanderFormal.Semantics

/-! Stateful decision kernel for client GC power-loss worktree/branch removal
and resume recovery (`internal/remote/gc_removal.go`).

Models the exact crash-safe sequence for one generation:
  writeRecord -> removeWorktreeDir -> [pruneRegistration] ->
  deleteBranch (or branchMoved) -> removeIntent -> removeRecord

Preserves:
- Dropping a stale `gc-removals` record when the worktree directory still
  exists without touching the task branch or `worktree-intent`.
- `DryRun` read-only admission of a `registered && prunable` worktree entry in
  `unregister` (`gc_removal.go:111`) while refusing `pinned` entries and
  performing zero writes.
- Safe stall when Git reports a `pinned` (locked/non-prunable) registration:
  `pruneRegistration` requires `reg = prunable` and refuses `pinned`, keeping
  the branch, intent, and removal record intact until an external
  `unlockRegistration` clears the pin (`pinned -> prunable`).
- Refusing to delete a branch whose tip has moved (`branchMoved`) while still
  removing `worktree-intent` and `gc-removals` in order so resume converges.
- Under `dir = gone`, strictly deleting `worktree-intent` before `gc-removals`.
- Zero writes on damaged records, unheld execution lock, missing repository, or
  `DryRun`. -/
namespace KanderFormal.Machines.ClientGCRemoval

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def dirLit (c : String) : Expr := .enumLit "dirStatus" c
def dirIs (c : String) : Expr := eqE (f "dir") (dirLit c)

def regLit (c : String) : Expr := .enumLit "regStatus" c
def regIs (c : String) : Expr := eqE (f "reg") (regLit c)

def brLit (c : String) : Expr := .enumLit "branchStatus" c
def brIs (c : String) : Expr := eqE (f "branch") (brLit c)

def branchSettledExpr : Expr := orE (brIs "gone") (brIs "moved")

/-- Atomically write `gc-removals/<task>/g<gen>.json` before running
`git worktree remove` (`internal/remote/gc_removal.go`). -/
def writeRecordEvent : EventDecl where
  name := "writeRecord"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (notE (f "recordPresent"))
    (andE (dirIs "present")
      (andE (f "intentPresent")
        (andE (a "lockHeld") (notE (a "dryRun")))))
  assigns := [("recordPresent", .boolLit true)]

/-- Remove the worktree directory (`git worktree remove`).
`unregisteredNow = true` models a clean removal that also dropped Git's worktree
registration; `false` models a crash or error after the directory vanished while
Git still lists the entry as `prunable`. -/
def removeWorktreeDirEvent : EventDecl where
  name := "removeWorktreeDir"
  args := [boolArg "unregisteredNow", boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "present")
      (andE (a "lockHeld") (notE (a "dryRun"))))
  assigns := [
    ("dir", dirLit "gone"),
    ("reg", .ite (a "unregisteredNow") (regLit "unregistered") (regLit "prunable"))
  ]

/-- Drop a stale `gc-removals` record when the worktree directory still exists,
leaving the task branch and `worktree-intent` completely untouched. -/
def dropStaleRecordEvent : EventDecl where
  name := "dropStaleRecord"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "present")
      (andE (a "lockHeld") (notE (a "dryRun"))))
  assigns := [("recordPresent", .boolLit false)]

/-- Run `git worktree prune` in a real run when the worktree directory is gone
and Git lists the entry as `prunable`, then record the complete post-prune
`worktreeRegistration` observation `(stillRegistered, stillPrunable)`:
- `stillRegistered = false` -> `unregistered` (prune succeeded).
- `stillRegistered = true, stillPrunable = true` -> stays `prunable` (transient
  `git worktree prune` failure; retryable directly without external unlock and
  still read-only admitted by `DryRun`).
- `stillRegistered = true, stillPrunable = false` -> `pinned` (truly locked /
  non-prunable; refused until external `unlockRegistration`). -/
def pruneRegistrationEvent : EventDecl where
  name := "pruneRegistration"
  args := [boolArg "lockHeld", boolArg "dryRun", boolArg "stillRegistered", boolArg "stillPrunable"]
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (regIs "prunable")
        (andE (a "lockHeld") (notE (a "dryRun")))))
  assigns := [
    ("reg",
      .ite (notE (a "stillRegistered"))
        (regLit "unregistered")
        (.ite (a "stillPrunable") (regLit "prunable") (regLit "pinned")))
  ]

/-- External environment event: a `prunable` registration is observed as
`pinned` (locked/non-prunable) by `git worktree list --porcelain -z`. -/
def observePinnedEvent : EventDecl where
  name := "observePinned"
  args := []
  guard := andE (f "recordPresent") (andE (dirIs "gone") (regIs "prunable"))
  assigns := [("reg", regLit "pinned")]

/-- External environment event: a pinned (locked/non-prunable) Git worktree
registration becomes prunable again (e.g., `git worktree unlock` or resolving
the prune failure) so a subsequent GC run can unregister it. -/
def unlockRegistrationEvent : EventDecl where
  name := "unlockRegistration"
  args := []
  guard := andE (f "recordPresent") (andE (dirIs "gone") (regIs "pinned"))
  assigns := [("reg", regLit "prunable")]

/-- Read-only `DryRun` admission check in `unregister`
(`registered && (!DryRun || !prunable)`). Accepts `unregistered` and `prunable`
without mutating state; refuses `pinned` entries and `dir = present`. -/
def unregisterDryRunCheckEvent : EventDecl where
  name := "unregisterDryRunCheck"
  args := []
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (orE (regIs "unregistered") (regIs "prunable")))
  assigns := []

/-- Environment event: the task branch ref moved to a different commit than
`record.Tip` before CAS deletion. -/
def branchMovedEvent : EventDecl where
  name := "branchMoved"
  args := []
  guard := andE (f "recordPresent") (brIs "matchesTip")
  assigns := [("branch", brLit "moved")]

/-- Restart/external observation event: once the worktree directory is gone and
Git registration is cleared, `for-each-ref` observes that the task branch ref
was already deleted (e.g. by an interrupted run prior to restart). -/
def observeBranchGoneEvent : EventDecl where
  name := "observeBranchGone"
  args := []
  guard := andE (f "recordPresent")
    (andE (dirIs "gone") (andE (regIs "unregistered") (brIs "matchesTip")))
  assigns := [("branch", brLit "gone")]

/-- Restart/external observation event: once the worktree directory is gone,
Git registration is cleared, and the branch is settled, disk inspection
observes that `worktree-intent` is already absent (e.g. removed before a crash
between `removeIntent` and `removeRecord`). -/
def observeIntentGoneEvent : EventDecl where
  name := "observeIntentGone"
  args := []
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (regIs "unregistered")
        (andE branchSettledExpr (f "intentPresent"))))
  assigns := [("intentPresent", .boolLit false)]

/-- Compare-and-swap delete `refs/heads/<branch>` via `git update-ref -d`.
Permitted only when the directory is gone, Git no longer registers the worktree,
the branch still matches `record.Tip`, the execution lock is held, and
`dryRun = false`. -/
def deleteBranchEvent : EventDecl where
  name := "deleteBranch"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (regIs "unregistered")
        (andE (brIs "matchesTip")
          (andE (a "lockHeld") (notE (a "dryRun"))))))
  assigns := [("branch", brLit "gone")]

/-- Delete `worktree-intents/<task>/g<gen>.json`. Requires the directory gone,
Git unregistered, the branch already deleted or safely preserved as moved, lock
held, and `dryRun = false`. -/
def removeIntentEvent : EventDecl where
  name := "removeIntent"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (regIs "unregistered")
        (andE branchSettledExpr
          (andE (f "intentPresent")
            (andE (a "lockHeld") (notE (a "dryRun")))))))
  assigns := [("intentPresent", .boolLit false)]

/-- Delete `gc-removals/<task>/g<gen>.json` LAST on the `dir = gone` path,
strictly after `worktree-intent` is already removed. -/
def removeRecordEvent : EventDecl where
  name := "removeRecord"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (regIs "unregistered")
        (andE branchSettledExpr
          (andE (notE (f "intentPresent"))
            (andE (a "lockHeld") (notE (a "dryRun")))))))
  assigns := [("recordPresent", .boolLit false)]

/-- Pure preflight gate for `resumeRemoval`: requires a valid `gc-removals`
record, a held execution lock, and (when `dir = gone`) a reachable repository.
Refuses damaged records, unheld locks, or missing repositories with zero writes. -/
def preflightResumeEvent : EventDecl where
  name := "preflightResume"
  args := [boolArg "recordValid", boolArg "lockHeld", boolArg "repoOk"]
  guard := andE (f "recordPresent")
    (andE (a "recordValid")
      (andE (a "lockHeld")
        (orE (dirIs "present") (a "repoOk"))))
  assigns := []

/-- Whether `unregister` allows a read-only `DryRun` to proceed (`unregistered`
or `prunable`, never `pinned` or `dir = present`). -/
def dryRunUnregisterAllowsQuery : QueryDecl where
  name := "dryRunUnregisterAllows"
  ty := .base .bool
  body := andE (f "recordPresent")
    (andE (dirIs "gone")
      (orE (regIs "unregistered") (regIs "prunable")))

/-- Whether a real run may enter `finishRemoval` (directory gone and Git
registration completely cleared). -/
def canFinishRemovalQuery : QueryDecl where
  name := "canFinishRemoval"
  ty := .base .bool
  body := andE (f "recordPresent") (andE (dirIs "gone") (regIs "unregistered"))

/-- Whether the removal has safely converged on disk: directory gone, Git
unregistered, branch deleted or preserved after move, intent removed, and
removal record removed. -/
def isConvergedQuery : QueryDecl where
  name := "isConverged"
  ty := .base .bool
  body := andE (dirIs "gone")
    (andE (regIs "unregistered")
      (andE branchSettledExpr
        (andE (notE (f "intentPresent")) (notE (f "recordPresent")))))

def clientGCRemovalMachine : Machine where
  name := "clientgcremoval"
  enums := [
    ⟨"dirStatus", ["present", "gone"]⟩,
    ⟨"regStatus", ["registered", "prunable", "pinned", "unregistered"]⟩,
    ⟨"branchStatus", ["matchesTip", "moved", "gone"]⟩
  ]
  params := []
  fields := [
    ⟨"dir", .scalar (.enum "dirStatus"), enumV 0⟩,
    ⟨"reg", .scalar (.enum "regStatus"), enumV 0⟩,
    ⟨"branch", .scalar (.enum "branchStatus"), enumV 0⟩,
    ⟨"intentPresent", .scalar .bool, boolV true⟩,
    ⟨"recordPresent", .scalar .bool, boolV false⟩
  ]
  events := [
    writeRecordEvent,
    removeWorktreeDirEvent,
    dropStaleRecordEvent,
    pruneRegistrationEvent,
    observePinnedEvent,
    unlockRegistrationEvent,
    unregisterDryRunCheckEvent,
    branchMovedEvent,
    observeBranchGoneEvent,
    observeIntentGoneEvent,
    deleteBranchEvent,
    removeIntentEvent,
    removeRecordEvent,
    preflightResumeEvent
  ]
  queries := [
    dryRunUnregisterAllowsQuery,
    canFinishRemovalQuery,
    isConvergedQuery
  ]

end KanderFormal.Machines.ClientGCRemoval

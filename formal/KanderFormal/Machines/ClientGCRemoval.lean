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
`git worktree remove` (`internal/remote/gc_removal.go:48-58`). -/
def writeRecordEvent : EventDecl where
  name := "writeRecord"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (notE (f "recordPresent"))
    (andE (dirIs "present")
      (andE (f "intentPresent")
        (andE (a "lockHeld") (notE (a "dryRun")))))
  assigns := [("recordPresent", .boolLit true)]

/-- Remove the worktree directory (`git worktree remove`,
`internal/remote/gc_removal.go:60-84`). `unregisteredNow = true` models a clean
removal that also dropped Git's worktree registration; `false` models a crash
or error after the directory vanished while Git still lists the entry as
`prunable`. -/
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

/-- Drop a stale `gc-removals` record when the worktree directory still exists
(`removeWorktree` line 71-76 and `resumeRemoval` line 257-264), leaving the
task branch and `worktree-intent` completely untouched. -/
def dropStaleRecordEvent : EventDecl where
  name := "dropStaleRecord"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "present")
      (andE (a "lockHeld") (notE (a "dryRun"))))
  assigns := [("recordPresent", .boolLit false)]

/-- Run `git worktree prune` in a real run (`unregister`,
`internal/remote/gc_removal.go:98-115`) when the worktree directory is gone but
Git still registers the path. `pruneOk = true` clears the registration;
`pruneOk = false` leaves the entry `pinned` (non-prunable/still registered). -/
def pruneRegistrationEvent : EventDecl where
  name := "pruneRegistration"
  args := [boolArg "lockHeld", boolArg "dryRun", boolArg "pruneOk"]
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (orE (regIs "prunable") (regIs "pinned"))
        (andE (a "lockHeld") (notE (a "dryRun")))))
  assigns := [
    ("reg", .ite (a "pruneOk") (regLit "unregistered") (regLit "pinned"))
  ]

/-- Read-only `DryRun` admission check in `unregister`
(`internal/remote/gc_removal.go:111`: `registered && (!DryRun || !prunable)`).
Accepts `unregistered` and `prunable` without mutating state; refuses `pinned`
entries and any state where the directory is still present. -/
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

/-- Compare-and-swap delete `refs/heads/<branch>` via `git update-ref -d`
(`finishRemoval`, `internal/remote/gc_removal.go:158-163`). Permitted only when
the directory is gone, Git no longer registers the worktree, the branch still
matches `record.Tip`, the execution lock is held, and `dryRun = false`. -/
def deleteBranchEvent : EventDecl where
  name := "deleteBranch"
  args := [boolArg "lockHeld", boolArg "dryRun"]
  guard := andE (f "recordPresent")
    (andE (dirIs "gone")
      (andE (regIs "unregistered")
        (andE (brIs "matchesTip")
          (andE (a "lockHeld") (notE (a "dryRun"))))))
  assigns := [("branch", brLit "gone")]

/-- Delete `worktree-intents/<task>/g<gen>.json` (`finishRemoval`,
`internal/remote/gc_removal.go:167-171`). Requires the directory gone, Git
unregistered, the branch already deleted or safely preserved as moved, lock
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

/-- Delete `gc-removals/<task>/g<gen>.json` LAST on the `dir = gone` path
(`finishRemoval`, `internal/remote/gc_removal.go:172-176`), strictly after
`worktree-intent` is already removed. -/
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

/-- Pure preflight gate for `resumeRemoval`
(`internal/remote/gc_removal.go:230-268`): requires a valid `gc-removals`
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
    unregisterDryRunCheckEvent,
    branchMovedEvent,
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

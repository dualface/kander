import KanderFormal.Semantics

/-! Stateful decision kernel for server GC staged roster cleanup
(`internal/server/gc_rosters.go`).

Models per-candidate staged roster evaluation and crash-safe removal across
both `publication-rosters/` and `integration-rosters/`:
1. `evaluate`: classifies a candidate roster directory under `importPend`,
   `txPending`, `lockBusy`, `damaged`, `activeRef`, `ageDue`, and `dryRun`:
   - `importPend || txPending || lockBusy` -> `stopped` (aborts stage, zero
     mutation, not `kept`).
   - `damaged` (symlink, unreadable, corrupt, unexpected entry, or unreadable
     target state) -> `kept` (recorded in `Rosters.Kept`, zero mutation).
   - `activeRef || !ageDue` (live `prepared` publication, live `reserved` or
     `pushing` integration, or within `--older-than`) -> `skip` (preserved
     silently, NOT recorded in `Rosters.Kept`, zero mutation).
   - `dryRun` on an eligible candidate -> `planDelete` (counts only, zero
     mutation).
   - otherwise -> `delete` (authorized for crash-safe deletion).
2. Crash-safe deletion ordering:
   - `integration` rosters with `head.json` present (`headPresent = true`) MUST
     run `removeHead` first; `removeParts` requires `!headPresent`.
   - `publication` rosters (`headPresent = false`) and crash-resumed
     `integration` rosters whose `head.json` was already removed (`hasHead = false`)
     proceed directly to `removeParts`.
   - `finishClean` runs only once `!headPresent && !partsPresent`.
   - Any removal failure (`ok = false`) transitions `verdict` to `kept` and
     blocks all further mutations of that candidate. -/
namespace KanderFormal.Machines.ServerGCRoster

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def kindLit (c : String) : Expr := .enumLit "rosterKind" c
def kindIs (c : String) : Expr := eqE (f "kind") (kindLit c)

def verdictLit (c : String) : Expr := .enumLit "rosterVerdict" c
def verdictIs (c : String) : Expr := eqE (f "verdict") (verdictLit c)

def phaseLit (c : String) : Expr := .enumLit "removePhase" c
def phaseIs (c : String) : Expr := eqE (f "phase") (phaseLit c)

def evaluateEvent : EventDecl where
  name := "evaluate"
  args := [
    ⟨"kind", .scalar (.enum "rosterKind")⟩,
    boolArg "hasHead",
    boolArg "importPend",
    boolArg "txPending",
    boolArg "lockBusy",
    boolArg "damaged",
    boolArg "activeRef",
    boolArg "ageDue",
    boolArg "dryRun"
  ]
  guard := andE (verdictIs "unchecked") (phaseIs "intact")
  assigns := [
    ("kind", a "kind"),
    ("headPresent", andE (eqE (a "kind") (kindLit "integration")) (a "hasHead")),
    ("partsPresent", .boolLit true),
    ("phase", phaseLit "intact"),
    ("dryRun", a "dryRun"),
    ("verdict",
      .ite (orE (a "importPend") (orE (a "txPending") (a "lockBusy")))
        (verdictLit "stopped")
        (.ite (a "damaged")
          (verdictLit "kept")
          (.ite (orE (a "activeRef") (notE (a "ageDue")))
            (verdictLit "skip")
            (.ite (a "dryRun")
              (verdictLit "planDelete")
              (verdictLit "delete")))))
  ]

def removeHeadEvent : EventDecl where
  name := "removeHead"
  args := [boolArg "ok"]
  guard := andE (verdictIs "delete")
    (andE (notE (f "dryRun"))
      (andE (kindIs "integration") (andE (f "headPresent") (f "partsPresent"))))
  assigns := [
    ("headPresent", .ite (a "ok") (.boolLit false) (.boolLit true)),
    ("phase", .ite (a "ok") (phaseLit "headGone") (phaseLit "intact")),
    ("verdict", .ite (a "ok") (verdictLit "delete") (verdictLit "kept"))
  ]

def removePartsEvent : EventDecl where
  name := "removeParts"
  args := [boolArg "ok"]
  guard := andE (verdictIs "delete")
    (andE (notE (f "dryRun"))
      (andE (notE (f "headPresent")) (f "partsPresent")))
  assigns := [
    ("partsPresent", .ite (a "ok") (.boolLit false) (.boolLit true)),
    ("phase", .ite (a "ok") (phaseLit "partsGone") (f "phase")),
    ("verdict", .ite (a "ok") (verdictLit "delete") (verdictLit "kept"))
  ]

def finishCleanEvent : EventDecl where
  name := "finishClean"
  args := [boolArg "ok"]
  guard := andE (verdictIs "delete")
    (andE (notE (f "dryRun"))
      (andE (notE (f "headPresent")) (notE (f "partsPresent"))))
  assigns := [
    ("verdict", .ite (a "ok") (verdictLit "removed") (verdictLit "kept"))
  ]

def canDeleteHeadQuery : QueryDecl where
  name := "canDeleteHead"
  ty := .base .bool
  body := andE (verdictIs "delete")
    (andE (notE (f "dryRun"))
      (andE (kindIs "integration") (andE (f "headPresent") (f "partsPresent"))))

def canDeletePartsQuery : QueryDecl where
  name := "canDeleteParts"
  ty := .base .bool
  body := andE (verdictIs "delete")
    (andE (notE (f "dryRun"))
      (andE (notE (f "headPresent")) (f "partsPresent")))

def canFinishCleanQuery : QueryDecl where
  name := "canFinishClean"
  ty := .base .bool
  body := andE (verdictIs "delete")
    (andE (notE (f "dryRun"))
      (andE (notE (f "headPresent")) (notE (f "partsPresent"))))

def canMutateQuery : QueryDecl where
  name := "canMutate"
  ty := .base .bool
  body := andE (verdictIs "delete") (notE (f "dryRun"))

def isPlannedQuery : QueryDecl where
  name := "isPlanned"
  ty := .base .bool
  body := verdictIs "planDelete"

def isSkippedQuery : QueryDecl where
  name := "isSkipped"
  ty := .base .bool
  body := verdictIs "skip"

def isKeptQuery : QueryDecl where
  name := "isKept"
  ty := .base .bool
  body := verdictIs "kept"

def isRemovedQuery : QueryDecl where
  name := "isRemoved"
  ty := .base .bool
  body := verdictIs "removed"

def isStoppedQuery : QueryDecl where
  name := "isStopped"
  ty := .base .bool
  body := verdictIs "stopped"

def serverGCRosterMachine : Machine where
  name := "servergcroster"
  enums := [
    ⟨"rosterKind", ["publication", "integration"]⟩,
    ⟨"rosterVerdict", ["unchecked", "skip", "planDelete", "delete", "removed", "kept", "stopped"]⟩,
    ⟨"removePhase", ["intact", "headGone", "partsGone"]⟩
  ]
  params := []
  fields := [
    ⟨"kind", .scalar (.enum "rosterKind"), enumV 0⟩,
    ⟨"verdict", .scalar (.enum "rosterVerdict"), enumV 0⟩,
    ⟨"phase", .scalar (.enum "removePhase"), enumV 0⟩,
    ⟨"headPresent", .scalar .bool, boolV false⟩,
    ⟨"partsPresent", .scalar .bool, boolV true⟩,
    ⟨"dryRun", .scalar .bool, boolV false⟩
  ]
  events := [
    evaluateEvent,
    removeHeadEvent,
    removePartsEvent,
    finishCleanEvent
  ]
  queries := [
    canDeleteHeadQuery,
    canDeletePartsQuery,
    canFinishCleanQuery,
    canMutateQuery,
    isPlannedQuery,
    isSkippedQuery,
    isKeptQuery,
    isRemovedQuery,
    isStoppedQuery
  ]

end KanderFormal.Machines.ServerGCRoster

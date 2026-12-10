import KanderFormal.Semantics

/-
The issue import uniqueness and anchor decision kernel (`internal/issue/import.go`,
`internal/board/import.go`, `internal/server/issues.go`).

Models canonical `SourceKey` identity validation, the read-only fast-path reuse
check (`LoadIndex`), cross-schema exclusive-board card scanning (including
fail-closed refusal on corrupt or unreadable `source/github-issue.json`), and
deterministic reuse vs `canonical`/`alternative` creation vs refusal decisions
for one canonical `SourceKey`.
-/
namespace KanderFormal.Machines.IssueImport

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def ge (x y : Expr) : Expr := .cmp .ge x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def scanLit (c : String) : Expr := .enumLit "scanState" c
def scanIs (c : String) : Expr := eq (f "scanState") (scanLit c)
def decLit (c : String) : Expr := .enumLit "decision" c
def decIs (c : String) : Expr := eq (f "decision") (decLit c)
def kindLit (c : String) : Expr := .enumLit "cardKind" c
def kindIs (c : String) : Expr := eq (a "kind") (kindLit c)

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }

def isSameKeyKind : Expr :=
  orE (kindIs "validSameKeyKnownSchema") (kindIs "validSameKeyUnknownSchema")

/-- Canonical `SourceKey`, repository, issue number, and reply identity check. -/
def validateIdentityEvent : EventDecl where
  name := "validateIdentity"
  args := [
    boolArg "repoValid",
    boolArg "numberPositive",
    boolArg "keyMatches",
    boolArg "urlMatches",
    boolArg "replyMatches"
  ]
  guard :=
    andE (a "repoValid")
      (andE (a "numberPositive")
        (andE (a "keyMatches") (andE (a "urlMatches") (a "replyMatches"))))
  assigns := []

/-- Read-only fast-path reuse check in `Import` before contacting the remote
provider (`LoadIndex` skips unknown schema versions and corrupt bindings). -/
def fastPathReuseEvent : EventDecl where
  name := "fastPathReuse"
  args := [boolArg "inKnownSchemaIndex"]
  guard := a "inKnownSchemaIndex"
  assigns := []

/-- Starts a fresh import attempt for the same canonical `SourceKey`, resetting
scan and decision progress while preserving the board's `anchorCount`. -/
def beginAttemptEvent : EventDecl where
  name := "beginAttempt"
  args := []
  guard := .boolLit true
  assigns := [
    ("scanState", scanLit "searching"),
    ("decision", decLit "none")
  ]

/-- `findImportedCard` inspects one card in deterministic order. Matching the
canonical `SourceKey` transitions to `matchedExisting` regardless of
`SchemaVersion` (known 1 or unknown future versions), and any corrupt or
unreadable attachment transitions to `scanError`; both outcomes latch
monotonically for the remainder of the scan. -/
def inspectCardEvent : EventDecl where
  name := "inspectCard"
  args := [{ name := "kind", ty := .scalar (.enum "cardKind") }]
  guard := decIs "none"
  assigns := [
    ("scanState",
      .ite (scanIs "searching")
        (.ite isSameKeyKind
          (scanLit "matchedExisting")
          (.ite (kindIs "corruptOrReadError") (scanLit "scanError") (scanLit "searching")))
        (f "scanState")),
    ("anchorCount",
      .ite (andE (scanIs "searching")
              (andE isSameKeyKind
                (andE (eq (f "anchorCount") (.natLit 0)) (ge (p "maxAnchors") (.natLit 1)))))
        (.natLit 1)
        (f "anchorCount"))
  ]

/-- Finalizes the import attempt after scanning the board: invalid identity or
scan error always refuses without modifying `anchorCount`; a matched existing
card always reuses without creating; otherwise creation happens only when
`anchorCount == 0` in deterministic `canonical` -> `alternative` -> `refuse`
order. -/
def decideEvent : EventDecl where
  name := "decide"
  args := [
    boolArg "identityValid",
    boolArg "canonicalFree",
    boolArg "alternativeFree"
  ]
  guard := decIs "none"
  assigns := [
    ("decision",
      .ite (orE (notE (a "identityValid")) (scanIs "scanError"))
        (decLit "refuse")
        (.ite (scanIs "matchedExisting")
          (decLit "reuse")
          (.ite (andE (eq (f "anchorCount") (.natLit 0)) (a "canonicalFree"))
            (decLit "createCanonical")
            (.ite (andE (eq (f "anchorCount") (.natLit 0)) (a "alternativeFree"))
              (decLit "createAlternative")
              (decLit "refuse"))))),
    ("anchorCount",
      .ite (andE (a "identityValid")
              (andE (scanIs "searching")
                (andE (eq (f "anchorCount") (.natLit 0))
                  (orE (a "canonicalFree") (a "alternativeFree")))))
        (.natLit 1)
        (f "anchorCount"))
  ]

def issueImportMachine : Machine where
  name := "issueimport"
  enums := [
    { name := "scanState", ctors := ["searching", "matchedExisting", "scanError"] },
    { name := "decision", ctors := ["none", "reuse", "createCanonical", "createAlternative", "refuse"] },
    { name := "cardKind", ctors := ["absent", "validSameKeyKnownSchema", "validSameKeyUnknownSchema", "validOtherKey", "corruptOrReadError"] }
  ]
  params := ["maxAnchors"]
  fields := [
    { name := "anchorCount", ty := .scalar (.nat "maxAnchors"), init := natV 0 },
    { name := "scanState", ty := .scalar (.enum "scanState"), init := enumV 0 },
    { name := "decision", ty := .scalar (.enum "decision"), init := enumV 0 }
  ]
  events := [
    validateIdentityEvent,
    fastPathReuseEvent,
    beginAttemptEvent,
    inspectCardEvent,
    decideEvent
  ]
  queries := [
    { name := "isScanDone", ty := .base .bool, body := ne (f "scanState") (scanLit "searching") },
    { name := "shouldCreate", ty := .base .bool, body := orE (decIs "createCanonical") (decIs "createAlternative") },
    { name := "shouldReuse", ty := .base .bool, body := decIs "reuse" },
    { name := "shouldRefuse", ty := .base .bool, body := decIs "refuse" },
    { name := "hasAnchor", ty := .base .bool, body := ge (f "anchorCount") (.natLit 1) }
  ]

end KanderFormal.Machines.IssueImport

import KanderFormal.Semantics

/-!
The residual ledger decision kernel (`internal/board/residual*.go`,
`internal/board/prune.go`, `internal/server/residuals.go`).

Models every pure business judgment of the residual ledger outside the
per-item sequence reduction (`ResidualEffective.lean`) and the existing
completion/review snapshot guards (`CompletionEvidence.lean`):

- Write-once activation (`openActivation` for `control/residual-activation.json`)
- Caller attribution (`resolveActor` for `residualActor`)
- 64-bit counter overflow guards (`checkCounter` for `Seq` and `Next`)
- Card and ledger schema guards (`checkCardRecord`, `checkSeqOrIndexSchema`)
- Completion record state, shape, category, and supersede rules (`admitRecordState`,
  `admitRecordShape`, `admitRecordCategory`, `supersedeOnRecord`, distinguishing
  ordinary replacement from wrap-up grant append including `none = true`)
- Triage and accept-proposed author admission (`admitTriageAuthor`), batch limits
  (`admitTriageBatch`), live item lookup (`admitLiveItem`), and online state/ref/reason
  validation (`admitTriageRecord`)
- Project listing vs proposal-acceptance filter rules (`admitListFilter`,
  `admitAnyCategory`, `selectListItem`, `selectAcceptItem`, capturing the exact
  `review-deferred` difference)
- Archive pruning reserved control group exemption (`pruneGroupEligible`)
-/
namespace KanderFormal.Machines.ResidualLedger

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def gt (x y : Expr) : Expr := .cmp .gt x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def wordArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxWord") }
def enumArg (n e : String) : ArgDecl := { name := n, ty := .scalar (.enum e) }

def rej (c : String) : Expr := .enumLit "rejection" c
def actLit (c : String) : Expr := .enumLit "activationAction" c
def actorLit (c : String) : Expr := .enumLit "actorOutcome" c
def cardIs (c : String) : Expr := eq (a "state") (.enumLit "cardState" c)
def srcIs (c : String) : Expr := eq (a "source") (.enumLit "sourceKind" c)
def catIs (c : String) : Expr := eq (a "cat") (.enumLit "category" c)
def kindIs (c : String) : Expr := eq (a "kind") (.enumLit "authorKind" c)
def tsIs (n c : String) : Expr := eq (a n) (.enumLit "triageState" c)
def fsIs (c : String) : Expr := eq (a "fState") (.enumLit "filterState" c)
def fsrcIs (c : String) : Expr := eq (a "fSource") (.enumLit "filterSource" c)

/-- `openResidualActivation`: write-once creation when absent, immutable read
when valid, fail-closed refusal when damaged. -/
def openActivationEvent : EventDecl where
  name := "openActivation"
  args := [boolArg "found", boolArg "schemaOK", boolArg "stampValid"]
  guard := .boolLit true
  assigns := [
    ("activationAction",
      .ite (notE (a "found"))
        (actLit "writeOnce")
        (.ite (andE (a "schemaOK") (a "stampValid"))
          (actLit "keepExisting")
          (actLit "rejectDamaged"))),
    ("rejection",
      .ite (andE (a "found") (notE (andE (a "schemaOK") (a "stampValid"))))
        (rej "activationDamaged")
        (rej "none"))
  ]

/-- `residualActor`: use the host attribution hook whenever configured; never
fall back to a client claim when the hook is absent or returns a blank name. -/
def resolveActorEvent : EventDecl where
  name := "resolveActor"
  args := [boolArg "hooked", boolArg "callerFound", boolArg "callerNonblank"]
  guard := .boolLit true
  assigns := [
    ("actorOutcome",
      .ite (notE (a "hooked"))
        (actorLit "useClient")
        (.ite (notE (a "callerFound"))
          (actorLit "rejectMissing")
          (.ite (a "callerNonblank")
            (actorLit "useHost")
            (actorLit "rejectBlank")))),
    ("rejection",
      .ite (andE (a "hooked") (notE (andE (a "callerFound") (a "callerNonblank"))))
        (rej "attributionRequired")
        (rej "none"))
  ]

/-- 64-bit unsigned counter room check (`n + 1 < 2^64`) for `Seq` and `Next`. -/
def checkCounterEvent : EventDecl where
  name := "checkCounter"
  args := [wordArg "high", wordArg "low"]
  guard := orE (lt (a "high") (p "maxWord")) (lt (a "low") (p "maxWord"))
  assigns := []

/-- Persisted `residualCard` header validation: schema must match, task ID must
match, and `next` must be strictly positive (`next != 0`). -/
def checkCardRecordEvent : EventDecl where
  name := "checkCardRecord"
  args := [boolArg "schemaOK", boolArg "taskMatches", wordArg "nextHigh", wordArg "nextLow"]
  guard :=
    andE (a "schemaOK")
      (andE (a "taskMatches")
        (orE (gt (a "nextHigh") (.natLit 0)) (gt (a "nextLow") (.natLit 0))))
  assigns := []

/-- Persisted `seq.json` / `index.json` schema validation when the file exists. -/
def checkLedgerSchemaEvent : EventDecl where
  name := "checkLedgerSchema"
  args := [boolArg "found", boolArg "schemaOK"]
  guard := orE (notE (a "found")) (a "schemaOK")
  assigns := []

/-- `RecordResiduals` card column gate: only `working` or `review`. -/
def admitRecordStateEvent : EventDecl where
  name := "admitRecordState"
  args := [enumArg "state" "cardState"]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (orE (cardIs "working") (cardIs "review")) (rej "none") (rej "cardState"))
  ]

/-- `RecordResiduals` payload shape and batch limit gate, preserving exact
production rejection priority: `none && hasItems` -> `!none && !hasItems` ->
`overLimit`. -/
def admitRecordShapeEvent : EventDecl where
  name := "admitRecordShape"
  args := [boolArg "noneFlag", boolArg "hasItems", boolArg "overLimit"]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (andE (a "noneFlag") (a "hasItems"))
        (rej "noneWithItems")
        (.ite (andE (notE (a "noneFlag")) (notE (a "hasItems")))
          (rej "itemsRequired")
          (.ite (a "overLimit")
            (rej "tooManyItems")
            (rej "none"))))
  ]

/-- `validateResidualInput`: only the six completion-record categories are
admitted; review snapshot categories and unknown categories are refused. -/
def admitRecordCategoryEvent : EventDecl where
  name := "admitRecordCategory"
  args := [enumArg "cat" "category"]
  guard :=
    orE (catIs "verificationGap")
      (orE (catIs "environment")
        (orE (catIs "knownDefect")
          (orE (catIs "tradeoff")
            (orE (catIs "scope") (catIs "followUp")))))
  assigns := []

/-- `validateResidualCategories`: any of the ten known categories (six record
plus four review snapshot categories) is admitted. -/
def admitAnyCategoryEvent : EventDecl where
  name := "admitAnyCategory"
  args := [enumArg "cat" "category"]
  guard := ne (a "cat") (.enumLit "category" "unknown")
  assigns := []

/-- `RecordResiduals` supersede decision per existing item: outside a wrap-up
grant (`grant = false`), existing `record` items are marked superseded while
`review` snapshots stay untouched; under a wrap-up grant (`grant = true`),
nothing is superseded (including when `none = true`). -/
def supersedeOnRecordEvent : EventDecl where
  name := "supersedeOnRecord"
  args := [boolArg "grant", enumArg "source" "sourceKind"]
  guard := .boolLit true
  assigns := [
    ("supersede", andE (notE (a "grant")) (srcIs "record"))
  ]

/-- `residualAuthor` and `AcceptResidualProposals` author/decision admission,
preserving exact priority: author kind -> author present -> leader decision
required -> non-leader decision unexpected. -/
def admitTriageAuthorEvent : EventDecl where
  name := "admitTriageAuthor"
  args := [
    boolArg "acceptMode",
    enumArg "kind" "authorKind",
    boolArg "authorPresent",
    boolArg "decisionValid",
    boolArg "decisionNonblank"
  ]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (orE (kindIs "unknown") (andE (a "acceptMode") (kindIs "agent")))
        (rej "authorKindInvalid")
        (.ite (notE (a "authorPresent"))
          (rej "authorRequired")
          (.ite (kindIs "leader")
            (.ite (a "decisionValid") (rej "none") (rej "decisionRequired"))
            (.ite (a "decisionNonblank") (rej "decisionUnexpected") (rej "none")))))
  ]

/-- `TriageResiduals` batch size gate (`1 <= len <= maxResidualTriage`). -/
def admitTriageBatchEvent : EventDecl where
  name := "admitTriageBatch"
  args := [boolArg "empty", boolArg "overLimit"]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (a "empty")
        (rej "triageEmpty")
        (.ite (a "overLimit") (rej "triageTooMany") (rej "none")))
  ]

/-- `liveItem`: item existence and non-superseded check with exact priority
(`itemUnknown` before `itemSuperseded`). -/
def admitLiveItemEvent : EventDecl where
  name := "admitLiveItem"
  args := [boolArg "syntaxOK", boolArg "cardFound", boolArg "itemFound", boolArg "superseded"]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (orE (notE (a "syntaxOK")) (orE (notE (a "cardFound")) (notE (a "itemFound"))))
        (rej "itemUnknown")
        (.ite (a "superseded") (rej "itemSuperseded") (rej "none")))
  ]

/-- `validateTriage`: online triage state, reference, and `no-action` reason
rules with exact production priority. -/
def admitTriageRecordEvent : EventDecl where
  name := "admitTriageRecord"
  args := [
    enumArg "state" "triageState",
    boolArg "refEmpty",
    boolArg "refCardExists",
    boolArg "refSelf",
    boolArg "refDupLive",
    boolArg "refLabelValid",
    boolArg "reasonNonblank"
  ]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (tsIs "state" "unknown")
        (rej "stateInvalid")
        (.ite (orE (tsIs "state" "covered") (tsIs "state" "carded"))
          (.ite (a "refCardExists") (rej "none") (rej "refInvalid"))
          (.ite (tsIs "state" "duplicate")
            (.ite (andE (notE (a "refSelf")) (a "refDupLive")) (rej "none") (rej "refInvalid"))
            (.ite (tsIs "state" "batched")
              (.ite (a "refLabelValid") (rej "none") (rej "refInvalid"))
              (.ite (tsIs "state" "open")
                (.ite (a "refEmpty") (rej "none") (rej "refInvalid"))
                (.ite (notE (a "refEmpty"))
                  (rej "refInvalid")
                  (.ite (a "reasonNonblank") (rej "none") (rej "reasonRequired"))))))))
  ]

/-- `validateResidualFilter`: listing filter validation in exact production
order (`state` -> `source` -> `task` -> `group` -> `categories`). -/
def admitListFilterEvent : EventDecl where
  name := "admitListFilter"
  args := [
    enumArg "fState" "filterState",
    enumArg "fSource" "filterSource",
    boolArg "taskValid",
    boolArg "groupValid",
    boolArg "categoriesValid"
  ]
  guard := .boolLit true
  assigns := [
    ("rejection",
      .ite (fsIs "unknown")
        (rej "filterStateInvalid")
        (.ite (fsrcIs "unknown")
          (rej "filterSourceInvalid")
          (.ite (notE (a "taskValid"))
            (rej "filterTaskInvalid")
            (.ite (notE (a "groupValid"))
              (rej "filterGroupInvalid")
              (.ite (notE (a "categoriesValid"))
                (rej "categoryInvalid")
                (rej "none"))))))
  ]

/-- `residualSelected`: project listing filter selection. Hides superseded
items and hides `review-deferred` unless `includeDeferred` is true or
`review-deferred` is explicitly requested in `categories`. -/
def selectListItemEvent : EventDecl where
  name := "selectListItem"
  args := [
    boolArg "superseded",
    boolArg "taskMatch",
    boolArg "groupMatch",
    boolArg "sourceMatch",
    boolArg "hasCategoryFilter",
    boolArg "categoryMatch",
    boolArg "isReviewDeferred",
    boolArg "includeDeferred",
    boolArg "deferredRequested",
    enumArg "fState" "filterState",
    enumArg "effState" "triageState"
  ]
  guard := .boolLit true
  assigns := [
    ("selected",
      andE (notE (a "superseded"))
        (andE (a "taskMatch")
          (andE (a "groupMatch")
            (andE (a "sourceMatch")
              (andE (orE (notE (a "hasCategoryFilter")) (a "categoryMatch"))
                (andE (orE (notE (a "isReviewDeferred")) (orE (a "includeDeferred") (a "deferredRequested")))
                  (.ite (fsIs "open")
                    (tsIs "effState" "open")
                    (.ite (fsIs "decided")
                      (andE (notE (tsIs "effState" "open")) (notE (tsIs "effState" "unknown")))
                      (fsIs "all")))))))))
  ]

/-- `AcceptResidualProposals` item selection: excludes superseded items, applies
only the optional `categories` filter and `proposalPending`, and intentionally
does NOT hide `review-deferred` when `hasCategoryFilter = false`. -/
def selectAcceptItemEvent : EventDecl where
  name := "selectAcceptItem"
  args := [
    boolArg "superseded",
    boolArg "hasCategoryFilter",
    boolArg "categoryMatch",
    boolArg "proposalPending"
  ]
  guard := .boolLit true
  assigns := [
    ("selected",
      andE (notE (a "superseded"))
        (andE (orE (notE (a "hasCategoryFilter")) (a "categoryMatch"))
          (a "proposalPending")))
  ]

/-- `prune.go` control-group directory exemption: reserved `00000000-` groups
(including `00000000-residual-group`) are never eligible for archive cleanup. -/
def pruneGroupEligibleEvent : EventDecl where
  name := "pruneGroupEligible"
  args := [boolArg "validTaskGroup", boolArg "reservedPrefix"]
  guard := andE (a "validTaskGroup") (notE (a "reservedPrefix"))
  assigns := []

def residualLedgerMachine : Machine where
  name := "residualledger"
  enums := [
    { name := "cardState", ctors := ["other", "working", "review", "done", "archived", "trash"] },
    { name := "sourceKind", ctors := ["record", "review"] },
    { name := "category", ctors := [
        "verificationGap", "environment", "knownDefect", "tradeoff", "scope", "followUp",
        "reviewDeferred", "reviewUnverifiable", "acceptedRisk", "outOfScopeFinding", "unknown"
      ] },
    { name := "authorKind", ctors := ["unknown", "agent", "human", "leader"] },
    { name := "triageState", ctors := ["open", "covered", "batched", "noAction", "carded", "duplicate", "unknown"] },
    { name := "filterState", ctors := ["open", "decided", "all", "unknown"] },
    { name := "filterSource", ctors := ["any", "record", "review", "unknown"] },
    { name := "activationAction", ctors := ["none", "writeOnce", "keepExisting", "rejectDamaged"] },
    { name := "actorOutcome", ctors := ["none", "useClient", "useHost", "rejectMissing", "rejectBlank"] },
    { name := "rejection", ctors := [
        "none",
        "cardState",
        "noneWithItems",
        "itemsRequired",
        "tooManyItems",
        "categoryInvalid",
        "authorKindInvalid",
        "authorRequired",
        "decisionRequired",
        "decisionUnexpected",
        "triageEmpty",
        "triageTooMany",
        "itemUnknown",
        "itemSuperseded",
        "stateInvalid",
        "refInvalid",
        "reasonRequired",
        "filterStateInvalid",
        "filterSourceInvalid",
        "filterTaskInvalid",
        "filterGroupInvalid",
        "activationDamaged",
        "attributionRequired"
      ] }
  ]
  params := ["maxWord"]
  fields := [
    { name := "rejection", ty := .scalar (.enum "rejection"), init := enumV 0 },
    { name := "activationAction", ty := .scalar (.enum "activationAction"), init := enumV 0 },
    { name := "actorOutcome", ty := .scalar (.enum "actorOutcome"), init := enumV 0 },
    { name := "supersede", ty := .scalar .bool, init := boolV false },
    { name := "selected", ty := .scalar .bool, init := boolV false }
  ]
  events := [
    openActivationEvent,
    resolveActorEvent,
    checkCounterEvent,
    checkCardRecordEvent,
    checkLedgerSchemaEvent,
    admitRecordStateEvent,
    admitRecordShapeEvent,
    admitRecordCategoryEvent,
    admitAnyCategoryEvent,
    supersedeOnRecordEvent,
    admitTriageAuthorEvent,
    admitTriageBatchEvent,
    admitLiveItemEvent,
    admitTriageRecordEvent,
    admitListFilterEvent,
    selectListItemEvent,
    selectAcceptItemEvent,
    pruneGroupEligibleEvent
  ]
  queries := [
    { name := "isAccepted", ty := .base .bool, body := eq (f "rejection") (rej "none") },
    { name := "shouldSupersede", ty := .base .bool, body := f "supersede" },
    { name := "isSelected", ty := .base .bool, body := f "selected" }
  ]

end KanderFormal.Machines.ResidualLedger

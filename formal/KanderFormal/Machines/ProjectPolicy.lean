import KanderFormal.Semantics

/-
The project policy storage, crash recovery, client cache monotonicity, and
enforcement decision kernel (`internal/server/policy.go`,
`internal/server/policy_enforce.go`, `internal/config/policy_cache.go`).

Models:
  - CAS revision increments with explicit `uint64` ceiling guard (`room`) and
    permanent epoch creation on first commit (`hasEpoch ↔ rev > 0`).
  - Write-ahead audit log (`control/policy-audit.jsonl`) before atomic
    `control/policy.json` replacement (`idle → auditAppended → policyReplaced → idle`).
  - In-process void on failure (`writeVoid`), broken latch (`writeVoidFailed`,
    blocking writes until restart recovery), and startup `openPolicy` /
    `voidUnappliedPolicy` recovery (`recoverOpen`).
  - Pending receipt recovery from unvoided applied audit rows (`checkApplied`).
  - Server policy enforcement: `requireCurrent`, `checkSnapshotClaim`,
    `selectSnapshotSource`, and `checkBatchRole` (including mixed-size `large`
    promotion and member `DecisionRecord` verification for policy-required roles
    marked `N/A`).
  - Client policy cache version monotonicity (`cacheBehind` and `cacheStore`),
    preserving their distinct semantics on `missing`/`invalid` with `rev = 0`.
-/
namespace KanderFormal.Machines.ProjectPolicy

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def le (x y : Expr) : Expr := .cmp .le x y
def gt (x y : Expr) : Expr := .cmp .gt x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def phaseLit (c : String) : Expr := .enumLit "writePhase" c
def phaseIs (c : String) : Expr := eq (f "writePhase") (phaseLit c)

def attemptLit (c : String) : Expr := .enumLit "attemptStatus" c
def attemptIs (c : String) : Expr := eq (f "attempt") (attemptLit c)

def cacheLit (c : String) : Expr := .enumLit "cacheStatus" c

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def revArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxRev") }

/-- `appliedTo(current)`: `current.Revision > 0 ∧ r.Epoch == current.Epoch ∧ r.Revision ≤ current.Revision`. -/
def attemptAppliedExpr : Expr :=
  andE (gt (f "rev") (.natLit 0))
    (andE (f "attemptSameEpoch") (le (f "attemptRev") (f "rev")))

/-- Pre-receipt admission gate in `putPolicy`: checks `clientID`, `ValidatePolicyValues`,
the `policyBroken` latch (before `idempotent`), and `submitter` for new requests. -/
def admitPutEvent : EventDecl where
  name := "admitPut"
  args := [
    boolArg "clientValid",
    boolArg "valuesValid",
    boolArg "receiptExists",
    boolArg "submitterValid"
  ]
  guard :=
    andE (notE (f "broken"))
      (andE (a "clientValid")
        (andE (a "valuesValid")
          (orE (a "receiptExists") (a "submitterValid"))))
  assigns := []

/-- `writePolicy` begins a write attempt: checks idle phase, `!broken`, input
validity, CAS (`expected == rev`), explicit `uint64` room (`room`), and bounded
kernel room (`rev < maxRev`). Stages the write-ahead audit attempt at `rev + 1`. -/
def writeBeginEvent : EventDecl where
  name := "writeBegin"
  args := [
    revArg "expected",
    boolArg "room",
    boolArg "clientValid",
    boolArg "valuesValid",
    boolArg "submitterValid"
  ]
  guard :=
    andE (phaseIs "idle")
      (andE (notE (f "broken"))
        (andE (a "clientValid")
          (andE (a "valuesValid")
            (andE (a "submitterValid")
              (andE (eq (a "expected") (f "rev"))
                (andE (a "room") (lt (f "rev") (p "maxRev"))))))))
  assigns := [
    ("writePhase", phaseLit "auditAppended"),
    ("attempt", attemptLit "unapplied"),
    ("attemptRev", .add (f "rev") (.natLit 1)),
    ("attemptSameEpoch", tt)
  ]

/-- `writePolicy` atomically replaces `control/policy.json` after the audit row
was synced: advances `rev` by 1, permanently sets `hasEpoch = true`, marks the
attempt applied, and enters `policyReplaced` (receipt still pending). -/
def writeCommitEvent : EventDecl where
  name := "writeCommit"
  args := []
  guard :=
    andE (phaseIs "auditAppended")
      (andE (notE (f "broken"))
        (andE (attemptIs "unapplied")
          (eq (f "attemptRev") (.add (f "rev") (.natLit 1)))))
  assigns := [
    ("rev", f "attemptRev"),
    ("hasEpoch", tt),
    ("writePhase", phaseLit "policyReplaced"),
    ("attempt", attemptLit "applied")
  ]

/-- `putPolicy` finishes the receipt after `policyReplaced` and returns to `idle`. -/
def writeFinishEvent : EventDecl where
  name := "writeFinish"
  args := []
  guard := andE (phaseIs "policyReplaced") (notE (f "broken"))
  assigns := [
    ("writePhase", phaseLit "idle")
  ]

/-- `voidPolicyAttempt` succeeds in-process after an audit sync failure or
`policy.json` write failure: cancels the unapplied attempt and returns to `idle`. -/
def writeVoidEvent : EventDecl where
  name := "writeVoid"
  args := []
  guard :=
    andE (phaseIs "auditAppended")
      (andE (notE (f "broken")) (attemptIs "unapplied"))
  assigns := [
    ("writePhase", phaseLit "idle"),
    ("attempt", attemptLit "voided")
  ]

/-- `voidPolicyAttempt` fails to append its void line: latches `broken = true`
until restart recovery while leaving the unapplied attempt on disk. -/
def writeVoidFailedEvent : EventDecl where
  name := "writeVoidFailed"
  args := []
  guard :=
    andE (phaseIs "auditAppended")
      (andE (notE (f "broken")) (attemptIs "unapplied"))
  assigns := [
    ("writePhase", phaseLit "idle"),
    ("broken", tt)
  ]

/-- Startup `openPolicy` + `voidUnappliedPolicy`: validates the persisted
`policy.json` structure (refusing a found file missing revision, epoch, or
values), clears `broken` and any interrupted in-memory write phase, and voids
every unapplied audit attempt whose `appliedTo(current)` is false while
retaining applied and already-voided attempts unchanged. -/
def recoverOpenEvent : EventDecl where
  name := "recoverOpen"
  args := [
    boolArg "diskFound",
    boolArg "diskRevPositive",
    boolArg "diskHasEpoch",
    boolArg "diskHasValues"
  ]
  guard :=
    orE
      (andE (notE (a "diskFound"))
        (andE (eq (f "rev") (.natLit 0)) (notE (f "hasEpoch"))))
      (andE (a "diskFound")
        (andE (a "diskRevPositive")
          (andE (a "diskHasEpoch")
            (andE (a "diskHasValues")
              (andE (gt (f "rev") (.natLit 0)) (f "hasEpoch"))))))
  assigns := [
    ("broken", ff),
    ("writePhase", phaseLit "idle"),
    ("attempt",
      .ite (attemptIs "unapplied")
        (.ite attemptAppliedExpr (attemptLit "applied") (attemptLit "voided"))
        (f "attempt"))
  ]

/-- `policyApplied(key)`: inspects a projected audit attempt during pending
receipt recovery. Accepts only an unvoided, applied attempt matching `key` and
`appliedTo(current)` while `!broken` and `idle`. -/
def checkAppliedEvent : EventDecl where
  name := "checkApplied"
  args := [boolArg "keyMatch"]
  guard :=
    andE (phaseIs "idle")
      (andE (notE (f "broken"))
        (andE (a "keyMatch")
          (andE (attemptIs "applied") attemptAppliedExpr)))
  assigns := []

/-- `requireCurrentPolicy(revision)`: accepts any revision while unset (`rev = 0`),
and requires exact match `reqRev == rev` while set (`rev > 0`). -/
def requireCurrentEvent : EventDecl where
  name := "requireCurrent"
  args := [revArg "reqRev"]
  guard := orE (eq (f "rev") (.natLit 0)) (eq (a "reqRev") (f "rev"))
  assigns := []

/-- `checkSnapshotClaim(creates, revision, branchMode)`: always validates
`branchMode` (empty allowed only when `!creates`); when `creates = true`,
requires a non-empty valid `branchMode` and current policy revision. -/
def checkSnapshotClaimEvent : EventDecl where
  name := "checkSnapshotClaim"
  args := [
    boolArg "creates",
    revArg "reqRev",
    boolArg "branchModeValid",
    boolArg "branchModeEmpty"
  ]
  guard :=
    orE
      (andE (notE (a "creates"))
        (orE (a "branchModeEmpty") (a "branchModeValid")))
      (andE (a "creates")
        (andE (notE (a "branchModeEmpty"))
          (andE (a "branchModeValid")
            (orE (eq (f "rev") (.natLit 0)) (eq (a "reqRev") (f "rev"))))))
  assigns := [
    ("lastSnapshotFromPolicy", gt (f "rev") (.natLit 0))
  ]

/-- `newBranchSnapshot`: when the policy is set (`rev > 0`), uses the policy's
`branch_mode` and revision; when unset (`rev = 0`), requires a valid client
reported `branch_mode`. -/
def selectSnapshotSourceEvent : EventDecl where
  name := "selectSnapshotSource"
  args := [boolArg "branchModeValid"]
  guard := orE (gt (f "rev") (.natLit 0)) (a "branchModeValid")
  assigns := [
    ("lastSnapshotFromPolicy", gt (f "rev") (.natLit 0))
  ]

/-- `checkBatchRoles` for one role (`PMQA` or `Security`) in a new review batch.
Promotes the batch scale to `large` whenever `anyMemberLarge = true`, and
requires a batch-member `DecisionRecord` whenever a set policy marks the
effective scale's role `required` and the batch marks it `N/A`. Records the
decision in `BatchAttestation.RequirementDecisions` iff that obligation applied. -/
def checkBatchRoleEvent : EventDecl where
  name := "checkBatchRole"
  args := [
    boolArg "anyMemberLarge",
    boolArg "smallRequired",
    boolArg "largeRequired",
    boolArg "roleListed",
    boolArg "markedNA",
    boolArg "hasDecision",
    boolArg "decisionOnMember"
  ]
  guard :=
    let effectiveReq := .ite (a "anyMemberLarge") (a "largeRequired") (a "smallRequired")
    let needsDecision := andE (gt (f "rev") (.natLit 0))
      (andE (a "roleListed") (andE effectiveReq (a "markedNA")))
    orE (notE needsDecision) (andE (a "hasDecision") (a "decisionOnMember"))
  assigns := [
    ("lastRecordDecision",
      let effectiveReq := .ite (a "anyMemberLarge") (a "largeRequired") (a "smallRequired")
      andE (gt (f "rev") (.natLit 0))
        (andE (a "roleListed") (andE effectiveReq (a "markedNA"))))
  ]

/-- `PolicyCache.Behind(epoch, revision)`: a `missing` or `invalid` cache is
behind iff `nextRevPositive` (`revision > 0`); a `set` or `unset` cache is
behind iff `!sameEpoch ∨ nextRevGtBase`. -/
def cacheBehindEvent : EventDecl where
  name := "cacheBehind"
  args := [
    { name := "status", ty := .scalar (.enum "cacheStatus") },
    boolArg "sameEpoch",
    boolArg "nextRevGtBase",
    boolArg "nextRevPositive"
  ]
  guard :=
    let usable := orE (eq (a "status") (cacheLit "unset")) (eq (a "status") (cacheLit "set"))
    .ite usable
      (orE (notE (a "sameEpoch")) (a "nextRevGtBase"))
      (a "nextRevPositive")
  assigns := []

/-- `PolicyRefresh.Store(snapshot)`: a `missing` or `invalid` cache always
writes (including an unset `rev = 0` answer); a `set` or `unset` cache writes
iff `!sameEpoch ∨ nextRevGtBase`. -/
def cacheStoreEvent : EventDecl where
  name := "cacheStore"
  args := [
    { name := "status", ty := .scalar (.enum "cacheStatus") },
    boolArg "sameEpoch",
    boolArg "nextRevGtBase"
  ]
  guard :=
    let usable := orE (eq (a "status") (cacheLit "unset")) (eq (a "status") (cacheLit "set"))
    .ite usable
      (orE (notE (a "sameEpoch")) (a "nextRevGtBase"))
      tt
  assigns := []

def projectPolicyMachine : Machine where
  name := "projectpolicy"
  enums := [
    { name := "writePhase", ctors := ["idle", "auditAppended", "policyReplaced"] },
    { name := "attemptStatus", ctors := ["none", "unapplied", "applied", "voided"] },
    { name := "cacheStatus", ctors := ["missing", "invalid", "unset", "set"] }
  ]
  params := ["maxRev"]
  fields := [
    { name := "rev", ty := .scalar (.nat "maxRev"), init := natV 0 },
    { name := "hasEpoch", ty := .scalar .bool, init := boolV false },
    { name := "broken", ty := .scalar .bool, init := boolV false },
    { name := "writePhase", ty := .scalar (.enum "writePhase"), init := enumV 0 },
    { name := "attempt", ty := .scalar (.enum "attemptStatus"), init := enumV 0 },
    { name := "attemptRev", ty := .scalar (.nat "maxRev"), init := natV 0 },
    { name := "attemptSameEpoch", ty := .scalar .bool, init := boolV false },
    { name := "lastSnapshotFromPolicy", ty := .scalar .bool, init := boolV false },
    { name := "lastRecordDecision", ty := .scalar .bool, init := boolV false }
  ]
  events := [
    admitPutEvent,
    writeBeginEvent,
    writeCommitEvent,
    writeFinishEvent,
    writeVoidEvent,
    writeVoidFailedEvent,
    recoverOpenEvent,
    checkAppliedEvent,
    requireCurrentEvent,
    checkSnapshotClaimEvent,
    selectSnapshotSourceEvent,
    checkBatchRoleEvent,
    cacheBehindEvent,
    cacheStoreEvent
  ]
  queries := [
    { name := "isSet", ty := .base .bool, body := gt (f "rev") (.natLit 0) },
    { name := "isBroken", ty := .base .bool, body := f "broken" },
    { name := "attemptApplied", ty := .base .bool, body := andE (attemptIs "applied") attemptAppliedExpr },
    { name := "snapshotFromPolicy", ty := .base .bool, body := f "lastSnapshotFromPolicy" },
    { name := "recordDecision", ty := .base .bool, body := f "lastRecordDecision" }
  ]

end KanderFormal.Machines.ProjectPolicy

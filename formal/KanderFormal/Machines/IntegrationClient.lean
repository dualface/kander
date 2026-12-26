import KanderFormal.Semantics

/-!
Client integration journal and recovery state machine
(`internal/remote/integrate.go`, `integration_operation.go`,
`integration_automerge.go`).

Models the persisted operation lifecycle (`opPhase`), the active/ended attempt
phase (`attemptPhase`, 6 states) with an orthogonal `releasing` flag, the
single-invocation retry pass budget (`maxPasses`, production 3), the total
attempt ceiling (`maxAttempts`, production 32), the single-per-invocation
roster observation refresh flag (`refreshed`), the last target-move flag
(`lastMoved`), and the private auto-merge ref lifecycle (`mergeRefState`:
`absent`, `pinned`, `carried`).
-/
namespace KanderFormal.Machines.IntegrationClient

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def gt (x y : Expr) : Expr := .cmp .gt x y
def add1 (x : Expr) : Expr := .add x (.natLit 1)
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def opLit (c : String) : Expr := .enumLit "opPhase" c
def attLit (c : String) : Expr := .enumLit "attemptPhase" c
def refLit (c : String) : Expr := .enumLit "mergeRefState" c

def opIs (c : String) : Expr := eq (f "op") (opLit c)
def attIs (c : String) : Expr := eq (f "attempt") (attLit c)
def refIs (c : String) : Expr := eq (f "mergeRef") (refLit c)

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }

def attemptOpenForNew : Expr :=
  orE (attIs "none") (orE (attIs "retired") (attIs "failed"))

def attemptActiveLease : Expr :=
  orE (attIs "claimed") (attIs "pushing")

def attemptUnfinished : Expr :=
  orE (attIs "prepared") attemptActiveLease

def carriedOnClaimFail : Expr :=
  .ite (andE (f "autoMerge") (refIs "pinned")) (refLit "carried") (refLit "absent")

/-- Prepare a new attempt (`prepareIntegration` + journal append).
Forbids combining `contained` and `autoMerge` (matching `MemberDelivery.viaFields`)
and permits `adoptCarried` only when a carried auto-merge ref exists and the
new attempt uses auto-merge. -/
def prepareEvent : EventDecl where
  name := "prepare"
  args := [boolArg "contained", boolArg "autoMerge", boolArg "adoptCarried"]
  guard :=
    andE (opIs "pending")
      (andE attemptOpenForNew
        (andE (lt (f "attempts") (p "maxAttempts"))
          (andE (lt (f "passes") (p "maxPasses"))
            (andE (notE (andE (a "contained") (a "autoMerge")))
              (orE (notE (a "adoptCarried")) (andE (refIs "carried") (a "autoMerge")))))))
  assigns := [
    ("attempt", attLit "prepared"),
    ("releasing", ff),
    ("attempts", add1 (f "attempts")),
    ("contained", a "contained"),
    ("autoMerge", a "autoMerge"),
    ("mergeRef", .ite (a "autoMerge") (refLit "pinned") (refLit "absent")),
    ("lastMoved", ff)
  ]

/-- Preparation observed that the target ref moved (`errTargetMoved`).
Does not append a journal attempt, drops any carried merge ref, consumes one
invocation pass, and marks `lastMoved = true`. Checks `attempts < maxAttempts`
matching `canNewAttempt` and `len(state.Attempts) >= 32`. -/
def prepTargetMovedEvent : EventDecl where
  name := "prepTargetMoved"
  args := []
  guard :=
    andE (opIs "pending")
      (andE attemptOpenForNew
        (andE (lt (f "attempts") (p "maxAttempts"))
          (lt (f "passes") (p "maxPasses"))))
  assigns := [
    ("mergeRef", refLit "absent"),
    ("lastMoved", tt),
    ("passes", add1 (f "passes"))
  ]

/-- Result of `ClaimIntegration`. `ok = true` transitions a `prepared` attempt
to `claimed`. `ok = false` covers both initial claim known failure (`prepared`)
and replay claim known failure on an already-claimed attempt (`claimed` or
`pushing`), moving to `failed`, clearing `releasing`, and carrying any pinned
auto-merge ref for the next attempt. -/
def claimEvent : EventDecl where
  name := "claim"
  args := [boolArg "ok"]
  guard :=
    andE (opIs "pending")
      (orE (andE (a "ok") (attIs "prepared"))
        (andE (notE (a "ok")) attemptUnfinished))
  assigns := [
    ("attempt", .ite (a "ok") (attLit "claimed") (attLit "failed")),
    ("releasing", ff),
    ("mergeRef", .ite (a "ok") (f "mergeRef") carriedOnClaimFail)
  ]

/-- Single-per-invocation roster observation refresh after
`CodeRosterObservationExpired`. Mirrors `RosterAssembly.Refresh{Unclaimed: !attempt.Claimed}`:
`ok = true` requires `prepared` (unclaimed) and leaves `attempt = prepared` for
the immediate claim retry; `ok = false` accepts `prepared`, `claimed`, or
`pushing`, failing the attempt, clearing `releasing`, and carrying any pinned
auto-merge ref. -/
def claimRefreshEvent : EventDecl where
  name := "claimRefresh"
  args := [boolArg "ok"]
  guard :=
    andE (opIs "pending")
      (andE (notE (f "refreshed"))
        (orE (andE (a "ok") (attIs "prepared"))
          (andE (notE (a "ok")) attemptUnfinished)))
  assigns := [
    ("refreshed", tt),
    ("attempt", .ite (a "ok") (f "attempt") (attLit "failed")),
    ("releasing", .ite (a "ok") (f "releasing") ff),
    ("mergeRef", .ite (a "ok") (f "mergeRef") carriedOnClaimFail)
  ]

/-- Transition to `pushing` (either after the `"pushing"` action succeeds or
when synchronizing local `claimed` with server `current.Phase == "pushing"`).
Preserves the orthogonal `releasing` flag. -/
def enterPushingEvent : EventDecl where
  name := "enterPushing"
  args := []
  guard := andE (opIs "pending") (andE (attIs "claimed") (notE (f "contained")))
  assigns := [
    ("attempt", attLit "pushing")
  ]

/-- Persist a `"release"` action call in `rotateIntegration`, setting the
orthogonal `releasing` flag while preserving `attempt` (`claimed` or `pushing`). -/
def startReleaseEvent : EventDecl where
  name := "startRelease"
  args := []
  guard := andE (opIs "pending") (andE attemptActiveLease (notE (f "releasing")))
  assigns := [
    ("releasing", tt)
  ]

/-- A staged `"release"` action RPC received a known refusal (`call.Failed = true`).
Clears `releasing` while preserving the underlying `claimed`/`pushing` phase. -/
def releaseFailedEvent : EventDecl where
  name := "releaseFailed"
  args := []
  guard := andE (opIs "pending") (f "releasing")
  assigns := [
    ("releasing", ff)
  ]

/-- Retire an active attempt (`retireIntegration`), covering both post-release
rotation (`releasing = true`) and lost-claim retirement (`releasing = false`).
Consumes one pass, records `lastMoved`, clears `releasing`, and carries a
pinned auto-merge ref only when `carry = true`. -/
def retireEvent : EventDecl where
  name := "retire"
  args := [boolArg "carry", boolArg "moved"]
  guard := andE (opIs "pending") (andE attemptActiveLease (lt (f "passes") (p "maxPasses")))
  assigns := [
    ("attempt", attLit "retired"),
    ("releasing", ff),
    ("passes", add1 (f "passes")),
    ("lastMoved", a "moved"),
    ("mergeRef", .ite (andE (f "autoMerge") (andE (refIs "pinned") (a "carry")))
      (refLit "carried") (refLit "absent"))
  ]

/-- Confirm succeeded and persisted `state.Result` (phase 1 of `finishIntegration`).
Forbidden while `releasing = true`. -/
def confirmOkEvent : EventDecl where
  name := "confirmOk"
  args := []
  guard :=
    andE (opIs "pending")
      (andE (notE (f "releasing"))
        (orE (andE (attIs "claimed") (f "contained")) (attIs "pushing")))
  assigns := [
    ("op", opLit "finished")
  ]

/-- Entry or post-claim receipt recovery when the server already reports an
attempt in phase `"integrated"`. Requires at least one recorded attempt and
clears `releasing`. -/
def recoverIntegratedEvent : EventDecl where
  name := "recoverIntegrated"
  args := []
  guard := andE (opIs "pending") (gt (f "attempts") (.natLit 0))
  assigns := [
    ("op", opLit "finished"),
    ("releasing", ff)
  ]

/-- Complete post-result cleanup (`dropAutoMerges` + `RemoveCredential`).
Idempotent on `cleaned` so an interrupted cleanup can always be replayed. -/
def cleanupDoneEvent : EventDecl where
  name := "cleanupDone"
  args := []
  guard := orE (opIs "finished") (opIs "cleaned")
  assigns := [
    ("op", opLit "cleaned"),
    ("releasing", ff),
    ("mergeRef", refLit "absent")
  ]

/-- Start a new `Integrate` invocation with the same `OperationID`, resetting
only single-invocation transient state while preserving the persisted journal. -/
def newInvocationEvent : EventDecl where
  name := "newInvocation"
  args := []
  guard := tt
  assigns := [
    ("passes", .natLit 0),
    ("refreshed", ff),
    ("lastMoved", ff)
  ]

def integrationClientMachine : Machine where
  name := "integrationclient"
  enums := [
    { name := "opPhase", ctors := ["pending", "finished", "cleaned"] },
    { name := "attemptPhase", ctors := ["none", "prepared", "claimed", "pushing", "retired", "failed"] },
    { name := "mergeRefState", ctors := ["absent", "pinned", "carried"] }
  ]
  params := ["maxAttempts", "maxPasses"]
  fields := [
    { name := "op", ty := .scalar (.enum "opPhase"), init := enumV 0 },
    { name := "attempt", ty := .scalar (.enum "attemptPhase"), init := enumV 0 },
    { name := "releasing", ty := .scalar .bool, init := boolV false },
    { name := "attempts", ty := .scalar (.nat "maxAttempts"), init := natV 0 },
    { name := "passes", ty := .scalar (.nat "maxPasses"), init := natV 0 },
    { name := "contained", ty := .scalar .bool, init := boolV false },
    { name := "autoMerge", ty := .scalar .bool, init := boolV false },
    { name := "mergeRef", ty := .scalar (.enum "mergeRefState"), init := enumV 0 },
    { name := "refreshed", ty := .scalar .bool, init := boolV false },
    { name := "lastMoved", ty := .scalar .bool, init := boolV false }
  ]
  events := [
    prepareEvent,
    prepTargetMovedEvent,
    claimEvent,
    claimRefreshEvent,
    enterPushingEvent,
    startReleaseEvent,
    releaseFailedEvent,
    retireEvent,
    confirmOkEvent,
    recoverIntegratedEvent,
    cleanupDoneEvent,
    newInvocationEvent
  ]
  queries := [
    { name := "canNewAttempt", ty := .base .bool,
      body := andE (opIs "pending")
        (andE attemptOpenForNew
          (andE (lt (f "attempts") (p "maxAttempts"))
            (lt (f "passes") (p "maxPasses")))) },
    { name := "hasCarriedMerge", ty := .base .bool, body := refIs "carried" },
    { name := "isComplete", ty := .base .bool,
      body := orE (opIs "finished") (opIs "cleaned") },
    { name := "passesExhausted", ty := .base .bool,
      body := andE (opIs "pending") (notE (lt (f "passes") (p "maxPasses"))) },
    { name := "exhaustedByMove", ty := .base .bool,
      body := andE (opIs "pending")
        (andE (notE (lt (f "passes") (p "maxPasses"))) (f "lastMoved")) }
  ]

end KanderFormal.Machines.IntegrationClient

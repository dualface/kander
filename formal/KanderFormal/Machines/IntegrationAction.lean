import KanderFormal.Semantics

/-!
Single-action idempotent call slot and bounded confirmation re-observation
machine (`internal/remote/integration_operation.go:62-133`).

Models one `integrationActionCall` entry (`pushing`, `confirm`, or `release`)
persisted with an idempotency key before any RPC is sent, plus the bounded
`confirmObservations` (production 3) re-observation loop for `confirm`.
-/
namespace KanderFormal.Machines.IntegrationAction

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def add1 (x : Expr) : Expr := .add x (.natLit 1)
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def statusLit (c : String) : Expr := .enumLit "callStatus" c
def kindLit (c : String) : Expr := .enumLit "actionKind" c
def statusIs (c : String) : Expr := eq (f "status") (statusLit c)

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def kindArg (n : String) : ArgDecl := { name := n, ty := .scalar (.enum "actionKind") }

def stageable : Expr := orE (statusIs "idle") (statusIs "failed")

/-- Confirmation re-observation when the target moved between ancestry check
and re-observation while still containing the confirmed commit and matching
the current integration execution. -/
def observeConfirmMoveEvent : EventDecl where
  name := "observeConfirmMove"
  args := [boolArg "contains", boolArg "execMatch"]
  guard :=
    andE stageable
      (andE (lt (add1 (f "obsCount")) (p "maxObs"))
        (andE (a "contains") (a "execMatch")))
  assigns := [
    ("obsCount", add1 (f "obsCount"))
  ]

/-- Persist a fresh idempotency key (`callId + 1`) and command input before
sending the RPC. For `confirm`, requires `contains` and `targetStable`; for
`pushing`/`release`, requires only `execMatch`. -/
def stageCallEvent : EventDecl where
  name := "stageCall"
  args := [kindArg "kind", boolArg "execMatch", boolArg "contains", boolArg "targetStable"]
  guard :=
    andE stageable
      (andE (lt (f "callId") (p "maxCalls"))
        (andE (a "execMatch")
          (orE (ne (a "kind") (kindLit "confirm"))
            (andE (a "contains") (a "targetStable")))))
  assigns := [
    ("status", statusLit "pending"),
    ("kind", a "kind"),
    ("obsCount", .natLit 0),
    ("callId", add1 (f "callId"))
  ]

/-- The RPC succeeded and its result was persisted (`call.Result != nil`). -/
def sendSucceededEvent : EventDecl where
  name := "sendSucceeded"
  args := []
  guard := statusIs "pending"
  assigns := [
    ("status", statusLit "succeeded")
  ]

/-- The RPC returned a known server refusal (`call.Failed = true`), allowing
the next retry to obtain a fresh observation ticket and stage a new key. -/
def sendKnownFailureEvent : EventDecl where
  name := "sendKnownFailure"
  args := []
  guard := statusIs "pending"
  assigns := [
    ("status", statusLit "failed")
  ]

/-- The RPC failed with an uncertain transport error; preserves `pending` and
the persisted idempotency key for exact replay. -/
def sendUncertainEvent : EventDecl where
  name := "sendUncertain"
  args := []
  guard := statusIs "pending"
  assigns := []

/-- Replay a previously persisted succeeded result with zero RPCs. -/
def replaySucceededEvent : EventDecl where
  name := "replaySucceeded"
  args := []
  guard := statusIs "succeeded"
  assigns := []

def integrationActionMachine : Machine where
  name := "integrationaction"
  enums := [
    { name := "callStatus", ctors := ["idle", "pending", "succeeded", "failed"] },
    { name := "actionKind", ctors := ["pushing", "confirm", "release"] }
  ]
  params := ["maxObs", "maxCalls"]
  fields := [
    { name := "status", ty := .scalar (.enum "callStatus"), init := enumV 0 },
    { name := "kind", ty := .scalar (.enum "actionKind"), init := enumV 0 },
    { name := "obsCount", ty := .scalar (.nat "maxObs"), init := natV 0 },
    { name := "callId", ty := .scalar (.nat "maxCalls"), init := natV 0 }
  ]
  events := [
    observeConfirmMoveEvent,
    stageCallEvent,
    sendSucceededEvent,
    sendKnownFailureEvent,
    sendUncertainEvent,
    replaySucceededEvent
  ]
  queries := [
    { name := "needsRpc", ty := .base .bool, body := statusIs "pending" },
    { name := "canStage", ty := .base .bool, body := stageable },
    { name := "hasSavedResult", ty := .base .bool, body := statusIs "succeeded" },
    { name := "obsBudgetExhausted", ty := .base .bool,
      body := notE (lt (add1 (f "obsCount")) (p "maxObs")) }
  ]

end KanderFormal.Machines.IntegrationAction

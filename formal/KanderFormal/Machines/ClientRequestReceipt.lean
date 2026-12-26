import KanderFormal.Semantics

/-!
The client request-call receipt machine (`internal/remote/request_receipt.go`).

Models one logical request-call receipt (`request-calls/<sha256>.json`):
- While `phase = pending`, the frozen `keySlot` (`Key`/`Input`) is immutable;
  both `RecoverRequest` and `SendRequest` reuse it instead of substituting a
  fresh key.
- `RecoverRequest` (`beginRecover`) is active strictly in `pending`.
- Pre-send `inspectRequestCall`:
  - `inspectHit(true)` settles a server-committed request to `complete`;
  - `inspectMiss` keeps `pending` and the original frozen `keySlot`, flowing
    back into the resend `CreateRequest` (`sending`) path.
- `sendLostAfterCommit` models a server commit whose HTTP response was lost;
  subsequent `beginRecover` or `beginSend` recovers it to `complete` via
  `inspectHit(true)`.
- A known API failure (`sendKnownFail`) settles `failed`; a transient error or
  mid-call crash (`sendTransient`) keeps `pending` and the frozen `keySlot`.
- Settled states (`complete`/`failed`) permit a fresh `beginSend(newKey)`.
-/
namespace KanderFormal.Machines.ClientRequestReceipt

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def zero : Expr := .natLit 0

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }
def keyArg (n : String) : ArgDecl := { name := n, ty := .scalar (.nat "maxKey") }

def phLit (c : String) : Expr := .enumLit "receiptPhase" c
def csLit (c : String) : Expr := .enumLit "callStep" c
def phIs (c : String) : Expr := eq (f "phase") (phLit c)
def csIs (c : String) : Expr := eq (f "call") (csLit c)

/-- `SendRequest` entering `requestCall` (`request_receipt.go:41-116`):
when `phase = pending`, preserves both the original `keySlot` AND `inputSlot`
and enters `inspecting`; when settled or `absent`, freezes `newKey` and
`newInput` as `pending` and enters `sending`. -/
def beginSendEvent : EventDecl where
  name := "beginSend"
  args := [keyArg "newKey", keyArg "newInput"]
  guard := andE (csIs "idle") (andE (ne (a "newKey") zero) (ne (a "newInput") zero))
  assigns := [
    ("phase", phLit "pending"),
    ("call", .ite (phIs "pending") (csLit "inspecting") (csLit "sending")),
    ("keySlot", .ite (phIs "pending") (f "keySlot") (a "newKey")),
    ("inputSlot", .ite (phIs "pending") (f "inputSlot") (a "newInput")),
    ("serverCommitted", .ite (phIs "pending") (f "serverCommitted") ff)
  ]

/-- `RecoverRequest` entering `requestCall` (`request_receipt.go:34-36, 88-105`):
only activates when `phase = pending` and no call is in flight. -/
def beginRecoverEvent : EventDecl where
  name := "beginRecover"
  args := []
  guard := andE (csIs "idle") (phIs "pending")
  assigns := [("call", csLit "inspecting")]

/-- Pre-send `inspectRequestCall` finds the server request for `keySlot`
(`request_receipt.go:105-112, 155-160`). Settles `complete` when facts match;
returns to `idle` keeping `pending` on mismatch. -/
def inspectHitEvent : EventDecl where
  name := "inspectHit"
  args := [boolArg "factsMatch"]
  guard := andE (csIs "inspecting") (andE (phIs "pending") (f "serverCommitted"))
  assigns := [
    ("phase", .ite (a "factsMatch") (phLit "complete") (phLit "pending")),
    ("call", csLit "idle")
  ]

/-- Pre-send `inspectRequestCall` observes `!present` (`request_receipt.go:109-117`):
keeps `pending` and the original frozen `keySlot`, proceeding to resend
`CreateRequest`. -/
def inspectMissEvent : EventDecl where
  name := "inspectMiss"
  args := []
  guard := andE (csIs "inspecting") (andE (phIs "pending") (notE (f "serverCommitted")))
  assigns := [("call", csLit "sending")]

/-- `CreateRequest` succeeds and commits on the server
(`request_receipt.go:117-121, 140-141`). -/
def sendOkEvent : EventDecl where
  name := "sendOk"
  args := [boolArg "factsMatch"]
  guard := andE (csIs "sending") (phIs "pending")
  assigns := [
    ("serverCommitted", tt),
    ("phase", .ite (a "factsMatch") (phLit "complete") (phLit "pending")),
    ("call", csLit "idle")
  ]

/-- `CreateRequest` commits on the server but the response is lost (or the
client crashes before storing `complete`), leaving `phase = pending` with
`serverCommitted = true` and `keySlot` frozen (`request_receipt.go:122-126`). -/
def sendLostAfterCommitEvent : EventDecl where
  name := "sendLostAfterCommit"
  args := []
  guard := andE (csIs "sending") (phIs "pending")
  assigns := [
    ("serverCommitted", tt),
    ("call", csLit "idle")
  ]

/-- `CreateRequest` returns one of the 13 `requestFailureKnown` error codes
while uncommitted (`request_receipt.go:128-134`), settling `failed`. -/
def sendKnownFailEvent : EventDecl where
  name := "sendKnownFail"
  args := []
  guard := andE (csIs "sending") (andE (phIs "pending") (notE (f "serverCommitted")))
  assigns := [
    ("phase", phLit "failed"),
    ("call", csLit "idle")
  ]

/-- A transient error (transport/5xx/read error) or client crash during
`inspecting` or `sending` returns to `idle` while keeping `pending` and the
frozen `keySlot` (`request_receipt.go:106-108, 135-137`). -/
def sendTransientEvent : EventDecl where
  name := "sendTransient"
  args := []
  guard := andE (phIs "pending") (orE (csIs "inspecting") (csIs "sending"))
  assigns := [("call", csLit "idle")]

def isPendingQuery : QueryDecl where
  name := "isPending"
  ty := .base .bool
  body := phIs "pending"

def canRecoverQuery : QueryDecl where
  name := "canRecover"
  ty := .base .bool
  body := andE (csIs "idle") (phIs "pending")

def canStartFreshQuery : QueryDecl where
  name := "canStartFresh"
  ty := .base .bool
  body := andE (csIs "idle") (notE (phIs "pending"))

def clientRequestReceiptMachine : Machine where
  name := "clientrequestreceipt"
  enums := [
    { name := "receiptPhase", ctors := ["absent", "pending", "complete", "failed"] },
    { name := "callStep", ctors := ["idle", "inspecting", "sending"] }
  ]
  params := ["maxKey"]
  fields := [
    { name := "phase", ty := .scalar (.enum "receiptPhase"), init := enumV 0 },
    { name := "call", ty := .scalar (.enum "callStep"), init := enumV 0 },
    { name := "keySlot", ty := .scalar (.nat "maxKey"), init := natV 0 },
    { name := "inputSlot", ty := .scalar (.nat "maxKey"), init := natV 0 },
    { name := "serverCommitted", ty := .scalar .bool, init := boolV false }
  ]
  events := [
    beginSendEvent,
    beginRecoverEvent,
    inspectHitEvent,
    inspectMissEvent,
    sendOkEvent,
    sendLostAfterCommitEvent,
    sendKnownFailEvent,
    sendTransientEvent
  ]
  queries := [isPendingQuery, canRecoverQuery, canStartFreshQuery]

end KanderFormal.Machines.ClientRequestReceipt

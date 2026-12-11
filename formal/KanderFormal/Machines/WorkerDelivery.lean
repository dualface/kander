import KanderFormal.Semantics

/-!
The worker delivery machine: one collaboration request targeting a claimed
execution in `internal/worker/{deliver,ack}.go`.

Captures the exact durability ordering between server reservation, local
persisted `Credential.Delivered` write (`markDelivered`), physical pane typing
(`target.Prompt`), legacy worker reservation isolation, and crash/restart cuts:
- `markDelivered` persists `delivered = true` BEFORE `typePrompt` runs.
- `workerRestart` discards the in-memory `stage` while preserving disk-backed
  `delivered`, server-side `srv`, and the physical `typedCount`.
- A crash before `markDelivered` leaves `srv = reserved ∧ delivered = false`,
  which `resume` safely continues; a crash after `markDelivered` leaves
  `delivered = true`, permanently suppressing any second prompt.
- A legacy reservation (`legacyReserved`) is never resumed or typed.
-/
namespace KanderFormal.Machines.WorkerDelivery

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def p (n : String) : Expr := .param n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def eq (x y : Expr) : Expr := .cmp .eq x y
def ne (x y : Expr) : Expr := .cmp .ne x y
def lt (x y : Expr) : Expr := .cmp .lt x y
def add1 (x : Expr) : Expr := .add x (.natLit 1)
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x

def boolArg (n : String) : ArgDecl := { name := n, ty := .scalar .bool }

def srvLit (c : String) : Expr := .enumLit "srvState" c
def stgLit (c : String) : Expr := .enumLit "delivStage" c
def srvIs (c : String) : Expr := eq (f "srv") (srvLit c)
def stgIs (c : String) : Expr := eq (f "stage") (stgLit c)

/-- An older worker binary reserved the request with a different note before
this worker started (`deliver.go:24-25`). -/
def seedLegacyEvent : EventDecl where
  name := "seedLegacy"
  args := []
  guard := andE (srvIs "open") (andE (notE (f "delivered")) (andE (stgIs "idle") (eq (f "typedCount") (.natLit 0))))
  assigns := [("srv", srvLit "legacyReserved")]

/-- Reserves an open request on the server with `reservationNote`
(`deliver.go:246-261`). -/
def reserveEvent : EventDecl where
  name := "reserve"
  args := []
  guard := andE (srvIs "open") (andE (notE (f "delivered")) (stgIs "idle"))
  assigns := [("srv", srvLit "reserved"), ("stage", stgLit "reserved")]

/-- Resumes a request reserved earlier by this worker protocol whose ID was
never saved to `Credential.Delivered` (`reservedUntyped`, `deliver.go:195-198, 247-269`). -/
def resumeEvent : EventDecl where
  name := "resume"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "idle"))
  assigns := [("stage", stgLit "reserved")]

/-- `recheckProposal` finds a resumed dispatch proposal unusable (expired or
stale) after confirmation and submits a rejection without typing (`deliver.go:221-233, 262-266`). -/
def recheckRejectEvent : EventDecl where
  name := "recheckReject"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "reserved"))
  assigns := [("srv", srvLit "rejected"), ("stage", stgLit "idle")]

/-- `CreateRequestFile` or `markDelivered` write fails before typing, rolling
back the in-memory delivered list (`deliver.go:203-210, 271-281`). -/
def abortBeforeMarkEvent : EventDecl where
  name := "abortBeforeMark"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "reserved"))
  assigns := [("stage", stgLit "idle")]

/-- Persists the request ID in `Credential.Delivered` BEFORE invoking
`target.Prompt` (`deliver.go:276-281`). -/
def markDeliveredEvent : EventDecl where
  name := "markDelivered"
  args := []
  guard := andE (srvIs "reserved") (andE (notE (f "delivered")) (stgIs "reserved"))
  assigns := [("delivered", tt), ("stage", stgLit "marked")]

/-- Invokes `target.Prompt` once `delivered` is durably persisted
(`deliver.go:282-288`). A failed prompt enters `promptFailed` without retrying
or submitting `typedNote`. -/
def typePromptEvent : EventDecl where
  name := "typePrompt"
  args := [boolArg "ok"]
  guard := andE (stgIs "marked") (andE (f "delivered") (lt (f "typedCount") (p "maxTyped")))
  assigns := [
    ("typedCount", add1 (f "typedCount")),
    ("stage", .ite (a "ok") (stgLit "prompted") (stgLit "promptFailed"))
  ]

/-- Commits `typedNote` on the server after `target.Prompt` succeeded
(`deliver.go:292-300`). -/
def recordTypedEvent : EventDecl where
  name := "recordTyped"
  args := []
  guard := andE (stgIs "prompted") (srvIs "reserved")
  assigns := [("srv", srvLit "typed")]

/-- Commits the acknowledgement result (`ackedNote`/`unconfirmedNote`) via
`flushAcknowledgements` (`ack.go:111-149`), either after `typedNote` or via
fallback directly from `reserved`. -/
def recordAckEvent : EventDecl where
  name := "recordAck"
  args := []
  guard := andE (stgIs "prompted") (orE (srvIs "reserved") (srvIs "typed"))
  assigns := [("srv", srvLit "acked"), ("stage", stgLit "idle")]

/-- `readyRequests`/`rejectUnusable` rejects an unusable dispatch proposal
before any reservation or typing (`deliver.go:124-126, 158-175`). -/
def rejectProposalEvent : EventDecl where
  name := "rejectProposal"
  args := []
  guard := andE (orE (srvIs "open") (srvIs "reserved")) (andE (notE (f "delivered")) (stgIs "idle"))
  assigns := [("srv", srvLit "rejected")]

/-- The holder answers the request directly (`done`/`rejected`) or a handoff
supersedes it on the server. -/
def holderFinishEvent : EventDecl where
  name := "holderFinish"
  args := []
  guard := andE (ne (f "srv") (srvLit "rejected")) (ne (f "srv") (srvLit "finished"))
  assigns := [("srv", srvLit "finished"), ("stage", stgLit "idle")]

/-- Worker crash or restart: drops the in-memory `stage` while preserving
disk-backed `delivered`, server state `srv`, and physical `typedCount`. -/
def workerRestartEvent : EventDecl where
  name := "workerRestart"
  args := []
  guard := tt
  assigns := [("stage", stgLit "idle")]

def deliverableQuery : QueryDecl where
  name := "deliverable"
  ty := .base .bool
  body := andE (notE (f "delivered")) (andE (stgIs "idle") (orE (srvIs "open") (srvIs "reserved")))

def reservedUntypedQuery : QueryDecl where
  name := "reservedUntyped"
  ty := .base .bool
  body := andE (notE (f "delivered")) (srvIs "reserved")

def canTypeQuery : QueryDecl where
  name := "canType"
  ty := .base .bool
  body := andE (stgIs "marked") (f "delivered")

def terminalQuery : QueryDecl where
  name := "terminal"
  ty := .base .bool
  body := orE (srvIs "rejected") (orE (srvIs "finished") (srvIs "acked"))

def workerDeliveryMachine : Machine where
  name := "workerdelivery"
  enums := [
    { name := "srvState", ctors := ["open", "reserved", "legacyReserved", "typed", "acked", "rejected", "finished"] },
    { name := "delivStage", ctors := ["idle", "reserved", "marked", "prompted", "promptFailed"] }
  ]
  params := ["maxTyped"]
  fields := [
    { name := "srv", ty := .scalar (.enum "srvState"), init := enumV 0 },
    { name := "delivered", ty := .scalar .bool, init := boolV false },
    { name := "stage", ty := .scalar (.enum "delivStage"), init := enumV 0 },
    { name := "typedCount", ty := .scalar (.nat "maxTyped"), init := natV 0 }
  ]
  events := [
    seedLegacyEvent,
    reserveEvent,
    resumeEvent,
    recheckRejectEvent,
    abortBeforeMarkEvent,
    markDeliveredEvent,
    typePromptEvent,
    recordTypedEvent,
    recordAckEvent,
    rejectProposalEvent,
    holderFinishEvent,
    workerRestartEvent
  ]
  queries := [deliverableQuery, reservedUntypedQuery, canTypeQuery, terminalQuery]

end KanderFormal.Machines.WorkerDelivery

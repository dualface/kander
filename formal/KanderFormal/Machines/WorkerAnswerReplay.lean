import KanderFormal.Semantics

/-!
The worker managed-answer replay machine (`internal/worker/answer_replay.go`).

Models one request's managed-answer slot in `replayTable`, including:
- At most one open attempt at a time (`attempt ≠ none` blocks duplicate `submit`);
- `closedRejections` permanence (once a rejection attempt leaves the table via
  `sendOk` or `settleDrop`, another `rejection` is refused until worker restart);
- Single-round fallback on `CodeRevisionConflict` strictly for non-rebuilt
  `result` attempts (`fbUsed` bounds fallback to at most once, and
  `fallbackResolve` drops without mutating `srv` when the holder already
  answered `holderFinal` or the request is no longer at `activeNote`);
- Startup `rebuild` runs at most once per process (`tableRebuilt`), sets
  `rebuilt = true` (disabling fallback), and never mutates server state `srv`.
-/
namespace KanderFormal.Machines.WorkerAnswerReplay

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

def enumArg (n e : String) : ArgDecl := { name := n, ty := .scalar (.enum e) }

def attLit (c : String) : Expr := .enumLit "attemptSlot" c
def akLit (c : String) : Expr := .enumLit "ansKind" c
def srvLit (c : String) : Expr := .enumLit "srvView" c
def attIs (c : String) : Expr := eq (f "attempt") (attLit c)
def akIs (c : String) : Expr := eq (f "openKind") (akLit c)
def srvIs (c : String) : Expr := eq (f "srv") (srvLit c)

/-- Submits a new managed answer attempt (`submitAnswer`,
`answer_replay.go:183-191` plus `deliver.go:162` `rejecting` gate). -/
def submitEvent : EventDecl where
  name := "submit"
  args := [enumArg "kind" "ansKind"]
  guard := andE (attIs "none")
    (orE (ne (a "kind") (akLit "rejection")) (notE (f "closedRej")))
  assigns := [
    ("attempt", attLit "open"),
    ("openKind", a "kind"),
    ("rebuilt", ff),
    ("fbUsed", ff)
  ]

/-- A 2xx response from `AnswerRequest` (`answer_replay.go:209-212`).
A `rebuilt` attempt only replays a prior receipt (`ExpectedRevision < current`)
and never mutates `srv`; a fresh attempt only commits while `srv = activeNote`. -/
def sendOkEvent : EventDecl where
  name := "sendOk"
  args := []
  guard := andE (attIs "open") (orE (f "rebuilt") (srvIs "activeNote"))
  assigns := [
    ("attempt", attLit "none"),
    ("rebuilt", ff),
    ("fbUsed", ff),
    ("closedRej", orE (f "closedRej") (akIs "rejection")),
    ("srv", .ite (f "rebuilt") (f "srv")
      (.ite (akIs "result") (srvLit "acked")
        (.ite (akIs "rejection") (srvLit "rejected")
          (f "srv"))))
  ]

/-- A `CodeRevisionConflict` refusal on a non-rebuilt `result` attempt whose
single fallback round has not been used (`answer_replay.go:213-215`). -/
def sendRevConflictEvent : EventDecl where
  name := "sendRevConflict"
  args := []
  guard := andE (attIs "open")
    (andE (akIs "result") (andE (notE (f "rebuilt")) (notE (f "fbUsed"))))
  assigns := [("attempt", attLit "fallbackWait")]

/-- Resolves a pending fallback after reading `project.Requests`
(`fallBack`/`fallbackAttempt`, `answer_replay.go:296-336`). Re-opens the result
attempt with `fbUsed = true` only when `srv = activeNote`; drops it without
touching `srv` otherwise (including when the holder finished the request). -/
def fallbackResolveEvent : EventDecl where
  name := "fallbackResolve"
  args := []
  guard := attIs "fallbackWait"
  assigns := [
    ("attempt", .ite (srvIs "activeNote") (attLit "open") (attLit "none")),
    ("fbUsed", .ite (srvIs "activeNote") tt ff)
  ]

/-- Settles and removes an open attempt on a non-fallback deterministic refusal
or after its 30-minute retention elapses (`answer_replay.go:216-223, 262-270`).
Leaves `srv` untouched and locks `closedRej` when the removed attempt is a
rejection. -/
def settleDropEvent : EventDecl where
  name := "settleDrop"
  args := []
  guard := attIs "open"
  assigns := [
    ("attempt", attLit "none"),
    ("rebuilt", ff),
    ("fbUsed", ff),
    ("closedRej", orE (f "closedRej") (akIs "rejection"))
  ]

/-- The holder answers the request (`done`/`rejected`) or a handoff supersedes
it on the server. -/
def holderDoneEvent : EventDecl where
  name := "holderDone"
  args := []
  guard := ne (f "srv") (srvLit "holderFinal")
  assigns := [("srv", srvLit "holderFinal")]

/-- Worker restart: clears the in-memory replay table (`attempt`, `rebuilt`,
`fbUsed`, `closedRej`, `tableRebuilt`) while preserving server state `srv`. -/
def workerRestartEvent : EventDecl where
  name := "workerRestart"
  args := []
  guard := tt
  assigns := [
    ("attempt", attLit "none"),
    ("rebuilt", ff),
    ("fbUsed", ff),
    ("closedRej", ff),
    ("tableRebuilt", ff)
  ]

/-- Startup `rebuildAnswers` (`answer_replay.go:345-393`): runs at most once
per process (`tableRebuilt = false`), creating a `rebuilt = true` receipt-replay
attempt for worker-owned server states (`activeNote`, `acked`, `rejected`) and
none for `holderFinal`. -/
def rebuildEvent : EventDecl where
  name := "rebuild"
  args := []
  guard := andE (notE (f "tableRebuilt")) (attIs "none")
  assigns := [
    ("tableRebuilt", tt),
    ("attempt", .ite (srvIs "holderFinal") (attLit "none") (attLit "open")),
    ("openKind", .ite (srvIs "acked") (akLit "result")
      (.ite (srvIs "rejected") (akLit "rejection") (akLit "typed"))),
    ("rebuilt", .ite (srvIs "holderFinal") ff tt),
    ("fbUsed", ff)
  ]

def hasOpenQuery : QueryDecl where
  name := "hasOpen"
  ty := .base .bool
  body := ne (f "attempt") (attLit "none")

def rejectingQuery : QueryDecl where
  name := "rejecting"
  ty := .base .bool
  body := orE (f "closedRej") (andE (ne (f "attempt") (attLit "none")) (akIs "rejection"))

def canFallbackQuery : QueryDecl where
  name := "canFallback"
  ty := .base .bool
  body := andE (attIs "open") (andE (akIs "result") (andE (notE (f "rebuilt")) (notE (f "fbUsed"))))

def workerAnswerReplayMachine : Machine where
  name := "workeranswerreplay"
  enums := [
    { name := "attemptSlot", ctors := ["none", "open", "fallbackWait"] },
    { name := "ansKind", ctors := ["typed", "result", "rejection"] },
    { name := "srvView", ctors := ["activeNote", "acked", "rejected", "holderFinal"] }
  ]
  params := []
  fields := [
    { name := "attempt", ty := .scalar (.enum "attemptSlot"), init := enumV 0 },
    { name := "openKind", ty := .scalar (.enum "ansKind"), init := enumV 0 },
    { name := "rebuilt", ty := .scalar .bool, init := boolV false },
    { name := "fbUsed", ty := .scalar .bool, init := boolV false },
    { name := "closedRej", ty := .scalar .bool, init := boolV false },
    { name := "tableRebuilt", ty := .scalar .bool, init := boolV false },
    { name := "srv", ty := .scalar (.enum "srvView"), init := enumV 0 }
  ]
  events := [
    submitEvent,
    sendOkEvent,
    sendRevConflictEvent,
    fallbackResolveEvent,
    settleDropEvent,
    holderDoneEvent,
    workerRestartEvent,
    rebuildEvent
  ]
  queries := [hasOpenQuery, rejectingQuery, canFallbackQuery]

end KanderFormal.Machines.WorkerAnswerReplay

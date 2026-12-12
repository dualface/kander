import KanderFormal.Semantics

/-! Client-side protocols at the Git, filesystem and service boundaries. Each
instance follows one intent, ref or operation. Observations are supplied by
the adapter; a refused event never authorizes the associated effect. -/
namespace KanderFormal.Machines.ClientTransport

open KanderFormal

private def phase (name : String) : Expr := .enumLit "phase" name
private def atPhase (name : String) : Expr := .cmp .eq (.field "phase") (phase name)
private def arg (name : String) : Expr := .arg name

private def edge (name : String) (source : Expr) (args : List String)
    (guard target : Expr) : EventDecl where
  name := name
  args := args.map fun n => ⟨n, .scalar .bool⟩
  guard := .and source guard
  assigns := [("phase", target)]

private def move (name source target : String) (facts : List String) : EventDecl :=
  edge name (atPhase source) facts (facts.foldr (fun n g => .and (arg n) g) (.boolLit true)) (phase target)

private def protocol (name : String) (phases : List String) (events : List EventDecl) : Machine where
  name := name
  enums := [⟨"phase", phases⟩]
  params := []
  fields := [⟨"phase", .scalar (.enum "phase"), enumV 0⟩]
  events := events
  queries := []

/-- An existing, exact Git registration may settle a crash cut even before
the creating phase was saved. Missing artifacts permit a fresh attempt, but
partial or conflicting artifacts never permit another add. -/
private def recorded : Expr :=
  .or (atPhase "prepared") (.or (atPhase "creating") (atPhase "ready"))

def worktree := protocol "clientworktree" ["empty", "prepared", "creating", "ready", "attached"] [
  move "prepare" "empty" "prepared" ["locked", "owner"],
  edge "create" recorded ["locked", "owner", "vacant"]
    (.and (arg "locked") (.and (arg "owner") (arg "vacant"))) (phase "creating"),
  edge "settle" recorded ["locked", "exact"]
    (.and (arg "locked") (arg "exact")) (phase "ready"),
  move "attach" "ready" "attached" ["identityMatches", "owner"]
]

/-- Capture and restore start independently, across a possible host restart.
The intent is durable before applying any patch. A previous intent permits
only exact recovery, never another application. -/
def continuation := protocol "clientcontinuation"
    ["empty", "captured", "locked", "recorded", "applying", "restored"] [
  move "capture" "empty" "captured" ["baseMatches", "equalSnapshots"],
  move "lock" "empty" "locked" ["owner", "baseMatches", "intentMatches"],
  move "recover" "locked" "restored" ["exact"],
  move "record" "locked" "recorded" ["noIntent", "baseMatches", "clean"],
  move "apply" "recorded" "applying" ["intentSaved"],
  move "finish" "applying" "restored" ["exact", "owner"]
]

/-- The source ref must be exact. A task ref needs a canonical round trip
and an eligible task. An uncertain deletion is reconciled per original ref. -/
def evidence := protocol "clientevidence"
    ["empty", "eligible", "owned", "deleting", "deleted", "kept", "unknown"] [
  edge "task" (atPhase "empty") ["done", "gc", "confirmed"]
    (.or (arg "done") (.and (arg "gc") (arg "confirmed"))) (phase "eligible"),
  move "taskRef" "eligible" "owned" ["canonical"],
  move "sourceRef" "empty" "owned" ["exactSource"],
  move "remove" "owned" "deleting" ["listed", "bindingVerified"],
  edge "reconcile" (atPhase "deleting") ["success", "relisted", "present"] (.boolLit true)
    (.ite (arg "success") (phase "deleted") (.ite (arg "relisted")
      (.ite (arg "present") (phase "kept") (phase "deleted")) (phase "unknown")))
]

/-- Local identity allocation and registration are isolated from preflight.
A no-op rebind never prompts or writes the service binding. -/
def rebind := protocol "clientrebind"
    ["empty", "inspected", "permitted", "writing", "bound", "registered", "identity"] [
  edge "identity" (atPhase "empty") ["readOnly"] (.not (arg "readOnly")) (phase "identity"),
  move "inspect" "empty" "inspected" ["compatible", "repository", "bound"],
  move "unchanged" "inspected" "bound" ["sameTarget"],
  edge "prompt" (atPhase "inspected") ["yes", "interactive"]
    (.or (arg "yes") (arg "interactive")) (phase "permitted"),
  move "compareSwap" "permitted" "writing" ["confirmed", "targetValid", "notCancelled"],
  move "committed" "writing" "bound" ["accepted"],
  edge "register" (.or (atPhase "bound") (atPhase "empty")) ["requested"]
    (.or (atPhase "bound") (.not (arg "requested"))) (phase "registered")
]

/-- Publish is authorized only by an exact initial observation or a second
observation after an attempted push. Fetch requires a matching delivery.
Both branches are specific to the supplied checkout and execution. -/
def delivery := protocol "clientdelivery"
    ["empty", "authorized", "missing", "observed", "reusing", "fresh", "publishing", "fetching"] [
  move "authorize" "empty" "authorized" ["credential", "claim", "commit"],
  edge "observe" (atPhase "authorized") ["known", "exists"] (arg "known")
    (.ite (arg "exists") (phase "observed") (phase "missing")),
  move "afterPush" "missing" "observed" ["known", "exists"],
  edge "receipt" (atPhase "observed") ["sameSubject", "sameVersion"]
    (.boolLit true) (.ite (.and (arg "sameSubject") (arg "sameVersion")) (phase "reusing") (phase "fresh")),
  edge "publish" (.or (atPhase "reusing") (atPhase "fresh")) ["keyBound"]
    (arg "keyBound") (phase "publishing"),
  move "fetch" "empty" "fetching" ["sameSubject", "bound", "observed"]
]

end KanderFormal.Machines.ClientTransport

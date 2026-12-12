import KanderFormal.Semantics

/-! A lock epoch of one review run. Phase encodes the held lock prefix.
The persistent pending file outlives the lock epoch and is observed
again by replay. Publication and cleanup require independent receipts. -/
namespace KanderFormal.Machines.ClientReviewRuntime
open KanderFormal

def phases : List String :=
  ["unlocked", "idLocked", "runtimeLocked", "writerReady", "prepared", "pending", "finalized", "published", "cleaned"]

def inPhase : List String → Expr
  | [] => .boolLit false
  | x :: xs => .or (.cmp .eq (.field "phase") (.enumLit "phase" x)) (inPhase xs)

def edge (name : String) (before : List String) (after : Option String)
    (args : List String) (guard : Expr) : EventDecl where
  name := name
  args := args.map fun n => { name := n, ty := .scalar .bool }
  guard := .and (inPhase before) guard
  assigns := match after with
    | some target => [("phase", .enumLit "phase" target)]
    | none => []

def lockIDEvent :=
  edge "lockID" ["unlocked"] (some "idLocked") ["validID", "acquired"]
    (.and (.arg "validID") (.arg "acquired"))

def lockRuntimeEvent :=
  edge "lockRuntime" ["idLocked"] (some "runtimeLocked") ["acquired"]
    (.arg "acquired")

def bindWriterEvent :=
  edge "bindWriter" ["runtimeLocked"] (some "writerReady") ["validSecret", "exclusive"]
    (.and (.arg "validSecret") (.arg "exclusive"))

def authorizeEvent :=
  edge "authorize" ["writerReady", "prepared"] none ["writer"]
    (.arg "writer")

def admitEvent :=
  edge "admit" ["writerReady", "prepared"] none ["existing", "pending"]
    (.or (.arg "existing") (.not (.arg "pending")))

def prepareEvent :=
  edge "prepare" ["writerReady", "prepared"] (some "prepared") ["writer", "matching", "openRun"]
    (.and (.arg "writer") (.and (.arg "matching") (.arg "openRun")))

def restoreFinalEvent :=
  edge "restoreFinal" ["writerReady", "prepared"] (some "finalized") ["writer", "matching", "finalized", "fresh"]
    (.and (.arg "writer") (.and (.arg "matching") (.and (.arg "finalized") (.not (.arg "fresh")))))

def editEvent :=
  edge "edit" ["prepared"] none ["writer"]
    (.arg "writer")

def stagingEvent :=
  edge "staging" ["prepared", "pending", "finalized"] none ["writer"]
    (.arg "writer")

def freezeEvent :=
  edge "freeze" ["prepared"] (some "pending") ["writer", "sameInput", "existsFile"]
    (.and (.arg "writer") (.and (.arg "sameInput") (.not (.arg "existsFile"))))

def replayEvent :=
  edge "replay" ["prepared", "pending"] (some "pending") ["writer", "sameInput", "recovering"]
    (.and (.arg "writer") (.and (.arg "sameInput") (.arg "recovering")))

def submitEvent :=
  edge "submit" ["pending"] none ["writer"]
    (.arg "writer")

def finalizeEvent :=
  edge "finalize" ["pending"] (some "finalized") ["matching", "finalized"]
    (.and (.arg "matching") (.arg "finalized"))

def publishEvent :=
  edge "publish" ["finalized"] none ["writer", "finalized"]
    (.and (.arg "writer") (.arg "finalized"))

def publishedEvent :=
  edge "published" ["finalized"] (some "published") ["matching", "finalized", "allMembers"]
    (.and (.arg "matching") (.and (.arg "finalized") (.arg "allMembers")))

def cleanEvent :=
  edge "clean" ["published"] (some "cleaned") ["writer", "confirmed"]
    (.and (.arg "writer") (.arg "confirmed"))

def unlockEvent :=
  edge "unlock" ["writerReady", "prepared", "pending", "finalized", "published", "cleaned"] (some "unlocked") ["owner"]
    (.arg "owner")

def launchEvent :=
  edge "launch" ["prepared"] none ["fresh", "prepared"]
    (.and (.arg "fresh") (.arg "prepared"))

def recoverEvent :=
  edge "recover" ["prepared"] none ["finalized"]
    (.not (.arg "finalized"))

def settleEvent :=
  edge "settle" ["finalized"] none ["finalized", "allMembers", "noFailures"]
    (.and (.arg "finalized") (.and (.arg "allMembers") (.arg "noFailures")))

def clientReviewRuntimeMachine : Machine where
  name := "clientreviewruntime"
  enums := [{ name := "phase", ctors := phases }]
  params := []
  fields := [{ name := "phase", ty := .scalar (.enum "phase"), init := enumV 0 }]
  events := [
    lockIDEvent,
    lockRuntimeEvent,
    bindWriterEvent,
    authorizeEvent,
    admitEvent,
    prepareEvent,
    restoreFinalEvent,
    editEvent,
    stagingEvent,
    freezeEvent,
    replayEvent,
    submitEvent,
    finalizeEvent,
    publishEvent,
    publishedEvent,
    cleanEvent,
    unlockEvent,
    launchEvent,
    recoverEvent,
    settleEvent]
  queries := []

end KanderFormal.Machines.ClientReviewRuntime

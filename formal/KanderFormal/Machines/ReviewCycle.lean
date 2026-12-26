import KanderFormal.Semantics

/-! A review run with per-member bindings checks the selected member's cycle.
An older run is eligible while its member's ledger contains at most one
distinct nonempty cycle. The caller retains the raw identity selected by
`remember` and compares each observation with it. -/
namespace KanderFormal.Machines.ReviewCycle
open KanderFormal

def observe : EventDecl where
  name := "observe"
  args := [⟨"empty", .scalar .bool⟩, ⟨"matches", .scalar .bool⟩]
  guard := .or (.arg "empty") (.or (.not (.field "seen")) (.arg "matches"))
  assigns := [("remember", .and (.not (.field "seen")) (.not (.arg "empty"))),
    ("seen", .or (.field "seen") (.not (.arg "empty")))]

def coverage : EventDecl where
  name := "coverage"
  args := ["bound", "listed", "matches", "legacy"].map fun n => ⟨n, .scalar .bool⟩
  guard := .ite (.arg "bound") (.and (.arg "listed") (.arg "matches")) (.arg "legacy")
  assigns := []

def machine : Machine where
  name := "reviewcycle"
  enums := []
  params := []
  fields := [⟨"seen", .scalar .bool, boolV false⟩, ⟨"remember", .scalar .bool, boolV false⟩]
  events := [observe, coverage]
  queries := []

end KanderFormal.Machines.ReviewCycle

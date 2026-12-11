import KanderFormal.RegistryTypes
import KanderFormal.Gen.Json

/-
Differential vectors: the Lean semantics evaluated on every state reachable
within `depth - 1` events, for every event of the alphabet. The Go replay walks
every event sequence of length `depth` and looks up each step here, so every
step of every sequence is checked against Lean.

File format (JSON Lines): a header line
  {"machine":..,"depth":..,"params":[..],"events":[..]}
then one row per (parameter set, state, event):
  {"params":i,"state":..,"event":j,"accepted":..,"next":..,"queries":..}
`queries` holds the query results of `state`; `next` equals `state` when the
event is refused.
-/
namespace KanderFormal.Gen

open KanderFormal.Registry

/-- The values tried for an argument: every Boolean, enum constructor, and
subset, and the configured naturals. -/
def argDomain (m : Machine) (natDomain : List Nat) : Ty → List Val
  | .scalar .bool => [boolV false, boolV true]
  | .scalar (.enum e) => (List.range ((m.enumSize e).getD 0)).map enumV
  | .scalar (.nat _) => natDomain.map natV
  | .set e =>
    let n := (m.enumSize e).getD 0
    (List.range (2 ^ n)).map fun k => .set ((List.range n).map k.testBit)
  | _ => []

def argTuples (m : Machine) (natDomain : List Nat) : List ArgDecl → List (List Val)
  | [] => [[]]
  | d :: ds =>
    (argDomain m natDomain d.ty).flatMap fun v => (argTuples m natDomain ds).map (v :: ·)

/-- Every event with every argument combination, in event then argument order. -/
def alphabet (m : Machine) (natDomain : List Nat) : List Event :=
  m.events.flatMap fun ev => (argTuples m natDomain ev.args).map fun args => ⟨ev.name, args⟩

/-- The events the replay tries: the registered alphabet, or every event. -/
def vectorAlphabet (en : Entry) : List Event :=
  if en.vectors.events.isEmpty then alphabet en.machine en.vectors.natDomain else en.vectors.events

def paramsOf (ps : List (String × Nat)) : Params := fun x => (lookup x ps).getD 0

/-- States reachable within `n` events, in breadth-first discovery order. -/
def reachableWithin (m : Machine) (p : Params) (events : List Event) (n : Nat) : Array State := Id.run do
  let mut seen : Array State := #[initial m p]
  let mut frontier : Array State := #[initial m p]
  for _ in [0:n] do
    let mut next : Array State := #[]
    for s in frontier do
      for e in events do
        if let some s' := step m p s e then
          if !seen.contains s' then
            seen := seen.push s'
            next := next.push s'
    frontier := next
  return seen

def vectorLines (en : Entry) : List String := Id.run do
  let m := en.machine
  let b := en.vectors
  let events := vectorAlphabet en
  let header := jsonObj [("machine", jsonStr m.name), ("depth", toString b.depth),
    ("params", jsonArr (b.paramSets.map fun ps => encodeParams m (paramsOf ps))),
    ("events", jsonArr (events.map (encodeEvent m)))]
  let mut lines := #[header]
  for (pi, ps) in (List.range b.paramSets.length).zip b.paramSets do
    let p := paramsOf ps
    for s in reachableWithin m p events (b.depth - 1) do
      for (ei, e) in (List.range events.length).zip events do
        let (s', ok) := run m p s e
        lines := lines.push (jsonObj [("params", toString pi), ("state", encodeState m s),
          ("event", toString ei), ("accepted", if ok then "true" else "false"),
          ("next", encodeState m s'), ("queries", encodeQueries m p s)])
  return lines.toList

/-- Lean-evaluated targeted multi-step differential traces (`testdata/traces.jsonl`).
Each non-header line records one step `(params, trace, step, state, event,
accepted, next, queries)` from `initial m p` along the registered event sequence. -/
def traceLines (en : Entry) : List String := Id.run do
  let m := en.machine
  let b := en.vectors
  let header := jsonObj [("machine", jsonStr m.name),
    ("params", jsonArr (b.paramSets.map fun ps => encodeParams m (paramsOf ps))),
    ("traces", toString b.traces.length)]
  let mut lines := #[header]
  for (pi, ps) in (List.range b.paramSets.length).zip b.paramSets do
    let p := paramsOf ps
    for (ti, tr) in (List.range b.traces.length).zip b.traces do
      let mut s := initial m p
      for (si, e) in (List.range tr.length).zip tr do
        let (s', ok) := run m p s e
        lines := lines.push (jsonObj [("params", toString pi), ("trace", toString ti),
          ("step", toString si), ("state", encodeState m s), ("event", encodeEvent m e),
          ("accepted", if ok then "true" else "false"), ("next", encodeState m s'),
          ("queries", encodeQueries m p s)])
        s := s'
  return lines.toList

end KanderFormal.Gen

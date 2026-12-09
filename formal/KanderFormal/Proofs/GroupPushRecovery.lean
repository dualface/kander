import KanderFormal.Machines.ServerIntegration
import KanderFormal.Machines.MemberDelivery
import KanderFormal.Machines.CardLifecycle

/-! A reserved fast-forward delivery of a closed group to an unchanged target.
The bare ref, service record, local confirmation journal and individual card
columns persist independently. Interruptions occur between committed actions.
One operation, its credentials and its holder process retain their identities. -/
namespace KanderFormal.Proofs.GroupPushRecovery

open KanderFormal Machines

inductive Phase | reserved | pushing | integrated deriving DecidableEq, Repr
inductive Call | idle | prepared | stale | failed | received deriving DecidableEq, Repr
inductive Op | interrupt | restart | expire | intent | push | prepare | replay
  | finishA | finishB deriving DecidableEq, Repr

structure Snapshot where
  phase : Phase
  targetAdvanced : Bool
  online : Bool
  call : Call
  doneA : Bool
  doneB : Bool
  deriving DecidableEq, Repr

def start : Snapshot := ⟨.reserved, false, true, .idle, false, false⟩

private abbrev integ := ServerIntegration.serverIntegrationMachine
private abbrev member := MemberDelivery.memberDeliveryMachine
private abbrev card := CardLifecycle.cardLifecycleMachine
private def bounds : Params := fun k => if k == "maxRev" then 3 else 1
private def act (m : Machine) (s : State) (e : String) (args : List Val) :=
  step m bounds s ⟨e, args⟩
private abbrev y := boolV true
private abbrev n := boolV false
private abbrev one := natV 1
private def lease := [y, one, one, y, y, one, y, y]
private def flags (s : State) (k : String) (v : Val) := lookup k s == some v
private def move (s : State) (to : Nat) := act card s "move" [enumV to, y]
private def standing := do
  let todo ← move (initial card bounds) 1
  move todo 2

-- Compute the fixed roster's membership from the production exclusion, review
-- entry and member action. A refused check cannot become an unnamed member.
def fixedContributor (withdrawn : Bool) := do
  let col ← move (← standing) (if withdrawn then 5 else 3)
  let archived := flags col "column" (enumV 5)
  let excluded := flags col "excluded" y && (act member (initial member bounds) "exclusionBinding"
    [y, boolV archived, y, y, y, y, n, y]).isSome
  let plan := !withdrawn
  let gate ← act member (initial member bounds) "reviewEntry"
    [boolV plan, boolV plan, boolV excluded, y, n, boolV archived]
  guard (flags gate "gate" (enumV (if withdrawn then 2 else 0)))
  let named := !withdrawn
  let decision ← act member gate "memberAction"
    [enumV 2, boolV named, boolV (flags gate "gate" (enumV 2)), boolV plan, boolV plan, y, n]
  guard (flags decision "action" (enumV (if named then 5 else 0)))
  return named

private def reserve := do
  let checked ← act integ (initial integ bounds) "claimGuard"
    [y, y, boolV (fixedContributor false == some true && fixedContributor true == some false)]
  act integ checked "claim" [natV 0, natV 0, y, y, n, y, y, one, enumV 3, n]

private def intent (s : State) := act integ s "pushing" (lease ++ [one, y, y, y])
private def confirm (s : State) (atHead fresh : Bool) := do
  let checked ← act integ s "guard" (lease ++ [boolV fresh, y])
  act integ checked "confirm" (lease ++ [natV 2, y, y, y, boolV atHead])

def record : Phase → Option State
  | .reserved => reserve
  | .pushing => reserve.bind intent
  | .integrated => (reserve.bind intent).bind (fun s => confirm s true true)

-- The confirm transaction atomically stages one receipt for each named member.
private def receipt (s : State) (withdrawn : Bool) := (do
  let named ← fixedContributor withdrawn
  act member (initial member bounds) "receiptMember"
    [boolV (flags s "phase" (enumV 3)), boolV (flags s "purpose" (enumV 3)), boolV named]).isSome

private def finish (s : State) := (do
  let _ ← act integ s "completion" [y, n, n, n, boolV (receipt s false), y]
  let reviewed ← move (← standing) 3
  let completed ← move reviewed 4
  guard (flags completed "column" (enumV 4))).isSome

structure Checks where
  intent : Bool
  confirm : Bool
  staleRefused : Bool
  restart : Bool
  namedReceipt : Bool
  withdrawnReceipt : Bool
  finish : Bool
  deriving DecidableEq

private def checks (p : Phase) : Checks :=
  match record p with
  | none => ⟨false, false, false, false, false, false, false⟩
  | some s =>
    ⟨(intent s).isSome, (confirm s true true).isSome, (confirm s true false).isNone,
      if flags s "status" (enumV 1) then act integ s "startup" [] == some s
      else flags s "status" (enumV 3),
      receipt s false, receipt s true, finish s⟩

-- Reduce the production predicates once, without native evaluation axioms.
private def table : Phase → Checks
  | .reserved => ⟨true, false, true, true, false, false, false⟩
  | .pushing => ⟨false, true, true, true, false, false, false⟩
  | .integrated => ⟨false, false, true, true, true, false, true⟩

private theorem checked (p : Phase) : checks p = table p := by
  cases p <;> decide +kernel

theorem unobserved_or_stale_refused :
    ((record .pushing).bind (fun s => confirm s false true)) = none ∧
    ((record .pushing).bind (fun s => confirm s true false)) = none := by decide +kernel

private def operations := [Op.interrupt, .restart, .expire, .intent, .push, .prepare, .replay, .finishA, .finishB]

private def transition (k : Checks) (s : Snapshot) : Op → Option Snapshot
  | .interrupt => do guard s.online; return {s with online := false}
  | .restart => do guard (!s.online && k.restart); return {s with online := true}
  | .expire => do guard ((s.call == Call.prepared)); return {s with call := .stale}
  | .intent => do guard (s.online && !s.targetAdvanced && k.intent); return {s with phase := .pushing}
  | .push => do guard (s.online && (s.phase == Phase.pushing) && !s.targetAdvanced); return {s with targetAdvanced := true}
  | .prepare => do
    guard (s.online && (s.phase == Phase.pushing) && s.targetAdvanced &&
      (s.call == Call.idle || s.call == Call.failed))
    return {s with call := .prepared}
  -- Integrate reads an already committed execution before resending anything.
  -- If uncommitted, the client reuses the saved confirmation key and input.
  -- A transport failure preserves the call. A known refusal must be journaled
  -- before the client can obtain another ticket.
  | .replay => do
    match s.call with
    | .idle | .failed => none
    | .received => return s
    | .prepared | .stale =>
      if !s.online then return s
      if k.namedReceipt then return {s with call := .received}
      guard (s.phase == Phase.pushing && s.targetAdvanced)
      if s.call == Call.stale then
        guard k.staleRefused
        return {s with call := .failed}
      guard k.confirm
      return {s with phase := .integrated}
  | .finishA => do guard (s.online && k.finish && !s.doneA); return {s with doneA := true}
  | .finishB => do guard (s.online && k.finish && !s.doneB); return {s with doneB := true}

def next (s : Snapshot) := transition (checks s.phase) s
private def fast (s : Snapshot) := transition (table s.phase) s

private theorem fast_eq : next = fast := by
  funext s; simp [next, fast, checked]

private def membersDone (s : Snapshot) := s.doneA && s.doneB

private def terminal (s : Snapshot) :=
  (s.phase == Phase.integrated) && s.targetAdvanced && (s.call == Call.received) && membersDone s

private def valid (s : Snapshot) :=
  match s.phase with
  | .reserved => !s.targetAdvanced && (s.call == Call.idle) && !s.doneA && !s.doneB
  | .pushing => !s.doneA && !s.doneB && (s.call != Call.received) && (s.targetAdvanced || (s.call == Call.idle))
  | .integrated => s.targetAdvanced && (s.call != Call.idle) && (s.call != Call.failed)

private def continuation (s : Snapshot) : List Op :=
  (if s.online then [] else [.restart]) ++
  (if (s.phase == Phase.reserved) then [.intent] else []) ++
  (if s.targetAdvanced then [] else [.push]) ++
  (if (s.phase == Phase.integrated) then [] else
    (match s.call with | .stale => [.replay, .prepare] | .idle | .failed => [.prepare] | _ => []) ++ [.replay]) ++
  (if (s.call == Call.received) then [] else [.replay]) ++
  (if s.doneA then [] else [.finishA]) ++ (if s.doneB then [] else [.finishB])

inductive Reachable : Snapshot → Prop
  | initial : Reachable start
  | step {s t : Snapshot} (h : Reachable s) (op : Op) (accepted : next s op = some t) : Reachable t

private def bits := [false, true]
private def phases := [Phase.reserved, .pushing, .integrated]
private def calls := [Call.idle, .prepared, .stale, .failed, .received]
private def states : List Snapshot :=
  phases.flatMap fun p => bits.flatMap fun t => bits.flatMap fun u =>
    calls.flatMap fun c => bits.flatMap fun a => bits.map fun b => ⟨p, t, u, c, a, b⟩

private theorem mem_states (s : Snapshot) : s ∈ states := by
  obtain ⟨p, t, u, c, a, b⟩ := s
  have hb (v : Bool) : v ∈ bits := by cases v <;> simp [bits]
  have hp : p ∈ phases := by cases p <;> simp [phases]
  have hc : c ∈ calls := by cases c <;> simp [calls]
  simp only [states, List.mem_flatMap, List.mem_map]
  exact ⟨p, hp, t, hb t, u, hb u, c, hc, a, hb a, b, hb b, rfl⟩

private theorem mem_ops (op : Op) : op ∈ operations := by cases op <;> simp [operations]

-- A closed overapproximation and a constructive suffix for each of its states.
private def preserves (s : Snapshot) (op : Op) : Bool :=
  (fast s op).all fun t => valid t && (!s.doneA || t.doneA) && (!s.doneB || t.doneB) &&
    (!s.targetAdvanced || t.targetAdvanced)

private theorem closed_check :
    states.all (fun s => !valid s || operations.all (preserves s)) = true := by decide +kernel

private theorem suffix_check :
    states.all (fun s => !valid s || ((continuation s).foldlM fast s).any terminal) = true := by decide +kernel

private theorem safe_step {s t : Snapshot} (v : valid s = true) (op : Op) (h : next s op = some t) :
    valid t = true ∧ (s.doneA → t.doneA) ∧ (s.doneB → t.doneB) ∧ (s.targetAdvanced → t.targetAdvanced) := by
  have hall := List.all_eq_true.mp closed_check s (mem_states s)
  simp [v] at hall
  have keep := hall op (mem_ops op)
  rw [fast_eq] at h
  simp [preserves, h, Bool.and_assoc] at keep
  have lift (a b : Bool) (v : a = false ∨ b = true) : a → b := by
    cases a <;> simp_all
  exact ⟨keep.1, lift _ _ keep.2.1, lift _ _ keep.2.2.1, lift _ _ keep.2.2.2⟩

private theorem valid_of_reachable {s : Snapshot} (h : Reachable s) : valid s = true := by
  induction h with
  | initial => decide
  | step _ op h ih => exact (safe_step ih op h).1

theorem every_reachable_state_can_finish {s : Snapshot} (h : Reachable s) :
    ∃ (ops : List Op) (t : Snapshot), ops.foldlM next s = some t ∧ terminal t = true := by
  have hc := List.all_eq_true.mp suffix_check s (mem_states s)
  simp [valid_of_reachable h] at hc
  rw [fast_eq]
  cases he : (continuation s).foldlM fast s with
  | none => simp [he] at hc
  | some t => exact ⟨continuation s, t, he, by simpa [he] using hc⟩

/-- Transport only. Per-member wrap-ups belong to the caller's actual roster. -/
def transferNext (s : Snapshot) (op : Op) :=
  if op == .finishA || op == .finishB then none else next s op

def receiptReady (s : Snapshot) :=
  s.online && s.phase == .integrated && s.targetAdvanced && s.call == .received

theorem transfer_reachable {s t : Snapshot} (h : Reachable s) (op : Op)
    (ht : transferNext s op = some t) : Reachable t := by
  unfold transferNext at ht
  split at ht
  · contradiction
  · exact .step h op ht

theorem transfer_can_confirm {s : Snapshot} (h : Reachable s) :
    ∃ (ops : List Op) (t : Snapshot), ops.foldlM transferNext s = some t ∧ receiptReady t = true := by
  let suffix := fun u => (continuation u).filter (fun op => op != .finishA && op != .finishB)
  have chk : states.all (fun u => !valid u ||
      ((suffix u).foldlM (fun a e => if e == .finishA || e == .finishB then none else fast a e) u).any
        receiptReady) = true := by decide +kernel
  have ok := List.all_eq_true.mp chk s (mem_states s)
  simp only [valid_of_reachable h, Bool.not_true, Bool.false_or] at ok
  unfold transferNext
  rw [fast_eq]
  exact (Option.any_eq_true _ _).mp ok |> fun ⟨t, ht, hr⟩ => ⟨suffix s, t, ht, hr⟩

theorem effects_persist {s t : Snapshot} (h : Reachable s) (op : Op) (step : next s op = some t) :
    (s.doneA → t.doneA) ∧ (s.doneB → t.doneB) ∧ (s.targetAdvanced → t.targetAdvanced) :=
  (safe_step (valid_of_reachable h) op step).2

-- Monotonic bits alone would allow repeated successful writes of the same
-- value. Each effectful edge also requires its own pre-state to be clear.
theorem effects_require_first_write (s t : Snapshot) :
    (next s .push = some t → s.targetAdvanced = false ∧ t.targetAdvanced = true) ∧
    (next s .finishA = some t → s.doneA = false ∧ t.doneA = true) ∧
    (next s .finishB = some t → s.doneB = false ∧ t.doneB = true) := by
  have h : states.all (fun x =>
    (fast x .push).all (fun u => !x.targetAdvanced && u.targetAdvanced) &&
    (fast x .finishA).all (fun u => !x.doneA && u.doneA) &&
    (fast x .finishB).all (fun u => !x.doneB && u.doneB)) = true := by decide +kernel
  have atS := List.all_eq_true.mp h s (mem_states s)
  simp only [Bool.and_eq_true] at atS
  rw [fast_eq]
  exact ⟨fun eq => by simpa [eq] using atS.1.1, fun eq => by simpa [eq] using atS.1.2,
    fun eq => by simpa [eq] using atS.2⟩

theorem named_receipts_only_after_confirmation (s : Snapshot) :
    (checks s.phase).namedReceipt = (s.phase == Phase.integrated) := by
  rw [checked]; cases s.phase <;> rfl

theorem archived_member_has_no_receipt (s : Snapshot) : (checks s.phase).withdrawnReceipt = false := by
  rw [checked]; cases s.phase <;> rfl

-- Visit each state once, expanding complete layers. Keep the first (shortest)
-- prefix to each state, including states with only retry or interruption cycles.
private abbrev Edge := Snapshot → Op → Option Snapshot
private structure Node where
  state : Snapshot
  prefixRev : List Op

private def discover (edge : Edge) : List Node := Id.run do
  let root : Node := ⟨start, []⟩
  let mut seen := [root]
  let mut frontier := [root]
  for _ in [:states.length] do
    let mut layer := []
    for node in frontier do
      for op in operations do
        if let some t := edge node.state op then
          unless seen.any (fun n => n.state == t) do
            let child : Node := ⟨t, op :: node.prefixRev⟩
            seen := child :: seen
            layer := child :: layer
    if layer.isEmpty then break
    frontier := layer.reverse
  return seen.reverse

-- Compute all states from which some suffix reaches both completed members. This
-- uses every allowed edge, independently of the constructive proof's strategy.
private def firstDeadEnd (edge : Edge) (nodes : List Node) : Option (List Op) := Id.run do
  let mut good := (nodes.filter (fun n => membersDone n.state)).map Node.state
  for _ in [:nodes.length] do
    let previous := good
    for n in nodes do
      unless previous.contains n.state do
        if operations.any (fun op => (edge n.state op).any previous.contains) then
          good := n.state :: good
    if good.length == previous.length then break
  return (nodes.find? (fun n => !good.contains n.state)).map fun n => n.prefixRev.reverse

-- Mutants exercise both lost recoverability and loss of a client response
-- that leaves the contributors free to finish against committed receipts.
#eval show IO Unit from do
  let nodes := discover next
  if let some path := firstDeadEnd next nodes then
    throw (IO.userError s!"group push recovery: shortest dead-end prefix {repr path}")
  let check (edge : Edge) (expected : Option (List Op)) : IO Unit := do
    let observed := firstDeadEnd edge (discover edge)
    unless observed == expected do
      throw (IO.userError s!"group push recovery: expected {repr expected}, got {repr observed}")
  let noRestart : Edge := fun s op =>
    if op == .restart && s.phase == Phase.pushing && s.targetAdvanced then none else next s op
  let lostFailure : Edge := fun s op => do
    let t ← next s op
    return if op == .replay && t.call == Call.failed then s else t
  let lostResponse : Edge := fun s op => do
    let t ← next s op
    return if op == .replay && t.call == Call.received then s else t
  let restartPrefix := [Op.intent, .push, .interrupt]
  let stalePrefix := [Op.intent, .push, .prepare, .expire]
  check noRestart (some restartPrefix)
  check lostFailure (some stalePrefix)
  check lostResponse none
  IO.println s!"group push recovery: {nodes.length} reachable snapshots; fault prefixes {repr restartPrefix}, {repr stalePrefix}"

def audited := [``every_reachable_state_can_finish, ``effects_persist, ``archived_member_has_no_receipt,
  ``unobserved_or_stale_refused, ``effects_require_first_write, ``named_receipts_only_after_confirmation]

end KanderFormal.Proofs.GroupPushRecovery

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ProjectBinding
import KanderFormal.Proofs.ProjectBindingRecovery

/-
The differential vector alphabet and registry entry of `ProjectBinding`.
Depth 4 covers registration, binding matrix, 5 blocker categories, scan status
(clean / incompleteInventory / fatalError), first-bind commit & rollback,
rebind CAS / no-op / ceiling / write-ahead audit / broken latch / recovery /
applied replay, and local start-order host restriction across `maxRev ∈ {1, 2}`.
-/
namespace KanderFormal.Registry

def projectBindingEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let e := enumV
  [ -- registerNew: nv, rv, lv, mv, modeLocal, hasRemote, hasLocal, closing, unopened, idCollision, dirOccupied
    ⟨"registerNew", [t, t, t, t, x, x, x, x, x, x, x]⟩, -- unbound
    ⟨"registerNew", [t, t, t, t, x, t, x, x, x, x, x]⟩, -- origin
    ⟨"registerNew", [t, t, t, t, t, t, t, x, x, x, x]⟩, -- explicit mode=local wins over remote
    ⟨"registerNew", [t, t, t, t, t, t, x, x, x, x, x]⟩, -- invalid: mode=local without local
    ⟨"registerNew", [t, t, t, t, x, t, x, t, x, x, x]⟩, -- closing
    -- registerExisting: modeLocal, reqRemote (0 absent,1 same,2 diff), reqLocal, scanStatus (0 clean,1 incomplete,2 fatal), 5 blockers
    ⟨"registerExisting", [x, e 1, e 0, e 0, x, x, x, x, x]⟩, -- origin same / unbound->origin
    ⟨"registerExisting", [x, e 2, e 0, e 0, x, x, x, x, x]⟩, -- origin diff refused
    ⟨"registerExisting", [x, e 0, e 1, e 0, x, x, x, x, x]⟩, -- local same / unbound->local clean
    ⟨"registerExisting", [x, e 0, e 2, e 0, x, x, x, x, x]⟩, -- local diff refused
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, x, x, x]⟩, -- explicit local clean / origin refuses mode=local
    ⟨"registerExisting", [x, e 0, e 1, e 1, x, x, x, x, x]⟩, -- auto incomplete -> defer unbound
    ⟨"registerExisting", [t, e 0, e 1, e 1, x, x, x, x, x]⟩, -- explicit incomplete -> refused
    ⟨"registerExisting", [x, e 0, e 1, e 2, x, x, x, x, x]⟩, -- fatal -> refused even auto
    ⟨"registerExisting", [x, e 0, e 1, e 0, t, x, x, x, x]⟩, -- auto blocker cards -> defer
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, t, x, x, x]⟩, -- explicit blocker integrations -> refused
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, t, x, x]⟩, -- explicit blocker groupLeases -> refused
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, x, t, x]⟩, -- explicit blocker startOrders -> refused
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, x, x, t]⟩, -- explicit blocker groups -> refused
    -- first-bind publish / rollback
    ⟨"commitFirstBind", [x]⟩,
    ⟨"commitFirstBind", [t]⟩,
    ⟨"rollbackFirstBind", []⟩,
    -- rebindCheck: cv, tv, expectedMatch, sameTarget, scanStatus, 5 blockers, room
    ⟨"rebindCheck", [t, t, t, x, e 0, x, x, x, x, x, t]⟩,
    ⟨"rebindCheck", [t, t, t, t, e 1, t, t, t, t, t, x]⟩, -- noop ignores scan/blockers/room
    ⟨"rebindCheck", [t, t, x, x, e 0, x, x, x, x, x, t]⟩, -- CAS mismatch
    ⟨"rebindCheck", [t, t, t, x, e 1, x, x, x, x, x, t]⟩, -- incomplete fail-closed
    ⟨"rebindCheck", [t, t, t, x, e 0, x, x, x, x, x, x]⟩, -- ceiling room=false
    -- rebindNoop: cv, tv, expectedMatch
    ⟨"rebindNoop", [t, t, t]⟩,
    -- rebindBegin: targetKind (1 origin, 2 local, 0 invalid), cv, tv, em, ss, 5 blockers, room
    ⟨"rebindBegin", [e 1, t, t, t, e 0, x, x, x, x, x, t]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 0, x, x, x, x, x, t]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 0, x, x, x, x, x, x]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 1, x, x, x, x, x, t]⟩,
    -- rebind lifecycle
    ⟨"rebindCommit", []⟩,
    ⟨"rebindFinish", []⟩,
    ⟨"rebindVoid", []⟩,
    ⟨"rebindVoidFailed", []⟩,
    -- recovery & applied replay
    ⟨"recoverOpen", []⟩,
    ⟨"checkApplied", [t]⟩,
    ⟨"checkApplied", [x]⟩,
    -- local start-order host restriction
    ⟨"allowStartHost", [t]⟩,
    ⟨"allowStartHost", [x]⟩
  ]

def projectBindingEntries : List Entry := [
  { machine := Machines.ProjectBinding.projectBindingMachine
    source := "KanderFormal/Machines/ProjectBinding.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxRev", 1)], [("maxRev", 2)]]
      natDomain := []
      events := projectBindingEvents
    }
    theorems := Proofs.ProjectBinding.audited ++ Proofs.ProjectBindingRecovery.audited }
]

end KanderFormal.Registry

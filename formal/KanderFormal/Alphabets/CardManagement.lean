import KanderFormal.RegistryTypes
import KanderFormal.Proofs.CardManagement

/-! Differential vector alphabet and registry entry for `Machines.CardManagement` (E1). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Explicit vector alphabet for `cardmanagement`, exercising ordinary and
request card creation, lifecycle moves (including `todo -> backlog`, `archived`,
and `trash`), `putDocument` across all four path kinds and contract-decision /
archived boundaries, `confirmRequest`, `checkMoveAppliedToTodo`, `assignCard`,
`setDecisionMode`, and `recordDecision` (human and leader with mode, duplicate
header, and authorization combinations). -/
def cardManagementEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ -- Card creation (ordinary, request, invalid slug).
    ⟨"createCard", [t, t, t, t, t, t, f]⟩,
    ⟨"createCard", [t, t, t, t, t, t, t]⟩,
    ⟨"createCard", [f, t, t, t, t, t, f]⟩,
    -- Lifecycle column transitions (todo, backlog return, working, archived, trash).
    ⟨"lifecycleMove", [enumV 1]⟩,
    ⟨"lifecycleMove", [enumV 0]⟩,
    ⟨"lifecycleMove", [enumV 2]⟩,
    ⟨"lifecycleMove", [enumV 5]⟩,
    ⟨"lifecycleMove", [enumV 6]⟩,
    -- Document writes: spec ok, request.md, producerManaged, ordinary ok,
    -- non-spec with contractDecision, spec content invalid.
    ⟨"putDocument", [t, t, t, t, t, t, t, enumV 0, f, t]⟩,
    ⟨"putDocument", [t, t, t, t, t, t, t, enumV 1, f, t]⟩,
    ⟨"putDocument", [t, t, t, t, t, t, t, enumV 2, f, t]⟩,
    ⟨"putDocument", [t, t, t, t, t, t, t, enumV 3, f, t]⟩,
    ⟨"putDocument", [t, t, t, t, t, t, t, enumV 3, t, t]⟩,
    ⟨"putDocument", [t, t, t, t, t, t, t, enumV 0, f, f]⟩,
    -- Request confirmation (valid, open submitter questions, missing CARD_REVIEW)
    -- and move applied() check for todo.
    ⟨"confirmRequest", [t, t, t, t, t, f]⟩,
    ⟨"confirmRequest", [t, t, t, t, t, t]⟩,
    ⟨"confirmRequest", [t, t, t, t, f, f]⟩,
    ⟨"checkMoveAppliedToTodo", [t]⟩,
    -- Assignment (valid, dupAssignee).
    ⟨"assignCard", [t, t, t, t, f]⟩,
    ⟨"assignCard", [t, t, t, t, t]⟩,
    -- Decision mode transitions (assignee, leader, duplicate header).
    ⟨"setDecisionMode", [t, t, enumV 1, f]⟩,
    ⟨"setDecisionMode", [t, t, enumV 0, f]⟩,
    ⟨"setDecisionMode", [t, t, enumV 1, t]⟩,
    -- Decisions: human valid (normal and dup header), human with forbidden auth,
    -- leader valid, leader with dup header, leader missing auth.
    ⟨"recordDecision", [t, enumV 0, f, t, t, t, t, t, f, f]⟩,
    ⟨"recordDecision", [t, enumV 0, t, t, t, t, t, t, f, f]⟩,
    ⟨"recordDecision", [t, enumV 0, f, t, t, t, t, t, t, t]⟩,
    ⟨"recordDecision", [t, enumV 1, f, t, t, t, t, t, t, t]⟩,
    ⟨"recordDecision", [t, enumV 1, t, t, t, t, t, t, t, t]⟩,
    ⟨"recordDecision", [t, enumV 1, f, t, t, t, t, t, f, t]⟩ ]

def cardManagementEntries : List Entry := [
  { machine := Machines.CardManagement.cardManagementMachine
    source := "KanderFormal/Machines/CardManagement.lean"
    vectors := { depth := 4, paramSets := [[("maxConfirm", 2), ("maxDecision", 2)]],
                 natDomain := [], events := cardManagementEvents }
    theorems := Proofs.CardManagement.audited }
]

end KanderFormal.Registry

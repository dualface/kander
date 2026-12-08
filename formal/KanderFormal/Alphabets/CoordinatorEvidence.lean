import KanderFormal.RegistryTypes
import KanderFormal.Proofs.CoordinatorEvidence

namespace KanderFormal.Registry

def coordinatorEvidenceEntries : List Entry := [
  { machine := Machines.CoordinatorEvidence.coordinatorEvidenceMachine, source := "KanderFormal/Machines/CoordinatorEvidence.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.CoordinatorEvidence.audited }
]

end KanderFormal.Registry

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.PlanEvidence

namespace KanderFormal.Registry

def planEvidenceEntries : List Entry := [
  { machine := Machines.PlanEvidence.planEvidenceMachine, source := "KanderFormal/Machines/PlanEvidence.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.PlanEvidence.audited }
]

end KanderFormal.Registry

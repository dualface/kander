import KanderFormal.RegistryTypes
import KanderFormal.Proofs.PlanEvidence

namespace KanderFormal.Registry

def planEvidenceEntries : List Entry := [
  { machine := Machines.PlanEvidence.planEvidenceMachine, source := "KanderFormal/Machines/PlanEvidence.lean"
    vectors := { depth := 1, paramSets := [[("maxWord", 2)]], natDomain := [0, 1, 2] }, theorems := Proofs.PlanEvidence.audited }
]

end KanderFormal.Registry

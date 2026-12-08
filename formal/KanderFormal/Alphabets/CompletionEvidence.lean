import KanderFormal.RegistryTypes
import KanderFormal.Proofs.CompletionEvidence

namespace KanderFormal.Registry

def completionEvidenceEntries : List Entry := [
  { machine := Machines.CompletionEvidence.completionEvidenceMachine, source := "KanderFormal/Machines/CompletionEvidence.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.CompletionEvidence.audited }
]

end KanderFormal.Registry

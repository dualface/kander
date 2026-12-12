import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ReviewMechanical

namespace KanderFormal.Registry

def reviewMechanicalEntries : List Entry := [
  { machine := Machines.ReviewMechanical.reviewMechanicalMachine, source := "KanderFormal/Machines/ReviewMechanical.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.ReviewMechanical.audited }
]

end KanderFormal.Registry

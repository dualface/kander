import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ImportPublication

namespace KanderFormal.Registry

/-- Exhaustive `depth := 1` differential vectors over the full argument domain
for the stateless `importpublication` decision-table machine (1936 vectors total). -/
def importPublicationEntries : List Entry := [
  { machine := Machines.ImportPublication.importPublicationMachine
    source := "KanderFormal/Machines/ImportPublication.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ImportPublication.audited }
]

end KanderFormal.Registry

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.BoardImport

namespace KanderFormal.Registry

/-- Exhaustive `depth := 1` differential vectors over the full argument domain
for the stateless `boardimport` decision-table machine (184 vectors total). -/
def boardImportEntries : List Entry := [
  { machine := Machines.BoardImport.boardImportMachine
    source := "KanderFormal/Machines/BoardImport.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.BoardImport.audited }
]

end KanderFormal.Registry

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.RosterAssembly

namespace KanderFormal.Registry

def rosterAssemblyEntries : List Entry := [
  { machine := Machines.RosterAssembly.rosterAssemblyMachine, source := "KanderFormal/Machines/RosterAssembly.lean",
    vectors := { depth := 1, paramSets := [[("maxCount", 257)]], natDomain := [0, 1, 255, 256, 257] },
    theorems := Proofs.RosterAssembly.audited }]

end KanderFormal.Registry

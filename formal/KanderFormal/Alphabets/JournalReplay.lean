import KanderFormal.RegistryTypes
import KanderFormal.Proofs.JournalReplay

namespace KanderFormal.Registry

def journalReplayEntries : List Entry := [
  { machine := Machines.JournalReplay.journalReplayMachine, source := "KanderFormal/Machines/JournalReplay.lean",
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.JournalReplay.audited }]

end KanderFormal.Registry

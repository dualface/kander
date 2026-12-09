import KanderFormal.RegistryTypes
import KanderFormal.Proofs.JournalPrefix

namespace KanderFormal.Registry

def journalReplayEntries : List Entry := [
  { machine := Machines.JournalReplay.journalReplayMachine, source := "KanderFormal/Machines/JournalReplay.lean",
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.JournalReplay.audited ++ Proofs.JournalPrefix.audited }]

end KanderFormal.Registry

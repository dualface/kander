import KanderFormal.RegistryTypes
import KanderFormal.Proofs.JournalPaths

namespace KanderFormal.Registry

def journalReplayEntries : List Entry := [
  { machine := Machines.JournalReplay.journalReplayMachine, source := "KanderFormal/Machines/JournalReplay.lean",
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.JournalReplay.audited ++ Proofs.JournalPrefix.audited ++ Proofs.JournalPaths.audited }]

end KanderFormal.Registry

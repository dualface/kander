import KanderFormal.RegistryTypes
import KanderFormal.Proofs.BoardRecovery

namespace KanderFormal.Registry

open KanderFormal

def boardRecoveryEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"openSucceed", []⟩,
    ⟨"openFail", [t]⟩,
    ⟨"openFail", [f]⟩,
    ⟨"reopenPublish", [t]⟩,
    ⟨"reopenPublish", [f]⟩ ]

def journalRecoveryEntries : List Entry := [
  { machine := Machines.BoardRecovery.boardRecoveryMachine
    source := "KanderFormal/Machines/BoardRecovery.lean"
    vectors := { depth := 3, paramSets := [[]], natDomain := [], events := boardRecoveryEvents }
    theorems := Proofs.BoardRecovery.audited }
]

end KanderFormal.Registry

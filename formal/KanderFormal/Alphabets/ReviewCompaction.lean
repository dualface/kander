import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ReviewCompaction

namespace KanderFormal.Registry

open KanderFormal

def reviewCompactionEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"evalBase", [t, t, t, t, t, t]⟩,
    ⟨"evalBase", [f, t, t, t, t, t]⟩,
    ⟨"evalBase", [t, t, t, f, t, t]⟩,
    ⟨"evalBase", [t, t, t, t, t, f]⟩,
    ⟨"markSuccessorUnsettled", []⟩,
    ⟨"compact", [f]⟩,
    ⟨"compact", [t]⟩,
    ⟨"restartRound", []⟩ ]

def reviewCompactionEntries : List Entry := [
  { machine := Machines.ReviewCompaction.reviewCompactionMachine
    source := "KanderFormal/Machines/ReviewCompaction.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [], events := reviewCompactionEvents }
    theorems := Proofs.ReviewCompaction.audited }
]

end KanderFormal.Registry

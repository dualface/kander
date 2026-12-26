import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientTransport

namespace KanderFormal.Registry

def clientTransportEntries : List Entry := [
  { machine := Machines.ClientTransport.worktree
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Worktree.audited },
  { machine := Machines.ClientTransport.continuation
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Continuation.audited },
  { machine := Machines.ClientTransport.evidence
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Evidence.audited },
  { machine := Machines.ClientTransport.rebind
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Rebind.audited },
  { machine := Machines.ClientTransport.rename
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Rename.audited },
  { machine := Machines.ClientTransport.delivery
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Delivery.audited }
]

end KanderFormal.Registry

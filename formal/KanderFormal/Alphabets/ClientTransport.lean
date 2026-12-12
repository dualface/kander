import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientTransport

namespace KanderFormal.Registry

/-- The full Boolean alphabet at every nonterminal phase. Each is reached in
three steps or less, including observed via an existing ref, bound via an
unchanged binding, and deleting via an exact source ref. -/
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
  { machine := Machines.ClientTransport.delivery
    source := "KanderFormal/Machines/ClientTransport.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientTransport.Delivery.audited }
]

end KanderFormal.Registry

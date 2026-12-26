import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientLaunchRecovery

namespace KanderFormal.Registry

def clientLaunchReceiptEntries : List Entry := [
  { machine := Machines.ClientLaunchReceipt.receipt
    source := "KanderFormal/Machines/ClientLaunchReceipt.lean"
    vectors := { depth := 5, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientLaunchReceipt.audited },
  { machine := Machines.ClientLaunchReceipt.control
    source := "KanderFormal/Machines/ClientLaunchReceipt.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientLaunchRecovery.audited }]

end KanderFormal.Registry

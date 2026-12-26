import KanderFormal.RegistryTypes
import KanderFormal.Proofs.WithdrawalRetention
import KanderFormal.Proofs.Containment

namespace KanderFormal.Registry

def memberDeliveryEntries : List Entry := [
  { machine := Machines.Containment.containmentMachine, source := "KanderFormal/Machines/Containment.lean"
    vectors := { depth := 2, paramSets := [[]], natDomain := [] }, theorems := Proofs.Containment.audited },
  { machine := Machines.MemberDelivery.memberDeliveryMachine, source := "KanderFormal/Machines/MemberDelivery.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.MemberDelivery.audited ++ Proofs.WithdrawalRetention.audited }
]

end KanderFormal.Registry

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientPublicationRoute

namespace KanderFormal.Registry

def clientPublicationEntries : List Entry := [
  { machine := Machines.ClientPublicationRoute.publicationRoute
    source := "KanderFormal/Machines/ClientPublicationRoute.lean"
    vectors := { depth := 5, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ClientPublicationRoute.routeAudited },
  { machine := Machines.ClientPublicationRoute.checks
    source := "KanderFormal/Machines/ClientPublicationRoute.lean"
    vectors := { depth := 1, paramSets := [[("limit", 256)]], natDomain := [0, 1, 255, 256, 257] }
    theorems := Proofs.ClientPublicationRoute.checksAudited }]

end KanderFormal.Registry

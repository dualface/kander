import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientPublicationRoute

namespace KanderFormal.Registry

/-- Every authority outcome, including a coordinator holding a stale generation.
Longer confirmation chains are covered by the induction in the progress proof. -/
private def publicationEvents : List Event := [
  ⟨"single", [boolV true, boolV true, boolV false, boolV false]⟩,
  ⟨"single", [boolV false, boolV true, boolV true, boolV false]⟩,
  ⟨"single", [boolV false, boolV true, boolV false, boolV true]⟩,
  ⟨"single", [boolV false, boolV false, boolV true, boolV false]⟩,
  ⟨"replay", []⟩, ⟨"choose", [boolV true]⟩, ⟨"choose", [boolV false]⟩,
  ⟨"freeze", []⟩, ⟨"record", []⟩, ⟨"prepare", [boolV false]⟩, ⟨"prepare", [boolV true]⟩,
  ⟨"member", [boolV true]⟩, ⟨"member", [boolV false]⟩]

def clientPublicationEntries : List Entry := [
  { machine := Machines.ClientPublicationRoute.publicationRoute
    source := "KanderFormal/Machines/ClientPublicationRoute.lean"
    vectors := { depth := 5, paramSets := [[]], natDomain := [], events := publicationEvents }
    theorems := Proofs.ClientPublicationRoute.routeAudited },
  { machine := Machines.ClientPublicationRoute.checks
    source := "KanderFormal/Machines/ClientPublicationRoute.lean"
    vectors := { depth := 1, paramSets := [[("limit", 256)]], natDomain := [0, 1, 255, 256, 257] }
    theorems := Proofs.ClientPublicationRoute.checksAudited }]

end KanderFormal.Registry

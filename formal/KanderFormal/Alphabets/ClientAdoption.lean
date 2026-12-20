import KanderFormal.Gen.Vectors
import KanderFormal.Proofs.ClientAdoption

namespace KanderFormal.Registry

def adoptionTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  let identified : List Event := [⟨"identify", [t, t, t, f]⟩]
  let observed := identified ++ [⟨"observe", [f, t]⟩]
  let bare := observed ++ [⟨"inspectPane", [t, f, t, f]⟩]
  let known := observed ++ [⟨"inspectPane", [t, f, f, f]⟩]
  let marker := bare ++ [⟨"paneMarker", [t]⟩]
  let session := marker ++ [⟨"serverSession", []⟩]
  let localDone := session ++ [⟨"localCredential", []⟩]
  let checked := localDone ++ [⟨"recheck", []⟩]
  let events := Gen.alphabet Machines.ClientAdoption.clientAdoptionMachine []
  events.flatMap fun e =>
    let prefixes : List (List Event) := match e.name with
      | "observe" => [identified]
      | "withoutPane" | "inspectPane" => [observed]
      | "paneMarker" => [bare, known]
      | "serverSession" => [marker, observed ++ [⟨"inspectPane", [f, t, t, f]⟩]]
      | "localCredential" => [session, observed ++ [⟨"inspectPane", [f, t, f, t]⟩]]
      | "recheck" => [localDone, known ++ [⟨"paneMarker", [f]⟩]]
      | "serverAdopt" => [checked, observed ++ [⟨"inspectPane", [f, t, f, f]⟩], bare, session, localDone]
      | _ => []
    prefixes.map (· ++ [e])

def clientAdoptionEntries : List Entry := [
  { machine := Machines.ClientAdoption.clientAdoptionMachine
    source := "KanderFormal/Machines/ClientAdoption.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [], events := [], traces := adoptionTraces }
    theorems := Proofs.ClientAdoption.audited }
]

end KanderFormal.Registry

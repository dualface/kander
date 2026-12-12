import KanderFormal.Gen.Vectors
import KanderFormal.Proofs.ClientAdoption

namespace KanderFormal.Registry

/-- Explore every input at entry and every event from a successful prefix
for each non-initial source of a transition. Include all pane retry cuts. -/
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
  let held : List Event := [⟨"member", [t, f, f, f, f]⟩]
  let proven := held ++ [⟨"memberCredential", [t, t, f, t, t]⟩]
  let stopped := proven ++ [⟨"memberStop", [t]⟩]
  let prepared : List Event := [⟨"beginRecovery", [t, f, f, f, f]⟩]
  let frozen := prepared ++ [⟨"freeze", []⟩]
  let sent := frozen ++ [⟨"dispatch", []⟩]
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
      | "memberCredential" => [held]
      | "memberStop" => [proven]
      | "memberRevision" => [stopped]
      | "authority" => [held, stopped ++ [⟨"memberRevision", [t]⟩],
          [⟨"member", [t, f, f, t, f]⟩], [⟨"member", [f, f, f, f, f]⟩]]
      | "freeze" => [prepared, frozen]
      | "dispatch" => [prepared, frozen, sent ++ [⟨"outcome", [f, f]⟩],
          sent ++ [⟨"outcome", [t, f]⟩], sent ++ [⟨"outcome", [f, t]⟩]]
      | "outcome" => [sent]
      | _ => []
    prefixes.map (· ++ [e])

def clientAdoptionEntries : List Entry := [
  { machine := Machines.ClientAdoption.clientAdoptionMachine
    source := "KanderFormal/Machines/ClientAdoption.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [], events := [], traces := adoptionTraces }
    theorems := Proofs.ClientAdoption.audited }
]

end KanderFormal.Registry

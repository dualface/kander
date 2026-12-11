import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientGCRemoval

/-! Differential vector alphabet and registry entry for `ClientGCRemoval`
(`depth := 6`, 15 curated events, `15^6 = 11,390,625` steps). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 15-event alphabet for `ClientGCRemoval` at `depth := 6`: covers
the 5-step normal removal path to `isConverged = true` (plus step-6 terminal
queries/refusals), the 6-step `pruneRegistration` recovery path to
`removeRecord`, `pruneRegistration` failure into `pinned`, `unregisterDryRunCheck`
read-only pass on `prunable` vs refusal on `pinned`, stale-record drop when
`dir = present`, `branchMoved` preservation + intent/record convergence,
`DryRun` and unlocked refusals, and `preflightResume` valid vs damaged checks. -/
def clientGCRemovalEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"writeRecord", [t, f]⟩,
    ⟨"removeWorktreeDir", [t, t, f]⟩,
    ⟨"removeWorktreeDir", [f, t, f]⟩,
    ⟨"dropStaleRecord", [t, f]⟩,
    ⟨"dropStaleRecord", [t, t]⟩,
    ⟨"pruneRegistration", [t, f, t]⟩,
    ⟨"pruneRegistration", [t, f, f]⟩,
    ⟨"unregisterDryRunCheck", []⟩,
    ⟨"branchMoved", []⟩,
    ⟨"deleteBranch", [t, f]⟩,
    ⟨"deleteBranch", [f, f]⟩,
    ⟨"removeIntent", [t, f]⟩,
    ⟨"removeRecord", [t, f]⟩,
    ⟨"preflightResume", [t, t, t]⟩,
    ⟨"preflightResume", [f, t, t]⟩ ]

def clientGCRemovalEntries : List Entry := [
  { machine := Machines.ClientGCRemoval.clientGCRemovalMachine
    source := "KanderFormal/Machines/ClientGCRemoval.lean"
    vectors := { depth := 6, paramSets := [[]], natDomain := [], events := clientGCRemovalEvents }
    theorems := Proofs.ClientGCRemoval.audited }
]

end KanderFormal.Registry

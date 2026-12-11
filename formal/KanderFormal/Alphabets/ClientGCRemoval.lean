import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientGCRemoval

/-! Differential vector alphabet and registry entry for `ClientGCRemoval`
(`depth := 6`, 18 curated events covering all 14 machine events, plus targeted
multi-step traces covering the 11-step `pinned -> unlockRegistration ->
converge` sequence, restart observations, and `preflightResume` refusals). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 15-event alphabet for `ClientGCRemoval` at `depth := 6`: covers
the 5-step normal removal path to `isConverged = true` (plus step-6 terminal
queries/refusals), the 6-step `pruneRegistration` recovery path to
`removeRecord`, `pruneRegistration` failure into `pinned` and refusal from
`pinned`, `unlockRegistration` (`pinned -> prunable`), `unregisterDryRunCheck`
read-only pass on `prunable` vs refusal on `pinned`, stale-record drop when
`dir = present`, `branchMoved` preservation + intent/record convergence,
`DryRun` and unlocked refusals, and `preflightResume`. -/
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
    ⟨"observePinned", []⟩,
    ⟨"unlockRegistration", []⟩,
    ⟨"unregisterDryRunCheck", []⟩,
    ⟨"branchMoved", []⟩,
    ⟨"observeBranchGone", []⟩,
    ⟨"observeIntentGone", []⟩,
    ⟨"deleteBranch", [t, f]⟩,
    ⟨"deleteBranch", [f, f]⟩,
    ⟨"removeIntent", [t, f]⟩,
    ⟨"removeRecord", [t, f]⟩,
    ⟨"preflightResume", [t, t, t]⟩ ]

/-- Targeted differential traces beyond depth 6 covering `pinned` safe stall,
external `unlockRegistration` recovery to convergence, and `preflightResume`
refusals. -/
def clientGCRemovalTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  [ -- Pinned worktree refuses pruneRegistration, unregisterDryRunCheck, deleteBranch;
    -- after external unlockRegistration, prune -> branch -> intent -> record converges.
    [ ⟨"writeRecord", [t, f]⟩,
      ⟨"removeWorktreeDir", [f, t, f]⟩,
      ⟨"pruneRegistration", [t, f, f]⟩,
      ⟨"pruneRegistration", [t, f, t]⟩,
      ⟨"unregisterDryRunCheck", []⟩,
      ⟨"deleteBranch", [t, f]⟩,
      ⟨"unlockRegistration", []⟩,
      ⟨"pruneRegistration", [t, f, t]⟩,
      ⟨"deleteBranch", [t, f]⟩,
      ⟨"removeIntent", [t, f]⟩,
      ⟨"removeRecord", [t, f]⟩ ],
    -- Preflight refusals on damaged record / unlocked / missing repo.
    [ ⟨"writeRecord", [t, f]⟩,
      ⟨"preflightResume", [f, t, t]⟩,
      ⟨"preflightResume", [t, f, t]⟩,
      ⟨"removeWorktreeDir", [t, t, f]⟩,
      ⟨"preflightResume", [t, t, f]⟩ ],
    -- Restart observation path: observePinned refuses GC, unlockRegistration
    -- clears pin, observeBranchGone + observeIntentGone + removeRecord converge.
    [ ⟨"writeRecord", [t, f]⟩,
      ⟨"removeWorktreeDir", [f, t, f]⟩,
      ⟨"observePinned", []⟩,
      ⟨"pruneRegistration", [t, f, t]⟩,
      ⟨"unlockRegistration", []⟩,
      ⟨"pruneRegistration", [t, f, t]⟩,
      ⟨"observeBranchGone", []⟩,
      ⟨"observeIntentGone", []⟩,
      ⟨"removeRecord", [t, f]⟩ ] ]

def clientGCRemovalEntries : List Entry := [
  { machine := Machines.ClientGCRemoval.clientGCRemovalMachine
    source := "KanderFormal/Machines/ClientGCRemoval.lean"
    vectors := { depth := 6, paramSets := [[]], natDomain := [],
                 events := clientGCRemovalEvents, traces := clientGCRemovalTraces }
    theorems := Proofs.ClientGCRemoval.audited }
]

end KanderFormal.Registry

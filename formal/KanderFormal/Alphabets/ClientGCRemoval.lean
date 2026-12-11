import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientGCRemoval

/-! Differential vector alphabet and registry entry for `ClientGCRemoval`
(`depth := 6`, 19 curated events covering all 14 machine events including all
three post-prune observations `unregistered`, still-`prunable` transient prune
failure, and `pinned`, plus targeted multi-step traces). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 19-event alphabet for `ClientGCRemoval` at `depth := 6`: covers
the 5-step normal removal path to `isConverged = true` (plus step-6 terminal
queries/refusals), the 6-step `pruneRegistration` recovery path to
`removeRecord`, transient `pruneRegistration` failure staying `prunable` vs
locking into `pinned`, `observePinned`, `unlockRegistration`,
`unregisterDryRunCheck`, stale-record drop when `dir = present`, `branchMoved`,
`observeBranchGone`, `observeIntentGone`, `DryRun`/unlocked refusals, and
`preflightResume`. -/
def clientGCRemovalEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"writeRecord", [t, f]⟩,
    ⟨"removeWorktreeDir", [t, t, f]⟩,
    ⟨"removeWorktreeDir", [f, t, f]⟩,
    ⟨"dropStaleRecord", [t, f]⟩,
    ⟨"dropStaleRecord", [t, t]⟩,
    ⟨"pruneRegistration", [t, f, f, f]⟩,    -- prune succeeded -> unregistered
    ⟨"pruneRegistration", [t, f, t, t]⟩,    -- transient prune failure -> stays prunable
    ⟨"pruneRegistration", [t, f, t, f]⟩,    -- became locked -> pinned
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

/-- Targeted differential traces beyond depth 6 covering transient prune failure
staying `prunable` (no unlock needed), truly `pinned` safe stall + external
`unlockRegistration` convergence, `preflightResume` refusals, and restart
observations. -/
def clientGCRemovalTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  [ -- Transient git worktree prune failure keeps reg = prunable; DryRun passes
    -- read-only and retry succeeds without any unlockRegistration.
    [ ⟨"writeRecord", [t, f]⟩,
      ⟨"removeWorktreeDir", [f, t, f]⟩,
      ⟨"pruneRegistration", [t, f, t, t]⟩,
      ⟨"unregisterDryRunCheck", []⟩,
      ⟨"pruneRegistration", [t, f, f, f]⟩,
      ⟨"deleteBranch", [t, f]⟩,
      ⟨"removeIntent", [t, f]⟩,
      ⟨"removeRecord", [t, f]⟩ ],
    -- Truly pinned worktree refuses pruneRegistration, unregisterDryRunCheck,
    -- deleteBranch; after external unlockRegistration, prune -> converge.
    [ ⟨"writeRecord", [t, f]⟩,
      ⟨"removeWorktreeDir", [f, t, f]⟩,
      ⟨"pruneRegistration", [t, f, t, f]⟩,
      ⟨"pruneRegistration", [t, f, f, f]⟩,
      ⟨"unregisterDryRunCheck", []⟩,
      ⟨"deleteBranch", [t, f]⟩,
      ⟨"unlockRegistration", []⟩,
      ⟨"pruneRegistration", [t, f, f, f]⟩,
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
      ⟨"pruneRegistration", [t, f, f, f]⟩,
      ⟨"unlockRegistration", []⟩,
      ⟨"pruneRegistration", [t, f, f, f]⟩,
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

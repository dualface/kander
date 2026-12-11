import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ReviewCompaction

/-! Differential vector alphabets and registry entries for `ReviewCompaction`
(`depth := 6`, 12 curated events, `12^6 = 2,985,984` steps) and
`CompactionGuards` (`depth := 1`, exhaustive 44 input combinations). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 12-event alphabet for `ReviewCompaction` at `depth := 6`: covers
the 5-step main path through `checkLockAndTargets` to `isCompactedDone = true`,
step-6 terminal queries and `restartRound` crash-cut resumption, protective vs
normal condition failures (`isProtectiveOnly`), `markSuccessorUnsettled`, and
`txPending` / `dryRun` refusals. -/
def reviewCompactionEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"evalBase", [t, t, t, t, t, t]⟩,
    ⟨"evalBase", [f, t, t, t, t, t]⟩,
    ⟨"evalBase", [t, t, t, f, t, t]⟩,
    ⟨"markSuccessorUnsettled", []⟩,
    ⟨"checkLockAndTargets", [t, t]⟩,
    ⟨"checkLockAndTargets", [f, t]⟩,
    ⟨"writeReceipt", [f, f]⟩,
    ⟨"writeReceipt", [f, t]⟩,
    ⟨"writeReceipt", [t, f]⟩,
    ⟨"removeCopies", [t]⟩,
    ⟨"removeControl", [t]⟩,
    ⟨"restartRound", []⟩ ]

def reviewCompactionEntries : List Entry := [
  { machine := Machines.ReviewCompaction.reviewCompactionMachine
    source := "KanderFormal/Machines/ReviewCompaction.lean"
    vectors := { depth := 6, paramSets := [[]], natDomain := [], events := reviewCompactionEvents }
    theorems := Proofs.ReviewCompaction.audited },
  { machine := Machines.CompactionGuards.compactionGuardsMachine
    source := "KanderFormal/Machines/CompactionGuards.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ReviewCompaction.guardsAudited }
]

end KanderFormal.Registry

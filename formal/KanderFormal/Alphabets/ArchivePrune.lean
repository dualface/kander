import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ArchivePrune

/-! Differential vector alphabets and registry entries for `ArchivePrune`
(`depth := 7`, 11 curated events + targeted traces for uncompacted/rollback/txPending
paths) and `ArchivePruneGuards` (`depth := 1`, exhaustive 76 input combinations). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 11-event alphabet for `ArchivePrune` at `depth := 7` (`11^7 = 19,487,171`
steps): covers BOTH compacted (`writePruneReceipt(false, true)`) and uncompacted
(`writePruneReceipt(false, false)`) runs through all real on-disk cuts
(`writePruneReceipt -> backupReceipt -> removePrimaryReceipt -> removeCopies ->
removeRun -> removeBackupAfterRun -> clearIntent`), dual `(primary, backup)`,
`(copies=false, run=true, backup)`, orphan backup `(run=false, backup)`, and
`markStuckReplan -> restorePrimary -> removeBackupForKept` rollback. -/
def archivePruneEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"writePruneReceipt", [f, t]⟩,
    ⟨"writePruneReceipt", [f, f]⟩,
    ⟨"backupReceipt", [t]⟩,
    ⟨"removePrimaryReceipt", [t]⟩,
    ⟨"markStuckReplan", []⟩,
    ⟨"restorePrimary", [t]⟩,
    ⟨"removeBackupForKept", [t]⟩,
    ⟨"removeCopies", [t]⟩,
    ⟨"removeRun", [t]⟩,
    ⟨"removeBackupAfterRun", [t]⟩,
    ⟨"clearIntent", []⟩ ]

/-- Targeted differential traces covering `txPending = true` refusal, failed
backup/receipt/copy/run steps, and rollback/replan convergence. -/
def archivePruneTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  [ -- txPending refuses writePruneReceipt; clearing txPending then completes uncompacted run.
    [ ⟨"writePruneReceipt", [t, t]⟩,
      ⟨"writePruneReceipt", [t, f]⟩,
      ⟨"writePruneReceipt", [f, f]⟩,
      ⟨"removeCopies", [t]⟩,
      ⟨"removeRun", [t]⟩,
      ⟨"clearIntent", []⟩ ],
    -- Compacted run fails removePrimaryReceipt -> stays stuck -> restores/clears backup -> refuses clearIntent.
    [ ⟨"writePruneReceipt", [f, t]⟩,
      ⟨"backupReceipt", [t]⟩,
      ⟨"removePrimaryReceipt", [f]⟩,
      ⟨"removeBackupForKept", [t]⟩,
      ⟨"clearIntent", []⟩ ],
    -- Compacted run fails removeCopies -> refuses removeRun -> marks stuck -> restores primary -> removes backup -> keeps intent.
    [ ⟨"writePruneReceipt", [f, t]⟩,
      ⟨"backupReceipt", [t]⟩,
      ⟨"removePrimaryReceipt", [t]⟩,
      ⟨"removeCopies", [f]⟩,
      ⟨"removeRun", [t]⟩,
      ⟨"markStuckReplan", []⟩,
      ⟨"restorePrimary", [t]⟩,
      ⟨"removeBackupForKept", [t]⟩,
      ⟨"clearIntent", []⟩ ] ]

def archivePruneEntries : List Entry := [
  { machine := Machines.ArchivePrune.archivePruneMachine
    source := "KanderFormal/Machines/ArchivePrune.lean"
    vectors := { depth := 7, paramSets := [[]], natDomain := [],
                 events := archivePruneEvents, traces := archivePruneTraces }
    theorems := Proofs.ArchivePrune.audited },
  { machine := Machines.ArchivePruneGuards.archivePruneGuardsMachine
    source := "KanderFormal/Machines/ArchivePruneGuards.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ArchivePrune.guardsAudited }
]

end KanderFormal.Registry

import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ArchivePrune

/-! Differential vector alphabets and registry entries for `ArchivePrune`
(`depth := 7`, 11 curated events, `11^7 = 19,487,171` steps) and
`ArchivePruneGuards` (`depth := 1`, exhaustive 76 input combinations). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 11-event alphabet for `ArchivePrune` at `depth := 7`: covers the
complete 7-step on-disk cut sequence (`writePruneReceipt -> backupReceipt ->
removePrimaryReceipt -> removeCopies -> removeRun -> removeBackupAfterRun ->
clearIntent`), the `txPending = true` refusal, the dual `(primary, backup)`
cut, the `(copies=false, run=true, backup)` cut, the orphan-backup
`(run=false, backup)` cut, and the mid-round rollback path
(`markStuckReplan -> restorePrimary -> removeBackupForKept -> clearIntent`
refusal). -/
def archivePruneEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"writePruneReceipt", [f]⟩,
    ⟨"writePruneReceipt", [t]⟩,
    ⟨"backupReceipt", [t]⟩,
    ⟨"removePrimaryReceipt", [t]⟩,
    ⟨"markStuckReplan", []⟩,
    ⟨"restorePrimary", [t]⟩,
    ⟨"removeBackupForKept", [t]⟩,
    ⟨"removeCopies", [t]⟩,
    ⟨"removeRun", [t]⟩,
    ⟨"removeBackupAfterRun", [t]⟩,
    ⟨"clearIntent", []⟩ ]

def archivePruneEntries : List Entry := [
  { machine := Machines.ArchivePrune.archivePruneMachine
    source := "KanderFormal/Machines/ArchivePrune.lean"
    vectors := { depth := 7, paramSets := [[]], natDomain := [], events := archivePruneEvents }
    theorems := Proofs.ArchivePrune.audited },
  { machine := Machines.ArchivePruneGuards.archivePruneGuardsMachine
    source := "KanderFormal/Machines/ArchivePruneGuards.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ArchivePrune.guardsAudited }
]

end KanderFormal.Registry

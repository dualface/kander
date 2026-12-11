import KanderFormal.RegistryTypes
import KanderFormal.Proofs.JournalPartition
import KanderFormal.Proofs.JournalDecode
import KanderFormal.Proofs.FormMigration
import KanderFormal.Proofs.BoardRecovery
import KanderFormal.Proofs.ImportLeasePause

/-! Aggregated vector alphabets and registry entries for the 5 journal
partitioning, form migration, and startup lease recovery machines:
- `JournalPartition` (stateful, `depth := 5`, 16 events)
- `JournalDecode` (stateless decision table, `depth := 1`, exhaustive 100 rows)
- `FormMigration` (stateless decision table, `depth := 1`, exhaustive 142 rows)
- `BoardRecovery` (stateful, `depth := 5`, 22 events)
- `ImportLeasePause` (stateless decision table, `depth := 1`, exhaustive 132 rows) -/
namespace KanderFormal.Registry

open KanderFormal

/-- Vector alphabet for `journalpartition` (16 events, `depth := 5`,
`16^5 = 1,048,576` steps): covers all 7 partition slots (including `pruned`),
`stagedMigration` pinning, both branches of `partitionWindowAllowed`, invalid
name and invalid decoded record refusals in `requirePublished`, and all `prune`
protection/refusal paths. -/
def journalPartitionEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"prepare", [f]⟩,
    ⟨"prepare", [t]⟩,
    ⟨"stageMigration", []⟩,
    ⟨"clearMigration", []⟩,
    ⟨"markCommitted", []⟩,
    ⟨"finishCommitRename", []⟩,
    ⟨"partitionWindowAllowed", [f, t]⟩,
    ⟨"partitionWindowAllowed", [t, t]⟩,
    ⟨"partitionWindowAllowed", [f, f]⟩,
    ⟨"partitionMove", []⟩,
    ⟨"requirePublished", [t, t]⟩,
    ⟨"requirePublished", [f, t]⟩,
    ⟨"requirePublished", [t, f]⟩,
    ⟨"prune", [t, f]⟩,
    ⟨"prune", [t, t]⟩,
    ⟨"prune", [f, f]⟩ ]

/-- Vector alphabet for `boardrecovery` (22 events, `depth := 5`): reaches
`confirmRecoveryLeases`, `finishIndexRebuild`, `handOff` backoff refusal,
`fullImportReconciled` (`ready && recoverySettle` and `ready && !leasesSettled`),
`Unpartitioned` settlement skip, all `workerExit` early-exit conditions,
`openFail` (both offline target and normal isolation), `reopenPublish` (both
normal and closing discard), and `startWorker` (both normal and closing refusal). -/
def boardRecoveryEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"openSucceed", []⟩,
    ⟨"openFail", [t]⟩,
    ⟨"openFail", [f]⟩,
    ⟨"reopenPublish", [t]⟩,
    ⟨"reopenPublish", [f]⟩,
    ⟨"faultPrepared", [t]⟩,
    ⟨"faultPrepared", [f]⟩,
    ⟨"faultUnpartitioned", []⟩,
    ⟨"handOff", []⟩,
    ⟨"startWorker", [f]⟩,
    ⟨"startWorker", [t]⟩,
    ⟨"replayStep", [t, f, f, f]⟩,
    ⟨"replayStep", [t, t, f, f]⟩,
    ⟨"replayStep", [t, f, f, t]⟩,
    ⟨"replayStep", [f, f, t, f]⟩,
    ⟨"fullImportReconciled", []⟩,
    ⟨"settleClaims", []⟩,
    ⟨"confirmRecoveryLeases", []⟩,
    ⟨"finishIndexRebuild", []⟩,
    ⟨"markImportBroken", []⟩,
    ⟨"workerExit", [f]⟩,
    ⟨"workerExit", [t]⟩ ]

def journalRecoveryEntries : List Entry := [
  { machine := Machines.JournalPartition.journalPartitionMachine
    source := "KanderFormal/Machines/JournalPartition.lean"
    vectors := { depth := 5, paramSets := [[]], natDomain := [], events := journalPartitionEvents }
    theorems := Proofs.JournalPartition.audited },
  { machine := Machines.JournalDecode.journalDecodeMachine
    source := "KanderFormal/Machines/JournalDecode.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.JournalDecode.audited },
  { machine := Machines.FormMigration.formMigrationMachine
    source := "KanderFormal/Machines/FormMigration.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.FormMigration.audited },
  { machine := Machines.BoardRecovery.boardRecoveryMachine
    source := "KanderFormal/Machines/BoardRecovery.lean"
    vectors := { depth := 5, paramSets := [[]], natDomain := [], events := boardRecoveryEvents }
    theorems := Proofs.BoardRecovery.audited },
  { machine := Machines.ImportLeasePause.importLeasePauseMachine
    source := "KanderFormal/Machines/ImportLeasePause.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ImportLeasePause.audited }
]

end KanderFormal.Registry

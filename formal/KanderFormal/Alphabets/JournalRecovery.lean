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
- `BoardRecovery` (stateful, `depth := 5`, 22 events + 6 Lean-generated targeted multi-step traces)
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

/-- Vector alphabet for `boardrecovery` (22 events, `depth := 5`): covers all 14
events and all boolean branches including normal isolation (`openFail(false)`),
offline fail-fast (`openFail(true)`), partial `Prepared` replay
(`replayStep(t,t,f,f)`), two-tier `Unpartitioned` (`replayStep(t,f,f,t)`),
`fullImportReconciled`, `settleClaims`, `confirmRecoveryLeases`,
`finishIndexRebuild`, `handOff` backoff refusal, `startWorker`, `reopenPublish`,
and `workerExit`. -/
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

/-- Targeted multi-step differential traces evaluated by Lean into
`internal/statemachine/boardrecovery/testdata/traces.jsonl` (verified byte for
byte by `scripts/formal-check.sh`) to cover 6-to-9-step recovery paths beyond
the BFS `depth := 5` horizon while keeping all 22 events in `vectors.jsonl`. -/
def boardRecoveryTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  [ -- Trace 0 (6 steps): Prepared replay -> settleClaims -> confirmRecoveryLeases -> finishIndexRebuild.
    [ ⟨"openSucceed", []⟩,
      ⟨"faultPrepared", [t]⟩,
      ⟨"replayStep", [t, f, f, f]⟩,
      ⟨"settleClaims", []⟩,
      ⟨"confirmRecoveryLeases", []⟩,
      ⟨"finishIndexRebuild", []⟩ ],
    -- Trace 1 (9 steps): FullImportReconciled ready-compat path -> settleClaims ->
    -- workerExit(false) refused & finishIndexRebuild refused (leasesReady=false) ->
    -- confirmRecoveryLeases -> finishIndexRebuild.
    [ ⟨"openSucceed", []⟩,
      ⟨"faultPrepared", [t]⟩,
      ⟨"replayStep", [t, f, f, f]⟩,
      ⟨"fullImportReconciled", []⟩,
      ⟨"settleClaims", []⟩,
      ⟨"workerExit", [f]⟩,
      ⟨"finishIndexRebuild", []⟩,
      ⟨"confirmRecoveryLeases", []⟩,
      ⟨"finishIndexRebuild", []⟩ ],
    -- Trace 2 (8 steps): Partial Prepared replay (keeps prepared=true & recoverySettle=true) ->
    -- two-tier Prepared-to-Unpartitioned -> settleClaims -> Unpartitioned clear ->
    -- confirmRecoveryLeases -> finishIndexRebuild.
    [ ⟨"openSucceed", []⟩,
      ⟨"faultPrepared", [t]⟩,
      ⟨"replayStep", [t, t, f, f]⟩,
      ⟨"replayStep", [t, f, f, t]⟩,
      ⟨"settleClaims", []⟩,
      ⟨"replayStep", [f, f, t, f]⟩,
      ⟨"confirmRecoveryLeases", []⟩,
      ⟨"finishIndexRebuild", []⟩ ],
    -- Trace 3 (3 steps): Normal startup isolation openFail(false) -> reopenPublish(false) -> openFail(true) refused.
    [ ⟨"openFail", [f]⟩,
      ⟨"reopenPublish", [f]⟩,
      ⟨"openFail", [t]⟩ ],
    -- Trace 4 (6 steps): PMQA-013 closing early exit from ready && !recoverySettle && !leasesSettled.
    [ ⟨"openSucceed", []⟩,
      ⟨"faultPrepared", [t]⟩,
      ⟨"replayStep", [t, f, f, f]⟩,
      ⟨"fullImportReconciled", []⟩,
      ⟨"settleClaims", []⟩,
      ⟨"workerExit", [t]⟩ ],
    -- Trace 5 (7 steps): Import broken from ready && !recoverySettle && !leasesSettled -> workerExit(false) accepted.
    [ ⟨"openSucceed", []⟩,
      ⟨"faultPrepared", [t]⟩,
      ⟨"replayStep", [t, f, f, f]⟩,
      ⟨"fullImportReconciled", []⟩,
      ⟨"settleClaims", []⟩,
      ⟨"markImportBroken", []⟩,
      ⟨"workerExit", [f]⟩ ] ]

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
    vectors := { depth := 5, paramSets := [[]], natDomain := [],
                 events := boardRecoveryEvents, traces := boardRecoveryTraces }
    theorems := Proofs.BoardRecovery.audited },
  { machine := Machines.ImportLeasePause.importLeasePauseMachine
    source := "KanderFormal/Machines/ImportLeasePause.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ImportLeasePause.audited }
]

end KanderFormal.Registry

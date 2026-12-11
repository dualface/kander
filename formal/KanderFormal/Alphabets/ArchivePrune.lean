import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ArchivePrune
import KanderFormal.Proofs.ArchivePruneComposition
import KanderFormal.Proofs.ArchivePruneRecovery

/-! Differential vector alphabets and registry entries for `ArchivePrune`
(`depth := 7`, 12 curated events + 5 targeted traces for referenced-predecessor
refusal/order/rollback, uncompacted, and txPending paths) and
`ArchivePruneGuards` (`depth := 1`, exhaustive 76 input combinations). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 12-event alphabet for `ArchivePrune` at `depth := 7`: covers BOTH
compacted (`hasReceipt = true`) and uncompacted referenced
(`hasReceipt = false, hasLiveReferrer = true`) runs through all real on-disk
cuts (`writePruneReceipt -> backupReceipt -> removePrimaryReceipt ->
removeCopies -> clearReferrer -> removeRun(false, true) ->
removeBackupAfterRun -> clearIntent`), live-referrer refusal (`blockedByReferrer`),
dual `(primary, backup)`, `(copies=false, run=true, backup)`, orphan backup
`(run=false, backup)`, and `markStuckReplan -> restorePrimary ->
removeBackupForKept` rollback. Compacted referenced 8-step paths and
`removeRun(true, true)` payload refusals are additionally verified by
`archivePruneTraces`. -/
def archivePruneEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ ⟨"writePruneReceipt", [f, t, f]⟩,
    ⟨"writePruneReceipt", [f, f, t]⟩,
    ⟨"backupReceipt", [t]⟩,
    ⟨"removePrimaryReceipt", [t]⟩,
    ⟨"markStuckReplan", []⟩,
    ⟨"restorePrimary", [t]⟩,
    ⟨"removeBackupForKept", [t]⟩,
    ⟨"removeCopies", [t]⟩,
    ⟨"clearReferrer", []⟩,
    ⟨"removeRun", [f, t]⟩,
    ⟨"removeBackupAfterRun", [t]⟩,
    ⟨"clearIntent", []⟩ ]

/-- Targeted differential traces covering `txPending = true` refusal, live
referrer refusal (`removeRun` rejected while `hasLiveReferrer = true` or
fresh observation `argLiveRef = true`), successor-first `clearReferrer`
convergence on compacted referenced runs, successor-failure replan rollback,
and failed backup/receipt/copy steps. -/
def archivePruneTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  [ -- txPending refuses writePruneReceipt; clearing txPending then completes uncompacted run (refusing argLiveRef=true).
    [ ⟨"writePruneReceipt", [t, t, f]⟩,
      ⟨"writePruneReceipt", [t, f, t]⟩,
      ⟨"writePruneReceipt", [f, f, f]⟩,
      ⟨"removeCopies", [t]⟩,
      ⟨"removeRun", [t, t]⟩,
      ⟨"removeRun", [f, t]⟩,
      ⟨"clearIntent", []⟩ ],
    -- Referenced compacted predecessor (8-step happy path + both removeRun refusals):
    -- removeRun refused while hasLiveReferrer=true, then clearReferrer allows removeRun -> removeBackupAfterRun -> clearIntent.
    [ ⟨"writePruneReceipt", [f, t, t]⟩,
      ⟨"backupReceipt", [t]⟩,
      ⟨"removePrimaryReceipt", [t]⟩,
      ⟨"removeCopies", [t]⟩,
      ⟨"removeRun", [t, t]⟩,
      ⟨"removeRun", [f, t]⟩,
      ⟨"clearReferrer", []⟩,
      ⟨"removeRun", [t, t]⟩,
      ⟨"removeRun", [f, t]⟩,
      ⟨"removeBackupAfterRun", [t]⟩,
      ⟨"clearIntent", []⟩ ],
    -- Referenced compacted predecessor when successor fails: removeRun refused,
    -- then markStuckReplan -> restorePrimary -> removeBackupForKept keeps run+primary and refuses clearIntent.
    [ ⟨"writePruneReceipt", [f, t, t]⟩,
      ⟨"backupReceipt", [t]⟩,
      ⟨"removePrimaryReceipt", [t]⟩,
      ⟨"removeCopies", [t]⟩,
      ⟨"removeRun", [t, t]⟩,
      ⟨"markStuckReplan", []⟩,
      ⟨"restorePrimary", [t]⟩,
      ⟨"removeBackupForKept", [t]⟩,
      ⟨"clearIntent", []⟩ ],
    -- Compacted run fails removePrimaryReceipt -> stays stuck -> clears backup -> refuses clearIntent.
    [ ⟨"writePruneReceipt", [f, t, f]⟩,
      ⟨"backupReceipt", [t]⟩,
      ⟨"removePrimaryReceipt", [f]⟩,
      ⟨"removeBackupForKept", [t]⟩,
      ⟨"clearIntent", []⟩ ],
    -- Compacted run fails removeCopies -> refuses removeRun -> marks stuck -> restores primary -> keeps intent.
    [ ⟨"writePruneReceipt", [f, t, f]⟩,
      ⟨"backupReceipt", [t]⟩,
      ⟨"removePrimaryReceipt", [t]⟩,
      ⟨"removeCopies", [f]⟩,
      ⟨"removeRun", [f, t]⟩,
      ⟨"markStuckReplan", []⟩,
      ⟨"restorePrimary", [t]⟩,
      ⟨"removeBackupForKept", [t]⟩,
      ⟨"clearIntent", []⟩ ] ]

def archivePruneEntries : List Entry := [
  { machine := Machines.ArchivePrune.archivePruneMachine
    source := "KanderFormal/Machines/ArchivePrune.lean"
    vectors := { depth := 7, paramSets := [[]], natDomain := [],
                 events := archivePruneEvents, traces := archivePruneTraces }
    theorems := Proofs.ArchivePrune.audited ++ Proofs.ArchivePruneComposition.audited ++ Proofs.ArchivePruneRecovery.audited },
  { machine := Machines.ArchivePruneGuards.archivePruneGuardsMachine
    source := "KanderFormal/Machines/ArchivePruneGuards.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }
    theorems := Proofs.ArchivePrune.guardsAudited }
]

end KanderFormal.Registry

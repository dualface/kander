# Archive Pruning, Review Compaction, and GC Crash-Recovery Formal Verification

This companion document details the six M14 state machines (`archiveprune`, `archivepruneguards`, `reviewcompaction`, `compactionguards`, `servergcreceipt`, and `clientgcremoval`) referenced from the [formal verification inventory](formal-verification.md#v2-state-machine-inventory) and registered through the single aggregate module `formal/KanderFormal/Alphabets/PruneCompactionGC.lean`.

## Overview and Differential Vector Bounds

| Machine | Definition & Proof | Alphabet & Vector Bounds | Generated Package & Shell |
| --- | --- | --- | --- |
| `archiveprune` | `Machines/ArchivePrune.lean`, `Proofs/ArchivePrune.lean` | `Alphabets/ArchivePrune.lean`: stateful, `depth = 7`, 11 curated events (`154` state-event rows, `68,329` bytes) | `internal/statemachine/archiveprune`; `internal/board/{prune.go,prune_kernel.go}` |
| `archivepruneguards` | `Machines/ArchivePruneGuards.lean`, `Proofs/ArchivePrune.lean` | `Alphabets/ArchivePrune.lean`: stateless (`params := []`), `depth = 1`, 100% exhaustive domain (`76` rows, `31,416` bytes: `64` `settleBackupEntry` + `4` `stuckReadGate` + `8` `groupControlGate`) | `internal/statemachine/archivepruneguards`; `internal/board/{prune.go,prune_kernel.go}` |
| `reviewcompaction` | `Machines/ReviewCompaction.lean`, `Proofs/ReviewCompaction.lean` | `Alphabets/ReviewCompaction.lean`: stateful, `depth = 6`, 12 curated events (`204` state-event rows, `153,303` bytes) | `internal/statemachine/reviewcompaction`; `internal/board/{compaction.go,compaction_kernel.go}` & `internal/server/gc.go` (`CompactionSkippedProtectiveOnly`) |
| `compactionguards` | `Machines/CompactionGuards.lean`, `Proofs/ReviewCompaction.lean` | `Alphabets/ReviewCompaction.lean`: stateless (`params := []`), `depth = 1`, 100% exhaustive domain (`44` rows, `12,623` bytes: `8` `readReceiptFallback` + `32` `validateReceipt` + `4` `compactionPreflight`) | `internal/statemachine/compactionguards`; `internal/board/{compaction.go,compaction_receipt.go,compaction_kernel.go}` |
| `servergcreceipt` | `Machines/ServerGCReceipt.lean`, `Proofs/ServerGCReceipt.lean` | `Alphabets/ServerGCReceipt.lean`: stateful, `depth = 4`, 34 curated events (`1,156` state-event rows, `495,885` bytes) | `internal/statemachine/servergcreceipt`; `internal/server/{gc.go,gc_kernel.go}` |
| `clientgcremoval` | `Machines/ClientGCRemoval.lean`, `Proofs/ClientGCRemoval.lean` | `Alphabets/ClientGCRemoval.lean`: stateful, `depth = 6`, 15 curated events (`225` state-event rows, `76,283` bytes) | `internal/statemachine/clientgcremoval`; `internal/remote/{gc_removal.go,gc_removal_kernel.go}` |

**Why `archivepruneguards` and `compactionguards` use `depth = 1`:** both machines are pure stateless decision tables (`params := []`) whose guards and outputs depend only on event arguments (`SettleBackupEntry`, `StuckReadGate`, `GroupControlGate`; `ReadReceiptFallback`, `ValidateReceipt`, `CompactionPreflight`). Every single input combination of their entire unpruned event domains (`76` rows and `44` rows respectively) is evaluated at `depth = 1`, achieving 100% domain coverage without event pruning.

## Archive Pruning (`archiveprune` & `archivepruneguards`)

`archiveprune` models one planned archived review run across every real on-disk cut: `writePruneReceipt(txPending)` → `backupReceipt(ok)` → `removePrimaryReceipt(ok)` → (`markStuckReplan` → `restorePrimary(ok)` → `removeBackupForKept(ok)` on failure) / (`removeCopies(ok)` → `removeRun(ok)` → `removeBackupAfterRun(ok)` → `clearIntent`). Queries: `receiptReadable`, `isOrphanBackup`, `canClearIntent`, `isConverged`.

`archivepruneguards` governs `settleCompactionBackups` (`settleBackupEntry`, classifying regular files, non-regular entries, symlinks with valid or invalid run IDs, and orphan backups; queries `blocksClearIntent` and `keepsRunStuck`), the unreadable-`stuck` zero-write abort gate (`stuckReadGate`), and reserved control-group exemption (`groupControlGate`, exempting all `00000000-*` groups including `00000000-residual-group`, alongside `residualledger.PruneGroupEligible` and `completionevidence`).

- **Audited theorems (`Proofs/ArchivePrune.lean`, 11 + 9 = 20 audited theorems):** `wellTyped`, `init`, `step_inv`, `reachable_inv`, `surviving_run_never_loses_receipt`, `deletion_requires_prune_receipt`, `failed_round_keeps_intent`, `txPending_refuses_writePruneReceipt`, `arbitrary_cut_restart_converges`, `witness_full_prune_reaches_converged`, `witness_rollback_restores_primary_and_keeps_intent`; guards: `guards_wellTyped`, `guards_init`, `guards_step_inv`, `guards_reachable_inv`, `settleBackupEntry_spec`, `invalid_link_blocks_clear_intent`, `non_regular_valid_backup_never_removed`, `unreadable_stuck_aborts_before_write`, `reserved_control_group_exempt`.
- **Tests:** `internal/board/archive_prune_kernel_test.go`, `prune_test.go`, `prune_backup_link_test.go`, `prune_backup_unix_test.go`.

## Review Run Compaction (`reviewcompaction` & `compactionguards`)

`reviewcompaction` models all nine `CompactionCondition`s (`1..9`), successor-unsettled propagation (`markSuccessorUnsettled`), execution-lock and target validation (`checkLockAndTargets`), the nine-condition `writeReceipt(txPending, dryRun)` barrier, the three-cut deletion sequence (`writeReceipt` → `removeCopies` → `removeControl`), and crash-cut resumption (`restartRound`). Queries: `allNineHold`, `isProtectiveOnly` (exact `{1, 2, 3, 7, 9}` protective-only subset exported to `internal/server/gc.go` via `board.CompactionSkippedProtectiveOnly`), and `isCompactedDone`.

`compactionguards` governs `OlderThan > 0` and `RequireNoPendingOperations[NoWait]` preflight (`compactionPreflight`), primary-vs-backup receipt lookup (`readReceiptFallback`, guaranteeing a primary read error returns `errorNoFallback` and never falls back to `compaction-backups/`; queries `usedBackup`, `fallbackBlocked`), and schema/run/sorted/member-set/file receipt validation (`validateReceipt`).

- **Audited theorems (`Proofs/ReviewCompaction.lean`, 13 + 8 = 21 audited theorems):** `wellTyped`, `init`, `step_inv`, `reachable_inv`, `no_removal_without_receipt`, `control_after_copies`, `all_nine_conditions_required_before_write_receipt`, `dryRun_never_mutates`, `protective_subset_exact`, `arbitrary_cut_restart_converges`, `witness_5step_compaction_done`, `predecessor_closure_fixedpoint_complete` (arbitrary finite predecessor graph `Fin N` fixpoint completeness and termination in `≤ N` rounds), `successor_lock_chain_coverage`; guards: `guards_wellTyped`, `guards_init`, `guards_step_inv`, `guards_reachable_inv`, `readReceiptFallback_spec`, `primary_read_error_never_falls_back`, `validateReceipt_member_binding`, `compactionPreflight_spec`.
- **Tests:** `internal/board/review_compaction_kernel_test.go`, `compaction_test.go`, `compaction_fix_test.go`, `compaction_unix_test.go`.

## Server GC Idempotency Receipt Expiration & Shard Recovery (`servergcreceipt`)

`servergcreceipt` models receipt eligibility (`checkDue` across all 5 operation categories `liveness`, `groupRelease`, `taskRefusedTerminal`, `taskOther`, `unbound` and 6 target statuses), pre-guards (`importPending`, `txPending`, `dryRun`), batch intent staging/removal/settlement (`stageIntent`, `removeInBatch`, `settleBatch`), external mutation (`externalReplace`, `externalUnreadable`), shard crash recovery (`resumeShardMember`), and invalid intent member pruning (`dropInvalidIntentMember`). Queries: `handsOffToScan`, `canCountSettled`, `intentPreserved`, `isConverged`.

In `internal/server/gc_kernel.go`, `receiptDueWithKernel` probes `CheckDue` with `TargetStatusUnknown` and the permissive target (`TargetStatusGroupEnded` for `groupRelease`, `TargetStatusArchived` otherwise): whenever both probes agree, `checkDue_short_circuit_sound` guarantees the decision is independent of board state, so `facts.scan()` is never called on `!done`, zero `CreatedAt`, liveness receipts, `age < olderThan`, empty-group or non-200 `group-release:`, or unbound operations. During shard recovery, both hash-changed/damaged files and `!due` members settle without marking `decided` (`handsOffToScan = true`) so the following scan re-evaluates them; `project.Receipts.Settled` increments only when `canCountSettled = true` (after `settleReceiptIntent` succeeds on real runs, or on `DryRun` planning); and `LockBusy` stops the shard immediately while preserving the current member and remaining suffix in `control/gc-receipts.json`.

- **Audited theorems (`Proofs/ServerGCReceipt.lean`, 14 audited theorems):** `wellTyped`, `init`, `step_inv`, `reachable_inv`, `checkDue_complete_spec`, `checkDue_short_circuit_sound`, `hash_changed_and_not_due_both_hand_off_to_scan`, `settle_count_requires_intent_rewrite`, `pending_or_import_or_dryRun_never_mutates`, `never_deletes_inuse_pending_or_replaced_receipt`, `shard_lockBusy_preserves_suffix`, `arbitrary_cut_restart_converges`, `witness_hash_change_hands_off_to_scan`, `witness_not_due_handoff_and_rewrite_failure`.
- **Tests:** `internal/server/server_gc_receipt_kernel_test.go`, `gc_test.go`, `gc_intent_test.go`, `gc_fix_test.go`, `gc_group_release_test.go`, `gc_lock_test.go`.

## Client GC Worktree Removal & Power-Loss Recovery (`clientgcremoval`)

`clientgcremoval` models the persistent `gc-removals/<task>/g<gen>.json` recovery protocol across `writeRecord`, `removeWorktreeDir`, `dropStaleRecord`, `pruneRegistration`, `unregisterDryRunCheck`, `branchMoved`, `deleteBranch`, `removeIntent`, `removeRecord`, and `preflightResume`. Queries: `dryRunUnregisterAllows`, `canFinishRemoval`, `isConverged`.

On `dir = present`, `resumeRemoval` drops the stale removal record without inspecting `rev-parse` and without touching the task branch or `worktree-intents/`. On `dir = gone`, a real run requires Git to stop registering the worktree (`pruneRegistration` → `unregistered`), whereas `DryRun` allows `prunable` registrations read-only (`dryRunUnregisterAllows = true`) and refuses `pinned` registrations (`dryRunUnregisterAllows = false`). A moved branch (`branchMoved`) is preserved and reported while `worktree-intents/` and `gc-removals/` still settle in strict `intent` → `record` order.

- **Audited theorems (`Proofs/ClientGCRemoval.lean`, 13 audited theorems):** `wellTyped`, `init`, `step_inv`, `reachable_inv`, `moved_branch_never_deleted`, `branch_and_intent_require_unregistered_gone_dir`, `record_removed_after_intent`, `dryRun_unregister_allows_prunable_readonly`, `stale_record_dropped_without_touching_branch_or_intent`, `dryRun_and_unlocked_never_mutate`, `arbitrary_cut_restart_converges`, `witness_normal_5step_converges`, `witness_pruneRegistration_moved_branch_6step_converges`.
- **Tests:** `internal/remote/client_gc_removal_kernel_test.go`, `gc_removal_test.go`, `gc_worktree_test.go`, `gc_fix_test.go`.

## External TCB Assumptions

All six machines rely on:

1. **Formal toolchain:** the Lean 4 kernel and its three standard axioms (`propext`, `Classical.choice`, `Quot.sound`); generator differential compensation at the registered bounds above and SHA-256 source-digest checks (`scripts/formal-check.sh`).
2. **Locks and concurrency:** exclusive board and run-execution locks (`board.lock`, `review-run-<id>.lock`, `journal.lock`), server maintenance/project locks (`p.maintenance`, `p.mu`), and client per-generation worktree locks (`worktree-<exec>.lock`).
3. **Filesystem and Git atomicity:** atomic same-volume temp-file replacements (`fs.WriteTextAtomic`, `writeJSON`), no-follow regular-file/directory inspection (`fs.OpenRegularFileIfExists`, `fs.ListDirectoryWithLinks`), SHA-256 receipt content hashing (`contentHash`), monotonic system clocks, accurate Git `worktree` / `for-each-ref` / `update-ref -d <ref> <tip>` CAS semantics, and eventual storage/lock/Git availability across restarts for convergence.

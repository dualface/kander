# Recovery regressions

Use `go test -timeout 30m ./internal/board ./internal/launch ./internal/remote ./internal/worker ./internal/server ./internal/review ./internal/liveness` to exercise launch and lease recovery, task publications, retained identities, evidence and subscription state. The service is authoritative for task and execution generations. After an uncertain response, replay only the same logical operation. An unknown observation never counts as proof of stopped execution.

For scheduling and supervised checkout recovery, see [Linear worktree handoff](handoff-contract.md). For old boards, see [upgrade requirements](group-retirement.md).

## Distributed recovery boundaries

- `launch.TestLaunchAbandonmentRecovery` covers lost responses and a failed final local save. Recovery reuses the operation key and checks the original generation. `launch.TestLaunchReleaseRecovery` verifies that refreshing a refused release preserves subsequent user edits.
- `remote.TestTaskLaunchStopProofScopesReceiptsByTaskWithoutLockingOtherTask` distinguishes tasks sharing an execution ID. `remote.TestGCRolledBackProbeRequiresExactUndeliveredRecord` checks the narrow exception for a retained session after rollback.
- `worker.TestHandoverWaitsForDetachedStart`, `worker.TestHandoverDrainsBackgroundWorkUnderLock` and `worker.TestHandoverKeepsCompletedAckAcrossPause` cover the start fence, lock ownership and completed observations during a failed handover.

## Dedicated Reruns for Original Artifacts and Migration

Low-level behavior keeps its original ownership; the implementation is not duplicated and no parallel tests are added for the same assertions. Full and targeted acceptance keeps running:

- SQLite transactions, outbox replay, and recovery: `board.TestSQLiteSubprocessCrashRollback` (uncommitted SQLite WAL writes roll back on subprocess crash), `server.TestOutboxCrashZeroLossAndIdempotency` (durable `event_outbox` replay on restart with zero event loss), `server.TestPendingBoardRecoveryDoesNotPoisonTheOperationReceipt`, and `server.TestClaimInterruptedAfterTheMoveRecovers`.
- Legacy v2-beta `board/` migration recovery: `server.TestV2BetaOfflineMigrationAndServerOpenIsolation`, `server.TestV2BetaMigrationResumesInterruptedBackup`, `server.TestAutoMigrationStartupAndLogs`, `server.TestAutoMigrationFinalizesPendingBackupAndMetaOnly`, `server.TestAutoMigrationCleansUpInterruptedTmpFiles`, and `server.TestAutoMigrationFailureIsolatesProjectAndReopenNeverMigrates`.

A verification report must give the actual commands run, the final commit, and the test counts. This mapping is an acceptance description, not an independent PASS claim. Native POSIX tests, Windows cross builds, native Windows runs, fake terminals, and real tmux/herdr/Agent smoke tests are reported separately; a missing environment is recorded as a gap.

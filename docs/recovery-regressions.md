# Original Reproduction Acceptance Mapping

The 13 investigation tests of 2026-09-07 asserted, on the old baseline, that the bad behavior held. They are retained in the local task evidence and are not a basis for the current implementation passing. The table below maps each original name to the current reversed assertion; same-named Audit tests have been changed to require the fixed result. All verification uses a temporary kanban board and a test repository.

| Original reproduction | Current test location and fixed assertion |
| --- | --- |
| TestAuditRoundTripIsInvisible | The same-named case in liveness/subscribe_facts_test.go requires revision updates to be visible; the board/coordinator snapshot test verifies same-round completed for a fast round trip, without depending on the working edge. |
| TestAuditChangesSuppressLiveness | The same-named case in liveness/subscribe_clock_test.go requires continuous state changes to still produce independent heartbeats. |
| TestAuditReverseLookupErrorBecomesStopped | TestReverseLookupOutcomes in liveness/lookup_test.go: a reverse-lookup failure keeps unknown. |
| TestAuditReviewHasNoLiveness | The same-named case in liveness/subscribe_dispatch_test.go requires a pending-confirmation review dispatch to be brought under observation. |
| TestAuditWatchedGroupMembershipIsFrozen | The same-named case in liveness/subscribe_facts_test.go requires re-expansion when a card is added externally. |
| TestAuditBlockedWriterIgnoresStop | The same-named case in liveness/subscribe_pipe_test.go requires stop to interrupt a blocked write-out and reap the worker. |
| TestAuditRefreshDurationOverflow | The same-named case in liveness/subscribe_clock_test.go requires an unrepresentable duration to be rejected before the kanban board is accessed. |
| TestAuditProbeBlocksScanAndCancellation | The same-named case in liveness/subscribe_runtime_test.go requires a slow probe not to block the scan and cancellation to be reapable. |
| TestAuditWatchedGroupSilentlyOmitsUnreadableMember | The same-named case in liveness/subscribe_facts_test.go requires incomplete member facts to fail explicitly. |
| TestAuditDescendantOutputOutlivesProbeDeadline | The same-named case in probe/run_test.go requires handling pipe-inheriting descendants and bounded cancellation. |
| TestAuditPromptEchoCountsAsAcknowledgement | `TestMaximumRequestInPrivateFileDoesNotEnlargePrompt` in worker/request_file_test.go checks that the typed pointer contains neither the body nor the fresh marker. An echo cannot satisfy the asynchronous observer in `TestWorkerObservesAcknowledgementAcrossTheWindow` (worker/ack_test.go). |
| TestAuditRollbackRecreatesMovedCard | Retired with the local window rollback (`internal/window`), which only the local resume path used. A stale write can no longer resurrect a moved card through a rollback; controlled updates fail at a stale revision, as the next row covers. |
| TestAuditGuardCheckDoesNotCoverLaterMove | The same-named case in board/coordinator_regression_test.go: guard remains advisory only; after a subsequent move and a new author record written, a controlled update at the old revision must fail and cannot resurrect the old path. |

The full name of the coordinator snapshot test is `TestCoordinatorSnapshotCompletesLostRoundTripOnce`, located at `internal/board/coordinator_test.go`. Package paths in the table are relative to `internal/`. guard and the write are still not atomic; the fix is to use controlled update, not to claim guard's advisory check is a transaction.

## Cross-Module Acceptance

The local launch, resume, notify, dispatch and coordinator command paths were removed from the client binary, together with the tests that drove them. Entries that named such a test were dropped or marked retired.

Current review roles are PMQA and Security. Test and fixture names below that still say PM/QA or CSA/Hacker are historical identities and are not renamed.

- `TestCoordinatorConcurrentClaimAndFencing`: two writers racing, a single valid coordinator epoch, identical claim retry, and stale-session write rejection.
- `TestCoordinatorBindsFirstStartFromCompleteMemberSnapshot`, `TestCoordinatorFirstStartRequiresPersistentFactsAndCAS`, `TestCoordinatorLegacyWaitingCursorAndIncompleteLaunch`: two cards including todo, orchestration restart, first start and skipped working, duplicate observations, history retention; missing persistent facts, stale revision/CAS, and replacement of an already-bound cycle are all refused; compatible with the legacy waiting cursor and intermediate snapshots where the launch metadata is not yet published.
- `TestStartResultsFenceRetryAndPreserveTaskRevision`, `TestStartOriginalDamageStopsRecovery`, `TestConfirmedStartCannotBeRolledBackOrSilentlyReplaced`, `TestStartRollbackProofRevokesPrematureCursorAndAllowsManualClaim`, `TestStartSuccessAndRollbackHaveOneWinner`: first claim during launch, same-minute stale-attempt isolation, preservation of a fast author's new records/review, mutual exclusion of success and rollback, refusal on any missing original artifact/pointer, and no arbitrary rewriting of a confirmed cycle.
- `TestCoordinatorKillRestartPreservesCommittedEpoch`: recovery across five real subprocess kill boundaries — before intent publication, prepared, history, checkpoint, committed; no committed version is lost and no duplicate transaction is added.
- `TestCoordinatorSnapshotCompletesLostRoundTripOnce`: state rebuild on the execution side/subscription side/orchestration side, fast completion, duplicate and reordered observations, dispatch/cards not rewritten.
- `TestCoordinatorRejectsUnprovenFactsWithoutWrites`, `TestCoordinatorMembershipAndCorruptionStop`: a wrong ID/epoch/base/delivery blocks the member and moves no mirror; a wrong revision, unknown/newly added group members, corruption and reparse do not update the checkpoint.
- `TestCoordinatorWrapUpRestartsAfterPartialArchive`: PMQA/Security publication, no batch close with a missing role, no author record fabricated for a no-finding member, multi-card partial archive and full original-artifact consumption; a report corrupted after archiving stops reconciliation.
- `TestCoordinatorAllFailedRolesRemainPending`: all failures stay pending, referencing the real output.raw, producing no wrap-up dispatch.
- `TestCoordinatorWrapUpRequiresGitAndDedicatedGrant`: the structural layer does not pretend Git verification, and does not grant delegation from no SESSION/unknown delivery/an active session; it consumes only the dedicated isolated epoch.
- `TestCoordinatorCompletedFixSurvivesBatchAdvance`: after the same batch's target advances, a completed fix still verifies the historical original artifacts; the old dispatch cannot be sent again, and deleting the author's original artifacts fails reconciliation.
- `TestCoordinatorCompletedFixSurvivesClosedBatchRestart`: after the fix completes, PMQA's incremental re-review passes, and the batch-close producer is really invoked, recovery from an old checkpoint while there is no wrap-up yet; repeated reconciliation adds no transactions. Create/send still refuses batch close; a missing author, report, close publication, or assignment is refused without moving the cursor. This case verifies the board structural contract; the Git facts use the existing structural fixtures, and it does not claim to have run a real review Agent or Git integration.
- `TestCoordinatorAdvancesOnlyFromPersistedRoundAndEpoch`: consuming persisted finalization facts after a skipped old round completes; an execution epoch change requires real isolated original artifacts and is refused when they are missing.
- `TestDispositionCLIClosesOnlyCompleteRolesAtActualHead`: after the batch closes with PMQA original artifacts, a later HEAD can still verify the same historical batch close, and cancellation does not pass.

## Distributed recovery boundaries

- `launch.TestLaunchAbandonmentRecovery` covers lost responses and a failed final local save. Recovery reuses the operation key and checks the original generation. `launch.TestLaunchReleaseRecovery` verifies that refreshing a refused release preserves subsequent user edits.
- `remote.TestTaskLaunchStopProofScopesReceiptsByTaskWithoutLockingOtherTask` distinguishes tasks sharing an execution ID. `remote.TestGCRolledBackProbeRequiresExactUndeliveredRecord` checks the narrow exception for a retained session after rollback.
- `worker.TestHandoverWaitsForDetachedStart`, `worker.TestHandoverDrainsBackgroundWorkUnderLock` and `worker.TestHandoverKeepsCompletedAckAcrossPause` cover the start fence, lock ownership and completed observations during a failed handover.
- `launch.TestRemoteGroupRecoveryHTTPFailures` separates retryable responses from definitive refusals. `launch.TestRemoteDispatchProposalRecoversAfterOutputFailure` recovers an implicit dispatch ID. `remote.TestRequestReceiptRejectsConflictingFactsAfterSend` prevents conflicting service records from settling the local receipt.

## Dedicated Reruns for Original Artifacts and Migration

Low-level behavior keeps its original ownership; the implementation is not duplicated and no parallel tests are added for the same assertions. Full and targeted acceptance keeps running:

- Transactions and migration: `TestCrashRestartRecoveryAndReadVisibility`, `TestMigrationKillRestart`, `TestMigrationLinkKillRestart`, `TestMigrationRecoveryAfterSecondCardPublishes`, `TestStaleRecoveryDoesNotOverwriteNewRevision`, verifying transaction/migration replay, the single entry point, and that new revisions are not lost.
- Review disposition: `TestReviewPublishFollowsMoveAndPreservesConcurrentBody`, `TestSharedFindingRequiresEachAuthorAndNoFindingMemberNeedsNoRecord`, `TestIncrementalIDsRequireActualPredecessorLineage`, `TestPlanExtensionUsesClosedCommitNotArbitraryRolePass`, `TestLegacyMappingRequiresOriginalLocations`, `TestMechanicalFixAndNonMechanicalRerunGate`, verifying moves with PMQA publication, missing authors, wrong predecessors/fake cross-batch continuation, explicit mapping of legacy reports, and mechanical fixes.
- Durable dispatch: `TestDispatchKillRecovery`, `TestDispatchFixBindingRelocatesAndReplays`, `TestDispatchWrapUpGrantFencesAndRestrictsWrites`, verifying stable IDs, atomic receipts, original author records, and the four delegation states.

A verification report must give the actual commands run, the final commit, and the test counts. This mapping is an acceptance description, not an independent PASS claim. Native POSIX tests, Windows cross builds, native Windows runs, fake terminals, and real tmux/herdr/Agent smoke tests are reported separately; a missing environment is recorded as a gap.

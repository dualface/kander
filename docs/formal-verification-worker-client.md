# Worker, Start-Order, and Client Local Recovery Verification

This document extends [formal-verification.md](formal-verification.md#v2-state-machine-inventory) with the specification, audited Lean theorems, differential vector budgets, external TCB assumptions, and Go refinement evidence for the worker and client recovery machines and their cross-flow progress proofs.

## Machines and Generated Kernels

The [registry](../formal/KanderFormal/Registry.lean) combines the [worker and client recovery entries](../formal/KanderFormal/Alphabets/WorkerClientRecovery.lean) below with separate entries for [adoption](../formal/KanderFormal/Alphabets/ClientAdoption.lean), [Git and workspace operations](../formal/KanderFormal/Alphabets/ClientTransport.lean) and [launch receipts](../formal/KanderFormal/Alphabets/ClientLaunchReceipt.lean). The [resume checks](formal-verification-client-resume.md) cover the decision to continue an interrupted launch.

| Machine | Lean definition | Generated Go kernel | Parameters & Differential Vectors | Scope |
| --- | --- | --- | --- | --- |
| `workerhandover` | `formal/KanderFormal/Machines/WorkerHandover.lean` | `internal/statemachine/workerhandover` | Depth 2 plus four traces through release, retirement, failed lock acquisition and recovery | Orders the synchronous stop and restart effects around the worker lock. |
| `workerschedule` | `formal/KanderFormal/Machines/WorkerSchedule.lean` | `internal/statemachine/workerschedule` | Depth 2, limit 4, plus a trace to saturation | Guards reclaim, integration fencing, lost marks and outage probes. Carries the probe delay across failures. |
| `workerguards` | `formal/KanderFormal/Machines/WorkerGuards.lean` | `internal/statemachine/workerguards` | `params = []`; exhaustive `depth = 1` (`events = []`, 496 rows, 100% input domain) | Stateless decision table for host start-order intake/queueing/precheck/settle (`hostTakeOrder`, `hostQueueOrder`, `hostRunPrecheck`, `hostSettleInspect`, `hostSettleFailResult`), request candidate, routing and backoff gates (`candidateFilter`, `routeEligible`, `canResolveGate`), managed-answer classification/fallback/rebuild (`answerRefusalClassify`, `answerSendClassify`, `fallbackEligible`, `rebuildClassify`), two-stage lease renewal (`renewInitial`, `renewViewCheck`), and two-stage lost-agent stop (`stopLostGate`, `stopReadyPre`, `stopReadyPost`) |
| `workerdelivery` | `formal/KanderFormal/Machines/WorkerDelivery.lean` | `internal/statemachine/workerdelivery` | `maxTyped = 2`; complete 11-event alphabet at `depth = 5` (154 state-event rows across 14 reachable states) | Collaboration request delivery ordering across `srvState`, disk-backed `delivered`, in-memory `stage`, and physical `typedCount`: `markDelivered` precedes `typePrompt`, `workerRestart` drops `stage` while preserving `delivered`/`srv`/`typedCount`, pre-mark crash resumes via `reservedUntyped`, post-mark crash permanently suppresses re-typing, `recordAck` accepts both `reserved` (lost `typedNote`) and `typed` states, and legacy reservations (`legacyReserved`) are never resumed or typed |
| `workeranswerreplay` | `formal/KanderFormal/Machines/WorkerAnswerReplay.lean` | `internal/statemachine/workeranswerreplay` | `params = []`; complete 10-event alphabet at `depth = 6` (920 state-event rows across 92 reachable states; all 3 queries hit both `false`/`true`) | Managed-answer replay slot lifecycle: single open attempt per kind, permanent `closedRej` blocking duplicate rejections until restart, single-round fallback strictly for non-rebuilt `result` attempts (`fbUsed`), holder-done fallback drop preserving `holderFinal`, and once-per-process `rebuild` producing zero-server-mutation receipt replays |
| `clientcredential` | `formal/KanderFormal/Machines/ClientCredential.lean` | `internal/statemachine/clientcredential` | `maxGen = 2`; 13-event curated alphabet at `depth = 5` (520 state-event rows across 40 reachable states; all 5 queries hit both `false`/`true`) | Local execution credential lifecycle (`absent`/`active`/`released`), irreversible `.released` tombstone (including idempotent release from `absent` or `released`), monotonic `latest-generation` head (`headGen`) and `latest` pointer, retained snapshot creation with replacement allowed only for a live credential when `preserveRetained` is false, `opts.Check` / identity refusal invariance, and monotonic fact merges (`lost`, `delivered`, `stopAttempted`, `sessionStage`) |
| `clientrequestreceipt` | `formal/KanderFormal/Machines/ClientRequestReceipt.lean` | `internal/statemachine/clientrequestreceipt` | `maxKey = 2`; 14-event curated alphabet at `depth = 5` (308 state-event rows across 22 reachable states; all 3 queries hit both `false`/`true`) | Local request-call receipt (`request-calls/<sha256>.json`): immutable frozen `keySlot` and `inputSlot` while `phase = pending`, `beginRecover` restricted to `pending`, `inspectHit(true)` settling lost server commits, `inspectMiss` resending `CreateRequest` with the original frozen key and input, known-failure `failed` settlement, transient retention, and fresh `beginSend` after settlement |
| `clientlocalguards` | `formal/KanderFormal/Machines/ClientLocalGuards.lean` | `internal/statemachine/clientlocalguards` | `params = []`; exhaustive `depth = 1` (`events = []`, 1,382 rows, 100% input domain) | Stateless decision table for credential head/session/unfinished-stop (`credentialHeadCheck`, `credentialSessionMerge`, `stopUnfinishedCheck`), 13-code `requestFailureCheck`, retained-execution checks (`retainedClaimCheck`, `retainedBindingCheck`, `retainedSourceCheck`), lazy pre-/post-RPC `dismiss` checks (`dismissScenePreRPC`, `dismissRecordPostRPC`, `dismissTargetPostRPC`, `dismissPreSend`, `dismissWrite`, `dismissRecheck`), and offline `host forget` gates/probe/planner/locked execute check (`forgetRunGate`, `forgetDialFailureCheck`, `forgetProbeClassify`, `forgetProbeAllow`, `forgetPolicyFile`, `forgetRecordFile`, `forgetExecuteCheck`) |

**Why `workerguards` and `clientlocalguards` use `depth := 1` exhaustive vectors.** Both machines are stateless decision tables (`params := []`) where every event overwrites only its own verdict slot (or is pure accept/refuse) and no guard reads prior state. Evaluating every input combination from `initial` at `depth := 1` (`496` rows for `workerguards`, `1,382` rows for `clientlocalguards`) exhaustively checks 100% of their domains against the generated Go code.

## Production Go Shell Wiring

These generated kernels drive production control flow without altering the `/api/v1` wire protocol, error codes, localized messages, or on-disk JSON schemas:

- **Handover and scheduling.** `internal/worker/handover.go` checks that order intake is paused and idle, the probe succeeded and renewals joined with no lost marks outstanding. Each stop completes before the next step. Restart requires successful lock reacquisition. In `reclaim.go`, elapsed time rounds up to whole seconds for the full-card budget check. The worker checks terminal status and cancellation before delegating deletion to remote GC. In `renew_outage.go`, one failed credential probes each server when due. Before TTL, zero selects the normal interval. After TTL, the adapter uses 30-second units and restores the exact cap at saturation. In `integration.go`, only a stopped integration command fences its lease.
- **Answer settlement.** A rejected prompt transition suppresses further typing and answer submission. A rejected replay or delivery transition blocks slot removal or replacement. Host report scheduling and retry eligibility use the same injected clock.
- **Worker host, delivery, replay, renewal, and stop (`internal/worker/kernel.go`):** wires `workerguards`, `workerdelivery`, and `workeranswerreplay` into `host.go` (`takeOrders`, `run`, `settle`), `deliver.go` (`readyRequests`, `reservedUntyped`, `deliverResolved`), `ack.go` (`startAckObserver`, `flushAcknowledgements` passing tracked server phase into `submitAnswer`), `delivery_block.go` (`canResolve`), `answer_replay.go` (`answerRefusal`, `submitAnswer`, `settleAnswer` which distinguishes fresh and rebuilt answers and on retry inspects live server state before stepping `RecordTyped`/`RecordAck`/`HolderFinish` and `SendOk` vs `SettleDrop(HolderFinal)`, `abandonExpired`, `fallBack` observing live server `typedNote` to advance `RecordTyped` or `HolderFinish` on drop, `fallbackAttempt`, `rebuildAnswers`, `rebuiltAttempts`), `renew.go` (`renewOne` lazy two-stage view lookup), and `lost_agent.go` (`stopLost`, `stopReady` lazy pre-lookup defer before `StopAgentReady` and retry seal).
- **Client credentials, request receipts, retained execution, and `host forget` (`internal/remote/kernel.go`):** wires `clientcredential` (with exact order-preserving `uint64 -> {0,1,2}` rank compression for arbitrary generations, pointwise per-ID/per-target `MergeWrite` output consumption in `WriteCredential`, and full on-disk `latest`/`latest-generation`/`.released` projection driving disk writes in `RemoveCredential`), `clientrequestreceipt` (freezing both `KeySlot` and `InputSlot` and driving persisted `Phase` and frozen-record reuse from kernel output), and `clientlocalguards` into `credential_store.go` (`SaveCredential`, `WriteCredential`, `RemoveCredential`, `StopUnfinished`, `Retained`, `RetainedForDismiss`), `remote.go` (`Credentials`, `credentialFor`), `request_receipt.go` (`requestCall`, `requestFailureKnown`), and `host_forget*.go` (`runHostForget`, `classifyForgetProbe`, `forgetDialFailure`, `probeForgetServer`, `PlanServerForget`, `planFile`, `Execute`).
- **Remote `dismiss` (`internal/takeover/dismiss_remote.go`, `dismiss.go`):** wires `clientlocalguards.DismissScenePreRPC` (preserving the pre-RPC short-circuit before `Project.ExecutionRecord`), `DismissRecordPostRPC` (preserving the lazy short-circuit before `terminal.ParseWindow`), `DismissTargetPostRPC`, and `DismissPreSend` (preserving `allowReverse` stale-pane refusal vs reverse lookup).

## Audited Lean Theorems

All single-machine theorems and both cross-flow progress proofs pass `formal/Audit.lean` with zero `sorry` and only the three standard Lean axioms (`propext`, `Classical.choice`, `Quot.sound`).

### Per-Machine Proofs

- `Proofs/WorkerHandover.lean` proves the transition condition of every edge, the reachable phase bound, lock release only from the drained phase, and concrete retirement and recovery traces.
- `Proofs/WorkerSchedule.lean` proves the guard conditions, refusal of a second failed probe and nonterminal reclaim, and saturation at the delay cap after TTL.
- **`Proofs/WorkerGuards.lean` (28 theorems):** `wellTyped`, `reachable_inv`, exact specs for all 17 guard events, plus key safety corollaries (`hostTakeOrder_skips_foreign`, `hostSettleInspect_bound_drops`, `candidateFilter_legacy_skipped`, `answerRefusalClassify_5xx_always_transient`, `answerSendClassify_rebuilt_never_fallback`, `renewViewCheck_same_gen_standing_never_kills`, `stopReadyPre_same_instance_unadvanced_defers`, `stopReadyPost_retry_not_found_seals`) and `witness_guards_reachable`.
- **`Proofs/WorkerDelivery.lean` (12 theorems):** `wellTyped`, `reachable_inv`, `typed_le_one`, `typed_implies_delivered`, `delivered_monotone_across_restart`, `legacy_never_resumed_or_typed`, `post_mark_restart_never_retypes`, 3 witnesses (`witness_normal_delivery_acked`, `witness_crash_before_mark_resumes`, `witness_crash_after_mark_suppresses`), and 2 negative controls (`neg_typePrompt_without_mark_refused`, `neg_double_typePrompt_refused`).
- **`Proofs/WorkerAnswerReplay.lean` (13 theorems):** `wellTyped`, `reachable_inv`, `single_open_attempt`, `closed_rejection_blocks_resubmit`, `fallback_at_most_once`, `fallback_requires_non_rebuilt_result_and_active_note`, `rebuilt_never_mutates_srv`, `holder_done_drops_fallback`, 4 witnesses (`witness_fallback_single_round`, `witness_holder_done_drops_fallback`, `witness_restart_rebuild_replays_without_mutation`, `witness_closed_rejection_blocks_resubmit`), and negative control `neg_rebuilt_fallback_refused`.
- **`Proofs/ClientCredential.lean` (14 theorems):** `wellTyped`, `reachable_inv`, `released_irreversible`, `remove_from_absent_tombstones`, `remove_preserveRetained_forbids_replace`, `remove_default_allows_replace`, `head_gen_monotone`, `stale_save_refused`, `facts_monotone`, `remove_preserves_successor_latest`, `remove_check_refused_unchanged`, and 3 witnesses (`witness_absent_remove_tombstone`, `witness_save_merge_remove`, `witness_successor_blocks_stale_save`).
- **`Proofs/ClientRequestReceipt.lean` (13 theorems):** `wellTyped`, `reachable_inv`, `pending_preserves_key_and_input`, `pending_preserves_key`, `recover_noop_unless_pending`, `inspect_miss_resends_same_key`, `lost_commit_recovers_to_complete`, `transient_keeps_pending`, `settled_allows_new_send`, 3 witnesses (`witness_inspect_miss_resends_same_key`, `witness_lost_commit_recovers`, `witness_settled_new_send`), and negative control `neg_recover_absent_refused`.
- `Proofs/ClientLocalGuards.lean` registers 31 theorems covering all 20 events, including `dismiss_write_spec`, `dismiss_recheck_spec`, `retainedBindingCheck_rejects_foreign_execution`, `dismissScenePreRPC_lazy_mismatch`, `forgetProbeClassify_not_connected_iff`, `forgetProbeClassify_non_kander_iff`, `forgetProbeAllow_iff`, `forgetProbeAllow_never_allows_reachable`, `forgetRecordFile_projects_damaged_dual_action`, `forgetRecordFile_protects_retained_projects_and_unfinished`, `forgetExecuteCheck_preserves_stop_unfinished` and `witness_client_guards_reachable`.

### Cross-Flow Progress Proofs

| Proof module | Composed kernels | Key audited theorems |
| --- | --- | --- |
| `formal/KanderFormal/Proofs/StartOrderWorkerModel.lean` & `StartOrderWorkerProgress.lean` (25 audited theorems) | `StartOrder`, `ServerClaim`, `WorkerGuards`, detached child `LaunchReceipt` separating original `.fresh` lock-holding children from `.recovery` children (`ChildMode`) and separating every local write from every external effect (`childFreezeClaimRequest` / `childClaimBindOnServer`, `childSaveLaunchingReceipt` / `childStartAgentProcess`, `childConfirmOnServer` / `childSaveCompleteReceipt` / `childCompleteSaveFail`), backoff/requeue `settle` retries, server sweeps (`expire`/`hostLost`), standalone TTL `leaseExpire` + `supersedeByTakeover` consuming an explicit `UserAuthorization` proof from `ExternalTCB`, and `workerRestart` | `reachable_joint_inv`, `no_duplicate_executor_start` (`agentStartedCount ≤ 1 ∧ confirmedCount ≤ 1`), `started_iff_unique_confirmed_claim` (`ord.st = 3 ↔ confirmedCount = 1` with receipt in `{launching, complete, unresolved}`), `non_started_terminal_no_dangling_lease`, `terminal_order_frozen`, `settle_drops_bound_order`, `every_reachable_order_converges` (every reachable created order converges to a terminal `StartOrder` with `workerPendingOutcome = false` via clock expiry, backoff/requeue/settle, cancel, live `.fresh` launch+confirm, `.recovery` rollback/unresolved, or standalone TTL `leaseExpire` + explicit `ExternalTCB`-authorized `supersedeByTakeover`), 9 reachability witnesses (`witness_pending_launch_rollback`, `witness_normal_launch_to_started`, `witness_freeze_before_bind_crash_cut`, `witness_save_launching_before_exec_crash_cut`, `witness_started_launching_crash_cut`, `witness_pre_claim_fail_backoff_requeue_retry`, `witness_restart_mid_launch_no_double_start`, `witness_pending_clock_expire`, `witness_offline_host_lost_sweep`), and 5 relational negative controls (`neg_unreceipted_restart_allows_double_launch`, `neg_settle_without_bound_check_fails_bound_order`, `neg_bound_order_refuses_all_automatic_retirements`, `neg_recovery_child_cannot_start_agent`, `neg_unauthorized_takeover_impossible`) |
| `formal/KanderFormal/Proofs/WorkerRequestModel.lean`, `WorkerRequestInv.lean`, `WorkerRequestProgressPipeline.lean` & `WorkerRequestProgress.lean` (25 audited theorems) | `ServerClaim`, `ServerRequest`, `WorkerDelivery`, three independent per-kind `WorkerAnswerReplay` slots (`typedSlot`, `resultSlot`, `rejSlot`) with carried `ExpectedRevision`, frozen key identity (`ReceiptKeyKind`: `.contentKey`, `.randomKey`), retention flags, per-kind server receipts (`SlotReceipt`), lost-reply commits (`workerSendTypedLostReply`, `workerSendAckLostReply`), live-observation `workerFallbackResolve`, and `WorkerGuards` (zero unguarded drops) | `serverRequest_refuses_older_expected_rev` (direct `ServerRequest.answer_expected` proof that `0 < expRev < req.rev` refuses both `answer` and `answerSame`), `serverRequest_refuses_superseded`, `reachable_joint_inv`, `at_most_once_typing` (`typedCount ≤ 1 ∧ (typedCount = 1 → delivered = true)`), `crash_after_mark_never_retypes`, `crash_before_mark_safely_resumes`, `legacy_reservation_never_typed`, `rebuilt_never_mutates_server_request` (across all 3 slots, proving `0 < expRev < req.rev`, direct `ServerRequest` refusal, and fallback disablement), `fallback_preserves_holder_answer`, `every_reachable_request_converges` (every reachable created request converges to server terminal `done`/`rejected`/`superseded` with ALL 3 slots empty using only real production receipt hits, `¬receiptHit` + direct `ServerRequest` refusals, fallback resolution, retention expiry, or ended-claim cleanup), 7 reachability witnesses (`witness_restart_r2_content_keys_hit_receipts`, `witness_restart_r3_legacy_keys_hit_server_fence`, `witness_lost_typed_reply_fallback_observes_typed_and_acks`, `witness_scenario_p_holder_done_receipt_replay`, `witness_pre_mark_crash_resume_and_deliver`, `witness_legacy_reservation_isolated`, `witness_holder_done_drops_fallback`), and 3 relational negative controls (`neg_type_before_mark_allows_duplicate_typing`, `neg_rebuilt_fallback_would_mutate_server`, `neg_matching_content_key_cannot_enter_refusal_branch`) |

### Launch receipt crash cuts

The order invariant groups phases that share the same generation and counter constraints.
`JointState.diskPhase` distinguishes the absent file and all nine saved phases.
Allocation can reach `allocatingSession` and `sessionReady` before the claim is frozen.
For a bound launching receipt, `childSaveSent` precedes the physical start.
`pending_never_started` proves that no execution has started before this write.
`prompt_requires_sent` keeps the prompt write behind the same fence.
`joint_restart_iff` compares the order model directly with the generated receipt
kernel under the journal lock. A recorded window or a sent marker rules out
automatic rollback. The crash witnesses distinguish a safe rollback before
the marker from recovery after the marker but before the process starts.

### Complete worker delivery

For each reachable open request with idle delivery and clean typed and result slots, `ready_request_reaches_ack` constructs seven consecutive joint steps. They reserve, mark delivery durably, type once, submit and record the typed answer, then submit and record acknowledgement. `DeliveredThrough.path` recovers the path from the milestones, which include the expected revision and retained receipt at each send. A successful typing opportunity and three spare revisions suffice for acknowledgement. `neg_short_revision_budget_blocks_ack` rules out that path with fewer revisions.

With one further revision, `ready_request_pipeline_converges` continues from the acknowledged state to a terminal answer and drains all three replay slots. `witness_delivery_with_exact_headroom` starts from an empty system and uses the exact four-revision budget after request creation. These are finite authorized continuations under successful delivery. They do not assert that every scheduler or transport delivers.

## External TCB Assumptions

The start-order proof takes generation headroom and standalone takeover authorization as inputs. The general request convergence proof takes revision headroom. Availability of a holder decision or handoff, eventual sweeps and worker scheduling remain external operational assumptions.

1. **Lean kernel and differential generator:** Lean 4 kernel with only `propext`, `Classical.choice`, and `Quot.sound`; differential vector compensation (`workerguards`/`clientlocalguards` exhaustive at depth 1; `workerdelivery`, `clientcredential`, `clientrequestreceipt` at depth 5; `workeranswerreplay` at depth 6).
2. **OS process, terminal, and filesystem atomicity:** detached child launch and launch-receipt file locking (`internal/launch/remote_launch_receipt.go`), atomic local JSON replacement (`fs.WriteTextAtomic`) and exclusive task-registry-before-execution lock order (`withCredentialLock`), symlink rejection (`fs.ReadRegularFileIfExists`), accurate terminal pane typing/probing (`target.Prompt`, `StopAgent`, `StopAgentReady`, `PaneFacts`), and accurate OS/DNS/dial error reporting in `host forget` probes.
3. **Service and clock liveness:** authoritative server state transitions (`StartOrder`, `ServerClaim`, `ServerRequest`), monotonic server clocks for acceptance/expiry/host-loss windows, and sufficient revision/generation headroom on active requests (`rev + 1 ≤ maxRev`) and claims (`gen + 1 ≤ maxGen`).

## Verification Evidence

- `internal/worker/worker_misc_test.go` checks budget and cap boundaries, refused release and restart effects, and settlement when either kernel refuses. The host kernel test advances a fixed clock through the retry deadline. The [coverage gate](../internal/server/workflow_coverage_gate_test.go) matches worker goroutine launches to the [inventory](workflow-entry-coverage.md#worker-goroutine-launches).
- **Worker host, renewal, and lost-agent kernel tests:** `internal/worker/host_kernel_test.go` verifies `workerguards` refinement, refusal invariance, live `hostAgent` start-order acceptance/dedup/backoff-requeue-retry/settle-drop-on-bound/`started` precheck abort traces, two-stage renewal laziness and same-gen standing no-kill, and `StopReadyPre` lazy skip vs `StopReadyPost` retry seal; `internal/launch/session_provider_agy_transcript_test.go` verifies live server+journal crash breakpoints (`freezeRemoteLaunch` before `claimJournaled`, bound `claim-pending` recovery via `ExecutionRollback`, and bound `launching` recovery to `unresolved` followed by lease TTL expiry and standalone user-authorized `Takeover`).
- **Worker delivery and answer-replay kernel tests:** `internal/worker/request_kernel_test.go` verifies `workerdelivery` and `workeranswerreplay` refinement, pre-/post-mark crash cuts, legacy reservation isolation, `RouteEligible`/`CanResolveGate`, HTTP 5xx transient classification, live worker restart rebuilding both `typed` (`rev-2`) and `result` (`rev-1`) against a live server with zero server mutation, `RecordAck` across all three live paths (pre-commit 503 -> `RecordAck(Reserved->Acked)` at rev 3, normal 2xx -> `RecordTyped` then `RecordAck(Typed->Acked)` at rev 4, and `gatewayLostReply` -> `SendRevConflict` -> `FallbackResolve` -> live `RecordTyped(Reserved->Typed)` -> `RecordAck(Typed->Acked)` at rev 4 with zero speculative `RecordAck` from `Reserved` and clean `typedNote` receipt replay), `TestHistoricalAckReplayAfterHolderDoneDoesNotStepRecordAck` (post-holder-`done` historical ACK receipt replay steps `HolderFinish(Typed->Finished)` once and `SettleDrop(HolderFinal)` with zero `RecordAck`/`RecordTyped`/`SendOk`, while active-request replay steps `RecordAck(Typed->Acked)` once after live observation), single fallback preserving holder answers, and the generic `closedRej` latch.
- **Client local recovery and `host forget` kernel tests:** `internal/remote/client_local_kernel_test.go` verifies `clientcredential`, `clientrequestreceipt`, and `clientlocalguards` refinement, monotonic credential heads, pointwise per-ID/per-target `MergeWrite` preservation, `RemoveCredential` successor-`latest` preservation and idempotent `.released` removal traces, `ClientRequestReceipt` `inspectMiss` frozen key + frozen input resend and lost-response recovery, claim binding and retained execution refusals, and `host forget` proxy/probe fail-closed, `projects` damaged dual-action, and locked `StopUnfinished` TOCTOU preservation.
- **Remote `dismiss` kernel tests:** `internal/takeover/dismiss_kernel_test.go` verifies `DismissScenePreRPC`, `DismissRecordPostRPC`, `DismissTargetPostRPC`, and `DismissPreSend` across all `takeover` `LocalExecutionRefused` conditions, plus live counters proving `DismissScenePreRPC` short-circuits with zero `ExecutionRecord` RPCs and `DismissRecordPostRPC` short-circuits `self_claimed` and `record_mismatch` with zero `terminal.ParseWindow` calls.

## Client GC admission and removal

The generated `clientgcadmission` kernel decides which observations permit
cleanup. The Go shell in `internal/remote` supplies the following facts in order.

- `worktree_admission_iff` requires a terminal card with no standing claim
  for this client and generation, a missing or safely stopped credential,
  no unfinished launch, and stopped observations for every retained executor.
  GC checks launch receipts even when the credential file is missing.
  Only then can a clean tip qualify through the base commit, integration,
  or delivery with remote evidence.
- `failed_launch_clear_iff` lets a failed task launch clear the launch
  check only when the frozen claim matches the execution and client, the
  task and claim key are valid, the credential is absent and no settlement
  request remains pending. This relies on the starter persisting `failed`
  after confirmed rollback or release and credential removal. GC leaves
  that retry receipt intact. Retained executors and Git still need to pass
  their own checks.
- `skip_probe_iff` exempts one session-only record when a unique settled
  rollback receipt proves the command was still pending. The frozen start
  and receipt must have no window and the receipt must have no process
  identity. The retained file and worktree intent must agree on execution
  and generation within the same server, project, client and task. The
  frozen predecessor of a takeover must precede that generation by one.
  Normally the retained session must match both the receipt and the frozen start.
  Deferred allocation writes a full session to the receipt before updating
  the credential. When `AllocationReady` records a valid reference for the
  frozen agent, either that full session or the original bare agent name
  can survive rollback. Any recorded workspace facts must match the intent.
  This covers a checkpoint before the credential records the workspace.
  All other retained executors still need a stopped probe.
  The exemption leaves the retained record and all Git checks intact.
- `terminated_evidence_iff` requires a completed local scan before an
  archived or trashed task can qualify. An uncertain or retained worktree
  blocks that task. A failed Git registration scan blocks the whole pass
  from deleting terminated evidence.
- `runtime_admission_iff` requires the stable lock followed by the runtime
  lock. An existing run must be abandoned or finalized and published to
  every member. A missing run with pending finalization keeps its originals.
- `forget_iff` requires a released claim owned by this client followed by
  a matching local credential for the task and generation.

The 27 audited declarations include the six equivalences, one exact
specification for each of 19 events, well-typedness and a reachable removal
witness. Differential tests exercise 822 concrete events from the initial
state and 98 traces that vary the later observations after valid prefixes.
The proofs assume correct attribution and decoding of atomic file reads,
exclusive locks, accurate service replies, Git status and ancestry, and
executor probes. They do not prove filesystem or network behavior.

The separate `clientgcremoval` kernel gates the writes. A fresh dry run
simulates the successful transitions on a private copy before counting
anything. A real run checks the record and directory steps before its first
write and checks observed outcomes again if Git fails. A refused restart
cannot retry the same generation as a fresh removal in that pass.
`credential_store_test.go` (via `rejectGCStep`, alongside
`client_gc_removal_kernel_test.go`, `gc_removal_test.go`,
`gc_credential_test.go`, and `gc_terminated_test.go`) injects refusals before
writes, after Git errors, during restart and during dry-run planning, and
checks the surviving files, branches and evidence.

## Client worktree, continuation, cleanup, rebind and delivery

[ClientTransport](../formal/KanderFormal/Machines/ClientTransport.lean) defines six independent protocols. The [registry entries](../formal/KanderFormal/Alphabets/ClientTransport.lean) use empty parameter sets and every Boolean argument combination at depth four. Three events suffice to reach each nonterminal phase. The counts below exclude the JSONL header.

| Generated package under `internal/statemachine` | Vector rows | Production decisions in `internal/remote` |
| --- | ---: | --- |
| `clientworktree` | 448 | `worktree.go` decodes only prepared, creating and ready intents after checking the recorded identity. The kernel selects the persisted phase, guards creation on vacancy, reconciles an uncertain Git result against the exact registration and gates credential attachment on ownership. Shared writer entry requires an exact attachment, owner and lock. Drain requires confirmed tree exit. Transfer requires the designated successor and matching record. Rebuild requires authorization, isolation, published evidence and a vacant path. |
| `clientcontinuation` | 168 | `git_delivery.go` requires two equal snapshots at the requested base. Recovery with a prior intent accepts only an exact final digest. Applying patches requires a clean target and a newly saved intent. |
| `clientevidence` | 168 | `evidence_cleanup.go` admits canonical task refs of done cards and exact integration sources. A terminated card additionally needs GC confirmation. The client authorizes all listed refs before deletion and reconciles each original ref after a failed batch. A failed second listing leaves the outcome unknown. |
| `clientrebind` | 156 | `init.go` keeps read-only identity lookup free of allocation. `project_rebind.go` checks the target, prompt and confirmation before compare-and-swap, and ends without a write for an unchanged binding or a refusal. |
| `clientrename` | 132 | `project_rename.go` drives `Inspect`, `Unchanged`, `Prompt`, `CompareSwap`, `Committed`, and `SyncLocal` for `kander project rename`. The kernel requires an existing project and a compatible server, then `--yes` or an interactive terminal, then a confirmed, valid and uncancelled request before compare-and-swap. Local configuration may be synchronized only after the server accepted the rename or the name was already current. |
| `clientdelivery` | 210 | `git_delivery.go` checks the claim and commit, observes the immutable ref again after an attempted push, reuses only a matching versioned receipt and checks the content key. Fetch requires a matching task, commit, repository and observed ref. |

[Transition proofs](../formal/KanderFormal/Proofs/ClientTransport.lean) cover every event and phase, including refusals and terminal phases. [Recovery proofs](../formal/KanderFormal/Proofs/ClientTransportProgress.lean) establish reachability of the three disk projections, conditional progress from restart cuts, refusal after missing authorization and reconciliation of uncertain effects. For `clientrename`, `rename_history` shows that any run reaching `renamed` or `synced` contains an unchanged name, or permission, a confirmed compare-and-swap and an accepted commit. `renameOperation` runs the events of one command and stops at the first refusal, as the command must: `rename_refusal_ends_operation` shows that nothing after a cancelled prompt or a server refusal has an effect, and `rename_operation_synced_only_without_refusal` that an operation reaching `synced` had no refusal before it. A caller that retries after a refusal starts a new operation from `empty`. The 70 registered theorems (49 in `ClientTransport.lean` and 21 in `ClientTransportProgress.lean`) use the standard axiom audit.

These proofs assume accurate observations from Git, the service and the filesystem. The Go adapters remain responsible for lock scope, atomic writes, canonical paths, ref and commit parsing, digest equality, cancellation and live claim checks. For shared worktrees the Linux supervisor supplies the tree-exit observation. The kernel assumes truthful isolation evidence for manual recovery. Progress requires the stated successful observations. The tests in `agent_config_dir_test.go`, `policy_stale_test.go` and `transport_local_test.go` exercise rebind ordering, malformed or unconfirmed refs, mismatched receipts, an unknown intent phase, local transport evidence/ref failures and exact continuation snapshot recovery.

## Shared client project binding change guards

[ClientProjectChange](../formal/KanderFormal/Machines/ClientProjectChange.lean) defines the standalone `clientprojectchange` kernel registered in [Alphabets/ClientProjectChange.lean](../formal/KanderFormal/Alphabets/ClientProjectChange.lean) (`45` curated events at depth `4`, `405` vector rows, plus `8` targeted traces / `76` steps replayed by `internal/statemachine/clientprojectchange/traces_test.go`). [Proofs/ClientProjectChange.lean](../formal/KanderFormal/Proofs/ClientProjectChange.lean) registers `31` audited theorems covering target lookup validation, cross-server continuity evidence (`CreatedAt` and trusted policy `Epoch`), pure `localSync` server-write exclusion, `serverThenLocal` commit gating, interactive/`--yes`/cancellation gates, post-confirmation drift refusal, `localFailed` reset enforcement, and end-to-end `attempt_history`. The `internal/remote/project_change_guard.go` Go shell (`ProjectChangeGuard`, `LookupProjectByIDReadOnly`, `ProbeCrossServerContinuity`, `confirmProjectAction`) is documented in [project-change-guards.md](project-change-guards.md) with decision tables, model-vs-I/O boundaries, and integration guides for the three follow-up consumers.

## Adoption and launch interruptions

[ClientAdoption](../formal/KanderFormal/Machines/ClientAdoption.lean)
generates the `clientadoption` kernel. The
[proofs](../formal/KanderFormal/Proofs/ClientAdoption.lean) include exact
step specifications, a reachable adoption witness and recovery from every
durable repair prefix. The [registry entry](../formal/KanderFormal/Alphabets/ClientAdoption.lean)
includes 367 concrete events and 42 additional traces for later transitions.

- [Adoption](../internal/launch/remote_adopt.go) checks the holder, unfinished
  start, window, session and liveness. [Pane repair](../internal/launch/remote_adopt_marker.go)
  requires a unique candidate for a bare resumable session and verifies
  identity before changing the marker. A conflicting marker blocks repair.
  Each accepted transition authorizes one write. Failure stops the attempt
  and preserves the completed prefix. A new attempt can repair a lagging
  credential only if the marker confirms the server session.
  `repair_from_every_cut` gives the remaining effects after the last
  interruption. A repair requires a fresh identity check and live probe
  before adoption. An already aligned session uses the initial observation.
- [Signal handling](../internal/launch/interrupt.go) projects observations
  under the delivery mutex. `signal_wins_before_delivery` and
  `delivered_survives_signal` specify the two sides of that boundary.
  A foreground SIGINT belongs to the agent. Cancellation reporting requires
  a proven unclaimed, rolled-back or released outcome.

[Adoption and recovery tests](../internal/launch/remote_adopt_recovery_test.go)
and [signal tests](../internal/launch/interrupt_signal_posix_test.go) exercise the Go
effects, including refusal of repair steps and durable state
checks before retry. The proofs assume accurate pane, provider and service observations,
server idempotency for the frozen call, reliable signal delivery, mutual
exclusion and atomic journal and credential replacement.

## Task-launch receipt and stop proof

[ClientLaunchReceipt](../formal/KanderFormal/Machines/ClientLaunchReceipt.lean) models one execution ID at a time. [The two registry entries](../formal/KanderFormal/Alphabets/ClientLaunchReceipt.lean) generate the following kernels.

| Kernel | Differential replay | Production boundary |
| --- | --- | --- |
| `clientlaunchreceipt` | 14 events, depth 5, 252 state-event rows | [Journal creation & schema-1 codec](../internal/remote/local_action.go), [starter](../internal/launch/remote_start.go), [allocation and recovery](../internal/launch/remote_launch_receipt.go) |
| `clientlaunchcontrol` | Full Boolean alphabet, depth 1, 124 rows | [Live failure judgment and restart](../internal/launch/kernel.go), [locked stop proof](../internal/remote/launch_stop_proof.go) |

The nine persisted phases are `prepared`, `allocating-session`, `session-ready`, `claim-pending`, `launching`, `prompt-attempted`, `complete`, `failed` and `unresolved`. Absent and unknown represent the initial and unrecognized inputs. A failed attempt can retry only under a new execution ID. The deferred session allocator changes `AllocationState` while preserving `claim-pending`. A deferred allocation in progress blocks a second allocation and entry into launch. The starter flushes the pending marker before the claim and the sent marker before issuing the agent command. An interrupted flush never authorizes the command.

[Transition proofs](../formal/KanderFormal/Proofs/ClientLaunchReceipt.lean) cover every receipt event and show that a sent marker survives any finite sequence of accepted transitions. [Recovery proofs](../formal/KanderFormal/Proofs/ClientLaunchRecovery.lean) connect the snapshot query to the control decision and the automatic failure transition. Authorizing a new rollback after restart requires a matching receipt reread under its exclusive lock, a pending command, no window and either `claim-pending` or `launching`. A live starter can instead establish cleanup from a known delivery outcome, a cleanup verdict and successful closure. Supersession takes precedence over cleanup. A failed observation or evidence of work keeps the executor. The two entries and progress list register 40 theorems in the axiom audit.

[Rollback and takeover release](../internal/launch/launch_abandonment.go) flush a pending operation in the schema-1 result slot before sending it. The key binds the original grant, execution, generation, command evidence and exact update. Recovery replays the original claim receipt to obtain the token without reinstalling the credential. It retries the frozen operation before requiring an active holder. The service receipt must match the task, client, execution, generation and expected settled status. The client then removes only that credential and flushes `failed` with an empty result. The `sendIntent` gate requires a successful flush under the lock at every attempt. This covers a visible file replacement followed by a failed file or directory sync.

After an exact release receives a revision conflict or an expired-ticket refusal, the client reads the execution again. The `refreshRelease` gate requires the same standing holder, a fresh locked stop proof and a pending takeover without an execution address or live observation. The replacement binds the new revision and ticket and must pass the same flush gate. A human edit can advance the evidence cursor. Release preserves the edited document and never restores a card snapshot. If stop evidence is insufficient for the current holder, the client saves `unresolved` and retains the credential. A transient read failure or a different holder cannot authorize replacement. [Receipt and stop-proof recovery tests](../internal/launch/receipt_stop_proof_remote_test.go) exercise these cases against the service.

The joint recovery proof models the pending disk intent, the atomic service mutation and receipt, and credential removal. For an authorized original or refreshed intent, any finite sequence of interruptions during sync, before submission, after commit or after credential removal permits exactly one service mutation and the authorized terminal phase when IO succeeds. This assumes durable service idempotency receipts and eventual access to the original grant. [Receipt/stop-proof tests](../internal/launch/receipt_stop_proof_remote_test.go) and [late-failure tests](../internal/launch/late_failure_test.go) cover lost replies, failed final saves, expired tickets, successor generations, mismatched identities, journal preservation on rejected events, and locked stop proofs compared with real claim recovery. The filesystem, exclusive lock and flush guarantees, execution identity checks, service observations, process and pane operations and interruption callbacks remain Go or external obligations.

## Dismissal and final pane observation

The `dismissWrite` guard in `clientlocalguards` permits a send only from
`prepared` with a live pane. The client flushes `exiting` before sending and
`complete` after success. A missing pane permits direct completion from
either open phase. An uncertain send remains in `exiting` and cannot be
repeated while the pane is live. The worker obtains a second pane observation
after collecting process facts. The `dismissRecheck` guard requires a live
pane in the original container before process termination. The identity
check and pinned process handle remain separate requirements.

# Orchestration Checkpoints and Recovery

`kander coordinator` is a single-shot controlled read/write entry point. It stores the facts needed for orchestration recovery; it neither runs the subscription loop, nor sends notifications, moves cards, changes Git refs, or deletes worktrees.

## Storage, Locks, and Authorization

Each v2 project stores its board in `<server-data>/projects/<project-directory>/project.sqlite`. The current checkpoint lives in `group_documents` under `<group-id>` at path `checkpoint.json`. Each actual update simultaneously publishes a non-overwritable `checkpoints/<revision>.json` historical version inside the same SQLite WAL write transaction (`BEGIN IMMEDIATE`). Readers never see intermediate results, and interrupted writes roll back atomically on restart. The content digest detects accidental corruption; it is not a security boundary against malicious tampering by the same user.

Writes serialize through `project.sqlite`'s `BEGIN IMMEDIATE` write transaction: claim/reconcile confirms the complete member set inside one transaction, avoiding topology changes between discovering members and writing the checkpoint. The checkpoint revision is independent of task revisions, does not increment because of reads, and does not modify task revisions.

reconcile never runs Git while it holds a SQLite transaction, so a subscription read or other writer is not blocked by Git subprocesses. It runs in three steps:

1. Read the facts. Inside a `ReadTx` snapshot, it runs the complete member reconciliation and collects the Git facts each member needs (first-delivery branch heads, the integration of an open wrap-up or of a completed wrap-up with no evidence, and closed review batches). It writes nothing. A failure of the request itself stops here.
2. Verify Git. With the read transaction closed, it verifies the collected facts in member order and keeps each verdict. A cancelled context stops the command.
3. Re-check and commit. Inside a `Write` transaction (`BEGIN IMMEDIATE`) it runs the same reconciliation again, gives each member the verdict of step 2, then publishes the checkpoint and any new wrap-up evidence.

When the board changed between steps 1 and 3, step 3 fails and keeps the checkpoint: a changed member revision returns `board.transaction_conflict`; a checkpoint advanced by a different request returns `board.coordinator_conflict` ("checkpoint CAS: " followed by the revision of the request, the revision of the checkpoint, and the hash of the request next to `last_request_hash`); a Git fact that differs from the verified one behind an unchanged member revision returns `board.coordinator_conflict`. When the same request was committed in between, step 3 follows the replay path and returns that committed checkpoint. Git refs are not protected by board locks, before or after this change.

The coordinator authority contains `owner`, `token`, and `epoch`. A new session uses a unique token and the existing orchestration authorization basis, and CASes the current checkpoint revision/epoch; only one contender succeeds. An old epoch cannot write the checkpoint even if it holds the latest task revision. Retrying with identical claim JSON does not increment the epoch. This authority covers only the checkpoint; it is not a task takeover, integration, notification, or wrap-up-on-behalf authorization.

## Invocation

```text
kander coordinator show 20260908-example-group
kander coordinator claim /absolute/claim.json
kander coordinator reconcile /absolute/observations.json
kander coordinator recover /absolute/request.json
kander coordinator remove-member /absolute/request.json
kander coordinator release --end-execution /absolute/release.json
kander coordinator integrate /absolute/integration.json
kander coordinator integration-show <target-ref>
kander coordinator <claim|reconcile|recover|remove-member|release|integrate> --schema
```

Every coordinator command that takes a JSON file (`claim`, `reconcile`, `recover`, `remove-member`, `release`, `integrate`) also accepts `-` to read bounded JSON from `stdin` and exposes board-free `--schema` discovery (structured JSON with `--json`).

First-claim example:

```json
{
  "group_id": "20260908-example-group",
  "expected_revision": 0,
  "expected_epoch": 0,
  "owner": "coordinator-session",
  "token": "unique-session-token",
  "basis": "the user authorized orchestrating this group; the corresponding decision is recorded",
  "members": ["20260908-example-task"]
}
```

A recovering session runs show first, fills in the actual revision/epoch, and switches to a new token. Do not preempt another active coordinator by claiming repeatedly. The member set is fixed; unknown, missing, or newly added in-group members are all explicitly refused, and the actual contract change must be handled first. The one change a checkpoint takes is `remove-member` (see "Removing an Unstarted Member"): the member set then shrinks, and a claim names the remaining members. New members of external dependency groups continue to be handled by subscription's dynamic-expansion protocol and do not masquerade as members of this group.

reconcile uses the authority returned by show; the member keys must be complete, and each revision comes from the latest `show --json`. The SHAs, revisions, and IDs below are illustrative only and cannot serve as real evidence:

```json
{
  "group_id": "20260908-example-group",
  "expected_revision": 1,
  "authority": {
    "owner": "coordinator-session",
    "token": "unique-session-token",
    "epoch": 1
  },
  "members": {
    "20260908-example-task": {
      "revision": 12,
      "dispatch_id": "fix-round-one",
      "epoch": 1,
      "base": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "delivery_commit": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    }
  }
}
```

An unfinished dispatch does not pass delivery_commit; on completion it must match the atomic completed receipt of the same ID and same epoch. Input cannot be inferred as passing from card state, event times, or similar-looking SHAs. A first delivery without a bound dispatch may provide delivery_commit on its own, but the card must be in review, the card must already record the task branch, and an absolute `cwd` must be provided to check the actual local task-branch HEAD; this only records the delivery and does not prove the group branch has received it.

## Reconciliation over the Same Facts

The initial snapshot, task-update, state-change, heartbeat/attention, and subscription restarts all use the same entry point. Events only trigger re-reads; the subscription process's sequence is not persisted, and seeing a review-working edge is not required.

Each member stores the observed revision, execution cycle, card-state facts, delivery SHA, dispatch ID/epoch/base/revision and pending confirmation/delivery/wrap-up, plus relative intent/integration/dedicated-authorization references. The review part stores the plan ID, batch ID, relative run references, and the existing validators' structural progress. A failed review references output.raw, without fabricating a report.md. The checkpoint does not copy review bodies, does not write dispositions on authors' behalf, and does not produce a semantic PASS.

The complete member set may include backlog/todo cards not yet started; an empty STARTED_AT corresponds to `awaiting_start: true`. When the launcher publishes working and OWNER/STARTED_AT, it only establishes a start attempt; the checkpoint keeps the cycle unbound along with the `start_attempt` ID until the controlled success artifact exists. Claiming again, and snapshots that missed working or the rollback, all use the same evidence path; result confirmation may happen at the same task revision, but is still subject to the checkpoint CAS and to artifact and task-fact validation. Old cards without a start-attempt artifact, and explicit move --owner, continue to be verified against the existing durable metadata; an existing non-empty cycle cannot be arbitrarily replaced. Old schema 1's backlog/todo empty cycles without the awaiting marker, and those without review/dispatch/delivery cursors, can still be upgraded under control; old history is not rewritten.

Start artifacts are published by `project.sqlite` transactions into `group_documents` under `00000000-start-group`, at `<task-id>/`: `current.json` points to the latest attempt, `<attempt-id>/pending.json` stores the immutable attempt, and `result.json` stores the immutable `succeeded` or `rolled-back` result. The start metadata shares a transaction with pending; a legitimate launcher rollback shares a transaction with rolled-back. Success is recorded by launch calling `board.ConfirmTaskStart` after the launch: it writes only the result artifact, does not change the task revision/body, and allows the executor to have already written new records or entered review. The start-attempt ID and revision distinguish retries within the same minute; STARTED_AT alone must not be the only comparison.

The coordinator reads these artifacts inside its SQLite transaction; each step of a retry chain must have the previous attempt's rolled-back result. When only metadata is seen, the success result is missing, or the exit is uncertain, remain awaiting start; do not infer delivery or authorize another executor. A controlled rollback may retract that attempt's provisional observations; after success is confirmed, rollback and arbitrary cycle replacement are refused. An explicit released-binding reclaim is the evidence-backed exception described below. Confirmed facts and new task records are not erased because of a failed old launcher. When the artifacts, the current pointer, or the chain are missing/corrupted, stop explicitly; deleting the pointer while keeping the artifacts cannot downgrade the card to an old card. When the success-result write is interrupted, SQLite rolls back the uncommitted transaction; if the result has not yet been published, remain unknown — success cannot be fabricated from external window state.

An accepted or completed artifact clears the same round's pending confirmation; only completed with a matching delivery clears the same round's pending delivery/wrap-up. Recovery works when the executor completes before notify returns, when a fast round trip happens within one scan interval, or when the subscription/orchestration side restarts and sees only the final snapshot. Repeating the same observation re-verifies the artifacts, keeping the checkpoint revision and transaction count unchanged. A stale card revision fails the request and keeps the checkpoint. An old epoch, wrong round, or wrong delivery blocks that member; see [Member isolation](#member-isolation).

The confirmation deadline comes from the dispatch artifact and cannot be extended because of other events or restarts. heartbeat means the subscription is alive; alive means the session exists; only the task revision and the dispatch receipt provide durable progress. No output does not trigger a restart, alive does not prove progress, and a timeout does not prove exit. The entry point does not automatically send to or recover executors.

## Wrap-up Evidence

board reuses the [Review disposition protocol](review-disposition.md)'s artifact, full-publication, role-requirement, author-disposition, batch-predecessor, mechanical-fix, batch-closure, and execution-cycle validation, then consumes the dispatch's integration binding. launch reuses the integration Git validation and calls review's `VerifyClosedReviewGit` to re-check the actual ancestry relationships and mechanical-change digests in the closed batch. The dependency is one-way: launch → review → board; board does not import review, launch, or notify. launch installs its check in board with `SetWrapUpGitVerifier`.

In v2 the client verifies the Git evidence before sending `kander move <id> done`. The service checks the published integration receipt and completes the move without running Git. For a group with a checkpoint, the next reconcile verifies the member deliveries and integration source in Git and records the immutable witness in `group_documents` under `<group-id>` at `wrap-up-git/<dispatch-id>.json`. The witness binds the dispatch, epoch and integration. A failed verification blocks the member. Later reconciliation can check the recorded witness without fetching the same commits again. Archive cleanup removes the records with the checkpoint. See [Distributed Git integration](distributed-integration.md#recovery-and-completion).

A historical closed batch does not require the current HEAD to still sit on that batch's commits. A legitimate rebase is still validated by the existing patch-correspondence proof; undeclared rewrites and a mismatched final delivery fail. When the original evidence CWD no longer exists after cleanup, an absolute `cwd` pointing to a still-existing repository worktree may be passed to re-prove the same set of commits in the artifacts; the original paths and SHAs are not rewritten.

A completed fix can still be reconciled read-only after the batch target advances and the incremental re-review batch closes, including the recovery window where the wrap-up has not yet been created. The historical path checks the successful run, full publication, predecessor lineage, assignment, and author artifacts; it does not apply the "closed batches are immutable" write gate. Creating or sending a fix still requires an open batch and the current round; a historical completion receipt does not restore send permission. Repeated reconciliation re-verifies all artifacts; when they are missing or corrupted, the existing checkpoint is kept and an error is reported.

Members with no findings only consume published artifacts; no dispatch is made just to copy reports. When some of multiple cards are archived, relative attachments are located by task ID under the actual card state; only a same-round completed together with `done` or `archived/RESULT: completed` finishes that round's wrap-up. Completed cards are not rolled back, and integration is not redone.

Wrap-up on behalf can only consume the dispatch's dedicated wrap-up-only authorization. Reconciliation itself does not grant it. Missing SESSION, unknown delivery, still active, non-zero return, and confirmation or lease timeouts do not individually prove exit; even a confirmed exit must have the old execution epoch isolated by the original dedicated producer. The original author records remain unchanged.

## Failure and Platform Boundaries

The CLI uses a 30-second context, bounding the lock contention of both locked steps, both member loops, and the unlocked Git verification. Underlying OS opens/reads and the `project.sqlite` WAL commit still follow the existing transaction boundaries; the entire command cannot claim a hard wall-clock upper bound. Cancellation leaves no background workers waiting on locks; once publishing has begun, recoverable artifacts are kept, with no mid-way rollback guessing.

When the "Exit" judgment of `snippets/commands/subscribe.md` classes the end of the subscription as a failure (a terminal event, a nonzero exit, an EOF, a status-0 exit with no wake-up event, or an output error), re-reconcile the current facts once; when the facts are valid, rebuild the subscription only once. An end it classes as the wake-up continues the wait loop, and a deliberate stop ends it; neither is a failure. If the server returns `not_ready` with board code `board.transaction_pending`, wait and read once more. Agents do not repair the transaction. If it persists, report it and direct the service operator to `server.log`. For duplicates, reparse points, actual corruption, or unknown artifacts, preserve evidence immediately. Do not delete or rename it or retry indefinitely. Lock-deadline exhaustion is a temporary inability to observe, not a task failure.

Tests separately cover board structure/transactions, real local Git, isolated child-process kills, and fake terminals/Agents. Native Windows and real tmux/herdr/Agent sessions require separate on-machine testing; cross builds and the fake CLI do not substitute for real-machine passes. For the original reproductions and regression mapping, see the [Reproduction acceptance mapping](recovery-regressions.md).

## Execution Ledger and Chain Walk

Every change of `OWNER`, `SESSION`, `WINDOW` or the execution cycle writes a producer record in the transaction of the change. The records live in `group_documents` under the start control group `00000000-start-group`, beneath `<task-id>/`:

| Path | Content |
| --- | --- |
| `current.json` | The current execution record, schema 2. A replaceable pointer. |
| `<record-id>/pending.json`, `result.json` | Immutable originals, as for a start attempt. A claim, reclaim or recover has only `result.json`. |
| `<record-id>/unresolved.json`, `handed-off.json` | Immutable originals of those statuses. |
| `<record-id>/process.json` | The one-time process identity of a record. |
| `transitions/<seq>.json` | Immutable transition records. `seq` is gapless. |

A record has a `kind` (`start`, `claim`, `takeover`, `reclaim`, `recover`) and a `status` (`pending`, `running`, `unresolved`, `rolled-back`, `handed-off`). A transition has a `kind` (`start`, `confirm`, `rollback`, `unresolve`, `adopt`, `handoff`, `claim`, `reclaim`, `recover`, `session-repair`, `window-update`, `process-identity`), its from and to records, cycles, and the old and new `OWNER`, `SESSION` and `WINDOW`. `kander update` cannot reach these paths. The packages that launch and notify write the card fields only through the board entrances; see [Launch, delivery, and terminal cleanup](launch-and-delivery.md).

Reconcile no longer infers transitions from snapshots. For each member it:

1. Reads the chain and requires every link to continue the previous one.
2. Requires the chain to end at the card: the last link names the card's cycle, `OWNER`, `SESSION` and `WINDOW`. This snapshot comparison is a consistency assertion only. A difference means a change no producer recorded, and reconcile fails with `pending start facts changed` or `execution cycle changed without lifecycle handoff`.
3. Finds the mirror's position (`transition_seq`) and accepts everything after it. A skipped reconcile only makes this segment longer.
4. Reads the card's dispatch rounds from `dispatch_seq`, the count of rounds the mirror has passed. Each round before the bound one must be released, settled, or replaced by the next round.

A member whose current record is `pending` or `unresolved` stays waiting: reconcile succeeds and stores no `dispatch` in the mirror, not even the one it held. `dispatch_seq` stops before an open round, so the walk validates that round once a durable result ends the attempt. `PrepareDispatch` refuses such a member, so no new round can bind it. Adoption or takeover ends the wait ([Late Failures](launch-and-delivery.md#late-failures)). A member in `archived/` or `trash/` takes a separate branch that checks only the `RESULT` field and the chain, then copies the last round into the mirror as a record. An archived card whose evidence cleanup removed the records is accepted on its prune receipt. Such a member no longer repeats Git verification.

Coordinator claims and reconciles write the current checkpoint schema. A schema 1 mirror has no position, so the first reconcile selects one by its facts: the observed start attempt, or the last link that reaches its cycle. No match fails with the same errors as before.

A card from before the ledger has no transitions. A reader synthesizes its chain in memory from start attempts, claim lines, and `LIFECYCLE_DECISION` handoffs, and never writes that chain back. The first producer write on such a card continues the sequence after the synthesized links. [Card Transactions](card-transactions.md#6-first-ledger-write-on-a-legacy-card) gives the rules of that write. A stuck schema 1 `pending` attempt opens to a takeover. Old and new binaries cannot share a board: an old binary rejects schema 2 records.

A reclaim of 1.0.0 with no handoff changed the cycle with no record of it. The prefix carries that reclaim as a marked link ([Card Transactions](card-transactions.md#6-first-ledger-write-on-a-legacy-card) gives the conditions). Reconcile passes the cycle change only on a marked link: `lifecycleHandoffs` crosses the marked links of the synthesized prefix and nothing else. A cycle change in a stored link with no handoff, or one that no link reaches, still fails with `execution cycle changed without lifecycle handoff`. The user accepted that the marked change has no decision record. So that it stays visible, every reconcile writes the marked links of the chain to the mirror as `unrecorded_reclaims`, with `from_cycle`, `to_cycle` and `record`. The field is optional in schema 3. A card reclaimed with no attempt and no handoff has no such link: its prefix is one claim link to the card's cycle, so a mirror of an older cycle stays blocked and takes a recovery. Every site that raises this error builds it with `missingHandoffError`, and `blockReason` appends the localized next step to `blocked.reason`: ask the user, then `kander coordinator recover`. The fixed phrase stays in the reason; the error itself, outside a checkpoint, is unchanged.

## Member Isolation

Reconcile judges each member alone, so one failure no longer stops the group. A member that fails keeps its last mirror unchanged and gets `blocked.reason`; the others advance, and the checkpoint is published. A later reconcile judges the member again from that mirror and clears the field when it passes. A stale observation therefore ends with the next correct one, and only a lasting failure needs a recovery. The reason of a refused dispatch round (`wrong dispatch round`, `dispatch base or epoch`, `unbound member cannot acknowledge a dispatch`) keeps that label as its start and then names the round the card binds (dispatch ID and epoch, or no binding) and what the observation gave, with `not given` for a field it left out; the `dispatch base or epoch` reason adds the epoch and base of the dispatch record. A coordinator therefore tells a round it left out from a stale one without reading the card. A value of the observation that equals the coordinator token is written as `<invalid>`. No value that changes between two identical requests is written, so a repeated observation keeps its reason and the checkpoint revision.

These fail the whole request and keep the checkpoint, because they say nothing about one member:

- a stale card revision (`board.transaction_conflict`) and an unfinished transaction;
- a cancelled or expired context;
- stale coordinator authority (the message names the field that differs: owner and epoch with both values, the token only as different), a missing checkpoint (`checkpoint missing`), a checkpoint CAS failure (both revisions), a wrong member set, and board membership integrity;
- Git facts that changed between the verification and the commit.

`coordinator reconcile` reports `result` with the checkpoint: `complete` (exit 0), `partial` (exit 3), or `failed` (exit 1, every member blocked). A refused request prints no JSON and exits 1. `board.CoordinatorBlockedError` is the Go form of `failed`, returned beside the committed checkpoint.

`PrepareDispatch`, `BeginDispatchAttempt` and `AuthorizeDispatchWrapUp` refuse a wrap-up while any member of its group is blocked, so `dispatch prepare`, `notify --kind wrap-up` and `dispatch authorize-wrap-up` all stop there, also on a same-ID retry. An accepted wrap-up that already runs can still complete. A block does not stop other kinds of dispatch.

Checkpoint schema 3 adds `blocked`, `confirmed` and `recoveries`. Schema 4 adds `removals` (see "Removing an Unstarted Member"), omitted while empty. Schema 1, 2 and 3 stay readable and upgrade on the first write. A binary from before schema 4 cannot read a checkpoint of schema 4: rolling back after a group used `remove-member` leaves that group unreadable, so finish or set aside every such group first.

## Audited Recovery

`kander coordinator recover <absolute-request.json>` ends a block that stays. It loosens checks, so it is a last resort: the orchestrator never runs it on its own, and Kander records the decision reference without verifying it.

```json
{
  "group_id": "20260908-example-group",
  "member": "20260908-example-task",
  "expected_revision": 7,
  "expected_epoch": 2,
  "decision": "user decision in session 2026-10-31",
  "reason": "the plain reclaim of an old binary left no handoff"
}
```

Every field is required, and the member must be blocked. The request runs inside a `project.sqlite` write transaction (`BEGIN IMMEDIATE`) with a CAS on the checkpoint revision and the coordinator epoch, so concurrent recoveries have one winner.

The client keeps a private receipt on its host for each request and freezes the call in it before transport (`recoverRemoteCoordinatorMember` in `internal/launch/remote_group_recovery.go`). When the same host retries with the same request file and the receipt holds a frozen call without a result, the client resends that request under the same idempotency key. A retry of a completed recovery returns the stored checkpoint and does not reset again. A transport error, HTTP 408, 429 or 5xx, or an unrecognized error leaves the call pending. Retry the original input on that host to reuse the frozen observation, proof and key. A definitive refusal such as a revision conflict or takeover marks the attempt failed. The next attempt prepares a new call. A damaged or inconsistent receipt stops recovery before transport. Another host, or a request file with a changed field, has no such receipt and makes a new request. When the first request committed, a new request with the same `expected_revision` that passes the service pre-checks (including the valid coordinator lease check) and reaches the checkpoint CAS fails on the checkpoint CAS. After a lost response, `show` lists a committed recovery under `recoveries`.

The column of the member selects the mode:

| Column | Mode | Writes |
| --- | --- | --- |
| `backlog`, `todo` | refused | nothing |
| `working`, `review` | reset | card, ledger, recovery review record, mirror, record |
| `done`, `archived`, `trash` | confirm | mirror, record |

A reset refuses a member with any dispatch binding, including a completed one. It also refuses a current execution record in `pending`: the starter may still run, a reset would make it step aside as superseded, and its executor would lose management. The service checks this first, and the board checks it again under the lock. The refusal of the service names no next step. The ways out are to wait while the starter runs, to keep a running executor with `kander resume --adopt --decision`, or, when the starter and the executor have ended, to take the card over with `kander resume --agent --decision --message`; `rules/snippets/commands/resume.md` states which host can run each. In a project bound to a repository, a card without a delivery also needs `--base <full SHA> --kind sync` for that takeover. The board's refusal of a bound card says to end the binding with `kander dispatch fail`, `cancel`, or `settle`. `fail` and `cancel` refuse a completed round, so a completed round ends with `settle`. An `unresolved` record is not refused for its status: like every reset, it depends on the observation below.

The client prepares that observation before it sends the recovery request. It probes only a member whose execution this host holds: the claim is active, its client is this host, and this host has the matching credential. It probes once, with the `WINDOW` and `SESSION` of that credential, or with its recorded process identity for `foreground` and `console`. A credential with neither a window nor a process identity has no address to probe; the client reads its launch receipt of the execution instead (receipt stop proof, below). It does not search for the session at another address and does not resolve a Codex session from its rollouts. A member whose claim is missing, `lost`, `lapsed`, or `released` is not probed. An active claim of another host, or one without a matching local credential, refuses the reset before any recovery request.

| Observation | Reset | Why |
| --- | --- | --- |
| `alive` | refused, no request | The executor runs. |
| `unknown` | refused, no request | The probe did not finish or could not decide, which proves no stop. |
| `stopped` | proceeds | The recorded process is gone, or the recorded address no longer holds the agent: the pane is gone, or its agent or session identity differs. An executor that moved to another pane reads the same. |
| not probed (claim missing, `lost`, `lapsed`, or `released`), recorded as `unknown` | proceeds | The request records that the predecessor was not probed. The user's decision and the coordinator lease carry the reset. |

A pane probe uses the pane classification of `liveness.ObserveAgentStatus`: `alive` and `alive-orphaned` become `alive`, `stopped` and `identity-mismatch` become `stopped`, and every other result becomes `unknown`. That includes a probe that reaches its limit, an uncertain session identity, and an agent status that cannot be classified.

A credential without a window or process identity can belong to a starter that is still running. The receipt stop proof (`remote.Session.TaskLaunchStopProof`) decides it instead of a pane probe, in this order, without waiting and without creating a file: exactly one valid schema-1 `task-launch` receipt of this host matches both task and execution. A valid receipt for another task sharing the execution ID is ignored without locking it. An unreadable receipt or ambiguous match prevents proof. The matching receipt must have an existing lock file. Acquiring the lock without waiting proves that the starter has ended. The client then verifies that the receipt, read again under that lock, has phase `claim-pending` or `launching`, records no window, and shows that the agent command was never sent (`agent_command` `pending`; the launch writes `sent` before it sends the command). Then the observation is `stopped`, and every other case reads `unknown` with a fixed reason. A receipt from a version that did not record the agent command proves nothing. Such a `stopped` lets the reset of an `unresolved` record go on; a `pending` record is still refused by the service. On Windows the lock of a process that just died can stay held a little longer, so a retry can succeed later. The limit is `liveness.DefaultBatchBudget` (10 seconds). A recorded process identity reads `stopped` after another boot, when the process is gone, or when its start time differs. It reads `unknown` when the identity is incomplete or the observation fails.

A refusal of the client over the executor has a fixed message: the task holder must handle recovery or hand off the execution, or recovery needs a confirmed stopped local execution. It names no address, no count of matches, and no next step. The next steps are in `rules/snippets/commands/coordinator.md` "Rejections". A reset refused over the executor changes no card and no checkpoint, so the same request works afterwards.

Adoption uses the same probe. A `stopped` reading makes adoption refuse and lets a reset go on, so a reset can pass an executor that moved to another pane.

With a `stopped` observation of its own execution, the client takes a service-clock observation ticket and requires the card revision to be the one it read before the probe. The service then requires the holder's private proof, a fresh ticket, and an execution record that is not `pending`, and runs the board reset in the same transaction. For a member that was not probed, the service instead requires a decision, the `unknown` observation, a new audit execution identity, the observed claim generation, no valid lease, and a record that is not `pending`. It records a released audit generation and starts no executor.

A reset writes `STARTED_AT`, a new claim, an execution record of kind `recover`, and a transition of kind `recover` with the decision reference, and retires the old record as `handed-off`. The transition continues the chain, not the card, so it also records a gap from a change no producer recorded, such as the plain reclaim of a binary from before #20. A `review/` card moves to `working/`, because its delivery belongs to the old cycle. `OWNER`, `SESSION`, and `WINDOW` stay; the takeover that follows replaces them and leaves the old container open. A record of kind `recover` has no session of its owner, so plain `resume`, `notify`, and `dismiss` refuse it; plain `resume` and `notify` name `resume --agent`.

The mirror rebinds to the end of the ledger, with no delivery, dispatch, review, handoff, or release cursor. Nothing else invalidates evidence: the new cycle no longer matches the plan, so the done gate needs `rebind_cycles` as after a reclaim. Other members keep their evidence.

The reset also writes `recovery-reviews/<task-id>.json` in the review control group. It names the union of the non-N/A roles of all batches of the plan and of the member's `dropped_roles`, with historical `PM`/`QA` folding to `PMQA` and `CSA`/`Hacker` to `Security`, and the batch position at the recovery. Until a closed batch from that position on requires each role for this member, `review progress` lists `recovery-review:<task-id>` with one `recovery-role:<task-id>/<role>` per missing role, and the done gate refuses. An N/A batch never discharges it. The record binds the member, not a cycle, so a later reclaim does not end it. A sealed plan takes a batch while the record is owed, so an N/A batch that closed first is no dead end. Without this record a recovery could launder a plan into N/A, which the rule for a reclaim allows.

A confirmation writes no card, no ledger, and no review evidence, and needs neither a binding check nor a probe. It sets `confirmed` on the mirror with the recovery ID and the cycle of the card. For that cycle reconcile only updates the revision and the column, and reads nothing else, so a damaged ledger or a failed Git verification stays behind it. The mirror takes the end of the ledger when that is readable. A confirmation loosens no gate of any card.

Each recovery writes the immutable `groups/<group-id>/recoveries/<recovery-id>.json` and adds the same object to `recoveries` in the checkpoint. The record binds the checkpoint revision and the coordinator epoch, and holds the decision, the reason, the blocked reason, and the cycles. Reconcile requires each listed entry to equal its record, and each `confirmed` to name a listed confirmation. `kander update` cannot reach the checkpoint directory, and archive cleanup removes it with the group.

## Removing an Unstarted Member

A checkpoint fixes the member set: a claim cannot change it, `reconcile` checks every card whose `TASK_GROUP` is the group (archived and trashed cards included), and `kander update` refuses to change `TASK_GROUP` of a group that has a checkpoint. A card that has not started and must leave (it depends on work outside the group, for example) would hold the whole group up. `kander coordinator remove-member <absolute-request.json>` takes it out, on the user's decision, as an audited operation like `recover`.

```json
{
  "group_id": "20260908-example-group",
  "member": "20260908-late-task",
  "expected_revision": 5,
  "expected_epoch": 1,
  "decision": "user decision reference",
  "reason": "the card depends on work outside the group"
}
```

All six fields are required; `decision` and `reason` cannot be blank. The request runs inside a `project.sqlite` write transaction (`BEGIN IMMEDIATE`) with a CAS on the checkpoint revision and the coordinator epoch, so a repeated request fails on the revision. In a distributed project it is one group write: the service checks the standing group lease before and after the producer, as for `reconcile`, refuses a member the service holds a claim record for, and answers a retry under the same idempotency key with the first result.

The member must be unstarted: in `backlog/` or `todo/`; `STARTED_AT` empty; the mirror still `awaiting_start` with no recorded dispatch or review; no execution record or start attempt in its ledger; no dispatch binding or round; no review run (`REVIEWS`), review plan, or member exclusion. At least one other member must stay, and no remaining member may list the card as a card ID in `PREREQUISITES`: such an edge would hold the group up for a card outside it. Group references in `PREREQUISITES` never name the group the card is in, so only direct card IDs are read. The removed card's own `PREREQUISITES` may name remaining members; it keeps that line and waits for them as a standalone card. Every other member of the group is untouched, and a blocked one stays blocked.

One transaction does the rest:

| Write | Content |
| --- | --- |
| Checkpoint | The member is deleted, `member_version` is recomputed, `revision` rises by one, `epoch` and `authority` stay, `last_request_hash` is cleared, `schema` is 4, and the removal is appended to `removals`. |
| `claim_hash` | Set to the hash of the removal record, which no claim request can hash to. The claim made before the removal, replayed byte for byte, therefore is not a replay of the new member set; a new claim with the remaining members goes through the revision and epoch CAS. |
| Card | `TASK_GROUP` is emptied, and a group an older card wrote into `DISCUSSION` is removed too, so `TaskGroupFrom` reads empty. A `CONTRACT_DECISIONS` entry records the decision reference and the frozen fields before and after, the way an update with `--contract-decision-file` does; the card lifecycle kernel accepts the contract change on that decision. `kander update` cannot rewrite the section. |
| `groups/<group-id>/removals/<removal-id>.json` | Immutable: the task, the decision reference, the reason, the checkpoint revision and coordinator epoch it was decided on, and `from_task_group`. `show` lists the same object under `removals`. |

Reconcile requires each listed removal to equal its record and the removed card to be out of the member set. Because the card no longer belongs to the group, the membership scan of claim and reconcile no longer counts it, and the card can be picked and started, or grouped again into a group that has no checkpoint with an update that carries a decision. A group with a checkpoint takes no new member, and a started member leaves only through archiving, trashing, or `recover`.

The decision is made by the generated kernel `internal/statemachine/coordinator` (event `removeMember`, proved in `formal/KanderFormal/Machines/Coordinator.lean`): the shell reads the facts above and passes them as Boolean arguments, with the number of blocked members that remain. A refusal answers the first failing fact in a fixed order: the CAS, the checkpoint, the member, its group on the board, whether it started, the last member, the dependents.

## Released Bindings and Authorized Cycle Handoffs

A checkpoint may still name an old dispatch after `dispatch fail|cancel` or `dispatch settle`
removed the card's active binding. Reconciliation accepts an unbound observation only after
verifying that round's terminal state, immutable termination/release originals, card release record, epoch,
base, kind and revision progression. The checkpoint clears its active `dispatch` and retains
a card-relative `released_dispatches` reference. A bare failed/cancelled state string or
missing original cannot authorize the change. Legacy terminal bindings are first released
through the public command with a decision reference; the release preserves the old terminal
facts instead of fabricating a new termination original.

`move working --owner --decision` then publishes the protected `LIFECYCLE_DECISION` handoff.
Both coordinator cycle consumers verify its old/new cycles, released dispatch, nonempty user
decision reference and increasing card revisions. A cycle that never held a dispatch has no
release to cite, so its reclaim writes a dispatchless handoff with an empty `dispatch_id`. A
release is the only way to clear a binding and a bound card rejects `--owner`, so a cycle with
a dispatch always has its own release. The producer and the consumers apply one check
(`verifyDispatchlessHandoff`): no release names the old cycle, and every completed or accepted
dispatch before the handoff was followed by a release or has a settlement original. A plain reclaim that an older binary
already wrote has no handoff. It passes only as a marked link of a synthesized prefix (see above) and stays rejected everywhere else; this change does not repair such a checkpoint. A successful launch original remains
unchanged: its original cycle can reach the new cycle only through those verified handoff
links. The same path supports a manually claimed card without a launch original. Reconciliation
updates the member cycle, retains the start-attempt identity and handoff history, and clears
any previous cycle's delivery from the active cursor. A new delivery still requires the normal
Git or completed-receipt evidence; release and reclaim alone do not establish delivery.

After reclaim, `review progress` reports `requirements-needed` and the complete
`rebind_cycles` map. Extend the existing plan with that map, then reconcile the existing
checkpoint. Its old review batches and originals remain binding. Recovery also accepts a
checkpoint that missed both release and reclaim, validating the same links in one observation.
Optional checkpoint fields preserve schema-1 compatibility; old checkpoints need no rewrite
before reconciliation. Replays revalidate retained release and handoff evidence. Missing or
changed originals, absent handoff decisions, a substituted cycle or regressing revisions
reject without changing the checkpoint. These references record user decisions; they do not
grant the coordinator independent authority to terminate or reclaim an executor.

## Decision Kernels

The client uses `internal/statemachine/clientadoption` for recovery preparation and receipt replay. The board uses three generated kernels, proved in Lean 4 (`docs/formal-verification.md`, "Coordinator Checkpoints and Wrap-Up Witnesses (M12)"): `internal/statemachine/coordinator` decides a claim, a reconcile of the checkpoint, a recovery, and the removal of an unstarted member, and answers the wrap-up refusal; `internal/statemachine/coordmember` decides which new mirror a member accepts, when it keeps its last mirror and blocks, and what a reset or a confirmation does to it; `internal/statemachine/wrapupwitness` decides when the Git witness of a wrap-up is written.

What the kernels take from the shell is a result, never a check: the comparison of the owner, token, and hashes, the board membership and the recovery records, the walk of the execution chain and the dispatch rounds with the verification of their originals (only the chain end, the dispatch position, and the verdict "the chain carries no handoff to the mirror's cycle" reach the kernel), the card lifecycle and ledger checks of a reset, Git, and the liveness probe before a recovery. The order of the checks, the error codes, and the exit codes of `kander coordinator reconcile` (`complete` 0, `partial` 3, `failed` 1, a refused request 1 with no JSON) are unchanged. A reconcile that leaves every member blocked is committed before `CoordinatorBlockedError` is returned.

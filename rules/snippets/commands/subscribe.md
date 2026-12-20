# kander subscribe

## Purpose and users

Observe named cards and their execution state. A subscription grants no right to start or modify a card.

## Syntax

```text
kander subscribe [--follow] [--refresh SECONDS] [--heartbeat SECONDS] --watch <task-id> [--watch <task-id>]...
```

## Arguments

- `--watch <task-id>`: repeat with distinct task IDs. Provide at least one.
- `--refresh SECONDS`: positive finite refresh interval. Defaults to 1.
- `--heartbeat SECONDS`: positive finite heartbeat interval. Defaults to 900.
- `--follow`: keep monitoring after a change.

## Examples

```sh
# Wait for the first change
kander subscribe --watch 20261118-example-task

# Keep watching
kander subscribe --follow --heartbeat 60 --watch 20261118-example-task
```

## Preconditions

Use a registered project and a reachable service. Confirm card identities with `kander show`.

## Effects

The initial snapshot establishes the baseline. By default wait for a subsequent event and finish after that scan. With `--follow`, consume complete JSON lines until stopped. Keep a cursor per process and compare revisions after a restart. Use the runner handle to stop the subscription. A heartbeat or silent terminal does not establish that an agent has stopped. On a read failure recheck the service and the card before acting.

**Waking Up**

- Never end the turn, switch away, or report the cards as watched without a wake-up source: something the runner is certain to deliver to this session at the next event. A background process counts only when the runner reports what wakes you: its exit for a single-event subscription, each output line for `--follow`. A process whose exit or output the runner does not report is not a wake-up source; ending the turn on it stops monitoring until someone wakes the session by hand.
- The wait loop is the default. Start `kander subscribe` without `--follow`, with standard output in a new file. It exits with status 0 after the first wake-up event. Read the file, handle every line, then start the next subscription with a new file.
  - A runner that wakes the session when a background process exits (Claude Code: background Bash, `run_in_background`, which reports nothing before the exit) runs each subscription in the background.
  - A runner with no background wake-up runs each subscription in the foreground within the turn, with `--heartbeat` shorter than its command timeout.
- Use `--follow` only when the runner reports each new output line of a background process (Claude Code: the Monitor tool). When the runner ends or expires that watch, the subscription ends with it: handle that as an exit.
- On each restart of the wait loop, pass `--heartbeat` as the full interval after a `heartbeat` event, and after any other event as the seconds left until the next heartbeat is due, at least the smaller of the interval and 15 (a shorter heartbeat reports unfinished probes as `pending`). The next heartbeat is due at the last `heartbeat`, or at the start of the first subscription of the loop when none came yet, plus the interval. A `--follow` subscription keeps its `--heartbeat` for its whole life, so it always gets the full interval.
- Compare the next snapshot with saved task states, revisions, claim generations and statuses, start orders and flow outcomes. On each restart, check `kander config --json` again for policy changes. Extract the relevant fields only, as a line may reach 1 MiB.
- Stop a subscription only through the runner's handle for it or its own process ID, never by a command-line pattern such as `pkill -f`, which also hits other sessions and the agent's own shell. Never pipe it through a shell filter such as `grep -m1`.

**Reading the event stream**

A subscription is a `kander subscribe` process plus a file, run as the wait loop of "Waking Up". The loop, in order:

1. Start `kander subscribe ...` as "Waking Up" says, with standard output connected to a new file.
2. Read the file from the cursor, handle every complete line, and advance the cursor.
3. Wait for the wake-up of "Waking Up": the process exit in the default mode, a report of new output under `--follow`.
4. While the process runs under `--follow`, go to step 2. When any process ends, apply the "Exit" judgment below: it decides between a new subscription at step 1, the end of the loop, and a reconnect.

- Start: `kander subscribe` writes one JSON object per line to standard output. In the default mode it exits with status 0 after the first wake-up event; with `--follow` it does not exit while it is watching. Start it through an argv array, with no shell command string. When the runner accepts only a command string, pass each argument as its own quoted word and never concatenate card or user data into that string. The file is a new UTF-8 file that this process alone writes, in the system temporary directory or the agent's own scratch directory, never in the kanban board or a task worktree. If the runner backgrounds the process and captures standard output in its own log file, that log file is the event stream. Standard error is diagnostics, not events.
- Read: the cursor is the byte offset, or the count of complete lines already handled. Each read takes only the content after the cursor. Accept a line only when it ends with a newline and parses as one JSON object. Leave a partial trailing line unread until its newline arrives. Advance the cursor only after that line is handled.
- Handle the initial `snapshot` and every subsequent complete line as described below.
- Wait: the wake-up is the one named in "Waking Up". Within a turn, a bounded wait that re-reads only this file past the cursor is allowed. Never poll the board on a timer, and never replace the file with `kander list`, `kander check`, or repeated card reads. No new complete line until the next heartbeat is normal, not a failure. The heartbeat interval is the only periodic check of the executing agents.
- A live process, a background handle, or the runner returning after it backgrounds the process is not an event, and a file that nobody reads does not stop the process. Only reading the file delivers the events. Unread complete lines are pending work: every continuation first handles them.
- Exit, the only judgment of how a subscription ended (every other rule refers here): first read the last complete lines, discard a partial trailing line, and handle the events. Then judge in this order. (1) You stopped it on purpose, in either mode, including the EOF that follows: the loop ends; do not restart, reconnect, or reconcile on account of it. (2) Default mode, exit status 0, and this subscription's file holds a wake-up event after the `snapshot` (in the lines just read or in earlier ones): it is the wake-up, not a failure; continue the wait loop at step 1 with a new file. (3) Anything else is a failure: a terminal event, a nonzero exit, a status-0 exit with no wake-up event (a signal also causes it), an output failure, an EOF, or a `--follow` watch the runner ended. Inspect the failure. If it is safe to reconnect, start a fresh subscription and compare its snapshot with the last complete one.
- A new process writes a new file, and its cursor starts at that file's `snapshot`. Reuse a path only after truncating it. Never append two subscriptions into one file. When the watched set changes, the next default-mode subscription names the new set; stop a still-running `--follow` subscription first, then start the new process and a new file.

**Subscription Events**

- `subscribe` prints one JSON object per line with `schema_version: 1`, a fresh `subscription_id`, `seq` from 1 (local to the subscription, never a restart cursor), `observed_at`, `event`, `tasks`, and `task_revisions` captured with the committed states and documents.
- The initial event is `snapshot`. State differences emit `state-change` with `changed` items (`task_id`, `from`, `to`); revision differences without state differences emit `task-update`; both may carry `updated` task IDs. A same-refresh review-working-review round trip is visible by revision, but revision alone proves no completion. Restart with a new snapshot and compare saved revisions; there is no replay log. Legacy unversioned cards have revision 0.
- The `watch_references` and `watched` fields identify the monitored cards. A successful read has `membership_complete: true` and `read_status: committed`. A terminal `membership-unknown` or `read-error` carries the previous complete task values. Treat them as stale and stop acting on them.
- A read that exhausts the 2-second read budget, and a read the server refuses with `not_ready` and `board_code` `board.transaction_pending` (only servers older than v2.0.0-beta.19 send it), do not end the subscription at once: it emits nothing and retries after `--refresh` seconds until such failures, of either kind, have lasted 30 seconds without a successful read. A terminal `read-error` then carries the status of the failure that ended the window: `read_status: maintenance` (reads timed out) or `read_status: recoverable` (the server kept refusing); both set the incomplete flags and exit nonzero without repair. Check service health and wait for the read to succeed before relying on any new card state.
- Heartbeats are independent of state and task-update events. When monitored `working/` cards exist, the heartbeat carries `liveness` items. Each item has `agent`, `status`, `channel`, `detail`, and `revision`, `identity`, `observed_at`, `age_seconds`, `runtime_state`, `observation_valid`, `collection_state` (`pending`, `complete`, `not-observed`), `collecting`, `stale`, optional `new_window`, using the classifier and result set of `snippets/commands/check.md`. Revision or identity mismatch discards the cached result. Pending or uncollected results stay unknown. An observation older than heartbeat plus 10 seconds is stale and unknown. Ordinary review and completed cards get no liveness. Probes run in bounded batches, so a heartbeat may report cards still `pending`.
- `policy-change` says the project policy changed on the server. It carries the common fields above and `policy_revision`, the new policy revision; its task values are the facts of the same refresh. The subscription writes it after it read the policy again, which already updated the local policy cache, when the server announced a newer policy version or after a cursor reset that changed it; when that read fails, it still writes the line with the revision the server announced and puts a remark on standard error. Handle it by running `kander config --json` again and continuing with its review stages: a new review batch follows the new stages. The branch snapshot of a card already claimed does not change (`snippets/commands/show.md`); the new `git.branch_mode` reaches only cards claimed afterwards. A card that is executing reads the new values at its own next `kander config --json`; never interrupt it with `notify` for a policy change.
- Output is bounded; overflow, oversized lines, broken pipes, or write timeouts terminate the subscription with an explicit error. Consumers discard partial terminal lines and reconcile a new snapshot after reconnecting. Ctrl+C, termination signals, and caller cancellation stop all owned work. A `--follow` subscription does not exit when all cards are done; a default subscription exits after its first wake-up event, and no option exits because all cards are done.

## Distributed project

The service snapshot supplies card revisions, claims and worker observations. A `snapshot-reset` requires comparing the complete snapshot again. A `claim-change` reports changed execution facts in `claims`, and a `start-order-change` reports order ID, task ID and state in `start_orders`. These events and `policy-change` each wake a single-event subscription. Check the current state before acting. A server `cursor` is separate from the position in a local output file.

## Output

A completed or interrupted chain publishes a localized `summary` and a `report_command` in the member flow. The summary states delivery, dismissal progress, cleanup and elapsed time.

The optional `flows` map tracks changes to authorization, schedule, neighbors, outcome, recovery and cleanup even at the same card revision.

- One JSON object per line on standard output, as described above. Standard error carries diagnostics only. With `--json` the lines are the same and every diagnostic on standard error is one JSON line: `{"notice":{"code":...,"message":...}}` for a remark, `{"error":{"code":...,"message":...}}` for a failure. A failure before the first line leaves standard output empty and writes one error object. A failure after output started keeps the lines already written and ends standard error with one error object; the exit status is the same as without `--json`.

## Rejections

- A nonexistent or duplicate target fails before subscribing.
- A missing `--watch` option, missing value or unknown option is a usage error.

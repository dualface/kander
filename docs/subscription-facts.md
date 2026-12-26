# Subscription committed facts

`kander subscribe --watch <task-id> [--watch <task-id>]...` monitors distinct task IDs in the bound project. A subscription grants no execution authority. Use `--follow` for continued monitoring. Set `--refresh` and `--heartbeat` in seconds (defaults 1 and 900).

## Events and revision

Each JSON line carries an event, subscription identity and sequence, observed time, task states and revisions. The initial `snapshot` establishes the baseline. Compare per-task revisions for changes within a state and use `changed` for transitions. The `claims` map records public execution status. The optional `flows` map reports authorization, scheduling, predecessor and successor IDs, cleanup, recovery and final summary details. Compare these fields even when the task revision stays unchanged.

A service cursor reset requires a fresh snapshot. State and claim changes can be coalesced. Never infer a complete delivery, a successful review or a stopped agent from a column alone. Confirm the relevant card, claim, review and delivery before acting.

## Exiting After the First Event

`kander subscribe` without `--follow` is a single-event subscription: it writes the `snapshot`, then exits with status 0 after the first wake-up event. `--follow` keeps the continuous behavior: the subscription writes events until it is stopped, ends with a terminal event, or fails. A runner that wakes its agent only when a background process exits can wait on a single-event subscription without a shell pipe; each restart writes a new `snapshot`, which the consumer reconciles against its saved revisions as after any reconnect.

- Wake-up events include `state-change`, `task-update`, `heartbeat`, `snapshot-reset`, `claim-change`, `policy-change`, and `start-order-change`. Check `updated` for affected task IDs. The `start_orders` records carry `order_id`, `task_id` and `state`.
- The scan that writes a wake-up event is completed first. Every event of that scan is written, in the usual order, and the output worker finishes writing the queue before the process exits, so the last line is complete. The exit status is 0 unless the output fails, as for a continuous subscription.
- Terminal events (`membership-unknown`, `read-error`), output failures, signals, and cancellation end both modes in the same way, with the same output and exit status.
- The events, their fields, `schema_version`, and the event order do not change with `--follow`.
- The heartbeat interval restarts with every new subscription. When other events keep ending the subscription, a heartbeat may not come for a long time; a consumer that needs the heartbeat on its original schedule passes the remaining time as `--heartbeat`.

## Bounded Probing and Output Lifecycle

For service snapshots the client reads worker observations from the claims, using the [server clock and lease lifetime](board-snapshot.md#claim-and-agent). These reports have `channel: "server"`. A lost lease alone leaves agent presence unknown. The subscriber never needs to open a remote terminal.

The local storage harness uses a separate probe batch. Scanning does not wait for the external Agent CLI; the first liveness collection batch starts after the initial snapshot is enqueued, and subsequent heartbeats start the next batch once the previous one has ended. Each invocation reuses `ClassifyTasksContext`'s default total budget of 10 seconds and concurrency of 4. A subscription holds at most one in-flight collection batch, one completed-result slot, and one cache, and does not pile up more probe batches because of refresh or heartbeat backlog.

Heartbeats carry over `agent/status/channel/detail` and add the following fields:

- `revision` and `identity`: this card revision and the request identity; a result is consumable only when both match.
- `observed_at`, `age_seconds`: the real collection end time and the age at heartbeat generation; the time is omitted when there was no collection.
- `status`: the result set of [`kander check`](check-command.md#liveness-results): `alive`, `alive-orphaned`, `stopped`, `drifted`, `identity-mismatch`, `unprobeable`, `unknown`. A `foreground` or `console` card is classified by its process identity.
- `runtime_state`, `observation_valid`: reuse the batch collection facts; ready and business progress are not derived from alive.
- `collection_state`: `pending` means the current revision has no result, `complete` means a collection was attempted, `not-observed` means the batch did not actually collect; `collecting` independently indicates whether the subscription has a batch running.
- `stale`: true when the cache age exceeds heartbeat plus 10 seconds, at which point status/runtime_state become unknown and observation_valid becomes false; the original observation time and age are preserved and do not masquerade as a fresh observation.
- `new_window`: preserved when there is a reverse-lookup address suggestion; not written back to the card.

When the revision or SESSION/WINDOW/OWNER/STARTED_AT changes, old results are discarded and pending/unknown is output. Even while other cards keep changing, heartbeats still report the current cache on their independent clock. pending is allowed while a slow batch has not ended; that kind of unknown must not be treated as the Agent having stopped. Result coverage and the input set are both O(number of watched cards), not an unbounded history queue; after a single batch's total budget is exhausted, undequeued items stay unknown.

Output has a single worker, with at most 16 lines queued plus one more line being written out; each line is at most 1 MiB (including the newline). Each line's 2-second deadline is counted from enqueue and includes queueing time. A full queue, an oversized single line, a short write, a broken pipe, or a write timeout each report an explicit error and end the subscription, rather than dropping events and continuing to fake a complete stream. Exit may leave lines not yet written out or a partial final line; consumers parse only complete JSON lines and re-verify snapshot/revision after reconnecting. The heartbeat interval starts after the snapshot/heartbeat is enqueued, without waiting for the consumer to read; slow consumers keep FIFO within the limits. A `--follow` subscription does not exit when all watched tasks are done; the consumer still decides when to stop. A default subscription exits after its first wake-up event (see "Exiting After the First Event"). No option exits because all watched tasks are done. stderr writes for error diagnostics are likewise limited to 2 seconds; even when stdout/stderr point at the same stopped-reading pipe, there is no second unbounded wait because of diagnostics. When the diagnostic cannot be written out, failure is signaled by a non-zero exit, waiting in the worst case one extra diagnostic deadline beyond the output failure.

`subscribeContext` accepts the caller's context; the old `Subscribe` keeps the stop-channel wrapper, and closing stop returns success. The CLI treats Ctrl+C as a normal exit, and POSIX also handles SIGTERM/SIGHUP; Windows handles the console Ctrl+Break, close, logoff, and shutdown notifications that Go exposes. A forced kill does not run cleanup hooks. All normal exit paths cancel and wait for the probe worker, the output worker, the stop-channel adapter, and the platform cancellation callbacks, abandoning no blocked goroutines. Read-lock contention also reuses the caller's context and the original 2-second read deadline.

A custom `io.Writer` must implement `ContextWriter.WriteContext`, returning after cancellation and leaving no background writes behind; an ordinary non-cancelable Writer is refused before the first write. `bytes.Buffer`, `strings.Builder`, and `io.Discard` remain compatible. During the call, the output target is owned exclusively by the subscription; the caller must not concurrently write, close, or modify descriptor attributes. An implementation that violates the ContextWriter contract cannot obtain the exit guarantee.

The platform adaptation boundaries are as follows:

- POSIX: nonblocking is enabled on the passed-in file descriptor, checking cancellation/deadline every 5ms on EAGAIN; a full pipe is not waited on, the original file status flags are restored after the writer joins, and the caller's file is not closed. Descriptor duplicates share these flags, so the caller must also constrain the use of aliases.
- Windows: deadline-capable overlapped files use the Go poller and write deadlines; synchronous handles write on a pinned OS thread, are canceled with CancelSynchronousIo, and the cancellation thread is waited on until it joins. The race between the cancellation request and entering the write call is covered by 5ms retries. The console keeps Go's Unicode write-out. [Microsoft's cancellation contract](https://learn.microsoft.com/en-us/windows/win32/api/ioapiset/nf-ioapiset-cancelsynchronousio) does not guarantee that every kind of kernel I/O completes immediately; the implementation retains and waits for real completion and does not fake reclamation.

File opens, ordinary disk/network filesystem I/O, driver responses, process creation/reaping, and system scheduling remain under OS control; the deadlines above are not a hard real-time guarantee for uncancelable kernel operations. JSON encoding happens before the single-line size check and still requires temporary space proportional to the current watch set. Automated tests use a temporary kanban and a fake CLI; real terminals, real tmux/herdr/Agent, native Windows, and cross-compilation results must each be recorded separately.

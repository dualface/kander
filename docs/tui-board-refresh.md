# TUI Board Refresh and Targeted Reads

The v2 TUI opens a server session before starting Bubble Tea. [The remote adapter](../internal/tui/remote.go) loads the board through `Session.ListView` and individual cards through `Session.TaskView`. A failed board read can fall back to a stale private snapshot. The client reads no server card files.

## Storage APIs and display fields

- `BoardPayload` / `BoardPayloadContext` capture every committed card under shared locks and build list summaries. Invalid-entry check warnings stay suppressed; journal advisories return in `warnings`.
- `TaskPayload` / `TaskPayloadContext` use `ScanTargets`: they still enforce path safety, duplicate IDs of the requested card, LANGUAGE/SIZE (including historical form), and pending-transaction rejection, but they do not open unrelated card bodies.
- The local storage harness calls these APIs. Callers that need lock-wait cancellation pass a context; the context bounds lock acquisition, not every OS read.

The remote board reads explicit difficulty, risk and scale from list summaries
or their cached copies. Detail reads them from the card header. Both display
the values in that order (for example, Hard / High / M). If any value is
missing or invalid, including in older snapshots, the localized SIZE label
remains visible. Narrow columns prioritize the label and group over time and
type. Changing just one assessment field invalidates the board snapshot.

## Asynchronous TUI scheduler

Periodic refresh (`r` / the refresh interval), opening or updating a detail, and start-result recovery queue dedicated board/detail reads. They do not occupy the single `pendingWork` slot used by start, Issues, chat, task-action writes, or focus.

- Board and detail are separate kinds: at most one in-flight read of each kind.
- A fresh board request (manual refresh, start result) coalesces onto an in-flight read so the later generation is applied. Periodic ticks do not pile extra reads while one is in flight.
- Each result carries a sequence. A stale board snapshot cannot replace a newer operation result; a detail result for a previous card cannot land after the selection changes.
- A running task-action write invalidates in-flight board reads and blocks new UI board reads until the write worker finishes. The write worker still loads a fresh payload on both success and failure.
- Every Issue import result cancels any older board read, invalidates the affected summary (or the full cache when no task ID is available), and queues a fresh board read before checking whether its Issues overlay or request sequence is still current. Closing the overlay or superseding the request therefore cannot suppress board recovery after an import write.
- A failed read keeps the last valid snapshot (or open detail) and sets the existing refresh/detail error string.
- Quit and closing a detail cancel the reads this session owns.

Keyboard, mouse, and resize continue to flow through `Update` while a read is in flight, except where an existing popup already captures input.

## Agent status observation

For a remote execution the board uses the worker observation carried by the claim. A stale cached board suppresses local routing and marks any stored observation unknown. See [Claim and agent](board-snapshot.md#claim-and-agent) for the local identity and lease checks.

For local observations, the board marks each `working/` or `review/` card whose `WINDOW` names an `AgentIdentity` terminal (herdr, luvus) with the state of its executing agent. Summaries carry the raw `SESSION` and `WINDOW` values, so the TUI still parses no card file.

- One observation calls `liveness.ObserveAgentStatus` for every such card. It lists each backend that declares `agent_list` once, probes `PaneFacts` only for a pane missing from that list or a backend without it, and never runs a reverse lookup. A failed list marks only that backend's cards unknown.
- The classification follows `kander check`: a gone pane, another agent or a different session is lost; an undecidable session or an unclassifiable status is unknown; a pane without a reported session shows its status. `working` shows working, `blocked` blocked, and `idle` or `done` (the agent finished its turn) waiting for input. An agent that does not report OSC 7501 on herdr-core, proved by its session marker, has the runtime state `unreported` and shows its own mark `◌` (no status reports) instead of the unknown mark `?`; it never counts as blocked.
- Automatic observations start every 5 seconds, a fixed constant independent of `tui.refresh`; `r` queues one immediately. At most one is in flight and a queued one starts after it. Without observable cards nothing starts, so no terminal process runs.
- The observation runs outside `Update`, carries a sequence, and a result whose sequence is not the in-flight one is dropped. Quit cancels it.
- A status is shown only while the card keeps the `WINDOW` it was observed at. The card title starts with the mark, the panel title (or, on a narrow board, its state tab) adds the blocked count, and the detail view shows the status, observation time and the sanitized reason in the separator row, so neither the card nor the detail geometry changes.

## Storage summary cache

`SummaryIndex` is a display cache owned by `internal/board`, isolated by a canonical board root (`Abs` + `Clean`, no symlink follow). It is not an authorization source: start, pick, archive, trash, and other writers still use `ReadSnapshot` / `Expect` / CAS.

- The retained storage harness binds `GetBoard` / `GetBoardCtx` to `SummaryIndex.View`; its detail view uses `TaskPayload`. Switching board roots closes the previous index; quit closes the current one.
- First load and a full `Invalidate()` rebuild run a coordinated scan (shared board lock, per-card locks, pending-journal rejection) and parse every committed card. Summaries and sort order match uncached `BoardPayload`.
- A later incremental `View` compares fingerprints (state, path, file vs directory form, revision, size, mtime, volume, file index) and rereads a body only for new, dirty, or fingerprint-changed cards. Unchanged incremental rounds reuse the last sorted `Tasks` slice and do not parse. Deleted IDs are dropped; the map holds only live cards.
- Strong verification starts at most every `max(60s, TUI refresh interval)`. `SetStrongEvery` follows live TUI `RefreshSecs` changes. That pass rereads bodies and checks SHA-256 so same-size/same-mtime edits surface. It does not claim zero body reads. If hashes match, the sorted result may still be reused.
- Fingerprint-visible external add/delete/move/replace appears on the next successful incremental scan. A content edit that preserves every fingerprint field appears on the next successful strong pass.
- `Invalidate(ids...)` marks those IDs (or the whole index when called with no IDs) and bumps a generation so an in-flight scan cannot publish. Scan I/O runs without the index mutex; `Invalidate` and `Close` return without waiting for it. TUI start, pick, return to backlog, archive, and trash call it on completion, including failure and rollback, then request a coordinated refresh. In-flight board reads still follow the generation/sequence rules above.
- A pending prepared journal, unreadable card, duplicate-ID/path failure, canceled/incomplete scan, or shared-lock close failure returns an error and does not publish a mixed generation as a fresh success. The TUI keeps the last valid snapshot and shows the existing refresh error. The cache is memory-only: no SQLite, watchers, or extra config keys.

## Distributed event wakeups

Normal client TUI sessions use REST. Each session has one cancellable 25-second event poll with a 30-second request budget. It starts from the cursor of the latest successful board snapshot, separately from pending terminal work and board/detail reads. Events invalidate the display; they never apply card changes directly.

A change or cursor reset queues the existing asynchronous snapshot reader. Polling pauses until that snapshot arrives. A reset response does not advance the saved cursor: changes between that response and the full snapshot remain visible. The next poll starts at the snapshot's cursor. In-flight reads retain the existing sequence and write exclusion guards.

A failed event endpoint backs off for two seconds, even when list reads still succeed. An offline cached snapshot remains explicitly stale and triggers bounded snapshot retries rather than polling its old cursor. Periodic refresh remains a fallback for service-clock lease expiry and read recovery.

Quit cancels the UI's event, board, detail and observation requests. It does not cancel the independent worker. HTTP tests verify that the same generation continues renewing after UI shutdown without changing the card revision.

## Project policy refresh

The TUI keeps the [project policy](project-policy.md#propagation) of its process current with one more scheduler beside the event poll, the board and detail reads, and pending terminal work: one policy request at a time, with a 15-second budget, a write before a read, and none blocks `Update`.

- An event page asks for a read when it is a reset, when it carries a `project_policy_changed` event above the revision the process knows, or when its own `policy_epoch`/`policy_revision` is newer than that. A repeated or late event at or below the known revision asks for nothing. The page version covers an event the poll skipped when it continued from the cursor of a later board snapshot.
- A read uses the policy refresh function: it writes the policy cache and the configuration of the process (the remote session and the policy `config.Load` uses in the process). A failed read shows a board notice and keeps the previous values; the next event or reset reads again. A failed cache write is a notice too, and the next event page reads again whatever its version, so the cache catches up.
- An Options session takes the policy the process knows when the session is installed, not when its load started.
- An open Options panel shows the new values at once when it has no unsaved policy edits: the open page is rebuilt with its focus kept, and an open workflow chart is drawn again. With unsaved policy edits the panel keeps them and the revision they started from, and shows that the policy changed on the server.
- Saving Options queues the policy write of its session; the write is built when it starts, from the edits and the revision they started from at that moment, so a second save waits for the first answer. The answer applies only to the session that sent it, and an edit made while it ran stays unsaved; the host values of the same save are written to the files as before, and each part reports its own result. `policy_revision_conflict` queues a read that drops the policy edits and shows the server values.
- Quit cancels the policy request.

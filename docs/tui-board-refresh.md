# TUI Board Refresh and Targeted Reads

The v2 TUI opens a server session before starting Bubble Tea. [The remote adapter](../internal/tui/remote.go) loads the board through `Session.ListView` and individual cards through `Session.TaskView`. A failed board read can fall back to a stale private snapshot. The client reads no server card files.

## Display fields

The TUI reads exclusively through the server REST session (`Session.ListView` and `Session.TaskView`); no local storage harness or in-process board summary cache is attached.

The remote board reads explicit difficulty, risk and scale from list summaries
or their cached copies. Detail reads them from the card header. Board cards
abbreviate card type (`Feature`→`Fe`, `Bug`→`Bu`, `Chore`→`Ch`, `Research`→`Re`;
other types stay verbatim), difficulty (`routine`→`Ro`, `standard`→`St`,
`hard`→`Ha`, `frontier`→`Fr`), and risk (`low`→`Lo`, `medium`→`Me`, `high`→`Hi`,
`critical`→`Cr`) with single-letter scale (`S`, `M`, `L`) joined by `/` without
spaces (for example, `Fe/Ha/Me/M`). If any assessment value is missing or
invalid, including in older snapshots, the localized `SIZE` label replaces
difficulty, risk, and scale while the type still uses its abbreviation. The
detail view retains the full type, difficulty, and risk names (for example,
`Hard / High / M`). On both board cards and the detail metadata row, cards with
no owner and no `active`, `lapsed`, or `lost` claim omit the unassigned
placeholder; cards with an empty owner and such a claim display only the claim
host without `@`. Narrow board columns omit type first and then time, keeping
the assessment label (and executor when space allows) within the content width.
Changing just one assessment field invalidates the board snapshot.

When any card occupies `handed_off`, the board shows the `Handed Off` column alongside the active columns. Board cards always display their metadata row as the third line and append a sanitized fourth flow status line only when `Flow.Role` is not `standalone`, `Flow.Reason` is non-empty, or `Flow.Start` is present with a state other than `confirmed`; cards without that status line stay three lines tall with one blank line between adjacent cards. Column scrolling, paging, click and drag selection, and narrow stacked panel heights account for mixed three-line and four-line cards. Cards participating in a shared-worktree handoff chain also render their flow details in the detail view, display the durable `handoff_report` when available, and starting a shared handoff card from the `m` action menu previews and confirms authorization for all remaining unstarted stages in the chain.

## Asynchronous TUI scheduler

Periodic refresh (`r` / the refresh interval), opening or updating a detail, and start-result recovery queue dedicated board/detail reads. They do not occupy the single `pendingWork` slot used by start, Issues, chat, task-action writes, or focus.

- Board and detail are separate kinds: at most one in-flight read of each kind.
- A fresh board request (manual refresh, start result) coalesces onto an in-flight read so the later generation is applied. Periodic ticks do not pile extra reads while one is in flight.
- Each result carries a sequence. A stale board snapshot cannot replace a newer operation result; a detail result for a previous card cannot land after the selection changes.
- A running task-action write invalidates in-flight board reads and blocks new UI board reads until the write worker finishes. The write worker still loads a fresh payload on both success and failure.
- Every Issue import result cancels any older board read and queues a fresh board read before checking whether its Issues overlay or request sequence is still current. Closing the overlay or superseding the request therefore cannot suppress board recovery after an import write.
- A failed read keeps the last valid snapshot (or open detail) and sets the existing refresh/detail error string.
- Quit and closing a detail cancel the reads this session owns.

Keyboard, mouse, and resize continue to flow through `Update` while a read is in flight, except where an existing popup already captures input.

## Agent status observation

For a remote execution the board uses the worker observation carried by the claim. A stale cached board suppresses local routing and marks any stored observation unknown. See [Claim and agent](board-snapshot.md#claim-and-agent) for the local identity and lease checks.

For local observations, the board marks each `working/` or `review/` card whose `WINDOW` names an `AgentIdentity` terminal (`herdr-core`, `herdr`, `luvus`) with the state of its executing agent. Summaries carry the raw `SESSION` and `WINDOW` values, so the TUI still parses no card file.

- One observation calls `liveness.ObserveAgentStatus` for every such card. It lists each backend that declares `agent_list` once, probes `PaneFacts` only for a pane missing from that list or a backend without it, and never runs a reverse lookup. A failed list marks only that backend's cards unknown.
- The classification follows `kander check`: a gone pane, another agent or a different session is lost; an undecidable session or an unclassifiable status is unknown; a pane without a reported session shows its status. `working` shows working, `blocked` blocked, and `idle` or `done` (the agent finished its turn) waiting for input. An agent that does not report OSC 7501 on herdr-core, proved by its session marker, has the runtime state `unreported` and shows its own mark `◌` (no status reports) instead of the unknown mark `?`; it never counts as blocked.
- Automatic observations start every 5 seconds, a fixed constant independent of `tui.refresh`; `r` queues one immediately. At most one is in flight and a queued one starts after it. Without observable cards nothing starts, so no terminal process runs.
- The observation runs outside `Update`, carries a sequence, and a result whose sequence is not the in-flight one is dropped. Quit cancels it.
- A status is shown only while the card keeps the `WINDOW` it was observed at. The card title starts with the mark, the panel title (or, on a narrow board, its state tab) adds the blocked count, and the detail view shows the status, observation time and the sanitized reason in the separator row, so neither the card nor the detail geometry changes.

## Distributed event wakeups

Normal client TUI sessions use REST. Each session has one cancellable 25-second event poll with a 30-second request budget. It starts from the cursor of the latest successful board snapshot, separately from pending terminal work and board/detail reads. Events invalidate the display; they never apply card changes directly.

A change or cursor reset queues the existing asynchronous snapshot reader. Polling pauses until that snapshot arrives. A reset response does not advance the saved cursor: changes between that response and the full snapshot remain visible. The next poll starts at the snapshot's cursor. In-flight reads retain the existing sequence and write exclusion guards.

A failed event endpoint backs off for two seconds, even when list reads still succeed. An offline cached snapshot remains explicitly stale and triggers bounded snapshot retries rather than polling its old cursor. Periodic refresh remains a fallback for service-clock lease expiry and read recovery.

Quit cancels the UI's event, board, detail and observation requests. It does not cancel the independent worker. HTTP tests verify that the same generation continues renewing after UI shutdown without changing the card revision.

## Opening Options

After initial setup, Options opens as soon as it loads the configuration. Agent version checks run in the background. Execution agents are listed immediately. Reviewer fields show the current selection until the checks identify usable reviewers. Results update the choices in place, preserving the active tab, focus and pending edits. Closing Options or quitting cancels the checks. A reopened panel ignores late results from the previous session.

Initial setup still checks for a usable execution agent and reviewer before choosing defaults.

## Project policy refresh

The TUI keeps the [project policy](project-policy.md#propagation) of its process current with one more scheduler beside the event poll, the board and detail reads, and pending terminal work: one policy request at a time, with a 15-second budget, a write before a read, and none blocks `Update`.

- An event page asks for a read when it is a reset, when it carries a `project_policy_changed` event above the revision the process knows, or when its own `policy_epoch`/`policy_revision` is newer than that. A repeated or late event at or below the known revision asks for nothing. The page version covers an event the poll skipped when it continued from the cursor of a later board snapshot.
- A read uses the policy refresh function: it writes the policy cache and the configuration of the process (the remote session and the policy `config.Load` uses in the process). A failed read shows a board notice and keeps the previous values; the next event or reset reads again. A failed cache write is a notice too, and the next event page reads again whatever its version, so the cache catches up.
- An Options session takes the policy the process knows when the session is installed, not when its load started.
- The Global tab keeps its file values and pending edits throughout a project policy refresh. The Project tab shows the new values at once when it has no unsaved policy edits. The open page is rebuilt with its focus kept, and an open workflow chart is drawn again. With unsaved policy edits the panel keeps them and the revision they started from, and shows that the policy changed on the server.
- Saving Options queues the policy write of its session; the write is built when it starts, from the edits and the revision they started from at that moment, so a second save waits for the first answer. The answer applies only to the session that sent it, and an edit made while it ran stays unsaved; the host values of the same save are written to the files as before, and each part reports its own result. `policy_revision_conflict` queues a read that drops the policy edits and shows the server values.
- Quit cancels the policy request.

## Project overview

Pressing `p` on the board (including on an empty board with the welcome overlay) opens a standalone full-screen project overview across all open projects on the connected server. Each project renders as a card showing counts for `backlog`, `todo`, `working`, and `review` (`handed_off`, `done`, `archived`, and `trash` are excluded from the four counts). Pressing `p` or `Esc` returns to the board with its search filter, valid focus, and scroll positions intact.

- The overview loads asynchronously through `Session.Client.Projects` and one consistent per-project `Project.ListWithOptions` summary query, converting kept tasks (`backlog`, `todo`, `working`, `review`) through `remote.TaskSummaryFromAPI` without loading card documents, setting local `Session`/`Window`, rebinding the active project, modifying board state, writing the board cache, or probing local terminals.
- Project fetches run with bounded concurrency (`4` workers), a 15-second total budget, and an 8-second per-project budget. A single read transaction per project avoids losing or double-counting tasks that transition between states; paginated responses deduplicate within a project by higher revision then observation order, while identical task IDs in different projects stay isolated by project ID and are counted separately.
- Server-reported claim state and observations (`remote.ClaimAgent`) determine the blocked count across `working` and `review` tasks; when greater than 0, the card shows `!<count>` next to the `working` count. Local board terminal observations are never borrowed across views.
- The overview scheduler runs only while the view is open, coalesces manual `r` refreshes onto an in-flight read, refreshes automatically on the configured `tui.refresh` interval, cancels in-flight reads on close or quit, and drops stale responses by both screen instance and request sequence.
- Failed project reads render the sanitized error and a retry hint inside that project's card and include the failed count in the summary line while keeping all successful projects visible. A failed project-list refresh retains any prior snapshot with a stale warning and retry hint.
- Above the card grid, the summary line shows the project count, the four state totals, and any failed/stale count; the sort bar below it lists the four sort modes (`In flight`, `Unstarted`, `Recent`, `Name`) with the active mode highlighted and clickable.
- Cards have a minimum width of 32 columns, a fixed height of 4 rows, and a 1-column horizontal gap, placed in as many columns as fit (at least 1) via `columnGeometry`. Each card reuses `panelTop`, `panelRow`, and `panelBottom`: the title shows the sanitized project name (prefixed with `●` for the current project, badged with `★` when pinned, and suffixed with the unregistered tag for non-current projects without a local checkout, truncating the project name before markers), and the two content rows pair `backlog`/`todo` on the left with `working`/`review` on the right (dimming zero counts and clipping state labels before numbers so three-digit counts stay intact at 32 columns across all five languages).
- Pressing `Space` pins or unpins the selected project. When at least one listed project is pinned, the grid splits into `Pinned` and `Other` groups with headers and counts; otherwise no group headers are shown. Pressing `s` cycles the four sort modes (`in_flight` -> `unstarted` -> `recent` -> `name` -> `in_flight`), and clicking a sort label selects it directly. Both groups share the active sort mode, with case-insensitive name and project ID tie-breakers:
  - `in_flight` (default): `working + review` descending, then `backlog + todo` descending; failed projects sort after projects with any counted task and before zero-task projects.
  - `unstarted`: `backlog + todo` descending, then `working + review` descending; failed projects sort after projects with any counted task and before zero-task projects.
  - `recent`: latest `created_at`/`started_at`/`completed_at` timestamp across all tasks of the project descending; failed projects sort after timestamped projects and before untimestamped projects.
  - `name`: project name ascending, without separating failed or empty projects.
- Sort mode and pinned project IDs persist in `<client-home>/tui-projects.json` (`{"schema":1,"sort":"in_flight","pinned":[...]}`), surviving TUI restarts and project switches. Each save re-reads the file, applies only the current change, preserves pinned IDs not present in the current project list or saved by other terminals, and writes atomically via `fs.WriteBytesAtomicInherited`. Unparseable files fall back to defaults and are replaced on the next save; files with a higher `schema` use defaults and refuse writes with a footer notice without modifying the file; valid-schema files with an unknown sort value fall back to `in_flight` while keeping pinned IDs; I/O write failures keep the in-session change active and report the reason in the footer without altering the file.
- Exactly one project card is selected when projects exist, styled with the board's focused panel border while all other cards use the unfocused border. Opening the overview selects the current project (or the first project when none is current). `←`/`→`/`h`/`l` and `Shift+Tab`/`Tab` move in display order without wrapping; `↑`/`↓`/`k`/`j` move to the same column in the adjacent row (clamping to the last card of a shorter row) without wrapping. `PgUp`/`PgDn` (`Ctrl+B`/`Ctrl+F`) and the mouse wheel preserve the selection while any row of the selected card remains visible, otherwise select the first visible card when scrolling down or the last visible card when scrolling up; `Home` and `End` jump to the first and last project. Left-clicking (press and release at the same cell) selects a card or clicks a sort label. Refreshes, pin toggles, and sort changes preserve the selected project by ID, falling back to the same index (clamped to the last project) if that project disappears.
- Local checkout registration matching reads `host.json` once after loading the project list (a read error treats every project as unregistered without failing the overview): a project matches when a registration has the same effective project ID (`reg.EffectiveProjectID()`), the same server origin (`config.PolicyOrigin`), and an existing directory as `root` (picking the newest `registered_at` among multiple existing directories). The current project never shows the unregistered tag.
- Pressing `Enter` on the current project closes the overview and leaves the board untouched. Pressing `Enter` on an unregistered non-current project does not switch and shows a footer hint directing the user to run `kander` in that project's checkout directory. Projects whose overview read failed follow the same registration rules.
- Pressing `Enter` on another registered project requires no other pending work in flight (tracked by a unified `workInFlight` counter incremented when `takePending` dispatches `pendingWork` and decremented only when that dispatched result returns, ignoring non-`pendingWork` `workMsg` results) and `focusRunning == false`; otherwise it displays a busy hint. When clear, it opens the new project session asynchronously (`config.LoadFor`, verifying that the checkout's server origin matches the current session before connecting, a 15-second timeout budget that ends the switch wait and rejects late successes as `DeadlineExceeded` without killing a starting standalone local server while preserving explicit `Esc`/`p`/`q` cancellation propagation into startup cleanup via `servicectl.WithCancelParent`, `remote.OpenWith` with `StopAfterStartDeadline: true` so a late local server startup past the switch budget aborts before version re-check, project registration, or policy cache refresh and with `OnRemark` capturing `internal/remote` remarks so nothing writes to stderr and already-collected diagnostics are preserved even on timeout, and verifying both the opened session's project ID and server origin before applying) while showing a switching status in the footer and ignoring repeated `Enter`.
- Pressing `Esc`, `p`, or `q` while switching cancels the open context and discards any late result by screen instance and switch sequence. Open failure, timeout, or project ID mismatch keeps the old working directory, session, and board intact and displays the sanitized error (and any captured remarks) in the overview footer.
- On a matching open result, the TUI cancels old overview reads, agent observations, board events, policy requests, and board/detail reads, changes the process working directory to the registered checkout (`os.Chdir`; a failure restores the old session via `attachRemoteBoard` and reports the error in the overview), reattaches with `attachRemoteBoard` (updating the board header project name), resets board snapshot/detail/filter/focus/scroll/agent status/Issues overlay and cached repository (preserving UI preferences, interface language, overview sort/pin settings, and the chat draft), closes the overview, and queues an asynchronous board refresh. Captured remarks on a successful switch appear in the board notice bar.

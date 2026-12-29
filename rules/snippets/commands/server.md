# kander server

## Purpose and users

Runs and administers the shared board service from the single `kander` executable.

## Syntax

```text
kander server start [--data DIR] [--listen ADDR] [--ttl D] [--renew D] [--foreground]
kander server stop
kander server restart
kander server status
kander server import [--data DIR] --project NAME [--git-remote GIT-URL] [--from V1-BOARD-DIR] [--skip-conflicts]
kander server export [--data DIR] --project NAME --out DIR [--state STATE]... [--include-meta] [--overwrite]
kander server maintain [--data DIR] --project NAME [--maintenance]
kander server maintain [--data DIR] --reset-events --maintenance
kander server gc [--data DIR] [--project NAME] [--dry-run] [--yes] [--older-than D] [--log-keep SIZE]
```

## Additional Syntax

```text
kander server retirement --data DIR [--seal --hosts-confirmed]
```

## Arguments

- `retirement`: requires an absolute `--data` path to the stopped server. Omit both switches for inspection.
- `--seal`: seal the registry after repeating the offline inspection under the exclusive data lock. Optional: Protocol 17 seals an existing registry by itself on its first start. Stop all old processes and inspect their host records first.
- `--hosts-confirmed`: attest that all legacy processes, clients and workers have stopped on every relevant host. Supply it only with `--seal`.

- `start`: detach a background server, append stdout and stderr to `<data>/server.log`, and wait for health without a fixed total timeout, showing startup progress on stderr every 5 seconds (silent with `--json`). An existing healthy server is reused; a held lock never starts a second server (waits if `startup-progress.json` is non-final; if absent or final, polls once per second for up to 15 seconds for readiness, non-final progress, or lock release before failing). `--foreground` serves in this process, with JSON logs on stderr and no progress display, until SIGINT, SIGTERM, or authenticated shutdown. Legacy v2-beta `board/` projects migrate automatically at startup. If one project fails to open or migrate, the server still starts and serves others; requests naming it return `not_ready` and `server.log` records the cause.
- `--data`: absolute or relative data directory. Default: `$XDG_DATA_HOME/kander-server` when XDG_DATA_HOME is absolute, otherwise `~/.local/share/kander-server`.
- `--listen`: explicit TCP listen address. Default: the configured loopback server URL's address, otherwise `127.0.0.1:7878`.
- `--ttl`, `--renew`: positive Go durations. Defaults: `90s`, `15s`. Renewal must be shorter than TTL.
- `status`: read the server's actual URL, version, PID, data directory, log path, project count, and listen/lease settings.
- `stop`: authenticate through a current-user private management key and gracefully shut down a loopback server. Wait up to 10 seconds. Already stopped is success. `stop` leaves no mark: the next command that opens a session starts the server again (see `init`), so stop and restart the server only while no Agent runs, and pause every executor before an offline `maintain`.
- `restart`: read the running server's data directory, listen address and lease settings, stop it, then start it with those settings (waiting without a fixed total timeout and showing startup progress on stderr outside `--json`).
- `import`: explicitly import a paused v1 board into an empty or existing service project. Offline import fails with the original opening error only when the target project fails to open; other failed projects are skipped and retained in the registry. Import through a running server to a project it failed to open returns `not_ready`. Requests to that project wait until publication finishes. Other projects stay available. The target server is the effective `server.url` of the current checkout, which `kander init --server <URL>` or the configuration sets; no `import` argument selects it. With a loopback `server.url` it imports offline when the data directory lock is free, or uses the local server that holds it. With a remote `server.url` it streams the client's board to that server and never opens the local server data directory. Omit `--data` for remote import. Remote upload uses the trusted-network boundary. A server with default limits accepts 1,000,000 files, 1,000,000 directories, 128 GiB of file contents, 256 MiB per file, a 256 MiB manifest and two concurrent uploads; an embedding host may set lower or higher limits, and the client leaves the limits to the server. The server receives the request within 30 minutes plus the declared file bytes at 8 MiB/s, and ends it when file bodies stop arriving for 5 minutes. A local import waits at most 5 minutes for the source board lock; its scan and copy have no fixed deadline and stop only on cancellation, a lost client or a server shutdown. Once a streamed answer has started, the server sends progress at least once per second and the client treats 2 minutes without a line as a lost connection; before that, an upload is bounded by one minute more than the receive deadline and a local online import by 6 minutes for the response headers. `--from` defaults to the board v1 commands locate: `KANBAN_DIR`, then the main worktree's `kanban/`, then an upward search.
- `export`: export a read-only point-in-time snapshot of a project's SQLite board (`project.sqlite`) to `--out` as a directory tree with all eight state directories (`backlog`, `todo`, `working`, `handed_off`, `review`, `done`, `archived`, `trash`) and `export-manifest.json`, ready for inspection, archival, or round-trip `kander server import`. Takes no `server.lock` and performs zero writes to `--data`, so it runs safely while the server is serving or stopped on a read-only directory.
- `maintain`: optional offline legacy `board/` migration and verification (`--project NAME`), or offline rebuild of a corrupt `<data>/events.sqlite` (`--reset-events --maintenance`). Online server startup migrates legacy `board/` projects automatically. For `--project`, if the target project fails to open, the command fails with that original error; other failed projects are skipped. For `--reset-events --maintenance`, the command bypasses normal server open, backs up the corrupt event database, initializes a fresh event database with a new epoch, and drains committed project outbox rows into it. `--maintenance` acknowledges that all writers and executors are paused.
- `gc`: reclaim server data on the server host: compact settled review runs (see the review command contract), delete idempotency receipts nothing replays any more, reclaim expired staged rosters, prune expired and over-cap event rows in `<data>/events.sqlite`, and trim `<data>/server.log`. It first computes the plan and prints it by category with counts and bytes, then asks y/N (default N) on a terminal, then runs. When a loopback server serves the data directory, the gc runs inside that server through its administration route; otherwise it takes the data directory lock without waiting and runs in this process. A held lock sends it to the server at `server.url` or at the address the server recorded in the data directory, asked again for up to 30 seconds while the server starts; each probe of one address waits at most 3 seconds, so an address that never answers does not hold up the other one, and a discovery whose last probe timed out fails with `gc_timeout`. With `--project` it covers that project only and leaves `events.sqlite` and `server.log` alone.
- `--foreground`: with `start`, serve in this process instead of detaching.
- `--project NAME`: the service project name that `import`, `export`, and `maintain` act on, the name a bound checkout holds in `project.name`. Required for `import`, `export`, and for `maintain` without `--reset-events`; it is not read from the configuration. With `gc` it is optional and selects one registered project.
- `--out DIR`: with `export`, the destination directory for the exported snapshot. Required for `export`. Must not contain symlinks or reparse points, must not overlap `--data`, and must be absent or empty unless `--overwrite` is set.
- `--state STATE`: with `export`, repeatable state filter (`backlog`, `todo`, `working`, `handed_off`, `review`, `done`, `archived`, `trash`). When omitted, all eight states are exported.
- `--include-meta`: with `export`, also export project control records, claims, policy, start orders, and retained historical metadata documents under `<out>/meta/`.
- `--overwrite`: with `export`, allow writing into an existing non-empty `--out` directory.
- `--reset-events`: with `maintain`, back up a corrupt `<data>/events.sqlite`, create a fresh event store with a new epoch, and drain committed project outbox records offline. Requires `--maintenance` and cannot be combined with `--project`.
- `--git-remote GIT-URL`: with `import`, the Git remote URL of the project's repository. It is not the address of the Kander server (see `import`). A project without a remote is bound to it; a project bound to another remote refuses the import. Use the exact text that `git remote get-url origin` prints in the checkouts of the project, or omit it: the first command run from such a checkout binds the project.
- `--from V1-BOARD-DIR`: with `import`, the directory of the paused v1 board (the `kanban/` directory itself); a relative path is resolved in the current directory. Default: see `import`.
- `--skip-conflicts`: with `import`, keep the destination versions of conflicting cards and shared records and merge the rest. Without it, any conflict rejects the entire import.
- `--maintenance`: with `maintain`, acknowledge that all writers and executors are paused.
- `--dry-run`: with `gc`, print the plan and change no data file.
- `--yes`: with `gc`, run without asking. Without a terminal, or with `--json`, `gc` needs `--yes` or `--dry-run`.
- `--older-than D`: with `gc`, the retention period: a Go duration or a whole number of days such as `7d`; at least `1h`. Default: `7d`.
- `--log-keep SIZE`: with `gc`, the tail of `server.log` to keep: a number of bytes, optionally followed by `KiB`, `MiB` or `GiB`; at least `1MiB`. Default: `64MiB`.

## Examples

```text
# Inspect all projects on a stopped server
kander server retirement --data /srv/kander --json

# Start a background server
kander server start --data /tmp/kander-data --listen 127.0.0.1:7878

# Print the state of the running server as JSON
kander server status --json

# Stop the running server
kander server stop

# Restart the server with its current settings
kander server restart

# Import a paused v1 board into an empty project
kander server import --project demo --from /tmp/kanban

# Import into the configured remote or local server, keeping destination versions on conflict
kander server import --project demo --from /tmp/historical-kanban --skip-conflicts

# Import a v1 board and bind the project to its Git remote
kander server import --project demo --from /tmp/kanban --git-remote https://example.com/demo.git

# Export a read-only snapshot of a project's board
kander server export --project demo --out /tmp/demo-export

# Export only done and archived cards with metadata as JSON
kander server export --project demo --out /tmp/demo-done --state done --state archived --include-meta --json

# Maintain legacy file cards of a project offline
kander server maintain --project demo --maintenance

# Back up a corrupt events.sqlite and rebuild it offline
kander server maintain --reset-events --maintenance

# Show what a server gc would reclaim
kander server gc --dry-run

# Reclaim without asking, keeping two weeks and 128 MiB of log
kander server gc --yes --older-than 14d --log-keep 128MiB
```

## Preconditions

- For retirement, stop the service and prevent automatic restarts. Before sealing or upgrading, back up the complete data directory, reconcile all pending work using a compatible version and run `kander host retirement` under each relevant account. An unreachable or unverified host blocks confirmation.

`stop` and `restart` require a loopback URL. Status and control target `server.url`, defaulting to `http://127.0.0.1:7878`. Maintenance requires that no server holds the data directory lock. Local import requires either a free lock or a loopback server that reports the same data directory. Remote import requires a server that supports uploads. It uses the service's trusted-network boundary and does not require a management key. Shutdown, the local online import endpoint and the gc endpoint require a loopback peer with the management key. `gc` runs offline only when the data directory lock is free; it never waits for the lock.

## Effects

- Retirement inspects every project without opening boards for recovery. Only a successful explicit seal replaces the registry format. Sealing raises the minimum registry protocol to 16 (and protocol 17 requires a sealed registry and matching protocol 17 clients and workers), excluding earlier servers. No plan is executed or converted. Repeat inspection after any interruption.

Each board write is one `project.sqlite` transaction. An interrupted write leaves no partial state and needs no restart or maintenance command. Requests return `not_ready` while the server starts or stops, and for a project that is not open. Online startup migrates legacy v2-beta `board/` projects automatically (keeping `board.v2-legacy` as a backup) and writes `<data>/startup-progress.json`; offline `maintain --project NAME --maintenance` remains optional. When one project fails to open, the server keeps serving the others, logs the cause in `server.log`, and retries ordinary open failures with a growing delay of at most 10 minutes (a failed legacy migration retries on the next server restart).

With the server service of the client home installed (`snippets/commands/service.md`), `start`, `stop`, and `restart` ask the service manager instead and use the options of the service definition; on direct Windows installs `stop` stays the authenticated stop and `restart` stops that way and runs the task, while on Microsoft Store (MSIX) installs `start`, `stop`, and `restart` drive the per-role MSIX supervisor (canceling backoff without canceling sign-in intent or re-enabling a disabled `StartupTask`). `start --foreground`, which the service runs, and a process with `KANDER_MANAGED=1` never do.

Import adds whole cards and their shared evidence without overwriting destination files. Legacy v1 task groups, checkpoints, and `dispatches/` records are imported without blocking the project or ordinary cards: completed task groups remain read-only history, unfinished task groups are reported in `unfinished_task_groups` with a stderr prompt pointing to `snippets/legacy-group-conversion.md`, and problems confined to legacy task group cards or group records become warnings rather than rejections. Identical tasks in the same state are skipped after applying the missing-`SIZE` default to the source. Source locks and caches are excluded only from merges. Unknown source control records (including v2-only `00000000-service-group` files) and problems involving active ordinary cards reject the staged result. The leftover of an interrupted atomic write, a file named `.<name>.<pid>.<n>.tmp` below `.kander/` or inside a card directory, is not copied and does not reject the import: each one adds a warning that names its board-relative path, its target and whether their contents are the same, differ, or the target does not exist; it stays in the source board. Publication and its per-snapshot receipt recover together after interruption. An import that fails or stops before publication removes its staging, and the server log records the original cause. Server startup removes staging that no publication intent names and every leftover upload staging directory.

`gc` removes data that cannot be restored, and only in terminal state: a review run is compacted only when it is settled and older than the retention period; a done idempotency receipt of `observation:` or historical `group-observation:` goes after 24 hours, any other done receipt only after the retention period and once a late retry of it can no longer write: a `claim:`, `takeover:` or `confirm:` receipt when its card is in `done`, `archived` or `trash`, any other card receipt when its card is `archived`. Pending receipts, retained historical group receipts and failed releases, run receipts, receipts bound to nothing reliable, and every receipt of a board with a transaction that waits for recovery stay. When `--project` is omitted, `gc` also prunes event rows in `<data>/events.sqlite` older than `--older-than` or exceeding the server's row cap (respecting any pinned floor, checkpointing the WAL when rows are pruned; offline `--dry-run` opens read-only without writing). `server.log` keeps its last `--log-keep` bytes from the next line start; the head goes to `server.log.1.gz` (one generation, replaced in one atomic step). A project that an import holds or whose import waits for recovery is skipped and reported, and a held lock is reported, never waited for: a board, card, or journal lock that another process holds ends the compaction or the receipt part of that project with one error naming `board.lock_busy`, while a project lock that a request holds ends the receipt part with an error saying the project was busy. A gc keeps running in the server when its client disconnects or times out, and a second gc is refused while one runs. Running `gc` again finishes what an interrupted gc left: the receipt batch it recorded, a batch of members per project lock hold, and the log tail it saved. A recorded member that ends without a removal (already gone, replaced, damaged, or no longer due) counts in `receipts.settled`, not in `files`; a plan with only such members still runs and removes the record.

Relative archive paths use `/` on all platforms. The server validates a complete upload before starting the same merge used for local import. An upload interrupted before completion publishes nothing. If interrupted after completion, rerun to see whether the server published it.

Start creates a resident process unless `--foreground` is supplied. Stop uses HTTP, never signals or PID lookup. Restart preserves the reported settings. These commands never ask to start another service implicitly. The independent management key is stored in `admin-token.json`; it is never returned or logged.

## Output

- Retirement returns a JSON object with `schema_version`, `server_ready`, `sealed`, `hosts_confirmed`, `known_clients` and `projects`. Each project lists `name`, `project_id`, `blockers` with reason and relevant task, group, reference and state, optional retained `history` and `integrations`, and any `read_error`. Exit 0 means the server checks passed. Require `sealed` and `hosts_confirmed` for a completed switch.

Control commands report the service and its storage paths. Import prints the same structured result offline and online, including the absolute client-side `source` it used. Progress is on stderr. Remote results omit `project.board_path`. Offline commands retain structured maintenance results. Status fails when the service is unreachable. A failed background start reports the log path and its last 20 lines and terminates only the child it launched.

With `--json`:
- `start`, `restart`, and `status`: one object, the server info: `url`, `version`, `pid`, `data_dir`, `log_path`, `projects`, `listen`, `ttl`, `renew`. `start` and `restart` emit no progress output with `--json`. A server that is not running makes `status` fail with the code `server_not_running`.
- `start --foreground`: stdout stays empty until the server can serve, then one line holds `listen`, `data_dir`, `pid`, and `version`. The JSON log lines stay on stderr. A failure after that line leaves it in place and ends stderr with one error object.
- `stop`: `stopped` (boolean, false when no server was running) and `target`.
- `import`: the import result, with no progress output. It includes `project` (`id`, `name`, `remote` when set, `created_at`, `board_path` when set), the request's absolute `source`, the source file and task counts (`files`, `tasks`), and the source `snapshot` digest. For merges, `added_tasks` counts cards actually added, `existing_tasks` lists identical tasks, and `skipped_conflicts` lists the skipped `{kind, id}` pairs. Zero and empty values are omitted. `defaulted_size` lists cards whose size was defaulted and `warnings` lists the skipped leftovers of interrupted writes, accepted legacy task group check problems, and accepted check problems of closed cards, as `{task_ids, message}`; `task_ids` is `[]` for a leftover or group record without a bound card. `unfinished_task_groups` is included only when the source has unfinished legacy task groups, listing `{group_id, unfinished_members, referencing_tasks}` for each group; without `--json`, stderr prints a localized notice and Agent conversion prompt referencing `snippets/legacy-group-conversion.md` while stdout stays JSON-only, and with `--json` the same notice is attached in `notices` with code `legacy_task_groups`. Empty lists are omitted. `existing: true` returns the first result of that snapshot, including any merge fields, warnings, and `unfinished_task_groups`.
- `export`: the export result: `project` (`id`, `name`, `remote` when set, `created_at`, `board_path`), absolute `out`, `states`, `include_meta`, `task_count`, `file_count`, `digest`, `manifest` (path to `export-manifest.json`), and `generated_at`.
- `maintain`: with `--project`, the migration result: `project` (the same object as in the import result), `changed_tasks` (the number of file cards converted to directory cards, 0 when there was nothing to convert), and `snapshot` (the digest of the board after the migration). With `--reset-events --maintenance`, the event-store reset result: `backup_path` (path to the backed-up corrupt database, omitted when none existed), `epoch` (new event epoch), `drained_projects` (number of projects with drained outbox events), and `drained_events` (number of committed outbox events replayed into the fresh store).
- `gc` (with `--yes` or `--dry-run`): `dry_run`, `projects` (array of `name`, `compaction` with `runs`, `files`, `bytes` and `kept`, `receipts` with `files`, `bytes`, `settled` (omitted when 0) and `kept`, `rosters` with `rosters`, `files`, `bytes` and `kept`, optional `warnings` and `errors`), `events` (`pruned`, optional `pruned_through_seq`, optional `kept`; omitted with `--project`), `log` (`path`, `size`, `bytes`, optional `recovered` and `kept`; omitted with `--project`), and optional `errors`. Each `kept` entry is `{id, reason}`: a candidate that was kept.

`gc` exits 0 when every candidate was reclaimed or there was none, 1 when the user cancelled, a candidate was kept, or the run met an error (an unreachable server, a failed read or removal, a timeout), and 2 for a usage error, a missing confirmation, or a refused request. The plan goes to standard output and the y/N prompt to standard error.

## Rejections

- Retirement exits 1 on blockers, lock contention or unreadable state. Treat errors or missing output as unsafe. A relative data path or unpaired confirmation switches exit 2. Resume on a compatible server only if unsealed. Never edit the registry to downgrade.

Unknown or extra arguments are usage errors. `export` refuses with exit 2 when `--project` or `--out` is missing, `--project` is invalid, or any `--state` is unknown, and fails without writing when the project is unregistered, `--out` or any ancestor is a symlink or reparse point, canonical `--out` overlaps `--data`, or `--out` is non-empty without `--overwrite`. `maintain` refuses with exit 2 when neither `--project` nor `--reset-events` is given, when both `--project` and `--reset-events` are given, or when `--reset-events` is given without `--maintenance`. With the server service installed, `start` with a `--data` or `--listen` that differs from the service definition fails and names `kander service install server` to change the service. `gc` refuses with exit 2 and changes nothing when `--older-than` or `--log-keep` is invalid or below its minimum, the project name is invalid or not registered, confirmation is missing without a terminal, `--json` comes without `--yes` or `--dry-run` (`interactive_required`), the administration check fails (HTTP 403), or the server already runs a gc (`gc_running`, HTTP 409). A merge conflict without `--skip-conflicts` returns `board_rejected` (HTTP 422) and lists the conflicting task and record IDs. Invalid lease settings, refused shutdown authentication, unsafe paths and unavailable servers fail explicitly. Shutdown and local online import requests from non-loopback peers are refused even with a correct key. Local import fails when the source cannot be located, the lock is held but no server answers, or the server serves another data directory. Remote import refuses `--data` with exit 2 before contacting the server. Malformed uploads, unsafe paths, links, limit violations and archive mismatches do not publish a board. A limit violation returns HTTP 413 naming the limit, the declared value and the limit value; the client adds that an older server may have lower limits and should be upgraded. If the remote server answers 404 or 405 for the upload route, upgrade it and retry. An import that stops before publication because the source lock wait took longer than 5 minutes, the client went away, or the server is shutting down returns `import_canceled` (HTTP 503): nothing was published, and the same command can run again.

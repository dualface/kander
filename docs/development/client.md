# Remote projects and background workers

See [service API](server.md) for the wire contract, [installation and services](installation.md) for service management and [launch and delivery](launch.md) for terminal operations.

## `internal/remote`

The client accesses the board through the typed `ProjectService` REST boundary. It never touches a board directory.

### Binding a project

- `init.go` resolves the origin or canonical local repository, handles explicit `init --local` and writes project references after binding `server.url` and `project.name`. Read-only lookup reuses the existing client identity.
- `project_cmd.go` owns `kander project`. In `project_change_guard.go`, the read-only lookup by ID, cross-server continuity check, `clientprojectchange` decision guard and confirmation gate are shared.
- `project_rename.go` confirms renames and syncs the overlays and `host.json`. `project_rebind.go` confirms rebinds and warns about mainline ancestry.
- `project_set_server.go` and `project_set_server_local.go` verify cross-server continuity read-only, check local blockers and conflicts, confirm the change and apply repeatable policy, host and overlay updates.
- `Open` refreshes and applies the registration's project policy. See `policy.go` for `kander project policy` and `residual.go` for `kander residual`.

### Host registrations and recovery

`kander init` registers the main worktree of a Git checkout. The private `host.json` stores projects by server URL and name, the host scan and name, the last install steps' `version`, and the last install or doctor `installed_version`. `RecordV1Import` writes optional `v1_imports` records with status `imported` or `dismissed`. See `host_record.go` for these records, `kander host list` and `kander order show|cancel`.

- `kander host forget` (`host_forget*.go`) removes retired-server credentials, registrations, imported board records and caches offline. Keep workspaces and recovery facts. `StoreHostScan` filters against registrations under the host lock.
- `not_configured.go` keeps the error code `not_configured`. Read-only hints suggest `kander migrate --from <dir>` for an unimported v1 board in the main worktree or `kander init --project <name>` when an imported record exists.

### Sessions and credentials

- `KANDER_CLIENT_HOME` holds the persistent client identity and private per-execution credentials. Preserve `KANDER_EXECUTION_ID` binding, monotonic credential heads and request-operation receipts that recover the original subject after an uncertain response.
- Local server startup and version or restart questions precede opening a TUI or project session. TUI snapshots are read-only and stale caches private. The runners for `list`, `show`, `new`, `update`, `move` and `pick` require the server.
- `review_ledger.go` reads one run's findings, assignment and author records from card documents for both `review dispose` and `kander next`.
- `Session.Retained` backs `SceneIsLocal`. Only `kander dismiss` calls `Session.RetainedForDismiss`.

### Worker control and environment records

- `StartWorker` accepts an explicit executable and optional extra environment for a detached start. `EnsureWorker` and worker handover share it. When `svcinstall.ManagedForHome` finds a service for the client home, `EnsureWorker` and session self-start use the service.
- `EnsureWorkerChecked` compares the running worker version with this binary and returns localized warnings or hints for `start` and server claim. `InspectWorker` is read-only.
- `worker_manage.go` owns `WriteWorkerStopRequest` and `StopWorker`, which waits for the lock without signaling. It registers inspection of the local server, worker and unreleased leases for uninstall through `install.RegisterUninstallBackground`.
- `WriteWorkerRecord` and `ReadWorkerRecord` use schema 1 for `worker.json`. The three read states are recorded, missing and unknown. Store sorted `env_names`, keyed `env_digest` with `env_digest_key_id`, `env_path` with `env_path_primary`, and the snapshot time and command for source `snapshot`.
- In `interactive_env.go`, `RecordInteractiveEnv` writes `interactive-env.json` through the shared exclusion filter and `fs.WriteTextAtomicPrivate` only when stdin and stdout are terminals and no execution variable or `KANDER_START_ORDER` is set. `ReadInteractiveEnv` rejects symlinks and invalid content. Create the private `env-digest.key` exclusively for HMAC-SHA256 digests and never replace it.

### Git transport and cleanup

Keep origin transport behavior intact. Local repositories use publication and object verification under `refs/kander/evidence/` and safe target advancement without autostash. Bound common-remote publication and fetch, use generation-specific evidence refs and reconcile after a push. Keep private worktree intents per generation and recover Git state conservatively.

- After `move done`, delete only done cards' evidence refs and corresponding integration sources listed within the service-owned scope. Use the verified repository transport. Cleanup errors are warnings.
- `local_action.go` writes bounded, host-private schema-1 diagnostics atomically under `projects/<namespace>/launch-failures/<task-id>/`. Retain the newest ten per card.
- `kander gc` (`gc*.go`) opens projects read-only and reclaims terminal cards' local data. It handles task worktrees and branches with a removal record the next run can finish, review runtime copies, terminal journal records, expired launch diagnostics and their empty directories, evidence refs and stale tracking refs. It also calls local server GC.
- Confirm that no retained worktree exists in this client home before reclaiming terminated task evidence. Report worktrees without an intent and leave them in place.
- `ReclaimTaskWorktrees` in `reclaim.go` shares removal for one terminal card without a retention period. `kander move done`, `kander dismiss` and the worker call it. That file also provides read-only opening of a host registration and executor probe registration.

## `internal/worker`

The hidden `kander worker` holds `worker.lock` for one client home. The renewal loop runs independently of the work loop. Both track credentials individually, including credentials with the same execution ID, and warn when a round exceeds the renewal interval.

### Startup and shutdown

1. After taking the lock, remove stale `worker.stop` requests. Cap stderr in `worker.log` through `servicectl.LogWriter` and `LogCapper` at 64 MiB, checking hourly and retaining one `worker.log.1.gz` archive. Log one warning per ignored scope configuration item through `config.LogIgnored`, excluding project overlays. Log one warning for an unreadable configuration.
2. Before the first renewal, write `worker.json` with version, PID, executable, handover capability and start time. Tests can supply `Options.Version` and `Options.PID`. A write failure logs ERROR and execution continues.
3. Set the scanned `PATH` as fallback, start renewal, resolve the environment, update the worker record and start the refresh supervisor. Only then start the work loop and host agent.
4. A `worker.stop` request created after startup ends the worker like a signal. Delete it before releasing the lock (`stop_request.go`). Stop the log capper before every lock release.

Managed workers (`KANDER_MANAGED=1`, `Options.Managed`) record `managed` in `worker.json` and stay alive while idle.

### Environment refresh

`environment.go` resolves the user environment within 10 seconds. Linux and macOS use `$SHELL -l -i -c` without a controlling terminal. Windows uses `CreateEnvironmentBlock`. Install the result through `process.SetBaseEnvironment` for every external command. Keep the resolved environment in memory. Before the first success, prefer the interactive snapshot (completed like a resolution, source `snapshot`) over the scanned `PATH`.

Record `env_source`, `env_attempted_at` and either `env_resolved_at` or `env_error` in `worker.json`. From then on, `env_refresh.go` is the only writer of that file and the base environment.

- Refresh every ten minutes, on a new `host.json` scan time, and on a Windows registry notification (`env_watch_windows.go`, two-second debounce).
- A `process.LookPath` miss or a start order failing with `executable_not_found` also triggers refresh. Limit these triggers to once per name in five minutes and once overall in a minute.
- Merge a new scan `PATH` immediately. Follow snapshot changes until the first successful resolution. Keep the last good environment on failure. End delivery backoff when `PATH` changes.
- Pause refresh before handover releases the lock. Stop it before `Serve` returns.

### Lease renewal and policy

Renew this host's task and integration leases with at most eight in flight. Never wait for observation, delivery or stop. Remove released credentials. Only a server answer can establish loss (`taken_over`, lost or replaced view, changed integration record or `not_found`).

- After a round of transport failures only, group failed credentials by server and probe one per attempt. Use the normal renewal pace until the smallest TTL, then double the interval from 30 seconds up to five minutes. Keep unaffected credentials on their own intervals. Any renewal answer removes the gate immediately.
- Retry other undecided failures each renewal interval without stopping anything. Summarize credential logs every ten minutes. Pair server outage start and recovery logs, rate-limit short episodes, report a delayed start at TTL and summarize every ten minutes.
- Fence a stopped integration command from renewal at INFO without stopping an agent. Service-reported lease loss remains WARN.
- Each confirmed renewal records the project policy version and wakes a separate loop in `policy.go`. When the version exceeds the cache, read the project policy once per renewal through `remote.RefreshPolicy`. Failures are warnings.

### Collaboration and lost agents

The work loop reports agent presence separately from worker presence. For a lost lease, stop the managed agent one credential at a time and retain the worktree. `StopAgentReady` checks the terminal program first. If missing, record `not-run` without an attempt. Retry once after a `PATH` change or from another worker instance (`lost_agent.go`).

1. Resolve the collaboration target read-only before reserving a request. On failure preserve its open or reserved state, back off per execution within the round's resolution budget and report the reason in `worker.log` and agent observation.
2. Failed typing remains uncertain. If this worker reserved but never typed because the reservation response was lost or the local list could not be saved, confirm the accepted reservation note and absence from the delivered list on a later renewal, then type once. Never resume an older worker's reservation.
3. Type only a short pointer to a private request file. Observe acknowledgement separately for up to 120 seconds and fence note writes with the claim. Keep files at most 30 minutes. Clean up on settlement, credential loss or removal, shutdown or handover.

Keep a per-credential in-memory replay table for managed answers (typed note, acknowledgement result and fallback, stale and expired rejections). Retry transient failures with the same idempotency key and body, backing off from 5 to 60 seconds for up to 30 minutes. Stop on a 2xx or deterministic Kander refusal. Drop entries on credential loss or removal.

The typed note, result and fallback use a content key. After restart, rebuild these once per credential from its generation's requests updated within 30 minutes, expecting an older revision so the server never applies them.

### Heartbeats, orders and reclamation

With `Options.AcceptOrders`, `host.go` runs one heartbeat loop per server in `host.json`. Retry with a 5–60 second backoff. Log failure and category transitions, ten-minute summaries and recovery.

- Report registrations directly for that server, along with scanned agents and live background launchers. Skip invalid names and IDs and prefer the newest `registered_at` on name or ID collisions. Avoid Git and per-project detail queries during heartbeat.
- Accept pending start orders immediately. Launch one at a time. Just before each start, reread `host.json` and call `remote.CheckRegistration` for the directory, Git checkout, overlay binding, server project info and origin URL or canonical local identity. Fail invalid registrations with `registration_invalid` before launching a child.
- Run detached `kander start` from the registered directory with the scanned `PATH`, agent configuration directories and `KANDER_START_ORDER`. Fail the order if start ends before its claim. Scheduled prechecks (`start_checks.go`) and shared handoff recovery (`scheduled_handoff.go`) retain their own registration checks.
- Before sending each heartbeat (on initial connect, reconnect, and steady-state rounds), `rules_update.go` checks `GET /api/v1/rules/offer` within a 20-second budget (leaving `CheckCompatible` + rules update + 25-second long poll under `api.HostOnlineWindow`). Downloads, lock waits, and installs serialize across servers on the host; file writes are never interrupted once started; renewals remain unaffected. `rules-update.json` in the client home stages the package SHA-256, computed changed files, server acknowledgements, and pending notifications across restarts. Development builds skip querying; other unsupported installs (such as Microsoft Store and disabled embedding hosts) report `unsupported_install` without downloading. `download_failed` and `write_failed` back off from 1 minute up to 1 hour; `package_invalid` retries only when the offer or running version changes. `route_not_found` disables checks until reconnect.
- After an install succeeds with changed files outside `leader/` and `templates/`, `rules_notify.go` runs in a dedicated goroutine owned by `hostAgent` (`runNotifications`) to create one deterministic-key `note` request per active `working`/`review` task credential that has both `WINDOW` and `SESSION`, listing the new rules version and up to 50 locally computed changed filenames (never forwarding server text such as `changelog`). Per-task refusals are logged without affecting other tasks or the upgrade result.
- The separate loop in `reclaim.go` reclaims terminal cards' worktrees across registered projects after environment resolution and every ten minutes. Stop for handover and never delay idle exit.

### Binary handover

When a non-packaged worker starts with the default executable resolver and `os.Executable()` matches `install.FindBrewKander().Resolved` by file identity, handover records and watches the stable Homebrew symlink (`brew.Link`) in `worker.json` instead of the resolved Cellar binary. Non-Homebrew and packaged workers keep `os.Executable()`.

Check executable identity (following symlinks via `fileIdentity`) after each work round. On replacement—including when `brew.Link` is retargeted to a new Cellar version—pause new orders and wait for any in-flight detached start. Run a bounded `version` probe against the watched path while renewals continue. Stop and join renewals, the host agent, policy refresh, acknowledgement observers, reclamation, environment refresh and log capping before releasing the lock.

Normally, start a successor at the watched path (including `brew.Link` for unmanaged Homebrew workers) and confirm lock ownership. Managed workers on Linux and macOS exit after lock release (`ExitOnHandover`) so the service manager restarts the configured entry (`brew.Link` under Homebrew). On Windows pass `KANDER_MANAGED=1` to the managed successor. On failed handover retake the lock, restart log capping, resume loops and pending probes, and retry at most once a minute per file identity.

# kander host

## Purpose and users

Lists reporting hosts and forgets this host's local credentials, registrations and caches of a retired server.

## Syntax

```text
kander host list
kander host forget <server-url> [--dry-run] [--yes] [--allow-non-kander]
```

## Additional Syntax

```text
kander host retirement
```

## Arguments

- `retirement`: takes no arguments. Run under each user and client home, from the relevant checkout.

- `<server-url>`: an absolute http or https Kander server URL with a host, not a Git remote URL.
- `--dry-run`: print the forget plan without changing files (lock files may be created).
- `--yes`: skip confirmation and the second probe; the first probe and all refusals still apply.
- `--allow-non-kander`: permit removal when the probe receives a non-Kander HTTP response (`non_kander`, such as another service reusing the retired port); a confirmed Kander server (`reachable`), the configured server, an HTTP proxy, an established TCP connection without an HTTP answer (`connected`), and an uncertain failure (`refused`) are still refused.
- `list`: every host that ever sent a heartbeat to this server, by host name.

## Examples

```text
# Inspect this client home before upgrading
kander host retirement --json

# List the hosts of the server
kander host list

# The same as JSON
kander host list --json

# Inspect local data of a retired server
kander host forget http://127.0.0.1:17881 --dry-run

# Remove its eligible local records without a prompt
kander host forget http://127.0.0.1:17881 --yes --json
```

## Preconditions

- `forget` needs no project binding and never contacts the configured server. Its target must differ from the effective `server.url` of the current directory (scope configuration plus project overlay, defaulting to the loopback URL). It requires a terminal unless `--yes` or `--dry-run` is given. JSON requires one of those flags.
- The server of the configuration (`server.url`, otherwise the default loopback server). No project binding is needed.

## Effects

- `retirement` checks legacy session, launch, credential and configuration records offline. It leaves files and processes alone and never grants authority to start tasks.

- `list` is read-only. The server decides on its own clock: a host whose last heartbeat is older than 60 seconds is offline.
- A host reports only the projects whose registration on that host passes its check: the directory exists, it is a Git checkout, its configuration binds the same server and project, and its repository matches the service binding: origin projects compare the origin URL; local projects compare the canonical local identity using the worker's client home. A locally bound project's check compares only the canonical local identity and ignores origin: an ambiguous origin or one with credentials does not change the result. `kander init` registers a checkout, and `kander doctor` scans the agents and launchers (`snippets/commands/doctor.md`).

- `forget` compares URLs using `config.PolicyOrigin`: lower-case scheme and host, path without trailing slashes. Namespaces still use each stored URL's original spelling.
- With eligible candidates it probes `<server-url>/api/v1/version` once before printing the plan, using the fixed client identity `c-forget-probe`, no secrets and no retry, with a 5-second timeout. Connection refusal, nonexistent DNS name (`IsNotFound`), no route, or a TCP dial timeout after DNS resolution (`not_connected`) permits removal. A valid Kander `VersionInfo` or structured Kander API error (`reachable`), an established TCP connection without an HTTP answer (`connected`), a configured proxy, or an uncertain DNS/network failure (`refused`) always refuses removal. A non-Kander HTTP response (`non_kander`, such as HTTP 401 `{"error":"unauthorized"}`, HTML 404, or an HTTP 200 response without a valid Kander `VersionInfo`) refuses removal by default (protecting a real Kander server behind an authenticating proxy) and permits removal only when `--allow-non-kander` is passed. After interactive y/N confirmation (default N), it probes again before the first removal. `--yes` skips that second probe. With no candidates it never probes or prompts.
- Text prints the plan and probe before confirmation, including with `--yes`. JSON prints only the final result. `--dry-run` never creates, changes or removes any file except lock files. Cancellation removes nothing.
- Eligible execution credentials (task or integration, live or lost) are removed through `RemoveCredential`, under credential locks, with release tombstones. Task credentials first save worktree, branch and base-commit facts as retained executions; existing retained records are preserved. A lost credential is kept when it has an agent PID or both WINDOW and SESSION, and its current worker stop target is absent from `StopAttempts`, regardless of `StopResult`. Each kept item gives the next step: start or restart the worker, let it finish stopping the agent, then retry; manual stopping alone does not remove the credential until a worker records the result. A `pending: ` result for the current target is eligible; confirm that agent stopped manually.
- Removes matching host registrations and scan entries under `host.json.lock`, without changing scan time, PATH, environment or unknown top-level keys. Scans computed before removal are filtered against registrations under this same lock when stored.
- Removes matching legacy session records (`sessions/<ns>/*.json`), policy caches under their refresh locks (retaining `.lock`), and versioned or legacy board view caches (`cache/<ns>.v<N>.json`, `cache/<ns>.json`). Unreadable records in identified target namespaces and individual deletion failures are kept and reported; other eligible records continue. A damaged/unsupported `host.json` or directory I/O/safety error aborts planning before deletion.
- Preserves every `projects/<ns>/` directory and its contents, all existing `retained-executions/` records, credential tombstones, generation heads and locks, all Git worktrees, branches and refs, client identity, worker files, interactive environment and digest key, version-refresh lock and all other servers' records. It neither stops agents nor restarts/notifies the worker. The running worker observes removed credentials at its next renewal scan and removed registrations within `HostRescan`.
- The plan reports preserved project directories (absolute paths and presence of `worktrees/`), retained execution count and registrations whose directories still bind this server. `kander doctor`, `kander install` or `kander init` in such a directory registers it again; change that binding first. The command cannot distinguish temporary downtime from retirement. Removing credentials during temporary downtime fences local agent writes when the server returns; explicit takeover or recovery from retained worktrees may be required.

## Output

- `retirement` returns a JSON object with `schema_version`, optional `client_id`, `records` by namespace and execution, `config_keys` for global scope and current overlay, `registered_overlay_keys` and `manual_check_required` (always true). Verify each session, plan and launch result with its owner even when the list is empty. Exit 0 means the inventory succeeded.

- `list` text: one line per host with its name, `online` or `offline`, the last heartbeat, the worker version, and whether it takes orders, plus a conflict mark; then one line per reported project with its agents and launchers.
- `list --json`: `hosts`, per host `client_id`, `name`, `worker_id`, `version`, `accepting`, `order_protocol`, `projects` (per project `project`, `agents`, `launchers`), `last_heartbeat`, `online`, and `conflict` (`client_id_conflict` for 60 seconds after a worker ID that another worker ID of the same client ID replaced sent a heartbeat again within 60 seconds of its own last one, that is while two copies of one client home each run a worker; a new worker ID that replaces a stopped worker, as after a restart or upgrade, is no conflict).

- `forget` text: the target and canonical URL, probe, candidate and removed counts and entries per category, kept items with reasons and next steps, preserved project directories and retained execution count. With no candidates it prints "Nothing to remove" and still lists kept data.
- `forget --json`: one result object with `server_url` (original argument), `canonical_url`, `dry_run`, optional `probe` (`result`: `reachable`, `non_kander`, `connected`, `not_connected`, or `refused`; optional `error`), `credentials`, `host_registrations`, `host_scans`, `host_renames`, `sessions`, `policy_cache`, `view_cache`, `kept`, `kept_directories`, `retained_executions`, `errors`. Every category has `count` (planned), `entries`, and `removed` (successful removals, zero in a dry-run). Empty collections are arrays, never null. Entries name `path`; credential entries also have `task_id`, `execution_id`, `generation`, `resource_kind` (`task` or `integration`), `lost`, optional `lost_reason`, `stop_target`, `stop_result`, `worktree`, `branch`, `agent_pid`, `window`. Secret tokens are never included. Host registration entries have `project`, `root`, `still_bound`, optional configuration-read `reason`; host scan and host rename entries identify the project in `task_id`. Kept entries include `path`, `reason`, `next_step` and available credential facts. Preserved directory entries have `path` and `worktrees` (boolean). `retained_executions` is the number of preserved execution records after execution, or before a dry-run. Probe is absent when there are no candidates. Pre-execution refusals are error objects on stderr with no result object on stdout.
- `forget` exits 0 when all eligible candidates were removed, or a dry-run/empty plan completed, with no kept items. It exits 1 on cancellation (during the probe or the confirmation; `--json` reports the error code `cancelled`, and nothing is removed), `server_configured`, `server_reachable`, kept items (including dry-run or empty plans), configuration/directory/host-record failure or deletion errors. It exits 2 on `usage` or `interactive_required`. A completed analysis with kept items still writes its result object to stdout and exits 1.

## Rejections

- Missing client home, inaccessible registered checkout or unreadable records prevent verification. Leave retirement unconfirmed and resolve the issue on that host.

- Any argument after `list`, or an unknown option, is a usage error.
- A server without hosts and start orders fails with `start_order_unsupported`; upgrade the server.

- `forget`: missing/extra URL arguments, unknown options or a URL that is not an absolute http/https URL with a host fail with `usage`, before reading the client home. Missing terminal or JSON without `--yes`/`--dry-run` fails with `interactive_required` before reading it.
- `forget`: the effective configured server fails with `server_configured`; a confirmed Kander HTTP answer (`reachable`), a non-Kander HTTP answer (`non_kander`) without `--allow-non-kander`, an established connection without an HTTP answer (`connected`), or an uncertain failure (`refused`) fails with `server_reachable`, including dry-run. These errors exit 1. An HTTP proxy configured for the target always refuses, even when unreachable or with `--allow-non-kander`; an opaque embedded transport that cannot prove a direct connection also refuses.
- A worker log may report an unreachable server after a transport failure, including a timeout after connection establishment. `host forget` can still refuse it with `server_reachable`: it continues only when the connection was never established under the rules above, or when a complete non-Kander HTTP response (`non_kander`) is explicitly permitted with `--allow-non-kander`.

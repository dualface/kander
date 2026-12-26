# Event Hooks

Kander dispatches persisted Protocol 19 events to user-defined **event hooks** using a shared scheduling kernel (`internal/hooks`) across two hosts:

- **Server host (`kander server`)**: loads `<data-dir>/hooks/*.json`, consumes the local `events.sqlite` stream in-process, and runs **Webhook** hooks (plus optional **Exec** hooks when permitted by `ServerHooksPolicy.AllowExecHooks`). Webhook hooks run once on the server so remote notifications are never duplicated across workstations.
- **Workstation host (`kander worker`)**: loads `~/.local/share/kander/hooks/*.json`, subscribes to each registered server's event stream (falling back to per-project streams on `403 forbidden`), and runs **Exec** hooks with the workstation's local checkout, desktop, and shell environment.

Each host stores its own durable delivery queue and per-hook cursors in `<data-dir>/dispatch.sqlite` (server) or `<client-home>/dispatch.sqlite` (worker).

## Hook Definition Schema (v1)

One JSON file per hook: `<name>.json`. The filename stem must match `name` (`^[a-z][a-z0-9_-]{0,63}$`). Symlinks and reparse points are rejected. Maximum file size is 1 MiB.

### Field Constraints

| Field | Required | Default | Constraints |
| --- | --- | --- | --- |
| `schema_version` | Yes | — | Must be `1` |
| `name` | Yes | — | Matches `^[a-z][a-z0-9_-]{0,63}$` and filename stem |
| `display_name` | No | `name` | Human-readable label |
| `enabled` | No | `true` | Boolean |
| `mode` | Yes | — | `"webhook"` or `"exec"` (`worker` scope runs `"exec"` only) |
| `match.events` | Yes | — | Non-empty list of canonical event types or `<domain>.*` for canonical domains (max 64; bare `*` is rejected) |
| `match.projects` | No | all | Project names or IDs (max 64) |
| `match.servers` | No | all | Worker scope only; disallowed on server scope (max 64) |
| `match.states` | No | all | Target task states (max 64) |
| `match.prev_states` | No | all | Previous task states (max 64) |
| `match.exclude_sources` | No | none | Event sources to skip (max 64) |
| `concurrency` | No | `1` | `1..8` |
| `ignore_self` | No | `true` | Skip events where `event.source == "hook:<name>"` |
| `max_hop` | No | `4` | `1..16` (`api.MaxEventHop`); skip events where `event.hop >= max_hop` |
| `webhook.url` | When `webhook` | — | `http://` or `https://` URL; supports `${ENV_VAR}` placeholders |
| `webhook.method` | No | `"POST"` | `"POST"` or `"PUT"` |
| `webhook.headers` | No | none | Map of header name -> value (`${ENV_VAR}` allowed); `Kander-*`, `Content-Type`, `Host`, `Content-Length` are reserved |
| `webhook.timeout` | No | `"10s"` | `1s..60s` |
| `webhook.signing` | No | none | `algorithm` (`"hmac-sha256"`), plus either `secret_env` or `secret_file` (regular file; Unix `mode & 0o077 == 0`) |
| `exec.command` | When `exec` | — | Non-empty argv array; `command[0]` is a direct OS executable (no `.cmd`/`.bat`), `{def_dir}/...` containment-checked |
| `exec.cwd` | No | `"def_dir"` | `"def_dir"`, `"project"` (worker scope only), absolute path, or `{def_dir}/...` |
| `exec.stdin` | No | `"event_json"` | `"event_json"` or `"none"` |
| `exec.env` | No | none | Extra env vars (`${ENV_VAR}` allowed); `KANDER_EVENT_*`, `KANDER_HOOK_*`, `KANDER_DELIVERY_*`, `KANDER_EXECUTION_ID`, `KANDER_COORDINATOR_EXECUTION_ID`, `KANDER_START_ORDER`, `KANDER_MANAGED` are reserved |
| `exec.timeout` | No | `"30s"` | `1s..10m` |
| `retry.max_attempts` | No | `5` (webhook) / `1` (exec) | `1..20` |
| `retry.initial_backoff` | No | `"2s"` | `100ms..1h` |
| `retry.max_backoff` | No | `"5m"` | `100ms..1h`, must be `>= initial_backoff` |
| `retry.retry_on_exit_codes` | No | none | Exec mode only; exit codes in `1..255` |

### Webhook Hook Example

```json
{
  "schema_version": 1,
  "name": "slack-notify",
  "display_name": "Slack Review Alerts",
  "enabled": true,
  "mode": "webhook",
  "match": {
    "events": ["task.moved", "review.closed"],
    "projects": ["kander"],
    "states": ["review", "done"],
    "prev_states": ["working"],
    "exclude_sources": ["hook-test"]
  },
  "concurrency": 2,
  "ignore_self": true,
  "max_hop": 4,
  "webhook": {
    "url": "https://hooks.example.com/services/${SLACK_WEBHOOK_PATH}",
    "method": "POST",
    "headers": {
      "Authorization": "Bearer ${SLACK_BOT_TOKEN}"
    },
    "timeout": "10s",
    "signing": {
      "algorithm": "hmac-sha256",
      "secret_env": "KANDER_WEBHOOK_SECRET"
    }
  },
  "retry": {
    "max_attempts": 5,
    "initial_backoff": "2s",
    "max_backoff": "5m"
  }
}
```

### Exec Hook Example & Wrapper Script

`exec.command[1:]` supports the following argument placeholders: `{event_id}`, `{event_type}`, `{event_kind}`, `{project}`, `{project_id}`, `{task_id}`, `{state}`, `{prev_state}`, `{actor}`, `{source}`, `{hop}`, `{def_dir}`, and `{project_root}`.

```json
{
  "schema_version": 1,
  "name": "desktop-alert",
  "display_name": "Desktop Notification",
  "enabled": true,
  "mode": "exec",
  "match": {
    "events": ["task.moved"],
    "servers": ["http://127.0.0.1:7979"],
    "states": ["review"]
  },
  "concurrency": 1,
  "ignore_self": true,
  "max_hop": 4,
  "exec": {
    "command": ["{def_dir}/scripts/notify.sh", "{event_type}", "{task_id}"],
    "cwd": "project",
    "stdin": "event_json",
    "env": {
      "NOTIFY_TOKEN": "${DESKTOP_NOTIFY_TOKEN}"
    },
    "timeout": "30s"
  },
  "retry": {
    "max_attempts": 1,
    "retry_on_exit_codes": [75]
  }
}
```

Example executable wrapper at `~/.local/share/kander/hooks/scripts/notify.sh` (`chmod 0700`):

```sh
#!/usr/bin/env sh
set -eu
event_type="${1:-$KANDER_EVENT_TYPE}"
task_id="${2:-$KANDER_EVENT_TASK_ID}"
payload="$(cat)"
printf '[%s] %s task=%s state=%s bytes=%d\n' \
  "${KANDER_HOOK_NAME:-unknown}" "$event_type" "$task_id" "${KANDER_EVENT_STATE:-}" "${#payload}"
```

### Host-Role Constraints

- Server hooks (`<data-dir>/hooks/*.json`) disallow `match.servers` and `exec.cwd: "project"`.
- Workstation worker hooks (`~/.local/share/kander/hooks/*.json`) run `mode: "exec"` hooks only; `exec.cwd: "project"` resolves to the registered main worktree in `host.json`.
- `exec.command[0]` must be a direct OS executable (not `.cmd`/`.bat` on Windows); `{def_dir}/...` paths are containment-checked via `internal/fs` and cannot escape the hook directory.
- `webhook.signing.secret_file` must be a regular file (no symlinks) and, on Unix, must have no group/other permission bits (`mode & 0o077 == 0`).

## Webhook Signing & SSRF Policy

When `webhook.signing` is configured (`secret_env` or `secret_file`), Kander signs the canonical event JSON payload with HMAC-SHA256 over `<unix-timestamp>.<raw-body>` and sends:

- `Kander-Webhook-Timestamp`: Unix epoch seconds
- `Kander-Webhook-Signature`: `sha256=<hex>`
- `Kander-Event-Id`: original `event.event_id` (preserved across replays)
- `Kander-Event-Type`: canonical event type
- `Kander-Delivery-Id`: numeric delivery row ID
- `Kander-Delivery-Attempt`: 1-based attempt number

By default in embedded servers (`AllowPrivateWebhookTargets: false`), the webhook HTTP transport blocks private/loopback/link-local target IPs at dial time (`Dialer.Control`) and disables environment proxy bypasses. Standalone `kander server` enables `AllowPrivateWebhookTargets: true` for local/LAN automation.

## Exec Environment & Loop Prevention

Exec hooks run with a scrubbed base environment (`process.DaemonEnvironmentOf`) plus Kander-injected metadata:

- `KANDER_EVENT_ID`, `KANDER_EVENT_SEQ`, `KANDER_EVENT_TYPE`, `KANDER_EVENT_KIND`, `KANDER_EVENT_AT`, `KANDER_EVENT_PROJECT`, `KANDER_EVENT_PROJECT_ID`, `KANDER_EVENT_TASK_ID`, `KANDER_EVENT_GROUP_ID`, `KANDER_EVENT_STATE`, `KANDER_EVENT_PREV_STATE`, `KANDER_EVENT_ACTOR`
- `KANDER_EVENT_SOURCE` (`hook:<name>`) and `KANDER_EVENT_HOP` (`event.hop + 1`), propagating loop-prevention provenance to child `kander` CLI mutations
- `KANDER_HOOK_NAME`, `KANDER_DELIVERY_ID`, `KANDER_DELIVERY_ATTEMPT`
- `KANDER_SERVER_URL` (set in both scopes; empty on server scope), `KANDER_PROJECT_ROOT`

To prevent feedback loops when a hook invokes `kander` CLI mutations:

1. `ignore_self` defaults to `true`, skipping events where `event.source == "hook:<name>"`.
2. `max_hop` defaults to `4`, skipping events where `event.hop >= max_hop`.
3. `exec.env` cannot override reserved `KANDER_EVENT_*`, `KANDER_HOOK_*`, `KANDER_DELIVERY_*`, `KANDER_EXECUTION_ID`, `KANDER_COORDINATOR_EXECUTION_ID`, `KANDER_START_ORDER`, or `KANDER_MANAGED` variables.

## Operating Hooks (`kander hook`)

`kander hook` is board-free (no `kander init` required), skips startup version refresh, supports `--json` across all 8 subcommands, and redacts all `${ENV_VAR}` templates, literal credential headers/env values, URL userinfo/query values, and signing secrets from both text and JSON output.

- `kander hook list [--scope worker|server|all] [--data DIR]` — lists hooks, load status, cursor summary, and delivery counts. Uses `GET /api/v1/server/hooks` online for a running local server, or zero-write read-only inspection offline.
- `kander hook show <name> [--scope worker|server] [--data DIR]` — prints the sanitized definition, cursors, and counts (prefers online `/api/v1/server/hooks` for running servers; never prints expanded env values or literal credentials).
- `kander hook check [<name>] [--scope worker|server|all] [--data DIR]` — validates schemas, executables, and `secret_file` permissions (prefers online `/api/v1/server/hooks` for running servers); warns when enabled workstation hooks exist without an installed worker service (`kander service install worker`).
- `kander hook test <name> [--scope worker|server] [--data DIR] [--event-file FILE | --type TYPE ...] [--fire]` / `kander hook test --schema` — dry-runs `match` evaluation, validates env expansion/URL/signing/executable/project-root resolution without side effects, and prints redacted previews in both text and JSON; `--event-file -` reads a single `api.Event` (or single-event `EventHistoryPage` from `kander event list --limit 1 --json`) from `stdin`, `--schema` prints the `api.Event` input schema, and `--fire` executes one live delivery with `source: "hook-test"` and `hop: 0`.
- `kander hook deliveries [<name>] [--scope worker|server|all] [--data DIR] [--status ...] [--limit N]` — lists recent deliveries (default 50, max 500).
- `kander hook retry (<delivery-id> | --hook <name> --dead) [--scope worker|server] [--data DIR]` — requeues failed/dead deliveries online (`POST /api/v1/server/hooks/retry`) or offline under an exclusive `server.lock`.
- `kander hook replay <name> (--event-id ID | --since TIME [--until TIME]) [--limit N] [--scope worker|server] [--server URL] [--data DIR]` — enqueues historical matching events (default 100, max 1000) atomically using a replay `dedupe_key` that preserves the original `event_id`. `--scope server` is strictly offline and refuses while `kander server` holds `server.lock`. `--scope worker` queries `GET /api/v1/events/history` and falls back to per-project history on `403 forbidden`.
- `kander hook reload [--scope worker|server|all] [--data DIR]` — reloads running server hooks (`POST /api/v1/server/hooks/reload`) or runs an immediate offline validation pass.

## Troubleshooting

```sh
# 1. Validate all hook definitions, executable paths, secret_file permissions, and worker service status
kander hook check

# 2. Dry-run a hook against a synthetic event (checks match rules, env expansion, URL, signing, and cwd)
kander hook test slack-notify --scope server --type task.moved --project kander --state review

# 3. Inspect recent dead deliveries and error summaries
kander hook deliveries slack-notify --scope server --status dead --limit 20

# 4. Requeue dead deliveries after fixing the downstream endpoint or secret
kander hook retry --hook slack-notify --dead --scope server

# 5. Replay a specific historical event after stopping kander server (server scope) or live (worker scope)
#    Replace 'ep-example:42' with the actual historical event ID (<epoch>:<seq>).
kander hook replay desktop-alert --scope worker --event-id 'ep-example:42'

# 6. Reload edited server hook files without restarting kander server
kander hook reload --scope server
```

## Inspecting Events (`kander event`)

Use the read-only `kander event` command group to query historical Protocol 19 events or follow live events without triggering project registration, service startup, or version refresh:

```sh
# Query recent historical events for the bound project
kander event list --type 'task.*' --limit 20

# Follow live events across all projects as NDJSON
kander event tail --all-projects --json

# Pipe a single persisted event history page directly into hook dry-run testing via stdin
kander event list --limit 1 --json | kander hook test slack-notify --scope server --event-file -

# Or pipe the first live matching event directly from tail
kander event tail --type task.moved --limit 1 --json | kander hook test slack-notify --scope server --event-file -
```

## Diagnostics (`kander doctor`)

`kander doctor` validates workstation hooks (`~/.local/share/kander/hooks/*.json`) and local server hooks (`<data-dir>/hooks/*.json`, when present) through its standard `ReportLine` channel without changing the `doctor --json` schema (`{healthy, lines, files}`). When enabled workstation hooks are present on a host without `NoWorkerService` and without an installed worker service, both `kander doctor` and `kander hook check` advise running `kander service install worker`.

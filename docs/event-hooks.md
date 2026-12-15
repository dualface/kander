# Event Hooks

Kander dispatches persisted Protocol 11 events to user-defined **event hooks** using a shared scheduling kernel (`internal/hooks`) across two hosts:

- **Server host (`kander server`)**: loads `<data-dir>/hooks/*.json`, consumes the local `events.sqlite` stream in-process, and runs **Webhook** hooks (plus optional **Exec** hooks when permitted by `ServerHooksPolicy.AllowExecHooks`). Webhook hooks run once on the server so remote notifications are never duplicated across workstations.
- **Workstation host (`kander worker`)**: loads `~/.local/share/kander/hooks/*.json`, subscribes to each registered server's event stream (falling back to per-project streams on `403 forbidden`), and runs **Exec** hooks with the workstation's local checkout, desktop, and shell environment.

Each host stores its own durable delivery queue and per-hook cursors in `<data-dir>/dispatch.sqlite` (server) or `<client-home>/dispatch.sqlite` (worker).

## Hook Definition Schema (v1)

One JSON file per hook: `<name>.json`. The filename stem must match `name` (`^[a-z][a-z0-9_-]{0,63}$`). Symlinks and reparse points are rejected.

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

### Exec Hook Example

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
    "command": ["{def_dir}/scripts/notify.sh", "{event.type}", "{event.task_id}"],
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

- `KANDER_EVENT_ID`, `KANDER_EVENT_TYPE`, `KANDER_EVENT_PROJECT`, `KANDER_EVENT_PROJECT_ID`, `KANDER_EVENT_TASK_ID`, `KANDER_EVENT_GROUP_ID`, `KANDER_EVENT_STATE`, `KANDER_EVENT_PREV_STATE`, `KANDER_EVENT_SOURCE`, `KANDER_EVENT_HOP`
- `KANDER_HOOK_NAME`, `KANDER_DELIVERY_ID`, `KANDER_DELIVERY_ATTEMPT`
- `KANDER_SERVER_URL` (worker scope)

To prevent feedback loops when a hook invokes `kander` CLI mutations:

1. `ignore_self` defaults to `true`, skipping events where `event.source == "hook:<name>"`.
2. `max_hop` defaults to `4`, skipping events where `event.hop >= max_hop`.
3. `exec.env` cannot override reserved `KANDER_EVENT_*`, `KANDER_HOOK_*`, `KANDER_DELIVERY_*`, `KANDER_EXECUTION_ID`, `KANDER_COORDINATOR_EXECUTION_ID`, `KANDER_START_ORDER`, or `KANDER_MANAGED` variables.

## Operating Hooks (`kander hook`)

`kander hook` is board-free (no `kander init` required), skips startup version refresh, supports `--json` across all 8 subcommands, and redacts all `${ENV_VAR}` and signing secrets from output and errors.

- `kander hook list [--scope worker|server|all] [--data DIR]` — lists hooks, load status, cursor summary, and delivery counts. Uses `GET /api/v1/server/hooks` online for a running local server, or zero-write read-only inspection offline.
- `kander hook show <name> [--scope worker|server] [--data DIR]` — prints the sanitized definition, cursors, and counts (never expands env vars or reads `secret_file`).
- `kander hook check [<name>] [--scope worker|server|all] [--data DIR]` — validates schemas, executables, and `secret_file` permissions; warns when enabled workstation hooks exist without an installed worker service (`kander service install worker`).
- `kander hook test <name> [--scope worker|server] [--data DIR] [--event-file FILE | --type TYPE ...] [--fire]` — dry-runs `match` evaluation and prints redacted previews by default; pass `--fire` to execute one live delivery with `source: "hook-test"` and `hop: 0`.
- `kander hook deliveries [<name>] [--scope worker|server|all] [--data DIR] [--status ...] [--limit N]` — lists recent deliveries (default 50, max 500).
- `kander hook retry (<delivery-id> | --hook <name> --dead) [--scope worker|server] [--data DIR]` — requeues failed/dead deliveries online (`POST /api/v1/server/hooks/retry`) or offline under an exclusive `server.lock`.
- `kander hook replay <name> (--event-id ID | --since TIME [--until TIME]) [--limit N] [--scope worker|server] [--server URL] [--data DIR]` — enqueues historical matching events (default 100, max 1000) using a replay `dedupe_key` that preserves the original `event_id`. `--scope server` is strictly offline and refuses while `kander server` holds `server.lock`. `--scope worker` queries `GET /api/v1/events/history` and falls back to per-project history on `403 forbidden`.
- `kander hook reload [--scope worker|server|all] [--data DIR]` — reloads running server hooks (`POST /api/v1/server/hooks/reload`) or runs an immediate offline validation pass.

## Diagnostics (`kander doctor`)

`kander doctor` validates workstation hooks (`~/.local/share/kander/hooks/*.json`) and local server hooks (`<data-dir>/hooks/*.json`, when present) through its standard `ReportLine` channel without changing the `doctor --json` schema (`{healthy, lines, files}`). When enabled workstation hooks are present on a host without `NoWorkerService` and without an installed worker service, both `kander doctor` and `kander hook check` advise running `kander service install worker`.

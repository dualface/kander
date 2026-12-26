# Board snapshot

`kander list --json` (the global `--json`, see [JSON output](json-output.md)) prints a machine-readable snapshot of the board. It is the interface an external view (first the Kander view of the dsh plugin) reads the board and the executing agents through, instead of parsing the table of `kander list` or reading `kanban/` directly. The released command contract is `rules/snippets/commands/list.md`; this document is the full contract.

## Command

```text
kander list [--agent-status] [--assignee NAME] [--submitter NAME]
            [--search TEXT] [--limit N] [--cursor TOKEN] [backlog|todo|working|handed_off|review|done|archived|trash]
```

- With the global `--json` the command prints one JSON object on stdout and exits 0. Without it the table output is unchanged.
- `--agent-status` (only with the global `--json`) requests worker observations and eligible local probes. Without it the command runs no terminal probe at all.
- A state argument limits the snapshot to the cards of that state. `--assignee`, `--submitter`, and `--search` filter the service list. See [Task queries and FTS5 search](distributed-server.md#task-queries-and-fts5-search).
- To paginate, pass `--limit` and continue with `--cursor` using the previous page's `next_cursor`. Text output prints this token on stderr when another page exists. The event `cursor` (without the `next_` prefix) is not a page token.
- `--agent-status` without `--json`, an unknown state, or an unknown option is a usage error (exit 2); with `--json` it is the error object with the code `usage`.
- Board read failures exit 1 with the same messages as the table form, as the error object with `--json`. Command notices appear in the optional `notices` array. (`api.CodeIndexRebuilding` remains exported as a wire constant for backward compatibility, though `project.sqlite` serves queries directly without a separate index rebuild.)

## Schema version 1

### Top level

| Key              | Type    | Value                                              |
| ---------------- | ------- | -------------------------------------------------- |
| `schema_version` | integer | `1`                                                |
| `change_token`   | string  | 64 lowercase hex digits, see "Change token"        |
| `generated_at`   | string  | RFC 3339 time in UTC, for example `2026-11-03T08:23:20Z` |
| `root`           | string  | service location `kander-server:<project-name>/`               |
| `project_id`     | string  | project identifier assigned by the service |
| `cursor`         | string  | position of the server event stream                |
| `next_cursor`    | string  | continuation token, omitted on the last page or without pagination |
| `tasks`          | array   | one object per listed card                         |

### Task

The optional `claim`, `flow`, and `handoff_outcome` fields are omitted when absent or empty. The remaining keys are present even when the value is empty. The CLI keeps the schema-1 `size` field. The REST summary also carries explicit `difficulty`, `risk` and `scale` for the [TUI](tui-board-refresh.md).

| Key           | Type           | Value                                                  |
| ------------- | -------------- | ------------------------------------------------------ |
| `task_id`     | string         | the task ID                                            |
| `title`       | string         | the card heading                                       |
| `state`       | string         | `backlog`, `todo`, `working`, `handed_off`, `review`, `done`, `archived`, `trash` |
| `size`        | string         | `small` or `large` (derived from `DIFFICULTY` and `SCALE` on cards with the assessment lines) |
| `type`        | string         | the `TYPE` field, for example `Feature`                |
| `task_group`  | string         | legacy task group ID, empty string for standalone cards |
| `owner`       | string         | the `OWNER` field (executing agent)                    |
| `submitter`   | string         | the `SUBMITTER` field (submission identity)           |
| `request`     | boolean        | true for a [request card](request-cards.md)           |
| `assignee`    | string         | the `ASSIGNEE` field (responsible person)              |
| `decision_mode` | string       | effective decision mode, `leader` or `assignee`       |
| `session`     | string         | the `SESSION` field                                    |
| `window`      | string         | the `WINDOW` field                                     |
| `launcher`    | string         | the part of `window` before the first colon            |
| `created_at`  | string         | the `CREATED_AT` field                                 |
| `flow` | object, optional | [Handoff and schedule facts](handoff-contract.md#scheduled-execution-and-reports) including predecessor, successor, authorization and next action |
| `handoff_outcome` | string, optional | shared-worktree handoff chain outcome (`pending`, `terminated`, `delivered`, or `no_delivery`), omitted when empty |
| `started_at`  | string         | the `STARTED_AT` field                                 |
| `finished_at` | string         | the `FINISHED_AT` field                                |
| `result`      | string         | the `RESULT` field                                     |
| `revision`    | integer        | the committed revision, equal to `kander show --json`  |
| `claim`       | object, optional | service claim described below |
| `agent`       | object or null | see [Claim and agent](#claim-and-agent)                                            |

Tasks are ordered by state in board order, then by sort time descending, then by task ID descending. The sort time is `STARTED_AT` for `working` and `review`, `FINISHED_AT` (or the `spec.md` modification time when it is empty) for `done`, and `CREATED_AT` for every other state; a missing value is `-` and sorts after every time. The JSON and text views preserve the same service order.

### Claim and agent

The [claim](../api/api.go) identifies the holder by `client_id`, `execution_id`, `owner` and `generation`. It carries `status` (`active`, `lapsed`, `lost` or `released`), `renewed_at`, `expires_at` and optionally `observation` and `branch_snapshot`. A lapsed holder can still renew until a takeover.

The client exposes `session`, `window` and `launcher` only when both the window and session match its saved local execution for this generation. Otherwise all three are empty.

- Without `--agent-status`, `agent` is normally `null`. A lost or lapsed claim still gets a status based on the service observation, or `unknown` if evidence is missing.
- With the flag, the client also displays available worker observations. For an active or lapsed claim with matching local routing, a local terminal probe takes precedence. A foreign window is never probed.
- An explicit worker observation of `stopped` survives lease expiry. An `alive` observation requires a standing claim and an age between zero and one lease lifetime, measured on the server clock. Lease loss alone leaves the process state unknown.

| Key             | Type    | Value                                                      |
| --------------- | ------- | ---------------------------------------------------------- |
| `status`        | string  | `alive`, `stopped`, `drifted`, `unknown`, `alive-orphaned`, `identity-mismatch`, `unprobeable` |
| `runtime_state` | string  | `idle`, `working`, `blocked`, `done`, `unreported`, `stopped`, `unknown` |
| `reason`        | string  | the localized classification detail                        |
| `observed_at`   | string  | RFC 3339 timestamp, adjusted to the client clock for worker reports                    |
| `valid`         | boolean | `false` when `status` is `unknown`                         |

For a local terminal the observer is `liveness.ObserveAgentStatus`, the batch observation behind the TUI agent status marks: one agent list per terminal backend, a pane facts probe as the fallback, and no session reverse lookup (unlike `kander check`). A card on a process-pane terminal (`dsh`, `tmux`, `tmux-session`: the pane reports its foreground command and session marker, not the agent) is probed with pane facts and classified by the `kander check` rules for such panes, with `runtime_state` `unknown`; the TUI marks still cover only terminals that report agent identity. A card whose launcher has no probeable pane, such as `foreground` or `console`, gets `status` `unknown`. A consumer that needs to act on a lost agent tests for `stopped`.

## Change token

[The client](../internal/remote/views.go) hashes the ordered task rows of this page with SHA-256. It clears the agent and claim observation timestamps and the lease renewal and expiry timestamps before hashing. A renewal that changes only these times leaves the token unchanged.

A revision, claim status, observation reason or other included field can change the token. Card contents enter through the projected fields and revision. The client never reads or hashes the full card body for this token. Top-level fields, including both cursors, are outside the digest.

Compare tokens for equality within the same query and page. Use `next_cursor` for pagination and `cursor` for event subscriptions, even when the token stays the same.

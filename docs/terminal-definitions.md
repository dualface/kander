# Terminal Definitions

A terminal definition is a JSON file that turns a terminal multiplexer into a Kander launcher without Go code. The built-in `dsh`, `herdr`, `herdr-core`, `luvus`, `tmux` and `tmux-session` launchers are embedded definitions ([`dsh.json`](../internal/terminal/builtin/definitions/dsh.json), [`herdr.json`](../internal/terminal/builtin/definitions/herdr.json), [`herdr-core.json`](../internal/terminal/builtin/definitions/herdr-core.json), [`luvus.json`](../internal/terminal/builtin/definitions/luvus.json), [`tmux.json`](../internal/terminal/builtin/definitions/tmux.json)) and run through the same `terminal.DeclarativeBackend` as user definitions. The operations a definition maps are the `terminal.Backend` operations described in [Terminal backends](terminal-backend.md).

## Fixed Boundaries

These points are the contract and are not extended:

- A step is one argv array. There is no shell interpolation and no scripting: no loops, expressions, variables beyond the listed placeholders, or embedded code.
- Output uses the four primitives of the shared output parser (`raw`, `last_line`, `json_field`, `regex`); field maps also support a path-scoped JSON regex as described below. Placeholder syntax, `{{` / `}}` escapes, and control-character rules are those of [Output parsing](output-parsing.md); this document does not restate them. Dotted paths (`json_field`, `json_regex`, `json_array`, `poll.until`, `stdout_json`, `stderr_json`) follow the escape rule of that document: `\.` names a key that contains a dot, written `\\.` in a JSON file. Terminal definitions use only the whole-document form (`format` omitted or `json`) with `source` `stdout` or `stderr`.
- When an operation cannot be expressed with steps, conditions and the four primitives, the `Backend` operation set is split differently, or Go code is bound through a registered hook. The format does not gain a scripting capability.

## Files, Search Path and Precedence

| Source   | Location                                                     |
| -------- | ------------------------------------------------------------ |
| embedded | `internal/terminal/builtin/definitions/<name>.json` in the binary |
| global   | `<global share dir>/terminals/<name>.json` (`~/.local/share/kander/terminals`) |

- Kander has no project share directory: a definition below `<main worktree>/.kander/share/terminals/`, left by a retired project install, is never read. `kander doctor` reports it; move a definition you still use into the global share. Every kander process, the background `kander worker` included, therefore sees the same definitions, and a relative `KANDER_CONFIG` of the worker resolves against its client directory.
- Precedence is embedded < global. A file replaces the same-name definition of a lower source as a whole; fields are never merged, so a user copy cannot run half old and half new.
- The file name without `.json` must equal `name`. Files are read without following symbolic links or reparse points; a link, a non-regular file, invalid JSON or a failed validation is reported and ignored, and the lower-precedence definition (or the built-in launcher) stays in force.
- A launcher name must be unique: it may not be `auto`, a Go launcher (`foreground`, `console`), or a launcher of another definition.
- User definitions are loaded on first use and their launcher names join configuration validation, so `launcher` in `config.json` and `kander start --launcher` accept them. `kander doctor` lists every user definition file with its launchers, a replaced file, or the validation error with the file path.
- A definition runs its programs as the current user, at the same trust level as standalone Schema v2 agent definitions under `~/.local/share/kander/agents/<name>.json` and the project `.kander-config.json`. It holds no credentials.

## Versioning

`schema_version` is `1`. It changes only on a breaking change; adding an optional field does not bump it. A file with an unknown version is rejected.

## Top-Level Fields

| Field          | Meaning |
| -------------- | ------- |
| `schema_version` | `1` |
| `name`         | Definition name, `^[a-z][a-z0-9-]{0,31}$`, equal to the file name; `DeclarativeBackend.DefinitionName`, and the `kander notify` direct channel `<name>-direct` |
| `binary`       | Command on `PATH` or an absolute path; `Backend.Executable` |
| `version_args` | argv printing the version (doctor, options panel); literal elements only, a placeholder is rejected |
| `capabilities` | `container` (must be `true`), `focus`, `pane_metadata`, `foreground_process`, `agent_identity`, `program_status`, `wait_output`, `session_report`; `POSIXOnly` follows each launcher's `requires.platform` |
| `address`      | Ordered `WINDOW` fields after `<launcher>:`, each `{"name": "session" | "container" | "pane", "pattern": <regex without capturing groups>}`; `pane` is required; without `container` the container is the pane itself (a terminal that holds one program per container); the default pattern is `[^:\s]+` |
| `launchers`    | Launcher name to launcher object (below); one definition may provide several launchers |
| `errors`       | Error classification rules (below) |
| `hooks`        | Mount point to registered hook name (below) |
| `ops`          | Operation name to operation object (below) |

A capability flag requires its operation (`focus`, `set_session_marker` for `pane_metadata`, `wait_output`), and an operation whose capability is false is rejected. `session_report` requires the `report_session` hook. Callers pick the process-pane policies (liveness, notify, takeover) from `foreground_process` and `pane_metadata`, and the agent-pane policies from `agent_identity` (pane facts then carry `agent`, `agent_status`, `agent_session`, `agent_session_kind` and `container`, and `topology` lists pane IDs through `rows`).

`program_status` requires `agent_identity` and may also declare `agent_list`. Its pane facts carry `agent_app`, the `status.app` the program reported through OSC 7501, instead of `agent`, and `agent_status` holds the reported state. The host maps that state onto Kander's words: `idle`, `working`, `blocked` and `done` pass through, `error` becomes `blocked` with the reason `error`. An empty `agent_app` means the pane has not reported yet; callers then treat a reporting agent as undecided rather than absent. For an agent without a reporting `program_status` declaration an empty `agent_app` is the normal state: callers prove the pane by its session marker instead. A launch on such a backend delivers a pane prompt to a reporting agent only after the pane reported the declared app, and to an agent that does not report once its screen shows the `ready` mark.

`ParseAddress` applies the `address` patterns strictly. The read-only focus path (`ParseFocusAddress`) also accepts the same number of fields when each is a plain colon-free segment, which keeps legacy IDs without a prefix focusable.

## Launchers

```text
"launchers": {
  "<launcher>": {
    "auto_priority": <int, optional>,
    "background": <bool, optional>,
    "origin_env": ["<VAR>", ...],
    "origin_pane_env": "<VAR>",
    "requires": {
      "platform": "posix" | "windows" | "any",
      "binary": <bool>,
      "inside_session": <bool>,
      "env": [{"name": "<VAR>", "value": "<optional exact value>", "trim": <bool>,
               "before_binary": <bool>, "skip_auto": <bool>, "auto_only": <bool>, "message": <message>}],
      "messages": {"platform": <message>, "binary": <message>, "env": <message>}
    },
    "started_lines": [{"when": <conditions>, "message": <message>}],
    "ops": {"<operation>": <operation object>}
  }
}
```

- `requires` is checked by `Prepare` before any container exists, in the order platform, the variables marked `before_binary`, binary on `PATH`, the remaining variables (each group in declaration order); a failure names what is missing. A variable with `trim` is compared without surrounding whitespace, and `{env.<VAR>}` expands to that trimmed value. A variable's own `message` replaces `messages.env` for it. The messages replace the generic diagnostics and may use `launcher`, `binary`, `platform` and `name` (the missing variable). `inside_session` is not a `Prepare` check.
- A variable with `auto_only` takes part in auto detection only; `Prepare` does not require it, so an explicitly chosen launcher also works outside the terminal's own session. It excludes `skip_auto` and `before_binary`.
- `background: true` declares that a process without a terminal or a session of this terminal, such as the resident worker, can create the launcher's containers. `kander doctor` records such a container launcher in its static host scan (`terminal.BackgroundLaunchers`) when its platform matches, its required binary is on `PATH`, and its required variables (except `auto_only` ones) are set. Live background discovery (`terminal.LiveBackgroundLaunchers`, reported dynamically by worker heartbeats, and `terminal.ResolveBackground`, used for worker-run `auto` fallback) additionally runs any declared `background_ready` hook and requires `HookOK`. The built-in `herdr-core` (priority 250, live-probed by `herdr-core-background-ready`) and `tmux-session` (priority 0) declare `background: true`; launchers that need the user's terminal (`tmux`, `herdr`, `luvus`, `dsh`) or the current terminal (`foreground`, `console`) do not.
- Optional `origin_env` (list of valid non-sensitive environment variable names; `PATH`, `KANDER_*`, `KANBAN_*`, URL/URI/DSN, and credential/secret names are rejected) explicitly lists the persistable locator variables captured for same-host scheduled starts (`terminal.OriginEnvKeys`: `HC_TERMINAL_ID`, `HC_SOCKET`, `HC_SESSION` on `herdr-core`; `HERDR_ENV`, `HERDR_WORKSPACE_ID`, `HERDR_SOCKET_PATH` on `herdr`; `LUVUS_ENV`, `LUVUS_PANE_ID` on `luvus`; `TMUX`, `TMUX_PANE` on `tmux`). Launch preconditions in `requires.env` are never exported automatically unless also listed in `origin_env` or `origin_pane_env`. Optional `origin_pane_env` names one variable from `requires.env` or `origin_env` (`LUVUS_PANE_ID` on `luvus`) whose live existence is verified via `container_exists` before claiming an origin-affinity start. Both fields keep `schema_version` 1.
- `auto` selects only launchers with `auto_priority > 0` and `inside_session: true` whose environment requirements hold, ignoring variables marked `skip_auto` (which `Prepare` still requires and reports), highest priority first, after the Go backends. The host policy stays in `internal/terminal`: `auto` resolves only among container launchers and never falls back to `foreground` or `console`, whose own preconditions (three TTY streams, native Windows) are Go code.
- `started_lines` render the launch report; the placeholders are `head`, `session`, `session_exists`, `workspace`, `project`, `container`, `pane` and `env.<VAR>`.
- `ops` replaces whole operations for this launcher; `tmux` and `tmux-session` share one definition this way.

## Operations

`posix` is `true` on POSIX and `false` on native Windows. A definition can select platform-specific steps with `"when": "field:posix=false"`. In `create_container`, the value comes from the platform `Prepare` checked. A target built without `Prepare` counts as POSIX. On Windows, `powershell_env` provides quoted PowerShell statements to set `KANBAN_DIR`, `KANDER_CONFIG`, `KANDER_LANG`, and `KANDER_CLIENT_HOME` to the caller's values. Each statement ends in `; ` and removes the variable if the caller's value is empty or unset. On POSIX, `powershell_env` is empty. Both inputs are optional additions to `schema_version` 1.

`cwd_quoted` is the startup directory, already quoted for a POSIX pane shell by `internal/launch`, and empty when `posix` is `false`. Use it verbatim, as in `cd -- {cwd_quoted} && exec {command}`; a definition never adds its own quoting. A definition that does not use it stays valid.

`pane_directory` reports the working directory of the pane's foreground process, and an empty `directory` while there is none to report. A launch uses it to confirm the pane entered the startup directory, so a definition that declares it must start the pane somewhere else and enter the directory itself, as tmux does with `respawn-pane -c /`. Without the operation a launch does not watch the pane. See [Startup Directory](launch-and-delivery.md#startup-directory).

| Operation            | Inputs (placeholders)                                   | Result fields |
| -------------------- | ------------------------------------------------------- | ------------- |
| `prepare` (optional) | `project`, `project_key`, `command`                     | `session`, `session_exists` (`true`/`false`), `workspace` |
| `create_container`   | `session`, `session_exists`, `workspace`, `project`, `project_key`, `cwd`, `cwd_resolved`, `label`, `label_name`, `title`, `posix` | `session`, `container`, `pane` (container and pane required; with an address without `container`, map the pane as the container) |
| `wait_ready` (optional; absent means ready) | `pane`, `timeout_ms` (the readiness budget: 15000, or 120000 with `extended_launch_timeouts`; `kander terminal test` always passes 15000) | none |
| `run_command`        | `pane`, `cwd_quoted`, `command`, `posix` (`true`/`false`), `powershell_env` | none |
| `pane_directory` (optional) | `pane` | `directory` |
| `set_session_marker` | `pane`, `value`                                         | none |
| `pane_facts`         | `pane`                                                  | `command`, `in_mode`, `dead`, `session_marker`, `agent`, `agent_app`, `agent_status`, `agent_session`, `agent_session_kind`, `container` |
| `read_output`        | `pane`                                                  | `text` |
| `wait_output`        | `pane`, `marker` (literal or `regex:` prefixed), `marker_literal` (the marker without a `regex:` prefix, else empty), `marker_regex` (the expression after `regex:`, else empty), `timeout_ms` | none |
| `deliver_text`       | `pane`, `text`                                          | none |
| `topology`           | `session`, `container`, `pane`                          | `session`, `container`, `pane_count`; optional `rows` whose matching rows' `pane` form the pane ID list |
| `container_exists`   | `session`, `container`, `pane`                          | exists when the steps succeed |
| `reverse_lookup`     | `agent`, `reference`, `process_name`                    | from `rows.result`: `session`, `container`, `pane` |
| `agent_list` (optional) | none                                                 | from `rows.result`, one entry per matching row: `pane` (required), `agent`, `agent_app`, `agent_status`, `agent_session`, `agent_session_kind`, `session_marker` |
| `focus`              | `session`, `container`, `pane`                          | focus notice |
| `close_container`    | `session`, `container`, `pane`                          | none |

Every template also accepts `env.<VAR>` and the stored step results `step.<store>.<field>`. `project_key` is the directory label plus an eight-digit digest of the project path. `label_name` is the label reduced to a terminal name: its lowercase ASCII letters, digits and hyphens (at most 23 characters), a hyphen, and eight random hexadecimal digits, so two launches of one card (a takeover opens its container before the old one closes) never share it. `title` is the display title of the container (`Target.Title`, see [Terminal backends](terminal-backend.md#6-session-identity-resolution)), or `label` when the launch sets none; Kander's own launches set none, so it equals `label`. It comes from card text, so a template that uses `{title}` must be exactly `{title}` (a whole argv element); validation rejects it joined with other text. `cwd_resolved` is `cwd` with symbolic links resolved (and so without a trailing separator), or `cwd` unchanged when it cannot be resolved; a definition that reads the new pane's directory back compares against both. `report_session` has no steps; it is the `report_session` hook.

An operation object is:

```text
{
  "steps": [<step>, ...],
  "candidates": <candidates, prepare and create_container only>,
  "rows": <rows, reverse_lookup and agent_list (required), topology (optional)>,
  "result": {"<result field>": "<template>"},
  "unavailable": [{"when": <conditions>, "message": <message>}],   // focus only
  "closed_when": <conditions over facts.*>                         // focus only
}
```

`steps` must not be empty unless `candidates` supplies them.

Optional `process_facts` receives `{pane}` and returns `pane` plus `processes`, a compact JSON array of objects with positive unique integer `pid` and non-empty `name` (at most 64 entries). Additional process object fields are ignored. The returned `pane` must equal the requested pane. Older definitions need not declare it; callers treat absent process evidence as unsupported, not a session match. The embedded herdr operation extracts `result.process_info.pane_id` and `foreground_processes` from `pane process-info --pane {pane}`. The hc operation reads `get.foreground` as one process, rejects a different address or a non-live terminal, and returns an empty list when foreground information is absent or null. This optional operation does not set `foreground_process`, which describes the separate process-pane classification mode.

Optional `agent_list` reports every agent pane in one call, so an observer of many cards (the TUI agent status) starts one process per backend instead of one `pane_facts` per card. It takes no inputs and declares no operation-level `result`; its required `rows` map, per matching row, `pane` plus the same agent identity fields as `pane_facts`. A pane reported twice fails the operation. Only a definition with `agent_identity` may declare it, and it never declares `rows.session`: callers compare the session themselves with `terminal.MatchAgentSession`. A pane missing from the list is not proof that it is gone; callers confirm it with `pane_facts`. Older definitions need not declare it, and adding it keeps `schema_version` 1. Program-status rows map `agent_app` and optionally `session_marker`; the backend marks every row as program status, including an unreported app, and applies the same `error` to `blocked` conversion as `pane_facts`. The embedded herdr operation reads `herdr agent list`. The hc operation uses the full `terminal.list` JSON-RPC response through `hc connect --json`, preserving OSC identity and session labels that `hc ls --json` omits. The embedded luvus definition does not declare it, because the status field of `luvus agent list` is not documented; luvus cards use `pane_facts`.


## Steps

An argv step may provide `stdin`: literal UTF-8 text, at most 64 KiB, with no NUL. It is never interpolated or passed through a shell. The runner closes stdin after the text. `Conn.RunInput` supplies an injectable input runner; when absent, `ProbeInputRunner` owns the process tree, uses the caller deadline or the default probe budget, and bounds each output stream to 4 MiB. Truncated output fails the step before parsing. Steps with neither `stdin` nor `unset_env` continue to use `Conn.Run`. A fail step cannot declare `stdin`.

An argv step may provide `unset_env`: one to 16 distinct environment variable names (`[A-Za-z_][A-Za-z0-9_]*`) the command does not inherit. Everything else of the caller's environment is kept; a variable that is not set is ignored. It is a fixed list, not a scripting feature: there is no way to set or compute a variable. A step with `unset_env` never uses `Conn.Run`: it runs through `Conn.RunEnv`, and when that is nil through `ProbeEnvRunner`, which owns the process tree and uses the caller deadline or the default probe budget (a step `timeout` stays on the context). Names compare exactly on POSIX and case-insensitively on Windows. No caller-chosen runner can ignore the list, because the step does not pass through it. `unset_env` cannot be combined with `stdin` and a fail step cannot declare it. Adding it keeps `schema_version` 1. The embedded `herdr-core` definition uses it on `deliver_text` to drop `HC_TERMINAL_ID`, so hc does not tag delivered text with `<hc from="…">`.

```text
{
  "store": "<name>",
  "when": <conditions>,
  "argv": ["<template>", ...],          // or
  "fail": <message>,
  "stdin": "<literal UTF-8 input followed by EOF>", // optional, argv steps only
  "unset_env": ["<VAR>", ...],          // optional, argv steps only, 1 to 16 names, not with stdin
  "output": {"source": "stdout" | "stderr", "parse": "<primitive>"},
  "fields": {"<field>": "<primitive>"},
  "expect": <conditions>,
  "gone_when": <conditions, pane_facts and container_exists only>,
  "poll": {"interval": "<duration>", "timeout": "<duration>" | "{timeout_ms}", "until": "matched" | "nonempty" | "json_field:<path>=<value>"},
  "on_error": "fail" | "continue" | "meta_missing",
  "timeout": "<duration>",
  "delay": "<duration>",
  "stop_on_success": <bool>,
  "messages": {"exec": <message>, "exit": <message>, "invalid": <message>,
               "not_json": <message>, "not_object": <message>, "missing_result": <message>,
               "gone": <message, with gone_when>}
}
```

- `poll.timeout` accepts `{timeout_ms}` only in `wait_ready` and `wait_output`, which receive that input; other operations name a fixed duration.
- Steps run in order. A step whose `when` does not hold is skipped. A `fail` step ends the operation with its message. A runtime value rejected during argv expansion is a failure of that step, so `on_error` applies to it.
- `argv` elements are expanded one by one. An element whose placeholder value is empty is dropped together with an immediately preceding standalone flag, as in agent definitions. A runtime value containing CR, LF or NUL fails the step; TAB and braces are allowed in runtime values.
- `output` extracts the step text (the raw stdout without it). `fields` apply one primitive each to that text; a primitive that does not match leaves the field absent. A `json_field` holding an object or array is retained as compact JSON, matching `output` extraction, so structured process facts can be passed through results. An `output` that does not parse fails the step as an invalid response (`KindInvalidResponse`). A `json_field` output is classified like a JSON API response: output that is not JSON is `KindNotJSON`, a root that is not an object `KindNotObject`, and a missing path `KindMissingResult`, each with its own optional message falling back to `invalid`; a path holding an object or array yields that sub-document as compact JSON with sorted keys, so `fields` can read inside it.
- `store` records the step under `step.<store>.*`: the declared fields plus `ok` (`true`/`false`), `detail` and `text`. A later step with the same store name replaces the record, which is how a legacy fallback read supersedes a missing primary field.
- Step and row `fields` additionally accept `json_regex:<dotted.path>:<pattern>`. This selects the exact JSON path, compacts its JSON value, then applies the shared regex parser with exactly one capture group. Strings retain their JSON quotes and escapes; absent or null paths produce `null`; invalid JSON and non-object intermediate parents leave the field absent. For example, `json_regex:address:^"(t[0-9a-z]+)"$` matches only a local top-level address, never `labels.address`. The hc definition uses this form to check the types of optional status and label values without interpreting unrelated label names. This form is limited to field maps, not step `output`.
- `expect` is checked after a successful command; when it does not hold the operation fails with the `invalid` message, whatever `on_error` says.
- `on_error: continue` records a failed command (or an output that does not parse) as `ok=false` with its `detail` and goes on; `meta_missing` does so only when `errors.meta_missing` classifies a non-zero exit. `fail` (default) ends the operation.
- `stop_on_success` skips the rest of the current step list after this step succeeds.
- `poll` reruns a succeeding command every `interval` until `until` holds on its text or `timeout` elapses (a failure). `matched` compares the `wait_output` marker; a failing command ends polling at once. `timeout` bounds the whole step.
- From the second command of an operation on, a cancelled or expired context ends the operation before the next command.
- `delay` waits that long before the step's command runs. It is a Go duration string such as `"500ms"`, must be positive, may not exceed 5s, and takes no placeholders; any other value fails the definition at load time. A step whose `when` does not hold is skipped without waiting, and a `fail` step cannot declare it. The wait is not part of the step `timeout`, which starts when the command runs. A cancelled or expired context ends the wait at once, and the operation fails without running the command. The built-in tmux `deliver_text` uses `"delay": "500ms"` on its `Enter` step: an agent TUI such as Codex treats an Enter that arrives right after typed text as part of a paste and does not submit the composer.

### Conditions

A condition set is one string or an array of string arrays: it holds when every condition of any inner array holds. Conditions are `prev_ok`, `prev_failed` (the most recent executed command), `field:<name>=<template>` (the value of a placeholder name equals the expanded template; a missing value is empty), `field_missing:<name>` (empty or absent), each optionally negated with a leading `!`. `when` may reference only stores of earlier steps.

### Messages

A message is a text template, `{"id": "<catalog id>", "args": [<message>, ...]}` rendered in the interface language, or `{"or": [<message>, ...]}` taking the first non-empty alternative. Unknown catalog IDs are rejected. Catalog IDs are internal to Kander and may be removed in any release; a user definition that must keep working across upgrades should use `template` or `or` instead of `id`. A definition that references a removed ID fails validation and is reported by `kander terminal list` and `kander doctor`. Step messages may use `detail`, `error` and `output`. `detail` is the run error (including a rejected runtime value), the trimmed stderr or `exit N` for a non-zero exit, the parse error for an output that does not parse, `output does not match the definition` for a failed `expect`, and `timed out waiting until <until>` for an expired poll. `error` is the run error or the trimmed stderr, and `output` the trimmed stdout. Without a message, a run failure keeps the raw error text, and an exit or invalid-output failure its detail.

## Candidates

```text
"candidates": {
  "values": ["<template>", ...],
  "steps": [<step>, ...],
  "select": [{"when": <conditions>, "result": {"<result field>": "<template>"}}],
  "fallback": [<step>, ...]
}
```

Each value becomes `candidate` and runs the steps with fresh candidate stores; the first `select` entry that holds picks it and sets result fields. When no value is picked, the candidate stores are discarded and `fallback` runs (for example a `fail` step, or steps that create a new session). The embedded `tmux-session` definition chooses its per-project session this way: an absent session is created, a session owned by this project (primary marker, then legacy marker) is reused, and a session of another project moves to the next numbered name.

## Rows

`reverse_lookup`, `agent_list` and `topology` scan one stored step output row by row:

```text
"rows": {
  "from": "<store>",
  "split": "lines" | "json_array:<dotted.path>",
  "fields": {"<field>": "<primitive>"},
  "expect": <conditions over row.*>,
  "checks": [{"when": <conditions over row.*>, "message": <message>}],
  "match": <conditions>,
  "session": {"kind": "<kind field>", "value": "<value field>"},   // reverse_lookup only
  "result": {"session": "...", "container": "...", "pane": "..."},
  "messages": {"missing": <message>, "invalid": <message>, "none": <message>, "ambiguous": <message using count>, "incomplete": <message using detail>}
}
```

- `split` defaults to `lines`, where blank lines are skipped. `json_array:<path>` takes the array at that path of the JSON output (a missing or non-array value fails with `missing`); each element becomes one row re-encoded as compact JSON with sorted keys, so `json_field` reads its members and a `regex` can check the encoded form (for example that `"agent":` is followed by a string or `null`).
- Every row must satisfy `expect`, otherwise the operation fails with `invalid`; then each of `checks`, in order, whose own message ends the operation when its condition does not hold.
- `reverse_lookup` maps `session`, `container` and `pane`; exactly one matching row is the result, while zero or several matches return `terminal.MatchError` with the count. `topology` maps only `pane` and collects the matching rows in order into `Topology.Panes`. `agent_list` maps `pane`, `agent`, `agent_app`, `agent_status`, `agent_session`, `agent_session_kind` and `session_marker` and returns every matching row. `process_name` is resolved only after the collection steps succeed, so a collection failure is reported before an agent definition error. In `reverse_lookup`, a condition of the form `field:<name>={process_name}` (and its negation `!field:<name>={process_name}`) matches when the field value equals the agent's `process_name` or matches the agent definition's `process_name_pattern` (when provided by the caller); custom terminal definitions using `{process_name}` require no changes, while messages and composite templates still expand `{process_name}` to the agent's `process_name`.
- `session` (reverse_lookup only) names the row fields carrying the reported session `kind` and `value`. Rows surviving `expect`, `checks` and `match` — which should narrow to the agent, since session identity is decided separately — are candidates: each is resolved with the shared agent-session rules (a missing kind is a direct id, `path` resolves through the agent's `session.file` declaration, unknown kinds stay undecidable). Exactly one resolved match returns the row's result; zero decided matches return `MatchError{0}`; several decided matches return `MatchError` with the count; any undecidable candidate returns `terminal.IncompleteLookupError` — an unfinished lookup, rendered by `messages.incomplete` (`{detail}` is the first unresolved reason). Candidates of another agent never affect the outcome. Without `session`, `match` alone decides membership as before.

## Error Classification

```text
"errors": {
  "gone": ["exit:<code>" | "stderr:<regex>" | "stdout_json:<path>=<value>" | "stderr_json:<path>=<value>", ...],
  "meta_missing": [...]
}
```

- A successful command whose output satisfies the step's `gone_when` (checked after `store`, before `expect`) is gone as well. Its detail is the step's optional `messages.gone`, or the neutral `the terminal reported the target as gone` without one. tmux 3.6 answers `display-message` for a closed pane or window with exit 0 and empty fields, so the embedded tmux definition declares `gone_when` on an empty answer with the gone message `the terminal answered the target with an empty response`.
- A non-zero exit matching `gone` makes `pane_facts` return the gone fact, whose detail is the step detail (trimmed stderr, or `exit N`), and `container_exists` return false; in other operations it is an ordinary failure. `stderr` rules see the trimmed stderr. JSON rules on the same dotted path share one resolved code: the first stream, in the order the rules name the streams, whose whole output holds a non-empty string at that path; a rule matches when that code equals its value. With `stderr_json` listed before `stdout_json`, a code in stderr decides even when stdout carries another one.
- `meta_missing` matters only for a step with `on_error: meta_missing`, which then continues with the field absent.
- Everything else is a command failure: `terminal.CommandError` with `KindExec` (the command could not run; deadline and cancellation stay detectable with `errors.Is`), `KindExit`, `KindNotJSON`, `KindNotObject`, `KindMissingResult` or `KindInvalidResponse`. Liveness, notify and takeover rely on this split to roll back, degrade or report.

## Host Policies

These stay in Go and are the same for every definition: `pane_facts`, `topology` and `reverse_lookup` run within the default probe budget when the caller has no deadline; launch-time operations run without a deadline; focus without a `focus` operation (capability `focus` false) returns `focus.unsupported` without running a command; otherwise focus probes the pane first (probe failure, gone or `closed_when` end it), runs its steps (the container-level switch) through the same step machinery as other operations, then an optional `focus_pane` hook. A failed focus step, or a `fail` step, ends focus with `focus.switch_failed`; without a declared message its notice is `<subcommand>: <run error, stderr, stdout or exit status>`. A step failure that `on_error` continues past makes the result a switch with the `focus.tab_only` notice.

## Hooks

`hooks` binds a mount point to Go code registered with `terminal.RegisterHook` during package initialization; a definition naming an unregistered hook is rejected. A hook returns a three-state `terminal.HookResult`:

| Mount point      | ok                  | degraded                                   | failed |
| ---------------- | ------------------- | ------------------------------------------ | ------ |
| `report_session` | reported            | `ErrNoReportChannel` with the note (launch warns) | the hook error |
| `focus_pane` (after the `focus` steps) | switched | switched with the `focus.tab_only` notice | `focus.switch_failed` |
| `place_container` (after `create_container`) | placed and named, or nothing to place into | the note becomes a launch warning | not used: the launch continues |
| `background_ready` (during live background discovery) | backend is running and ready | backend is skipped as unavailable | backend is skipped as unavailable |

The herdr hooks share one channel dial. On POSIX it connects to the unix socket at `HERDR_SOCKET_PATH`. On Windows herdr serves the named pipe `\\.\pipe\` followed by that path (a value that already starts with `\\.\pipe\` is used unchanged); the dial opens it for overlapped I/O so deadlines and cancellation apply, retries while every pipe instance is busy until the context ends, and returns the original error on failure without falling back to another channel.

The `report_session` hook owns the session socket handshake, then reads the identity back through the selected backend's `pane_facts` operation. An unset `HERDR_SOCKET_PATH` is degraded (launch warns); a socket dial, handshake or read-back failure is failed. Launch's existing retry and best-effort policy remain unchanged.

The `focus_pane` hook runs only after the `focus` argv steps have switched the container. `ok` completes focus, `degraded` preserves successful container focus with a warning, and `failed` reports an error. The herdr implementation degrades on a socket failure, preserving the existing tab-only result.

The `place_container` hook is not called by `create_container`: the launch layer calls it through the optional `terminal.ContainerPlacer` interface right after the container exists, because `CreateContainer` returns no warnings. It receives `container`, `pane`, `title`, `label`, and `project` (`Target.Project`) in `HookCall.Values`, plus optional `fallback_space` (`Target.FallbackSpace`, when non-empty) and `origin_fallback` (`"true"` when `Target.OriginFallback` is set); `title` is `Target.Title` and falls back to `label` when empty. It requires `capabilities.container`. Its result never fails a launch: a degraded or failed result is returned as a warning string, and a definition without the hook returns none. `create_container` itself also receives `{title}` with the same fallback.

The `background_ready` hook is an optional mount point in `schema_version` 1 used by `terminal.LiveBackgroundLaunchers` and `terminal.ResolveBackground` after static `background: true`, platform, non-`auto_only` environment, and binary checks succeed. It receives the resolved binary in `Conn.Program`, `ProbeRunner` in `Conn.Run`, the caller's environment in `Getenv`, and `"windows"` (`"true"` or `"false"`) in `HookCall.Values`. Only `HookOK` marks the launcher live; `HookDegraded` and `HookFailed` exclude it without failing the scan. A definition without `background_ready` passes live readiness whenever its static checks pass. The herdr-core implementation (`herdr-core-background-ready`) never starts a stopped core: on POSIX it dials the resolved Unix socket (`HC_SOCKET`, `config.toml`, runtime dir, or state dir) with a 2-second timeout, and on Windows it runs `hc server status --json` with a 5-second timeout and requires a numeric `pid`.

The herdr-core implementation (`herdr-core-place-tab`) resolves the target `herdr.space` (validated against `[A-Za-z0-9_-]+`) as follows: when `HC_TERMINAL_ID` is non-empty, it reads that calling terminal with `hc get` and takes its `herdr.space` label, falling back on `not_found` to a valid `fallback_space` or else (when `origin_fallback` is `"true"` and `project` is non-empty) to the project-matched space below. When `HC_TERMINAL_ID` is empty, it prefers a valid `fallback_space` first; if absent and `project` is non-empty, it resolves the space by calling `terminal.list` and matching local live terminals (excluding self and remote `machine/t...` addresses) whose effective working directory (`foreground.cwd` when non-empty, else `cwd`) equals `project` or is a subdirectory of `project`, falling back to `herdr-app` layout spaces whose `folder` equals `project` when no live terminal matches; only a unique valid `herdr.space` match proceeds, while 0 or multiple matches return `HookOK` without labelling or polling. Without a resolved valid `herdr.space` label, the terminal is not placed and the result is ok. Otherwise it labels the new terminal with that space and a new random `herdr.tab` of the form `tb` plus 32 lowercase hexadecimal characters, and, when the title, or else the container label, is not empty after control characters are removed and surrounding white space is trimmed, waits for Herdr App to create the tab in the `herdr-app` layout document (`doc.get` through `hc connect`); with no title it stops after labelling and writes nothing. It then names the tab by writing the document back with `doc.set` at the version it read: the document is decoded as generic JSON with numbers kept as text, only the `name` and the position of that one tab change (the tab entry is moved as it is to the end of the `tabs` of its space, and stays there when it already is last), and a version conflict rereads the document and redoes both changes on it before retrying. The title is written as a JSON string value after control characters are removed. The budgets are fixed and ignore `extended_launch_timeouts`: 3s per `hc` call, 5s for the tab to appear (polled every 200ms), 5 conflict attempts and 15s for the whole hook. A caller terminal that carries `herdr.space` while Herdr App is not connected to the core therefore costs each launch a bounded wait (5s of polling, within the 15s hook budget), then a warning.

### Hook Inventory

All shipped hook registrations live in `internal/terminal/builtin/builtin.go`; their implementations live in `internal/terminal/herdr` and `internal/terminal/herdrcore`. The inventory test checks every registered built-in name against this table.

| Hook name | Mount point | Purpose | Built-in definition |
| --------- | ----------- | ------- | ------------------- |
| `herdr-socket-session` | `report_session` | Report and read back the agent session | `herdr.json` |
| `herdr-socket-focus` | `focus_pane` | Focus the pane after tab focus | `herdr.json` |
| `herdr-core-place-tab` | `place_container` | Put the new terminal in a new, named tab, placed last, of the caller's or project's space | `herdr-core.json` |
| `herdr-core-background-ready` | `background_ready` | Probe whether a running herdr-core daemon is ready without auto-starting it | `herdr-core.json` |

Go code is still required for socket or other non-command-line protocols, and for platform-specific process-tree handling. Definitions do not gain scripts to implement these operations.

The herdr definition uses `pane get` for identity facts and checks the returned pane ID. `pane read` belongs only to `read_output`, which callers use for output diagnostics and agent readiness. Text and exit commands use `agent prompt`. Literal and regular-expression waits use the native `pane wait-output` command and its recent-output source; new-shell readiness uses the visible source. Tab creation reads the workspace from the launcher's required environment. The Go herdr backend is removed; installation-path hints belong to the menu.

### Herdr Compatibility Limits

The herdr definition uses the original catalog messages for JSON failures, command failures and tab-close cleanup. Topology wraps list-response failures, while reverse lookup preserves their unwrapped detail; runner failures on either list path retain their original detail.

For a malformed response with a string-valued `result`, the definition rejects the pane as `KindInvalidResponse`; the former Go backend used `KindMissingResult`. Both stop the exit wait of `kander dismiss` before container close, with different diagnostics. A valid pane response and the normal missing-result, not-object and not-JSON classifications are unchanged.

The herdr launch requirements preserve the former backend's order and messages: `HERDR_ENV=1` is checked before PATH, then the workspace is trimmed and checked for emptiness. The workspace requirement is excluded from auto detection, so a missing workspace is diagnosed after selecting herdr. The prepare operation guards and returns that normalized workspace without running a command; tab creation also expands the trimmed environment value. Topology checks first that each row is an object, then that its IDs are present, preserving the separate diagnostics for these failures.

Reverse lookup's validity expressions scan the complete row. An unrelated nested `agent`, `value` or `kind` with a non-string value can therefore reject an otherwise matching pane. The former backend checked only the top-level `agent` and `agent_session.value`; a path-aware type check would be needed to remove this stricter rejection.

The embedded herdr definition extracts `agent_session.kind` and `agent_session.value` and declares `rows.session`, so a `kind: "path"` report resolves through the agent's `session.file` declaration (pi's JSONL session header) instead of comparing the raw path string to the recorded session id. Candidates whose identity cannot be resolved make the lookup incomplete rather than a match, a mismatch, or a stopped observation.

## luvus Notes

The embedded luvus definition opens its pane with `pane split --cwd` and then verifies the directory with only steps and conditions: an `agent get` step polls `result.cwd` until it is non-empty and continues on error; a `pane close` step runs when the stored text equals neither `{cwd}` nor `{cwd_resolved}` (a failed readback stores no text, so it closes the pane too), so an older luvus that ignores `--cwd` leaves no orphan pane. Then the first `fail` step that holds ends the operation: `luvus.cwd_unreadable` when the readback step failed (`step.where.ok=false`), otherwise `luvus.cwd_mismatch` when the text equals neither directory. The pane move, rename and refocus that follow continue on error. Reverse lookup reads `agent list` rows and declares `rows.session` with an extracted `session_kind` field that luvus does not report today, so every session is a direct id; a same-agent pane without a session makes the lookup incomplete. Usage, prerequisites and limits are in [Terminal backends](terminal-backend.md#8-the-built-in-luvus-launcher).

## herdr-core Notes

The embedded herdr-core definition has a single-field address (`herdr-core:t8`), declares `program_status` and `background: true`, binds `background_ready` to `herdr-core-background-ready`, and uses `pane_metadata` to keep the session in the terminal label `kander.session` (read with `json_field:labels.kander\.session`; a terminal that carries only the former `kander-session` label is not recognized), written by `set_session_marker` and read back by `pane_facts` and `reverse_lookup`. Both `agent_list` and `reverse_lookup` send one literal `terminal.list` request to `hc connect --json`, validate the JSON-RPC version, request ID, absent error and result array, then select local live addresses. The reverse lookup compares the returned label with the requested session; remote addresses never become a local WINDOW. A `finished` or `lost` terminal is gone through `gone_when`; `not_found` is both a gone rule and a `meta_missing` rule, so `close_container` continues past a terminal that its `--rm` flag already removed. `HC_TERMINAL_ID` is `auto_only`. POSIX `create_container` forwards `PATH`, `KANBAN_DIR`, `KANDER_CONFIG`, `KANDER_LANG`, and `KANDER_CLIENT_HOME` (omitting unset values) and only runs `hc run`; the placement into the caller's or project's Herdr App space and the tab name are done by the `place_container` hook `herdr-core-place-tab` (see [Hooks](#hooks)), and the calling terminal's `herdr.tab` and `where` labels are not copied. Usage, prerequisites and limits are in [Terminal backends](terminal-backend.md#9-the-built-in-herdr-core-launcher).

## dsh Notes

The embedded dsh definition drives the `kander-dsh` plugin with `curl`, one `POST /op/<name>` per step with form fields. Its steps name the socket twice, `--unix-socket {env.HOME}/.dsh/kander/mux.sock --unix-socket {env.DSH_HOME}/kander/mux.sock`: curl uses the last one, and an empty `DSH_HOME` drops the second pair, so the socket follows `DSH_HOME` and falls back to `~/.dsh`. A step without form fields adds `-X POST`. curl runs with `--fail-with-body`, so a 404 `{"error":"gone"}` answer exits non-zero with that body on stdout and the `stdout_json:error=gone` rule classifies it. `create_container` runs `hello` first and two `fail` steps compare the plugin's protocol with the definition's own; the address has only `container` and `pane`, so no result carries a session. Usage and the socket protocol are in [dsh launcher](dsh-launcher.md).

## Example

A fragment of a two-field address definition:

```json
{
  "schema_version": 1,
  "name": "mymux",
  "binary": "mymux",
  "capabilities": {"container": true, "focus": false, "pane_metadata": true, "foreground_process": true},
  "address": [{"name": "container"}, {"name": "pane"}],
  "errors": {"gone": ["stderr:^no such pane"], "meta_missing": ["exit:4"]},
  "launchers": {"mymux": {"requires": {"platform": "posix", "binary": true, "inside_session": false}}},
  "ops": {
    "create_container": {
      "steps": [{"store": "new", "argv": ["new", "--cwd", "{cwd}", "--name", "{label}"],
                 "fields": {"container": "regex:^(\\S+)\\t", "pane": "regex:\\t(\\S+)"}}],
      "result": {"container": "{step.new.container}", "pane": "{step.new.pane}"}
    }
  }
}
```

A complete third-party definition with a fake terminal runs the full start, check, notify, takeover, focus and dismiss lifecycle in `cmd/kander/terminal_definition_e2e_test.go`.

## Submitting a new terminal definition

Run `kander terminal list` to inspect the embedded and global sources,
active launchers, overridden definitions and validation errors. `doctor` consumes
this same inventory and reports the same rejection diagnostic. List exits nonzero
when any definition is invalid. An invalid override is still visible even when
its lower-precedence definition remains active.

Before submitting a definition, run:

```sh
kander terminal test <name>
```

Attach the **complete output**, terminal version, operating system and definition
file to the contribution. `<name>` can identify a definition or one of its
launchers. Definitions are tried in inventory order (embedded, then global);
within each definition a matching launcher name is tried before
the definition name, and a definition-name match uses its first launcher in
sorted order. The first match wins, so an earlier definition named `<name>` is
selected before a later definition that provides a launcher `<name>`. For tmux, run `terminal test tmux` inside tmux;
`terminal test tmux-session` can create its own session outside tmux. The normal
launcher prerequisites still apply. Any definition load error aborts the check before creating a container. This
includes malformed files whose names cannot be decoded; the check never silently
tests a fallback. Normal runtime fallback remains unchanged.

The checker creates a unique labelled container with a temporary working
directory. It invokes the Backend methods below through the same declarative
engine used by launch, liveness and delivery. Each operation emits `pass`, `fail`
or `skip`; command traces contain actual argv, exit code and JSON-escaped
stdout/stderr summaries (at most 1024 characters per stream). Hook operations use
their declared socket channels; only their CLI read-back has an argv trace.

| Backend methods | Check |
| --- | --- |
| Name, Capabilities, Executable, VersionArgs | Identity, capabilities, binary and version output |
| AutoDetect, Prepare | Environment selection and launch preflight |
| CreateContainer | Unique label, nonempty container and pane |
| OpaqueAddress, ParseAddress, ParseFocusAddress | Address round trip; invalid address rejected |
| StartedLines | Render the launch report |
| WaitReady, RunCommand | Wait for readiness; start a known `sh` foreground reader |
| WaitOutput, ReadOutput | Confirm a unique output marker assembled inside the pane |
| SetSessionMarker | Write a unique marker and compare the PaneFacts read-back |
| ReportSession | Report an isolated test identity and compare its read-back |
| PaneFacts | Live pane; foreground command, dead and copy-mode fields; `pane_directory`, when declared, reports the directory RunCommand entered |
| Topology, ContainerExists | Owning container and exactly one pane; existence |
| ReverseLookup | Resolve the unique identity back to the created address |
| Focus | Focus the created pane with an attached client |
| DeliverText | Literal special characters plus Enter, confirmed by reader acknowledgement |
| CloseContainer | Close only the created container |
| PaneFacts, ContainerExists after close | Gone classification and false existence, without an ordinary error |

A reflection test requires every Backend method to have a check. Supplemental
metadata and post-close checks reuse the corresponding method. The inventory
evaluates capability requirements at runtime (`|` means OR, `&` means AND);
reverse lookup requires `PaneMetadata` or both `AgentIdentity` and `SessionReport`.
The optional requirements for WaitOutput, SetSessionMarker, ReportSession,
PaneFacts, ReverseLookup and Focus select success or unsupported assertions.
`Container` instead marks a prerequisite enforced by the Capabilities step:
when absent, that step fails and later steps are not executed. Checks labelled
`Container` therefore ignore the evaluated boolean; an empty expression imposes
no capability requirement. Absent pane metadata, native output waiting or
session reporting must produce `ErrUnsupported`. Without
`foreground_process`, PaneFacts must still succeed for a live pane, with empty
foreground fields; there is no separate foreground-query method to return
`ErrUnsupported`. Without a writable identity, reverse lookup must complete with
a zero-match `MatchError`. Unsupported Focus uses `focus.unsupported`. A normal
command failure is never accepted as an unsupported result.

`--skip-focus` skips supported focus checks. Without an attached tmux client,
the explicit outside-tmux/no-client result also produces a skip, not a failure.
Other focus failures fail the check. `--keep` skips CloseContainer and the
post-close checks, even after an earlier failure; it prints the retained address
and working directory. Remove the directory after manually closing that test
container. The default failure path attempts bounded cleanup and reports cleanup
errors; when cleanup fails it also prints the retained address. A failure always
exits nonzero. Steps following a failure are marked unexecuted.

The checker needs POSIX `sh` and `ps`; native Windows can list and validate
definitions but testing reports that no usable terminal is available. Before
waiting for literal input, the pane script reports its actual executable name
through `ps -p "$$" -o comm=`. PaneFacts and ReverseLookup compare against that
independent process marker, including platforms where `sh` execs another shell
image. The helper then reads text and prints acknowledgements; submitted text
is never executed as a shell command. It does not launch a real coding agent. Session reporting uses a
unique test reference on the newly created pane only; a terminal that requires
actual agent recognition may reject that check and must report the failure.

`go test ./internal/terminalcheck -run TestEmbedded -v` tests the final embedded
definitions. When tmux exists, it uses an independent socket, an isolated HOME,
and a seed session, then attaches a PTY client on Linux when available. It checks
both full focus and no-client skip without touching existing sessions. When
`bash` is installed, it also repeats the lifecycle with a `sh` trampoline that
execs `bash`, exercising a different foreground executable name. Herdr is
opt-in: only `KANDER_E2E_HERDR=1` with an available `HERDR_SOCKET_PATH` runs the
real lifecycle. Otherwise its test reports the precise skip reason. Preserve
that skip in contribution evidence rather than claiming a real herdr pass.
Luvus is opt-in the same way: only `KANDER_E2E_LUVUS=1` inside a luvus pane
(`LUVUS_ENV=1` and `LUVUS_PANE_ID` set) runs the real lifecycle against the
calling pane's luvus server. herdr-core is opt-in through
`KANDER_E2E_HERDR_CORE=1` with `hc` on `PATH` and a running core; it runs the
lifecycle with `--skip-focus` and checks that a forwarded variable reaches the
program in the new terminal.

# Agent Definitions

An agent definition is a standalone Schema v2 JSON file that declares how Kander launches, resumes, tracks, reviews with, and installs project rules for an execution/review agent without Go code. The built-in agents (`claude`, `codex`, `grok`, `cursor`, `pi`, `devin`, `opencode`, `kimi`, `droid`, `agy`) are embedded definitions under [`internal/config/agents/`](../internal/config/agents/) and load through the same registry as user-provided definitions.

## Files, Search Path and Precedence

| Source   | Location                                                   |
| -------- | ---------------------------------------------------------- |
| embedded | `internal/config/agents/<name>.json` in the binary         |
| global   | `<global share dir>/agents/<name>.json` (`~/.local/share/kander/agents`) |

- Kander has no project share directory: agent definitions are always loaded from the embedded set and the global share directory. Every `kander` process, including the background `kander worker`, sees the same global definitions.
- Precedence is `embedded < global`. A global file replaces the same-name embedded definition as a whole; fields are never merged across layers.
- The file name without `.json` must equal the top-level `name` field (`^[a-z][a-z0-9_-]{0,63}$`).
- Files are read through `internal/fs` without following symlinks or reparse points. A symlink, non-regular file, malformed JSON, or schema validation failure is reported by `kander agent list` and `kander doctor` (exiting 1) and ignored at runtime so that any lower-precedence embedded definition remains active and other agents are unaffected.
- `config.json` keeps only host-local switches under `agents.<name>` (`config_dir` for legacy built-in cleanup relocation, and `executor_code_mode` for built-in `claude`). Protocol definitions live exclusively in standalone Schema v2 JSON files.

## Versioning

`schema_version` is `2`. Unknown schema versions are rejected.

## Top-Level Fields

| Field | Required | Meaning |
| --- | --- | --- |
| `schema_version` | yes | Must be `2` |
| `name` | yes | Agent identifier (`^[a-z][a-z0-9_-]{0,63}$`), matching the `.json` filename |
| `display_name` | no | Human-readable label shown in TUI, `doctor`, and `kander agent list` (defaults to `name`) |
| `path` | yes | Executable name on `PATH`, absolute path, or `{def_dir}/...` relative path inside the agents directory |
| `process_name` | no | Foreground process name used for pane liveness checks (defaults to `filepath.Base(path)`) |
| `process_name_pattern` | no | Regular expression matching the entire foreground process name (anchored automatically by Kander; authors do not need `^` and `$`). A foreground process matches the agent when it equals `process_name` or matches `process_name_pattern`. An invalid pattern fails definition loading |
| `env` | no | Extra environment variables passed to the launched agent; values support single-pass placeholders (`{model}`, `{effort}`, `{session}`, `{session=}`, `{session_settings}`, `{cwd}`, `{task_id}`, `{def_dir}`, `{path}`). `KANDER_EXECUTION_ID` and `KANDER_COORDINATOR_EXECUTION_ID` are reserved and rejected |
| `args` | yes | `start` (required argv template), optional `resume`, optional `review` |
| `session` | yes | Session identity policy (`mode`, optional `allocate`, `discovery`, `file`) |
| `prompt_delivery` | no | `mode` (`"argv"` default, or `"pane"` with optional `ready` / `blocked` matchers) |
| `review` | no | Review invocation contract (required whenever `args.review` is set) |
| `exit_command` | no | Interactive command delivered on `kander dismiss` (for example `/exit`) |
| `rename_command` | no | Interactive session rename command template using `{name}` |
| `rename_delivery` | no | Confirmation/blocked screen matchers for `rename_command` |
| `program_status` | no | OSC 7501 reporting declaration (`{"reports": true, "app": "<app>"}`) |
| `session_settings` | no | JSON object rendered per launch into `<client home>/launch-settings/` with `{cwd}` expansion when `args.start`/`args.resume` uses `{session_settings}` |
| `models` | no | `supports_effort`, `defaults` (`large_model`, `small_model`, `large_effort`, `small_effort` — mapped to the four `models.kanban.<agent>` execution tiers `frontier`/`hard` and `standard`/`routine` — plus `review_model`, `review_effort`), `choices`, and `effort_choices` |
| `rules` | no | Project rules file target: `project`, optional `project_fallback`, and `integration` (`"markdown-reference"` or `"claude-import"`) |
| `config_home` | no | Global config directory metadata (`default`, `env`) |

### Models and Execution Tiers

Model configuration spans two separate layers:

- **Agent definition layer (`agents/<name>.json`)**: `models.defaults` keeps the compact two-value keys (`large_model`, `small_model`, `large_effort`, `small_effort`, plus `review_model` and `review_effort`). At load time Kander maps `large_*` to the default values of `frontier` and `hard`, and `small_*` to `standard` and `routine`.
- **User and project configuration layer (`config.json` and `.kander-config.json`)**: execution routing uses the four difficulty tiers (`routine`, `standard`, `hard`, `frontier`) under `kanban_agents.<tier>` and `models.kanban.<agent>.<tier>_model` / `<tier>_effort`. Legacy `large`/`small` keys are folded per file on load, missing tiers fall back to their adjacent tier (`routine` <- `standard`, `frontier` <- `hard`) and shared `model`, and every config write persists four-tier keys only. See [Multi-Model Routing](multi-model-routing.md) for the full routing, folding, and fallback rules.

The Options panel preserves the order of `models.choices`. The [built-in Codex definition](../internal/config/agents/codex.json) offers `gpt-6.3-astra`, `gpt-6.2-sol` and `gpt-6.1-sol`, in that order. Execution and review still default to `gpt-6.2-sol`. The choice list does not rewrite saved model IDs.

### Executable Name and Process Name

- `path`, `review.path`, `session.allocate.command[0]`, and `session.discovery.command[0]` accept a bare command on `PATH`, an absolute path, or `{def_dir}/<relative-path>` (forward slashes only, staying strictly inside the definition's directory, verified as a regular non-symlink file via `internal/fs`). `{def_dir}` is disallowed in embedded definitions.
- `session.allocate.command[0]` and `session.discovery.command[0]` also accept `"{path}"` to reuse the agent's own resolved `path`.
- When matching a pane's foreground process (liveness, `notify`, `dismiss`, reverse lookup, startup-directory confirmation, and worker stop), Kander treats a non-empty foreground process name as matching the agent if it equals `process_name` or matches `process_name_pattern` in full (`\A(?:<pattern>)\z`). Definitions without `process_name_pattern` keep exact `process_name` matching.
- The built-in `claude` definition sets `"process_name_pattern": "[0-9]+\\.[0-9]+\\.[0-9]+"` because the official macOS Claude Code installer stores the binary under a version-numbered filename (for example `2.1.358`), which `tmux` reports in `#{pane_current_command}`. Because global files replace built-in definitions as a whole, a user-maintained `~/.local/share/kander/agents/claude.json` is not updated automatically—add `process_name_pattern` manually if needed. Older Kander versions that do not know `process_name_pattern` reject definition files containing it as an unknown field.
- Host-local `agents.<name>` in `config.json` accepts only `config_dir` (built-in legacy cleanup relocation) and `executor_code_mode` (for built-in `claude`, scope `config.json` only).

### Argv Templates and `{prompt_file}`

Argv templates are expanded in a single non-recursive pass directly into process argv arrays (never via a shell). An element referencing an empty placeholder (other than `{session=}`) is dropped together with its immediately preceding literal flag.

- `args.start` / `args.resume` placeholders: `{model}`, `{effort}`, `{session}`, `{session=}`, `{session_settings}`, `{cwd}`, `{task_id}`, `{def_dir}`, `{prompt}`, `{prompt_file}`.
- When `args.start` or `args.resume` references `{prompt_file}`, Kander writes the launch instruction to a private UTF-8 temporary file under `<client home>/launch-prompts/` and passes its path via `{prompt_file}` in the argv template (instead of appending the instruction as an extra trailing argument). When `session.mode` is `"discovered"`, the same prompt file path is also passed to `session.discovery.command` via `KANDER_PROMPT_FILE` and `{prompt_file}`.
- `args.review` placeholders: `{model}`, `{effort}`, `{root}`, `{runtime}`, `{home}`, `{output}`, `{prompt_file}`, `{instruction}`, `{rules_dir}`, `{def_dir}`, and `{prompt_file:<name>}` for declared `review.prompt_files`.
- `review.last_message_report: true` adds the `last-message-output` contract to `review-contract.md` when the reviewer's final message is the complete report.

### Codex CLI compatibility

The built-in Codex definition passes the global `--no-daemon` option once per invocation to avoid sharing an app-server. Starts, takeovers, and chats use `codex --no-daemon`. Native resumes use `codex --no-daemon resume`, and reviews use `codex --no-daemon exec` with a trailing `-` to read the instruction from stdin.

If `codex --no-daemon --help` rejects the option, upgrade the Codex CLI on the execution host to a version that supports it (verified with 0.180.0). Kander does not retry without the option.

A global `agents/codex.json` replaces the entire built-in definition. Compare your file with `kander agent show --builtin codex`. To keep your custom settings, put `"--no-daemon"` first in each of `args.start`, `args.resume`, and `args.review`, before any subcommand. Use `kander agent check codex` to preview the active arguments without launching Codex.

## Session Policies

`session.mode` selects how Kander obtains and tracks the agent's session identifier:

| Mode | Behavior |
| --- | --- |
| `generated` | Kander generates a UUID before launch and passes it via `{session}` / `{session=}` |
| `none` | No persistent session ID; native `resume` starts a fresh session without prior context and emits a `launch_warning` notice |
| `allocated` | Runs `session.allocate.command` before launch (direct `exec`, no shell), parses the session ID via `session.allocate.output` (`source`, `parse` including `raw`, `last_line`, `regex:...`, `json_field:...`), and injects it into `{session}` |
| `discovered` | Runs `session.discovery.command` before launch (`KANDER_DISCOVERY_PHASE=snapshot`) and polls after launch (`KANDER_DISCOVERY_PHASE=scan`) until exactly one new session ID appears; supports `format` `json`, `jsonl`, or `lines`, `id_field`, and `match` filters (`{cwd}`, `{task_id}`) |
| `hook:<name>` | Delegates session discovery to one of the registered built-in Go hooks listed in [Hook Catalog](#hook-catalog) |

### Interactive session names

When an agent supports renaming its interactive session, `rename_command` (with `{name}`) and optional `rename_delivery` (`complete` / `blocked` matchers) let Kander name the session after launch.

### Session File (`session.file`)

When a terminal reports a session file path instead of a raw session ID, `session.file` (`format: "jsonl_header"`, `id_field`, optional `type_field`/`type_value`, `max_bytes`) tells Kander how to extract the canonical session ID from the file header.

## Wrapper Script Contract (`KANDER_*`)

Direct launches (`foreground`/`console`) and helper commands (`session.allocate.command` and `session.discovery.command`, including binaries referenced via `{def_dir}/...`) are invoked directly via the process API argv array with no shell. Container-terminal launches (`herdr`, `herdr-core`, `tmux`, `tmux-session`, `luvus`, `dsh`, or custom terminal definitions) render the validated argv and environment into a single pane command line (POSIX `env` + quoted argv on Unix; PowerShell `$env:` assignments + `&` invocation on Windows) for the terminal backend's `run_command` operation. Kander passes environment variables and argument placeholders strictly by consumer:

### Main Agent Launch (`start` / `resume`)

Environment variables injected after `def.Env` (taking precedence over `def.Env`):

| Variable | Description |
| --- | --- |
| `KANDER_AGENT` | Agent name |
| `KANDER_AGENT_BIN` | Resolved path to the agent executable |
| `KANDER_LAUNCH_CWD` | Working directory of the launch (worktree or project directory) |
| `KANDER_TASK_ID` | Task card ID (empty for non-card launches) |
| `KANDER_LAUNCH_KIND` | Launch kind (`card`, `triage`, `chat`) |
| `KANDER_SESSION_ID` | Known session ID if already allocated/generated (empty before discovery) |

(`KANDER_DISCOVERY_PHASE`, `KANDER_LAUNCH_START`, and `KANDER_PROMPT_FILE` are **not** passed to the main agent process; main launches receive the prompt file path through `{prompt_file}` in `args.start` / `args.resume`.)

### Session Allocation (`session.allocate.command`)

- **Environment**: `KANDER_AGENT`, `KANDER_AGENT_BIN`, `KANDER_LAUNCH_CWD`, `KANDER_TASK_ID`, `KANDER_LAUNCH_KIND`.
- **`command[1:]` placeholders**: `{cwd}`, `{task_id}`, `{model}`, `{effort}`, `{agent}`, `{def_dir}`.

### Session Discovery (`session.discovery.command`)

- **Environment**: `KANDER_AGENT`, `KANDER_AGENT_BIN`, `KANDER_LAUNCH_CWD`, `KANDER_TASK_ID`, `KANDER_LAUNCH_KIND` (`check` during `kander agent check --probe-discovery`), plus:
  - `KANDER_DISCOVERY_PHASE`: `snapshot` (pre-launch or `kander agent check --probe-discovery`) or `scan` (post-launch polling)
  - `KANDER_LAUNCH_START`: RFC 3339 UTC timestamp recorded immediately before launching the agent (empty during `snapshot`)
  - `KANDER_PROMPT_FILE`: Absolute path to the launch prompt file during `scan` when a prompt file is active (empty during `snapshot`)
- **`command[1:]` placeholders**: `{cwd}`, `{task_id}`, `{agent}`, `{phase}`, `{launch_start}`, `{prompt_file}`, `{def_dir}`.

## Program Status (OSC 7501)

`program_status` declares whether an agent reports its live state through OSC 7501 (`{"reports": true, "app": "<app>"}`). Agents without a reporting declaration still run on `herdr-core`: their pane is proved by the `kander.session` label alone, their state displays as `unreported`, and `notify`/`dismiss`/takeover do not wait for an idle report.

## Hook Catalog

Built-in Go hooks are reserved for agents whose session discovery depends on internal transcript/storage formats that cannot be expressed with a CLI command:

| Hook | Built-in agent | Capabilities |
| --- | --- | --- |
| `codex-rollout` | `codex` | Discovers the newly created rollout file after launch and resolves empty session references |
| `droid-sessions` | `droid` | Discovers the new Droid session after launch and persists it back to the card |
| `agy-transcript` | `agy` | Discovers the new Antigravity CLI brain transcript matching the launch prompt and persists the conversation ID |

## Authoring and Diagnostics CLI (`kander agent` and `kander doctor`)

Kander provides four board-free commands for inspecting, validating, and migrating agent definitions (all support `--json` and `--lang`):

- `kander agent list`: lists every embedded and global agent definition in precedence order with source, status (`pass`/`skip`/`fail`), display name, capabilities, and path or validation error. Exits `1` if any definition file is invalid.
- `kander agent show [--builtin] <name>`: prints canonical 2-space-indented Schema v2 JSON (preserving `{def_dir}`) suitable for saving to `~/.local/share/kander/agents/<name>.json`. Without `--builtin`, fails with exit `1` if a malformed global override exists for `<name>`. With `--builtin`, always outputs the embedded built-in original.
- `kander agent check [--probe-discovery] <name>`: runs read-only preflight checks without launching an LLM—validating Schema v2 and `{def_dir}` boundaries, resolving `path` / `review.path` / `session.allocate` / `session.discovery` executables, and expanding `start` / `resume` / `env` / `session_settings` / `review` templates with sample values. Passing `--probe-discovery` additionally executes `session.discovery.command` once in `snapshot` mode and validates its output with `ParseSessionList`.
- `kander agent migrate [--dry-run] [--yes] [--clean-config] [<name>]`: migrates retired Schema v1 inline `agents.<name>` definitions from the global `config.json` into standalone Schema v2 files under `<global share dir>/agents/<name>.json`.
- `kander doctor`: reports every external agent definition file (loaded, overriding built-in, or rejected) in the Environment section, emits an info-level migration hint when retired inline `agents.<name>` keys remain in `config.json`, and checks standalone external `allocate`/`discovery` helper executables for configured agents in the Agents section.

## Migrating Legacy `config.json` Agent Definitions

Upgrading from Kander v1 or v2.0.0-beta.16 may leave retired Schema v1 inline agent protocol keys (`schema_version`, `dialect`, `path`, `process_name`, `args`, `session`, `prompt_delivery`, `review`, `exit_command`, `rename_command`, `rename_delivery`, `program_status`, `session_settings`) under `agents.<name>` in `~/.config/kander/config.json`. Kander ignores those keys while keeping them in `config.json` for rollback safety, and reports them via `kander config` and `kander doctor` (info-level hints only; `doctor` never rewrites or migrates them automatically).

Use `kander agent migrate` to move them into standalone Schema v2 files:

1. **Preview first**: run `kander agent migrate --dry-run` (optionally with `--clean-config` or `--json`) to inspect each detected entry, its status (`migrate`, `clean_only`, `conflict`, `error`), target path, base built-in definition, and Schema v2 validation result without modifying any file.
2. **Convert and write**: run `kander agent migrate` (or `kander agent migrate --yes` in non-interactive shells / with `--json`).
   - Entries declaring `dialect` inherit from the named built-in Schema v2 definition: when `path` is omitted on a cross-dialect entry, `path` defaults to legacy `AgentExecutableName(name)` (the built-in's own executable for built-in names or the entry name for aliases such as `agy-1`), while `process_name` stays inherited from the built-in dialect unless explicitly overridden so wrapper aliases still match foreground processes.
   - `args` merges per sub-field (`start`, `resume`, `review`), `exit_command`/`rename_command` preserve explicit empty strings, `session.allocate` + `session.json_field` map to `session.allocate.{command,output}`, and `session.discovery.args` maps to `session.discovery.command` prefixed with `"{path}"`.
   - Built-in entries whose migrated Schema v2 definition is semantically identical to the embedded built-in are classified as `clean_only` and do **not** write a redundant global file (avoiding whole-file shadowing of future built-in updates). Built-in entries with substantive overrides write the global file and warn about whole-file shadowing.
   - Files are written atomically with `replace=false` through `internal/fs`, rejecting symlinks/reparse points and refusing to overwrite existing files.
3. **Clean `config.json` (optional)**: pass `--clean-config` to remove the retired keys of successfully written and `clean_only` entries from `config.json`. Cleanup runs under the config write lock, verifies that the retired keys have not drifted since planning, writes a `config.json.bak.<timestamp>` backup first, removes empty `agents.<name>` / `agents` objects, and preserves `config_dir`, `executor_code_mode`, failed/conflicting entries, and all unknown future keys.
4. **Verify**: run `kander agent list` and `kander agent check <name>` to confirm the migrated definitions load and resolve cleanly.

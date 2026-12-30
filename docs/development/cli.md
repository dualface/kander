# Command tree and CLI contracts

The module is `github.com/dualface/kander/v2`. Historical 1.x releases through `v1.6.6` used the unversioned module path. The single binary starts at `cmd/kander/main.go` and calls public `cli.Run`. The client and [server commands](../distributed-server.md) share the binary.

For a new command, check the [help source](../command-help.md), [JSON contract](../json-output.md) and [released rules](rules.md). See [events and hooks](server.md#events-and-hooks) for event commands.

## Registration and argument handling

Build one `github.com/spf13/cobra` tree per `Run`. Each implementation exports a `New...Command` builder such as `remote.NewShowCommand`, `launch.NewStartCommand` or `server.NewImportCommand`. Duplicate names panic in `cli.Register`. Keep parsers in `github.com/spf13/pflag`. Never parse command lines by hand.

| Registration | Owner |
| --- | --- |
| Core commands | `internal/cli` registers builders directly, including `terminal` from `internal/terminalcheck`, `agent` from `internal/agentcmd`, `next` from `internal/next` and `service` from `internal/servicecmd`. |
| `list`, `subscribe`, `gc` | `internal/liveness` registers from `init` so `--agent-status` and GC can observe agents and executors without adding these imports to the board library. |
| `check`, `review`, `web` | Each registers from `init` in the corresponding package under `internal/`. |
| `hook`, `event`, `migrate`, `project`, `server` | `internal/commands` registers from `init` using `internal/hookcmd`, `internal/eventcmd`, `internal/migrate`, `internal/remote` and the server groups. The project builder takes the offline project list from `internal/server`. |

The board package holds the card library used by the server, migration and tests. Keep command runners outside it. Client `init` binds an explicit service project through a sparse overlay and never creates local kanban state.

### Project binding

Declare service access with `command.RequireProject(c, unless...)`, including on `start`, `pick` and `web`. The root checks binding after validating arguments and flag combinations and before the command body runs.

- Exempt `--schema` for JSON-input commands including `review`, `decision record`, `residual record|triage` and `issue result`. Exempt `--project` and `--all-projects` for `event list|tail`. Boolean flags grant an exemption only when true.
- `project list`, `project show` and `project rebind` omit the declaration. A nameless `project show` and `project rebind` check the binding themselves.
- `guard-write` permits an unbound checkout and contacts the service only to confirm a task process's claims.
- Keep `check delivery`, `check overlap`, `hook`, `agent` and `issue repo|list|show` board-free.

## Subcommands

- **Setup and services** — `doctor`, `config`, `version`, `server`, `service`, `install`, `uninstall`, `migrate`, `gc`, `init`, `project`, `host`, `order`.
- **Integrations and interfaces** — `issue`, `terminal`, `agent`, `hook`, `event`, `web`, `subscribe`.
- **Tasks and delivery** — `list`/`ls`, `show`, `update`, `new`, `assign`, `decision`, `residual`, `move`, `pick`, `confirm`, `start`, `resume`, `notify`, `request`, `deliver`, `review`, `next`, `dismiss`, `check`, `guard-write`. The [notify contract](../../rules/snippets/commands/notify.md) also covers the distinct `request` command.
- **Internal commands** — `worker` (no arguments), `service run`, `service msix-startup` and `service msix-supervise` are hidden.
- **Help** — Cobra's `help` behaves like `--help` (`kander help [--json] [<command>]`). There is no `completion` command.

## `internal/cli`

`Run` executes the tree and returns the exit code. `NewRootWithOptions` supports `RootOptions{NoWeb}`. With no subcommand or arguments, run `DefaultRunner`, set by `internal/tui` at registration time. Keep `internal/cli` independent of `internal/tui`. Packaged MSIX StartupTask activation goes directly to `servicecmd.RunMSIXStartup`.

### Global flags

Apply `--lang {cn,tw,en,ja,ko}` before parsing through `config.ApplyLanguageArgument`. Support `--json` except for bare `kander`, `web` and the hidden internal commands. `migrate` accepts `--json` only with `--guide` and refuses interactive JSON runs with `interactive_required`.

### Startup maintenance

Bind the initialized configuration language before notices. In `startup.go`, report retired project installs and automatic legacy cleanup as notices. `skipsVersionRefresh` covers `agent`, `hook`, `event`, `migrate`, `project list --data` and writing `project` commands. `preserveEmptyOverlayForReadOnlyCommands` covers `event`, `migrate` and `project`.

Run startup maintenance first except for `version`, `help`, `install`, `uninstall`, `update` without a task ID, `host forget`, `host retirement`, `server retirement`, the hidden internal commands, bare MSIX StartupTask activation, the foreground server and `guard-write`.

## `internal/command`

- `NewRoot` uses GNU-style parsing. Accept both `--name value` and `--name=value`, including flags after positional arguments. Use `--` before free text starting with `-`. Reject single-dash long flags as unknown options. Use the shared once-only, checked and numeric flag values and argument and flag-combination rules.
- Return `ExitError` or `UsageError` from `RunE` on failure. `Report` maps errors to exit codes. Argument errors exit 2 with a localized message and the contract's Syntax lines.
- `internal/command/help.go` generates help from embedded contracts parsed by `rules/contract.go`. All requests show the full owning top-level command's help in English without color, independent of `--lang`. `--json` returns the same content as an object.
- `input.go` bounds stdin and permits a single read for `-` through `ReadInput`, `ReadNoSymlinkInput`, `ValidateSingleStdin` and `StdinConsumed`.
- `schema.go` generates reflection-based JSON schemas with `BuildSchema`, `PrintSchema`, `PrintMultiSchema` and `SchemaUsage`.
- `output.go` owns the deferred non-JSON prescan (`scanJSON`), JSON result, error and notice objects, failure classifiers, streams and interactive refusal. Use `commandtest` to run one command in a test.

## `internal/commands`

Registers the implementation commands (`hook`, `event`, `migrate`, `project`, `web`, and core CLI runners), wires `menu.PostV1InstallGuide` and the `menu.InspectAutoImport`/`RunAutoImport`/`RecordAutoImport` hooks to `internal/migrate` without introducing an import cycle, and builds the `server` command group into the same tree used by the binary and embedders.

## `internal/version`

Injected build version; String() returns it or `dev`.

## `internal/agentcmd`

`agent list/show/check/migrate`: board-free CLI for inspecting embedded and global Schema v2 agent definitions, exporting canonical JSON (with `--builtin`), migrating legacy `config.json` agent settings (`migrate`), and running read-only preflight checks (with optional `--probe-discovery` snapshot); depends one way on `config`/`process`/`probe`/`command`, never on `launch` or `review`.

## `internal/check`

Full-binary `kander check`: board-free delivery/overlap analyzers (including `AnalyzeDelivery` and `FormatDelivery` shared with `kander deliver`); no-mode delegates to liveness.

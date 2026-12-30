# Launch, delivery and terminal backends

See [launch and recovery](../launch-and-delivery.md), [terminal isolation](../terminal-backend.md), [process construction](platform.md#internalprocess) and [host execution](client.md) for related constraints.

## `internal/launch`

start/resume, explicit start plans and authorization, `kander deliver` (client-only six-step idempotent delivery, local target sync, and contained remote task-branch cleanup for standalone cards), host-private launch failure collection (`diagnostics.go`: stable codes, launch phases and observations, screen capture before close, sanitized summaries, final CLI diagnostic notices, and screen-free optional rollback reasons), `kander start --host` (`host_start.go`: the start order, its wait, and exit 0/1/3; `KANDER_START_ORDER` taken out of the environment of a start the worker runs, sent with its claim and part of its launch receipt key), structured Start/PreviewStart entry points reused by CLI/TUI, the project reference check of `start` that reads the executing agent's project rules file from the start base commit before the claim (`start_rules_reference.go`, `rules_reference_missing`), takeover launches, the executor-evidence judgement and `started-unresolved` result of late launch failures, `resume --adopt`, the process identity write of foreground and console and their native-resume refusal, board-free issue takeover sessions (`StartTriage`/`PreviewTriage`, evidence-path prompt, cleanup after a failed start), board-free chat sessions for the TUI chat box (`StartChat`/`PreviewChat`: configured Chat Agent, model, and effort, container launchers only, the typed message verbatim in the task file, cleanup after a failed start), liveness confirmation and version-based failure rollback; session identity (allocation before launch, the pre-launch snapshot, discovery after launch, the write-back of the discovered id, the resume judgment and the marker-repair judgment) goes through session providers: `session_provider.go` holds the interface, the registry, the single discovery polling loop, and the `generated`/`none`/`allocated` providers, while the discovery mechanisms (`discovered`, `codex-rollout`, `droid-sessions`, `agy-transcript`) live in `session_provider_discovered.go`, `session_provider_codex.go`, `session_provider_droid.go`, and `session_provider_agy_transcript.go`; `internal/config` lists all mechanism names with their capability flags and a consistency test keeps the two in step, see [Agent definitions](../agent-definitions.md#hook-catalog); reaches terminals only through `terminal.Backend` and degrades on backend capabilities. Failed card launches classify startup dialogs from the captured screen and emit CLI notices with the next steps for the launch outcome; when an agent's selected start/resume template consumes `{session_settings}`, private per-launch JSON files are written into `<client home>/launch-settings/` (pruning `.json` files older than 24 hours without following links before each write, deleting the file on a failed launch only when the verdict is cleanup and the container or process closed cleanly, and keeping it otherwise and on success).

## `internal/terminal`

The `Backend` interface every terminal access goes through: operations, `WINDOW` address contract, capability flags, `CommandError` classification, optional pane foreground-process evidence (`ProcessInspector` / declarative `process_facts`), the optional one-call agent pane list (`AgentLister` / declarative `agent_list`), the shared agent-session identity resolution (`MatchAgentSession` tri-state, `IncompleteLookupError`, agent `session.file` declarations), the tri-state agent match of pane facts (`PaneFacts.MatchAgent`, which compares a `ProgramStatus` pane by the OSC 7501 app the agent's `program_status` declares) and the address-free fallback backend (`AddressFreeBackend`), the optional `ContainerPlacer` extension (`PlaceContainer`, called by launch and `terminal test` right after `CreateContainer`) and `Target.Title` (the container display title, empty meaning the label), `BackgroundLaunchers` (the container launchers whose definition declares `background`), runners, the backend registry and auto resolution; see [Terminal backends](../terminal-backend.md). Also the declarative terminal definition format and validation, `DeclarativeBackend`, the hook registry with three-state results, and the search path of user definitions (embedded < global share; there is no project share); see [Terminal definitions](../terminal-definitions.md).

## Terminal implementations

`internal/terminal/herdr`, `internal/terminal/herdrcore`, `internal/terminal/direct`, `internal/terminal/builtin`, `internal/terminal/terminaltest`

The herdr socket hooks, the herdr-core `place_container` hook (`herdrcore`: the caller's space, a new tab ID, and the tab name and last place in its space through the `herdr-app` layout document, with versioned CAS writes) and no-container (`foreground`, `console`) Go backends; `builtin` registers the hooks from one inventory plus the embedded definitions under `builtin/definitions/` (`herdr.json` provides declarative `herdr`; `herdr-core.json` provides `herdr-core`, driven through `hc … --json` and the `place_container` hook, using `hc connect` with a literal JSON-RPC request for complete batch/session lists, exposing `get.foreground` through `ProcessInspector`, and identifying agents by their OSC 7501 reports; `luvus.json` provides `luvus`; `tmux.json` provides `tmux` and `tmux-session`; `dsh.json` provides `dsh`, which drives the `kander-dsh` plugin socket with `curl` and never takes part in `auto`); `terminaltest` is the fake terminal executable for tests; they never import launch, liveness, notify, takeover, focus, menu or tui

## `internal/terminalcheck`

`terminal list/test`, observable Backend conformance steps, capability checks, isolated lifecycle and cleanup; depends one way on terminal and never on launch or the board.

## `internal/focus`

Read-only consumption of card WINDOW: parses the address through the owning backend and calls its `Focus` operation; called asynchronously by the TUI.

## `internal/probe`

Generic bounded process execution with process-tree ownership, probe budgets, and localized deadline/cancellation diagnostics; `AgentVersion`, the agent `--version` probe that the doctor agent table and the Code Mode version check of `internal/launch` share.

## `internal/liveness`

the registration of the executor probe with `internal/remote`, check's liveness section, the `--agent-status` observation that the service `kander list` runs, the process identity check of foreground and console, session reverse lookup, the subscribe JSON Lines event stream (it ends after its first wake-up event unless `--follow` is given; a service subscription chains its event polls on the page cursor and writes `start-order-change` for the start orders of monitored cards), and the board-free batch agent status observation of the TUI and `kander list --json --agent-status` (`ObserveAgentStatus`: one `AgentList` per backend, `PaneFacts` fallback, process-pane terminals classified by foreground command and session marker, no reverse lookup).

## `internal/notify`

the service `kander notify` runner, the pane delivery and target probes that the worker's request delivery uses, private request-file creation and pane-output acknowledgement matching for the worker, and the target resolution of an explicit pane.

## `internal/takeover`

the service `kander dismiss` runner and the worker's agent stop, through backend topology, exit delivery and container close operations; the worker's stop keeps the container; a successful dismiss of a terminal card then removes its task worktrees through `internal/remote`.

## dsh plugin

- `integrations/kander-dsh/` is the dsh plugin (Node ESM, no runtime dependencies, vendored `@xterm/headless`, `@xterm/xterm`, and `@xterm/addon-fit` under `vendor/`, each replaced only as a whole file), not a Go package. Its host half (`lib/`) hosts dsh-launcher panes through `ctx.subprocess.spawnTerminal`, serves the socket protocol of [dsh launcher](../dsh-launcher.md) at `$DSH_HOME/kander/mux.sock`, elects the carrier host among the dsh hosts of one `DSH_HOME` through a file lock on a descriptor the host keeps open (taken with `flock(1)` on Linux, `O_EXLOCK` on macOS), and exposes `KanderHost` to the plugin's page routes. Its page half is the [Kander view](../dsh-kander-view.md): `lib/client.js`, a hand-written classic script for dsh's module loader that exports its pure logic as `logic` for the tests, plus the owner-only routes in `lib/routes.js` and the board lookup in `lib/boards.js`, which runs `kander` and `git` only asynchronously because `kander start --launcher dsh` calls back into the same host. A protocol change bumps `PROTOCOL_VERSION` in `lib/protocol.js` and the version `dsh.json` sends and compares, in the same commit.

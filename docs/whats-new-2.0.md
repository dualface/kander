# What's New in Kander 2.0

**English** | [简体中文](whats-new-2.0-cn.md) | [繁體中文](whats-new-2.0-tw.md) | [日本語](whats-new-2.0-ja.md) | [한국어](whats-new-2.0-ko.md)

Kander 2.0 moves board storage out of repository `kanban/` directories into a background server, adding cross-project navigation, multi-host execution, automatic task handoff, a local web UI, tiered model routing, and event hooks.

## Highlights

### Automatic handoff

Declare prerequisites (`PREREQUISITES`) or linear shared-worktree chains (`HANDOFF_TO`) on your cards and authorize the schedule once. `kander server` and `kander worker` then start each step in order without keeping a supervising agent open. See [Linear worktree handoff contract](handoff-contract.md) and [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports).

### Cross-project overview

Press `p` in the terminal board to view active `working` and `review` cards across every project on the server, and press `Enter` to jump to one. The same cross-project status is available under `Projects` and `In flight` in `kander web`. See [Local Web UI](web-ui.md) and [Distributed server](distributed-server.md).

### Local Web UI

Run `kander web` to open a local browser view of the board with live updates, task details, start and action forms, settings, workflow chart, GitHub Issues, and the cross-project overview. See [Local Web UI](web-ui.md).

### Multi-host execution

Connect `kander worker` instances on multiple machines to a single `kander server`. Check online hosts with `kander host list` and target a specific machine with `kander start --host <name> <task-id>`. See [Distributed server](distributed-server.md).

### Model routing and review modes

Cards route across four execution tiers (`routine`, `standard`, `hard`, `frontier`), each with its own agent, model, and effort setting. Review stages support `auto`, `required`, `skip`, and `self` (the executing agent reviews its own delivery), plus `combined` mode to run review roles in a single pass and keep token usage down. See [Multi-model routing](multi-model-routing.md) and [Workflow chart](workflow-chart.md).

### Event stream and hooks (`kander hook`)

Board activity (state transitions, claims, reviews, and start orders) is recorded as an ordered, persistent event log. Inspect or stream events with `kander event list` and `kander event tail`, or attach `kander hook` handlers to send webhooks to external services and bots or run local scripts on `kander server` and `kander worker` hosts. See [Event hooks](event-hooks.md).

## Changes from 1.x

- Board data is now stored by the background server. Your existing `kanban/` folder stays on disk untouched as a backup, but is no longer updated. Import existing 1.x boards from the TUI import prompt or with `kander migrate`.
- Kander no longer modifies agent global config directories. Rules are written to each project's `AGENTS.md` (and related rule files), which should be committed to the repository.
- Task groups and `orchestrate` are retired in favor of automatic handoff (`PREREQUISITES` and `HANDOFF_TO`).

See [Upgrading Kander from 1.x to 2.0](upgrade-v1-to-v2.md) and [Retiring task groups and orchestration](group-retirement.md) for migration details.

## In-app What's new dialog

After upgrading from any version earlier than `2.0.0` (including 1.x, `beta`, and `rc` prereleases), the terminal board opens the What's new dialog automatically. Fresh installs and upgrades from `2.0.0` or newer do not. Press `Enter` or `Esc` to close it for the current session, press `x` to keep it dismissed across future upgrades, or press `w` anytime on the board to open it again.

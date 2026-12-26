# What's New in Kander 2.0

English | [简体中文](whats-new-2.0-cn.md) | [日本語](whats-new-2.0-ja.md)

**Kander 2.0: Tasks move forward on their own—one board across all projects and machines.**

When you upgrade from any version before `2.0.0` (including 1.x, `beta`, and `rc` prereleases), the terminal kanban board opens the in-app What's new dialog automatically (fresh installs and upgrades from `2.0.0` or newer do not). Press `Enter` or `Esc` to close it for this run, press `x` to stop showing it automatically across future upgrades, or press `w` anytime on the board to reopen it.

## Highlights

### Automatic handoff

Queue several tasks at once; Kander starts them in order without an agent watching.

- Declare dependencies (`PREREQUISITES`) or linear shared-worktree chains (`HANDOFF_TO`) and authorize scheduled starts once; Kander's server and `kander worker` advance the chain automatically.
- Details: [Linear worktree handoff contract](handoff-contract.md) and [Scheduled execution and reports](handoff-contract.md#scheduled-execution-and-reports).

### All projects at a glance

Press `p` to view in-flight tasks across projects, and `Enter` to switch.

- The cross-project overview in the TUI (`p`) and the `Projects` / `In flight` views in `kander web` show active `working` and `review` cards across every project on the server.
- Details: [Local Web UI](web-ui.md) and [Distributed server](distributed-server.md).

### Browser kanban

Run `kander web`.

- Opens a local browser replica of the terminal kanban with live Server-Sent Events updates, task details, start/action forms, settings, workflow chart, GitHub Issues, and cross-project overview.
- Details: [Local Web UI](web-ui.md).

### Multi-machine work

Share one board and pick which machine runs each task.

- Run one `kander server` and connect workers (`kander worker`) on multiple machines. View connected hosts with `kander host list` and target a specific machine with `kander start --host <name>`.
- Details: [Distributed server](distributed-server.md).

### Save tokens

Use cheaper models for routine tasks and stronger ones for hard ones; reviews can be combined or self-reviewed.

- Four execution tiers (`routine`, `standard`, `hard`, `frontier`) route each card to the configured agent, model, and effort level.
- Review stages support `auto`, `required`, `skip`, and `self` (the executing agent reviews its own delivery), and `combined` mode runs enabled review roles in a single pass.
- Details: [Multi-model routing](multi-model-routing.md) and [Workflow chart](workflow-chart.md).

## Event Notifications (`kander hook`)

Kander 2.0 emits durable, ordered board events (such as task state transitions, claims, reviews, and start orders) and supports event-driven hooks via `kander hook`:

- **Webhook driver**: send HTTP notifications to external services, chat bots, or CI triggers.
- **Exec CLI driver**: run local scripts on `kander server` or `kander worker` hosts in response to events.
- **Event piping**: inspect or stream events with `kander event list` and `kander event tail`.
- Details: [Event hooks](event-hooks.md).

## What Changed from 1.x

- **Board data now lives in a background service.** Your old `kanban/` folder stays untouched as a local backup, but is no longer updated. Use the one-key TUI import prompt or `kander migrate` to import existing 1.x boards.
- **Agent global configs are no longer edited.** Rules are written into each project's `AGENTS.md` (and related project rule files), which should be committed to your repository.
- **Task groups and `orchestrate` are retired**, replaced by automatic handoff (`PREREQUISITES` and `HANDOFF_TO`).
- Details: [Upgrading Kander from 1.x to 2.0](upgrade-v1-to-v2.md) and [Retiring task groups and orchestration](group-retirement.md).

<div align="center">

<img src="docs/images/kander-icon.svg" alt="Kander logo" width="128">

# Kander

Strict rule-driven multi-agent parallel development with built-in independent review and delivery gates to ensure automated delivery quality.

**English** | [简体中文](README-CN.md) | [日本語](README-JA.md) | [한국어](README-KO.md)

</div>

[![Kander - Multi-Agent Kanban Workflow](docs/star-please.png)](https://github.com/dualface/kander)

> **Born from real engineering**  
> Kander has been used in production on [QuickTUI](https://quicktui.ai/) since August 2026. Code conflicts, race conditions, and complex bugs have shaped its agent scheduling, independent review, and crash recovery.
>
> On 2026-12-26, one Kander 2.0 server hosted **17 projects** and **5,544 task cards**. The QuickTUI board accounted for **3,235** completions. [Project counts and definitions](docs/production-stats.md#kander-v2-server-snapshot)
>
> | Completed cards | In the past 7 days | In the past 30 days |
> | --- | --- | --- |
> | **5,373** (96.9%) | **743** | **2,031** |
>
> The v1 study through 2026-10-29 covered **2,477** completed cards and **2,865** independent review runs across five projects. **51%** of review batches found must-fix issues. [Historical review and model data](docs/production-stats.md#historical-v1-review-and-model-study)
>
> In-depth reading: [Kander in Production](docs/KANDER_PRODUCTION_RETROSPECTIVE.md) | [Full Production Retrospective](docs/KANDER_PRODUCTION_RETROSPECTIVE_FULL_EN.md) (Deep Dive)

![Kander workflow](docs/workflow-en.svg)

### Key Features

- **Independent Review Gates, Combined & Self-Review Modes**: Physical isolation between execution and review with separate (`PMQA` / `Security`), first-round combined (`combined`), or executing-agent self-review (`self`) modes. PMQA catches semantic and state-machine bugs, blocking false-green tests.
- **Four-Tier Routing & Conflict-Aware Scheduling**: 3-axis card assessment (`DIFFICULTY`, `RISK`, `SCALE`) routes execution across four difficulty tiers, while static Git overlap analysis enforces safe parallel execution.
- **Terminal, Workspace & Browser UI**: Isolated parallel agent execution via Git Worktrees and `herdr-core` / `herdr` / `luvus` / `tmux` / `dsh` containers, paired with both the terminal kanban (`kander`) and the local browser UI (`kander web`).
- **Extensible Plugin & Event Architecture**: Declarative Schema v2 Agent plugins with wrapper scripts (`kander agent`), persistent Protocol 19 SQLite event logs (`kander event`), dual-host Webhook and Exec CLI event hooks (`kander hook`), and full CLI `--json`, `-` `stdin`, `--schema`, and HTTP `/api/v1` JSON interfaces.
- **SQLite Distributed Server & Zero-Token GitHub Integration**: `kander server` (`project.sqlite` + `events.sqlite`) and `kander worker` coordinate multi-host execution; GitHub integration reuses local `gh` credentials to browse, import, and sync issues directly from the board.

## 1. Quick Start

Running requires Git, plus at least one built-in agent (`Codex`, `Claude`, `Grok`, `Cursor`, `Pi`, `Devin`, `OpenCode`, `Kimi`, `Droid`, or `Antigravity (agy)`) or a custom Schema v2 agent plugin.

**macOS** — install with Homebrew (`kander-beta` for prereleases):

```sh
brew install dualface/tap/kander
# Or for prereleases:
# brew install dualface/tap/kander-beta

kander
```

**Linux** — download the binary directly:

```sh
ARCH=$(uname -m); [ "$ARCH" = x86_64 ] && ARCH=amd64; [ "$ARCH" = aarch64 ] && ARCH=arm64
curl -fsSL "https://github.com/dualface/kander/releases/latest/download/kander-linux-${ARCH}.tar.gz" | tar xz

./kander
```

**Windows** — install with WinGet (`winget install Dualface.Kander`, or `Dualface.Kander.Beta` for prereleases) or download `kander-windows-amd64.zip` / `kander-windows-arm64.zip` from [Releases](https://github.com/dualface/kander/releases), unzip it, and run `kander.exe`.

On first launch, if not yet installed, an interactive wizard starts. Once installation finishes, it is ready to use. Upgrading from Kander 1.x? Bare `kander` detects unimported 1.x `kanban/` boards for one-key import or walks you through migrating configuration and projects (re-run anytime with `kander migrate`); see [What's New in Kander 2.0](docs/whats-new-2.0.md) and [Upgrading Kander from 1.x to 2.0](docs/upgrade-v1-to-v2.md).

Four steps to get going:

1. Start an agent session and discuss the requirement or task there, making the goal and acceptance criteria clear. The agent's Plan mode is recommended.
2. Once the task is confirmed, the agent (with Kander rules loaded) confirms whether to launch it through the kanban flow. Confirm, and the task is created and started automatically.
3. When you have multiple requirements, repeat steps 1-2 for each one, continuously scheduling and launching tasks.
4. Check task status with the command-line interface:

```sh
kander
```

![Terminal kanban](docs/kanban-screenshot-01.png)

> The board contents above come from my real project [https://quicktui.ai](https://quicktui.ai/). QuickTUI is a tool for remotely operating the agents on your computer; it supports iOS/Android/macOS/Linux/Windows and is free to use.

### Terminal Kanban Shortcuts

| Key               | Description                                                             |
| ----------------- | ----------------------------------------------------------------------- |
| `Enter`           | View task details with Vim-style navigation                             |
| `m`               | Task action menu (start, move, archive)                                 |
| `p`               | Open cross-project overview of in-flight tasks (`Enter` to switch)      |
| `g`               | Open GitHub Issues overlay (browse and one-click import)                |
| `c`               | Open standalone Chat session (quick discussion without creating a card) |
| `o`               | Open Options and workflow settings                                      |
| `y`               | Copy selected task ID to clipboard                                      |
| `/`               | Filter and search task cards                                            |
| `r`               | Refresh board data                                                      |
| `w` / `u` / `?`   | Open What's new (`w`), upgrade instructions (`u`), or full help (`?`)   |

Further reading: [What's New in Kander 2.0](docs/whats-new-2.0.md) | [How to Advance Tasks Efficiently](docs/how-to-advance-tasks-efficiently-en.md) ([PDF slides](docs/how-to-advance-tasks-efficiently-en.pdf)).

## 2. Key Commands

- `kander`: Open the interactive terminal kanban board.
- `kander web [--listen ADDR] [--allow-host NAME]... [--no-open]`: Start the local Web UI (board, cross-project `Projects` / `In flight` views, GitHub issues, settings, workflow chart, doctor, agents, and hooks). It listens on loopback by default; use `--listen` to serve a trusted LAN, Tailscale, or VPN network, and `--allow-host` to accept additional host names. The connection is plain HTTP, so never expose it on a public server.
- `kander doctor`: Check and repair environment dependencies, agent and hook definitions, launchers, services, and rules configuration.
- `kander migrate [--guide] [--scan <dir>] [--from <project-dir>]`: Run or re-run the interactive Kander 1.x to 2.0 upgrade wizard (configuration migration summary, batch v1 `kanban/` project import and binding, and localized 2.0 usage guide; `--guide` prints the usage guide directly and supports `--json`).
- `kander project <list|show|rename|rebind|policy>`: List or inspect server projects (including offline `list --data <DIR>`), rename or rebind repositories, and manage server-backed Project Policy settings.
- `kander agent <list|show|check|migrate>`: Inspect built-in and global Schema v2 agent plugins, export canonical JSON (`show [--builtin] <name>`), validate definitions and probe discovery (`check [--probe-discovery] <name>`), or migrate legacy `config.json` agent entries (`migrate`).
- `kander hook <list|show|check|test|deliveries|retry|replay|reload>`: Manage event-driven Webhook and Exec CLI hooks across `kander server` and `kander worker`, inspect deliveries, dry-run/fire tests (`test --event-file -` / `--schema`), and replay historical events.
- `kander event <list|tail>`: Query Protocol 19 historical events (`list`) or stream live events as text or NDJSON (`tail`) without triggering project registration or service startup.
- `kander server <start|stop|restart|status|import|export|maintain|retirement|gc>`: Operate the distributed SQLite board server (`project.sqlite` and `events.sqlite`), import v1 boards, export read-only snapshots, inspect retirement sealing, and run offline maintenance.
- **Automation & Scripting**: Every command (except bare `kander`, `web`, `worker`, `service run`, and interactive `kander migrate` without `--guide`) supports global `--json` output; all 22 single-file CLI inputs accept `-` for bounded `stdin`; and all 16 JSON-input commands support board-free `--schema` self-discovery.

## 3. GitHub Integration

Linking a project to a GitHub repository needs the [GitHub CLI](https://cli.github.com/) (`gh`). Kander never asks for, reads, or stores a token; it reuses the credentials `gh` already manages.

On the terminal board, press `g` to open the GitHub issue list in an overlay.

## 4. Frequently Asked Questions (FAQ)

#### Q: How do I hand off a task card to a different Agent?

**A:** Stop the agent currently working on the card, launch a new agent, and prompt it to take over and continue task card `TASK-ID` (replace `TASK-ID` with the actual card ID). In the terminal kanban board, select the card and press `y` to copy its task ID.

#### Q: How do I chain dependent cards on a shared worktree?

**A:** Link cards linearly with `HANDOFF_TO` in `spec.md`, then preview and explicitly authorize the chain with `kander start plan` and `kander start authorize`. Track progress, recover, or inspect the final report with `kander start status`, `kander start recover`, and `kander start report` (see [Linear Worktree Handoff Contract](docs/handoff-contract.md)).

#### Q: How do I check the progress and status of unfinished tasks?

**A:** Start an agent (with Kander rules loaded) and directly ask for the current status and progress of any unfinished task cards.

## 5. Advanced Documentation

- [What's New in Kander 2.0](docs/whats-new-2.0.md)
- [Upgrading Kander from 1.x to 2.0](docs/upgrade-v1-to-v2.md)
- [Multi-Model Routing](docs/multi-model-routing.md)
- [Local Web UI (`kander web`)](docs/web-ui.md)
- [Agent Definitions & Plugins](docs/agent-definitions.md)
- [Event-Driven Hooks & Event Stream](docs/event-hooks.md)
- [Structured JSON Output, Stdin & Schema](docs/json-output.md)
- [Distributed Server & HTTP `/api/v1`](docs/distributed-server.md)
- [Review Disposition & Completion Gate](docs/review-disposition.md)
- [Card Transactions & Crash Recovery](docs/card-transactions.md)
- [Terminal Backends & Container Definitions](docs/terminal-backend.md)
- [Linear Worktree Handoff Contract](docs/handoff-contract.md)
- [Retiring Task Groups & Orchestration](docs/group-retirement.md)
- [GitHub Issue Import & Result Protocol](docs/github-issue-import.md)

## 6. License

This project is under the MIT License; see [LICENSE](LICENSE).

## 7. Changelog

Release notes live in [CHANGELOG.md](CHANGELOG.md).

## 8. More Projects by the Author

Explore other projects by [dualface](https://dualface.dev/):

- [Ullage](https://github.com/dualface/ullage-cli): a local daemon and CLI that shows subscription usage for Claude, ChatGPT, Grok, Cursor, and more.
- [ste-zh](https://github.com/dualface/ste-zh): an agent skill that makes agents report results in Chinese by ASD-STE100 principles: conclusion first, fixed status words, explicit verification state.
- [ask-user-question](https://github.com/dualface/ask-user-question): an agent skill that makes agents ask you to decide through their structured question tool, with a numbered text format as the fallback.
- [QuickTUI](https://quicktui.ai/): a full terminal for any coding agent, on your phone. Self-hosted, direct connection. Free for a single host.

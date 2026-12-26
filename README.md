<div align="center">

<img src="docs/images/kander-icon.svg" alt="Kander logo" width="128">

# Kander

Rule-driven multi-agent parallel development with independent review gates, automatic task handoff, and one shared board across projects and machines.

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

- **Independent Review Gates & Flexible Modes**: Separate execution from review with independent (`PMQA` / `Security`), first-round combined (`combined`), or executing-agent self-review (`self`) modes—catching logic defects, state-machine bugs, and false-green tests before merge.
- **Automatic Task Handoff & Parallel Scheduling**: Route cards across four difficulty tiers (`routine` / `standard` / `hard` / `frontier`), chain multi-card work with prerequisites (`PREREQUISITES`) or shared-worktree handoff (`HANDOFF_TO`) so Kander starts steps in order after authorization, and isolate parallel runs in Git Worktrees with branch-overlap checks.
- **Multi-Host Execution & Cross-Project Boards**: One `kander server` hosts all your projects while `kander worker` runs tasks across multiple machines (`kander start --host <name> <task-id>`). Track progress from the terminal board (`kander`, press `p` for all in-flight tasks) or the local browser UI (`kander web`).
- **Multi-Agent Ecosystem, Event Hooks & GitHub Issues**: Ships with 10 built-in CLI agents plus custom agent plugins (`kander agent`) and terminal backends (`herdr-core` / `herdr` / `luvus` / `tmux` / `dsh`), ordered event streaming (`kander event`) with Webhook and Exec CLI hooks (`kander hook`), and zero-token GitHub Issue browsing, import, and sync via `gh`.
- **Scriptable CLI & HTTP API**: Supports global `--json` output, bounded `-` `stdin` file input, board-free `--schema` self-discovery, and a stable HTTP `/api/v1` API.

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

1. In your Git repository, run `kander init --project <name>` to bind the project to your server, then commit the generated `AGENTS.md` (or `CLAUDE.md`) rule reference.
2. Start an agent session and discuss the requirement, making the goal and acceptance criteria clear. The agent's Plan mode is recommended.
3. Once confirmed, the agent creates the task card(s) and launches them through Kander (including authorized dependency or handoff chains when you queue multiple tasks).
4. Monitor tasks in the terminal board (`kander`) or local browser UI (`kander web`):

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
- `kander web [--listen ADDR] [--allow-host NAME]... [--no-open]`: Start the local Web UI (board, cross-project `Projects` / `In flight` views, GitHub issues, settings, workflow chart, doctor, agents, and hooks). Listens on loopback by default; use `--listen` for a trusted LAN, Tailscale, or VPN network and `--allow-host` for additional host names. Plain HTTP—never expose it on a public server.
- `kander init --project <name> [--local]`: Bind the current Git repository to a server project and write the project rule references (`AGENTS.md` / `CLAUDE.md`).
- `kander doctor`: Check and repair environment dependencies, agent and hook definitions, launchers, background services, and configuration.
- `kander migrate [--guide] [--scan <dir>] [--from <project-dir>]`: Run or re-run the Kander 1.x to 2.0 upgrade wizard (configuration migration summary, batch `kanban/` import and binding, and 2.0 guide; `--guide` prints the guide directly and supports `--json`).
- `kander project <list|show|rename|rebind|policy>`: List or inspect server projects (including offline `list --data <DIR>`), rename or rebind repositories, and manage server-backed Project Policy settings.
- `kander agent <list|show|check|migrate>`: Inspect built-in and custom agent definitions, export JSON (`show [--builtin] <name>`), run preflight checks (`check [--probe-discovery] <name>`), or migrate legacy `config.json` agent entries.
- `kander hook <list|show|check|test|deliveries|retry|replay|reload>`: Manage Webhook and Exec CLI event hooks on `kander server` and `kander worker`, inspect deliveries, run tests (`test --event-file -` / `--schema`), and replay events.
- `kander event <list|tail>`: Read historical board events (`list`) or stream live events as text or NDJSON (`tail`).
- `kander server <start|stop|restart|status|import|export|maintain|retirement|gc>`: Operate the background board server, import 1.x boards, export read-only snapshots, inspect retirement status, and run offline maintenance.
- **Automation & Scripting**: Most commands support global `--json` output (excluding interactive `kander`, `web`, `worker`, `service run`, and interactive `migrate` without `--guide`); single-file inputs accept `-` for bounded `stdin`, and JSON-input commands support board-free `--schema` self-discovery.

## 3. GitHub Integration

Linking a project to a GitHub repository needs the [GitHub CLI](https://cli.github.com/) (`gh`). Kander never asks for, reads, or stores a token; it reuses the credentials `gh` already manages.

Press `g` on the terminal board—or open `Issues` in `kander web`—to browse, import, and sync GitHub issues.

## 4. Frequently Asked Questions (FAQ)

#### Q: How do I hand off a task card to a different Agent?

**A:** Stop the agent currently working on the card, launch a new agent, and prompt it to take over and continue task card `TASK-ID` (replace `TASK-ID` with the actual card ID). In the terminal kanban board, select the card and press `y` to copy its task ID.

#### Q: How do I chain dependent cards on a shared worktree?

**A:** Link cards linearly with `HANDOFF_TO` in `spec.md`, then preview and explicitly authorize the chain with `kander start plan` and `kander start authorize`. Track progress, recover, or inspect the final report with `kander start status`, `kander start recover`, and `kander start report` (see [Linear Worktree Handoff Contract](docs/handoff-contract.md)).

#### Q: How do I check the progress and status of unfinished tasks?

**A:** Open `kander` (press `p` for in-flight tasks across all projects) or `kander web` (`In flight`), or ask any agent session with Kander rules loaded for the current status of unfinished cards.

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

# Kander Rule Loading

This file says where Kander is installed, which optional rule files exist, and when each one is read. `KANDER-AGENTS.md` sends every session here after the configuration and `KANDER-BASE-RULES.md`. This file is read in every session and is not controlled by the module switches.

## Scope

Kander is installed globally, once per user; there is no project install. The rules root is the directory containing `KANDER-AGENTS.md`:

| Logical name    | Path                                       |
| --------------- | ------------------------------------------ |
| Rules root      | `~/.agents/kander`                         |
| Command root    | `kander` on PATH (optional `~/.local/bin`) |
| Config file     | `~/.config/kander/config.json`             |
| Share dir       | `~/.local/share/kander`                    |
| Project overlay | `<main worktree>/.kander-config.json`      |

- Effective configuration = project overlay > scope `config.json` (or `KANDER_CONFIG`) > defaults. The overlay is merged at read time and is never copied into the scope file.
- The overlay may set `agents` executable paths and argv templates; trust it like the repository's own code.
- The Kander rules apply in a project whose committed project rules files (`AGENTS.md`, and `CLAUDE.md` for Claude) reference the rules entry `~/.agents/kander/KANDER-AGENTS.md`. `kander init` writes that reference; Kander writes no files into any agent's global configuration directory (`~/.agents/kander/` is the only global location Kander writes on the agent side).
- In every rule file, `kander` means the global `kander` on PATH.

## Language Details

- `agent_language` governs all user-facing replies, card titles and bodies, execution records, completion and review reports, and `notify`/`resume` messages; if missing or empty, use the user's language.
- Card `LANGUAGE` overrides configuration; `kander new` freezes it at creation. Cards without it use configuration. New and imported cards state this hard requirement for every related conversation. Task files supply it for old cards; delivery lines need no language suffix.
- Commit messages, comments, and identifiers follow project conventions.
- `language` selects only Kander's interface language.

## Optional Modules

| Config key            | Rule file                       | When to read                                          |
| --------------------- | ------------------------------- | ----------------------------------------------------- |
| `rules.code`          | `KANDER-CODE-RULES.md`          | When enabled, before changing code or verifying       |
| `rules.collaboration` | `KANDER-COLLABORATION-RULES.md` | When enabled, when starting a collaborative task      |
| `rules.git`           | `KANDER-GIT-RULES.md`           | When enabled, before branch, commit, or integration   |
| `rules.task_intake`   | `KANDER-TASK-INTAKE-RULES.md`   | When enabled, whenever a request is expected to change code, before any code write; also for a new bug or feature request |
| `rules.task_groups`   | `KANDER-TASK-GROUP-RULES.md`    | When enabled, when planning or running a task group   |
| `rules.review`        | `KANDER-REVIEW-RULES.md`        | When enabled, to decide review triggers and execution |
| `rules.reporting`     | `KANDER-REPORTING-RULES.md`     | When enabled, when reporting at the end of a task     |

- Read `KANDER-KANBAN-RULES.md` whenever kanban commands are used.
- Read `KANDER-ISSUE-RULES.md` whenever a GitHub issue is imported, investigated, or taken over, including a session started by `kander issue triage` or the issues overlay. Its untrusted-data and binding clauses are security requirements and ignore the switches.
- Read `leader/leader.md` when the user assigns project-wide leadership responsibility, or when continuing an existing leader role as feedback arrives or a patrol runs.
- `task_groups` depends on `git`.
- `review` reads the "Delivery Self-Check" of `KANDER-CODE-RULES.md` only when `code` is also on; with `code` off, `KANDER-REVIEW-RULES.md` "Preconditions and Execution" states what the author checks before review instead.
- With `task_intake` off, no plan options are presented and cards are created manually; a task group is still possible when `task_groups` is on.
- With `git` off, a single card follows the user's own working directory, branch, and delivery flow.
- With `review` off, no review is requested automatically, but `kander review` may still be invoked explicitly.
- With `reporting` off, real card results and the necessary execution records are still required.

## Phase Snippets

Phase rules live in `snippets/`; prompts and rule references name what to read. Every applicable rule binds whether read or not. Command contracts: `snippets/commands/`.

| Snippet | Read when |
| --- | --- |
| `snippets/card-content.md` | Creating, completing, updating, or reviewing card content |
| `snippets/execute-single.md` | Executing a card (start, resume, takeover) |
| `snippets/orchestrate-sessions.md` | Orchestrating; a blocked executing agent |
| `snippets/failure-recovery.md` | Terminating a card; a stopped or lost executing agent |
| `snippets/coordinator-checkpoints.md` | Task group checkpoints |
| `snippets/review-evidence-gate.md` | Before `move done`; review plans, batches, closures |
| `snippets/git-sync.md` | Around work items, before review and delivery (Git module) |
| `snippets/git-integrate.md` | Integrating a branch into its target (Git module) |
| `snippets/report-orchestration.md` | The orchestration summary (reporting module) |
| `snippets/execute-group-member.md` | Executing a task group member (start, resume, takeover, sync) |
| `snippets/orchestrate-start.md` | Orchestrating a task group: start entry to receiving deliveries |
| `snippets/orchestrate-review.md` | Review batches, dispatch-back, batch closure |
| `snippets/orchestrate-integrate.md` | Group merge-back, wrap-up, cleanup failures |
| `snippets/self-executed-group.md` | One session orchestrates and executes the members |
| `snippets/fix-round.md` | A `notify --kind fix` dispatch arrives |
| `snippets/wrap-up.md` | A `notify --kind wrap-up` dispatch arrives |
| `snippets/residual-triage.md` | Triaging the residual ledger (user request or Leader patrol) |

## Rule Wording

In a sentence that directs the agent, `must` marks an obligation, `never` marks a prohibition, and `may` marks a permission. A plain imperative sentence is an obligation. A sentence that describes the behaviour of a tool, the system, or a card uses these words in their ordinary sense, and `can` states a capability.

## Rule Precedence

- Explicit user instructions in the current session > the project-level `AGENTS.md` or `CLAUDE.md` closest to the target file > the user's own global rules > enabled Kander modules and the current scope's configuration > module defaults.
- A prompt Kander renders carries instance facts (task ID, dispatch ID, epoch, paths, language, size) and the exact command lines to run; those are authoritative for that run. The protocol itself comes from the rule files and the snippets, never from a prompt.
- When `AGENTS.md` and `CLAUDE.md` in the same directory conflict and no user instruction resolves it, stop only the affected operation and ask the user.

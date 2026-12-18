# Kander Rule Loading

Every session reads this file.

## Scope

The rules root is the directory containing `KANDER-AGENTS.md`:

| Logical name    | Path                                       |
| --------------- | ------------------------------------------ |
| Rules root      | `~/.agents/kander`                         |
| Command root    | `kander` on PATH (optional `~/.local/bin`) |
| Config file     | `~/.config/kander/config.json`             |
| Share dir       | `~/.local/share/kander`                    |
| Project overlay | `<main worktree>/.kander-config.json`      |

- Effective configuration = project overlay > scope `config.json` (or `KANDER_CONFIG`) > defaults.
- The overlay selects agents, models, and the service; trust it like the repository's own code. Its `agents` keys have no effect: `config_dir` and `executor_code_mode` come only from the scope `config.json`, and executable paths and argv templates only from agent definitions (`snippets/commands/agent.md`).
- The Kander rules apply in a project whose committed project rules files (`AGENTS.md`, and `CLAUDE.md` for Claude when the project has one; without a `CLAUDE.md` Claude reads `AGENTS.md`) reference the rules entry `~/.agents/kander/KANDER-AGENTS.md`. `kander init` writes that reference.

## Language Details

- `agent_language` governs all user-facing replies, card titles and bodies, execution records, completion and review reports, and `notify`/`resume` messages; if missing or empty, use the language the user writes in.
- Card `LANGUAGE` overrides configuration; `kander new` freezes it at creation. Cards without it use configuration. New and imported cards state this hard requirement for every related conversation. Task files supply it for old cards; delivery lines need no language suffix.
- Commit messages, comments, and identifiers follow project conventions.
- `language` selects only Kander's interface language.

## Rule Files

Every rule file applies to every project. Read each one when its trigger arrives:

| Rule file                       | When to read                                                                  |
| ------------------------------- | ----------------------------------------------------------------------------- |
| `KANDER-CODE-RULES.md`          | Before changing code or verifying                                             |
| `KANDER-COLLABORATION-RULES.md` | Before the first task of a session that changes files, asks the user to choose, or touches credentials |
| `KANDER-GIT-RULES.md`           | Before a branch, commit, or integration                                       |
| `KANDER-TASK-INTAKE-RULES.md`   | Before the first code write of a request expected to change code; also for a new bug or feature request |
| `KANDER-TASK-GROUP-RULES.md`    | Task groups, or checking `PREREQUISITES`                                      |
| `KANDER-REVIEW-RULES.md`        | To decide review triggers and execution                                       |
| `KANDER-REPORTING-RULES.md`     | When reporting at the end of a task                                           |
| `KANDER-KANBAN-RULES.md`        | Whenever kanban commands are used                                             |
| `KANDER-ISSUE-RULES.md`         | Whenever a GitHub issue is imported, investigated, or taken over |
| `leader/leader.md`              | When the user assigns project-wide leadership, or you continue a leader role |

## Phase Snippets

Phase rules live in `snippets/`; prompts, `kander next`, and rule references name what to read. Read each file when its trigger here or in "Rule Files" arrives, before acting; after a missed trigger, read it and fix non-compliance. Command contracts: `snippets/commands/`.

| Snippet | Read when |
| --- | --- |
| `snippets/card-content.md` | Creating, completing, updating, or reviewing card content |
| `snippets/card-assessment.md` | Assessing DIFFICULTY, RISK, and SCALE: creating, reviewing, or raising them |
| `snippets/execute-single.md` | Executing a card (start, resume, takeover) |
| `snippets/orchestrate-sessions.md` | Orchestrating; a blocked executing agent |
| `snippets/failure-recovery.md` | Terminating a card; a stopped or lost executing agent |
| `snippets/coordinator-checkpoints.md` | Task group checkpoints |
| `snippets/review-not-applicable.md` | No review role applies (`#Standalone Cards` for a card; `#Manual Path` for a group or refusal) |
| `snippets/review-run.md` | Before `kander review` runs a reviewer |
| `snippets/review-batches.md` | A review role runs: plan, assign, dispose, close |
| `snippets/review-evidence-gate.md` | A review role runs: the gate of `move done` |
| `snippets/review-mechanical.md` | A mechanical must-fix finding |
| `snippets/review-recovery.md` | An evidence command refuses, or `next_actions` is not empty |
| `snippets/reviewer-isolation.md` | Defining a custom reviewer |
| `snippets/request-cards.md` | A card with a `REQUEST` line |
| `snippets/verify-kander-server.md` | A verification starts a Kander server or worker |
| `snippets/git-sync.md` | Around work items, before review and delivery (Git rules) |
| `snippets/git-integrate.md` | Integrating a branch into its target (Git rules) |
| `snippets/report-orchestration.md` | The orchestration summary (reporting rules) |
| `snippets/execute-group-member.md` | Executing a task group member (start, resume, takeover, sync) |
| `snippets/orchestrate-start.md` | Orchestrating a task group: start entry to receiving deliveries |
| `snippets/orchestrate-review.md` | Reviewing a task group: batches, dispatch-back |
| `snippets/orchestrate-integrate.md` | Group merge-back, wrap-up, cleanup failures |
| `snippets/self-executed-group.md` | One session orchestrates and executes the members |
| `snippets/fix-round.md` | A `notify --kind fix` dispatch arrives, or the review of a card you execute reports findings |
| `snippets/wrap-up.md` | A `notify --kind wrap-up` dispatch arrives |
| `snippets/residual-triage.md` | Triaging the residual ledger |

## Rule Wording

In a sentence that directs the agent, `must` marks an obligation, `never` marks a prohibition, and `may` marks a permission. A plain imperative sentence is an obligation. A sentence that describes the behaviour of a tool, the system, or a card uses these words in their ordinary sense, and `can` states a capability.

**User decision.** Where a rule or command needs a user decision, its quote, or its reference, either the user's own decision or a recorded Leader decision satisfies it, the latter only within `snippets/orchestrate-sessions.md` "Adopting a Recommended Option" or "Delegated Decisions". Never present a Leader decision as the user's words. The asking agent never adopts its own recommendation.

## Rule Precedence

- Explicit user instructions in the current session > the project-level `AGENTS.md` or `CLAUDE.md` closest to the target file > the user's own global rules > the Kander rule files and the current scope's configuration > the configuration defaults.
- A Kander prompt or `kander next` output carries instance facts (task ID, dispatch ID, epoch, paths, language, size), exact command lines, and which rule file to read; those are authoritative for that step. Obligations and protocol still come from the rule files and the snippets, never from a prompt.
- When `AGENTS.md` and `CLAUDE.md` in the same directory conflict and no user instruction resolves it, stop only the affected operation and ask the user.

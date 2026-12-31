# Released workflow rules

## Scope and language

[AGENTS.md](../../AGENTS.md) governs development of Kander. Change [rules/](../../rules/) for workflows that ship to every project. Keep repository implementation details and the package map out of the shipped rules. Kander's own branch and card title conventions apply only here.

Maintain a single English copy of the rules. Preserve the [Language section](../../rules/KANDER-AGENTS.md#language) in the entry file. It directs agents to use `agent_language` for user communication, with a card's `LANGUAGE` taking precedence for that card.

## Loading and reading limits

The [entry file](../../rules/KANDER-AGENTS.md) defines language, wording and precedence. Reviewers started by `kander review` follow their review contract. Other sessions read `kander config --json --brief` first.

- Standalone executors follow [execute-core.md](../../rules/snippets/execute-core.md). It lists required reading by phase and review status and gives triggers for additional material. Executors get the current step's rule text from `kander next --read`.
- Other sessions, including supervised shared checkouts, read the [base protocol](../../rules/KANDER-BASE-RULES.md) followed by the [loading rules](../../rules/KANDER-LOADING-RULES.md). The latter lists scope paths, rule files and triggers.
- Task files for start, resume and takeover use [rule-loading-core.md](../../rules/templates/prompt/rule-loading-core.md) for standalone cards and [rule-loading.md](../../rules/templates/prompt/rule-loading.md) for shared checkouts and issue sessions.
- The base protocol and [kanban rules](../../rules/KANDER-KANBAN-RULES.md) define tool use. Load other rules and [leader guidance](../../rules/leader/leader.md) with its [references](../../rules/leader/references/) on demand. Start command lookup at the [command index](../../rules/snippets/commands/INDEX.md). Read the contract up to `## Output` and load later sections when needed.

[Reading budgets](../../rules/reading_budget.go) limit the bytes each role must read. Tests keep the lists in `execute-core.md` aligned with these budgets and check that removed material remains reachable. Give conditional guidance its own file or section with a clear trigger. Keep the limits intact.

## Installation and compatibility

Installation extracts the same rule files to `~/.agents/kander/` for every project. `kander init` writes a reference in each project's instruction files. It creates no project installation or customized rules. Repair deletes retired files only when their contents match the previous installation manifest.

All released rules apply to all projects. Configuration cannot turn them off. The scope file and project overlay accept the retired `rules` key with any value and issue no ignored notice. Saving either file or repairing the scope file with doctor drops it, like `install_rules` (`config.DropRetiredKeys`). Project policy uses `config.WithoutRetiredPolicyKeys`. See [Project policy](../project-policy.md).

For related changes, see [completion reports](board.md#completion-reports), [installation and legacy cleanup](installation.md), and [rules packages](../rules-packages.md).

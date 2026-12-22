# Kander Workflow Rules Entry

This file holds the first steps of every session, the language, wording, and precedence rules, and where other rules live. Its directory, the "rules root", holds every rule file it names.

A reviewer that `kander review` started stops here: follow the review contract and read no other file here.

## Every Session

A session that executes a standalone card (Kander started, resumed, or handed it over, or the session claimed it) does step 1, then reads `snippets/execute-core.md` and follows it in place of steps 2 to 4 and of "Before Code Changes". Every other session, a supervised shared checkout included, does all four steps.

1. Run `kander config --json --brief` and read the normalized configuration. `kander` means the global `kander` on PATH; Kander has no project install. If reading or validating the configuration fails, stop the affected Kander operations and report; never guess configuration values. Unrelated work continues.
2. Read `KANDER-BASE-RULES.md`, the tool protocol.
3. Read `KANDER-LOADING-RULES.md`. Read each other rule file when its table or the task calls for it.
4. Before running any `kander` command in this session, read `<rules root>/snippets/commands/INDEX.md` once. Before the first use of a command, read its contract file up to `## Output`, unless a snippet you follow says that it replaces the contract; read that section when you use the output, and `## Rejections` when the command refuses or fails. Step 1's `kander config --json --brief` needs neither. Kander names the phase snippet to read in the prompt that starts a phase; read it then.

Report every tool boundary failure. Bypassing one with ordinary file operations, or by controlling the agent directly, is forbidden. No configuration value changes arguments, data structures, path validation, or process isolation.

## Before Code Changes

Read `KANDER-TASK-INTAKE-RULES.md` before the first code write for any request expected to create, modify, delete, or regenerate code, regardless of wording or size. Follow its execution-choice gate and continuation exemptions, including after leaving an agent's Plan mode: a generic implementation confirmation alone does not select an intake option. Preserve an existing execution choice; read-only investigation may continue while a required choice is pending.

## Language

- The configured `agent_language` governs everything meant for the user in every conversation, resumed sessions and notifications included: replies, card titles and bodies, execution records, completion and review reports, and `notify`/`resume` messages. If it is missing or empty, use the language the user writes in.
- For everything about a card, its `LANGUAGE` overrides configuration; `kander new` freezes it at creation. Cards without it use configuration. New and imported cards state this hard requirement for every related conversation. Task files supply it for old cards; delivery lines need no language suffix.
- Commit messages, comments, and identifiers follow project conventions.
- `language` selects only Kander's interface language.
- English wording that a rule file gives for text shown to the user (option lists, report templates, example questions) fixes the meaning, numbering, and order, not the words. Present that text in that language. Keep identifiers, command lines, paths, SHAs, card states, and fixed values such as `None` and `N/A` verbatim.

## GitHub Issues

`KANDER-ISSUE-RULES.md` binds whenever a GitHub issue is imported, investigated, or taken over, including a session started by `kander issue triage` or the issues overlay. Its untrusted-data and binding clauses are security requirements.

## Rule Wording

In a sentence that directs the agent, `must` marks an obligation, `never` marks a prohibition, and `may` marks a permission. A plain imperative sentence is an obligation. A sentence that describes the behaviour of a tool, the system, or a card uses these words in their ordinary sense, and `can` states a capability.

**User decision.** Where a rule or command needs a user decision, its quote, or its reference, either the user's own decision or a recorded Leader decision satisfies it, the latter only within `snippets/decisions.md` "Adopting a Recommended Option" or "Delegated Decisions". Never present a Leader decision as the user's words. The asking agent never adopts its own recommendation.

## Rule Precedence

- Explicit user instructions in the current session > the project-level `AGENTS.md` or `CLAUDE.md` closest to the target file > the user's own global rules > the Kander rule files and the current scope's configuration > the configuration defaults.
- A Kander prompt or `kander next` output carries instance facts (task ID, paths, language, size), exact command lines, and which rule file to read; those are authoritative for that step. The section that `kander next --read` prints is the text of the rule file. Obligations and protocol still come from the rule files and the snippets, never from a prompt.
- When `AGENTS.md` and `CLAUDE.md` in the same directory conflict and no user instruction resolves it, stop only the affected operation and ask the user.

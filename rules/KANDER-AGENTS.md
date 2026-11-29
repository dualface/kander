# Kander Workflow Rules Entry

This file is the Kander rules entry. It is short on purpose: it names what every session must do first and where the rest of the rules live. The directory containing this file is the "rules root"; every rule file it names sits in the same directory.

## Every Session

1. Run `kander config --json` and read the normalized configuration. `kander` means the global `kander` on PATH; Kander has no project install. If reading or validating the configuration fails, stop the affected Kander operations and report; never guess configuration values. Unrelated work continues.
2. Read `KANDER-BASE-RULES.md`, the tool protocol.
3. Read `KANDER-LOADING-RULES.md`. It holds the install paths, the rule file table, the phase snippet list, and the rule precedence. Read each other rule file when that table or the task calls for it.
4. Before running any `kander` command in this session, read `<rules root>/snippets/commands/README.md` once. Before the first use of a command, read its contract file. Kander names the phase snippet to read in the prompt that starts a phase; read it then.

## Before Code Changes

Read `KANDER-TASK-INTAKE-RULES.md` before the first code write for any request expected to create, modify, delete, or regenerate code, regardless of wording or size. Follow its execution-choice gate and continuation exemptions, including after leaving an agent's Plan mode: a generic implementation confirmation alone does not select an intake option. Preserve an existing execution choice; read-only investigation may continue while a required choice is pending.

## Language

`agent_language` in the configuration is the language for the user: every reply, card, record, report, and the messages passed to `kander notify` and `kander resume`; when it is missing or empty, use the language the user writes in. The language requirement is binding for every conversation related to the task, including resumed sessions and notifications; it does not need to be repeated on each delivered instruction. A task card's `LANGUAGE` field overrides it for everything about that card; a card without the field uses the configuration. Commit messages, code comments, and identifiers follow the project's own conventions.

## GitHub Issues

`KANDER-ISSUE-RULES.md` binds whenever a GitHub issue is imported, investigated, or taken over, including a session started by `kander issue triage` or the issues overlay. Its untrusted-data and binding clauses are security requirements.

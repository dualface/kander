# kander orchestrate

Source: moved from `KANDER-KANBAN-RULES.md` "Command Contract" (syntax) and `KANDER-KANBAN-RULES.md` "Orchestrator Sessions" (preconditions)

## Purpose and users

Hands a confirmed plan to a separate orchestrator session. The plan has two or more cards, or at least one task group; the session advances and reports them in its own window. Used by the card creator under intake option 2; a plan of exactly one standalone card uses `start` instead.

## Syntax

```text
kander orchestrate [--agent <configured-agent>] [--launcher <launcher>] (--message TEXT | --message-file FILE) <task-id|task-group-id>...
```

## Arguments

- `task-id|task-group-id...`: the cards and groups in plan order; a group ID expands to its current members.
- `--message TEXT | --message-file FILE`: exactly one; the plan notes (order, parallel cards, groups and their merge-back steps, user decisions). `FILE` accepts `-` to read from standard input (at most 1 MiB; symlinks and reparse points are rejected for file paths).
- `--agent`, `--launcher`: as for `start`, except that the default agent is `kanban_agents.hard`, whatever the assessment of the cards. For `--launcher`, follow `snippets/commands/start.md` "Choosing the Launcher".
- `--operation-id <stable-id>`: identifies an intentionally new confirmed orchestration; reuse its value when retrying.

## Examples

```text
# Hand a task group to an orchestrator session
kander orchestrate --message-file /tmp/plan.md 20261118-example-group

# Hand two cards to an orchestrator with the launcher the user named and an explicit agent
kander orchestrate --agent claude --launcher tmux --message "Run the cards in order" 20261118-example-task 20261118-second-example-task
```

## Preconditions

- Only `backlog/` or `todo/` cards; every `backlog/` card must already pass the `todo` gate.
- No card named twice; every named group fully readable.

## Effects

- Launches the orchestrator session with the cards and notes. Writes no board state; the orchestrator advances cards with `pick` and `start`. The creating session then stops following the plan.

## Output

- On success the agent, launcher, and container address. With `foreground` the command returns only after the orchestrator exits. With `--json`: `agent`, `launcher`, `address` (empty without a container), and `tasks` (the task IDs); a `foreground` or `console` launcher is refused with `interactive_required` and exit status 2 before any container or agent exists; when the service project lookup that precedes the refusal gets no answer, the call ends with that error (`unreachable` or `not_ready`, exit status 1) instead, still before any container or agent exists, and repeating it once the service answers gives the refusal. Launch warnings are notices with the code `launch_warning`.

## Rejections

- A launch failure changes no card. It closes the container it created, removes the task file, and allows the same request again only when session rename moved the instruction to pane delivery, sending was never attempted, the delivery outcome is known, and that container was successfully closed. Every other failure keeps any created container, the task file, and the launch receipt; repeating the same request starts no agent (see Distributed launch receipts).
- A missing message, both message forms, no task IDs, or an unknown option is a usage error.

## Additional Syntax

```text
kander orchestrate --operation-id <stable-id> [--agent <configured-agent>] [--launcher <launcher>] (--message TEXT | --message-file FILE) <task-id|task-group-id>...
```

## Distributed launch receipts

With a configured server, the client records a private launch intent and fixed execution identity before any terminal effect. A repeat of a completed logical request returns the saved result. An interrupted or uncertain launch retains its task file, local process/window/session facts and private receipt; repeating the request does not launch another agent. Inspect the actual execution before recovery.

The supplemental `--operation-id <stable-id>` option identifies an intentionally new confirmed orchestration. Reuse its value when retrying. Choosing a new value does not settle an older uncertain launch; reconcile that execution first. This option never grants task or coordinator authority by itself.

# kander dismiss

## Purpose and users

Exits the executing agent of a finished card and closes its container.

## Syntax

```text
kander dismiss [--timeout SECONDS] <task-id>
```

## Arguments

- `task-id`: a card in `done/` or `archived/`.
- `--timeout SECONDS`: how long to wait for the agent to exit, in seconds, more than 60; default 120.

## Examples

```text
# Exit the agent of a finished card and close its container
kander dismiss 20261118-example-task

# Wait up to 180 seconds for the agent to exit
kander dismiss --timeout 180 20261118-example-task
```

## Preconditions

- For manual dismissal, confirm with the user before closing the container. Automatic dismissal uses the launch setting described below.
- `dismiss` accepts only `done/` or `archived/` cards (a `handed_off/` card is refused; wait for tail completion). It locates the pane by the card `WINDOW` (or a unique session reverse lookup). It requires the agent and session to match, the agent to be idle, and the container to hold only that pane. The agent definition must declare an `exit_command`.

## Effects

- Changes no card body or state. Sends the `exit_command` declared on the agent definition and closes the tab or window only after the agent process has exited.
- A successful dismiss, a replayed one or one that found the terminal gone included, then removes the card's task worktrees and local task branches (`snippets/commands/gc.md` "Automatic Removal"). A current directory that is a checkout of the card's repository protects the worktree it is inside. Each entry that stays and each failure is one notice on standard error; the output and exit code of the dismissal are unchanged.

## Automatic dismissal

When `auto_dismiss` was enabled at launch (the default), the standalone executor's first successful move to `done/` starts a separate dismissal for its own interactive task container. It waits up to five minutes for the agent to finish reporting, then uses the same identity checks and exit receipt as manual dismissal. It requires the final report signal requested by the task file and, when available, an idle or done agent status. Do not issue a second dismissal. If the session stays open, inspect `worker.log` in the client home and use manual dismissal as needed.

Turning the option off keeps newly launched sessions open. Starting a new executor with resume or takeover reads the current setting. Sending a message to a live session preserves its original setting. Manual claims, agents without an exit command, direct foreground or console execution, and supervised handoffs have no such automatic action.

## Distributed cleanup

With a configured server, dismissal reads the final task and execution record through REST and requires the exact owning host's private routing. Removing an execution secret keeps a separate token-free record of its final session, window and workspace. The record grants no task write or renewal authority.

- An unbound process on the owning host may dismiss after the checks above.
- A bound process may act only for its recorded execution. On shared-checkout tail completion, the supervised host automatically dismisses only drained predecessors of that completed chain—excluding unrelated sessions and the tail session itself, and preserving unconfirmed sessions without force-kill (`snippets/scheduled-execution.md`).
- A refusal describes the failed check without exposing credentials.

A card and execution record whose `SESSION` is only the agent of the retained session (for example `codex`, retained as `codex <id>`), in the same `WINDOW`, belong to an execution started before starts recorded the discovered session; dismissal accepts that pair and identifies the executor by the retained session. Every other difference is still refused as a scene or record mismatch.

The client checks final state, unchanged version and generation, and the exact local pane/session. It then runs every pre-send check of the pane (delivery probe, agent status, session match, and the container holding only that pane) and records a private exit intent only after they all pass, immediately before the first exit command is sent. When a pre-send check fails, for example because the agent waits on a permission dialog (`blocked`), nothing was sent and the receipt stays prepared: run `kander dismiss` again once the pane accepts delivery. A failure after the first send keeps the exit intent, because the agent may have received the exit command. It never reverse-searches a foreign or stale pane. When the recorded terminal no longer exists, the receipt is recorded as complete, one line names the task and the `WINDOW`, and the exit code is 0; a later run prints the ordinary dismissed line. A successful receipt is replayed without sending another exit command. An uncertain retry only recognizes a container already gone; otherwise it reports the retained receipt and leaves inspection to the operator. Dismissal writes no local board.

## Output

- The result of the exit and close steps. With `--json`: `task_id` and `outcome`, `dismissed` or `target_gone` (the container was already gone).

## Rejections

- A card claimed or reclaimed with `--owner`: it has no executor session to dismiss.
- Any identity, state, ownership, delivery, exit confirmation, or close failure, or a timeout, returns non-zero and preserves the working state; the command never force-kills or degrades to closing the container. `foreground`/`console` have no container: report an error without partial action. An agent without `exit_command` is refused.
- A missing task ID, a timeout of 60 seconds or less, or an unknown option is a usage error.

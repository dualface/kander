# kander guard-write

Source: moved from `KANDER-KANBAN-RULES.md` "Command Contract"

## Purpose and users

Runs the advisory pre-write check that agent hooks call before writing a path. Agents edit cards through `update`, never through this command.

## Syntax

```text
kander guard-write <path>
```

## Arguments

- `path`: the path about to be written.

## Examples

```text
# Check a path before writing it
kander guard-write src/main.go
```

## Preconditions

- None for an unbound checkout, which is always allowed. In a bound checkout, only confirming the claim of a task process needs a reachable service. It locates no board and does not read `KANBAN_DIR`.

## Effects

- `kander guard-write` is an advisory pre-write check (exit 0 allows, non-zero rejects) that is not atomic with an external write and covers no arbitrary shell command. It does not inspect state directories, cards, or legacy `<task-id>.md` files.
- The first applicable step decides. An unbound checkout is allowed, `kanban/` included. In a bound checkout it refuses the `kanban/` directory of the main worktree and every path below it, because task documents reach the board only through `update`. A process without `KANDER_EXECUTION_ID`, or whose execution has no task credential of this host for the current project, is allowed. These steps use local facts only: no request, no server or worker start, no file created in the client directory.
- A task process is refused when one of its task credentials is marked lost on this host. Otherwise the check asks the service whether every card the execution holds a task credential for still has its claim, and refuses at the first card that does not.

## Output

- Exit 0 to allow, non-zero with a reason to reject. With `--json`, an allowed write is one object with `path` (absolute) and `allowed` (true); a rejected write is the error object.

## Rejections

- A missing path or an unknown option is a usage error.
- A configuration file that exists but cannot be read or is invalid: exit 1.
- In a bound checkout, a path that is the main worktree's `kanban/` or below it is refused (exit 1).
- In a task process, local data that cannot be read (a relative `KANDER_CLIENT_HOME`, a damaged `client-id` or credential file): exit 1.
- In a task process whose task credential this host marked lost: `lease_invalid` (exit 1), with a message that the claim was lost; stop writing and report to the user.
- In a task process whose claim cannot be confirmed because the service is unreachable: `unreachable` (exit 1), with a message that names the reason and the next step: check the service and retry, and stop writing if the task was taken over.
- In a task process whose execution no longer holds a card's claim: `lease_invalid` (exit 1); another refusal of the service keeps its code.

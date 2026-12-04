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

- A checkout bound to a service project (`kander init`) and a reachable service. It locates no board and does not read `KANBAN_DIR`.

## Effects

- `kander guard-write` is an advisory pre-write check (exit 0 allows, non-zero rejects) that is not atomic with an external write and covers no arbitrary shell command. It refuses the `kanban/` directory of the main worktree and every path below it, because task documents reach the board only through `update`. When `KANDER_EXECUTION_ID` names a task credential of this host for the current project, it also refuses once the card's claim no longer belongs to that execution. It does not inspect state directories, cards, or legacy `<task-id>.md` files.

## Output

- Exit 0 to allow, non-zero with a reason to reject. With `--json`, an allowed write is one object with `path` (absolute) and `allowed` (true); a rejected write is the error object.

## Rejections

- A missing path or an unknown option is a usage error.
- A path that is the main worktree's `kanban/` or below it is refused (exit 1).
- In a task process whose execution no longer holds the card's claim: `lease_invalid` (exit 1).
- An unbound checkout: `not_configured`; an unreachable service: `unreachable` (exit 1).

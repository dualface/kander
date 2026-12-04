# Kanban Write Guard (kander guard-write)

In v2 the board lives in the server's data directory, and a task document reaches it only through `kander update` sent to the service. A `kanban/` directory in a project checkout is at most a legacy v1 board, which is migration input only; a file written there changes nothing on the board.

`kander guard-write` is a check for the pre-write hooks of an agent (PreToolUse, etc.) to call. It refuses a write to the `kanban/` directory of the main worktree before it happens. In a task process (`KANDER_EXECUTION_ID` is set) it also checks that the card's claim still belongs to that execution. A race still exists between the check and the external write, so it is only an auxiliary check. Agents publish card documents with `kander update` through the service ([Card transactions](card-transactions.md)); a hook pass must not be treated as an atomic write guarantee.

## Commands

```sh
kander guard-write <path>
```

- Exit code `0`: pass. Standard output is empty; with `--json`, it is one object with `path` (absolute) and `allowed` (true).
- Exit code `1`: reject, or the check could not run. The reason is on stderr; with `--json`, it is the error object.
- Exit code `2`: usage error.

Decision rules, in order; the first row that applies decides:

| Situation | Result |
| --- | --- |
| An argument error | Exit 2, `usage` |
| The checkout is not bound to a service project | Exit 1, `not_configured` |
| The service session cannot be opened (the service is unreachable, or it refuses the project registration) | Exit 1, `unreachable` or the service code |
| The target, made absolute against the current directory, is the main worktree's `kanban/` or below it | Reject, exit 1: "Publish task documents with kander update through the service." This also applies to an execution that holds its claim |
| `KANDER_EXECUTION_ID` is set, and the local credentials of this host cannot be read | Exit 1 |
| `KANDER_EXECUTION_ID` names a task credential that is not lost, and the card's claim still stands and names its generation, execution, and client | Pass |
| `KANDER_EXECUTION_ID` names a task credential, but the credential is lost, or the card's claim no longer stands or names another generation, execution, or client | Reject, exit 1, `lease_invalid` (a failed card read reports its own code) |
| `KANDER_EXECUTION_ID` is unset, or names no task credential (chat, issue takeover, and orchestrator sessions) | Pass |

A task credential is one in the client directory of this host with that execution ID, no resource kind, and the project, server URL, and client ID of the current session.

The guard locates no board: it never reads `KANBAN_DIR`, a state directory, a card, or a legacy `<task-id>.md` file. The `kanban/` it refuses is the one in the main worktree of the repository of the current directory (the first entry of `git worktree list`), or the one in the current directory when that is not in a Git repository. A `kanban/` in a task worktree or in another repository is not refused.

The guard only prevents accidental writes by same-user Agents; it is not a security boundary against malicious processes.

## Claude Code Integration

The repository provides the sample script [`scripts/guard-kanban-write.sh`](../scripts/guard-kanban-write.sh) (depends on `jq`; passes when `jq` is missing or parsing fails). Register the PreToolUse hook in the project's `.claude/settings.json`:

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Write|Edit",
        "hooks": [
          {"type": "command", "command": "sh scripts/guard-kanban-write.sh"}
        ]
      }
    ]
  }
}
```

The script reads the hook JSON from stdin and hands `tool_input.file_path` to `kander guard-write`; on rejection, it blocks the current tool call with exit code 2 and echoes the reason back to the Agent.

The script turns every non-zero exit of `kander guard-write` into exit code 2. In an unbound checkout, or while the service is unreachable, it therefore blocks every `Write` and `Edit` call. Register the hook only in a checkout bound with `kander init`.

Write mechanisms in `Bash` such as redirection, heredocs, and `sed -i` cannot have their target paths reliably reconstructed from the tool arguments, so the hook does not cover them; Kander's internal writes also do not go through this hook. Concurrency and recovery guarantees are carried by the per-task-ID controlled write transactions.

## Codex Integration

Codex's PreToolUse hook (`.codex/hooks.json`) can use the same script; the recommended matcher covers `apply_patch|Edit|Write`. The field names of the incoming JSON depend on the Codex version in use; add the corresponding path-extraction logic to the script when necessary.

## Windows

The `kander guard-write` subcommand itself is available cross-platform. The sample hook script is POSIX shell; a native Windows environment needs to wrap the invocation itself according to the hook mechanism of the Agent in use.

# Kanban Write Guard (kander guard-write)

In v2 the board lives in the server's data directory, and a task document reaches it only through `kander update` sent to the service. A `kanban/` directory in a project checkout is at most a legacy v1 board, which is migration input only; a file written there changes nothing on the board.

`kander guard-write` is a check for the pre-write hooks of an agent (PreToolUse, etc.) to call. In a checkout bound to a service project it refuses a write to the `kanban/` directory of the main worktree before it happens. In a task process (`KANDER_EXECUTION_ID` is set and this host holds a task credential of that execution) it also confirms with the service that the card's claim still belongs to that execution. An unbound checkout and a process that is not a task process are decided from local facts only: the guard sends no request, starts no server or worker, and creates no file in the client directory, so the hook keeps working while the service is down for everything that has no claim to lose. A race still exists between the check and the external write, so it is only an auxiliary check. Agents publish card documents with `kander update` through the service ([Card transactions](card-transactions.md)); a hook pass must not be treated as an atomic write guarantee.

## Commands

```sh
kander guard-write <path>
```

- Exit code `0`: pass. Standard output is empty; with `--json`, it is one object with `path` (absolute) and `allowed` (true).
- Exit code `1`: reject, or the check could not run, including a task process whose claim cannot be confirmed because the service is unreachable. The reason and the next step are on stderr; with `--json`, it is the error object.
- Exit code `2`: usage error.

Decision rules, in order; the first row that applies decides. Every row before the last one uses local facts only and never contacts the service:

| Step | Situation | Result |
| --- | --- | --- |
| 1 | An argument error | Exit 2, `usage` |
| 2 | `KANDER_COORDINATOR_EXECUTION_ID` is non-empty (retired coordinator execution) | Reject, exit 1 with `board.groups_retired`, even in an unbound checkout or with unreadable configuration |
| 3 | The configuration cannot be read: a scope `config.json` or project overlay exists but is unreadable or invalid. A missing scope file is no error; the project overlay may still bind the checkout | Exit 1 |
| 4 | The checkout is not bound: the effective configuration has no `project.name` | Pass, for every path, the main worktree's `kanban/` included |
| 5 | The target, made absolute against the current directory, is the main worktree's `kanban/` or below it | Reject, exit 1: "Publish task documents with kander update through the service." This also applies to a task process whose claim stands |
| 6 | `KANDER_EXECUTION_ID` is unset or empty | Pass |
| 7 | The local data is read in this order: the client directory path cannot be determined (for example a relative `KANDER_CLIENT_HOME`): exit 1. The client directory does not exist: pass. Its `client-id` does not exist: pass. `client-id` is damaged: exit 1. A credential file cannot be read or is damaged: exit 1. No task credential matches (chat and issue sessions): pass | As listed; nothing is created |
| 8 | A matching task credential is marked lost on this host | Reject, exit 1, `lease_invalid`; the message names the first lost task, the execution, and the recorded reason, says that the execution lost the claim, and asks to stop writing and report to the user |
| 9 | Otherwise the guard opens a service session with the configuration of step 3 and confirms every matching task credential in task ID order; the first failure decides | The service is unreachable: reject, exit 1, `unreachable`, with a message that names the task and the service URL, says that the claim cannot be confirmed and that an execution that was taken over must not write, and gives the next step (`kander server status` for a local server, otherwise the service operator; retry once it is back, stop writing if the task was taken over). Another refusal of the service: exit 1 with its code. A card whose claim no longer stands or names another generation, execution, or client: exit 1, `lease_invalid`. Every claim still belongs to the execution: pass |

A task credential is a credential record in the client directory of this host with the execution ID of `KANDER_EXECUTION_ID`, no resource kind, the effective project ID (`project.id` when set in `.kander-config.json`, otherwise derived from `project.name`), the server URL of the configuration, and the client ID read from the client directory's `client-id`. A credential with a `.released` marker does not count. One execution may hold task credentials for several cards, because a task process that claims another card keeps its execution ID; each of them must pass, so the process may write in the worktree of any of them.

An unbound checkout does not protect the main worktree's `kanban/`: a project that is not bound may not use Kander at all, and a v1 board there is only input for `kander server import`.

Confirming the claims of a task process uses an ordinary service session with the command's budget of 2 minutes. A refused connection fails after about 1.4 seconds of client retries, but a service that drops packets may keep the guard waiting for up to about 2 minutes, which can exceed the timeout of an agent hook; what happens after a hook timeout depends on the agent.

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

The script turns every non-zero exit of `kander guard-write` into exit code 2. It does not block writes in an unbound checkout, and while the service is unreachable it does not block a process that is not a task process. It does block a task process while the service is unreachable, because the claim cannot be confirmed; the refusal names the reason and the next step.

Write mechanisms in `Bash` such as redirection, heredocs, and `sed -i` cannot have their target paths reliably reconstructed from the tool arguments, so the hook does not cover them; Kander's internal writes also do not go through this hook. Concurrency and recovery guarantees are carried by the per-task-ID controlled write transactions.

## Codex Integration

Codex's PreToolUse hook (`.codex/hooks.json`) can use the same script; the recommended matcher covers `apply_patch|Edit|Write`. The field names of the incoming JSON depend on the Codex version in use; add the corresponding path-extraction logic to the script when necessary.

## Windows

The `kander guard-write` subcommand itself is available cross-platform. The sample hook script is POSIX shell; a native Windows environment needs to wrap the invocation itself according to the hook mechanism of the Agent in use.

# Reviewer Isolation

Background for defining a custom reviewer or for judging how a reviewer is kept read-only. Running a review does not need this file.

- Built-in isolation arguments live on each agent's definition. A custom reviewer's read-only posture is the definition author's responsibility; Kander still validates the result and isolates review-private directories. Apart from CLI and isolation arguments, every rule here is identical for all reviewers.

| reviewer | argument | CLI | isolation |
| -------- | -------- | --- | --------- |
| Codex | `codex` | `codex` | from the embedded definition |
| Claude | `claude` | `claude` | from the embedded definition |
| Grok | `grok` | `grok` | from the embedded definition |
| Cursor | `cursor` | `cursor-agent` | from the embedded definition |
| Pi | `pi` | `pi` | from the embedded definition |
| Devin | `devin` | `devin` | from the embedded definition |
| OpenCode | `opencode` | `opencode` | from the embedded definition |
| Kimi | `kimi` | `kimi` | from the embedded definition |
| Droid | `droid` | `droid` | from the embedded definition |
| Antigravity CLI | `agy` | `agy` | from the embedded definition |
| custom | the agent name | `review.path` or `path` | author's responsibility |

- Codex runs a sandbox-enforced read-only shell inside the target worktree. Grok adds its shell tool to its read and search tools, auto-approves them, keeps its edit and write deny rules, and relies on the prompt and post-run verification. Claude runs with its full toolset minus `Edit` and `Write`. Pi uses its default tools and resource loading and relies on the prompt and post-run verification. Cursor approves tool calls without an interactive prompt and relies on the prompt and post-run verification. Devin auto-approves every tool under `--permission-mode dangerous` and has no enforced read-only sandbox, so read-only relies on the prompt and post-run verification. OpenCode runs under an `OPENCODE_PERMISSION` policy that denies every action except `bash`/`read`/`glob`/`grep`/`list`/`external_directory`, plus the prompt and post-run verification. Kimi runs under a `--agent-file` profile that allowlists `Read`/`Grep`/`Glob`/`Bash` and denies write, subagent, and interaction tools, plus the prompt and post-run verification. Droid runs `droid exec` at its default read-only autonomy, which ends the run on any write, plus the prompt and post-run verification. Antigravity CLI runs under a `--settings` policy that allows shell commands and denies writes, MCP, and network tools, plus the prompt and post-run verification; it can read the installed rules directory. Kander validates every reviewer's output and afterwards checks the Git-visible state of the target worktree, which does not detect writes outside it or to ignored paths inside it. Leftover processes and runtime cleanup failures reject the result. On POSIX, a leader that exits with 0 gets a short bounded recheck first. Kander records a member as exited when a completed observation confirms its exit.
- A UTF-8 bootstrap task file in the protected review runtime names a separate `review-contract.md`; the reviewer reads both completely and does not modify either file. The reviewer receives only a short instruction naming the bootstrap file (on stdin by default, or through `{instruction}` in argv when the definition says `review.stdin: none`). Isolation arguments come only from each reviewer's embedded definition; never replace or loosen them in an invocation to unify implementations or accommodate Windows.

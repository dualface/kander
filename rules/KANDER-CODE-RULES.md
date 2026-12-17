# Architecture and Code Quality Rules

## Architecture and Boundaries

- Preserve the existing architecture and module boundaries. Dependencies follow the direction the project declares, otherwise stay one-way; no circular or reverse references. When a boundary change is unavoidable, explain the impact first and let the user decide.
- Cross-module access goes only through public APIs, DTOs, or events; never touch another module's internal state or private storage.
- A shared abstraction needs at least two stable call sites. Never bypass layers for convenience, duplicate domain logic, or add global mutable state.
- Before changing a public interface, a cross-module data model, or the dependency graph, list the affected modules and the compatibility plan. Before deleting or merging a module, confirm callers are retired, the migration path, and the rollback risk.

## Code Quality

- Correctness, readability, and maintainability first. Performance work needs a measurement or other evidence of a bottleneck.
- Functions and types have a single responsibility. Names express intent; no vague abbreviations or generic names.
- Validate input at boundaries. Never swallow errors, degrade silently, or mask failures with default values.
- Resources, concurrency, and cancellation have explicit ownership and lifecycle; no leaks, races, or unbounded retries and queues.
- Logs and error messages never leak credentials, personal data, or internal sensitive information.
- Tests cover the directly affected behavior, failure paths, and regression points.
- Follow the project's formatting, lint, error-handling, and logging conventions; never disable checks or suppress warnings without an explanation.
- Comment the reason behind non-obvious decisions, not the code line by line. Remove temporary code in this task or isolate it explicitly.

## Delivery Self-Check

Before a card moves to `review/`, or a single card requests review, run this checklist and record each result under `IMPLEMENTATION` with the command and its output. When a review runs and the reviewer finds an item the author missed in these checks, record the self-check failure on the card. Apply the tier and disposition rules in `KANDER-REVIEW-RULES.md` to decide whether a fix or re-review is required. A non-blocking item may be deferred with its basis, including when it is the only finding left.

1. `git diff --check` is clean: no conflict markers, trailing whitespace, or EOF drift.
2. No non-generated code file added by this delivery exceeds 1000 physical lines, and no touched file that was at or under 1000 lines at the base exceeds 1000 lines now. A file already above 1000 lines at the base is not measured. Never trim or reformat lines unrelated to the task to satisfy this item; that widens the diff into files other cards touch.
3. Comments and documents that describe changed behavior are updated in the same diff.
4. No dead code: nothing unreachable, uncalled, or unreferenced was added or left behind.
5. No redundant tests: no duplicated coverage of one behavior, no assertion unrelated to the behavior under test.
6. The touched modules compile, and the targeted tests for the changed behavior ran at the final delivery commit; cite that commit next to the result. Evidence produced before the last code change is stale and must be rerun.
7. A claim of "all tests pass" names the command, the commit, and the count; without all three it is treated as not executed.

Items 1, 2 and 6 come from commands, not from reading. In the task worktree, with the local or `origin/` ref of the source branch:

```sh
kander check delivery --base "$(git merge-base <source-branch-ref> HEAD)" --json
```

Never pass the source branch itself: once it advances it is no ancestor of `HEAD`, and the command refuses the base.

Exit 0 means items 1 and 2 passed. Exit 1 with `status` `fail` means item 1 found whitespace or leftover conflict-marker diagnostics; fix them. Exit 1 with `status` `review-required` (or `fail` that also lists line-count candidates) means item 2 produced candidates: record every `added_over_limit` and `crossed_limit` entry with an explicit disposition (generated file, acceptable exception, or must-split). Kander does not classify source versus generated files. Exit 2 or 3 means the check did not finish; never record PASS.

JSON is the machine-readable contract. Human output is a convenience. Never substitute a Bash or GNU pipeline (`comm`, `xargs`, `awk`, process substitution, `wc`) for this command.

For item 6, record the build and test commands with the commit they ran at.

## Verification Records

- Run the minimal verification that directly proves the change.
- When a test or the environment fails, record the actual command and error; never mark it as passed, even for a pre-existing environment failure.
- Replace sensitive values with `[REDACTED]`; keep the rest of the error text verbatim.

## Kander Servers and Workers in Verification

This section applies when a verification starts its own Kander server or worker, including one that a program embedding Kander runs, or runs `kander` commands against such a server. The client home is `KANDER_CLIENT_HOME`, by default `client/` in the share directory. The user's worker renews every claim in the user's client home, including a claim on a server that no longer runs.

- Never stop, restart, install, update, or uninstall the user's Kander server or worker, whether through `kander`, the service manager, or a signal. When a verification needs one of these operations, stop and ask the user.
- Never run these commands during a verification: `kander install`, `kander doctor` with or without `--json`, bare `kander` (it can enter the install flow, and when no configuration file exists it runs the doctor at its first launch, even as a build at a path of its own), `kander uninstall`, `kander service install`, and `kander service uninstall`. Each user has one server and one worker service definition, whatever the client home, so the install, doctor, and service commands act on the user's services even under a separate client home. Never run `kander server stop` or `kander server restart` against the user's server. A verification may run status commands such as `kander service status`; they only read.
- Never replace or upgrade the global `kander` during a verification, for example by building or copying into its path or with `brew upgrade`, and never put a build under test into any directory on the user's `PATH`, for example with `go install`. The user's services run the global `kander` and other sessions run the first `kander` on `PATH`, so replacing, upgrading, or shadowing it changes the user's running environment. Run the build under test from a path of its own.
- Run the verification in a temporary Git repository made for it. Never run `kander init` for the verification's server in a checkout of the user or in one of its worktrees: it writes the binding and the project references into that checkout.
- Run every `kander` command of the verification, the server and the worker included, with `KANDER_CLIENT_HOME` set to a new empty directory given as an absolute path, `KANDER_CONFIG` set to a configuration file made for the verification (for example a copy of the user's configuration whose `server.url` names the verification's server), and `KANDER_EXECUTION_ID`, `KANDER_COORDINATOR_EXECUTION_ID`, and `KANDER_START_ORDER` unset; otherwise a claim of the verification binds to the agent's own execution. Set this environment only for these commands: the agent's own commands for its card keep the user's environment. Run them from inside the verification's temporary repository: the project overlay `.kander-config.json` of the checkout that holds the current directory takes precedence over `KANDER_CONFIG`, so in a checkout of the user `server.url` and `project.name` can name the user's server and project. With the global `kander`, the first command under a new client home runs the version refresh: it repairs the rules root `~/.agents/kander` and backs up and replaces a locally modified rule file there. So run these commands with the build under test: a `kander` that is not the global entry skips the version refresh.
- Start the verification's server with its own `--data` directory and a `--listen` address that no other server uses. Pass that `--data` to every `kander server` command of the verification that takes it (`import`, `maintain`, `projects`, `gc`): without it they use the default server data directory, the user's, whatever the client home and the configuration.
- Give the verification's project a name that no other Kander server of the host has: when a loopback server does not answer, a client command can start a server on the default data directory for a project that has a board there (`snippets/commands/init.md` "Binding fields"). When the project has no board there and the command runs in a terminal, it asks `[Y/n]`, with yes as the default, whether to start that server. When a verification drives `kander` through a terminal, never confirm it.
- Before the verification ends, end every claim it made while its server still runs, so that its worker exits by itself: move each card it claimed into `trash/` with `kander move <task-id> trash --result trashed --reason <reason> --decision <reference>`, and release each task group it coordinates with `kander coordinator release --end-execution`. A card or task group that the verification created on its own server needs no user decision for this: cite this section, `KANDER-CODE-RULES.md` "Kander Servers and Workers in Verification", as the decision reference. Wait until that worker has exited, at most a few minutes; the `worker.json` in the verification's client home names its process ID. Then run `kander server stop` from the temporary repository in the environment of the verification. Make sure that no server or worker started for the verification still runs, and end the ones that do; never end any other process. Then delete the directories the verification made.
- When a command of the verification ran with the user's client home or configuration against a server the verification started, report it to the user with the address of that server. Never clean up the user's client home yourself.

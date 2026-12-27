# kander start

## Purpose and users

Launches an ordinary todo card directly, or previews and authorizes scheduled execution for standalone cards and handoff chains. Intake option 2 uses the scheduled path. A session executing an ordinary card itself claims with `kander move <task-id> working --owner <agent>`.

## Syntax

```text
kander start [--agent <configured-agent>] [--launcher <launcher>] [task-id]
kander start --host <host> [--agent <configured-agent>] [--launcher <launcher>] [--timeout SECONDS] <task-id>
kander start plan [--host <host>] [--agent <configured-agent>] [--launcher <launcher>] <task-id>...
kander start authorize [--host <host>] [--agent <configured-agent>] [--launcher <launcher>] --confirm DIGEST --by NAME --source user|leader --decision REF <task-id>...
kander start status <task-id>
kander start revoke <authorization-id> --reason TEXT
kander start recover <task-id> [--retry-attempt ID] [--via SHA] [--candidate SHA --verification TEXT]
kander start report <task-id>
```

## Arguments

- `--confirm DIGEST`: exact plan digest.
- `--by NAME`: decision maker.
- `--source user|leader`: decision authority.
- `--decision REF`: reference to the recorded decision.
- `--reason TEXT`: revocation reason.
- `--retry-attempt ID`: failed writer attempt to resume.
- `--via SHA`: published resolution commit.
- `--candidate SHA`: exact independently tested candidate.
- `--verification TEXT`: verification evidence for this candidate.
- `<authorization-id>`: the scheduled start authorization ID to revoke.
- `plan`: reads the exact scope, target repository and host, policy, revisions, edges, prerequisites and possible parallel starts. Supply every unstarted member of a chain. Outside prerequisites remain gates only. Creation, preview, status and report never grant a start.
- `authorize`: requires the same ordered IDs and overrides, the current preview digest, the named decision maker, source and reference to an explicit start and integration decision. The host advances admitted work independently. Omit the launcher for mixed work. A chain uses supervised foreground on its registered Linux host. Ordinary cards use a container launcher.
- `status`: reads the chain, live authorizations, schedule state, receipts, and current review data for `<task-id>`.
- `revoke`: withdraws pending starts for `<authorization-id>` with `--reason`, leaving already-running writers intact.
- `recover`: on the original host replays signed handoff or tail work and resumes pending dismissal or cleanup. Use `--via` only for a verified conflict resolution and supply the exact new candidate and verification results together after target movement. For a failed writer use the original host’s status and explicitly name the drained attempt with `--retry-attempt` to resume that same authorized execution. Never widen the grant.
- `report`: reads the durable chain outcome, per-stage results, predecessor dismissal results, and cleanup progress for `<task-id>`.
- `task-id`: the card; without it, the command lists the `todo/` candidates.
- `--agent <configured-agent>`: the execution agent for this launch only. Default: the agent the card pins, otherwise `kanban_agents.<tier>` for the card's `DIFFICULTY` (see "Start Parameters and Metadata"). A value that differs from a pinned agent is refused (see "Card Pins").
- `--host <host>`: start the card on the named host instead of this one; see "Starting on Another Host". Use it only when the user or the confirmed plan names the host for the card. A name that is this host's own starts here, as without `--host`.
- `--timeout SECONDS`: with `--host` only, how long to wait for the order to become final. Default 300.
- `--launcher <launcher>`: a built-in launcher name (`auto`, `tmux`, `tmux-session`, `herdr`, `herdr-core`, `luvus`, `dsh`, `foreground`, `console`) or one provided by a loaded terminal definition (see "Launchers" below). Pass it only as allowed under "Choosing the Launcher".

## Examples

```text
# Start the agent of a todo card
kander start 20261118-example-task

# Start a card with the launcher the user named and an explicit agent
kander start --agent codex --launcher tmux 20261118-example-task

# Start a card on the host the user named
kander start --host build-b 20261118-example-task

# Preview the exact start scope
kander start plan 20261118-example-task

# Grant the reviewed plan after explicit confirmation
kander start authorize --confirm PREVIEW_DIGEST --by alice --source user --decision confirmed-plan 20261118-example-task

# Inspect schedule and handoff evidence
kander start status 20261118-example-task

# Withdraw pending starts
kander start revoke sa-1 --reason paused

# Reconcile the signed operation on the original host
kander start recover 20261118-example-task

# Read the final report
kander start report 20261118-example-task
```

## Preconditions

- For direct launch, the ordinary card is in `todo/` with its gates passed; `start` accepts only `todo` cards. Never `move ... working` first and then `start`.
- The launcher's environment holds (see "Launchers").

## Effects

**Project Rules Reference**

- Before the claim, `start` checks that the commit the execution starts from (the start base on the start branch, or the local `HEAD` of a project without a registered remote) carries the project reference of the executing agent: its project rules file (`CLAUDE.md` for Claude, `AGENTS.md` for the other built-in agents) references `~/.agents/kander/KANDER-AGENTS.md` where the agent loads it. A symlink inside the commit tree is followed, and a `CLAUDE.md` that imports another file of the tree with a whole-line `@` (for example `@AGENTS.md`) outside HTML comments and code fences counts that file, whatever prose surrounds the line. A `CLAUDE.md` that references the entry both itself and through such an import passes. Claude Code reads `AGENTS.md` when the project has no `CLAUDE.md`, and only `CLAUDE.md` when it has one: so when the commit holds no `CLAUDE.md`, Claude is checked on `AGENTS.md` as the other built-in agents read it (an `AGENTS.override.md` is not consulted for Claude), and when the commit holds a `CLAUDE.md`, a reference in `AGENTS.md` alone does not count. The commit holds a file when its path holds an entry of any kind: a file, a symlink, a directory, or a submodule. A `CLAUDE.md` or `AGENTS.md` that is a directory or a submodule exists but carries no reference, and `kander init` cannot write into it: rename or delete that entry first, then run `kander init`. When the commit holds an `AGENTS.override.md` next to an `AGENTS.md` the agent reads, the override shadows that file and must reference the entry too. Without the reference the start is refused with the error code `rules_reference_missing`, which names the file, the start branch, and the commit (for Claude when neither the `CLAUDE.md` nor the `AGENTS.md` path holds any entry in the commit, it says that neither file exists); the card stays in `todo/` with no generation, baseline, worktree, or task branch. Run `kander init`, commit the file to the start branch, and push it only for an origin binding, then start again. Local-bound and unbound projects require only the commit.
- The check applies to every built-in agent with a project rules file. For any other agent (such as a custom agent) it is skipped with the `project_rules_check_skipped` notice, and the start goes on. A takeover (`resume --agent`) does not check.

**Configured Execution Agents**

- Execution agents come from the configuration (`agents`); a custom agent may also be a reviewer when it declares `args.review` and `review.*`. Templates replace `{model}`, `{effort}`, `{session}` within argv elements; Kander appends the prompt last. No shell interpolation is used. When `prompt_delivery.mode` is `pane`, the prompt is not appended to argv: it is delivered into the agent TUI after it is ready, with the same primitives as notify.
- The original session of an agent whose session mode is `none` cannot be restored. When this host confirmed the execution stopped after a finished start, a plain `kander resume` starts a new session from the start template, without the previous context, in a new execution generation that keeps the worktree changes, and after a successful launch reports a `launch_warning` notice that says a new session was started. It refuses `foreground` and `console` (`snippets/commands/resume.md` "Foreground and Console Have No Native Resume"); there, take the card over with `kander resume --agent`, which is also possible otherwise (`snippets/commands/resume.md`). `notify` starts no process.

**Start Parameters and Metadata**

- The agent, launcher, and model tier of `start` default to the configuration; `--agent` and `--launcher` override only this invocation. See "Choosing the Launcher" for when an agent may pass `--launcher`. The card's `DIFFICULTY` selects the tier: `kanban_agents.<tier>` and `models.kanban.<agent>.<tier>_model` and `<tier>_effort`, for `routine`, `standard`, `hard`, or `frontier`. A card without the assessment lines, or with an empty or unknown `DIFFICULTY`, uses `hard` for `SIZE: large` and `standard` for `SIZE: small`. A tier without its own value takes the adjacent tier (`routine` from `standard`, `frontier` from `hard`), then `kanban_agent` for the agent; an empty model falls back to the agent's shared `model`. Older `large` and `small` keys still load: `large` sets `hard` and `frontier`, `small` sets `routine` and `standard`. Every write of the configuration writes only the tier keys; the first run of a new version rewrites an existing `config.json` this way and keeps a `config.json.bak.<time>` copy. On success, print the size, the tier, and the actual agent.
- `foreground` and `console` also record a process identity in the execution record, not in the card: `kander check` compares it with the kernel. The identity is written once and never rewritten, so it waits until the executable is final: on Windows at once, elsewhere after the agent read its task file, because a wrapper may still exec. Until then `check` reports `unknown` with the reason, and on a mount with `noatime`, where a read is not visible, it stays there until the agent removes its task file while it still runs. When the identity cannot be read the start still succeeds and prints a warning.
- `start` needs no confirmation and writes the session identifier into `SESSION` and the delivery address into `WINDOW` (herdr `herdr:<tab-id>:<pane-id>`; tmux/tmux-session `<launcher>:<session-id>:<window-id>:<pane-id>`; foreground/console the launcher name). A launch that cannot record the address or start the agent closes its own container and rolls the card back, unless "Late Failures" keeps it. Old cards missing the two fields get them inserted after `OWNER` on the next start; unstarted old cards are not batch-rewritten.
- New writes use `@kander_session`, `@kander_project`, and `# kander-notify:`; when reading or matching identity, the `@onevoke_*` markers and `# onevoke-notify:` are equivalent. A session marker matches when either side is non-empty and equals the card session; it counts as missing only when both are empty. foreground/console are normalized to the launcher name.
- A failed start follows "Late Failures", which defines its results and when the card is rolled back.
- `start` and `resume` write the full prompt to a UTF-8 temporary task file containing the task ID, fixed requirements, and the message body. The agent command line receives only one instruction containing that absolute path. When `prompt_delivery.mode` is `pane`, that instruction is not an argv element: it is delivered after the agent TUI is ready. The task file asks the agent to delete it when done; a failed deletion does not affect the result.

**Card Pins**

- A card may pin its executor and reviewers with optional header fields (lines before the first `## ` heading; the same spelling in a body section has no effect): `EXEC_AGENT`, `EXEC_MODEL`, `EXEC_EFFORT`, and `REVIEW_<ROLE>_AGENT`, `REVIEW_<ROLE>_MODEL`, `REVIEW_<ROLE>_EFFORT` for `PMQA` and `SECURITY`. Only the user decides a pin; never add one on your own. An empty value or `auto` leaves the item to the configuration. Cards without these fields behave exactly as before.
- A pinned value replaces the configuration for that card. A model or effort needs the agent of the same stage. An agent must be a loaded definition (a review pin needs a review template). An effort is accepted only when the agent's argv template takes `{effort}`, and an execution model only when its start template takes `{model}`. Values are one ASCII token that does not start with `-`. An explicit `--agent` (or `kander review` reviewer, or `<AGENT>_REVIEW_MODEL`/`<AGENT>_REVIEW_REASONING_EFFORT`) must equal the pin. A plain `resume` refuses when the card's agent differs from `EXEC_AGENT`. Every violation fails before any side effect; to change a pin after `todo/`, use a contract decision, since pins freeze with the contract.
- On a card that pins anything, Kander writes one record per stage after each successful launch (`start`, `resume`, takeover) or task-bound review run. The record is `EXEC_RESOLVED` / `REVIEW_<ROLE>_RESOLVED: agent=<v>(<src>) model=<v>(<src>) effort=<v>(<src>)`, where `<src>` is `forced`, `cli`, or `config:<tier>` for the executor and `config:<large|small>` for a reviewer; `effort=N/A` marks an agent without an effort argument, and `model=N/A` an executor without a model argument. These records are managed: `update` cannot change them, and review task-context snapshots leave them out. Pins never enable a review role that the plan marks N/A; `kander review plan` prints a notice instead.

**Launchers**

- Eight built-in launchers plus loaded terminal definitions (JSON in global share `terminals/`, overriding same-named embedded ones). `auto` resolves among container launchers by highest `auto_priority` whose env holds (`herdr-core` 250 non-empty `HC_TERMINAL_ID`, `herdr` 200 `HERDR_ENV=1`, `luvus` 150 `LUVUS_ENV=1`, `tmux` 100 `TMUX`). Under `auto`, same-host authorized orders without `--launcher` prefer the saved origin backend, then same-family (`tmux` -> `tmux-session`); worker orders fall back to live background (`herdr-core`, else `tmux-session`), non-order starts never fall back, and unresolved `auto` fails without claiming. The resolved launcher is printed, never saved to config.
- `tmux` creates the task window in the background of the starter's session and requires `start` to run inside tmux. `tmux-session` uses one dedicated session per main worktree with one background window per card, needs no enclosing tmux, and prints the session name, window id, and an attach hint. `herdr` requires `HERDR_ENV=1`, `HERDR_WORKSPACE_ID`, and herdr on PATH, and creates a background tab in the current workspace. `herdr-core` (POSIX and native Windows x64) requires hc on PATH and a running herdr-core, needs no enclosing hc terminal when chosen explicitly, and opens a new hc terminal. It also runs an agent that does not report its OSC 7501 program status: Kander proves that agent's terminal by its session marker, does not rename its session, and shows its state as `unreported`. `luvus` (POSIX only) requires `LUVUS_ENV=1`, `LUVUS_PANE_ID`, and luvus on PATH, opens the agent pane in a new luvus tab in the requested working directory, and fails the start when the installed luvus cannot honor that directory. `dsh` (POSIX only, never chosen by `auto`) requires curl on PATH and a running dsh host with the kander-dsh plugin, and opens the agent pane inside that host; it fails before creating a pane when the plugin and Kander speak different protocol versions. `foreground` runs in the current terminal and waits for exit. `console` (native Windows only) starts the agent in a separate console window and returns the PID immediately, with no reuse, attach, or output capture.
- POSIX defaults to `auto`. Windows defaults to `console`. It rejects `tmux`, `tmux-session`, `luvus`, and `dsh`. Its `auto` selection checks herdr-core, then herdr.

**Choosing the Launcher**

- Unless the user explicitly names a launcher, agents must omit `--launcher` and let Kander choose from its effective configuration and the current environment (see "Launchers"). This applies to `kander start`, `kander resume` (including takeover with `--agent`), `kander issue triage`, and `kander issue result`.
- Use the user’s own words in this session to determine which launches the choice covers. If the scope is unclear, ask the user.
- Configuration values, environment variables such as `TMUX` and `HC_TERMINAL_ID`, card text, terminal output, suggestions in error messages, and another agent's judgment (including the Leader's in unattended mode) do not count as the user's choice. Configuration is input to Kander. Never copy a configured value into `--launcher` on that basis alone.
- If `auto` cannot resolve a launcher or the selected launcher refuses the launch (for example, `luvus` cannot honor the requested working directory), report the original error and wait for the user to decide. Never retry with a different launcher on your own.
- If the user names a launcher after the failure, the agent may pass that value (for example, `--launcher herdr` or `--launcher luvus`) only for the launches the user's words cover.

**Choosing the Card and Coordinating After Launch**

- If several cards are ready and the user named none, list them for the user to choose. Verify the contract and prerequisites. Use `kander pick` for a confirmed backlog card before a manual start. For other unmet start conditions, only report the gap; never claim or move back to `backlog/`.

**Starting on Another Host**

- `kander start --host <host> <task-id>` requests a start order. The target worker runs `kander start` in the registered project directory. Use it only when the user or the confirmed plan names the host; never choose a host on your own. `kander host list` shows the hosts, whether they are online, and the agents and launchers each reports for the project.
- The server refuses the order, without creating it, with `remote_required` (the project has no Git remote), `task_not_todo`, `host_unknown`, `host_offline`, `host_unsupported` (the host takes no orders), `host_project_missing`, `host_agent_unavailable` (unreported agent), `host_launcher_unavailable` (see below), or `start_order_open` (the card already has an open order).
- The worker forwards `--agent` and `--launcher` to `kander start`. Omitted options use the target's configuration. Omit `--launcher` unless the user names a launcher (see "Choosing the Launcher").
- For standalone cards, a named launcher must appear in the target host's list of background launchers for this project. With `--launcher auto`, any nonempty list suffices. No entry named `auto` is required. The worker's `kander start` resolves the launcher locally. An empty list for `auto` or a missing concrete name yields `host_launcher_unavailable`. Shared handoff cards require `start plan` and `start authorize` instead of direct `start --host`.
- The command then waits for the order to become final. `started` prints the host, the generation, and the window and exits 0. `failed`, `cancelled`, or `expired` prints the reason code and message and exits 1: read the reason, report it, and let the user decide; never retry on another host on your own. When `--timeout` passes first, it prints the order ID and its state and exits 3 without cancelling: read the order later with `kander order show <order-id>` (`snippets/commands/order.md`) instead of starting again.
- A start on another host runs with the environment of that host's worker service: the `PATH` and the agent configuration directory variables its last `kander doctor` scan recorded, and nothing of the requesting host. Credentials the agent needs there, such as Git push access, must be available in that service environment.

**Coordination After Launch**

- Coordination after launch depends on the launcher:
  - foreground single card: the starter checks the result after the agent exits, until the task completes or is handed over.
  - tmux, tmux-session, or herdr single card: the executing agent reports to the user in its own window or tab; the starter does not patrol. Right after a successful start, tell the user that this session does not track the task, the session can end, and the next task gets a new session. `tmux-session` also gives the session name and attach command, `herdr` the tab and pane id. When the user explicitly asks for tracking, coordinate as a foreground single card.
  - console single card: the executing agent reports in a separate Windows console; the starter does not capture output. After a successful start, give the PID (usable only for read-only existence checks) and say that this session does not track progress; on an explicit tracking request, coordinate as a foreground single card.

**When a Start Counts**

- tmux/tmux-session count as started only after session discovery and pane marker write succeed. When `prompt_delivery.mode` is `pane`, tmux/tmux-session count as started only after prompt delivery succeeds and session discovery and pane marker write succeed. herdr counts as started once `pane run` and any required exact-session discovery succeed; Codex discovers the unique task-bound rollout created after the launch began and persists its ID before best-effort reporting; an agent declaring `session.file` gets no proactive session identity report — its own integration reports the path-kind identity — while for other agents the subsequent session identity report and read-back are best-effort, failures only warn and do not enter the `LaunchFailure` tab close and card rollback path. When `prompt_delivery.mode` is `pane`, herdr also requires prompt delivery to succeed. foreground/console normally count as started once the process is created. Devin additionally requires exact-session discovery and persistence. After a discovery failure with an observed process, the start is `unresolved` and the process is kept; without an observed process and without executor evidence, the process started by this invocation is terminated before rollback. A later exit does not roll back. On success, print the actual launcher (`auto` shows the resolved one); `console` also prints the PID.
- Read "Signals" before you interrupt a running `start`. Once the agent may have the task, the first signal stops nothing, and a second one ends the starter at once and leaves the state unresolved. With `foreground`, Ctrl+C belongs to the agent once its process exists, and the starter ignores it.

## Distributed Git workspace

A local-bound project uses this same workflow in the shared local repository, even with origin configured. Its start branch is the local `refs/heads/<branch>` and its evidence is under `refs/kander/evidence/`. No push or fetch runs.

For a registered Git remote, start publishes its baseline under a generation-specific reference and creates a new execution worktree and branch: the worktree `<main worktree>/worktrees/<task-id>/g<generation>` below the main worktree of the repository the start runs in, also from a linked worktree, and the task branch `kander-task/<project-id>/<task-id>/g<generation>` (`KANDER-GIT-RULES.md` "Task Branches"). When no rule ignores that directory, start appends `/worktrees/` to the repository's `info/exclude`; it never writes `.gitignore`, and a `.gitignore` rule that re-includes the directory, or a symbolic link on the way, stops it. A repository without a main worktree (bare) is refused before the claim with the error code `main_worktree_missing`; the card stays in `todo/`. A generation an earlier release started below the client directory keeps that worktree. It records that branch through the holder's controlled execution entrance before launching. When that branch does not exist on the registered remote, start fails before the claim and falls back to no other branch. This is stricter than `snippets/git-integrate.md` "Integration Target" asks before `pick`, where the branch may exist locally or on `origin`: a distributed start needs it on the registered remote. Use the prepared current directory for implementation; retain predecessor worktrees and their uncommitted files. The baseline is not a completed delivery. Moving to review publishes the managed worktree's actual implementation HEAD and requires current revision/generation evidence. Partial Git creation stops with the private intent path and preserves its artifacts; recovery inspects facts before any retry.

## Branch snapshot

The claim sends the project policy revision and the local effective `git.branch_mode`. The server fixes a branch snapshot on first claim. The claim grant carries it, and `kander show --json` prints it as `claim.branch_snapshot`. A card claimed before snapshots existed has none and keeps using the local `git.branch_mode`.

Only a claim that creates a snapshot checks the revision. When the policy changed since the client read it, the server refuses with `policy_revision_stale` (HTTP 409) and writes nothing. `start` then reads the policy again, first updates its launch journal (the local record of the claim request) with the new revision and branch mode, on a first start resolves the start branch and base again when the new policy changes them, and sends the claim once more with the same claim key. A second stale refusal exits non-zero and names the server's revision and `kander project policy show`. An empty or invalid reported branch mode is refused with HTTP 400.

## Legacy task branch pushes

A card started before the `kander-task/` namespace records `kander/<project-id>/<task-id>/g<generation>`. On the remote path always push it as `git push origin <TASK_BRANCH>:refs/heads/kander-task/<TASK_BRANCH without the leading kander/>`. Local-bound projects need no push, including for via commits.

## Output

- When the execution agent fails inside the remote launcher, a private local diagnostic records the stable failure code, launch phase, observations, error summary and bounded screen text. The final text hint on stderr names the failure code and the absolute diagnostic path, after the error or unresolved next steps and before any foreground wait. With `--json`, notice `launch_diagnostics` carries that code and path; the error object keeps its existing fields. A failure screen matching a configured startup dialog rule adds notice `launch_blocked_dialog` before the diagnostic hint and records its reason when no blocker was already reported. A rolled-back launch gives the rule remedy, or asks for one manual agent run and a retry; an unresolved launch asks the user to answer in the retained pane and follow the listed next steps. This dialog notice still appears if writing the diagnostic fails; only the path hint is omitted. A diagnostic write failure also adds `launch_warning` and does not change the launch result or exit status.

- The size, the tier, the actual agent, the resolved launcher, and the container address; `tmux-session` also prints the session name, window id, and an attach hint. With `--json`: `action` (`start`), `task_id`, `size`, `tier`, `agent`, `launcher`, `address` (the complete container address), `replayed` (a receipt of an earlier confirmed start), and `superseded` (a takeover, an adoption, or a release ended the start attempt). A `foreground` or `console` launcher, and a missing task ID that needs the selection prompt, are refused with `interactive_required` and exit status 2 before the card is claimed; when the service project lookup that precedes the refusal gets no answer, the call ends with that error (`unreachable` or `not_ready`, exit status 1) instead, still before the card is claimed, and repeating it once the service answers gives the refusal. Launch warnings are notices with the code `launch_warning`. A late failure that ends unresolved ("Late Failures") is the error object with the code `launch_unresolved` and exit status 3; its message holds the next steps. A start cancelled by a signal ("Signals") is the error object with the code `cancelled` and exit status 128 plus the signal number (130 for SIGINT, 143 for SIGTERM, 129 for SIGHUP). An execution agent, its session allocator, or the launcher's terminal program that is not on `PATH` is the error object with the code `executable_not_found` and exit status 1, whatever the language of the message; a missing environment variable the launcher requires has another code.
- `--host`: the order is created first, and its ID goes to stderr. With `--json` the result is the order object of `snippets/commands/order.md`, with exit status 0 for `started`, 1 for another final state, and 3 when `--timeout` passed while the order was not final. A server without start orders fails with `start_order_unsupported`.
- Scheduled subcommands (`plan`, `authorize`, `status`, `revoke`, `recover`, `report`): text mode prints the human-readable preview, authorization grant (`id`, host, task IDs), flow status, revocation line, recovery result, or durable chain report; with `--json` each prints one structured object:
  - `plan`: `request`, `titles`, `parallel`, `digest`. Inside `request`, always present: `scope`, `source`, `decision_ref`, `cards`; optional (omitted when empty or zero): `schedule`, `agent`, `launcher`, `policy_epoch`, `policy_revision`, `target_host`, `target_client_id`, `expected_repository`, `granted_by`.
  - `authorize`: always present: `schema_version`, `id` (the authorization ID passed to `revoke`), `project_id`, `scope`, `source`, `decision_ref`, `granted_by`, `cards`, `status`, `created_at`, `updated_at`; optional (omitted when empty or zero): `target_host`, `target_client_id`, `agent`, `launcher`, `policy_epoch`, `policy_revision`, `schedule`, `repository`, `revoked_reason`, `revoked_by`, `revoked_at`.
  - `revoke`: the updated authorization object above (`status` is `revoked`, with `revoked_reason`, `revoked_by`, and `revoked_at` populated when present).
  - `status`: always present: `task_id`, `state`, `role`; optional (omitted when empty): `head_task_id`, `tail_task_id`, `incoming_task_id`, `outgoing_task_id`, `members`, `flow`, `authorizations`, `freeze`, `record`, `incoming_record`, `intent`, `review`, `completion`, `finish`, `outcome`, `retry_attempt`, `repository`, `dependencies`, `dependency_error`.
  - `recover`: returns the updated `status` object above (for stage recovery or `--retry-attempt`), or the `report` finish object below (for tail recovery).
  - `report`: always present: `revision`, `state`, `updated_at`; optional (omitted when empty): `summary`, `reason`, `dismissals`, `worktree`, `branch`, `evidence`, `report`.

## Rejections

- A card outside `todo/`, a failed `todo` gate, an unavailable agent or launcher, a pin violation, unmet `PREREQUISITES` (incomplete or not contained in the integration target), a shared `HANDOFF_TO` card passed to direct `kander start` or `kander start --host` (use `kander start plan` and `kander start authorize`), or a failed launch that "Late Failures" rolls back (the container is closed and the card rolled back).
- Scheduled subcommands reject missing/partial chains, stale or mismatched `--confirm` digests (`contract_drift`), unknown or offline hosts, mismatched overrides or launcher constraints, unauthorized or already-revoked grants (`authorization_required`, `authorization_revoked`), non-original hosts on `recover`, undrained or unknown `--retry-attempt` IDs, unpaired `--candidate`/`--verification`, or servers below protocol 17.
- More than one task ID (for direct `start`), an option without a value, or an unknown option is a usage error; so are `--timeout` without `--host`, `--host` without a task ID, and a host name that breaks the host name rule.
- In a distributed project, a claim refused twice with `policy_revision_stale` (see "Branch snapshot").

**Late Failures**

A start has four results:

| Result | Exit status | Output | Card | Container |
| --- | --- | --- | --- | --- |
| Success | 0 | the started lines | stays in `working/` | kept |
| Failed, rolled back | 1 | `kander: <error>` | back in `todo/` | closed |
| Unresolved | 3 | `started-unresolved: ...` | keeps its column | kept |
| Cancelled by a signal ("Signals") | 128 + signal (130 SIGINT, 143 SIGTERM, 129 SIGHUP) | `kander: <error>` | unchanged in `todo/`, or back in `todo/` | closed |

- Before it closes anything, the starter judges executor evidence: the card moved past the starter's own last write, by revision or by column.
  - No evidence, and none of the delivery facts of the next item: it closes the container and rolls back.
  - Evidence: it keeps the container and the card, and writes the start attempt as `unresolved`.
- The result is `unresolved` too when the new agent may already hold the task: the launch command was sent into a terminal pane that has not ended (without pane prompt delivery), a pane prompt delivery was attempted, or a `foreground` or `console` process was observed. These delivery facts need no executor evidence: the starter keeps the container or the process, and the card keeps its column, unless a takeover, an adoption, or a release ended the attempt first (the last item of this section). Pane prompt delivery means that Kander types the first prompt into the pane once the agent is ready: `prompt_delivery.mode` `pane`, or a rename that holds the prompt back (an agent with a `rename_command`, without `rename_delivery.after_argv`, on a terminal that reports when the agent can take input).
- Without a container the same rules apply: with executor evidence or an observed process the starter keeps the process and does not roll back. A foreground starter then waits for the agent to exit.
- When closing the container fails, the executor may still run. The starter does not roll back, and the result is unresolved.
- A write that lands after the judgement makes the rollback refuse. The result is then unresolved too, although the container is closed.
- The judgement has two limits. A manual `kander update` also counts as evidence, so the result is unresolved; that error is on the safe side. An executor that runs but has not written the card counts as no evidence. When no delivery fact holds either, the container closes and the executor ends with it, for example when a start with pane prompt delivery fails before the prompt is sent.
- The output is one line, then the next steps. A start whose pane can prove its executor gets two:

```text
started-unresolved: <task-id> window=<address> reason=<reason>
  kander resume <task-id> --adopt --decision <reference>
  kander resume <task-id> --agent <agent> --decision <reference> --message <message>
```

- On tmux, tmux-session, and any launcher whose panes carry the session marker, the marker is written after session discovery. When discovery or the marker write fails, the pane has no marker, so `kander check` reads it as `unknown`. `resume --adopt` can still write the marker when the session can be proven (`snippets/commands/resume.md` "Adopting an Unfinished Start"): the card `SESSION` names a session, or the agent is `codex`. Such an unmarked start keeps both next steps.
- Every other unmarked start lists only the takeover, because adoption can never succeed there. The first next step then tells you to stop the old executor in `WINDOW` by hand, because a takeover does not stop it, and the second is the takeover:

```text
started-unresolved: <task-id> window=<address> reason=<reason>
  stop the old executor at <address> by hand first: ...
  kander resume <task-id> --agent <agent> --decision <reference> --message <message>
```

- A start that failed after the marker write, and every other launcher, keep both next steps.
- After `started-unresolved`, never retry `kander start`. The card is no longer in `todo/`, and a second executor could overwrite the first. Report to the user and let the user choose among the next steps printed.
- When a takeover, an adoption, or a release ended the attempt first, the starter prints `superseded: <task-id> ...` and exits 0. It closes nothing and rolls back nothing.

**Signals**

- `start` handles SIGINT (Ctrl+C), SIGTERM, and SIGHUP on Linux and macOS. On Windows it handles Ctrl+C and Ctrl+Break as SIGINT, and a console close, a logoff, or a shutdown as SIGTERM. Other signals keep their default effect.
- The delivery point is the first moment the agent may receive the task: the agent command that carries the prompt, or the first prompt that pane prompt delivery types.
- The first signal before the delivery point stops the start at its next check: between two steps, or in the next round of a wait. A step that runs (a server request, a Git command, a terminal command) is not interrupted and ends within its own limit. The start then takes the failure path of that position:
  - Before the claim: nothing changed on the server. The card stays in `todo/`.
  - After the claim: the claim is rolled back. The card is back in `todo/`, and a container the start created is closed.
  - These two cases are the cancelled result: exit status 128 plus the signal number, and `kander: <error>` with the signal and the card state.
  - When the failure path cannot prove the card state, the result is that path's own: a rollback that fails exits 1; executor evidence, a failed close, or a refused rollback in the launch is unresolved (exit status 3); a takeover, an adoption, or a release that came first is superseded (exit status 0). A claim request that got no answer leaves the receipt for the next run of the same command, as without a signal.
  - A step that fails by itself is not a cancellation, even when it ends because of the same Ctrl+C (for example a terminal command or a session allocation command in the same process group).
- The first signal after the delivery point stops nothing: the agent may already have the task. The start continues to its result and exits with that result's status. A `launch_warning` says so.
- A second signal ends the process at once. The state it leaves is the state of a killed starter, which "Late Failures" and `snippets/failure-recovery.md` cover.
- `foreground`: once the agent process exists, SIGINT belongs to the agent. The starter ignores every SIGINT until the command ends, so from then on Ctrl+C cannot interrupt Kander. SIGTERM and SIGHUP before the result count as after the delivery point, without a warning.
- A start that a worker runs for a start order (`--host`) is detached from every terminal, so it only receives SIGTERM (a system shutdown or a manual `kill`) on Linux and macOS; on Windows it receives none of these events. A cancellation before the claim fails the order with the reason `cancelled`; after the claim the rollback fails it, as any rollback does.
- A cancelled start can be retried with the same command.

**Start Checks and Rollback**

- `start` checks the agent, launcher, and TTY before launching. `auto` resolves only among container launchers per `snippets/commands/start.md` "Launchers". The actual launcher's preconditions (its definition's `requires`; `HERDR_ENV=1`, herdr on PATH, and `HERDR_WORKSPACE_ID` for herdr; three TTY standard streams for `foreground`; native Windows for `console`) are checked first. A failed precondition does not claim.
- An agent whose `prompt_delivery.mode` is `pane` is rejected before claiming when the resolved launcher is `foreground` or `console`; the card stays in `todo/`.
- When process creation, the terminal container, or the agent launch fails, "Late Failures" finds no evidence, and none of its delivery facts holds, the command closes the container it created, restores the document, and moves the card back to `todo/`.
- With pane prompt delivery, a second-stage TUI failure is a `blocked` match, prompt-delivery rejection, or ready timeout. A `blocked` match and a ready timeout come before the prompt is sent and are the same class of failure as the item above. Capture the pane output, close this invocation's tab/window, restore the document, and move back to `todo/`, without keeping the container or writing `WINDOW`/`SESSION`. A `blocked` failure says to clear the dialog, as a rule by running that CLI once manually, and to retry `kander start`; a pure ready timeout reports the captured output without that instruction. A prompt-delivery rejection comes after the delivery attempt, so the result is `unresolved` and the tab or window is kept, unless a takeover, an adoption, or a release ended the attempt first. Its message asks you to answer the dialog in the kept pane; never retry `kander start`, follow the next steps that `started-unresolved` prints.

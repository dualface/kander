# Structured JSON output

Every command except the bare `kander`, `web`, and the internal `worker` accepts the global flag `--json`. It is declared once, on the root command, next to `--lang`; no command declares it again and no Syntax line of a contract lists it. The result of a command with `--json` is for an agent or a program to parse, never for a person to read. Non-exempt commands bind the configured language before startup notices and their command body. Argument errors occur before that binding and keep their existing flag/environment language; `version`, `help`, `install`, `uninstall`, `update` without a task ID, `worker`, `host forget`, `host retirement`, `server retirement`, internal `service run`, `guard-write`, and foreground server commands keep their existing language handling.

## Output convention

- **Success.** Standard output holds one JSON object and a newline: the result object of the command form. Standard error is empty. Field names are `snake_case`. There is no common wrapper, so the object is the object the contract `## Output` section of the command describes.
- **Failure.** Standard output is empty. Standard error holds one object and a newline: `{"error":{"code":"...","message":"..."}}`. The exit status is the same as without `--json`. `code` is a stable English value from the table below. `message` is the localized text of the failure and follows the interface language (`--lang`, then the valid initialized configuration's `language`, then the environment locale); the service text of a board rejection is the one exception, see "Code priority".
- **Notices.** A command that prints a remark on standard error without `--json` puts it in the result object as `notices`, an array of `{"code":"...","message":"..."}` (the field is left out when there is no remark). A failure that came with remarks carries them as `notices` beside `error`. `move` puts the completion report template in the field `completion_report` instead.
- **One shape.** The forms that always print JSON (`notify`, `request show`, `subscribe`, `issue result`) print the same object with and without `--json`; only the place of the notices differs.
- **A finished analysis is a result.** A command whose contract ties an exit status to a completed analysis writes the result object to standard output and exits with that status. Standard error stays empty. These are `check` (exit 1 for findings), `check delivery` and `check overlap` (exit 1), `doctor` (exit 1 for an unhealthy installation), `terminal list` and `terminal test` (exit 1), `agent list` and `agent check` (exit 1), `hook check`, `hook test --fire`, and `hook reload` (exit 1), `server gc` (exit 1 when a candidate was kept or a category failed), `gc` (exit 1 when a candidate was kept, a client project directory was unverified, the server part was refused or failed, or a category failed), `host forget` (exit 1 when any item was kept or a deletion failed), `start --host` (the start order object: exit 1 for a final state other than `started`, exit 3 when `--timeout` passed while the order was open), `update` without a task ID (exit 1 when `rules.status` is `failed`), and a `review` run whose evidence reached every card (the exit status of the run). A check that could not finish is a failure.
- **Not in scope.** The bare `kander` (the board), `web`, and `worker` reject `--json` as an argument error. Help is out of scope here: `--help` and `kander help` are described in [Command help](command-help.md).

## Launch diagnostics notices

A failed remote `start` or takeover `resume` adds notice `launch_diagnostics` with the stable launch failure code and the absolute path of the host-private diagnostic. Error fields and exit statuses are unchanged. A failure screen matching a configured startup dialog rule adds `launch_blocked_dialog` before `launch_diagnostics`, unless readiness already recorded a blocker. The reason and remedy come from the agent definition. Rolled-back launches use the remedy or ask for a manual run and retry; unresolved launches ask the user to answer in the retained pane and follow the listed next steps. A failed diagnostic write still emits this dialog notice and adds `launch_warning`; only the diagnostic path hint is omitted. See [Launch failure diagnostics](launch-and-delivery.md#launch-failure-diagnostics).

`gc` counts eligible diagnostics in the existing `journal` category and identifies retained records in `journal.kept`. Notice `gc_journal` names each removed or dry-run candidate as `launch-failures/<task-id>/<execution-id>.json`, without adding a category field.

## Error codes

| `code` | Exit | Meaning |
| --- | --- | --- |
| `usage` | 2 | An argument error: an unknown option, an option without a value, a wrong number or value of arguments, passing `-` to more than one input flag, a combination the contract refuses. It also reports an argument error found by a command after parsing, and `--json` given to `kander`, `web`, or `worker` |
| `interactive_required` | 2 | The form needs a terminal; see "Interactive forms" |
| `not_configured` | 1 | The checkout is not bound to a service project (`kander init`) |
| `unreachable` | 1 | The service did not answer |
| the service code | 1 (or 2 for `review` evidence subcommands) | A service rejection: `invalid_request`, `route_not_found`, `method_not_allowed`, `not_found`, `revision_conflict`, `policy_revision_conflict`, `policy_revision_stale` (after the one automatic retry), `policy_requirement_unmet`, `held_by_other`, `lease_invalid`, `lease_active`, `taken_over`, `claim_required`, `evidence_incomplete`, `protocol_incompatible`, `idempotency_mismatch`, `project_mismatch`, `project_exists`, `binding_busy`, `project_not_empty`, `board_rejected`, `not_ready`, `index_rebuilding`, `decision_reserved`, `confirmation_required`, `roster_observation_expired`, `roster_incomplete`, `quota_exceeded`, `review_compacted`, `event_hop_limit`, `host_name_conflict`, `gc_running`, `import_canceled`, the handoff and authorization codes `handoff_invalid`, `handoff_conflict`, `stop_write_required`, `stop_write_expired`, `authorization_required`, `authorization_revoked`, `contract_drift`, the start order codes `remote_required`, `task_not_todo`, `host_unknown`, `host_offline`, `host_unsupported`, `host_project_missing`, `host_agent_unavailable`, `host_launcher_unavailable`, `start_order_open`, `start_order_refused`, `internal`, or the embedding codes `forbidden` and `attribution_required` |
| the board code | 1 (or 2 for `review` evidence subcommands) | A board rejection, for example `board.document_not_found` or `board.transaction_conflict`; the message keys of `internal/i18n` are the values |
| `issue_<kind>` | 1 | A failure of the GitHub provider: `issue_invalid_query`, `issue_not_repository`, `issue_no_remote`, `issue_ambiguous_remotes`, `issue_cli_unavailable`, `issue_unauthenticated`, `issue_not_found`, `issue_rate_limited`, `issue_timeout`, and the other kinds of `internal/issue` with `-` written as `_` |
| `check_<kind>` | 2 or 3 (1 for `deliver`) | An analysis of `check delivery`, `check overlap`, or `deliver` that could not finish: `check_invalid_ref`, `check_not_ancestor`, `check_not_repository`, `check_git_unavailable`, `check_no_merge_base`, `check_output_limit`, `check_parse`, `check_internal` |
| `review_failed` | 1, 2 | A review that failed before it published evidence; the message holds the messages of the run |
| `launch_unresolved` | 3 | A start or a takeover that failed late with executor evidence; the message holds the next steps |
| `rules_reference_missing` | 1 | `start`: the start base does not reference the Kander rules in the executing agent's project rules file, or in an `AGENTS.override.md` that shadows it; the message names the file, the start branch, and the commit. Run `kander init`, then commit to the start branch and push only for an origin binding |
| `main_worktree_missing` | 1 | `start`: the repository the start runs in has no main worktree (a bare repository), so the task worktree has no `<main worktree>/worktrees/` to live in; the message names the repository. Start from a checkout of a repository with a main worktree |
| `executable_not_found` | 1 | `start` and the other launch forms: the execution agent, its session allocator, or the launcher's terminal program is not on `PATH`; the message names the program. Any error that wraps `process.ErrExecutableNotFound` has this code. A missing environment variable that a terminal definition requires is not this code |
| `server_reachable` | 1 | `host forget`: the target answered, a connection was established, a proxy is configured, or connectivity could not be safely classified |
| `server_configured` | 1 | `host forget`: the target is the current directory's effective configured server |
| `start_order_unsupported` | 1 | `start --host`, `host list`, `order show`, `order cancel`: the server has no host and start order routes; upgrade the server |
| `server_not_running` | 1 | `server status` found no server |
| `server_in_use` | 1 | Offline `hook replay --scope server` or `server` maintenance while `kander server` holds `server.lock` |
| `update_failed` | 1 | `update` without a task ID could not upgrade the installation or open the Store |
| `service_foreign_definition` | 1 | `service install` or `service uninstall`: an existing service unit is managed outside Kander |
| `service_startup_disabled_by_user` | 1 | MSIX `service install`: Windows `StartupTask` is disabled by the user in Windows Settings or Task Manager |
| `service_startup_disabled_by_policy` | 1 | MSIX `service install`: Windows `StartupTask` is disabled by group policy |
| `service_startup_enforced_by_policy` | 1 | MSIX `service uninstall`: role removed from config, but Windows `StartupTask` is enforced by group policy and cannot be disabled |
| `cancelled` | 130, 128 + signal, 1 | `server import` was interrupted (130); `start` or a `resume` that starts a new execution was cancelled by a signal before the delivery point (128 plus the signal number: 130 SIGINT, 143 SIGTERM, 129 SIGHUP); `host forget` or `server gc` was cancelled (1), nothing is removed |
| `gc_timeout` | 1 | The `server gc` call timed out; the server may still run the gc |
| the service code | 2 | `server gc` refused by the service: `invalid_request`, `not_found`, `gc_running`, or the refused administration check (HTTP 403, code `invalid_request`) |
| `policy_unsupported` | 1 | `project policy`: the server keeps no project policies |
| `policy_already_set` | 1 | `project policy init`: the project already has a policy; use `project policy set` |
| `project_policy_unset` | 1 | `project policy set`: the project has no policy yet; use `project policy init` |
| `project_id_required` | 1 | `project rename --sync`, `project rebind --update-origin`, or `project set-server`: the checkout configuration has no persisted valid `project.id`; never falls back to name lookup |
| `project_change_drifted` | 1 | `project rename --sync`, `project rebind --update-origin`, or `project set-server`: the server project identity, local checkout configuration, host registration, or local Git `origin` changed between confirmation and write; external edits were preserved |
| `project_local_sync_failed` | 1 | `project rename`, `project rename --sync`, `project rebind`, or `project set-server`: local Git `origin`, local files, host registration, or policy cache could not all be updated; the message names what succeeded or failed and the recovery command (for `project rebind --update-origin`, a failed pre-write lookup keeps its read error code and gives a retry command, explicitly reporting that `origin` was left unchanged when only a local update was needed) |
| `project_old_server_refused` | 1 | `project set-server`: the old server explicitly refused continuity inspection (never downgraded to offline matching) |
| `project_evidence_conflict` | 1 | `project set-server`: creation time or trusted policy epoch conflicts with the target project (`--yes` cannot bypass) |
| `project_evidence_missing` | 1 | `project set-server`: no independent continuity evidence is available (when the old server is offline, pass `--expect-created-at <RFC3339>`) |
| `project_registration_conflict` | 1 | `project set-server`: the target server already registers the same project ID to another directory on this host |
| `project_local_busy` | 1 | `project set-server`: active local execution credentials, integration credentials, or pending scheduled handoff/finish records block switching |
| `integration_target_checkout_blocked` | 1 | Local target advancement is blocked by its checked-out worktree; preserve changes and resolve the obstruction before retrying the same integration operation |
| `section_not_found` | 1 | `show --section`: one or more requested card sections were not found |
| `timeout` | 3 | `event tail`: `--timeout` expired before `--limit` matching events were received |
| `failed` | 1 (or 2 for `review` evidence subcommands) | A failure without a more specific class |

`review` evidence subcommands (`plan`, `open`, `extend-plan`, `assign`, `disposition`, `dispose`, `interpret`, `map-legacy`, `abandon`, `aggregate`, `advance`, `close`, `finish`, `skip`, `progress`, `publication`, `confirm`) report runtime and service failures with exit status `2` by contract (`dispositionFailure`), while still emitting the classified error code in the JSON error object.

`binding_busy` is HTTP 409 for a repository binding or a project rename blocked by in-flight work. The existing error envelope has no extra blocker field: `message` contains `<category> [<ID>, ...]: <action>`, with populated categories separated by semicolons. Categories are cards, integrations, start orders, and start authorizations; IDs within a category are sorted. Each category includes an action to end its work. It follows the ordinary service-code priority below.

### Code priority

The code of a failure is the first of these that applies:

1. The code the command gave it: `usage`, `interactive_required`, `launch_unresolved`, `rules_reference_missing`, `main_worktree_missing`, `start_order_unsupported`, `check_<kind>`, `review_failed`, `server_not_running`, `server_reachable`, `server_configured`, `server_in_use`, `service_foreign_definition`, `service_startup_disabled_by_user`, `service_startup_disabled_by_policy`, `service_startup_enforced_by_policy`, `policy_unsupported`, `policy_already_set`, `project_policy_unset`, `project_id_required`, `project_change_drifted`, `project_local_sync_failed`, `project_old_server_refused`, `project_evidence_conflict`, `project_evidence_missing`, `project_registration_conflict`, `project_local_busy`, `cancelled`, `gc_timeout`, `integration_target_checkout_blocked`, `section_not_found`, `timeout`.
2. A service error: the board code when the service reports one, otherwise the service code. The message of a service error that carries a board code is the text the service sent; its language is decided by the service, not by `--lang`. Any other service error has a message of the client (`--lang`) followed by the service text.
3. An unreachable service: `unreachable`.
4. A checkout without a binding: `not_configured`.
5. A board rejection of a local operation: the board code.
6. A failure of the GitHub provider: `issue_<kind>`.
7. A program not on `PATH`: `executable_not_found`.
8. Everything else: `failed`.

The repository rebinding route uses `revision_conflict` (HTTP 409) when `expected_remote` differs from the current binding. It uses `binding_busy` (HTTP 409) for in-flight work, and `invalid_request` for an invalid target or missing idempotency key. These preflight refusals leave the registry and audit unchanged.

## Notices and stream lines

| `code` | Where | Meaning |
| --- | --- | --- |
| `agent_warning` | `config`, `check` | An agent of the configuration is unusable |
| `config_ignored` | `config` | The configuration holds a key or a `models.*` agent entry that this version ignores; one notice per item |
| `agent_unusable` | `config` | An `agents.<name>` entry this version cannot use, or a role that names an agent it does not know; one notice per item |
| `project_policy_unset` | `config`, `init`, any command that opens the service | The project has no project policy; the local values apply |
| `project_policy_cache_missing` | `config` | No project policy is cached yet |
| `project_policy_cache_invalid` | `config`, any command that opens the service | The cached policy, or the server's, cannot be used; the local values apply |
| `project_policy_ignored` | `config`, `project policy show`, any command that opens the service | A key of the project policy that this version does not know is ignored |
| `project_policy_override` | `config`, `doctor` | A configuration file value differs from the project policy, which applies |
| `project_policy_cache_failed` | `project policy`, any command that opens the service | The project policy cache could not be written |
| `project_policy_refresh_failed` | `doctor`, startup refresh | Refreshing the cached project policy failed |
| `git_version_warning` | `init` | Git is missing, its version could not be checked, or it is below the [recommended version](install-and-permissions.md#git-compatibility) |
| `local_binding_deferred` | `init` | Automatic local binding was deferred because the unbound project has in-flight work or the board scan was incomplete |
| `binding_change` | `project rebind` | The current and target repository bindings of the requested change (and with `--update-origin`, the selected Git directory, shared-worktree notice, server change, and local `origin` change) |
| `binding_sync_missing`, `binding_sync_unchecked` | `project rebind` | A mainline branch lacks commits in the stated direction, or comparison is unavailable; warnings do not block a confirmed change |
| `binding_origin_followup` | `project rebind --update-origin` | After a server binding change, explains how other hosts and checkouts align their local `origin` with `kander project rebind --update-origin` |
| `host_registration_change` | `project rebind` | Preview of the checkout directory registration change in `host.json` before confirmation |
| `project_rename` | `project rename`, `project rename --sync` | The old and new name, the project ID, the server, and (for local sync) the local file scope of the requested change |
| `project_rename_followup` | `project rename`, `project rename --sync` | What other checkouts, hosts and event hooks need after the rename |
| `project_rename_directory_skipped` | `project rename`, `project rename --sync` | The registered checkout cannot be read, so its overlay was not updated |
| `project_renamed` | `project show` | The configured project ID has another name on the server |
| `project_set_server` | `project set-server` | Preview of the project, old and new server URLs, and local files before confirmation |
| `host_registration_check_failed` | `project set-server` | Post-update registration check against the new server reported a mismatch |
| `project_policy_init_failed` | `init` | The policy step of `init` failed; the binding stands |
| `project_rules_commit` | `init` | `init` wrote project rules files (listed in `rules_files`); commit them to the start branch; push only for an origin binding |
| `project_rules_not_written` | `init` | A project rules file could not be written: an error; the binding stands |
| `project_rules_not_git` | `init` | No project rules file was written: the directory is outside Git; the binding stands |
| `project_rules_fallback_unloaded` | `init` | Warning: Claude has no `CLAUDE.md` and the `AGENTS.md` it reads instead has no active reference, so Claude starts without the Kander rules; the binding stands |
| `project_rules_reference_inactive` | `init` | Warning: a project rules file mentions the entry only in an HTML comment, a code block, or a negated sentence, so the reference has no effect; the binding stands |
| `project_rules_import_inactive` | `init` | Warning: the `AGENTS.md` that `CLAUDE.md` imports has no active reference or was not written, so `CLAUDE.md` keeps its own reference; the binding stands |
| `project_rules_duplicate_left` | `init` | Warning: `CLAUDE.md` imports `AGENTS.md` and still mentions the entry in a sentence, so the rules may load twice; remove that sentence by hand; the binding stands |
| `launch_blocked_dialog` | failed `start` or takeover `resume` | A failure screen matches a startup dialog rule; gives its reason and outcome-specific next step, even if the diagnostic cannot be saved |
| `launch_diagnostics` | failed `start` or takeover `resume` | Stable launch failure code and absolute path of the host-private diagnostic file |
| `project_rules_check_skipped` | `start` | The executing agent is not checked for the project reference: it is not a built-in agent with a project rules file |
| `project_install_retired` | every command except `version`, `help`, `install`, `uninstall`, `update` without a task ID, `worker`, `host forget`, `host retirement`, `server retirement`, internal `service run`, the foreground server, and `guard-write` | The binary runs from a retired project install; it uses the global paths, and `kander doctor` cleans up |
| `check_diagnostic` | `check` | An error of the structural check; it makes the exit code 1 |
| `check_warning` | `check` | A warning of the structural check: a review plan target that differs from its batch and concerns only cards in `done`, `archived` or `trash`; it does not change the exit code |
| `launch_warning` | `start`, `resume`, `issue triage` | A warning of the launch |
| `host_registration_skipped` | `init` | The directory is not in a Git checkout, so this host registers no project directory for starts other hosts direct here |
| `rules_embedded_fallback` | any command that renders a rules template | The installed copy of a template is missing and the embedded one was used; suggests `kander update` when an active [rules package](rules-packages.md) lists it, otherwise `kander doctor` |
| `worker_start_failed` | `move --owner` | The renewal worker did not start |
| `server_version_warning` | any command that opens the service | The service runs another version than the client |
| `server_log` | `server start --foreground` | A log line written before the server can serve, among them one warning per setting the configuration holds that this version ignores |
| `issue_result_handoff` | `move` | The move made the work set of a GitHub issue ready for its result |
| `review_archive_identity`, `review_card_published`, `review_interpretation_pending`, `review_process_evidence`, `review_output`, `review_error` | `review` | The remarks of a review run |
| `review_error_log` | `review` | A successful reviewer of a task-bound run wrote to its stderr: the command that reads the archived `error.log`. An unbound run puts the last 10 lines into `review_output` |
| `card_revision_unavailable` | `review` evidence subcommands that write | The write stands, but the card revision after it could not be read, so `card_revision` is left out |
| `review_delivery_stats` | `review open`, `review skip`, `review plan`, `review extend-plan` | Delivery size (`delivery_stats`) was not measured for a new Git batch (measurement failed, timed out, or server protocol is older than 9); the plan was still created or extended |
| `version_refreshed`, `version_refresh_failed`, `version_refresh_skipped` | startup version refresh | Status of automatic rules-root refresh when running a newer global `kander` |
| `server_self_started` | any command opening a local loopback server | Local `kander server` was started automatically in the background |
| `worker_version_warning` | `move --owner`, `start`, `resume` | The running background worker is a different `kander` version |
| `evidence_cleanup` | `move done` | Completion cleanup of Git evidence refs reported a warning |
| `worktree_kept`, `worktree_reclaim_failed`, `worktree_reclaim_pending` | `move done` | Automatic local task worktree cleanup kept, deferred, or failed to remove entries |
| `gc_close`, `gc_journal` | `gc`, `server gc` | Closing the offline GC target failed, or a launch-failure diagnostic journal entry was handled |
| `contract_missing`, `contract_outdated` | `help`, `--help` | The installed command contract file is missing or differs from the active [rules package](rules-packages.md) hashes (suggesting `kander update` when listed by an active rules package) or from the embedded copy (otherwise, suggesting `kander doctor`) |
| `legacy_task_groups` | `server import` | The imported v1 board contains unfinished legacy task groups, with conversion guidance |
| `worker` | `start authorize` | Background worker warning when ensuring the local worker runs for a scheduled handoff targeting this host |
| `handoff_report` | `start recover` | Partial finish report emitted alongside an error when scheduled tail recovery fails after generating a report |
| `event_stream_reset` | `event tail` | The server reset the event stream cursor (epoch change, pruning, or project reset); tail continues from the new cursor |

`kander config --brief` merges the notices of one code into one: the message is that of the first notice, followed by the number of further ones. No code appears twice.

A command that makes a remark has to put it through the notice function of `internal/command`; it never writes to standard error itself.

## Streaming commands

`subscribe --follow`, `event tail`, and `server start` (the foreground form) keep running after they started to write. Their standard output is not buffered.

- A failure before the first line leaves standard output empty and writes one error object to standard error.
- A failure after output started keeps the lines already written and ends standard error with one error object. The exit status is the same as without `--json`.
- Every other line on standard error is one JSON object: `{"notice":{"code":"...","message":"..."}}`. `server start --foreground` is the exception for its logs, which were JSON lines already.
- `server start --foreground --json` writes one line to standard output as soon as the server can serve: `listen`, `data_dir`, `pid`, `version`. `subscribe` writes its event lines as described in its contract. `event tail --json` writes one raw `api.Event` object per line (NDJSON) as described in `rules/snippets/commands/event.md`.

## Interactive forms

`host forget` requires `--yes` or `--dry-run` with JSON; without either it fails with `interactive_required` before reading the client directory.

A form that needs an answer in a terminal, or hands the terminal to an agent, is refused with `interactive_required` and exit status 2. The refusal comes before any side effect: no configuration is written, no container is created, no agent is started, no card is claimed.

| Form | Why |
| --- | --- |
| `install` | The wizard asks questions |
| `migrate` without `--guide` | The v1 -> v2 migration wizard asks questions (`--guide --json` prints the localized `{title, sections}` guide object without a terminal) |
| `project rebind` without `--yes`, when the server binding, local Git `origin` (`--update-origin`), or host registration would change | Confirms changing the trusted repository, local Git `origin`, or host registration; `--yes` only confirms this change and leaves policy initialization independent |
| `project rename` without `--yes`, when the name differs or a local file still has the old name | Confirms renaming the project for every client or updating the local files |
| `project set-server` without `--yes`, when local configuration, host registration, or policy cache must change | Confirms switching the current checkout's project server URL and updating local files |
| `project policy init` without `--yes` | Confirms uploading the initial project policy |
| `agent migrate` without `--yes` or `--dry-run` | Confirms migrating legacy `config.json` agent definitions into Schema v2 files |
| `gc` and `server gc` without `--yes` or `--dry-run` | Confirms reclaiming storage |
| `host forget` without `--yes` or `--dry-run` | Confirms removing a host's local server records |
| `uninstall` without `--yes` | It asks for a confirmation (with `--yes` the result lists the items) |
| `pick` and `start` without a task ID | They ask which card |
| `start`, `resume` (a takeover or a continuation), `issue triage`, `issue result --action start` with the `foreground` or `console` launcher | The agent takes the terminal, or a console window, of the person who ran the command |
| `doctor` when a repair needs a confirmation | An unusable agent to replace, an agent session file to store, the herdr install, the Homebrew upgrade, or the kander executable to keep when several are on PATH. The version guard (a running binary older than one on PATH) comes before the check and is reported as the result. The check is read-only and runs before any repair; with nothing to ask, `doctor --json` repairs and reports as usual. A locally modified rule file is never a reason: the install steps back it up and replace it |

A call is refused for its launcher only when it would start an agent. A replay of a completed launch (the same command repeated after its receipt completed), a message to a live executor, and a repeated command whose receipts are only reconciled start nothing, so the launcher does not matter for them. One decision, `launchWouldStart` in `internal/launch`, takes the state of the receipt and decides; it reads nothing and writes nothing. It runs before the first write of every entry: before the session of the host is opened (which creates the client identity and registers the project), when the receipts of the current server and project, read without writing under the exact key of the invocation, hold none that the call would replay or reconcile (a host with no client identity, or a project the service does not know, holds none, whatever the receipts of other projects are); before the receipt of the launch or of the command is written; and again under the lock of that receipt, with the state it has then. A receipt of a failed launch counts as a launch where the entry may start a new attempt over it (`start`, an explicit takeover with `--agent`), and the refusal leaves it as it was. An implicit native `resume` keeps a failed attempt: it is not refused for its launcher but ends with the error of the settled attempt, as without `--json` (`rules/snippets/commands/resume.md`). `issue triage` has no receipt and is refused first; `issue result --action start` is refused first too, so repeating a completed `issue result --action start` with a launcher that takes the terminal is refused as well.

The check before the session reads the project from the service (a read that never registers it). When that read gets no answer (the service is still unreachable or not ready after the retries of the client), or a receipt cannot be read, the call ends with that error before the session is opened (`unreachable`, `not_ready`, and so on), and it does not register the project or bind its Git source; the check never hands such a call on to the session, whose registration would come before the refusal. This holds for a call that would be refused and for one that would only replay or reconcile a receipt, because without the read the two cannot be told apart. Repeat the same command once the service answers: a call that starts an agent is then refused with `interactive_required`, and a call that replays a receipt replays it. A call that is not a refusal candidate (without `--json`, or with a launcher that has a container) does not make the read. An implicit `resume` and the takeover that follows the session are launched after the session was opened, so they do not repeat the check.

The question a command asks before it starts the local service is not asked with `--json`: the command fails with `unreachable`.

## The doctor result

`kander doctor --json` writes `healthy` (boolean), `lines`, and `files`:

- `lines` holds the check lines, each `{"level": ..., "message": ...}` with `level` one of `ok`, `warn`, `error`, `info`, `note`, and `action` (a suggestion; its command is a record of its own). A message of several lines is one record per line, one fact or suggestion each.
- `files` holds one record per file the install steps wrote or checked, in step order: `{"op": ..., "path": ..., "note": ...}` with `op` one of `create`, `delete`, `update`, and `keep`, `path` absolute, and `note` a short explanation or the empty string (for example the backup of a locally modified rule file, or the version `host.json` records). Unchanged files are listed one by one; the folding of the human report does not apply.

A run refused because an interactive doctor would ask something has neither: it is the `interactive_required` error above.

## Input schemas (`--schema`) and `stdin` (`-`)

- **Input schema discovery (`--schema`)**: JSON inputs (`decision record`, `residual record|triage`, `review` and its 10 evidence subcommands `plan|extend-plan|assign|disposition|dispose|interpret|map-legacy|abandon|advance|close`, `issue result`, and `hook test`) accept `--schema` without requiring a project binding. With `--json`, single-payload commands return a `SchemaDocument` (`schema_version: 1`, `command`, `root_type`, `fields[]`; `review` evidence subcommands also preserve the plain-text `schema` field), and dual-payload commands (`review` root and `issue result` without `--action`) return a `MultiSchemaDocument` (`schema_version: 1`, `command`, `inputs`).
- **Bounded `stdin` input (`-`)**: Single-file CLI input flags and positional file arguments (except `review`'s free-text `<task-goal|absolute-spec-path>`) accept `-` to read from `stdin` once under explicit size bounds (`new --description-file` 128 KiB; `issue result --file` 64 KiB; `update --file` 4 MiB; other JSON and message files 1 MiB, with `notify`/`resume` also enforcing `api.MaxRequestMessage` after trimming). At most one file input per invocation may be `-`; passing two or more `-` inputs fails argument validation with `usage` (exit 2).

## Where the result objects are

Each command contract describes the result object of every command form in its `## Output` section:

| Command | Contract |
| --- | --- |
| `agent` | `rules/snippets/commands/agent.md` (`list`: `{"definitions": [...]}`, exit 1 if any invalid; `show`: `{"source", "path", "resolved_executable", "definition"}`; `check`: `{"agent", "passed", "error", "steps", "preview"}`, exit 1 when `passed` is false; `migrate`: migration summary object, exit 1 on failure) |
| `assign` | `rules/snippets/commands/assign.md` |
| `check` | `rules/snippets/commands/check.md` |
| `config` | `rules/snippets/commands/config.md` |
| `confirm` | `rules/snippets/commands/confirm.md` |
| `decision` | `rules/snippets/commands/decision.md` |
| `deliver` | `rules/snippets/commands/deliver.md` |
| `dismiss` | `rules/snippets/commands/dismiss.md` |
| `doctor` | `rules/snippets/commands/doctor.md` |
| `event` | `rules/snippets/commands/event.md` |
| `gc` | `rules/snippets/commands/gc.md` |
| `guard-write` | `rules/snippets/commands/guard-write.md` |
| `hook` | `rules/snippets/commands/hook.md` |
| `host` | `rules/snippets/commands/host.md` |
| `init` | `rules/snippets/commands/init.md` |
| `install` | `rules/snippets/commands/install.md` |
| `issue` | `rules/snippets/commands/issue.md` |
| `list` | `rules/snippets/commands/list.md`, `docs/board-snapshot.md` |
| `migrate` | `rules/snippets/commands/migrate.md` (`--guide --json`: `{"title", "sections": [{"title", "items"}]}`) |
| `move` | `rules/snippets/commands/move.md` |
| `new` | `rules/snippets/commands/new.md` |
| `next` | `rules/snippets/commands/next.md` |
| `notify`, `request` | `rules/snippets/commands/notify.md` |
| `order` | `rules/snippets/commands/order.md` |
| `pick` | `rules/snippets/commands/pick.md` |
| `project` | `rules/snippets/commands/project.md` |
| `residual` | `rules/snippets/commands/residual.md`, [Residual ledger objects](#residual-ledger-objects) |
| `resume` | `rules/snippets/commands/resume.md` |
| `review` | `rules/snippets/commands/review.md` |
| `server` | `rules/snippets/commands/server.md` |
| `service` | `rules/snippets/commands/service.md` |
| `show` | `rules/snippets/commands/show.md` |
| `start` | `rules/snippets/commands/start.md` |
| `subscribe` | `rules/snippets/commands/subscribe.md` |
| `terminal` | `rules/snippets/commands/terminal.md` |
| `uninstall` | `rules/snippets/commands/uninstall.md` |
| `update` | `rules/snippets/commands/update.md` |
| `version` | `rules/snippets/commands/version.md` |

### Residual ledger objects

The `kander residual` results share these objects (`api/residual.go`, which aliases `internal/board/residual.go`):

- Item: `item_id` (`<task-id>.<number>`, at least three digits), `task_id`, `source` (`kind`: `record` or `review`; for `review` also `run_id`, `finding_id`, `record_id`, and `disposition_status`), `category`, `text`, `impact`, `reason`, `evidence`, `hint` (each omitted when empty), `superseded` (true once a later completion record replaced the item), `recorded_by` (omitted when empty), `recorded_at` (RFC 3339), and `seq` (the ledger's write order).
- Triage record: `record_id`, `item_id`, `state` (`open`, `covered`, `batched`, `no-action`, `carded`, or `duplicate`), `ref`, `reason`, `evidence` (each omitted when empty), `author`, `author_kind` (`agent` for a proposal, `human` or `leader` for a decision), `decision` (the decision reference of a `leader` record), `accepted_from` (the proposal an `--accept-proposed` decision took over), `recorded_at`, and `seq`.
- View: an item with `task_state` and `task_title` (omitted for a card no longer on the board), `effective_state` (the state of the latest decision, `open` without one), `decision` (the latest decision, omitted when there is none), and `proposal` (the latest proposal when it is newer than the latest decision, omitted otherwise).

`record` prints `{task_id, items}` with the card's current items; `list` prints `{items}` with views; `show` prints `{item, records}` with the view and every triage record in write order; `triage` prints `{records}` with the records it wrote. A board refusal carries its code, for example `board.residual_record_required` (from `move done`), `board.residual_card_state`, `board.residual_category_invalid`, `board.residual_input_invalid`, `board.residual_item_unknown`, `board.residual_item_superseded`, `board.residual_state_invalid`, `board.residual_ref_invalid`, `board.residual_reason_required`, `board.residual_decision_required`, or `board.residual_filter_invalid`.

## Implementation

`internal/command/output.go` is the one place that writes JSON. A command asks `command.JSON()` which form to print, hands its result to `command.Result` (or `command.Object` for the forms that always print JSON), reports a remark with `command.Notify`, and a failure with `command.Fail`. Packages register a classifier with `command.RegisterClassifier` to give the failures of their domain a code. The result is held until the command ends, so a command that fails after it handed in a result writes nothing to standard output.

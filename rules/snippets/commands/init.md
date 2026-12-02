# kander init

Source: moved from `KANDER-KANBAN-RULES.md` "Command Contract" ("Initializing the Board")

## Purpose and users

Binds a checkout to a service project and writes the project reference to the Kander rules into its project rules files. Used by the user when configuring a client. Normal clients never open local board storage.

## Syntax

```text
kander init [--server <URL>] [--project <name>] [--local] [--rebind [--yes]] [project-path]
```

## Arguments

- `project-path`: checkout whose project binding to initialize; default is the current checkout.
- `--server <URL>`, `--project <name>`: the Kander server URL and the service project name to bind. They are saved as `server.url` and `project.name` in the checkout's `.kander-config.json`, and every later command in that checkout uses them, `kander server import` included. See "Binding fields" below.
- `--local`: explicitly bind a non-bare Git checkout to this host and repository, even when it has an `origin`. Requires server protocol 6. It selects the registration mode for this call; no mode is saved in the overlay.

- `--rebind`: explicitly change an existing service project to this checkout's origin, or its local identity with `--local`. Requires protocol 6. It does not create a missing project or initialize an unbound one.
- `--yes`: confirm the repository change without a question; valid only with `--rebind`. It never confirms project policy initialization.

## Examples

```text
# Bind the current checkout to the configured project
kander init

# Bind a checkout to a project of a server
kander init --server http://127.0.0.1:7878 --project demo /tmp/checkout
```

## Preconditions

- A readable scope configuration and reachable compatible service.
- A project name from configuration or `--project`. The effective service URL comes from `--server`, configuration, or the default `http://127.0.0.1:7878`.

## Effects

- An unsafe origin is any nonempty, trimmed output of `git remote get-url --all origin` (including `insteadOf` rewrites) that `api.SafeGitRemote` rejects: for example multiple URLs, passwords, HTTP user information, queries or fragments. SSH username forms (`ssh://git@host/x` and `git@host:x`) are safe. Kander never sends an unsafe origin to the server. Sessions for locally bound projects ignore it; sessions for origin-bound, unbound or missing projects refuse it before registration. `--local` ignores it. Rebinding to origin remains an exception as described below.
- Registers or reads the service project and sparsely saves explicitly requested binding fields. With an origin, ordinary registration binds or checks its exact URL. Without an origin, a non-bare checkout automatically supplies its local repository identity. `--local` selects that identity even with an origin. An existing local binding stays local after an origin is added; a different nonempty local identity is refused. Reads outside a checkout can still access a bound project.
- An unbound project takes a local binding only while it has no in-flight work (active cards, unfinished integrations, standing group leases, open start orders, or checkpoint groups with nonterminal members; see `docs/distributed-server.md`). Automatic registration leaves a busy project unbound and prints `local_binding_deferred`; the next registration after that work ends can bind it. An incomplete board scan also defers automatic binding. Explicit local binding then returns a generic `internal server error`; run `kander check`, correct the board problems it reports, and retry. Consult the server log for additional error details. Unreadable checkpoint members and filesystem safety failures still fail registration in either mode. Explicit `--local` fails with `binding_busy`, naming the blockers and actions to end them.
- A local identity is `kander-local://<client-id>/<SHA-256 of canonical absolute Git common directory>`. Main and linked worktrees share it. Windows and macOS paths are folded to lowercase after symlink resolution. Moving or copying the repository changes its identity. No Git configuration is written. Without an origin the user accepts no off-host backup, single-host operation, no PR or external CI, and one fewer independent remote comparison.
- `--rebind` first reads the current project without registering. An unchanged target succeeds without a binding request. A missing origin fails with exit 1 and suggests `--local`. An unsafe origin makes `--rebind` to origin fail with exit 1 without a binding request; `--rebind --local` ignores it. A changed target is shown beside the current binding before confirmation. Only `y` or `Y` confirms in a terminal (stdin and stderr are terminals, no `--json`, and neither execution environment variable is set). Other callers, including `--json`, require `--yes` or receive `interactive_required` (exit 2). Cancellation sends no binding request. After success, the ordinary registration, overlay, rules, host registration and policy steps run.
- Rebinding posts `expected_remote` and `remote` to `POST /api/v1/projects/{project}/binding` with an `Idempotency-Key`. A concurrent change gives `revision_conflict`; any of the five in-flight work categories above gives `binding_busy`, listing blockers. Neither refusal writes the registry, audit or receipt. A successful change replaces only the repository binding in `projects.json` and appends `control/binding-audit.jsonl`; retries return the original result without another audit write.
- Before a changed binding is confirmed, compare the current and target repositories on the project policy's mainline branches: `main`, or both `develop` and `main` for `main-develop`. Warn with the branch and missing direction when one lacks the other's commits. Missing branches, unreachable repositories and objects absent locally give an unable-to-check warning. Read remote refs through the origin transport, never fetch or synchronize branches. Local-to-origin comparison reads local branches only when the old identity matches this checkout and client. A local identity belonging to another checkout or client, or an unavailable current identity, gives an unable-to-check warning for each mainline branch. Local-to-local identity changes skip this comparison because the old checkout is not locatable from its digest. These warnings never block a confirmed change. Check any other integration target branches yourself.
- Never creates or recovers local `kanban/`, changes Git excludes, migrates cards, or prunes evidence. `KANBAN_DIR` does not select a client board.
- After the binding succeeded, in a Git checkout, writes the project reference into the project rules file of every built-in agent below the main worktree (`CLAUDE.md` for Claude, a one-line `@~/.agents/kander/KANDER-AGENTS.md` import; `AGENTS.md` for the others, a `## Kander Rules Entry` block that names `~/.agents/kander/KANDER-AGENTS.md` and tells a reader to skip it when that file does not exist). A missing file is created, except `CLAUDE.md`: Claude Code reads `AGENTS.md` when the project has no `CLAUDE.md`, so without one Claude loads the rules through `AGENTS.md`, `CLAUDE.md` is not created, and the output says so (and says that Claude would start without the Kander rules when `AGENTS.md` ends without an active reference); a shared file is written once; a file that already references the entry is not changed; a reference to the retired `.kander/rules/KANDER-AGENTS.md` of a project install is replaced. When `CLAUDE.md` imports `AGENTS.md` with a whole-line `@` outside HTML comments and code fences, `AGENTS.md` is written first and, while it references the entry, every Kander load command of `CLAUDE.md` is removed instead, so the rules load once; the output names `CLAUDE.md` as loading the rules through `AGENTS.md`, and a sentence of `CLAUDE.md` that still names the entry is reported, not edited. When `AGENTS.md` has no active reference, `CLAUDE.md` keeps or gains its own and the output says why.
- A project rules file that resolves outside the main worktree, directly or through a symlink, is not written and is reported; a symlink inside the main worktree (`CLAUDE.md -> AGENTS.md`) is written in its target. The binding stands either way. Outside a Git checkout only the binding is written, with the reason.
- After the binding succeeded, in a Git checkout, registers the main worktree as the directory of the project on this host in the client home's private `host.json` (key: server URL and project name), so the resident worker can start the project's cards that other hosts direct here (`snippets/commands/start.md` "Starting on Another Host"). A registration of another directory is replaced and reported with that directory. Outside a Git checkout nothing is registered, with the reason. `kander doctor` scans the agents and launchers of the registered projects.
- Runs no `git add`, `git commit`, or `git push`. The Kander rules apply in task worktrees and on other hosts after the user commits the files (and pushes them when using a common remote).

- When the bound project has no project policy (revision 0), a call from a terminal (stdin and stderr are terminals, no `--json`, no `KANDER_EXECUTION_ID` or `KANDER_COORDINATOR_EXECUTION_ID`) runs the confirmation of `kander policy init`: it shows the values that would become the policy and writes them only on `y`. Any other call writes no policy and gives the `project_policy_unset` remark. A failed initialization is a `project_policy_init_failed` remark; the binding stands. `init --yes` confirms only `--rebind`; to initialize policy without a question, use `kander policy init --yes` (`snippets/commands/policy.md`).

## Output

- The service project binding, then a repository binding line (local identity, origin URL, or unbound), then the project's board path on the server host when the server reports one, then the registration of this host (outside a Git checkout the `host_registration_skipped` remark), then one line per project rules file written (or already referencing the entry) with the reminder to commit them to the start branch (and push them only for an origin binding; an unbound project uses the local reminder), then the result of the policy step. With `--json`: `project_name`, `project_id`, `server_url`, `binding` (`origin`, `local`, or the empty string for an unbound project), `board_path` (omitted when the server reports none), `rules_files` (the absolute paths of the project rules files written, omitted when none; a project without `CLAUDE.md` lists `AGENTS.md` only), and `host_registration` (`root`, the registered main worktree, and `replaced`, the directory it replaced; or `skipped`, the reason nothing was registered); the reminder is the `project_rules_commit` notice, a file that could not be written is `project_rules_not_written` (only a failed write), a directory outside Git is `project_rules_not_git`, and the policy remark is in `notices`. A project rules file handled but not in the intended state is a warning with its own code, and the binding stands: `project_rules_fallback_unloaded` (no `CLAUDE.md` and no active reference in `AGENTS.md`, so Claude starts without the rules), `project_rules_reference_inactive` (the reference sits only in an HTML comment, a code block, or a negated sentence), `project_rules_import_inactive` (`CLAUDE.md` imports an `AGENTS.md` that has no active reference or could not be written, so `CLAUDE.md` keeps its own), and `project_rules_duplicate_left` (`CLAUDE.md` imports `AGENTS.md` and still mentions the entry in a sentence, so the rules may load twice).

## Rejections

- An unsafe origin makes binding a missing or unbound project fail with exit 1, suggesting one credential-free origin URL or `kander init --local`. Sessions for origin-bound projects also refuse an unsafe origin.

- More than one path, an unknown option, invalid configuration, incompatible protocol, unreachable service, or repository binding mismatch refuses binding.
- A project name must start with an ASCII letter and contain only ASCII letters, digits, `_`, or `-` (at most 128 characters); any other name is refused, never rewritten.
- `--local` outside a non-bare Git checkout or against a protocol 5 server fails with exit 1 and a localized explanation. A different binding reports whether the project currently uses origin or local mode.
- `--yes` without `--rebind` is a usage error (exit 2), including an explicitly false `--yes=false`.
- Rebinding on a server below protocol 6 fails with exit 1 and a localized upgrade message before any binding request.
- A concurrent project overlay change refuses the save.

## Offline service maintenance

Pause every executor and external writer first, then run `kander server stop`: a running Agent starts the server again on its next command. Run `kander server maintain [--data DIR] --project NAME`. If active cards require form migration, add `--maintenance` only after all writers are paused. The command takes the exclusive server data-directory lock and never starts an HTTP listener or stops agents. It converts imported legacy file cards using the existing board redo journal. A repeat reports zero changes. Original import snapshots and evidence bytes stay intact. Keep writers paused after failure and retry the same maintenance command; never choose or delete a partial copy manually.

## Binding fields

The optional URL and name are validated with the normal configuration schema. The client checks protocol compatibility before registering and saves only the requested URL and name in the project's sparse `.kander-config.json`. Protocol 6 adds `local` and `mode` to registration. Against protocol 5 the client sends neither field, preserves the existing origin-only behavior, and refuses `--local` before registration. A concurrent overlay edit refuses the save. Repeating a binding returns the same project. Project IDs derive from the name; origin bindings are independent of checkout paths, while local bindings derive from the canonical Git common directory and this client home's identity. A conflicting nonempty repository identity is refused with `project_mismatch`.

Without these flags, `init` uses the existing binding at the selected project path. A missing project name fails with `kander init --project <name>`. An unreachable loopback service is started automatically, without a question, when the project board directory already exists in the default data directory, for every caller including Agents, `--json` and callers without a terminal; the command then continues and reports the start as a notice. Without that directory, an interactive caller is offered startup with the storage paths and default `[Y/n]`, and an Agent or noninteractive caller fails with `kander server start` and the data directory. When a process holds the data directory lock and the service stays unreachable, nothing is started and the command fails with an unreachable error that names the lock. Remote unavailable services fail and are never started. No path falls back to local storage.

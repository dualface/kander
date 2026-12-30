# kander project

## Purpose and users

Lists, shows, renames, rebinds, and redirects server projects, and manages the project policy. Used by the user. The project ID (`p-<16 hex>`) identifies a project for its whole life; its name, trusted repository, and server address can change. `kander init` creates or binds a project, and `kander server` manages server data.

## Syntax

```text
kander project list [--server <URL> | --data <DIR>]
kander project show [<name>] [--server <URL>]
kander project rename <new-name> [--server <URL>] [--project <old-name>] [--yes]
kander project rebind [--server <URL>] [--project <name>] [--remote <URL> | --local] [--yes] [project-path]
kander project set-server <URL> [--expect-created-at <RFC3339>] [--yes]
kander project policy show
kander project policy init [--yes]
kander project policy set <key> <value>
```

## Arguments

- `--server <URL>`: the server to ask instead of the configured `server.url`. A different server or project name than the configured one also ignores the configured `project.id`. The flag is not saved.
- `--data <DIR>`: `list` only: read the registry in a server data directory on this host without contacting a server.
- `<name>`: `show` only: the current name of the project to show; default is the project this checkout is bound to.
- `<new-name>`: the new project name: an ASCII letter, then up to 127 ASCII letters, digits, `_`, or `-`.
- `--project <name>`: the project to rename or rebind; default is the project of the configuration.
- `--remote <URL>`: `rebind` only: the new trusted Git remote, one credential-free URL. Default is the `origin` of `project-path`.
- `--local`: `rebind` only: bind to the local repository of `project-path`, a non-bare Git checkout on this host.
- `project-path`: `rebind` only: the checkout whose configuration and repository to use; default is the current directory.
- `<URL>`: `set-server` only: the new Kander server URL, an `http` or `https` URL without userinfo, query string, or fragment.
- `--expect-created-at <RFC3339>`: `set-server` only: the original project's `created_at` RFC3339 timestamp previously saved from `kander project show --json` on the old server, used when the old server is unreachable and no matching valid local policy epoch exists.
- `--yes`: with `rename`, `rebind`, `set-server`, and `policy init`: make the change without the confirmation question. Never bypasses `set-server` identity, repository, continuity, blocker, or registration checks.
- `policy set <key> <value>`: `<key>` is one leaf path of the policy: `git.branch_mode`, `review_stages.<large|small>.<PMQA|Security>`, `agent_language`, or `issue.result_on_done`. `<value>` is the text of the value; the server checks it with the configuration rules.

## Examples

```text
# List the projects of the configured server
kander project list

# List the projects in a data directory while the server is stopped
kander project list --data /srv/kander

# Show the project of this checkout with its ID and repository
kander project show

# Rename the project of this checkout
kander project rename new-name

# Trust the new origin of this checkout after the repository moved
kander project rebind

# Point this checkout at the same project on a new server URL
kander project set-server http://192.168.1.20:7878

# Switch while the old server is offline using a saved created_at timestamp
kander project set-server http://192.168.1.20:7878 --expect-created-at 2026-12-01T10:00:00Z

# Show the project policy
kander project policy show

# Upload the values in force on this host as the first project policy
kander project policy init

# Make the Security review required for large cards on every client
kander project policy set review_stages.large.Security required
```

## Preconditions

- `list` and `show <name>` work without a project binding. `show` without a name, `rename` and `rebind` without `--project`, `set-server`, and every `policy` form need a checkout bound to a project (`kander init`). `set-server` also requires a bound Git main worktree with a valid persisted `project.id` in `.kander-config.json`.
- A reachable compatible server, except for `list --data`. An unreachable loopback server is started under the rules of `snippets/commands/init.md` "Binding fields", except for `set-server`, which probes both servers read-only and never starts a server or registers a project.
- `policy` needs a server that keeps project policies. A server without them (its project answer has no `policy` field) is refused with `policy_unsupported`: upgrade the server.

## Effects

- `list` and `show` change nothing. `list --data` reads `projects.json` without the data directory lock, also while a server runs.
- A confirmation is asked only in a terminal (stdin and stderr are terminals, no `--json`, no `KANDER_EXECUTION_ID` or legacy execution binding), after the change was shown. Only `y` or `Y` confirms; any other answer sends no write and exits 1.

- In-flight work refuses `rename` and `rebind` with `binding_busy`, which lists the blockers and how to end them: cards in `working`, `handed_off`, or `review` and handoff chains whose last card is not terminal, unfinished integrations, open start orders, and active start authorizations with unfinished starts. A concurrent change of the name or the binding gives `revision_conflict`. Neither changes anything.

### Rename

- Changes the project's name for every client. The project ID, the board, and the server data directory stay the same. The old name becomes free for a new project.
- After the server accepted, writes the new name and the project ID into `.kander-config.json` of this checkout and of the checkout registered for the project on this host, when they are bound to this project, and updates `host.json`. Commits nothing. In every other checkout and on every other host, run `kander init --project <new-name>`; until then their commands fail with the new name in the message. An event hook whose `match.projects` names the project needs the new name.
- Before the server write, records the project ID and both names in `host.json`, so that the same command finds the project again. Running it again after an interruption is safe: when the project already has the new name, no write is sent and the local files are completed; that sync needs the confirmation or `--yes` too.
- A local file that somebody else changed meanwhile is never overwritten. When a local file could not be written, the command fails with `project_local_sync_failed`, says that the server already renamed the project, and names each file with the command that finishes the sync.

### Rebind

- Replaces only the project's trusted repository. It creates no project and binds no unbound one (`kander init` does). An unchanged target sends no binding request and succeeds. A new registration of the checkout (below) needs the confirmation or `--yes` even then.
- When this checkout reports `project_mismatch`, decide first which side is wrong: if the project's repository is right and this checkout is outdated, run `git remote set-url origin <URL>` and do not rebind.
- Before the confirmation, compares the current and the target repository on the mainline branches of the project policy (`main`, or `develop` and `main` for `main-develop`). `binding_sync_missing` names a branch that lacks commits and the direction; `binding_sync_unchecked` says that a branch could not be compared, for example outside a checkout of the project, for a local binding of another checkout or client, or when a commit is not available locally. A change from one local binding to another compares nothing and gives no warning. It reads remote refs, never fetches or synchronizes, and never blocks a confirmed change. Check any other integration target branches yourself.
- With `--local` or an explicit `project-path`, also registers that checkout as the directory of the project on this host when its repository is the project's and its configuration names this server and project; otherwise the result says why not. Other clients keep their own `origin`: update it there with `git remote set-url origin <URL>`.

### Set server

- Redirects only the current main worktree's project binding to `<URL>` while keeping the original `project.id`. Never registers or migrates a board, never writes to either server, and never modifies global `config.json`, Git remotes, worktrees, other projects, or other directories' registrations. Unlike temporary `--server` overrides or `kander init --server` (which clears `project.id` and may register a new project), `set-server` requires the original project to already exist at `<URL>`.
- Probes the target server read-only by persisted `project.id` and checks that project ID, project name, and repository binding (`origin` or `local`) all match the original project and current checkout. Because independent servers derive identical initial IDs from the same name, matching ID, name, and repository alone is never enough: when the old server is reachable, non-zero `created_at` and any available policy `epoch` must match; when the old server is unreachable, either a matching valid local policy cache `epoch` for the old server or a matching `--expect-created-at <RFC3339>` value is required. An explicit refusal from the old server (`not_found`, `forbidden`, protocol mismatch, or mismatch) never falls back to offline matching, and a damaged policy cache is never accepted as evidence.
- Refuses if the target server already registers the same project ID to a different directory on this host, or if either the old or target server has active local execution credentials, integration credentials, damaged credentials in the project namespace, or pending scheduled handoff/finish records. Old execution credentials, retained execution history, old policy caches, and private project directories remain isolated and untouched.
- If the checkout, host registration, and target policy cache are already aligned to `<URL>`, succeeds without prompting or writing. Otherwise previews the project, old and new URLs, and local files, confirms (or requires `--yes`), rechecks server identity, local blockers, `.kander-config.json`, and `host.json` before writing, then updates the target policy cache, `host.json` (project registration, matching scan entry, and matching `v1_imports`), and `.kander-config.json` in repeatable order. Concurrent edits are preserved and refused; partial local write failures report completed and remaining steps so rerunning the same command converges cleanly.

### Policy

- The policy holds the four configuration values the server keeps per project for every client: `git.branch_mode`, `review_stages` (`large` and `small`, each with `PMQA` and `Security`), `agent_language`, and `issue.result_on_done`. Every other key stays host configuration. Any client bound to the project may change it.
- `policy show` reads the policy. Every form refreshes the local policy cache with what the server answered.
- `policy init` works only while the project has no policy (revision 0). It uploads the policy values this host has before any policy applies (the scope `config.json`, the project `.kander-config.json`, and the defaults) as revision 1. It shows the values and asks unless `--yes` is given.
- `policy set` reads the current policy, changes the one value, and writes the whole policy back with the revision it read (compare-and-swap). Keys of the policy that this version does not know are written back unchanged. A refused write is never retried.
- A policy write sends the Git `user.name` of the current directory as the submitter; an embedding Attribution hook replaces it. The server appends one audit line per write: epoch, revision, time, submitter, client ID, idempotency key, old values, and new values.
- Once the policy has a revision above 0, every command that opens the project uses its values instead of the same keys of `config.json` and `.kander-config.json`; see `snippets/commands/config.md` for how `kander config` shows this.

## Output

- `list`: name, ID, repository, creation time, and board path of every project. With `--json`: `projects`, an array of project objects. `board_path` is a path on the server host. Projects the server could not open are missing from its answer; the `--data` form lists every registered project, without `policy`.
- `show`: name, ID, full repository binding (origin URL, local identity, or unbound), board path when reported, and the policy. With `--json`: the project object (`id`, `name`, `remote` when bound, `created_at`, `board_path` when reported, `policy`). When the configured ID now has another name, the current project is shown with a `project_renamed` remark.
- `rename`: the old and new name and the ID. With `--json`: `project_id`, `old_name`, `new_name`, `server_url`, `unchanged` (the server already had the name), and `local_synced` (false when no local file is bound to this project). `project_rename`, `project_rename_followup`, and `project_rename_directory_skipped` are remarks.
- `rebind`: the project and its repository binding. With `--json`: `project_id`, `project_name`, `server_url`, `old_remote`, `remote`, `binding` (`origin` or `local`), `unchanged`, and `registration` (`root` and `replaced`, or `skipped` with the reason; omitted when no registration was requested). `binding_change`, `binding_sync_missing`, and `binding_sync_unchecked` are remarks.
- `set-server`: the project, ID, and old/new server URLs (or unchanged notice). With `--json`: `project_id`, `project_name`, `old_server_url`, `new_server_url`, `project_root`, `overlay_path`, `unchanged`, `old_server_status` (`same_server`, `readable`, or `offline`), `continuity_proof` (`created_at`, `policy_epoch`, or `created_at+policy_epoch`, omitted for `same_server`), `policy_synced`, `host_updated`, and `overlay_updated`. `project_set_server` and `host_registration_check_failed` are remarks.
- `policy show`: the revision and epoch, the last submitter and time, and one `<path> = <value>` line per value; a project without a policy prints that it has none. With `--json`: the policy object of `GET /api/v1/projects/{project}/policy`: `revision`, and when it is above 0 also `epoch`, `values`, `updated_at`, and `updated_by`.
- `policy init` and `policy set`: the new revision and epoch. With `--json`: the policy object the write produced.
- A key of the policy this version does not know is a `project_policy_ignored` remark. A failed cache write is a `project_policy_cache_failed` remark and does not fail the command.

## Rejections

- An unknown subcommand, a wrong number of arguments, an unknown option, an invalid name, `--data` with `--server`, an empty `--data`, `--remote` with `--local`, a `--remote` that is not one credential-free Git remote, an invalid `set-server` URL (or one containing userinfo, query, or fragment), an invalid `--expect-created-at` timestamp, or a `policy set` key outside the list above is a usage error, exit 2. Invalid `set-server` URLs and timestamps are never echoed in errors, previews, or JSON.
- `rename`, `rebind`, `set-server`, or `policy init` without `--yes` when the call is not from a terminal (including every `--json` call) fails with `interactive_required` (exit 2) before anything is written.
- `set-server` fails with `project_id_required` when `.kander-config.json` lacks a valid persisted `project.id`, `project_old_server_refused` when the old server explicitly refuses the check, `project_mismatch` on ID/name/repository mismatch, `project_evidence_conflict` when `created_at` or policy `epoch` contradicts the target, `project_evidence_missing` when no independent continuity proof is available (telling you to pass `--expect-created-at <RFC3339>` when the old server is offline), `project_registration_conflict` when the target server already registers the project ID to another directory, `project_local_busy` when local executions, integration credentials, or pending handoff/finish records exist on either server, `project_change_drifted` when server identity or local files changed after confirmation, and `project_local_sync_failed` when a local write fails partway through.
- `rename` to a name another project has fails with `project_exists`. A configured old name that no longer matches the project fails with `project_mismatch` and gives the current name.
- `rebind` without `--remote` or `--local` in a checkout without a safe `origin` fails with exit 1. A registration that fails after the server accepted gives `project_local_sync_failed`; run the same command again.
- `policy init` when the policy already has a revision above 0 fails with `policy_already_set`; use `policy set`. `policy set` while the project has no policy fails with `project_policy_unset`; use `policy init`.
- A policy write whose revision is no longer the current one fails with `policy_revision_conflict` (HTTP 409) and changes nothing; read the policy again and repeat the change.
- Policy values the server refuses (a missing value, a key it does not know, a value outside the configuration rules) fail with `invalid_request` (HTTP 400) and change nothing.

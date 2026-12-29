# kander uninstall

## Purpose and users

Removes the global Kander install of this host and stops its local server and background processes; the data directories stay. It unregisters the services of `kander service install`, stops the local server and the worker, removes what Kander wrote for the agents (the Kander load commands earlier releases wrote into the agents' global rules files, the agent rules extensions, and the managed `kander-leader` skill), deletes the rule files and state files of the rules root, and removes the global `kander` binary and its update lock. A new install continues with the kept directories. Used by the user.

## Syntax

```text
kander uninstall [--yes]
```

## Arguments

- `--yes`: skip the confirmation. Required when standard input or standard error is not a terminal.

## Examples

```text
# Uninstall Kander from this host without the confirmation
kander uninstall --yes
```

## Preconditions

- An installed Kander.

## Effects

- Lists everything first: the managed services it unregisters, the processes it stops (the local server and the worker, each with its PID), every rules file it edits or deletes, every extension, skill file, rule file of the rules root, and binary it deletes, the number of rule files, every path it keeps or skips with the reason, the three kept data directories, and the unreleased leases of this host with their impact. On a terminal it then asks y/N (default N); any answer other than `y` changes nothing.
- Leases in use or running agents never refuse the uninstall. Each lease is listed with its project ID, task ID, generation, kind, and agent PID. While Kander is uninstalled these leases are not renewed and the `kander` commands their agents run fail; after a new install, once a worker runs again, the leases nobody took over renew again.
- Unregisters each server or worker service whose definition carries the Kander marker first, as `kander service uninstall` does, so no service manager starts the process again (`snippets/commands/service.md`). A definition without the marker stays.
- Stops the loopback server at the `server.url` of the scope `config.json`, the one the project overlay of the working directory binds, and the one the default server data directory recorded, the same way as `kander server stop`, when its administration key is readable; one whose key cannot be read is skipped and reported. A remote server is never touched.
- Stops the worker that holds `worker.lock` of the client home by writing the stop request `worker.stop` next to the lock, then waits up to 30 seconds for the lock to be free. It signals no process. The worker exits through its normal shutdown and deletes the request; a lock still held after the wait is a failed stop that names the lock file.
- A failed stop is reported and the other steps still run; the exit status is then 1.
- Uses the same legacy cleanup planner as `kander install` and `kander doctor` (`snippets/commands/doctor.md` "Install Steps"): drops every Kander load command from each embedded agent's existing global rules file and `AGENTS.override.md` sibling (whatever entry the command names, keeping other bytes; deleting a file left blank or a `.mdc` rule left with only Kander's `alwaysApply` frontmatter; removing a rules-entry symlink as a link; editing overrides, other symlinked rules files, and files behind a symlinked directory in place), deletes any released pi rules extension, and deletes unmodified managed `kander-leader` skill files, receipts, and empty `kander-leader/` directories. Locally modified copies, pre-existing skills, and user links stay and are reported.
- Deletes the rule files and state files Kander installed below the rules root, including the `kander-global-cleanup.json` marker earlier releases wrote, then the directories left empty. Any other file stays and is reported.
- Removes the empty regular `.kander-update.lock` after deleting the verified global entry. If an update holds the lock, uninstall stops before making changes. Retry after the update finishes.
- Deletes the global entry: the `kander` the installer copied into the global bin directory, after `<path> version` printed a line starting with `kander `. A Homebrew kander (`snippets/commands/install.md` "Homebrew Kander"), also one that is not on `PATH`, is skipped with `brew uninstall <formula>` (`kander` or `kander-beta`, from the resolved Cellar path); a WinGet kander (`snippets/commands/install.md` "WinGet Kander") is skipped with `winget uninstall --id <package ID>`; a Microsoft Store install is skipped with the hint to uninstall it in Windows Settings. On Windows a running entry is renamed to `<name>.old` in its directory and a detached helper deletes it after this command exits; when the helper cannot start, the leftover path is printed. A failed skill removal keeps the binary, so a later run can finish the bundle.
- Never follows a symlink, junction, or other reparse point to delete a file.
- The plan only reads: it reads the scope `config.json` and the project overlay without the cleanup of a normal configuration read, so an empty project overlay stays, and nothing changes before the confirmation.
- Deletes nothing in the configuration directory, the share directory with the client home, and the server data directory, and writes nothing there except `worker.stop`. Never changes `config.json`. Runs no Git command: the project references committed in repositories, the task branches, and the evidence refs stay (run `kander gc` first to reclaim the local ones).

## Output

- The plan on standard output, the y/N prompt on standard error, then one line per change, and last the list of what stays.
- Exit 0 on success, 1 when cancelled or when a step failed, 2 for a usage error or a missing `--yes` without a terminal.
- With `--json` and `--yes`: `mode` (always `global`), `rules_dir`, `items` (array of `action` (`unregister`, `edit`, `remove`, `stop`, `keep`, `skip`), `path` for a file or a service definition, `service` for a service, `process` and `pid` for a process, and `reason`), `leases` (array of `project_id`, `task_id`, `kind`, `generation`, and `agent_pid`), and `failures` (array of messages, empty on success; exit status 1 otherwise). `--json` without `--yes` is refused with `interactive_required` and exit status 2 before anything changes.

## Rejections

- Any argument other than `--yes` is a usage error.

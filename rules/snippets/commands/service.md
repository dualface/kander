# kander service

## Purpose and users

Registers the local Kander background processes with the host's service manager, so they keep running and come back after a reboot or sign-in. Linux uses a systemd user service, macOS a launchd LaunchAgent, direct Windows installs a scheduled task or a per-user login entry, and Microsoft Store (MSIX) installs Windows `StartupTask` (`KanderServicesStartup`) with per-role crash-recovery supervision; a worker that runs as a service stays without leases. Used by the user.

## Syntax

```text
kander service install server [--listen ADDR] [--data DIR] [--ttl D] [--renew D]
kander service install worker
kander service uninstall <server|worker>
kander service status [server|worker]
```

## Arguments

- `server`, `worker`: the service. `status` without one covers both.
- `install`: write the service definition, register it with the service manager, and make sure the service runs. The definition starts the global `kander`: on a host with a Homebrew kander (`snippets/commands/install.md` "Homebrew Kander") its link in the Homebrew bin directory, never the Cellar target, even when another `kander` comes first on `PATH`; otherwise the entry `kander install` copied. A definition that starts another binary is rewritten and its running service restarted, as for any changed definition. The definition starts it with `server start --foreground` and the server options, or with `worker`, and sets `KANDER_MANAGED=1`, plus `KANDER_CLIENT_HOME` when the command runs with it set. It writes no token, `PATH`, or other variable.
- `uninstall`: stop the service and remove its definition.
- `status`: report each service: whether it is installed, the state its service manager reports, the definition, its command line and client home, and the process that runs.
- `--listen`, `--data`, `--ttl`, `--renew`: the options of the server, those of `kander server start`, with the same defaults. `--data` is written as an absolute path.

## Examples

```text
# Run the worker of this host as a service
kander service install worker

# Run the server as a service on another address
kander service install server --listen 127.0.0.1:7979

# Show both services as JSON
kander service status --json

# Remove the server service
kander service uninstall server

# Remove the worker service
kander service uninstall worker
```

## Preconditions

- The global `kander` installed by `kander install`, Homebrew, WinGet, or Microsoft Store (MSIX).
- Linux: a systemd user instance that answers `systemctl --user`. Without one `install` is refused and the automatic start by `kander` commands stays in charge; such a host cannot take starts directed at it. macOS: launchd for the gui domain of the user. Direct Windows installs: Task Scheduler. Microsoft Store (MSIX) installs: packaged Windows identity (`GetCurrentPackageFamilyName`) with `windows.startupTask` enabled or enableable (refused without bypass when disabled by user or group policy).

## Effects

- Linux: `~/.config/systemd/user/kander-server.service` and `kander-worker.service` (below `$XDG_CONFIG_HOME` when it is absolute), enabled for `default.target`, with `Restart=always`; the worker unit has `KillMode=process`, so a stop or restart of the worker leaves the agents and terminal servers it started running. When linger is off for the user, `install` succeeds and prints the `loginctl enable-linger <user>` hint: without linger the service starts at the first login and stops at the last logout. It never enables linger.
- macOS: `~/Library/LaunchAgents/io.github.dualface.kander.server.plist` and `io.github.dualface.kander.worker.plist`, loaded into the `gui/<uid>` domain, with `RunAtLoad`, `KeepAlive`, and `AbandonProcessGroup`.
- Windows (direct install): the tasks `\kander-server` and `\kander-worker`, registered from an XML definition: started at the logon of the user, so a service runs only after the user logged in; restarted on failure every minute; no execution time limit. The task invokes Kander's internal service runner directly through `conhost.exe --headless`, which sets the variables and opens the log in shared append mode. Kander stops a task's process through the stop request of the worker or the authenticated stop of the server, never through `schtasks /End`.
- On direct Windows installs, if creating a scheduled task fails and a query confirms the task is absent, Kander registers the role in the current user's `Software\Microsoft\Windows\CurrentVersion\Run` key. The `windows-run` manager starts a detached process immediately and at sign-in. The worker stays available for start orders. There is no automatic crash restart in this mode. Reinstalling updates the same login entry. If registration fails, Kander leaves the previous process running. A restart checks the registered executable before stopping the process. If someone deletes the Run value, use `kander service uninstall <role>` to remove the remaining Kander definition before installing the role again.
- Windows (Microsoft Store / MSIX): per-package private configuration `%USERPROFILE%\.local\share\kander\msix-services\<package-family-name>\services.json` (manager `msix`) paired with the package's default-disabled `windows.startupTask` (`KanderServicesStartup`). `install` enables the selected role (`server` and/or `worker`), enables the shared `StartupTask` when not blocked by user or group policy, stops any detached process for that role/home (never stopping foreign-managed instances), and starts a per-role crash-recovery supervisor (exponential backoff 1s to 30s, stopping after 5 consecutive failures without 60s stable uptime) that tags children with `KANDER_MANAGED=1` and `KANDER_MSIX_OWNER=<package-family-name>` and reconstructs execution solely from the current package's `kander.exe` across Store version updates. `uninstall` removes only the selected role, stops its supervisor and managed child cleanly without late restarts (including during backoff), and disables `StartupTask` only when no role remains enabled. `kander install`, Store upgrades, and `kander doctor` never enable MSIX services automatically; `kander server stop` stops the running instance and backoff supervisor without canceling sign-in intent, and never re-enables a user- or policy-disabled `StartupTask`.
- The output goes to the logs of a background start: `<data>/server.log` and `<client home>/worker.log`.
- Every definition carries the Kander marker. `install` and `uninstall` refuse a definition without it at the same location and leave it unchanged.
- `install` first stops a server or worker that `kander` had started in the background: the server with the authenticated stop of `kander server stop`, the worker with the stop request `worker.stop`, waiting up to 30 seconds for `worker.lock` to be free. A server counts when it answers at the new listen address, or at the address the server of the new data directory recorded and serves that directory. The leases and files of the client home stay. A definition that did not change is not rewritten, and a running service is left alone, whatever version it runs (`kander install` and `kander doctor` stop a process of an older or development version before they call this install; `snippets/commands/doctor.md` "Install Steps"); a changed one is rewritten and the service restarts, also when its process still runs at the listen address or for the client home of the definition it replaces. `install` waits up to 20 seconds until the worker holds its lock; for the server, it waits until ready without a fixed total timeout, showing startup progress on stderr outside `--json`.
- While the server service of the client home of this process is installed, `kander server start`, `stop`, and `restart` and the automatic start of the server go through the service manager; so does the automatic start of the worker while the worker service of the client home is installed. Both client homes unset count as the same home. `kander server start --foreground` and a process that runs with `KANDER_MANAGED=1` never do.
- A managed worker on Linux and macOS whose binary was replaced exits after it released its lock, and the service manager starts the new binary. On Windows it hands over as a background worker does, and its successor stays managed.
- `uninstall` stops the service and removes its definition; on direct Windows installs it removes the task or the owned login entry and stops the process of the service through the Kander protocol; on Microsoft Store installs it removes the role from `services.json`, stops its supervisor and managed child, and disables `StartupTask` once no role remains. `kander uninstall` unregisters matching services first (without touching direct-install tasks or other client homes on MSIX).

## Output

- Text: one line per change, the command line of the definition, and for `status` each service with its details and warnings: an executable that does not exist, one that is not the global `kander`, a running process the service manager did not start, a definition Kander did not write. For a running worker whose `worker.json` records its environment, a detail line names where the base environment of the external commands it runs came from (`login_shell`, `user_registry`, `scan_path`, or `inherited`), the time of the last successful resolution of the user environment, and the time of the last attempt; while the first resolution at startup runs, the line only says that the user environment is being resolved, without a warning. A worker that did not get the user environment (`scan_path` or `inherited`) adds a warning with the reason of the last failure; for `inherited` it says that the worker switches to the scanned `PATH` once the host scan is written. A worker whose last refresh failed while it keeps an earlier user environment adds a warning naming the time of that environment and the reason. A worker older than these fields shows none of them.
- With `--json`, `install` prints `service`, `manager` (`systemd`, `launchd`, `schtasks`, `windows-run`, or `msix`), `location`, `executable`, `args`, `client_home`, `changed`, `stopped`, `restarted`, and `linger` (`yes`, `no`, or `unknown` on systemd); on MSIX it also prints `startup_task_id`, `startup_state`, and `login_start_allowed`. `uninstall` prints `service`, `location`, and `removed`. `status` prints `services`: per service `service`, `manager`, `location`, `installed`, `foreign`, `executable`, `args`, `client_home`, `state`, `running`, `pid`, `managed`, `missing_executable`, and `warnings`, and for a running worker that records them `env_source`, `env_resolved_at`, `env_attempted_at` (absent while the first resolution runs), and `env_error` (the one-line reason of the last failure), each absent when empty; on MSIX `status` also prints `startup_task_id`, `startup_state`, `login_start_allowed`, and when applicable `startup_blocked_reason`, `startup_error`, `config_error`, `supervisor_running`, `supervisor_phase`, `consecutive_failures`, `total_restarts`, and `last_error`, distinguishing installation intent (`installed`), Windows startup disabled state, and current process state even when not installed.
- Exit 0 on success, 1 on a failure, 2 for a usage error. A definition without the Kander marker fails with the code `service_foreign_definition`. On MSIX, a startup task blocked by Windows fails with `service_startup_disabled_by_user`, `service_startup_disabled_by_policy`, or `service_startup_enforced_by_policy`.

## Rejections

- A missing or unknown service name, or a second one, is a usage error.
- `--listen`, `--data`, `--ttl`, or `--renew` with `install worker` is an unknown option, and a lease renewal not shorter than its TTL is a usage error.

# Processes, files and Windows verification

## `internal/process`

Agent CLI resolution, Windows package identity detection (`Packaged`, `PackageFamilyName`, `PackageFullName`), the private MSIX exchange directory for files shared with external agents, Git and terminals (`PackagedAgentDir`, `CreateChildTempDir`), the base environment provider (`base_env.go`: `SetBaseEnvironment`, which only the worker calls, `OnLookPathMiss`, the callback of a lookup that found nothing, which only the worker registers, and `Environ`/`Getenv`/`LookPath`, which every runner and lookup of terminal CLIs and `git` uses and which fall back to the process environment when none is set) and the one exclusion table of session and project variables with the kept sets of managed and unmanaged workers (`env_filter.go`), UTF-8 task files, argv/env invocation construction, declarative output parsing and placeholder expansion, Linux process incarnation/open-file observation (explicitly unsupported elsewhere), the default non-interactive command constructors (`Command`/`CommandContext`, hiding console windows on Windows via `HideWindow: true` and `CREATE_NO_WINDOW`, plus `CommandNoConsole`, which sets only `CREATE_NO_WINDOW` with `HideWindow: false` for terminal tool launchers, enforced across Windows production packages by `command_guard_test.go`), the non-interactive and deterministic Git child-process environment builders (`NonInteractiveGitEnv` for pure-env suppression of Git/GCM/OpenSSH prompts without modifying Git config, reused by `GitDeterministicEnv`), the detached child setup shared by the worker and server (`Detach` uses `CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP` on Windows so detached daemons and their descendants inherit a hidden console; `DaemonEnvironment` drops the execution variables, `KANDER_START_ORDER`, and `KANDER_MANAGED`; `Managed` reads the managed mode a service definition sets), and kernel process facts for the process identity of foreground and console (Linux, macOS, Windows; `unprobeable` elsewhere).

## `internal/fs`

POSIX no-follow and Windows handle/reparse/DACL/shared and exclusive locks, including no-follow file and empty-directory removal, and read and write opens that share write access with other handles (`OpenSharedRegularFileIfExists`, `OpenSharedWritableRegularFile`), and `WriteTextAtomicPrivate`, whose replacement is 0600 (POSIX `fchmod` before the rename) or gets the private DACL (Windows) on every write.

## Windows Host

These host requirements apply to maintainers and their agents. External contributors can report results from their own Windows environment. Identify the OS and leave any outstanding maintainer checks explicitly pending.

- Windows builds, tests, signing, packaging (MSIX), install verification (WinGet, MSIX sideload), and reproductions of Windows-only failures run on the Windows host `lab5700`, reached with `ssh lab5700`. Its login shell is PowerShell 7: write remote commands in PowerShell syntax, where `&` starts a background job instead of chaining commands. A cross-compiled build or `GOOS=windows go vet` on another machine is not a Windows run; the Windows jobs of `release-gate.yml` remain separate CI evidence.
- When `lab5700` is unreachable or lacks a needed tool, report the actual error and leave the item unverified; never substitute another machine or report a result that did not run there.

## Windows Handles / Reparse / DACL

Go runtime writes of configuration, board migration, the review runtime, Git exclude, and the binaries and rules extracted by the installer go through `internal/fs`.

- Reject symlinks, junctions, and other reparse points component by component from the volume/UNC anchor.
- Config reads/writes neither check nor automatically tighten permissions: POSIX saves keep the existing file mode and new files and directories follow the umask; on Windows new files and directories inherit the parent directory's ACL.
- Other private objects managed by `internal/fs` get a protected DACL exclusive to the current user at the moment of creation; never publish with an inherited ACL first and tighten later. The one later addition is the read-only entry the review runtime grants to built-in Windows sandbox groups listed in `internal/config/agent_registry.go` (`ReviewWindowsReadGroups`, naming `CodexSandboxUsers` for Codex; `review_windows_read_groups` is rejected in JSON agent definitions); see [Review runtime isolation](../review-runtime-isolation.md#runtime-directory-contract).
- Blocking exclusive locks use `LockFileEx`; the POSIX counterpart is `flock`.
- Atomic replacement in `internal/fs` is relative to a pinned parent handle; any secure-backend failure errors out explicitly and never silently falls back to plain path APIs.

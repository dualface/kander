# Windows Microsoft Store (MSIX)

This page covers the Microsoft Store distribution of kander: the MSIX package, how it is built, how a Store install behaves, how to sideload and verify a test build, and what a Store submission needs. A successful build does not mean the package passed Store certification; the unverified items are listed at the end.

The approach follows the QuickTUI server Store package: an MSIX bundle for x64 and arm64, a full-trust desktop app, an execution alias as the CLI entry, an unsigned upload that the Store re-signs, and a separately marked sideload test build. Unlike QuickTUI, kander builds the bundle on a GitHub Actions Windows runner instead of a remote build VM.

## Terms

- **Store install**: a kander process with MSIX package identity, installed from Microsoft Store and started through the execution alias or the Start menu. `install.Packaged()` detects it with `GetCurrentPackageFullName`.
- **Package identity values**: the three public values on Partner Center > Product > Product management > Product identity: `Package/Identity/Name`, `Package/Identity/Publisher` (`CN=...`), and `Package/Properties/PublisherDisplayName`. They are not credentials.
- **Store upload bundle**: an unsigned `.msixbundle` built with the package identity values, for upload to Partner Center.
- **Sideload test bundle**: a `.msixbundle` built with the fixed test identity (`Kander.LocalTest`, `CN=Kander MSIX Local Test`) and signed with a throwaway self-signed certificate. Its name ends in `-localtest`; the Store rejects it.

## Package

- Manifest template: `packaging/msix/AppxManifest.xml.in`. A full-trust desktop app (`runFullTrust`), `TargetDeviceFamily Windows.Desktop` MinVersion `10.0.19041.0`, one package per architecture combined into one bundle.
- Both x64 and arm64 manifests declare a default-disabled `desktop:Extension` (`Category="windows.startupTask"`, `TaskId="KanderServicesStartup"`, `Enabled="false"`, `Executable="kander.exe"`, `EntryPoint="Windows.FullTrustApplication"`, `uap10:Parameters="service msix-startup"`) without adding any restricted capabilities or raising `MinVersion`.
- The package carries only `kander.exe` and the tile icons. It does not bundle or install any agent CLI or terminal backend.
- The execution alias (`kander.exe` in Store builds; `kander-localtest.exe` by default for `-TestIdentity` sideload builds so test packages do not collide with `dualface.Kander`) lives in `%LOCALAPPDATA%\Microsoft\WindowsApps\`, which Windows keeps on PATH. The package directory `C:\Program Files\WindowsApps\<full name>` is read-only and changes with every version.
- A Start menu launch opens the terminal kanban, like a bare `kander`.
- The manifest requests only `runFullTrust`. It leaves Windows file and registry write virtualization at their defaults. The worker monitors environment changes without writing registry keys.
- Packaged processes share files with external programs under `%USERPROFILE%\.local\share\kander\agent-tmp`, outside AppData. The directory contains launch prompts, private review runtimes, collaboration requests, and temporary workspaces for Git probes, review statistics and terminal checks. Kander rejects reparse points and returns an error if it cannot prepare the directory. It never changes the host's `TEMP` or `TMP`. Other installations keep their normal temporary locations.
- Agent prompts can remain if the agent does not delete them. Removing the Store package does not remove this directory. After all Kander and agent processes have exited, the user can remove it.
- Store and non-Store installs share the user's configuration and rules (`~/.config/kander` and `~/.agents/kander`). The [server](distributed-server.md) owns each project's `project.sqlite` store, which may live on another host.

## Store Install Behavior

All of this applies only while `install.Packaged()` is true; every other install behaves as before.

- Updates belong to the Store. Packaged installs skip Kander's background TUI upgrade reminder check (`install.Packaged()` resolves to `InstallMethodStore`), and `kander update` opens the [Store updates page](https://learn.microsoft.com/en-us/windows/apps/develop/launch/launch-store-app) without downloading or replacing the package.
- No PATH copy. The bare-TUI startup copy question (`install.CheckStartupCopy`) is skipped, and `kander install` does not copy the binary and prints no PATH hint: the execution alias is already on PATH, and a copy outside the package would leave the Store's update channel. Kander has no project install, so the Store package is the only `kander` of such a machine.
- Services are opt-in and never enabled automatically by `kander install`, Store upgrades, or `kander doctor`. Starting Kander again does not reopen setup to register missing services or restart older processes. When not enabled, `kander server start/stop/restart/status` and on-demand worker startup continue to work as detached processes. To enable sign-in startup and crash recovery for `server` and/or `worker`, run `kander service install server` or `kander service install worker`; `kander service status` and `kander doctor` report installation intent, Windows `StartupTask` state (including user/policy disablement), and current process state.
- Uninstall cleans up MSIX-managed startup roles and processes for the current client home (without touching direct-install scheduled tasks or other client homes) and leaves binary removal to Windows Settings. `kander uninstall` cleans managed rules and global references, skips removing the packaged MSIX executable, and prints the hint to uninstall via Windows Settings.

## Build

`packaging/msix/build-msix.ps1` runs under PowerShell 7 on Windows with the Windows 10/11 SDK (`makeappx.exe`; `signtool.exe` for `-TestSign`):

```powershell
# Store upload bundle; values from Partner Center > Product identity
$env:KANDER_MSIX_IDENTITY_NAME = '...'
$env:KANDER_MSIX_PUBLISHER = 'CN=...'
$env:KANDER_MSIX_PUBLISHER_DISPLAY_NAME = '...'
pwsh packaging/msix/build-msix.ps1 -Version 1.0.0 -BinDir bin -OutDir out

# Sideload test bundle and its public certificate
pwsh packaging/msix/build-msix.ps1 -Version 1.0.0 -BinDir bin -OutDir out -TestIdentity -TestSign
```

- `-BinDir` holds `amd64\kander.exe` and `arm64\kander.exe`, built with `-ldflags "-X github.com/dualface/kander/v2/internal/version.Version=<X.Y.Z>"`. `-Arches` narrows the architectures (default `amd64 arm64`).
- `-ExecutionAlias` defaults to `kander.exe` for Store builds (other values are rejected without `-TestIdentity`) and `kander-localtest.exe` when `-TestIdentity` is set.
- Without `-TestIdentity`, a missing package identity value fails the build; there are no defaults.
- Version mapping: kander `X.Y.Z` becomes MSIX `X.Y.Z.0`. The Store requires revision 0, every part at most 65535, and a first part above 0; customers receive an update only when its version is higher than the one they have. A Store build therefore rejects a kander version whose first part is 0 (every `0.Y.Z` release); a sideload test bundle may keep it. Prerelease versions (with `-`) are rejected.
- `-ValidateOnly` checks the version and identity, prints the MSIX version, and builds nothing; the workflow uses it to check these rules on every run.
- The script lists the bundle entries and fails when an architecture is missing. With `-TestSign` it signs with a fresh self-signed certificate whose subject is the test publisher, exports the public `kander-msix-test.cer`, and deletes the certificate and its private key from the user store. Store uploads stay unsigned.
- The output directory also gets `SHA256SUMS`.
- Tile icons in `packaging/msix/Assets/` are exported from the logo `docs/images/kander-icon.svg`:

  ```sh
  rsvg-convert -w 44 -h 44 docs/images/kander-icon.svg -o packaging/msix/Assets/Square44x44Logo.png
  rsvg-convert -w 150 -h 150 docs/images/kander-icon.svg -o packaging/msix/Assets/Square150x150Logo.png
  rsvg-convert -w 50 -h 50 docs/images/kander-icon.svg -o packaging/msix/Assets/StoreLogo.png
  ```

### CI

`.github/workflows/msix.yml` runs the script on `windows-latest`:

| Trigger | Identity | Output |
| --- | --- | --- |
| push touching `packaging/msix/` or the workflow | test, signed | run artifact, version `0.0.1` |
| `workflow_dispatch` (ref, version, test_identity) | test or Store | run artifact |
| called by Release published for a stable `vX.Y.Z` tag | Store | attached to that GitHub Release |

- The Store identity comes from the repository variables `KANDER_MSIX_IDENTITY_NAME`, `KANDER_MSIX_PUBLISHER`, and `KANDER_MSIX_PUBLISHER_DISPLAY_NAME` (Settings > Secrets and variables > Actions > Variables; they are public values, not secrets).
- When Release published calls the workflow while a variable is unset, the job emits a notice and builds nothing; the release is already published and stays unchanged. A manual Store build with unset variables fails.
- `release-published.yml` runs when a GitHub Release is published. It calls the workflow only for tags without `-` and grants it `contents: write`, which attaching the bundle needs. Pushing a tag alone builds no bundle.
- GitHub offers `workflow_dispatch` only for workflow files on the default branch (`main`), so manual runs need a release that contains this file.

## Getting the First Store Upload Bundle

1. In Partner Center, create a product of type **MSIX or PWA app** (not "EXE or MSI app") and reserve the name Kander.
2. Copy the three package identity values from the product's identity page and store them as the repository variables above, for example `gh variable set KANDER_MSIX_IDENTITY_NAME --repo dualface/kander --body '...'`.
3. Release a stable `v2.Y.Z` version through the [normal release order](development/releases.md#release-order). After the GitHub Release is published, the Release published workflow validates the tag in its `resolve` job (rejecting non-`v2.*` tags such as `0.Y.Z` before `msix` runs, and skipping `msix` for any prerelease tag containing `-`) and attaches `kander_<2.Y.Z>.0.msixbundle` to the GitHub Release. Running `build-msix.ps1` or `msix.yml` `workflow_dispatch` directly for a non-test Store bundle still enforces a first version part of at least 1 (rejecting `0.Y.Z`).
4. After a release that contains `msix.yml`, `workflow_dispatch` with `test_identity` off can rebuild the Store bundle for an existing tag as a run artifact, for example after the variables were set too late.
5. Upload the bundle in a new submission and fill in the submission materials below. The first submission is manual.

## Sideload Verification

Run on a full Windows 10 2004+ or Windows 11 machine in an interactive session (installing over SSH fails with 0x80070005). The Windows Firewall service must run, or installation fails with 0x80073D0A. Trust the test certificate in both stores on the test machine only and remove it afterwards:

```powershell
# Administrator PowerShell, test machine only
Import-Certificate -FilePath .\kander-msix-test.cer -CertStoreLocation Cert:\LocalMachine\TrustedPeople
Import-Certificate -FilePath .\kander-msix-test.cer -CertStoreLocation Cert:\LocalMachine\Root
Add-AppxPackage -Path .\kander_<version>-localtest.msixbundle
```

Record each result:

1. `kander version` through the alias prints the build version; `(Get-Process kander).Path` is under `WindowsApps`.
2. The Start menu entry opens the board in a terminal window.
3. Bare `kander` shows no PATH copy question.
4. `kander install` (global) copies no binary and prints no PATH hint.
5. `kander start` on a test card. Check that the agent outside the package reads the task file under `%USERPROFILE%\.local\share\kander\agent-tmp`.
6. `kander review` on a test card: the reviewer starts, finishes, and its processes are collected.
7. A herdr or other container launcher started from the packaged kander works and keeps running after kander exits.
8. Uninstall through PowerShell (`Remove-AppxPackage`) and through Settings > Apps; the alias disappears.
9. WACK: `appcert.exe test -appxpackagepath <bundle> -reportoutputpath report.xml`.

## Submission Materials

- Description: what kander does and that it drives AI coding agent CLIs the user installs separately (policy 10.2.4 dependency disclosure).
- Privacy policy URL (policy 10.5.1).
- Justify the single restricted capability `runFullTrust` within 500 characters. Kander is a desktop CLI that runs Git, terminal processes and user-installed coding agents.
- Certification notes (policy 10.3.2): how a reviewer runs `kander` from a terminal and opens the board.
- Store logo: 1:1 box art 1080x1080 or 2160x2160 PNG, exported from the same SVG, for example `rsvg-convert -w 2160 -h 2160 docs/images/kander-icon.svg -o kander-store-2160.png`.
- Screenshots: PNG, at least 1366x768, up to 10, showing the board in a Windows terminal.

## Unverified Items and Risks

- Not verified by the build: interactive sideload installation and the execution alias; agents outside the package reading task files with default write virtualization; `kander review` inside the package, whose Windows launcher uses a job object and `CREATE_NEW_PROCESS_GROUP` (the QuickTUI package notes that process-group flags change console and shutdown behavior); terminal backends such as herdr started by a packaged process; uninstall paths; WACK; Smart App Control; Store certification.
- Updates pushed by the Store (rather than a sideload `Add-AppxPackage`) are untested.
- Child processes inherit package identity only when their executable is inside the package. Agent CLIs and terminal backends run outside it, as in a direct install.

## References (checked 2026-10-29)

- [MSIX package requirements and Store re-signing](https://learn.microsoft.com/en-us/windows/apps/publish/publish-your-app/msix/app-package-requirements)
- [Store policies](https://learn.microsoft.com/en-us/windows/apps/publish/store-policies)
- [Desktop extensions (execution alias)](https://learn.microsoft.com/en-us/windows/apps/desktop/modernize/desktop-to-uwp-extensions)
- [Behind the scenes of packaged desktop apps (file system and registry virtualization)](https://learn.microsoft.com/en-us/windows/msix/desktop/desktop-to-uwp-behind-the-scenes)
- [Flexible virtualization and the desktop6 virtualization elements](https://learn.microsoft.com/en-us/windows/msix/desktop/flexible-virtualization)
- [Product identity](https://learn.microsoft.com/en-us/windows/apps/publish/view-app-identity-details)
- [Signing a package with a test certificate](https://learn.microsoft.com/en-us/windows/msix/package/create-certificate-package-signing)
- [Windows App Certification Kit](https://learn.microsoft.com/en-us/windows/uwp/debug-test-perf/windows-app-certification-kit)

## v2 service component

The v2 bundle contains only `kander.exe` for both architectures. One application and one execution alias expose client commands and `kander server`. The Store owns replacement; packaged processes refuse self-copy, skip Kander's TUI upgrade reminder check, and never self-update. `kander server start` can detach a background process, with authenticated loopback HTTP stop and logs in the private data directory.

### MSIX Startup Runtime and Service Commands

The package declares a single shared default-disabled `windows.startupTask` (`TaskId="KanderServicesStartup"`) targeting hidden internal entry `kander service msix-startup` (with `Windows.ApplicationModel.AppInstance.GetActivatedEventArgs()` fallback on bare packaged `kander.exe`). The backend in `internal/svcinstall` (`MSIXManager`, `msixPlatform`) and `internal/servicecmd` (`Install`/`Uninstall`/`Inspect`, `NewMSIXManager`, hidden `service msix-startup` and `service msix-supervise`) manages:

- Per-`PackageFamilyName` private state under `%USERPROFILE%\.local\share\kander\msix-services\<package-family-name>\` (outside `%LOCALAPPDATA%` virtualization, protected DACL, reparse-point checks, exclusive `services.lock` and per-role `install-<role>.lock`, atomic private JSON writes).
- Independent `server` and `worker` role registrations (four combinations: none, server only, worker only, both) managed via `kander service install server|worker`, `kander service uninstall server|worker`, `kander service status [server|worker]`, `kander doctor`, and `kander uninstall`. The shared Windows `StartupTask` is enabled when at least one role is registered and disabled only when both are removed, honoring `DisabledByUser`, `DisabledByPolicy`, and `EnabledByPolicy` without attempting programmatic override.
- Strict Schema 1 `services.json` storing only typed service parameters (`data_dir`, `listen`, `ttl`, `renew`, `client_home`, `log_path`) with no executable path, arbitrary command arguments, tokens, or environment snapshots. Execution specs are reconstructed solely from the current package's `kander.exe`, allowing parameters and sign-in intent to carry across Store version updates without re-installing services. Corrupt files, unknown fields, or unknown roles are rejected.
- Per-role detached supervisors (`supervisor-<role>.lock`, `supervisor-<role>.json`, sequence-fenced `control-<role>.json`, `startup.log`) tagging supervised children with `KANDER_MANAGED=1` and `KANDER_MSIX_OWNER=<package-family-name>` (recorded as `msix_owner` in `server-listen.json` and `worker.json` and stripped from non-MSIX `service run` and child agent/hook environments), enforcing a single managed instance per role (including across concurrent installs), switching over detached processes for the claimed home while isolating foreign-managed instances (including direct-install `service run` services or servers on a different data directory), checking control/store state every 500ms while a child runs steadily (keeping 50ms polling during backoff and stop waits), recovering unexpected child crashes with bounded exponential backoff (1s to 30s, stopping after 5 consecutive failures without 60s stable uptime), and never restarting on normal exit, same-package managed handover, or active stop/remove (including stop/remove during backoff).
- Client routing through `svcinstall.ManagedFor` / `ManagedForHome` honors `KANDER_CLIENT_HOME` isolation: while a role is installed for the current client home, `kander server start/stop/restart`, automatic TUI v1 board import (`RunAuto`, when the listen address matches and no project overlay overrides `server.url`, aborting without falling back to the default data directory on start failure, timeout, or listen conflict), and on-demand `EnsureWorker` route through `MSIXManager` (`StartRole`/`StopRole`) without re-enabling a disabled `StartupTask` or canceling sign-in intent on `server stop`. Uninstalled roles or other `KANDER_CLIENT_HOME` directories fall back to detached local execution using the current packaged `kander.exe` without automatically registering MSIX services.

`kander install`, Store upgrades, and `kander doctor` keep MSIX services opt-in and never enable them automatically; `kander doctor` reports installed MSIX role status, Windows `StartupTask` disablement, and supervisor errors. `kander uninstall` unregisters and stops MSIX services matching the current client home without touching direct-install scheduled tasks or other client homes, leaving app package removal to Windows Settings. Prerelease tags (`alpha`, `beta`, `rc` — any tag containing `-`) skip MSIX, preserving the stable channel.

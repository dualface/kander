# Rules packages

Kander can update the workflow rules under `~/.agents/kander/` from a rules package without replacing the `kander` binary. When an applicable, newer rules package is active, `kander doctor` and version refresh keep it instead of overwriting it with the embedded rules, `kander help` compares installed contracts against the package hashes, and `kander uninstall` cleans it up.

## Versioning and applicability

A rules package bundles the complete set of workflow rules for a released Kander version plus subsequent rules-only updates.

- **`rules_version`**: released Kander version (no leading `v`, non-development version).
- **`revision`**: integer starting at `1` for packages of the same `rules_version`.
- **`min_kander_version`**: minimum running Kander version compatible with the package.
- **Display and filename form**: `<rules_version>-r<revision>` (for example `2.1.0-r1`). Never pass this display string to `version.Compare`, which treats `-r1` as a prerelease below `<rules_version>`.
- **Embedded rules**: the rules compiled into the running binary are equivalent to `rules_version = running` and `revision = 0`.
- **Development builds**: builds where `version.IsDev` is true, the version cannot be parsed, or the version carries a `-N-g<hex>` git-describe suffix. Development builds always use embedded rules.

`rulespack.Applicable(runningVersion, rulesVersion, revision, minKanderVersion)` returns `true` if and only if all four conditions hold:

1. `runningVersion` is not a development build.
2. `version.Compare(rulesVersion, runningVersion) >= 0`.
3. `version.Compare(runningVersion, minKanderVersion) >= 0`.
4. The package is newer than embedded rules: `version.Compare(rulesVersion, runningVersion) > 0`, or `rulesVersion` equals `runningVersion` and `revision >= 1`.

Two rules packages are ordered by `rules_version` first and `revision` second (`rulespack.CompareVersions`).

### Online rules update eligibility

`install.SupportsOnlineRulesUpdate()` reports whether the current process supports online rules updates and why not when disabled:

- **Unsupported**: development builds, embedding hosts with any `Options.Install` control enabled (`IgnoreHomebrewKander`, `NoServer`, `NoWorkerService`), and Microsoft Store (MSIX) installations.
- **Supported**: direct, Homebrew, WinGet, and unrestricted embedding installations running a release version.

## Archive format and validation

`internal/rulespack` depends only on the standard library and `internal/version`.

- **Asset name**: `kander-rules-<rules_version>-r<revision>.tar.gz` (`rulespack.AssetName` / `rulespack.ParseAssetName`).
- **Archive entries**: regular files only (`tar.TypeReg`). The first entry must be `manifest.json`; every remaining entry must be `rules/<name>` where `<name>` matches the relative slash-separated form of `rules.Names()`.
- **`manifest.json`**:
  - `schema`: integer `1`
  - `rules_version`, `revision`, `min_kander_version`
  - `created_at`: RFC 3339 timestamp
  - `base_commit`: commit of the base release tag
  - `source_commits`: `main` commits applied in order
  - `changelog`: English Markdown summary
  - `files`: map of rule file names to lowercase hexadecimal SHA-256 digests
- **Deterministic packing**: `rulespack.Pack` sorts entries, normalizes gzip and tar headers (zero timestamps, fixed mode), and writes deterministic JSON so identical inputs produce byte-for-byte identical archives.
- **Integrity and strict validation**: Rules packages are not cryptographically signed; callers pass the expected archive SHA-256 (from the GitHub Release asset digest or server offer) to `rulespack.Parse` or `rulespack.Read`. Parsing rejects:
  - archive SHA-256 mismatch (`rulespack.ErrDigestMismatch`)
  - unsupported `schema` (anything other than `1`)
  - file hash mismatches with `manifest.json`
  - missing or unlisted files between `manifest.json` and the archive
  - invalid rule filenames (absolute paths, `..`, backslashes, drive prefixes, NUL bytes, non-`.md`, duplicate or case-colliding names)
  - non-regular tar entries (directories, symlinks, hardlinks, devices) or `manifest.json` not first
  - limit violations (`rulespack.ErrOversized`): archive > 8 MiB, total unpacked > 32 MiB, single file > 2 MiB, or file count > 1000

## Local state and active source

Three metadata files live inside `~/.agents/kander/`:

- `kander-rules-version.json`: written only when a rules package is installed. Holds `schema`, `rules_version`, `revision`, `min_kander_version`, `package_sha256`, and `files` (same rule-name to SHA-256 map as `manifest.json`). Embedded rules do not write a version file.
- `kander-rules-state.json`: tracks `kander_version` (last syncing Kander binary version), `source` (`"package"` while installed or mid-install), `files` (installed file hashes), and `pending` (hashes being written during an in-progress package install).
- `kander-rules.lock`: host-level exclusive lock shared by package installation, `kander doctor`, and version refresh. Contenders that cannot acquire the lock within 5 seconds fail with `install.ErrRulesBusy` without writing files.

`install.ActiveRulesSource` (backed by `rulespack.ActiveVersionFile`) classifies the rules directory as `RulesSourcePackage` only when all of the following hold:

1. `kander-rules-version.json` exists, parses as valid JSON, and passes schema and field validation.
2. Its version fields satisfy `rulespack.Applicable` for the running binary.
3. `kander-rules-state.json` exists, has no non-empty `pending` map, and its `files` map equals `kander-rules-version.json`'s `files` map exactly.

Otherwise the active source is `RulesSourceEmbedded`. Invalid JSON, missing fields, hash mismatches, or an older Kander overwriting rules and `kander-rules-state.json` are treated the same as having no version file.

## Installation and recovery

`install.InstallRulesPackage(ctx, paths, pkg)` rejects packages before writing any rule or metadata file with distinguishable sentinel errors:

- `install.ErrRulesBusy`: rules lock held for more than 5 seconds
- `install.ErrRulesPackageNotApplicable`: package is not applicable to the running version
- `install.ErrRulesPackageMissingFiles`: package omits one or more files in the running binary's `rules.Names()`
- `install.ErrRulesStateNewerKander`: `kander-rules-state.json` records a `kander_version` newer than the running binary
- `install.ErrRulesPackageOlder`: package is older than the currently active rules package
- `install.ErrRulesPackageAlreadyCurrent`: same version and revision as the active package and all files on disk match its hashes (if any file is missing or modified, reinstalling the same package is allowed)

### Write order and crash recovery

1. Acquire `kander-rules.lock` and validate applicability, required files, state `kander_version`, active version, and destination paths.
2. Remove any existing `kander-rules-version.json`.
3. Record target hashes in `kander-rules-state.json`'s `pending` field (with `source: "package"`).
4. For each file in the package, back up locally modified files (`<name>.backup-<timestamp>`) before replacing them, then write each changed or missing file atomically.
5. Delete unmodified obsolete files no longer present in the package (preserving user-edited obsolete files).
6. Write final `kander-rules-state.json` (`kander_version = running`, `source: "package"`, `files = package files`, clearing `pending`).
7. Write `kander-rules-version.json` atomically last.

Because `kander-rules-version.json` is removed first and written last, any interruption or write failure before step 7 leaves no version file on disk. On the next `kander doctor` or version refresh, Kander falls back to embedded rules, treats hashes matching either `files` or `pending` as Kander-written (so no spurious backups are created for Kander-written files), restores all embedded rules, and deletes unmodified package-only files.

## Doctor, version refresh, help, and uninstall

- **`kander doctor` and version refresh**:
  - When `ActiveRulesSource` is `RulesSourcePackage`: leaves all rule files untouched, records `kander_version` in `kander-rules-state.json` if needed, displays the active rules version (e.g. `2.1.0-r1`) in `doctor`, and reports any missing or locally modified rule files with a prompt to run `kander update`.
  - When `ActiveRulesSource` is `RulesSourceEmbedded` (for example after upgrading above `rules_version`, downgrading below `min_kander_version`, or after an older Kander overwrote `kander-rules-state.json`): removes `kander-rules-version.json`, restores embedded rules, removes unmodified package-only files, and records `kander_version`.
- **`kander help <command>`**: help text still comes from the binary. When a rules package is active, `notifyContract` compares the installed contract file against `kander-rules-version.json`'s `files` hash so unmodified packaged contracts do not emit `contract_outdated`.
- **`kander uninstall`**: removes `kander-rules-version.json` and `kander-rules.lock`. Files that exist only in a rules package are removed only when their on-disk SHA-256 matches the recorded hash (otherwise kept as user files). Embedded rules keep their existing uninstall behavior.

## Publishing

Rules packages are attached directly to an existing published GitHub Release without rebuilding binaries or triggering the release workflow.

- **Entry point**: `./scripts/release-rules.sh <tag> --notes <file> [--dry-run [--skip-tests]] [--yes]`, backed by the Go helper `scripts/rulespack` (`build`, `verify`, `inspect-release`, `select-commits`, `check-diff`, `validate-tag`), which reuses `internal/rulespack` so the archive format is defined in one place.
- **Eligibility**: Publishing rejects development or invalid tags, missing or draft GitHub Releases, empty `--notes`, and tags whose tree lacks `internal/rulespack` (online rules updates unsupported; `--dry-run` warns and still builds for local inspection).
- **Commit selection and isolation**:
  - Selects non-merge commits in `<tag>..origin/main` whose changed paths are all Markdown (`.md`/`.markdown`) and include at least one file under `rules/`, in apply order. Other commits touching `rules/` are listed as skipped.
  - Applies only the `rules/` diff of each selected commit onto a detached temporary worktree at `<tag>`. Any conflict stops immediately, names the commit and conflicting files, and produces no archive.
  - Verifies that the final diff against `<tag>` touches only regular `.md` files under `rules/`, that every `.md` file embedded by `<tag>` (`go list -json ./rules`) is still embedded, and packs only the temporary worktree's embedded `.md` files (excluding unembedded files such as `rules/snippets/commands/README.md`).
  - Runs `go vet ./...` and `go test -timeout 30m ./...` in the temporary worktree unless `--dry-run --skip-tests` is passed (`--skip-tests` requires `--dry-run`). Always removes the temporary worktree and scratch directory on exit.
- **Revision, confirmation, upload verification, and tags**:
  - Sets `min_kander_version = rules_version` and chooses `revision = max(existing release assets, rules-<tag>-r* tags) + 1` (or `1` when none exist).
  - Prints the package name, SHA-256, selected commits, skipped commits, and changed files and waits for interactive terminal confirmation before uploading (fails without a terminal unless `--yes` is set).
  - After uploading, queries the GitHub Release API for the asset's `digest`, re-downloads the attachment, verifies that the re-downloaded bytes match both the local archive and the API `digest`, and only then pushes annotated tag `rules-<tag>-r<revision>` recording `source_commits` and `package_sha256`.
  - If an earlier run uploaded an asset whose remote `rules-<tag>-r<revision>` tag is missing, rerunning downloads the asset, checks its `digest`, rebuilds from its manifest's `base_commit` and `source_commits`, and pushes the missing tag without advancing the revision when all `files` hashes match (or stops if they differ).
- **Release and build safeguards**:
  - `scripts/release.sh` checks every `rules-v*` tag's `source_commits` before creating a release tag and refuses to tag if any commit is not an ancestor of the release commit.
  - `.github/workflows/` filters `push` triggers (including `msix.yml`) so pushing `rules-*` tags triggers no workflow.
  - `Makefile` and `make-windows.cmd` pass `--match 'v*'` / `--match "v*"` to `git describe` so local version detection never selects `rules-*` tags.

## Server checking, caching, and distribution

`kander server` checks GitHub Releases for rules packages once after startup completes and then every hour (via `internal/rulesource`, restricted to HTTPS requests against GitHub hosts with size and time limits, using `ETag` / `If-None-Match`).

- **Configuration switch**: top-level global boolean `rules_auto_update` in `~/.config/kander/config.json` (default `true`). Changes take effect without restarting the server: when `false`, the server stops checking, `GET /api/v1/rules/offer` returns `enabled: false` and `status: "none"`, and `GET /api/v1/rules/packages/{package}` returns `404 rules_package_unknown`. `rules_auto_update` in a project overlay `.kander-config.json` is ignored without error. `kander doctor` repair and config saves preserve the user's setting.
- **Embedding default**: embedded servers opened via `server.Open` default to `RulesAutoUpdate: false` and make no external GitHub requests unless `server.Options.RulesAutoUpdate` is explicitly set to `true`.
- **Cache layout and validation**: validated archives are stored atomically in `<data>/rules-packages/` and metadata (ETag, release asset catalog, `last_check`, `last_error`, per-host reports, and event emission markers) in `<data>/rules-updates.json`. The checker selects assets from non-draft releases whose `rules_version` is at least the lowest non-development version among registered hosts and the server itself, picking the highest `revision` per `rules_version` and capping at the highest 32 rule versions. Only archives matching the GitHub API `digest` (`sha256:<hex>`) and passing `rulespack.Parse` enter the cache; missing/invalid digests or failed checks are recorded in `last_error` while preserving existing cached packages. On HTTP `304 Not Modified`, previously failed candidate assets are still retried from the saved catalog. On restart, cached files on disk are re-verified against `rules-updates.json` before serving.
- **HTTP routes** (Protocol 19; heartbeat format unchanged):
  - `GET /api/v1/rules/offer?kander_version=<running>`: returns `{enabled, status, package?}` with `status` in `available`, `kander_too_old`, or `none`. Development versions receive `none`; for stable running versions, prerelease rules packages do not trigger `kander_too_old`.
  - `GET /api/v1/rules/packages/{package}`: streams the verified archive bytes (`application/gzip`), or returns `404 rules_package_unknown` when absent from cache or disabled.
  - `POST /api/v1/hosts/rules`: validates and stores the latest update report per `client_id` (`result` in `installed`, `current`, `kander_too_old`, `unsupported_install`, `failed`; `code` in `download_failed`, `package_invalid`, `write_failed` only when `failed`). Preserves `installed` when `current` follows for the same package. Does not require `package` to be in the server's cache.
  - `GET /api/v1/rules/status`: returns `{enabled, last_check, last_error, packages, hosts}`, listing every registered host (with heartbeat `kander_version`, `online`, and optional `report`).
- **`rules.updated` event**: the first time a host reports `installed` for a package, the server writes one project-scoped `rules.updated` event (`kind: rules_changed`, domain `rules`) to each project registered in that host's heartbeat, carrying host name, `rules_version`, `revision`, and `changed_files` (truncated with `changed_files_total` and `changed_files_truncated` to stay within `api.MaxEventDataBytes`). Duplicate reports do not emit again; if a host reports `installed` before its first project-bearing heartbeat, the events are backfilled when that heartbeat arrives.

## Worker updates and agent notifications

Managed workers (`AcceptOrders`) synchronize rules packages before sending every `POST /api/v1/hosts/heartbeat` (on initial connect, reconnect after failure, and steady-state heartbeats). Unmanaged workers do not send heartbeats and do not auto-update rules.

- **Processing order and timing**: after `GET /api/v1/version` succeeds and before `POST /api/v1/hosts/heartbeat`, the worker queries `GET /api/v1/rules/offer?kander_version=<running>`, downloads and verifies `sha256` and manifest applicability locally (never trusting `offer` applicability or downgrading active rules), installs via `install.InstallRulesPackage`, and reports to `POST /api/v1/hosts/rules`. Query, lock wait, download, and reporting share a 20-second budget so total cycle time stays below `api.HostOnlineWindow`; timeouts report `download_failed` and continue heartbeating. Once `InstallRulesPackage` begins writing files, writes run to completion without timeout interruption. Task lease renewals run on their own loop and are never delayed.
- **Multi-server serialization and reporting**: one host-level updater serializes downloads and installs across all server heartbeat loops. `<client home>/rules-update.json` stages the package SHA-256, locally computed `changed_files`, confirmed servers, and pending agent notifications before writing rule files, ensuring:
  - Every connected server receives one `installed` report with identical `changed_files`, regardless of which server triggered the install (including servers whose `offer` is `none` or an older package).
  - Confirmed results are not re-sent; failed report POSTs retry before the next heartbeat.
  - On restart after an interrupted install, the worker retries the offered package. If a different package replaces the interrupted one, the worker includes changes already on disk that the replacement keeps in both its report and its notifications. The optional `staged_hashes` field records the target hash for each planned change (an empty string for a removal). The worker compares those targets with the new manifest and local files to exclude abandoned changes. It drops the hashes when the package becomes active.
  - After a completed install, a restart resumes pending reports and notifications without downloading the package again.
  - Externally installed packages that are equal to or newer than `offer` report `current`; `kander_too_old` offers report `kander_too_old`; `none` offers report nothing unless an `installed` report is still unconfirmed; failed `offer` requests are logged and skipped without reporting.
- **Retries and version skew**: failed installs leave existing rules intact (or recoverable by `install.InstallRulesPackage`) and keep heartbeating. In-memory backoff keyed by package SHA-256 and running version retries `download_failed` and `write_failed` starting at 1 minute and doubling up to 1 hour; `package_invalid` retries only when the offer or running version changes. When an older server answers `route_not_found` to `offer`, the worker skips rules checks silently until the connection fails and reconnects.
- **Unsupported installs**: when `install.SupportsOnlineRulesUpdate()` returns `false`, development builds skip querying `offer` altogether; other unsupported installations (Microsoft Store MSIX packages, since Microsoft Store Policies 10.1.5/10.2.2/10.2.5 do not explicitly permit silent out-of-Store background rule downloads, and embedding hosts with install controls disabled) query `offer` without downloading and report `unsupported_install`.
- **Agent notifications**: after a successful install whose changed files remain non-empty after excluding `leader/` and `templates/`, a dedicated `hostAgent` goroutine sends one `note` collaboration request per active local execution credential that has both `WINDOW` and `SESSION` and whose task is in `working` or `review`. The message is in English, contains only locally computed values (the new `<rules_version>-r<revision>` and up to 50 changed filenames plus any remainder count, never server-provided text such as `changelog`), and tells the agent to re-read only listed files it has already read and still needs. A deterministic idempotency key from `(package_sha256, task_id, generation)` plus `rules-update.json` guarantees at-most-once notification per package and execution generation even across worker restarts. Server refusals for one task are logged without affecting other tasks or the upgrade result; transient errors retry on later rounds outside the 20-second heartbeat budget.

## TUI status display and manual `kander update`

- **TUI status display (`internal/tui/rules_status.go`)**:
  - Reads `GET /api/v1/rules/status` in the background on startup and every 60 seconds without blocking the UI. `route_not_found` and read errors stay silent without displaying a banner or error notice.
  - Shows a status bar entry (rules version, succeeded count, and not-updated count) when any host reports `installed`, `failed`, `kander_too_old`, or `unsupported_install` for the latest rules package, or has no report with a release `kander_version` below `min_kander_version` (classified as `kander_too_old`). Development builds display as "Development build, using embedded rules" and neither count as not updated nor trigger the banner; stable hosts are not compared against prerelease packages.
  - Pressing `n` or clicking the status bar entry opens a scrollable dialog listing each host's sanitized name, result, and reason (with current and required versions for `kander_too_old`), followed by the sanitized changelog. Pressing `Esc` or clicking outside closes the dialog and records the summary digest in `<client-home>/rules-status-seen.json` so the banner stays hidden across restarts until a new rules package or host result change arrives.
  - When status bar width is constrained, the entry shortens and then hides before the Kander upgrade reminder and the three fixed entries (`chat`, `options`, `help`).
- **Manual `kander update` (`internal/install/update.go`, `internal/install/update_rules.go`)**:
  - Without a task ID, skips rules packages when the binary itself was just `updated` or when `install.SupportsOnlineRulesUpdate()` returns false (preserving existing output).
  - When the binary flow returns `up_to_date` or `manual` (WinGet), or `store_opened` if `SupportsOnlineRulesUpdate()` returns true, queries GitHub Releases directly via `internal/rulesource`, verifies each candidate asset against its GitHub API `digest`, validates applicability, and installs via `install.InstallRulesPackage` (reinstalling and backing up modified files when an active package has missing or locally modified files).
  - Candidate traversal distinguishes **higher-version packages** (`rules_version` greater than the running Kander version) from **same-version packages** (`rules_version` equal to the running Kander version):
    - For **higher-version packages**, `kander update` records the first download failure, digest mismatch, or parse error (except an unsupported schema) and continues checking candidates (`io-failure`). If a later applicable candidate installs cleanly—or traversal reaches the intact currently installed package (`up_to_date`)—the command succeeds and exits `0`.
    - **Higher-version unsupported schema (`version-skew`)**: if a higher-version candidate fails parsing with `rulespack.ErrUnsupportedSchema`, it is skipped as inapplicable and is not recorded as a download or parse failure.
    - **Same-version failures vs. unresolved higher-version failures**: any download, digest, parse, or unsupported-schema error on a package with the same `rules_version` as the running binary fails immediately (exiting non-zero without modifying existing rules). If traversal finishes without installing an applicable package and without confirming the currently installed package is already intact and current, a recorded higher-version error fails the command (exiting non-zero).
    - **Unrepairable local package (`invalid-state`)**: when an active rules package has missing or locally modified files, and neither the installed package nor an applicable replacement is installed from releases, `kander update` fails with an error instead of reporting `up_to_date`. If a higher-version download, digest, or parse error was also recorded during the same run, that higher-version error takes precedence over the missing-repair error.
  - Prints the previous and new rules version and changed file count (or that rules are already up to date), and includes a `rules` object (`status`, `previous`, `current`, `changed_files`, optional `backed_up`, `message`) in `kander update --json` without changing existing fields or `status` values. The command exits non-zero with a reason and leaves existing rules unchanged if it cannot fetch the release list, candidate selection fails under the rules above, or the selected package fails validation before writing. Write failures during `InstallRulesPackage` exit non-zero and follow [Write order and crash recovery](#write-order-and-crash-recovery).

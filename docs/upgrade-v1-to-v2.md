# Upgrading Kander from 1.x to 2.0

English | [简体中文](upgrade-v1-to-v2-cn.md) | [日本語](upgrade-v1-to-v2-ja.md)

This guide walks Kander 1.x users through upgrading to Kander 2.0: upgrading the binary, running the first-launch upgrade wizard (configuration migration, importing old v1 `kanban/` boards, and binding projects), learning the core v2 workflow changes, and troubleshooting common upgrade issues.

## Before You Upgrade

1. **Stop active v1 execution agents** in repositories you plan to import so no in-flight process writes to `kanban/` while importing.
2. **One global `kander` binary per machine:** Installing v2 replaces the 1.x binary at the global path. Kander only reminds you of new releases (press `u` in the v2 TUI when a reminder appears in the status bar) and never replaces its own binary.
   - **Homebrew**: If 1.x was installed via Homebrew (`dualface/tap/kander`), upgrade with `brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r` (or uninstall the old formula before installing `dualface/tap/kander-beta` so `PATH` does not contain two `kander` binaries).
   - **Direct release archive**: On macOS and Linux, switching to Homebrew (`brew update && brew trust dualface/tap && kander uninstall --yes && rm ~/.local/bin/kander && hash -r && brew install dualface/tap/kander`; replace `~/.local/bin/kander` with the actual path if the old binary was installed elsewhere) is strongly recommended; otherwise download the v2 archive, verify `checksums.txt`, and run its `./kander install`. On Windows, download the matching `kander-windows-<arch>.zip` and `checksums.txt`, verify SHA-256, extract, and run `kander.exe install`.
   - See [Installation and permission boundaries](install-and-permissions.md#upgrades) for full platform details.
3. **Your old `kanban/` folders are never deleted automatically.** Kander v2 imports a snapshot into `kander server` (`project.sqlite`) and leaves every original `kanban/` folder untouched as a local backup until you choose to archive or remove it yourself.

## First Launch After Upgrading (One-Key TUI Import or Automatic Wizard)

When you launch bare `kander` after upgrading from Kander 1.x (for example after `brew upgrade`) inside a project directory that contains an unimported 1.x `kanban/` board, Kander inspects the board automatically and opens the TUI directly into a one-key import confirmation dialog—skipping the multi-page install wizard, migration wizard, and doctor pause:

- Press **`y`** to run the default installation steps (when needed), start the local server if required, import the 1.x board, bind the project, and open your imported board immediately. The completion dialog lists the imported task count, any `config.json` backup path, the rules files to commit to the start branch, any active-card `kander resume --base <SHA>` takeover commands, and any installation step failures.
- Press **`n`** or **`Esc`** to skip for now (an unbound checkout exits cleanly with status `0` and prints `kander migrate --from <dir>`; a bound checkout opens its board and prompts again on the next launch).
- Press **`x`** to record the board as dismissed in `host.json` so Kander does not prompt for it again.
- Press **`o`** (available on first 1.x upgrade or while `v1_migration_pending` is set) to exit the dialog and open the full interactive install and 3-step migration wizard (for example, to connect to a remote server).

Once imported (or when the bound server board already contains cards from `kanban/`), subsequent runs of `kander` open the board directly with no import prompt. If any installation step failed during one-key import, the next launch enters the install wizard without prompting to import the board again. If installation steps succeeded and import failed, re-running `kander` returns directly to the one-key confirmation dialog.

When you run `kander install`, or launch bare `kander` outside a directory with an unimported 1.x board while no v2 installation is recorded yet (and v1 traces exist: a v1 global `config.json` without a v2 `server` section, legacy flat rules under `~/.agents/`, legacy global agent rule injections, or a retired `.kander/` project install), Kander runs the full interactive upgrade wizard:

1. **Base installation & service setup**: You confirm interface language, server mode (a local `kander server` on this host or connecting to an existing server), and managed background services (`server` and `worker`). During a v1 upgrade, `doctor` automatically repairs global `config.json` (with a backup) and cleans legacy global agent rule injections, while deferring repository `.kander/` cleanup until you choose in the migration wizard.
2. **Automatic handoff into the 3-step v1 -> v2 Migration Wizard** (the same wizard as `kander migrate`):
   - **Step 1/3 · Configuration Migration**: Shows preserved settings, auto-upgraded execution tiers, retired keys cleaned up, and the actual backup path. If legacy Schema v1 inline `agents.<name>` definitions exist in `config.json`, offers migrating them to `~/.local/share/kander/agents/<name>.json`. Explains the boundary between server-side **Project Policy** and local configuration.
   - **Step 2/3 · Import Old v1 Projects**: Detects an unbound v1 `kanban/` in the current directory and loops to let you scan a parent directory (up to 2 levels deep, skipping symlinks) or enter project paths manually.
   - **Step 3/3 · Kander v2 Usage Guide**: Displays localized v2 highlights, everyday commands, and documentation pointers.
3. **Clean completion or resumption**:
   - Once completed (or explicitly cancelled during first run), Kander records `v1_migration_guided_at` in `host.json` so subsequent launches do not repeat the wizard.
   - If you run an ordinary subcommand such as `kander list` before launching bare `kander` or `kander install`, automatic version refresh inspects the 1.x `config.json` before rewriting it and records `v1_migration_pending`, the pre-repair summary, and the original 1.x backup path in `host.json`, so Step 1 of the wizard still shows the original 1.x backup and folded/retired keys.
   - If the terminal is closed mid-wizard before completing or cancelling (including after version refresh has rewritten `config.json`), Kander keeps `v1_migration_pending` with the same original backup path and pre-repair config summary and resumes the guide on your next launch of `kander` or `kander install`.
   - If the current directory is bound to a v2 project, Kander opens its board directly. If the current directory is still unbound, Kander prints the `cd <project> && kander` commands for your imported projects (or next-step hints) and exits cleanly with status `0`.

## Re-Running the Migration Wizard Anytime (`kander migrate`)

You can re-run the upgrade wizard or jump straight to specific actions at any time without needing a project binding:

```text
# Run the full interactive 3-step v1 -> v2 migration wizard
kander migrate

# Print the v1 -> v2 usage guide non-interactively (works in scripts and CI)
kander migrate --guide

# Print the usage guide as structured JSON ({title, sections})
kander migrate --guide --json

# Scan a parent directory (up to 2 levels deep) for v1 kanban/ boards
kander migrate --scan ~/works

# Import and bind one specific old v1 project directory
kander migrate --from ~/works/demo-app
```

> Note: Running `kander migrate --json` without `--guide` is refused with `interactive_required` (exit status `2`) before making any changes. See [Structured JSON output](json-output.md) and `rules/snippets/commands/migrate.md`.

## Configuration Migration Reference

| Category | v1 Behavior | v2 Behavior | What You Need to Do |
| --- | --- | --- | --- |
| Personal preferences (`language`, `launcher`, `tui.*`, `agents.<name>.config_dir`, `agents.claude.executor_code_mode`; local `agent_language` fallback) | Global `config.json` | Preserved in global `config.json` (local `agent_language` stays as fallback and initial seed when Project Policy is unset) | Nothing; kept automatically. |
| Execution tiers (`kanban_agents.large`/`small`, `models.kanban.<agent>.large_*`/`small_*`) | Two tiers (`large` / `small`) | Four tiers (`routine` / `standard` / `hard` / `frontier`) | Auto-folded on repair (`large` -> `hard`/`frontier`, `small` -> `routine`/`standard`); original backed up to `config.json.bak.<timestamp>`. |
| Retired keys (`install_rules`, `rules`, `agents.<name>.install_rules`) | Controlled global rule injection | Retired (project opt-in via `kander init` only) | Dropped automatically during repair; original backed up. |
| Custom inline agents in `config.json` (`agents.<name>.dialect`, `path`, `args`, ...) | Inline Schema v1 fields | Standalone Schema v2 JSON files in `~/.local/share/kander/agents/<name>.json` | Accept migration in Step 1 of `kander migrate`, or run `kander agent migrate` later. See [Agent definitions](agent-definitions.md). |
| Host-local review settings (`review_mode`, `reviewers`, `combined_review`) | Local config / project overlay | Preserved per host in global `config.json` / project overlay (not part of Project Policy) | Nothing; kept locally per host. |
| Team/project policy settings (`git.branch_mode`, `review_stages`, `agent_language`, `issue.result_on_done`) | Local config / project overlay | Shared **Project Policy** stored on `kander server` (`kander project policy show\|set`) | Automatically initialized from effective local config when you bind each project (or run `kander project policy init`). See [Project policy](project-policy.md). |
| Global agent rule injections (`~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`, `~/.cursor/rules/kander.mdc`, flat `~/.agents/*.md`, pi extension, `kander-leader` skill) | Written globally by v1 | Cleaned automatically by `kander install` / `kander doctor`; Kander never edits agent global directories anymore | Run `kander init` per repository and commit `AGENTS.md`/`CLAUDE.md`. |
| Retired project-level `.kander/` install | `.kander/bin/`, `.kander/rules/`, `.kander/config.json`, `.kander/share/terminals/` | Single global install only | Choose cleanup in `kander migrate` (moves allowed `.kander/config.json` keys into `.kander-config.json`, copies `.kander/share/terminals/*.json` into `~/.local/share/kander/terminals/` without overwriting, and never executes repo-local `.kander/bin/kander`). |

## Importing Old v1 Projects

### Option A: Interactive Import with `kander migrate` (Recommended)

In Step 2 of `kander migrate` (or via `kander migrate --scan <dir>` / `kander migrate --from <dir>`):

1. Pick projects to migrate (current directory, depth-2 workspace scan multi-select, or manual path; symlinked paths are resolved to their real paths while symlinked `kanban/` directories are refused). When importing the current directory, the wizard first displays a single confirmation page with the inferred plan (`Import`, `Customize options`, `Skip`).
2. Confirm the project name (`^[A-Za-z][A-Za-z0-9_-]{0,127}$`) and binding mode:
   - **Origin binding** (recommended for Git repos with a safe `origin` remote): enables multi-host collaboration.
   - **Local-only binding (`--local`)**: for single-host repos without a shared remote or with multi-URL/credentialed `origin`.
3. Optionally clean retired `.kander/` project files and copy `.kander/share/terminals/*.json` into `~/.local/share/kander/terminals/`.
4. Choose whether to initialize server **Project Policy** automatically.
5. Kander imports the v1 `kanban/` board into the target server (works for local running servers with default or custom `--data` directories as well as remote servers via upload) and binds the checkout (`.kander-config.json`, host registration in `host.json`, and `AGENTS.md`/`CLAUDE.md` rules references). When targeting the local server on a host without a service manager (or with the local server stopped) and server management is not disabled by `HostInstallPolicy`, the wizard automatically starts the local `kander server` on your chosen listen address before importing.
6. **Convert any unfinished legacy task groups**: If the imported v1 board contains unfinished task groups (`unfinished_task_groups`), `kander migrate` prints the same localized notice and copy-pasteable Agent conversion prompt (`rules/snippets/legacy-group-conversion.md`) as `kander server import` without blocking the import or ordinary cards (even if binding fails).
7. **Commit the rules files yourself to the start branch** (`develop` in `main-develop` mode, `main` in `main-only` mode; new tasks start from that branch so the rules files must be committed there) using the printed rules-only Git command (so pre-staged changes are not swept in):

```text
cd /path/to/your-repo
git add -- AGENTS.md && git commit --only -m "chore: add Kander v2 project rules reference" -- AGENTS.md && git push
```

*(Omit `&& git push` for local-only bindings.)*

8. **Verify and retire old `kanban/`**: Open the v2 board (`kander` or `kander list`) and verify all cards are present. Once satisfied, archive or remove the untouched local `kanban/` directory manually.

### Option B: Manual CLI Import (Scriptable / Remote Upload)

If you prefer running the underlying steps explicitly:

```text
# 1. Import the v1 board into kander server (local online/offline or remote upload)
cd /path/to/your-repo
kander server import --project demo-app --from /path/to/your-repo/kanban --git-remote https://github.com/org/demo-app.git

# 2. Bind the checkout, write AGENTS.md/CLAUDE.md references, and initialize Project Policy
kander init --project demo-app
kander project policy init

# 3. Commit the project rules files to the start branch (develop in main-develop mode, main in main-only mode) so task worktrees load Kander v2 rules
git add -- AGENTS.md && git commit --only -m "chore: add Kander v2 project rules reference" -- AGENTS.md && git push
```

See [Distributed server](distributed-server.md) for offline import, `--data`, `--skip-conflicts`, and remote server upload details.

## Key Changes in Kander v2 & Everyday Commands

- **Client-server + Worker architecture**: Board state lives in `kander server` (per-project SQLite WAL databases), not local `kanban/` folders. The background `kander worker` handles lease renewal, host heartbeats, and remote start orders.
- **Explicit per-project opt-in**: Kander no longer writes into `~/.claude` or `~/.codex`. Enable each repo with `kander init --project <name>` and commit `AGENTS.md`/`CLAUDE.md`.
- **Cross-project Overview & Web UI**: Press `p` in the TUI to switch projects in Cross-Project Overview, run `kander web` for the browser kanban board, and inspect connected hosts with `kander host list`.
- **In-flight v1 cards (`working/` / `review/`)**: Imported at generation `0`. To take over an imported in-flight card with a new v2 agent session, provide `--base <SHA>` (a full commit SHA available from the common remote) and run:

```text
kander resume --agent <agent> --base <SHA> --decision "user: take over v1 card" --message "Continue work" <task-id>
```

### Everyday Command Quick Reference

| Command | Purpose |
| --- | --- |
| `kander` | Open the terminal kanban board (press `p` for Cross-Project Overview) |
| `kander web` | Open the browser Web UI board |
| `kander init --project <name> [--local]` | Bind a checkout to v2 and write `AGENTS.md`/`CLAUDE.md` rules references |
| `kander migrate [--guide] [--scan <dir>] [--from <dir>]` | Import additional v1 projects or print this usage guide |
| `kander project policy show \| set \| init` | View or update server-side Project Policy |
| `kander doctor` | Inspect installation health, rules, services, and agent availability |
| `kander service status` | Check managed `server` and `worker` background services |
| `kander host list` | Inspect online hosts and registered project checkouts |

For a full walkthrough of daily v2 workflows, see [Getting Started (CN)](getting-started-cn.md), [Getting Started (JA)](getting-started-ja.md), or [Getting Started (KO)](getting-started-ko.md).

## Troubleshooting & Rollback

- **Import rejected with `board_rejected` (card conflicts or validation errors)**:
  - When merging into an existing non-empty project, `kander migrate` offers retrying with `--skip-conflicts` (keeping existing destination cards and reporting added vs. skipped card IDs).
  - If source cards fail validation, fix the source files under `kanban/` and re-run the printed `kander server import ...` command or `kander migrate --from <project-dir>`.
- **Target local server unreachable or fails to start**:
  - When targeting the host's configured local server without a service manager (and not disabled by `HostInstallPolicy`), `kander migrate` attempts to start `kander server` automatically on the chosen listen address before importing. If starting fails, it prints the reason and the `kander migrate --from <project-dir>` retry command without blocking remaining projects.
  - When a checkout overlay points to a separate unreachable local loopback server (or local server startup is disabled by `HostInstallPolicy`), `kander migrate` refuses to silently write into the default data directory. Start your server (`kander server start` or `kander service status`) and re-run `kander migrate --from <project-dir>`.
- **`binding_busy` when choosing `--local` with active `working/` or `review/` cards**:
  - Kander server refuses `--local` binding while tasks are in `working/` or `review/` (directory or single-file form). Either bind to `origin`, or skip the project until the cards leave `working/` and `review/` and re-run `kander migrate --from <project-dir>`.
- **Same project name already bound to another repository**:
  - `kander migrate` checks the target server before importing and refuses cross-repository collisions. Choose a distinct project name or inspect the existing project with `kander project show <name>`.
- **Two `kander` binaries on `PATH` (e.g. Homebrew + `~/.local/bin/kander`)**:
  - Run `kander doctor` to identify all executables on `PATH` and remove stale copies.
- **Rolling back to v1**:
  - Because v2 never deletes your `kanban/` folders and saves backups of modified `config.json` files (`config.json.bak.<timestamp>`), you can restore the backup `config.json`, uninstall v2 (`kander uninstall`), and reinstall Kander 1.x at any time without losing your original v1 boards.

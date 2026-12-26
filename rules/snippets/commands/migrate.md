# kander migrate

## Purpose and users

Guides Kander 1.x users through migrating configuration, importing old v1 boards, and learning v2 workflows. Used by the user; bare `kander` and `kander install` also enter this guide automatically after a detected v1 to v2 first-run upgrade.

## Syntax

```text
kander migrate [--guide] [--scan <dir>] [--from <project-dir>]
```

## Arguments

- `--guide`: print the v1 to v2 usage guide directly without running the interactive wizard; works without a terminal and supports `--json`. Cannot be combined with `--scan` or `--from`.
- `--scan <dir>`: start the interactive project-import step by scanning `<dir>` (resolving symlinks on `<dir>` itself to its real path, then scanning up to 2 levels deep while skipping symlinked children) for repositories containing a v1 `kanban/` board (only treats `<dir>` itself as a direct board when its directory name is `kanban`, and refuses a symlinked `kanban/` directory). Cannot be combined with `--guide` or `--from`.
- `--from <project-dir>`: start the interactive project-import step targeting `<project-dir>` directly (resolving symlinks on `<project-dir>` to its real path while refusing a symlinked `kanban/` directory). Cannot be combined with `--guide` or `--scan`.

## Examples

```text
# Run the full interactive v1 -> v2 migration wizard
kander migrate

# Print the v1 -> v2 usage guide
kander migrate --guide

# Print the v1 -> v2 usage guide as JSON
kander migrate --guide --json

# Scan a workspace directory for old v1 projects to import
kander migrate --scan ~/works

# Import and bind one specific old v1 project directory
kander migrate --from ~/works/demo-app
```

## Preconditions

- Without `--guide`: an interactive terminal.
- No project binding is required.

## Effects

- **Step 1 (Configuration migration):** Inspects global `config.json` (read-only summary of preserved settings, auto-folded execution tiers, and cleaned retired keys), explains Project Policy versus local configuration, and checks for retired Schema v1 inline `agents.<name>` definitions; when found, offers migrating them to `~/.local/share/kander/agents/<name>.json` with or without `--clean-config`.
- **Step 2 (Old project discovery and import):** Detects an unbound v1 `kanban/` board in the current checkout and loops to let the user scan a parent directory (resolving symlinks on the entered path, scanning max depth 2 while skipping symlinked children) or enter individual project directories (resolved to real paths while refusing a symlinked `kanban/`). When importing the current directory's board, first shows a confirmation page with the inferred plan (`Import`, `Customize options`, `Skip`), where `Customize options` enters the step-by-step prompts. For each chosen project:
  - Validates the project name and repository binding mode (`origin` or `--local`); when the v1 board has active cards in `working/` or `review/` (directory or single-file form), prompts before writing to the server to switch to `origin` or skip (or skips when `origin` cannot be bound directly).
  - When a retired `.kander/` project install exists, offers cleaning it and migrating `.kander/config.json` into `.kander-config.json`, plus non-overwriting copy of `.kander/share/terminals/` definitions into `~/.local/share/kander/terminals/` (if reading `.kander/share/terminals/` fails, reports the directory path, reason, and `kander migrate --from <project-dir>` retry command and continues).
  - When targeting the local server (not a remote server, not an overlay overriding to a separate loopback server, and not disabled by `HostInstallPolicy`) and the local server is not running, starts the local `kander server` via `servicectl` using the chosen listen address (or existing service definition) before importing; on start failure, prints the reason and the `kander migrate --from <project-dir>` retry command without blocking remaining projects.
  - Imports the v1 board through the same pipeline as `kander server import` (local offline, local online, or remote upload), offering `--skip-conflicts` retry on conflicts without aborting remaining projects. When the imported board contains unfinished legacy task groups (`unfinished_task_groups`), prints the same localized notice and copy-pasteable Agent conversion prompt as `kander server import` (including when binding fails).
  - Binds the checkout through the same pipeline as `kander init` (writes `.kander-config.json`, registers the checkout in `host.json`, writes `AGENTS.md`/`CLAUDE.md` references, and optionally initializes server Project Policy), and writes a `v1_imports` (`imported`) record in `host.json`.
  - Never runs Git write commands and never deletes the source `kanban/` directory (kept untouched as a local backup); prints the Git commit/push commands naming the effective start branch (`develop` or `main` per `git.branch_mode`) and backup/takeover reminders (with `kander resume --base <SHA>`).
- **Step 3 (Usage guide):** Displays the localized v1 to v2 key changes, everyday commands, and documentation pointers.
- Records `v1_migration_guided_at` in the client home's `host.json` when completed (or dismissed during a first-run upgrade).

## Output

- Interactive prompts and per-project summaries on stdout/stderr.
- With `--guide`: prints the localized usage guide on stdout. With `--guide --json`: prints a JSON object with `title` and `sections` (`title`, `items`).
- `--json` without `--guide` is refused with `interactive_required` and exit status 2 before any change.

## Rejections

- Positional arguments, unknown options, or conflicting flag combinations (`--guide` with `--scan`/`--from`, or `--scan` with `--from`) are usage errors (exit 2).
- `--json` without `--guide` exits 2 with `interactive_required`.
- Running without `--guide` outside an interactive terminal exits 1.

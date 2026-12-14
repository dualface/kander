# kander agent

Source: new in this file

## Purpose and users

Lists, inspects, checks, and migrates agent definitions (built-in and global). Used by the user when authoring, diagnosing, or upgrading agent plugins.

## Syntax

```text
kander agent list
kander agent show [--builtin] <name>
kander agent check [--probe-discovery] <name>
kander agent migrate [--dry-run] [--yes] [--clean-config] [<name>]
```

## Arguments

- `list`: print every built-in and global agent definition with its source, status, capabilities, and path or error.
- `show [--builtin] <name>`: print the Schema v2 JSON of the named agent definition; `--builtin` selects the embedded built-in original even when a global override exists.
- `check [--probe-discovery] <name>`: validate the named agent definition, resolve its executables, and preview template expansion without starting the agent; `--probe-discovery` also runs `session.discovery.command` once in read-only `snapshot` mode.
- `migrate [--dry-run] [--yes] [--clean-config] [<name>]`: migrate retired Schema v1 inline `agents.<name>` definitions from the global `config.json` into standalone Schema v2 files under `~/.local/share/kander/agents/<name>.json`. `--dry-run` previews the plan without writing any file. `--yes` skips interactive confirmation (required in non-interactive mode and with `--json`). `--clean-config` removes migrated and `clean_only` retired keys from `config.json` after writing a `config.json.bak.<timestamp>` backup, keeping host settings and unknown future keys. When `<name>` is given, only that entry is processed.

## Examples

```text
# List all built-in and global agent definitions
kander agent list

# Export the built-in claude definition as a starting point
kander agent show --builtin claude

# Validate an external agent definition and probe its discovery script
kander agent check --probe-discovery myagent

# Preview migrating legacy inline agent entries from config.json
kander agent migrate --dry-run

# Migrate legacy inline agent entries and clean retired keys from config.json
kander agent migrate --yes --clean-config
```

## Preconditions

- `show` without `--builtin` and `check` fail when a malformed global override exists for `<name>`.
- `--probe-discovery` requires the agent's discovery executable to be resolvable.
- `migrate` without `--dry-run` requires an interactive terminal or `--yes`; with `--json`, `--yes` is always required unless `--dry-run` is set.

## Effects

- `list`, `show`, `check`, and `migrate --dry-run` are read-only with no board access and no configuration writes. `check` without `--probe-discovery` executes no external command; with `--probe-discovery`, it runs only `session.discovery.command` with `KANDER_DISCOVERY_PHASE=snapshot`.
- `migrate` without `--dry-run` stays board-free, writes validated Schema v2 JSON files atomically (`replace=false`, refusing symlinks and existing files) to `<global share dir>/agents/<name>.json` for entries classified as `migrate` (skipping file writes for `clean_only` entries identical to built-in definitions), and with `--clean-config` backs up and atomically updates the global `config.json` under its config lock to remove only migrated and `clean_only` retired keys.

## Output

- Human-readable lines; `show` without `--json` prints canonical 2-space-indented Schema v2 JSON suitable for saving under `~/.local/share/kander/agents/<name>.json`.
- With `--json`: `list` is `definitions`, an array of `status` (`pass`, `fail`, `skip`), `source`, `name`, `display_name`, `path`, `capabilities`, `detail`, `active`, and `invalid`, exiting 1 when any definition is invalid. `show` is `source`, `path`, `resolved_executable`, and `definition`. `check` is `agent`, `passed`, `error` (when a step failed), `steps` (array of `name`, `status` `pass`, `skip`, or `fail`, and `detail`), and `preview`; a failed check exits 1 with `passed` false. `migrate` is `dry_run`, `clean_config`, `config_path`, `target_dir`, optional `backup_path`, `config_cleaned`, `skipped_clean_agents`, `items` (each with `name`, `status` `migrate`/`clean_only`/`conflict`/`error`, `base_builtin`, `target_path`, `valid`, `legacy_keys`, `clean_keys`, `overrides_builtin`, `written`, `cleaned`, `clean_skipped_reason`, `reason`, `warning`), and `summary`, exiting 1 when any item conflicts, fails, or skips cleaning.

## Rejections

- A missing subcommand, a missing `<name>` for `show`/`check`, an unknown agent name, a malformed global override for `<name>` (except `show --builtin`), or an unknown option is an error.
- `migrate` without `--dry-run` and without `--yes` in a non-interactive session or with `--json` exits 2 with `interactive_required`. `migrate` refuses to overwrite existing files, rejects invalid agent names, unknown dialects, malformed legacy fields, and symlinks/reparse points, and exits 1 when a named entry has no legacy fields or any item conflicts or errors.

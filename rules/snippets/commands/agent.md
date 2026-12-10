# kander agent

Source: new in this file

## Purpose and users

Lists, inspects, and checks loaded agent definitions (built-in and global). Used by the user when authoring or diagnosing agent plugins.

## Syntax

```text
kander agent list
kander agent show [--builtin] <name>
kander agent check [--probe-discovery] <name>
```

## Arguments

- `list`: print every built-in and global agent definition with its source, status, capabilities, and path or error.
- `show [--builtin] <name>`: print the Schema v2 JSON of the named agent definition; `--builtin` selects the embedded built-in original even when a global override exists.
- `check [--probe-discovery] <name>`: validate the named agent definition, resolve its executables, and preview template expansion without starting the agent; `--probe-discovery` also runs `session.discovery.command` once in read-only `snapshot` mode.

## Examples

```text
# List all built-in and global agent definitions
kander agent list

# Export the built-in claude definition as a starting point
kander agent show --builtin claude

# Validate an external agent definition and probe its discovery script
kander agent check --probe-discovery myagent
```

## Preconditions

- `show` without `--builtin` and `check` fail when a malformed global override exists for `<name>`.
- `--probe-discovery` requires the agent's discovery executable to be resolvable.

## Effects

- Read-only. No board access and no configuration writes. `check` without `--probe-discovery` executes no external command; with `--probe-discovery`, it runs only `session.discovery.command` with `KANDER_DISCOVERY_PHASE=snapshot`.

## Output

- Human-readable lines; `show` without `--json` prints canonical 2-space-indented Schema v2 JSON suitable for saving under `~/.local/share/kander/agents/<name>.json`.
- With `--json`: `list` is `definitions`, an array of `status` (`pass`, `fail`, `skip`), `source`, `name`, `display_name`, `path`, `capabilities`, `detail`, `active`, and `invalid`, exiting 1 when any definition is invalid. `show` is `source`, `path`, `resolved_executable`, and `definition`. `check` is `agent`, `passed`, `error` (when a step failed), `steps` (array of `name`, `status` `pass`, `skip`, or `fail`, and `detail`), and `preview`; a failed check exits 1 with `passed` false.

## Rejections

- A missing subcommand, a missing `<name>`, an unknown agent name, a malformed global override for `<name>` (except `show --builtin`), or an unknown option is an error.

# kander install

Source: new in this file; the rule files did not describe this command beyond its syntax line

## Purpose and users

Runs the interactive installer: copies the binary, writes the rules root (rule files, templates, snippets, leader docs), and cleans up legacy agent-directory files. Kander is installed globally only and writes no files into agent configuration directories (`~/.agents/kander/` is the only agent-side global location): `kander init` writes the project reference that makes a project load the rules. Used by the user.

## Syntax

```text
kander install
```

## Arguments

None.

## Examples

```text
# Run the interactive installer
kander install
```

## Preconditions

- An interactive terminal.

## Effects

- Prompts for the interface language. Cancelling writes nothing: no binary, rules root, or `config.json`.
- Writes below the global bin directory and the rules root (`~/.agents/kander/`, including `leader/leader.md` and its references). Writes no files into any agent's configuration directory (`~/.claude/`, `~/.codex/`, `~/.pi/agent/`, `~/.agents/skills/`, etc.).
- Runs the shared legacy cleanup (`kander install`, `kander doctor`, version refresh, startup auto-cleanup, and `kander uninstall` share the same cleanup planners): removes Kander load commands, reference blocks, rules-entry symlinks, and unchanged `~/.cursor/rules/kander.mdc` files from global agent rules files; removes the old `~/.agents/kander/AGENTS.md` entry and flat `~/.agents/` rule files; deletes released versions of the retired pi rules extension (`<pi config dir>/extensions/kander-rules.ts`); and deletes unmodified managed `kander-leader` skill files, receipts, and empty `kander-leader/` directories under `~/.agents/skills/` and `<Claude config dir>/skills/`. Locally modified extensions and skills, unmanaged skill directories, and symlink targets stay untouched and are reported. The summary names what was removed and asks for `kander init` in each project that uses Kander.

## Output

- Interactive prompts and a final summary. `--json` is refused with `interactive_required` and exit status 2 before anything is written.

## Rejections

- Any argument is a usage error.

# kander install

Source: new in this file; the rule files did not describe this command beyond its syntax line

## Purpose and users

Runs the interactive installer. It only informs, asks, and confirms; after the confirmation it copies the binary and runs the install steps `kander doctor` runs (`snippets/commands/doctor.md` "Install Steps"), with the language and server chosen here. Kander is installed globally only and writes no files into agent configuration directories (`~/.agents/kander/` is the only agent-side global location): `kander init` writes the project reference that makes a project load the rules. Used by the user; bare `kander` enters the same flow at startup when the install steps of the running version have not completed.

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

- Asks in this order: a notice that Kander does not change the agents' global configuration files and only removes what earlier releases wrote there, listing the local worker and server that run an older or development version and will be upgraded and restarted (name, version, pid); the interface language, defaulting to the configured one; the server mode, install a server on this host or connect to another server (the default is the other server when `server.url` names another host); the listen address of a local server (default: the listen address of the existing server service definition, otherwise `127.0.0.1:7878`; `[::]:7878` lets other hosts connect) or the address of the other server (default: the current `server.url`); and a confirmation page with the language, the server, the services it installs, and the processes it restarts.
- The address of another server is tested at once with the version request and the protocol check (10 seconds), sending no credential or token. A failed test shows its reason and offers to enter the address again or to cancel; the confirmation page appears only after a test passed.
- Cancelling anywhere writes nothing: no binary, rules root, `config.json`, service, or client directory.
- After the confirmation, in this order: copies the binary into the global bin directory when the running binary is not the `PATH` entry and deletes legacy entries (a Microsoft Store install and a host with a Homebrew kander never copy); runs the install steps with the chosen language and server, which write `language` and, for a local server, `server.url` as the loopback address of the listen port (the listen host when it is a specific loopback address); prints the doctor report; and hands off to the installed entry, which opens the board without running the startup check or the first-launch doctor again.
- Choosing another server never uninstalls a local server service: the report says it is no longer used and names `kander service uninstall server`. A remote server is never upgraded or restarted.

### Homebrew Kander

- A Homebrew kander is the `bin/kander` link of a Homebrew prefix (`$HOMEBREW_PREFIX`, `/opt/homebrew`, `/usr/local`, `/home/linuxbrew/.linuxbrew`, `~/.linuxbrew`, in this order) that resolves into `Cellar/kander/<version>/bin/kander` or `Cellar/kander-beta/<version>/bin/kander` of the same prefix; the first `kander` on `PATH` and the running binary also count when they resolve into such a Cellar. Kander finds it whatever `PATH` holds, reading only links and file metadata; it never runs the binary or `brew`. Windows has none.
- On a host with a Homebrew kander, its link is the global entry: the services and a detached background worker start it, the binary copy is never offered or performed, and the version refresh and the startup install check run only from it.
- Another binary beside a Homebrew kander (any other file, including `~/.local/bin/kander`) stops `kander install` before the wizard, also without a terminal: it prints the running binary and the Homebrew kander with their versions, `brew update && brew upgrade <formula>` (`kander` or `kander-beta`), and `<Homebrew link> install`, writes nothing (it also leaves an empty project overlay in place while it reads the language), and exits with status 1. The board's update check names the same brew command and never replaces that binary. Without a Homebrew kander, install, the copy, and the self-update are unchanged.

## Output

- Interactive prompts, then the doctor report (with the `kander init` example in its result) and the global entry. `--json` is refused with `interactive_required` and exit status 2 before anything is written.

## Rejections

- Any argument is a usage error.

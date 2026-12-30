# Working on Kander

These instructions govern this repository. The files under `rules/` ship to downstream projects. For a PR, read the [agent guide](docs/agent-contributing.md) before editing.

## Repository rules

- Base all 2.x work on `main` or `origin/main` and integrate into `main`. Never use `develop` or `v2` for 2.x.
- Leave `README.md` and `README-*.md` untouched. Suggest changes to the user.
- Use English for commits, card titles, documentation and released rules. Follow the card language or `agent_language` for everything else addressed to the user. Localize UI text through `internal/i18n`.
- Write source for agents. Add no comments and remove existing ones in touched source files. Keep [lint and toolchain directives](docs/development/conventions.md#code-style-and-comments).
- If the entire diff from the review base is Markdown rules or documentation, run `git diff --check` and verify affected links and examples. Skip tests, vet and review. Any other change requires [verification](docs/development/verification.md) and PMQA. Always mark Security N/A and never run it.

## Read by task

Read the matching sections before working on an area. Keep detailed guidance in the linked files.

| Task | References |
| --- | --- |
| Contribute or review | [Contribution process](CONTRIBUTING.md) · [Repository conventions](docs/development/conventions.md) · [PR template](.github/PULL_REQUEST_TEMPLATE.md) |
| Change commands or shipped rules | [CLI](docs/development/cli.md) · [Rules](docs/development/rules.md) |
| Change cards, reviews or persistence | [Board and formal models](docs/development/board.md) |
| Work on distributed execution | [API, server and hooks](docs/development/server.md) · [Client and worker](docs/development/client.md) |
| Launch or control agents | [Launch and terminals](docs/development/launch.md) · [Processes, files and Windows](docs/development/platform.md) |
| Change settings or interfaces | [Configuration](docs/development/settings.md) · [TUI](docs/development/tui.md) · [Web and GitHub issues](docs/development/web.md) |
| Install, migrate or publish | [Installation and services](docs/development/installation.md) · [Releases](docs/development/releases.md) |
| Find a product contract | [Documentation index](docs/index.md) |

## Kander Rules Entry

At the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.

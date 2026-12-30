# Repository conventions

## Branch and scope

Kander `v2.0.0` merged `v2` into `main` at `fed1a534`. Use `main` or `origin/main` for all 2.x work, including releases. If the branch is unavailable, stop and report the problem. Never fall back to `origin/develop` or `origin/v2`. Downstream projects select their own integration branch under the [released workflow](rules.md).

## Code style and comments

Optimize source for agents to read. In every source or script file you modify, remove all line, block, inline and documentation comments. This applies to Go, shell, PowerShell, Python, JavaScript, Lean and other languages, including `.go`, `.sh`, `.ps1`, `.py` and `.mjs` files.

Preserve directives in their standard syntax and language.

- Keep every lint directive, including `//nolint`, `//lint:` and `# shellcheck`.
- Keep compiler and toolchain directives required for building or execution, including `//go:build`, `// +build`, `//go:embed`, `//go:generate`, `// Code generated ... DO NOT EDIT.` and `#!` shebangs.

## Language and ownership

- Commit titles, bodies and trailers must be entirely in English. Every card title is English, including cards created manually, under `kanban/` or through `kander new`. A card's `LANGUAGE` still controls the body, execution records, reports and conversation.
- Write `AGENTS.md` and `docs/` in English. Keep a single English copy of `rules/*.md`. Preserve the [language contract](../../rules/KANDER-AGENTS.md#language). User-facing strings go through [the message catalog](settings.md#internali18n).
- The user maintains `README.md` and all translations, including `README-CN.md`, `README-JA.md` and `README-KO.md`. Describe proposed changes to the user. Leave the entire README series untouched during feature, release and documentation work.

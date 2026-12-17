# Local Web UI (`kander web`)

`kander web` serves a local browser replica of the terminal kanban for the bound checkout. It runs as a foreground client command on a loopback interface, reuses the same Go client, launch, options, doctor, agent, hook, and issue packages as the CLI and TUI, and carries zero QuickTUI dependency. It is never mounted on `kander server` and never modifies `/api/v1` service routes.

## Command Syntax and Bind Policy

```text
kander web [--listen ADDR] [--no-open]
```

- `--listen ADDR`: TCP address to bind, defaulting to `127.0.0.1:0`. Only loopback addresses with an explicit numeric port (`0`–`65535`) are accepted: `127.0.0.1:PORT`, `localhost:PORT` (normalized to `127.0.0.1:PORT`), `[::1]:PORT`, or another `127.x.y.z:PORT`. Port `0` lets the OS pick an ephemeral port. Non-loopback addresses (`0.0.0.0`, `[::]`, LAN IPs, or non-`localhost` hostnames) and repeated `--listen` flags fail with a usage error (exit 2).
- `--no-open`: prints the launch URL without invoking the platform browser opener (`xdg-open`, `open`, or `rundll32`). If automatic browser opening fails, `kander web` logs a warning to stderr and keeps serving so the URL can be opened manually.
- `--json`: refused with a usage error (exit 2) before the project-binding check, because `kander web` serves an interactive web session rather than a structured command result.
- Project binding: `kander web` declares `command.RequireProject` and opens the bound project of the current working directory (`cwd`). An unbound checkout fails with `not_configured` (exit 1).

## Local Security Model

Because `kander web` can trigger local host actions (starting agent containers, opening chat sessions, focusing terminal windows, and writing local configuration), it enforces defense-in-depth at the HTTP boundary in `internal/web/security.go`:

- **Loopback-only listener**: non-loopback `--listen` values are rejected at parse time before calling `net.Listen`.
- **Host allow-list (DNS rebinding defense)**: every request must carry a `Host` header matching the exact bound loopback address and port (for `127.0.0.1`, `127.0.0.1:<port>`, `localhost:<port>`, and `[::1]:<port>` are allowed; for `[::1]`, `[::1]:<port>` and `localhost:<port>`). Mismatched `Host` headers receive `403 Forbidden`.
- **One-time launch token and session cookie**: startup generates three independent 256-bit cryptographically random hex tokens (launch, session, and CSRF) and prints `http://<bound>/?token=<launchToken>`. The first `GET /?token=...` request exchanges the token (constant-time compare plus atomic compare-and-swap consumption) for an `HttpOnly; SameSite=Strict` cookie (`kander_web_session`) and responds with `303 See Other` to `/`. The launch token is then permanently void; any request without the valid session cookie receives `401 Unauthorized`.
- **Write protection**: every non-`GET`/non-`HEAD` request must pass all of:
  - valid session cookie,
  - same-origin check (`Origin` equal to `http://<Host>` and/or `Sec-Fetch-Site: same-origin`; requests carrying neither header are refused with `403 forbidden_origin`),
  - `X-Kander-CSRF` header matching the CSRF token delivered via `GET /api/meta`,
  - `Content-Type: application/json` (`415 unsupported_media_type` otherwise),
  - request body capped at 1 MiB (`http.MaxBytesReader`).
- **Strict offline CSP and response headers**: every response sets:
  - `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'`
  - `X-Content-Type-Options: nosniff`
  - `Cache-Control: no-store`
  - `Referrer-Policy: no-referrer`
- **Server-side HTML sanitization**: card Markdown and external GitHub Issue bodies/comments are rendered server-side with `goldmark` and sanitized with `bluemonday.UGCPolicy()` (`RequireNoReferrerOnLinks(true)`). External GitHub content is first cleaned with `internal/issue.SanitizeRemoteText`; only `http`/`https` links are allowed and rendered with `rel="noopener noreferrer"`.

## BFF and Protocol 11 Overview

The local BFF (`internal/web/`) serves the SPA and `/api/*` JSON/SSE routes for the browser:

- **Board and live updates**: `GET /api/projects/{project}/board` returns the five active columns (`backlog`, `todo`, `working`, `review`, `done`), optional `archived`/`trash` columns, task groups, assessment badges (`DIFFICULTY`/`RISK`/`SCALE`), and `agent@host` execution labels with local agent status marks (`liveness.ObserveAgentStatus` for the active `cwd` project). Live updates stream over SSE (`GET /api/projects/{project}/events`) backed by the server's Protocol 11 event stream with cursor-based reconnection, alongside `GET /api/projects/{project}/events/history` for activity timelines.
- **Card detail**: `GET /api/projects/{project}/tasks/{id}` and `GET /api/projects/{project}/tasks/{id}/documents/{path...}` serve sanitized card Markdown, known card documents (`spec.md`, `plan.md`, `report.md`, `request.md`), decision records, and activity history.
- **Local card and chat actions**: `start` (container launchers only; promotes `backlog` cards to `todo` first), `talk` (chat session about a card that cannot be started), `focus` (host-local executions only), state moves (`pick`, `backlog`, `archive`, `trash`), and board-free `chat` reuse `internal/launch`, `internal/focus`, and `internal/remote`.
- **Options, project policy, and workflow chart**: reads and updates local configuration through `internal/menu.Session`, writes project-scoped policy changes back to `kander server` using compare-and-swap (see [Project policy](project-policy.md)), and renders the per-scale workflow chart from `internal/flow` (see [Workflow chart](workflow-chart.md)).
- **Doctor diagnostics**: read-only streaming checks reusing the `kander doctor` inspection steps without mutating host files or services.
- **Schema v2 agents and event hooks**: inspects embedded and global Schema v2 agent definitions and preflight status (see [Agent definitions](agent-definitions.md)), and inspects event hooks with secret redaction, delivery history, retry/replay, and zero-side-effect dry-run previews (see [Event hooks](event-hooks.md)).
- **GitHub Issues**: active `cwd` project only. Lists, filters, and renders sanitized details for repository issues via `internal/issue` and `internal/cli.IssueProvider()`, maps bound local cards via `issue.RemoteIndex`, and triggers `import`, `takeover`, `refine`, and `result` (passing `issue.WithRemoteResult` and requiring container-capable launchers for agent sessions, returning `409` otherwise). See [GitHub issue import](github-issue-import.md) and [GitHub issue results](github-issue-results.md).
- **Multi-project read-only switching**: `GET /api/meta` lists the active `cwd` project (`is_local_cwd: true`) plus other projects registered in `<client home>/host.json` (`remote.ReadHostRecord`) whose server URL matches the current `server.url` after `config.PolicyOrigin` normalization and resolves via `client.ProjectByName`. Read-only projects (`is_local_cwd: false`) read board state, card details, documents, and Protocol 11 events directly through `client.Project(id)` without calling local `liveness.ObserveAgentStatus`, without writing `cwd` caches, and with `available_actions: []`. Every local write or execution route (`start`, `move`, `focus`, `chat`, Issues, and Project Options) enforces `is_local_cwd` on the Go backend, returning `403 readonly_project` for non-`cwd` projects and `404` for unknown project IDs.
- **Keyboard shortcuts**: the SPA registers TUI-aligned navigation and action shortcuts (`h`/`j`/`k`/`l` and arrow keys, `Enter`, `/`, `m`, `g`, `c`, `o`, `a`, `z`, `r`, `t`, `y`, `?` help dialog, `Esc`). Single-key shortcuts are suppressed whenever focus is inside `input`, `textarea`, `select`, or `[contenteditable]`, or while IME composition (`event.isComposing`) is active.
- **Localization and themes**: supports `cn`, `en`, and `ja` via `internal/i18n/locales/web/{en,zh-CN,ja}.json`, and `light`, `dark`, and `auto` themes styled with QuickTUI v2 Design Tokens.

## Frontend Build and Embedded Assets

The browser application lives under `web/` (React, TypeScript, Vite, and Vitest) and compiles deterministically into `internal/web/dist/`. `internal/web/assets.go` embeds `internal/web/dist/` with `//go:embed dist`, so the compiled `kander` binary is completely self-contained and serves all HTML, JS, CSS, and assets offline.

Keeping `internal/web/dist/` committed in the repository ensures that pure Go builds (`CGO_ENABLED=0 go build ./...`), `go test ./...`, and the Go release/MSIX pipelines require no Node.js toolchain.

When editing files under `web/`:

```sh
cd web
npm ci
npm run typecheck
npm run test
npm run build
npm run check:dist
```

`npm run check:dist` rebuilds into a temporary output and verifies byte-for-byte parity with the committed `internal/web/dist/`. CI enforces `typecheck`, `test`, and `check:dist` on every push and pull request to `v2` via `.github/workflows/web-checks.yml`.

## Embedding Isolation (`cli.Options.NoWeb`)

Host applications embedding Kander's CLI via `github.com/dualface/kander/v2/cli` (see [Embedding Kander v2](embedding.md)) can set `cli.Options.NoWeb = true` when calling `cli.NewRoot(options)`. This omits the built-in `kander web` subcommand from the Cobra command tree so the embedding host can either disable local web serving or register its own `web` command through `cli.Options.Commands` without a command-name collision.

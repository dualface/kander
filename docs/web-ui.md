# Local Web UI (`kander web`)

`kander web` serves a local browser replica of the terminal kanban for the bound checkout. It runs as a foreground client command, on a loopback interface by default, reuses the same Go client, launch, options, doctor, agent, hook, and issue packages as the CLI and TUI, and carries zero QuickTUI dependency. It is never mounted on `kander server` and never modifies `/api/v1` service routes.

## Command Syntax and Bind Policy

```text
kander web [--listen ADDR] [--allow-host NAME]... [--no-open]
```

- `--listen ADDR`: TCP address to bind, defaulting to `127.0.0.1:0`. Any address with an explicit numeric port (`0`–`65535`) is accepted: a loopback address (`127.0.0.1:PORT`, `localhost:PORT` normalized to `127.0.0.1:PORT`, `[::1]:PORT`, or another `127.x.y.z:PORT`), an unspecified address that binds every interface (`0.0.0.0:PORT`, `[::]:PORT`, or `:PORT`), any other IP address (a LAN or Tailscale address; IPv4-mapped IPv6 addresses are unmapped), or a host name (`NAME:PORT`, lowercased, resolved by `net.Listen`, which binds one of its addresses). Port `0` lets the OS pick an ephemeral port. A value without a numeric port, an IPv6 address with a zone (`[fe80::1%eth0]`), or an invalid host name (labels of ASCII letters, digits, and inner hyphens, at most 253 characters, with an optional trailing root dot kept as typed) fails with a usage error (exit 2).
- `--allow-host NAME`: repeatable. Adds a host name or zone-free IP address (no port) to the `Host` allow-list, with the bound port, such as a Tailscale MagicDNS name, a LAN DNS name, or the address of a port forward. Invalid values fail with a usage error (exit 2).
- `--no-open`: prints the launch URL without invoking the platform browser opener (`xdg-open`, `open`, or `rundll32`). If automatic browser opening fails, `kander web` logs a warning to stderr and keeps serving so the URL can be opened manually.
- `--json`: refused with a usage error (exit 2) before the project-binding check, because `kander web` serves an interactive web session rather than a structured command result.
- Project binding: `kander web` declares `command.RequireProject` and opens the bound project of the current working directory (`cwd`). An unbound checkout fails with `not_configured` (exit 1).

## Local Security Model

Because `kander web` can trigger local host actions (starting agent containers, opening chat sessions, focusing terminal windows, and writing local configuration), it enforces defense-in-depth at the HTTP boundary in `internal/web/security.go`:

- **Listener and exposure warning**: the listener is loopback unless `--listen` names another address. On an address that is not loopback (including `0.0.0.0`, `[::]`, and `:PORT`) the command writes a localized warning to stderr: never expose it on a public server, use it only on a trusted network such as a LAN, a Tailscale network, or a VPN network, and the connection is plain HTTP, so the launch URL and the session cookie are not encrypted. It then never opens the browser, even without `--no-open`, so that a local browser does not consume the one-time token meant for a browser on another host. There is no TLS; a page served over plain HTTP from a non-loopback address is not a secure context, so browser features that need one (such as clipboard writes) do not work there.
- **Host allow-list (DNS rebinding defense)**: every request must carry a `Host` header with the bound port that the allow-list accepts, otherwise it receives `403 Forbidden`:
  - bound to `127.0.0.1`: `127.0.0.1`, `localhost`, and `[::1]`;
  - bound to `[::1]`: `[::1]` and `localhost`;
  - bound to another address: that address only;
  - bound to an unspecified address (`0.0.0.0`, `[::]`): any canonical, zone-free IP literal plus `localhost`. A DNS rebinding attack needs a `Host` that names the attacker's domain, so IP literals are safe to accept; host names are not;
  - in every case, also the `--listen` host name and every `--allow-host` value.
  - on port `80`, a `Host` without a port is read with port `80`, because browsers omit the default HTTP port.
- **Launch URLs**: a single bound address prints one URL. An unspecified address prints one URL per interface address (non-loopback first, then loopback; IPv6 link-local and multicast addresses are skipped, IPv6 addresses only for `[::]`, and `127.0.0.1` when the interfaces cannot be read), followed by one URL per `--listen` host name and `--allow-host` value. All URLs carry the same one-time token, so the first one opened signs in.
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

## BFF and Live Updates

The local BFF (`internal/web/`) serves the SPA and `/api/*` JSON/SSE routes for the browser:

- **Board and live updates**: `GET /api/projects/{project}/board` returns the active columns (`backlog`, `todo`, `working`, `handed_off` when occupied, `review`, `done`), optional `archived`/`trash` columns, assessment badges (`DIFFICULTY`/`RISK`/`SCALE`), and `agent@host` execution labels with local agent status marks (`liveness.ObserveAgentStatus` for the active `cwd` project). Cards within each column follow server order. The board provides no group controls. Historical fields remain readable in the stored card text. Project endpoints reject `group`, `group_id` and `task_group` query parameters. Live updates stream over SSE (`GET /api/projects/{project}/events`) backed by the server's event stream with cursor-based reconnection, alongside `GET /api/projects/{project}/events/history` for activity timelines.
- **Card detail**: `GET /api/projects/{project}/tasks/{id}` and `GET /api/projects/{project}/tasks/{id}/documents/{path...}` serve sanitized card Markdown, known card documents (`spec.md`, `plan.md`, `report.md`, `request.md`), decision records, and activity history. The detail payload also includes `sections` (sanitized per-`## ` sections in document order after the card header, skipping `## ` inside fenced code blocks, with `key` set for standard spec sections and empty otherwise), `acceptance` (`{"done","total"}` counting top-level `- [ ] ` and `- [x] ` items in `ACCEPTANCE_CRITERIA`), and `prerequisites` (`{"task_id","title","state","satisfied"}` in card order, resolving each prerequisite via `board.PrerequisiteIDsFrom` and `board.TaskSatisfiesPrerequisite`, and recording any read failure in `warnings` while still returning `200`), for both the active `cwd` project and read-only projects.
- **Local card and chat actions**: `GET /api/projects/{project}/start-options` (active `cwd` project only, using the same project and session checks as `start-preview` and returning `config_missing` when unconfigured) returns `{"agents":[{"value","label"}],"launchers":[{"value","label"}]}` from `menu.Session.ExecutionChoicesFor` and `LauncherChoices` (keeping `auto` and container-capable launchers, excluding empty values and `install-tmux`). `start` (ordinary cards use container launchers and promote backlog first, shared cards confirm the remaining [scheduled execution](handoff-contract.md#scheduled-execution-and-reports) plan with a digest), `talk` (chat session about a card that cannot be started), `focus` (host-local executions only), state moves (`pick`, `backlog`, `archive`, `trash`), and board-free `chat` reuse `internal/launch`, `internal/focus`, and `internal/remote`.
- **Options, project policy, and workflow chart**: reads and updates local configuration through `internal/menu.Session`, writes project-scoped policy changes back to `kander server` using compare-and-swap (see [Project policy](project-policy.md)), and renders the per-scale workflow chart from `internal/flow` (see [Workflow chart](workflow-chart.md)).
- **Doctor diagnostics**: read-only streaming checks reusing the `kander doctor` inspection steps without mutating host files or services.
- **Schema v2 agents and event hooks**: inspects embedded and global Schema v2 agent definitions and preflight status (see [Agent definitions](agent-definitions.md)), and inspects event hooks with secret redaction, delivery history, retry/replay, and zero-side-effect dry-run previews (see [Event hooks](event-hooks.md)).
- **GitHub Issues**: active `cwd` project only. Lists, filters, and renders sanitized details for repository issues via `internal/issue` and `internal/cli.IssueProvider()`, maps bound local cards via `issue.RemoteIndex`, and triggers `import`, `takeover`, `refine`, and `result` (passing `issue.WithRemoteResult` and requiring container-capable launchers for agent sessions, returning `409` otherwise). See [GitHub issue import](github-issue-import.md) and [GitHub issue results](github-issue-results.md).
- **Multi-project read-only switching**: `GET /api/meta` lists the active `cwd` project first (`is_local_cwd: true`), followed by all other opened projects returned by `GET /api/v1/projects` (`client.Projects`, deduplicated and sorted by name and ID). When connected to an older server that does not support listing projects without `?name=` (or when the list request fails), it falls back to `<client home>/host.json` (`remote.ReadHostRecord`) filtered by `config.PolicyOrigin` and resolved via `client.ProjectByName`. Read-only projects (`is_local_cwd: false`) read board state, card details, documents, decisions, and events directly through `client.Project(id)` without calling local `liveness.ObserveAgentStatus`, without writing `cwd` caches, and with `available_actions: []`. Every local write or execution route (`start`, `move`, `focus`, `chat`, Issues, and Project Options) enforces `is_local_cwd` on the Go backend, returning `403 readonly_project` for non-`cwd` projects and `404` for unknown project IDs.
- **Responsive app shell and navigation**: the SPA uses a three-tier UIv2 shell (`wide` `>= 1044px` with a persistent 264px sidebar that automatically collapses while task detail is open below `1424px` and restores on close; `medium` `780–1043px` and `narrow` `< 780px` with a collapsed sidebar opened from the top-left button as a focus-trapped modal drawer dismissed by backdrop click, `Esc`, or choosing a target). The sidebar contains the product title, New chat action, primary navigation (`Board`, `Issues`), the project switcher list (marking the current project and read-only projects with a lock icon), and bottom `Shortcuts` and `Settings` entries. The content header shows the page title, view summary (on Board: in-progress count for `working` + `review`, queued count for `backlog`/`todo` with active `flow.status`, and live connection status switching to attention-highlighted reconnecting text on disconnect), search input (Board and Issues only, wrapping onto its own row on narrow viewports), and a `More actions` menu (Refresh and Show archived & trash on Board; Refresh on Issues).
- **Unified Settings view and hash routes**: Options, Agent Definitions, Hooks, and Read-Only Doctor are grouped inside the Settings view (`#/settings/<section>` across `general`, `execution`, `review` including `review_stages`, `workflow`, `agents`, `hooks`, and `doctor`, plus a `Help` shortcut entry). On narrow screens (`< 780px`), `#/settings` shows the section list and `#/settings/<section>` renders the selected section full-page with a top-left Back button. Legacy URLs `#/options`, `#/agents`, `#/hooks`, and `#/doctor` redirect via `history.replaceState` to `#/settings/general`, `#/settings/agents`, `#/settings/hooks`, and `#/settings/doctor`; missing or unknown sections default to `general`. Unsaved option edits are preserved across `general`/`execution`/`review`/`workflow` and guarded when leaving to other sections or views.
- **Keyboard shortcuts**: the SPA registers TUI-aligned navigation and action shortcuts (`h`/`j`/`k`/`l` and arrow keys, `Enter`, `/`, `m`, `g`, `c`, `o` to open Settings, `a`, `r`, `t`, `y`, `?` help dialog, `Esc`). Single-key shortcuts are suppressed whenever focus is inside `input`, `textarea`, `select`, or `[contenteditable]`, while IME composition (`event.isComposing`) is active, or while a modal dialog, sheet, alert dialog, sidebar drawer, or floating menu (`Menu`/`SelectMenu`) is open.
- **Shared UIv2 controls**: reusable controls under `web/src/ui/` (`Button`, `IconButton`, `SegmentedControl`, `FilterChip`, `GroupedList`/`ListRow`, `Menu`, `SelectMenu`, `Switch`, `TextField`, `SearchField`, `Sheet`, `AlertDialog`, `Toast`, `Banner`, `EmptyState`, `Spinner`, `ProgressBar`, `Disclosure`) style exclusively through design tokens and allowed UIv2 font sizes, respect `prefers-reduced-motion: reduce`, render floating menus and modal dialogs in portals with viewport clamping and focus trapping/restoration, block dismissal while busy, and auto-dismiss success toasts after 5 seconds (pausing on hover or focus) while keeping error toasts persistent until dismissed.
- **Localization, themes, and visual base**: supports `cn`, `en`, and `ja` via `internal/i18n/locales/web/{en,zh-CN,ja}.json`, and `light`, `dark`, and `auto` themes powered by single-source QuickTUI UIv2 `light-dark()` design tokens, bundled offline Inter and JetBrains Mono WOFF2 fonts (with SIL OFL license texts in `internal/web/dist/assets/`), and inline linear SVG icons (`web/src/ui/Icon.tsx`). Browser theme (`kander.web.theme`) and interface language (`kander.web.lang`) controls live in the `This browser` group under `#/settings/general`. See [Web UI Design System](web-design.md).

## Frontend Build and Embedded Assets

The browser application lives under `web/` (React, TypeScript, Vite, and Vitest) and compiles deterministically into `internal/web/dist/`. `internal/web/assets.go` embeds `internal/web/dist/` with `//go:embed dist`, serving HTML, JS, CSS, bundled `.woff2` fonts (`font/woff2`), and OFL license `.txt` files (`text/plain; charset=utf-8`) completely offline.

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

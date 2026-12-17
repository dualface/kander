# kander web

Source: new in this file

## Purpose and users

Serves the browser board of the bound project on a loopback address, a local copy of the terminal kanban. Run by the user in a bound checkout, never by agents.

## Syntax

```text
kander web [--listen ADDR] [--no-open]
```

## Arguments

- `--listen ADDR`: the address to listen on, `127.0.0.1:0` by default. Only loopback addresses are accepted: `127.0.0.1:PORT`, `localhost:PORT`, `[::1]:PORT`, or another `127.x.y.z:PORT`. Port `0` picks a free port.
- `--no-open`: do not open the browser; print the launch URL only.

## Examples

```text
# Open the browser board of this checkout
kander web

# Keep a fixed port and open the browser by hand
kander web --listen 127.0.0.1:7881 --no-open
```

## Preconditions

- A checkout bound to a service project with `kander init`, and a reachable service. The command binds local actions to the project of the current directory; other projects registered on this host for the same service can be viewed read-only.
- A host that has a browser for the automatic open; otherwise use `--no-open`.

## Effects

- The command stays in the foreground until Ctrl+C or SIGTERM. It prints one launch URL with a one-time token. The first request that carries the token receives an `HttpOnly; SameSite=Strict` session cookie and is redirected to `/`; the token is then void. Another request without that cookie is refused.
- The server listens on one loopback address only and answers only the `Host` values of that address and port, which stops DNS rebinding. Every write needs the session cookie, a same-origin `Origin` or `Sec-Fetch-Site`, the `X-Kander-CSRF` header the page reads from `/api/meta`, and a `application/json` body of at most 1 MiB. Pages and assets carry a strict offline content security policy; the page loads no external script, font, or image.
- It serves the board of the active project: five columns with an `archived` and `trash` view, task group folding, title search, the assessment badges, the `agent@host` label and agent status of running cards, and a card page with sanitized Markdown, the known card documents, decisions, and the activity timeline. The board refreshes from the Protocol 11 event stream of the service and reconnects from its last cursor.
- Card actions run on this host with the same code as the terminal board: `start` (a container launcher only; a `backlog` card moves to `todo` first), `talk` (a chat session about a card that cannot start), `focus` (only for an execution that runs on this host), `pick`, `backlog`, `archive`, `trash`, and the `chat` box without a card. Interface language and theme are `cn`, `en`, `ja` and light, dark, auto.
- It never changes the service routes of `kander server` or the card format; local configuration, server project policy, user agent definitions, and hooks change only when explicitly saved through the Options, Agents, or Hooks panels.

## Output

- Without `--json`, one line with the launch URL on stdout, then nothing until the command ends; warnings go to stderr. `--json` is refused with a usage error (exit 2) because the command streams a page, not a result.

## Rejections

- `--json`, an unknown option, a repeated `--listen`, or a positional argument is a usage error (exit 2), checked before the project check.
- A `--listen` value that is not a loopback address with a port is a usage error (exit 2): `0.0.0.0`, `[::]`, a LAN address, or a host name other than `localhost`.
- A checkout that is not bound to a project is refused with `not_configured` (exit 1).
- A service that cannot be reached, or an address that cannot be bound, fails with the error (exit 1).
- A browser that cannot be opened is only a warning; open the printed URL by hand.

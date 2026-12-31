# Embedding Kander v2

Another Go module can import `github.com/dualface/kander/v2/api`, `github.com/dualface/kander/v2/server`, `github.com/dualface/kander/v2/client`, and `github.com/dualface/kander/v2/cli`. Require `github.com/dualface/kander/v2` in `go.mod` with `go get github.com/dualface/kander/v2@<commit or tag>`. The `v2.0.0-beta.1` tag was cut before the module path changed and cannot be required. Use a later 2.x tag or a pseudo-version for a later commit on `v2`. Pin the Kander revision used by the host and update them together. The Go embedding API does not promise backward compatibility. The standalone executable and its unhooked `/api/v1` service keep their existing behavior.

## Open the server

Call `server.Open(server.Options{DataDir: absolutePath, Hooks: hooks})`. It takes the exclusive data-directory lock, automatically migrates any legacy v2-beta `board/` projects into `project.sqlite`, and attempts to recover projects before returning. Because initial migration or opening large `project.sqlite` stores can run for an extended time, hosts should not impose a short fixed timeout on `Open`; real-time startup and migration progress is written to `<data>/startup-progress.json` every 5 seconds (see [Startup progress file](distributed-server.md#startup-progress-file)). One project failing to open or migrate does not make `Open` fail: the service reports the cause through `Options.Logger` and answers requests and calls naming that project with `not_ready` (retried in the background for ordinary open failures; a failed legacy migration retries on the next server restart). It does not start a listener, register signals, or exit the process. Zero lease durations use the normal service defaults. Set `Version` if the host needs to identify its embedded build in the version response. Optional `Options` fields also control event hooks (`HooksPolicy` / `server.ServerHooksPolicy`, defaulting to fail-safe disabled: `Enabled: false`, `AllowExecHooks: false`, `AllowPrivateWebhookTargets: false`), trusted-network upload limits (`ImportUploadLimits`), event log retention (`EventMaxAge`, `EventMaxRows`, `MinPinnedEventSeq`), and automatic rules package checking (`RulesAutoUpdate`, defaulting to `false` so embedded hosts make no external GitHub requests unless opted in; when enabled, the server also honors the local global `rules_auto_update` configuration switch).

Board remarks from opening and registering projects, serving requests, and online imports go to the instance's `Options.Logger`. Each record has the message `board remark` and the attributes `code` and `text`. The text has trailing line breaks removed. The code `board_journal_partitioned` logs at Info, and all other remark codes log at Warn. A nil logger uses the default JSON logger on stderr.

Authenticate requests in the host and store the authenticated identity in their contexts. Wrap `service.Handler()` with that middleware and mount it at the root of the service URL space. For a prefixed mount, strip the prefix before invoking the Kander handler.

`service.Close()` waits for operations holding a project lock before releasing the data-directory lock. New domain requests receive HTTP 503 (`not_ready`) at the readiness check, before authorization. A request that already passed authorization and is waiting for a project lock checks for shutdown again after it acquires the lock. It can still receive `not_ready`, even for a document PUT with a stored receipt. Hosts should use the error code rather than the message when deciding whether to retry. Stop accepting requests and drain in-flight handlers before calling `Close` if you want to avoid those failures.

The host owns authentication, accounts, permissions, and audit policy. A handler without hooks trusts its network, the same as the standalone service.

## Request hooks

- `Hooks.Authorize(ctx, req)` runs once before an eligible request opens or locks a board or decodes its body. Domain requests must first pass the existing protocol and readiness gates. The server info and shutdown routes also run the hook, without a protocol handshake. A nil hook makes no additional permission decision.
- A hook error denies the request with HTTP 403 and code `forbidden`. Its text stays private to the host. Denial does not run the domain handler, reserve an idempotency key, or modify the board.
- The only registered routes that skip the hooks are `GET /api/v1/health`, `GET /api/v1/ready`, and `GET /api/v1/version`. The host can still protect them with its outer middleware.

Use `Request.Pattern` as the route-level policy key. It is the registered Go HTTP pattern, such as `POST /api/v1/projects/{project}/tasks`, not the concrete request URL. Reject unknown patterns by default. `Request.Method` is the actual request method, so a HEAD request matched by a GET route still reports HEAD.

`server.Routes()` lists the patterns registered by `Handler()` without opening a data directory. A route's `Authorized` flag means eligible requests go through `Hooks.Authorize` if it is set. Compare your policy table with `Routes()` in a test so that a Kander upgrade cannot silently leave a new pattern unclassified.

`Request.ProjectID` and `Task` come from the matching path parameters. The two project event routes also accept `name:` and the current project name in place of the ID; Kander resolves it first, so `Request.ProjectID` is the real ID there too. `Request.Project` is the registered project name resolved from that ID without accessing the board. It is empty when the route has no project parameter or the ID is unknown. `Authorize` does not receive query strings, request bodies, headers, or board-derived membership. In particular, `GET /api/v1/projects`, `POST /api/v1/projects`, `GET /api/v1/events`, `GET /api/v1/events/history`, `GET /api/v1/hosts`, `POST /api/v1/hosts/heartbeat`, `POST /api/v1/hosts/rules`, `GET /api/v1/rules/offer`, `GET /api/v1/rules/packages/{package}`, `GET /api/v1/rules/status`, `POST /api/v1/server/import`, `POST /api/v1/server/gc`, and the four server hook routes (`GET /api/v1/server/hooks`, `GET /api/v1/server/hooks/deliveries`, `POST /api/v1/server/hooks/retry`, `POST /api/v1/server/hooks/reload`) have no path-bound project and need a host-level policy.

These project routes can select tasks via the body without a `{task}` path parameter. Authorize them at project scope, not for any one task. The table uses the common prefix `/api/v1/projects/{project}`.

| Method and suffix | Body selection |
| --- | --- |
| `POST /check` and `POST /snapshot` | Task selection |
| `POST /reviews/plan` and `POST /reviews/members` | Task members |
| `POST /reviews/close` | Tasks named in mechanical assessments |
| `POST /reviews/actions/{action}` | Task members or a task ID, depending on the action |
| `POST /reviews/runtime/prepare` and `POST /reviews/runtime/{run}/{action}` | Review input or run task members for actions that carry them |
| `POST /publications` and `POST /publications/{publication}/confirm` | Publication members or the confirming task |
| `POST /integrations/{integration}/claim` | Integration members |
| `POST /issues/results/view` and `POST /issues/results/save` | The issue's anchor task |
| `GET /residuals`, `GET /residuals/{item}` | Residual items of any task, or of the task in the `task` query and the item ID |
| `POST /residuals/triage/agent`, `POST /residuals/triage/human`, `POST /residuals/triage/leader` | The tasks of the item IDs in the records; one route per author kind, so proposals, human decisions, and Leader decisions are authorized separately |
| `POST /residuals/accept/human`, `POST /residuals/accept/leader` | The task in the body, or every task with a pending proposal |
| `POST /start-orders` | Target task (`task_id`) in the body |
| `GET /start-authorizations`, `POST /start-authorizations` | Tasks selected by the `task` query parameter or `cards` in the body |
| `GET /handoff-intents`, `POST /handoff-intents` | Tasks selected by the `task` query parameter or `from_task_id` / `to_task_id` in the body |

The same project-level limit applies to routes that resolve task membership from a review plan, run, batch, publication, issue, integration, start-order (`GET /start-orders/{order}`, `POST /start-orders/{order}/{accept|fail|cancel}`), or start-authorization (`POST /start-authorizations/{authorization}/{revoke|check-failure}`) record. Project list, creation, and event routes (`GET /events`, `GET /events/history`, and project-scoped `GET /projects/{project}/events` and `GET /projects/{project}/events/history`) are not scoped to a task. The host must not infer task permission from an ID found outside the matched route metadata.

### Assignment authorization

`Hooks.AuthorizeAssignment(ctx, assignment)` is optional and applies only to `POST /tasks/{task}/assignee` under a project. It runs after route authorization and decoding, but before taking the board lock or handling idempotency. `assignment.Request` is the same scope as in `Authorize`. `assignment.Assignee` is the normalized value that would be written, or the empty string to clear the assignment. A malformed body or an assignee that fails the board's validation does not call the hook.

Return or wrap `server.ErrAssigneeRejected` to deny with HTTP 400 and `invalid_request`. Other errors deny with HTTP 403 and `forbidden`. The response never includes the hook's error text. A denial does not modify the board or write a receipt. The hook runs again on idempotent replay. A denial then takes precedence over the stored response and leaves that receipt unchanged.

Like `Authorize`, this hook runs outside the board lock and can read `TaskAccess`. Task facts can change after the hook returns. Include `expected_revision` to reject the write if the task changes between the revision you checked and the write.

### Caller attribution

`Hooks.Attribution(ctx)` takes the accepted request's context. Operations that need an attribution use these rules:

1. No hook configured. Use the value reported by the client.
2. Hook returns `(value, true)`. Use that value even if the client reports something else.
3. Hook returns `(_, false)`. Refuse the attributed operation with HTTP 403 and code `attribution_required`. Never fall back to the client value.

The reported caller is also part of the receipt scope of the idempotent writes, whether or not the operation records it: two callers that send the same `Idempotency-Key` never replay or refuse each other's answers, and a caller's retry of the same key and request gets its own first answer. Two kinds of receipt are not scoped by the caller: the liveness slots of task observations, which are kept per presented claim token, and a receipt a server before the receipt scopes wrote, which still answers a retry of the same operation and request whoever sends it. This needs the hook to report the same value for the same account on every request; a value that carries a session or request identity makes every retry a new request. See [Idempotency](distributed-server.md#idempotency).

Task creation and issue import use this attribution to populate the immutable `SUBMITTER` header. The two decision write routes use the same attribution for `recorded_by` and also reject a blank attribution. The host can authorize human and Leader writes separately. See [Task decision records](decision-records.md). Task assignment is separate from attribution. `Authorize` receives its task scope and `AuthorizeAssignment` can check the proposed assignee.

### Confirmation authorization

Classify `POST /api/v1/projects/{project}/tasks/{task}/confirm` separately from ordinary moves. In `Authorize`, look up `service.TaskAccess(ctx, req.ProjectID, req.Task)` and allow confirmation only if the lookup succeeds, `TaskAccess.Request` is true, and the authenticated caller equals `TaskAccess.Submitter`. Do not allow an administrator to confirm on the submitter's behalf. A host can further restrict the session kind, for example to browser sessions. `Attribution` supplies the stored confirmation actor and overrides the request body's `confirmed_by`. A configured hook that supplies no actor or only whitespace causes `attribution_required`. Confirmation is not a decision record and does not depend on `DECISION_MODE`.

### Repository binding authorization

`POST /api/v1/projects/{project}/binding` is a project-level write that changes which repository the service trusts for Git evidence. It appears in `server.Routes()` with `Authorized: true`. Classify it separately from ordinary task and project writes in `Hooks.Authorize`, and restrict it to callers allowed to change that trust. Its expected-binding comparison, in-flight work check, idempotency and audit trail prevent accidental concurrent changes; they add no authentication to the existing trusted-network service. `api.ProjectBindingUpdate` carries `expected_remote` and the nonempty target `remote` (safe origin URL or local identity). See [Repository rebinding](distributed-server.md#explicit-repository-rebinding).

### Project rename authorization

`POST /api/v1/projects/{project}/rename` is a project-level write that changes the name every client, hook filter and lookup by name uses. It appears in `server.Routes()` with `Authorized: true`. Classify it separately from ordinary project writes in `Hooks.Authorize` and restrict it to project administrators. `Request.ProjectID` identifies the project, and `Request.Project` still holds the old name when the hook runs. Key permissions by `ProjectID`: the name changes, and a later project can take the released one. The body `api.ProjectRename` (`expected_name`, `new_name`) is not passed to the hook. See [Project rename](distributed-server.md#project-rename).

### Administration

`POST /api/v1/server/shutdown` still requires a loopback peer and the private administration token even when the hook allows it. In embedded mode it cancels the service's shutdown context and wakes event readers. It does not stop the host's listener, release the data-directory lock, or exit the process. Hosts should normally deny the route and manage shutdown themselves.

## Read task access facts in process

`service.TaskAccess(ctx, projectID, taskID)` reads the task's submitter,
assignee, decision mode, state, revision, and whether it is a request card
(`TaskAccess.Request`) directly from `project.sqlite`. It may be called from either
authorization hook without invoking the hooks again or loading full card bodies. A missing
project or task returns `not_found`. A registered project that failed to open returns `not_ready`.
(`api.CodeIndexRebuilding` remains exported as a wire constant for backward compatibility;
`project.sqlite` no longer uses a separate rebuildable index.) Host
policy should deny access when the query returns any error.

The facts describe a point-in-time read. The host still owns policy,
including whether to recheck permission or disconnect an existing
connection when the task changes.

## Subscribe in process

`service.Subscribe` returns `not_ready` for a registered project that failed to open.

`service.Subscribe(ctx, projectID, cursor)` uses the same project events and cursors as HTTP `GET …/events`. Use a cursor from a list or snapshot for a race-free start after that board view. Events include their task IDs and revisions when present in the HTTP stream and arrive in order until a reset.

An empty, stale, or invalid cursor produces a reset. A log epoch change, including a failed event append, also produces a reset. A slow subscriber has a bounded buffer. When it fills, Kander drops that subscriber's backlog and signals a reset without blocking board writes or resetting other subscribers. On reset, discard the stale view, refresh the board, and resume from the new view's cursor. The channel closes on cancellation or service shutdown. In-process subscription does not invoke HTTP hooks. The host must authorize any forwarding of these events.

For cross-project streaming in process, call `service.SubscribeAll(ctx, cursor, server.SubscribeFilter{Projects: ..., Types: ...})`. It uses the same durable `events.sqlite` stream and cursor semantics as HTTP `GET /api/v1/events`, with the same bounded buffer and reset signaling on slow readers or epoch changes.

## Embed the client and CLI

Install a tunnel or other `http.RoundTripper` with `client.SetDefaultTransport(transport)` before making clients. All subsequent Kander client constructions in the process use it, including those inside native CLI commands. Existing clients retain their transport. Passing nil restores the standard HTTP default for new clients.

The typed client keeps `Project.List(ctx, state)` for an unpaginated list.
Use `Project.ListWithOptions(ctx, api.TaskListOptions{...})` for filters,
title search, and page continuations. The host should pin its client and
server revisions together before using the new query options.

Both list methods return `api.TaskSummary` rows. `Difficulty`, `Risk` and `Scale` expose explicit card values. Missing values are empty strings in Go and omitted in JSON. A legacy `SIZE` alone does not populate these fields. Use named fields when constructing summaries in host code.

Use `Project.Document(ctx, taskID, path)` to read `spec.md`, `plan.md`, `report.md`, or an attachment at a path relative to the card directory. A missing document returns an `*api.Error` with the code `not_found`. For decision records and modes, use `Project.RecordDecision`, `Project.Decisions`, and `Project.SetDecisionMode`.

For Protocol 19 event queries, use `Client.Events(ctx, api.EventStreamOptions{...})` and `Client.EventsHistory(ctx, api.EventHistoryOptions{...})` for server-wide reads, or `Project.Events(ctx, cursor, wait)`, `Project.EventsWithOptions(ctx, api.EventStreamOptions{...})`, and `Project.EventsHistory(ctx, api.EventHistoryOptions{...})` for project-scoped reads.

For idempotent document writes over HTTP (`PUT /api/v1/projects/{project}/tasks/{task}/documents/{path...}`), reuse the original `Idempotency-Key` and payload after a transport failure. The service replays the recorded result, including a revision conflict. After a conflict, reread the card, reconcile the change and send the new expected revision with a fresh key.

Set `api.NewTask.Description` in `Project.NewTask` to create a request card.
Use `Project.Document(ctx, taskID, "request.md")` to read the protected
record. `TaskSummary.Request` and `TaskAccess.Request` are both true for a
request card and false for an ordinary card. The existing authorization and
attribution hooks still govern creation. See [Request cards](request-cards.md).

After the submitter reads the card, call `Project.Confirm(ctx, key, taskID, api.Confirm{ExpectedRevision: inspected.Revision})` on a host that supplies attribution. For an unhooked service, also set `ConfirmedBy` to the client-reported confirmer. The result is the task in `todo` with the next revision. Use the same key for retries of the same request.

The public CLI builds the same tree as the standalone executable, including the bare terminal board. For example, given a transport `tunnel` and an unattached Cobra command `hostCommand`:

```go
root, err := cli.NewRoot(cli.Options{
    Transport: tunnel,
    Commands:  []*cobra.Command{hostCommand},
    Install:   cli.InstallOptions{IgnoreHomebrewKander: true, NoServer: true, NoWorkerService: true},
})
if err != nil {
    return err
}
exitCode := cli.Execute(root, os.Args)
```

`NewRoot` reports a name or alias collision with existing or additional commands. The standard tree includes the built-in `kander web` command, the local browser board. Set `Options.NoWeb` to omit it before the collision check, so a host can register its own `web` command; the global registration is never changed, and a nil-error `NewRoot` is the only call that applies the other process-wide controls. Leaving `Transport` nil preserves the process default. Alternatively, install the transport separately and use `cli.Run(os.Args)` for the unextended tree. Both execution entry points return an exit code.

Transport configuration is process-local. Kander can start the same executable as `kander worker` and for other subprocesses. The embedding binary must install its transport on every process entry, including those paths, before Kander constructs a client.

`Options.Install` lets the host disable installation behavior independently:

- `IgnoreHomebrewKander` makes every Homebrew kander lookup report none, including a prefix from `HOMEBREW_PREFIX`. Install, doctor, bare startup and uninstall then use the behavior of a host without a Homebrew kander: no other-binary warning or refusal, and the copied global entry is used for service definitions. Detached workers run `os.Executable()`. This does not change detection of the running binary's own Cellar location.
- `NoServer` leaves the server to the host. The install steps neither install, start, stop nor probe a server, and do not write scope `server.url`. The install wizard skips server mode, listen scope, address and connection tests. Startup and pending-upgrade checks do not probe the local server. The host registration step can still query servers of projects already registered on this host.
- `NoWorkerService` makes the install steps leave the worker service alone, reports the background worker once in doctor, and omits that worker from pending-upgrade detection.

Enabling any of the three `Options.Install` controls also disables the no-argument `kander update` command and the TUI background upgrade reminder check so embedded hosts never request public GitHub releases or show public Kander upgrade instructions.

The controls apply to the entire process when `NewRoot` returns a nil error. A true field stays enabled for the rest of that process; a false field leaves the current state unchanged. Build the command tree with the same controls at every process entry, including the `kander worker` and `kander server` paths Kander starts with this executable. These are Go options, with no configuration key, environment variable or CLI flag. `cli.Run` does not accept them; hosts that need them use `cli.NewRoot` and `cli.Execute`. Leaving all fields false preserves standard Kander behavior.

Existing managed service definitions are kept byte for byte when the corresponding service control is enabled. Install and doctor do not stop, start, rewrite or remove them. Doctor says they are no longer managed by the install steps and gives `kander service uninstall server` or `kander service uninstall worker`. It also reports a missing global entry or an executable that differs from that entry, with both paths. An existing worker definition can still be started by `EnsureWorker` through the service manager; uninstall it explicitly if it should no longer run. Explicit `kander service install|uninstall|status` commands are unaffected by these controls.

With either service control enabled, bare startup checks only the services the install steps would install: worker unless disabled, and server only for local mode unless disabled. An empty set does not trigger installation. Without either service control, the existing rule stays in effect: both service definitions must be absent to trigger installation.

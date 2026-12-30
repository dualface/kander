# Client Project Binding Change Guards

This document defines the shared client-side identity verification, cross-server continuity rules,
confirmation gates, and formal decision kernel (`clientprojectchange`) used for project binding
changes in `internal/remote`.

## Current Commands vs. Internal Integration Points

- **Currently available CLI commands:** `kander project rename <new-name>` and `kander project rebind`
  (without `--update-origin`) keep their existing CLI syntax, output formats, legacy name-based
  lookup fallback when `project.id` is unset, unchanged-result behavior, and non-modification of
  local Git `origin` configuration. Both commands reuse the shared by-ID lookup (`fetchProjectByID`)
  and confirmation gate (`confirmProjectAction`) in `internal/remote/project_change_guard.go`, while
  retaining their existing server-write kernels (`clientrename` and `clientrebind`).
  `kander project rename --sync [--yes]` uses `LookupProjectByIDReadOnly` and `ProjectChangeGuard`
  (`ModeLocalSync`) to sync a renamed project's latest server name by persisted `project.id` with
  zero server writes. `kander project rebind [--remote <URL>] --update-origin [--yes] [project-path]`
  uses `LookupProjectByIDReadOnly` and `ProjectChangeGuard` (`ModeServerThenLocal` / `ModeLocalSync`)
  in `internal/remote/project_rebind_origin.go` to explicitly update the server binding and/or local
  Git `origin` with preflight, pre-write drift rechecks, and post-write verification.
  `kander project set-server <URL> [--expect-created-at <RFC3339>] [--yes]`
  (`internal/remote/project_set_server.go`, `internal/remote/project_set_server_local.go`) uses
  `ProbeCrossServerContinuity`, `EvaluateCrossServerContinuity`, and `ProjectChangeGuard`
  (`ModeLocalSync`) for both initial inspection and post-confirmation pre-write recheck to safely
  update project-level `server.url`, `host.json`, and target policy cache while preserving
  persisted `project.id` and isolating old-server credentials.

## Shared Go Interface (`internal/remote/project_change_guard.go`)

| Symbol | Role |
| --- | --- |
| `LookupProjectByIDReadOnly(ctx, home, serverURL, projectID)` | Strict read-only `GET /api/v1/version` + `GET /api/v1/projects/{id}` lookup. Requires a valid persisted `projectID` (`api.ValidProjectID`), verifies protocol compatibility, and confirms returned `info.ID == projectID` and `api.ValidProjectName(info.Name)`. Never calls `OpenWith`, `Register`, `RegisterBinding`, `RefreshPolicy`, or `prepareServerWith`, and never creates client-home files. |
| `ProbeCrossServerContinuity(ctx, home, known, targetServerURL, knownCreatedAt)` | Single shared read-only probe used by `set-server` initial inspection, `set-server` pre-write recheck, and `project_change_guard_integration_test.go`. Queries the target server by ID, short-circuits on `sameServer`, probes the old server under a 5-second sub-query timeout (`crossServerOldProbeTimeout`), and reads `config.ReadPolicyCache(home, oldURL, projectID)`. Only a sub-query timeout or transport unreachability while the outer `ctx` remains active maps to `ProjectLookupOffline`; outer `ctx` cancellation or deadline expiration forces `ProjectLookupCancelled` / `ProjectLookupError`, and explicit old-server refusals never take the offline path. |
| `EvaluateCrossServerContinuity(known, target, ev)` | Pure classifier computing `ContinuityVerdict` (`OldServerStatus`, `NameMatches`, `BindingMatches`, `CreatedEvidence`, `EpochEvidence`). |
| `ProjectChangeGuard` | Wraps generated `internal/statemachine/clientprojectchange.State` with `Inspect`, `VerifySameServer`, `VerifyCrossServer`, `MarkUnchanged`, `Authorize`, `BeginServerWrite`, `CommitServerWrite`, `BeginLocalWrite`, `FinishLocalWrite`, `ResetAfterFailure`, `ExecuteLocalWrites`, and query wrappers (`CanWriteServer`, `CanWriteLocal`, `NeedsFreshSnapshot`, `IsSettled`). |
| `ProjectChangePrompt` / `confirmProjectAction` | Shared confirmation gate reusing `policyInteractive`, `confirmChange`, `confirmAnswer`, and `cancelled(ctx)`. Refuses writes without `--yes` in non-terminal sessions or under `--json`, honors context cancellation immediately while blocked waiting for terminal or reader input without requiring Enter, and stops on terminal decline or context cancellation. |
| `LocalSyncTarget` / `LocalSyncOutcome` / `PartialLocalSyncError` | Multi-target local write executor with mandatory pre-write recheck and explicit partial-success reporting (`CodeProjectLocalSyncFailed`). |

### Stable Error Codes

| Code | Meaning |
| --- | --- |
| `project_id_required` | Persisted valid project ID is missing or malformed on a strict lookup/inspection. |
| `project_mismatch` (`api.CodeProjectMismatch`) | Returned ID, project name, server URL, or repository binding does not match expected identity. |
| `protocol_incompatible` (`api.CodeProtocolIncompatible`) | Target or old server protocol is incompatible with `api.MinProtocolVersion` (19). |
| `project_old_server_refused` | Old server explicitly returned another project, 404, 403, protocol error, cancel, or HTTP error (never treated as offline). |
| `project_evidence_conflict` | At least one available `CreatedAt` or trusted policy `Epoch` evidence source contradicts the target or another trusted source, or a caller-supplied `KnownCreatedAt` is zero. |
| `project_evidence_missing` | Identity fields matched, but neither `CreatedAt` nor trusted policy `Epoch` provided independent continuity proof. |
| `project_change_drifted` | Post-confirmation pre-write recheck detected changed project identity or changed local baseline. |
| `project_change_refused` | Requested operation violates the `clientprojectchange` state or mode rules (for example, server write in `ModeLocalSync`, local write before server commit in `ModeServerThenLocal`, or retry after `PhaseLocalFailed` without `ResetAfterFailure(true)`). |
| `project_local_sync_failed` | One or more local write targets failed after authorization; cross-process writes are not atomic and require fresh-snapshot retry. |

## Decision Tables

### Target Lookup and Inspection (`Inspect`)

| Persisted ID | Protocol | Target Lookup | Response ID & Name | Result |
| --- | --- | --- | --- | --- |
| Missing or invalid | any | skipped | N/A | Refuse (`project_id_required`) |
| Valid | Incompatible | fails at handshake | N/A | Refuse (`protocol_incompatible`) |
| Valid | Compatible | Unreachable / 404 / 403 / cancel | N/A | Refuse (preserve lookup error) |
| Valid | Compatible | 200 OK | `ID != expected` or invalid `Name` | Refuse (`project_mismatch`) |
| Valid | Compatible | 200 OK | `ID == expected` and valid `Name` | Advance to `PhaseInspected` |

### Cross-Server Continuity (`VerifyCrossServer`, `ModeLocalSync` only)

Different Kander servers derive identical initial project IDs from the same project name
(`api.ProjectID(name)`). Therefore matching project ID, name, and repository binding is necessary
but never sufficient for cross-server continuity, and `--yes` never bypasses verification.

| Old Server | Name & Repo | `CreatedEvidence` | `EpochEvidence` | Decision |
| --- | --- | --- | --- | --- |
| `refused` (404, 403, skew, mismatch, error, cancel, omitted) | any | any | any | Refuse (`project_old_server_refused`) |
| `readable` or `offline` | Mismatch | any | any | Refuse (`project_mismatch`) |
| `readable` or `offline` | Match | `conflict` | any | Refuse (`project_evidence_conflict`) |
| `readable` or `offline` | Match | any | `conflict` | Refuse (`project_evidence_conflict`) |
| `readable` or `offline` | Match | `absent` | `absent` | Refuse (`project_evidence_missing`) |
| `readable` | Match | `matched` (non-zero `CreatedAt`) | `absent` or `matched` | Verify (`PhaseVerified`) |
| `readable` | Match | `absent` | `matched` (non-empty `Epoch`) | Verify (`PhaseVerified`) |
| `offline` (unreachable, not cancelled) | Match | `absent` | `matched` (valid `PolicyCacheSet` non-empty `Epoch`) | Verify (`PhaseVerified`) |
| `offline` | Match | `matched` (caller non-zero `KnownCreatedAt`) | `absent` or `matched` | Verify (`PhaseVerified`) |

Notes on evidence classification:

- Only a transport-unreachable old server with an uncancelled context maps to `OldServerOffline`.
- A missing, unset, or invalid policy cache (including a cache carrying only a `Revision` without a
  valid `PolicyCacheSet` non-empty `Epoch`) yields `EvidenceAbsent`, never `EvidenceMatched`.
- A valid `PolicyCacheSet` non-empty `Epoch` must agree with both the target server and (when
  readable) the old server; policy epochs are immutable once initialized.
- A caller-supplied `KnownCreatedAt` must be non-zero and `Equal` to `target.CreatedAt` (and to a
  readable non-zero `old.CreatedAt`); a zero value or mismatch produces `EvidenceConflict`.

### Authorization, Write Gating, and Failure Recovery

| Mode / Situation | Required Preconditions | Outcome |
| --- | --- | --- |
| Already aligned | `PhaseVerified`, `AlreadyAligned = true` | `MarkUnchanged` -> `PhaseUnchanged` (no `--yes` or write) |
| Non-terminal or `--json` write | `Yes = true` | Without `--yes`, `Prompt` refuses with `interactive_required` |
| Terminal decline or cancel | `Confirmed = true`, `NotCancelled = true` | Refuses before `PhaseConfirmed`; no write step entered |
| `ModeLocalSync` server write | Forbidden by kernel | `BeginServerWrite` always refused (`project_change_refused`) |
| `ModeServerThenLocal` local write | `PhaseServerCommitted`, fresh identity & baseline, uncancelled | Refused before `ServerCommit(true)` or on drift/cancel |
| `ModeLocalSync` local write | `PhaseConfirmed`, fresh identity & baseline, uncancelled | Refused on identity/baseline drift (`project_change_drifted`) or cancel |
| Partial or full local write failure | `FinishLocalWrite(err)` | Enters `PhaseLocalFailed`; further writes refused until `ResetAfterFailure(true)` followed by fresh `Inspect` -> `Verify*` -> `Authorize` |

## Formal Model and I/O Boundary

The Lean 4 machine `KanderFormal.Machines.ClientProjectChange.clientProjectChangeMachine`
(`formal/KanderFormal/Machines/ClientProjectChange.lean`) generates the Go kernel in
`internal/statemachine/clientprojectchange` (`405` depth-4 vector rows across `45` curated events,
plus `8` targeted traces / `76` steps replayed by `traces_test.go`).
`formal/KanderFormal/Proofs/ClientProjectChange.lean` registers `31` audited theorems covering:

- Exact step and query specifications (`inspect_spec` through `resetAfterFailure_spec`,
  `canWriteServer_spec`, `canWriteLocal_spec`, `needsFreshSnapshot_spec`, `isSettled_spec`).
- `SafetyCert` and `reachable_inv` (`phase = empty ↔ mode = none`, and server-write phases occur
  only in `serverThenLocal` mode).
- Target validation (`inspect_requires_valid_target`), cross-server continuity rules
  (`crossServer_requires_continuity_evidence`), pure local-sync server-write exclusion
  (`localSync_never_writes_server`), commit gating (`serverThenLocal_localWrite_requires_commit`),
  confirmation/interruption gates (`prompt_and_confirm_gates`, `prewrite_drift_and_cancel_refused`),
  and post-failure reset enforcement (`localFailed_blocks_writes_until_reset`).
- End-to-end history theorem `attempt_history` proving that any single attempt reaching
  `localWriting`, `completed`, or `localFailed` passed valid inspection, identity verification,
  prompt permission, uncancelled confirmation, pre-write recheck, and either zero server writes
  (`localSync`) or an accepted server commit (`serverThenLocal`).
- Six reachability witnesses covering same-server sync, unchanged, offline epoch sync, offline
  known-`CreatedAt` sync, server-then-local commit, and failure -> reset -> re-verify recovery.

### Model vs. External I/O Boundary

| Guaranteed by Lean Model | Enforced by Go Shell & External TCB |
| --- | --- |
| Phase ordering, mode separation, evidence verdict gating, confirmation/cancel gating, post-failure reset requirement | Read-only HTTP calls without `OpenWith`/registration/server auto-start; accurate error classification (`TransportError` vs API errors vs cancel); `NormalizeGitRemote` and `ResolveRepositoryBinding`; atomic file updates (`config.SaveOverlayIfUnchanged`, host record lock); non-copying of per-server execution credentials; `CreatedAt` and policy epoch truthfulness on trusted networks (continuity evidence detects accidental misbinding, not a malicious server). |

Cross-process operations (server write + overlay + `host.json` + Git config) are explicitly **not**
atomic transactions. Callers must recheck identity and baseline immediately before each local write
via `ExecuteLocalWrites` and report partial outcomes verbatim via `PartialLocalSyncError`.

## Consumer Integration Guides

### 1. Sync Renamed Project Name by ID (`kander project rename --sync`, `20261230-project-rename-sync-task`)

Implemented in `internal/remote/project_rename.go`:

1. Read configured binding (`server.url`, `project.id`, `project.name`); require persisted valid `project.id`.
2. Call `LookupProjectByIDReadOnly(ctx, home, serverURL, projectID)`.
3. Run `guard.Inspect(clientprojectchange.ModeLocalSync, projectID, lookup)`.
4. Run `guard.VerifySameServer(known, lookup.Project, lookup.ServerURL, true, false)` so a renamed
   project on the same server is accepted by persisted ID.
5. Collect stale local overlay (strictly matching server and project ID) and `host.json` targets
   (`projects`, `scan.projects`, `v1_imports`). If none, call `guard.MarkUnchanged(true)` and return
   unchanged without confirmation.
6. Otherwise call `guard.Authorize(ctx, prompt)` (showing old name, new name, project ID, server URL,
   and local file scope) and `guard.ExecuteLocalWrites(ctx, recheck, targets)` where `recheck`
   confirms the server project name and local overlay/`host.json` baselines have not drifted before
   writing via `config.SaveOverlayIfUnchanged` and `UpdateProjectName`.

### 2. Explicitly Sync Local Git `origin` (`20261230-project-rebind-origin-task`)

1. Keep default `kander project rebind` untouched (never writes Git config).
2. For an explicit local `origin` sync after or without server rebind:
   - Pure local sync (server already holds the target `origin`): use `LookupProjectByIDReadOnly`,
     `Inspect(ModeLocalSync)`, `VerifySameServer(known, target, serverURL, false, false)` (refusing
     silently renamed projects), verify target `Remote` is a safe non-local origin URL, `MarkUnchanged`
     when `git remote get-url origin` already matches, else `Authorize` and `ExecuteLocalWrites`
     with a pre-write `recheck` verifying the current `origin` baseline before running `git remote set-url origin`.
   - Combined server rebind + explicit Git `origin` sync: use `Inspect(ModeServerThenLocal)`,
     `VerifySameServer`, `Authorize`, `BeginServerWrite`, server `Rebind` + `CommitServerWrite`,
     then `ExecuteLocalWrites` to update local Git `origin` (and host registration when requested),
     reporting partial success if local Git update fails after server commit.

### 3. Change Project-Level `server.url` (`20261230-project-set-server-task`)

1. Bind `os.Interrupt` to the full `runProjectSetServer` operation lifetime (`signal.NotifyContext`),
   separate from the finite pre-confirmation probe timeout (`setServerProbeTimeout`, 2 minutes) and
   the fresh post-confirmation recheck/write timeout (`setServerWriteTimeout`, 2 minutes), so waiting
   at the confirmation prompt beyond the initial probe budget never drops interrupt handling.
2. Read configured binding (`oldServerURL`, persisted valid `project.id`, `project.name`) and local
   repository binding (`ResolveRepositoryBinding(..., true)`).
3. Call `ProbeCrossServerContinuity(probeCtx, home, known, newServerURL, knownCreatedAt)` — strictly
   read-only, never calling `OpenWith`, `Register`, or local server auto-start. When old and target
   servers differ, the old-server sub-query is bounded by the 5-second timeout while outer
   cancellation and explicit old-server refusals always fail closed.
4. Run `guard.Inspect(clientprojectchange.ModeLocalSync, known.ProjectID, targetLookup)`.
5. If `sameServer(known.ServerURL, newServerURL)`: run `VerifySameServer` and `MarkUnchanged(true)`
   when policy cache, `host.json`, and overlay are already aligned.
6. Otherwise run `guard.VerifyCrossServer(known, targetLookup.Project, ev)`. If rejected, surface
   the distinct reason (`project_old_server_refused`, `project_mismatch`,
   `project_evidence_conflict`, or `project_evidence_missing`) without allowing `--yes` bypass.
7. Run `guard.Authorize(authCtx, prompt)` under a cancel-only view of the operation context so
   `Ctrl+C` exits immediately without Enter and long prompt waits remain cancellable.
8. Run `guard.ExecuteLocalWrites(writeCtx, recheck, targets)` under a fresh finite write budget:
   `recheck` calls the same `ProbeCrossServerContinuity` implementation to verify target identity,
   continuity evidence, `host.json` snapshot, blockers, and overlay baseline before any write, and
   each local target (`policy_cache`, `host_registration`, `project_overlay`) checks `writeCtx.Err()`
   before writing so cancellation between steps halts remaining writes and reports exact partial
   progress for safe retry. Never reuse or copy execution credentials from the old server namespace
   to the new server namespace.

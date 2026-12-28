# Project policy

A v2 server keeps one *project policy* per project: the configuration values every client of the project must share. Before it existed each client read only its own scope `config.json` and the project overlay `.kander-config.json`, so one project could run with a different branch model or review stages on each host. Committing `.kander-config.json` to Git did not close that gap: an uncommitted local edit still applied, the main worktree read another copy after a branch switch, and the server still trusted whatever the client sent. The server is now the single source of these values, and every client uses them.

The command contract is `rules/snippets/commands/project.md`; how `kander config` shows the policy is in `rules/snippets/commands/config.md`.

## Scope

The policy holds exactly four values, in the shapes of the configuration file:

| Key | Values |
| --- | --- |
| `git.branch_mode` | `main-develop` or `main-only` |
| `review_stages` | `large` and `small`, each with `PMQA` and `Security`: `auto`, `self`, `skip`, or `required` |
| `agent_language` | the language agents use with the user |
| `issue.result_on_done` | `auto`, `ask`, or `off` |

Policies before protocol 5 also held `rules`, the rule module switches. Every rule module now applies to every project, so the key is retired: a write that still carries it is accepted with any value and stored without it, a policy file stored with it is read, answered, and recorded as the old values of the next write without it, and a client reading a policy or its cache drops it without a remark. `kander project policy set rules.<module>` is refused like any other unknown key.

`self` came after v2.0.0-rc.2. Upgrade the server and every client before a project policy, a `config.json`, or a project overlay uses it:

- An older server refuses a policy write with `self`, and a server downgraded afterwards cannot read the stored policy, so first claims and new review batches fail with `internal` until the server is upgraded again.
- An older client that reads a policy with `self` ignores the whole policy with a remark and uses its local values for all four keys.
- An older `kander` that loads a configuration file with `self` stops with `review_stages.<scale>.<role> must be one of: auto, skip, required`.

Everything else is *host configuration* and stays per host: execution and review agents, models and reasoning efforts, the launcher, the TUI, the server URL, and the project binding. Hosts differ in installed agents and environment, so the user decided not to share them.

Terms used below:

- **Policy revision**: a non-negative integer. 0 means the project has no policy (*unset*). Every successful write adds 1.
- **Policy epoch**: a random ID the server chooses when the first write of a project succeeds (revision 0 to 1). Later writes keep it. A project that is removed and imported again starts a new policy with a new epoch.
- **Policy version**: the pair (epoch, revision). Version B is *newer* than version A when the epochs differ, or when they are equal and B has the larger revision.

## Server

The policy lives in dedicated tables inside the project's `project.sqlite` database so a board import or card mutation never overwrites it:

```text
projects/<name>-<hash>/project.sqlite
  project_policy        the current policy (single row id = 1): epoch, revision, values_json, updated_at, updated_by
  project_policy_audit  append-only audit rows per write attempt and per void
```

Routes (both through the Authorize hook of an embedding host, like every project route):

| Route | Purpose |
| --- | --- |
| `GET /api/v1/projects/{p}/policy` | The policy. Unset: `{"revision": 0}` with no epoch and no values. Set: `epoch`, `revision`, `values`, `updated_at`, `updated_by` |
| `PUT /api/v1/projects/{p}/policy` | Body `{"expected_revision": N, "values": {...}, "submitter": "..."}` with an `Idempotency-Key` and a `Kander-Client-Id`. `expected_revision` is required: a missing or `null` value is `invalid_request`, and only an explicit `0` initializes the policy |

The project answers of `GET /api/v1/projects?name=`, `POST /api/v1/projects`, and `GET /api/v1/projects/{p}` carry the policy in the field `policy` (revision 0 when unset), so a client gets it with its registration and sends no second request. A client reads an answer without `policy` as a server without project policies. The routes and the field are additive, as earlier additive routes were, and did not change protocol 3 on their own; the enforcement below raised the protocol to 4, and retiring `rules` raised it to 5, because a protocol 4 client requires that value in every policy it reads.

A write is a compare-and-swap on the revision. The request is checked before its idempotency receipt is written, so a refused request leaves no receipt and a corrected request may reuse its key; the rest runs under the project lock:

1. The values are validated strictly with the configuration validators (`config.ValidatePolicyValues`): all four values must be present, a key this version does not know anywhere in the document is refused and listed, and every value must pass the configuration rules (`git.branch_mode` and `issue.result_on_done` choices, the `review_stages` structure and modes, the `agent_language` text rule). The retired top-level `rules` key is accepted with any value and dropped. A flat `review_stages` object is first normalized to the two-scale form, which must then hold both scales with both roles. A refused document is `invalid_request` (HTTP 400) and writes nothing.
2. `expected_revision` must equal the current revision; otherwise `policy_revision_conflict` (HTTP 409) and nothing is written.
3. The submitter is checked (only for a write that runs: a retry whose receipt exists replays the first result whatever the Attribution hook answers now). The audit row of this write attempt is inserted into `project_policy_audit`: a random attempt ID, epoch, revision, time, submitter, client ID, idempotency key, the scoped receipt name (`receipt`, omitted when no key is sent), old values, and new values. Every required field is written: an empty submitter as `""` and the old values of a first write as `null`.
4. `project_policy` is updated with the new policy, and the new policy is the answer.

The submitter is the value of an Attribution hook when the host has one; otherwise the `submitter` the client reports (the Git `user.name` of its current directory, as for `kander new`, empty when there is none), checked like the `SUBMITTER` of a card. It is an audit hint, not an authentication. A set policy always carries `updated_by`, empty included; an unset one answers only `{"revision": 0}`.

**Crash recovery.** A crash after the audit insert and before the `project_policy` write leaves an audit row for an attempt that never took effect. When the server opens the project it reads `project_policy` as the truth and appends a void row (`{"void": {"attempt", "epoch", "revision", "idempotency_key"}, "reason": "not_applied"}`) into `project_policy_audit` for every attempt that `project_policy` does not contain (another epoch, or a revision above the current one) and no void row cancels yet; it never rewrites an earlier row. A void cancels exactly one attempt, so a later attempt with the same key and revision is judged on its own. When the audit write or policy write fails in the running server, the server appends the void row of that attempt at once; if that append fails too, the project refuses policy writes with `not_ready` until a restart recovers it. Offline `kander server maintain` neither alters existing policy tables nor lets a damaged policy block legacy board migration.

**Idempotency.** A write uses the receipt protocol of every other write (operation `project-policy`). When a retry finds its receipt still pending, `policyApplied` matches unvoided applied audit lines strictly by the pending request's scoped receipt name (`receipt`, binding operation, claim holder, raw caller attribution, and key), so two callers reusing the same bare idempotency key in separate receipt scopes never collide. Pre-upgrade legacy audit lines that lack `receipt` cannot prove which receipt scope wrote them: when no scoped match exists and any unvoided applied legacy row matches the key and `expected_revision + 1` (or when duplicate scoped rows match), recovery refuses fail-closed with `evidence_incomplete` instead of guessing ownership. On a unique scoped match, the retry answers the policy that line recorded, the first result, even when later writes changed the policy since; it never answers `policy_revision_conflict` and never appends a second line. Without a matching scoped row or legacy candidate at `expected_revision + 1`, the write runs again.

**Import.** `kander server import` into a new project leaves its policy unset; an import into an existing project keeps the policy it has.

## Client

### Cache

The client keeps the last policy it read per server and project in the private client directory (`KANDER_CLIENT_HOME`, else `client/` below the global share directory): `policies/<sha256(origin, project ID)>.json`. The origin is the canonical server URL (scheme and host in lower case, no trailing slash). The project ID comes from `config.EffectiveProjectID(cfg)` for `config.Load` (preferring the configured `project.id` preserved across renames, falling back to `config.ProjectIDForName(project.name)` when absent), and from the execution credential for the background worker (`remote.CredentialPolicy`). Files and the directory are private to the user, symlinks and reparse points are refused, and writes are atomic.

The *policy refresh function* (`remote.RefreshPolicy`, built on `config.BeginPolicyRefresh`) runs the request that answers the policy (the registration of `remote.Open`, `GET .../policy`, or the policy write) while it holds the lock of that project's cache file, and stores the answer before it releases the lock, when its policy version is newer than the cached one. The refreshes of one cache key therefore run one at a time: a request starts only after every earlier refresh of the key stored its answer, so its answer comes from a later state of the server and is the newest the key has seen. That orders answers of different epochs and unset answers, which the version alone cannot: an older answer of a concurrent process never replaces a newer cache, whichever process finishes first, while a real unset transition and a new epoch after a re-import apply. An unset answer replaces a cached policy with an unset record, so the values of a project that was removed and imported again are not kept. The wait for the lock is short: at most 2 seconds, and at most a quarter of the time the command has left, so a command with a short deadline (the TUI start, `kander check`) keeps most of its time for the request. When another process holds the lock longer, waiting for a slow answer, the request still runs without it and its answer applies to the command, but nothing is stored, and the failed cache write is only a remark. An explicit cancellation before the lock ends the refresh without its request. `remote.Open` sends no separate policy request: the registration itself runs under the lock. The cache only serves offline reads such as `kander config`; it is never a basis the server trusts. A cache that cannot be read or does not validate counts as no cache and the next refresh replaces it. Later features reuse this function and never write the cache another way.

A long-running session and the running command each compare incoming answers with their own current snapshot. Within one epoch they accept only a strictly higher revision. For example, if revision 8 arrives after revision 9, the session keeps revision 9 and a later `config.Load` in the same command still uses revision 9. This also protects in-memory values when the disk cache cannot be updated. A different epoch replaces the snapshot. This includes an explicit unset answer (revision zero with no epoch) after a set policy with a nonempty epoch. Revision zero in the same epoch cannot replace a higher revision. A revision-zero announcement on an event page or renewal alone does not clear it.

### Merge order

For the four policy values the order is: cached policy (revision above 0) > project overlay > scope `config.json` > defaults. Every other key keeps the old order (overlay > scope > defaults).

- `config.Load` applies the cache last, without network access. A configuration without a project binding has no policy.
- `remote.Open` refreshes the cache from the registration answer and applies the answer to the configuration the command passed in, so the rest of the command uses the server's values. The latest accepted answer also stays in the process for the running command (`config.RememberServerPolicy`, cleared when `command.Execute` starts the next command): every later `config.Load` of that command uses it, also when the cache could not be written. `kander issue import` without `--language` takes the agent language of the opened session. An unset policy, or a server without project policies, keeps the local values with the `project_policy_unset` remark, made once per command even when it opens the project twice; a server without project policies counts as unset for every later read of the command, whatever the cache holds. A failed cache write is only a remark.
- A key of the policy this version does not know (a key of a newer version, for example) is ignored with a `project_policy_ignored` remark; the policy still applies.
- No write of a configuration file takes the policy into account: Options saves, `Update`, doctor repair, and the sparse writes of `kander init` start from the content of the file itself, as they already did to keep overlay values out of `config.json`, and `Save` refuses a configuration that holds more than the scope file (a `Load` result with an overlay or a policy, a configuration a server policy was applied to, and the display of `kander config`) with `config.save_layered_config`; change the scope file through `LoadScope` or `Update`. A policy value therefore never lands in `config.json` or `.kander-config.json`.

### Remarks

| Code | Meaning |
| --- | --- |
| `project_policy_unset` | The project has no policy; the local values apply. Run `kander project policy init` |
| `project_policy_cache_missing` | `kander config` found no cache yet; the next command that opens the project fills it |
| `project_policy_cache_invalid` | The cache (or the server's values) cannot be used; the local values apply |
| `project_policy_ignored` | A policy key this version does not know is ignored |
| `project_policy_override` | A value of `config.json` or `.kander-config.json` differs from the policy, which applies; listed by `kander config` and `kander doctor` (also as a notice with `--json`), never written back |
| `project_policy_cache_failed` | The cache could not be written; the command continues |

`kander config --json` adds the top-level object `project_policy`: `epoch`, `revision`, and `source` (`server_cache` when the cached policy applies, `local` otherwise).

## Initialization and changes

A project starts unset. While it is, every client works with its local values and gets the `project_policy_unset` remark. `kander project policy init` uploads the values this host has before any policy (scope, overlay, defaults) as revision 1, after showing them and asking when it runs in a terminal; `--yes` skips the question and is required otherwise. `kander init` offers the same question when it binds a project that has no policy, and only gives the remark when nobody can answer. `kander project policy set <key> <value>` changes one value with the revision it read and keeps every other key, those it does not know included. Any client bound to the project may change the policy; limiting that is the job of the embedding host's Authorize hook.

## Read paths for embedding hosts

The policy is readable through two routes: `GET /api/v1/projects/{p}/policy` and the project answers, among them the registration `POST /api/v1/projects`, which is not a per-project route. A host that restricts reading the policy must apply the same restriction to the registration and project lookup routes. The policy holds no credential.

## Enforcement

The server enforces the policy on new review batches and on first claims. It validates what the client sends and computes nothing for it.

### Review batches

A *new batch* is one that `kander review --requirements-file`, `kander review open`, `kander review skip`, `kander review plan`, or `kander review extend-plan` creates; a batch that already exists is not new. Only for a new batch, under the project lock and before any receipt is written:

1. The request carries `policy_revision`, which the client fills in from its policy. When the policy revision is above 0 and differs, the server answers `policy_revision_stale` (HTTP 409) and writes nothing: no batch, run, staging file, or idempotency receipt.
2. When the revision is 0, no role is checked.
3. Otherwise the scale comes from the members' `SIZE`: `large` when any member is large; a card without `SIZE` counts as small in the file form and large in the directory form. For `PMQA` and `Security`, when `review_stages.<scale>.<role>` is `required` and the requirement is `N/A: <reason>`, the request must name for that role the ID of a decision record (`kander decision record`, human or leader kind) that exists on one of the members; otherwise `policy_requirement_unmet` (HTTP 400), with a message that lists each failing role and why (no decision, or an ID on no member). A `skip` role written `required`, and an `auto` or `self` role with any valid value, pass without a decision. A `self` role is normally written `N/A` with a reason that names the self-review (`rules/snippets/self-review.md`); the server does not check that a self-review was recorded. Set `required` when the project needs a reviewer run that the server enforces. Extra roles in the decisions pass and are not recorded.
4. On success the batch record stores `policy_revision` (omitted when 0) and `requirement_decisions` (only the decisions the check used; omitted when none).

The decisions come from `--requirement-decision <ROLE>=<decision-id>` (repeatable, accepted by `review --requirements-file`, `review open`, and `review skip`) or from `requirement_decisions` of a batch of `review plan` and of the `batch` of `review extend-plan`. Existing batches, historical four- and six-role batches included, are never checked again: reads, retries, incremental runs, and closing behave as before, and those batches have neither field. The policy revision is not part of the run identity (the `ReviewPrepare` identity digest), the plan and extend-plan idempotency receipts, or the joint publication material, so a retry of a run ID after a policy change returns the first result and never `idempotency_mismatch`. `kander review aggregate` shows the two fields in `batch`, and `kander review progress` lists them per planned batch in `batch_policies`.

### Branch snapshot

A *branch snapshot* is the branch model (`git.branch_mode` and the policy revision) the server fixes at a first claim:

- **Card.** A claim (`kander start`, `kander move <task-id> working --owner`) of a card that has no claim record yet writes the card's snapshot in the same transaction: with a policy, its `git.branch_mode` and revision; with revision 0, the branch mode the client reports (its local effective `git.branch_mode`) and revision 0. The client reports its branch mode in either case, and an empty or invalid reported mode is `invalid_request` (HTTP 400). Takeovers, restarts, resumes, and later generations keep the snapshot and never read the current policy.
- **Older cards.** A card claimed before this change has a claim record but no snapshot and never gets one; it keeps taking the mainline branch from the local `git.branch_mode`.

Claim requests carry `policy_revision` and `branch_mode`. Only a claim that creates a snapshot checks the revision: a policy revision above 0 that differs is `policy_revision_stale` and writes nothing, receipt included. The check runs after the receipt lookup and before the pending receipt is written, under the project lock. The revision and the branch mode are not part of the claim's idempotency digest, so a resend after a crash with the same key and a newer revision goes through the existing crash recovery, never `idempotency_mismatch`.

`kander show --json` prints `claim.branch_snapshot` with `branch_mode`, `policy_revision` and scope `task`. The claim grant carries the same snapshot. Start and integration resolve the default target from this snapshot, falling back to local configuration for older claims. Changing the branch mode only affects new claims.

### Stale retry

On `policy_revision_stale` the client reads the policy again with the policy refresh function, which updates the cache and the command's effective configuration, and sends the same request once more with the new revision and the same idempotency key. A second stale refusal exits non-zero with code `policy_revision_stale`. When the server's current revision differs from the one the client read, or cannot be read, the message names both revisions and the server's answer, after the generic text "the project policy changed since this client read it", and points at `kander project policy show`. When the two revisions are the same, the policy did not change again: the message says that the request did not carry the revision the client read and asks for a report, and it has no "the project policy changed since this client read it" prefix, in the text output and in the `--json` `error.message` alike. The client never rewrites requirements: when the new policy makes them invalid the server answers `policy_requirement_unmet`, and the agent handles that per the rules. For `kander start`, whose launch journal records the claim request, the journal's policy revision and branch mode are updated atomically before the claim is sent again with the same claim key; on a first start the start branch and base are resolved again when the refreshed policy changes them.

### Protocol 4 (historical bump)

When project policy enforcement was introduced, claims, and batch-creating review requests began carrying the policy revision, so the protocol moved from 3 to 4 (for the current range see [Distributed server](distributed-server.md#protocol)). A protocol 3 client would send no revision and bypass the checks, and the server decodes requests strictly, so neither side accepted the other.

## Propagation

The server never pushes the policy. It only says that the policy changed, with the policy version and nothing else, and every client reads the policy itself through the policy refresh function. The version is an invalidation hint: a forged or repeated hint costs at most one extra read, and correctness rests on the enforcement above and the revision on every write. The signals:

- **Change event.** Every successful `PUT .../policy` appends one `project_policy_changed` event with the new revision to `<data>/events.sqlite` (via the project's event outbox) after `project_policy` was updated. A refused write appends none, and neither does a retry answered from its receipt or from `project_policy_audit`. A failed append rotates the event log epoch, so every subscriber reads `reset`.
- **Event page.** Every `GET .../events` page carries `policy_epoch` and `policy_revision`, the policy version when it was answered (absent while the project has none). It is read after the events of the page, so it is never older than one of them. A client that continues from the cursor of a later board snapshot can skip a change event, but a later page still shows the new version.
- **Lease renewal.** The answers of task and integration lease renewals carry `policy_epoch` and `policy_revision` too.

The clients:

| Client | Reads the policy when | Longest delay |
| --- | --- | --- |
| Short-lived command | `remote.Open` registers the project | none: every command starts with the current policy |
| TUI | an event page names a newer version or a change event above the known revision, or reads `reset` | one event long poll (25 s) |
| `kander subscribe` | the same, before it writes `policy-change` | one event poll (the `--refresh` interval, at most 60 s) |
| Background worker | a confirmed renewal names a version newer than the policy cache of its client home | one renewal interval (15 s by default) |

The policy cache of an executing host therefore holds the new version after one renewal interval, or after the next command that opens the project, whichever comes first. An executing agent reads `kander config --json` again at every round, so the review stages apply from its next round; a card already claimed keeps its [branch snapshot](#branch-snapshot).

- **TUI.** See [TUI board refresh](tui-board-refresh.md#project-policy-refresh). The Global tab always reads and edits the defaults in `config.json`. The Project tab shows the four server values with `(project policy rN)` after each title. A subtle tint distinguishes the Project tab and its pages from Global. Switching tabs preserves the two drafts independently. Enter saves the current tab. Save and Apply saves all pending edits to their respective destinations. When either action successfully removes the last local override on the Project tab and no server policy applies, Options returns to Global. Server and project bindings alone do not count as overrides. Browsing, cancelling a restore or failing to save leaves the tab unchanged. Saving project policy sends one `PUT` with the revision the panel loaded, or the revision of the last refresh before the first policy edit; a later refresh never moves it. A panel that is still loading when a refresh finishes takes the refreshed policy when it opens. The answer of a write belongs to the panel session that sent it: an edit made while the write ran stays unsaved against the written revision, and a panel opened since only learns the new policy. A failed cache write of a read or a write is shown as a notice, and the next event page reads the policy again to store it; the write itself is never repeated. The host values of the same save go to the files as before, and the policy values never do. `policy_revision_conflict` shows a notice, reads the policy again, and shows the server values without overwriting them. A refresh while policy edits are unsaved keeps the edits and shows that the policy changed on the server. When no policy applies, the Project tab identifies inherited values and local overrides, points at `kander project policy init` and saves overrides to `.kander-config.json`.
- **Web.** [Settings](web-ui.md) uses the same scope rules. Global requests to `/api/options` skip policy lookup and require no policy revision. Only project requests can write the policy. The workflow chart follows the selected scope.
- **`kander subscribe`.** It reads the policy (which updates the cache) and then writes one `policy-change` line with the common fields and `policy_revision` when the version changed. It is a wake-up event. A reset reads the policy too. When the read fails, a change event still writes `policy-change` with the announced revision, and a remark goes to standard error. See `rules/snippets/commands/subscribe.md`.
- **Worker.** The renewal loop records the version of each confirmed renewal and wakes a policy loop of its own, beside the renewal loop and the work loop: it compares the version with the policy cache and reads the policy of each project at most once per renewal, so neither a slow read delays a renewal nor a slow terminal step of the work loop delays the read. A failed read is a `worker.log` warning and is tried again when the next renewal still names a newer version; leases, work, and credentials do not depend on it.

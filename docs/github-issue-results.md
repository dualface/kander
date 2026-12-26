# GitHub issue result reconciliation

In the Issues overlay, `s` starts investigation for an unbound issue, refinement
for a backlog anchor, or result reconciliation for a ready work set. On a done
or archived anchor with unfinished work, it displays progress instead.
Bound issues offer `g` to jump to the card and disable `i`/`I`. Their rows show
`k/n` for work sets with several members. The result confirmation explains that
missing result comments may be added but closing requires separate explicit
confirmation. Selection, binding and state are checked before launching. The
background work uses the existing `pendingWork` and terminal backend paths.

`kander issue result NUMBER --card TASK_ID [--repo HOST/OWNER/REPO]` starts the
same session from the CLI; `--agent` and `--launcher` override defaults. The session
uses the `standard` execution tier, inherits the anchor card language, and owns no card. Its
launch prompt selects the result protocol in the released issue rules. Evidence
files are unique per session under the private `result-sessions` cache; the agent
must refresh with `--action inspect`, not use startup evidence as a write grant.

## Work sets

An issue's work set is its anchor card plus every sibling card that declares
`SOURCE_ISSUE: <canonical source key> (anchor: <anchor-task-id>)` in `DISCUSSION`
with the anchor's key and task ID. The line is matched after trimming whitespace and
one optional `- ` list prefix, inside or outside a code block; any other text voids
it. A card already bound as an anchor is never a sibling. On the server, `LoadIndexStore` computes every `internal/issue.WorkSet` in one
SQLite read transaction (`workSetsFrom`) and attaches progress
(`WorkDone`/`WorkTotal`), readiness and a "reply pending" hint to each
`LocalCard`; clients fetch that index via `RemoteIndex`.

A member is complete in `done/`, in `archived/` with `RESULT: completed`, or in
`handed_off` with `HandoffOutcome` equal to `delivered` or `no_delivery` (any
other non-empty `HandoffOutcome` keeps the member incomplete even in `done/` or
`archived/`). A sibling
in `trash/`, or archived with any other result, is excluded and reported in the
inspection's `excluded` list. The set is ready when every member is complete; a
withdrawn anchor keeps it from becoming ready. Every result action refuses an
incomplete set and names the pending cards, and `--card` must be the anchor.

`ResultWork` carries the member evidence in assessment order: the anchor, then the
siblings by task ID. With the anchor alone, the task key, delivery SHAs, evidence
version and digest equal the single-card values used before work sets existed, so
earlier records stay valid. With several members the task key joins the member IDs,
the SHAs are the sorted union, and the evidence version and digest hash the per-card
values with their IDs. Multi-card records store `task_ids`, which the store
validation uses to recompute the result key. Proposal outcomes follow every
member's top-level acceptance checkboxes in order; checks and the resolution
quotation may come from any member's documents.

The Issues overlay shows `k/n` for a bound issue with several members, and marks a
ready set "reply pending" while no published or equivalent record covers its current
evidence version. For a ready work set, the service checks the published evidence against the current evidence version. An unreadable result record fails the index request.

## Completion handoff

`issue.result_on_done` (`auto`, `ask`, `off`; default `auto`) selects the handoff after
the last card completes. In bound v2 projects it is one of the four server-owned
[project policy](project-policy.md) fields (taking precedence over `.kander-config.json`
overlays; managed via `kander project policy set issue.result_on_done <value>`,
TUI Options Workflow, or Web UI `#/settings/workflow`). `internal/remote` exposes `RegisterMoveObserver`; the issue
package registers an observer at init. It records whether the moved card's work set
was ready before a CLI `kander move` into `done/`, `archived/` or `trash/`, and after
a successful, non-replayed move prints a stderr notice when the set became ready and
the mode is not `off`. The notice names the issue, the anchor, the mode and the
`--action inspect` command; stdout and exit code are unchanged, and TUI
moves print nothing. A board read failure skips the notice and a configuration
read failure prints one "notice unavailable" line; neither changes the move.

The released rule (`KANDER-ISSUE-RULES.md` "Completion Handoff") makes the session
that ran the move run the protocol below in place: `auto` publishes without asking,
`ask` shows the draft and waits for an explicit yes, and closing always needs its own
consent. No separate result session is started from `kander move`.

## Controlled workflow

The `internal/issue.ResultProvider` contract is separate from `IssueProvider`, which
stays read-only for existing consumers. `ghcli` implements both. The result command
has four actions: `start` (default), `inspect`, `apply` and `decide`. The last two
consume `--file <UTF8 JSON>` (or `--file -` for bounded `stdin` input up to 64 KiB),
and `kander issue result --schema [--action apply|decide]` prints their input schemas
without requiring a project binding. Exact proposal/decision JSON and agent duties are in
[`KANDER-ISSUE-RULES.md`](../rules/KANDER-ISSUE-RULES.md#completed-result-reconciliation).

Inspection returns current spec/report, completion-document delivery SHAs, card
digest, complete remote issue/comments, authenticated actor ID, remote revision,
open/close event version and previous recovery records. The agent assesses every
acceptance criterion, relevant verification and equivalent human or agent comments.
It quotes explicit completion evidence before asserting full issue resolution;
`done` and checked boxes alone do not establish that conclusion. Related work
explicitly referenced by the card must also be checked when relevant.

Apply checks a digest of the observation before accepting an assessment. The
result key hashes card identity, sorted completion-document SHAs, ordered criterion
outcomes and full-resolution status. Verification commands/statuses are retained
as assessment evidence but selecting a different subset never makes another key.
An additional completion-document fingerprint (SUMMARY/acceptance/report, excluding
implementation logs) blocks a second publication for unchanged evidence and SHAs
even when the agent changes its outcomes. An existing comment can cover a new
assessment without another publication. It does
not hash the comment's wording, session, timestamps or execution logs. No delivery
SHA is required for non-code work; criterion outcomes and full-resolution status still
identify its result. Semantic assessment belongs to the trusted agent, including
selecting relevant checks and avoiding invented conclusions. An existing equivalent
comment is recorded by numeric ID without posting. A published or equivalent result never posts again,
including after its remote comment is edited or deleted; deletion is not retry consent.
Only a definite `rejected` attempt may be retried after inspection.

Decide checks current card evidence and the exact observation shown when asking,
plus the selected result's full-resolution evidence. Yes/no decisions carry the
actual user reference and are retained with the result and remote state version.
An unchanged refusal suppresses asking again; a conflicting yes without explicit
reconsideration fails instead of silently returning success; explicit user reconsideration may
record another decision. A later close/reopen event invalidates earlier decisions.
A response that arrives after the target changes requires another inspection and
new consent, never a silently refreshed token. An already closed issue needs no write.

## Durability and failure boundaries

The [service](distributed-issue-results.md) stores the result as
`issue-results/<sha256 canonical source key>.json` under `00000000-service-group`
in the `group_documents` table of `project.sqlite` in the server project
directory. When no central record exists it reads and validates the imported v1
history. Back up `project.sqlite` using a consistent SQLite backup (or copy the
database after stopping the server cleanly) so WAL-mode writes are not lost.
Deleting it destroys protection against repeating an uncertain write.

Each save rechecks the result revision and work digest under the project lock.
Concurrent clients sharing the same project must record their intent through
this check before they contact GitHub. The service releases the lock between
requests. The client keeps a private receipt to reconcile a lost save response.

An uncertain intent with exact body, a random marker and numeric author ID is saved
before POST. Recovery requires all three to match a complete fetched comment. A
marker alone, especially from another author, is insufficient. If no match is found,
further publication remains blocked: a lost response is not proof of a failed write.
A failed save after success leaves the earlier uncertain intent for recovery.
A definite gh HTTP rejection (400/401/403/404/410/413/422/429) is recorded as
`rejected` with its diagnostic retained. Comment retries require another complete
inspection; rejected close retries require fresh explicit user reconsideration.
Transport/deadline/5xx/response-mismatch failures stay uncertain. An open read alone
cannot prove that an earlier request will not complete later.
Close requests likewise persist the decision before PATCH; an uncertain open-state
outcome is never blindly retried. Observing closed records that fact, without
claiming which concurrent actor closed it.

The provider pins REST API version `2026-03-10`, explicitly names the host and path,
uses direct argv (no shell), and keeps gh-managed credentials out of local records.
Complete comments and events require a short final page: at most 10 pages of 100,
4 MiB per collection and the existing 1 MiB per-response process bound. Metadata
counts, unique IDs and bracketing metadata/event reads reject incomplete or changing
observations. Permission/authentication failures also block publication. Numeric
authenticated identity currently requires the `/user` endpoint; credentials that
cannot provide it cannot publish through this workflow.

GitHub's [comment creation endpoint](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment)
has no documented idempotency key. The [issue update endpoint](https://docs.github.com/en/rest/issues/issues#update-an-issue)
has no atomic read/decision/write transaction for this workflow. The service
allows one pending or accepted comment attempt per result per shared project.
Explicit no-effect rejections can be retried after inspection, while uncertain
attempts remain blocked even if they might have failed before reaching GitHub.
Separate projects tracking the same issue can still publish duplicates. Remote changes between the final
check and POST/PATCH remain an API race, including reopening at that boundary.
This is not global exactly-once delivery or an atomic conditional close. Agents must
report those uncertainties honestly and never bypass the controlled commands.

Tests use temporary boards/configuration, fake providers, copied gh/git test binaries,
fake terminals and a PTY confirmation. No test writes to live GitHub.

Publication bodies allow multiline Markdown and HTTPS links, with a 16000-byte UTF-8
limit. The publication validator rejects unsafe controls (except newline/tab),
recognizable credentials and local paths without the diagnostic sanitizer's 300-byte
truncation. Semantic summaries and deliberate privacy review remain agent duties.

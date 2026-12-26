# GitHub Issue Import

The `kander issue import NUMBER` command converts a remote GitHub issue into a Kander card in the project's `backlog` state on `kander server`, storing the raw, untouched remote text in dedicated attachments.

The import operation is **idempotent**, **bounded**, and published within a **single exclusive-board transaction**, ensuring a card is never published without its source snapshot.

---

## 1. Import Command & Overlay Shortcut

```sh
kander issue import NUMBER [--repo HOST/OWNER/REPO] [--comments]
                           [--type feature|bug|chore|research] [--large]
                           [--difficulty <routine|standard|hard|frontier>]
                           [--risk <low|medium|high|critical>]
                           [--scale <S|M|L>] [--language LANG]
```

- `--repo`: Target repository identity (e.g. `github.com/owner/repo` or `owner/repo`). Reuses existing `gh` CLI credentials without asking for tokens.
- `--comments`: Fetches the issue conversation thread. Omitted by default to minimize bandwidth.
- `--type`: Overrides automatic label inference.
- `--large`: Compatibility option for `SIZE: large` (must agree with derived `SIZE` when decided). Imported cards store their source attachments alongside `spec.md` in `project.sqlite`.
- `--difficulty`, `--risk`, `--scale`: Initial assessment fields (`routine|standard|hard|frontier`, `low|medium|high|critical`, `S|M|L`), working as for `kander new`.
- `--language`: Sets the card's `LANGUAGE` field (defaults to the configured `agent_language`).
- The global `--json` emits machine-readable output: `task_id`, `state`, `path`, `existing`, `source_key`, `source_url`, `comments_loaded`.

### Interactive TUI Overlay (`g`)

- `i` imports the selected issue with comments and immediately starts the configured agent to complete the new card. `I` is an alias; help shows one import action.
- `g` jumps to the linked card.
- `s` starts triage for an unbound issue, completes an existing backlog card, or starts [result reconciliation](github-issue-results.md) for a done card.

Refinement reads the stored attachments and repository evidence, completes the
contract, and leaves the card in backlog. It asks only for missing facts or genuine
user decisions. It does not implement code or write to GitHub. A launch failure
keeps the imported card; select it and press `s` to retry. Existing-card imports
do not auto-launch, add comments, or refresh the snapshot. Repeated keys are
suppressed while this TUI's import or launch is in flight, including after closing
and reopening the overlay; separate TUI processes do not share a session lock.

---

## 2. Source Key & Idempotency Invariants

The unique identity binding of an imported card is its canonical source key:

```text
github://HOST/OWNER/REPO/issues/NUMBER
```

- **Atomic Uniqueness Check**: Checked inside an exclusive `project.sqlite` (`BEGIN IMMEDIATE`) write transaction.
- **Concurrent imports** — A known binding skips the provider fetch. Concurrent clients that both see a missing binding may each fetch the issue. The server creates one anchor and returns that card to the other caller with `existing: true`.
- **Readable Collision Resolution**: If a slug collision occurs, `-<8-hex-digits>` of the source key hash is appended to the task ID.

---

## 3. Attachments & Security Sanitization

The server stores `spec.md` and both attachments inside `project.sqlite` (`task_documents` rows keyed by logical card-relative paths). The client sees a logical path such as `kander-server:<project>/<task-id>`.

```text
<task-id>/ (in project.sqlite task_documents)
  ├── spec.md
  └── source/
      ├── github-issue.json    (Schema-versioned machine snapshot)
      └── github-issue.md      (Read-only Markdown rendering)
```

### Security Boundary: Untrusted Remote Data

To prevent prompt injection, privilege escalation, or corrupted board states:
1. **No Metadata Injection**: Remote text **never** touches YAML frontmatter, metadata headers, or review sections. An issue author cannot forge `CARD_REVIEW` or `SELF_REVIEW` records.
2. **Title Sanitization**: Only the issue title appears in `spec.md` as the `H1` heading, strictly stripped to a single line.
3. **Text Sanitization**: Terminal escape sequences, C0/C1 control characters, bidi overrides, and malformed UTF-8 are stripped before writing.

### Payload Bounds

| Bound | Maximum Limit | Action on Exceed |
|---|---|---|
| Issue Body | 512 KiB | Rejected with error hint |
| Single Comment | 64 KiB | Rejected with error hint |
| Comment Count | 50 comments | Rejected with error; never truncated |
| Total Payload | 1 MiB | Rejected with error hint |

---

## 4. Issue Snapshot Cache

The Issues overlay caches snapshots in the private client project directory.

```text
<client-home>/projects/<namespace>/.kander/caches/issues/v1/<sha256(source_key)>.json
```

- **Instant Paint**: Displays cached body and comments immediately upon row selection while the network fetches updates in the background.
- **Privacy & Permissions**: Stored with `0600` permissions, capped at 200 records or 16 MiB total. Evicts oldest entries first.

---

## 5. Anchor Cards vs. Sibling Cards

When work for a single large issue is decomposed across multiple cards:

```text
[GitHub Issue #42]
        |
        v (kander issue import)
+-------------------------------+
| Anchor Card (owns source key) |
+-------------------------------+
        |
        +---> Sibling Card 1 (references anchor)
        +---> Sibling Card 2 (references anchor)
```

- **Anchor Card**: The only card holding `source/github-issue.*` attachments and owning the `source_key` binding.
- **Sibling Cards**: Do not re-import the issue. Instead, declare the relationship in their `DISCUSSION` block:
  ```text
  SOURCE_ISSUE: github://HOST/OWNER/REPO/issues/42 (anchor: <anchor-task-id>)
  ```

The anchor card and its sibling cards form the issue's work set. Result reconciliation waits until every member is complete; see [GitHub issue result reconciliation](github-issue-results.md#work-sets).

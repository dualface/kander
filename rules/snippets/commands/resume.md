# kander resume

Source: moved from `KANDER-KANBAN-RULES.md` "Command Contract" ("Resuming the Original Session", "Taking Over with a New Session")

## Purpose and users

Sends a message to the original executing agent of a `working/` or `review/` card. While the executor runs, or its state is unknown, the message is queued as by `notify`. When this host confirmed the executor stopped after a finished start, the card's own agent session continues in a new execution generation (a native continuation). The session of an agent whose `session.mode` is `none` cannot be restored: its native continuation starts a new session of the same agent, without the previous context, and a successful launch reports a `launch_warning` notice that says so (`snippets/commands/start.md` "Configured Execution Agents"). When `SESSION` names the agent without a session ID, the native continuation first proves the session as adoption does; when it cannot, it starts a new session and reports why in a `launch_warning` notice ("Resuming the Original Session"). With `--agent` it hands the card to a brand-new session (a user-authorized takeover); with `--adopt` it keeps the running executor of an unfinished start. The orchestrator sends messages and dispatch rounds with `notify`, which only queues them and never continues a stopped executor: after a stop, the host that holds the execution runs `resume` itself. Used by the orchestrator and directly by the user.

## Syntax

```text
kander resume [--agent <configured-agent>] [--decision <reference>] [--timeout SECONDS] (--message TEXT | --message-file FILE) [--launcher <launcher>] [--dispatch-id <id>] [--kind fix|sync|wrap-up] [--base <full-SHA>] [--evidence-file <JSON>] <task-id>
kander resume --adopt --decision <reference> <task-id>
```

## Arguments

- `task-id`: the card.
- `--message TEXT | --message-file FILE`: exactly one, non-empty.
- `--timeout SECONDS`: for a durable dispatch round that the resume sends (any of `--dispatch-id`, `--kind`, `--base`, `--evidence-file`), how long the executing agent has to accept the round, in seconds. The value must be more than 60; default 120. When the resume sends the message through `notify`, the value must also be at most 86400. Otherwise the value is only checked.
- `--agent <configured-agent>`: start a brand-new session of this agent that takes the card over, even when the name equals the current agent; the original session is not woken. Needs `--decision`. Omit it to wake the original session (see "Taking Over with a New Session").
- `--adopt`: keep the running executor and start nothing (see "Adopting an Unfinished Start"). It takes only the task ID and `--decision`.
- `--decision <reference>`: free text that cites the user's decision: who decided, when, and the words. Kander stores it without checking it; it is not the ID of a `kander decision` record. Required with `--agent`, `--adopt`, and `--release`. Without them, it asks for an explicit native continuation: on this host, with the executor confirmed stopped, the card's own agent session continues in a new execution generation; an agent whose `session.mode` is `none` starts a new session instead, without the previous context, and reports that in a `launch_warning` notice, as does a `SESSION` without a session ID that no single session matches (see "Resuming the Original Session" and "Distributed restart and explicit release").
- `--launcher <launcher>`: as for `start`. Follow `snippets/commands/start.md` "Choosing the Launcher".
- `--dispatch-id`, `--kind fix|sync|wrap-up`, `--evidence-file <JSON>`: select durable dispatch (`snippets/commands/dispatch.md`). A `--dispatch-id` that already names a proposal is refused before the handoff, which would supersede it; use a new dispatch ID. The ID bound to the card (`DISPATCH_ID`) is not refused: the takeover keeps it. A retry of the same command after its launch took the claim is not refused and replays its receipt, also after the successor prepared the dispatch and the card bound that ID; it never hands over again. Exception: when the claim has moved on to another execution, the retry is refused (`remote.takeover_retry_claim_moved`); a new handoff needs a new `--decision`.
- `--base <full-SHA>`: a full commit SHA. When the command starts a new execution generation of a project bound to a Git remote, the new worktree starts from it. That happens in a takeover (`--agent`), in an explicit native continuation (`--decision`), and in a plain resume whose executor this host confirmed stopped after a finished start. A native continuation, explicit or plain, refuses a value other than the `HEAD` of the stopped execution's worktree before the handoff and takes that `HEAD` when the option is omitted; on that refusal, omit `--base` or pass that `HEAD`, and name the commit to sync to in the message. A takeover without it starts from the card's published delivery commit; a card without a delivery is refused. With a dispatch option it is also the commit the round is bound to, as for `notify` (`snippets/commands/notify.md`): for `fix`, the current target of the review batch; for `sync`, the commit the round starts from; for `wrap-up`, the `source_commit` of the wrap-up evidence. When the command only queues the message and the option is omitted, the round uses the `HEAD` of the task worktree that this host records for the card, otherwise the `HEAD` of the current directory. It is not the `--base <ref>` of `kander check delivery`.
- `--release`: with `--decision`, ends the lease of a stopped local execution without changing the card content; it takes only the task ID and `--decision`. See "Additional Syntax".

## Examples

```text
# Wake the agent of a card with a message
kander resume --message "Please continue" 20261118-example-task

# Take a card over with a new session
kander resume --agent codex --decision "user 2026-11-19: take the card over" --message "Continue the work" 20261118-example-task

# Keep the running executor of an unfinished start
kander resume --adopt --decision "user 2026-11-19: keep the running executor" 20261118-example-task

# Release the stopped execution of a card
kander resume --release --decision "user 2026-11-19: release the stopped execution" 20261118-example-task

# Continue the stopped executor's own session in a new generation
kander resume --decision "user 2026-11-19: continue the stopped session" --message "Continue the work" 20261118-example-task
```

## Preconditions

- The card is in `review/` or `working/`. A plain `resume` needs a `SESSION` record and an execution a launcher started; a claimed or reclaimed card is refused before any dispatch binds. `resume --agent` needs neither.
- A plain `resume`, with or without a dispatch option, needs a finished start. With a current execution record in `pending` or `unresolved` it is refused before any dispatch binds: a second process on that session would rewrite `WINDOW`, and adoption and takeover would then use the wrong pane. Nothing starts, and the card and the record stay unchanged. While the launcher runs, wait for it. Otherwise use `kander resume <task-id> --adopt --decision <reference>` or `kander resume <task-id> --agent <agent> --decision <reference>`. The error, and the same refusal of a session repair by `notify`, names adoption only when it can work. It names only the takeover for an old card shape and for an unmarked pane ("Adopting an Unfinished Start"); for an unmarked pane it first tells you to stop the old executor in `WINDOW` by hand.
- `resume --adopt` needs a current execution record in `pending` or `unresolved`, a card that still shows the `OWNER` and `SESSION` of that start attempt, and an executor confirmed alive at the recorded address.
- A card whose agent differs from `EXEC_AGENT` refuses a plain resume (`snippets/commands/start.md` "Card Pins").

## Effects

**Resuming the Original Session**

- While the executor runs, or its state is unknown, a plain `resume` queues the message as a request, as `notify` does. It starts nothing and refuses `--launcher`. A native continuation resumes the session that the card `SESSION` records and keeps its context. The exception is an agent whose `session.mode` is `none`: it starts a new session of the same agent, without the previous context, and after a successful launch prints a `launch_warning` notice (on stderr without `--json`) that says a new session was started. The launcher is chosen as for `start`.
- A `SESSION` that names a resumable agent without a session ID (a bare session) has no session to resume. A Codex start or takeover records one on a launcher that neither marks the pane nor reports the session, such as `luvus`. The native continuation then reads the agent's own session records once, before the handoff, and proves the session with the conditions of "Adopting an Unfinished Start": launch directory (the stopped execution's worktree, or the project directory with the task file of its launch receipt), first actual user message, and creation time. With exactly one match it resumes that session and records `<agent> <id>` in `SESSION` for the new generation. With zero or several matches, a failed lookup, or an agent that cannot prove a past session, it starts a new session of the same agent without the previous context. It still carries the stopped execution's worktree changes into the new generation and, after a successful launch, prints a `launch_warning` notice that names the reason. That new session is recorded as `start` records one: on a launcher that marks the pane or reports the session, the discovered `<agent> <id>`; on any other launcher, the bare `<agent>`. No resume ever passes an empty session ID to the agent.
- `resume` does not move the card. The prompt of a launched agent for a `review/` card without a dispatch binding asks it to perform the `review -> working` move before handling the items. With a binding, the prompt tells it to follow the dispatch instructions instead; a move under an unfinished dispatch carries its ID and epoch.
- A launch (a native continuation or a takeover) reports success once its launch steps and the start confirmation succeeded. That does not prove that the agent stays alive afterwards. A failed launch follows the judgement of `snippets/commands/start.md` "Late Failures", with the results under "Taking Over with a New Session".
- The full prompt of a launch is written to a UTF-8 temporary task file as described in `snippets/commands/start.md` "Start Parameters and Metadata". A launch into a terminal container writes the new address to the card `WINDOW` once the container is ready; with `prompt_delivery.mode` `pane`, once the prompt was delivered.

**Taking Over with a New Session**

- By default `resume` keeps the original agent, and its context as "Resuming the Original Session" describes. An explicit `--agent <name>` means the user authorizes a takeover: even with the same name, a brand-new session is allocated and the old context is not migrated. The new agent rebuilds progress from the card, task worktree, Git state, and implementation records, then handles the message. It verifies delivery facts against the card, the task branch, and the review originals; it does not reset acceptance criteria, rewrite the contract, or reopen a finding closed by verified evidence unless it cites the specific gap (command, output, commit). Retracting a predecessor's completion claim is a separate `TAKEOVER_AUDIT` entry with the invalidating evidence; the predecessor's claim stays as history.
- The takeover claim overwrites `OWNER`/`SESSION`/`WINDOW` with the new agent, session, and launcher, and keeps `STARTED_AT`. For a launcher with a terminal container, `WINDOW` stays empty until the new address is written. In the same transaction the claim ends the current execution record and opens a new pending one. The new record turns running at the start confirmation.
- A takeover does not close the original container. When the replaced execution still runs, the worker of its host stops that agent after it learns that the lease is lost. The worker keeps the pane, the worktree, and the branch.
- A takeover of a card with an unfinished durable dispatch rotates the epoch per `snippets/commands/dispatch.md`.
- A takeover of a `pending` or `unresolved` record ends that start attempt: the handoff record carries the decision, and a launcher that is still running steps aside with `superseded`. This is the way out when the starter and the executor have ended. A task group member in `review/` takes this takeover without a dispatch option. With a `running` record, that member refuses `resume --agent` without a dispatch option.
- A takeover is a launcher, and so is a native continuation: their late failures follow the judgement of `snippets/commands/start.md` "Late Failures". With executor evidence, or when closing the container or releasing the claim fails, the result is that of `start`: `started-unresolved` with exit status 3. The result is the same when the new agent may already hold the task: the launch command was sent into a terminal pane that has not ended (without pane prompt delivery), a pane prompt delivery was attempted, or a `foreground` or `console` process was observed.
- Any other late failure of a takeover or a native continuation differs from `start`. The command closes the container it created, and the claim of the new generation becomes `lost`. The card stays in its column. `OWNER`, `SESSION`, and `WINDOW` keep the values of the failed generation, and the replaced execution record is not restored. A plain `resume` and `notify` are then refused. The next step is an explicit takeover with `resume --agent`.

**Foreground and Console Have No Native Resume**

- A session started by `foreground` or `console` has no address and no native resume. These cards get liveness (`kander check`), adoption of an unfinished start, and a takeover. Plain `resume` refuses a card whose `WINDOW` is `foreground` or `console`, and a relaunch through either launcher, with the next step in the error. It does not matter whether a process identity was recorded. `resume --agent` is not refused.

**Adopting an Unfinished Start**

- `resume --adopt` starts no executor. Use it when the start attempt has no result and the executor works. Then a takeover would replace a healthy executor.
- The command probes the recorded executor. Foreground and console use the exact local process incarnation. A pane normally needs an `alive` observation. An initial `unknown` can enter marker repair only when the probe found the expected agent running in an unmarked pane. An unmarked pane on an agent-reporting launcher may already read `alive`.
- On a launcher with pane metadata, an existing `SESSION` reference supplies the marker without a rollout scan or a change to `SESSION`. For a bare `codex` session, adoption scans once for a rollout whose working directory and first actual user message match the launch directory and task prompt. Codex-injected startup context does not count as a user message. Its creation time must be at or after the card's `STARTED_AT`, parsed in the client's local zone and shifted back 26 hours. Exactly one matching session is required. When an execution uses a shared project directory instead of a generation-specific worktree, its local launch receipt must prove the exact task file named in the prompt. A missing receipt or a prompt from another execution or project cannot prove the session. An existing different marker is never overwritten.
- Before repair writes, adoption reads the card and record again. If the attempt or card changed, it refuses and points to `kander check <task-id>`. Otherwise it writes the missing marker first. A bare Codex session then becomes `codex <id>` in the card and execution record through `session-repair`, then in the local credential. If a write fails midway, rerun `--adopt`: it verifies the existing marker and finishes the remaining writes without a second `session-repair`.
- Adoption refuses when no session can be proven, including zero or multiple Codex matches, a failed scan, a conflicting marker, or a bare session for an agent whose session cannot be rediscovered. If it cannot prove the session or write the marker, stop the old executor by hand before taking over. Agents configured with `session.mode: none` do not need a session marker. Launchers without pane metadata do not enter marker repair.
- An old card shape is refused before any probe runs. A card upgraded from 1.0.0 can keep its start attempt in `pending` after a 1.0.0 takeover rewrote `OWNER` or `SESSION`. The record no longer names the card's executor, so adoption cannot end it. The localized error names the takeover, and the record stays `pending`. A card that leaves `working/` and `review/` while the adoption is being written fails that write with the same error.
- On success it writes `kind=adopt` with the decision and changes the record to `running`. Except for a `session-repair` replacement of `SESSION`, the card stays unchanged. A launcher that is still running steps aside with `superseded`.

## Output

- When the execution agent fails inside the remote launcher, a private local diagnostic records the stable failure code, launch phase, observations, error summary and bounded screen text. The final text hint on stderr names the failure code and the absolute diagnostic path, after the error or unresolved next steps and before any foreground wait. With `--json`, notice `launch_diagnostics` carries that code and path; the error object keeps its existing fields. A failure screen matching a configured startup dialog rule adds notice `launch_blocked_dialog` before the diagnostic hint and records its reason when no blocker was already reported. A rolled-back launch gives the rule remedy, or asks for one manual agent run and a retry; an unresolved launch asks the user to answer in the retained pane and follow the listed next steps. This dialog notice still appears if writing the diagnostic fails; only the path hint is omitted. A diagnostic write failure also adds `launch_warning` and does not change the launch result or exit status. See [Launch failure diagnostics](../../../docs/launch-and-delivery.md#launch-failure-diagnostics).

- A launch (a native continuation or a takeover) prints the result of `start` (`snippets/commands/start.md` "Output"): the localized started lines. When the resume sends a dispatch round, the queued request object of `notify` is printed first, and a dispatch ID that Kander generated is in its `dispatch`.
- A message that is only queued prints the request object of `notify` (`snippets/commands/notify.md` "Output").
- `adopted: <task-id> window=<address>` for an adoption, preceded by `session-marker-written: <task-id> window=<address> session=<session>` when adoption wrote the missing marker.
- `started-unresolved: ...` with exit status 3 for a launch that ended unresolved ("Taking Over with a New Session", `snippets/commands/start.md` "Late Failures"). `superseded: <task-id> ...` with exit status 0 for a launch another execution overtook.
- With `--json`: a message to a live executor is the collaboration request object of `notify`. A launch (takeover or continuation) is `action` (`resume`), `task_id`, `size`, `agent`, `launcher`, `address`, `replayed`, `superseded`, and `request` (the dispatch request queued for the new agent, when there is one); `launch_unresolved` and `interactive_required` are as for `start`. `--adopt` and `--release` are `action` (`adopt` or `release`) and `task_id`.

## Rejections

- A task group `review/` card without a dispatch option, unless the takeover ends an unfinished start.
- A card outside `review/` or `working/`, a native continuation of a card without a `SESSION` record, a launch that violates a card pin, a failed launch ("Taking Over with a New Session"), or a dispatch conflict.
- A plain `resume` on a `pending` or `unresolved` record: the error names adoption and takeover, or only the takeover for an old card shape or for an unmarked pane that adoption cannot mark. For an executor the holding host reads as stopped it names the takeover and the release; on another host it adds that adoption runs on the holding host. Whether adoption can mark the pane is judged from static facts only (a session in `SESSION`, or a `codex` card). The holding host probes the executor at most once, as for any plain `resume`; the error never runs session discovery and writes nothing. With `--json` the error code is `board.dispatch_start_unfinished`, as for `kander dispatch prepare`.
- `--agent` without `--decision`.
- `--adopt` on a record in another status, on a card whose `OWNER` or `SESSION` differs from the start attempt, or with an executor that is not confirmed alive. The last two name the takeover as the next step.
- `--adopt` when a pane session cannot be proven or the marker write fails. The card and credential stay unchanged. The error names the takeover, after stopping the old executor by hand.
- `--adopt` when the card or the attempt changed after the probe and before the marker write. No marker is written; the error tells you to run `kander check <task-id>` and act on its result.
- A missing or doubled message, a timeout of 60 seconds or less, a missing task ID, or an unknown option is a usage error. So are `--adopt` or `--release` with any option except `--decision`, and `--adopt` or `--release` without `--decision`.

## Distributed adoption

With a configured server, `resume --adopt --decision <reference>` uses only this host's private credential for the fixed execution. It fetches the current record and a short-lived service-clock observation ticket, then observes the exact local process incarnation or terminal session. When repair is needed, the client proves the session, rechecks the attempt and card, writes the marker, and writes any needed `SESSION` replacement to the server before updating the local credential. After repair it fetches a fresh revision and ticket and probes again. The final observation must confirm the executor alive. The server checks the ticket, generation and submitted revision in the adoption transaction. A foreign host, lost credential, changed identity, unconfirmed final presence or stale ticket refuses adoption. This path never reads a local board or treats a lease timeout as a stopped executor.

Remote starts retain a durable record/revision cursor. Server restart and later launcher writes cannot erase executor-progress evidence. A late or uncertain launch failure preserves the executor and its task file and records an unresolved start; it does not restore the pre-start document over executor work. A superseded launcher touches no successor. Inspect the same execution before any recovery; repeating `start` cannot create a second executor for a claimed task.

## Additional Syntax

```text
kander resume --release --decision <reference> <task-id>
```

## Distributed restart and explicit release

`resume <task> --release --decision <reference>` ends a stopped local execution's lease without changing the card content or assigning another host. It accepts no message, launcher, agent, adoption, or dispatch options. The client must hold the current private credential and prove the executor stopped using a service-clock observation ticket and exact card revision. The server commits release, audit evidence and the exact receipt together. The task becomes lost until an explicit takeover.

An execution whose credential records no address (no window and no process identity) cannot be probed in a terminal. That happens when the starter died after the claim and before it recorded a window. The stop proof then comes from this host's launch receipt of the execution: the starter ended, and it never sent the agent command. That proof permits a takeover (`--agent`) and an explicit release. A native continuation is refused with an error that names the takeover, because the session never ran. In a project bound to a repository, such a card has no delivery, so the takeover needs `--base <full-SHA> --kind sync`.

A healthy worker renews working/review ownership even after its agent stops. A fresh `--agent` takeover always needs a decision. An active lease can only be handed off by its own client with private holder proof and a fresh stopped observation. A lapsed (expired) or explicitly released lease permits another client's deliberate takeover. A lapsed lease stays with its holder until then: the worker keeps the agent running through a service outage and renews when the service is back. Every handoff uses a new execution identity, generation, branch and worktree; old requests are superseded.

Plain resume queues a collaboration request while the executor is alive or unknown, after a launcher started it and its start ended. A locally proven stopped executor with a finished start can resume its native session through a controlled handoff; an agent whose `session.mode` is `none` starts a new session instead, without the previous context, and reports that in a `launch_warning` notice. A bare `SESSION` is proven first and starts a new session with a `launch_warning` notice only when no single session is proven ("Resuming the Original Session"). The client privately snapshots index changes, worktree changes and non-ignored untracked regular files, verifies the source before handoff, and restores into the new generation. The predecessor remains intact. Partial restore or concurrent source edits block automatic retry. Native resume still refuses foreground/console. Unfinished starts require explicit adoption or takeover.

Bound dispatch context is inspected and retained without business replay. A completed binding is settled atomically with handoff. A newly requested round is queued for the confirmed successor; the launch prompt instructs it to wait read-only for that generation's exact proposal and accept its formal authorization before work.

The implicit native decision and launch input are durable before handoff. A retry of a plain resume that was refused before its handoff decides again, as a first attempt does: it can queue a request, refuse, or continue natively. On an unknown response, retry the same command to reconcile that attempt. Recovery never turns a settled no-launch attempt into another launch; after inspecting its receipt, a new attempt needs an explicit new `--decision`. A completed retry prints a historical receipt and does not claim that the agent is alive. A later confirmed stop of that exact successful execution permits a new intentional native continuation.

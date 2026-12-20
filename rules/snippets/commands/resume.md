# kander resume

## Purpose and users

Sends a message to the original executing agent of a `working/` or `review/` card. While the executor runs, or its state is unknown, the message is queued as by `notify`. When this host confirmed the executor stopped after a finished start, the card's own agent session continues in a new execution generation (a native continuation). The session of an agent whose `session.mode` is `none` cannot be restored: its native continuation starts a new session of the same agent, without the previous context, and a successful launch reports a `launch_warning` notice that says so (`snippets/commands/start.md` "Configured Execution Agents"). When `SESSION` names the agent without a session ID, the native continuation first proves the session as adoption does; when it cannot, it starts a new session and reports why in a `launch_warning` notice ("Resuming the Original Session"). With `--agent` it hands the card to a brand-new session (a user-authorized takeover); with `--adopt` it keeps the running executor of an unfinished start.

## Syntax

```text
kander resume [--agent <configured-agent>] [--decision <reference> [--base <full-SHA>]] [--timeout SECONDS] (--message TEXT | --message-file FILE) [--launcher <launcher>] <task-id>
kander resume --adopt --decision <reference> <task-id>
```

## Arguments

- `task-id`: the card.
- `--message TEXT | --message-file FILE`: exactly one, non-empty. Use `-` for standard input.
- `--timeout SECONDS`: a finite value above 60, default 120. Queuing a message also requires a value at most 86400.
- `--agent <configured-agent>`: start a brand-new session of this agent that takes the card over, even when the name equals the current agent; the original session is not woken. Needs `--decision`. Omit it to wake the original session (see "Taking Over with a New Session").
- `--adopt`: keep the running executor and start nothing (see "Adopting an Unfinished Start"). It takes only the task ID and `--decision`.
- `--base <full-SHA>`: requires `--decision`. A takeover in a bound repository without a published delivery needs an explicit starting commit available from the registered repository. Otherwise a takeover defaults to the published delivery. A native continuation can use only the stopped execution’s HEAD.
- `--decision <reference>`: free text that cites the user decision (`KANDER-LOADING-RULES.md` "Rule Wording"): who decided, when, and the words, or the recorded Leader decision it rests on. Kander stores it without checking it, so never pass only the ID of a `kander decision` record. Required with `--agent`, `--adopt`, and `--release`. Without them, it asks for an explicit native continuation: on this host, with the executor confirmed stopped, the card's own agent session continues in a new execution generation; an agent whose `session.mode` is `none` starts a new session instead, without the previous context, and reports that in a `launch_warning` notice, as does a `SESSION` without a session ID that no single session matches (see "Resuming the Original Session" and "Distributed restart and explicit release").
- `--launcher <launcher>`: as for `start`. Follow `snippets/commands/start.md` "Choosing the Launcher".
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

- The card is in `review/` or `working/`.
- A plain resume requires a finished launch with a `SESSION`. A pending or unresolved start needs recovery first. Nothing starts, and the card and the record stay unchanged. While the launcher runs, wait for it. Otherwise use `kander resume <task-id> --adopt --decision <reference>` or `kander resume <task-id> --agent <agent> --decision <reference>`. The error, and the same refusal of a session repair by `notify`, names adoption only when it can work. It names only the takeover for an old card shape and for an unmarked pane ("Adopting an Unfinished Start"); for an unmarked pane it first tells you to stop the old executor in `WINDOW` by hand.
- `resume --adopt` needs a current execution record in `pending` or `unresolved`, a card that still shows the `OWNER` and `SESSION` of that start attempt, and an executor confirmed alive at the recorded address.
- A card whose agent differs from `EXEC_AGENT` refuses a plain resume (`snippets/commands/start.md` "Card Pins").

## Effects

**Resuming the Original Session**

- While the executor runs, or its state is unknown, a plain `resume` queues the message as a request, as `notify` does. It starts nothing and refuses `--launcher`. A native continuation resumes the session that the card `SESSION` records and keeps its context. The exception is an agent whose `session.mode` is `none`: it starts a new session of the same agent, without the previous context, and after a successful launch prints a `launch_warning` notice (on stderr without `--json`) that says a new session was started. The launcher is chosen as for `start`.
- A `SESSION` that names a resumable agent without a session ID (a bare session) has no session to resume. A Codex start or takeover records one on a launcher that neither marks the pane nor reports the session, such as `luvus`. The native continuation then reads the agent's own session records once, before the handoff, and proves the session with the conditions of "Adopting an Unfinished Start": launch directory (the stopped execution's worktree, or the project directory with the task file of its launch receipt), first actual user message, and creation time. With exactly one match it resumes that session and records `<agent> <id>` in `SESSION` for the new generation. With zero or several matches, a failed lookup, or an agent that cannot prove a past session, it starts a new session of the same agent without the previous context. It still carries the stopped execution's worktree changes into the new generation and, after a successful launch, prints a `launch_warning` notice that names the reason. That new session is recorded as `start` records one: on a launcher that marks the pane or reports the session, the discovered `<agent> <id>`; on any other launcher, the bare `<agent>`. No resume ever passes an empty session ID to the agent.
- `resume` does not move the card.
- A launch (a native continuation or a takeover) reports success once its launch steps and the start confirmation succeeded. That does not prove that the agent stays alive afterwards. A failed launch follows the judgement of `snippets/commands/start.md` "Late Failures", with the results under "Taking Over with a New Session".
- The full prompt of a launch is written to a UTF-8 temporary task file as described in `snippets/commands/start.md` "Start Parameters and Metadata". A launch into a terminal container writes the new address to the card `WINDOW` once the container is ready; with `prompt_delivery.mode` `pane`, once the prompt was delivered.

**Taking Over with a New Session**

- By default `resume` keeps the original agent, and its context as "Resuming the Original Session" describes. An explicit `--agent <name>` means the user authorizes a takeover: even with the same name, a brand-new session is allocated and the old context is not migrated. The new agent rebuilds progress from the card, task worktree, Git state, and implementation records, then handles the message. It verifies delivery facts against the card, the task branch, and the review originals; it does not reset acceptance criteria, rewrite the contract, or reopen a finding closed by verified evidence unless it cites the specific gap (command, output, commit). Retracting a predecessor's completion claim is a separate `TAKEOVER_AUDIT` entry with the invalidating evidence; the predecessor's claim stays as history.
- The takeover claim overwrites `OWNER`/`SESSION`/`WINDOW` with the new agent, session, and launcher, and keeps `STARTED_AT`. For a launcher with a terminal container, `WINDOW` stays empty until the new address is written. In the same transaction the claim ends the current execution record and opens a new pending one. The new record turns running at the start confirmation.
- A takeover does not close the original container. When the replaced execution still runs, the worker of its host stops that agent after it learns that the lease is lost. The worker keeps the pane, the worktree, and the branch.
- A takeover of a `pending` or `unresolved` record ends that start attempt: the handoff record carries the decision, and a launcher that is still running steps aside with `superseded`. This is the way out when the starter and the executor have ended.
- A takeover is a launcher, and so is a native continuation: their late failures follow the judgement of `snippets/commands/start.md` "Late Failures". With executor evidence, or when closing the container or releasing the claim fails, the result is that of `start`: `started-unresolved` with exit status 3. The result is the same when the new agent may already hold the task: the launch command was sent into a terminal pane that has not ended (without pane prompt delivery), a pane prompt delivery was attempted, or a `foreground` or `console` process was observed.
- Any other late failure of a takeover or a native continuation differs from `start`. The command closes the container it created, and the claim of the new generation becomes `lost`. The card stays in its column. `OWNER`, `SESSION`, and `WINDOW` keep the values of the failed generation, and the replaced execution record is not restored. A plain `resume` and `notify` are then refused. The next step is an explicit takeover with `resume --agent`.
- A takeover and a native continuation handle signals as `start` does (`snippets/commands/start.md` "Signals"). A first signal after the launch, while the command queues the new round and completes its own receipt, counts as after the delivery point: the command finishes both and exits with their result. A takeover or a native continuation cancelled before the delivery point releases its new generation: the claim of that generation becomes `lost`, the card keeps its column, and the exit status is 128 plus the signal number. From there everything goes as after any other such failure: the next step is an explicit takeover with `resume --agent`, and a native continuation attempt that was cancelled is settled, so a new attempt needs a new `--decision`.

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

## Distributed adoption

With a configured server, `resume --adopt --decision <reference>` uses only this host's private credential for the fixed execution. It fetches the current record and a short-lived service-clock observation ticket, then observes the exact local process incarnation or terminal session. When repair is needed, the client proves the session, rechecks the attempt and card, writes the marker, and writes any needed `SESSION` replacement to the server before updating the local credential. After repair it fetches a fresh revision and ticket and probes again. The final observation must confirm the executor alive. The server checks the ticket, generation and submitted revision in the adoption transaction. A foreign host, lost credential, changed identity, unconfirmed final presence or stale ticket refuses adoption. This path never reads a local board or treats a lease timeout as a stopped executor.

Remote starts retain a durable record/revision cursor. Server restart and later launcher writes cannot erase executor-progress evidence. A late or uncertain launch failure preserves the executor and its task file and records an unresolved start; it does not restore the pre-start document over executor work. A superseded launcher touches no successor. Inspect the same execution before any recovery; repeating `start` cannot create a second executor for a claimed task.

## Additional Syntax

```text
kander resume --release --decision <reference> <task-id>
```

## Distributed restart and explicit release

`resume <task> --release --decision <reference>` ends a stopped local execution's lease without changing the card content or assigning another host. The client must hold the current private credential and prove the executor stopped using a service-clock observation ticket and exact card revision. The server commits release, audit evidence and the exact receipt together. The task becomes lost until an explicit takeover. A still-running starter for that execution steps aside with `superseded`.

An execution whose credential records no address (no window and no process identity) cannot be probed in a terminal. That happens when the starter died after the claim and before it recorded a window. The stop proof then comes from this host's launch receipt of the execution: the starter ended, and it never sent the agent command. That proof permits a takeover (`--agent`) and an explicit release. A native continuation is refused with an error that names the takeover, because the session never ran.

An execution claimed with `kander move <task-id> working --owner <agent>` or reclaimed with `kander move <task-id> working --owner <agent> --decision <reference>` (a `claim` or `reclaim` record in `running` status, with stale `SESSION` and `WINDOW` cleared) has neither an address nor a launch receipt, so no probe reads it as stopped, and the worker keeps renewing its lease. In both cases `--release` runs no probe and sends a `stopped` observation whose reason is a fixed sentence saying that the user's decision declared the stop. That reason lasts only until the next claim change, and the server's release record keeps only the decision reference, so first record the decision with `kander decision record` and pass its reference. Close the claiming session before the release; Kander cannot check that. The claim then becomes `lost`, the local credential is removed, and `--agent` takes the card over on any host; when the session could not be closed, take it over on another host, because a session still running on this host would get the new generation's credential. `--agent`, a native continuation, and (for a legacy launcherless takeover) `--adopt` are still refused on the holding host before the release with the four steps, because no launcher-managed agent session exists.

A healthy worker renews working/review ownership even after its agent stops. A fresh `--agent` takeover always needs a decision. An active lease can only be handed off by its own client with private holder proof and a fresh stopped observation. A lapsed (expired) or explicitly released lease permits another client's deliberate takeover. A lapsed lease stays with its holder until then: the worker keeps the agent running through a service outage and renews when the service is back. Every handoff uses a new execution identity, generation, branch and worktree; old requests are superseded.

Plain resume queues a collaboration request while the executor is alive or unknown, after a launcher started it and its start ended. A locally proven stopped executor with a finished start can resume its native session through a controlled handoff; an agent whose `session.mode` is `none` starts a new session instead, without the previous context, and reports that in a `launch_warning` notice. A bare `SESSION` is proven first and starts a new session with a `launch_warning` notice only when no single session is proven ("Resuming the Original Session"). The client privately snapshots index changes, worktree changes and non-ignored untracked regular files, verifies the source before handoff, and restores into the new generation. The predecessor remains intact. Partial restore or concurrent source edits block automatic retry. Native resume still refuses foreground/console. Unfinished starts require explicit adoption or takeover.

The implicit native decision and launch input are durable before handoff. A retry of a plain resume that was refused before its handoff decides again, as a first attempt does: it can queue a request, refuse, or continue natively. On an unknown response, retry the same command to reconcile that attempt. Recovery never turns a settled no-launch attempt into another launch; after inspecting its receipt, a new attempt needs an explicit new `--decision`. A completed retry prints a historical receipt and does not claim that the agent is alive. A later confirmed stop of that exact successful execution permits a new intentional native continuation.

## Output

- When the execution agent fails inside the remote launcher, a private local diagnostic records the stable failure code, launch phase, observations, error summary and bounded screen text. The final text hint on stderr names the failure code and the absolute diagnostic path, after the error or unresolved next steps and before any foreground wait. With `--json`, notice `launch_diagnostics` carries that code and path; the error object keeps its existing fields. A failure screen matching a configured startup dialog rule adds notice `launch_blocked_dialog` before the diagnostic hint and records its reason when no blocker was already reported. A rolled-back launch gives the rule remedy, or asks for one manual agent run and a retry; an unresolved launch asks the user to answer in the retained pane and follow the listed next steps. This dialog notice still appears if writing the diagnostic fails; only the path hint is omitted. A diagnostic write failure also adds `launch_warning` and does not change the launch result or exit status.

- A launch (a native continuation or a takeover) prints the result of `start` (`snippets/commands/start.md` "Output"): the localized started lines.
- A message that is only queued prints the request object of `notify` (`snippets/commands/notify.md` "Output").
- `adopted: <task-id> window=<address>` for an adoption, preceded by `session-marker-written: <task-id> window=<address> session=<session>` when adoption wrote the missing marker.
- `started-unresolved: ...` with exit status 3 for a launch that ended unresolved ("Taking Over with a New Session", `snippets/commands/start.md` "Late Failures"). `superseded: <task-id> ...` with exit status 0 for a launch ended by a takeover, an adoption, or a release. This also returns exit 3 when the handoff completed but the round was not confirmed queued. If the claim moved, only inspect the card with `kander show` and `kander check`, then report to the user. Adoption and takeover do not apply to these round failures.
- With `--json`: a message to a live executor is the collaboration request object of `notify`. A takeover or a native continuation cancelled by a signal ("Taking Over with a New Session") is the error object with the code `cancelled` and exit status 128 plus the signal number, as for `start`. `--adopt` and `--release` are `action` (`adopt` or `release`) and `task_id`.

## Rejections

- A card participating in a supervised shared-worktree handoff chain (`HANDOFF_TO` or shared checkout): `resume` is refused; use `kander start status` and `kander start recover` on the original host per `snippets/scheduled-execution.md`.

- A plain `resume` on a `pending` or `unresolved` record: the error names adoption and takeover, or only the takeover for an old card shape or for an unmarked pane that adoption cannot mark. For an executor the holding host reads as stopped it names the takeover and the release; on another host it adds that adoption runs on the holding host. Whether adoption can mark the pane is judged from static facts only (a session in `SESSION`, or a `codex` card). The holding host probes the executor at most once, as for any plain `resume`; the error never runs session discovery and writes nothing.
- `--agent`, an explicit native continuation, or (for a legacy launcherless takeover) `--adopt` on the holding host of a self-claimed/reclaimed execution or a declared-stop launcherless `takeover`/`pending` execution whose claim is `active` ("Distributed restart and explicit release"). The error names four steps: close the claiming session, record the decision with `kander decision record`, release with `kander resume <task-id> --release --decision <record>`, and take over with `kander resume <task-id> --agent <agent> --decision <reference> --message <message>`, on another host when the session could not be closed. Nothing changes, no agent starts, and no probe runs.
- A plain `resume` on such a self-claimed execution, like `notify`: while the claim is `active` the error names the same four steps; while it is `lost` or `released` it names only the takeover with `--agent`, on any host; while it is `lapsed` it names the takeover on another host, because on the holding host a Kander command restarts the worker, which renews the claim to `active`, and the four steps then apply.
- `--agent` without `--decision`.
- `--adopt` on a record in another status, on a card whose `OWNER` or `SESSION` differs from the start attempt, or with an executor that is not confirmed alive. The last two name the takeover as the next step. On the holding host of a declared-stop launcherless `takeover`/`pending` execution, `--adopt` instead returns the four-step release-first refusal above.
- `--adopt` when a pane session cannot be proven or the marker write fails. The card and credential stay unchanged. The error names the takeover, after stopping the old executor by hand.
- `--adopt` when the card or the attempt changed after the probe and before the marker write. No marker is written; the error tells you to run `kander check <task-id>` and act on its result.
- Missing or doubled messages, invalid timeouts and unknown options are usage errors. So are `--adopt` or `--release` with any option except `--decision`, and `--adopt` or `--release` without `--decision`.

# kander notify

## Purpose and users

Send a note to the current execution through the service. Use `request` to inspect or answer requests.

## Syntax

```text
kander notify [--pane PANE] [--timeout SECONDS] (--message TEXT | --message-file FILE) <task-id>
```

## Arguments

- `task-id`: the current task.
- `--message TEXT`, `--message-file FILE`: provide one nonempty message or UTF-8 message file. Use `-` for standard input.
- `--timeout SECONDS`: finite, above 60 and at most 86400. Defaults to 120.
- `--pane PANE`: a pane override cannot redirect a service request.
- `request-id`: the service request ID.
- `message...`, `note...`: the message or answer text.

## Examples

```sh
# Queue a note
kander notify --message "Please check the latest test result" 20261118-example-task

# Send a note through the request command
kander request 20261118-example-task note "Check the latest test result"

# List requests
kander request list 20261118-example-task

# Inspect one request
kander request show 20261118-example-task request-1

# Acknowledge completion as the holder
kander request answer 20261118-example-task request-1 done "Checked the test result"
```

## Preconditions

Confirm the project, task and current execution. Only the holder of the targeted generation may answer.

## Effects

A note is bound to the current generation. A reservation, typed note or visible terminal output does not establish completion. Inspect the durable status before retrying after an uncertain response. Do not send a replacement to a different generation without a fresh decision.

## Distributed requests

The worker verifies the target execution before reserving delivery. If it cannot resolve a pane, it types nothing. The request stays open or retains an earlier reservation. Inspect the request and the agent observation before retrying.

The worker types a short pointer to a private request file. Its notes distinguish terminal input from a business receipt:

- `typed into the agent pane; waiting for the agent's acknowledgement` means the line was typed but may still be a draft.
- `submitted: the agent acknowledged the request file` means the agent read the file and the worker saw its marker in the pane.
- `typed into the agent pane but not acknowledged within 120s: the agent may be busy with the message queued, or the line may still sit in its input box` means the worker did not see the marker in time.

For an unconfirmed request, check the pane first. The agent may be busy and the request may still be queued. Do not resend it immediately. If the line is stuck as a draft, have the holder or user handle it in that pane. If it needs to be sent again, use a new request. The worker does not retype the line or press Enter again.

If the worker does not see the answer of its own reservation, it resumes that request on a later renewal and types it once; no action is needed. A request that stays `accepted` with the note `automatic delivery reserved before typing; outcome is uncertain until observed` is either blocked or an uncertain terminal attempt that the worker never repeats. Read the execution observation reason first (`kander list --json`, `claim.observation.reason`), then inspect the pane and the request. A request left `accepted` by an older worker carries the older note `automatic delivery reserved; outcome is uncertain until observed`: the worker does not resume it. The holder inspects it with `kander request show <task-id> <request-id>`, and the sender re-sends it when needed.

Before transport the client saves a private operation receipt. A lost response is reconciled against the original request after restart, including when a successor now holds the task. It never silently retargets pending material. An uncertain terminal attempt remains recorded and is not automatically repeated. A pane override must match the current private local execution; foreign pane addresses are refused before any terminal operation.

## Request command

Proposes a piece of work to the live holder of a card through the shared service. Any client may propose; only the live holder answers. `request list` and `request show` read the requests of a card, and `request answer` lets the holder accept, finish, or reject one. The forms are under "Additional Syntax".

## Additional Syntax

```text
kander request <task-id> review|stop|note <message...>
kander request list <task-id>
kander request show <task-id> <request-id>
kander request answer <task-id> <request-id> accepted|done|rejected [note...]
```

The free text of `<message...>` and `[note...]` is positional: a word that starts with `-` must come after `--`, as in `kander request <task-id> note -- -dash message`. These v2 collaboration forms share this contract. They use the same service project and never select a local board. A request has a stable identity, revision, and target generation. Any client may propose work. Only the live holder answers with its private execution proof and the observed request revision. `show` reads the exact proposal for an executor's read-only reconciliation, and always prints it as JSON. With `--json`, `request` and `request answer` print the request object of `notify`, `request list` prints `requests` (an array of those objects), and `request show` prints the request object. A transport retry recovers the frozen request, and a changed message is a different logical proposal.

A worker that observes its agent stopped keeps renewing the lease but leaves proposals queued. It never delivers to that stopped scene or launches a replacement automatically. The holder must explicitly continue or release that execution. A handoff supersedes old-generation proposals; a successor needs a new explicit proposal. An answer needs the holder's claim, so only a holder whose claim still stands can answer. Every other request keeps its status: a delivered note stays `accepted`, and an undelivered request that the worker has not reserved stays `open`. Nobody can answer it afterwards. When an answer matters, the holder answers before the completing move.

## Output

With `--json`, the request object carries `id`, `task_id`, `kind`, `message`, `from_client`, `status`, `target_generation`, `revision`, `created_at`, `updated_at`, optional `note` and the observed `card_revision` when applicable. A queue receipt confirms storage only. Use `request show` to check delivery and the holder's answer.

## Rejections

- A card claimed with `kander move <task-id> working --owner <agent>` (a `claim` record, or a `reclaim` record of older data): it has no executor session.
- A pending or unresolved start can prevent delivery. On an unfinished start, inspect the recorded identity. For an unmarked pane or an old card shape the error names only the takeover (`snippets/commands/resume.md` "Adopting an Unfinished Start"). For an executor the holding host reads as stopped it names the takeover and the release. On another host it adds that adoption runs on the holding host.
- A target that cannot be resolved is not a refusal: the request is queued.

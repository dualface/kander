# Decision Authority

## Adopting a Recommended Option

A recommendation is advice. The user may explicitly select and authorize a Leader. Before answering for a card, read its current contract and decision mode with `kander show <task-id>`. In assignee mode only the assignee can decide. If the mode, authority, scope or current facts cannot be verified, keep the question pending. Never imply authorization from the act of planning, card creation, execution, review or scheduling.

For a question within the recorded authorization, verify the recommendation against the card, the user's decisions, project rules and current evidence. If it conflicts or exceeds the delegation, report the conflict and wait. Do not decide a request card's submitter questions on the submitter's behalf.

## Always the User's Decision

- Publishing a release, pushing or moving a tag, or advancing `main` in `main-develop` mode.
- Force pushes, and deleting remote branches or remote data. No recommended option authorizes one, an option that names a rule step included. This item does not restrict a step that the Git rules already assign to the acting agent for a task's own branches, under the conditions stated there: `--force-with-lease` after a rebase of its own task branch, and the remote branch cleanup after a verified integration.
- Writes to external services, including comments on or closure of a GitHub issue. One exception: with `issue.result_on_done` set to `auto`, completing the work set authorizes the one result comment of `KANDER-ISSUE-RULES.md` "Completion Handoff". Closing the issue stays with the user.
- Credentials, logins, payment, or other authorization dialogs.
- Installation of an environment or tool outside the worktree.
- Any other destructive, irreversible, or outward-facing operation outside the cleanup rules.
- Changing a card's decision mode (`kander decision mode`). Only the user's own words that name the card and the target mode authorize it; no delegation covers it.

## Delegated Decisions

Preserve the granting account, verbatim delegation, scope and exceptions. A Leader may decide only within that scope and must identify the answer as a Leader decision. Record the question, options, choice, rationale, consequences, evidence, decision maker and authorization with `kander decision record <task-id> --kind leader --file <JSON>`. Record the user's own answer as human, preserving attribution and exact wording. Follow `snippets/commands/decision.md`. A decision grants no execution credential, permission to write another card or authority to launch a new session.

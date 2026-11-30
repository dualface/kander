# Git Workflow Rules

- Check the current working tree before any Git operation, and the main worktree before creating a task worktree. Preserve user changes.

## Branches and Worktrees

- Use the **local path** without `origin`, on a user local-only request, or for a local-bound project (the prompt says so or `kander config` shows `local`), even with `origin` configured. Skip network Git and remote cleanup everywhere. Otherwise use remote.
- Local-bound projects never push; `via_commit` only needs a local commit. Kander owns `refs/kander/evidence/`; never edit it. Git hooks run normally.

- `git.branch_mode` (`kander config --json`) selects the **mainline branch**, the default integration target:
  - `main-develop` (default, also when missing): `develop` is the mainline branch and `main` is stable. `main` advances only from `develop` and only with explicit user confirmation; agents never push `main` automatically.
  - `main-only`: `main` is the mainline branch; no `develop` is used.
- A card's **integration target** is the mainline branch, or the branch named by its optional header line `- INTEGRATION_TARGET: <branch>`; `main` is never a target in `main-develop` mode. Where a rule names the mainline branch for a card or group, it means this target; `snippets/git-integrate.md` "Integration Target" lists the cases.
- A distributed card or group keeps its first claim's branch mode: take its mainline branch from `claim.branch_snapshot` (`kander show --json`) or `branch_snapshot` (`kander coordinator show`) when present. Switch `git.branch_mode` only while no card without one is in `working/` or `review/` and no group without one has an open branch.

**Initializing Branches**

- On the remote path: fetch first and require `origin/main`. In `main-develop` mode, when only `origin/develop` is missing, create it: from the latest `origin/main` when there is no local `develop`, otherwise from the local `develop` after confirming `origin/main` is its ancestor; then push it normally. If the check fails, stop and report.
- On the local path: require a local `main`; in `main-develop` mode, if `develop` is missing, create it from `main`.
- In `main-only` mode, never create `develop`; leave an existing one untouched.
- When `main` is missing, stop and report; never guess a substitute branch or rewrite history.

**Task Branches**

- File-changing tasks use a dedicated task branch and worktree at `<repo-root>/worktrees/<task-name>/`, where `<task-name>` is the branch name, a short kebab-case string. Never carry a task on `main`, `develop`, or a detached `HEAD`. Reuse the branch and worktree when already on this task's own.
- On the remote path: fetch, then create the task branch from the latest `origin/<integration target>`; if the fetch fails, stop and report. On the local path: create from the local integration target and report that the remote is not synced.
- These points apply to single cards. For a task group, the group branch `group/<group-id>` (worktree named by the group ID) starts from the integration target and in-group task branches from it; see `snippets/orchestrate-start.md` "Group Integration Branch".
- In distributed mode, `kander start` creates `<repo-root>/worktrees/<task-id>/g<generation>` from the main worktree, adding `/worktrees/` to `info/exclude`; bare repositories are refused. `TASK_BRANCH` is `kander-task/<project-id>/<task-id>/g<generation>`. Delivery and integration need no task-branch push. On the remote path push only for a `via_commit`, a required PR, or a user request, using `TASK_BRANCH`, including after a rebase (`--force-with-lease`). Never edit evidence below `refs/heads/kander/` or `refs/kander/evidence/`; Kander deletes it. Legacy task names follow `snippets/commands/start.md` "Legacy task branch pushes".

## Local Change Protection

- Exception: for local-bound `integration_target_checkout_blocked`, report and stop; never stash, reset or discard changes. Retry the same operation after the user resolves its obstruction.

- All uncommitted changes are user assets: staged, unstaged, and untracked, related to the task or not. Never use `git restore`, `git checkout --`, `git reset --hard`, `git clean`, or equivalents to discard, overwrite, or delete them.
- Before an operation that needs a clean tree (rebase, merge, fast-forward, branch switch) in a main worktree with uncommitted changes, first `git stash push --include-untracked` and confirm the stash holds everything. Never mix these changes into task commits.
- Immediately after the operation, `git stash pop --index`. On conflict, keep both the operation result and the original changes, resolve item by item, and restore the original staging state. Until everything is confirmed restored, never drop the stash, clean files, declare completion, or leave; if lossless restoration is impossible, stop and report.

## Commit and Push

- Commit each independent concern separately once it is complete and verified; never mix unrelated changes.
- On the remote path with a writable `origin`, push normally after every commit; the first push uses `git push -u origin <branch>`. In distributed mode, only as "Task Branches" says. When the user asks to push, check all uncommitted and unpushed state, commit only the changes authorized for this task, and preserve and report the rest.
- On the local path: keep the local commits, skip the push, and report. When `origin` exists but is unreachable, unwritable, or pushing is forbidden, and local-only was not authorized: keep the branch and worktree, report, and stop integration.
- For a standalone kanban card, authorization to execute the card includes integration into its integration target and cleanup. This holds whether the request executes an existing card or a confirmed plan creates and starts one, and survives a resume. Once the task contract, verification, and applicable review gates pass, the executing agent integrates, pushes and syncs as applicable, cleans up, and completes the card without asking for a separate merge-back confirmation.
- Never rewrite the remote history of `main` or the mainline branch with plain `--force`. `--force-with-lease=<branch>:<just-fetched full SHA>` is permitted; when the lease fails, stop and report, never retry with `--force`. Advance the target by fast-forwarding to the verified candidate, which may itself be a merge. In `main-develop` mode, rewriting `main` needs the same confirmation as advancing it.
- Explicit user or project requirements to pause, wait for acceptance, use a PR, or retain the branch still apply. Recording a card without authorization to execute it grants no integration authority. Non-kanban tasks and task group integration need an explicit integration request or a user-confirmed plan that includes that step. In `main-develop` mode, advancing `main` always needs its own explicit confirmation; in `main-only` mode, integrating into `main` is mainline integration.

## Phase Rules

- Keeping a task branch current (fetch, overlap check, sync, re-verification): `snippets/git-sync.md`.
- Integration and cleanup (authorization, the one-time review gate, direct integration and PRs, cleanup preconditions): `snippets/git-integrate.md`.

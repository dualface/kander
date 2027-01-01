# How to Advance Tasks Efficiently with kander

Author: [dualface](https://github.com/dualface)

**English** | [简体中文](how-to-advance-tasks-efficiently-cn.md) | [日本語](how-to-advance-tasks-efficiently-ja.md) | [한국어](how-to-advance-tasks-efficiently-ko.md)

## What is kander?

- A task card system defined in Markdown.
- A rule-driven task orchestration system.
- Plus an easy-to-use TUI.

## How to Install

1. Install [Kander 2.0](https://github.com/dualface/kander/releases) (`brew install dualface/tap/kander` on macOS, `winget install --id 9PP6KKPM43KV -e --source msstore` on Windows, or download a release archive) and run `kander install` to configure the server.
2. In your Git checkout, replace `my-project` with your project name and run `kander init --project my-project`. Commit the rule references listed by the command. See [Installation](install-and-permissions.md#installation).

## Where Do Task Cards Come From?

1. The user discusses requirements with the Agent, or asks the Agent to look at a GitHub issue.
2. The user and the Agent agree on the task to be done.
3. The user asks the Agent to create a task card.

## What's in a Task Card?

- Depending on task complexity, a task card consists of one or more Markdown files.
- The Kander server stores the project’s task cards.
- The Markdown contains everything needed to complete the task:
  - Task description
  - Task checklist
  - Acceptance checklist

## How to Start a Task Card?

- The Agent usually asks proactively whether to start the task card.
- The user can also explicitly tell the Agent to start it.

## How Is a Task Card Executed?

- Following the rules, the Agent runs `kander start` to launch an Agent that executes the task described in the card.
- The user can run `kander` to open the TUI (or `kander web` for the local web UI) and view the status of all tasks.

## TUI

![kander TUI board with Backlog / Todo / Working / Review / Done columns](images/how-to-advance-tasks/board.png)

> Note: This screenshot is from an earlier TUI layout. Kander 2.0 omits the `Unassigned` placeholder on cards and uses `m` for card actions, `p` for the sortable, pinnable project overview, and `g` for GitHub Issues.

## Check Project Progress on Kander 2.0

From a checkout already bound to the project, run `kander list working` to see cards in progress and `kander list review` to see cards in review. Run `kander list --json` to read all cards, or use this example with `jq` to count the cards in each state.

```sh
kander list --json | jq '.tasks | group_by(.state) | map({key: .[0].state, value: length}) | from_entries'
```

For a completion count, use the `completed` result. To count completions over a week or month, use the `finished_at` field and set the date window in your time zone. On one server observed on December 26, 2026, `quicktui` had 3,235 completed cards out of 3,342 and recorded 237 completions in the 7-day window. See the [production data and counting method](production-stats.md#kander-v2-server-snapshot).

## Tune the Executing Agent

- Assign different Agents and models across the four `DIFFICULTY` tiers (`routine`, `standard`, `hard`, `frontier`).
- Balance quality and cost.

![Execution and models settings across the four DIFFICULTY tiers (routine, standard, hard, frontier)](images/how-to-advance-tasks/execution-agents.png)

> Note: This screenshot shows an earlier two-tier layout with inline executable and pane-process fields. Kander 2.0 `Execution and models` configures four `DIFFICULTY` tiers (`routine`, `standard`, `hard`, `frontier`), Chat agent, and Launcher, while executable and process definitions live in Schema v2 agent JSON files.

## Tune the Review Agents

- Assign different Agents and models to each review role.
- Cross-review gives better results.

![Review and models settings: PMQA and Security per scale with review_mode](images/how-to-advance-tasks/review-agents.png)

> Note: This screenshot shows the earlier four-role layout (`PM`, `CSA`, `Hacker`, `QA`) with inline stage pickers. Kander 2.0 consolidates roles into `PMQA` and `Security` per scale (`large` / `small`) with `review_mode` (`separate` / `combined`) on `Review and models`, and configures `review_stages` (`auto` / `required` / `skip` / `self`) on the separate `Review stages` page backed by server Project Policy.

## The Full Workflow Always Applies

- The full workflow yields the highest quality.
- Every Kander rule applies to every project.
- The Branch and issues page of Options keeps only the branch mode and the GitHub issue completion handoff.

## Open Source, Auditable, Customizable

- Audit the rule definitions thoroughly.
- Custom rules take higher priority.
- Override kander's rules with your own in the project `AGENTS.md` or `CLAUDE.md`.

## Thank You

<https://github.com/dualface/kander>

Please give it a Star ;-)

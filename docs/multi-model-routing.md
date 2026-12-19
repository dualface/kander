# Multi-Model Routing for Coding Workflows

**English** | [简体中文](multi-model-routing-cn.md) | [日本語](multi-model-routing-ja.md) | [한국어](multi-model-routing-ko.md)

Kander routes execution agents by card `DIFFICULTY` across four tiers (`routine`, `standard`, `hard`, `frontier`), routes reviewers by `SIZE` (`small` / `large`) for `PMQA` and `Security`, and configures orchestrator sessions independently through `orchestrator_agent` and `models.orchestrator.<agent>.{model,effort}`. This makes it possible to optimize for complementary failure modes instead of choosing one model for the whole workflow.

This page describes routing principles and one concrete example profile. Model capabilities and provider names change quickly, so the example is guidance rather than a Kander default.

For example, a `standard` card with `SCALE: L` uses the standard executor and the large review settings. `RISK` can require card review without changing the execution tier. When both roles apply, `review_mode.<size>` can select a combined first round. Set `combined_review.<size>.agent` and optionally `model` and `effort` for that reviewer. Each role keeps its own evidence and follow-up reviews.

## Routing Principles

### Separate implementation from judgment

Prefer a PMQA reviewer from a different model family than the implementation model. The goal is not only raw benchmark strength: independent training, post-training, tool use, and reasoning behavior can produce different blind spots.

Avoid using the author as the only final correctness judge. Kander still requires the executing agent to verify findings, but the reviewer should form its first-round judgment independently from the author's rationale.

### Spend the strongest implementation model on `hard` and `frontier`

Kander separates implementation difficulty (`DIFFICULTY`: `routine` / `standard` / `hard` / `frontier`) from review scale (`SIZE`: `small` / `large`). `hard` and `frontier` cards include changes such as cross-module invariants, state transitions, concurrency/retry behavior, platform-specific behavior, and open design uncertainty. Route the model and reasoning effort with the strongest repo-level implementation and verification behavior to `hard` and `frontier` work.

Use a faster model or lighter reasoning effort for `routine` and `standard` when the card follows an existing pattern. PMQA remains the quality gate.

### Use Security as a specialist pass

Security review has a different objective from PMQA: trace untrusted input across trust boundaries and establish realistic exploit chains. A model with strong security-oriented coding behavior can be useful here even when another model is preferred for general implementation or PMQA.

### Preserve native harness strengths

A model's coding performance depends on its agent harness, tools, context management, and verification loop. Prefer the CLI or harness in which that model was designed and evaluated when practical. Kander custom agents exist so execution does not have to be normalized into one universal CLI.

### Separate orchestration from execution tiers

`kander orchestrate` uses `orchestrator_agent` and `models.orchestrator.<agent>.{model,effort}` regardless of the difficulty of the orchestrated cards. An agent can use different models and reasoning efforts for `hard` execution, Chat (`chat_agent` / `models.chat`), and orchestration. Passing `--agent <name>` on `kander orchestrate` overrides the agent for that launch only and reads that agent's own `models.orchestrator.<name>` entry (or its built-in defaults if unconfigured) without borrowing another agent's settings.

Upgrading from an older configuration without orchestrator settings performs a one-time copy of the effective `hard` agent, model (including legacy `large` and shared `model` fallbacks), and supported reasoning effort into persistent orchestrator settings. Older project overlays that overrode `hard` migrate only the needed project-level overrides without modifying global settings or other projects; overlays without `hard` overrides continue inheriting global settings. Once migrated, edits to `hard` and edits to orchestrator settings stay independent, and restoring project defaults returns orchestrator settings to global inheritance.

### Optimize for the workflow, not a leaderboard

The relevant outcome is the probability that the final merged change is correct. A model that is slightly weaker as a standalone implementer can still be valuable as a reviewer when it catches different errors. Conversely, a very fast implementer is not automatically a good final reviewer.

## Example Profile: Production in October 2026

This is the configuration the Kander author runs as of 2026-10-07 across QuickTUI, Kander itself, and other projects:

| Kander role | Agent | Model | Effort |
| --- | --- | --- | --- |
| `small` executor | Claude Code | Opus (1M context) | medium |
| `large` executor | Claude Code | Opus (1M context) | medium |
| `PMQA` reviewer, `small` | Devin | SWE-2-max | agent default |
| `PMQA` reviewer, `large` | Cursor | Grok-4.7-xhigh | agent default |
| `Security` reviewer, `small` | Pi | DeepSeek-V4.1-Flash (via OpenCode Go) | max |
| `Security` reviewer, `large` | Devin | SWE-2-max | agent default |

The intended flow is:

```text
small card -> Claude Code (Opus) -> Devin SWE-2-max PMQA  -> Pi DeepSeek-V4.1-Flash Security when triggered -> closure
large card -> Claude Code (Opus) -> Cursor Grok-4.7 PMQA  -> Devin SWE-2-max Security when triggered       -> closure
```

How it applies the principles above:

- **Implementation and judgment are separate.** Every review stage uses a model family other than the executor's: xAI Grok, Cognition SWE, and DeepSeek review Anthropic Opus.
- **One executor, two review weights.** A single strong executor handles both scales; the scale decides how heavy the review is. `large` cards get a Grok-4.7-xhigh PMQA pass and a SWE-2-max Security pass.
- **Security is a separate choice.** On `large` cards the PMQA and Security reviewers come from different families, so a card that triggers both gets two independent judgments.

The configuration that produces this profile:

```json
{
  "kanban_agents": {
    "routine": "claude",
    "standard": "claude",
    "hard": "claude",
    "frontier": "claude"
  },
  "reviewers": {
    "large": { "PMQA": "cursor", "Security": "devin" },
    "small": { "PMQA": "devin", "Security": "pi" }
  },
  "models": {
    "kanban": {
      "claude": {
        "routine_model": "opus[1m]", "routine_effort": "medium",
        "standard_model": "opus[1m]", "standard_effort": "medium",
        "hard_model": "opus[1m]", "hard_effort": "medium",
        "frontier_model": "opus[1m]", "frontier_effort": "medium"
      }
    },
    "review_roles": {
      "PMQA": {
        "large_agent": "cursor", "large_model": "grok-4.7-xhigh",
        "small_agent": "devin", "small_model": "swe-2-max"
      },
      "Security": {
        "large_agent": "devin", "large_model": "swe-2-max",
        "small_agent": "pi", "small_model": "opencode-go/deepseek-v4.1-flash", "small_effort": "max"
      }
    }
  }
}
```

This is an excerpt of `kander config --json`; only the keys relevant to routing are shown. Older configurations with two-scale `large` / `small` keys under `kanban_agents` and `models.kanban.<agent>` still load: `large` folds into `hard` and `frontier`, and `small` folds into `routine` and `standard`. An omitted `routine` key falls back to `standard`, and an omitted `frontier` key falls back to `hard`; an empty tier model falls back to the legacy shared `model` key. Every write of the configuration writes only the four-tier keys.

### What Actually Ran in October

Profiles change as models and harnesses change. Review runs recorded from 2026-10-01 to 2026-10-07 across five projects (359 runs):

| Role | Reviewer | Model | Runs |
| --- | --- | --- | ---: |
| PMQA | Grok CLI | grok-4.7 | 106 |
| PMQA | Grok CLI | grok-4.7-build-fast | 89 |
| PMQA | Devin | swe-2-max | 35 |
| PMQA | Cursor | grok-4.7-xhigh | 28 |
| PMQA | Cursor | gemini-3.8-flash-high | 10 |
| PMQA | Grok CLI / other | other Grok variants | 5 |
| Security | Devin | swe-2-max | 85 |
| Security | Pi | opencode-go/deepseek-v4.1-flash | 1 |

Claude Code executed 229 of the 249 October cards. Through 2026-10-05, PMQA ran mostly on the Grok CLI. From 2026-10-06, Cursor took over most PMQA runs, matching the size-split routing above.

The September 2026 example on this page (SWE-2 for `large`, DeepSeek-V4.1-Flash for `small`, Grok-4.6 for PMQA) has been replaced by this profile. See the [October agent totals](production-stats.md#by-agent) and the [December v2 project counts](production-stats.md#kander-v2-server-snapshot).

## Card Review and Planning

When an independent CARD_REVIEW is required before execution, use a model different from the planned large-card executor when possible. In the profile above, where Claude Code executes both scales, a Grok or SWE-2 reviewer keeps the card review independent of the executor.

CARD_REVIEW should focus on requirement completeness, acceptance-criteria quality, scope contradictions, dependencies, and whether the proposed card split can be verified independently. It should not pre-justify the implementation approach for the later PMQA reviewer.

## Disagreements Between Author and Reviewer

Multi-model routing is most useful when disagreement is treated as information rather than noise.

When an author rejects a must-fix reviewer finding, require a factual basis that falsifies a material premise, or a scope ground. One scope ground covers over-grading: a stage-one `medium` finding whose realistic trigger and consequence meet the `low` tier may be rejected with that evidence and goes to the residual ledger. If neither side can establish the decisive runtime fact, prefer `unverifiable` over an unsupported rejection.

Kander has no arbitration stage today: an `unverifiable` must-fix item goes to the user. One possible future direction, not a shipped feature, is to route only the disputed finding to a third model instead of running another full review. Such a model would come from a family different from both the author and the PMQA reviewer, and would receive the task contract, relevant code/diff, reviewer finding and evidence, author rejection basis, and objective verification evidence, never hidden chain-of-thought from either model.

## Per-Card Overrides

Routing by tier and scale fits most cards. When one card needs a specific harness or model regardless of the configuration, pin it in the card header: `EXEC_AGENT`/`EXEC_MODEL`/`EXEC_EFFORT` for the executor and `REVIEW_PMQA_*`/`REVIEW_SECURITY_*` for reviewers (see [Card Pins](../rules/snippets/commands/start.md)). A pinned card records how each stage was actually chosen in `EXEC_RESOLVED` and `REVIEW_<ROLE>_RESOLVED`, marking every value `forced`, `cli`, or `config:<tier>` for the executor (`config:<large|small>` for reviewers), so a later reader can tell a deliberate override from the routing default. Pins freeze with the card contract; use them for user decisions about one card, not as a substitute for a routing profile.

## What Not to Hard-Code

Do not make the example model names permanent protocol rules. Provider models, effort levels, and harness behavior change faster than Kander's review semantics.

The stable Kander concepts are:

- route execution by `DIFFICULTY` and review by `SIZE`;
- keep implementation and PMQA independent when practical;
- select Security separately;
- bind model/effort to the selected agent and scale;
- preserve durable evidence for every finding and disposition;
- use objective verification to resolve model disagreement.

Configure concrete agents and model names through Kander's existing `kanban_agents`, `orchestrator_agent`, `chat_agent`, `reviewers`, `review_mode`, `combined_review`, `models.kanban`, `models.orchestrator`, `models.chat`, `models.review`, and `models.review_roles` settings. See [Custom Execution Agents](agent-definitions.md) for the configuration and review-template contract.
